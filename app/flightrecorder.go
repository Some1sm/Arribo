package main

// Port of src/flightRecorder.js: in-memory fleet state per process, the 5 s
// dead-reckoning tick (worker only), 60 s snapshot sampling to SQLite, and
// the async history gateway for reads.
//
// Vehicle states are *Obj values with the source's key order; getLineVehicles
// returns the states themselves, as the source does, and callers mutate them.

import (
	"context"
	"log"
	"math"
	"os"
	"strings"
	"time"
)

func noLineStats() *Obj {
	return O("totalVisits", 0.0, "totalSamples", 0.0, "avgDelayMins", nil, "maxDelayMins", nil, "onTimePct", nil,
		"earlyPct", nil, "latePct", nil, "moderateLatePct", nil, "severeLatePct", nil, "isBaseline", true)
}

type frPersistence interface {
	recordVehicleSnapshot(*Obj)
}

type statsEntry struct {
	data      any
	timestamp float64
}

type FlightRecorder struct {
	w                      *World
	vehicles               *JSMap // vehicleId -> *Obj
	vehiclesScratch        *JSMap // reusable scratch map for syncFleetFromWorker
	lineIndex              *JSMap // lineCode -> *JSMap (ordered set)
	maxMemoryBreadcrumbs   int
	snapshotIntervalMs     float64
	statsCache             *JSMap
	statsCacheTtlMs        float64
	statsInflight          map[string]*statsFlight
	autoExtrapolation      bool
	db                     frPersistence
	gateway                func(op string, args *Obj) (any, error)
	gatewayCtx             func(ctx context.Context, op string, args *Obj) (any, error)
	maxExtrapolationMs     float64
	staleEvictionCeilingMs float64
	extrapolationInterval  time.Duration
	stopTick               chan struct{}
}

func newFlightRecorder(w *World) *FlightRecorder {
	iv := parseIntJS(strOr(os.Getenv("VEHICLE_SNAPSHOT_INTERVAL_MS"), "60000"))
	if !(isFinite(iv) && iv > 0) {
		iv = 60000
	}
	return &FlightRecorder{
		w:                      w,
		vehicles:               newJSMap(),
		lineIndex:              newJSMap(),
		maxMemoryBreadcrumbs:   60,
		snapshotIntervalMs:     iv,
		statsCache:             newJSMap(),
		statsCacheTtlMs:        30000,
		autoExtrapolation:      true,
		maxExtrapolationMs:     90000,
		staleEvictionCeilingMs: 90000,
		extrapolationInterval:  5 * time.Second,
	}
}

func (f *FlightRecorder) setAutoExtrapolation(enabled bool) {
	f.autoExtrapolation = enabled
	if !enabled && f.stopTick != nil {
		close(f.stopTick)
		f.stopTick = nil
	}
}

func (f *FlightRecorder) enablePersistence(db frPersistence) { f.db = db }

func (f *FlightRecorder) setHistoryGateway(fn func(op string, args *Obj) (any, error)) {
	f.gateway = fn
	f.gatewayCtx = nil
}

func (f *FlightRecorder) setHistoryGatewayCtx(fn func(ctx context.Context, op string, args *Obj) (any, error)) {
	f.gatewayCtx = fn
	if fn == nil {
		f.gateway = nil
		return
	}
	f.gateway = func(op string, args *Obj) (any, error) {
		return fn(context.Background(), op, args)
	}
}

// callGateway awaits the gateway with the world unlocked.
func (f *FlightRecorder) callGateway(op string, args *Obj) (any, error) {
	return f.callGatewayCtx(context.Background(), op, args)
}

func (f *FlightRecorder) callGatewayCtx(ctx context.Context, op string, args *Obj) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var res any
	var err error
	if gctx := f.gatewayCtx; gctx != nil {
		f.w.await(func() { res, err = gctx(ctx, op, args) })
		return res, err
	}
	g := f.gateway
	f.w.await(func() { res, err = g(op, args) })
	return res, err
}

