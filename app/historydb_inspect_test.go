package main

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openInspectTestDB(t *testing.T) *HistoryDB {
	t.Helper()
	dataDir := filepath.Join("..", "src", "data")
	if err := loadSchedules(
		filepath.Join(dataDir, "mataro_schedules.seasons.json"),
		filepath.Join(dataDir, "mataro_schedules.json"),
	); err != nil {
		t.Fatalf("loadSchedules failed: %v", err)
	}
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "inspect.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("HistoryDB.init failed")
	}
	t.Cleanup(func() { h.close() })
	return h
}

type inspectDelayRow struct {
	vehicleID     string
	lineID        string
	lineCode      string
	direction     string
	stopID        string
	stopName      string
	delayMins     float64
	ts            float64
	scheduledTime string
	actualTime    string
	timesSource   string
	isRealtime    int
}

func insertInspectDelayLog(t *testing.T, h *HistoryDB, r inspectDelayRow) {
	t.Helper()
	if r.lineID == "" && strings.HasPrefix(r.lineCode, "L") {
		r.lineID = strings.TrimPrefix(r.lineCode, "L")
	}
	if r.stopID == "" {
		r.stopID = "S_" + r.stopName
	}
	isDelayed := 0
	if r.delayMins > 3 {
		isDelayed = 1
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	_, err := h.run(`
		INSERT INTO delay_logs
		  (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time,
		   is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
		VALUES (?, ?, ?, 'Mataró Bus', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'mataro', 'bus')`,
		r.vehicleID, r.lineID, r.lineCode, r.stopID, r.stopName, r.delayMins,
		r.scheduledTime, r.actualTime, r.isRealtime, isDelayed, r.ts, r.direction, r.timesSource, r.ts)
	if err != nil {
		t.Fatalf("insert delay_logs: %v", err)
	}
}

func insertInspectSnapshot(t *testing.T, h *HistoryDB, vehicleID, lineCode string, ts float64) {
	t.Helper()
	lineID := strings.TrimPrefix(lineCode, "L")
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	_, err := h.run(`
		INSERT INTO vehicle_snapshots
		  (vehicle_id, line_id, line_code, agency, lat, lon, speed_kmh, bearing, delay_mins, is_realtime, status, timestamp, agency_id, mode)
		VALUES (?, ?, ?, 'Mataró Bus', 41.54, 2.44, 25, 90, 8, 1, 'active', ?, 'mataro', 'bus')`,
		vehicleID, lineID, lineCode, ts)
	if err != nil {
		t.Fatalf("insert vehicle_snapshots: %v", err)
	}
}

func uniqueDirectionStops(t *testing.T, lineCode, dir string) []string {
	t.Helper()
	raw := directionStopNames(lineCode, dir)
	idxFn := scheduleStopIndex()
	var out []string
	for _, x := range raw {
		name := jsString(x)
		pos := idxFn(lineCode, dir, name)
		if pos != nil && len(pos.Indexes) == 1 {
			out = append(out, name)
		}
	}
	if len(out) < 12 {
		t.Fatalf("expected >= 12 unique stops for %s dir %s, got %d", lineCode, dir, len(out))
	}
	return out
}

func TestInspectIncidentVerdicts(t *testing.T) {
	loadTestSchedules(t)
	// Fixed weekday noon in Europe/Madrid (inside revenue service hours, post-2026-09-19).
	base := float64(time.Date(2026, 11, 10, 12, 0, 0, 0, madrid).UnixMilli())
	const minMs = 60_000.0

	t.Run("deadhead_return", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		dir0 := directionStopNames("L1", "0")
		dir1 := directionStopNames("L1", "1")
		if len(dir0) < 12 || len(dir1) < 2 {
			t.Fatalf("unexpected L1 stop counts: dir0=%d dir1=%d", len(dir0), len(dir1))
		}
		farIdx := len(dir0) - 2
		// Run 1 (dir 0): 3+ distinct stops advancing past half the route.
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2675", lineCode: "L1", direction: "0", stopName: jsString(dir0[0]), delayMins: 12, ts: base, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2675", lineCode: "L1", direction: "0", stopName: jsString(dir0[4]), delayMins: 14, ts: base + 3*minMs, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2675", lineCode: "L1", direction: "0", stopName: jsString(dir0[farIdx]), delayMins: 16, ts: base + 6*minMs, isRealtime: 1})

		// Phantom sample on opposite direction (dir 1) between runs.
		phantomTs := base + 8*minMs
		phantomStop := jsString(dir1[1])
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2675", lineCode: "L1", direction: "1", stopName: phantomStop, delayMins: 28, ts: phantomTs, isRealtime: 1})

		// Run 2 (dir 0): fast restart at index 0, 1, 2 well under 0.6 * oppositeTripMinutes.
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2675", lineCode: "L1", direction: "0", stopName: jsString(dir0[0]), delayMins: 2, ts: base + 11*minMs, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2675", lineCode: "L1", direction: "0", stopName: jsString(dir0[1]), delayMins: 2, ts: base + 12*minMs, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2675", lineCode: "L1", direction: "0", stopName: jsString(dir0[2]), delayMins: 1, ts: base + 13*minMs, isRealtime: 1})

		res := h.inspectDelayIncident(O("lineCode", "L1", "stopName", phantomStop, "vehicleId", "2675", "at", phantomTs, "windowMins", 60.0, "minDelay", 5.0))
		if !truthy(res.Get("found")) {
			t.Fatalf("expected found=true, got %s", toJSON(res))
		}
		ep := asObj(res.Get("episode"))
		if ep.Str("verdict") != "deadhead_return" {
			t.Fatalf("verdict = %q, want deadhead_return (label=%q)", ep.Str("verdict"), ep.Str("verdictLabel"))
		}
		if !strings.Contains(ep.Str("verdictLabel"), "Deadhead return") {
			t.Errorf("unexpected verdictLabel: %q", ep.Str("verdictLabel"))
		}
		if asObj(ep.Get("deadheadReturn")) == nil {
			t.Errorf("expected deadheadReturn detail object, got nil")
		}
	})

	t.Run("backward_leg", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		stops := uniqueDirectionStops(t, "L1", "0")
		// Peak at index 10 (+22), then 3 visits stepping back to 5, 4, 3 at same delay (+22).
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2679", lineCode: "L1", direction: "0", stopName: stops[10], delayMins: 22, ts: base, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2679", lineCode: "L1", direction: "0", stopName: stops[5], delayMins: 22, ts: base + 2*minMs, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2679", lineCode: "L1", direction: "0", stopName: stops[4], delayMins: 22, ts: base + 4*minMs, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2679", lineCode: "L1", direction: "0", stopName: stops[3], delayMins: 22, ts: base + 6*minMs, isRealtime: 1})

		res := h.inspectDelayIncident(O("lineCode", "L1", "stopName", stops[4], "vehicleId", "2679", "at", base+4*minMs, "windowMins", 60.0, "minDelay", 5.0))
		if !truthy(res.Get("found")) {
			t.Fatalf("expected found=true, got %s", toJSON(res))
		}
		ep := asObj(res.Get("episode"))
		if ep.Str("verdict") != "backward_leg" {
			t.Fatalf("verdict = %q, want backward_leg (label=%q)", ep.Str("verdict"), ep.Str("verdictLabel"))
		}
		if !strings.Contains(ep.Str("verdictLabel"), "Backward leg") {
			t.Errorf("unexpected verdictLabel: %q", ep.Str("verdictLabel"))
		}
		if asObj(ep.Get("backwardLeg")) == nil {
			t.Errorf("expected backwardLeg detail object, got nil")
		}
	})

	t.Run("trip_relink", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		stops := uniqueDirectionStops(t, "L1", "0")
		// Mid-route stop at +20 followed by next stop at +1 within 3 min -> trip_relink.
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2671", lineCode: "L1", direction: "0", stopName: stops[3], delayMins: 20, ts: base, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2671", lineCode: "L1", direction: "0", stopName: stops[4], delayMins: 1, ts: base + 3*minMs, isRealtime: 1})

		res := h.inspectDelayIncident(O("lineCode", "L1", "stopName", stops[3], "vehicleId", "2671", "at", base, "windowMins", 60.0, "minDelay", 5.0))
		if !truthy(res.Get("found")) {
			t.Fatalf("expected found=true, got %s", toJSON(res))
		}
		ep := asObj(res.Get("episode"))
		if ep.Str("verdict") != "trip_relink" {
			t.Fatalf("verdict = %q, want trip_relink (label=%q)", ep.Str("verdict"), ep.Str("verdictLabel"))
		}
		if !strings.Contains(ep.Str("verdictLabel"), "Trip relink") {
			t.Errorf("unexpected verdictLabel: %q", ep.Str("verdictLabel"))
		}
		tr := asObj(ep.Get("tripRelink"))
		if tr == nil || tr.Num("delayBefore") != 20 || tr.Num("delayAfter") != 1 {
			t.Errorf("unexpected tripRelink detail: %s", toJSON(tr))
		}
	})

	t.Run("telemetry_anomaly", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		// 02:30 Madrid time is outside revenue service -> is_telemetry_anomaly = 1.
		nightTs := float64(time.Date(2026, 11, 10, 2, 30, 0, 0, madrid).UnixMilli())
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2672", lineCode: "L1", direction: "0", stopName: "Cotxeres", delayMins: 15, ts: nightTs, isRealtime: 1})

		res := h.inspectDelayIncident(O("lineCode", "L1", "vehicleId", "2672", "at", nightTs, "windowMins", 60.0, "minDelay", 5.0))
		ep := asObj(res.Get("episode"))
		if ep.Str("verdict") != "telemetry_anomaly" {
			t.Fatalf("verdict = %q, want telemetry_anomaly", ep.Str("verdict"))
		}
		if !strings.Contains(ep.Str("verdictLabel"), "Telemetry anomaly") {
			t.Errorf("unexpected verdictLabel: %q", ep.Str("verdictLabel"))
		}
	})

	t.Run("corroborated_observed_times", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		insertInspectDelayLog(t, h, inspectDelayRow{
			vehicleID: "2673", lineCode: "L1", direction: "0", stopName: "Pl. Tereses",
			delayMins: 9, ts: base, scheduledTime: "11:51", actualTime: "12:00", timesSource: "siri", isRealtime: 1,
		})

		res := h.inspectDelayIncident(O("lineCode", "L1", "vehicleId", "2673", "at", base, "windowMins", 60.0, "minDelay", 5.0))
		ep := asObj(res.Get("episode"))
		if ep.Str("verdict") != "corroborated" {
			t.Fatalf("verdict = %q, want corroborated", ep.Str("verdict"))
		}
		ev := asObj(ep.Get("evidence"))
		if !truthy(ev.Get("hasProvenanceTimes")) {
			t.Errorf("expected hasProvenanceTimes=true, got %s", toJSON(ev))
		}
		tc := asObj(ep.Get("timetableCheck"))
		if !strings.Contains(tc.Str("note"), "reported by the upstream feed") {
			t.Errorf("unexpected timetableCheck.note: %q", tc.Str("note"))
		}
	})

	t.Run("corroborated_snapshot_trail", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		insertInspectDelayLog(t, h, inspectDelayRow{
			vehicleID: "2674", lineCode: "L1", direction: "0", stopName: "Pl. Tereses",
			delayMins: 8, ts: base, isRealtime: 1,
		})
		insertInspectSnapshot(t, h, "2674", "L1", base-30_000)
		insertInspectSnapshot(t, h, "2674", "L1", base+30_000)

		res := h.inspectDelayIncident(O("lineCode", "L1", "vehicleId", "2674", "at", base, "windowMins", 60.0, "minDelay", 5.0))
		ep := asObj(res.Get("episode"))
		if ep.Str("verdict") != "corroborated" {
			t.Fatalf("verdict = %q, want corroborated", ep.Str("verdict"))
		}
		ev := asObj(ep.Get("evidence"))
		if !truthy(ev.Get("hasSnapshotTrail")) || ev.Num("snapshotTrailPoints") != 2 {
			t.Errorf("expected snapshot trail with 2 points, got %s", toJSON(ev))
		}
	})

	t.Run("derived_only_three_sub_branches", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name      string
			sources   []string
			wantLabel string
			wantNote  string
		}{
			{
				name:      "backfilled_only",
				sources:   []string{timesSourceDerivedBackfill},
				wantLabel: "Backfilled approximation",
				wantNote:  "approximated offline",
			},
			{
				name:      "derived_live_only",
				sources:   []string{timesSourceDerivedLive},
				wantLabel: "Derived only — timetable time reconstructed, no observed evidence",
				wantNote:  "derived from the static timetable",
			},
			{
				name:      "mixed_derived_and_backfilled",
				sources:   []string{timesSourceDerivedLive, timesSourceDerivedBackfill},
				wantLabel: "live and/or backfilled",
				wantNote:  "approximated offline",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				h := newIsolatedTestHistoryDB(t)
				for i, src := range tc.sources {
					insertInspectDelayLog(t, h, inspectDelayRow{
						vehicleID: "2680", lineCode: "L1", direction: "0", stopName: "Pl. Tereses",
						delayMins: 8, ts: base + float64(i)*20_000,
						scheduledTime: "11:52", actualTime: "12:00", timesSource: src, isRealtime: 1,
					})
				}
				res := h.inspectDelayIncident(O("lineCode", "L1", "vehicleId", "2680", "at", base, "windowMins", 60.0, "minDelay", 5.0))
				ep := asObj(res.Get("episode"))
				if ep.Str("verdict") != "derived_only" {
					t.Fatalf("verdict = %q, want derived_only", ep.Str("verdict"))
				}
				if !strings.Contains(ep.Str("verdictLabel"), tc.wantLabel) {
					t.Errorf("verdictLabel = %q, want substring %q", ep.Str("verdictLabel"), tc.wantLabel)
				}
				if !strings.Contains(asObj(ep.Get("timetableCheck")).Str("note"), tc.wantNote) {
					t.Errorf("timetableCheck.note = %q, want substring %q", asObj(ep.Get("timetableCheck")).Str("note"), tc.wantNote)
				}
			})
		}
	})

	t.Run("poll_inflated_and_vehicle_id_notes", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		// 3 polls 20s apart without vehicle ID, post-2026-09-19 -> poll_inflated + omitted note.
		for i := 0; i < 3; i++ {
			insertInspectDelayLog(t, h, inspectDelayRow{
				vehicleID: "", lineCode: "L1", direction: "0", stopName: "Pl. Tereses",
				delayMins: 7, ts: base + float64(i)*20_000, isRealtime: 1,
			})
		}
		res := h.inspectDelayIncident(O("lineCode", "L1", "stopName", "Pl. Tereses", "at", base, "windowMins", 60.0, "minDelay", 5.0))
		ep := asObj(res.Get("episode"))
		if ep.Str("verdict") != "poll_inflated" {
			t.Fatalf("verdict = %q, want poll_inflated", ep.Str("verdict"))
		}
		ev := asObj(ep.Get("evidence"))
		if truthy(ev.Get("vehicleIdGapExplained")) || !strings.Contains(ev.Str("vehicleIdNote"), "genuinely omitted") {
			t.Errorf("unexpected post-2026-09-19 vehicleIdNote: %s", toJSON(ev))
		}

		// Pre-2026-09-19 single row without vehicle ID -> unverifiable + vehicleIdGapExplained=true.
		oldTs := float64(time.Date(2026, 9, 10, 12, 0, 0, 0, madrid).UnixMilli())
		insertInspectDelayLog(t, h, inspectDelayRow{
			vehicleID: "", lineCode: "L1", direction: "0", stopName: "Parc Central",
			delayMins: 7, ts: oldTs, isRealtime: 1,
		})
		resOld := h.inspectDelayIncident(O("lineCode", "L1", "stopName", "Parc Central", "at", oldTs, "windowMins", 60.0, "minDelay", 5.0))
		epOld := asObj(resOld.Get("episode"))
		if epOld.Str("verdict") != "unverifiable" {
			t.Fatalf("verdict = %q, want unverifiable", epOld.Str("verdict"))
		}
		evOld := asObj(epOld.Get("evidence"))
		if !truthy(evOld.Get("vehicleIdGapExplained")) || !strings.Contains(evOld.Str("vehicleIdNote"), "predate") {
			t.Errorf("expected vehicleIdGapExplained=true, got %s", toJSON(evOld))
		}
	})
}

