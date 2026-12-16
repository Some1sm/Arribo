package main

import (
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"testing"
	"time"
)

func ensureTestSchedules(tb testing.TB) {
	tb.Helper()
	data := filepath.Join("..", "src", "data")
	if err := loadSchedules(filepath.Join(data, "mataro_schedules.seasons.json"), filepath.Join(data, "mataro_schedules.json")); err != nil {
		tb.Fatalf("loadSchedules: %v", err)
	}
}

func newTestNearbyWorld(numStops int) (*World, []string) {
	w := &World{name: "test-nearby"}
	w.siri = newSiriClient(w)
	w.fr = newFlightRecorder(w)
	t := &MataroTracker{
		w:                         w,
		agencyTimezone:            "Europe/Madrid",
		routesData:                O(),
		routesByID:                map[string][]*Obj{},
		coordsCache:               map[*Obj][]LatLon{},
		allStopsMap:               newJSMap(),
		staticLineCache:           newJSMap(),
		vehicleHistory:            newJSMap(),
		ghostHysteresisMemory:     newJSMap(),
		stopDeparturesMemoryCache: newJSMap(),
		stopCacheTtlMs:            35000,
		hasAvisos:                 true,
		avisosCacheTime:           float64(nowMs()),
		avisosCacheTtlMs:          5 * 60 * 1000,
		lineDetailsCache:          newJSMap(),
		lineDetailsInflight:       map[string]*inflight{},
	}
	w.tracker = t

	baseLat, baseLon := 41.5400, 2.4400
	expectedOrder := make([]string, 0, numStops)
	for i := 0; i < numStops; i++ {
		id := fmt.Sprintf("S%02d", i+1)
		// Space stops monotonically away from (baseLat, baseLon) so distance order is deterministic.
		lat := baseLat + float64(i+1)*0.0002
		lon := baseLon
		t.allStopsMap.Set(id, O(
			"id", id,
			"name", "Parada "+id,
			"lat", lat,
			"lon", lon,
			"lineas", []any{},
		))
		expectedOrder = append(expectedOrder, id)
	}
	return w, expectedOrder
}

var reTestMonitoringRef = regexp.MustCompile(`<MonitoringRef[^>]*>([^<]+)</MonitoringRef>`)

