package main

import (
	"math"
	"slices"
	"sort"
)

const (
	railBridgeMaxStopsPerOp = 12
	railChangeSec           = 180  // minimum change between trains
	railChangeWalkMaxM      = 400  // a change may walk to another station this far
	railWalkDetour          = 1.25 // straight-line distance to walking distance
	railPlanMaxResults      = 5    // itineraries returned
)

// railEnd is a station at one end of the journey, with the walk to or from it.
type railEnd struct {
	Agency, StopID, Name string
	Lat, Lon             float64 // station coordinates
	PointLat, PointLon   float64 // user's origin/destination point (when WalkM > 0)
	PointName            string
	WalkM                float64 // walking metres from the origin point / to the destination point (0 for a named station)
}

// railLeg is one trip ridden between two stops (absolute unix seconds).
type railLeg struct {
	Agency, Trip, Line, Headsign string
	Dir                          int
	BoardStop, AlightStop        string
	BoardName, AlightName        string
	BoardKey, AlightKey          string // station identity: agency + parent station (or stop id)
	BoardLat, BoardLon           float64
	AlightLat, AlightLon         float64
	Board, Alight                int64 // scheduled
	Stops                        int   // stops ridden
	Delay                        int64 // live delay (seconds) when the train is running, else 0
	Live                         bool
}

func (l railLeg) boardAt() int64  { return l.Board + l.Delay }
func (l railLeg) alightAt() int64 { return l.Alight + l.Delay }

// railItin is a candidate journey.
type railItin struct {
	Legs            []railLeg
	From, To        railEnd
	ChangeWalkM     float64
	ChangeWalks     []float64
	Leave, Arrive   int64 // leaving the origin point, arriving at the destination point
	WalkM, WalkSecs float64
}

func walkSecsFor(m, speed float64) float64 {
	if m <= 0 {
		return 0
	}
	return math.Round(m * railWalkDetour / speed * 60)
}

type railTransferSpot struct {
	key      string
	lat, lon float64
}

type railReachableSpot struct {
	idx      int
	walk     float64
	walkSecs int64
}

type indexedRailLeg struct {
	idx     int
	boardAt int64
	arrive  int64
}

type indexedLegGroup struct {
	key       string
	legs      []indexedRailLeg
	minArrive []int64
}

func indexSecondRailLegs(second []railLeg, dests map[string]railEnd, speed float64) ([]railTransferSpot, []indexedLegGroup) {
	byKey := map[string][]indexedRailLeg{}
	for i := range second {
		s := &second[i]
		d, ok := dests[s.Agency+"\x00"+s.AlightStop]
		if !ok {
			continue
		}
		byKey[s.BoardKey] = append(byKey[s.BoardKey], indexedRailLeg{
			idx:     i,
			boardAt: s.boardAt(),
			arrive:  s.alightAt() + int64(walkSecsFor(d.WalkM, speed)),
		})
	}
	if len(byKey) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	spots := make([]railTransferSpot, len(keys))
	groups := make([]indexedLegGroup, len(keys))
	for i, k := range keys {
		ls := byKey[k]
		firstLeg := &second[ls[0].idx]
		spots[i] = railTransferSpot{key: k, lat: firstLeg.BoardLat, lon: firstLeg.BoardLon}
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
		minArr[len(ls)-1] = ls[len(ls)-1].arrive
		for j := len(ls) - 2; j >= 0; j-- {
			minArr[j] = min(ls[j].arrive, minArr[j+1])
		}
		groups[i] = indexedLegGroup{key: k, legs: ls, minArrive: minArr}
	}
	return spots, groups
}

