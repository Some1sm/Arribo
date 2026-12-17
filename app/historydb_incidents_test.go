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
				want := relinkCovering(relinks, vid, lc, ts)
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
	dqAll := h.delayDataQuality(1.0, "ALL", 5.0)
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
		dq := h.delayDataQuality(1.0, tc.line, 5.0)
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
	dqHigh := h.delayDataQuality(1.0, "ALL", 7.0)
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
	dqClamped := h.delayDataQuality(1.0, "ALL", -30.0)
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
		_ = relinkCovering(list, "2609", "L1", float64((i%200)*10000+1000))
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
	ph, err := h.findPhantomStretches(sc)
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
	ph, err := h.findPhantomStretches(sc)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = h.buildEdgeCases(ph.relinks, ph.deadheads, ph.jumps, ph.backs, nil)
	}
}
