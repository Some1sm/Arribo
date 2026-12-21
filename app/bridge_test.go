package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestBridgeWithWorker(t *testing.T) (*WorkerBridge, *Worker) {
	t.Helper()
	t.Setenv("REPORTS_DIR", t.TempDir())
	srvWorld := newWorld("test-server")
	reports := newReportCache(srvWorld)
	b := newWorkerBridge(srvWorld, reports)
	k := newWorker(func(m serverMsg) { b.outbox.push(m) })
	b.mu.Lock()
	b.worker = k
	b.mu.Unlock()
	t.Cleanup(func() {
		srvWorld.mu.Lock()
		b.isShuttingDown = true
		if b.restartTimer != nil {
			b.restartTimer.Stop()
			b.restartTimer = nil
		}
		if b.stabilityTimer != nil {
			b.stabilityTimer.Stop()
			b.stabilityTimer = nil
		}
		b.stopHeartbeat()
		srvWorld.mu.Unlock()
	})
	return b, k
}

func TestBridgeHandleWorkerMessage(t *testing.T) {
	t.Run("stale sender is ignored", func(t *testing.T) {
		b, _ := newTestBridgeWithWorker(t)
		stale := newWorker(nil)
		statusCalls := 0
		b.onStatusChange(func() { statusCalls++ })

		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{
			sender:  stale,
			typ:     "WORKER_READY",
			payload: O("pid", 9999.0),
		})
		b.s.mu.Unlock()

		if b.receivedReady || b.isHealthy || statusCalls != 0 {
			t.Fatalf("expected stale sender message ignored, got ready=%v healthy=%v statusCalls=%d",
				b.receivedReady, b.isHealthy, statusCalls)
		}
	})

	t.Run("WORKER_READY sets healthy state and sends PING", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		b.wedged = true
		statusCalls := 0
		b.onStatusChange(func() { statusCalls++ })

		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{
			sender:  k,
			typ:     "WORKER_READY",
			payload: O("pid", 4242.0),
		})
		b.s.mu.Unlock()

		if !b.receivedReady || !b.isHealthy || b.wedged || b.workerPid != 4242.0 || statusCalls != 1 {
			t.Fatalf("unexpected state after WORKER_READY: ready=%v healthy=%v wedged=%v pid=%v statusCalls=%d",
				b.receivedReady, b.isHealthy, b.wedged, b.workerPid, statusCalls)
		}
		msg, ok := k.inbox.pop()
		if !ok || msg.typ != "PING" {
			t.Fatalf("expected PING pushed to worker inbox, got ok=%v msg=%+v", ok, msg)
		}
	})

	t.Run("FLEET_UPDATE syncs vehicles, updates metrics, and fans out to listeners", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		var got1, got2 *Obj
		b.onFleetUpdate(func(p *Obj) { got1 = p })
		b.onFleetUpdate(func(p *Obj) { got2 = p })
		statusCalls := 0
		b.onStatusChange(func() { statusCalls++ })

		// Nil payload and missing vehicles slice are no-ops.
		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{sender: k, typ: "FLEET_UPDATE", payload: nil})
		b.handleWorkerMessage(serverMsg{sender: k, typ: "FLEET_UPDATE", payload: O("vehicles", "bad")})
		b.s.mu.Unlock()
		if got1 != nil || statusCalls != 0 {
			t.Fatalf("expected invalid FLEET_UPDATE payloads ignored")
		}

		now := float64(nowMs())
		payload := O(
			"vehicles", []any{
				O("vehicleId", "2670", "lineId", "1", "lineCode", "L1", "lat", 41.538, "lon", 2.445, "observedAt", now, "serviceableMs", 90000.0),
			},
			"upstreamCanary", O("ok", true),
			"anomaly", "no_vehicles_during_service",
			"scheduleDrift", O("drift", false),
		)

		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{sender: k, typ: "FLEET_UPDATE", payload: payload})
		b.s.mu.Unlock()

		if got1 != payload || got2 != payload {
			t.Fatalf("expected both fleet listeners called with payload")
		}
		if statusCalls != 1 {
			t.Fatalf("expected 1 status notification, got %d", statusCalls)
		}
		metrics, _ := b.workerMetrics.(*Obj)
		if metrics == nil || metrics.Str("fleetAnomaly") != "no_vehicles_during_service" ||
			!metrics.ObjAt("upstreamCanary").Bool("ok") || metrics.ObjAt("scheduleDrift").Bool("drift") {
			t.Fatalf("unexpected workerMetrics: %s", toJSON(metrics))
		}
		if len(b.s.fr.getAllVehicles()) != 1 {
			t.Fatalf("expected 1 synced vehicle in server flightRecorder, got %d", len(b.s.fr.getAllVehicles()))
		}
	})

	t.Run("SCHEDULE_DRIFT_UPDATE updates workerMetrics and notifies status", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		statusCalls := 0
		b.onStatusChange(func() { statusCalls++ })
		drift := O("drift", true, "differencesCount", 3.0)

		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{sender: k, typ: "SCHEDULE_DRIFT_UPDATE", payload: drift})
		b.s.mu.Unlock()

		metrics, _ := b.workerMetrics.(*Obj)
		if metrics == nil || metrics.Get("scheduleDrift") != drift || statusCalls != 1 {
			t.Fatalf("unexpected SCHEDULE_DRIFT_UPDATE state: metrics=%s statusCalls=%d", toJSON(metrics), statusCalls)
		}
	})

	t.Run("REPORT_CACHE_UPDATE updates memory cache and notifies status", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		statusCalls := 0
		b.onStatusChange(func() { statusCalls++ })
		entry := newReportEntry(O("meta", O("generatedTimestamp", float64(nowMs())), "summary", O("totalVisits", 5.0)))

		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{
			sender:  k,
			typ:     "REPORT_CACHE_UPDATE",
			payload: O("timeframeHours", 24.0),
			report:  entry,
		})
		b.s.mu.Unlock()

		if statusCalls != 1 {
			t.Fatalf("expected 1 status notification, got %d", statusCalls)
		}
		if b.reports.cached["24"] != entry {
			t.Fatalf("expected 24h report entry cached in bridge reports")
		}
	})

	t.Run("DISRUPTIONS_UPDATE syncs avisos with explicit and fallback timestamp", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)

		// Nil payload and non-slice disruptions are no-ops.
		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{sender: k, typ: "DISRUPTIONS_UPDATE", payload: nil})
		b.handleWorkerMessage(serverMsg{sender: k, typ: "DISRUPTIONS_UPDATE", payload: O("disruptions", "bad")})
		b.s.mu.Unlock()
		if b.s.tracker.hasAvisos {
			t.Fatal("expected invalid DISRUPTIONS_UPDATE ignored")
		}

		// Explicit timestamp.
		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{
			sender: k,
			typ:    "DISRUPTIONS_UPDATE",
			payload: O(
				"timestamp", 1700000123000.0,
				"disruptions", []any{O("title", "Avís L1", "description", "Desviament temporal")},
			),
		})
		b.s.mu.Unlock()
		if !b.s.tracker.hasAvisos || b.s.tracker.avisosCacheTime != 1700000123000.0 || len(b.s.tracker.avisosCache) != 1 {
			t.Fatalf("unexpected avisos cache: has=%v ts=%v len=%d",
				b.s.tracker.hasAvisos, b.s.tracker.avisosCacheTime, len(b.s.tracker.avisosCache))
		}

		// Fallback timestamp (omitted).
		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{
			sender:  k,
			typ:     "DISRUPTIONS_UPDATE",
			payload: O("disruptions", []any{}),
		})
		b.s.mu.Unlock()
		if b.s.tracker.avisosCacheTime <= 1700000123000.0 || len(b.s.tracker.avisosCache) != 0 {
			t.Fatalf("expected fallback timestamp updated and empty avisos list, got ts=%v len=%d",
				b.s.tracker.avisosCacheTime, len(b.s.tracker.avisosCache))
		}
	})

	t.Run("PONG updates heartbeat and metrics (truthy and falsy)", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		b.wedged = true
		mObj := O("rssMb", 42.0)

		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{sender: k, typ: "PONG", payload: mObj})
		b.s.mu.Unlock()
		if !b.isHealthy || b.wedged || b.workerMetrics != mObj {
			t.Fatalf("unexpected PONG truthy state: healthy=%v wedged=%v metrics=%v", b.isHealthy, b.wedged, b.workerMetrics)
		}

		b.s.mu.Lock()
		b.handleWorkerMessage(serverMsg{sender: k, typ: "PONG", payload: nil})
		b.s.mu.Unlock()
		if b.workerMetrics != nil {
			t.Fatalf("expected nil workerMetrics on falsy PONG payload, got %v", b.workerMetrics)
		}
	})
}

