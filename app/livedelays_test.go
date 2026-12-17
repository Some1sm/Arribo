package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveDelaysStoreReportAndDedup(t *testing.T) {
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid)

	// Record AMB delays: trip1 on time (+1m), duplicate within 3 min ignored,
	// trip2 late (+8m), implausible (+400m) dropped.
	s.record(ambAgencyID, "B25", "Pomar", "t1", 60, t0)
	s.record(ambAgencyID, "B25", "Pomar", "t1", 120, t0.Add(1*time.Minute)) // deduped
	s.record(ambAgencyID, "B25", "Pomar", "t2", 480, t0.Add(30*time.Second))
	s.record(ambAgencyID, "B25", "Pomar", "t3", 24000, t0.Add(40*time.Second)) // implausible

	// Record TRAM Trambaix delay (+2m) and Sagalés delay (+6m).
	s.record(tramTbxAgencyID, "T1", "Francesc Macià", "tr1", 120, t0)
	s.record(sagalesAgencyID, "400", "Granollers", "v100", 360, t0)

	reps := s.operatorReports(24, nil, t0.Add(5*time.Minute))
	if len(reps) != 3 {
		t.Fatalf("expected 3 active operators (amb, tram_tbx, sagales), got %d", len(reps))
	}
	byID := map[string]*Obj{}
	for _, r := range reps {
		o := r.(*Obj)
		byID[o.Str("id")] = o
	}
	amb := byID[ambAgencyID]
	if amb == nil || amb.Num("visits") != 2 || amb.Num("avgDelay") != 4.5 || amb.Num("onTimePct") != 50 {
		t.Fatalf("unexpected AMB report: %s", toJSON(amb))
	}
	if len(amb.Arr("worstStations")) != 1 {
		t.Errorf("expected 1 worst station for AMB, got %d", len(amb.Arr("worstStations")))
	}
	tbx := byID[tramTbxAgencyID]
	if tbx == nil || tbx.Num("visits") != 1 || tbx.Num("onTimePct") != 100 {
		t.Fatalf("unexpected TRAM Trambaix report: %s", toJSON(tbx))
	}
	sag := byID[sagalesAgencyID]
	if sag == nil || sag.Num("visits") != 1 || sag.Num("avgDelay") != 6 {
		t.Fatalf("unexpected Sagalés report: %s", toJSON(sag))
	}

	// Line drill-down for AMB B25.
	lr := s.lineReport(ambAgencyID, "B25", 24, t0.Add(5*time.Minute))
	if lr.Num("visits") != 2 || len(lr.Arr("stations")) != 1 || len(lr.Arr("byHour")) != 1 {
		t.Fatalf("unexpected AMB B25 lineReport: %s", toJSON(lr))
	}
}

func TestLiveDelaysSevereExactFiveMinuteBoundary(t *testing.T) {
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid)

	// Exact 5.0 min (300s) must count as severe (>= 5.0 min).
	s.record(sagalesAgencyID, "400", "Granollers", "v-exact5", 300, t0)
	// Below 5.0 min (4.0 min = 240s) is late (> 3 min) but not severe.
	s.record(ambAgencyID, "B25", "Pomar", "v-below5", 240, t0)

	reps := s.networkReports(24, nil, t0.Add(5*time.Minute))
	byID := map[string]*Obj{}
	for _, r := range reps {
		o := r.(*Obj)
		stats := o.ObjAt("agencyStats")
		byID[o.Str("agencyId")] = stats
	}

	sag := byID[sagalesAgencyID]
	if sag == nil || sag.Num("latePct") != 100 || sag.Num("severeLatePct") != 100 {
		t.Fatalf("expected 300s (5.0 min) sample to be severeLatePct=100, got %s", toJSON(sag))
	}
	amb := byID[ambAgencyID]
	if amb == nil || amb.Num("latePct") != 100 || amb.Num("severeLatePct") != 0 {
		t.Fatalf("expected 240s (4.0 min) sample to be latePct=100 and severeLatePct=0, got %s", toJSON(amb))
	}
}

