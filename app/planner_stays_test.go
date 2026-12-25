package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func cityTrips(t *testing.T, r *TransitRouter, from, to, date, clock, preference string) []any {
	t.Helper()
	res, err := r.planJourney(nil, from, to, planOptions{departureDate: date, departureTime: clock, preference: preference, avisos: []any{}})
	if err != nil {
		t.Fatal(err)
	}
	addCityAround(res, float64(instantOf(t, date, clock)))
	return res.Arr("itineraries")
}

func instantOf(t *testing.T, date, clock string) int64 {
	t.Helper()
	at, err := requestedInstant(date, clock, 0)
	if err != nil {
		t.Fatal(err)
	}
	return int64(at)
}

func clockAt(t *testing.T, at any) string {
	t.Helper()
	ms, ok := parseDateJS(jsString(at))
	if !ok {
		t.Fatalf("time %v", at)
	}
	return madridTime(ms).Format("15:04")
}

// L1 gets to the hospital at 13:17 and leaves at 13:17: the planner used to send one off
// it to wait 36 minutes for the next.
func TestWhoGoesRoundTheEndOfTheLineStaysOnTheBus(t *testing.T) {
	r := newMataroTestRouter(t)
	for _, preference := range []string{"fastest", "direct_only"} {
		var it *Obj
		for _, x := range cityTrips(t, r, "Roca Blanca", "Cirera", "2026-12-25", "12:48", preference) {
			if o := x.(*Obj); strings.Contains(o.Str("id"), "1:1:1029:1001|1:0:1001:1003") {
				it = o
			}
		}
		if it == nil {
			t.Fatalf("%s: no trip round the hospital", preference)
		}
		legs := it.Arr("legs")
		on, change := legs[1].(*Obj), it.Arr("connections")[0].(*Obj)
		if it.Get("type") != "direct" || it.Num("transfersCount") != 0 || on.Get("staysOn") != true || legs[0].(*Obj).Has("staysOn") {
			t.Errorf("%s: %s", preference, toJSON(it))
		}
		if board := clockAt(t, on.Get("boardAt")); board != "13:17" {
			t.Errorf("%s: goes on at %s", preference, board)
		}
		if gets := clockAt(t, it.Get("arrivalAt")); gets < "13:18" || gets > "13:24" {
			t.Errorf("%s: arrives at %s", preference, gets)
		}
		if change.Get("atRisk") != false || change.Num("needSeconds") != 0 || change.Num("minutes") > 3 {
			t.Errorf("%s: %s", preference, toJSON(change))
		}
		if next := it.ObjAt("nextOne"); next == nil || clockAt(t, next.Get("departAt")) != "13:38" || clockAt(t, next.Get("arrivalAt")) > "14:00" {
			t.Errorf("%s: next %s", preference, toJSON(next))
		}
	}
}

// Every line, both ends, a working day and a holiday: with its timetable alone one always
// goes on, and never before getting there.
func TestEveryLineGoesOnAtItsEnds(t *testing.T) {
	r := newMataroTestRouter(t)
	for _, date := range []string{"2026-12-22", "2026-12-25"} {
		for _, a := range r.routesGraph {
			b := r.routesByKey[a.lineID+":"+map[string]string{"0": "1", "1": "0"}[a.direction]]
			if b == nil {
				t.Fatalf("line %s has one direction", a.lineID)
			}
			c := cachedCandidate{isTransfer: true, r1: a, s1Start: len(a.stops) - 3, s1End: len(a.stops) - 1, r2: b, s2End: 2}
			if !c.turnsRound() {
				t.Errorf("L%s %s does not turn round", a.lineID, a.direction)
				continue
			}
			x := newJourneyTimes(r.t, nil, float64(instantOf(t, date, "11:00")), false)
			j := &journey{legs: []journeyLeg{
				{lineID: a.lineID, direction: a.direction, fromID: a.stops[c.s1Start].id, toID: a.stops[c.s1End].id, fallbackSec: 180},
				{lineID: b.lineID, direction: b.direction, fromID: b.stops[0].id, toID: b.stops[2].id, fallbackSec: 180, turns: true},
			}}
			if !x.time(j) {
				t.Errorf("%s L%s %s: no trip", date, a.lineID, a.direction)
				continue
			}
			if there := j.legs[0].departAt + j.legs[0].rideSec*1000; j.legs[1].departAt < there {
				t.Errorf("%s L%s: goes on %v s before it gets there", date, a.lineID, (there-j.legs[1].departAt)/1000)
			}
			if j.legs[1].stays != (j.transfers == 0) {
				t.Errorf("%s L%s: %+v", date, a.lineID, j)
			}
		}
	}
}

