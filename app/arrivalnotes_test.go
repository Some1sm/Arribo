package main

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func arrivalsForTest(t *testing.T) *arrivalCheck {
	t.Helper()
	c, saved, sample := newArrivalCheck(filepath.Join(t.TempDir(), "a.json")), arrivalsLive.Load(), arrivalSample
	arrivalsLive.Store(c)
	arrivalSample = nil
	t.Cleanup(func() { arrivalsLive.Store(saved); arrivalSample = sample })
	return c
}

func gpsTripsForTest(t *testing.T, clocks ...*gpsClock) *gpsTripStore {
	t.Helper()
	s, saved := newGpsTripStore(), gpsTripsLive.Load()
	by := &gpsClocks{map[gpsBusKey]*gpsClock{}, map[gpsTripKey]*gpsClock{}}
	for _, g := range clocks {
		by.byVehicle[gpsBusKey{g.agencyID, g.line, g.vehicle}] = g
		by.byTrip[gpsTripKey{g.source, g.trip.dayTrip.id}] = g
	}
	s.clocks.Store(by)
	gpsTripsLive.Store(s)
	t.Cleanup(func() { gpsTripsLive.Store(saved) })
	return s
}

// The board's time, the feed's own and the timetable's go side by side, by bus.
func TestFeedArrivalsAreNoted(t *testing.T) {
	c := arrivalsForTest(t)
	tt := openRailTestTimetableWith(t, map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://e.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\nB,A,B31,B31,3\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\nB,S,t1,X,0,\nB,S,t2,X,0,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n1,A,41.53,2.44,0,\n2,B,41.38,2.14,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nt1,10:00:00,10:00:00,1,1\nt1,10:20:00,10:20:00,2,2\nt2,10:30:00,10:30:00,1,1\nt2,10:50:00,10:50:00,2,2\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,0,0,20260101,20271231\n",
	})
	due := time.Date(2026, 12, 22, 10, 20, 0, 0, madrid).Unix()
	at := func(trip string, late int64) Entity {
		return Entity{TripUpdate: &TripUpdate{Trip: TripDescriptor{TripID: trip, StartDate: "20261222"}, StopTimeUpdates: []StopTimeUpdate{
			{StopID: "2", Arrival: &StopTimeEvent{Time: due + late, hasTime: true}}}}}
	}
	fm := &FeedMessage{Entities: []Entity{at("t1", 180), at("t2", 240), at("of another country", 0)}}
	p := &rtPoller{src: rtSource{AgencyID: ambAgencyID}, tt: tt}
	now := time.Unix(due+180-600, 0) // ten minutes before the feed's time
	buses := map[string]string{"t1": "7", "t2": "7"}
	p.noteFeedArrivals(context.Background(), fm, map[string]int32{"t1": 120}, buses, map[string]bool{"t1": true}, now)
	if len(c.waits) != 1 {
		t.Fatalf("waits %v: only the trip the bus runs now", c.waits)
	}
	w := c.waits[arrivalKey{ambAgencyID, "7", "2"}]
	if w == nil {
		t.Fatalf("waits %v", c.waits)
	}
	said := func(kind int) int64 { return int64(w.at[w.slot][kind]) + w.base }
	if said(0) != due+120 || said(1) != due+180 || said(3) != due {
		t.Errorf("shown %d, operator %d, timetable %d after the hour", said(0)-due, said(1)-due, said(3)-due)
	}
	// Its GPS says when it passed.
	c.passed(ambAgencyID, "7", "2", float64(due+150))
	if len(c.waits) != 0 || c.by[ambAgencyID] == nil {
		t.Error("the pass was not compared")
	}
}

// Trains and trams go by the trip, and their position tells when they passed.
func TestPassedStopsCloseTheWait(t *testing.T) {
	c := arrivalsForTest(t)
	now := time.Unix(testDay, 0)
	c.note("tram_tbx", "trip", "S2", arrivalTimes{shown: testDay + 300}, now)
	k := newSpeedTracker("tram_tbx")
	k.notePassedStops()
	k.passed(&speedTrip{id: "trip", stops: []speedStop{{id: "S1"}, {id: "S2"}}}, 1, float64(testDay+320))
	if len(c.waits) != 0 || c.by["tram_tbx"] == nil {
		t.Error("not compared")
	}
}

