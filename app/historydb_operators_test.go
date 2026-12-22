package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newOperatorTestDB(tb testing.TB) *HistoryDB {
	tb.Helper()
	dbPath := filepath.Join(tb.TempDir(), "operators.db")
	tb.Setenv("DB_PATH", dbPath)
	return openSeededTestHistoryDB(tb, dbPath, defaultSnapshotHours, 30)
}

func findOperatorBlock(t *testing.T, rep *Obj, id string) *Obj {
	t.Helper()
	for _, raw := range rep.Arr("operators") {
		op, ok := raw.(*Obj)
		if ok && op.Str("id") == id {
			return op
		}
	}
	t.Fatalf("operator %q not found in report", id)
	return nil
}

func TestGetOperatorReportParity(t *testing.T) {
	t.Run("empty window preserves nil aggregates and zero counts", func(t *testing.T) {
		h := newOperatorTestDB(t)
		rep, err := h.getOperatorReport(24, nil)
		if err != nil {
			t.Fatalf("getOperatorReport: %v", err)
		}
		if rep.Get("hours") != 24.0 {
			t.Errorf("hours = %v, want 24", rep.Get("hours"))
		}
		for _, spec := range reportOperators {
			op := findOperatorBlock(t, rep, spec.ID)
			if op.Get("visits") != 0.0 || op.Get("trips") != 0.0 || op.Get("cancelled") != 0.0 {
				t.Errorf("%s counts = (visits:%v trips:%v cancelled:%v), want (0 0 0)",
					spec.ID, op.Get("visits"), op.Get("trips"), op.Get("cancelled"))
			}
			for _, k := range []string{"avgDelay", "maxDelay", "onTimePct", "earlyPct", "firstTs", "lastTs", "feed"} {
				if op.Get(k) != nil {
					t.Errorf("%s.%s = %#v, want nil", spec.ID, k, op.Get(k))
				}
			}
			buckets, ok := op.Get("buckets").(*Obj)
			if !ok || buckets == nil {
				t.Fatalf("%s.buckets missing", spec.ID)
			}
			for _, bk := range []string{"early", "onTime", "late15", "late30", "late60", "lateOver60"} {
				if buckets.Get(bk) != nil {
					t.Errorf("%s.buckets.%s = %#v, want nil", spec.ID, bk, buckets.Get(bk))
				}
			}
			if len(op.Arr("lines")) != 0 {
				t.Errorf("%s.lines = %s, want empty", spec.ID, toJSON(op.Get("lines")))
			}
			if len(op.Arr("worstStations")) != 0 {
				t.Errorf("%s.worstStations = %s, want empty", spec.ID, toJSON(op.Get("worstStations")))
			}
		}
	})

	t.Run("buckets, ties, station cap, cancellations, and filters", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		tsBase := now - 2*3600000

		insertVisit := func(agency, veh, line, stop string, delay, ts float64) {
			h.writeMu.Lock()
			defer h.writeMu.Unlock()
			if _, err := h.run(`
				INSERT INTO stop_visits
				  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
				VALUES (?, ?, '', ?, ?, ?, ?, 1, ?, 'rail')`,
				veh, line, stop, ts, ts, delay, agency); err != nil {
				t.Fatalf("insert stop_visit: %v", err)
			}
		}

		// Renfe Rodalies visits:
		// Line R2: 3 visits at StationB (delays -2, 0, 14 -> sum=12, avg=4.0, max=14, onTime=1, early=1, late15=1)
		insertVisit("renfe_rodalies", "v1", "R2", "StationB", -2, tsBase+1000)
		insertVisit("renfe_rodalies", "v1", "R2", "StationB", 0, tsBase+2000)
		insertVisit("renfe_rodalies", "v2", "R2", "StationB", 14, tsBase+3000)

		// Line R1: 3 visits at StationA (delays 5, 5, 2 -> sum=12, avg=4.0, max=5, onTime=3)
		// Exact avgDelay tie with R2 (4.0 == 4.0); R1 must sort before R2, and StationA before StationB.
		insertVisit("renfe_rodalies", "v3", "R1", "StationA", 5, tsBase+4000)
		insertVisit("renfe_rodalies", "v3", "R1", "StationA", 5, tsBase+5000)
		insertVisit("renfe_rodalies", "v4", "R1", "StationA", 2, tsBase+6000)

		// Line R3: 3 visits at StationC (delays 20, 45, 70 -> sum=135, avg=45.0, max=70, late30=1, late60=1, lateOver60=1)
		insertVisit("renfe_rodalies", "v5", "R3", "StationC", 20, tsBase+7000)
		insertVisit("renfe_rodalies", "v5", "R3", "StationC", 45, tsBase+8000)
		insertVisit("renfe_rodalies", "v6", "R3", "StationC", 70, tsBase+9000)

		// StationBelowMin: only 2 visits (must be excluded from worstStations)
		insertVisit("renfe_rodalies", "v7", "R2", "StationBelowMin", 90, tsBase+10000)
		insertVisit("renfe_rodalies", "v7", "R2", "StationBelowMin", 90, tsBase+11000)

		// Sentinel delays (must be excluded by validDelaySQL: delay_mins > -15)
		insertVisit("renfe_rodalies", "v_sent1", "R1", "StationA", -15, tsBase+12000)
		insertVisit("renfe_rodalies", "v_sent2", "R1", "StationA", -120, tsBase+13000)

		// Out-of-window visit (older than 24h, must be excluded)
		insertVisit("renfe_rodalies", "v_old", "R1", "StationA", 50, now-25*3600000)

		// Other agency (must be excluded from renfe_rodalies and fgc)
		insertVisit("mataro", "m1", "L1", "Rambla", 30, tsBase+14000)

		// Cancellations: 2 on R1 (has visits), 1 on R7 and 1 on R4 (cancellation-only, must sort R4 then R7)
		nowSec := int64(now / 1000)
		if err := h.withTx(func() error {
			h.recordRailCancelLocked(railCancel{AgencyID: "renfe_rodalies", TripID: "c1", ServiceDate: "20261216", Line: "R1", Start: nowSec - 600, Seen: nowSec})
			h.recordRailCancelLocked(railCancel{AgencyID: "renfe_rodalies", TripID: "c2", ServiceDate: "20261216", Line: "R1", Start: nowSec - 500, Seen: nowSec})
			h.recordRailCancelLocked(railCancel{AgencyID: "renfe_rodalies", TripID: "c3", ServiceDate: "20261216", Line: "R7", Start: nowSec - 400, Seen: nowSec})
			h.recordRailCancelLocked(railCancel{AgencyID: "renfe_rodalies", TripID: "c4", ServiceDate: "20261216", Line: "R4", Start: nowSec - 300, Seen: nowSec})
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		// FGC: 12 stations with 3 visits each to test top-10 worstStations cap and ordering.
		for s := 0; s < 12; s++ {
			stop := fmt.Sprintf("FGC_Stop_%02d", s)
			for k := 0; k < 3; k++ {
				insertVisit("fgc", fmt.Sprintf("fv_%d_%d", s, k), "S1", stop, float64(s+1), tsBase+float64(s*100+k))
			}
		}

		feedObj := O("live", true, "vehiclesNow", 12.0)
		rep, err := h.getOperatorReport(24, map[string]*Obj{"renfe_rodalies": feedObj})
		if err != nil {
			t.Fatalf("getOperatorReport: %v", err)
		}

		// --- Verify Renfe Rodalies ---
		// Valid visits:
		// R2: -2, 0, 14, 90, 90 (5 visits, sum=192, avg=38.4, max=90, onTime=1)
		// R1: 5, 5, 2 (3 visits, sum=12, avg=4.0, max=5, onTime=3)
		// R3: 20, 45, 70 (3 visits, sum=135, avg=45.0, max=70, onTime=0)
		// Total: 11 visits, 7 distinct trips (v1..v7), sum=339, avg=339/11=30.818... -> 30.8, max=90
		// Buckets: early=1 (-2), onTime=4 (0,5,5,2), late15=1 (14), late30=1 (20), late60=1 (45), lateOver60=3 (70,90,90)
		// onTimePct = jsRound(4*1000/11)/10 = 36.4, earlyPct = jsRound(1*1000/11)/10 = 9.1
		// firstTs = tsBase+1000, lastTs = tsBase+11000
		renfe := findOperatorBlock(t, rep, "renfe_rodalies")
		if renfe.Get("visits") != 11.0 {
			t.Errorf("renfe.visits = %v, want 11", renfe.Get("visits"))
		}
		if renfe.Get("trips") != 7.0 {
			t.Errorf("renfe.trips = %v, want 7", renfe.Get("trips"))
		}
		if renfe.Get("cancelled") != 4.0 {
			t.Errorf("renfe.cancelled = %v, want 4", renfe.Get("cancelled"))
		}
		if renfe.Get("avgDelay") != 30.8 {
			t.Errorf("renfe.avgDelay = %v, want 30.8", renfe.Get("avgDelay"))
		}
		if renfe.Get("maxDelay") != 90.0 {
			t.Errorf("renfe.maxDelay = %v, want 90", renfe.Get("maxDelay"))
		}
		if renfe.Get("onTimePct") != 36.4 {
			t.Errorf("renfe.onTimePct = %v, want 36.4", renfe.Get("onTimePct"))
		}
		if renfe.Get("earlyPct") != 9.1 {
			t.Errorf("renfe.earlyPct = %v, want 9.1", renfe.Get("earlyPct"))
		}
		if renfe.Get("firstTs") != tsBase+1000 || renfe.Get("lastTs") != tsBase+11000 {
			t.Errorf("renfe ts range = (%v, %v), want (%v, %v)", renfe.Get("firstTs"), renfe.Get("lastTs"), tsBase+1000, tsBase+11000)
		}
		if renfe.Get("feed") != feedObj {
			t.Errorf("renfe.feed = %v, want feedObj", renfe.Get("feed"))
		}
		buckets := renfe.Get("buckets").(*Obj)
		wantBuckets := map[string]float64{
			"early": 1, "onTime": 4, "late15": 1, "late30": 1, "late60": 1, "lateOver60": 3,
		}
		for k, want := range wantBuckets {
			if buckets.Get(k) != want {
				t.Errorf("renfe.buckets.%s = %v, want %v", k, buckets.Get(k), want)
			}
		}

		// Lines order: R3 (avg 45.0), R2 (avg 38.4), R1 (avg 4.0), then cancellation-only R4, R7.
		lines := renfe.Arr("lines")
		if len(lines) != 5 {
			t.Fatalf("renfe.lines len = %d (%s), want 5", len(lines), toJSON(lines))
		}
		wantLineCodes := []string{"R3", "R2", "R1", "R4", "R7"}
		for i, wantCode := range wantLineCodes {
			if got := lines[i].(*Obj).Str("line"); got != wantCode {
				t.Errorf("renfe.lines[%d].line = %q, want %q", i, got, wantCode)
			}
		}
		r1 := lines[2].(*Obj)
		if r1.Get("visits") != 3.0 || r1.Get("avgDelay") != 4.0 || r1.Get("maxDelay") != 5.0 || r1.Get("onTimePct") != 100.0 || r1.Get("cancelled") != 2.0 {
			t.Errorf("R1 row = %s", toJSON(r1))
		}
		r4 := lines[3].(*Obj)
		if r4.Get("visits") != 0.0 || r4.Get("avgDelay") != nil || r4.Get("maxDelay") != nil || r4.Get("onTimePct") != nil || r4.Get("cancelled") != 1.0 {
			t.Errorf("R4 cancellation-only row = %s", toJSON(r4))
		}

		// Worst stations for Renfe: StationC (avg 45.0), then tie between StationA (avg 4.0) and StationB (avg 4.0).
		// StationBelowMin (2 visits) must be excluded.
		stations := renfe.Arr("worstStations")
		if len(stations) != 3 {
			t.Fatalf("renfe.worstStations len = %d (%s), want 3", len(stations), toJSON(stations))
		}
		wantStations := []string{"StationC", "StationA", "StationB"}
		for i, wantName := range wantStations {
			if got := stations[i].(*Obj).Str("station"); got != wantName {
				t.Errorf("renfe.worstStations[%d].station = %q, want %q", i, got, wantName)
			}
		}

		// --- Verify FGC top-10 station cap ---
		fgc := findOperatorBlock(t, rep, "fgc")
		if fgc.Get("feed") != nil {
			t.Errorf("fgc.feed = %v, want nil", fgc.Get("feed"))
		}
		fgcStations := fgc.Arr("worstStations")
		if len(fgcStations) != 10 {
			t.Fatalf("fgc.worstStations len = %d, want 10", len(fgcStations))
		}
		if fgcStations[0].(*Obj).Str("station") != "FGC_Stop_11" || fgcStations[9].(*Obj).Str("station") != "FGC_Stop_02" {
			t.Errorf("fgc top-10 bounds = (%s .. %s), want (FGC_Stop_11 .. FGC_Stop_02)",
				fgcStations[0].(*Obj).Str("station"), fgcStations[9].(*Obj).Str("station"))
		}
	})

	t.Run("multi-line tie breaking is deterministic", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		ts := now - 60000
		// Insert lines in reverse alphabetical order with identical average delay (6.0).
		for _, code := range []string{"R4", "R2", "R1"} {
			h.recordStopVisit(O("vehicleId", "v_"+code, "lineCode", code, "stopName", "Sants",
				"delayMins", 6.0, "firstTs", ts, "lastTs", ts, "agencyId", "renfe_rodalies", "mode", "rail"))
		}
		rep, err := h.getOperatorReport(24, nil)
		if err != nil {
			t.Fatalf("getOperatorReport: %v", err)
		}
		lines := findOperatorBlock(t, rep, "renfe_rodalies").Arr("lines")
		want := []string{"R1", "R2", "R4"}
		if len(lines) != len(want) {
			t.Fatalf("lines len = %d, want %d", len(lines), len(want))
		}
		for i, w := range want {
			if got := lines[i].(*Obj).Str("line"); got != w {
				t.Errorf("lines[%d] = %q, want %q", i, got, w)
			}
		}
	})

	t.Run("rollup parity across folded, partial-hour, partial-day, and unfolded rows", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		hours := 72.0
		cutoff := now - hours*3600000
		_, hourEnd := railHourCutoff(cutoff)
		_, dayEnd := railDayCutoff(cutoff)

		insertVisit := func(agency, veh, line, stop string, delay, ts float64) {
			h.writeMu.Lock()
			defer h.writeMu.Unlock()
			if _, err := h.run(`
				INSERT INTO stop_visits
				  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
				VALUES (?, ?, '', ?, ?, ?, ?, 1, ?, 'rail')`,
				veh, line, stop, ts, ts, delay, agency); err != nil {
				t.Fatalf("insert stop_visit: %v", err)
			}
		}

		// 1. Pre-cutoff rows (must be excluded even after folding).
		insertVisit("renfe_rodalies", "v_pre1", "R1", "Sants", 40, cutoff-60000)
		insertVisit("renfe_rodalies", "v_pre2", "R1", "Sants", 30, cutoff-3600000)
		insertVisit("fgc", "f_pre1", "S1", "Sarria", 25, cutoff-120000)

		// 2. Partial cutoff hour rows: [cutoff, hourEnd).
		partialHourTs := cutoff + 5000
		if partialHourTs >= hourEnd {
			partialHourTs = cutoff + (hourEnd-cutoff)/2
		}
		insertVisit("renfe_rodalies", "v_ph1", "R1", "Sants", -2, partialHourTs)
		insertVisit("renfe_rodalies", "v_ph2", "R2", "Clot", 8, partialHourTs+1000)
		insertVisit("fgc", "f_ph1", "S1", "Sarria", -4, partialHourTs+500)

		// 3. Partial cutoff day rows after hourEnd (folded in rail_hourly_stats,
		//    still partial for rail_daily_station_stats): [hourEnd, dayEnd).
		if dayEnd-hourEnd > 60000 {
			partialDayTs := hourEnd + 30000
			insertVisit("renfe_rodalies", "v_pd1", "R1", "Sants", 5, partialDayTs)
			insertVisit("renfe_rodalies", "v_pd2", "R2", "Clot", 18, partialDayTs+1000)
			insertVisit("fgc", "f_pd1", "S1", "Sarria", -2, partialDayTs+2000)
		}

		// 4. Folded full-day / full-hour rows: >= dayEnd.
		fullDayTs := dayEnd + 3600000
		insertVisit("renfe_rodalies", "v_fd1", "R1", "Sants", 0, fullDayTs)
		insertVisit("renfe_rodalies", "v_fd1", "R2", "Clot", 35, fullDayTs+3600000)
		insertVisit("renfe_rodalies", "v_fd2", "R3", "Vic", 70, fullDayTs+7200000)
		insertVisit("renfe_rodalies", "v_fd3", "R3", "Vic", 45, fullDayTs+7201000)
		insertVisit("renfe_rodalies", "v_fd4", "R3", "Vic", 10, fullDayTs+7202000)
		// Negative-only line/station to ensure maxDelay is not clobbered by 0.
		insertVisit("fgc", "f_neg1", "L6", "Gracia", -3, fullDayTs+1000)
		insertVisit("fgc", "f_neg2", "L6", "Gracia", -2, fullDayTs+2000)
		insertVisit("fgc", "f_neg3", "L6", "Gracia", -5, fullDayTs+3000)

		// 5. Sentinel delays & non-rail agency (must be excluded).
		insertVisit("renfe_rodalies", "v_sent", "R1", "Sants", -15, fullDayTs+5000)
		insertVisit("mataro", "m1", "L1", "Rambla", 20, fullDayTs+6000)

		normalize := func(rep *Obj) string {
			rep.Set("generatedAt", 0.0)
			return string(toJSON(rep))
		}

		// Baseline before folding (last_id == 0).
		rawBefore, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("raw getOperatorReport: %v", err)
		}
		wantBefore := normalize(rawBefore)

		// Fold all rows and verify exact JSON parity.
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		foldedRep, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("folded getOperatorReport: %v", err)
		}
		if got := normalize(foldedRep); got != wantBefore {
			t.Fatalf("folded report mismatch:\ngot:  %s\nwant: %s", got, wantBefore)
		}

		// Insert unfolded tail rows (id > last_id) and compare folded+tail vs raw.
		tailTs := now - 5*60000
		insertVisit("renfe_rodalies", "v_tail1", "R1", "Sants", 12, tailTs)
		insertVisit("renfe_rodalies", "v_tail2", "R4", "Terrassa", 22, tailTs+1000)
		insertVisit("fgc", "f_tail1", "L6", "Gracia", -1, tailTs+2000)
		insertVisit("renfe_rodalies", "v_tail_sent", "R1", "Sants", -99, tailTs+3000)

		foldedWithTail, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("folded+tail getOperatorReport: %v", err)
		}
		gotWithTail := normalize(foldedWithTail)

		// Clear rollup progress to force raw fallback on the exact same stop_visits rows.
		h.writeMu.Lock()
		_, err = h.run("DELETE FROM rail_rollup_progress")
		h.writeMu.Unlock()
		if err != nil {
			t.Fatalf("clear rail_rollup_progress: %v", err)
		}
		rawWithTail, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("raw+tail getOperatorReport: %v", err)
		}
		if wantWithTail := normalize(rawWithTail); gotWithTail != wantWithTail {
			t.Fatalf("folded+tail report mismatch:\ngot:  %s\nwant: %s", gotWithTail, wantWithTail)
		}

		// Empty window when rollups exist must still return nil aggregates and 0 counts.
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("re-fold: %v", err)
		}
		emptyRep, err := h.getOperatorReport(0.001, nil)
		if err != nil {
			t.Fatalf("empty folded getOperatorReport: %v", err)
		}
		for _, spec := range reportOperators {
			op := findOperatorBlock(t, emptyRep, spec.ID)
			if op.Get("visits") != 0.0 || op.Get("trips") != 0.0 || op.Get("firstTs") != nil || op.Get("lastTs") != nil {
				t.Errorf("%s empty folded window = %s", spec.ID, toJSON(op))
			}
		}
	})

	t.Run("DST repeated 02:00 hour boundary excludes pre-cutoff visits", func(t *testing.T) {
		// 2026-10-25 is Europe/Madrid fall-back DST: 02:00 CEST (UTC+2) repeats as 02:00 CET (UTC+1).
		first0230 := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC)  // 02:30 CEST
		second0230 := time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC) // 02:30 CET
		third0300 := time.Date(2026, 10, 25, 2, 0, 0, 0, time.UTC)   // 03:00 CET

		ch1, end1 := railHourCutoff(float64(first0230.UnixMilli()))
		if ch1 != "2026-10-25 02:00" || end1 != float64(third0300.UnixMilli()) {
			t.Fatalf("first 02:30 CEST cutoff = (%q, %v), want (%q, %v)", ch1, end1, "2026-10-25 02:00", float64(third0300.UnixMilli()))
		}
		ch2, end2 := railHourCutoff(float64(second0230.UnixMilli()))
		if ch2 != "2026-10-25 02:00" || end2 != float64(third0300.UnixMilli()) {
			t.Fatalf("second 02:30 CET cutoff = (%q, %v), want (%q, %v)", ch2, end2, "2026-10-25 02:00", float64(third0300.UnixMilli()))
		}

		// 2026-03-29 is Europe/Madrid spring-forward DST: 01:59 CET jumps to 03:00 CEST.
		spring0130 := time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC) // 01:30 CET
		spring0300 := time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)  // 03:00 CEST
		chs, ends := railHourCutoff(float64(spring0130.UnixMilli()))
		if chs != "2026-03-29 01:00" || ends != float64(spring0300.UnixMilli()) {
			t.Fatalf("spring 01:30 CET cutoff = (%q, %v), want (%q, %v)", chs, ends, "2026-03-29 01:00", float64(spring0300.UnixMilli()))
		}

		// End-to-end folded parity when cutoff falls inside the repeated 02:00 CEST hour.
		h := newOperatorTestDB(t)
		insertVisit := func(veh string, delay float64, ts time.Time) {
			ms := float64(ts.UnixMilli())
			h.writeMu.Lock()
			defer h.writeMu.Unlock()
			if _, err := h.run(`
				INSERT INTO stop_visits
				  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
				VALUES (?, 'R1', '', 'Sants', ?, ?, ?, 1, 'renfe_rodalies', 'rail')`,
				veh, ms, ms, delay); err != nil {
				t.Fatalf("insert dst visit: %v", err)
			}
		}
		// Before cutoff (02:10 CEST) — same date_hour "2026-10-25 02:00", must NOT be counted.
		insertVisit("v_before", 99, time.Date(2026, 10, 25, 0, 10, 0, 0, time.UTC))
		// After cutoff in first pass (02:45 CEST) — must be counted once.
		insertVisit("v_pass1", 4, time.Date(2026, 10, 25, 0, 45, 0, 0, time.UTC))
		// After cutoff in second pass (02:15 CET) — must be counted once.
		insertVisit("v_pass2", 10, time.Date(2026, 10, 25, 1, 15, 0, 0, time.UTC))
		// After repeated hour (03:15 CET) — folded in rail_hourly_stats, must be counted once.
		insertVisit("v_after", 20, time.Date(2026, 10, 25, 2, 15, 0, 0, time.UTC))

		hours := (float64(nowMs()) - float64(first0230.UnixMilli())) / 3600000.0
		rawRep, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("raw dst report: %v", err)
		}
		rawRep.Set("generatedAt", 0.0)
		want := string(toJSON(rawRep))

		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		foldedRep, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("folded dst report: %v", err)
		}
		foldedRep.Set("generatedAt", 0.0)
		if got := string(toJSON(foldedRep)); got != want {
			t.Fatalf("DST folded report mismatch:\ngot:  %s\nwant: %s", got, want)
		}
		if renfe := findOperatorBlock(t, foldedRep, "renfe_rodalies"); renfe.Get("visits") != 3.0 {
			t.Fatalf("DST renfe.visits = %v, want 3 (pre-cutoff 02:10 CEST must be excluded)", renfe.Get("visits"))
		}
	})
}

