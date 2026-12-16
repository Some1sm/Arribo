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
