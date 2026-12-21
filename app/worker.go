package main

// Port of src/workers/ingestionWorker.js. Node forks the worker as a child
// process; here it is a second World in the same process. Messages between
// the two still cross as JSON (Node's IPC serializes them), so neither side
// can hold on to the other's objects. The one exception is a report, which
// is already JSON and immutable (see reportcache.go).

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	nan = math.NaN()
	inf = math.Inf(1)
)

func itoa(n int) string { return strconv.Itoa(n) }

// readFileIfExists is fs.existsSync + readFileSync: nil, nil when absent.
func readFileIfExists(p string) ([]byte, error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

func newWorld(name string) *World {
	w := &World{name: name}
	w.siri = newSiriClient(w)
	w.fr = newFlightRecorder(w)
	w.tracker = newMataroTracker(w)
	return w
}

// spawn calls an async function: f runs at once, holding the lock the caller
// holds, until its first await or its end; then the caller carries on.
func (w *World) spawn(f func()) {
	ch := make(chan struct{})
	w.handoffs = append(w.handoffs, ch)
	go func() {
		defer w.release()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[World:%s] Recovered panic in spawned task: %v", w.name, r)
			}
		}()
		f()
	}()
	<-ch
}

// msgQueue is an unbounded FIFO: senders never block, as process.send does
// not.
type msgQueue[T any] struct {
	mu     sync.Mutex
	cond   *sync.Cond
	items  []T
	head   int
	closed bool
}

func newMsgQueue[T any]() *msgQueue[T] {
	q := &msgQueue[T]{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *msgQueue[T]) push(v T) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	q.items = append(q.items, v)
	q.cond.Signal()
	return true
}

// pushLatest is push for a queue whose items supersede each other (SSE fleet
// snapshots): when max items are already waiting, they are dropped
// and only v is kept, so a reader that stalls holds one frame, not a backlog.
func (q *msgQueue[T]) pushLatest(v T, max int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if len(q.items)-q.head >= max {
		var zero T
		for i := q.head; i < len(q.items); i++ {
			q.items[i] = zero
		}
		q.items = q.items[:0]
		q.head = 0
	}
	q.items = append(q.items, v)
	q.cond.Signal()
	return true
}

func (q *msgQueue[T]) popLocked() (T, bool) {
	var zero T
	if q.head == len(q.items) {
		return zero, false
	}
	v := q.items[q.head]
	q.items[q.head] = zero
	q.head++
	if q.head == len(q.items) {
		if cap(q.items) > 1024 {
			q.items = nil
		} else {
			q.items = q.items[:0]
		}
		q.head = 0
	} else if q.head >= 64 && q.head*2 >= len(q.items) {
		n := copy(q.items, q.items[q.head:])
		for i := n; i < len(q.items); i++ {
			q.items[i] = zero
		}
		q.items = q.items[:n]
		q.head = 0
	}
	return v, true
}

func (q *msgQueue[T]) pop() (T, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.head == len(q.items) && !q.closed {
		q.cond.Wait()
	}
	return q.popLocked()
}

func (q *msgQueue[T]) close() {
	q.mu.Lock()
	q.closed = true
	q.cond.Broadcast()
	q.mu.Unlock()
}

// passJSON is what a value looks like after Node's IPC: JSON.parse of its
// JSON. Undefined stays Undefined (the key is simply absent); a report entry
// is already JSON.
func passJSON(v any) any {
	switch x := v.(type) {
	case undefinedT:
		return Undefined
	case *reportEntry:
		if x == nil {
			return nil
		}
		return x
	}
	return jsonClone(v)
}

const (
	workerPollerDaemonStopTimeout = 3 * time.Second
	workerHandlerDrainTimeout     = 2 * time.Second
	workerPersistenceReserve      = 3 * time.Second
)

// workerMsg is a message from the server to the worker.
type workerMsg struct {
	typ       string
	requestID float64
	op        string
	args      any
	ctx       context.Context
	deadline  time.Time
}

// serverMsg is a message from the worker to the server.
type serverMsg struct {
	typ     string
	payload any
	report  *reportEntry // REPORT_CACHE_UPDATE
	sender  *Worker
	// DB_RESPONSE
	requestID float64
	ok        bool
	result    any
	errMsg    string
}

