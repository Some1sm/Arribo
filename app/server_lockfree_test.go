package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setupLockFreeFixtures(tb testing.TB, gapCount, trainCount, busCount int) func() {
	tb.Helper()
	now := time.Now()
	nowMillis := float64(now.UnixMilli())

	// 1. Populate rtLivePollers with synthetic trains + active alerts.
	prevPollers := rtLivePollers.Load()
	renfeVehs := make([]rtVehicle, trainCount)
	for i := 0; i < trainCount; i++ {
		renfeVehs[i] = rtVehicle{
			AgencyID:               "renfe_rodalies",
			Mode:                   "rail",
			VehicleID:              fmt.Sprintf("T%04d", i),
			Label:                  fmt.Sprintf("R1-%04d", i),
			TripID:                 fmt.Sprintf("trip-%04d", i),
			RouteID:                "R1",
			LineCode:               "R1",
			StopID:                 "79600",
			StopName:               "Mataró",
			CurrentStatus:          "IN_TRANSIT_TO",
			Lat:                    41.53 + float64(i%50)*0.001,
			Lon:                    2.44 + float64(i%50)*0.001,
			ObservedAt:             now.Unix() - 15,
			DelaySec:               i32(int32((i % 7) * 30)),
			HasDelayFromTripUpdate: true,
		}
	}
	renfePoller := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies"}}
	renfePoller.snap.Store(&rtSnapshot{
		AgencyID:      "renfe_rodalies",
		FetchedAt:     now.Add(-5 * time.Second),
		FeedTimestamp: uint64(now.Unix() - 10),
		Vehicles:      renfeVehs,
	})
	fgcPoller := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	fgcPoller.snap.Store(&rtSnapshot{
		AgencyID:      "fgc",
		FetchedAt:     now.Add(-5 * time.Second),
		FeedTimestamp: uint64(now.Unix() - 10),
		Vehicles: []rtVehicle{{
			AgencyID:               "fgc",
			Mode:                   "rail",
			VehicleID:              "FGC1",
			Label:                  "L6-1",
			TripID:                 "long",
			LineCode:               "L6",
			StopID:                 "B",
			StopName:               "Gràcia",
			Lat:                    41.39,
			Lon:                    2.15,
			ObservedAt:             now.Unix() - 10,
			DelaySec:               i32(60),
			HasDelayFromTripUpdate: true,
		}},
	})
	alerts := make([]railAlert, 40)
	for i := range alerts {
		alerts[i] = railAlert{
			ID:          fmt.Sprintf("fgc-alert-%d", i),
			AgencyID:    "fgc",
			Header:      fmt.Sprintf("Service notice %d on L6", i),
			Description: "Minor operational adjustment between Sarrià and Pl. Catalunya.",
			Lang:        "ca",
			Lines:       []string{"L6"},
			Stops:       []railAlertStop{{ID: "A", Name: "Sarrià"}, {ID: "B", Name: "Gràcia"}},
		}
	}
	fgcPoller.alerts.Store(&alerts)
	pollerList := []*rtPoller{renfePoller, fgcPoller}
	rtLivePollers.Store(&pollerList)

	// 2. Populate gironaFleetLive so /api/moventis aggregates a substantial bus snapshot.
	prevGirona := gironaFleetLive.Load()
	busObjs := make([]*Obj, busCount)
	for i := 0; i < busCount; i++ {
		busObjs[i] = O(
			"id", fmt.Sprintf("girona:B%04d", i),
			"agencyId", gironaAgencyID,
			"mode", "bus",
			"vehicleId", fmt.Sprintf("B%04d", i),
			"lineCode", fmt.Sprintf("L%d", (i%10)+1),
			"lat", 41.97+float64(i%40)*0.001,
			"lon", 2.82+float64(i%40)*0.001,
			"isEstimated", true,
		)
	}
	gironaFleetLive.Store(&gironaFleetSnap{at: now, vehicles: busObjs})

	// 3. Populate busGapsLive with Moventis GPS gap records for hotspot clustering.
	prevBusGaps := busGapsLive.Load()
	recs := make([]busGapRecord, gapCount)
	for i := 0; i < gapCount; i++ {
		recs[i] = busGapRecord{
			ID:          int64(i + 1),
			AgencyID:    movAgencyID,
			SignalMode:  "gps",
			VehicleID:   fmt.Sprintf("M%02d", i%15),
			LineCode:    fmt.Sprintf("C-%d", (i%5)+1),
			LostTs:      nowMillis - float64((i+1)*60_000),
			RegainedTs:  nowMillis - float64((i+1)*60_000) + 180_000,
			GapSec:      180,
			LostLat:     41.53 + float64(i%25)*0.0012,
			LostLon:     2.44 + float64((i/25)%25)*0.0012,
			RegainedLat: 41.532 + float64(i%25)*0.0012,
			RegainedLon: 2.442 + float64((i/25)%25)*0.0012,
			StopName:    fmt.Sprintf("Stop %d", i%30),
		}
	}
	busGapsLive.Store(&busGapStore{recs: recs})

	// 4. Populate rtCatalog for fgc:L6.
	prevFgcCatalog, hadFgcCatalog := rtCatalog.Load("fgc")
	stops := make([]rtLineStop, 60)
	geom := make([][2]float64, 60)
	for i := range stops {
		lat := 41.38 + float64(i)*0.0005
		lon := 2.12 + float64(i)*0.0008
		stops[i] = rtLineStop{
			ID:   fmt.Sprintf("S%02d", i),
			Name: fmt.Sprintf("Station %d", i),
			Lat:  lat,
			Lon:  lon,
		}
		geom[i] = [2]float64{lat, lon}
	}
	stops[0].ID, stops[0].Name = "A", "Sarrià"
	stops[1].ID, stops[1].Name = "B", "Gràcia"
	stops[2].ID, stops[2].Name = "C", "Pl. Catalunya"
	rtCatalog.Store("fgc", &rtCatalogOp{
		AgencyID: "fgc",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "L6", Name: "Sarrià - Pl. Catalunya", Color: "#7C7CBF", TextColor: "#FFFFFF"}},
		Profiles: map[string]*rtLineProfile{
			"L6": {
				Code: "L6",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Pl. Catalunya",
					Stops:       stops,
					Geometry:    geom,
					Trips:       10,
				}},
			},
		},
	})

	return func() {
		rtLivePollers.Store(prevPollers)
		gironaFleetLive.Store(prevGirona)
		busGapsLive.Store(prevBusGaps)
		if hadFgcCatalog {
			rtCatalog.Store("fgc", prevFgcCatalog)
		} else {
			rtCatalog.Delete("fgc")
		}
	}
}

