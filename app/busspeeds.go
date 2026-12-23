package main

// Real speeds between stops of the buses and trams that are not kept in the
// history: AMB, Moventis, Sarbus and the interurban buses in AMB's vehicle
// feed, Sagalés, and the TRAM.
//
// Their positions come without a trip, so each vehicle is followed along
// every direction of its line at once and only moving forward counts: going
// the other way, or standing at the end, closes no section. Between two
// readings a vehicle is taken to move evenly, however many stops it passes,
// so a slow poll smooths the speeds over neighbouring sections but does not
// shift them. The timetable's side is the median over the line's trips.
//
// The time the TRAM gives with a position is not when the tram was there, so a
// speed cannot be read off it. There the last time predicted for a stop
// before it leaves the feed stands for the passage (predicted, not measured).
//
// Runs are added up per week, for busSpeedWeeks weeks, in
// DATA_DIR/live_speeds.json; never in SQLite (noHistory).

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	busSpeedWeeks       = 5
	busSpeedMaxSections = 100000
	busSpeedMaxBuses    = 10000
	busSpeedSaveEvery   = 15 * time.Minute
	busSpeedLoadsPerRun = 12 // lines prepared per poll: each reads the timetable
	busSpeedSchedTrips  = 80 // trips of a line the scheduled times are taken from
	busSpeedStopOffM    = 120.0
	busSpeedReloadAfter = 24 * time.Hour // a timetable may have changed
	tramSpeedSeenSec    = 90             // a stop counts as passed this long around its last prediction
)

// A pause of minutes is common in these feeds; see above on even movement.
var busSpeedParams = speedParams{stationM: 40, offLineM: 60, maxPause: 600, maxMps: 33, loose: true}

// busSpeedAgencies are the operators followed here; predicted ones are not measured with it.
var busSpeedAgencies = map[string]struct{ predicted bool }{
	movAgencyID: {}, ambAgencyID: {}, sagalesAgencyID: {}, rubibusAgencyID: {}, "moventis_sarbus": {}, "gencat_bus": {}, atmUrbanAgencyID: {},
	"tram_tbx": {predicted: true}, "tram_tbs": {predicted: true},
}

type busSpeedLineKey struct{ agencyID, line string }

// busSpeedRoute is one direction of a line, its stops placed on its path.
type busSpeedRoute struct {
	dir      int
	headsign string
	stops    []speedStop
	coords   []LatLon
	cum      []float64
}

type busSpeedLine struct {
	routes []*busSpeedRoute
	at     time.Time
}

type busSpeedStore struct {
	mu       sync.Mutex // guards everything below; never held around I/O
	path     string
	lines    map[busSpeedLineKey]*busSpeedLine
	buses    map[string]*speedTrip // agency|line|vehicle|direction
	tracks   map[string]*busTrack  // agency|line|vehicle (nextstop.go)
	trams    map[string]*tramSpeedTrip
	sums     map[speedKey]*speedSum
	dirty    bool
	lastSave time.Time
	saveMu   sync.Mutex
}

var busSpeedsLive atomic.Pointer[busSpeedStore]

func startBusSpeedStore() (stop func()) {
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = filepath.Join(appRoot, "data")
	}
	s := newBusSpeedStore(filepath.Join(dir, "live_speeds.json"))
	busSpeedsLive.Store(s)
	return func() {
		s.save(true)
		busSpeedsLive.CompareAndSwap(s, nil)
	}
}

func newBusSpeedStore(path string) *busSpeedStore {
	s := &busSpeedStore{path: path, lines: map[busSpeedLineKey]*busSpeedLine{}, buses: map[string]*speedTrip{}, tracks: map[string]*busTrack{},
		trams: map[string]*tramSpeedTrip{}, sums: map[speedKey]*speedSum{}, lastSave: time.Now()}
	s.load()
	return s
}

// speedWeek is the Monday of the week of a Madrid time.
func speedWeek(t time.Time) string {
	t = t.In(madrid)
	return time.Date(t.Year(), t.Month(), t.Day()-(int(t.Weekday())+6)%7, 12, 0, 0, 0, madrid).Format("2006-01-02")
}

