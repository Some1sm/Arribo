package main

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

func openGapsTestDB(t *testing.T) *HistoryDB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "gaps.db")
	t.Setenv("DB_PATH", dbPath)
	return openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)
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

func insertGapRowEx(t *testing.T, h *HistoryDB, vehicleID, lineCode, stopName string, lostTs, gapSec, lat, lon float64, atTerminal, feedWide int, agencyID string) float64 {
	t.Helper()
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	res, err := h.run(`
		INSERT INTO gps_gaps
		  (vehicle_id, line_code, direction, lost_ts, regained_ts, gap_sec, lost_lat, lost_lon, regained_lat, regained_lon, stop_name, at_terminal, feed_wide, agency_id, mode)
		VALUES (?, ?, '0', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'bus')`,
		vehicleID, lineCode, lostTs, lostTs+gapSec*1000, gapSec, lat, lon, lat+0.0005, lon+0.0005, stopName, atTerminal, feedWide, agencyID)
	if err != nil {
		t.Fatalf("insert gps_gaps: %v", err)
	}
	return res.lastID
}

func TestMedianOrNull(t *testing.T) {
	if got := medianOrNull(nil); got != nil {
		t.Errorf("medianOrNull(nil) = %v, want nil", got)
	}
	if got := medianOrNull([]float64{300, 100, 200}); got != 200.0 {
		t.Errorf("medianOrNull(odd) = %v, want 200", got)
	}
	if got := medianOrNull([]float64{40, 10, 30, 20}); got != 25.0 {
		t.Errorf("medianOrNull(even) = %v, want 25", got)
	}
	if got := medianOrNull([]float64{100, 101}); got != 101.0 {
		t.Errorf("medianOrNull(even rounded) = %v, want 101", got)
	}
}

