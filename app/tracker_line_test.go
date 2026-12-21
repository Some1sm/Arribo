package main

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// installSyntheticLine1Schedule installs a deterministic asymmetric winter+summer schedule
// for line "1" (dir 0: 1 active trip at 12:30, dir 1: 3 active trips at 12:30) and restores
// all package-level calendar/schedule globals via t.Cleanup.
func installSyntheticLine1Schedule(t *testing.T, dir0Deps, dir1Deps []string, dir0TravelSec, dir1TravelSec float64) {
	t.Helper()
	saveCalendarAndScheduleGlobals(t)

	mkDir := func(dirID, name string, deps []string, travelSec float64) *SchedDirection {
		return &SchedDirection{
			DirID:              dirID,
			PathID:             dirID,
			Direction:          dirID,
			DirectionName:      name,
			OriginStop:         O("id", "O"+dirID, "name", "Origin "+dirID),
			TerminalStop:       O("id", "T"+dirID, "name", "Terminal "+dirID),
			TotalTravelSec:     travelSec,
			TotalTravelMinutes: travelSec / 60,
			Schedules: map[string][]string{
				"weekday":  deps,
				"saturday": deps,
				"sunday":   deps,
			},
			DayTravelSec: map[string]float64{
				"weekday":  travelSec,
				"saturday": travelSec,
				"sunday":   travelSec,
			},
		}
	}

	line := &SchedLine{
		LineID:              "1",
		Code:                "L1",
		LineName:            "Línia 1 Test",
		DirKeys:             []string{"0", "1"},
		DirectionIndexOrder: []string{"0", "1"},
		HasIndexOrder:       true,
		Directions: map[string]*SchedDirection{
			"0": mkDir("0", "Anada", dir0Deps, dir0TravelSec),
			"1": mkDir("1", "Tornada", dir1Deps, dir1TravelSec),
		},
	}
	grid := &schedGrid{
		lines: map[string]*SchedLine{"1": line},
		keys:  []string{"1"},
		meta:  O("source", "synthetic-test"),
	}

	scheduleMu.Lock()
	seasonGrids = map[string]*schedGrid{"winter": grid, "summer": grid}
	legacyGrid = grid
	seasonsMeta = grid.meta
	activeCache = nil
	scheduleMu.Unlock()

	fleetIvCacheMu.Lock()
	fleetIvCache = map[fleetIvKey][2][]float64{}
	fleetIvCacheMu.Unlock()
}

// buildStraightLineRoutes builds two ~4.16 km straight east-west routes (dir 0 and dir 1)
// separated in latitude by latOffsetDeg so tests can control cross-direction distances precisely.
func buildStraightLineRoutes(latOffsetDeg float64) ([]*Obj, []any) {
	mkCoords := func(lat, startLon, endLon float64) []any {
		pts := make([]any, 0, 11)
		for i := 0; i <= 10; i++ {
			lon := startLon + (endLon-startLon)*float64(i)/10.0
			pts = append(pts, O("Latitude", lat, "Longitude", lon))
		}
		return pts
	}
	mkStops := func(prefix string, lat, startLon, endLon float64) []any {
		return []any{
			O("id", prefix+"1", "name", prefix+" Start", "latitude", lat, "longitude", startLon),
			O("id", prefix+"2", "name", prefix+" Mid", "latitude", lat, "longitude", (startLon+endLon)/2),
			O("id", prefix+"3", "name", prefix+" End", "latitude", lat, "longitude", endLon),
		}
	}
	// ~4162 m west-to-east at lat=41.5400 (0.05° lon ≈ 4162 m).
	r0 := O("id", "0", "name", "Anada", "coords", mkCoords(41.5400, 2.4400, 2.4900), "stops", mkStops("A", 41.5400, 2.4400, 2.4900))
	r1 := O("id", "1", "name", "Tornada", "coords", mkCoords(41.5400+latOffsetDeg, 2.4400, 2.4900), "stops", mkStops("B", 41.5400+latOffsetDeg, 2.4400, 2.4900))
	return []*Obj{r0, r1}, []any{r0, r1}
}

func TestSynthesizeAsymmetricPerDirectionFleetCaps(t *testing.T) {
	// At 12:30:
	// - Dir 0 (travel 20 min): 1 active trip (12:20 -> progress 0.50)
	// - Dir 1 (travel 40 min): 3 active trips (11:55 -> 0.875, 12:10 -> 0.50, 12:25 -> 0.125)
	// Total active = 4. A naive ceil(4/2)=2 per-direction cap would drop a Dir 1 bus.
	installSyntheticLine1Schedule(
		t,
		[]string{"12:20"},
		[]string{"11:55", "12:10", "12:25"},
		20*60,
		40*60,
	)

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	// Separate dir0 and dir1 by ~1.1 km so cross-direction co-location never interferes.
	routes, allDirs := buildStraightLineRoutes(0.01)
	dateMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0) // Wednesday 12:30 Madrid

	synth, status := tr.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, nil, dateMs, nil)

	dir0Count, dir1Count := 0, 0
	for _, b := range synth {
		switch b.Str("direction") {
		case "0":
			dir0Count++
		case "1":
			dir1Count++
		}
	}
	if dir0Count != 1 || dir1Count != 3 {
		t.Fatalf("asymmetric synthesis counts dir0=%d dir1=%d, want 1 and 3 (status=%s)", dir0Count, dir1Count, toJSON(status))
	}
	if status.Num("scheduledVehicles") != 4 || status.Num("estimatedVehicles") != 4 {
		t.Fatalf("fleetStatus unexpected: %s", toJSON(status))
	}

	// Single-direction query for dir 1 must also return all 3 buses (never capped at ceil(4/2)=2).
	synthDir1, statusDir1 := tr.synthesizeMissingScheduledBuses("1", "1", routes, allDirs, nil, dateMs, nil)
	if len(synthDir1) != 3 || statusDir1.Num("scheduledVehicles") != 3 {
		t.Fatalf("single-direction dir1 len=%d scheduled=%v, want 3/3", len(synthDir1), statusDir1.Get("scheduledVehicles"))
	}

	// An unpaired physical bus on dir 1 (more than 0.40 progress away from the single active trip)
	// must subtract from maxForDir so no phantom is drawn underneath it.
	installSyntheticLine1Schedule(t, []string{}, []string{"12:28"}, 20*60, 40*60) // 1 active trip at progress 0.05
	tr.ghostHysteresisMemory = newJSMap()
	// Place real physical bus at end of dir 1 (progress ~0.95, diff=0.90 > 0.40 -> unpaired).
	unpairedBus := O(
		"vehicleId", "2670", "lineId", "1", "direction", "1",
		"lat", 41.5500, "lon", 2.4880,
		"isRealTime", true, "isEstimated", false,
	)
	synthUnpaired, statusUnpaired := tr.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, []*Obj{unpairedBus}, dateMs, nil)
	if len(synthUnpaired) != 0 {
		t.Fatalf("expected 0 ghosts when unpaired physical bus consumes dir allowance, got %d (%s)", len(synthUnpaired), toJSON(statusUnpaired))
	}
}