func oldestSpeedWeek(now time.Time) string {
	return speedWeek(now.In(madrid).AddDate(0, 0, -7*(busSpeedWeeks-1)))
}

// ---- the file ----

// busSpeedFile keeps the sections by "agency|line|direction|week"; a section
// is [from, to, runs, held, metres, scheduled s, real s].
type busSpeedFile map[string][][7]any

func (s *busSpeedStore) load() {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var file busSpeedFile
	if err := json.Unmarshal(b, &file); err != nil {
		log.Printf("[Speeds] %s cannot be read, starting anew", filepath.Base(s.path))
		return
	}
	oldest := oldestSpeedWeek(time.Now())
	s.mu.Lock()
	defer s.mu.Unlock()
	texts := textsOnce{} // a stop's name once, not once per week and direction
	for id, rows := range file {
		part := strings.Split(id, "|")
		if len(part) != 4 || part[3] < oldest {
			continue
		}
		dir, err := strconv.Atoi(part[2])
		if err != nil {
			continue
		}
		for _, r := range rows {
			from, ok1 := r[0].(string)
			to, ok2 := r[1].(string)
			var n [5]float64
			ok := ok1 && ok2
			for i := range n {
				v, isNum := r[i+2].(float64)
				n[i], ok = v, ok && isNum
			}
			if ok {
				s.sums[speedKey{AgencyID: part[0], Line: part[1], Dir: dir, Date: texts.of(part[3]), From: texts.of(from), To: texts.of(to)}] =
					&speedSum{Runs: int(n[0]), Held: int(n[1]), Metres: n[2], SchedSec: n[3], RealSec: n[4]}
			}
		}
	}
}

func (s *busSpeedStore) save(force bool) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	if s.path == "" || !s.dirty || (!force && time.Since(s.lastSave) < busSpeedSaveEvery) {
		s.mu.Unlock()
		return
	}
	oldest := oldestSpeedWeek(time.Now())
	file := busSpeedFile{}
	for k, v := range s.sums {
		if k.Date < oldest {
			delete(s.sums, k)
			continue
		}
		id := k.AgencyID + "|" + k.Line + "|" + strconv.Itoa(k.Dir) + "|" + k.Date
		file[id] = append(file[id], [7]any{k.From, k.To, v.Runs, v.Held, math.Round(v.Metres), math.Round(v.SchedSec), math.Round(v.RealSec)})
	}
	s.dirty, s.lastSave = false, time.Now()
	s.mu.Unlock()
	writeJSONAtomicWithRetry(s.path, file, "[Speeds]", &s.mu, func() {
		s.dirty, s.lastSave = true, time.Time{}
	})
}

func (s *busSpeedStore) addLocked(runs map[speedKey]*speedSum) {
	for k, v := range runs {
		if t, err := time.ParseInLocation("2006-01-02", k.Date, madrid); err == nil {
			k.Date = speedWeek(t.Add(12 * time.Hour))
		}
		if s.sums[k] != nil || len(s.sums) < busSpeedMaxSections {
			addSpeed(s.sums, k, *v)
			s.dirty = true
		}
	}
}

