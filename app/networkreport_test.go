package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// TestNetworkReport: the train blocks in the bus report's shapes, with the
// rail rules (on time up to 5 min, severe beyond 15), stations below the
// minimum left out, and the per-hour heatmap cells.
func TestNetworkReport(t *testing.T) {
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "h.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("init")
	}
	defer h.close()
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
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "h.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("init")
	}
	defer h.close()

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