func TestBridgeWatchdogAndRestartWorker(t *testing.T) {
	t.Run("watchdog READY timeout triggers restartWorker", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		b.receivedReady = false
		b.isHealthy = true
		b.startedAt = float64(nowMs()) - 65_000 // > 60s without READY

		b.s.mu.Lock()
		b.watchdog()
		b.s.mu.Unlock()

		if b.isHealthy || !b.pendingReplacement || b.pendingReplacementSince == 0 {
			t.Fatalf("expected READY timeout to mark unhealthy and pendingReplacement, got healthy=%v pending=%v since=%v",
				b.isHealthy, b.pendingReplacement, b.pendingReplacementSince)
		}
		msg, ok := k.inbox.pop()
		if !ok || msg.typ != "SHUTDOWN" {
			t.Fatalf("expected SHUTDOWN pushed on READY timeout, got ok=%v msg=%+v", ok, msg)
		}
	})

	t.Run("watchdog heartbeat timeout triggers restartWorker", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		b.receivedReady = true
		b.isHealthy = true
		b.pingTimeout = 10_000
		b.lastHeartbeatAck = float64(nowMs()) - 20_000 // > pingTimeout

		b.s.mu.Lock()
		b.watchdog()
		b.s.mu.Unlock()

		if b.isHealthy || !b.pendingReplacement {
			t.Fatalf("expected heartbeat timeout to mark unhealthy and pendingReplacement")
		}
		msg, ok := k.inbox.pop()
		if !ok || msg.typ != "SHUTDOWN" {
			t.Fatalf("expected SHUTDOWN pushed on heartbeat timeout, got ok=%v msg=%+v", ok, msg)
		}
	})

	t.Run("watchdog heartbeat timeout falls back to startedAt when lastHeartbeatAck unset", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		b.receivedReady = true
		b.isHealthy = true
		b.pingTimeout = 10_000
		b.lastHeartbeatAck = nil
		b.startedAt = float64(nowMs()) - 20_000

		b.s.mu.Lock()
		b.watchdog()
		b.s.mu.Unlock()

		if !b.pendingReplacement {
			t.Fatalf("expected fallback startedAt heartbeat timeout to trigger restartWorker")
		}
		msg, ok := k.inbox.pop()
		if !ok || msg.typ != "SHUTDOWN" {
			t.Fatalf("expected SHUTDOWN pushed, got ok=%v msg=%+v", ok, msg)
		}
	})

	t.Run("watchdog pendingReplacementTimedOut forces stop, fails pending, latches wedged", func(t *testing.T) {
		b, _ := newTestBridgeWithWorker(t)
		var mu sync.Mutex
		var delays []time.Duration
		b.afterFunc = func(d time.Duration, fn func()) *time.Timer {
			mu.Lock()
			delays = append(delays, d)
			mu.Unlock()
			return newStoppedTimer()
		}
		b.workerPid = 4242.0
		b.stabilityTimer = newStoppedTimer()
		b.pendingReplacement = true
		b.pendingReplacementSince = float64(nowMs()) - 4*60*1000 // > 3m
		if !b.pendingReplacementTimedOut(float64(nowMs())) {
			t.Fatal("expected pendingReplacementTimedOut=true when >3m elapsed")
		}
		pendingCh := make(chan dbResult, 1)
		b.mu.Lock()
		b.pending[1] = pendingCh
		b.mu.Unlock()

		b.s.mu.Lock()
		b.watchdog()
		b.s.mu.Unlock()

		if !b.wedged || b.isHealthy || b.workerPid != nil || b.pendingReplacement || b.pendingReplacementSince != 0 || b.isRunning() {
			t.Fatalf("expected wedged=true healthy=false workerPid=nil pendingReplacement=false worker=nil, got wedged=%v healthy=%v pid=%v pending=%v since=%v running=%v",
				b.wedged, b.isHealthy, b.workerPid, b.pendingReplacement, b.pendingReplacementSince, b.isRunning())
		}
		if b.stabilityTimer != nil {
			t.Fatal("expected stabilityTimer cleared on wedged replacement")
		}
		if b.restarts != 1 || b.consecutiveRestarts != 1 {
			t.Fatalf("expected restarts=1 consecutiveRestarts=1, got restarts=%v consecutive=%v", b.restarts, b.consecutiveRestarts)
		}
		select {
		case r := <-pendingCh:
			if r.err == nil || !strings.Contains(r.err.Error(), "wedged") {
				t.Fatalf("unexpected pending error: %v", r.err)
			}
		default:
			t.Fatal("expected pending DB request failed on wedged replacement")
		}

		// Second consecutive wedged replacement should increment counters and back off exponentially.
		k2 := newWorker(func(m serverMsg) { b.outbox.push(m) })
		b.s.mu.Lock()
		b.restartTimer = nil
		b.mu.Lock()
		b.worker = k2
		b.mu.Unlock()
		b.pendingReplacement = true
		b.pendingReplacementSince = float64(nowMs()) - 4*60*1000
		b.watchdog()
		b.s.mu.Unlock()

		if b.restarts != 2 || b.consecutiveRestarts != 2 {
			t.Fatalf("expected restarts=2 consecutiveRestarts=2, got restarts=%v consecutive=%v", b.restarts, b.consecutiveRestarts)
		}
		mu.Lock()
		gotDelays := append([]time.Duration(nil), delays...)
		mu.Unlock()
		if len(gotDelays) != 2 || gotDelays[0] != 1000*time.Millisecond || gotDelays[1] != 2000*time.Millisecond {
			t.Fatalf("expected exponential backoff [1s, 2s], got %v", gotDelays)
		}
	})

	t.Run("watchdog pendingReplacementTimedOut releases world lock during forceStop", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		k.storeStopTimeout = 2 * time.Second
		stopEntered := make(chan struct{})
		releaseStop := make(chan struct{})
		k.stopLiveD = func() {
			close(stopEntered)
			<-releaseStop
		}

		var mu sync.Mutex
		var scheduled bool
		var scheduledDelay time.Duration
		b.afterFunc = func(d time.Duration, fn func()) *time.Timer {
			mu.Lock()
			scheduled = true
			scheduledDelay = d
			mu.Unlock()
			return newStoppedTimer()
		}

		b.workerPid = 7777.0
		b.pendingReplacement = true
		b.pendingReplacementSince = float64(nowMs()) - 4*60*1000

		watchdogDone := make(chan struct{})
		go func() {
			b.s.mu.Lock()
			defer b.s.mu.Unlock()
			b.watchdog()
			close(watchdogDone)
		}()

		select {
		case <-stopEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for forceStop to enter stopLiveD")
		}

		// World lock must be released while forceStop is blocked in stopLiveD.
		lockAcquired := make(chan struct{})
		go func() {
			b.s.mu.Lock()
			defer b.s.mu.Unlock()
			if !b.wedged || b.isHealthy || b.workerPid != nil || b.isRunning() || b.restarts != 1 || b.consecutiveRestarts != 1 {
				t.Errorf("expected detached wedged state before forceStop finishes, got wedged=%v healthy=%v pid=%v running=%v restarts=%v consecutive=%v",
					b.wedged, b.isHealthy, b.workerPid, b.isRunning(), b.restarts, b.consecutiveRestarts)
			}
			mu.Lock()
			alreadyScheduled := scheduled
			mu.Unlock()
			if alreadyScheduled {
				t.Errorf("expected restart not scheduled until after forceStop completes")
			}
			close(lockAcquired)
		}()

		select {
		case <-lockAcquired:
		case <-time.After(time.Second):
			close(releaseStop)
			t.Fatal("timed out acquiring b.s.mu while old.forceStop() was blocked")
		}

		close(releaseStop)
		select {
		case <-watchdogDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for watchdog to finish after releasing stopLiveD")
		}

		mu.Lock()
		gotScheduled := scheduled
		gotDelay := scheduledDelay
		mu.Unlock()
		if !gotScheduled || gotDelay != 1000*time.Millisecond {
			t.Fatalf("expected restart scheduled after forceStop with 1s delay, got scheduled=%v delay=%v", gotScheduled, gotDelay)
		}
	})

	t.Run("watchdog pendingReplacementTimedOut skips restart if shutdown runs during forceStop", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		k := newWorker(nil)
		k.storeStopTimeout = 2 * time.Second
		b.mu.Lock()
		b.worker = k
		b.mu.Unlock()

		stopEntered := make(chan struct{})
		releaseStop := make(chan struct{})
		k.stopLiveD = func() {
			close(stopEntered)
			<-releaseStop
		}

		var scheduled atomic.Bool
		b.afterFunc = func(d time.Duration, fn func()) *time.Timer {
			scheduled.Store(true)
			return newStoppedTimer()
		}

		b.pendingReplacement = true
		b.pendingReplacementSince = float64(nowMs()) - 4*60*1000

		watchdogDone := make(chan struct{})
		go func() {
			b.s.mu.Lock()
			defer b.s.mu.Unlock()
			b.watchdog()
			close(watchdogDone)
		}()

		select {
		case <-stopEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for forceStop to enter stopLiveD")
		}

		b.s.mu.Lock()
		b.shutdown(10 * time.Millisecond)
		b.s.mu.Unlock()

		close(releaseStop)
		select {
		case <-watchdogDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for watchdog to finish after shutdown")
		}

		if scheduled.Load() || b.restartTimer != nil {
			t.Fatalf("expected restart skipped when shutdown runs during forceStop, got scheduled=%v timer=%v",
				scheduled.Load(), b.restartTimer != nil)
		}
	})

	t.Run("restartWorker dead branch schedules restart and guards prevent duplicates", func(t *testing.T) {
		b, _ := newTestBridgeWithWorker(t)
		b.mu.Lock()
		b.worker = nil
		b.mu.Unlock()
		b.isHealthy = true
		statusCalls := 0
		b.onStatusChange(func() { statusCalls++ })

		b.s.mu.Lock()
		b.restartWorker()
		b.s.mu.Unlock()

		if b.isHealthy || b.restartTimer == nil || statusCalls != 1 {
			t.Fatalf("expected dead restartWorker to mark unhealthy and schedule restart, got healthy=%v timer=%v statusCalls=%d",
				b.isHealthy, b.restartTimer != nil, statusCalls)
		}

		// Guard: pendingReplacement or isShuttingDown returns immediately.
		b.pendingReplacement = true
		b.s.mu.Lock()
		b.restartWorker()
		b.s.mu.Unlock()
		if statusCalls != 1 {
			t.Fatalf("expected pendingReplacement guard to skip restartWorker, got statusCalls=%d", statusCalls)
		}
	})
}

