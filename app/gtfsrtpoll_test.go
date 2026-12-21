package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// withTestRTTransport temporarily overrides rtHTTP.Transport so unit tests
// using local httptest.NewServer instances can reach loopback without
// weakening production rtHTTP defaults.
func withTestRTTransport(t *testing.T, tr http.RoundTripper) {
	t.Helper()
	orig := rtHTTP.Transport
	rtHTTP.Transport = tr
	t.Cleanup(func() { rtHTTP.Transport = orig })
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func pollTestFeed(ts uint64, entities ...[]byte) []byte {
	var header []byte
	header = append(header, encStringField(1, "2.0")...)
	header = append(header, encVarintField(3, ts)...)
	feed := encMsgField(1, header)
	for _, e := range entities {
		feed = append(feed, encMsgField(2, e)...)
	}
	return feed
}

func pollTestTripEntity(id, tripID, routeID string, schedRel int, delay *int32, vehID, vehLabel string, deleted bool, stops ...[]byte) []byte {
	var td []byte
	if tripID != "" {
		td = append(td, encStringField(1, tripID)...)
	}
	if routeID != "" {
		td = append(td, encStringField(5, routeID)...)
	}
	if schedRel != 0 {
		td = append(td, encVarintField(4, uint64(schedRel))...)
	}
	var tu []byte
	tu = append(tu, encMsgField(1, td)...)
	for _, s := range stops {
		tu = append(tu, encMsgField(2, s)...)
	}
	if vehID != "" || vehLabel != "" {
		var vd []byte
		if vehID != "" {
			vd = append(vd, encStringField(1, vehID)...)
		}
		if vehLabel != "" {
			vd = append(vd, encStringField(2, vehLabel)...)
		}
		tu = append(tu, encMsgField(3, vd)...)
	}
	if delay != nil {
		tu = append(tu, encInt32Field(5, *delay)...)
	}
	var ent []byte
	ent = append(ent, encStringField(1, id)...)
	if deleted {
		ent = append(ent, encVarintField(2, 1)...)
	}
	ent = append(ent, encMsgField(3, tu)...)
	return ent
}

func pollTestStopTimeUpdate(stopID string, arrDelay *int32, arrTime *int64, depDelay *int32, depTime *int64) []byte {
	var stu []byte
	if arrDelay != nil || arrTime != nil {
		var ev []byte
		if arrDelay != nil {
			ev = append(ev, encInt32Field(1, *arrDelay)...)
		}
		if arrTime != nil {
			ev = append(ev, encInt64Field(2, *arrTime)...)
		}
		stu = append(stu, encMsgField(2, ev)...)
	}
	if depDelay != nil || depTime != nil {
		var ev []byte
		if depDelay != nil {
			ev = append(ev, encInt32Field(1, *depDelay)...)
		}
		if depTime != nil {
			ev = append(ev, encInt64Field(2, *depTime)...)
		}
		stu = append(stu, encMsgField(3, ev)...)
	}
	if stopID != "" {
		stu = append(stu, encStringField(4, stopID)...)
	}
	return stu
}

func pollTestVehicleEntity(id, tripID, routeID, vehID, vehLabel, stopID string, hasPos bool, lat, lon float32, status *int, ts *uint64, deleted bool) []byte {
	var vp []byte
	if tripID != "" || routeID != "" {
		var td []byte
		if tripID != "" {
			td = append(td, encStringField(1, tripID)...)
		}
		if routeID != "" {
			td = append(td, encStringField(5, routeID)...)
		}
		vp = append(vp, encMsgField(1, td)...)
	}
	if hasPos {
		pos := append(encFloatField(1, lat), encFloatField(2, lon)...)
		vp = append(vp, encMsgField(2, pos)...)
	}
	if status != nil {
		vp = append(vp, encVarintField(4, uint64(*status))...)
	}
	if ts != nil {
		vp = append(vp, encVarintField(5, *ts)...)
	}
	if stopID != "" {
		vp = append(vp, encStringField(7, stopID)...)
	}
	if vehID != "" || vehLabel != "" {
		var vd []byte
		if vehID != "" {
			vd = append(vd, encStringField(1, vehID)...)
		}
		if vehLabel != "" {
			vd = append(vd, encStringField(2, vehLabel)...)
		}
		vp = append(vp, encMsgField(8, vd)...)
	}
	var ent []byte
	ent = append(ent, encStringField(1, id)...)
	if deleted {
		ent = append(ent, encVarintField(2, 1)...)
	}
	ent = append(ent, encMsgField(4, vp)...)
	return ent
}

func i32Ptr(v int32) *int32   { return &v }
func i64Ptr(v int64) *int64   { return &v }
func u64Ptr(v uint64) *uint64 { return &v }
func intPtrVal(v int) *int    { return &v }

func TestTripUpdateDelay(t *testing.T) {
	cases := []struct {
		name string
		tu   *TripUpdate
		want *int32
	}{
		{
			name: "top-level delay takes precedence",
			tu: &TripUpdate{
				Delay:    180,
				hasDelay: true,
				StopTimeUpdates: []StopTimeUpdate{
					{Arrival: &StopTimeEvent{Delay: 60, hasDelay: true}},
				},
			},
			want: i32Ptr(180),
		},
		{
			name: "fallback to first stop arrival delay",
			tu: &TripUpdate{
				StopTimeUpdates: []StopTimeUpdate{
					{
						Arrival:   &StopTimeEvent{Delay: -45, hasDelay: true},
						Departure: &StopTimeEvent{Delay: 15, hasDelay: true},
					},
				},
			},
			want: i32Ptr(-45),
		},
		{
			name: "fallback to first stop departure delay when arrival has none",
			tu: &TripUpdate{
				StopTimeUpdates: []StopTimeUpdate{
					{
						Arrival:   &StopTimeEvent{Time: 1700000100, hasTime: true},
						Departure: &StopTimeEvent{Delay: 90, hasDelay: true},
					},
				},
			},
			want: i32Ptr(90),
		},
		{
			name: "scans across StopTimeUpdates until non-nil delay",
			tu: &TripUpdate{
				StopTimeUpdates: []StopTimeUpdate{
					{StopID: "S1", Arrival: &StopTimeEvent{Time: 1700000100, hasTime: true}},
					{StopID: "S2"},
					{StopID: "S3", Departure: &StopTimeEvent{Delay: 240, hasDelay: true}},
					{StopID: "S4", Arrival: &StopTimeEvent{Delay: 300, hasDelay: true}},
				},
			},
			want: i32Ptr(240),
		},
		{
			name: "no delay anywhere returns nil",
			tu: &TripUpdate{
				StopTimeUpdates: []StopTimeUpdate{
					{StopID: "S1", Arrival: &StopTimeEvent{Time: 1700000100, hasTime: true}},
				},
			},
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tripUpdateDelay(tc.tu)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("got %d, want nil", *got)
				}
				return
			}
			if got == nil || *got != *tc.want {
				t.Fatalf("got %v, want %d", got, *tc.want)
			}
		})
	}
}

func TestPollTrips(t *testing.T) {
	ctx := context.Background()

	t.Run("nil tripURL is a no-op", func(t *testing.T) {
		p := &rtPoller{src: rtSource{AgencyID: "test_nil", Mode: "rail", noHistory: true}}
		p.pollTrips(ctx)
		if p.trip != nil || p.terr != "" || p.trips != 0 {
			t.Fatalf("expected untouched poller, got trip=%v terr=%q trips=%d", p.trip, p.terr, p.trips)
		}
	})

	feedTS := uint64(time.Now().Unix())
	soonTime := int64(feedTS + 600)   // +10 min (within 30 min window)
	farTime := int64(feedTS + 3600*2) // +2 hours (outside 30 min window)

	validFeed := pollTestFeed(feedTS,
		// Active trip with top-level delay, stops, and vehicle label (soon).
		pollTestTripEntity("E1", "T1", "R1", 0, i32Ptr(120), "V1", "BUS-101", false,
			pollTestStopTimeUpdate("S1", nil, &soonTime, nil, nil),
			pollTestStopTimeUpdate("", nil, nil, nil, nil),
			pollTestStopTimeUpdate("S2", nil, nil, nil, nil),
		),
		// Active trip with fallback delay in second stop and vehicle ID fallback (no label).
		pollTestTripEntity("E2", "T2", "R1", 0, nil, "V2", "", false,
			pollTestStopTimeUpdate("S10", nil, &soonTime, nil, nil),
			pollTestStopTimeUpdate("S11", nil, nil, i32Ptr(75), nil),
		),
		// Active trip outside 30-min window: should NOT be added to tripVehicles.
		pollTestTripEntity("E3", "T3", "R1", 0, i32Ptr(30), "V3", "BUS-FAR", false,
			pollTestStopTimeUpdate("S20", nil, &farTime, nil, nil),
		),
		// Canceled trip: counted in total and canceled, excluded from delays/stops/vehicles.
		pollTestTripEntity("E4", "T_CAN", "R1", gtfsTripCanceled, i32Ptr(999), "V4", "BUS-CAN", false,
			pollTestStopTimeUpdate("S30", nil, &soonTime, nil, nil),
		),
		// Deleted entity: ignored completely.
		pollTestTripEntity("E5", "T_DEL", "R1", 0, i32Ptr(50), "V5", "BUS-DEL", true),
		// Empty trip ID: ignored completely.
		pollTestTripEntity("E6", "", "R1", 0, i32Ptr(50), "", "", false),
	)

	recoveryFeed := pollTestFeed(feedTS+30,
		pollTestTripEntity("E1", "T_REC", "R2", 0, i32Ptr(-15), "V9", "BUS-9", false,
			pollTestStopTimeUpdate("S99", nil, i64Ptr(int64(feedTS+300)), nil, nil),
		),
	)

	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			_, _ = w.Write(validFeed)
		case 1:
			http.Error(w, "rate limited", http.StatusTooManyRequests)
		case 2:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		case 3:
			// Corrupted protobuf (invalid field number 0).
			_, _ = w.Write([]byte{0x00, 0xff})
		case 4:
			// Empty body (HTTP 200 with 0 bytes).
			w.WriteHeader(http.StatusOK)
		case 5:
			_, _ = w.Write(recoveryFeed)
		}
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	// vehicleURL == nil enables tripVehicles population.
	p := &rtPoller{
		src: rtSource{
			AgencyID:  "test_trips",
			Mode:      "bus",
			tripURL:   fixedURL(srv.URL),
			noHistory: true,
		},
	}

	// Step 1: Initial valid poll.
	mode.Store(0)
	p.pollTrips(ctx)
	if p.terr != "" {
		t.Fatalf("unexpected trips err: %q", p.terr)
	}
	if p.trips != 4 {
		t.Fatalf("trips = %d, want 4", p.trips)
	}
	if p.trip["T1"] != 120 || p.trip["T2"] != 75 || p.trip["T3"] != 30 {
		t.Fatalf("unexpected delays: %v", p.trip)
	}
	if _, has := p.trip["T_CAN"]; has {
		t.Errorf("canceled trip must not have a delay")
	}
	if _, has := p.trip["T_DEL"]; has {
		t.Errorf("deleted trip must not have a delay")
	}
	if !p.canceled["T_CAN"] || len(p.canceled) != 1 {
		t.Errorf("unexpected canceled map: %v", p.canceled)
	}
	if p.tripStops != nil {
		t.Errorf("tripStops for non-consumer agency = %v, want nil", p.tripStops)
	}
	if p.tripVehicles["T1"] != "BUS-101" || p.tripVehicles["T2"] != "V2" {
		t.Errorf("unexpected tripVehicles: %v", p.tripVehicles)
	}
	if _, has := p.tripVehicles["T3"]; has {
		t.Errorf("far-future trip T3 should not be in tripVehicles: %v", p.tripVehicles)
	}

	// Step 2: Error responses must retain prior good state and record p.terr.
	errCases := []struct {
		name    string
		mode    int32
		wantSub string
	}{
		{"HTTP 429", 1, "HTTP 429"},
		{"HTTP 503", 2, "HTTP 503"},
		{"corrupted protobuf", 3, "invalid field number 0"},
	}
	for _, tc := range errCases {
		t.Run("retains state on "+tc.name, func(t *testing.T) {
			mode.Store(tc.mode)
			p.pollTrips(ctx)
			if !strings.Contains(p.terr, tc.wantSub) {
				t.Fatalf("p.terr = %q, want substring %q", p.terr, tc.wantSub)
			}
			if p.trip["T1"] != 120 || p.trip["T2"] != 75 || !p.canceled["T_CAN"] || p.trips != 4 {
				t.Fatalf("prior state not retained: trip=%v canceled=%v trips=%d", p.trip, p.canceled, p.trips)
			}
		})
	}

	// Step 3: Empty body (HTTP 200 with 0 bytes) decodes as an empty FeedMessage
	// without error; verify it does not panic and clears p.terr.
	mode.Store(4)
	p.pollTrips(ctx)
	if p.terr != "" {
		t.Fatalf("empty 200 body set unexpected error: %q", p.terr)
	}
	if p.trips != 0 || len(p.trip) != 0 {
		t.Fatalf("empty 200 body expected 0 trips/delays, got trips=%d trip=%v", p.trips, p.trip)
	}

	// Step 4: Trigger an error again, then verify recovery clears p.terr and replaces state.
	mode.Store(2)
	p.pollTrips(ctx)
	if p.terr != "HTTP 503" {
		t.Fatalf("expected HTTP 503 before recovery, got %q", p.terr)
	}
	mode.Store(5)
	p.pollTrips(ctx)
	if p.terr != "" {
		t.Fatalf("recovery did not clear p.terr: %q", p.terr)
	}
	if p.trips != 1 || p.trip["T_REC"] != -15 || len(p.canceled) != 0 {
		t.Fatalf("unexpected recovered state: trips=%d trip=%v canceled=%v", p.trips, p.trip, p.canceled)
	}
	if p.tripVehicles["T_REC"] != "BUS-9" {
		t.Errorf("recovered tripVehicles = %v", p.tripVehicles)
	}

	// Step 5: With timetable and noHistory=false, verify computed delays,
	// canceled trip queuing, and visit tracking integration.
	t.Run("computed delay and history queuing with timetable", func(t *testing.T) {
		tt := openRailTestTimetable(t)
		ref, err := gtfsServiceDayRef("20261123")
		if err != nil {
			t.Fatal(err)
		}
		// Trip "long" in openRailTestTimetable reaches stop B at 09:05:00.
		predB := ref.Unix() + 9*3600 + 5*60 + 180 // +180s delay
		var tdLong []byte
		tdLong = append(tdLong, encStringField(1, "long")...)
		tdLong = append(tdLong, encStringField(3, "20261123")...)
		var tuLong []byte
		tuLong = append(tuLong, encMsgField(1, tdLong)...)
		tuLong = append(tuLong, encMsgField(2, pollTestStopTimeUpdate("B", nil, &predB, nil, nil))...)
		entLong := append(encStringField(1, "E_COMP"), encMsgField(3, tuLong)...)

		var tdCan []byte
		tdCan = append(tdCan, encStringField(1, "back")...)
		tdCan = append(tdCan, encStringField(3, "20261123")...)
		tdCan = append(tdCan, encVarintField(4, gtfsTripCanceled)...)
		entCan := append(encStringField(1, "E_CAN"), encMsgField(3, encMsgField(1, tdCan))...)

		histFeed := pollTestFeed(uint64(ref.Unix()+9*3600), entLong, entCan)
		hsrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(histFeed)
		}))
		defer hsrv.Close()
		withTestRTTransport(t, hsrv.Client().Transport)

		hp := &rtPoller{
			src: rtSource{
				AgencyID:  "fgc_hist_test",
				Mode:      "rail",
				tripURL:   fixedURL(hsrv.URL),
				noHistory: false,
			},
			tt: tt,
		}
		hp.pollTrips(ctx)
		if hp.terr != "" {
			t.Fatalf("unexpected err: %q", hp.terr)
		}
		if hp.computed != 1 || !hp.computedTrips["long"] || hp.trip["long"] != 180 {
			t.Fatalf("expected computed delay 180 for long, got computed=%d trip=%v computedTrips=%v", hp.computed, hp.trip, hp.computedTrips)
		}
		if !hp.canceled["back"] || len(hp.pendingCancels) != 1 {
			t.Fatalf("expected queued cancel for back, got canceled=%v pendingCancels=%+v", hp.canceled, hp.pendingCancels)
		}
	})
}

