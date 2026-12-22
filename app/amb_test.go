package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAmbAlertText(t *testing.T) {
	in := "A causa d&#39;unes obres, hi haur&agrave; un canvi<br/>d&rsquo;ubicaci&oacute;.&nbsp;Les l&iacute;nies"
	want := "A causa d'unes obres, hi haurà un canvi d’ubicació. Les línies"
	if got := ambAlertText(in); got != want {
		t.Errorf("got %q", got)
	}
}

func TestTripUpdateSoon(t *testing.T) {
	ts := uint64(1795546731)
	at := func(sec int64) *TripUpdate {
		v := int64(ts) + sec
		return &TripUpdate{StopTimeUpdates: []StopTimeUpdate{{StopID: "a"}, {StopID: "b", Arrival: &StopTimeEvent{Time: v, hasTime: true}}}}
	}
	if !tripUpdateSoon(at(10*60), ts) {
		t.Errorf("a bus due in 10 min is running")
	}
	if tripUpdateSoon(at(45*60), ts) {
		t.Errorf("a trip starting in 45 min is not shown as live")
	}
	if tripUpdateSoon(&TripUpdate{}, ts) {
		t.Errorf("no predicted time: not running")
	}
}

// Departures of a source without a positions feed count a trip as live
// when its update names a bus (TripVehicles), with the computed delay.
func TestAmbDeparturesUseTripVehicles(t *testing.T) {
	now := time.Unix(1795546731, 0)
	sched := []any{O("tripId", "T1", "departUnix", float64(now.Unix()+600), "destination", "Barcelona", "direction", "0"),
		O("tripId", "T2", "departUnix", float64(now.Unix()+900), "destination", "Barcelona", "direction", "0")}
	snap := &rtSnapshot{
		TripsFetchedAt:    now,
		TripFeedTimestamp: uint64(now.Unix()),
		TripDelays:        map[string]int32{"T1": 120, "T2": 60},
		ComputedTrips:     map[string]bool{"T1": true, "T2": true},
		TripVehicles:      map[string]string{"T1": "3318"},
	}
	res := railDeparturesResponse(ambOperator, rtLineStop{ID: "000119", Name: "Pl Lesseps"}, sched, snap, nil, nil, now)
	deps := res.Get("departures").([]any)
	if len(deps) != 2 {
		t.Fatalf("departures: %d", len(deps))
	}
	d1, d2 := deps[0].(*Obj), deps[1].(*Obj)
	if d1.Get("isRealTime") != true || d1.Get("delayMins") != 2.0 || d1.Get("delaySource") != "timetable" {
		t.Errorf("T1 has a bus: %s", toJSON(d1))
	}
	if d2.Get("isRealTime") != false || d2.Get("delayMins") != nil {
		t.Errorf("T2 names no bus: timetable only: %s", toJSON(d2))
	}
}

// Only a bus on the trip it is running counts, and not when its prediction
// sits in the slot of the line's next bus (every 30 minutes here).
func TestAmbDelayCounts(t *testing.T) {
	tt := openRailTestTimetableWith(t, map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://e.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\nB,A,B31,B31,3\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\nB,S,t1,X,0,\nB,S,t2,X,0,\nB,S,back,X,1,\nB,SUN,sun,X,0,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n1,A,41.53,2.44,0,\n2,B,41.38,2.14,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nt1,10:00:00,10:00:00,1,1\nt1,10:20:00,10:20:00,2,2\nt2,10:30:00,10:30:00,1,1\nt2,10:50:00,10:50:00,2,2\nback,10:25:00,10:25:00,2,1\nback,10:45:00,10:45:00,1,2\nsun,10:22:00,10:22:00,2,1\nsun,10:40:00,10:40:00,1,2\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,0,0,20260101,20271231\nSUN,0,0,0,0,0,0,1,20260101,20271231\n",
	})
	saved := liveDelaysLive
	liveDelaysLive = &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	defer func() { liveDelaysLive = saved }()
	ctx, p := context.Background(), &rtPoller{src: rtSource{AgencyID: ambAgencyID}, tt: tt}
	day := time.Date(2026, 12, 22, 0, 0, 0, 0, madrid).Unix()
	due := func(trip, bus string, sched, late int64) *TripUpdate {
		return &TripUpdate{Trip: TripDescriptor{TripID: trip, StartDate: "20261222"}, Vehicle: &VehicleDescriptor{ID: bus},
			StopTimeUpdates: []StopTimeUpdate{{StopID: "2", Arrival: &StopTimeEvent{Time: day + sched + late, hasTime: true}}}}
	}
	const at = 10*3600 + 20*60
	now := time.Unix(day+at, 0)

	next := due("t2", "7", at+1800, 0)
	running := ambRunningTrips(&FeedMessage{Header: FeedHeader{Timestamp: uint64(day + at - 600)}, Entities: []Entity{
		{TripUpdate: next}, {TripUpdate: due("t1", "7", at, 600)}, {TripUpdate: due("back", "", at, 0)},
	}})
	if len(running) != 1 || !running["t1"] {
		t.Fatalf("running trips %v, want only t1", running)
	}
	if p.ambDelayCounts(ctx, next, 0, running, now) {
		t.Error("a bus's next trip counted")
	}
	for _, c := range []struct {
		late int32
		want bool
	}{{0, true}, {600, true}, {23 * 60, true}, {25 * 60, false}, {29 * 60, false}} {
		clear(liveDelaysLive.byAgency)
		if got := p.ambDelayCounts(ctx, due("t1", "7", at, int64(c.late)), c.late, running, now); got != c.want {
			t.Errorf("%d s late: counts = %v, want %v", c.late, got, c.want)
		}
	}
	b := liveDelaysLive.byAgency[ambAgencyID]
	if b == nil || b.dropped != 1 {
		t.Fatalf("the last one was not counted as dropped: %+v", b)
	}
	if p.ambDelayCounts(ctx, due("t1", "7", at, 0), 0, running, now.Add(time.Minute)) {
		t.Error("a trip is scored again within the gap")
	}
}

// AMB samples saved before the rule are not read back; the new ones are.
func TestAmbOldSamplesLeftBehind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live_delays.json")
	now := time.Now()
	old := fmt.Sprintf(`{"samples":{"amb":[{"t":%d,"l":"CF1","k":"a","d":44}]},"dropped":{"amb":9}}`, now.UnixMilli())
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	s.initPath(path)
	if b := s.byAgency[ambAgencyID]; b != nil && (len(b.samples) > 0 || b.dropped > 0) {
		t.Fatalf("old samples read: %+v", b)
	}
	s.record(ambAgencyID, "CF1", "A", "b", 120, now)
	s.save(true)
	again := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	again.initPath(path)
	if b := again.byAgency[ambAgencyID]; b == nil || len(b.samples) != 1 || b.samples[0].DelayMins != 2 {
		t.Fatalf("new sample lost: %+v", b)
	}
}