func newLockFreeBenchServer(tb testing.TB) *Server {
	tb.Helper()
	t, ok := tb.(*testing.T)
	if ok {
		return newNetworkVehiclesTestServer(t, nil)
	}
	// Minimal server setup for *testing.B without requiring *testing.T.
	s := newTestServerForBench(tb)
	return s
}

func disableRateLimit(s *Server) {
	s.limiter.limit = 1_000_000
	s.limiter.analyticsLimit = 1_000_000
	s.limiter.mapLimit = 1_000_000
	s.limiter.geocodeLimit = 1_000_000
}

func newTestServerForBench(tb testing.TB) *Server {
	tb.Helper()
	tb.Setenv("REPORTS_DIR", tb.TempDir())
	w := newWorld("bench")
	s := &Server{
		w:               w,
		reports:         newReportCache(w),
		registry:        newTrackerRegistry(w.tracker),
		router:          newTransitRouter(w.tracker),
		limiter:         newAPILimiter(),
		incidentCache:   newJSMap(),
		incidentRefresh: map[string]bool{},
		inspectCache:    newJSMap(),
		monthlyCache:    newJSMap(),
		monthlyRefresh:  map[string]bool{},
		gpsGapCache:     newJSMap(),
		operatorCache:   newJSMap(),
	}
	s.bridge = newWorkerBridge(s.w, s.reports)
	s.fleet = newFleetBroadcaster(s)
	s.buildRoutes()
	disableRateLimit(s)
	return s
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) []byte {
	t.Helper()
	if rec.Header().Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatalf("gzip reader: %v", err)
		}
		defer zr.Close()
		b, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("gzip read: %v", err)
		}
		return b
	}
	return rec.Body.Bytes()
}

