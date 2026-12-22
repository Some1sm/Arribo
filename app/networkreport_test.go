package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestNetworkReport: the train blocks in the bus report's shapes, with the
// rail rules (on time up to 5 min, severe beyond 15), stations below the
// minimum left out, and the per-hour heatmap cells.
func TestNetworkReport(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "h.db")
	t.Setenv("DB_PATH", dbPath)
	h := openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)
	now := float64(nowMs())
	i := 0
	add := func(agency, line, stop string, delay float64) {
		i++
		h.recordStopVisit(O("vehicleId", "v"+numToString(float64(i)), "lineCode", line, "stopName", stop,
			"delayMins", delay, "firstTs", now-60000, "lastTs", now-60000, "agencyId", agency, "mode", "rail"))
	}
	for _, d := range []float64{0, 4, 6, 20} { // R1 at Mataró: one on time... one severe
		add("renfe_rodalies", "R1", "Mataró", d)
	}
	for _, d := range []float64{1, 2, 3} {
		add("renfe_rodalies", "R2", "Sants", d)
	}
	add("renfe_rodalies", "R2", "Clot", 30) // one visit: below the station minimum
	add("mataro", "L1", "Rambla", 9)        // another operator's: not counted

	rep, err := h.getNetworkReport(24, nil, map[string][]int{"renfe_rodalies": {5, 6, 23}})
	if err != nil {
		t.Fatal(err)
	}
	var renfe *Obj
	for _, o := range rep.Get("operators").([]any) {
		if field(o, "agencyId") == "renfe_rodalies" {
			renfe = o.(*Obj)
		}
	}
	if renfe == nil {
		t.Fatal("no Rodalies block")
	}
	st := renfe.Get("agencyStats").(*Obj)
	// 8 visits: on time (-1..5) = 0,4,1,2,3 = 5; late (>5) = 6,20,30 = 3; severe (>15) = 20,30.
	if st.Get("totalVisits") != 8.0 || st.Get("onTimePct") != 62.5 || st.Get("latePct") != 37.5 || st.Get("severeLatePct") != 25.0 || st.Get("linesCount") != 2.0 {
		t.Errorf("stats: %s", toJSON(st))
	}
	lines := renfe.Get("rankingMostDelayed").([]any)
	if len(lines) != 2 || field(lines[0], "lineCode") != "R2" || field(lines[0], "avgDelay") != 9.0 {
		t.Errorf("lines (worst first): %s", toJSON(lines))
	}
	stops := renfe.Get("allStopDelays").([]any)
	if len(stops) != 2 {
		t.Fatalf("stops (Clot has one visit): %s", toJSON(stops))
	}
	mat := stops[0].(*Obj)
	if mat.Get("stopName") != "Mataró" || mat.Get("avgDelay") != 7.5 || mat.Get("severeLatePct") != 25.0 || mat.Get("isBottleneck") != true {
		t.Errorf("Mataró: %s", toJSON(mat))
	}
	if stops[1].(*Obj).Get("isBottleneck") != false {
		t.Errorf("Sants is no bottleneck: %s", toJSON(stops[1]))
	}
	cells := mat.Get("hourly").([]any)
	busy := 0
	for _, c := range cells {
		if jsNumber(field(c, "sampleCount")) > 0 {
			busy++
			if field(c, "sampleCount") != 4.0 {
				t.Errorf("cell: %s", toJSON(c))
			}
		}
	}
	if len(cells) != 24 || busy != 1 {
		t.Errorf("heatmap cells: %d, %d busy", len(cells), busy)
	}
	hrs := renfe.Get("hourlyDelays").([]any)
	total := 0.0
	for _, hr := range hrs {
		total += jsNumber(field(hr, "visitCount"))
	}
	if len(hrs) != 24 || total != 8 {
		t.Errorf("hourly: %d rows, %v visits", len(hrs), total)
	}
	if hs := renfe.Get("scheduledHours").([]any); len(hs) != 3 || hs[0] != 5.0 {
		t.Errorf("scheduled hours: %s", toJSON(hs))
	}
	if renfe.Get("onTimeMaxMins") != 5.0 || renfe.Get("severeLateMins") != 15.0 || renfe.Get("delayMeasurementComparison") != nil {
		t.Errorf("rules: %s", toJSON(renfe))
	}
}

// TestScheduledHoursOn: the hours trains run on a service day, from its
// calendar; a trip past midnight counts in the next morning's hours, and a
// service not running that weekday adds nothing.
func TestScheduledHoursOn(t *testing.T) {
	feed := railTestFeed()
	feed["trips.txt"] += "RL6,W,night,Sarrià,1,\n"
	feed["stop_times.txt"] += "night,24:40:00,24:40:00,C,1\nnight,24:49:00,24:49:00,A,2\n"
	feed["calendar.txt"] += "W,0,0,0,0,0,1,0,20260101,20271231\n" // Saturdays only
	tt := openRailTestTimetableWith(t, feed)
	ctx := context.Background()
	sat := time.Date(2026, 11, 21, 12, 0, 0, 0, madrid)
	mon := time.Date(2026, 11, 23, 12, 0, 0, 0, madrid)
	hs, err := tt.scheduledHoursOn(ctx, sat)
	if err != nil || fmt.Sprint(hs) != "[8 9 10 24]" {
		t.Errorf("Saturday: %v %v", hs, err)
	}
	if hs, _ := tt.scheduledHoursOn(ctx, mon); fmt.Sprint(hs) != "[8 9 10]" {
		t.Errorf("Monday: %v", hs)
	}
}