type Worker struct {
	w                   *World
	db                  *HistoryDB
	reports             *ReportCache
	registry            *TrackerRegistry
	daemon              *IngestionDaemon
	stopRt              func()          // stops the GTFS-RT pollers (a no-op unless ARRIBO_GTFSRT=1)
	stopMov             func()          // stops the Moventis poller (a no-op unless ARRIBO_MOVENTIS=1)
	stopSag             func()          // stops the Sagalés poller (a no-op unless ARRIBO_SAGALES=1)
	stopAmbV            func()          // stops the AMB vehicle-GPS poller (a no-op unless ARRIBO_AMB_VEHICLES=1)
	stopGir             func()          // stops the TMG Girona bus estimator (a no-op unless ARRIBO_GIRONA=1)
	stopLleida          func()          // stops the Moventis Lleida hub poller (a no-op unless ARRIBO_MOVENTIS_ALL=1)
	stopMovNap          func()          // stops the Moventis Sarfa/Costa/TCC hub poller (a no-op unless ARRIBO_MOVENTIS_ALL=1)
	stopReus            func()          // stops the Reus Transport bus estimator (a no-op unless ARRIBO_REUS=1)
	stopFgcMeta         func()          // stops the FGC Open Data station ridership sync
	stopBusG            func()          // flushes and stops the multi-operator bus gap store
	stopLiveD           func()          // flushes persisted non-SQLite live delay samples
	pollersMu           sync.Mutex      // guards poller stop handles for safe teardown/replacement
	railTT              *railTimetables // shared read-only rail timetables pool (app/raildepartures.go)
	inbox               *msgQueue[workerMsg]
	out                 func(serverMsg)
	born                time.Time
	exited              chan struct{}
	exitOnce            sync.Once
	shuttingDown        atomic.Bool
	dbQueueDone         chan struct{}
	handlerWG           sync.WaitGroup
	pollerStopTimeout   time.Duration
	storeStopTimeout    time.Duration
	handlerDrainTimeout time.Duration
}

func newWorker(out func(serverMsg)) *Worker {
	w := newWorld("worker")
	k := &Worker{
		w:      w,
		db:     newHistoryDB(),
		railTT: &sharedRailTT,
		inbox:  newMsgQueue[workerMsg](),
		out:    out,
		born:   time.Now(),
		exited: make(chan struct{}),
	}
	k.reports = newReportCache(w)
	k.registry = newTrackerRegistry(w.tracker)
	k.daemon = newIngestionDaemon(w, k.db, k.reports)
	k.daemon.setIpcCallback(k.sendToMaster)
	return k
}

func (k *Worker) sendToMaster(typ string, payload any) {
	m := serverMsg{typ: typ}
	switch typ {
	case "REPORT_CACHE_UPDATE":
		if p, ok := payload.(*Obj); ok {
			e, _ := p.Get("report").(*reportEntry)
			m.report = e
			rest := p.Clone()
			rest.Delete("report")
			m.payload = passJSON(rest)
		}
	case "FLEET_UPDATE":
		// FLEET_UPDATE carries pre-built immutable vehicle snapshots (without
		// history) in-process; pass directly without recursive passJSON cloning.
		m.payload = payload
	default:
		m.payload = passJSON(payload)
	}
	k.out(m)
}

