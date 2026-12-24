package main

// Buses placed from predicted times. A feed says when a trip gets to some of
// its stops; its timetable and path say the rest: where on the road that puts
// the bus now, and how late it runs. Used by tmobilitat.go and monbus.go.

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	runMaxEarly = 5 * 60 // seconds: nobody leaves this long before time
	runStopOffM = 80.0   // a stop farther than this from the drawn path does not belong to it
)

// tripPattern is the list of stops and the path several trips share.
type tripPattern struct {
	seqs   []uint32
	stops  []*rtLineStop
	path   []LatLon
	cum    []float64
	alongM []float64 // of each stop
	asked  bool      // for a trip since the last keep
}

type plannedTrip struct {
	id, line, dest string
	dir            int
	pat            *tripPattern
	secs           []int32 // scheduled second of the service day at each stop
	timed          []bool  // the timetable itself gives it
	headway        int64   // until the line's next trip; 0 when there is none near
	headwayKnown   bool
}

type tripCall struct {
	stop int // index in the pattern
	at   int64
}

// tripRun is a trip of the file: its timetable and the calls it still has.
type tripRun struct {
	trip     *plannedTrip
	calls    []tripCall
	dayRef   int64
	at       time.Time // of the prediction
	maxAhead int64     // seconds: a bus this far from the next stop known could be anywhere
	number   string    // of the bus, when the feed has it
	doubtful bool      // the delay cannot be this trip's: see inNextSlot
}

// tripBook keeps the trips a feed named last, with the paths they share.
type tripBook struct {
	tt       *rtTimetable
	trips    map[string]*plannedTrip // nil for one the timetable does not have
	patterns map[string]*tripPattern
}

func (c *tripBook) use(tt *rtTimetable) {
	if c.tt != tt { // a new timetable: the same trip may be another
		c.tt, c.trips, c.patterns = tt, map[string]*plannedTrip{}, map[string]*tripPattern{}
	}
}

func (c *tripBook) trip(ctx context.Context, id string) (*plannedTrip, error) {
	if t, known := c.trips[id]; known {
		return t, nil
	}
	t, err := c.load(ctx, id)
	if err == nil {
		c.trips[id] = t
	}
	return t, err
}

// keep forgets every trip but those of the latest answer, and the patterns that
// neither one of them follows nor a trip asked for since the last time: Monbus
// looks at trips it does not keep, again at the next answer.
func (c *tripBook) keep(used map[string]bool) {
	for id, t := range c.trips {
		if !used[id] {
			delete(c.trips, id)
		} else if t != nil {
			t.pat.asked = true
		}
	}
	for key, p := range c.patterns {
		if !p.asked {
			delete(c.patterns, key)
		}
		p.asked = false
	}
}

