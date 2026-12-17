package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestFormatScheduleDayObj(t *testing.T) {
	// Duplicate minute, unsorted, plus post-midnight 24:15 -> 00:15 kept at end.
	o := formatScheduleDayObj([]int{6*3600 + 30*60, 6*3600 + 15*60, 6*3600 + 15*60 + 20, 24*3600 + 15*60})
	if o.Num("count") != 3 {
		t.Fatalf("count = %v, want 3", o.Num("count"))
	}
	if o.Str("first") != "06:15" || o.Str("last") != "00:15" {
		t.Fatalf("first=%q last=%q, want 06:15 .. 00:15", o.Str("first"), o.Str("last"))
	}
	empty := formatScheduleDayObj(nil)
	if empty.Num("count") != 0 || empty.Get("first") != nil {
		t.Fatalf("unexpected empty schedule obj: %v", empty)
	}
}

func TestTodayScheduleDayTypeAndNextWeekday(t *testing.T) {
	wed := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid) // Wednesday
	if got := todayScheduleDayType(wed); got != "weekday" {
		t.Fatalf("got %q, want weekday", got)
	}
	sat := nextWeekdayDate(wed, time.Saturday)
	if sat.Weekday() != time.Saturday || sat.Day() != 28 {
		t.Fatalf("next Saturday = %v", sat)
	}
	sun := nextWeekdayDate(wed, time.Sunday)
	if sun.Weekday() != time.Sunday || sun.Day() != 29 {
		t.Fatalf("next Sunday = %v", sun)
	}
}

func TestGencatBusSpatialDedup(t *testing.T) {
	idx := map[string][][2]float64{}
	// Moventis C-10 in Mataró-Barcelona
	movC10 := &rtLineProfile{
		Code: "C-10",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.5381, Lon: 2.4447},
			{Lat: 41.4820, Lon: 2.3180},
			{Lat: 41.3902, Lon: 2.1801},
		}}},
	}
	recordDedicatedBus(idx, movAgencyID, "C-10", movC10)
	// Girona L1 in Girona
	girL1 := &rtLineProfile{
		Code:       "L1",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.98, Lon: 2.82}, {Lat: 41.97, Lon: 2.81}}}},
	}
	recordDedicatedBus(idx, gironaAgencyID, "L1", girL1)
	// Reus Transport L11 and L33 in Reus (~6 km from Vila-seca)
	reusL11 := &rtLineProfile{
		Code: "L11",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1557, Lon: 1.1069},
			{Lat: 41.1490, Lon: 1.1120},
		}}},
	}
	reusL33 := &rtLineProfile{
		Code: "L33",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1560, Lon: 1.1080},
			{Lat: 41.1470, Lon: 1.1150},
		}}},
	}
	recordDedicatedBus(idx, reusAgencyID, "L11", reusL11)
	recordDedicatedBus(idx, reusAgencyID, "L33", reusL33)
	// Calafell atm_urban CAL-L1 and CAL-L2 (~4.5 km from El Vendrell)
	calL1 := &rtLineProfile{
		Code: "CAL-L1",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1900, Lon: 1.5680},
			{Lat: 41.1960, Lon: 1.5750},
		}}},
	}
	calL2 := &rtLineProfile{
		Code: "CAL-L2",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1910, Lon: 1.5690},
			{Lat: 41.1980, Lon: 1.5760},
		}}},
	}
	recordDedicatedBus(idx, atmUrbanAgencyID, "CAL-L1", calL1)
	recordDedicatedBus(idx, atmUrbanAgencyID, "CAL-L2", calL2)

	// gencat_bus C10 overlapping moventis:C-10 in Mataró-Barcelona -> duplicate!
	gcC10 := &rtLineProfile{
		Code: "0010",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.5385, Lon: 2.4450},
			{Lat: 41.4830, Lon: 2.3190},
			{Lat: 41.3910, Lon: 2.1810},
		}}},
	}
	if !isGencatBusDuplicate("C10", gcC10, idx) {
		t.Fatal("expected gencat_bus C10 overlapping Mataró-Barcelona to be deduplicated against moventis:C-10")
	}

	// gencat_bus L11 and L33 in Vila-seca (~6 km from Reus) -> NOT duplicates!
	vilaSecaL11 := &rtLineProfile{
		Code: "0711",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1108, Lon: 1.1456},
			{Lat: 41.1060, Lon: 1.1520},
		}}},
	}
	vilaSecaL33 := &rtLineProfile{
		Code: "0733",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1112, Lon: 1.1460},
			{Lat: 41.1050, Lon: 1.1510},
		}}},
	}
	if isGencatBusDuplicate("L11", vilaSecaL11, idx) {
		t.Fatal("expected Vila-seca L11 NOT to be shadowed by Reus Transport L11")
	}
	if isGencatBusDuplicate("L33", vilaSecaL33, idx) {
		t.Fatal("expected Vila-seca L33 NOT to be shadowed by Reus Transport L33")
	}

	// gencat_bus L1 and L2 in El Vendrell -> NOT shadowed by Girona L1 or Calafell CAL-L1/CAL-L2!
	gcVendrellL1 := &rtLineProfile{
		Code: "0801",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.2200, Lon: 1.5350},
			{Lat: 41.2160, Lon: 1.5400},
		}}},
	}
	gcVendrellL2 := &rtLineProfile{
		Code: "0802",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.2210, Lon: 1.5340},
			{Lat: 41.2170, Lon: 1.5410},
		}}},
	}
	if isGencatBusDuplicate("L1", gcVendrellL1, idx) {
		t.Fatal("expected El Vendrell L1 NOT to be shadowed by Girona L1 or Calafell CAL-L1")
	}
	if isGencatBusDuplicate("L2", gcVendrellL2, idx) {
		t.Fatal("expected El Vendrell L2 NOT to be shadowed by Calafell CAL-L2")
	}
}

