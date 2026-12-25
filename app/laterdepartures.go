package main

// What leaves after an empty board. A board looks two hours ahead, and the last
// bus of the day may have gone: the next departures of the timetable, whichever
// day they are, go below "none in the next 120 minutes".

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"
)

const (
	laterRows    = 8
	laterEnough  = 3  // of today: tomorrow is not looked at
	laterDays    = 21 // a school's line after its holidays; noServiceToday says the rest
	laterKept    = 10 * time.Minute
	laterKeptMax = 600
	laterTimeout = 3 * time.Second
	// Night services belong to the day before until this hour, and the first
	// departure of a morning is after it.
	laterMorning = 4 * 3600
	laterNoon    = 12 * 3600 // one in the afternoon opens no morning
)

// laterDeparture is one departure of the timetable, on any day.
type laterDeparture struct {
	day   *stopLineDay
	at    time.Time
	first bool // of the morning
}

// laterRead keeps the days read at a place, of one of its lines or of all.
var laterRead = struct {
	sync.Mutex
	pages *pageIndex // the places are of this index
	of    map[string]laterDay
}{}

type laterDay struct {
	at   time.Time
	days []*stopLineDay
}

func laterDayOf(ctx context.Context, x *pageIndex, st *pageStop, ref string, lines []*pageLine, day time.Time) ([]*stopLineDay, error) {
	key := ref + "\x00" + st.Slug + "\x00" + gtfsDay(day)
	laterRead.Lock()
	if laterRead.pages != x || len(laterRead.of) >= laterKeptMax {
		laterRead.pages, laterRead.of = x, map[string]laterDay{}
	}
	kept, ok := laterRead.of[key]
	laterRead.Unlock()
	if ok && time.Since(kept.at) < laterKept {
		return kept.days, nil
	}
	days, err := stopDayOfLines(ctx, st, lines, day)
	if err = cmp.Or(err, ctx.Err()); err != nil {
		return nil, err
	}
	laterRead.Lock()
	if laterRead.pages == x {
		laterRead.of[key] = laterDay{time.Now(), days}
	}
	laterRead.Unlock()
	return days, nil
}

// laterDepartures are the first departures of some lines at a place from a moment
// on: those left today and, when they are few, those of the next day with any.
// Those before looked are left out, unless the hour is a guess: the board that
// looked at them had none. ref names the lines in what is kept. Call it without
// the World lock.
func laterDepartures(ctx context.Context, x *pageIndex, st *pageStop, ref string, lines []*pageLine, keep func(*stopLineDay) bool, from, looked time.Time) (out []laterDeparture) {
	today := serviceNoon(from)
	if from.Before(today.Add((laterMorning - 12*3600) * time.Second)) {
		today = today.AddDate(0, 0, -1)
	}
	for n := range laterDays + 1 {
		noon := today.AddDate(0, 0, n)
		read, err := laterDayOf(ctx, x, st, ref, lines, noon)
		if err != nil {
			break
		}
		var days []*stopLineDay
		for _, d := range read {
			if keep(d) {
				days = append(days, d)
			}
		}
		start := noon.Add(-12 * time.Hour)
		for i, d := range nextOf(days, start, 1<<20) {
			at := start.Add(time.Duration(d.sec) * time.Second)
			if at.Before(from) || at.Before(looked) && !d.day.Approx {
				continue
			}
			out = append(out, laterDeparture{d.day, at, i == 0 && d.sec >= laterMorning && d.sec < laterNoon})
		}
		// After a day the timetable says nothing of, the next one is not "the next".
		if len(out) >= laterEnough || len(out) > 0 && n > 0 || nothingKnown(days) {
			break
		}
	}
	slices.SortStableFunc(out, func(a, b laterDeparture) int { return a.at.Compare(b.at) })
	return out[:min(len(out), laterRows)]
}

