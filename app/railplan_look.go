package main

// The planner looks at the timetables more than once: first at what arrives
// soon, then, when that does not settle the trip, at a wider window. The wider
// look keeps the rides of the first one and reads only the rest.

import (
	"context"
	"math"
	"os"
	"slices"
)

const (
	railLegsDayLimit = 20000   // rows read per operator and service day, as in buildRailLegsSQL
	railQuickMaxM    = 45000.0 // ends further apart are not settled by the first look
)

// railLook is what was read of one operator's timetable: the rides of a window.
type railLook struct {
	of       *rtTimetable
	from, to int64
	legs     []railLeg      // shared with wider looks: never changed
	rows     map[string]int // rows read of each service day
	otherDay bool           // rides of another date, for one the file does not reach
}

// goesOn is whether a look at [from, to] can keep these rides and read on.
func (l *railLook) goesOn(t *rtTimetable, from, to int64) bool {
	return l != nil && l.of == t && l.from == from && l.to < to && len(l.legs) > 0 && !l.otherDay
}

// rest is from when a service day is still to be read, and how many rows.
func (l *railLook) rest(date string, from int64) (int64, int) {
	if l != nil {
		if n, ok := l.rows[date]; ok {
			return l.to + 1, railLegsDayLimit - n
		}
	}
	return from, railLegsDayLimit
}

// railLegsLook is railLegsQueryWithPlatforms going on from an earlier look at
// the same stops (nil: none).
func (t *rtTimetable) railLegsLook(ctx context.Context, agency string, ids []string, leaving bool, from, to int64, prev *railLook) (*railLook, error) {
	if !prev.goesOn(t, from, to) {
		prev = nil
	}
	look := &railLook{of: t, from: from, to: to, rows: map[string]int{}}
	legs, err := t.railLegsRead(ctx, agency, ids, leaving, from, to, prev, look)
	if err != nil {
		return nil, err
	}
	look.legs = legs
	if prev != nil {
		look.legs = slices.Concat(prev.legs, legs)
	}
	return look, nil
}

// railLegsQueryWithPlatforms executes railLegsQuery using pre-expanded platform
// stop IDs so callers that already expanded platforms do not query stops twice.
func (t *rtTimetable) railLegsQueryWithPlatforms(ctx context.Context, agency string, ids []string, leaving bool, from, to int64) ([]railLeg, error) {
	look, err := t.railLegsLook(ctx, agency, ids, leaving, from, to, nil)
	if err != nil {
		return nil, err
	}
	return look.legs, nil
}

// plannerSuppressedLinesForAgency returns the set of route codes for agency
// that are suppressed in the shared bus deduplication snapshot AND whose
// superseding higher-precedence operator also participates in railPlanOperators
// with a loaded local SQLite timetable. Returns nil when nothing is suppressed.
func plannerSuppressedLinesForAgency(agency string) map[string]struct{} {
	dedup := getBusDedupSnapshot()
	if dedup == nil {
		return nil
	}
	agSuppressed := dedup.byAgency[agency]
	if len(agSuppressed) == 0 {
		return nil
	}
	planOps := railPlanOperators()
	planOpSet := make(map[string]bool, len(planOps))
	for _, op := range planOps {
		planOpSet[op.ID] = true
	}
	winnerHasTT := make(map[string]bool, 4)
	var suppressed map[string]struct{}
	for routeCode, winner := range agSuppressed {
		hasTT, checked := winnerHasTT[winner]
		if !checked {
			if planOpSet[winner] {
				if fi, err := os.Stat(gtfsTimetablePath(winner)); err == nil && !fi.IsDir() {
					hasTT = true
				}
			}
			winnerHasTT[winner] = hasTT
		}
		if !hasTT {
			continue
		}
		if suppressed == nil {
			suppressed = make(map[string]struct{}, len(agSuppressed))
		}
		suppressed[routeCode] = struct{}{}
	}
	return suppressed
}

// mergeRailLooks is the rides of every operator in a slice of its own: live
// delays are written into it, and the looks have to stay as the timetable is.
func mergeRailLooks(looks []*railLook) []railLeg {
	byIdx, with := make([][]railLeg, len(looks)), 0
	for i, l := range looks {
		if l != nil && len(l.legs) > 0 {
			byIdx[i] = l.legs
			with++
		}
	}
	legs := mergeRailLegSlices(byIdx)
	if with == 1 {
		legs = slices.Clone(legs)
	}
	return legs
}

// railEndsApart is the distance between the nearest two stops of the ends.
func railEndsApart(origins, dests map[string]railEnd) float64 {
	d := math.Inf(1)
	for _, a := range origins {
		for _, b := range dests {
			d = min(d, distM(a.Lat, a.Lon, b.Lat, b.Lon))
		}
	}
	return d
}
