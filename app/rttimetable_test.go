package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
				stu.Arrival = &StopTimeEvent{Time: *tc.arrival, hasTime: true}
			}
			if tc.departure != nil {
				stu.Departure = &StopTimeEvent{Time: *tc.departure, hasTime: true}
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

func TestPlatformCodesAndPlatformSQL(t *testing.T) {
	ctx := context.Background()
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station,platform_code\n" +
			"STA_PARENT,Central Station,41.4000,2.1700,1,,\n" +
			"STA_P1,Central Station,41.4001,2.1701,0,STA_PARENT,1\n" +
			"STA_P2,Central Station,41.4002,2.1702,0,STA_PARENT,2\n" +
			"STA_P3,Central Station,41.4003,2.1703,0,STA_PARENT,\n" +
			"STA_END,Terminus,41.4200,2.1900,0,,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,T1,Terminus,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,STA_P1,1\n" +
			"T1,08:15:00,08:15:00,STA_END,2\n",
	}

	tt := openRailTestTimetableWith(t, feed)

	// 1. With stops.platform_code present: returns only sibling platforms with non-empty codes.
	got, err := tt.platformCodes(ctx, "STA_P1")
	if err != nil {
		t.Fatalf("platformCodes: %v", err)
	}
	want := [][2]string{{"STA_P1", "1"}, {"STA_P2", "2"}}
	slices.SortFunc(got, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	if !slices.Equal(got, want) {
		t.Fatalf("platformCodes(STA_P1) = %v, want %v", got, want)
	}
	if sqlExpr := tt.platformSQL("st.stop_id"); !strings.Contains(sqlExpr, "platform_code") {
		t.Fatalf("platformSQL with column = %q, want platform_code expression", sqlExpr)
	}

	// 2. Without stops.platform_code (legacy DB): platformCodes returns nil, nil and platformSQL returns "''".
	legacyDir := t.TempDir()
	zipPath := filepath.Join(legacyDir, "legacy.zip")
	dbPath := filepath.Join(legacyDir, "legacy.db")
	writeTestZip(t, zipPath, feed)
	if err := importGTFS("fgc", zipPath, dbPath, nil, ""); err != nil {
		t.Fatalf("importGTFS: %v", err)
	}
	wdb, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open writable db: %v", err)
	}
	if _, err := wdb.Exec(`ALTER TABLE stops DROP COLUMN platform_code`); err != nil {
		wdb.Close()
		t.Fatalf("drop platform_code: %v", err)
	}
	wdb.Close()

	ttLegacy, err := openRtTimetable(dbPath)
	if err != nil || ttLegacy == nil {
		t.Fatalf("openRtTimetable legacy: %v", err)
	}
	defer ttLegacy.db.Close()

	legacyCodes, err := ttLegacy.platformCodes(ctx, "STA_P1")
	if err != nil || legacyCodes != nil {
		t.Fatalf("legacy platformCodes = (%v, %v), want (nil, nil)", legacyCodes, err)
	}
	if sqlExpr := ttLegacy.platformSQL("st.stop_id"); sqlExpr != "''" {
		t.Fatalf("legacy platformSQL = %q, want \"''\"", sqlExpr)
	}
}

func TestShapePointsThinning(t *testing.T) {
	ctx := context.Background()

	buildShapeCSV := func(shapeID string, count int) string {
		var sb strings.Builder
		for i := 0; i < count; i++ {
			sb.WriteString(fmt.Sprintf("%s,%d,%.5f,%.5f\n", shapeID, i+1, 41.30+float64(i)*0.0001, 2.10+float64(i)*0.0001))
		}
		return sb.String()
	}

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Line 1,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Origin,41.30,2.10,0,\n" +
			"ST2,End,41.40,2.20,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,T1,End,0,SH_SMALL\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,ST1,1\n" +
			"T1,08:30:00,08:30:00,ST2,2\n",
		"shapes.txt": "shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon\n" +
			buildShapeCSV("SH_SMALL", 10) +
			buildShapeCSV("SH_APPEND_LAST", rtMaxShapePoints+50) + // 650 pts -> step 2 -> last idx 649 appended
			buildShapeCSV("SH_EXACT_LAST", rtMaxShapePoints+51), // 651 pts -> step 2 -> last idx 650 hit by stride
	}

	tt := openRailTestTimetableWith(t, feed)

	cases := []struct {
		name      string
		shapeID   string
		totalPts  int
		wantCount int
	}{
		{
			name:      "below rtMaxShapePoints kept untouched",
			shapeID:   "SH_SMALL",
			totalPts:  10,
			wantCount: 10,
		},
		{
			name:      "above rtMaxShapePoints thinned and final point appended",
			shapeID:   "SH_APPEND_LAST",
			totalPts:  rtMaxShapePoints + 50,
			wantCount: (rtMaxShapePoints+50)/2 + 1, // 325 strided + 1 final point = 326
		},
		{
			name:      "above rtMaxShapePoints thinned without duplicating final point",
			shapeID:   "SH_EXACT_LAST",
			totalPts:  rtMaxShapePoints + 51,
			wantCount: (rtMaxShapePoints+51)/2 + 1, // 326 strided (includes index 650)
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pts, err := tt.shapePoints(ctx, tc.shapeID)
			if err != nil {
				t.Fatalf("shapePoints(%s): %v", tc.shapeID, err)
			}
			if len(pts) != tc.wantCount {
				t.Fatalf("len(pts) = %d, want %d", len(pts), tc.wantCount)
			}
			if len(pts) > rtMaxShapePoints+1 {
				t.Fatalf("thinned shape exceeded bound: %d", len(pts))
			}
			wantFirst := [2]float64{41.30, 2.10}
			lastIdx := tc.totalPts - 1
			wantLast := [2]float64{
				41.30 + float64(lastIdx)*0.0001,
				2.10 + float64(lastIdx)*0.0001,
			}
			if pts[0] != wantFirst {
				t.Errorf("first point = %v, want %v", pts[0], wantFirst)
			}
			// Tolerance check on last point due to %.5f formatting.
			gotLast := pts[len(pts)-1]
			if dLat, dLon := gotLast[0]-wantLast[0], gotLast[1]-wantLast[1]; dLat < -1e-6 || dLat > 1e-6 || dLon < -1e-6 || dLon > 1e-6 {
				t.Errorf("last point = %v, want %v", gotLast, wantLast)
			}
		})
	}
}

