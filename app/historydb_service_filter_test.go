package main

import (
	"reflect"
	"slices"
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

func TestCsvSnapshotAndReportsZeroSQLUDFsAndTempTables(t *testing.T) {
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

	var udfCalls, tempRefs int
	h.queryHook = func(q string) {
		if strings.Contains(q, "is_telemetry_anomaly(") {
			udfCalls++
		}
		if strings.Contains(q, "relink_windows") || strings.Contains(q, "temp.") {
			tempRefs++
		}
	}
	defer func() { h.queryHook = nil }()

	for _, src := range []csvSource{visitsCsvSource, delaysCsvSource} {
		snap, _, err := h.getCsvFilterSnapshot(48.0, src)
		if err != nil {
			t.Fatalf("getCsvFilterSnapshot(%s): %v", src.table, err)
		}
		if snap.idx == nil || len(snap.idx.byKey) < 1 {
			t.Fatalf("expected the snapshot to hold the phantom stretch, got %v", snap.idx)
		}
	}
	h.getJournalismReport(24.0, nil)
	h.getLineDelayStats("L1", 24.0, "1")

	if udfCalls != 0 {
		t.Errorf("SQL is_telemetry_anomaly UDF calls = %d, want 0", udfCalls)
	}
	if tempRefs != 0 {
		t.Errorf("SQL temp table references = %d, want 0", tempRefs)
	}
}

// excludedIDs lists, sorted, the ids of the rows rowExcluder leaves out.
func excludedIDs(t *testing.T, r *dbReader, idx *anomalyIndex, visitScope, delayScope rowScope) (visits, delays []int64) {
	t.Helper()
	x, err := r.newRowExcluder(idx)
	if err != nil {
		t.Fatalf("newRowExcluder: %v", err)
	}
	if err := r.eachVisit(visitScan{rowScope: visitScope}, func(v *visitRow) error {
		if x.visit(v) {
			visits = append(visits, v.id)
		}
		return nil
	}); err != nil {
		t.Fatalf("eachVisit: %v", err)
	}
	if err := r.eachDelay(delayScan{rowScope: delayScope}, func(d *delayRow) error {
		if x.delay(d) {
			delays = append(delays, d.id)
		}
		return nil
	}); err != nil {
		t.Fatalf("eachDelay: %v", err)
	}
	slices.Sort(visits)
	slices.Sort(delays)
	return visits, delays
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

			// What the statistics leave out, decided by rowExcluder.
			idx, err := r.prepareRelinkIndex(serviceFilterOpts{since: since, until: until, lineCode: tc.lineCode})
			if err != nil {
				t.Fatalf("prepareRelinkIndex: %v", err)
			}
			visitWhere, logWhere, whereArgs := mataroVisitsScopeSQL, mataroScopeSQL, []any(nil)
			if tc.lineCode != nil {
				visitWhere = mataroAgencySQL + " AND (line_code = ? OR line_code = ?)"
				logWhere, whereArgs = visitWhere, []any{"L1", "1"}
			}
			gotVisitIDs, gotLogIDs := excludedIDs(t, r, idx,
				rowScope{since: since, until: until, where: visitWhere, args: whereArgs},
				rowScope{since: since, until: until, where: logWhere, args: whereArgs})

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
	var tempRefs int
	queries := countStorageQueries(h)
	counting := h.queryHook
	hook := func(q string) {
		counting(q)
		u := strings.ToUpper(q)
		if strings.Contains(u, "EXCLUDED_") || strings.Contains(u, "RELINK_WINDOWS") {
			tempRefs++
		}
	}
	h.queryHook = hook
	res := h.getLineDelayStats("L1", 24.0, "1")

	if res.Num("totalVisits") <= 0 {
		t.Fatalf("expected positive totalVisits on stop_visits path, got %s", toJSON(res))
	}
	// Only the phantom finder walks the delay samples.
	if got := queries.delayWalks.Load(); got != 1 {
		t.Errorf("normal stop_visits path walked delays %d times, want 1", got)
	}

	// 2) Fallback path: remove L2 from stop_visits so getLineDelayStats falls back to delay_logs.
	h.queryHook = nil
	if err := h.exec("DELETE FROM stop_visits WHERE line_code = 'L2'"); err != nil {
		t.Fatalf("delete L2 stop_visits: %v", err)
	}
	h.queryHook = hook
	queries.delayWalks.Store(0)
	fbRes := h.getLineDelayStats("L2", 24.0, "2")
	h.queryHook = nil

	if fbRes.Num("totalSamples") <= 0 {
		t.Fatalf("expected positive totalSamples on delay_logs fallback path, got %s", toJSON(fbRes))
	}
	// The phantom finder, then the samples themselves.
	if got := queries.delayWalks.Load(); got != 2 {
		t.Errorf("delay_logs fallback path walked delays %d times, want 2", got)
	}
	if tempRefs != 0 {
		t.Errorf("line stats referenced temp tables %d times, want 0", tempRefs)
	}
}
