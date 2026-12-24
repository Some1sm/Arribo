package main

// Journeys a visitor has to check before going: a long-distance train whose
// seat is booked in advance, a bus that only one of its line's two official
// timetables has, one on a holiday its timetable does not have or on a day the
// operator announces fewer, or one from a timetable that has ended or lacks the day. The sure journeys are picked as if these did not exist; a few
// of these are worked out beside them and go in a list of their own.

import (
	"context"
	"slices"
	"time"
)

const (
	railAsideMax   = 3   // journeys to check added beside the sure ones
	railUnsureGain = 180 // seconds an unsure bus must arrive before every sure journey
)

// legHoliday is why the times of a ride are not certain (holidayDeduced and so
// on): a search has tens of thousands of them.
type legHoliday uint8

// Besides those of a holiday.
const (
	rideEnded = "ended" // the timetable is over
	rideGap   = "gap"   // it lacks the day: another one's times
)

var legHolidayKinds = [...]string{"", holidayDeduced, holidayUnsure, holidayReduced, rideEnded, rideGap, rideSection, rideNoStop}

func legHolidayOf(kind string) legHoliday {
	return legHoliday(max(0, slices.Index(legHolidayKinds[:], kind)))
}

// standInRide is what to say of a ride on another day's times.
func standInRide(ended bool) legHoliday {
	if ended {
		return legHolidayOf(rideEnded)
	}
	return legHolidayOf(rideGap)
}

func (h legHoliday) kind() string { return legHolidayKinds[h] }

// addMarks says on a ride's answer what is not certain of it.
func (l railLeg) addMarks(leg *Obj) {
	if l.Unsure {
		leg.Set("unconfirmed", true)
	}
	if l.Holiday != 0 {
		leg.Set("holiday", l.Holiday.kind())
		if note := l.dayNotice(); note != nil {
			leg.Set("notice", note)
		}
	}
	if replacementBus(context.Background(), l.Agency, l.Trip) {
		leg.Set("replacementBus", true)
	}
}

// dayNotice is the operator's notice that makes a ride uncertain, or nil.
func (l railLeg) dayNotice() *Obj {
	switch kind := l.Holiday.kind(); kind {
	case holidayReduced:
		if a := reducedNotice(l.Agency, l.Line, serviceNoon(time.Unix(l.Board, 0))); a != nil {
			return a.noteOf(kind, l.Board)
		}
	case rideSection, rideNoStop:
		if why, a := shutRide(context.Background(), l.Agency, l.Line, l.Trip, l.BoardStop, l.AlightStop, l.Board); why == kind {
			return a.noteOf(kind, l.Board)
		}
	}
	return nil
}

// stopNoticesOf are the notices of the stops where a journey gets on and off,
// besides those its rides carry.
func stopNoticesOf(legs []railLeg) []any {
	out, seen := []any{}, map[string]bool{}
	for _, l := range legs {
		if l.Holiday.kind() == rideNoStop {
			continue
		}
		for _, s := range [][2]string{{l.BoardStop, l.BoardName}, {l.AlightStop, l.AlightName}} {
			for _, x := range stopNotices(l.Agency, l.Line, s[0], s[1], l.Board) {
				n := x.(*Obj)
				if key := n.Str("id") + "\x00" + s[0]; !seen[key] {
					seen[key] = true
					out = append(out, n)
				}
			}
		}
	}
	return out
}

func asideItinObj(it *Obj) bool {
	return slices.ContainsFunc(listOf(it.Get("legs")), func(x any) bool {
		l, _ := x.(*Obj)
		return l != nil && (truthy(l.Get("unconfirmed")) || truthy(l.Get("holiday")) || reservedTrain(l.Str("agencyId"), legLine(l)))
	})
}

// setAside moves the journeys to check out of a finished answer into a list of
// their own. When there is nothing else they stay, each with its note.
func setAside(plan *Obj) {
	var sure, aside []any
	for _, x := range plan.Arr("itineraries") {
		if it, _ := x.(*Obj); it != nil && asideItinObj(it) {
			aside = append(aside, x)
		} else {
			sure = append(sure, x)
		}
	}
	if len(sure) == 0 || len(aside) == 0 {
		return
	}
	plan.Set("itineraries", sure)
	plan.Set("count", float64(len(sure)))
	plan.Set("toCheck", aside)
}
