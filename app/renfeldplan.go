package main

// Renfe's long-distance trains in the planner. Their seat has to be booked and
// their price is not known, so they are offered beside the normal journeys and
// never instead of one: the local journeys are picked as if these trains did
// not exist, and a few of theirs are added.

import (
	"slices"
	"sort"
	"strings"
)

const renfeReservedMax = 3 // long-distance journeys added to an answer

// reservedTrain reports whether a line's seats are booked in advance: every
// renfe_ld line but the regional ones (MD, MDV, MDZ).
func reservedTrain(agency, line string) bool {
	return agency == renfeLDAgencyID && !strings.HasPrefix(line, "MD")
}

func reservedRailItin(it railItin) bool {
	return slices.ContainsFunc(it.Legs, func(l railLeg) bool { return reservedTrain(l.Agency, l.Line) })
}

func reservedItinObj(it *Obj) bool {
	return slices.ContainsFunc(listOf(it.Get("legs")), func(x any) bool {
		l, _ := x.(*Obj)
		return l != nil && reservedTrain(l.Str("agencyId"), l.Str("lineCode"))
	})
}

func localRailItins(itins []railItin) []railItin {
	return slices.DeleteFunc(slices.Clone(itins), reservedRailItin)
}

func localRailLegs(legs []railLeg) []railLeg {
	return slices.DeleteFunc(slices.Clone(legs), func(l railLeg) bool { return reservedTrain(l.Agency, l.Line) })
}

// addReserved puts beside the local journeys the best long-distance ones of
// all that no local journey beats, in the order of the preference.
func addReserved(local, all []railItin, preference string) []railItin {
	out := slices.Clone(local)
	added := 0
	for _, c := range all {
		if added == renfeReservedMax || !reservedRailItin(c) || slices.ContainsFunc(local, func(k railItin) bool {
			return k.Leave >= c.Leave && k.Arrive <= c.Arrive && len(k.Legs) <= len(c.Legs) && k.WalkM <= c.WalkM
		}) {
			continue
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

// combineRailKeepingLocal is combineRailLegs with the long-distance trains
// added beside its answer.
func combineRailKeepingLocal(first, second []railLeg, origins, dests map[string]railEnd, depart int64, speed, maxWalk float64, preference string) (local, all []railItin) {
	localFirst, localSecond := localRailLegs(first), localRailLegs(second)
	local = combineRailLegs(localFirst, localSecond, origins, dests, depart, speed, maxWalk, preference)
	if len(localFirst) == len(first) && len(localSecond) == len(second) {
		return local, local
	}
	return local, addReserved(local, combineRailLegs(first, second, origins, dests, depart, speed, maxWalk, preference), preference)
}