func TestLineProfilesSimplificationGencatAndEmptyHeadsign(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "profiles.zip")
	dbPath := filepath.Join(tmpDir, "profiles.db")

	// 60 collinear points along a straight segment -> len > 40 triggers simplifyPath.
	var shapes strings.Builder
	shapes.WriteString("shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon\n")
	for i := 0; i < 60; i++ {
		shapes.WriteString(fmt.Sprintf("SH_LONG,%d,%.6f,%.6f\n", i+1, 41.50+float64(i)*0.001, 2.10+float64(i)*0.001))
	}

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA1,Gencat Op,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"L0101,A1,E1,First E1,3\n" +
			"L0102,A1,E1_TEMP,Second E1,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Origin Stop,41.500,2.100,0,\n" +
			"ST2,Final Destination,41.559,2.159,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"L0101,ALL,T1,Explicit Headsign,0,SH_LONG\n" +
			"L0102,ALL,T2,ToBeCleared,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,ST1,1\n" +
			"T1,08:30:00,08:30:00,ST2,2\n" +
			"T2,09:00:00,09:00:00,ST1,1\n" +
			"T2,09:30:00,09:30:00,ST2,2\n",
		"shapes.txt": shapes.String(),
	}

	writeTestZip(t, zipPath, feed)
	if err := importGTFS(gencatBusAgencyID, zipPath, dbPath, nil, ""); err != nil {
		t.Fatalf("importGTFS: %v", err)
	}

	// Simulate an older DB where two gencat_bus routes share short_name='E1'
	// and a trip has an empty headsign so lineProfiles's own fallbacks execute.
	wdb, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open writable db: %v", err)
	}
	if _, err := wdb.Exec(`UPDATE routes SET short_name = 'E1' WHERE route_id = 'L0102'`); err != nil {
		wdb.Close()
		t.Fatalf("update short_name: %v", err)
	}
	if _, err := wdb.Exec(`UPDATE trips SET headsign = '' WHERE trip_id = 'T2'`); err != nil {
		wdb.Close()
		t.Fatalf("clear headsign: %v", err)
	}
	wdb.Close()

	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		t.Fatalf("openRtTimetable: %v", err)
	}
	defer tt.db.Close()

	profiles, err := tt.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("lineProfiles: %v", err)
	}
	byCode := map[string]rtLineProfile{}
	for _, p := range profiles {
		byCode[p.Code] = p
	}

	// 1. First gencat_bus route keeps code "E1" and its 60-point collinear shape is simplified.
	p1, ok := byCode["E1"]
	if !ok || len(p1.Directions) != 1 {
		t.Fatalf("expected profile E1 with 1 direction, got %+v", p1)
	}
	if len(p1.Directions[0].Geometry) >= 60 || len(p1.Directions[0].Geometry) < 2 {
		t.Errorf("expected simplified geometry (<60 pts, >=2 pts), got %d points", len(p1.Directions[0].Geometry))
	}

	// 2. Second gencat_bus route disambiguated by gencatCodeOwner to route_id "L0102",
	//    and empty headsign falls back to last stop name "Final Destination".
	p2, ok := byCode["L0102"]
	if !ok || len(p2.Directions) != 1 {
		t.Fatalf("expected disambiguated profile L0102 with 1 direction, got %+v", byCode)
	}
	if p2.Directions[0].Headsign != "Final Destination" {
		t.Errorf("empty headsign fallback = %q, want %q", p2.Directions[0].Headsign, "Final Destination")
	}
}

