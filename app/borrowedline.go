package main

// Lines whose timetable is in another operator's file, the Generalitat's: there
// their stops and directions have other numbers, and only the places are the same.

import (
	"math"
	"strconv"
	"time"
)

// scheduleDir is a direction of a line in the answer of its timetable, nil when
// it has none.
func (l *pageLine) scheduleDir(d *pageDir, sched *Obj) *Obj {
	want := d.key
	if d.rail != nil {
		want = d.ID
		if n, borrowed := l.borrowedDir(d.rail.Stops); borrowed {
			want = strconv.Itoa(n)
		}
	}
	for _, x := range sched.dirs() {
		if jsString(x.Get("direction")) == want {
			return x
		}
	}
	return nil
}

// borrowedDir is the number a way of going has in the file the line's timetable
// is read from; borrowed is false when it is the operator's own.
func (l *pageLine) borrowedDir(stops []*rtLineStop) (n int, borrowed bool) {
	code := l.own()
	if l.Agency == movAgencyID {
		if g, line := bundledLine(code); line != nil {
			return g.dirIDForRoute(g.Crosswalk.LineIds[line.Code], endsRoute(stops)), true
		}
	}
	if !borrowsTimetable(l.Agency, code) {
		return 0, false
	}
	op := catalogOp(l.Agency)
	if op == nil {
		return -1, true
	}
	_, prof, ok := findGencatBusScheduleMatch(l.Agency, code, op.Profiles[code])
	if !ok {
		return -1, true
	}
	a, b := stops[0], stops[len(stops)-1]
	n = -1
	best := math.Inf(1)
	for i := range prof.Directions {
		d := &prof.Directions[i]
		if len(d.Stops) < 2 {
			continue
		}
		da, db := d.Stops[0], d.Stops[len(d.Stops)-1]
		same := distM(a.Lat, a.Lon, da.Lat, da.Lon) + distM(b.Lat, b.Lon, db.Lat, db.Lon)
		back := distM(a.Lat, a.Lon, db.Lat, db.Lon) + distM(b.Lat, b.Lon, da.Lat, da.Lon)
		if same < best && (same < back || len(prof.Directions) == 1 && same == back) {
			n, best = d.DirectionID, same
		}
	}
	return n, true
}

// own is the line's id at its operator.
func (l *pageLine) own() string { return l.Ref[min(len(l.Agency)+1, len(l.Ref)):] }

// borrowsTimetable is whether an operator's timetable is only in the Generalitat's file.
func borrowsTimetable(agency, code string) bool {
	return agency == movAgencyID || agency == sagalesAgencyID || agency == movVallesAgencyID ||
		agency == movLleidaAgencyID && isLleidaInterurbanCode(code)
}

func bundledLine(code string) (*gcData, *gcLine) {
	g := gencatData()
	if g == nil {
		return nil, nil
	}
	want := ambNormLine(code)
	for i := range g.Lines {
		l := &g.Lines[i]
		if (ambNormLine(l.Code) == want || ambNormLine(l.GtfsCode) == want) && g.byMovLine[g.Crosswalk.LineIds[l.Code]] == l {
			return g, l
		}
	}
	return g, nil
}

func endsRoute(stops []*rtLineStop) movRoute {
	at := func(s *rtLineStop) movStop { return movStop{Lat: s.Lat, Lon: s.Lon} }
	return movRoute{Stops: []movStop{at(stops[0]), at(stops[len(stops)-1])}}
}

// bundled fills in a visit of a Moventis line from the file that comes with the
// app. False when it says nothing of the stop.
func (v *stopVisit) bundled(now time.Time) bool {
	g, line := bundledLine(v.code)
	stop, err := strconv.Atoi(v.stopID)
	if line == nil || err != nil {
		return false
	}
	id := g.Crosswalk.LineIds[line.Code]
	dir := g.dirIDForRoute(id, endsRoute(v.out.Dir.rail.Stops))
	times, ok := g.stopTimesFor(id, stop, dir, true)
	if !ok {
		return false
	}
	day := serviceNoon(now)
	if a := reducedNotice(v.agency, v.code, day); a != nil {
		v.out.Doubt = holidayReduced
	} else {
		v.out.Doubt = g.holidayKind(id, day)
	}
	date, runs := g.effectiveDate(id, day)
	ends := map[string]endStop{}
	var found []stopRun
	for di := range line.Directions {
		d := &line.Directions[di]
		if !runs || d.DirectionID != dir {
			continue
		}
		for _, t := range times {
			if !t.runsOn(g, date) {
				continue
			}
			pattern := d.Patterns[t.trip.Pattern].Stops
			last := d.Stops[pattern[len(pattern)-1]]
			ends[last.ID] = endStop{last.Name, last.Lat, last.Lon}
			found = append(found, stopRun{t.sec, last.ID})
		}
		break
	}
	v.fill(found, ends)
	v.out.StandIn = len(found) > 0 && date != gtfsDay(day)
	if v.out.Secs == nil {
		v.out.Secs = []int{} // it is known not to pass today
	}
	return true
}
