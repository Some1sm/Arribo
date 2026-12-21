package main

import (
	"math"
	"sort"
	"strings"
)

// evaluateJourneysArriveBy evaluates Mataró bus journey candidates backwards
// from a target arrival instant in Europe/Madrid, returning itineraries that
// arrive at or before the target arrival time, sorted by latest valid departure.
func evaluateJourneysArriveBy(w *World, candidates []*Obj, trk *MataroTracker, opt planOptions) ([]*Obj, error) {
	var activeAvisos []any
	if l, ok := opt.avisos.([]any); ok {
		activeAvisos = l
	} else if trk != nil && trk.hasAvisos {
		activeAvisos = trk.avisosCache
	}
	memo := map[string]*Obj{}
	cancellationsAt := func(lineID string, atMs float64) *Obj {
		minute := math.Floor(atMs/60000) * 60000
		key := lineID + "|" + numToString(minute)
		if v, ok := memo[key]; ok {
			return v
		}
		v := trk.getStopCancellations(lineID, activeAvisos, minute)
		memo[key] = v
		return v
	}

	now := float64(nowMs())
	arrDate := or(opt.arrivalDate, opt.departureDate)
	arrTime := or(opt.arrivalTime, opt.departureTime)
	targetArrival, err := requestedInstant(arrDate, arrTime, now)
	if err != nil {
		return nil, err
	}
	earliestWindow := targetArrival - 6*3600000
	live := math.Abs(targetArrival-now) < 3*3600000
	boards := map[string]*Obj{}
	speed := jsNumber(opt.walkingSpeed)
	if !truthyNum(speed) {
		speed = 80
	}
	maxWalk := jsNumber(opt.maxWalkingDist)
	if !truthyNum(maxWalk) {
		maxWalk = 2000
	}

	targetDay := getDateComponents(int64(targetArrival))
	serviceDays := make([]DateComponents, 3)
	dayTypeByDate := map[string]string{}
	seasonByDate := map[string]string{}
	for i, off := range []int{-1, 0, 1} {
		ms := dateUTC(targetDay.Year, targetDay.Month-1, targetDay.Day+off, 12, 0, 0)
		serviceDays[i] = getDateComponents(ms)
	}
	for _, day := range serviceDays {
		midday := dateUTC(day.Year, day.Month-1, day.Day, 12, 0, 0)
		dayTypeByDate[day.DateStr] = resolveDayType(midday).DayType
		seasonByDate[day.DateStr] = resolveSeason(midday).Season
	}
	targetSeason := seasonByDate[targetDay.DateStr]
	configs := map[string]*DirSchedule{}
	scheduleBoards := map[string][]timelineDep{}
	walkFields := []string{"walkToFirstStop", "transferWalk", "walkFromLastStop"}

	type walkCandidate struct {
		itin             *Obj
		walkMeters       float64
		origLegFallbacks []float64
	}
	filtered := make([]walkCandidate, 0, len(candidates))
	for _, itin := range candidates {
		walkMeters := 0.0
		for _, field := range walkFields {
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
			res, werr := approximateWalk(from, to, speed)
			if werr != nil {
				return nil, werr
			}
			walkMeters += applyWalkResult(wo, res)
		}
		if walkMeters > maxWalk {
			continue
		}
		legs := itin.Arr("legs")
		origFallbacks := make([]float64, len(legs))
		for i, lr := range legs {
			origFallbacks[i] = fallbackRideSec(lr.(*Obj))
		}
		filtered = append(filtered, walkCandidate{itin: itin, walkMeters: walkMeters, origLegFallbacks: origFallbacks})
	}

	if live && trk != nil && len(filtered) > 0 {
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
				boards[boardKey] = safeStopDepartures(trk, fromID, lineID, direction)
			}
		}
	}

	buildDeps := func(leg *Obj, origFallback float64) ([]timelineDep, func(timelineDep) (float64, bool)) {
		lineID := leg.Str("lineId")
		direction := leg.Str("direction")
		fromID := leg.ObjAt("fromStop").Str("id")
		toID := leg.ObjAt("toStop").Str("id")
		boardKey := lineID + "/" + direction + "/" + fromID
		schedKey := boardKey + "/" + toID
		configKey := lineID + "/" + direction
		cfg, ok := configs[configKey]
		if !ok {
			cfg = getDirectionSchedule(lineID, direction, "", targetSeason)
			configs[configKey] = cfg
		}
		var observed []timelineDep
		if live && trk != nil {
			if board := boards[boardKey]; board != nil {
				list, _ := board.Get("departures").([]any)
				for _, dr := range list {
					dep, _ := dr.(*Obj)
					if dep == nil {
						continue
					}
					dd := dep.Get("direction")
					keep := isNullish(dd)
					if !keep {
						ds := jsString(dd)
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
					var aimedAt float64
					var hasAimed bool
					if aimedRaw := dep.Get("aimedIso"); !isNullish(aimedRaw) {
						aimedStr := strings.TrimSpace(jsString(aimedRaw))
						if aimedStr != "" && !strings.HasPrefix(aimedStr, "0001-") && !strings.HasPrefix(aimedStr, "1970-") {
							if ms, ok := parseDateJS(aimedStr); ok {
								aimedAt = float64(ms)
								hasAimed = true
							}
						}
					}
					observed = append(observed, timelineDep{at: at, aimedAt: aimedAt, hasAimed: hasAimed, live: truthy(dep.Get("isRealTime"))})
				}
			}
		}
		scheduled, ok := scheduleBoards[schedKey]
		if !ok {
			scheduled = []timelineDep{}
			for _, day := range serviceDays {
				dayType := dayTypeByDate[day.DateStr]
				season := seasonByDate[day.DateStr]
				sch := getDirectionScheduleOn(lineID, direction, dayType, season, localTimeToUtcDate(day.Year, day.Month-1, day.Day, 12, 0, 0))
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
						at, okTime := resolveScheduledLocalTime(st.Year(), int(st.Month()), st.Day(),
							int(math.Floor(fs/3600))%24, int(math.Floor(math.Mod(fs, 3600)/60)), int(math.Mod(fs, 60)))
						if !okTime {
							continue
						}
						scheduled = append(scheduled, timelineDep{at: at, dayType: dayType, season: season, duration: ts - fs, hasDuration: true})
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
					base, okTime := resolveScheduledLocalTime(st.Year(), int(st.Month()), st.Day(),
						int(math.Floor(secs/3600))%24, int(math.Floor(secs/60))%60, 0)
					if !okTime {
						continue
					}
					scheduled = append(scheduled, timelineDep{at: base + off*1000, dayType: dayType, season: season})
				}
			}
			scheduleBoards[schedKey] = scheduled
		}
		deps := make([]timelineDep, len(observed), len(observed)+len(scheduled))
		copy(deps, observed)
		for _, dep := range scheduled {
			dup := false
			for _, o := range observed {
				ref := o.at
				if o.hasAimed {
					ref = o.aimedAt
				}
				if math.Abs(ref-dep.at) < 60000 {
					dup = true
					break
				}
			}
			if !dup {
				deps = append(deps, dep)
			}
		}

		legDur := func(dep timelineDep) (float64, bool) {
			dt := dep.dayType
			if dt == "" {
				dt = resolveDayType(int64(dep.at)).DayType
			}
			sn := dep.season
			if sn == "" {
				sn = resolveSeason(int64(dep.at)).Season
			}
			dc := getDirectionSchedule(lineID, direction, dt, sn)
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
			exact := (dep.hasDuration || hasOffsets) && !touches
			switch {
			case dep.hasDuration:
				return dep.duration, exact
			case hasOffsets:
				return to - fo, exact
			default:
				return origFallback, exact
			}
		}
		return deps, legDur
	}

	isCancelledLeg := func(leg *Obj, dep timelineDep, durSec float64) bool {
		if !(len(activeAvisos) > 0 && trk != nil) {
			return false
		}
		lineID := leg.Str("lineId")
		direction := leg.Str("direction")
		fromID := leg.ObjAt("fromStop").Str("id")
		toID := leg.ObjAt("toStop").Str("id")
		legDirStr := resolveDirectionKey(getLineSchedule(lineID, targetSeason), direction)
		if legDirStr == "" {
			legDirStr = "null"
		}
		check := func(at float64, stopID string) bool {
			canc := cancellationsAt(lineID, at)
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
		return check(dep.at, fromID) || check(dep.at+durSec*1000, toID)
	}

	type chosenLeg struct {
		dep   timelineDep
		dur   float64
		exact bool
	}

	var results []*Obj
	for _, fc := range filtered {
		itin := fc.itin
		legs := itin.Arr("legs")
		if len(legs) == 0 {
			continue
		}
		walkToSec := durationSecondsOf(objField(itin, "walkToFirstStop"))
		walkTransSec := durationSecondsOf(objField(itin, "transferWalk"))
		walkFromSec := durationSecondsOf(objField(itin, "walkFromLastStop"))
		latestLastAlight := targetArrival - walkFromSec*1000

		chosen := make([]chosenLeg, len(legs))
		ok := false

		if len(legs) == 1 {
			leg := legs[0].(*Obj)
			deps, legDur := buildDeps(leg, fc.origLegFallbacks[0])
			var best *chosenLeg
			for _, dep := range deps {
				if !isFinite(dep.at) || dep.at < earliestWindow || dep.at > latestLastAlight {
					continue
				}
				dur, exact := legDur(dep)
				if dep.at+dur*1000 > latestLastAlight {
					continue
				}
				if isCancelledLeg(leg, dep, dur) {
					continue
				}
				if best == nil || dep.at > best.dep.at {
					c := chosenLeg{dep: dep, dur: dur, exact: exact}
					best = &c
				}
			}
			if best != nil {
				chosen[0] = *best
				ok = true
			}
		} else if len(legs) == 2 {
			leg1 := legs[0].(*Obj)
			leg2 := legs[1].(*Obj)
			deps1, dur1Fn := buildDeps(leg1, fc.origLegFallbacks[0])
			deps2, dur2Fn := buildDeps(leg2, fc.origLegFallbacks[1])
			var cand2 []chosenLeg
			for _, dep := range deps2 {
				if !isFinite(dep.at) || dep.at < earliestWindow || dep.at > latestLastAlight {
					continue
				}
				dur, exact := dur2Fn(dep)
				if dep.at+dur*1000 > latestLastAlight {
					continue
				}
				if isCancelledLeg(leg2, dep, dur) {
					continue
				}
				cand2 = append(cand2, chosenLeg{dep: dep, dur: dur, exact: exact})
			}
			sort.SliceStable(cand2, func(i, j int) bool { return cand2[i].dep.at > cand2[j].dep.at })
			limit := len(cand2)
			if limit > 8 {
				limit = 8
			}
			var best1, best2 *chosenLeg
			for _, c2 := range cand2[:limit] {
				latestLeg1Alight := c2.dep.at - walkTransSec*1000 - 120000
				for _, dep := range deps1 {
					if !isFinite(dep.at) || dep.at < earliestWindow || dep.at > latestLeg1Alight {
						continue
					}
					dur, exact := dur1Fn(dep)
					if dep.at+dur*1000 > latestLeg1Alight {
						continue
					}
					if isCancelledLeg(leg1, dep, dur) {
						continue
					}
					if best1 == nil || dep.at > best1.dep.at {
						b1 := chosenLeg{dep: dep, dur: dur, exact: exact}
						b2 := c2
						best1, best2 = &b1, &b2
					}
				}
				if best1 != nil {
					break
				}
			}
			if best1 != nil && best2 != nil {
				chosen[0], chosen[1] = *best1, *best2
				ok = true
			}
		}
		if !ok {
			continue
		}

		departStart := chosen[0].dep.at - walkToSec*1000 - 60000
		lastIdx := len(chosen) - 1
		arrivalAt := chosen[lastIdx].dep.at + chosen[lastIdx].dur*1000 + walkFromSec*1000
		if arrivalAt > targetArrival {
			continue
		}
		rideSec, waitSec := 0.0, 0.0
		cursor := departStart + walkToSec*1000
		ids := make([]string, len(legs))
		anyHeuristic, anyLive := false, false
		for i, lr := range legs {
			leg := lr.(*Obj)
			ch := chosen[i]
			if i > 0 {
				cursor += walkTransSec * 1000
			}
			wait := math.Max(0, (ch.dep.at-cursor)/1000)
			waitSec += wait
			rideSec += ch.dur
			source := "heuristic"
			if ch.exact {
				source = "timetable"
				if ch.dep.live {
					source = "live"
				}
			}
			if source == "heuristic" {
				anyHeuristic = true
			}
			if ch.dep.live {
				anyLive = true
			}
			next := math.Ceil((ch.dep.at - departStart) / 60000)
			leg.Set("boardAt", isoString(int64(ch.dep.at)))
			leg.Set("alightAt", isoString(int64(ch.dep.at+ch.dur*1000)))
			leg.Set("departureTime", madridTime(int64(ch.dep.at)).Format("15:04"))
			if ch.dep.hasAimed {
				leg.Set("scheduledDepartureTime", madridTime(int64(ch.dep.aimedAt)).Format("15:04"))
				leg.Set("delayMinutes", math.Round((ch.dep.at-ch.dep.aimedAt)/60000))
			} else {
				leg.Set("scheduledDepartureTime", madridTime(int64(ch.dep.at)).Format("15:04"))
				leg.Set("delayMinutes", 0.0)
			}
			leg.Set("isRealTime", ch.dep.live)
			leg.Set("timingSource", source)
			leg.Set("waitMinutes", math.Ceil(wait/60))
			leg.Set("nextDepartureMinutes", next)
			leg.Set("nextDepartureMins", next)
			leg.Set("durationMinutes", ch.dur/60)
			leg.Set("durationMins", ch.dur/60)
			leg.Set("travelTimeMins", ch.dur/60)
			if i == 0 {
				itin.Set("initialWaitMinutes", leg.Get("waitMinutes"))
			} else {
				itin.Set("transferWaitMinutes", leg.Get("waitMinutes"))
			}
			ids[i] = leg.Str("lineId") + ":" + leg.Str("direction") + ":" + leg.ObjAt("fromStop").Str("id") + ":" + leg.ObjAt("toStop").Str("id")
			cursor = ch.dep.at + ch.dur*1000
		}
		walkSeconds := walkToSec + walkTransSec + walkFromSec
		source := "timetable"
		if anyHeuristic {
			source = "heuristic"
		} else if anyLive {
			source = "live"
		}
		first := legs[0].(*Obj)
		total := math.Ceil((arrivalAt - departStart) / 60000)
		itin.Set("id", strings.Join(ids, "|"))
		itin.Set("timeMode", "arrive_by")
		itin.Set("requestedDepartureAt", isoString(int64(departStart)))
		itin.Set("requestedArrivalAt", isoString(int64(targetArrival)))
		itin.Set("arrivalAt", isoString(int64(arrivalAt)))
		itin.Set("notices", []any{})
		itin.Set("timesBasis", "published_trip")
		itin.Set("totalDurationMinutes", total)
		itin.Set("totalDurationMins", total)
		itin.Set("walkingMinutes", math.Ceil(walkSeconds/60))
		itin.Set("walkingDistanceMeters", fc.walkMeters)
		itin.Set("rideMinutes", rideSec/60)
		itin.Set("waitMinutes", math.Ceil(waitSec/60))
		itin.Set("departureTime", first.Get("departureTime"))
		itin.Set("nextDepartureMinutes", first.Get("nextDepartureMinutes"))
		itin.Set("nextDepartureMins", first.Get("nextDepartureMinutes"))
		itin.Set("isRealTime", first.Get("isRealTime"))
		itin.Set("isFutureSchedule", !live)
		itin.Set("plannedDepartureTime", or(arrTime, nil))
		itin.Set("plannedDepartureDate", or(arrDate, nil))
		itin.Set("timingSource", source)
		results = append(results, itin)
	}

	leastWalk := strictEq(opt.preference, "least_walking")
	sort.SliceStable(results, func(i, j int) bool {
		if leastWalk {
			wi := results[i].Num("walkingDistanceMeters")
			wj := results[j].Num("walkingDistanceMeters")
			if wi != wj {
				return wi < wj
			}
		}
		di, _ := parseDateJS(results[i].Str("requestedDepartureAt"))
		dj, _ := parseDateJS(results[j].Str("requestedDepartureAt"))
		if di != dj {
			return di > dj // Latest valid departure first
		}
		return results[i].Num("totalDurationMinutes") < results[j].Num("totalDurationMinutes")
	})
	return selectFinalItineraries(results), nil
}