func TestFindGencatBusScheduleMatchSpatialDisambiguation(t *testing.T) {
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		Lines: []rtRoute{
			{Code: "0101", DisplayCode: "e1", Name: "Sabadell - Barcelona"},
			{Code: "0102", DisplayCode: "e1", Name: "Tarragona - El Vendrell"},
		},
		Profiles: map[string]*rtLineProfile{
			"0101": {Code: "0101", Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.546, Lon: 2.108}, {Lat: 41.422, Lon: 2.187}}}}},
			"0102": {Code: "0102", Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.119, Lon: 1.245}, {Lat: 41.220, Lon: 1.535}}}}},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(gencatBusAgencyID) })

	srcSab := &rtLineProfile{Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.540, Lon: 2.110}, {Lat: 41.425, Lon: 2.185}}}}}
	gotCode, gotProf, ok := findGencatBusScheduleMatch("e1", srcSab)
	if !ok || gotCode != "0101" || gotProf == nil {
		t.Fatalf("findGencatBusScheduleMatch(e1, Sabadell) = (%q, %v, %v), want (0101, non-nil, true)", gotCode, gotProf, ok)
	}

	srcTar := &rtLineProfile{Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.120, Lon: 1.250}, {Lat: 41.218, Lon: 1.530}}}}}
	gotCode, gotProf, ok = findGencatBusScheduleMatch("e1", srcTar)
	if !ok || gotCode != "0102" || gotProf == nil {
		t.Fatalf("findGencatBusScheduleMatch(e1, Tarragona) = (%q, %v, %v), want (0102, non-nil, true)", gotCode, gotProf, ok)
	}
}

func importTestTimetable(t *testing.T, agencyID string, files map[string]string) (*rtTimetable, string) {
	t.Helper()
	dir := t.TempDir()
	return importTestTimetableInDir(t, dir, agencyID, files)
}

func importTestTimetableInDir(t *testing.T, dir, agencyID string, files map[string]string) (*rtTimetable, string) {
	t.Helper()
	zipPath := filepath.Join(dir, agencyID+".zip")
	dbPath := filepath.Join(dir, agencyID+".db")
	writeTestZip(t, zipPath, files)
	if err := importGTFS(agencyID, zipPath, dbPath, nil, ""); err != nil {
		t.Fatalf("importGTFS(%s): %v", agencyID, err)
	}
	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		t.Fatalf("openRtTimetable(%s): %v", agencyID, err)
	}
	t.Cleanup(func() { _ = tt.db.Close() })
	return tt, dbPath
}

func TestDayScheduleSecsPass3CalendarDatesExpiredAndFuture(t *testing.T) {
	// Models a calendar_dates-only feed like TMG Girona NAP 1570:
	// calendar.txt has all-zero weekday bits and active dates live in calendar_dates.
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"TMG,TMG Girona,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R_L1,TMG,L1,Avellaneda - Montjuïc,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Estació,41.979,2.817,0,\n" +
			"ST2,Centre,41.985,2.824,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"R_L1,SVC_WD,T1,Centre,0\n" +
			"R_L1,SVC_WD,T2,Centre,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,ST1,1\n" +
			"T1,08:15:00,08:15:00,ST2,2\n" +
			"T2,09:00:00,09:00:00,ST1,1\n" +
			"T2,09:15:00,09:15:00,ST2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_WD,0,0,0,0,0,0,0,20260101,20261231\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"SVC_WD,20261216,1\n" + // Wednesday
			"SVC_WD,20261230,1\n", // Wednesday
	}
	tt, _ := importTestTimetable(t, "girona", feed)
	ctx := context.Background()

	// Case 1: Gap on Wednesday 2026-12-23, but future Wednesday 2026-12-30 exists -> calendarExpired = false.
	gapWed := time.Date(2026, 12, 23, 12, 0, 0, 0, madrid)
	secs, expired, err := tt.dayScheduleSecs(ctx, "L1", "ST1", 0, gapWed)
	if err != nil {
		t.Fatalf("dayScheduleSecs(gapWed): %v", err)
	}
	if len(secs) != 2 {
		t.Fatalf("gapWed len(secs) = %d, want 2", len(secs))
	}
	if expired {
		t.Fatalf("gapWed calendarExpired = true, want false (future active date 20261230 exists)")
	}

	// Case 2: Expired after 2026-12-31 (Wednesday 2027-01-06) -> falls back to 2026-12-30 with calendarExpired = true.
	expWed := time.Date(2027, 1, 6, 12, 0, 0, 0, madrid)
	secs, expired, err = tt.dayScheduleSecs(ctx, "L1", "ST1", 0, expWed)
	if err != nil {
		t.Fatalf("dayScheduleSecs(expWed): %v", err)
	}
	if len(secs) != 2 {
		t.Fatalf("expWed len(secs) = %d, want 2", len(secs))
	}
	if !expired {
		t.Fatalf("expWed calendarExpired = false, want true (only past calendar_dates exist)")
	}
}

func TestFindNearestMatchingCalendarDateFiltersStopAndDirection(t *testing.T) {
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"A1,Test,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R1,A1,L1,Line 1,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"P1,Parent Hub,41.50,2.10,1,\n" +
			"ST_A,Stop A,41.50,2.10,0,\n" +
			"ST_B1,Platform 1,41.51,2.11,0,P1\n" +
			"ST_B2,Platform 2,41.51,2.11,0,P1\n" +
			"ST_END,Terminus,41.52,2.12,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"R1,SVC_DIR0,T_DIR0,Terminus,0\n" +
			"R1,SVC_DIR1,T_DIR1,Stop A,1\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_DIR0,08:00:00,08:00:00,ST_A,1\n" +
			"T_DIR0,08:10:00,08:10:00,ST_END,2\n" +
			"T_DIR1,09:00:00,09:00:00,ST_B1,1\n" +
			"T_DIR1,09:10:00,09:10:00,ST_A,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_DIR0,0,0,0,0,0,0,0,20260101,20261231\n" +
			"SVC_DIR1,0,0,0,0,0,0,0,20260101,20261231\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"SVC_DIR0,20261230,1\n" + // future Wednesday, dir 0 only, ST_A -> ST_END
			"SVC_DIR1,20261216,1\n", // past Wednesday, dir 1 only, ST_B1 -> ST_A
	}
	tt, _ := importTestTimetable(t, "test_filter", feed)
	ctx := context.Background()
	wed := time.Date(2026, 12, 23, 12, 0, 0, 0, madrid)

	// Querying ST_B2 (parent_station sibling of ST_B1) in direction 1 must skip 20261230 (dir 0 / ST_A)
	// and match past date 20261216 with isPast = true.
	gotDate, isPast := tt.findNearestMatchingCalendarDate(ctx, "L1", "ST_B2", 1, wed)
	if gotDate != "20261216" || !isPast {
		t.Fatalf("ST_B2 dir 1: got (%q, %v), want (\"20261216\", true)", gotDate, isPast)
	}

	// Querying ST_B1 in direction 0 has no matching trips at all.
	gotDate, isPast = tt.findNearestMatchingCalendarDate(ctx, "L1", "ST_B1", 0, wed)
	if gotDate != "" || isPast {
		t.Fatalf("ST_B1 dir 0: got (%q, %v), want (\"\", false)", gotDate, isPast)
	}

	// Querying ST_END (terminal stop only) in direction 0 must skip terminal stop_times.
	gotDate, isPast = tt.findNearestMatchingCalendarDate(ctx, "L1", "ST_END", 0, wed)
	if gotDate != "" || isPast {
		t.Fatalf("ST_END dir 0: got (%q, %v), want (\"\", false)", gotDate, isPast)
	}
}