func TestCatalogRoutesDuplicateCodeDisambiguation(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()

	// 1. Non-gencat_bus (fgc): duplicate short_name merges RouteIDs into one rtRoute.
	t.Run("non_gencat_merges_route_ids", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,FGC,http://example.invalid,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color\n" +
				"R_S1_A,A,S1,Terrassa Branch A,2,FF6600\n" +
				"R_S1_B,A,S1,Terrassa Branch B,2,FF6600\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"ST1,Origin,41.40,2.17,0,\nST2,End,41.56,2.01,0,\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
			"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id\nR_S1_A,ALL,T1,End,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT1,08:00:00,08:00:00,ST1,1\nT1,08:30:00,08:30:00,ST2,2\n",
		}
		tt := openRailTestTimetableWith(t, feed)
		routes, err := tt.catalogRoutes(ctx)
		if err != nil {
			t.Fatalf("catalogRoutes: %v", err)
		}
		if len(routes) != 1 {
			t.Fatalf("len(routes) = %d, want 1", len(routes))
		}
		if !slices.Equal(routes[0].RouteIDs, []string{"R_S1_A", "R_S1_B"}) {
			t.Errorf("RouteIDs = %v, want [R_S1_A R_S1_B]", routes[0].RouteIDs)
		}
	})

	// 2. gencat_bus: duplicate short_name splits into distinct routes using route_id as Code.
	t.Run("gencat_bus_splits_duplicate_short_name", func(t *testing.T) {
		zipPath := filepath.Join(tmpDir, "gencat_cat.zip")
		dbPath := filepath.Join(tmpDir, "gencat_cat.db")
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA1,HIFE,http://example.invalid,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
				"L0501,A1,L1,Tortosa - Amposta,3\n" +
				"L0502,A1,L1_TMP,Tarragona - Reus,3\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"ST1,Origin,40.81,0.52,0,\nST2,End,40.71,0.58,0,\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
			"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id\nL0501,ALL,T1,End,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT1,08:00:00,08:00:00,ST1,1\nT1,08:30:00,08:30:00,ST2,2\n",
		}
		writeTestZip(t, zipPath, feed)
		if err := importGTFS(gencatBusAgencyID, zipPath, dbPath, nil, ""); err != nil {
			t.Fatalf("importGTFS: %v", err)
		}
		wdb, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatalf("open writable db: %v", err)
		}
		if _, err := wdb.Exec(`UPDATE routes SET short_name = 'L1' WHERE route_id = 'L0502'`); err != nil {
			wdb.Close()
			t.Fatalf("update short_name: %v", err)
		}
		wdb.Close()

		tt, err := openRtTimetable(dbPath)
		if err != nil || tt == nil {
			t.Fatalf("openRtTimetable: %v", err)
		}
		defer tt.db.Close()

		routes, err := tt.catalogRoutes(ctx)
		if err != nil {
			t.Fatalf("catalogRoutes: %v", err)
		}
		if len(routes) != 2 {
			t.Fatalf("len(routes) = %d, want 2 (%+v)", len(routes), routes)
		}
		if routes[0].Code != "L1" || routes[1].Code != "L0502" {
			t.Errorf("codes = [%q, %q], want [L1, L0502]", routes[0].Code, routes[1].Code)
		}
		_ = os.Remove(zipPath)
	})
}

func TestDefaultRouteColorRegionalAgencies(t *testing.T) {
	cases := []struct {
		name      string
		agencyID  string
		subAgency string
		code      string
		routeName string
		want      string
	}{
		{name: "HIFE", agencyID: gencatBusAgencyID, subAgency: "HIFE S.A.", code: "L1", want: "#D94E1F"},
		{name: "Fuente en Segures", agencyID: gencatBusAgencyID, subAgency: "Hispano Fuente en Segures", code: "L2", want: "#D94E1F"},
		{name: "Soler i Sauret", agencyID: gencatBusAgencyID, subAgency: "Autocars Soler i Sauret", code: "L3", want: "#1E5AA8"},
		{name: "Olesa", agencyID: gencatBusAgencyID, subAgency: "Transports Generals d'Olesa", code: "M1", want: "#00875A"},
		{name: "Direxis", agencyID: gencatBusAgencyID, subAgency: "Direxis TGO", code: "M2", want: "#00875A"},
		{name: "Penedès accented", agencyID: gencatBusAgencyID, subAgency: "Autocars del Penedès", code: "L4", want: "#7C3AED"},
		{name: "Penedes unaccented", agencyID: gencatBusAgencyID, subAgency: "Autocars del Penedes", code: "L5", want: "#7C3AED"},
		{name: "Cots Alsina", agencyID: gencatBusAgencyID, subAgency: "Cots Alsina, SL", code: "L6", want: "#B45309"},
		{name: "Masats", agencyID: gencatBusAgencyID, subAgency: "Masats Transports Generals", code: "L7", want: "#0E7490"},
		{name: "Hilarienca", agencyID: gencatBusAgencyID, subAgency: "La Hispano Hilarienca", code: "L8", want: "#9D174D"},
		{name: "Llacunense", agencyID: gencatBusAgencyID, subAgency: "La Hispano Llacunense", code: "L9", want: "#9D174D"},
		{name: "Cintoi", agencyID: gencatBusAgencyID, subAgency: "Cintoi Bus SL", code: "L10", want: "#4F46E5"},
		{name: "gencat default slate", agencyID: gencatBusAgencyID, subAgency: "Unknown Regional Op", code: "L11", want: "#475569"},
		{name: "unknown agency empty fallback", agencyID: "unknown_agency", subAgency: "Any", code: "1", want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := defaultRouteColor(tc.agencyID, tc.subAgency, tc.code, tc.routeName); got != tc.want {
				t.Fatalf("defaultRouteColor(%q, %q, %q, %q) = %q, want %q",
					tc.agencyID, tc.subAgency, tc.code, tc.routeName, got, tc.want)
			}
		})
	}
}