// boot is bootWorker(); then the worker takes messages.
func (k *Worker) boot() {
	log.Printf("[Worker] ⚡ Ingestion Worker initializing (PID: %d)...", os.Getpid())
	k.w.mu.Lock()
	if !k.db.init() {
		log.Printf("[Worker] Fatal: SQLite initialization failed")
		k.exit()
		k.w.mu.Unlock()
		return
	}
	k.reports.setDatabase(k.db)
	k.reports.setIpcCallback(k.sendToMaster)
	k.w.fr.enablePersistence(k.db)
	k.w.fr.setHistoryGateway(func(op string, args *Obj) (any, error) {
		k.w.mu.Lock()
		defer k.w.mu.Unlock()
		return k.executeDbOperation(context.Background(), op, args)
	})
	k.registry.isInitialized = true
	k.daemon.start()
	stopBusG := startBusGapStore()
	stopLiveD := startLiveDelayStore()
	stopRt := startGtfsRtPollers()
	stopMov := startMoventisPoller()
	stopSag := startSagalesPoller()
	stopAmbV := startAmbVehiclesPoller()
	stopGir := startGironaPoller()
	stopLleida := startLleidaPoller()
	stopMovNap := startMovNapLivePoller()
	stopReus := startReusPoller()
	var stopFgcMeta func()
	if os.Getenv("ARRIBO_GTFSRT") == "1" {
		stopFgcMeta = startFgcRidershipSync(os.Getenv("DATA_DIR"))
	}
	k.pollersMu.Lock()
	k.stopBusG = stopBusG
	k.stopLiveD = stopLiveD
	k.stopRt = stopRt
	k.stopMov = stopMov
	k.stopSag = stopSag
	k.stopAmbV = stopAmbV
	k.stopGir = stopGir
	k.stopLleida = stopLleida
	k.stopMovNap = stopMovNap
	k.stopReus = stopReus
	k.stopFgcMeta = stopFgcMeta
	k.pollersMu.Unlock()
	k.sendToMaster("WORKER_READY", O("pid", float64(os.Getpid()), "version", "3.0.0-mataro"))
	log.Printf("[Worker] ✅ Ingestion Worker Ready and Listening.")
	k.w.mu.Unlock()
	go k.dispatch()
}

// stopPollers atomically claims all poller stop hooks so each runs at most once,
// invokes them concurrently, and returns a channel closed when all complete.
func (k *Worker) stopPollers() <-chan struct{} {
	k.pollersMu.Lock()
	stops := []func(){k.stopMov, k.stopSag, k.stopAmbV, k.stopGir, k.stopLleida, k.stopMovNap, k.stopReus, k.stopRt, k.stopFgcMeta}
	k.stopMov = nil
	k.stopSag = nil
	k.stopAmbV = nil
	k.stopGir = nil
	k.stopLleida = nil
	k.stopMovNap = nil
	k.stopReus = nil
	k.stopRt = nil
	k.stopFgcMeta = nil
	k.pollersMu.Unlock()

	var stopWG sync.WaitGroup
	for _, stop := range stops {
		if stop != nil {
			stopWG.Add(1)
			go func(fn func()) {
				defer stopWG.Done()
				fn()
			}(stop)
		}
	}
	stopDone := make(chan struct{})
	go func() {
		stopWG.Wait()
		close(stopDone)
	}()
	return stopDone
}

// claimStores atomically claims store flush/stop hooks so each runs at most once.
func (k *Worker) claimStores() (stopLiveD, stopBusG func()) {
	k.pollersMu.Lock()
	stopLiveD, stopBusG = k.stopLiveD, k.stopBusG
	k.stopLiveD, k.stopBusG = nil, nil
	k.pollersMu.Unlock()
	return stopLiveD, stopBusG
}

// stopStoresBounded claims store stop hooks and runs them concurrently up to timeout.
func (k *Worker) stopStoresBounded(timeout time.Duration) {
	stopLiveD, stopBusG := k.claimStores()
	if stopLiveD == nil && stopBusG == nil {
		return
	}
	var stopWG sync.WaitGroup
	for _, stop := range []func(){stopLiveD, stopBusG} {
		if stop != nil {
			stopWG.Add(1)
			go func(fn func()) {
				defer stopWG.Done()
				fn()
			}(stop)
		}
	}
	done := make(chan struct{})
	go func() {
		stopWG.Wait()
		close(done)
	}()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
		log.Printf("[Worker] Force-stop store flush timed out after %s; continuing", timeout)
	}
}

// forceStop tears down a wedged worker's inbox, daemon timers, pollers,
// live stores, SQLite pools, and exited channel without blocking on k.w.mu
// (which a wedged worker may still hold). Shared k.railTT is left open for
// the replacement worker.
func (k *Worker) forceStop() {
	k.inbox.close()
	if k.daemon != nil {
		k.daemon.cancelTimers()
	}
	k.stopPollers()
	storeStopTimeout := k.storeStopTimeout
	if storeStopTimeout <= 0 {
		storeStopTimeout = 500 * time.Millisecond
	}
	k.stopStoresBounded(storeStopTimeout)
	if k.db != nil {
		k.db.forceClose()
	}
	k.exit()
}