func (c *tripBook) load(ctx context.Context, id string) (*plannedTrip, error) {
	tt := c.tt
	rows, err := tt.db.QueryContext(ctx, `SELECT st.stop_sequence, st.stop_id, COALESCE(NULLIF(s.name, ''), st.stop_id), s.lat, s.lon, COALESCE(st.arrival_sec, st.departure_sec)
	  FROM stop_times st JOIN stops s ON s.stop_id = st.stop_id WHERE st.trip_id = ? ORDER BY st.stop_sequence`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	p := &tripPattern{}
	t := &plannedTrip{id: id}
	var key strings.Builder
	for rows.Next() {
		var seq uint32
		st := new(rtLineStop)
		var sec sql.NullInt64
		if err := rows.Scan(&seq, &st.ID, &st.Name, &st.Lat, &st.Lon, &sec); err != nil {
			return nil, err
		}
		p.seqs, p.stops = append(p.seqs, seq), append(p.stops, st)
		t.secs, t.timed = append(t.secs, int32(sec.Int64)), append(t.timed, sec.Valid)
		key.WriteString(strconv.Itoa(int(seq)) + ":" + st.ID + "|")
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	n := len(p.stops)
	if n < 2 || !t.timed[0] || !t.timed[n-1] {
		return nil, nil
	}
	shape, err := tt.tripOfRun(ctx, t)
	if err != nil || t.line == "" {
		return nil, err
	}
	key.WriteString(shape)
	if had := c.patterns[key.String()]; had != nil {
		p = had
	} else {
		pts, err := tt.shapePoints(ctx, shape)
		if err != nil {
			return nil, err
		}
		p.place(pts)
		c.sharePath(p)
		c.patterns[key.String()] = p
	}
	p.asked = true
	t.pat = p
	t.fillSecs()
	return t, nil
}

// tripOfRun reads what else the book keeps of a trip and returns its shape. It
// asks the timetable itself, not through its cache of names: the book is one.
func (t *rtTimetable) tripOfRun(ctx context.Context, p *plannedTrip) (shape string, err error) {
	var line, direction, dest sql.NullString
	err = t.db.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(r.short_name, ''), r.long_name), CAST(t.direction_id AS TEXT), COALESCE(t.headsign, ''), COALESCE(t.shape_id, '')
	  FROM trips t JOIN routes r ON r.route_id = t.route_id WHERE t.trip_id = ? LIMIT 1`, p.id).Scan(&line, &direction, &dest, &shape)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	p.line, p.dest, p.dir = line.String, tidyName(dest.String), -1
	switch direction.String {
	case "0":
		p.dir = 0
	case "1":
		p.dir = 1
	}
	return shape, err
}

// sharePath gives a new pattern the path another one already holds: the short
// workings of a line run on the same one. A path is never changed once placed.
func (c *tripBook) sharePath(p *tripPattern) {
	for _, o := range c.patterns {
		if slices.Equal(o.path, p.path) {
			if slices.Equal(p.alongM, p.cum) { // straight from stop to stop
				p.alongM = o.cum
			}
			p.path, p.cum = o.path, o.cum
			return
		}
	}
}

// place puts the stops on the path, or makes the path go straight from stop to
// stop when they do not all fit on it.
func (p *tripPattern) place(pts [][2]float64) {
	at := make([]LatLon, len(p.stops))
	for i, st := range p.stops {
		at[i] = LatLon{st.Lat, st.Lon}
	}
	coords, cum, kept, along := placeStops(at, pts, runStopOffM)
	switch {
	case len(kept) == len(at):
	case len(kept)*10 >= len(at)*9 && kept[0] == 0 && kept[len(kept)-1] == len(at)-1:
		along = alongBetween(at, coords, cum, kept, along)
	default:
		coords, cum = at, cumulativeM(at)
		along = cum
	}
	p.path, p.cum, p.alongM = coords, cum, along
}

// at is the point m metres along the road, and the way it goes there.
func (p *tripPattern) at(m float64) (lat, lon, bearing float64) {
	if len(p.path) < 2 {
		return p.path[0].Lat, p.path[0].Lon, 0
	}
	i := min(max(sort.SearchFloat64s(p.cum, m), 1), len(p.path)-1)
	a, b := p.path[i-1], p.path[i]
	return movShapeAt([][2]float64{{a.Lat, a.Lon}, {b.Lat, b.Lon}}, p.cum[i-1:i+1], m)
}

// alongBetween places the few stops left out at the point of the road nearest to
// them between their neighbours.
func alongBetween(at, coords []LatLon, cum []float64, kept []int, along []float64) []float64 {
	out := make([]float64, len(at))
	for j, i := range kept {
		out[i] = along[j]
		if j == 0 {
			continue
		}
		from := along[j-1]
		for m := kept[j-1] + 1; m < i; m++ {
			if x, d := nearestAlong(at[m], coords, cum, from, along[j]); !math.IsInf(d, 1) {
				from = x
			}
			out[m] = from
		}
	}
	return out
}

// fillSecs works out the times the timetable leaves out, by distance.
func (t *plannedTrip) fillSecs() {
	last := 0
	for i := 1; i < len(t.secs); i++ {
		if !t.timed[i] {
			continue
		}
		dist := t.pat.alongM[i] - t.pat.alongM[last]
		for j := last + 1; j < i; j++ {
			share := float64(j-last) / float64(i-last)
			if dist > 0 {
				share = (t.pat.alongM[j] - t.pat.alongM[last]) / dist
			}
			t.secs[j] = t.secs[last] + int32(math.Round(share*float64(t.secs[i]-t.secs[last])))
		}
		last = i
	}
}

// next is the first call still to come, -1 when there is none.
func (r *tripRun) next(now time.Time) int {
	for i, c := range r.calls {
		if c.at > now.Unix() {
			return i
		}
	}
	return -1
}

func (r *tripRun) delaySec(i int) int64 {
	c := r.calls[i]
	return c.at - (r.dayRef + int64(r.trip.secs[c.stop]))
}

// inNextSlot tells a trip about as late as the line's next bus is scheduled:
// then nobody can say which of the two it is (see ambDelayCounts). One minutes
// ahead of its time is another bus too.
func (c *tripBook) inNextSlot(ctx context.Context, startDate string, r *tripRun, now time.Time) bool {
	i := r.next(now)
	if i < 0 {
		return false
	}
	late := r.delaySec(i)
	if late < -runMaxEarly {
		return true
	}
	if late < ambSlotMinDelay {
		return false
	}
	t := r.trip
	if !t.headwayKnown {
		at := r.calls[i].stop
		for at > 0 && !t.timed[at] {
			at--
		}
		t.headway, _ = c.tt.headwaySec(ctx, &TripUpdate{Trip: TripDescriptor{TripID: t.id, StartDate: startDate}}, t.pat.stops[at].ID, int64(t.secs[at]))
		t.headwayKnown = true
	}
	return t.headway > 0 && float64(late) >= ambSlotShare*float64(t.headway)
}

// bus places a trip at a moment; ok is false when it is not on the road, or
// nothing says where.
func (r *tripRun) bus(now time.Time) (feedBus, bool) {
	n := r.next(now)
	if n < 0 {
		return feedBus{}, false
	}
	t, to, sec := r.trip, r.calls[n], now.Unix()
	left := to.at - sec
	if to.stop == 0 || left > r.maxAhead || sec < r.dayRef+int64(t.secs[0])-runMaxEarly {
		return feedBus{}, false
	}
	var from, next int
	var share float64
	if n > 0 && r.calls[n-1].stop == to.stop-1 {
		from, next = r.calls[n-1].stop, to.stop
		share = float64(sec-r.calls[n-1].at) / float64(to.at-r.calls[n-1].at)
	} else {
		at := int64(t.secs[to.stop]) - left // where the timetable has it this long before
		if at < int64(t.secs[0]) {
			return feedBus{}, false
		}
		first := 0
		if n > 0 { // it is past that one
			first = r.calls[n-1].stop
		}
		for from = to.stop - 1; from > first && int64(t.secs[from]) > at; from-- {
		}
		next = from + 1
		if run := int64(t.secs[next] - t.secs[from]); run > 0 {
			share = math.Max(0, float64(at-int64(t.secs[from]))/float64(run))
		}
	}
	b := feedBus{
		id: "EST_" + t.id, number: r.number, line: t.line, tripID: t.id, dest: t.dest, dir: t.dir,
		next: t.pat.stops[next], etaSec: float64(left) - float64(t.secs[to.stop]-t.secs[next]),
		at: r.at, estimated: true, hasBrg: true,
	}
	b.lat, b.lon, b.bearing = t.pat.at(t.pat.alongM[from] + share*(t.pat.alongM[next]-t.pat.alongM[from]))
	if !r.doubtful {
		b.delayMins = math.Round(float64(r.delaySec(n)) / 60)
	}
	return b, true
}

// runBuses is where the trips of a line ("" for all) are now.
func runBuses(runs []tripRun, line, direction string, now time.Time) []feedBus {
	var out []feedBus
	for i := range runs {
		r := &runs[i]
		if (line != "" && !strings.EqualFold(r.trip.line, line)) || !onDirection(r.trip.dir, direction) {
			continue
		}
		if b, ok := r.bus(now); ok {
			out = append(out, b)
		}
	}
	return out
}

// runDelays is the delay of every trip on the road, by trip.
func runDelays(runs []tripRun, now time.Time) map[string]int32 {
	out := map[string]int32{}
	for i := range runs {
		r := &runs[i]
		if _, onRoad := r.bus(now); onRoad && !r.doubtful {
			out[r.trip.id] = int32(r.delaySec(r.next(now)))
		}
	}
	return out
}

// recordRunDelays counts the delay of each bus on the road for the reports.
func recordRunDelays(agencyID string, runs []tripRun, now time.Time) {
	noteRunArrivals(agencyID, runs, now)
	store := liveDelaysLive
	for i := range runs {
		r := &runs[i]
		b, onRoad := r.bus(now)
		if !onRoad || !store.due(agencyID, r.trip.id, now) {
			continue
		}
		if r.doubtful {
			store.discard(agencyID, r.trip.id, now)
			continue
		}
		store.record(agencyID, r.trip.line, b.next.Name, r.trip.id, int32(r.delaySec(r.next(now))), now)
	}
}

// addOutsideDelays gives a timetable without trip updates of its own the delays
// found elsewhere, so that its stop boards and the planner use them.
func (s *rtSnapshot) addOutsideDelays(now time.Time) {
	var runs []tripRun
	switch s.AgencyID {
	case tmbAgencyID:
		if c := tmobLive.Load(); c != nil {
			if snap := c.snap.Load(); snap.fresh(now) {
				runs, s.TripsFetchedAt, s.TripFeedTimestamp = snap.runs, snap.at, uint64(snap.at.Unix())
			}
		}
	case gencatBusAgencyID, atmUrbanAgencyID:
		if snap := monbusSnap(s.AgencyID, now); snap != nil {
			runs, s.TripsFetchedAt, s.TripFeedTimestamp = snap.runs, snap.at, uint64(snap.at.Unix())
			s.UnofficialDelays = monbusAttribution
		}
	}
	if len(runs) == 0 {
		return
	}
	s.TripDelays = runDelays(runs, now)
	s.TripUpdates, s.Computed = len(runs), len(s.TripDelays)
	s.TripVehicles, s.ComputedTrips = make(map[string]string, len(s.TripDelays)), make(map[string]bool, len(s.TripDelays))
	for id := range s.TripDelays {
		s.TripVehicles[id], s.ComputedTrips[id] = "", true
	}
}
