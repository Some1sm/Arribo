package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func insertStopVisitRow(t *testing.T, h *HistoryDB, agencyID string, ts float64, veh, lineCode, dir, stopName string, delay float64) {
	t.Helper()
	_, err := h.run(
		`INSERT INTO stop_visits (agency_id, mode, vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source)
		 VALUES (?, 'bus', ?, ?, ?, ?, ?, ?, ?, 1, 1, 'live')`,
		agencyID, veh, lineCode, dir, stopName, ts, ts, delay,
	)
	if err != nil {
		t.Fatalf("insert stop_visits: %v", err)
	}
}

func csvDataLineCount(csvText string) int {
	lines := strings.Split(strings.TrimRight(csvText, "\n"), "\n")
	if len(lines) <= 1 {
		return 0
	}
	return len(lines) - 1
}

func TestCsvExportDefaultFilteringAndRawAuditMode(t *testing.T) {
	ensureIncidentTestSchedules(t)
	h := newTestHistoryDB(t)

	stops0 := l1Stops(t, "0")
	stops1 := l1Stops(t, "1")
	if len(stops0) < 12 || len(stops1) < 4 {
		t.Fatalf("need >=12 dir0 stops and >=4 dir1 stops on L1, got %d/%d", len(stops0), len(stops1))
	}

	const minMs = 60_000.0
	dayBase := testDayBaseMs(1, 12) // yesterday 12:00 Madrid (inside revenue service)

	// 1) Genuine revenue-service row (should remain in default and raw modes).
	insertDelayRow(t, h, dayBase, "2601", "1", "L1", "0", stops0[1], 4)
	insertStopVisitRow(t, h, "mataro", dayBase, "2601", "L1", "0", stops0[1], 4)

	// 2) Depot stop anomaly.
	insertDelayRow(t, h, dayBase+5*minMs, "2602", "1", "L1", "0", "Cotxeres", 6)
	insertStopVisitRow(t, h, "mataro", dayBase+5*minMs, "2602", "L1", "0", "Cotxeres", 6)

	// 3) Night (outside revenue service: 03:00 Madrid).
	nightTs := testDayBaseMs(1, 3)
	insertDelayRow(t, h, nightTs, "2603", "1", "L1", "0", stops0[1], 5)
	insertStopVisitRow(t, h, "mataro", nightTs, "2603", "L1", "0", stops0[1], 5)

	// 4) Startup anomaly (>=10 min within first 30 min of L1 service).
	dayNumber, _ := madridClock(int64(dayBase))
	w := lineWindow("1", dayNumber)
	if w == nil {
		t.Fatal("expected L1 service window for yesterday")
	}
	midnightMs := dayBase - 12*3600*1000
	startupTs := midnightMs + (w.FirstDepartureSec+5*60)*1000
	insertDelayRow(t, h, startupTs, "2604", "1", "L1", "0", stops0[1], 14)
	insertStopVisitRow(t, h, "mataro", startupTs, "2604", "L1", "0", stops0[1], 14)

	// 5) Trip relink stretch (vehicle 2675): stale rows at +20 then drop to +1.
	tRel := dayBase + 30*minMs
	insertDelayRow(t, h, tRel, "2675", "1", "L1", "0", stops0[2], 20)
	insertDelayRow(t, h, tRel+2*minMs, "2675", "1", "L1", "0", stops0[3], 20)
	insertDelayRow(t, h, tRel+4*minMs, "2675", "1", "L1", "0", stops0[4], 1)
	insertStopVisitRow(t, h, "mataro", tRel, "2675", "L1", "0", stops0[2], 20)
	insertStopVisitRow(t, h, "mataro", tRel+4*minMs, "2675", "L1", "0", stops0[4], 1)

	// 6) Delay jump stretch (vehicle 2676): +1 -> +18 in 2 min.
	tJump := dayBase + 60*minMs
	insertDelayRow(t, h, tJump, "2676", "1", "L1", "0", stops0[1], 1)
	insertDelayRow(t, h, tJump+2*minMs, "2676", "1", "L1", "0", stops0[2], 18)
	insertDelayRow(t, h, tJump+4*minMs, "2676", "1", "L1", "0", stops0[3], 18)
	insertStopVisitRow(t, h, "mataro", tJump+2*minMs, "2676", "L1", "0", stops0[2], 18)

	// 7) Backward leg stretch (vehicle 2677): peak stop 10 then 5 stops back with frozen +20.
	tBack := dayBase + 90*minMs
	insertDelayRow(t, h, tBack, "2677", "1", "L1", "0", stops0[9], 20)
	insertDelayRow(t, h, tBack+2*minMs, "2677", "1", "L1", "0", stops0[10], 20)
	insertDelayRow(t, h, tBack+4*minMs, "2677", "1", "L1", "0", stops0[5], 20)
	insertDelayRow(t, h, tBack+6*minMs, "2677", "1", "L1", "0", stops0[4], 20)
	insertDelayRow(t, h, tBack+8*minMs, "2677", "1", "L1", "0", stops0[3], 20)
	insertStopVisitRow(t, h, "mataro", tBack+4*minMs, "2677", "L1", "0", stops0[5], 20)

	// 8) Deadhead return stretch (vehicle 2678).
	tDH := dayBase + 120*minMs
	insertDelayRow(t, h, tDH, "2678", "1", "L1", "0", stops0[5], 16)
	insertDelayRow(t, h, tDH+2*minMs, "2678", "1", "L1", "0", stops0[6], 16)
	insertDelayRow(t, h, tDH+4*minMs, "2678", "1", "L1", "0", stops0[8], 16)
	insertDelayRow(t, h, tDH+6*minMs, "2678", "1", "L1", "1", stops1[2], 30) // phantom deadhead
	insertDelayRow(t, h, tDH+8*minMs, "2678", "1", "L1", "0", stops0[0], 1)
	insertDelayRow(t, h, tDH+10*minMs, "2678", "1", "L1", "0", stops0[1], 1)
	insertDelayRow(t, h, tDH+12*minMs, "2678", "1", "L1", "0", stops0[2], 1)
	insertStopVisitRow(t, h, "mataro", tDH+6*minMs, "2678", "L1", "1", stops1[2], 30)

	// 9) Non-Mataró row (must be excluded in both default and raw modes).
	if _, err := h.run(
		`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime)
		 VALUES (?, 'FGC1', '1', 'L1', '0', 'FGC', 'fgc', 'Pl. Catalunya', 5, 1)`,
		dayBase+150*minMs,
	); err != nil {
		t.Fatalf("insert fgc delay_logs: %v", err)
	}
	insertStopVisitRow(t, h, "fgc", dayBase+150*minMs, "FGC1", "L1", "0", "Pl. Catalunya", 5)

	// Default filtered CSV exports.
	dlFiltered := h.exportDelayLogsCsv(168.0, 1.0, 100.0)
	if !dlFiltered.IsUndef("error") {
		t.Fatalf("exportDelayLogsCsv filtered error: %v", dlFiltered.Get("error"))
	}
	dlRaw := h.exportDelayLogsCsv(168.0, 1.0, 100.0, true)
	if !dlRaw.IsUndef("error") {
		t.Fatalf("exportDelayLogsCsv raw error: %v", dlRaw.Get("error"))
	}

	dlFilteredCsv := dlFiltered.Str("csv")
	dlRawCsv := dlRaw.Str("csv")
	if !strings.HasPrefix(dlFilteredCsv, delayLogsCsvHeader) || !strings.HasPrefix(dlRawCsv, delayLogsCsvHeader) {
		t.Fatalf("delay_logs CSV header mismatch")
	}
	// Default must omit depot, night, startup, relink stale, jump stale, backward leg, and deadhead phantom.
	for _, excluded := range []string{`"2602"`, `"2603"`, `"2604"`, `,"` + stops1[2] + `",30,`} {
		if strings.Contains(dlFilteredCsv, excluded) {
			t.Errorf("filtered delay_logs CSV should exclude %s:\n%s", excluded, dlFilteredCsv)
		}
	}
	if !strings.Contains(dlFilteredCsv, `"2601"`) {
		t.Errorf("filtered delay_logs CSV should keep genuine row 2601:\n%s", dlFilteredCsv)
	}
	if strings.Contains(dlRawCsv, `"FGC1"`) {
		t.Errorf("raw delay_logs CSV should still exclude non-Mataró agency FGC1")
	}
	for _, included := range []string{`"2601"`, `"2602"`, `"2603"`, `"2604"`, `"2675"`, `"2676"`, `"2677"`, `"2678"`} {
		if !strings.Contains(dlRawCsv, included) {
			t.Errorf("raw delay_logs CSV missing %s", included)
		}
	}
	if int(dlFiltered.Num("total")) != csvDataLineCount(dlFilteredCsv) {
		t.Errorf("filtered delay_logs total=%v != data lines=%d", dlFiltered.Num("total"), csvDataLineCount(dlFilteredCsv))
	}
	if int(dlRaw.Num("total")) != csvDataLineCount(dlRawCsv) {
		t.Errorf("raw delay_logs total=%v != data lines=%d", dlRaw.Num("total"), csvDataLineCount(dlRawCsv))
	}
	if !(dlFiltered.Num("total") < dlRaw.Num("total")) {
		t.Errorf("expected filtered delay_logs total (%v) < raw total (%v)", dlFiltered.Num("total"), dlRaw.Num("total"))
	}

	// Stop visits CSV: only 2601 and 2675 post-relink (+1) should survive default filtering (2 rows),
	// whereas raw mode has all 9 Mataró stop_visits rows.
	svFiltered := h.exportStopVisitsCsv(168.0, 1.0, 100.0)
	if !svFiltered.IsUndef("error") {
		t.Fatalf("exportStopVisitsCsv filtered error: %v", svFiltered.Get("error"))
	}
	svRaw := h.exportStopVisitsCsv(168.0, 1.0, 100.0, true)
	if !svRaw.IsUndef("error") {
		t.Fatalf("exportStopVisitsCsv raw error: %v", svRaw.Get("error"))
	}
	svFilteredCsv := svFiltered.Str("csv")
	svRawCsv := svRaw.Str("csv")
	if !strings.HasPrefix(svFilteredCsv, stopVisitsCsvHeader) || !strings.HasPrefix(svRawCsv, stopVisitsCsvHeader) {
		t.Fatalf("stop_visits CSV header mismatch")
	}
	for _, excluded := range []string{`"2602"`, `"2603"`, `"2604"`, `"2676"`, `"2677"`, `"2678"`, `,"` + stops0[2] + `",20,`} {
		if strings.Contains(svFilteredCsv, excluded) {
			t.Errorf("filtered stop_visits CSV should exclude %s:\n%s", excluded, svFilteredCsv)
		}
	}
	if svFiltered.Num("total") != 2 || csvDataLineCount(svFilteredCsv) != 2 {
		t.Errorf("filtered stop_visits total=%v lines=%d, want 2\n%s", svFiltered.Num("total"), csvDataLineCount(svFilteredCsv), svFilteredCsv)
	}
	if svRaw.Num("total") != 9 || csvDataLineCount(svRawCsv) != 9 {
		t.Errorf("raw stop_visits total=%v lines=%d, want 9", svRaw.Num("total"), csvDataLineCount(svRawCsv))
	}

	// Verify HTTP handler plumbing for all 4 routes, both default and ?raw=1.
	s := newTestServer(t, nil)
	var lastRaw any
	s.w.fr.setHistoryGateway(func(op string, args *Obj) (any, error) {
		lastRaw = args.Get("raw")
		switch op {
		case "exportDelayLogsCsv":
			return h.exportDelayLogsCsv(args.Get("hours"), args.Get("page"), 5.0, args.Get("raw")), nil
		case "exportStopVisitsCsv":
			return h.exportStopVisitsCsv(args.Get("hours"), args.Get("page"), 5.0, args.Get("raw")), nil
		default:
			t.Fatalf("unexpected op %q", op)
			return nil, nil
		}
	})

	routes := []struct {
		path      string
		which     string
		prefix    string
		wantFlt   string
		wantRaw   string
		wantPages string
	}{
		{"/api/analytics/export/csv", "exportCsv", "transit_delays_", jsString(dlFiltered.Num("total")), jsString(dlRaw.Num("total")), "5"},
		{"/api/retards/export/csv", "exportCsv", "transit_delays_", jsString(dlFiltered.Num("total")), jsString(dlRaw.Num("total")), "5"},
		{"/api/analytics/export/visits.csv", "exportVisitsCsv", "transit_stop_visits_", "2", "9", "2"},
		{"/api/retards/export/visits.csv", "exportVisitsCsv", "transit_stop_visits_", "2", "9", "2"},
	}
	for _, rt := range routes {
		resDef := runHandlerReq(t, s, http.MethodGet, rt.path+"?hours=168&page=1", nil, func(q *xreq, r *xres) error {
			return s.hCsv(q, r, rt.which, rt.prefix)
		})
		if resDef.status != http.StatusOK {
			t.Fatalf("%s default status=%d", rt.path, resDef.status)
		}
		if lastRaw != false {
			t.Errorf("%s default raw=%v, want false", rt.path, lastRaw)
		}
		if got := resDef.h.Get("X-Total-Rows"); got != rt.wantFlt {
			t.Errorf("%s default X-Total-Rows=%q, want %q", rt.path, got, rt.wantFlt)
		}
		if got := resDef.h.Get("Content-Type"); got != "text/csv; charset=utf-8" {
			t.Errorf("%s Content-Type=%q", rt.path, got)
		}
		if got := resDef.h.Get("Content-Disposition"); !strings.Contains(got, rt.prefix+"168h_p1.csv") {
			t.Errorf("%s Content-Disposition=%q", rt.path, got)
		}

		resRaw := runHandlerReq(t, s, http.MethodGet, rt.path+"?hours=168&page=1&raw=1", nil, func(q *xreq, r *xres) error {
			return s.hCsv(q, r, rt.which, rt.prefix)
		})
		if resRaw.status != http.StatusOK {
			t.Fatalf("%s raw=1 status=%d", rt.path, resRaw.status)
		}
		if lastRaw != true {
			t.Errorf("%s raw=1 raw=%v, want true", rt.path, lastRaw)
		}
		if got := resRaw.h.Get("X-Total-Rows"); got != rt.wantRaw {
			t.Errorf("%s raw=1 X-Total-Rows=%q, want %q", rt.path, got, rt.wantRaw)
		}
		if got := resRaw.h.Get("X-Pages"); got != rt.wantPages {
			t.Errorf("%s raw=1 X-Pages=%q, want %q", rt.path, got, rt.wantPages)
		}
	}
}