func TestALateBusStillGoesOn(t *testing.T) {
	r := newMataroTestRouter(t)
	at := func(clock string) float64 { return float64(instantOf(t, "2026-12-25", clock)) }
	x := newJourneyTimes(r.t, nil, at("12:48"), false)
	leg := journeyLeg{lineID: "1", direction: "0", fromID: "1001", toID: "1003", fallbackSec: 180, turns: true}
	// Due at 13:17 and nine minutes late: the 13:17 waits for it, for it is the same bus.
	if !x.stay(&journeyLeg{lineID: "1", direction: "1", hasLate: true, lateSec: 540}, &leg, at("13:26")) || leg.departAt != at("13:26") {
		t.Errorf("late: %+v", leg)
	}
	// The next one is 25 minutes away: another bus.
	if x.stay(&journeyLeg{lineID: "1", direction: "1"}, &leg, at("13:28")) {
		t.Errorf("the 13:53 is not the bus that came at 13:28: %+v", leg)
	}
	// At night none goes on.
	if x.stay(&journeyLeg{lineID: "1", direction: "1"}, &leg, float64(instantOf(t, "2026-12-26", "02:00"))) {
		t.Errorf("at night: %+v", leg)
	}
}

// A change somewhere else, or to another line, is still one.
func TestOtherChangesAreStillChanges(t *testing.T) {
	r := newMataroTestRouter(t)
	in, out, other := r.routesByKey["1:1"], r.routesByKey["1:0"], r.routesByKey["4:0"]
	end := len(in.stops) - 1
	for name, c := range map[string]cachedCandidate{
		"another line":       {isTransfer: true, r1: in, s1End: end, r2: other},
		"before the end":     {isTransfer: true, r1: in, s1End: end - 1, r2: out},
		"after its start":    {isTransfer: true, r1: in, s1End: end, r2: out, s2Start: 1},
		"the same direction": {isTransfer: true, r1: in, s1End: end, r2: in},
		"a direct one":       {r1: in, s1End: end},
	} {
		if c.turnsRound() {
			t.Errorf("%s: taken for the same bus", name)
		}
	}
	for _, x := range cityTrips(t, r, "Roca Blanca", "Parc Central", "2026-12-22", "10:00", "direct_only") {
		if it := x.(*Obj); it.Num("transfersCount") != 0 {
			t.Errorf("a change without changes: %s", toJSON(it))
		}
	}
}

func TestPlanLiveKeepsOneOnTheBus(t *testing.T) {
	s, _, _ := newRouteMatrixServers(t)
	pollerWith(t, "renfe_rodalies", map[string]int32{"late": 420}, nil)
	at := nowMs() / 60000 * 60000
	ride := func(id string, board, alight int64, stays bool) *Obj {
		return O("agencyId", "renfe_rodalies", "tripId", id, "boardAt", isoString(board), "alightAt", isoString(alight), "staysOn", stays)
	}
	for _, stays := range []bool{true, false} {
		q := url.QueryEscape(string(toJSON([]any{ride("late", at, at+600000, false), ride("x", at+660000, at+900000, stays)})))
		o := decodeObj(t, serveReq(s, http.MethodGet, "/api/plan/live?trip="+q, nil).Body.Bytes())
		if o.Get("missed") != !stays {
			t.Errorf("stays %v: %s", stays, toJSON(o))
		}
		on := o.Arr("legs")[1].(*Obj)
		if stays && (on.Str("boardAt") != isoString(at+1020000) || on.Str("alightAt") != isoString(at+1260000)) {
			t.Errorf("goes on seven minutes late: %s", toJSON(on))
		}
	}
}

// Next to a bus that goes straight there, the one round the end of its line is shown
// when it is good for something, and then no journey with a change is needed.
func TestRoundTheEndNextToADirectBus(t *testing.T) {
	trip := func(arrive, walk, transfers float64, lines ...string) *journey {
		j := &journey{arriveAt: arrive * 60000, walkMeters: walk, transfers: transfers}
		for _, l := range lines {
			j.legs = append(j.legs, journeyLeg{lineID: l})
		}
		return j
	}
	straight, change := trip(20, 200, 0, "2"), trip(40, 0, 1, "3", "1")
	for name, c := range map[string]struct {
		round *journey
		want  string
	}{
		"walks less":       {trip(36, 0, 0, "1", "1"), "2 1->1"},
		"good for nothing": {trip(36, 240, 0, "1", "1"), "2 3->1"},
	} {
		var got []string
		for _, j := range selectFinalItineraries([]*journey{straight, c.round, change, trip(41, 0, 0, "4", "4")})[:2] {
			got = append(got, j.signature())
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s: %s, want %s", name, s, c.want)
		}
	}
}