func TestBuildRailLineScheduleWeekdayFallback(t *testing.T) {
	// Models Rubíbus (agency:RUB_ in NAP 2059) where Wednesday has 0 departures
	// while Thursday (another weekday) has service.
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"RUB_,Rubíbus,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"RUB_1,RUB_,1,Can Serrafossà - Estació,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Can Serrafossà,41.49,2.03,0,\n" +
			"S2,Estació Rubí,41.495,2.035,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"RUB_1,SVC_THU,T_THU1,Estació Rubí,0\n" +
			"RUB_1,SVC_THU,T_THU2,Estació Rubí,0\n" +
			"RUB_1,SVC_SAT,T_SAT1,Estació Rubí,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_THU1,07:00:00,07:00:00,S1,1\n" +
			"T_THU1,07:20:00,07:20:00,S2,2\n" +
			"T_THU2,07:30:00,07:30:00,S1,1\n" +
			"T_THU2,07:50:00,07:50:00,S2,2\n" +
			"T_SAT1,08:00:00,08:00:00,S1,1\n" +
			"T_SAT1,08:20:00,08:20:00,S2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_THU,0,0,0,1,0,0,0,20260101,20261231\n" +
			"SVC_SAT,0,0,0,0,0,1,0,20260101,20261231\n",
	}
	importTestTimetableInDir(t, tmpDir, rubibusAgencyID, feed)

	op := &rtCatalogOp{
		AgencyID: rubibusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "1", Name: "Can Serrafossà - Estació"}},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Code: "1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Estació Rubí",
					Stops: []rtLineStop{
						{ID: "S1", Name: "Can Serrafossà"},
						{ID: "S2", Name: "Estació Rubí"},
					},
				}},
			},
		},
	}

	wed := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid) // Wednesday
	out := buildRailLineSchedule(context.Background(), rubibusOperator, op, "1", "", wed)
	if out == nil {
		t.Fatal("buildRailLineSchedule returned nil")
	}
	dirs := out.Get("directions").([]any)
	if len(dirs) != 1 {
		t.Fatalf("len(directions) = %d, want 1", len(dirs))
	}
	days := dirs[0].(*Obj).Get("days").(*Obj)
	wk := days.Get("weekday").(*Obj)
	if wk.Num("count") != 2 {
		t.Fatalf("weekday count = %v, want 2 (fallback from empty Wednesday to Thursday)", wk.Num("count"))
	}
	if out.Get("calendarExpired") != false {
		t.Fatalf("calendarExpired = %v, want false for active 2026 calendar", out.Get("calendarExpired"))
	}

	// Now query after 2026-12-31 -> still recovers weekday departures and sets calendarExpired = true.
	expWed := time.Date(2027, 1, 6, 12, 0, 0, 0, madrid)
	outExp := buildRailLineSchedule(context.Background(), rubibusOperator, op, "1", "", expWed)
	if outExp == nil {
		t.Fatal("buildRailLineSchedule(expired) returned nil")
	}
	wkExp := outExp.Get("directions").([]any)[0].(*Obj).Get("days").(*Obj).Get("weekday").(*Obj)
	if wkExp.Num("count") != 2 {
		t.Fatalf("expired weekday count = %v, want 2", wkExp.Num("count"))
	}
	if outExp.Get("calendarExpired") != true {
		t.Fatalf("expired calendarExpired = %v, want true", outExp.Get("calendarExpired"))
	}
}

func TestDeparturesPass3CalendarDatesFallback(t *testing.T) {
	// Models TMG Girona NAP 1570 (calendar_dates-only, expires 2026-12-31)
	// queried on Friday 2027-01-01 at 08:15 Europe/Madrid.
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"TMG,TMG Girona,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R_L1,TMG,L1,Avellaneda - Montjuïc,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Estació,41.979,2.817,0,\n" +
			"ST2,Centre,41.985,2.824,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"R_L1,SVC_FRI,T1,Centre,0\n" +
			"R_L1,SVC_FRI,T2,Centre,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:30:00,08:30:00,ST1,1\n" +
			"T1,08:45:00,08:45:00,ST2,2\n" +
			"T2,09:00:00,09:00:00,ST1,1\n" +
			"T2,09:15:00,09:15:00,ST2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_FRI,0,0,0,0,0,0,0,20260101,20261231\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"SVC_FRI,20261225,1\n", // Friday
	}
	tt, _ := importTestTimetable(t, "girona", feed)
	ctx := context.Background()

	now := time.Date(2027, 1, 1, 8, 15, 0, 0, madrid) // Friday 2027-01-01 08:15
	deps, err := tt.departures(ctx, "L1", "ST1", 0, now)
	if err != nil {
		t.Fatalf("departures: %v", err)
	}
	if len(deps) != 2 {
		t.Fatalf("len(deps) = %d, want 2", len(deps))
	}
	wantFirst := time.Date(2027, 1, 1, 8, 30, 0, 0, madrid).Unix()
	wantSecond := time.Date(2027, 1, 1, 9, 0, 0, 0, madrid).Unix()
	if deps[0].DepartUnix != wantFirst || deps[1].DepartUnix != wantSecond {
		t.Fatalf("DepartUnix = [%d, %d], want [%d, %d] (anchored to 2027-01-01)", deps[0].DepartUnix, deps[1].DepartUnix, wantFirst, wantSecond)
	}
}

