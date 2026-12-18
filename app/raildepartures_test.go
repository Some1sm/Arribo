package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

func formatGTFSClock(sec int64) string {
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func writeSynthTimetableToDataDir(t *testing.T, agencyID string, feed map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	gtfsPath := filepath.Join(dir, "gtfs")
	if err := os.MkdirAll(gtfsPath, 0o755); err != nil {
		t.Fatalf("mkdir gtfs: %v", err)
	}
	zipPath := filepath.Join(dir, agencyID+".zip")
	dbPath := filepath.Join(gtfsPath, agencyID+".db")
	writeTestZip(t, zipPath, feed)
	if code := runGtfsImport([]string{agencyID, zipPath, dbPath}); code != 0 {
		t.Fatalf("runGtfsImport(%s) exit %d", agencyID, code)
	}
	t.Setenv("DATA_DIR", dir)
	t.Setenv("ARRIBO_GTFS_DIR", "")
	return dir
}

func TestRailDeparturesTimetableFallbacksAndErrors(t *testing.T) {
	ctx := context.Background()

	// 1. Pass 2 expired-calendar weekday fallback.
	expiredFeed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST_A,Synth A,41.5000,2.4000,0,\n" +
			"ST_B,Synth B,41.5100,2.4100,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"EXP,1,1,1,1,1,1,1,20240101,20241231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,EXP,exp_1015,Synth B,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"exp_1015,10:15:00,10:15:00,ST_A,1\nexp_1015,10:25:00,10:25:00,ST_B,2\n",
	}
	ttExp := openRailTestTimetableWith(t, expiredFeed)
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, madrid)
	deps, err := ttExp.departures(ctx, "R1", "ST_A", 0, now)
	if err != nil {
		t.Fatalf("expired calendar departures failed: %v", err)
	}
	if len(deps) != 1 || deps[0].TripID != "exp_1015" {
		t.Fatalf("Pass 2 fallback expected [exp_1015], got %+v", deps)
	}

	// 2. 150-item cap in departures.
	var tripsBuf, timesBuf strings.Builder
	tripsBuf.WriteString("route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n")
	timesBuf.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	baseSec := int64(10 * 3600)
	for i := 0; i < 160; i++ {
		tid := fmt.Sprintf("cap_%03d", i)
		depSec := baseSec + int64(i*40)
		arrSec := depSec + 600
		fmt.Fprintf(&tripsBuf, "R1,ALL,%s,Synth B,0,\n", tid)
		fmt.Fprintf(&timesBuf, "%s,%s,%s,ST_A,1\n", tid, formatGTFSClock(depSec), formatGTFSClock(depSec))
		fmt.Fprintf(&timesBuf, "%s,%s,%s,ST_B,2\n", tid, formatGTFSClock(arrSec), formatGTFSClock(arrSec))
	}
	capFeed := map[string]string{
		"agency.txt":     expiredFeed["agency.txt"],
		"routes.txt":     expiredFeed["routes.txt"],
		"stops.txt":      expiredFeed["stops.txt"],
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20260101,20261231\n",
		"trips.txt":      tripsBuf.String(),
		"stop_times.txt": timesBuf.String(),
	}
	ttCap := openRailTestTimetableWith(t, capFeed)
	capped, err := ttCap.departures(ctx, "R1", "ST_A", 0, now)
	if err != nil {
		t.Fatalf("150-item cap departures failed: %v", err)
	}
	if len(capped) != 150 {
		t.Fatalf("expected 150 capped departures, got %d", len(capped))
	}

	// 3. railTimetables.get missing and corrupt database errors.
	dir := t.TempDir()
	gtfsPath := filepath.Join(dir, "gtfs")
	if err := os.MkdirAll(gtfsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	corruptDB := filepath.Join(gtfsPath, "synth_corrupt.db")
	if err := os.WriteFile(corruptDB, []byte("not a valid sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATA_DIR", dir)
	t.Setenv("ARRIBO_GTFS_DIR", "")
	var rtt railTimetables
	t.Cleanup(func() { rtt.close() })

	if _, err := rtt.get("synth_missing"); err == nil || !strings.Contains(err.Error(), "no timetable") {
		t.Errorf("expected missing timetable error, got %v", err)
	}
	if ttBad, err := rtt.get("synth_corrupt"); err == nil {
		if _, qerr := ttBad.departures(ctx, "R1", "ST_A", 0, now); qerr == nil {
			t.Error("expected corrupt timetable query error, got nil")
		}
	}

	// 4. lineStop nil/missing profiles and successful match.
	if _, ok := lineStop(&rtCatalogOp{}, "R1", "ST_A"); ok {
		t.Error("expected lineStop false for nil Profiles")
	}
	op := &rtCatalogOp{
		Profiles: map[string]*rtLineProfile{
			"R1": {
				Code: "R1",
				Directions: []rtLineDirection{
					{DirectionID: 0, Stops: []rtLineStop{{ID: "ST_A", Name: "Synth A"}}},
				},
			},
		},
	}
	if _, ok := lineStop(op, "R2", "ST_A"); ok {
		t.Error("expected lineStop false for missing line code")
	}
	if _, ok := lineStop(op, "R1", "ST_UNKNOWN"); ok {
		t.Error("expected lineStop false for missing stop ID")
	}
	if st, ok := lineStop(op, "R1", "ST_A"); !ok || st.Name != "Synth A" {
		t.Errorf("expected lineStop to find ST_A, got (%+v, %v)", st, ok)
	}
}

func TestRailDeparturesResponseEdgeCases(t *testing.T) {
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, madrid)
	info := operatorInfo{ID: "renfe_rodalies", Name: "Rodalies"}
	stop := rtLineStop{ID: "79500", Name: "Synth Station", Lat: 41.5, Lon: 2.4}

	lateDelay := 4.0
	earlyDropDelay := -5.0
	accessible := true

	snap := &rtSnapshot{
		Canceled: map[string]bool{
			"5127M10003R1": true,
		},
		RenfeMap: &renfeMapSnapshot{
			At:         now,
			CommuterAt: now,
			Commuter: map[string]renfeFlotaTrain{
				"10001": {CodTren: "10001", DelayMins: &lateDelay, Accessible: &accessible},
				"10002": {CodTren: "10002", DelayMins: &earlyDropDelay},
				"10003": {CodTren: "10003", DelayMins: &lateDelay, Accessible: &accessible},
			},
		},
	}

	sched := []any{
		"non-object-entry",
		// Future train with Renfe visor delay (+4 min) and accessibility flag.
		O("tripId", "5127M10001R1", "headsign", "Dest 1", "directionId", 0.0, "departUnix", float64(now.Add(5*time.Minute).Unix()), "stopId", "79500", "platform", ""),
		// Scheduled 2 min ahead, but visor reports -5 min -> already departed -> dropped.
		O("tripId", "5127M10002R1", "headsign", "Dest 2", "directionId", 0.0, "departUnix", float64(now.Add(2*time.Minute).Unix()), "stopId", "79500", "platform", ""),
		// Cancelled train: visor delay and accessible flag must not apply.
		O("tripId", "5127M10003R1", "headsign", "Dest 3", "directionId", 0.0, "departUnix", float64(now.Add(8*time.Minute).Unix()), "stopId", "79500", "platform", ""),
	}

	resp := railDeparturesResponse(info, stop, sched, snap, nil, nil, now)
	got := resp.Arr("departures")
	if len(got) != 2 {
		t.Fatalf("expected 2 departures (dropped non-object and already-departed visor train), got %d", len(got))
	}

	var visorDep, cancelDep *Obj
	for _, item := range got {
		o := item.(*Obj)
		switch o.Str("tripId") {
		case "5127M10001R1":
			visorDep = o
		case "5127M10003R1":
			cancelDep = o
		}
	}
	if visorDep == nil {
		t.Fatal("missing visor-delayed departure 5127M10001R1")
	}
	if visorDep.Get("isRealTime") != true || visorDep.Str("delaySource") != renfeMapSourceTag || visorDep.Num("delayMins") != 4 || visorDep.Num("minutesAway") != 9 {
		t.Errorf("unexpected visor delay fields: %v", visorDep)
	}
	if visorDep.Get("accessible") != true {
		t.Errorf("expected accessible=true from Renfe visor, got %v", visorDep.Get("accessible"))
	}
	if cancelDep == nil || cancelDep.Get("isCancelled") != true || cancelDep.Has("accessible") {
		t.Errorf("cancelled train must not carry visor accessible flag: %v", cancelDep)
	}

	// 30-item truncation (railDepShown = 30).
	many := make([]any, 35)
	for i := 0; i < 35; i++ {
		many[i] = O(
			"tripId", fmt.Sprintf("trip_%02d", i),
			"headsign", "Dest",
			"directionId", 0.0,
			"departUnix", float64(now.Add(time.Duration(i+1)*time.Minute).Unix()),
			"stopId", "79500",
			"platform", "1",
		)
	}
	truncResp := railDeparturesResponse(info, stop, many, nil, nil, nil, now)
	if n := len(truncResp.Arr("departures")); n != railDepShown {
		t.Fatalf("expected %d truncated departures, got %d", railDepShown, n)
	}
}

