package main

// Real speeds between stations, from the trains' GPS.
//
// Every poll places each train of an operator that publishes positions
// (Rodalies, FGC) along the shape of its trip and notes when it reached and
// when it left each station. Two consecutive stations give one run of that
// section: how long it really took against what the timetable allows. Runs
// are added up per operator, line, direction, section and Madrid day in
// speed_sections, so a day costs a few hundred rows whatever the traffic.
//
// Positions come every 20 to 60 seconds (FGC: see fgcMaxPause), so one arrival or departure is only
// known to lie between two readings; the middle of the two is used, which is
// not biased over many trains. A section is dropped when a pause between
// readings hides one of its ends.
//
// Mataró's buses need no such tracking: their stop visits already hold the
// readings, and busSpeedSections works the sections out when asked. The buses
// and trams of the other operators are followed in busspeeds.go.

import (
	"context"
	"log"
	"math"
	"slices"
	"time"
)

const (
	speedForgetSec     = 1800 // a trip unseen this long is over
	speedHeldFactor    = 3.0  // a run over 3 times its scheduled time and speedHeldMinSec longer
	speedHeldMinSec    = 600  // is a train held on the way: counted apart, not in the averages
	speedWalkMps       = 1.4  // stands in for the timetable where it does not say
	speedRetentionDays = 400
	speedMaxPending    = 5000
)

// speedParams are the limits a kind of vehicle is followed with.
type speedParams struct {
	stationM float64 // a vehicle this near a stop, along the line, is at it
	offLineM float64 // farther from its line than this, a position is not used
	maxPause float64 // longest pause between readings around an arrival or departure
	maxMps   float64 // none averages more
	loose    bool    // no trip is known: the vehicle may start its line again at any time
}

var railSpeedParams = speedParams{stationM: 150, offLineM: 300, maxPause: 90, maxMps: 45}

// fgcMaxPause: FGC publishes its positions every 2 or 3 minutes, often two
// stations apart. The time between is shared out by distance, so a line's
// total is as good as Rodalies' and a single short section is not.
const fgcMaxPause = 200

// speedAgencies are the operators whose positions are tracked.
var speedAgencies = map[string]bool{"renfe_rodalies": true, "fgc": true}

type speedKey struct {
	AgencyID, Line, From, To, Date string
	Dir                            int
}

// speedSum adds up the runs of a section. Seconds go from departure to
// departure, so a scheduled and a real time both include the stop at To
// (which most timetables do not give apart); at the end of the line, to the
// arrival. SchedSec is negative when the
// timetable does not say.
type speedSum struct {
	Runs, Held                int
	Metres, SchedSec, RealSec float64
}

func (s *speedSum) add(o speedSum) {
	s.Runs += o.Runs
	s.Held += o.Held
	s.Metres += o.Metres
	s.SchedSec += o.SchedSec
	s.RealSec += o.RealSec
}

// speedRun is one passage over a section; ok is false for an impossible one.
// Timetables in whole minutes give some short sections no time at all: those
// runs count too, or the average would lose exactly the fast ones.
func speedRun(metres, sched, realSec, maxMps float64) (speedSum, bool) {
	if !(metres > 0) || math.IsNaN(sched) || !(realSec > 0) || metres/realSec > maxMps {
		return speedSum{}, false
	}
	usual := sched
	if sched < 0 {
		usual = metres / speedWalkMps
	}
	if realSec > usual*speedHeldFactor && realSec > usual+speedHeldMinSec {
		return speedSum{Held: 1}, true
	}
	return speedSum{Runs: 1, Metres: metres, SchedSec: sched, RealSec: realSec}, true
}

type speedStop struct {
	id       string
	name     string
	arr, dep float64 // scheduled seconds of the service day
	along    float64
	noSched  bool // the timetable has no time for the section that ends here
	gap      bool // stops between the last one and this are not on the path
}

// speedTrip is a train being followed along its trip.
type speedTrip struct {
	id     string
	line   string
	dir    int
	stops  []speedStop // nil: the trip cannot be placed on its shape
	coords []LatLon
	cum    []float64
	dep    []float64 // unix s it left each stop; 0 unknown
	t      int64     // last reading
	along  float64
	placed bool
	last   LatLon
	jumped []bool // the departure was seen as a jump to the next station
}

func (tr *speedTrip) reset() {
	n := len(tr.stops)
	tr.dep, tr.jumped = make([]float64, n), make([]bool, n)
}

