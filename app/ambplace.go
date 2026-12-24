package main

// The direction, the next stops and the delay of a bus with a position.

import (
	"math"
	"time"
)

type ambResolvedVeh struct {
	code              string
	rt                *movRoute
	dirID             int
	rawLat            float64
	rawLon            float64
	lat               float64 // rounded to 1e-6 to match JSON lat
	lon               float64 // rounded to 1e-6 to match JSON lon
	bearing           float64
	hasBearing        bool
	age               time.Duration
	isLive            bool
	isTerminalLayover bool
	posSource         string
}

// ambResolveVeh resolves staleness, route matching, direction, stationary drop
// rules, and carry-over projection for one AMB bus on a Moventis-followed line
// without constructing *Obj maps or running delay estimation.
func ambResolveVeh(s *movStatic, id int, line movLine, v ambVeh, preds map[[3]int]movPrediction, snapAt, now time.Time) (ambResolvedVeh, bool) {
	obsAt := v.ObservedAt
	if obsAt.IsZero() {
		obsAt = snapAt
	}
	age := now.Sub(obsAt)
	if age > ambVehTerminalHoldMax {
		return ambResolvedVeh{}, false
	}
	code := line.Code
	if code == "" {
		code = numToString(float64(id))
	}
	rt := movSelectRouteForAmb(s.Routes[id], v)
	lat, lon := v.Lat, v.Lon
	bearingVal := 0.0
	hasBearing := false
	dirID := v.Dir
	if dirID > 0 {
		// Normalize 1-based AMB route suffix to 0-based movDirectionOf when rt == nil.
		dirID = v.Dir - 1
	}
	isTerminalLayover := false
	stationaryDur := time.Duration(0)
	if !v.MoveAt.IsZero() && now.After(v.MoveAt) {
		stationaryDur = now.Sub(v.MoveAt)
	}
	stationaryBeforeDrop := time.Duration(0)
	if !v.MoveAt.IsZero() && obsAt.After(v.MoveAt) {
		stationaryBeforeDrop = obsAt.Sub(v.MoveAt)
	}
	if rt != nil {
		dirID = movDirectionOf(s.Routes[id], rt.Trayecto)
	}

	isLive := age <= ambVehMaxAge
	posSource := "operator_gps"
	if !isLive {
		// Extrapolate forward for moving buses; hold identified stationary buses at terminus.
		if rt == nil || len(rt.Stops) < 2 {
			return ambResolvedVeh{}, false
		}
		if ambShouldHoldTerminalLayover(s, id, v, rt, lat, lon, preds, obsAt, now, stationaryBeforeDrop) {
			isTerminalLayover, posSource = true, "gps_extrapolated"
		} else {
			if age > ambVehCarryMax || stationaryBeforeDrop > 2*time.Minute {
				return ambResolvedVeh{}, false
			}
			startKm, _, _, ok := movKmNearDir(*rt, v.Lat, v.Lon, v.Bearing, v.HasBearing)
			if !ok || startKm <= rt.Stops[0].Km+0.15 || startKm >= rt.Stops[len(rt.Stops)-1].Km-0.15 {
				return ambResolvedVeh{}, false
			}
			speedKmh := v.SpeedKmh
			if speedKmh <= 0 {
				speedKmh = movDefaultSpeedKmh
			}
			speedKmh = math.Max(12, math.Min(55, speedKmh))
			advanceSec := math.Max(0, age.Seconds()-20)
			projKm := startKm + speedKmh*(advanceSec/3600)
			endKm := rt.Stops[len(rt.Stops)-1].Km
			if projKm > endKm+0.25 {
				return ambResolvedVeh{}, false
			}
			if projKm > endKm {
				projKm = endKm
			}
			lat, lon, bearingVal = movAt(*rt, projKm)
			hasBearing, posSource = true, "gps_extrapolated"
		}
	} else if rt != nil && len(rt.Stops) >= 2 && stationaryDur > 2*time.Minute {
		if ambAtTerminus(rt, lat, lon) {
			isTerminalLayover = true
		} else if stationaryDur > 12*time.Minute {
			return ambResolvedVeh{}, false
		}
	}

	return ambResolvedVeh{
		code:              code,
		rt:                rt,
		dirID:             dirID,
		rawLat:            lat,
		rawLon:            lon,
		lat:               jsRound(lat*1e6) / 1e6,
		lon:               jsRound(lon*1e6) / 1e6,
		bearing:           bearingVal,
		hasBearing:        hasBearing,
		age:               age,
		isLive:            isLive,
		isTerminalLayover: isTerminalLayover,
		posSource:         posSource,
	}, true
}

