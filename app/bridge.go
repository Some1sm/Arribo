package main

// Port of src/core/WorkerBridge.js: the server's side of the worker. Its
// state belongs to the server World and is touched holding that lock;
// historyQuery is called with it released (it blocks until the answer).
//
// Node can SIGKILL a hung child two seconds after asking it to shut down.
// A goroutine cannot be killed, so here a hung worker is replaced only once
// it gets round to the SHUTDOWN message.

import (
	"context"
	"errors"
	"log"
	"math"
	"os"
	"runtime/debug"
	"sync"
	"time"
)

type dbResult struct {
	val any
	err error
}

type WorkerBridge struct {
	s       *World
	reports *ReportCache // the server's

	// mu guards worker, pending and nextID (historyQuery runs unlocked).
	mu      sync.Mutex
	worker  *Worker
	pending map[float64]chan dbResult
	nextID  float64

	pingInterval     time.Duration
	watchdogInterval time.Duration
	pingTimeout      float64

	isHealthy               bool
	isShuttingDown          bool
	receivedReady           bool
	wedged                  bool
	pendingReplacement      bool
	pendingReplacementSince float64
	restarts                float64
	consecutiveRestarts     float64
	lastHeartbeat           any
	lastHeartbeatAck        any
	workerPid               any
	startedAt               float64
	workerMetrics           any // *Obj or nil
	restartTimer            *time.Timer
	stabilityTimer          *time.Timer
	heartbeatStop           chan struct{}

	fleetListeners  []func(*Obj)
	statusListeners []func()
	outbox          *msgQueue[serverMsg]
	consumeDone     chan struct{}

	// Optional testability seams; nil preserves production defaults.
	afterFunc    func(time.Duration, func()) *time.Timer
	bootWorkerFn func(*Worker)
}

func (b *WorkerBridge) scheduleAfter(d time.Duration, fn func()) *time.Timer {
	if b.afterFunc != nil {
		return b.afterFunc(d, fn)
	}
	return time.AfterFunc(d, fn)
}

func restartBackoffMs(consecutiveRestarts float64) float64 {
	exp := math.Max(0, consecutiveRestarts-1)
	return math.Min(1000*math.Pow(2, exp), 15000)
}

func newWorkerBridge(s *World, reports *ReportCache) *WorkerBridge {
	b := &WorkerBridge{
		s:                s,
		reports:          reports,
		pending:          map[float64]chan dbResult{},
		pingInterval:     15 * time.Second,
		watchdogInterval: 5 * time.Second,
		pingTimeout:      60000,
		lastHeartbeat:    nil,
		workerPid:        nil,
		workerMetrics:    nil,
		outbox:           newMsgQueue[serverMsg](),
		consumeDone:      make(chan struct{}),
	}
	b.lastHeartbeatAck = nil
	go b.consume()
	return b
}

func (b *WorkerBridge) onFleetUpdate(fn func(*Obj)) {
	b.mu.Lock()
	b.fleetListeners = append(b.fleetListeners, fn)
	b.mu.Unlock()
}

func (b *WorkerBridge) onStatusChange(fn func()) {
	b.mu.Lock()
	b.statusListeners = append(b.statusListeners, fn)
	b.mu.Unlock()
}

// notifyStatusChange invokes registered status listeners. Caller holds b.s.mu.
func (b *WorkerBridge) notifyStatusChange() {
	b.mu.Lock()
	listeners := append(([]func())(nil), b.statusListeners...)
	b.mu.Unlock()
	for _, fn := range listeners {
		fn()
	}
}

// start is called holding the server lock.
func (b *WorkerBridge) start() {
	b.mu.Lock()
	running := b.worker != nil
	b.mu.Unlock()
	if running || b.isShuttingDown {
		return
	}
	log.Printf("[WorkerBridge] Starting Ingestion Worker Supervisor...")
	b.spawnWorker()
	b.startHeartbeat()
}