func TestBridgeHistoryQueryFailureAndSuccessModes(t *testing.T) {
	t.Run("pre-cancelled context returns ctx.Err", func(t *testing.T) {
		b, _ := newTestBridgeWithWorker(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := b.historyQuery(ctx, "getLineDelayStats", O(), 100)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})

	t.Run("worker not running returns error", func(t *testing.T) {
		b, _ := newTestBridgeWithWorker(t)
		b.mu.Lock()
		b.worker = nil
		b.mu.Unlock()

		_, err := b.historyQuery(context.Background(), "getLineDelayStats", O(), 100)
		if err == nil || err.Error() != "Worker not running" {
			t.Fatalf("expected 'Worker not running', got %v", err)
		}
	})

	t.Run("closed worker channel returns Channel closed and cleans pending", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		k.inbox.close()

		_, err := b.historyQuery(context.Background(), "getLineDelayStats", O(), 100)
		if err == nil || err.Error() != "Channel closed" {
			t.Fatalf("expected 'Channel closed', got %v", err)
		}
		b.mu.Lock()
		n := len(b.pending)
		b.mu.Unlock()
		if n != 0 {
			t.Fatalf("expected 0 pending requests after closed channel, got %d", n)
		}
	})

	t.Run("timeout returns timed out error and cleans pending", func(t *testing.T) {
		b, _ := newTestBridgeWithWorker(t)

		_, err := b.historyQuery(context.Background(), "slowOp", O(), 10)
		if err == nil || !strings.Contains(err.Error(), "DB request slowOp timed out after 10ms") {
			t.Fatalf("expected timeout error, got %v", err)
		}
		b.mu.Lock()
		n := len(b.pending)
		b.mu.Unlock()
		if n != 0 {
			t.Fatalf("expected 0 pending requests after timeout, got %d", n)
		}
	})

	t.Run("context cancelled while waiting returns ctx.Err", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			// Wait for the request to land in the inbox, then cancel.
			if _, ok := k.inbox.pop(); ok {
				cancel()
			}
		}()

		_, err := b.historyQuery(ctx, "cancelOp", O(), 5000)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})

	t.Run("resolve delivers success and error responses", func(t *testing.T) {
		b, k := newTestBridgeWithWorker(t)

		// Success path.
		go func() {
			if msg, ok := k.inbox.pop(); ok {
				b.resolve(serverMsg{requestID: msg.requestID, ok: true, result: O("ok", true)})
			}
		}()
		res, err := b.historyQuery(context.Background(), "okOp", O(), 1000)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		ro, _ := res.(*Obj)
		if ro == nil || !ro.Bool("ok") {
			t.Fatalf("unexpected result: %#v", res)
		}

		// Error path with empty errMsg falls back to "DB request failed".
		go func() {
			if msg, ok := k.inbox.pop(); ok {
				b.resolve(serverMsg{requestID: msg.requestID, ok: false, errMsg: ""})
			}
		}()
		_, err = b.historyQuery(context.Background(), "failOp", O(), 1000)
		if err == nil || err.Error() != "DB request failed" {
			t.Fatalf("expected 'DB request failed', got %v", err)
		}
	})
}

