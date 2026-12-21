package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// newTestProbeServer builds a minimal Server wired with a WorkerBridge,
// ReportCache, TrackerRegistry, and routes without spawning a live worker or
// background pollers.
func newTestProbeServer(t *testing.T) *Server {
	t.Helper()
	pubDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(pubDir, "index.html"), []byte("<html><body>SPA</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := newWorld("server-test")
	reports := &ReportCache{
		w:                   w,
		reportsDir:          t.TempDir(),
		supportedHours:      []int{24, 48, 168},
		cached:              map[string]*reportEntry{},
		consecutiveFailures: map[string]int{},
	}
	reg := newTrackerRegistry(w.tracker)
	// Seed one line so catalogReady is true.
	reg.cachedLines = []any{O("id", "1", "code", "L1", "name", "Line 1")}
	reg.hasCache = true
	reg.lastCacheTime = float64(nowMs())

	b := &WorkerBridge{
		s:             w,
		reports:       reports,
		pending:       map[float64]chan dbResult{},
		pingInterval:  15 * time.Second,
		pingTimeout:   60000,
		lastHeartbeat: nil,
		workerPid:     nil,
		workerMetrics: nil,
		outbox:        newMsgQueue[serverMsg](),
	}
	s := &Server{
		w:               w,
		reports:         reports,
		bridge:          b,
		registry:        reg,
		limiter:         newAPILimiter(),
		publicDir:       pubDir,
		incidentCache:   newJSMap(),
		incidentRefresh: map[string]bool{},
		inspectCache:    newJSMap(),
		monthlyCache:    newJSMap(),
		monthlyRefresh:  map[string]bool{},
		gpsGapCache:     newJSMap(),
		operatorCache:   newJSMap(),
	}
	s.fleet = newFleetBroadcaster(s)
	b.onStatusChange(s.publishProbeSnapshot)
	s.buildRoutes()

	w.mu.Lock()
	s.publishProbeSnapshot()
	w.mu.Unlock()
	return s
}

func doProbeReq(s *Server, method, path, remoteAddr string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func decodeJSONMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("expected valid JSON body, got error %v; body=%q", err, string(body))
	}
	return m
}

func TestProbesBypassRateLimiterAndServeJSON(t *testing.T) {
	s := newTestProbeServer(t)

	// Mark worker healthy and running so /api/ready returns 200.
	s.w.mu.Lock()
	k := newWorker(func(serverMsg) {})
	s.bridge.mu.Lock()
	s.bridge.worker = k
	s.bridge.mu.Unlock()
	now := float64(nowMs())
	s.bridge.handleWorkerMessage(serverMsg{
		typ:    "PONG",
		sender: k,
		payload: O(
			"upstream", O("lastVehicleSuccessAt", now),
		),
	})
	s.w.mu.Unlock()

	paths := []string{"/api/ready", "/ready", "/api/health", "/health"}
	for _, p := range paths {
		for i := 0; i < 200; i++ {
			rec := doProbeReq(s, http.MethodGet, p, "203.0.113.5:12345")
			if rec.Code == http.StatusTooManyRequests {
				t.Fatalf("probe %s returned HTTP 429 on request #%d", p, i+1)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("probe %s returned HTTP %d on request #%d (body=%s)", p, rec.Code, i+1, rec.Body.String())
			}
			if i == 0 {
				ct := rec.Header().Get("Content-Type")
				if !strings.Contains(ct, "application/json") {
					t.Fatalf("probe %s Content-Type=%q, want application/json", p, ct)
				}
				if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
					t.Fatalf("probe %s Cache-Control=%q, want no-store", p, cc)
				}
				if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Frame-Options") != "DENY" {
					t.Fatalf("probe %s missing security headers: %+v", p, rec.Header())
				}
				m := decodeJSONMap(t, rec.Body.Bytes())
				if strings.Contains(p, "ready") {
					if m["ready"] != true || m["status"] != "ready" {
						t.Fatalf("probe %s unexpected payload: %v", p, m)
					}
				} else {
					if m["status"] != "ok" || m["agency"] != "Mataró Bus Urbà" {
						t.Fatalf("probe %s unexpected payload: %v", p, m)
					}
				}
			}
		}
	}

	// Trailing slash and HEAD should work cleanly; POST should still return 405.
	for _, p := range []string{"/ready/", "/health/", "/api/ready/", "/api/health/"} {
		rec := doProbeReq(s, http.MethodHead, p, "203.0.113.5:12345")
		if rec.Code != http.StatusOK {
			t.Fatalf("HEAD %s status=%d, want 200", p, rec.Code)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("HEAD %s returned non-empty body", p)
		}
	}
	postRec := doProbeReq(s, http.MethodPost, "/api/ready", "203.0.113.5:12345")
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/ready status=%d, want 405", postRec.Code)
	}

	// Direct apiLimiter.allow also exempts /api/ready and /ready while keeping /api/lines limited.
	lim := newAPILimiter()
	for i := 0; i < 200; i++ {
		for _, p := range paths {
			if r := lim.allow("GET", p, "198.51.100.1"); r != 0 {
				t.Fatalf("apiLimiter.allow(%s) limited with retry=%d", p, r)
			}
		}
	}
	for i := 0; i < lim.limit; i++ {
		if r := lim.allow("GET", "/api/lines", "198.51.100.1"); r != 0 {
			t.Fatalf("apiLimiter.allow(/api/lines) unexpectedly limited at %d", i)
		}
	}
	if r := lim.allow("GET", "/api/lines", "198.51.100.1"); r == 0 {
		t.Fatal("apiLimiter.allow(/api/lines) should have rate-limited after limit")
	}
}

