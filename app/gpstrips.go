package main

// Which trip of the timetable a bus is running, for the feeds that only say
// where the bus is: AMB's vehicles, Rubíbus, HIFE. Each bus is followed along
// the road of every trip its line has about now (as in busspeeds.go). Once it
// has driven some way along one of them, its place there and the clock give
// how late it would be on each trip of that road, and the trip is the one that
// fits clearly better than any other. Where two fit about as well there is no
// trip and no delay: a bus 8 minutes late on a line of every 10 looks the same
// as the next one 2 minutes early. A trip once found is kept to its end, so a
// bus that set out on time and loses 9 minutes on the way still has its own.

import (
	"context"
	"math"
	"slices"
	"sort"
	"strconv"
	"time"
)

const (
	gpsTripMoveM     = 300.0 // driven along a trip's road before it counts
	gpsTripLeftM     = 150.0 // beyond the first stop the bus has set out
	gpsTripEarly     = 6 * 60
	gpsTripLate      = 45 * 60
	gpsTripKeepLate  = 90 * 60
	gpsTripEarlyCost = 2.5     // a bus before its time is this much rarer than one after it
	gpsTripClearSec  = 2 * 60  // the second best trip fits worse by twice the best and this
	gpsTripAhead     = 15 * 60 // trips that start this soon are looked at
	gpsTripForget    = 20 * 60 // s unseen
	gpsTripListAge   = 6 * time.Hour
	gpsTripMaxBuses  = 3000
	gpsTripStillSec  = 20 * 60 // standing this long it is not on the trip any more
	gpsTripLapSec    = 10 * 60 // lost by a bus out of sight: it has begun another trip
	gpsTripRetry     = 5 * time.Minute
	gpsTripStartOff  = 5 * 60 // the operator's timetable and the Generalitat's
)

// gpsParams follow a bus along the road of one trip.
var gpsParams = speedParams{stationM: 40, offLineM: 60, maxPause: 600, maxMps: 33, loose: true}

// dayTrip is a trip of a line on a service day.
type dayTrip struct {
	id         string
	ref        int64 // the day's reference time
	start, end int32
}

type gpsLineKey struct{ agencyID, line string }

// gpsLine is a line with buses in sight.
type gpsLine struct {
	source gpsLineKey // where its timetable is
	trips  []dayTrip  // of yesterday and today, by start
	day    string
	at     time.Time
	book   tripBook
	active []*gpsTrip
	asOf   int64
	buses  map[string]*gpsBus
	passed func(b *gpsBus, stop int, at float64) // a bus on a trip left a stop
	usual  map[*tripPattern]*usualRun
	roads  map[*tripPattern]speedTrip // as gpsRoad gives them
}

type gpsTrip struct {
	dayTrip
	*plannedTrip
}

// gpsBus is a bus being followed.
type gpsBus struct {
	id    string
	roads map[*tripPattern]*gpsRoad
	seen  int64
	trip  *gpsTrip
	road  *gpsRoad        // its trip's
	was   gpsPlace        // there, at the last reading
	named map[string]bool // trips the operator says it runs, now or next
	start int32           // when the operator says its trip starts
}

type gpsRoad struct {
	speedTrip
	from  float64 // where it was first placed
	since int64
	moved int64 // last time it got on
}

// gpsPlace is how a bus stood on its trip.
type gpsPlace struct {
	along, late float64
	since       int64 // the road's: later once it has been placed again
}

// secAt is the scheduled second at a point of the trip's road.
func (t *plannedTrip) secAt(along float64) float64 {
	at, n := t.pat.alongM, len(t.secs)
	i := sort.SearchFloat64s(at, along)
	switch {
	case i == 0:
		return float64(t.secs[0])
	case i >= n:
		return float64(t.secs[n-1])
	}
	a, b := at[i-1], at[i]
	if b <= a {
		return float64(t.secs[i])
	}
	return float64(t.secs[i-1]) + (along-a)/(b-a)*float64(t.secs[i]-t.secs[i-1])
}

