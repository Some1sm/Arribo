package main

// AMB GPS stop-departure fallback, upstream delay propagation, and turnaround
// hint synthesis for Moventis line views.

import (
	"math"
	"strconv"
	"time"
)

// movAmbGpsStopDeps estimates stop departures from live AMB GPS buses when
// Moventis's per-stop prediction feed has no live slot for them.
func movAmbGpsStopDeps(p *movPoller, id int, code string, stopNum int, routes []movRoute, claimed []movClaimed, now time.Time) ([]any, []movClaimed) {
	ap := ambVehLive.Load()
	if ap == nil {
		return nil, nil
	}
	asnap := ap.snap.Load()
	if asnap == nil || now.Sub(asnap.At) > ambVehMaxAge {
		return nil, nil
	}
	vs := ambByLineLookup(asnap.ByLine, code)
	if len(vs) == 0 {
		return nil, nil
	}
	var out []any
	var newClaimed []movClaimed
	for _, v := range vs {
		obsAt := v.ObservedAt
		if obsAt.IsZero() {
			obsAt = asnap.At
		}
		age := now.Sub(obsAt)
		if age > ambVehMaxAge {
			continue
		}
		var rt *movRoute
		for i := range routes {
			if routes[i].Trayecto == v.Dir {
				rt = &routes[i]
				break
			}
		}
		if rt == nil && len(routes) > 0 {
			bestKm := 1.5
			for i := range routes {
				cand := &routes[i]
				for _, st := range cand.Stops {
					if d := haversineKm(v.Lat, v.Lon, st.Lat, st.Lon); d < bestKm {
						bestKm = d
						rt = cand
					}
				}
			}
		}
		if rt == nil || len(rt.Stops) < 2 {
			continue
		}
		stopIdx := -1
		for i, st := range rt.Stops {
			if st.ID == stopNum {
				stopIdx = i
				break
			}
		}
		if stopIdx < 0 {
			continue
		}
		busKm, ok := movKmNear(*rt, v.Lat, v.Lon)
		if !ok {
			continue
		}
		// Skip buses sitting in layover at the origin terminus.
		if busKm <= rt.Stops[0].Km+0.15 && !v.MoveAt.IsZero() && now.Sub(v.MoveAt) > 2*time.Minute {
			continue
		}
		remKm := rt.Stops[stopIdx].Km - busKm
		if remKm < -passedStopToleranceM/1000.0 {
			continue
		}
		remKm = math.Max(0, remKm)
		stopsBetween := 0
		for i := 0; i < stopIdx; i++ {
			if rt.Stops[i].Km > busKm+0.05 {
				stopsBetween++
			}
		}
		speedKmh := v.SpeedKmh
		if speedKmh < 12 || speedKmh > 65 {
			speedKmh = movDefaultSpeedKmh
		}
		speedKmh = math.Max(18, math.Min(50, speedKmh))
		etaSec := (remKm/speedKmh)*3600 + float64(stopsBetween)*15 - math.Max(0, age.Seconds())
		if etaSec < 0 {
			etaSec = 0
		}
		if etaSec > 90*60 {
			continue
		}
		at := now.Add(time.Duration(etaSec) * time.Second)
		dirStr := numToString(float64(movDirectionOf(routes, rt.Trayecto)))
		matched, hasMatch, sTime, aIso, dMins, dStatus, dBadge, dSource := movEstimateDelay(p, id, stopNum, dirStr, routes, at, now, nil)
		claimAt := at
		if hasMatch {
			claimAt = matched
		}
		if movTimeClaimed(dirStr, claimAt, claimed) || movTimeClaimed(dirStr, claimAt, newClaimed) {
			continue
		}
		newClaimed = append(newClaimed, movClaimed{dir: dirStr, at: claimAt})
		out = append(out, O(
			"tripId", nil,
			"vehicleId", strOrNil(v.VehID),
			"destination", strOrNil(movCleanDest(rt.Dest, rt)),
			"direction", dirStr,
			"departureTime", at.In(madrid).Format("15:04"),
			"scheduledTime", sTime,
			"aimedIso", aIso,
			"expectedIso", isoString(at.UnixMilli()),
			"minutesAway", math.Floor(etaSec/60),
			"delayMins", dMins,
			"delayMinutes", dMins,
			"delayStatus", dStatus,
			"delayBadgeText", dBadge,
			"delaySource", dSource,
			"isRealTime", true,
			"isEstimated", true,
			"isTheoretical", false,
			"isCancelled", false,
			"etaSource", "amb_gps",
			"predictionAgeSec", math.Round(math.Max(0, age.Seconds())),
		))
	}
	return out, newClaimed
}