func TestRailDeparturesOpSuccess(t *testing.T) {
	now := time.Now().In(madrid)
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, madrid)
	ref, err := gtfsServiceDayRef(today.Format("20060102"))
	if err != nil {
		t.Fatalf("gtfsServiceDayRef: %v", err)
	}
	depSec := now.Unix() - ref.Unix() + 20*60
	if depSec < 0 {
		yday := today.AddDate(0, 0, -1)
		yref, yerr := gtfsServiceDayRef(yday.Format("20060102"))
		if yerr != nil {
			t.Fatalf("gtfsServiceDayRef yesterday: %v", yerr)
		}
		depSec = now.Unix() - yref.Unix() + 20*60
	}
	arrSec := depSec + 600

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station,platform_code\n" +
			"ST_HUB,Synth Hub,41.5000,2.4000,1,,\n" +
			"ST_P1,Synth Hub P1,41.5000,2.4000,0,ST_HUB,1\n" +
			"ST_P2,Synth Hub P2,41.5000,2.4000,0,ST_HUB,2\n" +
			"ST_END,Synth End,41.5100,2.4100,0,,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20200101,20351231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,dir0_trip,Northbound,0,\n" +
			"R1,ALL,dir1_trip,Southbound,1,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			fmt.Sprintf("dir0_trip,%s,%s,ST_P1,1\ndir0_trip,%s,%s,ST_END,2\n", formatGTFSClock(depSec), formatGTFSClock(depSec), formatGTFSClock(arrSec), formatGTFSClock(arrSec)) +
			fmt.Sprintf("dir1_trip,%s,%s,ST_P2,1\ndir1_trip,%s,%s,ST_END,2\n", formatGTFSClock(depSec), formatGTFSClock(depSec), formatGTFSClock(arrSec), formatGTFSClock(arrSec)),
	}

	writeSynthTimetableToDataDir(t, "renfe_rodalies", feed)

	k := &Worker{
		w:      newWorld("worker-rail-dep-op-success"),
		railTT: &railTimetables{},
	}
	t.Cleanup(func() { k.railTT.close() })

	// Pass nil context to exercise default context.Background() and direction "1" filtering.
	resAny, err := k.railDeparturesOp(nil, O("agencyId", "renfe_rodalies", "code", "R1", "stopId", "ST_P1", "direction", "1"))
	if err != nil {
		t.Fatalf("railDeparturesOp failed: %v", err)
	}
	res, ok := resAny.(*Obj)
	if !ok || res == nil {
		t.Fatalf("expected *Obj response, got %T", resAny)
	}
	deps := res.Arr("departures")
	if len(deps) != 1 {
		t.Fatalf("expected 1 direction-1 departure, got %d (%v)", len(deps), deps)
	}
	dep := deps[0].(*Obj)
	if dep.Str("tripId") != "dir1_trip" || dep.Num("directionId") != 1 || dep.Str("platform") != "2" {
		t.Errorf("unexpected departure payload: %v", dep)
	}
	platforms := res.ObjAt("platforms")
	if platforms == nil || platforms.Str("ST_P1") != "1" || platforms.Str("ST_P2") != "2" {
		t.Errorf("expected platformCodes map for ST_P1/ST_P2, got %v", platforms)
	}
	if res.ObjAt("usualPlatforms") == nil {
		t.Error("expected usualPlatforms object in response")
	}
}

