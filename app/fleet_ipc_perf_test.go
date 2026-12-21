package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func seedWorkerVehiclesWithBreadcrumbs(fr *FlightRecorder, count int, now float64) {
	lines := []string{"1", "2", "3", "4", "5", "6", "7", "8"}
	for i := 0; i < count; i++ {
		lineID := lines[i%len(lines)]
		vID := fmt.Sprintf("%d", 2650+i)
		lat := 41.535 + float64(i%20)*0.001
		lon := 2.435 + float64(i%20)*0.001
		fr.ingestVehicle(O(
			"vehicleId", vID,
			"lineId", lineID,
			"lineCode", "L"+lineID,
			"direction", fmt.Sprintf("%d", i%2),
			"agency", "Mataró Bus",
			"plateNumber", fmt.Sprintf("MAT-%03d", i),
			"lat", lat,
			"lon", lon,
			"speedKmh", 24.5,
			"hasSpeed", true,
			"bearing", 90.0,
			"delayMins", 1.0,
			"hasDelay", true,
			"destination", "Pl. Tereses",
			"isRealTime", true,
			"isEstimated", false,
			"serviceableMs", 90000.0,
			"observedAt", now,
			"isTerminalLayover", false,
			"offRoute", false,
			"fromStop", "Parada A",
			"toStop", "Parada B",
			"fromSeq", 1.0,
			"toSeq", 2.0,
			"totalProgress", 0.35,
			"distanceToNextMeters", 180.0,
		))
		// Populate full 60-entry breadcrumb history on worker FlightRecorder.
		if vv, ok := fr.vehicles.Get(vID); ok {
			v := vv.(*Obj)
			hist := make([]any, 0, fr.maxMemoryBreadcrumbs)
			for b := 0; b < fr.maxMemoryBreadcrumbs; b++ {
				hist = append(hist, O(
					"lat", lat-float64(b)*0.0001,
					"lon", lon-float64(b)*0.0001,
					"speedKmh", 24.5,
					"bearing", 90.0,
					"timestamp", now-float64(60-b)*20000,
				))
			}
			v.Set("history", hist)
		}
	}
}

func setupFleetCyclePair(tb testing.TB, vehicleCount int) (*Worker, *Server, *serverMsg) {
	tb.Helper()
	var captured serverMsg
	k := newWorker(func(m serverMsg) {
		m.sender = nil
		captured = m
	})
	now := float64(nowMs())
	seedWorkerVehiclesWithBreadcrumbs(k.w.fr, vehicleCount, now)

	s := &Server{
		w:       newWorld("test-server"),
		limiter: newAPILimiter(),
	}
	s.reports = newReportCache(s.w)
	s.bridge = newWorkerBridge(s.w, s.reports)
	s.bridge.worker = k
	s.fleet = newFleetBroadcaster(s)
	s.bridge.onFleetUpdate(func(payload *Obj) {
		if payload == nil {
			return
		}
		if v, ok := payload.Get("vehicles").([]any); ok {
			s.w.tracker.syncFleetVehicles(v)
			ts := payload.Get("timestamp")
			if !truthy(ts) {
				ts = float64(nowMs())
			}
			s.fleet.broadcast(O("timestamp", ts, "vehicles", v))
		}
	})
	s.buildRoutes()
	tb.Cleanup(func() { s.fleet.shutdown() })
	return k, s, &captured
}

func runOneFleetCycle(k *Worker, s *Server, captured *serverMsg) {
	k.daemon.lastFleetEmit = 0
	k.daemon.fleetEmitPending = false
	k.daemon.emitFleetUpdate()
	captured.sender = k
	s.bridge.handleWorkerMessage(*captured)
}

func BenchmarkFullFleetCycle_50Vehicles_IdleSSE(b *testing.B) {
	k, s, captured := setupFleetCyclePair(b, 50)
	// Warm up one cycle so reusable maps are allocated.
	runOneFleetCycle(k, s, captured)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runOneFleetCycle(k, s, captured)
	}
}

func BenchmarkFullFleetCycle_150Vehicles_IdleSSE(b *testing.B) {
	k, s, captured := setupFleetCyclePair(b, 150)
	runOneFleetCycle(k, s, captured)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runOneFleetCycle(k, s, captured)
	}
}

func BenchmarkFleetBroadcasterIdle(b *testing.B) {
	k, s, captured := setupFleetCyclePair(b, 50)
	runOneFleetCycle(k, s, captured)
	snap := s.fleet.latestSnapshot

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.fleet.broadcast(snap)
	}
}