func TestGTFSFeedHealthAndDataHealthEndpoint(t *testing.T) {
	if got := len(allGTFSFeedOperators()); got != 19 {
		t.Fatalf("len(allGTFSFeedOperators()) = %d, want 19", got)
	}

	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	// 1. Expired feed (Empuriabrava / atm_urban ending 2026-04-30)
	empFeed := baseValidFeed()
	empFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,1,1,1,1,1,0,0,20260101,20260430\n"
	importTestTimetableInDir(t, tmpDir, atmUrbanAgencyID, empFeed)

	// 2. Expiring soon calendar_dates-only feed (TMG Girona NAP 1570 ending 2026-12-31)
	gironaFeed := baseValidFeed()
	gironaFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,0,0,0,0,0,0,0,20260101,20991231\n"
	gironaFeed["calendar_dates.txt"] = "service_id,date,exception_type\nS1,20261231,1\n"
	gironaFeed["feed_info.txt"] = "feed_publisher_name,feed_publisher_url,feed_lang,feed_start_date,feed_end_date,feed_version\n" +
		"TMG,http://example.com,ca,20260101,20261231,v2026\n"
	importTestTimetableInDir(t, tmpDir, gironaAgencyID, gironaFeed)

	// 3. Expiring soon standard calendar feed (EMT Tarragona NAP 1694 ending 2026-12-31)
	emtFeed := baseValidFeed()
	emtFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,1,1,1,1,1,1,1,20260622,20261231\n"
	emtFeed["feed_info.txt"] = "feed_publisher_name,feed_publisher_url,feed_lang,feed_start_date,feed_end_date,feed_version\n" +
		"EMT,http://example.com,ca,20260622,20261231,mdb-2777\n"
	importTestTimetableInDir(t, tmpDir, emtTarragonaAgencyID, emtFeed)

	// 4. Healthy future feed (FGC ending 2027-06-30)
	fgcFeed := baseValidFeed()
	fgcFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,1,1,1,1,1,1,1,20260101,20270630\n"
	importTestTimetableInDir(t, tmpDir, "fgc", fgcFeed)

	// Verify classification on 2026-12-20 (11 days before 2026-12-31).
	refNow := time.Date(2026, 12, 20, 12, 0, 0, 0, madrid)
	list := gtfsFeedHealthList(context.Background(), refNow)
	if len(list) != 4 {
		t.Fatalf("len(gtfsFeedHealthList) = %d, want 4", len(list))
	}
	byID := map[string]*Obj{}
	for _, raw := range list {
		o := raw.(*Obj)
		byID[o.Str("agencyId")] = o
	}

	if got := byID[atmUrbanAgencyID]; got.Str("status") != "expired" || got.Str("effectiveEndDate") != "2026-04-30" || got.Num("daysRemaining") >= 0 {
		t.Fatalf("atm_urban health = %v, want expired / 2026-04-30 / negative daysRemaining", got)
	}
	if got := byID[gironaAgencyID]; got.Str("status") != "expiring_soon" || got.Str("effectiveEndDate") != "2026-12-31" || got.Num("daysRemaining") != 11 {
		t.Fatalf("girona health = %v, want expiring_soon / 2026-12-31 / 11", got)
	}
	if got := byID[emtTarragonaAgencyID]; got.Str("status") != "expiring_soon" || got.Str("effectiveEndDate") != "2026-12-31" || got.Num("daysRemaining") != 11 {
		t.Fatalf("emt_tarragona health = %v, want expiring_soon / 2026-12-31 / 11", got)
	}
	if got := byID["fgc"]; got.Str("status") != "ok" || got.Str("effectiveEndDate") != "2027-06-30" || got.Num("daysRemaining") <= 14 {
		t.Fatalf("fgc health = %v, want ok / 2027-06-30 / >14", got)
	}

	// Integration test against GET /api/data-health via the worker bridge.
	s := newNetworkVehiclesTestServer(t, func(op string, args *Obj) (any, error) {
		return []any{}, nil
	})
	k := newWorker(func(m serverMsg) {
		s.bridge.outbox.push(m)
	})
	k.railTT = &railTimetables{}
	s.bridge.mu.Lock()
	s.bridge.worker = k
	s.bridge.mu.Unlock()
	go k.dispatch()
	t.Cleanup(func() {
		k.exit()
		s.bridge.outbox.close()
		<-s.bridge.consumeDone
		k.railTT.close()
	})

	rec := serveReq(s, http.MethodGet, "/api/data-health", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/data-health status = %d, want 200", rec.Code)
	}
	var payload struct {
		Success   bool `json:"success"`
		GtfsFeeds []struct {
			AgencyID         string  `json:"agencyId"`
			EffectiveEndDate string  `json:"effectiveEndDate"`
			DaysRemaining    float64 `json:"daysRemaining"`
			Status           string  `json:"status"`
		} `json:"gtfsFeeds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal /api/data-health: %v", err)
	}
	if !payload.Success || len(payload.GtfsFeeds) != 4 {
		t.Fatalf("/api/data-health gtfsFeeds count = %d (success=%v), want 4", len(payload.GtfsFeeds), payload.Success)
	}
	foundGirona := false
	for _, f := range payload.GtfsFeeds {
		if f.AgencyID == gironaAgencyID && f.EffectiveEndDate == "2026-12-31" && f.Status != "" {
			foundGirona = true
		}
	}
	if !foundGirona {
		t.Fatalf("/api/data-health gtfsFeeds missing expected girona entry: %+v", payload.GtfsFeeds)
	}
}

func TestBuildMoventisGencatScheduleAliasedLines(t *testing.T) {
	g := loadTestGencat(t)
	prevLoaded := gcLoaded
	gcOnce.Do(func() {})
	gcLoaded = g
	t.Cleanup(func() {
		gcLoaded = prevLoaded
	})

	info := operatorInfo{ID: movAgencyID, Name: "Moventis"}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid) // Wednesday
	for _, code := range []string{"805", "807", "C-15", "C-17", "C-19", "C-10"} {
		sched := buildMoventisGencatSchedule(info, code, "", now)
		if sched == nil {
			t.Fatalf("buildMoventisGencatSchedule(%q) returned nil", code)
		}
		if got := sched.Str("source"); got != "gencat_casas" {
			t.Errorf("buildMoventisGencatSchedule(%q) source = %q, want gencat_casas", code, got)
		}
		if got := sched.Str("lineId"); got != "moventis:"+code {
			t.Errorf("buildMoventisGencatSchedule(%q) lineId = %q, want moventis:%s", code, got, code)
		}
		dirs, ok := sched.Get("directions").([]any)
		if !ok || len(dirs) == 0 {
			t.Errorf("buildMoventisGencatSchedule(%q) has no directions", code)
		}
	}
}

func TestFindGencatBusScheduleMatchAliases(t *testing.T) {
	prev, hadPrev := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if hadPrev {
			rtCatalog.Store(gencatBusAgencyID, prev)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	mkProf := func(code string, lat, lon float64) *rtLineProfile {
		return &rtLineProfile{
			Code:       code,
			Directions: []rtLineDirection{{Stops: []rtLineStop{{ID: "S1", Lat: lat, Lon: lon}}}},
		}
	}
	gbOp := &rtCatalogOp{
		Lines: []rtRoute{
			{Code: "845"},
			{Code: "847"},
			{Code: "848"},
			{Code: "803 804 805"},
			{Code: "807 C9"},
		},
		Profiles: map[string]*rtLineProfile{
			"845":         mkProf("845", 41.49, 2.32),
			"847":         mkProf("847", 41.49, 2.32),
			"848":         mkProf("848", 41.48, 2.31),
			"803 804 805": mkProf("803 804 805", 41.50, 2.36),
			"807 C9":      mkProf("807 C9", 41.54, 2.40),
		},
	}
	rtCatalog.Store(gencatBusAgencyID, gbOp)

	cases := []struct {
		movCode  string
		wantCode string
		lat, lon float64
	}{
		{"C-15", "845", 41.49, 2.32},
		{"C-17", "847", 41.49, 2.32},
		{"C-19", "848", 41.48, 2.31},
		{"805", "803 804 805", 41.50, 2.36},
		{"807", "807 C9", 41.54, 2.40},
	}
	for _, tc := range cases {
		srcProf := mkProf(tc.movCode, tc.lat, tc.lon)
		gotCode, gotProf, ok := findGencatBusScheduleMatch(tc.movCode, srcProf)
		if !ok || gotCode != tc.wantCode || gotProf == nil {
			t.Errorf("findGencatBusScheduleMatch(%q) = (%q, %v, %v), want (%q, non-nil, true)", tc.movCode, gotCode, gotProf != nil, ok, tc.wantCode)
		}
	}
}

func TestFormatScheduleTimesFromStrings(t *testing.T) {
	cases := []struct {
		name      string
		raw       []string
		wantCount float64
		wantFirst any
		wantLast  any
	}{
		{
			name:      "empty slice",
			raw:       nil,
			wantCount: 0,
			wantFirst: nil,
			wantLast:  nil,
		},
		{
			name:      "all invalid entries skipped",
			raw:       []string{"", "12", "ab:cd", "-1:00", "10:60", "10:-5", "bad"},
			wantCount: 0,
			wantFirst: nil,
			wantLast:  nil,
		},
		{
			name:      "mixed valid and invalid entries deduplicated and sorted",
			raw:       []string{" 08:30 ", "bad", "07:15", "07:15", "09:00", "99:99"},
			wantCount: 3,
			wantFirst: "07:15",
			wantLast:  "09:00",
		},
		{
			name:      "post-midnight 00:00..03:59 rolls over after 23:59 when len > 5",
			raw:       []string{"06:00", "08:00", "12:00", "18:00", "23:45", "00:15", "01:30", "03:59"},
			wantCount: 8,
			wantFirst: "06:00",
			wantLast:  "03:59",
		},
		{
			name:      "early morning stays first when len <= 5",
			raw:       []string{"01:00", "02:30", "03:45"},
			wantCount: 3,
			wantFirst: "01:00",
			wantLast:  "03:45",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatScheduleTimesFromStrings(tc.raw)
			if got.Num("count") != tc.wantCount {
				t.Fatalf("count = %v, want %v", got.Num("count"), tc.wantCount)
			}
			if got.Get("first") != tc.wantFirst || got.Get("last") != tc.wantLast {
				t.Fatalf("first=%v last=%v, want %v .. %v", got.Get("first"), got.Get("last"), tc.wantFirst, tc.wantLast)
			}
		})
	}
}

func TestBuildMataroLineScheduleAliasesAndStopSelection(t *testing.T) {
	ref := time.Date(2026, 6, 3, 12, 0, 0, 0, madrid) // Wednesday
	freezeTestClock(t, ref.UnixMilli())
	ensureTestSchedules(t)

	s := &Server{}

	// Verify line aliases resolve to canonical Mataró line "1".
	for _, alias := range []string{"1", "L1", "l1", "mataro:1", "MATARO:L1"} {
		t.Run("alias_"+alias, func(t *testing.T) {
			sched := s.buildMataroLineSchedule(alias, "", ref)
			if sched == nil {
				t.Fatalf("buildMataroLineSchedule(%q) returned nil", alias)
			}
			if sched.Str("lineId") != "1" || sched.Str("source") != "mataro_schedules" || sched.Str("agency") != "Mataró Bus" {
				t.Fatalf("unexpected header for %q: lineId=%q source=%q agency=%q", alias, sched.Str("lineId"), sched.Str("source"), sched.Str("agency"))
			}
			if sched.Str("todayDayType") != "weekday" {
				t.Errorf("todayDayType = %q, want weekday", sched.Str("todayDayType"))
			}
			dirs, _ := sched.Get("directions").([]any)
			if len(dirs) == 0 {
				t.Fatalf("expected non-empty directions for %q", alias)
			}
			d0 := dirs[0].(*Obj)
			days := d0.Get("days").(*Obj)
			for _, dayKey := range []string{"weekday", "saturday", "sunday"} {
				if days.Get(dayKey).(*Obj).Num("count") <= 0 {
					t.Errorf("%q dir0 %s count = 0, want > 0", alias, dayKey)
				}
			}
		})
	}

	// Verify requested stop selection picks the requested non-first stop when present,
	// and falls back to the first stop when unknown.
	base := s.buildMataroLineSchedule("1", "", ref)
	dirs0 := base.Get("directions").([]any)[0].(*Obj)
	stops0 := dirs0.Get("stops").([]any)
	if len(stops0) < 2 {
		t.Fatalf("expected at least 2 stops on L1 dir0, got %d", len(stops0))
	}
	firstStopID := stops0[0].(*Obj).Str("id")
	secondStopID := stops0[1].(*Obj).Str("id")

	withReq := s.buildMataroLineSchedule("L1", secondStopID, ref)
	gotSel := withReq.Get("directions").([]any)[0].(*Obj).Get("selectedStop").(*Obj).Str("id")
	if gotSel != secondStopID {
		t.Errorf("selectedStop = %q, want requested %q", gotSel, secondStopID)
	}

	withUnknownStop := s.buildMataroLineSchedule("L1", "UNKNOWN_STOP_ID", ref)
	gotFallback := withUnknownStop.Get("directions").([]any)[0].(*Obj).Get("selectedStop").(*Obj).Str("id")
	if gotFallback != firstStopID {
		t.Errorf("unknown stop fallback selectedStop = %q, want first stop %q", gotFallback, firstStopID)
	}

	// Unknown line returns nil.
	if got := s.buildMataroLineSchedule("999", "", ref); got != nil {
		t.Fatalf("expected nil for unknown line 999, got %v", got)
	}

	// Verify Saturday and Sunday todayDayType reporting.
	sat := time.Date(2026, 6, 6, 12, 0, 0, 0, madrid)
	if got := s.buildMataroLineSchedule("1", "", sat).Str("todayDayType"); got != "saturday" {
		t.Errorf("Saturday todayDayType = %q, want saturday", got)
	}
	sun := time.Date(2026, 6, 7, 12, 0, 0, 0, madrid)
	if got := s.buildMataroLineSchedule("1", "", sun).Str("todayDayType"); got != "sunday" {
		t.Errorf("Sunday todayDayType = %q, want sunday", got)
	}
}

func TestHLineSchedule(t *testing.T) {
	ensureTestSchedules(t)

	// Isolate and restore lineScheduleCache and gcLoaded on cleanup.
	lineScheduleCache.mu.Lock()
	origEntries := lineScheduleCache.entries
	lineScheduleCache.entries = map[string]lineScheduleCacheEntry{}
	lineScheduleCache.mu.Unlock()

	prevLoaded := gcLoaded
	gcOnce.Do(func() {})
	g := loadTestGencat(t)
	gcLoaded = g

	t.Cleanup(func() {
		lineScheduleCache.mu.Lock()
		lineScheduleCache.entries = origEntries
		lineScheduleCache.mu.Unlock()
		gcLoaded = prevLoaded
	})

	s := newNetworkVehiclesTestServer(t, nil)

	// 1. Missing lineId (whitespace-only) returns 400.
	t.Run("400 missing lineId", func(t *testing.T) {
		rec := serveReq(s, http.MethodGet, "/api/line/%20/schedule", nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Success bool   `json:"success"`
			Error   string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal 400 response: %v", err)
		}
		if payload.Success || payload.Error != "Missing lineId" {
			t.Fatalf("unexpected 400 payload: %+v", payload)
		}
	})

	// 2. Mataró routing returns 200 and populates cache.
	t.Run("200 Mataro routing and cache hit", func(t *testing.T) {
		rec := serveReq(s, http.MethodGet, "/api/line/mataro:1/schedule", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/line/mataro:1/schedule status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=120" {
			t.Errorf("Cache-Control = %q, want public, max-age=120", cc)
		}
		var payload struct {
			Success bool `json:"success"`
			Data    struct {
				LineID string `json:"lineId"`
				Source string `json:"source"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if !payload.Success || payload.Data.LineID != "1" || payload.Data.Source != "mataro_schedules" {
			t.Fatalf("unexpected payload: %+v", payload)
		}

		// Replace the cached entry's data sentinel to prove the second request serves directly from cache.
		lineScheduleCache.mu.Lock()
		if len(lineScheduleCache.entries) != 1 {
			lineScheduleCache.mu.Unlock()
			t.Fatalf("expected 1 cache entry, got %d", len(lineScheduleCache.entries))
		}
		for k, e := range lineScheduleCache.entries {
			e.data = O("lineId", "1", "source", "cached_sentinel")
			lineScheduleCache.entries[k] = e
		}
		lineScheduleCache.mu.Unlock()

		rec2 := serveReq(s, http.MethodGet, "/api/line/mataro:1/schedule", nil)
		if rec2.Code != http.StatusOK {
			t.Fatalf("cached GET status = %d, want 200", rec2.Code)
		}
		if err := json.Unmarshal(rec2.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal cached response: %v", err)
		}
		if payload.Data.Source != "cached_sentinel" {
			t.Errorf("second request did not hit cache: source = %q, want cached_sentinel", payload.Data.Source)
		}
	})

	// 3. Crosswalk hit and miss diagnostic logging path on a Gencat/Moventis line.
	t.Run("crosswalk diagnostics on unknown stopId", func(t *testing.T) {
		// Pick a crosswalk stop ID if present, otherwise use a synthetic unmatched ID.
		xwalkStop := "UNMATCHED_STOP_999"
		for k := range g.Crosswalk.Stops {
			xwalkStop = k
			break
		}
		rec := serveReq(s, http.MethodGet, "/api/line/moventis:C-10/schedule?stopId="+xwalkStop, nil)
		// Whether moventis is registered in rtCatalog or not, the diagnostic block runs before returning 200 or 404.
		if rec.Code != http.StatusOK && rec.Code != http.StatusNotFound {
			t.Fatalf("unexpected status = %d for crosswalk check", rec.Code)
		}
	})

	// 4. Unknown line returns 404.
	t.Run("404 unknown line", func(t *testing.T) {
		rec := serveReq(s, http.MethodGet, "/api/line/unknown_line_999/schedule", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET unknown line status = %d, want 404; body=%s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Success bool   `json:"success"`
			Error   string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal 404 response: %v", err)
		}
		if payload.Success || payload.Error != "Schedule not available for this line" {
			t.Fatalf("unexpected 404 payload: %+v", payload)
		}
	})
}