func TestIncidentClusteringExcludesDelayJumpFromCounts(t *testing.T) {
	ensureIncidentTestSchedules(t)
	h := newTestHistoryDB(t)
	stops0 := l1Stops(t, "0")
	const minMs = 60_000.0
	base := testDayBaseMs(1, 13)

	// 1) One genuine moving incident (2 stops, +12 min).
	insertDelayRow(t, h, base, "2610", "1", "L1", "0", stops0[1], 12)
	insertDelayRow(t, h, base+2*minMs, "2610", "1", "L1", "0", stops0[2], 12)

	// 2) One genuine stationary incident (1 stop, +8 min).
	insertDelayRow(t, h, base+20*minMs, "2611", "1", "L1", "0", stops0[3], 8)

	// 3) Multi-stop delay_jump stretch (vehicle 2676): +1 -> +20 across 2 stops.
	// Without jumpIdx filtering, this would inflate movingCount to 2.
	tJumpMove := base + 40*minMs
	insertDelayRow(t, h, tJumpMove, "2676", "1", "L1", "0", stops0[1], 1)
	insertDelayRow(t, h, tJumpMove+2*minMs, "2676", "1", "L1", "0", stops0[2], 20)
	insertDelayRow(t, h, tJumpMove+4*minMs, "2676", "1", "L1", "0", stops0[3], 20)

	// 4) Single-stop delay_jump stretch (vehicle 2679): +1 -> +19 at 1 stop.
	// Without jumpIdx filtering, this would inflate stationaryCount to 2.
	tJumpStat := base + 70*minMs
	insertDelayRow(t, h, tJumpStat, "2679", "1", "L1", "0", stops0[4], 1)
	insertDelayRow(t, h, tJumpStat+2*minMs, "2679", "1", "L1", "0", stops0[5], 19)

	res := h.getDelayIncidents(O("lineCode", "L1", "hours", 168.0, "minDelay", 5.0))
	summary := asObj(res.Get("summary"))
	if summary.Num("delayJumps") < 2 {
		t.Fatalf("expected delayJumps >= 2, got %v", summary.Num("delayJumps"))
	}
	if summary.Num("movingCount") != 1 {
		t.Errorf("movingCount = %v, want 1 (delay_jump must be excluded)", summary.Num("movingCount"))
	}
	if summary.Num("stationaryCount") != 1 {
		t.Errorf("stationaryCount = %v, want 1 (delay_jump must be excluded)", summary.Num("stationaryCount"))
	}
	for _, raw := range res.Arr("incidentTrips") {
		trip := asObj(raw)
		if v := trip.Str("vehicleId"); v == "2676" || v == "2679" {
			t.Errorf("delay_jump vehicle %s leaked into incidentTrips: %s", v, toJSON(trip))
		}
	}
}