// dispatch routes control messages (PING, SHUTDOWN) outside the 32-slot
// DB_REQUEST semaphore so database bursts cannot stall heartbeats or shutdown.
func (k *Worker) dispatch() {
	dbQueue := newMsgQueue[workerMsg]()
	dbQueueDone := make(chan struct{})
	dbQueueStop := make(chan struct{})
	k.dbQueueDone = dbQueueDone
	defer dbQueue.close()
	rejectOnShutdown := func(m workerMsg) {
		if m.typ == "DB_REQUEST" && m.requestID != 0 {
			k.out(serverMsg{
				typ:       "DB_RESPONSE",
				requestID: m.requestID,
				ok:        false,
				errMsg:    "worker shutting down",
			})
		}
	}
	go func() {
		defer close(dbQueueDone)
		sem := make(chan struct{}, 32)
		for {
			m, ok := dbQueue.pop()
			if !ok {
				return
			}
			if k.shuttingDown.Load() {
				rejectOnShutdown(m)
				continue
			}
			select {
			case sem <- struct{}{}:
			case <-dbQueueStop:
				rejectOnShutdown(m)
				continue
			}
			if k.shuttingDown.Load() {
				<-sem
				rejectOnShutdown(m)
				continue
			}
			k.handlerWG.Add(1)
			k.w.mu.Lock()
			go func(m workerMsg) {
				defer k.handlerWG.Done()
				defer func() { <-sem }()
				k.runMessageLocked(m)
			}(m)
		}
	}()
	for {
		m, ok := k.inbox.pop()
		if !ok {
			return
		}
		switch m.typ {
		case "SHUTDOWN":
			k.shuttingDown.Store(true)
			close(dbQueueStop)
			dbQueue.close()
			go k.runMessage(m)
			return
		case "PING":
			go k.runMessage(m)
		default:
			dbQueue.push(m)
		}
	}
}

func (k *Worker) runMessage(m workerMsg) {
	k.w.mu.Lock()
	k.runMessageLocked(m)
}

func (k *Worker) runMessageLocked(m workerMsg) {
	defer k.w.mu.Unlock()
	replied := false
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[Worker] Recovered panic handling %s: %v", m.typ, r)
			if m.typ == "DB_REQUEST" && m.requestID != 0 && !replied {
				replied = true
				k.out(serverMsg{
					typ:       "DB_RESPONSE",
					requestID: m.requestID,
					ok:        false,
					errMsg:    fmt.Sprintf("worker panic handling %s: %v", m.op, r),
				})
			}
		}
	}()
	k.handleMasterMessage(m, &replied)
}

func (k *Worker) exit() {
	k.exitOnce.Do(func() {
		k.inbox.close()
		close(k.exited)
	})
}

