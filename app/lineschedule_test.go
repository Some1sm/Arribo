package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	idx := newDedicatedBusIndex()
	// Moventis C-10 in Mataró-Barcelona
	movC10 := &rtLineProfile{
		Code: "C-10",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{Lat: 41.5381, Lon: 2.4447},
			{Lat: 41.4820, Lon: 2.3180},
			{Lat: 41.3902, Lon: 2.1801},
		}}},
	}
	recordDedicatedBus(idx, movAgencyID, "C-10", movC10)
	// Girona L1 in Girona
	girL1 := &rtLineProfile{
		Code:       "L1",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{{Lat: 41.98, Lon: 2.82}, {Lat: 41.97, Lon: 2.81}}}},
	}
	recordDedicatedBus(idx, gironaAgencyID, "L1", girL1)
	// Reus Transport L11 and L33 in Reus (~6 km from Vila-seca)
	reusL11 := &rtLineProfile{
		Code: "L11",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{Lat: 41.1557, Lon: 1.1069},
			{Lat: 41.1490, Lon: 1.1120},
		}}},
	}
	reusL33 := &rtLineProfile{
		Code: "L33",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{Lat: 41.1560, Lon: 1.1080},
			{Lat: 41.1470, Lon: 1.1150},
		}}},
	}
	recordDedicatedBus(idx, reusAgencyID, "L11", reusL11)
	recordDedicatedBus(idx, reusAgencyID, "L33", reusL33)
	// Calafell atm_urban CAL-L1 and CAL-L2 (~4.5 km from El Vendrell)
	calL1 := &rtLineProfile{
		Code: "CAL-L1",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{Lat: 41.1900, Lon: 1.5680},
			{Lat: 41.1960, Lon: 1.5750},
		}}},
	}
	calL2 := &rtLineProfile{
		Code: "CAL-L2",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{Lat: 41.1910, Lon: 1.5690},
			{Lat: 41.1980, Lon: 1.5760},
		}}},
	}
	recordDedicatedBus(idx, atmUrbanAgencyID, "CAL-L1", calL1)
	recordDedicatedBus(idx, atmUrbanAgencyID, "CAL-L2", calL2)

	// gencat_bus C10 overlapping moventis:C-10 in Mataró-Barcelona -> duplicate!
	gcC10 := &rtLineProfile{
		Code: "0010",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{Lat: 41.5385, Lon: 2.4450},
			{Lat: 41.4830, Lon: 2.3190},
			{Lat: 41.3910, Lon: 2.1810},
		}}},
	}
	if !isGencatBusDuplicate("C10", "", gcC10, idx) {
		t.Fatal("expected gencat_bus C10 overlapping Mataró-Barcelona to be deduplicated against moventis:C-10")
	}

	// gencat_bus L11 and L33 in Vila-seca (~6 km from Reus) -> NOT duplicates!
	vilaSecaL11 := &rtLineProfile{
		Code: "0711",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{Lat: 41.1108, Lon: 1.1456},
			{Lat: 41.1060, Lon: 1.1520},
		}}},
	}
	vilaSecaL33 := &rtLineProfile{
		Code: "0733",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{Lat: 41.1112, Lon: 1.1460},
			{Lat: 41.1050, Lon: 1.1510},
		}}},
	}
	if isGencatBusDuplicate("L11", "", vilaSecaL11, idx) {
		t.Fatal("expected Vila-seca L11 NOT to be shadowed by Reus Transport L11")
	}
	if isGencatBusDuplicate("L33", "", vilaSecaL33, idx) {
		t.Fatal("expected Vila-seca L33 NOT to be shadowed by Reus Transport L33")
	}

	// gencat_bus L1 and L2 in El Vendrell -> NOT shadowed by Girona L1 or Calafell CAL-L1/CAL-L2!
	gcVendrellL1 := &rtLineProfile{
		Code: "0801",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{Lat: 41.2200, Lon: 1.5350},
			{Lat: 41.2160, Lon: 1.5400},
		}}},
	}
	gcVendrellL2 := &rtLineProfile{
		Code: "0802",
		Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{Lat: 41.2210, Lon: 1.5340},
			{Lat: 41.2170, Lon: 1.5410},
		}}},
	}
	if isGencatBusDuplicate("L1", "", gcVendrellL1, idx) {
		t.Fatal("expected El Vendrell L1 NOT to be shadowed by Girona L1 or Calafell CAL-L1")
	}
	if isGencatBusDuplicate("L2", "", gcVendrellL2, idx) {
		t.Fatal("expected El Vendrell L2 NOT to be shadowed by Calafell CAL-L2")
	}
}

func TestGencatBusMultiTokenLPrefixAndSubAgencyOverlap(t *testing.T) {
	idx := newDedicatedBusIndex()
	prof := func(code string, pts ...[2]float64) *rtLineProfile {
		stops := make([]*rtLineStop, len(pts))
		for i, p := range pts {
			stops[i] = &rtLineStop{Lat: p[0], Lon: p[1]}
		}
		return &rtLineProfile{Code: code, Directions: []rtLineDirection{{Stops: stops}}}
	}

	// Dedicated lines across Moventis SARFA, Moventis Lleida, Moventis Costa, and Sagalés.
	recordDedicatedBus(idx, movSarfaAgencyID, "1", prof("1",
		[2]float64{41.3940, 2.1830}, // Barcelona Nord
		[2]float64{41.7200, 2.9310}, // Lloret
		[2]float64{41.8490, 3.1280}, // Palamós
		[2]float64{41.9170, 3.1630}, // Palafrugell
	))
	recordDedicatedBus(idx, movLleidaAgencyID, "120", prof("120",
		[2]float64{41.6176, 0.6200}, // Lleida
		[2]float64{41.5640, 0.5250}, // Alcarràs
		[2]float64{41.5350, 0.5140}, // Torres de Segre
	))
	recordDedicatedBus(idx, movCostaAgencyID, "L1361", prof("L1361",
		[2]float64{41.6360, 2.7140}, // Santa Susanna
		[2]float64{41.6450, 2.7420}, // Malgrat
		[2]float64{41.6690, 2.7500}, // Palafolls
	))
	recordDedicatedBus(idx, movCostaAgencyID, "L1 LLO/BLA", prof("L1 LLO/BLA",
		[2]float64{41.6740, 2.7900}, // Blanes
		[2]float64{41.7000, 2.8460}, // Lloret de Mar
	))
	recordDedicatedBus(idx, sagalesAgencyID, "424", prof("424",
		[2]float64{41.6680, 2.2610}, // L'Ametlla del Vallès
		[2]float64{41.6850, 2.2860}, // La Garriga
	))
	recordDedicatedBus(idx, sagalesAgencyID, "591", prof("591",
		[2]float64{41.6400, 2.3590}, // Cardedeu Centre
		[2]float64{41.6460, 2.3650}, // Cardedeu Nord
	))

	// 1. Multi-token compound codes & L-prefix variants match dedicated lines.
	if !isGencatBusDuplicate("424 425", "Empresa Sagalés, SA", prof("L0427", [2]float64{41.6681, 2.2611}, [2]float64{41.6851, 2.2861}), idx) {
		t.Error("expected compound code '424 425' to match sagales:424")
	}
	if !isGencatBusDuplicate("591 BUC", "Empresa Sagalés, SA", prof("L1213", [2]float64{41.6401, 2.3591}, [2]float64{41.6461, 2.3651}), idx) {
		t.Error("expected compound code '591 BUC' to match sagales:591")
	}
	if !isGencatBusDuplicate("1361", "Circuitos Ruri SLU", prof("L0684", [2]float64{41.6361, 2.7141}, [2]float64{41.6451, 2.7421}), idx) {
		t.Error("expected L-prefix variant '1361' to match moventis_costa:L1361")
	}

	// 2. Sub-agency stop-overlap suppresses raw L#### duplicates across SARFA, Lleida, and Costa.
	if !isGencatBusDuplicate("L0134", "SARFA SL", prof("L0134",
		[2]float64{41.3941, 2.1831},
		[2]float64{41.7201, 2.9311},
		[2]float64{41.8491, 3.1281},
		[2]float64{41.9171, 3.1631},
	), idx) {
		t.Error("expected SARFA SL L0134 to be suppressed against moventis_sarfa:1")
	}
	if !isGencatBusDuplicate("L0755", "Marfina Bus, SA", prof("L0755",
		[2]float64{41.5641, 0.5251},
		[2]float64{41.5351, 0.5141},
	), idx) {
		t.Error("expected Marfina Bus, SA 2-stop L0755 to be suppressed against moventis_lleida:120")
	}
	if !isGencatBusDuplicate("L0168", "Circuitos Ruri SLU", prof("L0168",
		[2]float64{41.6741, 2.7901},
		[2]float64{41.7001, 2.8461},
	), idx) {
		t.Error("expected Circuitos Ruri SLU 2-stop L0168 to be suppressed against moventis_costa:L1 LLO/BLA")
	}

	// 3. Uncovered SARFA SL route (L1148 Palafrugell - Tamariu) sharing only Palafrugell hub must NOT be suppressed,
	// even if the shared hub appears in both directions.
	tamariuBothDirs := &rtLineProfile{
		Code: "L1148",
		Directions: []rtLineDirection{
			{Stops: []*rtLineStop{{Lat: 41.9170, Lon: 3.1630}, {Lat: 41.9220, Lon: 3.1850}, {Lat: 41.9190, Lon: 3.2070}}},
			{Stops: []*rtLineStop{{Lat: 41.9190, Lon: 3.2070}, {Lat: 41.9220, Lon: 3.1850}, {Lat: 41.9171, Lon: 3.1631}}},
		},
	}
	if isGencatBusDuplicate("L1148", "SARFA SL", tamariuBothDirs, idx) {
		t.Error("expected uncovered SARFA SL L1148 sharing only 1 hub stop (in both dirs) NOT to be suppressed")
	}

	// 4. Uncovered Marfina Bus, SA route in Vallès (L0151) far from Lleida must NOT be suppressed.
	if isGencatBusDuplicate("L0151", "Marfina Bus, SA", prof("L0151",
		[2]float64{41.5000, 2.0920},
		[2]float64{41.4910, 2.1410},
	), idx) {
		t.Error("expected Marfina Bus, SA L0151 outside Lleida NOT to be suppressed")
	}

	// 5. Unrelated operator (TEISA) sharing stops with SARFA SL must NOT be suppressed when codes differ.
	if isGencatBusDuplicate("L9001", "TEISA", prof("L9001",
		[2]float64{41.3941, 2.1831},
		[2]float64{41.7201, 2.9311},
		[2]float64{41.8491, 3.1281},
	), idx) {
		t.Error("expected unrelated operator TEISA NOT to be suppressed against moventis_sarfa")
	}
}

func TestFindGencatBusScheduleMatchSpatialDisambiguation(t *testing.T) {
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		Lines: []rtRoute{
			{Code: "0101", DisplayCode: "e1", Name: "Sabadell - Barcelona"},
			{Code: "0102", DisplayCode: "e1", Name: "Tarragona - El Vendrell"},
		},
		Profiles: map[string]*rtLineProfile{
			"0101": {Code: "0101", Directions: []rtLineDirection{{Stops: []*rtLineStop{{Lat: 41.546, Lon: 2.108}, {Lat: 41.422, Lon: 2.187}}}}},
			"0102": {Code: "0102", Directions: []rtLineDirection{{Stops: []*rtLineStop{{Lat: 41.119, Lon: 1.245}, {Lat: 41.220, Lon: 1.535}}}}},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(gencatBusAgencyID) })

	srcSab := &rtLineProfile{Directions: []rtLineDirection{{Stops: []*rtLineStop{{Lat: 41.544, Lon: 2.109}, {Lat: 41.425, Lon: 2.185}}}}}
	gotCode, gotProf, ok := findGencatBusScheduleMatch(movVallesAgencyID, "e1", srcSab)
	if !ok || gotCode != "0101" || gotProf == nil {
		t.Fatalf("findGencatBusScheduleMatch(e1, Sabadell) = (%q, %v, %v), want (0101, non-nil, true)", gotCode, gotProf, ok)
	}

	srcTar := &rtLineProfile{Directions: []rtLineDirection{{Stops: []*rtLineStop{{Lat: 41.120, Lon: 1.250}, {Lat: 41.218, Lon: 1.530}}}}}
	gotCode, gotProf, ok = findGencatBusScheduleMatch("", "e1", srcTar)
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

	batch, err := tt.loadStopScheduleBatch(ctx, "L1", "ST1", 0)
	if err != nil {
		t.Fatalf("loadStopScheduleBatch: %v", err)
	}

	// Case 1: Gap on Wednesday 2026-12-23, but future Wednesday 2026-12-30 exists -> calendarExpired = false.
	gapWed := time.Date(2026, 12, 23, 12, 0, 0, 0, madrid)
	_, gapStatus := classifyGtfsFeedHorizon(batch.horizonEnd, gapWed, gtfsExpiringSoonDays)
	secs, expired := batch.daySecsForHorizon(gapWed, gapStatus == "expired")
	if len(secs) != 2 {
		t.Fatalf("gapWed len(secs) = %d, want 2", len(secs))
	}
	if expired {
		t.Fatalf("gapWed calendarExpired = true, want false (future active date 20261230 exists)")
	}

	// Case 2: Expired after 2026-12-31 (Wednesday 2027-01-06) -> falls back to 2026-12-30 with calendarExpired = true.
	expWed := time.Date(2027, 1, 6, 12, 0, 0, 0, madrid)
	_, expStatus := classifyGtfsFeedHorizon(batch.horizonEnd, expWed, gtfsExpiringSoonDays)
	secs, expired = batch.daySecsForHorizon(expWed, expStatus == "expired")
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
					Stops: []*rtLineStop{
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
	deps, calExpired, err := tt.departuresWithStatus(ctx, "L1", "ST1", 0, now)
	if err != nil {
		t.Fatalf("departuresWithStatus: %v", err)
	}
	if !calExpired {
		t.Fatalf("calendarExpired = false, want true on expired calendar_dates-only feed")
	}
	if len(deps) != 2 {
		t.Fatalf("len(deps) = %d, want 2", len(deps))
	}
	wantFirst := time.Date(2027, 1, 1, 8, 30, 0, 0, madrid).Unix()
	wantSecond := time.Date(2027, 1, 1, 9, 0, 0, 0, madrid).Unix()
	if deps[0].DepartUnix != wantFirst || deps[1].DepartUnix != wantSecond {
		t.Fatalf("DepartUnix = [%d, %d], want [%d, %d] (anchored to 2027-01-01)", deps[0].DepartUnix, deps[1].DepartUnix, wantFirst, wantSecond)
	}

	// Active feed on a regular weekday before the holiday-only service date must not substitute the holiday service.
	activeFri := time.Date(2026, 12, 18, 8, 15, 0, 0, madrid) // Friday 2026-12-18 (regular weekday, feed active through 2026-12-25)
	activeDeps, activeExp, err := tt.departuresWithStatus(ctx, "L1", "ST1", 0, activeFri)
	if err != nil {
		t.Fatalf("departuresWithStatus active weekday: %v", err)
	}
	if len(activeDeps) != 0 || activeExp {
		t.Fatalf("active regular weekday = (%d deps, expired=%v), want (0, false)", len(activeDeps), activeExp)
	}
}

func TestGTFSFeedHealthAndDataHealthEndpoint(t *testing.T) {
	if got := len(allGTFSFeedOperators()); got != 20 {
		t.Fatalf("len(allGTFSFeedOperators()) = %d, want 20", got)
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
	list := gtfsFeedHealthListFrom(context.Background(), &sharedRailTT, refNow)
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
			Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "S1", Lat: lat, Lon: lon}}}},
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
		gotCode, gotProf, ok := findGencatBusScheduleMatch(movAgencyID, tc.movCode, srcProf)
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

// countingConnector wraps a database/sql/driver.Driver to count SQLite queries
// executed through QueryContext / Prepare in tests without modifying production code.
type countingConnector struct {
	drv   driver.Driver
	dsn   string
	count *atomic.Int64
}

func (c *countingConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &countingConn{Conn: conn, count: c.count}, nil
}

func (c *countingConnector) Driver() driver.Driver { return c.drv }

type countingConn struct {
	driver.Conn
	count *atomic.Int64
}

func (c *countingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.count.Add(1)
	if qc, ok := c.Conn.(driver.QueryerContext); ok {
		return qc.QueryContext(ctx, query, args)
	}
	stmt, err := c.Conn.Prepare(query)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	vals := make([]driver.Value, len(args))
	for i, a := range args {
		vals[i] = a.Value
	}
	//nolint:staticcheck // fallback only when driver lacks QueryerContext
	return stmt.Query(vals)
}

func wrapCountingTimetable(t testing.TB, dbPath string) (*rtTimetable, *atomic.Int64) {
	t.Helper()
	base, err := openRtTimetable(dbPath)
	if err != nil || base == nil {
		t.Fatalf("openRtTimetable(%s): %v", dbPath, err)
	}
	drv := base.db.Driver()
	_ = base.db.Close()

	var count atomic.Int64
	dsn := "file:" + dbPath + "?mode=ro&immutable=1&_pragma=cache_size(-2000)"
	db := sql.OpenDB(&countingConnector{drv: drv, dsn: dsn, count: &count})
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return &rtTimetable{db: db, cache: map[string]int64{}}, &count
}