func TestPruneLiveDelaySamples(t *testing.T) {
	base := []liveDelaySample{
		{TsMs: 1000, Line: "B25", DelayMins: 1},
		{TsMs: 2000, Line: "B25", DelayMins: 2},
		{TsMs: 3000, Line: "B25", DelayMins: 3},
		{TsMs: 4000, Line: "B25", DelayMins: 4},
	}

	// No pruning needed: returns original slice untouched.
	unchanged := pruneLiveDelaySamples(base, 500, 10)
	if len(unchanged) != 4 || &unchanged[0] != &base[0] {
		t.Fatalf("expected original slice returned when no pruning needed, got len=%d", len(unchanged))
	}

	// Cutoff only: drops samples < 2500.
	byAge := pruneLiveDelaySamples(base, 2500, 10)
	if len(byAge) != 2 || byAge[0].TsMs != 3000 || byAge[1].TsMs != 4000 {
		t.Fatalf("unexpected age-pruned slice: %+v", byAge)
	}

	// Cap only: keeps the most recent 2 samples.
	byCap := pruneLiveDelaySamples(base, 0, 2)
	if len(byCap) != 2 || byCap[0].TsMs != 3000 || byCap[1].TsMs != 4000 {
		t.Fatalf("unexpected cap-pruned slice: %+v", byCap)
	}

	// Combined cap + cutoff: cap takes last 3 ([2000, 3000, 4000]), cutoff drops 2000.
	combined := pruneLiveDelaySamples(base, 2500, 3)
	if len(combined) != 2 || combined[0].TsMs != 3000 || combined[1].TsMs != 4000 {
		t.Fatalf("unexpected combined-pruned slice: %+v", combined)
	}
}

func TestLiveDelaysInitPathFormatsAndCorrupt(t *testing.T) {
	now := time.Now()
	freshTs := now.Add(-1 * time.Hour).UnixMilli()
	staleTs := now.Add(-liveDelayMaxAge - time.Hour).UnixMilli()

	// Nil receiver / empty path / missing file are safe no-ops.
	var nilStore *liveDelaysStore
	nilStore.initPath(filepath.Join(t.TempDir(), "x.json"))
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	s.initPath("")
	s.initPath(filepath.Join(t.TempDir(), "does_not_exist.json"))
	if len(s.byAgency) != 0 {
		t.Fatalf("expected empty byAgency for missing file, got %d", len(s.byAgency))
	}

	// Corrupt JSON is ignored gracefully.
	corruptPath := filepath.Join(t.TempDir(), "corrupt.json")
	if err := os.WriteFile(corruptPath, []byte("{not valid json"), 0o644); err != nil {
		t.Fatal(err)
	}
	sCorrupt := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	sCorrupt.initPath(corruptPath)
	if len(sCorrupt.byAgency) != 0 {
		t.Fatalf("expected empty byAgency for corrupt JSON, got %d", len(sCorrupt.byAgency))
	}

	// Envelope format (liveDelayDiskFile) with mixed valid, expired, empty-line, and out-of-bounds samples.
	envPath := filepath.Join(t.TempDir(), "envelope.json")
	env := liveDelayDiskFile{
		Samples: map[string][]liveDelaySample{
			ambAgencyID: {
				{TsMs: freshTs, Line: " b25 ", Stop: "Pomar", DelayMins: 2.5},
				{TsMs: staleTs, Line: "B25", DelayMins: 1.0},  // expired
				{TsMs: freshTs, Line: "", DelayMins: 1.0},     // empty line
				{TsMs: freshTs, Line: "B25", DelayMins: 9999}, // exceeds maxMins
			},
		},
		Dropped: map[string]int{ambAgencyID: 7},
	}
	rawEnv, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, rawEnv, 0o644); err != nil {
		t.Fatal(err)
	}
	sEnv := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	sEnv.initPath(envPath)
	bkt := sEnv.byAgency[ambAgencyID]
	if bkt == nil || len(bkt.samples) != 1 || bkt.samples[0].Line != "B25" || bkt.dropped != 7 {
		t.Fatalf("unexpected envelope load: %+v", bkt)
	}

	// Legacy format (plain map[string][]liveDelaySample).
	legacyPath := filepath.Join(t.TempDir(), "legacy.json")
	legacy := map[string][]liveDelaySample{
		tramTbxAgencyID: {
			{TsMs: freshTs, Line: "t1", Stop: "Francesc Macià", DelayMins: 1.5},
		},
	}
	rawLegacy, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, rawLegacy, 0o644); err != nil {
		t.Fatal(err)
	}
	sLegacy := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	sLegacy.initPath(legacyPath)
	bktTbx := sLegacy.byAgency[tramTbxAgencyID]
	if bktTbx == nil || len(bktTbx.samples) != 1 || bktTbx.samples[0].Line != "T1" {
		t.Fatalf("unexpected legacy load: %+v", bktTbx)
	}
}

