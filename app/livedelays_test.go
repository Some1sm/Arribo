package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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
			tramTbsAgencyID: {
				{TsMs: freshTs, Line: " b25 ", Stop: "Pomar", DelayMins: 2.5},
				{TsMs: staleTs, Line: "B25", DelayMins: 1.0},  // expired
				{TsMs: freshTs, Line: "", DelayMins: 1.0},     // empty line
				{TsMs: freshTs, Line: "B25", DelayMins: 9999}, // exceeds maxMins
			},
		},
		Dropped: map[string]int{tramTbsAgencyID: 7},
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
	bkt := sEnv.byAgency[tramTbsAgencyID]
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

func TestLiveDelaysOutOfOrderRecordAndInitPath(t *testing.T) {
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	base := time.Now().Add(-2 * time.Hour).Truncate(time.Second)

	// Record timestamps out of order, including duplicate timestamps.
	s.record(tramTbsAgencyID, "B25", "S3", "t3", 180, base.Add(30*time.Minute))
	s.record(tramTbsAgencyID, "B25", "S1", "t1", 60, base.Add(10*time.Minute))
	s.record(tramTbsAgencyID, "B25", "S2a", "t2a", 120, base.Add(20*time.Minute))
	s.record(tramTbsAgencyID, "B25", "S2b", "t2b", 150, base.Add(20*time.Minute))
	s.record(tramTbsAgencyID, "B25", "S0", "t0", 30, base)

	bkt := s.byAgency[tramTbsAgencyID]
	if len(bkt.samples) != 5 {
		t.Fatalf("expected 5 samples, got %d", len(bkt.samples))
	}
	wantTrips := []string{"t0", "t1", "t2a", "t2b", "t3"}
	for i, want := range wantTrips {
		if bkt.samples[i].TripKey != want {
			t.Fatalf("samples[%d].TripKey = %q, want %q (all: %+v)", i, bkt.samples[i].TripKey, want, bkt.samples)
		}
		if i > 0 && bkt.samples[i].TsMs < bkt.samples[i-1].TsMs {
			t.Fatalf("samples not sorted at index %d: %d < %d", i, bkt.samples[i].TsMs, bkt.samples[i-1].TsMs)
		}
		wantDay, wantHour := madridDayHour(bkt.samples[i].TsMs)
		if bkt.samples[i].madridDay != wantDay || bkt.samples[i].madridHour != wantHour {
			t.Fatalf("samples[%d] precomputed (%d, %d) != (%d, %d)", i, bkt.samples[i].madridDay, bkt.samples[i].madridHour, wantDay, wantHour)
		}
	}

	// Verify JSON serialization preserves exact on-disk schema (no unexported fields).
	rawSample, err := json.Marshal(bkt.samples[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawSample), "madrid") {
		t.Fatalf("unexpected madrid field in JSON output: %s", rawSample)
	}

	// Persist unsorted samples to disk and verify initPath sorts and populates madridDay/madridHour.
	unsortedPath := filepath.Join(t.TempDir(), "unsorted.json")
	disk := liveDelayDiskFile{
		Samples: map[string][]liveDelaySample{
			tramTbsAgencyID: {
				{TsMs: base.Add(40 * time.Minute).UnixMilli(), Line: "b25", TripKey: "u3", DelayMins: 4},
				{TsMs: base.Add(10 * time.Minute).UnixMilli(), Line: " B25 ", TripKey: "u1", DelayMins: 1},
				{TsMs: base.Add(20 * time.Minute).UnixMilli(), Line: "B25", TripKey: "u2a", DelayMins: 2},
				{TsMs: base.Add(20 * time.Minute).UnixMilli(), Line: "B25", TripKey: "u2b", DelayMins: 2.5},
			},
		},
	}
	rawDisk, err := json.Marshal(disk)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unsortedPath, rawDisk, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	loaded.initPath(unsortedPath)
	lb := loaded.byAgency[tramTbsAgencyID]
	if lb == nil || len(lb.samples) != 4 {
		t.Fatalf("expected 4 loaded samples, got %+v", lb)
	}
	wantLoaded := []string{"u1", "u2a", "u2b", "u3"}
	for i, want := range wantLoaded {
		if lb.samples[i].TripKey != want {
			t.Fatalf("loaded[%d].TripKey = %q, want %q", i, lb.samples[i].TripKey, want)
		}
		if lb.samples[i].Line != "B25" {
			t.Fatalf("loaded[%d].Line = %q, want B25", i, lb.samples[i].Line)
		}
		wantDay, wantHour := madridDayHour(lb.samples[i].TsMs)
		if lb.samples[i].madridDay != wantDay || lb.samples[i].madridHour != wantHour {
			t.Fatalf("loaded[%d] precomputed (%d, %d) != (%d, %d)", i, lb.samples[i].madridDay, lb.samples[i].madridHour, wantDay, wantHour)
		}
	}
}

func TestLiveDelaysBinarySearchBoundaryEquivalence(t *testing.T) {
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	t0 := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid)

	// Record sorted samples including duplicate timestamps and mixed lines.
	entries := []struct {
		offset time.Duration
		line   string
		trip   string
		delay  int32
	}{
		{-30 * time.Hour, "B25", "k1", 60},
		{-24 * time.Hour, "B25", "k2", 120}, // exact 24h boundary
		{-24 * time.Hour, "H10", "k3", 240}, // duplicate timestamp at boundary
		{-12 * time.Hour, "B25", "k4", 360},
		{-1 * time.Hour, "B25", "k5", -120},
		{-1 * time.Hour, "B25", "k6", 180},
	}
	for _, e := range entries {
		s.record(ambAgencyID, e.line, "Stop", e.trip, e.delay, t0.Add(e.offset))
	}
	all := s.byAgency[ambAgencyID].samples

	cutoffs := []int64{
		t0.Add(-40 * time.Hour).UnixMilli(),
		t0.Add(-30 * time.Hour).UnixMilli(),
		t0.Add(-30*time.Hour).UnixMilli() + 1,
		t0.Add(-24*time.Hour).UnixMilli() - 1,
		t0.Add(-24 * time.Hour).UnixMilli(),
		t0.Add(-24*time.Hour).UnixMilli() + 1,
		t0.Add(-1 * time.Hour).UnixMilli(),
		t0.Add(-1*time.Hour).UnixMilli() + 1,
		t0.Add(time.Hour).UnixMilli(),
	}
	lineFilters := []string{"", "B25", " b25 ", "h10", "   ", "NOPE"}

	scratch := make([]liveDelaySample, 2)
	for _, cutoff := range cutoffs {
		for _, lf := range lineFilters {
			var got []liveDelaySample
			s.forEachSampleSince(ambAgencyID, cutoff, lf, scratch, func(sm *liveDelaySample) {
				got = append(got, *sm)
			})
			norm := strings.ToUpper(strings.TrimSpace(lf))
			var want []liveDelaySample
			for _, sm := range all {
				if sm.TsMs < cutoff {
					continue
				}
				if lf != "" && (norm == "" || sm.Line != norm) {
					continue
				}
				want = append(want, sm)
			}
			if len(got) != len(want) {
				t.Fatalf("forEachSampleSince(cutoff=%d, line=%q) len=%d, want %d", cutoff, lf, len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("forEachSampleSince(cutoff=%d, line=%q)[%d] = %+v, want %+v", cutoff, lf, i, got[i], want[i])
				}
			}
		}

		// Verify pruneLiveDelaySamples equivalence for various caps.
		for _, maxCap := range []int{0, 1, 2, 4, 10} {
			got := pruneLiveDelaySamples(all, cutoff, maxCap)
			var want []liveDelaySample
			for _, sm := range all {
				if sm.TsMs >= cutoff {
					want = append(want, sm)
				}
			}
			if len(want) > maxCap {
				want = want[len(want)-maxCap:]
			}
			if len(got) != len(want) {
				t.Fatalf("pruneLiveDelaySamples(cutoff=%d, max=%d) len=%d, want %d", cutoff, maxCap, len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("pruneLiveDelaySamples(cutoff=%d, max=%d)[%d] = %+v, want %+v", cutoff, maxCap, i, got[i], want[i])
				}
			}
		}
	}

	// Verify lineStats24h includes the exact 24h boundary sample (k2) and handles whitespace/case.
	stats := s.lineStats24h(ambAgencyID, " b25 ", t0)
	if stats == nil || stats.Num("totalVisits") != 4 {
		t.Fatalf("expected 4 B25 visits at/after 24h boundary, got %s", toJSON(stats))
	}
	if got := s.lineStats24h(ambAgencyID, "   ", t0); got != nil {
		t.Fatalf("expected nil for whitespace-only lineCode, got %s", toJSON(got))
	}
}