func registerTestSharedTimetable(t testing.TB, agencyID, dbPath string, tt *rtTimetable) {
	t.Helper()
	fi, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("stat %s: %v", dbPath, err)
	}
	sharedRailTT.mu.Lock()
	if sharedRailTT.open == nil {
		sharedRailTT.open = map[string]*rtTimetable{}
		sharedRailTT.mod = map[string]time.Time{}
	}
	sharedRailTT.open[agencyID] = tt
	sharedRailTT.mod[agencyID] = fi.ModTime()
	sharedRailTT.mu.Unlock()
	t.Cleanup(func() {
		sharedRailTT.mu.Lock()
		delete(sharedRailTT.open, agencyID)
		delete(sharedRailTT.mod, agencyID)
		sharedRailTT.mu.Unlock()
	})
}

func TestStopScheduleBatchParityWithDayScheduleSecs(t *testing.T) {
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"A1,Test,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R_ACT,A1,L1,Active Line,3\n" +
			"R_CD,A1,L2,CalDates Line,3\n" +
			"R_WKND,A1,L3,Weekend Line,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"P1,Parent Hub,41.50,2.10,1,\n" +
			"ST_B1,Platform 1,41.50,2.10,0,P1\n" +
			"ST_B2,Platform 2,41.50,2.10,0,P1\n" +
			"ST_END,Terminus,41.52,2.12,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			// L1: active calendar (Mon-Fri + Sat) + cancelled on 20261216 + added on 20261220
			"R_ACT,SVC_WD,T_A1,Terminus,0\n" +
			"R_ACT,SVC_WD,T_A2,Terminus,0\n" +
			"R_ACT,SVC_SAT,T_A3,Terminus,0\n" +
			"R_ACT,SVC_EXTRA,T_A4,Terminus,0\n" +
			// L2: calendar_dates-only with future & past Wednesdays plus a cancelled date
			"R_CD,SVC_CD,T_C1,Terminus,0\n" +
			"R_CD,SVC_CD,T_C2,Terminus,0\n" +
			// L3: weekend-only line
			"R_WKND,SVC_SAT,T_W1,Terminus,0\n" +
			"R_WKND,SVC_SUN,T_W2,Terminus,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_A1,07:00:00,07:00:00,ST_B1,1\n" +
			"T_A1,07:15:00,07:15:00,ST_END,2\n" +
			"T_A2,08:30:00,08:30:00,ST_B1,1\n" +
			"T_A2,08:45:00,08:45:00,ST_END,2\n" +
			"T_A3,09:00:00,09:00:00,ST_B1,1\n" +
			"T_A3,09:15:00,09:15:00,ST_END,2\n" +
			"T_A4,07:00:00,07:00:00,ST_B1,1\n" + // duplicate time with T_A1 when both active
			"T_A4,07:15:00,07:15:00,ST_END,2\n" +
			"T_C1,10:00:00,10:00:00,ST_B1,1\n" +
			"T_C1,10:15:00,10:15:00,ST_END,2\n" +
			"T_C2,11:00:00,11:00:00,ST_B1,1\n" +
			"T_C2,11:15:00,11:15:00,ST_END,2\n" +
			"T_W1,12:00:00,12:00:00,ST_B1,1\n" +
			"T_W1,12:15:00,12:15:00,ST_END,2\n" +
			"T_W2,13:00:00,13:00:00,ST_B1,1\n" +
			"T_W2,13:15:00,13:15:00,ST_END,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_WD,1,1,1,1,1,0,0,20260101,20261231\n" +
			"SVC_SAT,0,0,0,0,0,1,0,20260101,20261231\n" +
			"SVC_SUN,0,0,0,0,0,0,1,20260101,20261231\n" +
			"SVC_CD,0,0,0,0,0,0,0,20260101,20261231\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"SVC_WD,20261216,2\n" + // cancel SVC_WD on Wed 2026-12-16
			"SVC_EXTRA,20261217,1\n" + // add SVC_EXTRA on Thu 2026-12-17
			"SVC_EXTRA,20261220,1\n" + // add SVC_EXTRA on Sun 2026-12-20
			"SVC_CD,20261216,1\n" + // past Wed
			"SVC_CD,20261223,1\n" + // cancelled Wed (both 1 and 2 -> must be excluded!)
			"SVC_CD,20261223,2\n" +
			"SVC_CD,20261230,1\n", // future Wed
	}

	tt, dbPath := importTestTimetable(t, "parity_test", feed)
	ctx := context.Background()

	// Also construct a legacy DB handle without trips.max_stop_sequence to verify fallback parity.
	legacyPath := filepath.Join(t.TempDir(), "legacy.db")
	rawBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read db: %v", err)
	}
	if err := os.WriteFile(legacyPath, rawBytes, 0o600); err != nil {
		t.Fatalf("write legacy db: %v", err)
	}
	rwDB, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatalf("open legacy rw: %v", err)
	}
	if _, err := rwDB.Exec(`ALTER TABLE trips DROP COLUMN max_stop_sequence`); err != nil {
		rwDB.Close()
		t.Fatalf("drop max_stop_sequence: %v", err)
	}
	rwDB.Close()
	ttLegacy, err := openRtTimetable(legacyPath)
	if err != nil || ttLegacy == nil {
		t.Fatalf("openRtTimetable(legacy): %v", err)
	}
	t.Cleanup(func() { _ = ttLegacy.db.Close() })
	if ttLegacy.hasMaxStopSeq(ctx) {
		t.Fatal("expected legacy DB to have hasMaxStopSeq=false")
	}

	cases := []struct {
		name      string
		code      string
		stopID    string
		dir       int
		day       time.Time
		wantCount int
		wantExp   bool
	}{
		{"active weekday Thu with duplicate time", "L1", "ST_B1", 0, time.Date(2026, 12, 17, 12, 0, 0, 0, madrid), 2, false},
		{"active weekday cancelled Wed stays empty on active feed", "L1", "ST_B1", 0, time.Date(2026, 12, 16, 12, 0, 0, 0, madrid), 0, false},
		{"active Sunday via exception_type=1", "L1", "ST_B1", 0, time.Date(2026, 12, 20, 12, 0, 0, 0, madrid), 1, false},
		{"expired standard calendar", "L1", "ST_B1", 0, time.Date(2027, 1, 7, 12, 0, 0, 0, madrid), 2, true},
		{"parent-station sibling ST_B2", "L1", "ST_B2", 0, time.Date(2026, 12, 17, 12, 0, 0, 0, madrid), 2, false},
		{"parent station P1", "L1", "P1", 0, time.Date(2026, 12, 17, 12, 0, 0, 0, madrid), 2, false},
		{"terminal stop excluded", "L1", "ST_END", 0, time.Date(2026, 12, 17, 12, 0, 0, 0, madrid), 0, false},
		{"cal_dates cancelled Wed uses future Wed 20261230", "L2", "ST_B1", 0, time.Date(2026, 12, 23, 12, 0, 0, 0, madrid), 2, false},
		{"cal_dates past-only Wed sets expired", "L2", "ST_B1", 0, time.Date(2027, 1, 6, 12, 0, 0, 0, madrid), 2, true},
		{"weekend-only Wed empty", "L3", "ST_B1", 0, time.Date(2026, 12, 16, 12, 0, 0, 0, madrid), 0, false},
		{"weekend-only Sat populated", "L3", "ST_B1", 0, time.Date(2026, 12, 19, 12, 0, 0, 0, madrid), 1, false},
		{"weekend-only Sun populated", "L3", "ST_B1", 0, time.Date(2026, 12, 20, 12, 0, 0, 0, madrid), 1, false},
	}

	for _, handle := range []struct {
		label string
		tt    *rtTimetable
	}{
		{"max_stop_sequence", tt},
		{"legacy_exists", ttLegacy},
	} {
		t.Run(handle.label, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					batch, err := handle.tt.loadStopScheduleBatch(ctx, tc.code, tc.stopID, tc.dir)
					if err != nil {
						t.Fatalf("loadStopScheduleBatch: %v", err)
					}
					_, status := classifyGtfsFeedHorizon(batch.horizonEnd, tc.day, gtfsExpiringSoonDays)
					gotSecs, gotExp := batch.daySecsForHorizon(tc.day, status == "expired")
					if len(gotSecs) != tc.wantCount || gotExp != tc.wantExp {
						t.Fatalf("got=(len %d, exp=%v), want=(len %d, exp=%v)", len(gotSecs), gotExp, tc.wantCount, tc.wantExp)
					}
				})
			}
		})
	}
}

func TestBuildRailLineScheduleMidpointReuseAndWeekdayPriority(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	// 4 stops so midpoint (index 2 = S3) is probed when S1 has < 3 weekday trips.
	// S1 has 1 Tue trip + 1 Sat trip (10:00); S3 has 3 Tue trips + 2 Sat trips (11:00, 11:30) + 1 Sun trip (12:00).
	// Also S3 has 4 Thu trips, verifying Wed, Mon, Tue, Thu, Fri priority picks Tue (3 trips) over Thu (4 trips).
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"RUB_,Rubíbus,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"RUB_1,RUB_,1,Branch - Centre,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Branch Start,41.49,2.03,0,\n" +
			"S2,Stop 2,41.492,2.032,0,\n" +
			"S3,Midpoint Hub,41.495,2.035,0,\n" +
			"S4,Terminus,41.499,2.039,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"RUB_1,SVC_TUE,T_FULL1,Terminus,0\n" +
			"RUB_1,SVC_TUE,T_MID2,Terminus,0\n" +
			"RUB_1,SVC_TUE,T_MID3,Terminus,0\n" +
			"RUB_1,SVC_THU,T_THU1,Terminus,0\n" +
			"RUB_1,SVC_THU,T_THU2,Terminus,0\n" +
			"RUB_1,SVC_THU,T_THU3,Terminus,0\n" +
			"RUB_1,SVC_THU,T_THU4,Terminus,0\n" +
			"RUB_1,SVC_SAT,T_SAT1,Terminus,0\n" +
			"RUB_1,SVC_SAT,T_SAT2,Terminus,0\n" +
			"RUB_1,SVC_SUN,T_SUN1,Terminus,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_FULL1,07:00:00,07:00:00,S1,1\n" +
			"T_FULL1,07:05:00,07:05:00,S2,2\n" +
			"T_FULL1,07:10:00,07:10:00,S3,3\n" +
			"T_FULL1,07:20:00,07:20:00,S4,4\n" +
			"T_MID2,08:10:00,08:10:00,S3,1\n" +
			"T_MID2,08:20:00,08:20:00,S4,2\n" +
			"T_MID3,09:10:00,09:10:00,S3,1\n" +
			"T_MID3,09:20:00,09:20:00,S4,2\n" +
			"T_THU1,06:10:00,06:10:00,S3,1\n" +
			"T_THU1,06:20:00,06:20:00,S4,2\n" +
			"T_THU2,06:20:00,06:20:00,S3,1\n" +
			"T_THU2,06:30:00,06:30:00,S4,2\n" +
			"T_THU3,06:30:00,06:30:00,S3,1\n" +
			"T_THU3,06:40:00,06:40:00,S4,2\n" +
			"T_THU4,06:40:00,06:40:00,S3,1\n" +
			"T_THU4,06:50:00,06:50:00,S4,2\n" +
			"T_SAT1,10:00:00,10:00:00,S1,1\n" +
			"T_SAT1,11:00:00,11:00:00,S3,2\n" +
			"T_SAT1,11:10:00,11:10:00,S4,3\n" +
			"T_SAT2,11:30:00,11:30:00,S3,1\n" +
			"T_SAT2,11:40:00,11:40:00,S4,2\n" +
			"T_SUN1,12:00:00,12:00:00,S3,1\n" +
			"T_SUN1,12:10:00,12:10:00,S4,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_TUE,0,1,0,0,0,0,0,20260101,20261231\n" +
			"SVC_THU,0,0,0,1,0,0,0,20260101,20261231\n" +
			"SVC_SAT,0,0,0,0,0,1,0,20260101,20261231\n" +
			"SVC_SUN,0,0,0,0,0,0,1,20260101,20261231\n",
	}
	_, dbPath := importTestTimetableInDir(t, tmpDir, rubibusAgencyID, feed)
	tt, qCount := wrapCountingTimetable(t, dbPath)
	_ = tt.hasMaxStopSeq(context.Background()) // warm PRAGMA cache
	_ = tt.feedHorizon(context.Background())   // warm horizon cache
	qCount.Store(0)
	registerTestSharedTimetable(t, rubibusAgencyID, dbPath, tt)

	op := &rtCatalogOp{
		AgencyID: rubibusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "1", Name: "Branch - Centre"}},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Code: "1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Terminus",
					Stops: []*rtLineStop{
						{ID: "S1", Name: "Branch Start"},
						{ID: "S2", Name: "Stop 2"},
						{ID: "S3", Name: "Midpoint Hub"},
						{ID: "S4", Name: "Terminus"},
					},
				}},
			},
		},
	}

	wed := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	out := buildRailLineSchedule(context.Background(), rubibusOperator, op, "1", "", wed)
	if out == nil {
		t.Fatal("buildRailLineSchedule returned nil")
	}
	d0 := out.Get("directions").([]any)[0].(*Obj)
	if gotStop := d0.Get("selectedStop").(*Obj).Str("id"); gotStop != "S3" {
		t.Fatalf("selectedStop = %q, want S3 (midpoint fallback)", gotStop)
	}
	days := d0.Get("days").(*Obj)
	// Chronological weekday probing from Wed 2026-12-16 -> picks Thursday (4 trips: 06:10..06:40) before Tuesday.
	if wk := days.Get("weekday").(*Obj); wk.Num("count") != 4 || wk.Str("first") != "06:10" {
		t.Fatalf("weekday = %v, want 4 trips starting 06:10 (chronological Thursday priority)", wk)
	}
	// Saturday & Sunday must come from reused midpoint batch (S3), not S1.
	if sat := days.Get("saturday").(*Obj); sat.Num("count") != 2 || sat.Str("first") != "11:00" {
		t.Fatalf("saturday = %v, want 2 trips starting 11:00 from S3", sat)
	}
	if sun := days.Get("sunday").(*Obj); sun.Num("count") != 1 || sun.Str("first") != "12:00" {
		t.Fatalf("sunday = %v, want 1 trip starting 12:00 from S3", sun)
	}
	// 1 direction with midpoint fallback = at most 6 queries (3 for S1 + 3 for S3, 0 extra for Sat/Sun).
	if got := qCount.Load(); got > 6 {
		t.Fatalf("query count = %d, want <= 6", got)
	}
}

func TestBuildRailLineScheduleQueryBudget2DirWeekendOnly(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	// 2-direction weekend-only line with 4 stops per direction (triggers midpoint retry on both directions).
	// Previously this issued up to 76 sequential SQLite queries.
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"RUB_,Rubíbus,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"RUB_W,RUB_,W1,Weekend Express,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"A1,Stop A1,41.49,2.03,0,\n" +
			"A2,Stop A2,41.491,2.031,0,\n" +
			"A3,Stop A3,41.492,2.032,0,\n" +
			"A4,Stop A4,41.493,2.033,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"RUB_W,SVC_SAT,T0_SAT,Stop A4,0\n" +
			"RUB_W,SVC_SUN,T0_SUN,Stop A4,0\n" +
			"RUB_W,SVC_SAT,T1_SAT,Stop A1,1\n" +
			"RUB_W,SVC_SUN,T1_SUN,Stop A1,1\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T0_SAT,09:00:00,09:00:00,A1,1\n" +
			"T0_SAT,09:05:00,09:05:00,A2,2\n" +
			"T0_SAT,09:10:00,09:10:00,A3,3\n" +
			"T0_SAT,09:15:00,09:15:00,A4,4\n" +
			"T0_SUN,10:00:00,10:00:00,A1,1\n" +
			"T0_SUN,10:05:00,10:05:00,A2,2\n" +
			"T0_SUN,10:10:00,10:10:00,A3,3\n" +
			"T0_SUN,10:15:00,10:15:00,A4,4\n" +
			"T1_SAT,09:30:00,09:30:00,A4,1\n" +
			"T1_SAT,09:35:00,09:35:00,A3,2\n" +
			"T1_SAT,09:40:00,09:40:00,A2,3\n" +
			"T1_SAT,09:45:00,09:45:00,A1,4\n" +
			"T1_SUN,10:30:00,10:30:00,A4,1\n" +
			"T1_SUN,10:35:00,10:35:00,A3,2\n" +
			"T1_SUN,10:40:00,10:40:00,A2,3\n" +
			"T1_SUN,10:45:00,10:45:00,A1,4\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_SAT,0,0,0,0,0,1,0,20260101,20261231\n" +
			"SVC_SUN,0,0,0,0,0,0,1,20260101,20261231\n",
	}
	_, dbPath := importTestTimetableInDir(t, tmpDir, rubibusAgencyID, feed)
	tt, qCount := wrapCountingTimetable(t, dbPath)
	_ = tt.hasMaxStopSeq(context.Background())
	_ = tt.feedHorizon(context.Background())
	qCount.Store(0)
	registerTestSharedTimetable(t, rubibusAgencyID, dbPath, tt)

	op := &rtCatalogOp{
		AgencyID: rubibusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "W1", Name: "Weekend Express"}},
		Profiles: map[string]*rtLineProfile{
			"W1": {
				Code: "W1",
				Directions: []rtLineDirection{
					{
						DirectionID: 0,
						Headsign:    "Stop A4",
						Stops:       []*rtLineStop{{ID: "A1"}, {ID: "A2"}, {ID: "A3"}, {ID: "A4"}},
					},
					{
						DirectionID: 1,
						Headsign:    "Stop A1",
						Stops:       []*rtLineStop{{ID: "A4"}, {ID: "A3"}, {ID: "A2"}, {ID: "A1"}},
					},
				},
			},
		},
	}

	wed := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	out := buildRailLineSchedule(context.Background(), rubibusOperator, op, "W1", "", wed)
	if out == nil {
		t.Fatal("buildRailLineSchedule returned nil")
	}
	dirs := out.Get("directions").([]any)
	if len(dirs) != 2 {
		t.Fatalf("len(directions) = %d, want 2", len(dirs))
	}
	for i, raw := range dirs {
		days := raw.(*Obj).Get("days").(*Obj)
		if days.Get("weekday").(*Obj).Num("count") != 0 {
			t.Errorf("dir %d weekday count != 0", i)
		}
		if days.Get("saturday").(*Obj).Num("count") != 1 || days.Get("sunday").(*Obj).Num("count") != 1 {
			t.Errorf("dir %d weekend counts = sat:%v sun:%v, want 1/1", i, days.Get("saturday").(*Obj).Num("count"), days.Get("sunday").(*Obj).Num("count"))
		}
	}
	if got := qCount.Load(); got > 12 {
		t.Fatalf("2-dir weekend-only query count = %d, want <= 12 (bounded budget)", got)
	}

	// Empty-stop short-circuit: querying a stop with 0 departures must run exactly 1 query (skipping calendar tables).
	qCount.Store(0)
	emptyBatch, err := tt.loadStopScheduleBatch(context.Background(), "W1", "NON_EXISTENT_STOP", 0)
	if err != nil {
		t.Fatalf("loadStopScheduleBatch(empty): %v", err)
	}
	if secs, exp := emptyBatch.daySecsForHorizon(wed, false); len(secs) != 0 || exp {
		t.Fatalf("empty batch daySecsForHorizon = (%v, %v), want (nil, false)", secs, exp)
	}
	if got := qCount.Load(); got != 1 {
		t.Fatalf("empty stop query count = %d, want 1", got)
	}
}