func TestSynthesizeColocationGuardsAndHysteresis(t *testing.T) {
	// Dir 0 has two active trips at 12:30 (travel 40 min):
	// - 12:10 -> progress 0.50 -> lon = 2.4650
	// - 12:22 -> progress 0.20 -> lon = 2.4500
	installSyntheticLine1Schedule(t, []string{"12:10", "12:22"}, []string{}, 40*60, 40*60)

	// Separate dir0 (lat 41.5400) and dir1 (lat 41.5415, ~167 m north -> inside 250m cross-dir guard).
	routes, allDirs := buildStraightLineRoutes(0.0015)
	dateMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)

	// 1. Same-direction bus 50 m away from ghost at progress 0.50 (lon 2.4650) suppresses it
	//    when the real bus pairs with the OTHER trip (12:22? No, 12:22 is 0.30 away; place bus
	//    at lon 2.4656 (~50m east) paired with a 12:10 trip? Wait: to test co-location without
	//    pairing consuming the ghost's trip, have a real bus pair with a closer trip at 12:08
	//    while 12:10 is unpaired and within 100m, OR put a real bus on dir 1 for cross-dir).
	// Setup: Dir 0 has 12:09 (prog 0.525, lon 2.46625) and 12:10 (prog 0.50, lon 2.4650).
	// Distance between 2.46625 and 2.4650 is ~104 m. Put real bus at lon 2.4658 (~67 m from 12:10, ~37 m from 12:09):
	// it pairs with 12:09 (closer), leaving 12:10 unpaired but ~67 m (< 100 m) from the real bus!
	installSyntheticLine1Schedule(t, []string{"12:09", "12:10"}, []string{}, 40*60, 40*60)

	w1, _ := newTestNearbyWorld(0)
	tr1 := w1.tracker
	busSameClose := O(
		"vehicleId", "2671", "lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.4658, // ~37m from 12:09 (pairs with 12:09), ~67m from 12:10 (< 100m!)
		"isRealTime", true, "isEstimated", false,
	)
	synthClose, statusClose := tr1.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, []*Obj{busSameClose}, dateMs, nil)
	if len(synthClose) != 0 {
		t.Fatalf("same-dir bus ~67m away must suppress new ghost; got %d ghosts", len(synthClose))
	}
	if statusClose.ObjAt("notDrawn").Num("colocated") != 1 {
		t.Fatalf("expected notDrawn.colocated=1, got %s", toJSON(statusClose.ObjAt("notDrawn")))
	}

	// 2. Same-direction bus ~450 m away must NOT suppress the ghost.
	// Dir 0 has 12:04 (prog 0.65, lon 2.4725) and 12:10 (prog 0.50, lon 2.4650) -> ~624 m apart.
	// Real bus at lon 2.4704 (~450 m east of 12:10, ~175 m west of 12:04 -> pairs with 12:04).
	installSyntheticLine1Schedule(t, []string{"12:04", "12:10"}, []string{}, 40*60, 40*60)
	w2, _ := newTestNearbyWorld(0)
	tr2 := w2.tracker
	busSameFar := O(
		"vehicleId", "2672", "lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.4704, // ~450 m from 12:10 (> 100 m)
		"isRealTime", true, "isEstimated", false,
	)
	synthFar, _ := tr2.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, []*Obj{busSameFar}, dateMs, nil)
	if len(synthFar) != 1 || synthFar[0].Str("departureTime") != "12:10" {
		t.Fatalf("same-dir bus ~450m away must NOT suppress 12:10 ghost; got %d ghosts", len(synthFar))
	}

	// 3. Cross-direction guard (250 m): Dir 0 has 12:10 (lat 41.5400, lon 2.4650).
	//    Dir 1 has 12:10 (lat 41.5415, lon 2.4650) with a real bus on dir 1 at (41.5415, 2.4650),
	//    which is ~167 m north (< 250 m cross-dir threshold).
	installSyntheticLine1Schedule(t, []string{"12:10"}, []string{"12:10"}, 40*60, 40*60)
	w3, _ := newTestNearbyWorld(0)
	tr3 := w3.tracker
	busCrossClose := O(
		"vehicleId", "2673", "lineId", "1", "direction", "1",
		"lat", 41.5415, "lon", 2.4650, // ~167 m from dir 0 ghost (< 250 m)
		"isRealTime", true, "isEstimated", false,
	)
	synthCrossClose, statusCrossClose := tr3.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, []*Obj{busCrossClose}, dateMs, nil)
	if len(synthCrossClose) != 0 || statusCrossClose.ObjAt("notDrawn").Num("colocated") != 1 {
		t.Fatalf("cross-dir bus ~167m away (<250m) must suppress new dir 0 ghost; got len=%d status=%s", len(synthCrossClose), toJSON(statusCrossClose))
	}

	// 4. Hysteresis hold: if the ghost was drawn recently, the same ~167 m cross-dir blocker
	//    (inside 600 m release radius) holds the ghost drawn instead of flickering it away.
	tr3.markGhostDrawn("1|0|12:10")
	synthHeld, _ := tr3.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, []*Obj{busCrossClose}, dateMs, nil)
	if len(synthHeld) != 1 || synthHeld[0].Str("vehicleId") != "EST_1_0_1210" {
		t.Fatalf("hysteresis should hold recently-drawn ghost against blocker; got %d ghosts", len(synthHeld))
	}

	// 5. Hysteresis expiry: once timestamp is older than ghostHysteresisTTLMs (300000 ms),
	//    the entry is pruned and the blocker suppresses the ghost again.
	tr3.ghostHysteresisMemory.Set("1|0|12:10", float64(nowMs())-ghostHysteresisTTLMs-5000)
	if tr3.wasGhostDrawnRecently("1|0|12:10") {
		t.Fatal("expired ghostHysteresisMemory entry should return false")
	}
	synthExpired, _ := tr3.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, []*Obj{busCrossClose}, dateMs, nil)
	if len(synthExpired) != 0 {
		t.Fatalf("expired hysteresis entry must allow co-location suppression again; got %d ghosts", len(synthExpired))
	}

	// 6. Cross-direction bus > 250 m away (~334 m north) must NOT suppress a new ghost.
	routesWide, allDirsWide := buildStraightLineRoutes(0.0030) // ~334 m apart
	w4, _ := newTestNearbyWorld(0)
	tr4 := w4.tracker
	busCrossFar := O(
		"vehicleId", "2674", "lineId", "1", "direction", "1",
		"lat", 41.5430, "lon", 2.4650, // ~334 m from dir 0 ghost (> 250 m)
		"isRealTime", true, "isEstimated", false,
	)
	synthCrossFar, _ := tr4.synthesizeMissingScheduledBuses("1", "both", routesWide, allDirsWide, []*Obj{busCrossFar}, dateMs, nil)
	if len(synthCrossFar) != 1 || synthCrossFar[0].Str("direction") != "0" {
		t.Fatalf("cross-dir bus ~334m away (>250m) must NOT suppress dir 0 ghost; got %d ghosts", len(synthCrossFar))
	}
}