func (b *WorkerBridge) spawnWorker() {
	b.mu.Lock()
	if b.worker != nil || b.isShuttingDown {
		b.mu.Unlock()
		return
	}
	b.mu.Unlock()
	b.receivedReady = false
	var static *mataroStaticData
	if b.s != nil && b.s.tracker != nil {
		static = b.s.tracker.static
	}
	var k *Worker
	k = newWorkerWithStatic(func(m serverMsg) {
		m.sender = k
		b.outbox.push(m)
	}, static)
	b.mu.Lock()
	b.worker = k
	b.mu.Unlock()
	now := float64(nowMs())
	b.workerPid = float64(os.Getpid())
	b.startedAt = now
	b.lastHeartbeatAck = now
	b.notifyStatusChange()
	log.Printf("[WorkerBridge] 🚀 Spawned ingestion worker (PID: %d)", os.Getpid())
	if b.bootWorkerFn != nil {
		b.bootWorkerFn(k)
	} else {
		go k.boot()
	}
	go func() {
		<-k.exited
		b.s.mu.Lock()
		defer b.s.mu.Unlock()
		b.handleWorkerExit(k)
	}()
	if b.stabilityTimer != nil {
		b.stabilityTimer.Stop()
	}
	b.stabilityTimer = b.scheduleAfter(30*time.Second, func() {
		b.s.mu.Lock()
		defer b.s.mu.Unlock()
		b.mu.Lock()
		alive := b.worker != nil
		b.mu.Unlock()
		if b.isHealthy && alive {
			b.consecutiveRestarts = 0
		}
	})
}

// consume handles the worker's messages in order. A DB answer only wakes
// its waiter; everything else runs on the server's event loop.
func (b *WorkerBridge) consume() {
	defer close(b.consumeDone)
	for {
		m, ok := b.outbox.pop()
		if !ok {
			return
		}
		if m.typ == "DB_RESPONSE" {
			b.resolve(m)
			continue
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[WorkerBridge] Recovered panic handling worker message %q: %v\n%s", m.typ, r, debug.Stack())
				}
			}()
			b.s.mu.Lock()
			defer b.s.mu.Unlock()
			b.handleWorkerMessage(m)
		}()
	}
}

func (b *WorkerBridge) resolve(m serverMsg) {
	b.mu.Lock()
	ch := b.pending[m.requestID]
	delete(b.pending, m.requestID)
	b.mu.Unlock()
	if ch == nil {
		return
	}
	if m.ok {
		ch <- dbResult{val: m.result}
		return
	}
	msg := m.errMsg
	if msg == "" {
		msg = "DB request failed"
	}
	ch <- dbResult{err: errors.New(msg)}
}