// TestNetworkReportExcludesSentinelDelays verifies that sentinel rows with
// delay_mins <= -15 in stop_visits are excluded from getNetworkReport and that
// its totals, averages, and punctuality shares match getOperatorReport.
func TestNetworkReportExcludesSentinelDelays(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "h.db")
	t.Setenv("DB_PATH", dbPath)
	h := openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)

	now := float64(nowMs())
	ts := now - 60000
	insertVisit := func(agency, veh, line, stop string, delay float64) {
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

	// Valid Rodalies visits: -3 (early), 0 (on time), 4 (on time), 6 (late), 20 (severe)
	// => 5 visits, sum=27, avg=5.4, max=20, early=20%, onTime=40%, late=40%, severe=20%.
	for i, d := range []float64{-3, 0, 4, 6, 20} {
		insertVisit("renfe_rodalies", fmt.Sprintf("r%d", i), "R1", "Mataró", d)
	}
	// Sentinel Rodalies visits (boundary -15 and extreme -99): must be excluded.
	insertVisit("renfe_rodalies", "rs1", "R1", "Mataró", -15)
	insertVisit("renfe_rodalies", "rs2", "R1", "Mataró", -99)
	insertVisit("renfe_rodalies", "rs3", "R9", "Ghost", -180)

	// Valid FGC visits: -2 (early), 1 (on time), 10 (late)
	// => 3 visits, sum=9, avg=3.0, max=10, early=33.3%, onTime=33.3%, late=33.3%.
	for i, d := range []float64{-2, 1, 10} {
		insertVisit("fgc", fmt.Sprintf("f%d", i), "S1", "Sarrià", d)
	}
	// Sentinel FGC visits: must be excluded.
	insertVisit("fgc", "fs1", "S1", "Sarrià", -15)
	insertVisit("fgc", "fs2", "S1", "Sarrià", -45)

	netRep, err := h.getNetworkReport(24, nil, nil)
	if err != nil {
		t.Fatalf("getNetworkReport: %v", err)
	}
	opRep, err := h.getOperatorReport(24, nil)
	if err != nil {
		t.Fatalf("getOperatorReport: %v", err)
	}

	opByID := map[string]*Obj{}
	for _, o := range opRep.Get("operators").([]any) {
		obj := o.(*Obj)
		opByID[jsString(obj.Get("id"))] = obj
	}

	for _, o := range netRep.Get("operators").([]any) {
		netOp := o.(*Obj)
		id := jsString(netOp.Get("agencyId"))
		opObj := opByID[id]
		if opObj == nil {
			continue
		}
		st := netOp.Get("agencyStats").(*Obj)
		if st.Get("totalVisits") != opObj.Get("visits") {
			t.Errorf("%s totalVisits=%v, operatorReport visits=%v", id, st.Get("totalVisits"), opObj.Get("visits"))
		}
		if st.Get("avgDelay") != opObj.Get("avgDelay") {
			t.Errorf("%s avgDelay=%v, operatorReport avgDelay=%v", id, st.Get("avgDelay"), opObj.Get("avgDelay"))
		}
		if st.Get("maxDelay") != opObj.Get("maxDelay") {
			t.Errorf("%s maxDelay=%v, operatorReport maxDelay=%v", id, st.Get("maxDelay"), opObj.Get("maxDelay"))
		}
		if st.Get("onTimePct") != opObj.Get("onTimePct") {
			t.Errorf("%s onTimePct=%v, operatorReport onTimePct=%v", id, st.Get("onTimePct"), opObj.Get("onTimePct"))
		}
		if st.Get("earlyPct") != opObj.Get("earlyPct") {
			t.Errorf("%s earlyPct=%v, operatorReport earlyPct=%v", id, st.Get("earlyPct"), opObj.Get("earlyPct"))
		}
		if id == "renfe_rodalies" {
			lines := netOp.Get("rankingMostDelayed").([]any)
			if len(lines) != 1 || field(lines[0], "lineCode") != "R1" {
				t.Errorf("sentinel-only line R9 leaked into rankingMostDelayed: %s", toJSON(lines))
			}
		}
	}
}

func TestHNetworkHandler(t *testing.T) {
	const testAgency = "test_rail_net_handler"
	rtCatalog.Store(testAgency, &rtCatalogOp{
		AgencyID: testAgency,
		Mode:     "rail",
		Lines: []rtRoute{
			{Code: "R1", Color: "#0066CC"},
			{Code: "R2", Color: ""},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(testAgency) })

	queries := 0
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		if op != "getNetworkReport" {
			t.Fatalf("unexpected op %q", op)
		}
		queries++
		return O(
			"hours", field(args, "hours"),
			"generatedAt", float64(nowMs()),
			"operators", []any{
				O(
					"agencyId", testAgency,
					"rankingMostDelayed", []any{
						O("lineCode", "R1", "avgDelay", 4.5),
						O("lineCode", "R2", "avgDelay", 2.0),
						O("lineCode", "R9", "avgDelay", 1.0),
					},
				),
				O(
					"agencyId", "uncataloged_agency",
					"rankingMostDelayed", []any{
						O("lineCode", "U1", "avgDelay", 3.0),
					},
				),
			},
		), nil
	})

	// 1. Cache MISS with rtCatalogOp lineId and color enrichment.
	r1 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/network?hours=24", nil, s.hNetwork)
	if r1.status != http.StatusOK {
		t.Fatalf("MISS status = %d, want 200", r1.status)
	}
	if got := r1.h.Get("X-Cache"); got != "MISS" {
		t.Fatalf("X-Cache = %q, want MISS", got)
	}
	if queries != 1 {
		t.Fatalf("query count = %d, want 1", queries)
	}
	var body1 map[string]any
	if err := json.Unmarshal(r1.body, &body1); err != nil {
		t.Fatalf("unmarshal MISS body: %v", err)
	}
	if body1["success"] != true {
		t.Fatalf("expected success=true, got %v", body1["success"])
	}
	ops, _ := body1["operators"].([]any)
	if len(ops) != 2 {
		t.Fatalf("expected 2 operators, got %d", len(ops))
	}
	op0 := ops[0].(map[string]any)
	ranking := op0["rankingMostDelayed"].([]any)
	l0 := ranking[0].(map[string]any)
	if l0["lineId"] != testAgency+":R1" || l0["color"] != "#0066CC" {
		t.Errorf("R1 enrichment mismatch: %v", l0)
	}
	l1 := ranking[1].(map[string]any)
	if l1["lineId"] != testAgency+":R2" || l1["color"] != nil {
		t.Errorf("R2 empty color should be nil: %v", l1)
	}
	l2 := ranking[2].(map[string]any)
	if l2["lineId"] != testAgency+":R9" || l2["color"] != nil {
		t.Errorf("R9 unknown line color should be nil: %v", l2)
	}
	op1 := ops[1].(map[string]any)
	u0 := op1["rankingMostDelayed"].([]any)[0].(map[string]any)
	if _, hasLineID := u0["lineId"]; hasLineID {
		t.Errorf("uncataloged agency should not have lineId enriched: %v", u0)
	}

	// 2. Cache HIT: does not invoke historyQuery again.
	r2 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/network?hours=24", nil, s.hNetwork)
	if r2.status != http.StatusOK {
		t.Fatalf("HIT status = %d, want 200", r2.status)
	}
	if got := r2.h.Get("X-Cache"); got != "HIT" {
		t.Fatalf("X-Cache = %q, want HIT", got)
	}
	if queries != 1 {
		t.Fatalf("query count after HIT = %d, want 1", queries)
	}

	// 3. Error fallback via sendInternalError returns 500 JSON with success=false and empty operators.
	errSrv := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		return nil, errors.New("network report query failed")
	})
	rErr := runHandlerReq(t, errSrv, http.MethodGet, "/api/analytics/network?hours=48", nil, errSrv.hNetwork)
	if rErr.status != http.StatusInternalServerError {
		t.Fatalf("error status = %d, want 500", rErr.status)
	}
	var errBody map[string]any
	if err := json.Unmarshal(rErr.body, &errBody); err != nil {
		t.Fatalf("unmarshal error body: %v", err)
	}
	if errBody["success"] != false {
		t.Errorf("error body success = %v, want false", errBody["success"])
	}
	if errOps, ok := errBody["operators"].([]any); !ok || len(errOps) != 0 {
		t.Errorf("error body operators = %#v, want empty slice", errBody["operators"])
	}
}