func TestGhostHysteresisMemory256EntryPruning(t *testing.T) {
	w, _ := newTestNearbyWorld(0)
	tr := w.tracker

	base := float64(nowMs()) - 10000
	for i := 0; i < 270; i++ {
		key := fmt.Sprintf("1|0|%02d:%02d", i/60, i%60)
		tr.ghostHysteresisMemory.Set(key, base+float64(i))
	}
	tr.pruneGhostHysteresis()

	if tr.ghostHysteresisMemory.Len() != 256 {
		t.Fatalf("ghostHysteresisMemory len = %d, want 256", tr.ghostHysteresisMemory.Len())
	}
	// Oldest 14 entries (0..13) must be evicted; newest (14..269) retained.
	for i := 0; i < 14; i++ {
		key := fmt.Sprintf("1|0|%02d:%02d", i/60, i%60)
		if tr.ghostHysteresisMemory.Has(key) {
			t.Fatalf("expected oldest key %q to be pruned", key)
		}
	}
	if !tr.ghostHysteresisMemory.Has("1|0|00:14") || !tr.ghostHysteresisMemory.Has("1|0|04:29") {
		t.Fatal("expected newer keys to survive 256-entry pruning")
	}
}

func TestDeadReckonedVsLiveAndEstimatedAccounting(t *testing.T) {
	// 3 active trips on dir 0 at 12:30 (travel 40 min):
	// - 11:58 (prog 0.80, lon 2.4800) -> covered by live GPS bus
	// - 12:10 (prog 0.50, lon 2.4650) -> covered by dead-reckoned physical bus
	// - 12:22 (prog 0.20, lon 2.4500) -> uncovered -> 1 synthesized ghost
	installSyntheticLine1Schedule(t, []string{"11:58", "12:10", "12:22"}, []string{}, 40*60, 40*60)

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	routes, allDirs := buildStraightLineRoutes(0.01)
	dateMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)

	liveBus := O(
		"vehicleId", "2681", "lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.4800,
		"isRealTime", true, "isEstimated", false,
	)
	deadReckonedBus := O(
		"vehicleId", "2682", "lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.4650,
		"isRealTime", false, "isEstimated", true, // physical bus with stale GPS -> dead-reckoned
	)

	for _, dirArg := range []any{"both", "0"} {
		tr.ghostHysteresisMemory = newJSMap()
		synth, status := tr.synthesizeMissingScheduledBuses("1", dirArg, routes, allDirs, []*Obj{liveBus, deadReckonedBus}, dateMs, nil)

		if len(synth) != 1 {
			t.Fatalf("dir=%v: expected 1 synthesized ghost, got %d", dirArg, len(synth))
		}
		if status.Num("liveGpsVehicles") != 1 {
			t.Fatalf("dir=%v: liveGpsVehicles = %v, want 1", dirArg, status.Get("liveGpsVehicles"))
		}
		if status.Num("deadReckonedVehicles") != 1 {
			t.Fatalf("dir=%v: deadReckonedVehicles = %v, want 1", dirArg, status.Get("deadReckonedVehicles"))
		}
		// estimatedVehicles = ghosts (1) + deadReckonedVehicles (1) = 2.
		if status.Num("estimatedVehicles") != 2 {
			t.Fatalf("dir=%v: estimatedVehicles = %v, want 2 (1 ghost + 1 dead-reckoned)", dirArg, status.Get("estimatedVehicles"))
		}
		// Total accounted = liveGps (1) + estimated (2) = 3 == scheduledVehicles (3).
		if status.Num("liveGpsVehicles")+status.Num("estimatedVehicles") != status.Num("scheduledVehicles") {
			t.Fatalf("dir=%v: live + estimated (%v) != scheduled (%v)", dirArg,
				status.Num("liveGpsVehicles")+status.Num("estimatedVehicles"), status.Num("scheduledVehicles"))
		}
		// fleetCoveragePct counts live GPS only: round(1/3 * 100) = 33.
		if gotCov := status.Num("fleetCoveragePct"); math.Abs(gotCov-33) > 0.001 {
			t.Fatalf("dir=%v: fleetCoveragePct = %v, want 33 (live GPS only)", dirArg, gotCov)
		}
	}
}

