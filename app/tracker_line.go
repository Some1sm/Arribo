package main

// Port of mataroTracker.js lines 1397-2593: the line view (_computeLineDetails),
// live and dead-reckoned buses, nearest-segment progress and timetable ghosts.

import (
	"context"
	"math"
	"strings"
)

const offRouteM = 75

// Mataró service-area bounding box used to filter live vehicles.
const (
	mataroBBoxMinLat = 41.48
	mataroBBoxMaxLat = 41.62
	mataroBBoxMinLon = 2.36
	mataroBBoxMaxLon = 2.52
)

// strictEq is JavaScript === for the primitive values compared here.
func strictEq(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case undefinedT:
		return isUndef(b)
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	}
	return a == b
}

// latOf / lonOf resolve the first finite coordinate from lat/latitude and lon/longitude.
func latOf(b *Obj) any { return pickCoordAny(b.Get("lat"), b.Get("latitude")) }
func lonOf(b *Obj) any { return pickCoordAny(b.Get("lon"), b.Get("longitude")) }

// distAny is calculateDistanceMeters on raw values (Number(x) || 0).
func distAny(lat1, lon1, lat2, lon2 any) float64 {
	return distM(jsNumber(lat1), jsNumber(lon1), jsNumber(lat2), jsNumber(lon2))
}

// ptAny is normalizeCoord({lat, lon}).
func ptAny(lat, lon any) LatLon {
	if isNullish(lat) {
		lat = 0.0
	}
	if isNullish(lon) {
		lon = 0.0
	}
	return LatLon{n0(jsNumber(lat)), n0(jsNumber(lon))}
}

// fixAtOf is (b.freshness && Number(b.freshness.observedAt)) || Number(b.observedAt) [|| Number(b.timestamp)] || null.
func fixAtOf(b *Obj, withTimestamp bool) any {
	fr := b.Get("freshness")
	var x any = fr
	if truthy(fr) {
		x = jsNumber(objGet(fr, "observedAt"))
	}
	x = or(x, jsNumber(b.Get("observedAt")))
	if withTimestamp {
		x = or(x, jsNumber(b.Get("timestamp")))
	}
	return or(x, nil)
}

// optionDate resolves options.dateObj / targetDate / referenceDate / now.
// ok is false for a date that does not parse (the source then throws).
func optionDate(opts *Obj) (int64, bool) {
	var d JSDate
	switch {
	case truthy(opts.Get("dateObj")):
		d = newDate(opts.Get("dateObj"))
	case truthy(opts.Get("targetDate")):
		d = newDate(opts.Get("targetDate"))
	case truthy(opts.Get("referenceDate")):
		d = newDate(opts.Get("referenceDate"))
	default:
		return nowMs(), true
	}
	if !d.Valid() {
		return 0, false
	}
	return d.ms(), true
}

func secOfDay(ms int64) float64 {
	c := getDateComponents(ms)
	return float64(c.Hour*3600 + c.Minute*60 + c.Second)
}

func stopsList(v any) []*Obj { return objList(v) }

type mataroLineSetup struct {
	lID            string
	direction      any
	opts           *Obj
	isBoth         bool
	dirIdx         int
	staticTemplate *Obj
	targetMs       int64
	routes         []*Obj
	selected       *Obj
	stops          []*Obj
	allDirections  []any
}

