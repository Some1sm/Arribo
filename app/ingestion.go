package main

// Port of src/ingestionDaemon.js: the worker's polling loop. Every method
// runs holding the worker World's lock, as the source runs on the worker's
// event loop; timers take the lock before they call in.

import (
	"context"
	"errors"
	"log"
	"math"
	"os"
	"runtime/debug"
	"strings"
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
	daemonStopTimeout       = 3 * time.Second
	visitExpiryMs           = 5 * 60 * 1000
	maxLastObservedEntries  = 1000
	driftCheckTotalTimeout  = 60 * time.Second
	driftMaxNightlyAttempts = 2
	driftRetryCooldownMs    = 3 * 60 * 1000
)

type IngestionDaemon struct {
	w         *World
	db        *HistoryDB
	reports   *ReportCache
	isRunning bool
	stopping  atomic.Bool

	openVisits      *JSMap // vehId -> *openVisit
	lastObservedAt  *JSMap // vehId -> float64 (last processed observedAt across visit flushes)
	stopCh          chan struct{}
	lifecycleCtx    context.Context
	lifecycleCancel context.CancelFunc
	timersMu        sync.Mutex
	wg              sync.WaitGroup
	stopTimeout     time.Duration

	ipc                func(typ string, payload any)
	lastFleetEmit      float64
	fleetEmitPending   bool
	lastWarnAt         map[string]float64
	upstreamCanary     any // *Obj or nil
	fleetAnomaly       any // string or nil
	zeroFleetSince     float64
	scheduleDrift      any // *Obj or nil
	lastDriftDate      string
	driftInFlight      bool
	driftAttemptDate   string
	driftFailedCount   int
	driftLastAttemptMs float64
	driftTimeout       time.Duration
	noticesUpdatedAt   any
	gpsGaps            *GpsGapDetector
	retryRailVisits    []railVisit

	// fetchPage replaces the timetable download in tests.
	fetchPage func(url string) (string, error)
	// fetchPageCtx replaces the timetable download with context awareness in tests.
	fetchPageCtx func(ctx context.Context, url string) (string, error)
	// nowFn overrides the wall clock in tests when non-nil.
	nowFn func() float64
	// afterFunc overrides deferred timer scheduling in tests when non-nil.
	afterFunc func(stop chan struct{}, delay time.Duration, fn func())
}

func newIngestionDaemon(w *World, db *HistoryDB, reports *ReportCache) *IngestionDaemon {
	lifecycleCtx, lifecycleCancel := context.WithCancel(context.Background())
	d := &IngestionDaemon{
		w:                w,
		db:               db,
		reports:          reports,
		openVisits:       newJSMap(),
		lastObservedAt:   newJSMap(),
		lifecycleCtx:     lifecycleCtx,
		lifecycleCancel:  lifecycleCancel,
		lastWarnAt:       map[string]float64{},
		gpsGaps:          newGpsGapDetector(),
		noticesUpdatedAt: Undefined,
	}
	if w != nil {
		w.setContextProvider(d.lifecycleContext)
	}
	return d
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
	vehicles := d.w.fr.getAllVehicleSnapshots()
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
	if d.lifecycleCancel != nil {
		d.lifecycleCancel()
	}
	d.lifecycleCtx, d.lifecycleCancel = context.WithCancel(context.Background())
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
	d.every(stop, 60*time.Second, func() { d.checkScheduleDriftSchedule(d.nowMsF()) })
	d.every(stop, time.Minute, d.w.siri.dropExpired)
	d.every(stop, 30*time.Second, d.writeRailVisits)
	d.every(stop, 30*time.Second, d.writeRailCancels)
	d.every(stop, 30*time.Second, d.writeRailPlatforms)
	d.every(stop, 30*time.Second, d.writeRailGaps)
	d.every(stop, 60*time.Second, d.writeSpeeds)

	log.Printf("[IngestionDaemon] ✅ Mataró Bus Ingestion Engine Active.")
}