func TestHasColumnDoesNotCacheCanceledContextError(t *testing.T) {
	ctx := context.Background()
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station,platform_code,stop_code\n" +
			"ST1,Origin,41.4000,2.1700,0,,1,SC1\n" +
			"ST2,End,41.4200,2.1900,0,,2,SC2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,T1,End,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,ST1,1\n" +
			"T1,08:15:00,08:15:00,ST2,2\n",
	}

	tt := openRailTestTimetableWith(t, feed)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	// Failed probes due to a canceled context must return false without caching.
	if tt.hasPlatformCodes(canceledCtx) {
		t.Fatal("hasPlatformCodes(canceledCtx) = true, want false")
	}
	if tt.hasStopCodes(canceledCtx) {
		t.Fatal("hasStopCodes(canceledCtx) = true, want false")
	}
	if tt.hasMaxStopSeq(canceledCtx) {
		t.Fatal("hasMaxStopSeq(canceledCtx) = true, want false")
	}

	// Subsequent probes with a live context must succeed and cache true.
	if !tt.hasPlatformCodes(ctx) {
		t.Fatal("hasPlatformCodes(ctx) = false after canceled probe, want true")
	}
	if !tt.hasStopCodes(ctx) {
		t.Fatal("hasStopCodes(ctx) = false after canceled probe, want true")
	}
	if !tt.hasMaxStopSeq(ctx) {
		t.Fatal("hasMaxStopSeq(ctx) = false after canceled probe, want true")
	}

	// Unknown table names are rejected without querying.
	if tt.hasColumn(ctx, "unknown_table", "col") {
		t.Fatal("hasColumn(unknown_table) = true, want false")
	}
}