func TestPollVehicles(t *testing.T) {
	ctx := context.Background()

	t.Run("nil vehicleURL publishes synthVehicles and trip state", func(t *testing.T) {
		p := &rtPoller{
			src:           rtSource{AgencyID: "tram_test", Mode: "tram"},
			trip:          map[string]int32{"T1": 45},
			trips:         1,
			canceled:      map[string]bool{"T_CAN": true},
			tripStops:     map[string][]string{"T1": {"S1", "S2"}},
			tripVehicles:  map[string]string{"T1": "TRAM-1"},
			synthVehicles: []rtVehicle{{AgencyID: "tram_test", VehicleID: "TRAM-1", TripID: "T1", Lat: 41.39, Lon: 2.16}},
			tripFeedTS:    1795500100,
		}
		p.pollVehicles(ctx)
		snap := p.snap.Load()
		if snap == nil {
			t.Fatal("expected non-nil snapshot")
		}
		if len(snap.Vehicles) != 1 || snap.Vehicles[0].VehicleID != "TRAM-1" {
			t.Fatalf("unexpected synth vehicles: %+v", snap.Vehicles)
		}
		if snap.FeedTimestamp != 1795500100 || snap.TripDelays["T1"] != 45 || !snap.Canceled["T_CAN"] || snap.TripVehicles["T1"] != "TRAM-1" {
			t.Fatalf("unexpected snapshot metadata: %+v", snap)
		}
	})

	t.Run("filtering delay join degradation and recovery", func(t *testing.T) {
		const ts1 uint64 = 1795501000
		const ts2 uint64 = 1795501030

		validFeed := pollTestFeed(ts1,
			// In Catalonia (Barcelona) with matching trip delay (computed=true).
			pollTestVehicleEntity("V1", "T1", "R2", "VEH-1", "R2-101", "ST1", true, 41.385, 2.173, intPtrVal(1), u64Ptr(ts1-5), false),
			// In Catalonia (Girona) with no matching trip delay.
			pollTestVehicleEntity("V2", "T_NODELAY", "R11", "VEH-2", "R11-202", "ST2", true, 41.980, 2.820, intPtrVal(2), u64Ptr(ts1-2), false),
			// Outside Catalonia (Madrid): filtered out by cataloniaBounds.
			pollTestVehicleEntity("V3", "T3", "C1", "VEH-3", "C1-303", "ST3", true, 40.416, -3.703, intPtrVal(0), u64Ptr(ts1-1), false),
			// Deleted entity: skipped.
			pollTestVehicleEntity("V4", "T4", "R1", "VEH-4", "R1-404", "ST4", true, 41.400, 2.190, nil, nil, true),
			// Nil position: skipped.
			pollTestVehicleEntity("V5", "T5", "R1", "VEH-5", "R1-505", "ST5", false, 0, 0, nil, nil, false),
		)

		recoveryFeed := pollTestFeed(ts2,
			pollTestVehicleEntity("V9", "T1", "R2", "VEH-9", "R2-909", "ST9", true, 41.450, 2.250, intPtrVal(0), u64Ptr(ts2-1), false),
		)

		var mode atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch mode.Load() {
			case 0:
				_, _ = w.Write(validFeed)
			case 1:
				http.Error(w, "down", http.StatusServiceUnavailable)
			case 2:
				_, _ = w.Write([]byte{0x00, 0x01}) // corrupt protobuf
			case 3:
				_, _ = w.Write(recoveryFeed)
			}
		}))
		defer srv.Close()
		withTestRTTransport(t, srv.Client().Transport)

		p := &rtPoller{
			src: rtSource{
				AgencyID:   "renfe_test",
				Mode:       "rail",
				vehicleURL: fixedURL(srv.URL),
				bounds:     &cataloniaBounds,
				noHistory:  true,
			},
			trip:          map[string]int32{"T1": 180},
			trips:         1,
			computed:      1,
			computedTrips: map[string]bool{"T1": true},
		}
		units := map[string]fgcUnit{"VEH-1": {Series: "113"}}
		p.geotren.Store(&units)
		p.renfeMap.Store(&renfeMapSnapshot{})

		// Step 1: Valid vehicle poll.
		mode.Store(0)
		p.pollVehicles(ctx)
		snap := p.snap.Load()
		if snap == nil || snap.VehiclesErr != "" {
			t.Fatalf("expected clean snapshot, got %+v", snap)
		}
		if snap.FeedTimestamp != ts1 || len(snap.Vehicles) != 2 {
			t.Fatalf("expected 2 in-bounds vehicles at ts %d, got %d at %d: %+v", ts1, len(snap.Vehicles), snap.FeedTimestamp, snap.Vehicles)
		}
		v1 := snap.Vehicles[0]
		if v1.VehicleID != "VEH-1" || v1.Label != "R2-101" || v1.TripID != "T1" || v1.RouteID != "R2" ||
			v1.StopID != "ST1" || v1.CurrentStatus != "STOPPED_AT" || v1.ObservedAt != int64(ts1-5) ||
			!v1.HasDelayFromTripUpdate || v1.DelaySec == nil || *v1.DelaySec != 180 || !v1.DelayComputed {
			t.Fatalf("unexpected v1: %+v", v1)
		}
		v2 := snap.Vehicles[1]
		if v2.VehicleID != "VEH-2" || v2.HasDelayFromTripUpdate || v2.DelaySec != nil || v2.CurrentStatus != "IN_TRANSIT_TO" {
			t.Fatalf("unexpected v2: %+v", v2)
		}
		if snap.Units["VEH-1"].Series != "113" || snap.RenfeMap == nil {
			t.Errorf("expected geotren units and renfeMap carried on snapshot")
		}

		// Step 2: HTTP 503 preserves prev.Vehicles and FeedTimestamp, records VehiclesErr.
		mode.Store(1)
		p.pollVehicles(ctx)
		snap = p.snap.Load()
		if snap.VehiclesErr != "HTTP 503" {
			t.Fatalf("VehiclesErr = %q, want HTTP 503", snap.VehiclesErr)
		}
		if len(snap.Vehicles) != 2 || snap.Vehicles[0].VehicleID != "VEH-1" || snap.FeedTimestamp != ts1 {
			t.Fatalf("previous vehicles not preserved on HTTP 503: %+v", snap)
		}

		// Step 3: Decode error preserves prev.Vehicles and FeedTimestamp, records VehiclesErr.
		mode.Store(2)
		p.pollVehicles(ctx)
		snap = p.snap.Load()
		if !strings.Contains(snap.VehiclesErr, "invalid field number 0") {
			t.Fatalf("VehiclesErr = %q, want decode error", snap.VehiclesErr)
		}
		if len(snap.Vehicles) != 2 || snap.FeedTimestamp != ts1 {
			t.Fatalf("previous vehicles not preserved on decode error: %+v", snap)
		}

		// Step 4: Recovery clears VehiclesErr and publishes new vehicles.
		mode.Store(3)
		p.pollVehicles(ctx)
		snap = p.snap.Load()
		if snap.VehiclesErr != "" {
			t.Fatalf("recovery did not clear VehiclesErr: %q", snap.VehiclesErr)
		}
		if len(snap.Vehicles) != 1 || snap.Vehicles[0].VehicleID != "VEH-9" || snap.FeedTimestamp != ts2 || snap.Vehicles[0].CurrentStatus != "INCOMING_AT" {
			t.Fatalf("unexpected recovered vehicles: %+v", snap)
		}
	})
}

