package main

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkerGracefulShutdownSlowPoller(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "history.db")
	h := openSeededTestHistoryDB(t, dbPath, 6, 30)

	// Open an isolated railTimetables handle to verify synchronous close.
	ttPath := filepath.Join(dir, "tt.db")
	rawTT, err := sql.Open("sqlite", ttPath)
	if err != nil {
		t.Fatalf("open test timetable db: %v", err)
	}
	if err := rawTT.Ping(); err != nil {
		t.Fatalf("ping test timetable db: %v", err)
	}
	localRailTT := &railTimetables{
		open: map[string]*rtTimetable{
			"test_rail": {db: rawTT},
		},
		mod: map[string]time.Time{},
	}

	srvWorld := newWorld("server")
	reports := newReportCache(srvWorld)
	b := newWorkerBridge(srvWorld, reports)

	k := newWorker(func(m serverMsg) { b.outbox.push(m) })
	k.db = h
	k.daemon.db = h
	k.reports.setDatabase(h)
	k.railTT = localRailTT

	// Seed an open transit visit that must be flushed before DB closes.
	now := float64(nowMs())
	k.daemon.openVisits.Set("2699", &openVisit{
		key:        "L1|0|Pl. Tereses",
		vehicleID:  "2699",
		lineCode:   "L1",
		direction:  "0",
		stopName:   "Pl. Tereses",
		firstTs:    now - 30_000,
		lastTs:     now,
		lastDelay:  2.0,
		count:      3,
		isRealTime: true,
	})

	// Simulate a slow poller blocked for 6 seconds (> 3s workerPollerDaemonStopTimeout).
	unblockPoller := make(chan struct{})
	pollerStarted := make(chan struct{})
	pollerDone := make(chan struct{})
	k.stopMov = func() {
		close(pollerStarted)
		defer close(pollerDone)
		select {
		case <-time.After(6 * time.Second):
		case <-unblockPoller:
		}
	}
	t.Cleanup(func() {
		close(unblockPoller)
		select {
		case <-pollerDone:
		case <-time.After(2 * time.Second):
		}
	})

	b.mu.Lock()
	b.worker = k
	b.mu.Unlock()
	go k.dispatch()

	start := time.Now()
	srvWorld.mu.Lock()
	b.shutdown(9 * time.Second)
	srvWorld.mu.Unlock()
	elapsed := time.Since(start)

	select {
	case <-pollerStarted:
	default:
		t.Fatal("expected poller stop hook to be invoked")
	}

	// Must stop waiting on the 6s poller at 3s and finish well before the 9s bridge timeout.
	if elapsed < 2500*time.Millisecond || elapsed >= 6*time.Second {
		t.Fatalf("unexpected shutdown duration %v (expected ~3s, < 6s)", elapsed)
	}

	// k.exited must be closed.
	select {
	case <-k.exited:
	default:
		t.Fatal("expected k.exited to be closed after graceful shutdown")
	}

	// k.db and k.railTT must be closed synchronously before k.exit().
	if k.db.ensureOpen() {
		t.Fatal("expected k.db to be closed synchronously before worker exit")
	}
	localRailTT.mu.Lock()
	stillOpen := len(localRailTT.open)
	localRailTT.mu.Unlock()
	if stillOpen != 0 {
		t.Fatalf("expected k.railTT to be closed synchronously, still had %d handles", stillOpen)
	}
	if err := rawTT.Ping(); err == nil {
		t.Fatal("expected underlying rail timetable SQLite handle to be closed")
	}

	// b.consume() must have exited.
	select {
	case <-b.consumeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected b.consume() to exit after bridge shutdown")
	}

	// Reopen SQLite file and verify the open visit was flushed.
	verifyDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("reopen history db: %v", err)
	}
	defer verifyDB.Close()
	var count int
	if err := verifyDB.QueryRow("SELECT COUNT(*) FROM stop_visits WHERE vehicle_id = '2699' AND stop_name = 'Pl. Tereses'").Scan(&count); err != nil {
		t.Fatalf("query flushed stop_visits: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 flushed open visit in stop_visits, got %d", count)
	}
}

