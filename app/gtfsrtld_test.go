package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func ldTestFeedBytes(ts uint64, vps ...[]byte) []byte {
	var header []byte
	header = append(header, encStringField(1, "2.0")...)
	header = append(header, encVarintField(3, ts)...)
	feed := encMsgField(1, header)
	for _, e := range vps {
		feed = append(feed, encMsgField(2, e)...)
	}
	return feed
}

// ldVP builds a vehicle entity in the LD shape: number-based trip id, label
// equal to the number, empty route, no per-vehicle timestamp.
func ldVP(number, seg, date string, lat, lon float32, label string) []byte {
	trip := encStringField(1, number+seg+date)
	pos := append(encFloatField(1, lat), encFloatField(2, lon)...)
	veh := append(encStringField(1, number), encStringField(2, label)...)
	vp := append(encMsgField(1, trip), encMsgField(2, pos)...)
	vp = append(vp, encMsgField(8, veh)...)
	return append(encStringField(1, "VP_"+number), encMsgField(4, vp)...)
}

func ldTU(number, seg, date string, delay int32) []byte {
	trip := encStringField(1, number+seg+date)
	tu := append(encMsgField(1, trip), encInt32Field(5, delay)...)
	return append(encStringField(1, "TU_"+number), encMsgField(3, tu)...)
}

func TestLDTrainNumber(t *testing.T) {
	if n := ldTrainNumber("1591612026-11-23", ""); n != "15916" {
		t.Errorf("trip id: %q", n)
	}
	if n := ldTrainNumber("", "15916"); n != "15916" {
		t.Errorf("label: %q", n)
	}
	if n := ldTrainNumber("5127M15916R11", "R11-15916"); n != "" {
		t.Errorf("commuter ids are not LD: %q", n)
	}
	got := commuterTrainNumbers([]rtVehicle{{Label: "R15-15012-PLATF.(2)", TripID: "5127M17050R15"}})
	if !got["15012"] || !got["17050"] || len(got) != 2 {
		t.Errorf("commuter numbers: %v", got)
	}
}

// TestLDMergeAndDedupe: the LD feed adds a regional that only it carries,
// matched to the Rodalies timetable by number; the commuter entity wins for a
// number in both; trains with no (or an ambiguous) Rodalies trip are dropped.
func TestLDMergeAndDedupe(t *testing.T) {
	feed := map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://e.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\n51_R11,A,R11,R11,2\n51_R15,A,R15,R15,2\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n51_R11,S,5127M15916R11,X,0,\n51_R15,S,5127M15012R15,X,0,\n51_R11,S,5127M15999R11,X,0,\n51_R15,S,5127M15999R15,X,1,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n79300,Girona,41.98,2.82,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n5127M15916R11,08:00:00,08:00:00,79300,1\n5148M15916R11,08:00:00,08:00:00,79300,1\n5127M15012R15,08:00:00,08:00:00,79300,1\n5127M15999R11,08:00:00,08:00:00,79300,1\n5127M15999R15,08:00:00,08:00:00,79300,1\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20271231\nOLD,1,1,1,1,1,1,1,20250101,20251231\n",
	}
	tt := openRailTestTimetableWith(t, feed)
	const d = "2026-11-23"
	vsrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(ldTestFeedBytes(1795526876,
			ldVP("15916", "1", d, 41.98, 2.82, "15916"),   // LD only, matches R11
			ldVP("15916", "2", d, 41.98, 2.82, "15916"),   // second segment: one train
			ldVP("15012", "1", d, 41.40, 2.17, "15012"),   // also in the commuter feed
			ldVP("09725", "1", d, 41.50, 0.84, "09725"),   // long distance, no Rodalies trip
			ldVP("15999", "1", d, 41.60, 2.30, "15999"),   // two Rodalies trips: ambiguous
			ldVP("15916", "1", d, 38.00, -1.10, "15916x"), // outside Catalonia: ignored
		))
	}))
	defer vsrv.Close()
	tsrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(ldTestFeedBytes(1795530476, ldTU("15916", "1", d, 240), ldTU("15012", "1", d, 60)))
	}))
	defer tsrv.Close()
	withTestRTTransport(t, vsrv.Client().Transport)

	p := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies", Mode: "rail", ldVehicleURL: vsrv.URL, ldTripURL: tsrv.URL, bounds: &cataloniaBounds}, tt: tt}
	ctx := context.Background()
	p.pollLDTrips(ctx)
	snap := &rtSnapshot{Vehicles: []rtVehicle{{Label: "R15-15012", TripID: "5127M15012R15", LineCode: "R15"}}}
	p.appendLDVehicles(ctx, snap)

	if len(snap.Vehicles) != 2 || snap.LDVehicles != 1 || snap.LDDropped != 2 {
		t.Fatalf("vehicles %d, added %d, dropped %d: %+v", len(snap.Vehicles), snap.LDVehicles, snap.LDDropped, snap.Vehicles)
	}
	if c := snap.Vehicles[0]; c.Feed != "" || c.Label != "R15-15012" {
		t.Errorf("commuter entity must be kept untouched: %+v", c)
	}
	v := snap.Vehicles[1]
	if v.Feed != "ld" || v.TripID != "5127M15916R11" || v.LineCode != "R11" || v.DelaySec == nil || *v.DelaySec != 240 || v.FeedTS != 1795526876 || v.ObservedAt != 0 {
		t.Errorf("LD train: %+v", v)
	}
	// Its position time is the LD feed's header, labelled as the feed's.
	o := trainJSON(reportOperators[0], snap, &v, time.Unix(1795526876+30, 0))
	if o.Get("feedVariant") != "ld" || o.Get("positionTimeSource") != "feed" || o.Get("isEstimated") != false {
		t.Errorf("trainJSON: %s", toJSON(o))
	}
	if c := trainJSON(reportOperators[0], snap, &snap.Vehicles[0], time.Unix(1795526900, 0)); c.Has("feedVariant") {
		t.Errorf("commuter train must not carry feedVariant")
	}
}

