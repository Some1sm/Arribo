package main

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestObjOrderedJSONSerializationAndConversions(t *testing.T) {
	negZero := math.Copysign(0, -1)
	o := O(
		"z", "last-inserted-first",
		"a", 1.0,
		"omitMe", Undefined,
		"nanVal", math.NaN(),
		"posInf", math.Inf(1),
		"negInf", math.Inf(-1),
		"negZero", negZero,
		"arr", []any{Undefined, math.NaN(), negZero, "ok"},
		"nested", O("b", 2.0, "skip", Undefined, "a", 1.0),
	)

	got := string(toJSON(o))
	want := `{"z":"last-inserted-first","a":1,"nanVal":null,"posInf":null,"negInf":null,"negZero":0,"arr":[null,null,0,"ok"],"nested":{"b":2,"a":1}}`
	if got != want {
		t.Fatalf("toJSON mismatch:\n got: %s\nwant: %s", got, want)
	}

	// Top-level Undefined serializes as null in toJSON.
	if top := string(toJSON(Undefined)); top != "null" {
		t.Fatalf("toJSON(Undefined) = %q, want null", top)
	}
}

func TestJsonCloneParityWithJsonRoundTrip(t *testing.T) {
	negZero := math.Copysign(0, -1)
	src := O(
		"second", "two",
		"first", 1,
		"big", int64(9007199254740991),
		"drop", Undefined,
		"nan", math.NaN(),
		"inf", math.Inf(1),
		"ninf", math.Inf(-1),
		"nz", negZero,
		"2", "idx-two",
		"0", "idx-zero",
		"strs", []string{"a", "b"},
		"nums", []float64{1.5, math.NaN(), negZero},
		"ints", []int{3, 4},
		"anyArr", []any{Undefined, O("k", "v", "u", Undefined), true, nil},
		"badUtf8", string([]byte{0xff, 'x'}),
	)

	cloned := jsonClone(src)
	roundTripped := jsonRoundTrip(src)

	gotClone := toJSON(cloned)
	gotRT := toJSON(roundTripped)
	if !bytes.Equal(gotClone, gotRT) {
		t.Fatalf("jsonClone != jsonRoundTrip:\nclone: %s\n   rt: %s", gotClone, gotRT)
	}

	// Verify -0 became +0 (no sign bit) on cloned float64.
	clonedObj := cloned.(*Obj)
	if f, ok := clonedObj.Get("nz").(float64); !ok || f != 0 || math.Signbit(f) {
		t.Fatalf("cloned nz = %v (signbit=%v), want +0", clonedObj.Get("nz"), math.Signbit(f))
	}
	if !clonedObj.IsUndef("drop") {
		t.Fatalf("expected Undefined field 'drop' to be omitted from clone")
	}

	// Verify deep copy isolation: mutating clone must not affect original.
	clonedObj.Set("second", "mutated")
	if src.Str("second") != "two" {
		t.Fatal("mutating jsonClone affected original Obj")
	}
}

func TestPassJSONPreservesUndefinedAndReportEntry(t *testing.T) {
	// 1. Top-level Undefined stays Undefined (distinct from jsonClone which returns nil).
	if got := passJSON(Undefined); !isUndef(got) {
		t.Fatalf("passJSON(Undefined) = %#v, want Undefined", got)
	}
	if got := jsonClone(Undefined); got != nil {
		t.Fatalf("jsonClone(Undefined) = %#v, want nil", got)
	}

	// 2. Non-nil *reportEntry is returned directly without re-cloning.
	entry := &reportEntry{
		fields: []rawField{
			{k: "meta", v: []byte(`{"generatedTimestamp":1234}`)},
			{k: "lines", v: []byte(`[]`)},
		},
		metaTs:    1234,
		hasMetaTs: true,
	}
	gotEntry := passJSON(entry)
	if gotEntry != entry {
		t.Fatalf("passJSON(*reportEntry) did not preserve pointer identity")
	}
	if gotJSON := string(toJSON(gotEntry)); gotJSON != `{"meta":{"generatedTimestamp":1234},"lines":[]}` {
		t.Fatalf("toJSON(reportEntry) = %s", gotJSON)
	}

	// 3. Nil *reportEntry becomes untyped nil.
	var nilEntry *reportEntry
	if got := passJSON(nilEntry); got != nil {
		t.Fatalf("passJSON((*reportEntry)(nil)) = %#v, want nil", got)
	}

	// 4. Regular *Obj goes through jsonClone (deep-copied, Undefined omitted, NaN -> null).
	orig := O("a", 1.0, "u", Undefined, "n", math.NaN())
	passed := passJSON(orig).(*Obj)
	if passed == orig {
		t.Fatal("passJSON(*Obj) must return a deep copy, not the same pointer")
	}
	if string(toJSON(passed)) != `{"a":1,"n":null}` {
		t.Fatalf("passJSON(*Obj) serialized as %s, want {\"a\":1,\"n\":null}", toJSON(passed))
	}
}

