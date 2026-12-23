package main

// Holes in an imported timetable: ordinary days on which a whole network has
// no trips, or far fewer than it normally has. TMB's file of 21 December 2026
// had no bus on any Saturday until August. Without this the site said "no
// service" of 97 lines that run.
//
// A day is compared with the same weekday of the weeks around it, network by
// network (the buses of a company, its trains). Where every Saturday is empty
// that shows nothing, so an empty Saturday is also compared with the Sundays.

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

const (
	holeNone = "none" // no trips at all
	holeFew  = "few"  // less than half of the normal trips

	// holeWeeks is how many weeks of the same weekday say what is normal.
	holeWeeks = 8
	// holeMinLines is how many lines a network must normally run to be looked
	// at: a line that stops for a while is not a hole.
	holeMinLines = 5
	// holeMaxDays bounds the work for files that never end.
	holeMaxDays = 400
	// holeLookAhead is how far ahead the health page and the log look.
	holeLookAhead = 60
)

// network is one company's lines of one kind (GTFS route_type).
type network struct {
	company string
	mode    int
}

type timetableHole struct {
	network
	date          string // YYYYMMDD
	kind          string
	trips, normal int
	lines         int // that normally run
}

func median(v []int) int {
	if len(v) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(v))
	return s[len(s)/2]
}

// findTimetableHoles looks at the ordinary days from one date to another.
// Public holidays are holidayservice.go's.
func findTimetableHoles(services map[string]*serviceDays, lines []routeService, from, to string) []timetableHole {
	first, errA := time.ParseInLocation("20060102", from, madrid)
	last, errB := time.ParseInLocation("20060102", to, madrid)
	if errA != nil || errB != nil {
		return nil
	}
	first = time.Date(first.Year(), first.Month(), first.Day(), 12, 0, 0, 0, madrid)
	type load struct {
		trips int
		lines map[string]bool
	}
	byService := map[string]map[network]*load{}
	for _, l := range lines {
		if services[l.service] == nil {
			continue
		}
		nets := byService[l.service]
		if nets == nil {
			nets = map[network]*load{}
			byService[l.service] = nets
		}
		n := network{l.company, l.mode}
		if nets[n] == nil {
			nets[n] = &load{lines: map[string]bool{}}
		}
		nets[n].trips += l.trips
		nets[n].lines[l.route] = true
	}
	type day struct {
		at           time.Time
		date         string
		trips, lines int
	}
	days := map[network][]day{}
	var dates []day
	for d := first; !d.After(last.Add(12*time.Hour)) && len(dates) < holeMaxDays; d = d.AddDate(0, 0, 1) {
		if !isRegionalHoliday(d.UnixMilli()) {
			dates = append(dates, day{at: d, date: gtfsDay(d)})
		}
	}
	for i, d := range dates {
		runs := map[network]*load{}
		for id, nets := range byService {
			if !services[id].on(d.at, d.date) {
				continue
			}
			for n, l := range nets {
				if runs[n] == nil {
					runs[n] = &load{lines: map[string]bool{}}
				}
				runs[n].trips += l.trips
				for r := range l.lines {
					runs[n].lines[r] = true
				}
			}
		}
		for n, l := range runs {
			if days[n] == nil {
				days[n] = make([]day, len(dates))
				for j := range dates {
					days[n][j] = day{at: dates[j].at, date: dates[j].date}
				}
			}
			days[n][i].trips, days[n][i].lines = l.trips, len(l.lines)
		}
	}
	var out []timetableHole
	for n, all := range days {
		start, end := 0, len(all)-1
		for start < end && all[start].trips == 0 {
			start++
		}
		for end > start && all[end].trips == 0 {
			end--
		}
		// normal is what the network has on that weekday in the weeks nearest to i.
		normal := func(i int, wd time.Weekday) (trips, lines int) {
			var near []day
			for step := 0; len(near) < holeWeeks && step < len(all); step++ {
				for _, j := range []int{i - step, i + step} {
					if j != i && j >= start && j <= end && all[j].at.Weekday() == wd {
						near = append(near, all[j])
					}
				}
			}
			t, l := make([]int, len(near)), make([]int, len(near))
			for k, d := range near {
				t[k], l[k] = d.trips, d.lines
			}
			return median(t), median(l)
		}
		for i, d := range all {
			trips, count := normal(i, d.at.Weekday())
			if d.trips == 0 && trips == 0 && d.at.Weekday() == time.Saturday {
				trips, count = normal(i, time.Sunday)
			}
			if count < holeMinLines || d.trips*2 >= trips {
				continue
			}
			h := timetableHole{network: n, date: d.date, kind: holeFew, trips: d.trips, normal: trips, lines: count}
			if d.trips == 0 {
				h.kind = holeNone
			}
			out = append(out, h)
		}
	}
	slices.SortFunc(out, func(a, b timetableHole) int {
		return cmp.Or(strings.Compare(a.date, b.date), strings.Compare(a.company, b.company), a.mode-b.mode)
	})
	return out
}