func TestGetOperatorLineReportParity(t *testing.T) {
	t.Run("empty window preserves zero visits and empty slices", func(t *testing.T) {
		h := newOperatorTestDB(t)
		rawRep, err := h.getOperatorLineReport("renfe_rodalies", "R1", 24)
		if err != nil {
			t.Fatalf("raw getOperatorLineReport: %v", err)
		}
		if rawRep.Get("visits") != 0.0 || len(rawRep.Arr("stations")) != 0 || len(rawRep.Arr("byHour")) != 0 {
			t.Fatalf("unexpected empty report: %s", toJSON(rawRep))
		}
		// Seed a row on another line and fold so rail_rollup_progress.last_id > 0.
		now := float64(nowMs())
		h.recordStopVisit(O("vehicleId", "v_other", "lineCode", "R2", "stopName", "Sants",
			"delayMins", 3.0, "firstTs", now-60000, "lastTs", now-60000, "agencyId", "renfe_rodalies", "mode", "rail"))
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		foldedRep, err := h.getOperatorLineReport("renfe_rodalies", "R1", 24)
		if err != nil {
			t.Fatalf("folded getOperatorLineReport: %v", err)
		}
		if string(toJSON(foldedRep)) != string(toJSON(rawRep)) {
			t.Fatalf("empty folded mismatch:\ngot:  %s\nwant: %s", toJSON(foldedRep), toJSON(rawRep))
		}
	})

	t.Run("rollup parity across folded, partial-hour, partial-day, and unfolded rows", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		hours := 72.0
		cutoff := now - hours*3600000
		_, hourEnd := railHourCutoff(cutoff)
		_, dayEnd := railDayCutoff(cutoff)

		insertVisit := func(agency, veh, line, stop string, delay, ts float64) {
			h.writeMu.Lock()
			defer h.writeMu.Unlock()
			if _, err := h.run(`
				INSERT INTO stop_visits
				  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
				VALUES (?, ?, '', ?, ?, ?, ?, 1, ?, 'rail')`,
				veh, line, stop, ts, ts, delay, agency); err != nil {
				t.Fatalf("insert stop_visit: %v", err)
			}
		}

		// Pre-cutoff row (must be excluded).
		insertVisit("renfe_rodalies", "v_pre", "R1", "Sants", 50, cutoff-60000)

		// Partial cutoff hour: [cutoff, hourEnd).
		partialHourTs := cutoff + 5000
		if partialHourTs >= hourEnd {
			partialHourTs = cutoff + (hourEnd-cutoff)/2
		}
		insertVisit("renfe_rodalies", "v_ph1", "R1", "Sants", -2, partialHourTs)
		insertVisit("renfe_rodalies", "v_ph2", "R1", "Mataro", 4, partialHourTs+1000)

		// Partial cutoff day after hourEnd: [hourEnd, dayEnd).
		if dayEnd-hourEnd > 60000 {
			partialDayTs := hourEnd + 30000
			insertVisit("renfe_rodalies", "v_pd1", "R1", "Sants", 8, partialDayTs)
			insertVisit("renfe_rodalies", "v_pd2", "R1", "Clot", 0, partialDayTs+2000)
		}

		// Full folded days: >= dayEnd across multiple hours of the day.
		fullDayTs := dayEnd + 3600000
		insertVisit("renfe_rodalies", "v_fd1", "R1", "Sants", 5, fullDayTs)
		insertVisit("renfe_rodalies", "v_fd2", "R1", "Mataro", 12, fullDayTs+2*3600000)
		insertVisit("renfe_rodalies", "v_fd3", "R1", "Badalona", -3, fullDayTs+5*3600000)
		insertVisit("renfe_rodalies", "v_fd4", "R1", "Badalona", -2, fullDayTs+5*3600000+1000)

		// Sentinel, other line, and other agency (must be excluded).
		insertVisit("renfe_rodalies", "v_sent", "R1", "Sants", -15, fullDayTs+3000)
		insertVisit("renfe_rodalies", "v_other_line", "R2", "Sants", 20, fullDayTs+4000)
		insertVisit("fgc", "v_other_op", "R1", "Sants", 20, fullDayTs+5000)

		rawBefore, err := h.getOperatorLineReport("renfe_rodalies", "R1", hours)
		if err != nil {
			t.Fatalf("raw getOperatorLineReport: %v", err)
		}
		wantBefore := string(toJSON(rawBefore))

		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		foldedRep, err := h.getOperatorLineReport("renfe_rodalies", "R1", hours)
		if err != nil {
			t.Fatalf("folded getOperatorLineReport: %v", err)
		}
		if got := string(toJSON(foldedRep)); got != wantBefore {
			t.Fatalf("folded line report mismatch:\ngot:  %s\nwant: %s", got, wantBefore)
		}

		// Add unfolded tail rows (id > last_id) and compare folded+tail vs raw.
		tailTs := now - 2*60000
		insertVisit("renfe_rodalies", "v_tail1", "R1", "Sants", 15, tailTs)
		insertVisit("renfe_rodalies", "v_tail2", "R1", "Premia", 2, tailTs+1000)
		insertVisit("renfe_rodalies", "v_tail_sent", "R1", "Premia", -40, tailTs+2000)

		foldedWithTail, err := h.getOperatorLineReport("renfe_rodalies", "R1", hours)
		if err != nil {
			t.Fatalf("folded+tail getOperatorLineReport: %v", err)
		}
		gotWithTail := string(toJSON(foldedWithTail))

		h.writeMu.Lock()
		_, err = h.run("DELETE FROM rail_rollup_progress")
		h.writeMu.Unlock()
		if err != nil {
			t.Fatalf("clear rail_rollup_progress: %v", err)
		}
		rawWithTail, err := h.getOperatorLineReport("renfe_rodalies", "R1", hours)
		if err != nil {
			t.Fatalf("raw+tail getOperatorLineReport: %v", err)
		}
		if wantWithTail := string(toJSON(rawWithTail)); gotWithTail != wantWithTail {
			t.Fatalf("folded+tail line report mismatch:\ngot:  %s\nwant: %s", gotWithTail, wantWithTail)
		}
	})
}