func (t *MataroTracker) resolveLineSetup(lineID any, direction any, opts *Obj) (mataroLineSetup, bool) {
	direction, opts, _ = directionAsOptions(direction, opts)
	lID := t.normalizeLineId(lineID)
	if lID == "" {
		lID = "1"
	}
	isBoth := direction == "both"
	dirIdx := 0
	if !isBoth {
		dirIdx = int(parseIntOr(direction, 0))
	}
	staticTemplate := t.staticTemplate(lID + "_" + jsString(direction))
	if staticTemplate == nil {
		staticTemplate = t.staticTemplate(lID + "_0")
	}
	targetMs, ok := optionDate(opts)
	if !ok {
		return mataroLineSetup{}, false
	}

	routes := t.routes(lID)
	var selected *Obj
	switch {
	case dirIdx >= 0 && dirIdx < len(routes) && routes[dirIdx] != nil:
		selected = routes[dirIdx]
	case len(routes) > 0 && routes[0] != nil:
		selected = routes[0]
	default:
		selected = O("coords", []any{}, "stops", []any{})
	}
	var stops []*Obj
	var allDirections []any
	if staticTemplate != nil {
		stops = stopsList(staticTemplate.Get("stops"))
		allDirections, _ = staticTemplate.Get("allDirections").([]any)
	} else {
		allDirections = []any{}
	}

	return mataroLineSetup{
		lID:            lID,
		direction:      direction,
		opts:           opts,
		isBoth:         isBoth,
		dirIdx:         dirIdx,
		staticTemplate: staticTemplate,
		targetMs:       targetMs,
		routes:         routes,
		selected:       selected,
		stops:          stops,
		allDirections:  allDirections,
	}, true
}

func (t *MataroTracker) resolveRoutePoly(routes []*Obj, dirIdx int) ([]LatLon, PolyTable, bool) {
	var routeObj *Obj
	if dirIdx >= 0 && dirIdx < len(routes) && routes[dirIdx] != nil {
		routeObj = routes[dirIdx]
	} else if len(routes) > 0 {
		routeObj = routes[0]
	}
	if routeObj == nil {
		return nil, PolyTable{}, false
	}
	raw, table := t.routePolyTable(routeObj)
	if len(raw) < 2 || !(table.Total > 0) {
		return nil, PolyTable{}, false
	}
	return raw, table, true
}

func (t *MataroTracker) stitchAndFilterAnonymousVehicles(live []any, lID string, routes []*Obj, now float64) []any {
	if len(live) == 0 {
		return live
	}
	t.stitchAnonymousVehicles(live, lID, routes, now)
	kept := []any{}
	for _, x := range live {
		if !t.isAnonymousVehicle(asObj(x)) {
			kept = append(kept, x)
		}
	}
	return kept
}

func (t *MataroTracker) vehicleHistoryFallback(lID string, now float64, maxAgeMs float64) []any {
	if t.vehicleHistory == nil {
		return nil
	}
	var hist []any
	for _, k := range t.vehicleHistory.Keys() {
		hv, _ := t.vehicleHistory.Get(k)
		h := hv.(*Obj)
		if jsString(h.Get("lineId")) == lID && now-jsNumber(h.Get("lastSeen")) <= maxAgeMs {
			obs := or(jsNumber(h.Get("observedAt")), nil)
			sp := h.Get("speedKmh")
			var speed, delay any = nil, nil
			if numberIsFinite(sp) {
				speed = sp
			}
			if numberIsFinite(h.Get("delayMins")) {
				delay = h.Get("delayMins")
			}
			hasSpeed := numberIsFinite(sp)
			if !h.IsUndef("hasSpeed") {
				hasSpeed = truthy(h.Get("hasSpeed"))
			}
			hasDelay := numberIsFinite(h.Get("delayMins"))
			if !h.IsUndef("hasDelay") {
				hasDelay = truthy(h.Get("hasDelay"))
			}
			hist = append(hist, O(
				"vehicleId", h.Get("vehicleId"),
				"lineId", h.Get("lineId"),
				"direction", h.Get("direction"),
				"directionName", h.Get("directionName"),
				"origin", h.Get("origin"),
				"destination", h.Get("destination"),
				"lat", h.Get("lat"),
				"lon", h.Get("lon"),
				"bearing", h.Get("bearing"),
				"speedKmh", speed,
				"hasSpeed", hasSpeed,
				"delayMins", delay,
				"hasDelay", hasDelay,
				"isEstimated", true,
				"isRealTime", false,
				"observedAt", obs,
				"freshness", O("source", "position", "fetchedAt", now, "observedAt", obs),
				"timestamp", h.Get("lastSeen"), "lastSeen", h.Get("lastSeen"),
			))
		}
	}
	return hist
}

