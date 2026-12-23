package main

// What the notices that could be read (noticeread.go) change: which rides go
// through a closed section or call at a closed stop, and what a stop's page says.
// The times themselves are never touched: a ride is marked, with the notice.

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"arribo/internal/sqlitec"
)

// Kinds of ride that a notice says do not run as the timetable has them.
const (
	rideSection = "section"    // trains through a closed section
	rideNoStop  = "stopClosed" // it calls at a stop that is closed
)

const (
	// noticeOpenDays is how far ahead a notice without an end is believed.
	noticeOpenDays = 30
	// A station of a notice is one of the line's when the track passes this near.
	sectionStationM = 1500
	// Less than this in common with a closed section is the station at its end.
	sectionOverlapM = 500
)

// inForce is whether the notice is about that moment.
func (r noticeRead) inForce(a *railAlert, at int64) bool {
	if noticeIsOver(r, at) || at < r.since || !railAlertActive(a, at) {
		return false
	}
	open := r.until == 0 && !slices.ContainsFunc(a.Periods, func(p TimeRange) bool { return p.End != 0 })
	return !open || at < nowMs()/1000+noticeOpenDays*86400
}

type readAlert struct {
	*railAlert
	noticeRead
}

// noticeIndex is what the notices of all operators say of each line.
type noticeIndex struct {
	from  map[string]*[]railAlert // the lists it was made of
	read  map[*railAlert]noticeRead
	lines map[string][]readAlert                // agency and line -> those about stops or sections
	shut  map[string]map[string][]readAlert     // agency and line -> closed stop
	track map[string]map[string][]*trackClosure // agency -> line, see tracks
	of    map[string]*rtTimetable               // the timetable each track was read from
}

var noticeCache struct {
	sync.Mutex
	*noticeIndex
}

// alertLists are the notices of every operator, by noticeAgency.
func alertLists() map[string]*[]railAlert {
	lists := map[string]*[]railAlert{}
	if l := movAlertsLive.Load(); l != nil {
		lists[movFamily] = l
	}
	if pp := rtLivePollers.Load(); pp != nil {
		for _, p := range *pp {
			if l := p.alerts.Load(); l != nil {
				lists[p.src.AgencyID] = l
			}
		}
	}
	return lists
}

func sameAlertLists(a, b map[string]*[]railAlert) bool {
	if len(a) != len(b) {
		return false
	}
	for k, l := range a {
		if b[k] != l {
			return false
		}
	}
	return true
}

func noticeKey(agency, line string) string { return noticeAgency(agency) + "\x00" + ambNormLine(line) }

func notices() *noticeIndex {
	lists := alertLists()
	noticeCache.Lock()
	defer noticeCache.Unlock()
	if x := noticeCache.noticeIndex; x != nil && sameAlertLists(lists, x.from) {
		return x
	}
	x := &noticeIndex{from: lists, read: map[*railAlert]noticeRead{}, lines: map[string][]readAlert{},
		shut: map[string]map[string][]readAlert{}, track: map[string]map[string][]*trackClosure{}, of: map[string]*rtTimetable{}}
	for agency, l := range lists {
		for i := range *l {
			a := &(*l)[i]
			r := readNotice(a)
			x.read[a] = r
			if r.over || r.kind != noticeClosed && r.kind != noticeMoved && r.kind != noticeSection {
				continue
			}
			for _, line := range a.Lines {
				k := noticeKey(agency, line)
				if slices.ContainsFunc(x.lines[k], func(o readAlert) bool { return o.railAlert == a }) {
					continue // "C-10" and "C10"
				}
				x.lines[k] = append(x.lines[k], readAlert{a, r})
				if len(a.Stops) == 0 {
					continue // its stops are names: two of the line can have the same one
				}
				for _, id := range r.closed {
					if x.shut[k] == nil {
						x.shut[k] = map[string][]readAlert{}
					}
					x.shut[k][id] = append(x.shut[k][id], readAlert{a, r})
				}
			}
		}
	}
	noticeCache.noticeIndex = x
	return x
}

// readOf is a notice as read, from the index when it is there.
func (x *noticeIndex) readOf(a *railAlert) noticeRead {
	if r, ok := x.read[a]; ok {
		return r
	}
	return readNotice(a)
}