func TestWorkerShutdownBypassesSemaphoreAndDrains32DBRequests(t *testing.T) {
	tmpRoot := t.TempDir()
	dataDir := filepath.Join(tmpRoot, "src", "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir src/data: %v", err)
	}
	for _, name := range []string{"mataro_schedules.seasons.json", "mataro_schedules.json"} {
		if err := os.WriteFile(filepath.Join(dataDir, name), []byte(`{}`), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	prevRoot := appRoot
	appRoot = tmpRoot
	t.Cleanup(func() { appRoot = prevRoot })

	h := seedPoolTestDB(t, 200)

	const numReqs = 32
	startedCh := make(chan struct{}, numReqs)
	releaseReqs := make(chan struct{})
	var completedReqs atomic.Int32
	var dbClosedEarly atomic.Bool

	respCh := make(chan serverMsg, numReqs)
	k := newWorker(func(m serverMsg) {
		if m.typ == "DB_RESPONSE" {
			respCh <- m
		}
	})
	k.db = h
	k.daemon.db = h
	k.reports.setDatabase(h)
	k.registry.isInitialized = true
	k.railTT = &railTimetables{}

	// Block all 32 DB_REQUESTs inside d.w.await(...) via checkScheduleDrift's fetchPage hook.
	k.daemon.fetchPage = func(u string) (string, error) {
		startedCh <- struct{}{}
		<-releaseReqs
		// While handlers are still finishing, SQLite must still be open and readable.
		if !k.db.ensureOpen() {
			dbClosedEarly.Store(true)
		} else {
			_ = k.db.getVehicleTrail("2680", 60)
		}
		completedReqs.Add(1)
		return "", errors.New("stubbed")
	}

	shutdownAccepted := make(chan struct{})
	k.stopMov = func() {
		close(shutdownAccepted)
	}

	go k.dispatch()

	for i := 1; i <= numReqs; i++ {
		if !k.inbox.push(workerMsg{typ: "DB_REQUEST", requestID: float64(i), op: "checkScheduleDrift"}) {
			t.Fatalf("failed to enqueue DB_REQUEST %d", i)
		}
	}

	// Wait until all 32 semaphore slots are occupied simultaneously.
	for i := 0; i < numReqs; i++ {
		select {
		case <-startedCh:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for 32 DB_REQUESTs to enter flight (got %d)", i)
		}
	}

	// Send SHUTDOWN while all 32 semaphore slots are busy.
	if !k.inbox.push(workerMsg{typ: "SHUTDOWN"}) {
		t.Fatal("failed to enqueue SHUTDOWN")
	}

	// SHUTDOWN must be accepted immediately (bypassing the 32-slot sem).
	select {
	case <-shutdownAccepted:
	case <-time.After(2 * time.Second):
		close(releaseReqs)
		t.Fatal("SHUTDOWN was blocked behind the 32-slot semaphore")
	}

	// Worker must NOT exit or close DB while the 32 handlers are still in flight.
	select {
	case <-k.exited:
		close(releaseReqs)
		t.Fatal("worker exited before in-flight DB_REQUEST handlers finished")
	case <-time.After(50 * time.Millisecond):
	}
	if !k.db.ensureOpen() {
		close(releaseReqs)
		t.Fatal("SQLite DB was closed while 32 DB_REQUEST handlers were still active")
	}

	// Release all 32 handlers and verify clean drain + synchronous DB close.
	close(releaseReqs)

	select {
	case <-k.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not exit after all 32 DB_REQUEST handlers completed")
	}

	if got := completedReqs.Load(); got != numReqs {
		t.Fatalf("expected all %d DB_REQUEST handlers to finish before exit, got %d", numReqs, got)
	}
	if dbClosedEarly.Load() {
		t.Fatal("k.db was closed before an in-flight DB_REQUEST finished")
	}
	if k.db.ensureOpen() {
		t.Fatal("expected k.db to be closed after worker exited")
	}

	// All 32 DB_RESPONSE messages should have been delivered.
	for i := 0; i < numReqs; i++ {
		select {
		case <-respCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("missing DB_RESPONSE (%d/%d)", i, numReqs)
		}
	}
}

func TestIngestionDaemonStopDrainsTimersAndEmitFleetUpdate(t *testing.T) {
	w := newWorld("worker")
	d := newIngestionDaemon(w, nil, nil)

	var afterStopCalls atomic.Int32
	var stopped atomic.Bool

	// Test nil stopCh guard on emitFleetUpdate before start().
	w.mu.Lock()
	d.lastFleetEmit = float64(nowMs())
	d.emitFleetUpdate()
	w.mu.Unlock()
	if d.fleetEmitPending {
		t.Fatal("emitFleetUpdate should not arm deferred timer when stopCh is nil")
	}

	// Arm after, every, and deferred emitFleetUpdate with an active stopCh.
	w.mu.Lock()
	d.timersMu.Lock()
	d.stopping.Store(false)
	d.isRunning = true
	stop := make(chan struct{})
	d.stopCh = stop
	d.timersMu.Unlock()

	d.setIpcCallback(func(typ string, payload any) {
		if stopped.Load() {
			afterStopCalls.Add(1)
		}
	})

	everyRan := make(chan struct{}, 1)
	d.every(stop, 10*time.Millisecond, func() {
		if stopped.Load() {
			afterStopCalls.Add(1)
		}
		select {
		case everyRan <- struct{}{}:
		default:
		}
	})
	d.after(stop, 30*time.Millisecond, func() {
		if stopped.Load() {
			afterStopCalls.Add(1)
		}
	})

	// Trigger immediate emit + throttled deferred emitFleetUpdate.
	d.emitFleetUpdate()
	d.emitFleetUpdate()
	w.mu.Unlock()

	// Wait for at least one every() tick to run.
	select {
	case <-everyRan:
	case <-time.After(2 * time.Second):
		t.Fatal("expected every() callback to fire before stop")
	}

	// Stop daemon and mark stopped immediately after stop() returns.
	w.mu.Lock()
	d.stop()
	stopped.Store(true)
	w.mu.Unlock()

	// Wait past all armed timer delays (after=30ms, every=10ms, emitFleetUpdate<=500ms).
	time.Sleep(600 * time.Millisecond)

	if n := afterStopCalls.Load(); n != 0 {
		t.Fatalf("expected 0 callbacks after d.stop() returned, got %d", n)
	}

	// Verify bounded drain wait when a task ignores cancellation.
	d2 := newIngestionDaemon(newWorld("worker2"), nil, nil)
	d2.stopTimeout = 100 * time.Millisecond
	taskStarted := make(chan struct{})
	unblockTask := make(chan struct{})
	defer close(unblockTask)

	d2.w.mu.Lock()
	d2.timersMu.Lock()
	stop2 := make(chan struct{})
	d2.stopCh = stop2
	d2.isRunning = true
	d2.timersMu.Unlock()
	d2.after(stop2, 1*time.Millisecond, func() {
		d2.w.await(func() {
			close(taskStarted)
			<-unblockTask
		})
	})
	d2.w.mu.Unlock()

	<-taskStarted
	t0 := time.Now()
	d2.w.mu.Lock()
	d2.stop()
	d2.w.mu.Unlock()
	if dur := time.Since(t0); dur > 500*time.Millisecond {
		t.Fatalf("d.stop() did not bound drain wait for hung task: took %v", dur)
	}
}

func TestWorkerBridgeShutdownNilWorkerClosesOutbox(t *testing.T) {
	srvWorld := newWorld("server")
	reports := newReportCache(srvWorld)
	b := newWorkerBridge(srvWorld, reports)

	// Do not start worker: b.worker is nil.
	srvWorld.mu.Lock()
	b.shutdown(time.Second)
	srvWorld.mu.Unlock()

	if b.outbox.push(serverMsg{typ: "PONG"}) {
		t.Fatal("expected b.outbox to be closed after bridge shutdown with nil worker")
	}

	select {
	case <-b.consumeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("b.consume() goroutine did not exit when b.worker == nil")
	}
}

func TestWorkerBridgeWatchdogReplacesWedgedWorkerCleansUpOld(t *testing.T) {
	srvWorld := newWorld("server")
	reports := newReportCache(srvWorld)
	b := newWorkerBridge(srvWorld, reports)
	t.Cleanup(func() {
		srvWorld.mu.Lock()
		b.shutdown(time.Second)
		srvWorld.mu.Unlock()
	})

	old := newWorker(func(m serverMsg) { b.outbox.push(m) })
	// Arm a timer on old.daemon without hitting real external endpoints.
	old.daemon.timersMu.Lock()
	stop := make(chan struct{})
	old.daemon.stopCh = stop
	old.daemon.isRunning = true
	old.daemon.timersMu.Unlock()

	var timerRanAfterReplace atomic.Bool
	old.daemon.every(stop, 20*time.Millisecond, func() {
		if old.daemon.stopping.Load() {
			timerRanAfterReplace.Store(true)
		}
	})

	pollerStopped := make(chan struct{})
	var pollerOnce sync.Once
	old.stopMov = func() {
		pollerOnce.Do(func() { close(pollerStopped) })
	}

	b.mu.Lock()
	b.worker = old
	b.mu.Unlock()
	b.pendingReplacement = true
	b.pendingReplacementSince = float64(nowMs()) - 4*60*1000 // > 3m wedged threshold

	srvWorld.mu.Lock()
	b.watchdog()
	srvWorld.mu.Unlock()

	// Old inbox must be closed.
	if old.inbox.push(workerMsg{typ: "PING"}) {
		t.Fatal("expected wedged worker's inbox to be closed upon replacement")
	}

	// Old daemon timers must be stopped.
	if !old.daemon.stopping.Load() {
		t.Fatal("expected wedged worker's daemon to be marked stopping")
	}
	old.daemon.timersMu.Lock()
	stopChNil := old.daemon.stopCh == nil
	old.daemon.timersMu.Unlock()
	if !stopChNil {
		t.Fatal("expected wedged worker's daemon stopCh to be closed and cleared")
	}

	// Old poller stop hook must be called.
	select {
	case <-pollerStopped:
	case <-time.After(2 * time.Second):
		t.Fatal("expected wedged worker's poller stop hook to be invoked")
	}

	// Old daemon WaitGroup should drain promptly.
	wgDone := make(chan struct{})
	go func() {
		old.daemon.wg.Wait()
		close(wgDone)
	}()
	select {
	case <-wgDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected wedged worker's daemon timer goroutines to exit")
	}
	if timerRanAfterReplace.Load() {
		t.Fatal("wedged worker timer callback ran after replacement")
	}
}

func TestStartMemTrimmerStopTerminatesGoroutine(t *testing.T) {
	stop := startMemTrimmer()
	if stop == nil {
		t.Fatal("startMemTrimmer returned nil stop function")
	}

	done := make(chan struct{})
	go func() {
		stop()
		// Second call must be idempotent.
		stop()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("startMemTrimmer stop function did not terminate goroutine promptly")
	}
}

func TestServerAndWorkerShutdownFitsShared12SecondDeadline(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "history.db")
	h := openSeededTestHistoryDB(t, dbPath, 6, 30)

	ttPath := filepath.Join(dir, "tt.db")
	rawTT, err := sql.Open("sqlite", ttPath)
	if err != nil {
		t.Fatalf("open test timetable db: %v", err)
	}
	if err := rawTT.Ping(); err != nil {
		t.Fatalf("ping test timetable db: %v", err)
	}
	localRailTT := &railTimetables{
		open: map[string]*rtTimetable{
			"test_rail": {db: rawTT},
		},
		mod: map[string]time.Time{},
	}

	// Seed a pending rail visit to verify writeRailVisits() runs before db.close().
	railPoller := &rtPoller{}
	prevPollers := gtfsRtPollers
	gtfsRtPollers = []*rtPoller{railPoller}
	t.Cleanup(func() { gtfsRtPollers = prevPollers })
	nowUnix := time.Now().Unix()
	railPoller.mu.Lock()
	railPoller.pending = []railVisit{
		{
			AgencyID:      "renfe_rodalies",
			Mode:          "rail",
			TripID:        "R1-SHUTDOWN",
			StopID:        "S1",
			LineCode:      "R1",
			StopName:      "Mataró",
			ScheduledUnix: nowUnix - 120,
			ActualUnix:    nowUnix - 60,
			DelaySec:      60,
		},
	}
	railPoller.mu.Unlock()

	s := newTestServer(t, nil)
	s.fleet = newFleetBroadcaster(s)
	b := newWorkerBridge(s.w, s.reports)
	s.bridge = b

	k := newWorker(func(m serverMsg) { b.outbox.push(m) })
	k.db = h
	k.daemon.db = h
	k.reports.setDatabase(h)
	k.railTT = localRailTT

	// Seed an open Mataró bus visit to verify flushAllVisits() runs before db.close().
	now := float64(nowMs())
	k.daemon.openVisits.Set("2701", &openVisit{
		key:        "L1|0|Pl. Tereses",
		vehicleID:  "2701",
		lineCode:   "L1",
		direction:  "0",
		stopName:   "Pl. Tereses",
		firstTs:    now - 30_000,
		lastTs:     now,
		lastDelay:  1.0,
		count:      2,
		isRealTime: true,
	})

	unblockAll := make(chan struct{})
	pollerStarted := make(chan struct{})
	pollerDone := make(chan struct{})
	daemonTaskStarted := make(chan struct{})
	daemonTaskDone := make(chan struct{})
	httpReqStarted := make(chan struct{})
	httpReqDone := make(chan struct{})

	var liveFlushed, busGapsFlushed atomic.Bool
	k.stopLiveD = func() {
		if !k.db.ensureOpen() {
			t.Error("expected db open when stopLiveD runs")
		}
		liveFlushed.Store(true)
	}
	k.stopBusG = func() {
		if !k.db.ensureOpen() {
			t.Error("expected db open when stopBusG runs")
		}
		busGapsFlushed.Store(true)
	}

	// 1. Stalled poller (> 3s cap).
	k.stopMov = func() {
		close(pollerStarted)
		defer close(pollerDone)
		<-unblockAll
	}

	// 2. Slow daemon task (> 3s cap, must drain in parallel with stalled poller).
	k.w.mu.Lock()
	k.daemon.timersMu.Lock()
	stopCh := make(chan struct{})
	k.daemon.stopCh = stopCh
	k.daemon.isRunning = true
	k.daemon.timersMu.Unlock()
	k.daemon.after(stopCh, 1*time.Millisecond, func() {
		k.w.await(func() {
			close(daemonTaskStarted)
			defer close(daemonTaskDone)
			<-unblockAll
		})
	})
	k.w.mu.Unlock()
	<-daemonTaskStarted

	// 3. Blocked in-flight handler (> 2s cap).
	k.handlerWG.Add(1)
	var handlerDoneOnce sync.Once
	releaseHandler := func() {
		handlerDoneOnce.Do(func() { k.handlerWG.Done() })
	}

	// 4. Stalled HTTP request (> 3s cap).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	httpSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(httpReqStarted)
			defer close(httpReqDone)
			<-unblockAll
			w.WriteHeader(http.StatusOK)
		}),
	}
	go httpSrv.Serve(ln)

	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		resp, reqErr := http.Get("http://" + ln.Addr().String() + "/slow")
		if reqErr == nil && resp != nil {
			resp.Body.Close()
		}
	}()
	<-httpReqStarted

	t.Cleanup(func() {
		close(unblockAll)
		releaseHandler()
		<-pollerDone
		<-daemonTaskDone
		<-httpReqDone
		<-clientDone
	})

	b.mu.Lock()
	b.worker = k
	b.mu.Unlock()
	go k.dispatch()

	start := time.Now()
	s.shutdown(httpSrv, start.Add(shutdownDeadline))
	elapsed := time.Since(start)

	select {
	case <-pollerStarted:
	default:
		t.Fatal("expected poller stop hook to be invoked")
	}

	// Worst-case drains: 3s HTTP + 3s parallel poller/daemon + 2s handler = 8s.
	// Must complete well inside the shared 12-second deadline.
	if elapsed < 7*time.Second || elapsed >= 11*time.Second {
		t.Fatalf("unexpected total shutdown duration %v (expected ~8s, strictly < 11s within 12s ceiling)", elapsed)
	}

	if !liveFlushed.Load() || !busGapsFlushed.Load() {
		t.Fatalf("expected stopLiveD=%v and stopBusG=%v both invoked", liveFlushed.Load(), busGapsFlushed.Load())
	}
	select {
	case <-k.exited:
	default:
		t.Fatal("expected k.exited to be closed")
	}
	if k.db.ensureOpen() {
		t.Fatal("expected k.db to be closed synchronously before worker exit")
	}
	if err := rawTT.Ping(); err == nil {
		t.Fatal("expected rail timetable handle to be closed")
	}

	verifyDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("reopen history db: %v", err)
	}
	defer verifyDB.Close()

	var busCount, railCount int
	if err := verifyDB.QueryRow("SELECT COUNT(*) FROM stop_visits WHERE vehicle_id = '2701' AND stop_name = 'Pl. Tereses'").Scan(&busCount); err != nil {
		t.Fatalf("query flushed bus stop_visits: %v", err)
	}
	if busCount != 1 {
		t.Fatalf("expected 1 flushed bus visit, got %d", busCount)
	}
	if err := verifyDB.QueryRow("SELECT COUNT(*) FROM stop_visits WHERE vehicle_id = 'R1-SHUTDOWN' AND stop_name = 'Mataró'").Scan(&railCount); err != nil {
		t.Fatalf("query flushed rail stop_visits: %v", err)
	}
	if railCount != 1 {
		t.Fatalf("expected 1 flushed rail visit, got %d", railCount)
	}
}

