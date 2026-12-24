package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMovDelayTrackerObservesDeduplicatesAndReports(t *testing.T) {
	dir := t.TempDir()
	tr := newMovDelayTracker(dir)

	// Base instant: today at 10:00:00 Europe/Madrid (stays within movDelayRetention on reload)
	today := time.Now().In(madrid)
	base := time.Date(today.Year(), today.Month(), today.Day(), 10, 0, 0, 0, madrid)

	// Bus scheduled at 10:05 arrives in 8 min from 10:00 -> expected 10:08 -> +180 s (+3.0 min, on time).
	tr.observeDir(53, "C-10", 7340, -1, []float64{480}, []string{"10:05", "10:35"}, base, nil)
	// Same bus 4 min later (10:04): now ETA is 5 min -> expected 10:09 -> +240 s (+4.0 min, late).
	// Smaller ETA should update the same (line, stop, sched) observation rather than double-count!
	tr.observeDir(53, "C-10", 7340, -1, []float64{300}, []string{"10:05", "10:35"}, base.Add(4*time.Minute), nil)

	// Second bus on e11.1 scheduled at 10:10, expected 10:11 -> +60 s (+1.0 min, on time).
	tr.observeDir(47, "e11.1", 7340, -1, []float64{660}, []string{"10:10"}, base, nil)

	// Bus > 15 min away (20 min) must be ignored.
	tr.observeDir(57, "C-20", 7340, -1, []float64{1200}, []string{"10:20"}, base, nil)

	rep := tr.reportWithStatic(24, base.Add(10*time.Minute), nil)
	sum := rep.ObjAt("summary")
	if sum.Num("observations") != 2 {
		t.Fatalf("expected 2 deduplicated observations, got %v", sum.Num("observations"))
	}
	if sum.Num("onTimePct") != 50 {
		t.Errorf("expected 50%% onTime (1 of 2), got %v", sum.Num("onTimePct"))
	}
	if sum.Num("avgDelayMins") != 2.5 {
		t.Errorf("expected avgDelayMins 2.5 ((4+1)/2), got %v", sum.Num("avgDelayMins"))
	}
	if sum.Str("tier") != "predicted" || sum.Str("source") != "prediction_vs_timetable" {
		t.Errorf("honesty labels missing: %v", sum)
	}
	if len(rep.Arr("byLine")) != 2 {
		t.Errorf("expected 2 lines in byLine, got %d", len(rep.Arr("byLine")))
	}

	// Verify disk persistence across reload.
	tr.save(true)
	reloaded := newMovDelayTracker(dir)
	rep2 := reloaded.reportWithStatic(24, base.Add(10*time.Minute), nil)
	if rep2.ObjAt("summary").Num("observations") != 2 {
		t.Errorf("expected 2 observations after reload, got %v", rep2.ObjAt("summary").Num("observations"))
	}
}

func TestMovPrimaryStopPriorityFiltering(t *testing.T) {
	primary := map[int]bool{53: true}
	// Shared stop (C-10 + C-13) is primary -> always polled.
	if !movStopIsPrimary([]int{53, 161}, primary) {
		t.Error("shared stop must be treated as primary")
	}
	// Secondary-only stop (C-13 only) -> secondary.
	if movStopIsPrimary([]int{161}, primary) {
		t.Error("secondary-only stop must not be treated as primary")
	}
	// Static cache missing newly added line IDs triggers refresh.
	st := &movStatic{Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}}}
	if movStaticMissingLines(st, []int{53}) {
		t.Error("present line should not report missing")
	}
	if !movStaticMissingLines(st, []int{53, 161}) {
		t.Error("new line 161 absent from cache must trigger static refresh")
	}
}

func TestMovDelayReportWithStaticStopsBucketsAndRecordMergesSched(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 11, 25, 18, 0, 0, 0, madrid)
	static := &movStatic{
		Lines: map[int]movLine{
			53: {ID: 53, Code: "C-10", Name: "MATARÓ - BARCELONA (PER N-II)"},
		},
		Routes: map[int][]movRoute{
			53: {{
				LineID: 53, Trayecto: 2, Dest: "MATARÓ",
				Stops: []movStop{{ID: 7192, Name: "Francesc Macià/Maria Cristina", Km: 10.5}},
			}},
		},
	}
	p := &movPoller{
		lineIDs: []int{53},
		dir:     dir,
		delays:  newMovDelayTracker(dir),
		sched:   newMovSchedStore(dir),
		preds:   map[[3]int]movPrediction{},
	}
	// Real Moventis split: real:"S" under "Mataró" has empty Sched, while
	// real:"N" under full route label carries the scheduled HH:MM list.
	p.record(static, 7192, []movStopETA{
		{LineID: 53, Dest: "Mataró", EtaSec: []float64{600}}, // 18:10 vs 18:04 -> +6 min (late15 & severe)
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"18:04", "18:49"}},
	}, base)

	rep := p.delays.reportWithStatic(24, base.Add(5*time.Minute), static)
	sum := rep.ObjAt("summary")
	if sum.Num("observations") != 1 || sum.Num("avgDelayMins") != 6 || sum.Num("latePct") != 100 {
		t.Fatalf("expected C-10 observation (+6 min) from merged sibling Sched, got %s", toJSON(sum))
	}
	buckets := sum.ObjAt("buckets")
	if buckets.Num("late15") != 1 {
		t.Fatalf("expected late15=1, got %s", toJSON(buckets))
	}
	byStop := rep.Arr("byStop")
	if len(byStop) != 1 {
		t.Fatalf("expected 1 stop in byStop, got %d", len(byStop))
	}
	st := byStop[0].(*Obj)
	if jsString(st.Get("stopName")) != "Francesc Macià/Maria Cristina" || !truthy(st.Get("isBottleneck")) {
		t.Fatalf("unexpected stop row: %s", toJSON(st))
	}
	if len(st.Arr("hourly")) != 24 {
		t.Fatalf("expected 24 hourly heatmap cells, got %d", len(st.Arr("hourly")))
	}
	if len(rep.Arr("daily")) != 1 {
		t.Fatalf("expected 1 day in daily trend, got %d", len(rep.Arr("daily")))
	}
}

