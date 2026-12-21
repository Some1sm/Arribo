package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParsePlanQuery(t *testing.T) {
	now := float64(localTimeToUtcDate(2026, 4, 12, 8, 0, 0)) // 2026-05-12 08:00 Europe/Madrid

	makeReq := func(rawQuery string) *xreq {
		r := httptest.NewRequest(http.MethodGet, "/api/mataro/plan?"+rawQuery, nil)
		qObj := O()
		for k, vals := range r.URL.Query() {
			if len(vals) > 0 {
				qObj.Set(k, vals[0])
			}
		}
		return &xreq{r: r, query: qObj}
	}

	// Backwards-compatible depart_at
	pq, err := parsePlanQuery(makeReq("departureDate=2026-05-12&departureTime=08:30"), now)
	if err != nil {
		t.Fatalf("depart_at parse failed: %v", err)
	}
	if pq.timeMode != "depart_at" || pq.hasModeFilt {
		t.Fatalf("unexpected depart_at params: %+v", pq)
	}

	// Arrive-by with explicit arrivalDate/arrivalTime and modes with train alias
	pq, err = parsePlanQuery(makeReq("timeMode=arrive_by&arrivalDate=2026-05-12&arrivalTime=09:00&modes=train,metro"), now)
	if err != nil {
		t.Fatalf("arrive_by parse failed: %v", err)
	}
	if pq.timeMode != "arrive_by" {
		t.Fatalf("expected timeMode=arrive_by, got %q", pq.timeMode)
	}
	if !pq.hasModeFilt || !pq.modes["rail"] || !pq.modes["metro"] || pq.modes["bus"] || pq.modes["tram"] {
		t.Fatalf("unexpected modes: %+v", pq.modes)
	}
	wantTarget := float64(localTimeToUtcDate(2026, 4, 12, 9, 0, 0))
	if pq.targetMs != wantTarget {
		t.Fatalf("targetMs=%v want=%v", pq.targetMs, wantTarget)
	}

	// Invalid timeMode rejected
	if _, err := parsePlanQuery(makeReq("timeMode=teleport"), now); err == nil {
		t.Fatalf("expected error for invalid timeMode")
	}

	// Invalid modes rejected
	if _, err := parsePlanQuery(makeReq("modes=bus,helicopter"), now); err == nil {
		t.Fatalf("expected error for invalid mode")
	}

	// Nonexistent Europe/Madrid spring-forward time rejected (2026-03-29 02:30)
	if _, err := parsePlanQuery(makeReq("timeMode=arrive_by&arrivalDate=2026-03-29&arrivalTime=02:30"), now); err == nil {
		t.Fatalf("expected error for nonexistent spring-forward DST time")
	}
}

func TestBusArriveByAndModeFilter(t *testing.T) {
	w := newWorld("test-arrive-by")
	router := newMataroTestRouter(t)

	targetMs := localTimeToUtcDate(2026, 4, 12, 9, 0, 0) // Tue 2026-05-12 09:00 Europe/Madrid
	plan, err := router.planJourney(w, "Hospital de Mataró", "Estació Rodalies", planOptions{
		preference:  "fastest",
		timeMode:    "arrive_by",
		arrivalDate: "2026-05-12",
		arrivalTime: "09:00",
	})
	if err != nil {
		t.Fatalf("planJourney arrive_by error: %v", err)
	}
	if !truthy(plan.Get("success")) {
		t.Fatalf("expected success=true, got %v", plan.Get("error"))
	}
	itins := plan.Arr("itineraries")
	if len(itins) == 0 {
		t.Fatalf("expected at least 1 arrive_by bus itinerary")
	}
	var prevDep int64 = 1<<62 - 1
	for i, raw := range itins {
		it := raw.(*Obj)
		arrMs, ok := parseDateJS(it.Str("arrivalAt"))
		if !ok {
			t.Fatalf("itin[%d] missing arrivalAt", i)
		}
		if arrMs > targetMs {
			t.Fatalf("itin[%d] arrivalAt %s exceeds target 09:00", i, it.Str("arrivalAt"))
		}
		if it.Str("timeMode") != "arrive_by" {
			t.Fatalf("itin[%d] expected timeMode=arrive_by, got %q", i, it.Str("timeMode"))
		}
		depMs, ok := parseDateJS(it.Str("requestedDepartureAt"))
		if ok && depMs > prevDep {
			t.Fatalf("itineraries not sorted by latest departure descending: %d > %d", depMs, prevDep)
		}
		if ok {
			prevDep = depMs
		}
	}

	// Mode filter excluding bus returns 0 bus itineraries
	filteredPlan, err := router.planJourney(w, "Hospital de Mataró", "Estació Rodalies", planOptions{
		preference:  "fastest",
		timeMode:    "arrive_by",
		arrivalDate: "2026-05-12",
		arrivalTime: "09:00",
		modes:       map[string]bool{"rail": true},
	})
	if err != nil {
		t.Fatalf("planJourney mode-filtered error: %v", err)
	}
	if len(filteredPlan.Arr("itineraries")) != 0 {
		t.Fatalf("expected 0 bus itineraries when modes=rail, got %d", len(filteredPlan.Arr("itineraries")))
	}
}