func (t *MataroTracker) mataroFlightRecorderVehicles(lID string) []any {
	if t.w == nil || t.w.fr == nil {
		return nil
	}
	var mataro []any
	for _, x := range t.w.fr.getLineVehicles("L" + lID) {
		v := asObj(x)
		if strings.Contains(jsString(or(v.Get("agency"), "")), "Mataró") || jsString(v.Get("lineId")) == lID {
			mataro = append(mataro, v)
		}
	}
	return mataro
}

// computeFleetSummaryCtx computes activeBuses and fleetStatus for a Mataró line
// without disruptions, cancellations, or route assembly (nil on bad date).
func (t *MataroTracker) computeFleetSummaryCtx(ctx context.Context, lineID any, direction any, opts *Obj) *fleetSummaryResult {
	setup, ok := t.resolveLineSetup(lineID, direction, opts)
	if !ok {
		return nil
	}
	lID, targetMs, routes := setup.lID, setup.targetMs, setup.routes

	live := []any{}
	if !truthy(setup.opts.Get("skipSiri")) {
		if v, err := t.w.siri.getLiveVehiclesCtx(ctx, lID); err == nil && v != nil {
			live = *v
		}
	}
	filtered := []any{}
	for _, x := range live {
		v := asObj(x)
		la, lo, ok := validCoordPair(latOf(v), lonOf(v))
		if !ok {
			continue
		}
		if la < mataroBBoxMinLat || la > mataroBBoxMaxLat || lo < mataroBBoxMinLon || lo > mataroBBoxMaxLon {
			continue
		}
		filtered = append(filtered, v)
	}
	live = filtered

	dayType := resolveDayType(targetMs).DayType
	lineMaxFleet := getScheduledFleetRequirement(lID, dayType, secOfDay(targetMs), true, "")

	if lineMaxFleet > 0 {
		if len(live) == 0 {
			if mataro := t.mataroFlightRecorderVehicles(lID); len(mataro) > 0 {
				live = mataro
			}
		}
		if len(live) > 0 {
			live = t.stitchAndFilterAnonymousVehicles(live, lID, routes, float64(targetMs))
		}
		if len(live) == 0 {
			if hist := t.vehicleHistoryFallback(lID, float64(targetMs), 90000); len(hist) > 0 {
				live = hist
			}
		}
	} else {
		live = []any{}
	}

	isMultiDir := len(routes) > 1
	for i, x := range live {
		v := asObj(x)
		if d := v.Get("direction"); isNullish(d) || d == "" {
			idx := 0
			if isMultiDir {
				idx = t.matchVehicleToRouteIndex(v, routes)
			}
			if v.fleetSnapshot {
				v = v.Clone()
				live[i] = v
			}
			v.Set("direction", numToString(float64(idx)))
		}
	}
	var vehs0, vehs1 []any
	if isMultiDir {
		for _, x := range live {
			switch jsString(asObj(x).Get("direction")) {
			case "0":
				vehs0 = append(vehs0, x)
			case "1":
				vehs1 = append(vehs1, x)
			}
		}
	} else {
		vehs0 = live
	}

	dirStops := func(i int) []*Obj {
		if i < len(setup.allDirections) {
			if s := asObj(setup.allDirections[i]).Get("stops"); truthy(s) {
				return stopsList(s)
			}
		}
		if i < len(routes) && routes[i] != nil {
			if s := routes[i].Get("stops"); truthy(s) {
				return stopsList(s)
			}
		}
		return setup.stops
	}
	route0 := setup.selected
	if len(routes) > 0 && routes[0] != nil {
		route0 = routes[0]
	}
	buses0 := t.processBusesWithDeadReckoning(vehs0, route0, dirStops(0), "0", live, float64(targetMs), routes)
	var buses1 []*Obj
	if isMultiDir {
		buses1 = t.processBusesWithDeadReckoning(vehs1, routes[1], dirStops(1), "1", live, float64(targetMs), routes)
	}

	unique := newJSMap()
	for _, b := range append(append([]*Obj{}, buses0...), buses1...) {
		vID := jsString(or(b.Get("vehicleId"), b.Get("tripId")))
		if !unique.Has(vID) {
			unique.Set(vID, b)
		} else {
			ev, _ := unique.Get(vID)
			if truthy(ev.(*Obj).Get("isEstimated")) && !truthy(b.Get("isEstimated")) {
				unique.Set(vID, b)
			}
		}
	}
	var allLine []*Obj
	for _, k := range unique.Keys() {
		bv, _ := unique.Get(k)
		b := bv.(*Obj)
		fi := getVehicleFleetInfo(or(b.Get("vehicleId"), b.Get("tripId")))
		c := b.Clone()
		c.Set("propulsion", fi.Get("propulsion"))
		c.Set("isElectric", fi.Get("isElectric"))
		c.Set("isHybrid", fi.Get("isHybrid"))
		c.Set("propulsionBadge", fi.Get("propulsionBadge"))
		c.Set("propulsionIcon", fi.Get("badgeIcon"))
		c.Set("propulsionClass", fi.Get("badgeClass"))
		c.Set("modelName", fi.Get("modelName"))
		c.Set("isAccessible", fi.Get("isAccessible"))
		allLine = append(allLine, c)
	}

	synthetic, fleetStatus := t.synthesizeMissingScheduledBuses(lID, setup.direction, routes, setup.allDirections, allLine, targetMs, live)

	var processed []*Obj
	if setup.isBoth {
		processed = append(processed, allLine...)
	} else {
		want := numToString(float64(setup.dirIdx))
		for _, b := range allLine {
			if jsString(b.Get("direction")) == want {
				processed = append(processed, b)
			}
		}
	}
	processed = append(processed, synthetic...)

	maxFleetLimit := 0.0
	if lineMaxFleet != 0 {
		if setup.isBoth {
			maxFleetLimit = lineMaxFleet
		} else {
			maxFleetLimit = math.Max(1, fleetStatus.Num("scheduledVehicles"))
		}
	}
	if maxFleetLimit == 0 {
		processed = nil
	} else if float64(len(processed)) > maxFleetLimit {
		var phys, synth []*Obj
		for _, b := range processed {
			if t.isPhysicalVehicle(b) {
				phys = append(phys, b)
			} else {
				synth = append(synth, b)
			}
		}
		capped := phys[:jsSliceLen(len(phys), maxFleetLimit)]
		remaining := math.Max(0, maxFleetLimit-float64(len(capped)))
		processed = append(append([]*Obj{}, capped...), synth[:jsSliceLen(len(synth), remaining)]...)
	}

	hasLiveGps := false
	isOnlyEstimated := maxFleetLimit > 0 && len(processed) > 0
	for _, b := range processed {
		if !truthy(b.Get("isEstimated")) {
			hasLiveGps = maxFleetLimit > 0
			isOnlyEstimated = false
		}
	}

	activeBuses := make([]any, len(processed))
	for i, b := range processed {
		activeBuses[i] = b
	}
	fs := fleetStatus
	if lineMaxFleet == 0 || maxFleetLimit == 0 {
		fs = O("scheduledVehicles", 0.0, "scheduledBuses", 0.0, "notDrawn", O(),
			"liveGpsVehicles", 0.0, "estimatedVehicles", 0.0, "deadReckonedVehicles", 0.0, "fleetCoveragePct", 100.0)
	}
	return &fleetSummaryResult{
		activeBuses:     activeBuses,
		fleetStatus:     fs,
		hasLiveGps:      hasLiveGps,
		isOnlyEstimated: isOnlyEstimated,
	}
}