const movUpstreamMaxAge = 8 * time.Minute

// movSnapshotPreds returns a copy of the freshest prediction map available:
// p.preds (which includes recent interactive stop clicks recorded by
// movFetchStopLive as well as background poller samples), falling back to
// snap.Preds when p is nil.
func movSnapshotPreds(p *movPoller, snap *movSnapshot) map[[3]int]movPrediction {
	if p != nil {
		p.mu.Lock()
		out := make(map[[3]int]movPrediction, len(p.preds))
		for k, v := range p.preds {
			out[k] = v
		}
		p.mu.Unlock()
		return out
	}
	if snap != nil {
		return snap.Preds
	}
	return nil
}

// movPropagateUpstreamDelay estimates arrival times for downstream theoretical
// departures beyond Moventis's ~40-minute real-time horizon by carrying forward
// the delay of a live tracked bus observed at an upstream stop on the same
// route. Upgraded rows are clearly marked isEstimated:true, isRealTime:false,
// delaySource:"upstream_propagated".
func movPropagateUpstreamDelay(p *movPoller, preds map[[3]int]movPrediction, lineID, stopNum int, routes []movRoute, deps []any, now time.Time) {
	if len(preds) == 0 || len(deps) == 0 {
		return
	}
	speedKmh := movSpeedKmh[lineID]
	if speedKmh <= 0 {
		speedKmh = movDefaultSpeedKmh
	}
	type theoCand struct {
		obj      *Obj
		at       time.Time
		upgraded bool
	}
	for _, rt := range routes {
		targetIdx := -1
		for i, st := range rt.Stops {
			if st.ID == stopNum {
				targetIdx = i
				break
			}
		}
		if targetIdx <= 0 {
			continue
		}
		dirStr := numToString(float64(movDirectionOf(routes, rt.Trayecto)))
		var cands []*theoCand
		var liveSchedTimes []time.Time
		for _, raw := range deps {
			o, ok := raw.(*Obj)
			if !ok || jsString(o.Get("direction")) != dirStr {
				continue
			}
			if truthy(o.Get("isRealTime")) {
				if iso := jsString(o.Get("aimedIso")); iso != "" {
					if parsed, err := time.Parse(time.RFC3339Nano, iso); err == nil {
						liveSchedTimes = append(liveSchedTimes, parsed)
						continue
					}
				}
				if iso := jsString(o.Get("expectedIso")); iso != "" {
					if parsed, err := time.Parse(time.RFC3339Nano, iso); err == nil {
						liveSchedTimes = append(liveSchedTimes, parsed)
					}
				}
				continue
			}
			if !truthy(o.Get("isTheoretical")) {
				continue
			}
			var at time.Time
			if iso := jsString(o.Get("expectedIso")); iso != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, iso); err == nil {
					at = parsed
				}
			}
			if at.IsZero() {
				var okSched bool
				at, okSched = movSchedTime(jsString(o.Get("scheduledTime")), now)
				if !okSched {
					continue
				}
			}
			cands = append(cands, &theoCand{obj: o, at: at})
		}
		if len(cands) == 0 {
			continue
		}
		// Walk upstream stops closest-first so downstream stops inherit the
		// most recent accumulated delay along the route.
		for upIdx := targetIdx - 1; upIdx >= 0; upIdx-- {
			upStop := rt.Stops[upIdx]
			pr, ok := preds[[3]int{lineID, rt.Trayecto, upStop.ID}]
			if !ok || len(pr.EtaSec) == 0 {
				continue
			}
			age := now.Sub(pr.At).Seconds()
			if age < -30 || age > movUpstreamMaxAge.Seconds() {
				continue
			}
			distKm := rt.Stops[targetIdx].Km - upStop.Km
			if distKm < 0 {
				distKm = 0
			}
			estTravelMin := distKm / speedKmh * 60
			minSchedMin := math.Max(0, estTravelMin*0.35-5)
			maxSchedMin := math.Max(12, estTravelMin*2.2+12)

			for _, sec := range pr.EtaSec {
				upLeft := sec - age
				if upLeft < -movPassedTolSec {
					continue
				}
				upAt := now.Add(time.Duration(math.Max(0, upLeft)) * time.Second)
				upSched, hasMatch, _, _, dMinsAny, _, _, _ := movEstimateDelay(p, lineID, upStop.ID, dirStr, routes, upAt, now, nil)
				if !hasMatch {
					continue
				}
				dMin, ok := dMinsAny.(float64)
				if !ok || math.IsNaN(dMin) {
					continue
				}
				upDelay := upAt.Sub(upSched)
				var best *theoCand
				bestErr := math.MaxFloat64
				for _, c := range cands {
					if c.upgraded {
						continue
					}
					schedDiffMin := c.at.Sub(upSched).Minutes()
					if schedDiffMin < minSchedMin || schedDiffMin > maxSchedMin {
						continue
					}
					errMin := math.Abs(schedDiffMin - estTravelMin)
					if errMin < bestErr {
						bestErr = errMin
						best = c
					}
				}
				if best == nil {
					continue
				}
				// Guard against cross-trip grafting: if the upstream bus's expected
				// scheduled slot at targetIdx is far from best.at or closer to an
				// already-live departure at targetIdx, do not graft onto the next trip.
				if bestErr > math.Max(15, estTravelMin*0.45) {
					continue
				}
				estTargetSched := upSched.Add(time.Duration(estTravelMin * float64(time.Minute)))
				ownedByLive := false
				for _, lt := range liveSchedTimes {
					if math.Abs(lt.Sub(estTargetSched).Minutes()) < bestErr && math.Abs(lt.Sub(estTargetSched).Minutes()) <= 20 {
						ownedByLive = true
						break
					}
				}
				if ownedByLive {
					continue
				}
				estAt := best.at.Add(upDelay)
				// Enforce monotonicity: a downstream stop cannot arrive earlier
				// than the upstream live bus plus minimum travel time.
				minTravel := time.Duration(math.Max(30, estTravelMin*60*0.4)) * time.Second
				if floorAt := upAt.Add(minTravel); estAt.Before(floorAt) {
					estAt = floorAt
				}
				left := math.Max(0, estAt.Sub(now).Seconds())
				propDelayMin := math.Round(estAt.Sub(best.at).Minutes())
				dStatus, dBadge := busDelayLabel(propDelayMin)
				best.obj.Set("departureTime", estAt.In(madrid).Format("15:04"))
				best.obj.Set("scheduledTime", best.at.In(madrid).Format("15:04"))
				best.obj.Set("aimedIso", isoString(best.at.UnixMilli()))
				best.obj.Set("expectedIso", isoString(estAt.UnixMilli()))
				best.obj.Set("minutesAway", math.Floor(left/60))
				best.obj.Set("delayMins", propDelayMin)
				best.obj.Set("delayMinutes", propDelayMin)
				best.obj.Set("delayStatus", dStatus)
				best.obj.Set("delayBadgeText", dBadge)
				best.obj.Set("delaySource", "upstream_propagated")
				best.obj.Set("isRealTime", false)
				best.obj.Set("isEstimated", true)
				best.obj.Set("isTheoretical", false)
				best.obj.Set("predictionAgeSec", math.Round(math.Max(0, age)))
				best.upgraded = true
			}
		}
	}
}

