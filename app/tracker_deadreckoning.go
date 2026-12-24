package main

// Where a bus is between two positions.

import (
	"math"
	"strings"
)

// processBusesWithDeadReckoning snaps live buses to the road, records them,
// and projects recently lost ones along the route.
func (t *MataroTracker) processBusesWithDeadReckoning(liveBuses []any, route *Obj, stops []*Obj, dirID string, allLineLive []any, now float64, lineRoutes []*Obj) []*Obj {
	var result []*Obj
	polyCoords, polyTable := t.routePolyTable(route)
	src := lineRoutes
	if len(src) == 0 {
		src = []*Obj{route}
	}
	var linePolys [][]LatLon
	for _, r := range src {
		if p := t.routeCoords(r); len(p) > 1 {
			linePolys = append(linePolys, p)
		}
	}
	nowSecFloor := math.Floor(now / 1000)

	for _, x := range liveBuses {
		b := asObj(x)
		p := ptAny(b.Get("lat"), b.Get("lon"))
		snapped := snapToRoutePass(p, b.Get("bearing"), polyCoords, polyTable.Cum)
		vKey := jsString(b.Get("vehicleId"))
		pv, hasPrev := t.vehicleHistory.Get(vKey)
		var prevHist *Obj
		if hasPrev {
			prevHist, _ = pv.(*Obj)
		}
		fixAt := fixAtOf(b, true)
		lineDist := snapped.Dist
		if len(linePolys) > 0 {
			lineDist = math.Inf(1)
			for _, lp := range linePolys {
				if d := snapPointToPolyline(p, lp).Dist; !math.IsNaN(d) && d < lineDist {
					lineDist = d
				}
			}
		}
		farNow := !truthy(b.Get("isEstimated")) && isFinite(lineDist) && lineDist > offRouteM
		prevStreak := 0.0
		if prevHist != nil {
			prevStreak = jsNumber(or(prevHist.Get("offRouteStreak"), 0.0))
		}
		newFix := prevHist == nil || !truthy(fixAt) || !strictEq(prevHist.Get("offRouteFixAt"), fixAt)
		streak := 0.0
		if farNow {
			streak = prevStreak
			if newFix {
				streak = prevStreak + 1
			}
		}
		offRoute := streak >= 2
		var roadLat, roadLon float64
		var roadBearing any
		if offRoute {
			roadLat = round6(jsNumber(b.Get("lat")))
			roadLon = round6(jsNumber(b.Get("lon")))
			roadBearing = or(b.Get("bearing"), or(snapped.Bearing, 0.0))
		} else {
			roadLat = round6(snapped.Lat)
			roadLon = round6(snapped.Lon)
			roadBearing = or(snapped.Bearing, or(b.Get("bearing"), 0.0))
		}

		speedNum := jsNumber(b.Get("speedKmh"))
		hasSpeed := isFinite(speedNum)
		if !b.IsUndef("hasSpeed") {
			hasSpeed = truthy(b.Get("hasSpeed"))
		}
		var speedKmh any
		if hasSpeed && isFinite(speedNum) {
			speedKmh = speedNum
		}
		var histDelay any
		if !b.IsUndef("delayMins") && isFinite(jsNumber(b.Get("delayMins"))) {
			histDelay = jsNumber(b.Get("delayMins"))
		}
		t.vehicleHistory.Set(vKey, O(
			"vehicleId", b.Get("vehicleId"),
			"lineId", t.normalizeLineId(b.Get("lineId")),
			"direction", dirID,
			"lat", roadLat,
			"lon", roadLon,
			"bearing", roadBearing,
			"speedKmh", speedKmh,
			"hasSpeed", hasSpeed,
			"delayMins", histDelay,
			"lastSeen", now,
			"observedAt", fixAtOf(b, false),
			"directionName", b.Get("directionName"),
			"origin", b.Get("origin"),
			"destination", b.Get("destination"),
			"offRouteStreak", streak,
			"offRouteFixAt", fixAt,
		))

		seg := t.findSegmentOnPass(roadLat, roadLon, stops, polyCoords, polyTable.Cum, snapped.Along, snapped.Ambiguous)
		speedCmp := 0.0
		if f, ok := speedKmh.(float64); ok {
			speedCmp = f
		}
		isTerminal := (!hasSpeed || speedCmp <= 3) &&
			((seg.Num("totalProgress") > 92 && seg.Num("distanceToNextMeters") <= 50) || (seg.Num("totalProgress") < 8 && len(stops) > 0 && atTerminus(roadLat, roadLon, stops[0])))
		busAgeSec := math.Max(0, (now-jsNumber(or(fixAt, or(b.Get("lastSeen"), now))))/1000)
		isStaleFix := busAgeSec > 45
		isEst := truthy(b.Get("isEstimated")) || isStaleFix
		hasDelay := isFinite(jsNumber(b.Get("delayMins")))
		if !b.IsUndef("hasDelay") {
			hasDelay = truthy(b.Get("hasDelay"))
		}
		rawNull := !hasDelay
		rawDelay := 0.0
		if hasDelay {
			rawDelay = jsNumber(b.Get("delayMins"))
		}
		isGhostDelay := !isEst && isTerminal && !rawNull && rawDelay > 10
		cleanNull := false
		cleanDelay := 0.0
		switch {
		case isGhostDelay:
			cleanDelay = 0
		case rawNull:
			cleanNull = true
		default:
			cleanDelay = math.Max(-15, math.Min(300, rawDelay))
		}
		var cleanDelayV any
		if !cleanNull {
			cleanDelayV = cleanDelay
		}
		var formatted string
		switch {
		case !hasDelay || cleanNull:
			formatted = "Sense dades de retard"
		case isEst:
			formatted = "⚡ Estimació en circuit"
		case isGhostDelay:
			formatted = "Regulant a capçalera"
		case cleanDelay > 0:
			formatted = "+" + numToString(cleanDelay) + " min retard"
		case cleanDelay < 0:
			formatted = numToString(cleanDelay) + " min avançat"
		default:
			formatted = "Puntual"
		}
		var statusText string
		switch {
		case isEst && isStaleFix:
			statusText = staleFixLabel(speedKmh, numToString(jsRound(busAgeSec))+"s")
		case isEst:
			statusText = "⚡ Estimació per pèrdua temporal de senyal"
		case isGhostDelay:
			statusText = "⏱️ Regulant a capçalera"
		default:
			statusText = "🟢 Senyal GPS Actiu"
		}

		var tripStartTime, tripStartStop any = nil, nil
		if !(isTerminal || isGhostDelay || cleanNull) {
			ts := matchTripStart(MatchArgs{
				LineID:    b.Get("lineId"),
				Direction: dirID,
				ToSeq:     seg.Get("toSeq"),
				StopName:  seg.Get("toStop"),
				DelayMins: cleanDelay,
				At:        now,
			})
			if ts != nil && truthy(ts.Get("matched")) {
				tripStartTime = ts.Get("startTime")
			}
			if truthy(tripStartTime) {
				tripStartStop = ts.Get("startStopName")
			}
		}
		if he, ok := t.vehicleHistory.Get(vKey); ok {
			he.(*Obj).Set("tripStartTime", tripStartTime)
			he.(*Obj).Set("tripStartStop", tripStartStop)
		}

		var offRouteMV any
		if offRoute {
			offRouteMV = jsRound(lineDist)
		}
		badge := formatted
		if isEst {
			badge = "⚡ En ruta (Estimat)"
		}
		fresh := b.Get("freshness")
		if !truthy(fresh) {
			if isEst {
				fresh = O("source", "position", "fetchedAt", now, "observedAt", nil)
			} else {
				fresh = Undefined
			}
		} else if isStaleFix {
			if fo, ok := fresh.(*Obj); ok {
				cloned := fo.Clone()
				cloned.Set("source", "position")
				fresh = cloned
			} else {
				fresh = O("source", "position", "fetchedAt", now, "observedAt", fixAtOf(b, false))
			}
		}
		var tss any
		if truthy(tripStartTime) {
			tss = "timetable"
		}
		lineName := or(b.Get("lineName"), or(route.Get("name"), "Línia "+jsString(b.Get("lineId"))))
		result = append(result, O(
			"tripId", "mataro_"+jsString(b.Get("vehicleId")),
			"vehicleId", b.Get("vehicleId"),
			"lineId", t.normalizeLineId(b.Get("lineId")),
			"lineName", lineName,
			"direction", dirID,
			"_snapDist", snapped.Dist,
			"offRoute", offRoute,
			"offRouteM", offRouteMV,
			"lat", roadLat,
			"lon", roadLon,
			"latitude", roadLat,
			"longitude", roadLon,
			"bearing", roadBearing,
			"compass", getCompassDirection(jsNumber(roadBearing)),
			"speedKmh", speedKmh,
			"hasSpeed", hasSpeed,
			"delayMins", cleanDelayV,
			"hasDelay", hasDelay && !cleanNull,
			"delayFormatted", formatted,
			"delayBadgeText", badge,
			"isEstimated", isEst,
			"isRealTime", !isEst,
			"freshness", fresh,
			"observedAt", fixAtOf(b, false),
			"recordedAt", or(b.Get("recordedAt"), isoString(nowMs())),
			"timestamp", or(b.Get("timestamp"), now),
			"origin", or(b.Get("origin"), ""),
			"destination", or(b.Get("destination"), ""),
			"statusText", statusText,
			"isHeldPosition", heldAtLastFix(isEst, speedKmh),
			"tripStartTime", tripStartTime,
			"tripStartStop", tripStartStop,
			"tripStartSource", tss,
			"fromStop", seg.Get("fromStop"),
			"toStop", seg.Get("toStop"),
			"fromSeq", seg.Get("fromSeq"),
			"toSeq", seg.Get("toSeq"),
			"totalProgress", seg.Get("totalProgress"),
			"coordinatesFormatted", toFixed(roadLat, 5)+"° N, "+toFixed(roadLon, 5)+"° E",
			"secondsToNextStop", seg.Get("secondsToNextStop"),
			"distanceToNextMeters", seg.Get("distanceToNextMeters"),
			"fromCoords", O("lat", roadLat, "lon", roadLon),
			"toCoords", seg.Get("toCoords"),
			"segStartSec", nowSecFloor-10,
			"segEndSec", nowSecFloor+math.Max(15, seg.Num("secondsToNextStop")),
			"isTerminalLayover", isTerminal || isGhostDelay,
		))
	}

	lineKey := t.normalizeLineId(route.Get("id_linea"))
	others := allLineLive
	if others == nil {
		others = liveBuses
	}
	activeIDs := make(map[string]bool, len(others))
	for _, x := range others {
		if id := jsString(asObj(x).Get("vehicleId")); id != "" {
			activeIDs[id] = true
		}
	}
	for _, vID := range t.vehicleHistory.Keys() {
		hv, ok := t.vehicleHistory.Get(vID)
		if !ok {
			continue
		}
		hist := hv.(*Obj)
		if strings.HasPrefix(vID, "EST_") || truthy(hist.Get("isGhostVehicle")) || truthy(hist.Get("isTheoretical")) {
			t.vehicleHistory.Delete(vID)
			continue
		}
		if jsString(hist.Get("lineId")) != lineKey {
			continue
		}
		if jsString(hist.Get("direction")) != dirID {
			continue
		}
		elapsed := (now - jsNumber(hist.Get("lastSeen"))) / 1000
		if elapsed > 90 {
			t.vehicleHistory.Delete(vID)
			continue
		}
		if activeIDs[vID] || !numberIsFinite(hist.Get("speedKmh")) || !(elapsed >= 1 && elapsed <= 90) {
			continue
		}
		hSpeed := jsNumber(hist.Get("speedKmh"))
		held := hSpeed <= stoppedKmh
		est, ok := lostBusPosition(hist, elapsed, hSpeed, polyCoords)
		if !ok {
			continue
		}
		bunched := false
		for _, x := range others {
			ob := asObj(x)
			bd := ob.Get("direction")
			if !isNullish(bd) && bd != "" && jsString(bd) != dirID {
				continue
			}
			bl, bo, ok := validCoordPair(latOf(ob), lonOf(ob))
			if !ok {
				continue
			}
			if distM(est.Lat, est.Lon, bl, bo) < 600 {
				bunched = true
				break
			}
		}
		if bunched {
			continue
		}
		seg := t.estimatedSegment(est, stops, polyCoords, polyTable.Cum)
		elapsedMin := math.Floor(elapsed / 60)
		elapsedText := numToString(jsRound(elapsed)) + "s"
		if elapsedMin > 0 {
			elapsedText = numToString(elapsedMin) + " min"
		}
		obs := or(jsNumber(hist.Get("observedAt")), nil)
		hasDelay := numberIsFinite(hist.Get("delayMins"))
		var delay any
		delayFmt := "Sense dades de retard"
		if hasDelay {
			delay = hist.Get("delayMins")
			if jsNumber(delay) > 0 {
				delayFmt = "+" + numToString(jsNumber(delay)) + " min retard"
			} else {
				delayFmt = "Puntual"
			}
		}
		shownSpeed, statusText := lostBusLabel(held, hSpeed, elapsedText)
		recMs := jsNumber(or(obs, hist.Get("lastSeen")))
		var tss any
		if truthy(hist.Get("tripStartTime")) {
			tss = "timetable"
		}
		result = append(result, O(
			"tripId", "mataro_"+vID,
			"vehicleId", vID,
			"lineId", hist.Get("lineId"),
			"lineName", or(route.Get("name"), "Línia "+jsString(hist.Get("lineId"))),
			"direction", dirID,
			"lat", est.Lat,
			"lon", est.Lon,
			"latitude", est.Lat,
			"longitude", est.Lon,
			"bearing", est.BearingRaw,
			"compass", getCompassDirection(jsNumber(est.BearingRaw)),
			"speedKmh", shownSpeed,
			"hasSpeed", true,
			"delayMins", delay,
			"hasDelay", hasDelay,
			"delayFormatted", delayFmt,
			"isEstimated", true,
			"isRealTime", false,
			"observedAt", obs,
			"freshness", O("source", "position", "fetchedAt", now, "observedAt", obs),
			"recordedAt", isoStringChecked(recMs),
			"timestamp", hist.Get("lastSeen"),
			"origin", or(hist.Get("origin"), ""),
			"destination", or(hist.Get("destination"), ""),
			"statusText", statusText, "isHeldPosition", held,
			"tripStartTime", or(hist.Get("tripStartTime"), nil),
			"tripStartStop", or(hist.Get("tripStartStop"), nil),
			"tripStartSource", tss,
			"fromStop", seg.Get("fromStop"),
			"toStop", seg.Get("toStop"),
			"fromSeq", seg.Get("fromSeq"),
			"toSeq", seg.Get("toSeq"),
			"totalProgress", seg.Get("totalProgress"),
			"coordinatesFormatted", toFixed(est.Lat, 5)+"° N, "+toFixed(est.Lon, 5)+"° E (Est.)",
			"secondsToNextStop", math.Max(10, seg.Num("secondsToNextStop")),
			"distanceToNextMeters", seg.Get("distanceToNextMeters"),
			"fromCoords", seg.Get("fromCoords"),
			"toCoords", seg.Get("toCoords"),
			"segStartSec", nowSecFloor-10,
			"segEndSec", nowSecFloor+math.Max(15, seg.Num("secondsToNextStop")),
			"isTerminalLayover", false,
		))
	}
	return result
}

