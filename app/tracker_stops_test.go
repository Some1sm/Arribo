package main

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func ensureTestSchedules(tb testing.TB) {
	tb.Helper()
	loadTestSchedules(tb)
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

func TestGetMultiStopDeparturesBatchingAndConcurrency(t *testing.T) {
	const numStops = 18
	const baseDelay = 20 * time.Millisecond

	w, stopOrder := newTestNearbyWorld(numStops)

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
		time.Sleep(baseDelay)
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

	// Include duplicates and whitespace to verify trimming and deduplication.
	input := append([]string{" " + stopOrder[0] + " ", "", "   "}, stopOrder...)
	input = append(input, stopOrder[1], stopOrder[2])

	w.mu.Lock()
	start := time.Now()
	got := w.tracker.getMultiStopDepartures(input, "", nil)
	elapsed := time.Since(start)
	w.mu.Unlock()

	if totalCalls.Load() != numStops {
		t.Fatalf("total SIRI calls = %d, want %d (deduplicated)", totalCalls.Load(), numStops)
	}
	peak := maxInFlight.Load()
	if peak < 2 || peak > 6 {
		t.Fatalf("peak concurrent SIRI calls = %d, want between 2 and 6", peak)
	}
	seqFloor := time.Duration(numStops) * baseDelay
	if elapsed >= seqFloor {
		t.Fatalf("parallel cold-cache elapsed %v >= sequential lower bound %v (peak concurrency %d)", elapsed, seqFloor, peak)
	}

	if len(got.Keys()) != numStops {
		t.Fatalf("got %d keys, want %d", len(got.Keys()), numStops)
	}
	for i, id := range stopOrder {
		if got.Keys()[i] != id {
			t.Fatalf("key[%d] = %q, want %q", i, got.Keys()[i], id)
		}
		entry := asObj(got.Get(id))
		deps, _ := entry.Get("departures").([]any)
		if len(deps) != 1 {
			t.Fatalf("stop %s departures len = %d, want 1", id, len(deps))
		}
		if dest := deps[0].(*Obj).Str("destination"); dest != "Dest-"+id {
			t.Fatalf("stop %s destination = %q, want %q", id, dest, "Dest-"+id)
		}
	}

	// Second call within TTL must reuse stopDeparturesMemoryCache with 0 new SIRI calls.
	w.mu.Lock()
	cached := w.tracker.getMultiStopDepartures(stopOrder, "", nil)
	w.mu.Unlock()
	if totalCalls.Load() != numStops {
		t.Fatalf("cached batch triggered extra SIRI calls: got %d, want %d", totalCalls.Load(), numStops)
	}
	if len(cached.Keys()) != numStops {
		t.Fatalf("cached keys = %d, want %d", len(cached.Keys()), numStops)
	}
}

func TestGetMultiStopDeparturesIsolation(t *testing.T) {
	w, stopOrder := newTestNearbyWorld(3)
	expectedArrival := isoString(nowMs() + 4*60*1000)

	w.siri.soap = func(action, body string) (int, string, error) {
		if action != "GetStopMonitoring" {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}
		stopID := "unknown"
		if m := reTestMonitoringRef.FindStringSubmatch(body); len(m) == 2 {
			stopID = m[1]
		}
		if stopID == stopOrder[1] {
			panic("simulated stop failure")
		}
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
	got := w.tracker.getMultiStopDepartures(stopOrder, "", nil)
	w.mu.Unlock()

	if !truthy(asObj(got.Get(stopOrder[1])).Get("error")) {
		t.Fatalf("expected isolated error entry for %s", stopOrder[1])
	}
	for _, okID := range []string{stopOrder[0], stopOrder[2]} {
		entry := asObj(got.Get(okID))
		if truthy(entry.Get("error")) {
			t.Fatalf("unexpected error for healthy stop %s: %v", okID, entry.Get("error"))
		}
		deps, _ := entry.Get("departures").([]any)
		if len(deps) != 1 {
			t.Fatalf("healthy stop %s departures len = %d, want 1", okID, len(deps))
		}
	}
}

func TestMataroStopsDeparturesHTTPValidationAndResponse(t *testing.T) {
	w, stopOrder := newTestNearbyWorld(55)
	expectedArrival := isoString(nowMs() + 6*60*1000)
	w.siri.soap = func(action, body string) (int, string, error) {
		if action != "GetStopMonitoring" {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}
		stopID := "unknown"
		if m := reTestMonitoringRef.FindStringSubmatch(body); len(m) == 2 {
			stopID = m[1]
		}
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

	s := &Server{
		w:       w,
		limiter: newAPILimiter(),
	}
	s.buildRoutes()

	// 1. Missing or empty stopIds -> HTTP 400.
	for _, target := range []string{
		"/api/mataro/stops/departures",
		"/api/mataro/stops/departures?stopIds=",
		"/api/mataro/stops/departures?stopIds=,%20,%20",
	} {
		rec := serveReq(s, "GET", target, nil)
		if rec.Code != 400 {
			t.Fatalf("GET %s status = %d, want 400", target, rec.Code)
		}
	}

	// 2. More than 50 unique stopIds -> HTTP 400.
	overLimit := strings.Join(stopOrder[:51], ",")
	recOver := serveReq(s, "GET", "/api/mataro/stops/departures?stopIds="+overLimit, nil)
	if recOver.Code != 400 {
		t.Fatalf("GET over-limit status = %d, want 400", recOver.Code)
	}

	// 3. POST is rejected by read-only guard -> HTTP 405.
	recPost := serveReq(s, "POST", "/api/mataro/stops/departures?stopIds=S01,S02", nil)
	if recPost.Code != 405 {
		t.Fatalf("POST status = %d, want 405", recPost.Code)
	}

	// 4. Valid batch with duplicates and whitespace -> HTTP 200 keyed by stop ID.
	recOK := serveReq(s, "GET", "/api/mataro/stops/departures?stopIds=S01,%20S02,S01,,S03", nil)
	if recOK.Code != 200 {
		t.Fatalf("GET valid batch status = %d, want 200 (body: %s)", recOK.Code, recOK.Body.String())
	}
	var payload struct {
		Success bool                       `json:"success"`
		Data    map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(recOK.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !payload.Success {
		t.Fatal("expected success=true")
	}
	if len(payload.Data) != 3 {
		t.Fatalf("data keys len = %d, want 3", len(payload.Data))
	}
	for _, id := range []string{"S01", "S02", "S03"} {
		if _, ok := payload.Data[id]; !ok {
			t.Fatalf("missing stop %q in batch response", id)
		}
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

	// Verify calculatePolylineDistanceBetweenSnaps matches segment summation along the polyline.
	startSnap := SnapResult{Lat: round6(coords[0].Lat), Lon: round6(coords[0].Lon), Index: 0}
	for _, pt := range []LatLon{
		{Lat: 41.5400, Lon: 2.4420},
		{Lat: 41.5400, Lon: 2.4480},
		{Lat: 41.5400, Lon: 2.4540},
		{Lat: 41.5400, Lon: 2.4550},
	} {
		snap := snapPointToPolyline(pt, coords)
		want := jsRound(distM(coords[0].Lat, coords[0].Lon, snap.Lat, snap.Lon))
		got := calculatePolylineDistanceBetweenSnaps(coords, startSnap, snap)
		if math.Abs(got-want) > 1.0 {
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
	midSnap := snapPointToPolyline(LatLon{Lat: estMid.Lat, Lon: estMid.Lon}, coords)
	wantMid := calculatePolylineDistanceBetweenSnaps(coords, startSnap, midSnap)
	gotMid := calculatePolylineDistanceBetweenSnaps(coords, startSnap, SnapResult{Lat: estMid.Lat, Lon: estMid.Lon, Index: estMid.Index})
	if math.Abs(gotMid-wantMid) > 1.0 {
		t.Fatalf("extrap mid distance mismatch: got=%v want=%v", gotMid, wantMid)
	}

	// Tail extrapolation clamps Index to len(coords)-2 and matches total polyline length.
	estTail, ok := extrapolatePolylinePosition(LatLon{Lat: 41.5400, Lon: 2.4410}, 90.0, 600, 72, coords)
	if !ok || estTail.Index != len(coords)-2 {
		t.Fatalf("tail extrap: ok=%v index=%d, want true, %d", ok, estTail.Index, len(coords)-2)
	}
	totalDist := 0.0
	for i := 0; i < len(coords)-1; i++ {
		totalDist += distM(coords[i].Lat, coords[i].Lon, coords[i+1].Lat, coords[i+1].Lon)
	}
	wantTail := jsRound(totalDist)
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

func TestGetStopDeparturesTerminusTurnaroundRegulation(t *testing.T) {
	// Freeze at 2026-06-03 12:00:00 Europe/Madrid (Wednesday).
	ref := time.Date(2026, 6, 3, 12, 0, 0, 0, madrid).UnixMilli()
	freezeTestClock(t, ref)

	withSyntheticScheduleGrid(t, map[string]*SchedLine{
		"1": {
			Code:    "L1",
			DirKeys: []string{"0", "1"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirectionName:    "Capçalera Nord - Centre",
					Schedules:        map[string][]string{"weekday": {"12:00", "12:15", "12:30"}},
					StopTravelSecMap: O("S1", 0.0, "S2", 600.0),
					HasStopTravelMap: true,
					Stops: []*SchedStop{
						{ID: "S1", Name: "Capçalera Nord"},
						{ID: "S2", Name: "Centre"},
					},
				},
				"1": {
					DirectionName:    "Centre - Capçalera Nord",
					Schedules:        map[string][]string{"weekday": {"11:45", "12:00", "12:15"}},
					StopTravelSecMap: O("S2", 0.0, "S1", 600.0),
					HasStopTravelMap: true,
					Stops: []*SchedStop{
						{ID: "S2", Name: "Centre"},
						{ID: "S1", Name: "Capçalera Nord"},
					},
				},
			},
		},
	})

	cases := []struct {
		name               string
		arrOffsetMin       int64
		wantDepTime        string
		wantDelayBadge     string
		wantDelayMins      float64
		wantFormattedStat  string
		wantStatusContains string
	}{
		{
			name:               "on-time arrival at terminus holds until next scheduled departure",
			arrOffsetMin:       0, // 12:00 arrival -> 12:00 scheduled departure (or 12:00 == 12:00)
			wantDepTime:        "12:00",
			wantDelayBadge:     "⏱️ Regulació",
			wantDelayMins:      0,
			wantFormattedStat:  "En regulació",
			wantStatusContains: "Regulant a capçalera",
		},
		{
			name:               "late arrival past scheduled departure sets delayed turnaround",
			arrOffsetMin:       3, // 12:03 arrival (> 12:00 within -300s lookback) -> 12:04 departure (+4 min)
			wantDepTime:        "12:04",
			wantDelayBadge:     "+4 min retard",
			wantDelayMins:      4,
			wantFormattedStat:  "4 min",
			wantStatusContains: "Regulant (Arribada: 12:03",
		},
		{
			name:               "early arrival waits for scheduled departure with arrival < departure status",
			arrOffsetMin:       10, // 12:10 arrival -> next scheduled 12:15 departure
			wantDepTime:        "12:15",
			wantDelayBadge:     "⏱️ Regulació",
			wantDelayMins:      0,
			wantFormattedStat:  "15 min",
			wantStatusContains: "Regulant (Arribada: 12:10 • Sortida: 12:15)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := newTestNearbyWorld(0)
			tr := w.tracker
			now := float64(nowMs())

			// Route 0 starts at S1 (outbound); Route 1 terminates at S1 (inbound).
			r0 := O(
				"id", "0", "id_linea", "1", "name", "Capçalera Nord - Centre",
				"stops", []any{
					O("id", "S1", "name", "Capçalera Nord", "latitude", 41.5400, "longitude", 2.4400),
					O("id", "S2", "name", "Centre", "latitude", 41.5400, "longitude", 2.4600),
				},
				"coords", []any{
					O("Latitude", 41.5400, "Longitude", 2.4400),
					O("Latitude", 41.5400, "Longitude", 2.4600),
				},
			)
			r1 := O(
				"id", "1", "id_linea", "1", "name", "Centre - Capçalera Nord",
				"stops", []any{
					O("id", "S2", "name", "Centre", "latitude", 41.5400, "longitude", 2.4600),
					O("id", "S1", "name", "Capçalera Nord", "latitude", 41.5400, "longitude", 2.4400),
				},
				"coords", []any{
					O("Latitude", 41.5400, "Longitude", 2.4600),
					O("Latitude", 41.5400, "Longitude", 2.4400),
				},
			)
			tr.routesByID["1"] = []*Obj{r0, r1}
			tr.linesData = []*Obj{O("id", "1", "name", "L1")}
			tr.allStopsMap.Set("S1", O("id", "S1", "name", "Capçalera Nord", "lat", 41.5400, "lon", 2.4400, "lineas", []any{O("id", "1", "name", "L1")}))
			tr.allStopsMap.Set("S2", O("id", "S2", "name", "Centre", "lat", 41.5400, "lon", 2.4600, "lineas", []any{O("id", "1", "name", "L1")}))

			emptyVehs := []any{}
			siriEntry := &siriCacheEntry{ts: now, data: &emptyVehs}
			tr.w.siri.setCache("veh_1", siriEntry)
			tr.lineDetailsCache.Set("1_both", &lineDetailsEntry{
				result:     O("activeBuses", emptyVehs),
				source:     siriEntry,
				bucket:     int64(math.Floor(now / 1000)),
				generation: tr.lineCacheGen,
			})

			arrISO := isoString(ref + tc.arrOffsetMin*60*1000)
			w.siri.soap = func(action, body string) (int, string, error) {
				if action != "GetStopMonitoring" {
					return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
				}
				return 200, fmt.Sprintf(`<StopMonitoringDelivery><Status>true</Status>
					<MonitoredStopVisit>
						<LineRef>1</LineRef>
						<PublishedLineName>L1</PublishedLineName>
						<DirectionRef>1</DirectionRef>
						<DirectionName>Centre - Capçalera Nord</DirectionName>
						<DestinationName>Capçalera Nord</DestinationName>
						<VehicleRef>2671</VehicleRef>
						<ExpectedArrivalTime>%s</ExpectedArrivalTime>
						<AimedArrivalTime>%s</AimedArrivalTime>
					</MonitoredStopVisit>
				</StopMonitoringDelivery>`, arrISO, arrISO), nil
			}

			w.mu.Lock()
			board := tr.getStopDepartures("S1", "1", "0", O("skipCache", true))
			w.mu.Unlock()
			if board == nil {
				t.Fatal("getStopDepartures returned nil")
			}
			deps, _ := board.Get("departures").([]any)
			var busDep *Obj
			for _, x := range deps {
				o := x.(*Obj)
				if o.Str("vehicleId") == "2671" {
					busDep = o
					break
				}
			}
			if busDep == nil {
				t.Fatalf("expected vehicle 2671 in departures, got: %s", toJSON(deps))
			}
			if busDep.Get("isRegulating") != true {
				t.Errorf("isRegulating = %v, want true", busDep.Get("isRegulating"))
			}
			if busDep.Str("departureTime") != tc.wantDepTime {
				t.Errorf("departureTime = %q, want %q", busDep.Str("departureTime"), tc.wantDepTime)
			}
			if busDep.Str("delayBadgeText") != tc.wantDelayBadge {
				t.Errorf("delayBadgeText = %q, want %q", busDep.Str("delayBadgeText"), tc.wantDelayBadge)
			}
			if busDep.Num("delayMins") != tc.wantDelayMins {
				t.Errorf("delayMins = %v, want %v", busDep.Num("delayMins"), tc.wantDelayMins)
			}
			if busDep.Str("formattedStatus") != tc.wantFormattedStat {
				t.Errorf("formattedStatus = %q, want %q", busDep.Str("formattedStatus"), tc.wantFormattedStat)
			}
			if got := busDep.Str("statusText"); !regexp.MustCompile(regexp.QuoteMeta(tc.wantStatusContains)).MatchString(got) {
				t.Errorf("statusText = %q, want substring %q", got, tc.wantStatusContains)
			}
		})
	}
}

func TestGetStopDeparturesLiveVsEstimatedDedup(t *testing.T) {
	ref := time.Date(2026, 6, 3, 12, 0, 0, 0, madrid).UnixMilli()
	freezeTestClock(t, ref)

	withSyntheticScheduleGrid(t, map[string]*SchedLine{
		"1": {
			Code:    "L1",
			DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirectionName:    "Anada Centre",
					Schedules:        map[string][]string{"weekday": {"12:00", "12:20"}},
					StopTravelSecMap: O("S1", 0.0, "S2", 300.0, "S3", 600.0),
					HasStopTravelMap: true,
					Stops: []*SchedStop{
						{ID: "S1", Name: "Origin"},
						{ID: "S2", Name: "Target"},
						{ID: "S3", Name: "Centre"},
					},
				},
			},
		},
	})

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	now := float64(nowMs())

	r0 := O(
		"id", "0", "id_linea", "1", "name", "Anada Centre",
		"stops", []any{
			O("id", "S1", "name", "Origin", "latitude", 41.5400, "longitude", 2.4400),
			O("id", "S2", "name", "Target", "latitude", 41.5400, "longitude", 2.4500),
			O("id", "S3", "name", "Centre", "latitude", 41.5400, "longitude", 2.4600),
		},
		"coords", []any{
			O("Latitude", 41.5400, "Longitude", 2.4400),
			O("Latitude", 41.5400, "Longitude", 2.4500),
			O("Latitude", 41.5400, "Longitude", 2.4600),
		},
	)
	tr.routesByID["1"] = []*Obj{r0}
	tr.linesData = []*Obj{O("id", "1", "name", "L1")}
	tr.allStopsMap.Set("S1", O("id", "S1", "name", "Origin", "lat", 41.5400, "lon", 2.4400, "lineas", []any{O("id", "1", "name", "L1")}))
	tr.allStopsMap.Set("S2", O("id", "S2", "name", "Target", "lat", 41.5400, "lon", 2.4500, "lineas", []any{O("id", "1", "name", "L1")}))

	// Two active vehicles approaching S2 (~2 min away):
	// - V_SAME_ID matches live SIRI visit by vehicleId (within 7 min).
	// - V_NO_ID_LIVE matches live SIRI visit by lineId + destination (within 3 min) where SIRI omits VehicleRef.
	vehSlice := []any{
		O("id", "2672", "vehicleId", "2672", "lineId", "1", "direction", "0", "lat", 41.5400, "lon", 2.4460, "bearing", 90.0, "speedKmh", 25.0, "timestamp", now-2000),
		O("id", "2673", "vehicleId", "2673", "lineId", "1", "direction", "0", "lat", 41.5400, "lon", 2.4440, "bearing", 90.0, "speedKmh", 25.0, "timestamp", now-2000),
	}
	siriEntry := &siriCacheEntry{ts: now, data: &vehSlice}
	tr.w.siri.setCache("veh_1", siriEntry)
	tr.lineDetailsCache.Set("1_both", &lineDetailsEntry{
		result:     O("activeBuses", vehSlice),
		source:     siriEntry,
		bucket:     int64(math.Floor(now / 1000)),
		generation: tr.lineCacheGen,
	})

	arr3Min := isoString(ref + 3*60*1000)
	arr4Min := isoString(ref + 4*60*1000)
	w.siri.soap = func(action, body string) (int, string, error) {
		if action != "GetStopMonitoring" {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}
		// Only return live visits for S2, empty for S1 downstream check.
		if !regexp.MustCompile(`<MonitoringRef[^>]*>S2</MonitoringRef>`).MatchString(body) {
			return 200, `<StopMonitoringDelivery><Status>true</Status></StopMonitoringDelivery>`, nil
		}
		return 200, fmt.Sprintf(`<StopMonitoringDelivery><Status>true</Status>
			<MonitoredStopVisit>
				<LineRef>1</LineRef>
				<PublishedLineName>L1</PublishedLineName>
				<DirectionRef>0</DirectionRef>
				<DirectionName>Anada Centre</DirectionName>
				<DestinationName>Anada Centre</DestinationName>
				<VehicleRef>2672</VehicleRef>
				<ExpectedArrivalTime>%s</ExpectedArrivalTime>
				<AimedArrivalTime>%s</AimedArrivalTime>
			</MonitoredStopVisit>
			<MonitoredStopVisit>
				<LineRef>1</LineRef>
				<PublishedLineName>L1</PublishedLineName>
				<DirectionRef>0</DirectionRef>
				<DirectionName>Anada Centre</DirectionName>
				<DestinationName>Anada Centre</DestinationName>
				<ExpectedArrivalTime>%s</ExpectedArrivalTime>
				<AimedArrivalTime>%s</AimedArrivalTime>
			</MonitoredStopVisit>
		</StopMonitoringDelivery>`, arr3Min, arr3Min, arr4Min, arr4Min), nil
	}

	w.mu.Lock()
	board := tr.getStopDepartures("S2", "1", "0", O("skipCache", true))
	w.mu.Unlock()
	if board == nil {
		t.Fatal("getStopDepartures returned nil")
	}
	deps, _ := board.Get("departures").([]any)
	live2672Count := 0
	for _, x := range deps {
		o := x.(*Obj)
		if o.Str("vehicleId") == "2672" {
			live2672Count++
			if !truthy(o.Get("isRealTime")) || truthy(o.Get("isEstimated")) {
				t.Errorf("vehicle 2672 should be deduplicated to real-time entry, got %s", toJSON(o))
			}
		}
	}
	if live2672Count != 1 {
		t.Fatalf("expected exactly 1 deduplicated entry for vehicle 2672, got %d in %s", live2672Count, toJSON(deps))
	}
}

func TestGetStopDeparturesDownstreamOriginPropagation(t *testing.T) {
	ref := time.Date(2026, 6, 3, 12, 0, 0, 0, madrid).UnixMilli()
	freezeTestClock(t, ref)

	withSyntheticScheduleGrid(t, map[string]*SchedLine{
		"1": {
			Code:    "L1",
			DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirectionName:    "Capçalera - Hospital",
					Schedules:        map[string][]string{"weekday": {"12:05", "12:25"}},
					StopTravelSecMap: O("S1", 0.0, "S2", 360.0, "S3", 720.0),
					HasStopTravelMap: true,
					Stops: []*SchedStop{
						{ID: "S1", Name: "Capçalera Nord (Final)"},
						{ID: "S2", Name: "Parada Intermèdia"},
						{ID: "S3", Name: "Hospital"},
					},
				},
			},
		},
	})

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	now := float64(nowMs())

	r0 := O(
		"id", "0", "id_linea", "1", "name", "Capçalera - Hospital",
		"stops", []any{
			O("id", "S1", "name", "Capçalera Nord (Final)", "latitude", 41.5400, "longitude", 2.4400),
			O("id", "S2", "name", "Parada Intermèdia", "latitude", 41.5400, "longitude", 2.4500),
			O("id", "S3", "name", "Hospital", "latitude", 41.5400, "longitude", 2.4600),
		},
		"coords", []any{
			O("Latitude", 41.5400, "Longitude", 2.4400),
			O("Latitude", 41.5400, "Longitude", 2.4500),
			O("Latitude", 41.5400, "Longitude", 2.4600),
		},
	)
	tr.routesByID["1"] = []*Obj{r0}
	tr.linesData = []*Obj{O("id", "1", "name", "L1")}
	tr.allStopsMap.Set("S1", O("id", "S1", "name", "Capçalera Nord (Final)", "lat", 41.5400, "lon", 2.4400, "lineas", []any{O("id", "1", "name", "L1")}))
	tr.allStopsMap.Set("S2", O("id", "S2", "name", "Parada Intermèdia", "lat", 41.5400, "lon", 2.4500, "lineas", []any{O("id", "1", "name", "L1")}))

	emptyVehs := []any{}
	siriEntry := &siriCacheEntry{ts: now, data: &emptyVehs}
	tr.w.siri.setCache("veh_1", siriEntry)
	tr.lineDetailsCache.Set("1_both", &lineDetailsEntry{
		result:     O("activeBuses", emptyVehs),
		source:     siriEntry,
		bucket:     int64(math.Floor(now / 1000)),
		generation: tr.lineCacheGen,
	})

	// Origin stop S1 reports live bus 2678 departing at 12:08 (3 min late vs 12:05 aimed).
	// Downstream stop S2 has no direct SIRI visit, so downstream propagation projects it from S1.
	origExp := isoString(ref + 8*60*1000)
	origAim := isoString(ref + 5*60*1000)
	w.siri.soap = func(action, body string) (int, string, error) {
		if action != "GetStopMonitoring" {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}
		if regexp.MustCompile(`<MonitoringRef[^>]*>S1</MonitoringRef>`).MatchString(body) {
			return 200, fmt.Sprintf(`<StopMonitoringDelivery><Status>true</Status>
				<MonitoredStopVisit>
					<LineRef>1</LineRef>
					<PublishedLineName>L1</PublishedLineName>
					<DirectionRef>0</DirectionRef>
					<DirectionName>Capçalera - Hospital</DirectionName>
					<DestinationName>Capçalera - Hospital</DestinationName>
					<VehicleRef>2678</VehicleRef>
					<ExpectedArrivalTime>%s</ExpectedArrivalTime>
					<AimedArrivalTime>%s</AimedArrivalTime>
				</MonitoredStopVisit>
			</StopMonitoringDelivery>`, origExp, origAim), nil
		}
		return 200, `<StopMonitoringDelivery><Status>true</Status></StopMonitoringDelivery>`, nil
	}

	w.mu.Lock()
	board := tr.getStopDepartures("S2", "1", "0", O("targetDate", "2026-06-03T12:00:00+02:00"))
	// Second call hits memory cache (also exercises dateKeyOf + cache hit branch).
	cached := tr.getStopDepartures("S2", "1", "0", O("targetDate", "2026-06-03T12:00:00+02:00"))
	w.mu.Unlock()
	if board == nil || cached == nil {
		t.Fatal("getStopDepartures returned nil")
	}

	deps, _ := board.Get("departures").([]any)
	var prop *Obj
	for _, x := range deps {
		o := x.(*Obj)
		if o.Str("vehicleId") == "2678" {
			prop = o
			break
		}
	}
	if prop == nil {
		t.Fatalf("expected propagated vehicle 2678 at downstream stop S2, got %s", toJSON(deps))
	}
	if prop.Get("isOriginRegulating") != true {
		t.Errorf("isOriginRegulating = %v, want true", prop.Get("isOriginRegulating"))
	}
	if prop.Str("originTerminalName") != "Capçalera Nord" {
		t.Errorf("originTerminalName = %q, want Capçalera Nord", prop.Str("originTerminalName"))
	}
	if prop.Str("departureTime") != "12:14" {
		t.Errorf("propagated departureTime = %q, want 12:14 (12:08 + 6 min)", prop.Str("departureTime"))
	}
	if prop.Str("delayBadgeText") != "+3 min retard" {
		t.Errorf("delayBadgeText = %q, want +3 min retard", prop.Str("delayBadgeText"))
	}
	if cached.Num("totalDepartures") != board.Num("totalDepartures") {
		t.Errorf("cached totalDepartures = %v, want %v", cached.Num("totalDepartures"), board.Num("totalDepartures"))
	}
}

func TestGetStopDeparturesMultiRouteDestinationAffinity(t *testing.T) {
	ref := time.Date(2026, 6, 3, 12, 0, 0, 0, madrid).UnixMilli()
	freezeTestClock(t, ref)

	withSyntheticScheduleGrid(t, map[string]*SchedLine{
		"1": {
			Code:    "L1",
			DirKeys: []string{"0", "1"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirectionName:    "Anada Cirera",
					Schedules:        map[string][]string{"weekday": {"12:10", "12:30"}},
					StopTravelSecMap: O("S1", 0.0, "S2", 600.0),
					HasStopTravelMap: true,
					Stops: []*SchedStop{
						{ID: "S1", Name: "Plaça Granollers"},
						{ID: "S2", Name: "Cirera"},
					},
				},
				"1": {
					DirectionName:    "Anada Rocafonda",
					Schedules:        map[string][]string{"weekday": {"12:12", "12:32"}},
					StopTravelSecMap: O("S1", 0.0, "S3", 600.0),
					HasStopTravelMap: true,
					Stops: []*SchedStop{
						{ID: "S1", Name: "Plaça Granollers"},
						{ID: "S3", Name: "Rocafonda"},
					},
				},
			},
		},
	})

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	now := float64(nowMs())

	r0 := O("id", "0", "id_linea", "1", "name", "Anada Cirera", "stops", []any{
		O("id", "S1", "name", "Plaça Granollers", "latitude", 41.5400, "longitude", 2.4400),
		O("id", "S2", "name", "Cirera", "latitude", 41.5500, "longitude", 2.4400),
	})
	r1 := O("id", "1", "id_linea", "1", "name", "Anada Rocafonda", "stops", []any{
		O("id", "S1", "name", "Plaça Granollers", "latitude", 41.5400, "longitude", 2.4400),
		O("id", "S3", "name", "Rocafonda", "latitude", 41.5400, "longitude", 2.4600),
	})
	tr.routesByID["1"] = []*Obj{r0, r1}
	tr.linesData = []*Obj{O("id", "1", "name", "L1")}
	tr.allStopsMap.Set("S1", O("id", "S1", "name", "Plaça Granollers", "lat", 41.5400, "lon", 2.4400, "lineas", []any{O("id", "1", "name", "L1")}))

	emptyVehs := []any{}
	siriEntry := &siriCacheEntry{ts: now, data: &emptyVehs}
	tr.w.siri.setCache("veh_1", siriEntry)
	tr.lineDetailsCache.Set("1_both", &lineDetailsEntry{
		result:     O("activeBuses", emptyVehs),
		source:     siriEntry,
		bucket:     int64(math.Floor(now / 1000)),
		generation: tr.lineCacheGen,
	})

	arr5Min := isoString(ref + 5*60*1000)
	arr7Min := isoString(ref + 7*60*1000)
	w.siri.soap = func(action, body string) (int, string, error) {
		if action != "GetStopMonitoring" {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}
		return 200, fmt.Sprintf(`<StopMonitoringDelivery><Status>true</Status>
			<MonitoredStopVisit>
				<LineRef>1</LineRef>
				<PublishedLineName>L1</PublishedLineName>
				<DestinationName>Rocafonda</DestinationName>
				<VehicleRef>V_ROCA</VehicleRef>
				<ExpectedArrivalTime>%s</ExpectedArrivalTime>
				<AimedArrivalTime>%s</AimedArrivalTime>
			</MonitoredStopVisit>
			<MonitoredStopVisit>
				<LineRef>1</LineRef>
				<PublishedLineName>L1</PublishedLineName>
				<DestinationName>Cirera</DestinationName>
				<VehicleRef>V_CIR</VehicleRef>
				<ExpectedArrivalTime>%s</ExpectedArrivalTime>
				<AimedArrivalTime>%s</AimedArrivalTime>
			</MonitoredStopVisit>
		</StopMonitoringDelivery>`, arr5Min, arr5Min, arr7Min, arr7Min), nil
	}

	w.mu.Lock()
	board := tr.getStopDepartures("S1", "1", "0", O("skipCache", true))
	w.mu.Unlock()
	if board == nil {
		t.Fatal("getStopDepartures returned nil")
	}
	deps, _ := board.Get("departures").([]any)
	dirByVeh := map[string]string{}
	for _, x := range deps {
		o := x.(*Obj)
		if vid := o.Str("vehicleId"); vid != "" {
			dirByVeh[vid] = o.Str("directionId")
		}
	}
	if dirByVeh["V_ROCA"] != "1" {
		t.Errorf("V_ROCA assigned to direction %q, want \"1\" (Anada Rocafonda)", dirByVeh["V_ROCA"])
	}
	if dirByVeh["V_CIR"] != "0" {
		t.Errorf("V_CIR assigned to direction %q, want \"0\" (Anada Cirera)", dirByVeh["V_CIR"])
	}
}

func TestGetStopDeparturesOriginTerminalLayoverMatching(t *testing.T) {
	// Freeze at 12:00:00.
	// Incoming route 1 has trips arriving at S1 at 11:58 (cur >= inArrSec -> "A la parada")
	// and at 12:03 (cur >= inArrSec-300 && cur < inArrSec -> "Regulant (Arribada: ...)").
	ref := time.Date(2026, 6, 3, 12, 0, 0, 0, madrid).UnixMilli()
	freezeTestClock(t, ref)

	withSyntheticScheduleGrid(t, map[string]*SchedLine{
		"1": {
			Code:    "L1",
			DirKeys: []string{"0", "1"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirectionName:    "Capçalera - Centre",
					Schedules:        map[string][]string{"weekday": {"12:02", "12:08"}},
					StopTravelSecMap: O("S1", 0.0, "S2", 600.0),
					HasStopTravelMap: true,
					Stops: []*SchedStop{
						{ID: "S1", Name: "Capçalera"},
						{ID: "S2", Name: "Centre"},
					},
				},
				"1": {
					DirectionName:    "Centre - Capçalera",
					Schedules:        map[string][]string{"weekday": {"11:48", "11:54"}},
					TotalTravelSec:   600, // 11:48+10m=11:58, 11:54+10m=12:04
					StopTravelSecMap: O("S2", 0.0, "S1", 600.0),
					HasStopTravelMap: true,
					Stops: []*SchedStop{
						{ID: "S2", Name: "Centre"},
						{ID: "S1", Name: "Capçalera"},
					},
				},
			},
		},
	})

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	now := float64(nowMs())

	r0 := O("id", "0", "id_linea", "1", "name", "Capçalera - Centre", "stops", []any{
		O("id", "S1", "name", "Capçalera", "latitude", 41.5400, "longitude", 2.4400),
		O("id", "S2", "name", "Centre", "latitude", 41.5400, "longitude", 2.4600),
	})
	r1 := O("id", "1", "id_linea", "1", "name", "Centre - Capçalera", "stops", []any{
		O("id", "S2", "name", "Centre", "latitude", 41.5400, "longitude", 2.4600),
		O("id", "S1", "name", "Capçalera", "latitude", 41.5400, "longitude", 2.4400),
	})
	tr.routesByID["1"] = []*Obj{r0, r1}
	tr.linesData = []*Obj{O("id", "1", "name", "L1")}
	tr.allStopsMap.Set("S1", O("id", "S1", "name", "Capçalera", "lat", 41.5400, "lon", 2.4400, "lineas", []any{O("id", "1", "name", "L1")}))

	emptyVehs := []any{}
	siriEntry := &siriCacheEntry{ts: now, data: &emptyVehs}
	tr.w.siri.setCache("veh_1", siriEntry)
	tr.lineDetailsCache.Set("1_both", &lineDetailsEntry{
		result:     O("activeBuses", emptyVehs),
		source:     siriEntry,
		bucket:     int64(math.Floor(now / 1000)),
		generation: tr.lineCacheGen,
	})

	w.mu.Lock()
	board := tr.getStopDepartures("S1", "1", "0", O("skipCache", true, "skipSiri", true))
	w.mu.Unlock()
	if board == nil {
		t.Fatal("getStopDepartures returned nil")
	}

	deps, _ := board.Get("departures").([]any)
	byDep := map[string]*Obj{}
	for _, x := range deps {
		o := x.(*Obj)
		byDep[o.Str("departureTime")] = o
	}

	d1202 := byDep["12:02"]
	if d1202 == nil {
		t.Fatalf("expected 12:02 departure in %s", toJSON(deps))
	}
	if d1202.Get("isTerminalLayover") != true || d1202.Str("arrivalTime") != "11:58" {
		t.Errorf("12:02 layover = %v arrivalTime=%q, want true / 11:58", d1202.Get("isTerminalLayover"), d1202.Str("arrivalTime"))
	}
	if d1202.Str("statusText") != "🅿️ A la parada (Sortida: 12:02)" {
		t.Errorf("12:02 statusText = %q, want A la parada", d1202.Str("statusText"))
	}

	d1208 := byDep["12:08"]
	if d1208 == nil {
		t.Fatalf("expected 12:08 departure in %s", toJSON(deps))
	}
	if d1208.Get("isTerminalLayover") != true || d1208.Str("arrivalTime") != "12:04" {
		t.Errorf("12:08 layover = %v arrivalTime=%q, want true / 12:04", d1208.Get("isTerminalLayover"), d1208.Str("arrivalTime"))
	}
	if d1208.Str("statusText") != "🅿️ Regulant (Arribada: 12:04 • Sortida: 12:08)" {
		t.Errorf("12:08 statusText = %q, want Regulant (Arribada: 12:04 • Sortida: 12:08)", d1208.Str("statusText"))
	}
}

func TestGetLineCongestion(t *testing.T) {
	ref := time.Date(2026, 6, 3, 12, 0, 0, 0, madrid).UnixMilli()
	freezeTestClock(t, ref)

	t.Run("missing route and empty or short polyline return empty segments", func(t *testing.T) {
		w, _ := newTestNearbyWorld(0)
		tr := w.tracker
		tr.routesByID["2"] = []*Obj{O("id", "0", "coords", []any{O("Latitude", 41.5400, "Longitude", 2.4400)})}

		for _, tc := range []struct {
			lineID string
			dir    string
		}{
			{"L99", "0"},
			{"2", "0"},
		} {
			w.mu.Lock()
			got := tr.getLineCongestion(tc.lineID, tc.dir)
			w.mu.Unlock()
			segs, _ := got.Get("segments").([]any)
			if len(segs) != 0 {
				t.Errorf("getLineCongestion(%q, %q) len(segments) = %d, want 0", tc.lineID, tc.dir, len(segs))
			}
		}
	})

	t.Run("speed thresholds and delay-based overrides", func(t *testing.T) {
		w, _ := newTestNearbyWorld(0)
		tr := w.tracker
		now := float64(nowMs())

		// Build a long straight west-to-east polyline (20 points, 0.01° ≈ 832 m spacing)
		// with 5 stops -> segCount = 4 segments, midpoints far (> 2 km) apart so each
		// vehicle affects only its target segment.
		coords := make([]any, 0, 20)
		for i := 0; i < 20; i++ {
			coords = append(coords, O("Latitude", 41.5400, "Longitude", 2.4000+float64(i)*0.0100))
		}
		stops := []any{
			O("id", "S1", "name", "S1"),
			O("id", "S2", "name", "S2"),
			O("id", "S3", "name", "S3"),
			O("id", "S4", "name", "S4"),
			O("id", "S5", "name", "S5"),
		}
		route := O("id", "0", "name", "Anada", "coords", coords, "stops", stops)
		tr.routesByID["1"] = []*Obj{route}
		tr.linesData = []*Obj{O("id", "1", "name", "L1")}

		// For len(polyline)=20, segCount=4, step=5:
		// seg 0: [0:6]  mid idx 3  -> lon 2.4300
		// seg 1: [5:11] mid idx 8  -> lon 2.4800
		// seg 2: [10:16] mid idx 13 -> lon 2.5300
		// seg 3: [15:20] mid idx 17 -> lon 2.5700
		cases := []struct {
			name       string
			vehicles   []any
			wantStatus []string
			wantColor  []string
			wantLive   []bool
		}{
			{
				name:       "no vehicles defaults all segments to fluid",
				vehicles:   []any{},
				wantStatus: []string{"fluid", "fluid", "fluid", "fluid"},
				wantColor:  []string{"#10b981", "#10b981", "#10b981", "#10b981"},
				wantLive:   []bool{false, false, false, false},
			},
			{
				name: "speed thresholds fluid moderate congested",
				vehicles: []any{
					O("vehicleId", "V1", "lat", 41.5400, "lon", 2.4300, "speedKmh", 25.0, "delayMinutes", 0.0),
					O("vehicleId", "V2", "lat", 41.5400, "lon", 2.4800, "speedKmh", 15.0, "delayMinutes", 0.0),
					O("vehicleId", "V3", "lat", 41.5400, "lon", 2.5300, "speedKmh", 6.0, "delayMinutes", 0.0),
				},
				wantStatus: []string{"fluid", "moderate", "congested", "fluid"},
				wantColor:  []string{"#10b981", "#f59e0b", "#ef4444", "#10b981"},
				wantLive:   []bool{true, true, true, false},
			},
			{
				name: "delay overrides elevate fast vehicles to moderate and congested",
				vehicles: []any{
					O("vehicleId", "V4", "latitude", 41.5400, "longitude", 2.4300, "speed", 28.0, "delayMinutes", 2.0),
					O("vehicleId", "V5", "latitude", 41.5400, "longitude", 2.4800, "speed", 28.0, "delayMins", 4.0),
					O("vehicleId", "V6", "lat", 41.5400, "lon", 2.5300, "speedKmh", 24.0), // non-finite delay -> nil -> fluid
				},
				wantStatus: []string{"moderate", "congested", "fluid", "fluid"},
				wantColor:  []string{"#f59e0b", "#ef4444", "#10b981", "#10b981"},
				wantLive:   []bool{true, true, true, false},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				vehs := tc.vehicles
				siriEntry := &siriCacheEntry{ts: now, data: &vehs}
				tr.w.siri.setCache("veh_1", siriEntry)
				tr.lineDetailsCache.Set("1_both", &lineDetailsEntry{
					result:     O("activeBuses", vehs),
					source:     siriEntry,
					bucket:     int64(math.Floor(now / 1000)),
					generation: tr.lineCacheGen,
				})

				w.mu.Lock()
				got := tr.getLineCongestion("L1", "0")
				w.mu.Unlock()

				if got.Str("lineCode") != "L1" || got.Num("segmentsCount") != 4 {
					t.Fatalf("unexpected header: lineCode=%q segmentsCount=%v", got.Str("lineCode"), got.Num("segmentsCount"))
				}
				segs := got.Get("segments").([]any)
				for i, raw := range segs {
					seg := raw.(*Obj)
					if seg.Str("status") != tc.wantStatus[i] {
						t.Errorf("seg[%d].status = %q, want %q", i, seg.Str("status"), tc.wantStatus[i])
					}
					if seg.Str("color") != tc.wantColor[i] {
						t.Errorf("seg[%d].color = %q, want %q", i, seg.Str("color"), tc.wantColor[i])
					}
					if seg.Get("hasLiveVehicle") != tc.wantLive[i] {
						t.Errorf("seg[%d].hasLiveVehicle = %v, want %v", i, seg.Get("hasLiveVehicle"), tc.wantLive[i])
					}
				}
			})
		}
	})
}

