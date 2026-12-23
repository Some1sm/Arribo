package main

import (
	"math"
	"slices"
)

// getLineCongestion colours route segments by the speed of nearby buses. A
// segment with no bus near is "unknown": nobody measured a speed there.
func (t *MataroTracker) getLineCongestion(lineID, direction any) *Obj {
	lID := reLeadingLInsens.ReplaceAllLiteralString(jsString(lineID), "")
	dirIdx := int(parseIntOr(or(direction, "0"), 0))
	routes := t.routes(lID)
	var route *Obj
	if dirIdx >= 0 && dirIdx < len(routes) && routes[dirIdx] != nil {
		route = routes[dirIdx]
	} else if len(routes) > 0 {
		route = routes[0]
	}
	if route == nil || !truthy(route.Get("coords")) || jsNumber(objGet(route.Get("coords"), "length")) < 2 {
		return O("lineId", lID, "direction", numToString(float64(dirIdx)), "segments", []any{})
	}
	vehicles := append([]any{}, t.w.fr.getLineVehicles("L"+lID)...)
	vehicles = append(vehicles, t.fetchLiveVehicles(lID)...)
	polyline := polylinePairs(route)
	stops := objList(or(route.Get("stops"), []any{}))
	sc := float64(len(stops) - 1)
	if sc == 0 {
		sc = 8
	}
	segCount := int(math.Max(4, math.Min(12, sc)))
	step := max(1, len(polyline)/segCount)
	segments := []any{}
	for i := 0; i < segCount; i++ {
		start := i * step
		end := min(len(polyline), (i+1)*step+1)
		if i == segCount-1 {
			end = len(polyline)
		}
		if start > end {
			start = end
		}
		coords := polyline[start:end]
		if len(coords) < 2 {
			continue
		}
		mid := coords[len(coords)/2]
		speed := 0.0
		var delay any = 0.0
		found := false
		for _, x := range vehicles {
			v := asObj(x)
			vLat := v.Get("lat")
			if isUndef(vLat) {
				vLat = v.Get("latitude")
			}
			vLon := v.Get("lon")
			if isUndef(vLon) {
				vLon = v.Get("longitude")
			}
			if isUndef(vLat) || isUndef(vLon) {
				continue
			}
			if distAny(vLat, vLon, mid[0], mid[1]) < 500 {
				sv := v.Get("speedKmh")
				if isUndef(sv) {
					sv = v.Get("speed")
				}
				spd := jsNumber(sv)
				if isFinite(spd) && spd >= 0 {
					speed = spd
					rd := v.Get("delayMinutes")
					if isUndef(rd) {
						rd = v.Get("delayMins")
					}
					if isFinite(jsNumber(rd)) {
						delay = jsNumber(rd)
					} else {
						delay = nil
					}
					found = true
					break
				}
			}
		}
		dNum, dOK := delay.(float64)
		status, color, label := "fluid", "#10b981", "Fluid"
		switch {
		case !found:
			status, color, label = "unknown", "#94a3b8", "Sense dades"
		case speed < 10 || (dOK && dNum >= 4):
			status, color, label = "congested", "#ef4444", "Molt lent"
		case speed < 20 || (dOK && dNum >= 2):
			status, color, label = "moderate", "#f59e0b", "Lent"
		}
		var avgSpeed any
		if found {
			avgSpeed = jsRound(speed)
		}
		segments = append(segments, O(
			"segmentIndex", float64(i),
			"status", status,
			"color", color,
			"label", label,
			"avgSpeedKmh", avgSpeed,
			"delayMins", jsRound(dNum),
			"hasLiveVehicle", found,
			"coords", slices.Clone(coords),
		))
	}
	return O(
		"lineId", lID,
		"lineCode", "L"+lID,
		"direction", numToString(float64(dirIdx)),
		"segmentsCount", float64(len(segments)),
		"segments", segments,
	)
}
