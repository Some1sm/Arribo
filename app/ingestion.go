package main

// Port of src/ingestionDaemon.js: the worker's polling loop. Every method
// runs holding the worker World's lock, as the source runs on the worker's
// event loop; timers take the lock before they call in.

import (
	"log"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

type openVisit struct {
	key            string
	vehicleID      any
	lineCode       string
	direction      string
	stopName       any
	toSeq          any
	firstTs        float64
	lastTs         float64
	lastDelay      float64
	count          float64
	scheduledTime  string
	actualTime     string
	timesSource    string
	isRealTime     bool
	lastObservedAt any // float64 or nil
	passingAt      any // float64 or nil
}

const (
	daemonStopTimeout      = 4 * time.Second
	visitExpiryMs          = 5 * 60 * 1000
	maxLastObservedEntries = 1000
)

type IngestionDaemon struct {
	w         *World
	db        *HistoryDB
	reports   *ReportCache
	isRunning bool
	stopping  atomic.Bool

	openVisits     *JSMap // vehId -> *openVisit
	lastObservedAt *JSMap // vehId -> float64 (last processed observedAt across visit flushes)
	stopCh         chan struct{}
	timersMu       sync.Mutex
	wg             sync.WaitGroup
	stopTimeout    time.Duration

	ipc              func(typ string, payload any)
	lastFleetEmit    float64
	fleetEmitPending bool
	lastWarnAt       map[string]float64
	upstreamCanary   any // *Obj or nil
	fleetAnomaly     any // string or nil
	zeroFleetSince   float64
	scheduleDrift    any // *Obj or nil
	lastDriftDate    string
	driftInFlight    bool
	noticesUpdatedAt any
	gpsGaps          *GpsGapDetector
	retryRailVisits  []railVisit

	// fetchPage replaces the timetable download in tests.
	fetchPage func(url string) (string, error)
	// nowFn overrides the wall clock in tests when non-nil.
	nowFn func() float64
	// afterFunc overrides deferred timer scheduling in tests when non-nil.
	afterFunc func(stop chan struct{}, delay time.Duration, fn func())
}

func newIngestionDaemon(w *World, db *HistoryDB, reports *ReportCache) *IngestionDaemon {
	return &IngestionDaemon{
		w:                w,
		db:               db,
		reports:          reports,
		openVisits:       newJSMap(),
		lastObservedAt:   newJSMap(),
		lastWarnAt:       map[string]float64{},
		gpsGaps:          newGpsGapDetector(),
		noticesUpdatedAt: Undefined,
	}
}

func (d *IngestionDaemon) nowMsF() float64 {
	if d.nowFn != nil {
		return d.nowFn()
	}
	return float64(nowMs())
}

func (d *IngestionDaemon) recordProcessedObservedAt(mapKey string, obs float64) {
	if d.lastObservedAt == nil {
		d.lastObservedAt = newJSMap()
	}
	// Refresh insertion order so active vehicles are not evicted ahead of idle ones.
	d.lastObservedAt.Delete(mapKey)
	d.lastObservedAt.Set(mapKey, obs)
	for d.lastObservedAt.Len() > maxLastObservedEntries {
		d.lastObservedAt.DeleteOldest()
	}
}

func (d *IngestionDaemon) setIpcCallback(fn func(typ string, payload any)) { d.ipc = fn }

func (d *IngestionDaemon) emitIpc(typ string, payload any) {
	if d.ipc != nil {
		d.ipc(typ, payload)
	}
}

func (d *IngestionDaemon) emitFleetUpdate() {
	now := d.nowMsF()
	if d.lastFleetEmit != 0 && now-d.lastFleetEmit < 500 {
		if !d.fleetEmitPending {
			d.fleetEmitPending = true
			delay := time.Duration(500-(now-d.lastFleetEmit)) * time.Millisecond
			if delay < 10*time.Millisecond {
				delay = 10 * time.Millisecond
			}
			d.timersMu.Lock()
			stop := d.stopCh
			d.timersMu.Unlock()
			if d.stopping.Load() || stop == nil {
				d.fleetEmitPending = false
				return
			}
			schedule := d.after
			if d.afterFunc != nil {
				schedule = d.afterFunc
			}
			schedule(stop, delay, func() {
				d.fleetEmitPending = false
				d.emitFleetUpdate()
			})
		}
		return
	}
	d.fleetEmitPending = false
	d.lastFleetEmit = now
	vehicles := d.w.fr.getAllVehicles()
	d.emitIpc("FLEET_UPDATE", O(
		"timestamp", now,
		"vehicles", vehicles,
		"anomaly", d.fleetAnomaly,
		"upstreamCanary", d.upstreamCanary,
		"scheduleDrift", d.scheduleDrift,
	))
}

func (d *IngestionDaemon) warnThrottled(key, message string) {
	now := d.nowMsF()
	if now-d.lastWarnAt[key] < 5*60*1000 {
		return
	}
	d.lastWarnAt[key] = now
	log.Printf("[IngestionDaemon] ⚠️ [%s] %s", key, message)
}

// task runs fn as an event-loop task: it takes the world lock, unless the
// daemon has been stopped since the timer was armed.
func (d *IngestionDaemon) task(stop chan struct{}, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[IngestionDaemon] Recovered panic in daemon task: %v\n%s", r, debug.Stack())
		}
	}()
	d.w.mu.Lock()
	defer d.w.mu.Unlock()
	if d.stopping.Load() || stop == nil {
		return
	}
	select {
	case <-stop:
		return
	default:
	}
	fn()
}

