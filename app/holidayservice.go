package main

// Operators' timetables on public holidays. Several files leave their weekday
// service on for some holidays: the Generalitat's has it on 25 December and 8
// December though not on 1 and 6 January, and the AMB's and Girona's on every
// holiday more than some weeks ahead. Buses that will not run were listed.
//
// Nothing here knows when a bus runs. It compares a holiday with the other
// holidays of the same file, for the companies that left most of their trips as
// on a normal day: a weekday service that is off on two of the others is taken
// off, and a Sunday service that is on in two of them is put on. A line
// changed that way is marked "deduced". One left with its weekday service by a
// company that did not touch it that day is marked "unsure", unless that service
// is the one it has on holidays (FGC's Saturday timetable on 25 December).
//
// A Saturday that is a holiday has too few others to compare it with: the lines
// known to run as on a Sunday are in holidaysaturday.go.

import (
	"maps"
	"slices"
	"time"
)

// What is known of a line on a holiday.
const (
	holidayDeduced = "deduced" // its timetable was put right from its other holidays
	holidayUnsure  = "unsure"  // its file has a normal day, and nothing says otherwise
)

// holidayEvidence is on how many other holidays a service must be off (or on).
const holidayEvidence = 2

// serviceDays is when one service of a timetable runs.
type serviceDays struct {
	weeks          []serviceWeek
	added, removed map[string]bool // YYYYMMDD
}

type serviceWeek struct {
	days       [7]bool // by time.Weekday
	start, end string  // YYYYMMDD
}

func (s *serviceDays) on(d time.Time, date string) bool {
	if s.removed[date] {
		return false
	}
	return s.added[date] || slices.ContainsFunc(s.weeks, func(w serviceWeek) bool {
		return w.days[d.Weekday()] && w.start <= date && date <= w.end
	})
}

// routeService is how many trips a line has in a service.
type routeService struct {
	route, name, company, service string
	trips                         int
	mode                          int // GTFS route_type
}

type holidayChange struct {
	service, date string
	on            bool
}

// holidayFix is what to change in a timetable, and what to say of its lines:
// date -> line -> deduced or unsure.
type holidayFix struct {
	changes []holidayChange
	marks   map[string]map[string]string
}

type holidayFinder struct {
	services map[string]*serviceDays
	names    []string        // of the services, in order
	known    map[string]bool // dates on which the file has any service
}

func gtfsDay(d time.Time) string { return d.Format("20060102") }

func (f *holidayFinder) covers(d time.Time) bool {
	date := gtfsDay(d)
	has, seen := f.known[date]
	if !seen {
		has = slices.ContainsFunc(f.names, func(n string) bool { return f.services[n].on(d, date) })
		f.known[date] = has
	}
	return has
}

// near lists the days at these offsets the file covers, without holidays.
func (f *holidayFinder) near(h time.Time, offsets ...int) []time.Time {
	var out []time.Time
	for _, n := range offsets {
		if d := h.AddDate(0, 0, n); !isRegionalHoliday(d.UnixMilli()) && f.covers(d) {
			out = append(out, d)
		}
	}
	return out
}

func (f *holidayFinder) onAny(service string, days []time.Time) bool {
	s := f.services[service]
	return slices.ContainsFunc(days, func(d time.Time) bool { return s.on(d, gtfsDay(d)) })
}

// holidayRefs are the ordinary days to compare a holiday with.
type holidayRefs struct {
	day     time.Time
	date    string
	same    []time.Time // the same day of other weeks
	around  []time.Time // the working days just before and after (not on a Saturday)
	sundays []time.Time
}

func (f *holidayFinder) refs(h time.Time) holidayRefs {
	r := holidayRefs{day: h, date: gtfsDay(h), same: f.near(h, 7, -7, 14, -14, 21, -21)}
	if h.Weekday() != time.Saturday {
		for _, step := range []int{-1, 1} {
			for n := step; n > -8 && n < 8; n += step {
				if d := h.AddDate(0, 0, n); isRegularWeekday(d) && !isRegionalHoliday(d.UnixMilli()) && f.covers(d) {
					r.around = append(r.around, d)
					break
				}
			}
		}
	}
	for n := -14; n <= 14; n++ {
		if d := h.AddDate(0, 0, n); d.Weekday() == time.Sunday && f.covers(d) {
			r.sundays = append(r.sundays, d)
		}
	}
	return r
}

// ordinary is whether the service would run that day if it were no holiday.
func (f *holidayFinder) ordinary(service string, r holidayRefs) bool {
	if f.onAny(service, r.same) {
		return true
	}
	s := f.services[service]
	return len(r.around) == 2 && s.on(r.around[0], gtfsDay(r.around[0])) && s.on(r.around[1], gtfsDay(r.around[1]))
}

