package main

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	testInRelinkSQL      = "EXISTS (SELECT 1 FROM temp.relink_windows rw WHERE rw.vehicle_id = delay_logs.vehicle_id AND rw.line_code = UPPER(delay_logs.line_code) AND delay_logs.timestamp BETWEEN rw.from_ts AND rw.to_ts)"
	testVisitInRelinkSQL = "EXISTS (SELECT 1 FROM temp.relink_windows rw WHERE rw.vehicle_id = stop_visits.vehicle_id AND rw.line_code = UPPER(stop_visits.line_code) AND stop_visits.first_ts <= rw.to_ts AND stop_visits.last_ts >= rw.from_ts)"
)

func seedTestTempRelinkWindows(tb testing.TB, r *dbReader, windows []*Obj) {
	tb.Helper()
	if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS relink_windows (vehicle_id TEXT, line_code TEXT, from_ts INTEGER, to_ts INTEGER)"); err != nil {
		tb.Fatalf("create test temp.relink_windows: %v", err)
	}
	if err := r.exec("DELETE FROM temp.relink_windows"); err != nil {
		tb.Fatalf("clear test temp.relink_windows: %v", err)
	}
	for _, w := range windows {
		if _, err := r.run("INSERT INTO temp.relink_windows (vehicle_id, line_code, from_ts, to_ts) VALUES (?, ?, ?, ?)",
			w.Get("vehicleId"), w.Get("lineCode"), w.Get("staleFromTs"), w.Get("staleToTs")); err != nil {
			tb.Fatalf("insert test temp.relink_windows: %v", err)
		}
	}
}

func TestSinglePassCoveringIndexExplainPlan(t *testing.T) {
	h, cutoff := seedMultiLine24hFixture(t, 200)
	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	now := float64(nowMs())
	cases := []struct {
		name string
		sc   lineScope
	}{
		{
			name: "all_lines",
			sc: lineScope{
				since:        cutoff - 3*3600*1000,
				until:        now,
				lineWhereSQL: mataroScopeSQL,
			},
		},
		{
			name: "single_line_L1",
			sc: lineScope{
				since:        cutoff - 3*3600*1000,
				until:        now,
				lineWhereSQL: mataroAgencySQL + " AND (line_code = ? OR line_code = ?)",
				lineParams:   []any{"L1", "1"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := phantomScanQuerySQL(tc.sc.lineWhereSQL)
			plan := explainPlanLines(t, r, q, tc.sc.args()...)
			if !strings.Contains(plan, "SCAN delay_logs USING COVERING INDEX idx_delay_veh_cover") {
				t.Fatalf("expected SCAN delay_logs USING COVERING INDEX idx_delay_veh_cover, got:\n%s", plan)
			}
			if strings.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
				t.Fatalf("unexpected USE TEMP B-TREE FOR ORDER BY in plan:\n%s", plan)
			}
		})
	}
}

