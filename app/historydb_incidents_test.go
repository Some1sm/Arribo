package main

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func ensureIncidentTestSchedules(tb testing.TB) {
	tb.Helper()
	data := filepath.Join("..", "src", "data")
	if err := loadSchedules(filepath.Join(data, "mataro_schedules.seasons.json"), filepath.Join(data, "mataro_schedules.json")); err != nil {
		tb.Fatalf("loadSchedules: %v", err)
	}
}

func TestAnomalyIndexParity(t *testing.T) {
	relinks := []*Obj{
		O("vehicleId", "2675", "lineCode", "L1", "staleFromTs", 1000.0, "staleToTs", 2000.0, "id", 1.0),
		// Overlapping interval on same vehicle/line (earlier origIdx starts later)
		O("vehicleId", "2675", "lineCode", "L1", "staleFromTs", 1500.0, "staleToTs", 3500.0, "id", 2.0),
		// Nested interval inside id=2
		O("vehicleId", "2675", "lineCode", "L1", "staleFromTs", 1800.0, "staleToTs", 2200.0, "id", 3.0),
		// Disjoint later interval
		O("vehicleId", "2675", "lineCode", "L1", "staleFromTs", 5000.0, "staleToTs", 6000.0, "id", 4.0),
		// Different line
		O("vehicleId", "2675", "lineCode", "L2", "staleFromTs", 1000.0, "staleToTs", 2000.0, "id", 5.0),
		// Different vehicle
		O("vehicleId", "2676", "lineCode", "L1", "staleFromTs", 1000.0, "staleToTs", 2000.0, "id", 6.0),
	}
	rIdx := newAnomalyIndex(relinks, "staleFromTs", "staleToTs")

	// Covering parity across boundary, interior, gap, and case-insensitive line codes.
	for _, vid := range []any{"2675", "2676", "9999", "", nil} {
		for _, lc := range []any{"L1", "l1", "L2", "L8"} {
			for _, ts := range []any{500.0, 1000.0, 1500.0, 1900.0, 2000.0, 2100.0, 3500.0, 4000.0, 5000.0, 6000.0, 7000.0, math.NaN()} {
				want := coveringFind(relinks, vid, lc, ts, "staleFromTs", "staleToTs")
				got := rIdx.covering(vid, lc, ts)
				if got != want {
					t.Fatalf("covering(%v, %v, %v) = %v, want %v", vid, lc, ts, got, want)
				}
			}
		}
	}

	// Overlapping parity across all pairs of query windows.
	windows := [][2]float64{
		{0, 500},
		{500, 1000},
		{1200, 1400},
		{1900, 2500},
		{2500, 3000},
		{3600, 4900},
		{4500, 5500},
		{6000, 7000},
		{6001, 7000},
		{0, 10000},
	}
	for _, vid := range []any{"2675", "2676", "9999", ""} {
		for _, lc := range []any{"L1", "l1", "L2"} {
			for _, w := range windows {
				want := relinkOverlapping(relinks, vid, lc, w[0], w[1])
				got := rIdx.overlapping(vid, lc, w[0], w[1])
				if got != want {
					t.Fatalf("overlapping(%v, %v, %v, %v) = %v, want %v", vid, lc, w[0], w[1], got, want)
				}
			}
		}
	}

	// Deadhead touching parity — explicitly testing the gap between lastServedTs and phantomFromTs.
	deadheads := []*Obj{
		O("vehicleId", "2669", "lineCode", "L8", "lastServedTs", 1000.0, "phantomFromTs", 3000.0, "phantomToTs", 4000.0, "id", 1.0),
		O("vehicleId", "2669", "lineCode", "L8", "lastServedTs", 8000.0, "phantomFromTs", 10000.0, "phantomToTs", 12000.0, "id", 2.0),
	}
	dhIdx := newDeadheadIndex(deadheads)

	dhWindows := [][2]float64{
		{500, 999},   // before lastServedTs -> nil
		{900, 1000},  // touches lastServedTs at end -> id 1
		{1000, 1000}, // exact lastServedTs -> id 1
		{1001, 2999}, // STRICTLY in gap between lastServedTs and phantomFromTs -> MUST be nil
		{1500, 2500}, // STRICTLY in gap -> MUST be nil
		{2500, 3000}, // touches phantomFromTs -> id 1
		{3200, 3800}, // inside phantom span -> id 1
		{4000, 5000}, // touches phantomToTs -> id 1
		{4001, 7999}, // between two deadheads -> nil
		{8000, 9000}, // touches second lastServedTs -> id 2
		{8001, 9999}, // STRICTLY in second gap -> MUST be nil
		{9500, 10500},
		{12001, 13000},
	}
	for _, w := range dhWindows {
		want := deadheadTouching(deadheads, "2669", "l8", w[0], w[1])
		got := dhIdx.touching("2669", "l8", w[0], w[1])
		if got != want {
			t.Fatalf("deadhead touching(%v, %v) = %v, want %v", w[0], w[1], got, want)
		}
	}
	// Verify gap explicitly returns nil.
	if got := dhIdx.touching("2669", "L8", 1001.0, 2999.0); got != nil {
		t.Fatalf("expected nil for window in gap between lastServedTs and phantomFromTs, got %v", got)
	}
	// Verify deadhead covering parity too.
	for _, ts := range []float64{1000, 2000, 3000, 3500, 4000, 4001, 10000, 12000} {
		want := deadheadCovering(deadheads, "2669", "L8", ts)
		got := dhIdx.covering("2669", "L8", ts)
		if got != want {
			t.Fatalf("deadhead covering(%v) = %v, want %v", ts, got, want)
		}
	}
}

// testDayBaseMs returns a midday (12:00 Europe/Madrid) epoch in ms from yesterday
// (within a 168h window, safely inside revenue service hours).
func testDayBaseMs(daysAgo int, madridHour int) float64 {
	t := madridTime(nowMs() - int64(daysAgo)*24*3600*1000)
	ts, ok := toMadridUtcEpoch(t.Year(), int(t.Month()), t.Day(), madridHour)
	if !ok {
		panic("testDayBaseMs: nonexistent Europe/Madrid wall hour")
	}
	return ts
}

func l1Stops(t *testing.T, dir string) []string {
	t.Helper()
	ensureIncidentTestSchedules(t)
	ds := getDirectionSchedule("1", dir, "weekday", "")
	if ds == nil || len(ds.Stops) < 10 {
		t.Fatalf("expected L1 weekday schedule for dir %s with >=10 stops", dir)
	}
	out := make([]string, len(ds.Stops))
	for i, s := range ds.Stops {
		out[i] = strOr(s.Raw.Get("name"), "")
	}
	return out
}

func insertDelayRow(t *testing.T, h *HistoryDB, ts float64, veh, lineID, lineCode, dir, stop string, delay float64) {
	t.Helper()
	_, err := h.run(
		`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed)
		 VALUES (?, ?, ?, ?, ?, 'Mataró Bus', 'mataro', ?, ?, 1, ?)`,
		ts, veh, lineID, lineCode, dir, stop, delay, func() float64 {
			if delay >= 5 {
				return 1
			}
			return 0
		}(),
	)
	if err != nil {
		t.Fatalf("insert delay_logs: %v", err)
	}
}

func insertSnapRow(t *testing.T, h *HistoryDB, ts float64, veh, lineID, lineCode string, isRT float64) {
	t.Helper()
	_, err := h.run(
		`INSERT INTO vehicle_snapshots (vehicle_id, line_id, line_code, agency, lat, lon, speed_kmh, delay_mins, is_realtime, timestamp)
		 VALUES (?, ?, ?, 'Mataró Bus', 41.54, 2.44, 20, 6, ?, ?)`,
		veh, lineID, lineCode, isRT, ts,
	)
	if err != nil {
		t.Fatalf("insert vehicle_snapshots: %v", err)
	}
}

func insertGpsGapRow(t *testing.T, h *HistoryDB, veh, lineCode string, lostTs, regainedTs, gapSec, atTerminal, feedWide float64) {
	t.Helper()
	_, err := h.run(
		`INSERT INTO gps_gaps (vehicle_id, line_code, direction, lost_ts, regained_ts, gap_sec, lost_lat, lost_lon, regained_lat, regained_lon, stop_name, at_terminal, feed_wide, agency_id)
		 VALUES (?, ?, '0', ?, ?, ?, 41.54, 2.44, 41.55, 2.45, 'Rodalies', ?, ?, 'mataro')`,
		veh, lineCode, lostTs, regainedTs, gapSec, atTerminal, feedWide,
	)
	if err != nil {
		t.Fatalf("insert gps_gaps: %v", err)
	}
}