func (d *IngestionDaemon) after(stop chan struct{}, delay time.Duration, fn func()) {
	if stop == nil {
		return
	}
	d.timersMu.Lock()
	if d.stopping.Load() || d.stopCh != stop {
		d.timersMu.Unlock()
		return
	}
	d.wg.Add(1)
	d.timersMu.Unlock()
	go func() {
		defer d.wg.Done()
		t := time.NewTimer(delay)
		defer t.Stop()
		select {
		case <-stop:
		case <-t.C:
			d.task(stop, fn)
		}
	}()
}

// every runs fn on a fixed cadence, skipping ticks while a prior run is still
// in flight so slow upstream calls cannot pile up overlapping goroutines.
func (d *IngestionDaemon) every(stop chan struct{}, period time.Duration, fn func()) {
	if stop == nil {
		return
	}
	d.timersMu.Lock()
	if d.stopping.Load() || d.stopCh != stop {
		d.timersMu.Unlock()
		return
	}
	d.wg.Add(1)
	d.timersMu.Unlock()
	go func() {
		defer d.wg.Done()
		var running atomic.Bool
		tk := time.NewTicker(period)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				if !running.CompareAndSwap(false, true) {
					continue
				}
				d.wg.Add(1)
				go func() {
					defer d.wg.Done()
					defer running.Store(false)
					d.task(stop, fn)
				}()
			}
		}
	}()
}

func (d *IngestionDaemon) start() {
	d.timersMu.Lock()
	if d.isRunning {
		d.timersMu.Unlock()
		return
	}
	d.stopping.Store(false)
	d.isRunning = true
	if d.stopCh != nil {
		close(d.stopCh)
	}
	stop := make(chan struct{})
	d.stopCh = stop
	d.timersMu.Unlock()
	d.fleetEmitPending = false
	log.Printf("[IngestionDaemon] 🚀 Starting Mataró Bus Ingestion Server...")

	d.after(stop, 1000*time.Millisecond, func() { d.w.await(d.db.pruneOldRecords) })
	d.after(stop, 200*time.Millisecond, d.pollMataroVehicles)
	d.after(stop, 800*time.Millisecond, d.pollDisruptions)
	d.every(stop, 20*time.Second, d.pollMataroVehicles)
	d.every(stop, 5*time.Minute, d.pollDisruptions)
	d.every(stop, time.Hour, func() { d.w.await(d.db.pruneOldRecords) })
	d.after(stop, 45*time.Second, d.generateJournalismReport)
	d.every(stop, 30*time.Minute, d.generateJournalismReport)
	d.after(stop, 1500*time.Millisecond, d.pollCanary)
	d.every(stop, 5*time.Minute, d.pollCanary)
	d.every(stop, 60*time.Second, func() { d.checkScheduleDriftSchedule(float64(nowMs())) })
	d.every(stop, 30*time.Second, d.writeRailVisits)
	d.every(stop, 30*time.Second, d.writeRailCancels)
	d.every(stop, 30*time.Second, d.writeRailPlatforms)
	d.every(stop, 30*time.Second, d.writeRailGaps)

	log.Printf("[IngestionDaemon] ✅ Mataró Bus Ingestion Engine Active.")
}

// cancelTimers signals all daemon timers to exit without acquiring d.w.mu.
func (d *IngestionDaemon) cancelTimers() {
	d.timersMu.Lock()
	d.stopping.Store(true)
	d.isRunning = false
	if d.stopCh != nil {
		close(d.stopCh)
		d.stopCh = nil
	}
	d.timersMu.Unlock()
}