func TestNetworkReportRollupParity(t *testing.T) {
	normalize := func(rep *Obj) string {
		rep.Set("generatedAt", 0.0)
		return string(toJSON(rep))
	}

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

	t.Run("empty window matches raw vs folded", func(t *testing.T) {
		h := newOperatorTestDB(t)
		rawRep, err := h.getNetworkReport(24, nil, nil)
		if err != nil {
			t.Fatalf("raw getNetworkReport: %v", err)
		}
		want := normalize(rawRep)

		// Seed an older out-of-window visit and fold so both progress cursors > 0.
		oldTs := float64(nowMs()) - 48*3600000
		insertVisit(t, h, "renfe_rodalies", "v_old", "R1", "Sants", 5, oldTs)
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}

		foldedRep, err := h.getNetworkReport(24, nil, nil)
		if err != nil {
			t.Fatalf("folded getNetworkReport: %v", err)
		}
		if got := normalize(foldedRep); got != want {
			t.Fatalf("empty folded mismatch:\ngot:  %s\nwant: %s", got, want)
		}
	})

	t.Run("folded full hours, partial cutoff hour, unfolded tail, sentinels, and station hourly cells", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		hours := 72.0
		cutoff := now - hours*3600000
		_, hourEnd := railHourCutoff(cutoff)

		// 1. Pre-cutoff rows (must be excluded even after folding).
		insertVisit(t, h, "renfe_rodalies", "v_pre1", "R1", "Mataró", 40, cutoff-60000)
		insertVisit(t, h, "renfe_rodalies", "v_pre2", "R1", "Mataró", 30, cutoff-3600000)
		insertVisit(t, h, "fgc", "f_pre1", "S1", "Sarrià", 25, cutoff-120000)

		// 2. Partial cutoff hour rows: [cutoff, hourEnd).
		partialTs := cutoff + 5000
		if partialTs >= hourEnd {
			partialTs = cutoff + (hourEnd-cutoff)/2
		}
		insertVisit(t, h, "renfe_rodalies", "v_ph1", "R1", "Mataró", -2, partialTs)
		insertVisit(t, h, "renfe_rodalies", "v_ph2", "R1", "Mataró", 18, partialTs+1000)
		insertVisit(t, h, "renfe_rodalies", "v_ph3", "R2", "Clot", 8, partialTs+2000)
		insertVisit(t, h, "fgc", "f_ph1", "S1", "Sarrià", -4, partialTs+500)

		// 3. Folded full Madrid hours across multiple hours of the day.
		fullTs := hourEnd + 30*60000
		insertVisit(t, h, "renfe_rodalies", "v_fh1", "R1", "Mataró", 0, fullTs)
		insertVisit(t, h, "renfe_rodalies", "v_fh2", "R1", "Mataró", 22, fullTs+1000)
		insertVisit(t, h, "renfe_rodalies", "v_fh3", "R1", "Mataró", 5, fullTs+3600000)
		insertVisit(t, h, "renfe_rodalies", "v_fh4", "R2", "Clot", 35, fullTs+3600000)
		insertVisit(t, h, "renfe_rodalies", "v_fh5", "R2", "Clot", 70, fullTs+7200000)
		insertVisit(t, h, "renfe_rodalies", "v_fh6", "R3", "Vic", 45, fullTs+7201000) // < 3 visits: excluded from allStopDelays
		// Negative-only station/line to ensure maxDelay is not clobbered by 0.
		insertVisit(t, h, "fgc", "f_neg1", "L6", "Gràcia", -3, fullTs+1000)
		insertVisit(t, h, "fgc", "f_neg2", "L6", "Gràcia", -2, fullTs+2000)
		insertVisit(t, h, "fgc", "f_neg3", "L6", "Gràcia", -5, fullTs+3600000)
		insertVisit(t, h, "fgc", "f_s1_1", "S1", "Sarrià", 10, fullTs+4000)
		insertVisit(t, h, "fgc", "f_s1_2", "S1", "Sarrià", 20, fullTs+5000)

		// 4. Sentinel delays and non-rail agency (must be excluded).
		insertVisit(t, h, "renfe_rodalies", "v_sent1", "R1", "Mataró", -15, fullTs+6000)
		insertVisit(t, h, "renfe_rodalies", "v_sent2", "R9", "Ghost", -99, fullTs+7000)
		insertVisit(t, h, "mataro", "m1", "L1", "Rambla", 20, fullTs+8000)

		// Baseline before folding (last_id == 0).
		rawBefore, err := h.getNetworkReport(hours, nil, nil)
		if err != nil {
			t.Fatalf("raw getNetworkReport: %v", err)
		}
		wantBefore := normalize(rawBefore)

		// Fold all rows and verify exact JSON parity (including allStopDelays[].hourly).
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		foldedRep, err := h.getNetworkReport(hours, nil, nil)
		if err != nil {
			t.Fatalf("folded getNetworkReport: %v", err)
		}
		if got := normalize(foldedRep); got != wantBefore {
			t.Fatalf("folded report mismatch:\ngot:  %s\nwant: %s", got, wantBefore)
		}

		// Verify allStopDelays[].hourly actually has populated multi-hour cells.
		var checkedHourly bool
		for _, o := range foldedRep.Arr("operators") {
			if field(o, "agencyId") == "renfe_rodalies" {
				for _, s := range o.(*Obj).Arr("allStopDelays") {
					if field(s, "stopName") == "Mataró" {
						busy := 0
						for _, c := range s.(*Obj).Arr("hourly") {
							if jsNumber(field(c, "sampleCount")) > 0 {
								busy++
							}
						}
						if busy < 2 {
							t.Fatalf("expected Mataró hourly cells across >=2 hours, got %d", busy)
						}
						checkedHourly = true
					}
				}
			}
		}
		if !checkedHourly {
			t.Fatal("Mataró stop not found in allStopDelays")
		}

		// Add unfolded tail rows (id > last_id) and compare folded+tail vs raw.
		tailTs := now - 5*60000
		insertVisit(t, h, "renfe_rodalies", "v_tail1", "R1", "Mataró", 16, tailTs)
		insertVisit(t, h, "renfe_rodalies", "v_tail2", "R4", "Terrassa", 22, tailTs+1000)
		insertVisit(t, h, "fgc", "f_tail1", "L6", "Gràcia", -1, tailTs+2000)
		insertVisit(t, h, "renfe_rodalies", "v_tail_sent", "R1", "Mataró", -45, tailTs+3000)

		foldedWithTail, err := h.getNetworkReport(hours, nil, nil)
		if err != nil {
			t.Fatalf("folded+tail getNetworkReport: %v", err)
		}
		gotWithTail := normalize(foldedWithTail)

		// Also test diverged positive cursors: advance rail_rollup_progress without
		// advancing rail_station_hourly_progress (simulating partial progress).
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("second aggregateRailHistory: %v", err)
		}
		// Insert one more visit after both cursors, then manually set rail_rollup_progress ahead.
		insertVisit(t, h, "renfe_rodalies", "v_div1", "R1", "Mataró", 9, now-60000)
		maxID, err := h.stopVisitsMaxID()
		if err != nil {
			t.Fatalf("stopVisitsMaxID: %v", err)
		}
		in, on := railHistoryAgencies()
		if err := h.foldRailChunk(in, railBucketsSQL(on), maxID-1, maxID, false); err != nil {
			t.Fatalf("foldRailChunk(false): %v", err)
		}
		divergedRep, err := h.getNetworkReport(hours, nil, nil)
		if err != nil {
			t.Fatalf("diverged getNetworkReport: %v", err)
		}
		gotDiverged := normalize(divergedRep)

		// Clear both progress tables to force raw fallback and verify parity.
		h.writeMu.Lock()
		_, err1 := h.run("DELETE FROM rail_rollup_progress")
		_, err2 := h.run("DELETE FROM rail_station_hourly_progress")
		h.writeMu.Unlock()
		if err1 != nil || err2 != nil {
			t.Fatalf("clear progress: %v %v", err1, err2)
		}
		rawDiverged, err := h.getNetworkReport(hours, nil, nil)
		if err != nil {
			t.Fatalf("raw diverged getNetworkReport: %v", err)
		}
		if wantDiverged := normalize(rawDiverged); gotDiverged != wantDiverged {
			t.Fatalf("diverged cursors report mismatch:\ngot:  %s\nwant: %s", gotDiverged, wantDiverged)
		}

		// Delete the diverged row and verify foldedWithTail parity against raw.
		h.writeMu.Lock()
		_, err = h.run("DELETE FROM stop_visits WHERE vehicle_id = 'v_div1'")
		h.writeMu.Unlock()
		if err != nil {
			t.Fatalf("delete v_div1: %v", err)
		}
		rawWithTail, err := h.getNetworkReport(hours, nil, nil)
		if err != nil {
			t.Fatalf("raw+tail getNetworkReport: %v", err)
		}
		if wantWithTail := normalize(rawWithTail); gotWithTail != wantWithTail {
			t.Fatalf("folded+tail report mismatch:\ngot:  %s\nwant: %s", gotWithTail, wantWithTail)
		}
	})

	t.Run("upgrade fallback when rail_station_hourly_progress is zero, then backfill", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		for i, d := range []float64{-2, 0, 5, 12, 25} {
			insertVisit(t, h, "renfe_rodalies", fmt.Sprintf("u%d", i), "R1", "Mataró", d, now-float64(i+2)*3600000)
		}
		rawRep, err := h.getNetworkReport(24, nil, nil)
		if err != nil {
			t.Fatalf("raw getNetworkReport: %v", err)
		}
		want := normalize(rawRep)

		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		// Simulate an existing DB upgraded before first backfill:
		// rail_rollup_progress.last_id > 0, rail_station_hourly_progress.last_id == 0.
		h.writeMu.Lock()
		_, err1 := h.run("DELETE FROM rail_station_hourly_progress")
		_, err2 := h.run("DELETE FROM rail_hourly_station_stats")
		h.writeMu.Unlock()
		if err1 != nil || err2 != nil {
			t.Fatalf("simulate upgrade state: %v %v", err1, err2)
		}

		var usedStationRollup bool
		h.onQuery = func(q string) {
			if strings.Contains(q, "FROM rail_hourly_station_stats") {
				usedStationRollup = true
			}
		}
		fallbackRep, err := h.getNetworkReport(24, nil, nil)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("upgrade fallback getNetworkReport: %v", err)
		}
		if usedStationRollup {
			t.Fatal("expected raw fallback when rail_station_hourly_progress.last_id == 0")
		}
		if got := normalize(fallbackRep); got != want {
			t.Fatalf("upgrade fallback mismatch:\ngot:  %s\nwant: %s", got, want)
		}

		// First hourly fold after upgrade must backfill rail_hourly_station_stats.
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("backfill aggregateRailHistory: %v", err)
		}
		lastID, _ := h.railRollupLastID()
		stationLastID, _ := h.railStationHourlyLastID()
		if lastID <= 0 || stationLastID != lastID {
			t.Fatalf("progress mismatch after backfill: rail=%v station=%v", lastID, stationLastID)
		}
		h.onQuery = func(q string) {
			if strings.Contains(q, "FROM rail_hourly_station_stats") {
				usedStationRollup = true
			}
		}
		backfilledRep, err := h.getNetworkReport(24, nil, nil)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("backfilled getNetworkReport: %v", err)
		}
		if !usedStationRollup {
			t.Fatal("expected rail_hourly_station_stats to be queried after backfill")
		}
		if got := normalize(backfilledRep); got != want {
			t.Fatalf("backfilled report mismatch:\ngot:  %s\nwant: %s", got, want)
		}
	})

	t.Run("DST repeated 02:00 hour boundary excludes pre-cutoff visits", func(t *testing.T) {
		h := newOperatorTestDB(t)
		first0230 := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC) // 02:30 CEST
		add := func(veh string, delay float64, ts time.Time) {
			insertVisit(t, h, "renfe_rodalies", veh, "R1", "Sants", delay, float64(ts.UnixMilli()))
		}
		// Before cutoff (02:10 CEST) — same date_hour "2026-10-25 02:00", must NOT be counted.
		add("v_before", 99, time.Date(2026, 10, 25, 0, 10, 0, 0, time.UTC))
		// After cutoff in first pass (02:45 CEST) — must be counted once.
		add("v_pass1", 4, time.Date(2026, 10, 25, 0, 45, 0, 0, time.UTC))
		// After cutoff in second pass (02:15 CET) — must be counted once.
		add("v_pass2", 10, time.Date(2026, 10, 25, 1, 15, 0, 0, time.UTC))
		// After repeated hour (03:15 CET) — folded in both rollup tables, must be counted once.
		add("v_after", 20, time.Date(2026, 10, 25, 2, 15, 0, 0, time.UTC))

		hours := (float64(nowMs()) - float64(first0230.UnixMilli())) / 3600000.0
		rawRep, err := h.getNetworkReport(hours, nil, nil)
		if err != nil {
			t.Fatalf("raw dst getNetworkReport: %v", err)
		}
		want := normalize(rawRep)

		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		foldedRep, err := h.getNetworkReport(hours, nil, nil)
		if err != nil {
			t.Fatalf("folded dst getNetworkReport: %v", err)
		}
		if got := normalize(foldedRep); got != want {
			t.Fatalf("DST folded report mismatch:\ngot:  %s\nwant: %s", got, want)
		}
		for _, o := range foldedRep.Arr("operators") {
			if field(o, "agencyId") == "renfe_rodalies" {
				st := o.(*Obj).Get("agencyStats").(*Obj)
				if st.Get("totalVisits") != 3.0 {
					t.Fatalf("DST totalVisits = %v, want 3", st.Get("totalVisits"))
				}
				stops := o.(*Obj).Arr("allStopDelays")
				if len(stops) != 1 || field(stops[0], "visitCount") != 3.0 {
					t.Fatalf("DST allStopDelays = %s, want 1 stop with 3 visits", toJSON(stops))
				}
			}
		}
	})

	t.Run("pruneOldRecords prunes rail_hourly_station_stats older than 8 days", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		// 9 days ago: should be pruned from rail_hourly_station_stats, kept in rail_hourly_stats.
		insertVisit(t, h, "renfe_rodalies", "v_old", "R1", "Mataró", 5, now-9*86400*1000)
		// 6 days ago: within 8-day retention, must be preserved.
		insertVisit(t, h, "renfe_rodalies", "v_recent", "R1", "Mataró", 8, now-6*86400*1000)

		h.pruneOldRecords()

		stationRows, err := h.all("SELECT date_hour, visits FROM rail_hourly_station_stats ORDER BY date_hour")
		if err != nil {
			t.Fatalf("query rail_hourly_station_stats: %v", err)
		}
		if len(stationRows) != 1 {
			t.Fatalf("expected 1 retained rail_hourly_station_stats row, got %d (%s)", len(stationRows), toJSON(stationRows))
		}
		hourlyRows, err := h.all("SELECT date_hour, visits FROM rail_hourly_stats ORDER BY date_hour")
		if err != nil {
			t.Fatalf("query rail_hourly_stats: %v", err)
		}
		if len(hourlyRows) != 2 {
			t.Fatalf("expected 2 long-term rail_hourly_stats rows, got %d (%s)", len(hourlyRows), toJSON(hourlyRows))
		}
	})
}

