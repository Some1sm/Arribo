package main

// The latest one can be at a stop and still arrive in time, by how many rides are left.
// journeybound.go knows how long the way takes, but not that the bus of that way leaves
// in five hours: until then a search would go everywhere one can be back from. And to
// arrive by a time it says when to leave.

const (
	journeyLateRides = 2 // rides left from which a search that leaves at a time works it out
	journeyNever     = -journeyFar
)

// journeyLateStops: a search that goes on from fewer stops is done sooner without it.
var journeyLateStops = 1500

// journeyLate is by how many rides are left, as in journeyBound: ready is being able to
// board, off is getting off.
type journeyLate struct {
	ready, off [journeyMaxRides + 1][]int32
	better     []int32 // the stops whose change got later with the last ride more
	rides      int     // it is worked out for so many, 0 for none
	by, from   int32   // to arrive by that time, for who does not leave before that one
	board      []int32 // of the pattern looked along: the latest one can board at each of its stops
	on         bool    // for the rounds that are left
}

// lateness works it out for who has to arrive by a time, with up to so many rides left. It
// never says too early: a rule that keeps one from a ride, or a cancelled trip, is not
// looked at, and a late trip counts as late as it could be.
func (s *journeySearch) lateness(by int32, rides int) {
	net, l := s.ask.net, &s.late
	was := s.busy
	s.busy = true
	if !l.holds(by, s.later, 1) {
		if len(l.off[0]) != len(net.lat) {
			l.ready[0], l.off[0] = make([]int32, len(net.lat)), make([]int32, len(net.lat))
			for i := range l.off[0] {
				l.ready[0][i], l.off[0][i] = journeyNever, journeyNever
			}
		}
		l.better, l.rides, l.by, l.from = l.better[:0], 0, by, s.later
		for _, e := range s.ask.dests {
			l.better = append(l.better, e.stop)
		}
	}
	for ; l.rides < rides; l.rides++ {
		k := l.rides + 1
		if len(l.off[k]) != len(net.lat) {
			l.ready[k], l.off[k] = make([]int32, len(net.lat)), make([]int32, len(net.lat))
		}
		ready, off, before := l.ready[k], l.off[k], l.off[k-1]
		copy(ready, l.ready[k-1])
		copy(off, before)
		for _, stop := range l.better {
			op := net.opOf[stop]
			n, at := net.ops[op], stop-net.base[op]
			for _, c := range n.at[n.atFrom[at]:n.atFrom[at+1]] {
				i := s.base[op] + c.pattern
				s.queued[i>>6] |= 1 << (i & 63)
				s.first[i] = max(s.first[i], c.pos)
			}
		}
		marked := s.least.marked[:0]
		op := 0
		s.inOrder()
		for _, i := range s.queue {
			for op+1 < len(s.base) && i >= s.base[op+1] {
				op++
			}
			last := int(s.first[i])
			s.first[i] = -1
			if pattern := i - s.base[op]; !s.ask.without.line(uint8(op), net.ops[op].patterns[pattern].route) {
				marked = s.lateAlong(uint8(op), pattern, last, by, k, marked)
			}
		}
		l.better = l.better[:0]
		for _, stop := range marked {
			extra := net.extra[net.opOf[stop]]
			for _, w := range net.walks[net.walkFrom[stop]:net.walkFrom[stop+1]] {
				if at := ready[stop] - int32(w.secs) - extra - s.walk(int32(w.metres)); at > off[w.to] {
					if off[w.to] == before[w.to] {
						l.better = append(l.better, w.to)
					}
					off[w.to] = at
				}
			}
		}
		s.least.marked = marked
	}
	s.busy = was
}

// holds is whether what is known goes for who arrives by a time, leaves from another on and
// has so many rides left.
func (l *journeyLate) holds(by, from int32, rides int) bool {
	return l.rides >= max(rides, 1) && l.by == by && l.from <= from
}

