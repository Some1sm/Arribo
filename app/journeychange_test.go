package main

// Changing: how long it takes where, and what the search makes of it.

import (
	"fmt"
	"iter"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
)

func seq64(n int64) iter.Seq[int64] {
	return func(yield func(int64) bool) {
		for i := range n {
			if !yield(i) {
				return
			}
		}
	}
}

// packOne is the net of one operator's file.
func packOne(t *testing.T, agency string, feed map[string]string) *journeyNet {
	t.Helper()
	tt, _ := importRailPlanTB(t, t.TempDir(), agency, feed)
	n, err := packTimetable(t.Context(), agency, tt)
	if err != nil {
		t.Fatal(err)
	}
	return newJourneyNet([]*netTimetable{n})
}

// changeFeed is a station X with the platforms A and B of the metro, 40 m apart, a
// bus stop S outside and another, T, 300 m away.
func changeFeed(extra map[string]string) map[string]string {
	f := map[string]string{
		"agency.txt":   "agency_id,agency_name,agency_url,agency_timezone\nX,X,http://example.com,Europe/Madrid\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20260101,20301231\n",
		"routes.txt":   "route_id,agency_id,route_short_name,route_long_name,route_type\nM1,X,M1,M1,1\nM2,X,M2,M2,1\nH1,X,H1,H1,3\n",
		"trips.txt":    "route_id,service_id,trip_id,trip_headsign,direction_id,wheelchair_accessible\nM1,ALL,m1,Z,0,1\nM2,ALL,m2,Z,0,2\nH1,ALL,h1,Z,0,\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station,wheelchair_boarding\nX,Station,41.4000,2.1000,1,,\nA,Station,41.4000,2.1000,0,X,1\nB,Station,41.4000,2.1005,0,X,2\n" +
			"E,Way in,41.4001,2.1002,2,X,\nS,Outside,41.4000,2.1008,0,,\nT,Street,41.4000,2.1044,0,,\nZ,End,41.5000,2.2000,0,,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nm1,09:00:00,09:00:00,A,1\nm1,09:10:00,09:10:00,Z,2\nm2,09:00:00,09:00:00,B,1\nm2,09:10:00,09:10:00,Z,2\n" +
			"h1,09:00:00,09:00:00,S,1\nh1,09:02:00,09:02:00,T,2\nh1,09:20:00,09:20:00,Z,3\n",
	}
	maps.Copy(f, extra)
	return f
}

func TestTheTimeToChangeDependsOnThePlace(t *testing.T) {
	between := func(net *journeyNet, a, b string) int32 {
		n := net.ops[0]
		from, to := n.stops.byID[a], n.stops.byID[b]
		sec := net.between(from, to)
		for _, w := range net.walks[net.walkFrom[from]:net.walkFrom[from+1]] {
			if w.to == to {
				sec += int32(walkSecsFor(float64(w.metres), 80))
			}
		}
		return sec
	}
	check := func(what string, net *journeyNet, want map[[2]string]int32) {
		t.Helper()
		for s := range int32(len(net.lat)) {
			walks := net.walks[net.walkFrom[s]:net.walkFrom[s+1]]
			for i, w := range walks {
				if far := distM(net.lat[s], net.lon[s], net.lat[w.to], net.lon[w.to]); (i == 0) != (w.to == s) || w.secs == 0 || far > railSamePlatformM && math.Abs(float64(w.metres)-far) > 1 {
					t.Errorf("%s: from %s, %d: %+v, %.0f m away", what, net.stop(s).id, i, w, far)
				}
			}
		}
		for pair, sec := range want {
			for _, p := range [][2]string{pair, {pair[1], pair[0]}} {
				if got := between(net, p[0], p[1]); got != sec {
					t.Errorf("%s, %s to %s: %d s, want %d", what, p[0], p[1], got, sec)
				}
			}
		}
	}
	// 67 m from A to S and 300 m from S to T, a quarter more on the ground.
	plain := packOne(t, "tmb", changeFeed(nil))
	check("no file", plain, map[[2]string]int32{
		{"A", "A"}: changeStreetSec, {"A", "B"}: railChangeSec, {"S", "S"}: changeStreetSec,
		{"A", "S"}: railChangeSec + 63, {"S", "T"}: changeStreetSec + 281})
	check("transfers", packOne(t, "tmb", changeFeed(map[string]string{
		"transfers.txt": "from_stop_id,to_stop_id,from_route_id,to_route_id,transfer_type,min_transfer_time\nA,B,,,2,420\nS,T,H1,H1,2,900\n"})),
		map[[2]string]int32{{"A", "B"}: 420, {"S", "T"}: changeStreetSec + 281})
	check("pathways", packOne(t, "tmb", changeFeed(map[string]string{
		"pathways.txt": "pathway_id,from_stop_id,to_stop_id,pathway_mode,is_bidirectional,traversal_time\n1,A,E,2,1,100\n2,E,B,1,1,250\n"})),
		map[[2]string]int32{{"A", "B"}: 350})
	never := packOne(t, "tmb", changeFeed(map[string]string{"transfers.txt": "from_stop_id,to_stop_id,transfer_type\nA,B,3\n"}))
	a, b := never.ops[0].stops.byID["A"], never.ops[0].stops.byID["B"]
	for _, w := range never.walks[never.walkFrom[a]:never.walkFrom[a+1]] {
		if w.to == b {
			t.Error("a change the file rules out is offered")
		}
	}
	// A long-distance train wants one there before.
	ld := packOne(t, renfeLDAgencyID, changeFeed(nil))
	check("booked", ld, map[[2]string]int32{{"A", "B"}: railChangeSec + bookedExtraSec})
}