func TestProbesDoNotBlockOnWorldOrBridgeLocks(t *testing.T) {
	s := newTestProbeServer(t)
	k := newWorker(func(serverMsg) {})

	s.w.mu.Lock()
	s.bridge.mu.Lock()
	s.bridge.worker = k
	s.bridge.mu.Unlock()
	s.bridge.handleWorkerMessage(serverMsg{typ: "WORKER_READY", sender: k})
	s.w.mu.Unlock()

	// Hold s.w.mu, s.bridge.mu, AND k.w.mu simultaneously.
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	s.bridge.mu.Lock()
	defer s.bridge.mu.Unlock()
	k.w.mu.Lock()
	defer k.w.mu.Unlock()

	done := make(chan struct{})
	var firstTs, secondTs float64
	go func() {
		defer close(done)
		for _, p := range []string{"/api/health", "/health", "/api/ready", "/ready"} {
			rec := doProbeReq(s, http.MethodGet, p, "127.0.0.1:9999")
			if rec.Code != http.StatusOK {
				t.Errorf("probe %s status=%d while locks held", p, rec.Code)
			}
			m := decodeJSONMap(t, rec.Body.Bytes())
			if p == "/api/health" {
				firstTs, _ = m["timestamp"].(float64)
			}
		}
		time.Sleep(5 * time.Millisecond)
		rec := doProbeReq(s, http.MethodGet, "/api/health", "127.0.0.1:9999")
		m := decodeJSONMap(t, rec.Body.Bytes())
		secondTs, _ = m["timestamp"].(float64)
	}()

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("probes blocked while s.w.mu, b.mu, and k.w.mu were held")
	}
	if secondTs < firstTs {
		t.Fatalf("expected fresh timestamp on subsequent probe: first=%v second=%v", firstTs, secondTs)
	}
}

