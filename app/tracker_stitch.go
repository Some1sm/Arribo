package main

// Route direction matching, anonymous vehicle identity stitching, bucketed
// line/fleet caching, and ghost hysteresis state for MataroTracker.

import (
	"math"
	"regexp"
	"sort"
	"strings"
)

var reNonAlnumLower = regexp.MustCompile(`[^a-z0-9]`)

func cleanAlnum(v any) string {
	return reNonAlnumLower.ReplaceAllLiteralString(jsLower(jsString(or(v, ""))), "")
}

// matchVehicleToRouteIndex picks a vehicle's direction (0 = Anada, 1 = Tornada).
func (t *MataroTracker) matchVehicleToRouteIndex(v *Obj, routes []*Obj) int {
	if len(routes) <= 1 {
		return 0
	}
	if d := v.Get("direction"); !isNullish(d) && d != "" {
		p := parseIntJS(d)
		if !math.IsNaN(p) && p >= 0 && p < float64(len(routes)) {
			return int(p)
		}
	}
	cleanDir := cleanAlnum(v.Get("directionName"))
	cleanDest := cleanAlnum(v.Get("destination"))

	for i, r := range routes {
		cr := cleanAlnum(r.Get("name"))
		if cleanDir != "" && cr != "" && cleanDir == cr {
			return i
		}
	}
	for i, r := range routes {
		parts := strings.Split(jsString(or(r.Get("name"), "")), "-")
		dp := ""
		if len(parts) > 1 && parts[1] != "" {
			dp = parts[1]
		} else if parts[0] != "" {
			dp = parts[0]
		}
		dp = reNonAlnumLower.ReplaceAllLiteralString(jsLower(dp), "")
		if cleanDest != "" && dp != "" && (strings.Contains(dp, cleanDest) || strings.Contains(cleanDest, dp)) {
			return i
		}
	}
	for i, r := range routes {
		cr := cleanAlnum(r.Get("name"))
		if cleanDir != "" && cr != "" && (strings.Contains(cleanDir, cr) || strings.Contains(cr, cleanDir)) {
			return i
		}
	}

	vLat, okLat := pickCoord(v.Get("lat"), v.Get("latitude"))
	vLon, okLon := pickCoord(v.Get("lon"), v.Get("longitude"))
	if okLat && okLon {
		best := 0
		minD := math.Inf(1)
		p := LatLon{n0(vLat), n0(vLon)}
		for i, r := range routes {
			coords := t.routeCoords(r)
			if len(coords) < 2 {
				continue
			}
			snap := snapPointToPolyline(p, coords)
			dist := snap.Dist
			if vb := v.Get("bearing"); !isNullish(vb) {
				diff := math.Abs(math.Mod(jsNumber(vb)-snap.Bearing+540, 360) - 180)
				if diff > 100 {
					dist += 1200
				}
			}
			if dist < minD {
				minD = dist
				best = i
			}
		}
		return best
	}
	return 0
}

// isAnonymousVehicle: a fix the operator never identified ("Bus", empty...).
func (t *MataroTracker) isAnonymousVehicle(v *Obj) bool {
	if v == nil {
		return true
	}
	raw := ""
	if !v.IsNullish("vehicleId") {
		raw = jsTrim(jsString(v.Get("vehicleId")))
	}
	if raw == "" {
		return true
	}
	l := jsLower(raw)
	return l == "bus" || l == "vehicle" || l == "unknown"
}

