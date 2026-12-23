package main

// What Mataró Bus's timetable cannot know of a day: a summer whose dates are not
// published yet, and the evenings of 24 and 31 December without the operator's
// notice of the last buses. The times stay, with a note.

import (
	"slices"
	"strings"
	"time"
)

const (
	doubtSeason = "season"    // the summer timetable has no dates yet: these are the winter's
	doubtEarly  = "early"     // the last buses leave earlier, and it is not known when
	endsEarly   = "endsEarly" // they do, and the boards know when: the timetable page has the usual ones

	earlyFinishFromSec = 20 * 3600 // no line has finished before on those days
	summerSlackDays    = 7         // the summer timetable begins on another date each year
)

// summerUnknown is whether a day of a year without a published summer timetable
// is one the other years had it on.
func summerUnknown(key string) bool {
	noticeWindowsMu.RLock()
	windows := slices.Concat(summerWindows, noticeWindows)
	noticeWindowsMu.RUnlock()
	expected := false
	for _, w := range windows {
		if w.Season != "summer" || len(w.From) != 10 || len(w.To) != 10 {
			continue
		}
		if strings.HasPrefix(w.From, key[:4]) || strings.HasPrefix(w.To, key[:4]) {
			return false
		}
		expected = expected || within(key, shiftKey(key[:4]+w.From[4:], -summerSlackDays), shiftKey(key[:4]+w.To[4:], summerSlackDays))
	}
	return expected
}

func shiftKey(key string, days int) string {
	d, err := time.Parse("2006-01-02", key)
	if err != nil {
		return key
	}
	return d.AddDate(0, 0, days).Format("2006-01-02")
}

// mataroDoubt is why a timetable departure of a Mataró Bus line may not be true,
// or "".
func mataroDoubt(lineID string, ms int64) string {
	d := time.UnixMilli(ms).In(madrid)
	if d.Month() == time.December && (d.Day() == 24 || d.Day() == 31) && d.Hour()*3600+d.Minute()*60 >= earlyFinishFromSec {
		for _, dir := range []string{"11", "12"} {
			if _, ok := calendarLastDeparture(lineID, dir, ms); !ok {
				return doubtEarly
			}
		}
	}
	if m := d.Month(); m >= time.June && m <= time.September && resolveDayType(ms).DayType == "weekday" && !resolveSeason(ms).Known {
		return doubtSeason
	}
	return ""
}

// addMataroDay says on a Mataró Bus board what is not certain of its timetable
// departures.
func addMataroDay(board *Obj) {
	if board == nil {
		return
	}
	for _, x := range append(slices.Clone(board.Arr("departures")), board.Arr("upcomingDepartures")...) {
		d, _ := x.(*Obj)
		if d == nil || truthy(d.Get("isRealTime")) {
			continue
		}
		at, ok := isoMs(or(d.Get("aimedIso"), d.Get("expectedIso")))
		if !ok {
			continue
		}
		if kind := mataroDoubt(jsString(d.Get("lineId")), at); kind != "" {
			board.Set("holiday", O("date", madridDateKey(at), "kind", kind))
			return
		}
	}
}

// addMataroDoubts marks the rides of a plan by a Mataró bus that may not run.
func addMataroDoubts(plan *Obj) {
	for _, x := range plan.Arr("itineraries") {
		it, _ := x.(*Obj)
		for _, y := range listOf(it.Get("legs")) {
			leg, _ := y.(*Obj)
			if leg == nil || truthy(leg.Get("isRealTime")) || jsString(or(leg.Get("agencyId"), mataroAgency.ID)) != mataroAgency.ID {
				continue
			}
			if at, ok := isoMs(leg.Get("boardAt")); ok {
				if kind := mataroDoubt(reLeadingL.ReplaceAllString(jsString(leg.Get("lineId")), ""), at); kind != "" {
					leg.Set("holiday", kind)
				}
			}
		}
	}
}

func isoMs(v any) (int64, bool) {
	s, _ := v.(string)
	t, err := time.Parse(time.RFC3339, s)
	return t.UnixMilli(), err == nil
}

func (s *Server) calendarInfoOf(board *Obj) any {
	if v := board.Get("calendarInfo"); truthy(v) {
		return v
	}
	return s.calendarInfo()
}

// mataroScheduleNote adds to a line's timetable page what is particular of today.
func mataroScheduleNote(lineID string, now time.Time, out *Obj) *Obj {
	noon := serviceNoon(now)
	kind := mataroDoubt(lineID, noon.Add(9*time.Hour).UnixMilli()) // 21:00
	if kind == "" {
		for _, dir := range []string{"11", "12"} {
			if _, ok := calendarLastDeparture(lineID, dir, noon.UnixMilli()); ok {
				kind = endsEarly
			}
		}
	}
	if kind != "" {
		out.Set("holiday", O("date", madridDateKey(noon.UnixMilli()), "kind", kind))
	}
	return out
}