func TestGetGpsGapHotspotsClusteringFilteringHidingAndSorting(t *testing.T) {
	h := openGapsTestDB(t)
	now := float64(time.Date(2026, 11, 10, 14, 0, 0, 0, madrid).UnixMilli())

	// Seed 4 spatially separated clusters (>1 km apart) to verify tie-break sorting:
	// Cluster A (41.540, 2.440): 3 gaps from 2 buses (2675, 2676) -> recurrent=true, shared tagged.
	insertGapRowEx(t, h, "2675", "L1", "Stop A", now-3*3600*1000, 120, 41.5400, 2.4400, 0, 0, "mataro")
	insertGapRowEx(t, h, "2675", "L1", "Stop A", now-2*3600*1000, 180, 41.5401, 2.4401, 0, 0, "mataro")
	insertGapRowEx(t, h, "2676", "L1", "Stop A", now-4*3600*1000, 240, 41.5401, 2.4400, 0, 0, "mataro")

	// Cluster B (41.550, 2.450): 2 gaps from 2 buses (2675, 2676) -> count=2, vehicles=2.
	insertGapRowEx(t, h, "2675", "L1", "Stop B", now-5*3600*1000, 150, 41.5500, 2.4500, 0, 0, "mataro")
	insertGapRowEx(t, h, "2676", "L1", "Stop B", now-4*3600*1000, 160, 41.5501, 2.4501, 0, 0, "mataro")

	// Cluster C (41.560, 2.460): 2 gaps from 1 bus (2675), older lastTs (now - 3h).
	insertGapRowEx(t, h, "2675", "L1", "Stop C", now-4*3600*1000, 140, 41.5600, 2.4600, 0, 0, "mataro")
	insertGapRowEx(t, h, "2675", "L1", "Stop C", now-3*3600*1000, 140, 41.5601, 2.4601, 0, 0, "mataro")

	// Cluster D (41.570, 2.470): 2 gaps from 1 bus (2676), newer lastTs (now - 1h) -> sorts before C.
	insertGapRowEx(t, h, "2676", "L1", "Stop D", now-2*3600*1000, 130, 41.5700, 2.4700, 0, 0, "mataro")
	insertGapRowEx(t, h, "2676", "L1", "Stop D", now-1*3600*1000, 130, 41.5701, 2.4701, 0, 0, "mataro")

	// Terminal & feed-wide rows (excluded from mapped, counted in totals).
	insertGapRowEx(t, h, "2675", "L1", "Terminal", now-1*3600*1000, 200, 41.5800, 2.4800, 1, 0, "mataro")
	insertGapRowEx(t, h, "2676", "L1", "FeedStall", now-1*3600*1000, 200, 41.5800, 2.4800, 0, 1, "mataro")

	// Query with Undefined defaults and single-digit lineCode "1" -> normalized to "L1".
	res := h.getGpsGapHotspots(gapOpts{days: Undefined, lineCode: "1", vehicleID: Undefined, hide: Undefined, now: now})
	if res.Str("lineCode") != "L1" || res.Num("days") != 7 {
		t.Fatalf("expected lineCode=L1 days=7, got lineCode=%q days=%v", res.Str("lineCode"), res.Num("days"))
	}
	totals := asObj(res.Get("totals"))
	if totals.Num("gaps") != 11 || totals.Num("mapped") != 9 || totals.Num("atTerminal") != 1 || totals.Num("feedWide") != 1 {
		t.Fatalf("unexpected totals: %s", toJSON(totals))
	}
	if totals.Num("recurrentShare") != 33 { // 3/9 = 33%
		t.Errorf("recurrentShare = %v, want 33", totals.Num("recurrentShare"))
	}

	cells := listOf(res.Get("cells"))
	if len(cells) != 4 {
		t.Fatalf("expected 4 cells, got %d", len(cells))
	}
	wantStops := []string{"Stop A", "Stop B", "Stop D", "Stop C"}
	for i, want := range wantStops {
		got := asObj(cells[i]).Str("stopName")
		if got != want {
			t.Errorf("cell[%d].stopName = %q, want %q (cells=%s)", i, got, want, toJSON(cells))
		}
	}
	if !truthy(asObj(cells[0]).Get("recurrent")) {
		t.Errorf("expected Stop A cell to be recurrent")
	}

	// Mataró vehicle regex filter: valid "2675" narrows map & re-clusters; invalid "bad!" is ignored.
	narrowed := h.getGpsGapHotspots(gapOpts{days: math.NaN(), lineCode: "L1", vehicleID: "2675", hide: "", now: now})
	if narrowed.Str("vehicleId") != "2675" || asObj(narrowed.Get("totals")).Num("mapped") != 5 {
		t.Fatalf("expected narrowed vehicle 2675 with 5 mapped gaps, got %s", toJSON(narrowed.Get("totals")))
	}
	ignored := h.getGpsGapHotspots(gapOpts{days: 7.0, lineCode: "L1", vehicleID: "bad!", hide: "", now: now})
	if ignored.Str("vehicleId") != "" || asObj(ignored.Get("totals")).Num("mapped") != 9 {
		t.Fatalf("expected invalid Mataró vehicle ID to be ignored, got vehicleId=%q mapped=%v",
			ignored.Str("vehicleId"), asObj(ignored.Get("totals")).Num("mapped"))
	}

	// Non-Mataró catalog agency vehicle regex filter ("amb").
	insertGapRowEx(t, h, "AMB-12", "B20", "Badalona", now-2*3600*1000, 150, 41.4500, 2.2500, 0, 0, "amb")
	insertGapRowEx(t, h, "AMB-13", "B20", "Badalona", now-1*3600*1000, 150, 41.4500, 2.2500, 0, 0, "amb")
	ambFiltered := h.getGpsGapHotspots(gapOpts{days: 7.0, lineCode: "B20", vehicleID: "AMB-12", hide: "", now: now, agency: "amb"})
	if ambFiltered.Str("vehicleId") != "AMB-12" || asObj(ambFiltered.Get("totals")).Num("mapped") != 1 {
		t.Fatalf("expected catalog agency filter AMB-12 with 1 mapped gap, got vehicleId=%q totals=%s",
			ambFiltered.Str("vehicleId"), toJSON(ambFiltered.Get("totals")))
	}
	ambInvalid := h.getGpsGapHotspots(gapOpts{days: 7.0, lineCode: "B20", vehicleID: "!invalid", hide: "", now: now, agency: "amb"})
	if ambInvalid.Str("vehicleId") != "" || asObj(ambInvalid.Get("totals")).Num("mapped") != 2 {
		t.Fatalf("expected invalid catalog vehicle ID to be ignored, got vehicleId=%q totals=%s",
			ambInvalid.Str("vehicleId"), toJSON(ambInvalid.Get("totals")))
	}

	// Closed DB returns empty payload.
	h.close()
	closed := h.getGpsGapHotspots(gapOpts{days: 7.0, lineCode: "L1", vehicleID: "", hide: "", now: now})
	if asObj(closed.Get("totals")).Num("gaps") != 0 || len(listOf(closed.Get("cells"))) != 0 {
		t.Fatalf("expected empty hotspots on closed DB, got %s", toJSON(closed))
	}
}