func TestDelayIncidentsParityAndBatching(t *testing.T) {
	h := newTestHistoryDB(t)
	stops0 := l1Stops(t, "0")
	stops1 := l1Stops(t, "1")

	now := float64(nowMs())
	// Recent timestamp within snapshot retention (6h) — use 1h ago if in service hours,
	// else pick a midday hour 1 day ago and adjust snapshotRetentionHours for the active case.
	baseRecent := testDayBaseMs(1, 12)
	// Set snapshot retention to 36h so baseRecent (yesterday 12:00) is active while 3 days ago is expired.
	h.snapshotRetentionHours = 36
	if now-baseRecent > h.snapshotRetentionHours*3600*1000 {
		h.snapshotRetentionHours = (now-baseRecent)/(3600*1000) + 6
	}
	baseExpired := testDayBaseMs(4, 12)
	const min = 60 * 1000.0

	// 1) 8 normal multi-stop moving clusters (varying maxDelay 8..22) so limit=6 slices them.
	for i := 0; i < 8; i++ {
		veh := fmt.Sprintf("260%d", i)
		t0 := baseRecent + float64(i)*25*min
		d := float64(8 + i*2) // 8, 10, 12, 14, 16, 18, 20, 22
		insertDelayRow(t, h, t0, veh, "1", "L1", "0", stops0[1], d-1)
		insertDelayRow(t, h, t0+2*min, veh, "1", "L1", "0", stops0[2], d)
		insertDelayRow(t, h, t0+4*min, veh, "1", "L1", "0", stops0[3], d-1)
		// Recovery ping for even indices, direction change for odd indices.
		if i%2 == 0 {
			insertDelayRow(t, h, t0+6*min, veh, "1", "L1", "0", stops0[4], 2)
		} else {
			insertDelayRow(t, h, t0+6*min, veh, "1", "L1", "1", stops1[0], 1)
		}
	}

	// 2) High-delay kept cluster ending in trip_change (delay drops by >=10 min after cluster end).
	tTC := baseRecent + 220*min
	insertDelayRow(t, h, tTC, "2650", "1", "L1", "0", stops0[4], 23)
	insertDelayRow(t, h, tTC+2*min, "2650", "1", "L1", "0", stops0[5], 24)
	// Next trip jumps back to stop 0 with delay 0 -> trip_change!
	insertDelayRow(t, h, tTC+6*min, "2650", "1", "L1", "0", stops0[0], 0)
	// Active snapshots for 2650: 55 snapshots (tests 50-row cap) + 3 realtime in signal window -> signal "kept"
	for k := 0; k < 55; k++ {
		isRT := 0.0
		if k < 5 {
			isRT = 1.0
		}
		insertSnapRow(t, h, tTC+2*min+float64(k)*5*1000, "2650", "1", "L1", isRT)
	}

	// 3) Low-delay unkept cluster that would be trip_change if not sliced out (delay 6, below top 6).
	tTCLow := baseRecent + 240*min
	insertDelayRow(t, h, tTCLow, "2651", "1", "L1", "0", stops0[4], 6)
	insertDelayRow(t, h, tTCLow+2*min, "2651", "1", "L1", "0", stops0[5], 6)
	insertDelayRow(t, h, tTCLow+6*min, "2651", "1", "L1", "0", stops0[0], 0)

	// 4) Vehicle-less multi-stop cluster with a high delay (kept) + recovery ping (batched fallback).
	tNoVeh := baseRecent + 260*min
	insertDelayRow(t, h, tNoVeh, "", "1", "L1", "0", stops0[1], 21)
	insertDelayRow(t, h, tNoVeh+2*min, "", "1", "L1", "0", stops0[2], 21)
	insertDelayRow(t, h, tNoVeh+5*min, "", "1", "L1", "0", stops0[3], 2)

	// 5) Single-stop stationary/layover cluster.
	insertDelayRow(t, h, baseRecent+280*min, "2660", "1", "L1", "0", stops0[0], 7)

	// 6) Depot / night maintenance cluster (03:00 Madrid time).
	tDepot := testDayBaseMs(1, 3)
	insertDelayRow(t, h, tDepot, "2661", "1", "L1", "0", stops0[0], 9)

	// 7) Trip relink anomaly (vehicle 2675, expired timestamp so gpsExpired=true).
	tRel := baseExpired
	insertDelayRow(t, h, tRel, "2675", "1", "L1", "0", stops0[2], 20)
	insertDelayRow(t, h, tRel+2*min, "2675", "1", "L1", "0", stops0[3], 20)
	insertDelayRow(t, h, tRel+4*min, "2675", "1", "L1", "0", stops0[4], 1) // -19 min drop forward -> relink
	// Add 7 GPS gaps around relink (tests LIMIT 5 + signal "lost" + max gapSec of first 5).
	for k := 0; k < 7; k++ {
		gapSec := float64(120 + k*30)
		insertGpsGapRow(t, h, "2675", "L1", tRel+2*min+float64(k)*10*1000, tRel+3*min+float64(k)*10*1000, gapSec, 0, 0)
	}

	// 8) Delay jump anomaly (vehicle 2676, active timestamp with feed_wide gap -> signal "feed_stalled").
	tJump := baseRecent + 300*min
	insertDelayRow(t, h, tJump, "2676", "1", "L1", "0", stops0[1], 1)
	insertDelayRow(t, h, tJump+2*min, "2676", "1", "L1", "0", stops0[2], 18) // +17 min in 2 min -> delay_jump
	insertDelayRow(t, h, tJump+4*min, "2676", "1", "L1", "0", stops0[3], 18)
	insertGpsGapRow(t, h, "2676", "L1", tJump+1*min, tJump+2*min, 150, 0, 1)

	// 9) Backward leg anomaly (vehicle 2677, active timestamp with terminal gap -> signal "terminal").
	tBack := baseRecent + 330*min
	insertDelayRow(t, h, tBack, "2677", "1", "L1", "0", stops0[9], 20)
	insertDelayRow(t, h, tBack+2*min, "2677", "1", "L1", "0", stops0[10], 20) // peak stop 10
	insertDelayRow(t, h, tBack+4*min, "2677", "1", "L1", "0", stops0[5], 20)  // 5 stops back
	insertDelayRow(t, h, tBack+6*min, "2677", "1", "L1", "0", stops0[4], 20)
	insertDelayRow(t, h, tBack+8*min, "2677", "1", "L1", "0", stops0[3], 20)
	insertGpsGapRow(t, h, "2677", "L1", tBack+3*min, tBack+5*min, 210, 1, 0)

	// 10) Deadhead return anomaly (vehicle 2678).
	tDH := baseRecent + 360*min
	// First run in dir 0 reaching stop 8 (3+ stops).
	insertDelayRow(t, h, tDH, "2678", "1", "L1", "0", stops0[5], 16)
	insertDelayRow(t, h, tDH+2*min, "2678", "1", "L1", "0", stops0[6], 16)
	insertDelayRow(t, h, tDH+4*min, "2678", "1", "L1", "0", stops0[8], 16)
	// Single opposite-direction phantom stop.
	insertDelayRow(t, h, tDH+6*min, "2678", "1", "L1", "1", stops1[2], 30)
	// Resumes dir 0 at stop 0..2 within 8 min (well under 0.6 * opposite trip minutes).
	insertDelayRow(t, h, tDH+8*min, "2678", "1", "L1", "0", stops0[0], 1)
	insertDelayRow(t, h, tDH+10*min, "2678", "1", "L1", "0", stops0[1], 1)
	insertDelayRow(t, h, tDH+12*min, "2678", "1", "L1", "0", stops0[2], 1)

	res := h.getDelayIncidents(O("lineCode", "L1", "hours", 168.0, "limit", 6.0, "minDelay", 5.0))
	summary := asObj(res.Get("summary"))

	// Verify all 4 anomaly detectors fired.
	if summary.Num("tripRelinkEpisodes") < 1 {
		t.Errorf("expected tripRelinkEpisodes >= 1, got %v", summary.Num("tripRelinkEpisodes"))
	}
	if summary.Num("deadheadReturns") < 1 {
		t.Errorf("expected deadheadReturns >= 1, got %v", summary.Num("deadheadReturns"))
	}
	if summary.Num("delayJumps") < 1 {
		t.Errorf("expected delayJumps >= 1, got %v", summary.Num("delayJumps"))
	}
	if summary.Num("backwardLegs") < 1 {
		t.Errorf("expected backwardLegs >= 1, got %v", summary.Num("backwardLegs"))
	}

	// Verify incidentTrips is sliced to limit=6, while summary counts cover ALL clusters.
	trips := res.Arr("incidentTrips")
	if len(trips) != 6 {
		t.Fatalf("expected 6 incidentTrips (limit=6), got %d", len(trips))
	}
	if summary.Num("movingCount") <= 6 {
		t.Errorf("expected movingCount > 6 (aggregated before slicing), got %v", summary.Num("movingCount"))
	}
	if summary.Num("stationaryCount") < 1 {
		t.Errorf("expected stationaryCount >= 1, got %v", summary.Num("stationaryCount"))
	}
	if summary.Num("maintenanceCount") < 1 {
		t.Errorf("expected maintenanceCount >= 1, got %v", summary.Num("maintenanceCount"))
	}

	// Verify ranking order: non-relink sorted by maxDelayMins DESC, sampleCount DESC.
	for i := 1; i < len(trips); i++ {
		prev, cur := asObj(trips[i-1]), asObj(trips[i])
		prevRel := prev.Get("incidentType") == "trip_relink"
		curRel := cur.Get("incidentType") == "trip_relink"
		if prevRel && !curRel {
			t.Errorf("relink cluster ranked before non-relink at index %d", i)
		}
		if prevRel == curRel && prev.Num("maxDelayMins") < cur.Num("maxDelayMins") {
			t.Errorf("incidentTrips out of maxDelayMins order at %d: %v < %v", i, prev.Num("maxDelayMins"), cur.Num("maxDelayMins"))
		}
	}

	// Verify kept trip_change cluster (2650) and vehicle-less fallback recovery cluster.
	foundTC, foundNoVeh := false, false
	for _, raw := range trips {
		tr := asObj(raw)
		if tr.Str("vehicleId") == "2650" {
			foundTC = true
			if tr.Str("endReason") != "trip_change" {
				t.Errorf("vehicle 2650 endReason = %q, want trip_change", tr.Str("endReason"))
			}
			if tr.Get("nextTrip") == nil {
				t.Errorf("vehicle 2650 expected non-nil nextTrip")
			}
		}
		if tr.Str("vehicleId") == "" {
			foundNoVeh = true
			if tr.Str("endReason") != "recovered" {
				t.Errorf("vehicle-less cluster endReason = %q, want recovered", tr.Str("endReason"))
			}
		}
	}
	if !foundTC {
		t.Errorf("expected high-delay trip_change cluster (2650) in top 6 incidentTrips")
	}
	if !foundNoVeh {
		t.Errorf("expected high-delay vehicle-less cluster in top 6 incidentTrips")
	}

	// Verify edgeCases parity against untouched single-item snapshotTrail and signalEvidence helpers!
	edgeCases := res.Arr("edgeCases")
	if len(edgeCases) < 5 {
		t.Fatalf("expected >= 5 edgeCases (relink, deadhead, jump, backward, trip_change), got %d", len(edgeCases))
	}
	keptMs := h.snapshotRetentionHours * 3600 * 1000
	seenKinds := map[string]bool{}
	for _, raw := range edgeCases {
		ec := asObj(raw)
		seenKinds[ec.Str("kind")] = true
		vid := ec.Get("vehicleId")

		// Compare gpsPoints against h.snapshotTrail.
		wantN := 0
		if truthy(vid) {
			wantN = len(h.snapshotTrail(vid, ec.Num("fromTs")-snapshotContextMs, ec.Num("toTs")+snapshotContextMs))
		}
		if int(ec.Num("gpsPoints")) != wantN {
			t.Errorf("edgeCase(%s, %v) gpsPoints = %v, want %d", ec.Str("kind"), vid, ec.Num("gpsPoints"), wantN)
		}
		wantExpired := wantN == 0 && ec.Num("toTs")+snapshotContextMs < float64(nowMs())-keptMs
		if ec.Get("gpsExpired") != wantExpired {
			t.Errorf("edgeCase(%s, %v) gpsExpired = %v, want %v", ec.Str("kind"), vid, ec.Get("gpsExpired"), wantExpired)
		}

		// Compare signal and signalGapSec against h.signalEvidence.
		ev := h.signalEvidence(vid, ec.Get("sigFromTs"), ec.Get("sigToTs"))
		if ec.Get("signal") != ev.Get("signal") {
			t.Errorf("edgeCase(%s, %v) signal = %v, want %v", ec.Str("kind"), vid, ec.Get("signal"), ev.Get("signal"))
		}
		wantGap := 0.0
		for _, g := range ev.Arr("gaps") {
			wantGap = jsMathMax(wantGap, jsNumber(asObj(g).Get("gapSec")))
		}
		if ec.Num("signalGapSec") != wantGap {
			t.Errorf("edgeCase(%s, %v) signalGapSec = %v, want %v", ec.Str("kind"), vid, ec.Num("signalGapSec"), wantGap)
		}

		// Spot-check specific expectations.
		switch ec.Str("vehicleId") {
		case "2650":
			if ec.Num("gpsPoints") != 50 {
				t.Errorf("2650 gpsPoints = %v, want 50 (capped)", ec.Num("gpsPoints"))
			}
			if ec.Str("signal") != "kept" {
				t.Errorf("2650 signal = %q, want kept", ec.Str("signal"))
			}
		case "2675":
			if ec.Get("gpsExpired") != true {
				t.Errorf("2675 expected gpsExpired=true")
			}
			if ec.Str("signal") != "lost" {
				t.Errorf("2675 signal = %q, want lost", ec.Str("signal"))
			}
			// First 5 gaps had gapSec 120, 150, 180, 210, 240 (6th & 7th had 270, 300).
			if ec.Num("signalGapSec") != 240 {
				t.Errorf("2675 signalGapSec = %v, want 240 (LIMIT 5 cap)", ec.Num("signalGapSec"))
			}
		case "2676":
			if ec.Str("signal") != "feed_stalled" {
				t.Errorf("2676 signal = %q, want feed_stalled", ec.Str("signal"))
			}
		case "2677":
			if ec.Str("signal") != "terminal" {
				t.Errorf("2677 signal = %q, want terminal", ec.Str("signal"))
			}
		case "2651":
			t.Errorf("unkept low-delay cluster 2651 should not emit trip_change edgeCase after early slicing")
		}
	}
	for _, k := range []string{"relink", "deadhead_return", "delay_jump", "backward_leg", "trip_change"} {
		if !seenKinds[k] {
			t.Errorf("missing expected edgeCase kind %q", k)
		}
	}
}

