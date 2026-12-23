package main

// Journeys a visitor has to check before going: a long-distance train whose
// seat is booked in advance, a bus that only one of its line's two official
// timetables has, one on a holiday its timetable does not have or on a day the
// operator announces fewer, or one from a timetable that has ended or lacks the day. The sure journeys are picked as if these did not exist; a few
// of these are worked out beside them and go in a list of their own.

import (
	"context"
	"slices"
	"sort"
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

func asideRailItin(it railItin) bool {
	return slices.ContainsFunc(it.Legs, asideRailLeg)
}

func asideRailLeg(l railLeg) bool { return l.Unsure || checkRailLeg(l) }

// checkRailLeg is a ride that can be part of any journey to check, with changes:
// not so an unsure bus.
func checkRailLeg(l railLeg) bool { return l.Holiday != 0 || reservedTrain(l.Agency, l.Line) }

func asideItinObj(it *Obj) bool {
	return slices.ContainsFunc(listOf(it.Get("legs")), func(x any) bool {
		l, _ := x.(*Obj)
		return l != nil && (truthy(l.Get("unconfirmed")) || truthy(l.Get("holiday")) || reservedTrain(l.Str("agencyId"), legLine(l)))
	})
}

func sureRailItins(itins []railItin) []railItin {
	return slices.DeleteFunc(slices.Clone(itins), asideRailItin)
}

// settlesTrip is whether a journey answers a trip as far as its timetable goes: it
// is only not certain because of the day. A wider search has the same doubt.
func settlesTrip(it railItin) bool {
	return !slices.ContainsFunc(it.Legs, func(l railLeg) bool {
		return l.Unsure || reservedTrain(l.Agency, l.Line) || l.Holiday >= legHolidayOf(rideSection)
	})
}

func sureRailLegs(legs []railLeg) []railLeg {
	if !slices.ContainsFunc(legs, asideRailLeg) {
		return legs
	}
	return slices.DeleteFunc(slices.Clone(legs), asideRailLeg)
}

// addAside puts beside the sure journeys the best ones to check that no sure
// one beats, in the order of the preference.
func addAside(sure, all []railItin, preference string) []railItin {
	out := slices.Clone(sure)
	added, unsureAdded := 0, false
	for _, c := range all {
		if added == railAsideMax && len(sure) > 0 || !asideRailItin(c) || slices.ContainsFunc(sure, func(k railItin) bool {
			return k.Leave >= c.Leave && k.Arrive <= c.Arrive && len(k.Legs) <= len(c.Legs) && k.WalkM <= c.WalkM
		}) {
			continue
		}
		if slices.ContainsFunc(c.Legs, func(l railLeg) bool { return l.Unsure }) {
			// One is enough to know, and only when it would be sooner.
			if unsureAdded || len(c.Legs) > 1 || slices.ContainsFunc(sure, func(k railItin) bool { return k.Arrive <= c.Arrive+railUnsureGain }) {
				continue
			}
			unsureAdded = true
		}
		out = append(out, c)
		added++
	}
	sort.SliceStable(out, func(i, j int) bool {
		if preference == "least_walking" && out[i].WalkM != out[j].WalkM {
			return out[i].WalkM < out[j].WalkM
		}
		return out[i].Arrive < out[j].Arrive
	})
	return out
}

// combineRailAside is combineRailLegs with the journeys to check added beside
// its answer. The two lists are reordered: the sure rides first.
func combineRailAside(first, second []railLeg, origins, dests map[string]railEnd, depart int64, speed, maxWalk float64, preference string) (sure, all []railItin) {
	combine := func(first, second []railLeg) []railItin {
		if len(first) == 0 {
			return nil
		}
		return combineRailLegs(first, second, origins, dests, depart, speed, maxWalk, preference)
	}
	f, s := asideLast(first), asideLast(second)
	sure = combine(first[:f], second[:s])
	if f == len(first) && s == len(second) {
		return sure, sure
	}
	// Only what has a ride to check in it is still to be worked out.
	var more []railItin
	if slices.ContainsFunc(first[f:], checkRailLeg) || slices.ContainsFunc(second[s:], checkRailLeg) {
		more = append(combine(first[f:], second), combine(first[:f], second[s:])...)
	} else {
		more = combine(first[f:], nil) // unsure buses, and those are offered without changes
	}
	return sure, addAside(sure, pickRailItins(append(slices.Clone(sure), more...), preference), preference)
}

// asideLast puts the rides to check after the others, which keep their order, and
// tells how many of those there are. The lists are large and few are to check.
func asideLast(legs []railLeg) int {
	n := slices.IndexFunc(legs, asideRailLeg)
	if n < 0 {
		return len(legs)
	}
	var aside []railLeg
	for i := n; i < len(legs); i++ {
		if asideRailLeg(legs[i]) {
			aside = append(aside, legs[i])
		} else {
			legs[n] = legs[i]
			n++
		}
	}
	copy(legs[n:], aside)
	return n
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
