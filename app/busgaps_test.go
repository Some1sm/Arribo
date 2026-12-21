package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBusGapStoreGPSAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus_gaps.json")
	st := newBusGapStore(path)
	t0 := time.Date(2026, 11, 25, 18, 0, 0, 0, madrid)

	// Two buses so feedWide is false (bus 2 reports while bus 1 is silent).
	st.observeGPS(movAgencyID, "1102", "C-10", "1", "Metro La Pau", 41.423, 2.206, float64(t0.UnixMilli()))
	st.observeGPS(movAgencyID, "1105", "e11.1", "1", "Pl. Tereses", 41.540, 2.444, float64(t0.Add(60*time.Second).UnixMilli()))
	st.observeGPS(movAgencyID, "1105", "e11.1", "1", "Pl. Tereses", 41.535, 2.440, float64(t0.Add(120*time.Second).UnixMilli()))
	// Bus 1102 returns after 3 minutes (180 s >= 90 s gap threshold).
	st.observeGPS(movAgencyID, "1102", "C-10", "1", "Francesc Macià", 41.448, 2.243, float64(t0.Add(180*time.Second).UnixMilli()))

	now := float64(t0.Add(5 * time.Minute).UnixMilli())
	res := st.hotspots(movAgencyID, "gps", "", "", 7, now)
	totals := res.ObjAt("totals")
	if totals.Num("mapped") != 1 || totals.Num("vehicles") != 1 {
		t.Fatalf("expected 1 mapped Moventis GPS gap, got %s", toJSON(totals))
	}
	cells := res.Arr("cells")
	if len(cells) != 1 || jsString(cells[0].(*Obj).Get("stopName")) != "Metro La Pau" {
		t.Fatalf("unexpected cell: %s", toJSON(cells))
	}

	// Verify disk persistence across reload.
	st.save(true)
	reloaded := newBusGapStore(path)
	res2 := reloaded.hotspots(movAgencyID, "gps", "C-10", "", 7, now)
	if res2.ObjAt("totals").Num("mapped") != 1 {
		t.Fatalf("expected persisted C-10 gap after reload, got %s", toJSON(res2.ObjAt("totals")))
	}
}

func TestBusGapStorePerStopArrivalDropout(t *testing.T) {
	st := newBusGapStore(filepath.Join(t.TempDir(), "bus_gaps.json"))
	static := &movStatic{
		Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{
			53: {{
				LineID: 53, Trayecto: 2, Dest: "MATARÓ",
				Stops: []movStop{{ID: 7192, Name: "Francesc Macià/Maria Cristina", Lat: 41.4476, Lon: 2.2426}},
			}},
		},
	}
	t0 := time.Date(2026, 11, 25, 18, 0, 0, 0, madrid)

	// Poll 1: live bus is 12 min away (720 s -> expected 18:12).
	st.observeMovStopArrivals(static, 7192, []movStopETA{
		{LineID: 53, Dest: "Mataró", EtaSec: []float64{720}},
	}, t0)

	// Poll 2 (4 min later, 18:04 — bus should still be 8 min away!): live prediction vanished!
	st.observeMovStopArrivals(static, 7192, []movStopETA{
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"18:12", "18:57"}},
	}, t0.Add(4*time.Minute))

	now := float64(t0.Add(5 * time.Minute).UnixMilli())
	res := st.hotspots(movAgencyID, "stop", "", "", 7, now)
	if res.ObjAt("totals").Num("mapped") != 1 {
		t.Fatalf("expected 1 per-stop signal loss, got %s", toJSON(res.ObjAt("totals")))
	}
	cell := res.Arr("cells")[0].(*Obj)
	if jsString(cell.Get("stopName")) != "Francesc Macià/Maria Cristina" {
		t.Fatalf("expected Francesc Macià/Maria Cristina, got %s", toJSON(cell))
	}
	// GPS mode must remain separate (0 GPS gaps).
	gpsRes := st.hotspots(movAgencyID, "gps", "", "", 7, now)
	if gpsRes.ObjAt("totals").Num("mapped") != 0 {
		t.Fatalf("stop dropout leaked into gps mode: %s", toJSON(gpsRes.ObjAt("totals")))
	}
}