func TestServiceFilterAndCsvSnapshotZeroSQLUDFsAndCorrelatedSubqueries(t *testing.T) {
	h := openPhantomTestDB(t)
	ds := getDirectionSchedule("1", "0", "weekday", "")
	if ds == nil || len(ds.Stops) < 6 {
		t.Fatalf("unexpected L1 dir 0 schedule: %v", ds)
	}
	stopA := strOr(ds.Stops[2].Raw.Get("name"), "")
	stopB := strOr(ds.Stops[3].Raw.Get("name"), "")
	stopC := strOr(ds.Stops[4].Raw.Get("name"), "")

	now := float64(nowMs())
	// Anchor inside daytime service hours within the last 24h.
	baseT := madridTime(int64(now))
	if baseT.Hour() < 10 || baseT.Hour() > 19 {
		baseT = time.Date(baseT.Year(), baseT.Month(), baseT.Day()-1, 12, 0, 0, 0, madrid)
	} else {
		baseT = baseT.Add(-2 * time.Hour)
	}
	base := float64(baseT.UnixMilli())

	insertPhantomDelayLog(t, h, "2675", "L1", "0", stopA, 25, base, "")
	insertPhantomDelayLog(t, h, "2675", "L1", "0", stopB, 24, base+2*60*1000, "")
	insertPhantomDelayLog(t, h, "2675", "L1", "0", stopC, 1, base+5*60*1000, "")
	insertPhantomStopVisit(t, h, "2675", "L1", "0", stopA, base, base+1000, 25)
	insertPhantomStopVisit(t, h, "2675", "L1", "0", stopC, base+5*60*1000, base+5*60*1000+1000, 1)

	var udfCalls, relinkTableRefs int
	h.queryHook = func(q string) {
		if strings.Contains(q, "is_telemetry_anomaly(") {
			udfCalls++
		}
		if strings.Contains(q, "relink_windows") {
			relinkTableRefs++
		}
	}
	defer func() { h.queryHook = nil }()

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	// 1) serviceFilter with windowsReady=false (all lines)
	if _, err := r.serviceFilter(serviceFilterOpts{since: base - 3600*1000, until: now}); err != nil {
		t.Fatalf("serviceFilter(all): %v", err)
	}
	// Verify in-memory relinkIdx is populated without creating temp.relink_windows.
	if !r.relinkIdxValid || r.relinkIdx == nil || len(r.relinkIdx.byKey) < 1 {
		t.Fatalf("expected in-memory relinkIdx populated (>=1 key), got valid=%v idx=%v", r.relinkIdxValid, r.relinkIdx)
	}

	// 2) serviceFilter with windowsReady=true (single line)
	if _, err := r.serviceFilter(serviceFilterOpts{since: base - 3600*1000, until: now, lineCode: "L1", tables: []string{"visits", "logs"}, windowsReady: true}); err != nil {
		t.Fatalf("serviceFilter(windowsReady=true): %v", err)
	}

	// 3) getCsvFilterSnapshot for both visits and logs
	for _, tbl := range []string{"visits", "logs"} {
		_, _, rdr, _, err := h.getCsvFilterSnapshot(48.0, tbl)
		if err != nil {
			t.Fatalf("getCsvFilterSnapshot(%s): %v", tbl, err)
		}
		if rdr != nil {
			rdr.close()
		}
	}

	if udfCalls != 0 {
		t.Errorf("SQL is_telemetry_anomaly UDF calls = %d, want 0", udfCalls)
	}
	if relinkTableRefs != 0 {
		t.Errorf("SQL temp.relink_windows references = %d, want 0", relinkTableRefs)
	}
}