func reachableTransferSpots(cache map[string][]railReachableSpot, key string, lat, lon float64, spots []railTransferSpot, speed float64) []railReachableSpot {
	if r, ok := cache[key]; ok {
		return r
	}
	var out []railReachableSpot
	for i, sp := range spots {
		walk := 0.0
		if sp.key != key {
			walk = distM(lat, lon, sp.lat, sp.lon)
			if walk > railChangeWalkMaxM {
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
	cache[key] = out
	return out
}

// combineRailLegs builds direct and one-change journeys from the legs that
// leave an origin station (first) and those that reach a destination
// station (second). speed is walking metres per minute.
func combineRailLegs(first, second []railLeg, origins, dests map[string]railEnd, depart int64, speed float64) []railItin {
	var out []railItin
	endOf := func(m map[string]railEnd, agency, stop string) (railEnd, bool) {
		e, ok := m[agency+"\x00"+stop]
		return e, ok
	}
	// Direct: a leg from an origin station that alights at a destination station.
	for _, l := range first {
		o, ok1 := endOf(origins, l.Agency, l.BoardStop)
		d, ok2 := endOf(dests, l.Agency, l.AlightStop)
		if !ok1 || !ok2 || l.BoardKey == l.AlightKey {
			continue
		}
		leave := l.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
		if leave < depart {
			continue
		}
		out = append(out, railItin{Legs: []railLeg{l}, From: o, To: d, Leave: leave,
			Arrive: l.alightAt() + int64(walkSecsFor(d.WalkM, speed)), WalkM: o.WalkM + d.WalkM})
	}
	// One change: index the second legs by boarding station, sorted by boardAt
	// with suffix-minimum arrival times for pruning.
	spots, groups := indexSecondRailLegs(second, dests, speed)
	if len(groups) > 0 {
		reachCache := map[string][]railReachableSpot{}
		for _, f := range first {
			o, ok := endOf(origins, f.Agency, f.BoardStop)
			if !ok {
				continue
			}
			leave := f.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
			if leave < depart {
				continue
			}
			reach := reachableTransferSpots(reachCache, f.AlightKey, f.AlightLat, f.AlightLon, spots, speed)
			bestIdx := -1
			var bestWalk float64
			var bestArrive int64
			fAlight := f.alightAt()
			for _, r := range reach {
				g := &groups[r.idx]
				if g.key == f.BoardKey {
					continue
				}
				ready := fAlight + railChangeSec + r.walkSecs
				idx := sort.Search(len(g.legs), func(i int) bool { return g.legs[i].boardAt >= ready })
				for i := idx; i < len(g.legs); i++ {
					if bestIdx >= 0 && (g.minArrive[i] > bestArrive || (g.minArrive[i] == bestArrive && r.walk >= bestWalk)) {
						break
					}
					sl := g.legs[i]
					if second[sl.idx].Trip == f.Trip {
						continue
					}
					if bestIdx < 0 || sl.arrive < bestArrive || (sl.arrive == bestArrive && r.walk < bestWalk) {
						bestIdx, bestWalk, bestArrive = sl.idx, r.walk, sl.arrive
					}
				}
			}
			if bestIdx < 0 {
				continue
			}
			bestLeg := second[bestIdx]
			d, _ := endOf(dests, bestLeg.Agency, bestLeg.AlightStop)
			out = append(out, railItin{Legs: []railLeg{f, bestLeg}, From: o, To: d, ChangeWalkM: bestWalk,
				Leave: leave, Arrive: bestArrive, WalkM: o.WalkM + d.WalkM + bestWalk})
		}
	}
	for i := range out {
		out[i].WalkSecs = walkSecsFor(out[i].WalkM, speed)
	}
	return pickRailItins(out)
}

// combineRailLegs3 builds 2-transfer (3-leg) journeys: origin -> bridge -> dest,
// used when 0-1 transfer routing finds no connection (e.g. during line cuts).
func combineRailLegs3(first, middle, second []railLeg, origins, dests map[string]railEnd, depart int64, speed float64) []railItin {
	if len(first) == 0 || len(middle) == 0 || len(second) == 0 {
		return nil
	}
	endOf := func(m map[string]railEnd, agency, stop string) (railEnd, bool) {
		e, ok := m[agency+"\x00"+stop]
		return e, ok
	}
	// Index valid second legs by boarding station, sorted by boardAt with suffix-min arrive.
	secSpots, secGroups := indexSecondRailLegs(second, dests, speed)
	if len(secGroups) == 0 {
		return nil
	}

	// Pair each middle leg with its best valid second leg, indexed by m.BoardKey.
	type tail struct {
		midIdx, secIdx int
		boardAt        int64
		walk2          float64
		arrive         int64
	}
	tailsByKey := map[string][]tail{}
	secReachCache := map[string][]railReachableSpot{}
	for mi := range middle {
		m := &middle[mi]
		if m.BoardKey == m.AlightKey {
			continue
		}
		reach := reachableTransferSpots(secReachCache, m.AlightKey, m.AlightLat, m.AlightLon, secSpots, speed)
		bestSecIdx := -1
		var bestWalk2 float64
		var bestArrive int64
		mAlight := m.alightAt()
		for _, r := range reach {
			g := &secGroups[r.idx]
			if g.key == m.BoardKey {
				continue
			}
			ready := mAlight + railChangeSec + r.walkSecs
			idx := sort.Search(len(g.legs), func(i int) bool { return g.legs[i].boardAt >= ready })
			for i := idx; i < len(g.legs); i++ {
				if bestSecIdx >= 0 && (g.minArrive[i] > bestArrive || (g.minArrive[i] == bestArrive && r.walk >= bestWalk2)) {
					break
				}
				sl := g.legs[i]
				if second[sl.idx].Trip == m.Trip {
					continue
				}
				if bestSecIdx < 0 || sl.arrive < bestArrive || (sl.arrive == bestArrive && r.walk < bestWalk2) {
					bestSecIdx, bestWalk2, bestArrive = sl.idx, r.walk, sl.arrive
				}
			}
		}
		if bestSecIdx >= 0 {
			tailsByKey[m.BoardKey] = append(tailsByKey[m.BoardKey], tail{
				midIdx: mi, secIdx: bestSecIdx, boardAt: m.boardAt(), walk2: bestWalk2, arrive: bestArrive,
			})
		}
	}
	if len(tailsByKey) == 0 {
		return nil
	}
	type tailGroup struct {
		key       string
		tails     []tail
		minArrive []int64
	}
	midKeys := make([]string, 0, len(tailsByKey))
	for k := range tailsByKey {
		midKeys = append(midKeys, k)
	}
	sort.Strings(midKeys)
	midSpots := make([]railTransferSpot, len(midKeys))
	midGroups := make([]tailGroup, len(midKeys))
	for i, k := range midKeys {
		ts := tailsByKey[k]
		firstMid := &middle[ts[0].midIdx]
		midSpots[i] = railTransferSpot{key: k, lat: firstMid.BoardLat, lon: firstMid.BoardLon}
		slices.SortStableFunc(ts, func(a, b tail) int {
			if a.boardAt < b.boardAt {
				return -1
			}
			if a.boardAt > b.boardAt {
				return 1
			}
			return 0
		})
		minArr := make([]int64, len(ts))
		minArr[len(ts)-1] = ts[len(ts)-1].arrive
		for j := len(ts) - 2; j >= 0; j-- {
			minArr[j] = min(ts[j].arrive, minArr[j+1])
		}
		midGroups[i] = tailGroup{key: k, tails: ts, minArrive: minArr}
	}

	var out []railItin
	midReachCache := map[string][]railReachableSpot{}
	for _, f := range first {
		o, ok := endOf(origins, f.Agency, f.BoardStop)
		if !ok {
			continue
		}
		leave := f.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
		if leave < depart {
			continue
		}
		reach := reachableTransferSpots(midReachCache, f.AlightKey, f.AlightLat, f.AlightLon, midSpots, speed)
		best := -1
		var bestTail tail
		var bestWalk1 float64
		var bestTotalWalk float64
		var bestArrive int64
		fAlight := f.alightAt()
		for _, r := range reach {
			g := &midGroups[r.idx]
			if g.key == f.BoardKey {
				continue
			}
			ready := fAlight + railChangeSec + r.walkSecs
			idx := sort.Search(len(g.tails), func(i int) bool { return g.tails[i].boardAt >= ready })
			for i := idx; i < len(g.tails); i++ {
				if best >= 0 && (g.minArrive[i] > bestArrive || (g.minArrive[i] == bestArrive && r.walk >= bestTotalWalk)) {
					break
				}
				tl := g.tails[i]
				if middle[tl.midIdx].Trip == f.Trip || second[tl.secIdx].Trip == f.Trip {
					continue
				}
				totalWalk := r.walk + tl.walk2
				if best < 0 || tl.arrive < bestArrive || (tl.arrive == bestArrive && totalWalk < bestTotalWalk) {
					best, bestTail, bestWalk1, bestTotalWalk, bestArrive = 1, tl, r.walk, totalWalk, tl.arrive
				}
			}
		}
		if best < 0 {
			continue
		}
		bestMid, bestSec := middle[bestTail.midIdx], second[bestTail.secIdx]
		dest, _ := endOf(dests, bestSec.Agency, bestSec.AlightStop)
		out = append(out, railItin{
			Legs:        []railLeg{f, bestMid, bestSec},
			From:        o,
			To:          dest,
			ChangeWalkM: bestTotalWalk,
			ChangeWalks: []float64{bestWalk1, bestTail.walk2},
			Leave:       leave,
			Arrive:      bestArrive,
			WalkM:       o.WalkM + dest.WalkM + bestTotalWalk,
		})
	}
	for i := range out {
		out[i].WalkSecs = walkSecsFor(out[i].WalkM, speed)
	}
	return pickRailItins(out)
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
		minCLat, maxCLat, minCLon, maxCLon := spatialGridBounds(pt.lat, pt.lon, railChangeWalkMaxM)
		for cLat := minCLat; cLat <= maxCLat; cLat++ {
			for cLon := minCLon; cLon <= maxCLon; cLon++ {
				for _, st := range snap.spatialMap[[2]int{cLat, cLon}] {
					if !allowed[st.agency.ID] {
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

// pickRailItins sorts by arrival (then fewer changes, less walking, later
// departure) and drops journeys another one beats: leaving no earlier,
// arriving no later, with no more changes.
func pickRailItins(all []railItin) []railItin {
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.Arrive != b.Arrive {
			return a.Arrive < b.Arrive
		}
		if len(a.Legs) != len(b.Legs) {
			return len(a.Legs) < len(b.Legs)
		}
		if a.WalkM != b.WalkM {
			return a.WalkM < b.WalkM
		}
		return a.Leave > b.Leave
	})
	var out []railItin
	for _, c := range all {
		dominated := false
		for _, k := range out {
			if k.Leave >= c.Leave && k.Arrive <= c.Arrive && len(k.Legs) <= len(c.Legs) && k.WalkM <= c.WalkM {
				dominated = true
				break
			}
		}
		if !dominated {
			out = append(out, c)
		}
		if len(out) == railPlanMaxResults {
			break
		}
	}
	return out
}

// applyLiveRailDelays drops the legs of trips the operator has cancelled
// and shifts those of trips it reports a train for by that trip's delay
// (when plausible); others stay timetable.
func applyLiveRailDelays(legs []railLeg) []railLeg {
	pp := rtLivePollers.Load()
	if pp == nil {
		return legs
	}
	snaps := map[string]*rtSnapshot{}
	running := map[string]bool{}
	for _, p := range *pp {
		if s := p.snap.Load(); s != nil {
			snaps[p.src.AgencyID] = s
			for i := range s.Vehicles {
				running[p.src.AgencyID+"\x00"+s.Vehicles[i].TripID] = true
			}
		}
	}
	kept := legs[:0]
	for _, l := range legs {
		s := snaps[l.Agency]
		if s != nil && s.Canceled[l.Trip] {
			continue
		}
		if s != nil && running[l.Agency+"\x00"+l.Trip] {
			if d, ok := s.TripDelays[l.Trip]; ok && int(d) >= railMinDelaySec && int(d) <= railMaxDelaySec {
				l.Delay, l.Live = int64(d), true
			}
		}
		kept = append(kept, l)
	}
	return kept
}

func spatialGridBounds(lat, lon, limitM float64) (minCLat, maxCLat, minCLon, maxCLon int) {
	dLat := (limitM / 110574.0) * 1.05
	cosLat := max(math.Cos(lat*math.Pi/180), 0.1)
	dLon := (limitM / (111320.0 * cosLat)) * 1.05
	return int(math.Floor((lat - dLat) * 100)), int(math.Floor((lat + dLat) * 100)),
		int(math.Floor((lon - dLon) * 100)), int(math.Floor((lon + dLon) * 100))
}

// railPlanOperators returns all GTFS-SQLite-backed Catalonia operators that
// can participate in multimodal journey planning (Rodalies, FGC, TMB Metro/Bus,
// TRAM, AMB, Girona, Lleida, Reus, Tarragona, Sabadell, Terrassa, Rubíbus,
// ATM urban networks, Moventis NAP, and Generalitat interurban buses).
func railPlanOperators() []operatorInfo {
	all := lineOperators()
	out := make([]operatorInfo, 0, len(all))
	for _, info := range all {
		if info.ID == movAgencyID || info.ID == sagalesAgencyID {
			continue // no local GTFS SQLite timetable for these two
		}
		out = append(out, info)
	}
	return out
}

// flattenPlatformGroups collects all unique platform stop IDs across groups
// in sorted order.
func flattenPlatformGroups(groups map[string][]string) []string {
	if len(groups) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(groups))
	var out []string
	for _, plats := range groups {
		for _, id := range plats {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	return out
}

func railEndsByAgency(m map[string]railEnd) (map[string][]string, []string) {
	byAg := map[string][]string{}
	for _, e := range m {
		byAg[e.Agency] = append(byAg[e.Agency], e.StopID)
	}
	keys := make([]string, 0, len(byAg))
	for ag := range byAg {
		sort.Strings(byAg[ag])
		keys = append(keys, ag)
	}
	sort.Strings(keys)
	return byAg, keys
}

func sortedMapKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func collectAgencyPlatforms(
	ends map[string]railEnd,
	agencies []string,
	groupsByIdx []map[string][]string,
	platsByIdx [][]string,
	hasPlats []bool,
) (map[string]railEnd, map[string][]string) {
	groupsMap := make(map[string]map[string][]string, len(agencies))
	platforms := make(map[string][]string, len(agencies))
	for i, ag := range agencies {
		if groupsByIdx[i] != nil {
			groupsMap[ag] = groupsByIdx[i]
		}
		if hasPlats[i] {
			platforms[ag] = platsByIdx[i]
		}
	}
	return buildExpandedRailEnds(ends, groupsMap), platforms
}

// buildExpandedRailEnds maps every expanded platform back to its originating
// railEnd. When two candidate stops share a parent station, the winner is
// chosen deterministically by lowest WalkM, then StopID.
func buildExpandedRailEnds(m map[string]railEnd, groupsByAgency map[string]map[string][]string) map[string]railEnd {
	out := make(map[string]railEnd, len(m))
	if len(m) == 0 {
		return out
	}
	entries := make([]railEnd, 0, len(m))
	for _, e := range m {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Agency != entries[j].Agency {
			return entries[i].Agency < entries[j].Agency
		}
		if entries[i].WalkM != entries[j].WalkM {
			return entries[i].WalkM < entries[j].WalkM
		}
		return entries[i].StopID < entries[j].StopID
	})
	setIfUnset := func(key string, e railEnd) {
		if _, exists := out[key]; !exists {
			out[key] = e
		}
	}
	for _, e := range entries {
		setIfUnset(e.Agency+"\x00"+e.StopID, e)
		if groups := groupsByAgency[e.Agency]; groups != nil {
			for _, id := range groups[e.StopID] {
				setIfUnset(e.Agency+"\x00"+id, e)
			}
		}
	}
	return out
}