func TestRtFetchAuth(t *testing.T) {
	ctx := context.Background()
	const secretToken = "Bearer super-secret-test-token-12345"

	var gotAuth, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotUA = r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("payload-ok"))
		case "/status429":
			http.Error(w, "slow down", http.StatusTooManyRequests)
		case "/status401":
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	// Forward Authorization header and User-Agent.
	b, err := rtFetchAuth(ctx, srv.URL+"/ok?key=secret-query", secretToken)
	if err != nil {
		t.Fatalf("rtFetchAuth ok failed: %v", err)
	}
	if string(b) != "payload-ok" || gotAuth != secretToken || gotUA != "arribo-gtfsrt/1" {
		t.Fatalf("got body=%q auth=%q ua=%q", string(b), gotAuth, gotUA)
	}

	// Empty auth omits Authorization header.
	if _, err := rtFetchAuth(ctx, srv.URL+"/ok", ""); err != nil {
		t.Fatalf("rtFetchAuth without auth failed: %v", err)
	}
	if gotAuth != "" {
		t.Fatalf("expected empty Authorization header, got %q", gotAuth)
	}

	// Error cases must not leak URL, query, or credentials.
	errCases := []struct {
		name    string
		url     string
		auth    string
		wantErr string
	}{
		{"invalid URL", "://bad-url-secret", secretToken, "bad request"},
		{"HTTP 429", srv.URL + "/status429?secret=abc", secretToken, "HTTP 429"},
		{"HTTP 401", srv.URL + "/status401?secret=abc", secretToken, "HTTP 401"},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := rtFetchAuth(ctx, tc.url, tc.auth)
			if err == nil {
				t.Fatalf("expected error %q, got nil", tc.wantErr)
			}
			msg := err.Error()
			if msg != tc.wantErr {
				t.Errorf("err = %q, want %q", msg, tc.wantErr)
			}
			if strings.Contains(msg, srv.URL) || strings.Contains(msg, "secret") || strings.Contains(msg, secretToken) {
				t.Errorf("error leaked URL or credentials: %q", msg)
			}
		})
	}

	// Oversized body (> rtMaxBody) rejected via in-memory transport stub.
	t.Run("oversized body", func(t *testing.T) {
		orig := rtHTTP.Transport
		rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(io.LimitReader(zeroReader{}, rtMaxBody+1)),
				Header:     make(http.Header),
			}, nil
		})
		t.Cleanup(func() { rtHTTP.Transport = orig })

		_, err := rtFetchAuth(ctx, "https://private.example.invalid/oversized?token=secret", secretToken)
		if err == nil || err.Error() != "body too large" {
			t.Fatalf("err = %v, want %q", err, "body too large")
		}
	})

	// Body read error omits URL and credentials.
	t.Run("body read error", func(t *testing.T) {
		orig := rtHTTP.Transport
		rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(errReader{}),
				Header:     make(http.Header),
			}, nil
		})
		t.Cleanup(func() { rtHTTP.Transport = orig })

		_, err := rtFetchAuth(ctx, "https://private.example.invalid/stream?token=secret", secretToken)
		if err == nil {
			t.Fatal("expected read error, got nil")
		}
		if strings.Contains(err.Error(), "private.example.invalid") || strings.Contains(err.Error(), secretToken) {
			t.Errorf("read error leaked URL or credentials: %q", err.Error())
		}
	})

	// Transport error omits URL and credentials.
	t.Run("transport error omits URL and credentials", func(t *testing.T) {
		orig := rtHTTP.Transport
		rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		})
		t.Cleanup(func() { rtHTTP.Transport = orig })

		_, err := rtFetchAuth(ctx, "https://private.example.invalid/feed?token=secret", secretToken)
		if err == nil {
			t.Fatal("expected transport error, got nil")
		}
		msg := err.Error()
		if strings.Contains(msg, "private.example.invalid") || strings.Contains(msg, "secret") || strings.Contains(msg, secretToken) {
			t.Errorf("transport error leaked URL or credentials: %q", msg)
		}
	})
}

func TestRtFetchResolvedAuth(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			http.Error(w, "boom", http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok-1" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("ok-bytes"))
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	cases := []struct {
		name      string
		resolve   func(context.Context) (string, error)
		authFn    func(context.Context) (string, error)
		nilReset  bool
		wantBody  string
		wantErr   string
		wantReset int
	}{
		{
			name:      "success does not call reset",
			resolve:   fixedURL(srv.URL + "/ok"),
			authFn:    func(context.Context) (string, error) { return "Bearer tok-1", nil },
			wantBody:  "ok-bytes",
			wantReset: 0,
		},
		{
			name:      "resolve failure calls reset",
			resolve:   func(context.Context) (string, error) { return "", errors.New("resolve failed") },
			authFn:    func(context.Context) (string, error) { return "Bearer tok-1", nil },
			wantErr:   "resolve failed",
			wantReset: 1,
		},
		{
			name:    "auth failure calls reset",
			resolve: fixedURL(srv.URL + "/ok"),
			authFn: func(context.Context) (string, error) {
				return "", &upstreamHTTPError{StatusCode: http.StatusUnauthorized}
			},
			wantErr:   "HTTP 401",
			wantReset: 1,
		},
		{
			name:      "fetch 503 does not reset auth",
			resolve:   fixedURL(srv.URL + "/fail"),
			authFn:    func(context.Context) (string, error) { return "Bearer tok-1", nil },
			wantErr:   "HTTP 503",
			wantReset: 0,
		},
		{
			name:      "nil reset on failure does not panic",
			resolve:   fixedURL(srv.URL + "/fail"),
			nilReset:  true,
			wantErr:   "HTTP 503",
			wantReset: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resets := 0
			var resetFn func()
			if !tc.nilReset {
				resetFn = func() { resets++ }
			}
			b, err := fetchResolvedAuth(ctx, tc.resolve, resetFn, tc.authFn)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if string(b) != tc.wantBody {
					t.Fatalf("body = %q, want %q", string(b), tc.wantBody)
				}
			}
			if resets != tc.wantReset {
				t.Errorf("resets = %d, want %d", resets, tc.wantReset)
			}
		})
	}
}

func TestFgcFileURL(t *testing.T) {
	ctx := context.Background()
	var calls int
	var nextStatus int
	var nextBody string
	var lastReqURL string

	orig := rtHTTP.Transport
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		lastReqURL = r.URL.String()
		return &http.Response{
			StatusCode: nextStatus,
			Body:       io.NopCloser(strings.NewReader(nextBody)),
			Header:     make(http.Header),
		}, nil
	})
	t.Cleanup(func() { rtHTTP.Transport = orig })

	resolve, invalidate := fgcFileURL("trip-updates-gtfs_realtime")

	// 1. First resolve fetches from catalog and caches result.
	nextStatus = http.StatusOK
	nextBody = `{"results":[{"file":{"url":"https://dadesobertes.fgc.cat/files/v1.pb"}}]}`
	u, err := resolve(ctx)
	if err != nil || u != "https://dadesobertes.fgc.cat/files/v1.pb" {
		t.Fatalf("first resolve = (%q, %v)", u, err)
	}
	if calls != 1 || !strings.Contains(lastReqURL, "/datasets/trip-updates-gtfs_realtime/records?limit=1") {
		t.Fatalf("unexpected first request: calls=%d url=%q", calls, lastReqURL)
	}

	// 2. Second resolve uses cache without another HTTP call.
	u2, err := resolve(ctx)
	if err != nil || u2 != u || calls != 1 {
		t.Fatalf("cached resolve = (%q, %v), calls=%d", u2, err, calls)
	}

	// 3. Invalidate clears cache so next resolve fetches updated URL.
	invalidate()
	nextBody = `{"results":[{"file":{"url":"https://www.fgc.cat/files/v2.pb"}}]}`
	u3, err := resolve(ctx)
	if err != nil || u3 != "https://www.fgc.cat/files/v2.pb" || calls != 2 {
		t.Fatalf("post-invalidate resolve = (%q, %v), calls=%d", u3, err, calls)
	}

	// 4. Error responses and untrusted URLs do not populate cache or leak the URL.
	invalidate()
	badCases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"HTTP 503", http.StatusServiceUnavailable, "err", "HTTP 503"},
		{"invalid JSON", http.StatusOK, "{not-json", "dataset record has no file url"},
		{"empty results", http.StatusOK, `{"results":[]}`, "dataset record has no file url"},
		{"empty file url", http.StatusOK, `{"results":[{"file":{"url":""}}]}`, "dataset record has no file url"},
		{"http scheme", http.StatusOK, `{"results":[{"file":{"url":"http://dadesobertes.fgc.cat/files/v1.pb"}}]}`, "untrusted fgc file url"},
		{"non-FGC host", http.StatusOK, `{"results":[{"file":{"url":"https://evil.example/files/v1.pb"}}]}`, "untrusted fgc file url"},
		{"suffix spoof host", http.StatusOK, `{"results":[{"file":{"url":"https://evil-fgc.cat/files/v1.pb"}}]}`, "untrusted fgc file url"},
		{"prefix spoof host", http.StatusOK, `{"results":[{"file":{"url":"https://fgc.cat.evil.example/files/v1.pb"}}]}`, "untrusted fgc file url"},
		{"loopback IP", http.StatusOK, `{"results":[{"file":{"url":"https://127.0.0.1/files/v1.pb"}}]}`, "untrusted fgc file url"},
		{"metadata IP", http.StatusOK, `{"results":[{"file":{"url":"https://169.254.169.254/latest/meta-data/"}}]}`, "untrusted fgc file url"},
		{"userinfo credentials", http.StatusOK, `{"results":[{"file":{"url":"https://user:pass@dadesobertes.fgc.cat/files/v1.pb"}}]}`, "untrusted fgc file url"},
		{"userinfo host confusion", http.StatusOK, `{"results":[{"file":{"url":"https://dadesobertes.fgc.cat@evil.example/files/v1.pb"}}]}`, "untrusted fgc file url"},
		{"opaque url", http.StatusOK, `{"results":[{"file":{"url":"https:dadesobertes.fgc.cat/files/v1.pb"}}]}`, "untrusted fgc file url"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			beforeCalls := calls
			nextStatus = tc.status
			nextBody = tc.body
			_, err := resolve(ctx)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("got err=%v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "evil") || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "169.254") || strings.Contains(err.Error(), "pass") {
				t.Fatalf("error leaked URL or credentials: %q", err.Error())
			}
			if calls != beforeCalls+1 {
				t.Fatalf("expected uncached fetch, calls=%d want %d", calls, beforeCalls+1)
			}
		})
	}
}