func seedOperatorReportFixture(tb testing.TB, h *HistoryDB, visitsPerOp int) {
	tb.Helper()
	now := float64(nowMs())
	windowMs := 168.0 * 3600000.0
	marginMs := 5.0 * 60000.0
	step := (windowMs - marginMs) / float64(visitsPerOp)

	renfeLines := []string{"R1", "R2", "R2N", "R2S", "R3", "R4", "R7", "R8"}
	fgcLines := []string{"S1", "S2", "L6", "L7", "L8", "S3", "S4", "R5"}
	stops := make([]string, 25)
	for i := range stops {
		stops[i] = fmt.Sprintf("Estacio_%02d", i)
	}
	delays := []float64{-3, -1, 0, 1, 2, 4, 5, 7, 12, 18, 25, 40, 75}

	if err := h.withTx(func() error {
		for _, spec := range []struct {
			agency string
			lines  []string
		}{
			{"renfe_rodalies", renfeLines},
			{"fgc", fgcLines},
		} {
			for i := 0; i < visitsPerOp; i++ {
				ts := now - windowMs + marginMs + float64(i)*step
				veh := fmt.Sprintf("%s_veh_%03d", spec.agency, i%100)
				line := spec.lines[i%len(spec.lines)]
				stop := stops[i%len(stops)]
				delay := delays[i%len(delays)]
				if _, err := h.run(`
					INSERT INTO stop_visits
					  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
					VALUES (?, ?, '', ?, ?, ?, ?, 1, ?, 'rail')`,
					veh, line, stop, ts, ts, delay, spec.agency); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		tb.Fatalf("seedOperatorReportFixture: %v", err)
	}
}

func TestGetOperatorReportQueryCountRegression(t *testing.T) {
	t.Run("unfolded uses single stop_visits scan per operator with no temp B-tree", func(t *testing.T) {
		h := newOperatorTestDB(t)
		seedOperatorReportFixture(t, h, 200)

		var stopVisitsQueries []string
		h.onQuery = func(q string) {
			if strings.Contains(q, "FROM stop_visits") {
				stopVisitsQueries = append(stopVisitsQueries, q)
			}
		}
		rep, err := h.getOperatorReport(168, nil)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("getOperatorReport: %v", err)
		}
		if renfe := findOperatorBlock(t, rep, "renfe_rodalies"); renfe.Get("visits") != 200.0 {
			t.Fatalf("renfe.visits = %v, want 200", renfe.Get("visits"))
		}
		if fgc := findOperatorBlock(t, rep, "fgc"); fgc.Get("visits") != 200.0 {
			t.Fatalf("fgc.visits = %v, want 200", fgc.Get("visits"))
		}

		// Must run at most one stop_visits query per operator in reportOperators (2 total, down from 6).
		if len(stopVisitsQueries) > len(reportOperators) {
			t.Fatalf("stop_visits query count regression: got %d queries, want <= %d", len(stopVisitsQueries), len(reportOperators))
		}

		// Verify the streaming query plan creates no temporary B-trees.
		for i, q := range stopVisitsQueries {
			planRows, err := h.all("EXPLAIN QUERY PLAN "+q, "renfe_rodalies", float64(nowMs())-168*3600000)
			if err != nil {
				t.Fatalf("EXPLAIN QUERY PLAN [%d]: %v", i, err)
			}
			for _, pr := range planRows {
				detail := jsString(pr.Get("detail"))
				if strings.Contains(strings.ToUpper(detail), "TEMP B-TREE") {
					t.Errorf("query [%d] built a temporary B-tree: %s", i, detail)
				}
			}
		}
	})

	t.Run("folded reads rail rollups and bounds stop_visits queries", func(t *testing.T) {
		h := newOperatorTestDB(t)
		seedOperatorReportFixture(t, h, 200)
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}

		var hourlyQueries, dailyQueries, tripQueries, stopVisitsQueries []string
		h.onQuery = func(q string) {
			switch {
			case strings.Contains(q, "FROM rail_hourly_stats"):
				hourlyQueries = append(hourlyQueries, q)
			case strings.Contains(q, "FROM rail_daily_station_stats"):
				dailyQueries = append(dailyQueries, q)
			case strings.Contains(q, "FROM rail_trip_last_seen"):
				tripQueries = append(tripQueries, q)
			case strings.Contains(q, "FROM stop_visits"):
				stopVisitsQueries = append(stopVisitsQueries, q)
			}
		}
		rep, err := h.getOperatorReport(168, nil)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("getOperatorReport: %v", err)
		}
		if renfe := findOperatorBlock(t, rep, "renfe_rodalies"); renfe.Get("visits") != 200.0 {
			t.Fatalf("renfe.visits = %v, want 200", renfe.Get("visits"))
		}
		if fgc := findOperatorBlock(t, rep, "fgc"); fgc.Get("visits") != 200.0 {
			t.Fatalf("fgc.visits = %v, want 200", fgc.Get("visits"))
		}
		if len(hourlyQueries) != len(reportOperators) {
			t.Errorf("rail_hourly_stats queries = %d, want %d", len(hourlyQueries), len(reportOperators))
		}
		if len(dailyQueries) != len(reportOperators) {
			t.Errorf("rail_daily_station_stats queries = %d, want %d", len(dailyQueries), len(reportOperators))
		}
		if len(tripQueries) != len(reportOperators) {
			t.Errorf("rail_trip_last_seen queries = %d, want %d", len(tripQueries), len(reportOperators))
		}
		for i, q := range tripQueries {
			planRows, err := h.all("EXPLAIN QUERY PLAN "+q, "renfe_rodalies", float64(nowMs())-168*3600000)
			if err != nil {
				t.Fatalf("EXPLAIN QUERY PLAN trip[%d]: %v", i, err)
			}
			var usedCovering bool
			for _, pr := range planRows {
				detail := strings.ToUpper(jsString(pr.Get("detail")))
				if strings.Contains(detail, "TEMP B-TREE") {
					t.Errorf("trip query [%d] built a temporary B-tree: %s", i, detail)
				}
				if strings.Contains(detail, "COVERING INDEX IDX_RAIL_TRIP_LAST_SEEN_AGENCY_TS") {
					usedCovering = true
				}
			}
			if !usedCovering {
				t.Errorf("trip query [%d] did not use COVERING INDEX idx_rail_trip_last_seen_agency_ts: %s", i, toJSON(planRows))
			}
		}
		for _, q := range stopVisitsQueries {
			if strings.Contains(q, "SELECT line_code, stop_name, vehicle_id") {
				t.Errorf("folded getOperatorReport fell back to raw row streaming: %s", q)
			}
			isMaxID := strings.Contains(q, "MAX(id)")
			isBounded := strings.Contains(q, "last_ts < ?") || strings.Contains(q, "id > ?")
			if !isMaxID && !isBounded {
				t.Errorf("unbounded stop_visits query in folded mode: %s", q)
			}
		}
	})
}