func TestSingleLineServiceFilterMatchesPrefixedUnprefixedAndMataroOnly(t *testing.T) {
	ensureIncidentTestSchedules(t)
	h := newTestHistoryDB(t)
	stops0 := l1Stops(t, "0")
	const minMs = 60_000.0
	base := testDayBaseMs(1, 14)

	// 1) Mataró L1 (prefixed) genuine row + trip relink stretch.
	insertDelayRow(t, h, base, "2620", "1", "L1", "0", stops0[1], 3)
	insertStopVisitRow(t, h, "mataro", base, "2620", "L1", "0", stops0[1], 3)

	tRel := base + 10*minMs
	insertDelayRow(t, h, tRel, "2621", "1", "L1", "0", stops0[2], 22)
	insertDelayRow(t, h, tRel+2*minMs, "2621", "1", "L1", "0", stops0[3], 22)
	insertDelayRow(t, h, tRel+4*minMs, "2621", "1", "L1", "0", stops0[4], 1)
	insertStopVisitRow(t, h, "mataro", tRel, "2621", "L1", "0", stops0[2], 22)

	// 2) Mataró "1" (unprefixed) genuine row + delay jump stretch.
	insertDelayRow(t, h, base+30*minMs, "2622", "1", "1", "0", stops0[1], 2)
	insertStopVisitRow(t, h, "mataro", base+30*minMs, "2622", "1", "0", stops0[1], 2)

	tJump := base + 40*minMs
	insertDelayRow(t, h, tJump, "2623", "1", "1", "0", stops0[1], 1)
	insertDelayRow(t, h, tJump+2*minMs, "2623", "1", "1", "0", stops0[2], 19)
	insertDelayRow(t, h, tJump+4*minMs, "2623", "1", "1", "0", stops0[3], 19)
	insertStopVisitRow(t, h, "mataro", tJump+2*minMs, "2623", "1", "0", stops0[2], 19)

	// 3) Non-Mataró (FGC) row on L1 at depot stop — must be ignored by Mataró single-line serviceFilter.
	if _, err := h.run(
		`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime)
		 VALUES (?, 'FGC9', '1', 'L1', '0', 'FGC', 'fgc', 'Cotxeres', 15, 1)`,
		base+60*minMs,
	); err != nil {
		t.Fatalf("insert fgc delay_logs: %v", err)
	}
	insertStopVisitRow(t, h, "fgc", base+60*minMs, "FGC9", "L1", "0", "Cotxeres", 15)

	since := base - 3600*1000
	until := float64(nowMs())

	collectExcluded := func(lineCode string) (logIDs, visitIDs []float64) {
		rdr, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader: %v", err)
		}
		defer rdr.close()
		sf, err := rdr.serviceFilter(serviceFilterOpts{since: since, until: until, lineCode: lineCode})
		if err != nil {
			t.Fatalf("serviceFilter(%q): %v", lineCode, err)
		}
		if sf.logs == "" || sf.visits == "" {
			t.Fatalf("serviceFilter(%q) returned empty SQL clauses", lineCode)
		}
		// Inspect temp.excluded_logs and temp.excluded_visits directly.
		lRows, err := rdr.all(`SELECT d.id, d.agency_id, d.line_code, d.vehicle_id FROM delay_logs d WHERE d.id IN (SELECT id FROM temp.excluded_logs) ORDER BY d.id`)
		if err != nil {
			t.Fatalf("query excluded_logs: %v", err)
		}
		for _, r := range lRows {
			if r.Str("agency_id") != "mataro" {
				t.Errorf("serviceFilter(%q) excluded non-Mataró delay_logs row: %s", lineCode, toJSON(r))
			}
			logIDs = append(logIDs, r.Num("id"))
		}
		vRows, err := rdr.all(`SELECT v.id, v.agency_id, v.line_code, v.vehicle_id FROM stop_visits v WHERE v.id IN (SELECT id FROM temp.excluded_visits) ORDER BY v.id`)
		if err != nil {
			t.Fatalf("query excluded_visits: %v", err)
		}
		for _, r := range vRows {
			if r.Str("agency_id") != "mataro" {
				t.Errorf("serviceFilter(%q) excluded non-Mataró stop_visits row: %s", lineCode, toJSON(r))
			}
			visitIDs = append(visitIDs, r.Num("id"))
		}
		return logIDs, visitIDs
	}

	logsWithL, visitsWithL := collectExcluded("L1")
	logsNoL, visitsNoL := collectExcluded("1")

	// Both "L1" and "1" should exclude the 2 relink stale logs (2621) + 2 jump stale logs (2623) = 4 logs,
	// and the 1 relink visit (2621) + 1 jump visit (2623) = 2 visits.
	if len(logsWithL) != 4 || len(logsNoL) != 4 {
		t.Fatalf("excluded delay_logs count: L1=%d, 1=%d, want 4", len(logsWithL), len(logsNoL))
	}
	if len(visitsWithL) != 2 || len(visitsNoL) != 2 {
		t.Fatalf("excluded stop_visits count: L1=%d, 1=%d, want 2", len(visitsWithL), len(visitsNoL))
	}
	for i := range logsWithL {
		if logsWithL[i] != logsNoL[i] {
			t.Errorf("excluded delay_logs mismatch at %d: L1=%v vs 1=%v", i, logsWithL[i], logsNoL[i])
		}
	}
	for i := range visitsWithL {
		if visitsWithL[i] != visitsNoL[i] {
			t.Errorf("excluded stop_visits mismatch at %d: L1=%v vs 1=%v", i, visitsWithL[i], visitsNoL[i])
		}
	}
}

