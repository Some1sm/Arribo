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