func (k *Worker) handleMasterMessage(m workerMsg, replied *bool) {
	switch m.typ {
	case "PING":
		k.sendToMaster("PONG", k.pongPayload())
	case "TRIGGER_POLL":
		k.daemon.pollMataroVehicles()
	case "GENERATE_REPORT":
		k.reports.generateAllReports(k.registry.getAllLines())
		k.sendToMaster("REPORT_GENERATED", O("timestamp", float64(nowMs())))
	case "DB_REQUEST":
		sendResp := func(resp serverMsg) {
			if replied != nil {
				if *replied {
					return
				}
				*replied = true
			}
			k.out(resp)
		}
		if m.requestID == 0 || m.op == "" {
			if m.requestID != 0 {
				sendResp(serverMsg{typ: "DB_RESPONSE", requestID: m.requestID, ok: false, errMsg: "bad request"})
			}
			return
		}
		if k.shuttingDown.Load() {
			sendResp(serverMsg{typ: "DB_RESPONSE", requestID: m.requestID, ok: false, errMsg: "worker shutting down"})
			return
		}
		if m.ctx != nil && m.ctx.Err() != nil {
			sendResp(serverMsg{typ: "DB_RESPONSE", requestID: m.requestID, ok: false, errMsg: m.ctx.Err().Error()})
			return
		}
		res, err := k.executeDbOperation(m.ctx, m.op, m.args)
		if err != nil {
			msg := err.Error()
			if msg == "" {
				msg = "Error"
			}
			sendResp(serverMsg{typ: "DB_RESPONSE", requestID: m.requestID, ok: false, errMsg: msg})
			return
		}
		var cloned any
		if isReadOnlyDbOp(m.op) {
			k.w.await(func() {
				cloned = passJSON(res)
			})
		} else {
			cloned = passJSON(res)
		}
		sendResp(serverMsg{typ: "DB_RESPONSE", requestID: m.requestID, ok: true, result: cloned})
	case "SHUTDOWN":
		log.Printf("[Worker] Graceful shutdown requested by master...")
		k.shuttingDown.Store(true)
		k.inbox.close()
		clampStage := func(capDur time.Duration) time.Duration {
			if m.deadline.IsZero() {
				return capDur
			}
			avail := time.Until(m.deadline) - workerPersistenceReserve
			if avail <= 0 {
				return 0
			}
			if avail < capDur {
				return avail
			}
			return capDur
		}
		pollerDaemonTimeout := k.pollerStopTimeout
		if pollerDaemonTimeout <= 0 {
			pollerDaemonTimeout = workerPollerDaemonStopTimeout
		}
		if k.daemon != nil && k.daemon.stopTimeout > 0 && k.daemon.stopTimeout < pollerDaemonTimeout {
			pollerDaemonTimeout = k.daemon.stopTimeout
		}
		handlerDrainTimeout := k.handlerDrainTimeout
		if handlerDrainTimeout <= 0 {
			handlerDrainTimeout = workerHandlerDrainTimeout
		}
		// Stop feeder pollers and cancel/drain daemon tasks in parallel under a shared 3s cap.
		stopDone := k.stopPollers()
		var daemonDone <-chan struct{}
		if k.daemon != nil {
			daemonDone = k.daemon.beginStop()
		}
		drainDone := make(chan struct{})
		go func() {
			if stopDone != nil {
				<-stopDone
			}
			if daemonDone != nil {
				<-daemonDone
			}
			close(drainDone)
		}()
		pollerDaemonBudget := clampStage(pollerDaemonTimeout)
		k.w.await(func() {
			if pollerDaemonBudget <= 0 {
				select {
				case <-drainDone:
				default:
					log.Printf("[Worker] Shutdown poller/daemon drain skipped (preserving persistence window); continuing")
				}
				return
			}
			t := time.NewTimer(pollerDaemonBudget)
			defer t.Stop()
			select {
			case <-drainDone:
			case <-t.C:
				log.Printf("[Worker] Shutdown poller/daemon drain timed out after %s; continuing", pollerDaemonBudget)
			}
		})
		// Wait for the dbQueue consumer to exit before handlerWG.Wait() so no
		// concurrent handlerWG.Add(1) can race with Wait().
		if dbQueueDone := k.dbQueueDone; dbQueueDone != nil {
			k.w.await(func() {
				<-dbQueueDone
			})
		}
		// Drain in-flight DB_REQUEST and master message handlers under a 2s cap before persistence flushes and SQLite close.
		handlersDone := make(chan struct{})
		go func() {
			k.handlerWG.Wait()
			close(handlersDone)
		}()
		handlerBudget := clampStage(handlerDrainTimeout)
		k.w.await(func() {
			if handlerBudget <= 0 {
				select {
				case <-handlersDone:
				default:
					log.Printf("[Worker] Shutdown handler drain skipped (preserving persistence window); continuing")
				}
				return
			}
			t := time.NewTimer(handlerBudget)
			defer t.Stop()
			select {
			case <-handlersDone:
			case <-t.C:
				log.Printf("[Worker] Shutdown handler drain timed out after %s; continuing", handlerBudget)
			}
		})
		// Reserved persistence flush window: flush stores and visits, then close timetables and SQLite (WAL checkpoint).
		stopLiveD, stopBusG := k.claimStores()
		if stopLiveD != nil {
			stopLiveD()
		}
		if stopBusG != nil {
			stopBusG()
		}
		if k.daemon != nil {
			k.daemon.flushAllVisits()
			k.daemon.writeRailVisits()
			log.Printf("[IngestionDaemon] Ingestion Daemon Stopped.")
		}
		if k.railTT != nil {
			k.railTT.close()
		}
		if k.db != nil {
			k.db.close()
		}
		k.exit()
	default:
		log.Printf("[Worker] Unhandled master message type: %s", m.typ)
	}
}

