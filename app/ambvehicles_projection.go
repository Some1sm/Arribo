package main

import (
	"math"
	"sync/atomic"
	"time"
)

const (
	ambDedupKm      = 6.0 // suppress Moventis stop-prediction estimate within this haversine radius of an AMB bus
	ambDedupAheadKm = 8.5 // suppress Moventis stop-prediction estimate up to this far ahead along-route of an AMB bus
)

type movLineDirKey struct {
	code  string
	dirID int
}

type ambDedupPt struct {
	lat, lon float64
	km       float64
	hasKm    bool
}

func movIsDupOfAMB(elat, elon float64, rt *movRoute, pts []ambDedupPt) bool {
	if len(pts) == 0 {
		return false
	}
	estKm, hasEstKm := 0.0, false
	if rt != nil {
		estKm, hasEstKm = movKmNear(*rt, elat, elon)
	}
	for _, pt := range pts {
		if haversineKm(elat, elon, pt.lat, pt.lon) <= ambDedupKm {
			return true
		}
		// Stop-prediction estimates use a conservative cruise speed and
		// age between poll cycles, which can place them several km ahead
		// of the real GPS bus on interurban corridors like C-10.
		if hasEstKm && pt.hasKm && estKm >= pt.km && estKm-pt.km <= ambDedupAheadKm {
			return true
		}
	}
	return false
}

// movVehiclesWithAMBSummary counts followed-line Moventis + AMB buses using
// the same staleness, route-matching, bounding-box, and AMB deduplication
// rules as movVehiclesWithAMB without allocating per-vehicle *Obj maps or
// running delay estimation.
func movVehiclesWithAMBSummary(s *movStatic, lineIDs []int, preds map[[3]int]movPrediction, now time.Time, box *trainBox, countsByLine map[string]int) feedVehicleCounts {
	var counts feedVehicleCounts
	if s == nil {
		return counts
	}

	var ambCoords map[movLineDirKey][]ambDedupPt
	var routeByLineDir map[movLineDirKey]*movRoute
	if p := ambVehLive.Load(); p != nil {
		if snap := p.snap.Load(); snap != nil && now.Sub(snap.At) <= ambVehMaxAge {
			for _, id := range lineIDs {
				line := s.Lines[id]
				if line.Code == "" {
					continue
				}
				vs := snap.ByLine[ambNormLine(line.Code)]
				if len(vs) == 0 {
					continue
				}
				if routeByLineDir == nil {
					routeByLineDir = make(map[movLineDirKey]*movRoute, len(lineIDs)*2)
					ambCoords = make(map[movLineDirKey][]ambDedupPt, len(lineIDs)*2)
					for _, rid := range lineIDs {
						rcode := s.Lines[rid].Code
						if rcode == "" {
							continue
						}
						routes := s.Routes[rid]
						for i := range routes {
							rt := &routes[i]
							dirKey := movLineDirKey{code: rcode, dirID: movDirectionOf(routes, rt.Trayecto)}
							if _, exists := routeByLineDir[dirKey]; !exists {
								routeByLineDir[dirKey] = rt
							}
						}
					}
				}
				for _, v := range vs {
					res, ok := ambResolveVeh(s, id, line, v, snap.At, now)
					if !ok {
						continue
					}
					key := movLineDirKey{code: line.Code, dirID: res.dirID}
					pt := ambDedupPt{lat: res.lat, lon: res.lon}
					if rt := routeByLineDir[key]; rt != nil {
						if km, hasKm := movKmNear(*rt, pt.lat, pt.lon); hasKm {
							pt.km = km
							pt.hasKm = true
						}
					}
					ambCoords[key] = append(ambCoords[key], pt)
					if box != nil && !box.has(res.lat, res.lon) {
						continue
					}
					counts.Total++
					if res.isLive {
						counts.LiveGps++
					} else {
						counts.Estimated++
					}
					if countsByLine != nil && res.code != "" {
						countsByLine[res.code]++
					}
				}
			}
		}
	}

	movEstimateWalk(s, lineIDs, preds, now, func(c *movEstCandidate) {
		if len(ambCoords) > 0 {
			key := movLineDirKey{code: c.lineCode, dirID: c.dirID}
			if pts := ambCoords[key]; len(pts) > 0 && movIsDupOfAMB(c.lat, c.lon, routeByLineDir[key], pts) {
				return
			}
		}
		if box != nil && !box.has(c.lat, c.lon) {
			return
		}
		counts.Total++
		counts.Estimated++
		if countsByLine != nil && c.lineCode != "" {
			countsByLine[c.lineCode]++
		}
	})

	return counts
}

