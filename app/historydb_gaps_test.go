package main

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

func openGapsTestDB(t *testing.T) *HistoryDB {
	t.Helper()
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "gaps.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("HistoryDB.init failed")
	}
	t.Cleanup(func() { h.close() })
	return h
}

func insertGapRow(t *testing.T, h *HistoryDB, vehicleID, lineCode, stopName string, lostTs float64, agencyID string) float64 {
	t.Helper()
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	res, err := h.run(`
		INSERT INTO gps_gaps
		  (vehicle_id, line_code, direction, lost_ts, regained_ts, gap_sec, lost_lat, lost_lon, regained_lat, regained_lon, stop_name, at_terminal, feed_wide, agency_id, mode)
		VALUES (?, ?, '0', ?, ?, 180, 41.54, 2.44, 41.541, 2.441, ?, 0, 0, ?, 'bus')`,
		vehicleID, lineCode, lostTs, lostTs+180*1000, stopName, agencyID)
	if err != nil {
		t.Fatalf("insert gps_gaps: %v", err)
	}
	return res.lastID
}

func insertGapVisitRow(t *testing.T, h *HistoryDB, vehicleID, lineCode, stopName string, firstTs, lastTs float64, agencyID string) {
	t.Helper()
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	_, err := h.run(`
		INSERT INTO stop_visits
		  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
		VALUES (?, ?, '0', ?, ?, ?, 1, 1, ?, 'bus')`,
		vehicleID, lineCode, stopName, firstTs, lastTs, agencyID)
	if err != nil {
		t.Fatalf("insert stop_visits: %v", err)
	}
}