func seedMultiPageCsvFixture(t *testing.T, h *HistoryDB) {
	t.Helper()
	ensureIncidentTestSchedules(t)
	stops0 := l1Stops(t, "0")
	stops1 := l1Stops(t, "1")
	const minMs = 60_000.0
	dayBase := testDayBaseMs(1, 10) // yesterday 10:00 Madrid (inside revenue service)

	// 10 genuine revenue-service delay_logs & 6 genuine stop_visits so pagination spans multiple pages.
	for i := 0; i < 10; i++ {
		ts := dayBase + float64(i)*3*minMs
		veh := fmt.Sprintf("260%d", i%5)
		stop := stops0[1+(i%4)]
		insertDelayRow(t, h, ts, veh, "1", "L1", "0", stop, float64(1+(i%4)))
		if i < 6 {
			insertStopVisitRow(t, h, "mataro", ts, veh, "L1", "0", stop, float64(1+(i%4)))
		}
	}

	// Depot anomaly.
	insertDelayRow(t, h, dayBase+40*minMs, "2611", "1", "L1", "0", "Cotxeres", 6)
	insertStopVisitRow(t, h, "mataro", dayBase+40*minMs, "2611", "L1", "0", "Cotxeres", 6)

	// Night anomaly (03:00 Madrid).
	nightTs := testDayBaseMs(1, 3)
	insertDelayRow(t, h, nightTs, "2612", "1", "L1", "0", stops0[1], 5)
	insertStopVisitRow(t, h, "mataro", nightTs, "2612", "L1", "0", stops0[1], 5)

	// Trip relink stretch (vehicle 2675): stale rows at +20 then drop to +1.
	tRel := dayBase + 60*minMs
	insertDelayRow(t, h, tRel, "2675", "1", "L1", "0", stops0[2], 20)
	insertDelayRow(t, h, tRel+2*minMs, "2675", "1", "L1", "0", stops0[3], 20)
	insertDelayRow(t, h, tRel+4*minMs, "2675", "1", "L1", "0", stops0[4], 1)
	insertStopVisitRow(t, h, "mataro", tRel, "2675", "L1", "0", stops0[2], 20)
	insertStopVisitRow(t, h, "mataro", tRel+4*minMs, "2675", "L1", "0", stops0[4], 1)

	// Delay jump stretch (vehicle 2676): +1 -> +18 in 2 min.
	tJump := dayBase + 90*minMs
	insertDelayRow(t, h, tJump, "2676", "1", "L1", "0", stops0[1], 1)
	insertDelayRow(t, h, tJump+2*minMs, "2676", "1", "L1", "0", stops0[2], 18)
	insertDelayRow(t, h, tJump+4*minMs, "2676", "1", "L1", "0", stops0[3], 18)
	insertStopVisitRow(t, h, "mataro", tJump+2*minMs, "2676", "L1", "0", stops0[2], 18)

	// Deadhead return stretch (vehicle 2678).
	tDH := dayBase + 120*minMs
	insertDelayRow(t, h, tDH, "2678", "1", "L1", "0", stops0[5], 16)
	insertDelayRow(t, h, tDH+2*minMs, "2678", "1", "L1", "0", stops0[6], 16)
	insertDelayRow(t, h, tDH+4*minMs, "2678", "1", "L1", "0", stops0[8], 16)
	insertDelayRow(t, h, tDH+6*minMs, "2678", "1", "L1", "1", stops1[2], 30)
	insertDelayRow(t, h, tDH+8*minMs, "2678", "1", "L1", "0", stops0[0], 1)
	insertDelayRow(t, h, tDH+10*minMs, "2678", "1", "L1", "0", stops0[1], 1)
	insertDelayRow(t, h, tDH+12*minMs, "2678", "1", "L1", "0", stops0[2], 1)
	insertStopVisitRow(t, h, "mataro", tDH+6*minMs, "2678", "L1", "1", stops1[2], 30)
}

