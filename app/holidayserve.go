package main

// Which timetable stands in for a day the operator's file has nothing for, and
// what the pages say of a line on a holiday or on a day it does not run.

import (
	"context"
	"strconv"
	"time"
)

// ordinaryDay is a day with the timetable of its weekday. The one of a holiday
// cannot stand in for it, on a Saturday neither.
func ordinaryDay(d time.Time) bool { return !isRegionalHoliday(d.UnixMilli()) }

// standInDay is whether a day of a timetable can stand in for another it has
// nothing for. For a holiday that is a Sunday or another holiday, never an
// ordinary weekday, unless ordinary ones are asked for.
func standInDay(want time.Time, wd time.Weekday, noonMs int64, skipHolidays bool) bool {
	if !skipHolidays && isRegionalHoliday(want.UnixMilli()) {
		return wd == time.Sunday || isRegionalHoliday(noonMs)
	}
	return wd == want.Weekday() && !(skipHolidays && isRegionalHoliday(noonMs))
}

// standInColumn is the calendar column of the day type to read when only the
// weekdays of an expired timetable are left.
func standInColumn(day time.Time) string {
	if isRegionalHoliday(day.UnixMilli()) {
		return "sunday"
	}
	return gtfsWeekdayColumn[day.Weekday()]
}

// gtfsDateColumn is the calendar column of a YYYYMMDD date.
func gtfsDateColumn(date string) string {
	d, err := time.ParseInLocation("20060102", date, madrid)
	if err != nil {
		return "sunday"
	}
	return gtfsWeekdayColumn[d.Weekday()]
}

// resolveWeekendProbeDate returns the next upcoming Saturday or Sunday that is no
// public holiday, unless the feed is active and that date falls past
// effectiveEndDate, in which case it steps back to the most recent matching one
// within the active feed window.
func resolveWeekendProbeDate(now time.Time, target time.Weekday, feedActive bool, effectiveEndDate string) time.Time {
	d := nextOrdinaryDate(now, target)
	if feedActive && isValidGtfsDate(effectiveEndDate) && d.Format("20060102") > effectiveEndDate {
		for n := 1; n <= 4; n++ {
			prev := d.AddDate(0, 0, -7*n)
			if prev.Format("20060102") <= effectiveEndDate && !isRegionalHoliday(prev.UnixMilli()) {
				return prev
			}
		}
	}
	return d
}

// nextOrdinaryDate is nextWeekdayDate without the public holidays: they do not
// have the timetable of their weekday.
func nextOrdinaryDate(now time.Time, target time.Weekday) time.Time {
	d := nextWeekdayDate(now, target)
	for n := 0; n < 4 && isRegionalHoliday(d.UnixMilli()); n++ {
		d = d.AddDate(0, 0, 7)
	}
	return d
}

// feedRuns is whether the timetable has any trip that day. When it has, a line
// without one does not run: nothing stands in for it.
func (t *rtTimetable) feedRuns(ctx context.Context, day time.Time) bool {
	date := gtfsDay(day)
	t.mu.Lock()
	runs, known := t.runsOn[date]
	t.mu.Unlock()
	if known {
		return runs
	}
	err := t.db.QueryRowContext(ctx, `WITH active(service_id) AS (
	    SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND `+gtfsWeekdayColumn[day.Weekday()]+` = 1
	    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
	    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2)
	  SELECT EXISTS (SELECT 1 FROM trips WHERE service_id IN (SELECT service_id FROM active))`, date).Scan(&runs)
	if err != nil {
		return true // not known: nothing is made up
	}
	t.mu.Lock()
	if t.runsOn == nil || len(t.runsOn) > 30 {
		t.runsOn = map[string]bool{}
	}
	t.runsOn[date] = runs
	t.mu.Unlock()
	return runs
}

// hasDay is whether a timetable that has not ended says what runs that day. An
// empty holiday is an answer; an empty ordinary day is a hole in it.
func (t *rtTimetable) hasDay(ctx context.Context, day time.Time) bool {
	h, date := t.feedHorizon(ctx), gtfsDay(day)
	if date < h.FirstDay && date >= gtfsDay(serviceNoon(time.UnixMilli(nowMs()))) {
		return false // it begins later
	}
	return h.CalendarEndDate != "" && date <= h.CalendarEndDate || isRegionalHoliday(day.UnixMilli()) || t.feedRuns(ctx, day)
}

// lineHasDay is hasDay without the days on which all of the line's network is
// missing.
func (t *rtTimetable) lineHasDay(ctx context.Context, code string, day time.Time) bool {
	return t.hasDay(ctx, day) && !t.watch(ctx).missing(code, day)
}