func TestSinglePassAndGoExcludeEquivalenceWithLegacySQL(t *testing.T) {
	h := openPhantomTestDB(t)
	ds10 := getDirectionSchedule("1", "0", "weekday", "")
	ds11 := getDirectionSchedule("1", "1", "weekday", "")
	ds80 := getDirectionSchedule("8", "0", "weekday", "")
	if ds10 == nil || len(ds10.Stops) < 6 || ds11 == nil || len(ds11.Stops) < 3 || ds80 == nil || len(ds80.Stops) < 12 {
		t.Fatalf("unexpected schedules")
	}

	base := float64(time.Date(2026, 11, 10, 11, 0, 0, 0, madrid).UnixMilli())
	nightTs := float64(time.Date(2026, 11, 10, 3, 0, 0, 0, madrid).UnixMilli())
	since := nightTs
	until := base + 90*60*1000

	// 1) Trip relink on L1 (bus 2675), including a lowercase line_code row and identical-timestamp tie-break rows.
	insertPhantomDelayLog(t, h, "2675", "l1", "0", strOr(ds10.Stops[2].Raw.Get("name"), ""), 25, base, "")
	// Two rows with identical timestamp: id order determines LAG prevDelay.
	insertPhantomDelayLog(t, h, "2675", "L1", "0", strOr(ds10.Stops[3].Raw.Get("name"), ""), 24, base+2*60*1000, "")
	insertPhantomDelayLog(t, h, "2675", "L1", "0", strOr(ds10.Stops[3].Raw.Get("name"), ""), 23, base+2*60*1000, "")
	insertPhantomDelayLog(t, h, "2675", "L1", "0", strOr(ds10.Stops[4].Raw.Get("name"), ""), 1, base+5*60*1000, "")
	insertPhantomStopVisit(t, h, "2675", "l1", "0", strOr(ds10.Stops[2].Raw.Get("name"), ""), base, base+1000, 25)
	insertPhantomStopVisit(t, h, "2675", "L1", "0", strOr(ds10.Stops[4].Raw.Get("name"), ""), base+5*60*1000, base+5*60*1000+1000, 1)

	// 2) Delay jump on L1 (bus 2653).
	insertPhantomDelayLog(t, h, "2653", "L1", "0", strOr(ds10.Stops[1].Raw.Get("name"), ""), 1, base+10*60*1000, "")
	insertPhantomDelayLog(t, h, "2653", "L1", "0", strOr(ds10.Stops[2].Raw.Get("name"), ""), 26, base+13*60*1000, "")
	insertPhantomDelayLog(t, h, "2653", "L1", "0", strOr(ds10.Stops[3].Raw.Get("name"), ""), 27, base+16*60*1000, "")
	insertPhantomStopVisit(t, h, "2653", "L1", "0", strOr(ds10.Stops[2].Raw.Get("name"), ""), base+13*60*1000-5000, base+13*60*1000, 26)

	// 3) Direction change (deadhead candidate) on L1 (bus 2669).
	insertPhantomDelayLog(t, h, "2669", "L1", "0", strOr(ds10.Stops[4].Raw.Get("name"), ""), 22, base+20*60*1000, "")
	insertPhantomDelayLog(t, h, "2669", "L1", "1", strOr(ds11.Stops[1].Raw.Get("name"), ""), 10, base+24*60*1000, "")
	insertPhantomDelayLog(t, h, "2669", "L1", "0", strOr(ds10.Stops[1].Raw.Get("name"), ""), 2, base+28*60*1000, "")

	// 4) Backward leg on L8 (bus 2679).
	insertPhantomDelayLog(t, h, "2679", "L8", "0", strOr(ds80.Stops[10].Raw.Get("name"), ""), 26, base+30*60*1000, "")
	insertPhantomDelayLog(t, h, "2679", "L8", "0", strOr(ds80.Stops[5].Raw.Get("name"), ""), 26, base+33*60*1000, "")
	insertPhantomDelayLog(t, h, "2679", "L8", "0", strOr(ds80.Stops[4].Raw.Get("name"), ""), 26, base+36*60*1000, "")
	insertPhantomDelayLog(t, h, "2679", "L8", "0", strOr(ds80.Stops[3].Raw.Get("name"), ""), 26, base+39*60*1000, "")
	insertPhantomStopVisit(t, h, "2679", "L8", "0", strOr(ds80.Stops[4].Raw.Get("name"), ""), base+35*60*1000, base+36*60*1000, 26)

	// 5) Telemetry anomalies: night row at exact since boundary, depot stop, NULL stop_name/direction, and clean row at exact until boundary.
	insertPhantomDelayLog(t, h, "2680", "L1", "0", strOr(ds10.Stops[1].Raw.Get("name"), ""), 15, since, "")
	insertPhantomDelayLog(t, h, "2681", "L1", "0", "Cotxeres Mataró", 2, base+45*60*1000, "")
	insertPhantomDelayLog(t, h, "2682", "L1", "0", strOr(ds10.Stops[1].Raw.Get("name"), ""), 1, until, "")
	insertPhantomStopVisit(t, h, "2680", "L1", "0", strOr(ds10.Stops[1].Raw.Get("name"), ""), since-1000, since, 15)
	insertPhantomStopVisit(t, h, "2681", "L1", "0", "Cotxeres Mataró", base+45*60*1000-1000, base+45*60*1000, 2)
	insertPhantomStopVisit(t, h, "2682", "L1", "0", strOr(ds10.Stops[1].Raw.Get("name"), ""), until-1000, until, 1)

	// Row with NULL direction & NULL stop_name in delay_logs, and NULL first_ts in stop_visits.
	if _, err := h.run(`
		INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, is_realtime, is_delayed, timestamp, direction, agency_id, mode)
		VALUES ('2683', '1', 'L1', 'Mataró Bus', 'S0', NULL, 2, 1, 0, ?, NULL, 'mataro', 'bus')`, base+50*60*1000); err != nil {
		t.Fatalf("insert NULL delay_log: %v", err)
	}
	if _, err := h.run(`
		INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
		VALUES ('2675', 'L1', '0', 'Pl. Tereses', ?, ?, 25, 1, 1, 'live', 'mataro', 'bus')`, base, base+1000); err != nil {
		t.Fatalf("insert extra stop_visit: %v", err)
	}

	// Non-Mataró FGC row on L6 at depot stop (must never be touched).
	if _, err := h.run(`
		INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
		VALUES ('fgc-1', 'L6', '0', 'Cotxeres', ?, ?, 20, 1, 1, 'live', 'fgc', 'rail')`, base, base+1000); err != nil {
		t.Fatalf("insert FGC visit: %v", err)
	}

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	legacyCandidates := func(sc lineScope) (phantomCands, error) {
		rows, err := r.all(`
      SELECT vehicleId, lineCode, direction, timestamp, delayMins, prevTs, prevDelay, prevDirection FROM (`+delayLogsLagSubquerySQL(sc.lineWhereSQL)+`
      )
      WHERE lineCode = prevLine AND (
        (direction <> '' AND prevDirection <> '' AND direction <> prevDirection)
        OR (prevDelay - delayMins >= ? AND timestamp - prevTs <= ? AND direction <> '' AND direction = prevDirection)
        OR (prevDelay >= ? AND delayMins - prevDelay >= ? AND timestamp - prevTs <= ? AND (delayMins - prevDelay) * 60000 > (timestamp - prevTs) + ?)
      )
      ORDER BY vehicleId, timestamp
    `, sc.args(relinkDropMins, relinkWindowMs, jumpFromMinMins, jumpMinMins, jumpMaxGapMs, jumpSlackMins*60000)...)
		if err != nil {
			return phantomCands{}, err
		}
		dir := func(v any) string {
			if isNullish(v) {
				return ""
			}
			return jsString(v)
		}
		pc := phantomCands{drops: []*Obj{}, changes: []*Obj{}, rises: []*Obj{}}
		for _, row := range rows {
			pd, d := jsNumber(row.Get("prevDelay")), jsNumber(row.Get("delayMins"))
			ts, pts := jsNumber(row.Get("timestamp")), jsNumber(row.Get("prevTs"))
			cd, pdir := dir(row.Get("direction")), dir(row.Get("prevDirection"))
			if pd-d >= relinkDropMins && ts-pts <= relinkWindowMs && cd != "" && cd == pdir {
				pc.drops = append(pc.drops, row)
			}
			if cd != "" && pdir != "" && cd != pdir {
				pc.changes = append(pc.changes, row)
			}
			if pd >= jumpFromMinMins && d-pd >= jumpMinMins && ts-pts <= jumpMaxGapMs && (d-pd)*60000 > (ts-pts)+jumpSlackMins*60000 {
				pc.rises = append(pc.rises, row)
			}
		}
		return pc, nil
	}

	// Verify candidate parity for all-lines and single-line scopes.
	scopes := []struct {
		name     string
		lineCode any
		sc       lineScope
	}{
		{
			name:     "all_lines",
			lineCode: nil,
			sc:       lineScope{since: since - 3*3600*1000, until: until, lineWhereSQL: mataroScopeSQL},
		},
		{
			name:     "single_line_L1",
			lineCode: "L1",
			sc:       lineScope{since: since - 3*3600*1000, until: until, lineWhereSQL: mataroAgencySQL + " AND (line_code = ? OR line_code = ?)", lineParams: []any{"L1", "1"}},
		},
	}

	for _, tc := range scopes {
		t.Run(tc.name, func(t *testing.T) {
			wantC, err := legacyCandidates(tc.sc)
			if err != nil {
				t.Fatalf("legacyCandidates: %v", err)
			}
			gotC, gotBacks, err := r.scanPhantomCandidates(tc.sc, true)
			if err != nil {
				t.Fatalf("scanPhantomCandidates: %v", err)
			}
			if string(toJSON(gotC.drops)) != string(toJSON(wantC.drops)) {
				t.Errorf("drops mismatch:\ngot:  %s\nwant: %s", toJSON(gotC.drops), toJSON(wantC.drops))
			}
			if string(toJSON(gotC.changes)) != string(toJSON(wantC.changes)) {
				t.Errorf("changes mismatch:\ngot:  %s\nwant: %s", toJSON(gotC.changes), toJSON(wantC.changes))
			}
			if string(toJSON(gotC.rises)) != string(toJSON(wantC.rises)) {
				t.Errorf("rises mismatch:\ngot:  %s\nwant: %s", toJSON(gotC.rises), toJSON(wantC.rises))
			}
			wantBacks, err := r.findBackwardLegsDB(tc.sc)
			if err != nil {
				t.Fatalf("findBackwardLegsDB: %v", err)
			}
			if string(toJSON(gotBacks)) != string(toJSON(wantBacks)) {
				t.Errorf("backs mismatch:\ngot:  %s\nwant: %s", toJSON(gotBacks), toJSON(wantBacks))
			}

			// Run new serviceFilter (populates temp.relink_windows, temp.excluded_visits, temp.excluded_logs).
			if _, err := r.serviceFilter(serviceFilterOpts{since: since, until: until, lineCode: tc.lineCode}); err != nil {
				t.Fatalf("serviceFilter: %v", err)
			}
			gotVisitIDs, err := r.queryInt64s("SELECT id FROM temp.excluded_visits ORDER BY id")
			if err != nil {
				t.Fatalf("read excluded_visits: %v", err)
			}
			gotLogIDs, err := r.queryInt64s("SELECT id FROM temp.excluded_logs ORDER BY id")
			if err != nil {
				t.Fatalf("read excluded_logs: %v", err)
			}

			// Compute legacy SQL excluded IDs using a test-local temp.relink_windows + is_telemetry_anomaly UDF.
			ph, err := r.findPhantomStretches(tc.sc)
			if err != nil {
				t.Fatalf("findPhantomStretches: %v", err)
			}
			seedTestTempRelinkWindows(t, r, ph.windows)
			visitFilter := mataroVisitsScopeSQL
			logFilter := mataroScopeSQL
			args := []any{since, until}
			if tc.lineCode != nil {
				visitFilter = mataroAgencySQL + " AND (line_code = ? OR line_code = ?)"
				logFilter = visitFilter
				args = append(args, "L1", "1")
			}
			wantVisitIDs, err := r.queryInt64s(`
				SELECT id FROM stop_visits
				WHERE last_ts >= ? AND last_ts <= ?`+visitFilter+`
				  AND (`+testVisitInRelinkSQL+` OR is_telemetry_anomaly(last_ts, delay_mins, stop_name, line_code) = 1)
				ORDER BY id`, args...)
			if err != nil {
				t.Fatalf("legacy excluded_visits query: %v", err)
			}
			wantLogIDs, err := r.queryInt64s(`
				SELECT id FROM delay_logs
				WHERE timestamp >= ? AND timestamp <= ?`+logFilter+`
				  AND (`+testInRelinkSQL+` OR is_telemetry_anomaly(timestamp, delay_mins, stop_name, line_code) = 1)
				ORDER BY id`, args...)
			if err != nil {
				t.Fatalf("legacy excluded_logs query: %v", err)
			}
			_ = r.exec("DROP TABLE IF EXISTS temp.relink_windows")

			sort.Slice(gotVisitIDs, func(i, j int) bool { return gotVisitIDs[i] < gotVisitIDs[j] })
			sort.Slice(gotLogIDs, func(i, j int) bool { return gotLogIDs[i] < gotLogIDs[j] })
			if !reflect.DeepEqual(gotVisitIDs, wantVisitIDs) {
				t.Errorf("excluded_visits IDs mismatch:\ngot:  %v\nwant: %v", gotVisitIDs, wantVisitIDs)
			}
			if !reflect.DeepEqual(gotLogIDs, wantLogIDs) {
				t.Errorf("excluded_logs IDs mismatch:\ngot:  %v\nwant: %v", gotLogIDs, wantLogIDs)
			}
		})
	}
}

