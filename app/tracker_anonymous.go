package main

// Vehicles without a number: which one of a moment ago each is.

import (
	"math"
	"regexp"
	"strings"
)

var reNonAlnumLower = regexp.MustCompile(`[^a-z0-9]`)

func cleanAlnum(v any) string {
	return reNonAlnumLower.ReplaceAllLiteralString(jsLower(jsString(or(v, ""))), "")
}

// matchVehicleToRouteIndex picks a vehicle's direction (0 = Anada, 1 = Tornada).
func (t *MataroTracker) matchVehicleToRouteIndex(v *Obj, routes []*Obj) int {
	if len(routes) <= 1 {
		return 0
	}
	if d := v.Get("direction"); !isNullish(d) && d != "" {
		p := parseIntJS(d)
		if !math.IsNaN(p) && p >= 0 && p < float64(len(routes)) {
			return int(p)
		}
	}
	cleanDir := cleanAlnum(v.Get("directionName"))
	cleanDest := cleanAlnum(v.Get("destination"))

	for i, r := range routes {
		cr := cleanAlnum(r.Get("name"))
		if cleanDir != "" && cr != "" && cleanDir == cr {
			return i
		}
	}
	for i, r := range routes {
		parts := strings.Split(jsString(or(r.Get("name"), "")), "-")
		dp := ""
		if len(parts) > 1 && parts[1] != "" {
			dp = parts[1]
		} else if parts[0] != "" {
			dp = parts[0]
		}
		dp = reNonAlnumLower.ReplaceAllLiteralString(jsLower(dp), "")
		if cleanDest != "" && dp != "" && (strings.Contains(dp, cleanDest) || strings.Contains(cleanDest, dp)) {
			return i
		}
	}
	for i, r := range routes {
		cr := cleanAlnum(r.Get("name"))
		if cleanDir != "" && cr != "" && (strings.Contains(cleanDir, cr) || strings.Contains(cr, cleanDir)) {
			return i
		}
	}

	vLat, okLat := pickCoord(v.Get("lat"), v.Get("latitude"))
	vLon, okLon := pickCoord(v.Get("lon"), v.Get("longitude"))
	if okLat && okLon {
		best := 0
		minD := math.Inf(1)
		p := LatLon{n0(vLat), n0(vLon)}
		for i, r := range routes {
			coords := t.routeCoords(r)
			if len(coords) < 2 {
				continue
			}
			snap := snapPointToPolyline(p, coords)
			dist := snap.Dist
			if vb := v.Get("bearing"); !isNullish(vb) {
				diff := math.Abs(math.Mod(jsNumber(vb)-snap.Bearing+540, 360) - 180)
				if diff > 100 {
					dist += 1200
				}
			}
			if dist < minD {
				minD = dist
				best = i
			}
		}
		return best
	}
	return 0
}

// isAnonymousVehicle: a fix the operator never identified ("Bus", empty...).
func (t *MataroTracker) isAnonymousVehicle(v *Obj) bool {
	if v == nil {
		return true
	}
	raw := ""
	if !v.IsNullish("vehicleId") {
		raw = jsTrim(jsString(v.Get("vehicleId")))
	}
	if raw == "" {
		return true
	}
	l := jsLower(raw)
	return l == "bus" || l == "vehicle" || l == "unknown"
}