// TestLockFreeSnapshotRoutesBypassWorldLock verifies that /api/moventis and
// /api/trains execute end-to-end without acquiring s.w.mu, while preserving
// status codes, JSON payload schemas, ETag/304, X-Request-ID, and gzip.
func TestLockFreeSnapshotRoutesBypassWorldLock(t *testing.T) {
	cleanup := setupLockFreeFixtures(t, 50, 40, 40)
	defer cleanup()

	s := newNetworkVehiclesTestServer(t, nil)

	// Explicitly hold the global World lock for the entire duration of the requests.
	// If /api/moventis or /api/trains acquires s.w.mu, this test will time out and fail.
	s.w.mu.Lock()
	locked := true
	defer func() {
		if locked {
			s.w.mu.Unlock()
		}
	}()

	type routeCheck struct {
		path          string
		wantField     string
		expectETag304 bool
	}
	checks := []routeCheck{
		{path: "/api/moventis", wantField: "vehicles", expectETag304: true},
		{path: "/api/trains", wantField: "trains", expectETag304: false},
	}

	for _, tc := range checks {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func(path string) {
			done <- serveReq(s, http.MethodGet, path, map[string]string{"Accept-Encoding": "gzip"})
		}(tc.path)

		var rec *httptest.ResponseRecorder
		select {
		case rec = <-done:
		case <-time.After(1 * time.Second):
			s.w.mu.Unlock()
			locked = false
			t.Fatalf("%s blocked waiting on s.w.mu", tc.path)
		}

		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", tc.path, rec.Code)
		}
		if rec.Header().Get("X-Request-ID") == "" {
			t.Errorf("%s missing X-Request-ID header", tc.path)
		}
		etag := rec.Header().Get("ETag")
		if etag == "" {
			t.Errorf("%s missing ETag header", tc.path)
		}
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Errorf("%s Content-Encoding = %q, want gzip", tc.path, rec.Header().Get("Content-Encoding"))
		}

		raw := decodeBody(t, rec)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("%s invalid JSON: %v", tc.path, err)
		}
		if body["success"] != true {
			t.Errorf("%s success = %v, want true", tc.path, body["success"])
		}
		if _, ok := body[tc.wantField]; !ok {
			t.Errorf("%s missing expected field %q", tc.path, tc.wantField)
		}

		// Verify conditional GET (ETag -> 304 for deterministic payloads) also works without s.w.mu.
		if tc.expectETag304 {
			done304 := make(chan *httptest.ResponseRecorder, 1)
			go func(path, et string) {
				done304 <- serveReq(s, http.MethodGet, path, map[string]string{"If-None-Match": et})
			}(tc.path, etag)

			select {
			case rec304 := <-done304:
				if rec304.Code != http.StatusNotModified {
					t.Errorf("%s conditional GET status = %d, want 304", tc.path, rec304.Code)
				}
			case <-time.After(1 * time.Second):
				s.w.mu.Unlock()
				locked = false
				t.Fatalf("%s conditional GET blocked waiting on s.w.mu", tc.path)
			}
		}
	}
}