func TestRailScheduledHoursSuccess(t *testing.T) {
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST_A,Synth A,41.5000,2.4000,0,\n" +
			"ST_B,Synth B,41.5100,2.4100,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20200101,20351231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,h03,Synth B,0,\n" +
			"R1,ALL,h09,Synth B,0,\n" +
			"R1,ALL,h15,Synth B,0,\n" +
			"R1,ALL,h21,Synth B,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"h03,03:15:00,03:15:00,ST_A,1\nh03,03:25:00,03:25:00,ST_B,2\n" +
			"h09,09:15:00,09:15:00,ST_A,1\nh09,09:25:00,09:25:00,ST_B,2\n" +
			"h15,15:15:00,15:15:00,ST_A,1\nh15,15:25:00,15:25:00,ST_B,2\n" +
			"h21,21:15:00,21:15:00,ST_A,1\nh21,21:25:00,21:25:00,ST_B,2\n",
	}

	writeSynthTimetableToDataDir(t, "renfe_rodalies", feed)

	k := &Worker{
		w:      newWorld("worker-rail-sched-hours-success"),
		railTT: &railTimetables{},
	}
	t.Cleanup(func() { k.railTT.close() })

	// Pass nil context to exercise default context.Background().
	hours := k.railScheduledHours(nil, 24)
	want := []int{3, 9, 15, 21}
	if !reflect.DeepEqual(hours["renfe_rodalies"], want) {
		t.Fatalf("railScheduledHours[renfe_rodalies] = %v, want %v", hours["renfe_rodalies"], want)
	}
	if _, ok := hours["fgc"]; ok {
		t.Errorf("expected missing fgc timetable to be skipped, got %v", hours["fgc"])
	}

	// Regression: before 12:00 Europe/Madrid, today's service day must still be
	// included so morning trips (e.g. 03:15) are not dropped.
	morning := time.Date(2026, 12, 18, 9, 30, 0, 0, madrid)
	if got := k.railScheduledHoursAt(context.Background(), 24, morning)["renfe_rodalies"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("morning 24h railScheduledHoursAt = %v, want %v", got, want)
	}
	if got := k.railScheduledHoursAt(context.Background(), 8, morning)["renfe_rodalies"]; !reflect.DeepEqual(got, []int{3, 9}) {
		t.Fatalf("morning 8h railScheduledHoursAt = %v, want [3 9]", got)
	}
	afternoon := time.Date(2026, 12, 18, 15, 30, 0, 0, madrid)
	if got := k.railScheduledHoursAt(context.Background(), 24, afternoon)["renfe_rodalies"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("afternoon 24h railScheduledHoursAt = %v, want %v", got, want)
	}
}