func TestMovDelaySevereExactFiveMinuteBoundary(t *testing.T) {
	dir := t.TempDir()
	tr := newMovDelayTracker(dir)
	today := time.Now().In(madrid)
	base := time.Date(today.Year(), today.Month(), today.Day(), 10, 0, 0, 0, madrid)

	// Scheduled at 10:05, ETA 600s from 10:00 -> expected 10:10 -> +300s (+5.0 min, severe).
	tr.observeDir(53, "C-10", 7340, -1, []float64{600}, []string{"10:05"}, base, nil)
	repExact := tr.reportWithStatic(24, base.Add(5*time.Minute), nil)
	sumExact := repExact.ObjAt("summary")
	if sumExact.Num("latePct") != 100 || sumExact.Num("severeLatePct") != 100 {
		t.Fatalf("expected +300s (5.0 min) observation to report severeLatePct=100, got %s", toJSON(sumExact))
	}

	// Scheduled at 10:10, ETA 840s from 10:00 -> expected 10:14 -> +240s (+4.0 min, late but not severe).
	tr.observeDir(47, "e11.1", 7340, -1, []float64{840}, []string{"10:10"}, base, nil)
	repBoth := tr.reportWithStatic(24, base.Add(5*time.Minute), nil)
	sumBoth := repBoth.ObjAt("summary")
	if sumBoth.Num("latePct") != 100 || sumBoth.Num("severeLatePct") != 50 {
		t.Fatalf("expected 1 of 2 observations severe (severeLatePct=50), got %s", toJSON(sumBoth))
	}
}

func TestMovDelayObserveDirBoundsAndEviction(t *testing.T) {
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid)

	// Guard clauses: nil tracker, empty etas, invalid lineID, negative-only etas, > movDelayMaxApproach.
	var nilTr *movDelayTracker
	nilTr.observeDir(53, "C-10", 7340, 0, []float64{60}, []string{"10:00"}, now, nil)

	tr := newMovDelayTracker(t.TempDir())
	tr.observeDir(53, "C-10", 7340, 0, nil, []string{"10:00"}, now, nil)
	tr.observeDir(0, "C-10", 7340, 0, []float64{60}, []string{"10:00"}, now, nil)
	tr.observeDir(53, "C-10", 7340, 0, []float64{-10}, []string{"10:00"}, now, nil)
	tr.observeDir(53, "C-10", 7340, 0, []float64{movDelayMaxApproach.Seconds() + 60}, []string{"10:16"}, now, nil)
	if len(tr.byKey) != 0 {
		t.Fatalf("expected 0 observations for guard-rejected inputs, got %d", len(tr.byKey))
	}

	// Unmatched departure (sched far outside [-5m, +35m] window) must not record.
	tr.observeDir(53, "", 7340, 0, []float64{120}, []string{"12:30"}, now, nil)
	if len(tr.byKey) != 0 {
		t.Fatalf("expected 0 observations for unmatched schedule, got %d", len(tr.byKey))
	}

	// Empty lineCode falls back to numeric lineID when a match succeeds.
	tr.observeDir(53, "", 7340, 0, []float64{120}, []string{"10:00"}, now, nil)
	if len(tr.byKey) != 1 {
		t.Fatalf("expected 1 observation, got %d", len(tr.byKey))
	}
	for _, v := range tr.byKey {
		if v.LineCode != "53" {
			t.Fatalf("expected fallback LineCode \"53\", got %q", v.LineCode)
		}
	}

	// Retention cutoff pruning: prefill > movDelayMaxObs with old (expired) and fresh entries.
	trPrune := newMovDelayTracker(t.TempDir())
	trPrune.lastSave = now // avoid disk write during bulk test
	expiredAt := now.Add(-movDelayRetention - time.Hour).Unix()
	freshAt := now.Add(-time.Hour).Unix()
	const expiredCount = 500
	for i := 0; i < movDelayMaxObs; i++ {
		obsAt := freshAt
		if i < expiredCount {
			obsAt = expiredAt
		}
		k := [3]int64{53, 7340, int64(100000 + i)}
		trPrune.byKey[k] = movDelayObs{
			LineID:     53,
			LineCode:   "C-10",
			StopID:     7340,
			SchedUnix:  k[2],
			ObservedAt: obsAt,
			EtaSec:     120,
			DelaySec:   60,
			Source:     "moventis_sched",
		}
	}
	// Adding one more triggers len(byKey) > movDelayMaxObs and prunes all expired entries.
	trPrune.observeDir(53, "C-10", 7340, 0, []float64{120}, []string{"10:00"}, now, nil)
	wantAfterPrune := movDelayMaxObs - expiredCount + 1
	if len(trPrune.byKey) != wantAfterPrune {
		t.Fatalf("expected %d observations after retention pruning, got %d", wantAfterPrune, len(trPrune.byKey))
	}
	for _, v := range trPrune.byKey {
		if v.ObservedAt == expiredAt {
			t.Fatalf("expired observation survived retention pruning")
		}
	}

	// Cap eviction: when all entries are fresh and count exceeds movDelayMaxObs, oldest are evicted.
	trCap := newMovDelayTracker(t.TempDir())
	trCap.lastSave = now
	baseUnix := now.Add(-3 * time.Hour).Unix()
	for i := 0; i < movDelayMaxObs+5; i++ {
		k := [3]int64{53, 7340, int64(200000 + i)}
		trCap.byKey[k] = movDelayObs{
			LineID:     53,
			LineCode:   "C-10",
			StopID:     7340,
			SchedUnix:  k[2],
			ObservedAt: baseUnix + int64(i),
			EtaSec:     120,
			DelaySec:   60,
			Source:     "moventis_sched",
		}
	}
	trCap.observeDir(53, "C-10", 7340, 0, []float64{120}, []string{"10:00"}, now, nil)
	if len(trCap.byKey) != movDelayMaxObs {
		t.Fatalf("expected cap eviction to keep %d observations, got %d", movDelayMaxObs, len(trCap.byKey))
	}
	// The 6 oldest (i = 0..5) must be evicted; newest (observed at now) must remain.
	for i := 0; i < 6; i++ {
		if _, exists := trCap.byKey[[3]int64{53, 7340, int64(200000 + i)}]; exists {
			t.Fatalf("expected oldest entry i=%d to be evicted", i)
		}
	}
	schedKey := [3]int64{53, 7340, now.Unix()}
	if _, exists := trCap.byKey[schedKey]; !exists {
		t.Fatalf("expected newest observation at %v to be retained after cap eviction", now)
	}
}