func TestGetNearbyStopsWithDeparturesConcurrencyAndOrder(t *testing.T) {
	const numStops = 18
	const baseDelay = 25 * time.Millisecond

	w, expectedOrder := newTestNearbyWorld(numStops)

	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var totalCalls atomic.Int32

	expectedArrival := isoString(nowMs() + 5*60*1000)

	w.siri.soap = func(action, body string) (int, string, error) {
		if action != "GetStopMonitoring" {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)
		totalCalls.Add(1)

		stopID := "unknown"
		if m := reTestMonitoringRef.FindStringSubmatch(body); len(m) == 2 {
			stopID = m[1]
		}
		// Make earlier stops slower than later stops so completions arrive out of order.
		var extra time.Duration
		if len(stopID) == 3 && stopID[0] == 'S' {
			var idx int
			fmt.Sscanf(stopID[1:], "%d", &idx)
			extra = time.Duration(numStops-idx) * 2 * time.Millisecond
		}
		time.Sleep(baseDelay + extra)

		resp := fmt.Sprintf(`<StopMonitoringDelivery><Status>true</Status>
			<MonitoredStopVisit>
				<LineRef>1</LineRef>
				<PublishedLineName>L1</PublishedLineName>
				<DirectionName>Anada</DirectionName>
				<DestinationName>Dest-%s</DestinationName>
				<VehicleRef>V-%s</VehicleRef>
				<ExpectedArrivalTime>%s</ExpectedArrivalTime>
				<AimedArrivalTime>%s</AimedArrivalTime>
			</MonitoredStopVisit>
		</StopMonitoringDelivery>`, stopID, stopID, expectedArrival, expectedArrival)
		return 200, resp, nil
	}

	w.mu.Lock()
	start := time.Now()
	got := w.tracker.getNearbyStopsWithDepartures(41.5400, 2.4400, 2000.0, float64(numStops))
	elapsed := time.Since(start)
	w.mu.Unlock()

	if len(got) != numStops {
		t.Fatalf("got %d stops, want %d", len(got), numStops)
	}
	if totalCalls.Load() != numStops {
		t.Fatalf("total SIRI calls = %d, want %d", totalCalls.Load(), numStops)
	}
	peak := maxInFlight.Load()
	if peak < 2 || peak > 6 {
		t.Fatalf("peak concurrent SIRI calls = %d, want between 2 and 6", peak)
	}

	// Sequential execution would take at least numStops * baseDelay (450ms) + sum(extra) (~306ms) > 750ms.
	// With concurrency 6, 3 waves should complete well under 450ms.
	seqFloor := time.Duration(numStops) * baseDelay
	if elapsed >= seqFloor {
		t.Fatalf("parallel cold-cache elapsed %v >= sequential lower bound %v (peak concurrency %d)", elapsed, seqFloor, peak)
	}

	// Verify exact stop order and per-stop departure attribution.
	for i, raw := range got {
		stop := raw.(*Obj)
		if id := stop.Str("id"); id != expectedOrder[i] {
			t.Fatalf("stop[%d] id = %q, want %q", i, id, expectedOrder[i])
		}
		deps, _ := stop.Get("departures").([]any)
		if len(deps) != 1 {
			t.Fatalf("stop[%d] (%s) departures len = %d, want 1", i, expectedOrder[i], len(deps))
		}
		wantDest := "Dest-" + expectedOrder[i]
		if dest := deps[0].(*Obj).Str("destination"); dest != wantDest {
			t.Fatalf("stop[%d] (%s) destination = %q, want %q", i, expectedOrder[i], dest, wantDest)
		}
	}
}

func TestGetNearbyStopsWithDeparturesEdgeCases(t *testing.T) {
	// 1. Empty stops slice returns empty slice without deadlocking or panicking.
	w, _ := newTestNearbyWorld(0)
	w.mu.Lock()
	empty := w.tracker.getNearbyStopsWithDepartures(41.5400, 2.4400, 800.0, 10.0)
	w.mu.Unlock()
	if len(empty) != 0 {
		t.Fatalf("expected 0 stops for empty tracker, got %d", len(empty))
	}

	// 2. Worker panic is captured and re-panicked after wg.Wait so tryJS recovers it cleanly.
	wPanic, _ := newTestNearbyWorld(8)
	wPanic.siri.soap = func(action, body string) (int, string, error) {
		panic("boom-in-siri")
	}
	wPanic.mu.Lock()
	err := tryJS(func() {
		wPanic.tracker.getNearbyStopsWithDepartures(41.5400, 2.4400, 2000.0, 8.0)
	})
	wPanic.mu.Unlock()
	if err == nil {
		t.Fatal("expected tryJS to capture re-panicked worker panic, got nil")
	}
}

func TestMatchVehicleToRouteIndexUsesCachedRouteCoords(t *testing.T) {
	w, _ := newTestNearbyWorld(0)
	tr := w.tracker

	// Route 0 uses lat/lon fallback keys and includes a (0,0) and NaN entry that must be filtered.
	r0 := O(
		"id", "0",
		"name", "Anada",
		"coords", []any{
			O("lat", 0.0, "lon", 0.0),
			O("lat", "bad", "lon", "bad"),
			O("lat", 41.5400, "lon", 2.4400),
			O("lat", 41.5400, "lon", 2.4500),
		},
	)
	// Route 1 uses Latitude/Longitude keys further north.
	r1 := O(
		"id", "1",
		"name", "Tornada",
		"coords", []any{
			O("Latitude", 41.5500, "Longitude", 2.4400),
			O("Latitude", 41.5500, "Longitude", 2.4500),
		},
	)
	routes := []*Obj{r0, r1}

	vehNearR0 := O("lat", 41.5401, "lon", 2.4450)
	vehNearR1 := O("lat", 41.5499, "lon", 2.4450)

	if idx := tr.matchVehicleToRouteIndex(vehNearR0, routes); idx != 0 {
		t.Fatalf("vehNearR0 matched route %d, want 0", idx)
	}
	if idx := tr.matchVehicleToRouteIndex(vehNearR1, routes); idx != 1 {
		t.Fatalf("vehNearR1 matched route %d, want 1", idx)
	}

	c0, ok := tr.coordsCache[r0]
	if !ok || len(c0) != 2 {
		t.Fatalf("expected cached r0 coords of len 2 after filtering, got ok=%v len=%d", ok, len(c0))
	}
	c1, ok := tr.coordsCache[r1]
	if !ok || len(c1) != 2 {
		t.Fatalf("expected cached r1 coords of len 2, got ok=%v len=%d", ok, len(c1))
	}
}

