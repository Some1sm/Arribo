package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAmbDirFromRoute(t *testing.T) {
	for in, want := range map[string]int{"11940001": 1, "11950002": 2, "11920201": 1, "": 0} {
		if got := ambDirFromRoute(in); got != want {
			t.Errorf("ambDirFromRoute(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestAmbNormLine(t *testing.T) {
	for in, want := range map[string]string{"C-10": "c10", " e11.1 ": "e11.1", "865": "865"} {
		if got := ambNormLine(in); got != want {
			t.Errorf("ambNormLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// movVehiclesWithAMB: a line AMB has live is shown as measured GPS (its
// estimated buses dropped); a line AMB lacks keeps its estimate.
func TestMovVehiclesWithAMBOverlay(t *testing.T) {
	// Static: two lines, C-10 (id 53) and C-30 (id 59), one route each.
	mk := func(id int, code string) movRoute {
		return movRoute{LineID: id, Trayecto: 1, Dest: "BCN", Stops: []movStop{
			{ID: 1, Name: "A", Lat: 41.50, Lon: 2.40, Km: 0},
			{ID: 2, Name: "B", Lat: 41.51, Lon: 2.41, Km: 1.2},
		}}
	}
	s := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}, 59: {ID: 59, Code: "C-30"}},
		Routes: map[int][]movRoute{53: {mk(53, "C-10")}, 59: {mk(59, "C-30")}},
	}
	now := time.Now()
	// A prediction at stop 2 (1.2 km): the bus sits on the route, before it.
	preds := map[[3]int]movPrediction{
		{53, 1, 2}: {LineID: 53, Trayecto: 1, StopID: 2, EtaSec: []float64{60}, At: now},
		{59, 1, 2}: {LineID: 59, Trayecto: 1, StopID: 2, EtaSec: []float64{60}, At: now},
	}

	// No AMB snapshot: both lines estimated.
	ambVehLive.Store(nil)
	base := movVehiclesWithAMB(s, []int{53, 59}, preds, now)
	if n := countReal(base, true); n != 0 {
		t.Fatalf("no AMB: want 0 measured, got %d", n)
	}
	if len(base) == 0 {
		t.Fatal("no AMB: expected estimated buses")
	}

	// AMB has C-10 live, not C-30.
	p := &ambVehPoller{}
	p.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: 41.505, Lon: 2.405, VehID: "1102"}}},
	})
	ambVehLive.Store(p)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	out := movVehiclesWithAMB(s, []int{53, 59}, preds, now)
	var c10meas, c10est, c30est int
	for _, v := range out {
		o := v.(*Obj)
		code := jsString(o.Get("lineCode"))
		real := truthy(o.Get("isRealTime"))
		switch {
		case code == "C-10" && real:
			c10meas++
			if jsString(o.Get("positionSource")) != "operator_gps" {
				t.Errorf("C-10 measured bus positionSource = %v", o.Get("positionSource"))
			}
			if o.Num("lat") != jsRound(41.505*1e6)/1e6 {
				t.Errorf("C-10 measured lat = %v", o.Get("lat"))
			}
		case code == "C-10" && !real:
			c10est++
		case code == "C-30" && !real:
			c30est++
		}
	}
	if c10meas != 1 {
		t.Errorf("want 1 measured C-10, got %d", c10meas)
	}
	if c10est != 0 {
		t.Errorf("estimated C-10 must be dropped while AMB is live, got %d", c10est)
	}
	if c30est == 0 {
		t.Error("C-30 (no AMB) must keep its estimate")
	}

	// A stale AMB snapshot is ignored.
	p.snap.Store(&ambVehSnapshot{At: now.Add(-5 * time.Minute), ByLine: map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: 41.505, Lon: 2.405, VehID: "1102"}}},
	})
	if n := countReal(movVehiclesWithAMB(s, []int{53, 59}, preds, now), true); n != 0 {
		t.Errorf("stale AMB snapshot: want 0 measured, got %d", n)
	}
}

func TestAmbDeadReckoningAndPerDirectionCoverage(t *testing.T) {
	rt1 := movRoute{LineID: 53, Trayecto: 1, Dest: "BCN", Stops: []movStop{
		{ID: 1, Name: "A", Lat: 41.50, Lon: 2.40, Km: 0},
		{ID: 2, Name: "B", Lat: 41.45, Lon: 2.35, Km: 7.0},
	}}
	rt2 := movRoute{LineID: 53, Trayecto: 2, Dest: "MATARO", Stops: []movStop{
		{ID: 3, Name: "B", Lat: 41.45, Lon: 2.35, Km: 0},
		{ID: 4, Name: "A", Lat: 41.50, Lon: 2.40, Km: 7.0},
	}}
	s := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{53: {rt1, rt2}},
	}
	t0 := time.Now()
	p := &ambVehPoller{}
	// T+0: AMB sees bus 1104 on dir 1 near start of route.
	p.mergeAndSnapshot([]ambVeh{{Line: "C-10", Dir: 1, Lat: 41.495, Lon: 2.395, VehID: "1104", ObservedAt: t0}}, t0)
	// T+3m: AMB drops C-10 (empty poll), but poller keeps 1104 carried.
	t3 := t0.Add(3 * time.Minute)
	byLine := p.mergeAndSnapshot(nil, t3)
	p.snap.Store(&ambVehSnapshot{At: t3, ByLine: byLine})
	ambVehLive.Store(p)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	// Opposite direction (Trayecto 2) has a moventis prediction at stop 4.
	preds := map[[3]int]movPrediction{
		{53, 2, 4}: {LineID: 53, Trayecto: 2, StopID: 4, EtaSec: []float64{120}, At: t3},
	}
	out := movVehiclesWithAMB(s, []int{53}, preds, t3)
	var gotExtrap, gotDir1Est bool
	for _, raw := range out {
		o := raw.(*Obj)
		src := jsString(o.Get("positionSource"))
		if src == "gps_extrapolated" {
			gotExtrap = true
			if truthy(o.Get("isRealTime")) || !truthy(o.Get("isEstimated")) {
				t.Errorf("extrapolated bus must have isRealTime=false, isEstimated=true")
			}
			// Must have advanced south-west from 41.495 toward 41.45.
			if o.Num("lat") >= 41.495 {
				t.Errorf("extrapolated bus did not advance along route: lat=%v", o.Num("lat"))
			}
		}
		if src == "stop_predictions" && jsString(o.Get("directionId")) == "1" {
			gotDir1Est = true
		}
	}
	if !gotExtrap {
		t.Fatalf("expected gps_extrapolated bus after 3m AMB dropout; got %s", toJSON(out))
	}
	if !gotDir1Est {
		t.Errorf("expected opposite-direction stop_predictions bus to survive; got %s", toJSON(out))
	}
}

func TestAmbTrackedPersistenceAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, "amb_tracked.json")
	t0 := time.Now().Add(-3 * time.Minute)

	p1 := &ambVehPoller{cachePath: cachePath}
	p1.mergeAndSnapshot([]ambVeh{
		{Line: "C-10", Dir: 1, Lat: 41.50, Lon: 2.40, VehID: "1105", ObservedAt: t0},
		{Line: "C-10", Dir: 1, Lat: 41.45, Lon: 2.35, VehID: "expired", ObservedAt: t0.Add(-20 * time.Minute)},
	}, t0)
	p1.saveTracked(t0, true)

	// Simulate container restart: brand-new poller loads saved file.
	now := time.Now()
	p2 := &ambVehPoller{cachePath: cachePath}
	n := p2.loadTracked(now)
	if n != 1 {
		t.Fatalf("expected 1 unexpired vehicle restored after restart, got %d", n)
	}
	snap := p2.snap.Load()
	if snap == nil || len(snap.ByLine["c10"]) != 1 || snap.ByLine["c10"][0].VehID != "1105" {
		t.Fatalf("unexpected restored snapshot: %+v", snap)
	}
}

func TestAmbSpatialDedupKeepsDistantSecondBus(t *testing.T) {
	// Long corridor (~18 km) in direction 1: Mataró -> Badalona -> Barcelona.
	rt1 := movRoute{LineID: 53, Trayecto: 1, Dest: "BCN", Stops: []movStop{
		{ID: 1, Name: "Mataro", Lat: 41.54, Lon: 2.44, Km: 0},
		{ID: 2, Name: "Premia", Lat: 41.49, Lon: 2.36, Km: 8.5},
		{ID: 3, Name: "Badalona", Lat: 41.44, Lon: 2.25, Km: 18.0},
	}}
	s := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{53: {rt1}},
	}
	now := time.Now()
	// AMB only reports bus #1 near Mataró (km 0).
	p := &ambVehPoller{}
	p.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: 41.54, Lon: 2.44, VehID: "1102", ObservedAt: now}},
	}})
	ambVehLive.Store(p)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	// Moventis predicts a 2nd bus arriving at Badalona (18 km away, same direction!).
	preds := map[[3]int]movPrediction{
		{53, 1, 3}: {LineID: 53, Trayecto: 1, StopID: 3, EtaSec: []float64{60}, At: now},
	}
	out := movVehiclesWithAMB(s, []int{53}, preds, now)
	var realN, estN int
	for _, raw := range out {
		o := raw.(*Obj)
		if truthy(o.Get("isRealTime")) {
			realN++
		} else {
			estN++
		}
	}
	if realN != 1 || estN != 1 {
		t.Fatalf("expected 1 real AMB bus + 1 distant Moventis estimate in same direction; got real=%d est=%d (%s)", realN, estN, toJSON(out))
	}
}

func TestAmbDedupSuppressesForwardDriftedEstimates(t *testing.T) {
	// C-10 corridor (~30 km): 3 live AMB GPS buses at km 2, 12, 22.
	// Aged / slow-speed stop predictions place 3 estimated buses ~4–5 km IN
	// FRONT of each real bus (km 6.5, 16.5, 26.5). They must all be
	// suppressed so the user sees 3 real-time buses, not 6.
	rt1 := movRoute{LineID: 53, Trayecto: 1, Dest: "BCN", Stops: []movStop{
		{ID: 1, Name: "S0", Lat: 41.550, Lon: 2.450, Km: 0},
		{ID: 2, Name: "S7", Lat: 41.505, Lon: 2.385, Km: 7.0},
		{ID: 3, Name: "S17", Lat: 41.445, Lon: 2.295, Km: 17.0},
		{ID: 4, Name: "S27", Lat: 41.385, Lon: 2.205, Km: 27.0},
	}}
	s := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{53: {rt1}},
	}
	now := time.Now()
	lat1, lon1, _ := movAt(rt1, 2.0)
	lat2, lon2, _ := movAt(rt1, 12.0)
	lat3, lon3, _ := movAt(rt1, 22.0)
	p := &ambVehPoller{}
	p.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"c10": {
			{Line: "C-10", Dir: 1, Lat: lat1, Lon: lon1, VehID: "1101", ObservedAt: now},
			{Line: "C-10", Dir: 1, Lat: lat2, Lon: lon2, VehID: "1102", ObservedAt: now},
			{Line: "C-10", Dir: 1, Lat: lat3, Lon: lon3, VehID: "1103", ObservedAt: now},
		},
	}})
	ambVehLive.Store(p)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	// Predictions that cause 3 countdown drops ~4.5 km ahead of each AMB bus.
	preds := map[[3]int]movPrediction{
		{53, 1, 2}: {LineID: 53, Trayecto: 1, StopID: 2, EtaSec: []float64{120}, At: now},
		{53, 1, 3}: {LineID: 53, Trayecto: 1, StopID: 3, EtaSec: []float64{90}, At: now},
		{53, 1, 4}: {LineID: 53, Trayecto: 1, StopID: 4, EtaSec: []float64{60}, At: now},
	}
	out := movVehiclesWithAMB(s, []int{53}, preds, now)
	var realN, estN int
	for _, raw := range out {
		o := raw.(*Obj)
		if truthy(o.Get("isRealTime")) {
			realN++
		} else {
			estN++
		}
	}
	if realN != 3 || estN != 0 {
		t.Fatalf("expected 3 real AMB buses and 0 duplicate forward estimates; got real=%d est=%d (%s)", realN, estN, toJSON(out))
	}
}

func countReal(vs []any, real bool) int {
	n := 0
	for _, v := range vs {
		if o, _ := v.(*Obj); o != nil && truthy(o.Get("isRealTime")) == real {
			n++
		}
	}
	return n
}

func TestAmbCatalogVehiclesAndBBox(t *testing.T) {
	now := time.Now()
	prevAmb, hadAmb := rtCatalog.Load(ambAgencyID)
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		Lines: []rtRoute{
			{Code: "B25", Name: "Badalona (Pomar) - Barcelona (Rda. St. Pere)", Color: "#FFE600", TextColor: "#000000"},
			{Code: "A1", Name: "Aerobús Terminal 1", Color: "#0099CC", TextColor: "#FFFFFF"},
		},
		Profiles: map[string]*rtLineProfile{
			"B25": {
				Directions: []rtLineDirection{
					{DirectionID: 0, Headsign: "Barcelona", Stops: []*rtLineStop{{Lat: 41.45, Lon: 2.25}, {Lat: 41.39, Lon: 2.17}}},
					{DirectionID: 1, Headsign: "Badalona", Stops: []*rtLineStop{{Lat: 41.39, Lon: 2.17}, {Lat: 41.45, Lon: 2.25}}},
				},
			},
		},
	})
	t.Cleanup(func() {
		if hadAmb {
			rtCatalog.Store(ambAgencyID, prevAmb)
		} else {
			rtCatalog.Delete(ambAgencyID)
		}
	})

	// Moventis follows C-10 so C-10 must be excluded from ambCatalogVehicles.
	mp := &movPoller{}
	mp.snap.Store(&movSnapshot{
		Lines:  []int{53},
		Static: &movStatic{Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}}},
	})
	movLive.Store(mp)
	t.Cleanup(func() { movLive.Store(nil) })

	p := &ambVehPoller{}
	p.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: 41.45, Lon: 2.25, VehID: "1102", ObservedAt: now}},
		"b25": {
			{Line: "B25", Dir: 1, Lat: 41.448, Lon: 2.246, VehID: "4501", ObservedAt: now},
			{Line: "B25", Dir: 2, Lat: 41.391, Lon: 2.174, VehID: "4502", ObservedAt: now},
			{Line: "B25", Dir: 1, Lat: 41.440, Lon: 2.240, VehID: "stale", ObservedAt: now.Add(-5 * time.Minute)},
		},
		"a1": {{Line: "A1", Dir: 1, Lat: 41.297, Lon: 2.078, VehID: "7701", ObservedAt: now}}, // Airport (outside Badalona/BCN center box)
	}})
	ambVehLive.Store(p)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	// Unfiltered: B25 (2 fresh) + A1 (1 fresh), C-10 excluded, stale B25 excluded.
	all := ambCatalogVehicles(now, nil)
	if len(all) != 3 {
		t.Fatalf("ambCatalogVehicles(nil) = %d, want 3 (%s)", len(all), toJSON(all))
	}
	for _, raw := range all {
		o := raw.(*Obj)
		if jsString(o.Get("agencyId")) != ambAgencyID {
			t.Errorf("expected agencyId=amb, got %v", o.Get("agencyId"))
		}
		if jsString(o.Get("lineCode")) == "C-10" {
			t.Errorf("C-10 should not be emitted by ambCatalogVehicles")
		}
		if !truthy(o.Get("isRealTime")) || truthy(o.Get("isEstimated")) {
			t.Errorf("AMB bus must be live GPS: %s", toJSON(o))
		}
		if jsString(o.Get("lineCode")) == "B25" {
			if jsString(o.Get("color")) != "#FFE600" || jsString(o.Get("lineRef")) != "amb:B25" {
				t.Errorf("B25 catalog metadata missing: %s", toJSON(o))
			}
		}
	}

	// BBox around Badalona & central Barcelona: includes both B25 buses, excludes A1 at Airport.
	bcnBox := &trainBox{minLat: 41.37, minLon: 2.14, maxLat: 41.47, maxLon: 2.28}
	inBox := ambCatalogVehicles(now, bcnBox)
	if len(inBox) != 2 {
		t.Fatalf("ambCatalogVehicles(bcnBox) = %d, want 2 (%s)", len(inBox), toJSON(inBox))
	}

	// Single-line view direction filtering for amb:B25: by the way a bus is seen
	// to go, whatever the feed says. One nothing is known of shows both ways.
	store := newBusSpeedStore("")
	store.tracks[ambAgencyID+"|B25|4501"] = &busTrack{ahead: &busAhead{dir: 0, headsign: "Barcelona"}, at: now.Unix()}
	store.tracks[ambAgencyID+"|B25|4502"] = &busTrack{ahead: &busAhead{dir: 1, headsign: "Badalona"}, at: now.Unix()}
	prevSpeeds := busSpeedsLive.Swap(store)
	t.Cleanup(func() { busSpeedsLive.Store(prevSpeeds) })
	dir0, stale0 := ambLineBuses(ambAgencyID, "B25", "0", now)
	if len(dir0) != 1 || stale0 != 1 || jsString(dir0[0].(*Obj).Get("vehicleId")) != "4501" {
		t.Fatalf("ambLineBuses(amb, B25, 0) = %d (stale %d), want 1 live (4501) + 1 stale", len(dir0), stale0)
	}
	delete(store.tracks, ambAgencyID+"|B25|4502")
	if open, _ := ambLineBuses(ambAgencyID, "B25", "0", now); len(open) != 2 {
		t.Fatalf("a bus with no known direction is left out: %s", toJSON(open))
	}
	both, staleBoth := ambLineBuses(ambAgencyID, "B25", "both", now)
	if len(both) != 2 || staleBoth != 1 {
		t.Fatalf("ambLineBuses(amb, B25, both) = %d (stale %d), want 2 live + 1 stale", len(both), staleBoth)
	}
}