func TestMovDelayReportWithStaticEdgeCases(t *testing.T) {
	now := time.Date(2026, 11, 25, 14, 0, 0, 0, madrid)

	// 1. Hours clamping (<= 0 -> 24, > 168 -> 168) and zero-observation summary nulling.
	empty := newMovDelayTracker("")
	repLow := empty.reportWithStatic(0, now, nil)
	sumLow := repLow.ObjAt("summary")
	if sumLow.Num("hours") != 24 || sumLow.Num("observations") != 0 {
		t.Fatalf("hours<=0 summary = %s, want hours=24 observations=0", toJSON(sumLow))
	}
	for _, field := range []string{"earlyPct", "onTimePct", "latePct", "severeLatePct", "avgDelayMins", "medianDelayMins", "maxDelayMins"} {
		if sumLow.Get(field) != nil {
			t.Errorf("empty summary %q = %#v, want nil", field, sumLow.Get(field))
		}
	}
	repHigh := empty.reportWithStatic(500, now, nil)
	if repHigh.ObjAt("summary").Num("hours") != 168 {
		t.Fatalf("hours>168 = %v, want 168", repHigh.ObjAt("summary").Num("hours"))
	}

	// 2. All 6 histogram buckets, minStopObs filtering, and line/stop sort tie-breakers.
	tr := newMovDelayTracker("")
	addObs := func(lineID int, code string, stopID int, schedOffset time.Duration, delaySec int) {
		sched := now.Add(schedOffset).Unix()
		tr.byKey[[3]int64{int64(lineID), int64(stopID), sched}] = movDelayObs{
			LineID:     lineID,
			LineCode:   code,
			StopID:     stopID,
			SchedUnix:  sched,
			ObservedAt: now.Add(-10 * time.Minute).Unix(),
			EtaSec:     60,
			DelaySec:   delaySec,
			Source:     "moventis_sched",
		}
	}

	// Stop 100 (line L2): 2 obs with delays -120s (early) and +600s (late15) -> avg 4.0 min, max 10.0 min.
	addObs(2, "L2", 100, -10*time.Minute, -120)
	addObs(2, "L2", 100, -20*time.Minute, 600)

	// Stop 200 (line L1): 2 obs with delays +240s (late15) and +240s (late15) -> avg 4.0 min, max 4.0 min.
	// Ties L2 on avg (4.0 min) to exercise byLine code tie-breaker (L1 < L2) and byStop max tie-breaker (10.0 > 4.0).
	addObs(1, "L1", 200, -10*time.Minute, 240)
	addObs(1, "L1", 200, -20*time.Minute, 240)

	// Stop 201 (line L1): identical avg (4.0) and max (4.0) to Stop 200 -> exercises stopID tie-breaker (200 < 201).
	addObs(1, "L1", 201, -10*time.Minute, 240)
	addObs(1, "L1", 201, -20*time.Minute, 240)

	// Stop 150 (line L0): identical avg (4.0) and max (4.0) to Stop 200/201 -> exercises lineCode tie-breaker (L0 < L1).
	addObs(3, "L0", 150, -10*time.Minute, 240)
	addObs(3, "L0", 150, -20*time.Minute, 240)

	// Additional multi-obs stop covering remaining buckets: onTime (60s), late30 (1200s), late60 (2400s), lateOver60 (4000s).
	addObs(4, "L4", 400, -10*time.Minute, 60)
	addObs(4, "L4", 400, -20*time.Minute, 1200)
	addObs(4, "L4", 400, -30*time.Minute, 2400)
	addObs(4, "L4", 400, -40*time.Minute, 4000)

	// Single-observation stop (must be filtered out because multiObsStops >= 3 -> minStopObs = 2).
	addObs(5, "L5", 500, -10*time.Minute, 180)

	rep := tr.reportWithStatic(24, now, nil)
	buckets := rep.ObjAt("summary").ObjAt("buckets")
	if buckets.Num("early") != 1 || buckets.Num("onTime") != 2 || buckets.Num("late15") != 7 ||
		buckets.Num("late30") != 1 || buckets.Num("late60") != 1 || buckets.Num("lateOver60") != 1 {
		t.Fatalf("unexpected histogram buckets: %s", toJSON(buckets))
	}

	// Verify byLine tie-breaker: L4 (avg ~31.9) first, then L0, L1, L2 (all avg 4.0, sorted by code), then L5 (3.0).
	byLine := rep.Arr("byLine")
	wantLines := []string{"L4", "L0", "L1", "L2", "L5"}
	if len(byLine) != len(wantLines) {
		t.Fatalf("byLine len = %d, want %d", len(byLine), len(wantLines))
	}
	for i, want := range wantLines {
		if got := byLine[i].(*Obj).Str("lineCode"); got != want {
			t.Errorf("byLine[%d].lineCode = %q, want %q", i, got, want)
		}
	}

	// Verify minStopObs excluded stop 500 and byStop tie-breakers ordered stops deterministically:
	// 400 (highest avg) -> 100 (avg 4, max 10) -> 150 (avg 4, max 4, L0) -> 200 (avg 4, max 4, L1, id 200) -> 201 (avg 4, max 4, L1, id 201).
	byStop := rep.Arr("byStop")
	wantStops := []string{"400", "100", "150", "200", "201"}
	if len(byStop) != len(wantStops) {
		t.Fatalf("byStop len = %d, want %d (stop 500 should be filtered by minStopObs)", len(byStop), len(wantStops))
	}
	for i, want := range wantStops {
		if got := byStop[i].(*Obj).Str("stopId"); got != want {
			t.Errorf("byStop[%d].stopId = %q, want %q", i, got, want)
		}
	}

	// 3. 100-stop truncation (movMaxReportStops = 100).
	trMany := newMovDelayTracker("")
	for i := 1; i <= movMaxReportStops+5; i++ {
		sched := now.Add(-time.Duration(i) * time.Second).Unix()
		trMany.byKey[[3]int64{53, int64(i), sched}] = movDelayObs{
			LineID:     53,
			LineCode:   "C-10",
			StopID:     i,
			SchedUnix:  sched,
			ObservedAt: now.Add(-5 * time.Minute).Unix(),
			EtaSec:     60,
			DelaySec:   120,
			Source:     "moventis_sched",
		}
	}
	repMany := trMany.reportWithStatic(24, now, nil)
	if len(repMany.Arr("byStop")) != movMaxReportStops {
		t.Fatalf("expected byStop truncated to %d, got %d", movMaxReportStops, len(repMany.Arr("byStop")))
	}
	if repMany.Num("stopsTotal") != movMaxReportStops+5 || repMany.Num("bottleneckStopsTotal") != 0 || repMany.ObjAt("bottleneckRule").Num("avgDelayMins") != 3 {
		t.Fatalf("totals of the stops left out: %s", toJSON(O("a", repMany.Get("stopsTotal"), "b", repMany.Get("bottleneckStopsTotal"))))
	}
}

