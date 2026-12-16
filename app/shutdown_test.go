package main

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkerGracefulShutdownSlowPoller(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "history.db")
	h := &HistoryDB{
		dbPath:                 dbPath,
		snapshotRetentionHours: 6,
		delayRetentionDays:     30,
	}
	if !h.init() {
		t.Fatal("HistoryDB init failed")
	}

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

	// Simulate a slow poller blocked for 6 seconds (> 5s pollerStopTimeout).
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
	b.shutdown(15 * time.Second)
	srvWorld.mu.Unlock()
	elapsed := time.Since(start)

	select {
	case <-pollerStarted:
	default:
		t.Fatal("expected poller stop hook to be invoked")
	}

	// Must stop waiting on the 6s poller at 5s and finish well before the 15s bridge timeout.
	if elapsed < 4500*time.Millisecond || elapsed >= 10*time.Second {
		t.Fatalf("unexpected shutdown duration %v (expected ~5s, < 10s)", elapsed)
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