func TestWedgedWorkerLatchesUntilReplacementRecovery(t *testing.T) {
	s := newTestProbeServer(t)

	// Start with an active, healthy worker.
	s.w.mu.Lock()
	w1 := newWorker(func(serverMsg) {})
	s.bridge.mu.Lock()
	s.bridge.worker = w1
	s.bridge.mu.Unlock()
	s.bridge.handleWorkerMessage(serverMsg{typ: "WORKER_READY", sender: w1})
	// Simulate worker ignoring SHUTDOWN for > 3 minutes.
	s.bridge.pendingReplacement = true
	s.bridge.pendingReplacementSince = float64(nowMs()) - 4*60*1000
	s.bridge.watchdog()
	// Cancel the scheduled restart timer so the test controls replacement deterministically.
	if s.bridge.restartTimer != nil {
		s.bridge.restartTimer.Stop()
		s.bridge.restartTimer = nil
	}
	s.w.mu.Unlock()

	// Even though watchdog cleared pendingReplacement, wedged must remain latched.
	for i := 0; i < 5; i++ {
		for _, p := range []string{"/api/health", "/health"} {
			rec := doProbeReq(s, http.MethodGet, p, "10.0.0.1:1111")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("poll #%d %s status=%d, want 503", i, p, rec.Code)
			}
			m := decodeJSONMap(t, rec.Body.Bytes())
			if m["status"] != "unhealthy" {
				t.Fatalf("poll #%d %s status field=%v, want unhealthy", i, p, m["status"])
			}
		}
		for _, p := range []string{"/api/ready", "/ready"} {
			rec := doProbeReq(s, http.MethodGet, p, "10.0.0.1:1111")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("poll #%d %s status=%d, want 503", i, p, rec.Code)
			}
			m := decodeJSONMap(t, rec.Body.Bytes())
			if m["status"] != "unhealthy" || m["ready"] != false {
				t.Fatalf("poll #%d %s payload=%v, want unhealthy/false", i, p, m)
			}
		}
	}

	// A stale PONG from the old wedged worker must NOT clear wedged.
	s.w.mu.Lock()
	w2 := newWorker(func(serverMsg) {})
	s.bridge.mu.Lock()
	s.bridge.worker = w2
	s.bridge.mu.Unlock()
	s.bridge.receivedReady = false
	s.bridge.startedAt = float64(nowMs())
	s.bridge.notifyStatusChange()
	// Running watchdog again while w2 is booting must NOT kill w2 or clear wedged.
	s.bridge.watchdog()
	s.bridge.handleWorkerMessage(serverMsg{typ: "PONG", sender: w1})
	s.w.mu.Unlock()

	if rec := doProbeReq(s, http.MethodGet, "/api/health", "10.0.0.1:1111"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("stale PONG from old worker cleared wedged state: status=%d", rec.Code)
	}
	if !s.bridge.isRunning() {
		t.Fatal("watchdog killed replacement worker while wedged was latched")
	}

	// Replacement worker reports WORKER_READY -> clears wedged and recovers.
	s.w.mu.Lock()
	s.bridge.handleWorkerMessage(serverMsg{typ: "WORKER_READY", sender: w2})
	s.w.mu.Unlock()

	recH := doProbeReq(s, http.MethodGet, "/api/health", "10.0.0.1:1111")
	if recH.Code != http.StatusOK {
		t.Fatalf("after WORKER_READY, /api/health status=%d, want 200", recH.Code)
	}
	if m := decodeJSONMap(t, recH.Body.Bytes()); m["status"] != "ok" {
		t.Fatalf("after WORKER_READY, /api/health status=%v, want ok", m["status"])
	}

	// Also verify PONG alone clears a latched wedged state.
	s.w.mu.Lock()
	s.bridge.wedged = true
	s.bridge.isHealthy = false
	s.bridge.notifyStatusChange()
	s.w.mu.Unlock()
	if rec := doProbeReq(s, http.MethodGet, "/api/health", "10.0.0.1:1111"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 while wedged, got %d", rec.Code)
	}
	s.w.mu.Lock()
	s.bridge.handleWorkerMessage(serverMsg{typ: "PONG", sender: w2})
	s.w.mu.Unlock()
	if rec := doProbeReq(s, http.MethodGet, "/api/health", "10.0.0.1:1111"); rec.Code != http.StatusOK {
		t.Fatalf("after PONG recovery, /api/health status=%d, want 200", rec.Code)
	}
}

func TestReadyStatusUnhealthyAfterInitialReadiness(t *testing.T) {
	s := newTestProbeServer(t)

	// 1. Pre-startup: not yet ready -> "starting" (HTTP 503).
	rec := doProbeReq(s, http.MethodGet, "/api/ready", "10.0.0.2:1234")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("pre-startup /api/ready status=%d, want 503", rec.Code)
	}
	if m := decodeJSONMap(t, rec.Body.Bytes()); m["status"] != "starting" {
		t.Fatalf("pre-startup /api/ready status field=%v, want starting", m["status"])
	}

	// 2. Reach initial readiness -> "ready" (HTTP 200).
	s.w.mu.Lock()
	k := newWorker(func(serverMsg) {})
	s.bridge.mu.Lock()
	s.bridge.worker = k
	s.bridge.mu.Unlock()
	now := float64(nowMs())
	s.bridge.handleWorkerMessage(serverMsg{typ: "WORKER_READY", sender: k})
	s.bridge.handleWorkerMessage(serverMsg{
		typ:     "PONG",
		sender:  k,
		payload: O("upstream", O("lastVehicleSuccessAt", now)),
	})
	s.w.mu.Unlock()

	rec = doProbeReq(s, http.MethodGet, "/ready", "10.0.0.2:1234")
	if rec.Code != http.StatusOK {
		t.Fatalf("ready /ready status=%d, want 200", rec.Code)
	}
	if m := decodeJSONMap(t, rec.Body.Bytes()); m["status"] != "ready" || m["ready"] != true {
		t.Fatalf("ready /ready payload=%v", m)
	}

	// 3. Worker exits after initial readiness -> "unhealthy" (HTTP 503), NOT "starting".
	s.w.mu.Lock()
	s.bridge.handleWorkerExit(k)
	if s.bridge.restartTimer != nil {
		s.bridge.restartTimer.Stop()
		s.bridge.restartTimer = nil
	}
	s.w.mu.Unlock()

	for _, p := range []string{"/api/ready", "/ready"} {
		rec = doProbeReq(s, http.MethodGet, p, "10.0.0.2:1234")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("post-exit %s status=%d, want 503", p, rec.Code)
		}
		if m := decodeJSONMap(t, rec.Body.Bytes()); m["status"] != "unhealthy" || m["ready"] != false {
			t.Fatalf("post-exit %s payload=%v, want status=unhealthy ready=false", p, m)
		}
	}

	// 4. Shutdown -> "stopping" (HTTP 503).
	s.w.mu.Lock()
	s.shuttingDown = true
	s.publishProbeSnapshot()
	s.w.mu.Unlock()

	rec = doProbeReq(s, http.MethodGet, "/api/ready", "10.0.0.2:1234")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("shutdown /api/ready status=%d, want 503", rec.Code)
	}
	if m := decodeJSONMap(t, rec.Body.Bytes()); m["status"] != "stopping" {
		t.Fatalf("shutdown /api/ready status field=%v, want stopping", m["status"])
	}
}