func TestBusGapStoreSaveFailureRetryReset(t *testing.T) {
	var nilStore *busGapStore
	nilStore.save(true)

	dir := t.TempDir()
	now := time.Now()

	// Empty path and !dirty / throttled guards.
	st := newBusGapStore("")
	st.dirty = true
	st.save(true)

	st = newBusGapStore(filepath.Join(dir, "gaps.json"))
	st.dirty = false
	st.save(true)
	if _, err := os.Stat(st.path); !os.IsNotExist(err) {
		t.Fatal("expected no write when !dirty")
	}
	st.dirty = true
	st.lastSave = now
	st.save(false)
	if _, err := os.Stat(st.path); !os.IsNotExist(err) {
		t.Fatal("expected no write when throttled")
	}

	// Mkdir failure: parent is a regular file -> dirty=true and lastSave reset to zero.
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	st.path = filepath.Join(blocker, "bus_gaps.json")
	st.dirty = true
	st.lastSave = now
	st.save(true)
	if !st.dirty || !st.lastSave.IsZero() {
		t.Fatalf("expected retry reset on mkdir failure, got dirty=%v lastSave=%v", st.dirty, st.lastSave)
	}

	// Rename failure: destination path is an existing directory -> dirty=true and lastSave reset to zero.
	targetDir := filepath.Join(dir, "existing_dir")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st.path = targetDir
	st.dirty = true
	st.lastSave = now
	st.save(true)
	if !st.dirty || !st.lastSave.IsZero() {
		t.Fatalf("expected retry reset on rename failure, got dirty=%v lastSave=%v", st.dirty, st.lastSave)
	}
}

func TestBusGapStoreDetectorForSagalesBounds(t *testing.T) {
	origSagales := sagalesLive.Load()
	t.Cleanup(func() { sagalesLive.Store(origSagales) })

	// Small line count (10 lines): cycleMs = 40s, minGap = 60s -> floored to 180s; maxGap = 540s -> floored to 20m.
	smallLines := make([]int, 10)
	for i := range smallLines {
		smallLines[i] = i + 1
	}
	sagalesLive.Store(&sagalesPoller{lineIDs: smallLines})
	stSmall := newBusGapStore(filepath.Join(t.TempDir(), "small.json"))
	detSmall := stSmall.detectorFor(sagalesAgencyID)
	if detSmall.minMs != 180*1000 || detSmall.maxMs != 20*60*1000 {
		t.Fatalf("expected floored Sagales bounds (180000, 1200000), got (%v, %v)", detSmall.minMs, detSmall.maxMs)
	}
	// Cached on second call.
	if stSmall.detectorFor(sagalesAgencyID) != detSmall {
		t.Fatal("expected detectorFor to return cached detector")
	}

	// Large line count (100 lines): cycleMs = 400s, minGap = 600s (>180s), maxGap = 1800s (30m > 20m).
	largeLines := make([]int, 100)
	for i := range largeLines {
		largeLines[i] = i + 1
	}
	sagalesLive.Store(&sagalesPoller{lineIDs: largeLines})
	stLarge := newBusGapStore(filepath.Join(t.TempDir(), "large.json"))
	detLarge := stLarge.detectorFor(sagalesAgencyID)
	if detLarge.minMs != 600*1000 || detLarge.maxMs != 1800*1000 {
		t.Fatalf("expected scaled Sagales bounds (600000, 1800000), got (%v, %v)", detLarge.minMs, detLarge.maxMs)
	}

	// Non-Sagalés agency uses default 90s..15m bounds.
	detAmb := stLarge.detectorFor(ambAgencyID)
	if detAmb.minMs != 90*1000 || detAmb.maxMs != 15*60*1000 {
		t.Fatalf("expected default AMB bounds (90000, 900000), got (%v, %v)", detAmb.minMs, detAmb.maxMs)
	}
}