func TestGetStopDeparturesSentinelsAndErrors(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	nowF := float64(baseMs)

	// 1. Table-driven sentinel filtering for --:--, empty departureTime, and 00:00 with 0001-/1970-/empty expectedIso.
	sentinelCases := []struct {
		name         string
		liveArrivals []any
		wantTimes    []string
	}{
		{
			name: "drops --:--, empty time, and 00:00 sentinels with 0001-/1970-/empty expectedIso",
			liveArrivals: []any{
				O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "--:--", "minutesAway", 1.0, "isRealTime", true),
				O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "", "minutesAway", 2.0, "isRealTime", true),
				O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "00:00", "minutesAway", 0.0, "isRealTime", true, "expectedIso", "0001-01-01T00:00:00Z"),
				O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "00:00", "minutesAway", 0.0, "isRealTime", true, "expectedIso", "1970-01-01T00:00:00Z"),
				O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "00:00", "minutesAway", 0.0, "isRealTime", true, "expectedIso", ""),
				O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "12:35", "minutesAway", 5.0, "isRealTime", true, "vehicleId", "2671"),
			},
			wantTimes: []string{"12:35"},
		},
		{
			name: "keeps real 00:00 arrival with valid date expectedIso",
			liveArrivals: []any{
				O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "00:00", "minutesAway", 0.0, "isRealTime", true, "expectedIso", isoString(baseMs), "vehicleId", "2672"),
			},
			wantTimes: []string{"00:00"},
		},
	}

	for _, tc := range sentinelCases {
		t.Run(tc.name, func(t *testing.T) {
			w, _, _ := newSyntheticLine1World(t, baseMs, []string{}, []string{}, 40*60, 40*60, 0.01)
			seedSiriStopCache(w, "A2", "1", nowF, tc.liveArrivals)
			seedSiriStopCache(w, "A1", "1", nowF, []any{})
			w.siri.soap = func(action, body string) (int, string, error) {
				return 200, makeVehicleMonitoringXML(), nil
			}

			w.mu.Lock()
			got := w.tracker.getStopDepartures("A2", "1", "0", O("skipCache", true))
			w.mu.Unlock()

			if got == nil {
				t.Fatal("expected non-nil board")
			}
			deps, _ := got.Get("departures").([]any)
			if len(deps) != len(tc.wantTimes) {
				t.Fatalf("got %d departures (%s), want %d (%v)", len(deps), toJSON(deps), len(tc.wantTimes), tc.wantTimes)
			}
			for i, want := range tc.wantTimes {
				if depTime := deps[i].(*Obj).Str("departureTime"); depTime != want {
					t.Fatalf("dep[%d].departureTime = %q, want %q", i, depTime, want)
				}
			}
		})
	}

	// 2. SIRI query error logs and falls back cleanly to scheduled departures.
	t.Run("SIRI query error falls back to timetable", func(t *testing.T) {
		w, _, _ := newSyntheticLine1World(t, baseMs, []string{"12:40"}, []string{}, 20*60, 20*60, 0.01)
		w.siri.soap = func(action, body string) (int, string, error) {
			return 500, "", fmt.Errorf("simulated offline SIRI failure")
		}
		w.mu.Lock()
		got := w.tracker.getStopDepartures("A1", "1", "0", O("skipCache", true))
		w.mu.Unlock()
		if got == nil {
			t.Fatal("expected non-nil board on SIRI error fallback")
		}
		deps, _ := got.Get("departures").([]any)
		if len(deps) == 0 || deps[0].(*Obj).Str("departureTime") != "12:40" {
			t.Fatalf("expected scheduled fallback departure 12:40, got %s", toJSON(deps))
		}
	})

	// 3. Invalid targetDate triggers estimation error branch and returns nil.
	t.Run("invalid targetDate returns nil", func(t *testing.T) {
		w, _, _ := newSyntheticLine1World(t, baseMs, []string{"12:40"}, []string{}, 20*60, 20*60, 0.01)
		w.mu.Lock()
		got := w.tracker.getStopDepartures("A2", "1", "0", O("skipSiri", true, "skipCache", true, "targetDate", "not-a-valid-date"))
		w.mu.Unlock()
		if got != nil {
			t.Fatalf("expected nil board for invalid targetDate, got %s", toJSON(got))
		}
	})
}