func TestLiveDelaysMadridDayHourDSTTransitions(t *testing.T) {
	// Test Europe/Madrid spring-forward (2026-03-29: 02:00 CET -> 03:00 CEST),
	// fall-back (2026-10-25: 03:00 CEST -> 02:00 CET), and UTC midnight crossings.
	cases := []struct {
		name     string
		utc      time.Time
		wantDay  int32
		wantHour uint8
	}{
		{"pre-midnight-CET", time.Date(2026, 3, 28, 22, 59, 0, 0, time.UTC), 20260328, 23},
		{"post-midnight-CET", time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC), 20260329, 0},
		{"spring-before-jump", time.Date(2026, 3, 29, 0, 59, 0, 0, time.UTC), 20260329, 1},
		{"spring-after-jump", time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), 20260329, 3},
		{"summer-midnight-UTC22", time.Date(2026, 7, 15, 22, 0, 0, 0, time.UTC), 20260716, 0},
		{"fall-first-02h-CEST", time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), 20261025, 2},
		{"fall-second-02h-CET", time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC), 20261025, 2},
		{"fall-after-03h-CET", time.Date(2026, 10, 25, 2, 30, 0, 0, time.UTC), 20261025, 3},
	}

	for _, tc := range cases {
		tsMs := tc.utc.UnixMilli()
		gotDay, gotHour := madridDayHour(tsMs)
		if gotDay != tc.wantDay || gotHour != tc.wantHour {
			t.Errorf("%s: madridDayHour = (%d, %d), want (%d, %d)", tc.name, gotDay, gotHour, tc.wantDay, tc.wantHour)
		}
		// Verify exact parity with madridTime(tsMs).Format("2006-01-02") and .Hour().
		mt := madridTime(tsMs)
		wantFmt := fmt.Sprintf("%04d-%02d-%02d", gotDay/10000, (gotDay/100)%100, gotDay%100)
		if mt.Format("2006-01-02") != wantFmt || uint8(mt.Hour()) != gotHour {
			t.Errorf("%s: mismatch with madridTime: got (%s, %d), madridTime (%s, %d)",
				tc.name, wantFmt, gotHour, mt.Format("2006-01-02"), mt.Hour())
		}
	}

	// Verify operatorReports, lineReport, and networkReports across spring-forward DST.
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	// Same trip key on two different Madrid calendar days (22:59 UTC = Mar 28 23:59, 23:05 UTC = Mar 29 00:05).
	s.record(tramTbsAgencyID, "B25", "Pomar", "shared-trip", 60, time.Date(2026, 3, 28, 22, 59, 0, 0, time.UTC))
	s.record(tramTbsAgencyID, "B25", "Pomar", "shared-trip", 120, time.Date(2026, 3, 28, 23, 5, 0, 0, time.UTC))
	// Spring-forward hour 1 and hour 3 (hour 2 does not exist).
	s.record(tramTbsAgencyID, "B25", "Pomar", "spring-1", 180, time.Date(2026, 3, 29, 0, 59, 0, 0, time.UTC))
	s.record(tramTbsAgencyID, "B25", "Pomar", "spring-3", 240, time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC))

	now := time.Date(2026, 3, 29, 2, 0, 0, 0, time.UTC)
	opReps := s.operatorReports(24, nil, now)
	if len(opReps) != 1 {
		t.Fatalf("expected 1 operator report, got %d", len(opReps))
	}
	op := opReps[0].(*Obj)
	// shared-trip on Mar 28 + shared-trip on Mar 29 + spring-1 + spring-3 = 4 distinct trip-days.
	if op.Num("trips") != 4 {
		t.Fatalf("expected 4 distinct trip-days across Madrid midnight, got %v", op.Num("trips"))
	}

	lr := s.lineReport(tramTbsAgencyID, "B25", 24, now)
	byHour := lr.Arr("byHour")
	wantHours := []string{"00", "01", "03", "23"}
	if len(byHour) != len(wantHours) {
		t.Fatalf("expected %d hourly rows, got %d: %s", len(wantHours), len(byHour), toJSON(lr))
	}
	for i, wh := range wantHours {
		got, ok := byHour[i].(*Obj).Get("hour").(string)
		if !ok || got != wh {
			t.Fatalf("lineReport byHour[%d].hour = %#v, want %q", i, byHour[i].(*Obj).Get("hour"), wh)
		}
	}

	netReps := s.networkReports(24, nil, now)
	if len(netReps) != 1 {
		t.Fatalf("expected 1 network report, got %d", len(netReps))
	}
	hourlyDelays := netReps[0].(*Obj).Arr("hourlyDelays")
	if hourlyDelays[2].(*Obj).Num("visitCount") != 0 || hourlyDelays[3].(*Obj).Num("visitCount") != 1 {
		t.Fatalf("expected 0 visits at skipped DST hour 02 and 1 at hour 03, got h02=%v h03=%v",
			hourlyDelays[2].(*Obj).Num("visitCount"), hourlyDelays[3].(*Obj).Num("visitCount"))
	}
}

func TestLiveDelaysConcurrentAccessRace(t *testing.T) {
	savePath := filepath.Join(t.TempDir(), "concurrent_live_delays.json")
	s := &liveDelaysStore{
		path:     savePath,
		byAgency: map[string]*liveDelayBucket{},
	}
	base := time.Now().Add(-30 * time.Minute)
	agencies := []string{ambAgencyID, tramTbxAgencyID, sagalesAgencyID}

	var wg sync.WaitGroup
	// Writers
	for w := 0; w < 3; w++ {
		agency := agencies[w]
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				// Mix in-order and occasional out-of-order timestamps.
				offset := time.Duration(i) * time.Second
				if i%17 == 0 {
					offset -= 5 * time.Second
				}
				s.record(agency, fmt.Sprintf("L%d", i%5), "Stop", fmt.Sprintf("trip-%d-%d", w, i), int32((i%10)*30), base.Add(offset))
			}
		}(w)
	}
	// Concurrent readers (forEachSampleSince, lineStats24h, operatorActive, operatorReports, networkReports)
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func(r int) {
			defer wg.Done()
			cutoff := base.Add(-time.Hour).UnixMilli()
			now := base.Add(10 * time.Minute)
			scratch := make([]liveDelaySample, liveDelaySaveChunkSize)
			for i := 0; i < 60; i++ {
				agency := agencies[(r+i)%len(agencies)]
				s.operatorActive(agency, nil)
				s.forEachSampleSince(agency, cutoff, "", scratch, func(*liveDelaySample) {})
				s.forEachSampleSince(agency, cutoff, "l1", scratch, func(*liveDelaySample) {})
				s.lineStats24h(agency, "L1", now)
				if i%15 == 0 {
					s.operatorReports(24, nil, now)
					s.networkReports(24, nil, now)
				}
			}
		}(r)
	}
	// Concurrent savers
	for sv := 0; sv < 2; sv++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				s.save(true)
			}
		}()
	}

	wg.Wait()
	// Final save ensures persisted snapshot is valid JSON and reloads cleanly.
	s.save(true)
	reloaded := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	reloaded.initPath(savePath)
	for _, agency := range agencies {
		if b := reloaded.byAgency[agency]; b == nil || len(b.samples) == 0 {
			t.Fatalf("expected non-empty reloaded samples for %s", agency)
		}
	}
}

func TestLiveDelaysMovSarbusRegistered(t *testing.T) {
	op, ok := isLiveDelayOperator(movSarbusAgencyID)
	if !ok {
		t.Fatalf("expected isLiveDelayOperator(%q) to return true", movSarbusAgencyID)
	}
	if op.ID != movSarbusAgencyID || op.OnTimeMaxMins != liveDelayOnTimeMax {
		t.Fatalf("unexpected movSarbusOperator info: %+v", op)
	}

	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid)
	now := t0.Add(5 * time.Minute)

	// Record a Moventis Sarbus delay sample (+4m = 240s, late > 3m).
	s.record(movSarbusAgencyID, "A1", "Sant Cugat Centre", "sarbus-t1", 240, t0)

	// operatorReports includes moventis_sarbus.
	opReps := s.operatorReports(24, nil, now)
	if len(opReps) != 1 {
		t.Fatalf("expected 1 operator report for moventis_sarbus, got %d", len(opReps))
	}
	opRep := opReps[0].(*Obj)
	if opRep.Str("id") != movSarbusAgencyID || opRep.Num("visits") != 1 || opRep.Num("avgDelay") != 4 || opRep.Num("onTimePct") != 0 {
		t.Fatalf("unexpected moventis_sarbus operator report: %s", toJSON(opRep))
	}

	// networkReports includes moventis_sarbus.
	netReps := s.networkReports(24, nil, now)
	if len(netReps) != 1 {
		t.Fatalf("expected 1 network report for moventis_sarbus, got %d", len(netReps))
	}
	netRep := netReps[0].(*Obj)
	netStats := netRep.ObjAt("agencyStats")
	if netRep.Str("agencyId") != movSarbusAgencyID || netStats == nil || netStats.Num("totalVisits") != 1 || netStats.Num("avgDelay") != 4 {
		t.Fatalf("unexpected moventis_sarbus network report: %s", toJSON(netRep))
	}

	// lineReport returns moventis_sarbus line breakdown.
	lr := s.lineReport(movSarbusAgencyID, "A1", 24, now)
	if lr.Str("agencyId") != movSarbusAgencyID || lr.Num("visits") != 1 || len(lr.Arr("stations")) != 1 || len(lr.Arr("byHour")) != 1 {
		t.Fatalf("unexpected moventis_sarbus lineReport: %s", toJSON(lr))
	}

	// lineStats24h returns 24h reliability stats for moventis_sarbus.
	st := s.lineStats24h(movSarbusAgencyID, "A1", now)
	if st == nil || st.Num("totalVisits") != 1 || st.Num("avgDelayMins") != 4 || st.Num("latePct") != 100 {
		t.Fatalf("unexpected moventis_sarbus lineStats24h: %s", toJSON(st))
	}

	// resolveOperatorQuery accepts agency=moventis_sarbus (line required & optional) instead of returning 400.
	qLine := &xreq{query: O("agency", movSarbusAgencyID, "line", "A1")}
	resLine := &xres{h: http.Header{}}
	resolvedLine, ok := resolveOperatorQuery(qLine, resLine, true)
	if !ok || resLine.status == 400 {
		t.Fatalf("expected resolveOperatorQuery(requireLine=true) to accept moventis_sarbus, got ok=%v status=%d", ok, resLine.status)
	}
	if !resolvedLine.liveOnly || resolvedLine.agency != movSarbusAgencyID || resolvedLine.line != "A1" || resolvedLine.info == nil || resolvedLine.info.ID != movSarbusAgencyID {
		t.Fatalf("unexpected resolvedOperatorQuery(requireLine=true): %+v", resolvedLine)
	}

	qHist := &xreq{query: O("agency", movSarbusAgencyID)}
	resHist := &xres{h: http.Header{}}
	resolvedHist, ok := resolveOperatorQuery(qHist, resHist, false)
	if !ok || resHist.status == 400 {
		t.Fatalf("expected resolveOperatorQuery(requireLine=false) to accept moventis_sarbus, got ok=%v status=%d", ok, resHist.status)
	}
	if !resolvedHist.liveOnly || resolvedHist.agency != movSarbusAgencyID || resolvedHist.info == nil || resolvedHist.info.ID != movSarbusAgencyID {
		t.Fatalf("unexpected resolvedOperatorQuery(requireLine=false): %+v", resolvedHist)
	}
}