func TestRailScheduledHoursBeforeAndAfterNoon(t *testing.T) {
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST_A,Synth A,41.5000,2.4000,0,\n" +
			"ST_B,Synth B,41.5100,2.4100,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20200101,20351231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,h03,Synth B,0,\n" +
			"R1,ALL,h09,Synth B,0,\n" +
			"R1,ALL,h15,Synth B,0,\n" +
			"R1,ALL,h21,Synth B,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"h03,03:15:00,03:15:00,ST_A,1\nh03,03:25:00,03:25:00,ST_B,2\n" +
			"h09,09:15:00,09:15:00,ST_A,1\nh09,09:25:00,09:25:00,ST_B,2\n" +
			"h15,15:15:00,15:15:00,ST_A,1\nh15,15:25:00,15:25:00,ST_B,2\n" +
			"h21,21:15:00,21:15:00,ST_A,1\nh21,21:25:00,21:25:00,ST_B,2\n",
	}

	writeSynthTimetableToDataDir(t, "renfe_rodalies", feed)

	k := &Worker{
		w:      newWorld("worker-rail-sched-hours-noon"),
		railTT: &railTimetables{},
	}
	t.Cleanup(func() { k.railTT.close() })

	want := []int{3, 9, 15, 21}
	for _, tc := range []struct {
		name string
		now  time.Time
	}{
		{name: "just after midnight", now: time.Date(2026, 12, 18, 0, 30, 0, 0, madrid)},
		{name: "morning before noon", now: time.Date(2026, 12, 18, 9, 30, 0, 0, madrid)},
		{name: "afternoon after noon", now: time.Date(2026, 12, 18, 18, 30, 0, 0, madrid)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hours := k.railScheduledHoursAt(context.Background(), 24, tc.now)
			if !reflect.DeepEqual(hours["renfe_rodalies"], want) {
				t.Fatalf("railScheduledHoursAt(%v)[renfe_rodalies] = %v, want %v", tc.now, hours["renfe_rodalies"], want)
			}
		})
	}
}

