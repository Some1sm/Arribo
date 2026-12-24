package main

// What the planner's tests ask of the search over all timetables: the journeys that
// a few rides written by hand make, and the rides a timetable has at a stop.

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

type testCall struct {
	at      int64
	leaving bool
	stop    string
}

// feedsOfRides writes the rides as the timetables of their operators: those of one
// trip are the parts of it.
func feedsOfRides(rides []railLeg, ends ...map[string]railEnd) map[string]map[string]string {
	type stop struct {
		parent   string
		lat, lon float64
	}
	stops := map[string]map[string]stop{}
	put := func(agency, id, key string, lat, lon float64) {
		if stops[agency] == nil {
			stops[agency] = map[string]stop{}
		}
		if s, ok := stops[agency][id]; ok && (s.lat != 0 || lat == 0) {
			return
		}
		if _, key, _ = strings.Cut(strings.ReplaceAll(key, "\x00", ":"), ":"); key == id {
			key = ""
		}
		stops[agency][id] = stop{key, lat, lon}
	}
	trips := map[string]map[string][]testCall{}
	lineOf := map[string]string{}
	var base int64
	for _, r := range rides {
		if base == 0 {
			ref, _ := gtfsServiceDayRef(gtfsDay(serviceNoon(time.Unix(r.Board, 0))))
			base = ref.Unix()
		}
		put(r.Agency, r.BoardStop, r.BoardKey, r.BoardLat, r.BoardLon)
		put(r.Agency, r.AlightStop, r.AlightKey, r.AlightLat, r.AlightLon)
		if trips[r.Agency] == nil {
			trips[r.Agency] = map[string][]testCall{}
		}
		trips[r.Agency][r.Trip] = append(trips[r.Agency][r.Trip], testCall{r.Board, true, r.BoardStop}, testCall{r.Alight, false, r.AlightStop})
		lineOf[r.Agency+"\x00"+r.Trip] = r.Line
	}
	for _, list := range ends {
		for _, e := range list {
			put(e.Agency, e.StopID, "", e.Lat, e.Lon)
		}
	}
	clock := func(at int64) string {
		at -= base
		return fmt.Sprintf("%02d:%02d:%02d", at/3600, at/60%60, at%60)
	}
	feeds := map[string]map[string]string{}
	for agency, byTrip := range trips {
		f := map[string]string{
			"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nX,X,http://example.com,Europe/Madrid\n",
			"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,19700101,20401231\n",
			"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\n",
			"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id\n",
			"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n",
		}
		parents := map[string]bool{}
		for _, id := range slices.Sorted(maps.Keys(stops[agency])) {
			s := stops[agency][id]
			if _, there := stops[agency][s.parent]; s.parent != "" && !there && !parents[s.parent] {
				parents[s.parent] = true
				f["stops.txt"] += fmt.Sprintf("%s,%s,%v,%v,1,\n", s.parent, s.parent, s.lat, s.lon)
			}
			f["stops.txt"] += fmt.Sprintf("%s,%s,%v,%v,0,%s\n", id, id, s.lat, s.lon, s.parent)
		}
		lines := map[string]bool{}
		for _, trip := range slices.Sorted(maps.Keys(byTrip)) {
			line, calls := lineOf[agency+"\x00"+trip], byTrip[trip]
			if !lines[line] {
				lines[line] = true
				kind := 3
				if agency == "fgc" || strings.HasPrefix(agency, "renfe") {
					kind = 2
				}
				f["routes.txt"] += fmt.Sprintf("%s,X,%s,%s,%d\n", line, line, line, kind)
			}
			f["trips.txt"] += fmt.Sprintf("%s,ALL,%s,%s,0\n", line, trip, trip)
			slices.SortStableFunc(calls, func(a, b testCall) int { return int(a.at - b.at) })
			calls = slices.CompactFunc(calls, func(a, b testCall) bool { return a == b })
			for i, seq := 0, 0; i < len(calls); i++ {
				reached, left := calls[i].at, calls[i].at
				if i+1 < len(calls) && calls[i+1].stop == calls[i].stop {
					left = calls[i+1].at
					i++
				}
				seq++
				f["stop_times.txt"] += fmt.Sprintf("%s,%s,%s,%s,%d\n", trip, clock(reached), clock(left), calls[i].stop, seq)
			}
		}
		feeds[agency] = f
	}
	return feeds
}