func TestMovDelayLineStats24h(t *testing.T) {
	now := time.Date(2026, 11, 25, 14, 0, 0, 0, madrid)

	// Nil receiver and empty lineCode guards.
	var nilTr *movDelayTracker
	if got := nilTr.lineStats24h("C-10", now); got != nil {
		t.Fatalf("nil tracker lineStats24h = %v, want nil", got)
	}
	tr := newMovDelayTracker("")
	if got := tr.lineStats24h("", now); got != nil {
		t.Fatalf("empty lineCode lineStats24h = %v, want nil", got)
	}
	if got := tr.lineStats24h("C-10", now); got != nil {
		t.Fatalf("empty window lineStats24h = %v, want nil", got)
	}

	// Populate: 1 early (-120s), 1 on-time (60s), 1 late (300s), 1 out-of-24h-window, 1 other line.
	tr.byKey[[3]int64{53, 1, 1}] = movDelayObs{LineID: 53, LineCode: "C-10", StopID: 1, SchedUnix: 1, ObservedAt: now.Add(-1 * time.Hour).Unix(), DelaySec: -120}
	tr.byKey[[3]int64{53, 1, 2}] = movDelayObs{LineID: 53, LineCode: "C-10", StopID: 1, SchedUnix: 2, ObservedAt: now.Add(-2 * time.Hour).Unix(), DelaySec: 60}
	tr.byKey[[3]int64{53, 1, 3}] = movDelayObs{LineID: 53, LineCode: "C-10", StopID: 1, SchedUnix: 3, ObservedAt: now.Add(-3 * time.Hour).Unix(), DelaySec: 300}
	tr.byKey[[3]int64{53, 1, 4}] = movDelayObs{LineID: 53, LineCode: "C-10", StopID: 1, SchedUnix: 4, ObservedAt: now.Add(-25 * time.Hour).Unix(), DelaySec: 600}
	tr.byKey[[3]int64{57, 1, 5}] = movDelayObs{LineID: 57, LineCode: "C-20", StopID: 1, SchedUnix: 5, ObservedAt: now.Add(-1 * time.Hour).Unix(), DelaySec: 600}

	// Case-insensitive match for "c-10".
	got := tr.lineStats24h("c-10", now)
	if got == nil {
		t.Fatalf("expected non-nil lineStats24h for c-10")
	}
	if got.Num("totalVisits") != 3 || got.Num("totalSamples") != 3 {
		t.Fatalf("totalVisits/totalSamples = %v/%v, want 3/3", got.Num("totalVisits"), got.Num("totalSamples"))
	}
	// Delays in minutes: -2, +1, +5 -> avg = 4/3 = 1.3 min; each bucket = 33.3%.
	if got.Num("avgDelayMins") != 1.3 || got.Num("earlyPct") != 33.3 || got.Num("onTimePct") != 33.3 || got.Num("latePct") != 33.3 {
		t.Fatalf("unexpected lineStats24h: %s", toJSON(got))
	}
}