func TestRailScheduledHoursBeforeNoon(t *testing.T) {
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST_A,Synth A,41.5000,2.4000,0,\n" +
			"ST_B,Synth B,41.5100,2.4100,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20200101,20351231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,h03,Synth B,0,\n" +
			"R1,ALL,h09,Synth B,0,\n" +
			"R1,ALL,h15,Synth B,0,\n" +
			"R1,ALL,h21,Synth B,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"h03,03:15:00,03:15:00,ST_A,1\nh03,03:25:00,03:25:00,ST_B,2\n" +
			"h09,09:15:00,09:15:00,ST_A,1\nh09,09:25:00,09:25:00,ST_B,2\n" +
			"h15,15:15:00,15:15:00,ST_A,1\nh15,15:25:00,15:25:00,ST_B,2\n" +
			"h21,21:15:00,21:15:00,ST_A,1\nh21,21:25:00,21:25:00,ST_B,2\n",
	}

	writeSynthTimetableToDataDir(t, "renfe_rodalies", feed)

	k := &Worker{
		w:      newWorld("worker-rail-sched-hours-before-noon"),
		railTT: &railTimetables{},
	}
	t.Cleanup(func() { k.railTT.close() })

	want := []int{3, 9, 15, 21}
	for _, hour := range []int{0, 6, 9, 11, 12, 18, 23} {
		now := time.Date(2026, 12, 18, hour, 30, 0, 0, madrid)
		got := k.railScheduledHoursAt(context.Background(), 24, now)
		if !reflect.DeepEqual(got["renfe_rodalies"], want) {
			t.Errorf("hour=%02d:30: railScheduledHoursAt[renfe_rodalies] = %v, want %v", hour, got["renfe_rodalies"], want)
		}
	}
}

func TestRailScheduledHoursBeforeNoon(t *testing.T) {
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST_A,Synth A,41.5000,2.4000,0,\n" +
			"ST_B,Synth B,41.5100,2.4100,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20200101,20351231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,h03,Synth B,0,\n" +
			"R1,ALL,h09,Synth B,0,\n" +
			"R1,ALL,h15,Synth B,0,\n" +
			"R1,ALL,h21,Synth B,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"h03,03:15:00,03:15:00,ST_A,1\nh03,03:25:00,03:25:00,ST_B,2\n" +
			"h09,09:15:00,09:15:00,ST_A,1\nh09,09:25:00,09:25:00,ST_B,2\n" +
			"h15,15:15:00,15:15:00,ST_A,1\nh15,15:25:00,15:25:00,ST_B,2\n" +
			"h21,21:15:00,21:15:00,ST_A,1\nh21,21:25:00,21:25:00,ST_B,2\n",
	}

	writeSynthTimetableToDataDir(t, "renfe_rodalies", feed)

	k := &Worker{
		w:      newWorld("worker-rail-sched-hours-before-noon"),
		railTT: &railTimetables{},
	}
	t.Cleanup(func() { k.railTT.close() })

	want := []int{3, 9, 15, 21}
	for _, ts := range []time.Time{
		time.Date(2026, 12, 18, 0, 15, 0, 0, madrid),
		time.Date(2026, 12, 18, 11, 19, 0, 0, madrid),
		time.Date(2026, 12, 18, 15, 30, 0, 0, madrid),
	} {
		hours := k.railScheduledHoursAt(context.Background(), 24, ts)
		if !reflect.DeepEqual(hours["renfe_rodalies"], want) {
			t.Fatalf("at %s: railScheduledHours[renfe_rodalies] = %v, want %v", ts.Format(time.RFC3339), hours["renfe_rodalies"], want)
		}
	}
}