func TestImportKeepsWhatTheFileSaysOfAccess(t *testing.T) {
	net := packOne(t, "tmb", changeFeed(map[string]string{
		"pathways.txt": "pathway_id,from_stop_id,to_stop_id,pathway_mode,is_bidirectional,traversal_time\n1,A,E,2,1,100\n2,E,B,1,1,250\n3,A,E,5,1,300\n"}))
	db := net.ops[0].tt.db
	for query, want := range map[string]string{
		`SELECT group_concat(stop_id || COALESCE(wheelchair, '?'), ' ') FROM (SELECT * FROM stops ORDER BY stop_id)`: "A1 B2 E? S? T? X? Z?",
		`SELECT group_concat(trip_id || COALESCE(wheelchair, '?'), ' ') FROM (SELECT * FROM trips ORDER BY trip_id)`: "h1? m11 m22",
		// The lift takes longer than the stairs: 350 s with them, and a way without.
		`SELECT group_concat(from_stop_id || to_stop_id || sec || ':' || stepfree, ' ') FROM (SELECT * FROM changes ORDER BY from_stop_id)`: "AB350:1 BA350:1",
	} {
		var got string
		if err := db.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %q (%v), want %q", query, got, err, want)
		}
	}
}

// After the last quick train a slow way is still an answer, though the search first
// looked no further than the quick one.
func TestJourneysSlowerWaysLater(t *testing.T) {
	t0 := dayAt(2026, 12, 22, 21, 0).Unix()
	got := journeysOfRides(t, [][]railLeg{{
		rideOf("tmb", "quick", "R1", "A", "C", t0+600, t0+2400),
		rideOf("tmb", "slow1", "H1", "A", "B", t0+3600, t0+5400),
		rideOf("tmb", "slow2", "H2", "B", "C", t0+5700, t0+8700),
	}}, endsAt("tmb", "A"), endsAt("tmb", "C"), t0, 80, 2000, "fastest")
	if trips := tripsOf(got); len(trips) != 2 || trips[0] != "quick" || trips[1] != "slow1 slow2" {
		t.Fatalf("got %v", trips)
	}
}

// A bus that lets nobody on at the first stop can still be taken at the second.
func TestBoardNextKeepsTheOtherStop(t *testing.T) {
	first, second := riding{trip: 1, place: 1, metres: 0, board: 0, leaves: 10}, riding{trip: 1, place: 1, metres: 50, board: 1, leaves: 70}
	if on := boardNext([]riding{first}, second, false); len(on) != 1 {
		t.Fatalf("got %+v", on)
	}
	if on := boardNext([]riding{first}, second, true); len(on) != 2 {
		t.Fatalf("got %+v", on)
	}
}