func TestLDFeedErrorKeepsCommuterVehicles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 503) }))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)
	p := &rtPoller{
		src:   rtSource{AgencyID: "renfe_rodalies", ldVehicleURL: srv.URL, ldTripURL: srv.URL},
		tt:    openRailTestTimetable(t),
		guard: newUpstreamBackoff(),
	}
	snap := &rtSnapshot{Vehicles: []rtVehicle{{Label: "R1-25750"}}}
	p.pollLDTrips(context.Background())
	p.appendLDVehicles(context.Background(), snap)
	if len(snap.Vehicles) != 1 || snap.LDErr != "HTTP 503" || snap.LDTripsErr != "HTTP 503" {
		t.Errorf("%+v", snap)
	}
}

// A lookup that fails (here: a cancelled context) must not be remembered:
// neither the train-number table nor the per-date answer.
func TestLDTripForNumberRetriesAfterFailure(t *testing.T) {
	feed := map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://e.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\n51_R11,A,R11,R11,2\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n51_R11,S,5127M15916R11,X,0,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n79300,Girona,41.98,2.82,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n5127M15916R11,08:00:00,08:00:00,79300,1\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20271231\n",
	}
	tt := openRailTestTimetableWith(t, feed)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := tt.tripForNumberOn(cancelled, "15916", "20261123"); got != "" {
		t.Fatalf("cancelled lookup = %q, want \"\"", got)
	}
	if got := tt.tripForNumberOn(context.Background(), "15916", "20261123"); got != "5127M15916R11" {
		t.Fatalf("lookup after a failure = %q, want 5127M15916R11", got)
	}
}

// Renfe's LD trip ids carried the day before the one the trains ran on
// (2026-11-24: "1572612026-11-23"), while the Cercanías timetable has one-day
// services. The feed's own date is tried first; a number found on several
// routes that day is not settled by another day.
func TestLDTripUsesFeedDate(t *testing.T) {
	feed := map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://e.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\n51_R11,A,R11,R11,2\n51_R15,A,R15,R15,2\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n51_R11,D24,5127M15726R11,X,0,\n51_R11,D24,5127M15999R11,X,0,\n51_R15,D24,5127M15999R15,X,0,\n51_R11,D23,5120M15999R11,X,0,\n51_R11,D23,5120M15500R11,X,0,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n79300,Girona,41.98,2.82,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n5127M15726R11,08:00:00,08:00:00,79300,1\n5127M15999R11,08:00:00,08:00:00,79300,1\n5127M15999R15,08:00:00,08:00:00,79300,1\n5120M15999R11,08:00:00,08:00:00,79300,1\n5120M15500R11,08:00:00,08:00:00,79300,1\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nD24,0,1,0,0,0,0,0,20261124,20261124\nD23,1,0,0,0,0,0,0,20261123,20261123\n",
	}
	tt := openRailTestTimetableWith(t, feed)
	ctx := context.Background()
	const header = 1795536605 // 2026-11-24 17:10 Madrid
	if got := tt.tripForNumberOn(ctx, "15726", ldServiceDate("1572612026-11-23")); got != "" {
		t.Fatalf("trip id date alone matched %q; the fixture should need the feed date", got)
	}
	if got := tt.ldTrip(ctx, "15726", "1572612026-11-23", header); got != "5127M15726R11" {
		t.Fatalf("15726 = %q, want 5127M15726R11 (feed date)", got)
	}
	if got := tt.ldTrip(ctx, "15500", "1550012026-11-23", header); got != "5120M15500R11" {
		t.Fatalf("15500 = %q, want 5120M15500R11 (the day before)", got)
	}
	if got := tt.ldTrip(ctx, "15999", "1599912026-11-23", header); got != "" {
		t.Fatalf("15999 = %q, want \"\" (two routes on the feed date)", got)
	}
}