func TestRtHTTPHardening(t *testing.T) {
	t.Run("transport and client defaults", func(t *testing.T) {
		tr, ok := rtHTTP.Transport.(*http.Transport)
		if !ok || tr == nil {
			t.Fatalf("expected *http.Transport on rtHTTP, got %T", rtHTTP.Transport)
		}
		if tr.Proxy != nil {
			t.Fatal("expected Proxy to be nil on rtHTTP transport")
		}
		if tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion < tls.VersionTLS12 {
			t.Fatalf("expected TLS MinVersion >= TLS 1.2, got %+v", tr.TLSClientConfig)
		}
		if tr.DialContext == nil {
			t.Fatal("expected custom DialContext on rtHTTP transport")
		}
		if rtHTTP.CheckRedirect == nil {
			t.Fatal("expected CheckRedirect on rtHTTP")
		}
	})

	t.Run("isBlockedOutboundIP classification", func(t *testing.T) {
		blocked := []string{
			"127.0.0.1",
			"127.255.255.254",
			"::1",
			"10.0.0.1",
			"172.16.0.1",
			"192.168.1.1",
			"fc00::1",
			"fd12:3456:789a::1",
			"169.254.169.254",
			"fe80::1",
			"fe80::1%eth0",
			"224.0.0.1",
			"ff02::1",
			"0.0.0.0",
			"0.1.2.3",
			"::",
			"100.64.0.1",
			"::ffff:127.0.0.1",
			"::ffff:169.254.169.254",
			"::ffff:10.0.0.1",
		}
		for _, raw := range blocked {
			ip := netip.MustParseAddr(raw)
			if !isBlockedOutboundIP(ip) {
				t.Errorf("isBlockedOutboundIP(%s) = false, want true", raw)
			}
		}
		allowed := []string{
			"1.1.1.1",
			"8.8.8.8",
			"2606:4700:4700::1111",
			"::ffff:1.1.1.1",
		}
		for _, raw := range allowed {
			ip := netip.MustParseAddr(raw)
			if isBlockedOutboundIP(ip) {
				t.Errorf("isBlockedOutboundIP(%s) = true, want false", raw)
			}
		}
	})

	t.Run("default rtHTTP rejects loopback httptest server", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			_, _ = w.Write([]byte("should-not-reach"))
		}))
		defer srv.Close()

		_, err := rtFetch(context.Background(), srv.URL+"/secret?token=abc")
		if err == nil {
			t.Fatal("expected loopback request to be rejected, got nil")
		}
		if !strings.Contains(err.Error(), "non-public") {
			t.Fatalf("unexpected error: %q", err.Error())
		}
		if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "secret") {
			t.Fatalf("error leaked URL or IP: %q", err.Error())
		}
		if hits.Load() != 0 {
			t.Fatalf("loopback server received %d hits, want 0", hits.Load())
		}
	})

	t.Run("safe dialer rejects private DNS answers", func(t *testing.T) {
		cases := []struct {
			name string
			ips  []netip.Addr
		}{
			{"loopback", []netip.Addr{netip.MustParseAddr("127.0.0.1")}},
			{"private", []netip.Addr{netip.MustParseAddr("10.0.0.5")}},
			{"link-local metadata", []netip.Addr{netip.MustParseAddr("169.254.169.254")}},
			{"mixed public and private", []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("192.168.1.10")}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dial := newSafeDialContext(nil, func(context.Context, string, string) ([]netip.Addr, error) {
					return tc.ips, nil
				})
				conn, err := dial(context.Background(), "tcp", "internal.example:443")
				if conn != nil {
					_ = conn.Close()
				}
				if !errors.Is(err, errBlockedOutboundAddress) {
					t.Fatalf("err = %v, want %v", err, errBlockedOutboundAddress)
				}
			})
		}
	})

	t.Run("rtCheckRedirect limits schemes downgrade and strips Authorization", func(t *testing.T) {
		initialReq, _ := http.NewRequest(http.MethodGet, "https://dadesobertes.fgc.cat/api/v1", nil)

		// Enforce 10-redirect cap.
		via10 := make([]*http.Request, rtMaxRedirects)
		for i := range via10 {
			via10[i] = initialReq
		}
		nextReq, _ := http.NewRequest(http.MethodGet, "https://dadesobertes.fgc.cat/api/next", nil)
		if err := rtCheckRedirect(nextReq, via10); err == nil {
			t.Fatal("expected error at 10 redirects")
		}

		// Reject HTTPS-to-HTTP downgrade and non-HTTPS schemes.
		httpReq, _ := http.NewRequest(http.MethodGet, "http://dadesobertes.fgc.cat/files/v1.pb", nil)
		if err := rtCheckRedirect(httpReq, []*http.Request{initialReq}); err == nil || !strings.Contains(err.Error(), "downgrade") {
			t.Fatalf("expected downgrade error, got %v", err)
		}
		for _, rawURL := range []string{"file:///etc/passwd", "ftp://dadesobertes.fgc.cat/feed.pb", "https://user:pass@dadesobertes.fgc.cat/feed.pb"} {
			badReq, _ := http.NewRequest(http.MethodGet, rawURL, nil)
			if err := rtCheckRedirect(badReq, []*http.Request{initialReq}); err == nil {
				t.Fatalf("expected redirect target %q to be rejected", rawURL)
			}
		}

		// Same-origin HTTPS redirect preserves Authorization.
		sameReq, _ := http.NewRequest(http.MethodGet, "https://dadesobertes.fgc.cat/files/v2.pb", nil)
		sameReq.Header.Set("Authorization", "Bearer tok-same")
		sameReq.Header.Set("User-Agent", "arribo-gtfsrt/1")
		if err := rtCheckRedirect(sameReq, []*http.Request{initialReq}); err != nil {
			t.Fatalf("same-origin https redirect failed: %v", err)
		}
		if got := sameReq.Header.Get("Authorization"); got != "Bearer tok-same" {
			t.Fatalf("same-origin Authorization = %q, want preserved", got)
		}

		// Cross-origin HTTPS redirect strips Authorization and other auth headers.
		crossReq, _ := http.NewRequest(http.MethodGet, "https://cdn.example.com/files/v2.pb", nil)
		crossReq.Header.Set("Authorization", "Bearer tok-secret")
		crossReq.Header.Set("ApiKey", "key-secret")
		crossReq.Header.Set("Cookie", "sid=secret")
		crossReq.Header.Set("User-Agent", "arribo-gtfsrt/1")
		if err := rtCheckRedirect(crossReq, []*http.Request{initialReq}); err != nil {
			t.Fatalf("cross-origin https redirect failed: %v", err)
		}
		for _, h := range []string{"Authorization", "ApiKey", "Cookie"} {
			if got := crossReq.Header.Get(h); got != "" {
				t.Fatalf("header %s not stripped on cross-origin redirect: %q", h, got)
			}
		}
		if got := crossReq.Header.Get("User-Agent"); got != "arribo-gtfsrt/1" {
			t.Fatalf("User-Agent = %q, want %q", got, "arribo-gtfsrt/1")
		}
	})

	t.Run("rtFetchAuth blocks HTTPS-to-HTTP redirect end-to-end", func(t *testing.T) {
		var httpHits atomic.Int32
		httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			httpHits.Add(1)
			_, _ = w.Write([]byte("should-not-be-fetched"))
		}))
		defer httpTarget.Close()

		httpsOrigin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, httpTarget.URL+"/downgraded.pb", http.StatusFound)
		}))
		defer httpsOrigin.Close()

		pool := x509.NewCertPool()
		pool.AddCert(httpsOrigin.Certificate())
		tr := newTransport(pool)
		withTestRTTransport(t, tr)
		t.Cleanup(func() { tr.CloseIdleConnections() })

		_, err := rtFetchAuth(context.Background(), httpsOrigin.URL+"/start", "Bearer secret-tok")
		if err == nil {
			t.Fatal("expected HTTPS-to-HTTP redirect to fail, got nil")
		}
		if !strings.Contains(err.Error(), "downgrade") {
			t.Fatalf("expected downgrade error, got %q", err.Error())
		}
		if strings.Contains(err.Error(), httpTarget.URL) || strings.Contains(err.Error(), httpsOrigin.URL) || strings.Contains(err.Error(), "secret-tok") {
			t.Fatalf("error leaked URL or token: %q", err.Error())
		}
		if httpHits.Load() != 0 {
			t.Fatalf("downgraded HTTP target received %d hits, want 0", httpHits.Load())
		}
	})
}

func TestTrackVisits(t *testing.T) {
	ctx := context.Background()

	makeFM := func(trips map[string][][2]any) *FeedMessage {
		fm := &FeedMessage{}
		now := time.Now().Unix()
		for tripID, stops := range trips {
			tu := &TripUpdate{Trip: TripDescriptor{TripID: tripID}}
			for _, st := range stops {
				stopID := st[0].(string)
				offset := st[1].(int64)
				tm := now + offset
				d := int32(60)
				tu.StopTimeUpdates = append(tu.StopTimeUpdates, StopTimeUpdate{
					StopID:  stopID,
					Arrival: &StopTimeEvent{Time: tm, hasTime: true, Delay: d, hasDelay: true},
				})
			}
			fm.Entities = append(fm.Entities, Entity{ID: tripID, TripUpdate: tu})
		}
		return fm
	}

	t.Run("area filtering with timetable enriches LineCode and StopName", func(t *testing.T) {
		now := time.Now().In(madrid)
		today := now.Format("20060102")
		ref, err := gtfsServiceDayRef(today)
		if err != nil {
			t.Fatal(err)
		}
		fmtHMS := func(sec int64) string {
			return fmt.Sprintf("%02d:%02d:%02d", sec/3600, (sec%3600)/60, sec%60)
		}
		secA := now.Unix() - ref.Unix() + 60
		secB := secA + 180
		tt := openRailTestTimetableWith(t, map[string]string{
			"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,FGC,https://fgc.cat,Europe/Madrid\n",
			"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\nR_L6,A,L6,Sarria,2\n",
			"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\nR_L6,S,T_IN,Pl. Catalunya,0,\n",
			"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nA,Sarria,41.40,2.12,0,\nB,Pl. Catalunya,41.38,2.17,0,\n",
			"stop_times.txt": fmt.Sprintf("trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT_IN,%s,%s,A,1\nT_IN,%s,%s,B,2\n", fmtHMS(secA), fmtHMS(secA), fmtHMS(secB), fmtHMS(secB)),
			"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20271231\n",
		})
		p := &rtPoller{
			src: rtSource{AgencyID: "fgc", Mode: "rail", bounds: &cataloniaBounds},
			tt:  tt,
		}
		predA := ref.Unix() + secA + 60
		predB := ref.Unix() + secB + 60
		d := int32(60)
		fm1 := &FeedMessage{Entities: []Entity{
			{ID: "T_IN", TripUpdate: &TripUpdate{
				Trip: TripDescriptor{TripID: "T_IN", StartDate: today},
				StopTimeUpdates: []StopTimeUpdate{
					{StopID: "A", Departure: &StopTimeEvent{Time: predA, hasTime: true, Delay: d, hasDelay: true}},
					{StopID: "B", Arrival: &StopTimeEvent{Time: predB, hasTime: true, Delay: d, hasDelay: true}},
				},
			}},
			{ID: "T_OUT", TripUpdate: &TripUpdate{
				Trip: TripDescriptor{TripID: "T_OUT", StartDate: today},
				StopTimeUpdates: []StopTimeUpdate{
					{StopID: "Z1", Arrival: &StopTimeEvent{Time: predA, hasTime: true, Delay: d, hasDelay: true}},
					{StopID: "Z2", Arrival: &StopTimeEvent{Time: predB, hasTime: true, Delay: d, hasDelay: true}},
				},
			}},
		}}
		fm2 := &FeedMessage{Entities: []Entity{
			{ID: "T_IN", TripUpdate: &TripUpdate{
				Trip: TripDescriptor{TripID: "T_IN", StartDate: today},
				StopTimeUpdates: []StopTimeUpdate{
					{StopID: "B", Arrival: &StopTimeEvent{Time: predB, hasTime: true, Delay: d, hasDelay: true}},
				},
			}},
			{ID: "T_OUT", TripUpdate: &TripUpdate{
				Trip: TripDescriptor{TripID: "T_OUT", StartDate: today},
				StopTimeUpdates: []StopTimeUpdate{
					{StopID: "Z2", Arrival: &StopTimeEvent{Time: predB, hasTime: true, Delay: d, hasDelay: true}},
				},
			}},
		}}
		p.trackVisits(ctx, fm1)
		p.trackVisits(ctx, fm2)

		visits := p.takeRailVisits()
		if len(visits) != 1 {
			t.Fatalf("expected 1 visit (only timetable trip), got %+v", visits)
		}
		if visits[0].TripID != "T_IN" || visits[0].StopID != "A" || visits[0].LineCode != "L6" || visits[0].StopName != "Sarria" {
			t.Fatalf("unexpected enriched visit: %+v", visits[0])
		}
		// Second drain returns nil.
		if again := p.takeRailVisits(); again != nil {
			t.Fatalf("expected nil on second takeRailVisits, got %v", again)
		}
	})

	t.Run("area filtering without timetable uses snap.Vehicles", func(t *testing.T) {
		p := &rtPoller{
			src: rtSource{AgencyID: "renfe_rodalies", Mode: "rail", bounds: &cataloniaBounds},
		}
		p.snap.Store(&rtSnapshot{
			Vehicles: []rtVehicle{{TripID: "IN_AREA"}},
		})

		fm1 := makeFM(map[string][][2]any{
			"IN_AREA":  {{"S1", int64(120)}, {"S2", int64(300)}},
			"OUT_AREA": {{"S1", int64(120)}, {"S2", int64(300)}},
		})
		// Include an entity with nil TripUpdate to exercise the skip branch.
		fm1.Entities = append(fm1.Entities, Entity{ID: "VEH_ONLY"})
		p.trackVisits(ctx, fm1)

		p.trackVisits(ctx, makeFM(map[string][][2]any{
			"IN_AREA":  {{"S2", int64(300)}},
			"OUT_AREA": {{"S2", int64(300)}},
		}))

		visits := p.takeRailVisits()
		if len(visits) != 1 || visits[0].TripID != "IN_AREA" || visits[0].StopID != "S1" {
			t.Fatalf("expected only IN_AREA visit, got %+v", visits)
		}
	})

	t.Run("evicts oldest visits beyond rtMaxPending and accounts droppedVisits", func(t *testing.T) {
		p := &rtPoller{
			src: rtSource{AgencyID: "renfe_rodalies", Mode: "rail"},
		}
		// Pre-fill pending to rtMaxPending so any newly closed visits trigger eviction.
		p.pending = make([]railVisit, rtMaxPending)
		for i := 0; i < rtMaxPending; i++ {
			p.pending[i] = railVisit{TripID: "seed", StopID: "S", ScheduledUnix: int64(i)}
		}

		p.trackVisits(ctx, makeFM(map[string][][2]any{
			"NEW1": {{"S1", int64(120)}, {"S2", int64(300)}},
			"NEW2": {{"S1", int64(120)}, {"S2", int64(300)}},
		}))
		p.trackVisits(ctx, makeFM(map[string][][2]any{
			"NEW1": {{"S2", int64(300)}},
			"NEW2": {{"S2", int64(300)}},
		}))

		if p.droppedVisits != 2 {
			t.Fatalf("droppedVisits = %d, want 2", p.droppedVisits)
		}
		if p.closedVisits != 2 {
			t.Fatalf("closedVisits = %d, want 2", p.closedVisits)
		}
		visits := p.takeRailVisits()
		if len(visits) != rtMaxPending {
			t.Fatalf("len(visits) = %d, want %d", len(visits), rtMaxPending)
		}
		// Oldest two (ScheduledUnix 0 and 1) must be evicted; first remaining is ScheduledUnix 2.
		if visits[0].ScheduledUnix != 2 {
			t.Errorf("oldest remaining ScheduledUnix = %d, want 2", visits[0].ScheduledUnix)
		}
		// Newest two visits must be at the tail.
		tail := map[string]bool{
			visits[len(visits)-1].TripID: true,
			visits[len(visits)-2].TripID: true,
		}
		if !tail["NEW1"] || !tail["NEW2"] {
			t.Errorf("expected NEW1 and NEW2 at tail, got %+v", visits[len(visits)-2:])
		}
		if len(p.takeRailVisits()) != 0 {
			t.Errorf("expected empty queue after drain")
		}
	})
}