// sections adds up a line's sections over the weeks a period touches, and
// tells the first day of the oldest of those.
func (s *busSpeedStore) sections(agencyID, line string, since time.Time) (map[speedKey]*speedSum, string) {
	first := max(speedWeek(since), oldestSpeedWeek(time.Now()))
	out := map[speedKey]*speedSum{}
	if s == nil {
		return out, first
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.sums {
		if k.AgencyID == agencyID && k.Line == line && k.Date >= first {
			k.Date = ""
			addSpeed(out, k, *v)
		}
	}
	return out, first
}

// ---- the lines ----

type busSpeedPath struct {
	dir      int
	headsign string
	stops    []*rtLineStop
	path     [][2]float64
}

// busSpeedPaths are the directions of a line with a drawn path. Straight
// lines from stop to stop would give wrong distances and lose the buses.
func busSpeedPaths(agencyID, line string) []busSpeedPath {
	var out []busSpeedPath
	if agencyID == movAgencyID {
		static, id := movSpeedLine(line)
		if static == nil {
			return nil
		}
		for _, rt := range static.Routes[id] {
			p := busSpeedPath{dir: rt.Trayecto, headsign: rt.Dest, path: rt.Shape}
			if len(p.path) < 2 {
				p.path = rt.Geometry
			}
			for _, st := range rt.Stops {
				p.stops = append(p.stops, &rtLineStop{ID: strconv.Itoa(st.ID), Name: st.Name, Lat: st.Lat, Lon: st.Lon})
			}
			out = append(out, p)
		}
		return out
	}
	v, ok := rtCatalog.Load(agencyID)
	if !ok {
		return nil
	}
	prof := v.(*rtCatalogOp).Profiles[line]
	if prof == nil {
		return nil
	}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		p := busSpeedPath{dir: d.DirectionID, headsign: d.Headsign, stops: d.Stops}
		if !d.GeometryFromStops {
			p.path = d.Geometry
		}
		out = append(out, p)
	}
	return out
}

func movSpeedLine(code string) (*movStatic, int) {
	mp := movLive.Load()
	if mp == nil {
		return nil, 0
	}
	snap := mp.snap.Load()
	if snap == nil || snap.Static == nil {
		return nil, 0
	}
	for _, id := range snap.Lines {
		if snap.Static.Lines[id].Code == code {
			return snap.Static, id
		}
	}
	return nil, 0
}

// newBusSpeedRoute places the stops on the path; it has none when that
// cannot be done.
func newBusSpeedRoute(p busSpeedPath, sched map[[2]string]float64) *busSpeedRoute {
	r := &busSpeedRoute{dir: p.dir, headsign: p.headsign}
	at := make([]LatLon, len(p.stops))
	for i, st := range p.stops {
		at[i] = LatLon{st.Lat, st.Lon}
	}
	coords, cum, kept, along := placeStops(at, p.path, busSpeedStopOffM)
	r.coords, r.cum = coords, cum
	for j, i := range kept {
		s := speedStop{id: p.stops[i].ID, name: p.stops[i].Name, along: along[j], gap: (j == 0 && i > 0) || (j > 0 && i > kept[j-1]+1)}
		if j > 0 {
			sec, ok := sched[[2]string{p.stops[kept[j-1]].ID, p.stops[i].ID}]
			s.noSched = !ok
			s.dep = r.stops[j-1].dep + sec
		}
		s.arr = s.dep
		r.stops = append(r.stops, s)
	}
	return r
}

// medianSections turns the times of many trips into one per pair of stops.
func medianSections(all map[[2]string][]float64) map[[2]string]float64 {
	out := make(map[[2]string]float64, len(all))
	for k, v := range all {
		out[k] = medianOf(v)
	}
	return out
}