// computeLineDetails is _computeLineDetails. nil means the source would
// have rejected (an unparseable date).
func (t *MataroTracker) computeLineDetails(lineID any, direction any, opts *Obj) *Obj {
	summary := t.computeFleetSummary(lineID, direction, opts)
	return t.assembleLineDetails(lineID, direction, opts, summary)
}

// assembleLineDetails combines a precomputed fleetSummaryResult with static
// route geometry, disruptions, and stop cancellation badges.
func (t *MataroTracker) assembleLineDetails(lineID any, direction any, opts *Obj, summary *fleetSummaryResult) *Obj {
	if summary == nil {
		return nil
	}
	setup, ok := t.resolveLineSetup(lineID, direction, opts)
	if !ok {
		return nil
	}
	lID, targetMs := setup.lID, setup.targetMs

	lineInfo := t.lineInfo(lID)
	if lineInfo == nil {
		lineInfo = O("id", lID, "name", "Línia "+lID, "color", "#009485")
	}
	var polyline any
	if setup.staticTemplate != nil {
		polyline = setup.staticTemplate.Get("polyline")
	} else {
		polyline = polylineValue(setup.selected)
	}

	disruptions := t.getDisruptions(lID)
	cancelled := t.getCancelledStopsForLine(lID, disruptions, float64(targetMs), nil)
	// Dated diversions from src/data/mataro_events.json (mataroevents.go):
	// added after Avanza's notices are read, so their text is never parsed.
	disruptions = append(disruptions, calendarNotices(lID, targetMs)...)
	diverted := calendarClosedStops(lID, targetMs)

	withStatus := func(list []*Obj) []any {
		out := []any{}
		for _, s := range list {
			sID := jsString(s.Get("id"))
			c := s.Clone()
			isC := cancelled.Has(sID)
			c.Set("isCancelled", isC)
			var reason any
			if isC {
				reason, _ = cancelled.Get(sID)
			}
			if title, ok := diverted[sID]; ok && !isC {
				// Closed by a dated diversion: additive "divertedBy" says why.
				c.Set("isCancelled", true)
				reason = title
				c.Set("divertedBy", title)
			}
			c.Set("cancelledReason", reason)
			out = append(out, c)
		}
		return out
	}
	stopsWithStatus := withStatus(setup.stops)
	allDirs := []any{}
	for _, d := range setup.allDirections {
		do := asObj(d)
		c := do.Clone()
		c.Set("stops", withStatus(stopsList(or(do.Get("stops"), []any{}))))
		allDirs = append(allDirs, c)
	}

	directions := []any{}
	for idx, r := range setup.routes {
		sc := 0.0
		if truthy(r.Get("stops")) {
			sc = jsNumber(lengthOf(r.Get("stops")))
		}
		directions = append(directions, O("dirId", numToString(float64(idx)), "routeId", r.Get("id"), "name", r.Get("name"), "stopsCount", sc))
	}
	var secCoords, secStops any = nil, nil
	if setup.isBoth && len(allDirs) > 1 {
		secCoords = asObj(allDirs[1]).Get("polyline")
		secStops = asObj(allDirs[1]).Get("stops")
	}
	direction2 := "both"
	directionName := any("Ambdós sentits")
	if !setup.isBoth {
		direction2 = numToString(float64(setup.dirIdx))
		directionName = or(setup.selected.Get("name"), jsString(lineInfo.Get("name")))
	}

	res := O()
	if setup.staticTemplate != nil {
		res = setup.staticTemplate.Clone()
	}
	res.Set("lineId", lID)
	res.Set("code", "L"+lID)
	res.Set("name", jsTrim(jsString(lineInfo.Get("name"))))
	res.Set("color", lineInfo.Get("color"))
	res.Set("agency", "Mataró Bus (Avanza)")
	res.Set("group", "mataro")
	res.Set("direction", direction2)
	res.Set("directionName", directionName)
	res.Set("directions", directions)
	res.Set("totalStops", float64(len(stopsWithStatus)))
	res.Set("stops", stopsWithStatus)
	res.Set("coords", polyline)
	res.Set("polyline", polyline)
	res.Set("geometrySource", "gtfs")
	res.Set("geometryEstimated", false)
	res.Set("secondaryCoords", secCoords)
	res.Set("secondaryStops", secStops)
	res.Set("secondaryColor", "#38bdf8")
	res.Set("allDirections", allDirs)
	res.Set("activeBuses", summary.activeBuses)
	res.Set("totalActiveBuses", float64(len(summary.activeBuses)))
	res.Set("fleetStatus", summary.fleetStatus)
	res.Set("isRealTime", summary.hasLiveGps)
	res.Set("isEstimated", summary.isOnlyEstimated)
	res.Set("isScheduleBaseline", len(summary.activeBuses) == 0)
	res.Set("lastSyncTimestamp", float64(nowMs()))
	res.Set("disruptions", disruptions)
	return res
}