func TestIsoStringChecked(t *testing.T) {
	cases := []struct {
		name string
		ms   float64
		want string
	}{
		{"finite epoch", 1791282600000, isoString(1791282600000)},
		{"zero epoch", 0, isoString(0)},
		{"NaN returns empty", math.NaN(), ""},
		{"+Inf returns empty", math.Inf(1), ""},
		{"-Inf returns empty", math.Inf(-1), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isoStringChecked(tc.ms); got != tc.want {
				t.Fatalf("isoStringChecked(%v) = %q, want %q", tc.ms, got, tc.want)
			}
		})
	}
}

func TestProcessBusesWithDeadReckoningOffRouteAndStatuses(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	now := float64(baseMs)
	w, routes, _ := newSyntheticLine1World(t, baseMs, []string{"12:10"}, []string{"12:10"}, 40*60, 40*60, 0.01)
	tr := w.tracker
	route0 := routes[0]
	stops0 := objList(route0.Get("stops"))

	// 1. Two-fix off-route detection:
	// Route 0 is at lat 41.5400, route 1 is at lat 41.5500.
	// Place bus at lat 41.5420 (~222 m north of route 0, ~889 m south of route 1 -> > 75 m from all routes).
	offLat, offLon := 41.5420, 2.4650
	fix1 := makeSyntheticVehicle("2690", "1", "0", offLat, offLon, 25, 2, now-20000, now-5000, "bearing", 135.0)
	res1 := tr.processBusesWithDeadReckoning([]any{fix1}, route0, stops0, "0", []any{fix1}, now, routes)
	if len(res1) != 1 {
		t.Fatalf("fix1: got %d buses, want 1", len(res1))
	}
	if truthy(res1[0].Get("offRoute")) {
		t.Fatalf("fix1: expected offRoute=false on first off-route fix, got true")
	}
	if res1[0].Get("offRouteM") != nil {
		t.Fatalf("fix1: expected offRouteM=nil, got %v", res1[0].Get("offRouteM"))
	}
	if math.Abs(res1[0].Num("lat")-41.5400) > 1e-4 {
		t.Fatalf("fix1: expected snapped lat ~41.5400, got %v", res1[0].Num("lat"))
	}

	// Repeated same observedAt does not increment streak (still snapped, offRoute=false).
	res1Dup := tr.processBusesWithDeadReckoning([]any{fix1}, route0, stops0, "0", []any{fix1}, now+2000, routes)
	if truthy(res1Dup[0].Get("offRoute")) {
		t.Fatalf("fix1 duplicate observedAt: expected offRoute=false, got true")
	}

	// Second distinct observedAt fix > 75 m off-route -> offRoute=true, raw coords preserved, offRouteM set.
	fix2 := makeSyntheticVehicle("2690", "1", "0", offLat, offLon, 25, 2, now-5000, now-2000, "bearing", 135.0)
	res2 := tr.processBusesWithDeadReckoning([]any{fix2}, route0, stops0, "0", []any{fix2}, now+5000, routes)
	if len(res2) != 1 {
		t.Fatalf("fix2: got %d buses, want 1", len(res2))
	}
	if !truthy(res2[0].Get("offRoute")) {
		t.Fatalf("fix2: expected offRoute=true on second consecutive off-route fix")
	}
	if math.Abs(res2[0].Num("lat")-offLat) > 1e-6 || math.Abs(res2[0].Num("lon")-offLon) > 1e-6 {
		t.Fatalf("fix2: expected raw coords (%v,%v), got (%v,%v)", offLat, offLon, res2[0].Num("lat"), res2[0].Num("lon"))
	}
	if res2[0].Num("offRouteM") < 200 || res2[0].Num("offRouteM") > 250 {
		t.Fatalf("fix2: expected offRouteM ~222, got %v", res2[0].Get("offRouteM"))
	}
	if res2[0].Num("bearing") != 135.0 {
		t.Fatalf("fix2: expected raw bearing 135, got %v", res2[0].Get("bearing"))
	}

	// 2. Table-driven status / delay / ghost-delay / stale-GPS checks.
	statusCases := []struct {
		name              string
		bus               *Obj
		wantDelay         any
		wantFormatted     string
		wantStatusText    string
		wantBadge         string
		wantIsEst         bool
		wantIsTerminal    bool
		wantFreshPosition bool
	}{
		{
			name:           "isGhostDelay at origin terminal clamps delay to 0",
			bus:            makeSyntheticVehicle("2691", "1", "0", 41.5400, 2.4402, 2, 15, now-5000, now-5000),
			wantDelay:      0.0,
			wantFormatted:  "Regulant a capçalera",
			wantStatusText: "⏱️ Regulant a capçalera",
			wantBadge:      "Regulant a capçalera",
			wantIsEst:      false,
			wantIsTerminal: true,
		},
		{
			name:           "early negative delay mid-route",
			bus:            makeSyntheticVehicle("2692", "1", "0", 41.5400, 2.4650, 22, -3, now-5000, now-5000),
			wantDelay:      -3.0,
			wantFormatted:  "-3 min avançat",
			wantStatusText: "🟢 Senyal GPS Actiu",
			wantBadge:      "-3 min avançat",
			wantIsEst:      false,
			wantIsTerminal: false,
		},
		{
			name:           "positive delay mid-route",
			bus:            makeSyntheticVehicle("2693", "1", "0", 41.5400, 2.4650, 22, 4, now-5000, now-5000),
			wantDelay:      4.0,
			wantFormatted:  "+4 min retard",
			wantStatusText: "🟢 Senyal GPS Actiu",
			wantBadge:      "+4 min retard",
			wantIsEst:      false,
			wantIsTerminal: false,
		},
		{
			name:           "punctual zero delay mid-route",
			bus:            makeSyntheticVehicle("2694", "1", "0", 41.5400, 2.4650, 22, 0, now-5000, now-5000),
			wantDelay:      0.0,
			wantFormatted:  "Puntual",
			wantStatusText: "🟢 Senyal GPS Actiu",
			wantBadge:      "Puntual",
			wantIsEst:      false,
			wantIsTerminal: false,
		},
		{
			name:              "stale GPS fix over 45s becomes estimated with position freshness",
			bus:               makeSyntheticVehicle("2695", "1", "0", 41.5400, 2.4650, 22, 2, now-60000, now-60000),
			wantDelay:         2.0,
			wantFormatted:     "⚡ Estimació en circuit",
			wantStatusText:    "⚡ Estimació (60s sense GPS)",
			wantBadge:         "⚡ En ruta (Estimat)",
			wantIsEst:         true,
			wantIsTerminal:    false,
			wantFreshPosition: true,
		},
		{
			name:              "explicit isEstimated without stale timestamp uses signal loss text",
			bus:               makeSyntheticVehicle("2696", "1", "0", 41.5400, 2.4650, 22, 2, now-5000, now-5000, "isEstimated", true),
			wantDelay:         2.0,
			wantFormatted:     "⚡ Estimació en circuit",
			wantStatusText:    "⚡ Estimació per pèrdua temporal de senyal",
			wantBadge:         "⚡ En ruta (Estimat)",
			wantIsEst:         true,
			wantIsTerminal:    false,
			wantFreshPosition: true,
		},
		{
			name:           "missing delay uses no-data formatted string",
			bus:            makeSyntheticVehicle("2697", "1", "0", 41.5400, 2.4650, 22, 0, now-5000, now-5000, "hasDelay", false),
			wantDelay:      nil,
			wantFormatted:  "Sense dades de retard",
			wantStatusText: "🟢 Senyal GPS Actiu",
			wantBadge:      "Sense dades de retard",
			wantIsEst:      false,
			wantIsTerminal: false,
		},
	}

	for _, tc := range statusCases {
		t.Run(tc.name, func(t *testing.T) {
			tr.vehicleHistory.Clear()
			out := tr.processBusesWithDeadReckoning([]any{tc.bus}, route0, stops0, "0", []any{tc.bus}, now, routes)
			if len(out) != 1 {
				t.Fatalf("got %d buses, want 1", len(out))
			}
			got := out[0]
			if tc.wantDelay == nil {
				if got.Get("delayMins") != nil {
					t.Fatalf("delayMins = %v, want nil", got.Get("delayMins"))
				}
			} else if got.Num("delayMins") != tc.wantDelay.(float64) {
				t.Fatalf("delayMins = %v, want %v", got.Get("delayMins"), tc.wantDelay)
			}
			if got.Str("delayFormatted") != tc.wantFormatted {
				t.Fatalf("delayFormatted = %q, want %q", got.Str("delayFormatted"), tc.wantFormatted)
			}
			if got.Str("statusText") != tc.wantStatusText {
				t.Fatalf("statusText = %q, want %q", got.Str("statusText"), tc.wantStatusText)
			}
			if got.Str("delayBadgeText") != tc.wantBadge {
				t.Fatalf("delayBadgeText = %q, want %q", got.Str("delayBadgeText"), tc.wantBadge)
			}
			if truthy(got.Get("isEstimated")) != tc.wantIsEst {
				t.Fatalf("isEstimated = %v, want %v", got.Get("isEstimated"), tc.wantIsEst)
			}
			if truthy(got.Get("isTerminalLayover")) != tc.wantIsTerminal {
				t.Fatalf("isTerminalLayover = %v, want %v", got.Get("isTerminalLayover"), tc.wantIsTerminal)
			}
			if tc.wantFreshPosition {
				fr := got.ObjAt("freshness")
				if fr == nil || fr.Str("source") != "position" || fr.Num("fetchedAt") != now {
					t.Fatalf("freshness = %s, want position source at fetchedAt=%v", toJSON(fr), now)
				}
			}
		})
	}
}

