package main

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestRailDeparturesPostMidnightDSTMerge(t *testing.T) {
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST_ORIG,Synth Origin,41.5000,2.4000,0,\n" +
			"ST_DEST,Synth Dest,41.5100,2.4100,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SAT,0,0,0,0,0,1,0,20260101,20261231\n" +
			"SUN,0,0,0,0,0,0,1,20260101,20261231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			// Saturday post-midnight trips (yesterday service day on Sunday DST nights).
			"R1,SAT,sat_2550,Dest,0,\n" +
			"R1,SAT,sat_2630,Dest,0,\n" +
			"R1,SAT,sat_2740,Dest,0,\n" +
			// Sunday early-morning trips (today service day on Sunday DST nights).
			"R1,SUN,sun_0215,Dest,0,\n" +
			"R1,SUN,sun_0300,Dest,0,\n" +
			"R1,SUN,sun_0310,Dest,0,\n" +
			"R1,SUN,sun_0345,Dest,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"sat_2550,25:50:00,25:50:00,ST_ORIG,1\nsat_2550,26:00:00,26:00:00,ST_DEST,2\n" +
			"sat_2630,26:30:00,26:30:00,ST_ORIG,1\nsat_2630,26:40:00,26:40:00,ST_DEST,2\n" +
			"sat_2740,27:40:00,27:40:00,ST_ORIG,1\nsat_2740,27:50:00,27:50:00,ST_DEST,2\n" +
			"sun_0215,02:15:00,02:15:00,ST_ORIG,1\nsun_0215,02:25:00,02:25:00,ST_DEST,2\n" +
			"sun_0300,03:00:00,03:00:00,ST_ORIG,1\nsun_0300,03:10:00,03:10:00,ST_DEST,2\n" +
			"sun_0310,03:10:00,03:10:00,ST_ORIG,1\nsun_0310,03:20:00,03:20:00,ST_DEST,2\n" +
			"sun_0345,03:45:00,03:45:00,ST_ORIG,1\nsun_0345,03:55:00,03:55:00,ST_DEST,2\n",
	}

	tt := openRailTestTimetableWith(t, feed)
	ctx := context.Background()

	cases := []struct {
		name     string
		nowUTC   time.Time
		wantIDs  []string
		wantUnix []int64
	}{
		{
			// Spring-forward 23-hour night (2026-03-29):
			// now = 00:45Z (01:45 CET). Lookback = 1h (23:45Z), window = 2h (02:45Z).
			// SAT ref = 2026-03-27T23:00Z:
			//   sat_2550 -> 00:50Z (01:50 CET)
			//   sat_2630 -> 01:30Z (03:30 CEST)
			//   sat_2740 -> 02:40Z (04:40 CEST)
			// SUN ref = 2026-03-28T22:00Z (noon Mar 29 CEST minus 12h):
			//   sun_0215 -> 00:15Z (01:15 CET, in lookback)
			//   sun_0300 -> 01:00Z (03:00 CEST)
			//   sun_0310 -> 01:10Z (03:10 CEST)
			//   sun_0345 -> 01:45Z (03:45 CEST)
			// Yesterday and today trips interleave, exercising the merge swap loop.
			name:   "spring-forward 23-hour night interleave",
			nowUTC: time.Date(2026, 3, 29, 0, 45, 0, 0, time.UTC),
			wantIDs: []string{
				"sun_0215",
				"sat_2550",
				"sun_0300",
				"sun_0310",
				"sat_2630",
				"sun_0345",
				"sat_2740",
			},
			wantUnix: []int64{
				time.Date(2026, 3, 29, 0, 15, 0, 0, time.UTC).Unix(),
				time.Date(2026, 3, 29, 0, 50, 0, 0, time.UTC).Unix(),
				time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC).Unix(),
				time.Date(2026, 3, 29, 1, 10, 0, 0, time.UTC).Unix(),
				time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC).Unix(),
				time.Date(2026, 3, 29, 1, 45, 0, 0, time.UTC).Unix(),
				time.Date(2026, 3, 29, 2, 40, 0, 0, time.UTC).Unix(),
			},
		},
		{
			// Fall-back 25-hour night (2026-10-25):
			// now = 00:15Z (02:15 CEST, first 02:15). Lookback = 1h (23:15Z), window = 2h (02:15Z).
			// SAT ref = 2026-10-23T22:00Z:
			//   sat_2550 -> 23:50Z Oct 24 (01:50 CEST, in lookback)
			//   sat_2630 -> 00:30Z Oct 25 (02:30 CEST, first 02:30)
			//   sat_2740 -> 01:40Z Oct 25 (02:40 CET, second 02:40)
			// SUN ref = 2026-10-24T23:00Z (noon Oct 25 CET minus 12h):
			//   sun_0215 -> 01:15Z Oct 25 (02:15 CET, second 02:15)
			//   sun_0300 -> 02:00Z Oct 25 (03:00 CET)
			//   sun_0310 -> 02:10Z Oct 25 (03:10 CET)
			// Yesterday sat_2740 (01:40Z) is later than today sun_0215 (01:15Z),
			// exercising the merge swap loop across the 25-hour night.
			name:   "fall-back 25-hour night interleave",
			nowUTC: time.Date(2026, 10, 25, 0, 15, 0, 0, time.UTC),
			wantIDs: []string{
				"sat_2550",
				"sat_2630",
				"sun_0215",
				"sat_2740",
				"sun_0300",
				"sun_0310",
			},
			wantUnix: []int64{
				time.Date(2026, 10, 24, 23, 50, 0, 0, time.UTC).Unix(),
				time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC).Unix(),
				time.Date(2026, 10, 25, 1, 15, 0, 0, time.UTC).Unix(),
				time.Date(2026, 10, 25, 1, 40, 0, 0, time.UTC).Unix(),
				time.Date(2026, 10, 25, 2, 0, 0, 0, time.UTC).Unix(),
				time.Date(2026, 10, 25, 2, 10, 0, 0, time.UTC).Unix(),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps, err := tt.departures(ctx, "R1", "ST_ORIG", 0, tc.nowUTC)
			if err != nil {
				t.Fatalf("departures failed: %v", err)
			}
			gotIDs := make([]string, len(deps))
			gotUnix := make([]int64, len(deps))
			for i, d := range deps {
				gotIDs[i] = d.TripID
				gotUnix[i] = d.DepartUnix
			}
			if !reflect.DeepEqual(gotIDs, tc.wantIDs) {
				t.Fatalf("trip order = %v, want %v", gotIDs, tc.wantIDs)
			}
			if !reflect.DeepEqual(gotUnix, tc.wantUnix) {
				t.Fatalf("DepartUnix = %v, want %v", gotUnix, tc.wantUnix)
			}
		})
	}
}

