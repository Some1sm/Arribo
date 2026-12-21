package main

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestObservatoryReportQueryPlanRegression(t *testing.T) {
	loadTestSchedules(t)

	explainScan := func(t *testing.T, h *HistoryDB, q string, args ...any) {
		t.Helper()
		rdr, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader: %v", err)
		}
		defer rdr.close()
		if strings.Contains(q, "temp.excluded_visits") {
			if err := rdr.exec("CREATE TEMP TABLE IF NOT EXISTS excluded_visits (id INTEGER PRIMARY KEY)"); err != nil {
				t.Fatalf("create temp.excluded_visits: %v", err)
			}
		}
		if strings.Contains(q, "temp.excluded_logs") {
			if err := rdr.exec("CREATE TEMP TABLE IF NOT EXISTS excluded_logs (id INTEGER PRIMARY KEY)"); err != nil {
				t.Fatalf("create temp.excluded_logs: %v", err)
			}
		}
		planRows, err := rdr.all("EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatalf("EXPLAIN QUERY PLAN failed for %s: %v", q, err)
		}
		if len(planRows) == 0 {
			t.Fatalf("EXPLAIN QUERY PLAN returned no rows for %s", q)
		}
		for _, pr := range planRows {
			detail := jsString(pr.Get("detail"))
			up := strings.ToUpper(detail)
			if strings.Contains(up, "TEMP B-TREE") {
				t.Errorf("query built a temporary B-tree:\n  plan: %s\n  sql:  %s", detail, q)
			}
			if strings.Contains(up, "EXCLUDED_VISITS") || strings.Contains(up, "EXCLUDED_LOGS") || strings.Contains(up, "RELINK_WINDOWS") {
				t.Errorf("query plan referenced temp exclusion table:\n  plan: %s\n  sql:  %s", detail, q)
			}
		}
	}

	assertNoTempExclusions := func(t *testing.T, label string, queries []string) {
		t.Helper()
		for _, q := range queries {
			low := strings.ToLower(q)
			if strings.Contains(low, "excluded_visits") || strings.Contains(low, "excluded_logs") || strings.Contains(low, "relink_windows") {
				t.Errorf("%s referenced temp exclusion table: %s", label, q)
			}
		}
	}

	assertNoMadridUDF := func(t *testing.T, label string, queries []string) {
		t.Helper()
		for _, q := range queries {
			low := strings.ToLower(q)
			if strings.Contains(low, "madrid_hour") || strings.Contains(low, "madrid_datetime") {
				t.Errorf("%s invoked Madrid timezone UDF: %s", label, q)
			}
		}
	}

	t.Run("journalismReport_stop_visits", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		seedRichFixtureDB(t, h, 3, true)

		var allQueries, scanQueries []string
		h.onQuery = func(q string) {
			allQueries = append(allQueries, q)
			u := strings.ToUpper(strings.Join(strings.Fields(q), " "))
			if strings.HasPrefix(u, "SELECT ") && strings.Contains(u, "FROM STOP_VISITS") &&
				!(strings.HasPrefix(u, "SELECT 1 FROM STOP_VISITS") && strings.HasSuffix(u, "LIMIT 1")) {
				scanQueries = append(scanQueries, q)
			}
		}
		rep, err := h.journalismReport(168.0, nil)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("journalismReport: %v", err)
		}
		if rep.Get("summary").(*Obj).Num("totalRecordedArrivals") <= 0 {
			t.Fatalf("expected non-zero arrivals in journalismReport fixture")
		}
		assertNoMadridUDF(t, "journalismReport(stop_visits)", allQueries)
		assertNoTempExclusions(t, "journalismReport(stop_visits)", allQueries)
		if len(scanQueries) != 1 {
			t.Fatalf("expected 1 stop_visits scan query, got %d: %q", len(scanQueries), scanQueries)
		}
		now := float64(nowMs())
		explainScan(t, h, scanQueries[0], now-168*3600*1000, now)
	})

	t.Run("journalismReport_delay_logs_fallback", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		seedRichFixtureDB(t, h, 2, false)

		var allQueries, scanQueries []string
		h.onQuery = func(q string) {
			allQueries = append(allQueries, q)
			u := strings.ToUpper(strings.Join(strings.Fields(q), " "))
			if strings.HasPrefix(u, "SELECT ") && strings.Contains(u, "FROM DELAY_LOGS") &&
				!strings.Contains(u, "INDEXED BY IDX_DELAY_VEH_COVER") &&
				!strings.Contains(u, "VEHICLE_ID = ?") {
				scanQueries = append(scanQueries, q)
			}
		}
		rep, err := h.journalismReport(48.0, nil)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("journalismReport fallback: %v", err)
		}
		if rep.Get("summary").(*Obj).Num("totalRecordedArrivals") <= 0 {
			t.Fatalf("expected non-zero arrivals in journalismReport fallback fixture")
		}
		assertNoMadridUDF(t, "journalismReport(delay_logs)", allQueries)
		assertNoTempExclusions(t, "journalismReport(delay_logs)", allQueries)
		if len(scanQueries) != 1 {
			t.Fatalf("expected 1 delay_logs scan query, got %d", len(scanQueries))
		}
		now := float64(nowMs())
		explainScan(t, h, scanQueries[0], now-48*3600*1000, now)
	})

	t.Run("monthlyReport_stop_visits", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		monthStr, _ := seedRichFixtureDB(t, h, 4, true)
		mr := getMadridMonthRange(monthStr)

		var allQueries, scanQueries []string
		h.onQuery = func(q string) {
			allQueries = append(allQueries, q)
			u := strings.ToUpper(strings.Join(strings.Fields(q), " "))
			if strings.HasPrefix(u, "SELECT ") && strings.Contains(u, "FROM STOP_VISITS") &&
				!(strings.HasPrefix(u, "SELECT 1 FROM STOP_VISITS") && strings.HasSuffix(u, "LIMIT 1")) {
				scanQueries = append(scanQueries, q)
			}
		}
		rep, err := h.monthlyReport(monthStr)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("monthlyReport: %v", err)
		}
		if rep.Get("summary").(*Obj).Num("totalVisits") <= 0 {
			t.Fatalf("expected non-zero visits in monthlyReport fixture")
		}
		assertNoMadridUDF(t, "monthlyReport(stop_visits)", allQueries)
		assertNoTempExclusions(t, "monthlyReport(stop_visits)", allQueries)
		if len(scanQueries) != 1 {
			t.Fatalf("expected 1 stop_visits scan query, got %d: %q", len(scanQueries), scanQueries)
		}
		explainScan(t, h, scanQueries[0], mr.StartTs, mr.EndTs)
	})

	t.Run("monthlyReport_delay_logs_fallback", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		monthStr, _ := seedRichFixtureDB(t, h, 4, false)
		mr := getMadridMonthRange(monthStr)

		var allQueries, scanQueries []string
		h.onQuery = func(q string) {
			allQueries = append(allQueries, q)
			u := strings.ToUpper(strings.Join(strings.Fields(q), " "))
			if strings.HasPrefix(u, "SELECT ") && strings.Contains(u, "FROM DELAY_LOGS") &&
				!strings.Contains(u, "INDEXED BY IDX_DELAY_VEH_COVER") &&
				!strings.Contains(u, "VEHICLE_ID = ?") {
				scanQueries = append(scanQueries, q)
			}
		}
		rep, err := h.monthlyReport(monthStr)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("monthlyReport fallback: %v", err)
		}
		if rep.Get("summary").(*Obj).Num("totalVisits") <= 0 {
			t.Fatalf("expected non-zero visits in monthlyReport fallback fixture")
		}
		assertNoMadridUDF(t, "monthlyReport(delay_logs)", allQueries)
		assertNoTempExclusions(t, "monthlyReport(delay_logs)", allQueries)
		if len(scanQueries) != 1 {
			t.Fatalf("expected 1 delay_logs scan query, got %d", len(scanQueries))
		}
		explainScan(t, h, scanQueries[0], mr.StartTs, mr.EndTs)
	})
}