func TestMovDelayPersistenceMalformedLoadAndSaveRetryFailure(t *testing.T) {
	// Empty dir load/save are safe no-ops.
	emptyDirTr := newMovDelayTracker("")
	emptyDirTr.dirty = true
	emptyDirTr.save(true)

	// Malformed JSON on disk is ignored gracefully by load().
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "delays.json"), []byte(`{not-valid-json`), 0o644); err != nil {
		t.Fatalf("write malformed delays.json: %v", err)
	}
	loaded := newMovDelayTracker(badDir)
	if len(loaded.byKey) != 0 {
		t.Fatalf("expected 0 entries after malformed JSON load, got %d", len(loaded.byKey))
	}

	// save(true) failure triggers writeJSONAtomicWithRetry rollback, resetting dirty=true and lastSave=zero.
	failDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(failDir, "delays.json"), 0o755); err != nil {
		t.Fatalf("mkdir delays.json blocker: %v", err)
	}
	trFail := &movDelayTracker{
		dir: failDir,
		byKey: map[[3]int64]movDelayObs{
			{53, 7340, 1000}: {LineID: 53, LineCode: "C-10", StopID: 7340, SchedUnix: 1000, ObservedAt: time.Now().Unix(), DelaySec: 60},
		},
		dirty:    true,
		lastSave: time.Now(),
	}
	trFail.save(true)
	if !trFail.dirty {
		t.Fatalf("expected dirty=true after save failure rollback")
	}
	if !trFail.lastSave.IsZero() {
		t.Fatalf("expected lastSave to be reset to zero after save failure rollback, got %v", trFail.lastSave)
	}

	// matchMovSched empty and invalid HH:MM entries.
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid)
	if _, ok := matchMovSched(nil, now, movDelayMaxEarly, movDelayMaxLate); ok {
		t.Fatalf("expected false for empty sched")
	}
	if _, ok := matchMovSched([]string{"not-a-time"}, now, movDelayMaxEarly, movDelayMaxLate); ok {
		t.Fatalf("expected false for invalid HH:MM sched")
	}
}

