package main

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

func openReportTestDB(t *testing.T) *HistoryDB {
	t.Helper()
	dataDir := filepath.Join("..", "src", "data")
	if err := loadSchedules(
		filepath.Join(dataDir, "mataro_schedules.seasons.json"),
		filepath.Join(dataDir, "mataro_schedules.json"),
	); err != nil {
		t.Fatalf("loadSchedules failed: %v", err)
	}
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "report.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("HistoryDB.init failed")
	}
	t.Cleanup(func() { h.close() })
	return h
}

func recentOutOfServiceMadridMs() float64 {
	t := madridTime(nowMs())
	// Most recent 02:30 Madrid time strictly before now (always within 24h, always outside L1..L8 service).
	cand := time.Date(t.Year(), t.Month(), t.Day(), 2, 30, 0, 0, madrid)
	if !cand.Before(t) {
		prev := t.AddDate(0, 0, -1)
		cand = time.Date(prev.Year(), prev.Month(), prev.Day(), 2, 30, 0, 0, madrid)
	}
	return float64(cand.UnixMilli())
}

func insertReportVisit(t *testing.T, h *HistoryDB, vehicleID, lineCode, stopName string, ts, delayMins float64) {
	t.Helper()
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	_, err := h.run(`
		INSERT INTO stop_visits
		  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, scheduled_time, actual_time, times_source, is_realtime, source, agency_id, mode)
		VALUES (?, ?, '0', ?, ?, ?, ?, 1, '12:00', '12:02', 'siri', 1, 'live', 'mataro', 'bus')`,
		vehicleID, lineCode, stopName, ts-15_000, ts, delayMins)
	if err != nil {
		t.Fatalf("insert stop_visits: %v", err)
	}
}