func TestGetGpsGapHotspotsHideSuspectAndWatch(t *testing.T) {
	h := openGapsTestDB(t)
	now := float64(time.Date(2026, 11, 10, 14, 0, 0, 0, madrid).UnixMilli())

	// Seed 10 clean baseline buses with 20 stop_visits each on L2 (200 visits, 0 gaps)
	// so line gap rate is low (~0.038).
	for b := 0; b < 10; b++ {
		vid := string(rune('2')) + "60" + string(rune('0'+b))
		for v := 0; v < 20; v++ {
			ts := now - float64(v+1)*60_000
			insertGapVisitRow(t, h, vid, "L2", "Stop Base", ts-10_000, ts, "mataro")
		}
	}
	// Suspect bus 2690: 10 visits, 6 gaps -> n>=4, ratio>>1.5, p<<0.05 => verdict="suspect".
	for v := 0; v < 10; v++ {
		ts := now - float64(v+1)*60_000
		insertGapVisitRow(t, h, "2690", "L2", "Stop Suspect", ts-10_000, ts, "mataro")
	}
	for g := 0; g < 6; g++ {
		insertGapRowEx(t, h, "2690", "L2", "Stop Suspect", now-float64(g+1)*600_000, 150, 41.5400, 2.4400, 0, 0, "mataro")
	}
	// Watch bus 2691: 10 visits, 3 gaps -> n==3 (<4), ratio>>1.5 => verdict="watch".
	for v := 0; v < 10; v++ {
		ts := now - float64(v+1)*60_000
		insertGapVisitRow(t, h, "2691", "L2", "Stop Watch", ts-10_000, ts, "mataro")
	}
	for g := 0; g < 3; g++ {
		insertGapRowEx(t, h, "2691", "L2", "Stop Watch", now-float64(g+1)*600_000, 150, 41.5500, 2.4500, 0, 0, "mataro")
	}
	// Normal/few bus 2692: 40 visits, 1 gap -> kept visible under both hide modes.
	for v := 0; v < 40; v++ {
		ts := now - float64(v+1)*60_000
		insertGapVisitRow(t, h, "2692", "L2", "Stop Few", ts-10_000, ts, "mataro")
	}
	insertGapRowEx(t, h, "2692", "L2", "Stop Few", now-600_000, 150, 41.5600, 2.4600, 0, 0, "mataro")

	// hide="suspect" hides only 2690 (leaving 2691's 3 gaps + 2692's 1 gap = 4 mapped).
	resSuspect := h.getGpsGapHotspots(gapOpts{days: 7.0, lineCode: "L2", vehicleID: "", hide: "suspect", now: now})
	if resSuspect.Str("hide") != "suspect" {
		t.Fatalf("hide = %q, want suspect", resSuspect.Str("hide"))
	}
	hiddenSuspect := listOf(resSuspect.Get("hidden"))
	if len(hiddenSuspect) != 1 || hiddenSuspect[0] != "2690" {
		t.Fatalf("hidden(suspect) = %v, want [2690]", hiddenSuspect)
	}
	if asObj(resSuspect.Get("totals")).Num("mapped") != 4 || len(listOf(resSuspect.Get("cells"))) != 2 {
		t.Fatalf("expected 4 mapped gaps in 2 re-clustered cells, got totals=%s cells=%d",
			toJSON(resSuspect.Get("totals")), len(listOf(resSuspect.Get("cells"))))
	}

	// hide="watch" hides both 2690 (suspect) and 2691 (watch), leaving only 2692's 1 gap.
	resWatch := h.getGpsGapHotspots(gapOpts{days: 7.0, lineCode: "L2", vehicleID: "", hide: "watch", now: now})
	if resWatch.Str("hide") != "watch" {
		t.Fatalf("hide = %q, want watch", resWatch.Str("hide"))
	}
	hiddenWatch := listOf(resWatch.Get("hidden"))
	if len(hiddenWatch) != 2 {
		t.Fatalf("hidden(watch) = %v, want 2 buses (2690 and 2691)", hiddenWatch)
	}
	if asObj(resWatch.Get("totals")).Num("mapped") != 1 || len(listOf(resWatch.Get("cells"))) != 1 {
		t.Fatalf("expected 1 mapped gap in 1 re-clustered cell, got totals=%s cells=%d",
			toJSON(resWatch.Get("totals")), len(listOf(resWatch.Get("cells"))))
	}
}