func TestCsvExportPhantomSnapshotCacheMultiPageParityAndSQLCounts(t *testing.T) {
	h := newTestHistoryDB(t)
	seedMultiPageCsvFixture(t, h)

	// Capture uncached reference outputs for 4 pages of delay_logs (pageSize=5)
	// and 3 pages of stop_visits (pageSize=3) by clearing cache before each call.
	clearSnapCache := func() {
		h.csvSnapMu.Lock()
		h.csvSnaps = nil
		h.readerSnaps = nil
		h.csvSnapMu.Unlock()
	}

	const hours = 168.0
	uncachedLogs := make([]*Obj, 4)
	for p := 1; p <= 4; p++ {
		clearSnapCache()
		uncachedLogs[p-1] = h.exportDelayLogsCsv(hours, float64(p), 5.0)
		if !uncachedLogs[p-1].IsUndef("error") {
			t.Fatalf("uncached delay_logs page %d error: %v", p, uncachedLogs[p-1].Get("error"))
		}
	}
	uncachedVisits := make([]*Obj, 3)
	for p := 1; p <= 3; p++ {
		clearSnapCache()
		uncachedVisits[p-1] = h.exportStopVisitsCsv(hours, float64(p), 3.0)
		if !uncachedVisits[p-1].IsUndef("error") {
			t.Fatalf("uncached stop_visits page %d error: %v", p, uncachedVisits[p-1].Get("error"))
		}
	}

	// Now run cached multi-page exports across BOTH tables with queryHook counting SQL ops.
	clearSnapCache()
	var phantomRuns, countRuns, totalSQL atomic.Int64
	h.queryHook = func(q string) {
		totalSQL.Add(1)
		if strings.Contains(q, "INDEXED BY idx_delay_veh_cover") && strings.Contains(q, "ORDER BY vehicle_id, timestamp, id") {
			phantomRuns.Add(1)
		}
		if strings.Contains(q, "SELECT COUNT(*) as total") {
			countRuns.Add(1)
		}
	}
	defer func() { h.queryHook = nil }()

	// Page 1..4 of delay_logs.
	for p := 1; p <= 4; p++ {
		beforePhantom := phantomRuns.Load()
		beforeCount := countRuns.Load()
		got := h.exportDelayLogsCsv(hours, float64(p), 5.0)
		if !got.IsUndef("error") {
			t.Fatalf("cached delay_logs page %d error: %v", p, got.Get("error"))
		}
		if got.Str("csv") != uncachedLogs[p-1].Str("csv") {
			t.Errorf("delay_logs page %d CSV mismatch:\ngot:\n%s\nwant:\n%s", p, got.Str("csv"), uncachedLogs[p-1].Str("csv"))
		}
		if got.Num("total") != uncachedLogs[p-1].Num("total") || got.Num("totalPages") != uncachedLogs[p-1].Num("totalPages") {
			t.Errorf("delay_logs page %d meta mismatch: got total=%v pages=%v, want total=%v pages=%v",
				p, got.Num("total"), got.Num("totalPages"), uncachedLogs[p-1].Num("total"), uncachedLogs[p-1].Num("totalPages"))
		}
		// Warm pages repopulate temp.excluded_logs from cached excludedIDs after dbReader.close()
		// drops temp tables, without re-running findPhantomStretches or COUNT(*).
		if p >= 2 && (phantomRuns.Load() != beforePhantom || countRuns.Load() != beforeCount) {
			t.Errorf("delay_logs warm page %d unexpectedly re-ran phantom/count queries", p)
		}
	}

	// Page 1..3 of stop_visits for the same hoursBack should reuse findPhantomStretches!
	for p := 1; p <= 3; p++ {
		beforePhantom := phantomRuns.Load()
		beforeCount := countRuns.Load()
		got := h.exportStopVisitsCsv(hours, float64(p), 3.0)
		if !got.IsUndef("error") {
			t.Fatalf("cached stop_visits page %d error: %v", p, got.Get("error"))
		}
		if got.Str("csv") != uncachedVisits[p-1].Str("csv") {
			t.Errorf("stop_visits page %d CSV mismatch:\ngot:\n%s\nwant:\n%s", p, got.Str("csv"), uncachedVisits[p-1].Str("csv"))
		}
		if got.Num("total") != uncachedVisits[p-1].Num("total") || got.Num("totalPages") != uncachedVisits[p-1].Num("totalPages") {
			t.Errorf("stop_visits page %d meta mismatch: got total=%v pages=%v, want total=%v pages=%v",
				p, got.Num("total"), got.Num("totalPages"), uncachedVisits[p-1].Num("total"), uncachedVisits[p-1].Num("totalPages"))
		}
		if p >= 2 && (phantomRuns.Load() != beforePhantom || countRuns.Load() != beforeCount) {
			t.Errorf("stop_visits warm page %d unexpectedly re-ran phantom/count queries", p)
		}
	}

	if got := phantomRuns.Load(); got != 1 {
		t.Errorf("findPhantomStretches ran %d times across 7 pages of both tables, want 1", got)
	}
	if got := countRuns.Load(); got != 2 {
		t.Errorf("COUNT(*) ran %d times (once per table), want 2", got)
	}

	// Simulate another caller running serviceFilter on the pooled reader connection,
	// overwriting temp.excluded_logs with a different scope.
	rdr, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	if _, err := rdr.serviceFilter(serviceFilterOpts{
		since:    float64(nowMs()) - 3600*1000,
		until:    float64(nowMs()),
		lineCode: "L2",
		tables:   []string{"logs"},
	}); err != nil {
		rdr.close()
		t.Fatalf("serviceFilter: %v", err)
	}
	rdr.close()

	// Next CSV page must detect the invalidated connection generation, repopulate temp.excluded_logs
	// from cached IDs (without re-running findPhantomStretches), and match uncached parity.
	phantomBefore := phantomRuns.Load()
	afterOverwrite := h.exportDelayLogsCsv(hours, 2.0, 5.0)
	if afterOverwrite.Str("csv") != uncachedLogs[1].Str("csv") {
		t.Errorf("delay_logs page 2 after pooled serviceFilter overwrite did not match uncached parity")
	}
	if phantomRuns.Load() != phantomBefore {
		t.Errorf("expected repopulation from cached excludedIDs without re-running findPhantomStretches")
	}

	// Memory-cap fallback: set csvSnapMaxIDs=1 so excludedIDs exceeds cap, forcing setRelinkWindows + serviceFilter fallback.
	clearSnapCache()
	h.csvSnapMaxIDs = 1
	phantomRuns.Store(0)
	fb1 := h.exportDelayLogsCsv(hours, 1.0, 5.0)
	fb2 := h.exportDelayLogsCsv(hours, 2.0, 5.0)
	if fb1.Str("csv") != uncachedLogs[0].Str("csv") || fb2.Str("csv") != uncachedLogs[1].Str("csv") {
		t.Errorf("memory-cap fallback CSV mismatch")
	}
	if got := phantomRuns.Load(); got != 1 {
		t.Errorf("memory-cap fallback ran findPhantomStretches %d times, want 1", got)
	}
	h.csvSnapMaxIDs = 0

	// TTL expiry test.
	clearSnapCache()
	h.csvSnapTTL = 25 * time.Millisecond
	phantomRuns.Store(0)
	_ = h.exportDelayLogsCsv(hours, 1.0, 5.0)
	time.Sleep(40 * time.Millisecond)
	_ = h.exportDelayLogsCsv(hours, 1.0, 5.0)
	if got := phantomRuns.Load(); got != 2 {
		t.Errorf("TTL expiry: findPhantomStretches ran %d times, want 2", got)
	}
	h.csvSnapTTL = 0

	// Entry cap eviction test (cap = 8).
	clearSnapCache()
	for i := 1; i <= csvFilterCacheMaxEntries+3; i++ {
		_ = h.exportDelayLogsCsv(float64(i*12), 1.0, 5.0)
	}
	h.csvSnapMu.Lock()
	cacheLen := len(h.csvSnaps)
	h.csvSnapMu.Unlock()
	if cacheLen > csvFilterCacheMaxEntries {
		t.Errorf("csvSnaps len=%d exceeds cap %d", cacheLen, csvFilterCacheMaxEntries)
	}

	// Closing HistoryDB clears cached snapshots and reader connection state.
	h.close()
	h.csvSnapMu.Lock()
	snapsNil := h.csvSnaps == nil && h.csvSnapFlights == nil && h.readerSnaps == nil
	h.csvSnapMu.Unlock()
	if !snapsNil {
		t.Errorf("expected HistoryDB.close to clear csvSnaps, csvSnapFlights, and readerSnaps")
	}
}