func TestBuildRailLineScheduleActiveFeedExpiringSoon(t *testing.T) {
	// Models reus_transport on Thursday 2026-12-17 with end_date 2026-12-21 (4 days remaining)
	// as well as an active feed expiring in 1 day (2026-12-18) where upcoming Sat/Sun fall
	// past effectiveEndDate.
	mkOp := func(agencyID, code string) *rtCatalogOp {
		return &rtCatalogOp{
			AgencyID: agencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: code, Name: "Test Line " + code}},
			Profiles: map[string]*rtLineProfile{
				code: {
					Code: code,
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Headsign:    "Centre",
						Stops: []rtLineStop{
							{ID: "S1", Name: "Origin"},
							{ID: "S2", Name: "Centre"},
						},
					}},
				},
			},
		}
	}
	mkFeed := func(endDate string) map[string]string {
		return map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"REUS,Reus Transport,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
				"R_L10,REUS,L10,L10 Test,3\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"S1,Origin,41.155,1.106,0,\n" +
				"S2,Centre,41.150,1.112,0,\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"R_L10,SVC_WD,T_WD1,Centre,0\n" +
				"R_L10,SVC_WD,T_WD2,Centre,0\n" +
				"R_L10,SVC_SAT,T_SAT1,Centre,0\n" +
				"R_L10,SVC_SUN,T_SUN1,Centre,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T_WD1,07:00:00,07:00:00,S1,1\n" +
				"T_WD1,07:15:00,07:15:00,S2,2\n" +
				"T_WD2,08:00:00,08:00:00,S1,1\n" +
				"T_WD2,08:15:00,08:15:00,S2,2\n" +
				"T_SAT1,09:00:00,09:00:00,S1,1\n" +
				"T_SAT1,09:15:00,09:15:00,S2,2\n" +
				"T_SUN1,10:00:00,10:00:00,S1,1\n" +
				"T_SUN1,10:15:00,10:15:00,S2,2\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"SVC_WD,1,1,1,1,1,0,0,20260101," + endDate + "\n" +
				"SVC_SAT,0,0,0,0,0,1,0,20260101," + endDate + "\n" +
				"SVC_SUN,0,0,0,0,0,0,1,20260101," + endDate + "\n",
		}
	}

	t.Run("expiring in 4 days (reus_transport 2026-12-17 -> 2026-12-21)", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
		sharedRailTT.close()
		t.Cleanup(func() { sharedRailTT.close() })

		importTestTimetableInDir(t, tmpDir, reusAgencyID, mkFeed("20261221"))
		thu := time.Date(2026, 12, 17, 12, 0, 0, 0, madrid)
		out := buildRailLineSchedule(context.Background(), reusOperator, mkOp(reusAgencyID, "L10"), "L10", "", thu)
		if out == nil {
			t.Fatal("buildRailLineSchedule returned nil")
		}
		if out.Get("calendarExpired") != false {
			t.Fatalf("calendarExpired = %v, want false (4 days before expiry)", out.Get("calendarExpired"))
		}
		days := out.Get("directions").([]any)[0].(*Obj).Get("days").(*Obj)
		if days.Get("weekday").(*Obj).Num("count") != 2 {
			t.Fatalf("weekday count = %v, want 2", days.Get("weekday").(*Obj).Num("count"))
		}
		if days.Get("saturday").(*Obj).Num("count") != 1 {
			t.Fatalf("saturday count = %v, want 1", days.Get("saturday").(*Obj).Num("count"))
		}
		if days.Get("sunday").(*Obj).Num("count") != 1 {
			t.Fatalf("sunday count = %v, want 1", days.Get("sunday").(*Obj).Num("count"))
		}

		// After expiry (Tue 2026-12-22), historical previews still populate with calendarExpired = true.
		expiredDay := time.Date(2026, 12, 22, 12, 0, 0, 0, madrid)
		outExp := buildRailLineSchedule(context.Background(), reusOperator, mkOp(reusAgencyID, "L10"), "L10", "", expiredDay)
		if outExp == nil {
			t.Fatal("buildRailLineSchedule(expired) returned nil")
		}
		if outExp.Get("calendarExpired") != true {
			t.Fatalf("expired calendarExpired = %v, want true", outExp.Get("calendarExpired"))
		}
		expDays := outExp.Get("directions").([]any)[0].(*Obj).Get("days").(*Obj)
		if expDays.Get("weekday").(*Obj).Num("count") != 2 || expDays.Get("saturday").(*Obj).Num("count") != 1 || expDays.Get("sunday").(*Obj).Num("count") != 1 {
			t.Fatalf("expired counts = wk:%v sat:%v sun:%v, want 2/1/1",
				expDays.Get("weekday").(*Obj).Num("count"),
				expDays.Get("saturday").(*Obj).Num("count"),
				expDays.Get("sunday").(*Obj).Num("count"))
		}
	})

	t.Run("expiring in 1 day probes recent weekend within active window", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
		sharedRailTT.close()
		t.Cleanup(func() { sharedRailTT.close() })

		importTestTimetableInDir(t, tmpDir, reusAgencyID, mkFeed("20261218"))
		thu := time.Date(2026, 12, 17, 12, 0, 0, 0, madrid)
		out := buildRailLineSchedule(context.Background(), reusOperator, mkOp(reusAgencyID, "L10"), "L10", "", thu)
		if out == nil {
			t.Fatal("buildRailLineSchedule returned nil")
		}
		if out.Get("calendarExpired") != false {
			t.Fatalf("calendarExpired = %v, want false (1 day before expiry)", out.Get("calendarExpired"))
		}
		days := out.Get("directions").([]any)[0].(*Obj).Get("days").(*Obj)
		if days.Get("weekday").(*Obj).Num("count") != 2 || days.Get("saturday").(*Obj).Num("count") != 1 || days.Get("sunday").(*Obj).Num("count") != 1 {
			t.Fatalf("counts = wk:%v sat:%v sun:%v, want 2/1/1",
				days.Get("weekday").(*Obj).Num("count"),
				days.Get("saturday").(*Obj).Num("count"),
				days.Get("sunday").(*Obj).Num("count"))
		}
	})
}

