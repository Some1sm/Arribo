package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNapBusSource(t *testing.T) {
	t.Setenv("ARRIBO_TEST_URBAN", "0")
	t.Setenv("NAP_API_KEY", "secret-key")
	if _, ok := napBusSource("ARRIBO_TEST_URBAN", "test_agency", "https://example.test/1"); ok {
		t.Fatal("expected disabled when envVar != 1")
	}

	t.Setenv("ARRIBO_TEST_URBAN", "1")
	t.Setenv("NAP_API_KEY", "   ")
	if _, ok := napBusSource("ARRIBO_TEST_URBAN", "test_agency", "https://example.test/1"); ok {
		t.Fatal("expected disabled when NAP_API_KEY is whitespace")
	}

	t.Setenv("NAP_API_KEY", "  trimmed-key  ")
	src, ok := napBusSource("ARRIBO_TEST_URBAN", "test_agency", "https://example.test/1")
	if !ok {
		t.Fatal("expected enabled when envVar=1 and NAP_API_KEY is set")
	}
	if src.AgencyID != "test_agency" || src.Mode != "bus" || src.staticURL != "https://example.test/1" {
		t.Errorf("unexpected rtSource metadata: %+v", src)
	}
	if src.staticHeaders["ApiKey"] != "trimmed-key" {
		t.Errorf("expected trimmed ApiKey header, got %q", src.staticHeaders["ApiKey"])
	}
	if !src.noHistory || src.vehicleEvery != time.Minute || src.tripEvery != time.Minute {
		t.Errorf("unexpected rtSource polling/history settings: %+v", src)
	}
}

func TestUrbanBusLineCacheTTLAndEviction(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cache := urbanBusLineCache{ttl: 20 * time.Second, maxSize: 2}

	if _, hit := cache.get("L1\x00both", now); hit {
		t.Fatal("expected cache miss on empty cache")
	}

	in := []any{O("id", "BUS_1")}
	cache.set("L1\x00both", in, now)
	in[0] = O("id", "MUTATED")

	got, hit := cache.get("L1\x00both", now.Add(20*time.Second))
	if !hit || len(got) != 1 || got[0].(*Obj).Str("id") != "BUS_1" {
		t.Fatalf("expected defensive-copy hit at TTL boundary, got hit=%v vals=%v", hit, got)
	}
	got[0] = O("id", "MUTATED_OUT")
	got2, _ := cache.get("L1\x00both", now.Add(5*time.Second))
	if got2[0].(*Obj).Str("id") != "BUS_1" {
		t.Fatalf("mutating returned slice corrupted cache: %v", got2)
	}

	if _, hit := cache.get("L1\x00both", now.Add(21*time.Second)); hit {
		t.Fatal("expected cache miss after TTL expiry")
	}

	// Fill to maxSize=2 with L1 expired and L2 fresh; inserting L3 should evict only expired L1.
	cache.set("L2\x00both", []any{O("id", "BUS_2")}, now.Add(15*time.Second))
	cache.set("L3\x00both", []any{O("id", "BUS_3")}, now.Add(25*time.Second))
	if _, hit := cache.get("L2\x00both", now.Add(25*time.Second)); !hit {
		t.Fatal("expected fresh L2 to survive expired-entry eviction")
	}
	if _, hit := cache.get("L3\x00both", now.Add(25*time.Second)); !hit {
		t.Fatal("expected newly inserted L3 to be present")
	}

	// Now both L2 and L3 are fresh at t+26s (size == maxSize); inserting L4 resets the map.
	cache.set("L4\x00both", []any{O("id", "BUS_4")}, now.Add(26*time.Second))
	if _, hit := cache.get("L2\x00both", now.Add(26*time.Second)); hit {
		t.Fatal("expected L2 evicted when full cache had no expired entries")
	}
	if _, hit := cache.get("L4\x00both", now.Add(26*time.Second)); !hit {
		t.Fatal("expected L4 present after full-cache reset")
	}
}

func TestUrbanBusBackoffWait(t *testing.T) {
	t.Parallel()
	base := 12 * time.Second
	cases := []struct {
		streak int
		want   time.Duration
	}{
		{0, 12 * time.Second},
		{4, 12 * time.Second},
		{5, 24 * time.Second},
		{6, 48 * time.Second},
		{7, 96 * time.Second},
		{8, 96 * time.Second},
		{20, 96 * time.Second},
	}
	for _, tc := range cases {
		if got := urbanBusBackoffWait(base, tc.streak); got != tc.want {
			t.Errorf("urbanBusBackoffWait(%v, %d) = %v, want %v", base, tc.streak, got, tc.want)
		}
	}
}