func seedLargeIncidentFixture(tb testing.TB, h *HistoryDB, numClusters, numEdgeCases int) {
	tb.Helper()
	ensureIncidentTestSchedules(tb)
	ds := getDirectionSchedule("1", "0", "weekday", "")
	if ds == nil || len(ds.Stops) < 6 {
		tb.Fatalf("L1 weekday schedule unavailable")
	}
	stops := make([]string, len(ds.Stops))
	for i, s := range ds.Stops {
		stops[i] = strOr(s.Raw.Get("name"), "")
	}
	base := testDayBaseMs(1, 10)
	const min = 60 * 1000.0

	if err := h.withTx(func() error {
		for i := 0; i < numClusters; i++ {
			veh := fmt.Sprintf("30%02d", i)
			if i >= numClusters-5 {
				veh = "" // vehicle-less clusters
			}
			t0 := base + float64(i)*15*min
			d := float64(6 + (i % 18))
			for s := 0; s < 3; s++ {
				if _, err := h.run(
					`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed)
					 VALUES (?, ?, '1', 'L1', '0', 'Mataró Bus', 'mataro', ?, ?, 1, 1)`,
					t0+float64(s)*2*min, veh, stops[s+1], d,
				); err != nil {
					return err
				}
			}
			if _, err := h.run(
				`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed)
				 VALUES (?, ?, '1', 'L1', '0', 'Mataró Bus', 'mataro', ?, 1, 1, 0)`,
				t0+8*min, veh, stops[4],
			); err != nil {
				return err
			}
		}
		// Generate numEdgeCases relinks across distinct vehicles (half recent, half expired).
		baseExpired := testDayBaseMs(4, 10)
		for i := 0; i < numEdgeCases; i++ {
			veh := fmt.Sprintf("40%02d", i)
			t0 := base + float64(i)*10*min
			if i%2 == 1 {
				t0 = baseExpired + float64(i)*10*min
			}
			if _, err := h.run(
				`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed)
				 VALUES (?, ?, '1', 'L1', '0', 'Mataró Bus', 'mataro', ?, 20, 1, 1)`,
				t0, veh, stops[2],
			); err != nil {
				return err
			}
			if _, err := h.run(
				`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed)
				 VALUES (?, ?, '1', 'L1', '0', 'Mataró Bus', 'mataro', ?, 1, 1, 0)`,
				t0+3*min, veh, stops[3],
			); err != nil {
				return err
			}
			if i%2 == 0 {
				for k := 0; k < 3; k++ {
					if _, err := h.run(
						`INSERT INTO vehicle_snapshots (vehicle_id, line_id, line_code, agency, lat, lon, speed_kmh, delay_mins, is_realtime, timestamp)
						 VALUES (?, '1', 'L1', 'Mataró Bus', 41.54, 2.44, 20, 5, 1, ?)`,
						veh, t0+float64(k)*30*1000,
					); err != nil {
						return err
					}
				}
			}
			if _, err := h.run(
				`INSERT INTO gps_gaps (vehicle_id, line_code, direction, lost_ts, regained_ts, gap_sec, lost_lat, lost_lon, regained_lat, regained_lon, stop_name, at_terminal, feed_wide, agency_id)
				 VALUES (?, 'L1', '0', ?, ?, 120, 41.54, 2.44, 41.55, 2.45, 'Rodalies', 0, 0, 'mataro')`,
				veh, t0+60*1000, t0+180*1000,
			); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		tb.Fatalf("seedLargeIncidentFixture: %v", err)
	}
}

func TestDelayIncidentsQueryCountRegression(t *testing.T) {
	h := newTestHistoryDB(t)
	h.snapshotRetentionHours = 36
	seedLargeIncidentFixture(t, h, 40, 60)

	var totalQueries, snapQueries, gapQueries, trajBatchQueries int
	h.onQuery = func(q string) {
		totalQueries++
		switch {
		case strings.Contains(q, "FROM vehicle_snapshots"):
			snapQueries++
		case strings.Contains(q, "FROM gps_gaps"):
			gapQueries++
		case strings.Contains(q, "WHERE vehicle_id IN (") && strings.Contains(q, "FROM delay_logs"):
			trajBatchQueries++
		case strings.Contains(q, "WHERE line_code IN (") && strings.Contains(q, "FROM delay_logs"):
			trajBatchQueries++
		}
	}
	res := h.getDelayIncidents(O("lineCode", "L1", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	h.onQuery = nil

	if len(res.Arr("incidentTrips")) != 20 {
		t.Fatalf("expected 20 incidentTrips, got %d", len(res.Arr("incidentTrips")))
	}
	if len(res.Arr("edgeCases")) < 60 {
		t.Fatalf("expected >= 60 edgeCases, got %d", len(res.Arr("edgeCases")))
	}
	// vehicle_snapshots: at most 2 queries (MIN(timestamp) + 1 batched IN query), vs 120 before.
	if snapQueries > 2 {
		t.Fatalf("vehicle_snapshots query count regression: %d (want <= 2)", snapQueries)
	}
	// gps_gaps: at most 1 batched IN query, vs 60 before.
	if gapQueries > 1 {
		t.Fatalf("gps_gaps query count regression: %d (want <= 1)", gapQueries)
	}
	// Trajectory + fallback batches: at most 2 queries total, vs 40 before.
	if trajBatchQueries > 2 {
		t.Fatalf("batched trajectory/fallback query count regression: %d (want <= 2)", trajBatchQueries)
	}
	t.Logf("getDelayIncidents executed %d total queries (snapshots=%d, gps_gaps=%d, traj+fallback=%d) for 40 clusters and %d edge cases",
		totalQueries, snapQueries, gapQueries, trajBatchQueries, len(res.Arr("edgeCases")))

	// Also verify buildEdgeCases directly executes <= 3 queries for 60+ edge cases.
	rdr, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer rdr.close()
	sc := lineScope{since: float64(nowMs()) - 168*3600*1000, until: float64(nowMs()), lineWhereSQL: " AND (line_code = ? OR line_code = ? OR line_id = ?)", lineParams: []any{"L1", "1", "1"}}
	ph, err := rdr.findPhantomStretches(sc)
	if err != nil {
		t.Fatalf("findPhantomStretches: %v", err)
	}
	ecQueries := 0
	h.onQuery = func(string) { ecQueries++ }
	ecs := rdr.buildEdgeCases(ph.relinks, ph.deadheads, ph.jumps, ph.backs, nil)
	h.onQuery = nil
	if len(ecs) < 60 {
		t.Fatalf("expected >= 60 edgeCases, got %d", len(ecs))
	}
	if ecQueries > 3 {
		t.Fatalf("buildEdgeCases query count regression: %d for %d edge cases (want <= 3)", ecQueries, len(ecs))
	}
	t.Logf("buildEdgeCases executed %d SQLite queries for %d edge cases (baseline would be %d)", ecQueries, len(ecs), len(ecs)*3)
}

func TestDelayDataQualityLineCodeAndDelayFilters(t *testing.T) {
	h := newTestHistoryDB(t)
	ensureIncidentTestSchedules(t)

	// Place all rows within the last 30 minutes so both a 1-hour delayDataQuality
	// window and a 60-minute inspectDelayIncident window cover the exact same rows.
	now := float64(nowMs())
	base := now - 20*60*1000
	const min = 60 * 1000.0

	// 1) Vehicle 2670 switches from L1 to L2 within episodeGapMs (5 min):
	//    must count as 2 distinct episodes (one per line+vehicle), not 1.
	insertDelayRow(t, h, base+0*min, "2670", "1", "L1", "0", "Rodalies", 7)
	insertDelayRow(t, h, base+2*min, "2670", "1", "L1", "0", "Pl. Tereses", 8) // same episode as above
	insertDelayRow(t, h, base+3*min, "2670", "2", "L2", "0", "Parc Central", 7)

	// 2) Vehicle-less rows sharing the same stop across L1 and L2 within episodeGapMs:
	//    must count as 2 distinct episodes (one per line+stop), not 1.
	insertDelayRow(t, h, base+1*min, "", "1", "L1", "0", "Pl. Tereses", 6)
	insertDelayRow(t, h, base+3*min, "", "2", "L2", "0", "Pl. Tereses", 6)

	// 3) Episode gap boundary for same line+vehicle (2671 on L1):
	//    exact episodeGapMs (5 min) stays in the same episode; episodeGapMs+1ms starts a new one.
	insertDelayRow(t, h, base+0*min, "2671", "1", "L1", "0", "Rodalies", 6)
	insertDelayRow(t, h, base+0*min+episodeGapMs, "2671", "1", "L1", "0", "Pl. Tereses", 6)
	insertDelayRow(t, h, base+0*min+2*episodeGapMs+1, "2671", "1", "L1", "0", "La Rambla", 6)

	// 4) Sub-threshold rows (< minDelay=5) and sentinel rows (<= -15):
	//    must be excluded from totalRawRows, rowsWithoutVehicleId, and distinctEpisodes.
	insertDelayRow(t, h, base+4*min, "2680", "1", "L1", "0", "Rodalies", 4.9)
	insertDelayRow(t, h, base+4*min, "", "1", "L1", "0", "Rodalies", 2.0)
	insertDelayRow(t, h, base+4*min, "2681", "1", "L1", "0", "Rodalies", -15.0)
	insertDelayRow(t, h, base+4*min, "2682", "2", "L2", "0", "Parc Central", -25.0)

	// Expected qualifying rows at minDelay=5:
	//   L1: 2670 (2 rows -> 1 ep), ""@Pl.Tereses (1 row -> 1 ep), 2671 (3 rows -> 2 eps) => 6 rows, 4 eps
	//   L2: 2670 (1 row -> 1 ep), ""@Pl.Tereses (1 row -> 1 ep) => 2 rows, 2 eps
	//   ALL: 8 rows, 2 without vehicleId, 6 distinctEpisodes.
	rdr, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer rdr.close()
	dqAll := rdr.delayDataQuality(1.0, "ALL", 5.0)
	if dqAll.Num("totalRawRows") != 8 {
		t.Fatalf("ALL minDelay=5 totalRawRows = %v, want 8", dqAll.Num("totalRawRows"))
	}
	if dqAll.Num("rowsWithoutVehicleId") != 2 {
		t.Fatalf("ALL minDelay=5 rowsWithoutVehicleId = %v, want 2", dqAll.Num("rowsWithoutVehicleId"))
	}
	if dqAll.Num("distinctEpisodes") != 6 {
		t.Fatalf("ALL minDelay=5 distinctEpisodes = %v, want 6", dqAll.Num("distinctEpisodes"))
	}

	// Exact parity with inspectDelayIncident across ALL, L1, and L2 at minDelay=5.
	for _, tc := range []struct {
		line     string
		wantRows float64
		wantEps  float64
	}{
		{"ALL", 8, 6},
		{"L1", 6, 4},
		{"L2", 2, 2},
	} {
		dq := rdr.delayDataQuality(1.0, tc.line, 5.0)
		insp := h.inspectDelayIncident(O("lineCode", tc.line, "at", base+10*min, "windowMins", 60.0, "minDelay", 5.0))
		inspDQ := asObj(insp.Get("dataQuality"))
		if dq.Num("totalRawRows") != tc.wantRows || inspDQ.Num("totalRawRowsReturned") != tc.wantRows {
			t.Errorf("line=%s rows mismatch: delayDataQuality=%v inspectDelayIncident=%v want=%v",
				tc.line, dq.Num("totalRawRows"), inspDQ.Num("totalRawRowsReturned"), tc.wantRows)
		}
		if dq.Num("distinctEpisodes") != tc.wantEps || inspDQ.Num("episodesInWindow") != tc.wantEps {
			t.Errorf("line=%s episodes mismatch: delayDataQuality=%v inspectDelayIncident=%v want=%v",
				tc.line, dq.Num("distinctEpisodes"), inspDQ.Num("episodesInWindow"), tc.wantEps)
		}
	}

	// Higher minDelay=7 excludes the delay=6 rows (leaving only 2670 on L1 [2 rows, 1 ep] and L2 [1 row, 1 ep]).
	dqHigh := rdr.delayDataQuality(1.0, "ALL", 7.0)
	inspHigh := h.inspectDelayIncident(O("lineCode", "ALL", "at", base+10*min, "windowMins", 60.0, "minDelay", 7.0))
	inspHighDQ := asObj(inspHigh.Get("dataQuality"))
	if dqHigh.Num("totalRawRows") != 3 || inspHighDQ.Num("totalRawRowsReturned") != 3 {
		t.Errorf("minDelay=7 rows mismatch: delayDataQuality=%v inspectDelayIncident=%v want=3",
			dqHigh.Num("totalRawRows"), inspHighDQ.Num("totalRawRowsReturned"))
	}
	if dqHigh.Num("distinctEpisodes") != 2 || inspHighDQ.Num("episodesInWindow") != 2 {
		t.Errorf("minDelay=7 episodes mismatch: delayDataQuality=%v inspectDelayIncident=%v want=2",
			dqHigh.Num("distinctEpisodes"), inspHighDQ.Num("episodesInWindow"))
	}

	// Verify minDelay clamping: minDelay <= 0 clamps to 1 (excludes sentinels -15 and -25, includes 2.0 and 4.9).
	dqClamped := rdr.delayDataQuality(1.0, "ALL", -30.0)
	inspClamped := h.inspectDelayIncident(O("lineCode", "ALL", "at", base+10*min, "windowMins", 60.0, "minDelay", -30.0))
	inspClampedDQ := asObj(inspClamped.Get("dataQuality"))
	if dqClamped.Num("totalRawRows") != 10 || inspClampedDQ.Num("totalRawRowsReturned") != 10 {
		t.Errorf("clamped minDelay rows mismatch: delayDataQuality=%v inspectDelayIncident=%v want=10",
			dqClamped.Num("totalRawRows"), inspClampedDQ.Num("totalRawRowsReturned"))
	}
	if dqClamped.Num("distinctEpisodes") != 8 || inspClampedDQ.Num("episodesInWindow") != 8 {
		t.Errorf("clamped minDelay episodes mismatch: delayDataQuality=%v inspectDelayIncident=%v want=8",
			dqClamped.Num("distinctEpisodes"), inspClampedDQ.Num("episodesInWindow"))
	}

	// Verify getDelayIncidents passes minDelay through to summary.dataQuality.
	inc := h.getDelayIncidents(O("lineCode", "ALL", "hours", 1.0, "limit", 20.0, "minDelay", 7.0))
	incDQ := asObj(asObj(inc.Get("summary")).Get("dataQuality"))
	if incDQ.Num("totalRawRows") != 3 || incDQ.Num("distinctEpisodes") != 2 {
		t.Errorf("getDelayIncidents(minDelay=7) summary.dataQuality = (rows=%v, eps=%v), want (3, 2)",
			incDQ.Num("totalRawRows"), incDQ.Num("distinctEpisodes"))
	}
}

func TestEachChunkedIn(t *testing.T) {
	h := newTestHistoryDB(t)
	baseTs := testDayBaseMs(1, 12)

	// Seed rows spanning three sqlInChunkSize chunks (chunk 0, chunk 1, chunk 2).
	totalIDs := sqlInChunkSize*2 + 5
	allIDs := make([]string, totalIDs)
	for i := 0; i < totalIDs; i++ {
		allIDs[i] = fmt.Sprintf("veh-%04d", i)
	}
	seededIdx := []int{0, sqlInChunkSize - 1, sqlInChunkSize, sqlInChunkSize*2 - 1, sqlInChunkSize * 2, totalIDs - 1}
	for _, idx := range seededIdx {
		insertSnapRow(t, h, baseTs+float64(idx)*1000, allIDs[idx], "1", "L1", 1)
	}
	// Out-of-window row that must be excluded by extraArgs.
	insertSnapRow(t, h, baseTs-60000, allIDs[0], "1", "L1", 1)

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	t.Run("empty_ids_runs_zero_queries", func(t *testing.T) {
		calls := 0
		err := r.eachChunkedIn(
			nil,
			func(placeholders string) string {
				calls++
				return "SELECT vehicle_id FROM vehicle_snapshots WHERE vehicle_id IN (" + placeholders + ")"
			},
			nil,
			func(_ []string, _ []any) bool {
				t.Fatal("unexpected callback invocation on empty ids")
				return true
			},
		)
		if err != nil {
			t.Fatalf("eachChunkedIn(nil) error = %v", err)
		}
		if calls != 0 {
			t.Fatalf("buildQuery calls = %d, want 0", calls)
		}
	})

	t.Run("multi_chunk_preserves_order_and_extra_args", func(t *testing.T) {
		var chunkSizes []int
		var gotIDs []string
		err := r.eachChunkedIn(
			allIDs,
			func(placeholders string) string {
				chunkSizes = append(chunkSizes, strings.Count(placeholders, "?"))
				return "SELECT vehicle_id FROM vehicle_snapshots WHERE vehicle_id IN (" + placeholders + ") AND timestamp >= ? AND timestamp <= ? ORDER BY vehicle_id ASC"
			},
			[]any{baseTs, baseTs + float64(totalIDs)*1000},
			func(_ []string, vals []any) bool {
				gotIDs = append(gotIDs, jsString(vals[0]))
				return true
			},
		)
		if err != nil {
			t.Fatalf("eachChunkedIn multi-chunk error = %v", err)
		}
		wantChunks := []int{sqlInChunkSize, sqlInChunkSize, 5}
		if len(chunkSizes) != len(wantChunks) {
			t.Fatalf("chunk count = %d (%v), want %d (%v)", len(chunkSizes), chunkSizes, len(wantChunks), wantChunks)
		}
		for i := range wantChunks {
			if chunkSizes[i] != wantChunks[i] {
				t.Fatalf("chunk[%d] placeholders = %d, want %d", i, chunkSizes[i], wantChunks[i])
			}
		}
		if len(gotIDs) != len(seededIdx) {
			t.Fatalf("got %d rows (%v), want %d", len(gotIDs), gotIDs, len(seededIdx))
		}
		for i, idx := range seededIdx {
			if gotIDs[i] != allIDs[idx] {
				t.Fatalf("row[%d] = %q, want %q", i, gotIDs[i], allIDs[idx])
			}
		}
	})

	t.Run("stops_immediately_on_error", func(t *testing.T) {
		calls := 0
		err := r.eachChunkedIn(
			allIDs,
			func(placeholders string) string {
				calls++
				if calls == 2 {
					return "SELECT * FROM nonexistent_table_for_test WHERE id IN (" + placeholders + ")"
				}
				return "SELECT vehicle_id FROM vehicle_snapshots WHERE vehicle_id IN (" + placeholders + ") AND timestamp >= ?"
			},
			[]any{baseTs},
			func(_ []string, _ []any) bool { return true },
		)
		if err == nil {
			t.Fatal("expected error from failing chunk, got nil")
		}
		if calls != 2 {
			t.Fatalf("buildQuery calls = %d, want 2 (must stop after first failing chunk)", calls)
		}
	})

	t.Run("stops_remaining_chunks_when_callback_returns_false", func(t *testing.T) {
		calls := 0
		rowsSeen := 0
		err := r.eachChunkedIn(
			allIDs,
			func(placeholders string) string {
				calls++
				return "SELECT vehicle_id FROM vehicle_snapshots WHERE vehicle_id IN (" + placeholders + ") AND timestamp >= ? ORDER BY vehicle_id ASC"
			},
			[]any{baseTs},
			func(_ []string, _ []any) bool {
				rowsSeen++
				return false
			},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if calls != 1 || rowsSeen != 1 {
			t.Fatalf("got calls=%d rowsSeen=%d, want 1 and 1", calls, rowsSeen)
		}
	})
}

func BenchmarkAnomalyLookup_Linear(b *testing.B) {
	list := make([]*Obj, 200)
	for i := range list {
		veh := fmt.Sprintf("26%02d", i%10)
		ts := float64(i * 10000)
		list[i] = O("vehicleId", veh, "lineCode", "L1", "staleFromTs", ts, "staleToTs", ts+5000)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = coveringFind(list, "2609", "L1", float64((i%200)*10000+1000), "staleFromTs", "staleToTs")
	}
}

func BenchmarkAnomalyLookup_Indexed(b *testing.B) {
	list := make([]*Obj, 200)
	for i := range list {
		veh := fmt.Sprintf("26%02d", i%10)
		ts := float64(i * 10000)
		list[i] = O("vehicleId", veh, "lineCode", "L1", "staleFromTs", ts, "staleToTs", ts+5000)
	}
	idx := newAnomalyIndex(list, "staleFromTs", "staleToTs")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = idx.covering("2609", "L1", float64((i%200)*10000+1000))
	}
}

func BenchmarkDelayIncidents(b *testing.B) {
	b.Setenv("DB_PATH", b.TempDir()+"/bench.db")
	h := newHistoryDB()
	if !h.init() {
		b.Fatal("HistoryDB init failed")
	}
	b.Cleanup(func() { h.close() })
	h.snapshotRetentionHours = 36
	seedLargeIncidentFixture(b, h, 40, 80)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = h.getDelayIncidents(O("lineCode", "L1", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	}
}

func BenchmarkBuildEdgeCases_PerCaseBaseline(b *testing.B) {
	b.Setenv("DB_PATH", b.TempDir()+"/bench_ec_base.db")
	h := newHistoryDB()
	if !h.init() {
		b.Fatal("HistoryDB init failed")
	}
	b.Cleanup(func() { h.close() })
	h.snapshotRetentionHours = 36
	seedLargeIncidentFixture(b, h, 20, 80)
	sc := lineScope{since: float64(nowMs()) - 168*3600*1000, until: float64(nowMs()), lineWhereSQL: " AND (line_code = ? OR line_code = ? OR line_id = ?)", lineParams: []any{"L1", "1", "1"}}
	rBase, err := h.acquireReader()
	if err != nil {
		b.Fatal(err)
	}
	ph, err := rBase.findPhantomStretches(sc)
	rBase.close()
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, r := range ph.relinks {
			vid := r.Get("vehicleId")
			_ = len(h.snapshotTrail(vid, r.Num("staleFromTs")-snapshotContextMs, r.Num("relinkTs")+snapshotContextMs))
			_ = h.signalEvidence(vid, r.Get("staleToTs"), r.Get("relinkTs"))
		}
	}
}

func BenchmarkBuildEdgeCases_Batched(b *testing.B) {
	b.Setenv("DB_PATH", b.TempDir()+"/bench_ec_batch.db")
	h := newHistoryDB()
	if !h.init() {
		b.Fatal("HistoryDB init failed")
	}
	b.Cleanup(func() { h.close() })
	h.snapshotRetentionHours = 36
	seedLargeIncidentFixture(b, h, 20, 80)
	sc := lineScope{since: float64(nowMs()) - 168*3600*1000, until: float64(nowMs()), lineWhereSQL: " AND (line_code = ? OR line_code = ? OR line_id = ?)", lineParams: []any{"L1", "1", "1"}}
	rBatch, err := h.acquireReader()
	if err != nil {
		b.Fatal(err)
	}
	defer rBatch.close()
	ph, err := rBatch.findPhantomStretches(sc)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = rBatch.buildEdgeCases(ph.relinks, ph.deadheads, ph.jumps, ph.backs, nil)
	}
}

func insertIncidentVisitRow(t *testing.T, h *HistoryDB, ts float64, veh, lineCode, stop, agencyID string, delay float64) {
	t.Helper()
	_, err := h.run(
		`INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, agency_id)
		 VALUES (?, ?, '0', ?, ?, ?, ?, 1, 1, ?)`,
		veh, lineCode, stop, ts-30*1000, ts, delay, agencyID,
	)
	if err != nil {
		t.Fatalf("insert stop_visits: %v", err)
	}
}

func TestIncidentTopKHeapOrderAndTieBreaking(t *testing.T) {
	h := newIncidentTopKHeap(4)
	// Insert 7 rows including ties on (delay, ts) and ties on delay only.
	rows := []incidentCand{
		{id: 1.0, delay: 10, ts: 1000, seq: 0},
		{id: 2.0, delay: 15, ts: 2000, seq: 1},
		{id: 3.0, delay: 15, ts: 2000, seq: 2}, // ties id=2 on (delay, ts); seq 1 must win
		{id: 4.0, delay: 15, ts: 3000, seq: 3}, // higher ts than id=2,3
		{id: 5.0, delay: 20, ts: 1000, seq: 4}, // highest delay
		{id: 6.0, delay: 15, ts: 2000, seq: 5}, // worse tie-breaker than id=2,3
		{id: 7.0, delay: 12, ts: 9000, seq: 6}, // lower delay than 15
	}
	for _, r := range rows {
		r.delayMins = r.delay
		r.timestamp = r.ts
		h.consider(r)
	}
	got, err := h.materialize(0.0)
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}
	wantIDs := []float64{5, 4, 2, 3}
	if len(got) != len(wantIDs) {
		t.Fatalf("len(got) = %d, want %d", len(got), len(wantIDs))
	}
	for i, wantID := range wantIDs {
		if got[i].Num("id") != wantID {
			t.Errorf("pos %d: id = %v, want %v", i, got[i].Num("id"), wantID)
		}
		if got[i].Get("isAnomaly") != 0.0 {
			t.Errorf("pos %d: isAnomaly = %v, want 0.0", i, got[i].Get("isAnomaly"))
		}
	}
}

func TestDelayIncidentsSinglePassParity(t *testing.T) {
	h := newTestHistoryDB(t)
	stops0 := l1Stops(t, "0")
	const min = 60 * 1000.0
	t12 := testDayBaseMs(1, 12)
	t14 := testDayBaseMs(1, 14)
	t03 := testDayBaseMs(1, 3) // outside revenue service

	// Commercial (<25) and investigation (>=25) samples on L1, plus non-realtime row.
	insertDelayRow(t, h, t12+0*min, "2601", "1", "L1", "0", stops0[1], 12)
	insertDelayRow(t, h, t12+2*min, "2601", "1", "L1", "0", stops0[2], 18)
	// Exact tie on (delay_mins=18, timestamp=t12+2*min) with a different bus:
	insertDelayRow(t, h, t12+2*min, "2602", "1", "L1", "0", stops0[3], 18)
	// Investigation tier (>= 25) on L1, non-realtime (is_realtime = 0).
	if _, err := h.run(
		`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed)
		 VALUES (?, '2603', '1', 'L1', '0', 'Mataró Bus', 'mataro', ?, 28, 0, 1)`,
		t14+0*min, stops0[2],
	); err != nil {
		t.Fatalf("insert non-realtime delay row: %v", err)
	}

	// Telemetry anomalies: depot stop name and outside revenue service.
	insertDelayRow(t, h, t12+5*min, "2604", "1", "L1", "0", "Cotxeres Mataró", 22)
	insertDelayRow(t, h, t03+5*min, "2605", "1", "L1", "0", stops0[1], 19)

	// Trip relink on L1 (vehicle 2606): +20 -> +1 forward -> relink window covers the +20 rows.
	insertDelayRow(t, h, t12+20*min, "2606", "1", "L1", "0", stops0[2], 20)
	insertDelayRow(t, h, t12+22*min, "2606", "1", "L1", "0", stops0[3], 20)
	insertDelayRow(t, h, t12+24*min, "2606", "1", "L1", "0", stops0[4], 1)

	// Another Mataró line (L2) to verify single-line vs all-line scoping.
	insertDelayRow(t, h, t12+10*min, "2607", "2", "L2", "0", "Parc Central", 15)

	// Non-Mataró agency row with colliding line_code L6 (e.g. FGC) must never leak.
	if _, err := h.run(
		`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed)
		 VALUES (?, 'FGC1', '6', 'L6', '0', 'FGC', 'fgc', 'Sarrià', 35, 1, 1)`,
		t12+15*min,
	); err != nil {
		t.Fatalf("insert fgc delay row: %v", err)
	}
	insertIncidentVisitRow(t, h, t12+15*min, "FGC1", "L6", "Sarrià", "fgc", 35)

	// 1) !hasVisits fallback (no Mataró stop_visits yet): worstBasis == "samples".
	resL1 := h.getDelayIncidents(O("lineCode", "L1", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	sumL1 := asObj(resL1.Get("summary"))
	if sumL1.Str("worstBasis") != "samples" {
		t.Fatalf("L1 without visits: worstBasis = %q, want samples", sumL1.Str("worstBasis"))
	}
	// Clean L1 samples >= 5: 2601@stops0[1](12), 2601@stops0[2](18), 2602@stops0[3](18), 2603@stops0[2](28) => 4 rows.
	if sumL1.Num("totalRecordedIncidents") != 4 {
		t.Errorf("L1 totalRecordedIncidents = %v, want 4", sumL1.Num("totalRecordedIncidents"))
	}
	if sumL1.Num("maxDelayMins") != 28 {
		t.Errorf("L1 maxDelayMins = %v, want 28", sumL1.Num("maxDelayMins"))
	}
	if sumL1.Num("maxCommercialDelayMins") != 18 {
		t.Errorf("L1 maxCommercialDelayMins = %v, want 18", sumL1.Num("maxCommercialDelayMins"))
	}
	if sumL1.Num("nonRealtimeSampleCount") != 1 {
		t.Errorf("L1 nonRealtimeSampleCount = %v, want 1", sumL1.Num("nonRealtimeSampleCount"))
	}
	if sumL1.Num("nonRealtimeSamplePct") != 25 {
		t.Errorf("L1 nonRealtimeSamplePct = %v, want 25", sumL1.Num("nonRealtimeSamplePct"))
	}
	if sumL1.Str("worstStop") != stops0[2] || sumL1.Num("worstStopCount") != 2 {
		t.Errorf("L1 fallback worstStop = (%q, %v), want (%q, 2)", sumL1.Str("worstStop"), sumL1.Num("worstStopCount"), stops0[2])
	}
	if sumL1.Str("worstHour") != "12:00" {
		t.Errorf("L1 fallback worstHour = %q, want 12:00", sumL1.Str("worstHour"))
	}
	// Verify tie-breaking order on topIncidents: 2601 (inserted first) before 2602 at delay=18, ts=t12+2m.
	topL1 := resL1.Arr("topIncidents")
	if len(topL1) != 2 {
		t.Fatalf("L1 topIncidents len = %d, want 2", len(topL1))
	}
	if asObj(topL1[0]).Str("vehicleId") != "2601" || asObj(topL1[1]).Str("vehicleId") != "2602" {
		t.Errorf("L1 tie-break order = [%s, %s], want [2601, 2602]",
			asObj(topL1[0]).Str("vehicleId"), asObj(topL1[1]).Str("vehicleId"))
	}
	if len(resL1.Arr("investigationIncidents")) != 1 {
		t.Errorf("L1 investigationIncidents len = %d, want 1", len(resL1.Arr("investigationIncidents")))
	}
	// Telemetry anomalies should include depot (2604), night (2605), and relink (2606).
	if len(resL1.Arr("telemetryAnomalies")) != 3 {
		t.Errorf("L1 telemetryAnomalies len = %d, want 3", len(resL1.Arr("telemetryAnomalies")))
	}

	// Numeric line code "1" must match "L1" identically.
	res1 := h.getDelayIncidents(O("lineCode", "1", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	if asObj(res1.Get("summary")).Num("totalRecordedIncidents") != 4 {
		t.Errorf("lineCode='1' totalRecordedIncidents = %v, want 4", asObj(res1.Get("summary")).Num("totalRecordedIncidents"))
	}

	// Single-line query for L6 must NOT see FGC's L6 row.
	resL6 := h.getDelayIncidents(O("lineCode", "L6", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	sumL6 := asObj(resL6.Get("summary"))
	if sumL6.Num("totalRecordedIncidents") != 0 || sumL6.Str("worstBasis") != "samples" {
		t.Errorf("L6 leaked non-Mataró data: total=%v worstBasis=%q", sumL6.Num("totalRecordedIncidents"), sumL6.Str("worstBasis"))
	}

	// All-line query sees L1 (4) + L2 (1) = 5 clean rows, excludes FGC L6.
	resAll := h.getDelayIncidents(O("lineCode", "ALL", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	if asObj(resAll.Get("summary")).Num("totalRecordedIncidents") != 5 {
		t.Errorf("ALL totalRecordedIncidents = %v, want 5", asObj(resAll.Get("summary")).Num("totalRecordedIncidents"))
	}

	// 2) hasVisits (< worstHourMinVisits fallback): insert 3 visits at 12:00 (2 late) and 5 visits at 14:00 (3 late).
	for i := 0; i < 3; i++ {
		d := 1.0
		if i < 2 {
			d = 8.0
		}
		insertIncidentVisitRow(t, h, t12+float64(i)*min, fmt.Sprintf("27%02d", i), "L1", stops0[1], "mataro", d)
	}
	for i := 0; i < 5; i++ {
		d := 1.0
		if i < 3 {
			d = 9.0
		}
		insertIncidentVisitRow(t, h, t14+float64(i)*min, fmt.Sprintf("28%02d", i), "L1", stops0[3], "mataro", d)
	}
	resVisitsLow := h.getDelayIncidents(O("lineCode", "L1", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	sumVL := asObj(resVisitsLow.Get("summary"))
	if sumVL.Str("worstBasis") != "visits" {
		t.Fatalf("worstBasis = %q, want visits", sumVL.Str("worstBasis"))
	}
	if sumVL.Str("worstStop") != stops0[3] || sumVL.Num("worstStopCount") != 3 {
		t.Errorf("visits worstStop = (%q, %v), want (%q, 3)", sumVL.Str("worstStop"), sumVL.Num("worstStopCount"), stops0[3])
	}
	if sumVL.Str("worstHour") != "14:00" || sumVL.Num("worstHourLatePct") != 60 {
		t.Errorf("visits low-volume worstHour = (%q, %v%%), want (14:00, 60%%)", sumVL.Str("worstHour"), sumVL.Num("worstHourLatePct"))
	}

	// 3) hasVisits (>= worstHourMinVisits preference): add 17 more on-time visits at 12:00 so hour 12 has 20 visits (2 late)
	// while hour 14 still has 5 visits (3 late). Hour 12 must now win because visits >= 20!
	for i := 3; i < worstHourMinVisits; i++ {
		insertIncidentVisitRow(t, h, t12+float64(i)*min, fmt.Sprintf("27%02d", i), "L1", stops0[1], "mataro", 0)
	}
	resVisitsQual := h.getDelayIncidents(O("lineCode", "L1", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	sumVQ := asObj(resVisitsQual.Get("summary"))
	if sumVQ.Str("worstHour") != "12:00" || sumVQ.Num("worstHourLatePct") != 10 {
		t.Errorf("visits qualified worstHour = (%q, %v%%), want (12:00, 10%%)", sumVQ.Str("worstHour"), sumVQ.Num("worstHourLatePct"))
	}
}

func TestDelayIncidentsExplainQueryPlan(t *testing.T) {
	h := newTestHistoryDB(t)
	stops0 := l1Stops(t, "0")
	t12 := testDayBaseMs(1, 12)
	insertDelayRow(t, h, t12, "2601", "1", "L1", "0", stops0[1], 12)
	insertIncidentVisitRow(t, h, t12, "2601", "L1", stops0[1], "mataro", 12)

	var delayScanSQL, visitGroupSQL string
	h.onQuery = func(q string) {
		if strings.Contains(q, "FROM delay_logs") && strings.Contains(q, "AND line_code IN (?, ?)") && strings.Contains(q, "ORDER BY timestamp DESC") {
			delayScanSQL = q
		}
		if strings.Contains(q, "FROM stop_visits") && strings.Contains(q, "GROUP BY stop_name, hourOfDay") {
			visitGroupSQL = q
		}
	}
	_ = h.getDelayIncidents(O("lineCode", "L1", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	h.onQuery = nil

	if delayScanSQL == "" {
		t.Fatal("failed to capture single-line delay_logs streaming query")
	}
	if visitGroupSQL == "" {
		t.Fatal("failed to capture single-line stop_visits grouped query")
	}

	rdr, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer rdr.close()

	cutoff := float64(nowMs()) - 168*3600*1000
	planRows, err := rdr.all("EXPLAIN QUERY PLAN "+delayScanSQL, cutoff, 5.0, "L1", "1")
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN delay_logs: %v", err)
	}
	var planLines []string
	for _, r := range planRows {
		planLines = append(planLines, r.Str("detail"))
	}
	planText := strings.Join(planLines, "\n")
	if !strings.Contains(planText, "idx_delay_line_time") {
		t.Errorf("single-line delay_logs query plan did not use idx_delay_line_time:\n%s", planText)
	}
	if strings.Contains(planText, "CORRELATED") {
		t.Errorf("single-line delay_logs query plan contains correlated subquery:\n%s", planText)
	}

	// Prepare temp.excluded_visits so EXPLAIN QUERY PLAN can resolve the subquery in visitGroupSQL.
	if err := rdr.exec("CREATE TEMP TABLE IF NOT EXISTS excluded_visits (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatalf("create temp excluded_visits: %v", err)
	}
	visitPlanRows, err := rdr.all("EXPLAIN QUERY PLAN "+visitGroupSQL, 5.0, cutoff, "L1", "1")
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN stop_visits: %v", err)
	}
	var visitPlanLines []string
	for _, r := range visitPlanRows {
		visitPlanLines = append(visitPlanLines, r.Str("detail"))
	}
	visitPlanText := strings.Join(visitPlanLines, "\n")
	if !strings.Contains(visitPlanText, "idx_visits_agency_line_time") {
		t.Errorf("single-line stop_visits query plan did not use idx_visits_agency_line_time:\n%s", visitPlanText)
	}
}

func TestDelayIncidentsSinglePassQueryCount(t *testing.T) {
	h := newTestHistoryDB(t)
	h.snapshotRetentionHours = 36
	seedLargeIncidentFixture(t, h, 20, 20)
	stops0 := l1Stops(t, "0")
	t12 := testDayBaseMs(1, 12)

	checkCounts := func(label string, lineCode string) {
		t.Helper()
		var directVisitSelects, totalVisitQueries, delayAnomalyUDFs, delayMadridTimeUDFs, delayRelinkSubqueries, delayStreamingScans int
		h.onQuery = func(q string) {
			if strings.Contains(q, "FROM stop_visits") {
				totalVisitQueries++
				if !strings.Contains(q, "INSERT INTO temp.excluded_visits") {
					directVisitSelects++
				}
			}
			if strings.Contains(q, "FROM delay_logs") {
				isTrajBatch := strings.Contains(q, "WHERE vehicle_id IN (") || strings.Contains(q, "WHERE line_code IN (")
				if !isTrajBatch && strings.Contains(q, "is_telemetry_anomaly(") {
					delayAnomalyUDFs++
				}
				if strings.Contains(q, "madrid_datetime(") || strings.Contains(q, "madrid_hour(") {
					delayMadridTimeUDFs++
				}
				if strings.Contains(q, "temp.relink_windows") {
					delayRelinkSubqueries++
				}
				// Count all delay_mins >= ? scans on delay_logs (excluding findBackwardLegsDB).
				if strings.Contains(q, "delay_mins >= ?") &&
					!strings.Contains(q, "ORDER BY vehicle_id, timestamp ASC") {
					delayStreamingScans++
				}
			}
		}
		_ = h.getDelayIncidents(O("lineCode", lineCode, "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
		h.onQuery = nil

		if directVisitSelects != 1 {
			t.Errorf("%s: direct stop_visits SELECT count = %d, want 1", label, directVisitSelects)
		}
		if totalVisitQueries > 2 {
			t.Errorf("%s: total stop_visits query count = %d, want <= 2", label, totalVisitQueries)
		}
		if delayAnomalyUDFs != 0 {
			t.Errorf("%s: delay_logs queries using SQL is_telemetry_anomaly = %d, want 0", label, delayAnomalyUDFs)
		}
		if delayMadridTimeUDFs != 0 {
			t.Errorf("%s: delay_logs queries using SQL madrid_datetime/madrid_hour = %d, want 0", label, delayMadridTimeUDFs)
		}
		if delayRelinkSubqueries != 0 {
			t.Errorf("%s: delay_logs queries using temp.relink_windows = %d, want 0", label, delayRelinkSubqueries)
		}
		if delayStreamingScans != 1 {
			t.Errorf("%s: delay_logs delay_mins >= ? scan count = %d, want 1", label, delayStreamingScans)
		}
	}

	// Without stop_visits (!hasVisits fallback path): still 1 stop_visits SELECT and 1 delay_logs streaming scan.
	checkCounts("no-visits/L1", "L1")
	checkCounts("no-visits/ALL", "ALL")

	// With stop_visits (hasVisits path): still 1 stop_visits SELECT and 1 delay_logs streaming scan.
	for i := 0; i < 25; i++ {
		insertIncidentVisitRow(t, h, t12+float64(i)*60*1000, fmt.Sprintf("29%02d", i), "L1", stops0[1], "mataro", float64(i%12))
	}
	checkCounts("with-visits/L1", "L1")
	checkCounts("with-visits/ALL", "ALL")
}

func TestSentinelDelaysExcludedFromIncidentsAndPhantoms(t *testing.T) {
	h := newTestHistoryDB(t)
	stops0 := l1Stops(t, "0")

	base := testDayBaseMs(1, 12)
	const min = 60 * 1000.0

	// 1) Vehicle-less commercial delay followed by -99 and -15 sentinel rows.
	//    Must NOT trigger fallback recovery ("recovered").
	tNoVeh := base
	insertDelayRow(t, h, tNoVeh, "", "1", "L1", "0", stops0[1], 12)
	insertDelayRow(t, h, tNoVeh+2*min, "", "1", "L1", "0", stops0[2], 13)
	insertDelayRow(t, h, tNoVeh+4*min, "", "1", "L1", "0", stops0[3], -99)
	insertDelayRow(t, h, tNoVeh+6*min, "", "1", "L1", "0", stops0[4], -15)

	// 2) Vehicle 2690: commercial delay followed by -99 and -15 sentinel rows.
	//    Must NOT trigger false trip_relink, trip_change, or recovered endings.
	tVeh99 := base + 30*min
	insertDelayRow(t, h, tVeh99, "2690", "1", "L1", "0", stops0[2], 12)
	insertDelayRow(t, h, tVeh99+2*min, "2690", "1", "L1", "0", stops0[3], 13)
	insertDelayRow(t, h, tVeh99+4*min, "2690", "1", "L1", "0", stops0[4], -99)
	insertDelayRow(t, h, tVeh99+6*min, "2690", "1", "L1", "0", stops0[5], -15)

	// 3) Vehicle 2691: commercial delay followed by exact-boundary -15 sentinel row.
	//    Must NOT trigger false trip_relink, trip_change, or recovered endings.
	tVeh15 := base + 60*min
	insertDelayRow(t, h, tVeh15, "2691", "1", "L1", "0", stops0[2], 8)
	insertDelayRow(t, h, tVeh15+2*min, "2691", "1", "L1", "0", stops0[3], 9)
	insertDelayRow(t, h, tVeh15+4*min, "2691", "1", "L1", "0", stops0[4], -15)

	// 4) Vehicle 2692: commercial delay followed by a valid early arrival (-2.0, > -15).
	//    Must still be retained and produce a genuine "recovered" ending.
	tValidEarly := base + 90*min
	insertDelayRow(t, h, tValidEarly, "2692", "1", "L1", "0", stops0[1], 6)
	insertDelayRow(t, h, tValidEarly+2*min, "2692", "1", "L1", "0", stops0[2], 6)
	insertDelayRow(t, h, tValidEarly+4*min, "2692", "1", "L1", "0", stops0[3], -2)

	// Verify phantom stretch detection sees zero trip_relinks from sentinel rows.
	sc := lineScope{
		since:        base - 3*3600*1000,
		until:        base + 3*3600*1000,
		lineWhereSQL: mataroAgencySQL + " AND (line_code = ? OR line_code = ?)",
		lineParams:   []any{"L1", "1"},
	}
	rdrPh, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	ph, err := rdrPh.findPhantomStretches(sc)
	rdrPh.close()
	if err != nil {
		t.Fatalf("findPhantomStretches: %v", err)
	}
	if len(ph.relinks) != 0 {
		t.Fatalf("expected 0 trip_relinks from sentinel rows, got %d: %s", len(ph.relinks), toJSON(ph.relinks))
	}

	// Verify getDelayIncidents keeps all 8 commercial delayed rows (4 incidents * 2 rows each)
	// and does not mark sentinel-followed incidents as recovered, trip_change, or relinked.
	res := h.getDelayIncidents(O("lineCode", "L1", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	summary := asObj(res.Get("summary"))
	if got := summary.Num("totalRecordedIncidents"); got != 8 {
		t.Fatalf("totalRecordedIncidents = %v, want 8 (sentinel rows must not suppress incidents via trip_relink)", got)
	}
	if got := summary.Num("tripRelinkEpisodes"); got != 0 {
		t.Fatalf("tripRelinkEpisodes = %v, want 0", got)
	}
	if edgeCases := listOf(res.Get("edgeCases")); len(edgeCases) != 0 {
		t.Fatalf("expected 0 edgeCases from sentinel rows, got %d: %s", len(edgeCases), toJSON(edgeCases))
	}

	if got := len(listOf(res.Get("topIncidents"))); got != 5 {
		t.Fatalf("expected 5 incidents in topIncidents (2 vehicle-less stops + 3 vehicles), got %d", got)
	}

	byVeh := map[string]*Obj{}
	for _, raw := range listOf(res.Get("incidentTrips")) {
		inc := asObj(raw)
		byVeh[jsString(inc.Get("vehicleId"))] = inc
	}
	if len(byVeh) != 4 {
		t.Fatalf("expected 4 incidents in incidentTrips, got %d", len(byVeh))
	}

	// Vehicle-less incident must not be marked recovered by sentinel fallback rows.
	noVehInc := byVeh[""]
	if noVehInc == nil {
		t.Fatal("missing vehicle-less incident")
	}
	if er := jsString(noVehInc.Get("endReason")); er == "recovered" || er == "trip_change" {
		t.Errorf("vehicle-less incident endReason = %q, must not be recovered or trip_change", er)
	}
	for _, p := range listOf(noVehInc.Get("stopProgression")) {
		if d := asObj(p).Num("delayMins"); d <= validDelayMin {
			t.Errorf("vehicle-less stopProgression leaked sentinel delay %v", d)
		}
	}

	// Vehicle 2690 (-99 and -15 sentinels) and 2691 (-15 sentinel) must end as signal_lost,
	// not recovered or trip_change, and must not leak sentinel rows into stopProgression.
	for _, vid := range []string{"2690", "2691"} {
		inc := byVeh[vid]
		if inc == nil {
			t.Fatalf("missing incident for vehicle %s", vid)
		}
		if er := jsString(inc.Get("endReason")); er != "signal_lost" {
			t.Errorf("vehicle %s endReason = %q, want signal_lost (sentinels must not trigger recovered/trip_change)", vid, er)
		}
		if inc.Get("nextTrip") != nil {
			t.Errorf("vehicle %s nextTrip = %v, want nil", vid, inc.Get("nextTrip"))
		}
		prog := listOf(inc.Get("stopProgression"))
		if len(prog) != 2 {
			t.Errorf("vehicle %s stopProgression len = %d, want 2", vid, len(prog))
		}
		for _, p := range prog {
			if d := asObj(p).Num("delayMins"); d <= validDelayMin {
				t.Errorf("vehicle %s stopProgression leaked sentinel delay %v", vid, d)
			}
		}
	}

	// Vehicle 2692 (valid early -2.0) must still recover normally.
	earlyInc := byVeh["2692"]
	if earlyInc == nil {
		t.Fatal("missing incident for vehicle 2692")
	}
	if er := jsString(earlyInc.Get("endReason")); er != "recovered" {
		t.Errorf("vehicle 2692 (valid early -2.0) endReason = %q, want recovered", er)
	}
	if prog := listOf(earlyInc.Get("stopProgression")); len(prog) != 3 {
		t.Errorf("vehicle 2692 stopProgression len = %d, want 3", len(prog))
	}

	// Verify buildVehicleTrajectoryFromRows directly produces signal_lost for the valid rows of 2690.
	traj := buildVehicleTrajectoryFromRows(&incTrack{
		vehicleID: "2690",
		lineCode:  "L1",
		direction: "0",
		firstTs:   tVeh99,
		lastTs:    tVeh99 + 2*min,
		lastStop:  stops0[3],
		lastDelay: 13.0,
	}, 5.0, []trajRow{
		{lineCode: "L1", stopName: stops0[2], delayMins: 12.0, direction: "0", timestamp: tVeh99, ts: tVeh99},
		{lineCode: "L1", stopName: stops0[3], delayMins: 13.0, direction: "0", timestamp: tVeh99 + 2*min, ts: tVeh99 + 2*min},
	}, scheduleStopIndex())
	if er := jsString(traj.endReason); er != "signal_lost" {
		t.Errorf("direct buildVehicleTrajectoryFromRows endReason = %q, want signal_lost", er)
	}
	if len(traj.progression) != 2 {
		t.Errorf("direct buildVehicleTrajectoryFromRows progression len = %d, want 2", len(traj.progression))
	}

	// Verify in-memory groupSamples / findTripRelinks excludes <= -15 sentinels
	// while retaining valid early samples (> -15, e.g. -14.9).
	inMemSamples := []*Obj{
		O("vehicleId", "2690", "lineCode", "L1", "direction", "0", "stopName", stops0[2], "delayMins", 12.0, "timestamp", tVeh99),
		O("vehicleId", "2690", "lineCode", "L1", "direction", "0", "stopName", stops0[3], "delayMins", 13.0, "timestamp", tVeh99+2*min),
		O("vehicleId", "2690", "lineCode", "L1", "direction", "0", "stopName", stops0[4], "delayMins", -99.0, "timestamp", tVeh99+4*min),
		O("vehicleId", "2690", "lineCode", "L1", "direction", "0", "stopName", stops0[5], "delayMins", -15.0, "timestamp", tVeh99+6*min),
	}
	if got := findTripRelinks(inMemSamples, scheduleStopIndex()); len(got) != 0 {
		t.Errorf("in-memory findTripRelinks produced %d relinks from sentinel rows, want 0", len(got))
	}
	grouped := groupSamples([]*Obj{
		O("vehicleId", "2699", "delayMins", -99.0, "timestamp", base),
		O("vehicleId", "2699", "delayMins", -15.0, "timestamp", base+min),
		O("vehicleId", "2699", "delayMins", -14.9, "timestamp", base+2*min),
	}, func(s *Obj, ts, delay float64) *Obj {
		return O("timestamp", ts, "delayMins", delay)
	})
	if len(grouped) != 1 || len(grouped[0].list) != 1 || grouped[0].list[0].Num("delayMins") != -14.9 {
		t.Errorf("groupSamples boundary mismatch: got %d groups (want 1 sample with delay -14.9)", len(grouped))
	}
}

func TestInspectDelayIncidentFiltersSentinelDelays(t *testing.T) {
	h := newTestHistoryDB(t)
	stops0 := l1Stops(t, "0")
	if len(stops0) < 7 {
		t.Fatalf("expected >= 7 stops on L1 dir 0, got %d", len(stops0))
	}

	base := testDayBaseMs(1, 10)
	const min = 60 * 1000.0

	// Vehicle 2710: sustained delayed run (+8, +9, +10, +10) with preceding -99 and -15 sentinel rows.
	tSustained := base
	insertDelayRow(t, h, tSustained-6*min, "2710", "1", "L1", "0", stops0[0], -99)
	insertDelayRow(t, h, tSustained-4*min, "2710", "1", "L1", "0", stops0[1], -15)
	insertDelayRow(t, h, tSustained, "2710", "1", "L1", "0", stops0[2], 8)
	insertDelayRow(t, h, tSustained+2*min, "2710", "1", "L1", "0", stops0[3], 9)
	insertDelayRow(t, h, tSustained+4*min, "2710", "1", "L1", "0", stops0[4], 10)
	insertDelayRow(t, h, tSustained+6*min, "2710", "1", "L1", "0", stops0[5], 10)

	res := h.inspectDelayIncident(O(
		"lineCode", "L1",
		"vehicleId", "2710",
		"stopName", stops0[4],
		"at", tSustained+4*min,
		"windowMins", 60.0,
		"minDelay", 5.0,
	))
	if !truthy(res.Get("found")) {
		t.Fatalf("expected inspectDelayIncident found=true, got %s", toJSON(res))
	}
	ep := asObj(res.Get("episode"))
	run := asObj(ep.Get("run"))
	if run == nil {
		t.Fatalf("expected non-nil episode.run, got %s", toJSON(ep))
	}
	stops := listOf(run.Get("stops"))
	if len(stops) != 4 {
		t.Fatalf("vehicle 2710 run.stops len = %d, want 4 (sentinels -99/-15 must be excluded): %s", len(stops), toJSON(stops))
	}
	for _, raw := range stops {
		if d := asObj(raw).Num("delayMins"); d <= validDelayMin {
			t.Errorf("vehicle 2710 run.stops leaked sentinel delay %v", d)
		}
	}
	summary := asObj(run.Get("summary"))
	if got := summary.Str("pattern"); got != "sustained" {
		t.Errorf("vehicle 2710 run.summary.pattern = %q, want sustained", got)
	}
	if got := summary.Num("stopCount"); got != 4 {
		t.Errorf("vehicle 2710 run.summary.stopCount = %v, want 4", got)
	}
	if got := summary.Num("minDelay"); got != 8 {
		t.Errorf("vehicle 2710 run.summary.minDelay = %v, want 8", got)
	}
	if origin := asObj(run.Get("origin")); origin != nil {
		if origin.Get("onTime") != nil {
			t.Errorf("vehicle 2710 origin.onTime = %s, want nil", toJSON(origin.Get("onTime")))
		}
		if evs := listOf(origin.Get("events")); len(evs) != 0 {
			t.Errorf("vehicle 2710 origin.events len = %d, want 0: %s", len(evs), toJSON(evs))
		}
	}

	// Vehicle 2711: valid early arrivals (-14.9, -2) must stay included while -99 and -15 are dropped.
	tEarly := base + 60*min
	insertDelayRow(t, h, tEarly-8*min, "2711", "1", "L1", "0", stops0[0], -99)
	insertDelayRow(t, h, tEarly-6*min, "2711", "1", "L1", "0", stops0[1], -15)
	insertDelayRow(t, h, tEarly-4*min, "2711", "1", "L1", "0", stops0[2], -14.9)
	insertDelayRow(t, h, tEarly-2*min, "2711", "1", "L1", "0", stops0[3], -2)
	insertDelayRow(t, h, tEarly, "2711", "1", "L1", "0", stops0[4], 8)
	insertDelayRow(t, h, tEarly+2*min, "2711", "1", "L1", "0", stops0[5], 9)

	resEarly := h.inspectDelayIncident(O(
		"lineCode", "L1",
		"vehicleId", "2711",
		"stopName", stops0[4],
		"at", tEarly,
		"windowMins", 60.0,
		"minDelay", 5.0,
	))
	if !truthy(resEarly.Get("found")) {
		t.Fatalf("expected vehicle 2711 found=true, got %s", toJSON(resEarly))
	}
	earlyStops := listOf(asObj(asObj(resEarly.Get("episode")).Get("run")).Get("stops"))
	if len(earlyStops) != 4 {
		t.Fatalf("vehicle 2711 run.stops len = %d, want 4 (-14.9, -2, 8, 9): %s", len(earlyStops), toJSON(earlyStops))
	}
	wantEarlyDelays := []float64{-14.9, -2, 8, 9}
	for i, want := range wantEarlyDelays {
		if got := asObj(earlyStops[i]).Num("delayMins"); got != want {
			t.Errorf("vehicle 2711 stops[%d].delayMins = %v, want %v", i, got, want)
		}
	}

	// Vehicle 2712: only sentinel rows outside the clicked single-stop episode.
	// Clicked episode must still return an accurate run without fabricated origin events.
	tOnlySentinels := base + 120*min
	insertDelayRow(t, h, tOnlySentinels-10*min, "2712", "1", "L1", "0", stops0[1], -99)
	insertDelayRow(t, h, tOnlySentinels-5*min, "2712", "1", "L1", "0", stops0[2], -15)
	insertDelayRow(t, h, tOnlySentinels, "2712", "1", "L1", "0", stops0[3], 9)
	insertDelayRow(t, h, tOnlySentinels+5*min, "2712", "1", "L1", "0", stops0[4], -15)

	resOnly := h.inspectDelayIncident(O(
		"lineCode", "L1",
		"vehicleId", "2712",
		"stopName", stops0[3],
		"at", tOnlySentinels,
		"windowMins", 60.0,
		"minDelay", 5.0,
	))
	if !truthy(resOnly.Get("found")) {
		t.Fatalf("expected vehicle 2712 found=true, got %s", toJSON(resOnly))
	}
	onlyRun := asObj(asObj(resOnly.Get("episode")).Get("run"))
	onlyStops := listOf(onlyRun.Get("stops"))
	if len(onlyStops) != 1 || asObj(onlyStops[0]).Num("delayMins") != 9 {
		t.Fatalf("vehicle 2712 run.stops = %s, want single stop with delayMins=9", toJSON(onlyStops))
	}
	if got := asObj(onlyRun.Get("summary")).Str("pattern"); got != "isolated" {
		t.Errorf("vehicle 2712 run.summary.pattern = %q, want isolated", got)
	}
	if origin := asObj(onlyRun.Get("origin")); origin != nil {
		if origin.Get("onTime") != nil {
			t.Errorf("vehicle 2712 origin.onTime = %s, want nil", toJSON(origin.Get("onTime")))
		}
		if evs := listOf(origin.Get("events")); len(evs) != 0 {
			t.Errorf("vehicle 2712 origin.events len = %d, want 0: %s", len(evs), toJSON(evs))
		}
	}
}

func BenchmarkDelayIncidents_AllLines7d(b *testing.B) {
	b.Setenv("DB_PATH", b.TempDir()+"/bench_all_7d.db")
	h := newHistoryDB()
	if !h.init() {
		b.Fatal("HistoryDB init failed")
	}
	b.Cleanup(func() { h.close() })
	h.snapshotRetentionHours = 36
	ensureIncidentTestSchedules(b)

	lines := []struct{ id, code string }{
		{"1", "L1"}, {"2", "L2"}, {"3", "L3"}, {"4", "L4"},
		{"5", "L5"}, {"6", "L6"}, {"7", "L7"}, {"8", "L8"},
	}
	const min = 60 * 1000.0
	if err := h.withTx(func() error {
		for day := 1; day <= 6; day++ {
			base := testDayBaseMs(day, 8)
			for li, ln := range lines {
				for hOff := 0; hOff < 10; hOff++ {
					veh := fmt.Sprintf("5%d%02d", li, hOff)
					t0 := base + float64(hOff)*60*min
					for s := 0; s < 4; s++ {
						d := float64(5 + (day+li+hOff+s)%24)
						if _, err := h.run(
							`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed)
							 VALUES (?, ?, ?, ?, '0', 'Mataró Bus', 'mataro', ?, ?, 1, 1)`,
							t0+float64(s)*3*min, veh, ln.id, ln.code, fmt.Sprintf("Stop_%s_%d", ln.code, s), d,
						); err != nil {
							return err
						}
						if _, err := h.run(
							`INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, agency_id)
							 VALUES (?, ?, '0', ?, ?, ?, ?, 1, 1, 'mataro')`,
							veh, ln.code, fmt.Sprintf("Stop_%s_%d", ln.code, s), t0+float64(s)*3*min-30*1000, t0+float64(s)*3*min, d,
						); err != nil {
							return err
						}
					}
				}
			}
		}
		return nil
	}); err != nil {
		b.Fatalf("seed all-line 7d fixture: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = h.getDelayIncidents(O("lineCode", "ALL", "hours", 168.0, "limit", 20.0, "minDelay", 5.0))
	}
}

func TestIncidentsShell(t *testing.T) {
	fullOnlySummaryKeys := []string{
		"trajectorySamplesTruncated",
		"maintenanceCount",
		"investigationCount",
		"tripRelinkEpisodes",
		"deadheadReturns",
		"delayJumps",
		"backwardLegs",
	}

	cases := []struct {
		name         string
		lineCode     any
		hours        any
		minDelay     any
		full         bool
		wantLine     string
		wantHours    float64
		wantMinDelay float64
		wantFirstKey string
		wantNextKey  string
	}{
		{
			name:         "full_true_nil_defaults",
			lineCode:     nil,
			hours:        nil,
			minDelay:     nil,
			full:         true,
			wantLine:     "ALL",
			wantHours:    168,
			wantMinDelay: 5,
			wantFirstKey: "topIncidents",
			wantNextKey:  "investigationIncidents",
		},
		{
			name:         "full_false_explicit_values",
			lineCode:     "l3",
			hours:        48.0,
			minDelay:     10.0,
			full:         false,
			wantLine:     "L3",
			wantHours:    48,
			wantMinDelay: 10,
			wantFirstKey: "investigationIncidents",
			wantNextKey:  "topIncidents",
		},
		{
			name:         "full_true_zero_and_nan_fallbacks",
			lineCode:     "",
			hours:        0.0,
			minDelay:     math.NaN(),
			full:         true,
			wantLine:     "ALL",
			wantHours:    168,
			wantMinDelay: 5,
			wantFirstKey: "topIncidents",
			wantNextKey:  "investigationIncidents",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := incidentsShell(tc.lineCode, tc.hours, tc.minDelay, tc.full)
			if got.Str("lineCode") != tc.wantLine {
				t.Errorf("lineCode = %q, want %q", got.Str("lineCode"), tc.wantLine)
			}
			if got.Num("hoursAnalyzed") != tc.wantHours {
				t.Errorf("hoursAnalyzed = %v, want %v", got.Num("hoursAnalyzed"), tc.wantHours)
			}
			if got.Num("minDelayThreshold") != tc.wantMinDelay {
				t.Errorf("minDelayThreshold = %v, want %v", got.Num("minDelayThreshold"), tc.wantMinDelay)
			}

			summary := asObj(got.Get("summary"))
			if summary == nil {
				t.Fatal("summary is nil")
			}
			if summary.Get("maxDelayMins") != nil || summary.Get("maxCommercialDelayMins") != nil {
				t.Errorf("expected nil maxDelay fields, got %v / %v", summary.Get("maxDelayMins"), summary.Get("maxCommercialDelayMins"))
			}
			if summary.Get("maxDelayIsFromInvestigationTier") != false {
				t.Errorf("maxDelayIsFromInvestigationTier = %v, want false", summary.Get("maxDelayIsFromInvestigationTier"))
			}
			if summary.Str("worstStop") != "Cap" || summary.Str("worstHour") != "--:00" || summary.Str("worstHourTag") != "" {
				t.Errorf("unexpected worst stop/hour defaults: %s", toJSON(summary))
			}
			for _, k := range []string{"totalRecordedIncidents", "rawSamplesOverThreshold", "listedCommercialEpisodes", "commercialEpisodeLimit", "worstStopCount", "movingCount", "stationaryCount", "movingPct"} {
				if summary.Num(k) != 0 {
					t.Errorf("summary[%q] = %v, want 0", k, summary.Num(k))
				}
			}

			for _, k := range fullOnlySummaryKeys {
				v := summary.Get(k)
				if tc.full {
					if isUndef(v) {
						t.Errorf("full=true missing summary key %q", k)
					}
					if k == "trajectorySamplesTruncated" && v != false {
						t.Errorf("trajectorySamplesTruncated = %v, want false", v)
					} else if k != "trajectorySamplesTruncated" && v != 0.0 {
						t.Errorf("summary[%q] = %v, want 0", k, v)
					}
				} else if !isUndef(v) {
					t.Errorf("full=false should omit summary key %q, got %v", k, v)
				}
			}

			for _, arrKey := range []string{"topIncidents", "investigationIncidents", "telemetryAnomalies", "incidentTrips"} {
				arr, ok := got.Get(arrKey).([]any)
				if !ok || len(arr) != 0 {
					t.Errorf("got[%q] = %#v, want empty []any", arrKey, got.Get(arrKey))
				}
			}

			// Verify key order between topIncidents and investigationIncidents.
			firstIdx, nextIdx := -1, -1
			for i, kv := range got.kvs {
				if kv.k == tc.wantFirstKey {
					firstIdx = i
				}
				if kv.k == tc.wantNextKey {
					nextIdx = i
				}
			}
			if firstIdx < 0 || nextIdx < 0 || firstIdx >= nextIdx {
				t.Errorf("expected key %q before %q, got indices %d and %d", tc.wantFirstKey, tc.wantNextKey, firstIdx, nextIdx)
			}
		})
	}
}

func assertDataQualityEqual(t *testing.T, label string, got, want *Obj) {
	t.Helper()
	for _, k := range []string{"totalRawRows", "rowsWithoutVehicleId", "rowsWithoutProvenance", "distinctEpisodes", "episodeGapMinutes"} {
		if got.Num(k) != want.Num(k) {
			t.Errorf("%s: dataQuality.%s = %v, want %v", label, k, got.Num(k), want.Num(k))
		}
	}
	for _, k := range []string{"episodesNote", "feedTailCap"} {
		if got.Str(k) != want.Str(k) {
			t.Errorf("%s: dataQuality.%s = %q, want %q", label, k, got.Str(k), want.Str(k))
		}
	}
}

func TestDelayIncidentsDataQualityParity(t *testing.T) {
	h := newTestHistoryDB(t)
	ensureIncidentTestSchedules(t)

	rdr, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer rdr.close()

	// 1) Empty window parity for ALL and single-line.
	for _, line := range []string{"ALL", "L1"} {
		inc := h.getDelayIncidents(O("lineCode", line, "hours", 2.0, "limit", 20.0, "minDelay", 5.0))
		gotDQ := asObj(asObj(inc.Get("summary")).Get("dataQuality"))
		wantDQ := rdr.delayDataQuality(2.0, line, 5.0)
		assertDataQualityEqual(t, "empty/"+line, gotDQ, wantDQ)
		if gotDQ.Num("totalRawRows") != 0 || gotDQ.Num("distinctEpisodes") != 0 {
			t.Errorf("empty/%s: expected 0 rows and 0 episodes, got %s", line, toJSON(gotDQ))
		}
	}

	now := float64(nowMs())
	base := now - 30*60*1000
	const min = 60 * 1000.0

	insertFull := func(ts float64, veh, lineID, lineCode, agencyID, stopName string, delay float64, schedTime, actualTime any) {
		t.Helper()
		if _, err := h.run(
			`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed, scheduled_time, actual_time)
			 VALUES (?, ?, ?, ?, '0', 'Mataró Bus', ?, ?, ?, 1, 1, ?, ?)`,
			ts, veh, lineID, lineCode, agencyID, stopName, delay, schedTime, actualTime,
		); err != nil {
			t.Fatalf("insert delay_logs: %v", err)
		}
	}

	// Exact episodeGapMs boundary (same episode) + episodeGapMs+1 (new episode) + equal timestamps (same episode).
	insertFull(base+0*min, "3100", "1", "L1", "mataro", "Rodalies", 7, "10:00", "10:07")
	insertFull(base+0*min, "3100", "1", "L1", "mataro", "Rodalies", 8, "10:00", "10:08")                 // equal timestamp -> same episode
	insertFull(base+0*min+episodeGapMs, "3100", "1", "L1", "mataro", "Pl. Tereses", 9, "10:05", "10:14") // exact boundary -> same episode
	insertFull(base+0*min+2*episodeGapMs+1, "3100", "1", "L1", "mataro", "La Rambla", 6, "", "10:16")    // > gap -> new episode, missing scheduled_time

	// Missing vehicle_id (empty string and SQL NULL) and missing provenance (empty actual_time and NULL).
	insertFull(base+1*min, "", "1", "L1", "mataro", "Pl. Tereses", 6, "10:01", "")
	if _, err := h.run(
		`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed, scheduled_time, actual_time)
		 VALUES (?, NULL, '1', 'L1', '0', 'Mataró Bus', 'mataro', 'Pl. Tereses', 6, 1, 1, NULL, NULL)`,
		base+2*min,
	); err != nil {
		t.Fatalf("insert NULL vehicle_id row: %v", err)
	}

	// Second line (L2) with complete provenance and an equal-timestamp pair without vehicle_id.
	insertFull(base+3*min, "3200", "2", "L2", "mataro", "Parc Central", 10, "10:03", "10:13")
	insertFull(base+4*min, "", "2", "L2", "mataro", "Hospital", 7, "10:04", "10:11")
	insertFull(base+4*min, "", "2", "L2", "mataro", "Hospital", 8, "10:04", "10:12")

	// Sub-threshold and sentinel rows must be excluded.
	insertFull(base+5*min, "3300", "1", "L1", "mataro", "Rodalies", 4.5, "10:05", "10:09")
	insertFull(base+5*min, "3301", "1", "L1", "mataro", "Rodalies", -20.0, "10:05", "09:45")

	for _, line := range []string{"ALL", "L1", "L2"} {
		inc := h.getDelayIncidents(O("lineCode", line, "hours", 2.0, "limit", 20.0, "minDelay", 5.0))
		gotDQ := asObj(asObj(inc.Get("summary")).Get("dataQuality"))
		wantDQ := rdr.delayDataQuality(2.0, line, 5.0)
		assertDataQualityEqual(t, "populated/"+line, gotDQ, wantDQ)
	}

	// Verify exact expected counts for ALL:
	//   L1: 3100 (4 rows, 2 eps, 1 noProv), noVeh@Pl.Tereses (2 rows within 1 min -> 1 ep, 2 noVeh, 2 noProv) => 6 rows, 3 eps, 2 noVeh, 3 noProv
	//   L2: 3200 (1 row, 1 ep), noVeh@Hospital (2 equal-ts rows -> 1 ep, 2 noVeh) => 3 rows, 2 eps, 2 noVeh, 0 noProv
	//   ALL: 9 rows, 5 eps, 4 noVeh, 3 noProv.
	incAll := h.getDelayIncidents(O("lineCode", "ALL", "hours", 2.0, "limit", 20.0, "minDelay", 5.0))
	dqAll := asObj(asObj(incAll.Get("summary")).Get("dataQuality"))
	if dqAll.Num("totalRawRows") != 9 || dqAll.Num("distinctEpisodes") != 5 ||
		dqAll.Num("rowsWithoutVehicleId") != 4 || dqAll.Num("rowsWithoutProvenance") != 3 {
		t.Errorf("ALL unexpected counts: %s", toJSON(dqAll))
	}

	// Cross-agency row on L1 must be excluded from single-line Mataró-scoped delayIncidents.
	insertFull(base+6*min, "9900", "1", "L1", "tmb", "Pl. Catalunya", 12, "10:06", "10:18")
	incL1 := h.getDelayIncidents(O("lineCode", "L1", "hours", 2.0, "limit", 20.0, "minDelay", 5.0))
	dqL1 := asObj(asObj(incL1.Get("summary")).Get("dataQuality"))
	if dqL1.Num("totalRawRows") != 6 || dqL1.Num("distinctEpisodes") != 3 {
		t.Errorf("L1 single-line must exclude non-mataro rows: got rows=%v eps=%v, want 6/3",
			dqL1.Num("totalRawRows"), dqL1.Num("distinctEpisodes"))
	}
}

func TestDelayIncidentsTrajectoryTruncationBoundary(t *testing.T) {
	h := newTestHistoryDB(t)
	ensureIncidentTestSchedules(t)

	now := float64(nowMs())
	base := now - 20*60*1000

	// Insert exactly 30,000 qualifying rows in a single recursive CTE statement.
	if _, err := h.run(
		`WITH RECURSIVE cnt(x) AS (
		   SELECT 0
		   UNION ALL
		   SELECT x + 1 FROM cnt WHERE x < 29999
		 )
		 INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed, scheduled_time, actual_time)
		 SELECT ? + x * 10, '4001', '1', 'L1', '0', 'Mataró Bus', 'mataro', 'Rodalies', 6, 1, 1, '10:00', '10:06'
		 FROM cnt`,
		base,
	); err != nil {
		t.Fatalf("seed 30000 rows: %v", err)
	}

	rdr, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer rdr.close()

	inc30k := h.getDelayIncidents(O("lineCode", "L1", "hours", 2.0, "limit", 20.0, "minDelay", 5.0))
	sum30k := asObj(inc30k.Get("summary"))
	if sum30k.Get("trajectorySamplesTruncated") != false {
		t.Errorf("30000 rows: trajectorySamplesTruncated = %v, want false", sum30k.Get("trajectorySamplesTruncated"))
	}
	dq30k := asObj(sum30k.Get("dataQuality"))
	assertDataQualityEqual(t, "30000/L1", dq30k, rdr.delayDataQuality(2.0, "L1", 5.0))
	if dq30k.Num("totalRawRows") != 30000 {
		t.Errorf("30000 rows: dataQuality.totalRawRows = %v, want 30000", dq30k.Num("totalRawRows"))
	}

	// Add the 30,001st row: trajectorySamplesTruncated flips to true, while
	// dataQuality still counts all 30,001 rows.
	if _, err := h.run(
		`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, is_realtime, is_delayed, scheduled_time, actual_time)
		 VALUES (?, '4001', '1', 'L1', '0', 'Mataró Bus', 'mataro', 'Rodalies', 6, 1, 1, '10:00', '10:06')`,
		base+30000*10,
	); err != nil {
		t.Fatalf("insert 30001st row: %v", err)
	}

	inc30k1 := h.getDelayIncidents(O("lineCode", "L1", "hours", 2.0, "limit", 20.0, "minDelay", 5.0))
	sum30k1 := asObj(inc30k1.Get("summary"))
	if sum30k1.Get("trajectorySamplesTruncated") != true {
		t.Errorf("30001 rows: trajectorySamplesTruncated = %v, want true", sum30k1.Get("trajectorySamplesTruncated"))
	}
	dq30k1 := asObj(sum30k1.Get("dataQuality"))
	assertDataQualityEqual(t, "30001/L1", dq30k1, rdr.delayDataQuality(2.0, "L1", 5.0))
	if dq30k1.Num("totalRawRows") != 30001 {
		t.Errorf("30001 rows: dataQuality.totalRawRows = %v, want 30001", dq30k1.Num("totalRawRows"))
	}
}