var processBornWorker = time.Now()

func (k *Worker) pongPayload() *Obj {
	vehicles := k.w.fr.getAllVehicles()
	last := 0.0
	for _, raw := range vehicles {
		v, _ := raw.(*Obj)
		x := 0.0
		if v != nil {
			x = jsNumber(v.Get("observedAt"))
			if !truthyNum(x) {
				x = jsNumber(v.Get("timestamp"))
			}
			if !truthyNum(x) {
				x = nan
				if ms, ok := parseDateJS(jsString(v.Get("recordedAt"))); ok {
					x = float64(ms)
				}
			}
			if !truthyNum(x) {
				x = 0
			}
		}
		if x > last {
			last = x
		}
	}
	var lastObs any = nil
	if last != 0 {
		lastObs = last
	}
	return O(
		"timestamp", float64(nowMs()),
		"pid", float64(os.Getpid()),
		"memory", memoryUsage(),
		"uptime", time.Since(k.born).Seconds(),
		"activeVehicles", float64(len(vehicles)),
		"upstream", k.w.siri.getUpstreamStatus(),
		"noticesUpdatedAt", or(k.daemon.noticesUpdatedAt, nil),
		"upstreamCanary", or(k.daemon.upstreamCanary, nil),
		"fleetAnomaly", or(k.daemon.fleetAnomaly, nil),
		"scheduleDrift", or(k.daemon.scheduleDrift, nil),
		"lastObservationAt", lastObs,
	)
}

func truthyNum(x float64) bool { return x != 0 && !math.IsNaN(x) }

// memoryUsage has the shape of process.memoryUsage().
func memoryUsage() *Obj {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	rss := float64(ms.Sys)
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 1 {
			if pages, err := strconv.ParseFloat(f[1], 64); err == nil {
				rss = pages * float64(os.Getpagesize())
			}
		}
	}
	return O(
		"rss", rss,
		"heapTotal", float64(ms.HeapSys),
		"heapUsed", float64(ms.HeapAlloc),
		"external", 0.0,
		"arrayBuffers", 0.0,
	)
}

func isReadOnlyDbOp(op string) bool {
	switch op {
	case "getVehicleTrail", "getLineDelayStats", "getJournalismReport", "getMonthlyReport", "exportDelayLogsCsv",
		"exportStopVisitsCsv", "getDelayIncidents", "inspectDelayIncident", "getRailLineStats", "getNetworkReport",
		"getRailHistory", "getOperatorLineReport", "planRail", "getRailDepartures", "getOperatorReport",
		"getGpsGapHotspots", "getGpsGapPasses", "getGpsGapPaths", "getGtfsFeedHealth":
		return true
	}
	return false
}

