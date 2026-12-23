package main

import (
	"strings"
	"testing"
)

func TestOrderSearchResults(t *testing.T) {
	line := func(code string) []any { return []any{O("type", "line", "lineCode", code)} }
	stop := func(name string) []any { return []any{O("type", "stop", "stopName", name)} }
	order := func(q string) string {
		out := orderSearchResults(q, line("L1"), line("e11.1"), stop("Rodalies"), stop("Granollers"))
		var kinds []string
		for _, x := range out {
			kinds = append(kinds, jsString(x.(*Obj).Get("type")))
		}
		return strings.Join(kinds, " ")
	}
	for _, q := range []string{"L1", "l1", "1", "C-10", "c 10", "E11.1", "R4", "603"} {
		if got := order(q); got != "line line stop stop" {
			t.Errorf("a line code %q: got %s", q, got)
		}
	}
	for _, q := range []string{"Rodalies", "Mataró", "Granollers", "plaça 1 de maig", "Sant Joan"} {
		if got := order(q); got != "stop stop line line" {
			t.Errorf("a name %q: got %s", q, got)
		}
	}
	// A code without a number is one only when a line found has it.
	if out := orderSearchResults("sf", nil, line("SF"), nil, stop("Sfax")); out[0].(*Obj).Get("type") != "line" {
		t.Error("the code of a line found leads")
	}
}
