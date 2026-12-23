package main

import (
	"slices"
	"testing"
)

func twinLeg(agency, line string, board, alight int64) railLeg {
	return railLeg{Agency: agency, Line: line, Trip: line, BoardStop: "a", AlightStop: "b", BoardKey: agency + "a", AlightKey: agency + "b",
		BoardLat: 41.67, BoardLon: 2.79, AlightLat: 41.70, AlightLon: 2.84, Board: board, Alight: alight,
		Twin: agency == gencatBusAgencyID}
}

func twinEnds() (origins, dests map[string]railEnd) {
	origins, dests = map[string]railEnd{}, map[string]railEnd{}
	for _, ag := range []string{gencatBusAgencyID, movCostaAgencyID} {
		origins[ag+"\x00a"] = railEnd{Agency: ag, StopID: "a"}
		dests[ag+"\x00b"] = railEnd{Agency: ag, StopID: "b"}
	}
	return origins, dests
}

func legLines(legs []railLeg) (out []string) {
	for _, l := range legs {
		out = append(out, l.Line)
	}
	return out
}

// A line published by its operator and by the Generalitat: the same bus is
// there once, and one that only the Generalitat has is kept.
func TestSettleTwins(t *testing.T) {
	_, dests := twinEnds()
	sure := twinLeg(movCostaAgencyID, "L1", 36000, 37800)
	same, other := twinLeg(gencatBusAgencyID, "same", 36000+railSameBusSec, 36900), twinLeg(gencatBusAgencyID, "other", 36000+railSameBusSec+1, 37000)
	early := twinLeg(gencatBusAgencyID, "early", 36000-railSameBusSec, 36100)
	unsure := other
	unsure.Line, unsure.Unsure = "unsure", true
	onward := unsure
	onward.Line, onward.AlightStop = "onward", "c"
	elsewhere := same
	elsewhere.Line, elsewhere.AlightLat = "elsewhere", 41.71
	got := legLines(settleTwins([]railLeg{same, sure, other, unsure, onward, elsewhere, early}, dests))
	if want := []string{"L1", "other", "unsure", "elsewhere"}; !slices.Equal(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
	if got := settleTwins([]railLeg{sure}, dests); len(got) != 1 {
		t.Fatalf("without twins: %v", got)
	}
}

// An unsure bus is offered apart, only without changes and only when it gets
// there before every sure journey.
func TestUnsureBusesAreSetApart(t *testing.T) {
	origins, dests := twinEnds()
	late := twinLeg(movCostaAgencyID, "L1", 38000, 39800)
	unsure := func(line string, board, alight int64) railLeg {
		l := twinLeg(gencatBusAgencyID, line, board, alight)
		l.Unsure = true
		return l
	}
	plan := func(first ...railLeg) (sure, all []string) {
		s, a := combineRailAside(first, nil, origins, dests, 36000, 80, 2000, "fastest")
		for _, it := range s {
			sure = append(sure, it.Legs[0].Line)
		}
		for _, it := range a {
			all = append(all, it.Legs[0].Line)
		}
		return sure, all
	}
	sure, all := plan(late, unsure("L0168", 37000, 37600), unsure("second", 37100, 37700))
	if !slices.Equal(sure, []string{"L1"}) || !slices.Equal(all, []string{"L0168", "L1"}) {
		t.Fatalf("sure %v, all %v", sure, all)
	}
	if _, all = plan(late, unsure("later", 39000, 39700)); !slices.Equal(all, []string{"L1"}) {
		t.Fatalf("no sooner than the sure one: %v", all)
	}
	if sure, all = plan(unsure("only", 37000, 37600)); len(sure) != 0 || !slices.Equal(all, []string{"only"}) {
		t.Fatalf("nothing else: sure %v, all %v", sure, all)
	}
}

func TestSetAside(t *testing.T) {
	itin := func(agency, line string, unconfirmed bool) *Obj {
		leg := O("agencyId", agency, "lineCode", line)
		if unconfirmed {
			leg.Set("unconfirmed", true)
		}
		return O("legs", []any{leg})
	}
	codes := func(plan *Obj, key string) (out []string) {
		for _, x := range plan.Arr(key) {
			out = append(out, x.(*Obj).Arr("legs")[0].(*Obj).Str("lineCode"))
		}
		return out
	}
	r11, ave, l0168 := itin("renfe_rodalies", "R11", false), itin(renfeLDAgencyID, "AVEF", false), itin(gencatBusAgencyID, "L0168", true)
	plan := O("itineraries", []any{ave, r11, l0168}, "count", 3.0)
	setAside(plan)
	if !slices.Equal(codes(plan, "itineraries"), []string{"R11"}) || !slices.Equal(codes(plan, "toCheck"), []string{"AVEF", "L0168"}) || plan.Num("count") != 1 {
		t.Fatalf("plan %s", toJSON(plan))
	}
	plan = O("itineraries", []any{ave}, "count", 1.0)
	setAside(plan)
	if !slices.Equal(codes(plan, "itineraries"), []string{"AVEF"}) || plan.Has("toCheck") {
		t.Fatalf("nothing else: %s", toJSON(plan))
	}
}

// Only a line that goes from the first place to the second joins them, and
// Lleida's interurban lines do not count: the planner has no timetable of them.
func TestRailCoverJoins(t *testing.T) {
	stop := func(lat float64) *rtLineStop { return &rtLineStop{Lat: lat, Lon: 0.6} }
	path := func(code string, lats ...float64) *rtLineProfile {
		d := rtLineDirection{}
		for _, lat := range lats {
			d.Stops = append(d.Stops, stop(lat))
		}
		return &rtLineProfile{Code: code, Directions: []rtLineDirection{d}}
	}
	c := &railCover{near: map[string][]coverSpan{}, op: &rtCatalogOp{AgencyID: movLleidaAgencyID, Profiles: map[string]*rtLineProfile{
		"1": path("1", 41.60, 41.61, 41.62), "2": path("2", 41.62, 41.63), "122": path("122", 41.60, 41.50),
	}}}
	at := func(id string, lat float64) railStop { return railStop{id: id, lat: lat, lon: 0.6} }
	a, b, d, far := at("a", 41.601), at("b", 41.619), at("d", 41.63), at("far", 41.50)
	for _, x := range []struct {
		from, to railStop
		want     bool
	}{{a, b, true}, {b, a, false}, {a, d, false}, {b, d, true}, {a, far, false}} {
		if got := c.joins(gencatBusAgencyID, x.from, x.to); got != x.want {
			t.Errorf("%s to %s: %v", x.from.id, x.to.id, got)
		}
	}
	if !(*railCover)(nil).joins(gencatBusAgencyID, a, b) {
		t.Error("lines not loaded: hidden as before")
	}
}
