package main

import (
	"bytes"
	"math"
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

	// Build an indexed Obj (> objIndexMin = 16) with mixed array-index and string keys.
	o := O()
	o.Set("10", "ten")
	o.Set("2", "two")
	o.Set("0", "zero")
	for i := range 16 {
		o.Set("k"+itoa(i), i)
	}
	if o.index == nil {
		t.Fatal("expected Obj with 19 keys to build map index")
	}
	if !o.Has("10") || o.Has("missing") || o.Get("missing") != Undefined {
		t.Fatal("indexed Has/Get mismatch")
	}
	// Updating an existing key in an indexed object keeps length unchanged.
	o.Set("k0", 99)
	if o.Len() != 19 || o.Num("k0") != 99 {
		t.Fatalf("unexpected len=%d or k0=%v after update", o.Len(), o.Get("k0"))
	}

	// Verify ECMAScript ordering via Keys() and each().
	ks := o.Keys()
	if len(ks) != 19 || ks[0] != "0" || ks[1] != "2" || ks[2] != "10" || ks[3] != "k0" {
		t.Fatalf("unexpected Keys order: %v", ks[:5])
	}
	var visited []string
	o.each(func(k string, _ any) { visited = append(visited, k) })
	if len(visited) != 19 || visited[0] != "0" || visited[1] != "2" || visited[2] != "10" {
		t.Fatalf("unexpected each order: %v", visited[:5])
	}

	// Clone and Spread preserve keys and index.
	cp := o.Clone()
	if cp.Len() != 19 || cp.index == nil || cp.Str("10") != "ten" {
		t.Fatalf("Clone mismatch: len=%d index=%v", cp.Len(), cp.index != nil)
	}
	merged := O("pre", true).Spread(O("2", "override", "post", false))
	if merged.Str("2") != "override" || !merged.Bool("pre") || merged.Bool("post") {
		t.Fatalf("Spread mismatch: %s", toJSON(merged))
	}

	// Delete missing key is a no-op; Delete existing keys rebuilds and then drops index at <= 16.
	o.Delete("does-not-exist")
	if o.Len() != 19 {
		t.Fatalf("Delete missing key changed len to %d", o.Len())
	}
	o.Delete("2") // array index while remaining > 16
	if o.Has("2") || o.Len() != 18 || o.index == nil || o.nIdx != 2 {
		t.Fatalf("Delete('2') state: has=%v len=%d indexed=%v nIdx=%d", o.Has("2"), o.Len(), o.index != nil, o.nIdx)
	}
	o.Delete("k1")
	o.Delete("k2") // drops to 16 -> index cleared
	if o.Len() != 16 || o.index != nil {
		t.Fatalf("expected index to be nil at len=16, got len=%d indexed=%v", o.Len(), o.index != nil)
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
