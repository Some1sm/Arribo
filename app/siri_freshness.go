package main

import (
	"math"
	"sort"
)

// arrivalRefMs resolves a stop arrival's reference timestamp in epoch ms from
// expectedIso, falling back to aimedIso.
func arrivalRefMs(a *Obj) (int64, bool) {
	if exp, ok := a.Get("expectedIso").(string); ok && exp != "" {
		if ms, ok := parseDateJS(exp); ok {
			return ms, true
		}
	}
	if aim, ok := a.Get("aimedIso").(string); ok && aim != "" {
		if ms, ok := parseDateJS(aim); ok {
			return ms, true
		}
	}
	return 0, false
}

// buildStaleArrivals clones cached stop arrivals for fallback serving, re-aging
// minutesAway and formattedStatus against now, dropping arrivals with
// diffMin < -2, and re-sorting remaining rows by arrival time.
func buildStaleArrivals(cached *siriCacheEntry, now int64) *[]any {
	if cached == nil || cached.data == nil {
		return emptyArr()
	}
	type staleItem struct {
		obj     *Obj
		sortKey float64
	}
	items := make([]staleItem, 0, len(*cached.data))
	for _, x := range *cached.data {
		a := asObj(x)
		sortKey := math.Inf(1)
		if ma := jsNumber(a.Get("minutesAway")); isFinite(ma) {
			sortKey = ma
		}
		var reagedMin float64
		hasReaged := false
		if arrMs, ok := arrivalRefMs(a); ok {
			diffMin := jsRound(float64(arrMs-now) / 60000)
			if diffMin < -2 {
				continue
			}
			reagedMin = math.Max(0, diffMin)
			hasReaged = true
			sortKey = float64(arrMs-now) / 60000
		}
		v := a.Clone()
		fr := O()
		if f, ok := a.Get("freshness").(*Obj); ok {
			fr = f.Clone()
		}
		fr.Set("fallback", true)
		v.Set("freshness", fr)
		v.Set("isEstimated", true)
		v.Set("isRealTime", false)
		v.Set("delayBadgeText", "⚡ En ruta (Estimat)")
		if hasReaged {
			v.Set("minutesAway", reagedMin)
			v.Set("formattedStatus", formattedMinutes(reagedMin))
		}
		items = append(items, staleItem{obj: v, sortKey: sortKey})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].sortKey < items[j].sortKey })
	out := make([]any, len(items))
	for i, it := range items {
		out[i] = it.obj
	}
	return &out
}

// reageSiriArrivals filters out SIRI stop arrivals more than 2 minutes in the
// past and recalculates minutesAway/formattedStatus against now on clones so
// cached SIRI objects are never mutated in place.
func reageSiriArrivals(arr []any, now int64) []any {
	out := make([]any, 0, len(arr))
	for _, x := range arr {
		a := asObj(x)
		if arrMs, ok := arrivalRefMs(a); ok {
			diffMin := jsRound(float64(arrMs-now) / 60000)
			if diffMin < -2 {
				continue
			}
			minutesAway := math.Max(0, diffMin)
			v := a.Clone()
			v.Set("minutesAway", minutesAway)
			v.Set("formattedStatus", formattedMinutes(minutesAway))
			out = append(out, v)
			continue
		}
		out = append(out, a)
	}
	return out
}

// vehicleFixAgeSec returns the age in seconds of a vehicle's GPS fix based
// strictly on observedAt (never fetch timestamp). When observedAt is missing or
// invalid, it returns NaN so callers treat the fix as stale rather than 0s old.
func vehicleFixAgeSec(veh *Obj, now float64) float64 {
	if obs, ok := fixAtOf(veh, false).(float64); ok && isFinite(obs) && obs > 0 {
		return math.Max(0, (now-obs)/1000)
	}
	return math.NaN()
}

// vehicleDeadReckonElapsedSec returns elapsed seconds for dead-reckoning
// extrapolation using observedAt first, then history lastSeen, and NaN when
// neither is available (avoiding a bogus 0s elapsed fallback to fetch timestamp).
func vehicleDeadReckonElapsedSec(veh *Obj, now float64) float64 {
	if age := vehicleFixAgeSec(veh, now); isFinite(age) {
		return age
	}
	if ls := jsNumber(veh.Get("lastSeen")); isFinite(ls) && ls > 0 {
		return math.Max(0, (now-ls)/1000)
	}
	return math.NaN()
}
