package main

// The timetables of all operators, packed for the planner. A year of Catalonia's
// buses and trains is 4.5 million calls, but the trips of a line repeat: they call
// at the same stops (a pattern) with the same times between them (a profile), and
// only the time they start and the days they run differ. Kept that way they fit in
// a few megabytes, and a search reads no database.

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"arribo/internal/sqlitec"
)

// netTimetable is one operator's.
type netTimetable struct {
	agency   string
	tt       *rtTimetable // where the names of trips are read
	stops    *railStops   // a stop's number is its place in stops.all
	routes   []netRoute
	patterns []netPattern
	calls    []uint16 // the stops of each pattern, one after the other
	quick    []uint16 // the least seconds from each to the next
	profiles []netProfile
	times    []uint16
	trips    []netTrip // by pattern, then by start
	services map[string]int32
	guesses  bool // some times are not published
	city     bool // Mataró's (journeycity.go): no database

	// The patterns that call at each stop: at[atFrom[s]:atFrom[s+1]].
	at      []netCall
	atFrom  []int32
	changes map[uint16][]fileChange // what the file says of changing (journeychange.go)
	byRow   []int32                 // place in trips of each row of the table

	stopSteps, tripSteps []stepFree // stepfree.go; no trips when the file says nothing of any

	mu       sync.Mutex
	memos    map[int32]*rideMemo
	ways     map[[2]uint16][][2]float64 // between two stops (journeypath.go)
	filler   *pathFiller                // that they are taken from
	fillerOf *rtCatalogOp
	ids      map[int32]map[int32]string
	liveFrom *rtSnapshot
	live     *netLive
}

type netRoute struct {
	line string // as the catalog names it
	kind int16  // GTFS route_type
}

type netPattern struct {
	route     int32
	call      int32 // of its first stop, in calls
	trip, end int32 // its trips
	n         int16
	dir       int8
}

// netProfile is where the seconds from the start at which each stop is left, and
// reached, are in times. Mostly they are the same.
type netProfile struct{ left, reached int32 }

type netTrip struct {
	start   int32 // seconds of the service day
	profile int32
	service int32
	row     int32 // of the trips table
}

type netCall struct {
	pattern int32
	pos     int16
}

// netNever is a stop without a time, in times.
const netNever = math.MaxUint16

func (n *netTimetable) stopsOf(p *netPattern) []uint16 { return n.calls[p.call : p.call+int32(p.n)] }

// packTimetable reads a whole timetable.
func packTimetable(ctx context.Context, agency string, tt *rtTimetable) (*netTimetable, error) {
	stops, err := railStopsOf(ctx, agency, tt)
	if err != nil {
		return nil, err
	}
	if len(stops.all) >= math.MaxUint16 {
		return nil, errors.New("more stops than a pattern can name")
	}
	p := netPacker{n: &netTimetable{agency: agency, tt: tt, stops: stops, services: map[string]int32{}},
		routes: map[string]int32{}, patterns: map[string]int32{}, profiles: map[string]int32{}}
	if err := p.readTrips(ctx); err != nil {
		return nil, err
	}
	var cur packedTrip
	id := []byte{}
	err = eachRow(ctx, tt.db, `SELECT trip_id, stop_id, arrival_sec, departure_sec FROM stop_times ORDER BY trip_id, stop_sequence`, nil, func(w *sqlitec.Row) bool {
		if t := w.Bytes(0); string(t) != string(id) {
			p.add(string(id), &cur)
			id = append(id[:0], t...)
			cur.stops, cur.left, cur.reached = cur.stops[:0], cur.left[:0], cur.reached[:0]
		}
		stop, ok := stops.byID[string(w.Bytes(1))]
		if !ok {
			return true
		}
		left, reached := int64(-1), int64(-1)
		if !w.Null(2) {
			reached = w.Int(2)
		}
		if !w.Null(3) {
			left = w.Int(3)
		}
		if left < 0 {
			left = reached
		}
		if reached < 0 {
			reached = left
		}
		cur.stops, cur.left, cur.reached = append(cur.stops, uint16(stop)), append(cur.left, left), append(cur.reached, reached)
		return true
	})
	if err != nil {
		return nil, err
	}
	p.add(string(id), &cur)
	n := p.finish()
	if err := n.readAccess(ctx); err != nil {
		return nil, err
	}
	return n, n.readChanges(ctx)
}

