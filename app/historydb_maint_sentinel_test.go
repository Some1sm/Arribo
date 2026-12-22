package main

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// TestAggregateHourlyStatsExcludesSentinelDelays verifies that
// aggregateHourlyStats excludes rows with delay_mins <= -15 and preserves
// on_time_count + early_count + late_count == sample_count.
func TestAggregateHourlyStatsExcludesSentinelDelays(t *testing.T) {
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "h.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("init")
	}
	defer h.close()

	t1 := float64(time.Date(2026, 11, 10, 8, 15, 0, 0, madrid).UnixMilli())
	t2 := float64(time.Date(2026, 11, 10, 9, 15, 0, 0, madrid).UnixMilli())
	insertLog := func(line string, delay, ts float64) {
		h.writeMu.Lock()
		defer h.writeMu.Unlock()
		if _, err := h.run(`
			INSERT INTO delay_logs
			  (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, timestamp, agency_id, mode)
			VALUES ('v1', ?, ?, 'Mataró Bus', 's1', 'Stop', ?, ?, 'mataro', 'bus')`,
			line, line, delay, ts); err != nil {
			t.Fatalf("insert delay_log: %v", err)
		}
	}

	// Hour 08:00: valid delays -5 (early), 0 (on_time), 2 (on_time), 7 (late)
	// plus sentinels -15 (boundary) and -42.
	for _, d := range []float64{-5, 0, 2, 7, -15, -42} {
		insertLog("L1", d, t1)
	}
	// Hour 09:00: sentinel-only rows.
	insertLog("L1", -15, t2)
	insertLog("L1", -99, t2)

	if _, err := h.aggregateHourlyStats(); err != nil {
		t.Fatalf("aggregateHourlyStats: %v", err)
	}

	rows, err := h.all(`SELECT date_hour, sample_count, delay_sum, avg_delay_mins, max_delay_mins,
	  on_time_count, early_count, late_count FROM hourly_line_stats ORDER BY date_hour`)
	if err != nil {
		t.Fatalf("query hourly_line_stats: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 valid bucket (sentinel-only hour excluded), got %d: %s", len(rows), toJSON(rows))
	}
	r := rows[0]
	if jsString(r.Get("date_hour")) != "2026-11-10 08:00" ||
		r.Num("sample_count") != 4 || r.Num("delay_sum") != 4 || r.Num("avg_delay_mins") != 1 ||
		r.Num("max_delay_mins") != 7 || r.Num("on_time_count") != 2 ||
		r.Num("early_count") != 1 || r.Num("late_count") != 1 {
		t.Errorf("unexpected hourly_line_stats row: %s", toJSON(r))
	}
	if r.Num("on_time_count")+r.Num("early_count")+r.Num("late_count") != r.Num("sample_count") {
		t.Errorf("bucket sum conservation violated: %s", toJSON(r))
	}
}