func insertReportDelayLog(t *testing.T, h *HistoryDB, vehicleID, lineID, lineCode, agency, stopID, stopName string, ts, delayMins float64) {
	t.Helper()
	isDelayed := 0
	if delayMins > 3 {
		isDelayed = 1
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	_, err := h.run(`
		INSERT INTO delay_logs
		  (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time,
		   is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
		VALUES (?, ?, ?, ?, ?, ?, ?, '12:00', '12:02', 1, ?, ?, '0', 'siri', ?, 'mataro', 'bus')`,
		vehicleID, lineID, lineCode, agency, stopID, stopName, delayMins, isDelayed, ts, ts)
	if err != nil {
		t.Fatalf("insert delay_logs: %v", err)
	}
}

func TestReportPureHelpers(t *testing.T) {
	t.Run("valueKey", func(t *testing.T) {
		cases := []struct {
			name string
			in   any
			want string
		}{
			{"nil", nil, "null"},
			{"float64", 42.5, "n42.5"},
			{"string", "L1", "sL1"},
			{"bytes", []byte("ab"), "bab"},
			{"default_bool", true, "?true"},
		}
		for _, tc := range cases {
			if got := valueKey(tc.in); got != tc.want {
				t.Errorf("valueKey(%s) = %q, want %q", tc.name, got, tc.want)
			}
		}
	})

	t.Run("getAnomalyContext", func(t *testing.T) {
		dataDir := filepath.Join("..", "src", "data")
		if err := loadSchedules(
			filepath.Join(dataDir, "mataro_schedules.seasons.json"),
			filepath.Join(dataDir, "mataro_schedules.json"),
		); err != nil {
			t.Fatalf("loadSchedules failed: %v", err)
		}
		noon := float64(time.Date(2026, 11, 10, 12, 0, 0, 0, madrid).UnixMilli())
		night := float64(time.Date(2026, 11, 10, 2, 30, 0, 0, madrid).UnixMilli())

		depot := getAnomalyContext(noon, 12.0, "Cotxeres", "L1")
		if depot.Str("anomalyType") != "maintenance" {
			t.Errorf("depot anomalyType = %q, want maintenance", depot.Str("anomalyType"))
		}
		offHours := getAnomalyContext(night, 12.0, "Pl. Tereses", "L1")
		if offHours.Str("anomalyType") != "maintenance" {
			t.Errorf("offHours anomalyType = %q, want maintenance", offHours.Str("anomalyType"))
		}
		startup := getAnomalyContext(noon, 12.0, "Pl. Tereses", "L1")
		if startup.Str("anomalyType") != "startup_sae" {
			t.Errorf("startup anomalyType = %q, want startup_sae", startup.Str("anomalyType"))
		}
	})

	t.Run("sqlStrMax", func(t *testing.T) {
		cases := []struct {
			name      string
			cur, next any
			want      any
		}{
			{"next_nil", "b", nil, "b"},
			{"cur_nil", nil, "a", "a"},
			{"next_greater", "a", "b", "b"},
			{"next_less_or_equal", "b", "a", "b"},
			{"both_equal", "b", "b", "b"},
		}
		for _, tc := range cases {
			if got := sqlStrMax(tc.cur, tc.next); got != tc.want {
				t.Errorf("sqlStrMax(%s: %v, %v) = %v, want %v", tc.name, tc.cur, tc.next, got, tc.want)
			}
		}
	})

	t.Run("sqlValCmp", func(t *testing.T) {
		cases := []struct {
			name string
			a, b any
			want int
		}{
			{"both_nil", nil, nil, 0},
			{"a_nil", nil, "a", -1},
			{"b_nil", "a", nil, 1},
			{"a_lt_b", "a", "b", -1},
			{"a_gt_b", "b", "a", 1},
			{"a_eq_b", "a", "a", 0},
		}
		for _, tc := range cases {
			if got := sqlValCmp(tc.a, tc.b); got != tc.want {
				t.Errorf("sqlValCmp(%s: %v, %v) = %d, want %d", tc.name, tc.a, tc.b, got, tc.want)
			}
		}
	})

	t.Run("trafficContext_and_punctuality_fallbacks", func(t *testing.T) {
		ctx := getHourlyTrafficContext(Undefined)
		obj := ctx.obj()
		if !truthy(obj.Get("isDepot")) || obj.Str("icon") == "" {
			t.Errorf("unexpected trafficContext(Undefined).obj(): %s", toJSON(obj))
		}
		if got := onTimeOf(O("latePercentage", 25.0)); got != 75.0 {
			t.Errorf("onTimeOf fallback = %v, want 75", got)
		}
		if got := earlyOf(O()); got != 0.0 {
			t.Errorf("earlyOf fallback = %v, want 0", got)
		}
		idx := buildCatalogIndex([]any{nil, O("id", "1", "code", "L1")})
		if !idx.has("L1") {
			t.Errorf("expected buildCatalogIndex to skip nil and index L1")
		}
	})
}

func TestJournalismReportClampingWindowsAndClosedDB(t *testing.T) {
	h := openReportTestDB(t)

	cases := []struct {
		name      string
		hoursBack any
		wantTitle string
	}{
		{"undefined_default_24h", Undefined, "El Termòmetre del Bus (24h)"},
		{"zero_clamped_to_24h", 0.0, "El Termòmetre del Bus (24h)"},
		{"nan_clamped_to_24h", math.NaN(), "El Termòmetre del Bus (24h)"},
		{"48h_exact", 48.0, "El Termòmetre del Bus (48h)"},
		{"168h_7_dies", 168.0, "El Termòmetre del Bus (7 dies)"},
		{"custom_12h", 12.0, "El Termòmetre del Bus (12h)"},
		{"custom_72h_3_dies", 72.0, "El Termòmetre del Bus (3 dies)"},
		{"over_720_clamped_to_30_dies", 1000.0, "El Termòmetre del Bus (30 dies)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := h.getJournalismReport(tc.hoursBack, nil)
			term := asObj(res.Get("termometre"))
			if term.Str("title") != tc.wantTitle {
				t.Errorf("title = %q, want %q", term.Str("title"), tc.wantTitle)
			}
		})
	}

	// Closed DB returns error payload.
	h.close()
	closed := h.getJournalismReport(24.0, nil)
	if closed.Str("error") != "History database unavailable" {
		t.Fatalf("expected unavailable error on closed DB, got %s", toJSON(closed))
	}
}