func (k *Worker) executeDbOperation(ctx context.Context, op string, rawArgs any) (res any, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[Worker] %s failed: %v", op, r)
			err = errors.New(jsString(r))
		}
	}()
	args, _ := rawArgs.(*Obj)
	if args == nil {
		args = O()
	}
	db := k.db
	siri := k.w.siri
	switch op {
	case "getVehicleTrail":
		vid := args.Get("vehicleId")
		mins := jsNumber(coalesce(args.Get("minutesBack"), 60.0))
		k.w.await(func() { res = db.getVehicleTrail(vid, mins) })
		return res, nil
	case "getLineDelayStats":
		lc := args.Get("lineCode")
		hrs := coalesce(args.Get("hours"), 24.0)
		lid := args.Get("lineId")
		k.w.await(func() { res = db.getLineDelayStats(lc, hrs, lid) })
		return res, nil
	case "getMataroAvisos":
		avisos := k.w.tracker.fetchAvisos()
		return O("avisos", avisos, "timestamp", k.w.tracker.avisosCacheTime), nil
	case "getMataroLiveVehicles":
		siri.lastError = nil
		r, err := siri.getLiveVehicles(jsString(or(args.Get("lineRef"), "")))
		if err != nil {
			return nil, err
		}
		if truthy(siri.lastError) {
			return nil, errors.New("SIRI " + jsString(siri.lastError))
		}
		return derefList(r), nil
	case "getMataroStopArrivals":
		siri.lastError = nil
		r, err := siri.getStopArrivalsOpt(jsString(or(args.Get("stopId"), "")), jsString(or(args.Get("lineRef"), "")), truthy(args.Get("bypassCache")), false)
		if err != nil {
			return nil, err
		}
		if truthy(siri.lastError) {
			return nil, errors.New("SIRI " + jsString(siri.lastError))
		}
		return derefList(r), nil
	case "getJournalismReport":
		hrs := args.Get("hours")
		cat := k.catalogArg(args)
		k.w.await(func() { res = db.getJournalismReport(hrs, cat) })
		return res, nil
	case "getMonthlyReport":
		month := args.Get("month")
		cat := k.catalogArg(args)
		k.w.await(func() { res = db.getMonthlyReport(month, cat) })
		return res, nil
	case "exportDelayLogsCsv":
		hrs, page, pageSize, raw := args.Get("hours"), args.Get("page"), args.Get("pageSize"), args.Get("raw")
		k.w.await(func() { res = db.exportDelayLogsCsv(hrs, page, pageSize, raw) })
		return res, nil
	case "exportStopVisitsCsv":
		hrs, page, pageSize, raw := args.Get("hours"), args.Get("page"), args.Get("pageSize"), args.Get("raw")
		k.w.await(func() { res = db.exportStopVisitsCsv(hrs, page, pageSize, raw) })
		return res, nil
	case "getDelayIncidents":
		k.w.await(func() { res = db.getDelayIncidents(args) })
		return res, nil
	case "inspectDelayIncident":
		k.w.await(func() { res = db.inspectDelayIncident(args) })
		return res, nil
	case "getRailLineStats":
		agencyID, line, hrs := jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("hours"))
		var st *Obj
		k.w.await(func() { st, err = db.getRailLineStats(agencyID, line, hrs) })
		if st == nil {
			return nil, err // an untyped nil: the answer is null
		}
		return st, err
	case "getNetworkReport":
		hrs := jsNumber(args.Get("hours"))
		k.w.await(func() {
			res, err = db.getNetworkReport(hrs, gtfsRtFeedStats(), k.railScheduledHours(ctx, hrs))
		})
		return res, err
	case "getRailHistory":
		agencyID, line, days := jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("days"))
		k.w.await(func() { res, err = db.getRailHistory(agencyID, line, days) })
		return res, err
	case "getOperatorLineReport":
		agencyID, line, hrs := jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("hours"))
		k.w.await(func() { res, err = db.getOperatorLineReport(agencyID, line, hrs) })
		return res, err
	case "planRail":
		k.w.await(func() { res, err = k.railPlanOp(ctx, args) })
		return res, err
	case "getRailDepartures":
		k.w.await(func() { res, err = k.railDeparturesOp(ctx, args) })
		return res, err
	case "getOperatorReport":
		hrs := jsNumber(args.Get("hours"))
		td := jsNumber(args.Get("trendDays"))
		k.w.await(func() {
			var rep *Obj
			rep, err = db.getOperatorReport(hrs, gtfsRtFeedStats())
			if err != nil || rep == nil {
				res = rep
				return
			}
			if td > 0 {
				for _, raw := range rep.Arr("operators") {
					op, ok := raw.(*Obj)
					if !ok || op == nil || op.Str("tier") == "timetable" || op.Get("hasHistory") == false {
						continue
					}
					id := op.Str("id")
					if hist, herr := db.getRailHistory(id, "", td); herr == nil && hist != nil {
						hist.Set("name", op.Get("name"))
						hist.Set("shortName", op.Get("shortName"))
						op.Set("trend", hist)
					}
				}
			}
			res = rep
		})
		return res, err
	case "getGpsGapHotspots":
		opts := gapOpts{days: args.Get("days"), lineCode: args.Get("lineCode"),
			vehicleID: args.Get("vehicleId"), hide: args.Get("hide"), now: float64(nowMs()), agency: jsString(or(args.Get("agency"), ""))}
		k.w.await(func() { res = db.getGpsGapHotspots(opts) })
		return res, nil
	case "getGpsGapPasses":
		ids, days := args.Get("ids"), args.Get("days")
		now := float64(nowMs())
		k.w.await(func() { res = db.getGpsGapPasses(ids, days, now) })
		return res, nil
	case "getGpsGapPaths":
		return k.gpsGapPaths(args.Get("ids"))
	case "getGtfsFeedHealth":
		ttPool := k.railTT
		if ttPool == nil {
			ttPool = &sharedRailTT
		}
		now := time.Now()
		if ms := jsNumber(args.Get("nowMs")); isFinite(ms) && ms > 0 {
			now = time.UnixMilli(int64(ms))
		}
		k.w.await(func() {
			if err = ctx.Err(); err != nil {
				return
			}
			list := gtfsFeedHealthListFrom(ctx, ttPool, now)
			if err = ctx.Err(); err != nil {
				return
			}
			res = list
		})
		return res, err
	case "generateReport":
		var catalog any
		if l, ok := args.Get("allLinesCatalog").([]any); ok {
			catalog = l
		} else {
			catalog = k.registry.getAllLines()
		}
		return k.reports.generateAndSaveReport(args.Get("hours"), catalog)
	case "checkScheduleDrift":
		return k.daemon.checkScheduleDriftCtx(ctx), nil
	}
	return nil, errors.New("Unknown DB operation: " + op)
}

