package main

import (
	"sort"
	"strings"
)

// parseRailModesArg converts the worker args "modes" list into a filter set.
func parseRailModesArg(raw any) map[string]bool {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	set := make(map[string]bool, len(list))
	for _, v := range list {
		tok := strings.ToLower(strings.TrimSpace(jsString(v)))
		if tok == "train" {
			tok = "rail"
		}
		if tok == "bus" || tok == "rail" || tok == "metro" || tok == "tram" {
			set[tok] = true
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// railLegCanonicalMode resolves the canonical transit mode ("rail", "metro",
// "tram", "bus") for a railLeg.
func railLegCanonicalMode(agency, line string) string {
	for _, info := range lineOperators() {
		if info.ID == agency {
			return routeModeFor(info, line)
		}
	}
	return "rail"
}

// filterRailLegsByMode filters legs to those whose canonical mode is allowed.
func filterRailLegsByMode(legs []railLeg, modes map[string]bool) []railLeg {
	if len(modes) == 0 || len(legs) == 0 {
		return legs
	}
	out := make([]railLeg, 0, len(legs))
	for _, l := range legs {
		if modeAllowed(modes, railLegCanonicalMode(l.Agency, l.Line)) {
			out = append(out, l)
		}
	}
	return out
}

// combineRailLegsArriveBy builds direct and 1-transfer itineraries arriving at
// or before arriveBy, ranked by latest valid departure descending.
func combineRailLegsArriveBy(first, second []railLeg, origins, dests map[string]railEnd, windowStart, arriveBy int64, speed, maxWalk float64, preference string) []railItin {
	maxWalk = effectiveRailMaxWalk(maxWalk)
	leastWalking := preference == "least_walking"
	var out []railItin
	endOf := func(m map[string]railEnd, agency, stop string) (railEnd, bool) {
		e, ok := m[agency+"\x00"+stop]
		return e, ok
	}
	for _, l := range first {
		o, ok1 := endOf(origins, l.Agency, l.BoardStop)
		d, ok2 := endOf(dests, l.Agency, l.AlightStop)
		if !ok1 || !ok2 || l.BoardKey == l.AlightKey {
			continue
		}
		if railWalkExceedsMax(o.WalkM+d.WalkM, maxWalk) {
			continue
		}
		leave := l.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
		arr := l.alightAt() + int64(walkSecsFor(d.WalkM, speed))
		if leave < windowStart || arr > arriveBy {
			continue
		}
		out = append(out, railItin{
			Legs: []railLeg{l}, From: o, To: d,
			Leave: leave, Arrive: arr, WalkM: o.WalkM + d.WalkM,
		})
	}
	if preference != "direct_only" {
		spots, groups := indexSecondRailLegs(second, dests, speed)
		if len(groups) > 0 {
			reachCache := map[string][]railReachableSpot{}
			for _, f := range first {
				o, ok := endOf(origins, f.Agency, f.BoardStop)
				if !ok || railWalkExceedsMax(o.WalkM, maxWalk) {
					continue
				}
				leave := f.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
				if leave < windowStart || f.alightAt() > arriveBy {
					continue
				}
				reach := reachableTransferSpots(reachCache, f.AlightKey, f.AlightLat, f.AlightLon, spots, speed)
				bestIdx := -1
				var bestWalk, bestTotalWalk float64
				var bestArrive int64
				fAlight := f.alightAt()
				for _, r := range reach {
					if railWalkExceedsMax(o.WalkM+r.walk, maxWalk) {
						break
					}
					g := &groups[r.idx]
					if g.key == f.BoardKey {
						continue
					}
					ready := fAlight + railChangeSec + r.walkSecs
					idx := sort.Search(len(g.legs), func(i int) bool { return g.legs[i].boardAt >= ready })
					for i := idx; i < len(g.legs); i++ {
						sl := g.legs[i]
						if sl.arrive > arriveBy {
							continue
						}
						if second[sl.idx].sameTrip(f) {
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
				bestLeg := second[bestIdx]
				d, _ := endOf(dests, bestLeg.Agency, bestLeg.AlightStop)
				out = append(out, railItin{
					Legs: []railLeg{f, bestLeg}, From: o, To: d, ChangeWalkM: bestWalk,
					Leave: leave, Arrive: bestArrive, WalkM: o.WalkM + d.WalkM + bestWalk,
				})
			}
		}
	}
	for i := range out {
		out[i].WalkSecs = walkSecsFor(out[i].WalkM, speed)
	}
	return pickRailItinsArriveBy(out, preference)
}

// pickRailItinsArriveBy ranks arrive-by itineraries by latest valid departure
// descending (or least walking when requested), keeping distinct routes.
func pickRailItinsArriveBy(all []railItin, preference string) []railItin {
	if len(all) == 0 {
		return nil
	}
	leastWalking := preference == "least_walking"
	sort.SliceStable(all, func(i, j int) bool {
		if leastWalking && all[i].WalkM != all[j].WalkM {
			return all[i].WalkM < all[j].WalkM
		}
		if all[i].Leave != all[j].Leave {
			return all[i].Leave > all[j].Leave
		}
		if len(all[i].Legs) != len(all[j].Legs) {
			return len(all[i].Legs) < len(all[j].Legs)
		}
		return all[i].Arrive < all[j].Arrive
	})
	seen := map[string]bool{}
	var picked []railItin
	for _, it := range all {
		parts := make([]string, len(it.Legs))
		for i, l := range it.Legs {
			parts[i] = l.Agency + ":" + l.Line + ":" + l.BoardStop + ":" + l.AlightStop
		}
		sig := strings.Join(parts, "|")
		if seen[sig] {
			continue
		}
		seen[sig] = true
		picked = append(picked, it)
		if len(picked) >= 4 {
			break
		}
	}
	return picked
}

// filterRailItinsArriveBy filters pre-built multi-leg rail itineraries (e.g.
// from combineRailLegs3) to arriveBy and sorts them by latest valid departure.
func filterRailItinsArriveBy(all []railItin, arriveBy int64, preference string) []railItin {
	kept := make([]railItin, 0, len(all))
	for _, it := range all {
		if it.Arrive <= arriveBy {
			kept = append(kept, it)
		}
	}
	return pickRailItinsArriveBy(kept, preference)
}

// sortMergedArriveBy re-sorts merged bus+rail itineraries by latest valid
// departure descending (or least walking first when requested).
func sortMergedArriveBy(plan *Obj, preference string) {
	if plan == nil {
		return
	}
	all, _ := plan.Get("itineraries").([]any)
	if len(all) <= 1 {
		return
	}
	depOf := func(x any) (int64, float64) {
		o, _ := x.(*Obj)
		if o == nil {
			return 0, 0
		}
		w := o.Num("walkingDistanceMeters")
		if ms, ok := parseDateJS(o.Str("requestedDepartureAt")); ok {
			return ms, w
		}
		if legs, ok := o.Get("legs").([]any); ok && len(legs) > 0 {
			if l0, ok := legs[0].(*Obj); ok {
				if ms, ok := parseDateJS(l0.Str("boardAt")); ok {
					return ms, w
				}
			}
		}
		return 0, w
	}
	sort.SliceStable(all, func(i, j int) bool {
		di, wi := depOf(all[i])
		dj, wj := depOf(all[j])
		if preference == "least_walking" && wi != wj {
			return wi < wj
		}
		return di > dj
	})
	plan.Set("itineraries", all)
}

type railQueryOpts struct {
	isArriveBy bool
	arriveBy   int64
	modes      map[string]bool
}

func parseRailQueryOpts(args *Obj) railQueryOpts {
	tm := jsString(or(args.Get("timeMode"), "depart_at"))
	ab := int64(jsNumber(args.Get("arriveUnix")))
	return railQueryOpts{isArriveBy: tm == "arrive_by" && ab > 0, arriveBy: ab, modes: parseRailModesArg(args.Get("modes"))}
}

func (o railQueryOpts) queryWindow(depart, lookbackSec, win int64) (int64, int64) {
	if o.isArriveBy {
		return o.arriveBy - win - lookbackSec, o.arriveBy
	}
	return depart - lookbackSec, depart + win
}

func (o railQueryOpts) combine2(first, second []railLeg, origins, dests map[string]railEnd, depart, leaveWin int64, speed, maxWalk float64, pref string) []railItin {
	if o.isArriveBy {
		return combineRailLegsArriveBy(first, second, origins, dests, o.arriveBy-leaveWin, o.arriveBy, speed, maxWalk, pref)
	}
	return combineRailLegs(first, second, origins, dests, depart, speed, maxWalk, pref)
}

func (o railQueryOpts) combine3(first, middle, second []railLeg, origins, dests map[string]railEnd, depart, leaveWin int64, speed, maxWalk float64, pref string) []railItin {
	if o.isArriveBy {
		return filterRailItinsArriveBy(combineRailLegs3(first, middle, second, origins, dests, o.arriveBy-leaveWin, speed, maxWalk, pref), o.arriveBy, pref)
	}
	return combineRailLegs3(first, middle, second, origins, dests, depart, speed, maxWalk, pref)
}

func (o railQueryOpts) serializeItins(itins []railItin, depart, now int64, speed float64) []any {
	list := make([]any, 0, len(itins))
	for _, it := range itins {
		refDep := depart
		if o.isArriveBy && it.Leave > 0 {
			refDep = it.Leave
		}
		j := railItinJSON(it, refDep, now, speed)
		if o.isArriveBy {
			j.Set("timeMode", "arrive_by")
			j.Set("requestedArrivalAt", isoString(o.arriveBy*1000))
		}
		list = append(list, j)
	}
	return list
}