func TestJournalismReportUseVisitsZeroArrivalsFallbackToDelayLogs(t *testing.T) {
	h := openReportTestDB(t)
	offHoursTs := recentOutOfServiceMadridMs()
	inServiceTs := recentInServiceMadridMs()

	// Seed an out-of-service stop_visits row so hv != nil (useVisits=true initially),
	// but serviceFilter filters it out (scan.totalArrivals == 0), triggering fallback to delay_logs.
	insertReportVisit(t, h, "2675", "L1", "Pl. Tereses", offHoursTs, 1)

	// Seed valid in-service delay_logs rows that the fallback query will pick up.
	insertReportDelayLog(t, h, "2675", "1", "L1", "Mataró Bus", "S1", "Pl. Tereses", inServiceTs, 1)
	insertReportDelayLog(t, h, "2676", "1", "L1", "Mataró Bus", "S1", "Pl. Tereses", inServiceTs+60_000, 2)

	res := h.getJournalismReport(24.0, nil)
	sum := asObj(res.Get("summary"))
	if sum.Num("totalRecordedArrivals") != 2 {
		t.Fatalf("expected delay_logs fallback to return 2 arrivals, got %s", toJSON(sum))
	}
	if !truthy(sum.Get("hasSamples")) {
		t.Errorf("expected hasSamples=true after fallback")
	}
}

func TestJournalismReportGradingTiers(t *testing.T) {
	ts := recentInServiceMadridMs()
	cases := []struct {
		name      string
		onTime    int
		wantGrade string
	}{
		{"grade_A_plus", 10, "A+"},
		{"grade_A", 9, "A"},
		{"grade_B", 8, "B"},
		{"grade_C", 7, "C"},
		{"grade_D", 5, "D"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := openReportTestDB(t)
			for i := 0; i < 10; i++ {
				delay := 6.0
				if i < tc.onTime {
					delay = 1.0
				}
				insertReportVisit(t, h, "2675", "L1", "Pl. Tereses", ts+float64(i)*30_000, delay)
			}
			res := h.getJournalismReport(24.0, nil)
			term := asObj(res.Get("termometre"))
			if term.Str("grade") != tc.wantGrade {
				t.Errorf("onTime=%d/10: grade = %q, want %q (punctualityPct=%v)",
					tc.onTime, term.Str("grade"), tc.wantGrade, term.Get("punctualityPct"))
			}
		})
	}
}

