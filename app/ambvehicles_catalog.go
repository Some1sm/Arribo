package main

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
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
		disp := r.displayCode()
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
	if len(ambRouteIdxCache) > 32 {
		liveOps := map[*rtCatalogOp]bool{}
		rtCatalog.Range(func(_, v any) bool {
			if c, ok := v.(*rtCatalogOp); ok && c != nil {
				liveOps[c] = true
			}
			return true
		})
		for k := range ambRouteIdxCache {
			if !liveOps[k] {
				delete(ambRouteIdxCache, k)
			}
		}
	}
	ambRouteIdxCache[op] = idx
	ambRouteIdxMu.Unlock()
	return idx
}

func ambBusCatalogCandidates() []operatorInfo {
	candidates := make([]operatorInfo, 0, 2+len(moventisNapOperators))
	candidates = append(candidates, ambOperator)
	candidates = append(candidates, moventisNapOperators...)
	candidates = append(candidates, gencatBusOperator)
	return candidates
}

// ambResolveCatalogMatch finds the best catalog entry for an AMB GPS vehicle.
// When multiple operators or routes share a rider code (e.g. amb:A1 Aerobús vs
// moventis_sarbus:A1 Sabadell, or multiple gencat_bus e1 corridors), the route
// closest to (lat, lon) wins.
func ambResolveCatalogMatch(v ambVeh, catalogs []ambCatalogEntry) (entry *ambCatalogEntry, route rtRoute, matched bool) {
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
			var prof *rtLineProfile
			if c.op != nil && c.op.Profiles != nil {
				prof = c.op.Profiles[r.Code]
			}
			dist := ambProfileMinDistKm(prof, v.Lat, v.Lon)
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

const (
	ambKVCount            = 37
	ambKVStopName         = 21
	ambKVToStop           = 22
	ambKVPredictionAgeSec = 29
	ambKVAgeSec           = 30
	ambKVDelayMins        = 31
	ambKVDelayMinutes     = 32
	ambKVDelayStatus      = 33
	ambKVDelayBadgeText   = 34
)

// ambPrecomputedVeh holds snapshot-invariant catalog metadata and bearing for
// one non-skipped live AMB vehicle so repeated /api/moventis calls on the same
// snapshot only apply bbox filtering, freshness cutoff, ageSec, and live GTFS-RT
// delay/stop enrichment.
type ambPrecomputedVeh struct {
	lat        float64
	lon        float64
	obsAt      time.Time
	rawVehID   string
	agencyID   string
	code       string
	dest       string
	bearingVal float64
	inCatalog  bool
	attr       string
	op         *rtCatalogOp
	baseKVs    [ambKVCount]objKV
}

func precomputeAmbCatalogVeh(v ambVeh, snapAt time.Time, info operatorInfo, op *rtCatalogOp, route rtRoute, inCatalog bool) ambPrecomputedVeh {
	obsAt := v.ObservedAt
	if obsAt.IsZero() {
		obsAt = snapAt
	}

	agencyID := info.ID
	agencyName := info.Name
	if agencyID == "" {
		agencyID = ambAgencyID
		agencyName = ambOperator.Name
	}
	routeKey := strings.TrimSpace(v.Line)
	dispCode := routeKey
	lineName := ""
	color := "#007a5a"
	textColor := "#ffffff"
	if inCatalog {
		if route.Code != "" {
			routeKey = route.Code
			dispCode = route.displayCode()
		}
		lineName = route.Name
		if route.Color != "" {
			color = route.Color
		}
		if route.TextColor != "" {
			textColor = route.TextColor
		}
	}

	dirStr := ambDirToGTFS(v.Dir)
	dest := ""
	bearingVal := 0.0
	if op != nil && op.Profiles != nil {
		if prof := op.Profiles[routeKey]; prof != nil {
			var sel *rtLineDirection
			for i := range prof.Directions {
				d := &prof.Directions[i]
				if dirStr != "" && strconv.Itoa(d.DirectionID) == dirStr {
					sel = d
					break
				}
			}
			if sel == nil && len(prof.Directions) > 0 {
				sel = &prof.Directions[0]
			}
			if sel != nil {
				dest = sel.Headsign
				bearingVal = ambBearingNearProfile(sel, v.Lat, v.Lon)
			}
		}
	}

	vehID := v.VehID
	if vehID == "" {
		vehID = fmtCoordKey(v.Lat, v.Lon)
	}
	var lineRef any
	if inCatalog {
		lineRef = agencyID + ":" + routeKey
	}
	attr := trainAttribution[agencyID]
	if attr == "" {
		attr = ambAttribution
	}

	roundLat := jsRound(v.Lat*1e6) / 1e6
	roundLon := jsRound(v.Lon*1e6) / 1e6
	dirVal := strOrNil(dirStr)
	rec := ambPrecomputedVeh{
		lat:        v.Lat,
		lon:        v.Lon,
		obsAt:      obsAt,
		rawVehID:   v.VehID,
		agencyID:   agencyID,
		code:       routeKey,
		dest:       dest,
		bearingVal: bearingVal,
		inCatalog:  inCatalog,
		attr:       attr,
		op:         op,
		baseKVs: [ambKVCount]objKV{
			{k: "id", v: "AMB_BUS_" + agencyID + "_" + routeKey + "_" + vehID},
			{k: "agencyId", v: agencyID},
			{k: "agency", v: agencyName},
			{k: "mode", v: "bus"},
			{k: "vehicleId", v: vehID},
			{k: "vehicleRef", v: vehID},
			{k: "label", v: dispCode + "-" + vehID},
			{k: "lineId", v: agencyID + ":" + routeKey},
			{k: "lineCode", v: dispCode},
			{k: "lineRef", v: lineRef},
			{k: "lineName", v: strOrNil(lineName)},
			{k: "color", v: color},
			{k: "textColor", v: textColor},
			{k: "direction", v: dirVal},
			{k: "directionId", v: dirVal},
			{k: "destination", v: strOrNil(dest)},
			{k: "lat", v: roundLat},
			{k: "lon", v: roundLon},
			{k: "latitude", v: roundLat},
			{k: "longitude", v: roundLon},
			{k: "bearing", v: jsRound(bearingVal)},
			{k: "stopName", v: nil},
			{k: "toStop", v: nil},
			{k: "currentStatus", v: "IN_TRANSIT_TO"},
			{k: "isEstimated", v: false},
			{k: "isRealTime", v: true},
			{k: "isTheoretical", v: false},
			{k: "isGhostVehicle", v: false},
			{k: "positionSource", v: "operator_gps"},
			{k: "predictionAgeSec", v: 0.0},
			{k: "ageSec", v: 0.0},
			{k: "delayMins", v: nil},
			{k: "delayMinutes", v: nil},
			{k: "delayStatus", v: "unknown"},
			{k: "delayBadgeText", v: nil},
			{k: "stale", v: false},
			{k: "attribution", v: attr},
		},
	}
	return rec
}

type ambVehTripLive struct {
	delayMins float64
	hasDelay  bool
	stopID    string
}

var (
	ambVehLiveJoinMu   sync.RWMutex
	ambVehLiveJoinSnap *rtSnapshot
	ambVehLiveJoinMap  map[string]ambVehTripLive
)

// ambLiveTripMap resolves the active AMB GTFS-RT trip-to-vehicle map once per
// request so callers do not scan liveLineFeeds() inside per-vehicle loops.
func ambLiveTripMap() map[string]ambVehTripLive {
	var snap *rtSnapshot
	for _, f := range liveLineFeeds() {
		if f.info.ID == ambAgencyID {
			snap = f.snap
			break
		}
	}
	if snap == nil || len(snap.TripVehicles) == 0 {
		return nil
	}
	ambVehLiveJoinMu.RLock()
	if ambVehLiveJoinSnap == snap && ambVehLiveJoinMap != nil {
		m := ambVehLiveJoinMap
		ambVehLiveJoinMu.RUnlock()
		return m
	}
	ambVehLiveJoinMu.RUnlock()

	m := make(map[string]ambVehTripLive, len(snap.TripVehicles))
	for tripID, vLabel := range snap.TripVehicles {
		if vLabel == "" {
			continue
		}
		var info ambVehTripLive
		if dSec, ok := snap.TripDelays[tripID]; ok && int(dSec) >= railMinDelaySec && int(dSec) <= railMaxDelaySec {
			info.delayMins = math.Round(float64(dSec) / 60.0)
			info.hasDelay = true
		}
		if stops := snap.TripStops[tripID]; len(stops) > 0 {
			info.stopID = stops[0]
		}
		if info.hasDelay || info.stopID != "" {
			m[vLabel] = info
		}
	}
	ambVehLiveJoinMu.Lock()
	ambVehLiveJoinSnap = snap
	ambVehLiveJoinMap = m
	ambVehLiveJoinMu.Unlock()
	return m
}

type ambCatalogCacheKey struct {
	snap             *ambVehSnapshot
	movSnap          *movSnapshot
	sagalesPtr       *sagalesPoller
	sagalesVer       uint64
	sagalesByCodeLen int
	sagalesLinesLen  int
}

type ambCatalogCacheEntry struct {
	key        ambCatalogCacheKey
	catalogOps []*rtCatalogOp
	vehicles   []ambPrecomputedVeh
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

	key := ambCatalogCacheKey{
		snap:             snap,
		movSnap:          movSnap,
		sagalesPtr:       sp,
		sagalesVer:       sagVer,
		sagalesByCodeLen: sagByCodeLen,
		sagalesLinesLen:  sagLinesLen,
	}

	// Collect current loaded *rtCatalogOp pointers in candidate priority order
	// using a stack buffer so cache hits perform zero heap allocations.
	var opsBuf [16]*rtCatalogOp
	nCand := 2 + len(moventisNapOperators)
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
	ops[1+len(moventisNapOperators)] = loadOp(gencatBusOperator.ID)

	ambCatalogCacheMu.RLock()
	cached := ambCatalogCache
	ambCatalogCacheMu.RUnlock()
	if cached != nil && cached.key == key && catalogOpsEqual(cached.catalogOps, ops) {
		return cached.vehicles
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
	for _, k := range keys {
		pts := skipPts[k]
		for _, v := range snap.ByLine[k] {
			if skipLine[k] && (len(pts) == 0 || nearAny(v.Lat, v.Lon, pts)) {
				continue
			}
			entry, route, matched := ambResolveCatalogMatch(v, catalogs)
			info := ambOperator
			var op *rtCatalogOp
			if matched && entry != nil {
				info = entry.info
				op = entry.op
			}
			precomputed = append(precomputed, precomputeAmbCatalogVeh(v, snap.At, info, op, route, matched))
		}
	}

	storedOps := make([]*rtCatalogOp, len(ops))
	copy(storedOps, ops)
	newEntry := &ambCatalogCacheEntry{
		key:        key,
		catalogOps: storedOps,
		vehicles:   precomputed,
	}
	ambCatalogCacheMu.Lock()
	ambCatalogCache = newEntry
	ambCatalogCacheMu.Unlock()
	return precomputed
}