func TestGetStopDeparturesDedupAndOriginProjection(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	nowF := float64(baseMs)

	// 1. Deduplication: real-time replaces estimated (both same vehicleId within 7 min and
	//    anonymous same line+destination within 3 min), and non-terminating replaces terminating.
	t.Run("real-time beats estimated and non-terminating beats terminating", func(t *testing.T) {
		w, _, _ := newSyntheticLine1World(t, baseMs, []string{}, []string{}, 40*60, 40*60, 0.01)
		liveArrivals := []any{
			// Same vehicleId 2680: estimated (4 min) sorts before real-time (6 min) -> real-time wins.
			O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "12:34", "minutesAway", 4.0, "isEstimated", true, "isRealTime", false, "vehicleId", "2680"),
			O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "12:36", "minutesAway", 6.0, "isEstimated", false, "isRealTime", true, "vehicleId", "2680"),
			// Same vehicleId 2681: terminating (destination matches stop name "A Mid", 8 min) sorts before non-terminating (10 min) -> non-terminating wins.
			O("lineId", "1", "directionId", "0", "destination", "A Mid", "departureTime", "12:38", "minutesAway", 8.0, "isRealTime", true, "vehicleId", "2681"),
			O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "12:40", "minutesAway", 10.0, "isRealTime", true, "vehicleId", "2681"),
			// Anonymous (no vehicleId): estimated (15 min) sorts before real-time (17 min, <= 3 min apart) -> real-time wins.
			O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "12:45", "minutesAway", 15.0, "isEstimated", true, "isRealTime", false),
			O("lineId", "1", "directionId", "0", "destination", "Anada", "departureTime", "12:47", "minutesAway", 17.0, "isEstimated", false, "isRealTime", true),
		}
		seedSiriStopCache(w, "A2", "1", nowF, liveArrivals)
		seedSiriStopCache(w, "A1", "1", nowF, []any{})
		w.siri.soap = func(action, body string) (int, string, error) {
			return 200, makeVehicleMonitoringXML(), nil
		}

		w.mu.Lock()
		got := w.tracker.getStopDepartures("A2", "1", "0", O("skipCache", true))
		w.mu.Unlock()

		deps, _ := got.Get("departures").([]any)
		if len(deps) != 3 {
			t.Fatalf("expected 3 deduplicated departures, got %d: %s", len(deps), toJSON(deps))
		}
		// 2680 must be the real-time 12:36 record.
		if deps[0].(*Obj).Str("vehicleId") != "2680" || deps[0].(*Obj).Str("departureTime") != "12:36" || !truthy(deps[0].(*Obj).Get("isRealTime")) {
			t.Fatalf("dep[0] = %s, want real-time 2680 at 12:36", toJSON(deps[0]))
		}
		// 2681 must be the non-terminating 12:40 record.
		if deps[1].(*Obj).Str("vehicleId") != "2681" || deps[1].(*Obj).Str("departureTime") != "12:40" {
			t.Fatalf("dep[1] = %s, want non-terminating 2681 at 12:40", toJSON(deps[1]))
		}
		// Anonymous pair must keep the real-time 12:47 record.
		if deps[2].(*Obj).Str("departureTime") != "12:47" || !truthy(deps[2].(*Obj).Get("isRealTime")) {
			t.Fatalf("dep[2] = %s, want real-time anonymous at 12:47", toJSON(deps[2]))
		}
	})

	// 2. Origin departure projection when per-trip times (Trips) are absent.
	t.Run("origin departure projection without per-trip times", func(t *testing.T) {
		w, routes, _ := newSyntheticLine1World(t, baseMs, []string{"12:35"}, []string{}, 20*60, 20*60, 0.01)
		// Clear last stop name on route 0 to also exercise the route-name fallback (L785-L787).
		r0Stops := objList(routes[0].Get("stops"))
		r0Stops[len(r0Stops)-1].Set("name", "")

		// Seed origin A1 with two regulating departures: one on-time and one delayed by 3 min.
		originDeps := []any{
			O(
				"lineId", "1", "directionId", "0", "destination", "Anada",
				"departureTime", "12:34", "scheduledTime", "12:34", "minutesAway", 4.0,
				"isRealTime", true, "isRegulating", true, "vehicleId", "2685",
			),
			O(
				"lineId", "1", "directionId", "0", "destination", "Anada",
				"departureTime", "12:38", "scheduledTime", "12:35", "minutesAway", 8.0,
				"delayMins", 3.0, "isRealTime", true, "isRegulating", true, "vehicleId", "2686",
			),
		}
		seedSiriStopCache(w, "A1", "1", nowF, originDeps)
		seedSiriStopCache(w, "A2", "1", nowF, []any{})
		w.siri.soap = func(action, body string) (int, string, error) {
			return 200, makeVehicleMonitoringXML(), nil
		}

		w.mu.Lock()
		got := w.tracker.getStopDepartures("A2", "1", "0", O("skipCache", true))
		w.mu.Unlock()

		deps, _ := got.Get("departures").([]any)
		var projOnTime, projDelayed *Obj
		for _, raw := range deps {
			d := raw.(*Obj)
			switch d.Str("vehicleId") {
			case "2685":
				projOnTime = d
			case "2686":
				projDelayed = d
			}
		}
		if projOnTime == nil || projDelayed == nil {
			t.Fatalf("expected both origin departures projected to A2, got %s", toJSON(deps))
		}
		if !truthy(projOnTime.Get("isOriginRegulating")) || projOnTime.Str("originTerminalName") != "A Start" {
			t.Fatalf("projOnTime missing origin regulation metadata: %s", toJSON(projOnTime))
		}
		if projOnTime.Str("destination") != "Anada" {
			t.Fatalf("projOnTime destination = %q, want fallback route name \"Anada\"", projOnTime.Str("destination"))
		}
		if projOnTime.Str("delayStatus") != "regulating" {
			t.Fatalf("projOnTime delayStatus = %q, want regulating", projOnTime.Str("delayStatus"))
		}
		if projDelayed.Num("delayMins") != 3 || projDelayed.Str("delayBadgeText") != "+3 min retard" {
			t.Fatalf("projDelayed delayMins=%v badge=%q, want 3 / +3 min retard", projDelayed.Get("delayMins"), projDelayed.Str("delayBadgeText"))
		}
	})
}