// ambVehicleJSONWithPreds builds one AMB bus, optionally matching live Moventis
// predictions and timetable schedules to report delayMins / delayStatus /
// delayBadgeText alongside measured speed. When AMB reported the bus within
// ambVehMaxAge it is emitted as measured GPS (isRealTime: true, positionSource:
// "operator_gps"). If AMB temporarily dropped it between pings (up to
// ambVehCarryMax), it is projected forward along the matched route from its
// last GPS position and marked honestly as estimated (isEstimated: true,
// positionSource: "gps_extrapolated"). Returns nil if the bus expired or its
// projection passed the terminus.
func ambVehicleJSONWithPreds(s *movStatic, id int, line movLine, v ambVeh, preds map[[3]int]movPrediction, snapAt, now time.Time) *Obj {
	res, ok := ambResolveVeh(s, id, line, v, preds, snapAt, now)
	if !ok {
		return nil
	}
	code := res.code
	rt := res.rt
	dest := ""
	lat, lon := res.rawLat, res.rawLon
	bearingVal := res.bearing
	dirID := res.dirID
	var totalProgress any = nil
	var fromSeq any = nil
	var fromStop any = nil
	var toStop, toStopM any
	isTerminalLayover := res.isTerminalLayover
	if rt != nil {
		dest = rt.Dest
		if !res.hasBearing {
			bearingVal = movBearingNear(*rt, lat, lon)
		}
	}
	age := res.age
	isLive := res.isLive
	isStale := false
	posSource := res.posSource
	busKm := 0.0
	busIdx := -1
	if rt != nil && len(rt.Stops) >= 2 {
		if km, _, segBearing, ok := movKmNearDir(*rt, lat, lon, v.Bearing, v.HasBearing); ok {
			busKm = km
			if !res.hasBearing {
				// Heading of the stretch the bus is on, not of the nearest stop: on
				// a road used both ways that stop can belong to the other direction.
				bearingVal = segBearing
			}
			endKm := rt.Stops[len(rt.Stops)-1].Km
			if endKm > rt.Stops[0].Km {
				pct := math.Round((km - rt.Stops[0].Km) / (endKm - rt.Stops[0].Km) * 100)
				pct = math.Max(0, math.Min(100, pct))
				totalProgress = pct
			}
			idx := 0
			for i := 1; i < len(rt.Stops); i++ {
				if km < rt.Stops[i].Km {
					break
				}
				idx = i
			}
			busIdx = idx
			fromSeq = float64(idx + 1)
			fromStop = strOrNil(rt.Stops[idx].Name)
			if idx+1 < len(rt.Stops) {
				toStop, toStopM = strOrNil(rt.Stops[idx+1].Name), jsRound((rt.Stops[idx+1].Km-km)*1000)
			} else {
				toStop = strOrNil(rt.Stops[idx].Name)
			}
		}
	}

	var speedVal any = nil
	hasSpeed := false
	if isLive && !isTerminalLayover && v.SpeedKmh > 0 {
		speedVal = jsRound(v.SpeedKmh)
		hasSpeed = true
	}

	etaAge := math.Max(0, age.Seconds())
	if !isLive {
		etaAge = 0 // projKm already extrapolated forward to now
	}
	var delayMins any = nil
	delayStatus := "unknown"
	delayBadge := "Sense dada de retard"
	delayFormatted := "Sense dada de retard"
	var delaySource any = nil
	if isTerminalLayover {
		delayStatus = "regulating"
		delayBadge = "Regulant"
		delayFormatted = "Regulant"
	} else if busIdx >= 0 {
		dMins, dStatus, dBadge, dFmt, dSrc := ambEstimateBusDelay(s, id, rt, busKm, busIdx, v, etaAge, preds, now)
		if dMins != nil {
			delayMins = dMins
			delayStatus = dStatus
			delayBadge = dBadge
			delayFormatted = dFmt
			delaySource = strOrNil(dSrc)
		}
	}

	ageSec := math.Max(0, age.Seconds())
	o := O(
		"id", "AMB_MOV_"+code+"_"+v.VehID,
		"agencyId", movAgencyID,
		"mode", "bus",
		"lineId", float64(id),
		"lineCode", code,
		"lineRef", movAgencyID+":"+code,
		"lineName", strOrNil(tidyName(line.Name)),
		"color", strOrNil(line.Color),
		"textColor", strOrNil(line.TextColor),
		"direction", numToString(float64(dirID)),
		"directionId", numToString(float64(dirID)),
		"destination", strOrNil(dest),
		"lat", jsRound(lat*1e6)/1e6, "lon", jsRound(lon*1e6)/1e6,
		"latitude", jsRound(lat*1e6)/1e6, "longitude", jsRound(lon*1e6)/1e6,
		"bearing", jsRound(bearingVal),
		"compass", getCompassDirection(bearingVal),
		"totalProgress", totalProgress,
		"fromSeq", fromSeq,
		"currentStopSeq", fromSeq,
		"fromStop", fromStop,
		"toStop", toStop,
		"vehicleRef", strOrNil(v.VehID),
		"stopName", toStop,
		"nextStopMeters", toStopM,
		"currentStatus", "IN_TRANSIT_TO",
		"isTerminalLayover", isTerminalLayover,
		"isEstimated", !isLive,
		"isRealTime", isLive,
		"isTheoretical", false,
		"positionSource", posSource,
		"predictionAgeSec", jsRound(ageSec),
		"hasSpeed", hasSpeed,
		"delayMins", delayMins,
		"delayMinutes", delayMins,
		"delayStatus", delayStatus,
		"delayBadgeText", delayBadge,
		"delayFormatted", delayFormatted,
		"delaySource", delaySource,
		"stale", isStale,
	)
	if speedVal != nil {
		o.Set("speedKmh", speedVal)
	}
	return o
}