// nextServiceDays is how far ahead a line that does not run today is looked up.
const nextServiceDays = 370

// nextDay is the first day after day the line calls at the stop, as
// YYYY-MM-DD; nil when the timetable has none.
func (b *stopScheduleBatch) nextDay(day time.Time) any {
	if b == nil || len(b.byService) == 0 {
		return nil
	}
	for n := 1; n <= nextServiceDays; n++ {
		if d := day.AddDate(0, 0, n); len(b.daySecsStrict(d)) > 0 {
			return d.Format("2006-01-02")
		}
	}
	return nil
}

// anotherSeason is whether the next day with the line's service of a weekday is so
// far away that it says nothing of now, for a line that runs on other days.
func (b *stopScheduleBatch) anotherSeason(day time.Time, date string) bool {
	return date > gtfsDay(day.AddDate(0, 0, sameSeasonDays)) && !b.notNow(day)
}

// notNow is whether the line only calls at the stop in another season.
func (b *stopScheduleBatch) notNow(day time.Time) bool {
	if b == nil || len(b.byService) == 0 {
		return false
	}
	for n := -7; n <= sameSeasonDays; n++ {
		if len(b.daySecsStrict(day.AddDate(0, 0, n))) > 0 {
			return false
		}
	}
	return true
}

// sameSeasonDays is longer than any holidays without school buses but the summer's.
const sameSeasonDays = 45

// noServiceToday is what a board says of a line that does not call at its stop
// that day: nil when it does, or when the timetable does not say. A line whose
// own timetable is over gets its last day.
func (t *rtTimetable) noServiceToday(ctx context.Context, code, stopID string, dir int, now time.Time) *Obj {
	day := serviceNoon(now)
	_, status := classifyGtfsFeedHorizon(t.feedHorizon(ctx).scheduleEndDate(), day, gtfsExpiringSoonDays)
	if status == "expired" {
		return O("ended", formatGtfsDateISO(t.feedHorizon(ctx).scheduleEndDate()))
	}
	if last := t.watch(ctx).ended(code, day); last != "" {
		return O("ended", formatGtfsDateISO(last))
	}
	if !t.lineHasDay(ctx, code, day) {
		return nil
	}
	b, err := t.loadStopScheduleBatch(ctx, code, stopID, dir)
	if err != nil || len(b.byService) == 0 || len(b.daySecsStrict(day)) > 0 {
		return nil
	}
	return O("next", b.nextDay(day))
}

func serviceNoon(now time.Time) time.Time {
	d := now.In(madrid)
	return time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, madrid)
}

// lineHoliday is what is known of a line that day: "" on ordinary days and for
// lines whose timetable has the holiday.
func lineHoliday(ctx context.Context, agency, code string, day time.Time) string {
	if !isRegionalHoliday(day.UnixMilli()) {
		return ""
	}
	if agency == movAgencyID {
		return "" // moventis.es publishes each day
	}
	if agency == sagalesAgencyID || agency == movVallesAgencyID || (agency == movLleidaAgencyID && isLleidaInterurbanCode(code)) {
		// Their timetable is the Generalitat's.
		op := catalogOp(agency)
		if op == nil || op.Profiles[code] == nil {
			return ""
		}
		gb, _, ok := findGencatBusScheduleMatch(agency, code, op.Profiles[code])
		if !ok {
			return ""
		}
		agency, code = gencatBusAgencyID, gb
	}
	tt, err := sharedRailTT.get(agency)
	if err != nil || tt == nil {
		return ""
	}
	return tt.holidayOn(ctx, day).kind(code)
}

// lineDayNote is what a visitor is told of a line that day: a holiday its
// timetable does not have, or a notice that it runs less.
func lineDayNote(ctx context.Context, agency, code string, day time.Time) *Obj {
	if a := reducedNotice(agency, code, day); a != nil {
		return a.note(day)
	}
	return holidayNote(day, lineHoliday(ctx, agency, code, day))
}

// addHoliday tells a board with timetable rows about the holiday.
func addHoliday(ctx context.Context, board *Obj, agency, code string, now time.Time) {
	if board == nil {
		return
	}
	rows := board.Arr("departures")
	timetable := len(rows) == 0
	for _, x := range rows {
		d, _ := x.(*Obj)
		timetable = timetable || d != nil && !truthy(d.Get("isRealTime"))
	}
	if !timetable {
		return
	}
	if note := lineDayNote(ctx, agency, code, serviceNoon(now)); note != nil {
		board.Set("holiday", note)
	}
}