func TestRailScheduledHoursBeforeNoon(t *testing.T) {
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,SynthRail,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,R1,Synth Line,2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST_A,Synth A,41.5000,2.4000,0,\n" +
			"ST_B,Synth B,41.5100,2.4100,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20200101,20351231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,ALL,h03,Synth B,0,\n" +
			"R1,ALL,h09,Synth B,0,\n" +
			"R1,ALL,h15,Synth B,0,\n" +
			"R1,ALL,h21,Synth B,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"h03,03:15:00,03:15:00,ST_A,1\nh03,03:25:00,03:25:00,ST_B,2\n" +
			"h09,09:15:00,09:15:00,ST_A,1\nh09,09:25:00,09:25:00,ST_B,2\n" +
			"h15,15:15:00,15:15:00,ST_A,1\nh15,15:25:00,15:25:00,ST_B,2\n" +
			"h21,21:15:00,21:15:00,ST_A,1\nh21,21:25:00,21:25:00,ST_B,2\n",
	}

	writeSynthTimetableToDataDir(t, "renfe_rodalies", feed)

	k := &Worker{
		w:      newWorld("worker-rail-sched-hours-before-noon"),
		railTT: &railTimetables{},
	}
	t.Cleanup(func() { k.railTT.close() })

	want := []int{3, 9, 15, 21}
	for _, now := range []time.Time{
		time.Date(2026, 12, 18, 0, 15, 0, 0, madrid),
		time.Date(2026, 12, 18, 9, 30, 0, 0, madrid),
		time.Date(2026, 12, 18, 18, 30, 0, 0, madrid),
	} {
		hours := k.railScheduledHoursAt(nil, 24, now)
		if !reflect.DeepEqual(hours["renfe_rodalies"], want) {
			t.Fatalf("railScheduledHoursAt(%s)[renfe_rodalies] = %v, want %v", now.Format(time.RFC3339), hours["renfe_rodalies"], want)
		}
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

func TestSortRailDeparturesEmptyExpectedIsoAndTieBreakers(t *testing.T) {
	// 1. Missing expectedIso must sort AFTER all timed departures and must never
	// displace valid timed departures before railDepShown truncation.
	deps := []any{
		O("tripId", "missing-b", "aimedIso", "2026-12-16T09:05:00.000Z", "expectedIso", ""),
		O("tripId", "missing-a", "aimedIso", "2026-12-16T09:05:00.000Z", "expectedIso", ""),
		O("tripId", "missing-no-aimed", "aimedIso", "", "expectedIso", ""),
	}
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	for i := railDepShown + 1; i >= 0; i-- {
		ts := isoString(base.Add(time.Duration(i) * time.Minute).UnixMilli())
		deps = append(deps, O(
			"tripId", fmt.Sprintf("timed-%02d", i),
			"aimedIso", ts,
			"expectedIso", ts,
		))
	}

	sortRailDepartures(deps)
	if len(deps) <= railDepShown {
		t.Fatalf("expected > railDepShown (%d) departures, got %d", railDepShown, len(deps))
	}
	truncated := deps[:railDepShown]
	for i, raw := range truncated {
		o := raw.(*Obj)
		if o.Str("expectedIso") == "" {
			t.Fatalf("empty expectedIso displaced valid timed departure at index %d: %s", i, toJSON(o))
		}
		wantID := fmt.Sprintf("timed-%02d", i)
		if o.Str("tripId") != wantID {
			t.Fatalf("truncated[%d].tripId = %q, want %q", i, o.Str("tripId"), wantID)
		}
	}
	// The last 3 items in the full sorted slice must be the 3 missing-expectedIso entries,
	// ordered by (aimedIso with empty last, tripId).
	tail := deps[len(deps)-3:]
	wantTail := []string{"missing-a", "missing-b", "missing-no-aimed"}
	for i, want := range wantTail {
		if got := tail[i].(*Obj).Str("tripId"); got != want {
			t.Fatalf("tail[%d].tripId = %q, want %q", i, got, want)
		}
	}

	// 2. Tied expectedIso breaks ties deterministically by aimedIso, then tripId.
	tied := []any{
		O("tripId", "T3", "aimedIso", "2026-12-16T10:05:00.000Z", "expectedIso", "2026-12-16T10:10:00.000Z"),
		O("tripId", "T1", "aimedIso", "2026-12-16T10:05:00.000Z", "expectedIso", "2026-12-16T10:10:00.000Z"),
		O("tripId", "T2", "aimedIso", "2026-12-16T10:02:00.000Z", "expectedIso", "2026-12-16T10:10:00.000Z"),
	}
	sortRailDepartures(tied)
	wantTied := []string{"T2", "T1", "T3"}
	for i, want := range wantTied {
		if got := tied[i].(*Obj).Str("tripId"); got != want {
			t.Fatalf("tied[%d].tripId = %q, want %q", i, got, want)
		}
	}
}

func TestRailDeparturesHandlerDeterminism(t *testing.T) {
	setTestRTCatalogOp(t, "fgc", &rtCatalogOp{
		AgencyID: "fgc",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "L6", Name: "L6"}},
		Profiles: map[string]*rtLineProfile{
			"L6": {
				Code: "L6",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{{
						ID: "ST1", Name: "Sarrià", Lat: 41.398, Lon: 2.125,
					}},
				}},
			},
		},
	})

	// Build scheduled departures with identical expected times (same departUnix)
	// and different tripIds in scrambled order, served through /api/line/fgc:L6/stop/ST1/departures.
	departUnix := float64(time.Now().Unix() + 900)
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		if op != "getRailDepartures" {
			return nil, fmt.Errorf("unexpected op %s", op)
		}
		// Build from a Go map to simulate randomized input ordering across calls.
		raw := map[string]float64{
			"trip-d": departUnix,
			"trip-a": departUnix,
			"trip-c": departUnix,
			"trip-b": departUnix,
			"trip-e": departUnix + 60,
		}
		sched := make([]any, 0, len(raw))
		for id, du := range raw {
			sched = append(sched, O(
				"tripId", id,
				"headsign", "Pl. Catalunya",
				"directionId", 0.0,
				"departUnix", du,
				"stopId", "ST1",
				"platform", "1",
			))
		}
		return O("departures", sched, "platforms", O(), "usualPlatforms", nil, "calendarExpired", false), nil
	})

	var baseline string
	for iter := 0; iter < 50; iter++ {
		req := httptest.NewRequest(http.MethodGet, "/api/line/fgc:L6/stop/ST1/departures", nil)
		q := &xreq{
			r:      req,
			method: http.MethodGet,
			params: O("lineId", "fgc:L6", "stopId", "ST1"),
			query:  O(),
		}
		rec := httptest.NewRecorder()
		res := newXres(rec, q)
		if !s.hRailLine(q, res, "departures") {
			t.Fatalf("iter %d: hRailLine did not handle fgc:L6 departures", iter)
		}
		if res.status != 200 {
			t.Fatalf("iter %d: status = %d, want 200 (%s)", iter, res.status, string(res.body))
		}
		got := string(res.body)
		if iter == 0 {
			baseline = got
			parsed, _ := parseJSON(res.body)
			deps := parsed.(*Obj).ObjAt("data").Arr("departures")
			wantIDs := []string{"trip-a", "trip-b", "trip-c", "trip-d", "trip-e"}
			if len(deps) != len(wantIDs) {
				t.Fatalf("departures len = %d, want %d", len(deps), len(wantIDs))
			}
			for i, w := range wantIDs {
				if id := deps[i].(*Obj).Str("tripId"); id != w {
					t.Fatalf("departures[%d].tripId = %q, want %q", i, id, w)
				}
			}
		} else if got != baseline {
			t.Fatalf("departures handler drifted on iter %d:\ngot:  %s\nwant: %s", iter, got, baseline)
		}
	}
}