func newBenchLiveDelaysStore() (*liveDelaysStore, time.Time) {
	ops := liveDelayOperators()
	s := &liveDelaysStore{
		path:     "/tmp/bench_live_delays_unused.json",
		dirty:    true,
		byAgency: make(map[string]*liveDelayBucket, len(ops)),
	}
	now := time.Date(2026, 11, 25, 18, 0, 0, 0, madrid)
	startMs := now.Add(-liveDelayMaxAge).UnixMilli()
	stepMs := liveDelayMaxAge.Milliseconds() / liveDelayMaxPerAgency

	lines := []string{"B25", "H10", "V15", "D20", "L10", "T1", "T2", "T4", "400", "E11"}
	stops := []string{"Pl. Catalunya", "Urquinaona", "Pomar", "Granollers", "Sants", "Glòries", "Diagonal", "Francesc Macià", "Estació", "Centre"}

	for _, op := range liveDelayOperators() {
		samples := make([]liveDelaySample, liveDelayMaxPerAgency)
		for i := 0; i < liveDelayMaxPerAgency; i++ {
			ts := startMs + int64(i)*stepMs
			day, hour := madridDayHour(ts)
			samples[i] = liveDelaySample{
				TsMs:       ts,
				Line:       lines[i%len(lines)],
				Stop:       stops[i%len(stops)],
				TripKey:    fmt.Sprintf("trip-%d", i%500),
				DelayMins:  float64((i%14)-2) * 0.5,
				madridDay:  day,
				madridHour: hour,
			}
		}
		s.byAgency[op.ID] = &liveDelayBucket{
			samples:  samples,
			lastSeen: map[string]int64{},
		}
	}
	return s, now
}

func BenchmarkLiveDelaysOperatorReports168(b *testing.B) {
	s, now := newBenchLiveDelaysStore()
	wantOps := len(liveDelayOperators())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		reps := s.operatorReports(168, nil, now)
		if len(reps) != wantOps {
			b.Fatalf("expected %d reports, got %d", wantOps, len(reps))
		}
	}
}

func BenchmarkLiveDelaysNetworkReports168(b *testing.B) {
	s, now := newBenchLiveDelaysStore()
	wantOps := len(liveDelayOperators())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		reps := s.networkReports(168, nil, now)
		if len(reps) != wantOps {
			b.Fatalf("expected %d reports, got %d", wantOps, len(reps))
		}
	}
}

func BenchmarkLiveDelaysForEachSampleSince168h(b *testing.B) {
	s, now := newBenchLiveDelaysStore()
	cutoff := now.Add(-168 * time.Hour).UnixMilli()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scratch := make([]liveDelaySample, liveDelaySaveChunkSize)
		for _, op := range liveDelayOperators() {
			count := 0
			s.forEachSampleSince(op.ID, cutoff, "", scratch, func(*liveDelaySample) {
				count++
			})
			if count == 0 {
				b.Fatalf("empty forEachSampleSince for %s", op.ID)
			}
		}
	}
}

func BenchmarkLiveDelaysLineStats24h(b *testing.B) {
	s, now := newBenchLiveDelaysStore()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st := s.lineStats24h(ambAgencyID, "b25", now)
		if st == nil {
			b.Fatal("expected non-nil lineStats24h")
		}
	}
}

func TestLiveDelaysLineReportDeterminism(t *testing.T) {
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid)
	stops := []string{
		"Zeta", "Alfa", "Delta", "Beta", "Gamma", "Omega",
		"Epsilon", "Theta", "Kappa", "Lambda", "Mu", "Nu",
	}
	for i, st := range stops {
		s.record(ambAgencyID, "B25", st, fmt.Sprintf("trip-%d", i), 180, t0.Add(time.Duration(i)*time.Second))
	}

	var baseline string
	for iter := 0; iter < 50; iter++ {
		lr := s.lineReport(ambAgencyID, "B25", 24, t0.Add(5*time.Minute))
		got := string(toJSON(lr))
		if iter == 0 {
			baseline = got
			rows := lr.Arr("stations")
			if len(rows) != len(stops) {
				t.Fatalf("stations len = %d, want %d", len(rows), len(stops))
			}
			for i := 1; i < len(rows); i++ {
				prev := rows[i-1].(*Obj).Str("station")
				cur := rows[i].(*Obj).Str("station")
				if prev >= cur {
					t.Fatalf("stations not strictly sorted at %d: %q >= %q", i, prev, cur)
				}
			}
		} else if got != baseline {
			t.Fatalf("lineReport output drifted on iter %d:\ngot:  %s\nwant: %s", iter, got, baseline)
		}
	}
}

func shiftBenchStoreToNow(s *liveDelaysStore, benchNow time.Time) {
	// Keep all 600,000 samples inside liveDelayMaxAge with a 5-minute buffer.
	deltaMs := time.Now().Add(5*time.Minute).UnixMilli() - benchNow.UnixMilli()
	for _, bkt := range s.byAgency {
		for i := range bkt.samples {
			bkt.samples[i].TsMs += deltaMs
			bkt.samples[i].madridDay, bkt.samples[i].madridHour = madridDayHour(bkt.samples[i].TsMs)
		}
	}
}

func TestLiveDelaysSaveAllocationBudgetAndRoundTrip(t *testing.T) {
	s, benchNow := newBenchLiveDelaysStore()
	shiftBenchStoreToNow(s, benchNow)
	savePath := filepath.Join(t.TempDir(), "live_delays.json")
	s.path = savePath
	s.dirty = true
	s.byAgency[ambAgencyID].dropped = 42

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	s.save(true)

	runtime.ReadMemStats(&after)
	allocDelta := after.TotalAlloc - before.TotalAlloc
	t.Logf("save(true) 600k samples: TotalAlloc delta = %d bytes (%.2f MiB), HeapAlloc before = %.2f MiB, after = %.2f MiB",
		allocDelta, float64(allocDelta)/(1024*1024),
		float64(before.HeapAlloc)/(1024*1024), float64(after.HeapAlloc)/(1024*1024))

	const maxSaveAllocBytes = 2 * 1024 * 1024 // 2 MiB budget
	if allocDelta >= maxSaveAllocBytes {
		t.Fatalf("save(true) allocated %d bytes (%.2f MiB), want < 2 MiB", allocDelta, float64(allocDelta)/(1024*1024))
	}

	reloaded := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	reloaded.initPath(savePath)

	if len(reloaded.byAgency) != len(s.byAgency) {
		t.Fatalf("expected %d agencies reloaded, got %d", len(s.byAgency), len(reloaded.byAgency))
	}
	totalSamples := 0
	for agency, wantBkt := range s.byAgency {
		gotBkt := reloaded.byAgency[agency]
		if gotBkt == nil {
			t.Fatalf("missing agency %s after reload", agency)
		}
		if gotBkt.dropped != wantBkt.dropped {
			t.Fatalf("agency %s dropped=%d, want %d", agency, gotBkt.dropped, wantBkt.dropped)
		}
		if len(gotBkt.samples) != len(wantBkt.samples) {
			t.Fatalf("agency %s reloaded %d samples, want %d", agency, len(gotBkt.samples), len(wantBkt.samples))
		}
		for i := range wantBkt.samples {
			if gotBkt.samples[i] != wantBkt.samples[i] {
				t.Fatalf("agency %s sample[%d] mismatch:\ngot:  %+v\nwant: %+v", agency, i, gotBkt.samples[i], wantBkt.samples[i])
			}
		}
		totalSamples += len(gotBkt.samples)
	}
	wantTotal := len(liveDelayOperators()) * liveDelayMaxPerAgency
	if totalSamples != wantTotal {
		t.Fatalf("expected %d total samples reloaded, got %d", wantTotal, totalSamples)
	}
}

func assertNoDuplicateAgencyKeysInLiveDelayJSON(t *testing.T, raw []byte) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		t.Fatalf("expected top-level '{', got tok=%v err=%v", tok, err)
	}
	topSeen := map[string]bool{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			t.Fatalf("read top-level key: %v", err)
		}
		key := keyTok.(string)
		if topSeen[key] {
			t.Fatalf("duplicate top-level JSON key %q", key)
		}
		topSeen[key] = true
		switch key {
		case "samples":
			objTok, err := dec.Token()
			if err != nil || objTok != json.Delim('{') {
				t.Fatalf("expected samples '{', got tok=%v err=%v", objTok, err)
			}
			agSeen := map[string]bool{}
			for dec.More() {
				agTok, err := dec.Token()
				if err != nil {
					t.Fatalf("read agency key: %v", err)
				}
				ag := agTok.(string)
				if agSeen[ag] {
					t.Fatalf("duplicate agency JSON key %q in samples", ag)
				}
				agSeen[ag] = true
				var list []liveDelaySample
				if err := dec.Decode(&list); err != nil {
					t.Fatalf("decode samples for %q: %v", ag, err)
				}
			}
			if endTok, err := dec.Token(); err != nil || endTok != json.Delim('}') {
				t.Fatalf("expected samples '}', got tok=%v err=%v", endTok, err)
			}
		case "dropped":
			var dropped map[string]int
			if err := dec.Decode(&dropped); err != nil {
				t.Fatalf("decode dropped: %v", err)
			}
		default:
			t.Fatalf("unexpected top-level key %q", key)
		}
	}
	if endTok, err := dec.Token(); err != nil || endTok != json.Delim('}') {
		t.Fatalf("expected top-level '}', got tok=%v err=%v", endTok, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		t.Fatalf("expected EOF after JSON object, got %v", err)
	}
}