func TestNetworkReportQueryRegression(t *testing.T) {
	t.Run("unfolded scans stop_visits without madrid_hour or temp B-tree", func(t *testing.T) {
		h := newOperatorTestDB(t)
		seedOperatorReportFixture(t, h, 200)

		var allQueries, stopVisitsQueries []string
		h.onQuery = func(q string) {
			allQueries = append(allQueries, q)
			if strings.Contains(q, "FROM stop_visits") {
				stopVisitsQueries = append(stopVisitsQueries, q)
			}
		}
		rep, err := h.getNetworkReport(168, nil, nil)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("getNetworkReport: %v", err)
		}
		if rep == nil {
			t.Fatal("nil report")
		}
		for _, q := range allQueries {
			if strings.Contains(q, "madrid_hour") {
				t.Fatalf("unfolded getNetworkReport called madrid_hour UDF: %s", q)
			}
		}
		if len(stopVisitsQueries) != 1 {
			t.Fatalf("unfolded stop_visits queries = %d, want 1", len(stopVisitsQueries))
		}
		cutoff := float64(nowMs()) - 168*3600000
		var opArgs []any
		for _, op := range reportOperators {
			opArgs = append(opArgs, op.ID)
		}
		for i, q := range stopVisitsQueries {
			planRows, err := h.all("EXPLAIN QUERY PLAN "+q, append(append([]any{}, opArgs...), cutoff)...)
			if err != nil {
				t.Fatalf("EXPLAIN QUERY PLAN [%d]: %v", i, err)
			}
			for _, pr := range planRows {
				detail := jsString(pr.Get("detail"))
				if strings.Contains(strings.ToUpper(detail), "TEMP B-TREE") {
					t.Errorf("unfolded query [%d] built a temporary B-tree: %s", i, detail)
				}
			}
		}
	})

	t.Run("folded reads rail rollups and shares bounded boundary and tail scans", func(t *testing.T) {
		h := newOperatorTestDB(t)
		seedOperatorReportFixture(t, h, 200)
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		// Add one unfolded tail visit so both boundary and tail queries execute.
		now := float64(nowMs())
		h.recordStopVisit(O("vehicleId", "tail_v", "lineCode", "R1", "stopName", "Estacio_00",
			"delayMins", 6.0, "firstTs", now-1000, "lastTs", now-1000, "agencyId", "renfe_rodalies", "mode", "rail"))

		var allQueries, hourlyQueries, stationQueries, stopVisitsQueries []string
		h.onQuery = func(q string) {
			allQueries = append(allQueries, q)
			switch {
			case strings.Contains(q, "FROM rail_hourly_stats"):
				hourlyQueries = append(hourlyQueries, q)
			case strings.Contains(q, "FROM rail_hourly_station_stats"):
				stationQueries = append(stationQueries, q)
			case strings.Contains(q, "FROM stop_visits"):
				stopVisitsQueries = append(stopVisitsQueries, q)
			}
		}
		rep, err := h.getNetworkReport(168, nil, nil)
		h.onQuery = nil
		if err != nil {
			t.Fatalf("getNetworkReport: %v", err)
		}
		if rep == nil {
			t.Fatal("nil report")
		}
		for _, q := range allQueries {
			if strings.Contains(q, "madrid_hour") {
				t.Fatalf("folded getNetworkReport called madrid_hour UDF: %s", q)
			}
		}
		if len(hourlyQueries) != 1 {
			t.Errorf("rail_hourly_stats queries = %d, want 1", len(hourlyQueries))
		}
		if len(stationQueries) != 1 {
			t.Errorf("rail_hourly_station_stats queries = %d, want 1", len(stationQueries))
		}
		cutoff := now - 168*3600000
		_, hourEnd := railHourCutoff(cutoff)
		lastID, _ := h.railRollupLastID()
		var opArgs []any
		for _, op := range reportOperators {
			opArgs = append(opArgs, op.ID)
		}
		boundaryCount, tailCount := 0, 0
		for _, q := range stopVisitsQueries {
			if strings.Contains(q, "MAX(id)") {
				continue
			}
			var planRows []*Obj
			if strings.Contains(q, "last_ts < ?") {
				boundaryCount++
				args := append(append([]any{}, opArgs...), cutoff, hourEnd, lastID)
				planRows, err = h.all("EXPLAIN QUERY PLAN "+q, args...)
			} else if strings.Contains(q, "id > ?") {
				tailCount++
				args := append([]any{lastID}, opArgs...)
				args = append(args, cutoff)
				planRows, err = h.all("EXPLAIN QUERY PLAN "+q, args...)
			} else {
				t.Fatalf("unbounded stop_visits query in folded mode: %s", q)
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
		// Shared boundary and tail passes: 1 boundary + 1 tail across all rail operators.
		if boundaryCount != 1 || tailCount != 1 {
			t.Errorf("shared scan counts = (boundary:%d, tail:%d), want (1, 1)",
				boundaryCount, tailCount)
		}
	})
}

func TestGetNetworkReportWALSnapshotIsolation(t *testing.T) {
	seedSplitSnapshotFixture := func(t *testing.T, h *HistoryDB, hours float64) (visitHour int) {
		t.Helper()
		now := float64(nowMs())
		cutoff := now - hours*3600000
		_, dayEnd := railDayCutoff(cutoff)
		// Place all visits in one full folded Madrid hour strictly after cutoffHour
		// so every row belongs to rail_hourly_stats and rail_hourly_station_stats once folded.
		tsBase := dayEnd + 3600000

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

		// Initial 3 visits -> folded into rail_hourly_stats and rail_hourly_station_stats.
		insertVisit("v1", "R1", "Sants", 2, tsBase+1000)
		insertVisit("v2", "R1", "Sants", 4, tsBase+2000)
		insertVisit("v3", "R1", "Sants", 6, tsBase+3000)
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("initial aggregateRailHistory: %v", err)
		}

		// 4 unfolded tail visits (id > lastID) -> total true visits = 7 (2 on-time = 28.6%).
		insertVisit("v4", "R1", "Sants", 8, tsBase+4000)
		insertVisit("v5", "R1", "Sants", 10, tsBase+5000)
		insertVisit("v6", "R1", "Sants", 12, tsBase+6000)
		insertVisit("v7", "R1", "Sants", 14, tsBase+7000)
		return madridTime(int64(tsBase + 1000)).Hour()
	}

	assertConsistent7Visits := func(t *testing.T, rep *Obj, visitHour int) {
		t.Helper()
		var renfe *Obj
		for _, o := range rep.Arr("operators") {
			if field(o, "agencyId") == "renfe_rodalies" {
				renfe = o.(*Obj)
				break
			}
		}
		if renfe == nil {
			t.Fatalf("operator %q not found in network report", "renfe_rodalies")
		}

		stats := renfe.Get("agencyStats").(*Obj)
		if stats.Get("totalVisits") != 7.0 {
			t.Errorf("agencyStats.totalVisits = %v, want 7", stats.Get("totalVisits"))
		}
		if stats.Get("onTimePct") != 28.6 {
			t.Errorf("agencyStats.onTimePct = %v, want 28.6", stats.Get("onTimePct"))
		}

		lines := renfe.Arr("rankingMostDelayed")
		if len(lines) != 1 || lines[0].(*Obj).Get("visitCount") != 7.0 {
			t.Errorf("rankingMostDelayed = %s, want single R1 row with 7 visits", toJSON(lines))
		}

		stops := renfe.Arr("allStopDelays")
		if len(stops) != 1 || stops[0].(*Obj).Get("visitCount") != 7.0 {
			t.Errorf("allStopDelays = %s, want single Sants row with 7 visits", toJSON(stops))
		}

		hourly := renfe.Arr("hourlyDelays")
		var hourlyTotal float64
		for _, item := range hourly {
			hourlyTotal += jsNumber(item.(*Obj).Get("visitCount"))
		}
		if hourlyTotal != 7.0 {
			t.Errorf("sum(hourlyDelays.visitCount) = %v, want 7", hourlyTotal)
		}
		if visitHour >= 0 && visitHour < len(hourly) {
			if got := hourly[visitHour].(*Obj).Get("visitCount"); got != 7.0 {
				t.Errorf("hourlyDelays[%d].visitCount = %v, want 7", visitHour, got)
			}
		}
	}

	cases := []struct {
		name        string
		querySubstr string
	}{
		{
			name:        "concurrent aggregateRailHistory before rail_hourly_stats",
			querySubstr: "FROM rail_hourly_stats",
		},
		{
			name:        "concurrent aggregateRailHistory before rail_hourly_station_stats",
			querySubstr: "FROM rail_hourly_station_stats",
		},
		{
			name:        "concurrent aggregateRailHistory before rail_station_hourly_progress",
			querySubstr: "FROM rail_station_hourly_progress",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newOperatorTestDB(t)
			const hours = 72.0
			visitHour := seedSplitSnapshotFixture(t, h, hours)

			var triggered atomic.Bool
			var aggErr error
			h.queryHook = func(q string) {
				if strings.Contains(q, tc.querySubstr) && triggered.CompareAndSwap(false, true) {
					_, aggErr = h.aggregateRailHistory()
				}
			}
			defer func() { h.queryHook = nil }()

			rep, err := h.getNetworkReport(hours, nil, nil)
			if err != nil {
				t.Fatalf("getNetworkReport: %v", err)
			}
			if !triggered.Load() {
				t.Fatalf("queryHook did not fire before %s", tc.querySubstr)
			}
			if aggErr != nil {
				t.Fatalf("concurrent aggregateRailHistory failed: %v", aggErr)
			}

			assertConsistent7Visits(t, rep, visitHour)

			// Subsequent read after the snapshot closes must still report 7 visits
			// (now read entirely from the updated rollup tables).
			h.queryHook = nil
			after, err := h.getNetworkReport(hours, nil, nil)
			if err != nil {
				t.Fatalf("follow-up getNetworkReport: %v", err)
			}
			assertConsistent7Visits(t, after, visitHour)
		})
	}
}