func TestPolylineDistanceBetweenSnapsAndExtrapIndex(t *testing.T) {
	coords := []LatLon{
		{Lat: 41.5400, Lon: 2.4400},
		{Lat: 41.5400, Lon: 2.4450},
		{Lat: 41.5400, Lon: 2.4500},
		{Lat: 41.5400, Lon: 2.4550},
	}

	// Verify calculatePolylineDistanceBetweenSnaps matches calculatePolylineDistanceBetween.
	startSnap := SnapResult{Lat: round6(coords[0].Lat), Lon: round6(coords[0].Lon), Index: 0}
	for _, pt := range []LatLon{
		{Lat: 41.5400, Lon: 2.4420},
		{Lat: 41.5400, Lon: 2.4480},
		{Lat: 41.5400, Lon: 2.4540},
		{Lat: 41.5400, Lon: 2.4550},
	} {
		snap := snapPointToPolyline(pt, coords)
		want := calculatePolylineDistanceBetween(coords, coords[0].Lat, coords[0].Lon, snap.Lat, snap.Lon)
		got := calculatePolylineDistanceBetweenSnaps(coords, startSnap, snap)
		if math.Abs(got-want) > 0.001 {
			t.Fatalf("pt %+v: calculatePolylineDistanceBetweenSnaps = %v, want %v", pt, got, want)
		}
	}

	// Same-segment extrapolation returns Index 0.
	est0, ok := extrapolatePolylinePosition(LatLon{Lat: 41.5400, Lon: 2.4410}, 90.0, 10, 36, coords)
	if !ok || est0.Index != 0 {
		t.Fatalf("same-segment extrap: ok=%v index=%d, want true, 0", ok, est0.Index)
	}

	// Multi-segment extrapolation returns segment 1 or 2.
	estMid, ok := extrapolatePolylinePosition(LatLon{Lat: 41.5400, Lon: 2.4410}, 90.0, 60, 36, coords)
	if !ok || estMid.Index < 1 || estMid.Index > len(coords)-2 {
		t.Fatalf("mid-route extrap: ok=%v index=%d, want valid mid index", ok, estMid.Index)
	}
	wantMid := calculatePolylineDistanceBetween(coords, coords[0].Lat, coords[0].Lon, estMid.Lat, estMid.Lon)
	gotMid := calculatePolylineDistanceBetweenSnaps(coords, startSnap, SnapResult{Lat: estMid.Lat, Lon: estMid.Lon, Index: estMid.Index})
	if math.Abs(gotMid-wantMid) > 1.0 {
		t.Fatalf("extrap mid distance mismatch: got=%v want=%v", gotMid, wantMid)
	}

	// Tail extrapolation clamps Index to len(coords)-2 and matches total polyline length.
	estTail, ok := extrapolatePolylinePosition(LatLon{Lat: 41.5400, Lon: 2.4410}, 90.0, 600, 72, coords)
	if !ok || estTail.Index != len(coords)-2 {
		t.Fatalf("tail extrap: ok=%v index=%d, want true, %d", ok, estTail.Index, len(coords)-2)
	}
	wantTail := calculateRouteTotalDistance(coords)
	gotTail := calculatePolylineDistanceBetweenSnaps(coords, startSnap, SnapResult{Lat: estTail.Lat, Lon: estTail.Lon, Index: estTail.Index})
	if math.Abs(gotTail-wantTail) > 1.0 {
		t.Fatalf("tail distance mismatch: got=%v want=%v", gotTail, wantTail)
	}
}

