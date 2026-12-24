package main

import (
	"math"
	"sort"
	"time"
)

// movAmbGpsStopDeps estimates stop departures from live AMB GPS buses when
// Moventis's per-stop prediction feed has no live slot for them. listed are the
// rows the board already has: a bus among them with its own prediction is not
// listed again.
func movAmbGpsStopDeps(p *movPoller, id int, code string, stopNum int, routes []movRoute, listed []any, claimed []movClaimed, now time.Time) ([]any, []movClaimed) {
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
	type comingBus struct {
		v      ambVeh
		rt     *movRoute
		dir    string
		etaSec float64
		age    time.Duration
	}
	var coming []comingBus
	for _, v := range vs {
		obsAt := v.ObservedAt
		if obsAt.IsZero() {
			obsAt = asnap.At
		}
		age := now.Sub(obsAt)
		if age > ambVehMaxAge {
			continue
		}
		// Same route choice as the map, so a bus counts for the direction it is
		// drawn in. A bus too far from the route is dropped by movKmNearDir below.
		rt := movSelectRouteForAmb(routes, v)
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
		busKm, _, _, ok := movKmNearDir(*rt, v.Lat, v.Lon, v.Bearing, v.HasBearing)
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
		etaSec := movGpsStopEta(id, code, v, rt.Trayecto, stopNum, remKm, stopsBetween, now, age)
		if etaSec > 90*60 {
			continue
		}
		coming = append(coming, comingBus{v, rt, numToString(float64(movDirectionOf(routes, rt.Trayecto))), etaSec, age})
	}
	sort.SliceStable(coming, func(i, j int) bool { return coming[i].etaSec < coming[j].etaSec })
	predicted := movPredictedRows(listed, now)
	var out []any
	var newClaimed []movClaimed
	for _, c := range coming {
		v, rt, dirStr, etaSec, age := c.v, c.rt, c.dir, c.etaSec, c.age
		if predicted.take(dirStr, etaSec) {
			continue
		}
		at := now.Add(time.Duration(etaSec) * time.Second)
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
			"isRealTime", false,
			"isEstimated", true,
			"isTheoretical", false,
			"isCancelled", false,
			"etaSource", "amb_gps",
			"predictionAgeSec", math.Round(math.Max(0, age.Seconds())),
		))
	}
	return out, newClaimed
}

// movPredicted are the live predictions a board already lists, in seconds from
// now, by direction.
type movPredicted map[string][]float64

func movPredictedRows(rows []any, now time.Time) movPredicted {
	out := movPredicted{}
	for _, r := range rows {
		o, ok := r.(*Obj)
		if !ok || !truthy(o.Get("isRealTime")) {
			continue
		}
		at, ok := isoMs(jsString(o.Get("expectedIso")))
		if !ok {
			continue
		}
		dir := jsString(o.Get("direction"))
		out[dir] = append(out[dir], float64(at-now.UnixMilli())/1000)
	}
	return out
}

// take finds the prediction that is this same bus and uses it up, so that each
// one hides one bus at most. The two times drift apart with the way still to go:
// 18 minutes by the operator can be 25 by the position.
func (p movPredicted) take(dir string, etaSec float64) bool {
	best, bestDiff := -1, math.Max(180, 0.4*etaSec)
	for i, sec := range p[dir] {
		if diff := math.Abs(sec - etaSec); diff <= bestDiff {
			best, bestDiff = i, diff
		}
	}
	if best < 0 {
		return false
	}
	p[dir] = append(p[dir][:best], p[dir][best+1:]...)
	return true
}
