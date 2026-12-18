package main

import (
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

// planJourney runs on the server's event loop (walking routes await).
func (r *TransitRouter) planJourney(w *World, origin, destination any, opt planOptions) (*Obj, error) {
	if !r.isBuilt {
		r.buildGraph()
	}
	orig, err := r.resolveStopCandidates(origin)
	if err != nil {
		return nil, err
	}
	dest, err := r.resolveStopCandidates(destination)
	if err != nil {
		return nil, err
	}
	if len(orig) == 0 || len(dest) == 0 {
		msg := "No hem trobat la parada de destinació."
		if len(orig) == 0 {
			msg = "No hem trobat la parada d'origen."
		}
		return O("success", false, "error", msg, "itineraries", []any{}), nil
	}
	oq, dq := "", ""
	if s, ok := origin.(string); ok {
		oq = jsLower(jsTrim(s))
	}
	if s, ok := destination.(string); ok {
		dq = jsLower(jsTrim(s))
	}
	if (oq != "" && oq == dq) || orig[0].id == dest[0].id {
		return O("success", true, "originStop", orig[0].obj, "destStop", dest[0].obj,
			"message", "L'origen i la destinació són la mateixa parada.", "itineraries", []any{}), nil
	}
	cacheKey := candidateCacheKey(orig, dest)
	var candidates []cachedCandidate
	if v, ok := r.candidateCache.Get(cacheKey); ok {
		candidates = v.([]cachedCandidate)
	} else {
		candidates = r.buildCandidates(orig, dest)
		r.candidateCache.Set(cacheKey, candidates)
		if r.candidateCache.Len() > 32 {
			r.candidateCache.DeleteOldest()
		}
	}
	origByID := make(map[string]*stopCand, len(orig))
	for _, o := range orig {
		if _, ok := origByID[o.id]; !ok {
			origByID[o.id] = o
		}
	}
	destByID := make(map[string]*stopCand, len(dest))
	for _, d := range dest {
		if _, ok := destByID[d.id]; !ok {
			destByID[d.id] = d
		}
	}
	var unique []*Obj
	for _, cand := range candidates {
		if strictEq(opt.preference, "direct_only") && cand.itin.Str("type") != "direct" {
			continue
		}
		o := origByID[cand.origID]
		d := destByID[cand.destID]
		w1, err := walkTo(o, cand.first, opt, origin)
		if err != nil {
			return nil, err
		}
		w2, err := walkFrom(d, cand.last, opt, destination)
		if err != nil {
			return nil, err
		}
		total := walkMins(w1) + cand.baseMins + walkMins(w2)
		c := cand.itin.Clone()
		legs := cand.itin.Arr("legs")
		nl := make([]any, len(legs))
		for i, l := range legs {
			nl[i] = l.(*Obj).Clone()
		}
		c.Set("legs", nl)
		c.Set("originStop", o.obj)
		c.Set("destStop", d.obj)
		c.Set("walkToFirstStop", w1)
		if tw, ok := cand.itin.Get("transferWalk").(*Obj); ok {
			c.Set("transferWalk", tw.Clone())
		} else {
			c.Set("transferWalk", nil)
		}
		c.Set("walkFromLastStop", w2)
		c.Set("totalDurationMinutes", total)
		c.Set("totalDurationMins", total)
		unique = append(unique, c)
	}
	itineraries, err := evaluateJourneys(w, unique, r.t, opt)
	if err != nil {
		return nil, err
	}
	for _, itin := range itineraries {
		r.enrichItineraryMetrics(itin, opt)
	}
	list := make([]any, len(itineraries))
	for i, x := range itineraries {
		list[i] = x
	}
	return O("success", true, "originStop", orig[0].obj, "destStop", dest[0].obj,
		"count", float64(len(itineraries)), "itineraries", list), nil
}

func (r *TransitRouter) buildCandidates(orig, dest []*stopCand) []cachedCandidate {
	numRoutes := len(r.routesGraph)
	origIdx := make([][]int, len(orig))
	for i, o := range orig {
		row := make([]int, numRoutes)
		for rIdx, route := range r.routesGraph {
			row[rIdx] = route.indexOf(o.id)
		}
		origIdx[i] = row
	}
	destIdx := make([][]int, len(dest))
	for i, d := range dest {
		row := make([]int, numRoutes)
		for rIdx, route := range r.routesGraph {
			row[rIdx] = route.indexOf(d.id)
		}
		destIdx[i] = row
	}

	var direct, transfer []cachedCandidate
	seenDirect := map[string]bool{}
	seenTransfer := map[string]bool{}
	for oIdx, o := range orig {
		oRow := origIdx[oIdx]
		for dIdx, d := range dest {
			if o.id == d.id {
				continue
			}
			dRow := destIdx[dIdx]
			for rIdx, route := range r.routesGraph {
				oi := oRow[rIdx]
				if oi == -1 {
					continue
				}
				di := dRow[rIdx]
				if di == -1 || di <= oi {
					continue
				}
				key := route.lineID + "_" + route.direction + "_" + o.id + "_" + d.id
				if seenDirect[key] {
					continue
				}
				seenDirect[key] = true
				inter := route.stops[oi : di+1]
				n := float64(di - oi)
				ride := math.Max(3, jsRound(n*1.8))
				direct = append(direct, cachedCandidate{
					itin: O(
						"type", "direct", "transfersCount", 0.0, "stopsCount", n, "stopCount", n,
						"rideMinutes", ride, "totalDurationMinutes", ride, "totalDurationMins", ride,
						"originStop", nil, "destStop", nil, "walkToFirstStop", nil, "walkFromLastStop", nil,
						"legs", []any{r.makeLeg(route, inter, ride)},
					),
					origID:   o.id,
					destID:   d.id,
					first:    inter[0],
					last:     inter[len(inter)-1],
					baseMins: ride,
				})
			}
		}
	}
	for oIdx, o := range orig {
		oRow := origIdx[oIdx]
		for dIdx, d := range dest {
			if o.id == d.id {
				continue
			}
			dRow := destIdx[dIdx]
			for r1Idx, r1 := range r.routesGraph {
				oi := oRow[r1Idx]
				if oi == -1 {
					continue
				}
				edgesByStop := r.transfers[r1Idx]
				for t1 := oi + 1; t1 < len(r1.stops); t1++ {
					ts := r1.stops[t1]
					for _, edge := range edgesByStop[t1] {
						di := dRow[edge.r2Idx]
						if di == -1 || di <= edge.s2Idx {
							continue
						}
						r2 := r.routesGraph[edge.r2Idx]
						s2 := r2.stops[edge.s2Idx]
						key := r1.lineID + "_" + r2.lineID + "_" + ts.id + "_" + s2.id + "_" + o.id + "_" + d.id
						if seenTransfer[key] {
							continue
						}
						seenTransfer[key] = true
						leg1 := r1.stops[oi : t1+1]
						leg2 := r2.stops[edge.s2Idx : di+1]
						n1, n2 := float64(t1-oi), float64(di-edge.s2Idx)
						ride1 := math.Max(2, jsRound(n1*1.8))
						ride2 := math.Max(2, jsRound(n2*1.8))
						l1last, l2first := leg1[len(leg1)-1], leg2[0]
						tw := O("from", gsLatLon(l1last), "to", gsLatLon(l2first), "fromStop", l1last.obj, "toStop", l2first.obj,
							"distanceMeters", jsRound(edge.dist), "walkingMinutes", math.Max(0, jsRound(edge.dist/80)))
						base := ride1 + 5 + ride2 + tw.Num("walkingMinutes")
						transfer = append(transfer, cachedCandidate{
							itin: O(
								"type", "transfer", "transfersCount", 1.0, "transferStop", ts.obj, "transferWalk", tw,
								"walkToFirstStop", nil, "walkFromLastStop", nil,
								"stopsCount", n1+n2, "stopCount", n1+n2, "rideMinutes", ride1+ride2,
								"transferWaitMinutes", 5.0, "totalDurationMinutes", base, "totalDurationMins", base,
								"originStop", nil, "destStop", nil,
								"legs", []any{r.makeLeg(r1, leg1, ride1), r.makeLeg(r2, leg2, ride2)},
							),
							origID:   o.id,
							destID:   d.id,
							first:    leg1[0],
							last:     leg2[len(leg2)-1],
							baseMins: base,
						})
					}
				}
			}
		}
	}
	m := newJSMap()
	for _, cand := range append(direct, transfer...) {
		m.Set(itinKey(cand.itin), cand)
	}
	out := make([]cachedCandidate, 0, m.Len())
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		out = append(out, v.(cachedCandidate))
	}
	return out
}

