package main

// The next and the last journey by the same lines, and the time to change, for the
// trips inside Mataró that planner.go answers.

import (
	"sync"
)

// cityNet is Mataró's timetable alone, which holds no database.
var cityNet = sync.OnceValue(func() *journeyNet {
	if n := packCity(); n != nil {
		return newJourneyNet([]*netTimetable{n})
	}
	return nil
})

// addCityAround writes them in the itineraries that only have Mataró's buses.
func addCityAround(plan *Obj, departMs float64) {
	net := cityNet()
	if net == nil {
		return
	}
	var s *journeySearch
	for _, x := range plan.Arr("itineraries") {
		it, _ := x.(*Obj)
		if it == nil || it.Has("lastOne") || it.Has("nextOne") {
			continue
		}
		if s == nil {
			depart := int64(departMs / 1000)
			days, _ := (&journeyStore{}).around(nil, net.ops[0], depart)
			s = &journeySearch{ask: &journeyAsk{net: net, days: [][]*netDay{days}, depart: depart, speed: 80, live: []*netLive{nil}, rules: &rideRules{ops: make([][]*routeRule, 1)}}, speed: 80}
		}
		s.cityAround(it)
	}
}

func (s *journeySearch) cityAround(it *Obj) {
	n := s.ask.net.ops[0]
	legs := it.Arr("legs")
	rides := make([]sameRide, len(legs))
	var first, last rideTime
	var connections []any
	for i, x := range legs {
		leg, _ := x.(*Obj)
		if leg == nil {
			return
		}
		from, okF := n.stops.byID[objField(leg, "fromStop").Str("id")]
		to, okT := n.stops.byID[objField(leg, "toStop").Str("id")]
		route := int32(-1)
		for r := range n.routes {
			if reLeadingL.ReplaceAllString(n.routes[r].line, "") == reLeadingL.ReplaceAllString(leg.Str("lineCode"), "") {
				route = int32(r)
			}
		}
		board, okB := parseDateJS(leg.Str("boardAt"))
		alight, okA := parseDateJS(leg.Str("alightAt"))
		if !okF || !okT || !okB || !okA || route < 0 {
			return
		}
		rides[i] = sameRide{route: route, from: uint16(from), to: uint16(to)}
		at := rideTime{leaves: int32(board/1000 - s.ask.depart), arrive: int32(alight/1000 - s.ask.depart)}
		if i == 0 {
			// The timetable's time: the next one is the next of the timetable, however late this is.
			first = at
			late := int32(lateOf(leg))
			first.leaves, first.arrive = first.leaves-late, first.arrive-late
		} else {
			walk := objField(it, "transferWalk")
			need, late := int64(durationSecondsOf(walk))+int64(s.ask.net.between(int32(rides[i-1].to), int32(from))), lateOf(legs[i-1].(*Obj))
			if truthy(leg.Get("staysOn")) {
				need, late = 0, 0 // the bus one is on: late or not, it goes on
			}
			rides[i-1].need = int32(need)
			var w any
			if walk != nil {
				w = walk
			}
			connections = append(connections, connection(w, int64(at.leaves-last.arrive), need, late, notSought))
		}
		last = at
	}
	if len(rides) == 0 {
		return
	}
	if len(connections) > 0 {
		it.Set("connections", connections)
	}
	exact := first.leaves
	gap := int32(90)
	rides[0].times(s, func(t rideTime) {
		if d := max(t.leaves-first.leaves, first.leaves-t.leaves); d < gap {
			gap, exact = d, t.leaves
		}
	})
	first.leaves = exact // the delay may be rounded
	walk := int64(durationSecondsOf(objField(it, "walkFromLastStop")))
	when := func(t *rideTime) *Obj {
		return (&railAround{s.ask.depart + int64(t.leaves), s.ask.depart + int64(t.arrive) + walk}).json()
	}
	next, final := s.around(rides, first, last.arrive)
	if next != nil {
		it.Set("nextOne", when(next))
	}
	if final != nil {
		it.Set("lastOne", when(final))
		it.Set("isLast", final.leaves == first.leaves)
	}
}