func finiteNumOrNull(v any) any {
	if n := jsNumber(v); isFinite(n) {
		return n
	}
	return nil
}

func finiteCoordOrUndef(raw any, num float64) any {
	if !isNullish(raw) && isFinite(num) {
		return num
	}
	return Undefined
}

func definedOr(v any, def any) any {
	if isUndef(v) {
		return def
	}
	return v
}

func (f *FlightRecorder) indexLine(lineCode, vID string) {
	sv, ok := f.lineIndex.Get(lineCode)
	if !ok {
		sv = newJSMap()
		f.lineIndex.Set(lineCode, sv)
	}
	sv.(*JSMap).Set(vID, true)
}

func (f *FlightRecorder) ingestVehicle(snap *Obj) {
	if snap == nil || !truthy(snap.Get("vehicleId")) {
		return
	}
	vID := jsString(snap.Get("vehicleId"))
	if strings.HasPrefix(vID, "EST_") || truthy(snap.Get("isGhostVehicle")) || truthy(snap.Get("isTheoretical")) {
		return
	}
	lineCode := jsUpper(jsString(or(snap.Get("lineCode"), "")))
	special := truthy(snap.Get("isSpecialService"))
	now := float64(nowMs())
	fresh := !truthy(snap.Get("isEstimated")) && !truthy(snap.Get("isDeadReckoned"))
	snapObs := jsNumber(snap.Get("observedAt"))
	observedAt := now
	if isFinite(snapObs) && snapObs > 0 {
		observedAt = snapObs
	}
	speed := finiteNumOrNull(snap.Get("speedKmh"))
	delay := finiteNumOrNull(snap.Get("delayMins"))
	serviceable := func() any {
		if s := jsNumber(snap.Get("serviceableMs")); isFinite(s) && s > 0 {
			return s
		}
		return Undefined
	}
	offRouteM := any(nil)
	if truthy(snap.Get("offRoute")) {
		offRouteM = snap.Get("offRouteM")
	}

	rawLat := snap.Get("lat")
	rawLon := snap.Get("lon")
	lat := jsNumber(rawLat)
	lon := jsNumber(rawLon)
	latCompat := finiteCoordOrUndef(rawLat, lat)
	lonCompat := finiteCoordOrUndef(rawLon, lon)

	var v *Obj
	if vv, ok := f.vehicles.Get(vID); ok {
		v = vv.(*Obj)
		oldLineCode := jsString(v.Get("lineCode"))
		v.Set("lat", lat)
		v.Set("lon", lon)
		v.Set("latitude", latCompat)
		v.Set("longitude", lonCompat)
		v.Set("speedKmh", speed)
		if !snap.IsUndef("hasSpeed") {
			v.Set("hasSpeed", truthy(snap.Get("hasSpeed")))
		}
		v.Set("bearing", jsNumber(or(snap.Get("bearing"), 0.0)))
		v.Set("delayMins", delay)
		if !snap.IsUndef("hasDelay") {
			v.Set("hasDelay", truthy(snap.Get("hasDelay")))
		}
		if truthy(snap.Get("destination")) {
			v.Set("destination", snap.Get("destination"))
		}
		if !snap.IsUndef("direction") {
			v.Set("direction", jsString(snap.Get("direction")))
		}
		v.Set("isRealTime", snap.Get("isRealTime") != false)
		v.Set("isEstimated", truthy(snap.Get("isEstimated")) || truthy(snap.Get("isDeadReckoned")))
		if !snap.IsUndef("serviceableMs") {
			v.Set("serviceableMs", serviceable())
		}
		v.Set("status", "active")
		if fresh {
			v.Set("extrapolatedMs", 0.0)
			v.Set("observedAt", observedAt)
		}
		v.Set("lastSeen", now)
		if lineCode != "" {
			v.Set("lineCode", lineCode)
		}
		if oldLineCode != lineCode && lineCode != "" {
			if sv, ok := f.lineIndex.Get(oldLineCode); ok {
				sv.(*JSMap).Delete(vID)
			}
			v.Set("lineId", or(snap.Get("lineId"), ""))
		}
		if special || isSpecialServiceVehicle(v) {
			v.Set("isSpecialService", special)
		}
		v.Set("isTerminalLayover", truthy(snap.Get("isTerminalLayover")))
		v.Set("offRoute", truthy(snap.Get("offRoute")))
		v.Set("offRouteM", offRouteM)
		for _, k := range []string{"fromStop", "toStop", "fromSeq", "toSeq", "totalProgress", "distanceToNextMeters"} {
			if !snap.IsUndef(k) {
				v.Set(k, snap.Get(k))
			}
		}
	} else {
		var dir any = Undefined
		if !snap.IsUndef("direction") {
			dir = jsString(snap.Get("direction"))
		}
		hasSpeed := any(isFinite(jsNumber(snap.Get("speedKmh"))))
		if !snap.IsUndef("hasSpeed") {
			hasSpeed = truthy(snap.Get("hasSpeed"))
		}
		hasDelay := any(isFinite(jsNumber(snap.Get("delayMins"))))
		if !snap.IsUndef("hasDelay") {
			hasDelay = truthy(snap.Get("hasDelay"))
		}
		v = O(
			"vehicleId", vID,
			"lineId", or(snap.Get("lineId"), ""),
			"lineCode", lineCode,
			"direction", dir,
			"agency", or(snap.Get("agency"), "Transit"),
			"plateNumber", or(snap.Get("plateNumber"), ""),
			"lat", lat,
			"lon", lon,
			"latitude", latCompat,
			"longitude", lonCompat,
			"speedKmh", speed,
			"hasSpeed", hasSpeed,
			"bearing", jsNumber(or(snap.Get("bearing"), 0.0)),
			"delayMins", delay,
			"hasDelay", hasDelay,
			"destination", or(snap.Get("destination"), ""),
			"isRealTime", snap.Get("isRealTime") != false,
			"isEstimated", truthy(snap.Get("isEstimated")) || truthy(snap.Get("isDeadReckoned")),
			"serviceableMs", serviceable(),
			"status", "active",
			"lastSeen", now,
			"observedAt", observedAt,
			"extrapolatedMs", 0.0,
			"lastPersistedAt", 0.0,
			"history", []any{},
			"isTerminalLayover", truthy(snap.Get("isTerminalLayover")),
			"offRoute", truthy(snap.Get("offRoute")),
			"offRouteM", offRouteM,
			"fromStop", definedOr(snap.Get("fromStop"), Undefined),
			"toStop", definedOr(snap.Get("toStop"), Undefined),
			"fromSeq", definedOr(snap.Get("fromSeq"), Undefined),
			"toSeq", definedOr(snap.Get("toSeq"), Undefined),
			"totalProgress", definedOr(snap.Get("totalProgress"), Undefined),
			"distanceToNextMeters", definedOr(snap.Get("distanceToNextMeters"), Undefined),
		)
		if special {
			v.Set("isSpecialService", true)
		}
		f.vehicles.Set(vID, v)
	}
	// Lost while stopped: the map warns that this is the last known position.
	if truthy(snap.Get("isHeldPosition")) {
		v.Set("isHeldPosition", true)
	} else {
		v.Delete("isHeldPosition")
	}

	hist, _ := v.Get("history").([]any)
	hist = append(hist, O("lat", v.Get("lat"), "lon", v.Get("lon"), "speedKmh", v.Get("speedKmh"), "bearing", v.Get("bearing"), "timestamp", now))
	if len(hist) > f.maxMemoryBreadcrumbs {
		hist = append([]any(nil), hist[1:]...)
	}
	v.Set("history", hist)

	if lineCode != "" {
		f.indexLine(lineCode, vID)
	}

	// A special service has no timetable and stays out of every history table.
	if f.db != nil && !special && (!truthy(v.Get("lastPersistedAt")) || now-v.Num("lastPersistedAt") >= f.snapshotIntervalMs) {
		db := f.db
		snapshot := O(
			"vehicleId", v.Get("vehicleId"),
			"lineId", v.Get("lineId"),
			"lineCode", v.Get("lineCode"),
			"agency", v.Get("agency"),
			"lat", v.Get("lat"),
			"lon", v.Get("lon"),
			"speedKmh", v.Get("speedKmh"),
			"bearing", v.Get("bearing"),
			"delayMins", v.Get("delayMins"),
			"isRealTime", v.Get("isRealTime"),
			"status", v.Get("status"),
			"timestamp", now,
		)
		v.Set("lastPersistedAt", now)
		if f.w != nil {
			f.w.await(func() {
				db.recordVehicleSnapshot(snapshot)
			})
		} else {
			db.recordVehicleSnapshot(snapshot)
		}
	}
}