// noticeLineOf is the operator whose notices are about a line: the Generalitat
// publishes lines of others.
func noticeLineOf(agency, line string) (string, bool) {
	if agency != gencatBusAgencyID {
		return agency, true
	}
	dedup := getBusDedupSnapshot()
	if dedup == nil {
		return "", false
	}
	of := dedup.byAgency[agency][line]
	return of, of != ""
}

// ---- sections without trains ----

// trackClosure is a notice's closed sections on the trains of one line. Its buses
// are left out: they are what runs instead, and the timetable has them.
type trackClosure struct {
	readAlert
	trains map[string]*closedTrack // by trip
}

type closedTrack struct {
	stops  map[string]float64 // metres along the track
	closed [][2]float64
	end    float64
}

// crosses is whether a train goes through a closed section between two stops; an
// empty one is the end of its journey.
func (c *trackClosure) crosses(trip, board, alight string) bool {
	t := c.trains[trip]
	if t == nil {
		return false
	}
	from, ok := t.stops[board]
	to, known := t.stops[alight]
	if alight == "" {
		to, known = t.end, true
	}
	return ok && known && slices.ContainsFunc(t.closed, func(s [2]float64) bool {
		return min(max(from, to), s[1])-max(min(from, to), s[0]) > sectionOverlapM
	})
}

// tracks are the lines of a timetable with trains through a closed section.
func (x *noticeIndex) tracks(ctx context.Context, agency string, tt *rtTimetable) map[string][]*trackClosure {
	if tt == nil || x.from[noticeAgency(agency)] == nil {
		return nil
	}
	noticeCache.Lock()
	out, known := x.track[agency]
	known = known && x.of[agency] == tt
	noticeCache.Unlock()
	if known {
		return out
	}
	out = map[string][]*trackClosure{}
	for k, list := range x.lines {
		of, line, _ := strings.Cut(k, "\x00")
		if of != noticeAgency(agency) {
			continue
		}
		for _, a := range list {
			if len(a.sections) == 0 {
				continue
			}
			trains, err := closedTracks(ctx, agency, line, tt, a.noticeRead)
			if err != nil {
				return nil // asked for again by the next search
			}
			if len(trains) > 0 {
				out[line] = append(out[line], &trackClosure{a, trains})
			}
		}
	}
	noticeCache.Lock()
	x.track[agency], x.of[agency] = out, tt
	noticeCache.Unlock()
	return out
}

func closedTracks(ctx context.Context, agency, line string, tt *rtTimetable, r noticeRead) (map[string]*closedTrack, error) {
	stations, err := railStopsOf(ctx, agency, tt)
	if err != nil {
		return nil, err
	}
	trips, onShape := map[string]string{}, map[string]string{} // trip -> shape, shape -> one of its trips
	err = eachRow(ctx, tt.db, `SELECT t.trip_id, t.shape_id, COALESCE(NULLIF(r.short_name, ''), r.route_id)
	  FROM routes r JOIN trips t ON t.route_id = r.route_id
	  WHERE COALESCE(r.route_type, 3) IN (0, 1, 2) AND COALESCE(t.shape_id, '') != ''
	    AND LOWER(REPLACE(COALESCE(NULLIF(r.short_name, ''), r.route_id), '-', '')) = ?`, []any{line}, func(w *sqlitec.Row) bool {
		trip, shape := strings.Clone(w.Text(0)), strings.Clone(w.Text(1))
		trips[trip], onShape[shape] = shape, trip
		return true
	})
	if err != nil {
		return nil, err
	}
	// Every stop of the line, whichever the train: some skip a few.
	stops := map[string]LatLon{}
	err = eachRow(ctx, tt.db, `SELECT DISTINCT st.stop_id FROM routes r JOIN trips t ON t.route_id = r.route_id
	    JOIN stop_times st ON st.trip_id = t.trip_id
	  WHERE LOWER(REPLACE(COALESCE(NULLIF(r.short_name, ''), r.route_id), '-', '')) = ?`, []any{line}, func(w *sqlitec.Row) bool {
		s := stations.stop(strings.Clone(w.Text(0)))
		stops[s.id] = LatLon{s.lat, s.lon}
		return true
	})
	if err != nil {
		return nil, err
	}
	shapes := map[string]*closedTrack{}
	for shape := range onShape {
		var coords []LatLon
		err := eachRow(ctx, tt.db, `SELECT lat, lon FROM shapes WHERE shape_id = ? ORDER BY seq`, []any{shape}, func(w *sqlitec.Row) bool {
			coords = append(coords, LatLon{w.Float(0), w.Float(1)})
			return true
		})
		if err != nil {
			return nil, err
		}
		if len(coords) < 2 {
			continue
		}
		cum := cumulativeM(coords)
		t := &closedTrack{stops: map[string]float64{}, end: cum[len(cum)-1]}
		between := func(s [2]string) ([2]float64, bool) {
			a, okA := stationAlong(stations, s[0], coords, cum)
			b, okB := stationAlong(stations, s[1], coords, cum)
			return [2]float64{min(a, b), max(a, b)}, okA && okB
		}
		for _, s := range r.sections {
			if at, ok := between(s); ok {
				t.closed = append(t.closed, at)
			}
		}
		for _, s := range r.open {
			at, ok := between(s)
			if !ok {
				t.closed = nil // where its trains run is not known
				break
			}
			t.closed = withoutPart(t.closed, at)
		}
		if len(t.closed) == 0 {
			continue
		}
		for id, p := range stops {
			if along, d := nearestAlong(p, coords, cum, 0, t.end); d < sectionOverlapM {
				t.stops[id] = along
			}
		}
		shapes[shape] = t
	}
	for trip, shape := range trips {
		if shapes[shape] == nil {
			delete(trips, trip)
		}
	}
	out := make(map[string]*closedTrack, len(trips))
	for trip, shape := range trips {
		out[trip] = shapes[shape]
	}
	return out, nil
}

