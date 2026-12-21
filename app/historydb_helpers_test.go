package main

import (
	"database/sql/driver"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"
)

func TestTimesProvenanceHelpers(t *testing.T) {
	// hasStoredTimes & classifyTimes
	cases := []struct {
		name string
		row  *Obj
		want string
	}{
		{"nil row", nil, provNone},
		{"missing scheduledTime", O("actualTime", "10:05"), provNone},
		{"empty actualTime", O("scheduledTime", "10:00", "actualTime", ""), provNone},
		{"observed default", O("scheduledTime", "10:00", "actualTime", "10:02"), provObserved},
		{"observed unknown source", O("scheduledTime", "10:00", "actualTime", "10:02", "timesSource", "siri"), provObserved},
		{"derived live", O("scheduledTime", "10:00", "actualTime", "10:02", "timesSource", timesSourceDerivedLive), timesSourceDerivedLive},
		{"derived backfill", O("scheduledTime", "10:00", "actualTime", "10:02", "timesSource", timesSourceDerivedBackfill), timesSourceDerivedBackfill},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyTimes(tc.row); got != tc.want {
				t.Errorf("classifyTimes = %q, want %q", got, tc.want)
			}
		})
	}

	// countTimesProvenance
	rows := []*Obj{
		nil,
		O("scheduledTime", "10:00", "actualTime", "10:01"),
		O("scheduledTime", "10:00", "actualTime", "10:02", "timesSource", timesSourceDerivedLive),
		O("scheduledTime", "10:00", "actualTime", "10:03", "timesSource", timesSourceDerivedBackfill),
		O("scheduledTime", "10:00", "actualTime", "10:04", "timesSource", timesSourceDerivedBackfill),
	}
	counts := countTimesProvenance(rows)
	if counts.observed != 1 || counts.derived != 1 || counts.backfill != 2 || counts.none != 1 {
		t.Fatalf("unexpected provCounts: %+v", counts)
	}

	// summariseTimesProvenance — all branches
	sumCases := []struct {
		name string
		c    provCounts
		want string
	}{
		{"none", provCounts{none: 3}, provNone},
		{"observed only", provCounts{observed: 2, none: 1}, provObserved},
		{"derived only", provCounts{derived: 1}, timesSourceDerivedLive},
		{"backfill only", provCounts{backfill: 4}, timesSourceDerivedBackfill},
		{"mixed observed+derived", provCounts{observed: 1, derived: 1}, provMixed},
		{"mixed derived+backfill", provCounts{derived: 1, backfill: 1}, provMixed},
		{"mixed all three", provCounts{observed: 1, derived: 1, backfill: 1}, provMixed},
	}
	for _, tc := range sumCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := summariseTimesProvenance(tc.c); got != tc.want {
				t.Errorf("summariseTimesProvenance(%+v) = %q, want %q", tc.c, got, tc.want)
			}
		})
	}
}