func TestLiveDelaysConcurrentChunkedSaveAndRecord(t *testing.T) {
	savePath := filepath.Join(t.TempDir(), "chunked_concurrent.json")
	s := &liveDelaysStore{
		path:     savePath,
		byAgency: map[string]*liveDelayBucket{},
	}
	agencies := []string{ambAgencyID, tramTbxAgencyID, sagalesAgencyID, gironaAgencyID}
	base := time.Now().Add(-2 * time.Hour)

	// Pre-populate each agency with >2.5 chunks (5,200 samples), including
	// identical timestamps across chunk boundaries.
	for _, agency := range agencies {
		samples := make([]liveDelaySample, 5200)
		for i := range samples {
			ts := base.Add(time.Duration(i/4) * time.Second).UnixMilli()
			day, hour := madridDayHour(ts)
			samples[i] = liveDelaySample{
				TsMs:       ts,
				Line:       "L1",
				Stop:       "Centre",
				TripKey:    fmt.Sprintf("init-%d", i),
				DelayMins:  float64(i%8) * 0.5,
				madridDay:  day,
				madridHour: hour,
			}
		}
		s.byAgency[agency] = &liveDelayBucket{
			samples:  samples,
			lastSeen: map[string]int64{},
			dropped:  3,
		}
	}
	s.dirty = true

	var wg sync.WaitGroup
	// Concurrent writers appending and inserting out-of-order samples.
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 400; i++ {
				agency := agencies[(id+i)%len(agencies)]
				ts := base.Add(time.Duration(1400+i)*time.Second - time.Duration(i%5)*time.Second)
				s.record(agency, "L2", "Estació", fmt.Sprintf("w%d-%d", id, i), int32((i%12)*30), ts)
			}
		}(w)
	}

	// Concurrent savers exercising multi-chunk locking and atomic renames.
	for sv := 0; sv < 2; sv++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 8; i++ {
				s.save(true)
			}
		}()
	}

	wg.Wait()
	s.mu.Lock()
	s.dirty = true
	s.mu.Unlock()
	s.save(true)

	raw, err := os.ReadFile(savePath)
	if err != nil {
		t.Fatalf("read saved file: %v", err)
	}
	assertNoDuplicateAgencyKeysInLiveDelayJSON(t, raw)

	reloaded := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	reloaded.initPath(savePath)
	for _, agency := range agencies {
		bkt := reloaded.byAgency[agency]
		if bkt == nil || len(bkt.samples) < 5200 {
			t.Fatalf("expected >=5200 reloaded samples for %s, got %+v", agency, bkt)
		}
	}
}

func BenchmarkLiveDelaysSaveFull(b *testing.B) {
	s, benchNow := newBenchLiveDelaysStore()
	shiftBenchStoreToNow(s, benchNow)
	s.path = filepath.Join(b.TempDir(), "bench_live_delays.json")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.dirty = true
		s.save(true)
	}
}

func TestLiveDelaysRecordGuardsTripKeyPruningAndEviction(t *testing.T) {
	t0 := time.Date(2026, 11, 25, 14, 0, 0, 0, madrid)

	// Nil receiver and empty agencyID/lineCode guards are safe no-ops.
	var nilStore *liveDelaysStore
	nilStore.record(tramTbsAgencyID, "B25", "Pomar", "t1", 60, t0)

	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	s.record("", "B25", "Pomar", "t1", 60, t0)
	s.record(tramTbsAgencyID, "", "Pomar", "t1", 60, t0)
	if len(s.byAgency) != 0 {
		t.Fatalf("expected empty byAgency after guarded record calls, got %d", len(s.byAgency))
	}

	// Empty tripKey falls back to normalized lineCode + "\x00" + stopName and deduplicates within 3 min.
	s.record(tramTbsAgencyID, " b25 ", "Pomar", "", 120, t0)
	s.record(tramTbsAgencyID, "B25", "Pomar", "", 180, t0.Add(time.Minute)) // deduped via fallback key
	bkt := s.byAgency[tramTbsAgencyID]
	if bkt == nil || len(bkt.samples) != 1 {
		t.Fatalf("expected 1 sample after fallback tripKey dedup, got %+v", bkt)
	}
	wantKey := "B25\x00Pomar"
	if bkt.samples[0].TripKey != wantKey {
		t.Fatalf("fallback TripKey = %q, want %q", bkt.samples[0].TripKey, wantKey)
	}

	// Sample pruning when len(b.samples) exceeds liveDelayMaxPerAgency+500.
	sPrune := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	nowMs := t0.UnixMilli()
	const expiredCount = 100
	const preCount = liveDelayMaxPerAgency + 500
	pre := make([]liveDelaySample, preCount)
	oldBase := nowMs - liveDelayMaxAge.Milliseconds() - 10*60*1000
	freshBase := nowMs - int64(preCount)*1000
	for i := 0; i < preCount; i++ {
		ts := freshBase + int64(i)*1000
		if i < expiredCount {
			ts = oldBase + int64(i)*1000
		}
		pre[i] = liveDelaySample{TsMs: ts, Line: "B25", Stop: "Pomar", TripKey: fmt.Sprintf("pre-%d", i), DelayMins: 1.0}
	}
	sPrune.byAgency[tramTbsAgencyID] = &liveDelayBucket{
		samples:  pre,
		lastSeen: map[string]int64{},
	}
	// One more record pushes len to liveDelayMaxPerAgency+501 and triggers pruneLiveDelaySamples.
	sPrune.record(tramTbsAgencyID, "B25", "Pomar", "trigger-prune", 60, t0)
	pruned := sPrune.byAgency[tramTbsAgencyID].samples
	if len(pruned) != liveDelayMaxPerAgency {
		t.Fatalf("expected pruned len=%d, got %d", liveDelayMaxPerAgency, len(pruned))
	}
	cutoff := nowMs - liveDelayMaxAge.Milliseconds()
	if pruned[0].TsMs < cutoff {
		t.Fatalf("expected oldest kept sample TsMs >= cutoff (%d), got %d", cutoff, pruned[0].TsMs)
	}
	if pruned[len(pruned)-1].TripKey != "trigger-prune" {
		t.Fatalf("expected newest sample to be trigger-prune, got %q", pruned[len(pruned)-1].TripKey)
	}

	// lastSeen eviction when len(b.lastSeen) > 8000.
	sEvict := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	lastSeen := make(map[string]int64, 8000)
	staleTs := nowMs - 2*liveDelayDedupGapMs - 1000
	freshTs := nowMs - liveDelayDedupGapMs
	for i := 0; i < 7995; i++ {
		lastSeen[fmt.Sprintf("stale-%d", i)] = staleTs
	}
	for i := 0; i < 5; i++ {
		lastSeen[fmt.Sprintf("fresh-%d", i)] = freshTs
	}
	sEvict.byAgency[tramTbsAgencyID] = &liveDelayBucket{
		lastSeen: lastSeen,
	}
	// Recording a new trip pushes len(lastSeen) to 8001 and evicts all 7995 stale keys.
	sEvict.record(tramTbsAgencyID, "B25", "Pomar", "fresh-new", 60, t0)
	kept := sEvict.byAgency[tramTbsAgencyID].lastSeen
	if len(kept) != 6 {
		t.Fatalf("expected 6 kept lastSeen keys (5 fresh + 1 new), got %d", len(kept))
	}
	if _, ok := kept["fresh-new"]; !ok {
		t.Fatalf("expected fresh-new in lastSeen")
	}
	if _, ok := kept["fresh-0"]; !ok {
		t.Fatalf("expected fresh-0 in lastSeen")
	}
	if _, ok := kept["stale-0"]; ok {
		t.Fatalf("expected stale-0 to be evicted from lastSeen")
	}
}

func TestLiveDelaysOperatorActiveRegionalPointers(t *testing.T) {
	prevSag := sagalesLive.Swap(nil)
	prevGir := gironaFleetLive.Swap(nil)
	prevLle := lleidaFleetLive.Swap(nil)
	prevNap := movNapFleetLive.Swap(nil)
	prevReu := reusFleetLive.Swap(nil)
	t.Cleanup(func() {
		sagalesLive.Store(prevSag)
		gironaFleetLive.Store(prevGir)
		lleidaFleetLive.Store(prevLle)
		movNapFleetLive.Store(prevNap)
		reusFleetLive.Store(prevReu)
	})

	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	agencies := []string{
		sagalesAgencyID,
		gironaAgencyID,
		movLleidaAgencyID,
		movSarfaAgencyID,
		reusAgencyID,
	}
	for _, id := range agencies {
		if s.operatorActive(id, nil) {
			t.Fatalf("expected operatorActive(%q) == false when all fleet pointers are nil", id)
		}
	}

	checks := []struct {
		name     string
		agencyID string
		set      func()
		clear    func()
	}{
		{
			name:     "sagalesLive",
			agencyID: sagalesAgencyID,
			set:      func() { sagalesLive.Store(&sagalesPoller{}) },
			clear:    func() { sagalesLive.Store(nil) },
		},
		{
			name:     "gironaFleetLive",
			agencyID: gironaAgencyID,
			set:      func() { gironaFleetLive.Store(&gironaFleetSnap{}) },
			clear:    func() { gironaFleetLive.Store(nil) },
		},
		{
			name:     "lleidaFleetLive",
			agencyID: movLleidaAgencyID,
			set:      func() { lleidaFleetLive.Store(&lleidaFleetSnap{}) },
			clear:    func() { lleidaFleetLive.Store(nil) },
		},
		{
			name:     "movNapFleetLive",
			agencyID: movSarfaAgencyID,
			set:      func() { movNapFleetLive.Store(&movNapFleetSnap{}) },
			clear:    func() { movNapFleetLive.Store(nil) },
		},
		{
			name:     "reusFleetLive",
			agencyID: reusAgencyID,
			set:      func() { reusFleetLive.Store(&reusFleetSnap{}) },
			clear:    func() { reusFleetLive.Store(nil) },
		},
	}

	for _, tc := range checks {
		tc.set()
		if !s.operatorActive(tc.agencyID, nil) {
			t.Fatalf("%s: expected operatorActive(%q) == true", tc.name, tc.agencyID)
		}
		if s.operatorActive(ambAgencyID, nil) {
			t.Fatalf("%s: expected operatorActive(%q) == false for unrelated agency", tc.name, ambAgencyID)
		}
		tc.clear()
		if s.operatorActive(tc.agencyID, nil) {
			t.Fatalf("%s: expected operatorActive(%q) == false after clear", tc.name, tc.agencyID)
		}
	}
}

