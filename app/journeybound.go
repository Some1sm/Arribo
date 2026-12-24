package main

// The least time from every stop to the destination, whatever the hour: every line
// at its quickest, without waiting. A search that knows it leaves out at once what
// cannot arrive in time.

import (
	"math"
	"slices"
)

const journeyFar = math.MaxInt32 / 4

// journeyBound is by how many rides are left: ready is from being able to board at a
// stop, off from getting off there, the time to change included.
type journeyBound struct {
	ready, off [journeyMaxRides + 1][]int32
	better     [journeyMaxRides + 1][]int32 // the stops whose change got quicker with this ride more
	limit      [journeyMaxRides + 1]int32   // what takes longer is not worked out; 0 when nothing is
	marked     []int32
}

// quickest notes, of each stop of each pattern, the least seconds to the next one.
func (n *netTimetable) quickest() {
	n.quick = make([]uint16, len(n.calls))
	for i := range n.patterns {
		p := &n.patterns[i]
		quick := n.quick[p.call : p.call+int32(p.n)]
		for j := range quick {
			quick[j] = netNever
		}
		seen := int32(-1)
		for t := p.trip; t < p.end; t++ {
			if n.trips[t].profile == seen {
				continue
			}
			seen = n.trips[t].profile
			f := n.profiles[seen]
			for j := range int32(p.n) - 1 {
				left, reached := n.times[f.left+j], n.times[f.reached+j+1]
				if left == netNever || reached == netNever {
					quick[j] = 0
				} else {
					quick[j] = min(quick[j], uint16(max(0, int(reached)-int(left))))
				}
			}
		}
	}
}

// boundStart is the destination, with no ride left.
func (s *journeySearch) boundStart() {
	b, stops := &s.least, len(s.ask.net.lat)
	for k := range b.ready {
		if len(b.ready[k]) != stops {
			b.ready[k], b.off[k] = make([]int32, stops), make([]int32, stops)
		}
	}
	for i := range stops {
		b.ready[0][i], b.off[0][i] = journeyFar, journeyFar
	}
	b.limit = [journeyMaxRides + 1]int32{0: journeyFar}
	b.better[0] = b.better[0][:0]
	for _, e := range s.ask.dests {
		b.better[0] = append(b.better[0], e.stop)
	}
}

// bound works them out from the destination back for that many rides, but for the
// stops from which it takes longer than the limit. A search that needs further than an
// earlier one did gets some more than it asks, not to begin again each time.
func (s *journeySearch) bound(rides int, limit int32) {
	a := s.ask
	net, b := a.net, &s.least
	was := s.busy
	s.busy = true
	k := 1
	for k <= rides && b.limit[k] >= limit {
		k++
	}
	if k <= rides && b.limit[k] > 0 {
		limit += limit/4 + 600
	}
	for ; k <= rides; k++ {
		limit = min(limit, b.limit[k-1])
		b.limit[k] = limit
		marked := b.marked[:0]
		ready, off, before := b.ready[k], b.off[k], b.off[k-1]
		copy(ready, b.ready[k-1])
		copy(off, before)
		for _, stop := range b.better[k-1] {
			op := net.opOf[stop]
			n, at := net.ops[op], stop-net.base[op]
			for _, c := range n.at[n.atFrom[at]:n.atFrom[at+1]] {
				i := s.base[op] + c.pattern
				s.queued[i>>6] |= 1 << (i & 63)
				s.first[i] = max(s.first[i], c.pos)
			}
		}
		op := 0
		s.inOrder()
		for _, i := range s.queue {
			for op+1 < len(s.base) && i >= s.base[op+1] {
				op++
			}
			last := int(s.first[i])
			s.first[i] = -1
			n := net.ops[op]
			pattern := i - s.base[op]
			if a.without.line(uint8(op), n.patterns[pattern].route) || !slices.ContainsFunc(a.days[op], func(d *netDay) bool { return d.from[pattern] < d.from[pattern+1] }) {
				continue
			}
			p := &n.patterns[pattern]
			calls, quick, base := n.stopsOf(p), n.quick[p.call:p.call+int32(p.n)], net.base[op]
			left := int32(journeyFar)
			for pos := last; pos >= 0; pos-- {
				stop := base + int32(calls[pos])
				if left < journeyFar {
					if left += int32(quick[pos]); left > limit {
						left = journeyFar
					} else if left < ready[stop] {
						ready[stop] = left
						if !s.isMark[stop] {
							s.isMark[stop] = true
							marked = append(marked, stop)
						}
					}
				}
				if e := s.egress[stop]; e >= 0 {
					left = min(left, s.walk(e))
				}
				if before[stop] < journeyFar {
					left = min(left, before[stop])
				}
			}
		}
		// The stops whose change got quicker are the next round's.
		better := b.better[k][:0]
		slices.Sort(marked) // next to each other in memory
		for _, stop := range marked {
			s.isMark[stop] = false
			extra := net.extra[net.opOf[stop]]
			for _, w := range net.walks[net.walkFrom[stop]:net.walkFrom[stop+1]] {
				if at := ready[stop] + int32(w.secs) + extra + s.walk(int32(w.metres)); at < off[w.to] {
					if off[w.to] == before[w.to] {
						better = append(better, w.to)
					}
					off[w.to] = at
				}
			}
		}
		b.better[k], b.marked = better, marked
	}
	s.busy = was
}