func TestGetStopDeparturesCacheEviction(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	nowF := float64(baseMs)
	w, _, _ := newSyntheticLine1World(t, baseMs, []string{"12:40"}, []string{}, 20*60, 20*60, 0.01)

	// Seed 10 expired entries (> 60s old) and 258 fresh entries (> 256 cap).
	for i := 0; i < 10; i++ {
		w.tracker.stopDeparturesMemoryCache.Set(fmt.Sprintf("expired_%d", i), &stopDepCacheEntry{
			timestamp: nowF - 70000,
			data:      O("departures", []any{}),
		})
	}
	for i := 0; i < 258; i++ {
		w.tracker.stopDeparturesMemoryCache.Set(fmt.Sprintf("fresh_%03d", i), &stopDepCacheEntry{
			timestamp: nowF - 1000,
			data:      O("departures", []any{}),
		})
	}

	w.mu.Lock()
	got := w.tracker.getStopDepartures("A1", "1", "0", O("skipSiri", true, "skipCache", true))
	w.mu.Unlock()
	if got == nil {
		t.Fatal("expected non-nil board")
	}

	// All expired entries must be evicted and total cache length capped at 256.
	for i := 0; i < 10; i++ {
		if w.tracker.stopDeparturesMemoryCache.Has(fmt.Sprintf("expired_%d", i)) {
			t.Fatalf("expected expired_%d to be evicted", i)
		}
	}
	if gotLen := w.tracker.stopDeparturesMemoryCache.Len(); gotLen != 256 {
		t.Fatalf("stopDeparturesMemoryCache len = %d, want 256", gotLen)
	}
	// Oldest fresh entries (fresh_000, fresh_001, fresh_002) should have been evicted to fit the new entry.
	if w.tracker.stopDeparturesMemoryCache.Has("fresh_000") || w.tracker.stopDeparturesMemoryCache.Has("fresh_001") {
		t.Fatal("expected oldest fresh entries to be evicted past 256 cap")
	}
}