// The answer says when the next one leaves, and the last one of the day that still
// makes its change.
func TestJourneysSayTheNextAndTheLast(t *testing.T) {
	t0 := dayAt(2026, 12, 22, 9, 0).Unix()
	var rides []railLeg
	for i := range int64(5) { // the last bus has no train any more
		rides = append(rides, rideOf("tmb", fmt.Sprint("bus", i), "H1", "A", "B", t0+3600*i, t0+3600*i+600))
	}
	for i := range int64(4) {
		rides = append(rides, rideOf("tmb", fmt.Sprint("train", i), "R1", "B", "C", t0+3600*i+900, t0+3600*i+2000))
	}
	got := journeysOfRides(t, [][]railLeg{rides}, endsAt("tmb", "A"), endsAt("tmb", "C"), t0+3000, 80, 2000, "fastest")
	if len(got) == 0 || got[0].Legs[0].Trip != "bus1" {
		t.Fatalf("got %v", tripsOf(got))
	}
	it := got[0]
	if it.Next == nil || *it.Next != (railAround{t0 + 7200, t0 + 9200}) {
		t.Errorf("next: %+v", it.Next)
	}
	if it.Last == nil || *it.Last != (railAround{t0 + 10800, t0 + 12800}) {
		t.Errorf("last: %+v", it.Last)
	}
	final := journeysOfRides(t, [][]railLeg{rides}, endsAt("tmb", "A"), endsAt("tmb", "C"), t0+10000, 80, 2000, "fastest")
	if len(final) != 1 || final[0].Next != nil || final[0].Last == nil || final[0].Last.Leave != final[0].Legs[0].Board {
		t.Errorf("the last one: %+v", final)
	}
	if o := railItinJSON(final[0], t0+10000, t0, 80); o.Get("isLast") != true || o.Has("nextOne") || len(o.Arr("connections")) != 1 {
		t.Errorf("%s", toJSON(o))
	}
}