func TestWorkerControlMessagesBypassDBSemaphoreAndWriteMu(t *testing.T) {
	dir := t.TempDir()
	h := &HistoryDB{
		dbPath:                 filepath.Join(dir, "worker_ctrl.db"),
		snapshotRetentionHours: 6,
		delayRetentionDays:     30,
	}
	if !h.init() {
		t.Fatal("HistoryDB init failed")
	}
	t.Cleanup(func() { h.close() })

	pongCh := make(chan serverMsg, 16)
	k := newWorker(func(m serverMsg) {
		if m.typ == "PONG" {
			pongCh <- m
		}
	})
	k.db = h
	k.daemon.db = h
	k.w.fr.enablePersistence(h)
	k.reports.setDatabase(h)
	k.reports.reportsDir = t.TempDir()
	k.registry.isInitialized = true

	go k.dispatch()
	t.Cleanup(func() { k.exit() })

	// Part A: Saturate the 32-slot DB semaphore with 40 DB_REQUESTs, then send PING.
	for i := 1; i <= 40; i++ {
		k.inbox.push(workerMsg{
			typ:       "DB_REQUEST",
			requestID: float64(i),
			op:        "getJournalismReport",
			args:      O("hours", 24.0),
		})
	}
	t0 := time.Now()
	k.inbox.push(workerMsg{typ: "PING"})
	select {
	case <-pongCh:
		if lat := time.Since(t0); lat > 500*time.Millisecond {
			t.Fatalf("PING under 40 DB_REQUEST burst took %v (> 500ms)", lat)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PING timed out under 40 DB_REQUEST burst")
	}

	// Part B: Hold h.writeMu (simulating pruneOldRecords/checkpointTruncate) while
	// IngestionDaemon performs recordStopVisit, recordGpsGap, recordVehicleSnapshot,
	// and recordDelayLog. PING must still complete immediately because d.w.await
	// releases k.w.mu.
	h.writeMu.Lock()
	writeDone := make(chan struct{}, 2)

	now := float64(nowMs())
	// Seed an expired visit and a gap-producing bus sample.
	go func() {
		k.w.mu.Lock()
		defer k.w.mu.Unlock()
		k.daemon.openVisits.Set("2670", &openVisit{
			key:       "L1|0|StopA",
			vehicleID: "2670",
			lineCode:  "L1",
			direction: "0",
			stopName:  "StopA",
			firstTs:   now - 10*60*1000,
			lastTs:    now - 10*60*1000,
			lastDelay: 2,
			count:     1,
		})
		k.daemon.flushExpiredVisits(now)
		writeDone <- struct{}{}
	}()
	go func() {
		k.w.mu.Lock()
		defer k.w.mu.Unlock()
		// Two observations 3 minutes apart trigger recordGpsGap, plus recordDelayLog.
		k.daemon.ingestBus("1", O(
			"vehicleId", "2671",
			"direction", "0",
			"lat", 41.54,
			"lon", 2.44,
			"observedAt", now-180000,
			"toStop", "Pl. Tereses",
			"delayMins", 1.0,
			"hasDelay", true,
			"speedKmh", 20.0,
			"hasSpeed", true,
		))
		k.daemon.ingestBus("1", O(
			"vehicleId", "2671",
			"direction", "0",
			"lat", 41.541,
			"lon", 2.441,
			"observedAt", now,
			"toStop", "Parc Central",
			"delayMins", 2.0,
			"hasDelay", true,
			"speedKmh", 20.0,
			"hasSpeed", true,
		))
		writeDone <- struct{}{}
	}()

	// Give the ingestion goroutines a moment to block on h.writeMu inside d.w.await.
	time.Sleep(25 * time.Millisecond)

	t1 := time.Now()
	k.inbox.push(workerMsg{typ: "PING"})
	select {
	case <-pongCh:
		if lat := time.Since(t1); lat > 200*time.Millisecond {
			h.writeMu.Unlock()
			t.Fatalf("PING while h.writeMu held took %v (> 200ms)", lat)
		}
	case <-time.After(1 * time.Second):
		h.writeMu.Unlock()
		t.Fatal("PING blocked while h.writeMu was held by SQLite maintenance")
	}

	h.writeMu.Unlock()
	for i := 0; i < 2; i++ {
		select {
		case <-writeDone:
		case <-time.After(3 * time.Second):
			t.Fatalf("ingestion write goroutine #%d did not finish after writeMu release", i+1)
		}
	}
	row, err := h.get("SELECT COUNT(*) AS n FROM vehicle_snapshots WHERE vehicle_id = ?", "2671")
	if err != nil {
		t.Fatalf("query vehicle_snapshots: %v", err)
	}
	if snapCount := int(row.Num("n")); snapCount != 1 {
		t.Fatalf("vehicle_snapshots count for 2671 = %d, want 1", snapCount)
	}

	// Verify SHUTDOWN also bypasses semaphore and exits promptly.
	for i := 100; i < 135; i++ {
		k.inbox.push(workerMsg{
			typ:       "DB_REQUEST",
			requestID: float64(i),
			op:        "getJournalismReport",
			args:      O("hours", 24.0),
		})
	}
	k.inbox.push(workerMsg{typ: "SHUTDOWN"})
	select {
	case <-k.exited:
	case <-time.After(3 * time.Second):
		t.Fatal("SHUTDOWN did not complete promptly under DB_REQUEST saturation")
	}
}

func TestIngestionDaemonConcurrentOpenVisitsSafety(t *testing.T) {
	dir := t.TempDir()
	h := &HistoryDB{
		dbPath:                 filepath.Join(dir, "visits_race.db"),
		snapshotRetentionHours: 6,
		delayRetentionDays:     30,
	}
	if !h.init() {
		t.Fatal("HistoryDB init failed")
	}
	t.Cleanup(func() { h.close() })

	w := newWorld("worker-race")
	d := newIngestionDaemon(w, h, nil)

	now := float64(nowMs())
	var wg sync.WaitGroup
	// Concurrent ingestBus calls on overlapping vehicles and stops + concurrent flushes.
	for g := 0; g < 4; g++ {
		g := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				w.mu.Lock()
				d.ingestBus("1", O(
					"vehicleId", "268"+itoa(g%2),
					"direction", "0",
					"lat", 41.54,
					"lon", 2.44,
					"observedAt", now+float64(i*20000+g*1000),
					"toStop", "Stop_"+itoa(i%3),
					"delayMins", float64(i%5),
					"hasDelay", true,
					"speedKmh", 20.0,
					"hasSpeed", true,
				))
				w.mu.Unlock()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			w.mu.Lock()
			d.flushExpiredVisits(now + 10*60*1000)
			w.mu.Unlock()
			time.Sleep(2 * time.Millisecond)
		}
	}()
	wg.Wait()

	w.mu.Lock()
	d.flushAllVisits()
	remaining := d.openVisits.Len()
	w.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected openVisits empty after flushAllVisits, got %d", remaining)
	}
}