func TestRailCombineArriveByAndModeFilter(t *testing.T) {
	base := time.Date(2026, 5, 12, 6, 0, 0, 0, time.UTC).Unix() // 08:00 CEST
	arriveBy := base + 3600                                     // 09:00 CEST

	origins := map[string]railEnd{
		"rodalies\x00A": {Agency: "rodalies", StopID: "A", Name: "Mataró", Lat: 41.533, Lon: 2.445, WalkM: 0},
	}
	dests := map[string]railEnd{
		"rodalies\x00B": {Agency: "rodalies", StopID: "B", Name: "Barcelona-Sants", Lat: 41.379, Lon: 2.140, WalkM: 0},
	}

	first := []railLeg{
		{Agency: "rodalies", Line: "R1", Trip: "T1", BoardStop: "A", BoardName: "Mataró", BoardKey: "rodalies:A", AlightStop: "B", AlightName: "Sants", AlightKey: "rodalies:B", Board: base + 600, Alight: base + 2400, Stops: 8},
		{Agency: "rodalies", Line: "R1", Trip: "T2", BoardStop: "A", BoardName: "Mataró", BoardKey: "rodalies:A", AlightStop: "B", AlightName: "Sants", AlightKey: "rodalies:B", Board: base + 1500, Alight: base + 3300, Stops: 8},
		{Agency: "rodalies", Line: "R1", Trip: "T3", BoardStop: "A", BoardName: "Mataró", BoardKey: "rodalies:A", AlightStop: "B", AlightName: "Sants", AlightKey: "rodalies:B", Board: base + 2100, Alight: base + 3900, Stops: 8}, // arrives 09:05 > arriveBy
	}

	itins := combineRailLegsArriveBy(first, nil, origins, dests, base-7200, arriveBy, 80, 2000, "fastest")
	if len(itins) != 1 {
		t.Fatalf("expected 1 deduplicated arrive_by itinerary, got %d", len(itins))
	}
	if itins[0].Legs[0].Trip != "T2" {
		t.Fatalf("expected latest valid departure T2 (arriving 08:55 <= 09:00), got %s", itins[0].Legs[0].Trip)
	}
	if itins[0].Arrive > arriveBy {
		t.Fatalf("itinerary arrives at %d > arriveBy %d", itins[0].Arrive, arriveBy)
	}

	// Mode filtering: metro excludes rodalies rail
	onlyMetro := filterRailLegsByMode(first, map[string]bool{"metro": true})
	if len(onlyMetro) != 0 {
		t.Fatalf("expected 0 rodalies legs under modes=metro, got %d", len(onlyMetro))
	}
	onlyRail := filterRailLegsByMode(first, map[string]bool{"rail": true})
	if len(onlyRail) != 3 {
		t.Fatalf("expected 3 rodalies legs under modes=rail, got %d", len(onlyRail))
	}
}

func TestRailItinJSONTransferWalks1To1(t *testing.T) {
	base := time.Date(2026, 5, 12, 7, 0, 0, 0, time.UTC).Unix()
	it := railItin{
		From: railEnd{Agency: "rodalies", StopID: "A", Name: "Mataró", Lat: 41.533, Lon: 2.445},
		To:   railEnd{Agency: "tmb", StopID: "D", Name: "Universitat", Lat: 41.385, Lon: 2.163},
		Legs: []railLeg{
			{Agency: "rodalies", Line: "R1", Trip: "T1", BoardStop: "A", BoardName: "Mataró", AlightStop: "B", AlightName: "Clot", BoardLat: 41.533, BoardLon: 2.445, AlightLat: 41.409, AlightLon: 2.187, Board: base, Alight: base + 1800, Delay: 240, Live: true, Stops: 6},
			{Agency: "tmb", Line: "L1", Trip: "T2", BoardStop: "B2", BoardName: "Clot L1", AlightStop: "C", AlightName: "Urquinaona", BoardLat: 41.409, BoardLon: 2.187, AlightLat: 41.389, AlightLon: 2.173, Board: base + 2100, Alight: base + 2700, Stops: 4},
			{Agency: "tmb", Line: "L2", Trip: "T3", BoardStop: "C2", BoardName: "Tetuan", AlightStop: "D", AlightName: "Universitat", BoardLat: 41.394, BoardLon: 2.175, AlightLat: 41.385, AlightLon: 2.163, Board: base + 3100, Alight: base + 3500, Stops: 2},
		},
		ChangeWalkM: 0,
		ChangeWalks: []float64{0, 220},
		Leave:       base - 60,
		Arrive:      base + 3500,
		WalkM:       220,
		WalkSecs:    180,
	}

	j := railItinJSON(it, base-60, base, 80)
	tws, ok := j.Get("transferWalks").([]any)
	if !ok {
		t.Fatalf("expected transferWalks array on 3-leg itinerary")
	}
	if len(tws) != 2 {
		t.Fatalf("expected 1:1 transferWalks len=2 for 3 legs, got %d", len(tws))
	}
	if tws[0] != nil {
		t.Fatalf("expected transferWalks[0] to be nil for 0m gap, got %v", tws[0])
	}
	w1, ok := tws[1].(*Obj)
	if !ok || w1 == nil {
		t.Fatalf("expected transferWalks[1] to be walk object, got %T", tws[1])
	}
	if w1.Str("fromName") != "Urquinaona" || w1.Str("toName") != "Tetuan" || w1.Num("distanceMeters") <= 0 {
		t.Fatalf("unexpected transferWalks[1]: from=%q to=%q dist=%v", w1.Str("fromName"), w1.Str("toName"), w1.Num("distanceMeters"))
	}
	legs := j.Arr("legs")
	l0 := legs[0].(*Obj)
	if l0.Num("delayMinutes") != 4 {
		t.Fatalf("expected leg[0].delayMinutes=4, got %v", l0.Num("delayMinutes"))
	}
}
