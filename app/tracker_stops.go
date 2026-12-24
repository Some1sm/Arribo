package main

// Port of mataroTracker.js lines 2683-3934: position-based arrival estimates,
// stop departure boards, the per-stop ETA view and the congestion heatmap.

import (
	"log"
	"math"
	"regexp"
	"sort"
	"strings"
)

var (
	reDestSuffixTrail = jsRe(`\s*-\s*\d+\s*$`)
	reDestSuffix      = jsRe(`\s*-\s*\d+$`)
	reSentitPrefix    = jsRe(`^sentit\s+`)
	reOriginNameSplit = regexp.MustCompile(`[\-\(,]`)
	reKeywordSplit    = jsRe(`[\s\-–\(\)/]+`)
)

func stripSecStr(s string) string { return reStripSeconds.ReplaceAllString(s, "$1") }

func formattedMinutes(m float64) string {
	switch m {
	case 0:
		return "Imminent"
	case 1:
		return "1 min"
	}
	return numToString(m) + " min"
}

func (t *MataroTracker) stopIndexIn(route *Obj, sID string) int {
	for i, s := range objList(route.Get("stops")) {
		if jsString(s.Get("id")) == sID {
			return i
		}
	}
	return -1
}

// findRoutesServingStop lists the route variants that visit a stop.
func (t *MataroTracker) findRoutesServingStop(stopID, lineID any) []*Obj {
	sID := t.normalizeStopId(stopID)
	clean := ""
	if truthy(lineID) {
		clean = t.normalizeLineId(lineID)
	}
	var results []*Obj
	lines := []string{clean}
	if clean == "" {
		lines = t.routesData.Keys()
	}
	nameOf := func(lID string) string {
		if li := t.lineInfo(lID); li != nil {
			return jsTrim(jsString(li.Get("name")))
		}
		return "Línia " + lID
	}
	for _, lID := range lines {
		for _, r := range t.routes(lID) {
			if t.stopIndexIn(r, sID) >= 0 {
				c := r.Clone()
				c.Set("id_linea", lID)
				c.Set("lineName", nameOf(lID))
				results = append(results, c)
			}
		}
	}
	if len(results) == 0 && clean != "" && t.routesData.Has(clean) && truthy(t.routesData.Get(clean)) {
		if rs := t.routes(clean); len(rs) > 0 && rs[0] != nil {
			c := rs[0].Clone()
			c.Set("id_linea", clean)
			c.Set("lineName", nameOf(clean))
			results = append(results, c)
		}
	}
	return results
}

// getStopDepartures builds a stop's board: live SIRI, position estimates,
// terminal regulation and the day's timetable. nil where the source rejects.
func (t *MataroTracker) getStopDepartures(stopID, lineID, direction any, opts *Obj) *Obj {
	d, kept := t.stopDepartures(stopID, lineID, direction, opts)
	if kept {
		return deepClone(d).(*Obj)
	}
	return d
}