// knownDepartures are the departures a predicted bus can be compared with: none
// when the timetable has ended, or on a holiday it did not have.
func (t *rtTimetable) knownDepartures(ctx context.Context, code, stopID string, dir int, now time.Time) []railDeparture {
	list, expired, err := t.departuresWithStatus(ctx, code, stopID, dir, now)
	if err != nil || expired || t.holidayOn(ctx, serviceNoon(now)).kind(code) != "" {
		return nil
	}
	return list
}

// fixHolidays puts the holidays of the bundled file right as those of the others
// (holidayservice.go).
func (g *gcData) fixHolidays() {
	services := map[string]*serviceDays{}
	from, to := "", ""
	widen := func(d string) {
		if len(d) != 8 {
			return
		}
		if from == "" || d < from {
			from = d
		}
		to = max(to, d)
	}
	for id, s := range g.Services {
		sd := &serviceDays{added: g.added[id], removed: g.removed[id]}
		if s.Days != ([7]int{}) {
			w := serviceWeek{start: s.Start, end: s.End}
			for i, on := range s.Days {
				w.days[(i+1)%7] = on == 1
			}
			sd.weeks = append(sd.weeks, w)
			widen(s.Start)
			widen(s.End)
		}
		for d := range sd.added {
			widen(d)
		}
		services[id] = sd
	}
	var lines []routeService
	for id, l := range g.byMovLine {
		trips := map[string]int{}
		for _, d := range l.Directions {
			for _, t := range d.Trips {
				trips[t.Service.String()]++
			}
		}
		for svc, n := range trips {
			lines = append(lines, routeService{route: strconv.Itoa(id), service: svc, trips: n})
		}
	}
	fix := findHolidayFix(services, lines, regionalHolidaysBetween(from, to))
	for _, c := range fix.changes {
		if c.on {
			g.added[c.service][c.date] = true
			delete(g.removed[c.service], c.date)
		} else {
			g.removed[c.service][c.date] = true
		}
	}
	g.holidays = fix.marks
}

// standsIn is whether another day's timetable is shown: the file has none.
func (g *gcData) standsIn(lineID int, day time.Time) bool {
	date, ok := g.effectiveDate(lineID, day)
	return ok && date != gtfsDay(day)
}

// holidayKind is lineHoliday for a line of the bundled file.
func (g *gcData) holidayKind(lineID int, day time.Time) string {
	if g.byMovLine[lineID] == nil {
		return ""
	}
	if kind := g.holidays[gtfsDay(day)][strconv.Itoa(lineID)]; kind != "" {
		return kind
	}
	if isRegionalHoliday(day.UnixMilli()) && g.standsIn(lineID, day) {
		return holidayDeduced // a Sunday is shown
	}
	return ""
}

// scheduleToday is what a line's timetable says of today beside its three day
// types.
type scheduleToday struct {
	day     time.Time
	known   bool   // the operator's timetable has this day
	ended   string // the last day of the line's own timetable, when it is over
	holiday string // deduced or unsure
	reduced *railAlert
	runs    bool
	apart   bool // a stop was asked for, and this direction has another
	asked   bool // the line calls at the stop on some day
	next    any  // when not: the first day it does
}

// of looks at one direction, and gives its departures on a holiday: they are
// what the Sundays and holidays column has to show today.
func (s *scheduleToday) of(b *stopScheduleBatch) []int {
	secs := b.daySecsStrict(s.day)
	if s.apart {
		s = &scheduleToday{day: s.day, holiday: s.holiday} // it says nothing of the stop asked for
	}
	s.asked = s.asked || b != nil && len(b.byService) > 0
	if len(secs) == 0 {
		if next := b.nextDay(s.day); s.next == nil || next != nil && jsString(next) < jsString(s.next) {
			s.next = next
		}
		return nil
	}
	s.runs = true
	if s.holiday == holidayUnsure || !isRegionalHoliday(s.day.UnixMilli()) {
		return nil
	}
	return secs
}

func (s *scheduleToday) note(out *Obj) {
	if s.reduced != nil {
		out.Set("holiday", s.reduced.note(s.day))
	} else if note := holidayNote(s.day, s.holiday); note != nil {
		out.Set("holiday", note)
	}
	if s.ended != "" {
		out.Set("noServiceToday", O("ended", formatGtfsDateISO(s.ended)))
	} else if s.known && s.asked && !s.runs {
		out.Set("noServiceToday", O("next", s.next))
	}
}