// nothingKnown is whether no timetable says what leaves on a day.
func nothingKnown(days []*stopLineDay) bool {
	unknown := false
	for _, d := range days {
		if !d.Ends && !d.Unknown {
			return false
		}
		unknown = unknown || d.Unknown
	}
	return unknown
}

// row is the departure as a board has it, with its day.
func (l laterDeparture) row(now time.Time) *Obj {
	dir := ""
	if l.day.Dir != nil { // not of a shorter trip
		dir = l.day.Dir.ID
	}
	o := predictedDeparture("timetable", time.Time{}, &railDeparture{DepartUnix: l.at.Unix()}, l.day.Toward, dir, nil, now)
	date := l.at.In(madrid).Format(time.DateOnly)
	o.Set("date", date)
	o.Set("isToday", date == now.In(madrid).Format(time.DateOnly))
	o.Set("isFirstOfDay", l.first)
	if l.day.Approx {
		o.Set("isApproximate", true)
	}
	if l.day.Doubt != "" {
		o.Set("mayNotRun", true) // a holiday, or a notice of less service
	}
	return o
}

// laterCounted is how far ahead a departure is counted in minutes (laterDay.ts).
const laterCounted = 180

// dateFarOnes gives their day to the departures hours away: the timetables of
// some operators go on into tomorrow.
func dateFarOnes(board *Obj, now time.Time) {
	if board == nil {
		return
	}
	for _, x := range board.Arr("departures") {
		d, _ := x.(*Obj)
		if d == nil || d.Has("date") {
			continue
		}
		if away, ok := d.Get("minutesAway").(float64); !ok || away <= laterCounted {
			continue
		}
		if ms, ok := parseDateJS(d.Str("expectedIso")); ok {
			date := time.UnixMilli(ms).In(madrid).Format(time.DateOnly)
			d.Set("date", date)
			d.Set("isToday", date == now.In(madrid).Format(time.DateOnly))
		}
	}
}

// addLater puts the next departures in the board of a line's stop when it is
// empty. from is the end of what the board already looked at.
func addLater(ctx context.Context, board *Obj, agency, code, stopID, direction string, from, now time.Time) {
	if board == nil || len(board.Arr("departures")) > 0 {
		return
	}
	if none, _ := board.Get("noServiceToday").(*Obj); none != nil && truthy(none.Get("ended")) {
		return // the line's timetable is over: another day's says nothing
	}
	for _, n := range board.Arr("stopNotices") {
		if o, _ := n.(*Obj); o != nil && o.Str("kind") == noticeClosed {
			return
		}
	}
	x := currentPages()
	ref := agency + ":" + code
	st, l := x.stopOf(ref, stopID), x.byRef[jsLower(ref)]
	if st == nil || l == nil {
		return
	}
	// A place has the stops of both sides of the street: only the one asked for.
	here := func(d *pageDir) bool {
		for i, s := range d.Stops {
			if s == st && d.stopID(i) == stopID {
				return true
			}
		}
		return false
	}
	asked := func(d *pageDir) bool { return d.ID == direction && here(d) }
	if !slices.ContainsFunc(l.Dirs, func(d pageDir) bool { return asked(&d) }) {
		asked = here
	}
	setLater(ctx, board, x, st, l.Ref, []*pageLine{l}, func(d *stopLineDay) bool { return asked(d.Dir) }, now, from, now)
}

func setLater(ctx context.Context, board *Obj, x *pageIndex, st *pageStop, ref string, lines []*pageLine, keep func(*stopLineDay) bool, from, looked, now time.Time) []laterDeparture {
	ctx, cancel := context.WithTimeout(ctx, laterTimeout)
	defer cancel()
	list := laterDepartures(ctx, x, st, ref, lines, keep, from, looked)
	rows, gap := make([]any, 0, len(list)), false
	for _, l := range list {
		rows = append(rows, l.row(now))
		gap = gap || l.day.StandIn
	}
	if len(rows) > 0 {
		board.Set("laterDepartures", rows)
	}
	if gap {
		board.Set("laterGap", true) // another day's timetable stands in for theirs
	}
	return list
}