// lineTripsOn lists a line's trips of a service day.
func (t *rtTimetable) lineTripsOn(ctx context.Context, code string, day time.Time) ([]dayTrip, error) {
	date := day.Format("20060102")
	ref, err := gtfsServiceDayRef(date)
	if err != nil {
		return nil, err
	}
	rows, err := t.db.QueryContext(ctx, `WITH active(service_id) AS (
	    SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND `+gtfsDateColumn(date)+` = 1
	    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
	    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2)
	  SELECT tr.trip_id,
	      (SELECT COALESCE(departure_sec, arrival_sec) FROM stop_times WHERE trip_id = tr.trip_id ORDER BY stop_sequence LIMIT 1),
	      (SELECT COALESCE(arrival_sec, departure_sec) FROM stop_times WHERE trip_id = tr.trip_id ORDER BY stop_sequence DESC LIMIT 1)
	    FROM trips tr JOIN routes r ON r.route_id = tr.route_id
	   WHERE (COALESCE(NULLIF(r.short_name, ''), r.route_id) = ?2 OR r.route_id = ?2) AND tr.service_id IN (SELECT service_id FROM active)`, date, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dayTrip
	for rows.Next() {
		var id string
		var a, b *int64
		if err := rows.Scan(&id, &a, &b); err != nil {
			return nil, err
		}
		if a != nil && b != nil && *b > *a {
			out = append(out, dayTrip{id, ref.Unix(), int32(*a), int32(*b)})
		}
	}
	return out, rows.Err()
}

// gpsTimetableLine is where the timetable of a line is.
func gpsTimetableLine(k gpsLineKey) (gpsLineKey, bool) {
	switch k.agencyID {
	case movAgencyID, sagalesAgencyID, movVallesAgencyID:
		op := catalogOp(k.agencyID)
		if op == nil || op.Profiles[k.line] == nil {
			return k, false
		}
		code, _, ok := findGencatBusScheduleMatch(k.agencyID, k.line, op.Profiles[k.line])
		return gpsLineKey{gencatBusAgencyID, code}, ok
	}
	return k, true
}

// gpsTimetableOf is the operator whose trips an operator's boards list.
func gpsTimetableOf(agencyID string) string {
	switch agencyID {
	case movAgencyID, sagalesAgencyID, movVallesAgencyID, movLleidaAgencyID:
		return gencatBusAgencyID
	}
	return agencyID
}

// stale tells that the day's trips are to be read again.
func (l *gpsLine) stale(now time.Time) bool {
	return l.day != now.In(madrid).Format("20060102") || now.Sub(l.at) > gpsTripListAge
}

// prepare reads what the line does today and keeps the trips on the road now.
func (l *gpsLine) prepare(ctx context.Context, k gpsLineKey, now time.Time) error {
	if l.stale(now) {
		// Until all of it has been read, it is tried again soon: after a start the
		// timetables may not be there yet.
		l.day, l.at = now.In(madrid).Format("20060102"), now.Add(gpsTripRetry-gpsTripListAge)
		source, ok := gpsTimetableLine(k)
		if !ok {
			l.trips, l.active = nil, nil
			return nil
		}
		l.source = source
		tt, err := sharedRailTT.get(l.source.agencyID)
		if err != nil {
			return err
		}
		var all []dayTrip
		noon := time.Date(now.In(madrid).Year(), now.In(madrid).Month(), now.In(madrid).Day(), 12, 0, 0, 0, madrid)
		for _, d := range []time.Time{noon.AddDate(0, 0, -1), noon} {
			if tt.holidayOn(ctx, d).kind(l.source.line) != "" {
				continue // nobody knows what runs
			}
			trips, err := tt.lineTripsOn(ctx, l.source.line, d)
			if err != nil {
				return err
			}
			all = append(all, trips...)
		}
		l.trips, l.at, l.asOf = all, now, 0
	}
	if now.Unix()-l.asOf < 60 || len(l.trips) == 0 {
		return nil
	}
	l.asOf = now.Unix()
	tt, err := sharedRailTT.get(l.source.agencyID)
	if err != nil {
		return err
	}
	l.book.use(tt)
	was := map[string]*gpsTrip{}
	for _, a := range l.active {
		was[a.dayTrip.id] = a
	}
	l.active = l.active[:0:0]
	used := map[string]bool{}
	for _, d := range l.trips {
		if s := now.Unix() - d.ref; s < int64(d.start)-gpsTripAhead || s > int64(d.end)+gpsTripLate {
			continue
		}
		used[d.id] = true
		p, err := l.book.trip(ctx, d.id)
		if err != nil {
			return err
		}
		if p == nil {
			continue
		}
		a := was[d.id]
		if a == nil || a.plannedTrip != p || a.ref != d.ref {
			a = &gpsTrip{d, p}
		}
		l.active = append(l.active, a)
	}
	l.book.keep(used)
	for p := range l.roads {
		if !slices.ContainsFunc(l.active, func(a *gpsTrip) bool { return a.pat == p }) {
			delete(l.roads, p)
		}
	}
	return nil
}

// gpsRoad is the road of a pattern as speeds.go wants it, its points and stops
// shared by all the buses on it.
func (l *gpsLine) gpsRoad(p *tripPattern) *gpsRoad {
	t, ok := l.roads[p]
	if !ok {
		t = speedTrip{stops: make([]speedStop, len(p.stops)), coords: make([]LatLon, len(p.path)), cum: p.cum}
		for i, s := range p.stops {
			t.stops[i] = speedStop{id: s.ID, name: s.Name, along: p.alongM[i], noSched: true}
		}
		for i, q := range p.path {
			t.coords[i] = LatLon{q[0], q[1]}
		}
		if l.roads == nil {
			l.roads = map[*tripPattern]speedTrip{}
		}
		l.roads[p] = t
	}
	r := &gpsRoad{speedTrip: t}
	r.reset()
	return r
}

// follow takes in where a bus is and says whether it is on a trip.
func (l *gpsLine) follow(f busFix, named map[string]bool) *gpsBus {
	if l.buses == nil {
		l.buses = map[string]*gpsBus{}
	}
	b := l.buses[f.vehicle]
	if b == nil {
		if len(l.buses) >= gpsTripMaxBuses {
			return nil
		}
		b = &gpsBus{id: f.vehicle, roads: map[*tripPattern]*gpsRoad{}}
		l.buses[f.vehicle] = b
	}
	b.named, b.start = named, f.start
	if f.at <= b.seen {
		return b
	}
	b.seen = f.at
	here := LatLon{f.lat, f.lon}
	pats := map[*tripPattern]bool{}
	for _, a := range l.active {
		pats[a.pat] = true
	}
	if b.trip != nil {
		pats[b.trip.pat] = true
	}
	k := &speedTracker{speedParams: gpsParams, passed: func(tr *speedTrip, stop int, at float64) {
		if b.trip != nil && &b.road.speedTrip == tr && l.passed != nil {
			l.passed(b, stop, at)
		}
	}}
	sink := map[speedKey]*speedSum{}
	for p := range b.roads {
		if !pats[p] {
			delete(b.roads, p)
		}
	}
	for p := range pats {
		r := b.roads[p]
		if r == nil {
			r = l.gpsRoad(p)
			b.roads[p] = r
		}
		x0, t0, placed := r.along, r.t, r.placed
		if placed && f.at-t0 > speedForgetSec {
			r.placed = false
		}
		k.advance(&r.speedTrip, here, f.at, sink)
		clear(sink)
		switch {
		case r.t != f.at: // off this road
			if placed && f.at-t0 > 300 {
				r.placed = false
			}
		case !placed || r.along < x0-gpsParams.stationM-1 || r.along > x0+float64(f.at-t0)*gpsParams.maxMps+gpsParams.stationM:
			r.from, r.since, r.moved = r.along, f.at, f.at
		case r.along > x0+15:
			r.moved = f.at
		}
	}
	l.assign(b, f.at)
	return b
}

func gpsTripCost(late float64) float64 {
	if late < 0 {
		return -late * gpsTripEarlyCost
	}
	return late
}

// mayRun tells whether the operator's word of the trips a bus runs, where there
// is one, allows a trip. AMB's feed names the one it is on and the next.
func (b *gpsBus) mayRun(a *gpsTrip) bool {
	return b.startsAs(a) && (len(b.named) == 0 || b.named[a.dayTrip.id])
}

// startsAs tells whether a trip starts when the operator says the bus's does.
func (b *gpsBus) startsAs(a *gpsTrip) bool {
	if b.start == 0 {
		return true
	}
	off := ((a.dayTrip.start-b.start)%86400 + 86400) % 86400
	return min(off, 86400-off) <= gpsTripStartOff
}

// sagalesTripStart reads the start of a trip off Sagalés' number for it, which
// ends in it: 05550010620 leaves at 06:20.
func sagalesTripStart(id string) int32 {
	if len(id) != 11 {
		return 0
	}
	n, err := strconv.Atoi(id[7:])
	if err != nil || n <= 0 || n/100 > 29 || n%100 > 59 {
		return 0
	}
	return int32(n/100*3600 + n%100*60)
}

// late is how many seconds behind the trip a bus at that point of its road is.
func (a *gpsTrip) late(along float64, now int64) float64 {
	return float64(now) - float64(a.ref) - a.secAt(along)
}

func (l *gpsLine) assign(b *gpsBus, now int64) {
	if b.trip != nil {
		r, end := b.roads[b.trip.pat], b.trip.pat.alongM[len(b.trip.pat.alongM)-1]
		late := b.trip.late(r.along, now)
		if r.placed && r == b.road && now-r.moved <= gpsTripStillSec && r.along < end-gpsParams.stationM && late > -gpsTripEarly && late < gpsTripKeepLate && b.startsAs(b.trip) &&
			!b.was.anotherLap(r, late) {
			b.was = gpsPlace{r.along, late, r.since}
			return
		}
		b.trip, b.road = nil, nil
	}
	var best, second *gpsTrip
	c1, c2 := math.Inf(1), math.Inf(1)
	for _, a := range l.active {
		r := b.roads[a.pat]
		if r == nil || !r.placed || r.t != now || r.along-r.from < gpsTripMoveM || r.along < a.pat.alongM[0]+gpsTripLeftM || now-r.moved > 300 ||
			r.along >= a.pat.alongM[len(a.pat.alongM)-1]-gpsParams.stationM {
			continue
		}
		late := a.late(r.along, now)
		if late < -gpsTripEarly*2 || late > gpsTripLate || !b.mayRun(a) {
			continue
		}
		switch c := gpsTripCost(late); {
		case c < c1:
			best, second, c1, c2 = a, best, c, c1
		case c < c2:
			second, c2 = a, c
		}
	}
	if best == nil || c1 > gpsTripCost(-gpsTripEarly) && best.late(b.roads[best.pat].along, now) < 0 {
		return
	}
	if second != nil && c2 < 2*c1+gpsTripClearSec {
		return
	}
	for _, o := range l.buses {
		if o != b && o.trip != nil && o.trip.dayTrip.id == best.dayTrip.id && now-o.seen < gpsTripForget {
			return // another bus runs it
		}
	}
	b.trip, b.road = best, b.roads[best.pat]
	b.was = gpsPlace{b.road.along, best.late(b.road.along, now), b.road.since}
}

// anotherLap tells that a bus placed again on its road is on a later trip: it is
// back where it had been, or later by much more than it was.
func (w gpsPlace) anotherLap(r *gpsRoad, late float64) bool {
	return r.since != w.since && (r.along < w.along-gpsTripMoveM || late > w.late+gpsTripLapSec)
}

func (l *gpsLine) forget(now int64) {
	for id, b := range l.buses {
		if now-b.seen > gpsTripForget {
			delete(l.buses, id)
		}
	}
}
