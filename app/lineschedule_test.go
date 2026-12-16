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
		Code:       "C-10",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.53, Lon: 2.44}}}},
	}
	recordDedicatedBus(idx, movAgencyID, "C-10", movC10)
	// Girona L1 in Girona
	girL1 := &rtLineProfile{
		Code:       "L1",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.98, Lon: 2.82}}}},
	}
	recordDedicatedBus(idx, gironaAgencyID, "L1", girL1)

	// gencat_bus C10 near Mataró -> duplicate!
	gcC10 := &rtLineProfile{
		Code:       "C10",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.52, Lon: 2.42}}}},
	}
	if !isGencatBusDuplicate("C10", gcC10, idx) {
		t.Fatal("expected gencat_bus:C10 near Mataró to be deduplicated against moventis:C-10")
	}

	// gencat_bus L1 in El Vendrell (135 km from Girona) -> NOT a duplicate!
	gcVendrellL1 := &rtLineProfile{
		Code:       "L1",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.22, Lon: 1.53}}}},
	}
	if isGencatBusDuplicate("L1", gcVendrellL1, idx) {
		t.Fatal("expected gencat_bus:L1 in El Vendrell NOT to be shadowed by girona:L1")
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

	// Integration test against GET /api/data-health.
	s := newNetworkVehiclesTestServer(t, nil)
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