func TestGetOperatorReportRailTripLastSeenRollup(t *testing.T) {
	insertVisit := func(t *testing.T, h *HistoryDB, agency, veh, line, stop string, delay, ts float64) {
		t.Helper()
		h.writeMu.Lock()
		defer h.writeMu.Unlock()
		if _, err := h.run(`
			INSERT INTO stop_visits
			  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
			VALUES (?, ?, '', ?, ?, ?, ?, 1, ?, 'rail')`,
			veh, line, stop, ts, ts, delay, agency); err != nil {
			t.Fatalf("insert stop_visit: %v", err)
		}
	}

	normalize := func(rep *Obj) string {
		rep.Set("generatedAt", 0.0)
		return string(toJSON(rep))
	}

	t.Run("folded and tail boundary parity with spanning, reappearing, and sentinel trips", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		hours := 24.0
		cutoff := now - hours*3600000

		// Folded visits:
		// 1. Pre-cutoff only (must not be counted).
		insertVisit(t, h, "renfe_rodalies", "v_old_only", "R1", "Sants", 3, cutoff-2*3600000)
		// 2. Folded before cutoff, will reappear in tail after cutoff (must be counted once).
		insertVisit(t, h, "renfe_rodalies", "v_reappear", "R1", "Sants", 4, cutoff-3600000)
		// 3. Folded inside window, will also appear in tail with newer last_ts (must be counted once, lastTs updated).
		insertVisit(t, h, "renfe_rodalies", "v_span", "R1", "Mataro", 2, now-5*3600000)
		// 4. Folded only inside window (counted once).
		insertVisit(t, h, "renfe_rodalies", "v_folded_only", "R2", "Clot", 1, now-4*3600000)
		// 5. Sentinel delay in folded history (must be excluded from trips and lastTs).
		insertVisit(t, h, "renfe_rodalies", "v_folded_sent", "R1", "Sants", -15, now-2*3600000)
		// FGC folded visits:
		insertVisit(t, h, "fgc", "f_span", "S1", "Sarria", 0, now-3*3600000)
		insertVisit(t, h, "fgc", "f_reappear", "S1", "Sarria", 1, cutoff-2*3600000)

		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}

		// Unfolded tail visits (id > tripLastID):
		tailSpanTs := now - 60000
		insertVisit(t, h, "renfe_rodalies", "v_span", "R1", "Sants", 5, tailSpanTs)
		insertVisit(t, h, "renfe_rodalies", "v_reappear", "R1", "Sants", 6, now-2*60000)
		insertVisit(t, h, "renfe_rodalies", "v_tail_new", "R4", "Terrassa", 7, now-3*60000)
		insertVisit(t, h, "renfe_rodalies", "v_tail_new", "R4", "Sabadell", 8, now-2*60000+500)
		// Sentinel delay in tail with latest timestamp (must not count or advance lastTs).
		insertVisit(t, h, "renfe_rodalies", "v_tail_sent", "R1", "Sants", -20, now-10000)
		// Pre-cutoff row inserted in tail (must not count).
		insertVisit(t, h, "renfe_rodalies", "v_tail_pre", "R1", "Sants", 2, cutoff-30*60000)
		// FGC tail visits:
		fgcTailTs := now - 45000
		insertVisit(t, h, "fgc", "f_span", "S1", "Gracia", 2, fgcTailTs)
		insertVisit(t, h, "fgc", "f_reappear", "S1", "Gracia", 3, now-90000)

		foldedWithTail, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("folded+tail getOperatorReport: %v", err)
		}
		got := normalize(foldedWithTail)

		renfe := findOperatorBlock(t, foldedWithTail, "renfe_rodalies")
		if renfe.Get("trips") != 4.0 {
			t.Fatalf("renfe.trips = %v, want 4 (v_folded_only, v_span, v_reappear, v_tail_new)", renfe.Get("trips"))
		}
		if renfe.Get("lastTs") != tailSpanTs {
			t.Fatalf("renfe.lastTs = %v, want %v (v_span tail visit, ignoring v_tail_sent)", renfe.Get("lastTs"), tailSpanTs)
		}
		fgc := findOperatorBlock(t, foldedWithTail, "fgc")
		if fgc.Get("trips") != 2.0 {
			t.Fatalf("fgc.trips = %v, want 2 (f_span, f_reappear)", fgc.Get("trips"))
		}
		if fgc.Get("lastTs") != fgcTailTs {
			t.Fatalf("fgc.lastTs = %v, want %v", fgc.Get("lastTs"), fgcTailTs)
		}

		// Clear rollup progress to compare against raw unfolded scan on the exact same rows.
		h.writeMu.Lock()
		_, err1 := h.run("DELETE FROM rail_rollup_progress")
		_, err2 := h.run("DELETE FROM rail_trip_rollup_progress")
		h.writeMu.Unlock()
		if err1 != nil || err2 != nil {
			t.Fatalf("clear progress: %v %v", err1, err2)
		}
		rawRep, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("raw getOperatorReport: %v", err)
		}
		if want := normalize(rawRep); got != want {
			t.Fatalf("folded+tail vs raw mismatch:\ngot:  %s\nwant: %s", got, want)
		}
	})

	t.Run("upgrade fallback when rail_trip_rollup_progress is empty then backfill", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		insertVisit(t, h, "renfe_rodalies", "u1", "R1", "Sants", 2, now-3*3600000)
		insertVisit(t, h, "renfe_rodalies", "u2", "R1", "Mataro", 5, now-2*3600000)
		insertVisit(t, h, "fgc", "fu1", "S1", "Sarria", 1, now-3600000)

		rawRep, err := h.getOperatorReport(24, nil)
		if err != nil {
			t.Fatalf("raw getOperatorReport: %v", err)
		}
		want := normalize(rawRep)

		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("initial aggregateRailHistory: %v", err)
		}

		// Simulate an upgraded DB where rail_rollup_progress > 0 but rail_trip_rollup_progress is empty.
		h.writeMu.Lock()
		_, err1 := h.run("DELETE FROM rail_trip_rollup_progress")
		_, err2 := h.run("DELETE FROM rail_trip_last_seen")
		h.writeMu.Unlock()
		if err1 != nil || err2 != nil {
			t.Fatalf("simulate upgrade state: %v %v", err1, err2)
		}

		var usedTripRollup bool
		h.onQuery = func(q string) {
			if strings.Contains(q, "FROM rail_trip_last_seen") {
				usedTripRollup = true
			}
		}
		fallbackRep, err := h.getOperatorReport(24, nil)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("upgrade fallback getOperatorReport: %v", err)
		}
		if usedTripRollup {
			t.Fatal("expected raw fallback when rail_trip_rollup_progress is empty")
		}
		if got := normalize(fallbackRep); got != want {
			t.Fatalf("upgrade fallback mismatch:\ngot:  %s\nwant: %s", got, want)
		}

		// Backfill via aggregateRailHistory even with no new stop_visits rows.
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("backfill aggregateRailHistory: %v", err)
		}
		lastID, _ := h.railRollupLastID()
		tripLastID, _ := h.railTripRollupLastID()
		if lastID <= 0 || tripLastID != lastID {
			t.Fatalf("progress mismatch after backfill: rail=%v trip=%v", lastID, tripLastID)
		}

		h.onQuery = func(q string) {
			if strings.Contains(q, "FROM rail_trip_last_seen") {
				usedTripRollup = true
			}
		}
		backfilledRep, err := h.getOperatorReport(24, nil)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("backfilled getOperatorReport: %v", err)
		}
		if !usedTripRollup {
			t.Fatal("expected rail_trip_last_seen to be queried after backfill")
		}
		if got := normalize(backfilledRep); got != want {
			t.Fatalf("backfilled report mismatch:\ngot:  %s\nwant: %s", got, want)
		}
	})

	t.Run("pruneOldRecords prunes expired rail_trip_last_seen rows", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		// Older than delayRetentionDays (default 30): must be pruned.
		insertVisit(t, h, "renfe_rodalies", "v_expired", "R1", "Sants", 3, now-35*86400*1000)
		// Recent: must be retained.
		insertVisit(t, h, "renfe_rodalies", "v_recent", "R1", "Sants", 4, now-2*86400*1000)

		h.pruneOldRecords()

		rows, err := h.all("SELECT vehicle_id FROM rail_trip_last_seen ORDER BY vehicle_id")
		if err != nil {
			t.Fatalf("query rail_trip_last_seen: %v", err)
		}
		if len(rows) != 1 || jsString(rows[0].Get("vehicle_id")) != "v_recent" {
			t.Fatalf("rail_trip_last_seen after prune = %s, want only v_recent", toJSON(rows))
		}
	})
}

