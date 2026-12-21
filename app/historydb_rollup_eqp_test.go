package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func indexColumns(t *testing.T, h *HistoryDB, indexName string) []string {
	t.Helper()
	rows, err := h.allWriter("PRAGMA index_info(" + indexName + ")")
	if err != nil {
		t.Fatalf("PRAGMA index_info(%s): %v", indexName, err)
	}
	cols := make([]string, len(rows))
	for i, r := range rows {
		cols[i] = jsString(r.Get("name"))
	}
	return cols
}

func openMigratedRollupTestDB(t *testing.T, dbPath string) *HistoryDB {
	t.Helper()
	h := &HistoryDB{dbPath: dbPath, snapshotRetentionHours: 6, delayRetentionDays: 30}
	if !h.init() {
		t.Fatalf("HistoryDB.init(%s) returned false", dbPath)
	}
	return h
}

func TestRollupCompositeIndexesCreatedFreshAndUpgraded(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "rollup_indexes.db")
	h := openMigratedRollupTestDB(t, dbPath)

	wantIndexes := []struct {
		name  string
		table string
		cols  []string
	}{
		{"idx_rail_hourly_agency_hour", "rail_hourly_stats", []string{"agency_id", "date_hour"}},
		{"idx_rail_daily_cancels_agency_date", "rail_daily_cancellations", []string{"agency_id", "service_date"}},
		{"idx_hourly_visits_agency_hour", "hourly_line_visit_stats", []string{"agency_id", "date_hour"}},
		{"idx_hourly_logs_agency_hour", "hourly_line_stats", []string{"agency_id", "date_hour"}},
		{"idx_rail_hourly_station_agency_hour", "rail_hourly_station_stats", []string{"agency_id", "date_hour"}},
		{"idx_rail_daily_agency_line_date", "rail_daily_station_stats", []string{"agency_id", "line_code", "service_date"}},
		{"idx_rail_daily_agency_date", "rail_daily_station_stats", []string{"agency_id", "service_date"}},
	}

	checkAll := func(stage string, db *HistoryDB) {
		for _, want := range wantIndexes {
			row, err := db.getWriter(`SELECT tbl_name FROM sqlite_master WHERE type = 'index' AND name = ?`, want.name)
			if err != nil {
				t.Fatalf("[%s] lookup index %s: %v", stage, want.name, err)
			}
			if row == nil {
				t.Fatalf("[%s] missing index %s on %s", stage, want.name, want.table)
			}
			if gotTbl := row.Str("tbl_name"); gotTbl != want.table {
				t.Fatalf("[%s] index %s attached to %q, want %q", stage, want.name, gotTbl, want.table)
			}
			cols := indexColumns(t, db, want.name)
			if strings.Join(cols, ",") != strings.Join(want.cols, ",") {
				t.Fatalf("[%s] index %s columns = %v, want %v", stage, want.name, cols, want.cols)
			}
		}
	}

	checkAll("fresh", h)

	// Simulate an existing pre-upgrade production database missing the four new indexes.
	for _, idx := range []string{
		"idx_rail_hourly_agency_hour",
		"idx_rail_daily_cancels_agency_date",
		"idx_hourly_visits_agency_hour",
		"idx_hourly_logs_agency_hour",
	} {
		if err := h.exec("DROP INDEX IF EXISTS " + idx); err != nil {
			t.Fatalf("drop %s: %v", idx, err)
		}
	}
	// Databases from before 9.4.259 still carry the index no query reads.
	if err := h.exec("CREATE INDEX idx_delay_stop ON delay_logs(stop_id, timestamp)"); err != nil {
		t.Fatalf("create idx_delay_stop: %v", err)
	}
	h.close()

	h2 := openMigratedRollupTestDB(t, dbPath)
	defer h2.close()

	checkAll("upgraded", h2)
	if row, err := h2.getWriter(`SELECT 1 AS n FROM sqlite_master WHERE name = 'idx_delay_stop'`); err != nil || row != nil {
		t.Fatalf("idx_delay_stop must be dropped on upgrade (row %v, err %v)", row, err)
	}
}