func TestLoadStopScheduleBatchServiceIDChunking(t *testing.T) {
	const totalServices = scheduleServiceChunkSize + 25
	var tripsBuf, stBuf, calBuf, cdBuf strings.Builder
	tripsBuf.WriteString("route_id,service_id,trip_id,trip_headsign,direction_id\n")
	stBuf.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	calBuf.WriteString("service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n")
	cdBuf.WriteString("service_id,date,exception_type\n")

	for i := 0; i < totalServices; i++ {
		svc := fmt.Sprintf("SVC_%04d", i)
		trip := fmt.Sprintf("T_%04d", i)
		tripsBuf.WriteString(fmt.Sprintf("R1,%s,%s,End,0\n", svc, trip))
		hh := 6 + (i / 60)
		mm := i % 60
		stBuf.WriteString(fmt.Sprintf("%s,%02d:%02d:00,%02d:%02d:00,S1,1\n", trip, hh, mm, hh, mm))
		stBuf.WriteString(fmt.Sprintf("%s,%02d:%02d:30,%02d:%02d:30,S2,2\n", trip, hh, mm, hh, mm))
		if i == totalServices-5 {
			calBuf.WriteString(fmt.Sprintf("%s,0,0,1,0,0,0,0,20260101,20261231\n", svc))
		} else {
			calBuf.WriteString(fmt.Sprintf("%s,0,0,0,0,0,0,0,20260101,20261231\n", svc))
		}
		if i == totalServices-1 {
			cdBuf.WriteString(fmt.Sprintf("%s,20261219,1\n", svc)) // Saturday
		}
	}

	feed := map[string]string{
		"agency.txt":         "agency_id,agency_name,agency_url,agency_timezone\nA1,Test,http://example.com,Europe/Madrid\n",
		"routes.txt":         "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A1,L1,Chunk Line,3\n",
		"stops.txt":          "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nS1,Start,41.5,2.1,0,\nS2,End,41.51,2.11,0,\n",
		"trips.txt":          tripsBuf.String(),
		"stop_times.txt":     stBuf.String(),
		"calendar.txt":       calBuf.String(),
		"calendar_dates.txt": cdBuf.String(),
	}
	tt, _ := importTestTimetable(t, "chunk_test", feed)
	ctx := context.Background()

	batch, err := tt.loadStopScheduleBatch(ctx, "L1", "S1", 0)
	if err != nil {
		t.Fatalf("loadStopScheduleBatch: %v", err)
	}
	wed := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	sat := time.Date(2026, 12, 19, 12, 0, 0, 0, madrid)

	wedSecs, wedExp := batch.daySecsForHorizon(wed, false)
	wantWedSec := (6+(totalServices-5)/60)*3600 + ((totalServices-5)%60)*60
	if !slices.Equal(wedSecs, []int{wantWedSec}) || wedExp {
		t.Fatalf("chunked wed = (%v, %v), want ([%d], false)", wedSecs, wedExp, wantWedSec)
	}

	satSecs, satExp := batch.daySecsForHorizon(sat, false)
	wantSatSec := (6+(totalServices-1)/60)*3600 + ((totalServices-1)%60)*60
	if !slices.Equal(satSecs, []int{wantSatSec}) || satExp {
		t.Fatalf("chunked sat = (%v, %v), want ([%d], false)", satSecs, satExp, wantSatSec)
	}
}

func buildBench120kTimetable(b *testing.B) (*rtTimetable, string, *rtCatalogOp) {
	b.Helper()
	dir := b.TempDir()
	dbPath := filepath.Join(dir, rubibusAgencyID+".db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		b.Fatalf("open bench db: %v", err)
	}
	if _, err := db.Exec(gtfsSchema); err != nil {
		db.Close()
		b.Fatalf("schema: %v", err)
	}
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		b.Fatalf("begin: %v", err)
	}
	// 60 routes, 2 directions, 50 trips/dir, 20 stops/trip = 120,000 stop_times.
	// Route R0 is weekend-only (triggers worst-case 2-dir midpoint retry).
	// Route R1 is active weekday + weekend.
	stmtRoute, _ := tx.Prepare(`INSERT INTO routes VALUES ('bench', ?, 'A1', ?, ?, 3, '', '')`)
	stmtStop, _ := tx.Prepare(`INSERT INTO stops VALUES ('bench', ?, ?, 41.5, 2.1, 0, '', '', '', NULL)`)
	stmtTrip, _ := tx.Prepare(`INSERT INTO trips VALUES ('bench', ?, ?, ?, 'Head', ?, '', 20, 20, NULL)`)
	stmtST, _ := tx.Prepare(`INSERT INTO stop_times VALUES ('bench', ?, ?, ?, ?, ?)`)
	stmtCal, _ := tx.Prepare(`INSERT INTO calendar VALUES ('bench', ?, ?, ?, ?, ?, ?, ?, ?, '20260101', '20261231')`)

	for s := 1; s <= 20; s++ {
		_, _ = stmtStop.Exec(fmt.Sprintf("S%02d", s), fmt.Sprintf("Stop %d", s))
	}
	_, _ = stmtCal.Exec("SVC_WD", 1, 1, 1, 1, 1, 0, 0)
	_, _ = stmtCal.Exec("SVC_SAT", 0, 0, 0, 0, 0, 1, 0)
	_, _ = stmtCal.Exec("SVC_SUN", 0, 0, 0, 0, 0, 0, 1)

	for r := 0; r < 60; r++ {
		rid := fmt.Sprintf("R%02d", r)
		_, _ = stmtRoute.Exec(rid, rid, "Route "+rid)
		for dir := 0; dir < 2; dir++ {
			for tr := 0; tr < 50; tr++ {
				svc := "SVC_WD"
				if r == 0 {
					if tr%2 == 0 {
						svc = "SVC_SAT"
					} else {
						svc = "SVC_SUN"
					}
				} else if tr >= 40 {
					if tr%2 == 0 {
						svc = "SVC_SAT"
					} else {
						svc = "SVC_SUN"
					}
				}
				tid := fmt.Sprintf("T_%02d_%d_%02d", r, dir, tr)
				_, _ = stmtTrip.Exec(tid, rid, svc, dir)
				baseSec := 6*3600 + tr*900
				for seq := 1; seq <= 20; seq++ {
					stopIdx := seq
					if dir == 1 {
						stopIdx = 21 - seq
					}
					sec := baseSec + (seq-1)*60
					_, _ = stmtST.Exec(tid, seq, fmt.Sprintf("S%02d", stopIdx), sec, sec)
				}
			}
		}
	}
	stmtRoute.Close()
	stmtStop.Close()
	stmtTrip.Close()
	stmtST.Close()
	stmtCal.Close()
	if err := tx.Commit(); err != nil {
		db.Close()
		b.Fatalf("commit: %v", err)
	}
	if _, err := db.Exec(gtfsIndexes); err != nil {
		db.Close()
		b.Fatalf("indexes: %v", err)
	}
	db.Close()

	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		b.Fatalf("openRtTimetable: %v", err)
	}
	b.Cleanup(func() { _ = tt.db.Close() })

	fwdStops := make([]*rtLineStop, 20)
	revStops := make([]*rtLineStop, 20)
	for i := 0; i < 20; i++ {
		fwdStops[i] = &rtLineStop{ID: fmt.Sprintf("S%02d", i+1)}
		revStops[i] = &rtLineStop{ID: fmt.Sprintf("S%02d", 20-i)}
	}
	op := &rtCatalogOp{
		AgencyID: rubibusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "R00", Name: "Weekend"}, {Code: "R01", Name: "Active"}},
		Profiles: map[string]*rtLineProfile{
			"R00": {
				Code: "R00",
				Directions: []rtLineDirection{
					{DirectionID: 0, Stops: fwdStops},
					{DirectionID: 1, Stops: revStops},
				},
			},
			"R01": {
				Code: "R01",
				Directions: []rtLineDirection{
					{DirectionID: 0, Stops: fwdStops},
					{DirectionID: 1, Stops: revStops},
				},
			},
		},
	}
	return tt, dbPath, op
}

