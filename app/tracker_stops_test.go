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

func TestDSTNextDayServiceAndMorningFirstService(t *testing.T) {
	ensureTestSchedules(t)

	// 2026-03-28 23:30 CET (Saturday night before spring-forward):
	// next day must resolve to 2026-03-29 (Sunday), not 2026-03-30 (Monday).
	satNightSpring := time.Date(2026, time.March, 28, 23, 30, 0, 0, madrid).UnixMilli()
	if got := resolveDayType(madridDateNoonMs(satNightSpring, 1)).DayType; got != "sunday" {
		t.Fatalf("2026-03-28 23:30 CET next dayType = %q, want sunday", got)
	}

	// 2026-10-25 00:30 CEST (Sunday morning of fall-back):
	// next day must resolve to 2026-10-26 (Monday / weekday), not repeat Sunday.
	sunMorningFall := time.Date(2026, time.October, 25, 0, 30, 0, 0, madrid).UnixMilli()
	if got := resolveDayType(madridDateNoonMs(sunMorningFall, 1)).DayType; got != "weekday" {
		t.Fatalf("2026-10-25 00:30 CEST next dayType = %q, want weekday", got)
	}

	// generateMorningFirstService must anchor morning trips to the exact next calendar date.
	springMorning := generateMorningFirstService([]any{"06:15"}, 0, O("referenceDate", satNightSpring, "dayOffset", 1.0))
	if len(springMorning) != 1 {
		t.Fatalf("spring generateMorningFirstService len = %d, want 1", len(springMorning))
	}
	wantSpringISO := isoString(time.Date(2026, time.March, 29, 6, 15, 0, 0, madrid).UnixMilli())
	if got := jsString(springMorning[0].Get("expectedIso")); got != wantSpringISO {
		t.Fatalf("spring morning expectedIso = %s, want %s", got, wantSpringISO)
	}
	if got := springMorning[0].Num("minutesAway"); got != 345 {
		t.Fatalf("spring morning minutesAway = %v, want 345 (5h45m across spring-forward)", got)
	}

	fallMorning := generateMorningFirstService([]any{"06:15"}, 0, O("referenceDate", sunMorningFall, "dayOffset", 1.0))
	if len(fallMorning) != 1 {
		t.Fatalf("fall generateMorningFirstService len = %d, want 1", len(fallMorning))
	}
	wantFallISO := isoString(time.Date(2026, time.October, 26, 6, 15, 0, 0, madrid).UnixMilli())
	if got := jsString(fallMorning[0].Get("expectedIso")); got != wantFallISO {
		t.Fatalf("fall morning expectedIso = %s, want %s", got, wantFallISO)
	}

	// Verify MataroTracker.getTargetStopETA selects the Sunday first departure on
	// 2026-03-28 23:30 CET and the weekday first departure on 2026-10-25 00:30 CEST.
	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	stopObj := O("id", "1016", "name", "Rodalies", "lat", 41.54, "lon", 2.44, "lineas", []any{O("id", "1", "name", "L1")})
	tr.allStopsMap.Set("1016", stopObj)
	tr.linesData = []*Obj{O("id", "1", "name", "L1", "color", "#E2001A")}
	tr.routesByID["1"] = []*Obj{O("id", "0", "id_linea", "1", "name", "Rodalies - Hospital", "stops", []any{stopObj})}
	w.siri.soap = func(action, body string) (int, string, error) {
		if action == "GetStopMonitoring" {
			return 200, `<StopMonitoringDelivery><Status>true</Status></StopMonitoringDelivery>`, nil
		}
		return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
	}

	wantSundayFirst := getDeparturesForStop("1", "0", "1016", "sunday", "")
	wantWeekdayFirst := getDeparturesForStop("1", "0", "1016", "weekday", "")
	if len(wantSundayFirst) == 0 || len(wantWeekdayFirst) == 0 || wantSundayFirst[0] == wantWeekdayFirst[0] {
		t.Fatalf("expected distinct sunday (%v) and weekday (%v) first departures for L1 stop 1016", wantSundayFirst, wantWeekdayFirst)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	statusSpring := tr.getTargetStopETA("1", "1016", "0", O("dateObj", satNightSpring, "skipCache", true, "skipSiri", true))
	if statusSpring == nil {
		t.Fatalf("getTargetStopETA returned nil on spring-forward eve")
	}
	if got := jsString(asObj(statusSpring.Get("serviceStatus")).Get("firstServiceTomorrow")); got != wantSundayFirst[0] {
		t.Fatalf("spring-forward eve firstServiceTomorrow = %q, want Sunday %q", got, wantSundayFirst[0])
	}

	statusFall := tr.getTargetStopETA("1", "1016", "0", O("dateObj", sunMorningFall, "skipCache", true, "skipSiri", true))
	if statusFall == nil {
		t.Fatalf("getTargetStopETA returned nil on fall-back morning")
	}
	if got := jsString(asObj(statusFall.Get("serviceStatus")).Get("firstServiceTomorrow")); got != wantWeekdayFirst[0] {
		t.Fatalf("fall-back morning firstServiceTomorrow = %q, want weekday %q", got, wantWeekdayFirst[0])
	}
}