type netPacker struct {
	n                          *netTimetable
	routes, patterns, profiles map[string]int32
	info                       map[string]packedTripInfo
	of                         []int32 // the pattern of each trip
	key                        []byte
}

type packedTripInfo struct {
	route, service, row int32
	dir                 int8
}

type packedTrip struct {
	stops         []uint16
	left, reached []int64 // -1: not published
}

func (p *netPacker) readTrips(ctx context.Context) error {
	p.info = map[string]packedTripInfo{}
	texts := textsOnce{}
	return eachRow(ctx, p.n.tt.db, `SELECT t.rowid, t.trip_id, t.service_id, COALESCE(t.direction_id, -1), COALESCE(NULLIF(r.short_name, ''), r.route_id), COALESCE(r.route_type, 3)
	  FROM trips t JOIN routes r ON r.route_id = t.route_id`, nil, func(w *sqlitec.Row) bool {
		line, kind := w.Bytes(4), w.Int(5)
		p.key = append(binary.AppendVarint(p.key[:0], kind), line...)
		route, ok := p.routes[string(p.key)]
		if !ok {
			route = int32(len(p.n.routes))
			p.routes[string(p.key)] = route
			p.n.routes = append(p.n.routes, netRoute{line: string(line), kind: int16(kind)})
		}
		service, ok := p.n.services[string(w.Bytes(2))]
		if !ok {
			service = int32(len(p.n.services))
			p.n.services[texts.of(w.Text(2))] = service
		}
		p.info[strings.Clone(w.Text(1))] = packedTripInfo{route: route, service: service, row: int32(w.Int(0)), dir: int8(max(-1, min(w.Int(3), 100)))}
		return true
	})
}

func (p *netPacker) add(id string, t *packedTrip) {
	info, ok := p.info[id]
	if !ok || len(t.stops) < 2 {
		return
	}
	p.n.fillTimes(t)
	start := t.left[0]
	if start < 0 {
		return
	}
	offset := func(at int64) uint16 {
		if at < 0 || at-start >= netNever {
			return netNever
		}
		return uint16(max(0, at-start))
	}
	p.key = append(binary.AppendVarint(p.key[:0], int64(info.route)), byte(info.dir))
	for _, s := range t.stops {
		p.key = binary.LittleEndian.AppendUint16(p.key, s)
	}
	pattern, ok := p.patterns[string(p.key)]
	if !ok {
		pattern = int32(len(p.n.patterns))
		p.patterns[string(p.key)] = pattern
		p.n.patterns = append(p.n.patterns, netPattern{route: info.route, call: int32(len(p.n.calls)), n: int16(len(t.stops)), dir: info.dir})
		p.n.calls = append(p.n.calls, t.stops...)
	}
	waits := false
	for i := range t.left {
		waits = waits || t.left[i] != t.reached[i]
	}
	p.key = p.key[:0]
	for _, at := range t.left {
		p.key = binary.LittleEndian.AppendUint16(p.key, offset(at))
	}
	if waits {
		for _, at := range t.reached {
			p.key = binary.LittleEndian.AppendUint16(p.key, offset(at))
		}
	}
	profile, ok := p.profiles[string(p.key)]
	if !ok {
		profile = int32(len(p.n.profiles))
		p.profiles[string(p.key)] = profile
		at := netProfile{left: int32(len(p.n.times)), reached: int32(len(p.n.times))}
		if waits {
			at.reached += int32(len(t.left))
		}
		p.n.profiles = append(p.n.profiles, at)
		for i := 0; i < len(p.key); i += 2 {
			p.n.times = append(p.n.times, binary.LittleEndian.Uint16(p.key[i:]))
		}
	}
	p.n.trips = append(p.n.trips, netTrip{start: int32(start), profile: profile, service: info.service, row: info.row})
	p.of = append(p.of, pattern)
}

// fillTimes works out the times an operator does not publish (TMB gives those of
// each bus line's main stops) from the distance between the ones it does.
func (n *netTimetable) fillTimes(t *packedTrip) {
	last := -1
	for i := range t.left {
		if t.left[i] < 0 {
			continue
		}
		if last >= 0 && i > last+1 {
			gone := make([]float64, i-last+1)
			for j := last + 1; j <= i; j++ {
				a, b := &n.stops.all[t.stops[j-1]], &n.stops.all[t.stops[j]]
				gone[j-last] = gone[j-last-1] + distM(a.lat, a.lon, b.lat, b.lon)
			}
			from, span, all := t.left[last], float64(t.reached[i]-t.left[last]), gone[i-last]
			for j := last + 1; j < i; j++ {
				part := float64(j-last) / float64(i-last)
				if all > 0 {
					part = gone[j-last] / all
				}
				t.left[j] = from + int64(math.Round(span*part))
				t.reached[j] = t.left[j]
				n.guesses = true
			}
		}
		last = i
	}
}

