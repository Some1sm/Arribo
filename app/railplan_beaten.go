package main

// The routes of an answer that another one of the same answer beats.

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
		reserved, ok    bool
	}
	options := make([]option, len(all))
	for i, x := range all {
		it, _ := x.(*Obj)
		if it == nil {
			continue
		}
		leave, ok := itinLeaveMs(it)
		arrive, okArrive := parseDateJS(it.Str("arrivalAt"))
		options[i] = option{leave, arrive, it.Num("transfersCount"), it.Num("walkingDistanceMeters"), reservedItinObj(it), ok && okArrive}
	}
	beats := func(a, b option) bool {
		// A train whose seat has to be booked never takes the place of a local journey.
		return a.ok && b.ok && (b.reserved || !a.reserved) && a.leave >= b.leave-beatenSameLeaveMs && a.arrive <= b.arrive && a.changes <= b.changes &&
			a.walked <= b.walked+beatenSameWalkM &&
			(a.leave > b.leave+beatenSameLeaveMs || a.arrive < b.arrive-beatenSameLeaveMs || a.changes < b.changes || a.walked < b.walked-beatenSameWalkM)
	}
	gone := make([]bool, len(all))
	kept := make([]any, 0, len(all))
	for i := range all {
		for j := range all {
			if i != j && !gone[j] && beats(options[j], options[i]) {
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