func TestRailDeparturesHorizonGating(t *testing.T) {
	ctx := context.Background()

	t.Run("active feed holiday cancellation exception_type=2 returns empty and calendarExpired=false", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthBus,http://example.invalid,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,L1,Line 1,3\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"ST1,Origin,41.5000,2.4000,0,\n" +
				"ST2,Dest,41.5100,2.4100,0,\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"WK,1,1,1,1,1,0,0,20260101,20261231\n",
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"WK,20261225,2\n", // Friday Nadal cancelled
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"R1,WK,T1,Dest,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T1,08:30:00,08:30:00,ST1,1\n" +
				"T1,08:45:00,08:45:00,ST2,2\n",
		}
		tt := openRailTestTimetableWith(t, feed)
		now := time.Date(2026, 12, 25, 8, 15, 0, 0, madrid)
		deps, expired, err := tt.departuresWithStatus(ctx, "L1", "ST1", 0, now)
		if err != nil {
			t.Fatalf("departuresWithStatus: %v", err)
		}
		if len(deps) != 0 {
			t.Fatalf("expected 0 departures on holiday cancellation, got %d (%+v)", len(deps), deps)
		}
		if expired {
			t.Fatalf("expected calendarExpired=false on active feed, got true")
		}
	})

	t.Run("active feed off-season calendar range returns empty and calendarExpired=false", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthBus,http://example.invalid,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
				"R_SUM,A,SUMMER,Summer Beach,3\n" +
				"R_YR,A,L1,Year Round,3\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"ST1,Origin,41.5000,2.4000,0,\n" +
				"ST2,Dest,41.5100,2.4100,0,\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"SUM,1,1,1,1,1,1,1,20260701,20260831\n" +
				"YR,1,1,1,1,1,1,1,20260101,20261231\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"R_SUM,SUM,T_SUM,Beach,0\n" +
				"R_YR,YR,T_YR,Centre,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T_SUM,10:30:00,10:30:00,ST1,1\n" +
				"T_SUM,10:45:00,10:45:00,ST2,2\n" +
				"T_YR,10:30:00,10:30:00,ST1,1\n" +
				"T_YR,10:45:00,10:45:00,ST2,2\n",
		}
		tt := openRailTestTimetableWith(t, feed)
		now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
		deps, expired, err := tt.departuresWithStatus(ctx, "SUMMER", "ST1", 0, now)
		if err != nil {
			t.Fatalf("departuresWithStatus: %v", err)
		}
		if len(deps) != 0 {
			t.Fatalf("expected 0 departures for off-season route in December, got %d (%+v)", len(deps), deps)
		}
		if expired {
			t.Fatalf("expected calendarExpired=false on active feed, got true")
		}
	})

	t.Run("active calendar_dates-only feed never substitutes past dates onto regular weekday", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthBus,http://example.invalid,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
				"R_PAST,A,PAST,Past Only,3\n" +
				"R_ACT,A,ACT,Active Route,3\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"ST1,Origin,41.5000,2.4000,0,\n" +
				"ST2,Dest,41.5100,2.4100,0,\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"SVC_PAST,0,0,0,0,0,0,0,20260101,20261231\n" +
				"SVC_ACT,0,0,0,0,0,0,0,20260101,20261231\n",
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"SVC_PAST,20261209,1\n" + // past Wednesday
				"SVC_ACT,20261230,1\n", // future Wednesday keeping feed horizon active
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"R_PAST,SVC_PAST,T_PAST,Dest,0\n" +
				"R_ACT,SVC_ACT,T_ACT,Dest,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T_PAST,10:30:00,10:30:00,ST1,1\n" +
				"T_PAST,10:45:00,10:45:00,ST2,2\n" +
				"T_ACT,10:30:00,10:30:00,ST1,1\n" +
				"T_ACT,10:45:00,10:45:00,ST2,2\n",
		}
		tt := openRailTestTimetableWith(t, feed)
		now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid) // Wednesday
		deps, expired, err := tt.departuresWithStatus(ctx, "PAST", "ST1", 0, now)
		if err != nil {
			t.Fatalf("departuresWithStatus: %v", err)
		}
		if len(deps) != 0 {
			t.Fatalf("expected 0 departures for past-only calendar_dates route on active feed, got %d", len(deps))
		}
		if expired {
			t.Fatalf("expected calendarExpired=false, got true")
		}
	})

	t.Run("active calendar_dates-only feed never substitutes Catalan holiday service onto regular weekday", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthBus,http://example.invalid,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,HOL,Holiday Only,3\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"ST1,Origin,41.5000,2.4000,0,\n" +
				"ST2,Dest,41.5100,2.4100,0,\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"SVC_HOL,0,0,0,0,0,0,0,20260101,20261231\n",
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"SVC_HOL,20261225,1\n", // Friday Nadal (Catalan public holiday)
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"R1,SVC_HOL,T_HOL,Dest,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T_HOL,10:30:00,10:30:00,ST1,1\n" +
				"T_HOL,10:45:00,10:45:00,ST2,2\n",
		}
		tt := openRailTestTimetableWith(t, feed)
		// Query on regular Friday 2026-12-18 (feed is active until 2026-12-25).
		now := time.Date(2026, 12, 18, 10, 0, 0, 0, madrid)
		deps, expired, err := tt.departuresWithStatus(ctx, "HOL", "ST1", 0, now)
		if err != nil {
			t.Fatalf("departuresWithStatus: %v", err)
		}
		if len(deps) != 0 {
			t.Fatalf("expected 0 departures on regular Friday when only holiday service exists, got %d", len(deps))
		}
		if expired {
			t.Fatalf("expected calendarExpired=false, got true")
		}
	})

	t.Run("expired calendar.txt feed recovers Pass 2 fallback with calendarExpired=true", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthBus,http://example.invalid,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,L1,Line 1,3\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"ST1,Origin,41.5000,2.4000,0,\n" +
				"ST2,Dest,41.5100,2.4100,0,\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"WK,1,1,1,1,1,0,0,20260101,20260630\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"R1,WK,T1,Dest,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T1,10:30:00,10:30:00,ST1,1\n" +
				"T1,10:45:00,10:45:00,ST2,2\n",
		}
		tt := openRailTestTimetableWith(t, feed)
		now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid) // Wednesday after 2026-06-30
		deps, expired, err := tt.departuresWithStatus(ctx, "L1", "ST1", 0, now)
		if err != nil {
			t.Fatalf("departuresWithStatus: %v", err)
		}
		if len(deps) != 1 || deps[0].TripID != "T1" {
			t.Fatalf("expected 1 fallback departure T1, got %+v", deps)
		}
		wantUnix := time.Date(2026, 12, 16, 10, 30, 0, 0, madrid).Unix()
		if deps[0].DepartUnix != wantUnix {
			t.Fatalf("DepartUnix = %d, want %d", deps[0].DepartUnix, wantUnix)
		}
		if !expired {
			t.Fatalf("expected calendarExpired=true on expired feed fallback, got false")
		}
	})
}

