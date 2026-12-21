package main

import (
	"errors"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openPhantomTestDB(t *testing.T) *HistoryDB {
	t.Helper()
	ensureIncidentTestSchedules(t)
	dbPath := filepath.Join(t.TempDir(), "phantom.db")
	t.Setenv("DB_PATH", dbPath)
	return openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)
}

func insertPhantomDelayLog(t *testing.T, h *HistoryDB, vehicleID, lineCode, direction, stopName string, delayMins, ts float64, schedTime string) {
	t.Helper()
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	_, err := h.run(`
		INSERT INTO delay_logs
		  (vehicle_id, line_id, line_code, agency, direction, stop_id, stop_name, delay_mins, timestamp, scheduled_time, agency_id, mode)
		VALUES (?, ?, ?, 'Mataró Bus', ?, 's1', ?, ?, ?, ?, 'mataro', 'bus')`,
		vehicleID, lineIDFromCode(lineCode), lineCode, direction, stopName, delayMins, ts, schedTime)
	if err != nil {
		t.Fatalf("insert delay_logs: %v", err)
	}
}

func insertPhantomStopVisit(t *testing.T, h *HistoryDB, vehicleID, lineCode, direction, stopName string, firstTs, lastTs, delayMins float64) {
	t.Helper()
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	_, err := h.run(`
		INSERT INTO stop_visits
		  (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
		VALUES (?, ?, ?, ?, ?, ?, ?, 1, 'mataro', 'bus')`,
		vehicleID, lineCode, direction, stopName, firstTs, lastTs, delayMins)
	if err != nil {
		t.Fatalf("insert stop_visits: %v", err)
	}
}