func TestLiveDelaysSaveAtomicAndRetryReset(t *testing.T) {
	now := time.Now()
	freshTs := now.Add(-10 * time.Minute).UnixMilli()
	staleTs := now.Add(-liveDelayMaxAge - time.Hour).UnixMilli()

	// Guard paths: nil receiver, empty path, not dirty, and throttled (!force).
	var nilStore *liveDelaysStore
	nilStore.save(true)

	dir := t.TempDir()
	savePath := filepath.Join(dir, "nested", "live_delays.json")
	s := &liveDelaysStore{
		path:     savePath,
		dirty:    false,
		lastSave: now,
		byAgency: map[string]*liveDelayBucket{
			ambAgencyID: {
				samples: []liveDelaySample{
					{TsMs: staleTs, Line: "B25", DelayMins: 1.0},
					{TsMs: freshTs, Line: "B25", Stop: "Pomar", DelayMins: 3.5},
				},
				dropped: 3,
			},
		},
	}

	// Not dirty -> no file created.
	s.save(true)
	if _, err := os.Stat(savePath); !os.IsNotExist(err) {
		t.Fatalf("expected no file written when !dirty")
	}

	// Dirty but throttled (!force with recent lastSave) -> no file created.
	s.dirty = true
	s.save(false)
	if _, err := os.Stat(savePath); !os.IsNotExist(err) {
		t.Fatalf("expected no file written when throttled")
	}

	// Forced atomic save succeeds, clears dirty, removes .tmp, and prunes stale samples.
	s.save(true)
	if s.dirty || s.lastSave.IsZero() {
		t.Fatalf("expected dirty=false and non-zero lastSave after save, got dirty=%v lastSave=%v", s.dirty, s.lastSave)
	}
	if _, err := os.Stat(savePath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected .tmp file renamed away")
	}
	reloaded := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	reloaded.initPath(savePath)
	bkt := reloaded.byAgency[ambAgencyID]
	if bkt == nil || len(bkt.samples) != 1 || bkt.samples[0].TsMs != freshTs || bkt.dropped != 3 {
		t.Fatalf("unexpected reloaded snapshot: %+v", bkt)
	}

	// Mkdir failure: parent path is a regular file -> markRetry resets dirty=true and lastSave=zero.
	blockerFile := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blockerFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.path = filepath.Join(blockerFile, "live_delays.json")
	s.dirty = true
	s.lastSave = now
	s.save(true)
	if !s.dirty || !s.lastSave.IsZero() {
		t.Fatalf("expected retry reset on mkdir failure, got dirty=%v lastSave=%v", s.dirty, s.lastSave)
	}

	// Rename failure: target path is an existing directory -> markRetry resets dirty=true and lastSave=zero.
	targetDir := filepath.Join(dir, "target_is_dir")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	s.path = targetDir
	s.dirty = true
	s.lastSave = now
	s.save(true)
	if !s.dirty || !s.lastSave.IsZero() {
		t.Fatalf("expected retry reset on rename failure, got dirty=%v lastSave=%v", s.dirty, s.lastSave)
	}
}