// stitchAnonymousVehicles gives anonymous fixes the id of a recently seen bus.
func (t *MataroTracker) stitchAnonymousVehicles(live []any, lineID string, routes []*Obj, now float64) []any {
	if len(live) == 0 {
		return live
	}
	hasAnon := false
	for _, x := range live {
		if t.isAnonymousVehicle(asObj(x)) {
			hasAnon = true
			break
		}
	}
	if !hasAnon {
		return live
	}
	activeKnown := map[string]bool{}
	for _, x := range live {
		v := asObj(x)
		if !t.isAnonymousVehicle(v) {
			activeKnown[jsTrim(jsString(v.Get("vehicleId")))] = true
		}
	}
	type cand struct {
		vehicleID  string
		obj        *Obj
		elapsedSec float64
	}
	var cands []cand
	for _, vID := range t.vehicleHistory.Keys() {
		hv, _ := t.vehicleHistory.Get(vID)
		hist := hv.(*Obj)
		clean := jsTrim(vID)
		if clean == "" || t.isAnonymousVehicle(O("vehicleId", clean)) {
			continue
		}
		if strings.HasPrefix(clean, "EST_") || truthy(hist.Get("isGhostVehicle")) || truthy(hist.Get("isTheoretical")) {
			continue
		}
		if jsString(hist.Get("lineId")) != lineID {
			continue
		}
		if activeKnown[clean] {
			continue
		}
		elapsed := (now - jsNumber(or(hist.Get("lastSeen"), 0.0))) / 1000
		if math.Abs(elapsed) <= 90 {
			cands = append(cands, cand{clean, O(
				"vehicleId", clean,
				"direction", hist.Get("direction"),
				"lat", hist.Get("lat"),
				"lon", hist.Get("lon"),
				"bearing", hist.Get("bearing"),
				"speedKmh", hist.Get("speedKmh"),
				"delayMins", hist.Get("delayMins"),
				"lineName", hist.Get("lineName"),
				"directionName", hist.Get("directionName"),
				"origin", hist.Get("origin"),
				"destination", hist.Get("destination"),
			), math.Max(0, elapsed)})
		}
	}
	if len(cands) == 0 {
		return live
	}
	claimed := map[string]bool{}
	for idx, x := range live {
		anon := asObj(x)
		if !t.isAnonymousVehicle(anon) {
			continue
		}
		aLat, okLat := pickCoord(anon.Get("lat"), anon.Get("latitude"))
		aLon, okLon := pickCoord(anon.Get("lon"), anon.Get("longitude"))
		if !okLat || !okLon {
			continue
		}
		anonDir := t.matchVehicleToRouteIndex(anon, routes)
		var best *cand
		bestScore := math.Inf(1)
		for i := range cands {
			c := &cands[i]
			if claimed[c.vehicleID] {
				continue
			}
			cLat, cLon, okCand := validCoordPair(c.obj.Get("lat"), c.obj.Get("lon"))
			if !okCand {
				continue
			}
			dist := distM(cLat, cLon, aLat, aLon)
			if dist > math.Max(400, (c.elapsedSec+15)*22) {
				continue
			}
			dirMatch := true
			if d := c.obj.Get("direction"); !isNullish(d) {
				dirMatch = jsString(d) == numToString(float64(anonDir))
			}
			score := dist
			if !dirMatch {
				score += 2500
			}
			if score < bestScore {
				bestScore = score
				best = c
			}
		}
		if best == nil {
			continue
		}
		b := best.obj
		claimed[best.vehicleID] = true
		activeKnown[best.vehicleID] = true
		if anon.fleetSnapshot {
			anon = anon.Clone()
			live[idx] = anon
		}
		anon.Set("vehicleId", best.vehicleID)
		anon.Set("stitchedFromHistory", true)
		for _, k := range []string{"lineName", "directionName", "origin", "destination"} {
			if !truthy(anon.Get(k)) && truthy(b.Get(k)) {
				anon.Set(k, b.Get(k))
			}
		}
		pick := func(k string) any {
			if !anon.IsUndef(k) {
				return anon.Get(k)
			}
			return b.Get(k)
		}
		prev, _ := t.vehicleHistory.Get(best.vehicleID)
		h := O()
		if po, ok := prev.(*Obj); ok {
			h = po.Clone()
		}
		h.Set("vehicleId", best.vehicleID)
		h.Set("lineId", lineID)
		h.Set("direction", numToString(float64(anonDir)))
		h.Set("lat", aLat)
		h.Set("lon", aLon)
		h.Set("bearing", pick("bearing"))
		h.Set("speedKmh", pick("speedKmh"))
		h.Set("delayMins", pick("delayMins"))
		h.Set("lastSeen", now)
		h.Set("directionName", or(anon.Get("directionName"), b.Get("directionName")))
		h.Set("origin", or(anon.Get("origin"), b.Get("origin")))
		h.Set("destination", or(anon.Get("destination"), b.Get("destination")))
		t.vehicleHistory.Set(best.vehicleID, h)
		t.vehicleHistory.Delete("Bus")
		t.vehicleHistory.Delete("bus")
	}
	return live
}