// scheduledSections is the usual scheduled time between consecutive stops of
// a line, from up to busSpeedSchedTrips of its trips.
func (t *rtTimetable) scheduledSections(ctx context.Context, routeIDs []string) (map[[2]string]float64, error) {
	if len(routeIDs) == 0 {
		return nil, nil
	}
	args := make([]any, len(routeIDs))
	for i, id := range routeIDs {
		args[i] = id
	}
	rows, err := t.db.QueryContext(ctx, `SELECT trip_id FROM trips WHERE route_id IN (?`+strings.Repeat(",?", len(args)-1)+`) ORDER BY trip_id`, args...)
	if err != nil {
		return nil, err
	}
	var trips []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		trips = append(trips, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(trips) == 0 {
		return nil, err
	}
	step := max(1, len(trips)/busSpeedSchedTrips)
	all := map[[2]string][]float64{}
	for i := 0; i < len(trips); i += step {
		if err := t.tripSectionTimes(ctx, trips[i], all); err != nil {
			return nil, err
		}
	}
	return medianSections(all), nil
}

func (t *rtTimetable) tripSectionTimes(ctx context.Context, tripID string, all map[[2]string][]float64) error {
	rows, err := t.db.QueryContext(ctx, `SELECT stop_id, COALESCE(departure_sec, arrival_sec, -1) FROM stop_times WHERE trip_id = ? ORDER BY stop_sequence`, tripID)
	if err != nil {
		return err
	}
	defer rows.Close()
	prev, prevSec := "", -1.0
	for rows.Next() {
		var id string
		var sec float64
		if err := rows.Scan(&id, &sec); err != nil {
			return err
		}
		if prevSec >= 0 && sec >= prevSec {
			all[[2]string{prev, id}] = append(all[[2]string{prev, id}], sec-prevSec)
		}
		prev, prevSec = id, sec
	}
	return rows.Err()
}

// movScheduledSections is the same for a Moventis line, from the
// Generalitat's timetable of it.
func (g *gcData) movScheduledSections(lineID int, rt movRoute) map[[2]string]float64 {
	line := g.byMovLine[lineID]
	dir := g.dirIDForRoute(lineID, rt)
	if line == nil || dir < 0 {
		return nil
	}
	all := map[[2]string][]float64{}
	for i := 1; i < len(rt.Stops); i++ {
		a, b := rt.Stops[i-1], rt.Stops[i]
		from, to := g.resolveGtfsStopInDir(line, a.ID, dir), g.resolveGtfsStopInDir(line, b.ID, dir)
		if from == "" || to == "" || from == to {
			continue
		}
		key := [2]string{strconv.Itoa(a.ID), strconv.Itoa(b.ID)}
		for _, d := range line.Directions {
			if d.DirectionID != dir {
				continue
			}
			for _, t := range d.Trips {
				if t.Pattern < 0 || t.Pattern >= len(d.Patterns) {
					continue
				}
				fromSec := -1
				for j, si := range d.Patterns[t.Pattern].Stops {
					if si < 0 || si >= len(d.Stops) || j >= len(t.Times) {
						continue
					}
					switch d.Stops[si].ID {
					case from:
						fromSec = gcClock(t.Times[j])
					case to:
						if sec := gcClock(t.Times[j]); fromSec >= 0 && sec >= fromSec {
							all[key] = append(all[key], float64(sec-fromSec))
							fromSec = -1
						}
					}
				}
			}
		}
	}
	return medianSections(all)
}

// loadBusSpeedLine prepares a line. Sagalés publishes no timetable to
// compare with.
func loadBusSpeedLine(ctx context.Context, key busSpeedLineKey) *busSpeedLine {
	l := &busSpeedLine{at: time.Now()}
	paths := busSpeedPaths(key.agencyID, key.line)
	if key.agencyID == movAgencyID {
		static, id := movSpeedLine(key.line)
		g := gencatData()
		for i, p := range paths {
			var sched map[[2]string]float64
			if g != nil && static != nil && i < len(static.Routes[id]) {
				sched = g.movScheduledSections(id, static.Routes[id][i])
			}
			l.routes = append(l.routes, newBusSpeedRoute(p, sched))
		}
		return l
	}
	var sched map[[2]string]float64
	if v, ok := rtCatalog.Load(key.agencyID); ok && key.agencyID != sagalesAgencyID {
		for _, r := range v.(*rtCatalogOp).Lines {
			if r.Code != key.line || len(r.RouteIDs) == 0 {
				continue
			}
			tt, err := openRtTimetable(gtfsTimetablePath(key.agencyID))
			if err != nil || tt == nil {
				break
			}
			if sched, err = tt.scheduledSections(ctx, r.RouteIDs); err != nil {
				log.Printf("[Speeds] timetable of %s %s: %v", key.agencyID, key.line, err)
			}
			tt.db.Close()
			break
		}
	}
	for _, p := range paths {
		l.routes = append(l.routes, newBusSpeedRoute(p, sched))
	}
	return l
}

// ---- the vehicles ----

// busFix is one reading of a vehicle.
type busFix struct {
	agencyID, line, vehicle string
	lat, lon                float64
	at                      int64 // unix s
	dir                     int   // direction the feed gives, -1 without one
}

// observe follows the vehicles of one poll. Lines not seen before are
// prepared a few at a time, on the poller's own goroutine.
func (s *busSpeedStore) observe(ctx context.Context, fixes []busFix) {
	if s == nil || len(fixes) == 0 {
		return
	}
	var need []busSpeedLineKey
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		asked := map[busSpeedLineKey]bool{}
		for _, f := range fixes {
			key := busSpeedLineKey{f.agencyID, f.line}
			if l := s.lines[key]; (l == nil || time.Since(l.at) > busSpeedReloadAfter) && !asked[key] && len(need) < busSpeedLoadsPerRun {
				asked[key] = true
				need = append(need, key)
			}
		}
	}()
	loaded := make([]*busSpeedLine, len(need))
	for i, key := range need {
		loaded[i] = loadBusSpeedLine(ctx, key)
	}
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, key := range need {
			s.lines[key] = loaded[i]
		}
		out := map[speedKey]*speedSum{}
		newest := int64(0)
		for _, f := range fixes {
			newest = max(newest, f.at)
			s.followLocked(f, out)
			s.noteAheadLocked(f)
		}
		s.forgetTracksLocked(newest)
		s.addLocked(out)
		if len(s.buses) > busSpeedMaxBuses/2 {
			for id, tr := range s.buses {
				if newest-tr.t > speedForgetSec {
					delete(s.buses, id)
				}
			}
		}
	}()
	s.save(false)
}