func newStoppedTimer() *time.Timer {
	tm := time.NewTimer(time.Hour)
	tm.Stop()
	return tm
}

func newLifecycleTestBridge(t *testing.T) *WorkerBridge {
	t.Helper()
	t.Setenv("REPORTS_DIR", t.TempDir())
	srvWorld := newWorld("test-server-lifecycle")
	reports := newReportCache(srvWorld)
	b := newWorkerBridge(srvWorld, reports)
	t.Cleanup(func() {
		srvWorld.mu.Lock()
		b.isShuttingDown = true
		if b.restartTimer != nil {
			b.restartTimer.Stop()
			b.restartTimer = nil
		}
		if b.stabilityTimer != nil {
			b.stabilityTimer.Stop()
			b.stabilityTimer = nil
		}
		b.stopHeartbeat()
		b.mu.Lock()
		w := b.worker
		b.worker = nil
		b.mu.Unlock()
		srvWorld.mu.Unlock()
		if w != nil {
			w.exit()
		}
		b.outbox.close()
		<-b.consumeDone
	})
	return b
}

func TestBridgeRestartBackoffAndScheduleRestart(t *testing.T) {
	t.Run("restartBackoffMs computes exact exponential progression and 15000ms cap", func(t *testing.T) {
		cases := []struct {
			consecutive float64
			wantMs      float64
		}{
			{0, 1000},
			{1, 1000},
			{2, 2000},
			{3, 4000},
			{4, 8000},
			{5, 15000},
			{6, 15000},
		}
		for _, tc := range cases {
			if got := restartBackoffMs(tc.consecutive); got != tc.wantMs {
				t.Fatalf("restartBackoffMs(%v) = %v, want %v", tc.consecutive, got, tc.wantMs)
			}
		}
	})

	t.Run("scheduleRestart guards, deduplicates, tracks backoff, and spawns worker", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		var mu sync.Mutex
		var delays []time.Duration
		var callbacks []func()
		b.afterFunc = func(d time.Duration, fn func()) *time.Timer {
			mu.Lock()
			delays = append(delays, d)
			callbacks = append(callbacks, fn)
			mu.Unlock()
			return newStoppedTimer()
		}
		var booted []*Worker
		b.bootWorkerFn = func(k *Worker) {
			mu.Lock()
			booted = append(booted, k)
			mu.Unlock()
		}

		// Shutdown guard suppresses scheduling.
		b.s.mu.Lock()
		b.isShuttingDown = true
		b.scheduleRestart("shutting down")
		b.isShuttingDown = false
		b.s.mu.Unlock()
		if len(delays) != 0 {
			t.Fatalf("expected 0 scheduled restarts during shutdown, got %d", len(delays))
		}

		// Consecutive restarts 1..6 produce 1000ms, 2000ms, 4000ms, 8000ms, 15000ms, 15000ms.
		want := []time.Duration{
			1000 * time.Millisecond,
			2000 * time.Millisecond,
			4000 * time.Millisecond,
			8000 * time.Millisecond,
			15000 * time.Millisecond,
			15000 * time.Millisecond,
		}
		for i, wantDelay := range want {
			b.s.mu.Lock()
			b.consecutiveRestarts = float64(i + 1)
			b.restarts = float64(i + 1)
			b.scheduleRestart("crash")
			// Duplicate call while timer is armed must be suppressed.
			b.scheduleRestart("duplicate")
			b.restartTimer = nil
			b.s.mu.Unlock()
			if delays[i] != wantDelay {
				t.Fatalf("attempt %d: got delay %v, want %v", i+1, delays[i], wantDelay)
			}
		}
		if len(delays) != len(want) {
			t.Fatalf("expected %d scheduled timers (duplicates suppressed), got %d", len(want), len(delays))
		}

		// Invoking the restart callback spawns a new worker via bootWorkerFn.
		b.s.mu.Lock()
		b.consecutiveRestarts = 1
		b.scheduleRestart("respawn")
		b.s.mu.Unlock()
		mu.Lock()
		cb := callbacks[len(callbacks)-1]
		mu.Unlock()
		cb()

		if !b.isRunning() {
			t.Fatal("expected restart callback to spawn a worker")
		}
		mu.Lock()
		bootCount := len(booted)
		var spawned *Worker
		if bootCount > 0 {
			spawned = booted[bootCount-1]
		}
		mu.Unlock()
		if bootCount != 1 || spawned == nil {
			t.Fatalf("expected 1 booted worker, got %d", bootCount)
		}
		if b.restartTimer != nil {
			t.Fatal("expected restartTimer cleared when callback ran")
		}

		// If shutting down when callback fires, spawnWorker is skipped.
		b.s.mu.Lock()
		b.mu.Lock()
		b.worker = nil
		b.mu.Unlock()
		b.scheduleRestart("pre-shutdown")
		b.isShuttingDown = true
		b.s.mu.Unlock()
		mu.Lock()
		cb2 := callbacks[len(callbacks)-1]
		mu.Unlock()
		cb2()
		if b.isRunning() {
			t.Fatal("expected restart callback to skip spawnWorker when shutting down")
		}
		spawned.exit()
	})
}

