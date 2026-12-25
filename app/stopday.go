package main

// The timetable of one day at a stop, of all its lines at once: what its page
// says before anything live. buildRailLineSchedule answers the same for one
// line and the three kinds of day.

import (
	"cmp"
	"context"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
)

// stopLineDay is what one line does at a stop on a day.
type stopLineDay struct {
	Line    *pageLine
	Dir     *pageDir
	Toward  string
	Secs    []int  // seconds from the start of the service day, in order
	Night   []int  // those left of the day before, after midnight, from today's midnight
	Doubt   string // why today's times may not be true: a kind of holidayNote
	Ends    bool   // the line ends here: nobody boards
	StandIn bool   // the operator's file has not this day: that of a like one
	Unknown bool   // no timetable to read
	Approx  bool   // the operator does not publish the hours of this stop: guessTimes
	// Those that end well before the rest, by where: "Arenys de Mar" of the
	// trains to Maçanet. Their times are not in Secs.
	Short []*stopLineDay
}

// shortRunM is how far from the end of the line a trip must end to be told
// apart: less is another stop of the same place.
const shortRunM = 1500

// withShort is the days and, after each, its shorter trips.
func withShort(days []*stopLineDay) []*stopLineDay {
	out := make([]*stopLineDay, 0, len(days))
	for _, d := range days {
		out = append(append(out, d), d.Short...)
	}
	return out
}

// short is the day of the trips that end at a place.
func (d *stopLineDay) short(toward string) *stopLineDay {
	for _, s := range d.Short {
		if s.Toward == toward {
			return s
		}
	}
	s := &stopLineDay{Line: d.Line, Toward: toward, Approx: d.Approx}
	d.Short = append(d.Short, s)
	return s
}

// addNight adds what is left after midnight of the day before.
func (d *stopLineDay) addNight(before *stopLineDay) {
	for _, s := range withShort([]*stopLineDay{before}) {
		if len(s.Secs) == 0 || s.Secs[len(s.Secs)-1] < 86400 {
			continue
		}
		to := d // the day before most may have gone elsewhere
		if s.Toward != d.Toward {
			to = d.short(s.Toward)
		}
		for _, sec := range s.Secs {
			if sec >= 86400 {
				to.Night = append(to.Night, sec-86400)
			}
		}
	}
}

// stopVisit is one line in one direction at a stop, in the timetable that has it.
type stopVisit struct {
	out          *stopLineDay
	agency, code string
	stopID       string
	dir          int
	stops        []*pageStop // of the line in this direction
}

// stopDay reads the timetable of a place on the service day of now. Call it
// without the World lock.
func stopDay(ctx context.Context, s *pageStop, now time.Time) ([]*stopLineDay, error) {
	return stopDayOfLines(ctx, s, s.Lines, now)
}

// stopDayOfLines is stopDay for some of its lines.
func stopDayOfLines(ctx context.Context, s *pageStop, lines []*pageLine, now time.Time) (out []*stopLineDay, err error) {
	var visits []*stopVisit
	for _, l := range lines {
		for di := range l.Dirs {
			d := &l.Dirs[di]
			at := slices.Index(d.Stops, s)
			if at < 0 {
				continue
			}
			day := &stopLineDay{Line: l, Dir: d, Toward: l.toward(d)}
			if at == len(d.Stops)-1 {
				day.Ends = true
				if d.Stops[0] == s { // a circle
					at, day.Ends = 0, false
				}
			}
			out = append(out, day)
			if day.Ends {
				continue
			}
			id := d.stopID(at)
			if d.mataro != nil {
				// With the last buses of 24 and 31 December, when they are known.
				at := serviceNoon(now).UnixMilli()
				day.Secs = clockSecs(departuresForStopFrom(getDirectionScheduleOn(l.Ref, d.key, todayScheduleDayType(now), "", at), id))
				if n := len(day.Secs); n > 0 {
					day.Doubt = mataroDoubt(l.Ref, serviceNoon(now).Add(-12*time.Hour).Add(time.Duration(day.Secs[n-1])*time.Second).UnixMilli())
				}
				continue
			}
			v := &stopVisit{out: day, agency: l.Agency, code: strings.TrimPrefix(l.Ref, l.Agency+":"), stopID: id, dir: d.rail.DirectionID, stops: d.Stops}
			if !v.locate(d.rail.Stops[at], now) {
				day.Unknown = day.Secs == nil
				continue
			}
			if note := lineDayNote(ctx, l.Agency, l.own(), serviceNoon(now)); note != nil {
				day.Doubt = note.Str("kind")
			}
			visits = append(visits, v)
		}
	}
	for len(visits) > 0 {
		agency := visits[0].agency
		var same, rest []*stopVisit
		for _, v := range visits {
			if v.agency == agency {
				same = append(same, v)
			} else {
				rest = append(rest, v)
			}
		}
		err = cmp.Or(err, readStopDay(ctx, agency, same, now))
		visits = rest
	}
	return out, err
}