func TestEstimateArrivalsForStopReuseSnaps(t *testing.T) {
	// Freeze clock to midday Europe/Madrid so L1 is always within operating hours.
	freezeTestClock(t, 1780480800000) // 2026-06-03 12:00:00 Europe/Madrid
	ensureTestSchedules(t)
	w, _ := newTestNearbyWorld(0)
	tr := w.tracker

	now := float64(nowMs())

	routeCoords := []any{
		O("Latitude", 41.5400, "Longitude", 2.4400),
		O("Latitude", 41.5400, "Longitude", 2.4470),
		O("Latitude", 41.5400, "Longitude", 2.4540),
		O("Latitude", 41.5400, "Longitude", 2.4600),
	}
	routeStops := []any{
		O("id", "10", "name", "Origin", "latitude", 41.5400, "longitude", 2.4400),
		O("id", "11", "name", "Mid", "latitude", 41.5400, "longitude", 2.4500),
		O("id", "12", "name", "Target", "latitude", 41.5400, "longitude", 2.4600),
	}
	route := O("id", "0", "name", "Anada", "coords", routeCoords, "stops", routeStops)
	tr.routesByID["1"] = []*Obj{route}
	tr.linesData = []*Obj{O("id", "1", "name", "L1")}
	tr.allStopsMap.Set("12", O("id", "12", "name", "Target", "lat", 41.5400, "lon", 2.4600, "lineas", []any{O("id", "1", "name", "L1")}))

	// One fresh vehicle (no extrapolation) and one 30s-old vehicle (extrapolated).
	v1 := O(
		"id", "V1",
		"vehicleId", "V1",
		"lineId", "1",
		"direction", "0",
		"lat", 41.5400,
		"lon", 2.4510,
		"bearing", 90.0,
		"speedKmh", 25.0,
		"timestamp", now-5000,
	)
	v2 := O(
		"id", "V2",
		"vehicleId", "V2",
		"lineId", "1",
		"direction", "0",
		"lat", 41.5400,
		"lon", 2.4410,
		"bearing", 90.0,
		"speedKmh", 25.0,
		"timestamp", now-30000,
	)
	vehSlice := []any{v1, v2}
	siriEntry := &siriCacheEntry{ts: now, data: &vehSlice}
	tr.w.siri.setCache("veh_1", siriEntry)
	tr.lineDetailsCache.Set("1_both", &lineDetailsEntry{
		result:     O("activeBuses", vehSlice),
		source:     siriEntry,
		bucket:     int64(math.Floor(now / 1000)),
		generation: tr.lineCacheGen,
	})

	w.mu.Lock()
	est, ok := tr.estimateArrivalsForStop("12", "1", nil, O())
	w.mu.Unlock()
	if !ok {
		t.Fatal("estimateArrivalsForStop returned ok=false")
	}
	if len(est) != 2 {
		t.Fatalf("expected 2 estimated arrivals, got %d: %s", len(est), toJSON(est))
	}
	seen := map[string]bool{}
	for _, x := range est {
		o := x.(*Obj)
		seen[o.Str("vehicleId")] = true
		if ma := o.Num("minutesAway"); ma < 0 || ma > 15 {
			t.Fatalf("unexpected minutesAway=%v for vehicle %s", ma, o.Str("vehicleId"))
		}
	}
	if !seen["V1"] || !seen["V2"] {
		t.Fatalf("expected V1 and V2 in estimates, got %v", seen)
	}
}