func (f *FlightRecorder) observedAtOf(v *Obj) float64 {
	if o := jsNumber(v.Get("observedAt")); isFinite(o) {
		return o
	}
	return jsNumber(v.Get("lastSeen"))
}

func (f *FlightRecorder) isServiceable(v *Obj) bool {
	if v == nil {
		return false
	}
	obs := f.observedAtOf(v)
	if !isFinite(obs) {
		return false
	}
	return float64(nowMs())-obs <= math.Min(f.maxExtrapolationMs, f.staleEvictionCeilingMs)
}

func (f *FlightRecorder) getLineVehicles(lineCode string) []any {
	if lineCode == "" {
		return []any{}
	}
	sv, ok := f.lineIndex.Get(jsTrim(jsUpper(lineCode)))
	if !ok || sv.(*JSMap).Len() == 0 {
		return []any{}
	}
	out := []any{}
	for _, id := range sv.(*JSMap).Keys() {
		if vv, ok := f.vehicles.Get(id); ok && f.isServiceable(vv.(*Obj)) {
			out = append(out, vv)
		}
	}
	return out
}

func (f *FlightRecorder) getAllVehicles() []any {
	out := []any{}
	for _, id := range f.vehicles.Keys() {
		vv, _ := f.vehicles.Get(id)
		if f.isServiceable(vv.(*Obj)) {
			out = append(out, vv)
		}
	}
	return out
}