func TestRailDeparturesFreshnessAndVisorProvenance(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	info := reportOperators[0] // renfe_rodalies (trainStaleAfter = 180s)
	stop := rtLineStop{ID: "79500", Name: "Mataró", Lat: 41.53, Lon: 2.44}
	sched := []any{
		O("tripId", "5127M10001R1", "headsign", "Dest", "directionId", 0.0, "departUnix", float64(now.Unix()+300), "stopId", "79500", "platform", ""),
		O("tripId", "5127M10002R1", "headsign", "Dest", "directionId", 0.0, "departUnix", float64(now.Unix()+600), "stopId", "79500", "platform", ""),
	}

	// 1. Fresh trip_updates + one fresh vehicle and one stale vehicle.
	snapMixed := &rtSnapshot{
		AgencyID:          info.ID,
		FetchedAt:         now,
		FeedTimestamp:     uint64(now.Unix()),
		TripsFetchedAt:    now,
		TripFeedTimestamp: uint64(now.Unix()),
		Vehicles: []rtVehicle{
			{TripID: "5127M10001R1", ObservedAt: now.Unix() - 20},
			{TripID: "5127M10002R1", ObservedAt: now.Unix() - 300}, // > 180s stale
		},
		TripDelays: map[string]int32{
			"5127M10001R1": 120,
			"5127M10002R1": 180,
		},
	}
	deps := railDeparturesResponse(info, stop, sched, snapMixed, nil, nil, now).Arr("departures")
	byTrip := map[string]*Obj{}
	for _, raw := range deps {
		o := raw.(*Obj)
		byTrip[o.Str("tripId")] = o
	}
	if d := byTrip["5127M10001R1"]; d.Get("isRealTime") != true || d.Get("isTheoretical") != false || d.Has("unofficial") {
		t.Errorf("fresh official trip should be live without unofficial flag: %s", toJSON(d))
	}
	if d := byTrip["5127M10002R1"]; d.Get("isRealTime") != false || d.Get("isTheoretical") != true || d.Get("delayMins") != nil {
		t.Errorf("stale vehicle must fall back to theoretical timetable: %s", toJSON(d))
	}

	// 2. Fresh vehicle + stale trip_updates -> not real time.
	snapStaleTrips := &rtSnapshot{
		AgencyID:          info.ID,
		FetchedAt:         now,
		FeedTimestamp:     uint64(now.Unix()),
		TripsFetchedAt:    now.Add(-5 * time.Minute),
		TripFeedTimestamp: uint64(now.Add(-5 * time.Minute).Unix()),
		Vehicles: []rtVehicle{
			{TripID: "5127M10001R1", ObservedAt: now.Unix() - 10},
		},
		TripDelays: map[string]int32{
			"5127M10001R1": 120,
		},
	}
	staleTripsDeps := railDeparturesResponse(info, stop, sched[:1], snapStaleTrips, nil, nil, now).Arr("departures")
	if d := staleTripsDeps[0].(*Obj); d.Get("isRealTime") != false || d.Get("isTheoretical") != true {
		t.Errorf("stale trip_updates must yield isRealTime=false, isTheoretical=true: %s", toJSON(d))
	}

	// 3. Stale TripVehicles (AMB-style) -> not real time.
	ambSched := []any{O("tripId", "AMB_T1", "headsign", "Dest", "directionId", 0.0, "departUnix", float64(now.Unix()+300))}
	snapStaleAmb := &rtSnapshot{
		AgencyID:          ambAgencyID,
		TripsFetchedAt:    now.Add(-5 * time.Minute),
		TripFeedTimestamp: uint64(now.Add(-5 * time.Minute).Unix()),
		TripVehicles:      map[string]string{"AMB_T1": "3318"},
		TripDelays:        map[string]int32{"AMB_T1": 120},
	}
	ambDeps := railDeparturesResponse(ambOperator, stop, ambSched, snapStaleAmb, nil, nil, now).Arr("departures")
	if d := ambDeps[0].(*Obj); d.Get("isRealTime") != false || d.Get("isTheoretical") != true {
		t.Errorf("stale TripVehicles must yield isRealTime=false, isTheoretical=true: %s", toJSON(d))
	}

	// 4. Visor-backed delay fallback sets unofficial: true.
	visorDelay := 4.0
	snapVisor := &rtSnapshot{
		AgencyID: info.ID,
		RenfeMap: &renfeMapSnapshot{
			At:         now.Add(-15 * time.Second),
			CommuterAt: now.Add(-15 * time.Second),
			Commuter: map[string]renfeFlotaTrain{
				"10001": {CodTren: "10001", DelayMins: &visorDelay},
			},
		},
	}
	visorDeps := railDeparturesResponse(info, stop, sched[:1], snapVisor, nil, nil, now).Arr("departures")
	if d := visorDeps[0].(*Obj); d.Get("isRealTime") != true || d.Str("delaySource") != renfeMapSourceTag || d.Get("unofficial") != true {
		t.Errorf("visor-backed departure must set unofficial=true: %s", toJSON(d))
	}
}