func TestLiveDelaysLineStats24h(t *testing.T) {
	t0 := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid)

	// Nil receiver, empty args, unknown agency, and empty window return nil.
	var nilStore *liveDelaysStore
	if got := nilStore.lineStats24h(ambAgencyID, "B25", t0); got != nil {
		t.Fatalf("expected nil for nil store, got %v", got)
	}
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	if got := s.lineStats24h("", "B25", t0); got != nil {
		t.Fatalf("expected nil for empty agency, got %v", got)
	}
	if got := s.lineStats24h(ambAgencyID, "", t0); got != nil {
		t.Fatalf("expected nil for empty line, got %v", got)
	}
	if got := s.lineStats24h(ambAgencyID, "B25", t0); got != nil {
		t.Fatalf("expected nil for unknown agency, got %v", got)
	}

	// Populate samples: 1 stale (>24h), 1 other line, 1 early (-2m), 2 on-time (0m, +3m), 1 late (+6m).
	s.byAgency[ambAgencyID] = &liveDelayBucket{
		samples: []liveDelaySample{
			{TsMs: t0.Add(-25 * time.Hour).UnixMilli(), Line: "B25", DelayMins: 10.0}, // outside 24h
			{TsMs: t0.Add(-1 * time.Hour).UnixMilli(), Line: "H10", DelayMins: 10.0},  // different line
			{TsMs: t0.Add(-2 * time.Hour).UnixMilli(), Line: "B25", DelayMins: -2.0},  // early
			{TsMs: t0.Add(-90 * time.Minute).UnixMilli(), Line: "B25", DelayMins: 0.0},
			{TsMs: t0.Add(-60 * time.Minute).UnixMilli(), Line: "B25", DelayMins: 3.0}, // boundary on-time
			{TsMs: t0.Add(-30 * time.Minute).UnixMilli(), Line: "B25", DelayMins: 6.0}, // late
		},
	}

	// Line with zero matching samples returns nil.
	if got := s.lineStats24h(ambAgencyID, "NOPE", t0); got != nil {
		t.Fatalf("expected nil for line with 0 samples, got %v", got)
	}

	// Case-insensitive line lookup ("b25").
	stats := s.lineStats24h(ambAgencyID, "b25", t0)
	if stats == nil {
		t.Fatal("expected non-nil lineStats24h")
	}
	// avg = (-2 + 0 + 3 + 6) / 4 = 1.75 -> round1 = 1.8
	if stats.Num("totalVisits") != 4 || stats.Num("totalSamples") != 4 ||
		stats.Num("avgDelayMins") != 1.8 ||
		stats.Num("earlyPct") != 25 || stats.Num("onTimePct") != 50 || stats.Num("latePct") != 25 {
		t.Fatalf("unexpected lineStats24h: %s", toJSON(stats))
	}
}

func TestLiveDelaysNegativeOnlyMaxDelay(t *testing.T) {
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid)

	// Negative-only delays (-3.0m and -1.5m): maxDelay must be -1.5, not 0.0.
	s.record(ambAgencyID, "B25", "Pomar", "t1", -180, t0)
	s.record(ambAgencyID, "B25", "Pomar", "t2", -90, t0.Add(30*time.Second))

	opReps := s.operatorReports(24, nil, t0.Add(5*time.Minute))
	if len(opReps) != 1 {
		t.Fatalf("expected 1 operator report, got %d", len(opReps))
	}
	op := opReps[0].(*Obj)
	if op.Num("avgDelay") != -2.3 || op.Num("maxDelay") != -1.5 || op.Num("earlyPct") != 100 || op.Num("onTimePct") != 0 {
		t.Fatalf("unexpected negative-only operatorReport: %s", toJSON(op))
	}
	opLines := op.Arr("lines")
	if len(opLines) != 1 || opLines[0].(*Obj).Num("maxDelay") != -1.5 {
		t.Fatalf("unexpected negative-only operator line row: %s", toJSON(op))
	}
	opStops := op.Arr("worstStations")
	if len(opStops) != 1 || opStops[0].(*Obj).Num("maxDelay") != -1.5 {
		t.Fatalf("unexpected negative-only operator stop row: %s", toJSON(op))
	}

	lr := s.lineReport(ambAgencyID, "b25", 24, t0.Add(5*time.Minute))
	lrStops := lr.Arr("stations")
	if len(lrStops) != 1 || lrStops[0].(*Obj).Num("maxDelay") != -1.5 {
		t.Fatalf("unexpected negative-only lineReport station: %s", toJSON(lr))
	}

	netReps := s.networkReports(24, nil, t0.Add(5*time.Minute))
	if len(netReps) != 1 {
		t.Fatalf("expected 1 network report, got %d", len(netReps))
	}
	net := netReps[0].(*Obj)
	netStats := net.ObjAt("agencyStats")
	if netStats.Num("maxDelay") != -1.5 || netStats.Num("earlyPct") != 100 {
		t.Fatalf("unexpected negative-only network stats: %s", toJSON(netStats))
	}
	netLines := net.Arr("rankingMostDelayed")
	if len(netLines) != 1 || netLines[0].(*Obj).Num("maxDelay") != -1.5 {
		t.Fatalf("unexpected negative-only network line row: %s", toJSON(net))
	}
	netStops := net.Arr("allStopDelays")
	if len(netStops) != 1 || netStops[0].(*Obj).Num("maxDelay") != -1.5 {
		t.Fatalf("unexpected negative-only network stop row: %s", toJSON(net))
	}
}

