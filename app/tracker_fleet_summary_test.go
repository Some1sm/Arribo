package main

import (
	"context"
	"math"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setupMataroBenchWorld(tb testing.TB, fixedNowMs int64) *World {
	tb.Helper()
	ensureTestSchedules(tb)

	origRoot := appRoot
	appRoot = ".."
	tb.Cleanup(func() { appRoot = origRoot })

	// Trigger clockOnce before modifying clock variables.
	_ = nowMs()
	origFaked, origBase, origStart, origRate := clockFaked, clockBase, clockStart, clockRate
	clockFaked = true
	clockBase = fixedNowMs
	clockStart = time.Now()
	clockRate = 0
	tb.Cleanup(func() {
		clockFaked = origFaked
		clockBase = origBase
		clockStart = origStart
		clockRate = origRate
	})

	w := &World{name: "mataro-bench"}
	w.siri = newSiriClient(w)
	w.siri.setRpcBackend(func(_ context.Context, op string, args *Obj) (any, error) { return []any{}, nil })
	w.fr = newFlightRecorder(w)
	w.tracker = newMataroTracker(w)
	if len(w.tracker.linesData) != 8 {
		tb.Fatalf("expected 8 Mataró lines loaded, got %d", len(w.tracker.linesData))
	}

	// Pre-populate fresh SIRI cache with realistic live vehicles across all 8 lines
	// and warm avisos cache so benchmarks measure pure in-memory computation without network I/O.
	nowF := float64(fixedNowMs)
	w.tracker.hasAvisos = true
	w.tracker.avisosCache = []any{}
	w.tracker.avisosCacheTime = nowF
	w.tracker.avisosRpcBackend = func(_ context.Context) (*Obj, error) {
		return O("success", true, "data", []any{}), nil
	}

	for lineIdx, lID := range mataroAgency.LineIDs {
		routes := w.tracker.routes(lID)
		var vehs []any
		for dirIdx, r := range routes {
			coords := w.tracker.routeCoords(r)
			if len(coords) == 0 {
				continue
			}
			pt := coords[len(coords)/3]
			vID := "26" + numToString(float64(68+lineIdx*2+dirIdx))
			vehs = append(vehs, O(
				"vehicleId", vID,
				"lineId", lID,
				"direction", numToString(float64(dirIdx)),
				"lat", pt.Lat,
				"lon", pt.Lon,
				"bearing", 90.0,
				"speedKmh", 22.0,
				"delayMins", 1.0,
				"observedAt", nowF-5000,
				"timestamp", nowF-5000,
			))
		}
		vSlice := vehs
		w.siri.setCache("veh_"+lID, &siriCacheEntry{ts: nowF, data: &vSlice})
	}
	return w
}

// Midday weekday in Europe/Madrid (2026-10-06 12:30:00 CEST) when all 8 Mataró lines have active scheduled trips.
const mataroBenchFixedMs int64 = 1791282600000

func BenchmarkMataroLineDetails_All8Lines_Miss(b *testing.B) {
	w := setupMataroBenchWorld(b, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.tracker.invalidateLineDetailsCache()
		for _, id := range mataroAgency.LineIDs {
			res := w.tracker.getLineDetails(id, "both", nil)
			if res == nil {
				b.Fatalf("nil line details for line %s", id)
			}
		}
	}
}

func BenchmarkMataroLineDetails_All8Lines_Hit(b *testing.B) {
	w := setupMataroBenchWorld(b, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	for _, id := range mataroAgency.LineIDs {
		if res := w.tracker.getLineDetails(id, "both", nil); res == nil {
			b.Fatalf("nil warmup line details for line %s", id)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, id := range mataroAgency.LineIDs {
			res := w.tracker.getLineDetails(id, "both", nil)
			if res == nil {
				b.Fatalf("nil line details for line %s", id)
			}
		}
	}
}

func BenchmarkMataroLineDetails_FleetSummary_All8Lines_Miss(b *testing.B) {
	w := setupMataroBenchWorld(b, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.tracker.invalidateLineDetailsCache()
		for _, id := range mataroAgency.LineIDs {
			sum := w.tracker.getFleetSummary(id, "both", nil)
			if sum == nil {
				b.Fatalf("nil fleet summary for line %s", id)
			}
		}
	}
}

func BenchmarkMataroLineDetails_FleetSummary_All8Lines_Hit(b *testing.B) {
	w := setupMataroBenchWorld(b, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	for _, id := range mataroAgency.LineIDs {
		if sum := w.tracker.getFleetSummary(id, "both", nil); sum == nil {
			b.Fatalf("nil warmup fleet summary for line %s", id)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, id := range mataroAgency.LineIDs {
			sum := w.tracker.getFleetSummary(id, "both", nil)
			if sum == nil {
				b.Fatalf("nil fleet summary for line %s", id)
			}
		}
	}
}

func TestMataroFleetSummaryMatchesLineDetails(t *testing.T) {
	w := setupMataroBenchWorld(t, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	for _, id := range mataroAgency.LineIDs {
		for _, dir := range []string{"both", "0", "1"} {
			w.tracker.invalidateLineDetailsCache()
			sum := w.tracker.getFleetSummary(id, dir, nil)
			if sum == nil {
				t.Fatalf("line %s dir %s: nil fleet summary", id, dir)
			}
			full := w.tracker.getLineDetails(id, dir, nil)
			if full == nil {
				t.Fatalf("line %s dir %s: nil line details", id, dir)
			}

			gotBuses := string(toJSON(sum.activeBuses))
			wantBuses := string(toJSON(full.Get("activeBuses")))
			if gotBuses != wantBuses {
				t.Fatalf("line %s dir %s activeBuses mismatch:\nsummary: %s\nfull:    %s", id, dir, gotBuses, wantBuses)
			}
			gotFS := string(toJSON(sum.fleetStatus))
			wantFS := string(toJSON(full.Get("fleetStatus")))
			if gotFS != wantFS {
				t.Fatalf("line %s dir %s fleetStatus mismatch:\nsummary: %s\nfull:    %s", id, dir, gotFS, wantFS)
			}
		}
	}
}

func TestMataroSummaryCallersSkipFullLineAssembly(t *testing.T) {
	// Freeze clock at midday weekday so all 8 lines are in service.
	_ = nowMs()
	origFaked, origBase, origStart, origRate := clockFaked, clockBase, clockStart, clockRate
	clockFaked = true
	clockBase = mataroBenchFixedMs
	clockStart = time.Now()
	clockRate = 0
	t.Cleanup(func() {
		clockFaked = origFaked
		clockBase = origBase
		clockStart = origStart
		clockRate = origRate
	})

	s := newNetworkVehiclesTestServer(t, func(_ context.Context, op string, args *Obj) (any, error) {
		if op == "getLiveVehicles" {
			lineRef := jsString(args.Get("lineRef"))
			return []any{mockLiveVehicleForLine(lineRef, 0)}, nil
		}
		return []any{}, nil
	})

	var avisosCalls atomic.Int32
	s.w.mu.Lock()
	s.w.tracker.hasAvisos = false
	s.w.tracker.avisosCacheTime = 0
	s.w.tracker.avisosRpcBackend = func(_ context.Context) (*Obj, error) {
		avisosCalls.Add(1)
		return O("success", true, "data", []any{}), nil
	}
	s.w.tracker.invalidateLineDetailsCache()
	s.w.mu.Unlock()

	// 1. hNetworkVehicles must use getFleetSummary and never populate lineDetailsCache or call avisos.
	rec := serveReq(s, http.MethodGet, "/api/network/vehicles", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/network/vehicles status = %d, want 200", rec.Code)
	}
	s.w.mu.Lock()
	if got := s.w.tracker.lineDetailsCache.Len(); got != 0 {
		s.w.mu.Unlock()
		t.Fatalf("hNetworkVehicles populated lineDetailsCache with %d entries, want 0", got)
	}
	if got := s.w.tracker.fleetSummaryCache.Len(); got != len(mataroAgency.LineIDs) {
		s.w.mu.Unlock()
		t.Fatalf("hNetworkVehicles populated fleetSummaryCache with %d entries, want %d", got, len(mataroAgency.LineIDs))
	}
	s.w.mu.Unlock()

	// 2. hDataHealth must use getFleetSummary and never populate lineDetailsCache or call avisos.
	recHealth := serveReq(s, http.MethodGet, "/api/data-health", nil)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("GET /api/data-health status = %d, want 200", recHealth.Code)
	}
	s.w.mu.Lock()
	if got := s.w.tracker.lineDetailsCache.Len(); got != 0 {
		s.w.mu.Unlock()
		t.Fatalf("hDataHealth populated lineDetailsCache with %d entries, want 0", got)
	}
	s.w.mu.Unlock()

	// 3. mcpBuildMataroFleetStatus must use getFleetSummary and never populate lineDetailsCache or call avisos.
	mcpOut := s.mcpBuildMataroFleetStatus()
	if mcpOut == nil {
		t.Fatal("mcpBuildMataroFleetStatus returned nil")
	}
	s.w.mu.Lock()
	if got := s.w.tracker.lineDetailsCache.Len(); got != 0 {
		s.w.mu.Unlock()
		t.Fatalf("mcpBuildMataroFleetStatus populated lineDetailsCache with %d entries, want 0", got)
	}
	s.w.mu.Unlock()

	// 4. IngestionDaemon.pollLine must use getFleetSummary and never populate lineDetailsCache or call avisos.
	wIng := setupMataroBenchWorld(t, mataroBenchFixedMs)
	var ingAvisos atomic.Int32
	wIng.mu.Lock()
	wIng.tracker.hasAvisos = false
	wIng.tracker.avisosCacheTime = 0
	wIng.tracker.avisosRpcBackend = func(_ context.Context) (*Obj, error) {
		ingAvisos.Add(1)
		return O("success", true, "data", []any{}), nil
	}
	wIng.tracker.invalidateLineDetailsCache()
	dbIng := newTestHistoryDB(t)
	d := newIngestionDaemon(wIng, dbIng, nil)
	d.pollLine("1")
	if got := wIng.tracker.lineDetailsCache.Len(); got != 0 {
		wIng.mu.Unlock()
		t.Fatalf("IngestionDaemon.pollLine populated lineDetailsCache with %d entries, want 0", got)
	}
	if got := wIng.tracker.fleetSummaryCache.Len(); got != 1 {
		wIng.mu.Unlock()
		t.Fatalf("IngestionDaemon.pollLine populated fleetSummaryCache with %d entries, want 1", got)
	}
	wIng.mu.Unlock()

	if avisosCalls.Load() != 0 {
		t.Fatalf("summary HTTP/MCP callers triggered %d avisos disruption lookups, want 0", avisosCalls.Load())
	}
	if ingAvisos.Load() != 0 {
		t.Fatalf("IngestionDaemon.pollLine triggered %d avisos disruption lookups, want 0", ingAvisos.Load())
	}
}

func TestMataroLineDetailsCache5SecondWindowAndInvalidation(t *testing.T) {
	// Align base timestamp cleanly to a 5-second boundary.
	baseMs := (mataroBenchFixedMs / 5000) * 5000
	w := setupMataroBenchWorld(t, baseMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	// Populate both caches at t+0s.
	sum0 := w.tracker.getFleetSummary("1", "both", nil)
	full0 := w.tracker.getLineDetails("1", "both", nil)
	if sum0 == nil || full0 == nil {
		t.Fatal("expected non-nil initial summary and line details")
	}
	entry0, _ := w.tracker.lineDetailsCache.Get("1_both")
	sumEntry0, _ := w.tracker.fleetSummaryCache.Get("1_both")

	// At t+2s and t+4s (same 5-second bucket, same fresh SIRI entry), both caches must hit.
	for _, offsetMs := range []int64{2000, 4000} {
		clockBase = baseMs + offsetMs
		sumHit := w.tracker.getFleetSummary("1", "both", nil)
		fullHit := w.tracker.getLineDetails("1", "both", nil)
		if sumHit != sum0 {
			t.Fatalf("t+%dms: expected fleetSummaryCache hit (same pointer)", offsetMs)
		}
		if fullHit.Num("lastSyncTimestamp") != full0.Num("lastSyncTimestamp") {
			t.Fatalf("t+%dms: expected lineDetailsCache hit (same lastSyncTimestamp)", offsetMs)
		}
		entryCur, _ := w.tracker.lineDetailsCache.Get("1_both")
		if entryCur != entry0 {
			t.Fatalf("t+%dms: lineDetailsCache entry was replaced within 5s window", offsetMs)
		}
		sumEntryCur, _ := w.tracker.fleetSummaryCache.Get("1_both")
		if sumEntryCur != sumEntry0 {
			t.Fatalf("t+%dms: fleetSummaryCache entry was replaced within 5s window", offsetMs)
		}
	}

	// At t+5s (next 5-second bucket), both caches must miss and recompute.
	clockBase = baseMs + 5000
	sumNext := w.tracker.getFleetSummary("1", "both", nil)
	fullNext := w.tracker.getLineDetails("1", "both", nil)
	if sumNext == sum0 {
		t.Fatal("t+5000ms: expected fleetSummaryCache miss on next 5s bucket")
	}
	if fullNext.Num("lastSyncTimestamp") == full0.Num("lastSyncTimestamp") {
		t.Fatal("t+5000ms: expected lineDetailsCache miss on next 5s bucket")
	}

	// Changing the underlying SIRI cache entry within the same 5s bucket must miss.
	clockBase = baseMs + 6000
	newVehs := []any{}
	w.siri.setCache("veh_1", &siriCacheEntry{ts: float64(clockBase), data: &newVehs})
	sumAfterSiri := w.tracker.getFleetSummary("1", "both", nil)
	fullAfterSiri := w.tracker.getLineDetails("1", "both", nil)
	if sumAfterSiri == sumNext {
		t.Fatal("expected fleetSummaryCache miss when SIRI source entry changed")
	}
	if fullAfterSiri.Num("lastSyncTimestamp") == fullNext.Num("lastSyncTimestamp") {
		t.Fatal("expected lineDetailsCache miss when SIRI source entry changed")
	}

	// Explicit invalidation must clear both caches and bump generation.
	prevGen := w.tracker.lineCacheGen
	w.tracker.invalidateLineDetailsCache()
	if w.tracker.lineCacheGen != prevGen+1 {
		t.Fatalf("lineCacheGen = %d, want %d", w.tracker.lineCacheGen, prevGen+1)
	}
	if w.tracker.lineDetailsCache.Len() != 0 || w.tracker.fleetSummaryCache.Len() != 0 {
		t.Fatalf("expected both caches cleared after invalidateLineDetailsCache, got line=%d fleet=%d",
			w.tracker.lineDetailsCache.Len(), w.tracker.fleetSummaryCache.Len())
	}
}

func TestMataroLineDetailsCacheHitZeroDeepCloneAndHLineIsolation(t *testing.T) {
	_ = nowMs()
	origFaked, origBase, origStart, origRate := clockFaked, clockBase, clockStart, clockRate
	clockFaked = true
	clockBase = mataroBenchFixedMs
	clockStart = time.Now()
	clockRate = 0
	t.Cleanup(func() {
		clockFaked = origFaked
		clockBase = origBase
		clockStart = origStart
		clockRate = origRate
	})

	s := newNetworkVehiclesTestServer(t, func(_ context.Context, op string, args *Obj) (any, error) {
		if op == "getLiveVehicles" {
			lineRef := jsString(args.Get("lineRef"))
			return []any{mockLiveVehicleForLine(lineRef, 0)}, nil
		}
		return []any{}, nil
	})
	s.w.mu.Lock()
	s.w.tracker.hasAvisos = true
	s.w.tracker.avisosCache = []any{}
	s.w.tracker.avisosCacheTime = float64(mataroBenchFixedMs)

	// Populate cache and fetch two hits.
	first := s.w.tracker.getLineDetails("1", "both", nil)
	second := s.w.tracker.getLineDetails("1", "both", nil)
	if first == nil || second == nil {
		s.w.mu.Unlock()
		t.Fatal("expected non-nil line details")
	}
	if first == second {
		s.w.mu.Unlock()
		t.Fatal("getLineDetails must return a shallow top-level clone, not the same *Obj pointer")
	}

	// Nested static stop/direction objects must share pointers across hits (proving zero deepClone).
	stops1, _ := first.Get("stops").([]any)
	stops2, _ := second.Get("stops").([]any)
	if len(stops1) == 0 || len(stops2) == 0 {
		s.w.mu.Unlock()
		t.Fatal("expected non-empty stops on line 1")
	}
	if stops1[0].(*Obj) != stops2[0].(*Obj) {
		s.w.mu.Unlock()
		t.Fatal("cache hit deep-cloned stops instead of sharing immutable nested stop objects")
	}
	dirs1, _ := first.Get("allDirections").([]any)
	dirs2, _ := second.Get("allDirections").([]any)
	if len(dirs1) == 0 || len(dirs2) == 0 || dirs1[0].(*Obj) != dirs2[0].(*Obj) {
		s.w.mu.Unlock()
		t.Fatal("cache hit deep-cloned allDirections instead of sharing immutable nested objects")
	}

	// Record cached entry's original activeBuses and absence of delayStats.
	cachedRaw, ok := s.w.tracker.lineDetailsCache.Get("1_both")
	if !ok {
		s.w.mu.Unlock()
		t.Fatal("expected 1_both in lineDetailsCache")
	}
	cachedObj := cachedRaw.(*lineDetailsEntry).result.(*Obj)
	origCachedBusesJSON := string(toJSON(cachedObj.Get("activeBuses")))
	if !cachedObj.IsUndef("delayStats") {
		s.w.mu.Unlock()
		t.Fatal("cached lineDetails entry should not initially have delayStats")
	}
	s.w.mu.Unlock()

	// Call Server.hLine which replaces top-level activeBuses (via mapStandardize) and sets delayStats.
	rec := serveReq(s, http.MethodGet, "/api/line/1?direction=both", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/line/1?direction=both status = %d, want 200", rec.Code)
	}

	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	if !cachedObj.IsUndef("delayStats") {
		t.Fatal("hLine mutation to delayStats leaked into cached lineDetailsCache entry")
	}
	if got := string(toJSON(cachedObj.Get("activeBuses"))); got != origCachedBusesJSON {
		t.Fatal("hLine mutation to activeBuses leaked into cached lineDetailsCache entry")
	}
}

func TestSynthesizeMissingScheduledBusesReusesCachedPolyTable(t *testing.T) {
	w := setupMataroBenchWorld(t, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	routes := w.tracker.routes("1")
	if len(routes) == 0 {
		t.Fatal("expected routes for line 1")
	}
	r0 := routes[0]
	rawBefore, tblBefore := w.tracker.routePolyTable(r0)
	if len(rawBefore) < 2 || len(tblBefore.Cum) != len(rawBefore) || !(tblBefore.Total > 0) {
		t.Fatalf("invalid PolyTable for line 1 dir 0: len=%d total=%v", len(rawBefore), tblBefore.Total)
	}

	// Run fleet summary twice on misses; routeCoords and polyTableCache must reuse the exact same backing slices.
	for range 2 {
		w.tracker.invalidateLineDetailsCache()
		if sum := w.tracker.getFleetSummary("1", "both", nil); sum == nil {
			t.Fatal("nil fleet summary")
		}
	}
	rawAfter, tblAfter := w.tracker.routePolyTable(r0)
	if &rawBefore[0] != &rawAfter[0] {
		t.Fatal("coordsCache entry was rebuilt instead of reused")
	}
	if &tblBefore.Cum[0] != &tblAfter.Cum[0] {
		t.Fatal("polyTableCache entry was rebuilt instead of reused")
	}
}

func TestGetLineDetailsAndFleetSummaryBypassBehavior(t *testing.T) {
	w := setupMataroBenchWorld(t, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	w.tracker.invalidateLineDetailsCache()

	// Non-empty opts must bypass both caches.
	if res := w.tracker.getLineDetails("1", "both", O("skipSiri", true)); res == nil {
		t.Fatal("expected non-nil line details with skipSiri opt")
	}
	if sum := w.tracker.getFleetSummary("1", "both", O("skipSiri", true)); sum == nil {
		t.Fatal("expected non-nil fleet summary with skipSiri opt")
	}
	// Non-plain direction ([]any) must bypass both caches.
	if res := w.tracker.getLineDetails("1", []any{"0"}, nil); res == nil {
		t.Fatal("expected non-nil line details with non-plain direction")
	}
	if sum := w.tracker.getFleetSummary("1", []any{"0"}, nil); sum == nil {
		t.Fatal("expected non-nil fleet summary with non-plain direction")
	}
	// Unknown Mataró line ID must bypass both caches.
	if res := w.tracker.getLineDetails("99", "both", nil); res == nil {
		t.Fatal("expected non-nil line details for unknown line")
	}
	if sum := w.tracker.getFleetSummary("99", "both", nil); sum == nil {
		t.Fatal("expected non-nil fleet summary for unknown line")
	}

	if w.tracker.lineDetailsCache.Len() != 0 {
		t.Fatalf("bypass calls populated lineDetailsCache with %d entries, want 0", w.tracker.lineDetailsCache.Len())
	}
	if w.tracker.fleetSummaryCache.Len() != 0 {
		t.Fatalf("bypass calls populated fleetSummaryCache with %d entries, want 0", w.tracker.fleetSummaryCache.Len())
	}
}

func TestResolveLineSetupAndFallbacks(t *testing.T) {
	w := setupMataroBenchWorld(t, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	// Invalid date must fail resolveLineSetup and cause computeFleetSummary / assembleLineDetails to return nil.
	badOpts := O("targetDate", "not-a-valid-date")
	if _, ok := w.tracker.resolveLineSetup("1", "both", badOpts); ok {
		t.Fatal("expected resolveLineSetup to return ok=false for invalid date")
	}
	if sum := w.tracker.computeFleetSummary(context.Background(), "1", "both", badOpts); sum != nil {
		t.Fatal("expected computeFleetSummary to return nil for invalid date")
	}
	validSum := w.tracker.computeFleetSummary(context.Background(), "1", "both", nil)
	if validSum == nil {
		t.Fatal("expected non-nil fleet summary for valid date")
	}
	if full := w.tracker.assembleLineDetails(context.Background(), "1", "both", badOpts, validSum); full != nil {
		t.Fatal("expected assembleLineDetails to return nil for invalid date")
	}
	// Options passed in direction slot must also be parsed by directionAsOptions.
	if _, ok := w.tracker.resolveLineSetup("1", badOpts, nil); ok {
		t.Fatal("expected resolveLineSetup to reject invalid date passed via direction slot")
	}

	// Empty lineID falls back to "1".
	setupDefault, ok := w.tracker.resolveLineSetup("", "0", nil)
	if !ok {
		t.Fatal("expected resolveLineSetup to succeed for empty lineID")
	}
	if setupDefault.lID != "1" {
		t.Fatalf("empty lineID resolved to %q, want \"1\"", setupDefault.lID)
	}

	// Unknown direction falls back to staticTemplate("1_0") and routes[0].
	setupDirFallback, ok := w.tracker.resolveLineSetup("1", "99", nil)
	if !ok {
		t.Fatal("expected resolveLineSetup to succeed for out-of-range direction")
	}
	if setupDirFallback.staticTemplate != w.tracker.staticTemplate("1_0") {
		t.Fatal("expected missing direction template to fall back to 1_0")
	}
	if routes := w.tracker.routes("1"); len(routes) > 0 && setupDirFallback.selected != routes[0] {
		t.Fatal("expected out-of-range dirIdx to fall back to routes[0]")
	}

	// Missing template & routes (unknown line) falls back to empty selected route and empty allDirections.
	setupMissing, ok := w.tracker.resolveLineSetup("99", "0", nil)
	if !ok {
		t.Fatal("expected resolveLineSetup to succeed for unknown line")
	}
	if setupMissing.staticTemplate != nil {
		t.Fatal("expected nil staticTemplate for unknown line")
	}
	if setupMissing.allDirections == nil || len(setupMissing.allDirections) != 0 {
		t.Fatalf("expected empty non-nil allDirections for unknown line, got %#v", setupMissing.allDirections)
	}
	if setupMissing.selected == nil {
		t.Fatal("expected non-nil empty fallback selected route")
	}
	if coords, ok := setupMissing.selected.Get("coords").([]any); !ok || len(coords) != 0 {
		t.Fatalf("expected empty coords slice on fallback selected route, got %#v", setupMissing.selected.Get("coords"))
	}
	if stops, ok := setupMissing.selected.Get("stops").([]any); !ok || len(stops) != 0 {
		t.Fatalf("expected empty stops slice on fallback selected route, got %#v", setupMissing.selected.Get("stops"))
	}
	missingSum := w.tracker.computeFleetSummary(context.Background(), "99", "0", nil)
	if missingSum == nil {
		t.Fatal("expected non-nil fleet summary for unknown line")
	}
	missingFull := w.tracker.assembleLineDetails(context.Background(), "99", "0", nil, missingSum)
	if missingFull == nil {
		t.Fatal("expected non-nil line details for unknown line")
	}
	if poly, ok := missingFull.Get("polyline").([]any); !ok || len(poly) != 0 {
		t.Fatalf("expected empty polyline fallback for unknown line, got %#v", missingFull.Get("polyline"))
	}
}

func TestResolveRoutePolyGuards(t *testing.T) {
	w := setupMataroBenchWorld(t, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	routes := w.tracker.routes("1")
	if len(routes) < 2 {
		t.Fatalf("expected at least 2 routes for line 1, got %d", len(routes))
	}

	// Valid direction route.
	raw1, tbl1, ok := w.tracker.resolveRoutePoly(routes, 1)
	if !ok || len(raw1) < 2 || !(tbl1.Total > 0) {
		t.Fatalf("expected valid polyline for dir 1, got ok=%v len=%d total=%v", ok, len(raw1), tbl1.Total)
	}

	// Out-of-range and negative dirIdx fall back to routes[0].
	raw0, tbl0, ok := w.tracker.resolveRoutePoly(routes, 0)
	if !ok {
		t.Fatal("expected valid polyline for dir 0")
	}
	for _, dirIdx := range []int{99, -1} {
		rawFB, tblFB, ok := w.tracker.resolveRoutePoly(routes, dirIdx)
		if !ok || len(rawFB) != len(raw0) || tblFB.Total != tbl0.Total {
			t.Fatalf("dirIdx=%d: expected fallback to routes[0] (len=%d total=%v), got ok=%v len=%d total=%v",
				dirIdx, len(raw0), tbl0.Total, ok, len(rawFB), tblFB.Total)
		}
	}

	// Nil entry at dirIdx falls back to routes[0].
	withNilDir := []*Obj{routes[0], nil}
	if rawFB, tblFB, ok := w.tracker.resolveRoutePoly(withNilDir, 1); !ok || len(rawFB) != len(raw0) || tblFB.Total != tbl0.Total {
		t.Fatalf("nil dir entry: expected fallback to routes[0], got ok=%v len=%d total=%v", ok, len(rawFB), tblFB.Total)
	}

	// Empty routes and all-nil routes return false.
	if _, _, ok := w.tracker.resolveRoutePoly(nil, 0); ok {
		t.Fatal("expected ok=false for nil routes")
	}
	if _, _, ok := w.tracker.resolveRoutePoly([]*Obj{nil}, 0); ok {
		t.Fatal("expected ok=false for all-nil routes")
	}

	// Route with fewer than 2 coordinates returns false.
	onePt := O("id", "one-pt", "coords", []any{[]any{41.54, 2.44}})
	if _, _, ok := w.tracker.resolveRoutePoly([]*Obj{onePt}, 0); ok {
		t.Fatal("expected ok=false for route with < 2 coords")
	}

	// Route with zero total length returns false.
	zeroLen := O("id", "zero-len", "coords", []any{[]any{41.54, 2.44}, []any{41.54, 2.44}})
	if _, _, ok := w.tracker.resolveRoutePoly([]*Obj{zeroLen}, 0); ok {
		t.Fatal("expected ok=false for zero-length polyline")
	}
}

func TestMataroFlightRecorderVehiclesFiltering(t *testing.T) {
	w := setupMataroBenchWorld(t, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	routes := w.tracker.routes("1")
	coords := w.tracker.routeCoords(routes[0])
	pt := coords[len(coords)/4]
	obsTs := float64(mataroBenchFixedMs - 5000)

	byAgency := O(
		"vehicleId", "2670",
		"lineId", "other",
		"agency", "Mataró Bus (Avanza)",
		"direction", "0",
		"lat", pt.Lat,
		"lon", pt.Lon,
		"speedKmh", 20.0,
		"observedAt", obsTs,
		"timestamp", obsTs,
	)
	byLineID := O(
		"vehicleId", "2671",
		"lineId", "1",
		"agency", "Other Operator",
		"direction", "0",
		"lat", pt.Lat,
		"lon", pt.Lon,
		"speedKmh", 20.0,
		"observedAt", obsTs,
		"timestamp", obsTs,
	)
	unrelated := O(
		"vehicleId", "9999",
		"lineId", "H10",
		"agency", "TMB",
		"direction", "0",
		"lat", pt.Lat,
		"lon", pt.Lon,
		"speedKmh", 20.0,
		"observedAt", obsTs,
		"timestamp", obsTs,
	)

	idxMap := newJSMap()
	for _, v := range []*Obj{byAgency, byLineID, unrelated} {
		id := jsString(v.Get("vehicleId"))
		w.fr.vehicles.Set(id, v)
		idxMap.Set(id, true)
	}
	w.fr.lineIndex.Set("L1", idxMap)

	got := w.tracker.mataroFlightRecorderVehicles("1")
	if len(got) != 2 {
		t.Fatalf("mataroFlightRecorderVehicles(\"1\") returned %d vehicles, want 2", len(got))
	}
	gotIDs := map[string]bool{}
	for _, x := range got {
		gotIDs[jsString(asObj(x).Get("vehicleId"))] = true
	}
	if !gotIDs["2670"] || !gotIDs["2671"] || gotIDs["9999"] {
		t.Fatalf("unexpected filtered vehicle IDs: %v", gotIDs)
	}

	// Verify computeFleetSummary uses the FlightRecorder fallback when SIRI is skipped.
	sum := w.tracker.computeFleetSummary(context.Background(), "1", "both", O("skipSiri", true))
	if sum == nil {
		t.Fatal("expected non-nil fleet summary with FlightRecorder fallback")
	}
	found2670, found2671, found9999 := false, false, false
	for _, x := range sum.activeBuses {
		switch jsString(asObj(x).Get("vehicleId")) {
		case "2670":
			found2670 = true
		case "2671":
			found2671 = true
		case "9999":
			found9999 = true
		}
	}
	if !found2670 || !found2671 || found9999 {
		t.Fatalf("computeFleetSummary FlightRecorder fallback mismatch: 2670=%v 2671=%v 9999=%v",
			found2670, found2671, found9999)
	}
}

func TestRecordVehicleStateFilteringAndFields(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	nowF := float64(baseMs)
	w, _, _ := newSyntheticLine1World(t, baseMs, []string{"12:10"}, []string{}, 40*60, 40*60, 0.01)
	tr := w.tracker

	// Filtered-out inputs must never populate vehicleHistory.
	ignored := []*Obj{
		nil,
		O("lineId", "1"), // missing vehicleId
		O("vehicleId", "EST_1_0_1210", "lineId", "1"), // EST_ prefix
		O("vehicleId", "2601", "lineId", "1", "isGhostVehicle", true),
		O("vehicleId", "2602", "lineId", "1", "isTheoretical", true),
		O("vehicleId", "2603", "lineId", ""), // empty normalized lineId
	}
	for _, v := range ignored {
		tr.recordVehicleState(v)
	}
	if tr.vehicleHistory.Len() != 0 {
		t.Fatalf("expected 0 history entries for filtered vehicles, got %d", tr.vehicleHistory.Len())
	}

	// Valid vehicle with explicit hasSpeed/hasDelay and direct observedAt.
	tr.recordVehicleState(O(
		"vehicleId", "2670",
		"lineCode", "L1",
		"lat", 41.5400, "lon", 2.4500,
		"speedKmh", 28.0, "hasSpeed", false,
		"delayMins", 3.0, "hasDelay", false,
		"observedAt", nowF-4000,
	))
	h1v, ok := tr.vehicleHistory.Get("2670")
	if !ok {
		t.Fatal("expected 2670 in vehicleHistory")
	}
	h1 := h1v.(*Obj)
	if h1.Str("lineId") != "1" || h1.Str("direction") != "0" {
		t.Fatalf("2670 lineId=%q dir=%q, want 1/0", h1.Str("lineId"), h1.Str("direction"))
	}
	if h1.Num("speedKmh") != 28.0 || truthy(h1.Get("hasSpeed")) {
		t.Fatalf("2670 speedKmh=%v hasSpeed=%v, want 28/false", h1.Get("speedKmh"), h1.Get("hasSpeed"))
	}
	if h1.Num("delayMins") != 3.0 || truthy(h1.Get("hasDelay")) {
		t.Fatalf("2670 delayMins=%v hasDelay=%v, want 3/false", h1.Get("delayMins"), h1.Get("hasDelay"))
	}
	if h1.Num("observedAt") != nowF-4000 {
		t.Fatalf("2670 observedAt=%v, want %v", h1.Get("observedAt"), nowF-4000)
	}

	// Valid vehicle falling back to freshness.observedAt when top-level observedAt is absent.
	tr.recordVehicleState(O(
		"vehicleId", "2671",
		"lineId", "1", "direction", "1",
		"latitude", 41.5500, "longitude", 2.4600,
		"freshness", O("observedAt", nowF-7000),
	))
	h2v, ok := tr.vehicleHistory.Get("2671")
	if !ok {
		t.Fatal("expected 2671 in vehicleHistory")
	}
	h2 := h2v.(*Obj)
	if h2.Num("observedAt") != nowF-7000 {
		t.Fatalf("2671 observedAt=%v, want freshness fallback %v", h2.Get("observedAt"), nowF-7000)
	}
}

func TestSyncFleetVehiclesFilteringAndInvalidation(t *testing.T) {
	w := setupMataroBenchWorld(t, mataroBenchFixedMs)
	w.mu.Lock()
	defer w.mu.Unlock()

	tr := w.tracker
	// Warm caches so we can verify syncFleetVehicles invalidates them.
	_ = tr.getFleetSummary("1", "both", nil)
	_ = tr.getLineDetails("1", "both", nil)
	genBefore := tr.lineCacheGen
	if tr.fleetSummaryCache.Len() == 0 || tr.lineDetailsCache.Len() == 0 {
		t.Fatal("expected warmed caches before syncFleetVehicles")
	}

	// Non-slice input is a no-op and must not invalidate caches.
	tr.syncFleetVehicles("not-a-slice")
	if tr.lineCacheGen != genBefore {
		t.Fatalf("non-slice syncFleetVehicles changed lineCacheGen from %d to %d", genBefore, tr.lineCacheGen)
	}

	batch := []any{
		nil,
		O("lineCode", "L1", "agency", "Mataró Bus"),                                                // missing vehicleId
		O("vehicleId", "EST_1_0_1210", "lineCode", "L1", "agency", "Mataró Bus"),                   // synthetic EST_
		O("vehicleId", "2610", "lineCode", "L1", "agency", "Mataró Bus", "isGhostVehicle", true),   // ghost
		O("vehicleId", "2611", "lineCode", "L1", "agency", "Mataró Bus", "isTheoretical", true),    // theoretical
		O("vehicleId", "2612", "lineCode", "L1", "agency", "Mataró Bus", "isSpecialService", true), // special service
		O("vehicleId", "9901", "lineCode", "H10", "agency", "TMB", "lat", 41.4, "lon", 2.1),        // non-Mataró
		O("vehicleId", "2688", "lineId", "1", "agency", "Mataró Bus", "lat", 41.54, "lon", 2.45),   // accepted via agency
		O("vehicleId", "2689", "lineCode", "L2", "agency", "Other", "lat", 41.54, "lon", 2.46),     // accepted via L-prefix
	}
	tr.vehicleHistory.Clear()
	tr.syncFleetVehicles(batch)

	if tr.vehicleHistory.Len() != 2 {
		t.Fatalf("vehicleHistory len = %d, want 2 (2688, 2689)", tr.vehicleHistory.Len())
	}
	for _, wantID := range []string{"2688", "2689"} {
		hv, ok := tr.vehicleHistory.Get(wantID)
		if !ok {
			t.Fatalf("expected %s in vehicleHistory", wantID)
		}
		if hv.(*Obj).Num("lastSeen") != float64(mataroBenchFixedMs) {
			t.Fatalf("%s lastSeen = %v, want %v", wantID, hv.(*Obj).Get("lastSeen"), mataroBenchFixedMs)
		}
	}
	if tr.lineCacheGen != genBefore+1 {
		t.Fatalf("lineCacheGen = %d, want %d", tr.lineCacheGen, genBefore+1)
	}
	if tr.fleetSummaryCache.Len() != 0 || tr.lineDetailsCache.Len() != 0 {
		t.Fatalf("expected caches cleared after syncFleetVehicles, got fleet=%d details=%d",
			tr.fleetSummaryCache.Len(), tr.lineDetailsCache.Len())
	}
}

func TestStitchAnonymousVehiclesEdgeCases(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	nowF := float64(baseMs)
	w, routes, _ := newSyntheticLine1World(t, baseMs, []string{"12:10"}, []string{"12:10"}, 40*60, 40*60, 0.01)
	tr := w.tracker

	// 1. Empty slice and no-anonymous slice return unchanged.
	if got := tr.stitchAnonymousVehicles([]any{}, "1", routes, nowF); len(got) != 0 {
		t.Fatalf("expected empty slice, got %d", len(got))
	}
	knownOnly := []any{makeSyntheticVehicle("2670", "1", "0", 41.5400, 2.4500, 20, 0, nowF, nowF)}
	if got := tr.stitchAnonymousVehicles(knownOnly, "1", routes, nowF); len(got) != 1 || got[0].(*Obj).Str("vehicleId") != "2670" {
		t.Fatalf("expected known-only slice unchanged, got %s", toJSON(got))
	}

	// 2. Populate history with entries that must be skipped (blank, anonymous, EST_, ghost,
	//    activeKnown, invalid coords) plus one valid candidate (2678).
	tr.vehicleHistory.Set(" ", O("vehicleId", " ", "lineId", "1", "lastSeen", nowF-10000))
	tr.vehicleHistory.Set("Bus", O("vehicleId", "Bus", "lineId", "1", "lat", 41.5400, "lon", 2.4600, "lastSeen", nowF-10000))
	tr.vehicleHistory.Set("bus", O("vehicleId", "bus", "lineId", "1", "lat", 41.5400, "lon", 2.4600, "lastSeen", nowF-10000))
	tr.vehicleHistory.Set("EST_1_0_1210", O("vehicleId", "EST_1_0_1210", "lineId", "1", "lat", 41.5400, "lon", 2.4600, "lastSeen", nowF-10000))
	tr.vehicleHistory.Set("2670", O("vehicleId", "2670", "lineId", "1", "lat", 41.5400, "lon", 2.4600, "lastSeen", nowF-10000)) // activeKnown
	tr.vehicleHistory.Set("2677", O("vehicleId", "2677", "lineId", "1", "lat", math.NaN(), "lon", math.NaN(), "lastSeen", nowF-10000))
	tr.vehicleHistory.Set("2678", O(
		"vehicleId", "2678", "lineId", "1", "direction", "0",
		"lat", 41.5400, "lon", 2.4600, "bearing", 90.0, "speedKmh", 22.0, "delayMins", 1.0,
		"lineName", "Línia 1 Test", "directionName", "Anada", "origin", "Origin 0", "destination", "Terminal 0",
		"lastSeen", nowF-15000,
	))

	anonValid := O("vehicleId", "Bus", "lineId", "1", "lat", 41.5400, "lon", 2.4610, "bearing", 90.0)
	anonNoCoords := O("vehicleId", "Bus", "lineId", "1", "lat", math.NaN(), "lon", math.NaN())
	live := []any{knownOnly[0], anonNoCoords, anonValid}

	out := tr.stitchAnonymousVehicles(live, "1", routes, nowF)
	if len(out) != 3 {
		t.Fatalf("expected 3 items returned, got %d", len(out))
	}
	if anonValid.Str("vehicleId") != "2678" || !truthy(anonValid.Get("stitchedFromHistory")) {
		t.Fatalf("expected anonValid stitched to 2678, got %s", toJSON(anonValid))
	}
	if anonValid.Str("lineName") != "Línia 1 Test" || anonValid.Str("destination") != "Terminal 0" {
		t.Fatalf("expected inherited metadata on stitched bus, got %s", toJSON(anonValid))
	}
	if anonNoCoords.Str("vehicleId") != "Bus" {
		t.Fatalf("expected anonNoCoords to remain unstitched, got %q", anonNoCoords.Str("vehicleId"))
	}
	if tr.vehicleHistory.Has("Bus") || tr.vehicleHistory.Has("bus") {
		t.Fatal("expected anonymous Bus/bus keys deleted from vehicleHistory after stitching")
	}
}

func TestGetFleetSummaryAndLineDetailsCoalescingAndEviction(t *testing.T) {
	// 1. Default line/direction, directionAsOptions bypasses, and lazy nil cache/inflight init.
	t.Run("defaults bypasses and lazy cache init", func(t *testing.T) {
		w := setupMataroBenchWorld(t, mataroBenchFixedMs)
		w.mu.Lock()
		defer w.mu.Unlock()

		tr := w.tracker
		tr.fleetSummaryCache = nil
		tr.fleetSummaryInflight = nil
		tr.lineDetailsCache = nil
		tr.lineDetailsInflight = nil

		// Undefined direction -> "0", empty lineID -> "1", lazy init populates both caches and inflight maps.
		sum := tr.getFleetSummary("", Undefined, nil)
		if sum == nil || tr.fleetSummaryCache == nil || tr.fleetSummaryInflight == nil || !tr.fleetSummaryCache.Has("1_0") {
			t.Fatalf("expected lazy init and cache key 1_0, got sum=%v", sum)
		}
		det := tr.getLineDetails("", Undefined, nil)
		if det == nil || tr.lineDetailsCache == nil || tr.lineDetailsInflight == nil || !tr.lineDetailsCache.Has("1_0") {
			t.Fatalf("expected lazy init and getLineDetails default key 1_0, got det=%v", det)
		}
		det.Set("activeBuses", []any{"mutated"})
		det2 := tr.getLineDetails("", Undefined, nil)
		if det2 == nil || det2 == det {
			t.Fatal("expected getLineDetails to return a distinct shallow clone")
		}
		if buses, ok := det2.Get("activeBuses").([]any); ok && len(buses) == 1 && buses[0] == "mutated" {
			t.Fatal("mutating returned getLineDetails object poisoned cached entry")
		}

		// Non-plain []any direction bypasses cache via directionAsOptions.
		tr.invalidateLineDetailsCache()
		sumBypass := tr.getFleetSummary("1", []any{"0"}, nil)
		detBypass := tr.getLineDetails("1", []any{"0"}, nil)
		if sumBypass == nil || detBypass == nil {
			t.Fatal("expected non-nil results on directionAsOptions bypass")
		}
		if tr.fleetSummaryCache.Len() != 0 || tr.lineDetailsCache.Len() != 0 {
			t.Fatalf("expected []any bypass not to populate caches, got fleet=%d details=%d",
				tr.fleetSummaryCache.Len(), tr.lineDetailsCache.Len())
		}
	})

	// 2. Concurrent inflight coalescing via channel-synchronized w.siri.soap stub.
	t.Run("concurrent inflight coalescing", func(t *testing.T) {
		recISO := isoString(mataroBenchFixedMs - 5000)
		runCoalesce := func(t *testing.T, mode string) {
			t.Helper()
			var soapCalls atomic.Int32
			started := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once

			w := newBenchWorldWithSoap(t, mataroBenchFixedMs, true, func(action, body string) (int, string, error) {
				if action == "GetVehicleMonitoring" {
					soapCalls.Add(1)
					once.Do(func() { close(started) })
					<-release
					return 200, makeVehicleMonitoringXML(
						makeVehicleActivityXML("1", "Anada", "2670", 41.5400, 2.4500, recISO, "PT1M"),
					), nil
				}
				return 200, makeStopMonitoringXML(), nil
			})

			var res1, res2 any
			var wg sync.WaitGroup
			wg.Add(2)

			go func() {
				defer wg.Done()
				w.mu.Lock()
				if mode == "summary" {
					res1 = w.tracker.getFleetSummary("1", "both", nil)
				} else {
					res1 = w.tracker.getLineDetails("1", "both", nil)
				}
				w.mu.Unlock()
			}()

			// Wait until goroutine 1 is blocked inside SOAP (w.mu is released).
			<-started

			g2Locked := make(chan struct{})
			go func() {
				defer wg.Done()
				w.mu.Lock()
				close(g2Locked)
				if mode == "summary" {
					res2 = w.tracker.getFleetSummary("1", "both", nil)
				} else {
					res2 = w.tracker.getLineDetails("1", "both", nil)
				}
				w.mu.Unlock()
			}()

			// Wait until goroutine 2 acquires w.mu, then acquire/release w.mu to prove
			// goroutine 2 has entered t.w.await(<-p.done) before unblocking SOAP.
			<-g2Locked
			w.mu.Lock()
			w.mu.Unlock()
			close(release)
			wg.Wait()

			if got := soapCalls.Load(); got != 1 {
				t.Fatalf("%s: expected 1 coalesced SOAP call, got %d", mode, got)
			}
			if res1 == nil || res2 == nil {
				t.Fatalf("%s: expected non-nil coalesced results, got res1=%v res2=%v", mode, res1, res2)
			}
		}

		runCoalesce(t, "summary")
		runCoalesce(t, "details")
	})

	// 3. 24-entry cache eviction for both fleetSummaryCache and lineDetailsCache.
	t.Run("24-entry cache eviction", func(t *testing.T) {
		w := setupMataroBenchWorld(t, mataroBenchFixedMs)
		w.mu.Lock()
		defer w.mu.Unlock()

		tr := w.tracker
		tr.invalidateLineDetailsCache()
		// Pre-seed one sentinel oldest entry, then populate all 24 real keys (8 lines x 3 dirs).
		tr.fleetSummaryCache.Set("oldest_sentinel", &lineDetailsEntry{})
		tr.lineDetailsCache.Set("oldest_sentinel", &lineDetailsEntry{})

		for _, lID := range mataroAgency.LineIDs {
			for _, dir := range []string{"both", "0", "1"} {
				if sum := tr.getFleetSummary(lID, dir, nil); sum == nil {
					t.Fatalf("nil summary for %s/%s", lID, dir)
				}
				if det := tr.getLineDetails(lID, dir, nil); det == nil {
					t.Fatalf("nil details for %s/%s", lID, dir)
				}
			}
		}

		if tr.fleetSummaryCache.Len() != 24 {
			t.Fatalf("fleetSummaryCache len = %d, want 24", tr.fleetSummaryCache.Len())
		}
		if tr.lineDetailsCache.Len() != 24 {
			t.Fatalf("lineDetailsCache len = %d, want 24", tr.lineDetailsCache.Len())
		}
		if tr.fleetSummaryCache.Has("oldest_sentinel") || tr.lineDetailsCache.Has("oldest_sentinel") {
			t.Fatal("expected oldest_sentinel to be evicted at 24-entry cap")
		}
	})
}

func TestFetchStopArrivals(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	expISO := isoString(baseMs + 5*60*1000)

	w, _, _ := newSyntheticLine1World(t, baseMs, []string{"12:40"}, []string{}, 20*60, 20*60, 0.01)
	w.siri.soap = func(action, body string) (int, string, error) {
		if action == "GetStopMonitoring" {
			return 200, makeStopMonitoringXML(
				makeStopVisitXML("1", "L1", "Anada", "A End", "2675", expISO, expISO),
			), nil
		}
		return 200, makeVehicleMonitoringXML(), nil
	}

	w.mu.Lock()
	arrivals := w.tracker.fetchStopArrivals("A2", "1", "0")
	w.mu.Unlock()

	if len(arrivals) == 0 {
		t.Fatal("expected non-empty arrivals from fetchStopArrivals")
	}
	found2675 := false
	for _, raw := range arrivals {
		if raw.(*Obj).Str("vehicleId") == "2675" {
			found2675 = true
			break
		}
	}
	if !found2675 {
		t.Fatalf("expected vehicle 2675 in fetchStopArrivals output, got %s", toJSON(arrivals))
	}
}