// locate finds the timetable a visit is in. The lines of some operators are in
// the Generalitat's. False when there is nothing more to read.
func (v *stopVisit) locate(stop *rtLineStop, now time.Time) bool {
	if v.agency == movAgencyID {
		if v.bundled(now) {
			return false
		}
	}
	if !borrowsTimetable(v.agency, v.code) {
		return true
	}
	op := catalogOp(v.agency)
	if op == nil {
		return false
	}
	code, prof, ok := findGencatBusScheduleMatch(v.agency, v.code, op.Profiles[v.code])
	if !ok {
		return false
	}
	// Its stops and directions have other numbers: the same place, going the same way.
	own := v.out.Line.Dirs
	var ends *rtLineStop
	for i := range own {
		if own[i].rail != nil && own[i].rail.DirectionID == v.dir {
			ends = own[i].rail.Stops[len(own[i].rail.Stops)-1]
		}
	}
	best := -1.0
	for i := range prof.Directions {
		d := &prof.Directions[i]
		near := -1
		for si, st := range d.Stops[:max(len(d.Stops)-1, 0)] {
			if m := distM(st.Lat, st.Lon, stop.Lat, stop.Lon); m < 250 && (near < 0 || m < distM(d.Stops[near].Lat, d.Stops[near].Lon, stop.Lat, stop.Lon)) {
				near = si
			}
		}
		if near < 0 || ends == nil {
			continue
		}
		last := d.Stops[len(d.Stops)-1]
		if m := distM(last.Lat, last.Lon, ends.Lat, ends.Lon); best < 0 || m < best {
			best = m
			v.agency, v.code, v.stopID, v.dir = gencatBusAgencyID, code, d.Stops[near].ID, d.DirectionID
		}
	}
	return best >= 0
}

// clockSecs reads the times of a day in order; those after midnight count on.
func clockSecs(times []string) []int {
	out := make([]int, 0, len(times))
	last := -1
	for _, t := range times {
		h, m, ok := strings.Cut(t, ":")
		hh, e1 := strconv.Atoi(h)
		mm, e2 := strconv.Atoi(m[:min(2, len(m))])
		if !ok || e1 != nil || e2 != nil {
			continue
		}
		s := hh*3600 + mm*60
		for s < last-6*3600 {
			s += 86400
		}
		last = s
		out = append(out, s)
	}
	return out
}

// lineAt is a line in one direction at a stop.
type lineAt struct {
	stop, code string
	dir        int
}

// readStopDay fills in the visits of one operator's timetable.
// Its error is one that may pass: what it says then is not to be kept.
func readStopDay(ctx context.Context, agency string, visits []*stopVisit, now time.Time) error {
	tt, err := sharedRailTT.get(agency)
	if err != nil || tt == nil {
		for _, v := range visits {
			v.out.Unknown = true
		}
		return err
	}
	day := serviceNoon(now)
	_, status := classifyGtfsFeedHorizon(tt.feedHorizon(ctx).scheduleEndDate(), day, gtfsExpiringSoonDays)
	var known []*stopVisit
	for _, v := range visits {
		if status != "expired" && tt.lineHasDay(ctx, v.code, day) {
			known = append(known, v)
			continue
		}
		b, e := tt.loadStopScheduleBatch(ctx, v.code, v.stopID, v.dir)
		if e != nil {
			v.out.Unknown, err = true, e
			continue
		}
		v.out.Secs, _ = b.daySecsForHorizon(day, status == "expired")
		v.out.StandIn = len(v.out.Secs) > 0
		v.out.Approx = b.approx
		v.out.Unknown = !v.out.StandIn
	}
	if len(known) == 0 {
		return err
	}
	ids := map[string]bool{}
	args := []any{gtfsDay(day)}
	for _, v := range known {
		if !ids[v.stopID] {
			ids[v.stopID] = true
			args = append(args, v.stopID)
		}
	}
	notLast := `st.stop_sequence < (SELECT MAX(stop_sequence) FROM stop_times s2 WHERE s2.trip_id = st.trip_id)`
	if tt.hasMaxStopSeq(ctx) {
		notLast = `st.stop_sequence < t.max_stop_sequence`
	}
	// CROSS JOIN keeps the order: from the stop, and not from every trip of the day.
	rows, e := tt.db.QueryContext(ctx, `WITH active(service_id) AS (
	    SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND `+gtfsWeekdayColumn[day.Weekday()]+` = 1
	    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
	    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2
	  ), asked(stop_id, parent) AS (
	    SELECT stop_id, COALESCE(parent_station, '') FROM stops WHERE stop_id IN (`+schedulePlaceholders(len(ids))+`)
	  ), here(asked, stop_id) AS (
	    SELECT stop_id, stop_id FROM asked
	    UNION ALL SELECT a.stop_id, s.stop_id FROM asked a CROSS JOIN stops s ON s.parent_station = a.stop_id
	    UNION ALL SELECT a.stop_id, s.stop_id FROM asked a CROSS JOIN stops s ON a.parent != '' AND s.parent_station = a.parent
	  )
	  SELECT DISTINCT h.asked, COALESCE(r.short_name, ''), r.route_id, COALESCE(t.direction_id, 0), COALESCE(st.departure_sec, st.arrival_sec),
	         (SELECT l.stop_id FROM stop_times l WHERE l.trip_id = t.trip_id ORDER BY l.stop_sequence DESC LIMIT 1)
	    FROM here h CROSS JOIN stop_times st ON st.stop_id = h.stop_id
	    CROSS JOIN trips t ON t.trip_id = st.trip_id JOIN routes r ON r.route_id = t.route_id
	   WHERE t.service_id IN (SELECT service_id FROM active)
	     AND COALESCE(st.departure_sec, st.arrival_sec) IS NOT NULL AND `+notLast, args...)
	if e != nil {
		log.Printf("[StopDay] %s: %v", agency, e)
		for _, v := range known {
			v.out.Unknown = true
		}
		return e
	}
	defer rows.Close()
	found := map[lineAt][]stopRun{}
	for rows.Next() {
		var at lineAt
		var short, route string
		var run stopRun
		if rows.Scan(&at.stop, &short, &route, &at.dir, &run.sec, &run.last) != nil {
			continue
		}
		at.code = strings.ToLower(route)
		found[at] = append(found[at], run)
		if low := strings.ToLower(short); low != "" && low != at.code {
			at.code = low
			found[at] = append(found[at], run)
		}
	}
	err = cmp.Or(rows.Err(), err)
	rows.Close()
	ends := tt.lastStops(ctx, found)
	for _, v := range known {
		runs := found[lineAt{v.stopID, strings.ToLower(v.code), v.dir}]
		v.fill(runs, ends)
		if len(runs) == 0 {
			if e := tt.fillGuessed(ctx, v, gtfsDay(day)); e != nil {
				v.out.Unknown, err = true, cmp.Or(err, e)
			}
		}
	}
	return err
}