// An LD feed an hour behind the commuter feed (as seen on 2026-11-24) adds
// no trains: its positions would only be old pins.
func TestLDLaggingFeedLeftOut(t *testing.T) {
	feed := map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://e.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\n51_R11,A,R11,R11,2\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n51_R11,S,5127M15916R11,X,0,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n79300,Girona,41.98,2.82,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n5127M15916R11,08:00:00,08:00:00,79300,1\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20271231\n",
	}
	tt := openRailTestTimetableWith(t, feed)
	const ldHeader = 1795536605
	vsrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(ldTestFeedBytes(ldHeader, ldVP("15916", "1", "2026-11-23", 41.98, 2.82, "15916")))
	}))
	defer vsrv.Close()
	withTestRTTransport(t, vsrv.Client().Transport)
	p := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies", Mode: "rail", ldVehicleURL: vsrv.URL, bounds: &cataloniaBounds}, tt: tt}
	ctx := context.Background()

	lagging := &rtSnapshot{FeedTimestamp: ldHeader + 3600}
	p.appendLDVehicles(ctx, lagging)
	if len(lagging.Vehicles) != 0 || lagging.LDLagSec != 3600 {
		t.Fatalf("lagging feed: vehicles %d, lag %d", len(lagging.Vehicles), lagging.LDLagSec)
	}
	fresh := &rtSnapshot{FeedTimestamp: ldHeader + 20}
	p.appendLDVehicles(ctx, fresh)
	if len(fresh.Vehicles) != 1 || fresh.LDLagSec != 0 || fresh.Vehicles[0].TripID != "5127M15916R11" {
		t.Fatalf("fresh feed: lag %d, vehicles %+v", fresh.LDLagSec, fresh.Vehicles)
	}
}