// ---------------------------------------------------------------- journeyTimeline

// requestedInstant is the departure instant asked for, or now.
func requestedInstant(depDate, depTime any, now float64) (float64, error) {
	if !truthy(depDate) && !truthy(depTime) {
		return now, nil
	}
	c := getDateComponents(int64(now))
	date := depDate
	if !truthy(date) {
		date = itoa(c.Year) + "-" + padStart(itoa(c.Month), 2, "0") + "-" + padStart(itoa(c.Day), 2, "0")
	}
	clock := depTime
	if !truthy(clock) {
		clock = padStart(itoa(c.Hour%24), 2, "0") + ":" + padStart(itoa(c.Minute), 2, "0")
	}
	if !reIsoDate.MatchString(jsString(date)) || !reClockHM.MatchString(jsString(clock)) {
		return 0, errors.New("Data o hora no vàlida")
	}
	ds, ok := date.(string)
	if !ok {
		return 0, errors.New("date.split is not a function")
	}
	cs, ok := clock.(string)
	if !ok {
		return 0, errors.New("clock.split is not a function")
	}
	dp := strings.Split(ds, "-")
	cp := strings.Split(cs, ":")
	y, m, d := int(stringToNumber(dp[0])), int(stringToNumber(dp[1])), int(stringToNumber(dp[2]))
	h, mi := int(stringToNumber(cp[0])), int(stringToNumber(cp[1]))
	candidate := float64(localTimeToUtcDate(y, m-1, d, h, mi, 0))
	matches := func(v float64) bool {
		k := getDateComponents(int64(v))
		return k.Year == y && k.Month == m && k.Day == d && k.Hour%24 == h && k.Minute == mi
	}
	if !matches(candidate) {
		return 0, errors.New("Data o hora inexistent a Europe/Madrid")
	}
	if matches(candidate - 3600000) {
		return candidate - 3600000, nil
	}
	return candidate, nil
}