func TestApplyOriginRegulationClampingAndBadges(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	nowSecFn := func() float64 { return 12*3600 + 30*60 }

	cases := []struct {
		name           string
		deps           []string
		dep            *Obj
		wantDelay      float64
		wantDepTime    string
		wantStatus     string
		wantBadge      string
		wantStatusText string
		wantCompSubstr string
	}{
		{
			name: "early departure with negative delayMinutes is clamped to 0 and aimed time",
			deps: []string{"12:35"},
			dep: O(
				"lineId", "1", "departureTime", "12:42", "scheduledTime", "12:45",
				"delayMinutes", -3.0, "delayMins", -3.0, "delayStatus", "early",
				"lat", 41.5400, "lon", 2.4401, "speedKmh", 0.0,
			),
			wantDelay:      0,
			wantDepTime:    "12:45",
			wantStatus:     "regulating",
			wantBadge:      "⏱️ Regulant a A Start",
			wantStatusText: "⏱️ Regulant a A Start (sortida: 12:35)",
			wantCompSubstr: "Horari teòric: 12:45 • Regulant a A Start (sortida: 12:35)",
		},
		{
			name: "delayed regulating departure gets delayed status and badge",
			deps: []string{"12:35"},
			dep: O(
				"lineId", "1", "departureTime", "12:49", "scheduledTime", "12:45",
				"delayMins", 4.0, "lat", 41.5400, "lon", 2.4401, "speedKmh", 0.0,
			),
			wantDelay:      4,
			wantDepTime:    "12:49",
			wantStatus:     "delayed",
			wantBadge:      "+4 min retard",
			wantStatusText: "⏱️ Regulant a A Start (sortida: 12:35)",
			wantCompSubstr: "Horari teòric: 12:45 • Regulant a A Start (sortida: 12:35)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, routes, _ := newSyntheticLine1World(t, baseMs, tc.deps, []string{}, 20*60, 20*60, 0.01)
			w.tracker.applyOriginRegulation(tc.dep, routes[0], "A2", "weekday", baseMs, false, "", nowSecFn)

			if !truthy(tc.dep.Get("isRegulating")) || !truthy(tc.dep.Get("isOriginRegulating")) {
				t.Fatalf("expected isRegulating and isOriginRegulating true, got %s", toJSON(tc.dep))
			}
			if tc.dep.Num("delayMins") != tc.wantDelay {
				t.Fatalf("delayMins = %v, want %v", tc.dep.Get("delayMins"), tc.wantDelay)
			}
			if tc.dep.Str("departureTime") != tc.wantDepTime {
				t.Fatalf("departureTime = %q, want %q", tc.dep.Str("departureTime"), tc.wantDepTime)
			}
			if tc.dep.Str("delayStatus") != tc.wantStatus {
				t.Fatalf("delayStatus = %q, want %q", tc.dep.Str("delayStatus"), tc.wantStatus)
			}
			if tc.dep.Str("delayBadgeText") != tc.wantBadge {
				t.Fatalf("delayBadgeText = %q, want %q", tc.dep.Str("delayBadgeText"), tc.wantBadge)
			}
			if tc.dep.Str("statusText") != tc.wantStatusText {
				t.Fatalf("statusText = %q, want %q", tc.dep.Str("statusText"), tc.wantStatusText)
			}
			if tc.dep.Str("comparisonText") != tc.wantCompSubstr {
				t.Fatalf("comparisonText = %q, want %q", tc.dep.Str("comparisonText"), tc.wantCompSubstr)
			}
		})
	}
}