func TestEstimateArrivalsForStopFiltersAnonymousSIRIVehicles(t *testing.T) {
	ensureTestSchedules(t)
	setup := func() (*World, *MataroTracker, float64) {
		w, _ := newTestNearbyWorld(0)
		tr := w.tracker
		now := float64(nowMs())
		routeCoords := []any{
			O("Latitude", 41.5400, "Longitude", 2.4400),
			O("Latitude", 41.5400, "Longitude", 2.4500),
			O("Latitude", 41.5400, "Longitude", 2.4600),
		}
		routeStops := []any{
			O("id", "10", "name", "Origin", "latitude", 41.5400, "longitude", 2.4400),
			O("id", "11", "name", "Mid", "latitude", 41.5400, "longitude", 2.4500),
			O("id", "12", "name", "Target", "latitude", 41.5400, "longitude", 2.4600),
		}
		route := O("id", "0", "name", "Anada", "coords", routeCoords, "stops", routeStops)
		// Use synthetic line ID "99" (no schedule entry) so the test is independent of service hours.
		tr.routesByID["99"] = []*Obj{route}
		tr.linesData = []*Obj{O("id", "99", "name", "L99")}
		tr.allStopsMap.Set("12", O("id", "12", "name", "Target", "lat", 41.5400, "lon", 2.4600, "lineas", []any{O("id", "99", "name", "L99")}))
		return w, tr, now
	}

	t.Run("drops unstitched anonymous fixes and keeps stitched vehicle", func(t *testing.T) {
		w, tr, now := setup()
		tr.vehicleHistory.Set("2675", O(
			"vehicleId", "2675",
			"lineId", "99",
			"direction", "0",
			"lat", 41.5400,
			"lon", 2.4505,
			"bearing", 90.0,
			"speedKmh", 25.0,
			"lastSeen", now-20000,
		))

		siriVehicles := []any{
			O("vehicleId", "Bus", "lineId", "99", "direction", "0", "lat", 41.5400, "lon", 2.4510, "bearing", 90.0, "speedKmh", 25.0, "timestamp", now-5000),
			O("vehicleId", "Bus", "lineId", "99", "direction", "0", "lat", 41.5400, "lon", 2.4420, "bearing", 90.0, "speedKmh", 25.0, "timestamp", now-5000),
			O("vehicleId", "", "lineId", "99", "direction", "0", "lat", 41.5400, "lon", 2.4450, "bearing", 90.0, "speedKmh", 25.0, "timestamp", now-5000),
		}
		siriEntry := &siriCacheEntry{ts: now, data: &siriVehicles}
		tr.w.siri.setCache("veh_99", siriEntry)
		// Force getLineDetails to return empty activeBuses so estimateArrivalsForStop hits the SIRI fallback path.
		tr.lineDetailsCache.Set("99_both", &lineDetailsEntry{
			result:     O("activeBuses", []any{}),
			source:     siriEntry,
			bucket:     int64(math.Floor(now / 1000)),
			generation: tr.lineCacheGen,
		})

		w.mu.Lock()
		est, ok := tr.estimateArrivalsForStop("12", "99", nil, O())
		w.mu.Unlock()
		if !ok {
			t.Fatal("estimateArrivalsForStop returned ok=false")
		}
		if len(est) != 1 {
			t.Fatalf("expected only the 1 stitched vehicle, got %d: %s", len(est), toJSON(est))
		}
		if gotID := est[0].(*Obj).Str("vehicleId"); gotID != "2675" {
			t.Fatalf("expected stitched vehicleId=2675, got %q", gotID)
		}
	})

	t.Run("all unstitched anonymous fixes fall through without mutating SIRI cache", func(t *testing.T) {
		w, tr, now := setup()
		// Seen 180s ago: outside the 90s stitching window, inside the 600s vehicleHistory fallback window.
		tr.vehicleHistory.Set("2680", O(
			"vehicleId", "2680",
			"lineId", "99",
			"direction", "0",
			"lat", 41.5400,
			"lon", 2.4520,
			"bearing", 90.0,
			"speedKmh", 25.0,
			"lastSeen", now-180000,
		))

		siriVehicles := []any{
			O("vehicleId", "Bus", "lineId", "99", "direction", "0", "lat", 41.5400, "lon", 2.4420, "bearing", 90.0, "speedKmh", 25.0, "timestamp", now-5000),
			O("vehicleId", "", "lineId", "99", "direction", "0", "lat", 41.5400, "lon", 2.4450, "bearing", 90.0, "speedKmh", 25.0, "timestamp", now-5000),
		}
		siriEntry := &siriCacheEntry{ts: now, data: &siriVehicles}
		tr.w.siri.setCache("veh_99", siriEntry)
		tr.lineDetailsCache.Set("99_both", &lineDetailsEntry{
			result:     O("activeBuses", []any{}),
			source:     siriEntry,
			bucket:     int64(math.Floor(now / 1000)),
			generation: tr.lineCacheGen,
		})

		w.mu.Lock()
		est, ok := tr.estimateArrivalsForStop("12", "99", nil, O())
		w.mu.Unlock()
		if !ok {
			t.Fatal("estimateArrivalsForStop returned ok=false")
		}
		if len(est) != 1 {
			t.Fatalf("expected 1 vehicleHistory fallback arrival, got %d: %s", len(est), toJSON(est))
		}
		if gotID := est[0].(*Obj).Str("vehicleId"); gotID != "2680" {
			t.Fatalf("expected fallback vehicleId=2680, got %q", gotID)
		}
		// Shared SIRI cache slice must remain intact.
		if len(*siriEntry.data) != 2 || (*siriEntry.data)[0].(*Obj).Str("vehicleId") != "Bus" || (*siriEntry.data)[1].(*Obj).Str("vehicleId") != "" {
			t.Fatalf("shared SIRI cache was mutated: %s", toJSON(*siriEntry.data))
		}
	})
}