type timelineDep struct {
	at          float64
	duration    float64
	dayType     string // "" for a live observation
	live        bool
	hasDuration bool
}

var planWeights = map[string][4]float64{
	"fastest":       {7, 2, 25, 0},
	"direct_only":   {7, 2, 25, 0},
	"least_walking": {5, 4, 60, 0.004},
}

const (
	plannerBoardConcurrency = 6
	plannerShortlistLimit   = 8
	plannerWalkConcurrency  = 3
)

// prefetchLiveBoards runs Stage 2: prefetches unique live SIRI departure boards
// with bounded concurrency, releasing the World lock via w.await(bwg.Wait).
func prefetchLiveBoards(w *World, trk *MataroTracker, filtered []walkCandidate, boards map[string]*Obj) {
	type boardReq struct {
		key, fromID, lineID, direction string
	}
	var boardReqs []boardReq
	seenBoards := map[string]bool{}
	for _, fc := range filtered {
		for _, lr := range fc.itin.Arr("legs") {
			leg := lr.(*Obj)
			lineID := leg.Str("lineId")
			direction := leg.Str("direction")
			fromID := leg.ObjAt("fromStop").Str("id")
			boardKey := lineID + "/" + direction + "/" + fromID
			if seenBoards[boardKey] {
				continue
			}
			seenBoards[boardKey] = true
			boardReqs = append(boardReqs, boardReq{
				key:       boardKey,
				fromID:    fromID,
				lineID:    lineID,
				direction: direction,
			})
		}
	}
	if len(boardReqs) == 0 {
		return
	}
	fetched := make([]*Obj, len(boardReqs))
	if w != nil {
		workers := min(len(boardReqs), plannerBoardConcurrency)
		nextIdx := 0
		var bwg sync.WaitGroup
		bwg.Add(workers)
		for range workers {
			w.spawn(func() {
				defer bwg.Done()
				for {
					if nextIdx >= len(boardReqs) {
						return
					}
					idx := nextIdx
					nextIdx++
					req := boardReqs[idx]
					fetched[idx] = safeStopDepartures(trk, req.fromID, req.lineID, req.direction)
				}
			})
		}
		w.await(bwg.Wait)
	} else {
		for i, req := range boardReqs {
			fetched[i] = safeStopDepartures(trk, req.fromID, req.lineID, req.direction)
		}
	}
	for i, req := range boardReqs {
		boards[req.key] = fetched[i]
	}
}