func TestRollupQueriesExplainQueryPlanWithStat1(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "rollup_eqp.db")
	h := openMigratedRollupTestDB(t, dbPath)

	// Create sqlite_stat1 via ANALYZE, then seed realistic multi-year rollup cardinalities
	// matching a production database with months/years of permanently retained rollups.
	if err := h.exec("ANALYZE"); err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}
	statRows := [][3]string{
		// rail_hourly_stats: 2 agencies x 15 lines x 8760 hours = 262,800 rows
		{"rail_hourly_stats", "sqlite_autoindex_rail_hourly_stats_1", "262800 131400 8760 1"},
		{"rail_hourly_stats", "idx_rail_hourly_agency_hour", "262800 131400 15"},
		// rail_daily_station_stats: 2 agencies x 15 lines x 30 stops x 365 days = 328,500 rows
		{"rail_daily_station_stats", "sqlite_autoindex_rail_daily_station_stats_1", "328500 164250 10950 365 1"},
		{"rail_daily_station_stats", "idx_rail_daily_agency_date", "328500 164250 450"},
		{"rail_daily_station_stats", "idx_rail_daily_agency_line_date", "328500 164250 10950 30"},
		// rail_hourly_station_stats: 2 agencies x 15 lines x 30 stops x 192 hours = 172,800 rows
		{"rail_hourly_station_stats", "sqlite_autoindex_rail_hourly_station_stats_1", "172800 86400 5760 192 1"},
		{"rail_hourly_station_stats", "idx_rail_hourly_station_agency_hour", "172800 86400 450"},
		{"rail_hourly_station_stats", "idx_rail_hourly_station_hour", "172800 900"},
		// rail_daily_cancellations: 2 agencies x 15 lines x 365 days = 10,950 rows
		{"rail_daily_cancellations", "sqlite_autoindex_rail_daily_cancellations_1", "10950 5475 365 1"},
		{"rail_daily_cancellations", "idx_rail_daily_cancels_agency_date", "10950 5475 15"},
		// hourly_line_visit_stats: 1 agency x 8 lines x 8760 hours = 70,080 rows
		{"hourly_line_visit_stats", "sqlite_autoindex_hourly_line_visit_stats_1", "70080 70080 8760 1"},
		{"hourly_line_visit_stats", "idx_hourly_visits_agency_hour", "70080 70080 8"},
		// hourly_line_stats: 1 agency x 8 lines x 8760 hours = 70,080 rows
		{"hourly_line_stats", "sqlite_autoindex_hourly_line_stats_1", "70080 70080 8760 1"},
		{"hourly_line_stats", "idx_hourly_logs_agency_hour", "70080 70080 8"},
	}
	if err := h.exec("DELETE FROM sqlite_stat1"); err != nil {
		t.Fatalf("clear sqlite_stat1: %v", err)
	}
	for _, s := range statRows {
		if _, err := h.run(`INSERT INTO sqlite_stat1 (tbl, idx, stat) VALUES (?, ?, ?)`, s[0], s[1], s[2]); err != nil {
			t.Fatalf("insert sqlite_stat1 %v: %v", s, err)
		}
	}
	// Reopen DB so SQLite loads the populated sqlite_stat1 statistics into its planner.
	h.close()
	h2 := openMigratedRollupTestDB(t, dbPath)
	defer h2.close()

	r, err := h2.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	cutoffMs := float64(time.Date(2026, 12, 20, 10, 0, 0, 0, madrid).UnixMilli())
	hourlyVisitsSQL, hourlyVisitsArgs := lineDelayStatsHourlyVisitsQuery([]string{"L1", "1"}, cutoffMs)
	hourlyLogsSQL, hourlyLogsArgs := lineDelayStatsHourlyLogsQuery([]string{"L1", "1"}, cutoffMs)

	cases := []struct {
		name          string
		table         string
		query         string
		args          []any
		wantSubstrs   []string
		forbidSubstrs []string
	}{
		{
			name:  "operator_report_rail_hourly_stats",
			table: "rail_hourly_stats",
			query: `SELECT line_code, SUM(visits) AS visits, SUM(delay_sum) AS delay_sum, MAX(max_delay) AS max_delay,
			    SUM(early) AS early, SUM(on_time) AS on_time, SUM(late15) AS late15,
			    SUM(late30) AS late30, SUM(late60) AS late60, SUM(late_over60) AS late_over60,
			    MIN(first_ts) AS first_ts
			  FROM rail_hourly_stats
			  WHERE agency_id = ? AND date_hour > ?
			  GROUP BY +line_code`,
			args:          []any{"rodalies", "2026-12-20 10:00"},
			wantSubstrs:   []string{"idx_rail_hourly_agency_hour", "agency_id=? AND date_hour>?"},
			forbidSubstrs: []string{"SCAN rail_hourly_stats", "ANY(", "sqlite_autoindex_rail_hourly_stats_1"},
		},
		{
			name:  "operator_report_rail_daily_station_stats",
			table: "rail_daily_station_stats",
			query: `SELECT stop_name, SUM(visits) AS visits, SUM(delay_sum) AS delay_sum, MAX(max_delay) AS max_delay
			  FROM rail_daily_station_stats
			  WHERE agency_id = ? AND service_date > ?
			  GROUP BY stop_name`,
			args:          []any{"rodalies", "2026-12-14"},
			wantSubstrs:   []string{"idx_rail_daily_agency_date", "agency_id=? AND service_date>?"},
			forbidSubstrs: []string{"SCAN rail_daily_station_stats", "ANY(", "sqlite_autoindex_rail_daily_station_stats_1"},
		},
		{
			name:  "operator_line_report_rail_hourly_stats",
			table: "rail_hourly_stats",
			query: `SELECT substr(date_hour, 12, 2) AS hour, SUM(visits) AS visits, SUM(delay_sum) AS delay_sum, SUM(on_time) AS on_time
			  FROM rail_hourly_stats
			  WHERE agency_id = ? AND line_code = ? AND date_hour > ?
			  GROUP BY substr(date_hour, 12, 2)`,
			args:          []any{"rodalies", "R1", "2026-12-20 10:00"},
			wantSubstrs:   []string{"sqlite_autoindex_rail_hourly_stats_1", "agency_id=? AND line_code=? AND date_hour>?"},
			forbidSubstrs: []string{"SCAN rail_hourly_stats", "ANY("},
		},
		{
			name:  "operator_line_report_rail_daily_station_stats_guarded",
			table: "rail_daily_station_stats",
			query: `SELECT stop_name, SUM(visits) AS visits, SUM(delay_sum) AS delay_sum,
			    MAX(max_delay) AS max_delay, SUM(on_time) AS on_time
			  FROM rail_daily_station_stats
			  WHERE agency_id = ? AND line_code = ? AND service_date > ?
			  GROUP BY +stop_name`,
			args:          []any{"rodalies", "R1", "2026-12-14"},
			wantSubstrs:   []string{"idx_rail_daily_agency_line_date", "agency_id=? AND line_code=? AND service_date>?"},
			forbidSubstrs: []string{"SCAN rail_daily_station_stats", "ANY(", "sqlite_autoindex_rail_daily_station_stats_1"},
		},
		{
			name:  "network_report_rail_hourly_stats",
			table: "rail_hourly_stats",
			query: `SELECT agency_id, line_code, substr(date_hour, 12, 2) AS hour,
			    SUM(visits) AS visits, SUM(delay_sum) AS delay_sum, MAX(max_delay) AS max_delay,
			    SUM(early) AS early, SUM(on_time) AS on_time,
			    SUM(late15 + late30 + late60 + late_over60) AS late,
			    SUM(late30 + late60 + late_over60) AS severe
			  FROM rail_hourly_stats INDEXED BY idx_rail_hourly_agency_hour
			  WHERE agency_id IN (?,?) AND date_hour > ?
			  GROUP BY agency_id, line_code, substr(date_hour, 12, 2)`,
			args:          []any{"rodalies", "fgc", "2026-12-20 10:00"},
			wantSubstrs:   []string{"idx_rail_hourly_agency_hour", "agency_id=? AND date_hour>?"},
			forbidSubstrs: []string{"SCAN rail_hourly_stats", "ANY(", "sqlite_autoindex_rail_hourly_stats_1"},
		},
		{
			name:  "network_report_rail_hourly_station_stats_guarded",
			table: "rail_hourly_station_stats",
			query: `SELECT agency_id, line_code, stop_name, substr(date_hour, 12, 2) AS hour,
			    SUM(visits) AS visits, SUM(delay_sum) AS delay_sum, MAX(max_delay) AS max_delay,
			    SUM(severe) AS severe
			  FROM rail_hourly_station_stats INDEXED BY idx_rail_hourly_station_agency_hour
			  WHERE agency_id IN (?,?) AND date_hour > ?
			  GROUP BY agency_id, line_code, stop_name, substr(date_hour, 12, 2)`,
			args:          []any{"rodalies", "fgc", "2026-12-20 10:00"},
			wantSubstrs:   []string{"idx_rail_hourly_station_agency_hour", "agency_id=? AND date_hour>?"},
			forbidSubstrs: []string{"SCAN rail_hourly_station_stats", "ANY(", "sqlite_autoindex_rail_hourly_station_stats_1"},
		},
		{
			name:          "rail_history_first_date_agency",
			table:         "rail_daily_station_stats",
			query:         `SELECT MIN(service_date) AS d FROM rail_daily_station_stats WHERE agency_id = ?`,
			args:          []any{"rodalies"},
			wantSubstrs:   []string{"idx_rail_daily_agency_date", "agency_id=?"},
			forbidSubstrs: []string{"SCAN rail_daily_station_stats", "ANY("},
		},
		{
			name:          "rail_history_first_date_agency_line",
			table:         "rail_daily_station_stats",
			query:         `SELECT MIN(service_date) AS d FROM rail_daily_station_stats WHERE agency_id = ? AND line_code = ?`,
			args:          []any{"rodalies", "R1"},
			wantSubstrs:   []string{"idx_rail_daily_agency_line_date", "agency_id=? AND line_code=?"},
			forbidSubstrs: []string{"SCAN rail_daily_station_stats", "ANY("},
		},
		{
			name:  "rail_history_daily_agency",
			table: "rail_daily_station_stats",
			query: `SELECT service_date AS date, SUM(visits) AS visits, SUM(delay_sum) AS delay_sum,
			    MAX(max_delay) AS max_delay, SUM(early) AS early, SUM(on_time) AS on_time, SUM(late15) AS late15,
			    SUM(late30) AS late30, SUM(late60) AS late60, SUM(late_over60) AS late_over60
			  FROM rail_daily_station_stats WHERE agency_id = ? AND service_date >= ? AND service_date <= ?
			  GROUP BY service_date ORDER BY service_date`,
			args:          []any{"rodalies", "2026-11-21", "2026-12-21"},
			wantSubstrs:   []string{"idx_rail_daily_agency_date", "agency_id=? AND service_date>? AND service_date<?"},
			forbidSubstrs: []string{"SCAN rail_daily_station_stats", "ANY("},
		},
		{
			name:  "rail_history_daily_agency_line",
			table: "rail_daily_station_stats",
			query: `SELECT service_date AS date, SUM(visits) AS visits, SUM(delay_sum) AS delay_sum,
			    MAX(max_delay) AS max_delay, SUM(early) AS early, SUM(on_time) AS on_time, SUM(late15) AS late15,
			    SUM(late30) AS late30, SUM(late60) AS late60, SUM(late_over60) AS late_over60
			  FROM rail_daily_station_stats WHERE agency_id = ? AND line_code = ? AND service_date >= ? AND service_date <= ?
			  GROUP BY service_date ORDER BY service_date`,
			args:          []any{"rodalies", "R1", "2026-11-21", "2026-12-21"},
			wantSubstrs:   []string{"idx_rail_daily_agency_line_date", "agency_id=? AND line_code=? AND service_date>? AND service_date<?"},
			forbidSubstrs: []string{"SCAN rail_daily_station_stats", "ANY("},
		},
		{
			name:          "rail_history_cancel_since",
			table:         "rail_daily_cancellations",
			query:         `SELECT MIN(service_date) AS d FROM rail_daily_cancellations WHERE agency_id = ?`,
			args:          []any{"rodalies"},
			wantSubstrs:   []string{"idx_rail_daily_cancels_agency_date", "agency_id=?"},
			forbidSubstrs: []string{"SCAN rail_daily_cancellations", "ANY(", "sqlite_autoindex_rail_daily_cancellations_1"},
		},
		{
			name:          "rail_history_cancels_agency",
			table:         "rail_daily_cancellations",
			query:         `SELECT service_date AS date, SUM(cancelled) AS n FROM rail_daily_cancellations WHERE agency_id = ? AND service_date >= ? AND service_date <= ? GROUP BY service_date`,
			args:          []any{"rodalies", "2026-11-21", "2026-12-21"},
			wantSubstrs:   []string{"idx_rail_daily_cancels_agency_date", "agency_id=? AND service_date>? AND service_date<?"},
			forbidSubstrs: []string{"SCAN rail_daily_cancellations", "ANY(", "sqlite_autoindex_rail_daily_cancellations_1"},
		},
		{
			name:          "rail_history_cancels_agency_line",
			table:         "rail_daily_cancellations",
			query:         `SELECT service_date AS date, SUM(cancelled) AS n FROM rail_daily_cancellations WHERE agency_id = ? AND line_code = ? AND service_date >= ? AND service_date <= ? GROUP BY service_date`,
			args:          []any{"rodalies", "R1", "2026-11-21", "2026-12-21"},
			wantSubstrs:   []string{"sqlite_autoindex_rail_daily_cancellations_1", "agency_id=? AND line_code=? AND service_date>? AND service_date<?"},
			forbidSubstrs: []string{"SCAN rail_daily_cancellations", "ANY("},
		},
		{
			name:          "line_delay_stats_hourly_visits_fallback",
			table:         "hourly_line_visit_stats",
			query:         hourlyVisitsSQL,
			args:          hourlyVisitsArgs,
			wantSubstrs:   []string{"date_hour>?"},
			forbidSubstrs: []string{"SCAN hourly_line_visit_stats", "ANY("},
		},
		{
			name:          "line_delay_stats_hourly_logs_fallback",
			table:         "hourly_line_stats",
			query:         hourlyLogsSQL,
			args:          hourlyLogsArgs,
			wantSubstrs:   []string{"date_hour>?"},
			forbidSubstrs: []string{"SCAN hourly_line_stats", "ANY("},
		},
		{
			name:  "monthly_visit_rollup_range",
			table: "hourly_line_visit_stats",
			query: `SELECT line_code, SUM(visit_count) AS visits, SUM(delay_sum) AS delay_sum
			  FROM hourly_line_visit_stats
			  WHERE agency_id = ? AND date_hour >= ? AND date_hour < ?
			  GROUP BY line_code`,
			args:          []any{"mataro", "2026-11-01 00:00", "2026-12-01 00:00"},
			wantSubstrs:   []string{"idx_hourly_visits_agency_hour", "agency_id=? AND date_hour>? AND date_hour<?"},
			forbidSubstrs: []string{"SCAN hourly_line_visit_stats", "ANY(", "sqlite_autoindex_hourly_line_visit_stats_1"},
		},
		{
			name:  "monthly_logs_rollup_range",
			table: "hourly_line_stats",
			query: `SELECT line_code, SUM(sample_count) AS samples, SUM(delay_sum) AS delay_sum
			  FROM hourly_line_stats
			  WHERE agency_id = ? AND date_hour >= ? AND date_hour < ?
			  GROUP BY line_code`,
			args:          []any{"mataro", "2026-11-01 00:00", "2026-12-01 00:00"},
			wantSubstrs:   []string{"idx_hourly_logs_agency_hour", "agency_id=? AND date_hour>? AND date_hour<?"},
			forbidSubstrs: []string{"SCAN hourly_line_stats", "ANY(", "sqlite_autoindex_hourly_line_stats_1"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainPlanLines(t, r, tc.query, tc.args...)
			for _, want := range tc.wantSubstrs {
				if !strings.Contains(plan, want) {
					t.Errorf("%s: expected plan to contain %q\nplan:\n%s", tc.name, want, plan)
				}
			}
			for _, forbid := range tc.forbidSubstrs {
				if strings.Contains(plan, forbid) {
					t.Errorf("%s: plan must NOT contain %q\nplan:\n%s", tc.name, forbid, plan)
				}
			}
		})
	}
}