// snapshotVehicleForIPC copies a vehicle *Obj once into an immutable,
// history-free snapshot with normalized lat/lon/latitude/longitude fields
// suitable for sharing across the in-process worker bridge without passJSON.
func snapshotVehicleForIPC(o *Obj) *Obj {
	if o == nil {
		return nil
	}
	capHint := len(o.kvs)
	cp := &Obj{
		kvs:  make([]objKV, 0, capHint),
		nIdx: o.nIdx,
	}
	appendEntry := func(k string, val any) {
		if k == "history" || isUndef(val) {
			return
		}
		switch x := val.(type) {
		case nil, bool, string:
			// Immutable scalar; keep as-is.
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				val = nil
			} else {
				val = boxNumber(x + 0)
			}
		case int:
			val = boxNumber(float64(x))
		case int64:
			val = boxNumber(float64(x))
		default:
			val = jsonClone(val)
		}
		cp.kvs = append(cp.kvs, objKV{k, val})
	}
	if o.nIdx == 0 {
		for i := range o.kvs {
			appendEntry(o.kvs[i].k, o.kvs[i].v)
		}
	} else {
		o.each(appendEntry)
	}
	if cp.IsUndef("lat") {
		if rawLat := cp.Get("latitude"); !isNullish(rawLat) {
			if n := jsNumber(rawLat); isFinite(n) {
				cp.Set("lat", n)
			}
		}
	}
	if cp.IsUndef("lon") {
		if rawLon := cp.Get("longitude"); !isNullish(rawLon) {
			if n := jsNumber(rawLon); isFinite(n) {
				cp.Set("lon", n)
			}
		}
	}
	if cp.IsUndef("latitude") {
		if rawLat := cp.Get("lat"); !isNullish(rawLat) {
			if n := jsNumber(rawLat); isFinite(n) {
				cp.Set("latitude", n)
			}
		}
	}
	if cp.IsUndef("longitude") {
		if rawLon := cp.Get("lon"); !isNullish(rawLon) {
			if n := jsNumber(rawLon); isFinite(n) {
				cp.Set("longitude", n)
			}
		}
	}
	if cp.index == nil {
		cp.buildIndex()
	}
	cp.fleetSnapshot = true
	return cp
}