func TestWorkerShutdownReservesPersistenceWindowWhenBudgetTight(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "history.db")
	h := openSeededTestHistoryDB(t, dbPath, 6, 30)

	srvWorld := newWorld("server")
	reports := newReportCache(srvWorld)
	b := newWorkerBridge(srvWorld, reports)

	k := newWorker(func(m serverMsg) { b.outbox.push(m) })
	k.db = h
	k.daemon.db = h
	k.reports.setDatabase(h)
	k.railTT = &railTimetables{open: map[string]*rtTimetable{}, mod: map[string]time.Time{}}

	now := float64(nowMs())
	k.daemon.openVisits.Set("2702", &openVisit{
		key:        "L2|0|Estació",
		vehicleID:  "2702",
		lineCode:   "L2",
		direction:  "0",
		stopName:   "Estació",
		firstTs:    now - 20_000,
		lastTs:     now,
		lastDelay:  0,
		count:      1,
		isRealTime: true,
	})

	unblock := make(chan struct{})
	pollerDone := make(chan struct{})
	k.stopMov = func() {
		defer close(pollerDone)
		<-unblock
	}
	k.handlerWG.Add(1)
	var handlerDoneOnce sync.Once
	t.Cleanup(func() {
		close(unblock)
		handlerDoneOnce.Do(func() { k.handlerWG.Done() })
		<-pollerDone
	})

	b.mu.Lock()
	b.worker = k
	b.mu.Unlock()
	go k.dispatch()

	// Give the worker only 3.5s total budget: because 3s is reserved for persistence,
	// drain stages must clamp to ~500ms total so flushes and db.close() finish well within 3.5s.
	start := time.Now()
	srvWorld.mu.Lock()
	b.shutdown(3500 * time.Millisecond)
	srvWorld.mu.Unlock()
	elapsed := time.Since(start)

	if elapsed >= 2*time.Second {
		t.Fatalf("expected tight-budget shutdown to reserve 3s persistence window and finish in ~500ms, took %v", elapsed)
	}
	if k.db.ensureOpen() {
		t.Fatal("expected k.db to be closed synchronously")
	}

	verifyDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("reopen history db: %v", err)
	}
	defer verifyDB.Close()
	var count int
	if err := verifyDB.QueryRow("SELECT COUNT(*) FROM stop_visits WHERE vehicle_id = '2702' AND stop_name = 'Estació'").Scan(&count); err != nil {
		t.Fatalf("query flushed stop_visits: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 flushed open visit under tight budget, got %d", count)
	}
}

