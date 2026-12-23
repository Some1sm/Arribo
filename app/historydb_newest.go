package main

import (
	"math"
	"slices"
	"sort"
)

// incRow is one clustering sample.
type incRow struct {
	kind    *delayKind
	id      int64
	ts      float64
	delay   float64
	vehicle int32 // in newestRows.vehicles
}

// newestRows keeps the newest n samples it is given.
type newestRows struct {
	n     int
	rows  []incRow
	since float64 // older samples cannot be among them

	vehicles []string
	vehicle  map[int64]int32
}

func newestIncRows(n int) *newestRows {
	return &newestRows{n: n, since: math.Inf(-1), vehicle: map[int64]int32{}}
}

func (s *newestRows) add(d *delayRow) {
	if d.ts < s.since {
		return
	}
	at, ok := s.vehicle[d.vehicle]
	if !ok {
		at = int32(len(s.vehicles))
		s.vehicle[d.vehicle], s.vehicles = at, append(s.vehicles, d.vehicleID)
	}
	row := incRow{kind: d.kind, vehicle: at, id: d.id, ts: d.ts, delay: d.delay}
	if len(s.rows) < s.n {
		if len(s.rows) == cap(s.rows) { // twice the room each time, up to the most it holds
			s.rows = slices.Grow(s.rows, max(1024, min(len(s.rows), s.n-len(s.rows))))
		}
		if s.rows = append(s.rows, row); len(s.rows) == s.n {
			for i := s.n/2 - 1; i >= 0; i-- {
				s.sink(i)
			}
			s.since = s.rows[0].ts
		}
		return
	}
	if !row.before(&s.rows[0]) {
		return
	}
	s.rows[0] = row
	s.sink(0)
	s.since = s.rows[0].ts
}

// before reports whether r comes before q: newest first.
func (r *incRow) before(q *incRow) bool {
	if r.ts != q.ts {
		return r.ts > q.ts
	}
	return r.id > q.id
}

// sink puts row i in its place. A full list is a heap, its oldest row on top.
func (s *newestRows) sink(i int) {
	row := s.rows[i]
	for {
		kid := 2*i + 1
		if kid >= len(s.rows) {
			break
		}
		if kid+1 < len(s.rows) && s.rows[kid].before(&s.rows[kid+1]) {
			kid++
		}
		if !row.before(&s.rows[kid]) {
			break
		}
		s.rows[i] = s.rows[kid]
		i = kid
	}
	s.rows[i] = row
}

// sorted returns the samples, newest first. Nothing is added after it.
func (s *newestRows) sorted() []incRow {
	sort.Slice(s.rows, func(i, j int) bool { return s.rows[i].before(&s.rows[j]) })
	return s.rows
}

// take gives the candidates, best first, and lets go of them.
func (h *incidentTopKHeap) take() []incidentCand {
	items := h.items
	h.items = nil
	sort.Slice(items, func(i, j int) bool {
		return incidentCandBetter(items[i], items[j])
	})
	return items
}
