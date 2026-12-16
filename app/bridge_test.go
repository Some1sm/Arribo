package main

import (
	"context"
	"errors"
	"strings"
	"testing"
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
		b.pendingReplacement = true
		b.pendingReplacementSince = float64(nowMs()) - 4*60*1000 // > 3m
		if !b.isWedged(float64(nowMs())) {
			t.Fatal("expected isWedged=true when pendingReplacementTimedOut")
		}
		pendingCh := make(chan dbResult, 1)
		b.mu.Lock()
		b.pending[1] = pendingCh
		b.mu.Unlock()

		b.s.mu.Lock()
		b.watchdog()
		b.s.mu.Unlock()

		if !b.wedged || b.isHealthy || b.pendingReplacement || b.isRunning() {
			t.Fatalf("expected wedged=true healthy=false pendingReplacement=false worker=nil")
		}
		if !b.isWedged(float64(nowMs())) {
			t.Fatal("expected isWedged latched true after forced replacement")
		}
		select {
		case r := <-pendingCh:
			if r.err == nil || !strings.Contains(r.err.Error(), "wedged") {
				t.Fatalf("unexpected pending error: %v", r.err)
			}
		default:
			t.Fatal("expected pending DB request failed on wedged replacement")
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