func TestStopCoordsMapAndDistance(t *testing.T) {
	origRoot := appRoot
	tmpRoot := t.TempDir()
	appRoot = tmpRoot
	t.Cleanup(func() { appRoot = origRoot })

	h := &HistoryDB{}
	// 1. Missing file returns empty map and does NOT set stopCoordsLoaded.
	if m := h.stopCoordsMap(); len(m) != 0 || h.stopCoordsLoaded {
		t.Fatalf("expected empty map and stopCoordsLoaded=false when file missing, got len=%d loaded=%v", len(m), h.stopCoordsLoaded)
	}

	// 2. Write synthetic mataro_paradas.json in { "message": [...] } format.
	paradasDir := filepath.Join(tmpRoot, "data", "cities", "mataro")
	if err := os.MkdirAll(paradasDir, 0o755); err != nil {
		t.Fatal(err)
	}
	paradasPath := filepath.Join(paradasDir, "mataro_paradas.json")
	payload := `{"message":[
		{"name":"Stop Alpha - Platform 1","latitude":41.5400,"longitude":2.4400},
		{"name":"Stop Beta","latitude":41.5450,"longitude":2.4450},
		{"name":"","latitude":41.5400,"longitude":2.4400},
		{"name":"Bad Coords","latitude":"nope","longitude":2.4400},
		null
	]}`
	if err := os.WriteFile(paradasPath, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}

	m := h.stopCoordsMap()
	if len(m) != 2 || !h.stopCoordsLoaded {
		t.Fatalf("expected 2 parsed stops and stopCoordsLoaded=true, got len=%d loaded=%v", len(m), h.stopCoordsLoaded)
	}
	// Cached read returns immediately even if file is deleted.
	_ = os.Remove(paradasPath)
	if m2 := h.stopCoordsMap(); len(m2) != 2 {
		t.Fatalf("expected cached stopCoordsMap of len 2, got %d", len(m2))
	}

	// stopDistance checks.
	if got := h.stopDistance("", "Stop Beta"); got != nil {
		t.Errorf("stopDistance empty = %v, want nil", got)
	}
	if got := h.stopDistance("Stop Alpha", "stop alpha"); got != 0.0 {
		t.Errorf("stopDistance same = %v, want 0", got)
	}
	if got := h.stopDistance("Stop Alpha", "Unknown Stop"); got != nil {
		t.Errorf("stopDistance unknown = %v, want nil", got)
	}
	d, ok := h.stopDistance("Stop Alpha - Extra", "Stop Beta").(float64)
	if !ok || d <= 0 {
		t.Fatalf("expected positive float64 distance, got %v", d)
	}

	// 3. Array top-level JSON format on a fresh HistoryDB.
	if err := os.WriteFile(paradasPath, []byte(`[{"name":"Stop Gamma","latitude":41.55,"longitude":2.45}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	h2 := &HistoryDB{}
	if m3 := h2.stopCoordsMap(); len(m3) != 1 {
		t.Fatalf("expected array-format stopCoordsMap len=1, got %d", len(m3))
	}
}

func TestGetVehicleTrailCutoffAndOrdering(t *testing.T) {
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "trail.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("init failed")
	}
	defer h.close()

	now := float64(nowMs())
	insertSnap := func(vid string, lat, lon, speed, bearing, delay, ts float64) {
		h.writeMu.Lock()
		defer h.writeMu.Unlock()
		if _, err := h.run(`
			INSERT INTO vehicle_snapshots
			  (vehicle_id, line_id, line_code, agency, lat, lon, speed_kmh, bearing, delay_mins, timestamp, agency_id, mode)
			VALUES (?, '1', 'L1', 'Mataró Bus', ?, ?, ?, ?, ?, ?, 'mataro', 'bus')`,
			vid, lat, lon, speed, bearing, delay, ts); err != nil {
			t.Fatalf("insert vehicle_snapshots: %v", err)
		}
	}

	// Outside 30-min cutoff (90 min ago) -> excluded.
	insertSnap("2675", 41.53, 2.43, 18, 90, 2, now-90*60*1000)
	// Inside 30-min cutoff (inserted out of chronological order to verify ORDER BY timestamp ASC).
	insertSnap("2675", 41.542, 2.442, 24, 110, 4, now-5*60*1000)
	insertSnap("2675", 41.540, 2.440, 20, 100, 3, now-15*60*1000)
	// Different vehicle -> excluded.
	insertSnap("2676", 41.55, 2.45, 15, 45, 1, now-5*60*1000)

	trail := h.getVehicleTrail("2675", 30)
	if len(trail) != 2 {
		t.Fatalf("expected 2 trail points within 30m for 2675, got %d: %s", len(trail), toJSON(trail))
	}
	p0, p1 := asObj(trail[0]), asObj(trail[1])
	if p0.Num("timestamp") >= p1.Num("timestamp") {
		t.Errorf("expected ascending timestamp order: p0=%v p1=%v", p0.Num("timestamp"), p1.Num("timestamp"))
	}
	if p0.Num("speedKmh") != 20 || p1.Num("delayMins") != 4 {
		t.Errorf("unexpected trail fields: p0=%s p1=%s", toJSON(p0), toJSON(p1))
	}

	// Closed DB returns empty slice.
	h.close()
	if got := h.getVehicleTrail("2675", 30); len(got) != 0 {
		t.Fatalf("expected empty trail on closed DB, got %d", len(got))
	}
}

func TestRepairSentinelRollupsAndHourlyEdgeCases(t *testing.T) {
	// 1. Nil connection returns error.
	unopened := &HistoryDB{}
	if err := unopened.repairSentinelRollups(); err == nil {
		t.Fatalf("expected error on nil conn repairSentinelRollups")
	}

	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "repair.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("init failed")
	}
	defer h.close()

	// 2. Idempotent no-op when migration marker already exists.
	if err := h.repairSentinelRollups(); err != nil {
		t.Fatalf("idempotent repairSentinelRollups: %v", err)
	}

	// 3. Empty hourly_line_stats -> repairHourlyLineStatsLocked returns nil immediately.
	h.writeMu.Lock()
	if err := h.repairHourlyLineStatsLocked(); err != nil {
		h.writeMu.Unlock()
		t.Fatalf("empty stats repairHourlyLineStatsLocked: %v", err)
	}

	// 4. Existing hourly_line_stats with empty delay_logs (maxID == 0) -> preserves stats and returns nil.
	if _, err := h.run(`
		INSERT INTO hourly_line_stats
		  (agency_id, line_code, agency, date_hour, sample_count, delay_sum, avg_delay_mins, max_delay_mins, on_time_count, early_count, late_count, timestamp)
		VALUES ('mataro', 'L1', 'Mataró Bus', '2025-01-01 08:00', 5, 10, 2.0, 4, 4, 0, 1, 1735714800000)`); err != nil {
		h.writeMu.Unlock()
		t.Fatal(err)
	}
	if err := h.repairHourlyLineStatsLocked(); err != nil {
		h.writeMu.Unlock()
		t.Fatalf("maxID==0 repairHourlyLineStatsLocked: %v", err)
	}
	h.writeMu.Unlock()

	// 5. Missing hourly_rollup_progress row -> falls back to MAX(id) from delay_logs,
	//    repairs bucket-sum mismatch, and handles non-standard date_hour fallback query safely.
	ts := float64(time.Date(2026, 11, 10, 10, 15, 0, 0, madrid).UnixMilli())
	h.writeMu.Lock()
	if _, err := h.run(`DELETE FROM schema_migrations WHERE name = ?`, validDelayRollupRepairMigration); err != nil {
		h.writeMu.Unlock()
		t.Fatal(err)
	}
	if _, err := h.run(`DELETE FROM hourly_rollup_progress`); err != nil {
		h.writeMu.Unlock()
		t.Fatal(err)
	}
	// Seed valid-only raw rows for 2026-11-10 10:00 (on_time=1, late=1, sample_count=2).
	for _, d := range []float64{1, 6} {
		if _, err := h.run(`
			INSERT INTO delay_logs
			  (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, timestamp, agency_id, mode)
			VALUES ('v1', '1', 'L1', 'Mataró Bus', 's1', 'Stop', ?, ?, 'mataro', 'bus')`, d, ts); err != nil {
			h.writeMu.Unlock()
			t.Fatal(err)
		}
	}
	// Tainted bucket-sum mismatch row (sample_count=5 != 1+0+1=2) plus unparseable date_hour row.
	if _, err := h.run(`
		INSERT INTO hourly_line_stats
		  (agency_id, line_code, agency, date_hour, sample_count, delay_sum, avg_delay_mins, max_delay_mins, on_time_count, early_count, late_count, timestamp)
		VALUES
		  ('mataro', 'L1', 'Mataró Bus', '2026-11-10 10:00', 5, 7, 1.4, 6, 1, 0, 1, ?),
		  ('mataro', 'L1', 'Mataró Bus', 'bad-date-hour', 3, 6, 2.0, 2, 1, 0, 0, ?)`, ts, ts); err != nil {
		h.writeMu.Unlock()
		t.Fatal(err)
	}
	h.writeMu.Unlock()

	if err := h.repairSentinelRollups(); err != nil {
		t.Fatalf("repairSentinelRollups (no progress row): %v", err)
	}

	row, err := h.get(`SELECT sample_count, delay_sum, on_time_count, early_count, late_count FROM hourly_line_stats WHERE date_hour = '2026-11-10 10:00'`)
	if err != nil || row == nil {
		t.Fatalf("query repaired row: row=%v err=%v", row, err)
	}
	if row.Num("sample_count") != 2 || row.Num("delay_sum") != 7 || row.Num("on_time_count") != 1 || row.Num("early_count") != 0 || row.Num("late_count") != 1 {
		t.Fatalf("unexpected repaired row: %s", toJSON(row))
	}
}

func TestSQLValueConversionsAndFunctions(t *testing.T) {
	fixedTime := time.Date(2026, 11, 10, 12, 30, 45, 123000000, time.UTC)

	type customVal struct{ id int }
	cv := customVal{id: 9}

	// 1. sqlArgToJS covers every driver.Value type plus default fallback.
	argCases := []struct {
		name string
		in   driver.Value
		want any
	}{
		{"nil", nil, nil},
		{"int64", int64(42), 42.0},
		{"float64", 3.5, 3.5},
		{"string", "L1", "L1"},
		{"bytes", []byte("Mataro"), "Mataro"},
		{"bool_true", true, 1.0},
		{"bool_false", false, 0.0},
		{"time", fixedTime, float64(fixedTime.UnixMilli())},
		{"default", cv, cv},
	}
	for _, tc := range argCases {
		t.Run("sqlArgToJS_"+tc.name, func(t *testing.T) {
			if got := sqlArgToJS(tc.in); got != tc.want {
				t.Errorf("sqlArgToJS(%#v) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}

	// 2. sqlValueToJS covers every Go/SQLite scan type plus default fallback.
	valCases := []struct {
		name string
		in   any
		want any
	}{
		{"nil", nil, nil},
		{"int64", int64(-7), -7.0},
		{"float64", 12.25, 12.25},
		{"string", "Rodalies", "Rodalies"},
		{"bytes", []byte("stop"), "stop"},
		{"bool_true", true, 1.0},
		{"bool_false", false, 0.0},
		{"time", fixedTime, fixedTime.Format(time.RFC3339Nano)},
		{"default", cv, cv},
	}
	for _, tc := range valCases {
		t.Run("sqlValueToJS_"+tc.name, func(t *testing.T) {
			if got := sqlValueToJS(tc.in); got != tc.want {
				t.Errorf("sqlValueToJS(%#v) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}

	// 3. registerSQLFunctions falsy, non-string, and invalid-timestamp branches via SQLite.
	h := newTestHistoryDB(t)

	// madrid_hour falsy inputs -> "00"
	for _, expr := range []string{"NULL", "0", "''"} {
		r, err := h.get("SELECT madrid_hour(" + expr + ") AS v")
		if err != nil {
			t.Fatalf("madrid_hour(%s): %v", expr, err)
		}
		if r.Str("v") != "00" {
			t.Errorf("madrid_hour(%s) = %q, want \"00\"", expr, r.Str("v"))
		}
	}
	// madrid_hour out-of-range timestamp -> errInvalidTime
	if _, err := h.get("SELECT madrid_hour(1e20) AS v"); err == nil {
		t.Errorf("madrid_hour(1e20) expected error, got nil")
	}

	// madrid_datetime falsy inputs -> ""
	for _, expr := range []string{"NULL", "0", "''"} {
		r, err := h.get("SELECT madrid_datetime(" + expr + ") AS v")
		if err != nil {
			t.Fatalf("madrid_datetime(%s): %v", expr, err)
		}
		if r.Str("v") != "" {
			t.Errorf("madrid_datetime(%s) = %q, want \"\"", expr, r.Str("v"))
		}
	}
	// madrid_datetime out-of-range timestamp -> errInvalidTime
	if _, err := h.get("SELECT madrid_datetime(1e20) AS v"); err == nil {
		t.Errorf("madrid_datetime(1e20) expected error, got nil")
	}

	// is_telemetry_anomaly falsy ts -> 0
	rZero, err := h.get("SELECT is_telemetry_anomaly(0, 25, 'Stop', 'L1') AS v")
	if err != nil {
		t.Fatalf("is_telemetry_anomaly(0, ...): %v", err)
	}
	if rZero.Num("v") != 0 {
		t.Errorf("is_telemetry_anomaly(0, ...) = %v, want 0", rZero.Num("v"))
	}

	// is_telemetry_anomaly with NULL (non-string) stop_name exercises sqlArgToJS(args[2]).
	nightTs := float64(time.Date(2026, 11, 10, 3, 0, 0, 0, madrid).UnixMilli())
	rNullStop, err := h.get("SELECT is_telemetry_anomaly(?, 25, NULL, 'L1') AS v", nightTs)
	if err != nil {
		t.Fatalf("is_telemetry_anomaly(nightTs, NULL stop): %v", err)
	}
	if rNullStop.Num("v") != 1 {
		t.Errorf("is_telemetry_anomaly(nightTs, 25, NULL, 'L1') = %v, want 1", rNullStop.Num("v"))
	}
}

func TestEachOnInternCap(t *testing.T) {
	h := newTestHistoryDB(t)
	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	// Emit 3 * eachOnInternMaxEntries distinct short strings, then repeat
	// one string from below the cap (index 0) and one from above the cap
	// (index eachOnInternMaxEntries + 5). The thousands of other strings in
	// between also push both out of the driver's small table of recent strings.
	totalDistinct := 3 * eachOnInternMaxEntries
	q := `
		WITH RECURSIVE cnt(x) AS (
			SELECT 0
			UNION ALL
			SELECT x + 1 FROM cnt WHERE x + 1 < ?
		)
		SELECT printf('k_%06d', x) AS s FROM cnt
		UNION ALL SELECT 'k_000000'
		UNION ALL SELECT printf('k_%06d', ?)
	`
	var (
		count                int
		firstBelow, repBelow string
		firstAbove, repAbove string
		aboveIdx             = eachOnInternMaxEntries + 5
	)
	if err := r.each(q, []any{totalDistinct, aboveIdx}, func(_ []string, vals []any) bool {
		s, ok := vals[0].(string)
		if !ok {
			t.Fatalf("row %d: got %T, want string", count, vals[0])
		}
		switch count {
		case 0:
			firstBelow = s
		case aboveIdx:
			firstAbove = s
		case totalDistinct:
			repBelow = s
		case totalDistinct + 1:
			repAbove = s
		}
		count++
		return true
	}); err != nil {
		t.Fatalf("r.each: %v", err)
	}
	if count != totalDistinct+2 {
		t.Fatalf("scanned %d rows, want %d", count, totalDistinct+2)
	}
	if firstBelow != repBelow || firstBelow != "k_000000" {
		t.Fatalf("below-cap value mismatch: first=%q rep=%q", firstBelow, repBelow)
	}
	if firstAbove != repAbove {
		t.Fatalf("above-cap value mismatch: first=%q rep=%q", firstAbove, repAbove)
	}
	if unsafe.StringData(firstBelow) != unsafe.StringData(repBelow) {
		t.Errorf("expected below-cap string %q to be interned and share backing memory", firstBelow)
	}
	if unsafe.StringData(firstAbove) == unsafe.StringData(repAbove) {
		t.Errorf("expected above-cap string %q not to be inserted into capped intern map", firstAbove)
	}
}
