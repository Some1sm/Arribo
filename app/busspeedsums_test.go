package main

import "testing"

func TestBusSumsLimit(t *testing.T) {
	b := newBusSums()
	one := speedKey{AgencyID: "a", Line: "1", From: "A", To: "B", Date: "2026-12-21"}
	two := one
	two.To = "C"
	if !b.add(one, speedSum{Runs: 1}, 1) || b.add(two, speedSum{Runs: 1}, 1) || !b.add(one, speedSum{Runs: 2}, 1) {
		t.Fatal("a full store takes more of what it has and nothing new")
	}
	if k, ok := b.find(one); !ok || b.m[k].runs != 3 || len(b.m) != 1 || len(b.texts) != 3 {
		t.Errorf("%+v, texts %q", b.m, b.texts)
	}
}