func TestLDSubfeedBackoff429And5xxAndRecovery(t *testing.T) {
	feed := map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://e.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\n51_R11,A,R11,R11,2\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n51_R11,S,5127M15916R11,X,0,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n79300,Girona,41.98,2.82,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n5127M15916R11,08:00:00,08:00:00,79300,1\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20271231\n",
	}
	tt := openRailTestTimetableWith(t, feed)
	const d = "2026-11-23"

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	guard := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return 0.5 },
	}

	var tripMode, vehMode atomic.Int32 // 0=ok, 1=429(120s), 2=503, 3=429(HTTP-date +150s)
	var tripHits, vehHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ld_trips":
			tripHits.Add(1)
			switch tripMode.Load() {
			case 0:
				_, _ = w.Write(ldTestFeedBytes(1795530476, ldTU("15916", "1", d, 240)))
			case 1:
				w.Header().Set("Retry-After", "120")
				http.Error(w, "rate limited", http.StatusTooManyRequests)
			case 3:
				w.Header().Set("Retry-After", now.Add(150*time.Second).Format(http.TimeFormat))
				http.Error(w, "rate limited", http.StatusTooManyRequests)
			default:
				http.Error(w, "down", http.StatusServiceUnavailable)
			}
		case "/ld_vehicles":
			vehHits.Add(1)
			switch vehMode.Load() {
			case 0:
				_, _ = w.Write(ldTestFeedBytes(1795526876, ldVP("15916", "1", d, 41.98, 2.82, "15916")))
			case 2:
				http.Error(w, "down", http.StatusServiceUnavailable)
			default:
				w.Header().Set("Retry-After", "90")
				http.Error(w, "rate limited", http.StatusTooManyRequests)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	p := &rtPoller{
		src: rtSource{
			AgencyID:     "renfe_rodalies",
			Mode:         "rail",
			ldTripURL:    srv.URL + "/ld_trips?token=secret-trip-token",
			ldVehicleURL: srv.URL + "/ld_vehicles?token=secret-veh-token",
			tripEvery:    30 * time.Second,
			vehicleEvery: 30 * time.Second,
			bounds:       &cataloniaBounds,
		},
		tt:    tt,
		guard: guard,
	}
	const (
		ldTripsKey = "rt:renfe_rodalies:ld_trips"
		ldVehKey   = "rt:renfe_rodalies:ld_vehicles"
	)

	// 1. HTTP 429 with Retry-After on ld_trips activates only ld_trips cooldown;
	// ld_vehicles remains healthy and continues updating.
	tripMode.Store(1)
	vehMode.Store(0)
	p.pollLDTrips(context.Background())
	if tripHits.Load() != 1 {
		t.Fatalf("tripHits = %d, want 1", tripHits.Load())
	}
	if rem := guard.cooldownRemaining(ldTripsKey); rem != 120*time.Second {
		t.Fatalf("ld_trips cooldown = %v, want 120s", rem)
	}
	if guard.inCooldown(ldVehKey) {
		t.Fatal("ld_vehicles must not enter cooldown when only ld_trips fails")
	}
	snap1 := &rtSnapshot{Vehicles: []rtVehicle{{Label: "R1-25750"}}}
	p.appendLDVehicles(context.Background(), snap1)
	if vehHits.Load() != 1 || snap1.LDErr != "" || snap1.LDVehicles != 1 || snap1.LDTripsErr != "HTTP 429" {
		t.Fatalf("unexpected snap1: vehHits=%d LDErr=%q LDTripsErr=%q LDVehicles=%d",
			vehHits.Load(), snap1.LDErr, snap1.LDTripsErr, snap1.LDVehicles)
	}
	if strings.Contains(snap1.LDTripsErr, "secret-trip-token") || strings.Contains(snap1.LDTripsErr, srv.URL) {
		t.Fatalf("LDTripsErr leaked URL or token: %q", snap1.LDTripsErr)
	}

	// 2. Subsequent pollLDTrips during active cooldown makes zero outbound HTTP
	// requests and does not extend the cooldown window or failure counter.
	now = now.Add(60 * time.Second)
	p.pollLDTrips(context.Background())
	if tripHits.Load() != 1 {
		t.Fatalf("pollLDTrips hit server during cooldown: tripHits=%d, want 1", tripHits.Load())
	}
	if rem := guard.cooldownRemaining(ldTripsKey); rem != 60*time.Second {
		t.Fatalf("cooldown changed during skip: rem=%v, want 60s", rem)
	}
	p.mu.Lock()
	gotTripsErr := p.ldTripsErr
	p.mu.Unlock()
	if gotTripsErr != errRTSubfeedCooldown.Error() {
		t.Fatalf("ldTripsErr during cooldown = %q, want %q", gotTripsErr, errRTSubfeedCooldown.Error())
	}

	// 3. After cooldown expires, ld_trips recovers and clears backoff state.
	now = now.Add(61 * time.Second)
	tripMode.Store(0)
	p.pollLDTrips(context.Background())
	if tripHits.Load() != 2 {
		t.Fatalf("tripHits after recovery = %d, want 2", tripHits.Load())
	}
	if guard.inCooldown(ldTripsKey) {
		t.Fatal("ld_trips cooldown should clear after recovery")
	}
	p.mu.Lock()
	if p.ldTripsErr != "" || p.ldDelays["15916"] != 240 {
		t.Fatalf("expected recovered ldDelays[15916]=240 and empty err, got err=%q delays=%v", p.ldTripsErr, p.ldDelays)
	}
	p.mu.Unlock()

	// 4. HTTP 503 exponential backoff on ld_vehicles:
	// Attempt 1: Base=60s, Min=30s, rand=0.5 -> 45s.
	vehMode.Store(2)
	snap2 := &rtSnapshot{Vehicles: []rtVehicle{{Label: "R1-25750"}}}
	p.appendLDVehicles(context.Background(), snap2)
	if vehHits.Load() != 2 || snap2.LDErr != "HTTP 503" || len(snap2.Vehicles) != 1 {
		t.Fatalf("attempt 1 503: vehHits=%d LDErr=%q vehicles=%d", vehHits.Load(), snap2.LDErr, len(snap2.Vehicles))
	}
	if rem := guard.cooldownRemaining(ldVehKey); rem != 45*time.Second {
		t.Fatalf("ld_vehicles 503 attempt 1 cooldown = %v, want 45s", rem)
	}

	// Skip during cooldown without extending failure counter.
	now = now.Add(20 * time.Second)
	snap3 := &rtSnapshot{Vehicles: []rtVehicle{{Label: "R1-25750"}}}
	p.appendLDVehicles(context.Background(), snap3)
	if vehHits.Load() != 2 || snap3.LDErr != errRTSubfeedCooldown.Error() {
		t.Fatalf("cooldown skip: vehHits=%d LDErr=%q", vehHits.Load(), snap3.LDErr)
	}
	if rem := guard.cooldownRemaining(ldVehKey); rem != 25*time.Second {
		t.Fatalf("ld_vehicles cooldown extended on skip: rem=%v, want 25s", rem)
	}

	// Attempt 2 after cooldown expires: exp=120s, Min=30s, rand=0.5 -> 75s.
	now = now.Add(26 * time.Second)
	snap4 := &rtSnapshot{Vehicles: []rtVehicle{{Label: "R1-25750"}}}
	p.appendLDVehicles(context.Background(), snap4)
	if vehHits.Load() != 3 || snap4.LDErr != "HTTP 503" {
		t.Fatalf("attempt 2 503: vehHits=%d LDErr=%q", vehHits.Load(), snap4.LDErr)
	}
	if rem := guard.cooldownRemaining(ldVehKey); rem != 75*time.Second {
		t.Fatalf("ld_vehicles 503 attempt 2 cooldown = %v, want 75s", rem)
	}

	// Recovery on ld_vehicles clears backoff and merges train with delay.
	now = now.Add(76 * time.Second)
	vehMode.Store(0)
	snap5 := &rtSnapshot{Vehicles: []rtVehicle{{Label: "R1-25750"}}}
	p.appendLDVehicles(context.Background(), snap5)
	if vehHits.Load() != 4 || snap5.LDErr != "" || snap5.LDVehicles != 1 {
		t.Fatalf("recovery: vehHits=%d LDErr=%q LDVehicles=%d", vehHits.Load(), snap5.LDErr, snap5.LDVehicles)
	}
	if guard.inCooldown(ldVehKey) {
		t.Fatal("ld_vehicles cooldown should clear after recovery")
	}

	// 5. HTTP-date Retry-After uses injected guard clock.
	tripMode.Store(3)
	p.pollLDTrips(context.Background())
	if rem := guard.cooldownRemaining(ldTripsKey); rem != 150*time.Second {
		t.Fatalf("HTTP-date Retry-After cooldown = %v, want 150s", rem)
	}
}