func TestGetTargetStopETAFallbacksAndNightStatus(t *testing.T) {
	// 1. Empty line fallback to "1", out-of-range direction fallback to routes[0],
	//    unknown stop fallback to routeStops[0], and dateObj/targetDate parsing.
	t.Run("fallbacks and date parsing", func(t *testing.T) {
		dayMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
		w, _, _ := newSyntheticLine1World(t, dayMs, []string{"12:40"}, []string{"12:45"}, 20*60, 20*60, 0.01)
		// Add an extra stop to allStopsMap that is not on route 0 to test unknown-to-route fallback.
		w.tracker.allStopsMap.Set("EXTRA1", makeSyntheticStop("EXTRA1", "Parada Extra", 41.545, 2.455, "1"))

		w.mu.Lock()
		defer w.mu.Unlock()

		// Empty lineID -> "1", out-of-range direction "9" -> routes[0], unknown stop "UNKNOWN" -> routeStops[0] ("A1").
		res := w.tracker.getTargetStopETA("", "UNKNOWN", "9", O("skipSiri", true, "skipCache", true, "dateObj", JSDate{float64(dayMs)}))
		if res == nil {
			t.Fatal("expected non-nil ETA response")
		}
		if res.ObjAt("line").Str("id") != "1" {
			t.Fatalf("line.id = %q, want \"1\"", res.ObjAt("line").Str("id"))
		}
		if res.ObjAt("targetStop").Str("id") != "A1" {
			t.Fatalf("targetStop.id = %q, want \"A1\"", res.ObjAt("targetStop").Str("id"))
		}

		// Stop present in allStopsMap but not in routeStops -> resolves via t.stopObj("EXTRA1").
		resExtra := w.tracker.getTargetStopETA("1", "EXTRA1", "0", O("skipSiri", true, "skipCache", true, "targetDate", "2026-02-18T11:30:00Z"))
		if resExtra == nil || resExtra.ObjAt("targetStop").Str("id") != "EXTRA1" {
			t.Fatalf("expected targetStop EXTRA1, got %s", toJSON(resExtra))
		}

		// Invalid targetDate -> returns nil.
		if invalid := w.tracker.getTargetStopETA("1", "A1", "0", O("skipSiri", true, "skipCache", true, "targetDate", "invalid-date")); invalid != nil {
			t.Fatalf("expected nil for invalid targetDate, got %s", toJSON(invalid))
		}

		// Line with no routes and unknown stop -> returns targetStop: nil.
		emptyRes := w.tracker.getTargetStopETA("99", "NOPE", "0", O("skipSiri", true))
		if emptyRes == nil || emptyRes.Get("targetStop") != nil {
			t.Fatalf("expected targetStop: nil for empty routes, got %s", toJSON(emptyRes))
		}
	})

	// 2. Tomorrow travel-time offset calculation + out-of-hours night period status.
	t.Run("tomorrow travel offset and night out-of-hours status", func(t *testing.T) {
		nightMs := localTimeToUtcDate(2026, 2, 18, 23, 30, 0)
		w, _, _ := newSyntheticLine1World(t, nightMs, []string{"06:00", "06:30"}, []string{}, 20*60, 20*60, 0.01)

		// Install DayStopTravelSec for stop A2 (600s = 10 min offset) so tomorrow's first
		// service at A2 computes FirstTrip ("06:00") + 10 min = "06:10".
		scheduleMu.Lock()
		dir0 := seasonGrids["winter"].lines["1"].Directions["0"]
		dir0.DayStopTravelSec = map[string]*Obj{
			"weekday":  O("A2", 600.0),
			"saturday": O("A2", 600.0),
			"sunday":   O("A2", 600.0),
		}
		scheduleMu.Unlock()

		w.mu.Lock()
		// maxMorningCount=0 ensures no tomorrow morning entries appear in upcomingDepartures at 23:30,
		// exercising the out-of-hours night status branch.
		res := w.tracker.getTargetStopETA("1", "A2", "0", O(
			"skipSiri", true,
			"skipCache", true,
			"maxMorningCount", 0.0,
			"minCountBeforeMorning", 0.0,
			"dateObj", JSDate{float64(nightMs)},
		))
		w.mu.Unlock()

		if res == nil {
			t.Fatal("expected non-nil night ETA response")
		}
		ss := res.ObjAt("serviceStatus")
		if ss.Str("period") != "night" {
			t.Fatalf("serviceStatus.period = %q, want \"night\"", ss.Str("period"))
		}
		if truthy(ss.Get("isOperating")) {
			t.Fatalf("serviceStatus.isOperating = true, want false")
		}
		if ss.Str("firstServiceTomorrow") != "06:10" {
			t.Fatalf("serviceStatus.firstServiceTomorrow = %q, want \"06:10\"", ss.Str("firstServiceTomorrow"))
		}
		wantText := "Servei fora d'horari • Represa demà a les 06:10"
		if ss.Str("statusText") != wantText {
			t.Fatalf("serviceStatus.statusText = %q, want %q", ss.Str("statusText"), wantText)
		}
	})
}