func seedNetworkReportBenchmarkFixture(tb testing.TB, h *HistoryDB, visitsPerOp int) {
	tb.Helper()
	now := float64(nowMs())
	windowMs := 168.0 * 3600000.0
	step := windowMs / float64(visitsPerOp)

	renfeLines := []string{"R1", "R2", "R2N", "R2S", "R3", "R4", "R7", "R8"}
	fgcLines := []string{"S1", "S2", "L6", "L7", "L8", "S3", "S4", "R5"}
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
				lineIdx := i % len(spec.lines)
				line := spec.lines[lineIdx]
				stop := fmt.Sprintf("%s_Est_%02d", line, (i/len(spec.lines))%10)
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
		tb.Fatalf("seedNetworkReportBenchmarkFixture: %v", err)
	}
}

func BenchmarkGetNetworkReport(b *testing.B) {
	h := newOperatorTestDB(b)
	seedNetworkReportBenchmarkFixture(b, h, 50000)

	b.Run("raw_168h", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rep, err := h.getNetworkReport(168, nil, nil)
			if err != nil {
				b.Fatalf("getNetworkReport: %v", err)
			}
			if rep == nil {
				b.Fatal("nil report")
			}
		}
	})

	if _, err := h.aggregateRailHistory(); err != nil {
		b.Fatalf("aggregateRailHistory: %v", err)
	}

	b.Run("folded_168h", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rep, err := h.getNetworkReport(168, nil, nil)
			if err != nil {
				b.Fatalf("getNetworkReport: %v", err)
			}
			if rep == nil {
				b.Fatal("nil report")
			}
		}
	})

	b.Run("folded_24h", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rep, err := h.getNetworkReport(24, nil, nil)
			if err != nil {
				b.Fatalf("getNetworkReport: %v", err)
			}
			if rep == nil {
				b.Fatal("nil report")
			}
		}
	})
}