func TestBuildRailLineScheduleMondayThursdayRoute(t *testing.T) {
	// Models atm_urban:MAC-MBRBT-RNF1 running only on Mondays and Thursdays.
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"ATM,ATM Urban,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"MAC-MBRBT-RNF1,ATM,MAC-MBRBT-RNF1,Maçanet Mon/Thu,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Stop 1,41.78,2.75,0,\n" +
			"S2,Stop 2,41.79,2.76,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"MAC-MBRBT-RNF1,SVC_MT,T1,Stop 2,0\n" +
			"MAC-MBRBT-RNF1,SVC_MT,T2,Stop 2,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:30:00,08:30:00,S1,1\n" +
			"T1,08:45:00,08:45:00,S2,2\n" +
			"T2,12:30:00,12:30:00,S1,1\n" +
			"T2,12:45:00,12:45:00,S2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_MT,1,0,0,1,0,0,0,20260101,20280101\n",
	}
	importTestTimetableInDir(t, tmpDir, atmUrbanAgencyID, feed)

	op := &rtCatalogOp{
		AgencyID: atmUrbanAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "MAC-MBRBT-RNF1", Name: "Maçanet Mon/Thu"}},
		Profiles: map[string]*rtLineProfile{
			"MAC-MBRBT-RNF1": {
				Code: "MAC-MBRBT-RNF1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Stop 2",
					Stops:       []rtLineStop{{ID: "S1", Name: "Stop 1"}, {ID: "S2", Name: "Stop 2"}},
				}},
			},
		},
	}

	// Queried on Thursday 2026-12-17 -> probes Thursday first and returns active departures.
	thu := time.Date(2026, 12, 17, 12, 0, 0, 0, madrid)
	out := buildRailLineSchedule(context.Background(), atmUrbanOperator, op, "MAC-MBRBT-RNF1", "", thu)
	if out == nil {
		t.Fatal("buildRailLineSchedule(thu) returned nil")
	}
	if out.Get("calendarExpired") != false {
		t.Fatalf("thu calendarExpired = %v, want false", out.Get("calendarExpired"))
	}
	days := out.Get("directions").([]any)[0].(*Obj).Get("days").(*Obj)
	if days.Get("weekday").(*Obj).Num("count") != 2 {
		t.Fatalf("thu weekday count = %v, want 2", days.Get("weekday").(*Obj).Num("count"))
	}
	if days.Get("saturday").(*Obj).Num("count") != 0 || days.Get("sunday").(*Obj).Num("count") != 0 {
		t.Fatalf("thu weekend counts = sat:%v sun:%v, want 0/0", days.Get("saturday").(*Obj).Num("count"), days.Get("sunday").(*Obj).Num("count"))
	}

	// Queried on Wednesday 2026-12-16 -> probes strictly across weekdays and finds Thursday without expired flag.
	wed := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	outWed := buildRailLineSchedule(context.Background(), atmUrbanOperator, op, "MAC-MBRBT-RNF1", "", wed)
	if outWed == nil {
		t.Fatal("buildRailLineSchedule(wed) returned nil")
	}
	if outWed.Get("calendarExpired") != false {
		t.Fatalf("wed calendarExpired = %v, want false", outWed.Get("calendarExpired"))
	}
	if got := outWed.Get("directions").([]any)[0].(*Obj).Get("days").(*Obj).Get("weekday").(*Obj).Num("count"); got != 2 {
		t.Fatalf("wed weekday count = %v, want 2", got)
	}
}