func TestGetOperatorLineReportQueryRegression(t *testing.T) {
	t.Run("unfolded runs single stop_visits scan without madrid_hour or temp B-tree", func(t *testing.T) {
		h := newOperatorTestDB(t)
		seedOperatorReportFixture(t, h, 200)

		var allQueries, passes []string
		kindLoads := 0
		h.onQuery = func(q string) {
			allQueries = append(allQueries, q)
			if isVisitKindsLoad(q) {
				kindLoads++
			}
			if isVisitPass(q) {
				passes = append(passes, q)
			}
		}
		rep, err := h.getOperatorLineReport("renfe_rodalies", "R1", 168)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("getOperatorLineReport: %v", err)
		}
		if rep.Get("visits") != 25.0 {
			t.Fatalf("R1 visits = %v, want 25", rep.Get("visits"))
		}
		for _, q := range allQueries {
			if strings.Contains(q, "madrid_hour") {
				t.Fatalf("getOperatorLineReport called madrid_hour UDF: %s", q)
			}
		}
		if kindLoads != 1 || len(passes) != 1 {
			t.Fatalf("unfolded line report: %d reads and %d statements, want 1 and 1", kindLoads, len(passes))
		}
		planRows, err := h.all("EXPLAIN QUERY PLAN "+passes[0], make([]any, strings.Count(passes[0], "?"))...)
		if err != nil {
			t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
		}
		for _, pr := range planRows {
			detail := jsString(pr.Get("detail"))
			if strings.Contains(strings.ToUpper(detail), "TEMP B-TREE") || strings.HasPrefix(detail, "SCAN visits") {
				t.Errorf("unfolded line query built a temporary B-tree or walks all visits: %s", detail)
			}
		}
	})

	t.Run("folded reads rail rollups without madrid_hour or temp B-trees on stop_visits", func(t *testing.T) {
		h := newOperatorTestDB(t)
		seedOperatorReportFixture(t, h, 200)
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		// Add one unfolded row to also exercise and verify the id > last_id tail query plan.
		now := float64(nowMs())
		h.recordStopVisit(O("vehicleId", "tail_v", "lineCode", "R1", "stopName", "Estacio_00",
			"delayMins", 3.0, "firstTs", now-1000, "lastTs", now-1000, "agencyId", "renfe_rodalies", "mode", "rail"))

		var allQueries, hourlyQueries, dailyQueries, stopVisitsQueries []string
		h.onQuery = func(q string) {
			allQueries = append(allQueries, q)
			switch {
			case strings.Contains(q, "FROM rail_hourly_stats"):
				hourlyQueries = append(hourlyQueries, q)
			case strings.Contains(q, "FROM rail_daily_station_stats"):
				dailyQueries = append(dailyQueries, q)
			case strings.Contains(q, "FROM stop_visits"):
				stopVisitsQueries = append(stopVisitsQueries, q)
			}
		}
		rep, err := h.getOperatorLineReport("renfe_rodalies", "R1", 168)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("getOperatorLineReport: %v", err)
		}
		if rep.Get("visits") != 26.0 {
			t.Fatalf("R1 visits = %v, want 26", rep.Get("visits"))
		}
		for _, q := range allQueries {
			if strings.Contains(q, "madrid_hour") {
				t.Fatalf("folded getOperatorLineReport called madrid_hour UDF: %s", q)
			}
		}
		if len(hourlyQueries) != 1 {
			t.Errorf("rail_hourly_stats queries = %d, want 1", len(hourlyQueries))
		}
		if len(dailyQueries) != 1 {
			t.Errorf("rail_daily_station_stats queries = %d, want 1", len(dailyQueries))
		}
		cutoff := now - 168*3600000
		_, dayEnd := railDayCutoff(cutoff)
		lastID, _ := h.railRollupLastID()
		for _, q := range stopVisitsQueries {
			if strings.Contains(q, "MAX(id)") {
				continue
			}
			var planRows []*Obj
			if strings.Contains(q, "last_ts < ?") {
				planRows, err = h.all("EXPLAIN QUERY PLAN "+q, "renfe_rodalies", "R1", cutoff, dayEnd, lastID)
			} else if strings.Contains(q, "id > ?") {
				planRows, err = h.all("EXPLAIN QUERY PLAN "+q, lastID, "renfe_rodalies", "R1", cutoff)
			} else {
				t.Fatalf("unbounded stop_visits query in folded line report: %s", q)
			}
			if err != nil {
				t.Fatalf("EXPLAIN QUERY PLAN: %v (%s)", err, q)
			}
			for _, pr := range planRows {
				detail := jsString(pr.Get("detail"))
				if strings.Contains(strings.ToUpper(detail), "TEMP B-TREE") {
					t.Errorf("stop_visits query built a temporary B-tree: %s (%s)", detail, q)
				}
			}
		}
	})
}