func seedNetworkVisit(t *testing.T, h *HistoryDB, agency, line, stop string, delay, ts float64) {
	t.Helper()
	if _, err := h.run(`INSERT INTO stop_visits (vehicle_id, line_code, agency_id, stop_name, first_ts, last_ts, delay_mins, sample_count)
		VALUES ('train-1', ?, ?, ?, ?, ?, ?, 1)`, line, agency, stop, ts, ts, delay); err != nil {
		t.Fatalf("insert visit: %v", err)
	}
}

func TestAddNetworkVisits(t *testing.T) {
	newAggs := func() (map[string]*netOpAgg, map[string]float64) {
		return map[string]*netOpAgg{
				"renfe_rodalies": {
					lines: map[string]*netAgg{},
					stops: map[netStopKey]*netStopAgg{},
				},
			}, map[string]float64{
				"renfe_rodalies": 5,
			}
	}

	// read stores rows (agency, line, stop, delay, last_ts) and counts them.
	read := func(t *testing.T, opAggs map[string]*netOpAgg, opOnTime map[string]float64, lines, stops bool, rows [][]any) {
		t.Helper()
		h := newOperatorTestDB(t)
		for _, row := range rows {
			seedNetworkVisit(t, h, row[0].(string), row[1].(string), row[2].(string), row[3].(float64), row[4].(float64))
		}
		r, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader: %v", err)
		}
		defer r.close()
		if err := r.addNetworkVisits(visitScan{rowScope: rowScope{until: endOfTime}}, opAggs, opOnTime, lines, stops); err != nil {
			t.Fatalf("addNetworkVisits: %v", err)
		}
	}

	// 2026-07-15 08:30:00 Europe/Madrid (CEST = UTC+2 -> 06:30 UTC).
	ts08 := float64(time.Date(2026, 7, 15, 6, 30, 0, 0, time.UTC).UnixMilli())
	// 2026-07-15 19:15:00 Europe/Madrid (CEST = UTC+2 -> 17:15 UTC).
	ts19 := float64(time.Date(2026, 7, 15, 17, 15, 0, 0, time.UTC).UnixMilli())

	t.Run("combined mode updates lines, hours, stops and skips unknown agency", func(t *testing.T) {
		opAggs, opOnTime := newAggs()
		read(t, opAggs, opOnTime, true, true, [][]any{
			{"unknown_op", "R1", "Mataró", 20.0, ts08},       // unknown agency -> skipped
			{"renfe_rodalies", "R1", "Mataró", -2.0, ts08},   // early
			{"renfe_rodalies", "R1", "Mataró", 5.0, ts08},    // on-time (boundary)
			{"renfe_rodalies", "R1", "Mataró", 10.0, ts19},   // late, not severe
			{"renfe_rodalies", "R1", "Vilassar", 20.0, ts19}, // late + severe
		})

		oa := opAggs["renfe_rodalies"]
		if oa.total.visits != 4 || oa.total.early != 1 || oa.total.onTime != 1 || oa.total.late != 2 || oa.total.severe != 1 {
			t.Fatalf("total agg = %+v, want visits=4 early=1 onTime=1 late=2 severe=1", oa.total)
		}
		if oa.total.delaySum != 33 || !oa.total.hasMax || oa.total.maxDelay != 20 {
			t.Fatalf("total delay/max = %+v, want sum=33 max=20", oa.total)
		}
		if la := oa.lines["R1"]; la == nil || la.visits != 4 {
			t.Fatalf("line R1 agg = %+v, want visits=4", la)
		}
		if oa.hours[8] == nil || oa.hours[8].visits != 2 || oa.hours[19] == nil || oa.hours[19].visits != 2 {
			t.Fatalf("hours[8]=%+v hours[19]=%+v, want 2 visits each", oa.hours[8], oa.hours[19])
		}
		mataro := oa.stops[netStopKey{"R1", "Mataró"}]
		if mataro == nil || mataro.agg.visits != 3 || mataro.agg.severe != 0 || mataro.byHour[8].visits != 2 || mataro.byHour[19].visits != 1 {
			t.Fatalf("Mataró stop agg = %+v", mataro)
		}
		vilassar := oa.stops[netStopKey{"R1", "Vilassar"}]
		if vilassar == nil || vilassar.agg.visits != 1 || vilassar.agg.severe != 1 || vilassar.byHour[19].visits != 1 {
			t.Fatalf("Vilassar stop agg = %+v", vilassar)
		}
	})

	t.Run("lines-only mode leaves stops empty", func(t *testing.T) {
		opAggs, opOnTime := newAggs()
		read(t, opAggs, opOnTime, true, false, [][]any{
			{"unknown_op", "R1", "Mataró", 12.0, ts08},
			{"renfe_rodalies", "R2", "Mataró", 18.0, ts08},
		})

		oa := opAggs["renfe_rodalies"]
		if oa.total.visits != 1 || oa.total.late != 1 || oa.total.severe != 1 || oa.total.maxDelay != 18 {
			t.Fatalf("total agg = %+v, want visits=1 late=1 severe=1 max=18", oa.total)
		}
		if la := oa.lines["R2"]; la == nil || la.visits != 1 {
			t.Fatalf("line R2 agg = %+v, want visits=1", la)
		}
		if oa.hours[8] == nil || oa.hours[8].visits != 1 {
			t.Fatalf("hours[8] = %+v, want visits=1", oa.hours[8])
		}
		if len(oa.stops) != 0 {
			t.Fatalf("stops = %+v, want empty in lines-only mode", oa.stops)
		}
	})

	t.Run("stops-only mode updates stops and leaves lines and totals empty", func(t *testing.T) {
		opAggs, opOnTime := newAggs()
		read(t, opAggs, opOnTime, false, true, [][]any{
			{"unknown_op", "R1", "Mataró", 16.0, ts19},
			{"renfe_rodalies", "R1", "Mataró", 16.0, ts19},
		})

		oa := opAggs["renfe_rodalies"]
		if oa.total.visits != 0 || len(oa.lines) != 0 || oa.hours[19] != nil {
			t.Fatalf("expected total/lines/hours untouched in stops-only mode, got total=%+v lines=%d hours[19]=%+v", oa.total, len(oa.lines), oa.hours[19])
		}
		sa := oa.stops[netStopKey{"R1", "Mataró"}]
		if sa == nil || sa.agg.visits != 1 || sa.agg.severe != 1 || sa.agg.maxDelay != 16 || sa.byHour[19] == nil || sa.byHour[19].visits != 1 {
			t.Fatalf("stop agg = %+v, want visits=1 severe=1 max=16 hour[19]=1", sa)
		}
	})
}