func TestMovDelaySourcePrecedenceAndGpsProgress(t *testing.T) {
	tr := newMovDelayTracker("")
	base := time.Date(2026, 12, 20, 14, 0, 0, 0, madrid)
	sched := base.Add(-2 * time.Minute) // scheduled 13:58:00
	key := [3]int64{53, 7164, sched.Unix()}

	// 1. Operator prediction (gencat_gtfs) must NOT be overwritten by AMB GPS even with smaller ETA.
	tr.recordObs(53, "C-10", 7164, sched, 180, base, "gencat_gtfs")
	tr.recordObs(53, "C-10", 7164, sched, 30, base.Add(2*time.Minute), "amb_gps_gtfs")
	tr.recordObs(53, "C-10", 7164, sched, 15, base.Add(3*time.Minute), "amb_gps_sched")
	got := tr.byKey[key]
	if got.Source != "gencat_gtfs" || got.EtaSec != 180 || got.ObservedAt != base.Unix() {
		t.Fatalf("AMB GPS overwrote gencat_gtfs prediction: %+v", got)
	}

	// Same protection for moventis_sched.
	sched2 := base.Add(-1 * time.Minute)
	key2 := [3]int64{53, 7164, sched2.Unix()}
	tr.recordObs(53, "C-10", 7164, sched2, 120, base, "moventis_sched")
	tr.recordObs(53, "C-10", 7164, sched2, 20, base.Add(time.Minute), "amb_gps_gtfs")
	got2 := tr.byKey[key2]
	if got2.Source != "moventis_sched" || got2.EtaSec != 120 {
		t.Fatalf("AMB GPS overwrote moventis_sched prediction: %+v", got2)
	}

	// 2. AMB GPS entry must NOT be refreshed by an identical ETA at a later timestamp,
	//    but MUST be updated by a strictly smaller ETA.
	sched3 := base.Add(-3 * time.Minute)
	key3 := [3]int64{53, 7164, sched3.Unix()}
	tr.recordObs(53, "C-10", 7164, sched3, 60, base, "amb_gps_gtfs")
	initial := tr.byKey[key3]
	// Same ETA 5 minutes later (stationary GPS ping) -> must be rejected.
	tr.recordObs(53, "C-10", 7164, sched3, 60, base.Add(5*time.Minute), "amb_gps_gtfs")
	afterEqual := tr.byKey[key3]
	if afterEqual.ObservedAt != initial.ObservedAt || afterEqual.DelaySec != initial.DelaySec {
		t.Fatalf("equal-ETA AMB GPS refreshed observation: before=%+v after=%+v", initial, afterEqual)
	}
	// Strictly smaller ETA -> accepted.
	tCloser := base.Add(30 * time.Second)
	tr.recordObs(53, "C-10", 7164, sched3, 30, tCloser, "amb_gps_gtfs")
	afterCloser := tr.byKey[key3]
	if afterCloser.EtaSec != 30 || afterCloser.ObservedAt != tCloser.Unix() {
		t.Fatalf("strictly smaller AMB GPS ETA should update: %+v", afterCloser)
	}

	// 3. Operator prediction ALWAYS replaces an existing AMB GPS entry, even with a larger ETA.
	tPred := base.Add(40 * time.Second)
	tr.recordObs(53, "C-10", 7164, sched3, 240, tPred, "gencat_gtfs")
	afterPred := tr.byKey[key3]
	if afterPred.Source != "gencat_gtfs" || afterPred.EtaSec != 240 || afterPred.ObservedAt != tPred.Unix() {
		t.Fatalf("operator prediction should replace AMB GPS entry: %+v", afterPred)
	}
}

func TestMovDelayReportTelemetryLabels(t *testing.T) {
	now := time.Date(2026, 12, 20, 14, 0, 0, 0, madrid)

	// Empty window keeps predicted / prediction_vs_timetable.
	empty := newMovDelayTracker("")
	emptySum := empty.reportWithStatic(24, now, nil).ObjAt("summary")
	if emptySum.Str("tier") != "predicted" || emptySum.Str("source") != "prediction_vs_timetable" {
		t.Fatalf("empty window labels = (%q, %q), want (predicted, prediction_vs_timetable)",
			emptySum.Str("tier"), emptySum.Str("source"))
	}

	// Prediction-only window.
	predOnly := newMovDelayTracker("")
	predOnly.recordObs(53, "C-10", 7164, now.Add(-10*time.Minute), 60, now.Add(-9*time.Minute), "gencat_gtfs")
	predOnly.recordObs(53, "C-10", 7164, now.Add(-20*time.Minute), 60, now.Add(-19*time.Minute), "moventis_sched")
	predSum := predOnly.reportWithStatic(24, now, nil).ObjAt("summary")
	if predSum.Str("tier") != "predicted" || predSum.Str("source") != "prediction_vs_timetable" {
		t.Fatalf("prediction-only labels = (%q, %q), want (predicted, prediction_vs_timetable)",
			predSum.Str("tier"), predSum.Str("source"))
	}

	// GPS-only window.
	gpsOnly := newMovDelayTracker("")
	gpsOnly.recordObs(53, "C-10", 7164, now.Add(-10*time.Minute), 60, now.Add(-9*time.Minute), "amb_gps_gtfs")
	gpsOnly.recordObs(53, "C-10", 7164, now.Add(-20*time.Minute), 60, now.Add(-19*time.Minute), "amb_gps_sched")
	gpsSum := gpsOnly.reportWithStatic(24, now, nil).ObjAt("summary")
	if gpsSum.Str("tier") != "estimated" || gpsSum.Str("source") != "amb_gps_vs_timetable" {
		t.Fatalf("GPS-only labels = (%q, %q), want (estimated, amb_gps_vs_timetable)",
			gpsSum.Str("tier"), gpsSum.Str("source"))
	}

	// Mixed window (prediction + AMB GPS).
	mixed := newMovDelayTracker("")
	mixed.recordObs(53, "C-10", 7164, now.Add(-10*time.Minute), 60, now.Add(-9*time.Minute), "gencat_gtfs")
	mixed.recordObs(53, "C-10", 7164, now.Add(-20*time.Minute), 60, now.Add(-19*time.Minute), "amb_gps_gtfs")
	mixedSum := mixed.reportWithStatic(24, now, nil).ObjAt("summary")
	if mixedSum.Str("tier") != "mixed" || mixedSum.Str("source") != "prediction_and_amb_gps_vs_timetable" {
		t.Fatalf("mixed window labels = (%q, %q), want (mixed, prediction_and_amb_gps_vs_timetable)",
			mixedSum.Str("tier"), mixedSum.Str("source"))
	}

	// Window scoping: an older GPS obs outside the requested window does not make a prediction-only window mixed.
	scoped := newMovDelayTracker("")
	scoped.recordObs(53, "C-10", 7164, now.Add(-30*time.Hour), 60, now.Add(-30*time.Hour), "amb_gps_gtfs")
	scoped.recordObs(53, "C-10", 7164, now.Add(-1*time.Hour), 60, now.Add(-1*time.Hour), "gencat_gtfs")
	scopedSum := scoped.reportWithStatic(24, now, nil).ObjAt("summary")
	if scopedSum.Str("tier") != "predicted" || scopedSum.Str("source") != "prediction_vs_timetable" {
		t.Fatalf("scoped 24h window labels = (%q, %q), want (predicted, prediction_vs_timetable)",
			scopedSum.Str("tier"), scopedSum.Str("source"))
	}
}