func TestGetLineDelayStatsLazyExcludedLogs(t *testing.T) {
	h, _ := seedMultiLine24hFixture(t, 40)

	// 1) Normal path: stop_visits has rows for L1 -> must NOT touch temp.excluded_logs or temp.excluded_visits.
	var excludedLogsTouches, excludedVisitsTouches, relinkTableTouches, phantomScans int
	h.queryHook = func(q string) {
		u := strings.ToUpper(q)
		if strings.Contains(u, "EXCLUDED_LOGS") {
			excludedLogsTouches++
		}
		if strings.Contains(u, "EXCLUDED_VISITS") {
			excludedVisitsTouches++
		}
		if strings.Contains(u, "RELINK_WINDOWS") {
			relinkTableTouches++
		}
		if strings.Contains(q, "INDEXED BY idx_delay_veh_cover") && strings.Contains(q, "ORDER BY vehicle_id, timestamp, id") {
			phantomScans++
		}
	}
	res := h.getLineDelayStats("L1", 24.0, "1")
	h.queryHook = nil

	if res.Num("totalVisits") <= 0 {
		t.Fatalf("expected positive totalVisits on stop_visits path, got %s", toJSON(res))
	}
	if excludedLogsTouches != 0 {
		t.Errorf("normal stop_visits path touched excluded_logs %d times, want 0", excludedLogsTouches)
	}
	if excludedVisitsTouches != 0 {
		t.Errorf("normal stop_visits path touched excluded_visits %d times, want 0", excludedVisitsTouches)
	}
	if relinkTableTouches != 0 {
		t.Errorf("normal stop_visits path touched relink_windows %d times, want 0", relinkTableTouches)
	}
	if phantomScans != 1 {
		t.Errorf("normal stop_visits path ran phantom covering-index scan %d times, want 1", phantomScans)
	}

	// 2) Fallback path: remove L2 from stop_visits so getLineDelayStats falls back to delay_logs.
	if err := h.exec("DELETE FROM stop_visits WHERE line_code = 'L2'"); err != nil {
		t.Fatalf("delete L2 stop_visits: %v", err)
	}
	excludedLogsTouches, excludedVisitsTouches, relinkTableTouches, phantomScans = 0, 0, 0, 0
	h.queryHook = func(q string) {
		u := strings.ToUpper(q)
		if strings.Contains(u, "EXCLUDED_LOGS") {
			excludedLogsTouches++
		}
		if strings.Contains(u, "EXCLUDED_VISITS") {
			excludedVisitsTouches++
		}
		if strings.Contains(u, "RELINK_WINDOWS") {
			relinkTableTouches++
		}
		if strings.Contains(q, "INDEXED BY idx_delay_veh_cover") && strings.Contains(q, "ORDER BY vehicle_id, timestamp, id") {
			phantomScans++
		}
	}
	fbRes := h.getLineDelayStats("L2", 24.0, "2")
	h.queryHook = nil

	if fbRes.Num("totalSamples") <= 0 {
		t.Fatalf("expected positive totalSamples on delay_logs fallback path, got %s", toJSON(fbRes))
	}
	if excludedLogsTouches != 0 {
		t.Errorf("delay_logs fallback path touched excluded_logs %d times, want 0", excludedLogsTouches)
	}
	if excludedVisitsTouches != 0 {
		t.Errorf("delay_logs fallback path touched excluded_visits %d times, want 0", excludedVisitsTouches)
	}
	if relinkTableTouches != 0 {
		t.Errorf("delay_logs fallback path touched relink_windows %d times, want 0", relinkTableTouches)
	}
	if phantomScans != 1 {
		t.Errorf("delay_logs fallback path ran phantom covering-index scan %d times, want 1", phantomScans)
	}
}