func TestGetOperatorReportWALSnapshotIsolation(t *testing.T) {
	seedSplitSnapshotFixture := func(t *testing.T, h *HistoryDB, hours float64) (tsBase float64) {
		t.Helper()
		now := float64(nowMs())
		cutoff := now - hours*3600000
		_, dayEnd := railDayCutoff(cutoff)
		// Place all visits in full folded Madrid hours and days so every row
		// belongs to rail_hourly_stats / rail_daily_station_stats once folded.
		tsBase = dayEnd + 3600000

		insertVisit := func(veh, line, stop string, delay, ts float64) {
			if err := h.withTx(func() error {
				return h.recordStopVisitLocked(O(
					"vehicleId", veh, "lineCode", line, "stopName", stop,
					"delayMins", delay, "firstTs", ts, "lastTs", ts,
					"agencyId", "renfe_rodalies", "mode", "rail",
				))
			}); err != nil {
				t.Fatalf("insert stop_visit: %v", err)
			}
		}

		// Initial 3 visits -> folded into rail_hourly_stats and rail_daily_station_stats.
		insertVisit("v1", "R1", "Sants", 2, tsBase+1000)
		insertVisit("v2", "R1", "Sants", 4, tsBase+2000)
		insertVisit("v3", "R1", "Sants", 6, tsBase+3000)
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("initial aggregateRailHistory: %v", err)
		}

		// 4 unfolded tail visits (id > lastID) -> total true visits = 7, trips = 7.
		insertVisit("v4", "R1", "Sants", 8, tsBase+4000)
		insertVisit("v5", "R1", "Sants", 10, tsBase+5000)
		insertVisit("v6", "R1", "Sants", 12, tsBase+6000)
		insertVisit("v7", "R1", "Sants", 14, tsBase+7000)
		return tsBase
	}

	t.Run("concurrent aggregateRailHistory before rail_hourly_stats", func(t *testing.T) {
		h := newOperatorTestDB(t)
		const hours = 72.0
		seedSplitSnapshotFixture(t, h, hours)

		var triggered atomic.Bool
		var aggErr error
		h.queryHook = func(q string) {
			if strings.Contains(q, "FROM rail_hourly_stats") && triggered.CompareAndSwap(false, true) {
				_, aggErr = h.aggregateRailHistory()
			}
		}
		defer func() { h.queryHook = nil }()

		rep, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("getOperatorReport: %v", err)
		}
		if !triggered.Load() {
			t.Fatal("queryHook did not fire before rail_hourly_stats")
		}
		if aggErr != nil {
			t.Fatalf("concurrent aggregateRailHistory failed: %v", aggErr)
		}

		renfe := findOperatorBlock(t, rep, "renfe_rodalies")
		if renfe.Get("visits") != 7.0 {
			t.Errorf("renfe.visits = %v, want 7", renfe.Get("visits"))
		}
		if renfe.Get("trips") != 7.0 {
			t.Errorf("renfe.trips = %v, want 7", renfe.Get("trips"))
		}
		lines := renfe.Arr("lines")
		if len(lines) != 1 || lines[0].(*Obj).Get("visits") != 7.0 {
			t.Errorf("renfe.lines = %s, want single R1 row with 7 visits", toJSON(lines))
		}
		stations := renfe.Arr("worstStations")
		if len(stations) != 1 || stations[0].(*Obj).Get("visits") != 7.0 {
			t.Errorf("renfe.worstStations = %s, want single Sants row with 7 visits", toJSON(stations))
		}
	})

	t.Run("concurrent aggregateRailHistory before rail_daily_station_stats", func(t *testing.T) {
		h := newOperatorTestDB(t)
		const hours = 72.0
		seedSplitSnapshotFixture(t, h, hours)

		var triggered atomic.Bool
		var aggErr error
		h.queryHook = func(q string) {
			if strings.Contains(q, "FROM rail_daily_station_stats") && triggered.CompareAndSwap(false, true) {
				_, aggErr = h.aggregateRailHistory()
			}
		}
		defer func() { h.queryHook = nil }()

		rep, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("getOperatorReport: %v", err)
		}
		if !triggered.Load() {
			t.Fatal("queryHook did not fire before rail_daily_station_stats")
		}
		if aggErr != nil {
			t.Fatalf("concurrent aggregateRailHistory failed: %v", aggErr)
		}

		renfe := findOperatorBlock(t, rep, "renfe_rodalies")
		if renfe.Get("visits") != 7.0 {
			t.Errorf("renfe.visits = %v, want 7", renfe.Get("visits"))
		}
		if renfe.Get("trips") != 7.0 {
			t.Errorf("renfe.trips = %v, want 7", renfe.Get("trips"))
		}
		stations := renfe.Arr("worstStations")
		if len(stations) != 1 || stations[0].(*Obj).Get("visits") != 7.0 {
			t.Errorf("renfe.worstStations = %s, want single Sants row with 7 visits (consistent with operator total)", toJSON(stations))
		}
	})

	t.Run("concurrent recordStopVisitLocked before meta query", func(t *testing.T) {
		h := newOperatorTestDB(t)
		const hours = 72.0
		now := float64(nowMs())
		cutoff := now - hours*3600000
		_, dayEnd := railDayCutoff(cutoff)
		tsBase := dayEnd + 3600000

		for i, veh := range []string{"v1", "v2", "v3"} {
			ts := tsBase + float64(i+1)*1000
			if err := h.withTx(func() error {
				return h.recordStopVisitLocked(O(
					"vehicleId", veh, "lineCode", "R1", "stopName", "Sants",
					"delayMins", 3.0, "firstTs", ts, "lastTs", ts,
					"agencyId", "renfe_rodalies", "mode", "rail",
				))
			}); err != nil {
				t.Fatalf("seed visit %s: %v", veh, err)
			}
		}
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}

		lateTs := tsBase + 60000
		var triggered atomic.Bool
		var writeErr error
		h.queryHook = func(q string) {
			if strings.Contains(q, "FROM rail_trip_last_seen") && triggered.CompareAndSwap(false, true) {
				writeErr = h.withTx(func() error {
					return h.recordStopVisitLocked(O(
						"vehicleId", "v4_new", "lineCode", "R1", "stopName", "Sants",
						"delayMins", 9.0, "firstTs", lateTs, "lastTs", lateTs,
						"agencyId", "renfe_rodalies", "mode", "rail",
					))
				})
			}
		}
		defer func() { h.queryHook = nil }()

		rep, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("getOperatorReport: %v", err)
		}
		if !triggered.Load() {
			t.Fatal("queryHook did not fire before meta query")
		}
		if writeErr != nil {
			t.Fatalf("concurrent recordStopVisitLocked failed: %v", writeErr)
		}

		renfe := findOperatorBlock(t, rep, "renfe_rodalies")
		if renfe.Get("visits") != 3.0 {
			t.Errorf("renfe.visits = %v, want 3", renfe.Get("visits"))
		}
		if renfe.Get("trips") != 3.0 {
			t.Errorf("renfe.trips = %v, want 3 (must not observe concurrent v4_new)", renfe.Get("trips"))
		}
		if renfe.Get("lastTs") != tsBase+3000 {
			t.Errorf("renfe.lastTs = %v, want %v", renfe.Get("lastTs"), tsBase+3000)
		}

		// Subsequent read after the snapshot closes must observe the committed 4th visit/trip.
		h.queryHook = nil
		after, err := h.getOperatorReport(hours, nil)
		if err != nil {
			t.Fatalf("follow-up getOperatorReport: %v", err)
		}
		renfeAfter := findOperatorBlock(t, after, "renfe_rodalies")
		if renfeAfter.Get("visits") != 4.0 || renfeAfter.Get("trips") != 4.0 {
			t.Errorf("follow-up renfe counts = (visits:%v trips:%v), want (4 4)", renfeAfter.Get("visits"), renfeAfter.Get("trips"))
		}
	})
}