func TestLiveDelaysSortingTieBreakingAndMinStopFilter(t *testing.T) {
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid)

	// Lines: L9 (avg +6m), L2 (avg +4m), L1 (avg +4m) -> expect L9, L1, L2.
	// Stops:
	//   - "SingleVisit": 1 visit (+20m) -> excluded (< 2 visits)
	//   - "Zebra": 2 visits (avg +4m)
	//   - "Alpha": 2 visits (avg +4m)
	//   - "Worst": 2 visits (avg +6m)
	//   Expect worstStations order: Worst, Alpha, Zebra.
	s.record(ambAgencyID, "L9", "Worst", "t1", 360, t0)
	s.record(ambAgencyID, "L9", "Worst", "t2", 360, t0.Add(10*time.Second))
	s.record(ambAgencyID, "L2", "Zebra", "t3", 240, t0.Add(20*time.Second))
	s.record(ambAgencyID, "L2", "Zebra", "t4", 240, t0.Add(30*time.Second))
	s.record(ambAgencyID, "L1", "Alpha", "t5", 240, t0.Add(40*time.Second))
	s.record(ambAgencyID, "L1", "Alpha", "t6", 240, t0.Add(50*time.Second))
	s.record(ambAgencyID, "L0", "SingleVisit", "t7", 1200, t0.Add(60*time.Second))

	opReps := s.operatorReports(24, nil, t0.Add(5*time.Minute))
	if len(opReps) != 1 {
		t.Fatalf("expected 1 operator report, got %d", len(opReps))
	}
	op := opReps[0].(*Obj)

	lines := op.Arr("lines")
	if len(lines) != 4 {
		t.Fatalf("expected 4 lines, got %d", len(lines))
	}
	wantLines := []string{"L0", "L9", "L1", "L2"}
	for i, want := range wantLines {
		if got := lines[i].(*Obj).Str("line"); got != want {
			t.Fatalf("lines[%d] = %q, want %q (all: %s)", i, got, want, toJSON(op))
		}
	}

	stops := op.Arr("worstStations")
	if len(stops) != 3 {
		t.Fatalf("expected 3 stops (>=2 visits, excluding SingleVisit), got %d: %s", len(stops), toJSON(op))
	}
	wantStops := []string{"Worst", "Alpha", "Zebra"}
	for i, want := range wantStops {
		if got := stops[i].(*Obj).Str("station"); got != want {
			t.Fatalf("worstStations[%d] = %q, want %q (all: %s)", i, got, want, toJSON(op))
		}
	}

	netReps := s.networkReports(24, nil, t0.Add(5*time.Minute))
	if len(netReps) != 1 {
		t.Fatalf("expected 1 network report, got %d", len(netReps))
	}
	netStops := netReps[0].(*Obj).Arr("allStopDelays")
	if len(netStops) != 3 {
		t.Fatalf("expected 3 network stops (>=2 visits), got %d", len(netStops))
	}
	if netStops[0].(*Obj).Str("stopName") != "Worst" {
		t.Fatalf("expected Worst first in network allStopDelays, got %s", netStops[0].(*Obj).Str("stopName"))
	}
}

func TestLiveDelaysZeroVisitsNilPercentages(t *testing.T) {
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid)
	// Active via feeds entry, but zero samples in window.
	feeds := map[string]*Obj{ambAgencyID: O("live", true)}

	opReps := s.operatorReports(24, feeds, t0)
	if len(opReps) != 1 {
		t.Fatalf("expected 1 active operator report with feed, got %d", len(opReps))
	}
	op := opReps[0].(*Obj)
	for _, k := range []string{"avgDelay", "maxDelay", "onTimePct", "earlyPct", "firstTs", "lastTs"} {
		if v := op.Get(k); v != nil {
			t.Fatalf("operatorReports[%q] = %#v, want nil for 0 visits", k, v)
		}
	}

	netReps := s.networkReports(24, feeds, t0)
	if len(netReps) != 1 {
		t.Fatalf("expected 1 active network report with feed, got %d", len(netReps))
	}
	stats := netReps[0].(*Obj).ObjAt("agencyStats")
	for _, k := range []string{"avgDelay", "maxDelay", "onTimePct", "earlyPct", "latePct", "severeLatePct"} {
		if v := stats.Get(k); v != nil {
			t.Fatalf("networkReports.agencyStats[%q] = %#v, want nil for 0 visits", k, v)
		}
	}
	if got := liveDelayPct(5, 0); got != nil {
		t.Fatalf("liveDelayPct(5, 0) = %#v, want nil", got)
	}
	if got := liveDelayPct(5, -1); got != nil {
		t.Fatalf("liveDelayPct(5, -1) = %#v, want nil", got)
	}
}