// movVehiclesWithAMB returns the followed lines' buses: AMB's real GPS (or
// route-snapped dead-reckoning continuation from its last GPS) per
// (line, direction), falling back to moventis.es estimated buses for any
// line or direction AMB does not cover.
func movVehiclesWithAMB(s *movStatic, lineIDs []int, preds map[[3]int]movPrediction, now time.Time) []any {
	est := movEstimate(s, lineIDs, preds, now)
	if s == nil {
		return est
	}
	p := ambVehLive.Load()
	if p == nil {
		return est
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return est
	}
	ambCoords := map[[2]string][]ambDedupPt{}
	routeByLineDir := map[[2]string]*movRoute{}
	for _, id := range lineIDs {
		code := s.Lines[id].Code
		if code == "" {
			continue
		}
		for i := range s.Routes[id] {
			rt := &s.Routes[id][i]
			dirKey := [2]string{code, numToString(float64(movDirectionOf(s.Routes[id], rt.Trayecto)))}
			if _, exists := routeByLineDir[dirKey]; !exists {
				routeByLineDir[dirKey] = rt
			}
		}
	}
	var ambOut []any
	for _, id := range lineIDs {
		line := s.Lines[id]
		if line.Code == "" {
			continue
		}
		vs := snap.ByLine[ambNormLine(line.Code)]
		if len(vs) == 0 {
			continue
		}
		for _, v := range vs {
			obj := ambVehicleJSONWithPreds(s, id, line, v, preds, snap.At, now)
			if obj == nil {
				continue
			}
			key := [2]string{line.Code, jsString(obj.Get("directionId"))}
			pt := ambDedupPt{lat: obj.Num("lat"), lon: obj.Num("lon")}
			if rt := routeByLineDir[key]; rt != nil {
				if km, ok := movKmNear(*rt, pt.lat, pt.lon); ok {
					pt.km = km
					pt.hasKm = true
				}
			}
			ambCoords[key] = append(ambCoords[key], pt)
			ambOut = append(ambOut, obj)
		}
	}
	if len(ambOut) == 0 {
		return est
	}
	out := make([]any, 0, len(est)+len(ambOut))
	for _, e := range est {
		o, _ := e.(*Obj)
		if o == nil {
			out = append(out, e)
			continue
		}
		key := [2]string{jsString(o.Get("lineCode")), jsString(o.Get("directionId"))}
		pts := ambCoords[key]
		if !movIsDupOfAMB(o.Num("lat"), o.Num("lon"), routeByLineDir[key], pts) {
			out = append(out, e)
		}
	}
	return append(out, ambOut...)
}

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
func ambResolveVeh(s *movStatic, id int, line movLine, v ambVeh, snapAt, now time.Time) (ambResolvedVeh, bool) {
	obsAt := v.ObservedAt
	if obsAt.IsZero() {
		obsAt = snapAt
	}
	age := now.Sub(obsAt)
	if age > ambVehCarryMax {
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
		// Extrapolate smoothly forward along the route from the last known GPS,
		// unless the bus was already stationary before AMB dropped it.
		if rt == nil || len(rt.Stops) < 2 {
			return ambResolvedVeh{}, false
		}
		if stationaryBeforeDrop > 2*time.Minute {
			return ambResolvedVeh{}, false
		}
		startKm, _, _, ok := movKmNearDir(*rt, v.Lat, v.Lon, v.Bearing, v.HasBearing)
		if !ok {
			return ambResolvedVeh{}, false
		}
		if startKm <= rt.Stops[0].Km+0.15 || startKm >= rt.Stops[len(rt.Stops)-1].Km-0.15 {
			return ambResolvedVeh{}, false
		}
		speedKmh := v.SpeedKmh
		if speedKmh <= 0 {
			speedKmh = movDefaultSpeedKmh
		}
		speedKmh = math.Max(12, math.Min(55, speedKmh))
		// Subtract a small 20 s buffer so we don't jump ahead the instant a ping lags.
		advanceSec := math.Max(0, age.Seconds()-20)
		projKm := startKm + speedKmh*(advanceSec/3600)
		endKm := rt.Stops[len(rt.Stops)-1].Km
		if projKm > endKm+0.25 {
			return ambResolvedVeh{}, false // projected past terminus: trip finished
		}
		if projKm > endKm {
			projKm = endKm
		}
		lat, lon, bearingVal = movAt(*rt, projKm)
		hasBearing = true
		posSource = "gps_extrapolated"
	} else if rt != nil && len(rt.Stops) >= 2 && stationaryDur > 2*time.Minute {
		atStart := haversineKm(lat, lon, rt.Stops[0].Lat, rt.Stops[0].Lon) <= 0.15
		atEnd := haversineKm(lat, lon, rt.Stops[len(rt.Stops)-1].Lat, rt.Stops[len(rt.Stops)-1].Lon) <= 0.15
		if atStart || atEnd {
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
	res, ok := ambResolveVeh(s, id, line, v, snapAt, now)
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
	var toStop any = nil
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
		if km, _, _, ok := movKmNearDir(*rt, lat, lon, v.Bearing, v.HasBearing); ok {
			busKm = km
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
				toStop = strOrNil(rt.Stops[idx+1].Name)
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
		"lineName", strOrNil(line.Name),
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

var (
	ambResolveMatchCalls atomic.Int64
	ambProfileDistCalls  atomic.Int64
	ambBearingScanCalls  atomic.Int64
)

// ambBearingNearProfile estimates the road heading near (lat, lon) using the
// AMB GTFS line profile's geometry (or stop sequence).
func ambBearingNearProfile(d *rtLineDirection, lat, lon float64) float64 {
	ambBearingScanCalls.Add(1)
	if d == nil {
		return 0
	}
	if len(d.Geometry) >= 2 {
		best, bd := 0, 1e18
		for i, pt := range d.Geometry {
			dist := (pt[0]-lat)*(pt[0]-lat) + (pt[1]-lon)*(pt[1]-lon)
			if dist < bd {
				bd, best = dist, i
			}
		}
		a, b := d.Geometry[best], d.Geometry[best]
		if best+1 < len(d.Geometry) {
			b = d.Geometry[best+1]
		} else if best > 0 {
			a = d.Geometry[best-1]
		}
		return bearing(a[0], a[1], b[0], b[1])
	}
	if len(d.Stops) >= 2 {
		best, bd := 0, 1e18
		for i, st := range d.Stops {
			dist := (st.Lat-lat)*(st.Lat-lat) + (st.Lon-lon)*(st.Lon-lon)
			if dist < bd {
				bd, best = dist, i
			}
		}
		a, b := d.Stops[best], d.Stops[best]
		if best+1 < len(d.Stops) {
			b = d.Stops[best+1]
		} else if best > 0 {
			a = d.Stops[best-1]
		}
		return bearing(a.Lat, a.Lon, b.Lat, b.Lon)
	}
	return 0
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
			for _, pt := range d.Geometry {
				if dist := haversineKm(lat, lon, pt[0], pt[1]); dist < best {
					best = dist
				}
			}
		}
	}
	return best
}