func TestLookupInt64CacheHitsMissesAndNilMaps(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "feed.zip")
	dbPath := filepath.Join(dir, "cache.db")
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Origin,41.4000,2.1700,0,\n" +
			"ST2,End,41.4200,2.1900,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,T1,End,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:05:00,ST1,1\n" +
			"T1,08:20:00,08:21:00,ST2,2\n",
	}
	writeTestZip(t, zipPath, feed)
	if err := importGTFS("test_op", zipPath, dbPath, nil, ""); err != nil {
		t.Fatalf("importGTFS: %v", err)
	}

	tt, qCount := wrapCountingTimetable(t, dbPath)
	// Exercise nil cache and cols maps safely.
	tt.cache = nil
	tt.cols = nil

	// scheduledSec hit + cached hit (08:20:00 = 30000s).
	sec, ok := tt.scheduledSec(ctx, "T1", "ST2")
	if !ok || sec != 8*3600+20*60 {
		t.Fatalf("scheduledSec(T1, ST2) = (%d, %v), want (%d, true)", sec, ok, 8*3600+20*60)
	}
	if got := qCount.Load(); got != 1 {
		t.Fatalf("query count after cold scheduledSec hit = %d, want 1", got)
	}
	sec2, ok2 := tt.scheduledSec(ctx, "T1", "ST2")
	if !ok2 || sec2 != sec || qCount.Load() != 1 {
		t.Fatalf("cached scheduledSec hit = (%d, %v) queries=%d, want (%d, true) queries=1", sec2, ok2, qCount.Load(), sec)
	}

	// scheduledSec miss + cached miss.
	if _, ok := tt.scheduledSec(ctx, "T1", "MISSING"); ok {
		t.Fatal("scheduledSec(T1, MISSING) = true, want false")
	}
	if got := qCount.Load(); got != 2 {
		t.Fatalf("query count after cold scheduledSec miss = %d, want 2", got)
	}
	if _, ok := tt.scheduledSec(ctx, "T1", "MISSING"); ok || qCount.Load() != 2 {
		t.Fatalf("cached scheduledSec miss ok=%v queries=%d, want false, 2", ok, qCount.Load())
	}

	// originSec hit + cached hit (departure 08:05:00 = 29100s).
	orig, ok := tt.originSec(ctx, "T1")
	if !ok || orig != 8*3600+5*60 {
		t.Fatalf("originSec(T1) = (%d, %v), want (%d, true)", orig, ok, 8*3600+5*60)
	}
	if got := qCount.Load(); got != 3 {
		t.Fatalf("query count after cold originSec hit = %d, want 3", got)
	}
	if orig2, ok2 := tt.originSec(ctx, "T1"); !ok2 || orig2 != orig || qCount.Load() != 3 {
		t.Fatalf("cached originSec hit = (%d, %v) queries=%d, want (%d, true) queries=3", orig2, ok2, qCount.Load(), orig)
	}

	// originSec miss + cached miss.
	if _, ok := tt.originSec(ctx, "NO_TRIP"); ok {
		t.Fatal("originSec(NO_TRIP) = true, want false")
	}
	if got := qCount.Load(); got != 4 {
		t.Fatalf("query count after cold originSec miss = %d, want 4", got)
	}
	if _, ok := tt.originSec(ctx, "NO_TRIP"); ok || qCount.Load() != 4 {
		t.Fatalf("cached originSec miss ok=%v queries=%d, want false, 4", ok, qCount.Load())
	}

	// hasTrip hit + cached hit.
	if !tt.hasTrip(ctx, "T1") {
		t.Fatal("hasTrip(T1) = false, want true")
	}
	if got := qCount.Load(); got != 5 {
		t.Fatalf("query count after cold hasTrip hit = %d, want 5", got)
	}
	if !tt.hasTrip(ctx, "T1") || qCount.Load() != 5 {
		t.Fatalf("cached hasTrip hit queries=%d, want 5", qCount.Load())
	}

	// hasTrip miss + cached miss.
	if tt.hasTrip(ctx, "NO_TRIP") {
		t.Fatal("hasTrip(NO_TRIP) = true, want false")
	}
	if got := qCount.Load(); got != 6 {
		t.Fatalf("query count after cold hasTrip miss = %d, want 6", got)
	}
	if tt.hasTrip(ctx, "NO_TRIP") || qCount.Load() != 6 {
		t.Fatalf("cached hasTrip miss queries=%d, want 6", qCount.Load())
	}

	// Empty batch ID slices return empty maps with zero queries.
	qCount.Store(0)
	if stops, err := tt.tripStopsBatch(ctx, nil); err != nil || len(stops) != 0 {
		t.Fatalf("tripStopsBatch(nil) = (%v, %v), want empty map, nil", stops, err)
	}
	if shapes, err := tt.shapePointsBatch(ctx, []string{}); err != nil || len(shapes) != 0 {
		t.Fatalf("shapePointsBatch([]) = (%v, %v), want empty map, nil", shapes, err)
	}
	if got := qCount.Load(); got != 0 {
		t.Fatalf("empty batch loaders ran %d queries, want 0", got)
	}
}

