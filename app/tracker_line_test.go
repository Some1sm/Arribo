package main

import (
	"fmt"
	"math"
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
