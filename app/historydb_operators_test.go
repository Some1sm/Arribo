package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func newOperatorTestDB(tb testing.TB) *HistoryDB {
	tb.Helper()
	tb.Setenv("DB_PATH", filepath.Join(tb.TempDir(), "operators.db"))
	h := newHistoryDB()
	if !h.init() {
		tb.Fatal("HistoryDB init failed")
	}
	tb.Cleanup(func() { h.close() })
	return h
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
}

func seedOperatorReportFixture(tb testing.TB, h *HistoryDB, visitsPerOp int) {
	tb.Helper()
	now := float64(nowMs())
	windowMs := 168.0 * 3600000.0
	step := windowMs / float64(visitsPerOp)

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
				ts := now - windowMs + float64(i)*step + 1000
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
}

func BenchmarkGetOperatorReport(b *testing.B) {
	h := newOperatorTestDB(b)
	seedOperatorReportFixture(b, h, 5000)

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