// withoutPart takes a stretch out of the others.
func withoutPart(from [][2]float64, part [2]float64) (out [][2]float64) {
	for _, s := range from {
		for _, left := range [][2]float64{{s[0], min(s[1], part[0])}, {max(s[0], part[1]), s[1]}} {
			if left[1] > left[0] {
				out = append(out, left)
			}
		}
	}
	return out
}

// stationAlong is where a track passes the station with that name. A shortened
// name ("El Prat") is good when only one station by the track begins with it.
func stationAlong(stations *railStops, name string, coords []LatLon, cum []float64) (float64, bool) {
	want := stopNameWords(name)
	if want == "" {
		return 0, false
	}
	at, places, exact := 0.0, map[string]bool{}, false
	for _, s := range stations.all {
		have := stopNameWords(s.name)
		same := have == want
		if !same && (exact || !strings.HasPrefix(have, want+" ")) {
			continue
		}
		along, d := nearestAlong(LatLon{s.lat, s.lon}, coords, cum, 0, cum[len(cum)-1])
		if d > sectionStationM {
			continue
		}
		if same && !exact {
			exact = true
			clear(places)
		}
		at = along
		places[s.key] = true
	}
	return at, len(places) == 1
}

// ---- rides ----

// lineShut is what the notices say of the rides of one line; nil when nothing.
type lineShut struct {
	stops  map[string][]readAlert
	tracks []*trackClosure
}

func (x *noticeIndex) shutLine(agency, line string, tracks map[string][]*trackClosure) *lineShut {
	of, ok := noticeLineOf(agency, line)
	if !ok {
		return nil
	}
	s := lineShut{stops: x.shut[noticeKey(of, line)], tracks: tracks[ambNormLine(line)]}
	if s.stops == nil && s.tracks == nil {
		return nil
	}
	return &s
}

// ride is why a ride does not run as in the timetable, and the notice that says
// so; no alight is the end of the trip's journey.
func (s *lineShut) ride(trip, board, alight string, at int64) (string, *railAlert) {
	if s == nil {
		return "", nil
	}
	for _, c := range s.tracks {
		if c.crosses(trip, board, alight) && c.inForce(c.railAlert, at) {
			return rideSection, c.railAlert
		}
	}
	for _, id := range []string{board, alight} {
		for _, a := range s.stops[id] {
			if a.inForce(a.railAlert, at) {
				return rideNoStop, a.railAlert
			}
		}
	}
	return "", nil
}

// shutRide is ride for one that is about to be shown.
func shutRide(ctx context.Context, agency, line, trip, board, alight string, at int64) (string, *railAlert) {
	x := notices()
	tt, _ := sharedRailTT.get(agency)
	return x.shutLine(agency, line, x.tracks(ctx, agency, tt)).ride(trip, board, alight, at)
}