// TestGpsGapsReleasesWorldLockDuringHotspotsAndEncoding verifies that hGpsGaps
// releases s.w.mu during busGapsLive.Load().hotspots(...) and JSON encoding on
// both cache miss and cache hit, while preserving X-Cache, ETag, X-Request-ID,
// and response schema.
func TestGpsGapsReleasesWorldLockDuringHotspotsAndEncoding(t *testing.T) {
	cleanup := setupLockFreeFixtures(t, 600, 10, 10)
	defer cleanup()

	s := newNetworkVehiclesTestServer(t, nil)

	// Measure whether s.w.mu can be acquired concurrently while hGpsGaps runs
	// a heavy bus-gap clustering miss.
	var lockObservedFree atomic.Int64
	stopProbe := make(chan struct{})
	probeDone := make(chan struct{})
	go func() {
		defer close(probeDone)
		for {
			select {
			case <-stopProbe:
				return
			default:
				if s.w.mu.TryLock() {
					lockObservedFree.Add(1)
					s.w.mu.Unlock()
				}
				time.Sleep(50 * time.Microsecond)
			}
		}
	}()

	var missRec *httptest.ResponseRecorder
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		missRec = serveReq(s, http.MethodGet, "/api/analytics/gps-gaps?agency=moventis&days=7", nil)
	}()
	wg.Wait()
	close(stopProbe)
	<-probeDone

	if missRec.Code != http.StatusOK {
		t.Fatalf("gps-gaps miss status = %d, want 200; body=%s", missRec.Code, missRec.Body.String())
	}
	if got := missRec.Header().Get("X-Cache"); got != "MISS" {
		t.Errorf("gps-gaps miss X-Cache = %q, want MISS", got)
	}
	if missRec.Header().Get("X-Request-ID") == "" {
		t.Errorf("gps-gaps miss missing X-Request-ID")
	}
	if missRec.Header().Get("ETag") == "" {
		t.Errorf("gps-gaps miss missing ETag")
	}

	var missBody map[string]any
	if err := json.Unmarshal(missRec.Body.Bytes(), &missBody); err != nil {
		t.Fatalf("gps-gaps miss JSON: %v", err)
	}
	if missBody["success"] != true {
		t.Errorf("gps-gaps miss success = %v, want true", missBody["success"])
	}
	if _, ok := missBody["availableAgencies"]; !ok {
		t.Errorf("gps-gaps miss missing availableAgencies")
	}

	// Verify cache hit preserves X-Cache: HIT and identical JSON payload.
	hitRec := serveReq(s, http.MethodGet, "/api/analytics/gps-gaps?agency=moventis&days=7", nil)
	if hitRec.Code != http.StatusOK {
		t.Fatalf("gps-gaps hit status = %d, want 200", hitRec.Code)
	}
	if got := hitRec.Header().Get("X-Cache"); got != "HIT" {
		t.Errorf("gps-gaps hit X-Cache = %q, want HIT", got)
	}
	if hitRec.Body.String() != missRec.Body.String() {
		t.Errorf("gps-gaps hit body differs from miss body")
	}

	// Ensure lightweight /api/ready does not stall behind a slow gps-gaps miss.
	// Use a fresh days parameter (days=14) so it misses the cache.
	slowDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		slowDone <- serveReq(s, http.MethodGet, "/api/analytics/gps-gaps?agency=moventis&days=14", nil)
	}()
	readyRec := serveReq(s, http.MethodGet, "/api/ready", nil)
	if readyRec.Code != http.StatusOK && readyRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("/api/ready status = %d, want 200 or 503", readyRec.Code)
	}
	if rec := <-slowDone; rec.Code != http.StatusOK {
		t.Fatalf("gps-gaps days=14 status = %d, want 200", rec.Code)
	}
	if lockObservedFree.Load() == 0 {
		t.Errorf("s.w.mu was never free while hGpsGaps ran")
	}
}