// stitchAnonymousVehicles gives anonymous fixes the id of a recently seen bus.
func (t *MataroTracker) stitchAnonymousVehicles(live []any, lineID string, routes []*Obj, now float64) []any {
	if len(live) == 0 {
		return live
	}
	hasAnon := false
	for _, x := range live {
		if t.isAnonymousVehicle(asObj(x)) {
			hasAnon = true
			break
		}
	}
	if !hasAnon {
		return live
	}
	activeKnown := map[string]bool{}
	for _, x := range live {
		v := asObj(x)
		if !t.isAnonymousVehicle(v) {
			activeKnown[jsTrim(jsString(v.Get("vehicleId")))] = true
		}
	}
	type cand struct {
		vehicleID  string
		obj        *Obj
		elapsedSec float64
	}
	var cands []cand
	for _, vID := range t.vehicleHistory.Keys() {
		hv, _ := t.vehicleHistory.Get(vID)
		hist := hv.(*Obj)
		clean := jsTrim(vID)
		if clean == "" || t.isAnonymousVehicle(O("vehicleId", clean)) {
			continue
		}
		if strings.HasPrefix(clean, "EST_") || truthy(hist.Get("isGhostVehicle")) || truthy(hist.Get("isTheoretical")) {
			continue
		}
		if jsString(hist.Get("lineId")) != lineID {
			continue
		}
		if activeKnown[clean] {
			continue
		}
		elapsed := (now - jsNumber(or(hist.Get("lastSeen"), 0.0))) / 1000
		if math.Abs(elapsed) <= 90 {
			cands = append(cands, cand{clean, O(
				"vehicleId", clean,
				"direction", hist.Get("direction"),
				"lat", hist.Get("lat"),
				"lon", hist.Get("lon"),
				"bearing", hist.Get("bearing"),
				"speedKmh", hist.Get("speedKmh"),
				"delayMins", hist.Get("delayMins"),
				"lineName", hist.Get("lineName"),
				"directionName", hist.Get("directionName"),
				"origin", hist.Get("origin"),
				"destination", hist.Get("destination"),
			), math.Max(0, elapsed)})
		}
	}
	if len(cands) == 0 {
		return live
	}
	claimed := map[string]bool{}
	for _, x := range live {
		anon := asObj(x)
		if !t.isAnonymousVehicle(anon) {
			continue
		}
		aLat, okLat := pickCoord(anon.Get("lat"), anon.Get("latitude"))
		aLon, okLon := pickCoord(anon.Get("lon"), anon.Get("longitude"))
		if !okLat || !okLon {
			continue
		}
		anonDir := t.matchVehicleToRouteIndex(anon, routes)
		var best *cand
		bestScore := math.Inf(1)
		for i := range cands {
			c := &cands[i]
			if claimed[c.vehicleID] {
				continue
			}
			cLat, cLon, okCand := validCoordPair(c.obj.Get("lat"), c.obj.Get("lon"))
			if !okCand {
				continue
			}
			dist := distM(cLat, cLon, aLat, aLon)
			if dist > math.Max(400, (c.elapsedSec+15)*22) {
				continue
			}
			dirMatch := true
			if d := c.obj.Get("direction"); !isNullish(d) {
				dirMatch = jsString(d) == numToString(float64(anonDir))
			}
			score := dist
			if !dirMatch {
				score += 2500
			}
			if score < bestScore {
				bestScore = score
				best = c
			}
		}
		if best == nil {
			continue
		}
		b := best.obj
		claimed[best.vehicleID] = true
		activeKnown[best.vehicleID] = true
		anon.Set("vehicleId", best.vehicleID)
		anon.Set("stitchedFromHistory", true)
		for _, k := range []string{"lineName", "directionName", "origin", "destination"} {
			if !truthy(anon.Get(k)) && truthy(b.Get(k)) {
				anon.Set(k, b.Get(k))
			}
		}
		pick := func(k string) any {
			if !anon.IsUndef(k) {
				return anon.Get(k)
			}
			return b.Get(k)
		}
		prev, _ := t.vehicleHistory.Get(best.vehicleID)
		h := O()
		if po, ok := prev.(*Obj); ok {
			h = po.Clone()
		}
		h.Set("vehicleId", best.vehicleID)
		h.Set("lineId", lineID)
		h.Set("direction", numToString(float64(anonDir)))
		h.Set("lat", aLat)
		h.Set("lon", aLon)
		h.Set("bearing", pick("bearing"))
		h.Set("speedKmh", pick("speedKmh"))
		h.Set("delayMins", pick("delayMins"))
		h.Set("lastSeen", now)
		h.Set("directionName", or(anon.Get("directionName"), b.Get("directionName")))
		h.Set("origin", or(anon.Get("origin"), b.Get("origin")))
		h.Set("destination", or(anon.Get("destination"), b.Get("destination")))
		t.vehicleHistory.Set(best.vehicleID, h)
		t.vehicleHistory.Delete("Bus")
		t.vehicleHistory.Delete("bus")
	}
	return live
}

