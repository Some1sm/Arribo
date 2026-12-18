package main

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func seedMultiLine24hFixture(tb testing.TB, rowsPerLine int) (*HistoryDB, float64) {
	tb.Helper()
	dataDir := filepath.Join("..", "src", "data")
	if err := loadSchedules(filepath.Join(dataDir, "mataro_schedules.seasons.json"), filepath.Join(dataDir, "mataro_schedules.json")); err != nil {
		tb.Fatalf("loadSchedules failed: %v", err)
	}
	h := &HistoryDB{
		dbPath:                 filepath.Join(tb.TempDir(), "line_stats_fixture.db"),
		snapshotRetentionHours: 6,
		delayRetentionDays:     30,
	}
	if !h.init() {
		tb.Fatal("HistoryDB init failed")
	}
	tb.Cleanup(h.close)

	now := float64(nowMs())
	cutoff := now - 24*3600*1000
	mataroLines := []string{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8"}
	stops := []string{"Pl. Tereses", "Rodalies", "Parc Central", "La Coma", "Cirera", "Cerdanyola"}

	if err := h.withTx(func() error {
		step := (23.0 * 3600 * 1000) / float64(max(rowsPerLine, 1))
		for li, line := range mataroLines {
			lineID := line[1:]
			for i := 0; i < rowsPerLine; i++ {
				ts := cutoff + 1800*1000 + float64(i)*step
				delay := float64((i+li)%11 - 1)
				veh := fmt.Sprintf("26%d%d", li%8, i%4)
				stop := stops[(i+li)%len(stops)]
				if _, err := h.run(`
					INSERT INTO stop_visits
					(vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, scheduled_time, actual_time, times_source, is_realtime, source, agency_id, mode)
					VALUES (?, ?, '0', ?, ?, ?, ?, 2, '10:00', '10:02', 'siri', 1, 'live', 'mataro', 'bus')`,
					veh, line, stop, ts-15000, ts, delay,
				); err != nil {
					return err
				}
				if _, err := h.run(`
					INSERT INTO delay_logs
					(vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time, is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
					VALUES (?, ?, ?, 'Mataró Bus', ?, ?, ?, '10:00', '10:02', 1, ?, ?, '0', 'siri', ?, 'mataro', 'bus')`,
					veh, lineID, line, fmt.Sprintf("S%d", i%len(stops)), stop, delay, boolToFloat(delay > 3), ts, ts,
				); err != nil {
					return err
				}
			}
		}
		// Add FGC rows sharing line_code L6 to verify agency scoping and index selectivity.
		for i := 0; i < rowsPerLine; i++ {
			ts := cutoff + 1800*1000 + float64(i)*1000
			if _, err := h.run(`
				INSERT INTO stop_visits
				(vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, times_source, is_realtime, source, agency_id, mode)
				VALUES (?, 'L6', '0', 'Sarrià', ?, ?, 35, 1, 'gtfsrt', 1, 'live', 'fgc', 'rail')`,
				fmt.Sprintf("fgc-%d", i), ts, ts,
			); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		tb.Fatalf("seedMultiLine24hFixture failed: %v", err)
	}
	if err := h.exec("ANALYZE"); err != nil {
		tb.Fatalf("ANALYZE failed: %v", err)
	}
	return h, cutoff
}

func explainPlanLines(t *testing.T, r *dbReader, query string, args ...any) string {
	t.Helper()
	rows, err := r.all("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed: %v\nquery: %s", err, query)
	}
	var lines []string
	for _, row := range rows {
		lines = append(lines, row.Str("detail"))
	}
	return strings.Join(lines, "\n")
}

// TestGetLineDelayStatsQueryPlans fails if stop_visits reverts to idx_visits_agency_time
// or delay_logs reverts to scanning idx_delay_time_line across the full timestamp window.
func TestGetLineDelayStatsQueryPlans(t *testing.T) {
	h, cutoff := seedMultiLine24hFixture(t, 200)
	cand := buildLineStatsCandidates("L1", "1")

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()
	until := float64(nowMs())
	service, err := r.serviceFilter(serviceFilterOpts{since: cutoff, until: until, lineCode: cand.codeWithL})
	if err != nil {
		t.Fatalf("serviceFilter: %v", err)
	}

	visitSQL, visitArgs := lineDelayStatsStopVisitsQuery(cand.visitLineCodes, cutoff, until, service.visits)
	visitPlan := explainPlanLines(t, r, visitSQL, visitArgs...)
	if !strings.Contains(visitPlan, "idx_visits_agency_line_time (agency_id=? AND line_code=? AND last_ts>? AND last_ts<?)") {
		t.Fatalf("stop_visits plan did not seek idx_visits_agency_line_time:\n%s", visitPlan)
	}
	if strings.Contains(visitPlan, "idx_visits_agency_time") || strings.Contains(visitPlan, "SCAN stop_visits") {
		t.Fatalf("stop_visits plan regressed to agency-wide scan:\n%s", visitPlan)
	}

	logSQL, logArgs := lineDelayStatsDelayLogsByCodeQuery(cand.logLineCodes, cutoff, until, service.logs)
	logPlan := explainPlanLines(t, r, logSQL, logArgs...)
	if !strings.Contains(logPlan, "idx_delay_line_time (line_code=? AND timestamp>? AND timestamp<?)") {
		t.Fatalf("delay_logs plan did not seek idx_delay_line_time:\n%s", logPlan)
	}
	if strings.Contains(logPlan, "idx_delay_time_line") || strings.Contains(logPlan, "SCAN delay_logs") {
		t.Fatalf("delay_logs plan regressed to full timestamp window scan:\n%s", logPlan)
	}
}

func TestGetLineDelayStatsLineVariantsAndNormalization(t *testing.T) {
	dataDir := filepath.Join("..", "src", "data")
	if err := loadSchedules(filepath.Join(dataDir, "mataro_schedules.seasons.json"), filepath.Join(dataDir, "mataro_schedules.json")); err != nil {
		t.Fatalf("loadSchedules failed: %v", err)
	}
	h := newTestHistoryDB(t)

	// Anchor inside weekday service hours so serviceFilter keeps the test rows.
	nowT := madridTime(nowMs())
	anchor := nowT
	if anchor.Hour() < 8 || anchor.Hour() >= 21 {
		anchor = anchor.Add(-12 * 3600 * 1e9)
	}
	ts := float64(anchor.UnixMilli()) - 60000

	// recordDelayLog must normalize both line_code and line_id to uppercase.
	h.recordDelayLog(O(
		"vehicleId", "2601",
		"lineId", "cat_gen_2",
		"lineCode", "l2",
		"stopName", "Pl. Tereses",
		"delayMins", 4.0,
		"isRealTime", true,
		"timestamp", ts,
	))
	rec, err := h.get("SELECT line_id, line_code FROM delay_logs WHERE vehicle_id = '2601' LIMIT 1")
	if err != nil || rec == nil {
		t.Fatalf("read recorded delay_log: row=%v err=%v", rec, err)
	}
	if rec.Str("line_id") != "CAT_GEN_2" || rec.Str("line_code") != "L2" {
		t.Fatalf("recordDelayLog normalization got line_id=%q line_code=%q, want CAT_GEN_2 / L2", rec.Str("line_id"), rec.Str("line_code"))
	}

	// Querying by hyphenated/lowercase variants finds the normalized L2 delay_log row.
	for _, variant := range []string{"L2", "l2", "2", "L-2", "l_2"} {
		st := h.getLineDelayStats(variant, 48.0, "cat_gen_2")
		if st.Num("totalSamples") != 1 || st.Num("moderateLatePct") != 100 {
			t.Fatalf("getLineDelayStats(%q) = %s, want totalSamples=1 moderateLatePct=100", variant, toJSON(st))
		}
	}

	// Sequential fallback to line_id works when delay_logs row has non-matching line_code.
	if _, err := h.run(`
		INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, agency, agency_id, stop_name, delay_mins, is_realtime)
		VALUES (?, '2602', 'CAT_GEN_3', 'LEGACY_3', 'Mataró Bus', 'mataro', 'Pl. Tereses', 1.0, 1)`,
		ts,
	); err != nil {
		t.Fatalf("insert legacy delay_log: %v", err)
	}
	stLegacy := h.getLineDelayStats("L3", 48.0, "cat_gen_3")
	if stLegacy.Num("totalSamples") != 1 || stLegacy.Num("onTimePct") != 100 {
		t.Fatalf("line_id fallback mismatch: %s", toJSON(stLegacy))
	}
}

func TestLineDelayStatsRawQueryWrappers(t *testing.T) {
	codes := []string{"L1", "1"}
	ids := []string{"CAT_GEN_1", "L1", "1"}
	cutoff := 1700000000000.0
	until := 1700086400000.0
	serviceVisits := " AND last_ts < 1800000000000"
	serviceLogs := " AND timestamp < 1800000000000"

	t.Run("stop_visits", func(t *testing.T) {
		gotSQL, gotArgs := lineDelayStatsStopVisitsQuery(codes, cutoff, until, serviceVisits)
		wantSQL := `
        SELECT
          'stop_visits' as src,
          COUNT(*) as totalVisits,
          SUM(sample_count) as totalSamples,
          AVG(delay_mins) as avgDelayMins,
          MAX(delay_mins) as maxDelayMins,
          SUM(CASE WHEN ` + onTimeSQL + ` THEN 1 ELSE 0 END) as onTimeCount,
          SUM(CASE WHEN ` + earlySQL + ` THEN 1 ELSE 0 END) as earlyCount,
          SUM(CASE WHEN ` + lateSQL + ` THEN 1 ELSE 0 END) as lateCount,
          SUM(CASE WHEN delay_mins > 3 AND delay_mins < 5 THEN 1 ELSE 0 END) as moderateLateCount,
          SUM(CASE WHEN ` + severeLateSQL + ` THEN 1 ELSE 0 END) as severeLateCount,
          0 as legacyHours
        FROM stop_visits
        WHERE line_code IN (?,?) AND last_ts >= ? AND last_ts <= ? AND ` + validDelaySQL + mataroAgencySQL + serviceVisits + `
        HAVING COUNT(*) > 0`
		wantArgs := []any{"L1", "1", cutoff, until}
		if gotSQL != wantSQL {
			t.Fatalf("stop_visits SQL mismatch:\ngot:\n%s\nwant:\n%s", gotSQL, wantSQL)
		}
		if !reflect.DeepEqual(gotArgs, wantArgs) {
			t.Fatalf("stop_visits args = %#v, want %#v", gotArgs, wantArgs)
		}
	})

	t.Run("delay_logs_by_code", func(t *testing.T) {
		gotSQL, gotArgs := lineDelayStatsDelayLogsByCodeQuery(codes, cutoff, until, serviceLogs)
		wantSQL := `
        SELECT
          'delay_logs' as src,
          COUNT(*) as totalVisits,
          COUNT(*) as totalSamples,
          AVG(delay_mins) as avgDelayMins,
          MAX(delay_mins) as maxDelayMins,
          SUM(CASE WHEN ` + onTimeSQL + ` THEN 1 ELSE 0 END) as onTimeCount,
          SUM(CASE WHEN ` + earlySQL + ` THEN 1 ELSE 0 END) as earlyCount,
          SUM(CASE WHEN ` + lateSQL + ` THEN 1 ELSE 0 END) as lateCount,
          SUM(CASE WHEN delay_mins > 3 AND delay_mins < 5 THEN 1 ELSE 0 END) as moderateLateCount,
          SUM(CASE WHEN ` + severeLateSQL + ` THEN 1 ELSE 0 END) as severeLateCount,
          0 as legacyHours
        FROM delay_logs
        WHERE line_code IN (?,?) AND timestamp >= ? AND timestamp <= ? AND ` + validDelaySQL + mataroAgencySQL + serviceLogs + `
        HAVING COUNT(*) > 0`
		wantArgs := []any{"L1", "1", cutoff, until}
		if gotSQL != wantSQL {
			t.Fatalf("delay_logs_by_code SQL mismatch:\ngot:\n%s\nwant:\n%s", gotSQL, wantSQL)
		}
		if !reflect.DeepEqual(gotArgs, wantArgs) {
			t.Fatalf("delay_logs_by_code args = %#v, want %#v", gotArgs, wantArgs)
		}
	})

	t.Run("delay_logs_by_id", func(t *testing.T) {
		gotSQL, gotArgs := lineDelayStatsDelayLogsByIDQuery(ids, cutoff, until, serviceLogs)
		wantSQL := `
        SELECT
          'delay_logs' as src,
          COUNT(*) as totalVisits,
          COUNT(*) as totalSamples,
          AVG(delay_mins) as avgDelayMins,
          MAX(delay_mins) as maxDelayMins,
          SUM(CASE WHEN ` + onTimeSQL + ` THEN 1 ELSE 0 END) as onTimeCount,
          SUM(CASE WHEN ` + earlySQL + ` THEN 1 ELSE 0 END) as earlyCount,
          SUM(CASE WHEN ` + lateSQL + ` THEN 1 ELSE 0 END) as lateCount,
          SUM(CASE WHEN delay_mins > 3 AND delay_mins < 5 THEN 1 ELSE 0 END) as moderateLateCount,
          SUM(CASE WHEN ` + severeLateSQL + ` THEN 1 ELSE 0 END) as severeLateCount,
          0 as legacyHours
        FROM delay_logs
        WHERE line_id IN (?,?,?) AND timestamp >= ? AND timestamp <= ? AND ` + validDelaySQL + mataroAgencySQL + serviceLogs + `
        HAVING COUNT(*) > 0`
		wantArgs := []any{"CAT_GEN_1", "L1", "1", cutoff, until}
		if gotSQL != wantSQL {
			t.Fatalf("delay_logs_by_id SQL mismatch:\ngot:\n%s\nwant:\n%s", gotSQL, wantSQL)
		}
		if !reflect.DeepEqual(gotArgs, wantArgs) {
			t.Fatalf("delay_logs_by_id args = %#v, want %#v", gotArgs, wantArgs)
		}
	})
}

func TestSQLPlaceholders(t *testing.T) {
	cases := []struct {
		n    int
		want string
	}{
		{-5, ""},
		{0, ""},
		{1, "?"},
		{3, "?,?,?"},
	}
	for _, tc := range cases {
		if got := sqlPlaceholders(tc.n); got != tc.want {
			t.Errorf("sqlPlaceholders(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func BenchmarkGetLineDelayStats(b *testing.B) {
	h, cutoff := seedMultiLine24hFixture(b, 2500)
	cand := buildLineStatsCandidates("L1", "1")

	r, err := h.acquireReader()
	if err != nil {
		b.Fatalf("acquireReader: %v", err)
	}
	defer r.close()
	until := float64(nowMs())
	service, err := r.serviceFilter(serviceFilterOpts{since: cutoff, until: until, lineCode: cand.codeWithL})
	if err != nil {
		b.Fatalf("serviceFilter: %v", err)
	}

	baselineVisitSQL := `
        SELECT
          'stop_visits' as src,
          COUNT(*) as totalVisits,
          SUM(sample_count) as totalSamples,
          AVG(delay_mins) as avgDelayMins,
          MAX(delay_mins) as maxDelayMins,
          SUM(CASE WHEN ` + onTimeSQL + ` THEN 1 ELSE 0 END) as onTimeCount,
          SUM(CASE WHEN ` + earlySQL + ` THEN 1 ELSE 0 END) as earlyCount,
          SUM(CASE WHEN ` + lateSQL + ` THEN 1 ELSE 0 END) as lateCount,
          SUM(CASE WHEN delay_mins > 3 AND delay_mins <= 8 THEN 1 ELSE 0 END) as moderateLateCount,
          SUM(CASE WHEN ` + severeLateSQL + ` THEN 1 ELSE 0 END) as severeLateCount,
          0 as legacyHours
        FROM stop_visits
        WHERE (
          line_code = ?
          OR line_code = ?
          OR line_code = ?
          OR line_code = ?
          OR UPPER(REPLACE(REPLACE(line_code, '-', ''), '_', '')) = ?
        ) AND last_ts >= ? AND ` + validDelaySQL + mataroAgencySQL + service.visits + `
        HAVING COUNT(*) > 0`
	baselineVisitArgs := []any{"L1", "L1", "L1", "1", "L1", cutoff}

	sargableVisitSQL, sargableVisitArgs := lineDelayStatsStopVisitsQuery(cand.visitLineCodes, cutoff, until, service.visits)

	baselineLogSQL := `
        SELECT
          'delay_logs' as src,
          COUNT(*) as totalVisits,
          COUNT(*) as totalSamples,
          AVG(delay_mins) as avgDelayMins,
          MAX(delay_mins) as maxDelayMins,
          SUM(CASE WHEN ` + onTimeSQL + ` THEN 1 ELSE 0 END) as onTimeCount,
          SUM(CASE WHEN ` + earlySQL + ` THEN 1 ELSE 0 END) as earlyCount,
          SUM(CASE WHEN ` + lateSQL + ` THEN 1 ELSE 0 END) as lateCount,
          SUM(CASE WHEN delay_mins > 3 AND delay_mins <= 8 THEN 1 ELSE 0 END) as moderateLateCount,
          SUM(CASE WHEN ` + severeLateSQL + ` THEN 1 ELSE 0 END) as severeLateCount,
          0 as legacyHours
        FROM delay_logs
        WHERE (
          line_code = ?
          OR line_code = ?
          OR line_code = ?
          OR line_code = ?
          OR line_code = ?
          OR UPPER(line_id) = ?
          OR UPPER(line_id) = ?
          OR UPPER(REPLACE(REPLACE(line_code, '-', ''), '_', '')) = ?
        ) AND timestamp >= ? AND ` + validDelaySQL + service.logs + `
        HAVING COUNT(*) > 0`
	baselineLogArgs := []any{"L1", "L1", "L1", "1", "1", "1", "L1", "L1", cutoff}

	sargableLogSQL, sargableLogArgs := lineDelayStatsDelayLogsByCodeQuery(cand.logLineCodes, cutoff, until, service.logs)

	b.Run("stop_visits/baseline_non_sargable", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			row, err := r.get(baselineVisitSQL, baselineVisitArgs...)
			if err != nil || row == nil {
				b.Fatalf("baseline stop_visits: row=%v err=%v", row, err)
			}
		}
	})
	b.Run("stop_visits/sargable_in", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			row, err := r.get(sargableVisitSQL, sargableVisitArgs...)
			if err != nil || row == nil {
				b.Fatalf("sargable stop_visits: row=%v err=%v", row, err)
			}
		}
	})
	b.Run("delay_logs/baseline_non_sargable", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			row, err := r.get(baselineLogSQL, baselineLogArgs...)
			if err != nil || row == nil {
				b.Fatalf("baseline delay_logs: row=%v err=%v", row, err)
			}
		}
	})
	b.Run("delay_logs/sargable_in", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			row, err := r.get(sargableLogSQL, sargableLogArgs...)
			if err != nil || row == nil {
				b.Fatalf("sargable delay_logs: row=%v err=%v", row, err)
			}
		}
	})
}