func TestHCsvConcurrentSingleflightDeduplication(t *testing.T) {
	s := newTestServer(t, nil)

	var totalCalls atomic.Int64
	var sameKeyCalls atomic.Int64
	started := make(chan struct{}, 10)
	release := make(chan struct{})

	s.w.fr.setHistoryGateway(func(op string, args *Obj) (any, error) {
		totalCalls.Add(1)
		hrs := jsNumber(args.Get("hours"))
		pg := jsNumber(args.Get("page"))
		raw := truthy(args.Get("raw"))
		if op == "exportDelayLogsCsv" && hrs == 48 && pg == 1 && !raw {
			sameKeyCalls.Add(1)
			started <- struct{}{}
			<-release
		}
		body := delayLogsCsvHeader + fmt.Sprintf("\"2026-10-01 12:00:00\",\"2601\",\"L1\",\"0\",\"Mataro\",\"Stop\",2,\"12:00\",\"12:02\",\"live\",1\n")
		if op == "exportStopVisitsCsv" {
			body = stopVisitsCsvHeader
		}
		return O("csv", body, "total", 1.0, "page", pg, "totalPages", 1.0), nil
	})

	runConcurrent := func(target, which, prefix string) *xres {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		pathname, rawQuery, _ := splitTarget(target)
		q := &xreq{
			r:        req,
			method:   http.MethodGet,
			url:      target,
			pathname: pathname,
			query:    parseQuery(rawQuery),
			params:   O(),
		}
		res := newXres(httptest.NewRecorder(), q)
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		if err := s.hCsv(q, res, which, prefix); err != nil {
			t.Errorf("hCsv(%s) error: %v", target, err)
		}
		return res
	}

	const dupCount = 5
	results := make([]*xres, dupCount)
	var wg sync.WaitGroup
	for i := 0; i < dupCount; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[idx] = runConcurrent("/api/analytics/export/csv?hours=48&page=1", "exportCsv", "transit_delays_")
		}()
	}

	// Wait until the single gateway call for (exportCsv, 48, 1, false) is in flight.
	<-started
	// Give the remaining duplicate goroutines time to join the in-flight request.
	time.Sleep(30 * time.Millisecond)

	// Distinct keys (page=2, raw=1, visits) should execute independently without waiting on the blocked flight.
	resP2 := runConcurrent("/api/analytics/export/csv?hours=48&page=2", "exportCsv", "transit_delays_")
	resRaw := runConcurrent("/api/analytics/export/csv?hours=48&page=1&raw=1", "exportCsv", "transit_delays_")
	resVisits := runConcurrent("/api/analytics/export/visits.csv?hours=48&page=1", "exportVisitsCsv", "transit_stop_visits_")
	if resP2.status != http.StatusOK || resRaw.status != http.StatusOK || resVisits.status != http.StatusOK {
		t.Fatalf("distinct-key requests failed: p2=%d raw=%d visits=%d", resP2.status, resRaw.status, resVisits.status)
	}

	close(release)
	wg.Wait()

	if got := sameKeyCalls.Load(); got != 1 {
		t.Errorf("identical concurrent hCsv requests triggered %d gateway calls, want 1", got)
	}
	if got := totalCalls.Load(); got != 4 {
		t.Errorf("total gateway calls = %d, want 4 (1 coalesced + 3 distinct keys)", got)
	}
	for i, res := range results {
		if res.status != http.StatusOK {
			t.Errorf("duplicate caller %d status=%d, want 200", i, res.status)
		}
		if got := res.h.Get("Content-Type"); got != "text/csv; charset=utf-8" {
			t.Errorf("duplicate caller %d Content-Type=%q", i, got)
		}
		if got := res.h.Get("X-Total-Rows"); got != "1" {
			t.Errorf("duplicate caller %d X-Total-Rows=%q, want 1", i, got)
		}
		if got := res.h.Get("X-Page"); got != "1" {
			t.Errorf("duplicate caller %d X-Page=%q, want 1", i, got)
		}
		if got := res.h.Get("X-Pages"); got != "1" {
			t.Errorf("duplicate caller %d X-Pages=%q, want 1", i, got)
		}
		if !strings.Contains(res.h.Get("Content-Disposition"), "transit_delays_48h_p1.csv") {
			t.Errorf("duplicate caller %d Content-Disposition=%q", i, res.h.Get("Content-Disposition"))
		}
		if string(res.body) != string(results[0].body) {
			t.Errorf("duplicate caller %d body mismatch", i)
		}
	}
}