func recentInServiceMadridMs() float64 {
	t := madridTime(nowMs())
	if t.Hour() >= 9 && t.Hour() <= 20 {
		return float64(time.Date(t.Year(), t.Month(), t.Day(), t.Hour()-1, 30, 0, 0, madrid).UnixMilli())
	}
	if t.Hour() > 20 {
		return float64(time.Date(t.Year(), t.Month(), t.Day(), 19, 30, 0, 0, madrid).UnixMilli())
	}
	prev := t.AddDate(0, 0, -1)
	return float64(time.Date(prev.Year(), prev.Month(), prev.Day(), 19, 30, 0, 0, madrid).UnixMilli())
}

func TestGetLineDelayStatsDefaultsAndFallbacks(t *testing.T) {
	loadTestSchedules(t)
	ts := recentInServiceMadridMs()

	t.Run("defaults_empty_and_closed", func(t *testing.T) {
		h := openGapsTestDB(t)
		// Empty DB with Undefined hoursBack and lineID -> noLineStatsDB().
		empty := h.getLineDelayStats("L1", Undefined, Undefined)
		if empty.Num("totalVisits") != 0 || empty.Get("onTimePct") != nil {
			t.Fatalf("expected empty line stats, got %s", toJSON(empty))
		}
		// Closed DB -> noLineStatsDB().
		h.close()
		closed := h.getLineDelayStats("L1", 24.0, "1")
		if closed.Num("totalVisits") != 0 || closed.Get("onTimePct") != nil {
			t.Fatalf("expected empty line stats on closed DB, got %s", toJSON(closed))
		}
	})

	t.Run("hourly_line_visit_stats_fallback", func(t *testing.T) {
		h := openGapsTestDB(t)
		h.writeMu.Lock()
		_, err := h.run(`
			INSERT INTO hourly_line_visit_stats
			  (line_code, date_hour, visit_count, sample_count, delay_sum, max_delay_mins, on_time_count, early_count, late_count, timestamp, agency_id)
			VALUES ('L3', '2026-11-10T12', 10, 20, 25.0, 6, 7, 1, 2, ?, 'mataro')`, ts)
		h.writeMu.Unlock()
		if err != nil {
			t.Fatalf("insert hourly_line_visit_stats: %v", err)
		}
		got := h.getLineDelayStats("L3", Undefined, Undefined)
		if got.Num("totalVisits") != 10 || got.Num("totalSamples") != 20 || got.Num("avgDelayMins") != 2.5 {
			t.Fatalf("unexpected hourly_visits stats: %s", toJSON(got))
		}
		if truthy(got.Get("severitySplitMeasured")) || got.Get("moderateLatePct") != nil {
			t.Errorf("expected severitySplitMeasured=false for hourly_visits, got %s", toJSON(got))
		}
	})

	t.Run("hourly_line_stats_modern_and_legacy", func(t *testing.T) {
		h := openGapsTestDB(t)
		h.writeMu.Lock()
		_, err := h.run(`
			INSERT INTO hourly_line_stats
			  (line_code, agency, date_hour, sample_count, avg_delay_mins, max_delay_mins, on_time_count, late_count, delay_sum, early_count, timestamp, agency_id)
			VALUES ('L4', 'Mataró Bus', '2026-11-10T12', 10, 2.0, 5, 8, 1, 20.0, 1, ?, 'mataro')`, ts)
		h.writeMu.Unlock()
		if err != nil {
			t.Fatalf("insert modern hourly_line_stats: %v", err)
		}
		modern := h.getLineDelayStats("L4", 24.0, "4")
		if modern.Num("totalVisits") != 10 || modern.Num("onTimePct") != 80 || modern.Num("earlyPct") != 10 || modern.Str("earlySplitNote") != "" {
			t.Fatalf("unexpected modern hourly_logs stats: %s", toJSON(modern))
		}

		// Legacy row (early_count IS NULL) on L5 -> onTimePct & earlyPct are nil with earlySplitNote.
		h.writeMu.Lock()
		_, err = h.run(`
			INSERT INTO hourly_line_stats
			  (line_code, agency, date_hour, sample_count, avg_delay_mins, max_delay_mins, on_time_count, late_count, delay_sum, early_count, timestamp, agency_id)
			VALUES ('L5', 'Mataró Bus', '2026-11-10T12', 10, 2.0, 5, 8, 2, NULL, NULL, ?, 'mataro')`, ts)
		h.writeMu.Unlock()
		if err != nil {
			t.Fatalf("insert legacy hourly_line_stats: %v", err)
		}
		legacy := h.getLineDelayStats("L5", 24.0, "5")
		if legacy.Num("totalVisits") != 10 || legacy.Get("onTimePct") != nil || legacy.Get("earlyPct") != nil || legacy.Str("earlySplitNote") == "" {
			t.Fatalf("unexpected legacy hourly_logs stats: %s", toJSON(legacy))
		}
	})
}