func asObj(v any) *Obj {
	o, _ := v.(*Obj)
	return o
}

// getBucketedLineCache centralizes 5-second bucketed caching, singleflight
// coalescing, revalidation, and 24-entry eviction for Mataró per-line views.
func (t *MataroTracker) getBucketedLineCache(
	cache **JSMap,
	inflightMap *map[string]*inflight,
	lineID any,
	direction any,
	opts *Obj,
	computeBypass func(lineID any, direction any, opts *Obj) any,
	computeCached func(lID string, dirKey string) any,
) any {
	if isUndef(direction) {
		direction = "0"
	}
	direction, opts, notPlain := directionAsOptions(direction, opts)
	lID := t.normalizeLineId(lineID)
	if lID == "" {
		lID = "1"
	}
	if !mataroAgency.hasLine(lID) || notPlain || (opts != nil && opts.Len() > 0) {
		return computeBypass(lineID, direction, opts)
	}
	dirKey := "both"
	if direction != "both" {
		dirKey = numToString(parseIntOr(direction, 0))
	}
	if *cache == nil {
		*cache = newJSMap()
	}
	if *inflightMap == nil {
		*inflightMap = map[string]*inflight{}
	}
	now := float64(nowMs())
	nowSec := int64(math.Floor(now / 1000))
	bucket5 := nowSec / lineCacheBucketSec
	generation := t.lineCacheGen
	source := t.w.siri.cacheEntry("veh_" + lID)
	sourceFresh := source != nil && now-source.ts < t.w.siri.cacheTtlMs
	key := lID + "_" + dirKey
	if cv, ok := (*cache).Get(key); ok {
		c := cv.(*lineDetailsEntry)
		if sourceFresh && c.bucket/lineCacheBucketSec == bucket5 && c.source == source && c.generation == generation {
			return c.result
		}
	}
	inflightKey := key + "_" + numToString(float64(bucket5)) + "_" + numToString(float64(generation))
	pending := (*inflightMap)[inflightKey]
	if pending == nil || pending.source != source {
		pending = &inflight{done: make(chan struct{}), source: source}
		(*inflightMap)[inflightKey] = pending
		defer func() {
			if (*inflightMap)[inflightKey] == pending {
				delete(*inflightMap, inflightKey)
			}
			close(pending.done)
		}()
		result := computeCached(lID, dirKey)
		cur := t.w.siri.cacheEntry("veh_" + lID)
		if result != nil && generation == t.lineCacheGen && bucket5 == lineCacheBucket5(float64(nowMs())) && cur != nil && (source == cur || !sourceFresh) {
			(*cache).Set(key, &lineDetailsEntry{result: result, source: cur, bucket: nowSec, generation: generation})
			if (*cache).Len() > 24 {
				(*cache).DeleteOldest()
			}
		}
		pending.val = result
		return result
	}
	p := pending
	t.w.await(func() { <-p.done })
	return p.val
}

// getFleetSummary serves the lightweight per-line activeBuses and fleetStatus
// view, cached in 5-second buckets per SIRI snapshot without disruption
// lookups, stop cancellation annotation, or static route envelope assembly.
// Returned *fleetSummaryResult and its nested values are read-only.
func (t *MataroTracker) getFleetSummary(lineID any, direction any, opts *Obj) *fleetSummaryResult {
	v := t.getBucketedLineCache(
		&t.fleetSummaryCache,
		&t.fleetSummaryInflight,
		lineID,
		direction,
		opts,
		func(lineID any, direction any, opts *Obj) any {
			if r := t.computeFleetSummary(lineID, direction, opts); r != nil {
				return r
			}
			return nil
		},
		func(lID string, dirKey string) any {
			if r := t.computeFleetSummary(lID, dirKey, nil); r != nil {
				return r
			}
			return nil
		},
	)
	s, _ := v.(*fleetSummaryResult)
	return s
}