func BenchmarkCsvExportMultiPageFiltered(b *testing.B) {
	b.Setenv("DB_PATH", filepath.Join(b.TempDir(), "bench.db"))
	h := newHistoryDB()
	if !h.init() {
		b.Fatal("HistoryDB init failed")
	}
	b.Cleanup(func() { h.close() })
	ensureIncidentTestSchedules(b)
	ds := getDirectionSchedule("1", "0", "weekday", "")
	if ds == nil || len(ds.Stops) < 10 {
		b.Fatal("expected L1 weekday schedule for dir 0")
	}
	stops0 := make([]string, len(ds.Stops))
	for i, s := range ds.Stops {
		stops0[i] = strOr(s.Raw.Get("name"), "")
	}
	dayBase := testDayBaseMs(1, 8)

	// Seed 2,000 delay_logs rows including periodic relink stretches and depot anomalies.
	if err := h.exec("BEGIN"); err != nil {
		b.Fatalf("BEGIN: %v", err)
	}
	for i := 0; i < 2000; i++ {
		ts := dayBase + float64(i)*15_000
		veh := fmt.Sprintf("26%02d", i%20)
		stop := stops0[1+(i%6)]
		delay := float64(i % 7)
		if i%50 == 0 {
			stop = "Cotxeres"
		} else if i%40 == 1 || i%40 == 2 {
			delay = 22
		} else if i%40 == 3 {
			delay = 1
		}
		if _, err := h.run(
			`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime)
			 VALUES (?, ?, '1', 'L1', '0', 'Mataró Bus', 'mataro', ?, ?, 1)`,
			ts, veh, stop, delay,
		); err != nil {
			b.Fatalf("seed delay_logs: %v", err)
		}
	}
	if err := h.exec("COMMIT"); err != nil {
		b.Fatalf("COMMIT: %v", err)
	}

	clearSnapCache := func() {
		h.csvSnapMu.Lock()
		h.csvSnaps = nil
		h.readerSnaps = nil
		h.csvSnapMu.Unlock()
	}

	b.Run("Uncached4Pages", func(b *testing.B) {
		var sqlOps atomic.Int64
		h.queryHook = func(string) { sqlOps.Add(1) }
		defer func() { h.queryHook = nil }()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			for p := 1; p <= 4; p++ {
				clearSnapCache()
				res := h.exportDelayLogsCsv(168.0, float64(p), 100.0)
				if !res.IsUndef("error") {
					b.Fatalf("export error: %v", res.Get("error"))
				}
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(sqlOps.Load())/float64(b.N), "sql_ops/op")
	})

	b.Run("Cached4Pages", func(b *testing.B) {
		var sqlOps atomic.Int64
		h.queryHook = func(string) { sqlOps.Add(1) }
		defer func() { h.queryHook = nil }()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			clearSnapCache()
			for p := 1; p <= 4; p++ {
				res := h.exportDelayLogsCsv(168.0, float64(p), 100.0)
				if !res.IsUndef("error") {
					b.Fatalf("export error: %v", res.Get("error"))
				}
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(sqlOps.Load())/float64(b.N), "sql_ops/op")
	})
}

