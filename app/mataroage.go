package main

// What Avanza said some minutes ago, told as of now.

import "math"

// arrivalNow counts a kept arrival's minutes again; false when the bus was due
// more than two minutes ago.
func arrivalNow(a *Obj, now int64) bool {
	at, ok := parseDateJS(jsString(or(a.Get("expectedIso"), or(a.Get("aimedIso"), ""))))
	if !ok {
		return true
	}
	mins := jsRound(float64(at-now) / 60000)
	if mins < -2 {
		return false
	}
	mins = math.Max(0, mins)
	a.Set("minutesAway", mins)
	a.Set("formattedStatus", formattedMinutes(mins))
	return true
}

// arrivalsAskedAt is when an answer was got from Avanza: one that the worker
// kept because Avanza did not answer is as old as it was there.
func arrivalsAskedAt(arr []any, now float64) float64 {
	at := now
	for _, x := range arr {
		if fr, _ := asObj(x).Get("freshness").(*Obj); fr != nil && truthy(fr.Get("fallback")) {
			if f := jsNumber(fr.Get("fetchedAt")); f > 0 && f < at {
				at = f
			}
		}
	}
	return at
}

// movedSinceSeen tells a bus without GPS that is already drawn where it should
// be by now, not where it was last seen.
func (t *MataroTracker) movedSinceSeen(veh *Obj) bool {
	if !truthy(veh.Get("isEstimated")) || t.vehicleHistory == nil {
		return false
	}
	v, _ := t.vehicleHistory.Get(jsString(veh.Get("vehicleId")))
	hist, _ := v.(*Obj)
	return hist != nil && (!strictEq(hist.Get("lat"), latOf(veh)) || !strictEq(hist.Get("lon"), lonOf(veh)))
}