// journeysOfRides are the journeys the planner makes of those rides alone.
func journeysOfRides(t testing.TB, groups [][]railLeg, origins, dests map[string]railEnd, depart int64, speed, maxWalk float64, preference string) []railItin {
	t.Helper()
	rides := slices.Concat(groups...)
	if len(rides) == 0 {
		return nil
	}
	dir, feeds := t.TempDir(), feedsOfRides(rides, origins, dests)
	var ops []*netTimetable
	for _, agency := range slices.Sorted(maps.Keys(feeds)) {
		tt, _ := importRailPlanTB(t, dir, agency, feeds[agency])
		n, err := packTimetable(t.Context(), agency, tt)
		if err != nil {
			t.Fatal(err)
		}
		ops = append(ops, n)
	}
	net := newJourneyNet(ops)
	place := func(ends map[string]railEnd) *journeyPlace {
		p := &journeyPlace{stops: map[int32]railEnd{}}
		for _, k := range slices.Sorted(maps.Keys(ends)) {
			e := ends[k]
			for _, stop := range net.station(e.Agency, e.StopID) {
				p.add(net, stop, e.WalkM, railEnd{})
			}
		}
		return p
	}
	from, to := place(origins), place(dests)
	if len(from.ends) == 0 || len(to.ends) == 0 {
		return nil
	}
	rules := &rideRules{ops: make([][]*routeRule, len(ops))}
	ask := &journeyAsk{net: net, origins: from.ends, dests: to.ends, depart: depart, speed: speed,
		limit: int32(math.Ceil(effectiveRailMaxWalk(maxWalk) / railWalkDetour)), leastWalking: preference == "least_walking", rules: rules}
	store := &journeyStore{}
	for i, n := range ops {
		days, err := store.around(t.Context(), n, depart)
		if err != nil {
			t.Fatal(err)
		}
		ask.days, ask.live = append(ask.days, days), append(ask.live, nil)
		rules.ops[i] = make([]*routeRule, len(n.routes))
		for k := range n.routes {
			rule := &routeRule{line: n.routes[k].line, agency: n.agency, train: reservedTrain(n.agency, n.routes[k].line)}
			rule.twin = slices.ContainsFunc(rides, func(r railLeg) bool { return r.Unsure && r.Agency == n.agency && r.Line == rule.line })
			if rule.twin {
				rule.seen = &rideMemo{rides: map[uint64]uint8{}}
			}
			if rule.twin || rule.train {
				rules.ops[i][k] = rule
			}
		}
	}
	s := newJourneySearch(ask)
	defer s.close()
	pool := journeyPool{s: s, from: from, to: to}
	most := journeyMaxRides
	if preference == "direct_only" {
		most = 1
	}
	pool.search(t.Context(), 0, most)
	var out []railItin
	for _, o := range pool.pick(preference) {
		it, err := pool.itinerary(t.Context(), &o)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, it)
	}
	return out
}

// sureOf are the journeys without a ride to check before going.
func sureOf(itins []railItin) []railItin {
	return slices.DeleteFunc(slices.Clone(itins), func(it railItin) bool {
		return slices.ContainsFunc(it.Legs, func(l railLeg) bool { return l.Unsure || l.Holiday != 0 || reservedTrain(l.Agency, l.Line) })
	})
}

// applyLiveRailDelays are the rides as the planner sees them with what the feeds
// say now: moved by their delay, without the cancelled ones.
func applyLiveRailDelays(t *testing.T, rides []railLeg, now int64) []railLeg {
	t.Helper()
	var out []railLeg
	for _, l := range rides {
		tt, _ := importRailPlanTB(t, t.TempDir(), l.Agency, feedsOfRides([]railLeg{l})[l.Agency])
		n, err := packTimetable(t.Context(), l.Agency, tt)
		if err != nil {
			t.Fatal(err)
		}
		d, err := n.on(t.Context(), serviceNoon(time.Unix(l.Board, 0)))
		if err != nil || len(d.lanes) != 1 || d.start+int64(n.left(0, 0)) != l.Board {
			t.Fatalf("not the ride written: %v, %+v", err, d)
		}
		if live := n.liveOf(t.Context(), now).on(d, 0); live != nil {
			late, runs := live.of(0, n.left(0, 0))
			if !runs {
				continue
			}
			l.Delay = int64(late)
			l.Live = late != 0
		}
		out = append(out, l)
	}
	return out
}