func TestMovMatchSchedMidnightRolloverDSTFallbackAndStrictRoute(t *testing.T) {
	gcOnce.Do(func() {})
	prevGC := gcLoaded
	gcLoaded = nil
	t.Cleanup(func() { gcLoaded = prevGC })

	t.Run("friday_to_saturday_rollover_poller_and_amb", func(t *testing.T) {
		fri := time.Date(2026, 11, 27, 23, 0, 0, 0, madrid)
		sat := time.Date(2026, 11, 28, 0, 2, 0, 0, madrid)
		wantSched := time.Date(2026, 11, 27, 23, 55, 0, 0, madrid)

		static := &movStatic{
			Lines: map[int]movLine{
				53: {ID: 53, Code: "C-10", Name: "MATARÓ - BARCELONA"},
			},
			Routes: map[int][]movRoute{
				53: {
					{
						LineID: 53, Trayecto: 1, Dest: "MATARÓ",
						Stops: []movStop{
							{ID: 7100, Name: "Origin", Lat: 41.4000, Lon: 2.1700, Km: 0},
							{ID: 7192, Name: "MidStop", Lat: 41.4080, Lon: 2.1700, Km: 0.9},
						},
						Shape: [][2]float64{{41.4000, 2.1700}, {41.4080, 2.1700}},
					},
					{
						LineID: 53, Trayecto: 2, Dest: "BCN",
						Stops: []movStop{
							{ID: 7200, Name: "Mataro", Lat: 41.5400, Lon: 2.4400, Km: 0},
							{ID: 7201, Name: "BCN", Lat: 41.4000, Lon: 2.1700, Km: 30.0},
						},
					},
				},
			},
		}

		p := &movPoller{
			lineIDs: []int{53},
			delays:  newMovDelayTracker(""),
			sched:   newMovSchedStore(""),
			preds:   map[[3]int]movPrediction{},
		}
		// Seed Friday (wkd) 23:55 in rolling cache.
		p.sched.record(7192, []movStopETA{
			{LineID: 53, Dest: "Mataró", Sched: []string{"23:55"}},
		}, fri)

		// At Saturday 00:02, live response carries Saturday's 23:40 and a bus
		// arriving in 3 min (expected 00:05 -> +10 min vs Friday 23:55).
		p.record(static, 7192, []movStopETA{
			{LineID: 53, Dest: "Mataró", EtaSec: []float64{180}},
			{LineID: 53, Dest: "(C10) BCN - MATARÓ", Sched: []string{"23:40"}},
		}, sat)

		obs, ok := p.delays.byKey[[3]int64{53, 7192, wantSched.Unix()}]
		if !ok {
			t.Fatalf("expected observation matched to Friday 23:55 (%d), got keys=%+v", wantSched.Unix(), p.delays.byKey)
		}
		if obs.DelaySec != 600 {
			t.Fatalf("expected +600s (+10m) delay vs Friday 23:55, got %ds", obs.DelaySec)
		}

		// AMB GPS fallback should also match Friday 23:55, not Saturday 23:40.
		ambPoller := &movPoller{
			lineIDs: []int{53},
			delays:  newMovDelayTracker(""),
			sched:   newMovSchedStore(""),
			preds:   map[[3]int]movPrediction{},
		}
		ambPoller.sched.record(7192, []movStopETA{
			{LineID: 53, Dest: "Mataró", Sched: []string{"23:55"}},
		}, fri)
		ambPoller.sched.record(7192, []movStopETA{
			{LineID: 53, Dest: "Mataró", Sched: []string{"23:40"}},
		}, sat)
		veh := ambVeh{
			VehID:      "AMB-1",
			Lat:        41.4040,
			Lon:        2.1700,
			Bearing:    0,
			HasBearing: true,
			SpeedKmh:   20,
			ObservedAt: sat,
			MoveAt:     sat,
		}
		recordAmbVehDelay(ambPoller, static, 53, "C-10", static.Routes[53], veh, sat, nil)
		ambObs, ok := ambPoller.delays.byKey[[3]int64{53, 7192, wantSched.Unix()}]
		if !ok || ambObs.Source != "amb_gps_sched" {
			t.Fatalf("expected AMB observation matched to Friday 23:55 (amb_gps_sched), got %+v", ambPoller.delays.byKey)
		}
	})

	t.Run("dst_autumn_fallback_matches_cest_and_cet", func(t *testing.T) {
		// 2026-10-25 is Europe/Madrid autumn fall-back (02:00-02:59 happens twice).
		cest0230 := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC) // 02:30 CEST (+02:00)
		cet0230 := time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC)  // 02:30 CET  (+01:00)
		sched := []string{"01:55", "02:30"}

		gotCEST, ok := matchMovSched(sched, cest0230, movDelayMaxEarly, movDelayMaxLate)
		if !ok || !gotCEST.Equal(cest0230) {
			t.Fatalf("CEST fallback match = (%v, %v), want (%v, true)", gotCEST.In(madrid), ok, cest0230.In(madrid))
		}
		gotCET, ok := matchMovSched(sched, cet0230, movDelayMaxEarly, movDelayMaxLate)
		if !ok || !gotCET.Equal(cet0230) {
			t.Fatalf("CET fallback match = (%v, %v), want (%v, true)", gotCET.In(madrid), ok, cet0230.In(madrid))
		}

		// Spring-forward nonexistent hour (2026-03-29 02:30): neither +/-1h
		// probe matches the missing wall-clock hour, so behavior matches
		// localTimeToUtcDate unchanged (does not match 03:30 CEST).
		wantSpring := time.UnixMilli(localTimeToUtcDate(2026, 2, 29, 2, 30, 0))
		if got, ok := matchMovSched([]string{"02:30"}, wantSpring, movDelayMaxEarly, movDelayMaxLate); !ok || !got.Equal(wantSpring) {
			t.Fatalf("spring-forward nonexistent 02:30 match = (%v, %v), want (%v, true)", got.In(madrid), ok, wantSpring.In(madrid))
		}
		if got, ok := matchMovSched([]string{"02:30"}, wantSpring.Add(time.Hour), movDelayMaxEarly, movDelayMaxLate); ok {
			t.Fatalf("spring-forward nonexistent 02:30 unexpectedly matched +1h probe: %v", got.In(madrid))
		}
	})

	t.Run("strict_route_rejects_unrecognized_destination_from_dir0", func(t *testing.T) {
		now := time.Date(2026, 11, 25, 18, 0, 0, 0, madrid)
		static := &movStatic{
			Lines: map[int]movLine{
				53: {ID: 53, Code: "C-10", Name: "MATARÓ - BARCELONA"},
			},
			Routes: map[int][]movRoute{
				53: {
					{
						LineID: 53, Trayecto: 1, Dest: "MATARÓ",
						Stops: []movStop{
							{ID: 7100, Name: "Origin", Lat: 41.4000, Lon: 2.1700, Km: 0},
							{ID: 7192, Name: "MidStop", Lat: 41.4080, Lon: 2.1700, Km: 0.9},
						},
						Shape: [][2]float64{{41.4000, 2.1700}, {41.4080, 2.1700}},
					},
					{
						LineID: 53, Trayecto: 2, Dest: "BCN",
						Stops: []movStop{
							{ID: 7200, Name: "Mataro", Lat: 41.5400, Lon: 2.4400, Km: 0},
							{ID: 7201, Name: "BCN", Lat: 41.4000, Lon: 2.1700, Km: 30.0},
						},
					},
				},
			},
		}

		p := &movPoller{
			lineIDs: []int{53},
			delays:  newMovDelayTracker(""),
			sched:   newMovSchedStore(""),
			preds:   map[[3]int]movPrediction{},
		}
		p.sched.record(7192, []movStopETA{
			{LineID: 53, Dest: "ESTACIO DEL NORD", Sched: []string{"18:04"}},
		}, now)

		p.record(static, 7192, []movStopETA{
			{LineID: 53, Dest: "Mataró", EtaSec: []float64{600}},
			{LineID: 53, Dest: "ESTACIO DEL NORD", Sched: []string{"18:04"}},
		}, now)
		if len(p.delays.byKey) != 0 {
			t.Fatalf("unrecognized destination leaked into dir 0 delay scoring: %+v", p.delays.byKey)
		}

		veh := ambVeh{
			VehID:      "AMB-1",
			Lat:        41.4040,
			Lon:        2.1700,
			Bearing:    0,
			HasBearing: true,
			SpeedKmh:   20,
			ObservedAt: now,
		}
		recordAmbVehDelay(p, static, 53, "C-10", static.Routes[53], veh, now, nil)
		if len(p.delays.byKey) != 0 {
			t.Fatalf("unrecognized destination leaked into AMB dir 0 delay scoring: %+v", p.delays.byKey)
		}
	})
}