func (b *WorkerBridge) handleWorkerMessage(m serverMsg) {
	if m.sender != nil {
		b.mu.Lock()
		active := b.worker == m.sender
		b.mu.Unlock()
		if !active {
			return
		}
	}
	payload, _ := m.payload.(*Obj)
	now := float64(nowMs())
	switch m.typ {
	case "WORKER_READY":
		b.receivedReady = true
		b.isHealthy = true
		b.wedged = false
		b.lastHeartbeat = now
		b.lastHeartbeatAck = now
		if payload != nil && truthy(payload.Get("pid")) {
			b.workerPid = payload.Get("pid")
		}
		b.notifyStatusChange()
		log.Printf("[WorkerBridge] ✅ Worker confirmed READY (PID: %s)", jsString(b.workerPid))
		b.send("PING")
	case "FLEET_UPDATE":
		if payload == nil {
			return
		}
		vehicles, ok := payload.Get("vehicles").([]any)
		if !ok {
			return
		}
		b.s.fr.syncFleetFromWorker(vehicles)
		if !payload.IsUndef("upstreamCanary") || !payload.IsUndef("anomaly") || !payload.IsUndef("scheduleDrift") {
			metrics, _ := b.workerMetrics.(*Obj)
			if metrics == nil {
				metrics = O()
				b.workerMetrics = metrics
			}
			if !payload.IsUndef("upstreamCanary") {
				metrics.Set("upstreamCanary", payload.Get("upstreamCanary"))
			}
			if !payload.IsUndef("anomaly") {
				metrics.Set("fleetAnomaly", payload.Get("anomaly"))
			}
			if !payload.IsUndef("scheduleDrift") {
				metrics.Set("scheduleDrift", payload.Get("scheduleDrift"))
			}
			b.notifyStatusChange()
		}
		b.mu.Lock()
		listeners := append(([]func(*Obj))(nil), b.fleetListeners...)
		b.mu.Unlock()
		for _, fn := range listeners {
			fn(payload)
		}
	case "SCHEDULE_DRIFT_UPDATE":
		metrics, _ := b.workerMetrics.(*Obj)
		if metrics == nil {
			metrics = O()
			b.workerMetrics = metrics
		}
		metrics.Set("scheduleDrift", m.payload)
		b.notifyStatusChange()
	case "REPORT_CACHE_UPDATE":
		if payload != nil && truthy(payload.Get("timeframeHours")) && m.report != nil {
			b.reports.updateMemoryCache(payload.Get("timeframeHours"), m.report)
			b.notifyStatusChange()
		}
	case "DISRUPTIONS_UPDATE":
		if payload == nil {
			return
		}
		list, ok := payload.Get("disruptions").([]any)
		if !ok {
			return
		}
		ts := now
		if t := payload.Get("timestamp"); truthy(t) {
			ts = jsNumber(t)
		}
		b.s.tracker.syncAvisos(list, ts)
	case "PONG":
		b.lastHeartbeat = now
		b.lastHeartbeatAck = now
		b.isHealthy = true
		b.wedged = false
		if truthy(m.payload) {
			b.workerMetrics = m.payload
		} else {
			b.workerMetrics = nil
		}
		b.notifyStatusChange()
	}
}

// handleWorkerExit runs under b.s.mu and must never acquire k.w.mu (a wedged
// worker may still hold k.w.mu after forceStop closes k.exited).
func (b *WorkerBridge) handleWorkerExit(k *Worker) {
	b.mu.Lock()
	if b.worker != k {
		b.mu.Unlock()
		return
	}
	b.worker = nil
	pending := b.pending
	b.pending = map[float64]chan dbResult{}
	b.mu.Unlock()
	b.isHealthy = false
	b.workerPid = nil
	b.pendingReplacement = false
	b.pendingReplacementSince = 0
	for _, ch := range pending {
		ch <- dbResult{err: errors.New("Worker exited before DB response")}
	}
	if b.stabilityTimer != nil {
		b.stabilityTimer.Stop()
		b.stabilityTimer = nil
	}
	if b.isShuttingDown {
		b.notifyStatusChange()
		log.Printf("[WorkerBridge] Worker exited cleanly during shutdown.")
		return
	}
	log.Printf("[WorkerBridge] ⚠️ Worker exited unexpectedly.")
	b.restarts++
	b.consecutiveRestarts++
	b.notifyStatusChange()
	b.scheduleRestart("Worker exit (0/null)")
}

func (b *WorkerBridge) scheduleRestart(reason string) {
	if b.isShuttingDown || b.restartTimer != nil {
		return
	}
	delay := restartBackoffMs(b.consecutiveRestarts)
	log.Printf("[WorkerBridge] 🔄 Auto-restarting worker in %sms (attempt #%s, reason: %s)...", numToString(delay), numToString(b.restarts), reason)
	b.restartTimer = b.scheduleAfter(time.Duration(delay)*time.Millisecond, func() {
		b.s.mu.Lock()
		defer b.s.mu.Unlock()
		b.restartTimer = nil
		if !b.isShuttingDown {
			b.spawnWorker()
		}
	})
}