func TestObjNilReceiverAndIndexedDelete(t *testing.T) {
	var nilObj *Obj

	called := 0
	nilObj.each(func(string, any) { called++ })
	if called != 0 {
		t.Fatalf("nilObj.each invoked callback %d times", called)
	}
	if !isUndef(nilObj.Get("x")) {
		t.Fatalf("nilObj.Get = %#v, want Undefined", nilObj.Get("x"))
	}
	if nilObj.Has("x") {
		t.Fatal("nilObj.Has should be false")
	}
	nilObj.Delete("x") // must not panic
	if ks := nilObj.Keys(); ks != nil {
		t.Fatalf("nilObj.Keys() = %#v, want nil", ks)
	}
	if nilObj.Len() != 0 {
		t.Fatalf("nilObj.Len() = %d, want 0", nilObj.Len())
	}
	clonedNil := nilObj.Clone()
	if clonedNil == nil || clonedNil.Len() != 0 {
		t.Fatalf("nilObj.Clone() = %#v, want empty *Obj", clonedNil)
	}

	// Spread with nil src leaves receiver intact.
	base := O("a", 1)
	if got := base.Spread(nil); got != base || base.Len() != 1 {
		t.Fatalf("Spread(nil) mutated base: len=%d", base.Len())
	}

	// Build an indexed Obj (> objIndexMin) with mixed array-index and string keys.
	o := O()
	o.Set("10", "ten")
	o.Set("2", "two")
	o.Set("0", "zero")
	for i := range objIndexMin {
		o.Set("k"+itoa(i), i)
	}
	wantLen := objIndexMin + 3
	if o.index == nil {
		t.Fatalf("expected Obj with %d keys to build map index", wantLen)
	}
	if !o.Has("10") || o.Has("missing") || o.Get("missing") != Undefined {
		t.Fatal("indexed Has/Get mismatch")
	}
	// Updating an existing key in an indexed object keeps length unchanged.
	o.Set("k0", 99)
	if o.Len() != wantLen || o.Num("k0") != 99 {
		t.Fatalf("unexpected len=%d or k0=%v after update", o.Len(), o.Get("k0"))
	}

	// Verify ECMAScript ordering via Keys() and each().
	ks := o.Keys()
	if len(ks) != wantLen || ks[0] != "0" || ks[1] != "2" || ks[2] != "10" || ks[3] != "k0" {
		t.Fatalf("unexpected Keys order: %v", ks[:5])
	}
	var visited []string
	o.each(func(k string, _ any) { visited = append(visited, k) })
	if len(visited) != wantLen || visited[0] != "0" || visited[1] != "2" || visited[2] != "10" {
		t.Fatalf("unexpected each order: %v", visited[:5])
	}

	// Clone and Spread preserve keys and index.
	cp := o.Clone()
	if cp.Len() != wantLen || cp.index == nil || cp.Str("10") != "ten" {
		t.Fatalf("Clone mismatch: len=%d index=%v", cp.Len(), cp.index != nil)
	}
	merged := O("pre", true).Spread(O("2", "override", "post", false))
	if merged.Str("2") != "override" || !merged.Bool("pre") || merged.Bool("post") {
		t.Fatalf("Spread mismatch: %s", toJSON(merged))
	}

	// Delete missing key is a no-op; Delete existing keys rebuilds and then drops index at <= objIndexMin.
	o.Delete("does-not-exist")
	if o.Len() != wantLen {
		t.Fatalf("Delete missing key changed len to %d", o.Len())
	}
	o.Delete("2") // array index while remaining > objIndexMin
	if o.Has("2") || o.Len() != wantLen-1 || o.index == nil || o.nIdx != 2 {
		t.Fatalf("Delete('2') state: has=%v len=%d indexed=%v nIdx=%d", o.Has("2"), o.Len(), o.index != nil, o.nIdx)
	}
	o.Delete("k1")
	o.Delete("k2") // drops to objIndexMin -> index cleared
	if o.Len() != objIndexMin || o.index != nil {
		t.Fatalf("expected index to be nil at len=%d, got len=%d indexed=%v", objIndexMin, o.Len(), o.index != nil)
	}
	if o.Str("10") != "ten" || o.Str("0") != "zero" {
		t.Fatalf("remaining values corrupted after Delete: 0=%q 10=%q", o.Str("0"), o.Str("10"))
	}
}