func TestClocksAreNoted(t *testing.T) {
	c := arrivalsForTest(t)
	p := testRoad()
	g := &gpsClock{agencyID: movVallesAgencyID, line: "L", vehicle: "9", source: gencatBusAgencyID, trip: testGpsTrip(p, "a", testDay, 0),
		usual: usualRunOf(p, nil, time.Unix(testDay, 0)), along: 10, at: testDay + 60, pace: 1}
	rubi := *g
	rubi.agencyID = rubibusAgencyID
	noteClocks([]*gpsClock{g, &rubi}, time.Unix(testDay+60, 0))
	near := c.waits[arrivalKey{movVallesAgencyID, "9", "S3"}]
	if near == nil || near.at[near.slot][0] == 0 || near.at[near.slot][0] != near.at[near.slot][2] {
		t.Fatalf("what we work out is what the board shows: %+v", near)
	}
	if own := c.waits[arrivalKey{rubibusAgencyID, "9", "S3"}]; own == nil || own.at[own.slot][0] != 0 || own.at[own.slot][2] == 0 {
		t.Errorf("Rubí's board shows its operator's: %+v", own)
	}
}

// A trip about as late as the next bus is due has lost its own, unless GPS shows one.
func TestAmbTripWithoutItsBus(t *testing.T) {
	gpsTripsForTest(t)
	p := &rtPoller{src: rtSource{AgencyID: ambAgencyID}, tt: &rtTimetable{}, ambHeadways: map[string]int64{"a": 1800, "last": 0}}
	tu := func(id string) *TripUpdate { return &TripUpdate{Trip: TripDescriptor{TripID: id}} }
	now := time.Unix(testDay+60, 0)
	ctx := context.Background()
	if !p.lostTrip(ctx, tu("a"), 1750, now) || p.lostTrip(ctx, tu("a"), 600, now) || p.lostTrip(ctx, tu("last"), 1750, now) {
		t.Error("29 minutes late on a line of every 30 is the next bus; ten late, or with no next one, is not")
	}
	road := testRoad()
	gpsTripsForTest(t, &gpsClock{agencyID: ambAgencyID, line: "L", vehicle: "1", source: ambAgencyID, trip: testGpsTrip(road, "a", testDay, 0), at: testDay + 50})
	if p.lostTrip(ctx, tu("a"), 1750, now) {
		t.Error("a bus is on it")
	}
	// Trips the feed drops are forgotten.
	p.keepHeadways(&FeedMessage{Entities: []Entity{{TripUpdate: tu("a")}}})
	if len(p.ambHeadways) != 1 || p.ambHeadways["a"] != 1800 {
		t.Errorf("headways %v", p.ambHeadways)
	}
}

func TestTripsNamedByTheFeed(t *testing.T) {
	s := gpsTripsForTest(t)
	now := time.Unix(testDay, 0)
	s.nameTrips(ambAgencyID, map[string]string{"t1": "7", "t2": "7", "t3": "8"}, now)
	if n := s.namedTrips(ambAgencyID, "7", now); len(n) != 2 || !n["t1"] || !n["t2"] {
		t.Errorf("bus 7: %v", n)
	}
	if s.namedTrips(ambAgencyID, "9", now) != nil || s.namedTrips(movAgencyID, "7", now) != nil {
		t.Error("a bus nobody names has trips")
	}
	if s.namedTrips(ambAgencyID, "7", now.Add(gpsNamedAge)) != nil {
		t.Error("the feed has stopped, and its old word still counts")
	}
	(*gpsTripStore)(nil).nameTrips(ambAgencyID, map[string]string{"t": "1"}, now)
}

// Stops out of order on a drawn path are left out; the rest keep their place.
func TestStopsInOrder(t *testing.T) {
	road := testRoad()
	coords := make([]LatLon, len(road.path))
	for i, q := range road.path {
		coords[i] = LatLon{q[0], q[1]}
	}
	at := append([]LatLon{}, coords...)
	at[3], at[7] = at[7], at[3]
	kept, along := stopsInOrder(at, coords, road.cum)
	if len(kept) != 7 {
		t.Fatalf("kept %v", kept)
	}
	for i := 1; i < len(along); i++ {
		if along[i] <= along[i-1] || kept[i] <= kept[i-1] {
			t.Errorf("not in order: %v at %v", kept, along)
		}
	}
	all := alongBetween(at, coords, road.cum, kept, along)
	for j, i := range kept {
		if all[i] != along[j] {
			t.Errorf("stop %d at %.0f, was %.0f", i, all[i], along[j])
		}
	}
	for i := 1; i < len(all); i++ {
		if all[i] < all[i-1] || math.IsInf(all[i], 0) {
			t.Errorf("a stop goes back: %v", all)
		}
	}
}