func BenchmarkLineSchedule120kStopTimes(b *testing.B) {
	tt, dbPath, op := buildBench120kTimetable(b)
	ctx := context.Background()
	_ = tt.hasMaxStopSeq(ctx)
	wed := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)

	b.Run("LoadStopScheduleBatch_WithMaxStopSeq", func(b *testing.B) {
		for b.Loop() {
			batch, err := tt.loadStopScheduleBatch(ctx, "R01", "S01", 0)
			if err != nil {
				b.Fatalf("unexpected err=%v", err)
			}
			secs, _ := batch.daySecsForHorizon(wed, false)
			if len(secs) == 0 {
				b.Fatalf("unexpected empty secs")
			}
		}
	})

	b.Run("LoadStopScheduleBatch_LegacyExists", func(b *testing.B) {
		ttLegacy, err := openRtTimetable(dbPath)
		if err != nil {
			b.Fatalf("open: %v", err)
		}
		defer ttLegacy.db.Close()
		ttLegacy.cols = map[string]bool{"trips.max_stop_sequence": false, "trips.stop_count": false}
		for b.Loop() {
			batch, err := ttLegacy.loadStopScheduleBatch(ctx, "R01", "S01", 0)
			if err != nil {
				b.Fatalf("unexpected err=%v", err)
			}
			secs, _ := batch.daySecsForHorizon(wed, false)
			if len(secs) == 0 {
				b.Fatalf("unexpected empty secs")
			}
		}
	})

	b.Run("BuildRailLineSchedule_Batched_WeekendOnly2Dir", func(b *testing.B) {
		b.Setenv("ARRIBO_GTFS_DIR", filepath.Dir(dbPath))
		registerTestSharedTimetable(b, rubibusAgencyID, dbPath, tt)
		for b.Loop() {
			out := buildRailLineSchedule(ctx, rubibusOperator, op, "R00", "", wed)
			if out == nil {
				b.Fatal("nil schedule")
			}
		}
	})

	b.Run("BuildRailLineSchedule_Batched_Active2Dir", func(b *testing.B) {
		b.Setenv("ARRIBO_GTFS_DIR", filepath.Dir(dbPath))
		registerTestSharedTimetable(b, rubibusAgencyID, dbPath, tt)
		for b.Loop() {
			out := buildRailLineSchedule(ctx, rubibusOperator, op, "R01", "", wed)
			if out == nil {
				b.Fatal("nil schedule")
			}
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
						Stops: []*rtLineStop{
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
					Stops:       []*rtLineStop{{ID: "S1", Name: "Stop 1"}, {ID: "S2", Name: "Stop 2"}},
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
					Stops:       []*rtLineStop{{ID: "S1", Name: "Can Rull"}, {ID: "S2", Name: "Centre"}},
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
					Stops:       []*rtLineStop{{ID: "S1", Name: "Estació"}, {ID: "S2", Name: "Hospital"}},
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

func TestCrossAgencyBusDedupAmbVsMoventisSarbus(t *testing.T) {
	mkProf := func(code string, pts ...[2]float64) *rtLineProfile {
		stops := make([]*rtLineStop, len(pts))
		geom := make([][2]float64, len(pts))
		for i, p := range pts {
			stops[i] = &rtLineStop{ID: fmt.Sprintf("%s-S%d", code, i+1), Name: fmt.Sprintf("Stop %d", i+1), Lat: p[0], Lon: p[1]}
			geom[i] = p
		}
		return &rtLineProfile{
			Code: code,
			Directions: []rtLineDirection{{
				DirectionID: 0,
				Stops:       stops,
				Geometry:    geom,
			}},
		}
	}

	ambSudPts := [][2]float64{{41.3260, 2.0940}, {41.3480, 2.1040}, {41.3620, 2.1180}}
	ambOp := &rtCatalogOp{
		AgencyID: ambAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "L16", Name: "AMB L16"},
			{Code: "L20", Name: "AMB L20"},
			{Code: "L21", Name: "AMB L21"},
			{Code: "PR1", Name: "AMB PR1"},
			{Code: "X30", Name: "AMB X30"},
		},
		Profiles: map[string]*rtLineProfile{
			"L16": mkProf("L16", ambSudPts...),
			"L20": mkProf("L20", ambSudPts...),
			"L21": mkProf("L21", ambSudPts...),
			"PR1": mkProf("PR1", ambSudPts...),
			"X30": mkProf("X30", ambSudPts...),
		},
	}
	sarbusOp := &rtCatalogOp{
		AgencyID: movSarbusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "L16", Name: "Sarbus L16"},
			{Code: "L20", Name: "Sarbus L20"},
			{Code: "L21", Name: "Sarbus L21"},
			{Code: "PR1", Name: "Sarbus PR1"},
			{Code: "X30", Name: "Sarbus X30"},
		},
		Profiles: map[string]*rtLineProfile{
			"L16": mkProf("L16", [2]float64{41.3261, 2.0941}, [2]float64{41.3481, 2.1041}, [2]float64{41.3621, 2.1181}),
			"L20": mkProf("L20", [2]float64{41.3261, 2.0941}, [2]float64{41.3481, 2.1041}, [2]float64{41.3621, 2.1181}),
			"L21": mkProf("L21", [2]float64{41.3261, 2.0941}, [2]float64{41.3481, 2.1041}, [2]float64{41.3621, 2.1181}),
			"PR1": mkProf("PR1", [2]float64{41.3261, 2.0941}, [2]float64{41.3481, 2.1041}, [2]float64{41.3621, 2.1181}),
			"X30": mkProf("X30", [2]float64{41.3261, 2.0941}, [2]float64{41.3481, 2.1041}, [2]float64{41.3621, 2.1181}),
		},
	}
	// Non-overlapping same-code route in Reus (~90 km away) must stay visible.
	reusOp := &rtCatalogOp{
		AgencyID: reusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "L20", Name: "Reus L20"}},
		Profiles: map[string]*rtLineProfile{
			"L20": mkProf("L20", [2]float64{41.1557, 1.1069}, [2]float64{41.1490, 1.1120}),
		},
	}
	// TMB bus "21" in the same area must NOT be suppressed by AMB "L21".
	tmbOp := &rtCatalogOp{
		AgencyID: tmbAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "21", Name: "TMB 21"}},
		Profiles: map[string]*rtLineProfile{
			"21": mkProf("21", [2]float64{41.3262, 2.0942}, [2]float64{41.3482, 2.1042}),
		},
	}

	agenciesToRestore := []string{ambAgencyID, movSarbusAgencyID, reusAgencyID, tmbAgencyID}
	prev := map[string]any{}
	for _, id := range agenciesToRestore {
		if v, ok := rtCatalog.Load(id); ok {
			prev[id] = v
		}
	}
	t.Cleanup(func() {
		for _, id := range agenciesToRestore {
			if v, ok := prev[id]; ok {
				rtCatalog.Store(id, v)
			} else {
				rtCatalog.Delete(id)
			}
		}
	})

	rtCatalog.Store(ambAgencyID, ambOp)
	rtCatalog.Store(movSarbusAgencyID, sarbusOp)
	rtCatalog.Store(reusAgencyID, reusOp)
	rtCatalog.Store(tmbAgencyID, tmbOp)

	// 1. railCatalog (/api/lines): amb emitted, moventis_sarbus lines & operator omitted, reus:L20 & tmb:21 kept.
	catLines, catOps := railCatalog()
	seenRefs := map[string]bool{}
	for _, raw := range catLines {
		seenRefs[raw.(*Obj).Str("lineRef")] = true
	}
	for _, want := range []string{"amb:L16", "amb:L20", "amb:L21", "amb:PR1", "amb:X30", "reus_transport:L20", "tmb:21"} {
		if !seenRefs[want] {
			t.Errorf("railCatalog missing expected %s", want)
		}
	}
	for _, forbid := range []string{"moventis_sarbus:L16", "moventis_sarbus:L20", "moventis_sarbus:L21", "moventis_sarbus:PR1", "moventis_sarbus:X30"} {
		if seenRefs[forbid] {
			t.Errorf("railCatalog unexpectedly emitted duplicate %s", forbid)
		}
	}
	for _, raw := range catOps {
		if raw.(*Obj).Str("id") == movSarbusAgencyID {
			t.Errorf("railCatalog unexpectedly emitted zero-line operator %s", movSarbusAgencyID)
		}
	}

	// 2. buildRailRoutesJSONMode (/api/network/rail-routes?mode=bus&enc=1)
	ops := lineOperators()
	_, loaded := railRoutesCatalogKey(ops)
	rawRoutes := buildRailRoutesJSONMode(ops, loaded, true)
	var parsedRoutes struct {
		Lines []struct {
			LineRef string `json:"lineRef"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(rawRoutes, &parsedRoutes); err != nil {
		t.Fatalf("unmarshal rail routes: %v", err)
	}
	routeRefs := map[string]bool{}
	for _, l := range parsedRoutes.Lines {
		routeRefs[l.LineRef] = true
	}
	for _, want := range []string{"amb:L16", "amb:L20", "amb:PR1", "amb:X30", "reus_transport:L20", "tmb:21"} {
		if !routeRefs[want] {
			t.Errorf("buildRailRoutesJSONMode missing expected %s", want)
		}
	}
	for _, forbid := range []string{"moventis_sarbus:L16", "moventis_sarbus:L20", "moventis_sarbus:PR1", "moventis_sarbus:X30"} {
		if routeRefs[forbid] {
			t.Errorf("buildRailRoutesJSONMode unexpectedly emitted duplicate %s", forbid)
		}
	}

	// 3. buildCatalogSearchSnapshot (/api/search/stops)
	snap := buildCatalogSearchSnapshot("test-amb-sarbus", ops, loaded)
	searchRefs := map[string]bool{}
	for _, l := range snap.lines {
		searchRefs[l.info.ID+":"+l.r.Code] = true
	}
	for _, want := range []string{"amb:L16", "amb:L20", "amb:PR1", "amb:X30", "reus_transport:L20", "tmb:21"} {
		if !searchRefs[want] {
			t.Errorf("buildCatalogSearchSnapshot missing expected %s", want)
		}
	}
	for _, forbid := range []string{"moventis_sarbus:L16", "moventis_sarbus:L20", "moventis_sarbus:PR1", "moventis_sarbus:X30"} {
		if searchRefs[forbid] {
			t.Errorf("buildCatalogSearchSnapshot unexpectedly indexed duplicate %s", forbid)
		}
	}
	if x := snap.stopsByOp[movSarbusAgencyID]; x != nil {
		t.Errorf("buildCatalogSearchSnapshot indexed %d stops for fully deduplicated moventis_sarbus, want 0", len(x.stops))
	}

	// 4. Direct railLineRef bookmark lookup for hidden duplicate lineRef must still succeed.
	if info, _, code, ok := railLineRef("moventis_sarbus:L20"); !ok || info.ID != movSarbusAgencyID || code != "L20" {
		t.Errorf("railLineRef(moventis_sarbus:L20) = (%s, %q, %v), want (moventis_sarbus, L20, true)", info.ID, code, ok)
	}

	// 5. Disabling AMB (ARRIBO_AMB=0) automatically restores moventis_sarbus as fallback.
	rtCatalog.Delete(ambAgencyID)
	catLinesFB, catOpsFB := railCatalog()
	fbRefs := map[string]bool{}
	for _, raw := range catLinesFB {
		fbRefs[raw.(*Obj).Str("lineRef")] = true
	}
	if !fbRefs["moventis_sarbus:L20"] || !fbRefs["moventis_sarbus:PR1"] {
		t.Errorf("expected moventis_sarbus fallback lines when amb is absent")
	}
	sawSarbusOp := false
	for _, raw := range catOpsFB {
		if raw.(*Obj).Str("id") == movSarbusAgencyID {
			sawSarbusOp = true
		}
	}
	if !sawSarbusOp {
		t.Errorf("expected moventis_sarbus operator entry when amb is absent")
	}
}

func TestGTFSRollingFeedThresholdAndClassification(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	// 1. AMB 6-day rolling ZIP (2026-12-16..2026-12-21) with valid calendar through 2028-12-31.
	ambFeed := baseValidFeed()
	ambFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,1,1,1,1,1,1,1,20260101,20281231\n"
	ambFeed["calendar_dates.txt"] = "service_id,date,exception_type\nS1,20270912,1\n"
	ambFeed["feed_info.txt"] = "feed_publisher_name,feed_publisher_url,feed_lang,feed_start_date,feed_end_date,feed_version\n" +
		"AMB,https://www.ambmobilitat.cat,ca,20261216,20261221,20261216\n"
	importTestTimetableInDir(t, tmpDir, ambAgencyID, ambFeed)

	// 2. Standard expiring NAP feed (Reus Transport ending 2026-12-21, 4 days out on 2026-12-17).
	reusFeed := baseValidFeed()
	reusFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,1,1,1,1,1,1,1,20260701,20261221\n"
	reusFeed["feed_info.txt"] = "feed_publisher_name,feed_publisher_url,feed_lang,feed_start_date,feed_end_date,feed_version\n" +
		"Reus,http://example.com,ca,20260701,20261221,reus-2026\n"
	importTestTimetableInDir(t, tmpDir, reusAgencyID, reusFeed)

	// 3. Standard expiring NAP feed (EMT Tarragona ending 2026-12-31, 14 days out on 2026-12-17).
	emtFeed := baseValidFeed()
	emtFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,1,1,1,1,1,1,1,20260622,20261231\n"
	emtFeed["feed_info.txt"] = "feed_publisher_name,feed_publisher_url,feed_lang,feed_start_date,feed_end_date,feed_version\n" +
		"EMT,http://example.com,ca,20260622,20261231,emt-2026\n"
	importTestTimetableInDir(t, tmpDir, emtTarragonaAgencyID, emtFeed)

	healthByID := func(now time.Time) map[string]*Obj {
		list := gtfsFeedHealthListFrom(context.Background(), &sharedRailTT, now)
		m := map[string]*Obj{}
		for _, raw := range list {
			o := raw.(*Obj)
			m[o.Str("agencyId")] = o
		}
		return m
	}

	// On 2026-12-17 (4 days remaining): AMB rolling feed is "ok", while standard NAP feeds warn.
	d17 := healthByID(time.Date(2026, 12, 17, 12, 0, 0, 0, madrid))
	if got := d17[ambAgencyID]; got.Str("status") != "ok" || got.Num("daysRemaining") != 4 || got.Str("effectiveEndDate") != "2026-12-21" {
		t.Fatalf("amb on 2026-12-17 = %v, want status=ok, daysRemaining=4, effectiveEndDate=2026-12-21", got)
	}
	if got := d17[reusAgencyID]; got.Str("status") != "expiring_soon" || got.Num("daysRemaining") != 4 {
		t.Fatalf("reus on 2026-12-17 = %v, want status=expiring_soon, daysRemaining=4", got)
	}
	if got := d17[emtTarragonaAgencyID]; got.Str("status") != "expiring_soon" || got.Num("daysRemaining") != 14 {
		t.Fatalf("emt on 2026-12-17 = %v, want status=expiring_soon, daysRemaining=14", got)
	}

	// On 2026-12-18 (3 days remaining): AMB is still "ok" (span=5, threshold=2).
	d18 := healthByID(time.Date(2026, 12, 18, 12, 0, 0, 0, madrid))
	if got := d18[ambAgencyID]; got.Str("status") != "ok" || got.Num("daysRemaining") != 3 {
		t.Fatalf("amb on 2026-12-18 = %v, want status=ok, daysRemaining=3", got)
	}

	// On 2026-12-19 (2 days remaining): stalled AMB import triggers "expiring_soon".
	d19 := healthByID(time.Date(2026, 12, 19, 12, 0, 0, 0, madrid))
	if got := d19[ambAgencyID]; got.Str("status") != "expiring_soon" || got.Num("daysRemaining") != 2 {
		t.Fatalf("amb on 2026-12-19 = %v, want status=expiring_soon, daysRemaining=2", got)
	}

	// On 2026-12-22 (-1 days remaining): stalled AMB import triggers "expired".
	d22 := healthByID(time.Date(2026, 12, 22, 12, 0, 0, 0, madrid))
	if got := d22[ambAgencyID]; got.Str("status") != "expired" || got.Num("daysRemaining") != -1 {
		t.Fatalf("amb on 2026-12-22 = %v, want status=expired, daysRemaining=-1", got)
	}

	// Direct threshold checks for ImportedAt fallback and boundary conditions.
	cases := []struct {
		name string
		h    gtfsFeedHorizon
		want int
	}{
		{
			name: "rolling feed with feed_start_date (5-day span -> 2)",
			h:    gtfsFeedHorizon{FeedStartDate: "20261216", FeedEndDate: "20261221", ServiceEndDate: "20281231"},
			want: 2,
		},
		{
			name: "rolling feed without feed_start_date falls back to ImportedAt in Europe/Madrid",
			// 2026-12-16T23:30:00Z is 2026-12-17 00:30 CET in Europe/Madrid -> span 4 days -> threshold 2.
			h:    gtfsFeedHorizon{ImportedAt: "2026-12-16T23:30:00Z", FeedEndDate: "20261221", ServiceEndDate: "20281231"},
			want: 2,
		},
		{
			name: "1-day rolling window clamps threshold to 1",
			h:    gtfsFeedHorizon{FeedStartDate: "20261220", FeedEndDate: "20261221", ServiceEndDate: "20281231"},
			want: 1,
		},
		{
			name: "span longer than 14 days keeps standard 14-day threshold",
			h:    gtfsFeedHorizon{FeedStartDate: "20261201", FeedEndDate: "20261221", ServiceEndDate: "20281231"},
			want: gtfsExpiringSoonDays,
		},
		{
			name: "standard feed where feed_end_date == service_end_date keeps 14-day threshold",
			h:    gtfsFeedHorizon{FeedStartDate: "20261216", FeedEndDate: "20261221", ServiceEndDate: "20261221"},
			want: gtfsExpiringSoonDays,
		},
		{
			name: "six days of service without feed dates (Rubíbus, renewed daily)",
			h:    gtfsFeedHorizon{FirstDay: "20261223", ServiceEndDate: "20261228"},
			want: 2,
		},
		{
			name: "two weeks and more of service without feed dates",
			h:    gtfsFeedHorizon{FirstDay: "20261201", ServiceEndDate: "20261228"},
			want: gtfsExpiringSoonDays,
		},
		{
			name: "missing both feed_start_date and imported_at keeps 14-day threshold",
			h:    gtfsFeedHorizon{FeedEndDate: "20261221", ServiceEndDate: "20281231"},
			want: gtfsExpiringSoonDays,
		},
	}
	for _, tc := range cases {
		if got := gtfsExpiringSoonThreshold(tc.h); got != tc.want {
			t.Errorf("%s: gtfsExpiringSoonThreshold() = %d, want %d", tc.name, got, tc.want)
		}
	}

	// Verify ImportedAt fallback ages into expiring_soon and expired as time advances.
	noStartHorizon := gtfsFeedHorizon{
		ImportedAt:       "2026-12-16T10:00:00Z",
		FeedEndDate:      "20261221",
		ServiceEndDate:   "20281231",
		EffectiveEndDate: "20261221",
	}
	thr := gtfsExpiringSoonThreshold(noStartHorizon)
	if thr != 2 {
		t.Fatalf("noStartHorizon threshold = %d, want 2", thr)
	}
	if _, st := classifyGtfsFeedHorizon(noStartHorizon.EffectiveEndDate, time.Date(2026, 12, 17, 12, 0, 0, 0, madrid), thr); st != "ok" {
		t.Fatalf("noStartHorizon on 2026-12-17 status = %q, want ok", st)
	}
	if _, st := classifyGtfsFeedHorizon(noStartHorizon.EffectiveEndDate, time.Date(2026, 12, 19, 12, 0, 0, 0, madrid), thr); st != "expiring_soon" {
		t.Fatalf("noStartHorizon on 2026-12-19 status = %q, want expiring_soon", st)
	}
	if _, st := classifyGtfsFeedHorizon(noStartHorizon.EffectiveEndDate, time.Date(2026, 12, 22, 12, 0, 0, 0, madrid), thr); st != "expired" {
		t.Fatalf("noStartHorizon on 2026-12-22 status = %q, want expired", st)
	}
}

func TestRollingFeedScheduleProbeUsesServiceEndDate(t *testing.T) {
	// 1. Direct probe date assertions: on Thu 2026-12-17 with ServiceEndDate 2028-12-31,
	// upcoming Tue 2026-12-22 and Wed 2026-12-23 must remain unshifted.
	thu := time.Date(2026, 12, 17, 12, 0, 0, 0, madrid)
	wkDates := resolveWeekdayProbeDates(thu, true, "20281231")
	wantWk := []string{"20261217", "20261218", "20261221", "20261222", "20261223"}
	if len(wkDates) != len(wantWk) {
		t.Fatalf("len(wkDates) = %d, want %d", len(wkDates), len(wantWk))
	}
	for i, w := range wantWk {
		if got := wkDates[i].Format("20060102"); got != w {
			t.Fatalf("wkDates[%d] = %s, want %s", i, got, w)
		}
	}

	// On Mon 2026-12-14 with ServiceEndDate 2028-12-31, upcoming Sat 2026-12-19 and
	// Sun 2026-12-20 must remain unshifted (unlike clamping at feed_end_date 20261218).
	mon := time.Date(2026, 12, 14, 12, 0, 0, 0, madrid)
	if got := resolveWeekendProbeDate(mon, time.Saturday, true, "20281231").Format("20060102"); got != "20261219" {
		t.Fatalf("saturday probe on Mon 2026-12-14 = %s, want 20261219", got)
	}
	if got := resolveWeekendProbeDate(mon, time.Sunday, true, "20281231").Format("20060102"); got != "20261220" {
		t.Fatalf("sunday probe on Mon 2026-12-14 = %s, want 20261220", got)
	}

	// 2. End-to-end buildRailLineSchedule + dayScheduleSecs + stopScheduleBatch with AMB rolling feed.
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	// Rolling feed ends 2026-12-21, while calendar.txt is valid through 2028-12-31.
	// Service SVC_TUE starts on upcoming Tuesday 2026-12-22 (past feed_end_date 2026-12-21)
	// and has no trips on past Tuesday 2026-12-15; SVC_SAT runs Saturdays starting 2026-12-19.
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"AMB,AMB Bus Metropolità,https://www.ambmobilitat.cat,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"AMB_M1,AMB,M1,Rolling Test Line,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Origin,41.38,2.17,0,\n" +
			"S2,Terminus,41.39,2.18,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"AMB_M1,SVC_TUE,T_TUE,Terminus,0\n" +
			"AMB_M1,SVC_SAT,T_SAT,Terminus,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_TUE,08:15:00,08:15:00,S1,1\n" +
			"T_TUE,08:30:00,08:30:00,S2,2\n" +
			"T_SAT,09:45:00,09:45:00,S1,1\n" +
			"T_SAT,10:00:00,10:00:00,S2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_TUE,0,1,0,0,0,0,0,20261222,20281231\n" +
			"SVC_SAT,0,0,0,0,0,1,0,20261219,20281231\n",
		"feed_info.txt": "feed_publisher_name,feed_publisher_url,feed_lang,feed_start_date,feed_end_date,feed_version\n" +
			"AMB,https://www.ambmobilitat.cat,ca,20261216,20261221,20261216\n",
	}
	importTestTimetableInDir(t, tmpDir, ambAgencyID, feed)

	op := &rtCatalogOp{
		AgencyID: ambAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "M1", Name: "Rolling Test Line"}},
		Profiles: map[string]*rtLineProfile{
			"M1": {
				Code: "M1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Terminus",
					Stops:       []*rtLineStop{{ID: "S1", Name: "Origin"}, {ID: "S2", Name: "Terminus"}},
				}},
			},
		},
	}

	out := buildRailLineSchedule(context.Background(), ambOperator, op, "M1", "", thu)
	if out == nil {
		t.Fatal("buildRailLineSchedule(M1) returned nil")
	}
	if out.Get("calendarExpired") != false {
		t.Fatalf("M1 calendarExpired = %v, want false", out.Get("calendarExpired"))
	}
	days := out.Get("directions").([]any)[0].(*Obj).Get("days").(*Obj)
	// Must find upcoming Tuesday 2026-12-22 (08:15) rather than shifting back to 2026-12-15.
	if wk := days.Get("weekday").(*Obj); wk.Num("count") != 1 || wk.Str("first") != "08:15" {
		t.Fatalf("M1 weekday = %v, want 1 trip at 08:15 (from unshifted 2026-12-22)", wk)
	}
	if sat := days.Get("saturday").(*Obj); sat.Num("count") != 1 || sat.Str("first") != "09:45" {
		t.Fatalf("M1 saturday = %v, want 1 trip at 09:45", sat)
	}
	if sun := days.Get("sunday").(*Obj); sun.Num("count") != 0 {
		t.Fatalf("M1 sunday count = %v, want 0", sun.Num("count"))
	}

	// Past feed_end_date (2026-12-21) but within ServiceEndDate (2028-12-31):
	// dayScheduleSecs and stopScheduleBatch.daySecs must not treat the calendar as expired.
	tt, err := sharedRailTT.get(ambAgencyID)
	if err != nil || tt == nil {
		t.Fatalf("sharedRailTT.get(%s): %v", ambAgencyID, err)
	}
	sunPastFeedEnd := time.Date(2026, 12, 27, 12, 0, 0, 0, madrid)
	secs, expired, err := tt.dayScheduleSecs(context.Background(), "M1", "S1", 0, sunPastFeedEnd)
	if err != nil {
		t.Fatalf("dayScheduleSecs: %v", err)
	}
	if len(secs) != 0 || expired {
		t.Fatalf("dayScheduleSecs(Sun 2026-12-27) = (%v, %v), want (empty, false)", secs, expired)
	}
	batch, err := tt.loadStopScheduleBatch(context.Background(), "M1", "S1", 0)
	if err != nil {
		t.Fatalf("loadStopScheduleBatch: %v", err)
	}
	bSecs, bExpired := batch.daySecs(sunPastFeedEnd)
	if len(bSecs) != 0 || bExpired {
		t.Fatalf("batch.daySecs(Sun 2026-12-27) = (%v, %v), want (empty, false)", bSecs, bExpired)
	}
}

func mkTestStopProfile(code string, pts ...[2]float64) *rtLineProfile {
	stops := make([]*rtLineStop, len(pts))
	for i, p := range pts {
		stops[i] = &rtLineStop{
			ID:  fmt.Sprintf("%s_S%d", code, i+1),
			Lat: p[0],
			Lon: p[1],
		}
	}
	return &rtLineProfile{
		Code:       code,
		Directions: []rtLineDirection{{DirectionID: 0, Stops: stops}},
	}
}

func TestFindGencatBusScheduleMatchSagalesMultiCode(t *testing.T) {
	prev, had := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(gencatBusAgencyID, prev)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "L1818", DisplayCode: "551 553", SubAgency: "Empresa Sagalés, SA", Name: "Mataró - Argentona - Canyamars"},
			{Code: "L0509", DisplayCode: "355 356", SubAgency: "Empresa Sagalés, SA", Name: "Granollers - La Roca"},
			{Code: "L1213", DisplayCode: "591 BUC", SubAgency: "Empresa Sagalés, SA", Name: "BUC Cardedeu"},
			{Code: "L0675", DisplayCode: "470 L5", SubAgency: "Empresa Sagalés, SA", Name: "Vic - Manlleu"},
			{Code: "L0127", DisplayCode: "202 203", SubAgency: "Empresa Sagalés, SA", Name: "Sabadell - Caldes"},
			{Code: "L1736", DisplayCode: "406 407", SubAgency: "Empresa Sagalés, SA", Name: "Granollers - Llinars"},
			{Code: "L0643", DisplayCode: "582 583", SubAgency: "Empresa Sagalés, SA", Name: "Sant Celoni - Santa Maria"},
			{Code: "L1428", DisplayCode: "377 383", SubAgency: "Empresa Sagalés, SA", Name: "Mollet - Palau"},
		},
		Profiles: map[string]*rtLineProfile{
			"L1818": mkTestStopProfile("L1818", [2]float64{41.5381, 2.4447}, [2]float64{41.5550, 2.4010}, [2]float64{41.5940, 2.4410}),
			"L0509": mkTestStopProfile("L0509", [2]float64{41.6080, 2.2870}, [2]float64{41.5880, 2.3260}),
			"L1213": mkTestStopProfile("L1213", [2]float64{41.6400, 2.3590}, [2]float64{41.6460, 2.3650}),
			"L0675": mkTestStopProfile("L0675", [2]float64{41.9304, 2.2546}, [2]float64{42.0005, 2.2837}),
			"L0127": mkTestStopProfile("L0127", [2]float64{41.5463, 2.1086}, [2]float64{41.6345, 2.1618}),
			"L1736": mkTestStopProfile("L1736", [2]float64{41.6085, 2.2880}, [2]float64{41.6395, 2.4025}),
			"L0643": mkTestStopProfile("L0643", [2]float64{41.6895, 2.4910}, [2]float64{41.6930, 2.4460}),
			"L1428": mkTestStopProfile("L1428", [2]float64{41.5403, 2.2131}, [2]float64{41.5867, 2.1782}),
		},
	})

	cases := []struct {
		code     string
		wantCode string
		pts      [][2]float64
	}{
		{"551", "L1818", [][2]float64{{41.5385, 2.4450}, {41.5553, 2.4012}}},
		{"553", "L1818", [][2]float64{{41.5548, 2.4008}, {41.5943, 2.4412}}},
		{"355", "L0509", [][2]float64{{41.6082, 2.2872}, {41.5882, 2.3262}}},
		{"356", "L0509", [][2]float64{{41.6078, 2.2869}, {41.5879, 2.3259}}},
		{"591", "L1213", [][2]float64{{41.6402, 2.3592}, {41.6458, 2.3648}}},
		{"470", "L0675", [][2]float64{{41.9306, 2.2548}, {42.0007, 2.2839}}},
		{"L-5", "L0675", [][2]float64{{41.9302, 2.2544}, {42.0003, 2.2835}}},
		{"202", "L0127", [][2]float64{{41.5465, 2.1088}, {41.6347, 2.1620}}},
		{"203", "L0127", [][2]float64{{41.5461, 2.1084}, {41.6343, 2.1616}}},
		{"406", "L1736", [][2]float64{{41.6087, 2.2882}, {41.6397, 2.4027}}},
		{"407", "L1736", [][2]float64{{41.6083, 2.2878}, {41.6393, 2.4023}}},
		{"582", "L0643", [][2]float64{{41.6897, 2.4912}, {41.6932, 2.4462}}},
		{"583", "L0643", [][2]float64{{41.6893, 2.4908}, {41.6928, 2.4458}}},
		{"377", "L1428", [][2]float64{{41.5405, 2.2133}, {41.5869, 2.1784}}},
		{"383", "L1428", [][2]float64{{41.5401, 2.2129}, {41.5865, 2.1780}}},
	}

	for _, tc := range cases {
		gotCode, gotProf, ok := findGencatBusScheduleMatch(sagalesAgencyID, tc.code, mkTestStopProfile(tc.code, tc.pts...))
		if !ok || gotCode != tc.wantCode || gotProf == nil {
			t.Errorf("findGencatBusScheduleMatch(sagales, %q) = (%q, %v, %v), want (%q, non-nil, true)",
				tc.code, gotCode, gotProf != nil, ok, tc.wantCode)
		}
	}
}

func TestFindGencatBusScheduleMatchRejectsL0NNNCollisions(t *testing.T) {
	prev, had := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(gencatBusAgencyID, prev)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	// Place the 6 colliding L0NNN routes within ~3-10 km of the Sagalés lines
	// (previously accepted by the 15.0 km midpoint check and L0 stripping),
	// alongside the real multi-code matches for 356 (L0509), 470 (L0675), and 523 (L0214).
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			// Unrelated L0NNN concession IDs that used to collide:
			{Code: "L0356", DisplayCode: "360", SubAgency: "Other Op", Name: "Unrelated L0356"},
			{Code: "L0427", DisplayCode: "424 425", SubAgency: "Empresa Sagalés, SA", Name: "L'Ametlla - La Garriga"},
			{Code: "L0470", DisplayCode: "L0470", SubAgency: "Other Op", Name: "Unrelated L0470"},
			{Code: "L0523", DisplayCode: "520", SubAgency: "Other Op", Name: "Unrelated L0523"},
			{Code: "L0618", DisplayCode: "B1", SubAgency: "Marfina Bus, SA", Name: "(B1) Sabadell - Barberà - Badia"},
			{Code: "L0619", DisplayCode: "A1", SubAgency: "Marfina Bus, SA", Name: "(A1) Sabadell - Badia"},
			// Real multi-code matches:
			{Code: "L0509", DisplayCode: "355 356", SubAgency: "Empresa Sagalés, SA", Name: "Real 355/356"},
			{Code: "L0675", DisplayCode: "470 L5", SubAgency: "Empresa Sagalés, SA", Name: "Real 470/L5"},
			{Code: "L0214", DisplayCode: "522 523", SubAgency: "Empresa Sagalés, SA", Name: "Real 522/523"},
		},
		Profiles: map[string]*rtLineProfile{
			"L0356": mkTestStopProfile("L0356", [2]float64{41.6300, 2.2600}, [2]float64{41.6400, 2.2700}),
			"L0427": mkTestStopProfile("L0427", [2]float64{41.6680, 2.2610}, [2]float64{41.6850, 2.2860}),
			"L0470": mkTestStopProfile("L0470", [2]float64{41.9600, 2.2100}, [2]float64{41.9700, 2.2200}),
			"L0523": mkTestStopProfile("L0523", [2]float64{41.6000, 2.3300}, [2]float64{41.6100, 2.3400}),
			"L0618": mkTestStopProfile("L0618", [2]float64{41.5480, 2.1080}, [2]float64{41.5100, 2.1160}),
			"L0619": mkTestStopProfile("L0619", [2]float64{41.5490, 2.1090}, [2]float64{41.5120, 2.1170}),
			"L0509": mkTestStopProfile("L0509", [2]float64{41.6080, 2.2870}, [2]float64{41.5880, 2.3260}),
			"L0675": mkTestStopProfile("L0675", [2]float64{41.9304, 2.2546}, [2]float64{42.0005, 2.2837}),
			"L0214": mkTestStopProfile("L0214", [2]float64{41.5750, 2.3500}, [2]float64{41.5900, 2.3700}),
		},
	})

	// 356, 470, 523 must resolve to L0509, L0675, L0214 (never L0356, L0470, L0523).
	resolvedCases := []struct {
		code     string
		wantCode string
		pts      [][2]float64
	}{
		{"356", "L0509", [][2]float64{{41.6081, 2.2871}, {41.5881, 2.3261}}},
		{"470", "L0675", [][2]float64{{41.9305, 2.2547}, {42.0006, 2.2838}}},
		{"523", "L0214", [][2]float64{{41.5751, 2.3501}, {41.5901, 2.3701}}},
	}
	for _, tc := range resolvedCases {
		gotCode, gotProf, ok := findGencatBusScheduleMatch(sagalesAgencyID, tc.code, mkTestStopProfile(tc.code, tc.pts...))
		if !ok || gotCode != tc.wantCode || gotProf == nil {
			t.Errorf("sagales:%s = (%q, %v, %v), want (%q, non-nil, true)", tc.code, gotCode, gotProf != nil, ok, tc.wantCode)
		}
	}

	// 427, 618, 619 have no true gencat_bus route: must return no match (never L0427, L0618, L0619).
	// Even if 618/619 share exact coordinates with Marfina B1/A1, L0618/L0619 are NOT indexed under "618"/"619"
	// because their displayCode ("B1"/"A1") differs from r.Code ("L0618"/"L0619"), and Marfina is not Sagalés.
	absentCases := []struct {
		code string
		pts  [][2]float64
	}{
		{"427", [][2]float64{{41.6150, 2.2900}, {41.6250, 2.3050}}},
		{"618", [][2]float64{{41.5480, 2.1080}, {41.5100, 2.1160}}},
		{"619", [][2]float64{{41.5490, 2.1090}, {41.5120, 2.1170}}},
	}
	for _, tc := range absentCases {
		gotCode, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, tc.code, mkTestStopProfile(tc.code, tc.pts...))
		if ok {
			t.Errorf("sagales:%s unexpectedly matched %q, want no match", tc.code, gotCode)
		}
	}
}

func TestFindGencatBusScheduleMatchRejectsCrossTownSameCode(t *testing.T) {
	prev, had := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(gencatBusAgencyID, prev)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "L0904", DisplayCode: "L4", SubAgency: "Empresa Sagalés, SA", Name: "Vic L4"},
			{Code: "L0905", DisplayCode: "L4", SubAgency: "Corbera Bus", Name: "Corbera L4"},
			{Code: "L0711", DisplayCode: "L11", SubAgency: "Vila-seca Bus", Name: "Vila-seca L11"},
		},
		Profiles: map[string]*rtLineProfile{
			"L0904": mkTestStopProfile("L0904", [2]float64{41.9304, 2.2546}, [2]float64{41.9360, 2.2610}),
			"L0905": mkTestStopProfile("L0905", [2]float64{41.4170, 1.9310}, [2]float64{41.4250, 1.9420}),
			"L0711": mkTestStopProfile("L0711", [2]float64{41.1108, 1.1456}, [2]float64{41.1060, 1.1520}),
		},
	})

	// Granollers L4 must not match Vic L4 or Corbera L4.
	granollersL4 := mkTestStopProfile("L4", [2]float64{41.6080, 2.2870}, [2]float64{41.6140, 2.2950})
	if got, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, "L4", granollersL4); ok {
		t.Errorf("Granollers sagales:L4 unexpectedly matched %q, want no match", got)
	}

	// Manresa L11 must not match Vila-seca L11.
	manresaL11 := mkTestStopProfile("L11", [2]float64{41.7282, 1.8240}, [2]float64{41.7340, 1.8320})
	if got, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, "L11", manresaL11); ok {
		t.Errorf("Manresa sagales:L11 unexpectedly matched %q, want no match", got)
	}
}

func TestFindGencatBusScheduleMatchAgencyPriorityTieBreakAndFallback(t *testing.T) {
	prev, had := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(gencatBusAgencyID, prev)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			// Two same-code candidates overlapping stops: non-Sagalés is slightly closer,
			// but Sagalés sub-agency must win via agency priority.
			{Code: "L1001", DisplayCode: "300", SubAgency: "Other Operator", Name: "Other 300"},
			{Code: "L1002", DisplayCode: "300", SubAgency: "Empresa Sagalés, SA", Name: "Sagalés 300"},
			// Two Sagalés candidates for code 301: L1004 has higher overlap ratio than L1003.
			{Code: "L1003", DisplayCode: "301", SubAgency: "Empresa Sagalés, SA", Name: "Sagalés 301 partial"},
			{Code: "L1004", DisplayCode: "301", SubAgency: "Empresa Sagalés, SA", Name: "Sagalés 301 full"},
			// Eix-Bus route L0324 (no "L-28" in code/displayCode) for secondary sub-agency fallback.
			{Code: "L0324", DisplayCode: "L0324", SubAgency: "Eix-Bus, SA", Name: "Girona - Vic - Manresa - Lleida"},
			// Non-Sagalés route with identical stops to a missing Sagalés line: fallback must ignore it.
			{Code: "L9999", DisplayCode: "X99", SubAgency: "TEISA", Name: "TEISA corridor"},
		},
		Profiles: map[string]*rtLineProfile{
			"L1001": mkTestStopProfile("L1001", [2]float64{41.6000, 2.2800}, [2]float64{41.6200, 2.3000}),
			"L1002": mkTestStopProfile("L1002", [2]float64{41.6010, 2.2810}, [2]float64{41.6210, 2.3010}),
			"L1003": mkTestStopProfile("L1003", [2]float64{41.7000, 2.3000}, [2]float64{41.7200, 2.3200}, [2]float64{41.8000, 2.4000}),
			"L1004": mkTestStopProfile("L1004", [2]float64{41.7005, 2.3005}, [2]float64{41.7205, 2.3205}, [2]float64{41.7405, 2.3405}),
			"L0324": mkTestStopProfile("L0324", [2]float64{41.9794, 2.8214}, [2]float64{41.9304, 2.2546}, [2]float64{41.7282, 1.8240}, [2]float64{41.6176, 0.6200}),
			"L9999": mkTestStopProfile("L9999", [2]float64{42.0000, 2.5000}, [2]float64{42.0500, 2.5500}),
		},
	})

	// 1. Agency priority: Sagalés L1002 beats non-Sagalés L1001.
	src300 := mkTestStopProfile("300", [2]float64{41.6000, 2.2800}, [2]float64{41.6200, 2.3000})
	if got, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, "300", src300); !ok || got != "L1002" {
		t.Errorf("agency priority: got (%q, %v), want (L1002, true)", got, ok)
	}

	// 2. Tie-break by higher overlap ratio: L1004 (3/3) beats L1003 (2/3).
	src301 := mkTestStopProfile("301", [2]float64{41.7000, 2.3000}, [2]float64{41.7200, 2.3200}, [2]float64{41.7400, 2.3400})
	if got, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, "301", src301); !ok || got != "L1004" {
		t.Errorf("overlap ratio tie-break: got (%q, %v), want (L1004, true)", got, ok)
	}

	// 3. Secondary sub-agency fallback: Sagalés Eix-Bus L-28 -> L0324 (3/3 = 100% >= 50%).
	srcL28 := mkTestStopProfile("L-28", [2]float64{41.9795, 2.8215}, [2]float64{41.9305, 2.2547}, [2]float64{41.7283, 1.8241})
	if got, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, "L-28", srcL28); !ok || got != "L0324" {
		t.Errorf("Sagalés sub-agency fallback L-28: got (%q, %v), want (L0324, true)", got, ok)
	}

	// 4. Secondary fallback rejects < 50% overlap (only 1 of 4 stops matches -> < 2 stops).
	srcPartial := mkTestStopProfile("L-29", [2]float64{41.9795, 2.8215}, [2]float64{41.1000, 1.1000}, [2]float64{41.2000, 1.2000})
	if got, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, "L-29", srcPartial); ok {
		t.Errorf("Sagalés sub-agency fallback with 1 shared stop unexpectedly matched %q", got)
	}

	// 5. Secondary fallback rejects non-Sagalés sub-agency (TEISA L9999) even with 100% stop overlap.
	srcTeisa := mkTestStopProfile("999", [2]float64{42.0000, 2.5000}, [2]float64{42.0500, 2.5500})
	if got, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, "999", srcTeisa); ok {
		t.Errorf("Sagalés sub-agency fallback unexpectedly matched non-Sagalés route %q", got)
	}

	// 6. Secondary fallback is restricted to Sagalés (non-Sagalés caller does not trigger it).
	if got, _, ok := findGencatBusScheduleMatch(movVallesAgencyID, "L-28", srcL28); ok {
		t.Errorf("moventis_valles unexpectedly triggered Sagalés fallback to %q", got)
	}

	// 7. Single shared hub with two 150m-apart platforms must NOT count as 2 distinct stops.
	srcTwoPlatforms := mkTestStopProfile("300", [2]float64{41.6010, 2.2810}, [2]float64{41.6022, 2.2810})
	if got, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, "300", srcTwoPlatforms); ok {
		t.Errorf("single shared hub with 2 nearby platforms unexpectedly matched %q", got)
	}
}

func TestCachedGencatScheduleIndexEviction(t *testing.T) {
	if cachedGencatScheduleIndex(nil) != nil {
		t.Fatal("cachedGencatScheduleIndex(nil) != nil")
	}
	prev, had := rtCatalog.Load(gencatBusAgencyID)
	gencatSchedIdxMu.Lock()
	prevCache := gencatSchedIdxCache
	gencatSchedIdxCache = map[*rtCatalogOp]*gencatScheduleIndex{}
	gencatSchedIdxMu.Unlock()
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(gencatBusAgencyID, prev)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
		gencatSchedIdxMu.Lock()
		gencatSchedIdxCache = prevCache
		gencatSchedIdxMu.Unlock()
	})

	// Empty catalog returns nil and must not be cached.
	emptyOp := &rtCatalogOp{AgencyID: gencatBusAgencyID}
	if cachedGencatScheduleIndex(emptyOp) != nil {
		t.Fatal("expected nil index for empty catalog")
	}
	gencatSchedIdxMu.RLock()
	emptyLen := len(gencatSchedIdxCache)
	gencatSchedIdxMu.RUnlock()
	if emptyLen != 0 {
		t.Fatalf("expected nil index build not to cache emptyOp, got cacheLen=%d", emptyLen)
	}

	liveOp := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Lines:    []rtRoute{{Code: "L1818", DisplayCode: "551 553"}},
		Profiles: map[string]*rtLineProfile{
			"L1818": mkTestStopProfile("L1818", [2]float64{41.5381, 2.4447}, [2]float64{41.5550, 2.4010}),
		},
	}
	rtCatalog.Store(gencatBusAgencyID, liveOp)
	idx1 := cachedGencatScheduleIndex(liveOp)
	idx2 := cachedGencatScheduleIndex(liveOp)
	if idx1 == nil || idx1 != idx2 {
		t.Fatal("expected cachedGencatScheduleIndex cache hit for same *rtCatalogOp")
	}

	// Rotating gencat_bus in rtCatalog must immediately evict liveOp on the next miss.
	liveOp2 := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Lines:    []rtRoute{{Code: "L1818", DisplayCode: "551 553"}},
		Profiles: map[string]*rtLineProfile{
			"L1818": mkTestStopProfile("L1818", [2]float64{41.5381, 2.4447}, [2]float64{41.5550, 2.4010}),
		},
	}
	rtCatalog.Store(gencatBusAgencyID, liveOp2)
	if cachedGencatScheduleIndex(liveOp2) == nil {
		t.Fatal("expected non-nil index for rotated liveOp2")
	}
	gencatSchedIdxMu.RLock()
	_, live1StillCached := gencatSchedIdxCache[liveOp]
	_, live2Cached := gencatSchedIdxCache[liveOp2]
	rotLen := len(gencatSchedIdxCache)
	gencatSchedIdxMu.RUnlock()
	if live1StillCached {
		t.Fatal("expected superseded liveOp to be immediately evicted on rotation")
	}
	if !live2Cached || rotLen != 1 {
		t.Fatalf("expected only liveOp2 in cache after rotation, got live2Cached=%v len=%d", live2Cached, rotLen)
	}

	for i := 0; i < 40; i++ {
		staleOp := &rtCatalogOp{
			AgencyID: gencatBusAgencyID,
			Lines:    []rtRoute{{Code: fmt.Sprintf("L%04d", i+1), DisplayCode: fmt.Sprintf("%d", i+1)}},
			Profiles: map[string]*rtLineProfile{
				fmt.Sprintf("L%04d", i+1): mkTestStopProfile("X", [2]float64{41.5, 2.2}),
			},
		}
		_ = cachedGencatScheduleIndex(staleOp)
	}
	gencatSchedIdxMu.RLock()
	_, liveSurvived := gencatSchedIdxCache[liveOp2]
	cacheLen := len(gencatSchedIdxCache)
	gencatSchedIdxMu.RUnlock()
	if !liveSurvived {
		t.Fatal("expected live rtCatalog op to survive cachedGencatScheduleIndex eviction")
	}
	if cacheLen > 2 {
		t.Fatalf("expected stale entries to be evicted immediately, got cacheLen=%d", cacheLen)
	}

	// Concurrent misses for the same cold *rtCatalogOp must converge on one canonical pointer.
	concOp := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Lines:    []rtRoute{{Code: "L2000", DisplayCode: "E1"}},
		Profiles: map[string]*rtLineProfile{
			"L2000": mkTestStopProfile("L2000", [2]float64{41.430, 2.183}, [2]float64{41.546, 2.108}),
		},
	}
	rtCatalog.Store(gencatBusAgencyID, concOp)
	const workers = 16
	start := make(chan struct{})
	results := make([]*gencatScheduleIndex, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(slot int) {
			defer wg.Done()
			<-start
			results[slot] = cachedGencatScheduleIndex(concOp)
		}(i)
	}
	close(start)
	wg.Wait()
	if results[0] == nil {
		t.Fatal("expected non-nil index from concurrent cachedGencatScheduleIndex")
	}
	for i := 1; i < workers; i++ {
		if results[i] != results[0] {
			t.Fatalf("concurrent miss worker %d got distinct index pointer %p != %p", i, results[i], results[0])
		}
	}
	gencatSchedIdxMu.RLock()
	concLen := len(gencatSchedIdxCache)
	_, concCached := gencatSchedIdxCache[concOp]
	gencatSchedIdxMu.RUnlock()
	if !concCached || concLen != 1 {
		t.Fatalf("expected only concOp in cache after concurrent build, got concCached=%v len=%d", concCached, concLen)
	}
}

func TestFindGencatBusScheduleMatchSagalesCatalogFixtureAudit(t *testing.T) {
	prev, had := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(gencatBusAgencyID, prev)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	// Build a realistic Generalitat interurban catalog containing:
	// - 20 multi-code Sagalés routes covering 40 individual Sagalés line codes
	// - 6 unrelated L0NNN concession routes that previously collided
	// - Same-code urban routes in other towns (Vic, Corbera, Vila-seca)
	type multiCodeSpec struct {
		gcCode   string
		dispCode string
		codes    []string
		lat, lon float64
	}
	multiSpecs := []multiCodeSpec{
		{"L1818", "551 553", []string{"551", "553"}, 41.54, 2.44},
		{"L0127", "202 203", []string{"202", "203"}, 41.55, 2.11},
		{"L1736", "406 407", []string{"406", "407"}, 41.61, 2.29},
		{"L0509", "355 356", []string{"355", "356"}, 41.62, 2.33},
		{"L0643", "582 583", []string{"582", "583"}, 41.69, 2.49},
		{"L1428", "377 383", []string{"377", "383"}, 41.54, 2.21},
		{"L1213", "591 BUC", []string{"591", "BUC"}, 41.64, 2.36},
		{"L0675", "470 L5", []string{"470", "L-5"}, 41.93, 2.25},
		{"L0214", "522 523", []string{"522", "523"}, 41.58, 2.35},
		{"L0427", "424 425", []string{"424", "425"}, 41.67, 2.26},
		{"L1101", "230 231", []string{"230", "231"}, 41.56, 2.15},
		{"L1102", "232 233", []string{"232", "233"}, 41.57, 2.18},
		{"L1103", "240 245", []string{"240", "245"}, 41.59, 2.20},
		{"L1104", "340 348", []string{"340", "348"}, 41.63, 2.22},
		{"L1105", "410 412", []string{"410", "412"}, 41.65, 2.24},
		{"L1106", "430 431", []string{"430", "431"}, 41.68, 2.28},
		{"L1107", "460 462", []string{"460", "462"}, 41.71, 2.31},
		{"L1108", "560 561", []string{"560", "561"}, 41.73, 2.34},
		{"L1109", "621 622", []string{"621", "622"}, 41.75, 2.38},
		{"L1110", "703 705", []string{"703", "705"}, 41.77, 2.41},
	}

	gbOp := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Profiles: map[string]*rtLineProfile{},
	}
	for _, ms := range multiSpecs {
		gbOp.Lines = append(gbOp.Lines, rtRoute{
			Code:        ms.gcCode,
			DisplayCode: ms.dispCode,
			SubAgency:   "Empresa Sagalés, SA",
		})
		gbOp.Profiles[ms.gcCode] = mkTestStopProfile(ms.gcCode,
			[2]float64{ms.lat, ms.lon},
			[2]float64{ms.lat + 0.015, ms.lon + 0.015},
		)
	}
	// Add unrelated L0NNN collision traps and other-town urban routes.
	traps := []struct {
		code, disp, sub string
		lat, lon        float64
	}{
		{"L0356", "360", "Other Op", 41.65, 2.31},
		{"L0470", "L0470", "Other Op", 41.96, 2.22},
		{"L0523", "520", "Other Op", 41.60, 2.33},
		{"L0618", "B1", "Marfina Bus, SA", 41.548, 2.108},
		{"L0619", "A1", "Marfina Bus, SA", 41.549, 2.109},
		{"L0904", "L4", "Other Op", 41.930, 2.255},
		{"L0711", "L11", "Other Op", 41.111, 1.146},
	}
	for _, tr := range traps {
		gbOp.Lines = append(gbOp.Lines, rtRoute{Code: tr.code, DisplayCode: tr.disp, SubAgency: tr.sub})
		gbOp.Profiles[tr.code] = mkTestStopProfile(tr.code,
			[2]float64{tr.lat, tr.lon},
			[2]float64{tr.lat + 0.01, tr.lon + 0.01},
		)
	}
	rtCatalog.Store(gencatBusAgencyID, gbOp)

	resolvedMulti := 0
	wrongMatches := 0
	for _, ms := range multiSpecs {
		for _, sc := range ms.codes {
			prof := mkTestStopProfile(sc,
				[2]float64{ms.lat + 0.0005, ms.lon + 0.0005},
				[2]float64{ms.lat + 0.0155, ms.lon + 0.0155},
			)
			got, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, sc, prof)
			if !ok {
				t.Errorf("multi-code sagales:%s failed to resolve (want %s)", sc, ms.gcCode)
				continue
			}
			if got != ms.gcCode {
				wrongMatches++
				t.Errorf("multi-code sagales:%s matched %s, want %s", sc, got, ms.gcCode)
				continue
			}
			resolvedMulti++
		}
	}

	// Absent collision & urban lines must return 0 matches.
	absentLines := []struct {
		code     string
		lat, lon float64
	}{
		{"427", 41.615, 2.290},
		{"618", 41.548, 2.108},
		{"619", 41.549, 2.109},
		{"L4", 41.608, 2.287},    // Granollers
		{"L7", 41.610, 2.289},    // Granollers
		{"L11", 41.728, 1.824},   // Manresa
		{"L 1", 41.729, 1.825},   // Manresa
		{"L.1", 41.540, 2.213},   // Mollet
		{"L011", 41.700, 2.845},  // LloretBus
		{"291.1", 41.635, 2.162}, // Caldes
		{"364.1", 41.678, 2.223}, // Bigues
	}
	for _, al := range absentLines {
		prof := mkTestStopProfile(al.code,
			[2]float64{al.lat, al.lon},
			[2]float64{al.lat + 0.008, al.lon + 0.008},
		)
		if got, _, ok := findGencatBusScheduleMatch(sagalesAgencyID, al.code, prof); ok {
			wrongMatches++
			t.Errorf("absent sagales:%s unexpectedly matched %q", al.code, got)
		}
	}

	if resolvedMulti < 39 {
		t.Fatalf("resolvedMulti = %d, want >= 39", resolvedMulti)
	}
	if wrongMatches != 0 {
		t.Fatalf("wrongMatches = %d, want 0", wrongMatches)
	}
}

func TestQueryDayScheduleSecsAndDayScheduleSecsFallback(t *testing.T) {
	ctx := context.Background()

	// 1. Expired calendar feed (runs Mon-Fri 2026-01-01..2026-06-30) exercises
	//    queryDayScheduleSecs(ignoreDateRange=true) and dayScheduleSecsFallback Pass 2.
	expiredFeed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"A1,Expired Op,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R1,A1,L1,Line 1,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Origin,41.50,2.10,0,\n" +
			"ST2,End,41.51,2.11,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"R1,SVC_WK,T0,End,0\n" +
			"R1,SVC_WK,T1,Origin,1\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T0,08:00:00,08:00:00,ST1,1\n" +
			"T0,08:20:00,08:20:00,ST2,2\n" +
			"T1,09:00:00,09:00:00,ST2,1\n" +
			"T1,09:20:00,09:20:00,ST1,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_WK,1,1,1,1,1,0,0,20260101,20260630\n",
	}
	ttExp, _ := importTestTimetable(t, "test_exp_cal", expiredFeed)
	octWed := time.Date(2026, 10, 14, 12, 0, 0, 0, madrid) // Wednesday after end_date

	t.Run("queryDayScheduleSecs_ignoreDateRange", func(t *testing.T) {
		strict, err := ttExp.queryDayScheduleSecs(ctx, "L1", "ST1", 0, "wednesday", "20261014", false)
		if err != nil || len(strict) != 0 {
			t.Fatalf("strict query = (%v, %v), want ([], nil)", strict, err)
		}
		fbDir0, err := ttExp.queryDayScheduleSecs(ctx, "L1", "ST1", 0, "wednesday", "20261014", true)
		if err != nil || !slices.Equal(fbDir0, []int{8 * 3600}) {
			t.Fatalf("ignoreDateRange dir=0 = (%v, %v), want ([28800], nil)", fbDir0, err)
		}
		fbAnyDir, err := ttExp.queryDayScheduleSecs(ctx, "L1", "ST1", -1, "wednesday", "20261014", true)
		if err != nil || !slices.Equal(fbAnyDir, []int{8 * 3600}) {
			t.Fatalf("ignoreDateRange dir=-1 = (%v, %v), want ([28800], nil)", fbAnyDir, err)
		}
	})

	t.Run("dayScheduleSecsFallback_pass2_expired_vs_active", func(t *testing.T) {
		// feedExpired=false blocks Pass 2 on an active feed.
		secs, expired, err := ttExp.dayScheduleSecsFallback(ctx, "L1", "ST1", 0, octWed, false)
		if err != nil || len(secs) != 0 || expired {
			t.Fatalf("feedExpired=false: got (%v, %v, %v), want (nil, false, nil)", secs, expired, err)
		}
		// feedExpired=true invokes Pass 2 and marks calendarExpired=true.
		secs, expired, err = ttExp.dayScheduleSecsFallback(ctx, "L1", "ST1", 0, octWed, true)
		if err != nil || !slices.Equal(secs, []int{8 * 3600}) || !expired {
			t.Fatalf("feedExpired=true: got (%v, %v, %v), want ([28800], true, nil)", secs, expired, err)
		}
	})

	// 2. calendar_dates-only feed exercises dayScheduleSecsFallback Pass 3
	//    representative-date substitution (both future gap and expired past date).
	calDatesFeed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"A1,CalDates Op,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R1,A1,L2,Line 2,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Origin,41.50,2.10,0,\n" +
			"ST2,End,41.51,2.11,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"R1,SVC_CD,T1,End,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,07:30:00,07:30:00,ST1,1\n" +
			"T1,07:45:00,07:45:00,ST2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_CD,0,0,0,0,0,0,0,20260101,20261231\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"SVC_CD,20261118,1\n", // Wednesday
	}
	ttCD, _ := importTestTimetable(t, "test_cd_fallback", calDatesFeed)

	t.Run("dayScheduleSecsFallback_pass3_future_and_past", func(t *testing.T) {
		// Gap on Wednesday 2026-11-11 with future Wednesday 2026-11-18 -> calendarExpired=false.
		gapWed := time.Date(2026, 11, 11, 12, 0, 0, 0, madrid)
		secs, expired, err := ttCD.dayScheduleSecsFallback(ctx, "L2", "ST1", 0, gapWed, false)
		if err != nil || !slices.Equal(secs, []int{7*3600 + 30*60}) || expired {
			t.Fatalf("future Pass 3: got (%v, %v, %v), want ([27000], false, nil)", secs, expired, err)
		}
		// Expired query on Wednesday 2026-11-25 with feedExpired=true -> substitutes past 2026-11-18, calendarExpired=true.
		pastWed := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid)
		secs, expired, err = ttCD.dayScheduleSecsFallback(ctx, "L2", "ST1", 0, pastWed, true)
		if err != nil || !slices.Equal(secs, []int{7*3600 + 30*60}) || !expired {
			t.Fatalf("past Pass 3: got (%v, %v, %v), want ([27000], true, nil)", secs, expired, err)
		}
	})
}

func TestFindNearestMatchingCalendarDateOptsHolidayAndFuture(t *testing.T) {
	// 2026-12-25 is a Friday public holiday (Christmas Day); 2026-12-18 (past Friday)
	// and 2027-01-08 (future Friday) are regular non-holiday Fridays.
	christmasNoon := time.Date(2026, 12, 25, 12, 0, 0, 0, madrid)
	if !isHoliday(christmasNoon.UnixMilli()) {
		t.Fatalf("precondition failed: expected 2026-12-25 to be a holiday")
	}

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"A1,Test,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R1,A1,L1,Line 1,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Origin,41.50,2.10,0,\n" +
			"ST2,End,41.51,2.11,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"R1,SVC_F,T1,End,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,ST1,1\n" +
			"T1,08:15:00,08:15:00,ST2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_F,0,0,0,0,0,0,0,20260101,20271231\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"SVC_F,20261218,1\n" + // past regular Friday
			"SVC_F,20261225,1\n" + // future holiday Friday (Christmas)
			"SVC_F,20270108,1\n", // future regular Friday
	}
	tt, _ := importTestTimetable(t, "test_holiday_opts", feed)
	ctx := context.Background()

	cases := []struct {
		name         string
		sampleDay    time.Time
		skipHolidays bool
		allowPast    bool
		wantDate     string
		wantPast     bool
	}{
		{
			name:         "skipHolidays skips Christmas 20261225 and picks future regular Friday 20270108",
			sampleDay:    time.Date(2026, 12, 25, 12, 0, 0, 0, madrid),
			skipHolidays: true,
			allowPast:    true,
			wantDate:     "20270108",
			wantPast:     false,
		},
		{
			name:         "skipHolidays=false accepts holiday 20261225 as future match",
			sampleDay:    time.Date(2026, 12, 25, 12, 0, 0, 0, madrid),
			skipHolidays: false,
			allowPast:    false,
			wantDate:     "20261225",
			wantPast:     false,
		},
		{
			name:         "allowPast=false returns empty when only past dates exist",
			sampleDay:    time.Date(2027, 1, 15, 12, 0, 0, 0, madrid),
			skipHolidays: true,
			allowPast:    false,
			wantDate:     "",
			wantPast:     false,
		},
		{
			name:         "allowPast=true picks latest past non-holiday Friday",
			sampleDay:    time.Date(2027, 1, 15, 12, 0, 0, 0, madrid),
			skipHolidays: true,
			allowPast:    true,
			wantDate:     "20270108",
			wantPast:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotDate, gotPast := tt.findNearestMatchingCalendarDateOpts(ctx, "L1", "ST1", 0, tc.sampleDay, tc.skipHolidays, tc.allowPast)
			if gotDate != tc.wantDate || gotPast != tc.wantPast {
				t.Fatalf("got (%q, %v), want (%q, %v)", gotDate, gotPast, tc.wantDate, tc.wantPast)
			}
		})
	}
}

func TestBetterGencatScheduleCandidate(t *testing.T) {
	base := stopOverlapMetrics{matchedCount: 4, overlapRatio: 0.8, medianDistKm: 0.15}

	cases := []struct {
		name            string
		agencyMatch     bool
		m               stopOverlapMetrics
		code            string
		bestAgencyMatch bool
		bestM           stopOverlapMetrics
		bestCode        string
		want            bool
	}{
		{
			name:            "agency match beats non-match",
			agencyMatch:     true,
			m:               stopOverlapMetrics{matchedCount: 1, overlapRatio: 0.2, medianDistKm: 0.4},
			code:            "L9999",
			bestAgencyMatch: false,
			bestM:           base,
			bestCode:        "L0001",
			want:            true,
		},
		{
			name:            "higher overlapRatio wins",
			agencyMatch:     true,
			m:               stopOverlapMetrics{matchedCount: 4, overlapRatio: 0.9, medianDistKm: 0.3},
			code:            "L9999",
			bestAgencyMatch: true,
			bestM:           base,
			bestCode:        "L0001",
			want:            true,
		},
		{
			name:            "smaller medianDistKm breaks overlapRatio tie",
			agencyMatch:     true,
			m:               stopOverlapMetrics{matchedCount: 4, overlapRatio: 0.8, medianDistKm: 0.05},
			code:            "L9999",
			bestAgencyMatch: true,
			bestM:           base,
			bestCode:        "L0001",
			want:            true,
		},
		{
			name:            "larger medianDistKm loses overlapRatio tie",
			agencyMatch:     true,
			m:               stopOverlapMetrics{matchedCount: 4, overlapRatio: 0.8, medianDistKm: 0.25},
			code:            "L0001",
			bestAgencyMatch: true,
			bestM:           base,
			bestCode:        "L9999",
			want:            false,
		},
		{
			name:            "higher matchedCount breaks medianDistKm tie",
			agencyMatch:     true,
			m:               stopOverlapMetrics{matchedCount: 6, overlapRatio: 0.8, medianDistKm: 0.15},
			code:            "L9999",
			bestAgencyMatch: true,
			bestM:           base,
			bestCode:        "L0001",
			want:            true,
		},
		{
			name:            "lexicographically smaller code breaks complete tie",
			agencyMatch:     true,
			m:               base,
			code:            "L0100",
			bestAgencyMatch: true,
			bestM:           base,
			bestCode:        "L0200",
			want:            true,
		},
		{
			name:            "lexicographically larger code loses complete tie",
			agencyMatch:     true,
			m:               base,
			code:            "L0200",
			bestAgencyMatch: true,
			bestM:           base,
			bestCode:        "L0100",
			want:            false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := betterGencatScheduleCandidate(tc.agencyMatch, tc.m, tc.code, tc.bestAgencyMatch, tc.bestM, tc.bestCode); got != tc.want {
				t.Fatalf("betterGencatScheduleCandidate() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildMoventisGencatScheduleNoteOverridesAndReqStopID(t *testing.T) {
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid) // Wednesday -> wedStr = 20261125
	wedStr := "20261125"

	synth := &gcData{
		Services: map[string]gcService{
			"1": {Days: [7]int{1, 1, 1, 1, 1, 0, 0}, Start: "20260101", End: "20261231"},
			"2": {Days: [7]int{0, 0, 0, 0, 0, 1, 0}, Start: "20260101", End: "20261231"},
		},
		added:   map[string]map[string]bool{},
		removed: map[string]map[string]bool{},
		Lines: []gcLine{{
			Code:     "C-10",
			GtfsCode: "C10",
			Name:     "Mataró - Barcelona",
			Directions: []gcDir{{
				DirectionID: 0,
				Headsign:    "Barcelona",
				Stops: []gcStop{
					{ID: "ST_0", Code: "CODE_0", Name: "Mataró Estació", Lat: 41.53, Lon: 2.44},
					{ID: "ST_1", Code: "CODE_1", Name: "Vilassar", Lat: 41.50, Lon: 2.39},
					{ID: "ST_2", Code: "CODE_2", Name: "Barcelona", Lat: 41.39, Lon: 2.18},
				},
				Patterns: []gcPattern{{Trips: 3, Stops: []int{0, 1, 2}}},
				Trips: []gcTrip{
					// Runs normally on Wednesday.
					{Service: "1", Pattern: 0, Times: []string{"08:00:00", "08:15:00", "08:45:00"}},
					// Runs normally on Wednesday, but removed by NoteRemoved on wedStr.
					{Service: "1", Pattern: 0, Times: []string{"09:00:00", "09:15:00", "09:45:00"}, NoteRemoved: []string{wedStr}},
					// Saturday-only service, but added on wedStr by NoteAdded.
					{Service: "2", Pattern: 0, Times: []string{"10:00:00", "10:15:00", "10:45:00"}, NoteAdded: []string{wedStr}},
				},
			}},
		}},
	}

	prevLoaded := gcLoaded
	gcOnce.Do(func() {})
	gcLoaded = synth
	t.Cleanup(func() { gcLoaded = prevLoaded })

	info := operatorInfo{ID: movAgencyID, Name: "Moventis"}

	cases := []struct {
		name        string
		reqStopID   string
		wantStopID  string
		wantFirst   string
		wantLast    string
		wantWkCount float64
	}{
		{
			name:        "explicit reqStopID matches by stop ID with NoteAdded and NoteRemoved",
			reqStopID:   "ST_1",
			wantStopID:  "ST_1",
			wantFirst:   "08:15",
			wantLast:    "10:15",
			wantWkCount: 2, // 08:15 kept, 09:15 removed by NoteRemoved, 10:15 added by NoteAdded
		},
		{
			name:        "explicit reqStopID matches by stop Code",
			reqStopID:   "CODE_1",
			wantStopID:  "ST_1",
			wantFirst:   "08:15",
			wantLast:    "10:15",
			wantWkCount: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sched := buildMoventisGencatSchedule(info, "C-10", tc.reqStopID, now)
			if sched == nil {
				t.Fatal("buildMoventisGencatSchedule returned nil")
			}
			dirs := sched.Get("directions").([]any)
			dir0 := dirs[0].(*Obj)
			sel := dir0.Get("selectedStop").(*Obj)
			if sel.Str("id") != tc.wantStopID {
				t.Fatalf("selectedStop.id = %q, want %q", sel.Str("id"), tc.wantStopID)
			}
			wk := dir0.Get("days").(*Obj).Get("weekday").(*Obj)
			if wk.Num("count") != tc.wantWkCount || wk.Str("first") != tc.wantFirst || wk.Str("last") != tc.wantLast {
				t.Fatalf("weekday = count:%v first:%q last:%q, want count:%v first:%q last:%q",
					wk.Num("count"), wk.Str("first"), wk.Str("last"), tc.wantWkCount, tc.wantFirst, tc.wantLast)
			}
		})
	}
}

func TestHLineScheduleCacheEviction(t *testing.T) {
	lineScheduleCache.mu.Lock()
	origEntries := lineScheduleCache.entries
	lineScheduleCache.mu.Unlock()
	t.Cleanup(func() {
		lineScheduleCache.mu.Lock()
		lineScheduleCache.entries = origEntries
		lineScheduleCache.mu.Unlock()
	})

	s := newNetworkVehiclesTestServer(t, nil)

	t.Run("prunes expired entries when at capacity", func(t *testing.T) {
		staleAt := time.Now().Add(-2 * lineScheduleCacheTTL)
		freshAt := time.Now()
		lineScheduleCache.mu.Lock()
		lineScheduleCache.entries = make(map[string]lineScheduleCacheEntry, lineScheduleCacheMax)
		for i := 0; i < lineScheduleCacheMax-1; i++ {
			lineScheduleCache.entries[fmt.Sprintf("stale:%d", i)] = lineScheduleCacheEntry{at: staleAt, data: O("k", i)}
		}
		lineScheduleCache.entries["fresh:keep"] = lineScheduleCacheEntry{at: freshAt, data: O("k", "fresh")}
		lineScheduleCache.mu.Unlock()

		rec := serveReq(s, http.MethodGet, "/api/line/mataro:1/schedule", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}

		lineScheduleCache.mu.Lock()
		gotLen := len(lineScheduleCache.entries)
		_, freshKept := lineScheduleCache.entries["fresh:keep"]
		lineScheduleCache.mu.Unlock()
		if !freshKept || gotLen != 2 {
			t.Fatalf("after stale prune: len=%d freshKept=%v, want len=2 freshKept=true", gotLen, freshKept)
		}
	})

	t.Run("leaves out the oldest when all entries at capacity are still fresh", func(t *testing.T) {
		freshAt := time.Now()
		lineScheduleCache.mu.Lock()
		lineScheduleCache.entries = make(map[string]lineScheduleCacheEntry, lineScheduleCacheMax)
		for i := 0; i < lineScheduleCacheMax; i++ {
			lineScheduleCache.entries[fmt.Sprintf("fresh:%d", i)] = lineScheduleCacheEntry{at: freshAt.Add(time.Duration(i) * time.Millisecond), data: O("k", i)}
		}
		lineScheduleCache.mu.Unlock()

		rec := serveReq(s, http.MethodGet, "/api/line/mataro:1/schedule", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}

		lineScheduleCache.mu.Lock()
		gotLen := len(lineScheduleCache.entries)
		_, oldExists := lineScheduleCache.entries["fresh:0"]
		lineScheduleCache.mu.Unlock()
		if gotLen != lineScheduleCacheMax || oldExists {
			t.Fatalf("at capacity: len=%d oldExists=%v, want len=%d oldExists=false", gotLen, oldExists, lineScheduleCacheMax)
		}
	})
}

func TestHLineScheduleOmittedStopIDCacheAndLogs(t *testing.T) {
	lineScheduleCache.mu.Lock()
	origEntries := lineScheduleCache.entries
	lineScheduleCache.entries = map[string]lineScheduleCacheEntry{}
	lineScheduleCache.mu.Unlock()
	t.Cleanup(func() {
		lineScheduleCache.mu.Lock()
		lineScheduleCache.entries = origEntries
		lineScheduleCache.mu.Unlock()
	})

	gcOnce.Do(func() {})
	prevLoaded := gcLoaded
	gcLoaded = &gcData{
		Lines: []gcLine{
			{
				Code:     "mataro:1",
				GtfsCode: "mataro:1",
				Directions: []gcDir{
					{Stops: []gcStop{{ID: "S1", Code: "1001", Name: "Stop 1"}}},
				},
			},
		},
	}
	t.Cleanup(func() { gcLoaded = prevLoaded })

	var logBuf bytes.Buffer
	origLogOut := log.Default().Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origLogOut) })

	s := newOfflineAPITestServer(t, nil)

	// 1. Omitted stopId must cache under stopID="" and emit no crosswalk miss logs.
	recOmitted := serveReq(s, http.MethodGet, "/api/line/mataro:1/schedule", nil)
	if recOmitted.Code != http.StatusOK {
		t.Fatalf("omitted stopId status = %d, want 200; body=%s", recOmitted.Code, recOmitted.Body.String())
	}
	if strings.Contains(logBuf.String(), "stopId=undefined") || strings.Contains(logBuf.String(), "NO MATCH") {
		t.Fatalf("omitted stopId should not log crosswalk miss, got logs: %s", logBuf.String())
	}

	wantKey := "mataro:1\x00\x00" + time.Now().In(madrid).Format("2006-01-02")
	lineScheduleCache.mu.Lock()
	keysAfterOmitted := make([]string, 0, len(lineScheduleCache.entries))
	for k := range lineScheduleCache.entries {
		keysAfterOmitted = append(keysAfterOmitted, k)
	}
	_, hasEmptyKey := lineScheduleCache.entries[wantKey]
	lineScheduleCache.mu.Unlock()
	if !hasEmptyKey || len(keysAfterOmitted) != 1 {
		t.Fatalf("cache keys after omitted stopId = %q, want single key %q", keysAfterOmitted, wantKey)
	}

	// 2. Explicit stopId="" must hit the exact same cache entry (no second key created).
	recEmpty := serveReq(s, http.MethodGet, "/api/line/mataro:1/schedule?stopId=", nil)
	if recEmpty.Code != http.StatusOK {
		t.Fatalf("empty stopId status = %d, want 200; body=%s", recEmpty.Code, recEmpty.Body.String())
	}
	lineScheduleCache.mu.Lock()
	gotLen := len(lineScheduleCache.entries)
	lineScheduleCache.mu.Unlock()
	if gotLen != 1 {
		t.Fatalf("cache len after stopId=\"\" = %d, want 1 (shared cache key with omitted stopId)", gotLen)
	}
	if strings.Contains(logBuf.String(), "stopId=undefined") {
		t.Fatalf("unexpected stopId=undefined log: %s", logBuf.String())
	}
}

func TestMovSarbusCatalogTADClassificationAndZeroStopOmission(t *testing.T) {
	prevSarbus, hadSarbus := rtCatalog.Load(movSarbusAgencyID)
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	t.Cleanup(func() {
		if hadSarbus {
			rtCatalog.Store(movSarbusAgencyID, prevSarbus)
		} else {
			rtCatalog.Delete(movSarbusAgencyID)
		}
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
	})

	op := &rtCatalogOp{
		AgencyID: movSarbusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "L1", Name: "SANT CUGAT: MIRA-SOL - NUCLI", RouteIDs: []string{"24"}},
			{Code: "TAD LP", Name: "TRANSPORT A DEMANDA LES PLANES", RouteIDs: []string{"701"}},
			{Code: "TAD CT", Name: "TRANSPORT A DEMANDA CAN TRABAL", RouteIDs: []string{"702"}},
			{Code: "TAD CB", Name: "TRANSPORT A DEMANDA CAN BARATA", RouteIDs: []string{"703"}},
		},
		Profiles: map[string]*rtLineProfile{
			"L1":     {Code: "L1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "9072", Name: "Mira-sol", Lat: 41.47, Lon: 2.06}}}}},
			"TAD LP": {Code: "TAD LP", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "9101", Name: "Les Planes", Lat: 41.43, Lon: 2.09}}}}},
			"TAD CT": {Code: "TAD CT", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "9102", Name: "Can Trabal", Lat: 41.46, Lon: 2.08}}}}},
			// TAD CB intentionally has no stop profile (totalStops == 0).
		},
	}

	op = normalizeMovSarbusCatalog(op)
	if !op.Profiles["TAD LP"].IsOnDemandService || !op.Profiles["TAD CT"].IsOnDemandService {
		t.Fatalf("expected TAD LP and TAD CT to be marked IsOnDemandService=true")
	}
	if op.Profiles["L1"].IsOnDemandService {
		t.Fatalf("expected regular line L1 to keep IsOnDemandService=false")
	}

	rtCatalog.Store(movSarbusAgencyID, op)
	rtCatalog.Delete(movVallesAgencyID)

	catLines, catOps := railCatalog()
	seenRefs := map[string]bool{}
	for _, raw := range catLines {
		l := raw.(*Obj)
		if l.Str("agencyId") == movSarbusAgencyID {
			if l.Get("openable") != true {
				t.Fatalf("expected zero openable=false entries for moventis_sarbus, got %s", toJSON(l))
			}
			seenRefs[l.Str("lineRef")] = true
		}
	}
	if !seenRefs["moventis_sarbus:L1"] || !seenRefs["moventis_sarbus:TAD LP"] || !seenRefs["moventis_sarbus:TAD CT"] {
		t.Fatalf("missing expected moventis_sarbus routes in railCatalog: %+v", seenRefs)
	}
	if seenRefs["moventis_sarbus:TAD CB"] {
		t.Fatalf("expected zero-stop TAD CB to be omitted from /api/lines")
	}

	var sawOp bool
	for _, raw := range catOps {
		o := raw.(*Obj)
		if o.Str("id") == movSarbusAgencyID {
			sawOp = true
			if o.Str("realtime") != "predicted" || o.Str("positions") != "estimated" {
				t.Fatalf("unexpected moventis_sarbus operator telemetry: realtime=%q positions=%q", o.Str("realtime"), o.Str("positions"))
			}
			if !strings.Contains(o.Str("attribution"), "Vallès Occidental i Sant Cugat") || !strings.Contains(o.Str("attribution"), "font no oficial") {
				t.Fatalf("unexpected moventis_sarbus attribution: %q", o.Str("attribution"))
			}
		}
	}
	if !sawOp {
		t.Fatalf("expected moventis_sarbus operator in railCatalog")
	}
}

func TestRegionalHolidayScopeForCataloniaGTFSSchedules(t *testing.T) {
	prevData := holidaysData
	prevSummer := summerWindows
	holidayCacheM.Lock()
	holidayCache = map[int]map[string]bool{}
	regionalHolidayCache = map[int]map[string]bool{}
	holidayCacheM.Unlock()

	loadHolidays("../src/data/holidays.json")
	t.Cleanup(func() {
		holidaysData = prevData
		summerWindows = prevSummer
		holidayCacheM.Lock()
		holidayCache = map[int]map[string]bool{}
		regionalHolidayCache = map[int]map[string]bool{}
		holidayCacheM.Unlock()
	})

	firaMataro := time.Date(2027, time.May, 17, 12, 0, 0, 0, madrid)    // Monday, Mataró local holiday
	lesSantes := time.Date(2027, time.July, 27, 12, 0, 0, 0, madrid)    // Tuesday, Mataró local holiday
	diada := time.Date(2027, time.September, 11, 12, 0, 0, 0, madrid)   // Saturday, Catalonia regional holiday
	nadal := time.Date(2027, time.December, 25, 12, 0, 0, 0, madrid)    // Saturday, Catalonia regional holiday
	santJoan := time.Date(2027, time.June, 24, 12, 0, 0, 0, madrid)     // Thursday, Catalonia regional holiday
	totsSants := time.Date(2027, time.November, 1, 12, 0, 0, 0, madrid) // Monday, Catalonia regional holiday

	t.Run("day_type_mataro_vs_regional", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			day  time.Time
		}{
			{"Fira a Mataró (2027-05-17)", firaMataro},
			{"Les Santes (2027-07-27)", lesSantes},
		} {
			if got := todayScheduleDayType(tc.day); got != "sunday" {
				t.Errorf("%s: todayScheduleDayType = %q, want \"sunday\"", tc.name, got)
			}
			if got := resolveDayType(tc.day.UnixMilli()).DayType; got != "sunday" {
				t.Errorf("%s: resolveDayType.DayType = %q, want \"sunday\"", tc.name, got)
			}
			if got := todayRegionalScheduleDayType(tc.day); got != "weekday" {
				t.Errorf("%s: todayRegionalScheduleDayType = %q, want \"weekday\"", tc.name, got)
			}
		}

		for _, tc := range []struct {
			name string
			day  time.Time
		}{
			{"Diada (2027-09-11)", diada},
			{"Nadal (2027-12-25)", nadal},
			{"Sant Joan (2027-06-24)", santJoan},
			{"Tots Sants (2027-11-01)", totsSants},
		} {
			if got := todayScheduleDayType(tc.day); got != "sunday" {
				t.Errorf("%s: todayScheduleDayType = %q, want \"sunday\"", tc.name, got)
			}
			if got := resolveDayType(tc.day.UnixMilli()).DayType; got != "sunday" {
				t.Errorf("%s: resolveDayType.DayType = %q, want \"sunday\"", tc.name, got)
			}
			if got := todayRegionalScheduleDayType(tc.day); got != "sunday" {
				t.Errorf("%s: todayRegionalScheduleDayType = %q, want \"sunday\"", tc.name, got)
			}
		}
	})

	t.Run("weekday_probe_dates_keep_mataro_local_and_skip_regional", func(t *testing.T) {
		candsFira := candidateWeekdayDates(firaMataro)
		if len(candsFira) == 0 || candsFira[0].Format("20060102") != "20270517" {
			t.Fatalf("candidateWeekdayDates(2027-05-17) first = %v, want 20270517", candsFira)
		}
		candsSantes := candidateWeekdayDates(lesSantes)
		if len(candsSantes) == 0 || candsSantes[0].Format("20060102") != "20270727" {
			t.Fatalf("candidateWeekdayDates(2027-07-27) first = %v, want 20270727", candsSantes)
		}
		candsTotsSants := candidateWeekdayDates(totsSants)
		for _, d := range candsTotsSants {
			if d.Format("20060102") == "20271101" {
				t.Fatalf("candidateWeekdayDates(2027-11-01) included regional holiday 20271101: %v", candsTotsSants)
			}
		}

		// resolveWeekdayProbeDates shifts out-of-window weekdays back by weeks:
		// Mataró local holidays must be accepted; Catalonia regional holidays must be skipped.
		monAfterFira := time.Date(2027, time.May, 24, 12, 0, 0, 0, madrid)
		shiftedFira := resolveWeekdayProbeDates(monAfterFira, true, "20270521")
		if len(shiftedFira) == 0 || shiftedFira[0].Format("20060102") != "20270517" {
			t.Fatalf("resolveWeekdayProbeDates(2027-05-24, end=20270521) first = %v, want 20270517", shiftedFira)
		}
		tueAfterSantes := time.Date(2027, time.August, 3, 12, 0, 0, 0, madrid)
		shiftedSantes := resolveWeekdayProbeDates(tueAfterSantes, true, "20270730")
		if len(shiftedSantes) == 0 || shiftedSantes[0].Format("20060102") != "20270727" {
			t.Fatalf("resolveWeekdayProbeDates(2027-08-03, end=20270730) first = %v, want 20270727", shiftedSantes)
		}
		monAfterTotsSants := time.Date(2027, time.November, 8, 12, 0, 0, 0, madrid)
		shiftedTotsSants := resolveWeekdayProbeDates(monAfterTotsSants, true, "20271105")
		if len(shiftedTotsSants) == 0 || shiftedTotsSants[0].Format("20060102") != "20271025" {
			t.Fatalf("resolveWeekdayProbeDates(2027-11-08, end=20271105) first = %v, want 20271025 (skipping regional holiday 20271101)", shiftedTotsSants)
		}
	})

	t.Run("calendar_date_fallbacks_keep_mataro_local_and_skip_regional", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"A1,Regional Op,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
				"R1,A1,R1,Line R1,2\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"ST1,Origin,41.50,2.10,0,\n" +
				"ST2,End,41.51,2.11,0,\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"R1,SVC_ALL,T1,End,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T1,08:00:00,08:00:00,ST1,1\n" +
				"T1,08:15:00,08:15:00,ST2,2\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"SVC_ALL,0,0,0,0,0,0,0,20270101,20271231\n",
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"SVC_ALL,20270517,1\n" + // Monday, Fira a Mataró (local)
				"SVC_ALL,20270524,1\n" + // Monday, regular
				"SVC_ALL,20270727,1\n" + // Tuesday, Les Santes (local)
				"SVC_ALL,20270803,1\n" + // Tuesday, regular
				"SVC_ALL,20271101,1\n" + // Monday, Tots Sants (regional)
				"SVC_ALL,20271108,1\n", // Monday, regular
		}
		tt, _ := importTestTimetable(t, "test_regional_holiday_scope", feed)
		ctx := context.Background()

		// 1. findNearestMatchingCalendarDateOpts
		if got, past := tt.findNearestMatchingCalendarDateOpts(ctx, "R1", "ST1", 0, firaMataro, true, true); got != "20270517" || past {
			t.Errorf("findNearestMatchingCalendarDateOpts(2027-05-17) = (%q, %v), want (\"20270517\", false)", got, past)
		}
		if got, past := tt.findNearestMatchingCalendarDateOpts(ctx, "R1", "ST1", 0, lesSantes, true, true); got != "20270727" || past {
			t.Errorf("findNearestMatchingCalendarDateOpts(2027-07-27) = (%q, %v), want (\"20270727\", false)", got, past)
		}
		if got, past := tt.findNearestMatchingCalendarDateOpts(ctx, "R1", "ST1", 0, totsSants, true, true); got != "20271108" || past {
			t.Errorf("findNearestMatchingCalendarDateOpts(2027-11-01) = (%q, %v), want (\"20271108\", false)", got, past)
		}

		// 2. stopScheduleBatch.findNearestDateOpts
		batch, err := tt.loadStopScheduleBatch(ctx, "R1", "ST1", 0)
		if err != nil {
			t.Fatalf("loadStopScheduleBatch: %v", err)
		}
		if got, past := batch.findNearestDateOpts("20270517", time.Monday, true, true); got != "20270517" || past {
			t.Errorf("batch.findNearestDateOpts(20270517) = (%q, %v), want (\"20270517\", false)", got, past)
		}
		if got, past := batch.findNearestDateOpts("20270727", time.Tuesday, true, true); got != "20270727" || past {
			t.Errorf("batch.findNearestDateOpts(20270727) = (%q, %v), want (\"20270727\", false)", got, past)
		}
		if got, past := batch.findNearestDateOpts("20271101", time.Monday, true, true); got != "20271108" || past {
			t.Errorf("batch.findNearestDateOpts(20271101) = (%q, %v), want (\"20271108\", false)", got, past)
		}

		// 3. nearestMatchingCalendarDates (used by app/railplan.go)
		calDates := tt.activeCalendarDates(ctx)
		if got := nearestMatchingCalendarDates(calDates, time.Date(2027, time.May, 10, 12, 0, 0, 0, madrid), true, false, 1); !slices.Equal(got, []string{"20270517"}) {
			t.Errorf("nearestMatchingCalendarDates(2027-05-10) = %v, want [20270517]", got)
		}
		if got := nearestMatchingCalendarDates(calDates, time.Date(2027, time.July, 20, 12, 0, 0, 0, madrid), true, false, 1); !slices.Equal(got, []string{"20270727"}) {
			t.Errorf("nearestMatchingCalendarDates(2027-07-20) = %v, want [20270727]", got)
		}
		if got := nearestMatchingCalendarDates(calDates, time.Date(2027, time.October, 25, 12, 0, 0, 0, madrid), true, false, 1); !slices.Equal(got, []string{"20271108"}) {
			t.Errorf("nearestMatchingCalendarDates(2027-10-25) = %v, want [20271108] (skipping regional holiday 20271101)", got)
		}
	})

	t.Run("raildepartures_mode3_treats_mataro_local_holidays_as_weekdays", func(t *testing.T) {
		// Expired calendar_dates-only feed with:
		// - Regular Monday 20270322 (T_WD_MON) and regional holiday Monday 20270329 (Easter Monday, T_HOL_MON)
		// - Regular Tuesday 20261201 (T_WD_TUE) and regional holiday Tuesday 20261208 (Immaculada, T_HOL_TUE)
		// Because the holiday dates are more recent than the regular weekday dates,
		// Mode 3 picks T_WD_* only when skipHolidays=true (regular weekday) and
		// picks T_HOL_* only when skipHolidays=false (regional holiday).
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"A1,Regional Op,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
				"R1,A1,R1,Line R1,2\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"ST1,Origin,41.50,2.10,0,\n" +
				"ST2,End,41.51,2.11,0,\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"R1,SVC_WD_MON,T_WD_MON,WeekdayMon,0\n" +
				"R1,SVC_HOL_MON,T_HOL_MON,HolidayMon,0\n" +
				"R1,SVC_WD_TUE,T_WD_TUE,WeekdayTue,0\n" +
				"R1,SVC_HOL_TUE,T_HOL_TUE,HolidayTue,0\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T_WD_MON,09:00:00,09:00:00,ST1,1\n" +
				"T_WD_MON,09:15:00,09:15:00,ST2,2\n" +
				"T_HOL_MON,09:00:00,09:00:00,ST1,1\n" +
				"T_HOL_MON,09:15:00,09:15:00,ST2,2\n" +
				"T_WD_TUE,09:00:00,09:00:00,ST1,1\n" +
				"T_WD_TUE,09:15:00,09:15:00,ST2,2\n" +
				"T_HOL_TUE,09:00:00,09:00:00,ST1,1\n" +
				"T_HOL_TUE,09:15:00,09:15:00,ST2,2\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"SVC_WD_MON,0,0,0,0,0,0,0,20260101,20270331\n",
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"SVC_WD_MON,20270322,1\n" +
				"SVC_HOL_MON,20270329,1\n" +
				"SVC_WD_TUE,20261201,1\n" +
				"SVC_HOL_TUE,20261208,1\n",
		}
		tt, _ := importTestTimetable(t, "test_mode3_regional_holiday", feed)
		ctx := context.Background()

		// Fira a Mataró (2027-05-17, Monday): non-Mataró Mode 3 must skip regional holiday 20270329 and use weekday 20270322.
		depsFira, expired, err := tt.departuresWithStatus(ctx, "R1", "ST1", 0, time.Date(2027, time.May, 17, 8, 30, 0, 0, madrid))
		if err != nil || !expired || len(depsFira) != 1 || depsFira[0].TripID != "T_WD_MON" {
			t.Fatalf("Mode 3 on 2027-05-17 (Fira a Mataró): got deps=%+v expired=%v err=%v, want [T_WD_MON] expired=true", depsFira, expired, err)
		}

		// Les Santes (2027-07-27, Tuesday): non-Mataró Mode 3 must skip regional holiday 20261208 and use weekday 20261201.
		depsSantes, expired, err := tt.departuresWithStatus(ctx, "R1", "ST1", 0, time.Date(2027, time.July, 27, 8, 30, 0, 0, madrid))
		if err != nil || !expired || len(depsSantes) != 1 || depsSantes[0].TripID != "T_WD_TUE" {
			t.Fatalf("Mode 3 on 2027-07-27 (Les Santes): got deps=%+v expired=%v err=%v, want [T_WD_TUE] expired=true", depsSantes, expired, err)
		}

		// Tots Sants (2027-11-01, Monday, regional holiday): Mode 3 allows regional holiday match 20270329.
		depsTotsSants, expired, err := tt.departuresWithStatus(ctx, "R1", "ST1", 0, time.Date(2027, time.November, 1, 8, 30, 0, 0, madrid))
		if err != nil || !expired || len(depsTotsSants) != 1 || depsTotsSants[0].TripID != "T_HOL_MON" {
			t.Fatalf("Mode 3 on 2027-11-01 (Tots Sants): got deps=%+v expired=%v err=%v, want [T_HOL_MON] expired=true", depsTotsSants, expired, err)
		}
	})
}
