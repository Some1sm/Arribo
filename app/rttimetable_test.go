package main

import (
	"context"
	"testing"
	"time"
)

func TestRtServiceDayRef(t *testing.T) {
	// A normal day: the reference is local midnight.
	ref, err := gtfsServiceDayRef("20261119")
	if err != nil || !ref.Equal(time.Date(2026, 11, 19, 0, 0, 0, 0, madrid)) {
		t.Fatalf("normal day: %v %v", ref, err)
	}
	// Spring-forward day (2026-03-29, clocks 02:00 -> 03:00): noon is CEST,
	// so noon minus 12 h is 23:00 CET on the 28th, and 08:00 on the
	// timetable (28800 s) is 08:00 local, not 09:00.
	ref, err = gtfsServiceDayRef("20260329")
	if err != nil || !ref.Equal(time.Date(2026, 3, 28, 23, 0, 0, 0, madrid)) {
		t.Fatalf("spring-forward day: %v %v", ref, err)
	}
	if got := time.Unix(ref.Unix()+28800, 0).In(madrid); got.Hour() != 8 {
		t.Fatalf("08:00 on the spring-forward day resolves to %v", got)
	}
	// Fall-back day (2026-10-25): noon is CET, so noon minus 12 h is 01:00
	// CEST, an hour after midnight; 08:00 on the timetable is still 08:00.
	ref, _ = gtfsServiceDayRef("20261025")
	if got := time.Unix(ref.Unix()+28800, 0).In(madrid); got.Hour() != 8 {
		t.Fatalf("08:00 on the fall-back day resolves to %v", got)
	}
	if _, err := gtfsServiceDayRef("2026-11-19"); err == nil {
		t.Fatal("bad date accepted")
	}
}

func TestTripUpdateComputedDelayPostMidnightDST(t *testing.T) {
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Origin,41.5000,2.4000,0,\n" +
			"ST2,Mid,41.5100,2.4100,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,night_2430,Mid,0,\n" +
			"R1,ALL,night_2515,Mid,0,\n" +
			"R1,ALL,night_2630,Mid,0,\n" +
			"R1,ALL,night_2730,Mid,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"night_2430,24:20:00,24:20:00,ST1,1\nnight_2430,24:30:00,24:30:00,ST2,2\n" +
			"night_2515,25:05:00,25:05:00,ST1,1\nnight_2515,25:15:00,25:15:00,ST2,2\n" +
			"night_2630,26:20:00,26:20:00,ST1,1\nnight_2630,26:30:00,26:30:00,ST2,2\n" +
			"night_2730,27:20:00,27:20:00,ST1,1\nnight_2730,27:30:00,27:30:00,ST2,2\n",
	}

	tt := openRailTestTimetableWith(t, feed)
	ctx := context.Background()
	ptr := func(v int64) *int64 { return &v }

	cases := []struct {
		name      string
		tripID    string
		startDate string
		stopID    string
		arrival   *int64
		departure *int64
		wantDelay *int32
	}{
		{
			// 20260328 ref = 2026-03-27T23:00:00Z; 26:30:00 = 2026-03-29T01:30:00Z (03:30 CEST).
			name:      "spring-forward eve post-midnight 26:30 +180s",
			tripID:    "night_2630",
			startDate: "20260328",
			stopID:    "ST2",
			arrival:   ptr(time.Date(2026, 3, 29, 1, 33, 0, 0, time.UTC).Unix()),
			wantDelay: func() *int32 { v := int32(180); return &v }(),
		},
		{
			// 20260329 ref = 2026-03-28T22:00:00Z; 24:30:00 = 2026-03-29T22:30:00Z (2026-03-30 00:30 CEST).
			name:      "spring-forward day post-midnight 24:30 -120s",
			tripID:    "night_2430",
			startDate: "20260329",
			stopID:    "ST2",
			arrival:   ptr(time.Date(2026, 3, 29, 22, 28, 0, 0, time.UTC).Unix()),
			wantDelay: func() *int32 { v := int32(-120); return &v }(),
		},
		{
			// 20261024 ref = 2026-10-23T22:00:00Z; 26:30:00 = 2026-10-25T00:30:00Z (first 02:30 CEST).
			name:      "fall-back eve post-midnight 26:30 first 02:30 +240s",
			tripID:    "night_2630",
			startDate: "20261024",
			stopID:    "ST2",
			arrival:   ptr(time.Date(2026, 10, 25, 0, 34, 0, 0, time.UTC).Unix()),
			wantDelay: func() *int32 { v := int32(240); return &v }(),
		},
		{
			// 20261024 ref = 2026-10-23T22:00:00Z; 27:30:00 = 2026-10-25T01:30:00Z (second 02:30 CET).
			name:      "fall-back eve post-midnight 27:30 second 02:30 +60s",
			tripID:    "night_2730",
			startDate: "20261024",
			stopID:    "ST2",
			arrival:   ptr(time.Date(2026, 10, 25, 1, 31, 0, 0, time.UTC).Unix()),
			wantDelay: func() *int32 { v := int32(60); return &v }(),
		},
		{
			// 20261025 ref = 2026-10-24T23:00:00Z; 25:15:00 = 2026-10-26T00:15:00Z (01:15 CET).
			// Arrival is nil so departure fallback is exercised.
			name:      "fall-back day post-midnight 25:15 departure fallback +90s",
			tripID:    "night_2515",
			startDate: "20261025",
			stopID:    "ST2",
			departure: ptr(time.Date(2026, 10, 26, 0, 16, 30, 0, time.UTC).Unix()),
			wantDelay: func() *int32 { v := int32(90); return &v }(),
		},
		{
			name:      "invalid start_date returns nil",
			tripID:    "night_2630",
			startDate: "2026-03-28",
			stopID:    "ST2",
			arrival:   ptr(time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC).Unix()),
			wantDelay: nil,
		},
		{
			name:      "unknown stop returns nil",
			tripID:    "night_2630",
			startDate: "20260328",
			stopID:    "UNKNOWN",
			arrival:   ptr(time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC).Unix()),
			wantDelay: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stu := StopTimeUpdate{StopID: tc.stopID}
			if tc.arrival != nil {
				stu.Arrival = &StopTimeEvent{Time: tc.arrival}
			}
			if tc.departure != nil {
				stu.Departure = &StopTimeEvent{Time: tc.departure}
			}
			tu := &TripUpdate{
				Trip:            TripDescriptor{TripID: tc.tripID, StartDate: tc.startDate},
				StopTimeUpdates: []StopTimeUpdate{stu},
			}
			got := tripUpdateComputedDelay(ctx, tt, tu)
			if tc.wantDelay == nil {
				if got != nil {
					t.Fatalf("got delay %d, want nil", *got)
				}
				return
			}
			if got == nil || *got != *tc.wantDelay {
				t.Fatalf("got delay %v, want %d", got, *tc.wantDelay)
			}
		})
	}

	if got := tripUpdateComputedDelay(ctx, nil, &TripUpdate{Trip: TripDescriptor{TripID: "night_2630", StartDate: "20260328"}}); got != nil {
		t.Fatalf("nil timetable returned %v, want nil", *got)
	}
}