func seed30dServiceFilterBenchDB(tb testing.TB) (*HistoryDB, float64, float64) {
	tb.Helper()
	loadTestSchedules(tb)
	h := openSeededTestHistoryDB(tb, filepath.Join(tb.TempDir(), "service_filter_30d_bench.db"), 6, 30)

	const (
		totalLogs   = 120_000
		totalVisits = 60_000
	)
	now := float64(nowMs())
	since := now - 30*24*3600*1000
	lines := []string{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8"}
	stops := []string{"Pl. Tereses", "Rodalies", "Parc Central", "La Coma", "Cirera", "Cerdanyola", "Hospital", "Rocafonda"}

	if err := h.withTx(func() error {
		logStmt, err := h.conn.PrepareContext(tb.Context(), `
			INSERT INTO delay_logs
			(vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time, is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
			VALUES (?, ?, ?, 'Mataró Bus', ?, ?, ?, '10:00', '10:02', 1, ?, ?, ?, 'siri', ?, 'mataro', 'bus')`)
		if err != nil {
			return err
		}
		defer logStmt.Close()

		stepLog := (30.0 * 24 * 3600 * 1000) / float64(totalLogs)
		for i := range totalLogs {
			li := i % len(lines)
			line := lines[li]
			lineID := line[1:]
			veh := fmt.Sprintf("26%02d", (li*4)+(i/len(lines))%4)
			ts := since + float64(i)*stepLog
			dir := "0"
			if (i/120)%2 == 1 {
				dir = "1"
			}
			delay := float64((i % 17) - 2)
			if i%1500 == 0 {
				delay = 25.0
			} else if i%1500 == 1 {
				delay = 1.0
			}
			stop := stops[i%len(stops)]
			if i%500 == 0 {
				stop = "Cotxeres"
			}
			delayed := 0.0
			if delay > 3 {
				delayed = 1.0
			}
			if _, err := logStmt.ExecContext(tb.Context(), veh, lineID, line, fmt.Sprintf("S%d", i%len(stops)), stop, delay, delayed, ts, dir, ts); err != nil {
				return err
			}
		}

		visStmt, err := h.conn.PrepareContext(tb.Context(), `
			INSERT INTO stop_visits
			(vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, scheduled_time, actual_time, times_source, is_realtime, source, agency_id, mode)
			VALUES (?, ?, ?, ?, ?, ?, ?, 2, '10:00', '10:02', 'siri', 1, 'live', 'mataro', 'bus')`)
		if err != nil {
			return err
		}
		defer visStmt.Close()

		stepVis := (30.0 * 24 * 3600 * 1000) / float64(totalVisits)
		for i := range totalVisits {
			li := i % len(lines)
			line := lines[li]
			veh := fmt.Sprintf("26%02d", (li*4)+(i/len(lines))%4)
			ts := since + float64(i)*stepVis
			delay := float64((i % 15) - 2)
			stop := stops[i%len(stops)]
			if i%500 == 0 {
				stop = "Cotxeres"
			}
			if _, err := visStmt.ExecContext(tb.Context(), veh, line, "0", stop, ts-15000, ts, delay); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		tb.Fatalf("seed30dServiceFilterBenchDB: %v", err)
	}
	if err := h.exec("ANALYZE"); err != nil {
		tb.Fatalf("ANALYZE: %v", err)
	}
	return h, since, now
}

func BenchmarkServiceFilter30dSinglePassAndGoExclude(b *testing.B) {
	h, since, until := seed30dServiceFilterBenchDB(b)
	sc := lineScope{since: since - 3*3600*1000, until: until, lineWhereSQL: mataroScopeSQL}

	r, err := h.acquireReader()
	if err != nil {
		b.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	b.Run("LegacyScanAndSort", func(b *testing.B) {
		for range b.N {
			if _, err := r.all(`
				SELECT vehicleId, lineCode, direction, timestamp, delayMins, prevTs, prevDelay, prevDirection FROM (`+delayLogsLagSubquerySQL(sc.lineWhereSQL)+`
				)
				WHERE lineCode = prevLine AND (
					(direction <> '' AND prevDirection <> '' AND direction <> prevDirection)
					OR (prevDelay - delayMins >= ? AND timestamp - prevTs <= ? AND direction <> '' AND direction = prevDirection)
					OR (prevDelay >= ? AND delayMins - prevDelay >= ? AND timestamp - prevTs <= ? AND (delayMins - prevDelay) * 60000 > (timestamp - prevTs) + ?)
				)
				ORDER BY vehicleId, timestamp
			`, sc.args(relinkDropMins, relinkWindowMs, jumpFromMinMins, jumpMinMins, jumpMaxGapMs, jumpSlackMins*60000)...); err != nil {
				b.Fatalf("legacy phantomCandidates: %v", err)
			}
			args := append([]any{backMinDelayMins, sc.since, sc.until}, sc.lineParams...)
			if _, err := r.all(`
				SELECT vehicle_id AS vehicleId, line_code AS lineCode, direction, delay_mins AS delayMins, timestamp, stop_name AS stopName
				FROM delay_logs
				WHERE vehicle_id <> '' AND delay_mins >= ? AND timestamp >= ? AND timestamp <= ?`+sc.lineWhereSQL+`
				ORDER BY vehicle_id, timestamp ASC
				LIMIT 200000
			`, args...); err != nil {
				b.Fatalf("legacy findBackwardLegsDB: %v", err)
			}
		}
	})

	b.Run("SinglePassCoveringIndex", func(b *testing.B) {
		for range b.N {
			if _, _, err := r.scanPhantomCandidates(sc, true); err != nil {
				b.Fatalf("scanPhantomCandidates: %v", err)
			}
		}
	})

	// Seed relink windows for exclude(visits) comparison.
	p, err := r.findPhantomStretches(sc)
	if err != nil {
		b.Fatalf("findPhantomStretches: %v", err)
	}
	if err := r.setRelinkWindows(p.windows); err != nil {
		b.Fatalf("setRelinkWindows: %v", err)
	}
	idx, err := r.relinkIndex()
	if err != nil {
		b.Fatalf("relinkIndex: %v", err)
	}

	b.Run("LegacySQLExcludeVisits", func(b *testing.B) {
		seedTestTempRelinkWindows(b, r, p.windows)
		defer func() { _ = r.exec("DROP TABLE IF EXISTS temp.relink_windows") }()
		b.ResetTimer()
		for range b.N {
			if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS excluded_visits (id INTEGER PRIMARY KEY)"); err != nil {
				b.Fatal(err)
			}
			if err := r.exec("DELETE FROM temp.excluded_visits"); err != nil {
				b.Fatal(err)
			}
			if _, err := r.run(`
				INSERT INTO temp.excluded_visits (id)
				SELECT id FROM stop_visits
				WHERE last_ts >= ? AND last_ts <= ?`+mataroVisitsScopeSQL+`
				  AND (`+testVisitInRelinkSQL+` OR is_telemetry_anomaly(last_ts, delay_mins, stop_name, line_code) = 1)
			`, since, until); err != nil {
				b.Fatalf("legacy exclude visits: %v", err)
			}
		}
	})

	b.Run("GoAnomalyIndexExcludeVisits", func(b *testing.B) {
		for range b.N {
			if _, _, err := r.populateExcludedTable("excluded_visits", "stop_visits", "last_ts", mataroVisitsScopeSQL, []any{since, until}, true, idx, 0); err != nil {
				b.Fatalf("populateExcludedTable: %v", err)
			}
		}
	})
}

func TestPopulateExcludedTableChunkedFlushAndRetentionCap(t *testing.T) {
	loadSchedules("../src/data/mataro_schedules.seasons.json", "../src/data/mataro_schedules.json")
	h := openPhantomTestDB(t)

	// 03:00 Madrid is outside L1 revenue service -> excluded by isTelemetryAnomalyValues.
	// 12:00 Madrid is inside L1 revenue service -> kept.
	offHours := float64(time.Date(2026, 11, 10, 3, 0, 0, 0, madrid).UnixMilli())
	inHours := float64(time.Date(2026, 11, 10, 12, 0, 0, 0, madrid).UnixMilli())
	const excludedRows = 1250 // > 2 * csvFilterInsertBatchSize (500)
	const keptRows = 25

	if err := h.withTx(func() error {
		for i := 0; i < excludedRows; i++ {
			ts := offHours + float64(i)*1000
			if _, err := h.run(`
				INSERT INTO stop_visits
				  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
				VALUES ('2675', 'L1', '0', 'Parc Central', ?, ?, 2, 1, 'mataro', 'bus')`,
				ts, ts); err != nil {
				return err
			}
		}
		for i := 0; i < keptRows; i++ {
			ts := inHours + float64(i)*1000
			if _, err := h.run(`
				INSERT INTO stop_visits
				  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
				VALUES ('2675', 'L1', '0', 'Parc Central', ?, ?, 2, 1, 'mataro', 'bus')`,
				ts, ts); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed stop_visits: %v", err)
	}

	since := offHours - 60*1000
	until := inHours + 60*60*1000

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()
	idx := &anomalyIndex{}

	countTemp := func() int {
		row, err := r.get("SELECT COUNT(*) AS n FROM temp.excluded_visits")
		if err != nil {
			t.Fatalf("count temp.excluded_visits: %v", err)
		}
		return int(row.Num("n"))
	}

	// 1. maxRetainIDs=0 (serviceFilter path): flushes all 1250 rows in chunks, retains 0 IDs.
	retained, overLimit, err := r.populateExcludedTable("excluded_visits", "stop_visits", "last_ts", mataroVisitsScopeSQL, []any{since, until}, true, idx, 0)
	if err != nil {
		t.Fatalf("populateExcludedTable(maxRetain=0): %v", err)
	}
	if retained != nil || overLimit {
		t.Fatalf("maxRetain=0: retained=%d overLimit=%v, want nil/false", len(retained), overLimit)
	}
	if n := countTemp(); n != excludedRows {
		t.Fatalf("temp.excluded_visits count = %d, want %d", n, excludedRows)
	}

	// 2. maxRetainIDs=2000 (within cap): retains all 1250 IDs and sets overLimit=false.
	retained, overLimit, err = r.populateExcludedTable("excluded_visits", "stop_visits", "last_ts", mataroVisitsScopeSQL, []any{since, until}, true, idx, 2000)
	if err != nil {
		t.Fatalf("populateExcludedTable(maxRetain=2000): %v", err)
	}
	if len(retained) != excludedRows || overLimit {
		t.Fatalf("maxRetain=2000: len=%d overLimit=%v, want %d/false", len(retained), overLimit, excludedRows)
	}
	if n := countTemp(); n != excludedRows {
		t.Fatalf("temp.excluded_visits count = %d, want %d", n, excludedRows)
	}

	// 3. maxRetainIDs=600 (over cap, crossing batch boundary): discards slice, sets overLimit=true,
	//    and still flushes all 1250 excluded IDs into temp.excluded_visits.
	retained, overLimit, err = r.populateExcludedTable("excluded_visits", "stop_visits", "last_ts", mataroVisitsScopeSQL, []any{since, until}, true, idx, 600)
	if err != nil {
		t.Fatalf("populateExcludedTable(maxRetain=600): %v", err)
	}
	if retained != nil || !overLimit {
		t.Fatalf("maxRetain=600: retained=%v overLimit=%v, want nil/true", len(retained), overLimit)
	}
	if n := countTemp(); n != excludedRows {
		t.Fatalf("temp.excluded_visits count = %d, want %d", n, excludedRows)
	}
}
