package main

// The next bus at the chosen stop, and buses that wait at the start of their line.

import (
	"math"
	"strings"
)

// applyOriginRegulation marks a downstream departure whose bus is still
// regulating at the origin terminal (the source's "Downstream Stop Handling").
func (t *MataroTracker) applyOriginRegulation(dep, matching *Obj, sID, dayToday string, targetMs int64, hasVID bool, vID string, nowSecOf func() float64) {
	mStops := objList(matching.Get("stops"))
	originStop := mStops[0]
	originName := jsTrim(reOriginNameSplit.Split(jsString(or(originStop.Get("name"), "Capçalera")), -1)[0])
	lIDStr := jsString(dep.Get("lineId"))
	dk := jsString(or(matching.Get("id"), "0"))

	stopTravelSec := getStopTravelTime(lIDStr, dk, sID, dayToday, "")
	if stopTravelSec <= 0 {
		stopTravelSec = t.travelTimeFallback(matching.Get("stops"), sID)
	}
	rawAimed := or(dep.Get("scheduledTime"), nil)
	if !truthy(rawAimed) {
		if ai, ok := dep.Get("aimedIso").(string); ok && ai != "" {
			if strings.Contains(ai, "T") && !strings.HasPrefix(ai, "0001-") && !strings.HasPrefix(ai, "1970-") {
				ms, ok := parseDateJS(ai)
				if f := formatTimeToTimezone(ms, ok); f != "" && f != "--:--" {
					rawAimed = f
				}
			}
		}
	}
	if !truthy(rawAimed) {
		rawAimed = dep.Get("departureTime")
	}
	aimedClean := ""
	hasAimed := truthy(rawAimed)
	if hasAimed {
		aimedClean = stripSecStr(jsString(rawAimed))
	}

	dirSched := getDirectionScheduleOn(lIDStr, dk, dayToday, "", targetMs)
	originDepTime := ""
	originDepSec := math.NaN() // NaN = null

	trips := tripsServingStopFrom(dirSched, sID)
	if hasAimed && len(trips) > 0 {
		aimedSec := timeStringToSeconds(aimedClean)
		best := -1
		minDiff := math.Inf(1)
		for i, tr := range trips {
			diff := math.Abs(math.Mod(tr.StopSec, 86400) - math.Mod(aimedSec, 86400))
			if diff < minDiff {
				minDiff = diff
				best = i
			}
		}
		if best >= 0 && minDiff <= 600 && !math.IsNaN(trips[best].OriginSec) {
			originDepSec = trips[best].OriginSec
			originDepTime = jsSlice(secondsToTimeString(math.Mod(trips[best].OriginSec, 86400)), 0, 5)
			stopTravelSec = trips[best].StopSec - trips[best].OriginSec
			if stopTravelSec < 0 {
				stopTravelSec += 86400
			}
		}
	}
	if originDepTime == "" && hasAimed && dirSched != nil && len(dirSched.Departures) > 0 {
		aimedSec := timeStringToSeconds(aimedClean)
		est := aimedSec - stopTravelSec
		bestTrip := ""
		minDiff := math.Inf(1)
		for _, tr := range dirSched.Departures {
			if diff := math.Abs(timeStringToSeconds(tr) - est); diff < minDiff {
				minDiff = diff
				bestTrip = tr
			}
		}
		if bestTrip != "" && minDiff <= 600 {
			originDepTime = bestTrip
			originDepSec = timeStringToSeconds(bestTrip)
		}
	}

	cur := nowSecOf()
	distToOrigin := math.Inf(1)
	vLat, vLatOk := pickCoord(objGet(dep.Get("busCoords"), "lat"), dep.Get("latitude"), dep.Get("lat"))
	vLon, vLonOk := pickCoord(objGet(dep.Get("busCoords"), "lon"), dep.Get("longitude"), dep.Get("lon"))
	oLat, oLatOk := pickCoord(originStop.Get("latitude"), originStop.Get("lat"))
	oLon, oLonOk := pickCoord(originStop.Get("longitude"), originStop.Get("lon"))
	if vLatOk && vLonOk && oLatOk && oLonOk {
		distToOrigin = distM(vLat, vLon, oLat, oLon)
	} else if hasVID {
		if hv, ok := t.vehicleHistory.Get(vID); ok {
			h := hv.(*Obj)
			age := math.Inf(1)
			if truthy(h.Get("timestamp")) {
				age = float64(targetMs) - jsNumber(h.Get("timestamp"))
			}
			if age <= 90000 && oLatOk && oLonOk {
				if hLat, hLon, okHist := validCoordPair(pickCoordAny(h.Get("lat"), h.Get("latitude")), pickCoordAny(h.Get("lon"), h.Get("longitude"))); okHist {
					distToOrigin = distM(hLat, hLon, oLat, oLon)
				}
			}
		}
	}
	var vehSpeed any
	if !dep.IsUndef("speedKmh") {
		vehSpeed = dep.Get("speedKmh")
	} else if !hasVID {
		vehSpeed = nil
	} else if hv, ok := t.vehicleHistory.Get(vID); ok {
		vehSpeed = hv.(*Obj).Get("speedKmh")
	} else {
		vehSpeed = Undefined
	}
	atOrigin := distToOrigin <= terminusWaitM && (isUndef(vehSpeed) || jsNumber(vehSpeed) <= 10 || truthy(dep.Get("isTerminalLayover")))

	until := math.Inf(1)
	if !math.IsNaN(originDepSec) {
		until = originDepSec - cur
	}
	regulating := false
	if until <= 600 && until >= 0 {
		if !math.IsInf(distToOrigin, 1) {
			regulating = atOrigin || distToOrigin <= 400
		} else {
			regulating = true
		}
	} else if until < 0 && until >= -300 {
		regulating = atOrigin
	}
	if !regulating {
		return
	}
	dep.Set("isRegulating", true)
	dep.Set("isOriginRegulating", true)
	dep.Set("originTerminalName", originName)
	if originDepTime != "" {
		dep.Set("originDepartureTime", originDepTime)
	}
	var rawDelay any
	if numberIsFinite(dep.Get("delayMinutes")) {
		rawDelay = dep.Get("delayMinutes")
	} else if numberIsFinite(dep.Get("delayMins")) {
		rawDelay = dep.Get("delayMins")
	}
	if (rawDelay != nil && jsNumber(rawDelay) < 0) || dep.Get("delayStatus") == "early" {
		dep.Set("delayMins", 0.0)
		dep.Set("delayMinutes", 0.0)
		if aimedClean != "" {
			dep.Set("departureTime", aimedClean)
			m := math.Max(0, jsRound((timeStringToSeconds(aimedClean)-cur)/60))
			dep.Set("minutesAway", m)
			dep.Set("formattedStatus", numToString(m)+" min")
		}
	}
	dm := dep.Get("delayMins")
	if truthy(dm) && jsNumber(dm) >= 2 {
		dep.Set("delayStatus", "delayed")
		dep.Set("delayBadgeText", "+"+jsString(dm)+" min retard")
	} else {
		dep.Set("delayStatus", "regulating")
		dep.Set("delayBadgeText", "⏱️ Regulant a "+originName)
	}
	switch {
	case aimedClean != "" && originDepTime != "":
		dep.Set("comparisonText", "Horari teòric: "+aimedClean+" • Regulant a "+originName+" (sortida: "+originDepTime+")")
	case aimedClean != "":
		dep.Set("comparisonText", "Horari teòric: "+aimedClean+" • Regulant a "+originName)
	default:
		dep.Set("comparisonText", "Regulant a "+originName)
	}
	if originDepTime != "" {
		dep.Set("statusText", "⏱️ Regulant a "+originName+" (sortida: "+originDepTime+")")
	} else {
		dep.Set("statusText", "⏱️ Regulant a "+originName)
	}
}

