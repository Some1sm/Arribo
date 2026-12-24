package main

// What else there is around a journey found: the next one by the same lines, the
// last one of the day, and which of its changes a delay puts at risk.

import (
	"cmp"
	"math"
	"slices"
)

const (
	lateSaysSec  = 120 // a delay worth a word
	riskSpareSec = 180 // with less than this to spare, a late ride puts the change at risk
	lastTries    = 12
)

// railAround is another journey by the same lines.
type railAround struct{ Leave, Arrive int64 }

func (a *railAround) json() *Obj {
	return O("departAt", isoString(a.Leave*1000), "arrivalAt", isoString(a.Arrive*1000))
}

// sameRide is one ride of a journey whatever its hour: a line between two stops.
type sameRide struct {
	op       uint8
	route    int32
	from, to uint16
	need     int32 // seconds from getting off to leaving with the next, the walk included
	why      legHoliday
}

// rideTime is a trip on it, in seconds after the departure asked.
type rideTime struct {
	leaves, arrive int32
	day            int
}

func (s *journeySearch) sameRides(o *journeyOption) []sameRide {
	out := make([]sameRide, len(o.rides))
	for i := range o.rides {
		r := &o.rides[i]
		n := s.ask.net.ops[r.op]
		p := &n.patterns[r.pattern]
		stops := n.stopsOf(p)
		out[i] = sameRide{op: r.op, route: p.route, from: stops[r.board], to: stops[r.alight], why: r.why}
		if i+1 < len(o.rides) {
			out[i].need = s.need(r, &o.rides[i+1])
		}
	}
	return out
}

// need is the least time between two rides of a journey, the walk included.
func (s *journeySearch) need(r, next *journeyRide) int32 {
	return s.ask.net.between(s.stopAt(r, r.alight), s.stopAt(next, next.board)) + s.walk(next.metres-r.metres)
}

// times calls fn with the trips on a ride of the days asked, those that do not run
// left out.
func (r *sameRide) times(s *journeySearch, fn func(rideTime)) {
	n := s.ask.net.ops[r.op]
	for _, c := range n.at[n.atFrom[r.from]:n.atFrom[r.from+1]] {
		p := &n.patterns[c.pattern]
		if p.route != r.route {
			continue
		}
		to := slices.Index(n.stopsOf(p)[c.pos+1:], r.to)
		if to < 0 {
			continue
		}
		b, e := int(c.pos), int(c.pos)+1+to
		rule := s.ask.rules.of(r.op, n, c.pattern)
		for i, d := range s.ask.days[r.op] {
			live, shift := s.ask.live[r.op].on(d, c.pattern), int32(d.start-s.ask.depart)
			for _, lane := range d.lanes[d.from[c.pattern]:d.from[c.pattern+1]] {
				for _, t := range lane.trips {
					left, reached := n.left(t, b), n.reached(t, e)
					late, runs := live.of(t, left)
					if !runs || left < 0 || reached < 0 {
						continue
					}
					if ok, why := rule.ride(d, n, p, t, b, e, d.marks[p.route]); !ok || why != r.why {
						continue
					}
					fn(rideTime{left + shift + late, reached + shift + late, i})
				}
			}
		}
	}
}

// onFrom is when the journey that leaves with that first trip arrives, by the first
// trips that make each change; -1 when it never does.
func (s *journeySearch) onFrom(rides []sameRide, first rideTime) int32 {
	at := first.arrive
	for i := 1; i < len(rides); i++ {
		ready, best := at+rides[i-1].need, int32(-1)
		rides[i].times(s, func(t rideTime) {
			if t.leaves >= ready && (best < 0 || t.arrive < best) {
				best = t.arrive
			}
		})
		if best < 0 {
			return -1
		}
		at = best
	}
	return at
}

// around finds the next journey by the same lines, and the last one of the same
// service day as this one, which leaves with first. The last can be it.
func (s *journeySearch) around(rides []sameRide, first rideTime, arrive int32) (next, last *rideTime) {
	takes := arrive - first.leaves
	var later []rideTime
	same := int32(math.MaxInt32)
	rides[0].times(s, func(t rideTime) {
		if t.leaves > first.leaves+59 && t.leaves < first.leaves+journeyHorizon {
			later = append(later, t)
		}
		if d := max(t.leaves-first.leaves, first.leaves-t.leaves); d < same {
			same, first.day = d, t.day // the day it is of
		}
	})
	slices.SortFunc(later, func(a, b rideTime) int { return cmp.Compare(a.leaves, b.leaves) })
	works := func(t rideTime) *rideTime {
		arrive := s.onFrom(rides, t)
		if arrive < 0 || arrive-t.leaves > 2*takes+journeyLongSec {
			return nil // that is waiting for the morning
		}
		return &rideTime{t.leaves, arrive, t.day}
	}
	for i := 0; i < len(later) && i < lastTries && next == nil; i++ {
		next = works(later[i])
	}
	today := slices.DeleteFunc(later, func(t rideTime) bool { return t.day != first.day })
	for i, tries := len(today)-1, 0; i >= 0 && tries < lastTries && last == nil; i, tries = i-1, tries+1 {
		last = works(today[i])
	}
	if last == nil && len(today) <= lastTries {
		last = &rideTime{first.leaves, arrive, first.day}
	}
	return next, last
}