func TestBusGapStoreAppendLockedRetentionAndPerAgencyCap(t *testing.T) {
	st := newBusGapStore(filepath.Join(t.TempDir(), "cap.json"))
	nowMs := float64(time.Now().UnixMilli())
	expiredMs := float64(time.Now().Add(-busGapRetention - time.Hour).UnixMilli())

	// Seed: 500 expired records + 3000 noisy-agency records + 2500 quiet-agency records = 6000 records.
	// Adding 1 more record triggers len(s.recs) > busGapMaxRecs (6000).
	st.recs = make([]busGapRecord, 0, busGapMaxRecs+1)
	var id int64 = 1
	for i := 0; i < 500; i++ {
		st.recs = append(st.recs, busGapRecord{ID: id, AgencyID: movAgencyID, LostTs: expiredMs})
		id++
	}
	for i := 0; i < 3000; i++ {
		st.recs = append(st.recs, busGapRecord{ID: id, AgencyID: ambAgencyID, LostTs: nowMs - float64(3000-i)*1000})
		id++
	}
	for i := 0; i < 2500; i++ {
		st.recs = append(st.recs, busGapRecord{ID: id, AgencyID: sagalesAgencyID, LostTs: nowMs - float64(2500-i)*1000})
		id++
	}

	// Trigger cap eviction with one more noisy-agency record.
	st.appendLocked(busGapRecord{ID: id, AgencyID: ambAgencyID, LostTs: nowMs})

	counts := map[string]int{}
	var oldestAmbID int64 = 1 << 60
	var newestAmbID int64
	for i, r := range st.recs {
		counts[r.AgencyID]++
		if r.AgencyID == ambAgencyID {
			if r.ID < oldestAmbID {
				oldestAmbID = r.ID
			}
			if r.ID > newestAmbID {
				newestAmbID = r.ID
			}
		}
		if i > 0 && st.recs[i].ID < st.recs[i-1].ID {
			t.Fatalf("expected chronological order preserved after eviction at index %d", i)
		}
	}

	if counts[movAgencyID] != 0 {
		t.Fatalf("expected all expired movAgencyID records dropped, got %d", counts[movAgencyID])
	}
	if counts[ambAgencyID] != busGapMaxPerAgency {
		t.Fatalf("expected ambAgencyID capped at %d, got %d", busGapMaxPerAgency, counts[ambAgencyID])
	}
	if counts[sagalesAgencyID] != 2500 {
		t.Fatalf("expected all 2500 sagalesAgencyID records preserved, got %d", counts[sagalesAgencyID])
	}
	// Newest ambAgencyID record must be kept, oldest evicted.
	if newestAmbID != id || oldestAmbID <= 500 {
		t.Fatalf("expected newest AMB records kept (newest=%d want %d, oldest=%d)", newestAmbID, id, oldestAmbID)
	}
}