// getLineDetails serves the computed line view, cached in 5-second buckets per
// SIRI snapshot. Cached entries are treated as immutable: callers receive a
// shallow top-level clone (Obj.Clone) so top-level keys like activeBuses and
// delayStats can be replaced safely without deep-cloning static geometry or
// stop trees. opts nil is the default {}.
func (t *MataroTracker) getLineDetails(lineID any, direction any, opts *Obj) *Obj {
	v := t.getBucketedLineCache(
		&t.lineDetailsCache,
		&t.lineDetailsInflight,
		lineID,
		direction,
		opts,
		func(lineID any, direction any, opts *Obj) any {
			if r := t.computeLineDetails(lineID, direction, opts); r != nil {
				return r
			}
			return nil
		},
		func(lID string, dirKey string) any {
			summary := t.getFleetSummary(lID, dirKey, nil)
			if r := t.assembleLineDetails(lID, dirKey, nil, summary); r != nil {
				return r
			}
			return nil
		},
	)
	if o, ok := v.(*Obj); ok && o != nil {
		return o.Clone()
	}
	return nil
}

// directionAsOptions is the source's
//
//	if (typeof direction === 'object' && direction !== null) { options = direction; direction = '0'; }
//
// A query string can make direction an array or an object. An array read
// as options has no named fields (an empty options object here) but is not
// a plain object, which getLineDetails treats as "do not cache".
func directionAsOptions(direction any, opts *Obj) (any, *Obj, bool) {
	switch d := direction.(type) {
	case *Obj:
		if d != nil {
			return "0", d, false
		}
	case []any:
		return "0", O(), true
	}
	return direction, opts, false
}

func (t *MataroTracker) invalidateLineDetailsCache() {
	t.lineCacheGen++
	if t.lineDetailsCache != nil {
		t.lineDetailsCache.Clear()
	}
	if t.fleetSummaryCache != nil {
		t.fleetSummaryCache.Clear()
	}
}

// fetchLiveVehicles is the BaseTracker interface: a line's active buses.
func (t *MataroTracker) fetchLiveVehicles(lineID any) []any {
	lID := t.normalizeLineId(lineID)
	if lID == "" {
		lID = "1"
	}
	d := t.getLineDetails(lID, "both", nil)
	if a, ok := d.Get("activeBuses").([]any); ok {
		return a
	}
	return []any{}
}

func (t *MataroTracker) fetchStopArrivals(stopID, lineID, direction any) []any {
	sID := t.normalizeStopId(stopID)
	deps := t.getStopDepartures(sID, lineID, direction, O())
	if a, ok := deps.Get("departures").([]any); ok {
		return a
	}
	return []any{}
}

const passedStopToleranceM = 30

const (
	ghostOverlapSameDirM  = 100
	ghostOverlapCrossDirM = 250
	ghostReleaseSameDirM  = 350
	ghostReleaseCrossDirM = 600
	ghostHysteresisTTLMs  = 300000
)

func (t *MataroTracker) wasGhostDrawnRecently(key string) bool {
	t.pruneGhostHysteresis()
	return t.ghostHysteresisMemory.Has(key)
}

func (t *MataroTracker) markGhostDrawn(key string) {
	t.ghostHysteresisMemory.Set(key, float64(nowMs()))
	t.pruneGhostHysteresis()
}

func (t *MataroTracker) pruneGhostHysteresis() {
	cutoff := float64(nowMs()) - ghostHysteresisTTLMs
	for _, k := range t.ghostHysteresisMemory.Keys() {
		v, _ := t.ghostHysteresisMemory.Get(k)
		if v.(float64) < cutoff {
			t.ghostHysteresisMemory.Delete(k)
		}
	}
	if t.ghostHysteresisMemory.Len() <= 256 {
		return
	}
	keys := t.ghostHysteresisMemory.Keys()
	sort.SliceStable(keys, func(i, j int) bool {
		a, _ := t.ghostHysteresisMemory.Get(keys[i])
		b, _ := t.ghostHysteresisMemory.Get(keys[j])
		return a.(float64) < b.(float64)
	})
	for i := 0; i < len(keys)-256; i++ {
		t.ghostHysteresisMemory.Delete(keys[i])
	}
}