func TestIdleBroadcastZeroAllocations(t *testing.T) {
	k, s, captured := setupFleetCyclePair(t, 50)
	runOneFleetCycle(k, s, captured)
	snap := s.fleet.latestSnapshot
	if snap == nil {
		t.Fatal("expected latestSnapshot populated after fleet cycle")
	}
	if s.fleet.latest != nil {
		t.Fatalf("expected s.fleet.latest to remain nil with 0 SSE clients, got %d bytes", len(s.fleet.latest))
	}

	allocs := testing.AllocsPerRun(100, func() {
		s.fleet.broadcast(snap)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op in idle fleetBroadcaster.broadcast, got %v", allocs)
	}
	if s.fleet.latest != nil {
		t.Fatalf("expected s.fleet.latest to stay nil after idle broadcast")
	}
}

func TestFleetBroadcasterLazySerializationAndWaitingFrame(t *testing.T) {
	t.Run("client connecting before any poll receives event: waiting", func(t *testing.T) {
		s := newSSETestServer()
		srv := httptest.NewServer(s)
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/fleet/events", nil)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("GET /api/fleet/events: %v", err)
		}
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		var eventName, dataLine string
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				eventName = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") {
				dataLine = strings.TrimPrefix(line, "data: ")
				break
			}
		}
		cancel()

		if eventName != "waiting" || dataLine != "{}" {
			t.Fatalf("expected event: waiting with data: {}, got event=%q data=%q", eventName, dataLine)
		}
	})

	t.Run("client connecting after idle broadcast receives event: fleet lazily", func(t *testing.T) {
		k, s, captured := setupFleetCyclePair(t, 5)
		runOneFleetCycle(k, s, captured)

		if s.fleet.latest != nil {
			t.Fatalf("expected nil latest JSON while 0 clients connected, got %d bytes", len(s.fleet.latest))
		}
		if s.fleet.latestSnapshot == nil {
			t.Fatal("expected latestSnapshot stored after idle broadcast")
		}

		srv := httptest.NewServer(s)
		defer srv.Close()

		readFirstFrame := func() (string, string) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/fleet/events", nil)
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatalf("GET /api/fleet/events: %v", err)
			}
			defer resp.Body.Close()

			scanner := bufio.NewScanner(resp.Body)
			var eventName, dataLine string
			for scanner.Scan() {
				line := scanner.Text()
				if strings.HasPrefix(line, "event: ") {
					eventName = strings.TrimPrefix(line, "event: ")
				} else if strings.HasPrefix(line, "data: ") {
					dataLine = strings.TrimPrefix(line, "data: ")
					break
				}
			}
			cancel()
			return eventName, dataLine
		}

		event1, data1 := readFirstFrame()
		if event1 != "fleet" {
			t.Fatalf("expected event: fleet after idle broadcast, got %q", event1)
		}
		if strings.Contains(data1, `"history"`) {
			t.Fatalf("expected SSE frame to omit history, got: %s", data1)
		}
		var parsed struct {
			Vehicles []map[string]any `json:"vehicles"`
		}
		if err := json.Unmarshal([]byte(data1), &parsed); err != nil {
			t.Fatalf("unmarshal SSE data: %v", err)
		}
		if len(parsed.Vehicles) != 5 {
			t.Fatalf("expected 5 vehicles in SSE frame, got %d", len(parsed.Vehicles))
		}
		if s.fleet.latest == nil {
			t.Fatal("expected latest JSON cached after first client connected")
		}
		cachedPtr := &s.fleet.latest[0]

		// Second client should reuse cached JSON bytes without re-serializing.
		event2, data2 := readFirstFrame()
		if event2 != "fleet" || data2 != data1 {
			t.Fatalf("second client frame mismatch: event=%q data=%q", event2, data2)
		}
		if &s.fleet.latest[0] != cachedPtr {
			t.Fatal("expected second client to reuse cached latest JSON slice")
		}
	})
}