func TestEstimateArrivalsForStopPassedStopTolerance(t *testing.T) {
	freezeTestClock(t, 1780480800000) // 2026-06-03 12:00:00 Europe/Madrid
	ensureTestSchedules(t)
	w, _ := newTestNearbyWorld(0)
	tr := w.tracker

	now := float64(nowMs())

	// Straight west-to-east route at lat=41.5400: 1 degree lon ≈ 83,240 m (~83.24 m per 0.001°).
	// Target stop S2 is at lon=2.4500 (~832 m along route); next stop S3 is at lon=2.4600 (~1665 m).
	routeCoords := []any{
		O("Latitude", 41.5400, "Longitude", 2.4400),
		O("Latitude", 41.5400, "Longitude", 2.4500),
		O("Latitude", 41.5400, "Longitude", 2.4600),
	}
	routeStops := []any{
		O("id", "S1", "name", "Origin", "latitude", 41.5400, "longitude", 2.4400),
		O("id", "S2", "name", "Target", "latitude", 41.5400, "longitude", 2.4500),
		O("id", "S3", "name", "Next", "latitude", 41.5400, "longitude", 2.4600),
	}
	route := O("id", "0", "name", "Anada", "coords", routeCoords, "stops", routeStops)
	tr.routesByID["1"] = []*Obj{route}
	tr.linesData = []*Obj{O("id", "1", "name", "L1")}
	tr.allStopsMap.Set("S2", O("id", "S2", "name", "Target", "lat", 41.5400, "lon", 2.4500, "lineas", []any{O("id", "1", "name", "L1")}))

	// 0.00018° lon ≈ 15 m (within passedStopToleranceM = 30 m)
	// 0.00060° lon ≈ 50 m (past passedStopToleranceM = 30 m, while S2 is still the nearest stop!)
	vApproaching := O(
		"vehicleId", "V_APPROACH",
		"lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.4480, // ~166 m before S2
		"bearing", 90.0, "speedKmh", 25.0, "timestamp", now-2000,
	)
	vWithinTol := O(
		"vehicleId", "V_AT_STOP",
		"lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.45018, // ~15 m past S2 (remainingMeters ≈ -15 > -30)
		"bearing", 90.0, "speedKmh", 25.0, "timestamp", now-2000,
	)
	vPastTol := O(
		"vehicleId", "V_PASSED",
		"lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.45060, // ~50 m past S2 (remainingMeters ≈ -50 <= -30)
		"bearing", 90.0, "speedKmh", 25.0, "timestamp", now-2000,
	)

	vehSlice := []any{vApproaching, vWithinTol, vPastTol}
	siriEntry := &siriCacheEntry{ts: now, data: &vehSlice}
	tr.w.siri.setCache("veh_1", siriEntry)
	tr.lineDetailsCache.Set("1_both", &lineDetailsEntry{
		result:     O("activeBuses", vehSlice),
		source:     siriEntry,
		bucket:     int64(math.Floor(now / 1000)),
		generation: tr.lineCacheGen,
	})

	w.mu.Lock()
	est, ok := tr.estimateArrivalsForStop("S2", "1", nil, O())
	w.mu.Unlock()
	if !ok {
		t.Fatal("estimateArrivalsForStop returned ok=false")
	}

	seen := map[string]bool{}
	for _, x := range est {
		seen[x.(*Obj).Str("vehicleId")] = true
	}
	if !seen["V_APPROACH"] {
		t.Fatalf("approaching bus V_APPROACH should be listed; got %v", seen)
	}
	if !seen["V_AT_STOP"] {
		t.Fatalf("bus V_AT_STOP within 30m passedStopToleranceM should still be listed; got %v", seen)
	}
	if seen["V_PASSED"] {
		t.Fatalf("bus V_PASSED (~50m past stop, > 30m tolerance) must be excluded; got %v", seen)
	}
}

