package main

// The planner looks at the timetables more than once: first at what arrives
// soon, then, when that does not settle the trip, at a wider window. The wider
// look keeps the rides of the first one and reads only the rest.

import (
	"context"
	"math"
	"os"
)

const (
	railLegsDayLimit = 20000   // rows read per operator and service day, as in buildRailLegsSQL
	railQuickMaxM    = 45000.0 // ends further apart are not settled by the first look
	railQuickFewM    = 7000.0  // nor these, when few stops serve them
	railQuickFew     = 40
)

// quickLookPays is whether what arrives soon is likely to be enough: between
// two towns with few stops it is not, and both looks would be needed.
func quickLookPays(origins, dests map[string]railEnd) bool {
	apart := railEndsApart(origins, dests)
	return apart < railQuickFewM || (apart < railQuickMaxM && len(origins)+len(dests) > railQuickFew)
}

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

// standsIn is whether these are rides of another date, none of them sure.
func (l *railLook) standsIn() bool { return l != nil && l.otherDay && len(l.legs) > 0 }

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
// the same stops (nil: none). only: the stops at the other end (none: any).
func (t *rtTimetable) railLegsLook(ctx context.Context, agency string, ids []string, leaving bool, from, to int64, prev *railLook, only ...string) (*railLook, error) {
	if !prev.goesOn(t, from, to) {
		prev = nil
	}
	look := &railLook{of: t, from: from, to: to, rows: map[string]int{}}
	legs, err := t.railLegsRead(ctx, agency, ids, leaving, from, to, prev, look, only...)
	if err != nil {
		return nil, err
	}
	look.legs = legs
	if prev != nil {
		look.legs = mergeRailLegSlices([][]railLeg{prev.legs, legs}, railBufsOf(ctx))
	}
	return look, nil
}

// plannerSuppressedLinesForAgency returns the route codes for agency
// that are suppressed in the shared bus deduplication snapshot AND whose
// superseding higher-precedence operator also participates in railPlanOperators
// with a loaded local SQLite timetable, each with that operator. Returns nil when nothing is suppressed.
func plannerSuppressedLinesForAgency(agency string) map[string]string {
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
	var suppressed map[string]string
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
			suppressed = make(map[string]string, len(agSuppressed))
		}
		suppressed[routeCode] = winner
	}
	return suppressed
}

// mergeRailLooks is the rides of every operator in one slice. With keep the
// looks stay for a wider one, so the slice is always a new one: live delays are
// written into it. Without, they are let go: together they can be large.
func mergeRailLooks(looks []*railLook, keep bool, bufs ...*railBufs) []railLeg {
	lists := make([][]railLeg, 0, len(looks)+1)
	for _, l := range looks {
		if l != nil && len(l.legs) > 0 {
			lists = append(lists, l.legs)
		}
	}
	if !keep {
		clear(looks)
	} else if len(lists) == 1 {
		return append(roomIn(bufs, len(lists[0])), lists[0]...)
	}
	return mergeRailLegSlices(lists, bufs...)
}

// takeLook takes a look out of the list: when the wider one cannot be read, the
// short one must not pass for it.
func takeLook(looks []*railLook, i int) *railLook {
	l := looks[i]
	looks[i] = nil
	return l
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