func TestFleetContractsByteForByteAndTrailGateway(t *testing.T) {
	k, s, captured := setupFleetCyclePair(t, 3)

	// Compute legacy SSE JSON (passJSON + stripFleetHistory on worker getAllVehicles)
	// before running the optimized cycle so we can compare byte-for-byte.
	ts := float64(1700000000000)
	legacyVehicles := passJSON(k.w.fr.getAllVehicles()).([]any)
	legacySSE := string(toJSON(stripFleetHistory(O("timestamp", ts, "vehicles", legacyVehicles))))

	// Run optimized snapshot path with the same timestamp.
	newVehicles := k.w.fr.getAllVehicleSnapshots()
	newSnap := O("timestamp", ts, "vehicles", newVehicles)
	if !fleetSnapshotReadyForSSE(newSnap) {
		t.Fatal("expected snapshot from getAllVehicleSnapshots to satisfy fleetSnapshotReadyForSSE")
	}
	newSSE := string(toJSON(newSnap))
	if newSSE != legacySSE {
		t.Fatalf("SSE JSON mismatch:\n got: %s\nwant: %s", newSSE, legacySSE)
	}

	// Run full cycle into server and verify /api/fleet/live and /api/vehicles contracts.
	runOneFleetCycle(k, s, captured)

	// Worker must still retain all 60 breadcrumbs per vehicle.
	wv, ok := k.w.fr.vehicles.Get("2650")
	if !ok {
		t.Fatal("expected vehicle 2650 in worker FlightRecorder")
	}
	if hist, ok := wv.(*Obj).Get("history").([]any); !ok || len(hist) != 60 {
		t.Fatalf("expected 60 breadcrumbs intact on worker, got %d", len(hist))
	}

	// Server FlightRecorder must serve /api/vehicle/:vehicleId/trail via gateway.
	gatewayCalled := false
	s.w.fr.setHistoryGateway(func(_ context.Context, op string, args *Obj) (any, error) {
		if op == "getVehicleTrail" && jsString(args.Get("vehicleId")) == "2650" {
			gatewayCalled = true
			return k.w.fr.getVehicleTrail("2650")
		}
		return []any{}, nil
	})

	trailRec := serveReq(s, http.MethodGet, "/api/vehicle/2650/trail", nil)
	if trailRec.Code != http.StatusOK {
		t.Fatalf("GET /api/vehicle/2650/trail status=%d body=%s", trailRec.Code, trailRec.Body.String())
	}
	if !gatewayCalled {
		t.Fatal("expected /api/vehicle/2650/trail to query worker history gateway")
	}
	var trailResp struct {
		Success     bool             `json:"success"`
		VehicleID   string           `json:"vehicleId"`
		PointsCount int              `json:"pointsCount"`
		Trail       []map[string]any `json:"trail"`
	}
	if err := json.Unmarshal(trailRec.Body.Bytes(), &trailResp); err != nil {
		t.Fatalf("unmarshal trail response: %v", err)
	}
	if !trailResp.Success || trailResp.VehicleID != "2650" || trailResp.PointsCount != 60 || len(trailResp.Trail) != 60 {
		t.Fatalf("unexpected trail response: success=%v id=%q count=%d len=%d",
			trailResp.Success, trailResp.VehicleID, trailResp.PointsCount, len(trailResp.Trail))
	}

	// Verify /api/fleet/live and /api/vehicles JSON structure, key order, and coordinates.
	liveRec := serveReq(s, http.MethodGet, "/api/fleet/live", nil)
	if liveRec.Code != http.StatusOK {
		t.Fatalf("GET /api/fleet/live status=%d body=%s", liveRec.Code, liveRec.Body.String())
	}
	liveBody := liveRec.Body.String()
	if !strings.HasPrefix(liveBody, `{"success":true,"count":3,"timestamp":`) {
		t.Fatalf("unexpected /api/fleet/live key order: %s", liveBody)
	}
	if strings.Contains(liveBody, `"history"`) {
		t.Fatalf("unexpected history in /api/fleet/live: %s", liveBody)
	}
	if !strings.Contains(liveBody, `"latitude":41.535`) || !strings.Contains(liveBody, `"longitude":2.435`) {
		t.Fatalf("missing compatibility coords in /api/fleet/live: %s", liveBody)
	}

	vehRec := serveReq(s, http.MethodGet, "/api/vehicles?line=L1", nil)
	if vehRec.Code != http.StatusOK {
		t.Fatalf("GET /api/vehicles?line=L1 status=%d body=%s", vehRec.Code, vehRec.Body.String())
	}
	vehBody := vehRec.Body.String()
	if !strings.HasPrefix(vehBody, `{"success":true,"count":1,"timestamp":`) {
		t.Fatalf("unexpected /api/vehicles?line=L1 key order: %s", vehBody)
	}
	if strings.Contains(vehBody, `"history"`) {
		t.Fatalf("unexpected history in /api/vehicles: %s", vehBody)
	}
}