func TestNearestStopNameForBus(t *testing.T) {
	origMov := movLive.Load()
	t.Cleanup(func() { movLive.Store(origMov) })

	// Moventis branch: inject movPoller with static routes/stops.
	mp := &movPoller{}
	mp.snap.Store(&movSnapshot{
		Static: &movStatic{
			Lines: map[int]movLine{
				53: {ID: 53, Code: "C-10"},
				99: {ID: 99, Code: "E11.1"},
			},
			Routes: map[int][]movRoute{
				53: {{
					LineID: 53,
					Stops: []movStop{
						{Name: "", Lat: 41.5380, Lon: 2.4450},           // empty name ignored
						{Name: "ZeroCoord", Lat: 0, Lon: 0},             // zero coord ignored
						{Name: "Far Stop", Lat: 41.5500, Lon: 2.4600},   // >350m away
						{Name: "Near Stop", Lat: 41.5382, Lon: 2.4451},  // ~24m away
						{Name: "Other Stop", Lat: 41.5395, Lon: 2.4451}, // ~167m away
					},
				}},
			},
		},
	})
	movLive.Store(mp)

	if got := nearestStopNameForBus(movAgencyID, "c10", 41.5380, 2.4450); got != "Near Stop" {
		t.Fatalf("movAgencyID nearest stop = %q, want Near Stop", got)
	}
	if got := nearestStopNameForBus(movAgencyID, "C-10", 41.6000, 2.5000); got != "" {
		t.Fatalf("movAgencyID far coord = %q, want empty", got)
	}

	// rtCatalog branch: direct profile match and ambNormLine fallback match.
	testAgency := "test_busgaps_catalog"
	rtCatalog.Store(testAgency, &rtCatalogOp{
		Profiles: map[string]*rtLineProfile{
			"B-25": {
				Directions: []rtLineDirection{
					{
						Stops: []rtLineStop{
							{Name: "Catalog Near", Lat: 41.4480, Lon: 2.2430},
							{Name: "Catalog Far", Lat: 41.4600, Lon: 2.2600},
						},
					},
				},
			},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(testAgency) })

	if got := nearestStopNameForBus(testAgency, "B-25", 41.4481, 2.2430); got != "Catalog Near" {
		t.Fatalf("direct catalog match = %q, want Catalog Near", got)
	}
	if got := nearestStopNameForBus(testAgency, "b25", 41.4481, 2.2430); got != "Catalog Near" {
		t.Fatalf("normalized catalog match = %q, want Catalog Near", got)
	}
	if got := nearestStopNameForBus(testAgency, "B-25", 41.5000, 2.3000); got != "" {
		t.Fatalf("catalog far coord = %q, want empty", got)
	}
}

func TestObserveMovStopArrivalsTransitions(t *testing.T) {
	static := &movStatic{
		Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{
			53: {{
				LineID: 53, Trayecto: 2, Dest: "MATARÓ",
				Stops: []movStop{{ID: 7192, Name: "Synthetic Stop", Lat: 41.5000, Lon: 2.4000}},
			}},
		},
	}
	wk := [3]int{53, 2, 7192}
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid)

	t.Run("guard clauses are no-ops", func(t *testing.T) {
		var nilStore *busGapStore
		nilStore.observeMovStopArrivals(static, 7192, nil, t0)

		st := newBusGapStore(filepath.Join(t.TempDir(), "guards.json"))
		st.observeMovStopArrivals(nil, 7192, nil, t0)
		st.observeMovStopArrivals(static, 0, nil, t0)
		st.observeMovStopArrivals(static, 99999, nil, t0) // unknown stop -> zero coord
		if len(st.watches) != 0 || len(st.recs) != 0 {
			t.Fatalf("expected no watches or recs on guard calls, got watches=%d recs=%d", len(st.watches), len(st.recs))
		}
	})

	t.Run("natural arrival expiry remSec <= 0 deletes watch with no gap", func(t *testing.T) {
		st := newBusGapStore(filepath.Join(t.TempDir(), "expiry.json"))
		// Poll 1: bus 300s away (expected 10:05).
		st.observeMovStopArrivals(static, 7192, []movStopETA{
			{LineID: 53, Dest: "MATARÓ", EtaSec: []float64{300}},
		}, t0)
		if st.watches[wk] == nil {
			t.Fatal("expected watch created on poll 1")
		}
		// Poll 2: 360s later (10:06, remSec = -60 <= 0) with no incoming ETA.
		st.observeMovStopArrivals(static, 7192, nil, t0.Add(360*time.Second))
		if st.watches[wk] != nil {
			t.Fatal("expected expired watch deleted")
		}
		if len(st.recs) != 0 {
			t.Fatalf("expected 0 gaps on natural expiry, got %d", len(st.recs))
		}
	})

	t.Run("short-poll watch refresh and deletion below stopLossMinEtaSec", func(t *testing.T) {
		st := newBusGapStore(filepath.Join(t.TempDir(), "shortpoll.json"))
		// Poll 1: bus 240s away (expected 10:04).
		st.observeMovStopArrivals(static, 7192, []movStopETA{
			{LineID: 53, Dest: "MATARÓ", EtaSec: []float64{240}},
		}, t0)
		// Poll 2: 30s later (dtPoll < 60s), empty ETA should not declare a gap.
		st.observeMovStopArrivals(static, 7192, nil, t0.Add(30*time.Second))
		if len(st.recs) != 0 || st.watches[wk] == nil {
			t.Fatalf("short poll without ETA should keep watch and record 0 gaps, got recs=%d watch=%v", len(st.recs), st.watches[wk])
		}
		// Poll 3: 45s after poll 1 (dtPoll < 60s), matching ETA 210s refreshes LastSeen and ExpectedAt.
		tRefresh := t0.Add(45 * time.Second)
		st.observeMovStopArrivals(static, 7192, []movStopETA{
			{LineID: 53, Dest: "MATARÓ", EtaSec: []float64{210}},
		}, tRefresh)
		w := st.watches[wk]
		if w == nil || !w.LastSeen.Equal(tRefresh) || !w.ExpectedAt.Equal(tRefresh.Add(210*time.Second)) {
			t.Fatalf("expected watch refreshed on short poll, got %+v", w)
		}
		// Poll 4: 30s after poll 3 (dtPoll < 60s), matching ETA 150s (< stopLossMinEtaSec=180s) deletes watch.
		st.observeMovStopArrivals(static, 7192, []movStopETA{
			{LineID: 53, Dest: "MATARÓ", EtaSec: []float64{150}},
		}, tRefresh.Add(30*time.Second))
		if st.watches[wk] != nil || len(st.recs) != 0 {
			t.Fatalf("expected watch deleted below stopLossMinEtaSec with 0 gaps, got watch=%v recs=%d", st.watches[wk], len(st.recs))
		}
	})

	t.Run("regular-poll watch refresh and deletion below stopLossMinEtaSec", func(t *testing.T) {
		st := newBusGapStore(filepath.Join(t.TempDir(), "regpoll.json"))
		st.observeMovStopArrivals(static, 7192, []movStopETA{
			{LineID: 53, Dest: "MATARÓ", EtaSec: []float64{300}},
		}, t0)
		// Poll 2: 90s later (dtPoll >= 60s), matching ETA 210s refreshes watch.
		t2 := t0.Add(90 * time.Second)
		st.observeMovStopArrivals(static, 7192, []movStopETA{
			{LineID: 53, Dest: "MATARÓ", EtaSec: []float64{210}},
		}, t2)
		if w := st.watches[wk]; w == nil || !w.LastSeen.Equal(t2) {
			t.Fatalf("expected watch refreshed on regular poll, got %+v", w)
		}
		// Poll 3: 90s later, matching ETA 120s (< stopLossMinEtaSec=180s) deletes watch.
		st.observeMovStopArrivals(static, 7192, []movStopETA{
			{LineID: 53, Dest: "MATARÓ", EtaSec: []float64{120}},
		}, t2.Add(90*time.Second))
		if st.watches[wk] != nil || len(st.recs) != 0 {
			t.Fatalf("expected watch deleted below stopLossMinEtaSec, got watch=%v recs=%d", st.watches[wk], len(st.recs))
		}
	})

	t.Run("stale-watch pruning above 500 entries", func(t *testing.T) {
		st := newBusGapStore(filepath.Join(t.TempDir(), "prune.json"))
		// Seed 505 watches: 10 stale (> 45 min old) and 495 fresh (10 min old).
		for i := 0; i < 10; i++ {
			st.watches[[3]int{900, 1, i + 1}] = &busStopWatch{
				LastSeen:   t0.Add(-50 * time.Minute),
				ExpectedAt: t0.Add(-40 * time.Minute),
			}
		}
		for i := 0; i < 495; i++ {
			st.watches[[3]int{901, 1, i + 1}] = &busStopWatch{
				LastSeen:   t0.Add(-10 * time.Minute),
				ExpectedAt: t0.Add(5 * time.Minute),
			}
		}
		st.observeMovStopArrivals(static, 7192, nil, t0)
		if len(st.watches) != 495 {
			t.Fatalf("expected 495 fresh watches remaining after stale pruning, got %d", len(st.watches))
		}
	})
}