func TestBridgeHandleWorkerExit(t *testing.T) {
	t.Run("stale worker exit is ignored without failing active pending queries", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		active := newWorker(nil)
		stale := newWorker(nil)
		b.mu.Lock()
		b.worker = active
		pendingCh := make(chan dbResult, 1)
		b.pending[1] = pendingCh
		b.mu.Unlock()
		b.isHealthy = true

		b.s.mu.Lock()
		b.handleWorkerExit(stale)
		b.s.mu.Unlock()

		if !b.isRunning() || !b.isHealthy || b.restarts != 0 {
			t.Fatalf("expected stale worker exit ignored, got running=%v healthy=%v restarts=%v",
				b.isRunning(), b.isHealthy, b.restarts)
		}
		select {
		case r := <-pendingCh:
			t.Fatalf("did not expect pending query failed on stale worker exit, got %+v", r)
		default:
		}
	})

	t.Run("unexpected exit fails pending queries, stops stabilityTimer, and schedules restart", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		k := newWorker(nil)
		b.mu.Lock()
		b.worker = k
		pendingCh := make(chan dbResult, 1)
		b.pending[7] = pendingCh
		b.mu.Unlock()
		b.isHealthy = true
		b.workerPid = 1234.0
		b.pendingReplacement = true
		b.pendingReplacementSince = 999.0
		b.stabilityTimer = newStoppedTimer()

		var scheduledDelay time.Duration
		b.afterFunc = func(d time.Duration, fn func()) *time.Timer {
			scheduledDelay = d
			return newStoppedTimer()
		}
		statusCalls := 0
		b.onStatusChange(func() { statusCalls++ })

		b.s.mu.Lock()
		b.handleWorkerExit(k)
		b.s.mu.Unlock()

		if b.isRunning() || b.isHealthy || b.workerPid != nil || b.pendingReplacement || b.pendingReplacementSince != 0 {
			t.Fatalf("unexpected bridge state after exit: running=%v healthy=%v pid=%v pendingRepl=%v",
				b.isRunning(), b.isHealthy, b.workerPid, b.pendingReplacement)
		}
		if b.stabilityTimer != nil {
			t.Fatal("expected stabilityTimer cleared on worker exit")
		}
		if b.restarts != 1 || b.consecutiveRestarts != 1 || statusCalls != 1 {
			t.Fatalf("expected restarts=1 consecutive=1 statusCalls=1, got %v %v %d",
				b.restarts, b.consecutiveRestarts, statusCalls)
		}
		if scheduledDelay != 1000*time.Millisecond {
			t.Fatalf("expected 1000ms restart backoff, got %v", scheduledDelay)
		}
		select {
		case r := <-pendingCh:
			if r.err == nil || !strings.Contains(r.err.Error(), "Worker exited before DB response") {
				t.Fatalf("unexpected pending error: %v", r.err)
			}
		default:
			t.Fatal("expected pending DB query failed on worker exit")
		}
	})

	t.Run("clean shutdown exit does not increment restarts or schedule restart", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		k := newWorker(nil)
		b.mu.Lock()
		b.worker = k
		b.mu.Unlock()
		b.isShuttingDown = true
		scheduled := false
		b.afterFunc = func(d time.Duration, fn func()) *time.Timer {
			scheduled = true
			return newStoppedTimer()
		}
		statusCalls := 0
		b.onStatusChange(func() { statusCalls++ })

		b.s.mu.Lock()
		b.handleWorkerExit(k)
		b.s.mu.Unlock()

		if b.restarts != 0 || b.consecutiveRestarts != 0 || scheduled || statusCalls != 1 {
			t.Fatalf("unexpected clean shutdown exit state: restarts=%v consecutive=%v scheduled=%v statusCalls=%d",
				b.restarts, b.consecutiveRestarts, scheduled, statusCalls)
		}
	})

	t.Run("wedged worker holding k.w.mu does not deadlock b.s.mu on watchdog forced replacement", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		var mu sync.Mutex
		var restartCB func()
		var booted []*Worker
		b.afterFunc = func(d time.Duration, fn func()) *time.Timer {
			mu.Lock()
			// spawnWorker schedules a 30s stabilityTimer; scheduleRestart schedules <=15s backoff.
			if d < 30*time.Second {
				restartCB = fn
			}
			mu.Unlock()
			return newStoppedTimer()
		}
		b.bootWorkerFn = func(k *Worker) {
			mu.Lock()
			booted = append(booted, k)
			mu.Unlock()
		}

		b.s.mu.Lock()
		b.spawnWorker()
		b.s.mu.Unlock()

		mu.Lock()
		if len(booted) != 1 {
			mu.Unlock()
			t.Fatalf("expected 1 spawned worker, got %d", len(booted))
		}
		wedged := booted[0]
		mu.Unlock()

		// Simulate a wedged worker still holding k.w.mu while watchdog forces replacement.
		wedged.w.mu.Lock()
		defer wedged.w.mu.Unlock()

		b.s.mu.Lock()
		b.pendingReplacement = true
		b.pendingReplacementSince = float64(nowMs()) - 4*60*1000
		b.watchdog()
		b.s.mu.Unlock()

		// Wait for wedged.exited to be closed by forceStop and give the exit watcher a turn.
		select {
		case <-wedged.exited:
		case <-time.After(time.Second):
			t.Fatal("expected watchdog forceStop to close wedged.exited")
		}
		time.Sleep(10 * time.Millisecond)

		// Verify b.s.mu is not deadlocked while wedged.w.mu is still held.
		lockDone := make(chan struct{})
		go func() {
			b.s.mu.Lock()
			b.s.mu.Unlock()
			close(lockDone)
		}()
		select {
		case <-lockDone:
		case <-time.After(time.Second):
			t.Fatal("b.s.mu deadlocked after watchdog forced replacement of wedged worker")
		}

		// Verify scheduleRestart callback acquires b.s.mu and spawns a replacement worker.
		mu.Lock()
		cb := restartCB
		mu.Unlock()
		if cb == nil {
			t.Fatal("expected watchdog forced replacement to schedule a restart callback")
		}
		respawnDone := make(chan struct{})
		go func() {
			cb()
			close(respawnDone)
		}()
		select {
		case <-respawnDone:
		case <-time.After(time.Second):
			t.Fatal("scheduleRestart callback deadlocked on b.s.mu")
		}

		mu.Lock()
		bootCount := len(booted)
		var replacement *Worker
		if bootCount >= 2 {
			replacement = booted[bootCount-1]
		}
		mu.Unlock()
		if bootCount != 2 || replacement == nil || replacement == wedged || !b.isRunning() {
			t.Fatalf("expected replacement worker spawned, got bootCount=%d running=%v same=%v",
				bootCount, b.isRunning(), replacement == wedged)
		}

		// Verify WorkerBridge.shutdown completes promptly while wedged.w.mu is still held.
		go func() {
			if msg, ok := replacement.inbox.pop(); ok && msg.typ == "SHUTDOWN" {
				replacement.exit()
			}
		}()
		shutdownDone := make(chan struct{})
		go func() {
			b.s.mu.Lock()
			b.shutdown(time.Second)
			b.s.mu.Unlock()
			close(shutdownDone)
		}()
		select {
		case <-shutdownDone:
		case <-time.After(2 * time.Second):
			t.Fatal("WorkerBridge.shutdown deadlocked while wedged worker held k.w.mu")
		}
		if b.isRunning() {
			t.Fatal("expected bridge worker cleared after shutdown")
		}
	})

	t.Run("active worker exiting while holding k.w.mu does not deadlock handleWorkerExit", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		var mu sync.Mutex
		var booted *Worker
		scheduledRestart := make(chan struct{}, 1)
		b.afterFunc = func(d time.Duration, fn func()) *time.Timer {
			if d < 30*time.Second {
				select {
				case scheduledRestart <- struct{}{}:
				default:
				}
			}
			return newStoppedTimer()
		}
		b.bootWorkerFn = func(k *Worker) {
			mu.Lock()
			booted = k
			mu.Unlock()
		}

		b.s.mu.Lock()
		b.spawnWorker()
		b.s.mu.Unlock()

		mu.Lock()
		active := booted
		mu.Unlock()
		if active == nil {
			t.Fatal("expected spawned worker")
		}

		// Simulate Worker.boot calling k.exit() before unlocking k.w.mu.
		active.w.mu.Lock()
		defer active.w.mu.Unlock()
		active.exit()

		select {
		case <-scheduledRestart:
		case <-time.After(time.Second):
			t.Fatal("handleWorkerExit deadlocked while active worker held k.w.mu")
		}
		if b.isRunning() {
			t.Fatal("expected exited active worker to be cleared")
		}
	})
}