// cancelTimers signals all daemon timers to exit without acquiring d.w.mu.
func (d *IngestionDaemon) cancelTimers() {
	d.timersMu.Lock()
	d.stopping.Store(true)
	d.isRunning = false
	if d.lifecycleCancel != nil {
		d.lifecycleCancel()
		d.lifecycleCancel = nil
	}
	if d.stopCh != nil {
		close(d.stopCh)
		d.stopCh = nil
	}
	d.timersMu.Unlock()
}

// beginStop cancels all daemon timers and returns a channel closed once active
// daemon tasks drain. It does not acquire d.w.mu.
func (d *IngestionDaemon) beginStop() <-chan struct{} {
	d.cancelTimers()
	waitDone := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(waitDone)
	}()
	return waitDone
}

func (d *IngestionDaemon) stop() {
	waitDone := d.beginStop()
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
	noteMataroPass(v)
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

// resolveObservedAt is the real observation time of a bus, or nil.
func resolveObservedAt(bus *Obj, isDerived bool) any {
	if c := jsNumber(bus.Get("observedAt")); isFinite(c) && c > 0 {
		return c
	}
	if fr := bus.Get("freshness"); truthy(fr) {
		var fresh float64 = nan
		if fo, ok := fr.(*Obj); ok {
			fresh = jsNumber(fo.Get("observedAt"))
		} else {
			fresh = jsNumber(Undefined)
		}
		if isFinite(fresh) && fresh > 0 {
			return fresh
		}
	}
	if isDerived {
		return nil
	}
	if ts := jsNumber(bus.Get("timestamp")); isFinite(ts) && ts > 0 {
		return ts
	}
	if rec := bus.Get("recordedAt"); truthy(rec) {
		if ms, ok := parseDateJS(jsString(rec)); ok && ms > 0 {
			return float64(ms)
		}
	}
	return nil
}

func (d *IngestionDaemon) pollMataroVehicles() {
	if !d.stopping.Load() {
		d.flushExpiredVisits(d.nowMsF())
	}
	lines := mataroAgency.LineIDs
	var wg sync.WaitGroup
	for _, lID := range lines {
		lID := lID
		wg.Add(1)
		d.w.spawn(func() {
			defer wg.Done()
			d.pollLine(lID)
		})
	}
	wg.Add(1)
	d.w.spawn(func() {
		defer wg.Done()
		d.pollSpecialServiceVehicles()
	})
	d.w.await(wg.Wait)
	if !d.stopping.Load() {
		now := d.nowMsF()
		d.flushExpiredVisits(now)
		d.checkFleetAnomaly(now)
		d.emitFleetUpdate()
	}
}

func (d *IngestionDaemon) pollLine(lID string) {
	defer func() {
		// A failing line is skipped, as the source's per-line catch does.
		if r := recover(); r != nil {
			log.Printf("[IngestionDaemon] line %s poll error: %v", lID, r)
		}
	}()
	summary := d.w.tracker.getFleetSummaryCtx(d.lifecycleContext(), lID, "both", nil)
	if d.stopping.Load() {
		return
	}
	if summary == nil || summary.activeBuses == nil {
		return
	}
	for _, raw := range summary.activeBuses {
		b, _ := raw.(*Obj)
		if b == nil {
			continue
		}
		d.ingestBus(lID, b)
	}
}

func (d *IngestionDaemon) ingestBus(lID string, b *Obj) {
	vehicleIDRaw := b.Get("vehicleId")
	if truthy(b.Get("isGhostVehicle")) || (truthy(vehicleIDRaw) && strings.HasPrefix(jsString(vehicleIDRaw), "EST_")) {
		return
	}
	isDerived := truthy(b.Get("isEstimated")) || strictEq(b.Get("isRealTime"), false)
	observedAt := resolveObservedAt(b, isDerived)
	lineCode := "L" + lID

	gap := d.gpsGaps.observe(O(
		"vehicleId", vehicleIDRaw,
		"lineCode", lineCode,
		"direction", b.Get("direction"),
		"lat", b.Get("lat"),
		"lon", b.Get("lon"),
		"observedAt", observedAt,
		"isTerminalLayover", b.Get("isTerminalLayover"),
		"toStop", b.Get("toStop"),
	))
	if gap != nil && !isOutsideRevenueService(lID, gap.Num("lostTs")) {
		d.w.await(func() {
			d.db.recordGpsGap(gap)
		})
		if d.stopping.Load() {
			return
		}
	}

	var hasSpeed bool
	if !b.IsUndef("hasSpeed") {
		hasSpeed = truthy(b.Get("hasSpeed"))
	} else {
		_, isNum := b.Get("speedKmh").(float64)
		hasSpeed = isNum && isFinite(b.Num("speedKmh"))
	}
	var speedKmh any = nil
	if hasSpeed {
		speedKmh = b.Num("speedKmh")
	}
	var hasDelay bool
	if !b.IsUndef("hasDelay") {
		hasDelay = truthy(b.Get("hasDelay"))
	} else {
		_, isNum := b.Get("delayMins").(float64)
		hasDelay = isNum && isFinite(b.Num("delayMins"))
	}
	var delayMins any = nil
	if hasDelay {
		delayMins = b.Num("delayMins")
	}
	var direction any = Undefined
	if !b.IsUndef("direction") {
		direction = jsString(b.Get("direction"))
	}
	var offRouteM any = nil
	if truthy(b.Get("offRoute")) {
		offRouteM = b.Get("offRouteM")
	}
	snap := O(
		"vehicleId", or(vehicleIDRaw, "mataro_"+lID+"_"+jsString(or(b.Get("plateNumber"), "bus"))),
		"lineId", lID,
		"lineCode", lineCode,
		"agency", "Mataró Bus (Avanza)",
		"direction", direction,
		"plateNumber", or(b.Get("plateNumber"), ""),
		"lat", b.Get("lat"),
		"lon", b.Get("lon"),
		"latitude", b.Get("lat"),
		"longitude", b.Get("lon"),
		"speedKmh", speedKmh,
		"hasSpeed", hasSpeed,
		"bearing", or(b.Get("bearing"), 0.0),
		"delayMins", delayMins,
		"hasDelay", hasDelay,
		"destination", or(b.Get("destination"), ""),
		"isRealTime", !truthy(b.Get("isEstimated")),
		"isEstimated", truthy(b.Get("isEstimated")),
		"observedAt", observedAt,
		"serviceableMs", 90.0*1000,
		"isTerminalLayover", truthy(b.Get("isTerminalLayover")),
		"offRoute", truthy(b.Get("offRoute")),
		"offRouteM", offRouteM,
		"fromStop", b.Get("fromStop"),
		"toStop", b.Get("toStop"),
		"fromSeq", b.Get("fromSeq"),
		"toSeq", b.Get("toSeq"),
		"totalProgress", b.Get("totalProgress"),
		"distanceToNextMeters", b.Get("distanceToNextMeters"),
	)
	if truthy(b.Get("isHeldPosition")) {
		snap.Set("isHeldPosition", true)
	}
	d.w.fr.ingestVehicle(snap)
	if d.stopping.Load() {
		return
	}

	nowF := d.nowMsF()
	obsOrNow := nowF
	var obsVal float64
	hasObs := false
	if truthy(observedAt) {
		obsVal = observedAt.(float64)
		obsOrNow = obsVal
		hasObs = true
	}
	outsideRevenue := isOutsideRevenueService(lID, obsOrNow)
	isLayover := truthy(b.Get("isTerminalLayover")) || outsideRevenue
	if !isLayover && hasSpeed {
		sp := speedKmh.(float64)
		if sp <= 3 && delayMins != nil {
			dm := delayMins.(float64)
			isLayover = dm > 10 || dm < -5
		}
	}
	var vehID any
	if truthy(vehicleIDRaw) {
		vehID = vehicleIDRaw
	} else if truthy(b.Get("plateNumber")) {
		vehID = "mataro_" + lID + "_" + jsString(b.Get("plateNumber"))
	} else {
		vehID = "mataro_" + lID + "_bus"
	}
	mapKey := jsString(vehID)

	plausible := false
	if hasDelay {
		dm := delayMins.(float64)
		plausible = dm > -15 && dm <= 300
	}
	if isLayover {
		if raw, ok := d.openVisits.Get(mapKey); ok {
			if open, ok := raw.(*openVisit); ok && open != nil {
				d.flushVisit(open)
			}
			d.openVisits.Delete(mapKey)
		}
		return
	}
	if !plausible {
		return
	}
	if hasObs {
		// Skip stale fixes older than the visit expiration window so frozen
		// GPS observations cannot recreate and immediately flush stop visits.
		if nowF-obsVal > visitExpiryMs {
			return
		}
		// Skip already-processed observations even after a visit was flushed
		// (expiry, layover, or map eviction).
		if d.lastObservedAt != nil {
			if prev, ok := d.lastObservedAt.Get(mapKey); ok {
				if prevTs, ok := prev.(float64); ok && prevTs == obsVal {
					return
				}
			}
		}
	}
	dm := delayMins.(float64)

	stopName := or(b.Get("toStop"), "Parada")
	dirStr := ""
	if !b.IsUndef("direction") {
		dirStr = jsString(b.Get("direction"))
	}
	sampleTs := obsOrNow
	visitKey := lineCode + "|" + dirStr + "|" + jsString(stopName)

	trip := matchTrip(MatchArgs{
		LineID:    lID,
		Direction: b.Get("direction"),
		ToSeq:     b.Get("toSeq"),
		StopName:  b.Get("toStop"),
		DelayMins: dm,
		At:        sampleTs,
	})

	var open *openVisit
	if raw, ok := d.openVisits.Get(mapKey); ok {
		open = raw.(*openVisit)
	}
	if open != nil && open.key == visitKey && truthy(observedAt) && truthy(open.lastObservedAt) && observedAt.(float64) == open.lastObservedAt.(float64) {
		return
	}
	dist := jsNumber(b.Get("distanceToNextMeters"))
	within30 := isFinite(dist) && dist <= 30
	var obsOrNil any = nil
	if truthy(observedAt) {
		obsOrNil = observedAt
	}
	matched := trip.Bool("matched")

	var toFlush []*Obj
	if open != nil && open.key == visitKey && sampleTs-open.lastTs <= visitExpiryMs && sampleTs >= open.firstTs-60000 {
		open.lastTs = sampleTs
		open.lastDelay = dm
		open.count++
		if toSeq := b.Get("toSeq"); !isNullish(toSeq) && toSeq != "" {
			open.toSeq = toSeq
		}
		if within30 {
			open.passingAt = sampleTs
		}
		if matched {
			open.scheduledTime = trip.Str("scheduledTime")
			open.actualTime = trip.Str("actualTime")
			open.timesSource = "derived_timetable"
		}
		open.isRealTime = !truthy(b.Get("isEstimated"))
		open.lastObservedAt = obsOrNil
	} else {
		if open != nil {
			adjacentTransition := open.key != visitKey &&
				sampleTs-open.lastTs <= visitExpiryMs &&
				sampleTs >= open.firstTs-60000
			if !truthy(open.passingAt) && adjacentTransition {
				open.passingAt = sampleTs
			}
			if rec := d.buildStopVisitRecord(open); rec != nil {
				toFlush = append(toFlush, rec)
			}
		}
		nv := &openVisit{
			key:            visitKey,
			vehicleID:      vehID,
			lineCode:       lineCode,
			direction:      dirStr,
			stopName:       stopName,
			toSeq:          b.Get("toSeq"),
			firstTs:        sampleTs,
			lastTs:         sampleTs,
			lastDelay:      dm,
			count:          1,
			isRealTime:     !truthy(b.Get("isEstimated")),
			lastObservedAt: obsOrNil,
		}
		if matched {
			nv.scheduledTime = trip.Str("scheduledTime")
			nv.actualTime = trip.Str("actualTime")
			nv.timesSource = "derived_timetable"
		}
		if within30 {
			nv.passingAt = sampleTs
		}
		d.openVisits.Set(mapKey, nv)
		if d.openVisits.Len() > 500 {
			oldestKey := ""
			found := false
			oldestTs := inf
			for _, k := range d.openVisits.Keys() {
				raw, _ := d.openVisits.Get(k)
				v, ok := raw.(*openVisit)
				if !ok || v == nil {
					continue
				}
				if v.lastTs < oldestTs {
					oldestTs = v.lastTs
					oldestKey = k
					found = true
				}
			}
			if found {
				raw, _ := d.openVisits.Get(oldestKey)
				d.openVisits.Delete(oldestKey)
				if v, ok := raw.(*openVisit); ok && v != nil {
					if rec := d.buildStopVisitRecord(v); rec != nil {
						toFlush = append(toFlush, rec)
					}
				}
			}
		}
	}

	sched, actual, src := "", "", ""
	if matched {
		sched, actual, src = trip.Str("scheduledTime"), trip.Str("actualTime"), "derived_timetable"
	}
	delayEntry := O(
		"vehicleId", vehID,
		"lineId", lID,
		"lineCode", lineCode,
		"agency", "Mataró Bus (Avanza)",
		"stopId", stopName,
		"stopName", stopName,
		"delayMins", dm,
		"scheduledTime", sched,
		"actualTime", actual,
		"direction", dirStr,
		"timesSource", src,
		"isRealTime", !truthy(b.Get("isEstimated")),
		"observedAt", obsOrNil,
	)
	if hasObs {
		d.recordProcessedObservedAt(mapKey, obsVal)
	}
	d.w.await(func() {
		for _, rec := range toFlush {
			d.db.recordStopVisit(rec)
		}
		d.db.recordDelayLog(delayEntry)
	})
}

func canaryStopID() string {
	if id := os.Getenv("MATARO_CANARY_STOP_ID"); id != "" {
		return id
	}
	return "1016"
}

func (d *IngestionDaemon) pollCanary() {
	checkedAt := float64(nowMs())
	s := d.w.siri
	ctx := d.lifecycleContext()
	_, err := s.getStopArrivalsOptCtx(ctx, canaryStopID(), "", true, true)
	if d.stopping.Load() || errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	if err == nil {
		if truthy(s.lastError) {
			d.upstreamCanary = O("ok", false, "error", s.lastError, "checkedAt", checkedAt)
		} else {
			d.upstreamCanary = O("ok", true, "error", nil, "checkedAt", checkedAt)
		}
	} else {
		var name any = s.lastError
		if !truthy(name) {
			msg := err.Error()
			if strings.HasPrefix(msg, "SIRI ") {
				name = msg[5:]
			} else {
				name = "upstream_error"
			}
			if !truthy(name) {
				name = "upstream_error"
			}
		}
		d.upstreamCanary = O("ok", false, "error", name, "checkedAt", checkedAt)
	}
	if !d.stopping.Load() {
		d.emitFleetUpdate()
	}
}

// regularFleetCount is the live buses of L1-L8. A special service has no
// timetable, so it says nothing about whether the regular fleet is missing.
func (d *IngestionDaemon) regularFleetCount() int {
	n := 0
	for _, v := range d.w.fr.getAllVehicles() {
		if !isSpecialServiceVehicle(v) {
			n++
		}
	}
	return n
}

func (d *IngestionDaemon) checkFleetAnomaly(now float64) *Obj {
	liveCount := d.regularFleetCount()
	net := getNetworkTime(int64(now))
	nowSec := float64(net.Hour*3600 + net.Minute*60 + net.Second)
	dayType := resolveDayType(int64(now)).DayType
	scheduled := 0.0
	for _, l := range mataroAgency.LineIDs {
		scheduled += getScheduledFleetRequirement(l, dayType, nowSec, true, "")
	}
	if liveCount > 0 {
		d.zeroFleetSince = 0
		d.fleetAnomaly = nil
	} else {
		if d.zeroFleetSince == 0 {
			d.zeroFleetSince = now
		}
		if scheduled >= 3 && now-d.zeroFleetSince >= 5*60*1000 {
			d.fleetAnomaly = "no_vehicles_during_service"
		} else {
			d.fleetAnomaly = nil
		}
	}
	return O("scheduled", scheduled, "liveCount", float64(liveCount), "anomaly", d.fleetAnomaly)
}

func (d *IngestionDaemon) pollDisruptions() {
	ctx := d.lifecycleContext()
	disruptions := d.w.tracker.getDisruptionsCtx(ctx, Undefined)
	if d.stopping.Load() || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	d.noticesUpdatedAt = float64(nowMs())
	if disruptions == nil {
		disruptions = []any{}
	}
	d.emitIpc("DISRUPTIONS_UPDATE", O(
		"timestamp", float64(nowMs()),
		"disruptions", disruptions,
	))
}

func (d *IngestionDaemon) generateJournalismReport() {
	all := d.w.tracker.getLines()
	d.reports.generateAllReports(all)
}

func (d *IngestionDaemon) checkScheduleDriftSchedule(now float64) {
	if d.stopping.Load() {
		return
	}
	net := getNetworkTime(int64(now))
	if net.Hour != 4 || net.Minute < 10 || net.Minute > 20 {
		return
	}
	key := itoa(net.Year) + "-" + itoa(net.Month) + "-" + itoa(net.Day)
	if d.lastDriftDate == key || d.driftInFlight {
		return
	}
	if d.driftAttemptDate != key {
		d.driftAttemptDate = key
		d.driftFailedCount = 0
		d.driftLastAttemptMs = 0
	}
	if d.driftFailedCount >= driftMaxNightlyAttempts {
		return
	}
	if d.driftFailedCount > 0 && now-d.driftLastAttemptMs < driftRetryCooldownMs {
		return
	}

	d.timersMu.Lock()
	if d.stopping.Load() {
		d.timersMu.Unlock()
		return
	}
	stop := d.stopCh
	if stop == nil {
		stop = make(chan struct{})
		d.stopCh = stop
	}
	d.wg.Add(1)
	d.timersMu.Unlock()

	d.driftInFlight = true
	d.driftLastAttemptMs = now
	go func() {
		defer d.wg.Done()
		ran := false
		d.task(stop, func() {
			ran = true
			defer func() { d.driftInFlight = false }()
			res := d.checkScheduleDrift()
			if d.stopping.Load() {
				return
			}
			if res != nil {
				d.lastDriftDate = key
				d.driftFailedCount = 0
			} else {
				d.driftFailedCount++
			}
		})
		if !ran {
			d.w.mu.Lock()
			d.driftInFlight = false
			d.w.mu.Unlock()
		}
	}()
}

// checkScheduleDrift compares the published grids on maresme.net with the
// shipped seasons file. Returns nil when the check could not run.
func (d *IngestionDaemon) checkScheduleDrift() any {
	return d.checkScheduleDriftCtx(context.Background())
}

// checkScheduleDriftCtx compares the published grids on maresme.net with the
// shipped seasons file under a shared total deadline and daemon shutdown
// cancellation. Returns nil when the check could not run or was canceled.
func (d *IngestionDaemon) checkScheduleDriftCtx(parent context.Context) any {
	if d.stopping.Load() {
		return nil
	}
	shippedPath := scraperOutputPath()
	shippedRaw, err := readFileIfExists(shippedPath)
	if err != nil || shippedRaw == nil {
		if err != nil {
			log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		}
		return nil
	}
	shipped, err := parseJSON(shippedRaw)
	if err != nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		return nil
	}
	curRaw, err := readFileIfExists(scraperCurrentPath())
	if err != nil || curRaw == nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: ENOENT")
		return nil
	}
	current, err := parseJSON(curRaw)
	if err != nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		return nil
	}
	ctx, cancel := d.driftContext(parent)
	defer cancel()
	var fresh *Obj
	fetch := d.fetchPageCtx
	if fetch == nil {
		if legacyFetch := d.fetchPage; legacyFetch != nil {
			fetch = func(ctx context.Context, u string) (string, error) {
				if err := ctx.Err(); err != nil {
					return "", err
				}
				return legacyFetch(u)
			}
		} else {
			fetch = fetchTimetablePageCtx
		}
	}
	// The download is real I/O: the event loop keeps running meanwhile.
	d.w.await(func() { fresh, err = scrapeSeasonsCtx(ctx, current, fetch) })
	if d.stopping.Load() {
		return nil
	}
	if err != nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		return nil
	}
	var differences []any
	layoutErr := fresh.Get("error")
	if !truthy(layoutErr) {
		so, _ := shipped.(*Obj)
		var shippedSeasons any = Undefined
		if so != nil {
			shippedSeasons = so.Get("seasons")
		}
		differences, err = diffAgainstShipped(shippedSeasons, fresh.Get("seasons"))
		if err != nil {
			log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
			return nil
		}
	}
	if d.stopping.Load() {
		return nil
	}
	res := O(
		"drift", truthy(layoutErr) || len(differences) > 0,
		"checkedAt", isoString(nowMs()),
		"differencesCount", float64(len(differences)),
	)
	if truthy(layoutErr) {
		res.Set("layoutError", layoutErr)
	}
	d.scheduleDrift = res
	d.emitIpc("SCHEDULE_DRIFT_UPDATE", res)
	return res
}