func TestGetGpsGapHotspotsDeterministicTieBreakers(t *testing.T) {
	h := openGapsTestDB(t)
	now := float64(time.Date(2026, 11, 10, 14, 0, 0, 0, madrid).UnixMilli())
	tiedTs := now - 2*3600*1000

	// 1) Single hotspot with 14 rows at the exact same lost_ts and tied stop names
	// ("Stop Zeta" inserted before "Stop Alpha", 7 rows each).
	var clusterIDs []float64
	for i := 0; i < 14; i++ {
		stop := "Stop Zeta"
		if i >= 7 {
			stop = "Stop Alpha"
		}
		id := insertGapRowEx(t, h, "2675", "L1", stop, tiedTs, 150, 41.5400, 2.4400, 0, 0, "mataro")
		clusterIDs = append(clusterIDs, id)
	}

	// 2) 85 spatially separated cells (>500m apart) all tied on count=1, vehicles=1, lastTs=tiedTs,
	// inserted in descending lat order so the lat ASC tie-breaker must reorder before truncating to 80.
	for i := 84; i >= 0; i-- {
		lat := 41.6000 + float64(i)*0.01
		lon := 2.4000
		insertGapRowEx(t, h, "2676", "L1", "Stop Cell", tiedTs, 120, lat, lon, 0, 0, "mataro")
	}

	res1 := h.getGpsGapHotspots(gapOpts{days: 7.0, lineCode: "L1", now: now})
	res2 := h.getGpsGapHotspots(gapOpts{days: 7.0, lineCode: "L1", now: now})
	if string(toJSON(res1)) != string(toJSON(res2)) {
		t.Fatalf("getGpsGapHotspots not byte-identical across repeated runs")
	}

	cells := listOf(res1.Get("cells"))
	if len(cells) != 80 {
		t.Fatalf("len(cells) = %d, want 80", len(cells))
	}

	// Cell 0 is the 14-gap cluster.
	c0 := asObj(cells[0])
	if c0.Str("stopName") != "Stop Alpha" {
		t.Errorf("mode tie-breaker stopName = %q, want %q", c0.Str("stopName"), "Stop Alpha")
	}
	gotGapIDs := listOf(c0.Get("gapIds"))
	if len(gotGapIDs) != 12 {
		t.Fatalf("len(gapIds) = %d, want 12", len(gotGapIDs))
	}
	// byTs tie-breaker must select the top 12 IDs in id DESC order.
	for i := 0; i < 12; i++ {
		wantID := clusterIDs[len(clusterIDs)-1-i]
		if jsNumber(gotGapIDs[i]) != wantID {
			t.Errorf("gapIds[%d] = %v, want %v (id DESC)", i, gotGapIDs[i], wantID)
		}
	}

	// Remaining 79 cells (indices 1..79) must be sorted by lat ASC (41.60, 41.61, ...).
	for i := 1; i < len(cells); i++ {
		prevLat := asObj(cells[i-1]).Num("lat")
		curLat := asObj(cells[i]).Num("lat")
		if i > 1 && curLat <= prevLat {
			t.Errorf("cells[%d].lat=%v not strictly greater than cells[%d].lat=%v", i, curLat, i-1, prevLat)
		}
	}
	if got := asObj(cells[1]).Num("lat"); math.Abs(got-41.60) > 1e-5 {
		t.Errorf("cells[1].lat = %v, want 41.60", got)
	}
}