// movFormatDelayText formats a bus delay status and minute offset for popups.
func movFormatDelayText(status string, dMins any) string {
	if status == "regulating" {
		return "Regulant"
	}
	if dMins == nil || status == "" || status == "unknown" {
		return "Sense dada de retard"
	}
	m := jsNumber(dMins)
	switch {
	case m > 3:
		return "+" + numToString(m) + " min retard"
	case m < -1:
		return numToString(m) + " min avançat"
	case m == 0:
		return "Puntual"
	case m > 0:
		return "+" + numToString(m) + " min"
	default:
		return numToString(m) + " min"
	}
}

// ambEstimateBusDelay computes live delay for an AMB bus by projecting its ETA
// across the next upcoming stops (matching Moventis stop predictions within
// +/- 4 min when available) and comparing against the stop timetable.
func ambEstimateBusDelay(s *movStatic, id int, rt *movRoute, busKm float64, idx int, v ambVeh, ageSec float64, preds map[[3]int]movPrediction, now time.Time) (delayMins any, delayStatus, delayBadge, delayFormatted, delaySource string) {
	if s == nil || rt == nil || idx < 0 || idx+1 >= len(rt.Stops) {
		return nil, "unknown", "Sense dada de retard", "Sense dada de retard", ""
	}
	p := movLive.Load()
	dirStr := numToString(float64(movDirectionOf(s.Routes[id], rt.Trayecto)))
	speedKmh := v.SpeedKmh
	if speedKmh < 12 || speedKmh > 65 {
		speedKmh = movDefaultSpeedKmh
	}
	speedKmh = math.Max(18, math.Min(50, speedKmh))

	var fallbackDMins any
	var fallbackStatus, fallbackBadge, fallbackFmt, fallbackSrc string

	limit := idx + 10
	if limit >= len(rt.Stops) {
		limit = len(rt.Stops) - 1
	}
	for i := idx + 1; i <= limit; i++ {
		st := rt.Stops[i]
		remKm := math.Max(0, st.Km-busKm)
		stopsBetween := i - idx - 1
		if stopsBetween < 0 {
			stopsBetween = 0
		}
		gpsEtaSec := (remKm/speedKmh)*3600 + float64(stopsBetween)*15 - ageSec
		if gpsEtaSec < 0 {
			gpsEtaSec = 0
		}
		if sec, ok := movGpsEta(s.Lines[id].Code, v, rt.Trayecto, st.ID, now); ok {
			gpsEtaSec = sec
		}
		if gpsEtaSec > 90*60 {
			break
		}
		expected := now.Add(time.Duration(gpsEtaSec) * time.Second)
		matchedPred := false
		if pr, ok := preds[[3]int{id, rt.Trayecto, st.ID}]; ok && len(pr.EtaSec) > 0 {
			prAge := now.Sub(pr.At).Seconds()
			if prAge >= -5 && prAge <= movObsMaxAge.Seconds() {
				bestDiff := 240.0
				for _, sec := range pr.EtaSec {
					left := sec - prAge
					if left < -movPassedTolSec {
						continue
					}
					left = math.Max(0, left)
					if diff := math.Abs(left - gpsEtaSec); diff <= bestDiff {
						bestDiff = diff
						expected = now.Add(time.Duration(left) * time.Second)
						matchedPred = true
					}
				}
			}
		}
		_, hasMatch, _, _, dMins, dStatus, dBadge, dSrc := movEstimateDelay(p, id, st.ID, dirStr, s.Routes[id], expected, now, nil)
		if !hasMatch || dMins == nil {
			continue
		}
		dFmt := movFormatDelayText(dStatus, dMins)
		if matchedPred {
			return dMins, dStatus, dBadge, dFmt, dSrc
		}
		if fallbackDMins == nil {
			fallbackDMins, fallbackStatus, fallbackBadge, fallbackFmt, fallbackSrc = dMins, dStatus, dBadge, dFmt, dSrc
		}
	}
	if fallbackDMins != nil {
		return fallbackDMins, fallbackStatus, fallbackBadge, fallbackFmt, fallbackSrc
	}
	return nil, "unknown", "Sense dada de retard", "Sense dada de retard", ""
}