func derefList(p *[]any) any {
	if p == nil {
		return nil
	}
	return *p
}

func (k *Worker) catalogArg(args *Obj) any {
	if c := args.Get("allLinesCatalog"); truthy(c) {
		return c
	}
	return k.registry.getAllLines()
}

// gapNorm is gapPath.js's norm(): {lat, lon} or {Latitude, Longitude}.
func gapNorm(c any) LatLon {
	o, _ := c.(*Obj)
	if o == nil {
		// Number(undefined.lat) throws in the source; a route point is
		// always an object.
		return LatLon{nan, nan}
	}
	lat := o.Get("lat")
	if isUndef(lat) {
		lat = o.Get("Latitude")
	}
	lon := o.Get("lon")
	if isUndef(lon) {
		lon = o.Get("Longitude")
	}
	return LatLon{jsNumber(lat), jsNumber(lon)}
}

func (k *Worker) gpsGapPaths(ids any) ([]any, error) {
	var gaps []*Obj
	var err error
	k.w.await(func() {
		gaps, err = k.db.getGpsGapsByIds(ids)
	})
	if err != nil {
		return nil, err
	}
	routesByCode := make(map[string][]*Obj, len(gaps))
	for _, g := range gaps {
		code := reLeadingUpperL.ReplaceAllString(jsString(g.Get("lineCode")), "")
		if _, ok := routesByCode[code]; !ok {
			routesByCode[code] = k.w.tracker.routes(code)
		}
	}
	var out []any
	k.w.await(func() {
		out = make([]any, 0, len(gaps))
		for _, g := range gaps {
			routes := routesByCode[reLeadingUpperL.ReplaceAllString(jsString(g.Get("lineCode")), "")]
			pref := jsNumber(g.Get("direction"))
			if !truthyNum(pref) {
				pref = 0
			}
			order := []float64{pref}
			for i := range routes {
				if float64(i) != pref {
					order = append(order, float64(i))
				}
			}
			lost := LatLon{g.Num("lostLat"), g.Num("lostLon")}
			reg := LatLon{g.Num("regainedLat"), g.Num("regainedLon")}
			found := false
			for _, i := range order {
				var coords []LatLon
				if i >= 0 && i == math.Trunc(i) && int(i) < len(routes) && routes[int(i)] != nil {
					raw, _ := routes[int(i)].Get("coords").([]any)
					coords = make([]LatLon, len(raw))
					for j, c := range raw {
						coords[j] = gapNorm(c)
					}
				}
				path, length, ok := gapPathCompute(coords, lost, reg, g.Num("gapSec"))
				if ok {
					out = append(out, O("id", g.Get("id"), "lineCode", g.Get("lineCode"), "vehicleId", g.Get("vehicleId"),
						"lostTs", g.Get("lostTs"), "gapSec", g.Get("gapSec"), "lengthM", length, "path", path))
					found = true
					break
				}
			}
			if !found {
				out = append(out, O("id", g.Get("id"), "lineCode", g.Get("lineCode"), "vehicleId", g.Get("vehicleId"),
					"lostTs", g.Get("lostTs"), "gapSec", g.Get("gapSec"), "lengthM", nil, "path", nil))
			}
		}
	})
	return out, nil
}