func TestStartUrbanBusPollerLifecycle(t *testing.T) {
	const testAgency = "test_urban_poller_agency"
	t.Setenv("ARRIBO_TEST_POLLER", "0")
	var live atomic.Pointer[urbanFleetSnap]
	var calls atomic.Int32
	stop := startUrbanBusPoller(urbanBusPollerConfig{
		envVar:       "ARRIBO_TEST_POLLER",
		agencyID:     testAgency,
		logPrefix:    "[TestUrban]",
		startupDelay: 0,
		pollStep:     10 * time.Millisecond,
		pollTimeout:  time.Second,
		lineMaxAge:   time.Minute,
		live:         &live,
		fetchLine: func(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) []any {
			calls.Add(1)
			return nil
		},
	})
	stop()
	if calls.Load() != 0 {
		t.Fatalf("expected 0 polls when disabled, got %d", calls.Load())
	}

	rtCatalog.Store(testAgency, &rtCatalogOp{
		AgencyID: testAgency,
		Lines:    []rtRoute{{Code: "L1"}, {Code: "L2"}},
	})
	defer rtCatalog.Delete(testAgency)

	t.Setenv("ARRIBO_TEST_POLLER", "1")
	polled := make(chan string, 10)
	stop = startUrbanBusPoller(urbanBusPollerConfig{
		envVar:       "ARRIBO_TEST_POLLER",
		agencyID:     testAgency,
		logPrefix:    "[TestUrban]",
		startupDelay: 0,
		pollStep:     5 * time.Millisecond,
		pollTimeout:  time.Second,
		lineMaxAge:   time.Minute,
		live:         &live,
		fetchLine: func(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) []any {
			select {
			case polled <- code:
			default:
			}
			return []any{O("id", "BUS_"+code, "lat", 41.5, "lon", 2.0)}
		},
	})

	seen := map[string]bool{}
	deadline := time.After(2 * time.Second)
	for len(seen) < 2 {
		select {
		case code := <-polled:
			seen[code] = true
		case <-deadline:
			stop()
			t.Fatalf("timed out waiting for round-robin polls, seen=%v", seen)
		}
	}

	// Wait briefly for publish of the second line.
	var snap *urbanFleetSnap
	for i := 0; i < 50; i++ {
		snap = live.Load()
		if snap != nil && len(snap.vehicles) == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if snap == nil || len(snap.vehicles) != 2 {
		stop()
		t.Fatalf("expected 2 published vehicles across L1+L2, got %+v", snap)
	}

	stop()
	if live.Load() != nil {
		t.Fatal("expected live snapshot cleared on stop")
	}
}

func TestUrbanFleetVehiclesStalenessAndBbox(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	var live atomic.Pointer[urbanFleetSnap]

	if got := urbanFleetVehicles(nil, 4*time.Minute, now, nil); got != nil {
		t.Fatalf("expected nil for nil atomic pointer, got %v", got)
	}
	if got := urbanFleetVehicles(&live, 4*time.Minute, now, nil); got != nil {
		t.Fatalf("expected nil for empty atomic pointer, got %v", got)
	}

	live.Store(&urbanFleetSnap{at: now, vehicles: nil})
	if got := urbanFleetVehicles(&live, 4*time.Minute, now, nil); got != nil {
		t.Fatalf("expected nil for empty vehicles slice, got %v", got)
	}

	vIn := O("id", "IN", "lat", 41.98, "lon", 2.82)
	vOut := O("id", "OUT", "lat", 41.15, "lon", 1.10)
	live.Store(&urbanFleetSnap{at: now, vehicles: []*Obj{vIn, vOut}})

	// Stale snapshot beyond maxAge returns nil.
	if got := urbanFleetVehicles(&live, 4*time.Minute, now.Add(4*time.Minute+time.Second), nil); got != nil {
		t.Fatalf("expected nil for stale snapshot, got %v", got)
	}

	// Fresh snapshot with nil box returns all vehicles.
	all := urbanFleetVehicles(&live, 4*time.Minute, now.Add(2*time.Minute), nil)
	if len(all) != 2 {
		t.Fatalf("expected 2 vehicles with nil bbox, got %d", len(all))
	}

	// Bounding box around Girona keeps only vIn.
	box := &trainBox{minLat: 41.90, minLon: 2.75, maxLat: 42.05, maxLon: 2.90}
	filtered := urbanFleetVehicles(&live, 4*time.Minute, now.Add(2*time.Minute), box)
	if len(filtered) != 1 || filtered[0].(*Obj).Str("id") != "IN" {
		t.Fatalf("expected only IN vehicle in bbox, got %v", filtered)
	}
}

func TestFetchUrbanBusLineBusesDirScopingAndCache(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	t.Setenv("ARRIBO_TEST_FETCH", "1")

	op := &rtCatalogOp{
		AgencyID: "test_urban",
		Lines:    []rtRoute{{Code: "L1", Name: "Loop", Color: "#007a5a"}},
		Profiles: map[string]*rtLineProfile{
			"L1": {
				Code: "L1",
				Directions: []rtLineDirection{
					{
						DirectionID: 0,
						Headsign:    "North",
						Stops: []rtLineStop{
							{ID: "S0", Name: "Start", Lat: 41.980, Lon: 2.820},
							{ID: "SHARED", Name: "Center", Lat: 41.985, Lon: 2.825},
							{ID: "S1", Name: "North End", Lat: 41.990, Lon: 2.830},
						},
					},
					{
						DirectionID: 1,
						Headsign:    "South",
						Stops: []rtLineStop{
							{ID: "S2", Name: "South Start", Lat: 41.990, Lon: 2.830},
							{ID: "SHARED", Name: "Center", Lat: 41.985, Lon: 2.825},
							{ID: "S3", Name: "South End", Lat: 41.980, Lon: 2.820},
						},
					},
				},
			},
		},
	}

	estCfg := urbanBusEstimatorConfig{
		agencyID:       "test_urban",
		agencyName:     "Test Urban",
		defaultColor:   "#007a5a",
		idPrefix:       "TEST_BUS_",
		positionSource: "test_stop_predictions",
		attribution:    "Test",
		commercialKmh:  14.0,
		dedupKm:        0.45,
	}

	// Direction-scoped (Girona-style): SHARED stop fetched once per direction (4 total fetches).
	var dirCallsMu sync.Mutex
	dirCalls := 0
	dirCache := urbanBusLineCache{ttl: 20 * time.Second, maxSize: 8}
	dirCfg := urbanBusLineFetchConfig{
		envVar:       "ARRIBO_TEST_FETCH",
		estimator:    estCfg,
		cache:        &dirCache,
		samplePerDir: 6,
		concurrency:  2,
		dirScoped:    true,
		fetchStop: func(ctx context.Context, _ rtRoute, dirID int, stopID string, now time.Time) []int {
			dirCallsMu.Lock()
			dirCalls++
			dirCallsMu.Unlock()
			if stopID == "SHARED" && dirID == 0 {
				return []int{2}
			}
			return nil
		},
	}
	buses := fetchUrbanBusLineBuses(context.Background(), dirCfg, op, "L1", "both", now)
	if dirCalls != 4 {
		t.Fatalf("dirScoped=true expected 4 stop fetches (S1, SHARED dir0, SHARED dir1, S2), got %d", dirCalls)
	}
	if len(buses) != 1 {
		t.Fatalf("expected 1 estimated bus, got %d", len(buses))
	}
	// Second call within TTL hits line cache and makes 0 additional stop fetches.
	buses2 := fetchUrbanBusLineBuses(context.Background(), dirCfg, op, "L1", "both", now.Add(5*time.Second))
	if dirCalls != 4 || len(buses2) != 1 {
		t.Fatalf("expected cache hit with no extra fetches, dirCalls=%d len=%d", dirCalls, len(buses2))
	}

	// Stop-ID-only (Reus-style): SHARED stop fetched once across both directions (3 total fetches).
	var stopCallsMu sync.Mutex
	stopCalls := 0
	stopCache := urbanBusLineCache{ttl: 25 * time.Second, maxSize: 8}
	stopCfg := urbanBusLineFetchConfig{
		envVar:       "ARRIBO_TEST_FETCH",
		estimator:    estCfg,
		cache:        &stopCache,
		samplePerDir: 4,
		concurrency:  2,
		dirScoped:    false,
		fetchStop: func(ctx context.Context, _ rtRoute, _ int, stopID string, now time.Time) []int {
			stopCallsMu.Lock()
			stopCalls++
			stopCallsMu.Unlock()
			if stopID == "SHARED" {
				return []int{3}
			}
			return nil
		},
	}
	_ = fetchUrbanBusLineBuses(context.Background(), stopCfg, op, "L1", "both", now)
	if stopCalls != 3 {
		t.Fatalf("dirScoped=false expected 3 deduplicated stop fetches (S1, SHARED, S2), got %d", stopCalls)
	}
}