// TestMigrateRepairsSentinelTaintedRollups verifies that HistoryDB.migrate()
// repairs sentinel-tainted buckets in hourly_line_stats, rail_hourly_stats,
// and rail_daily_station_stats within the retained raw window, preserves
// pre-retention history, avoids double-counting unfolded raw rows, and is a
// no-op on subsequent startups.
func TestMigrateRepairsSentinelTaintedRollups(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "h.db")
	t.Setenv("DB_PATH", dbPath)
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("init")
	}

	// Simulate an existing pre-fix database by removing the one-time migration marker.
	h.writeMu.Lock()
	if _, err := h.run(`DELETE FROM schema_migrations WHERE name = ?`, validDelayRollupRepairMigration); err != nil {
		h.writeMu.Unlock()
		t.Fatalf("delete migration marker: %v", err)
	}

	// Raw timestamps inside retained window.
	h1Ts := float64(time.Date(2026, 11, 10, 8, 20, 0, 0, madrid).UnixMilli())
	h2Ts := float64(time.Date(2026, 11, 10, 9, 20, 0, 0, madrid).UnixMilli())
	r1Ts := float64(time.Date(2026, 11, 10, 10, 15, 0, 0, madrid).UnixMilli())
	r2Ts := float64(time.Date(2026, 11, 11, 11, 15, 0, 0, madrid).UnixMilli())

	// Seed delay_logs: H1 has 3 valid (-2, 1, 5) + 2 sentinels (-15, -80) folded,
	// plus 1 unfolded valid row (+4) after hourly_rollup_progress.last_id.
	// H2 has 1 sentinel-only row (-25) folded.
	newestID := func(table string) float64 {
		row, err := h.getWriter("SELECT MAX(id) AS id FROM " + table)
		if err != nil {
			t.Fatalf("newest id of %s: %v", table, err)
		}
		return row.Num("id")
	}
	insertDelay := func(line string, delay, ts float64) float64 {
		_, err := h.run(`
			INSERT INTO delay_logs
			  (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, timestamp, agency_id, mode)
			VALUES ('v1', ?, ?, 'Mataró Bus', 's1', 'Stop', ?, ?, 'mataro', 'bus')`,
			line, line, delay, ts)
		if err != nil {
			t.Fatalf("insert delay_log: %v", err)
		}
		return newestID("delay_logs")
	}
	insertDelay("L1", -2, h1Ts)
	insertDelay("L1", 1, h1Ts+1000)
	insertDelay("L1", 5, h1Ts+2000)
	insertDelay("L1", -15, h1Ts+3000)
	insertDelay("L1", -80, h1Ts+4000)
	lastFoldedDelayID := insertDelay("L1", -25, h2Ts)
	// Unfolded row in H1: must NOT be folded by repair, so subsequent rollup folds it once.
	insertDelay("L1", 4, h1Ts+5000)

	if _, err := h.run(`INSERT INTO hourly_rollup_progress (singleton, last_id) VALUES (1, ?)`, lastFoldedDelayID); err != nil {
		t.Fatalf("set hourly_rollup_progress: %v", err)
	}
	// Tainted hourly_line_stats rows (H1 mixed, H2 sentinel-only, plus pre-retention 2025-01-01).
	if _, err := h.run(`
		INSERT INTO hourly_line_stats
		  (agency_id, line_code, agency, date_hour, sample_count, delay_sum, avg_delay_mins, max_delay_mins, on_time_count, early_count, late_count, timestamp)
		VALUES
		  ('mataro', 'L1', 'Mataró Bus', '2026-11-10 08:00', 5, -91, -18.2, 5, 1, 1, 1, ?),
		  ('mataro', 'L1', 'Mataró Bus', '2026-11-10 09:00', 1, -25, -25.0, -25, 0, 0, 0, ?),
		  ('mataro', 'L1', 'Mataró Bus', '2025-01-01 08:00', 10, 20, 2.0, 6, 7, 1, 1, 1735714800000)`,
		h1Ts, h2Ts); err != nil {
		t.Fatalf("insert tainted hourly_line_stats: %v", err)
	}

	// Seed stop_visits for rail: R1/D1 has 2 valid (-2, 8) + 1 sentinel (-15) folded,
	// plus 1 unfolded valid visit (3) after rail_rollup_progress.last_id.
	// R2/D2 has 1 sentinel-only visit (-90) folded.
	insertVisit := func(agency, veh, line, stop string, delay, ts float64) float64 {
		_, err := h.run(`
			INSERT INTO stop_visits
			  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
			VALUES (?, ?, '', ?, ?, ?, ?, 1, ?, 'rail')`,
			veh, line, stop, ts, ts, delay, agency)
		if err != nil {
			t.Fatalf("insert stop_visit: %v", err)
		}
		return newestID("stop_visits")
	}
	insertVisit("renfe_rodalies", "v1", "R1", "Mataró", -2, r1Ts)
	insertVisit("renfe_rodalies", "v2", "R1", "Mataró", 8, r1Ts+1000)
	insertVisit("renfe_rodalies", "v3", "R1", "Mataró", -15, r1Ts+2000)
	lastFoldedRailID := insertVisit("renfe_rodalies", "v4", "R2", "Sants", -90, r2Ts)
	// Unfolded valid visit in R1/D1.
	insertVisit("renfe_rodalies", "v5", "R1", "Mataró", 3, r1Ts+3000)

	if _, err := h.run(`INSERT INTO rail_rollup_progress (singleton, last_id) VALUES (1, ?)`, lastFoldedRailID); err != nil {
		t.Fatalf("set rail_rollup_progress: %v", err)
	}
	// Tainted rail_hourly_stats (R1 mixed, R2 sentinel-only, plus pre-retention 2025-01-01).
	if _, err := h.run(`
		INSERT INTO rail_hourly_stats
		  (agency_id, line_code, date_hour, visits, delay_sum, max_delay, early, on_time, late15, late30, late60, late_over60, first_ts)
		VALUES
		  ('renfe_rodalies', 'R1', '2026-11-10 10:00', 3, -9, 8, 2, 0, 1, 0, 0, 0, ?),
		  ('renfe_rodalies', 'R2', '2026-11-11 11:00', 1, -90, -90, 1, 0, 0, 0, 0, 0, ?),
		  ('renfe_rodalies', 'R1', '2025-01-01 08:00', 50, 100, 20, 2, 40, 8, 0, 0, 0, 1735714800000)`,
		r1Ts, r2Ts); err != nil {
		t.Fatalf("insert tainted rail_hourly_stats: %v", err)
	}
	// Tainted rail_daily_station_stats (D1 mixed, D2 sentinel-only, plus pre-retention 2025-01-01).
	if _, err := h.run(`
		INSERT INTO rail_daily_station_stats
		  (agency_id, line_code, stop_name, service_date, visits, delay_sum, max_delay, early, on_time, late15, late30, late60, late_over60, first_ts)
		VALUES
		  ('renfe_rodalies', 'R1', 'Mataró', '2026-11-10', 3, -9, 8, 2, 0, 1, 0, 0, 0, ?),
		  ('renfe_rodalies', 'R2', 'Sants', '2026-11-11', 1, -90, -90, 1, 0, 0, 0, 0, 0, ?),
		  ('renfe_rodalies', 'R1', 'Mataró', '2025-01-01', 50, 100, 20, 2, 40, 8, 0, 0, 0, 1735714800000)`,
		r1Ts, r2Ts); err != nil {
		t.Fatalf("insert tainted rail_daily_station_stats: %v", err)
	}
	h.writeMu.Unlock()
	h.close()

	// Re-open DB: migrate() runs the one-time repair.
	h2 := newHistoryDB()
	if !h2.init() {
		t.Fatal("re-init")
	}
	defer h2.close()

	// 1. Verify hourly_line_stats: H1 repaired (3 valid folded rows), H2 deleted, 2025-01-01 preserved.
	h1, err := h2.get(`SELECT * FROM hourly_line_stats WHERE date_hour = '2026-11-10 08:00'`)
	if err != nil || h1 == nil {
		t.Fatalf("H1 missing: %v", err)
	}
	if h1.Num("sample_count") != 3 || h1.Num("delay_sum") != 4 || h1.Num("max_delay_mins") != 5 ||
		h1.Num("early_count") != 1 || h1.Num("on_time_count") != 1 || h1.Num("late_count") != 1 {
		t.Errorf("H1 not repaired accurately: %s", toJSON(h1))
	}
	if h2Row, _ := h2.get(`SELECT * FROM hourly_line_stats WHERE date_hour = '2026-11-10 09:00'`); h2Row != nil {
		t.Errorf("sentinel-only H2 should have been deleted: %s", toJSON(h2Row))
	}
	if hOld, _ := h2.get(`SELECT * FROM hourly_line_stats WHERE date_hour = '2025-01-01 08:00'`); hOld == nil || hOld.Num("sample_count") != 10 {
		t.Errorf("pre-retention hourly_line_stats row lost or altered: %s", toJSON(hOld))
	}

	// 2. Verify rail_hourly_stats: R1 repaired (2 valid folded visits), R2 deleted, 2025-01-01 preserved.
	r1, err := h2.get(`SELECT * FROM rail_hourly_stats WHERE date_hour = '2026-11-10 10:00'`)
	if err != nil || r1 == nil {
		t.Fatalf("R1 missing: %v", err)
	}
	if r1.Num("visits") != 2 || r1.Num("delay_sum") != 6 || r1.Num("max_delay") != 8 ||
		r1.Num("early") != 1 || r1.Num("on_time") != 0 || r1.Num("late15") != 1 {
		t.Errorf("R1 not repaired accurately: %s", toJSON(r1))
	}
	if r2Row, _ := h2.get(`SELECT * FROM rail_hourly_stats WHERE date_hour = '2026-11-11 11:00'`); r2Row != nil {
		t.Errorf("sentinel-only R2 should have been deleted: %s", toJSON(r2Row))
	}
	if rOld, _ := h2.get(`SELECT * FROM rail_hourly_stats WHERE date_hour = '2025-01-01 08:00'`); rOld == nil || rOld.Num("visits") != 50 {
		t.Errorf("pre-retention rail_hourly_stats row lost or altered: %s", toJSON(rOld))
	}

	// 3. Verify rail_daily_station_stats: D1 repaired, D2 deleted, 2025-01-01 preserved.
	d1, err := h2.get(`SELECT * FROM rail_daily_station_stats WHERE service_date = '2026-11-10'`)
	if err != nil || d1 == nil {
		t.Fatalf("D1 missing: %v", err)
	}
	if d1.Num("visits") != 2 || d1.Num("delay_sum") != 6 || d1.Num("max_delay") != 8 ||
		d1.Num("early") != 1 || d1.Num("on_time") != 0 || d1.Num("late15") != 1 {
		t.Errorf("D1 not repaired accurately: %s", toJSON(d1))
	}
	if d2Row, _ := h2.get(`SELECT * FROM rail_daily_station_stats WHERE service_date = '2026-11-11'`); d2Row != nil {
		t.Errorf("sentinel-only D2 should have been deleted: %s", toJSON(d2Row))
	}
	if dOld, _ := h2.get(`SELECT * FROM rail_daily_station_stats WHERE service_date = '2025-01-01'`); dOld == nil || dOld.Num("visits") != 50 {
		t.Errorf("pre-retention rail_daily_station_stats row lost or altered: %s", toJSON(dOld))
	}

	// 4. Subsequent incremental rollups fold ONLY the unfolded rows (no double-counting).
	if _, err := h2.aggregateHourlyStats(); err != nil {
		t.Fatalf("post-repair aggregateHourlyStats: %v", err)
	}
	h1After, _ := h2.get(`SELECT * FROM hourly_line_stats WHERE date_hour = '2026-11-10 08:00'`)
	if h1After.Num("sample_count") != 4 || h1After.Num("delay_sum") != 8 || h1After.Num("late_count") != 2 {
		t.Errorf("H1 after incremental fold: %s", toJSON(h1After))
	}
	if _, err := h2.aggregateRailHistory(); err != nil {
		t.Fatalf("post-repair aggregateRailHistory: %v", err)
	}
	r1After, _ := h2.get(`SELECT * FROM rail_hourly_stats WHERE date_hour = '2026-11-10 10:00'`)
	if r1After.Num("visits") != 3 || r1After.Num("delay_sum") != 9 || r1After.Num("on_time") != 1 {
		t.Errorf("R1 after incremental fold: %s", toJSON(r1After))
	}
	d1After, _ := h2.get(`SELECT * FROM rail_daily_station_stats WHERE service_date = '2026-11-10'`)
	if d1After.Num("visits") != 3 || d1After.Num("delay_sum") != 9 || d1After.Num("on_time") != 1 {
		t.Errorf("D1 after incremental fold: %s", toJSON(d1After))
	}

	// 5. Subsequent openSchema() is a no-op (migration marker remains unchanged).
	m1, err := h2.get(`SELECT applied_at FROM schema_migrations WHERE name = ?`, validDelayRollupRepairMigration)
	if err != nil || m1 == nil {
		t.Fatalf("migration marker missing: %v", err)
	}
	if err := h2.openSchema(); err != nil {
		t.Fatalf("second openSchema: %v", err)
	}
	m2, _ := h2.get(`SELECT applied_at FROM schema_migrations WHERE name = ?`, validDelayRollupRepairMigration)
	if m2 == nil || m2.Num("applied_at") != m1.Num("applied_at") {
		t.Errorf("second openSchema re-ran repair: before=%s after=%s", toJSON(m1), toJSON(m2))
	}
}