func TestNetworkReportStopRankingTieBreakersAndCap(t *testing.T) {
	t.Run("tie-breakers order by maxDelay desc, line asc, stop asc", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		ts := now - 2*3600000

		seedStop := func(line, stop string, delays []float64) {
			if err := h.withTx(func() error {
				for i, d := range delays {
					if _, err := h.run(`
						INSERT INTO stop_visits
						  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
						VALUES (?, ?, '', ?, ?, ?, ?, 1, 'renfe_rodalies', 'rail')`,
						fmt.Sprintf("v_%s_%s_%d", line, stop, i), line, stop, ts+float64(i*1000), ts+float64(i*1000), d); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatalf("seedStop %s/%s: %v", line, stop, err)
			}
		}

		// All four stops share avgDelay == 10.0 across 3 visits (>= railNetworkMinVisits).
		// Expected order:
		// 1. (R2, Zeta)  -> maxDelay 20 (highest maxDelay)
		// 2. (R1, Alpha) -> maxDelay 15, line R1 < R2, stop Alpha < Beta
		// 3. (R1, Beta)  -> maxDelay 15, line R1 < R2, stop Beta
		// 4. (R2, Alpha) -> maxDelay 15, line R2
		seedStop("R2", "Alpha", []float64{5, 10, 15})
		seedStop("R1", "Beta", []float64{5, 10, 15})
		seedStop("R2", "Zeta", []float64{0, 10, 20})
		seedStop("R1", "Alpha", []float64{5, 10, 15})

		rep, err := h.getNetworkReport(24, nil, nil)
		if err != nil {
			t.Fatalf("getNetworkReport: %v", err)
		}
		var stops []any
		for _, o := range rep.Arr("operators") {
			if field(o, "agencyId") == "renfe_rodalies" {
				stops = o.(*Obj).Arr("allStopDelays")
			}
		}
		want := [][2]string{
			{"R2", "Zeta"},
			{"R1", "Alpha"},
			{"R1", "Beta"},
			{"R2", "Alpha"},
		}
		if len(stops) != len(want) {
			t.Fatalf("allStopDelays len = %d, want %d (%s)", len(stops), len(want), toJSON(stops))
		}
		for i, w := range want {
			gotLine := stops[i].(*Obj).Str("lineCode")
			gotStop := stops[i].(*Obj).Str("stopName")
			if gotLine != w[0] || gotStop != w[1] {
				t.Errorf("allStopDelays[%d] = (%s, %s), want (%s, %s)", i, gotLine, gotStop, w[0], w[1])
			}
		}
	})

	t.Run("truncates allStopDelays to railNetworkStops", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		ts := now - 2*3600000
		const totalStops = railNetworkStops + 5

		if err := h.withTx(func() error {
			for s := 0; s < totalStops; s++ {
				stopName := fmt.Sprintf("Stop_%03d", s)
				delay := float64(s + 1)
				for k := 0; k < railNetworkMinVisits; k++ {
					if _, err := h.run(`
						INSERT INTO stop_visits
						  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
						VALUES (?, 'R1', '', ?, ?, ?, ?, 1, 'renfe_rodalies', 'rail')`,
						fmt.Sprintf("cap_%03d_%d", s, k), stopName, ts+float64(s*10+k), ts+float64(s*10+k), delay); err != nil {
						return err
					}
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("seed cap stops: %v", err)
		}

		rep, err := h.getNetworkReport(24, nil, nil)
		if err != nil {
			t.Fatalf("getNetworkReport: %v", err)
		}
		var stops []any
		for _, o := range rep.Arr("operators") {
			if field(o, "agencyId") == "renfe_rodalies" {
				stops = o.(*Obj).Arr("allStopDelays")
			}
		}
		if len(stops) != railNetworkStops {
			t.Fatalf("allStopDelays len = %d, want %d", len(stops), railNetworkStops)
		}
		first := stops[0].(*Obj).Str("stopName")
		last := stops[len(stops)-1].(*Obj).Str("stopName")
		wantFirst := fmt.Sprintf("Stop_%03d", totalStops-1)
		wantLast := fmt.Sprintf("Stop_%03d", totalStops-railNetworkStops)
		if first != wantFirst || last != wantLast {
			t.Errorf("capped bounds = (%s .. %s), want (%s .. %s)", first, last, wantFirst, wantLast)
		}
	})
}