func TestRailDeparturesResponseCalendarExpired(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	stop := rtLineStop{ID: "ST1", Name: "Origin", Lat: 41.5, Lon: 2.4}
	sched := []any{
		O("tripId", "T1", "headsign", "Dest", "directionId", 0.0, "departUnix", float64(now.Unix()+600)),
	}

	defResp := railDeparturesResponse(reportOperators[1], stop, sched, nil, nil, nil, now)
	if defResp.Get("calendarExpired") != false {
		t.Fatalf("default calendarExpired = %v, want false", defResp.Get("calendarExpired"))
	}

	expResp := railDeparturesResponse(reportOperators[1], stop, sched, nil, nil, nil, now, true)
	if expResp.Get("calendarExpired") != true {
		t.Fatalf("explicit calendarExpired = %v, want true", expResp.Get("calendarExpired"))
	}
}

func TestRecordScheduleLiveDelaySkipsExpiredFeed(t *testing.T) {
	const testAgency = "test_expired_live_delay"
	resetLiveDelaysForAgency(t, testAgency)
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	expiredFeed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,ExpiredBus,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,L1,Line 1,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Origin,41.617,0.620,0,\n" +
			"S2,Dest,41.620,0.625,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"WK,1,1,1,1,1,0,0,20260101,20260630\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"R1,WK,T1,Dest,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,10:10:00,10:10:00,S1,1\n" +
			"T1,10:25:00,10:25:00,S2,2\n",
	}
	importTestTimetableInDir(t, tmpDir, testAgency, expiredFeed)

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	expected := time.Date(2026, 12, 16, 10, 14, 0, 0, madrid)
	recordScheduleLiveDelay(context.Background(), testAgency, "L1", "S1", "Origin", 0, expected, now)
	if got := snapshotLiveDelaySamples(testAgency); len(got) != 0 {
		t.Fatalf("expected 0 live delay samples on expired GTFS feed, got %+v", got)
	}
}
