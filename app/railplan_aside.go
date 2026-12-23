package main

// Journeys a visitor has to check before going: a long-distance train whose
// seat is booked in advance, a bus that only one of its line's two official
// timetables has, one on a holiday its timetable does not have or on a day the
// operator announces fewer, or one from a timetable that has ended or lacks the day. The sure journeys are picked as if these did not exist; a few
// of these are worked out beside them and go in a list of their own.

import (
	"slices"
	"sort"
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

var legHolidayKinds = [...]string{"", holidayDeduced, holidayUnsure, holidayReduced, rideEnded, rideGap}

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
// its answer.
func combineRailAside(first, second []railLeg, origins, dests map[string]railEnd, depart int64, speed, maxWalk float64, preference string) (sure, all []railItin) {
	sureFirst, sureSecond := sureRailLegs(first), sureRailLegs(second)
	sure = combineRailLegs(sureFirst, sureSecond, origins, dests, depart, speed, maxWalk, preference)
	if len(sureFirst) == len(first) && len(sureSecond) == len(second) {
		return sure, sure
	}
	if !slices.ContainsFunc(first, checkRailLeg) && !slices.ContainsFunc(second, checkRailLeg) {
		// Only unsure buses, and those are offered without changes.
		first = slices.DeleteFunc(slices.Clone(first), func(l railLeg) bool { return !l.Unsure })
		second = nil
	}
	return sure, addAside(sure, combineRailLegs(first, second, origins, dests, depart, speed, maxWalk, preference), preference)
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