// findHolidayFix looks at every holiday from Monday to Saturday that the file
// covers. The file itself is only read.
func findHolidayFix(services map[string]*serviceDays, lines []routeService, holidays []time.Time) holidayFix {
	f := &holidayFinder{services: services, names: slices.Sorted(maps.Keys(services)), known: map[string]bool{}}
	fix := holidayFix{marks: map[string]map[string]string{}}
	var all []holidayRefs
	for _, h := range holidays {
		if h.Weekday() == time.Sunday || !f.covers(h) {
			continue
		}
		if r := f.refs(h); len(r.same) > 0 && len(r.sundays) > 0 {
			all = append(all, r)
		}
	}
	byRoute := map[string][]routeService{}
	for _, l := range lines {
		if services[l.service] != nil {
			byRoute[l.route] = append(byRoute[l.route], l)
		}
	}
	routesOf, companiesOf := map[string][]string{}, map[string][]string{}
	for _, route := range slices.Sorted(maps.Keys(byRoute)) {
		for _, l := range byRoute[route] {
			routesOf[l.service] = append(routesOf[l.service], route)
			if !slices.Contains(companiesOf[l.service], l.company) {
				companiesOf[l.service] = append(companiesOf[l.service], l.company)
			}
		}
	}
	// How each service is on each holiday, as the file has it.
	type state struct{ on, ordinary, sunday bool }
	states := make([]map[string]state, len(all))
	for i, r := range all {
		states[i] = map[string]state{}
		for _, n := range f.names {
			st := state{on: f.services[n].on(r.day, r.date), ordinary: f.ordinary(n, r), sunday: f.onAny(n, r.sundays)}
			if st != (state{}) {
				states[i][n] = st
			}
		}
	}
	others := func(i int, service string, is func(state) bool) int {
		n := 0
		for j := range all {
			if j != i && is(states[j][service]) {
				n++
			}
		}
		return n
	}
	for i, r := range all {
		off, on := map[string]bool{}, map[string]bool{}
		compared := false // a service was taken off for what the file says
		ignores := f.ignore(r, lines, func(n string) bool { st := states[i][n]; return st.on && st.ordinary && !st.sunday })
		for _, n := range f.names {
			st := states[i][n]
			if !st.on || !st.ordinary || st.sunday {
				continue
			}
			known := r.day.Weekday() == time.Saturday && ownSaturdayService(n)
			if known || slices.ContainsFunc(companiesOf[n], func(c string) bool { return ignores[c] }) && others(i, n, func(o state) bool { return o.ordinary && !o.sunday && !o.on }) >= holidayEvidence {
				off[n] = true
				compared = compared || !known
				fix.changes = append(fix.changes, holidayChange{n, r.date, false})
			}
		}
		if len(off) > 0 {
			for _, n := range f.names {
				st := states[i][n]
				if st.on || st.ordinary || !st.sunday || others(i, n, func(o state) bool { return o.on && o.sunday && !o.ordinary }) < holidayEvidence {
					continue
				}
				if ownSaturdayService(n) {
					// No other line to go by: it is put on when the line has nothing else.
					if !slices.ContainsFunc(byRoute[routesOf[n][0]], func(l routeService) bool { return states[i][l.service].on && !off[l.service] }) {
						on[n] = true
						fix.changes = append(fix.changes, holidayChange{n, r.date, true})
					}
					continue
				}
				if !compared {
					continue // a line that is written down says nothing of the others
				}
				// Only where the weekday service was taken off: a line with a
				// timetable of its own for that holiday keeps it.
				weekday, taken := 0, 0
				for _, route := range routesOf[n] {
					runs, lost := false, false
					for _, l := range byRoute[route] {
						runs = runs || states[i][l.service].ordinary && !states[i][l.service].sunday
						lost = lost || off[l.service]
					}
					if runs {
						weekday++
					}
					if lost {
						taken++
					}
				}
				if taken*2 >= weekday {
					on[n] = true
					fix.changes = append(fix.changes, holidayChange{n, r.date, true})
				}
			}
		}
		mark(&fix, r, byRoute, ignores, off, on, func(n string) (now, ordinary, sunday bool) {
			st := states[i][n]
			festive := others(i, n, func(o state) bool { return o.on && !o.ordinary }) > 0
			return (st.on || on[n]) && !off[n], st.ordinary, st.sunday || festive
		})
	}
	return fix
}

// ignore tells which companies have most of their normal trips on a holiday. One
// that changed the most of them knew what day it was, and keeps what it left.
func (f *holidayFinder) ignore(r holidayRefs, lines []routeService, kept func(string) bool) map[string]bool {
	left, normal := map[string]int{}, map[string]int{}
	for _, l := range lines {
		if f.services[l.service] == nil {
			continue
		}
		if f.onAny(l.service, r.same[:1]) {
			normal[l.company] += l.trips
		}
		if kept(l.service) {
			left[l.company] += l.trips
		}
	}
	out := map[string]bool{}
	for c, n := range left {
		out[c] = n*2 >= normal[c]
	}
	return out
}

// mark notes the lines a visitor has to be told about on one holiday.
func mark(fix *holidayFix, r holidayRefs, byRoute map[string][]routeService, ignores, off, on map[string]bool, state func(string) (now, ordinary, festive bool)) {
	left := map[string]bool{}
	marks := map[string]string{}
	for route, services := range byRoute {
		for _, l := range services {
			now, ordinary, festive := state(l.service)
			if now && ordinary && !festive && ignores[l.company] {
				left[route] = true
			}
			if off[l.service] || on[l.service] {
				marks[route] = holidayDeduced
			}
		}
	}
	for route := range left {
		marks[route] = holidayUnsure
	}
	if len(marks) > 0 {
		fix.marks[r.date] = marks
	}
}

// regionalHolidaysBetween lists Catalonia's holidays from one YYYYMMDD to
// another, at noon in Madrid.
func regionalHolidaysBetween(from, to string) []time.Time {
	a, errA := time.ParseInLocation("20060102", from, madrid)
	b, errB := time.ParseInLocation("20060102", to, madrid)
	if errA != nil || errB != nil {
		return nil
	}
	var out []time.Time
	first := max(a.Year(), 2025) // some files begin decades ago, or never end
	for y := first; y <= min(b.Year(), first+10); y++ {
		for d := range regionalHolidaysForYear(y) {
			if t, err := time.ParseInLocation("2006-01-02", d, madrid); err == nil && !t.Before(a) && !t.After(b) {
				out = append(out, time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, madrid))
			}
		}
	}
	slices.SortFunc(out, time.Time.Compare)
	return out
}