func (s *busSpeedStore) followLocked(f busFix, out map[speedKey]*speedSum) {
	l := s.lines[busSpeedLineKey{f.agencyID, f.line}]
	if l == nil {
		return
	}
	k := &speedTracker{speedParams: busSpeedParams, agencyID: f.agencyID}
	for i, r := range l.routes {
		if len(r.stops) < 2 {
			continue
		}
		id := f.agencyID + "|" + f.line + "|" + f.vehicle + "|" + strconv.Itoa(i)
		tr := s.buses[id]
		if tr == nil || &tr.stops[0] != &r.stops[0] || f.at-tr.t > speedForgetSec {
			if tr == nil && len(s.buses) >= busSpeedMaxBuses {
				continue
			}
			tr = &speedTrip{line: f.line, dir: r.dir, stops: r.stops, coords: r.coords, cum: r.cum}
			tr.reset()
			s.buses[id] = tr
		}
		k.advance(tr, LatLon{f.lat, f.lon}, f.at, out)
	}
}

// noteAmbSpeeds hands over the vehicles of AMB's feed, each under the
// operator it is shown as. Lines Sagalés reports itself are not in there.
func noteAmbSpeeds(ctx context.Context, snap *ambVehSnapshot, now time.Time) {
	s := busSpeedsLive.Load()
	if s == nil {
		return
	}
	var fixes []busFix
	if e := ambPrecomputedEntry(snap); e != nil {
		for i := range e.vehicles {
			v := &e.vehicles[i]
			if _, ok := busSpeedAgencies[v.agencyID]; ok && v.inCatalog && v.rawVehID != "" && v.obsAt.Equal(now) {
				fixes = append(fixes, busFix{v.agencyID, v.code, v.rawVehID, v.lat, v.lon, now.Unix(), v.dir})
			}
		}
	}
	if mp := movLive.Load(); mp != nil {
		if ms := mp.snap.Load(); ms != nil && ms.Static != nil {
			for _, id := range ms.Lines {
				code := ms.Static.Lines[id].Code
				for _, v := range snap.ByLine[ambNormLine(code)] {
					if code != "" && v.VehID != "" && v.ObservedAt.Equal(now) {
						fixes = append(fixes, busFix{movAgencyID, code, v.VehID, v.Lat, v.Lon, now.Unix(), v.Dir})
					}
				}
			}
		}
	}
	s.observe(ctx, fixes)
}

// noteSagalesSpeeds hands over the buses of one of Sagalés's lines.
func noteSagalesSpeeds(ctx context.Context, buses []sagalesBus) {
	var fixes []busFix
	for i := range buses {
		if b := &buses[i]; b.ObservedMs > 0 && b.VehicleID != "" && b.LineCode != "" && (b.Lat != 0 || b.Lon != 0) {
			fixes = append(fixes, busFix{sagalesAgencyID, b.LineCode, b.VehicleID, b.Lat, b.Lon, b.ObservedMs / 1000, b.DirID})
		}
	}
	busSpeedsLive.Load().observe(ctx, fixes)
}