func TestMadridHourCacheDSTTransitions(t *testing.T) {
	// 2026-03-29: Europe/Madrid springs forward at 01:00 UTC (02:00 CET -> 03:00 CEST).
	// 2026-10-25: Europe/Madrid falls back at 01:00 UTC (03:00 CEST -> 02:00 CET).
	windows := []struct {
		name  string
		start time.Time
		hours int
	}{
		{"spring_forward_2026", time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC), 5},
		{"fall_back_2026", time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC), 5},
	}

	var samples []int64
	for _, w := range windows {
		for h := 0; h < w.hours; h++ {
			base := w.start.Add(time.Duration(h) * time.Hour)
			samples = append(samples,
				base.UnixMilli(),
				base.Add(1*time.Millisecond).UnixMilli(),
				base.Add(30*time.Minute).UnixMilli(),
				base.Add(59*time.Minute+59*time.Second+999*time.Millisecond).UnixMilli(),
			)
		}
	}

	checkSeq := func(t *testing.T, label string, seq []int64) {
		t.Helper()
		var cache madridHourCache
		for _, ms := range seq {
			gotKey, gotHour, err := cache.lookup(float64(ms))
			if err != nil {
				t.Fatalf("%s ms=%d: unexpected error: %v", label, ms, err)
			}
			mt := madridTime(ms)
			wantKey := mt.Format("2006-01-02 15")
			wantHour := pad2(mt.Hour())
			if gotKey != wantKey || gotHour != wantHour {
				t.Fatalf("%s ms=%d (%s): got (%q, %q), want (%q, %q)",
					label, ms, time.UnixMilli(ms).UTC().Format(time.RFC3339Nano),
					gotKey, gotHour, wantKey, wantHour)
			}
		}
	}

	// Forward chronological order (exercises sequential cache hits + boundary misses).
	checkSeq(t, "forward", samples)

	// Reverse chronological order.
	rev := make([]int64, len(samples))
	for i := range samples {
		rev[i] = samples[len(samples)-1-i]
	}
	checkSeq(t, "reverse", rev)

	// Explicitly verify spring-forward skips 02 and fall-back repeats 02.
	var cache madridHourCache
	k1, h1, _ := cache.lookup(float64(time.Date(2026, 3, 29, 0, 59, 59, 999e6, time.UTC).UnixMilli()))
	k2, h2, _ := cache.lookup(float64(time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC).UnixMilli()))
	if k1 != "2026-03-29 01" || h1 != "01" || k2 != "2026-03-29 03" || h2 != "03" {
		t.Fatalf("spring-forward transition mismatch: (%q,%q) -> (%q,%q)", k1, h1, k2, h2)
	}
	k3, h3, _ := cache.lookup(float64(time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC).UnixMilli()))
	k4, h4, _ := cache.lookup(float64(time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC).UnixMilli()))
	k5, h5, _ := cache.lookup(float64(time.Date(2026, 10, 25, 2, 0, 0, 0, time.UTC).UnixMilli()))
	if k3 != "2026-10-25 02" || h3 != "02" || k4 != "2026-10-25 02" || h4 != "02" || k5 != "2026-10-25 03" || h5 != "03" {
		t.Fatalf("fall-back transition mismatch: (%q,%q) -> (%q,%q) -> (%q,%q)", k3, h3, k4, h4, k5, h5)
	}

	// Edge cases: falsy and invalid timestamps.
	for _, falsy := range []any{nil, 0.0, math.NaN(), ""} {
		hk, hs, err := cache.lookup(falsy)
		if err != nil || hk != "" || hs != "00" {
			t.Fatalf("lookup(%v) = (%q, %q, %v), want (\"\", \"00\", nil)", falsy, hk, hs, err)
		}
	}
	for _, invalid := range []any{math.Inf(1), 9e15} {
		if _, _, err := cache.lookup(invalid); err == nil {
			t.Fatalf("lookup(%v) expected error, got nil", invalid)
		}
	}
}