func TestGetGpsGapPassesWindowsFilteringAndTotals(t *testing.T) {
	h := openGapsTestDB(t)
	now := float64(time.Date(2026, 11, 10, 14, 0, 0, 0, madrid).UnixMilli())

	// Seed hotspot gap rows (passed via ids):
	// - Bus 2675 has 2 losses (at Stop Alpha on L1 and Stop Beta on L2)
	// - Bus 2676 has 1 loss (at Stop Alpha on L1)
	// - Non-fleet "Bus" has 1 loss (at Stop Alpha on L1) -> must be excluded by isFleet
	gap1 := insertGapRow(t, h, "2675", "L1", "Stop Alpha", now-4*3600*1000, "mataro")
	gap2 := insertGapRow(t, h, "2675", "L2", "Stop Beta", now-3*3600*1000, "mataro")
	gap3 := insertGapRow(t, h, "2676", "L1", "Stop Alpha", now-2*3600*1000, "mataro")
	gapNonFleet := insertGapRow(t, h, "Bus", "L1", "Stop Alpha", now-2*3600*1000, "mataro")

	// Extra gap row for bus 2675 at Stop Alpha to test exact margin/tail exclusion boundaries on visits.
	visitMarginBase := now - 90*60*1000 // firstTs
	// Gap exactly at firstTs - gpsGapPassMarginMs -> visit is EXCLUDED.
	insertGapRow(t, h, "2675", "L1", "Stop Alpha", visitMarginBase-gpsGapPassMarginMs, "mataro")
	insertGapVisitRow(t, h, "2675", "L1", "Stop Alpha", visitMarginBase, visitMarginBase+30*1000, "mataro")

	// Gap exactly at lastTs + gpsGapPassTailMs -> visit is EXCLUDED.
	visitTailBase := now - 50*60*1000
	insertGapRow(t, h, "2675", "L1", "Stop Alpha", visitTailBase+30*1000+gpsGapPassTailMs, "mataro")
	insertGapVisitRow(t, h, "2675", "L1", "Stop Alpha", visitTailBase, visitTailBase+30*1000, "mataro")

	// Clean visit for 2675 just outside the margin window (lost_ts is 1ms before firstTs - margin) -> INCLUDED.
	visitOutsideMargin := now - 6*3600*1000
	insertGapRow(t, h, "2675", "L1", "Stop Alpha", visitOutsideMargin-gpsGapPassMarginMs-1, "mataro")
	insertGapVisitRow(t, h, "2675", "L1", "Stop Alpha", visitOutsideMargin, visitOutsideMargin+20*1000, "mataro")

	// Clean visit for 2675 just outside the tail window (lost_ts is 1ms after lastTs + tail) -> INCLUDED.
	visitOutsideTail := now - 8*3600*1000
	insertGapRow(t, h, "2675", "L1", "Stop Alpha", visitOutsideTail+20*1000+gpsGapPassTailMs+1, "mataro")
	insertGapVisitRow(t, h, "2675", "L1", "Stop Alpha", visitOutsideTail, visitOutsideTail+20*1000, "mataro")

	// Clean-only buses:
	// - 2680: 3 clean passes across L2 and L1 (verifies lines sorting ["L1", "L2"])
	insertGapVisitRow(t, h, "2680", "L2", "Stop Beta", now-3*3600*1000, now-3*3600*1000+1000, "mataro")
	insertGapVisitRow(t, h, "2680", "L1", "Stop Alpha", now-2*3600*1000, now-2*3600*1000+1000, "mataro")
	insertGapVisitRow(t, h, "2680", "L1", "Stop Alpha", now-1*3600*1000, now-1*3600*1000+1000, "mataro")
	// - 2681: 1 clean pass (sorts after 2680 because fewer gpsPasses)
	insertGapVisitRow(t, h, "2681", "L1", "Stop Alpha", now-1*3600*1000, now-1*3600*1000+1000, "mataro")

	// Excluded visits:
	// 1. Non-fleet vehicle ("Bus")
	insertGapVisitRow(t, h, "Bus", "L1", "Stop Alpha", now-1*3600*1000, now-1*3600*1000+1000, "mataro")
	// 2. Non-Mataró agency ("amb")
	insertGapVisitRow(t, h, "2682", "L1", "Stop Alpha", now-1*3600*1000, now-1*3600*1000+1000, "amb")
	// 3. Outside 7-day window (older than since, and >= now)
	insertGapVisitRow(t, h, "2683", "L1", "Stop Alpha", now-8*86400*1000, now-8*86400*1000+1000, "mataro")
	insertGapVisitRow(t, h, "2684", "L1", "Stop Alpha", now, now, "mataro")

	res := h.getGpsGapPasses([]any{gap1, gap2, gap3, gapNonFleet}, Undefined, now)
	if res.Get("error") != nil && !isUndef(res.Get("error")) {
		t.Fatalf("unexpected error: %s", toJSON(res))
	}

	stops := listOf(res.Get("stops"))
	if len(stops) != 2 || stops[0] != "Stop Alpha" || stops[1] != "Stop Beta" {
		t.Fatalf("stops = %v, want [Stop Alpha Stop Beta]", stops)
	}

	buses := listOf(res.Get("buses"))
	if len(buses) != 4 {
		t.Fatalf("expected 4 fleet buses, got %d: %s", len(buses), toJSON(res))
	}
	// Expected sort order: lost desc, then gpsPasses desc:
	// 1) 2675 (lost=2, gpsPasses=2, lines=["L1","L2"])
	// 2) 2676 (lost=1, gpsPasses=0, lines=["L1"])
	// 3) 2680 (lost=0, gpsPasses=3, lines=["L1","L2"])
	// 4) 2681 (lost=0, gpsPasses=1, lines=["L1"])
	wantOrder := []struct {
		id              string
		lost, gpsPasses float64
		lines           []string
	}{
		{"2675", 2, 2, []string{"L1", "L2"}},
		{"2676", 1, 0, []string{"L1"}},
		{"2680", 0, 3, []string{"L1", "L2"}},
		{"2681", 0, 1, []string{"L1"}},
	}
	for i, w := range wantOrder {
		b := asObj(buses[i])
		if b.Str("vehicleId") != w.id || b.Num("lost") != w.lost || b.Num("gpsPasses") != w.gpsPasses {
			t.Errorf("bus[%d] = %s, want id=%s lost=%v gpsPasses=%v", i, toJSON(b), w.id, w.lost, w.gpsPasses)
		}
		gotLines := listOf(b.Get("lines"))
		if len(gotLines) != len(w.lines) {
			t.Errorf("bus[%d] lines = %v, want %v", i, gotLines, w.lines)
		} else {
			for li, wl := range w.lines {
				if gotLines[li] != wl {
					t.Errorf("bus[%d] line[%d] = %v, want %q", i, li, gotLines[li], wl)
				}
			}
		}
	}

	totals := asObj(res.Get("totals"))
	if totals.Num("buses") != 4 || totals.Num("lossBuses") != 2 || totals.Num("cleanBuses") != 2 ||
		totals.Num("gpsPasses") != 6 || totals.Num("lost") != 3 {
		t.Fatalf("unexpected totals: %s", toJSON(totals))
	}

	// Non-Mataró gap at Stop Alpha must NOT exclude a Mataró bus's visit at Stop Alpha.
	// Querying with gap1 only scopes to Stop Alpha (2675: 2, 2680: 2, 2681: 1+1 = 2 -> total 6).
	nonMataroGapTs := now - 20*60*1000
	insertGapRow(t, h, "2681", "L1", "Stop Alpha", nonMataroGapTs, "amb")
	insertGapVisitRow(t, h, "2681", "L1", "Stop Alpha", nonMataroGapTs+60*1000, nonMataroGapTs+70*1000, "mataro")
	res2 := h.getGpsGapPasses([]any{gap1}, math.NaN(), now)
	if asObj(res2.Get("totals")).Num("gpsPasses") != 6 {
		t.Fatalf("expected non-Mataró gap not to exclude Mataró pass (days=NaN -> 7d), got %s", toJSON(res2.Get("totals")))
	}

	// Clamping days > 30 includes the 8-day-old visit for 2683.
	res30 := h.getGpsGapPasses([]any{gap1}, 99.0, now)
	if asObj(res30.Get("totals")).Num("buses") != 4 {
		t.Fatalf("expected 30d window to include 2683 (with gap1 only on Stop Alpha), got %s", toJSON(res30))
	}
}

func TestGetGpsGapPassesEdgeCases(t *testing.T) {
	h := openGapsTestDB(t)
	now := float64(time.Date(2026, 11, 10, 14, 0, 0, 0, madrid).UnixMilli())

	// Gap row with empty stop_name -> returns empty payload without error.
	emptyStopID := insertGapRow(t, h, "2675", "L1", "", now-3600*1000, "mataro")
	res := h.getGpsGapPasses([]any{emptyStopID}, 7.0, now)
	if len(listOf(res.Get("stops"))) != 0 || asObj(res.Get("totals")).Num("buses") != 0 {
		t.Fatalf("expected empty result for empty stop_name gap, got %s", toJSON(res))
	}

	// Empty / invalid ids -> empty payload.
	res = h.getGpsGapPasses([]any{-1.0, 0.0, 1.5, math.NaN()}, 7.0, now)
	if len(listOf(res.Get("stops"))) != 0 || asObj(res.Get("totals")).Num("buses") != 0 {
		t.Fatalf("expected empty result for invalid ids, got %s", toJSON(res))
	}

	// Closed DB -> error field set.
	h.close()
	closedRes := h.getGpsGapPasses([]any{emptyStopID}, 7.0, now)
	if closedRes.Str("error") != "History database unavailable" {
		t.Fatalf("expected unavailable error on closed DB, got %s", toJSON(closedRes))
	}
}