func TestLDSubfeedCanceledContextDoesNotActivateCooldown(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write(ldTestFeedBytes(1795530476))
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	guard := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return 0.5 },
	}
	p := &rtPoller{
		src: rtSource{
			AgencyID:     "renfe_rodalies",
			ldTripURL:    srv.URL + "/trips",
			ldVehicleURL: srv.URL + "/vehicles",
			tripEvery:    30 * time.Second,
			vehicleEvery: 30 * time.Second,
		},
		tt:    openRailTestTimetable(t),
		guard: guard,
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.pollLDTrips(ctx)
	snap := &rtSnapshot{}
	p.appendLDVehicles(ctx, snap)

	if guard.inCooldown("rt:renfe_rodalies:ld_trips") {
		t.Fatal("canceled context must not activate ld_trips cooldown")
	}
	if guard.inCooldown("rt:renfe_rodalies:ld_vehicles") {
		t.Fatal("canceled context must not activate ld_vehicles cooldown")
	}

	// Subsequent normal call goes through immediately.
	p.pollLDTrips(context.Background())
	if hits.Load() == 0 {
		t.Fatal("expected request to proceed after canceled context")
	}
}

func TestPollLDTripsFreshnessAndExpiration(t *testing.T) {
	feedTS := uint64(time.Now().Unix())
	var failMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(ldTestFeedBytes(feedTS, ldTU("15916", "1", "2026-11-23", 240)))
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	p := &rtPoller{
		src: rtSource{
			AgencyID:  "renfe_rodalies",
			Mode:      "rail",
			ldTripURL: srv.URL,
			tripEvery: 30 * time.Second,
		},
		guard: &upstreamBackoff{
			entries: map[string]*upstreamBackoffEntry{},
			nowFn:   time.Now,
			randFn:  func() float64 { return 0.5 },
		},
	}

	// 1. Good poll records LDTripsFetchedAt and LDTripFeedTimestamp.
	p.pollLDTrips(context.Background())
	p.mu.Lock()
	if p.ldTripsErr != "" || p.ldDelays["15916"] != 240 || p.ldTripsFetchedAt.IsZero() || p.ldTripFeedTS != feedTS {
		p.mu.Unlock()
		t.Fatalf("unexpected good LD poll state: err=%q delays=%v fetched=%v ts=%d",
			p.ldTripsErr, p.ldDelays, p.ldTripsFetchedAt, p.ldTripFeedTS)
	}
	p.mu.Unlock()

	// 2. Error while fresh retains p.ldDelays and records LDTripsErr.
	failMode.Store(true)
	p.pollLDTrips(context.Background())
	p.mu.Lock()
	if p.ldTripsErr != "HTTP 503" || p.ldDelays["15916"] != 240 {
		p.mu.Unlock()
		t.Fatalf("expected brief LD error to retain ldDelays: err=%q delays=%v", p.ldTripsErr, p.ldDelays)
	}
	// 3. Age LD timestamps past trainStaleAfter; next error expires p.ldDelays.
	staleTime := time.Now().Add(-time.Duration(trainStaleAfter("renfe_rodalies")+60) * time.Second)
	p.ldTripsFetchedAt = staleTime
	p.ldTripFeedTS = uint64(staleTime.Unix())
	p.mu.Unlock()

	p.pollLDTrips(context.Background())
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ldTripsErr == "" {
		t.Fatal("expected non-empty LDTripsErr on failure")
	}
	if len(p.ldDelays) != 0 {
		t.Fatalf("expected stale ldDelays to be cleared on error, got %v", p.ldDelays)
	}
}