func TestGetGpsGapPassesAndByIdsDeterminism(t *testing.T) {
	h := openGapsTestDB(t)
	now := float64(time.Date(2026, 11, 10, 14, 0, 0, 0, madrid).UnixMilli())

	// Seed gaps with distinct stops and buses tied on lost=1, gpsPasses=1 (inserted out of vehicleId order).
	g1 := insertGapRow(t, h, "2682", "L1", "Stop Zeta", now-4*3600*1000, "mataro")
	g2 := insertGapRow(t, h, "2670", "L1", "Stop Alpha", now-3*3600*1000, "mataro")
	g3 := insertGapRow(t, h, "2675", "L1", "Stop Zeta", now-2*3600*1000, "mataro")

	// Verify getGpsGapsByIdsE returns rows in deterministic id ASC order regardless of input slice order.
	byIdsA, err := h.getGpsGapsByIdsE([]any{g3, g1, g2})
	if err != nil {
		t.Fatalf("getGpsGapsByIdsE: %v", err)
	}
	byIdsB, err := h.getGpsGapsByIdsE([]any{g1, g2, g3})
	if err != nil {
		t.Fatalf("getGpsGapsByIdsE: %v", err)
	}
	if len(byIdsA) != 3 || len(byIdsB) != 3 {
		t.Fatalf("expected 3 rows, got %d / %d", len(byIdsA), len(byIdsB))
	}
	wantIDs := []float64{g1, g2, g3}
	for i, w := range wantIDs {
		if byIdsA[i].Num("id") != w || byIdsB[i].Num("id") != w {
			t.Errorf("byIds[%d] = (%v, %v), want %v (id ASC)", i, byIdsA[i].Num("id"), byIdsB[i].Num("id"), w)
		}
	}

	// Clean passes (outside gap margin windows) so 2682, 2670, 2675 each have lost=1, gpsPasses=1,
	// and clean-only buses 2692, 2685 each have lost=0, gpsPasses=2.
	for _, veh := range []string{"2682", "2670", "2675"} {
		insertGapVisitRow(t, h, veh, "L1", "Stop Zeta", now-8*3600*1000, now-8*3600*1000+1000, "mataro")
	}
	for _, veh := range []string{"2692", "2685"} {
		insertGapVisitRow(t, h, veh, "L1", "Stop Alpha", now-7*3600*1000, now-7*3600*1000+1000, "mataro")
		insertGapVisitRow(t, h, veh, "L1", "Stop Zeta", now-6*3600*1000, now-6*3600*1000+1000, "mataro")
	}

	res1 := h.getGpsGapPasses([]any{g3, g2, g1}, 7.0, now)
	res2 := h.getGpsGapPasses([]any{g1, g2, g3}, 7.0, now)
	if string(toJSON(res1)) != string(toJSON(res2)) {
		t.Fatalf("getGpsGapPasses not byte-identical across different ID input orders:\n%s\nvs\n%s", toJSON(res1), toJSON(res2))
	}

	stops := listOf(res1.Get("stops"))
	if len(stops) != 2 || stops[0] != "Stop Zeta" || stops[1] != "Stop Alpha" {
		t.Fatalf("stops = %v, want [Stop Zeta Stop Alpha]", stops)
	}

	buses := listOf(res1.Get("buses"))
	wantVehs := []string{"2670", "2675", "2682", "2685", "2692"}
	if len(buses) != len(wantVehs) {
		t.Fatalf("len(buses) = %d, want %d", len(buses), len(wantVehs))
	}
	for i, want := range wantVehs {
		if got := asObj(buses[i]).Str("vehicleId"); got != want {
			t.Errorf("buses[%d].vehicleId = %q, want %q", i, got, want)
		}
	}
}