func TestAmbMultiCatalogMatchingAndGencatCodeParse(t *testing.T) {
	if c, n := parseGencatBusRouteCode("0221", "(221) Sabadell - Caldes - Bigues"); c != "221" || n != "Sabadell - Caldes - Bigues" {
		t.Fatalf("parseGencatBusRouteCode got (%q, %q)", c, n)
	}
	if c, n := parseGencatBusRouteCode("L1", "Urbà de Caldes"); c != "L1" || n != "Urbà de Caldes" {
		t.Fatalf("parseGencatBusRouteCode passthrough got (%q, %q)", c, n)
	}

	now := time.Now()
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		Lines: []rtRoute{{Code: "A1", Name: "Aerobús T1", Color: "#0099CC"}},
		Profiles: map[string]*rtLineProfile{
			"A1": {Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{Lat: 41.297, Lon: 2.078}}}}},
		},
	})
	rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{
		Lines: []rtRoute{{Code: "A1", Name: "Sabadell - Barcelona", Color: "#E30613"}},
		Profiles: map[string]*rtLineProfile{
			"A1": {Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{Lat: 41.546, Lon: 2.108}}}}},
		},
	})
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		Lines: []rtRoute{
			{Code: "221", Name: "Sabadell - Caldes - Bigues", Color: "#0D9488"},
			{Code: "e9", Name: "Barcelona - Caldes de Montbui", Color: "#0D9488", RouteIDs: []string{"0211"}},
		},
		Profiles: map[string]*rtLineProfile{
			"221": {Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{Lat: 41.634, Lon: 2.164}}}}},
			"e9":  {Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{Lat: 41.634, Lon: 2.164}}}}},
		},
	})
	t.Cleanup(func() {
		rtCatalog.Delete(ambAgencyID)
		rtCatalog.Delete(movSarbusAgencyID)
		rtCatalog.Delete(gencatBusAgencyID)
	})

	p := &ambVehPoller{}
	p.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"a1": {
			{Line: "A1", Dir: 1, Lat: 41.298, Lon: 2.079, VehID: "aero1", ObservedAt: now},
			{Line: "A1", Dir: 1, Lat: 41.547, Lon: 2.109, VehID: "sarbus1", ObservedAt: now},
		},
		"221": {
			{Line: "221", Dir: 1, Lat: 41.635, Lon: 2.165, VehID: "caldes1", ObservedAt: now},
		},
		"211": {
			{Line: "211", Dir: 1, Lat: 41.635, Lon: 2.165, VehID: "e9bus", ObservedAt: now},
		},
	}})
	ambVehLive.Store(p)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	all := ambCatalogVehicles(now, nil)
	if len(all) != 4 {
		t.Fatalf("want 4 matched buses, got %d (%s)", len(all), toJSON(all))
	}
	byVeh := map[string]*Obj{}
	for _, raw := range all {
		o := raw.(*Obj)
		byVeh[o.Str("vehicleId")] = o
	}
	if byVeh["e9bus"].Str("agencyId") != gencatBusAgencyID || byVeh["e9bus"].Str("lineRef") != "gencat_bus:e9" {
		t.Errorf("e9bus (numeric route_id 0211 -> 211) wrong match: %s", toJSON(byVeh["e9bus"]))
	}
	if byVeh["aero1"].Str("agencyId") != ambAgencyID || byVeh["aero1"].Str("lineRef") != "amb:A1" {
		t.Errorf("aero1 wrong match: %s", toJSON(byVeh["aero1"]))
	}
	if byVeh["sarbus1"].Str("agencyId") != movSarbusAgencyID || byVeh["sarbus1"].Str("lineRef") != "moventis_sarbus:A1" || byVeh["sarbus1"].Str("color") != "#E30613" {
		t.Errorf("sarbus1 wrong match: %s", toJSON(byVeh["sarbus1"]))
	}
	if byVeh["caldes1"].Str("agencyId") != gencatBusAgencyID || byVeh["caldes1"].Str("lineRef") != "gencat_bus:221" {
		t.Errorf("caldes1 wrong match: %s", toJSON(byVeh["caldes1"]))
	}

	// Single-line spatial filter: amb:A1 only returns aero1, not Sabadell's sarbus1.
	ambA1, _ := ambLineBuses(ambAgencyID, "A1", "both", now)
	if len(ambA1) != 1 || ambA1[0].(*Obj).Str("vehicleId") != "aero1" {
		t.Fatalf("amb:A1 should only return aero1, got %s", toJSON(ambA1))
	}
	sarbusA1, _ := ambLineBuses(movSarbusAgencyID, "A1", "both", now)
	if len(sarbusA1) != 1 || sarbusA1[0].(*Obj).Str("vehicleId") != "sarbus1" {
		t.Fatalf("moventis_sarbus:A1 should only return sarbus1, got %s", toJSON(sarbusA1))
	}
}

func TestAmbSpatialDisambiguationForCollidingGencatDisplayCodes(t *testing.T) {
	now := time.Now()
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		Lines: []rtRoute{
			{Code: "0101", DisplayCode: "e1", Name: "Sabadell - Barcelona", Color: "#7CBA07", RouteIDs: []string{"R_E1_SAB"}},
			{Code: "0102", DisplayCode: "e1", Name: "Tarragona - El Vendrell", Color: "#7CBA07", RouteIDs: []string{"R_E1_TAR"}},
		},
		Profiles: map[string]*rtLineProfile{
			"0101": {Code: "0101", Directions: []rtLineDirection{{DirectionID: 0, Headsign: "Barcelona", Stops: []*rtLineStop{{Lat: 41.546, Lon: 2.108}, {Lat: 41.422, Lon: 2.187}}}}},
			"0102": {Code: "0102", Directions: []rtLineDirection{{DirectionID: 0, Headsign: "El Vendrell", Stops: []*rtLineStop{{Lat: 41.119, Lon: 1.245}, {Lat: 41.220, Lon: 1.535}}}}},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(gencatBusAgencyID) })

	p := &ambVehPoller{}
	p.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"e1": {
			{Line: "e1", Dir: 1, Lat: 41.545, Lon: 2.109, VehID: "sab_e1", ObservedAt: now},
			{Line: "e1", Dir: 1, Lat: 41.120, Lon: 1.246, VehID: "tar_e1", ObservedAt: now},
		},
	}})
	ambVehLive.Store(p)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	all := ambCatalogVehicles(now, nil)
	if len(all) != 2 {
		t.Fatalf("want 2 matched e1 buses, got %d (%s)", len(all), toJSON(all))
	}
	byVeh := map[string]*Obj{}
	for _, raw := range all {
		o := raw.(*Obj)
		byVeh[o.Str("vehicleId")] = o
	}
	if byVeh["sab_e1"].Str("lineRef") != "gencat_bus:0101" || byVeh["sab_e1"].Str("lineCode") != "e1" {
		t.Errorf("sab_e1 matched wrong route: %s", toJSON(byVeh["sab_e1"]))
	}
	if byVeh["tar_e1"].Str("lineRef") != "gencat_bus:0102" || byVeh["tar_e1"].Str("lineCode") != "e1" {
		t.Errorf("tar_e1 matched wrong route: %s", toJSON(byVeh["tar_e1"]))
	}

	// Single-line lookup by unique GTFS key must return only the matching corridor's bus.
	sabBuses, _ := ambLineBuses(gencatBusAgencyID, "0101", "both", now)
	if len(sabBuses) != 1 || sabBuses[0].(*Obj).Str("vehicleId") != "sab_e1" || sabBuses[0].(*Obj).Str("lineCode") != "e1" {
		t.Fatalf("ambLineBuses(gencat_bus, 0101) = %s, want only sab_e1", toJSON(sabBuses))
	}
	tarBuses, _ := ambLineBuses(gencatBusAgencyID, "0102", "both", now)
	if len(tarBuses) != 1 || tarBuses[0].(*Obj).Str("vehicleId") != "tar_e1" || tarBuses[0].(*Obj).Str("lineCode") != "e1" {
		t.Fatalf("ambLineBuses(gencat_bus, 0102) = %s, want only tar_e1", toJSON(tarBuses))
	}
}

func TestAmbStationaryAndProgressFields(t *testing.T) {
	rt1 := movRoute{LineID: 53, Trayecto: 1, Dest: "BCN", Stops: []movStop{
		{ID: 7340, Name: "Hospital", Lat: 41.555, Lon: 2.428, Km: 0},
		{ID: 7001, Name: "Camí Ral", Lat: 41.490, Lon: 2.360, Km: 10.0},
		{ID: 19946, Name: "Metro La Pau", Lat: 41.423, Lon: 2.206, Km: 27.0},
	}}
	s := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{53: {rt1}},
	}
	t0 := time.Now()
	p := &ambVehPoller{}
	// Mid-route moving bus: populates progress, fromSeq, compass.
	p.mergeAndSnapshot([]ambVeh{{Line: "C-10", Dir: 1, Lat: 41.490, Lon: 2.360, VehID: "1306C-10", ObservedAt: t0}}, t0)
	snap := p.snap.Load()
	_ = snap
	byLine := p.mergeAndSnapshot([]ambVeh{{Line: "C-10", Dir: 1, Lat: 41.490, Lon: 2.360, VehID: "1306C-10", ObservedAt: t0}}, t0)
	obj := ambVehicleJSONWithPreds(s, 53, s.Lines[53], byLine["c10"][0], nil, t0, t0)
	if obj == nil {
		t.Fatal("expected non-nil active AMB vehicle")
	}
	if obj.Get("totalProgress") == nil || obj.Num("totalProgress") <= 0 || obj.Num("totalProgress") >= 100 {
		t.Errorf("expected mid-route totalProgress in (0,100), got %v", obj.Get("totalProgress"))
	}
	if obj.Get("fromSeq") == nil || obj.ObjAt("compass") == nil || obj.ObjAt("compass").Str("label") == "" {
		t.Errorf("expected fromSeq and compass.label populated, got %s", toJSON(obj))
	}

	// Stationary mid-route > 12 min must be dropped instead of marked live moving GPS.
	t15 := t0.Add(15 * time.Minute)
	byLine15 := p.mergeAndSnapshot([]ambVeh{{Line: "C-10", Dir: 1, Lat: 41.490, Lon: 2.360, VehID: "1306C-10", ObservedAt: t15}}, t15)
	if dropped := ambVehicleJSONWithPreds(s, 53, s.Lines[53], byLine15["c10"][0], nil, t15, t15); dropped != nil {
		t.Errorf("expected mid-route bus frozen >12m to be dropped, got %s", toJSON(dropped))
	}
}

func TestMovAmbGpsStopDepsEstimatesETAFromLiveBus(t *testing.T) {
	rt1 := movRoute{
		Trayecto: 1, Dest: "Mataró",
		Stops: []movStop{
			{ID: 1001, Name: "Barcelona", Lat: 41.423, Lon: 2.206, Km: 0},
			{ID: 7001, Name: "Vilassar", Lat: 41.505, Lon: 2.398, Km: 10.0},
			{ID: 7218, Name: "Rda. de la República / Camí Ral", Lat: 41.536, Lon: 2.441, Km: 15.0},
		},
	}
	now := time.Now()
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: 41.505, Lon: 2.398, VehID: "1306", SpeedKmh: 30, ObservedAt: now}},
	}})
	ambVehLive.Store(ap)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	// Downstream stop 7218 (5 km ahead at 30 km/h -> ~10 min): gets live AMB GPS ETA.
	deps, claimed := movAmbGpsStopDeps(nil, 53, "C-10", 7218, []movRoute{rt1}, nil, nil, now)
	if len(deps) != 1 || len(claimed) == 0 {
		t.Fatalf("expected 1 estimated departure for downstream stop 7218, got deps=%d claimed=%d", len(deps), len(claimed))
	}
	d := deps[0].(*Obj)
	if truthy(d.Get("isRealTime")) || !truthy(d.Get("isEstimated")) || truthy(d.Get("isTheoretical")) || jsString(d.Get("etaSource")) != "amb_gps" {
		t.Fatalf("unexpected AMB GPS departure flags: %s", toJSON(d))
	}
	if d.Num("minutesAway") < 8 || d.Num("minutesAway") > 12 {
		t.Fatalf("expected ~10 min ETA for 5 km at 30 km/h, got %v", d.Get("minutesAway"))
	}

	// Upstream stop 1001 already passed: must return nothing.
	if upDeps, _ := movAmbGpsStopDeps(nil, 53, "C-10", 1001, []movRoute{rt1}, nil, nil, now); len(upDeps) != 0 {
		t.Fatalf("expected 0 departures for already-passed stop 1001, got %d", len(upDeps))
	}

	// Already-claimed Moventis prediction within dedup window: must not duplicate.
	if dupDeps, _ := movAmbGpsStopDeps(nil, 53, "C-10", 7218, []movRoute{rt1}, nil, claimed, now); len(dupDeps) != 0 {
		t.Fatalf("expected 0 duplicate departures when already claimed, got %d", len(dupDeps))
	}
}

func TestMovAmbGpsStopDepsPassedStopCutoff(t *testing.T) {
	rt1 := movRoute{
		Trayecto: 1, Dest: "Mataró",
		Stops: []movStop{
			{ID: 1001, Name: "Barcelona", Lat: 41.423, Lon: 2.206, Km: 0},
			{ID: 7001, Name: "Vilassar", Lat: 41.505, Lon: 2.398, Km: 10.0},
			{ID: 7218, Name: "Rda. de la República / Camí Ral", Lat: 41.536, Lon: 2.441, Km: 15.0},
		},
	}
	now := time.Now()
	ap := &ambVehPoller{}
	ambVehLive.Store(ap)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	// Within 30 m past stop 7001 (25 m past -> remKm = -0.025 >= -0.03): admitted and clamped to minutesAway=0.
	latNear, lonNear, _ := movAt(rt1, 10.025)
	ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: latNear, Lon: lonNear, VehID: "1306", SpeedKmh: 30, ObservedAt: now}},
	}})
	deps, _ := movAmbGpsStopDeps(nil, 53, "C-10", 7001, []movRoute{rt1}, nil, nil, now)
	if len(deps) != 1 {
		t.Fatalf("expected 1 imminent departure 25m past stop, got %d (%s)", len(deps), toJSON(deps))
	}
	if ma := deps[0].(*Obj).Num("minutesAway"); ma != 0 {
		t.Fatalf("expected minutesAway=0 for bus 25m past stop, got %v", ma)
	}

	// Past the 30 m cutoff (35 m, 100 m, and 140 m past stop 7001): must be excluded.
	for _, pastKm := range []float64{0.035, 0.100, 0.140} {
		latPast, lonPast, _ := movAt(rt1, 10.0+pastKm)
		ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
			"c10": {{Line: "C-10", Dir: 1, Lat: latPast, Lon: lonPast, VehID: "1306", SpeedKmh: 30, ObservedAt: now}},
		}})
		if got, _ := movAmbGpsStopDeps(nil, 53, "C-10", 7001, []movRoute{rt1}, nil, nil, now); len(got) != 0 {
			t.Fatalf("expected 0 departures %.0fm past stop (cutoff %dm), got %d (%s)", pastKm*1000, passedStopToleranceM, len(got), toJSON(got))
		}
	}
}

func TestAmbLineSwitchEvictsOldLineImmediately(t *testing.T) {
	t0 := time.Now()
	p := &ambVehPoller{}
	p.mergeAndSnapshot([]ambVeh{{Line: "C-10", Dir: 1, Lat: 41.50, Lon: 2.40, VehID: "1109", ObservedAt: t0}}, t0)

	// Two minutes later, physical bus 1109 switches to C-30.
	t2 := t0.Add(2 * time.Minute)
	byLine := p.mergeAndSnapshot([]ambVeh{{Line: "C-30", Dir: 1, Lat: 41.51, Lon: 2.41, VehID: "1109", ObservedAt: t2}}, t2)
	if len(byLine["c10"]) != 0 {
		t.Fatalf("expected switched bus 1109 to be evicted from c10 immediately, got %+v", byLine["c10"])
	}
	if len(byLine["c30"]) != 1 || byLine["c30"][0].VehID != "1109" {
		t.Fatalf("expected switched bus 1109 active on c30, got %+v", byLine["c30"])
	}
}