func TestCsvExportTiedTimestampPaginationDeterminism(t *testing.T) {
	ensureIncidentTestSchedules(t)
	h := newTestHistoryDB(t)

	stops0 := l1Stops(t, "0")
	if len(stops0) < 2 {
		t.Fatalf("need >=2 dir0 stops on L1, got %d", len(stops0))
	}

	// Seed 10 rows in both delay_logs and stop_visits sharing the exact same timestamp.
	tiedTs := testDayBaseMs(1, 12)
	const totalRows = 10
	for i := 1; i <= totalRows; i++ {
		veh := fmt.Sprintf("26%02d", i)
		insertDelayRow(t, h, tiedTs, veh, "1", "L1", "0", stops0[1], 2)
		insertStopVisitRow(t, h, "mataro", tiedTs, veh, "L1", "0", stops0[1], 2)
	}

	collectPages := func(name string, export func(page float64) *Obj) []string {
		t.Helper()
		var all []string
		for page := 1; page <= 4; page++ {
			res := export(float64(page))
			if !res.IsUndef("error") {
				t.Fatalf("%s page %d error: %v", name, page, res.Get("error"))
			}
			lines := strings.Split(strings.TrimRight(res.Str("csv"), "\n"), "\n")
			if len(lines) < 2 {
				t.Fatalf("%s page %d expected data rows, got %q", name, page, res.Str("csv"))
			}
			all = append(all, lines[1:]...)
		}
		if len(all) != totalRows {
			t.Fatalf("%s collected %d rows across pages, want %d", name, len(all), totalRows)
		}
		seen := map[string]bool{}
		for idx, row := range all {
			if seen[row] {
				t.Fatalf("%s duplicate row across pages: %s", name, row)
			}
			seen[row] = true
			// Rows share tiedTs, so id DESC must emit 2610 down to 2601.
			wantVeh := fmt.Sprintf(`"26%02d"`, totalRows-idx)
			if !strings.Contains(row, wantVeh) {
				t.Errorf("%s row[%d] = %s, want vehicle %s (id DESC)", name, idx, row, wantVeh)
			}
		}
		return all
	}

	var queries []string
	h.queryHook = func(q string) { queries = append(queries, q) }
	defer func() { h.queryHook = nil }()

	dlFirst := collectPages("delay_logs(filtered)", func(p float64) *Obj { return h.exportDelayLogsCsv(168.0, p, 3.0) })
	dlSecond := collectPages("delay_logs(filtered-repeat)", func(p float64) *Obj { return h.exportDelayLogsCsv(168.0, p, 3.0) })
	if strings.Join(dlFirst, "\n") != strings.Join(dlSecond, "\n") {
		t.Fatalf("delay_logs pagination not reproducible across repeats")
	}
	collectPages("delay_logs(raw)", func(p float64) *Obj { return h.exportDelayLogsCsv(168.0, p, 3.0, true) })

	svFirst := collectPages("stop_visits(filtered)", func(p float64) *Obj { return h.exportStopVisitsCsv(168.0, p, 3.0) })
	svSecond := collectPages("stop_visits(filtered-repeat)", func(p float64) *Obj { return h.exportStopVisitsCsv(168.0, p, 3.0) })
	if strings.Join(svFirst, "\n") != strings.Join(svSecond, "\n") {
		t.Fatalf("stop_visits pagination not reproducible across repeats")
	}
	collectPages("stop_visits(raw)", func(p float64) *Obj { return h.exportStopVisitsCsv(168.0, p, 3.0, true) })

	sawDelayOrder, sawVisitOrder := false, false
	for _, q := range queries {
		if strings.Contains(q, "ORDER BY timestamp DESC, id DESC") {
			sawDelayOrder = true
		}
		if strings.Contains(q, "ORDER BY last_ts DESC, id DESC") {
			sawVisitOrder = true
		}
	}
	if !sawDelayOrder || !sawVisitOrder {
		t.Errorf("expected SQL id DESC tie-breakers in exportCsvTable (delay=%v, visit=%v)", sawDelayOrder, sawVisitOrder)
	}
}