type timelineEvaluator struct {
	trk            *MataroTracker
	opt            planOptions
	activeAvisos   []any
	start          float64
	horizon        float64
	live           bool
	boards         map[string]*Obj
	scheduleBoards map[string][]timelineDep
	serviceDays    []DateComponents
	dayTypeByDate  map[string]string
	configs        map[string]*DirSchedule
	cancelMemo     map[string]*Obj
}

func (e *timelineEvaluator) cancellationsAt(lineID string, atMs float64) *Obj {
	minute := math.Floor(atMs/60000) * 60000
	key := lineID + "|" + numToString(minute)
	if v, ok := e.cancelMemo[key]; ok {
		return v
	}
	v := e.trk.getStopCancellations(lineID, e.activeAvisos, minute)
	e.cancelMemo[key] = v
	return v
}

func (e *timelineEvaluator) loadScheduledDepartures(schedKey, lineID, direction, fromID, toID string) []timelineDep {
	if scheduled, ok := e.scheduleBoards[schedKey]; ok {
		return scheduled
	}
	scheduled := []timelineDep{}
	for _, day := range e.serviceDays {
		dayType := e.dayTypeByDate[day.DateStr]
		sch := getDirectionSchedule(lineID, direction, dayType, "")
		fromIdx, toIdx := -1, -1
		if sch != nil {
			for idx, st := range sch.Stops {
				if fromIdx < 0 && st.ID == fromID {
					fromIdx = idx
				}
				if toIdx < 0 && st.ID == toID {
					toIdx = idx
				}
			}
		}
		if sch != nil && len(sch.Trips) > 0 && fromIdx >= 0 && toIdx > fromIdx {
			for _, trip := range sch.Trips {
				if fromIdx >= len(trip.S) || toIdx >= len(trip.S) {
					continue
				}
				fs, ts := trip.S[fromIdx], trip.S[toIdx]
				if math.IsNaN(fs) || math.IsNaN(ts) || ts < fs {
					continue
				}
				sd := dateUTC(day.Year, day.Month-1, day.Day+int(math.Floor(fs/86400)), 0, 0, 0)
				st := msUTC(sd)
				at := float64(localTimeToUtcDate(st.Year(), int(st.Month())-1, st.Day(),
					int(math.Floor(fs/3600))%24, int(math.Floor(math.Mod(fs, 3600)/60)), int(math.Mod(fs, 60))))
				scheduled = append(scheduled, timelineDep{at: at, dayType: dayType, duration: ts - fs, hasDuration: true})
			}
			continue
		}
		if sch == nil {
			continue
		}
		off, okOff := finiteOffset(sch.StopTravelSecMap, fromID)
		if !okOff {
			continue
		}
		for _, clk := range sch.Departures {
			secs := timeStringToSeconds(clk)
			sd := dateUTC(day.Year, day.Month-1, day.Day+int(math.Floor(secs/86400)), 0, 0, 0)
			st := msUTC(sd)
			base := float64(localTimeToUtcDate(st.Year(), int(st.Month())-1, st.Day(),
				int(math.Floor(secs/3600))%24, int(math.Floor(secs/60))%60, 0))
			scheduled = append(scheduled, timelineDep{at: base + off*1000, dayType: dayType})
		}
	}
	e.scheduleBoards[schedKey] = scheduled
	return scheduled
}