func TestProcessBusesWithDeadReckoningExtrapolationAndEviction(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	now := float64(baseMs)
	w, routes, _ := newSyntheticLine1World(t, baseMs, []string{"12:10"}, []string{"12:10"}, 40*60, 40*60, 0.01)
	tr := w.tracker
	route0 := routes[0]
	stops0 := objList(route0.Get("stops"))

	// Seed synthetic/ghost/expired/active history entries to verify eviction and extrapolation.
	tr.vehicleHistory.Set("EST_1_0_1210", O("vehicleId", "EST_1_0_1210", "lineId", "1", "direction", "0", "lastSeen", now-10000, "speedKmh", 20.0))
	tr.vehicleHistory.Set("GHOST_1", O("vehicleId", "GHOST_1", "lineId", "1", "direction", "0", "isGhostVehicle", true, "lastSeen", now-10000, "speedKmh", 20.0))
	tr.vehicleHistory.Set("THEO_1", O("vehicleId", "THEO_1", "lineId", "1", "direction", "0", "isTheoretical", true, "lastSeen", now-10000, "speedKmh", 20.0))
	tr.vehicleHistory.Set("2600_EXPIRED", O(
		"vehicleId", "2600_EXPIRED", "lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.4500, "bearing", 90.0, "speedKmh", 25.0,
		"lastSeen", now-95000, // > 90s -> evicted
	))
	// Lost bus 30s ago with positive delay and tripStartTime -> extrapolated in seconds format.
	tr.vehicleHistory.Set("2601_30S", O(
		"vehicleId", "2601_30S", "lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.4500, "bearing", 90.0, "speedKmh", 30.0,
		"delayMins", 3.0, "lastSeen", now-30000, "observedAt", now-30000,
		"origin", "Origin 0", "destination", "Terminal 0",
		"tripStartTime", "12:10", "tripStartStop", "Origin 0",
	))
	// Lost bus 75s ago with punctual delay -> extrapolated in minutes format ("1 min sense GPS").
	tr.vehicleHistory.Set("2602_75S", O(
		"vehicleId", "2602_75S", "lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.4600, "bearing", 90.0, "speedKmh", 20.0,
		"delayMins", 0.0, "lastSeen", now-75000, "observedAt", now-75000,
	))
	// Lost bus 20s ago that will be bunched within 600 m of a live bus on dir 0 at lon 2.4820.
	tr.vehicleHistory.Set("2603_BUNCHED", O(
		"vehicleId", "2603_BUNCHED", "lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.4800, "bearing", 90.0, "speedKmh", 20.0,
		"lastSeen", now-20000,
	))

	// allLineLive contains:
	// - an opposite-direction bus near 2601_30S (must NOT cause bunching on dir 0)
	// - a live bus with invalid coords (must be skipped safely in bunching check)
	// - a same-direction live bus at lon 2.4820 (suppresses 2603_BUNCHED within 600 m)
	allLineLive := []any{
		makeSyntheticVehicle("2650", "1", "1", 41.5400, 2.4520, 22, 0, now-2000, now-2000),
		O("vehicleId", "2651", "lineId", "1", "direction", "0", "lat", math.NaN(), "lon", math.NaN()),
		makeSyntheticVehicle("2652", "1", "0", 41.5400, 2.4820, 22, 0, now-2000, now-2000),
	}

	out := tr.processBusesWithDeadReckoning([]any{}, route0, stops0, "0", allLineLive, now, routes)

	// Verify synthetic, ghost, theoretical, and >90s expired history entries were evicted.
	for _, evictedID := range []string{"EST_1_0_1210", "GHOST_1", "THEO_1", "2600_EXPIRED"} {
		if tr.vehicleHistory.Has(evictedID) {
			t.Fatalf("expected %q to be evicted from vehicleHistory", evictedID)
		}
	}

	byID := map[string]*Obj{}
	for _, b := range out {
		byID[b.Str("vehicleId")] = b
	}
	if _, suppressed := byID["2603_BUNCHED"]; suppressed {
		t.Fatalf("expected 2603_BUNCHED to be suppressed by live bus within 600 m")
	}
	if len(byID) != 2 {
		t.Fatalf("expected 2 extrapolated buses (2601_30S, 2602_75S), got %d: %v", len(byID), byID)
	}

	b30 := byID["2601_30S"]
	if b30 == nil {
		t.Fatalf("missing extrapolated bus 2601_30S")
	}
	if b30.Num("lon") <= 2.4500 {
		t.Fatalf("2601_30S expected eastward extrapolation past lon 2.4500, got %v", b30.Num("lon"))
	}
	if !truthy(b30.Get("isEstimated")) || truthy(b30.Get("isRealTime")) {
		t.Fatalf("2601_30S expected isEstimated=true isRealTime=false")
	}
	if b30.Str("statusText") != "⚡ Estimació de posició (30s sense GPS)" {
		t.Fatalf("2601_30S statusText = %q", b30.Str("statusText"))
	}
	if b30.Str("delayFormatted") != "+3 min retard" {
		t.Fatalf("2601_30S delayFormatted = %q", b30.Str("delayFormatted"))
	}
	if b30.Str("tripStartSource") != "timetable" {
		t.Fatalf("2601_30S tripStartSource = %q, want timetable", b30.Str("tripStartSource"))
	}
	if !strings.HasSuffix(b30.Str("coordinatesFormatted"), "(Est.)") {
		t.Fatalf("2601_30S coordinatesFormatted = %q, want (Est.) suffix", b30.Str("coordinatesFormatted"))
	}
	if b30.Str("recordedAt") != isoString(int64(now-30000)) {
		t.Fatalf("2601_30S recordedAt = %q, want %q", b30.Str("recordedAt"), isoString(int64(now-30000)))
	}

	b75 := byID["2602_75S"]
	if b75 == nil {
		t.Fatalf("missing extrapolated bus 2602_75S")
	}
	if b75.Str("statusText") != "⚡ Estimació de posició (1 min sense GPS)" {
		t.Fatalf("2602_75S statusText = %q", b75.Str("statusText"))
	}
	if b75.Str("delayFormatted") != "Puntual" {
		t.Fatalf("2602_75S delayFormatted = %q, want Puntual", b75.Str("delayFormatted"))
	}
}