// getTargetStopETA is the stop view for one line and direction.
func (t *MataroTracker) getTargetStopETA(lineID, stopID, direction any, opts *Obj) *Obj {
	if opts == nil {
		opts = O()
	}
	lID := t.normalizeLineId(lineID)
	if lID == "" {
		lID = "1"
	}
	lineInfo := t.lineInfo(lID)
	if lineInfo == nil {
		lineInfo = O("id", lID, "name", "Línia "+lID, "color", "#009485")
	}
	routes := t.routes(lID)
	dirIdx := int(parseIntOr(or(direction, "0"), 0))
	var selected *Obj
	switch {
	case dirIdx >= 0 && dirIdx < len(routes) && routes[dirIdx] != nil:
		selected = routes[dirIdx]
	case len(routes) > 0 && routes[0] != nil:
		selected = routes[0]
	default:
		selected = O("stops", []any{})
	}
	routeStops := objList(or(selected.Get("stops"), []any{}))
	var chosen *Obj
	if truthy(stopID) {
		n := t.normalizeStopId(stopID)
		for _, s := range routeStops {
			if jsString(s.Get("id")) == n {
				chosen = s
				break
			}
		}
		if chosen == nil {
			chosen = t.stopObj(n)
		}
	}
	if chosen == nil && len(routeStops) > 0 {
		chosen = routeStops[0]
	}
	if chosen == nil {
		return O("targetStop", nil, "nextBus", nil, "upcomingDepartures", []any{})
	}
	sID := jsString(chosen.Get("id"))
	sd := t.getStopDepartures(sID, lID, numToString(float64(dirIdx)), opts)
	if sd == nil {
		return nil
	}
	deps, _ := or(sd.Get("departures"), []any{}).([]any)
	nextBus := firstNotUnseen(deps)

	var d JSDate
	switch {
	case truthy(opts.Get("dateObj")):
		d = newDate(opts.Get("dateObj"))
	case truthy(opts.Get("targetDate")):
		d = newDate(opts.Get("targetDate"))
	default:
		d = dateNow()
	}
	if !d.Valid() {
		return nil
	}
	now := d.ms()
	dayTomorrow := resolveDayType(daysAfter(now, 1)).DayType
	dirArgV := jsString(or(selected.Get("id"), numToString(float64(dirIdx))))
	schedTomorrow := getDirectionScheduleOn(lID, dirArgV, dayTomorrow, "", daysAfter(now, 1))
	depsTomorrow := departuresForStopFrom(schedTomorrow, sID)
	first := "06:30"
	if len(depsTomorrow) > 0 {
		first = depsTomorrow[0]
	} else if schedTomorrow != nil && truthy(schedTomorrow.FirstTrip) {
		ft := jsString(schedTomorrow.FirstTrip)
		travel := getStopTravelTime(lID, dirArgV, sID, dayTomorrow, "")
		if travel > 0 {
			parts := strings.Split(ft, ":")
			h := parseIntJS(parts[0])
			m := math.NaN()
			if len(parts) > 1 {
				m = parseIntJS(parts[1])
			}
			pass := h*3600 + m*60 + travel
			ph := math.Mod(math.Floor(pass/3600), 24)
			pm := math.Floor(math.Mod(pass, 3600) / 60)
			first = padStart(numToString(ph), 2, "0") + ":" + padStart(numToString(pm), 2, "0")
		} else {
			first = ft
		}
	}
	operating := false
	for _, x := range deps {
		if truthy(asObj(x).Get("isRealTime")) || truthy(asObj(x).Get("isEstimated")) {
			operating = true
			break
		}
	}
	hour := getDateComponents(now).Hour
	period := "day"
	if hour >= 22 || hour < 6 {
		period = "night"
	}
	var statusText string
	switch {
	case operating:
		statusText = "Servei en funcionament"
	case nextBus != nil:
		statusText = "Servei programat • Proper servei a les " + jsString(asObj(nextBus).Get("departureTime"))
	default:
		statusText = "Servei fora d'horari • Represa demà a les " + first
	}
	seq := -1
	for i, s := range routeStops {
		if jsString(s.Get("id")) == sID {
			seq = i
			break
		}
	}
	return withLivePending(sd, O(
		"line", O("id", lID, "code", lID, "name", jsTrim(jsString(lineInfo.Get("name"))), "color", lineInfo.Get("color")),
		"targetStop", O(
			"id", sID,
			"mouteStopId", sID,
			"name", reStopSuffix.ReplaceAllLiteralString(jsString(chosen.Get("name")), ""),
			"lat", pickCoordAny(chosen.Get("latitude"), chosen.Get("lat")),
			"lon", pickCoordAny(chosen.Get("longitude"), chosen.Get("lon")),
			"zone", "Mataró Urbà",
			"seq", float64(seq+1),
		),
		"direction", numToString(float64(dirIdx)),
		"directionName", or(selected.Get("name"), lineInfo.Get("name")),
		"nextBus", nextBus,
		"upcomingDepartures", deps,
		"serviceStatus", O(
			"isOperating", operating,
			"period", period,
			"firstServiceTomorrow", first,
			"statusText", statusText,
		),
	))
}