func (e *timelineEvaluator) evalTimeline(itin *Obj, walkMeters float64, origFallbacks []float64) bool {
	cursor := e.start + durationSecondsOf(objField(itin, "walkToFirstStop"))*1000
	feasible := true
	rideSeconds, waitSeconds := 0.0, 0.0
	legs := itin.Arr("legs")
	for index, lr := range legs {
		leg := lr.(*Obj)
		if index > 0 {
			cursor += durationSecondsOf(objField(itin, "transferWalk")) * 1000
		}
		ready := cursor + 60000
		if index > 0 {
			ready = cursor + 120000
		}
		lineID := leg.Str("lineId")
		direction := leg.Str("direction")
		fromID := leg.ObjAt("fromStop").Str("id")
		toID := leg.ObjAt("toStop").Str("id")
		boardKey := lineID + "/" + direction + "/" + fromID
		schedKey := boardKey + "/" + toID
		var deps []timelineDep
		configKey := lineID + "/" + direction
		cfg, ok := e.configs[configKey]
		if !ok {
			cfg = getDirectionSchedule(lineID, direction, "", "")
			e.configs[configKey] = cfg
		}
		if e.live && e.trk != nil {
			board := e.boards[boardKey]
			var list []any
			if board != nil {
				list, _ = board.Get("departures").([]any)
			}
			for _, dr := range list {
				dep, _ := dr.(*Obj)
				if dep == nil {
					continue
				}
				dd := dep.Get("direction")
				keep := isNullish(dd)
				if !keep {
					ds := jsString(dd)
					// String(cfg?.dirId): "undefined" when there is no config
					// or the field is absent (the Go struct holds "").
					dirID, pathID := "undefined", "undefined"
					if cfg != nil && cfg.DirID != "" {
						dirID = cfg.DirID
					}
					if cfg != nil && cfg.PathID != "" {
						pathID = cfg.PathID
					}
					keep = direction == ds || dirID == ds || pathID == ds
				}
				if !keep {
					continue
				}
				at := nan
				if ms, ok := parseDateJS(jsString(or(dep.Get("expectedIso"), dep.Get("aimedIso")))); ok {
					at = float64(ms)
				}
				deps = append(deps, timelineDep{at: at, live: truthy(dep.Get("isRealTime"))})
			}
		}
		scheduled := e.loadScheduledDepartures(schedKey, lineID, direction, fromID, toID)
		observed := deps
		deps = make([]timelineDep, len(observed), len(observed)+len(scheduled))
		copy(deps, observed)
		for _, dep := range scheduled {
			dup := false
			for _, o := range observed {
				if math.Abs(o.at-dep.at) < 60000 {
					dup = true
					break
				}
			}
			if !dup {
				deps = append(deps, dep)
			}
		}

		legDirKey := resolveDirectionKey(getLineSchedule(lineID, ""), direction)
		legDirStr := legDirKey
		if legDirStr == "" {
			legDirStr = "null"
		}
		legFallbackSec := fallbackRideSec(leg)
		if index < len(origFallbacks) {
			legFallbackSec = origFallbacks[index]
		}
		legDuration := func(dep timelineDep) float64 {
			dt := dep.dayType
			if dt == "" {
				dt = resolveDayType(int64(dep.at)).DayType
			}
			dc := getDirectionSchedule(lineID, direction, dt, "")
			var offs *Obj
			if dc != nil {
				offs = dc.StopTravelSecMap
			}
			fo, okF := finiteOffset(offs, fromID)
			to, okT := finiteOffset(offs, toID)
			if dep.hasDuration {
				return dep.duration
			}
			if okF && okT && to > fo {
				return to - fo
			}
			return legFallbackSec
		}
		cancelledAt := func(at float64, stopID string) bool {
			canc := e.cancellationsAt(lineID, at)
			if canc == nil {
				return false
			}
			list, _ := canc.Get("cancellations").([]any)
			for _, cr := range list {
				c, _ := cr.(*Obj)
				if c == nil {
					continue
				}
				dk := c.Get("dirKey")
				if jsString(c.Get("stopId")) == stopID && (isNullish(dk) || jsString(dk) == legDirStr) {
					return true
				}
			}
			return false
		}
		isCancelled := func(dep timelineDep) bool {
			if !(len(e.activeAvisos) > 0 && e.trk != nil) {
				return false
			}
			est := legDuration(dep)
			if cancelledAt(dep.at, fromID) {
				return true
			}
			return cancelledAt(dep.at+est*1000, toID)
		}
		cands := make([]timelineDep, 0, len(deps))
		for _, dep := range deps {
			if isFinite(dep.at) && dep.at >= ready && dep.at <= e.horizon {
				cands = append(cands, dep)
			}
		}
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].at < cands[j].at })
		var departure *timelineDep
		for i := range cands {
			if !isCancelled(cands[i]) {
				departure = &cands[i]
				break
			}
		}
		if departure == nil {
			feasible = false
			break
		}
		dt := departure.dayType
		if dt == "" {
			dt = resolveDayType(int64(departure.at)).DayType
		}
		dc := getDirectionSchedule(lineID, direction, dt, "")
		var offs *Obj
		var estimated []any
		if dc != nil {
			offs = dc.StopTravelSecMap
			estimated = dc.EstimatedStopIDs
		}
		fo, okF := finiteOffset(offs, fromID)
		to, okT := finiteOffset(offs, toID)
		touches := includesStrict(estimated, fromID) || includesStrict(estimated, toID)
		hasOffsets := okF && okT && to > fo
		exact := (departure.hasDuration || hasOffsets) && !touches
		var duration float64
		switch {
		case departure.hasDuration:
			duration = departure.duration
		case hasOffsets:
			duration = to - fo
		default:
			duration = legFallbackSec
		}
		wait := (departure.at - cursor) / 1000
		waitSeconds += wait
		rideSeconds += duration
		source := "heuristic"
		if exact {
			source = "timetable"
			if departure.live {
				source = "live"
			}
		}
		next := math.Ceil((departure.at - e.start) / 60000)
		leg.Set("boardAt", isoString(int64(departure.at)))
		leg.Set("alightAt", isoString(int64(departure.at+duration*1000)))
		leg.Set("departureTime", madridTime(int64(departure.at)).Format("15:04"))
		leg.Set("isRealTime", departure.live)
		leg.Set("timingSource", source)
		leg.Set("waitMinutes", math.Ceil(wait/60))
		leg.Set("nextDepartureMinutes", next)
		leg.Set("nextDepartureMins", next)
		leg.Set("durationMinutes", duration/60)
		leg.Set("durationMins", duration/60)
		leg.Set("travelTimeMins", duration/60)
		if index == 0 {
			itin.Set("initialWaitMinutes", leg.Get("waitMinutes"))
		} else {
			itin.Set("transferWaitMinutes", leg.Get("waitMinutes"))
		}
		cursor = departure.at + duration*1000
	}
	if !feasible {
		return false
	}
	cursor += durationSecondsOf(objField(itin, "walkFromLastStop")) * 1000
	if cursor > e.horizon {
		return false
	}
	walkSeconds := 0.0
	for _, f := range plannerWalkFields {
		walkSeconds += durationSecondsOf(objField(itin, f))
	}
	noticeList := collectItineraryNotices(legs, e.activeAvisos, e.trk, e.cancellationsAt)
	formatEvaluatedItinerary(itin, legs, noticeList, e.start, cursor, walkSeconds, walkMeters, rideSeconds, waitSeconds, e.live, e.opt)
	return true
}