func TestProbeStalenessCeilings(t *testing.T) {
	t.Run("startup grace before WORKER_READY keeps /api/health 200 and /api/ready starting", func(t *testing.T) {
		s := newTestProbeServer(t)
		now := float64(nowMs())
		// Even if the initial snapshot was published long ago, cold start before
		// hasBeenReady / first heartbeat must not trigger unhealthy.
		s.probeSnap.Store(&probeSnapshot{
			publishedAt:        now - 10*60*1000,
			heartbeatTimeoutMs: 60_000,
			workerHealthy:      false,
			workerRunning:      true,
			catalogReady:       true,
			hasBeenReady:       false,
		})

		recH := doProbeReq(s, http.MethodGet, "/api/health", "10.0.0.10:1234")
		if recH.Code != http.StatusOK {
			t.Fatalf("cold start /api/health status=%d, want 200 (body=%s)", recH.Code, recH.Body.String())
		}
		if m := decodeJSONMap(t, recH.Body.Bytes()); m["status"] != "ok" {
			t.Fatalf("cold start /api/health status field=%v, want ok", m["status"])
		}

		recR := doProbeReq(s, http.MethodGet, "/api/ready", "10.0.0.10:1234")
		if recR.Code != http.StatusServiceUnavailable {
			t.Fatalf("cold start /api/ready status=%d, want 503 (body=%s)", recR.Code, recR.Body.String())
		}
		mR := decodeJSONMap(t, recR.Body.Bytes())
		if mR["ready"] != false || mR["status"] != "starting" {
			t.Fatalf("cold start /api/ready payload=%v, want ready=false status=starting", mR)
		}
	})

	t.Run("healthy heartbeat and brief pause below ceiling stay HTTP 200", func(t *testing.T) {
		s := newTestProbeServer(t)
		now := float64(nowMs())
		// 90s age is above pingTimeout (60s) but below staleness ceiling (120s).
		s.probeSnap.Store(&probeSnapshot{
			publishedAt:         now - 90_000,
			heartbeatTimeoutMs:  60_000,
			workerHealthy:       true,
			workerRunning:       true,
			workerLastHeartbeat: now - 90_000,
			workerMetrics:       O("upstream", O("lastVehicleSuccessAt", now-5_000)),
			catalogReady:        true,
			hasBeenReady:        true,
		})

		recH := doProbeReq(s, http.MethodGet, "/api/health", "10.0.0.11:1234")
		if recH.Code != http.StatusOK {
			t.Fatalf("below-ceiling /api/health status=%d, want 200 (body=%s)", recH.Code, recH.Body.String())
		}
		if m := decodeJSONMap(t, recH.Body.Bytes()); m["status"] != "ok" {
			t.Fatalf("below-ceiling /api/health status field=%v, want ok", m["status"])
		}

		recR := doProbeReq(s, http.MethodGet, "/api/ready", "10.0.0.11:1234")
		if recR.Code != http.StatusOK {
			t.Fatalf("below-ceiling /api/ready status=%d, want 200 (body=%s)", recR.Code, recR.Body.String())
		}
		if m := decodeJSONMap(t, recR.Body.Bytes()); m["ready"] != true || m["status"] != "ready" {
			t.Fatalf("below-ceiling /api/ready payload=%v, want ready=true status=ready", m)
		}
	})

	t.Run("wedged server loop with stale workerLastHeartbeat returns 503 unhealthy while s.w.mu is held", func(t *testing.T) {
		s := newTestProbeServer(t)
		k := newWorker(func(serverMsg) {})

		s.w.mu.Lock()
		s.bridge.mu.Lock()
		s.bridge.worker = k
		s.bridge.mu.Unlock()
		s.bridge.handleWorkerMessage(serverMsg{typ: "WORKER_READY", sender: k})
		// Backdate lastHeartbeat past the 2*pingTimeout (120s) ceiling and republish,
		// then keep s.w.mu held to simulate a deadlocked server loop.
		staleAgeMs := 300_001.0
		s.bridge.lastHeartbeat = float64(nowMs()) - staleAgeMs
		s.publishProbeSnapshot()
		defer s.w.mu.Unlock()

		snap := s.probeSnap.Load()
		if snap.publishedAt <= 0 || snap.heartbeatTimeoutMs != 60_000 {
			t.Fatalf("publishProbeSnapshot did not record metadata: publishedAt=%v heartbeatTimeoutMs=%v", snap.publishedAt, snap.heartbeatTimeoutMs)
		}

		done := make(chan struct{})
		go func() {
			defer close(done)
			for _, p := range []string{"/api/health", "/health"} {
				rec := doProbeReq(s, http.MethodGet, p, "10.0.0.12:1234")
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("wedged %s status=%d, want 503 (body=%s)", p, rec.Code, rec.Body.String())
					continue
				}
				m := decodeJSONMap(t, rec.Body.Bytes())
				if m["status"] != "unhealthy" {
					t.Errorf("wedged %s status field=%v, want unhealthy", p, m["status"])
				}
				workerObj, _ := m["worker"].(map[string]any)
				hbAge, ok := workerObj["heartbeatAgeMs"].(float64)
				if !ok || hbAge < staleAgeMs-1000 {
					t.Errorf("wedged %s heartbeatAgeMs=%v, want >= %v", p, workerObj["heartbeatAgeMs"], staleAgeMs-1000)
				}
			}
			for _, p := range []string{"/api/ready", "/ready"} {
				rec := doProbeReq(s, http.MethodGet, p, "10.0.0.12:1234")
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("wedged %s status=%d, want 503 (body=%s)", p, rec.Code, rec.Body.String())
					continue
				}
				m := decodeJSONMap(t, rec.Body.Bytes())
				if m["ready"] != false || m["status"] != "unhealthy" {
					t.Errorf("wedged %s payload=%v, want ready=false status=unhealthy", p, m)
				}
			}
		}()

		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("probes blocked while s.w.mu was held")
		}
	})

	t.Run("stale snapshot publish age triggers 503 unhealthy after readiness", func(t *testing.T) {
		s := newTestProbeServer(t)
		now := float64(nowMs())
		// Snapshot publish age exceeds 2*pingTimeout (20s for 10s pingTimeout),
		// even if workerLastHeartbeat is nil or recent.
		s.probeSnap.Store(&probeSnapshot{
			publishedAt:         now - 25_000,
			heartbeatTimeoutMs:  10_000,
			workerHealthy:       true,
			workerRunning:       true,
			workerLastHeartbeat: nil,
			catalogReady:        true,
			hasBeenReady:        true,
		})

		recH := doProbeReq(s, http.MethodGet, "/api/health", "10.0.0.13:1234")
		if recH.Code != http.StatusServiceUnavailable {
			t.Fatalf("stale publish /api/health status=%d, want 503", recH.Code)
		}
		if m := decodeJSONMap(t, recH.Body.Bytes()); m["status"] != "unhealthy" {
			t.Fatalf("stale publish /api/health status field=%v, want unhealthy", m["status"])
		}

		recR := doProbeReq(s, http.MethodGet, "/api/ready", "10.0.0.13:1234")
		if recR.Code != http.StatusServiceUnavailable {
			t.Fatalf("stale publish /api/ready status=%d, want 503", recR.Code)
		}
		if m := decodeJSONMap(t, recR.Body.Bytes()); m["ready"] != false || m["status"] != "unhealthy" {
			t.Fatalf("stale publish /api/ready payload=%v, want ready=false status=unhealthy", m)
		}
	})

	t.Run("shuttingDown preserves stopping status on /api/ready even with stale timestamps", func(t *testing.T) {
		s := newTestProbeServer(t)
		now := float64(nowMs())
		s.probeSnap.Store(&probeSnapshot{
			publishedAt:         now - 5*60*1000,
			heartbeatTimeoutMs:  60_000,
			workerHealthy:       true,
			workerRunning:       true,
			workerLastHeartbeat: now - 5*60*1000,
			catalogReady:        true,
			shuttingDown:        true,
			hasBeenReady:        true,
		})

		recR := doProbeReq(s, http.MethodGet, "/api/ready", "10.0.0.14:1234")
		if recR.Code != http.StatusServiceUnavailable {
			t.Fatalf("shuttingDown /api/ready status=%d, want 503", recR.Code)
		}
		if m := decodeJSONMap(t, recR.Body.Bytes()); m["ready"] != false || m["status"] != "stopping" {
			t.Fatalf("shuttingDown /api/ready payload=%v, want ready=false status=stopping", m)
		}
	})
}

