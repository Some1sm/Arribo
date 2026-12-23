package main

// Lines the Generalitat publishes under its own code and an operator publishes
// too. The operator's timetable is the one shown, but the two are not equal: a
// ride between places the operator does not join is kept, and one that only the
// Generalitat has at that time is offered as unsure.

import (
	"math"
	"slices"
	"sync"
)

const (
	railCoverM     = 400.0 // stops this close are the same place
	railSameBusSec = 480   // two timetables that far apart still mean the same bus
)

// railCover says which places an operator joins, from its lines' main paths.
type railCover struct {
	op   *rtCatalogOp
	mu   sync.Mutex
	near map[string][]coverSpan // agency and stop -> where each path passes by
}

type coverSpan struct {
	path        *rtLineDirection
	first, last int
}

var railCovers sync.Map // operator id -> *railCover, replaced with its catalog

// railCoverOf is nil when the operator's lines are not loaded.
func railCoverOf(operator string) *railCover {
	v, _ := rtCatalog.Load(operator)
	op, _ := v.(*rtCatalogOp)
	if op == nil || op.Profiles == nil {
		return nil
	}
	if c, ok := railCovers.Load(operator); ok && c.(*railCover).op == op {
		return c.(*railCover)
	}
	c := &railCover{op: op, near: map[string][]coverSpan{}}
	railCovers.Store(operator, c)
	return c
}

// joins is whether one of the operator's lines goes from the first place to the
// second. Without its lines to look at, it is taken to.
func (c *railCover) joins(agency string, from, to railStop) bool {
	if c == nil {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	a, b := c.passes(agency, from), c.passes(agency, to)
	return slices.ContainsFunc(a, func(x coverSpan) bool {
		return slices.ContainsFunc(b, func(y coverSpan) bool { return x.path == y.path && x.first < y.last })
	})
}

func (c *railCover) passes(agency string, s railStop) []coverSpan {
	key := agency + "\x00" + s.id
	if v, ok := c.near[key]; ok {
		return v
	}
	var out []coverSpan
	for _, prof := range c.op.Profiles {
		// The planner has no timetable of Lleida's four interurban lines.
		if prof == nil || (c.op.AgencyID == movLleidaAgencyID && isLleidaInterurbanCode(prof.Code)) {
			continue
		}
		for i := range prof.Directions {
			span := coverSpan{path: &prof.Directions[i], first: -1}
			for j, p := range span.path.Stops {
				if math.Abs(p.Lat-s.lat) < 0.004 && distM(p.Lat, p.Lon, s.lat, s.lon) <= railCoverM {
					if span.first < 0 {
						span.first = j
					}
					span.last = j
				}
			}
			if span.first >= 0 {
				out = append(out, span)
			}
		}
	}
	c.near[key] = out
	return out
}

// settleTwins drops the rides of a line published twice that another operator
// has too: the same places at about the same time. An unsure one stays only
// when it goes straight to the destination.
func settleTwins(legs []railLeg, dests map[string]railEnd) []railLeg {
	from, to := int64(math.MaxInt64), int64(math.MinInt64)
	for i := range legs {
		if legs[i].Twin {
			from, to = min(from, legs[i].Board), max(to, legs[i].Board)
		}
	}
	if from > to {
		return legs
	}
	// The rides of each stretch of time, to look at three stretches for each other ride.
	const stretch = railSameBusSec
	twins := make([][]int32, (to-from)/stretch+3)
	for i := range legs {
		if legs[i].Twin {
			at := (legs[i].Board-from)/stretch + 1
			twins[at] = append(twins[at], int32(i))
		}
	}
	const near = railCoverM / 110000
	drop := make([]bool, len(legs))
	for i := range legs {
		k := &legs[i]
		if k.Twin || k.Board < from-stretch || k.Board > to+stretch {
			continue
		}
		at := (k.Board - from + stretch) / stretch
		for _, group := range twins[max(at-1, 0):min(at+2, int64(len(twins)))] {
			for _, j := range group {
				l := &legs[j]
				if !drop[j] && l.Agency != k.Agency && max(k.Board-l.Board, l.Board-k.Board) <= railSameBusSec &&
					math.Abs(k.BoardLat-l.BoardLat) < near && math.Abs(k.AlightLat-l.AlightLat) < near &&
					distM(k.BoardLat, k.BoardLon, l.BoardLat, l.BoardLon) <= railCoverM &&
					distM(k.AlightLat, k.AlightLon, l.AlightLat, l.AlightLon) <= railCoverM {
					drop[j] = true
				}
			}
		}
	}
	kept := legs[:0]
	for i, l := range legs {
		if l.Unsure && !drop[i] {
			_, straight := dests[l.Agency+"\x00"+l.AlightStop]
			drop[i] = !straight
		}
		if !drop[i] {
			kept = append(kept, l)
		}
	}
	return kept
}