func TestSynthesizeMissingScheduledBusesHistoryAndClashes(t *testing.T) {
	dateMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	nowF := float64(dateMs)

	// 1. Recent history seeding (within 90s) + ignoring EST_/ghost history entries.
	t.Run("recent history seeding covers active trip", func(t *testing.T) {
		w, routes, allDirs := newSyntheticLine1World(t, dateMs, []string{"12:10"}, []string{}, 40*60, 40*60, 0.01)
		tr := w.tracker
		// Dir 0 12:10 at 12:30 -> progress 0.50 -> lon 2.4650.
		tr.vehicleHistory.Set("2661", O(
			"vehicleId", "2661", "lineId", "1", "direction", "0",
			"lat", 41.5400, "lon", 2.4650, "lastSeen", nowF-30000,
		))
		tr.vehicleHistory.Set("EST_1_0_1210", O(
			"vehicleId", "EST_1_0_1210", "lineId", "1", "direction", "0",
			"lat", 41.5400, "lon", 2.4500, "lastSeen", nowF-10000,
		))
		tr.vehicleHistory.Set("GHOST_H", O(
			"vehicleId", "GHOST_H", "lineId", "1", "direction", "0",
			"isGhostVehicle", true, "lat", 41.5400, "lon", 2.4500, "lastSeen", nowF-10000,
		))

		synth, status := tr.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, nil, dateMs, nil)
		if len(synth) != 0 {
			t.Fatalf("expected 0 ghosts when recent history vehicle covers 12:10 trip, got %d (%s)", len(synth), toJSON(status))
		}
		if status.Num("deadReckonedVehicles") != 1 {
			t.Fatalf("deadReckonedVehicles = %v, want 1", status.Get("deadReckonedVehicles"))
		}
	})

	// 2. Missing direction on existing vehicle is resolved via matchVehicleToRouteIndex.
	t.Run("missing direction resolved by route matching", func(t *testing.T) {
		w, routes, allDirs := newSyntheticLine1World(t, dateMs, []string{}, []string{"12:10"}, 40*60, 40*60, 0.01)
		tr := w.tracker
		// Route 1 is at lat 41.5500; pass empty direction so synthesizeMissingScheduledBuses assigns "1".
		noDirBus := O(
			"vehicleId", "2662", "lineId", "1", "direction", "",
			"lat", 41.5500, "lon", 2.4650, "bearing", 90.0,
			"isRealTime", true, "isEstimated", false,
		)
		synth, _ := tr.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, []*Obj{noDirBus}, dateMs, nil)
		if noDirBus.Str("direction") != "1" {
			t.Fatalf("expected missing direction to resolve to \"1\", got %q", noDirBus.Str("direction"))
		}
		if len(synth) != 0 {
			t.Fatalf("expected 0 ghosts after matched bus covers dir 1 trip, got %d", len(synth))
		}
	})

	// 3. Origin layover pairing within 350 m.
	t.Run("origin layover paired within 350m", func(t *testing.T) {
		// 12:35 departure at 12:30 is within the 600s layover window.
		w, routes, allDirs := newSyntheticLine1World(t, dateMs, []string{"12:35"}, []string{}, 40*60, 40*60, 0.01)
		tr := w.tracker
		// Place physical bus ~100 m east of dir 0 origin (41.5400, 2.4400).
		busAtOrigin := O(
			"vehicleId", "2663", "lineId", "1", "direction", "0",
			"lat", 41.5400, "lon", 2.4412,
			"isRealTime", true, "isEstimated", false,
		)
		synth, _ := tr.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, []*Obj{busAtOrigin}, dateMs, nil)
		if len(synth) != 0 {
			t.Fatalf("expected layover trip paired by bus within 350m of origin, got %d ghosts", len(synth))
		}
	})

	// 4. Terminal clash suppression within 150 m: physical bus (terminalBus) and ghost (terminalGhost).
	t.Run("terminal clash with physical bus within 150m", func(t *testing.T) {
		// Dir 0 has layover at 12:35 (origin 41.5400, 2.4400).
		// Dir 1 has active trip at 12:10 (so fleet max is 2), with a physical bus on dir 1
		// sitting at (41.5405, 2.4400) (~55 m from dir 0 origin) with totalProgress=50 (<85,
		// so it is not claimed as an incoming terminal bus, triggering the 150 m terminal clash).
		w, routes, allDirs := newSyntheticLine1World(t, dateMs, []string{"12:35"}, []string{"12:10"}, 40*60, 40*60, 0.0005)
		tr := w.tracker
		busNearOrigin := O(
			"vehicleId", "2664", "lineId", "1", "direction", "1",
			"lat", 41.5405, "lon", 2.4400, "totalProgress", 50.0,
			"isRealTime", true, "isEstimated", false,
		)
		synth, status := tr.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, []*Obj{busNearOrigin}, dateMs, nil)
		if len(synth) != 0 {
			t.Fatalf("expected layover ghost suppressed by physical bus within 150m, got %d ghosts", len(synth))
		}
		if status.ObjAt("notDrawn").Num("terminal_bus") != 1 {
			t.Fatalf("expected notDrawn.terminal_bus=1, got %s", toJSON(status.ObjAt("notDrawn")))
		}
	})

	t.Run("terminal clash with existing ghost within 150m", func(t *testing.T) {
		// Dir 0 has an active trip that just departed (12:29:30 -> 12:30, progress 0.01 -> ~42 m from origin)
		// plus a layover trip at 12:35 at origin (0 m). In-transit candidate is drawn first, then layover
		// candidate clashes within 150 m with that drawn ghost -> notDrawn.terminal_ghost=1.
		w, routes, allDirs := newSyntheticLine1World(t, dateMs, []string{"12:30", "12:35"}, []string{}, 40*60, 40*60, 0.01)
		tr := w.tracker
		synth, status := tr.synthesizeMissingScheduledBuses("1", "both", routes, allDirs, nil, dateMs, nil)
		if len(synth) != 1 || synth[0].Str("departureTime") != "12:30" {
			t.Fatalf("expected only 12:30 in-transit ghost drawn, got %d (%s)", len(synth), toJSON(status))
		}
		if status.ObjAt("notDrawn").Num("terminal_ghost") != 1 {
			t.Fatalf("expected notDrawn.terminal_ghost=1, got %s", toJSON(status.ObjAt("notDrawn")))
		}
	})
}