func TestSyncFleetFromWorkerPreservesFallbackFieldsAndImmutability(t *testing.T) {
	w := newWorld("test")
	fr := w.fr
	now := float64(nowMs())

	// Seed server FlightRecorder with an existing vehicle containing fallback fields.
	fr.syncFleetFromWorker([]any{
		O(
			"vehicleId", "2670",
			"lineId", "1",
			"lineCode", "L1",
			"direction", "1",
			"lat", 41.54,
			"lon", 2.44,
			"observedAt", now,
			"extrapolatedMs", 12000.0,
			"fromStop", "Stop A",
			"toStop", "Stop B",
			"fromSeq", 3.0,
			"toSeq", 4.0,
			"totalProgress", 0.42,
			"distanceToNextMeters", 150.0,
		),
	})

	// Next worker snapshot omits stop/progress/direction fields and has extrapolatedMs=0.
	incoming := snapshotVehicleForIPC(O(
		"vehicleId", "2670",
		"lineId", "1",
		"lineCode", "L1",
		"agency", "Mataró Bus",
		"lat", 41.541,
		"lon", 2.441,
		"lastSeen", now+20000,
		"observedAt", now+20000,
		"extrapolatedMs", 0.0,
	))
	fr.syncFleetFromWorker([]any{incoming})

	gotRaw, ok := fr.vehicles.Get("2670")
	if !ok {
		t.Fatal("expected 2670 in FlightRecorder")
	}
	got := gotRaw.(*Obj)
	if got.Str("direction") != "1" ||
		got.Num("extrapolatedMs") != 12000.0 ||
		got.Str("fromStop") != "Stop A" ||
		got.Str("toStop") != "Stop B" ||
		got.Num("fromSeq") != 3.0 ||
		got.Num("toSeq") != 4.0 ||
		got.Num("totalProgress") != 0.42 ||
		got.Num("distanceToNextMeters") != 150.0 {
		t.Fatalf("fallback fields not preserved: %s", toJSON(got))
	}
	// Shared incoming snapshot must remain unmutated.
	if !incoming.IsUndef("fromStop") || !incoming.IsUndef("direction") {
		t.Fatalf("incoming snapshot was mutated: %s", toJSON(incoming))
	}

	// Verify MataroTracker.syncFleetVehicles does not mutate snapshot without lastSeen.
	noLastSeen := snapshotVehicleForIPC(O(
		"vehicleId", "2671",
		"lineId", "1",
		"lineCode", "L1",
		"agency", "Mataró Bus",
		"lat", 41.54,
		"lon", 2.44,
		"observedAt", now,
	))
	w.tracker.syncFleetVehicles([]any{noLastSeen})
	if !noLastSeen.IsUndef("lastSeen") {
		t.Fatalf("syncFleetVehicles mutated shared snapshot with lastSeen: %s", toJSON(noLastSeen))
	}
	hv, ok := w.tracker.vehicleHistory.Get("2671")
	if !ok || hv.(*Obj).Num("lastSeen") <= 0 {
		t.Fatalf("expected vehicleHistory entry with fallback lastSeen, got %v", hv)
	}
}

func TestConcurrentFleetUpdatesReadsAndSSE(t *testing.T) {
	k, s, captured := setupFleetCyclePair(t, 25)
	// Include one vehicle without direction to exercise COW in computeFleetSummary.
	now := float64(nowMs())
	k.w.fr.ingestVehicle(O(
		"vehicleId", "2699",
		"lineId", "1",
		"lineCode", "L1",
		"agency", "Mataró Bus",
		"lat", 41.54,
		"lon", 2.44,
		"observedAt", now,
		"isRealTime", true,
	))

	runOneFleetCycle(k, s, captured)

	srv := httptest.NewServer(s)
	defer srv.Close()

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// 1. Concurrent worker polls pushing FLEET_UPDATE under server world lock.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			k.w.mu.Lock()
			k.daemon.lastFleetEmit = 0
			k.daemon.fleetEmitPending = false
			var msg serverMsg
			k.out = func(m serverMsg) { msg = m }
			k.daemon.emitFleetUpdate()
			k.w.mu.Unlock()

			msg.sender = k
			s.w.mu.Lock()
			s.bridge.handleWorkerMessage(msg)
			s.w.mu.Unlock()
		}
		close(stop)
	}()

	// 2. Concurrent /api/fleet/live and /api/vehicles HTTP requests.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				resp, err := srv.Client().Get(srv.URL + "/api/fleet/live")
				if err == nil {
					resp.Body.Close()
				}
				resp2, err := srv.Client().Get(srv.URL + "/api/vehicles?line=L1")
				if err == nil {
					resp2.Body.Close()
				}
			}
		}
	}()

	// 3. Concurrent getLineVehicles + computeFleetSummary reads.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				s.w.mu.Lock()
				_ = s.w.fr.getLineVehicles("L1")
				_ = s.w.tracker.computeFleetSummary(context.Background(), "1", "both", O("skipSiri", true))
				s.w.mu.Unlock()
			}
		}
	}()

	// 4. Concurrent SSE clients connecting, reading initial frame, and disconnecting.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/fleet/events", nil)
				resp, err := srv.Client().Do(req)
				if err == nil {
					buf := make([]byte, 256)
					_, _ = resp.Body.Read(buf)
					resp.Body.Close()
				}
				cancel()
			}
		}
	}()

	wg.Wait()
}