func TestAtRiskOnlyWhenLateAndTight(t *testing.T) {
	for _, c := range []struct {
		late, between, need int64
		want                bool
	}{{0, 180, 180, false}, {180, 240, 180, true}, {180, 900, 180, false}, {60, 200, 180, false}} {
		if got := atRisk(c.late, c.between, c.need); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	o := connection(nil, 250, 180, 180, &railNext{Line: "R1", Leave: 1800000000, Arrive: 1800000600})
	if got := string(toJSON(o)); got != `{"walk":null,"minutes":4,"seconds":250,"needSeconds":180,"atRisk":true,"lateMinutes":3,"next":{"lineCode":"R1","lineColor":null,"departAt":"2027-01-15T08:00:00.000Z","arrivalAt":"2027-01-15T08:10:00.000Z"}}` {
		t.Error(got)
	}
}

// A train three minutes late and a bus four after it. The way on for who misses the
// bus is another one, from the stop round the corner.
func TestTheWayOnCanStartAtAnotherStop(t *testing.T) {
	feed := changeFeed(map[string]string{
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nM1,X,M1,M1,1\nH1,X,H1,H1,3\nH2,X,H2,H2,3\n",
		"trips.txt":  "route_id,service_id,trip_id,trip_headsign,direction_id\nM1,ALL,m1,X,0\nH1,ALL,h1,Z,0\nH1,ALL,h2,Z,0\nH2,ALL,k1,Z,0\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nO,Start,41.3000,2.0000,0,\nA,Station,41.4000,2.1000,0,\n" +
			"S,Outside,41.4000,2.1008,0,\nT,Street,41.4000,2.1036,0,\nZ,End,41.5000,2.2000,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nm1,10:05:00,10:05:00,O,1\nm1,10:20:00,10:20:00,A,2\n" +
			"h1,10:29:00,10:29:00,S,1\nh1,10:50:00,10:50:00,Z,2\nh2,12:00:00,12:00:00,S,1\nh2,12:20:00,12:20:00,Z,2\nk1,10:45:00,10:45:00,T,1\nk1,11:10:00,11:10:00,Z,2\n",
	})
	plan := func(feed map[string]string) *Obj {
		k := setupRailPlanTestEnv(t, "tmb", feed)
		now := dayAt(2026, 5, 12, 10, 0)
		p := &rtPoller{src: rtSource{AgencyID: "tmb"}}
		p.snap.Store(&rtSnapshot{AgencyID: "tmb", FetchedAt: now, TripsFetchedAt: now, FeedTimestamp: uint64(now.Unix()), TripFeedTimestamp: uint64(now.Unix()),
			TripVehicles: map[string]string{"m1": "v"}, TripDelays: map[string]int32{"m1": 240}})
		pollers := []*rtPoller{p}
		prev, clock := rtLivePollers.Swap(&pollers), railPlanNow
		railPlanNow = func() int64 { return now.Unix() }
		defer func() { rtLivePollers.Store(prev); railPlanNow = clock }()
		res, err := k.railPlanOp(t.Context(), O("from", O("typed", "Start", "name", "Start"), "to", O("typed", "End", "name", "End"),
			"departUnix", float64(now.Unix()), "walkingSpeed", 80.0, "maxWalkingDistance", 2000.0, "preference", "fastest"))
		if err != nil {
			t.Fatal(err)
		}
		list := res.(*Obj).Arr("itineraries")
		if len(list) == 0 || len(list[0].(*Obj).Arr("connections")) != 1 {
			t.Fatalf("%s", toJSON(res))
		}
		return list[0].(*Obj).Arr("connections")[0].(*Obj)
	}
	c := plan(feed)
	if next := c.ObjAt("next"); c.Get("atRisk") != true || next == nil || next.Str("lineCode") != "H2" || next.Str("departAt") != isoString(dayAt(2026, 5, 12, 10, 45).UnixMilli()) {
		t.Errorf("%s", toJSON(c))
	}
	// Looked for, and there is none: it says so. Nobody looked: it says nothing.
	feed["stop_times.txt"] = strings.Join(strings.SplitAfter(feed["stop_times.txt"], "\n")[:5], "")
	if c = plan(feed); c.Get("atRisk") != true || !c.Has("next") || c.Get("next") != nil {
		t.Errorf("%s", toJSON(c))
	}
	if c = connection(nil, 250, 180, 180, notSought); c.Has("next") {
		t.Errorf("%s", toJSON(c))
	}
}

// The bus that comes after a late one of Mataró's is the next of the timetable, even
// when the late one passes when it was due.
func TestTheNextBusInMataroIsTheNextOfTheTimetable(t *testing.T) {
	loadTestSchedules(t)
	net := cityNet()
	if net == nil {
		t.Fatal("no timetable")
	}
	depart := dayAt(2026, 12, 22, 9, 0)
	n := net.ops[0]
	days, err := (&journeyStore{}).around(t.Context(), n, depart.Unix())
	if err != nil {
		t.Fatal(err)
	}
	s := &journeySearch{ask: &journeyAsk{net: net, days: [][]*netDay{days}, depart: depart.Unix(), speed: 80, live: []*netLive{nil}, rules: &rideRules{ops: make([][]*routeRule, 1)}}, speed: 80}
	p := &n.patterns[0]
	stops := n.stopsOf(p)
	ride := sameRide{route: p.route, from: stops[0], to: stops[len(stops)/2]}
	var at []rideTime
	ride.times(s, func(r rideTime) {
		if r.leaves > 600 && r.leaves < 3*3600 {
			at = append(at, r)
		}
	})
	slices.SortFunc(at, func(a, b rideTime) int { return int(a.leaves - b.leaves) })
	if len(at) < 3 {
		t.Fatalf("%d trips", len(at))
	}
	clock := func(sec int32) string { return isoString((depart.Unix() + int64(sec)) * 1000) }
	for _, late := range []int32{at[1].leaves - at[0].leaves + 60, -180, 0} {
		leg := O("lineCode", n.routes[p.route].line, "fromStop", O("id", n.stops.all[ride.from].id), "toStop", O("id", n.stops.all[ride.to].id),
			"boardAt", clock(at[0].leaves+late), "alightAt", clock(at[0].arrive+late), "isRealTime", true)
		setLate(leg, int64(late))
		it := O("legs", []any{leg})
		addCityAround(O("itineraries", []any{it}), float64(depart.UnixMilli()))
		if next := it.ObjAt("nextOne"); next == nil || next.Str("departAt") != clock(at[1].leaves) {
			t.Errorf("%d s late: %s, want %s", late, toJSON(it.Get("nextOne")), clock(at[1].leaves))
		}
	}
}
