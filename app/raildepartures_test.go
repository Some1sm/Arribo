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