// isoStringChecked is new Date(ms).toISOString(); the source throws on an
// invalid date, which cannot happen for these finite timestamps.
func isoStringChecked(ms float64) string {
	if !isFinite(ms) {
		return ""
	}
	return isoString(int64(ms))
}

// stopCoord is stop.latitude !== undefined ? parseFloat(stop.latitude) : stop.lat.
func stopCoord(s *Obj, long, short string) any {
	if v := s.Get(long); !isUndef(v) {
		return parseFloatJS(v)
	}
	return s.Get(short)
}

// findNearestSegment finds the stop segment a position is on and its progress.
func (t *MataroTracker) findNearestSegment(lat, lon float64, stops []*Obj) *Obj {
	return t.segmentFromStop(lat, lon, stops, nearestStopIndex(lat, lon, stops))
}

// segmentFromStop describes the stretch from the given stop to the next one.
func (t *MataroTracker) segmentFromStop(lat, lon float64, stops []*Obj, minIdx int) *Obj {
	if len(stops) == 0 {
		return O("fromStop", "Mataró", "toStop", "Destí", "fromSeq", 1.0, "toSeq", 1.0,
			"totalProgress", 50.0, "secondsToNextStop", 60.0, "distanceToNextMeters", 300.0)
	}
	fromIdx := max(0, min(len(stops)-2, minIdx))
	toIdx := min(len(stops)-1, fromIdx+1)
	s1, s2 := stops[fromIdx], stops[toIdx]
	s1Lat, s1Lon := stopCoord(s1, "latitude", "lat"), stopCoord(s1, "longitude", "lon")
	s2Lat, s2Lon := stopCoord(s2, "latitude", "lat"), stopCoord(s2, "longitude", "lon")
	distToNext := jsRound(distM(lat, lon, jsNumber(s2Lat), jsNumber(s2Lon)))
	segLen := distM(jsNumber(s1Lat), jsNumber(s1Lon), jsNumber(s2Lat), jsNumber(s2Lon))
	frac := 0.0
	if isFinite(segLen) && segLen > 1 && isFinite(distToNext) {
		frac = math.Max(0, math.Min(1, 1-distToNext/segLen))
	}
	totalProgress := jsRound((float64(fromIdx) + frac) / math.Max(1, float64(len(stops)-1)) * 100)
	secondsToNext := math.Max(15, jsRound(distToNext/30*3.6))
	return O(
		"fromStop", s1.Get("name"),
		"toStop", s2.Get("name"),
		"fromSeq", or(s1.Get("seq"), float64(fromIdx+1)),
		"toSeq", or(s2.Get("seq"), float64(toIdx+1)),
		"totalProgress", totalProgress,
		"distanceToNextMeters", distToNext,
		"secondsToNextStop", secondsToNext,
		"fromCoords", O("lat", s1Lat, "lon", s1Lon),
		"toCoords", O("lat", s2Lat, "lon", s2Lon),
	)
}