// getAllVehicleSnapshots returns serviceable vehicles copied once without
// their breadcrumb history array, ready for zero-clone in-process FLEET_UPDATE.
func (f *FlightRecorder) getAllVehicleSnapshots() []any {
	out := make([]any, 0, len(f.vehicles.keys))
	for _, id := range f.vehicles.keys {
		vv, _ := f.vehicles.vals[id]
		v, _ := vv.(*Obj)
		if f.isServiceable(v) {
			out = append(out, snapshotVehicleForIPC(v))
		}
	}
	return out
}

func (f *FlightRecorder) getVehicleTrail(vehicleID any) (any, error) {
	if vv, ok := f.vehicles.Get(jsString(vehicleID)); ok {
		if h, _ := vv.(*Obj).Get("history").([]any); len(h) > 0 {
			return append([]any(nil), h...), nil
		}
	}
	if f.gateway != nil {
		return f.callGateway("getVehicleTrail", O("vehicleId", vehicleID, "minutesBack", 60.0))
	}
	return []any{}, nil
}

// statsFlight is one pending getLineDelayStats query and its result.
type statsFlight struct {
	done chan struct{}
	data any
}

// getLineStats caches each line's 24 h delay stats for 30 s. Concurrent misses
// share one query: each costs the worker a scan of the line's day.
func (f *FlightRecorder) getLineStats(lineCode, lineID any) any {
	key := jsUpper(jsString(or(lineCode, ""))) + "|" + jsString(or(lineID, ""))
	now := float64(nowMs())
	if cv, ok := f.statsCache.Get(key); ok {
		c := cv.(*statsEntry)
		if now-c.timestamp < f.statsCacheTtlMs {
			return c.data
		}
	}
	if fl := f.statsInflight[key]; fl != nil {
		f.w.await(func() { <-fl.done })
		return fl.data
	}
	fl := &statsFlight{done: make(chan struct{}), data: noLineStats()}
	if f.statsInflight == nil {
		f.statsInflight = map[string]*statsFlight{}
	}
	f.statsInflight[key] = fl
	defer func() {
		delete(f.statsInflight, key)
		close(fl.done)
	}()
	var data any
	if f.gateway != nil {
		res, err := f.callGateway("getLineDelayStats", O("lineCode", lineCode, "hours", 24.0, "lineId", lineID))
		if err != nil {
			log.Printf("[FlightRecorder] getLineDelayStats unavailable (%s) — serving baseline stats.", err.Error())
			// Asked again next time: a failure is not a line without delays.
			fl.data = noLineStats()
			return fl.data
		} else {
			data = res
		}
	} else {
		data = noLineStats()
	}
	fl.data = data
	f.dropExpiredStats(now)
	f.statsCache.Set(key, &statsEntry{data: data, timestamp: now})
	if f.statsCache.Len() > 500 {
		f.statsCache.DeleteOldest()
	}
	return data
}