func TestLiveDelaysReportsSevereBucketsFallbacksTruncationAndSagalesFeed(t *testing.T) {
	prevSag := sagalesLive.Swap(nil)
	t.Cleanup(func() { sagalesLive.Store(prevSag) })

	t0 := time.Date(2026, 11, 25, 14, 30, 0, 0, madrid)

	// Nil receiver guards for operatorReports and networkReports.
	var nilStore *liveDelaysStore
	if got := nilStore.operatorReports(24, nil, t0); got != nil {
		t.Fatalf("nil operatorReports = %v, want nil", got)
	}
	if got := nilStore.networkReports(24, nil, t0); got != nil {
		t.Fatalf("nil networkReports = %v, want nil", got)
	}

	// Seed Sagalés samples directly with madridDay == 0 so fallback madridDayHour
	// runs in operatorReports, lineReport, and networkReports.
	// Include 105 distinct stops (>= 2 visits each) so both top-10 worstStations
	// and railNetworkStops (100) allStopDelays truncation branches execute, plus
	// delays in late60 (45m) and lateOver60 (70m) buckets.
	const totalStops = railNetworkStops + 5
	samples := make([]liveDelaySample, 0, totalStops*2+2)
	sampleTs := t0.Add(-15 * time.Minute).UnixMilli()
	_, wantHour := madridDayHour(sampleTs)

	// Severe bucket samples: late60 (45.0m) and lateOver60 (70.0m).
	samples = append(samples,
		liveDelaySample{TsMs: sampleTs, Line: "400", Stop: "Stop-000", TripKey: "sev-60", DelayMins: 45.0},
		liveDelaySample{TsMs: sampleTs + 1000, Line: "400", Stop: "Stop-000", TripKey: "sev-over60", DelayMins: 70.0},
	)
	for i := 1; i <= totalStops; i++ {
		stopName := fmt.Sprintf("Stop-%03d", i)
		delay := 2.0 + float64(i%10)
		samples = append(samples,
			liveDelaySample{TsMs: sampleTs + int64(i*2000), Line: "400", Stop: stopName, TripKey: fmt.Sprintf("t-%d-a", i), DelayMins: delay},
			liveDelaySample{TsMs: sampleTs + int64(i*2000+500), Line: "400", Stop: stopName, TripKey: fmt.Sprintf("t-%d-b", i), DelayMins: delay},
		)
	}

	s := &liveDelaysStore{
		byAgency: map[string]*liveDelayBucket{
			sagalesAgencyID: {
				samples:  samples,
				lastSeen: map[string]int64{},
				dropped:  4,
			},
		},
	}

	sagalesLive.Store(&sagalesPoller{
		buses: map[string][]sagalesBus{
			"400:0": {{}, {}},
			"400:1": {{}},
		},
		lastPoll: t0.Add(-20 * time.Second),
		lastErr:  "upstream timeout",
	})

	opReps := s.operatorReports(24, nil, t0)
	if len(opReps) != 1 {
		t.Fatalf("expected 1 operator report for Sagalés, got %d", len(opReps))
	}
	op := opReps[0].(*Obj)
	buckets := op.ObjAt("buckets")
	if buckets.Num("late60") != 1 || buckets.Num("lateOver60") != 1 {
		t.Fatalf("unexpected severe buckets: %s", toJSON(buckets))
	}
	if got := len(op.Arr("worstStations")); got != 10 {
		t.Fatalf("expected worstStations truncated to 10, got %d", got)
	}
	if op.Arr("worstStations")[0].(*Obj).Str("station") != "Stop-000" {
		t.Fatalf("expected Stop-000 (avg 57.5m) first in worstStations, got %s", toJSON(op.Arr("worstStations")[0]))
	}
	feed := op.ObjAt("feed")
	if feed == nil || !truthy(feed.Get("live")) || feed.Num("vehiclesNow") != 3 ||
		feed.Num("fetchAgeSec") != 20 || feed.Num("implausibleDropped") != 4 ||
		feed.Num("visitsClosed") != float64(len(samples)) ||
		feed.Str("vehiclesError") != "upstream timeout" || feed.Get("tripUpdatesError") != nil {
		t.Fatalf("unexpected Sagalés feed status: %s", toJSON(feed))
	}

	// lineReport with madridDay == 0 fallback resolves the expected Madrid hour.
	lr := s.lineReport(sagalesAgencyID, "400", 24, t0)
	byHour := lr.Arr("byHour")
	if len(byHour) != 1 || byHour[0].(*Obj).Num("hour") != float64(wantHour) || byHour[0].(*Obj).Num("visits") != float64(len(samples)) {
		t.Fatalf("unexpected lineReport byHour for madridDay==0 fallback: %s", toJSON(lr))
	}

	// networkReports with madridDay == 0 fallback and railNetworkStops truncation.
	netReps := s.networkReports(24, nil, t0)
	if len(netReps) != 1 {
		t.Fatalf("expected 1 network report, got %d", len(netReps))
	}
	net := netReps[0].(*Obj)
	if got := len(net.Arr("allStopDelays")); got != railNetworkStops {
		t.Fatalf("expected allStopDelays truncated to %d, got %d", railNetworkStops, got)
	}
	// 105 stops of 2 to 11 min and Stop-000: 11 of them (2 min) are no bottleneck.
	if net.Num("stopsTotal") != totalStops+1 || net.Num("bottleneckStopsTotal") != totalStops+1-10 {
		t.Fatalf("totals of the stops left out: %v, %v", net.Get("stopsTotal"), net.Get("bottleneckStopsTotal"))
	}
	hourly := net.Arr("hourlyDelays")
	if hourly[wantHour].(*Obj).Num("visitCount") != float64(len(samples)) {
		t.Fatalf("expected hourlyDelays[%d].visitCount=%d, got %v", wantHour, len(samples), hourly[wantHour].(*Obj).Num("visitCount"))
	}
}

func TestLiveDelaysPruneNegativeMaxSamplesSinceNilAndFilePath(t *testing.T) {
	base := []liveDelaySample{
		{TsMs: 1000, Line: "B25", DelayMins: 1},
		{TsMs: 2000, Line: "B25", DelayMins: 2},
	}
	if got := pruneLiveDelaySamples(base, 0, -5); len(got) != 0 {
		t.Fatalf("pruneLiveDelaySamples(max=-5) len=%d, want 0", len(got))
	}

	var nilStore *liveDelaysStore
	called := 0
	if dropped := nilStore.forEachSampleSince(ambAgencyID, 0, "", nil, func(*liveDelaySample) { called++ }); dropped != 0 || called != 0 {
		t.Fatalf("nil forEachSampleSince = (dropped=%d, called=%d), want (0, 0)", dropped, called)
	}
	nilLineRep := nilStore.lineReport(ambAgencyID, "B25", 24, time.Date(2026, 11, 25, 12, 0, 0, 0, madrid))
	if nilLineRep == nil || nilLineRep.Num("visits") != 0 {
		t.Fatalf("nil lineReport = %s, want visits=0", toJSON(nilLineRep))
	}

	customDir := filepath.Join(t.TempDir(), "custom-data")
	t.Setenv("DATA_DIR", customDir)
	if got, want := liveDelaysFilePath(), filepath.Join(customDir, "live_delays.json"); got != want {
		t.Fatalf("liveDelaysFilePath() with DATA_DIR = %q, want %q", got, want)
	}

	t.Setenv("DATA_DIR", "")
	if got, want := liveDelaysFilePath(), filepath.Join(appRoot, "data", "live_delays.json"); got != want {
		t.Fatalf("liveDelaysFilePath() with empty DATA_DIR = %q, want %q", got, want)
	}
}

func TestLiveDelaysReportsAllocationBudget(t *testing.T) {
	s, now := newBenchLiveDelaysStore()
	wantOps := len(liveDelayOperators())

	// Warm up any one-time package state before measuring allocations.
	if reps := s.operatorReports(168, nil, now); len(reps) != wantOps {
		t.Fatalf("warmup operatorReports len=%d, want %d", len(reps), wantOps)
	}
	if reps := s.networkReports(168, nil, now); len(reps) != wantOps {
		t.Fatalf("warmup networkReports len=%d, want %d", len(reps), wantOps)
	}

	runtime.GC()
	var beforeOp, afterOp runtime.MemStats
	runtime.ReadMemStats(&beforeOp)
	opReps := s.operatorReports(168, nil, now)
	runtime.ReadMemStats(&afterOp)
	if len(opReps) != wantOps {
		t.Fatalf("operatorReports(168) len=%d, want %d", len(opReps), wantOps)
	}
	opAlloc := afterOp.TotalAlloc - beforeOp.TotalAlloc
	t.Logf("operatorReports(168) 660k samples: TotalAlloc delta = %d bytes (%.2f MiB)", opAlloc, float64(opAlloc)/(1024*1024))
	const maxOpAllocBytes = 4 * 1024 * 1024 // 4 MiB budget (down from ~52.3 MiB)
	if opAlloc >= maxOpAllocBytes {
		t.Fatalf("operatorReports(168) allocated %d bytes (%.2f MiB), want < 4 MiB", opAlloc, float64(opAlloc)/(1024*1024))
	}

	runtime.GC()
	var beforeNet, afterNet runtime.MemStats
	runtime.ReadMemStats(&beforeNet)
	netReps := s.networkReports(168, nil, now)
	runtime.ReadMemStats(&afterNet)
	if len(netReps) != wantOps {
		t.Fatalf("networkReports(168) len=%d, want %d", len(netReps), wantOps)
	}
	netAlloc := afterNet.TotalAlloc - beforeNet.TotalAlloc
	t.Logf("networkReports(168) 660k samples: TotalAlloc delta = %d bytes (%.2f MiB)", netAlloc, float64(netAlloc)/(1024*1024))
	const maxNetAllocBytes = 2 * 1024 * 1024 // 2 MiB budget (down from ~45.7 MiB)
	if netAlloc >= maxNetAllocBytes {
		t.Fatalf("networkReports(168) allocated %d bytes (%.2f MiB), want < 2 MiB", netAlloc, float64(netAlloc)/(1024*1024))
	}
}