// lastLeave is the latest one can leave to arrive by a time, with so many rides, if one
// need not leave before from: at most, for lateness never says too early.
func (s *journeySearch) lastLeave(from, by int32, rides int) int32 {
	s.later = from
	s.lateness(by, rides)
	last := int32(journeyNever)
	for _, e := range s.ask.origins {
		last = max(last, s.late.ready[rides][e.stop]-e.wait-journeyBoardSec-s.walk(e.metres))
	}
	return last
}

// stillOf works out until when boarding a pattern at each stop is of use, with its rides at
// their quickest and so many left after it, and whether one is at any of them by then.
func (s *journeySearch) stillOf(n *netTimetable, p *netPattern, base int32, from, left int) bool {
	l, stops, quick := &s.late, n.stopsOf(p), n.quick[p.call:p.call+int32(p.n)]
	if cap(l.board) < len(stops) {
		l.board = make([]int32, len(stops), 2*len(stops))
	}
	l.board = l.board[:len(stops)]
	until, use := int32(journeyNever), false
	for pos := len(stops) - 1; pos >= from; pos-- {
		stop := base + int32(stops[pos])
		if until > journeyNever {
			until -= int32(quick[pos])
		}
		l.board[pos] = until
		if until >= s.later {
			for i := s.bags[stop]; i >= 0 && !use; i = s.readies[i].next {
				use = s.readies[i].at <= until
			}
		}
		until = max(until, l.off[left][stop])
		if e := s.egress[stop]; e >= 0 {
			until = max(until, s.best-s.walk(e))
		}
	}
	return use
}

// lateAlong looks along a pattern from its end: the last trip that still gets one off in
// time somewhere further on is the last to board.
func (s *journeySearch) lateAlong(op uint8, pattern int32, last int, by int32, k int, marked []int32) []int32 {
	net, known, ready, before := s.ask.net, s.late.ready[k-1], s.late.ready[k], s.late.off[k-1]
	n := net.ops[op]
	stops, base := n.stopsOf(&n.patterns[pattern]), net.base[op]
	for day, d := range s.ask.days[op] {
		shift, slack, early := s.shift[op][day], int32(0), int32(0)
		if s.ask.live[op].on(d, pattern) != nil {
			slack, early = railMaxDelaySec, -railMinDelaySec
		}
		for li := d.from[pattern]; li < d.from[pattern+1]; li++ {
			lane := &d.lanes[li]
			if lane.last+shift+slack < s.later {
				continue
			}
			place := -1
			for pos := last; pos >= 0; pos-- {
				stop := base + int32(stops[pos])
				if place >= 0 {
					left := int32(-1)
					for i := place; i >= 0 && left < 0; i-- {
						left = n.left(lane.trips[i], pos)
					}
					if left += shift + slack; left > ready[stop] && left >= s.later {
						if ready[stop] == known[stop] {
							marked = append(marked, stop)
						}
						ready[stop] = left
					}
				}
				off := before[stop]
				if e := s.egress[stop]; e >= 0 {
					off = max(off, by-s.walk(e))
				}
				if off > journeyNever {
					place = n.lastBy(lane, pos, off-shift+early, place)
				}
			}
		}
	}
	return marked
}

// lastBy is the place of the last trip of a lane that reaches a stop by a time, from a
// place on; that place when there is none later.
func (n *netTimetable) lastBy(lane *netLane, pos int, by int32, place int) int {
	lo, hi := place, len(lane.trips) // lo reaches it in time, hi does not
	for lo+1 < hi {
		mid := (lo + hi) / 2
		at := n.reached(lane.trips[mid], pos)
		if at < 0 { // not all of them set down here: one by one
			for i := hi - 1; i > lo; i-- {
				if at := n.reached(lane.trips[i], pos); at >= 0 && at <= by {
					return i
				}
			}
			return lo
		}
		if at <= by {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}
