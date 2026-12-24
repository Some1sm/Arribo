package main

import (
	"math"
	"time"
)

// A trip that only the timetable knows, whose bus or train should already have
// left its first stop while others of the line are seen and it is not, is marked
// `notSeen`: it may not come, so no board counts it down or calls it the next.

// unseenAfterSec is how long after leaving time a trip must be seen: a late
// start and the first position take a while.
const unseenAfterSec = 5 * 60

// markUnseenTrips marks the trips of a Mataró board that nobody sees. asked is
// false while Avanza's answer for the stop is still on its way.
func (t *MataroTracker) markUnseenTrips(deps []*Obj, sched *DirSchedule, lineID, stopID string, atMs int64, asked bool) {
	now := nowMs()
	if !asked || sched == nil || max(atMs-now, now-atMs) > 60_000 {
		return
	}
	var run map[string]float64
	for _, d := range deps {
		if !d.Bool("isToday") || d.Bool("isRealTime") || d.Bool("isEstimated") || d.Bool("isRegulating") {
			continue
		}
		if run == nil {
			if !t.sees(lineID, float64(now)) {
				return
			}
			run = runSecondsTo(sched, stopID)
		}
		sec, ok := run[d.Str("scheduledTime")]
		pass := newDate(d.Get("expectedIso"))
		if ok && pass.Valid() && pass.Ms-sec*1000+unseenAfterSec*1000 <= float64(now) {
			d.Set("notSeen", true)
		}
	}
}

// sees tells whether a bus of the line sent its position in the last two minutes.
func (t *MataroTracker) sees(lineID string, now float64) bool {
	for _, x := range t.mataroFlightRecorderVehicles(lineID) {
		if at := t.w.fr.observedAtOf(asObj(x)); isFinite(at) && now-at <= 120_000 {
			return true
		}
	}
	return false
}

// runSecondsTo gives, by the time a trip passes the stop, how long after its
// first stop that is; the shortest when two pass in the same minute.
func runSecondsTo(sched *DirSchedule, stopID string) map[string]float64 {
	out := map[string]float64{}
	add := func(pass, run float64) {
		_, _, clock := passing(pass)
		if old, ok := out[clock]; !ok || run < old {
			out[clock] = run
		}
	}
	idx := sched.stopIndex(stopID)
	if idx < 0 {
		return out
	}
	for _, trip := range sched.Trips {
		if idx >= len(trip.S) || !isFinite(trip.S[idx]) {
			continue
		}
		for _, first := range trip.S {
			if isFinite(first) {
				add(trip.S[idx], trip.S[idx]-first)
				break
			}
		}
	}
	if len(sched.Trips) == 0 {
		if run := jsNumber(sched.StopTravelSecMap.Get(stopID)); isFinite(run) {
			for _, dep := range sched.Departures {
				add(timeStringToSec(dep)+run, run)
			}
		}
	}
	return out
}

// firstNotUnseen is the departure to name as the next one: the first that is
// not doubtful, else the first.
func firstNotUnseen(deps []any) any {
	for _, d := range deps {
		if !asObj(d).Bool("notSeen") {
			return d
		}
	}
	if len(deps) > 0 {
		return deps[0]
	}
	return nil
}

// unseenTrips does the same for a board made from an imported timetable, whose
// trips have ids: started is when each left its first stop.
type unseenTrips struct {
	now     int64
	others  bool             // another trip that has left is seen
	started map[*Obj]float64 // the rows nobody sees
}

func newUnseenTrips(now time.Time) *unseenTrips {
	return &unseenTrips{now: now.Unix(), started: map[*Obj]float64{}}
}

// saw notes a trip of the board that is on the road.
func (u *unseenTrips) saw(row *Obj) {
	if start := row.Num("startUnix"); start > 0 && start <= float64(u.now) {
		u.others = true
	}
}

// missing notes a departure nobody sees.
func (u *unseenTrips) missing(row, dep *Obj) {
	if start := row.Num("startUnix"); start > 0 && !math.IsNaN(start) {
		u.started[dep] = start
	}
}

func (u *unseenTrips) mark() {
	if !u.others {
		return
	}
	for dep, start := range u.started {
		if start+unseenAfterSec <= float64(u.now) {
			dep.Set("notSeen", true)
		}
	}
}