func TestServerShutdownCancelsHTTPRequestContexts(t *testing.T) {
	t.Parallel()

	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())
	w := newWorld("server")
	s := &Server{
		w:              w,
		fleet:          &fleetBroadcaster{},
		shutdownCtx:    shutdownCtx,
		shutdownCancel: shutdownCancel,
	}

	reqStarted := make(chan struct{})
	reqCanceled := make(chan error, 1)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	httpSrv := newHTTPServer(ln.Addr().String(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(reqStarted)
		<-r.Context().Done()
		reqCanceled <- r.Context().Err()
		w.WriteHeader(http.StatusServiceUnavailable)
	}), s.shutdownContext())
	go httpSrv.Serve(ln)

	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		resp, reqErr := http.Get("http://" + ln.Addr().String() + "/inflight")
		if reqErr == nil && resp != nil {
			resp.Body.Close()
		}
	}()
	<-reqStarted

	start := time.Now()
	s.shutdown(httpSrv, start.Add(shutdownDeadline))
	elapsed := time.Since(start)

	if elapsed >= 1500*time.Millisecond {
		t.Fatalf("expected HTTP drain to finish quickly after BaseContext cancel (well below 3s cap), took %v", elapsed)
	}
	select {
	case ctxErr := <-reqCanceled:
		if !errors.Is(ctxErr, context.Canceled) {
			t.Fatalf("expected handler r.Context() to be canceled, got %v", ctxErr)
		}
	default:
		t.Fatal("expected in-flight HTTP handler to observe r.Context().Done() before shutdown returned")
	}
	<-clientDone
}

