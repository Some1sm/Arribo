package main

// Port of src/workers/ingestionWorker.js. Node forks the worker as a child
// process; here it is a second World in the same process. Messages between
// the two still cross as JSON (Node's IPC serializes them), so neither side
// can hold on to the other's objects. The one exception is a report, which
// is already JSON and immutable (see reportcache.go).

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const (
	workerPollerDaemonStopTimeout = 3 * time.Second
	workerHandlerDrainTimeout     = 2 * time.Second
	workerPersistenceReserve      = 3 * time.Second
)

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
