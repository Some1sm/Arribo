package main

// AMB's buses on the lines of the timetable.

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ambCatalogRouteIndex maps normalized AMB line codes (plus rider display
// codes and underlying GTFS numeric route_ids with leading zeros stripped,
// e.g. "0221" -> "221", and "L0256" -> "256") to all matching GTFS catalog
// candidate routes for O(1) lookup and spatial disambiguation when emitting
// hundreds of live AMB/Generalitat buses.
func ambCatalogRouteIndex(op *rtCatalogOp) map[string][]rtRoute {
	if op == nil || len(op.Lines) == 0 {
		return nil
	}
	idx := make(map[string][]rtRoute, len(op.Lines)*2)
	addCandidate := func(alias string, r rtRoute) {
		k := ambNormLine(alias)
		if k == "" {
			return
		}
		for _, existing := range idx[k] {
			if existing.Code == r.Code {
				return
			}
		}
		idx[k] = append(idx[k], r)
	}
	for _, r := range op.Lines {
		if r.Code == "" {
			continue
		}
		disp := r.sourceCode()
		addCandidate(disp, r)
		addCandidate(r.Code, r)
		if trimmed := strings.TrimLeft(strings.TrimSpace(r.Code), "0"); trimmed != "" {
			addCandidate(trimmed, r)
		}
		// Also alias "L0256" / "L221" -> "256" / "221" as fallback (numeric suffixes
		// only so "LB1" does not collide with "B1").
		for _, c := range []string{disp, r.Code} {
			if len(c) > 1 && (c[0] == 'L' || c[0] == 'l') && c[1] >= '0' && c[1] <= '9' {
				trimmed := strings.TrimLeft(c[1:], "0")
				if trimmed != "" {
					addCandidate(trimmed, r)
				}
			}
		}
		for _, rid := range r.RouteIDs {
			addCandidate(rid, r)
			if trimmed := strings.TrimLeft(strings.TrimSpace(rid), "0"); trimmed != "" {
				addCandidate(trimmed, r)
			}
		}
	}
	return idx
}

// ambDirToGTFS maps AMB's routeId last digit (1/2) to GTFS direction_id (0/1).
// Returns "" when unknown.
func ambDirToGTFS(dir int) string {
	switch dir {
	case 1:
		return "0"
	case 2:
		return "1"
	default:
		return ""
	}
}

var (
	ambResolveMatchCalls atomic.Int64
	ambProfileDistCalls  atomic.Int64
	ambBearingScanCalls  atomic.Int64
)

type ambCatalogEntry struct {
	info     operatorInfo
	op       *rtCatalogOp
	routeIdx map[string][]rtRoute
}

var (
	ambRouteIdxMu    sync.RWMutex
	ambRouteIdxCache = map[*rtCatalogOp]map[string][]rtRoute{}
)

func cachedAmbRouteIndex(op *rtCatalogOp) map[string][]rtRoute {
	if op == nil {
		return nil
	}
	ambRouteIdxMu.RLock()
	idx := ambRouteIdxCache[op]
	ambRouteIdxMu.RUnlock()
	if idx != nil {
		return idx
	}
	idx = ambCatalogRouteIndex(op)
	ambRouteIdxMu.Lock()
	if existing := ambRouteIdxCache[op]; existing != nil {
		ambRouteIdxMu.Unlock()
		return existing
	}
	if len(ambRouteIdxCache) > 0 {
		liveOps := map[*rtCatalogOp]struct{}{}
		rtCatalog.Range(func(_, v any) bool {
			if c, ok := v.(*rtCatalogOp); ok && c != nil {
				liveOps[c] = struct{}{}
			}
			return true
		})
		for k := range ambRouteIdxCache {
			if _, live := liveOps[k]; !live {
				delete(ambRouteIdxCache, k)
			}
		}
	}
	ambRouteIdxCache[op] = idx
	ambRouteIdxMu.Unlock()
	return idx
}

func ambBusCatalogCandidates() []operatorInfo {
	candidates := make([]operatorInfo, 0, 4+len(moventisNapOperators))
	candidates = append(candidates, ambOperator)
	candidates = append(candidates, moventisNapOperators...)
	candidates = append(candidates, movVallesOperator)
	candidates = append(candidates, gencatBusOperator, atmUrbanOperator)
	return candidates
}

// ambProfileMinDistKm returns the minimum distance in km from (lat, lon) to
// any stop (or geometry vertex) of prof, or +Inf if prof has no coordinates.
func ambProfileMinDistKm(prof *rtLineProfile, lat, lon float64) float64 {
	ambProfileDistCalls.Add(1)
	if prof == nil {
		return math.Inf(1)
	}
	best := math.Inf(1)
	for i := range prof.Directions {
		d := &prof.Directions[i]
		for _, st := range d.Stops {
			if dist := haversineKm(lat, lon, st.Lat, st.Lon); dist < best {
				best = dist
			}
		}
		if math.IsInf(best, 1) {
			for _, pt := range d.path() {
				if dist := haversineKm(lat, lon, pt[0], pt[1]); dist < best {
					best = dist
				}
			}
		}
	}
	return best
}

// ambResolveCatalogMatch finds the best catalog entry for an AMB GPS vehicle.
// When multiple operators or routes share a rider code (e.g. amb:A1 Aerobús vs
// moventis_sarbus:A1 Sabadell, or multiple gencat_bus e1 corridors), the route
// closest to (lat, lon) within ambCatalogMaxDistKm wins. Non-AMB routes without
// profile coordinates (+Inf distance) are rejected so missing geometry cannot
// hijack AMB vehicles.
func ambResolveCatalogMatch(v ambVeh, catalogs []ambCatalogEntry, prec *busCatalogPrecedence) (entry *ambCatalogEntry, route rtRoute, matched bool) {
	ambResolveMatchCalls.Add(1)
	norm := ambNormLine(v.Line)
	bestDist := math.Inf(1)
	for i := range catalogs {
		c := &catalogs[i]
		routes, ok := c.routeIdx[norm]
		if !ok {
			continue
		}
		for _, r := range routes {
			if prec.isSuppressed(c.info.ID, r.Code) {
				continue
			}
			var prof *rtLineProfile
			if c.op != nil && c.op.Profiles != nil {
				prof = c.op.Profiles[r.Code]
			}
			dist := ambProfileMinDistKm(prof, v.Lat, v.Lon)
			if math.IsInf(dist, 1) {
				if c.info.ID != ambAgencyID {
					continue
				}
			} else if dist > ambCatalogMaxDistKm {
				continue
			}
			margin := 0.25
			if matched && entry == c {
				margin = 0
			}
			if !matched || dist < bestDist-margin {
				entry, route, matched, bestDist = c, r, true, dist
			}
		}
	}
	return entry, route, matched
}

func ambCatalogVehicleJSONWithTrips(v ambVeh, snapAt, now time.Time, info operatorInfo, op *rtCatalogOp, route rtRoute, inCatalog bool, liveTrips map[string]ambVehTripLive) *Obj {
	obsAt := v.ObservedAt
	if obsAt.IsZero() {
		obsAt = snapAt
	}
	if now.Sub(obsAt) > ambVehMaxAge {
		return nil
	}
	rec := precomputeAmbCatalogVeh(v, snapAt, info, op, route, inCatalog)
	return rec.toJSON(now, liveTrips)
}

type ambCatalogCacheKey struct {
	snap             *ambVehSnapshot
	movSnap          *movSnapshot
	sagalesPtr       *sagalesPoller
	sagalesVer       uint64
	sagalesByCodeLen int
	sagalesLinesLen  int
	prec             *busCatalogPrecedence
}

type ambCatalogCacheEntry struct {
	key              ambCatalogCacheKey
	catalogOps       []*rtCatalogOp
	vehicles         []ambPrecomputedVeh
	latestObsByRoute map[busRouteKey]time.Time
}

func (e *ambCatalogCacheEntry) hasFreshRoute(agencyID, code string, now time.Time) bool {
	if e == nil || len(e.latestObsByRoute) == 0 || agencyID == "" || code == "" {
		return false
	}
	obsAt, ok := e.latestObsByRoute[busRouteKey{agencyID: agencyID, code: code}]
	return ok && now.Sub(obsAt) <= ambVehMaxAge
}

func ambFreshCatalogEntry(now time.Time) *ambCatalogCacheEntry {
	p := ambVehLive.Load()
	if p == nil {
		return nil
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return nil
	}
	return ambPrecomputedEntry(snap)
}

var (
	ambCatalogCacheMu sync.RWMutex
	ambCatalogCache   *ambCatalogCacheEntry
)

func catalogOpsEqual(a, b []*rtCatalogOp) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func ambPrecomputedVehicles(snap *ambVehSnapshot) []ambPrecomputedVeh {
	if entry := ambPrecomputedEntry(snap); entry != nil {
		return entry.vehicles
	}
	return nil
}

func ambPrecomputedEntry(snap *ambVehSnapshot) *ambCatalogCacheEntry {
	var movSnap *movSnapshot
	if mp := movLive.Load(); mp != nil {
		movSnap = mp.snap.Load()
	}

	sp := sagalesLive.Load()
	var sagVer uint64
	var sagByCodeLen, sagLinesLen int
	if sp != nil {
		sp.mu.RLock()
		sagVer = sp.catalogVer
		sagByCodeLen = len(sp.byCode)
		sagLinesLen = len(sp.lines)
		sp.mu.RUnlock()
	}

	prec := cachedBusCatalogPrecedence()
	key := ambCatalogCacheKey{
		snap:             snap,
		movSnap:          movSnap,
		sagalesPtr:       sp,
		sagalesVer:       sagVer,
		sagalesByCodeLen: sagByCodeLen,
		sagalesLinesLen:  sagLinesLen,
		prec:             prec,
	}

	// Collect current loaded *rtCatalogOp pointers in candidate priority order
	// using a stack buffer so cache hits perform zero heap allocations.
	var opsBuf [16]*rtCatalogOp
	nCand := 4 + len(moventisNapOperators)
	var ops []*rtCatalogOp
	if nCand <= len(opsBuf) {
		ops = opsBuf[:nCand]
	} else {
		ops = make([]*rtCatalogOp, nCand)
	}
	loadOp := func(id string) *rtCatalogOp {
		v, ok := rtCatalog.Load(id)
		if !ok {
			return nil
		}
		op, _ := v.(*rtCatalogOp)
		if op == nil || len(op.Lines) == 0 {
			return nil
		}
		return op
	}
	ops[0] = loadOp(ambOperator.ID)
	for i, info := range moventisNapOperators {
		ops[1+i] = loadOp(info.ID)
	}
	ops[1+len(moventisNapOperators)] = loadOp(movVallesOperator.ID)
	ops[2+len(moventisNapOperators)] = loadOp(gencatBusOperator.ID)
	ops[3+len(moventisNapOperators)] = loadOp(atmUrbanOperator.ID)

	ambCatalogCacheMu.RLock()
	cached := ambCatalogCache
	ambCatalogCacheMu.RUnlock()
	if cached != nil && cached.key == key && catalogOpsEqual(cached.catalogOps, ops) {
		return cached
	}

	// Cache miss: compute without holding ambCatalogCacheMu so unrelated
	// pollers or concurrent readers are never blocked across spatial scans.
	skipLine := map[string]bool{}
	skipPts := map[string][][2]float64{}
	addSkipPts := func(norm string, pts [][2]float64) {
		if norm == "" {
			return
		}
		skipLine[norm] = true
		if len(pts) > 0 {
			skipPts[norm] = append(skipPts[norm], pts...)
		}
	}
	if movSnap != nil && movSnap.Static != nil {
		for _, id := range movSnap.Lines {
			l, ok := movSnap.Static.Lines[id]
			if !ok || l.Code == "" {
				continue
			}
			var pts [][2]float64
			for _, rt := range movSnap.Static.Routes[id] {
				if n := len(rt.Stops); n > 0 {
					pts = append(pts, [2]float64{rt.Stops[0].Lat, rt.Stops[0].Lon},
						[2]float64{rt.Stops[n/2].Lat, rt.Stops[n/2].Lon},
						[2]float64{rt.Stops[n-1].Lat, rt.Stops[n-1].Lon})
				}
			}
			addSkipPts(ambNormLine(l.Code), pts)
		}
	}
	if sp != nil {
		sp.mu.RLock()
		key.sagalesVer = sp.catalogVer
		key.sagalesByCodeLen = len(sp.byCode)
		key.sagalesLinesLen = len(sp.lines)
		for code, rids := range sp.byCode {
			if prec.isSuppressed(sagalesAgencyID, code) {
				continue
			}
			var pts [][2]float64
			for _, rid := range rids {
				if lm := sp.lines[rid]; lm != nil {
					for d := 0; d < 2; d++ {
						if dm := lm.Dirs[d]; dm != nil && len(dm.Stops) > 0 {
							n := len(dm.Stops)
							pts = append(pts, [2]float64{dm.Stops[0].Lat, dm.Stops[0].Lon},
								[2]float64{dm.Stops[n/2].Lat, dm.Stops[n/2].Lon},
								[2]float64{dm.Stops[n-1].Lat, dm.Stops[n-1].Lon})
						}
					}
				}
			}
			addSkipPts(ambNormLine(code), pts)
			for _, rid := range rids {
				if rid > 0 {
					addSkipPts(strconv.Itoa(rid), pts)
				}
			}
		}
		sp.mu.RUnlock()
	}

	candidates := ambBusCatalogCandidates()
	catalogs := make([]ambCatalogEntry, 0, len(candidates))
	for i, info := range candidates {
		if op := ops[i]; op != nil {
			catalogs = append(catalogs, ambCatalogEntry{
				info:     info,
				op:       op,
				routeIdx: cachedAmbRouteIndex(op),
			})
		}
	}

	keys := make([]string, 0, len(snap.ByLine))
	for k := range snap.ByLine {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	nearAny := func(lat, lon float64, pts [][2]float64) bool {
		for _, pt := range pts {
			if haversineKm(lat, lon, pt[0], pt[1]) <= 15.0 {
				return true
			}
		}
		return false
	}

	var precomputed []ambPrecomputedVeh
	latestObsByRoute := map[busRouteKey]time.Time{}
	for _, k := range keys {
		pts := skipPts[k]
		for _, v := range snap.ByLine[k] {
			if skipLine[k] && (len(pts) == 0 || nearAny(v.Lat, v.Lon, pts)) {
				continue
			}
			entry, route, matched := ambResolveCatalogMatch(v, catalogs, prec)
			info := ambOperator
			var op *rtCatalogOp
			if matched && entry != nil {
				info = entry.info
				op = entry.op
			}
			rec := precomputeAmbCatalogVeh(v, snap.At, info, op, route, matched)
			if rec.inCatalog && rec.agencyID != "" && rec.code != "" {
				rk := busRouteKey{agencyID: rec.agencyID, code: rec.code}
				if prev, ok := latestObsByRoute[rk]; !ok || rec.obsAt.After(prev) {
					latestObsByRoute[rk] = rec.obsAt
				}
			}
			precomputed = append(precomputed, rec)
		}
	}

	storedOps := make([]*rtCatalogOp, len(ops))
	copy(storedOps, ops)
	newEntry := &ambCatalogCacheEntry{
		key:              key,
		catalogOps:       storedOps,
		vehicles:         precomputed,
		latestObsByRoute: latestObsByRoute,
	}
	ambCatalogCacheMu.Lock()
	ambCatalogCache = newEntry
	ambCatalogCacheMu.Unlock()
	return newEntry
}

// ambCatalogVehicles returns all live GPS buses from AMB's feed (excluding
// Moventis-followed lines already emitted by movVehiclesWithAMB and Sagalés
// lines already emitted by sagalesAllVehicles), matched against every loaded
// bus catalog (AMB, Moventis Sarbus/Costa/Sarfa/TCC/Lleida, Generalitat
// interurban) and optionally filtered to box.
func ambCatalogVehicles(now time.Time, box *trainBox) []any {
	p := ambVehLive.Load()
	if p == nil {
		return nil
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return nil
	}
	precomputed := ambPrecomputedVehicles(snap)
	if len(precomputed) == 0 {
		return nil
	}
	liveTrips := ambLiveTripMap()
	var out []any
	for i := range precomputed {
		rec := &precomputed[i]
		if !box.has(rec.lat, rec.lon) {
			continue
		}
		if obj := rec.toJSON(now, liveTrips); obj != nil {
			out = append(out, obj)
		}
	}
	return out
}

// ambCatalogVehicleCounts counts fresh live GPS buses from AMB's catalog feed
// without resolving ambLiveTripMap() or allocating per-vehicle *Obj maps.
func ambCatalogVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	p := ambVehLive.Load()
	if p == nil {
		return feedVehicleCounts{}
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return feedVehicleCounts{}
	}
	precomputed := ambPrecomputedVehicles(snap)
	if len(precomputed) == 0 {
		return feedVehicleCounts{}
	}
	var c feedVehicleCounts
	for i := range precomputed {
		rec := &precomputed[i]
		if !box.has(rec.lat, rec.lon) {
			continue
		}
		if now.Sub(rec.obsAt) > ambVehMaxAge {
			continue
		}
		c.Total++
		c.LiveGps++
	}
	return c
}

// ambByLineLookup resolves live AMB feed vehicles for a line code, trying the
// normalized key plus L-prefix, leading-zero, and dot-stripped aliases so feeds
// sending "L0256", "010", or "e112" match catalog codes "256", "10", or "e11.2".
func ambByLineLookup(byLine map[string][]ambVeh, code string) []ambVeh {
	if len(byLine) == 0 {
		return nil
	}
	norm := ambNormLine(code)
	if norm == "" {
		return nil
	}
	if vs := byLine[norm]; len(vs) > 0 {
		return vs
	}
	// Strip dots (e.g. "E11.2" -> "E112").
	if nodot := strings.ReplaceAll(norm, ".", ""); nodot != norm {
		if vs := byLine[nodot]; len(vs) > 0 {
			return vs
		}
	}
	// Strip leading l and/or leading zeros (e.g. "l0256" -> "256", "010" -> "10").
	digits := strings.TrimPrefix(norm, "l")
	trimmed := strings.TrimLeft(digits, "0")
	if trimmed != "" && trimmed != norm {
		if vs := byLine[trimmed]; len(vs) > 0 {
			return vs
		}
	}
	// Also try l-prefixed / zero-padded variants when catalog code is bare digits.
	if trimmed != "" && trimmed == norm {
		if vs := byLine["l"+trimmed]; len(vs) > 0 {
			return vs
		}
		if len(trimmed) < 4 {
			padded := "l" + strings.Repeat("0", 4-len(trimmed)) + trimmed
			if vs := byLine[padded]; len(vs) > 0 {
				return vs
			}
		}
	}
	return nil
}

// ambLineBuses returns the live GPS buses for one AMB / Moventis NAP /
// Generalitat interurban line in the single-line view (/api/line/<agency>:<code>).
// When multiple operators share a line code (e.g. amb:A1 vs moventis_sarbus:A1),
// vehicles > 3 km from the opened line's route are excluded.
func ambLineBuses(agencyID, code, direction string, now time.Time) (buses []any, stale int) {
	buses = []any{}
	p := ambVehLive.Load()
	if p == nil {
		return buses, 0
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return buses, 0
	}
	info := ambOperator
	for _, o := range lineOperators() {
		if o.ID == agencyID {
			info = o
			break
		}
	}
	var op *rtCatalogOp
	var route rtRoute
	inCatalog := false
	if v, ok := rtCatalog.Load(agencyID); ok {
		op = v.(*rtCatalogOp)
		for _, r := range op.Lines {
			if strings.EqualFold(r.Code, code) {
				route = r
				inCatalog = true
				break
			}
		}
		if !inCatalog {
			if cands := cachedAmbRouteIndex(op)[ambNormLine(code)]; len(cands) > 0 {
				route = cands[0]
				inCatalog = true
			}
		}
	}
	var prof *rtLineProfile
	if op != nil && op.Profiles != nil {
		if inCatalog && route.Code != "" {
			prof = op.Profiles[route.Code]
		} else {
			prof = op.Profiles[code]
		}
	}
	followed := code
	if inCatalog && route.Code != "" {
		followed = route.Code
	}
	liveTrips := ambLiveTripMap()
	lookupKeys := []string{code}
	if inCatalog {
		if disp := route.sourceCode(); disp != "" && !strings.EqualFold(disp, code) {
			lookupKeys = append([]string{disp}, lookupKeys...)
		}
		for _, rid := range route.RouteIDs {
			if rid != "" {
				lookupKeys = append(lookupKeys, rid)
			}
		}
	}
	var vs []ambVeh
	seenVeh := map[string]bool{}
	for _, lk := range lookupKeys {
		for _, v := range ambByLineLookup(snap.ByLine, lk) {
			vk := v.VehID
			if vk == "" {
				vk = fmtCoordKey(v.Lat, v.Lon)
			}
			if seenVeh[vk] {
				continue
			}
			seenVeh[vk] = true
			vs = append(vs, v)
		}
	}
	if len(vs) == 0 {
		return buses, 0
	}
	for _, v := range vs {
		if prof != nil {
			if dist := ambProfileMinDistKm(prof, v.Lat, v.Lon); !math.IsInf(dist, 1) && dist > ambCatalogMaxDistKm {
				continue
			}
		}
		if a := busSpeedsLive.Load().aheadOf(agencyID, followed, v.VehID, now); a != nil && a.dir >= 0 && !onDirection(a.dir, direction) {
			continue
		}
		obsAt := v.ObservedAt
		if obsAt.IsZero() {
			obsAt = snap.At
		}
		if now.Sub(obsAt) > ambVehMaxAge {
			stale++
			continue
		}
		if obj := ambCatalogVehicleJSONWithTrips(v, snap.At, now, info, op, route, inCatalog, liveTrips); obj != nil {
			buses = append(buses, obj)
		}
	}
	return buses, stale
}