func TestServerShutdownCancelsStaleCacheRefreshers(t *testing.T) {
	t.Parallel()

	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())
	w := newWorld("server")
	var queryCalls atomic.Int32
	startedOps := make(chan string, 4)
	canceledOps := make(chan string, 4)

	s := &Server{
		w:               w,
		registry:        newTrackerRegistry(w.tracker),
		fleet:           &fleetBroadcaster{},
		shutdownCtx:     shutdownCtx,
		shutdownCancel:  shutdownCancel,
		monthlyCache:    newJSMap(),
		monthlyRefresh:  map[string]bool{},
		incidentCache:   newJSMap(),
		incidentRefresh: map[string]bool{},
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			queryCalls.Add(1)
			var err error
			w.await(func() {
				startedOps <- op
				<-ctx.Done()
				canceledOps <- op
				err = ctx.Err()
			})
			return nil, err
		},
	}

	now := float64(nowMs())
	// Seed stale (past fresh TTL, within stale TTL) entries for both caches.
	s.monthlyCache.Set("2026-11", &cachedData{
		data:      O("month", "2026-11", "summary", O("totalVisits", 10)),
		timestamp: now - monthlyFreshMs - 1000,
	})
	incKey := "ALL_168_20_5"
	s.incidentCache.Set(incKey, &cachedData{
		data:      O("incidents", []any{}, "summary", O()),
		timestamp: now - 120_000,
	})

	// 1. Trigger stale-while-revalidate refreshers before shutdown.
	w.mu.Lock()
	mReq := httptest.NewRequest(http.MethodGet, "/api/reports/monthly?month=2026-11", nil)
	mq := &xreq{r: mReq, method: http.MethodGet, url: mReq.URL.RequestURI(), pathname: "/api/reports/monthly", query: O("month", "2026-11")}
	mRes := newXres(httptest.NewRecorder(), mq)
	if err := s.hMonthly(mq, mRes); err != nil {
		w.mu.Unlock()
		t.Fatalf("hMonthly stale hit failed: %v", err)
	}
	if got := mRes.h.Get("X-Cache"); got != "STALE" {
		w.mu.Unlock()
		t.Fatalf("expected X-Cache=STALE from hMonthly, got %q", got)
	}

	_, incCache, incErr := s.cachedDelayIncidents(context.Background(), "all", 168, 20, 5)
	w.mu.Unlock()
	if incErr != nil || incCache != cacheStale {
		t.Fatalf("expected stale hit from cachedDelayIncidents, got status=%v err=%v", incCache, incErr)
	}

	// Wait for both detached refreshers to enter historyQuery.
	seenStarted := map[string]bool{}
	for len(seenStarted) < 2 {
		select {
		case op := <-startedOps:
			seenStarted[op] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for stale refreshers to start; started=%v", seenStarted)
		}
	}

	// 2. Starting shutdown must cancel both in-flight stale refreshers immediately.
	s.shutdown(nil, time.Now().Add(shutdownDeadline))

	seenCanceled := map[string]bool{}
	for len(seenCanceled) < 2 {
		select {
		case op := <-canceledOps:
			seenCanceled[op] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for stale refreshers to cancel on shutdown; canceled=%v", seenCanceled)
		}
	}

	// Wait briefly for refresh maps to clear via defer.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		s.refreshMu.Lock()
		empty := len(s.monthlyRefresh) == 0 && len(s.incidentRefresh) == 0
		s.refreshMu.Unlock()
		if empty {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// 3. After shutdown context is canceled, stale hits must still serve cached data
	// without spawning additional background historyQuery work.
	beforeCalls := queryCalls.Load()
	w.mu.Lock()
	mRes2 := newXres(httptest.NewRecorder(), mq)
	if err := s.hMonthly(mq, mRes2); err != nil {
		w.mu.Unlock()
		t.Fatalf("post-shutdown hMonthly stale hit failed: %v", err)
	}
	if got := mRes2.h.Get("X-Cache"); got != "STALE" {
		w.mu.Unlock()
		t.Fatalf("expected post-shutdown X-Cache=STALE, got %q", got)
	}
	_, incCache2, incErr2 := s.cachedDelayIncidents(context.Background(), "all", 168, 20, 5)
	w.mu.Unlock()
	if incErr2 != nil || incCache2 != cacheStale {
		t.Fatalf("expected post-shutdown cachedDelayIncidents stale hit, got status=%v err=%v", incCache2, incErr2)
	}
	if got := queryCalls.Load(); got != beforeCalls {
		t.Fatalf("expected no new stale refresh queries after shutdown cancel, calls went %d -> %d", beforeCalls, got)
	}
}
