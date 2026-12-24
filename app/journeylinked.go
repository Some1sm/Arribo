package main

// The trip a link names (web/src/pages/plan/link.ts). A search from a little before it
// leaves has it nearly always, but others can have taken its place among the few
// shown, so it is looked for by its lines, stops and hour.

import (
	"math"
	"slices"
	"strings"
	"time"
)

// linkedSlackSec is how far from its hour the trip can be now and still be the same.
const linkedSlackSec = 15 * 60

// linked finds it by the id of the itinerary and the clock its first ride leaves at by
// the timetable, in minutes of the day; by: seconds by when to arrive, or 0.
func (p *journeyPool) linked(id string, clock, by int32) *journeyOption {
	s := p.s
	net := s.ask.net
	named := ridesOfID(id)
	if len(named) == 0 || len(named) > journeyMaxRides {
		return nil
	}
	var rides []journeyRide
	for i, f := range named {
		op := slices.IndexFunc(net.ops, func(n *netTimetable) bool { return n.agency == f[0] })
		if op < 0 {
			return nil
		}
		n := net.ops[op]
		from, okFrom := n.stops.byID[f[len(f)-2]]
		to, okTo := n.stops.byID[f[len(f)-1]]
		if !okFrom || !okTo {
			return nil
		}
		metres, ready := int32(0), int32(0)
		if i == 0 {
			at := slices.IndexFunc(s.ask.origins, func(e journeyEnd) bool { return e.stop == net.base[op]+from })
			if at < 0 {
				return nil
			}
			metres = s.ask.origins[at].metres
		} else {
			before := &rides[i-1]
			walk, ok := net.walkOf(s.stopAt(before, before.alight), net.base[op]+from)
			down, up := s.stopAt(before, before.alight), net.base[op]+from
			if !ok || s.ask.stepFree && (net.climb(down) || net.climb(up) || net.stairs(down, up)) {
				return nil
			}
			metres = before.metres + walk
			ready = before.arrive + net.between(down, up) + s.walk(walk)
		}
		best, least := journeyRide{}, int32(math.MaxInt32)
		s.eachRide(uint8(op), f[1], uint16(from), uint16(to), func(r journeyRide) {
			apart := r.leaves - ready // the next one that leaves
			if i == 0 {
				h, m, sec := time.Unix(s.ask.depart+int64(r.leaves-r.delay), 0).In(madrid).Clock()
				gap := (int32(h*3600+m*60+sec) - clock*60 + 86400) % 86400
				gap = min(gap, 86400-gap)
				if gap > linkedSlackSec || r.leaves < -linkedSlackSec || r.leaves > 86400-linkedSlackSec || by > 0 && r.arrive > by {
					return
				}
				days := r.leaves / 86400 // the nearest day of those with that hour
				if by > 0 {
					days = (by - r.leaves) / 86400
				}
				apart = gap*4 + days
			} else if apart < 0 {
				return
			}
			if apart < least {
				best, least = r, apart
			}
		})
		if least == math.MaxInt32 {
			return nil
		}
		best.metres = metres
		rides = append(rides, best)
	}
	last := &rides[len(rides)-1]
	at := slices.IndexFunc(s.ask.dests, func(e journeyEnd) bool { return e.stop == s.stopAt(last, last.alight) })
	if at < 0 {
		return nil
	}
	s.leaveLater(rides)
	egress := s.ask.dests[at].metres
	o := &journeyOption{rides: rides, metres: last.metres + egress, arrive: last.arrive + s.walk(egress)}
	if by > 0 && o.arrive > by {
		return nil
	}
	o.leave = rides[0].leaves - journeyBoardSec - s.walk(rides[0].metres)
	o.check = slices.ContainsFunc(rides, func(r journeyRide) bool { return r.check })
	o.unsure = slices.ContainsFunc(rides, func(r journeyRide) bool { return r.why == rideUnsure })
	return o
}

// ridesOfID splits an itinerary's id into its rides: agency, line, trip, stop, stop. A
// trip's own id can have ":" (Renfe) and "|" (FGC) in it.
func ridesOfID(id string) (rides [][]string) {
	rest, ok := strings.CutPrefix(id, "rail|")
	if !ok {
		return nil
	}
	ride := ""
	for part := range strings.SplitSeq(rest, "|") {
		ride += part
		if f := strings.Split(ride, ":"); len(f) >= 5 {
			rides, ride = append(rides, f), ""
		} else {
			ride += "|"
		}
	}
	if ride != "" {
		return nil
	}
	return rides
}

// walkOf is the metres from a stop to another where one can change.
func (j *journeyNet) walkOf(from, to int32) (int32, bool) {
	for _, w := range j.walks[j.walkFrom[from]:j.walkFrom[from+1]] {
		if w.to == to {
			return int32(w.metres), true
		}
	}
	return 0, false
}

// eachRide calls fn with the trips of a line between two stops on the days asked.
func (s *journeySearch) eachRide(op uint8, line string, from, to uint16, fn func(r journeyRide)) {
	n := s.ask.net.ops[op]
	for _, c := range n.at[n.atFrom[from]:n.atFrom[from+1]] {
		p := &n.patterns[c.pattern]
		if n.routes[p.route].line != line || s.ask.without.line(op, p.route) {
			continue
		}
		on := slices.Index(n.stopsOf(p)[c.pos+1:], to)
		if on < 0 {
			continue
		}
		b, e := int(c.pos), int(c.pos)+1+on
		rule := s.ask.rules.of(op, n, c.pattern)
		for i, d := range s.ask.days[op] {
			live, shift := s.ask.live[op].on(d, c.pattern), int32(d.start-s.ask.depart)
			for _, lane := range d.lanes[d.from[c.pattern]:d.from[c.pattern+1]] {
				for _, t := range lane.trips {
					left, reached := n.left(t, b), n.reached(t, e)
					late, runs := live.of(t, left)
					if !runs || left < 0 || reached < 0 {
						continue
					}
					ok, why := rule.ride(d, n, p, t, b, e, d.marks[p.route])
					if !ok {
						continue
					}
					fn(journeyRide{trip: t, pattern: c.pattern, leaves: left + shift + late, arrive: reached + shift + late, delay: late,
						board: int16(b), alight: int16(e), op: op, day: uint8(i), check: why != 0 || rule.booked(), why: why})
				}
			}
		}
	}
}

// sameTrip is whether two options are the same rides.
func (o *journeyOption) sameTrip(k journeyOption) bool {
	return slices.EqualFunc(o.rides, k.rides, func(a, b journeyRide) bool {
		return a.op == b.op && a.trip == b.trip && a.day == b.day && a.board == b.board && a.alight == b.alight
	})
}
