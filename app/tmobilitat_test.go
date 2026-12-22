package main

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

// Two trips of a line 20 minutes apart, on a straight road of 5 stops: TMB
// gives the time of the first, the third and the last only.
func runTestTimetable(t *testing.T, agencyID, line, agency string) *rtTimetable {
	t.Helper()
	var stops, times strings.Builder
	stops.WriteString("stop_id,stop_name,stop_lat,stop_lon\n")
	times.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	for i := 0; i < 5; i++ {
		fmt.Fprintf(&stops, "S%d,Plaça %d,%.4f,2.1000\n", i+1, i+1, 41.4+0.005*float64(i))
		for trip, start := range map[string]int{"A": 10 * 60, "B": 10*60 + 20} {
			at := ""
			if i%2 == 0 {
				at = fmt.Sprintf("%02d:%02d:00", (start+2*i)/60, (start+2*i)%60)
			}
			fmt.Fprintf(&times, "%s,%s,%s,S%d,%d\n", trip, at, at, i+1, i+1)
		}
	}
	tt, _ := importTestTimetable(t, agencyID, map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nAG," + agency + ",http://x,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,AG," + line + ",A - B,3\n",
		"stops.txt":      stops.String(),
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nSVC,1,1,1,1,1,1,1,20200101,20351231\n",
		"trips.txt":      "route_id,service_id,trip_id,direction_id,trip_headsign\nR1,SVC,A,0,Final\nR1,SVC,B,0,Final\n",
		"stop_times.txt": times.String(),
	})
	return tt
}

func tmobTestFeed(now time.Time, trip, date string, calls map[uint32]time.Time) *FeedMessage {
	tu := &TripUpdate{Trip: TripDescriptor{TripID: trip, StartDate: date}}
	for seq := uint32(1); seq <= 5; seq++ {
		if at, ok := calls[seq]; ok {
			tu.StopTimeUpdates = append(tu.StopTimeUpdates, StopTimeUpdate{StopSequence: seq, hasStopSequence: true, Arrival: &StopTimeEvent{Time: at.Unix(), hasTime: true}})
		}
	}
	return &FeedMessage{Header: FeedHeader{Timestamp: uint64(now.Unix())}, Entities: []Entity{
		{ID: "1", TripUpdate: tu}, {ID: "2", TripUpdate: &TripUpdate{Trip: TripDescriptor{TripID: "AMB_1", StartDate: date}}},
		{ID: "3", TripUpdate: &TripUpdate{Trip: TripDescriptor{TripID: "TMB_unknown", StartDate: date}}},
	}}
}

func TestTmobPlacesTMBBuses(t *testing.T) {
	tt := runTestTimetable(t, tmbAgencyID, "V15", "TMB")
	at := func(h, m, s int) time.Time { return time.Date(2026, 12, 22, h, m, s, 0, madrid) }
	c := &tmobClient{}
	c.book.use(tt)
	see := func(now time.Time, trip string, calls map[uint32]time.Time) []feedBus {
		t.Helper()
		snap, err := c.read(context.Background(), tmobTestFeed(now, trip, "20261222", calls), now)
		if err != nil {
			t.Fatal(err)
		}
		c.snap.Store(snap)
		return c.buses("V15", "both", now)
	}

	// Trip A, 10:00 to 10:08; stop 2 has no time of its own: 10:02 by distance.
	// Due there at 10:05, it is 3 minutes late, and a minute from it half way.
	now := at(10, 4, 0)
	buses := see(now, "TMB_A", map[uint32]time.Time{2: at(10, 5, 0), 3: at(10, 7, 0)})
	if len(buses) != 1 {
		t.Fatalf("%d buses", len(buses))
	}
	b := buses[0]
	if math.Abs(b.lat-41.4025) > 1e-4 || b.delayMins != 3.0 || b.next.ID != "S2" || b.etaSec != 60 || b.bearing > 1 {
		t.Errorf("half way to the second stop, 3 min late: %+v next %+v", b, b.next)
	}
	o := b.toJSON(nil, now)
	if o.Get("isEstimated") != true || o.Get("isRealTime") != false || o.Get("vehicleRef") != nil || o.Get("positionSource") != "tmb_stop_predictions" || o.Get("delayStatus") != "on_time" {
		t.Errorf("an estimated bus: %s", toJSON(o))
	}
	// It goes on between two answers.
	if later := c.buses("V15", "0", at(10, 6, 0)); len(later) != 1 || math.Abs(later[0].lat-41.4075) > 1e-4 {
		t.Errorf("a minute past the second stop: %+v", later)
	}
	if got := c.buses("V15", "1", now); len(got) != 0 {
		t.Errorf("it runs the other way: %+v", got)
	}
	if got := c.buses("", "both", now.Add(tmobMaxAge+time.Minute)); len(got) != 0 {
		t.Errorf("an old file still draws %d buses", len(got))
	}

	// Only a later stop is listed: the timetable says how far back it is.
	if got := see(now, "TMB_A", map[uint32]time.Time{4: at(10, 8, 0)}); len(got) != 1 || math.Abs(got[0].lat-41.405) > 1e-4 {
		t.Errorf("4 minutes before the fourth stop: %+v", got)
	}
	// Nothing to draw before it leaves, nor from a stop too far ahead.
	if got := see(at(9, 50, 0), "TMB_A", map[uint32]time.Time{1: at(10, 0, 0), 2: at(10, 2, 0)}); len(got) != 0 {
		t.Errorf("it has not left: %+v", got)
	}
	// 17 minutes late is where the next bus should be: no delay is given.
	if got := see(at(10, 18, 0), "TMB_A", map[uint32]time.Time{2: at(10, 19, 0)}); len(got) != 1 || got[0].delayMins != nil {
		t.Errorf("it could be the next bus: %+v", got)
	}
	if n := len(c.book.trips); n != 2 { // A and the unknown one
		t.Errorf("%d trips kept", n)
	}
}

func TestOutsideDelaysReachTheStopBoards(t *testing.T) {
	tt := runTestTimetable(t, tmbAgencyID, "V15", "TMB")
	now := time.Date(2026, 12, 22, 10, 4, 0, 0, madrid)
	c := &tmobClient{}
	c.book.use(tt)
	snap, err := c.read(context.Background(), tmobTestFeed(now, "TMB_A", "20261222", map[uint32]time.Time{2: now.Add(time.Minute)}), now)
	if err != nil {
		t.Fatal(err)
	}
	c.snap.Store(snap)
	tmobLive.Store(c)
	defer tmobLive.Store(nil)
	s := &rtSnapshot{AgencyID: tmbAgencyID}
	s.addOutsideDelays(now)
	aimed := time.Date(2026, 12, 22, 10, 8, 0, 0, madrid)
	sched := []any{O("tripId", "A", "headsign", "Final", "directionId", 0.0, "departUnix", float64(aimed.Unix())),
		O("tripId", "B", "headsign", "Final", "directionId", 0.0, "departUnix", float64(aimed.Add(20*time.Minute).Unix()))}
	deps := railDeparturesResponse(tmbOperator, rtLineStop{ID: "S5"}, sched, s, nil, nil, now).Arr("departures")
	if len(deps) != 2 || deps[0].(*Obj).Get("departureTime") != "10:11" || deps[0].(*Obj).Get("isRealTime") != true || deps[1].(*Obj).Get("isRealTime") != false {
		t.Errorf("the board: %s", toJSON(deps))
	}
	if s := (&rtSnapshot{AgencyID: reusAgencyID}); s.TripDelays != nil {
		t.Error("only for the operators that have one")
	}
}