// TestRailLineReleasesWorldLockDuringAlertsAndEncoding verifies that
// /api/line/:lineId for rail lines computes lineStops, railAlertsJSON, and JSON
// encoding inside s.w.await and preserves the full response schema.
func TestRailLineReleasesWorldLockDuringAlertsAndEncoding(t *testing.T) {
	cleanup := setupLockFreeFixtures(t, 20, 20, 20)
	defer cleanup()

	s := newNetworkVehiclesTestServer(t, nil)

	var lockObservedFree atomic.Int64
	stopProbe := make(chan struct{})
	probeDone := make(chan struct{})
	go func() {
		defer close(probeDone)
		for {
			select {
			case <-stopProbe:
				return
			default:
				if s.w.mu.TryLock() {
					lockObservedFree.Add(1)
					s.w.mu.Unlock()
				}
				time.Sleep(50 * time.Microsecond)
			}
		}
	}()

	var rec *httptest.ResponseRecorder
	for i := 0; i < 5; i++ {
		rec = serveReq(s, http.MethodGet, "/api/line/fgc:L6", map[string]string{"Accept-Encoding": "gzip"})
	}
	close(stopProbe)
	<-probeDone
	if lockObservedFree.Load() == 0 {
		t.Errorf("s.w.mu was never free while /api/line/fgc:L6 ran")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/line/fgc:L6 status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Errorf("/api/line/fgc:L6 missing X-Request-ID")
	}
	if rec.Header().Get("ETag") == "" {
		t.Errorf("/api/line/fgc:L6 missing ETag")
	}
	raw := decodeBody(t, rec)
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			RailAlerts []map[string]any `json:"railAlerts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("/api/line/fgc:L6 JSON: %v", err)
	}
	if !body.Success {
		t.Fatalf("/api/line/fgc:L6 success = false")
	}
	if len(body.Data.RailAlerts) != 40 {
		t.Errorf("/api/line/fgc:L6 railAlerts len = %d, want 40", len(body.Data.RailAlerts))
	}
}

// TestConcurrentSnapshotPollingDoesNotStallLightweightEndpoints exercises all
// four modified endpoints concurrently with lightweight endpoints under -race
// and verifies low P95 latency for lightweight endpoints.
func TestConcurrentSnapshotPollingDoesNotStallLightweightEndpoints(t *testing.T) {
	cleanup := setupLockFreeFixtures(t, 500, 120, 120)
	defer cleanup()

	s := newNetworkVehiclesTestServer(t, nil)
	disableRateLimit(s)

	stopHeavy := make(chan struct{})
	var heavyWg sync.WaitGroup
	heavyPaths := []string{
		"/api/moventis",
		"/api/trains",
		"/api/line/fgc:L6",
	}
	for _, path := range heavyPaths {
		path := path
		heavyWg.Add(1)
		go func() {
			defer heavyWg.Done()
			for {
				select {
				case <-stopHeavy:
					return
				default:
					rec := serveReq(s, http.MethodGet, path, nil)
					if rec.Code != http.StatusOK {
						t.Errorf("%s status = %d", path, rec.Code)
					}
				}
			}
		}()
	}
	// Also run bus-gap clustering misses continuously across varying days values.
	heavyWg.Add(1)
	go func() {
		defer heavyWg.Done()
		day := 1
		for {
			select {
			case <-stopHeavy:
				return
			default:
				p := fmt.Sprintf("/api/analytics/gps-gaps?agency=moventis&days=%d", (day%28)+1)
				day++
				rec := serveReq(s, http.MethodGet, p, nil)
				if rec.Code != http.StatusOK {
					t.Errorf("%s status = %d", p, rec.Code)
				}
			}
		}
	}()

	// Allow heavy pollers to warm up.
	time.Sleep(15 * time.Millisecond)

	const samples = 40
	lightPaths := []string{"/api/ready", "/api/lines"}
	latencies := make([]time.Duration, 0, samples*len(lightPaths))
	for i := 0; i < samples; i++ {
		for _, lp := range lightPaths {
			start := time.Now()
			rec := serveReq(s, http.MethodGet, lp, nil)
			dur := time.Since(start)
			if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s status = %d", lp, rec.Code)
			}
			latencies = append(latencies, dur)
		}
	}

	close(stopHeavy)
	heavyWg.Wait()

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p50 := latencies[len(latencies)/2]
	p95 := latencies[(len(latencies)*95)/100]
	t.Logf("lightweight endpoints under concurrent fleet polling: n=%d p50=%v p95=%v max=%v",
		len(latencies), p50, p95, latencies[len(latencies)-1])
}

func BenchmarkLightweightLatencyUnderConcurrentFleetPolling(b *testing.B) {
	cleanup := setupLockFreeFixtures(b, 800, 200, 200)
	defer cleanup()

	s := newLockFreeBenchServer(b)

	stopHeavy := make(chan struct{})
	var heavyWg sync.WaitGroup

	// Background goroutines hammering /api/moventis, /api/trains, /api/line/fgc:L6,
	// and cold /api/analytics/gps-gaps?agency=moventis.
	for _, path := range []string{"/api/moventis", "/api/trains", "/api/line/fgc:L6"} {
		path := path
		heavyWg.Add(1)
		go func() {
			defer heavyWg.Done()
			for {
				select {
				case <-stopHeavy:
					return
				default:
					_ = serveReq(s, http.MethodGet, path, nil)
				}
			}
		}()
	}
	heavyWg.Add(1)
	go func() {
		defer heavyWg.Done()
		day := 1
		for {
			select {
			case <-stopHeavy:
				return
			default:
				p := fmt.Sprintf("/api/analytics/gps-gaps?agency=moventis&days=%d", (day%28)+1)
				day++
				_ = serveReq(s, http.MethodGet, p, nil)
			}
		}
	}()

	time.Sleep(20 * time.Millisecond)

	latencies := make([]time.Duration, 0, b.N)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		lp := "/api/ready"
		if i%2 == 1 {
			lp = "/api/lines"
		}
		start := time.Now()
		rec := serveReq(s, http.MethodGet, lp, nil)
		latencies = append(latencies, time.Since(start))
		if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
			b.Fatalf("%s status = %d", lp, rec.Code)
		}
	}
	b.StopTimer()

	close(stopHeavy)
	heavyWg.Wait()

	if len(latencies) > 0 {
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p95 := latencies[(len(latencies)*95)/100]
		b.ReportMetric(float64(p95.Microseconds())/1000.0, "p95_ms")
	}
}
