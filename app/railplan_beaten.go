package main

// The answer put together: the train journeys beside the bus ones, without the
// routes that another one of the same answer beats.

import "sort"

// Departures and walks this close are the same.
const (
	beatenSameLeaveMs = 60000
	beatenSameWalkM   = 50.0
)

// dropBeatenItineraries removes, from the merged answer, every route that
// another one equals or betters in all of: leaving no earlier, arriving no
// later, no more changes and no more walking, and betters in at least one.
// The bus planner and the train planner each know only their own routes.
func dropBeatenItineraries(plan *Obj) {
	all := plan.Arr("itineraries")
	if len(all) < 2 {
		return
	}
	type option struct {
		leave, arrive   int64
		changes, walked float64
		aside, ok       bool
		linked          bool
	}
	options := make([]option, len(all))
	for i, x := range all {
		it, _ := x.(*Obj)
		if it == nil {
			continue
		}
		leave, ok := itinLeaveMs(it)
		arrive, okArrive := parseDateJS(it.Str("arrivalAt"))
		options[i] = option{leave, arrive, it.Num("transfersCount"), it.Num("walkingDistanceMeters"), asideItinObj(it), ok && okArrive, truthy(it.Get("linked"))}
	}
	beats := func(a, b option) bool {
		// A journey to check before going never takes the place of a sure one.
		return a.ok && b.ok && (b.aside || !a.aside) && a.leave >= b.leave-beatenSameLeaveMs && a.arrive <= b.arrive && a.changes <= b.changes &&
			a.walked <= b.walked+beatenSameWalkM &&
			(a.leave > b.leave+beatenSameLeaveMs || a.arrive < b.arrive-beatenSameLeaveMs || a.changes < b.changes || a.walked < b.walked-beatenSameWalkM)
	}
	gone := make([]bool, len(all))
	kept := make([]any, 0, len(all))
	for i := range all {
		for j := range all {
			if i != j && !gone[j] && !options[i].linked && beats(options[j], options[i]) {
				gone[i] = true
				break
			}
		}
		if !gone[i] {
			kept = append(kept, all[i])
		}
	}
	if len(kept) < len(all) {
		plan.Set("itineraries", kept)
		plan.Set("count", float64(len(kept)))
	}
}

// mergeRailItineraries adds the train journeys to the bus planner's answer,
// ordered as the preference says (fastest: arrival; least_walking: walking
// then arrival; direct_only: no changes).
func mergeRailItineraries(plan *Obj, rail []any, preference string) {
	if plan == nil || len(rail) == 0 {
		return
	}
	if preference == "direct_only" {
		kept := rail[:0]
		for _, x := range rail {
			if o, _ := x.(*Obj); o != nil && o.Num("transfersCount") == 0 {
				kept = append(kept, x)
			}
		}
		rail = kept
		if len(rail) == 0 {
			return
		}
	}
	all, _ := plan.Get("itineraries").([]any)
	all = append(append([]any{}, all...), rail...)
	key := func(x any) (string, float64) {
		o, _ := x.(*Obj)
		if o == nil {
			return "", 0
		}
		return jsString(o.Get("arrivalAt")), o.Num("walkingDistanceMeters")
	}
	sort.SliceStable(all, func(i, j int) bool {
		ai, wi := key(all[i])
		aj, wj := key(all[j])
		if preference == "least_walking" && wi != wj {
			return wi < wj
		}
		return ai < aj
	})
	if plan.Has("arriveBy") && !truthy(plan.Get("tooLate")) {
		byClock(all)
	}
	plan.Set("itineraries", all)
	plan.Set("count", float64(len(all)))
	if !truthy(plan.Get("success")) {
		plan.Set("success", true)
		plan.Delete("error")
	}
}

// itinLeaveMs is when the traveller has to be at the start of an itinerary.
func itinLeaveMs(itin *Obj) (int64, bool) {
	legs := itin.Arr("legs")
	if len(legs) == 0 {
		return 0, false
	}
	first, _ := legs[0].(*Obj)
	if first == nil {
		return 0, false
	}
	board, ok := parseDateJS(first.Str("boardAt"))
	if !ok {
		return 0, false
	}
	return board - int64(durationSecondsOf(objField(itin, "walkToFirstStop"))*1000), true
}