type speedTracker struct {
	speedParams
	agencyID string
	trips    map[string]*speedTrip
	passed   func(tr *speedTrip, stop int, at float64) // told of each stop a vehicle left, or ended at
}

func newSpeedTracker(agencyID string) *speedTracker {
	limits := railSpeedParams
	if agencyID == "fgc" {
		limits.maxPause = fgcMaxPause
	}
	return &speedTracker{speedParams: limits, agencyID: agencyID, trips: map[string]*speedTrip{}}
}

// speedTripStops reads a trip's timed stops and shape, and places the stops
// along it; no stops come back when that cannot be done.
func (t *rtTimetable) speedTripStops(ctx context.Context, tripID string) ([]speedStop, []LatLon, []float64, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT st.stop_id, COALESCE(NULLIF(s.name, ''), st.stop_id), s.lat, s.lon, COALESCE(st.arrival_sec, st.departure_sec), COALESCE(st.departure_sec, st.arrival_sec)
	  FROM stop_times st JOIN stops s ON s.stop_id = st.stop_id WHERE st.trip_id = ? ORDER BY st.stop_sequence`, tripID)
	if err != nil {
		return nil, nil, nil, err
	}
	var stops []speedStop
	var at []LatLon
	for rows.Next() {
		var s speedStop
		var p LatLon
		if err := rows.Scan(&s.id, &s.name, &p.Lat, &p.Lon, &s.arr, &s.dep); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		stops, at = append(stops, s), append(at, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(stops) < 2 {
		return nil, nil, nil, err
	}
	pts, err := t.shapePoints(ctx, t.lookupString(ctx, "speedshape\x00"+tripID, `SELECT COALESCE(shape_id, '') FROM trips WHERE trip_id = ?`, tripID))
	if err != nil || len(pts) < 2 {
		return nil, nil, nil, err
	}
	coords, cum, kept, along := placeStops(at, pts, railSpeedParams.offLineM)
	if len(kept) < 2 {
		return nil, nil, nil, nil
	}
	out := make([]speedStop, len(kept))
	for i, n := range kept {
		out[i] = stops[n]
		out[i].along = along[i]
	}
	return out, coords, cum, nil
}

// placeStops finds how far along a path each stop lies. Stops away from the
// path are left out (kept lists the others), and a path drawn the other way
// is turned round: Renfe gives many trips the shape of their return.
func placeStops(at []LatLon, path [][2]float64, offM float64) (coords []LatLon, cum []float64, kept []int, along []float64) {
	if len(path) < 2 {
		return nil, nil, nil, nil
	}
	coords = make([]LatLon, len(path))
	for i, p := range path {
		coords[i] = LatLon{p[0], p[1]}
	}
	cum = cumulativeM(coords)
	var objs []*Obj
	for i, p := range at {
		if _, dist := nearestAlong(p, coords, cum, 0, math.Inf(1)); dist <= offM {
			objs, kept = append(objs, O("lat", p.Lat, "lon", p.Lon)), append(kept, i)
		}
	}
	if len(kept) < 2 {
		return nil, nil, nil, nil
	}
	if along = stopsAlongRoute(objs, coords, cum); along != nil {
		return coords, cum, kept, along
	}
	slices.Reverse(coords)
	back := cumulativeM(coords)
	if along = stopsAlongRoute(objs, coords, back); along != nil {
		return coords, back, kept, along
	}
	// Neither way: some stops are out of order on the path. The rest are still
	// good, on the way that keeps most of them.
	points := make([]LatLon, len(kept))
	for j, i := range kept {
		points[j] = at[i]
	}
	some, places := stopsInOrder(points, coords, back)
	slices.Reverse(coords)
	if ahead, a := stopsInOrder(points, coords, cum); len(ahead) >= len(some) {
		some, places = ahead, a
	} else {
		slices.Reverse(coords)
		cum = back
	}
	if len(some) < 2 || len(some)*10 < len(kept)*7 {
		return nil, nil, nil, nil
	}
	for j, i := range some {
		some[j] = kept[i]
	}
	return coords, cum, some, places
}

// stopsInOrder is the longest list of stops that lie one after another along a
// path, nearest to it among equals, and where along it each is.
func stopsInOrder(at []LatLon, coords []LatLon, cum []float64) (kept []int, along []float64) {
	type place struct {
		stop, prev, count int
		along, cost       float64
	}
	var all []place
	for i, p := range at {
		nearest := math.Inf(1)
		first := len(all)
		for j := 0; j < len(coords)-1; j++ {
			_, d, x := segmentProjection(p, coords, cum, j)
			nearest = math.Min(nearest, d)
			if n := len(all) - 1; n >= first && x-all[n].along <= passSeparationM {
				if d < all[n].cost {
					all[n].along, all[n].cost = x, d
				}
				continue
			}
			all = append(all, place{stop: i, prev: -1, count: 1, along: x, cost: d})
		}
		near := all[first:first]
		for _, c := range all[first:] {
			if c.cost <= nearest+passStopM {
				near = append(near, c)
			}
		}
		all = all[:first+len(near)]
	}
	best := -1
	for i := range all {
		c := &all[i]
		own := c.cost
		for j := 0; j < i; j++ {
			if b := &all[j]; b.stop < c.stop && b.along <= c.along+1 &&
				(b.count+1 > c.count || (b.count+1 == c.count && b.cost+own < c.cost)) {
				c.prev, c.count, c.cost = j, b.count+1, b.cost+own
			}
		}
		if best < 0 || c.count > all[best].count || (c.count == all[best].count && c.cost < all[best].cost) {
			best = i
		}
	}
	for i := best; i >= 0; i = all[i].prev {
		kept, along = append(kept, all[i].stop), append(along, all[i].along)
	}
	slices.Reverse(kept)
	slices.Reverse(along)
	return kept, along
}

func cumulativeM(coords []LatLon) []float64 {
	cum := make([]float64, len(coords))
	for i := 1; i < len(coords); i++ {
		cum[i] = cum[i-1] + distLL(coords[i-1], coords[i])
	}
	return cum
}

// nearestAlong is the point of the line nearest to p between two distances
// along it, and how far p is from it.
func nearestAlong(p LatLon, coords []LatLon, cum []float64, from, to float64) (along, dist float64) {
	dist = math.Inf(1)
	for i := 0; i < len(coords)-1; i++ {
		if cum[i+1] < from || cum[i] > to {
			continue
		}
		if _, d, s := segmentProjection(p, coords, cum, i); d < dist && s >= from && s <= to {
			along, dist = s, d
		}
	}
	return along, dist
}

// observe folds one feed of positions in and returns the runs that ended.
func (k *speedTracker) observe(ctx context.Context, tt *rtTimetable, vehicles []rtVehicle, feedTS uint64) map[speedKey]*speedSum {
	out := map[speedKey]*speedSum{}
	newest := int64(0)
	for i := range vehicles {
		v := &vehicles[i]
		ts := v.ObservedAt
		if ts == 0 {
			ts = int64(feedTS)
		}
		if v.Feed != "" || v.TripID == "" || v.LineCode == "" || v.DirectionID < 0 || ts <= 0 {
			continue
		}
		newest = max(newest, ts)
		tr := k.trips[v.TripID]
		if tr == nil {
			tr = &speedTrip{id: v.TripID, line: v.LineCode, dir: v.DirectionID, t: ts}
			var err error
			if tr.stops, tr.coords, tr.cum, err = tt.speedTripStops(ctx, v.TripID); err != nil {
				continue // asked again at the next poll
			}
			tr.reset()
			k.sharePath(tr)
			k.trips[v.TripID] = tr
		}
		k.advance(tr, LatLon{v.Lat, v.Lon}, ts, out)
	}
	for id, tr := range k.trips {
		if newest-tr.t > speedForgetSec {
			delete(k.trips, id)
		}
	}
	return out
}

// sharePath gives a new trip the path another one is followed on: many trips of
// a line run on the same one, and none changes it.
func (k *speedTracker) sharePath(tr *speedTrip) {
	for _, o := range k.trips {
		if slices.Equal(o.coords, tr.coords) {
			tr.coords, tr.cum = o.coords, o.cum
			return
		}
	}
}

// advance moves a train to a new reading and notes the stations it reached
// or left since the previous one.
func (k *speedTracker) advance(tr *speedTrip, p LatLon, ts int64, out map[speedKey]*speedSum) {
	if len(tr.stops) == 0 {
		tr.t = max(tr.t, ts)
		return
	}
	place := func() {
		if along, dist := nearestAlong(p, tr.coords, tr.cum, 0, math.Inf(1)); dist <= k.offLineM {
			tr.placed, tr.along, tr.t, tr.last = true, along, ts, p
			clear(tr.dep)
		}
	}
	if !tr.placed {
		place()
		return
	}
	if ts <= tr.t {
		return
	}
	if k.loose && p == tr.last {
		return // the operator repeats the last reading until a new one comes
	}
	tr.last = p
	dt := float64(ts - tr.t)
	reach := math.Inf(1)
	if k.loose { // a bus may pass the same street twice, a train may skip ahead (jump)
		reach = tr.along + dt*k.maxMps*1.5 + 2*k.stationM
	}
	along, dist := nearestAlong(p, tr.coords, tr.cum, tr.along-2*k.stationM, reach)
	if dist > k.offLineM {
		if k.loose {
			place()
		}
		return
	}
	if along < tr.along { // GPS jitter, or a position corrected by the operator
		along = max(along, tr.along-k.stationM)
	}
	if along-tr.along > dt*k.maxMps+k.stationM {
		k.jump(tr, p, ts, along, out)
		return
	}
	t0, x0 := float64(tr.t), tr.along
	for i, s := range tr.stops {
		if s.along+k.stationM < x0 || s.along-k.stationM > along {
			continue
		}
		when := func(inside bool) float64 {
			switch {
			case dt > k.maxPause:
				return 0
			case inside || along <= x0:
				return t0 + dt/2
			}
			return t0 + dt*(s.along-x0)/(along-x0)
		}
		if x0 < s.along-k.stationM && along >= s.along-k.stationM {
			if i == len(tr.stops)-1 {
				tr.jumped[i] = false
				at := when(along <= s.along+k.stationM)
				k.arrived(tr, i, at)
				k.finish(tr, i, at, out)
			}
		}
		if x0 <= s.along+k.stationM && along > s.along+k.stationM {
			tr.jumped[i] = false
			tr.dep[i] = when(x0 >= s.along-k.stationM)
			if i < len(tr.stops)-1 {
				k.arrived(tr, i, tr.dep[i])
				k.finish(tr, i, tr.dep[i], out)
			}
		}
	}
	tr.t, tr.along = ts, along
}

// jump handles a position farther on than a vehicle can get: the readings
// before it were behind. Renfe's trains do this all the time. Most trail by a
// minute and snap to the next station when they get there, which is a good
// arrival; some are only ever shown at stations, and from jump to jump is how
// long those took from one to the next. After any other jump it is not known
// when the stops were passed.
func (k *speedTracker) jump(tr *speedTrip, p LatLon, ts int64, along float64, out map[speedKey]*speedSum) {
	at := func(x float64) int {
		for i := range tr.stops {
			if math.Abs(tr.stops[i].along-x) <= k.stationM {
				return i
			}
		}
		return -1
	}
	i, j, last := at(tr.along), at(along), len(tr.stops)-1
	when := float64(tr.t+ts) / 2
	switch {
	case k.loose || j < 1 || float64(ts-tr.t) > k.maxPause:
		clear(tr.dep)
	case i == j-1:
		tr.dep[i], tr.jumped[i] = when, true
		k.finish(tr, i, when, out)
		k.arrived(tr, j, when)
	case i < 0 && tr.along > tr.stops[j-1].along:
		k.arrived(tr, j, when)
		if j == last {
			tr.jumped[j] = false
			k.finish(tr, j, when, out)
		}
	default:
		clear(tr.dep)
	}
	tr.t, tr.along, tr.last = ts, along, p
}

func (k *speedTracker) arrived(tr *speedTrip, i int, at float64) {
	if k.passed != nil && at > 0 {
		k.passed(tr, i, at)
	}
}

// finish closes the section that ends at stop i, at the time end.
func (k *speedTracker) finish(tr *speedTrip, i int, end float64, out map[speedKey]*speedSum) {
	if i == 0 || end == 0 || tr.dep[i-1] == 0 || tr.jumped[i-1] != tr.jumped[i] {
		return
	}
	a, b := tr.stops[i-1], tr.stops[i]
	sched := b.dep - a.dep
	if i == len(tr.stops)-1 {
		sched = b.arr - a.dep
	}
	if b.noSched {
		sched = -1
	}
	sum, ok := speedRun(b.along-a.along, sched, end-tr.dep[i-1], k.maxMps)
	if !ok {
		return
	}
	addSpeed(out, speedKey{k.agencyID, tr.line, a.name, b.name, madridTime(int64(end) * 1000).Format("2006-01-02"), tr.dir}, sum)
}

func addSpeed(m map[speedKey]*speedSum, key speedKey, s speedSum) {
	if cur := m[key]; cur != nil {
		cur.add(s)
	} else {
		m[key] = &s
	}
}

// noteSpeeds follows this poll's trains and queues the finished runs.
func (p *rtPoller) noteSpeeds(ctx context.Context, snap *rtSnapshot) {
	tram := isTramAgency(p.src.AgencyID)
	if p.tt == nil || !speedAgencies[p.src.AgencyID] && !tram {
		return
	}
	if p.speeds == nil {
		p.speeds = newSpeedTracker(p.src.AgencyID)
		p.speeds.notePassedStops()
	}
	runs := p.speeds.observe(ctx, p.tt, snap.Vehicles, snap.FeedTimestamp)
	if len(runs) == 0 || tram { // a tram's position is only good to tell when it passed a stop
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, s := range runs {
		if p.pendingSpeeds == nil {
			p.pendingSpeeds = map[speedKey]*speedSum{}
		}
		if len(p.pendingSpeeds) < speedMaxPending {
			addSpeed(p.pendingSpeeds, key, *s)
		}
	}
}

// writeSpeeds stores the queued runs. Runs as a daemon task under the worker
// lock.
func (d *IngestionDaemon) writeSpeeds() { d.writeSpeedsCtx(context.Background()) }

func (d *IngestionDaemon) writeSpeedsCtx(ctx context.Context) {
	batch := map[speedKey]*speedSum{}
	for _, p := range gtfsRtPollers {
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			for key, s := range p.pendingSpeeds {
				addSpeed(batch, key, *s)
			}
			p.pendingSpeeds = nil
		}()
	}
	if len(batch) == 0 {
		return
	}
	var err error
	d.w.await(func() {
		err = d.db.withTxCtx(ctx, func() error { return d.db.addSpeedsLocked(batch) })
	})
	if err != nil {
		log.Printf("[Speeds] write batch (%d sections): %v", len(batch), err)
	}
}

func (h *HistoryDB) addSpeedsLocked(batch map[speedKey]*speedSum) error {
	for k, s := range batch {
		if _, err := h.run(`INSERT INTO speed_sections (agency_id, line_code, service_date, direction, from_stop, to_stop, runs, held, metres, sched_sec, real_sec)
		  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		  ON CONFLICT(agency_id, line_code, service_date, direction, from_stop, to_stop) DO UPDATE SET runs = runs + excluded.runs, held = held + excluded.held,
		    metres = metres + excluded.metres, sched_sec = sched_sec + excluded.sched_sec, real_sec = real_sec + excluded.real_sec`,
			k.AgencyID, k.Line, k.Date, float64(k.Dir), k.From, k.To, float64(s.Runs), float64(s.Held), s.Metres, s.SchedSec, s.RealSec); err != nil {
			return err
		}
	}
	return nil
}

// railSpeedSections adds up a line's sections since a Madrid day.
func (r *dbReader) railSpeedSections(agencyID, line, since string) (map[speedKey]*speedSum, error) {
	out := map[speedKey]*speedSum{}
	rows, cancel, err := r.queryRows(`SELECT direction, from_stop, to_stop, SUM(runs), SUM(held), SUM(metres), SUM(sched_sec), SUM(real_sec)
	  FROM speed_sections WHERE agency_id = ? AND line_code = ? AND service_date >= ? GROUP BY direction, from_stop, to_stop`, agencyID, line, since)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()
	for rows.Next() {
		k := speedKey{AgencyID: agencyID, Line: line}
		var s speedSum
		if err := rows.Scan(&k.Dir, &k.From, &k.To, &s.Runs, &s.Held, &s.Metres, &s.SchedSec, &s.RealSec); err != nil {
			return nil, err
		}
		out[k] = &s
	}
	return out, rows.Err()
}

func kmhOrNil(metres, sec float64) any {
	if !(metres > 0) || !(sec > 0) {
		return nil
	}
	return jsRound(metres/sec*3.6*10) / 10
}

func secOrNil(sec float64) any {
	if sec < 0 {
		return nil
	}
	return jsRound(sec)
}

// speedObj describes summed runs: averages per run and the speeds they give.
func speedObj(o *Obj, s speedSum) *Obj {
	n := float64(max(s.Runs, 1))
	for _, f := range []struct {
		name string
		v    any
	}{
		{"runs", float64(s.Runs)}, {"held", float64(s.Held)}, {"metres", jsRound(s.Metres / n)},
		{"scheduledSec", secOrNil(s.SchedSec / n)}, {"realSec", jsRound(s.RealSec / n)},
		{"scheduledKmh", kmhOrNil(s.Metres, s.SchedSec)}, {"realKmh", kmhOrNil(s.Metres, s.RealSec)},
	} {
		o.Set(f.name, f.v)
	}
	return o
}

// speedLine is the stops of a line's direction, in order.
type speedLine struct {
	dir      int
	headsign string
	stops    []string
	at       []LatLon // where they are
}

// placed adds where the section up to stop i begins and ends ([lat, lon]), for the map.
func (l speedLine) placed(i int, o *Obj) *Obj {
	if i < len(l.at) {
		o.Set("fromAt", []any{l.at[i-1].Lat, l.at[i-1].Lon})
		o.Set("toAt", []any{l.at[i].Lat, l.at[i].Lon})
	}
	return o
}

func (l speedLine) limit(i int, metres float64) *speedLimit {
	if i >= len(l.at) {
		return nil
	}
	return speedLimits().between(l.at[i-1], l.at[i], metres)
}

// speedDirections lists the sections in line order, each direction with the
// whole line's average (the sum of its sections' average runs). Sections of
// trains that skip stations have no place in that list and are left out. The
// speeds of the sections are those of spreadSchedule and spreadReal.
func speedDirections(lines []speedLine, sums map[speedKey]*speedSum, agencyID, line string) []any {
	out := []any{}
	for _, l := range lines {
		sections, timed, took := []any{}, []timedSection{}, []timedSection{}
		var total speedSum
		missing, unscheduled := 0, false
		atLimitSec := 0.0
		for i := 1; i < len(l.stops); i++ {
			from, to := l.stops[i-1], l.stops[i]
			if from == to {
				continue
			}
			s := sums[speedKey{AgencyID: agencyID, Line: line, Dir: l.dir, From: from, To: to}]
			if s == nil || s.Runs == 0 {
				missing++
				held := 0.0
				if s != nil {
					held = float64(s.Held)
				}
				limit := l.limit(i, 0)
				sections = append(sections, l.placed(i, limitObj(O("from", from, "to", to, "runs", 0.0, "held", held), limit)))
				timed, took = append(timed, timedSection{sec: -1}), append(took, timedSection{sec: -1})
				continue
			}
			n := float64(s.Runs)
			unscheduled = unscheduled || s.SchedSec < 0
			total.add(speedSum{Held: s.Held, Metres: s.Metres / n, SchedSec: s.SchedSec / n, RealSec: s.RealSec / n})
			limit := l.limit(i, s.Metres/n)
			if limit != nil {
				atLimitSec += s.Metres / n / limit.average
			} else {
				atLimitSec = math.NaN()
			}
			sections = append(sections, l.placed(i, limitObj(speedObj(O("from", from, "to", to), *s), limit)))
			timed = append(timed, timedSection{metres: s.Metres / n, sec: s.SchedSec / n, limit: limit})
			took = append(took, timedSection{metres: s.Metres / n, sec: s.RealSec / n, limit: limit})
		}
		if len(sections) == missing {
			continue
		}
		spreadSchedule(timed, paceOf(agencyID))
		spreadReal(took, paceOf(agencyID))
		over := 0
		for i, s := range timed {
			if took[i].sec < 0 {
				continue
			}
			o := sections[i].(*Obj)
			o.Set("scheduledSec", secOrNil(s.shared))
			o.Set("scheduledKmh", kmhOrNil(s.metres, s.shared))
			o.Set("realSec", secOrNil(took[i].shared))
			o.Set("realKmh", kmhOrNil(s.metres, took[i].shared))
			if s.overLimit {
				over++
				o.Set("overLimit", true)
			}
		}
		if unscheduled {
			total.SchedSec = -1
		}
		t := speedObj(O(), total)
		t.Delete("runs")
		t.Set("limitKmh", nil)
		if atLimitSec > 0 {
			t.Set("limitKmh", jsRound(total.Metres/atLimitSec))
		}
		out = append(out, O("directionId", float64(l.dir), "headsign", l.headsign, "total", t, "missing", float64(missing), "overLimit", float64(over), "sections", sections))
	}
	return out
}

func limitObj(o *Obj, l *speedLimit) *Obj {
	if l == nil {
		return o
	}
	o.Set("limitLow", l.low)
	o.Set("limitHigh", l.high)
	o.Set("limitKnownPct", l.knownOnRoad)
	return o
}

// speedSince is the first Madrid day of a period of that many days.
func speedSince(days float64) time.Time {
	now := madridTime(nowMs())
	return time.Date(now.Year(), now.Month(), now.Day()-int(days)+1, 0, 0, 0, 0, now.Location())
}