func makeItineraryComparator(preference any) func(a, b *Obj) float64 {
	wt, ok := planWeights[jsString(preference)]
	if _, isStr := preference.(string); !ok || !isStr {
		wt = planWeights["fastest"]
	}
	score := func(it *Obj) float64 {
		transfers := math.Max(0, float64(len(it.Arr("legs"))-1))
		if v, ok := it.Get("transfersCount").(float64); ok && isFinite(v) {
			transfers = v
		}
		arr, _ := parseDateJS(it.Str("arrivalAt"))
		return float64(arr)/60000 + transfers*wt[0] +
			math.Min(wt[2], jsNumber(or(it.Get("walkingMinutes"), 0.0))*wt[1]) +
			jsNumber(or(it.Get("walkingDistanceMeters"), 0.0))*wt[3]
	}
	return func(a, b *Obj) float64 {
		if d := score(a) - score(b); d != 0 && !math.IsNaN(d) {
			return d
		}
		aa, _ := parseDateJS(a.Str("arrivalAt"))
		bb, _ := parseDateJS(b.Str("arrivalAt"))
		if d := float64(aa - bb); d != 0 {
			return d
		}
		return a.Num("walkingDistanceMeters") - b.Num("walkingDistanceMeters")
	}
}

// routeShortlistWalks runs Stage 4: routes unique walking legs for the top-K
// shortlist concurrently, releasing the World lock via w.await(runWalkBatch).
func routeShortlistWalks(w *World, shortlist []*Obj, speed float64, budget *walkBudget, opt planOptions) (map[string]*walkResult, error) {
	walkReqs := collectWalkRequests(shortlist)
	if len(walkReqs) == 0 {
		return nil, nil
	}
	routed := make([]*walkResult, len(walkReqs))
	routeErrs := make([]error, len(walkReqs))
	runWalkBatch := func() {
		workers := min(len(walkReqs), plannerWalkConcurrency)
		jobs := make(chan int, len(walkReqs))
		for i := range walkReqs {
			jobs <- i
		}
		close(jobs)
		var wwg sync.WaitGroup
		wwg.Add(workers)
		for range workers {
			go func() {
				defer wwg.Done()
				for idx := range jobs {
					if opt.ctx != nil && opt.ctx.Err() != nil {
						routeErrs[idx] = opt.ctx.Err()
						continue
					}
					req := walkReqs[idx]
					if recoverRun("Planner:walkRoute", func() {
						routed[idx], routeErrs[idx] = walkRouter.route(opt.ctx, req.from, req.to, speed, budget)
					}) {
						routeErrs[idx] = errRecoveredPanic
					}
				}
			}()
		}
		wwg.Wait()
	}
	if w != nil {
		w.await(runWalkBatch)
	} else {
		runWalkBatch()
	}
	routedByKey := make(map[string]*walkResult, len(walkReqs))
	for i, req := range walkReqs {
		if routeErrs[i] != nil {
			return nil, routeErrs[i]
		}
		routedByKey[req.key] = routed[i]
	}
	return routedByKey, nil
}

