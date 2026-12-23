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
	if len(s.rows) == cap(s.rows) { // twice the room each time, up to the most it holds
		s.rows = slices.Grow(s.rows, max(1024, min(len(s.rows), 2*s.n-len(s.rows))))
	}
	s.rows = append(s.rows, incRow{kind: d.kind, vehicle: at, id: d.id, ts: d.ts, delay: d.delay})
	if len(s.rows) >= 2*s.n {
		s.trim()
	}
}

func (s *newestRows) trim() {
	sort.Slice(s.rows, func(i, j int) bool {
		if s.rows[i].ts != s.rows[j].ts {
			return s.rows[i].ts > s.rows[j].ts
		}
		return s.rows[i].id > s.rows[j].id
	})
	if len(s.rows) > s.n {
		s.rows = s.rows[:s.n]
		s.since = s.rows[s.n-1].ts
	}
}

// sorted returns the samples, newest first.
func (s *newestRows) sorted() []incRow {
	s.trim()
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