// railChange is one change of an itinerary.
type railChange struct {
	Need int64     // seconds from getting off to leaving, at the least, the walk included
	Next *railNext // when it is at risk
}

// railNext is the way on for who misses a change.
type railNext struct {
	Line          string
	Color         any
	Leave, Arrive int64
}

// notSought is for a change whose way on nobody looked for: the answer then says nothing
// of it, and not that there is none.
var notSought = &railNext{}

// connection is what an answer says of a change: between gets off and the next leaves
// there are so many seconds. late: of the ride before.
func connection(walk any, between, need, late int64, next *railNext) *Obj {
	mins := func(sec int64) float64 { return math.Floor(float64(sec) / 60) }
	out := O("walk", walk, "minutes", mins(between), "seconds", float64(between), "needSeconds", float64(need), "atRisk", atRisk(late, between, need))
	if atRisk(late, between, need) {
		out.Set("lateMinutes", math.Round(float64(late)/60))
		switch next {
		case notSought:
		case nil:
			out.Set("next", nil)
		default:
			out.Set("next", O("lineCode", next.Line, "lineColor", next.Color, "departAt", isoString(next.Leave*1000), "arrivalAt", isoString(next.Arrive*1000)))
		}
	}
	return out
}

// setLate writes how late a ride with a live time is, and lateOf reads it, in seconds.
func setLate(leg *Obj, sec int64) {
	leg.Set("delayMinutes", math.Round(float64(sec)/60))
	if sec != 0 {
		leg.Set("delaySeconds", float64(sec))
	}
}

func lateOf(leg *Obj) int64 {
	if !truthy(leg.Get("isRealTime")) {
		return 0
	}
	if leg.Has("delaySeconds") {
		return int64(leg.Num("delaySeconds"))
	}
	return int64(leg.Num("delayMinutes")) * 60
}

// atRisk is whether a late ride leaves little to spare for the next.
func atRisk(late, between, need int64) bool {
	return late >= lateSaysSec && between-need < riskSpareSec
}

// ifMissed looks for the way on once the next ride has left: from where one was to
// board it, or from where the ride before ends and all one can walk to from there.
func (p *journeyPool) ifMissed(o *journeyOption, i int) *railNext {
	s, r, next := p.s, &o.rides[i], &o.rides[i+1]
	origins := s.ask.origins
	defer func() { s.ask.origins = origins }()
	net, off := s.ask.net, s.stopAt(r, r.alight)
	later := next.leaves + 1 - s.walk(r.metres) - journeyBoardSec
	s.ask.origins = []journeyEnd{{stop: off, metres: r.metres}, {stop: s.stopAt(next, next.board), metres: next.metres, wait: s.walk(r.metres) - s.walk(next.metres)}}
	for _, w := range net.walks[net.walkFrom[off]:net.walkFrom[off+1]] {
		if m := r.metres + int32(w.metres); w.to != off && m <= s.ask.limit {
			s.ask.origins = append(s.ask.origins, journeyEnd{w.to, m, int32(w.secs) + net.extra[net.opOf[w.to]]})
		}
	}
	s.rivals, s.ask.rides = s.rivals[:0], journeyMaxRides
	s.bound(s.ask.rides-1, p.longest())
	best := journeyFound{arrive: math.MaxInt32}
	for _, f := range s.run(later, later+p.longest()) {
		if !f.check && f.arrive < best.arrive {
			best = f
		}
	}
	if best.arrive == math.MaxInt32 {
		return nil
	}
	first := s.legs(best)[0]
	n := s.ask.net.ops[first.op]
	line, color := shownLine(n.agency, n.routes[n.patterns[first.pattern].route].line)
	return &railNext{line, color, s.ask.depart + int64(first.leaves), s.ask.depart + int64(best.arrive)}
}