func TestAmbGpsLostHeadingSelectsMatchingDirectionAndSegment(t *testing.T) {
	// Shared north-south corridor: Trayecto 1 runs North->South, Trayecto 2 runs South->North
	// along the exact same stops. Bus reports swapped/unknown Dir=1 while actually moving
	// North along Trayecto 2, then drops GPS for 3 minutes.
	rtSouth := movRoute{LineID: 53, Trayecto: 1, Dest: "BCN", Stops: []movStop{
		{ID: 1, Name: "North", Lat: 41.550, Lon: 2.400, Km: 0},
		{ID: 2, Name: "Mid", Lat: 41.500, Lon: 2.400, Km: 5.5},
		{ID: 3, Name: "South", Lat: 41.450, Lon: 2.400, Km: 11.0},
	}}
	rtNorth := movRoute{LineID: 53, Trayecto: 2, Dest: "MATARO", Stops: []movStop{
		{ID: 3, Name: "South", Lat: 41.450, Lon: 2.400, Km: 0},
		{ID: 2, Name: "Mid", Lat: 41.500, Lon: 2.400, Km: 5.5},
		{ID: 1, Name: "North", Lat: 41.550, Lon: 2.400, Km: 11.0},
	}}
	s := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{53: {rtSouth, rtNorth}},
	}
	t0 := time.Now()
	p := &ambVehPoller{}
	p.mergeAndSnapshot([]ambVeh{{Line: "C-10", Dir: 1, Lat: 41.490, Lon: 2.400, VehID: "1120", ObservedAt: t0}}, t0)
	t1 := t0.Add(30 * time.Second)
	byLine := p.mergeAndSnapshot([]ambVeh{{Line: "C-10", Dir: 1, Lat: 41.500, Lon: 2.400, VehID: "1120", ObservedAt: t1}}, t1)

	// GPS drops for 3 minutes after t1: gps_extrapolated must continue NORTH (lat > 41.500) on Trayecto 2 (direction "1").
	t4 := t1.Add(3 * time.Minute)
	obj := ambVehicleJSONWithPreds(s, 53, s.Lines[53], byLine["c10"][0], nil, t1, t4)
	if obj == nil {
		t.Fatal("expected gps_extrapolated vehicle")
	}
	if jsString(obj.Get("positionSource")) != "gps_extrapolated" || jsString(obj.Get("directionId")) != "1" {
		t.Fatalf("expected gps_extrapolated on northbound dir 1, got %s", toJSON(obj))
	}
	if obj.Num("lat") <= 41.500 {
		t.Fatalf("expected northward extrapolation > 41.500, got lat=%v (%s)", obj.Num("lat"), toJSON(obj))
	}
}

func TestExtrapolatePolylinePositionUsesBearingOnOverlappingCorridor(t *testing.T) {
	// Bidirectional loop: legs 0->1 (East) and 1->2 (West back over the same street).
	coords := []LatLon{
		{Lat: 41.5000, Lon: 2.4000},
		{Lat: 41.5000, Lon: 2.4100},
		{Lat: 41.5000, Lon: 2.4000},
	}
	// Bus at midpoint heading West (bearing 270) after 60s at 36 km/h (600m west).
	est, ok := extrapolatePolylinePosition(LatLon{Lat: 41.5000, Lon: 2.4080}, 270.0, 60, 36, coords)
	if !ok {
		t.Fatal("expected extrapolation success")
	}
	if est.Lon >= 2.4080 {
		t.Fatalf("expected westward extrapolation on return pass (lon < 2.4080), got lon=%v", est.Lon)
	}
}

func TestAmbVehicleExposesSpeedAndComputesDelayFromStopSchedule(t *testing.T) {
	rt1 := movRoute{
		LineID: 53, Trayecto: 2, Dest: "MATARÓ",
		Stops: []movStop{
			{ID: 19946, Name: "La Pau", Lat: 41.423, Lon: 2.206, Km: 0},
			{ID: 7192, Name: "Francesc Macià", Lat: 41.490, Lon: 2.360, Km: 10.0},
			{ID: 7195, Name: "Pomar de Baix", Lat: 41.505, Lon: 2.385, Km: 12.5},
		},
	}
	now := time.Date(2026, 12, 12, 15, 51, 0, 0, madrid)
	sched := newMovSchedStore(t.TempDir())
	// Stop 7195 official schedule is 16:07; Moventis predicts arrival in 21 min (16:12 -> +5 min late).
	sched.record(7195, []movStopETA{
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"16:07", "17:35"}},
	}, now)
	s := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{53: {rt1}},
	}
	mp := &movPoller{
		lineIDs: []int{53},
		static:  s,
		sched:   sched,
		preds: map[[3]int]movPrediction{
			{53, 2, 7195}: {LineID: 53, Trayecto: 2, StopID: 7195, EtaSec: []float64{21 * 60}, At: now},
		},
		obs: map[int]movStopObs{},
	}
	mp.publish(now)
	movLive.Store(mp)
	t.Cleanup(func() { movLive.Store(nil) })

	// Bus near km 1.0 (~11.5 km from 7195 at 34 km/h -> ~20 min GPS ETA, within +/-4 min of 21 min pred).
	lat, lon, _ := movAt(rt1, 1.0)
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 2, Lat: lat, Lon: lon, VehID: "1102", SpeedKmh: 34.4, ObservedAt: now}},
	}})
	ambVehLive.Store(ap)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	buses := movLineBuses("C-10", "both", now)
	if len(buses) != 1 {
		t.Fatalf("expected 1 C-10 bus, got %d (%s)", len(buses), toJSON(buses))
	}
	b := buses[0].(*Obj)
	if !truthy(b.Get("hasSpeed")) || b.Num("speedKmh") != 34 {
		t.Fatalf("expected live speedKmh=34 hasSpeed=true, got speedKmh=%v hasSpeed=%v", b.Get("speedKmh"), b.Get("hasSpeed"))
	}
	if b.Num("delayMins") != 5 || b.Num("delayMinutes") != 5 || jsString(b.Get("delayStatus")) != "delayed" {
		t.Fatalf("expected +5 min delayed from upcoming stop 7195, got %s", toJSON(b))
	}
}

func TestAmbCatalogVehiclesCacheReuseAndInvalidation(t *testing.T) {
	now := time.Now().Truncate(time.Second)

	prevAmb, hadAmb := rtCatalog.Load(ambAgencyID)
	prevSarbus, hadSarbus := rtCatalog.Load(movSarbusAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	restoreCatalog := func(id string, prev any, had bool) {
		if had {
			rtCatalog.Store(id, prev)
		} else {
			rtCatalog.Delete(id)
		}
	}
	t.Cleanup(func() {
		restoreCatalog(ambAgencyID, prevAmb, hadAmb)
		restoreCatalog(movSarbusAgencyID, prevSarbus, hadSarbus)
		restoreCatalog(gencatBusAgencyID, prevGencat, hadGencat)
	})

	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		Lines: []rtRoute{
			{Code: "B25", Name: "Badalona - Barcelona", Color: "#FFE600", TextColor: "#000000"},
			{Code: "A1", Name: "Aerobús T1", Color: "#0099CC", TextColor: "#FFFFFF"},
		},
		Profiles: map[string]*rtLineProfile{
			"B25": {
				Directions: []rtLineDirection{
					{DirectionID: 0, Headsign: "Barcelona", Stops: []*rtLineStop{{ID: "S1", Name: "Pomar", Lat: 41.45, Lon: 2.25}, {ID: "S2", Name: "Rda. St. Pere", Lat: 41.39, Lon: 2.17}}},
					{DirectionID: 1, Headsign: "Badalona", Stops: []*rtLineStop{{ID: "S2", Name: "Rda. St. Pere", Lat: 41.39, Lon: 2.17}, {ID: "S1", Name: "Pomar", Lat: 41.45, Lon: 2.25}}},
				},
			},
			"A1": {
				Directions: []rtLineDirection{
					{DirectionID: 0, Headsign: "Aeroport T1", Stops: []*rtLineStop{{Lat: 41.297, Lon: 2.078}, {Lat: 41.385, Lon: 2.170}}},
				},
			},
		},
	})
	rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{
		Lines: []rtRoute{{Code: "A1", Name: "Sabadell - Barcelona", Color: "#E30613", TextColor: "#FFFFFF"}},
		Profiles: map[string]*rtLineProfile{
			"A1": {Directions: []rtLineDirection{{DirectionID: 0, Headsign: "Sabadell", Stops: []*rtLineStop{{Lat: 41.546, Lon: 2.108}, {Lat: 41.450, Lon: 2.170}}}}},
		},
	})
	rtCatalog.Delete(gencatBusAgencyID)

	mp := &movPoller{}
	mp.snap.Store(&movSnapshot{
		Lines:  []int{53},
		Static: &movStatic{Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}}},
	})
	prevMov := movLive.Swap(mp)
	t.Cleanup(func() { movLive.Store(prevMov) })

	prevSag := sagalesLive.Swap(nil)
	t.Cleanup(func() { sagalesLive.Store(prevSag) })

	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: 41.45, Lon: 2.25, VehID: "1102", ObservedAt: now}},
		"b25": {
			{Line: "B25", Dir: 1, Lat: 41.448, Lon: 2.246, VehID: "4501", ObservedAt: now},
			{Line: "B25", Dir: 2, Lat: 41.391, Lon: 2.174, VehID: "4502", ObservedAt: now.Add(-60 * time.Second)},
		},
		"a1": {
			{Line: "A1", Dir: 1, Lat: 41.298, Lon: 2.079, VehID: "aero1", ObservedAt: now},
			{Line: "A1", Dir: 1, Lat: 41.547, Lon: 2.109, VehID: "sarbus1", ObservedAt: now},
		},
	}})
	prevAmbVeh := ambVehLive.Swap(ap)
	t.Cleanup(func() { ambVehLive.Store(prevAmbVeh) })

	// 1. Cold call populates the cache and runs spatial matching + bearing scans.
	m0, p0, b0 := ambResolveMatchCalls.Load(), ambProfileDistCalls.Load(), ambBearingScanCalls.Load()
	first := ambCatalogVehicles(now, nil)
	if len(first) != 4 {
		t.Fatalf("cold call: got %d vehicles, want 4 (%s)", len(first), toJSON(first))
	}
	m1, p1, b1 := ambResolveMatchCalls.Load(), ambProfileDistCalls.Load(), ambBearingScanCalls.Load()
	if m1 == m0 || p1 == p0 || b1 == b0 {
		t.Fatalf("expected cold call to execute spatial matching and bearing scans, deltas: match=%d dist=%d bearing=%d", m1-m0, p1-p0, b1-b0)
	}

	// 2. Warm call at same timestamp returns identical JSON payload and ordering with zero spatial scans.
	second := ambCatalogVehicles(now, nil)
	if string(toJSON(second)) != string(toJSON(first)) {
		t.Fatalf("warm call JSON mismatch:\ngot:  %s\nwant: %s", toJSON(second), toJSON(first))
	}
	if ambResolveMatchCalls.Load() != m1 || ambProfileDistCalls.Load() != p1 || ambBearingScanCalls.Load() != b1 {
		t.Fatalf("warm full-map call must not re-run spatial scans: match=%d dist=%d bearing=%d",
			ambResolveMatchCalls.Load()-m1, ambProfileDistCalls.Load()-p1, ambBearingScanCalls.Load()-b1)
	}

	// 3. Warm bbox-filtered call with advancing clock updates ageSec and excludes vehicles outside bbox
	//    or past ambVehMaxAge without re-running spatial scans.
	bcnBox := &trainBox{minLat: 41.37, minLon: 2.14, maxLat: 41.47, maxLon: 2.28}
	tPlus10 := now.Add(10 * time.Second)
	inBox := ambCatalogVehicles(tPlus10, bcnBox)
	if len(inBox) != 2 {
		t.Fatalf("warm bbox call: got %d vehicles, want 2 (%s)", len(inBox), toJSON(inBox))
	}
	if inBox[0].(*Obj).Num("ageSec") != 10 || inBox[0].(*Obj).Num("predictionAgeSec") != 10 {
		t.Fatalf("expected fresh ageSec=10 for 4501, got %s", toJSON(inBox[0]))
	}
	if inBox[1].(*Obj).Num("ageSec") != 70 || inBox[1].(*Obj).Num("predictionAgeSec") != 70 {
		t.Fatalf("expected fresh ageSec=70 for 4502, got %s", toJSON(inBox[1]))
	}

	// Advance past ambVehMaxAge for 4502 (obsAt = now-60s -> at now+35s age=95s > 90s), while snap.At is still fresh (35s <= 90s).
	tPlus35 := now.Add(35 * time.Second)
	inBoxAged := ambCatalogVehicles(tPlus35, bcnBox)
	if len(inBoxAged) != 1 || inBoxAged[0].(*Obj).Str("vehicleId") != "4501" {
		t.Fatalf("expected 4502 to drop out past ambVehMaxAge on warm cache, got %s", toJSON(inBoxAged))
	}
	if ambResolveMatchCalls.Load() != m1 || ambProfileDistCalls.Load() != p1 || ambBearingScanCalls.Load() != b1 {
		t.Fatalf("warm bbox/aged calls must not re-run spatial scans: match=%d dist=%d bearing=%d",
			ambResolveMatchCalls.Load()-m1, ambProfileDistCalls.Load()-p1, ambBearingScanCalls.Load()-b1)
	}

	// 4. Updating ambVehLive snapshot invalidates the cache.
	ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"b25": {{Line: "B25", Dir: 1, Lat: 41.448, Lon: 2.246, VehID: "4501", ObservedAt: now}},
		"a1":  {{Line: "A1", Dir: 1, Lat: 41.298, Lon: 2.079, VehID: "aero1", ObservedAt: now}},
	}})
	afterAmb := ambCatalogVehicles(now, nil)
	if len(afterAmb) != 2 {
		t.Fatalf("after ambVehLive update: got %d vehicles, want 2", len(afterAmb))
	}
	m2 := ambResolveMatchCalls.Load()
	if m2 <= m1 {
		t.Fatalf("expected ambVehLive snapshot update to invalidate cache")
	}

	// 5. Updating movLive snapshot invalidates the cache (now skipping B25 too).
	mp.snap.Store(&movSnapshot{
		Lines:  []int{53, 99},
		Static: &movStatic{Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}, 99: {ID: 99, Code: "B25"}}},
	})
	afterMov := ambCatalogVehicles(now, nil)
	if len(afterMov) != 1 || afterMov[0].(*Obj).Str("vehicleId") != "aero1" {
		t.Fatalf("after movLive update: expected B25 skipped, got %s", toJSON(afterMov))
	}
	m3 := ambResolveMatchCalls.Load()
	if m3 <= m2 {
		t.Fatalf("expected movLive snapshot update to invalidate cache")
	}

	// 6. Updating sagalesLive invalidates the cache (both swap and in-place catalog mutation).
	sp := &sagalesPoller{
		byCode: map[string][]int{"A1": {701}},
		lines: map[int]*sagalesLineMeta{
			701: {RouteID: 701, Code: "A1", Dirs: [2]*sagalesDirMeta{
				{Stops: []sagalesStop{{Lat: 41.298, Lon: 2.079}}},
			}},
		},
	}
	sagalesLive.Store(sp)
	afterSag := ambCatalogVehicles(now, nil)
	if len(afterSag) != 0 {
		t.Fatalf("after sagalesLive swap: expected A1 skipped, got %s", toJSON(afterSag))
	}
	// Mutate sp in place (simulating Sagalés poller updating its catalog) to remove A1 skip.
	sp.mu.Lock()
	delete(sp.byCode, "A1")
	sp.catalogVer++
	sp.mu.Unlock()
	afterSagMut := ambCatalogVehicles(now, nil)
	if len(afterSagMut) != 1 || afterSagMut[0].(*Obj).Str("vehicleId") != "aero1" {
		t.Fatalf("after sagalesLive in-place update: expected A1 restored, got %s", toJSON(afterSagMut))
	}
	m4 := ambResolveMatchCalls.Load()
	if m4 <= m3 {
		t.Fatalf("expected sagalesLive update to invalidate cache")
	}

	// 7. Updating rtCatalog invalidates the cache and refreshes metadata.
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		Lines: []rtRoute{{Code: "A1", Name: "Aerobús Updated", Color: "#112233", TextColor: "#FFFFFF"}},
		Profiles: map[string]*rtLineProfile{
			"A1": {Directions: []rtLineDirection{{DirectionID: 0, Headsign: "New Terminal", Stops: []*rtLineStop{{Lat: 41.297, Lon: 2.078}}}}},
		},
	})
	afterCat := ambCatalogVehicles(now, nil)
	if len(afterCat) != 1 || afterCat[0].(*Obj).Str("color") != "#112233" || afterCat[0].(*Obj).Str("destination") != "New Terminal" {
		t.Fatalf("after rtCatalog update: expected refreshed metadata, got %s", toJSON(afterCat))
	}
	if ambResolveMatchCalls.Load() <= m4 {
		t.Fatalf("expected rtCatalog update to invalidate cache")
	}

	// 8. Concurrent warm reads must be race-free.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for k := 0; k < 25; k++ {
				res := ambCatalogVehicles(now.Add(time.Duration(i+k)*time.Second), nil)
				if len(res) != 1 {
					t.Errorf("concurrent read got %d vehicles, want 1", len(res))
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestAmbCatalogVehiclesLiveTripsStayFreshOnWarmCache(t *testing.T) {
	now := time.Now().Truncate(time.Second)

	prevAmb, hadAmb := rtCatalog.Load(ambAgencyID)
	t.Cleanup(func() {
		if hadAmb {
			rtCatalog.Store(ambAgencyID, prevAmb)
		} else {
			rtCatalog.Delete(ambAgencyID)
		}
	})
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		Lines: []rtRoute{{Code: "B25", Name: "Badalona - Barcelona", Color: "#FFE600", TextColor: "#000000"}},
		Profiles: map[string]*rtLineProfile{
			"B25": {
				Directions: []rtLineDirection{
					{DirectionID: 0, Headsign: "Barcelona", Stops: []*rtLineStop{
						{ID: "S1", Name: "Pomar", Lat: 41.45, Lon: 2.25},
						{ID: "S2", Name: "Rda. St. Pere", Lat: 41.39, Lon: 2.17},
					}},
				},
			},
		},
	})

	prevMov := movLive.Swap(nil)
	t.Cleanup(func() { movLive.Store(prevMov) })
	prevSag := sagalesLive.Swap(nil)
	t.Cleanup(func() { sagalesLive.Store(prevSag) })

	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"b25": {{Line: "B25", Dir: 1, Lat: 41.448, Lon: 2.246, VehID: "4501", ObservedAt: now}},
	}})
	prevAmbVeh := ambVehLive.Swap(ap)
	t.Cleanup(func() { ambVehLive.Store(prevAmbVeh) })

	rtp := &rtPoller{src: rtSource{AgencyID: ambAgencyID}}
	rtp.snap.Store(&rtSnapshot{
		TripVehicles: map[string]string{"T1": "4501"},
		TripDelays:   map[string]int32{"T1": 180}, // +3 min
	})
	pollers := []*rtPoller{rtp}
	prevRT := rtLivePollers.Swap(&pollers)
	t.Cleanup(func() { rtLivePollers.Store(prevRT) })

	first := ambCatalogVehicles(now, nil)
	if len(first) != 1 || first[0].(*Obj).Num("delayMins") != 3 {
		t.Fatalf("expected delayMins=3, got %s", toJSON(first))
	}

	// Update GTFS-RT snapshot while AMB GPS snapshot stays unchanged: live delay updates
	// without re-running spatial catalog matches.
	mBefore := ambResolveMatchCalls.Load()
	rtp.snap.Store(&rtSnapshot{
		TripVehicles: map[string]string{"T1": "4501"},
		TripDelays:   map[string]int32{"T1": 420}, // +7 min
	})
	second := ambCatalogVehicles(now.Add(5*time.Second), nil)
	if len(second) != 1 || second[0].(*Obj).Num("delayMins") != 7 {
		t.Fatalf("expected updated delayMins=7, got %s", toJSON(second))
	}
	if ambResolveMatchCalls.Load() != mBefore {
		t.Fatalf("expected GTFS-RT refresh not to re-run spatial catalog matches")
	}
}