func TestLineProfilesZeroBasedTwoStopAndSparseSequence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "feed.zip")
	dbPath := filepath.Join(dir, "format6.db")

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"GC,Marfina Bus,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"L0755,GC,L0755,Alcarràs - Torres de Segre,3\n" +
			"L_ONE,GC,L_ONE,Single Stop Degenerate,3\n" +
			"L_SPARSE,GC,L_SPARSE,Sparse Sequence Line,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S0,Alcarràs,41.5630,0.5240,0,\n" +
			"S1,Torres de Segre,41.5340,0.5140,0,\n" +
			"S2,Mid Stop,41.5480,0.5190,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"WD,1,1,1,1,1,0,0,20260101,20261231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"L0755,WD,T_TWO_0,Torres de Segre,0,\n" +
			"L0755,WD,T_TWO_1,Alcarràs,1,\n" +
			"L_ONE,WD,T_ONE_HIGHSEQ,Single Stop,0,\n" +
			"L_SPARSE,WD,T_SPARSE_2,Sparse Short,0,\n" +
			"L_SPARSE,WD,T_DENSE_3,Dense Full,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			// 0-based two-stop trips (max_stop_sequence = 1, stop_count = 2)
			"T_TWO_0,08:00:00,08:00:00,S0,0\n" +
			"T_TWO_0,08:15:00,08:15:00,S1,1\n" +
			"T_TWO_1,09:00:00,09:00:00,S1,0\n" +
			"T_TWO_1,09:15:00,09:15:00,S0,1\n" +
			// Degenerate 1-stop trip with high stop_sequence (max_stop_sequence = 5, stop_count = 1)
			"T_ONE_HIGHSEQ,10:00:00,10:00:00,S0,5\n" +
			// Sparse 2-stop trip (10, 20) vs dense 3-stop trip (1, 2, 3): 3-stop trip must win.
			"T_SPARSE_2,11:00:00,11:00:00,S0,10\n" +
			"T_SPARSE_2,11:10:00,11:10:00,S1,20\n" +
			"T_DENSE_3,12:00:00,12:00:00,S0,1\n" +
			"T_DENSE_3,12:05:00,12:05:00,S2,2\n" +
			"T_DENSE_3,12:10:00,12:10:00,S1,3\n",
	}

	writeTestZip(t, zipPath, feed)
	if err := importGTFS(gencatBusAgencyID, zipPath, dbPath, nil, ""); err != nil {
		t.Fatalf("importGTFS: %v", err)
	}

	if gtfsImportFormat != "8" {
		t.Fatalf("gtfsImportFormat = %q, want %q", gtfsImportFormat, "8")
	}
	if !gtfsImportCurrent(dbPath, "", "") {
		t.Fatal("expected format-6 DB to be reported current by gtfsImportCurrent")
	}

	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		t.Fatalf("openRtTimetable: %v", err)
	}
	defer tt.db.Close()

	// Verify stored max_stop_sequence and stop_count values directly.
	type seqCounts struct {
		maxSeq, stopCount int
	}
	wantRows := map[string]seqCounts{
		"T_TWO_0":       {maxSeq: 1, stopCount: 2},
		"T_TWO_1":       {maxSeq: 1, stopCount: 2},
		"T_ONE_HIGHSEQ": {maxSeq: 5, stopCount: 1},
		"T_SPARSE_2":    {maxSeq: 20, stopCount: 2},
		"T_DENSE_3":     {maxSeq: 3, stopCount: 3},
	}
	for tid, want := range wantRows {
		var maxSeq, stopCount int
		if err := tt.db.QueryRowContext(ctx, `SELECT max_stop_sequence, stop_count FROM trips WHERE trip_id = ?`, tid).Scan(&maxSeq, &stopCount); err != nil {
			t.Fatalf("query %s: %v", tid, err)
		}
		if maxSeq != want.maxSeq || stopCount != want.stopCount {
			t.Errorf("%s: got (max_stop_sequence=%d, stop_count=%d), want (%d, %d)",
				tid, maxSeq, stopCount, want.maxSeq, want.stopCount)
		}
	}

	profs, err := tt.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("lineProfiles (format-6): %v", err)
	}
	byCode := map[string]rtLineProfile{}
	for _, p := range profs {
		byCode[p.Code] = p
	}
	if _, ok := byCode["L_ONE"]; ok {
		t.Fatal("expected 1-stop degenerate route L_ONE to be excluded from lineProfiles")
	}
	l0755, ok := byCode["L0755"]
	if !ok {
		t.Fatal("expected 0-based two-stop route L0755 to be included in lineProfiles")
	}
	if len(l0755.Directions) != 2 || len(l0755.Directions[0].Stops) != 2 || len(l0755.Directions[1].Stops) != 2 {
		t.Fatalf("L0755 directions = %+v, want 2 directions with 2 stops each", l0755.Directions)
	}
	sparse, ok := byCode["L_SPARSE"]
	if !ok || len(sparse.Directions) != 1 {
		t.Fatalf("L_SPARSE profile = %+v, want 1 direction", sparse)
	}
	if got := len(sparse.Directions[0].Stops); got != 3 {
		t.Fatalf("L_SPARSE picked trip with %d stops, want 3 (dense trip over sparse 2-stop trip)", got)
	}
	if sparse.Directions[0].Headsign != "Dense Full" {
		t.Errorf("L_SPARSE headsign = %q, want %q", sparse.Directions[0].Headsign, "Dense Full")
	}

	// Format-5 DB (missing trips.stop_count and import_format='5'):
	// gtfsImportCurrent must return false, and lineProfiles must fall back to stop_times COUNT(*) with identical output.
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read format6 DB: %v", err)
	}
	format5DB := filepath.Join(dir, "format5.db")
	if err := os.WriteFile(format5DB, raw, 0600); err != nil {
		t.Fatalf("write format5 DB: %v", err)
	}
	wdb, err := sql.Open("sqlite", format5DB)
	if err != nil {
		t.Fatalf("open format5 DB: %v", err)
	}
	if _, err := wdb.Exec(`ALTER TABLE trips DROP COLUMN stop_count`); err != nil {
		wdb.Close()
		t.Fatalf("drop stop_count: %v", err)
	}
	if _, err := wdb.Exec(`UPDATE gtfs_meta SET value = '5' WHERE key = 'import_format'`); err != nil {
		wdb.Close()
		t.Fatalf("downgrade import_format: %v", err)
	}
	wdb.Close()

	if gtfsImportCurrent(format5DB, "", "") {
		t.Fatal("expected format-5 DB to return false from gtfsImportCurrent")
	}
	ttF5, err := openRtTimetable(format5DB)
	if err != nil || ttF5 == nil {
		t.Fatalf("openRtTimetable(format5): %v", err)
	}
	defer ttF5.db.Close()
	if !ttF5.hasMaxStopSeq(ctx) {
		t.Fatal("expected format-5 DB to keep hasMaxStopSeq=true")
	}
	if ttF5.hasStopCount(ctx) {
		t.Fatal("expected format-5 DB to have hasStopCount=false")
	}
	profsF5, err := ttF5.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("lineProfiles (format-5): %v", err)
	}
	if !reflect.DeepEqual(profs, profsF5) {
		t.Fatalf("format-6 vs format-5 lineProfiles mismatch:\nformat-6: %+v\nformat-5: %+v", profs, profsF5)
	}

	// Verify hasMaxStopSeq + hasStopCount share a single PRAGMA table_info(trips) query.
	ttCount, qCount := wrapCountingTimetable(t, dbPath)
	if !ttCount.hasStopCount(ctx) || !ttCount.hasMaxStopSeq(ctx) {
		t.Fatal("expected both hasStopCount and hasMaxStopSeq to be true on format-6 DB")
	}
	if got := qCount.Load(); got != 1 {
		t.Errorf("hasStopCount + hasMaxStopSeq ran %d SQLite queries, want 1", got)
	}
}