// railLegsQuery are the rides of a timetable from the given stations between two
// moments (or to them), as the planner has them packed; none for a line another
// operator publishes better.
func (t *rtTimetable) railLegsQuery(ctx context.Context, agency string, stations []string, leaving bool, from, to int64) ([]railLeg, error) {
	return t.packedRides(ctx, agency, stations, true, leaving, from, to)
}

// railLegsQueryWithPlatforms are those of the given stops alone.
func (t *rtTimetable) railLegsQueryWithPlatforms(ctx context.Context, agency string, ids []string, leaving bool, from, to int64) ([]railLeg, error) {
	return t.packedRides(ctx, agency, ids, false, leaving, from, to)
}

func (t *rtTimetable) packedRides(ctx context.Context, agency string, stations []string, whole, leaving bool, from, to int64) ([]railLeg, error) {
	if len(stations) == 0 {
		return nil, nil
	}
	n, err := packTimetable(ctx, agency, t)
	if err != nil {
		return nil, err
	}
	net := newJourneyNet([]*netTimetable{n})
	at := map[int32]bool{}
	for _, id := range stations {
		for _, stop := range net.station(agency, id) {
			at[stop] = whole || net.stop(stop).id == id
		}
	}
	rules := newRideRules(ctx, net)
	var out []railLeg
	for first, day := true, serviceNoon(time.Unix(from, 0)).AddDate(0, 0, -1); first || day.Unix()-12*3600 <= to; first, day = false, day.AddDate(0, 0, 1) {
		d, err := n.on(ctx, day)
		if err != nil {
			return nil, err
		}
		for pattern := range n.patterns {
			p := &n.patterns[pattern]
			stops, line, rule := n.stopsOf(p), n.routes[p.route].line, rules.of(0, n, int32(pattern))
			if len(d.from) == 0 {
				continue
			}
			for _, lane := range d.lanes[d.from[pattern]:d.from[pattern+1]] {
				for _, trip := range lane.trips {
					for b := range stops {
						for e := b + 1; e < len(stops); e++ {
							board, alight := d.start+int64(n.left(trip, b)), d.start+int64(n.reached(trip, e))
							when, where := board, int32(stops[b])
							if !leaving {
								when, where = alight, int32(stops[e])
							}
							if !at[where] || n.left(trip, b) < 0 || n.reached(trip, e) < 0 || when < from || when > to {
								continue
							}
							mark := d.marks[p.route]
							if rule != nil {
								ok, why := rule.ride(d, n, p, trip, b, e, mark)
								if !ok || why == rideUnsure {
									continue
								}
								mark = why
							}
							x, y := net.stop(int32(stops[b])), net.stop(int32(stops[e]))
							l := railLeg{Agency: agency, Line: line, Dir: int(p.dir), Board: board, Alight: alight, Stops: e - b, Holiday: mark,
								BoardStop: x.id, BoardName: x.name, BoardKey: agency + ":" + x.key, BoardLat: x.lat, BoardLon: x.lon,
								AlightStop: y.id, AlightName: y.name, AlightKey: agency + ":" + y.key, AlightLat: y.lat, AlightLon: y.lon}
							if board == alight && distM(x.lat, x.lon, y.lat, y.lon) > instantRideM {
								continue
							}
							if err := n.nameTrip(ctx, &journeyRide{trip: trip, board: int16(b), alight: int16(e)}, &l); err != nil {
								return nil, err
							}
							out = append(out, l)
						}
					}
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b railLeg) int {
		if leaving {
			return int(a.Board - b.Board)
		}
		return int(a.Alight - b.Alight)
	})
	return out, nil
}