func TestClassifyPunctuality(t *testing.T) {
	cases := []struct {
		delay                          float64
		onTime, early, late, severeMin float64
	}{
		{-15.0, 0, 0, 0, 0},
		{-14.9, 0, 1, 0, 0},
		{-1.1, 0, 1, 0, 0},
		{-1.0, 1, 0, 0, 0},
		{0.0, 1, 0, 0, 0},
		{3.0, 1, 0, 0, 0},
		{3.1, 0, 0, 1, 0},
		{4.9, 0, 0, 1, 0},
		{5.0, 0, 0, 1, 1},
		{12.0, 0, 0, 1, 1},
		{math.NaN(), 0, 0, 0, 0},
	}
	for _, tc := range cases {
		ot, ea, la, sv := classifyPunctuality(tc.delay)
		if ot != tc.onTime || ea != tc.early || la != tc.late || sv != tc.severeMin {
			t.Errorf("classifyPunctuality(%v) = (%v,%v,%v,%v), want (%v,%v,%v,%v)",
				tc.delay, ot, ea, la, sv, tc.onTime, tc.early, tc.late, tc.severeMin)
		}
	}
}

// BenchmarkObservatoryStreaming100k measures before (UDF + GROUP BY) vs after
// (index-order streaming + Go hour bucketing) on 100,000 Mataró Bus stop_visits.
func BenchmarkObservatoryStreaming100k(b *testing.B) {
	loadTestSchedules(b)
	b.Setenv("DB_PATH", filepath.Join(b.TempDir(), "bench100k.db"))
	h := newHistoryDB()
	if !h.init() {
		b.Fatal("HistoryDB init failed")
	}
	defer h.close()

	const totalVisits = 100_000
	monthStr := "2026-11"
	mr := getMadridMonthRange(monthStr)
	startAnchor := int64(mr.StartTs)
	windowMs := int64(mr.EndTs - mr.StartTs)
	cutoff7d := mr.EndTs - 168*3600*1000
	effectiveEndTs := mr.EndTs

	lines := []string{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8"}
	delays := []float64{-2, -1, 0, 1, 2, 3, 4, 5, 7, 10}

	err := h.withTx(func() error {
		stmt, err := h.conn.PrepareContext(
			b.Context(),
			`INSERT INTO stop_visits
			 (vehicle_id, line_code, direction, stop_name, delay_mins, first_ts, last_ts, sample_count,
			  is_realtime, source, agency_id, mode, measured_delay_mins, measured_method, trip_agrees)
			 VALUES (?, ?, '0', ?, ?, ?, ?, ?, ?, 'live', 'mataro', 'bus', ?, ?, ?)`,
		)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := 0; i < totalVisits; i++ {
			line := lines[i%len(lines)]
			stop := fmt.Sprintf("Parada_%03d", i%155)
			veh := fmt.Sprintf("26%02d", 60+(i%28))
			ts := startAnchor + (int64(i)*windowMs)/totalVisits
			delay := delays[i%len(delays)]
			sc := 1 + (i % 4)
			isRt := 1
			if i%17 == 0 {
				isRt = 0
			}
			var measDelay any
			var measMethod any = ""
			var tripAgrees any
			if i%3 == 0 {
				measDelay = delay + float64((i%3)-1)
				measMethod = "operator_trip"
				if i%6 == 0 {
					tripAgrees = 1
				} else {
					tripAgrees = 0
				}
			}
			if _, err := stmt.ExecContext(b.Context(), veh, line, stop, delay, ts-15000, ts, sc, isRt, measDelay, measMethod, tripAgrees); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		b.Fatalf("seed 100k visits: %v", err)
	}

	udfJournalismScan := func() error {
		rdr, err := h.acquireReader()
		if err != nil {
			return err
		}
		defer rdr.close()
		where := `WHERE last_ts >= ? AND ` + validDelaySQL + mataroVisitsScopeSQL
		return rdr.each(`
			SELECT
			  line_code, stop_name, madrid_hour(last_ts) as hourOfDay,
			  COUNT(*), SUM(delay_mins), MAX(delay_mins),
			  SUM(CASE WHEN `+onTimeSQL+` THEN 1 ELSE 0 END),
			  SUM(CASE WHEN `+earlySQL+` THEN 1 ELSE 0 END),
			  SUM(CASE WHEN `+lateSQL+` THEN 1 ELSE 0 END),
			  SUM(CASE WHEN `+severeLateSQL+` THEN 1 ELSE 0 END),
			  SUM(sample_count),
			  SUM(CASE WHEN is_realtime = 0 THEN sample_count ELSE 0 END),
			  SUM(CASE WHEN measured_method = 'operator_trip' AND measured_delay_mins IS NOT NULL THEN 1 ELSE 0 END),
			  SUM(CASE WHEN measured_method = 'operator_trip' AND measured_delay_mins IS NOT NULL THEN delay_mins ELSE 0 END),
			  SUM(CASE WHEN measured_method = 'operator_trip' AND measured_delay_mins IS NOT NULL THEN measured_delay_mins ELSE 0 END),
			  SUM(CASE WHEN measured_method = 'operator_trip' AND measured_delay_mins IS NOT NULL THEN measured_delay_mins - delay_mins ELSE 0 END),
			  SUM(CASE WHEN measured_method = 'operator_trip' AND measured_delay_mins IS NOT NULL AND ABS(delay_mins - measured_delay_mins) <= 1 THEN 1 ELSE 0 END),
			  SUM(CASE WHEN measured_method = 'operator_trip' AND measured_delay_mins IS NOT NULL AND trip_agrees IS NOT NULL THEN 1 ELSE 0 END),
			  SUM(CASE WHEN measured_method = 'operator_trip' AND measured_delay_mins IS NOT NULL AND trip_agrees = 1 THEN 1 ELSE 0 END)
			FROM stop_visits `+where+`
			GROUP BY line_code, stop_name, hourOfDay
		`, []any{cutoff7d}, func(_ []string, _ []any) bool { return true })
	}

	streamJournalismScan := func() error {
		rdr, err := h.acquireReader()
		if err != nil {
			return err
		}
		defer rdr.close()
		_, err = rdr.scanJournalismReport(cutoff7d, float64(nowMs()), true, &anomalyIndex{})
		return err
	}

	udfMonthlyScan := func() error {
		rdr, err := h.acquireReader()
		if err != nil {
			return err
		}
		defer rdr.close()
		where := `WHERE last_ts >= ? AND last_ts < ? AND ` + validDelaySQL + mataroVisitsScopeSQL
		return rdr.each(`
			SELECT
			  line_code, stop_name, substr(madrid_datetime(last_ts), 1, 13) as hourKey,
			  COUNT(*), SUM(delay_mins), MAX(delay_mins),
			  SUM(CASE WHEN `+onTimeSQL+` THEN 1 ELSE 0 END),
			  SUM(CASE WHEN `+earlySQL+` THEN 1 ELSE 0 END),
			  SUM(CASE WHEN `+lateSQL+` THEN 1 ELSE 0 END),
			  SUM(CASE WHEN `+severeLateSQL+` THEN 1 ELSE 0 END),
			  MAX(CASE WHEN last_ts < ? THEN 1 ELSE 0 END)
			FROM stop_visits `+where+`
			GROUP BY line_code, stop_name, hourKey
		`, []any{effectiveEndTs, mr.StartTs, mr.EndTs}, func(_ []string, _ []any) bool { return true })
	}

	streamMonthlyScan := func() error {
		rdr, err := h.acquireReader()
		if err != nil {
			return err
		}
		defer rdr.close()
		where := `WHERE last_ts >= ? AND last_ts < ? AND ` + validDelaySQL + mataroVisitsScopeSQL
		_, err = rdr.scanMonthlyReport("stop_visits", "last_ts", where, mr.StartTs, mr.EndTs, effectiveEndTs, true, &anomalyIndex{})
		return err
	}

	b.Run("Journalism7d_UDFGroupBy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := udfJournalismScan(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Journalism7d_StreamGo", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := streamJournalismScan(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Monthly30d_UDFGroupBy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := udfMonthlyScan(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Monthly30d_StreamGo", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := streamMonthlyScan(); err != nil {
				b.Fatal(err)
			}
		}
	})
}