func TestServiceHoursPrecomputeFallbackAndLRU(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "feed.zip")
	dbPath := filepath.Join(dir, "format8.db")

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"A,Rail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R1,A,R1,Line R1,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Stop 1,41.50,2.40,0,\n" +
			"S2,Stop 2,41.51,2.41,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"WD,1,1,1,1,1,0,0,20260101,20261231\n" +
			"WE,0,0,0,0,0,1,1,20260101,20261231\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"WD,20260106,2\n" +
			"WE,20260106,1\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,WD,T1,Stop 2,0,\n" +
			"R1,WD,T2,Stop 2,0,\n" +
			"R1,WE,T3,Stop 2,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,05:10:00,05:10:00,S1,1\n" +
			"T1,06:05:00,,S2,2\n" + // arrival-only fallback via COALESCE
			"T2,23:50:00,23:55:00,S1,1\n" +
			"T2,24:15:00,24:15:00,S2,2\n" + // post-midnight hour 24
			"T3,08:00:00,08:00:00,S1,1\n" +
			"T3,25:30:00,25:30:00,S2,2\n", // post-midnight hour 25
	}

	writeTestZip(t, zipPath, feed)
	if err := importGTFS("renfe_rodalies", zipPath, dbPath, nil, ""); err != nil {
		t.Fatalf("importGTFS: %v", err)
	}

	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		t.Fatalf("openRtTimetable: %v", err)
	}
	defer tt.db.Close()

	// 1. Verify canceled context does not poison hasServiceHours probe.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := tt.scheduledHoursOn(canceledCtx, time.Date(2026, 1, 5, 12, 0, 0, 0, madrid)); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on cold call, got %v", err)
	}
	if tt.serviceHoursChecked {
		t.Fatal("canceled call must not cache serviceHoursChecked")
	}

	// 2. Verify EXPLAIN QUERY PLAN uses SEARCH sh USING PRIMARY KEY (service_id=?).
	rows, err := tt.db.QueryContext(ctx, `EXPLAIN QUERY PLAN
	  WITH active(service_id) AS (
	    SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND monday = 1
	    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
	    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2
	  )
	  SELECT DISTINCT sh.hour AS h
	    FROM active a JOIN service_hours sh ON sh.service_id = a.service_id
	   ORDER BY h`, "20260105")
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	var planLines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			rows.Close()
			t.Fatalf("scan plan: %v", err)
		}
		planLines = append(planLines, detail)
	}
	rows.Close()
	planText := strings.Join(planLines, "\n")
	if !strings.Contains(planText, "SEARCH sh USING PRIMARY KEY (service_id=?)") {
		t.Fatalf("expected query plan to use SEARCH sh USING PRIMARY KEY (service_id=?), got:\n%s", planText)
	}

	// 3. Verify scheduledHoursOn returns expected hours including arrival-only and post-midnight hours.
	monday := time.Date(2026, 1, 5, 12, 0, 0, 0, madrid)
	tuesdayHoliday := time.Date(2026, 1, 6, 12, 0, 0, 0, madrid)
	gotMon, err := tt.scheduledHoursOn(ctx, monday)
	if err != nil {
		t.Fatalf("scheduledHoursOn(monday): %v", err)
	}
	if want := []int{5, 6, 23, 24}; !reflect.DeepEqual(gotMon, want) {
		t.Fatalf("monday hours = %v, want %v", gotMon, want)
	}
	gotHol, err := tt.scheduledHoursOn(ctx, tuesdayHoliday)
	if err != nil {
		t.Fatalf("scheduledHoursOn(holiday): %v", err)
	}
	if want := []int{8, 25}; !reflect.DeepEqual(gotHol, want) {
		t.Fatalf("holiday hours = %v, want %v", gotHol, want)
	}

	// Warm-cache call must still honor a canceled context.
	if _, err := tt.scheduledHoursOn(canceledCtx, monday); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on warm cache call, got %v", err)
	}

	// 4. Verify format-7 fallback (no service_hours table) returns identical hours and reports non-current.
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read format8 DB: %v", err)
	}
	format7DB := filepath.Join(dir, "format7.db")
	if err := os.WriteFile(format7DB, raw, 0600); err != nil {
		t.Fatalf("write format7 DB: %v", err)
	}
	wdb, err := sql.Open("sqlite", format7DB)
	if err != nil {
		t.Fatalf("open format7 DB: %v", err)
	}
	if _, err := wdb.Exec(`DROP TABLE service_hours`); err != nil {
		wdb.Close()
		t.Fatalf("drop service_hours: %v", err)
	}
	if _, err := wdb.Exec(`UPDATE gtfs_meta SET value = '7' WHERE key = 'import_format'`); err != nil {
		wdb.Close()
		t.Fatalf("downgrade import_format: %v", err)
	}
	wdb.Close()

	if gtfsImportCurrent(format7DB, "", "") {
		t.Fatal("expected format-7 DB to return false from gtfsImportCurrent")
	}
	ttF7, err := openRtTimetable(format7DB)
	if err != nil || ttF7 == nil {
		t.Fatalf("openRtTimetable(format7): %v", err)
	}
	defer ttF7.db.Close()

	gotMonF7, err := ttF7.scheduledHoursOn(ctx, monday)
	if err != nil {
		t.Fatalf("format-7 scheduledHoursOn(monday): %v", err)
	}
	if !reflect.DeepEqual(gotMonF7, gotMon) {
		t.Fatalf("format-7 monday hours = %v, want %v", gotMonF7, gotMon)
	}
	gotHolF7, err := ttF7.scheduledHoursOn(ctx, tuesdayHoliday)
	if err != nil {
		t.Fatalf("format-7 scheduledHoursOn(holiday): %v", err)
	}
	if !reflect.DeepEqual(gotHolF7, gotHol) {
		t.Fatalf("format-7 holiday hours = %v, want %v", gotHolF7, gotHol)
	}

	// 5. Verify hasServiceHours is checked once per handle and LRU evicts only the oldest entry past capacity.
	ttLRU, qCount := wrapCountingTimetable(t, dbPath)
	baseDay := time.Date(2026, 2, 1, 12, 0, 0, 0, madrid)
	for i := range scheduledHoursCacheMax {
		if _, err := ttLRU.scheduledHoursOn(ctx, baseDay.AddDate(0, 0, i)); err != nil {
			t.Fatalf("day %d: %v", i, err)
		}
	}
	// 1 sqlite_master probe + 32 day queries = 33 queries.
	if got := qCount.Load(); got != int64(scheduledHoursCacheMax+1) {
		t.Fatalf("after %d cold dates: SQLite queries = %d, want %d", scheduledHoursCacheMax, got, scheduledHoursCacheMax+1)
	}
	// Touch day 0 so it becomes MRU (day 1 becomes LRU).
	beforeTouch := qCount.Load()
	if _, err := ttLRU.scheduledHoursOn(ctx, baseDay); err != nil {
		t.Fatalf("touch day 0: %v", err)
	}
	if qCount.Load() != beforeTouch {
		t.Fatalf("expected cache hit for day 0, ran %d extra queries", qCount.Load()-beforeTouch)
	}
	// Query 33rd and 34th distinct dates: cache size must remain at scheduledHoursCacheMax (32),
	// evicting only day 1 and day 2 while preserving day 0 and all other recent dates.
	for i := scheduledHoursCacheMax; i < scheduledHoursCacheMax+2; i++ {
		if _, err := ttLRU.scheduledHoursOn(ctx, baseDay.AddDate(0, 0, i)); err != nil {
			t.Fatalf("day %d: %v", i, err)
		}
	}
	ttLRU.mu.Lock()
	cacheLen := len(ttLRU.hours)
	listLen := ttLRU.hoursOrder.Len()
	_, hasDay0 := ttLRU.hours[baseDay.Format("20060102")]
	_, hasDay1 := ttLRU.hours[baseDay.AddDate(0, 0, 1).Format("20060102")]
	_, hasDay2 := ttLRU.hours[baseDay.AddDate(0, 0, 2).Format("20060102")]
	_, hasDay3 := ttLRU.hours[baseDay.AddDate(0, 0, 3).Format("20060102")]
	_, hasDay33 := ttLRU.hours[baseDay.AddDate(0, 0, scheduledHoursCacheMax+1).Format("20060102")]
	ttLRU.mu.Unlock()

	if cacheLen != scheduledHoursCacheMax || listLen != scheduledHoursCacheMax {
		t.Fatalf("after 34th distinct date: cacheLen=%d listLen=%d, want %d", cacheLen, listLen, scheduledHoursCacheMax)
	}
	if !hasDay0 {
		t.Error("expected hot day 0 to remain cached")
	}
	if hasDay1 || hasDay2 {
		t.Errorf("expected LRU days 1 and 2 to be evicted (hasDay1=%v hasDay2=%v)", hasDay1, hasDay2)
	}
	if !hasDay3 || !hasDay33 {
		t.Errorf("expected days 3 and 33 to remain cached (hasDay3=%v hasDay33=%v)", hasDay3, hasDay33)
	}
}