// dropExpiredStats forgets the stats too old to be served again; without it
// every line ever asked for, even one that does not exist, stays.
func (f *FlightRecorder) dropExpiredStats(now float64) {
	for _, k := range f.statsCache.Keys() {
		if v, _ := f.statsCache.Get(k); now-v.(*statsEntry).timestamp >= f.statsCacheTtlMs {
			f.statsCache.Delete(k)
		}
	}
}

var errNoGateway = errString("No history gateway configured")

type errString string

func (e errString) Error() string { return string(e) }

func (f *FlightRecorder) getJournalismReport(hours, catalog any) (any, error) {
	if f.gateway == nil {
		return nil, errNoGateway
	}
	return f.callGateway("getJournalismReport", O("hours", hours, "allLinesCatalog", catalog))
}

func (f *FlightRecorder) exportCsv(hours, page any, raw bool) (any, error) {
	return f.exportCsvCtx(context.Background(), hours, page, raw)
}

func (f *FlightRecorder) exportCsvCtx(ctx context.Context, hours, page any, raw bool) (any, error) {
	if f.gateway == nil && f.gatewayCtx == nil {
		return nil, errNoGateway
	}
	return f.callGatewayCtx(ctx, "exportDelayLogsCsv", O("hours", hours, "page", page, "raw", raw))
}

func (f *FlightRecorder) exportVisitsCsv(hours, page any, raw bool) (any, error) {
	return f.exportVisitsCsvCtx(context.Background(), hours, page, raw)
}

func (f *FlightRecorder) exportVisitsCsvCtx(ctx context.Context, hours, page any, raw bool) (any, error) {
	if f.gateway == nil && f.gatewayCtx == nil {
		return nil, errNoGateway
	}
	return f.callGatewayCtx(ctx, "exportStopVisitsCsv", O("hours", hours, "page", page, "raw", raw))
}

func canAdoptFleetSnapshot(v, existing *Obj) bool {
	if !v.fleetSnapshot {
		return false
	}
	if existing == nil {
		return true
	}
	if v.IsUndef("direction") && !existing.IsUndef("direction") {
		return false
	}
	if !truthy(v.Get("extrapolatedMs")) && truthy(existing.Get("extrapolatedMs")) {
		return false
	}
	if h, ok := existing.Get("history").([]any); ok && len(h) > 0 {
		return false
	}
	for _, k := range []string{"fromStop", "toStop", "fromSeq", "toSeq", "totalProgress", "distanceToNextMeters"} {
		if v.IsUndef(k) && !existing.IsUndef(k) {
			return false
		}
	}
	return true
}

