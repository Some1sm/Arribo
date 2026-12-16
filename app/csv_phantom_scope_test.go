package main

import (
	"net/http"
	"strings"
	"testing"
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