// finish puts the trips in order and notes who calls at each stop.
func (p *netPacker) finish() *netTimetable {
	n := p.n
	order := make([]int32, len(n.trips))
	for i := range order {
		order[i] = int32(i)
	}
	slices.SortFunc(order, func(a, b int32) int {
		if c := p.of[a] - p.of[b]; c != 0 {
			return int(c)
		}
		if c := n.trips[a].start - n.trips[b].start; c != 0 {
			return int(c)
		}
		return int(n.trips[a].row - n.trips[b].row)
	})
	trips := make([]netTrip, len(order))
	for i, t := range order {
		trips[i] = n.trips[t]
		pattern := &n.patterns[p.of[t]]
		if pattern.end == 0 {
			pattern.trip = int32(i)
		}
		pattern.end = int32(i) + 1
	}
	n.trips, n.calls, n.times = trips, slices.Clone(n.calls), slices.Clone(n.times)
	n.patterns, n.profiles = slices.Clone(n.patterns), slices.Clone(n.profiles)
	last := int32(0)
	for i := range n.trips {
		last = max(last, n.trips[i].row)
	}
	n.quickest()
	n.byRow = make([]int32, last+1)
	for i := range n.byRow {
		n.byRow[i] = -1
	}
	for i := range n.trips {
		n.byRow[n.trips[i].row] = int32(i)
	}
	n.atFrom = make([]int32, len(n.stops.all)+1)
	for _, s := range n.calls {
		n.atFrom[s+1]++
	}
	for i := 1; i < len(n.atFrom); i++ {
		n.atFrom[i] += n.atFrom[i-1]
	}
	n.at = make([]netCall, len(n.calls))
	next := slices.Clone(n.atFrom)
	for i := range n.patterns {
		for pos, s := range n.stopsOf(&n.patterns[i]) {
			n.at[next[s]] = netCall{int32(i), int16(pos)}
			next[s]++
		}
	}
	return n
}

// ---- days ----

// netDay is what runs on one service day.
type netDay struct {
	date  string
	start int64 // unix time its seconds count from
	lanes []netLane
	from  []int32      // lanes of pattern p: lanes[from[p]:from[p+1]]
	marks []legHoliday // of each route: why its times are not certain that day
}

// netLane are trips of one pattern of which none overtakes another.
type netLane struct {
	trips []int32
	last  int32 // the second the last one arrives
}

func (n *netTimetable) left(trip int32, pos int) int32 {
	t := &n.trips[trip]
	at := n.times[n.profiles[t.profile].left+int32(pos)]
	if at == netNever {
		return -1
	}
	return t.start + int32(at)
}

func (n *netTimetable) reached(trip int32, pos int) int32 {
	t := &n.trips[trip]
	at := n.times[n.profiles[t.profile].reached+int32(pos)]
	if at == netNever {
		return -1
	}
	return t.start + int32(at)
}

const (
	netActiveSQL = `SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND %s = 1
	    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
	    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2`
	netWeekdaySQL = `SELECT service_id FROM calendar WHERE %s = 1`
)

