package main

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strings"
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

func TestWarmLineStopsCache(t *testing.T) {
	ref := time.Date(2026, 6, 3, 12, 0, 0, 0, madrid).UnixMilli()
	freezeTestClock(t, ref)
	ensureTestSchedules(t)

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	now := float64(nowMs())

	// Two directions sharing stop S2 so deduplication of stop IDs is exercised.
	r0 := O("id", "0", "id_linea", "1", "name", "Anada", "stops", []any{
		O("id", "S1", "name", "Stop 1", "latitude", 41.5400, "longitude", 2.4400),
		O("id", "S2", "name", "Stop 2", "latitude", 41.5400, "longitude", 2.4500),
	})
	r1 := O("id", "1", "id_linea", "1", "name", "Tornada", "stops", []any{
		O("id", "S2", "name", "Stop 2", "latitude", 41.5400, "longitude", 2.4500),
		O("id", "S3", "name", "Stop 3", "latitude", 41.5400, "longitude", 2.4600),
	})
	tr.routesByID["1"] = []*Obj{r0, r1}
	tr.linesData = []*Obj{O("id", "1", "name", "L1")}
	for _, id := range []string{"S1", "S2", "S3"} {
		tr.allStopsMap.Set(id, O("id", id, "name", "Stop "+id, "lat", 41.5400, "lon", 2.4400, "lineas", []any{O("id", "1", "name", "L1")}))
	}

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
	tr.warmLineStopsCache("") // empty defaults to line "1"
	w.mu.Unlock()

	for _, id := range []string{"S1", "S2", "S3"} {
		key := id + "_1_0_10_"
		if _, ok := tr.stopDeparturesMemoryCache.Get(key); !ok {
			t.Errorf("expected warmLineStopsCache to populate cache key %q", key)
		}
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