// stopRun is one departure and the stop its trip ends at.
type stopRun struct {
	sec  int
	last string
}

type endStop struct {
	name     string
	lat, lon float64
}

// lastStops reads the stops where trips end.
func (tt *rtTimetable) lastStops(ctx context.Context, found map[lineAt][]stopRun) map[string]endStop {
	out := map[string]endStop{}
	var ids []any
	for _, runs := range found {
		for _, r := range runs {
			if _, ok := out[r.last]; !ok {
				out[r.last] = endStop{}
				ids = append(ids, r.last)
			}
		}
	}
	for part := range slices.Chunk(ids, 400) {
		rows, err := tt.db.QueryContext(ctx, `SELECT stop_id, COALESCE(name, ''), COALESCE(lat, 0), COALESCE(lon, 0) FROM stops WHERE stop_id IN (`+schedulePlaceholders(len(part))+`)`, part...)
		if err != nil {
			return out
		}
		for rows.Next() {
			var id string
			var e endStop
			if rows.Scan(&id, &e.name, &e.lat, &e.lon) == nil {
				out[id] = e
			}
		}
		rows.Close()
	}
	return out
}

// fill sorts the departures of a visit by where they end.
func (v *stopVisit) fill(runs []stopRun, ends map[string]endStop) {
	d := v.out
	toward := map[string]string{} // by last stop; "" is the end of the line
	for _, r := range runs {
		name, ok := toward[r.last]
		if !ok {
			name = v.endsBefore(ends[r.last])
			toward[r.last] = name
		}
		if name == "" {
			d.Secs = append(d.Secs, r.sec)
		} else {
			s := d.short(name)
			s.Secs = append(s.Secs, r.sec)
		}
	}
	for _, s := range withShort([]*stopLineDay{d}) {
		slices.Sort(s.Secs)
		s.Secs = slices.Compact(s.Secs)
	}
	slices.SortStableFunc(d.Short, func(a, b *stopLineDay) int { return len(b.Secs) - len(a.Secs) })
	// Today none goes to the end: the place most go to is what the day says.
	if len(d.Secs) == 0 && len(d.Short) > 0 {
		d.Toward, d.Secs, d.Short = d.Short[0].Toward, d.Short[0].Secs, d.Short[1:]
	}
}

// endsBefore names the last stop of a trip that does not go as far as its line.
func (v *stopVisit) endsBefore(e endStop) string {
	end := v.stops[len(v.stops)-1]
	if end == nil || e.name == "" || e.lat == 0 && e.lon == 0 || distM(e.lat, e.lon, end.Lat, end.Lon) < shortRunM {
		return ""
	}
	// By the name its line gives the stop, when it goes through it.
	for _, s := range v.stops {
		if s != nil && distM(e.lat, e.lon, s.Lat, s.Lon) < 150 {
			return s.Name
		}
	}
	return e.name
}