func TestGapLinesForAgency(t *testing.T) {
	origMov := movLive.Load()
	t.Cleanup(func() { movLive.Store(origMov) })

	testAgency := "test_gap_lines_catalog"
	rtCatalog.Store(testAgency, &rtCatalogOp{
		Lines: []rtRoute{
			{Code: "R1"},
			{Code: ""},
			{Code: "R2"},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(testAgency) })

	mp := &movPoller{}
	mp.snap.Store(&movSnapshot{
		Lines: []int{53, 54, 55},
		Static: &movStatic{
			Lines: map[int]movLine{
				53: {ID: 53, Code: "C-10"},
				54: {ID: 54, Code: ""},
				55: {ID: 55, Code: "e11.1"},
			},
		},
	})
	movLive.Store(mp)

	cases := []struct {
		name     string
		agencyID string
		clearMov bool
		want     []any
	}{
		{name: "empty defaults to Mataro", agencyID: "", want: []any{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8"}},
		{name: "mataro agency", agencyID: mataroAgency.ID, want: []any{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8"}},
		{name: "moventis from movLive snapshot", agencyID: movAgencyID, want: []any{"C-10", "e11.1"}},
		{name: "rtCatalog agency", agencyID: testAgency, want: []any{"R1", "R2"}},
		{name: "unknown agency", agencyID: "unknown_agency_xyz", want: []any{}},
		{name: "moventis with nil movLive", agencyID: movAgencyID, clearMov: true, want: []any{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.clearMov {
				movLive.Store(nil)
				defer movLive.Store(mp)
			}
			got := gapLinesForAgency(tc.agencyID)
			if string(toJSON(got)) != string(toJSON(tc.want)) {
				t.Errorf("gapLinesForAgency(%q) = %s, want %s", tc.agencyID, toJSON(got), toJSON(tc.want))
			}
		})
	}
}

func TestClassifyAmbVehicleAgency(t *testing.T) {
	origMov := movLive.Load()
	t.Cleanup(func() { movLive.Store(origMov) })

	mp := &movPoller{}
	mp.snap.Store(&movSnapshot{
		Lines: []int{53, 55},
		Static: &movStatic{
			Lines: map[int]movLine{
				53: {ID: 53, Code: "C-10"},
				55: {ID: 55, Code: "e11.1"},
			},
		},
	})
	movLive.Store(mp)

	cases := []struct {
		name       string
		rawLine    string
		clearMov   bool
		wantAgency string
		wantCode   string
	}{
		{name: "canonical Moventis C-10 match", rawLine: "c10", wantAgency: movAgencyID, wantCode: "C-10"},
		{name: "canonical Moventis e11.1 match", rawLine: " E11.1 ", wantAgency: movAgencyID, wantCode: "e11.1"},
		{name: "unmatched line falls back to trimmed AMB", rawLine: "  B25  ", wantAgency: ambAgencyID, wantCode: "B25"},
		{name: "nil movLive falls back to trimmed AMB", rawLine: " C-10 ", clearMov: true, wantAgency: ambAgencyID, wantCode: "C-10"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.clearMov {
				movLive.Store(nil)
				defer movLive.Store(mp)
			}
			gotAgency, gotCode := classifyAmbVehicleAgency(tc.rawLine)
			if gotAgency != tc.wantAgency || gotCode != tc.wantCode {
				t.Errorf("classifyAmbVehicleAgency(%q) = (%q, %q), want (%q, %q)",
					tc.rawLine, gotAgency, gotCode, tc.wantAgency, tc.wantCode)
			}
		})
	}
}

func TestBusGapStoreHotspotsDeterministicTieBreakers(t *testing.T) {
	st := newBusGapStore(filepath.Join(t.TempDir(), "tied_hotspots.json"))
	now := float64(time.Date(2026, 11, 25, 18, 0, 0, 0, madrid).UnixMilli())
	tiedTs := now - 3600*1000

	// Seed 85 spatially separated records tied on count=1, vehicles=1, lastTs=tiedTs
	// in descending lat order so hotspotCellLess must reorder before slicing to 80.
	for i := 84; i >= 0; i-- {
		lat := 41.4000 + float64(i)*0.01
		st.recs = append(st.recs, busGapRecord{
			ID:          int64(85 - i),
			AgencyID:    movAgencyID,
			SignalMode:  "gps",
			VehicleID:   "1102",
			LineCode:    "C-10",
			LostTs:      tiedTs,
			GapSec:      180,
			LostLat:     lat,
			LostLon:     2.2000,
			RegainedLat: lat + 0.001,
			RegainedLon: 2.201,
			StopName:    "Stop Tied",
		})
	}

	res1 := st.hotspots(movAgencyID, "gps", "", "", 7, now)
	res2 := st.hotspots(movAgencyID, "gps", "", "", 7, now)
	if string(toJSON(res1)) != string(toJSON(res2)) {
		t.Fatalf("busGapStore.hotspots not byte-identical across repeated runs")
	}

	cells := res1.Arr("cells")
	if len(cells) != busGapMaxCells {
		t.Fatalf("len(cells) = %d, want %d", len(cells), busGapMaxCells)
	}
	for i := 1; i < len(cells); i++ {
		prev := cells[i-1].(*Obj).Num("lat")
		cur := cells[i].(*Obj).Num("lat")
		if cur <= prev {
			t.Fatalf("cells[%d].lat=%v not > cells[%d].lat=%v", i, cur, i-1, prev)
		}
	}

	// Verify full tie-breaker cascade in hotspotCellLess (lat, lon, stopName, firstGapID).
	base := func(lat, lon float64, stop string, gapID float64) *Obj {
		return O("count", 2.0, "vehicles", 2.0, "lastTs", tiedTs, "lat", lat, "lon", lon, "stopName", stop, "gapIds", []any{gapID})
	}
	if !hotspotCellLess(base(41.4, 2.2, "B", 1), base(41.5, 2.1, "A", 9)) {
		t.Error("expected lat ASC tie-breaker")
	}
	if !hotspotCellLess(base(41.4, 2.1, "B", 1), base(41.4, 2.2, "A", 9)) {
		t.Error("expected lon ASC tie-breaker")
	}
	if !hotspotCellLess(base(41.4, 2.2, "Alpha", 1), base(41.4, 2.2, "Beta", 9)) {
		t.Error("expected stopName ASC tie-breaker")
	}
	if !hotspotCellLess(base(41.4, 2.2, "Alpha", 9), base(41.4, 2.2, "Alpha", 1)) {
		t.Error("expected firstGapID DESC tie-breaker")
	}
}