func TestJournalismReportTieBreakSortingAndOperatingHoursFallback(t *testing.T) {
	h := openReportTestDB(t)
	ts := recentInServiceMadridMs()

	// Seed delay_logs (no stop_visits) so agency strings can vary while staying in mataro agency_id scope.
	// Lines L1, L2, L3 all have avgDelay = 2.0:
	// - L2 has 3 samples (ranks before L1 and L3 in rankingMostDelayed by sampleCount desc)
	// - L1 and L3 each have 2 samples (tie-break by lineCode asc)
	// Agencies "Agency A" and "Agency B" both have avgDelay = 2.0 (tie-break in agencyAggList & agencyStats).
	// Stops in the same hour with identical avgDelay = 2.0:
	// - S1 (L1, Agency A): 2 arrivals, maxDelay=2 (delay 2, 2)
	// - S4 (L1, Agency A): 2 arrivals, maxDelay=4 (delay 0, 4) -> beats S1 in allStopList on maxDelay desc
	// - S2 (L1, Agency A): 1 arrival, maxDelay=2 -> loses to S1 in stopHourList on arrivalCount desc
	// - S3 (L1, Agency B): 1 arrival, maxDelay=2 -> tie-breaks with S2 on agency asc
	insertReportDelayLog(t, h, "2671", "1", "L1", "Agency A", "S1", "Stop One", ts, 2)
	insertReportDelayLog(t, h, "2671", "1", "L1", "Agency A", "S1", "Stop One", ts+30_000, 2)
	insertReportDelayLog(t, h, "2671", "1", "L1", "Agency A", "S4", "Stop Four", ts+60_000, 0)
	insertReportDelayLog(t, h, "2671", "1", "L1", "Agency A", "S4", "Stop Four", ts+90_000, 4)
	insertReportDelayLog(t, h, "2671", "1", "L1", "Agency A", "S2", "Stop Two", ts+120_000, 2)
	insertReportDelayLog(t, h, "2672", "1", "L1", "Agency B", "S3", "Stop Three", ts+150_000, 2)

	// L2: 3 samples with avgDelay = 2.0 on Agency B.
	insertReportDelayLog(t, h, "2673", "2", "L2", "Agency B", "S5", "Stop Five", ts, 2)
	insertReportDelayLog(t, h, "2673", "2", "L2", "Agency B", "S5", "Stop Five", ts+30_000, 2)
	insertReportDelayLog(t, h, "2673", "2", "L2", "Agency B", "S5", "Stop Five", ts+60_000, 2)

	// L3: 2 samples with avgDelay = 2.0 on Agency A.
	insertReportDelayLog(t, h, "2674", "3", "L3", "Agency A", "S6", "Stop Six", ts, 2)
	insertReportDelayLog(t, h, "2674", "3", "L3", "Agency A", "S6", "Stop Six", ts+30_000, 2)

	res := h.getJournalismReport(24.0, nil)

	// Verify rankingMostDelayed tie-breaks: L1 (6 samples) -> L2 (3 samples) -> L3 (2 samples).
	mostDelayed := listOf(res.Get("rankingMostDelayed"))
	if len(mostDelayed) != 3 {
		t.Fatalf("expected 3 lines in rankingMostDelayed, got %d", len(mostDelayed))
	}
	wantLines := []string{"L1", "L2", "L3"}
	for i, wl := range wantLines {
		if got := asObj(mostDelayed[i]).Str("lineCode"); got != wl {
			t.Errorf("rankingMostDelayed[%d] = %q, want %q", i, got, wl)
		}
	}

	// Verify agencyStats has both agencies sorted by totalSamples desc (Agency A=7, Agency B=4).
	agencies := listOf(res.Get("agencyStats"))
	if len(agencies) != 2 || asObj(agencies[0]).Str("agency") != "Agency A" || asObj(agencies[1]).Str("agency") != "Agency B" {
		t.Fatalf("unexpected agencyStats: %s", toJSON(agencies))
	}

	// Verify operating-hours fallback {5, 22} when schedules are unavailable.
	t.Run("operating_hours_fallback_without_schedules", func(t *testing.T) {
		origSeasons, origLegacy := seasonGrids, legacyGrid
		seasonGrids, legacyGrid = nil, nil
		t.Cleanup(func() {
			seasonGrids, legacyGrid = origSeasons, origLegacy
		})

		fbRes := h.getJournalismReport(24.0, nil)
		allStops := listOf(fbRes.Get("allStopDelays"))
		if len(allStops) == 0 {
			t.Fatalf("expected stops in allStopDelays with fallback operating hours")
		}
		anchorHour := madridTime(int64(ts)).Hour()
		hourly := listOf(asObj(allStops[0]).Get("hourly"))
		if len(hourly) != 24 || asObj(hourly[anchorHour]).Num("sampleCount") < 1 {
			t.Errorf("expected hourly[%d].sampleCount >= 1 via {5,22} fallback, got %s", anchorHour, toJSON(hourly[anchorHour]))
		}
	})
}
