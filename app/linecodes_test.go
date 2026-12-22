package main

import "testing"

func TestRenamedLines(t *testing.T) {
	for in, want := range map[string]string{
		"atm_urban:TDB-U1": "atm_urban:TRD-U1",
		"atm_urban:tdb-u1": "atm_urban:TRD-U1",
		"atm_urban:TRD-L2": "atm_urban:TDB-L2",
		"atm_urban:TDB-L2": "atm_urban:TDB-L2",
		"atm_urban:TRD-U1": "atm_urban:TRD-U1",
		"3":                "3",
		"fgc:L6":           "fgc:L6",
	} {
		if got := currentLineRef(in); got != want {
			t.Errorf("currentLineRef(%q) = %q, want %q", in, got, want)
		}
	}
	for old, now := range renamedLineRefs {
		if currentLineRef(now) != now {
			t.Errorf("%q renames to %q, which is renamed again", old, now)
		}
	}
	var got any
	handler := renamedLine(func(q *xreq, _ *xres) error { got = q.params.Get("lineId"); return nil })
	if err := handler(&xreq{params: O("lineId", "atm_urban:TDB-Citybus")}, nil); err != nil || got != "atm_urban:TRD-Citybus" {
		t.Errorf("handler saw %v (%v)", got, err)
	}
}