func TestLiveDelaysChunkedStreamingEquivalence(t *testing.T) {
	// Build >2.5 chunks (5,200 samples) across the 2048 and 4096 chunk boundaries,
	// including duplicate timestamps straddling both boundaries, exact cutoff
	// boundary samples, spring-forward DST timestamps, and madridDay==0 fallbacks.
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	now := time.Date(2026, 3, 29, 12, 0, 0, 0, time.UTC)
	const hours = 24.0
	cutoff := now.UnixMilli() - int64(hours*3600000)

	const totalSamples = liveDelaySaveChunkSize*2 + 1104 // 5,200 samples
	samples := make([]liveDelaySample, 0, totalSamples+4)

	// 2 samples strictly before cutoff (must be excluded).
	samples = append(samples,
		liveDelaySample{TsMs: cutoff - 1000, Line: "B25", Stop: "OldStop", TripKey: "old-1", DelayMins: 10},
		liveDelaySample{TsMs: cutoff - 1, Line: "B25", Stop: "OldStop", TripKey: "old-2", DelayMins: 10},
	)
	// 2 samples at exact cutoff (must be included, duplicate timestamp at start).
	dayCut, hrCut := madridDayHour(cutoff)
	samples = append(samples,
		liveDelaySample{TsMs: cutoff, Line: "B25", Stop: "CutStop", TripKey: "cut-1", DelayMins: 1.0, madridDay: dayCut, madridHour: hrCut},
		liveDelaySample{TsMs: cutoff, Line: "H10", Stop: "CutStop", TripKey: "cut-2", DelayMins: 4.0, madridDay: dayCut, madridHour: hrCut},
	)

	// 5,200 in-window samples spanning spring-forward DST (2026-03-28 22:00 UTC -> 2026-03-29 03:00 UTC)
	// with clusters of 12 identical timestamps straddling indices 2048 and 4096.
	dstStart := time.Date(2026, 3, 28, 22, 0, 0, 0, time.UTC).UnixMilli()
	lines := []string{"B25", "H10", "V15"}
	stops := []string{"Pomar", "Centre", "Estació", ""}
	for i := 0; i < totalSamples; i++ {
		ts := dstStart + int64(i)*3000
		// Force duplicate timestamp clusters across both chunk boundaries (2048 and 4096).
		if i >= liveDelaySaveChunkSize-8 && i <= liveDelaySaveChunkSize+6 {
			ts = dstStart + int64(liveDelaySaveChunkSize-8)*3000
		} else if i >= 2*liveDelaySaveChunkSize-8 && i <= 2*liveDelaySaveChunkSize+6 {
			ts = dstStart + int64(2*liveDelaySaveChunkSize-8)*3000
		}
		day, hr := madridDayHour(ts)
		// Leave madridDay == 0 on every 11th sample to test fallback path across chunks.
		if i%11 == 0 {
			day, hr = 0, 0
		}
		samples = append(samples, liveDelaySample{
			TsMs:       ts,
			Line:       lines[i%len(lines)],
			Stop:       stops[i%len(stops)],
			TripKey:    fmt.Sprintf("trip-%d", i%300),
			DelayMins:  float64((i%16)-3) * 0.5,
			madridDay:  day,
			madridHour: hr,
		})
	}
	s.byAgency[ambAgencyID] = &liveDelayBucket{
		samples:  samples,
		lastSeen: map[string]int64{},
		dropped:  9,
	}

	// Verify forEachSampleSince visits every in-window sample exactly once in order,
	// with both default chunk size and a small custom scratch slice.
	wantWindow := samples[2:] // skip the 2 samples < cutoff
	for _, bufSize := range []int{0, 7, liveDelaySaveChunkSize} {
		var scratch []liveDelaySample
		if bufSize > 0 {
			scratch = make([]liveDelaySample, bufSize)
		}
		var got []liveDelaySample
		dropped := s.forEachSampleSince(ambAgencyID, cutoff, "", scratch, func(sm *liveDelaySample) {
			got = append(got, *sm)
		})
		if dropped != 9 {
			t.Fatalf("bufSize=%d: dropped=%d, want 9", bufSize, dropped)
		}
		if len(got) != len(wantWindow) {
			t.Fatalf("bufSize=%d: visited %d samples, want %d", bufSize, len(got), len(wantWindow))
		}
		for i := range wantWindow {
			if got[i] != wantWindow[i] {
				t.Fatalf("bufSize=%d: sample[%d] = %+v, want %+v", bufSize, i, got[i], wantWindow[i])
			}
		}
	}

	// Verify whitespace-only line filter, unknown agency, and zero-sample window.
	wsCount := 0
	if d := s.forEachSampleSince(ambAgencyID, cutoff, "   ", nil, func(*liveDelaySample) { wsCount++ }); d != 9 || wsCount != 0 {
		t.Fatalf("whitespace line filter: dropped=%d count=%d, want (9, 0)", d, wsCount)
	}
	if d := s.forEachSampleSince("unknown_agency", cutoff, "", nil, func(*liveDelaySample) { wsCount++ }); d != 0 || wsCount != 0 {
		t.Fatalf("unknown agency: dropped=%d count=%d, want (0, 0)", d, wsCount)
	}
	if lr := s.lineReport(ambAgencyID, "   ", hours, now); lr.Num("visits") != 0 || len(lr.Arr("stations")) != 0 {
		t.Fatalf("whitespace lineReport: %s", toJSON(lr))
	}

	// Verify operatorReports, networkReports, and lineReport counts match wantWindow exactly.
	opReps := s.operatorReports(hours, nil, now)
	if len(opReps) != 1 {
		t.Fatalf("expected 1 operator report, got %d", len(opReps))
	}
	op := opReps[0].(*Obj)
	if op.Num("visits") != float64(len(wantWindow)) {
		t.Fatalf("operatorReports visits=%v, want %d", op.Num("visits"), len(wantWindow))
	}
	if op.Num("firstTs") != float64(wantWindow[0].TsMs) || op.Num("lastTs") != float64(wantWindow[len(wantWindow)-1].TsMs) {
		t.Fatalf("operatorReports ts bounds=(%v, %v), want (%d, %d)",
			op.Num("firstTs"), op.Num("lastTs"), wantWindow[0].TsMs, wantWindow[len(wantWindow)-1].TsMs)
	}

	netReps := s.networkReports(hours, nil, now)
	if len(netReps) != 1 {
		t.Fatalf("expected 1 network report, got %d", len(netReps))
	}
	netStats := netReps[0].(*Obj).ObjAt("agencyStats")
	if netStats.Num("totalVisits") != float64(len(wantWindow)) {
		t.Fatalf("networkReports totalVisits=%v, want %d", netStats.Num("totalVisits"), len(wantWindow))
	}
	// Verify skipped DST hour 02 has 0 visits.
	if h02 := netReps[0].(*Obj).Arr("hourlyDelays")[2].(*Obj).Num("visitCount"); h02 != 0 {
		t.Fatalf("expected 0 visits at skipped DST hour 02, got %v", h02)
	}

	// Count B25 visits directly and compare with case-insensitive lineReport(" b25 ").
	wantB25 := 0
	for _, sm := range wantWindow {
		if sm.Line == "B25" {
			wantB25++
		}
	}
	lr := s.lineReport(ambAgencyID, " b25 ", hours, now)
	if lr.Num("visits") != float64(wantB25) {
		t.Fatalf("lineReport(' b25 ') visits=%v, want %d", lr.Num("visits"), wantB25)
	}
}

func TestLiveDelaysConcurrentChunkedReportsAndRecord(t *testing.T) {
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	agencies := []string{ambAgencyID, tramTbxAgencyID, sagalesAgencyID}
	base := time.Now().Add(-2 * time.Hour)

	// Seed >2.5 chunks per agency so readers cross multiple chunk boundaries while writers mutate.
	for _, agency := range agencies {
		samples := make([]liveDelaySample, liveDelaySaveChunkSize*2+1000)
		for i := range samples {
			ts := base.Add(time.Duration(i/4) * time.Second).UnixMilli()
			day, hr := madridDayHour(ts)
			samples[i] = liveDelaySample{
				TsMs:       ts,
				Line:       fmt.Sprintf("L%d", i%3),
				Stop:       fmt.Sprintf("Stop-%d", i%5),
				TripKey:    fmt.Sprintf("init-%d", i%200),
				DelayMins:  float64((i%10)-2) * 0.5,
				madridDay:  day,
				madridHour: hr,
			}
		}
		s.byAgency[agency] = &liveDelayBucket{
			samples:  samples,
			lastSeen: map[string]int64{},
		}
	}

	var wg sync.WaitGroup
	// Concurrent writers appending and inserting out-of-order samples.
	for w := 0; w < 3; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				agency := agencies[(id+i)%len(agencies)]
				ts := base.Add(time.Duration(1400+i)*time.Second - time.Duration(i%7)*time.Second)
				s.record(agency, "L1", "Stop-1", fmt.Sprintf("w%d-%d", id, i), int32((i%12)*30), ts)
			}
		}(w)
	}
	// Concurrent report builders streaming across chunk boundaries.
	now := time.Now()
	for r := 0; r < 3; r++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 8; i++ {
				if reps := s.operatorReports(24, nil, now); len(reps) != len(agencies) {
					t.Errorf("operatorReports len=%d, want %d", len(reps), len(agencies))
				}
				if reps := s.networkReports(24, nil, now); len(reps) != len(agencies) {
					t.Errorf("networkReports len=%d, want %d", len(reps), len(agencies))
				}
				if lr := s.lineReport(agencies[id%len(agencies)], "L1", 24, now); lr.Num("visits") == 0 {
					t.Errorf("lineReport visits=0 for %s", agencies[id%len(agencies)])
				}
			}
		}(r)
	}
	wg.Wait()
}