func TestGetOperatorLineReportWALSnapshotIsolation(t *testing.T) {
	seedSplitLineFixture := func(t *testing.T, h *HistoryDB, hours float64) {
		t.Helper()
		now := float64(nowMs())
		cutoff := now - hours*3600000
		_, dayEnd := railDayCutoff(cutoff)
		tsBase := dayEnd + 3600000

		insertVisit := func(veh, stop string, delay, ts float64) {
			if err := h.withTx(func() error {
				return h.recordStopVisitLocked(O(
					"vehicleId", veh, "lineCode", "R1", "stopName", stop,
					"delayMins", delay, "firstTs", ts, "lastTs", ts,
					"agencyId", "renfe_rodalies", "mode", "rail",
				))
			}); err != nil {
				t.Fatalf("insert stop_visit: %v", err)
			}
		}

		// 3 folded visits + 4 unfolded visits = 7 true visits.
		insertVisit("v1", "Sants", 2, tsBase+1000)
		insertVisit("v2", "Sants", 4, tsBase+2000)
		insertVisit("v3", "Sants", 6, tsBase+3000)
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("initial aggregateRailHistory: %v", err)
		}
		insertVisit("v4", "Sants", 8, tsBase+4000)
		insertVisit("v5", "Sants", 10, tsBase+5000)
		insertVisit("v6", "Sants", 12, tsBase+6000)
		insertVisit("v7", "Sants", 14, tsBase+7000)
	}

	sumVisits := func(rows []any) float64 {
		var s float64
		for _, raw := range rows {
			s += jsNumber(raw.(*Obj).Get("visits"))
		}
		return s
	}

	for _, tc := range []struct {
		name     string
		querySub string
	}{
		{"concurrent aggregateRailHistory before rail_hourly_stats", "FROM rail_hourly_stats"},
		{"concurrent aggregateRailHistory before rail_daily_station_stats", "FROM rail_daily_station_stats"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newOperatorTestDB(t)
			const hours = 72.0
			seedSplitLineFixture(t, h, hours)

			var triggered atomic.Bool
			var aggErr error
			h.queryHook = func(q string) {
				if strings.Contains(q, tc.querySub) && triggered.CompareAndSwap(false, true) {
					_, aggErr = h.aggregateRailHistory()
				}
			}
			defer func() { h.queryHook = nil }()

			rep, err := h.getOperatorLineReport("renfe_rodalies", "R1", hours)
			if err != nil {
				t.Fatalf("getOperatorLineReport: %v", err)
			}
			if !triggered.Load() {
				t.Fatalf("queryHook did not fire before %s", tc.querySub)
			}
			if aggErr != nil {
				t.Fatalf("concurrent aggregateRailHistory failed: %v", aggErr)
			}
			if rep.Get("visits") != 7.0 {
				t.Errorf("line report visits = %v, want 7", rep.Get("visits"))
			}
			if got := sumVisits(rep.Arr("stations")); got != 7.0 {
				t.Errorf("sum(stations.visits) = %v, want 7", got)
			}
			if got := sumVisits(rep.Arr("byHour")); got != 7.0 {
				t.Errorf("sum(byHour.visits) = %v, want 7", got)
			}
		})
	}
}

func TestGtfsRtFeedStats(t *testing.T) {
	prevPollers := gtfsRtPollers
	t.Cleanup(func() { gtfsRtPollers = prevPollers })

	// Empty pollers slice returns an empty map.
	gtfsRtPollers = nil
	if got := gtfsRtFeedStats(); len(got) != 0 {
		t.Fatalf("empty pollers: got %d entries, want 0", len(got))
	}

	nilSnapPoller := &rtPoller{
		src:          rtSource{AgencyID: "fgc"},
		implausible:  3,
		closedVisits: 7,
	}

	activePoller := &rtPoller{
		src:          rtSource{AgencyID: "renfe_rodalies"},
		implausible:  2,
		closedVisits: 41,
	}
	activePoller.snap.Store(&rtSnapshot{
		FetchedAt: time.Now().Add(-10 * time.Second),
		Vehicles: []rtVehicle{
			{TripID: "t1", LineCode: "R1"},
			{TripID: "t2", LineCode: "R2"},
		},
	})

	errPoller := &rtPoller{
		src:          rtSource{AgencyID: "tram_bcn", vehicleURL: fixedURL("https://example.invalid/vehicles.pb")},
		implausible:  5,
		closedVisits: 12,
	}
	errPoller.snap.Store(&rtSnapshot{
		FetchedAt:   time.Now().Add(-4 * time.Second),
		VehiclesErr: "vehicles timeout",
		TripsErr:    "trips 503",
	})

	gtfsRtPollers = []*rtPoller{nilSnapPoller, activePoller, errPoller}
	stats := gtfsRtFeedStats()
	if len(stats) != 3 {
		t.Fatalf("stats len = %d, want 3", len(stats))
	}

	fgc := stats["fgc"]
	if fgc == nil {
		t.Fatal("missing fgc entry")
	}
	if fgc.Get("live") != true || fgc.Get("implausibleDropped") != 3.0 || fgc.Get("visitsClosed") != 7.0 {
		t.Errorf("fgc base fields = %s", toJSON(fgc))
	}
	for _, k := range []string{"vehiclesNow", "fetchAgeSec", "vehiclesError", "tripUpdatesError"} {
		if fgc.Has(k) {
			t.Errorf("fgc with nil snapshot unexpectedly has %q = %v", k, fgc.Get(k))
		}
	}

	renfe := stats["renfe_rodalies"]
	if renfe == nil {
		t.Fatal("missing renfe_rodalies entry")
	}
	if renfe.Get("live") != true || renfe.Get("implausibleDropped") != 2.0 || renfe.Get("visitsClosed") != 41.0 {
		t.Errorf("renfe base fields = %s", toJSON(renfe))
	}
	if renfe.Get("vehiclesNow") != 2.0 {
		t.Errorf("renfe.vehiclesNow = %v, want 2", renfe.Get("vehiclesNow"))
	}
	if age := jsNumber(renfe.Get("fetchAgeSec")); age < 9 || age > 13 {
		t.Errorf("renfe.fetchAgeSec = %v, want in [9, 13]", age)
	}
	if renfe.Get("vehiclesError") != nil || renfe.Get("tripUpdatesError") != nil {
		t.Errorf("renfe errors = (%v, %v), want (nil, nil)", renfe.Get("vehiclesError"), renfe.Get("tripUpdatesError"))
	}

	tram := stats["tram_bcn"]
	if tram == nil {
		t.Fatal("missing tram_bcn entry")
	}
	if tram.Get("vehiclesNow") != 0.0 || tram.Get("implausibleDropped") != 5.0 || tram.Get("visitsClosed") != 12.0 {
		t.Errorf("tram counts = %s", toJSON(tram))
	}
	if age := jsNumber(tram.Get("fetchAgeSec")); age < 3 || age > 7 {
		t.Errorf("tram.fetchAgeSec = %v, want in [3, 7]", age)
	}
	if tram.Get("vehiclesError") != "vehicles timeout" || tram.Get("tripUpdatesError") != "trips 503" {
		t.Errorf("tram errors = (%v, %v), want (vehicles timeout, trips 503)", tram.Get("vehiclesError"), tram.Get("tripUpdatesError"))
	}
}