// stopDepartures is getStopDepartures without the copy: when kept is true the
// board is the remembered one, only to be read.
func (t *MataroTracker) stopDepartures(stopID, lineID, direction any, opts *Obj) (board *Obj, kept bool) {
	direction, opts, _ = directionAsOptions(direction, opts)
	if opts == nil {
		opts = O()
	}
	if isUndef(lineID) {
		lineID = ""
	}
	sID := t.normalizeStopId(stopID)
	cleanLineID := ""
	if truthy(lineID) {
		cleanLineID = t.normalizeLineId(lineID)
	}
	dirKeyArg := jsString(or(direction, "0"))
	limitKey := jsString(or(opts.Get("limit"), 10.0))
	dateKey := ""
	if truthy(opts.Get("targetDate")) || truthy(opts.Get("dateObj")) {
		dateKey = dateKeyOf(or(opts.Get("targetDate"), opts.Get("dateObj")))
	}
	cacheKey := sID + "_" + cleanLineID + "_" + dirKeyArg + "_" + limitKey + "_" + dateKey

	if !truthy(opts.Get("skipCache")) {
		if cv, ok := t.stopDeparturesMemoryCache.Get(cacheKey); ok {
			c := cv.(*stopDepCacheEntry)
			if float64(nowMs())-c.timestamp < t.stopCacheTtlMs {
				return c.data, true
			}
		}
	}

	stopInfo := t.stopObj(sID)
	knownStop := stopInfo != nil
	if !knownStop {
		stopInfo = O("id", sID, "name", "Parada "+sID)
	}

	liveArrivals, pending, answered := []any{}, false, false
	if knownStop && !truthy(opts.Get("skipSiri")) {
		arr, late, err := t.stopArrivalsFor(sID, cleanLineID, opts)
		if pending = late; err != nil {
			log.Printf("[getStopDepartures] SIRI query error for stop %s: %s", sID, err.Error())
		} else if answered = !late; arr != nil {
			liveArrivals = arr
		}
	}
	estimated, ok := t.estimateArrivalsForStop(sID, cleanLineID, liveArrivals, opts)
	if !ok {
		log.Printf("[getStopDepartures] Circuit estimation error for stop %s: Invalid time value", sID)
		estimated = []any{}
	}

	var sorted []*Obj
	for _, x := range append(append([]any{}, liveArrivals...), estimated...) {
		d := asObj(x)
		ma := d.Get("minutesAway")
		if isNullish(ma) || jsNumber(ma) > 120 {
			continue
		}
		dt := d.Get("departureTime")
		if !truthy(dt) || dt == "--:--" {
			continue
		}
		if truthy(d.Get("isRealTime")) && dt == "00:00" && strictEq(ma, 0.0) {
			ei := d.Get("expectedIso")
			es := jsString(ei)
			if !truthy(ei) || strings.HasPrefix(es, "0001-") || strings.HasPrefix(es, "1970-") {
				continue
			}
		}
		sorted = append(sorted, d)
	}
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Num("minutesAway") < sorted[j].Num("minutesAway") })

	cleanStopName := jsTrim(jsLower(jsString(or(stopInfo.Get("name"), ""))))
	routesForStop := t.findRoutesServingStop(sID, lineID)

	targetMs, ok := optionDate(opts)
	if !ok {
		return nil, false
	}
	dayToday := resolveDayType(targetMs).DayType
	dayTomorrow := resolveDayType(daysAfter(targetMs, 1)).DayType
	nowSecOf := func() float64 {
		n := getNetworkTime(targetMs)
		return float64(n.Hour*3600 + n.Minute*60 + n.Second)
	}
	lastStopOf := func(r *Obj) *Obj {
		st := objList(r.Get("stops"))
		if len(st) == 0 {
			return nil
		}
		return st[len(st)-1]
	}

	var filtered []*Obj
	for _, dep := range sorted {
		var vID string
		hasVID := truthy(dep.Get("vehicleId"))
		if hasVID {
			vID = jsTrim(jsString(dep.Get("vehicleId")))
		}
		destName := jsTrim(jsLower(jsString(or(dep.Get("destination"), ""))))
		isLast := false
		for _, r := range routesForStop {
			st := objList(r.Get("stops"))
			if jsString(r.Get("id_linea")) != jsString(dep.Get("lineId")) || len(st) <= 1 {
				continue
			}
			lastSt := st[len(st)-1]
			if lastSt == nil || jsString(lastSt.Get("id")) != sID {
				continue
			}
			lastName := jsLower(jsString(or(lastSt.Get("name"), "")))
			if jsString(r.Get("id")) == jsString(dep.Get("directionId")) || jsLower(jsString(or(r.Get("name"), ""))) == destName || (lastName != "" && strings.Contains(destName, lastName)) {
				isLast = true
				break
			}
		}
		terminating := isLast || (destName != "" && (destName == cleanStopName || strings.HasPrefix(cleanStopName, destName) ||
			strings.Contains(cleanStopName, destName) || strings.Contains(destName, cleanStopName)))

		if terminating {
			var outbound *Obj
			for _, r := range routesForStop {
				if jsString(r.Get("id_linea")) == jsString(dep.Get("lineId")) && t.stopIndexIn(r, sID) == 0 {
					outbound = r
					break
				}
			}
			if outbound != nil {
				arrTime := jsString(or(dep.Get("departureTime"), formatTimeToTimezone(nowMs(), true)))
				dk := jsString(or(outbound.Get("id"), "0"))
				dirSched := getDirectionScheduleOn(jsString(dep.Get("lineId")), dk, dayToday, "", targetMs)
				nextDep := arrTime
				var schedDep any
				delay := 0.0
				if dirSched != nil && dirSched.Departures != nil {
					arrSec := timeStringToSeconds(arrTime)
					var secs []float64
					for _, s := range dirSched.Departures {
						if v := timeStringToSeconds(s); isFinite(v) {
							secs = append(secs, v)
						}
					}
					sort.Float64s(secs)
					headway := 0.0
					for i := 1; i < len(secs); i++ {
						headway = math.Max(headway, secs[i]-secs[i-1])
					}
					if !(headway > 0) {
						headway = 30 * 60
					}
					maxFwd := headway + 300
					for _, s := range dirSched.Departures {
						sec := timeStringToSeconds(s)
						if !isFinite(sec) || sec < arrSec-300 {
							continue
						}
						if sec-arrSec <= maxFwd {
							schedDep = s
							break
						}
					}
					if schedDep != nil {
						schedSec := timeStringToSeconds(schedDep.(string))
						if arrSec > schedSec {
							minDep := arrSec + 60
							nextDep = minutesToTimeString(jsRound(minDep / 60))
							delay = jsRound((minDep - schedSec) / 60)
						} else {
							nextDep = schedDep.(string)
							delay = 0
						}
					}
				}
				cleanArr := stripSecStr(arrTime)
				cleanDep := stripSecStr(nextDep)
				cleanSched := cleanDep
				if schedDep != nil {
					cleanSched = stripSecStr(schedDep.(string))
				}
				dep.Set("destination", outbound.Get("name"))
				dep.Set("directionId", jsString(or(outbound.Get("id"), "0")))
				dep.Set("arrivalTime", cleanArr)
				dep.Set("departureTime", cleanDep)
				dep.Set("scheduledTime", cleanSched)
				dep.Set("scheduledDepartureTime", cleanSched)
				dep.Set("delayMins", delay)
				dep.Set("delayMinutes", delay)
				dep.Set("isRegulating", true)
				if delay >= 2 {
					dep.Set("delayStatus", "delayed")
					dep.Set("delayBadgeText", "+"+numToString(delay)+" min retard")
				} else {
					dep.Set("delayStatus", "regulating")
					dep.Set("delayBadgeText", "⏱️ Regulació")
				}
				arrSecVal := timeStringToSeconds(cleanArr)
				depSecVal := timeStringToSeconds(cleanDep)
				delta := math.Max(0, jsRound((depSecVal-arrSecVal)/60))
				ma := jsNumber(or(dep.Get("minutesAway"), 0.0))
				dep.Set("arrivalMinutesAway", math.Max(0, ma))
				dep.Set("minutesAway", math.Max(0, ma+delta))
				dep.Set("departureMinutesAway", dep.Get("minutesAway"))
				if dep.Num("arrivalMinutesAway") <= 0 {
					dep.Set("formattedStatus", "En regulació")
				} else {
					dep.Set("formattedStatus", numToString(dep.Num("minutesAway"))+" min")
				}
				if timeStringToSeconds(cleanArr) < timeStringToSeconds(cleanDep) {
					dep.Set("statusText", "🅿️ Regulant (Arribada: "+cleanArr+" • Sortida: "+cleanDep+")")
				} else {
					dep.Set("statusText", "🅿️ Regulant a capçalera (Sortida: "+cleanDep+")")
				}
			}
		} else {
			cleanDest := jsTrim(reDestSuffix.ReplaceAllLiteralString(reSentitPrefix.ReplaceAllLiteralString(destName, ""), ""))
			var matching *Obj
			for _, r := range routesForStop {
				if jsString(r.Get("id_linea")) != jsString(dep.Get("lineId")) {
					continue
				}
				if di := dep.Get("directionId"); !isNullish(di) && jsString(r.Get("id")) == jsString(di) {
					matching = r
					break
				}
				rName := jsLower(jsString(or(r.Get("name"), "")))
				termName := ""
				if ls := lastStopOf(r); ls != nil {
					termName = jsTrim(reDestSuffix.ReplaceAllLiteralString(jsLower(jsString(or(ls.Get("name"), ""))), ""))
				}
				if strings.Contains(termName, cleanDest) || strings.Contains(cleanDest, termName) || strings.HasSuffix(rName, cleanDest) ||
					strings.Contains(rName, "- "+cleanDest) || rName == cleanDest {
					matching = r
					break
				}
			}
			if matching == nil {
				for _, r := range routesForStop {
					if jsString(r.Get("id_linea")) == jsString(dep.Get("lineId")) {
						matching = r
						break
					}
				}
			}
			if matching != nil {
				if mStops, isArr := matching.Get("stops").([]any); isArr && len(mStops) > 1 {
					stopIdx := t.stopIndexIn(matching, sID)
					if stopIdx > 0 {
						t.applyOriginRegulation(dep, matching, sID, dayToday, targetMs, hasVID, vID, nowSecOf)
					}
				}
			}
		}

		if hasVID {
			idx := -1
			for i, x := range filtered {
				if truthy(x.Get("vehicleId")) && jsTrim(jsString(x.Get("vehicleId"))) == vID &&
					math.Abs(x.Num("minutesAway")-dep.Num("minutesAway")) <= 7 {
					idx = i
					break
				}
			}
			if idx != -1 {
				ex := filtered[idx]
				exDest := jsTrim(jsLower(jsString(or(ex.Get("destination"), ""))))
				exTerm := exDest != "" && (exDest == cleanStopName || strings.HasPrefix(cleanStopName, exDest))
				if exTerm && !terminating {
					filtered[idx] = dep
				} else if truthy(ex.Get("isEstimated")) && truthy(dep.Get("isRealTime")) {
					filtered[idx] = dep
				}
				continue
			}
		}
		idx := -1
		for i, x := range filtered {
			if jsString(x.Get("lineId")) == jsString(dep.Get("lineId")) &&
				jsTrim(jsLower(jsString(or(x.Get("destination"), "")))) == destName &&
				math.Abs(x.Num("minutesAway")-dep.Num("minutesAway")) <= 3 {
				idx = i
				break
			}
		}
		if idx != -1 {
			if truthy(filtered[idx].Get("isEstimated")) && truthy(dep.Get("isRealTime")) {
				filtered[idx] = dep
			}
			continue
		}
		filtered = append(filtered, dep)
	}

	if !truthy(opts.Get("isDownstreamCheck")) {
		for _, r := range routesForStop {
			stopIdx := t.stopIndexIn(r, sID)
			rStops := objList(r.Get("stops"))
			if stopIdx <= 0 || stopIdx == len(rStops)-1 { // it does not leave from its last stop
				continue
			}
			originStop := rStops[0]
			if originStop == nil {
				continue
			}
			lIDStr := jsString(or(r.Get("id_linea"), or(lineID, "1")))
			dk := jsString(or(r.Get("id"), "0"))
			sub := opts.Clone()
			sub.Set("isDownstreamCheck", true)
			board := t.getStopDepartures(jsString(originStop.Get("id")), lIDStr, dk, sub)
			if board == nil {
				continue
			}
			pending = pending || board.Bool("livePending")
			deps, isArr := board.Get("departures").([]any)
			if !isArr {
				continue
			}
			stopTravelSec := getStopTravelTime(lIDStr, dk, sID, dayToday, "")
			if stopTravelSec <= 0 && len(rStops) > 0 {
				stopTravelSec = t.travelTimeFallback(r.Get("stops"), sID)
			}
			cur := nowSecOf()
			originName := jsTrim(reOriginNameSplit.Split(jsString(or(originStop.Get("name"), "Capçalera")), -1)[0])
			for _, x := range deps {
				od := asObj(x)
				if jsString(od.Get("lineId")) != lIDStr {
					continue
				}
				matchDir := jsString(od.Get("directionId")) == dk ||
					(truthy(od.Get("destination")) && truthy(r.Get("name")) &&
						strings.Contains(jsLower(jsString(od.Get("destination"))), jsLower(jsString(r.Get("name")))))
				if !matchDir {
					continue
				}
				if !truthy(od.Get("isRegulating")) && !truthy(od.Get("isRealTime")) && !truthy(od.Get("isEstimated")) {
					continue
				}
				if truthy(od.Get("vehicleId")) {
					ov := jsTrim(jsString(od.Get("vehicleId")))
					has := false
					for _, d := range filtered {
						if truthy(d.Get("vehicleId")) && jsTrim(jsString(d.Get("vehicleId"))) == ov {
							has = true
							break
						}
					}
					if has {
						continue
					}
				}
				odDepTime := jsString(od.Get("departureTime"))
				origDepSec := timeStringToSeconds(odDepTime)
				until := origDepSec - cur
				if until > 600 || until < -300 {
					continue
				}
				origClock := jsSlice(jsString(or(od.Get("scheduledTime"), or(od.Get("departureTime"), ""))), 0, 5)
				originSched := getDirectionScheduleOn(lIDStr, dk, dayToday, "", targetMs)
				perTrip, hasPerTrip := tripStopTimeFrom(originSched, origClock, sID)
				schedDepSec := origDepSec
				if truthy(od.Get("scheduledTime")) {
					schedDepSec = timeStringToSeconds(jsString(od.Get("scheduledTime")))
				}
				var schedPass, estPass float64
				if hasPerTrip {
					schedPass = perTrip
					estPass = origDepSec + (perTrip - schedDepSec)
				} else {
					if originSched != nil && len(originSched.Trips) > 0 {
						continue
					}
					schedPass = schedDepSec + stopTravelSec
					estPass = origDepSec + stopTravelSec
				}
				mins := math.Max(0, jsRound((estPass-cur)/60))
				if cur > estPass+90 || mins > 90 {
					continue
				}
				fDep := minutesToTimeString(jsRound(estPass / 60))
				fSched := minutesToTimeString(jsRound(schedPass / 60))
				var delay any
				if !od.IsUndef("delayMins") {
					delay = od.Get("delayMins")
				} else {
					delay = math.Max(0, jsRound((estPass-schedPass)/60))
				}
				status, badge := "regulating", "⏱️ Regulant a "+originName
				if jsNumber(delay) >= 2 {
					status, badge = "delayed", "+"+jsString(delay)+" min retard"
				}
				iso := isoString(targetMs + int64(mins*60000))
				var dest any
				if ls := lastStopOf(r); ls != nil && truthy(ls.Get("name")) {
					dest = jsTrim(reDestSuffix.ReplaceAllLiteralString(jsString(ls.Get("name")), ""))
				} else {
					dest = or(r.Get("name"), od.Get("destination"))
				}
				c := od.Clone()
				c.Set("destination", dest)
				c.Set("directionId", dk)
				c.Set("departureTime", fDep)
				c.Set("time", fDep)
				c.Set("scheduledTime", fSched)
				c.Set("scheduledDepartureTime", fSched)
				c.Set("departureDate", iso)
				c.Set("expectedIso", iso)
				c.Set("aimedIso", iso)
				c.Set("minutesAway", mins)
				c.Set("departureMinutesAway", mins)
				c.Set("arrivalMinutesAway", nil)
				c.Set("formattedStatus", formattedMinutes(mins))
				c.Set("delayMins", delay)
				c.Set("delayMinutes", delay)
				c.Set("delayStatus", status)
				c.Set("delayBadgeText", badge)
				c.Set("isRegulating", true)
				c.Set("isOriginRegulating", true)
				c.Set("originTerminalName", originName)
				c.Set("originDepartureTime", od.Get("departureTime"))
				c.Set("statusText", "⏱️ Regulant a "+originName+" (sortida: "+jsString(od.Get("departureTime"))+")")
				c.Set("comparisonText", "Horari teòric: "+fSched+" • Regulant a "+originName+" (sortida: "+jsString(od.Get("departureTime"))+")")
				filtered = append(filtered, c)
			}
		}
	}

	var all []*Obj
	assigned := map[string]bool{}
	for _, r := range routesForStop {
		lIDStr := jsString(or(r.Get("id_linea"), or(lineID, "1")))
		dk := jsString(or(r.Get("id"), "0"))
		stopIdx := t.stopIndexIn(r, sID)
		nStops := jsNumber(objGet(r.Get("stops"), "length"))
		isTerminus := float64(stopIdx) == nStops-1 && nStops > 1
		isOrigin := stopIdx == 0
		if isTerminus && !isOrigin {
			continue
		}
		schedToday := getDirectionScheduleOn(lIDStr, dk, dayToday, "", targetMs)
		schedTomorrow := getDirectionScheduleOn(lIDStr, dk, dayTomorrow, "", daysAfter(targetMs, 1))
		stopTravelSec := getStopTravelTime(lIDStr, dk, sID, dayToday, "")
		if stopTravelSec == 0 && nStops > 0 {
			stopTravelSec = t.travelTimeFallback(r.Get("stops"), sID)
		}
		depsToday := departuresForStopFrom(schedToday, sID)
		depsTomorrow := departuresForStopFrom(schedTomorrow, sID)
		hasPerTrip := len(depsToday) > 0 || (schedToday != nil && len(schedToday.Trips) > 0)

		rNameLower := jsLower(jsString(or(r.Get("name"), "")))
		keywords := func(s string) []string {
			var out []string
			for _, k := range reKeywordSplit.Split(s, -1) {
				if utf16Count(k) > 3 {
					out = append(out, k)
				}
			}
			return out
		}
		liveForRoute := []any{}
		for _, d := range filtered {
			if jsString(d.Get("lineId")) != lIDStr {
				continue
			}
			destLower := jsLower(jsString(or(d.Get("destination"), "")))
			liveKey := "time_" + jsString(d.Get("departureTime"))
			if truthy(d.Get("vehicleId")) {
				liveKey = "veh_" + jsString(d.Get("vehicleId"))
			}
			if assigned[liveKey] {
				continue
			}
			if truthy(d.Get("isRegulating")) && truthy(d.Get("directionId")) && d.Get("directionId") == dk {
				assigned[liveKey] = true
				liveForRoute = append(liveForRoute, d)
				continue
			}
			if len(routesForStop) > 1 {
				affinity := false
				for _, k := range keywords(rNameLower) {
					if strings.Contains(destLower, k) {
						affinity = true
						break
					}
				}
				if !affinity {
					for _, k := range keywords(destLower) {
						if strings.Contains(rNameLower, k) {
							affinity = true
							break
						}
					}
				}
				better := false
				for _, o := range routesForStop {
					if strictEq(o.Get("id"), r.Get("id")) {
						continue
					}
					for _, k := range reKeywordSplit.Split(jsLower(jsString(o.Get("name"))), -1) {
						if utf16Count(k) > 3 && strings.Contains(destLower, k) {
							better = true
							break
						}
					}
					if better {
						break
					}
				}
				if !affinity && better {
					continue
				}
			}
			assigned[liveKey] = true
			liveForRoute = append(liveForRoute, d)
		}

		var baseToday, baseTomorrow any = []any{}, []any{}
		var stopDepsTodayV, stopDepsTomorrowV any = Undefined, Undefined
		travelOpt := stopTravelSec
		if hasPerTrip {
			baseToday, baseTomorrow = depsToday, depsTomorrow
			stopDepsTodayV, stopDepsTomorrowV = depsToday, depsTomorrow
			travelOpt = 0
		} else {
			if schedToday != nil {
				baseToday = schedToday.Departures
			}
			if schedTomorrow != nil {
				baseTomorrow = schedTomorrow.Departures
			}
		}
		limit, minBefore, maxMorning := 10.0, 5.0, 10.0
		if !opts.IsUndef("limit") {
			limit = jsNumber(opts.Get("limit"))
		}
		if !opts.IsUndef("minCountBeforeMorning") {
			minBefore = jsNumber(opts.Get("minCountBeforeMorning"))
		}
		if !opts.IsUndef("maxMorningCount") {
			maxMorning = jsNumber(opts.Get("maxMorningCount"))
		}
		destination := or(r.Get("name"), "Línia "+lIDStr)
		if !truthy(r.Get("name")) && schedToday != nil && schedToday.DirectionName != "" {
			destination = schedToday.DirectionName
		}
		compiled := compileStopDepartures(O(
			"baseDeparturesToday", baseToday,
			"baseDeparturesTomorrow", baseTomorrow,
			"stopDeparturesToday", stopDepsTodayV,
			"stopDeparturesTomorrow", stopDepsTomorrowV,
			"stopTravelSec", travelOpt,
			"liveDepartures", liveForRoute,
			"limit", limit,
			"minCountBeforeMorning", minBefore,
			"maxMorningCount", maxMorning,
			"duplicateWindowMinutes", 8.0,
			"dateObj", JSDate{float64(targetMs)},
			"timezone", t.agencyTimezone,
			"lineId", lIDStr,
			"lineCode", lIDStr,
			"lineName", or(r.Get("lineName"), "Línia "+lIDStr),
			"destination", destination,
			"directionId", dk,
			"isTrain", false,
		))
		t.markUnseenTrips(compiled, schedToday, lIDStr, sID, targetMs, answered)

		if isOrigin {
			var incoming *Obj
			for _, o := range routesForStop {
				st := objList(o.Get("stops"))
				if jsString(o.Get("id_linea")) == lIDStr && jsString(o.Get("id")) != dk && len(st) > 1 && jsString(st[len(st)-1].Get("id")) == sID {
					incoming = o
					break
				}
			}
			if incoming != nil {
				inSched := getDirectionSchedule(lIDStr, jsString(incoming.Get("id")), dayToday, "")
				cur := nowSecOf()
				if inSched != nil && inSched.Departures != nil && (inSched.TotalTravelSec > 0 || len(inSched.Trips) > 0) {
					inTravel := inSched.TotalTravelSec
					if math.IsNaN(inTravel) {
						inTravel = 0
					}
					termIdx := len(inSched.Stops) - 1
					for _, cd := range compiled {
						dt := cd.Get("departureTime")
						if truthy(cd.Get("arrivalTime")) || !truthy(dt) || dt == "--:--" {
							continue
						}
						depSecVal := timeStringToSeconds(jsString(dt))
						if !(depSecVal > 0) {
							continue
						}
						var bestArrTime string
						found := false
						for ti, tm := range inSched.Departures {
							aSec := math.NaN()
							hasA := false
							if inSched.Trips != nil && ti < len(inSched.Trips) && termIdx >= 0 && termIdx < len(inSched.Trips[ti].S) {
								if s := inSched.Trips[ti].S[termIdx]; isFinite(s) {
									aSec, hasA = s, true
								}
							}
							if !hasA {
								aSec = timeStringToSeconds(tm) + inTravel
							}
							if aSec <= depSecVal+60 && aSec >= depSecVal-1800 {
								bestArrTime = minutesToTimeString(jsRound(aSec / 60))
								found = true
							}
						}
						if !found {
							continue
						}
						cleanIn := stripSecStr(bestArrTime)
						inArrSec := timeStringToSeconds(cleanIn)
						if cur >= inArrSec-300 && cur <= depSecVal+180 {
							cd.Set("arrivalTime", cleanIn)
							cd.Set("isRegulating", true)
							cd.Set("isTerminalLayover", true)
							if cd.Get("delayStatus") == "scheduled" {
								cd.Set("delayStatus", "regulating")
								cd.Set("delayBadgeText", "⏱️ Regulació")
							}
							cd.Set("arrivalMinutesAway", jsRound((inArrSec-cur)/60))
							cd.Set("departureMinutesAway", cd.Get("minutesAway"))
							if cur >= inArrSec {
								cd.Set("statusText", "🅿️ A la parada (Sortida: "+jsString(dt)+")")
							} else {
								cd.Set("statusText", "🅿️ Regulant (Arribada: "+cleanIn+" • Sortida: "+jsString(dt)+")")
							}
						}
					}
				}
			}
		}
		all = append(all, compiled...)
	}

	if len(all) == 0 && len(filtered) > 0 {
		for _, d := range filtered {
			all = append(all, standardizeDeparture(d, nil))
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if !strictEq(a.Get("isToday"), b.Get("isToday")) {
			return truthy(a.Get("isToday")) && !truthy(b.Get("isToday"))
		}
		return jsNumber(or(a.Get("minutesAway"), 0.0)) < jsNumber(or(b.Get("minutesAway"), 0.0))
	})

	seenKeys, seenVeh := map[string]bool{}, map[string]bool{}
	final := []any{}
	for _, d := range all {
		if truthy(d.Get("vehicleId")) {
			v := jsTrim(jsString(d.Get("vehicleId")))
			if seenVeh[v] {
				continue
			}
			seenVeh[v] = true
		}
		key := jsString(d.Get("lineId")) + "_" + jsString(d.Get("directionId")) + "_" + jsString(d.Get("departureTime")) + "_" + jsString(d.Get("isToday"))
		if !seenKeys[key] {
			seenKeys[key] = true
			final = append(final, d)
		}
	}

	noteMataroBoard(stopInfo.Get("name"), final, nowMs())
	result := O(
		"stop", O("id", sID, "name", stopInfo.Get("name"), "lat", stopInfo.Get("lat"), "lon", stopInfo.Get("lon"), "zone", "Mataró Urbà"),
		"departures", final,
		"totalDepartures", float64(len(final)),
	)
	if pending {
		result.Set("livePending", true)
	} else if knownStop {
		t.stopDeparturesMemoryCache.Set(cacheKey, &stopDepCacheEntry{timestamp: float64(nowMs()), data: result})
		t.dropExpiredStopBoards(float64(nowMs()))
		for t.stopDeparturesMemoryCache.Len() > 256 {
			t.stopDeparturesMemoryCache.DeleteOldest()
		}
	}
	return result, false
}

func (t *MataroTracker) dropExpiredStopBoards(now float64) {
	for _, k := range t.stopDeparturesMemoryCache.Keys() {
		if v, _ := t.stopDeparturesMemoryCache.Get(k); now-v.(*stopDepCacheEntry).timestamp >= t.stopCacheTtlMs {
			t.stopDeparturesMemoryCache.Delete(k)
		}
	}
}