func setupAmbCatalogBenchmark(b *testing.B) time.Time {
	b.Helper()
	now := time.Now()

	// Build realistic catalogs with multiple lines, stops, and geometry vertices.
	mkProfile := func(baseLat, baseLon float64) *rtLineProfile {
		stops0 := make([]*rtLineStop, 35)
		stops1 := make([]*rtLineStop, 35)
		geom0 := make([][2]float64, 120)
		geom1 := make([][2]float64, 120)
		for i := range stops0 {
			lat := baseLat + float64(i)*0.002
			lon := baseLon + float64(i)*0.0025
			stops0[i] = &rtLineStop{ID: "S" + string(rune('A'+i%26)), Name: "Stop", Lat: lat, Lon: lon}
			stops1[len(stops1)-1-i] = stops0[i]
		}
		for i := range geom0 {
			lat := baseLat + float64(i)*0.0006
			lon := baseLon + float64(i)*0.0007
			geom0[i] = [2]float64{lat, lon}
			geom1[len(geom1)-1-i] = geom0[i]
		}
		return &rtLineProfile{
			Directions: []rtLineDirection{
				{DirectionID: 0, Headsign: "Barcelona", Stops: stops0, Geometry: geom0},
				{DirectionID: 1, Headsign: "Badalona", Stops: stops1, Geometry: geom1},
			},
		}
	}

	ambLines := make([]rtRoute, 0, 25)
	ambProfs := make(map[string]*rtLineProfile, 25)
	sarbusLines := make([]rtRoute, 0, 10)
	sarbusProfs := make(map[string]*rtLineProfile, 10)
	gencatLines := make([]rtRoute, 0, 15)
	gencatProfs := make(map[string]*rtLineProfile, 15)

	byLine := make(map[string][]ambVeh, 30)
	for i := 0; i < 25; i++ {
		code := "B" + string(rune('0'+i/10)) + string(rune('0'+i%10))
		baseLat := 41.36 + float64(i%5)*0.02
		baseLon := 2.10 + float64(i/5)*0.03
		ambLines = append(ambLines, rtRoute{Code: code, Name: "AMB Line " + code, Color: "#FFE600", TextColor: "#000000"})
		ambProfs[code] = mkProfile(baseLat, baseLon)
		if i < 10 {
			sarbusLines = append(sarbusLines, rtRoute{Code: code, Name: "Sarbus " + code, Color: "#E30613", TextColor: "#FFFFFF"})
			sarbusProfs[code] = mkProfile(baseLat+0.15, baseLon-0.05)
		}
		if i < 15 {
			gencatLines = append(gencatLines, rtRoute{Code: code, Name: "Gencat " + code, Color: "#0D9488", TextColor: "#FFFFFF"})
			gencatProfs[code] = mkProfile(baseLat+0.25, baseLon+0.05)
		}
		vs := make([]ambVeh, 4)
		for j := range vs {
			vs[j] = ambVeh{
				Line:       code,
				Dir:        (j % 2) + 1,
				Lat:        baseLat + float64(j*15)*0.0006,
				Lon:        baseLon + float64(j*15)*0.0007,
				VehID:      code + "_" + string(rune('1'+j)),
				ObservedAt: now.Add(-time.Duration(j*5) * time.Second),
			}
		}
		byLine[ambNormLine(code)] = vs
	}
	// Include a Moventis-followed line to exercise skipLine/skipPts.
	byLine["c10"] = []ambVeh{{Line: "C-10", Dir: 1, Lat: 41.45, Lon: 2.25, VehID: "1102", ObservedAt: now}}

	prevAmb, hadAmb := rtCatalog.Load(ambAgencyID)
	prevSarbus, hadSarbus := rtCatalog.Load(movSarbusAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{Lines: ambLines, Profiles: ambProfs})
	rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{Lines: sarbusLines, Profiles: sarbusProfs})
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{Lines: gencatLines, Profiles: gencatProfs})
	b.Cleanup(func() {
		restore := func(id string, prev any, had bool) {
			if had {
				rtCatalog.Store(id, prev)
			} else {
				rtCatalog.Delete(id)
			}
		}
		restore(ambAgencyID, prevAmb, hadAmb)
		restore(movSarbusAgencyID, prevSarbus, hadSarbus)
		restore(gencatBusAgencyID, prevGencat, hadGencat)
	})

	mp := &movPoller{}
	mp.snap.Store(&movSnapshot{
		Lines: []int{53},
		Static: &movStatic{
			Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}},
			Routes: map[int][]movRoute{53: {{LineID: 53, Trayecto: 1, Stops: []movStop{
				{ID: 1, Lat: 41.45, Lon: 2.25},
				{ID: 2, Lat: 41.50, Lon: 2.35},
				{ID: 3, Lat: 41.54, Lon: 2.44},
			}}}},
		},
	})
	prevMov := movLive.Swap(mp)
	b.Cleanup(func() { movLive.Store(prevMov) })

	sp := &sagalesPoller{
		byCode: map[string][]int{"E9": {211}},
		lines: map[int]*sagalesLineMeta{
			211: {RouteID: 211, Code: "E9", Dirs: [2]*sagalesDirMeta{
				{Stops: []sagalesStop{{Lat: 41.63, Lon: 2.16}, {Lat: 41.55, Lon: 2.18}, {Lat: 41.40, Lon: 2.18}}},
			}},
		},
	}
	prevSag := sagalesLive.Swap(sp)
	b.Cleanup(func() { sagalesLive.Store(prevSag) })

	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{At: now, ByLine: byLine})
	prevAmbVeh := ambVehLive.Swap(ap)
	b.Cleanup(func() { ambVehLive.Store(prevAmbVeh) })

	return now
}

func BenchmarkAmbCatalogVehicles(b *testing.B) {
	now := setupAmbCatalogBenchmark(b)
	bcnBox := &trainBox{minLat: 41.37, minLon: 2.11, maxLat: 41.43, maxLon: 2.19}

	b.Run("FullMap", func(b *testing.B) {
		// Warm up once before timing repeated requests on the same snapshot.
		_ = ambCatalogVehicles(now, nil)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			res := ambCatalogVehicles(now.Add(time.Duration(i%10)*time.Second), nil)
			if len(res) == 0 {
				b.Fatal("expected non-empty result")
			}
		}
	})

	b.Run("BBox", func(b *testing.B) {
		_ = ambCatalogVehicles(now, bcnBox)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			res := ambCatalogVehicles(now.Add(time.Duration(i%10)*time.Second), bcnBox)
			if len(res) == 0 {
				b.Fatal("expected non-empty bbox result")
			}
		}
	})
}

type rewriteHostTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (rt *rewriteHostTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	u := *clone.URL
	u.Scheme = rt.target.Scheme
	u.Host = rt.target.Host
	clone.URL = &u
	clone.Host = rt.target.Host
	return rt.base.RoundTrip(clone)
}

func swapAmbVehHTTPToServer(t *testing.T, srv *httptest.Server) {
	t.Helper()
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	orig := ambVehHTTP
	ambVehHTTP = &http.Client{
		Timeout: 10 * time.Second,
		Transport: &rewriteHostTransport{
			target: target,
			base:   srv.Client().Transport,
		},
	}
	t.Cleanup(func() {
		ambVehHTTP = orig
	})
}

func TestAmbFetchSuccessRetryAfterAndSizeLimit(t *testing.T) {
	var mode atomic.Int32 // 0=200, 1=429, 2=503, 3=oversize
	var gotKey, gotAccept, gotUA string
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotKey = r.Header.Get("x-api-key")
		gotAccept = r.Header.Get("Accept")
		gotUA = r.Header.Get("User-Agent")
		mu.Unlock()

		switch mode.Load() {
		case 0:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"line":"C-10","routeId":"11940001","latitude":"41.5000","longitude":"2.4000","id":"1101"}]`))
		case 1:
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.Header().Set("Retry-After", "12")
			w.WriteHeader(http.StatusServiceUnavailable)
		case 3:
			w.WriteHeader(http.StatusOK)
			chunk := make([]byte, 1<<20)
			for i := 0; i < 9; i++ {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
		}
	}))
	defer srv.Close()
	swapAmbVehHTTPToServer(t, srv)

	p := &ambVehPoller{key: "synthetic-test-key"}

	// 1. HTTP 200 JSON.
	body, err := p.fetch(context.Background())
	if err != nil {
		t.Fatalf("fetch 200 failed: %v", err)
	}
	if !strings.Contains(string(body), `"1101"`) {
		t.Fatalf("unexpected 200 body: %s", string(body))
	}
	mu.Lock()
	if gotKey != "synthetic-test-key" || gotAccept != "application/json" || gotUA != movUserAgent {
		t.Fatalf("unexpected headers: key=%q accept=%q ua=%q", gotKey, gotAccept, gotUA)
	}
	mu.Unlock()

	// 2. HTTP 429 with Retry-After -> *upstreamHTTPError.
	mode.Store(1)
	_, err = p.fetch(context.Background())
	var httpErr *upstreamHTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusTooManyRequests || !httpErr.HasRetry || httpErr.RetryAfter != 45*time.Second {
		t.Fatalf("429 fetch err = %#v, want upstreamHTTPError(429, 45s)", err)
	}

	// 3. HTTP 503 with Retry-After -> *upstreamHTTPError.
	mode.Store(2)
	_, err = p.fetch(context.Background())
	httpErr = nil
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusServiceUnavailable || !httpErr.HasRetry || httpErr.RetryAfter != 12*time.Second {
		t.Fatalf("503 fetch err = %#v, want upstreamHTTPError(503, 12s)", err)
	}

	// 4. Response exceeding 8 MiB limit.
	mode.Store(3)
	_, err = p.fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "8 MiB") {
		t.Fatalf("oversize fetch err = %v, want 8 MiB limit error", err)
	}
}

func TestAmbPollSuccessMalformedJSONRecoveryAndAnonymousKey(t *testing.T) {
	var mode atomic.Int32 // 0=valid, 1=malformed, 2=http500

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[
				null,
				{"line":"","latitude":"41.50","longitude":"2.40","id":"skip1"},
				{"line":"C-10","latitude":"bad","longitude":"2.40","id":"skip2"},
				{"line":"C-10","latitude":"0","longitude":"0","id":"skip3"},
				{"line":"C-10","routeId":"11940001","latitude":"41.5012","longitude":"2.4034","id":"1101"},
				{"line":"C-10","routeId":"11940002","latitude":"41.51234","longitude":"2.41567","id":""}
			]`))
		case 1:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{not-valid-json`))
		case 2:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	swapAmbVehHTTPToServer(t, srv)

	// Verify fmtCoordKey directly.
	if got := fmtCoordKey(41.51234, 2.41567); got != "41.5123,2.4157" {
		t.Fatalf("fmtCoordKey = %q, want %q", got, "41.5123,2.4157")
	}

	p := &ambVehPoller{key: "synthetic-test-key", cachePath: filepath.Join(t.TempDir(), "amb_tracked.json")}

	// 1. Valid snapshot including anonymous coordinate-keyed vehicle.
	if err := p.poll(context.Background()); err != nil {
		t.Fatalf("poll valid failed: %v", err)
	}
	snap := p.snap.Load()
	if snap == nil || len(snap.ByLine["c10"]) != 2 {
		t.Fatalf("expected 2 c10 vehicles in snapshot, got %+v", snap)
	}
	p.mu.Lock()
	_, hasAnonKey := p.tracked["c10\x0041.5123,2.4157"]
	countAfterOK := p.count
	lastErrAfterOK := p.lastErr
	p.mu.Unlock()
	if !hasAnonKey {
		t.Fatal("expected anonymous vehicle to be keyed via fmtCoordKey")
	}
	if countAfterOK != 2 || lastErrAfterOK != "" {
		t.Fatalf("unexpected poller state after valid poll: count=%d lastErr=%q", countAfterOK, lastErrAfterOK)
	}

	// 2. Malformed JSON records "bad JSON".
	mode.Store(1)
	if err := p.poll(context.Background()); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
	p.mu.Lock()
	badJSONErr := p.lastErr
	p.mu.Unlock()
	if badJSONErr != "bad JSON" {
		t.Fatalf("lastErr after malformed JSON = %q, want %q", badJSONErr, "bad JSON")
	}

	// 3. HTTP failure records error, then subsequent HTTP 200 recovers cleanly.
	mode.Store(2)
	if err := p.poll(context.Background()); err == nil {
		t.Fatal("expected error for HTTP 500")
	}
	p.mu.Lock()
	http500Err := p.lastErr
	p.mu.Unlock()
	if http500Err == "" || http500Err == "bad JSON" {
		t.Fatalf("expected HTTP failure message in lastErr, got %q", http500Err)
	}

	mode.Store(0)
	if err := p.poll(context.Background()); err != nil {
		t.Fatalf("recovery poll failed: %v", err)
	}
	p.mu.Lock()
	recoveredErr := p.lastErr
	recoveredOK := p.lastOK
	p.mu.Unlock()
	if recoveredErr != "" || recoveredOK.IsZero() {
		t.Fatalf("expected clean recovery, got lastErr=%q lastOK=%v", recoveredErr, recoveredOK)
	}
}

func TestStartAmbVehiclesPollerAndRunLifecycle(t *testing.T) {
	prevLive := ambVehLive.Swap(nil)
	t.Cleanup(func() { ambVehLive.Store(prevLive) })

	prevGap := ambVehGap
	ambVehGap = 15 * time.Millisecond
	t.Cleanup(func() { ambVehGap = prevGap })

	upstreamGuard.resetAll()
	t.Cleanup(func() { upstreamGuard.resetAll() })

	// 1. Disabled env flag -> no-op.
	t.Setenv("ARRIBO_AMB_VEHICLES", "0")
	t.Setenv("AMB_API_KEY", "synthetic-test-key")
	stopDisabled := startAmbVehiclesPoller()
	if ambVehLive.Load() != nil {
		t.Fatal("expected ambVehLive to remain nil when ARRIBO_AMB_VEHICLES != 1")
	}
	stopDisabled()

	// 2. Enabled env flag but missing AMB_API_KEY -> no-op.
	t.Setenv("ARRIBO_AMB_VEHICLES", "1")
	t.Setenv("AMB_API_KEY", "   ")
	stopNoKey := startAmbVehiclesPoller()
	if ambVehLive.Load() != nil {
		t.Fatal("expected ambVehLive to remain nil when AMB_API_KEY is empty")
	}
	stopNoKey()

	// 3. Enabled with pre-seeded tracked file, transient 503 then 200, and clean shutdown.
	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)
	t.Setenv("ARRIBO_AMB_VEHICLES", "1")
	t.Setenv("AMB_API_KEY", "synthetic-test-key")

	movDir := filepath.Join(dataDir, "moventis")
	if err := os.MkdirAll(movDir, 0o755); err != nil {
		t.Fatalf("mkdir moventis: %v", err)
	}
	seedPath := filepath.Join(movDir, "amb_tracked.json")
	now := time.Now()
	seedRaw, err := json.Marshal(ambTrackedFile{
		SavedAt: now,
		Tracked: map[string]*ambTrackedVeh{
			"c10\x00seed1": {
				Veh:     ambVeh{Line: "C-10", Dir: 1, Lat: 41.500, Lon: 2.400, VehID: "seed1", ObservedAt: now.Add(-1 * time.Minute)},
				MoveAt:  now.Add(-1 * time.Minute),
				MoveLat: 41.500,
				MoveLon: 2.400,
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal seed: %v", err)
	}
	if err := os.WriteFile(seedPath, seedRaw, 0o644); err != nil {
		t.Fatalf("write seed: %v", err)
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"line":"C-10","routeId":"11940001","latitude":"41.5050","longitude":"2.4050","id":"live1"}]`))
	}))
	defer srv.Close()
	swapAmbVehHTTPToServer(t, srv)

	stop := startAmbVehiclesPoller()
	p := ambVehLive.Load()
	if p == nil {
		t.Fatal("expected ambVehLive to be populated when poller starts")
	}

	// Wait until the poller completes the 503 retry and records live1.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if snap := p.snap.Load(); snap != nil {
			foundLive := false
			for _, v := range snap.ByLine["c10"] {
				if v.VehID == "live1" {
					foundLive = true
					break
				}
			}
			if foundLive {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if hits.Load() < 2 {
		t.Fatalf("expected poller run loop to retry after 503, got %d hits", hits.Load())
	}

	stop()
	if ambVehLive.Load() != nil {
		t.Fatal("expected stop() to clear ambVehLive")
	}
	// stop() performs a forced saveTracked; verify live1 was persisted.
	savedRaw, err := os.ReadFile(seedPath)
	if err != nil {
		t.Fatalf("read persisted amb_tracked.json: %v", err)
	}
	if !strings.Contains(string(savedRaw), `"live1"`) {
		t.Fatalf("expected stop() to flush live1 to disk, got %s", string(savedRaw))
	}
}