func TestPollLogSnapshot(t *testing.T) {
	p := &rtPoller{src: rtSource{AgencyID: "test_log", Mode: "rail"}}
	// Nil snapshot is a no-op.
	p.logSnapshot()

	// Snapshot with delays, LD error, vehicles error, and trips error.
	p.snap.Store(&rtSnapshot{
		AgencyID:    "test_log",
		Vehicles:    []rtVehicle{{HasDelayFromTripUpdate: true}, {HasDelayFromTripUpdate: false}},
		TripDelays:  map[string]int32{"T1": -30, "T2": 60, "T3": 240},
		TripUpdates: 3,
		LDVehicles:  1,
		LDDropped:   2,
		LDErr:       "HTTP 503",
		VehiclesErr: "HTTP 502",
		TripsErr:    "HTTP 429",
	})
	p.logSnapshot()

	// Snapshot with LD lag.
	p.snap.Store(&rtSnapshot{
		AgencyID: "test_log",
		LDLagSec: 1800,
	})
	p.logSnapshot()
}

func TestPollSyncTimetable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)

	const agency = "sync_test_rail"
	gtfsDir := filepath.Join(dir, "gtfs")
	if err := os.MkdirAll(gtfsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(dir, "feed.zip")
	dbPath := filepath.Join(gtfsDir, agency+".db")
	writeTestZip(t, zipPath, railTestFeed())
	if code := runGtfsImport([]string{agency, zipPath, dbPath}); code != 0 {
		t.Fatalf("import exit %d", code)
	}

	p := &rtPoller{src: rtSource{AgencyID: agency, Mode: "rail"}}
	t.Cleanup(func() {
		rtCatalog.Delete(agency)
		if p.tt != nil {
			_ = p.tt.db.Close()
		}
	})

	ctx := context.Background()
	p.syncTimetable(ctx)
	if p.tt == nil || !p.logNext {
		t.Fatalf("expected timetable opened and logNext=true, got tt=%v logNext=%v", p.tt, p.logNext)
	}
	if _, ok := rtCatalog.Load(agency); !ok {
		t.Fatalf("expected rtCatalog populated for %s", agency)
	}
	// Second call with unchanged mtime is a no-op.
	p.logNext = false
	p.syncTimetable(ctx)
	if p.logNext {
		t.Fatalf("expected unchanged mtime to skip reopen")
	}
}

func TestNewSafeDialContextOfflineEdgeCases(t *testing.T) {
	t.Run("invalid addr returns split error", func(t *testing.T) {
		dial := newSafeDialContextWithDial(
			func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("dialFn should not be called for invalid addr")
				return nil, nil
			},
			func(context.Context, string, string) ([]netip.Addr, error) {
				t.Fatal("lookup should not be called for invalid addr")
				return nil, nil
			},
		)
		if _, err := dial(context.Background(), "tcp", "missing-port"); err == nil {
			t.Fatal("expected error for addr without port, got nil")
		}
	})

	t.Run("literal public IP dials directly without DNS lookup", func(t *testing.T) {
		cases := []struct {
			name     string
			input    string
			wantAddr string
		}{
			{"ipv4", "1.1.1.1:443", "1.1.1.1:443"},
			{"ipv4-mapped ipv6", "[::ffff:8.8.8.8]:8443", "8.8.8.8:8443"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var gotNet, gotAddr string
				dial := newSafeDialContextWithDial(
					func(_ context.Context, network, addr string) (net.Conn, error) {
						gotNet, gotAddr = network, addr
						c1, c2 := net.Pipe()
						t.Cleanup(func() {
							_ = c1.Close()
							_ = c2.Close()
						})
						return c1, nil
					},
					func(context.Context, string, string) ([]netip.Addr, error) {
						t.Fatal("lookup must not be called for literal IP")
						return nil, nil
					},
				)
				conn, err := dial(context.Background(), "tcp", tc.input)
				if err != nil {
					t.Fatalf("dial(%q) failed: %v", tc.input, err)
				}
				if conn == nil {
					t.Fatal("expected non-nil conn")
				}
				if gotNet != "tcp" || gotAddr != tc.wantAddr {
					t.Fatalf("dialFn got (%q, %q), want (%q, %q)", gotNet, gotAddr, "tcp", tc.wantAddr)
				}
			})
		}
	})

	t.Run("network family maps to lookupNet", func(t *testing.T) {
		cases := []struct {
			network   string
			wantQuery string
			ip        netip.Addr
		}{
			{"tcp", "ip", netip.MustParseAddr("1.1.1.1")},
			{"tcp4", "ip4", netip.MustParseAddr("1.1.1.1")},
			{"udp4", "ip4", netip.MustParseAddr("8.8.8.8")},
			{"tcp6", "ip6", netip.MustParseAddr("2606:4700:4700::1111")},
			{"udp6", "ip6", netip.MustParseAddr("2001:4860:4860::8888")},
		}
		for _, tc := range cases {
			t.Run(tc.network, func(t *testing.T) {
				var gotLookupNet, gotHost string
				dial := newSafeDialContextWithDial(
					func(context.Context, string, string) (net.Conn, error) {
						c1, c2 := net.Pipe()
						t.Cleanup(func() {
							_ = c1.Close()
							_ = c2.Close()
						})
						return c1, nil
					},
					func(_ context.Context, network, host string) ([]netip.Addr, error) {
						gotLookupNet, gotHost = network, host
						return []netip.Addr{tc.ip}, nil
					},
				)
				conn, err := dial(context.Background(), tc.network, "feed.example.test:443")
				if err != nil {
					t.Fatalf("dial(%q) failed: %v", tc.network, err)
				}
				if conn == nil {
					t.Fatal("expected non-nil conn")
				}
				if gotLookupNet != tc.wantQuery || gotHost != "feed.example.test" {
					t.Fatalf("lookup got (%q, %q), want (%q, %q)", gotLookupNet, gotHost, tc.wantQuery, "feed.example.test")
				}
			})
		}
	})

	t.Run("DNS errors and empty results fail without dialing", func(t *testing.T) {
		dnsErr := errors.New("synthetic dns timeout")
		dialErrCase := newSafeDialContextWithDial(
			func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("dialFn should not be called on DNS error")
				return nil, nil
			},
			func(context.Context, string, string) ([]netip.Addr, error) {
				return nil, dnsErr
			},
		)
		if _, err := dialErrCase(context.Background(), "tcp", "broken.example.test:443"); !errors.Is(err, dnsErr) {
			t.Fatalf("err = %v, want %v", err, dnsErr)
		}

		dialEmptyCase := newSafeDialContextWithDial(
			func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("dialFn should not be called on empty DNS answer")
				return nil, nil
			},
			func(context.Context, string, string) ([]netip.Addr, error) {
				return nil, nil
			},
		)
		if _, err := dialEmptyCase(context.Background(), "tcp", "empty.example.test:443"); err == nil || !strings.Contains(err.Error(), "no addresses resolved") {
			t.Fatalf("err = %v, want 'no addresses resolved'", err)
		}
	})

	t.Run("multi-IP failover succeeds on second IP", func(t *testing.T) {
		firstErr := errors.New("connection refused on first IP")
		var tried []string
		dial := newSafeDialContextWithDial(
			func(_ context.Context, _ string, addr string) (net.Conn, error) {
				tried = append(tried, addr)
				if len(tried) == 1 {
					return nil, firstErr
				}
				c1, c2 := net.Pipe()
				t.Cleanup(func() {
					_ = c1.Close()
					_ = c2.Close()
				})
				return c1, nil
			},
			func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{
					netip.MustParseAddr("1.1.1.1"),
					netip.MustParseAddr("8.8.8.8"),
				}, nil
			},
		)
		conn, err := dial(context.Background(), "tcp", "multi.example.test:443")
		if err != nil {
			t.Fatalf("expected failover to succeed, got %v", err)
		}
		if conn == nil {
			t.Fatal("expected non-nil conn")
		}
		if len(tried) != 2 || tried[0] != "1.1.1.1:443" || tried[1] != "8.8.8.8:443" {
			t.Fatalf("tried = %v, want [1.1.1.1:443 8.8.8.8:443]", tried)
		}
	})

	t.Run("multi-IP failover returns last error when all fail", func(t *testing.T) {
		err1 := errors.New("first dial failed")
		err2 := errors.New("second dial failed")
		attempt := 0
		dial := newSafeDialContextWithDial(
			func(context.Context, string, string) (net.Conn, error) {
				attempt++
				if attempt == 1 {
					return nil, err1
				}
				return nil, err2
			},
			func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{
					netip.MustParseAddr("1.1.1.1"),
					netip.MustParseAddr("8.8.8.8"),
				}, nil
			},
		)
		conn, err := dial(context.Background(), "tcp", "allfail.example.test:443")
		if conn != nil {
			_ = conn.Close()
			t.Fatal("expected nil conn when all dials fail")
		}
		if !errors.Is(err, err2) {
			t.Fatalf("err = %v, want last error %v", err, err2)
		}
		if attempt != 2 {
			t.Fatalf("attempt = %d, want 2", attempt)
		}
	})
}