func TestInspectIncidentJoinedMidRouteSignalEvidence(t *testing.T) {
	base := float64(time.Date(2026, 11, 10, 12, 0, 0, 0, madrid).UnixMilli())
	const minMs = 60_000.0

	t.Run("previous_stop_in_shown_window", func(t *testing.T) {
		h := openInspectTestDB(t)
		dir0 := directionStopNames("L1", "0")
		dir1 := directionStopNames("L1", "1")
		// Previous trip on dir 0 within ShowFrom (first.ts - 30 min).
		prevTs := base - 10*minMs
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2681", lineCode: "L1", direction: "0", stopName: jsString(dir0[2]), delayMins: 8, ts: prevTs, isRealtime: 1})
		// New trip on dir 1 joining mid-route at stop index 5 (>= midRouteJoinMinIndex) + next stop index 6.
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2681", lineCode: "L1", direction: "1", stopName: jsString(dir1[5]), delayMins: 7, ts: base, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2681", lineCode: "L1", direction: "1", stopName: jsString(dir1[6]), delayMins: 7, ts: base + 2*minMs, isRealtime: 1})

		// Seed a GPS gap during the silent window [prevTs, base] -> signalEvidence == "lost".
		insertGapRow(t, h, "2681", "L1", jsString(dir1[5]), base-5*minMs, "mataro")

		res := h.inspectDelayIncident(O("lineCode", "L1", "stopName", jsString(dir1[5]), "vehicleId", "2681", "at", base, "windowMins", 60.0, "minDelay", 5.0))
		ep := asObj(res.Get("episode"))
		run := asObj(ep.Get("run"))
		trips := listOf(run.Get("trips"))
		var foundEvidence *Obj
		for _, tr := range trips {
			if jm := asObj(asObj(tr).Get("joinedMidRoute")); jm != nil {
				foundEvidence = asObj(jm.Get("evidence"))
			}
		}
		if foundEvidence == nil {
			t.Fatalf("expected joinedMidRoute.evidence on run trip, got %s", toJSON(run))
		}
		if foundEvidence.Str("signal") != "lost" {
			t.Errorf("signal = %q, want lost (evidence=%s)", foundEvidence.Str("signal"), toJSON(foundEvidence))
		}
		if foundEvidence.Num("fromTs") != prevTs {
			t.Errorf("fromTs = %v, want prevTs %v", foundEvidence.Num("fromTs"), prevTs)
		}
	})

	t.Run("first_shown_stop_uses_10min_fallback_window", func(t *testing.T) {
		h := openInspectTestDB(t)
		dir0 := directionStopNames("L1", "0")
		dir1 := directionStopNames("L1", "1")
		// Previous trip on dir 0 is 45 min earlier (before ShowFrom = base - 30 min).
		// dir1[5] at base is on-time (delay=0), so originFrom is dir1[5] (not dir0[2]) and
		// dir1[5] becomes shown[0] (startIndex == 0) with joinedMidRoute != nil.
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2682", lineCode: "L1", direction: "0", stopName: jsString(dir0[2]), delayMins: 0, ts: base - 45*minMs, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2682", lineCode: "L1", direction: "1", stopName: jsString(dir1[5]), delayMins: 0, ts: base, isRealtime: 1})
		insertInspectDelayLog(t, h, inspectDelayRow{vehicleID: "2682", lineCode: "L1", direction: "1", stopName: jsString(dir1[6]), delayMins: 7, ts: base + 2*minMs, isRealtime: 1})

		// Seed 2 realtime snapshots in [base - 10min, base] -> signalEvidence == "kept".
		insertInspectSnapshot(t, h, "2682", "L1", base-4*minMs)
		insertInspectSnapshot(t, h, "2682", "L1", base-2*minMs)

		res := h.inspectDelayIncident(O("lineCode", "L1", "stopName", jsString(dir1[6]), "vehicleId", "2682", "at", base+2*minMs, "windowMins", 60.0, "minDelay", 5.0))
		ep := asObj(res.Get("episode"))
		run := asObj(ep.Get("run"))
		trips := listOf(run.Get("trips"))
		var foundEvidence *Obj
		for _, tr := range trips {
			if jm := asObj(asObj(tr).Get("joinedMidRoute")); jm != nil {
				foundEvidence = asObj(jm.Get("evidence"))
			}
		}
		if foundEvidence == nil {
			t.Fatalf("expected joinedMidRoute.evidence when startIndex==0, got %s", toJSON(run))
		}
		if foundEvidence.Str("signal") != "kept" {
			t.Errorf("signal = %q, want kept (evidence=%s)", foundEvidence.Str("signal"), toJSON(foundEvidence))
		}
		if wantFrom := base - 10*minMs; foundEvidence.Num("fromTs") != wantFrom {
			t.Errorf("fromTs = %v, want fallback %v", foundEvidence.Num("fromTs"), wantFrom)
		}
	})
}