// on works out a day. A day the timetable lacks is another one's, and says so; one
// long over has nothing.
func (n *netTimetable) on(ctx context.Context, day time.Time) (*netDay, error) {
	if n.city {
		return n.onCity(day), nil
	}
	date := gtfsDay(day)
	ref, err := gtfsServiceDayRef(date)
	if err != nil {
		return nil, err
	}
	d := &netDay{date: date, start: ref.Unix(), marks: make([]legHoliday, len(n.routes))}
	active := func(sql, column string, args ...any) ([]bool, error) {
		active := make([]bool, len(n.services))
		return active, eachRow(ctx, n.tt.db, strings.Replace(sql, "%s", column, 1), args, func(w *sqlitec.Row) bool {
			if s, ok := n.services[string(w.Bytes(0))]; ok {
				active[s] = true
			}
			return true
		})
	}
	today, err := active(netActiveSQL, gtfsWeekdayColumn[day.Weekday()], date)
	if err != nil {
		return nil, err
	}
	n.fill(d, [][]bool{today}, nil)
	if len(d.lanes) > 0 {
		holiday := n.tt.holidayOn(ctx, day)
		for i := range n.routes {
			d.marks[i] = legHolidayOf(holiday.kind(n.routes[i].line))
		}
		return d, nil
	}
	h := n.tt.feedHorizon(ctx)
	_, status := classifyGtfsFeedHorizon(h.scheduleEndDate(), day, gtfsExpiringSoonDays)
	ended := status == "expired"
	if !ended && n.tt.hasDay(ctx, day) {
		return d, nil
	}
	var weekday *netDay
	if h.CalendarEndDate != "" && ended {
		column, err := active(netWeekdaySQL, standInColumn(day))
		if err != nil {
			return nil, err
		}
		n.fill(d, [][]bool{column}, nil)
		w := *d
		weekday = &w
	}
	// Each line of the nearest of those days that has it.
	var days [][]bool
	for _, other := range nearestMatchingCalendarDates(n.tt.activeCalendarDates(ctx), day, ordinaryDay(day), ended, railPlanCalDateFallbackCandidates) {
		that, err := active(netActiveSQL, gtfsDateColumn(other), other)
		if err != nil {
			return nil, err
		}
		days = append(days, that)
	}
	d.lanes = nil
	n.fill(d, days, n.firstDays(days))
	// A file can have a few lines by weekday and all the others by date.
	if weekday != nil && len(weekday.lanes) >= len(d.lanes) {
		d = weekday
	}
	for i := range d.marks {
		d.marks[i] = standInRide(ended)
	}
	return d, nil
}

// firstDays is, of each line, the first of those days with a trip of it.
func (n *netTimetable) firstDays(days [][]bool) []uint8 {
	of := make([]uint8, len(n.routes))
	for k, active := range slices.Backward(days) {
		for i := range n.patterns {
			p := &n.patterns[i]
			if slices.ContainsFunc(n.trips[p.trip:p.end], func(t netTrip) bool { return active[t.service] }) {
				of[p.route] = uint8(k)
			}
		}
	}
	return of
}

// fill puts in lanes the trips of the services active on a day: the first of the
// days, or the one each line has in of.
func (n *netTimetable) fill(d *netDay, days [][]bool, of []uint8) {
	d.from = make([]int32, len(n.patterns)+1)
	if len(days) == 0 {
		return
	}
	runs := 0
	for i := range n.patterns {
		p, active := &n.patterns[i], days[0]
		if of != nil {
			active = days[of[p.route]]
		}
		for t := p.trip; t < p.end; t++ {
			if active[n.trips[t].service] {
				runs++
			}
		}
	}
	all := make([]int32, 0, runs)
	// Of the lanes of a pattern but the first: trips that overtake are few.
	var more [][]int32
	for i := range n.patterns {
		p, active := &n.patterns[i], days[0]
		if of != nil {
			active = days[of[p.route]]
		}
		d.from[i] = int32(len(d.lanes))
		first := len(all)
		more = more[:0]
	trips:
		for t := p.trip; t < p.end; t++ {
			if !active[n.trips[t].service] {
				continue
			}
			if len(all) == first || n.follows(p, all[len(all)-1], t) {
				all = append(all, t)
				continue
			}
			for j := range more {
				if n.follows(p, more[j][len(more[j])-1], t) {
					more[j] = append(more[j], t)
					continue trips
				}
			}
			more = append(more, []int32{t})
		}
		if len(all) > first {
			d.lanes = append(d.lanes, n.lane(p, all[first:len(all):len(all)]))
		}
		for _, l := range more {
			d.lanes = append(d.lanes, n.lane(p, l))
		}
	}
	d.from[len(n.patterns)] = int32(len(d.lanes))
}

func (n *netTimetable) lane(p *netPattern, trips []int32) netLane {
	l := netLane{trips: trips}
	for _, t := range trips {
		l.last = max(l.last, n.reached(t, int(p.n)-1), n.left(t, 0))
	}
	return l
}

// follows is whether trip b is nowhere before a.
func (n *netTimetable) follows(p *netPattern, a, b int32) bool {
	if n.trips[a].profile == n.trips[b].profile {
		return true // and starts no sooner
	}
	for i := range int(p.n) {
		if n.left(b, i) < n.left(a, i) || n.reached(b, i) < n.reached(a, i) {
			return false
		}
	}
	return true
}