func TestEstimateArrivalsForStopExtrapolatesFromObservedAt(t *testing.T) {
	freezeTestClock(t, 1780480800000) // 2026-06-03 12:00:00 Europe/Madrid
	ensureTestSchedules(t)
	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	now := float64(nowMs())

	// ~4 km straight west-to-east route at lat 41.5400.
	routeCoords := []any{
		O("Latitude", 41.5400, "Longitude", 2.4400),
		O("Latitude", 41.5400, "Longitude", 2.4560),
		O("Latitude", 41.5400, "Longitude", 2.4720),
		O("Latitude", 41.5400, "Longitude", 2.4880),
	}
	routeStops := []any{
		O("id", "10", "name", "Origin", "latitude", 41.5400, "longitude", 2.4400),
		O("id", "11", "name", "Mid", "latitude", 41.5400, "longitude", 2.4640),
		O("id", "12", "name", "Target", "latitude", 41.5400, "longitude", 2.4880),
	}
	route := O("id", "0", "name", "Anada", "coords", routeCoords, "stops", routeStops)
	tr.routesByID["1"] = []*Obj{route}
	tr.linesData = []*Obj{O("id", "1", "name", "L1")}
	tr.allStopsMap.Set("12", O("id", "12", "name", "Target", "lat", 41.5400, "lon", 2.4880, "lineas", []any{O("id", "1", "name", "L1")}))

	// Both vehicles sit at the same coordinates with a fresh poll timestamp=now,
	// but V_OLD_OBS has a 180s-old observedAt while V_FRESH has observedAt=now.
	vFresh := O(
		"id", "V_FRESH",
		"vehicleId", "V_FRESH",
		"lineId", "1",
		"direction", "0",
		"lat", 41.5400,
		"lon", 2.4420,
		"bearing", 90.0,
		"speedKmh", 36.0,
		"freshness", O("source", "live", "fetchedAt", now, "observedAt", now),
		"observedAt", now,
		"timestamp", now,
	)
	vOldObs := O(
		"id", "V_OLD_OBS",
		"vehicleId", "V_OLD_OBS",
		"lineId", "1",
		"direction", "0",
		"lat", 41.5400,
		"lon", 2.4420,
		"bearing", 90.0,
		"speedKmh", 36.0,
		"freshness", O("source", "live", "fetchedAt", now, "observedAt", now-180000),
		"observedAt", now-180000,
		"timestamp", now,
	)
	vehSlice := []any{vFresh, vOldObs}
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

	mins := map[string]float64{}
	for _, x := range est {
		o := x.(*Obj)
		mins[o.Str("vehicleId")] = o.Num("minutesAway")
	}
	if _, ok := mins["V_FRESH"]; !ok {
		t.Fatalf("missing V_FRESH in estimates: %v", mins)
	}
	if _, ok := mins["V_OLD_OBS"]; !ok {
		t.Fatalf("missing V_OLD_OBS in estimates: %v", mins)
	}
	// At 36 km/h (10 m/s), 180s extrapolation advances 1800 m along the route -> ~3 min earlier ETA.
	if !(mins["V_OLD_OBS"] < mins["V_FRESH"]-1) {
		t.Fatalf("expected V_OLD_OBS minutesAway (%v) to be extrapolated earlier than V_FRESH (%v)", mins["V_OLD_OBS"], mins["V_FRESH"])
	}
}