func TestPhantomTimeHelpers(t *testing.T) {
	if got := hhmm(nil); got != "--:--" {
		t.Fatalf("hhmm(nil) = %q, want --:--", got)
	}
	if got := hhmm(0.0); got != "--:--" {
		t.Fatalf("hhmm(0) = %q, want --:--", got)
	}
	if got := hhmm(""); got != "--:--" {
		t.Fatalf("hhmm(\"\") = %q, want --:--", got)
	}
	winterTs := float64(time.Date(2026, 11, 10, 9, 5, 0, 0, madrid).UnixMilli())
	if got := hhmm(winterTs); got != "09:05" {
		t.Fatalf("hhmm(winter) = %q, want 09:05", got)
	}
	summerTs := float64(time.Date(2026, 7, 15, 16, 42, 0, 0, madrid).UnixMilli())
	if got := hhmm(summerTs); got != "16:42" {
		t.Fatalf("hhmm(summer) = %q, want 16:42", got)
	}

	cases := []struct {
		in, want float64
	}{
		{0, 0},
		{3600, 3600},
		{86400, 0},
		{90061, 3661},
		{-60, 86340},
		{-86400, 0},
	}
	for _, tc := range cases {
		if got := daySecJS(tc.in); got != tc.want {
			t.Errorf("daySecJS(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestFindTripRelinksDBAndCacheFallback(t *testing.T) {
	h := openPhantomTestDB(t)
	ds := getDirectionSchedule("1", "0", "weekday", "")
	if ds == nil || len(ds.Stops) < 8 {
		t.Fatalf("unexpected L1 dir 0 schedule: %v", ds)
	}
	stopA := strOr(ds.Stops[2].Raw.Get("name"), "")
	stopB := strOr(ds.Stops[3].Raw.Get("name"), "")
	stopC := strOr(ds.Stops[4].Raw.Get("name"), "")
	stopOrigin := strOr(ds.Stops[0].Raw.Get("name"), "")

	base := float64(time.Date(2026, 11, 10, 10, 0, 0, 0, madrid).UnixMilli())
	// Bus 2675: mid-route stale stretch (+22, +21) then collapses to +1 at stopC within 4 min -> relink.
	insertPhantomDelayLog(t, h, "2675", "L1", "0", stopA, 22, base, "")
	insertPhantomDelayLog(t, h, "2675", "L1", "0", stopB, 21, base+2*60*1000, "")
	insertPhantomDelayLog(t, h, "2675", "L1", "0", stopC, 1, base+6*60*1000, "")

	// Bus 2676: drop happens from origin stop -> excluded as trip boundary, not a relink.
	insertPhantomDelayLog(t, h, "2676", "L1", "0", stopOrigin, 20, base, "")
	insertPhantomDelayLog(t, h, "2676", "L1", "0", stopA, 1, base+3*60*1000, "")

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	sc := lineScope{since: base - 60*1000, until: base + 30*60*1000, lineWhereSQL: mataroScopeSQL}
	relinks, err := r.findTripRelinksDBWithCache(sc, nil, nil)
	if err != nil {
		t.Fatalf("findTripRelinksDB: %v", err)
	}
	if len(relinks) != 1 {
		t.Fatalf("expected 1 relink, got %d: %s", len(relinks), toJSON(relinks))
	}
	rl := relinks[0]
	if rl.Str("vehicleId") != "2675" || rl.Str("lineCode") != "L1" || rl.Num("relinkTs") != base+6*60*1000 {
		t.Fatalf("unexpected relink: %s", toJSON(rl))
	}
	if rl.Num("staleFromTs") != base || rl.Num("staleToTs") != base+2*60*1000 {
		t.Fatalf("unexpected stale window: %s", toJSON(rl))
	}

	// Explicit empty candidates short-circuits cleanly.
	empty, err := r.findTripRelinksDBWithCache(sc, []*Obj{}, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty relinks, got len=%d err=%v", len(empty), err)
	}

	// Direct slice fallback on nil cache and truncated cache.
	var nilCache *vehicleSampleCache
	rows, err := nilCache.slice(r, "2675", base, base+10*60*1000, true)
	if err != nil || len(rows) != 3 {
		t.Fatalf("nil cache slice: len=%d err=%v", len(rows), err)
	}
	truncCache := &vehicleSampleCache{
		byVehicle: map[string][]mergedVehicleRange{
			"2675": {{vehicleID: "2675", fromTs: base - 1000, toTs: base + 10*60*1000, truncated: true}},
		},
	}
	rows, err = truncCache.slice(r, "2675", base, base+10*60*1000, false)
	if err != nil || len(rows) != 3 {
		t.Fatalf("truncated cache slice fallback: len=%d err=%v", len(rows), err)
	}
}

func TestFindDeadheadReturnsDBDescribeAndSkippedTrip(t *testing.T) {
	h := openPhantomTestDB(t)
	// Use L8 weekday schedule (short, predictable directions 0 and 1).
	ds0 := getDirectionSchedule("8", "0", "weekday", "")
	ds1 := getDirectionSchedule("8", "1", "weekday", "")
	if ds0 == nil || ds1 == nil || len(ds0.Stops) < 8 || len(ds1.Stops) < 3 || len(ds1.Trips) < 3 {
		t.Fatalf("unexpected L8 schedules: ds0=%v ds1=%v", ds0, ds1)
	}

	// Pick a middle trip in direction 1 so both prevDue and nextDue exist for plannedHeadwayMinutes.
	tripIdx := 2
	if tripIdx >= len(ds1.Trips)-1 {
		tripIdx = 1
	}
	trip := ds1.Trips[tripIdx]
	oppStopIdx := 1
	oppStopName := strOr(ds1.Stops[oppStopIdx].Raw.Get("name"), "")
	oppSchedStr := jsSlice(secondsToTimeString(daySecJS(trip.S[oppStopIdx])), 0, 5)
	wantDep := jsSlice(secondsToTimeString(daySecJS(trip.S[0])), 0, 5)

	// Anchor date: weekday 2026-11-10 in Europe/Madrid.
	s := daySecJS(trip.S[oppStopIdx])
	dueTs := float64(time.Date(2026, 11, 10, int(s/3600), int(s)%3600/60, int(s)%60, 0, madrid).UnixMilli())

	// Direction 0 served run: 3 stops reaching well past half the route.
	farIdx := len(ds0.Stops) - 2
	midIdx1 := farIdx - 2
	midIdx2 := farIdx - 1
	t0 := dueTs - 12*60*1000
	insertPhantomDelayLog(t, h, "2669", "L8", "0", strOr(ds0.Stops[midIdx1].Raw.Get("name"), ""), 18, t0, "")
	insertPhantomDelayLog(t, h, "2669", "L8", "0", strOr(ds0.Stops[midIdx2].Raw.Get("name"), ""), 20, t0+2*60*1000, "")
	insertPhantomDelayLog(t, h, "2669", "L8", "0", strOr(ds0.Stops[farIdx].Raw.Get("name"), ""), 24, t0+4*60*1000, "")

	// Phantom opposite-direction record at oppStopName with published scheduled_time (single opposite stop).
	phantomTs := dueTs - 3*60*1000
	insertPhantomDelayLog(t, h, "2669", "L8", "1", oppStopName, 35, phantomTs, oppSchedStr)

	// Bus resumes direction 0 near the start (indices 0, 1, 2) quickly (< 0.6 * oppTripMinutes).
	resumeTs := dueTs + 1*60*1000
	insertPhantomDelayLog(t, h, "2669", "L8", "0", strOr(ds0.Stops[0].Raw.Get("name"), ""), 2, resumeTs, "")
	insertPhantomDelayLog(t, h, "2669", "L8", "0", strOr(ds0.Stops[1].Raw.Get("name"), ""), 2, resumeTs+2*60*1000, "")
	insertPhantomDelayLog(t, h, "2669", "L8", "0", strOr(ds0.Stops[2].Raw.Get("name"), ""), 1, resumeTs+4*60*1000, "")

	// Other buses passing probe stop (index 1 of direction 1) before and after dueTs to form unservedGap.
	beforePassTs := dueTs - 18*60*1000
	afterPassTs := dueTs + 22*60*1000
	insertPhantomDelayLog(t, h, "2670", "L8", "1", oppStopName, 1, beforePassTs, "")
	// Second sample from 2670 within 10 min should be deduplicated.
	insertPhantomDelayLog(t, h, "2670", "L8", "1", oppStopName, 1, beforePassTs+2*60*1000, "")
	// Different stop should be ignored by skippedTrip.
	insertPhantomDelayLog(t, h, "2670", "L8", "1", strOr(ds1.Stops[0].Raw.Get("name"), ""), 1, dueTs-5*60*1000, "")
	insertPhantomDelayLog(t, h, "2671", "L8", "1", oppStopName, 2, afterPassTs, "")

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	sc := lineScope{since: dueTs - 60*60*1000, until: dueTs + 60*60*1000, lineWhereSQL: mataroScopeSQL}
	dhs, err := r.findDeadheadReturnsDBWithCache(sc, nil, nil)
	if err != nil {
		t.Fatalf("findDeadheadReturnsDB: %v", err)
	}
	if len(dhs) != 1 {
		t.Fatalf("expected 1 deadhead return, got %d: %s", len(dhs), toJSON(dhs))
	}

	desc, err := h.describeDeadhead(dhs[0])
	if err != nil {
		t.Fatalf("describeDeadhead: %v", err)
	}
	if desc.Str("vehicleId") != "2669" || desc.Str("lineCode") != "L8" {
		t.Fatalf("unexpected deadhead description identity: %s", toJSON(desc))
	}
	if desc.Str("skippedDeparture") != wantDep {
		t.Fatalf("skippedDeparture = %q, want %q", desc.Str("skippedDeparture"), wantDep)
	}
	if desc.Str("skippedFrom") == "" || desc.Str("skippedTo") == "" || desc.Str("towards") == "" {
		t.Fatalf("expected non-empty route endpoints in describeDeadhead: %s", toJSON(desc))
	}
	phantoms := listOf(desc.Get("phantoms"))
	if len(phantoms) != 1 {
		t.Fatalf("expected 1 phantom entry, got %d", len(phantoms))
	}
	gapObj, ok := desc.Get("unservedGap").(*Obj)
	if !ok || gapObj == nil {
		t.Fatalf("expected unservedGap object, got %v", desc.Get("unservedGap"))
	}
	if gapObj.Num("minutes") != 40 {
		t.Fatalf("unservedGap.minutes = %v, want 40", gapObj.Num("minutes"))
	}
	if gapObj.Get("plannedHeadwayMinutes") == nil {
		t.Fatalf("expected plannedHeadwayMinutes to be populated: %s", toJSON(gapObj))
	}

	// skippedTrip edge cases: nil closedTrip, invalid time, unknown line, unmatched time.
	for _, bad := range []*Obj{
		O("lineCode", "L8"),
		O("lineCode", "L8", "closedTrip", O("scheduledTime", "not-a-time", "timestamp", dueTs, "direction", "1", "stopName", oppStopName)),
		O("lineCode", "L99", "closedTrip", O("scheduledTime", oppSchedStr, "timestamp", dueTs, "direction", "1", "stopName", oppStopName)),
		O("lineCode", "L8", "closedTrip", O("scheduledTime", "03:33", "timestamp", dueTs, "direction", "1", "stopName", oppStopName)),
	} {
		got, err := h.skippedTrip(bad)
		if err != nil || got != nil {
			t.Errorf("skippedTrip(%s) = (%v, %v), want (nil, nil)", toJSON(bad), got, err)
		}
	}
}

func TestFindDelayJumpsDBAndBackwardLegsDB(t *testing.T) {
	h := openPhantomTestDB(t)
	ds := getDirectionSchedule("8", "0", "weekday", "")
	if ds == nil || len(ds.Stops) < 10 {
		t.Fatalf("unexpected L8 dir 0 schedule: %v", ds)
	}

	base := float64(time.Date(2026, 11, 10, 12, 0, 0, 0, madrid).UnixMilli())

	// Delay jump on bus 2653 (and a second vehicle 2652 to exercise sorting).
	insertPhantomDelayLog(t, h, "2653", "L8", "0", strOr(ds.Stops[2].Raw.Get("name"), ""), 1, base, "")
	insertPhantomDelayLog(t, h, "2653", "L8", "0", strOr(ds.Stops[3].Raw.Get("name"), ""), 24, base+2*60*1000, "")
	insertPhantomDelayLog(t, h, "2653", "L8", "0", strOr(ds.Stops[4].Raw.Get("name"), ""), 25, base+5*60*1000, "")

	insertPhantomDelayLog(t, h, "2652", "L8", "0", strOr(ds.Stops[2].Raw.Get("name"), ""), 0, base+10*60*1000, "")
	insertPhantomDelayLog(t, h, "2652", "L8", "0", strOr(ds.Stops[3].Raw.Get("name"), ""), 18, base+12*60*1000, "")

	// Backward leg on bus 2679: reaches stop index 9 at +22, then steps back to indices 4, 3, 2 at +22/+21/+22.
	bBase := base + 30*60*1000
	insertPhantomDelayLog(t, h, "2679", "L8", "0", strOr(ds.Stops[9].Raw.Get("name"), ""), 22, bBase, "")
	insertPhantomDelayLog(t, h, "2679", "L8", "0", strOr(ds.Stops[4].Raw.Get("name"), ""), 22, bBase+3*60*1000, "")
	insertPhantomDelayLog(t, h, "2679", "L8", "0", strOr(ds.Stops[3].Raw.Get("name"), ""), 21, bBase+6*60*1000, "")
	insertPhantomDelayLog(t, h, "2679", "L8", "0", strOr(ds.Stops[2].Raw.Get("name"), ""), 22, bBase+9*60*1000, "")

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	sc := lineScope{since: base - 60*1000, until: bBase + 30*60*1000, lineWhereSQL: mataroScopeSQL}
	jumps, err := r.findDelayJumpsDBWithCache(sc, nil, nil)
	if err != nil {
		t.Fatalf("findDelayJumpsDB: %v", err)
	}
	if len(jumps) != 2 {
		t.Fatalf("expected 2 delay jumps, got %d: %s", len(jumps), toJSON(jumps))
	}
	if jumps[0].Str("vehicleId") != "2652" || jumps[1].Str("vehicleId") != "2653" {
		t.Fatalf("expected jumps sorted by vehicleId, got %s then %s", jumps[0].Str("vehicleId"), jumps[1].Str("vehicleId"))
	}
	if jumps[1].Num("staleSampleCount") != 2 {
		t.Fatalf("expected staleSampleCount=2 for 2653, got %v", jumps[1].Num("staleSampleCount"))
	}

	backs, err := r.findBackwardLegsDB(sc)
	if err != nil {
		t.Fatalf("findBackwardLegsDB: %v", err)
	}
	if len(backs) != 1 {
		t.Fatalf("expected 1 backward leg, got %d: %s", len(backs), toJSON(backs))
	}
	bDesc := h.describeBackwardLeg(backs[0])
	if bDesc.Str("vehicleId") != "2679" || bDesc.Str("lineCode") != "L8" {
		t.Fatalf("unexpected backward leg description: %s", toJSON(bDesc))
	}
	if bDesc.Num("visitCount") != 3 || bDesc.Num("stepsBack") != 7 {
		t.Fatalf("unexpected backward leg counts: %s", toJSON(bDesc))
	}
	if bDesc.Str("lastServedTime") != "12:30" || bDesc.Str("fromTime") != "12:33" || bDesc.Str("toTime") != "12:39" {
		t.Fatalf("unexpected backward leg hhmm times: %s", toJSON(bDesc))
	}
}

func TestSetRelinkWindowsAndServiceFilter(t *testing.T) {
	h := openPhantomTestDB(t)
	ds := getDirectionSchedule("1", "0", "weekday", "")
	if ds == nil || len(ds.Stops) < 6 {
		t.Fatalf("unexpected L1 dir 0 schedule: %v", ds)
	}
	stopA := strOr(ds.Stops[2].Raw.Get("name"), "")
	stopB := strOr(ds.Stops[3].Raw.Get("name"), "")
	stopC := strOr(ds.Stops[4].Raw.Get("name"), "")

	base := float64(time.Date(2026, 11, 10, 11, 0, 0, 0, madrid).UnixMilli())
	// Stale relink stretch for bus 2675 on L1.
	insertPhantomDelayLog(t, h, "2675", "L1", "0", stopA, 25, base, "")
	insertPhantomDelayLog(t, h, "2675", "L1", "0", stopB, 24, base+2*60*1000, "")
	insertPhantomDelayLog(t, h, "2675", "L1", "0", stopC, 1, base+5*60*1000, "")
	// Normal visit on L1 and stale visit inside relink window.
	insertPhantomStopVisit(t, h, "2675", "L1", "0", stopA, base, base+1000, 25)
	insertPhantomStopVisit(t, h, "2675", "L1", "0", stopC, base+5*60*1000, base+5*60*1000+1000, 1)
	// Outside-service-hours log (03:00 Madrid) -> telemetry anomaly.
	nightTs := float64(time.Date(2026, 11, 10, 3, 0, 0, 0, madrid).UnixMilli())
	insertPhantomDelayLog(t, h, "2680", "L1", "0", stopA, 15, nightTs, "")

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	// Empty setRelinkWindows builds an empty in-memory index without creating temp.relink_windows.
	if err := r.setRelinkWindows(nil); err != nil {
		t.Fatalf("setRelinkWindows(nil): %v", err)
	}
	// Non-empty setRelinkWindows populates r.relinkIdx in memory only.
	if err := r.setRelinkWindows([]*Obj{
		O("vehicleId", "2675", "lineCode", "L1", "staleFromTs", base, "staleToTs", base+2*60*1000),
	}); err != nil {
		t.Fatalf("setRelinkWindows(1): %v", err)
	}
	if !r.relinkIdxValid || r.relinkIdx == nil || !r.relinkIdx.hasCovering("2675", "L1", base+60*1000) {
		t.Fatalf("expected in-memory relinkIdx to cover 2675/L1 window")
	}
	tblRows, err := r.all("SELECT name FROM sqlite_temp_master WHERE type = 'table' AND name = 'relink_windows'")
	if err != nil || len(tblRows) != 0 {
		t.Fatalf("expected no temp.relink_windows table, got rows=%v err=%v", tblRows, err)
	}

	// serviceFilter with lineCode without "L" prefix ("1") and windowsReady=false.
	sqlClause, err := r.serviceFilter(serviceFilterOpts{
		since:    nightTs - 60*1000,
		until:    base + 10*60*1000,
		lineCode: "1",
	})
	if err != nil {
		t.Fatalf("serviceFilter(lineCode=1): %v", err)
	}
	if sqlClause.visits == "" || sqlClause.logs == "" {
		t.Fatalf("expected both visits and logs SQL clauses, got %+v", sqlClause)
	}
	visRows, err := r.all("SELECT stop_name FROM stop_visits WHERE 1=1" + sqlClause.visits)
	if err != nil {
		t.Fatalf("query filtered visits: %v", err)
	}
	if len(visRows) != 1 || visRows[0].Str("stop_name") != stopC {
		t.Fatalf("expected only clean stopC visit to survive filter, got %s", toJSON(visRows))
	}
	logRows, err := r.all("SELECT stop_name, timestamp FROM delay_logs WHERE 1=1" + sqlClause.logs)
	if err != nil {
		t.Fatalf("query filtered logs: %v", err)
	}
	if len(logRows) != 1 || logRows[0].Str("stop_name") != stopC {
		t.Fatalf("expected only clean stopC log to survive filter (stale relink & night anomaly excluded), got %s", toJSON(logRows))
	}

	// serviceFilter with all lines (lineCode=nil) and single table + windowsReady=true.
	onlyVisits, err := r.serviceFilter(serviceFilterOpts{
		since:        base - 60*1000,
		until:        base + 10*60*1000,
		tables:       []string{"visits"},
		windowsReady: true,
	})
	if err != nil {
		t.Fatalf("serviceFilter(visits only): %v", err)
	}
	if onlyVisits.visits == "" || onlyVisits.logs != "" {
		t.Fatalf("expected only visits clause, got %+v", onlyVisits)
	}
}

func TestCsvPhantomSnapshotSingleflightAndApplyFilter(t *testing.T) {
	t.Run("getOrComputeCsvPhantomSnapshot_singleflight_and_eviction", func(t *testing.T) {
		h := openPhantomTestDB(t)

		// 1. Injected csvSnapFlight: waiting caller receives flight.snap with nil reader.
		wantSnap := &csvPhantomSnapshot{hoursBack: 12, createdAt: time.Now()}
		flight := &csvSnapFlight{done: make(chan struct{})}
		h.csvSnapMu.Lock()
		h.csvSnapFlights = map[float64]*csvSnapFlight{12: flight}
		h.csvSnapMu.Unlock()

		type res struct {
			snap *csvPhantomSnapshot
			rdr  *dbReader
			err  error
		}
		ch := make(chan res, 1)
		go func() {
			s, r, err := h.getOrComputeCsvPhantomSnapshot(12)
			ch <- res{s, r, err}
		}()

		flight.snap = wantSnap
		close(flight.done)

		got := <-ch
		if got.err != nil || got.snap != wantSnap || got.rdr != nil {
			t.Fatalf("singleflight success: got (%v, %v, %v), want (%v, nil, nil)", got.snap, got.rdr, got.err, wantSnap)
		}

		// 2. Injected csvSnapFlight error propagation.
		wantErr := errors.New("injected phantom snap failure")
		errFlight := &csvSnapFlight{done: make(chan struct{}), err: wantErr}
		close(errFlight.done)
		h.csvSnapMu.Lock()
		h.csvSnapFlights = map[float64]*csvSnapFlight{13: errFlight}
		h.csvSnapMu.Unlock()
		if s, r, err := h.getOrComputeCsvPhantomSnapshot(13); err != wantErr || s != nil || r != nil {
			t.Fatalf("singleflight err: got (%v, %v, %v), want (nil, nil, %v)", s, r, err, wantErr)
		}

		// 3. Cache eviction past csvFilterCacheMaxEntries evicts oldest entry.
		h.csvSnapMu.Lock()
		h.csvSnapFlights = map[float64]*csvSnapFlight{}
		h.csvSnaps = map[float64]*csvPhantomSnapshot{}
		baseTime := time.Now()
		for i := 0; i < csvFilterCacheMaxEntries; i++ {
			k := float64(100 + i)
			h.csvSnaps[k] = &csvPhantomSnapshot{
				hoursBack: k,
				createdAt: baseTime.Add(time.Duration(i-csvFilterCacheMaxEntries) * time.Second),
			}
		}
		h.csvSnapMu.Unlock()

		snapNew, rdr, err := h.getOrComputeCsvPhantomSnapshot(200)
		if err != nil {
			t.Fatalf("getOrComputeCsvPhantomSnapshot(200): %v", err)
		}
		if rdr != nil {
			rdr.close()
		}
		if snapNew == nil {
			t.Fatal("expected non-nil snapshot for hoursBack=200")
		}
		h.csvSnapMu.Lock()
		nSnaps := len(h.csvSnaps)
		_, oldestStillThere := h.csvSnaps[100]
		_, newestThere := h.csvSnaps[200]
		h.csvSnapMu.Unlock()
		if nSnaps != csvFilterCacheMaxEntries {
			t.Errorf("csvSnaps len = %d, want %d", nSnaps, csvFilterCacheMaxEntries)
		}
		if oldestStillThere {
			t.Errorf("expected oldest key 100 to be evicted")
		}
		if !newestThere {
			t.Errorf("expected newest key 200 to be cached")
		}

		// 4. Non-finite hoursBack bypasses cache cleanly.
		snapNaN, rdrNaN, err := h.getOrComputeCsvPhantomSnapshot(math.NaN())
		if err != nil || snapNaN == nil {
			t.Fatalf("getOrComputeCsvPhantomSnapshot(NaN): snap=%v err=%v", snapNaN, err)
		}
		if rdrNaN != nil {
			rdrNaN.close()
		}
	})

	t.Run("getCsvFilterSnapshot_table_flights_and_maxIDs_fallback", func(t *testing.T) {
		h := openPhantomTestDB(t)

		// 1. Injected logsFlight (success) and visitsFlight (error) on a cached snapshot.
		wantLogsTbl := &csvTableSnapshot{total: 11, hasIDs: true, gen: 7}
		logsFlight := &csvTableFlight{done: make(chan struct{}), snap: wantLogsTbl}
		close(logsFlight.done)

		wantVisitsErr := errors.New("injected visits flight error")
		visitsFlight := &csvTableFlight{done: make(chan struct{}), err: wantVisitsErr}
		close(visitsFlight.done)

		cachedSnap := &csvPhantomSnapshot{
			hoursBack:    24,
			createdAt:    time.Now(),
			logsFlight:   logsFlight,
			visitsFlight: visitsFlight,
		}
		h.csvSnapMu.Lock()
		h.csvSnaps = map[float64]*csvPhantomSnapshot{24: cachedSnap}
		h.csvSnapMu.Unlock()

		s1, tbl1, r1, applied1, err := h.getCsvFilterSnapshot(24, "logs")
		if err != nil || s1 != cachedSnap || tbl1 != wantLogsTbl || r1 != nil || applied1 {
			t.Fatalf("logsFlight wait: got (%v, %v, %v, %v, %v)", s1, tbl1, r1, applied1, err)
		}

		s2, tbl2, r2, applied2, err := h.getCsvFilterSnapshot(24, "visits")
		if err != wantVisitsErr || s2 != nil || tbl2 != nil || r2 != nil || applied2 {
			t.Fatalf("visitsFlight err: got (%v, %v, %v, %v, %v), want err %v", s2, tbl2, r2, applied2, err, wantVisitsErr)
		}

		// 2. Existing cached table snapshot returns immediately without recomputing.
		cachedSnap.mu.Lock()
		cachedSnap.logsFlight = nil
		cachedSnap.logs = wantLogsTbl
		cachedSnap.mu.Unlock()
		s3, tbl3, r3, applied3, err := h.getCsvFilterSnapshot(24, "logs")
		if err != nil || s3 != cachedSnap || tbl3 != wantLogsTbl || r3 != nil || applied3 {
			t.Fatalf("existing logs snapshot: got (%v, %v, %v, %v, %v)", s3, tbl3, r3, applied3, err)
		}

		// 3. Exceeding csvFilterMaxIDs produces hasIDs=false (fallback path).
		h.csvSnapMu.Lock()
		h.csvSnaps = nil
		h.csvSnapMu.Unlock()
		h.csvSnapMaxIDs = 1

		// Seed 2 outside-service-hours (03:00 Madrid) delay logs within last 24h so both are excluded.
		night := madridTime(nowMs())
		nightTs := float64(time.Date(night.Year(), night.Month(), night.Day(), 3, 0, 0, 0, madrid).UnixMilli())
		if nightTs > float64(nowMs()) {
			nightTs -= 24 * 3600 * 1000
		}
		insertPhantomDelayLog(t, h, "2680", "L1", "0", "Rodalies", 20, nightTs, "")
		insertPhantomDelayLog(t, h, "2681", "L1", "0", "Rodalies", 22, nightTs+60_000, "")

		snapCap, tblCap, rCap, appliedCap, err := h.getCsvFilterSnapshot(48, "logs")
		if err != nil {
			t.Fatalf("getCsvFilterSnapshot(maxIDs=1): %v", err)
		}
		if rCap != nil {
			rCap.close()
		}
		if snapCap == nil || tblCap == nil || !appliedCap {
			t.Fatalf("expected fresh applied snapshot, got snap=%v tbl=%v applied=%v", snapCap, tblCap, appliedCap)
		}
		if tblCap.hasIDs {
			t.Errorf("expected hasIDs=false when excluded rows exceed csvSnapMaxIDs=1")
		}

		// 4. Closed DB with cached snap (rdr==nil) returns acquireReader error; uncached returns getOrCompute error.
		h.csvSnapMu.Lock()
		h.csvSnaps = map[float64]*csvPhantomSnapshot{
			72: {hoursBack: 72, createdAt: time.Now()},
		}
		h.csvSnapMu.Unlock()
		h.close()

		if _, _, _, _, err := h.getCsvFilterSnapshot(72, "logs"); err == nil {
			t.Errorf("expected acquireReader error on closed DB with cached snap")
		}
		if _, _, _, _, err := h.getCsvFilterSnapshot(96, "logs"); err == nil {
			t.Errorf("expected getOrComputeCsvPhantomSnapshot error on closed DB")
		}
	})

	t.Run("applyCsvTableFilter_branches_and_batch_insert", func(t *testing.T) {
		h := openPhantomTestDB(t)
		r, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader: %v", err)
		}
		defer r.close()

		now := float64(nowMs())
		snap := &csvPhantomSnapshot{
			hoursBack: 24,
			cutoff:    now - 24*3600*1000,
			until:     now,
			createdAt: time.Now(),
		}

		// 1. Empty excludedIDs with hasIDs=true -> empty SQL clause.
		clause, err := h.applyCsvTableFilter(r, snap, &csvTableSnapshot{hasIDs: true}, "logs", false)
		if err != nil || clause != "" {
			t.Fatalf("empty excludedIDs: got (%q, %v), want (\"\", nil)", clause, err)
		}

		// 2. alreadyApplied=true -> returns NOT IN clause directly.
		clause, err = h.applyCsvTableFilter(r, snap, &csvTableSnapshot{hasIDs: true, excludedIDs: []int64{1}}, "visits", true)
		if err != nil || clause != " AND id NOT IN (SELECT id FROM temp.excluded_visits)" {
			t.Fatalf("alreadyApplied: got (%q, %v)", clause, err)
		}

		// 3. !tbl.hasIDs fallback for both logs and visits.
		noIDs := &csvTableSnapshot{hasIDs: false}
		logsClause, err := h.applyCsvTableFilter(r, snap, noIDs, "logs", false)
		if err != nil || logsClause == "" {
			t.Fatalf("!hasIDs logs fallback: got (%q, %v)", logsClause, err)
		}
		visitsClause, err := h.applyCsvTableFilter(r, snap, noIDs, "visits", false)
		if err != nil || visitsClause == "" {
			t.Fatalf("!hasIDs visits fallback: got (%q, %v)", visitsClause, err)
		}

		// 4. Multi-batch insert (> csvFilterInsertBatchSize=500) + hasExcludedGen fast path.
		totalIDs := csvFilterInsertBatchSize + 5
		ids := make([]int64, totalIDs)
		for i := range ids {
			ids[i] = int64(i + 1)
		}
		batchTbl := &csvTableSnapshot{
			hasIDs:      true,
			excludedIDs: ids,
			gen:         h.nextCsvSnapGen(),
		}
		clause, err = h.applyCsvTableFilter(r, snap, batchTbl, "logs", false)
		if err != nil || clause != " AND id NOT IN (SELECT id FROM temp.excluded_logs)" {
			t.Fatalf("multi-batch applyCsvTableFilter: got (%q, %v)", clause, err)
		}
		cnt, err := r.get("SELECT COUNT(*) AS n FROM temp.excluded_logs")
		if err != nil || cnt.Num("n") != float64(totalIDs) {
			t.Fatalf("temp.excluded_logs count = %v (err=%v), want %d", cnt, err, totalIDs)
		}
		// Second call with same gen hits r.hasExcludedGen fast path.
		clause2, err := h.applyCsvTableFilter(r, snap, batchTbl, "logs", false)
		if err != nil || clause2 != clause {
			t.Fatalf("hasExcludedGen fast path: got (%q, %v), want %q", clause2, err, clause)
		}
	})
}

func TestSetRelinkWindowsCached(t *testing.T) {
	h := openPhantomTestDB(t)

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	// Empty call initializes an empty in-memory index without creating temp.relink_windows.
	if err := r.setRelinkWindowsCached(nil); err != nil {
		t.Fatalf("setRelinkWindowsCached(nil): %v", err)
	}
	if !r.relinkIdxValid || r.relinkIdx == nil || len(r.relinkIdx.byKey) != 0 {
		t.Fatalf("expected empty in-memory relinkIdx after nil")
	}

	// Non-empty call populates in-memory relinkIdx with exact window bounds.
	base := float64(time.Date(2026, 11, 10, 11, 0, 0, 0, madrid).UnixMilli())
	want := []relinkWindow{
		{vehicleID: "2675", lineCode: "L1", staleFromTs: base, staleToTs: base + 2*60*1000},
		{vehicleID: "2679", lineCode: "L8", staleFromTs: base + 5*60*1000, staleToTs: base + 9*60*1000},
	}
	if err := r.setRelinkWindowsCached(want); err != nil {
		t.Fatalf("setRelinkWindowsCached(2): %v", err)
	}
	idx, err := r.relinkIndex()
	if err != nil || idx == nil {
		t.Fatalf("relinkIndex: idx=%v err=%v", idx, err)
	}
	for _, w := range want {
		if !idx.hasCovering(w.vehicleID, w.lineCode, w.staleFromTs) ||
			!idx.hasCovering(w.vehicleID, w.lineCode, w.staleToTs) ||
			idx.hasCovering(w.vehicleID, w.lineCode, w.staleToTs+1) {
			t.Fatalf("in-memory relinkIdx bounds mismatch for %+v", w)
		}
	}
	tblRows, err := r.all("SELECT name FROM sqlite_temp_master WHERE type = 'table' AND name = 'relink_windows'")
	if err != nil || len(tblRows) != 0 {
		t.Fatalf("expected no temp.relink_windows table, got rows=%v err=%v", tblRows, err)
	}

	// Subsequent empty slice clears existing windows cleanly.
	if err := r.setRelinkWindowsCached([]relinkWindow{}); err != nil {
		t.Fatalf("setRelinkWindowsCached(empty): %v", err)
	}
	idx, err = r.relinkIndex()
	if err != nil || idx == nil || len(idx.byKey) != 0 {
		t.Fatalf("expected empty relinkIdx after clear, got idx=%v err=%v", idx, err)
	}
}

func TestBackwardLegScannerStreamingParity(t *testing.T) {
	h := openPhantomTestDB(t)
	ds := getDirectionSchedule("8", "0", "weekday", "")
	if ds == nil || len(ds.Stops) < 10 {
		t.Fatalf("unexpected L8 dir 0 schedule: %v", ds)
	}
	stopAt := func(idx int) string { return strOr(ds.Stops[idx].Raw.Get("name"), "") }
	base := float64(time.Date(2026, 11, 10, 14, 0, 0, 0, madrid).UnixMilli())

	// Use mixed-case vehicle IDs where SQLite binary ORDER BY ("B2" < "a1")
	// differs from localeCompareJS ("a1" < "B2") to verify localeCompareJS sorting.
	// Vehicle "B2": coalesced peak samples + 3 backward stops -> emitted leg.
	insertPhantomDelayLog(t, h, "B2", "L8", "0", stopAt(9), 20, base, "")
	insertPhantomDelayLog(t, h, "B2", "L8", "0", stopAt(9), 22, base+60*1000, "") // coalesces into peak (delay=22)
	insertPhantomDelayLog(t, h, "B2", "L8", "0", stopAt(4), 22, base+4*60*1000, "")
	insertPhantomDelayLog(t, h, "B2", "L8", "0", stopAt(3), 21, base+7*60*1000, "")
	insertPhantomDelayLog(t, h, "B2", "L8", "0", stopAt(2), 23, base+10*60*1000, "")
	insertPhantomDelayLog(t, h, "B2", "L8", "0", stopAt(2), 22, base+11*60*1000, "") // coalesces into last visit

	// Vehicle "a1": first leg returns to peak (must be discarded), second leg after run gap is emitted.
	insertPhantomDelayLog(t, h, "a1", "L8", "0", stopAt(9), 25, base, "")
	insertPhantomDelayLog(t, h, "a1", "L8", "0", stopAt(4), 25, base+2*60*1000, "")
	insertPhantomDelayLog(t, h, "a1", "L8", "0", stopAt(3), 25, base+4*60*1000, "")
	insertPhantomDelayLog(t, h, "a1", "L8", "0", stopAt(2), 25, base+6*60*1000, "")
	insertPhantomDelayLog(t, h, "a1", "L8", "0", stopAt(9), 25, base+8*60*1000, "") // returned -> discard

	t2 := base + 25*60*1000 // > backRunGapMs
	insertPhantomDelayLog(t, h, "a1", "L8", "0", stopAt(8), 19, t2, "")
	insertPhantomDelayLog(t, h, "a1", "L8", "0", stopAt(3), 18, t2+2*60*1000, "")
	insertPhantomDelayLog(t, h, "a1", "L8", "0", stopAt(2), 19, t2+4*60*1000, "")
	insertPhantomDelayLog(t, h, "a1", "L8", "0", stopAt(1), 20, t2+6*60*1000, "")

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	sc := lineScope{since: base - 60*1000, until: t2 + 20*60*1000, lineWhereSQL: mataroScopeSQL}
	rawRows, err := r.all(`
		SELECT vehicle_id AS vehicleId, line_code AS lineCode, direction, delay_mins AS delayMins, timestamp, stop_name AS stopName
		FROM delay_logs
		WHERE vehicle_id <> '' AND delay_mins >= ? AND timestamp >= ? AND timestamp <= ?`+sc.lineWhereSQL+`
		ORDER BY vehicle_id, timestamp, id`, backMinDelayMins, sc.since, sc.until)
	if err != nil {
		t.Fatalf("query raw rows: %v", err)
	}
	want := findBackwardLegs(rawRows, scheduleStopIndex())
	if len(want) != 2 || want[0].Str("vehicleId") != "a1" || want[1].Str("vehicleId") != "B2" {
		t.Fatalf("unexpected reference legs: %s", toJSON(want))
	}

	_, gotScan, err := r.scanPhantomCandidates(sc, true)
	if err != nil {
		t.Fatalf("scanPhantomCandidates: %v", err)
	}
	if string(toJSON(gotScan)) != string(toJSON(want)) {
		t.Errorf("scanPhantomCandidates backs mismatch:\ngot:  %s\nwant: %s", toJSON(gotScan), toJSON(want))
	}

	gotDB, err := r.findBackwardLegsDB(sc)
	if err != nil {
		t.Fatalf("findBackwardLegsDB: %v", err)
	}
	if string(toJSON(gotDB)) != string(toJSON(want)) {
		t.Errorf("findBackwardLegsDB backs mismatch:\ngot:  %s\nwant: %s", toJSON(gotDB), toJSON(want))
	}

	// Verify row cap enforcement on backwardLegScanner.
	capScanner := newBackwardLegScanner(scheduleStopIndex())
	capScanner.rowCount = backwardLegRowCap - 1
	capScanner.add("B2", "L8", "0", stopAt(9), base, 20)
	if !capScanner.hitCap {
		t.Fatalf("expected hitCap=true at backwardLegRowCap")
	}
	capScanner.add("B2", "L8", "0", stopAt(4), base+60*1000, 20)
	if capScanner.rowCount != backwardLegRowCap {
		t.Fatalf("expected rowCount capped at %d, got %d", backwardLegRowCap, capScanner.rowCount)
	}
}

func TestVehicleSampleCacheTypedSlicing(t *testing.T) {
	h := openPhantomTestDB(t)
	base := float64(time.Date(2026, 11, 10, 10, 0, 0, 0, madrid).UnixMilli())

	insertPhantomDelayLog(t, h, "2601", "L1", "0", "Rodalies", 2, base, "10:00")
	insertPhantomDelayLog(t, h, "2601", "L1", "0", "Pl. Tereses", 4, base+2*60*1000, "10:02")
	insertPhantomDelayLog(t, h, "2601", "L1", "0", "Parc Central", 6, base+4*60*1000, "10:04")
	insertPhantomDelayLog(t, h, "2601", "L1", "0", "La Coma", 8, base+6*60*1000, "10:06")

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	ws := []vehicleTimeWindow{{vehicleID: "2601", fromTs: base, toTs: base + 6*60*1000}}

	// Without scheduledTime: slice returns only matched sub-range without scheduledTime key.
	cacheNoSched, err := r.loadVehicleSampleCache(ws, false)
	if err != nil {
		t.Fatalf("loadVehicleSampleCache(false): %v", err)
	}
	if len(cacheNoSched.byVehicle["2601"]) != 1 || len(cacheNoSched.byVehicle["2601"][0].rows) != 4 {
		t.Fatalf("expected 4 cached vehicleSample rows, got %+v", cacheNoSched.byVehicle["2601"])
	}
	sliced, err := cacheNoSched.slice(r, "2601", base+2*60*1000, base+4*60*1000, false)
	if err != nil {
		t.Fatalf("slice(false): %v", err)
	}
	if len(sliced) != 2 || sliced[0].Str("stopName") != "Pl. Tereses" || sliced[1].Str("stopName") != "Parc Central" {
		t.Fatalf("unexpected sub-slice: %s", toJSON(sliced))
	}
	if sliced[0].Has("scheduledTime") {
		t.Errorf("expected no scheduledTime when loaded with needSchedTime=false, got %v", sliced[0].Get("scheduledTime"))
	}

	// Requesting needSchedTime=true from a cache loaded without scheduledTime falls back to SQL.
	fallback, err := cacheNoSched.slice(r, "2601", base+2*60*1000, base+4*60*1000, true)
	if err != nil {
		t.Fatalf("slice(true fallback): %v", err)
	}
	if len(fallback) != 2 || fallback[0].Str("scheduledTime") != "10:02" {
		t.Fatalf("expected scheduledTime from fallback, got %s", toJSON(fallback))
	}

	// With scheduledTime: slice materializes scheduledTime from typed cache without querying SQL.
	cacheWithSched, err := r.loadVehicleSampleCache(ws, true)
	if err != nil {
		t.Fatalf("loadVehicleSampleCache(true): %v", err)
	}
	var sqlQueries int
	h.queryHook = func(string) { sqlQueries++ }
	slicedSched, err := cacheWithSched.slice(r, "2601", base+2*60*1000, base+6*60*1000, true)
	h.queryHook = nil
	if err != nil {
		t.Fatalf("slice(true): %v", err)
	}
	if sqlQueries != 0 {
		t.Errorf("expected 0 SQL queries on cache hit, got %d", sqlQueries)
	}
	if len(slicedSched) != 3 || slicedSched[0].Str("scheduledTime") != "10:02" || slicedSched[2].Str("scheduledTime") != "10:06" {
		t.Fatalf("unexpected scheduled sub-slice: %s", toJSON(slicedSched))
	}
}

func TestCsvSnapsProactiveTTLEvictionAndCloseSafety(t *testing.T) {
	t.Run("proactive_afterfunc_and_lookup_prune", func(t *testing.T) {
		h := openPhantomTestDB(t)
		h.csvSnapTTL = 40 * time.Millisecond

		// Seed an already-expired entry to verify lookup pruning removes it immediately.
		h.csvSnapMu.Lock()
		h.csvSnaps = map[float64]*csvPhantomSnapshot{
			99: {hoursBack: 99, createdAt: time.Now().Add(-time.Second)},
		}
		h.csvSnapMu.Unlock()

		snap, rdr, err := h.getOrComputeCsvPhantomSnapshot(24)
		if err != nil {
			t.Fatalf("getOrComputeCsvPhantomSnapshot(24): %v", err)
		}
		if rdr != nil {
			rdr.close()
		}
		if snap == nil {
			t.Fatal("expected non-nil snapshot")
		}

		h.csvSnapMu.Lock()
		_, expiredStillThere := h.csvSnaps[99]
		_, freshThere := h.csvSnaps[24]
		h.csvSnapMu.Unlock()
		if expiredStillThere {
			t.Errorf("expected expired key 99 to be pruned on lookup/insert")
		}
		if !freshThere {
			t.Fatalf("expected fresh key 24 to be cached")
		}

		// Wait for proactive time.AfterFunc eviction without any further lookups.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			h.csvSnapMu.Lock()
			_, ok := h.csvSnaps[24]
			h.csvSnapMu.Unlock()
			if !ok {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("expected key 24 to be proactively evicted after TTL")
	})

	t.Run("close_before_timer_fires_is_safe", func(t *testing.T) {
		h := openPhantomTestDB(t)
		h.csvSnapTTL = 30 * time.Millisecond

		_, rdr, err := h.getOrComputeCsvPhantomSnapshot(12)
		if err != nil {
			t.Fatalf("getOrComputeCsvPhantomSnapshot(12): %v", err)
		}
		if rdr != nil {
			rdr.close()
		}

		h.close()
		time.Sleep(60 * time.Millisecond)

		h.csvSnapMu.Lock()
		snaps := h.csvSnaps
		h.csvSnapMu.Unlock()
		if snaps != nil {
			t.Fatalf("expected csvSnaps to remain nil after close, got %v", snaps)
		}
	})
}

func TestCsvSnapsTotalExcludedIDBudgetCap(t *testing.T) {
	h := openPhantomTestDB(t)
	h.csvSnapMaxIDs = 10
	h.csvSnapMaxTotalIDs = 3

	// Seed 2 outside-service-hours (03:00 Madrid) delay logs within the last 24h so both are excluded.
	night := madridTime(nowMs())
	nightTs := float64(time.Date(night.Year(), night.Month(), night.Day(), 3, 0, 0, 0, madrid).UnixMilli())
	if nightTs > float64(nowMs()) {
		nightTs -= 24 * 3600 * 1000
	}
	insertPhantomDelayLog(t, h, "2680", "L1", "0", "Rodalies", 20, nightTs, "")
	insertPhantomDelayLog(t, h, "2681", "L1", "0", "Rodalies", 22, nightTs+60_000, "")

	// First snapshot (hoursBack=24): 2 excluded IDs <= total budget 3 -> cached with hasIDs=true.
	snap1, tbl1, r1, _, err := h.getCsvFilterSnapshot(24, "logs")
	if err != nil {
		t.Fatalf("getCsvFilterSnapshot(24): %v", err)
	}
	if r1 != nil {
		r1.close()
	}
	if snap1 == nil || tbl1 == nil || !tbl1.hasIDs || len(tbl1.excludedIDs) != 2 {
		t.Fatalf("expected first snapshot to retain 2 excluded IDs, got hasIDs=%v len=%d", tbl1.hasIDs, len(tbl1.excludedIDs))
	}

	// Second snapshot (hoursBack=48): 2 + 2 = 4 > total budget 3 -> falls back to hasIDs=false.
	snap2, tbl2, r2, _, err := h.getCsvFilterSnapshot(48, "logs")
	if err != nil {
		t.Fatalf("getCsvFilterSnapshot(48): %v", err)
	}
	if r2 != nil {
		r2.close()
	}
	if snap2 == nil || tbl2 == nil {
		t.Fatalf("expected non-nil second snapshot")
	}
	if tbl2.hasIDs || len(tbl2.excludedIDs) != 0 {
		t.Fatalf("expected hasIDs=false and empty excludedIDs when global cap exceeded, got hasIDs=%v len=%d", tbl2.hasIDs, len(tbl2.excludedIDs))
	}

	// Verify fallback path via applyCsvTableFilter still excludes the 2 anomalous rows.
	r3, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r3.close()
	clause, err := h.applyCsvTableFilter(r3, snap2, tbl2, "logs", false)
	if err != nil || clause == "" {
		t.Fatalf("applyCsvTableFilter fallback: clause=%q err=%v", clause, err)
	}
	cnt, err := r3.get("SELECT COUNT(*) AS n FROM delay_logs WHERE timestamp >= ? AND timestamp <= ?"+mataroScopeSQL+clause, snap2.cutoff, snap2.until)
	if err != nil {
		t.Fatalf("count filtered logs: %v", err)
	}
	if cnt.Num("n") != 0 {
		t.Fatalf("expected 0 surviving logs after fallback filter, got %v", cnt.Num("n"))
	}
}

func TestRelinkIndexSQLiteReloadCachingAndErrors(t *testing.T) {
	h := openPhantomTestDB(t)

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	// 1. Uninitialized relinkIndex returns an error.
	r.relinkIdx = nil
	r.relinkIdxValid = false
	if idx, err := r.relinkIndex(); err == nil || idx != nil {
		t.Fatalf("expected error when relinkIdx is not initialized, got idx=%v err=%v", idx, err)
	}

	// 2. Populate in-memory index with valid rows and NULL-column rows.
	base := float64(time.Date(2026, 11, 10, 11, 0, 0, 0, madrid).UnixMilli())
	windows := []*Obj{
		O("vehicleId", "2675", "lineCode", "L1", "staleFromTs", base, "staleToTs", base+5*60*1000),
		O("vehicleId", "2679", "lineCode", "L8", "staleFromTs", base+10*60*1000, "staleToTs", base+15*60*1000),
		O("vehicleId", nil, "lineCode", "L1", "staleFromTs", base, "staleToTs", base+60*1000),
		O("vehicleId", "2675", "lineCode", nil, "staleFromTs", base, "staleToTs", base+60*1000),
		O("vehicleId", "2675", "lineCode", "L1", "staleFromTs", nil, "staleToTs", base+60*1000),
		O("vehicleId", "2675", "lineCode", "L1", "staleFromTs", base, "staleToTs", nil),
	}
	if err := r.setRelinkWindows(windows); err != nil {
		t.Fatalf("setRelinkWindows: %v", err)
	}

	idx, err := r.relinkIndex()
	if err != nil || idx == nil {
		t.Fatalf("relinkIndex failed: idx=%v err=%v", idx, err)
	}
	if !r.relinkIdxValid {
		t.Fatal("expected r.relinkIdxValid == true")
	}
	if !idx.hasCovering("2675", "L1", base+2*60*1000) {
		t.Fatal("expected valid 2675/L1 window to cover timestamp inside range")
	}
	if idx.hasCovering("2675", "L1", base+6*60*1000) {
		t.Fatal("expected 2675/L1 timestamp outside range not to be covered")
	}
	if !idx.hasCovering("2679", "L8", base+12*60*1000) {
		t.Fatal("expected valid 2679/L8 window to cover timestamp inside range")
	}

	// 3. Second call returns the same cached index pointer and no temp.relink_windows exists.
	idx2, err := r.relinkIndex()
	if err != nil || idx2 != idx {
		t.Fatalf("expected cached index pointer on second call, got idx2=%v err=%v", idx2, err)
	}
	tblRows, err := r.all("SELECT name FROM sqlite_temp_master WHERE type = 'table' AND name = 'relink_windows'")
	if err != nil || len(tblRows) != 0 {
		t.Fatalf("expected no temp.relink_windows table, got rows=%v err=%v", tblRows, err)
	}
}

func TestSkippedTripBoundaryHeadwaysAndMissingNeighborStopTime(t *testing.T) {
	h := openPhantomTestDB(t)
	ds1 := getDirectionSchedule("8", "1", "weekday", "")
	if ds1 == nil || len(ds1.Stops) < 2 || len(ds1.Trips) < 3 {
		t.Fatalf("unexpected L8 dir 1 weekday schedule: %v", ds1)
	}
	const probe = 1
	probeStopName := strOr(ds1.Stops[probe].Raw.Get("name"), "")

	// Helper to compute dueTs on weekday 2026-11-10 in Europe/Madrid and seed
	// bracketing passes so skippedTrip populates unservedGap.
	checkTrip := func(t *testing.T, tripIdx int, wantPlanned any) {
		t.Helper()
		trip := ds1.Trips[tripIdx]
		sec := trip.S[probe]
		dayOff := int(math.Floor(sec / 86400))
		s := daySecJS(sec)
		dueTs := float64(time.Date(2026, 11, 10+dayOff, int(s/3600), int(s)%3600/60, int(s)%60, 0, madrid).UnixMilli())
		schedStr := jsSlice(secondsToTimeString(s), 0, 5)

		insertPhantomDelayLog(t, h, "2670", "L8", "1", probeStopName, 1, dueTs-15*60*1000, "")
		insertPhantomDelayLog(t, h, "2671", "L8", "1", probeStopName, 1, dueTs+20*60*1000, "")

		d := O(
			"vehicleId", "2669",
			"lineCode", "L8",
			"phantomFromTs", dueTs-5*60*1000,
			"phantomToTs", dueTs+5*60*1000,
			"closedTrip", O(
				"scheduledTime", schedStr,
				"timestamp", dueTs-2*60*1000,
				"direction", "1",
				"stopName", probeStopName,
			),
		)
		got, err := h.skippedTrip(d)
		if err != nil || got == nil {
			t.Fatalf("skippedTrip(tripIdx=%d): got (%v, %v)", tripIdx, got, err)
		}
		gapObj, ok := got.Get("gap").(*Obj)
		if !ok || gapObj == nil {
			t.Fatalf("skippedTrip(tripIdx=%d): expected non-nil gap, got %s", tripIdx, toJSON(got))
		}
		if gapObj.Get("plannedHeadwayMinutes") != wantPlanned {
			t.Fatalf("skippedTrip(tripIdx=%d): plannedHeadwayMinutes = %#v, want %#v (gap=%s)",
				tripIdx, gapObj.Get("plannedHeadwayMinutes"), wantPlanned, toJSON(gapObj))
		}
	}

	// 1. First trip (hasNext only).
	wantFirst := jsRound((ds1.Trips[1].S[probe] - ds1.Trips[0].S[probe]) / 60)
	checkTrip(t, 0, wantFirst)

	// 2. Last trip (hasPrev only).
	lastIdx := len(ds1.Trips) - 1
	wantLast := jsRound((ds1.Trips[lastIdx].S[probe] - ds1.Trips[lastIdx-1].S[probe]) / 60)
	checkTrip(t, lastIdx, wantLast)

	// 3. Missing neighbor stop time (probeAt returns false when neighbor S[probe] is NaN).
	midIdx := 1
	origPrev := ds1.Trips[midIdx-1].S[probe]
	origNext := ds1.Trips[midIdx+1].S[probe]
	t.Cleanup(func() {
		ds1.Trips[midIdx-1].S[probe] = origPrev
		ds1.Trips[midIdx+1].S[probe] = origNext
	})
	ds1.Trips[midIdx-1].S[probe] = math.NaN()
	ds1.Trips[midIdx+1].S[probe] = math.NaN()
	checkTrip(t, midIdx, nil)
}

func TestLoadVehicleSampleCacheTruncationAndEmptyDeadheadPairs(t *testing.T) {
	h := openPhantomTestDB(t)
	base := float64(time.Date(2026, 11, 10, 8, 0, 0, 0, madrid).UnixMilli())

	// Seed 2*phantomSampleCap + 10 rows for vehicle "2699" in a single transaction
	// so two overlapping windows (count=2, limit=6000) hit truncation quickly.
	const totalRows = 2*phantomSampleCap + 10
	const batchSize = 500
	err := h.withTx(func() error {
		for start := 0; start < totalRows; start += batchSize {
			end := start + batchSize
			if end > totalRows {
				end = totalRows
			}
			var qb strings.Builder
			qb.WriteString("INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, direction, stop_id, stop_name, delay_mins, timestamp, scheduled_time, agency_id, mode) VALUES ")
			args := make([]any, 0, (end-start)*2)
			for i := start; i < end; i++ {
				if i > start {
					qb.WriteByte(',')
				}
				qb.WriteString("('2699', '1', 'L1', 'Mataró Bus', '0', 's1', 'StopA', ?, ?, '', 'mataro', 'bus')")
				args = append(args, 1.0, base+float64(i)*1000)
			}
			if _, err := h.run(qb.String(), args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("bulk insert delay_logs: %v", err)
	}

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	windows := []vehicleTimeWindow{
		{vehicleID: "2699", fromTs: base, toTs: base + 4000*1000},
		{vehicleID: "2699", fromTs: base + 2000*1000, toTs: base + float64(totalRows)*1000},
	}
	cache, err := r.loadVehicleSampleCache(windows, false)
	if err != nil {
		t.Fatalf("loadVehicleSampleCache: %v", err)
	}
	ranges := cache.byVehicle["2699"]
	if len(ranges) != 1 || ranges[0].count != 2 || !ranges[0].truncated {
		t.Fatalf("expected 1 merged truncated range (count=2), got %+v", ranges)
	}
	// Truncated range falls back to direct SQLite query on slice.
	rows, err := cache.slice(r, "2699", base, base+4*1000, false)
	if err != nil || len(rows) != 5 {
		t.Fatalf("slice fallback on truncated cache: len=%d err=%v", len(rows), err)
	}

	// findDeadheadReturnsDBWithCache empty qualifying pairs fast path (len(changes) >= 2, len(pairs) == 0).
	sc := lineScope{since: base - 60*1000, until: base + 5*3600*1000, lineWhereSQL: mataroScopeSQL}
	nonQualifying := []*Obj{
		O("vehicleId", "2669", "lineCode", "L8", "direction", "0", "timestamp", base),
		O("vehicleId", "2669", "lineCode", "L8", "direction", "1", "timestamp", base+4*3600*1000),
		O("vehicleId", "2670", "lineCode", "L8", "direction", "0", "timestamp", base+5*60*1000),
	}
	dhs, err := r.findDeadheadReturnsDBWithCache(sc, nonQualifying, nil)
	if err != nil || len(dhs) != 0 {
		t.Fatalf("expected empty deadheads for non-qualifying pairs, got len=%d err=%v", len(dhs), err)
	}
}

func TestVehicleSampleCacheSliceSamples(t *testing.T) {
	h := openPhantomTestDB(t)
	base := float64(time.Date(2026, 11, 10, 10, 0, 0, 0, madrid).UnixMilli())
	insertPhantomDelayLog(t, h, "2601", "L1", "0", "Rodalies", 2, base, "10:00")
	insertPhantomDelayLog(t, h, "2601", "L1", "0", "Pl. Tereses", 4, base+2*60*1000, "10:02")
	insertPhantomDelayLog(t, h, "2601", "L1", "0", "Parc Central", 6, base+4*60*1000, "10:04")
	insertPhantomDelayLog(t, h, "2601", "L1", "0", "La Coma", 8, base+6*60*1000, "10:06")

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	ws := []vehicleTimeWindow{{vehicleID: "2601", fromTs: base, toTs: base + 6*60*1000}}
	cacheNoSched, err := r.loadVehicleSampleCache(ws, false)
	if err != nil {
		t.Fatalf("loadVehicleSampleCache(false): %v", err)
	}

	// Cache hit: 0 SQL queries, 3-index sub-slice (cap == len), no scheduledTime.
	var sqlQueries int
	h.queryHook = func(string) { sqlQueries++ }
	sliced, err := cacheNoSched.sliceSamples(r, "2601", base+2*60*1000, base+4*60*1000, false)
	h.queryHook = nil
	if err != nil {
		t.Fatalf("sliceSamples(false): %v", err)
	}
	if sqlQueries != 0 {
		t.Fatalf("expected 0 SQL queries on cache hit, got %d", sqlQueries)
	}
	if len(sliced) != 2 || cap(sliced) != 2 {
		t.Fatalf("expected 3-index sub-slice len=2 cap=2, got len=%d cap=%d", len(sliced), cap(sliced))
	}
	if sliced[0].stopName != "Pl. Tereses" || sliced[1].stopName != "Parc Central" || sliced[0].hasSchedTime {
		t.Fatalf("unexpected cached sub-slice: %+v", sliced)
	}

	// Requesting needSchedTime=true from a cache without scheduledTime falls back to queryRows.
	sqlQueries = 0
	h.queryHook = func(string) { sqlQueries++ }
	fallback, err := cacheNoSched.sliceSamples(r, "2601", base+2*60*1000, base+4*60*1000, true)
	h.queryHook = nil
	if err != nil {
		t.Fatalf("sliceSamples(true fallback): %v", err)
	}
	if sqlQueries != 1 {
		t.Fatalf("expected 1 SQL fallback query, got %d", sqlQueries)
	}
	if len(fallback) != 2 || !fallback[0].hasSchedTime || fallback[0].scheduledTime != "10:02" {
		t.Fatalf("unexpected scheduledTime fallback: %+v", fallback)
	}

	// Nil cache and truncated cache both fall back to queryRows.
	var nilCache *vehicleSampleCache
	fromNil, err := nilCache.sliceSamples(r, "2601", base, base+6*60*1000, false)
	if err != nil || len(fromNil) != 4 {
		t.Fatalf("nil cache sliceSamples: len=%d err=%v", len(fromNil), err)
	}
	truncCache := &vehicleSampleCache{
		byVehicle: map[string][]mergedVehicleRange{
			"2601": {{vehicleID: "2601", fromTs: base - 1000, toTs: base + 10*60*1000, truncated: true}},
		},
	}
	fromTrunc, err := truncCache.sliceSamples(r, "2601", base, base+6*60*1000, true)
	if err != nil || len(fromTrunc) != 4 || fromTrunc[3].scheduledTime != "10:06" {
		t.Fatalf("truncated cache sliceSamples: len=%d err=%v rows=%+v", len(fromTrunc), err, fromTrunc)
	}
}

func TestVehicleSampleCacheGlobalRowCapAndPhantomFallback(t *testing.T) {
	h := openPhantomTestDB(t)
	base := float64(time.Date(2026, 11, 10, 10, 0, 0, 0, madrid).UnixMilli())

	// Seed 4 vehicles, each with a real trip-relink drop (+20 -> +1 within 2 min)
	// surrounded by 10 samples (10 rows per vehicle = 40 rows total).
	vehs := []string{"2601", "2602", "2603", "2604"}
	for vi, vid := range vehs {
		vBase := base + float64(vi)*30*60*1000
		for j := 0; j < 9; j++ {
			insertPhantomDelayLog(t, h, vid, "L1", "0", "Parc Central", 20, vBase+float64(j)*60*1000, "10:00")
		}
		// Relink drop at j=9 (1 min after j=8, delay drops 20 -> 1).
		insertPhantomDelayLog(t, h, vid, "L1", "0", "Pl. Tereses", 1, vBase+9*60*1000, "10:09")
	}

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	ws := make([]vehicleTimeWindow, 0, len(vehs))
	for vi, vid := range vehs {
		vBase := base + float64(vi)*30*60*1000
		ws = append(ws, vehicleTimeWindow{vehicleID: vid, fromTs: vBase - 60*1000, toTs: vBase + 15*60*1000})
	}

	// Global budget of 25 rows fits 2 full vehicles (20 rows); the 3rd vehicle
	// exceeds the budget and must be discarded, leaving 2603 and 2604 uncached.
	capped, err := r.loadVehicleSampleCacheWithCap(ws, false, 25)
	if err != nil {
		t.Fatalf("loadVehicleSampleCacheWithCap: %v", err)
	}
	if capped.totalRows > 25 {
		t.Fatalf("capped.totalRows = %d, want <= 25", capped.totalRows)
	}
	if capped.totalRows != 20 {
		t.Fatalf("capped.totalRows = %d, want 20 (2 full vehicles)", capped.totalRows)
	}
	if len(capped.byVehicle["2601"]) != 1 || len(capped.byVehicle["2602"]) != 1 {
		t.Fatalf("expected 2601 and 2602 cached, got byVehicle=%+v", capped.byVehicle)
	}
	if len(capped.byVehicle["2603"]) != 0 || len(capped.byVehicle["2604"]) != 0 {
		t.Fatalf("expected 2603 and 2604 uncached after global budget hit, got byVehicle=%+v", capped.byVehicle)
	}

	// Cached vehicles hit memory with 0 SQL queries; uncached vehicles fall back cleanly.
	var sqlQueries int
	h.queryHook = func(string) { sqlQueries++ }
	got1, err := capped.sliceSamples(r, "2601", ws[0].fromTs, ws[0].toTs, false)
	h.queryHook = nil
	if err != nil || len(got1) != 10 || sqlQueries != 0 {
		t.Fatalf("cached 2601 sliceSamples: len=%d sql=%d err=%v", len(got1), sqlQueries, err)
	}

	sqlQueries = 0
	h.queryHook = func(string) { sqlQueries++ }
	got3, err := capped.sliceSamples(r, "2603", ws[2].fromTs, ws[2].toTs, false)
	h.queryHook = nil
	if err != nil || len(got3) != 10 || sqlQueries != 1 {
		t.Fatalf("uncached 2603 fallback sliceSamples: len=%d sql=%d err=%v", len(got3), sqlQueries, err)
	}

	// Phantom detection must return identical results with capped vs uncapped cache.
	sc := lineScope{since: base - 3*3600*1000, until: base + 4*3600*1000, lineWhereSQL: mataroScopeSQL}
	uncapped, err := r.loadVehicleSampleCache(ws, false)
	if err != nil {
		t.Fatalf("loadVehicleSampleCache: %v", err)
	}
	stopIdx := func(_, _, stopName any) *StopPos {
		switch jsString(stopName) {
		case "Parc Central":
			return &StopPos{Indexes: []int{2}}
		case "Pl. Tereses":
			return &StopPos{Indexes: []int{3}}
		default:
			return nil
		}
	}
	wantRelinks, err := r.findTripRelinksDBWith(sc, nil, uncapped, stopIdx)
	if err != nil {
		t.Fatalf("findTripRelinksDBWith(uncapped): %v", err)
	}
	gotRelinks, err := r.findTripRelinksDBWith(sc, nil, capped, stopIdx)
	if err != nil {
		t.Fatalf("findTripRelinksDBWith(capped): %v", err)
	}
	if len(wantRelinks) != 4 {
		t.Fatalf("expected 4 trip relinks, got %d", len(wantRelinks))
	}
	if string(toJSON(gotRelinks)) != string(toJSON(wantRelinks)) {
		t.Fatalf("capped cache phantom detection mismatch:\ngot:  %s\nwant: %s", toJSON(gotRelinks), toJSON(wantRelinks))
	}
}

func TestCsvFilterSnapshotEmptyTableAndOverflowMaxID(t *testing.T) {
	t.Run("empty tables freeze maxID at 0 across cache window", func(t *testing.T) {
		h := openPhantomTestDB(t)
		const hours = 168.0

		dl1 := h.exportDelayLogsCsv(hours, 1.0, 10.0)
		if !dl1.IsUndef("error") {
			t.Fatalf("empty exportDelayLogsCsv error: %v", dl1.Get("error"))
		}
		sv1 := h.exportStopVisitsCsv(hours, 1.0, 10.0)
		if !sv1.IsUndef("error") {
			t.Fatalf("empty exportStopVisitsCsv error: %v", sv1.Get("error"))
		}
		if dl1.Num("total") != 0 || csvDataLineCount(dl1.Str("csv")) != 0 {
			t.Fatalf("empty delay_logs: total=%v lines=%d, want 0", dl1.Num("total"), csvDataLineCount(dl1.Str("csv")))
		}
		if sv1.Num("total") != 0 || csvDataLineCount(sv1.Str("csv")) != 0 {
			t.Fatalf("empty stop_visits: total=%v lines=%d, want 0", sv1.Num("total"), csvDataLineCount(sv1.Str("csv")))
		}

		h.csvSnapMu.Lock()
		snap := h.csvSnaps[hours]
		h.csvSnapMu.Unlock()
		if snap == nil {
			t.Fatal("expected cached csvPhantomSnapshot")
		}
		snap.mu.Lock()
		logsMaxID := snap.logs.maxID
		visitsMaxID := snap.visits.maxID
		snap.mu.Unlock()
		if logsMaxID != 0 || visitsMaxID != 0 {
			t.Fatalf("expected maxID=0 for empty tables, got logs=%d visits=%d", logsMaxID, visitsMaxID)
		}

		// Insert late rows with timestamps <= snap.until while snapshot is cached.
		lateTs := testDayBaseMs(1, 12)
		insertPhantomDelayLog(t, h, "2601", "L1", "0", "Late Valid Log", 2, lateTs, "")
		insertPhantomDelayLog(t, h, "2602", "L1", "0", "Cotxeres Late", 6, lateTs+60_000, "")
		insertPhantomStopVisit(t, h, "2601", "L1", "0", "Late Valid Visit", lateTs, lateTs, 2)
		insertPhantomStopVisit(t, h, "2602", "L1", "0", "Cotxeres Late", lateTs+60_000, lateTs+60_000, 6)

		dl2 := h.exportDelayLogsCsv(hours, 1.0, 10.0)
		sv2 := h.exportStopVisitsCsv(hours, 1.0, 10.0)
		if !dl2.IsUndef("error") || !sv2.IsUndef("error") {
			t.Fatalf("cached empty re-export errors: logs=%v visits=%v", dl2.Get("error"), sv2.Get("error"))
		}
		if dl2.Num("total") != 0 || csvDataLineCount(dl2.Str("csv")) != 0 {
			t.Errorf("cached empty delay_logs leaked late rows: total=%v csv=\n%s", dl2.Num("total"), dl2.Str("csv"))
		}
		if sv2.Num("total") != 0 || csvDataLineCount(sv2.Str("csv")) != 0 {
			t.Errorf("cached empty stop_visits leaked late rows: total=%v csv=\n%s", sv2.Num("total"), sv2.Str("csv"))
		}
	})

	t.Run("overflow fallback (!hasIDs) bounds recomputed exclusions and pages by maxID", func(t *testing.T) {
		h := openPhantomTestDB(t)
		h.csvSnapMaxIDs = 1 // force !tbl.hasIDs when >1 excluded rows exist
		const hours = 168.0
		const minMs = 60_000.0
		dayBase := testDayBaseMs(1, 12)

		// Seed 4 valid rows (Stop A newest -> Stop D oldest) and 2 depot anomalies (> csvSnapMaxIDs=1).
		validStops := []string{"Stop D", "Stop C", "Stop B", "Stop A"}
		for i, stop := range validStops {
			ts := dayBase + float64(i)*2*minMs
			insertPhantomDelayLog(t, h, "2601", "L1", "0", stop, 2, ts, "")
			insertPhantomStopVisit(t, h, "2601", "L1", "0", stop, ts, ts, 2)
		}
		insertPhantomDelayLog(t, h, "2602", "L1", "0", "Cotxeres 1", 6, dayBase+10*minMs, "")
		insertPhantomDelayLog(t, h, "2603", "L1", "0", "Cotxeres 2", 6, dayBase+12*minMs, "")
		insertPhantomStopVisit(t, h, "2602", "L1", "0", "Cotxeres 1", dayBase+10*minMs, dayBase+10*minMs, 6)
		insertPhantomStopVisit(t, h, "2603", "L1", "0", "Cotxeres 2", dayBase+12*minMs, dayBase+12*minMs, 6)

		dlP1 := h.exportDelayLogsCsv(hours, 1.0, 2.0)
		svP1 := h.exportStopVisitsCsv(hours, 1.0, 2.0)
		if !dlP1.IsUndef("error") || !svP1.IsUndef("error") {
			t.Fatalf("page 1 errors: logs=%v visits=%v", dlP1.Get("error"), svP1.Get("error"))
		}
		if dlP1.Num("total") != 4 || dlP1.Num("totalPages") != 2 {
			t.Fatalf("delay_logs p1 meta: total=%v pages=%v, want 4/2", dlP1.Num("total"), dlP1.Num("totalPages"))
		}
		if svP1.Num("total") != 4 || svP1.Num("totalPages") != 2 {
			t.Fatalf("stop_visits p1 meta: total=%v pages=%v, want 4/2", svP1.Num("total"), svP1.Num("totalPages"))
		}

		h.csvSnapMu.Lock()
		snap := h.csvSnaps[hours]
		h.csvSnapMu.Unlock()
		if snap == nil {
			t.Fatal("expected cached snapshot")
		}
		snap.mu.Lock()
		logsHasIDs, logsMaxID := snap.logs.hasIDs, snap.logs.maxID
		visitsHasIDs, visitsMaxID := snap.visits.hasIDs, snap.visits.maxID
		snap.mu.Unlock()
		if logsHasIDs || visitsHasIDs {
			t.Fatalf("expected overflow (!hasIDs), got logs=%v visits=%v", logsHasIDs, visitsHasIDs)
		}
		if logsMaxID <= 0 || visitsMaxID <= 0 {
			t.Fatalf("expected positive maxID on overflow snapshots, got logs=%d visits=%d", logsMaxID, visitsMaxID)
		}

		// Insert late rows above maxID with timestamps newer than Stop A (and <= snap.until).
		lateTs := dayBase + 20*minMs
		insertPhantomDelayLog(t, h, "2604", "L1", "0", "Stop Late", 2, lateTs, "")
		insertPhantomDelayLog(t, h, "2605", "L1", "0", "Cotxeres Late", 6, lateTs+minMs, "")
		insertPhantomStopVisit(t, h, "2604", "L1", "0", "Stop Late", lateTs, lateTs, 2)
		insertPhantomStopVisit(t, h, "2605", "L1", "0", "Cotxeres Late", lateTs+minMs, lateTs+minMs, 6)

		// Page 2 runs the !tbl.hasIDs overflow fallback and must ignore rows above maxID.
		dlP2 := h.exportDelayLogsCsv(hours, 2.0, 2.0)
		svP2 := h.exportStopVisitsCsv(hours, 2.0, 2.0)
		if !dlP2.IsUndef("error") || !svP2.IsUndef("error") {
			t.Fatalf("page 2 errors: logs=%v visits=%v", dlP2.Get("error"), svP2.Get("error"))
		}
		for name, res := range map[string]*Obj{"delay_logs": dlP2, "stop_visits": svP2} {
			csvOut := res.Str("csv")
			if res.Num("total") != 4 || res.Num("totalPages") != 2 {
				t.Errorf("%s p2 meta: total=%v pages=%v, want 4/2", name, res.Num("total"), res.Num("totalPages"))
			}
			if csvDataLineCount(csvOut) != 2 {
				t.Errorf("%s p2 data lines = %d, want 2:\n%s", name, csvDataLineCount(csvOut), csvOut)
			}
			if !strings.Contains(csvOut, `"Stop C"`) || !strings.Contains(csvOut, `"Stop D"`) {
				t.Errorf("%s p2 missing Stop C or Stop D:\n%s", name, csvOut)
			}
			if strings.Contains(csvOut, `"Stop Late"`) || strings.Contains(csvOut, `"Cotxeres Late"`) {
				t.Errorf("%s p2 leaked late row above maxID:\n%s", name, csvOut)
			}
		}
	})
}