func TestProcessBusesWithDeadReckoningObservationTimeStaleness(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	now := float64(baseMs)
	w, routes, _ := newSyntheticLine1World(t, baseMs, []string{"12:10"}, []string{"12:10"}, 40*60, 40*60, 0.01)
	tr := w.tracker
	route0 := routes[0]
	stops0 := objList(route0.Get("stops"))

	t.Run("60s old freshness.observedAt with fresh fetch timestamp is stale and clones freshness", func(t *testing.T) {
		tr.vehicleHistory.Clear()
		origFresh := O("source", "live", "fetchedAt", now, "observedAt", now-60000)
		siriBus := O(
			"vehicleId", "2681",
			"lineId", "1",
			"direction", "0",
			"lat", 41.5400,
			"lon", 2.4650,
			"bearing", 90.0,
			"speedKmh", 22.0,
			"hasSpeed", true,
			"delayMins", 2.0,
			"hasDelay", true,
			"isEstimated", false,
			"freshness", origFresh,
			"timestamp", now,
		)

		out := tr.processBusesWithDeadReckoning([]any{siriBus}, route0, stops0, "0", []any{siriBus}, now, routes)
		if len(out) != 1 {
			t.Fatalf("got %d buses, want 1", len(out))
		}
		got := out[0]
		if !truthy(got.Get("isEstimated")) {
			t.Fatalf("isEstimated = %v, want true", got.Get("isEstimated"))
		}
		if truthy(got.Get("isRealTime")) {
			t.Fatalf("isRealTime = %v, want false", got.Get("isRealTime"))
		}
		if got.Str("statusText") != "⚡ Estimació (60s sense GPS)" {
			t.Fatalf("statusText = %q, want %q", got.Str("statusText"), "⚡ Estimació (60s sense GPS)")
		}
		gotFresh := got.ObjAt("freshness")
		if gotFresh == nil {
			t.Fatalf("expected non-nil freshness")
		}
		if gotFresh.Str("source") != "position" {
			t.Fatalf("freshness.source = %q, want \"position\"", gotFresh.Str("source"))
		}
		if gotFresh.Num("observedAt") != now-60000 {
			t.Fatalf("freshness.observedAt = %v, want %v", gotFresh.Get("observedAt"), now-60000)
		}
		if gotFresh == origFresh || origFresh.Str("source") != "live" {
			t.Fatalf("cached SIRI freshness object was mutated: samePtr=%v origSource=%q", gotFresh == origFresh, origFresh.Str("source"))
		}
	})

	t.Run("missing observedAt falls back to fetch timestamp", func(t *testing.T) {
		tr.vehicleHistory.Clear()
		freshNoObs := O(
			"vehicleId", "2682",
			"lineId", "1",
			"direction", "0",
			"lat", 41.5400,
			"lon", 2.4650,
			"bearing", 90.0,
			"speedKmh", 22.0,
			"hasSpeed", true,
			"delayMins", 0.0,
			"hasDelay", true,
			"isEstimated", false,
			"freshness", O("source", "live", "fetchedAt", now, "observedAt", nil),
			"timestamp", now-5000,
		)
		outFresh := tr.processBusesWithDeadReckoning([]any{freshNoObs}, route0, stops0, "0", []any{freshNoObs}, now, routes)
		if len(outFresh) != 1 {
			t.Fatalf("got %d buses, want 1", len(outFresh))
		}
		if truthy(outFresh[0].Get("isEstimated")) || !truthy(outFresh[0].Get("isRealTime")) {
			t.Fatalf("fresh fallback expected isEstimated=false isRealTime=true, got est=%v rt=%v", outFresh[0].Get("isEstimated"), outFresh[0].Get("isRealTime"))
		}
		if outFresh[0].Str("statusText") != "🟢 Senyal GPS Actiu" {
			t.Fatalf("statusText = %q, want %q", outFresh[0].Str("statusText"), "🟢 Senyal GPS Actiu")
		}

		tr.vehicleHistory.Clear()
		origStaleFresh := O("source", "live", "fetchedAt", now-60000, "observedAt", nil)
		staleNoObs := O(
			"vehicleId", "2683",
			"lineId", "1",
			"direction", "0",
			"lat", 41.5400,
			"lon", 2.4650,
			"bearing", 90.0,
			"speedKmh", 22.0,
			"hasSpeed", true,
			"delayMins", 0.0,
			"hasDelay", true,
			"isEstimated", false,
			"freshness", origStaleFresh,
			"timestamp", now-60000,
		)
		outStale := tr.processBusesWithDeadReckoning([]any{staleNoObs}, route0, stops0, "0", []any{staleNoObs}, now, routes)
		if len(outStale) != 1 {
			t.Fatalf("got %d buses, want 1", len(outStale))
		}
		if !truthy(outStale[0].Get("isEstimated")) || truthy(outStale[0].Get("isRealTime")) {
			t.Fatalf("stale fallback expected isEstimated=true isRealTime=false, got est=%v rt=%v", outStale[0].Get("isEstimated"), outStale[0].Get("isRealTime"))
		}
		if outStale[0].Str("statusText") != "⚡ Estimació (60s sense GPS)" {
			t.Fatalf("statusText = %q, want %q", outStale[0].Str("statusText"), "⚡ Estimació (60s sense GPS)")
		}
		if outStale[0].ObjAt("freshness").Str("source") != "position" || origStaleFresh.Str("source") != "live" {
			t.Fatalf("expected cloned position freshness without mutating cached object")
		}
	})
}