// A feed with predictions only must not read as "0 buses".
func TestGtfsRtFeedStatsWithoutPositions(t *testing.T) {
	prevPollers := gtfsRtPollers
	t.Cleanup(func() { gtfsRtPollers = prevPollers })
	p := &rtPoller{src: rtSource{AgencyID: "amb"}}
	p.snap.Store(&rtSnapshot{FetchedAt: time.Now(), TripUpdates: 512})
	gtfsRtPollers = []*rtPoller{p}

	amb := gtfsRtFeedStats()["amb"]
	if amb.Has("vehiclesNow") {
		t.Errorf("positionless feed reports vehiclesNow = %v", amb.Get("vehiclesNow"))
	}
	if amb.Get("positions") != false || amb.Get("tripsNow") != 512.0 {
		t.Errorf("positionless feed = %s, want positions false and tripsNow 512", toJSON(amb))
	}
}

// A station seen a couple of times does not lead the worst ones, nor does a
// line or stop that has too few observations for a percentage.
func TestWorstFirstPutsFewObservationsLast(t *testing.T) {
	m := tallyMap{
		"few":  {visits: 3, delaySum: 90},
		"mild": {visits: 40, delaySum: 80},
		"bad":  {visits: minRateSamples, delaySum: 60},
	}
	var got []string
	for _, s := range m.worstFirst(3) {
		got = append(got, s.name)
	}
	if want := "bad,mild,few"; strings.Join(got, ",") != want {
		t.Errorf("worstFirst = %v, want %s", got, want)
	}
}

func BenchmarkGetOperatorReport(b *testing.B) {
	h := newOperatorTestDB(b)
	seedOperatorReportFixture(b, h, 5000)
	if _, err := h.aggregateRailHistory(); err != nil {
		b.Fatalf("aggregateRailHistory: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rep, err := h.getOperatorReport(168, nil)
		if err != nil {
			b.Fatalf("getOperatorReport: %v", err)
		}
		if rep == nil {
			b.Fatal("nil report")
		}
	}
}

func BenchmarkGetOperatorLineReport(b *testing.B) {
	h := newOperatorTestDB(b)
	seedOperatorReportFixture(b, h, 5000)
	if _, err := h.aggregateRailHistory(); err != nil {
		b.Fatalf("aggregateRailHistory: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rep, err := h.getOperatorLineReport("renfe_rodalies", "R1", 168)
		if err != nil {
			b.Fatalf("getOperatorLineReport: %v", err)
		}
		if rep == nil {
			b.Fatal("nil report")
		}
	}
}

// readOperatorLineVisits stores rows (stop, delay, last_ts) as visits of line
// R1, with one of another line, and counts R1's.
func readOperatorLineVisits(t *testing.T, onTimeMax, hoursUntil float64,
	addStation func(string, float64, float64, float64, float64), addHour func(int, float64, float64, float64), rows [][]any) {
	t.Helper()
	h := newOperatorTestDB(t)
	seedNetworkVisit(t, h, "renfe_rodalies", "R2", "Mataró", 3, rows[0][2].(float64))
	for _, row := range rows {
		seedNetworkVisit(t, h, "renfe_rodalies", "R1", row[0].(string), row[1].(float64), row[2].(float64))
	}
	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()
	sc := visitScan{rowScope: rowScope{until: endOfTime, where: " AND agency_id = ? AND line_code = ?", args: []any{"renfe_rodalies", "R1"}}}
	if err := r.addOperatorLineVisits(sc, onTimeMax, hoursUntil, addStation, addHour); err != nil {
		t.Fatalf("addOperatorLineVisits: %v", err)
	}
}

func TestOperatorLineVisits(t *testing.T) {
	// 2026-07-15 10:00:00 Europe/Madrid (CEST = UTC+2 -> 08:00 UTC).
	boundary := float64(time.Date(2026, 7, 15, 8, 0, 0, 0, time.UTC).UnixMilli())
	beforeBoundary := boundary - 60_000 // 09:59 Madrid
	atBoundary := boundary              // 10:00 Madrid
	afterBoundary := boundary + 60_000  // 10:01 Madrid

	t.Run("unbounded updates both station and hour buckets and classifies on-time bounds", func(t *testing.T) {
		stations := map[string]*operatorLineStationAgg{}
		var hours [24]operatorHourAgg
		addStation := func(stopName string, n, dSum, mDelay, rOnTime float64) {
			sa := stations[stopName]
			if sa == nil {
				sa = &operatorLineStationAgg{station: stopName, maxDelay: mDelay}
				stations[stopName] = sa
			} else if mDelay > sa.maxDelay {
				sa.maxDelay = mDelay
			}
			sa.visits += n
			sa.delaySum += dSum
			sa.onTime += rOnTime
		}
		addHour := func(hr int, n, dSum, rOnTime float64) {
			hours[hr].visits += n
			hours[hr].delaySum += dSum
			hours[hr].onTime += rOnTime
		}

		readOperatorLineVisits(t, 5, endOfTime, addStation, addHour, [][]any{
			{"Mataró", -2.0, beforeBoundary}, // early (not on-time)
			{"Mataró", -1.0, beforeBoundary}, // on-time lower bound
			{"Mataró", 5.0, atBoundary},      // on-time upper bound
			{"Mataró", 6.0, afterBoundary},   // late (not on-time)
		})

		sa := stations["Mataró"]
		if sa == nil || sa.visits != 4 || sa.delaySum != 8 || sa.maxDelay != 6 || sa.onTime != 2 {
			t.Fatalf("station agg = %+v, want visits=4 delaySum=8 maxDelay=6 onTime=2", sa)
		}
		if hours[9].visits != 2 || hours[9].onTime != 1 {
			t.Fatalf("hours[9] = %+v, want visits=2 onTime=1", hours[9])
		}
		if hours[10].visits != 2 || hours[10].onTime != 1 {
			t.Fatalf("hours[10] = %+v, want visits=2 onTime=1", hours[10])
		}
	})

	t.Run("hourBoundaryEnd gates addHour strictly to ts < hourBoundaryEnd while always updating stations", func(t *testing.T) {
		stations := map[string]*operatorLineStationAgg{}
		var hours [24]operatorHourAgg
		addStation := func(stopName string, n, dSum, mDelay, rOnTime float64) {
			sa := stations[stopName]
			if sa == nil {
				sa = &operatorLineStationAgg{station: stopName, maxDelay: mDelay}
				stations[stopName] = sa
			} else if mDelay > sa.maxDelay {
				sa.maxDelay = mDelay
			}
			sa.visits += n
			sa.delaySum += dSum
			sa.onTime += rOnTime
		}
		addHour := func(hr int, n, dSum, rOnTime float64) {
			hours[hr].visits += n
			hours[hr].delaySum += dSum
			hours[hr].onTime += rOnTime
		}

		readOperatorLineVisits(t, 5, boundary, addStation, addHour, [][]any{
			{"Mataró", 2.0, beforeBoundary}, // station + hour 9
			{"Mataró", 4.0, atBoundary},     // station only (ts == boundary)
			{"Mataró", 7.0, afterBoundary},  // station only (ts > boundary)
		})

		sa := stations["Mataró"]
		if sa == nil || sa.visits != 3 || sa.delaySum != 13 || sa.maxDelay != 7 || sa.onTime != 2 {
			t.Fatalf("station agg = %+v, want visits=3 delaySum=13 maxDelay=7 onTime=2", sa)
		}
		if hours[9].visits != 1 || hours[9].delaySum != 2 || hours[9].onTime != 1 {
			t.Fatalf("hours[9] = %+v, want visits=1 delaySum=2 onTime=1", hours[9])
		}
		if hours[10].visits != 0 {
			t.Fatalf("hours[10] = %+v, want 0 visits when ts >= hourBoundaryEnd", hours[10])
		}
	})
}