func BenchmarkEstimateArrivalsForStop(b *testing.B) {
	ensureTestSchedules(b)
	w, _ := newTestNearbyWorld(0)
	tr := w.tracker

	now := float64(nowMs())

	// Build a 120-point polyline with 20 stops and 8 active vehicles.
	coords := make([]any, 0, 120)
	for i := 0; i < 120; i++ {
		coords = append(coords, O("Latitude", 41.5400+float64(i)*0.0001, "Longitude", 2.4400+float64(i)*0.0001))
	}
	stops := make([]any, 0, 20)
	for i := 0; i < 20; i++ {
		stops = append(stops, O(
			"id", fmt.Sprintf("%d", 100+i),
			"name", fmt.Sprintf("Stop %d", i),
			"latitude", 41.5400+float64(i*6)*0.0001,
			"longitude", 2.4400+float64(i*6)*0.0001,
		))
	}
	r0 := O("id", "0", "name", "Anada", "coords", coords, "stops", stops)
	r1 := O("id", "1", "name", "Tornada", "coords", coords, "stops", stops)
	tr.routesByID["1"] = []*Obj{r0, r1}
	tr.linesData = []*Obj{O("id", "1", "name", "L1")}
	tr.allStopsMap.Set("119", O("id", "119", "name", "Stop 19", "lat", 41.5514, "lon", 2.4514, "lineas", []any{O("id", "1", "name", "L1")}))

	vehSlice := make([]any, 0, 8)
	for v := 0; v < 8; v++ {
		id := fmt.Sprintf("V%d", v)
		vehSlice = append(vehSlice, O(
			"vehicleId", id,
			"lineId", "1",
			"lat", 41.5400+float64(v*10)*0.0001,
			"lon", 2.4400+float64(v*10)*0.0001,
			"bearing", 45.0,
			"speedKmh", 24.0,
			"timestamp", now-30000,
		))
	}
	siriEntry := &siriCacheEntry{ts: now, data: &vehSlice}
	tr.w.siri.setCache("veh_1", siriEntry)

	opts := O()
	w.mu.Lock()
	defer w.mu.Unlock()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		curNow := float64(nowMs())
		siriEntry.ts = curNow
		tr.lineDetailsCache.Set("1_both", &lineDetailsEntry{
			result:     O("activeBuses", vehSlice),
			source:     siriEntry,
			bucket:     int64(math.Floor(curNow / 1000)),
			generation: tr.lineCacheGen,
		})
		est, ok := tr.estimateArrivalsForStop("119", "1", nil, opts)
		if !ok || len(est) == 0 {
			b.Fatalf("unexpected result ok=%v len=%d", ok, len(est))
		}
	}
}