func TestBuildRailLineScheduleHolidayOnlyRouteActiveFeed(t *testing.T) {
	// Models tus_sabadell:F1..F6 on an active feed ending 2027-01-04:
	// F1 runs on Sundays and public holidays (past and future weekday calendar_dates exception_type=1),
	// and must return 0 weekday departures with calendarExpired=false.
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"TUS,TUS Sabadell,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R_F1,TUS,F1,Festius F1,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Can Rull,41.55,2.09,0,\n" +
			"S2,Centre,41.54,2.10,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"R_F1,SVC_HOL,T_H1,Centre,0\n" +
			"R_F1,SVC_HOL,T_H2,Centre,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_H1,08:00:00,08:00:00,S1,1\n" +
			"T_H1,08:20:00,08:20:00,S2,2\n" +
			"T_H2,09:00:00,09:00:00,S1,1\n" +
			"T_H2,09:20:00,09:20:00,S2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_HOL,0,0,0,0,0,0,1,20260101,20270104\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"SVC_HOL,20261012,1\n" + // Past Monday public holiday
			"SVC_HOL,20261208,1\n" + // Past Tuesday public holiday
			"SVC_HOL,20261225,1\n", // Future Friday public holiday (Christmas)
	}
	importTestTimetableInDir(t, tmpDir, tusSabadellAgencyID, feed)

	op := &rtCatalogOp{
		AgencyID: tusSabadellAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "F1", Name: "Festius F1"}},
		Profiles: map[string]*rtLineProfile{
			"F1": {
				Code: "F1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Centre",
					Stops:       []rtLineStop{{ID: "S1", Name: "Can Rull"}, {ID: "S2", Name: "Centre"}},
				}},
			},
		},
	}

	thu := time.Date(2026, 12, 17, 12, 0, 0, 0, madrid)
	out := buildRailLineSchedule(context.Background(), tusSabadellOperator, op, "F1", "", thu)
	if out == nil {
		t.Fatal("buildRailLineSchedule(F1) returned nil")
	}
	if out.Get("calendarExpired") != false {
		t.Fatalf("F1 calendarExpired = %v, want false", out.Get("calendarExpired"))
	}
	days := out.Get("directions").([]any)[0].(*Obj).Get("days").(*Obj)
	if days.Get("weekday").(*Obj).Num("count") != 0 {
		t.Fatalf("F1 weekday count = %v, want 0 (must not backfill from holiday calendar_dates)", days.Get("weekday").(*Obj).Num("count"))
	}
	if days.Get("saturday").(*Obj).Num("count") != 0 {
		t.Fatalf("F1 saturday count = %v, want 0", days.Get("saturday").(*Obj).Num("count"))
	}
	if days.Get("sunday").(*Obj).Num("count") != 2 {
		t.Fatalf("F1 sunday count = %v, want 2", days.Get("sunday").(*Obj).Num("count"))
	}
}