func TestRtNextIntervalEdgeCases(t *testing.T) {
	const key = "rt:test_edge:trips"
	t.Cleanup(func() { upstreamGuard.reset(key) })

	// Nil guard falls back to upstreamGuard; zero/negative normalEvery defaults to 30s.
	if got := rtNextInterval(nil, key, 0, nil); got != 30*time.Second {
		t.Fatalf("rtNextInterval(nil, 0, nil) = %v, want 30s", got)
	}
	if got := rtNextInterval(nil, key, -5*time.Second, nil); got != 30*time.Second {
		t.Fatalf("rtNextInterval(nil, -5s, nil) = %v, want 30s", got)
	}

	// normalEvery*8 > rtMaxBackoff raises maxBackoff ceiling.
	guard := newUpstreamBackoff()
	normal := time.Minute // 8m > rtMaxBackoff (5m)
	d := rtNextInterval(guard, key, normal, &upstreamHTTPError{StatusCode: http.StatusServiceUnavailable})
	if d < normal || d > normal*8 {
		t.Fatalf("backoff = %v, want within [%v, %v]", d, normal, normal*8)
	}
}

func TestRtPollerRunAllTimersBackoffLogNextAndCancel(t *testing.T) {
	origAlert := railAlertEvery
	origGeo := fgcGeotrenEvery
	origRM := renfeMapEvery
	origTMB := tmbMetroEvery
	railAlertEvery = 8 * time.Millisecond
	fgcGeotrenEvery = 8 * time.Millisecond
	renfeMapEvery = 8 * time.Millisecond
	tmbMetroEvery = 8 * time.Millisecond
	t.Cleanup(func() {
		railAlertEvery = origAlert
		fgcGeotrenEvery = origGeo
		renfeMapEvery = origRM
		tmbMetroEvery = origTMB
	})

	var tripCalls, vehCalls, alertCalls, geoCalls, rmCalls, tmbCalls atomic.Int32
	emptyFeed := pollTestFeed(1795546731)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/trips":
			if tripCalls.Add(1) == 1 {
				http.Error(w, "trip fail", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(emptyFeed)
		case "/vehicles":
			if vehCalls.Add(1) == 1 {
				http.Error(w, "veh fail", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(emptyFeed)
		case "/alerts":
			if alertCalls.Add(1) == 1 {
				http.Error(w, "alert fail", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(emptyFeed)
		case "/geotren":
			if geoCalls.Add(1) == 1 {
				http.Error(w, "geo fail", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/renfemap":
			if rmCalls.Add(1) == 1 {
				http.Error(w, "rm fail", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"trenes":[]}`))
		case "/tmbmetro":
			if tmbCalls.Add(1) == 1 {
				http.Error(w, "tmb fail", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"linies":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	// Open a real timetable so run()'s defer closes p.tt.db on cancellation.
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	zipPath := filepath.Join(dir, "feed.zip")
	dbPath := filepath.Join(dir, "run_test.db")
	writeTestZip(t, zipPath, railTestFeed())
	if code := runGtfsImport([]string{"run_test", zipPath, dbPath}); code != 0 {
		t.Fatalf("import exit %d", code)
	}
	tt, err := openRtTimetable(dbPath)
	if err != nil {
		t.Fatalf("openRtTimetable: %v", err)
	}

	p := &rtPoller{
		src: rtSource{
			AgencyID:     "run_test",
			Mode:         "rail",
			tripURL:      fixedURL(srv.URL + "/trips"),
			vehicleURL:   fixedURL(srv.URL + "/vehicles"),
			alertURL:     fixedURL(srv.URL + "/alerts"),
			geotrenURL:   srv.URL + "/geotren",
			renfeMapURL:  srv.URL + "/renfemap",
			tmbMetroURL:  srv.URL + "/tmbmetro",
			vehicleEvery: 8 * time.Millisecond,
			tripEvery:    8 * time.Millisecond,
			noHistory:    true,
		},
		tt:      tt,
		logNext: true,
		guard:   newUpstreamBackoff(),
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go p.run(ctx, &wg)

	deadline := time.Now().Add(3 * time.Second)
	for {
		if tripCalls.Load() >= 2 && vehCalls.Load() >= 2 && alertCalls.Load() >= 2 &&
			geoCalls.Load() >= 2 && rmCalls.Load() >= 2 && tmbCalls.Load() >= 2 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			wg.Wait()
			t.Fatalf("timed out waiting for timers: trips=%d veh=%d alerts=%d geo=%d rm=%d tmb=%d",
				tripCalls.Load(), vehCalls.Load(), alertCalls.Load(), geoCalls.Load(), rmCalls.Load(), tmbCalls.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	wg.Wait()

	if p.snap.Load() == nil {
		t.Fatal("expected snapshot published by poller")
	}
	// sharedRailTT owns the timetable DB handle; poller cancel leaves sharedRailTT open.
	if p.tt != tt || tt.db.Ping() != nil {
		t.Fatal("expected sharedRailTT handle to remain open on poller cancel")
	}
}

func TestPollTripsAMBAndTRAM(t *testing.T) {
	t.Run("AMB 30-minute tripUpdateSoon filter and liveDelaysLive recording", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("DATA_DIR", dir)
		gtfsDir := filepath.Join(dir, "gtfs")
		if err := os.MkdirAll(gtfsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		ambFiles := map[string]string{
			"routes.txt":     "route_id,route_short_name,route_long_name,route_type,route_color\nR_B25,B25,Barcelona - Badalona,3,FFCC00\n",
			"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\nS1,Pl. Urquinaona,41.3890,2.1730\nS2,Badalona,41.4500,2.2470\n",
			"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nSVC,1,1,1,1,1,1,1,20200101,20351231\n",
			"trips.txt":      "route_id,service_id,trip_id,direction_id,trip_headsign\nR_B25,SVC,T_SOON,0,Badalona\nR_B25,SVC,T_FAR,0,Badalona\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT_SOON,08:00:00,08:00:00,S1,1\nT_SOON,08:15:00,08:15:00,S2,2\nT_FAR,09:00:00,09:00:00,S1,1\nT_FAR,09:15:00,09:15:00,S2,2\n",
		}
		zipPath := filepath.Join(dir, "amb.zip")
		dbPath := filepath.Join(gtfsDir, ambAgencyID+".db")
		writeTestZip(t, zipPath, ambFiles)
		if code := runGtfsImport([]string{ambAgencyID, zipPath, dbPath}); code != 0 {
			t.Fatalf("import exit %d", code)
		}

		// Isolate liveDelaysLive bucket for ambAgencyID.
		liveDelaysLive.mu.Lock()
		origBucket := liveDelaysLive.byAgency[ambAgencyID]
		liveDelaysLive.byAgency[ambAgencyID] = &liveDelayBucket{lastSeen: map[string]int64{}}
		liveDelaysLive.mu.Unlock()
		t.Cleanup(func() {
			rtCatalog.Delete(ambAgencyID)
			liveDelaysLive.mu.Lock()
			if origBucket != nil {
				liveDelaysLive.byAgency[ambAgencyID] = origBucket
			} else {
				delete(liveDelaysLive.byAgency, ambAgencyID)
			}
			liveDelaysLive.mu.Unlock()
		})

		const feedTS uint64 = 1795546700
		soonArr := int64(feedTS + 300) // 5 min ahead (within 30 min)
		fbArr := int64(feedTS + 600)   // 10 min ahead (within 30 min, routeLine fallback)
		farArr := int64(feedTS + 3600) // 60 min ahead (filtered out by tripUpdateSoon)

		feed := pollTestFeed(feedTS,
			pollTestTripEntity("e1", "T_SOON", "", 0, i32Ptr(120), "", "AMB-101", false,
				pollTestStopTimeUpdate("S1", nil, &soonArr, nil, nil)),
			pollTestTripEntity("e2", "T_ROUTE_FB", "R_B25", 0, i32Ptr(60), "AMB-102", "", false,
				pollTestStopTimeUpdate("S1", nil, &fbArr, nil, nil)),
			pollTestTripEntity("e3", "T_FAR", "R_B25", 0, i32Ptr(300), "", "AMB-999", false,
				pollTestStopTimeUpdate("S1", nil, &farArr, nil, nil)),
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(feed)
		}))
		defer srv.Close()
		withTestRTTransport(t, srv.Client().Transport)

		p := &rtPoller{src: rtSource{
			AgencyID:  ambAgencyID,
			Mode:      "bus",
			tripURL:   fixedURL(srv.URL),
			noHistory: true,
		}}
		t.Cleanup(func() {
			if p.tt != nil {
				_ = p.tt.db.Close()
			}
		})

		if err := p.pollTrips(context.Background()); err != nil {
			t.Fatalf("pollTrips AMB failed: %v", err)
		}
		if p.tripVehicles["T_SOON"] != "AMB-101" || p.tripVehicles["T_ROUTE_FB"] != "AMB-102" {
			t.Fatalf("unexpected tripVehicles: %+v", p.tripVehicles)
		}
		if _, exists := p.tripVehicles["T_FAR"]; exists {
			t.Fatalf("T_FAR should be excluded from tripVehicles, got %+v", p.tripVehicles)
		}

		liveDelaysLive.mu.Lock()
		nSamples := len(liveDelaysLive.byAgency[ambAgencyID].samples)
		liveDelaysLive.mu.Unlock()
		if nSamples != 2 {
			t.Fatalf("expected 2 liveDelaysLive samples for AMB (T_FAR filtered), got %d", nSamples)
		}
	})

	t.Run("TRAM noHistory delay recording and synthesized vehicles", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("DATA_DIR", dir)
		gtfsDir := filepath.Join(dir, "gtfs")
		if err := os.MkdirAll(gtfsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		tramFiles := map[string]string{
			"routes.txt":     "route_id,route_short_name,route_long_name,route_type,route_color\nR_T1,T1,Francesc Macià - Bon Viatge,0,008B5A\n",
			"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\nST1,Francesc Macià,41.3924,2.1444\nST2,L'Illa,41.3895,2.1354\n",
			"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nSVC,1,1,1,1,1,1,1,20200101,20351231\n",
			"trips.txt":      "route_id,service_id,trip_id,direction_id,trip_headsign\nR_T1,SVC,TRAM_T1_1,0,Bon Viatge\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nTRAM_T1_1,08:00:00,08:00:00,ST1,1\nTRAM_T1_1,08:04:00,08:04:00,ST2,2\n",
		}
		zipPath := filepath.Join(dir, "tram.zip")
		dbPath := filepath.Join(gtfsDir, tramTbxAgencyID+".db")
		writeTestZip(t, zipPath, tramFiles)
		if code := runGtfsImport([]string{tramTbxAgencyID, zipPath, dbPath}); code != 0 {
			t.Fatalf("import exit %d", code)
		}

		liveDelaysLive.mu.Lock()
		origBucket := liveDelaysLive.byAgency[tramTbxAgencyID]
		liveDelaysLive.byAgency[tramTbxAgencyID] = &liveDelayBucket{lastSeen: map[string]int64{}}
		liveDelaysLive.mu.Unlock()
		t.Cleanup(func() {
			rtCatalog.Delete(tramTbxAgencyID)
			liveDelaysLive.mu.Lock()
			if origBucket != nil {
				liveDelaysLive.byAgency[tramTbxAgencyID] = origBucket
			} else {
				delete(liveDelaysLive.byAgency, tramTbxAgencyID)
			}
			liveDelaysLive.mu.Unlock()
		})

		nowUnix := time.Now().Unix()
		arrTime := nowUnix + 60
		feed := pollTestFeed(uint64(nowUnix),
			pollTestTripEntity("tr1", "TRAM_T1_1", "R_T1", 0, i32Ptr(90), "TRAM-01", "T1-01", false,
				pollTestStopTimeUpdate("ST2", nil, &arrTime, nil, nil)),
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(feed)
		}))
		defer srv.Close()
		withTestRTTransport(t, srv.Client().Transport)

		p := &rtPoller{src: rtSource{
			AgencyID:  tramTbxAgencyID,
			Mode:      "tram",
			tripURL:   fixedURL(srv.URL),
			noHistory: true,
		}}
		t.Cleanup(func() {
			if p.tt != nil {
				_ = p.tt.db.Close()
			}
		})

		if err := p.pollTrips(context.Background()); err != nil {
			t.Fatalf("pollTrips TRAM failed: %v", err)
		}
		if len(p.synthVehicles) == 0 || p.tripFeedTS == 0 {
			t.Fatalf("expected synthesized TRAM vehicles, got len=%d feedTS=%d", len(p.synthVehicles), p.tripFeedTS)
		}
		if err := p.pollVehicles(context.Background()); err != nil {
			t.Fatalf("pollVehicles TRAM failed: %v", err)
		}
		snap := p.snap.Load()
		if snap == nil || len(snap.Vehicles) == 0 {
			t.Fatalf("expected TRAM synthesized vehicles in snapshot, got %+v", snap)
		}
		liveDelaysLive.mu.Lock()
		nSamples := len(liveDelaysLive.byAgency[tramTbxAgencyID].samples)
		liveDelaysLive.mu.Unlock()
		if nSamples != 1 {
			t.Fatalf("expected 1 liveDelaysLive sample for TRAM, got %d", nSamples)
		}
	})
}

func TestPollSyncTimetableErrorsAndCatalogMerges(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	gtfsDir := filepath.Join(dir, "gtfs")
	if err := os.MkdirAll(gtfsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("corrupt timetable file degrades cleanly without populating catalog", func(t *testing.T) {
		const agency = "sync_corrupt"
		if err := os.WriteFile(filepath.Join(gtfsDir, agency+".db"), []byte("not-a-sqlite-db"), 0o600); err != nil {
			t.Fatal(err)
		}
		p := &rtPoller{src: rtSource{AgencyID: agency, Mode: "rail"}}
		t.Cleanup(func() {
			rtCatalog.Delete(agency)
			if p.tt != nil {
				_ = p.tt.db.Close()
			}
		})
		p.syncTimetable(context.Background())
		if _, ok := rtCatalog.Load(agency); ok {
			t.Fatal("expected rtCatalog not populated for corrupt DB")
		}
	})

	t.Run("missing routes table and missing stop_times table degrade cleanly", func(t *testing.T) {
		// 1. Empty SQLite DB (missing routes table -> catalogRoutes error).
		const agencyNoRoutes = "sync_no_routes"
		db1Path := filepath.Join(gtfsDir, agencyNoRoutes+".db")
		db1, err := sql.Open("sqlite", db1Path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db1.Exec(`CREATE TABLE dummy (id INT);`); err != nil {
			_ = db1.Close()
			t.Fatal(err)
		}
		_ = db1.Close()

		p1 := &rtPoller{src: rtSource{AgencyID: agencyNoRoutes, Mode: "rail"}}
		t.Cleanup(func() {
			rtCatalog.Delete(agencyNoRoutes)
			if p1.tt != nil {
				_ = p1.tt.db.Close()
			}
		})
		p1.syncTimetable(context.Background())
		if p1.tt == nil {
			t.Fatal("expected p1.tt opened even when catalogRoutes fails")
		}
		if _, ok := rtCatalog.Load(agencyNoRoutes); ok {
			t.Fatal("expected rtCatalog empty when catalogRoutes fails")
		}

		// 2. DB with routes table only (catalogRoutes succeeds, lineProfiles fails).
		const agencyNoProfiles = "sync_no_profiles"
		db2Path := filepath.Join(gtfsDir, agencyNoProfiles+".db")
		db2, err := sql.Open("sqlite", db2Path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db2.Exec(`CREATE TABLE routes (route_id TEXT, short_name TEXT, long_name TEXT, color TEXT, text_color TEXT, route_type INTEGER, agency_id TEXT); INSERT INTO routes VALUES ('R1','L1','Line 1','FF0000','FFFFFF',3,'');`); err != nil {
			_ = db2.Close()
			t.Fatal(err)
		}
		_ = db2.Close()

		p2 := &rtPoller{src: rtSource{AgencyID: agencyNoProfiles, Mode: "bus"}}
		t.Cleanup(func() {
			rtCatalog.Delete(agencyNoProfiles)
			if p2.tt != nil {
				_ = p2.tt.db.Close()
			}
		})
		p2.syncTimetable(context.Background())
		v, ok := rtCatalog.Load(agencyNoProfiles)
		if !ok {
			t.Fatal("expected rtCatalog populated despite lineProfiles error")
		}
		if op := v.(*rtCatalogOp); len(op.Lines) != 1 || op.Profiles != nil {
			t.Fatalf("unexpected catalog op: %+v", op)
		}

		// Touch mtime to trigger reopen via sharedRailTT and verify p2.tt refreshes.
		oldTT := p2.tt
		future := time.Now().Add(2 * time.Minute)
		if err := os.Chtimes(db2Path, future, future); err != nil {
			t.Fatal(err)
		}
		p2.syncTimetable(context.Background())
		if p2.tt == nil || p2.tt == oldTT {
			t.Fatal("expected timetable handle to refresh on mtime change")
		}
	})

	t.Run("Lleida and gencat_bus catalog merge hooks", func(t *testing.T) {
		prevInter := movLleidaInterurbanStatic.Load()
		t.Cleanup(func() {
			movLleidaInterurbanStatic.Store(prevInter)
			rtCatalog.Delete(movLleidaAgencyID)
			rtCatalog.Delete(gencatBusAgencyID)
		})
		movLleidaInterurbanStatic.Store(&movStatic{})

		zipPath := filepath.Join(dir, "merge.zip")
		writeTestZip(t, zipPath, railTestFeed())
		for _, agency := range []string{movLleidaAgencyID, gencatBusAgencyID} {
			dbPath := filepath.Join(gtfsDir, agency+".db")
			if code := runGtfsImport([]string{agency, zipPath, dbPath}); code != 0 {
				t.Fatalf("import %s exit %d", agency, code)
			}
			p := &rtPoller{src: rtSource{AgencyID: agency, Mode: "bus"}}
			t.Cleanup(func() {
				if p.tt != nil {
					_ = p.tt.db.Close()
				}
			})
			p.syncTimetable(context.Background())
			if _, ok := rtCatalog.Load(agency); !ok {
				t.Fatalf("expected rtCatalog populated for %s", agency)
			}
		}
	})

	t.Run("empty routes db preserves existing non-empty rtCatalog", func(t *testing.T) {
		const agency = "sync_preserve_nonempty"
		dbPath := filepath.Join(gtfsDir, agency+".db")
		db, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`CREATE TABLE routes (route_id TEXT, short_name TEXT, long_name TEXT, color TEXT, text_color TEXT, route_type INTEGER, agency_id TEXT);`); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		_ = db.Close()

		existing := &rtCatalogOp{
			AgencyID: agency,
			Mode:     "bus",
			Lines: []rtRoute{
				{Code: "L1", Name: "Can Serrafossà - El Pinar"},
				{Code: "L2", Name: "Can Vallhonrat - El Pinar"},
			},
		}
		rtCatalog.Store(agency, existing)
		p := &rtPoller{src: rtSource{AgencyID: agency, Mode: "bus"}}
		t.Cleanup(func() {
			rtCatalog.Delete(agency)
			if p.tt != nil {
				_ = p.tt.db.Close()
			}
		})

		p.syncTimetable(context.Background())

		v, ok := rtCatalog.Load(agency)
		if !ok {
			t.Fatal("expected rtCatalog entry preserved")
		}
		got := v.(*rtCatalogOp)
		if len(got.Lines) != 2 || got.Lines[0].Code != "L1" {
			t.Fatalf("rtCatalog lines overwritten: got %+v, want 2 preserved lines", got.Lines)
		}
	})
}

func TestDefaultRtSourcesEnvToggles(t *testing.T) {
	allEnv := []string{
		"ARRIBO_RENFE_MAP", "ARRIBO_AMB", "ARRIBO_TRAM", "TRAM_CLIENT_ID", "TRAM_CLIENT_SECRET",
		"ARRIBO_TMB", "TMB_APP_ID", "TMB_APP_KEY", "ARRIBO_GIRONA", "NAP_API_KEY",
		"ARRIBO_MOVENTIS_ALL", "ARRIBO_GENCAT_BUS", "ARRIBO_TARRAGONA", "ARRIBO_REUS",
		"ARRIBO_CATALONIA_URBAN",
	}

	t.Run("defaults without opt-in flags", func(t *testing.T) {
		for _, k := range allEnv {
			t.Setenv(k, "")
		}
		srcs := defaultRtSources()
		if len(srcs) != 2 {
			t.Fatalf("expected 2 default sources (renfe_rodalies, fgc), got %d", len(srcs))
		}
		if srcs[0].AgencyID != "renfe_rodalies" || srcs[0].renfeMapURL != "" || srcs[1].AgencyID != "fgc" {
			t.Fatalf("unexpected default sources: %+v", srcs)
		}
	})

	t.Run("all opt-in flags enabled", func(t *testing.T) {
		t.Setenv("ARRIBO_RENFE_MAP", "1")
		t.Setenv("ARRIBO_AMB", "1")
		t.Setenv("ARRIBO_TRAM", "1")
		t.Setenv("TRAM_CLIENT_ID", "test-cid")
		t.Setenv("TRAM_CLIENT_SECRET", "test-sec")
		t.Setenv("ARRIBO_TMB", "1")
		t.Setenv("TMB_APP_ID", "test-app-id")
		t.Setenv("TMB_APP_KEY", "test-app-key")
		t.Setenv("ARRIBO_GIRONA", "1")
		t.Setenv("NAP_API_KEY", "test-nap-key")
		t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
		t.Setenv("ARRIBO_GENCAT_BUS", "1")
		t.Setenv("ARRIBO_TARRAGONA", "1")
		t.Setenv("ARRIBO_REUS", "1")
		t.Setenv("ARRIBO_CATALONIA_URBAN", "1")

		srcs := defaultRtSources()
		byID := map[string]rtSource{}
		for _, s := range srcs {
			byID[s.AgencyID] = s
		}
		if byID["renfe_rodalies"].renfeMapURL == "" {
			t.Error("expected renfeMapURL populated when ARRIBO_RENFE_MAP=1")
		}
		for _, want := range []string{"renfe_rodalies", "fgc", ambAgencyID, tramTbxAgencyID, tramTbsAgencyID, tmbAgencyID, gironaAgencyID, gencatBusAgencyID, emtTarragonaAgencyID, reusAgencyID} {
			if _, ok := byID[want]; !ok {
				t.Errorf("missing expected source %q when all toggles enabled", want)
			}
		}
	})
}

func TestStartGtfsRtPollersLifecycle(t *testing.T) {
	origPollers := gtfsRtPollers
	origLive := rtLivePollers.Swap(nil)
	t.Cleanup(func() {
		gtfsRtPollers = origPollers
		rtLivePollers.Store(origLive)
	})

	t.Run("disabled when ARRIBO_GTFSRT is unset", func(t *testing.T) {
		t.Setenv("ARRIBO_GTFSRT", "")
		stop := startGtfsRtPollers()
		stop()
		if rtLivePollers.Load() != nil {
			t.Fatal("expected rtLivePollers to remain nil when disabled")
		}
	})

	t.Run("enabled lifecycle runs offline and shuts down cleanly", func(t *testing.T) {
		t.Setenv("DATA_DIR", t.TempDir())
		t.Setenv("ARRIBO_GTFSRT", "1")
		for _, k := range []string{
			"ARRIBO_RENFE_MAP", "ARRIBO_AMB", "ARRIBO_TRAM", "ARRIBO_TMB",
			"ARRIBO_GIRONA", "ARRIBO_MOVENTIS_ALL", "ARRIBO_GENCAT_BUS",
			"ARRIBO_TARRAGONA", "ARRIBO_REUS", "ARRIBO_CATALONIA_URBAN",
		} {
			t.Setenv(k, "")
		}

		offlineTR := gtfsRtRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Status:     "404 Not Found",
				Body:       io.NopCloser(strings.NewReader("")),
				Header:     make(http.Header),
				Request:    r,
			}, nil
		})
		withTestRTTransport(t, offlineTR)
		origDL := gtfsDownloadTransport
		gtfsDownloadTransport = offlineTR
		t.Cleanup(func() { gtfsDownloadTransport = origDL })

		stop := startGtfsRtPollers()
		live := rtLivePollers.Load()
		if live == nil || len(*live) != 2 {
			stop()
			t.Fatalf("expected 2 live pollers, got %v", live)
		}
		stop()
		if rtLivePollers.Load() != nil {
			t.Fatal("expected rtLivePollers to be cleared to nil after stop()")
		}
	})
}

func TestPollTripsTripStopsGating(t *testing.T) {
	ctx := context.Background()
	feedTS := uint64(time.Now().Unix())
	soonTime := int64(feedTS + 600)

	feed := pollTestFeed(feedTS,
		pollTestTripEntity("E1", "T1", "R1", 0, i32Ptr(60), "V1", "BUS-1", false,
			pollTestStopTimeUpdate("", nil, nil, nil, nil),
			pollTestStopTimeUpdate("S1", nil, &soonTime, nil, nil),
			pollTestStopTimeUpdate("S2", nil, nil, nil, nil),
			pollTestStopTimeUpdate("S3", nil, nil, nil, nil),
		),
		pollTestTripEntity("E2", "T2", "R1", 0, i32Ptr(30), "V2", "BUS-2", false,
			pollTestStopTimeUpdate("S10", nil, &soonTime, nil, nil),
			pollTestStopTimeUpdate("S11", nil, nil, nil, nil),
		),
		pollTestTripEntity("E3", "T_CAN", "R1", gtfsTripCanceled, i32Ptr(0), "", "", false,
			pollTestStopTimeUpdate("S99", nil, &soonTime, nil, nil),
		),
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(feed)
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	t.Run("fgc keeps all non-empty stops in order", func(t *testing.T) {
		p := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail", tripURL: fixedURL(srv.URL), noHistory: true}}
		if err := p.pollTrips(ctx); err != nil {
			t.Fatalf("pollTrips: %v", err)
		}
		if got := strings.Join(p.tripStops["T1"], ","); got != "S1,S2,S3" {
			t.Errorf("fgc tripStops[T1] = %q, want S1,S2,S3", got)
		}
		if got := strings.Join(p.tripStops["T2"], ","); got != "S10,S11" {
			t.Errorf("fgc tripStops[T2] = %q, want S10,S11", got)
		}
		if _, has := p.tripStops["T_CAN"]; has {
			t.Errorf("fgc canceled trip must not be in tripStops")
		}
	})

	t.Run("amb keeps only first non-empty stop per trip", func(t *testing.T) {
		p := &rtPoller{src: rtSource{AgencyID: ambAgencyID, Mode: "bus", tripURL: fixedURL(srv.URL), noHistory: true}}
		if err := p.pollTrips(ctx); err != nil {
			t.Fatalf("pollTrips: %v", err)
		}
		if got := strings.Join(p.tripStops["T1"], ","); got != "S1" {
			t.Errorf("amb tripStops[T1] = %q, want S1", got)
		}
		if got := strings.Join(p.tripStops["T2"], ","); got != "S10" {
			t.Errorf("amb tripStops[T2] = %q, want S10", got)
		}
		if _, has := p.tripStops["T_CAN"]; has {
			t.Errorf("amb canceled trip must not be in tripStops")
		}
	})

	t.Run("other operators leave tripStops nil", func(t *testing.T) {
		for _, agency := range []string{"renfe_rodalies", tramTbxAgencyID} {
			p := &rtPoller{src: rtSource{AgencyID: agency, Mode: "rail", tripURL: fixedURL(srv.URL), noHistory: true}}
			if err := p.pollTrips(ctx); err != nil {
				t.Fatalf("%s pollTrips: %v", agency, err)
			}
			if p.tripStops != nil {
				t.Errorf("%s tripStops = %v, want nil", agency, p.tripStops)
			}
		}
	})
}

func TestRtFetchPooledBuffers(t *testing.T) {
	ctx := context.Background()

	t.Run("returned slices do not alias pooled buffer across fetches", func(t *testing.T) {
		payload1 := strings.Repeat("A", 4096)
		payload2 := strings.Repeat("B", 4096)
		var call atomic.Int32
		orig := rtHTTP.Transport
		rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := payload1
			if call.Add(1) == 2 {
				body = payload2
			}
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(body)),
				Body:          io.NopCloser(strings.NewReader(body)),
				Header:        make(http.Header),
			}, nil
		})
		t.Cleanup(func() { rtHTTP.Transport = orig })

		b1, err := rtFetch(ctx, "https://example.invalid/feed1")
		if err != nil {
			t.Fatalf("fetch 1: %v", err)
		}
		b2, err := rtFetch(ctx, "https://example.invalid/feed2")
		if err != nil {
			t.Fatalf("fetch 2: %v", err)
		}
		if string(b1) != payload1 {
			t.Fatalf("fetch 1 slice was overwritten by fetch 2 (aliased pooled buffer)")
		}
		if string(b2) != payload2 {
			t.Fatalf("fetch 2 payload mismatch")
		}
		b1[0] = 'Z'
		if b2[0] != 'B' {
			t.Fatalf("mutating fetch 1 slice affected fetch 2 slice")
		}
	})

	t.Run("content-length exceeding rtMaxBody rejected without reading", func(t *testing.T) {
		orig := rtHTTP.Transport
		rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: rtMaxBody + 1,
				Body:          io.NopCloser(errReader{}),
				Header:        make(http.Header),
			}, nil
		})
		t.Cleanup(func() { rtHTTP.Transport = orig })

		_, err := rtFetch(ctx, "https://example.invalid/huge")
		if err == nil || err.Error() != "body too large" {
			t.Fatalf("err = %v, want %q", err, "body too large")
		}
	})

	t.Run("oversized buffer above rtBufPoolMaxCap is dropped on put", func(t *testing.T) {
		big := getRTBuf(rtBufPoolMaxCap + 1024)
		if big.Cap() <= rtBufPoolMaxCap {
			t.Fatalf("expected buffer cap > %d, got %d", rtBufPoolMaxCap, big.Cap())
		}
		putRTBuf(big)
		next := getRTBuf(0)
		defer putRTBuf(next)
		if next == big {
			t.Fatalf("oversized buffer (cap=%d) was retained in rtBufPool", big.Cap())
		}
	})
}

func TestPollTripsFreshnessAndExpiration(t *testing.T) {
	ctx := context.Background()
	feedTS := uint64(time.Now().Unix())
	soonTime := int64(feedTS + 600)

	validFeed := pollTestFeed(feedTS,
		pollTestTripEntity("E1", "T1", "R1", 0, i32Ptr(120), "V1", "BUS-101", false,
			pollTestStopTimeUpdate("S1", nil, &soonTime, nil, nil),
		),
		pollTestTripEntity("E2", "T_CAN", "R1", gtfsTripCanceled, nil, "", "", false),
	)

	var failMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode.Load() {
			http.Error(w, "upstream down", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(validFeed)
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	p := &rtPoller{
		src: rtSource{
			AgencyID:  "renfe_rodalies",
			Mode:      "rail",
			tripURL:   fixedURL(srv.URL),
			noHistory: true,
		},
	}

	// 1. Successful poll records TripsFetchedAt and TripFeedTimestamp for non-TRAM operators
	// and exposes both on published snapshots.
	if err := p.pollTrips(ctx); err != nil {
		t.Fatalf("pollTrips failed: %v", err)
	}
	if err := p.pollVehicles(ctx); err != nil {
		t.Fatalf("pollVehicles failed: %v", err)
	}
	snap := p.snap.Load()
	if snap == nil {
		t.Fatal("expected snapshot")
	}
	if snap.TripsFetchedAt.IsZero() || snap.TripFeedTimestamp != feedTS {
		t.Fatalf("expected TripsFetchedAt and TripFeedTimestamp=%d on snapshot, got fetched=%v ts=%d",
			feedTS, snap.TripsFetchedAt, snap.TripFeedTimestamp)
	}

	// 2. Brief poll error within trainStaleAfter retains trip data and sets TripsErr.
	p.mu.Lock()
	p.synthVehicles = []rtVehicle{{TripID: "T1"}}
	p.mu.Unlock()
	failMode.Store(true)
	if err := p.pollTrips(ctx); err == nil {
		t.Fatal("expected pollTrips error on HTTP 503")
	}
	p.mu.Lock()
	if p.terr != "HTTP 503" || p.trip["T1"] != 120 || p.tripVehicles["T1"] != "BUS-101" ||
		!p.canceled["T_CAN"] || len(p.synthVehicles) != 1 {
		p.mu.Unlock()
		t.Fatalf("expected brief error within trainStaleAfter to retain trip state: terr=%q trip=%v veh=%v stops=%v canceled=%v synth=%d",
			p.terr, p.trip, p.tripVehicles, p.tripStops, p.canceled, len(p.synthVehicles))
	}
	// 3. Age timestamps past trainStaleAfter; next poll error expires all retained trip state.
	staleTime := time.Now().Add(-time.Duration(trainStaleAfter("renfe_rodalies")+60) * time.Second)
	p.tripsFetchedAt = staleTime
	p.tripFeedTS = uint64(staleTime.Unix())
	p.mu.Unlock()

	if err := p.pollTrips(ctx); err == nil {
		t.Fatal("expected pollTrips error on HTTP 503")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.terr != "HTTP 503" {
		t.Fatalf("expected TripsErr=HTTP 503, got %q", p.terr)
	}
	if len(p.trip) != 0 || len(p.tripVehicles) != 0 || len(p.tripStops) != 0 ||
		len(p.canceled) != 0 || len(p.synthVehicles) != 0 || p.trips != 0 {
		t.Fatalf("expected stale trip state to be cleared on error, got trip=%v veh=%v stops=%v canceled=%v synth=%d trips=%d",
			p.trip, p.tripVehicles, p.tripStops, p.canceled, len(p.synthVehicles), p.trips)
	}
}

func TestRtPollerSharesSharedRailTTAndPreservesHandleOnCancel(t *testing.T) {
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	gtfsDir := filepath.Join(dir, "gtfs")
	if err := os.MkdirAll(gtfsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	const agency = "shared_tt_test"
	t.Cleanup(func() { rtCatalog.Delete(agency) })
	zipPath := filepath.Join(dir, "feed.zip")
	dbPath := filepath.Join(gtfsDir, agency+".db")
	writeTestZip(t, zipPath, railTestFeed())
	if code := runGtfsImport([]string{agency, zipPath, dbPath}); code != 0 {
		t.Fatalf("import exit %d", code)
	}

	p := &rtPoller{
		src: rtSource{
			AgencyID:     agency,
			Mode:         "rail",
			vehicleEvery: 50 * time.Millisecond,
			tripEvery:    50 * time.Millisecond,
			noHistory:    true,
		},
		guard: newUpstreamBackoff(),
	}

	p.syncTimetable(context.Background())
	if p.tt == nil {
		t.Fatal("expected p.tt to be populated by syncTimetable")
	}
	sharedTT, err := sharedRailTT.get(agency)
	if err != nil {
		t.Fatalf("sharedRailTT.get: %v", err)
	}
	if p.tt != sharedTT {
		t.Fatalf("expected p.tt (%p) == sharedRailTT.get (%p)", p.tt, sharedTT)
	}

	// Run and immediately cancel the poller; the shared handle must stay usable.
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go p.run(ctx, &wg)
	time.Sleep(15 * time.Millisecond)
	cancel()
	wg.Wait()

	if err := sharedTT.db.Ping(); err != nil {
		t.Fatalf("sharedRailTT handle was closed on poller cancellation: %v", err)
	}
	if routes, err := sharedTT.catalogRoutes(context.Background()); err != nil || len(routes) == 0 {
		t.Fatalf("sharedRailTT query failed after poller cancellation: routes=%d err=%v", len(routes), err)
	}
}