func (f *FlightRecorder) syncFleetFromWorker(vehicles any) {
	list, ok := vehicles.([]any)
	if !ok {
		return
	}
	nextVehicles := f.vehiclesScratch
	if nextVehicles == nil {
		nextVehicles = newJSMap()
	} else {
		nextVehicles.ClearReuse()
	}
	for _, lk := range f.lineIndex.keys {
		if sv, ok := f.lineIndex.vals[lk]; ok {
			sv.(*JSMap).ClearReuse()
		}
	}
	now := float64(nowMs())
	for _, x := range list {
		v, _ := x.(*Obj)
		if v == nil || !truthy(v.Get("vehicleId")) {
			continue
		}
		vID := jsString(v.Get("vehicleId"))
		lineCode := jsUpper(jsString(or(v.Get("lineCode"), "")))
		var existing *Obj
		if ev, ok := f.vehicles.Get(vID); ok {
			existing = ev.(*Obj)
		}
		var state *Obj
		if canAdoptFleetSnapshot(v, existing) {
			state = v
		} else {
			fromExisting := func(k string) any {
				if !v.IsUndef(k) {
					return v.Get(k)
				}
				if existing != nil {
					return existing.Get(k)
				}
				return Undefined
			}
			var history any = []any{}
			if h, ok := v.Get("history").([]any); ok && len(h) > 0 {
				history = h
			} else if existing != nil {
				history = existing.Get("history")
			}
			var dir any = Undefined
			if !v.IsUndef("direction") {
				dir = jsString(v.Get("direction"))
			} else if existing != nil {
				dir = existing.Get("direction")
			}
			hasSpeed := any(isFinite(jsNumber(v.Get("speedKmh"))))
			if !v.IsUndef("hasSpeed") {
				hasSpeed = truthy(v.Get("hasSpeed"))
			}
			hasDelay := any(isFinite(jsNumber(v.Get("delayMins"))))
			if !v.IsUndef("hasDelay") {
				hasDelay = truthy(v.Get("hasDelay"))
			}
			var serviceable any = Undefined
			if s := jsNumber(v.Get("serviceableMs")); s > 0 {
				serviceable = s
			}
			lastSeen := or(v.Get("lastSeen"), now)
			var observedAt any = lastSeen
			if o := jsNumber(v.Get("observedAt")); isFinite(o) {
				observedAt = o
			}
			var extrap any = v.Get("extrapolatedMs")
			if !truthy(extrap) {
				if existing != nil {
					extrap = existing.Get("extrapolatedMs")
				} else {
					extrap = 0.0
				}
			}
			offRouteM := any(nil)
			if truthy(v.Get("offRoute")) {
				offRouteM = v.Get("offRouteM")
			}
			rawLat := v.Get("lat")
			rawLon := v.Get("lon")
			lat := jsNumber(rawLat)
			lon := jsNumber(rawLon)
			state = O(
				"vehicleId", vID,
				"lineId", or(v.Get("lineId"), ""),
				"lineCode", lineCode,
				"direction", dir,
				"agency", or(v.Get("agency"), "Transit"),
				"plateNumber", or(v.Get("plateNumber"), ""),
				"lat", lat,
				"lon", lon,
				"latitude", finiteCoordOrUndef(rawLat, lat),
				"longitude", finiteCoordOrUndef(rawLon, lon),
				"speedKmh", finiteNumOrNull(v.Get("speedKmh")),
				"hasSpeed", hasSpeed,
				"bearing", jsNumber(or(v.Get("bearing"), 0.0)),
				"delayMins", finiteNumOrNull(v.Get("delayMins")),
				"hasDelay", hasDelay,
				"destination", or(v.Get("destination"), ""),
				"isRealTime", v.Get("isRealTime") != false,
				"isEstimated", truthy(v.Get("isEstimated")) || truthy(v.Get("isDeadReckoned")),
				"serviceableMs", serviceable,
				"status", or(v.Get("status"), "active"),
				"lastSeen", lastSeen,
				"observedAt", observedAt,
				"lastPersistedAt", or(v.Get("lastPersistedAt"), 0.0),
				"extrapolatedMs", extrap,
				"history", history,
				"isTerminalLayover", truthy(v.Get("isTerminalLayover")),
				"offRoute", truthy(v.Get("offRoute")),
				"offRouteM", offRouteM,
				"fromStop", fromExisting("fromStop"),
				"toStop", fromExisting("toStop"),
				"fromSeq", fromExisting("fromSeq"),
				"toSeq", fromExisting("toSeq"),
				"totalProgress", fromExisting("totalProgress"),
				"distanceToNextMeters", fromExisting("distanceToNextMeters"),
			)
			if truthy(v.Get("isHeldPosition")) {
				state.Set("isHeldPosition", true)
			}
		}
		nextVehicles.Set(vID, state)
		if lineCode != "" {
			sv, ok := f.lineIndex.Get(lineCode)
			if !ok {
				sv = newJSMap()
				f.lineIndex.Set(lineCode, sv)
			}
			sv.(*JSMap).Set(vID, true)
		}
	}
	f.vehicles.ClearReuse()
	f.vehiclesScratch = f.vehicles
	f.vehicles = nextVehicles
}