// refineWithRoutedWalks runs Stage 5: applies routed walks, re-checks maxWalk,
// and recomputes timelines for the shortlisted itineraries.
func refineWithRoutedWalks(
	shortlist []*Obj,
	routedByKey map[string]*walkResult,
	maxWalk float64,
	fallbacksByItin map[*Obj][]float64,
	eval *timelineEvaluator,
) []*Obj {
	refined := make([]*Obj, 0, len(shortlist))
	for _, itin := range shortlist {
		walkMeters := 0.0
		for _, field := range plannerWalkFields {
			wo := objField(itin, field)
			if wo == nil {
				continue
			}
			from, _ := wo.Get("from").([]float64)
			to, _ := wo.Get("to").([]float64)
			if len(from) < 2 || len(to) < 2 {
				if dm := jsNumber(wo.Get("distanceMeters")); isFinite(dm) && dm > 0 {
					walkMeters += dm
				}
				continue
			}
			if res, ok := routedByKey[walkLegKey(from, to)]; ok && res != nil {
				walkMeters += applyWalkResult(wo, res)
			} else if dm := jsNumber(wo.Get("distanceMeters")); isFinite(dm) && dm > 0 {
				walkMeters += dm
			}
		}
		if walkMeters > maxWalk {
			continue
		}
		if eval.evalTimeline(itin, walkMeters, fallbacksByItin[itin]) {
			refined = append(refined, itin)
		}
	}
	return refined
}