func TestProbeStartupCrashLoop(t *testing.T) {
	simulateStartupExit := func(s *Server) {
		k := newWorker(func(serverMsg) {})
		s.w.mu.Lock()
		s.bridge.mu.Lock()
		s.bridge.worker = k
		s.bridge.mu.Unlock()
		s.bridge.restartTimer = nil
		s.bridge.handleWorkerExit(k)
		s.w.mu.Unlock()
	}

	noopAfterFunc := func(_ time.Duration, _ func()) *time.Timer {
		tm := time.NewTimer(time.Hour)
		tm.Stop()
		return tm
	}

	t.Run("below-threshold startup restarts keep /api/health 200 and /api/ready starting", func(t *testing.T) {
		s := newTestProbeServer(t)
		s.bridge.afterFunc = noopAfterFunc

		for attempt := 1; attempt < int(startupCrashLoopRestartThreshold); attempt++ {
			simulateStartupExit(s)

			for _, p := range []string{"/api/health", "/health"} {
				rec := doProbeReq(s, http.MethodGet, p, "10.0.0.20:1234")
				if rec.Code != http.StatusOK {
					t.Fatalf("attempt %d %s status=%d, want 200 (body=%s)", attempt, p, rec.Code, rec.Body.String())
				}
				if m := decodeJSONMap(t, rec.Body.Bytes()); m["status"] != "ok" {
					t.Fatalf("attempt %d %s status field=%v, want ok", attempt, p, m["status"])
				}
			}
			for _, p := range []string{"/api/ready", "/ready"} {
				rec := doProbeReq(s, http.MethodGet, p, "10.0.0.20:1234")
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("attempt %d %s status=%d, want 503 (body=%s)", attempt, p, rec.Code, rec.Body.String())
				}
				m := decodeJSONMap(t, rec.Body.Bytes())
				if m["ready"] != false || m["status"] != "starting" {
					t.Fatalf("attempt %d %s payload=%v, want ready=false status=starting", attempt, p, m)
				}
			}
		}
	})

	t.Run("at-threshold startup restarts return 503 unhealthy on health and ready probes", func(t *testing.T) {
		s := newTestProbeServer(t)
		s.bridge.afterFunc = noopAfterFunc

		for attempt := 0; attempt < int(startupCrashLoopRestartThreshold); attempt++ {
			simulateStartupExit(s)
		}

		snap := s.probeSnap.Load()
		if snap.workerConsecutiveRestarts != startupCrashLoopRestartThreshold {
			t.Fatalf("workerConsecutiveRestarts=%v, want %v", snap.workerConsecutiveRestarts, startupCrashLoopRestartThreshold)
		}

		for _, p := range []string{"/api/health", "/health"} {
			rec := doProbeReq(s, http.MethodGet, p, "10.0.0.21:1234")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("crash-loop %s status=%d, want 503 (body=%s)", p, rec.Code, rec.Body.String())
			}
			if m := decodeJSONMap(t, rec.Body.Bytes()); m["status"] != "unhealthy" {
				t.Fatalf("crash-loop %s status field=%v, want unhealthy", p, m["status"])
			}
		}
		for _, p := range []string{"/api/ready", "/ready"} {
			rec := doProbeReq(s, http.MethodGet, p, "10.0.0.21:1234")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("crash-loop %s status=%d, want 503 (body=%s)", p, rec.Code, rec.Body.String())
			}
			m := decodeJSONMap(t, rec.Body.Bytes())
			if m["ready"] != false || m["status"] != "unhealthy" {
				t.Fatalf("crash-loop %s payload=%v, want ready=false status=unhealthy", p, m)
			}
		}
	})

	t.Run("WORKER_READY clears startup crash-loop state immediately", func(t *testing.T) {
		s := newTestProbeServer(t)
		s.bridge.afterFunc = noopAfterFunc

		for attempt := 0; attempt < int(startupCrashLoopRestartThreshold); attempt++ {
			simulateStartupExit(s)
		}

		recBefore := doProbeReq(s, http.MethodGet, "/api/health", "10.0.0.22:1234")
		if recBefore.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 before recovery, got %d", recBefore.Code)
		}

		// Worker starts and sends WORKER_READY; hasBeenReady flips to true even
		// while consecutiveRestarts is still at threshold before stabilityTimer fires.
		k := newWorker(func(serverMsg) {})
		s.w.mu.Lock()
		s.bridge.mu.Lock()
		s.bridge.worker = k
		s.bridge.mu.Unlock()
		s.bridge.handleWorkerMessage(serverMsg{typ: "WORKER_READY", sender: k})
		s.w.mu.Unlock()

		for _, p := range []string{"/api/health", "/health"} {
			rec := doProbeReq(s, http.MethodGet, p, "10.0.0.22:1234")
			if rec.Code != http.StatusOK {
				t.Fatalf("recovered %s status=%d, want 200 (body=%s)", p, rec.Code, rec.Body.String())
			}
			if m := decodeJSONMap(t, rec.Body.Bytes()); m["status"] != "ok" {
				t.Fatalf("recovered %s status field=%v, want ok", p, m["status"])
			}
		}
		for _, p := range []string{"/api/ready", "/ready"} {
			rec := doProbeReq(s, http.MethodGet, p, "10.0.0.22:1234")
			if rec.Code != http.StatusOK {
				t.Fatalf("recovered %s status=%d, want 200 (body=%s)", p, rec.Code, rec.Body.String())
			}
			if m := decodeJSONMap(t, rec.Body.Bytes()); m["ready"] != true {
				t.Fatalf("recovered %s payload=%v, want ready=true", p, m)
			}
		}
	})

	t.Run("shutdown during startup crash loop returns stopping instead of unhealthy", func(t *testing.T) {
		s := newTestProbeServer(t)
		now := float64(nowMs())
		s.probeSnap.Store(&probeSnapshot{
			publishedAt:               now,
			heartbeatTimeoutMs:        60_000,
			workerHealthy:             false,
			workerRunning:             false,
			workerRestarts:            startupCrashLoopRestartThreshold,
			workerConsecutiveRestarts: startupCrashLoopRestartThreshold,
			catalogReady:              true,
			shuttingDown:              true,
			hasBeenReady:              false,
		})

		if s.probeSnap.Load().isWedged(now) {
			t.Fatal("expected isWedged=false when shuttingDown during startup crash loop")
		}

		recR := doProbeReq(s, http.MethodGet, "/api/ready", "10.0.0.23:1234")
		if recR.Code != http.StatusServiceUnavailable {
			t.Fatalf("shutdown crash-loop /api/ready status=%d, want 503 (body=%s)", recR.Code, recR.Body.String())
		}
		if m := decodeJSONMap(t, recR.Body.Bytes()); m["ready"] != false || m["status"] != "stopping" {
			t.Fatalf("shutdown crash-loop /api/ready payload=%v, want ready=false status=stopping", m)
		}
	})
}