func TestMigrateLegacyStopVisitsAndRepairRailRollupsEdgeCases(t *testing.T) {
	// 1. Pre-seed a legacy SQLite DB missing stop_visits.measured_method,
	//    stop_visits.trip_agrees, and several legacy columns added by migrate().
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open legacy: %v", err)
	}
	legacyDDL := `
		CREATE TABLE stop_visits (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			vehicle_id TEXT NOT NULL,
			line_code TEXT NOT NULL,
			direction TEXT DEFAULT '',
			stop_name TEXT NOT NULL,
			first_ts INTEGER NOT NULL,
			last_ts INTEGER NOT NULL,
			delay_mins INTEGER NOT NULL,
			sample_count INTEGER NOT NULL,
			scheduled_time TEXT DEFAULT '',
			actual_time TEXT DEFAULT '',
			times_source TEXT DEFAULT '',
			is_realtime INTEGER DEFAULT 1,
			measured_delay_mins INTEGER,
			source TEXT DEFAULT 'live'
		);
		INSERT INTO stop_visits (vehicle_id, line_code, stop_name, first_ts, last_ts, delay_mins, sample_count)
		VALUES ('2675', 'L1', 'Rodalies', 1763546400000, 1763546400000, 2, 1);
	`
	if _, err := rawDB.Exec(legacyDDL); err != nil {
		rawDB.Close()
		t.Fatalf("exec legacy DDL: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close legacy DB: %v", err)
	}

	t.Setenv("DB_PATH", dbPath)
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("HistoryDB.init on legacy DB failed")
	}
	defer h.close()

	for _, col := range []string{"measured_method", "trip_agrees", "agency_id", "mode"} {
		info, err := h.get("SELECT 1 AS ok FROM pragma_table_info('stop_visits') WHERE name = ?", col)
		ok := info != nil
		if err != nil || !ok {
			t.Fatalf("expected migrated stop_visits column %q: ok=%v err=%v", col, ok, err)
		}
	}
	row, err := h.get(`SELECT vehicle_id, measured_method, trip_agrees, agency_id, mode FROM stop_visits WHERE vehicle_id = '2675'`)
	if err != nil || row == nil {
		t.Fatalf("migrated stop_visits row missing: row=%v err=%v", row, err)
	}
	if row.Str("measured_method") != "" || row.Get("trip_agrees") != nil || row.Str("agency_id") != "mataro" || row.Str("mode") != "bus" {
		t.Errorf("unexpected migrated stop_visits defaults: %s", toJSON(row))
	}

	// 2. repairRailRollupsLocked early exits and fallback branches on a clean DB.
	h2 := newTestHistoryDB(t)

	// 2a. Empty rail_hourly_stats & rail_daily_station_stats -> returns nil immediately.
	h2.writeMu.Lock()
	if err := h2.repairRailRollupsLocked(); err != nil {
		h2.writeMu.Unlock()
		t.Fatalf("empty rail rollups repairRailRollupsLocked: %v", err)
	}

	// 2b. Populated rail_hourly_stats, no rail_rollup_progress, empty stop_visits -> maxID <= 0 early exit.
	if _, err := h2.run(`
		INSERT INTO rail_hourly_stats
		  (agency_id, line_code, date_hour, visits, delay_sum, max_delay, early, on_time, late15, late30, late60, late_over60, first_ts)
		VALUES ('renfe_rodalies', 'R1', '2025-01-01 08:00', 5, 10, 4, 0, 5, 0, 0, 0, 0, 1735714800000)`); err != nil {
		h2.writeMu.Unlock()
		t.Fatalf("seed rail_hourly_stats: %v", err)
	}
	if err := h2.repairRailRollupsLocked(); err != nil {
		h2.writeMu.Unlock()
		t.Fatalf("maxID==0 repairRailRollupsLocked: %v", err)
	}

	// 2c. Valid-only stop_visits with no rail_rollup_progress -> fallback MAX(id) > 0, zero sentinels early return.
	validTs := float64(time.Date(2026, 11, 10, 10, 15, 0, 0, madrid).UnixMilli())
	if _, err := h2.run(`
		INSERT INTO stop_visits
		  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
		VALUES ('t1', 'R1', '', 'Mataró', ?, ?, 2, 1, 'renfe_rodalies', 'rail')`, validTs, validTs); err != nil {
		h2.writeMu.Unlock()
		t.Fatalf("seed valid rail stop_visit: %v", err)
	}
	if err := h2.repairRailRollupsLocked(); err != nil {
		h2.writeMu.Unlock()
		t.Fatalf("zero-sentinel repairRailRollupsLocked: %v", err)
	}

	// 2d. Sentinel row with last_ts=0 (madrid_datetime(0) == "" -> unparseable date_hour=":00" & service_date="")
	//     exercises the non-window fallback queries for both rail_hourly_stats and rail_daily_station_stats.
	if _, err := h2.run(`
		INSERT INTO rail_daily_station_stats
		  (agency_id, line_code, stop_name, service_date, visits, delay_sum, max_delay, early, on_time, late15, late30, late60, late_over60, first_ts)
		VALUES ('renfe_rodalies', 'R1', 'Mataró', '', 1, -99, -99, 1, 0, 0, 0, 0, 0, 0)`); err != nil {
		h2.writeMu.Unlock()
		t.Fatalf("seed rail_daily_station_stats fallback row: %v", err)
	}
	if _, err := h2.run(`
		INSERT INTO rail_hourly_stats
		  (agency_id, line_code, date_hour, visits, delay_sum, max_delay, early, on_time, late15, late30, late60, late_over60, first_ts)
		VALUES ('renfe_rodalies', 'R1', ':00', 1, -99, -99, 1, 0, 0, 0, 0, 0, 0)`); err != nil {
		h2.writeMu.Unlock()
		t.Fatalf("seed rail_hourly_stats fallback row: %v", err)
	}
	if _, err := h2.run(`
		INSERT INTO stop_visits
		  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
		VALUES ('t0', 'R1', '', 'Mataró', 0, 0, -99, 1, 'renfe_rodalies', 'rail')`); err != nil {
		h2.writeMu.Unlock()
		t.Fatalf("seed zero-ts sentinel stop_visit: %v", err)
	}
	if err := h2.repairRailRollupsLocked(); err != nil {
		h2.writeMu.Unlock()
		t.Fatalf("fallback date_hour/service_date repairRailRollupsLocked: %v", err)
	}
	h2.writeMu.Unlock()

	if r, _ := h2.get(`SELECT * FROM rail_hourly_stats WHERE date_hour = ':00'`); r != nil {
		t.Errorf("expected sentinel-only fallback rail_hourly_stats row to be deleted, got %s", toJSON(r))
	}
	if r, _ := h2.get(`SELECT * FROM rail_daily_station_stats WHERE service_date = ''`); r != nil {
		t.Errorf("expected sentinel-only fallback rail_daily_station_stats row to be deleted, got %s", toJSON(r))
	}
}