func TestBridgeStartAndSpawnWorkerLifecycle(t *testing.T) {
	b := newLifecycleTestBridge(t)
	var mu sync.Mutex
	var stabilityDelay time.Duration
	var stabilityCB func()
	b.afterFunc = func(d time.Duration, fn func()) *time.Timer {
		mu.Lock()
		stabilityDelay = d
		stabilityCB = fn
		mu.Unlock()
		return newStoppedTimer()
	}
	var bootedWorker *Worker
	bootCalls := 0
	b.bootWorkerFn = func(k *Worker) {
		mu.Lock()
		bootedWorker = k
		bootCalls++
		mu.Unlock()
	}

	// Start spawns worker and starts heartbeat.
	b.s.mu.Lock()
	b.consecutiveRestarts = 3
	b.stabilityTimer = newStoppedTimer()
	b.start()
	// Second start while running is a no-op.
	b.start()
	// spawnWorker while running is also a no-op.
	b.spawnWorker()
	b.s.mu.Unlock()

	if !b.isRunning() || bootCalls != 1 || bootedWorker == nil {
		t.Fatalf("expected 1 spawned worker, got running=%v bootCalls=%d", b.isRunning(), bootCalls)
	}
	if stabilityDelay != 30*time.Second || stabilityCB == nil {
		t.Fatalf("expected 30s stabilityTimer, got delay=%v cb=%v", stabilityDelay, stabilityCB != nil)
	}

	// Worker out callback tags sender and delivers WORKER_READY through consume().
	readyCh := make(chan struct{}, 1)
	b.onStatusChange(func() {
		if b.receivedReady && b.isHealthy {
			select {
			case readyCh <- struct{}{}:
			default:
			}
		}
	})
	bootedWorker.sendToMaster("WORKER_READY", O("pid", 5150.0))
	select {
	case <-readyCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for WORKER_READY via spawned worker out callback")
	}

	// stabilityTimer callback resets consecutiveRestarts when healthy and alive.
	stabilityCB()
	b.s.mu.Lock()
	gotConsecutive := b.consecutiveRestarts
	b.s.mu.Unlock()
	if gotConsecutive != 0 {
		t.Fatalf("expected stabilityTimer to reset consecutiveRestarts to 0, got %v", gotConsecutive)
	}

	// Exiting the worker triggers the exit watcher goroutine -> handleWorkerExit.
	exitedCh := make(chan struct{}, 1)
	b.onStatusChange(func() {
		if !b.isRunning() {
			select {
			case exitedCh <- struct{}{}:
			default:
			}
		}
	})
	b.s.mu.Lock()
	b.isShuttingDown = true
	b.s.mu.Unlock()
	bootedWorker.exit()
	select {
	case <-exitedCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for spawned worker exit watcher")
	}
}