// movSampled reports whether the poller asks this stop.
func movSampled(s *movStatic, lineIDs []int, stopID int) bool {
	for _, sm := range movSamples(s, lineIDs) {
		if sm.StopID == stopID {
			return true
		}
	}
	return false
}

// movLegAllowed enforces Moventis SUBE_BAJA boarding/alighting restrictions in
// the journey planner: returns false when the board stop is alight-only (3) or
// the alight stop is board-only (2) on the matching Moventis route direction.
func movLegAllowed(lineCode string, boardLat, boardLon, alightLat, alightLon float64) bool {
	p := movLive.Load()
	if p == nil {
		return true
	}
	return movLegAllowedInSnapshot(p.snap.Load(), lineCode, boardLat, boardLon, alightLat, alightLon)
}

func movLegAllowedInSnapshot(snap *movSnapshot, lineCode string, boardLat, boardLon, alightLat, alightLon float64) bool {
	if snap == nil || snap.Static == nil {
		return true
	}
	want := ambNormLine(lineCode)
	if want == "" {
		return true
	}
	routes := snap.routesForNormLine(want)
	if len(routes) == 0 {
		return true
	}
	const (
		maxStopDistM  = 140.0
		maxStopLatDeg = 0.002 // ~222 m, conservatively wider than maxStopDistM
		maxStopLonDeg = 0.003 // ~244 m at 43°N, conservatively wider than maxStopDistM
	)
	for ri := range routes {
		rt := &routes[ri]
		bIdx, aIdx := -1, -1
		bBest, aBest := maxStopDistM, maxStopDistM
		for i := range rt.Stops {
			st := &rt.Stops[i]
			if math.Abs(boardLat-st.Lat) <= maxStopLatDeg && math.Abs(boardLon-st.Lon) <= maxStopLonDeg {
				if bd := distM(boardLat, boardLon, st.Lat, st.Lon); bd < bBest {
					bBest, bIdx = bd, i
				}
			}
			if math.Abs(alightLat-st.Lat) <= maxStopLatDeg && math.Abs(alightLon-st.Lon) <= maxStopLonDeg {
				if ad := distM(alightLat, alightLon, st.Lat, st.Lon); ad < aBest {
					aBest, aIdx = ad, i
				}
			}
		}
		if bIdx >= 0 && aIdx > bIdx {
			if rt.Stops[bIdx].SubeBaja == movSubeBajaAlightOnly {
				return false
			}
			if rt.Stops[aIdx].SubeBaja == movSubeBajaBoardOnly {
				return false
			}
			return true
		}
	}
	return true
}