// movAngleDiff returns the smallest angular difference in degrees [0, 180].
func movAngleDiff(a, b float64) float64 {
	d := math.Abs(math.Mod(a-b, 360))
	if d > 180 {
		d = 360 - d
	}
	return d
}

// movSelectRouteForAmb chooses the best Moventis route for an AMB vehicle,
// disambiguating Trayecto variants or missing/mismatched routeId digits using
// polyline proximity and travel bearing when known.
func movSelectRouteForAmb(routes []movRoute, v ambVeh) *movRoute {
	if len(routes) == 0 {
		return nil
	}
	scoreRoute := func(cand *movRoute) (scoreKm, distKm, segBrg float64, ok bool) {
		if _, dKm, sb, onRoute := movKmNearDir(*cand, v.Lat, v.Lon, v.Bearing, v.HasBearing); onRoute {
			pen := 0.0
			if v.HasBearing {
				if ad := movAngleDiff(v.Bearing, sb); ad > 105 {
					pen = 2.0
				} else if ad > 65 {
					pen = 0.3
				}
			}
			return dKm + pen, dKm, sb, true
		}
		bestKm := math.Inf(1)
		for _, st := range cand.Stops {
			if d := haversineKm(v.Lat, v.Lon, st.Lat, st.Lon); d < bestKm {
				bestKm = d
			}
		}
		return bestKm + 5.0, bestKm, 0, false
	}
	var dirBest *movRoute
	dirScore, dirDist, dirBrg := math.Inf(1), math.Inf(1), 0.0
	dirOnRoute := false
	var anyBest *movRoute
	anyScore, anyDist, anyBrg := math.Inf(1), math.Inf(1), 0.0
	anyOnRoute := false
	for i := range routes {
		cand := &routes[i]
		sc, dKm, sb, onRt := scoreRoute(cand)
		if sc < anyScore {
			anyBest, anyScore, anyDist, anyBrg, anyOnRoute = cand, sc, dKm, sb, onRt
		}
		if cand.Trayecto == v.Dir && sc < dirScore {
			dirBest, dirScore, dirDist, dirBrg, dirOnRoute = cand, sc, dKm, sb, onRt
		}
	}
	if dirBest != nil {
		// Override Trayecto tag if the bus is clearly moving the opposite way along
		// another route of the same line (e.g. swapped AMB/Moventis dir numbering).
		if v.HasBearing && dirOnRoute && movAngleDiff(v.Bearing, dirBrg) > 115 &&
			anyBest != nil && anyBest != dirBest && anyOnRoute && anyDist <= 0.4 && movAngleDiff(v.Bearing, anyBrg) <= 65 {
			return anyBest
		}
		_ = dirDist
		return dirBest
	}
	return anyBest
}