func TestBridgeLifecycleEdgeCases(t *testing.T) {
	t.Run("startHeartbeat default intervals, watchdog nil guard, send nil guard, resolve unknown ID", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		b.pingInterval = 0
		b.watchdogInterval = 0

		b.s.mu.Lock()
		b.startHeartbeat()
		b.watchdog() // nil worker guard
		b.s.mu.Unlock()

		if b.send("PING") {
			t.Fatal("expected send to return false when worker is nil")
		}
		// Unknown request ID is a no-op.
		b.resolve(serverMsg{requestID: 99999, ok: true, result: O()})

		b.s.mu.Lock()
		b.stopHeartbeat()
		b.s.mu.Unlock()
	})

	t.Run("historyQuery nil context and cancellation/timeout race branches", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		k := newWorker(nil)
		b.mu.Lock()
		b.worker = k
		b.mu.Unlock()

		// Nil context falls back to context.Background().
		go func() {
			if msg, ok := k.inbox.pop(); ok {
				b.resolve(serverMsg{requestID: msg.requestID, ok: true, result: O("nilCtx", true)})
			}
		}()
		res, err := b.historyQuery(nil, "nilCtxOp", O(), 1000)
		if err != nil {
			t.Fatalf("historyQuery(nil, ...) error: %v", err)
		}
		if o, _ := res.(*Obj); o == nil || !o.Bool("nilCtx") {
			t.Fatalf("unexpected nilCtx result: %#v", res)
		}

		// Cancel race: pending entry already claimed before ctx.Done() acquires b.mu.
		ctx, cancel := context.WithCancel(context.Background())
		var claimedCh chan dbResult
		claimed := make(chan struct{})
		go func() {
			msg, ok := k.inbox.pop()
			if !ok {
				return
			}
			b.mu.Lock()
			claimedCh = b.pending[msg.requestID]
			delete(b.pending, msg.requestID)
			b.mu.Unlock()
			cancel()
			close(claimed)
			// Deliver the result after cancel triggered the race branch.
			claimedCh <- dbResult{val: O("racedCancel", true)}
		}()
		res, err = b.historyQuery(ctx, "raceCancelOp", O(), 1000)
		<-claimed
		if err != nil {
			t.Fatalf("expected raced cancel response to succeed, got err=%v", err)
		}
		if o, _ := res.(*Obj); o == nil || !o.Bool("racedCancel") {
			t.Fatalf("unexpected racedCancel result: %#v", res)
		}

		// Timeout race: pending entry already claimed before timer fires.
		claimed2 := make(chan struct{})
		go func() {
			msg, ok := k.inbox.pop()
			if !ok {
				return
			}
			b.mu.Lock()
			ch := b.pending[msg.requestID]
			delete(b.pending, msg.requestID)
			b.mu.Unlock()
			time.Sleep(8 * time.Millisecond)
			ch <- dbResult{val: O("racedTimeout", true)}
			close(claimed2)
		}()
		res, err = b.historyQuery(context.Background(), "raceTimeoutOp", O(), 2)
		<-claimed2
		if err != nil {
			t.Fatalf("expected raced timeout response to succeed, got err=%v", err)
		}
		if o, _ := res.(*Obj); o == nil || !o.Bool("racedTimeout") {
			t.Fatalf("unexpected racedTimeout result: %#v", res)
		}
	})

	t.Run("shutdown idempotency, stabilityTimer stop, timeout inbox close, and pending query failure", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		k := newWorker(nil)
		pendingCh := make(chan dbResult, 1)
		b.mu.Lock()
		b.worker = k
		b.pending[42] = pendingCh
		b.mu.Unlock()
		b.stabilityTimer = newStoppedTimer()
		b.restartTimer = newStoppedTimer()

		var statusCalls atomic.Int32
		b.onStatusChange(func() { statusCalls.Add(1) })

		b.s.mu.Lock()
		b.shutdown(5 * time.Millisecond)
		afterFirst := statusCalls.Load()
		// Second shutdown is idempotent.
		b.shutdown(5 * time.Millisecond)
		b.s.mu.Unlock()

		if statusCalls.Load() != afterFirst {
			t.Fatalf("expected second shutdown to be a no-op, statusCalls went %d -> %d", afterFirst, statusCalls.Load())
		}
		if b.stabilityTimer != nil || b.restartTimer != nil {
			t.Fatal("expected stabilityTimer and restartTimer cleared on shutdown")
		}
		if k.inbox.push(workerMsg{typ: "PING"}) {
			t.Fatal("expected worker inbox closed after shutdown timeout")
		}
		select {
		case r := <-pendingCh:
			if r.err == nil || r.err.Error() != "Server shutting down" {
				t.Fatalf("expected 'Server shutting down', got %v", r.err)
			}
		default:
			t.Fatal("expected pending DB query failed during shutdown")
		}
		<-b.consumeDone
	})

	t.Run("getStatus uptime and pid fallbacks", func(t *testing.T) {
		b := newLifecycleTestBridge(t)
		b.startedAt = float64(nowMs()) - 5_000

		stStopped := b.getStatus()
		if stStopped.Get("pid") != nil || stStopped.Bool("isRunning") || stStopped.Num("uptime") < 4 {
			t.Fatalf("unexpected stopped getStatus: %s", toJSON(stStopped))
		}

		k := newWorker(nil)
		b.mu.Lock()
		b.worker = k
		b.mu.Unlock()
		b.workerPid = nil
		stRunning := b.getStatus()
		if stRunning.Num("pid") != float64(os.Getpid()) || !stRunning.Bool("isRunning") {
			t.Fatalf("unexpected running getStatus: %s", toJSON(stRunning))
		}
	})
}