// While the official LD positions are missing, the regional trains of Renfe's
// web map stand in: only fresh ones, in Catalonia, that match the timetable
// and are not in the commuter feed.
func TestVisorRegionalTrains(t *testing.T) {
	tt := openRailTestTimetableWith(t, map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://e.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\n51_R11,A,R11,R11,2\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n51_R11,S,5127M15916R11,X,0,\n51_R11,S,5127M15918R11,X,0,\n51_R11,S,5127M15920R11,X,0,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n79300,Girona,41.98,2.82,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n5127M15916R11,08:00:00,08:00:00,79300,1\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20271231\n",
	})
	now := time.Date(2026, 12, 22, 14, 0, 0, 0, madrid)
	late := 17.0
	train := func(lat float64, age int64) renfeLDTrain {
		return renfeLDTrain{Lat: lat, Lon: 2.8, ObservedSec: now.Unix() - age, DelayMins: &late, CodEstSig: "79300"}
	}
	m := &renfeMapSnapshot{At: now, LDAt: now, LD: map[string]renfeLDTrain{
		"15916": train(41.9, 20),  // shown
		"15918": train(41.9, 600), // too old
		"15920": train(41.9, 20),  // in the commuter feed
		"00605": train(41.9, 20),  // not a Rodalies train
		"15922": train(37.4, 20),  // Seville
	}}
	p := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies", Mode: "rail", bounds: &cataloniaBounds}, tt: tt}
	snap := &rtSnapshot{RenfeMap: m, Vehicles: []rtVehicle{{TripID: "5127M15920R11"}}}
	p.appendVisorVehicles(context.Background(), snap, now)
	if len(snap.Vehicles) != 2 || snap.VisorVehicles != 1 {
		t.Fatalf("vehicles %+v", snap.Vehicles)
	}
	o := trainJSON(operatorInfo{ID: "renfe_rodalies"}, snap, &snap.Vehicles[1], now)
	for k, want := range map[string]any{
		"lineCode": "R11", "stopName": "Girona", "delayMins": 17.0, "delaySource": renfeMapSourceTag, "unofficial": true, "ageSec": 20.0, "stale": false,
	} {
		if got := o.Get(k); got != want {
			t.Errorf("%s = %v, want %v", k, got, want)
		}
	}
	// The official feed has them: nothing is added.
	official := &rtSnapshot{RenfeMap: m, LDVehicles: 1}
	if p.appendVisorVehicles(context.Background(), official, now); len(official.Vehicles) != 0 {
		t.Fatalf("added next to the official feed: %+v", official.Vehicles)
	}
}