func TestLineDelayStatsHourlyCutoffBoundaryAndDST(t *testing.T) {
	h := newTestHistoryDB(t)
	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	insertHourly := func(line, dateHour string, ts int64, count int) {
		t.Helper()
		if _, err := h.run(`
			INSERT INTO hourly_line_visit_stats
			  (agency_id, line_code, date_hour, visit_count, sample_count, delay_sum, max_delay_mins, on_time_count, early_count, late_count, timestamp)
			VALUES ('mataro', ?, ?, ?, ?, ?, 4, ?, 0, 0, ?)`,
			line, dateHour, count, count, float64(count)*2.0, count, float64(ts),
		); err != nil {
			t.Fatalf("insert hourly_line_visit_stats (%s %s): %v", line, dateHour, err)
		}
		if _, err := h.run(`
			INSERT INTO hourly_line_stats
			  (agency_id, line_code, agency, date_hour, sample_count, avg_delay_mins, delay_sum, max_delay_mins, on_time_count, early_count, late_count, timestamp)
			VALUES ('mataro', ?, 'Mataró Bus', ?, ?, 2.0, ?, 4, ?, 0, 0, ?)`,
			line, dateHour, count, float64(count)*2.0, count, float64(ts),
		); err != nil {
			t.Fatalf("insert hourly_line_stats (%s %s): %v", line, dateHour, err)
		}
	}

	assertBothCount := func(t *testing.T, line string, cutoff int64, want float64) {
		t.Helper()
		vq, vargs := lineDelayStatsHourlyVisitsQuery([]string{line}, float64(cutoff))
		vrow, err := r.get(vq, vargs...)
		if err != nil {
			t.Fatalf("hourly visits query: %v", err)
		}
		gotV := 0.0
		if vrow != nil {
			gotV = vrow.Num("totalVisits")
		}
		if gotV != want {
			t.Errorf("hourly_visits(%s) = %v, want %v", line, gotV, want)
		}

		lq, largs := lineDelayStatsHourlyLogsQuery([]string{line}, float64(cutoff))
		lrow, err := r.get(lq, largs...)
		if err != nil {
			t.Fatalf("hourly logs query: %v", err)
		}
		gotL := 0.0
		if lrow != nil {
			gotL = lrow.Num("totalSamples")
		}
		if gotL != want {
			t.Errorf("hourly_logs(%s) = %v, want %v", line, gotL, want)
		}
	}

	t.Run("cutoff_hour_residual_timestamp_boundary", func(t *testing.T) {
		// Bucket 10:00 has MIN(ts) = 10:15.
		// Cutoff at 10:30 shares date_hour "2026-06-10 10:00", so residual timestamp >= cutoff must exclude it.
		// Cutoff at 10:15 includes it. Bucket 09:00 is excluded by date_hour >= cutoffHour.
		ts09 := time.Date(2026, 6, 10, 9, 45, 0, 0, madrid).UnixMilli()
		ts10 := time.Date(2026, 6, 10, 10, 15, 0, 0, madrid).UnixMilli()
		ts11 := time.Date(2026, 6, 10, 11, 5, 0, 0, madrid).UnixMilli()
		insertHourly("L1", "2026-06-10 09:00", ts09, 3)
		insertHourly("L1", "2026-06-10 10:00", ts10, 5)
		insertHourly("L1", "2026-06-10 11:00", ts11, 7)

		cutoff1030 := time.Date(2026, 6, 10, 10, 30, 0, 0, madrid).UnixMilli()
		assertBothCount(t, "L1", cutoff1030, 7)

		cutoff1015 := time.Date(2026, 6, 10, 10, 15, 0, 0, madrid).UnixMilli()
		assertBothCount(t, "L1", cutoff1015, 12)
	})

	t.Run("spring_forward_dst_2026_03_29", func(t *testing.T) {
		// 2026-03-29 in Europe/Madrid: 01:59:59 CET (+01) -> 03:00:00 CEST (+02).
		ts01 := time.Date(2026, 3, 29, 0, 20, 0, 0, time.UTC).UnixMilli() // 01:20 CET
		ts03 := time.Date(2026, 3, 29, 1, 10, 0, 0, time.UTC).UnixMilli() // 03:10 CEST
		insertHourly("L2", "2026-03-29 01:00", ts01, 4)
		insertHourly("L2", "2026-03-29 03:00", ts03, 6)

		// Cutoff 01:10 CET -> includes both 01:00 and 03:00.
		assertBothCount(t, "L2", time.Date(2026, 3, 29, 0, 10, 0, 0, time.UTC).UnixMilli(), 10)
		// Cutoff 01:30 CET -> excludes 01:00 (ts 01:20 < 01:30), includes 03:00.
		assertBothCount(t, "L2", time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC).UnixMilli(), 6)
		// Cutoff 03:05 CEST -> excludes 01:00 by date_hour, includes 03:00.
		assertBothCount(t, "L2", time.Date(2026, 3, 29, 1, 5, 0, 0, time.UTC).UnixMilli(), 6)
	})

	t.Run("fall_back_dst_2026_10_25", func(t *testing.T) {
		// 2026-10-25 in Europe/Madrid: 02:00-02:59 CEST (00:00-00:59 UTC), then 02:00-02:59 CET (01:00-01:59 UTC).
		ts01 := time.Date(2026, 10, 24, 23, 50, 0, 0, time.UTC).UnixMilli() // 01:50 CEST
		ts02b := time.Date(2026, 10, 25, 1, 10, 0, 0, time.UTC).UnixMilli() // 02:10 CET (second 02:00 hour)
		ts03 := time.Date(2026, 10, 25, 2, 5, 0, 0, time.UTC).UnixMilli()   // 03:05 CET
		insertHourly("L3", "2026-10-25 01:00", ts01, 2)
		insertHourly("L3", "2026-10-25 02:00", ts02b, 5)
		insertHourly("L3", "2026-10-25 03:00", ts03, 8)

		// Cutoff at 02:30 CEST (00:30 UTC): date_hour is "2026-10-25 02:00"; ts02b (01:10 UTC) >= 00:30 UTC -> included.
		assertBothCount(t, "L3", time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC).UnixMilli(), 13)
		// Cutoff at 02:30 CET (01:30 UTC): date_hour is "2026-10-25 02:00"; ts02b (01:10 UTC) < 01:30 UTC -> excluded by residual timestamp check.
		assertBothCount(t, "L3", time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC).UnixMilli(), 8)
	})
}