func (b *WorkerBridge) startHeartbeat() {
	b.stopHeartbeat()
	stop := make(chan struct{})
	b.heartbeatStop = stop
	pingInterval := b.pingInterval
	if pingInterval <= 0 {
		pingInterval = 15 * time.Second
	}
	watchdogInterval := b.watchdogInterval
	if watchdogInterval <= 0 {
		watchdogInterval = 5 * time.Second
	}
	go func() {
		ping := time.NewTicker(pingInterval)
		dog := time.NewTicker(watchdogInterval)
		defer ping.Stop()
		defer dog.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ping.C:
				func() {
					defer func() {
						if r := recover(); r != nil {
							log.Printf("[WorkerBridge] Recovered panic in heartbeat ping: %v\n%s", r, debug.Stack())
						}
					}()
					b.s.mu.Lock()
					defer b.s.mu.Unlock()
					if !b.isShuttingDown {
						b.send("PING")
					}
				}()
			case <-dog.C:
				func() {
					defer func() {
						if r := recover(); r != nil {
							log.Printf("[WorkerBridge] Recovered panic in heartbeat watchdog: %v\n%s", r, debug.Stack())
						}
					}()
					b.s.mu.Lock()
					defer b.s.mu.Unlock()
					b.watchdog()
				}()
			}
		}
	}()
}

func (b *WorkerBridge) watchdog() {
	b.mu.Lock()
	alive := b.worker != nil
	b.mu.Unlock()
	if !alive || b.isShuttingDown {
		return
	}
	now := float64(nowMs())
	if b.pendingReplacementTimedOut(now) {
		log.Printf("[WorkerBridge] ⚠️ Worker wedged (ignored SHUTDOWN >3m). Forcing replacement...")
		b.mu.Lock()
		old := b.worker
		b.worker = nil
		pending := b.pending
		b.pending = map[float64]chan dbResult{}
		b.mu.Unlock()
		b.wedged = true
		b.isHealthy = false
		b.workerPid = nil
		b.pendingReplacement = false
		b.pendingReplacementSince = 0
		if b.stabilityTimer != nil {
			b.stabilityTimer.Stop()
			b.stabilityTimer = nil
		}
		b.restarts++
		b.consecutiveRestarts++
		b.notifyStatusChange()
		for _, ch := range pending {
			ch <- dbResult{err: errors.New("Worker wedged and replaced")}
		}
		if old != nil {
			b.s.await(func() {
				old.forceStop()
			})
		}
		if !b.isShuttingDown {
			b.scheduleRestart("Worker wedged")
		}
		return
	}
	if !b.receivedReady {
		if b.startedAt > 0 && now-b.startedAt > 60000 {
			log.Printf("[WorkerBridge] ⚠️ Worker failed to send READY within 60s. Restarting...")
			b.isHealthy = false
			b.notifyStatusChange()
			b.restartWorker()
		}
		return
	}
	ref := now
	if ack, ok := b.lastHeartbeatAck.(float64); ok && ack != 0 {
		ref = ack
	} else if b.startedAt != 0 {
		ref = b.startedAt
	}
	if since := now - ref; since > b.pingTimeout {
		log.Printf("[WorkerBridge] ⚠️ Worker heartbeat timed out (%ss without PONG). Restarting hung worker...", numToString(jsRound(since/1000)))
		b.isHealthy = false
		b.notifyStatusChange()
		b.restartWorker()
	}
}

func (b *WorkerBridge) stopHeartbeat() {
	if b.heartbeatStop != nil {
		close(b.heartbeatStop)
		b.heartbeatStop = nil
	}
}

func (b *WorkerBridge) restartWorker() {
	if b.isShuttingDown || b.pendingReplacement {
		return
	}
	b.mu.Lock()
	alive := b.worker != nil
	b.mu.Unlock()
	if alive {
		b.pendingReplacement = true
		b.pendingReplacementSince = float64(nowMs())
		b.notifyStatusChange()
		b.send("SHUTDOWN")
		return
	}
	b.isHealthy = false
	b.notifyStatusChange()
	b.scheduleRestart("Heartbeat timeout")
}

func (b *WorkerBridge) pendingReplacementTimedOut(now float64) bool {
	return b.pendingReplacement && b.pendingReplacementSince > 0 && now-b.pendingReplacementSince > 3*60*1000
}