func TestLiveDelaysSkipJSONTokenValue(t *testing.T) {
	// Scalar tokens are no-ops.
	for _, tok := range []json.Token{"hello", float64(42), true, nil} {
		dec := json.NewDecoder(strings.NewReader(""))
		if err := skipJSONTokenValue(dec, tok); err != nil {
			t.Fatalf("skipJSONTokenValue scalar %T(%v): unexpected err %v", tok, tok, err)
		}
	}

	// Valid nested objects and arrays are skipped completely, leaving trailing token readable.
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"nested_object", `{"a":1,"b":[true,null,"x",{"c":[2,3]}],"d":{}} "after"`},
		{"nested_array", `[1,{"k":["v",false,null]},[]] "after"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dec := json.NewDecoder(strings.NewReader(tc.raw))
			first, err := dec.Token()
			if err != nil {
				t.Fatalf("first token: %v", err)
			}
			if err := skipJSONTokenValue(dec, first); err != nil {
				t.Fatalf("skipJSONTokenValue(%s): %v", tc.name, err)
			}
			next, err := dec.Token()
			if err != nil || next != "after" {
				t.Fatalf("expected trailing token \"after\", got tok=%v err=%v", next, err)
			}
		})
	}

	// Unexpected closing delimiter passed as firstTok.
	for _, delim := range []json.Delim{'}', ']'} {
		dec := json.NewDecoder(strings.NewReader(""))
		if err := skipJSONTokenValue(dec, delim); err == nil {
			t.Fatalf("expected error for unexpected delimiter %q", delim)
		}
	}

	// Non-string object key (decoder positioned inside array, caller claims '{').
	{
		dec := json.NewDecoder(strings.NewReader(`[123]`))
		if _, err := dec.Token(); err != nil {
			t.Fatal(err)
		}
		if err := skipJSONTokenValue(dec, json.Delim('{')); err == nil || !strings.Contains(err.Error(), "expected object key") {
			t.Fatalf("expected object key type error, got %v", err)
		}
	}

	// Mismatched closing delimiter (decoder positioned inside empty array, caller claims '{').
	{
		dec := json.NewDecoder(strings.NewReader(`[]`))
		if _, err := dec.Token(); err != nil {
			t.Fatal(err)
		}
		if err := skipJSONTokenValue(dec, json.Delim('{')); err == nil || !strings.Contains(err.Error(), "expected closing") {
			t.Fatalf("expected closing delimiter mismatch error, got %v", err)
		}
	}

	// Malformed / truncated streams covering key error, value error, recursive error, and missing close delimiter.
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"bad_object_key", `{123}`},
		{"truncated_object_value", `{"a":`},
		{"bad_array_value", `[bad]`},
		{"truncated_nested_value", `{"a":{"b":[1,2`},
		{"truncated_object_close", `{"a":1`},
		{"truncated_array_close", `[1,2`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dec := json.NewDecoder(strings.NewReader(tc.raw))
			first, err := dec.Token()
			if err != nil {
				t.Fatalf("first token: %v", err)
			}
			if err := skipJSONTokenValue(dec, first); err == nil {
				t.Fatalf("expected error for %s (%q)", tc.name, tc.raw)
			}
		})
	}
}

func TestLiveDelaysDecodeSampleArrayErrors(t *testing.T) {
	// Malformed sample element inside array.
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"wrong_field_type", `[{"t":"not-int","l":"B25","d":1.5}]`},
		{"scalar_element", `["bad"]`},
		{"truncated_before_close", `[{"t":1000,"l":"B25","d":1.5}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dec := json.NewDecoder(strings.NewReader(tc.raw))
			tok, err := dec.Token()
			if err != nil || tok != json.Delim('[') {
				t.Fatalf("expected '[' token, got %v err=%v", tok, err)
			}
			if _, err := decodeLiveDelaySampleArray(dec, ambAgencyID, 0); err == nil {
				t.Fatalf("expected error for %s (%q)", tc.name, tc.raw)
			}
		})
	}

	// Wrong closing delimiter (decoder positioned inside empty object '{}').
	dec := json.NewDecoder(strings.NewReader(`{}`))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		t.Fatalf("expected '{' token, got %v err=%v", tok, err)
	}
	if _, err := decodeLiveDelaySampleArray(dec, ambAgencyID, 0); err == nil || !strings.Contains(err.Error(), "expected closing ']'") {
		t.Fatalf("expected closing ']' mismatch error, got %v", err)
	}
}

func TestLiveDelaysDecodeDiskStreamRecoveryAndErrors(t *testing.T) {
	now := time.Now()
	freshTs := now.Add(-30 * time.Minute).UnixMilli()
	cutoff := now.Add(-liveDelayMaxAge).UnixMilli()

	// Valid recovery cases: null samples, legacy flat-map array under "samples",
	// null agency arrays, null unknown keys, and unknown nested objects/scalars.
	t.Run("null_samples_and_unknown_fields", func(t *testing.T) {
		raw := fmt.Sprintf(`{
			"samples": null,
			"extraNull": null,
			"meta": {"version": 2, "tags": ["a", {"b": true}], "count": 9},
			"flag": false,
			"samples": {
				%q: null,
				%q: [{"t": %d, "l": " b25 ", "s": "Pomar", "k": "k1", "d": 2.5}]
			},
			"dropped": {%q: 4}
		}`, tramTbxAgencyID, ambAgencyID, freshTs, ambAgencyID)
		samples, dropped, err := decodeLiveDelayDiskStream(bytes.NewReader([]byte(raw)), cutoff)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, ok := samples[tramTbxAgencyID]; !ok || samples[tramTbxAgencyID] != nil {
			t.Fatalf("expected nil slice for null agency array, got %#v", samples[tramTbxAgencyID])
		}
		if len(samples[ambAgencyID]) != 1 || samples[ambAgencyID][0].Line != "B25" || dropped[ambAgencyID] != 4 {
			t.Fatalf("unexpected decoded samples=%+v dropped=%+v", samples, dropped)
		}
	})

	t.Run("legacy_flat_array_under_samples_key", func(t *testing.T) {
		raw := fmt.Sprintf(`{"samples":[{"t":%d,"l":"t1","d":1.5}]}`, freshTs)
		samples, dropped, err := decodeLiveDelayDiskStream(bytes.NewReader([]byte(raw)), cutoff)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if dropped != nil {
			t.Fatalf("expected nil dropped map for legacy payload, got %+v", dropped)
		}
		if len(samples["samples"]) != 1 || samples["samples"][0].Line != "T1" {
			t.Fatalf("unexpected legacy samples under 'samples' key: %+v", samples)
		}
	})

	// Error cases covering every malformed/truncated/trailing-token branch.
	errorCases := []struct {
		name string
		raw  string
	}{
		{"empty_stream", ``},
		{"non_object_root_array", `[]`},
		{"non_object_root_scalar", `"hello"`},
		{"truncated_samples_value", `{"samples":`},
		{"legacy_samples_array_bad_element", `{"samples":["bad"]}`},
		{"samples_non_object", `{"samples":123}`},
		{"samples_bad_agency_key", `{"samples":{123}}`},
		{"samples_truncated_agency_value", `{"samples":{"amb":`},
		{"samples_non_array_agency_value", `{"samples":{"amb":{}}}`},
		{"samples_bad_agency_array_element", `{"samples":{"amb":["bad"]}}`},
		{"samples_truncated_close", `{"samples":{"amb":[]`},
		{"malformed_dropped_map", `{"samples":{},"dropped":"not-a-map"}`},
		{"truncated_unknown_key_value", `{"extra":`},
		{"legacy_agency_bad_array_element", `{"amb":["bad"]}`},
		{"unknown_nested_object_truncated", `{"meta":{"nested":[1,2`},
		{"truncated_top_level_close", `{"samples":{}`},
		{"trailing_json_token", `{"samples":{}} {}`},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := decodeLiveDelayDiskStream(bytes.NewReader([]byte(tc.raw)), cutoff); err == nil {
				t.Fatalf("expected error for %s (%q)", tc.name, tc.raw)
			}
		})
	}
}

func TestLiveDelaysInitPathMergeAppendSortAndPrune(t *testing.T) {
	now := time.Now()
	staleTs := now.Add(-liveDelayMaxAge - 2*time.Hour).UnixMilli()
	olderTs := now.Add(-2 * time.Hour).UnixMilli()
	middleTs := now.Add(-1 * time.Hour).UnixMilli()
	newerTs := now.Add(-10 * time.Minute).UnixMilli()

	// Pre-populate bucket with a stale sample and a newer sample so initPath hits
	// the merge-append branch (len(bkt.samples) > 0), sorts combined samples, and prunes stale ones.
	s := &liveDelaysStore{
		byAgency: map[string]*liveDelayBucket{
			tramTbsAgencyID: {
				samples: []liveDelaySample{
					{TsMs: staleTs, Line: "B25", DelayMins: 1.0},
					{TsMs: newerTs, Line: "B25", Stop: "Newer", DelayMins: 4.0},
				},
				lastSeen: map[string]int64{},
			},
		},
	}

	snapPath := filepath.Join(t.TempDir(), "merge_snapshot.json")
	env := liveDelayDiskFile{
		Samples: map[string][]liveDelaySample{
			tramTbsAgencyID: {
				{TsMs: middleTs, Line: "B25", Stop: "Middle", DelayMins: 2.0},
				{TsMs: olderTs, Line: "B25", Stop: "Older", DelayMins: 1.5},
			},
		},
		Dropped: map[string]int{tramTbsAgencyID: 5},
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(snapPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	s.initPath(snapPath)

	bkt := s.byAgency[tramTbsAgencyID]
	if bkt == nil {
		t.Fatal("expected AMB bucket after initPath")
	}
	if bkt.dropped != 5 {
		t.Fatalf("expected dropped=5, got %d", bkt.dropped)
	}
	if len(bkt.samples) != 3 {
		t.Fatalf("expected 3 merged fresh samples (stale pruned), got %d: %+v", len(bkt.samples), bkt.samples)
	}
	if bkt.samples[0].TsMs != olderTs || bkt.samples[1].TsMs != middleTs || bkt.samples[2].TsMs != newerTs {
		t.Fatalf("expected samples sorted ascending by TsMs, got %+v", bkt.samples)
	}
}

func TestLiveDelaysFormatSampleJSONAndSaveInvalidDelay(t *testing.T) {
	var buf bytes.Buffer
	var numBuf [32]byte

	// Non-finite delays must be rejected.
	for _, tc := range []struct {
		name string
		val  float64
	}{
		{"NaN", math.NaN()},
		{"+Inf", math.Inf(1)},
		{"-Inf", math.Inf(-1)},
	} {
		t.Run("format_"+tc.name, func(t *testing.T) {
			buf.Reset()
			sm := liveDelaySample{TsMs: 1700000000000, Line: "B25", DelayMins: tc.val}
			if err := formatLiveDelaySampleJSON(&buf, numBuf[:0], &sm); err == nil {
				t.Fatalf("expected error formatting %s delay", tc.name)
			}
		})
	}

	// Valid sample with Stop and TripKey formats cleanly.
	buf.Reset()
	valid := liveDelaySample{TsMs: 1700000000000, Line: "B25", Stop: "Pomar", TripKey: "k1", DelayMins: 2.5}
	if err := formatLiveDelaySampleJSON(&buf, numBuf[:0], &valid); err != nil {
		t.Fatalf("unexpected format error: %v", err)
	}
	var roundTrip liveDelaySample
	if err := json.Unmarshal(buf.Bytes(), &roundTrip); err != nil || roundTrip != valid {
		t.Fatalf("round-trip mismatch: got=%+v want=%+v err=%v", roundTrip, valid, err)
	}

	// save() encountering a non-finite delay aborts atomic write, preserves prior file,
	// removes .tmp, and resets retry state (dirty=true, lastSave=zero).
	now := time.Now()
	freshTs := now.Add(-5 * time.Minute).UnixMilli()
	for _, tc := range []struct {
		name string
		val  float64
	}{
		{"NaN", math.NaN()},
		{"+Inf", math.Inf(1)},
		{"-Inf", math.Inf(-1)},
	} {
		t.Run("save_"+tc.name, func(t *testing.T) {
			savePath := filepath.Join(t.TempDir(), "live_delays.json")
			sentinel := []byte(`{"samples":{}}` + "\n")
			if err := os.WriteFile(savePath, sentinel, 0o644); err != nil {
				t.Fatal(err)
			}
			s := &liveDelaysStore{
				path:     savePath,
				dirty:    true,
				lastSave: now,
				byAgency: map[string]*liveDelayBucket{
					ambAgencyID: {
						samples: []liveDelaySample{
							{TsMs: freshTs, Line: "B25", DelayMins: tc.val},
						},
					},
				},
			}
			s.save(true)

			if !s.dirty || !s.lastSave.IsZero() {
				t.Fatalf("expected retry reset (dirty=true, lastSave=zero), got dirty=%v lastSave=%v", s.dirty, s.lastSave)
			}
			if _, err := os.Stat(savePath + ".tmp"); !os.IsNotExist(err) {
				t.Fatalf("expected .tmp file cleaned up on formatter error")
			}
			got, err := os.ReadFile(savePath)
			if err != nil {
				t.Fatalf("read preserved file: %v", err)
			}
			if !bytes.Equal(got, sentinel) {
				t.Fatalf("expected original file preserved, got %q", string(got))
			}
		})
	}
}

func TestLiveDelaysCopySampleChunkEdgesAndSameTimestampPagination(t *testing.T) {
	now := time.Now()
	sameTs := now.Add(-15 * time.Minute).UnixMilli()
	totalSame := liveDelaySaveChunkSize + 452 // 2500 samples sharing one timestamp

	samples := make([]liveDelaySample, totalSame)
	for i := range samples {
		samples[i] = liveDelaySample{
			TsMs:      sameTs,
			Line:      "B25",
			TripKey:   fmt.Sprintf("same-%d", i),
			DelayMins: float64(i%5) * 0.5,
		}
	}

	s := &liveDelaysStore{
		path:  filepath.Join(t.TempDir(), "same_ts.json"),
		dirty: true,
		byAgency: map[string]*liveDelayBucket{
			tramTbxAgencyID: {samples: nil},
			ambAgencyID:     {samples: samples},
		},
	}

	scratch := make([]liveDelaySample, liveDelaySaveChunkSize)

	// Missing agency bucket and empty agency bucket return n=0, preserving cursor.
	if n, nextTs, nextSkip := s.copySampleChunk("unknown_agency", scratch, sameTs, 3); n != 0 || nextTs != sameTs || nextSkip != 3 {
		t.Fatalf("missing bucket: got (%d, %d, %d), want (0, %d, 3)", n, nextTs, nextSkip, sameTs)
	}
	if n, nextTs, nextSkip := s.copySampleChunk(tramTbxAgencyID, scratch, sameTs, 2); n != 0 || nextTs != sameTs || nextSkip != 2 {
		t.Fatalf("empty bucket: got (%d, %d, %d), want (0, %d, 2)", n, nextTs, nextSkip, sameTs)
	}

	// Zero-length scratch slice returns n=0, preserving cursor.
	if n, nextTs, nextSkip := s.copySampleChunk(ambAgencyID, make([]liveDelaySample, 0), sameTs, 0); n != 0 || nextTs != sameTs || nextSkip != 0 {
		t.Fatalf("zero scratch: got (%d, %d, %d), want (0, %d, 0)", n, nextTs, nextSkip, sameTs)
	}

	// Paginate >2048 samples sharing the same timestamp: exercises lastTs == minTs branch.
	n1, ts1, skip1 := s.copySampleChunk(ambAgencyID, scratch, sameTs, 0)
	if n1 != liveDelaySaveChunkSize || ts1 != sameTs || skip1 != liveDelaySaveChunkSize {
		t.Fatalf("chunk 1: got (%d, %d, %d), want (%d, %d, %d)", n1, ts1, skip1, liveDelaySaveChunkSize, sameTs, liveDelaySaveChunkSize)
	}
	n2, ts2, skip2 := s.copySampleChunk(ambAgencyID, scratch, ts1, skip1)
	if n2 != totalSame-liveDelaySaveChunkSize || ts2 != sameTs || skip2 != totalSame {
		t.Fatalf("chunk 2: got (%d, %d, %d), want (%d, %d, %d)", n2, ts2, skip2, totalSame-liveDelaySaveChunkSize, sameTs, totalSame)
	}
	if scratch[0].TripKey != fmt.Sprintf("same-%d", liveDelaySaveChunkSize) || scratch[n2-1].TripKey != fmt.Sprintf("same-%d", totalSame-1) {
		t.Fatalf("chunk 2 boundary mismatch: first=%q last=%q", scratch[0].TripKey, scratch[n2-1].TripKey)
	}
	n3, _, _ := s.copySampleChunk(ambAgencyID, scratch, ts2, skip2)
	if n3 != 0 {
		t.Fatalf("chunk 3: expected 0, got %d", n3)
	}

	// End-to-end save + reload preserves all 2,500 same-timestamp samples.
	s.save(true)
	reloaded := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	reloaded.initPath(s.path)
	if bkt := reloaded.byAgency[ambAgencyID]; bkt == nil || len(bkt.samples) != totalSame {
		t.Fatalf("expected %d reloaded same-timestamp samples, got %+v", totalSame, bkt)
	}
}

func TestLiveDelaysSaveMaxEmitPerAgencyTruncation(t *testing.T) {
	const totalSamples = liveDelayMaxPerAgency + 1500 // 61,500 > maxEmitPerAgency (61,000)
	const wantCapped = liveDelayMaxPerAgency + 1000   // 61,000

	baseTs := time.Now().Add(-2 * time.Hour).UnixMilli()
	samples := make([]liveDelaySample, totalSamples)
	for i := range samples {
		samples[i] = liveDelaySample{
			TsMs:      baseTs + int64(i),
			Line:      "B25",
			DelayMins: 1.5,
		}
	}

	savePath := filepath.Join(t.TempDir(), "capped_live_delays.json")
	s := &liveDelaysStore{
		path:  savePath,
		dirty: true,
		byAgency: map[string]*liveDelayBucket{
			tramTbsAgencyID: {samples: samples},
		},
	}

	s.save(true)

	raw, err := os.ReadFile(savePath)
	if err != nil {
		t.Fatalf("read saved file: %v", err)
	}
	assertNoDuplicateAgencyKeysInLiveDelayJSON(t, raw)

	var decoded liveDelayDiskFile
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal capped JSON: %v", err)
	}
	if got := len(decoded.Samples[tramTbsAgencyID]); got != wantCapped {
		t.Fatalf("expected emitted samples capped at %d, got %d", wantCapped, got)
	}
}

func TestLiveDelaysStartLiveDelayStoreLifecycle(t *testing.T) {
	// Snapshot and restore package-level liveDelaysLive state so other tests remain isolated.
	liveDelaysLive.saveMu.Lock()
	liveDelaysLive.mu.Lock()
	origPath := liveDelaysLive.path
	origDirty := liveDelaysLive.dirty
	origWriteSeq := liveDelaysLive.writeSeq
	origLastSave := liveDelaysLive.lastSave
	origByAgency := liveDelaysLive.byAgency
	liveDelaysLive.path = ""
	liveDelaysLive.dirty = false
	liveDelaysLive.writeSeq = 0
	liveDelaysLive.lastSave = time.Time{}
	liveDelaysLive.byAgency = map[string]*liveDelayBucket{}
	liveDelaysLive.mu.Unlock()
	liveDelaysLive.saveMu.Unlock()

	t.Cleanup(func() {
		liveDelaysLive.saveMu.Lock()
		liveDelaysLive.mu.Lock()
		liveDelaysLive.path = origPath
		liveDelaysLive.dirty = origDirty
		liveDelaysLive.writeSeq = origWriteSeq
		liveDelaysLive.lastSave = origLastSave
		liveDelaysLive.byAgency = origByAgency
		liveDelaysLive.mu.Unlock()
		liveDelaysLive.saveMu.Unlock()
	})

	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)

	now := time.Now()
	seedTs := now.Add(-20 * time.Minute).UnixMilli()
	seedFile := filepath.Join(dataDir, "live_delays.json")
	seedRaw, err := json.Marshal(liveDelayDiskFile{
		Samples: map[string][]liveDelaySample{
			tramTbsAgencyID: {
				{TsMs: seedTs, Line: "B25", Stop: "Pomar", TripKey: "seed-1", DelayMins: 2.0},
			},
		},
		Dropped: map[string]int{tramTbsAgencyID: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(seedFile, seedRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	stop := startLiveDelayStore()

	// Startup must have loaded the seeded snapshot.
	// (in the memory or, just after a full hour, already in the files).
	count := func(s *liveDelaysStore, agency string) (n int, line string, dropped int) {
		dropped = s.forEachSampleSince(agency, now.Add(-time.Hour).UnixMilli(), "", nil, func(sm *liveDelaySample) { n, line = n+1, sm.Line })
		return n, line, dropped
	}
	loadedCount, _, loadedDropped := count(liveDelaysLive, tramTbsAgencyID)
	if loadedCount != 1 || loadedDropped != 2 {
		t.Fatalf("expected 1 loaded sample and dropped=2 after startLiveDelayStore, got count=%d dropped=%d", loadedCount, loadedDropped)
	}

	// Record a new sample and invoke the shutdown flusher.
	liveDelaysLive.record(tramTbxAgencyID, "T1", "Francesc Macià", "live-1", 180, now.Add(-1*time.Minute))
	stop()

	reloaded := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	reloaded.initPath(seedFile)
	if err := reloaded.openArchive(filepath.Join(dataDir, "live_delays")); err != nil {
		t.Fatal(err)
	}
	if n, line, _ := count(reloaded, tramTbsAgencyID); n != 1 || line != "B25" {
		t.Fatalf("expected seeded AMB sample persisted after shutdown flush, got %d of line %q", n, line)
	}
	if n, line, _ := count(reloaded, tramTbxAgencyID); n != 1 || line != "T1" {
		t.Fatalf("expected newly recorded TRAM sample persisted after shutdown flush, got %d of line %q", n, line)
	}
}