// A FLEET_UPDATE between two off-route fixes used to erase the streak, so the
// server kept drawing a detouring bus on its line while the stream did not.
func TestOffRouteStreakSurvivesFleetUpdate(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	now := float64(baseMs)
	setup := func() (*MataroTracker, func(fix *Obj, at float64) *Obj) {
		w, routes, _ := newSyntheticLine1World(t, baseMs, []string{"12:10"}, []string{"12:10"}, 40*60, 40*60, 0.01)
		stops := objList(routes[0].Get("stops"))
		return w.tracker, func(fix *Obj, at float64) *Obj {
			return w.tracker.processBusesWithDeadReckoning([]any{fix}, routes[0], stops, "0", []any{fix}, at, routes)[0]
		}
	}
	fix := func(observedAt float64) *Obj {
		return makeSyntheticVehicle("2690", "1", "0", 41.5420, 2.4650, 25, 2, observedAt, observedAt, "bearing", 135.0)
	}
	update := func(extra ...any) []any {
		v := fix(now - 20000)
		v.Set("agency", "Mataró Bus (Avanza)")
		for i := 0; i+1 < len(extra); i += 2 {
			v.Set(extra[i].(string), extra[i+1])
		}
		return []any{v}
	}

	tr, process := setup()
	if truthy(process(fix(now-20000), now).Get("offRoute")) {
		t.Fatal("one far fix must not be enough")
	}
	tr.syncFleetVehicles(update())
	if !truthy(process(fix(now-2000), now+5000).Get("offRoute")) {
		t.Fatal("the second far fix must count after a fleet update")
	}

	tr, process = setup()
	tr.syncFleetVehicles(update("offRoute", true))
	if !truthy(process(fix(now-20000), now).Get("offRoute")) {
		t.Fatal("the worker's off-route verdict must be kept")
	}
	back := makeSyntheticVehicle("2690", "1", "0", 41.5400, 2.4650, 25, 2, now, now, "bearing", 90.0)
	if truthy(process(back, now+5000).Get("offRoute")) {
		t.Fatal("a fix back on the line must clear it")
	}
}
