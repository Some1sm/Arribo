package main

// When a bus on its way comes to a stop.

import (
	"math"
)

// estimateArrivalsForStop estimates ETAs from live positions along the route.
// ok is false where the source would reject (an unparseable date).
func (t *MataroTracker) estimateArrivalsForStop(stopID, lineID any, existing []any, opts *Obj) ([]any, bool) {
	sID := t.normalizeStopId(stopID)
	cleanLineID := ""
	if truthy(lineID) {
		cleanLineID = t.normalizeLineId(lineID)
	}
	existingIDs := map[string]bool{}
	for _, x := range existing {
		if v := asObj(x).Get("vehicleId"); truthy(v) {
			existingIDs[jsString(v)] = true
		}
	}
	estimated := []any{}

	var targetLineIDs []string
	if cleanLineID != "" {
		targetLineIDs = []string{cleanLineID}
	} else if info := t.stopObj(sID); info != nil {
		for _, l := range objList(info.Get("lineas")) {
			targetLineIDs = append(targetLineIDs, jsString(l.Get("id")))
		}
	}
	if len(targetLineIDs) == 0 {
		for _, l := range t.linesData {
			targetLineIDs = append(targetLineIDs, jsString(l.Get("id")))
		}
	}

	targetMs, ok := optionDate(opts)
	if !ok {
		return nil, false
	}
	now := float64(targetMs)
	net := getNetworkTime(targetMs)
	currentSec := float64(net.Hour*3600 + net.Minute*60 + net.Second)
	dayType := resolveDayType(targetMs).DayType

	for _, lID := range targetLineIDs {
		routes := t.routes(lID)
		if len(routes) == 0 {
			continue
		}
		var live []any
		if d := t.getLineDetails(lID, "both", opts); d != nil {
			if a, ok := d.Get("activeBuses").([]any); ok {
				live = a
			}
		}
		if len(live) == 0 {
			if !truthy(opts.Get("skipSiri")) {
				if ref, err := t.w.siri.getLiveVehicles(lID); err == nil && ref != nil {
					live = t.stitchAndFilterAnonymousVehicles(append([]any(nil), (*ref)...), lID, routes, now)
				}
			}
			if len(live) == 0 {
				if mataro := t.mataroFlightRecorderVehicles(lID); len(mataro) > 0 {
					live = mataro
				} else {
					// Keep history-derived fallback buses local without mutating the shared SIRI cache.
					live = t.vehicleHistoryFallback(lID, now, 600000)
				}
			}
		}
		if len(live) == 0 {
			continue
		}
		lineInfo := t.lineInfo(lID)
		if lineInfo == nil {
			lineInfo = O("name", "Línia "+lID)
		}

		for routeIdx, route := range routes {
			routeStops := objList(or(route.Get("stops"), []any{}))
			targetIdx := t.stopIndexIn(route, sID)
			if targetIdx == -1 {
				continue
			}
			dirKeyRoute := jsString(or(route.Get("id"), float64(routeIdx)))
			dirSched := getDirectionScheduleOn(lID, dirKeyRoute, dayType, "", targetMs)
			routeTravelSec := 1800.0
			lastDepSec := 0.0
			var lastDur float64
			if dirSched != nil {
				routeTravelSec = travelSecOf(dirSched)
				if len(dirSched.Departures) > 0 {
					lastDepSec = timeStringToSeconds(dirSched.Departures[len(dirSched.Departures)-1])
				} else if truthy(dirSched.LastTrip) {
					lastDepSec = timeStringToSeconds(jsString(dirSched.LastTrip))
				}
				if len(dirSched.Trips) > 0 {
					var nn []float64
					for _, x := range dirSched.Trips[len(dirSched.Trips)-1].S {
						if isFinite(x) {
							nn = append(nn, x)
						}
					}
					if len(nn) >= 2 {
						if d := nn[len(nn)-1] - nn[0]; d > 0 {
							lastDur = d
						}
					}
				}
			}
			dur := lastDur
			if dur == 0 {
				dur = routeTravelSec
			}
			if lastDepSec > 0 && currentSec > lastDepSec+dur+900 {
				continue
			}

			target := routeStops[targetIdx]
			coords, coordsTable := t.routePolyTable(route)
			targetLat := stopCoord(target, "latitude", "lat")
			targetLon := stopCoord(target, "longitude", "lon")
			hasGeom := len(coords) >= 2
			var targetAlong float64
			var startSnap SnapResult
			if hasGeom {
				start := coords[0]
				startSnap = SnapResult{Lat: round6(start.Lat), Lon: round6(start.Lon), Index: 0}
				tl, to := parseFloatJS(targetLat), parseFloatJS(targetLon)
				if !isFinite(tl) {
					tl = start.Lat
				}
				if !isFinite(to) {
					to = start.Lon
				}
				targetSnap := snapPointToPolyline(LatLon{n0(tl), n0(to)}, coords)
				targetAlong = calculatePolylineDistanceBetweenSnaps(coords, startSnap, targetSnap)
				// Where the route runs beside itself, use the pass this stop is served on.
				targetAlong = stopAlongOnPass(targetIdx, targetAlong, targetSnap, routeStops, coords, coordsTable.Cum)
			}

			for _, x := range live {
				veh := asObj(x)
				if existingIDs[jsString(veh.Get("vehicleId"))] && truthy(veh.Get("vehicleId")) || isSyntheticDeparture(veh) {
					continue // nobody saw a timetable-only bus: its time is the timetable's
				}
				vehRouteIdx := t.matchVehicleToRouteIndex(veh, routes)
				d := veh.Get("direction")
				same := (!isNullish(d) && jsString(d) == dirKeyRoute) || vehRouteIdx == routeIdx
				if !same {
					continue
				}
				effLat := any(latOf(veh))
				effLon := any(lonOf(veh))
				elapsed := math.Max(0, (now-jsNumber(or(fixAtOf(veh, true), or(veh.Get("lastSeen"), now))))/1000)
				var snapped passSnap
				hasSnap := false
				if elapsed > 15 && elapsed <= 600 && !t.movedSinceSeen(veh) {
					if est, ok := lostBusPosition(veh, elapsed, reportedSpeedOr(veh, 25), coords); ok {
						effLat, effLon = est.Lat, est.Lon
						snapped, hasSnap = estimatedPass(est, coords, coordsTable.Cum), true
					}
				}
				if !hasSnap {
					snapped = snapToRoutePass(ptAny(effLat, effLon), veh.Get("bearing"), coords, coordsTable.Cum)
				}
				near := t.findSegmentOnPass(snapped.Lat, snapped.Lon, routeStops, coords, coordsTable.Cum, snapped.Along, snapped.Ambiguous)
				vehStopIdx := math.Max(0, jsNumber(or(near.Get("fromSeq"), 1.0))-1)
				var remainingMeters, remainingStops float64
				if hasGeom {
					busAlong := calculatePolylineDistanceBetweenSnaps(coords, startSnap, snapped.SnapResult)
					remainingMeters = targetAlong - busAlong
					remainingStops = math.Max(0, float64(targetIdx)-vehStopIdx)
				} else {
					remainingStops = math.Max(0, float64(targetIdx)-vehStopIdx)
					if vehStopIdx <= float64(targetIdx) {
						tl, to := jsNumber(effLat), jsNumber(effLon)
						if f, ok := targetLat.(float64); ok && isFinite(f) {
							tl = f
						}
						if f, ok := targetLon.(float64); ok && isFinite(f) {
							to = f
						}
						remainingMeters = distM(snapped.Lat, snapped.Lon, tl, to)
					}
				}
				upstream := vehStopIdx <= float64(targetIdx)
				if hasGeom {
					upstream = remainingMeters > -passedStopToleranceM
				}
				if !upstream {
					continue
				}
				speedMps := math.Max(4.5, jsNumber(or(veh.Get("speedKmh"), 22.0))/3.6)
				transit := jsRound(math.Max(0, remainingMeters)/speedMps) + remainingStops*25
				if vehStopIdx == 0 && atTerminus(snapped.Lat, snapped.Lon, routeStops[0]) && (jsNumber(veh.Get("speedKmh")) <= 5 || truthy(veh.Get("isTerminalLayover"))) {
					if dirSched != nil && dirSched.Departures != nil {
						for _, tr := range dirSched.Departures {
							if timeStringToSeconds(tr) >= currentSec-60 {
								wait := math.Max(0, timeStringToSeconds(tr)-currentSec)
								transit = math.Max(transit, wait+transit)
								break
							}
						}
					}
				}
				minutesAway := math.Max(0, jsRound(transit/60))
				if !(minutesAway <= 45) {
					continue
				}
				arrMs := int64(now + minutesAway*60000)
				dm := veh.Get("delayMins")
				isDelayed := !isNullish(dm) && jsNumber(dm) >= 2
				var badge string
				switch {
				case isDelayed:
					badge = "+" + numToString(jsNumber(dm)) + " min retard"
				case truthy(veh.Get("isEstimated")):
					badge = jsString(or(veh.Get("delayBadgeText"), "⚡ En ruta (Estimat)"))
				case jsNumber(dm) > 0:
					badge = "+" + jsString(dm) + " min retard"
				default:
					badge = "⚡ En ruta (Bus #" + jsString(veh.Get("vehicleId")) + ")"
				}
				var rawDest any
				if len(routeStops) > 0 {
					rawDest = routeStops[len(routeStops)-1].Get("name")
				}
				rawDest = or(rawDest, route.Get("name"))
				dest := jsTrim(reDestSuffixTrail.ReplaceAllLiteralString(jsTrim(jsString(or(rawDest, ""))), ""))
				var delayV any
				if numberIsFinite(dm) {
					delayV = dm
				}
				status := "estimated"
				if isDelayed {
					status = "delayed"
				}
				iso := isoString(arrMs)
				estimated = append(estimated, O(
					"lineId", lID,
					"lineName", lineInfo.Get("name"),
					"directionId", dirKeyRoute,
					"directionName", route.Get("name"),
					"destination", dest,
					"vehicleId", veh.Get("vehicleId"),
					"distanceFromStop", numToString(jsRound(remainingMeters))+"m",
					"departureTime", formatTimeToTimezone(arrMs, true),
					"expectedIso", iso,
					"aimedIso", iso,
					"minutesAway", minutesAway,
					"formattedStatus", formattedMinutes(minutesAway),
					"delayMins", delayV,
					"delayBadgeText", badge,
					"delayStatus", status,
					"isRealTime", false,
					"isEstimated", true,
					"freshness", O("source", "position", "fetchedAt", now, "observedAt", or(objGet(veh.Get("freshness"), "observedAt"), nil)),
					"isUpstreamDirect", true,
					"busCoords", O("lat", effLat, "lon", effLon),
				))
				existingIDs[jsString(veh.Get("vehicleId"))] = true
			}
		}
	}
	return estimated, true
}
