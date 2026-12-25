package main

// Mataró's lines turn round at their ends, and the bus that gets there is the one that
// goes back: in two months of recorded vehicle numbers (15 October to 21 December 2026)
// the first departure after its timetabled arrival was its own in 95 to 99 of 100
// trips, on the eight lines and at both ends. So who goes on by the same line stays on
// it: no change to make, none to miss.

// stayMostMs is the longest a bus waits at the end of its line and is still taken for
// the one that goes on.
const stayMostMs = 20 * 60000

// turnsRound is whether the second ride begins where the first one's line ends, by the
// same line.
func (c *cachedCandidate) turnsRound() bool {
	return c.isTransfer && c.r1.lineID == c.r2.lineID && c.r1.direction != c.r2.direction &&
		c.s1End == len(c.r1.stops)-1 && c.s2Start == 0 && c.r1.stops[c.s1End].id == c.r2.stops[0].id
}

// stay times a ride on the bus one is already on, which gets to the end of the line at
// arrive. false when none goes on soon enough: it is a change like any other then.
func (x *journeyTimes) stay(before, leg *journeyLeg, arrive float64) bool {
	due := arrive
	if before.hasLate {
		due -= before.lateSec * 1000
	}
	dep, found := plannedDep{}, false
	for _, d := range x.plannedDeps(rideKey{leg.lineID, leg.direction, leg.fromID, leg.toID}) {
		// The timetable's hours have no seconds, and those of the ride do.
		if d.at >= due-60000 && d.at <= due+stayMostMs && (!found || d.at < dep.at) {
			dep, found = d, true
		}
	}
	if !found {
		return false
	}
	ride, exact := x.ride(leg, dep.at, dep.day, dep)
	leaves, live := dep.at, false
	if x.live && x.trk != nil {
		for _, o := range x.observedDeps(boardKey{leg.lineID, leg.direction, leg.fromID}) {
			if o.live && o.hasAimed && o.aimedAt-dep.at < 60000 && dep.at-o.aimedAt < 60000 {
				leaves, live = o.at, true
				break
			}
		}
	}
	leaves = max(leaves, arrive) // it cannot leave before it gets there
	if leaves+ride*1000 > x.horizon {
		return false
	}
	if len(x.activeAvisos) > 0 && x.trk != nil &&
		(x.stopCancelled(leg, leaves, leg.fromID) || x.stopCancelled(leg, leaves+ride*1000, leg.toID)) {
		return false
	}
	leg.departAt, leg.rideSec, leg.realTime = leaves, ride, live
	leg.hasLate, leg.lateSec = live, (leaves-dep.at)/1000
	switch {
	case !exact:
		leg.source = "heuristic"
	case live:
		leg.source = "live"
	default:
		leg.source = "timetable"
	}
	return true
}