func (a *railAlert) noteOf(kind string, at int64) *Obj {
	n := a.note(serviceNoon(time.Unix(at, 0)))
	n.Set("kind", kind)
	n.Set("lang", strOrNil(noticeLang(noticeNorm(n.Str("title")), a.Lang)))
	return n
}

// replacementBus is whether a trip of a train line is a bus in the timetable: what
// Renfe does where the track is closed.
func replacementBus(ctx context.Context, agency, trip string) bool {
	if trip == "" || agency != "renfe_rodalies" && agency != "fgc" {
		return false
	}
	tt, _ := sharedRailTT.get(agency)
	if tt == nil {
		return false
	}
	return tt.lookupString(ctx, "B\x00"+trip, `SELECT CASE WHEN r.route_type = 3 AND EXISTS (
	    SELECT 1 FROM routes o WHERE o.short_name = r.short_name AND o.route_type IN (0, 1, 2)) THEN 'bus' ELSE '' END
	  FROM trips t JOIN routes r ON r.route_id = t.route_id WHERE t.trip_id = ? LIMIT 1`, trip) == "bus"
}

// ---- stops ----

// Of a stop: closed, moved, or named by a notice that says more than we can read.
const noticeAffected = "affected"

// stopNotices are the notices that say a stop of a line is closed or moved. By
// name, when the operator gives no ids, it can be the one across the street: then
// it is only said that there is a notice.
func stopNotices(agency, line, stopID, stopName string, at int64) []any {
	of, ok := noticeLineOf(agency, line)
	if !ok {
		return nil
	}
	var out []any
	for _, a := range notices().lines[noticeKey(of, line)] {
		if a.kind == noticeSection || !a.inForce(a.railAlert, at) {
			continue
		}
		kind := ""
		switch {
		case len(a.Stops) == 0:
			name := stopNameWords(stopName)
			if name != "" && slices.ContainsFunc(append(slices.Clone(a.closed), a.moved...), func(n string) bool { return stopNameWords(n) == name }) {
				kind = noticeAffected
			}
		case agency != of:
			// The ids are the operator's own, not the Generalitat's.
		case slices.Contains(a.closed, stopID):
			kind = noticeClosed
		case slices.Contains(a.moved, stopID):
			kind = noticeMoved
		case slices.ContainsFunc(a.Stops, func(s railAlertStop) bool { return s.ID == stopID }):
			kind = noticeAffected
		}
		if kind == "" {
			continue
		}
		out = append(out, O("id", a.ID, "kind", kind, "stopId", stopID, "stopName", stopName,
			"title", strOrNil(firstNonEmpty(a.Header, a.Description)), "text", strOrNil(a.Description),
			"lang", strOrNil(a.lang), "url", strOrNil(a.URL)))
	}
	return out
}

// addStopNotices tells a stop's board what the notices say of the stop, and of
// the trains it shows.
func addStopNotices(ctx context.Context, board *Obj, agency, line, stopID, stopName string, now time.Time) {
	if board == nil {
		return
	}
	if list := stopNotices(agency, line, stopID, stopName, now.Unix()); len(list) > 0 {
		board.Set("stopNotices", list)
	}
	x := notices()
	tt, _ := sharedRailTT.get(agency)
	for _, r := range board.Arr("departures") {
		if d, _ := r.(*Obj); d != nil && replacementBus(ctx, agency, d.Str("tripId")) {
			d.Set("replacementBus", true)
		}
	}
	tracks := x.tracks(ctx, agency, tt)[ambNormLine(line)]
	if len(tracks) == 0 || board.Has("holiday") {
		return
	}
	// The operator's note is of the whole board; when only some of its trains go
	// that far, those are marked.
	shut, some := &lineShut{tracks: tracks}, false
	var through []*Obj
	var notice *railAlert
	for _, r := range board.Arr("departures") {
		d, _ := r.(*Obj)
		if d == nil {
			continue
		}
		if kind, a := shut.ride(d.Str("tripId"), stopID, "", now.Unix()); kind != "" && !truthy(d.Get("isRealTime")) {
			through, notice = append(through, d), a
		} else {
			some = true
		}
	}
	if notice == nil {
		return
	}
	note := notice.noteOf(rideSection, now.Unix())
	if some {
		note.Set("some", true)
		for _, d := range through {
			d.Set("mayNotRun", true)
		}
	}
	board.Set("holiday", note)
}