func TestBuildRailLineScheduleSaturdayOnlyRouteWithPastSundayHoliday(t *testing.T) {
	// Models atm_urban:VAL-L1diss and VAL-L2diss on an active feed ending 2028-01-01:
	// Saturday-only route with a past Sunday holiday exception_type=1 must return
	// 0 Sunday departures and calendarExpired=false.
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"ATM,ATM Urban,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"VAL-L1diss,ATM,VAL-L1diss,Valls L1 Dissabtes,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Estació,41.28,1.25,0,\n" +
			"S2,Hospital,41.29,1.26,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"VAL-L1diss,SVC_SAT,T_S1,Hospital,0\n" +
			"VAL-L1diss,SVC_SAT,T_S2,Hospital,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_S1,09:00:00,09:00:00,S1,1\n" +
			"T_S1,09:15:00,09:15:00,S2,2\n" +
			"T_S2,11:00:00,11:00:00,S1,1\n" +
			"T_S2,11:15:00,11:15:00,S2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_SAT,0,0,0,0,0,1,0,20260101,20280101\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"SVC_SAT,20261206,1\n", // Past Sunday public holiday
	}
	importTestTimetableInDir(t, tmpDir, atmUrbanAgencyID, feed)

	op := &rtCatalogOp{
		AgencyID: atmUrbanAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "VAL-L1diss", Name: "Valls L1 Dissabtes"}},
		Profiles: map[string]*rtLineProfile{
			"VAL-L1diss": {
				Code: "VAL-L1diss",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Hospital",
					Stops:       []rtLineStop{{ID: "S1", Name: "Estació"}, {ID: "S2", Name: "Hospital"}},
				}},
			},
		},
	}

	thu := time.Date(2026, 12, 17, 12, 0, 0, 0, madrid)
	out := buildRailLineSchedule(context.Background(), atmUrbanOperator, op, "VAL-L1diss", "", thu)
	if out == nil {
		t.Fatal("buildRailLineSchedule(VAL-L1diss) returned nil")
	}
	if out.Get("calendarExpired") != false {
		t.Fatalf("VAL-L1diss calendarExpired = %v, want false", out.Get("calendarExpired"))
	}
	days := out.Get("directions").([]any)[0].(*Obj).Get("days").(*Obj)
	if days.Get("weekday").(*Obj).Num("count") != 0 {
		t.Fatalf("VAL-L1diss weekday count = %v, want 0", days.Get("weekday").(*Obj).Num("count"))
	}
	if days.Get("saturday").(*Obj).Num("count") != 2 {
		t.Fatalf("VAL-L1diss saturday count = %v, want 2", days.Get("saturday").(*Obj).Num("count"))
	}
	if days.Get("sunday").(*Obj).Num("count") != 0 {
		t.Fatalf("VAL-L1diss sunday count = %v, want 0 (must not backfill from past Sunday holiday)", days.Get("sunday").(*Obj).Num("count"))
	}
}