// ---- the TRAM ----

type tramSpeedTrip struct {
	line      string
	dir       int
	stops     []speedStop
	predicted map[string]int64 // stop -> last predicted time
	passed    []float64
	seen      int64
}

// observeTram notes the stops a tram's update no longer lists as passed at
// the time last predicted for them.
func (s *busSpeedStore) observeTram(ctx context.Context, agencyID string, tt *rtTimetable, fm *FeedMessage, now int64) {
	if s == nil || tt == nil {
		return
	}
	s.mu.Lock()
	known := map[string]*tramSpeedTrip{}
	for id, tr := range s.trams {
		if strings.HasPrefix(id, agencyID+"|") {
			known[id] = tr
		}
	}
	s.mu.Unlock()
	out := map[speedKey]*speedSum{}
	fresh := map[string]*tramSpeedTrip{}
	for _, e := range fm.Entities {
		tu := e.TripUpdate
		if e.IsDeleted || tu == nil || tu.Trip.TripID == "" || tu.Trip.ScheduleRelationship == gtfsTripCanceled {
			continue
		}
		id := agencyID + "|" + tu.Trip.TripID
		tr := known[id]
		if tr == nil {
			var err error
			tr = &tramSpeedTrip{line: tt.tripLine(ctx, tu.Trip.TripID), dir: tt.tripDirection(ctx, tu.Trip.TripID), predicted: map[string]int64{}}
			if tr.stops, _, _, err = tt.speedTripStops(ctx, tu.Trip.TripID); err != nil {
				continue
			}
			tr.passed = make([]float64, len(tr.stops))
		}
		fresh[id] = tr
		tr.seen = now
		if len(tr.stops) == 0 || tr.line == "" || tr.dir < 0 {
			continue
		}
		listed := map[string]int64{}
		for _, st := range tu.StopTimeUpdates {
			ev := st.Departure
			if ev == nil || ev.Time == 0 {
				ev = st.Arrival
			}
			if ev != nil && ev.Time > 0 && st.StopID != "" {
				listed[st.StopID] = ev.Time
			}
		}
		if len(listed) == 0 {
			continue
		}
		for i := range tr.stops {
			stop := tr.stops[i].id
			at, was := tr.predicted[stop]
			if _, still := listed[stop]; still || !was {
				continue
			}
			delete(tr.predicted, stop)
			if math.Abs(float64(now-at)) > tramSpeedSeenSec {
				continue
			}
			tr.passed[i] = float64(at)
			if i == 0 || tr.passed[i-1] == 0 {
				continue
			}
			a, b := tr.stops[i-1], tr.stops[i]
			took := tr.passed[i] - tr.passed[i-1]
			if sum, ok := speedRun(b.along-a.along, b.dep-a.dep, took, busSpeedParams.maxMps); ok {
				addSpeed(out, speedKey{agencyID, tr.line, a.name, b.name, madridTime(at * 1000).Format("2006-01-02"), tr.dir}, sum)
			}
		}
		for stop, at := range listed {
			tr.predicted[stop] = at
		}
	}
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for id, tr := range known {
			if now-tr.seen > speedForgetSec {
				delete(s.trams, id)
			}
		}
		for id, tr := range fresh {
			s.trams[id] = tr
		}
		s.addLocked(out)
	}()
	s.save(false)
}

// ---- the report ----

// busSpeedLines is what hSpeeds needs of a line; ok is false for an unknown one.
func busSpeedLines(agencyID, line string) ([]speedLine, bool) {
	paths := busSpeedPaths(agencyID, line)
	out := make([]speedLine, 0, len(paths))
	for _, p := range paths {
		l := speedLine{dir: p.dir, headsign: p.headsign}
		for _, st := range p.stops {
			l.stops, l.at = append(l.stops, st.Name), append(l.at, LatLon{st.Lat, st.Lon})
		}
		out = append(out, l)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].dir < out[j].dir })
	return out, len(out) > 0
}