func TestInspectHelpersAndEdgeCases(t *testing.T) {
	t.Run("intOf", func(t *testing.T) {
		cases := []struct {
			name string
			in   any
			want int
		}{
			{"int", 42, 42},
			{"float64", 17.9, 17},
			{"int64", int64(99), 99},
			{"string_default", "12", 0},
			{"nil_default", nil, 0},
			{"bool_default", true, 0},
		}
		for _, tc := range cases {
			if got := intOf(tc.in); got != tc.want {
				t.Errorf("intOf(%s: %#v) = %d, want %d", tc.name, tc.in, got, tc.want)
			}
		}
	})

	t.Run("localeStringGB", func(t *testing.T) {
		if got := localeStringGB(math.NaN()); got != "Invalid Date" {
			t.Errorf("localeStringGB(NaN) = %q, want Invalid Date", got)
		}
		earlyYear := float64(time.Date(500, 3, 5, 8, 9, 10, 0, madrid).UnixMilli())
		got := localeStringGB(earlyYear)
		if !strings.Contains(got, "/0500, ") {
			t.Errorf("localeStringGB(year 500) = %q, want zero-padded /0500", got)
		}
	})

	t.Run("jsGreater", func(t *testing.T) {
		if !jsGreater("b", "a") || jsGreater("a", "b") {
			t.Errorf("jsGreater string comparison failed")
		}
		if !jsGreater(10.0, 2.0) || jsGreater(2.0, 10.0) {
			t.Errorf("jsGreater numeric comparison failed")
		}
	})

	t.Run("closed_db", func(t *testing.T) {
		h := openInspectTestDB(t)
		h.close()
		res := h.inspectDelayIncident(O("lineCode", "L1"))
		if truthy(res.Get("found")) || res.Str("error") != "database unavailable" {
			t.Fatalf("expected database unavailable on closed DB, got %s", toJSON(res))
		}
	})
}
