package main

// The stops near a point and several boards at once.

import (
	"log"
	"math"
	"sort"
	"strings"
	"sync"
)

// getNearbyStops returns the stops within radius of (lat, lon), nearest first.
func (t *MataroTracker) getNearbyStops(lat, lon any, radius any, limit any) []any {
	if isUndef(radius) {
		radius = 800.0
	}
	if isUndef(limit) {
		limit = 6.0
	}
	userLat := parseFloatJS(lat)
	userLon := parseFloatJS(lon)
	if math.IsNaN(userLat) || math.IsNaN(userLon) {
		return []any{}
	}
	radiusN := jsNumber(radius)
	var cands []*Obj
	for _, k := range t.allStopsMap.Keys() {
		stop := t.stopObj(k)
		stopLat, stopLon, ok := validCoordPair(stop.Get("lat"), stop.Get("lon"))
		if !ok {
			continue
		}
		dist := distM(userLat, userLon, stopLat, stopLon)
		if dist <= radiusN {
			lines := []any{}
			for _, l := range objList(or(stop.Get("lineas"), []any{})) {
				lines = append(lines, O("id", jsString(l.Get("id")), "code", "L"+jsString(l.Get("id")), "name", l.Get("name")))
			}
			cands = append(cands, O(
				"id", stop.Get("id"),
				"code", stop.Get("id"),
				"name", stop.Get("name"),
				"lat", stop.Get("lat"),
				"lon", stop.Get("lon"),
				"lines", lines,
				"distanceMeters", jsRound(dist),
				"walkingMinutes", math.Max(1, jsRound(dist/80)),
			))
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Num("distanceMeters") < cands[j].Num("distanceMeters") })
	n := jsSliceLen(len(cands), jsNumber(limit))
	out := make([]any, 0, n)
	for _, c := range cands[:n] {
		out = append(out, c)
	}
	return out
}

// getNearbyStopsWithDepartures adds each stop's next three departures.
func (t *MataroTracker) getNearbyStopsWithDepartures(lat, lon, radius, limit any) []any {
	if isUndef(radius) {
		radius = 800.0
	}
	if isUndef(limit) {
		limit = 5.0
	}
	stops := t.getNearbyStops(lat, lon, radius, limit)
	if len(stops) == 0 {
		return []any{}
	}
	const nearbyDeparturesConcurrency = 6
	out := make([]any, len(stops))
	sem := make(chan struct{}, nearbyDeparturesConcurrency)
	var wg sync.WaitGroup
	var panicMu sync.Mutex
	var firstPanic any
	var hasPanic bool

	for idx, x := range stops {
		i := idx
		stop := x.(*Obj)
		wg.Add(1)
		t.w.spawn(func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					panicMu.Lock()
					if !hasPanic {
						hasPanic = true
						firstPanic = r
					}
					panicMu.Unlock()
				}
			}()
			t.w.await(func() {
				sem <- struct{}{}
			})
			defer func() {
				<-sem
			}()
			dep, _ := t.stopDepartures(stop.Get("id"), "", "0", O()) // only read here
			var deps []any
			if dep != nil {
				deps, _ = dep.Get("departures").([]any)
			}
			upcoming := deps
			if len(upcoming) > 3 {
				upcoming = upcoming[:3]
			}
			c := stop.Clone()
			c.Set("departures", append([]any{}, upcoming...))
			c.Set("totalDepartures", float64(len(deps)))
			out[i] = c
		})
	}
	t.w.await(wg.Wait)
	if hasPanic {
		panic(firstPanic)
	}
	return out
}

const maxBatchStopDepartures = 50

// getMultiStopDepartures fetches departures for multiple stop IDs concurrently
// with a 6-worker semaphore, reusing stopDeparturesMemoryCache via
// getStopDepartures and isolating per-stop failures.
func (t *MataroTracker) getMultiStopDepartures(stopIDs []string, lineID any, opts *Obj) *Obj {
	seen := make(map[string]struct{}, len(stopIDs))
	uniqueIDs := make([]string, 0, len(stopIDs))
	for _, raw := range stopIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return O()
	}

	const multiStopDeparturesConcurrency = 6
	results := make([]*Obj, len(uniqueIDs))
	sem := make(chan struct{}, multiStopDeparturesConcurrency)
	var wg sync.WaitGroup

	for idx, id := range uniqueIDs {
		i := idx
		stopID := id
		wg.Add(1)
		t.w.spawn(func() {
			defer wg.Done()
			t.w.await(func() {
				sem <- struct{}{}
			})
			defer func() {
				<-sem
			}()
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[getMultiStopDepartures] error for stop %s: %v", stopID, r)
					results[i] = O(
						"error", "Failed to load stop departures",
						"departures", []any{},
						"totalDepartures", 0.0,
					)
				}
			}()
			dep := t.getStopDepartures(stopID, lineID, Undefined, opts)
			if dep == nil {
				results[i] = O(
					"error", "Stop departures unavailable",
					"departures", []any{},
					"totalDepartures", 0.0,
				)
				return
			}
			results[i] = dep
		})
	}
	t.w.await(wg.Wait)

	out := O()
	for i, id := range uniqueIDs {
		out.Set(id, results[i])
	}
	return out
}
