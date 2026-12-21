package main

import (
	"math"
	"sort"
)

type railTransferSpot struct {
	key       string
	lat, lon  float64
	hasCoords bool
}

type railReachableSpot struct {
	idx      int
	walk     float64
	walkSecs int64
}

func reachableTransferSpots(cache map[string][]railReachableSpot, key string, lat, lon float64, hasCoords bool, spots []railTransferSpot, speed float64) []railReachableSpot {
	validFrom := hasCoords && validNonZeroLatLon(lat, lon)
	cacheKey := key
	if !validFrom {
		cacheKey = key + "\x00nocoord"
	}
	if r, ok := cache[cacheKey]; ok {
		return r
	}
	var out []railReachableSpot
	for i, sp := range spots {
		walk := 0.0
		if sp.key != key {
			if !validFrom || !sp.hasCoords || !validNonZeroLatLon(sp.lat, sp.lon) {
				continue
			}
			walk = distM(lat, lon, sp.lat, sp.lon)
			if !isFinite(walk) || walk > railChangeWalkMaxM {
				continue
			}
		}
		out = append(out, railReachableSpot{
			idx:      i,
			walk:     walk,
			walkSecs: int64(walkSecsFor(walk, speed)),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].walk != out[j].walk {
			return out[i].walk < out[j].walk
		}
		return spots[out[i].idx].key < spots[out[j].idx].key
	})
	cache[cacheKey] = out
	return out
}

// bridgeStopsForSecond collects boarding stations from second legs plus nearby
// cross-operator transfer stops within railChangeWalkMaxM, capped per agency.
func bridgeStopsForSecond(second []railLeg) map[string][]string {
	type cand struct {
		agency, stopID string
		score          int
	}
	byStop := map[string]*cand{}
	addCand := func(agency, stopID string, bonus int) {
		k := agency + "\x00" + stopID
		if c, ok := byStop[k]; ok {
			c.score += bonus
			return
		}
		byStop[k] = &cand{agency: agency, stopID: stopID, score: bonus}
	}
	type anchorPt struct {
		lat, lon float64
		count    int
	}
	seenCoord := map[[2]int]*anchorPt{}
	for _, s := range second {
		addCand(s.Agency, s.BoardStop, 2)
		if !s.hasBoardCoords() {
			continue
		}
		cell := [2]int{int(math.Floor(s.BoardLat * 500)), int(math.Floor(s.BoardLon * 500))}
		if pt, ok := seenCoord[cell]; ok {
			pt.count++
		} else {
			seenCoord[cell] = &anchorPt{lat: s.BoardLat, lon: s.BoardLon, count: 1}
		}
	}
	allowed := map[string]bool{}
	for _, info := range railPlanOperators() {
		allowed[info.ID] = true
	}
	snap := getCatalogSearchSnapshot()
	for _, pt := range seenCoord {
		dLat := (railChangeWalkMaxM / 110574.0) * 1.05
		cosLat := math.Cos(pt.lat * math.Pi / 180)
		if cosLat < 0.1 {
			cosLat = 0.1
		}
		dLon := (railChangeWalkMaxM / (111320.0 * cosLat)) * 1.05
		minCLat := int(math.Floor((pt.lat - dLat) * 100))
		maxCLat := int(math.Floor((pt.lat + dLat) * 100))
		minCLon := int(math.Floor((pt.lon - dLon) * 100))
		maxCLon := int(math.Floor((pt.lon + dLon) * 100))
		for cLat := minCLat; cLat <= maxCLat; cLat++ {
			for cLon := minCLon; cLon <= maxCLon; cLon++ {
				for _, st := range snap.spatialMap[[2]int{cLat, cLon}] {
					if !allowed[st.agency.ID] || !validNonZeroLatLon(st.lat, st.lon) {
						continue
					}
					if distM(pt.lat, pt.lon, st.lat, st.lon) <= railChangeWalkMaxM {
						addCand(st.agency.ID, st.stopID, pt.count)
					}
				}
			}
		}
	}
	perOp := map[string][]cand{}
	for _, c := range byStop {
		perOp[c.agency] = append(perOp[c.agency], *c)
	}
	out := map[string][]string{}
	for ag, list := range perOp {
		sort.Slice(list, func(i, j int) bool {
			if list[i].score != list[j].score {
				return list[i].score > list[j].score
			}
			return list[i].stopID < list[j].stopID
		})
		if len(list) > railBridgeMaxStopsPerOp {
			list = list[:railBridgeMaxStopsPerOp]
		}
		stops := make([]string, len(list))
		for i, c := range list {
			stops[i] = c.stopID
		}
		out[ag] = stops
	}
	return out
}
