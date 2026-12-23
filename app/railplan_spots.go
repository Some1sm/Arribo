package main

// Where a change between two rides can be made, and the walk it takes.

import (
	"maps"
	"math"
	"slices"
	"sort"
)

// A change is made from a platform to a platform: a station's can be hundreds
// of metres apart, and that is a walk like any other.
type railTransferSpot struct {
	key, station string
	lat, lon     float64
}

func (l *railLeg) boardSpot() string { return l.BoardKey + "\x00" + l.BoardStop }

// railSamePlatformM is how far apart two platforms can be before the change
// between them is a walk of its own.
const railSamePlatformM = 100.0

type railReachableSpot struct {
	idx      int
	walk     float64
	walkSecs int64
}

type indexedRailLeg struct {
	idx      int
	boardAt  int64
	arrive   int64
	destWalk float64
}

type indexedLegGroup struct {
	station     string
	legs        []indexedRailLeg
	minArrive   []int64
	minDestWalk []float64
}

func indexSecondRailLegs(second []railLeg, dests map[string]railEnd, speed float64) ([]railTransferSpot, []indexedLegGroup) {
	place := map[string]int{} // of each boarding spot, in lists
	var lists [][]indexedRailLeg
	to := railEndMemo{ends: dests}
	var key []byte
	for i := range second {
		s := &second[i]
		d := to.alight(s)
		if d == nil {
			continue
		}
		key = append(append(append(key[:0], s.BoardKey...), 0), s.BoardStop...)
		at, ok := place[string(key)]
		if !ok {
			at = len(lists)
			place[string(key)] = at
			lists = append(lists, nil)
		}
		lists[at] = append(lists[at], indexedRailLeg{
			idx:      i,
			boardAt:  s.boardAt(),
			arrive:   s.alightAt() + int64(walkSecsFor(d.WalkM, speed)),
			destWalk: d.WalkM,
		})
	}
	if len(lists) == 0 {
		return nil, nil
	}
	keys := slices.Sorted(maps.Keys(place))
	spots := make([]railTransferSpot, len(keys))
	groups := make([]indexedLegGroup, len(keys))
	for i, k := range keys {
		ls := lists[place[k]]
		firstLeg := &second[ls[0].idx]
		spots[i] = railTransferSpot{key: k, station: firstLeg.BoardKey, lat: firstLeg.BoardLat, lon: firstLeg.BoardLon}
		slices.SortStableFunc(ls, func(a, b indexedRailLeg) int {
			if a.boardAt < b.boardAt {
				return -1
			}
			if a.boardAt > b.boardAt {
				return 1
			}
			return 0
		})
		minArr := make([]int64, len(ls))
		minWalk := make([]float64, len(ls))
		minArr[len(ls)-1] = ls[len(ls)-1].arrive
		minWalk[len(ls)-1] = ls[len(ls)-1].destWalk
		for j := len(ls) - 2; j >= 0; j-- {
			if ls[j].arrive < minArr[j+1] {
				minArr[j] = ls[j].arrive
			} else {
				minArr[j] = minArr[j+1]
			}
			if ls[j].destWalk < minWalk[j+1] {
				minWalk[j] = ls[j].destWalk
			} else {
				minWalk[j] = minWalk[j+1]
			}
		}
		groups[i] = indexedLegGroup{station: firstLeg.BoardKey, legs: ls, minArrive: minArr, minDestWalk: minWalk}
	}
	return spots, groups
}

// reachableTransferSpots are the platforms a change can reach from where leg l
// is left: any of its own station, others within railChangeWalkMaxM.
func reachableTransferSpots(cache map[string][]railReachableSpot, l *railLeg, spots []railTransferSpot, speed float64) []railReachableSpot {
	var room [96]byte
	key := append(append(append(room[:0], l.AlightKey...), 0), l.AlightStop...)
	if r, ok := cache[string(key)]; ok {
		return r
	}
	var out []railReachableSpot
	for i, sp := range spots {
		same := sp.station == l.AlightKey
		// A degree of latitude is over 110 km: most platforms are out at a glance.
		if !same && math.Abs(sp.lat-l.AlightLat)*110000 > railChangeWalkMaxM {
			continue
		}
		walk := distM(l.AlightLat, l.AlightLon, sp.lat, sp.lon)
		if !same && walk > railChangeWalkMaxM {
			continue
		}
		if same && walk <= railSamePlatformM {
			walk = 0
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
	cache[string(key)] = out
	return out
}
