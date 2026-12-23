package main

// The notices as the pages list them: without the finished ones, each text once,
// and first what is about today.

import (
	"slices"
	"strings"
	"time"
)

// noticeNewDays is how long a notice without a date in it counts as today's.
const noticeNewDays = 7

type noticeList struct {
	now  time.Time
	x    *noticeIndex
	rows []*noticeRow
	seen map[string]*noticeRow
}

type noticeRow struct {
	a      *railAlert
	agency string
	kind   string
	lang   string
	today  bool
	start  int64
	count  int
	lines  []string
	stops  []railAlertStop
}

func newNoticeList(now time.Time) *noticeList {
	return &noticeList{now: now, x: notices(), seen: map[string]*noticeRow{}}
}

// add takes a notice of an operator, or leaves it when it is finished.
func (l *noticeList) add(a *railAlert, agency string) {
	r := l.x.readOf(a)
	if noticeIsOver(r, l.now.Unix()) {
		return
	}
	// FGC sends the same text for every station, with a full stop or without.
	key := agency + "\x00" + strings.TrimRight(noticeNorm(a.Header), ". ") + "\x00" + strings.TrimRight(noticeNorm(a.Description), ". ")
	row := l.seen[key]
	if row == nil {
		row = &noticeRow{a: a, agency: agency, kind: r.kind, lang: r.lang, today: noticeToday(a, r, l.now), start: noticeStart(a, r), lines: slices.Clone(a.Lines), stops: slices.Clone(a.Stops), count: 1}
		l.seen[key] = row
		l.rows = append(l.rows, row)
		return
	}
	row.count++
	row.today, row.start = row.today || noticeToday(a, r, l.now), max(row.start, noticeStart(a, r))
	for _, line := range a.Lines {
		if !slices.Contains(row.lines, line) {
			row.lines = append(row.lines, line)
		}
	}
	for _, s := range a.Stops {
		if !slices.Contains(row.stops, s) {
			row.stops = append(row.stops, s)
		}
	}
}

// noticeStart is when it began, 0 when unknown.
func noticeStart(a *railAlert, r noticeRead) (start int64) {
	for _, p := range a.Periods {
		start = max(start, int64(p.Start))
	}
	if r.since != 0 && (start == 0 || r.since < start) {
		return r.since
	}
	return start
}

// noticeToday is whether a notice changes a trip made today: a train or a section,
// one that names today or tomorrow, or a new one without dates.
func noticeToday(a *railAlert, r noticeRead, now time.Time) bool {
	switch {
	case r.kind == noticeTransfer:
		return false
	case r.kind == noticeTrain || r.kind == noticeSection:
		return r.since < now.Unix()+86400
	case len(r.days) > 0 && r.kind == noticeReduced:
		today := serviceNoon(now)
		return slices.Contains(r.days, gtfsDay(today)) || slices.Contains(r.days, gtfsDay(today.AddDate(0, 0, 1)))
	}
	start := noticeStart(a, r)
	return start != 0 && now.Unix()-start < noticeNewDays*86400
}

func (l *noticeList) json() []any {
	slices.SortStableFunc(l.rows, func(a, b *noticeRow) int {
		for _, d := range [][2]bool{{b.today, a.today}, {a.kind == noticeTransfer, b.kind == noticeTransfer}, {b.a.Featured, a.a.Featured}} {
			if d[0] != d[1] {
				if d[0] {
					return 1
				}
				return -1
			}
		}
		if a.start != b.start && a.start != 0 && b.start != 0 {
			if a.start > b.start {
				return -1
			}
			return 1
		}
		return 0
	})
	out := make([]any, 0, len(l.rows))
	for _, r := range l.rows {
		if len(r.stops) > len(r.a.Stops) {
			sortRailAlertStops(r.stops)
		}
		lines, stops, periods := make([]any, len(r.lines)), make([]any, len(r.stops)), make([]any, 0, len(r.a.Periods))
		for i, line := range r.lines {
			lines[i] = line
		}
		for i, s := range r.stops {
			stops[i] = O("id", s.ID, "name", s.Name)
		}
		for _, p := range r.a.Periods {
			var start, end any
			if p.Start > 0 {
				start = float64(p.Start) * 1000
			}
			if p.End > 0 {
				end = float64(p.End) * 1000
			}
			periods = append(periods, O("start", start, "end", end))
		}
		o := O(
			"id", r.a.ID, "agencyId", r.agency,
			"header", strOrNil(r.a.Header), "description", strOrNil(r.a.Description),
			"lang", strOrNil(r.lang), "url", strOrNil(r.a.URL),
			"cause", r.a.Cause, "effect", r.a.Effect,
			"featured", r.a.Featured,
			"lines", lines, "stops", stops, "activePeriods", periods,
			"kind", strOrNil(r.kind), "today", r.today,
		)
		if r.count > 1 {
			o.Set("count", float64(r.count))
		}
		out = append(out, o)
	}
	return out
}
