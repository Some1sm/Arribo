package main

// When a bus followed by GPS gets to the stops ahead of it, and who is told.
//
// The timetable's running times are what the plan allows; the buses' own, of
// the weeks before, are what the road takes (live_speeds.json). From where the
// bus is, the time to a stop is the sum of its sections, each the mean of the
// line's own runs, leaning on the timetable's while there are few of them, and
// all together corrected by how the roads are going now (roadpace.go).
// Tried on 24 December 2026 with what the three days before had taught: see
// docs/ARRIVAL_ERRORS.md.

import (
	"context"
	"maps"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

const (
	usualRunAge     = time.Hour
	usualRunTrust   = 8.0 // runs after which the section's own mean weighs half
	usualRunMinRuns = 3
	gpsClockMaxAge  = 3 * time.Minute
	gpsLoadsPerPoll = 12 // lines prepared per poll: each reads the timetable
	gpsMaxLines     = 600
)

// gpsTripAgencies are the operators whose buses are matched to trips.
var gpsTripAgencies = map[string]bool{
	ambAgencyID: true, movAgencyID: true, sagalesAgencyID: true, rubibusAgencyID: true, tmesaTerrassaAgencyID: true, teisaAgencyID: true,
	movSarbusAgencyID: true, movVallesAgencyID: true, gencatBusAgencyID: true, atmUrbanAgencyID: true,
}

// gpsDelaysCounted are those among them whose delays come from here. Moventis
// and Sagalés publish their own; AMB's count here for a bus on a trip its feed
// gives it.
var gpsDelaysCounted = map[string]bool{
	rubibusAgencyID: true, tmesaTerrassaAgencyID: true, teisaAgencyID: true,
	movSarbusAgencyID: true, movVallesAgencyID: true, gencatBusAgencyID: true, atmUrbanAgencyID: true,
}

// usualRun is how long the sections of a road usually take. Never changed once made.
type usualRun struct {
	at    time.Time
	mean  []float64 // s; 0 for a section with too few runs
	trust []float64
	ratio float64 // of the line: real over scheduled
}

func (u *usualRun) secs(t *plannedTrip, i int) float64 {
	s := float64(t.secs[i] - t.secs[i-1])
	if u == nil {
		return s
	}
	s *= u.ratio
	if u.mean[i] > 0 {
		return u.trust[i]*u.mean[i] + (1-u.trust[i])*s
	}
	return s
}

// usualRunOf adds up the sections the speeds know between a pattern's stops.
func usualRunOf(p *tripPattern, sums map[speedKey]*speedSum, now time.Time) *usualRun {
	type section struct{ from, to string }
	by := map[section]speedSum{}
	real, sched := 0.0, 0.0
	for k, v := range sums {
		if v.SchedSec > 0 {
			real, sched = real+v.RealSec, sched+v.SchedSec
		}
		key := section{usualStop(k.From), usualStop(k.To)}
		s := by[key]
		s.add(*v)
		by[key] = s
	}
	u := &usualRun{at: now, mean: make([]float64, len(p.stops)), trust: make([]float64, len(p.stops)), ratio: 1}
	if sched > 3600 {
		u.ratio = math.Max(0.6, math.Min(1.8, real/sched))
	}
	for i := 1; i < len(p.stops); i++ {
		if s := by[section{usualStop(p.stops[i-1].Name), usualStop(p.stops[i].Name)}]; s.Runs >= usualRunMinRuns {
			n := float64(s.Runs)
			u.mean[i], u.trust[i] = s.RealSec/n, n/(n+usualRunTrust)
		}
	}
	return u
}

// addGpsTrips gives a timetable the delays of the buses GPS shows on its trips,
// for its boards and the planner. It also takes back what AMB says of a trip
// whose bus is by now on a later one.
func (s *rtSnapshot) addGpsTrips(ctx context.Context, tt *rtTimetable, now time.Time) {
	store := gpsTripsLive.Load()
	if store == nil || !gpsTripAgencies[s.AgencyID] {
		return
	}
	clocks := store.clocks.Load()
	on := map[string]*gpsClock{} // vehicle -> the trip it runs
	for key, g := range clocks.byTrip {
		if key.source == s.AgencyID && g.current(now) != nil {
			on[g.vehicle] = g
		}
	}
	if len(on) == 0 {
		return
	}
	delays, vehicles, computed := maps.Clone(s.TripDelays), maps.Clone(s.TripVehicles), maps.Clone(s.ComputedTrips)
	running := maps.Clone(s.TripRunning)
	if delays == nil {
		delays = map[string]int32{}
	}
	if vehicles == nil {
		vehicles = map[string]string{}
	}
	if computed == nil {
		computed = map[string]bool{}
	}
	for id, bus := range vehicles {
		g := on[bus]
		if bus == "" || g == nil || g.agencyID != s.AgencyID || g.trip.dayTrip.id == id || tt == nil {
			continue
		}
		if start, ok := tt.originSec(ctx, id); ok && start < int64(g.trip.secs[0]) {
			delete(delays, id)
			delete(vehicles, id)
		}
		delete(running, id)
	}
	for _, g := range on {
		id := g.trip.dayTrip.id
		delays[id], vehicles[id], computed[id] = g.late, g.vehicle, true
		if running != nil {
			running[id] = true
		}
	}
	s.TripDelays, s.TripVehicles, s.ComputedTrips, s.TripRunning = delays, vehicles, computed, running
	if s.TripsFetchedAt.IsZero() {
		s.TripsFetchedAt, s.TripFeedTimestamp = now, uint64(now.Unix())
	}
	if s.TripUpdates == 0 {
		s.TripUpdates, s.Computed = len(delays), len(delays)
	}
}

// gpsClock is a bus on its trip at one moment. Never changed once published.
type gpsClock struct {
	agencyID, line, vehicle string
	source                  string // whose timetable the trip is in
	trip                    *gpsTrip
	usual                   *usualRun
	along                   float64
	at                      int64
	late                    int32 // s
	pace                    float64
}

// delayMins is what a badge says.
func (g *gpsClock) delayMins() float64 { return math.Round(float64(g.late) / 60) }

// tell adds a bus's delay to its record.
func (g *gpsClock) tell(o *Obj) {
	if g == nil {
		return
	}
	mins := g.delayMins()
	status, badge := busDelayLabel(mins)
	o.Set("delayMins", mins)
	o.Set("delayMinutes", mins)
	o.Set("delayStatus", status)
	o.Set("delayBadgeText", badge)
	o.Set("delaySource", "gps")
}

// arrival is when the bus gets to a stop of its trip; ok is false for one behind it.
func (g *gpsClock) arrival(stop int) (int64, bool) {
	p := g.trip.pat
	if stop < 0 || stop >= len(p.alongM) || p.alongM[stop] < g.along-gpsParams.stationM {
		return 0, false
	}
	total := 0.0
	for i := stop; i > 0; i-- {
		a, b := p.alongM[i-1], p.alongM[i]
		if b <= g.along {
			break
		}
		share := 1.0
		if a < g.along && b > a {
			share = (b - g.along) / (b - a)
		}
		total += share * g.usual.secs(g.trip.plannedTrip, i)
	}
	return g.at + int64(math.Round(atPace(total, g.pace))), true
}

// arrivalAimed is arrival at the stop the timetable has the trip at that moment.
func (g *gpsClock) arrivalAimed(stopID string, aimed int64) (int64, bool) {
	best, gap := -1, int64(120)
	for i, s := range g.trip.pat.stops {
		d := g.trip.ref + int64(g.trip.secs[i]) - aimed
		if d < 0 {
			d = -d
		}
		if d < gap || (d == gap && s.ID == stopID) || (d <= 120 && s.ID == stopID && best >= 0 && g.trip.pat.stops[best].ID != stopID) {
			best, gap = i, d
		}
	}
	if best < 0 {
		return 0, false
	}
	return g.arrival(best)
}

type (
	gpsBusKey  struct{ agencyID, line, vehicle string }
	gpsTripKey struct{ source, trip string }
)

// gpsClocks is every bus on a trip after a poll.
type gpsClocks struct {
	byVehicle map[gpsBusKey]*gpsClock
	byTrip    map[gpsTripKey]*gpsClock
}

type gpsTripStore struct {
	mu     sync.Mutex // guards lines; held while a poll is taken in
	lines  map[gpsLineKey]*gpsLine
	clocks atomic.Pointer[gpsClocks]
	speeds func() *busSpeedStore
	pace   roadPace
	named  sync.Map // agency id -> gpsNamed, as its feed says
}

// gpsNamed are the trips of each vehicle.
type gpsNamed struct {
	at time.Time
	by map[string]map[string]bool
}

const gpsNamedAge = 5 * time.Minute

// nameTrips takes in which trips an operator's feed says its buses run.
func (s *gpsTripStore) nameTrips(agencyID string, vehicles map[string]string, now time.Time) {
	if s == nil || len(vehicles) == 0 {
		return
	}
	by := map[string]map[string]bool{}
	for trip, bus := range vehicles {
		if by[bus] == nil {
			by[bus] = map[string]bool{}
		}
		by[bus][trip] = true
	}
	s.named.Store(agencyID, gpsNamed{now, by})
}

func (s *gpsTripStore) namedTrips(agencyID, vehicle string, now time.Time) map[string]bool {
	if v, ok := s.named.Load(agencyID); ok && now.Sub(v.(gpsNamed).at) < gpsNamedAge {
		return v.(gpsNamed).by[vehicle]
	}
	return nil
}

var gpsTripsLive atomic.Pointer[gpsTripStore]

func newGpsTripStore() *gpsTripStore {
	s := &gpsTripStore{lines: map[gpsLineKey]*gpsLine{}, speeds: busSpeedsLive.Load}
	s.clocks.Store(&gpsClocks{})
	return s
}

func startGpsTrips() (stop func()) {
	s := newGpsTripStore()
	gpsTripsLive.Store(s)
	return func() { gpsTripsLive.CompareAndSwap(s, nil) }
}

// followBuses hands one poll's positions to all who follow them.
func followBuses(ctx context.Context, fixes []busFix) {
	busSpeedsLive.Load().observe(ctx, fixes)
	gpsTripsLive.Load().observe(ctx, fixes, time.Now())
}

func (s *gpsTripStore) observe(ctx context.Context, fixes []busFix, now time.Time) {
	if s == nil || len(fixes) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	loads := 0
	touched := map[string]bool{}
	for _, f := range fixes {
		if !gpsTripAgencies[f.agencyID] || f.vehicle == "" || f.line == "" {
			continue
		}
		touched[f.agencyID] = true
		k := gpsLineKey{f.agencyID, f.line}
		l := s.lines[k]
		if l == nil {
			if len(s.lines) >= gpsMaxLines {
				continue
			}
			l = s.newLine(k)
			s.lines[k] = l
		}
		// A line that has to wait its turn, or could not be read, goes on with the
		// trips it had.
		if wait := l.stale(now); !wait || loads < gpsLoadsPerPoll {
			if wait {
				loads++
			}
			_ = l.prepare(ctx, k, now)
		}
		l.follow(f, s.namedTrips(f.agencyID, f.vehicle, now))
	}
	for k, l := range s.lines {
		if touched[k.agencyID] {
			l.forget(now.Unix())
			if len(l.buses) == 0 && now.Sub(l.at) > gpsTripListAge {
				delete(s.lines, k)
			}
		}
	}
	s.publish(touched, now)
}

func (s *gpsTripStore) newLine(k gpsLineKey) *gpsLine {
	l := &gpsLine{}
	l.passed = func(b *gpsBus, stop int, at float64) {
		t := b.trip
		sched := t.ref + int64(t.secs[stop])
		arrivalsLive.Load().passed(k.agencyID, b.id, t.pat.stops[stop].ID, at)
		if stop > 0 && (gpsDelaysCounted[k.agencyID] || b.named[t.dayTrip.id]) {
			liveDelaysLive.record(k.agencyID, k.line, t.pat.stops[stop].Name, t.dayTrip.id, int32(int64(at)-sched), time.Unix(int64(at), 0))
		}
		if stop > 0 && b.road.dep[stop-1] > 0 {
			usual := s.usualRun(k, l, t.pat, time.Unix(int64(at), 0)).secs(t.plannedTrip, stop)
			s.pace.note(k.agencyID, at, at-b.road.dep[stop-1], usual)
			if l.source != k {
				s.noteRun(l.source, b, stop, at)
			}
		}
	}
	return l
}

// noteRun keeps the time a section took under the line of the timetable, whose
// stops the operator's own line does not name.
func (s *gpsTripStore) noteRun(source gpsLineKey, b *gpsBus, stop int, at float64) {
	t, left := b.trip, b.road.dep[stop-1]
	if b.road.jumped[stop-1] != b.road.jumped[stop] {
		return
	}
	p := t.pat
	sum, ok := speedRun(p.alongM[stop]-p.alongM[stop-1], float64(t.secs[stop]-t.secs[stop-1]), at-left, gpsParams.maxMps)
	if !ok {
		return
	}
	key := speedKey{source.agencyID, source.line, p.stops[stop-1].Name, p.stops[stop].Name, time.Unix(int64(at), 0).In(madrid).Format("2006-01-02"), t.dir}
	if v := s.speeds(); v != nil {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.addLocked(map[speedKey]*speedSum{key: &sum})
	}
}

func (s *gpsTripStore) publish(touched map[string]bool, now time.Time) {
	out := &gpsClocks{map[gpsBusKey]*gpsClock{}, map[gpsTripKey]*gpsClock{}}
	var moved []*gpsClock
	for k, l := range s.lines {
		for _, b := range l.buses {
			if b.trip == nil || now.Unix()-b.seen > int64(gpsClockMaxAge/time.Second) || !b.road.placed {
				continue
			}
			g := &gpsClock{agencyID: k.agencyID, line: k.line, vehicle: b.id, source: l.source.agencyID, trip: b.trip,
				usual: s.usualRun(k, l, b.trip.pat, now), along: b.road.along, at: b.road.t, late: int32(b.trip.late(b.road.along, b.road.t)), pace: s.pace.of(k.agencyID, float64(now.Unix()))}
			out.byVehicle[gpsBusKey{k.agencyID, k.line, b.id}] = g
			out.byTrip[gpsTripKey{l.source.agencyID, b.trip.dayTrip.id}] = g
			if touched[k.agencyID] {
				moved = append(moved, g)
			}
		}
	}
	s.clocks.Store(out)
	noteClocks(moved, now)
}

func (s *gpsTripStore) usualRun(k gpsLineKey, l *gpsLine, p *tripPattern, now time.Time) *usualRun {
	if u := l.usual[p]; u != nil && now.Sub(u.at) < usualRunAge {
		return u
	}
	since := now.AddDate(0, 0, -7*(busSpeedWeeks-1))
	sums, _ := s.speeds().sections(k.agencyID, k.line, since)
	if l.source != k {
		more, _ := s.speeds().sections(l.source.agencyID, l.source.line, since)
		for key, v := range more {
			sums[key] = v
		}
	}
	if l.usual == nil {
		l.usual = map[*tripPattern]*usualRun{}
	}
	for q := range l.usual { // roads no longer driven
		if now.Sub(l.usual[q].at) > gpsTripListAge {
			delete(l.usual, q)
		}
	}
	u := usualRunOf(p, sums, now)
	l.usual[p] = u
	return u
}

// current is g while its reading is fresh.
func (g *gpsClock) current(now time.Time) *gpsClock {
	if g == nil || now.Unix()-g.at > int64(gpsClockMaxAge/time.Second) {
		return nil
	}
	return g
}

// bus is the trip a vehicle is on, nil when that is not known.
func (s *gpsTripStore) bus(agencyID, line, vehicle string, now time.Time) *gpsClock {
	if s == nil {
		return nil
	}
	return s.clocks.Load().byVehicle[gpsBusKey{agencyID, line, vehicle}].current(now)
}

// onTrip is the bus on a trip of a timetable, nil when none is known to be.
func (s *gpsTripStore) onTrip(source, trip string, now time.Time) *gpsClock {
	if s == nil {
		return nil
	}
	return s.clocks.Load().byTrip[gpsTripKey{source, trip}].current(now)
}