func TestIsArrayIndexBoundaries(t *testing.T) {
	cases := []struct {
		key  string
		want bool
	}{
		{"", false},
		{"0", true},
		{"00", false},
		{"01", false},
		{"-1", false},
		{"1", true},
		{"1a", false},
		{"4294967294", true},  // 2^32 - 2 (max valid array index)
		{"4294967295", false}, // 2^32 - 1 (not an array index)
		{"9999999999", false},
		{"10000000000", false}, // len > 10
	}
	for _, tc := range cases {
		if got := isArrayIndex(tc.key); got != tc.want {
			t.Fatalf("isArrayIndex(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}
}

func TestJsNumberAndStringToNumber(t *testing.T) {
	cases := []struct {
		name    string
		in      any
		want    float64
		wantNaN bool
	}{
		{name: "nil", in: nil, want: 0},
		{name: "undefined", in: Undefined, wantNaN: true},
		{name: "bool_true", in: true, want: 1},
		{name: "bool_false", in: false, want: 0},
		{name: "float64", in: 3.5, want: 3.5},
		{name: "int", in: -7, want: -7},
		{name: "int64", in: int64(42), want: 42},
		{name: "empty_array", in: []any{}, want: 0},
		{name: "single_elem_array", in: []any{" 12.5 "}, want: 12.5},
		{name: "single_elem_array_nil", in: []any{nil}, wantNaN: true},
		{name: "multi_elem_array", in: []any{1, 2}, wantNaN: true},
		{name: "object_default", in: O("a", 1), wantNaN: true},
		{name: "empty_string", in: "", want: 0},
		{name: "js_whitespace_only", in: " \t\n\u00a0\u2000\ufeff ", want: 0},
		{name: "hex_lower", in: "0x1f", want: 31},
		{name: "hex_upper", in: " 0XFF ", want: 255},
		{name: "hex_invalid", in: "0xZZ", wantNaN: true},
		{name: "octal_lower", in: "0o77", want: 63},
		{name: "octal_upper", in: "0O10", want: 8},
		{name: "octal_invalid", in: "0o8", wantNaN: true},
		{name: "binary_lower", in: "0b1010", want: 10},
		{name: "binary_upper", in: "0B11", want: 3},
		{name: "binary_invalid", in: "0b2", wantNaN: true},
		{name: "infinity", in: "Infinity", want: math.Inf(1)},
		{name: "plus_infinity", in: "+Infinity", want: math.Inf(1)},
		{name: "minus_infinity", in: "-Infinity", want: math.Inf(-1)},
		{name: "scientific", in: "-1.25e+2", want: -125},
		{name: "overflow_to_inf", in: "1e400", want: math.Inf(1)},
		{name: "reject_go_inf", in: "inf", wantNaN: true},
		{name: "reject_go_underscore", in: "1_000", wantNaN: true},
		{name: "malformed_dots", in: "1.2.3", wantNaN: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := jsNumber(tc.in)
			if tc.wantNaN {
				if !math.IsNaN(got) {
					t.Fatalf("jsNumber(%#v) = %v, want NaN", tc.in, got)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("jsNumber(%#v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseFloatJSAndParseIntJS(t *testing.T) {
	floatCases := []struct {
		name    string
		in      any
		want    float64
		wantNaN bool
	}{
		{name: "float_passthrough", in: 12.25, want: 12.25},
		{name: "int_passthrough", in: 9, want: 9},
		{name: "int64_passthrough", in: int64(-4), want: -4},
		{name: "pos_infinity", in: "  +InfinityTrail", want: math.Inf(1)},
		{name: "neg_infinity", in: "\u00a0-Infinity!", want: math.Inf(-1)},
		{name: "signed_decimal_prefix", in: " -3.14px", want: -3.14},
		{name: "leading_dot", in: ".5rem", want: 0.5},
		{name: "scientific_positive_exp", in: "1.5e+2xyz", want: 150},
		{name: "scientific_negative_exp", in: "2E-3ms", want: 0.002},
		{name: "incomplete_exponent_ignored", in: "12e+abc", want: 12},
		{name: "overflow_range", in: "1e400", want: math.Inf(1)},
		{name: "no_digits", in: "abc", wantNaN: true},
		{name: "dot_only", in: ".", wantNaN: true},
		{name: "nil_input", in: nil, wantNaN: true},
	}

	for _, tc := range floatCases {
		t.Run("parseFloatJS/"+tc.name, func(t *testing.T) {
			got := parseFloatJS(tc.in)
			if tc.wantNaN {
				if !math.IsNaN(got) {
					t.Fatalf("parseFloatJS(%#v) = %v, want NaN", tc.in, got)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("parseFloatJS(%#v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}

	if got := parseIntJS(42.9); got != 42 {
		t.Fatalf("parseIntJS(42.9) = %v, want 42", got)
	}
	if got := parseIntJS(" -007px"); got != -7 {
		t.Fatalf("parseIntJS(' -007px') = %v, want -7", got)
	}
	if !math.IsNaN(parseIntJS("xyz")) {
		t.Fatal("parseIntJS('xyz') should be NaN")
	}
	if got := parseIntOr("0", 5); got != 5 {
		t.Fatalf("parseIntOr('0', 5) = %v, want 5", got)
	}
	if got := parseIntOr("12", 5); got != 12 {
		t.Fatalf("parseIntOr('12', 5) = %v, want 12", got)
	}
}

func TestNumericFormattingAndJsStringHelpers(t *testing.T) {
	t.Run("jsRound_and_jsRoundTo", func(t *testing.T) {
		if got := jsRoundTo(1.234, 100); got != 1.23 {
			t.Fatalf("jsRoundTo(1.234, 100) = %v, want 1.23", got)
		}
		if got := jsRoundTo(1.235, 100); got != 1.24 {
			t.Fatalf("jsRoundTo(1.235, 100) = %v, want 1.24", got)
		}
		if got := jsRoundTo(-1.25, 10); got != -1.2 {
			t.Fatalf("jsRoundTo(-1.25, 10) = %v, want -1.2", got)
		}
		if got := jsRound(-0.2); got != 0 || math.Signbit(got) {
			t.Fatalf("jsRound(-0.2) = %v (signbit=%v), want +0", got, math.Signbit(got))
		}
		if !math.IsNaN(jsRound(math.NaN())) || !math.IsInf(jsRound(math.Inf(1)), 1) {
			t.Fatal("jsRound did not preserve NaN/Inf")
		}
	})

	t.Run("toFixed", func(t *testing.T) {
		cases := []struct {
			x      float64
			digits int
			want   string
		}{
			{math.NaN(), 2, "NaN"},
			{1e21, 2, "1e+21"},
			{42, 0, "42"},
			{-1.235, 2, "-1.24"},
			{0.005, 2, "0.01"},
			{0, 3, "0.000"},
			{-0.001, 2, "-0.00"},
		}
		for _, tc := range cases {
			if got := toFixed(tc.x, tc.digits); got != tc.want {
				t.Fatalf("toFixed(%v, %d) = %q, want %q", tc.x, tc.digits, got, tc.want)
			}
		}
	})

	t.Run("numToString", func(t *testing.T) {
		cases := []struct {
			in   float64
			want string
		}{
			{math.NaN(), "NaN"},
			{math.Inf(1), "Infinity"},
			{math.Inf(-1), "-Infinity"},
			{0, "0"},
			{math.Copysign(0, -1), "0"},
			{1e20, "100000000000000000000"},
			{12.34, "12.34"},
			{0.000001, "0.000001"},
			{1e-7, "1e-7"},
			{1.23e-7, "1.23e-7"},
			{1e21, "1e+21"},
			{-1.23e21, "-1.23e+21"},
		}
		for _, tc := range cases {
			if got := numToString(tc.in); got != tc.want {
				t.Fatalf("numToString(%v) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("jsString", func(t *testing.T) {
		cases := []struct {
			name string
			in   any
			want string
		}{
			{"nil", nil, "null"},
			{"undefined", Undefined, "undefined"},
			{"true", true, "true"},
			{"false", false, "false"},
			{"string", "abc", "abc"},
			{"float", 1.5, "1.5"},
			{"int", 7, "7"},
			{"int64", int64(-9), "-9"},
			{"any_slice", []any{1, nil, Undefined, "a"}, "1,,,a"},
			{"string_slice", []string{"x", "y"}, "x,y"},
			{"obj", O("a", 1), "[object Object]"},
			{"default_struct", struct{}{}, "[object Object]"},
		}
		for _, tc := range cases {
			if got := jsString(tc.in); got != tc.want {
				t.Fatalf("jsString(%s) = %q, want %q", tc.name, got, tc.want)
			}
		}
	})

	t.Run("pad2_and_strOr_and_coalesce", func(t *testing.T) {
		if got := pad2(-5); got != "-5" {
			t.Fatalf("pad2(-5) = %q, want -5", got)
		}
		if got := pad2(-12); got != "-12" {
			t.Fatalf("pad2(-12) = %q, want -12", got)
		}
		if got := pad2(0); got != "00" {
			t.Fatalf("pad2(0) = %q, want 00", got)
		}
		if got := pad2(7); got != "07" {
			t.Fatalf("pad2(7) = %q, want 07", got)
		}
		if got := pad2(23); got != "23" {
			t.Fatalf("pad2(23) = %q, want 23", got)
		}
		if got := strOr("", "fallback"); got != "fallback" {
			t.Fatalf("strOr('', 'fallback') = %q", got)
		}
		if got := strOr(42, "fallback"); got != "42" {
			t.Fatalf("strOr(42, 'fallback') = %q", got)
		}
		if got := coalesce(nil, "def"); got != "def" {
			t.Fatalf("coalesce(nil, 'def') = %v", got)
		}
		if got := coalesce(0, "def"); got != 0 {
			t.Fatalf("coalesce(0, 'def') = %v", got)
		}
	})
}

func TestWriteJSONAndWriteJSONStringBranches(t *testing.T) {
	var nilObj *Obj
	var nilAny []any

	if got := string(toJSON(nilObj)); got != "null" {
		t.Fatalf("toJSON((*Obj)(nil)) = %q, want null", got)
	}
	if got := string(toJSON(nilAny)); got != "[]" {
		t.Fatalf("toJSON(([]any)(nil)) = %q, want []", got)
	}
	if got := string(toJSON(false)); got != "false" {
		t.Fatalf("toJSON(false) = %q, want false", got)
	}
	if got := string(toJSON([][]float64{{1, 2.5}, {math.NaN()}})); got != "[[1,2.5],[null]]" {
		t.Fatalf("toJSON([][]float64) = %q", got)
	}
	if got := string(toJSON([][2]float64{{41.5, 2.4}, {0, math.Copysign(0, -1)}})); got != "[[41.5,2.4],[0,0]]" {
		t.Fatalf("toJSON([][2]float64) = %q", got)
	}
	if got := string(toJSON([]*Obj{O("a", 1), nil, O("b", 2)})); got != `[{"a":1},null,{"b":2}]` {
		t.Fatalf("toJSON([]*Obj) = %q", got)
	}
	if got := string(toJSON(rawJSON(`{"raw":true}`))); got != `{"raw":true}` {
		t.Fatalf("toJSON(rawJSON) = %q", got)
	}

	// Unsupported type must panic.
	func() {
		defer func() {
			r := recover()
			if r == nil {
				t.Fatal("expected writeJSON to panic on unsupported type")
			}
			if r != "writeJSON: unsupported type" {
				t.Fatalf("unexpected panic: %v", r)
			}
		}()
		_ = toJSON(struct{}{})
	}()

	// Control characters, quotes, backslashes, valid UTF-8, and invalid UTF-8.
	in := "\"\\\b\f\n\r\t\x00\x0b\x1fMataró" + string([]byte{0xff})
	got := string(toJSON(in))
	want := `"\"\\\b\f\n\r\t\u0000\u000b\u001fMataró` + "\ufffd\""
	if got != want {
		t.Fatalf("toJSON(control chars) =\n got: %s\nwant: %s", got, want)
	}
}

func TestAppendJSFloatAndWriteJSONFloatParity(t *testing.T) {
	negZero := math.Copysign(0, -1)
	cases := []struct {
		in       float64
		wantStr  string
		wantJSON string
	}{
		{0, "0", "0"},
		{negZero, "0", "0"},
		{math.NaN(), "NaN", "null"},
		{math.Inf(1), "Infinity", "null"},
		{math.Inf(-1), "-Infinity", "null"},
		{math.SmallestNonzeroFloat64, "5e-324", "5e-324"},
		{-math.SmallestNonzeroFloat64, "-5e-324", "-5e-324"},
		{math.MaxFloat64, "1.7976931348623157e+308", "1.7976931348623157e+308"},
		{-math.MaxFloat64, "-1.7976931348623157e+308", "-1.7976931348623157e+308"},
		{1e-7, "1e-7", "1e-7"},
		{-1e-7, "-1e-7", "-1e-7"},
		{9.999999e-7, "9.999999e-7", "9.999999e-7"},
		{1e-6, "0.000001", "0.000001"},
		{-1e-6, "-0.000001", "-0.000001"},
		{1.23e-6, "0.00000123", "0.00000123"},
		{1e-5, "0.00001", "0.00001"},
		{0.1, "0.1", "0.1"},
		{1, "1", "1"},
		{-42, "-42", "-42"},
		{1e20, "100000000000000000000", "100000000000000000000"},
		{-1e20, "-100000000000000000000", "-100000000000000000000"},
		{1e21, "1e+21", "1e+21"},
		{-1e21, "-1e+21", "-1e+21"},
		{1.23e21, "1.23e+21", "1.23e+21"},
		{-1.23e21, "-1.23e+21", "-1.23e+21"},
		{41.5388, "41.5388", "41.5388"},
		{2.4445, "2.4445", "2.4445"},
		{-41.53881, "-41.53881", "-41.53881"},
	}

	for _, tc := range cases {
		var scratch [32]byte
		gotAppend := string(appendJSFloat(scratch[:0], tc.in))
		gotNum := numToString(tc.in)
		if gotAppend != tc.wantStr || gotNum != tc.wantStr {
			t.Fatalf("float %g: appendJSFloat=%q numToString=%q want=%q", tc.in, gotAppend, gotNum, tc.wantStr)
		}

		// Preserves existing prefix bytes in dst.
		prefixed := append([]byte("v="), make([]byte, 0, 32)...)
		if got := string(appendJSFloat(prefixed, tc.in)); got != "v="+tc.wantStr {
			t.Fatalf("appendJSFloat with prefix for %g = %q, want %q", tc.in, got, "v="+tc.wantStr)
		}

		var buf bytes.Buffer
		writeJSONFloat(&buf, tc.in)
		if buf.String() != tc.wantJSON {
			t.Fatalf("writeJSONFloat(%g) = %q, want %q", tc.in, buf.String(), tc.wantJSON)
		}
	}

	// Verify writeJSONFloat performs zero heap allocations on a pre-grown buffer.
	var pre bytes.Buffer
	pre.Grow(256)
	allocs := testing.AllocsPerRun(100, func() {
		pre.Reset()
		writeJSONFloat(&pre, 41.5388)
		writeJSONFloat(&pre, 2.4445)
		writeJSONFloat(&pre, 1e-6)
		writeJSONFloat(&pre, 1e21)
	})
	if allocs != 0 {
		t.Fatalf("writeJSONFloat allocated %.1f times per run, want 0", allocs)
	}
}

func TestToJSONPoolOwnershipPanicAndOversizeCap(t *testing.T) {
	// Owned slices must not alias each other across consecutive toJSON calls.
	first := toJSON(O("a", 1, "b", int64(math.MinInt64), "c", []int{-5, 0, 42}, "d", []float64{41.5, math.NaN(), math.Copysign(0, -1)}))
	firstCopy := append([]byte(nil), first...)
	second := toJSON(O("x", "overwrite-buffer-contents-with-different-bytes"))
	if !bytes.Equal(first, firstCopy) {
		t.Fatalf("first toJSON result mutated by subsequent call:\n got: %s\nwant: %s", first, firstCopy)
	}
	if string(first) != `{"a":1,"b":-9223372036854775808,"c":[-5,0,42],"d":[41.5,null,0]}` {
		t.Fatalf("unexpected integer/float JSON: %s", first)
	}
	if string(second) != `{"x":"overwrite-buffer-contents-with-different-bytes"}` {
		t.Fatalf("unexpected second JSON: %s", second)
	}

	// Oversized payload (> jsonBufMaxCap) must serialize accurately and not be retained in the pool.
	big := strings.Repeat("x", jsonBufMaxCap+1024)
	bigJSON := toJSON(big)
	if len(bigJSON) != len(big)+2 {
		t.Fatalf("oversized toJSON len = %d, want %d", len(bigJSON), len(big)+2)
	}
	pooled := jsonBufPool.Get().(*bytes.Buffer)
	if pooled.Cap() > jsonBufMaxCap {
		t.Fatalf("oversized buffer retained in jsonBufPool: cap=%d > max=%d", pooled.Cap(), jsonBufMaxCap)
	}
	jsonBufPool.Put(pooled)
}

func TestObjDeleteInPlaceAndIndexUpdate(t *testing.T) {
	total := objIndexMin + 8
	o := O()
	for i := 0; i < total; i++ {
		o.Set("k"+itoa(i), "val-"+itoa(i))
	}
	if o.index == nil {
		t.Fatalf("expected Obj with %d keys to have map index", total)
	}
	origCap := cap(o.kvs)
	origIndexPtr := reflect.ValueOf(o.index).Pointer()

	// Delete middle key while remaining > objIndexMin: updates index in place without reallocating map or slice.
	o.Delete("k5")
	if o.Has("k5") || o.Len() != total-1 {
		t.Fatalf("Delete('k5') failed: has=%v len=%d", o.Has("k5"), o.Len())
	}
	if reflect.ValueOf(o.index).Pointer() != origIndexPtr {
		t.Fatal("Obj.Delete reallocated o.index map instead of updating in place")
	}
	if cap(o.kvs) != origCap {
		t.Fatalf("Obj.Delete changed kvs cap from %d to %d", origCap, cap(o.kvs))
	}
	// Vacated tail slot in backing array must be zeroed.
	backing := o.kvs[:cap(o.kvs)]
	if backing[len(o.kvs)] != (objKV{}) {
		t.Fatalf("vacated tail slot not cleared: %#v", backing[len(o.kvs)])
	}
	// All shifted keys must resolve to their exact values and preserve order.
	for i := 0; i < total; i++ {
		if i == 5 {
			continue
		}
		k := "k" + itoa(i)
		if got := o.Str(k); got != "val-"+itoa(i) {
			t.Fatalf("o.Str(%q) = %q, want %q", k, got, "val-"+itoa(i))
		}
	}

	// Steady-state Delete + Set churn must not grow backing slice or reallocate map.
	for round := 0; round < 50; round++ {
		k := "churn-" + itoa(round)
		o.Set(k, round)
		if o.Len() != total {
			t.Fatalf("round %d: len=%d, want %d", round, o.Len(), total)
		}
		o.Delete(k)
		if o.Len() != total-1 {
			t.Fatalf("round %d: len=%d after delete, want %d", round, o.Len(), total-1)
		}
	}
	if cap(o.kvs) != origCap {
		t.Fatalf("steady-state churn grew kvs cap from %d to %d", origCap, cap(o.kvs))
	}
	if reflect.ValueOf(o.index).Pointer() != origIndexPtr {
		t.Fatal("steady-state churn reallocated o.index map")
	}

	// Deleting down to <= objIndexMin drops o.index.
	for o.Len() > objIndexMin {
		o.Delete(o.kvs[0].k)
	}
	if o.index != nil {
		t.Fatalf("expected o.index == nil at len=%d", o.Len())
	}
}

func TestObjIndexThresholdForVehicleAndLargeObjects(t *testing.T) {
	// Vehicle-sized objects (28 keys) must stay unindexed across Set, Clone, and snapshotVehicleForIPC.
	veh := O("latitude", 41.54, "longitude", 2.44)
	for i := 0; i < 24; i++ {
		veh.Set("f"+itoa(i), i)
	}
	if veh.Len() != 26 || veh.index != nil {
		t.Fatalf("26-key vehicle should not build index: len=%d indexed=%v", veh.Len(), veh.index != nil)
	}
	snap := snapshotVehicleForIPC(veh)
	if snap.Len() != 28 || snap.index != nil || !snap.fleetSnapshot {
		t.Fatalf("28-key vehicle snapshot should stay unindexed: len=%d indexed=%v fleetSnapshot=%v", snap.Len(), snap.index != nil, snap.fleetSnapshot)
	}
	if snap.Num("lat") != 41.54 || snap.Num("lon") != 2.44 {
		t.Fatalf("snapshot lat/lon normalization failed: lat=%v lon=%v", snap.Get("lat"), snap.Get("lon"))
	}
	if cloned := snap.Clone(); cloned.Len() != 28 || cloned.index != nil {
		t.Fatalf("cloned 28-key vehicle should stay unindexed: len=%d indexed=%v", cloned.Len(), cloned.index != nil)
	}

	// Objects at exactly objIndexMin stay unindexed; objIndexMin+1 allocates o.index.
	o := O()
	for i := 0; i < objIndexMin; i++ {
		o.Set("k"+itoa(i), i)
	}
	if o.Len() != objIndexMin || o.index != nil {
		t.Fatalf("Obj at objIndexMin (%d) should stay unindexed: len=%d indexed=%v", objIndexMin, o.Len(), o.index != nil)
	}
	o.Set("overflow", true)
	if o.Len() != objIndexMin+1 || o.index == nil {
		t.Fatalf("Obj at objIndexMin+1 (%d) should allocate index: len=%d indexed=%v", objIndexMin+1, o.Len(), o.index != nil)
	}
	largeSnap := snapshotVehicleForIPC(o)
	if largeSnap.index == nil || !largeSnap.fleetSnapshot {
		t.Fatalf("large snapshot (> objIndexMin) should build index before fleetSnapshot=true: indexed=%v fleetSnapshot=%v", largeSnap.index != nil, largeSnap.fleetSnapshot)
	}
}

func TestJSMapDeleteAndDeleteOldestCompaction(t *testing.T) {
	// 1. DeleteOldest clears evicted slots, compacts when unused head reaches half backing cap,
	// and avoids backing-array growth on steady-state churn.
	m := newJSMap()
	const cacheSize = 64
	for i := 0; i < cacheSize; i++ {
		m.Set("k"+itoa(i), i)
	}
	steadyCap := cap(m.keys)

	for i := cacheSize; i < cacheSize+1000; i++ {
		if !m.DeleteOldest() {
			t.Fatalf("DeleteOldest returned false at iteration %d", i)
		}
		// Evicted slot must be cleared immediately.
		if m.head > 0 && m.keys[m.head-1] != "" {
			t.Fatalf("evicted slot %d not cleared: %q", m.head-1, m.keys[m.head-1])
		}
		m.Set("k"+itoa(i), i)
		if m.Len() != cacheSize {
			t.Fatalf("Len() = %d, want %d", m.Len(), cacheSize)
		}
	}
	if cap(m.keys) != steadyCap {
		t.Fatalf("steady-state DeleteOldest+Set churn grew backing cap from %d to %d", steadyCap, cap(m.keys))
	}
	// Verify insertion order of remaining keys.
	gotKeys := m.Keys()
	if len(gotKeys) != cacheSize || gotKeys[0] != "k1000" || gotKeys[cacheSize-1] != "k1063" {
		t.Fatalf("unexpected keys after churn: len=%d first=%q last=%q", len(gotKeys), gotKeys[0], gotKeys[len(gotKeys)-1])
	}

	// Draining past half capacity compacts m.keys in place and clears tail slots.
	for i := 0; i < cacheSize/2+1; i++ {
		if !m.DeleteOldest() {
			t.Fatalf("DeleteOldest failed at drain step %d", i)
		}
	}
	if m.head*2 >= cap(m.keys) {
		t.Fatalf("expected head compaction, got head=%d cap=%d", m.head, cap(m.keys))
	}
	fullBacking := m.keys[:cap(m.keys)]
	for i := 0; i < m.head; i++ {
		if fullBacking[i] != "" {
			t.Fatalf("uncompacted head slot %d not cleared: %q", i, fullBacking[i])
		}
	}
	for i := len(m.keys); i < len(fullBacking); i++ {
		if fullBacking[i] != "" {
			t.Fatalf("vacated tail slot %d not cleared: %q", i, fullBacking[i])
		}
	}

	// 2. Delete (head, middle, tail, missing) preserves order, clears vacated slots, and avoids growth.
	m2 := newJSMap()
	for i := 0; i < 32; i++ {
		m2.Set("m"+itoa(i), i)
	}
	m2Cap := cap(m2.keys)
	if m2.Delete("missing") {
		t.Fatal("Delete('missing') should return false")
	}
	if !m2.Delete("m0") || !m2.Delete("m15") || !m2.Delete("m31") {
		t.Fatal("Delete of existing keys returned false")
	}
	if m2.Len() != 29 {
		t.Fatalf("m2.Len() = %d, want 29", m2.Len())
	}
	ks := m2.Keys()
	if ks[0] != "m1" || ks[len(ks)-1] != "m30" {
		t.Fatalf("unexpected m2 keys after Delete: first=%q last=%q", ks[0], ks[len(ks)-1])
	}
	// Steady-state Delete(middle) + Set churn must not grow backing array.
	for round := 0; round < 100; round++ {
		k := "mid-" + itoa(round)
		m2.Set(k, round)
		if !m2.Delete(k) {
			t.Fatalf("Delete(%q) returned false", k)
		}
	}
	if cap(m2.keys) != m2Cap {
		t.Fatalf("steady-state Delete+Set churn grew cap from %d to %d", m2Cap, cap(m2.keys))
	}
	backing2 := m2.keys[:cap(m2.keys)]
	for i := len(m2.keys); i < len(backing2); i++ {
		if backing2[i] != "" {
			t.Fatalf("m2 vacated tail slot %d not cleared: %q", i, backing2[i])
		}
	}
}
