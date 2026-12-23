package main

import (
	"context"
	"database/sql"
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
			"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id\nL0501,ALL,T1,End,0\nL0502,ALL,T2,End,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT1,08:00:00,08:00:00,ST1,1\nT1,08:30:00,08:30:00,ST2,2\nT2,09:00:00,09:00:00,ST1,1\nT2,09:30:00,09:30:00,ST2,2\n",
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

// Renfe's commuter feed sends a predicted time only: no start_date, no delay.
// The service day is then the nearest one, also after midnight, for the live
// delay and for the station visit alike.
func TestTimeOnlyUpdateWithoutStartDate(t *testing.T) {
	tt := openRailTestTimetableWith(t, map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://e.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\n51_R1,A,R1,R1,2\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n51_R1,S,5155M25821R1,X,0,\n51_R1,S,5155M25999R1,X,0,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n1,Mataró,41.53,2.44,0,\n2,Sants,41.38,2.14,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n5155M25821R1,13:00:00,13:00:00,1,1\n5155M25821R1,13:50:00,13:51:00,2,2\n5155M25999R1,23:30:00,23:30:00,1,1\n5155M25999R1,24:20:00,24:21:00,2,2\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20271231\n",
	})
	ctx := context.Background()
	for _, c := range []struct {
		name, trip string
		at         time.Time
		want       int32
		ok         bool
	}{
		{"nine minutes late", "5155M25821R1", time.Date(2026, 12, 22, 13, 59, 0, 0, madrid), 540, true},
		{"after midnight, day before", "5155M25999R1", time.Date(2026, 12, 23, 0, 25, 0, 0, madrid), 300, true},
		{"late past midnight", "5155M25821R1", time.Date(2026, 12, 23, 0, 10, 0, 0, madrid), 620 * 60, true},
		{"before it leaves its origin", "5155M25821R1", time.Date(2026, 12, 22, 12, 40, 0, 0, madrid), 0, false},
	} {
		s := StopTimeUpdate{StopID: "2", Arrival: &StopTimeEvent{Time: c.at.Unix(), hasTime: true}}
		tu := &TripUpdate{Trip: TripDescriptor{TripID: c.trip}, StopTimeUpdates: []StopTimeUpdate{s}}
		d := tripUpdateComputedDelay(ctx, tt, tu)
		if (d != nil) != c.ok || (d != nil && *d != c.want) {
			t.Errorf("%s: delay %v, want %d %v", c.name, d, c.want, c.ok)
		}
		sched, pred, ok := stuTimes(ctx, tt, tu, s)
		if ok != c.ok || (ok && int32(pred-sched) != c.want) {
			t.Errorf("%s: visit %d %v, want %d %v", c.name, pred-sched, ok, c.want, c.ok)
		}
	}
}