func TestAmbSaveTrackedThrottleForceFilterAndWriteFailure(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, "amb_tracked.json")
	t0 := time.Now().Truncate(time.Second)

	p := &ambVehPoller{cachePath: cachePath}
	p.mergeAndSnapshot([]ambVeh{
		{Line: "C-10", Dir: 1, Lat: 41.50, Lon: 2.40, VehID: "fresh1", ObservedAt: t0},
	}, t0)

	// 1. Initial non-forced save succeeds because lastSave is zero and dirty is true.
	p.saveTracked(t0, false)
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("expected initial saveTracked to write file: %v", err)
	}

	// 2. Throttled within ambVehSaveGap when force=false.
	p.mu.Lock()
	p.tracked["c10\x00fresh2"] = &ambTrackedVeh{
		Veh: ambVeh{Line: "C-10", Dir: 1, Lat: 41.51, Lon: 2.41, VehID: "fresh2", ObservedAt: t0.Add(10 * time.Second)},
	}
	p.tracked["c10\x00expired1"] = &ambTrackedVeh{
		Veh: ambVeh{Line: "C-10", Dir: 1, Lat: 41.49, Lon: 2.39, VehID: "expired1", ObservedAt: t0.Add(-ambVehCarryMax - time.Minute)},
	}
	p.dirty = true
	p.mu.Unlock()

	p.saveTracked(t0.Add(10*time.Second), false)
	rawThrottled, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("read throttled file: %v", err)
	}
	if strings.Contains(string(rawThrottled), `"fresh2"`) {
		t.Fatal("saveTracked should have been throttled within ambVehSaveGap")
	}

	// 3. Forced flush writes immediately and filters expired entries.
	p.saveTracked(t0.Add(10*time.Second), true)
	rawForced, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("read forced file: %v", err)
	}
	if !strings.Contains(string(rawForced), `"fresh2"`) {
		t.Fatal("forced saveTracked should write fresh2")
	}
	if strings.Contains(string(rawForced), `"expired1"`) {
		t.Fatal("saveTracked should filter out expired1")
	}

	// 4. Not dirty after ambVehSaveGap skips write.
	p.mu.Lock()
	beforeSave := p.lastSave
	p.mu.Unlock()
	p.saveTracked(t0.Add(2*ambVehSaveGap), false)
	p.mu.Lock()
	afterSave := p.lastSave
	p.mu.Unlock()
	if !afterSave.Equal(beforeSave) {
		t.Fatal("non-dirty saveTracked should not update lastSave")
	}

	// 5. Write failure restores dirty=true and previous lastSave.
	blocker := filepath.Join(dir, "not_a_dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("create blocker file: %v", err)
	}
	pFail := &ambVehPoller{
		cachePath: filepath.Join(blocker, "nested", "amb_tracked.json"),
		dirty:     true,
		lastSave:  t0,
		tracked: map[string]*ambTrackedVeh{
			"c10\x00v1": {Veh: ambVeh{Line: "C-10", VehID: "v1", ObservedAt: t0}},
		},
	}
	pFail.saveTracked(t0.Add(time.Minute), true)
	pFail.mu.Lock()
	dirtyAfterFail := pFail.dirty
	lastSaveAfterFail := pFail.lastSave
	pFail.mu.Unlock()
	if !dirtyAfterFail || !lastSaveAfterFail.Equal(t0) {
		t.Fatalf("expected dirty=true and lastSave restored on write failure, got dirty=%v lastSave=%v", dirtyAfterFail, lastSaveAfterFail)
	}
}

func TestAmbHelpersDelayTextBearingCacheAndCatalogLookup(t *testing.T) {
	// 1. httpStatusError.Error
	if got := (&httpStatusError{code: 503}).Error(); got != "HTTP 503" {
		t.Fatalf("httpStatusError.Error = %q, want %q", got, "HTTP 503")
	}

	// 2. movFormatDelayText all branches
	delayCases := []struct {
		status string
		dMins  any
		want   string
	}{
		{"regulating", nil, "Regulant"},
		{"unknown", 2.0, "Sense dada de retard"},
		{"on_time", nil, "Sense dada de retard"},
		{"delayed", 5.0, "+5 min retard"},
		{"early", -2.0, "-2 min avançat"},
		{"on_time", 0.0, "Puntual"},
		{"on_time", 2.0, "+2 min"},
		{"on_time", -1.0, "-1 min"},
	}
	for _, tc := range delayCases {
		if got := movFormatDelayText(tc.status, tc.dMins); got != tc.want {
			t.Errorf("movFormatDelayText(%q, %v) = %q, want %q", tc.status, tc.dMins, got, tc.want)
		}
	}

	// 3. anyMeasured
	if anyMeasured(nil) {
		t.Error("anyMeasured(nil) = true, want false")
	}
	if anyMeasured([]any{"non-obj", O("isRealTime", false)}) {
		t.Error("anyMeasured(estimated only) = true, want false")
	}
	if !anyMeasured([]any{O("isRealTime", false), O("isRealTime", true)}) {
		t.Error("anyMeasured(with realTime) = false, want true")
	}

	// 4. ambBearingNearProfile (nil, geometry mid/end, stops mid/end, <2 points)
	if got := ambBearingNearProfile(nil, 41.40, 2.17, 0, false); got != 0 {
		t.Errorf("ambBearingNearProfile(nil) = %v, want 0", got)
	}
	geomDir := &rtLineDirection{
		Geometry: [][2]float64{{41.40, 2.17}, {41.41, 2.17}, {41.42, 2.17}},
	}
	if got := ambBearingNearProfile(geomDir, 41.40, 2.17, 0, false); got > 5 && got < 355 {
		t.Errorf("ambBearingNearProfile(geom start) = %v, want ~0 (North)", got)
	}
	if got := ambBearingNearProfile(geomDir, 41.42, 2.17, 0, false); got > 5 && got < 355 {
		t.Errorf("ambBearingNearProfile(geom end) = %v, want ~0 (North)", got)
	}
	stopsDir := &rtLineDirection{
		Stops: []*rtLineStop{{Lat: 41.40, Lon: 2.17}, {Lat: 41.40, Lon: 2.18}},
	}
	if got := ambBearingNearProfile(stopsDir, 41.40, 2.18, 0, false); got < 80 || got > 100 {
		t.Errorf("ambBearingNearProfile(stops end) = %v, want ~90 (East)", got)
	}
	if got := ambBearingNearProfile(&rtLineDirection{Stops: []*rtLineStop{{Lat: 41.40, Lon: 2.17}}}, 41.40, 2.17, 0, false); got != 0 {
		t.Errorf("ambBearingNearProfile(<2 stops) = %v, want 0", got)
	}

	// 5. cachedAmbRouteIndex nil, cache hit, and eviction above 32 entries
	if cachedAmbRouteIndex(nil) != nil {
		t.Fatal("cachedAmbRouteIndex(nil) != nil")
	}
	prevAmb, hadAmb := rtCatalog.Load(ambAgencyID)
	t.Cleanup(func() {
		if hadAmb {
			rtCatalog.Store(ambAgencyID, prevAmb)
		} else {
			rtCatalog.Delete(ambAgencyID)
		}
		ambRouteIdxMu.Lock()
		ambRouteIdxCache = map[*rtCatalogOp]map[string][]rtRoute{}
		ambRouteIdxMu.Unlock()
	})

	liveOp := &rtCatalogOp{
		Lines: []rtRoute{{Code: "B25", Name: "Badalona - BCN", Color: "#FFE600"}},
		Profiles: map[string]*rtLineProfile{
			"B25": {Directions: []rtLineDirection{{DirectionID: 0, Headsign: "BCN", Stops: []*rtLineStop{
				{ID: "S1", Name: "Pomar", Lat: 41.45, Lon: 2.25},
				{ID: "S2", Name: "Urquinaona", Lat: 41.39, Lon: 2.17},
			}}}},
		},
	}
	rtCatalog.Store(ambAgencyID, liveOp)
	_ = cachedAmbRouteIndex(liveOp)
	for i := 0; i < 35; i++ {
		staleOp := &rtCatalogOp{Lines: []rtRoute{{Code: "X1"}}}
		_ = cachedAmbRouteIndex(staleOp)
	}
	ambRouteIdxMu.RLock()
	_, liveStillCached := ambRouteIdxCache[liveOp]
	cacheLen := len(ambRouteIdxCache)
	ambRouteIdxMu.RUnlock()
	if !liveStillCached {
		t.Fatal("expected live rtCatalog op to survive cachedAmbRouteIndex eviction")
	}
	if cacheLen > 33 {
		t.Fatalf("expected stale ops evicted when cache exceeded 32 entries, got len=%d", cacheLen)
	}

	// 6. ambBusCatalogCandidates includes ambAgencyID and rtCatalog loads liveOp
	foundAmb := false
	for _, info := range ambBusCatalogCandidates() {
		if info.ID == ambAgencyID {
			if v, ok := rtCatalog.Load(info.ID); ok && v.(*rtCatalogOp) == liveOp {
				foundAmb = true
			}
		}
	}
	if !foundAmb {
		t.Fatal("ambBusCatalogCandidates + rtCatalog did not include loaded amb catalog")
	}

	// 7. ambLiveTripMap & ambCatalogVehicleJSONWithTrips
	rtp := &rtPoller{src: rtSource{AgencyID: ambAgencyID}}
	rtp.snap.Store(&rtSnapshot{
		TripVehicles: map[string]string{"T99": "4501"},
		TripDelays:   map[string]int32{"T99": 240}, // +4 min
	})
	pollers := []*rtPoller{rtp}
	prevRT := rtLivePollers.Swap(&pollers)
	t.Cleanup(func() { rtLivePollers.Store(prevRT) })

	liveTrips := ambLiveTripMap()
	if _, ok := liveTrips[""]; ok {
		t.Error("ambLiveTripMap()[\"\"] should return false")
	}
	lt, ok := liveTrips["4501"]
	if !ok || !lt.hasDelay || lt.delayMins != 4 {
		t.Fatalf("ambLiveTripMap()[\"4501\"] = (%+v, %v), want delay=4", lt, ok)
	}
	if _, ok := liveTrips["unknown-veh"]; ok {
		t.Error("ambLiveTripMap()[\"unknown-veh\"] should return false")
	}

	now := time.Now().Truncate(time.Second)
	freshObj := ambCatalogVehicleJSONWithTrips(
		ambVeh{Line: "B25", Dir: 1, Lat: 41.448, Lon: 2.246, VehID: "4501", ObservedAt: now},
		now, now, ambOperator, liveOp, liveOp.Lines[0], true, liveTrips,
	)
	if freshObj == nil || freshObj.Num("delayMins") != 4 || freshObj.Get("stopName") != nil {
		t.Fatalf("ambCatalogVehicleJSONWithTrips fresh = %s, want delayMins=4 and no stop before it is known", toJSON(freshObj))
	}
	staleObj := ambCatalogVehicleJSONWithTrips(
		ambVeh{Line: "B25", Dir: 1, Lat: 41.448, Lon: 2.246, VehID: "4501", ObservedAt: now.Add(-5 * time.Minute)},
		now, now, ambOperator, liveOp, liveOp.Lines[0], true, liveTrips,
	)
	if staleObj != nil {
		t.Fatalf("ambCatalogVehicleJSONWithTrips stale = %s, want nil", toJSON(staleObj))
	}

	// 8. movSelectRouteForAmb: empty routes, bearing override, and off-route fallback
	if movSelectRouteForAmb(nil, ambVeh{}) != nil {
		t.Fatal("movSelectRouteForAmb(nil) != nil")
	}
	rtSouth := movRoute{Trayecto: 1, Stops: []movStop{
		{Lat: 41.55, Lon: 2.40, Km: 0},
		{Lat: 41.45, Lon: 2.40, Km: 11},
	}}
	rtNorth := movRoute{Trayecto: 2, Stops: []movStop{
		{Lat: 41.45, Lon: 2.40, Km: 0},
		{Lat: 41.55, Lon: 2.40, Km: 11},
	}}
	// Bus tagged Dir=1 (South) but heading due North (bearing 0) on corridor -> overrides to Trayecto 2.
	sel := movSelectRouteForAmb([]movRoute{rtSouth, rtNorth}, ambVeh{
		Dir: 1, Lat: 41.50, Lon: 2.40, Bearing: 0, HasBearing: true,
	})
	if sel == nil || sel.Trayecto != 2 {
		t.Fatalf("movSelectRouteForAmb bearing override got %+v, want Trayecto 2", sel)
	}
	// Far off-route (>2 km) falls back to nearest-stop scoring.
	offSel := movSelectRouteForAmb([]movRoute{rtSouth, rtNorth}, ambVeh{
		Dir: 0, Lat: 41.70, Lon: 2.60,
	})
	if offSel == nil {
		t.Fatal("movSelectRouteForAmb off-route returned nil")
	}
}