// movKmNear projects (lat, lon) onto the route's stop polyline and returns
// the cumulative km along the route. Returns ok=false if the bus is > 2 km
// off the route.
func movKmNear(rt movRoute, lat, lon float64) (float64, bool) {
	km, _, _, ok := movKmNearDir(rt, lat, lon, 0, false)
	return km, ok
}

// movKmNearDir projects (lat, lon) onto the route's stop polyline, preferring
// segments whose bearing matches brg when hasBrg is true (important on loops
// and shared bidirectional corridors).
func movKmNearDir(rt movRoute, lat, lon, brg float64, hasBrg bool) (float64, float64, float64, bool) {
	if len(rt.Stops) < 2 {
		return 0, 0, 0, false
	}
	cosLat := math.Cos(lat * math.Pi / 180)
	bestScore := 1e18
	bestRawDist2 := 1e18
	bestSegDist2 := 1e18
	bestKm := rt.Stops[0].Km
	bestSegBrg := 0.0
	for i := 1; i < len(rt.Stops); i++ {
		a, b := rt.Stops[i-1], rt.Stops[i]
		ax, ay := (a.Lon-lon)*cosLat*111.32, (a.Lat-lat)*110.57
		bx, by := (b.Lon-lon)*cosLat*111.32, (b.Lat-lat)*110.57
		dx, dy := bx-ax, by-ay
		l2 := dx*dx + dy*dy
		t := 0.0
		if l2 > 0 {
			t = math.Max(0, math.Min(1, -(ax*dx+ay*dy)/l2))
		}
		px, py := ax+t*dx, ay+t*dy
		d2 := px*px + py*py
		if d2 < bestRawDist2 {
			bestRawDist2 = d2
		}
		dKm := math.Sqrt(d2)
		segBrg := bearing(a.Lat, a.Lon, b.Lat, b.Lon)
		score := dKm
		if hasBrg {
			if ad := movAngleDiff(brg, segBrg); ad > 100 {
				score += 0.60
			} else if ad > 60 {
				score += 0.15
			}
		}
		if score < bestScore {
			bestScore = score
			bestSegDist2 = d2
			bestKm = a.Km + t*(b.Km-a.Km)
			bestSegBrg = segBrg
		}
	}
	if bestRawDist2 > 4.0 { // > 2 km away from route
		return 0, 0, 0, false
	}
	return bestKm, math.Sqrt(bestSegDist2), bestSegBrg, true
}

// movBearingNear is the route heading at the stop nearest (lat, lon).
func movBearingNear(rt movRoute, lat, lon float64) float64 {
	if len(rt.Stops) < 2 {
		return 0
	}
	best, bd := 0, 1e18
	for i, st := range rt.Stops {
		d := (st.Lat-lat)*(st.Lat-lat) + (st.Lon-lon)*(st.Lon-lon)
		if d < bd {
			bd, best = d, i
		}
	}
	a := rt.Stops[best]
	b := rt.Stops[best]
	if best+1 < len(rt.Stops) {
		b = rt.Stops[best+1]
	} else if best > 0 {
		a = rt.Stops[best-1]
	}
	return bearing(a.Lat, a.Lon, b.Lat, b.Lon)
}

// anyMeasured reports whether any vehicle in the list carries measured GPS
// (isRealTime), used to mark a mixed Moventis/AMB line honestly.
func anyMeasured(vs []any) bool {
	for _, v := range vs {
		if o, _ := v.(*Obj); o != nil && truthy(o.Get("isRealTime")) {
			return true
		}
	}
	return false
}