func (b *WorkerBridge) send(typ string) bool {
	b.mu.Lock()
	k := b.worker
	b.mu.Unlock()
	if k == nil {
		return false
	}
	return k.inbox.push(workerMsg{typ: typ})
}

// historyQuery is called with the server lock released.
func (b *WorkerBridge) historyQuery(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	k := b.worker
	if k == nil {
		b.mu.Unlock()
		return nil, errors.New("Worker not running")
	}
	b.nextID++
	id := b.nextID
	ch := make(chan dbResult, 1)
	b.pending[id] = ch
	b.mu.Unlock()
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if !k.inbox.push(workerMsg{typ: "DB_REQUEST", requestID: id, op: op, args: passJSON(args), ctx: reqCtx}) {
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
		return nil, errors.New("Channel closed")
	}
	t := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer t.Stop()
	select {
	case r := <-ch:
		return r.val, r.err
	case <-ctx.Done():
		b.mu.Lock()
		if b.pending[id] == ch {
			delete(b.pending, id)
			b.mu.Unlock()
			return nil, ctx.Err()
		}
		b.mu.Unlock()
		r := <-ch
		return r.val, r.err
	case <-t.C:
		b.mu.Lock()
		if b.pending[id] == ch {
			delete(b.pending, id)
			b.mu.Unlock()
			return nil, errors.New("DB request " + op + " timed out after " + numToString(timeoutMs) + "ms")
		}
		b.mu.Unlock()
		r := <-ch
		return r.val, r.err
	}
}

// shutdown is called holding the server lock; it waits with it released.
func (b *WorkerBridge) shutdown(timeout time.Duration) {
	if b.isShuttingDown {
		return
	}
	b.isShuttingDown = true
	b.isHealthy = false
	b.stopHeartbeat()
	if b.restartTimer != nil {
		b.restartTimer.Stop()
		b.restartTimer = nil
	}
	if b.stabilityTimer != nil {
		b.stabilityTimer.Stop()
		b.stabilityTimer = nil
	}
	b.pendingReplacement = false
	b.pendingReplacementSince = 0
	b.notifyStatusChange()
	b.mu.Lock()
	k := b.worker
	b.mu.Unlock()
	if k != nil {
		log.Printf("[WorkerBridge] Initiating graceful shutdown of ingestion worker...")
		waitBudget := max(0, timeout)
		k.inbox.push(workerMsg{typ: "SHUTDOWN", deadline: time.Now().Add(waitBudget)})
		b.s.await(func() {
			t := time.NewTimer(waitBudget)
			defer t.Stop()
			select {
			case <-k.exited:
			case <-t.C:
				log.Printf("[WorkerBridge] Worker did not exit gracefully within timeout.")
				k.inbox.close()
			}
		})
	}
	b.mu.Lock()
	if b.worker == k {
		b.worker = nil
	}
	pending := b.pending
	b.pending = map[float64]chan dbResult{}
	b.mu.Unlock()
	for _, ch := range pending {
		ch <- dbResult{err: errors.New("Server shutting down")}
	}
	b.outbox.close()
	b.workerPid = nil
	b.notifyStatusChange()
}

func (b *WorkerBridge) isRunning() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.worker != nil
}

func (b *WorkerBridge) getStatus() *Obj {
	running := b.isRunning()
	var pid any = b.workerPid
	if !truthy(pid) {
		if running {
			pid = float64(os.Getpid())
		} else {
			pid = nil
		}
	}
	uptime := 0.0
	if b.startedAt != 0 {
		uptime = math.Floor((float64(nowMs()) - b.startedAt) / 1000)
	}
	return O(
		"isHealthy", b.isHealthy,
		"pid", pid,
		"isRunning", running,
		"restarts", b.restarts,
		"consecutiveRestarts", b.consecutiveRestarts,
		"lastHeartbeat", b.lastHeartbeat,
		"lastHeartbeatAck", b.lastHeartbeatAck,
		"uptime", uptime,
		"mode", "fork",
		"metrics", b.workerMetrics,
	)
}