// movTurnaroundHint returns an honest incoming-bus hint when a Moventis line's
// selected direction currently has 0 active buses but the opposite direction has
// a tracked bus approaching the terminus (within 45 min). Never marks the return
// trip as live, because Moventis does not publish block_id assignments.
func movTurnaroundHint(code, direction string, now time.Time) *Obj {
	if code == "" || direction == "" || direction == "both" {
		return nil
	}
	p := movLive.Load()
	if p == nil {
		return nil
	}
	snap := p.snap.Load()
	lineID, ok := movLineIDForCode(snap, code)
	if !ok || lineID == 0 || len(snap.Static.Routes[lineID]) < 2 {
		return nil
	}
	preds := movSnapshotPredsForLine(p, snap, lineID)
	vehicles := movVehiclesWithAMB(snap.Static, []int{lineID}, preds, now)
	return movTurnaroundHintFromVehicles(snap.Static, lineID, code, direction, vehicles, now)
}

// movTurnaroundHintFromVehicles selects the earliest opposite-direction bus
// approaching the terminus from precomputed vehicles for lineID.
func movTurnaroundHintFromVehicles(static *movStatic, lineID int, code, direction string, vehicles []any, now time.Time) *Obj {
	if static == nil || lineID == 0 || code == "" || direction == "" || direction == "both" {
		return nil
	}
	routes := static.Routes[lineID]
	if len(routes) < 2 {
		return nil
	}
	ordered := movOrderedRoutes(routes)
	speedKmh := movSpeedKmh[lineID]
	if speedKmh <= 0 {
		speedKmh = movDefaultSpeedKmh
	}
	var best *Obj
	bestEta := math.MaxFloat64
	for _, v := range vehicles {
		b, ok := v.(*Obj)
		if !ok || jsString(b.Get("lineCode")) != code {
			continue
		}
		dir := jsString(b.Get("directionId"))
		if dir == direction {
			return nil // selected direction already has an active bus
		}
		dirIdx, err := strconv.Atoi(dir)
		if err != nil || dirIdx < 0 || dirIdx >= len(ordered) {
			continue
		}
		rt := ordered[dirIdx]
		if len(rt.Stops) < 2 {
			continue
		}
		lat, lon := jsNumber(b.Get("lat")), jsNumber(b.Get("lon"))
		busKm, ok := movKmNear(rt, lat, lon)
		if !ok {
			continue
		}
		totalKm := rt.Stops[len(rt.Stops)-1].Km
		if totalKm <= 0 {
			continue
		}
		remKm := math.Max(0, totalKm-busKm)
		etaMin := remKm / speedKmh * 60
		if etaMin > 45 {
			continue
		}
		if etaMin < bestEta {
			bestEta = etaMin
			etaAt := now.Add(time.Duration(math.Round(etaMin)) * time.Minute)
			best = O(
				"vehicleId", b.Get("id"),
				"fromDirection", dir,
				"fromDestination", strOrNil(movTitle(rt.Dest)),
				"terminusName", strOrNil(cleanMovStopName(rt.Stops[len(rt.Stops)-1].Name)),
				"etaMinutes", math.Round(etaMin),
				"etaTime", etaAt.In(madrid).Format("15:04"),
				"etaUnixMs", float64(etaAt.UnixMilli()),
				"remainingKm", math.Round(remKm*10)/10,
				"isRealTime", truthy(b.Get("isRealTime")),
			)
		}
	}
	return best
}

