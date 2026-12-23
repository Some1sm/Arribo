package main

// Putting the rides read at both ends of a journey together.

import (
	"cmp"
	"slices"
	"sort"
)

// railEndMemo looks up the end a ride starts or finishes at. Rides come in runs
// at the same stop, so the last answer is kept.
type railEndMemo struct {
	ends         map[string]railEnd
	agency, stop string
	lat, lon     float64
	key          []byte
	found        bool
	end          railEnd
}

func (m *railEndMemo) board(l *railLeg) *railEnd {
	return m.of(l.Agency, l.BoardStop, l.BoardLat, l.BoardLon)
}

func (m *railEndMemo) alight(l *railLeg) *railEnd {
	return m.of(l.Agency, l.AlightStop, l.AlightLat, l.AlightLon)
}

// of is nil for a stop that is not an end; else valid until the next call.
func (m *railEndMemo) of(agency, stop string, lat, lon float64) *railEnd {
	if m.key == nil || m.stop != stop || m.agency != agency || m.lat != lat || m.lon != lon {
		m.agency, m.stop, m.lat, m.lon = agency, stop, lat, lon
		m.key = append(append(append(m.key[:0], agency...), 0), stop...)
		if m.end, m.found = m.ends[string(m.key)]; m.found {
			m.end = m.end.at(lat, lon)
		}
	}
	if !m.found {
		return nil
	}
	return &m.end
}

// combineRailLegs builds direct and one-change journeys from the legs that
// leave an origin station (first) and those that reach a destination
// station (second). speed is walking metres per minute; maxWalk is the
// detour-adjusted walking distance budget in metres.
func combineRailLegs(first, second []railLeg, origins, dests map[string]railEnd, depart int64, speed, maxWalk float64, preference string) []railItin {
	maxWalk = effectiveRailMaxWalk(maxWalk)
	leastWalking := preference == "least_walking"
	var cands []railCand
	type ride struct {
		first, second int // places in the two lists (-1: direct)
		change        float64
	}
	var rides []ride
	from, to := railEndMemo{ends: origins}, railEndMemo{ends: dests}
	// Direct: a leg from an origin station that alights at a destination station.
	for i := range first {
		l := &first[i]
		o, d := from.board(l), to.alight(l)
		if o == nil || d == nil || l.BoardKey == l.AlightKey {
			continue
		}
		if railWalkExceedsMax(o.WalkM+d.WalkM, maxWalk) {
			continue
		}
		leave := l.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
		if leave < depart {
			continue
		}
		cands = append(cands, railCand{legs: 1, at: len(cands), leave: leave,
			arrive: l.alightAt() + int64(walkSecsFor(d.WalkM, speed)), walkM: o.WalkM + d.WalkM})
		rides = append(rides, ride{i, -1, 0})
	}
	// One change: index the second legs by boarding station, sorted by boardAt
	// with suffix-minimum arrival times (and destination walks) for pruning.
	spots, groups := indexSecondRailLegs(second, dests, speed)
	if len(groups) > 0 {
		reachCache := map[string][]railReachableSpot{}
		for i := range first {
			f := &first[i]
			o := from.board(f)
			if o == nil {
				continue
			}
			if railWalkExceedsMax(o.WalkM, maxWalk) {
				continue
			}
			leave := f.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
			if leave < depart {
				continue
			}
			reach := reachableTransferSpots(reachCache, f, spots, speed)
			bestIdx := -1
			var bestWalk float64
			var bestTotalWalk float64
			var bestArrive int64
			fAlight := f.alightAt()
			for _, r := range reach {
				if railWalkExceedsMax(o.WalkM+r.walk, maxWalk) {
					break
				}
				g := &groups[r.idx]
				if g.station == f.BoardKey {
					continue
				}
				ready := fAlight + railChangeSec + r.walkSecs
				idx := sort.Search(len(g.legs), func(i int) bool { return g.legs[i].boardAt >= ready })
				for i := idx; i < len(g.legs); i++ {
					if bestIdx >= 0 {
						if leastWalking {
							minWalk := r.walk + g.minDestWalk[i]
							if minWalk > bestTotalWalk || (minWalk == bestTotalWalk && g.minArrive[i] >= bestArrive) {
								break
							}
						} else if g.minArrive[i] > bestArrive || (g.minArrive[i] == bestArrive && r.walk >= bestWalk) {
							break
						}
					}
					sl := g.legs[i]
					if second[sl.idx].sameTrip(*f) {
						continue
					}
					if railWalkExceedsMax(o.WalkM+r.walk+sl.destWalk, maxWalk) {
						continue
					}
					if leastWalking {
						candWalk := r.walk + sl.destWalk
						if bestIdx < 0 || candWalk < bestTotalWalk || (candWalk == bestTotalWalk && sl.arrive < bestArrive) {
							bestIdx, bestWalk, bestTotalWalk, bestArrive = sl.idx, r.walk, candWalk, sl.arrive
						}
					} else if bestIdx < 0 || sl.arrive < bestArrive || (sl.arrive == bestArrive && r.walk < bestWalk) {
						bestIdx, bestWalk, bestArrive = sl.idx, r.walk, sl.arrive
					}
				}
			}
			if bestIdx < 0 {
				continue
			}
			cands = append(cands, railCand{legs: 2, at: len(cands), leave: leave, arrive: bestArrive,
				walkM: o.WalkM + to.alight(&second[bestIdx]).WalkM + bestWalk})
			rides = append(rides, ride{i, bestIdx, bestWalk})
		}
	}
	// Only the journeys worth showing are written out in full.
	var out []railItin
	for _, k := range pickRailCands(cands, preference) {
		r := rides[k.at]
		legs := []railLeg{first[r.first]}
		if r.second >= 0 {
			legs = append(legs, second[r.second])
		}
		out = append(out, railItin{Legs: legs, From: *from.board(&legs[0]), To: *to.alight(&legs[len(legs)-1]), ChangeWalkM: r.change,
			Leave: k.leave, Arrive: k.arrive, WalkM: k.walkM, WalkSecs: walkSecsFor(k.walkM, speed)})
	}
	return out
}