// writeRailVisits stores the station visits the GTFS-RT pollers closed
// (phase 2 of docs/catalonia-review/REPORT.md) as stop_visits rows under
// their own agency_id and mode. A rail visit has no fleet vehicle id, so
// vehicle_id holds the trip id. Visits without a line or stop name (no
// timetable yet) are not stored. Runs as a daemon task, under the worker
// lock, so only the worker writes the history database.
func (d *IngestionDaemon) writeRailVisits() {
	batch := d.retryRailVisits
	d.retryRailVisits = nil
	for _, p := range gtfsRtPollers {
		for _, v := range p.takeRailVisits() {
			if v.LineCode == "" || v.StopName == "" {
				continue
			}
			batch = append(batch, v)
		}
	}
	if len(batch) == 0 {
		return
	}
	var err error
	d.w.await(func() {
		err = d.db.withTx(func() error {
			for _, v := range batch {
				ms := float64(v.ActualUnix * 1000)
				delay := math.Round(float64(v.DelaySec) / 60)
				if err := d.db.recordStopVisitLocked(O(
					"vehicleId", v.TripID,
					"lineCode", v.LineCode,
					"stopName", v.StopName,
					"firstTs", ms,
					"lastTs", ms,
					"delayMins", delay,
					"sampleCount", 1.0,
					"scheduledTime", madridTime(v.ScheduledUnix*1000).Format("15:04"),
					"actualTime", madridTime(v.ActualUnix*1000).Format("15:04"),
					"timesSource", "gtfsrt",
					"isRealTime", true,
					"measuredDelayMins", delay,
					"source", "live",
					"measuredMethod", "gtfsrt_trip_update",
					"agencyId", v.AgencyID,
					"mode", v.Mode,
				)); err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err != nil {
		log.Printf("[Ingestion] writeRailVisits failed (%d visits): %v", len(batch), err)
		batch = append(batch, d.retryRailVisits...)
		if len(batch) > 2000 {
			dropped := len(batch) - 2000
			log.Printf("[Ingestion] writeRailVisits retry cap exceeded: dropping %d oldest rail visits", dropped)
			batch = batch[dropped:]
		}
		d.retryRailVisits = batch
	}
}