// movAnnotateTurnaroundDelay flags the first theoretical departure in direction
// if an incoming bus on the opposite direction is projected to reach the
// terminus + stop later than the scheduled time (by 2..45 min). Keeps
// isTheoretical=true so we never misrepresent a turnaround estimate as live.
func movAnnotateTurnaroundDelay(lineID, stopNum int, routes []movRoute, direction string, deps []any, turnaround *Obj, now time.Time) {
	if turnaround == nil || direction == "" || direction == "both" || len(deps) == 0 {
		return
	}
	etaMs := jsNumber(turnaround.Get("etaUnixMs"))
	if !(etaMs > 0) {
		return
	}
	ordered := movOrderedRoutes(routes)
	dirIdx, err := strconv.Atoi(direction)
	if err != nil || dirIdx < 0 || dirIdx >= len(ordered) {
		return
	}
	rt := ordered[dirIdx]
	stopKm := -1.0
	for _, st := range rt.Stops {
		if st.ID == stopNum {
			stopKm = st.Km
			break
		}
	}
	if stopKm < 0 {
		return
	}
	speedKmh := movSpeedKmh[lineID]
	if speedKmh <= 0 {
		speedKmh = movDefaultSpeedKmh
	}
	const minTurnaroundDwell = 2 * time.Minute
	travelDur := time.Duration(stopKm/speedKmh*3600) * time.Second
	earliestAtStop := time.UnixMilli(int64(etaMs)).Add(minTurnaroundDwell + travelDur)

	for _, raw := range deps {
		o, ok := raw.(*Obj)
		if !ok || jsString(o.Get("direction")) != direction {
			continue
		}
		if truthy(o.Get("isRealTime")) {
			return // already has a real-time bus in this direction
		}
		if !truthy(o.Get("isTheoretical")) {
			continue
		}
		iso := jsString(o.Get("expectedIso"))
		if iso == "" {
			continue
		}
		schedAt, err := time.Parse(time.RFC3339Nano, iso)
		if err != nil {
			continue
		}
		lateMin := math.Round(earliestAtStop.Sub(schedAt).Minutes())
		if lateMin >= 2 && lateMin <= 45 {
			o.Set("turnaroundDelayMins", lateMin)
			o.Set("turnaroundSource", "opposite_direction_gps")
		}
		return
	}
}