func evaluateJourneys(w *World, candidates []*Obj, trk *MataroTracker, opt planOptions) ([]*Obj, error) {
	var activeAvisos []any
	if l, ok := opt.avisos.([]any); ok {
		activeAvisos = l
	} else if trk != nil && trk.hasAvisos {
		activeAvisos = trk.avisosCache
	}
	now := float64(nowMs())
	start, err := requestedInstant(opt.departureDate, opt.departureTime, now)
	if err != nil {
		return nil, err
	}
	live := math.Abs(start-float64(nowMs())) < 1200000
	budget := &walkBudget{remaining: 12}
	speed := jsNumber(opt.walkingSpeed)
	if !truthyNum(speed) {
		speed = 80
	}
	maxWalk := jsNumber(opt.maxWalkingDist)
	if !truthyNum(maxWalk) {
		maxWalk = 2000
	}
	startDay := getDateComponents(int64(start))
	serviceDays := make([]DateComponents, 3)
	dayTypeByDate := map[string]string{}
	for i, off := range []int{-1, 0, 1} {
		ms := dateUTC(startDay.Year, startDay.Month-1, startDay.Day+off, 12, 0, 0)
		serviceDays[i] = getDateComponents(ms)
	}
	for _, day := range serviceDays {
		dayTypeByDate[day.DateStr] = resolveDayType(dateUTC(day.Year, day.Month-1, day.Day, 12, 0, 0)).DayType
	}

	// Stage 1: Apply straight-line heuristic walking estimates and filter by maxWalk.
	filtered, err := applyHeuristicWalks(candidates, speed, maxWalk)
	if err != nil {
		return nil, err
	}

	// Stage 2: Prefetch unique live SIRI departure boards with bounded concurrency.
	boards := map[string]*Obj{}
	if live && trk != nil && len(filtered) > 0 {
		prefetchLiveBoards(w, trk, filtered, boards)
	}

	eval := &timelineEvaluator{
		trk:            trk,
		opt:            opt,
		activeAvisos:   activeAvisos,
		start:          start,
		horizon:        start + 86400000,
		live:           live,
		boards:         boards,
		scheduleBoards: map[string][]timelineDep{},
		serviceDays:    serviceDays,
		dayTypeByDate:  dayTypeByDate,
		configs:        map[string]*DirSchedule{},
		cancelMemo:     map[string]*Obj{},
	}

	// Stage 3: Evaluate timelines with heuristic walks and rank candidates.
	var results []*Obj
	fallbacksByItin := make(map[*Obj][]float64, len(filtered))
	for _, fc := range filtered {
		if eval.evalTimeline(fc.itin, fc.walkMeters, fc.origLegFallbacks) {
			results = append(results, fc.itin)
			fallbacksByItin[fc.itin] = fc.origLegFallbacks
		}
	}
	cmp := makeItineraryComparator(opt.preference)
	sort.SliceStable(results, func(i, j int) bool { return cmp(results[i], results[j]) < 0 })

	// Stage 4: Prune to top-K shortlist and route unique walking legs concurrently.
	shortlist := shortlistCandidates(results, plannerShortlistLimit)
	if walkRouter.url != "" && len(shortlist) > 0 {
		routedByKey, err := routeShortlistWalks(w, shortlist, speed, budget, opt)
		if err != nil {
			return nil, err
		}
		if len(routedByKey) > 0 {
			// Stage 5: Apply routed walks, re-check maxWalk, recompute timelines, and re-sort.
			refined := refineWithRoutedWalks(shortlist, routedByKey, maxWalk, fallbacksByItin, eval)
			sort.SliceStable(refined, func(i, j int) bool { return cmp(refined[i], refined[j]) < 0 })
			return selectFinalItineraries(refined), nil
		}
	}

	return selectFinalItineraries(results), nil
}