func (d *IngestionDaemon) stop() {
	d.cancelTimers()
	waitDone := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(waitDone)
	}()
	timeout := d.stopTimeout
	if timeout <= 0 {
		timeout = daemonStopTimeout
	}
	drain := func() {
		t := time.NewTimer(timeout)
		defer t.Stop()
		select {
		case <-waitDone:
		case <-t.C:
			log.Printf("[IngestionDaemon] Timed out after %s waiting for active tasks to drain; continuing", timeout)
		}
	}
	if d.w != nil {
		d.w.await(drain)
	} else {
		drain()
	}
	d.flushAllVisits()
	log.Printf("[IngestionDaemon] Ingestion Daemon Stopped.")
}

func (d *IngestionDaemon) buildStopVisitRecord(v *openVisit) *Obj {
	if v == nil {
		return nil
	}
	var measured any = nil
	var tripAgrees any = nil
	passingAt := or(or(v.passingAt, v.lastObservedAt), v.lastTs)
	publishedSec := nan
	if v.scheduledTime != "" {
		publishedSec = timeStringToSeconds(v.scheduledTime)
	}
	if truthy(passingAt) && isFinite(publishedSec) {
		if dt := newDate(passingAt); dt.Valid() {
			net := getNetworkTime(dt.ms())
			passingSec := float64(net.Hour*3600 + net.Minute*60 + net.Second)
			m := jsRound(circularDiffSec(passingSec, publishedSec) / 60)
			measured = m
			nearest := matchTrip(MatchArgs{
				LineID:    reLeadingLi.ReplaceAllString(v.lineCode, ""),
				Direction: v.direction,
				ToSeq:     v.toSeq,
				StopName:  v.stopName,
				DelayMins: Undefined,
				At:        passingAt,
			})
			nearestSec := nan
			if nearest.Bool("matched") {
				nearestSec = timeStringToSeconds(nearest.Str("scheduledTime"))
			}
			if isFinite(nearestSec) {
				if circularDiffSec(nearestSec, publishedSec) == 0 {
					tripAgrees = 1.0
				} else {
					tripAgrees = 0.0
				}
			}
		}
	}
	method := ""
	if m, ok := measured.(float64); ok && isFinite(m) {
		method = "operator_trip"
	} else {
		measured = nil
	}
	return O(
		"vehicleId", v.vehicleID,
		"lineCode", v.lineCode,
		"direction", v.direction,
		"stopName", v.stopName,
		"firstTs", v.firstTs,
		"lastTs", v.lastTs,
		"delayMins", v.lastDelay,
		"sampleCount", v.count,
		"scheduledTime", v.scheduledTime,
		"actualTime", v.actualTime,
		"timesSource", v.timesSource,
		"isRealTime", v.isRealTime,
		"measuredDelayMins", measured,
		"measuredMethod", method,
		"tripAgrees", tripAgrees,
		"source", "live",
	)
}

func (d *IngestionDaemon) flushVisit(v *openVisit) {
	rec := d.buildStopVisitRecord(v)
	if rec == nil {
		return
	}
	d.w.await(func() {
		d.db.recordStopVisit(rec)
	})
}

func (d *IngestionDaemon) flushExpiredVisits(now float64) {
	var records []*Obj
	for _, k := range d.openVisits.Keys() {
		raw, ok := d.openVisits.Get(k)
		if !ok {
			continue
		}
		v, ok := raw.(*openVisit)
		if !ok || v == nil {
			d.openVisits.Delete(k)
			continue
		}
		if now-v.lastTs > visitExpiryMs {
			d.openVisits.Delete(k)
			if rec := d.buildStopVisitRecord(v); rec != nil {
				records = append(records, rec)
			}
		}
	}
	if len(records) == 0 {
		return
	}
	d.w.await(func() {
		for _, rec := range records {
			d.db.recordStopVisit(rec)
		}
	})
}

func (d *IngestionDaemon) flushAllVisits() {
	var records []*Obj
	for _, k := range d.openVisits.Keys() {
		raw, _ := d.openVisits.Get(k)
		if v, ok := raw.(*openVisit); ok && v != nil {
			if rec := d.buildStopVisitRecord(v); rec != nil {
				records = append(records, rec)
			}
		}
	}
	d.openVisits.Clear()
	if len(records) == 0 {
		return
	}
	d.w.await(func() {
		for _, rec := range records {
			d.db.recordStopVisit(rec)
		}
	})
}