// combineRailLegs3 builds 2-transfer (3-leg) journeys: origin -> bridge -> dest,
// used when 0-1 transfer routing finds no connection (e.g. during line cuts).
func combineRailLegs3(first, middle, second []railLeg, origins, dests map[string]railEnd, depart int64, speed, maxWalk float64, preference string) []railItin {
	if len(first) == 0 || len(middle) == 0 || len(second) == 0 {
		return nil
	}
	maxWalk = effectiveRailMaxWalk(maxWalk)
	leastWalking := preference == "least_walking"
	from, to := railEndMemo{ends: origins}, railEndMemo{ends: dests}
	// Index valid second legs by boarding station, sorted by boardAt with suffix-min arrive/walk.
	secSpots, secGroups := indexSecondRailLegs(second, dests, speed)
	if len(secGroups) == 0 {
		return nil
	}

	// Pair each middle leg with its Pareto-optimal valid second legs (arrival
	// vs walking distance), indexed by m.BoardKey, so a faster higher-walk
	// second transfer cannot discard a shorter-walk alternative that fits maxWalk.
	type tail struct {
		midIdx, secIdx int
		boardAt        int64
		walk2          float64
		destWalk       float64
		tailWalk       float64 // walk2 + destWalk
		arrive         int64
	}
	tailsByKey := map[string][]tail{}
	secReachCache := map[string][]railReachableSpot{}
	for mi := range middle {
		m := &middle[mi]
		if m.BoardKey == m.AlightKey {
			continue
		}
		reach := reachableTransferSpots(secReachCache, m, secSpots, speed)
		var cands []tail
		dominatedByCands := func(minArr int64, minWalk2, minTailWalk float64) bool {
			for _, c := range cands {
				if c.walk2+c.destWalk <= minTailWalk &&
					(c.arrive < minArr || (c.arrive == minArr && c.walk2 <= minWalk2)) {
					return true
				}
			}
			return false
		}
		mAlight := m.alightAt()
		for _, r := range reach {
			if railWalkExceedsMax(r.walk, maxWalk) {
				break
			}
			g := &secGroups[r.idx]
			if g.station == m.BoardKey {
				continue
			}
			ready := mAlight + railChangeSec + r.walkSecs
			idx := sort.Search(len(g.legs), func(i int) bool { return g.legs[i].boardAt >= ready })
			for i := idx; i < len(g.legs); i++ {
				if dominatedByCands(g.minArrive[i], r.walk, r.walk+g.minDestWalk[i]) {
					break
				}
				sl := g.legs[i]
				if second[sl.idx].sameTrip(*m) {
					continue
				}
				if railWalkExceedsMax(r.walk+sl.destWalk, maxWalk) {
					continue
				}
				cand := tail{
					midIdx:   mi,
					secIdx:   sl.idx,
					boardAt:  m.boardAt(),
					walk2:    r.walk,
					destWalk: sl.destWalk,
					tailWalk: r.walk + sl.destWalk,
					arrive:   sl.arrive,
				}
				if dominatedByCands(cand.arrive, cand.walk2, cand.walk2+cand.destWalk) {
					continue
				}
				n := 0
				for _, c := range cands {
					if cand.walk2+cand.destWalk <= c.walk2+c.destWalk &&
						(cand.arrive < c.arrive || (cand.arrive == c.arrive && cand.walk2 <= c.walk2)) {
						continue
					}
					cands[n] = c
					n++
				}
				cands = append(cands[:n], cand)
			}
		}
		if len(cands) > 1 {
			slices.SortStableFunc(cands, func(a, b tail) int {
				if a.arrive != b.arrive {
					if a.arrive < b.arrive {
						return -1
					}
					return 1
				}
				if a.walk2 != b.walk2 {
					if a.walk2 < b.walk2 {
						return -1
					}
					return 1
				}
				if a.destWalk < b.destWalk {
					return -1
				}
				if a.destWalk > b.destWalk {
					return 1
				}
				return 0
			})
		}
		if len(cands) > 0 {
			tailsByKey[m.boardSpot()] = append(tailsByKey[m.boardSpot()], cands...)
		}
	}
	if len(tailsByKey) == 0 {
		return nil
	}
	type tailGroup struct {
		station     string
		tails       []tail
		minArrive   []int64
		minTailWalk []float64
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
		midSpots[i] = railTransferSpot{key: k, station: firstMid.BoardKey, lat: firstMid.BoardLat, lon: firstMid.BoardLon}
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
		minTW := make([]float64, len(ts))
		minArr[len(ts)-1] = ts[len(ts)-1].arrive
		minTW[len(ts)-1] = ts[len(ts)-1].tailWalk
		for j := len(ts) - 2; j >= 0; j-- {
			minArr[j] = min(ts[j].arrive, minArr[j+1])
			minTW[j] = min(ts[j].tailWalk, minTW[j+1])
		}
		midGroups[i] = tailGroup{station: firstMid.BoardKey, tails: ts, minArrive: minArr, minTailWalk: minTW}
	}

	var out []railItin
	midReachCache := map[string][]railReachableSpot{}
	for i := range first {
		f := &first[i]
		o := from.board(f)
		if o == nil {
			continue
		}
		if railWalkExceedsMax(o.WalkM, maxWalk) {
			continue
		}
		leave := f.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
		if leave < depart {
			continue
		}
		reach := reachableTransferSpots(midReachCache, f, midSpots, speed)
		best := -1
		var bestTail tail
		var bestWalk1 float64
		var bestTotalWalk float64
		var bestJourneyWalk float64
		var bestArrive int64
		fAlight := f.alightAt()
		for _, r := range reach {
			if railWalkExceedsMax(o.WalkM+r.walk, maxWalk) {
				break
			}
			g := &midGroups[r.idx]
			if g.station == f.BoardKey {
				continue
			}
			ready := fAlight + railChangeSec + r.walkSecs
			idx := sort.Search(len(g.tails), func(i int) bool { return g.tails[i].boardAt >= ready })
			for i := idx; i < len(g.tails); i++ {
				if best >= 0 {
					if leastWalking {
						minWalk := r.walk + g.minTailWalk[i]
						if minWalk > bestJourneyWalk || (minWalk == bestJourneyWalk && g.minArrive[i] >= bestArrive) {
							break
						}
					} else if g.minArrive[i] > bestArrive || (g.minArrive[i] == bestArrive && r.walk >= bestTotalWalk) {
						break
					}
				}
				tl := g.tails[i]
				if middle[tl.midIdx].sameTrip(*f) || second[tl.secIdx].sameTrip(*f) {
					continue
				}
				if railWalkExceedsMax(o.WalkM+r.walk+tl.walk2+tl.destWalk, maxWalk) {
					continue
				}
				totalWalk := r.walk + tl.walk2
				if leastWalking {
					candWalk := r.walk + tl.tailWalk
					if best < 0 || candWalk < bestJourneyWalk || (candWalk == bestJourneyWalk && tl.arrive < bestArrive) {
						best, bestTail, bestWalk1, bestTotalWalk, bestJourneyWalk, bestArrive = 1, tl, r.walk, totalWalk, candWalk, tl.arrive
					}
				} else if best < 0 || tl.arrive < bestArrive || (tl.arrive == bestArrive && totalWalk < bestTotalWalk) {
					best, bestTail, bestWalk1, bestTotalWalk, bestArrive = 1, tl, r.walk, totalWalk, tl.arrive
				}
			}
		}
		if best < 0 {
			continue
		}
		bestMid, bestSec := middle[bestTail.midIdx], second[bestTail.secIdx]
		dest := to.alight(&bestSec)
		out = append(out, railItin{
			Legs:        []railLeg{*f, bestMid, bestSec},
			From:        *o,
			To:          *dest,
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
	return pickRailItins(out, preference)
}

// railCand is what decides whether a journey is worth showing; at is its place
// among the others.
type railCand struct {
	legs, at      int
	leave, arrive int64
	walkM         float64
}

func pickRailItins(all []railItin, preference string) []railItin {
	cands := make([]railCand, len(all))
	for i := range all {
		it := &all[i]
		cands[i] = railCand{legs: len(it.Legs), at: i, leave: it.Leave, arrive: it.Arrive, walkM: it.WalkM}
	}
	var out []railItin
	for _, c := range pickRailCands(cands, preference) {
		out = append(out, all[c.at])
	}
	return out
}

// pickRailCands sorts candidates according to preference ("least_walking" sorts
// by walking distance first; otherwise arrival first) and drops journeys another
// one beats: leaving no earlier, arriving no later, with no more changes and no
// more walking.
func pickRailCands(all []railCand, preference string) []railCand {
	slices.SortFunc(all, func(a, b railCand) int {
		walk, arrive, legs := cmp.Compare(a.walkM, b.walkM), cmp.Compare(a.arrive, b.arrive), a.legs-b.legs
		if preference == "least_walking" {
			return cmp.Or(walk, arrive, legs, cmp.Compare(b.leave, a.leave), a.at-b.at)
		}
		return cmp.Or(arrive, legs, walk, cmp.Compare(b.leave, a.leave), a.at-b.at)
	})
	var out []railCand
	direct := false
	for _, c := range all {
		if slices.ContainsFunc(out, func(k railCand) bool {
			return k.leave >= c.leave && k.arrive <= c.arrive && k.legs <= c.legs && k.walkM <= c.walkM
		}) {
			continue
		}
		if len(out) < railPlanMaxResults {
			out = append(out, c)
			direct = direct || c.legs == 1
		} else if c.legs == 1 && !direct {
			// A later journey without changes takes the last place.
			out[len(out)-1], direct = c, true
		}
		if len(out) == railPlanMaxResults && direct {
			break
		}
	}
	return out
}