func TestAmbMergeLoadTrackedAndPollBusGaps(t *testing.T) {
	t.Run("mergeAndSnapshot_ema_bearing_and_anon_expiry", func(t *testing.T) {
		t0 := time.Date(2026, 12, 16, 9, 0, 0, 0, madrid)
		p := &ambVehPoller{}

		// 1. Zero ObservedAt defaults to now; anonymous vehicle tracked by coord key.
		by0 := p.mergeAndSnapshot([]ambVeh{
			{Line: "C-10", Dir: 1, Lat: 41.5000, Lon: 2.4000, VehID: "2001"}, // zero ObservedAt -> t0
			{Line: "C-10", Dir: 1, Lat: 41.5100, Lon: 2.4100, VehID: ""},     // anonymous
		}, t0)
		if len(by0["c10"]) != 2 {
			t.Fatalf("t0: want 2 vehicles, got %d", len(by0["c10"]))
		}

		// 2. Move 2001 by ~111 m north in 15s (~26.7 km/h) -> sets initial SpeedKmh and Bearing.
		t1 := t0.Add(15 * time.Second)
		by1 := p.mergeAndSnapshot([]ambVeh{
			{Line: "C-10", Dir: 1, Lat: 41.5010, Lon: 2.4000, VehID: "2001", ObservedAt: t1},
		}, t1)
		var v1 ambVeh
		for _, v := range by1["c10"] {
			if v.VehID == "2001" {
				v1 = v
			}
		}
		if !v1.HasBearing || v1.SpeedKmh < 20 || v1.SpeedKmh > 35 {
			t.Fatalf("t1 initial speed/bearing: got speed=%.2f hasBearing=%v", v1.SpeedKmh, v1.HasBearing)
		}
		initialSpeed := v1.SpeedKmh
		initialBearing := v1.Bearing

		// 3. Move 2001 by ~222 m north in 15s (~53.3 km/h) -> EMA smooths SpeedKmh = 0.5*prev + 0.5*inst.
		t2 := t1.Add(15 * time.Second)
		by2 := p.mergeAndSnapshot([]ambVeh{
			{Line: "C-10", Dir: 1, Lat: 41.5030, Lon: 2.4000, VehID: "2001", ObservedAt: t2},
		}, t2)
		var v2 ambVeh
		for _, v := range by2["c10"] {
			if v.VehID == "2001" {
				v2 = v
			}
		}
		if v2.SpeedKmh <= initialSpeed || v2.SpeedKmh >= 50 {
			t.Fatalf("t2 EMA speed: got %.2f, expected between %.2f and 50", v2.SpeedKmh, initialSpeed)
		}

		// 4. Micro-movement of ~15 m (between 10 m and 25 m): preserves previous Bearing/HasBearing and advances MoveAt.
		t3 := t2.Add(10 * time.Second)
		by3 := p.mergeAndSnapshot([]ambVeh{
			{Line: "C-10", Dir: 1, Lat: 41.50314, Lon: 2.4000, VehID: "2001", ObservedAt: t3},
		}, t3)
		var v3 ambVeh
		for _, v := range by3["c10"] {
			if v.VehID == "2001" {
				v3 = v
			}
		}
		if !v3.HasBearing || math.Abs(v3.Bearing-initialBearing) > 1.0 || !v3.MoveAt.Equal(t3) {
			t.Fatalf("t3 micro-movement: got bearing=%.1f (want ~%.1f) hasBearing=%v moveAt=%v (want %v)", v3.Bearing, initialBearing, v3.HasBearing, v3.MoveAt, t3)
		}

		// 5. Advance past 2*ambVehGap without anonymous vehicle -> anonymous vehicle expires while 2001 remains.
		t4 := t0.Add(2*ambVehGap + 5*time.Second)
		by4 := p.mergeAndSnapshot(nil, t4)
		if len(by4["c10"]) != 1 || by4["c10"][0].VehID != "2001" {
			t.Fatalf("t4 anonymous expiry: want only 2001, got %+v", by4["c10"])
		}
	})

	t.Run("loadTracked_missing_corrupt_and_invalid_entries", func(t *testing.T) {
		now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
		var nilPoller *ambVehPoller
		if n := nilPoller.loadTracked(now); n != 0 {
			t.Fatalf("nil poller loadTracked = %d, want 0", n)
		}
		if n := (&ambVehPoller{}).loadTracked(now); n != 0 {
			t.Fatalf("empty cachePath loadTracked = %d, want 0", n)
		}

		dir := t.TempDir()
		missing := &ambVehPoller{cachePath: filepath.Join(dir, "does_not_exist.json")}
		if n := missing.loadTracked(now); n != 0 {
			t.Fatalf("missing file loadTracked = %d, want 0", n)
		}

		corruptPath := filepath.Join(dir, "corrupt.json")
		if err := os.WriteFile(corruptPath, []byte("{not-json"), 0o644); err != nil {
			t.Fatal(err)
		}
		if n := (&ambVehPoller{cachePath: corruptPath}).loadTracked(now); n != 0 {
			t.Fatalf("corrupt JSON loadTracked = %d, want 0", n)
		}

		emptyPath := filepath.Join(dir, "empty.json")
		if err := os.WriteFile(emptyPath, []byte(`{"tracked":{}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if n := (&ambVehPoller{cachePath: emptyPath}).loadTracked(now); n != 0 {
			t.Fatalf("empty tracked loadTracked = %d, want 0", n)
		}

		// File with mixed invalid (nil, empty line, zero obs, future obs, expired obs) and 1 valid entry.
		mixed := ambTrackedFile{
			Tracked: map[string]*ambTrackedVeh{
				"nil":     nil,
				"noline":  {Veh: ambVeh{Line: "", ObservedAt: now.Add(-time.Minute)}},
				"zeroobs": {Veh: ambVeh{Line: "C-10"}},
				"future":  {Veh: ambVeh{Line: "C-10", VehID: "FUT", ObservedAt: now.Add(time.Minute)}},
				"expired": {Veh: ambVeh{Line: "C-10", VehID: "EXP", ObservedAt: now.Add(-ambVehCarryMax - time.Minute)}},
				"valid":   {Veh: ambVeh{Line: "C-10", VehID: "OK1", Lat: 41.5, Lon: 2.4, ObservedAt: now.Add(-time.Minute)}},
			},
		}
		raw, err := json.Marshal(mixed)
		if err != nil {
			t.Fatal(err)
		}
		mixedPath := filepath.Join(dir, "mixed.json")
		if err := os.WriteFile(mixedPath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		p := &ambVehPoller{cachePath: mixedPath}
		if n := p.loadTracked(now); n != 1 {
			t.Fatalf("mixed file loadTracked = %d, want 1", n)
		}
		snap := p.snap.Load()
		if snap == nil || len(snap.ByLine["c10"]) != 1 || snap.ByLine["c10"][0].VehID != "OK1" {
			t.Fatalf("unexpected mixed snapshot: %+v", snap)
		}
	})

	t.Run("poll_forwards_identified_gps_to_busGapsLive", func(t *testing.T) {
		prevTransport := ambVehHTTP.Transport
		prevBusGaps := busGapsLive.Load()
		t.Cleanup(func() {
			ambVehHTTP.Transport = prevTransport
			busGapsLive.Store(prevBusGaps)
		})

		ambVehHTTP.Transport = movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			payload := `[
				{"id":"4101","line":"C-10","routeId":"11940001","latitude":"41.5200","longitude":"2.4200"},
				{"id":"","line":"C-10","routeId":"11940002","latitude":"41.5100","longitude":"2.4100"}
			]`
			return movResp(http.StatusOK, payload, nil), nil
		})
		bg := newBusGapStore("")
		busGapsLive.Store(bg)

		p := &ambVehPoller{key: "test-key"}
		if err := p.poll(context.Background()); err != nil {
			t.Fatalf("poll() error: %v", err)
		}
		bg.mu.Lock()
		detCount := len(bg.gpsDet)
		bg.mu.Unlock()
		if detCount == 0 {
			t.Fatalf("expected busGapsLive.observeGPS to register GPS detector for identified vehicle")
		}
	})
}

func TestAmbResolveVehEstimateDelayAndAngleDiff(t *testing.T) {
	prevMov := movLive.Load()
	gcOnce.Do(func() {})
	prevGC := gcLoaded
	t.Cleanup(func() {
		movLive.Store(prevMov)
		gcLoaded = prevGC
	})

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	rt := movRoute{
		LineID: 53, Trayecto: 1, Dest: "BCN",
		Stops: []movStop{
			{ID: 7100, Name: "Start", Lat: 41.5500, Lon: 2.4500, Km: 0.0},
			{ID: 7101, Name: "Mid", Lat: 41.5000, Lon: 2.4000, Km: 7.0},
			{ID: 7102, Name: "End", Lat: 41.4500, Lon: 2.3500, Km: 14.0},
		},
	}
	s := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: ""}},
		Routes: map[int][]movRoute{53: {rt}},
	}

	t.Run("ambResolveVeh_carry_over_guards_and_clamping", func(t *testing.T) {
		staleObs := now.Add(-3 * time.Minute) // > ambVehMaxAge, <= ambVehCarryMax

		// Empty line.Code falls back to numeric line ID string on a live vehicle.
		latMid, lonMid, _ := movAt(rt, 7.0)
		resLive, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: ""}, ambVeh{
			Line: "53", Dir: 1, Lat: latMid, Lon: lonMid, VehID: "V0", ObservedAt: now,
		}, nil, now, now)
		if !ok || resLive.code != "53" {
			t.Fatalf("empty line.Code fallback: got ok=%v code=%q, want true/53", ok, resLive.code)
		}

		// Carry-over rejected when rt == nil (no routes for line 99).
		if _, ok := ambResolveVeh(s, 99, movLine{ID: 99, Code: "X"}, ambVeh{
			Line: "X", Dir: 1, Lat: latMid, Lon: lonMid, VehID: "V1", ObservedAt: staleObs,
		}, nil, now, now); ok {
			t.Errorf("expected carry-over rejected when rt == nil")
		}

		// Carry-over rejected when stationary before drop > 2m.
		if _, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latMid, Lon: lonMid, VehID: "V2",
			ObservedAt: staleObs, MoveAt: staleObs.Add(-3 * time.Minute),
		}, nil, now, now); ok {
			t.Errorf("expected carry-over rejected when stationaryBeforeDrop > 2m")
		}

		// Carry-over rejected when far off-route (movKmNearDir fails).
		if _, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: 42.10, Lon: 3.10, VehID: "V3",
			ObservedAt: staleObs, MoveAt: staleObs,
		}, nil, now, now); ok {
			t.Errorf("expected carry-over rejected when off-route")
		}

		// Carry-over rejected near origin (km <= 0.15) and near terminus (km >= endKm-0.15).
		latOrigin, lonOrigin, _ := movAt(rt, 0.05)
		if _, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latOrigin, Lon: lonOrigin, VehID: "V4",
			ObservedAt: staleObs, MoveAt: staleObs,
		}, nil, now, now); ok {
			t.Errorf("expected carry-over rejected near origin")
		}
		latTerm, lonTerm, _ := movAt(rt, 13.95)
		if _, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latTerm, Lon: lonTerm, VehID: "V5",
			ObservedAt: staleObs, MoveAt: staleObs,
		}, nil, now, now); ok {
			t.Errorf("expected carry-over rejected near terminus")
		}

		// Carry-over rejected when projected past endKm + 0.25.
		// startKm=13.5, speed=30 km/h, age=180s -> advanceSec=160s -> +1.33 km -> projKm=14.83 > 14.25.
		latPast, lonPast, _ := movAt(rt, 13.5)
		if _, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latPast, Lon: lonPast, VehID: "V6",
			ObservedAt: staleObs, MoveAt: staleObs, SpeedKmh: 30,
		}, nil, now, now); ok {
			t.Errorf("expected carry-over rejected when projKm > endKm+0.25")
		}

		// Carry-over clamped to endKm when endKm < projKm <= endKm+0.25.
		// age=150s (> 120s ambVehMaxAge), advanceSec=130s, speed=12 km/h -> advance = 0.433 km.
		// startKm = 13.70 -> projKm = 14.133 (in (14.0, 14.25]) -> clamped to 14.0!
		latClamp, lonClamp, _ := movAt(rt, 13.70)
		resClamp, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latClamp, Lon: lonClamp, VehID: "V7",
			ObservedAt: now.Add(-150 * time.Second), MoveAt: now.Add(-150 * time.Second), SpeedKmh: 12,
		}, nil, now, now)
		if !ok || resClamp.posSource != "gps_extrapolated" {
			t.Fatalf("expected clamped carry-over to succeed, got ok=%v res=%+v", ok, resClamp)
		}
		if math.Abs(resClamp.rawLat-rt.Stops[2].Lat) > 1e-4 || math.Abs(resClamp.rawLon-rt.Stops[2].Lon) > 1e-4 {
			t.Errorf("expected clamped position at terminus (%.4f,%.4f), got (%.4f,%.4f)",
				rt.Stops[2].Lat, rt.Stops[2].Lon, resClamp.rawLat, resClamp.rawLon)
		}

		// Terminal layover hold fallback (no schedule, no preds): pinned up to 20m.
		layoverObs := now.Add(-15 * time.Minute)
		layoverMove := layoverObs.Add(-3 * time.Minute)
		resHoldStart, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latOrigin, Lon: lonOrigin, VehID: "V8",
			ObservedAt: layoverObs, MoveAt: layoverMove,
		}, nil, now, now)
		if !ok || resHoldStart.isLive || !resHoldStart.isTerminalLayover || resHoldStart.posSource != "gps_extrapolated" {
			t.Fatalf("expected origin layover hold, got ok=%v res=%+v", ok, resHoldStart)
		}
		if math.Abs(resHoldStart.rawLat-latOrigin) > 1e-6 || math.Abs(resHoldStart.rawLon-lonOrigin) > 1e-6 {
			t.Errorf("expected pinned origin coordinates, got (%.6f,%.6f) want (%.6f,%.6f)",
				resHoldStart.rawLat, resHoldStart.rawLon, latOrigin, lonOrigin)
		}
		resHoldEnd, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latTerm, Lon: lonTerm, VehID: "V9",
			ObservedAt: layoverObs, MoveAt: layoverMove,
		}, nil, now, now)
		if !ok || resHoldEnd.isLive || !resHoldEnd.isTerminalLayover {
			t.Fatalf("expected terminus layover hold, got ok=%v res=%+v", ok, resHoldEnd)
		}
		if _, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latOrigin, Lon: lonOrigin, VehID: "",
			ObservedAt: layoverObs, MoveAt: layoverMove,
		}, nil, now, now); ok {
			t.Errorf("expected anonymous stationary bus at origin to be rejected")
		}
		if _, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latOrigin, Lon: lonOrigin, VehID: "V10",
			ObservedAt: now.Add(-21 * time.Minute), MoveAt: now.Add(-24 * time.Minute),
		}, nil, now, now); ok {
			t.Errorf("expected fallback layover hold to expire past ambVehTerminalHoldFallback")
		}
		if _, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latMid, Lon: lonMid, VehID: "V11",
			ObservedAt: now.Add(-11 * time.Minute), MoveAt: now.Add(-11 * time.Minute), SpeedKmh: 25,
		}, nil, now, now); ok {
			t.Errorf("expected moving bus older than ambVehCarryMax to still expire")
		}

		// Prediction-backed dynamic hold: 40m layover stays held until dep + 5m grace.
		obs40 := now.Add(-40 * time.Minute)
		move40 := obs40.Add(-3 * time.Minute)
		preds40 := map[[3]int]movPrediction{
			{53, 1, rt.Stops[0].ID}: {At: now, EtaSec: []float64{120}}, // dep in 2m (42m after obs40)
		}
		resHold40, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latOrigin, Lon: lonOrigin, VehID: "V12",
			ObservedAt: obs40, MoveAt: move40,
		}, preds40, now, now)
		if !ok || resHold40.isLive || !resHold40.isTerminalLayover {
			t.Fatalf("expected 40m prediction-backed layover hold, got ok=%v res=%+v", ok, resHold40)
		}
		if _, ok := ambResolveVeh(s, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 1, Lat: latOrigin, Lon: lonOrigin, VehID: "V12",
			ObservedAt: obs40, MoveAt: move40,
		}, preds40, now, now.Add(8*time.Minute)); ok {
			t.Errorf("expected prediction-backed hold to expire past dep + 5m grace")
		}

		// Schedule-backed dynamic hold (gcLoaded): 40m wait holds until dep + 5m grace,
		// end-of-service / >90m gap drops immediately.
		prevGC := gcLoaded
		defer func() { gcLoaded = prevGC }()
		today := time.Date(now.Year(), now.Month(), now.Day(), 14, 0, 0, 0, madrid)
		obsSched := today.Add(-40 * time.Minute) // 13:20
		moveSched := obsSched.Add(-3 * time.Minute)
		depSec := 14*3600 + 2*60 // 14:02 (42m after obsSched)
		lastSec := 22 * 3600
		svcKey := "SVC1"
		gcLoaded = &gcData{
			Services: map[string]gcService{
				svcKey: {
					Start: today.AddDate(0, 0, -1).Format("20060102"),
					End:   today.AddDate(0, 0, 1).Format("20060102"),
					Days:  [7]int{1, 1, 1, 1, 1, 1, 1},
				},
			},
			byMovLine: map[int]*gcLine{53: {Code: "C-10"}},
			lineSvc:   map[int]map[string]bool{53: {svcKey: true}},
			times: map[[4]int][]gcStopTime{
				{53, rt.Stops[0].ID, -1, 1}: {
					{trip: gcTestTrip(svcKey), sec: depSec},
					{trip: gcTestTrip(svcKey), sec: lastSec},
				},
			},
			added:   map[string]map[string]bool{},
			removed: map[string]map[string]bool{},
			effDate: map[[2]string]string{},
		}
		// Add an arrival-only opposite route ending at the same coordinates to verify cross-dir lookup.
		sDual := &movStatic{
			Lines: s.Lines,
			Routes: map[int][]movRoute{
				53: {
					rt,
					{
						LineID: 53, Trayecto: 2,
						Stops: []movStop{
							rt.Stops[2],
							rt.Stops[1],
							{ID: 99999, Lat: rt.Stops[0].Lat, Lon: rt.Stops[0].Lon, Km: 14.0},
						},
					},
				},
			},
		}
		if res, ok := ambResolveVeh(sDual, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 2, Lat: latOrigin, Lon: lonOrigin, VehID: "V13",
			ObservedAt: obsSched, MoveAt: moveSched,
		}, nil, today, today); !ok || !res.isTerminalLayover || res.isLive {
			t.Fatalf("expected 40m gcLoaded layover hold (cross-dir terminus), got ok=%v res=%+v", ok, res)
		}
		if res, ok := ambResolveVeh(sDual, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 2, Lat: latOrigin, Lon: lonOrigin, VehID: "V13",
			ObservedAt: obsSched, MoveAt: moveSched,
		}, nil, today, today.Add(6*time.Minute)); !ok || !res.isTerminalLayover {
			t.Fatalf("expected hold still active 4m after 14:02 departure (within 5m grace), got ok=%v res=%+v", ok, res)
		}
		if _, ok := ambResolveVeh(sDual, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 2, Lat: latOrigin, Lon: lonOrigin, VehID: "V13",
			ObservedAt: obsSched, MoveAt: moveSched,
		}, nil, today, today.Add(8*time.Minute)); ok {
			t.Errorf("expected gcLoaded hold to expire 6m after 14:02 departure")
		}
		// End-of-service: bus arrives after 22:00 last trip -> next dep > 90m away -> drops at 3m!
		obsEOS := time.Date(now.Year(), now.Month(), now.Day(), 22, 10, 0, 0, madrid)
		if _, ok := ambResolveVeh(sDual, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 2, Lat: latOrigin, Lon: lonOrigin, VehID: "V14",
			ObservedAt: obsEOS, MoveAt: obsEOS.Add(-3 * time.Minute),
		}, nil, obsEOS.Add(3*time.Minute), obsEOS.Add(3*time.Minute)); ok {
			t.Errorf("expected end-of-service bus at terminus to drop immediately after ambVehMaxAge")
		}
		gcLoaded = prevGC

		// mergeAndSnapshot retains a stationary identified bus up to ambVehTerminalHoldMax (90m)
		// and evicts it past 90m.
		poller := &ambVehPoller{}
		poller.tracked = map[string]*ambTrackedVeh{
			"c10\x00V8": {
				Veh: ambVeh{
					Line: "C-10", Dir: 1, Lat: latOrigin, Lon: lonOrigin, VehID: "V8",
					ObservedAt: obs40, MoveAt: move40,
				},
				MoveAt: move40, MoveLat: latOrigin, MoveLon: lonOrigin,
			},
		}
		byLine40 := poller.mergeAndSnapshot(nil, now)
		if len(byLine40["c10"]) != 1 {
			t.Fatalf("expected mergeAndSnapshot to keep stationary bus at 40m, got %d", len(byLine40["c10"]))
		}
		byLine91 := poller.mergeAndSnapshot(nil, now.Add(51*time.Minute))
		if len(byLine91["c10"]) != 0 {
			t.Fatalf("expected mergeAndSnapshot to evict stationary bus at 91m, got %d", len(byLine91["c10"]))
		}
	})

	t.Run("ambEstimateBusDelay_guards_and_gps_only_fallback", func(t *testing.T) {
		gcLoaded = nil
		// Guard: nil s, nil rt, invalid idx.
		if dm, st, _, _, _ := ambEstimateBusDelay(nil, 53, &rt, 0, 0, ambVeh{}, 0, nil, now); dm != nil || st != "unknown" {
			t.Fatalf("nil s guard: got (%v, %s)", dm, st)
		}
		if dm, st, _, _, _ := ambEstimateBusDelay(s, 53, &rt, 14, 2, ambVeh{}, 0, nil, now); dm != nil || st != "unknown" {
			t.Fatalf("last stop idx guard: got (%v, %s)", dm, st)
		}

		// Set up movLive with schedule for stop 7101 so GPS-only fallback (no matching pred) resolves delay.
		sched := newMovSchedStore(t.TempDir())
		// Bus at km 2.0, stop 7101 at km 7.0 (5 km away), speed 30 km/h -> 10 min ETA (12:10).
		// Schedule at 7101 is 12:04 -> +6 min late via GPS-only fallback!
		sched.record(7101, []movStopETA{{LineID: 53, Dest: "BCN", Sched: []string{"12:04"}}}, now)
		mp := &movPoller{sched: sched}
		movLive.Store(mp)

		// Include a passed prediction (left < -movPassedTolSec) so it is skipped and GPS-only fallback wins.
		preds := map[[3]int]movPrediction{
			{53, 1, 7101}: {LineID: 53, Trayecto: 1, StopID: 7101, EtaSec: []float64{-200}, At: now},
		}
		dm, st, _, _, src := ambEstimateBusDelay(s, 53, &rt, 2.0, 0, ambVeh{SpeedKmh: 30}, 0, preds, now)
		if jsNumber(dm) != 6 || st != "delayed" || src != "timetable" {
			t.Fatalf("GPS-only fallback delay: got mins=%v status=%s src=%s, want 6/delayed/timetable", dm, st, src)
		}

		// Large ageSec clamps gpsEtaSec to 0; far stop (>90m) breaks loop.
		farRt := movRoute{
			LineID: 53, Trayecto: 1, Dest: "BCN",
			Stops: []movStop{
				{ID: 7100, Name: "Start", Km: 0},
				{ID: 7199, Name: "VeryFar", Km: 100}, // > 90 min at 30 km/h
			},
		}
		if dm, st, _, _, _ := ambEstimateBusDelay(s, 53, &farRt, 0, 0, ambVeh{SpeedKmh: 30}, 0, nil, now); dm != nil || st != "unknown" {
			t.Fatalf("far stop break: got (%v, %s), want nil/unknown", dm, st)
		}
		// Large ageSec at close stop exercises gpsEtaSec < 0 -> 0 clamp.
		_, _, _, _, _ = ambEstimateBusDelay(s, 53, &rt, 6.99, 0, ambVeh{SpeedKmh: 30}, 60, nil, now)
	})

	t.Run("movAngleDiff_wraparound", func(t *testing.T) {
		cases := []struct {
			a, b, want float64
		}{
			{10, 50, 40},
			{350, 10, 20},
			{10, 350, 20},
			{20, 250, 130},
			{0, 180, 180},
		}
		for _, tc := range cases {
			if got := movAngleDiff(tc.a, tc.b); math.Abs(got-tc.want) > 1e-6 {
				t.Errorf("movAngleDiff(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		}
	})
}

func TestAmbCatalogIndexProfileDistStopNameAndLineBuses(t *testing.T) {
	prevAmb := ambVehLive.Load()
	prevCat, hadCat := rtCatalog.Load(ambAgencyID)
	t.Cleanup(func() {
		ambVehLive.Store(prevAmb)
		if hadCat {
			rtCatalog.Store(ambAgencyID, prevCat)
		} else {
			rtCatalog.Delete(ambAgencyID)
		}
		ambRouteIdxMu.Lock()
		ambRouteIdxCache = map[*rtCatalogOp]map[string][]rtRoute{}
		ambRouteIdxMu.Unlock()
	})

	t.Run("ambCatalogRouteIndex_L_prefix_no_collision", func(t *testing.T) {
		if got := ambCatalogRouteIndex(nil); got != nil {
			t.Fatalf("nil op: got %v, want nil", got)
		}
		op := &rtCatalogOp{
			Lines: []rtRoute{
				{Code: ""}, // skipped
				{Code: "L0256", Name: "Line 256", RouteIDs: []string{"", "0256"}},
				{Code: "LB1", Name: "Line LB1"},
			},
		}
		idx := ambCatalogRouteIndex(op)
		if len(idx["256"]) != 1 || idx["256"][0].Code != "L0256" {
			t.Fatalf("expected L0256 aliased under 256, got %+v", idx["256"])
		}
		if len(idx["lb1"]) != 1 || idx["lb1"][0].Code != "LB1" {
			t.Fatalf("expected LB1 under lb1, got %+v", idx["lb1"])
		}
		if len(idx["b1"]) != 0 {
			t.Fatalf("LB1 must NOT collide with B1, got %+v", idx["b1"])
		}
	})

	t.Run("ambProfileMinDistKm_geometry_fallback", func(t *testing.T) {
		if d := ambProfileMinDistKm(nil, 41.40, 2.17); !math.IsInf(d, 1) {
			t.Fatalf("nil profile: got %v, want +Inf", d)
		}
		prof := &rtLineProfile{
			Directions: []rtLineDirection{{
				DirectionID: 0,
				Stops:       nil, // empty stops forces geometry fallback
				Geometry:    [][2]float64{{41.4000, 2.1700}, {41.4100, 2.1800}},
			}},
		}
		d := ambProfileMinDistKm(prof, 41.4000, 2.1700)
		if math.IsInf(d, 1) || d > 0.01 {
			t.Fatalf("geometry fallback distance = %v, want ~0", d)
		}
	})

	t.Run("ambByLineLookup_and_catalogOpsEqual_guards", func(t *testing.T) {
		if got := ambByLineLookup(nil, "10"); got != nil {
			t.Errorf("empty map: got %v, want nil", got)
		}
		if got := ambByLineLookup(map[string][]ambVeh{"10": {{Line: "10"}}}, "   "); got != nil {
			t.Errorf("empty norm: got %v, want nil", got)
		}
		// Bare digits matching "l" + trimmed variant.
		byLine := map[string][]ambVeh{"l256": {{Line: "L256", VehID: "V9"}}}
		if got := ambByLineLookup(byLine, "256"); len(got) != 1 || got[0].VehID != "V9" {
			t.Errorf("l+trimmed lookup: got %+v", got)
		}
		if catalogOpsEqual([]*rtCatalogOp{nil}, []*rtCatalogOp{nil, nil}) {
			t.Errorf("catalogOpsEqual with mismatched lengths returned true")
		}
	})

	t.Run("ambLineBuses_cached_index_anon_dedup_and_zero_obs", func(t *testing.T) {
		now := time.Date(2026, 12, 16, 13, 0, 0, 0, madrid)
		ap := &ambVehPoller{}
		ambVehLive.Store(ap)

		// Nil / stale snapshot -> empty.
		if buses, stale := ambLineBuses(ambAgencyID, "256", "both", now); len(buses) != 0 || stale != 0 {
			t.Fatalf("nil snap: got len=%d stale=%d", len(buses), stale)
		}
		ap.snap.Store(&ambVehSnapshot{At: now.Add(-ambVehMaxAge - time.Minute)})
		if buses, stale := ambLineBuses(ambAgencyID, "256", "both", now); len(buses) != 0 || stale != 0 {
			t.Fatalf("stale snap: got len=%d stale=%d", len(buses), stale)
		}

		// Catalog has L0256 with RouteIDs ["256", "0256"]; querying code "256" uses cachedAmbRouteIndex fallback!
		op := &rtCatalogOp{
			Lines: []rtRoute{{Code: "L0256", Name: "Line 256", RouteIDs: []string{"256", "0256"}}},
			Profiles: map[string]*rtLineProfile{
				"L0256": {Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{
					{ID: "S1", Name: "Stop 1", Lat: 41.45, Lon: 2.25},
					{ID: "S2", Name: "Stop 2", Lat: 41.44, Lon: 2.24},
				}}}},
				"UNLISTED": {Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{
					{ID: "U1", Name: "Unlisted 1", Lat: 41.45, Lon: 2.25},
				}}}},
			},
		}
		rtCatalog.Store(ambAgencyID, op)

		// Same anonymous bus (VehID == "") present under both "256" and "0256" with zero ObservedAt -> deduped to 1 bus!
		ap.snap.Store(&ambVehSnapshot{
			At: now,
			ByLine: map[string][]ambVeh{
				"256":  {{Line: "256", Dir: 1, Lat: 41.45, Lon: 2.25, VehID: ""}},
				"0256": {{Line: "0256", Dir: 1, Lat: 41.45, Lon: 2.25, VehID: ""}},
			},
		})
		buses, stale := ambLineBuses(ambAgencyID, "256", "both", now)
		if len(buses) != 1 || stale != 0 {
			t.Fatalf("cached index + anon dedup + zero obs: want 1 bus / 0 stale, got %d / %d (%s)", len(buses), stale, toJSON(buses))
		}

		// Unlisted line with profile in op.Profiles[code] and no matching vehicles -> hits op.Profiles[code] and len(vs)==0.
		if buses, stale := ambLineBuses(ambAgencyID, "UNLISTED", "both", now); len(buses) != 0 || stale != 0 {
			t.Fatalf("unlisted empty: want 0/0, got %d/%d", len(buses), stale)
		}
	})
}

func TestAmbResolveCatalogMatchSpatialCapAndNoGeometry(t *testing.T) {
	now := time.Now().Truncate(time.Second)

	// 1. Direct ambResolveCatalogMatch: reject vehicles > 3.0 km from colliding
	// moventis_lleida, moventis_sarfa, and gencat_bus routes.
	lleidaOp := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Lines:    []rtRoute{{Code: "L1", Name: "Lleida Interior"}},
		Profiles: map[string]*rtLineProfile{
			"L1": {Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{Lat: 41.617, Lon: 0.620}}}}},
		},
	}
	sarfaOp := &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Lines:    []rtRoute{{Code: "1", Name: "Girona - Costa Brava"}},
		Profiles: map[string]*rtLineProfile{
			"1": {Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{Lat: 41.979, Lon: 2.821}}}}},
		},
	}
	gencatOp := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Lines: []rtRoute{
			{Code: "L0777", DisplayCode: "777", Name: "La Seu d'Urgell - Puigcerdà"},
			{Code: "L0888", DisplayCode: "888", Name: "No-profile nil route"},
			{Code: "L0889", DisplayCode: "889", Name: "Empty-profile route"},
		},
		Profiles: map[string]*rtLineProfile{
			"L0777": {Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{Lat: 42.356, Lon: 1.462}}}}},
			"L0889": {Directions: []rtLineDirection{{DirectionID: 0}}}, // no stops or geometry -> +Inf
		},
	}
	catalogs := []ambCatalogEntry{
		{info: movLleidaOperator, op: lleidaOp, routeIdx: ambCatalogRouteIndex(lleidaOp)},
		{info: movSarfaOperator, op: sarfaOp, routeIdx: ambCatalogRouteIndex(sarfaOp)},
		{info: gencatBusOperator, op: gencatOp, routeIdx: ambCatalogRouteIndex(gencatOp)},
	}

	bcnLat, bcnLon := 41.387, 2.170
	for _, tc := range []struct {
		name string
		line string
	}{
		{name: "distant_moventis_lleida", line: "L1"},
		{name: "distant_moventis_sarfa", line: "1"},
		{name: "distant_gencat_bus", line: "777"},
		{name: "non_amb_nil_profile", line: "888"},
		{name: "non_amb_empty_profile", line: "889"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry, route, matched := ambResolveCatalogMatch(ambVeh{
				Line: tc.line, Lat: bcnLat, Lon: bcnLon, VehID: "V_" + tc.name, ObservedAt: now,
			}, catalogs, nil)
			if matched || entry != nil || route.Code != "" {
				t.Fatalf("ambResolveCatalogMatch(%q) = (entry=%v, route=%q, matched=%v), want unmatched",
					tc.line, entry, route.Code, matched)
			}
		})
	}

	// 2. End-to-end ambCatalogVehicles: unmatched distant collisions fall back to
	// unlinked AMB vehicles (agencyId="amb", lineRef=nil) and never attach to
	// distant moventis_lleida, moventis_sarfa, or gencat_bus entries.
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevSarfa, hadSarfa := rtCatalog.Load(movSarfaAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	prevAmb, hadAmb := rtCatalog.Load(ambAgencyID)
	restore := func(id string, prev any, had bool) {
		if had {
			rtCatalog.Store(id, prev)
		} else {
			rtCatalog.Delete(id)
		}
	}
	rtCatalog.Delete(ambAgencyID)
	rtCatalog.Store(movLleidaAgencyID, lleidaOp)
	rtCatalog.Store(movSarfaAgencyID, sarfaOp)
	rtCatalog.Store(gencatBusAgencyID, gencatOp)
	t.Cleanup(func() {
		restore(ambAgencyID, prevAmb, hadAmb)
		restore(movLleidaAgencyID, prevLleida, hadLleida)
		restore(movSarfaAgencyID, prevSarfa, hadSarfa)
		restore(gencatBusAgencyID, prevGencat, hadGencat)
	})

	origAmb := ambVehLive.Load()
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			"l1":  {{Line: "L1", Dir: 1, Lat: bcnLat, Lon: bcnLon, VehID: "v_lleida_far", ObservedAt: now}},
			"1":   {{Line: "1", Dir: 1, Lat: bcnLat, Lon: bcnLon, VehID: "v_sarfa_far", ObservedAt: now}},
			"777": {{Line: "777", Dir: 1, Lat: bcnLat, Lon: bcnLon, VehID: "v_gencat_far", ObservedAt: now}},
			"888": {{Line: "888", Dir: 1, Lat: bcnLat, Lon: bcnLon, VehID: "v_gencat_noprof", ObservedAt: now}},
		},
	})
	ambVehLive.Store(ap)
	t.Cleanup(func() { ambVehLive.Store(origAmb) })

	all := ambCatalogVehicles(now, nil)
	if len(all) != 4 {
		t.Fatalf("expected 4 fallback unlinked AMB vehicles, got %d (%s)", len(all), toJSON(all))
	}
	for _, raw := range all {
		o := raw.(*Obj)
		if got := o.Str("agencyId"); got != ambAgencyID {
			t.Errorf("vehicle %s misattributed to agencyId=%q, want %q (%s)", o.Str("vehicleId"), got, ambAgencyID, toJSON(o))
		}
		if o.Get("lineRef") != nil {
			t.Errorf("vehicle %s should have nil lineRef when unmatched, got %v (%s)", o.Str("vehicleId"), o.Get("lineRef"), toJSON(o))
		}
	}
}

func TestCachedAmbRouteIndexImmediateEviction(t *testing.T) {
	prevAmb, hadAmb := rtCatalog.Load(ambAgencyID)
	ambRouteIdxMu.Lock()
	prevCache := ambRouteIdxCache
	ambRouteIdxCache = map[*rtCatalogOp]map[string][]rtRoute{}
	ambRouteIdxMu.Unlock()
	t.Cleanup(func() {
		if hadAmb {
			rtCatalog.Store(ambAgencyID, prevAmb)
		} else {
			rtCatalog.Delete(ambAgencyID)
		}
		ambRouteIdxMu.Lock()
		ambRouteIdxCache = prevCache
		ambRouteIdxMu.Unlock()
	})

	op1 := &rtCatalogOp{Lines: []rtRoute{{Code: "B25", Name: "v1"}}}
	op2 := &rtCatalogOp{Lines: []rtRoute{{Code: "B25", Name: "v2"}}}

	rtCatalog.Store(ambAgencyID, op1)
	idx1 := cachedAmbRouteIndex(op1)
	if got := idx1[ambNormLine("B25")]; len(got) != 1 || got[0].Name != "v1" {
		t.Fatalf("unexpected op1 index: %+v", idx1)
	}

	// Replace op1 with op2 in rtCatalog; the very next miss must immediately evict op1.
	rtCatalog.Store(ambAgencyID, op2)
	idx2 := cachedAmbRouteIndex(op2)
	if got := idx2[ambNormLine("B25")]; len(got) != 1 || got[0].Name != "v2" {
		t.Fatalf("unexpected op2 index: %+v", idx2)
	}

	ambRouteIdxMu.RLock()
	_, op1Cached := ambRouteIdxCache[op1]
	_, op2Cached := ambRouteIdxCache[op2]
	cacheLen := len(ambRouteIdxCache)
	ambRouteIdxMu.RUnlock()

	if op1Cached {
		t.Fatal("superseded *rtCatalogOp op1 was not immediately evicted from ambRouteIdxCache")
	}
	if !op2Cached || cacheLen != 1 {
		t.Fatalf("expected only op2 in ambRouteIdxCache, got op2Cached=%v len=%d", op2Cached, cacheLen)
	}
}

func TestAmbNextTerminalDepartureBoardableAndConcurrentInit(t *testing.T) {
	today := time.Date(2026, 12, 16, 14, 0, 0, 0, madrid)
	dayStart := today.AddDate(0, 0, -1).Format("20060102")
	dayEnd := today.AddDate(0, 0, 1).Format("20060102")

	rtOut := movRoute{
		LineID: 53, Trayecto: 1, Dest: "BCN",
		Stops: []movStop{
			{ID: 7100, Name: "Start", Lat: 41.5500, Lon: 2.4500, Km: 0.0},
			{ID: 7101, Name: "Mid", Lat: 41.5000, Lon: 2.4000, Km: 7.0},
			{ID: 7102, Name: "End", Lat: 41.4500, Lon: 2.3500, Km: 14.0},
		},
	}
	rtInSeparate := movRoute{
		LineID: 53, Trayecto: 2, Dest: "Mataro",
		Stops: []movStop{
			rtOut.Stops[2],
			rtOut.Stops[1],
			{ID: 99999, Name: "DropOff", Lat: rtOut.Stops[0].Lat, Lon: rtOut.Stops[0].Lon, Km: 14.0},
		},
	}
	rtInShared := movRoute{
		LineID: 53, Trayecto: 2, Dest: "Mataro",
		Stops: []movStop{
			rtOut.Stops[2],
			rtOut.Stops[1],
			{ID: 7100, Name: "Start", Lat: rtOut.Stops[0].Lat, Lon: rtOut.Stops[0].Lon, Km: 14.0},
		},
	}
	sSeparate := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{53: {rtOut, rtInSeparate}},
	}
	sShared := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{53: {rtOut, rtInShared}},
	}

	t.Run("ignores_dropoff_arrivals_at_separate_stop_during_layover_and_eos", func(t *testing.T) {
		gcOnce.Do(func() {})
		prevGC := gcLoaded
		t.Cleanup(func() { gcLoaded = prevGC })

		svcKey := "SVC1"
		gcLoaded = &gcData{
			Services: map[string]gcService{
				svcKey: {
					Start: dayStart,
					End:   dayEnd,
					Days:  [7]int{1, 1, 1, 1, 1, 1, 1},
				},
			},
			byMovLine: map[int]*gcLine{53: {Code: "C-10"}},
			lineSvc:   map[int]map[string]bool{53: {svcKey: true}},
			times: map[[4]int][]gcStopTime{
				// Outgoing boardable departures at origin stop 7100: 14:02 and 22:00.
				{53, 7100, -1, 1}: {
					{trip: gcTestTrip(svcKey), sec: 14*3600 + 2*60},
					{trip: gcTestTrip(svcKey), sec: 22 * 3600},
				},
				// Incoming drop-off arrivals at stop 99999: 13:35 (mid-day) and 22:25 (post-EOS).
				{53, 99999, -1, 0}: {
					{trip: gcTestTrip(svcKey), sec: 13*3600 + 35*60},
					{trip: gcTestTrip(svcKey), sec: 22*3600 + 25*60},
				},
				{53, 99999, -1, 1}: {
					{trip: gcTestTrip(svcKey), sec: 13*3600 + 35*60},
					{trip: gcTestTrip(svcKey), sec: 22*3600 + 25*60},
				},
			},
			added:   map[string]map[string]bool{},
			removed: map[string]map[string]bool{},
			effDate: map[[2]string]string{},
		}

		// Mid-day layover: bus arrives at 13:20. Incoming drop-off at 13:35 on stop 99999
		// must NOT override the real 14:02 outgoing departure at stop 7100.
		obsMid := time.Date(today.Year(), today.Month(), today.Day(), 13, 20, 0, 0, madrid)
		wantDep := time.Date(today.Year(), today.Month(), today.Day(), 14, 2, 0, 0, madrid)
		dep, known := ambNextTerminalDeparture(sSeparate, 53, rtOut.Stops[0].Lat, rtOut.Stops[0].Lon, nil, obsMid, today)
		if !known || !dep.Equal(wantDep) {
			t.Fatalf("mid-day ambNextTerminalDeparture = (%v, %v), want (%v, true)", dep, known, wantDep)
		}
		if res, ok := ambResolveVeh(sSeparate, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 2, Lat: rtOut.Stops[0].Lat, Lon: rtOut.Stops[0].Lon, VehID: "V20",
			ObservedAt: obsMid, MoveAt: obsMid.Add(-3 * time.Minute),
		}, nil, obsMid.Add(25*time.Minute), obsMid.Add(25*time.Minute)); !ok || !res.isTerminalLayover {
			t.Fatalf("expected bus to stay held at 13:45 (past 13:35 drop-off arrival), got ok=%v res=%+v", ok, res)
		}

		// End-of-service: bus arrives at 22:10 after the 22:00 last outgoing trip.
		// Incoming drop-off at 22:25 on stop 99999 must NOT keep the bus ghosting.
		obsEOS := time.Date(today.Year(), today.Month(), today.Day(), 22, 10, 0, 0, madrid)
		depEOS, knownEOS := ambNextTerminalDeparture(sSeparate, 53, rtOut.Stops[0].Lat, rtOut.Stops[0].Lon, nil, obsEOS, obsEOS.Add(3*time.Minute))
		if !knownEOS {
			t.Fatalf("EOS ambNextTerminalDeparture expected known=true, got false")
		}
		if !depEOS.IsZero() && depEOS.Sub(obsEOS) <= ambVehTerminalHoldMax {
			t.Fatalf("EOS ambNextTerminalDeparture picked drop-off arrival %v within hold max", depEOS)
		}
		if _, ok := ambResolveVeh(sSeparate, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 2, Lat: rtOut.Stops[0].Lat, Lon: rtOut.Stops[0].Lon, VehID: "V21",
			ObservedAt: obsEOS, MoveAt: obsEOS.Add(-3 * time.Minute),
		}, nil, obsEOS.Add(3*time.Minute), obsEOS.Add(3*time.Minute)); ok {
			t.Fatalf("expected EOS bus to drop promptly instead of ghosting on 22:25 drop-off arrival")
		}
	})

	t.Run("shared_origin_and_dropoff_stop_id_excludes_final_arrivals", func(t *testing.T) {
		gcOnce.Do(func() {})
		prevGC := gcLoaded
		t.Cleanup(func() { gcLoaded = prevGC })

		g := &gcData{
			Services: map[string]gcService{
				"1": {Start: dayStart, End: dayEnd, Days: [7]int{1, 1, 1, 1, 1, 1, 1}},
			},
			Lines: []gcLine{
				{
					Code: "C-10",
					Directions: []gcDir{
						{
							DirectionID: 0,
							Stops: []gcStop{
								{ID: "S_SHARED", Lat: rtOut.Stops[0].Lat, Lon: rtOut.Stops[0].Lon},
								{ID: "S_END", Lat: rtOut.Stops[2].Lat, Lon: rtOut.Stops[2].Lon},
							},
							Patterns: []gcPattern{{Trips: 2, Stops: []int{0, 1}}},
							Trips: []gcTrip{
								{Service: "1", Pattern: 0, Times: []string{"14:02:00", "14:40:00"}},
								{Service: "1", Pattern: 0, Times: []string{"22:00:00", "22:35:00"}},
							},
						},
						{
							DirectionID: 1,
							Stops: []gcStop{
								{ID: "S_END", Lat: rtOut.Stops[2].Lat, Lon: rtOut.Stops[2].Lon},
								{ID: "S_SHARED", Lat: rtOut.Stops[0].Lat, Lon: rtOut.Stops[0].Lon},
							},
							Patterns: []gcPattern{{Trips: 2, Stops: []int{0, 1}}},
							Trips: []gcTrip{
								{Service: "1", Pattern: 0, Times: []string{"13:00:00", "13:35:00"}},
								{Service: "1", Pattern: 0, Times: []string{"21:50:00", "22:25:00"}},
							},
						},
					},
				},
			},
		}
		g.Crosswalk.LineIds = map[string]int{"C-10": 53}
		g.Crosswalk.Stops = map[string]struct {
			Gtfs string `json:"gtfs"`
			Code string `json:"code"`
		}{
			"7100": {Gtfs: "S_SHARED"},
		}
		g.index()
		gcLoaded = g

		obsMid := time.Date(today.Year(), today.Month(), today.Day(), 13, 20, 0, 0, madrid)
		wantArr := time.Date(today.Year(), today.Month(), today.Day(), 13, 35, 0, 0, madrid)
		wantDep := time.Date(today.Year(), today.Month(), today.Day(), 14, 2, 0, 0, madrid)

		// Existing nextDeparture keeps including final drop-off arrivals (for movDueFunc).
		if got, ok := g.nextDeparture(53, 7100, obsMid); !ok || !got.Equal(wantArr) {
			t.Fatalf("nextDeparture = (%v, %v), want (%v, true)", got, ok, wantArr)
		}
		// nextBoardableDeparture excludes final drop-off arrivals at the shared stop.
		if got, ok := g.nextBoardableDeparture(53, 7100, obsMid); !ok || !got.Equal(wantDep) {
			t.Fatalf("nextBoardableDeparture = (%v, %v), want (%v, true)", got, ok, wantDep)
		}
		// ambNextTerminalDeparture uses nextBoardableDeparture on the shared stop ID.
		if got, known := ambNextTerminalDeparture(sShared, 53, rtOut.Stops[0].Lat, rtOut.Stops[0].Lon, nil, obsMid, today); !known || !got.Equal(wantDep) {
			t.Fatalf("shared-stop ambNextTerminalDeparture = (%v, %v), want (%v, true)", got, known, wantDep)
		}

		// End-of-service at shared stop: 22:25 incoming arrival must be excluded.
		obsEOS := time.Date(today.Year(), today.Month(), today.Day(), 22, 10, 0, 0, madrid)
		if _, ok := ambResolveVeh(sShared, 53, movLine{ID: 53, Code: "C-10"}, ambVeh{
			Line: "C-10", Dir: 2, Lat: rtOut.Stops[0].Lat, Lon: rtOut.Stops[0].Lon, VehID: "V22",
			ObservedAt: obsEOS, MoveAt: obsEOS.Add(-3 * time.Minute),
		}, nil, obsEOS.Add(3*time.Minute), obsEOS.Add(3*time.Minute)); ok {
			t.Fatalf("expected EOS bus at shared origin/drop-off stop to drop instead of holding until 22:25 arrival")
		}
	})

	t.Run("concurrent_ambNextTerminalDeparture_and_gencatData_lazy_init", func(t *testing.T) {
		prevRoot := appRoot
		prevGC := gcLoaded
		t.Cleanup(func() {
			appRoot = prevRoot
			gcOnce = sync.Once{}
			gcOnce.Do(func() {})
			gcLoaded = prevGC
		})

		tmpDir := t.TempDir()
		dataDir := filepath.Join(tmpDir, "src", "data")
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dataDir, err)
		}
		fixture := map[string]any{
			"lines": []map[string]any{
				{
					"code": "C-10",
					"directions": []map[string]any{
						{
							"directionId": 0,
							"stops": []map[string]any{
								{"id": "S_ORIGIN", "lat": rtOut.Stops[0].Lat, "lon": rtOut.Stops[0].Lon},
								{"id": "S_END", "lat": rtOut.Stops[2].Lat, "lon": rtOut.Stops[2].Lon},
							},
							"patterns": []map[string]any{{"trips": 1, "stops": []int{0, 1}}},
							"trips":    []map[string]any{{"service": "1", "pattern": 0, "times": []string{"14:02:00", "14:40:00"}}},
						},
					},
				},
			},
			"services": map[string]any{
				"1": map[string]any{
					"start": dayStart,
					"end":   dayEnd,
					"days":  []int{1, 1, 1, 1, 1, 1, 1},
				},
			},
			"crosswalk": map[string]any{
				"lineIds": map[string]int{"C-10": 53},
				"stops": map[string]any{
					"7100": map[string]string{"gtfs": "S_ORIGIN"},
				},
			},
		}
		raw, err := json.Marshal(fixture)
		if err != nil {
			t.Fatalf("marshal fixture: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "gencat_casas.json"), raw, 0o644); err != nil {
			t.Fatalf("write fixture: %v", err)
		}

		appRoot = tmpDir
		gcOnce = sync.Once{}
		gcLoaded = nil

		obsMid := time.Date(today.Year(), today.Month(), today.Day(), 13, 20, 0, 0, madrid)
		wantDep := time.Date(today.Year(), today.Month(), today.Day(), 14, 2, 0, 0, madrid)

		const workers = 16
		start := make(chan struct{})
		errCh := make(chan string, workers)
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				<-start
				if id%2 == 0 {
					if g := gencatData(); g == nil {
						errCh <- "gencatData() returned nil"
					}
					return
				}
				dep, known := ambNextTerminalDeparture(sSeparate, 53, rtOut.Stops[0].Lat, rtOut.Stops[0].Lon, nil, obsMid, today)
				if !known || !dep.Equal(wantDep) {
					errCh <- "ambNextTerminalDeparture missed lazy-loaded departure"
				}
			}(i)
		}
		close(start)
		wg.Wait()
		close(errCh)
		for msg := range errCh {
			t.Error(msg)
		}
	})
}

// A bus's answer has its keys where the ambKV positions say, with no room for
// more, and what is filled in for one answer does not stay for the next.
func TestAmbAnswerIsBuiltAnew(t *testing.T) {
	now := time.Now()
	rec := precomputeAmbCatalogVeh(ambVeh{Line: "X9", VehID: "7", Lat: 41.4, Lon: 2.1, ObservedAt: now}, now, ambOperator, nil, rtRoute{}, false)
	kvs := rec.answer()
	for i, key := range map[int]string{
		ambKVDirection: "direction", ambKVDirectionID: "directionId", ambKVDestination: "destination",
		ambKVBearing: "bearing", ambKVPredictionAgeSec: "predictionAgeSec", ambKVAgeSec: "ageSec",
		ambKVDelayMins: "delayMins", ambKVDelayMinutes: "delayMinutes", ambKVDelayStatus: "delayStatus",
		ambKVDelayBadgeText: "delayBadgeText",
	} {
		if kvs[i].k != key {
			t.Errorf("key %d is %q, want %q", i, kvs[i].k, key)
		}
	}
	if len(kvs) != cap(kvs) {
		t.Errorf("%d keys in room for %d", len(kvs), cap(kvs))
	}
	first := rec.toJSON(now, map[string]ambVehTripLive{"7": {delayMins: 4, hasDelay: true}})
	if first.Get("delayMins") != 4.0 || rec.toJSON(now, nil).Get("delayMins") != nil {
		t.Error("a delay must be in its answer only")
	}
}