func TestGetStopDeparturesReagesAndDropsExpiredSiriArrivals(t *testing.T) {
	baseMs := nowMs()
	nowF := float64(baseMs)
	w, _, _ := newSyntheticLine1World(t, baseMs, []string{}, []string{}, 40*60, 40*60, 0.01)

	freshArrival := O(
		"lineId", "1",
		"directionId", "0",
		"destination", "Anada",
		"departureTime", formatTimeToTimezone(baseMs+4*60*1000, true),
		"expectedIso", isoString(baseMs+4*60*1000),
		"minutesAway", 9.0, // stale value from earlier fetch
		"formattedStatus", "9 min",
		"isRealTime", true,
		"vehicleId", "2671",
	)
	expiredFallback := O(
		"lineId", "1",
		"directionId", "0",
		"destination", "Anada",
		"departureTime", formatTimeToTimezone(baseMs-4*60*1000, true),
		"expectedIso", isoString(baseMs-4*60*1000),
		"minutesAway", 2.0, // stale value from earlier fetch
		"formattedStatus", "2 min",
		"isEstimated", true,
		"isRealTime", false,
		"vehicleId", "2672",
	)
	expiredAimedOnly := O(
		"lineId", "1",
		"directionId", "0",
		"destination", "Anada",
		"departureTime", formatTimeToTimezone(baseMs-5*60*1000, true),
		"expectedIso", "",
		"aimedIso", isoString(baseMs-5*60*1000),
		"minutesAway", 1.0,
		"isEstimated", true,
		"isRealTime", false,
		"vehicleId", "2673",
	)

	seedSiriStopCache(w, "A2", "1", nowF, []any{expiredFallback, freshArrival, expiredAimedOnly})
	w.siri.soap = func(action, body string) (int, string, error) {
		return 200, makeVehicleMonitoringXML(), nil
	}

	w.mu.Lock()
	got := w.tracker.getStopDepartures("A2", "1", "0", O("skipCache", true))
	w.mu.Unlock()
	if got == nil {
		t.Fatal("expected non-nil stop departures response")
	}
	deps, _ := got.Get("departures").([]any)
	if len(deps) != 1 {
		t.Fatalf("got %d departures (%s), want 1 (expired arrivals must be dropped)", len(deps), toJSON(deps))
	}
	dep0 := deps[0].(*Obj)
	if dep0.Str("vehicleId") != "2671" {
		t.Fatalf("remaining departure vehicleId = %q, want 2671", dep0.Str("vehicleId"))
	}
	if dep0.Num("minutesAway") != 4 || dep0.Str("formattedStatus") != "4 min" {
		t.Fatalf("remaining departure not re-aged: minutesAway=%v formattedStatus=%q", dep0.Num("minutesAway"), dep0.Str("formattedStatus"))
	}
	// Cached SIRI object must remain unmutated.
	if freshArrival.Num("minutesAway") != 9 {
		t.Fatalf("cached SIRI arrival mutated in place: minutesAway=%v", freshArrival.Num("minutesAway"))
	}
}

func TestEstimateArrivalsForStopNilObservedAtElapsed(t *testing.T) {
	now := float64(nowMs())

	// 1. Nil observedAt with only fetch timestamp returns NaN (not 0).
	noObsNoLastSeen := O(
		"vehicleId", "V_NO_OBS",
		"freshness", O("source", "live", "fetchedAt", now, "observedAt", nil),
		"timestamp", now,
	)
	if elapsed := vehicleDeadReckonElapsedSec(noObsNoLastSeen, now); !math.IsNaN(elapsed) {
		t.Fatalf("vehicleDeadReckonElapsedSec with nil observedAt and no lastSeen = %v, want NaN", elapsed)
	}

	// 2. Nil observedAt with older lastSeen and current timestamp uses lastSeen instead of 0.
	noObsWithLastSeen := O(
		"vehicleId", "V_LAST_SEEN",
		"freshness", O("source", "live", "fetchedAt", now, "observedAt", nil),
		"lastSeen", now-180000,
		"timestamp", now,
	)
	if elapsed := vehicleDeadReckonElapsedSec(noObsWithLastSeen, now); elapsed < 179 || elapsed > 181 {
		t.Fatalf("vehicleDeadReckonElapsedSec with nil observedAt + lastSeen = %v, want ~180", elapsed)
	}

	// 3. End-to-end in estimateArrivalsForStop: vehicle with nil observedAt + lastSeen extrapolates forward.
	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	routeCoords := []any{
		O("Latitude", 41.5400, "Longitude", 2.4400),
		O("Latitude", 41.5400, "Longitude", 2.4640),
		O("Latitude", 41.5400, "Longitude", 2.4880),
	}
	routeStops := []any{
		O("id", "10", "name", "Origin", "latitude", 41.5400, "longitude", 2.4400),
		O("id", "11", "name", "Mid", "latitude", 41.5400, "longitude", 2.4640),
		O("id", "12", "name", "Target", "latitude", 41.5400, "longitude", 2.4880),
	}
	route := O("id", "0", "name", "Anada", "coords", routeCoords, "stops", routeStops)
	tr.routesByID["1"] = []*Obj{route}
	tr.linesData = []*Obj{O("id", "1", "name", "L1")}
	tr.allStopsMap.Set("12", O("id", "12", "name", "Target", "lat", 41.5400, "lon", 2.4880, "lineas", []any{O("id", "1", "name", "L1")}))
	vNoLastSeen := O(
		"vehicleId", "V_NO_LS",
		"lineId", "1",
		"direction", "0",
		"lat", 41.5400,
		"lon", 2.4410,
		"bearing", 90.0,
		"speedKmh", 36.0,
		"freshness", O("source", "live", "fetchedAt", now, "observedAt", nil),
		"timestamp", now,
	)
	vWithLastSeen := O(
		"vehicleId", "V_WITH_LS",
		"lineId", "1",
		"direction", "0",
		"lat", 41.5400,
		"lon", 2.4410,
		"bearing", 90.0,
		"speedKmh", 36.0,
		"freshness", O("source", "live", "fetchedAt", now, "observedAt", nil),
		"lastSeen", now-180000,
		"timestamp", now,
	)
	vehSlice := []any{vNoLastSeen, vWithLastSeen}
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
	if !ok || len(est) != 2 {
		t.Fatalf("estimateArrivalsForStop failed: ok=%v len=%d", ok, len(est))
	}
	mins := map[string]float64{}
	for _, x := range est {
		o := x.(*Obj)
		mins[o.Str("vehicleId")] = o.Num("minutesAway")
	}
	if !(mins["V_WITH_LS"] < mins["V_NO_LS"]-1) {
		t.Fatalf("expected V_WITH_LS (%v) extrapolated earlier than V_NO_LS (%v)", mins["V_WITH_LS"], mins["V_NO_LS"])
	}
}
