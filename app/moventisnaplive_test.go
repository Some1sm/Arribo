package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseMovNapStopTimes(t *testing.T) {
	body := []byte(`[
		{"idLinea": 73, "trayectos": {"GIRONA - PALAFRUGELL": [{"minutos": "12 min 30 s", "real": "S"}]}},
		{"idLinea": 431, "trayectos": {"LLORET - BLANES RENFE": [{"minutos": "20 min 39 s", "real": "S"}, {"minutos": "45 min 00 s", "real": "N"}]}}
	]`)
	arr, err := parseMovNapStopTimes(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(arr) != 3 {
		t.Fatalf("expected 3 arrivals, got %d", len(arr))
	}
	if arr[0].MovLineID != 73 || !arr[0].RealTime || arr[0].EtaSec != 750 {
		t.Fatalf("unexpected first arrival: %+v", arr[0])
	}
	if arr[1].MovLineID != 431 || !arr[1].RealTime || arr[1].EtaSec != 1239 {
		t.Fatalf("unexpected second arrival: %+v", arr[1])
	}
	if arr[2].MovLineID != 431 || arr[2].RealTime {
		t.Fatalf("unexpected third arrival: %+v", arr[2])
	}

	throttled := []byte(`[{"idLinea": "A", "trayectos": {"A": [{"minutos": "A", "real": "A"}]}}]`)
	if _, err := parseMovNapStopTimes(throttled); err != errMovThrottled {
		t.Fatalf("expected errMovThrottled, got %v", err)
	}
}

func TestMovNapPickHubsAndEstimate(t *testing.T) {
	op := &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{RouteIDs: []string{"73"}, Code: "1", Name: "Aeroport BCN - Costa Brava Centre", Color: "#FF6B00", TextColor: "#FFFFFF"},
			{RouteIDs: []string{"342"}, Code: "44", Name: "E3 Girona - Palamós", Color: "#7CBA07", TextColor: "#FFFFFF"},
		},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Palafrugell",
					Stops: []rtLineStop{
						{ID: "10001", Name: "Girona Estació", Lat: 41.979, Lon: 2.817},
						{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129},
						{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
					},
				}},
			},
			"44": {
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Palafrugell",
					Stops: []rtLineStop{
						{ID: "10001", Name: "Girona Estació", Lat: 41.979, Lon: 2.817},
						{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129},
						{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
					},
				}},
			},
		},
	}

	byID, byCode := movNapLineMaps(op)
	if byID[73] != "1" || byCode["44"] != 342 {
		t.Fatalf("unexpected line maps: byID=%v byCode=%v", byID, byCode)
	}

	hubs := movNapPickHubStops(movSarfaAgencyID, op, 12)
	if len(hubs) != 1 || hubs[0].stopID != "10545" {
		t.Fatalf("expected 1 hub stop 10545 covering both routes, got %+v", hubs)
	}

	now := time.Now()
	obs := map[string]movNapHubObs{
		"10545": {
			stopID: "10545",
			at:     now.Add(-30 * time.Second),
			arrivals: []movNapArrival{
				{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 600, RealTime: true},
				{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 1200, RealTime: false},
			},
		},
	}
	cfg := movNapLiveCfgs[movSarfaAgencyID]
	buses := movNapEstimateLineBuses(cfg, op.Lines[0], 73, op.Profiles["1"], "both", obs, now)
	if len(buses) != 1 {
		t.Fatalf("expected 1 estimated Sarfa bus, got %d", len(buses))
	}
	if buses[0].Str("agencyId") != movSarfaAgencyID || buses[0].Str("lineRef") != "moventis_sarfa:1" {
		t.Fatalf("unexpected bus identity: agencyId=%q lineRef=%q", buses[0].Str("agencyId"), buses[0].Str("lineRef"))
	}
	if buses[0].Str("positionSource") != "moventis_sarfa_predictions" {
		t.Fatalf("unexpected positionSource: %q", buses[0].Str("positionSource"))
	}
}

func TestMovMaresmeExtraLinesExpanded(t *testing.T) {
	seen := map[int]bool{}
	for _, id := range movMaresmeExtraLines {
		seen[id] = true
	}
	for _, want := range []int{49, 70, 266, 335, 603, 623} {
		if !seen[want] {
			t.Fatalf("expected Maresme line ID %d in movMaresmeExtraLines", want)
		}
	}
}

func resetMovNapStopCache(t *testing.T) {
	t.Helper()
	movNapStopCache.mu.Lock()
	prevEntries := movNapStopCache.entries
	prevUntil := movNapStopCache.until
	prevInteractiveUntil := movNapStopCache.interactiveUntil
	prevThrottledUntil := movNapStopCache.throttledUntil
	movNapStopCache.entries = map[string]movNapStopCacheEntry{}
	movNapStopCache.until = time.Time{}
	movNapStopCache.interactiveUntil = time.Time{}
	movNapStopCache.throttledUntil = time.Time{}
	movNapStopCache.mu.Unlock()
	t.Cleanup(func() {
		movNapStopCache.mu.Lock()
		movNapStopCache.entries = prevEntries
		movNapStopCache.until = prevUntil
		movNapStopCache.interactiveUntil = prevInteractiveUntil
		movNapStopCache.throttledUntil = prevThrottledUntil
		movNapStopCache.mu.Unlock()
	})
}

func TestFetchMovNapStopTimes(t *testing.T) {
	resetMovNapStopCache(t)
	prevLive := movLive.Load()
	movLive.Store(nil)
	t.Cleanup(func() { movLive.Store(prevLive) })

	const napValidBody = `[{"idLinea": 73, "trayectos": {"PALAFRUGELL": [{"minutos": "08 min 00 s", "real": "S"}]}}]`
	const napPlaceholder = `[{"idLinea": "A", "trayectos": {"A": [{"minutos": "A", "real": "A"}]}}]`
	now := time.Now()

	t.Run("invalid_args_and_cache_hit", func(t *testing.T) {
		calls := 0
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			return movResp(http.StatusOK, napValidBody, nil), nil
		}))
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "", 73, true, now); ok {
			t.Fatalf("empty stopID should fail")
		}
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "10545", 0, true, now); ok {
			t.Fatalf("non-positive movLineID should fail")
		}
		if calls != 0 {
			t.Fatalf("invalid args should not call movHTTP (calls=%d)", calls)
		}

		// Pre-populate fresh cache entry and verify cache hit skips HTTP.
		movNapStopCache.mu.Lock()
		movNapStopCache.entries["10545"] = movNapStopCacheEntry{
			at:       now.Add(-10 * time.Second),
			arrivals: []movNapArrival{{MovLineID: 73, EtaSec: 300, RealTime: true}},
		}
		movNapStopCache.mu.Unlock()

		arr, at, ok := fetchMovNapStopTimes(context.Background(), "10545", 73, true, now)
		if !ok || len(arr) != 1 || arr[0].EtaSec != 300 || at.IsZero() || calls != 0 {
			t.Fatalf("cache hit: ok=%v arr=%+v calls=%d", ok, arr, calls)
		}
	})

	t.Run("movLive_interactive_background_and_placeholder_throttle", func(t *testing.T) {
		resetMovNapStopCache(t)
		calls := 0
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			return movResp(http.StatusOK, napValidBody, nil), nil
		}))

		p := &movPoller{minGap: movMinGap}
		movLive.Store(p)
		t.Cleanup(func() { movLive.Store(nil) })

		// Interactive path succeeds when not throttled.
		arr, _, ok := fetchMovNapStopTimes(context.Background(), "20001", 73, true, now)
		if !ok || len(arr) != 1 || arr[0].MovLineID != 73 || calls != 1 {
			t.Fatalf("movLive interactive: ok=%v arr=%+v calls=%d", ok, arr, calls)
		}

		// Background path routes through p.get and advances p.until.
		before := time.Now()
		arr, _, ok = fetchMovNapStopTimes(context.Background(), "20002", 73, false, now)
		if !ok || len(arr) != 1 || calls != 2 || p.until.Before(before.Add(movMinGap)) {
			t.Fatalf("movLive background: ok=%v calls=%d until=%v", ok, calls, p.until)
		}

		// Background path with canceled context while p.until is in the future returns false without HTTP call.
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, _, ok := fetchMovNapStopTimes(cctx, "20003", 73, false, now); ok || calls != 2 {
			t.Fatalf("movLive background canceled: ok=%v calls=%d", ok, calls)
		}

		// Placeholder response propagates throttle to p.throttled().
		p.interactiveUntil = time.Time{}
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusOK, napPlaceholder, nil), nil
		}))
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "20004", 73, true, now); ok {
			t.Fatalf("placeholder should return ok=false")
		}
		if p.stats.Throttled != 1 || p.backoff != movBackoffMin {
			t.Fatalf("placeholder did not call p.throttled(): throttled=%d backoff=%v", p.stats.Throttled, p.backoff)
		}
	})

	t.Run("standalone_pacing_429_clamping_and_errors", func(t *testing.T) {
		resetMovNapStopCache(t)
		movLive.Store(nil)

		// Standalone HTTP 200 with interactive=false advances movNapStopCache.until by movMinGap,
		// while interactive=true advances movNapStopCache.interactiveUntil by movInteractiveGap.
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusOK, napValidBody, nil), nil
		}))
		before := time.Now()
		arr, _, ok := fetchMovNapStopTimes(context.Background(), "30000", 73, false, now)
		if !ok || len(arr) != 1 {
			t.Fatalf("standalone background 200: ok=%v arr=%+v", ok, arr)
		}
		movNapStopCache.mu.Lock()
		untilAfterBG := movNapStopCache.until
		interactiveAfterBG := movNapStopCache.interactiveUntil
		movNapStopCache.mu.Unlock()
		if untilAfterBG.Before(before.Add(movMinGap)) {
			t.Fatalf("standalone background 200 did not advance until by movMinGap: %v", untilAfterBG)
		}
		if !interactiveAfterBG.IsZero() {
			t.Fatalf("standalone background 200 should not advance interactiveUntil: %v", interactiveAfterBG)
		}

		beforeInt := time.Now()
		arr, _, ok = fetchMovNapStopTimes(context.Background(), "30001", 73, true, now)
		if !ok || len(arr) != 1 {
			t.Fatalf("standalone interactive 200: ok=%v arr=%+v", ok, arr)
		}
		movNapStopCache.mu.Lock()
		untilAfterInt := movNapStopCache.until
		interactiveAfterInt := movNapStopCache.interactiveUntil
		movNapStopCache.mu.Unlock()
		if !untilAfterInt.Equal(untilAfterBG) {
			t.Fatalf("standalone interactive 200 should not modify until: got %v want %v", untilAfterInt, untilAfterBG)
		}
		if interactiveAfterInt.Before(beforeInt.Add(movInteractiveGap)) || interactiveAfterInt.After(beforeInt.Add(movInteractiveGap+time.Second)) {
			t.Fatalf("standalone interactive 200 did not advance interactiveUntil by movInteractiveGap: delta=%v", interactiveAfterInt.Sub(beforeInt))
		}

		// Canceled context while waiting on standalone pacing returns false immediately.
		movNapStopCache.mu.Lock()
		movNapStopCache.until = time.Now().Add(5 * time.Minute)
		movNapStopCache.mu.Unlock()
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, _, ok := fetchMovNapStopTimes(cctx, "30002", 73, false, now); ok {
			t.Fatalf("standalone canceled wait should return ok=false")
		}

		// HTTP 429 Retry-After clamping: valid >1m, clamped to 10m, small/invalid/missing -> 1m.
		cases := []struct {
			name        string
			retryAfter  string
			wantMinWait time.Duration
			wantMaxWait time.Duration
		}{
			{"retry_120s", "120", 119 * time.Second, 125 * time.Second},
			{"retry_clamped_max", "9999", movBackoffMax - time.Second, movBackoffMax + 5*time.Second},
			{"retry_below_min_uses_1m", "20", movBackoffMin/2 - time.Second, movBackoffMin + 5*time.Second},
			{"retry_invalid_uses_1m", "not-a-number", movBackoffMin/2 - time.Second, movBackoffMin + 5*time.Second},
			{"retry_missing_uses_1m", "", movBackoffMin/2 - time.Second, movBackoffMin + 5*time.Second},
		}
		for idx, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				upstreamGuard.resetAll()
				t.Cleanup(upstreamGuard.resetAll)
				movNapStopCache.mu.Lock()
				movNapStopCache.until = time.Time{}
				movNapStopCache.interactiveUntil = time.Time{}
				movNapStopCache.throttledUntil = time.Time{}
				movNapStopCache.mu.Unlock()
				swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					h := http.Header{}
					if tc.retryAfter != "" {
						h.Set("Retry-After", tc.retryAfter)
					}
					return movResp(http.StatusTooManyRequests, "", h), nil
				}))
				b := time.Now()
				if _, _, ok := fetchMovNapStopTimes(context.Background(), fmt.Sprintf("3100%d", idx), 73, true, now); ok {
					t.Fatalf("429 should return ok=false")
				}
				movNapStopCache.mu.Lock()
				d := movNapStopCache.until.Sub(b)
				td := movNapStopCache.throttledUntil.Sub(b)
				movNapStopCache.mu.Unlock()
				if d < tc.wantMinWait || d > tc.wantMaxWait {
					t.Fatalf("429 until delta=%v not in [%v, %v]", d, tc.wantMinWait, tc.wantMaxWait)
				}
				if td < tc.wantMinWait || td > tc.wantMaxWait {
					t.Fatalf("429 throttledUntil delta=%v not in [%v, %v]", td, tc.wantMinWait, tc.wantMaxWait)
				}
			})
		}

		// Non-200 status, transport error, and invalid JSON all return false.
		movNapStopCache.mu.Lock()
		movNapStopCache.until = time.Time{}
		movNapStopCache.interactiveUntil = time.Time{}
		movNapStopCache.throttledUntil = time.Time{}
		movNapStopCache.mu.Unlock()
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusInternalServerError, "err", nil), nil
		}))
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "32001", 73, true, now); ok {
			t.Fatalf("500 should return ok=false")
		}

		movNapStopCache.mu.Lock()
		movNapStopCache.until = time.Time{}
		movNapStopCache.interactiveUntil = time.Time{}
		movNapStopCache.throttledUntil = time.Time{}
		movNapStopCache.mu.Unlock()
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, errors.New("network down")
		}))
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "32002", 73, true, now); ok {
			t.Fatalf("transport error should return ok=false")
		}

		movNapStopCache.mu.Lock()
		movNapStopCache.until = time.Time{}
		movNapStopCache.interactiveUntil = time.Time{}
		movNapStopCache.throttledUntil = time.Time{}
		movNapStopCache.mu.Unlock()
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusOK, "not-json", nil), nil
		}))
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "32003", 73, true, now); ok {
			t.Fatalf("invalid JSON should return ok=false")
		}
	})

	t.Run("cache_eviction_expired_and_oldest", func(t *testing.T) {
		upstreamGuard.resetAll()
		t.Cleanup(upstreamGuard.resetAll)
		resetMovNapStopCache(t)
		movLive.Store(nil)
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusOK, napValidBody, nil), nil
		}))

		// Fill movNapCacheMax entries with 5 expired entries; insert purges expired entries.
		movNapStopCache.mu.Lock()
		for i := 0; i < movNapCacheMax; i++ {
			at := now
			if i < 5 {
				at = now.Add(-movNapCacheTTL - time.Second)
			}
			movNapStopCache.entries[fmt.Sprintf("exp-%03d", i)] = movNapStopCacheEntry{at: at}
		}
		movNapStopCache.until = time.Time{}
		movNapStopCache.interactiveUntil = time.Time{}
		movNapStopCache.throttledUntil = time.Time{}
		movNapStopCache.mu.Unlock()

		if _, _, ok := fetchMovNapStopTimes(context.Background(), "40001", 73, true, now); !ok {
			t.Fatalf("eviction (expired) fetch failed")
		}
		movNapStopCache.mu.Lock()
		_, expPresent := movNapStopCache.entries["exp-000"]
		_, newPresent := movNapStopCache.entries["40001"]
		movNapStopCache.mu.Unlock()
		if expPresent || !newPresent {
			t.Fatalf("expired eviction failed: expPresent=%v newPresent=%v", expPresent, newPresent)
		}

		// Fill movNapCacheMax fresh entries; insert evicts oldest entry.
		movNapStopCache.mu.Lock()
		movNapStopCache.entries = map[string]movNapStopCacheEntry{}
		base := now.Add(-20 * time.Second)
		for i := 0; i < movNapCacheMax; i++ {
			movNapStopCache.entries[fmt.Sprintf("fresh-%03d", i)] = movNapStopCacheEntry{
				at: base.Add(time.Duration(i) * time.Millisecond),
			}
		}
		movNapStopCache.until = time.Time{}
		movNapStopCache.interactiveUntil = time.Time{}
		movNapStopCache.throttledUntil = time.Time{}
		movNapStopCache.mu.Unlock()

		if _, _, ok := fetchMovNapStopTimes(context.Background(), "40002", 73, true, now); !ok {
			t.Fatalf("eviction (oldest) fetch failed")
		}
		movNapStopCache.mu.Lock()
		_, oldestPresent := movNapStopCache.entries["fresh-000"]
		_, insertedPresent := movNapStopCache.entries["40002"]
		count := len(movNapStopCache.entries)
		movNapStopCache.mu.Unlock()
		if oldestPresent || !insertedPresent || count != movNapCacheMax {
			t.Fatalf("oldest eviction failed: oldestPresent=%v insertedPresent=%v count=%d", oldestPresent, insertedPresent, count)
		}
	})
}

func TestMovNapAllVehicles(t *testing.T) {
	prevSnap := movNapFleetLive.Load()
	t.Cleanup(func() { movNapFleetLive.Store(prevSnap) })

	now := time.Date(2026, 10, 7, 10, 0, 0, 0, madrid)

	// Nil snapshot returns nil.
	movNapFleetLive.Store(nil)
	if got := movNapAllVehicles(now, nil); got != nil {
		t.Fatalf("nil snapshot: got %v, want nil", got)
	}

	// Empty snapshot returns nil.
	movNapFleetLive.Store(&movNapFleetSnap{at: now})
	if got := movNapAllVehicles(now, nil); got != nil {
		t.Fatalf("empty snapshot: got %v, want nil", got)
	}

	// Stale snapshot (> agency obsMaxAge) returns nil.
	vGirona := O("id", "sarfa_1", "lat", 41.979, "lon", 2.817, "nextStopEtaSec", 900.0, "predictionAgeSec", 0.0)
	vSabadell := O("id", "valles_1", "lat", 41.546, "lon", 2.108, "nextStopEtaSec", 900.0, "predictionAgeSec", 0.0)
	staleAt := now.Add(-21 * time.Minute)
	movNapFleetLive.Store(&movNapFleetSnap{
		at: staleAt,
		vehicles: []estimatedBusRecord{
			newEstimatedBusRecord(vGirona, staleAt, 900, true, movNapLiveCfgs[movSarfaAgencyID].obsMaxAge),
			newEstimatedBusRecord(vSabadell, staleAt, 900, true, movNapLiveCfgs[movVallesAgencyID].obsMaxAge),
		},
	})
	if got := movNapAllVehicles(now, nil); got != nil {
		t.Fatalf("stale snapshot: got %v, want nil", got)
	}

	// Fresh snapshot without bbox returns all vehicles.
	freshAt := now.Add(-5 * time.Minute)
	movNapFleetLive.Store(&movNapFleetSnap{
		at: freshAt,
		vehicles: []estimatedBusRecord{
			newEstimatedBusRecord(vGirona, freshAt, 900, true, movNapLiveCfgs[movSarfaAgencyID].obsMaxAge),
			newEstimatedBusRecord(vSabadell, freshAt, 900, true, movNapLiveCfgs[movVallesAgencyID].obsMaxAge),
		},
	})
	all := movNapAllVehicles(now, nil)
	if len(all) != 2 {
		t.Fatalf("fresh snapshot (nil box): got %d vehicles, want 2", len(all))
	}

	// Fresh snapshot with trainBox filters to Girona area only.
	gironaBox := &trainBox{minLat: 41.90, minLon: 2.75, maxLat: 42.05, maxLon: 2.95}
	filtered := movNapAllVehicles(now, gironaBox)
	if len(filtered) != 1 || filtered[0].(*Obj).Str("id") != "sarfa_1" {
		t.Fatalf("bbox filter: got %+v, want [sarfa_1]", filtered)
	}
}

func TestMovNapBusLineBuses(t *testing.T) {
	resetMovNapStopCache(t)
	prevLive := movLive.Load()
	movLive.Store(nil)
	t.Cleanup(func() { movLive.Store(prevLive) })

	movNapObsState.mu.Lock()
	prevObs := movNapObsState.byStp
	movNapObsState.byStp = map[string]movNapHubObs{}
	movNapObsState.mu.Unlock()
	t.Cleanup(func() {
		movNapObsState.mu.Lock()
		movNapObsState.byStp = prevObs
		movNapObsState.mu.Unlock()
	})
	upstreamGuard.resetAll()
	t.Cleanup(upstreamGuard.resetAll)

	now := time.Date(2026, 10, 7, 10, 0, 0, 0, madrid)
	op := &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{RouteIDs: []string{"73"}, Code: "1", Name: "Girona - Palafrugell", Color: "#FF6B00", TextColor: "#FFFFFF"},
		},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Code: "1",
				Directions: []rtLineDirection{
					{
						DirectionID: 0,
						Headsign:    "Palafrugell",
						Stops: []rtLineStop{
							{ID: "10001", Name: "Girona Estació", Lat: 41.979, Lon: 2.817},
							{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129},
							{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
						},
					},
					{
						// Empty stops direction should be skipped cleanly during fallback.
						DirectionID: 1,
						Headsign:    "Empty",
					},
					{
						// Mid-route stop with empty ID should be skipped cleanly during fallback.
						DirectionID: 2,
						Headsign:    "BlankMid",
						Stops:       []rtLineStop{{ID: ""}},
					},
				},
			},
			"EMPTY": {Code: "EMPTY"},
			"NOMOV": {
				Code: "NOMOV",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops:       []rtLineStop{{ID: "10001", Lat: 41.979, Lon: 2.817}},
				}},
			},
		},
	}

	// Guard returns: disabled agency, nil op, nil Profiles, unknown agency, missing/empty profile, unknown movID.
	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "0")
	if got := movNapBusLineBuses(context.Background(), movSarfaAgencyID, op, "1", "both", now); len(got) != 0 {
		t.Fatalf("disabled agency: got %d buses, want 0", len(got))
	}
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	if got := movNapBusLineBuses(context.Background(), movSarfaAgencyID, nil, "1", "both", now); len(got) != 0 {
		t.Fatalf("nil op: got %d buses, want 0", len(got))
	}
	if got := movNapBusLineBuses(context.Background(), movSarfaAgencyID, &rtCatalogOp{}, "1", "both", now); len(got) != 0 {
		t.Fatalf("nil Profiles: got %d buses, want 0", len(got))
	}
	if got := movNapBusLineBuses(context.Background(), "unknown_agency", op, "1", "both", now); len(got) != 0 {
		t.Fatalf("unknown agency: got %d buses, want 0", len(got))
	}
	if got := movNapBusLineBuses(context.Background(), movSarfaAgencyID, op, "MISSING", "both", now); len(got) != 0 {
		t.Fatalf("missing profile: got %d buses, want 0", len(got))
	}
	if got := movNapBusLineBuses(context.Background(), movSarfaAgencyID, op, "EMPTY", "both", now); len(got) != 0 {
		t.Fatalf("empty directions: got %d buses, want 0", len(got))
	}
	if got := movNapBusLineBuses(context.Background(), movSarfaAgencyID, op, "NOMOV", "both", now); len(got) != 0 {
		t.Fatalf("unknown movID: got %d buses, want 0", len(got))
	}

	// Cached movNapObsState reuse: fresh observation returns bus without any HTTP call; stale obs is ignored.
	httpCalls := 0
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		httpCalls++
		movNapStopCache.mu.Lock()
		movNapStopCache.until = time.Time{}
		movNapStopCache.mu.Unlock()
		return movResp(http.StatusOK, `[{"idLinea":73,"trayectos":{"PALAFRUGELL":[{"minutos":"05 min 00 s","real":"S"}]}}]`, nil), nil
	}))

	movNapObsState.mu.Lock()
	movNapObsState.byStp["10545"] = movNapHubObs{
		stopID:   "10545",
		at:       now.Add(-20 * time.Second),
		arrivals: []movNapArrival{{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 360, RealTime: true}},
	}
	movNapObsState.byStp["10999"] = movNapHubObs{
		stopID:   "10999",
		at:       now.Add(-2 * time.Hour), // stale, beyond obsMaxAge
		arrivals: []movNapArrival{{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 120, RealTime: true}},
	}
	movNapObsState.mu.Unlock()

	cached := movNapBusLineBuses(context.Background(), movSarfaAgencyID, op, "1", "both", now)
	if len(cached) != 1 || httpCalls != 0 {
		t.Fatalf("cached obs reuse: len=%d httpCalls=%d, want len=1 httpCalls=0", len(cached), httpCalls)
	}

	// Interactive mid-route stop fallback: clear movNapObsState so it fetches mid-route stop 10545 via movHTTP and caches it.
	movNapObsState.mu.Lock()
	movNapObsState.byStp = map[string]movNapHubObs{}
	movNapObsState.mu.Unlock()

	fetched := movNapBusLineBuses(context.Background(), movSarfaAgencyID, op, "1", "both", now)
	if len(fetched) != 1 || httpCalls != 1 {
		t.Fatalf("interactive fallback: len=%d httpCalls=%d, want len=1 httpCalls=1", len(fetched), httpCalls)
	}
	movNapObsState.mu.Lock()
	savedObs, ok := movNapObsState.byStp["10545"]
	movNapObsState.mu.Unlock()
	if !ok || len(savedObs.arrivals) != 1 || savedObs.arrivals[0].MovLineID != 73 {
		t.Fatalf("movNapObsState not updated for mid-route stop 10545: ok=%v obs=%+v", ok, savedObs)
	}
}

func TestMovNapLiveDeparturesGTFSDelayMatching(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	resetMovNapStopCache(t)
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	prevCat, hadPrev := rtCatalog.Load(movSarfaAgencyID)
	t.Cleanup(func() {
		if hadPrev {
			rtCatalog.Store(movSarfaAgencyID, prevCat)
		} else {
			rtCatalog.Delete(movSarfaAgencyID)
		}
	})

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"SARFA,Moventis Sarfa,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"73,SARFA,1,Girona - Palafrugell,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"10545,Palamós Centre,41.848,3.129,0,\n" +
			"10999,Palafrugell,41.917,3.163,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"73,SVC_ALL,T0_1010,Palafrugell,0\n" +
			"73,SVC_ALL,T0_1030,Palafrugell,0\n" +
			"73,SVC_ALL,T0_1050,Palafrugell,0\n" +
			"73,SVC_ALL,T1_1020,Girona,1\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T0_1010,10:10:00,10:10:00,10545,1\n" +
			"T0_1010,10:25:00,10:25:00,10999,2\n" +
			"T0_1030,10:30:00,10:30:00,10545,1\n" +
			"T0_1030,10:45:00,10:45:00,10999,2\n" +
			"T0_1050,10:50:00,10:50:00,10545,1\n" +
			"T0_1050,11:05:00,11:05:00,10999,2\n" +
			"T1_1020,10:20:00,10:20:00,10545,1\n" +
			"T1_1020,10:40:00,10:40:00,10999,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_ALL,1,1,1,1,1,1,1,20260101,20261231\n",
	}
	importTestTimetableInDir(t, tmpDir, movSarfaAgencyID, feed)

	now := time.Date(2026, 10, 7, 10, 0, 0, 0, madrid)
	stop := rtLineStop{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129}

	// Guard returns: empty stop ID, agency missing from rtCatalog, unknown lineCode.
	rtCatalog.Delete(movSarfaAgencyID)
	if got := movNapLiveDepartures(context.Background(), movSarfaAgencyID, rtLineStop{}, "1", "0", now); got != nil {
		t.Fatalf("empty stop ID should return nil")
	}
	if got := movNapLiveDepartures(context.Background(), movSarfaAgencyID, stop, "1", "0", now); got != nil {
		t.Fatalf("missing catalog entry should return nil")
	}

	rtCatalog.Store(movSarfaAgencyID, &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{RouteIDs: []string{"73"}, Code: "1", Name: "Girona - Palafrugell"}},
	})
	if got := movNapLiveDepartures(context.Background(), movSarfaAgencyID, stop, "UNKNOWN", "0", now); got != nil {
		t.Fatalf("unknown lineCode should return nil")
	}

	// Seed live and scheduled arrivals for direction 0:
	// - 10:16 (EtaSec 960) -> matches T0_1010 (+6 min -> delayed)
	// - 10:27 (EtaSec 1620) -> matches T0_1030 (-3 min -> early)
	// - 10:50 (EtaSec 3000) -> matches T0_1050 (0 min -> on_time)
	// - 11:30 (EtaSec 5400) -> >25 min past 10:50 -> unmatched live ("Temps real")
	// - 11:45 (EtaSec 6300, RealTime: false) -> theoretical ("Horari")
	movNapStopCache.mu.Lock()
	movNapStopCache.entries[stop.ID] = movNapStopCacheEntry{
		at: now,
		arrivals: []movNapArrival{
			{MovLineID: 999, Headsign: "Other", EtaSec: 120, RealTime: true},
			{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 5400, RealTime: true},
			{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 1620, RealTime: true},
			{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 960, RealTime: true},
			{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 3000, RealTime: true},
			{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 6300, RealTime: false},
		},
	}
	movNapStopCache.mu.Unlock()

	out := movNapLiveDepartures(context.Background(), movSarfaAgencyID, stop, "1", "0", now)
	if out == nil {
		t.Fatalf("expected non-nil live departures")
	}
	deps, _ := out.Get("departures").([]any)
	if len(deps) != 5 {
		t.Fatalf("expected 5 sorted departures for line 73, got %d", len(deps))
	}

	// 1) Delayed +6 min against 10:10
	d0 := deps[0].(*Obj)
	if d0.Str("scheduledTime") != "10:10" || d0.Str("delayStatus") != "delayed" || d0.Str("delayBadgeText") != "+6 min" || d0.Str("delaySource") != "timetable" || d0.Num("delayMins") != 6 {
		t.Fatalf("delayed departure mismatch: %s", toJSON(d0))
	}

	// 2) Early -3 min against 10:30
	d1 := deps[1].(*Obj)
	if d1.Str("scheduledTime") != "10:30" || d1.Str("delayStatus") != "early" || !strings.Contains(d1.Str("delayBadgeText"), "3 min") || d1.Str("delaySource") != "timetable" || d1.Num("delayMins") != -3 {
		t.Fatalf("early departure mismatch: %s", toJSON(d1))
	}

	// 3) On-time 0 min against 10:50
	d2 := deps[2].(*Obj)
	if d2.Str("scheduledTime") != "10:50" || d2.Str("delayStatus") != "on_time" || d2.Str("delayBadgeText") != "A l'hora" || d2.Str("delaySource") != "timetable" {
		t.Fatalf("on-time departure mismatch: %s", toJSON(d2))
	}

	// 4) Unmatched live arrival (>25m from any GTFS trip)
	d3 := deps[3].(*Obj)
	if d3.Str("delayStatus") != "live" || d3.Str("delayBadgeText") != "Temps real" || d3.Str("delaySource") != movNapLiveCfgs[movSarfaAgencyID].sourceTag || d3.Get("delayMins") != nil {
		t.Fatalf("unmatched live departure mismatch: %s", toJSON(d3))
	}

	// 5) Theoretical non-realtime row
	d4 := deps[4].(*Obj)
	if d4.Str("delayStatus") != "scheduled" || d4.Str("delayBadgeText") != "Horari" || d4.Get("isTheoretical") != true || d4.Get("isRealTime") != false {
		t.Fatalf("theoretical departure mismatch: %s", toJSON(d4))
	}

	// Direction "1" matches T1_1020 (+2 min -> on_time, "+2 min").
	movNapStopCache.mu.Lock()
	movNapStopCache.entries[stop.ID] = movNapStopCacheEntry{
		at:       now,
		arrivals: []movNapArrival{{MovLineID: 73, Headsign: "Girona", EtaSec: 1320, RealTime: true}},
	}
	movNapStopCache.mu.Unlock()
	outDir1 := movNapLiveDepartures(context.Background(), movSarfaAgencyID, stop, "1", "1", now)
	if outDir1 == nil {
		t.Fatalf("expected non-nil departures for direction 1")
	}
	dir1Deps := outDir1.Get("departures").([]any)
	if len(dir1Deps) != 1 || dir1Deps[0].(*Obj).Str("scheduledTime") != "10:20" || dir1Deps[0].(*Obj).Str("delayStatus") != "on_time" || dir1Deps[0].(*Obj).Str("delayBadgeText") != "+2 min" {
		t.Fatalf("direction 1 delay matching mismatch: %s", toJSON(outDir1))
	}
}

func TestMovNapEstimateLineBusesDedupAndStoppedAt(t *testing.T) {
	cfg := movNapLiveCfgs[movSarfaAgencyID]
	now := time.Date(2026, 10, 7, 10, 0, 0, 0, madrid)
	route := rtRoute{Code: "1", Name: "Girona - Palafrugell"} // empty Color/TextColor tests defaults

	// Three stops ~1.0 km apart along a corridor in Catalonia.
	prof := &rtLineProfile{
		Code: "1",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Palafrugell",
				Stops: []rtLineStop{
					{ID: "S0", Name: "Stop 0", Lat: 41.9700, Lon: 2.8200},
					{ID: "S1", Name: "Stop 1", Lat: 41.9700, Lon: 2.8320}, // ~1.0 km east
					{ID: "S2", Name: "Stop 2", Lat: 41.9700, Lon: 2.8440}, // ~2.0 km east
					{ID: "S3", Name: "Stop 3", Lat: 41.9700, Lon: 2.9040}, // ~7.0 km east
				},
			},
			{
				DirectionID: 1,
				Headsign:    "Girona",
				Stops: []rtLineStop{
					{ID: "R0", Name: "Rev 0", Lat: 41.9700, Lon: 2.9040},
					{ID: "R1", Name: "Rev 1", Lat: 41.9700, Lon: 2.8200},
				},
			},
		},
	}

	// Guard returns: nil prof, empty obs, non-positive movID.
	if got := movNapEstimateLineBuses(cfg, route, 73, nil, "both", map[string]movNapHubObs{"S1": {}}, now); got != nil {
		t.Fatalf("nil prof should return nil")
	}
	if got := movNapEstimateLineBuses(cfg, route, 73, prof, "both", nil, now); got != nil {
		t.Fatalf("empty obs should return nil")
	}
	if got := movNapEstimateLineBuses(cfg, route, 0, prof, "both", map[string]movNapHubObs{"S1": {}}, now); got != nil {
		t.Fatalf("movID=0 should return nil")
	}

	// Construct observations:
	// - S1: EtaSec=20 (<= 25 -> STOPPED_AT S1, busKm ~ 0.8 km)
	// - S2: EtaSec=100 (backKm = (100/3600)*cfg.commercialKmh ~ 1.1 km -> busKm ~ 0.9 km, within dedupKm of S1 -> deduplicated!)
	// - S3: EtaSec=180 (backKm ~ 2.0 km -> busKm ~ 5.0 km, far from S1 -> kept as 2nd bus, IN_TRANSIT_TO)
	// - S0: stale observation and out-of-range remSec -> ignored
	obs := map[string]movNapHubObs{
		"S0": {
			stopID: "S0",
			at:     now.Add(-cfg.obsMaxAge - time.Minute),
			arrivals: []movNapArrival{
				{MovLineID: 73, EtaSec: 120, RealTime: true},
			},
		},
		"S1": {
			stopID: "S1",
			at:     now,
			arrivals: []movNapArrival{
				{MovLineID: 73, EtaSec: 20, RealTime: true},                 // STOPPED_AT
				{MovLineID: 73, EtaSec: cfg.maxEtaSec + 60, RealTime: true}, // > maxEtaSec, ignored
			},
		},
		"S2": {
			stopID: "S2",
			at:     now,
			arrivals: []movNapArrival{
				{MovLineID: 73, EtaSec: 100, RealTime: true}, // projects near S1 -> deduplicated
			},
		},
		"S3": {
			stopID: "S3",
			at:     now,
			arrivals: []movNapArrival{
				{MovLineID: 73, EtaSec: 180, RealTime: true}, // distinct bus IN_TRANSIT_TO
			},
		},
		"R1": {
			stopID:   "R1",
			at:       now,
			arrivals: []movNapArrival{{MovLineID: 73, EtaSec: 60, RealTime: true}},
		},
	}

	// Filter to direction "0" only (skips direction "1" R1).
	buses := movNapEstimateLineBuses(cfg, route, 73, prof, "0", obs, now)
	if len(buses) != 2 {
		t.Fatalf("expected 2 deduplicated buses in dir 0, got %d", len(buses))
	}

	// First bus (smallest etaSec=20) must be STOPPED_AT S1 with exact stop coordinates and default color.
	b0 := buses[0]
	if b0.Str("currentStatus") != "STOPPED_AT" || b0.Str("stopId") != "S1" {
		t.Fatalf("expected STOPPED_AT S1, got status=%q stopId=%q", b0.Str("currentStatus"), b0.Str("stopId"))
	}
	if b0.Num("lat") != 41.97 || b0.Num("lon") != 2.832 {
		t.Fatalf("STOPPED_AT did not snap to S1 coords: lat=%v lon=%v", b0.Num("lat"), b0.Num("lon"))
	}
	if b0.Str("color") != cfg.defaultColor || b0.Str("textColor") != "#FFFFFF" {
		t.Fatalf("default colors not applied: color=%q textColor=%q", b0.Str("color"), b0.Str("textColor"))
	}

	// Second bus (etaSec=180) must be IN_TRANSIT_TO.
	b1 := buses[1]
	if b1.Str("currentStatus") != "IN_TRANSIT_TO" {
		t.Fatalf("expected IN_TRANSIT_TO for second bus, got %q", b1.Str("currentStatus"))
	}
}

func TestMovNapBusLineBusesDirectionFilterAndStandalonePacing(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	resetMovNapStopCache(t)
	prevLive := movLive.Swap(nil)
	t.Cleanup(func() { movLive.Store(prevLive) })
	upstreamGuard.resetAll()
	t.Cleanup(upstreamGuard.resetAll)

	movNapObsState.mu.Lock()
	prevObs := movNapObsState.byStp
	movNapObsState.byStp = map[string]movNapHubObs{}
	movNapObsState.mu.Unlock()
	t.Cleanup(func() {
		movNapObsState.mu.Lock()
		movNapObsState.byStp = prevObs
		movNapObsState.mu.Unlock()
	})

	now := time.Date(2026, 10, 7, 11, 0, 0, 0, madrid)
	makeTwoDirOp := func(dir1MidID string) *rtCatalogOp {
		return &rtCatalogOp{
			AgencyID: movSarfaAgencyID,
			Lines: []rtRoute{
				{Code: "1", RouteIDs: []string{"73"}, Color: "#0073BA", TextColor: "#FFFFFF"},
			},
			Profiles: map[string]*rtLineProfile{
				"1": {
					Directions: []rtLineDirection{
						{
							DirectionID: 0,
							Headsign:    "Palafrugell",
							Stops: []rtLineStop{
								{ID: "10001", Name: "Origin 0", Lat: 41.970, Lon: 2.820},
								{ID: "10002", Name: "Mid 0", Lat: 41.970, Lon: 2.835},
								{ID: "10003", Name: "End 0", Lat: 41.970, Lon: 2.850},
							},
						},
						{
							DirectionID: 1,
							Headsign:    "Girona",
							Stops: []rtLineStop{
								{ID: "20001", Name: "Origin 1", Lat: 41.970, Lon: 2.850},
								{ID: dir1MidID, Name: "Mid 1", Lat: 41.970, Lon: 2.835},
								{ID: "20003", Name: "End 1", Lat: 41.970, Lon: 2.820},
							},
						},
					},
				},
			},
		}
	}

	const validBody = `[{"idLinea":73,"trayectos":{"PALAFRUGELL":[{"minutos":"04 min 00 s","real":"S"}]}}]`

	t.Run("single_direction_fetches_only_requested_direction", func(t *testing.T) {
		resetMovNapStopCache(t)
		movNapObsState.mu.Lock()
		movNapObsState.byStp = map[string]movNapHubObs{}
		movNapObsState.mu.Unlock()

		var mu sync.Mutex
		var paths []string
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			mu.Lock()
			paths = append(paths, req.URL.Path)
			mu.Unlock()
			return movResp(http.StatusOK, validBody, nil), nil
		}))

		buses := movNapBusLineBuses(context.Background(), movSarfaAgencyID, makeTwoDirOp("20002"), "1", "0", now)
		if len(buses) != 1 {
			t.Fatalf("single direction: got %d buses, want 1", len(buses))
		}
		if len(paths) != 1 || !strings.Contains(paths[0], "/10002/") {
			t.Fatalf("single direction should fetch only dir 0 mid-stop 10002, got paths=%v", paths)
		}
	})

	t.Run("both_deduplicates_shared_mid_stop", func(t *testing.T) {
		resetMovNapStopCache(t)
		movNapObsState.mu.Lock()
		movNapObsState.byStp = map[string]movNapHubObs{}
		movNapObsState.mu.Unlock()

		var calls atomic.Int32
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return movResp(http.StatusOK, validBody, nil), nil
		}))

		buses := movNapBusLineBuses(context.Background(), movSarfaAgencyID, makeTwoDirOp("10002"), "1", "both", now)
		if len(buses) != 1 || buses[0].(*Obj).Str("direction") != "0" {
			t.Fatalf("shared mid-stop both: got %d buses (%+v), want 1 bus in direction 0", len(buses), buses)
		}
		if calls.Load() != 1 {
			t.Fatalf("shared mid-stop should be deduplicated to 1 HTTP call, got %d", calls.Load())
		}
	})

	t.Run("both_concurrent_standalone_pacing_completes_under_5s_timeout", func(t *testing.T) {
		resetMovNapStopCache(t)
		movNapObsState.mu.Lock()
		movNapObsState.byStp = map[string]movNapHubObs{}
		movNapObsState.mu.Unlock()

		var calls atomic.Int32
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			// Simulate realistic upstream latency (250ms). With concurrent goroutines,
			// stop 2's 800ms interactive wait overlaps with stop 1's HTTP round trip.
			time.Sleep(250 * time.Millisecond)
			return movResp(http.StatusOK, validBody, nil), nil
		}))

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		start := time.Now()
		buses := movNapBusLineBuses(ctx, movSarfaAgencyID, makeTwoDirOp("20002"), "1", "both", now)
		elapsed := time.Since(start)

		if len(buses) != 2 || calls.Load() != 2 {
			t.Fatalf("both standalone: buses=%d calls=%d elapsed=%v, want buses=2 calls=2", len(buses), calls.Load(), elapsed)
		}
		if elapsed < movInteractiveGap-50*time.Millisecond {
			t.Fatalf("standalone interactive pacing was not enforced: elapsed=%v < %v", elapsed, movInteractiveGap)
		}
		if elapsed >= 3*time.Second {
			t.Fatalf("both standalone took too long (%v); expected ~1.05s well under 5s timeout", elapsed)
		}
	})

	t.Run("tight_deadline_and_canceled_ctx_do_not_poison_slots", func(t *testing.T) {
		resetMovNapStopCache(t)
		var calls atomic.Int32
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return movResp(http.StatusOK, validBody, nil), nil
		}))

		// Seed future interactiveUntil and until slots.
		futureInt := time.Now().Add(2 * time.Second)
		futureBG := time.Now().Add(10 * time.Second)
		movNapStopCache.mu.Lock()
		movNapStopCache.interactiveUntil = futureInt
		movNapStopCache.until = futureBG
		movNapStopCache.mu.Unlock()

		// Tight deadline shorter than required interactive wait returns immediately without advancing slot.
		tightCtx, tightCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer tightCancel()
		t0 := time.Now()
		if _, _, ok := fetchMovNapStopTimes(tightCtx, "90001", 73, true, now); ok {
			t.Fatalf("expected false when wait exceeds ctx.Deadline()")
		}
		if d := time.Since(t0); d > 50*time.Millisecond {
			t.Fatalf("tight deadline should return immediately, took %v", d)
		}

		// Canceled context on background path also returns immediately without advancing until.
		cctx, ccancel := context.WithCancel(context.Background())
		ccancel()
		if _, _, ok := fetchMovNapStopTimes(cctx, "90002", 73, false, now); ok {
			t.Fatalf("expected false on canceled context")
		}

		movNapStopCache.mu.Lock()
		gotInt := movNapStopCache.interactiveUntil
		gotBG := movNapStopCache.until
		movNapStopCache.mu.Unlock()
		if !gotInt.Equal(futureInt) {
			t.Fatalf("tight deadline poisoned interactiveUntil: got %v want %v", gotInt, futureInt)
		}
		if !gotBG.Equal(futureBG) {
			t.Fatalf("canceled context poisoned until: got %v want %v", gotBG, futureBG)
		}
		if calls.Load() != 0 {
			t.Fatalf("expected 0 HTTP calls for rejected waits, got %d", calls.Load())
		}
	})

	t.Run("placeholder_throttle_blocks_interactive_until_expiry", func(t *testing.T) {
		resetMovNapStopCache(t)
		var calls atomic.Int32
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return movResp(http.StatusOK, `[{"idLinea":"A","trayectos":{"A":[{"minutos":"A","real":"A"}]}}]`, nil), nil
		}))

		if _, _, ok := fetchMovNapStopTimes(context.Background(), "91001", 73, true, now); ok {
			t.Fatalf("placeholder should return ok=false")
		}
		if calls.Load() != 1 {
			t.Fatalf("expected 1 HTTP call, got %d", calls.Load())
		}

		// Subsequent interactive call must be blocked immediately by throttledUntil without HTTP.
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "91002", 73, true, now); ok {
			t.Fatalf("interactive call should be blocked while throttledUntil is active")
		}
		if calls.Load() != 1 {
			t.Fatalf("throttledUntil should prevent 2nd HTTP call, got %d", calls.Load())
		}
	})
}

func TestStartMovNapLivePollerOffline(t *testing.T) {
	prevStartup := movNapStartupDelay
	prevStep := movNapHubPollStep
	prevNowFn := movNapNow
	prevLive := movLive.Load()
	prevFleet := movNapFleetLive.Load()
	prevLleidaFleet := lleidaFleetLive.Load()
	prevLleidaStatic := movLleidaInterurbanStatic.Load()
	prevHTTP := movHTTP
	prevJitter := movGapJitterMaxMs
	prevBMin, prevBMax := movBackoffMin, movBackoffMax

	prevCatalog := map[string]any{}
	allAgencies := []string{movSarfaAgencyID, movCostaAgencyID, movTccAgencyID, movSarbusAgencyID, movVallesAgencyID, movLleidaAgencyID}
	for _, agID := range allAgencies {
		if v, ok := rtCatalog.Load(agID); ok {
			prevCatalog[agID] = v
		}
		rtCatalog.Delete(agID)
	}

	t.Cleanup(func() {
		movNapStartupDelay = prevStartup
		movNapHubPollStep = prevStep
		movNapNow = prevNowFn
		movLive.Store(prevLive)
		movNapFleetLive.Store(prevFleet)
		lleidaFleetLive.Store(prevLleidaFleet)
		movLleidaInterurbanStatic.Store(prevLleidaStatic)
		movHTTP = prevHTTP
		movGapJitterMaxMs = prevJitter
		movBackoffMin = prevBMin
		movBackoffMax = prevBMax
		for _, agID := range allAgencies {
			if v, ok := prevCatalog[agID]; ok {
				rtCatalog.Store(agID, v)
			} else {
				rtCatalog.Delete(agID)
			}
		}
		movNapObsState.mu.Lock()
		movNapObsState.byStp = map[string]movNapHubObs{}
		movNapObsState.mu.Unlock()
		movNapStopCache.mu.Lock()
		movNapStopCache.entries = map[string]movNapStopCacheEntry{}
		movNapStopCache.until = time.Time{}
		movNapStopCache.mu.Unlock()
		lleidaObsState.mu.Lock()
		lleidaObsState.byStp = map[string]lleidaHubObs{}
		lleidaObsState.mu.Unlock()
	})

	t.Run("disabled_when_env_unset", func(t *testing.T) {
		t.Setenv("ARRIBO_MOVENTIS_ALL", "")
		t.Setenv("ARRIBO_MOVENTIS_VALLES", "")
		movNapFleetLive.Store(nil)
		stop := startMovNapLivePoller()
		stop()
		if movNapFleetLive.Load() != nil {
			t.Fatalf("expected movNapFleetLive == nil when both flags are unset")
		}
	})

	t.Run("interleaved_multi_agency_expiry_lleida_and_error_backoff", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv("DATA_DIR", tmpDir)
		t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
		t.Setenv("ARRIBO_MOVENTIS_VALLES", "1")

		// Pre-populate fresh Vallès static cache with all seed lines so runMovVallesStaticSync does zero network calls.
		allSeeds := movVallesAllSeedLines()
		vStatic := &movStatic{
			FetchedAt: time.Now(),
			Lines:     map[int]movLine{},
			Routes:    map[int][]movRoute{},
		}
		for _, seed := range allSeeds {
			vStatic.Lines[seed.ID] = seed
			if isLleidaInterurbanCode(seed.Code) {
				vStatic.Routes[seed.ID] = []movRoute{{
					LineID: seed.ID, Trayecto: 1, Dest: "Lleida",
					Stops: []movStop{
						{ID: 5002, Name: "Lleida Orig", Lat: 41.610, Lon: 0.615, Km: 0},
						{ID: 5001, Name: "Lleida Hub", Lat: 41.617, Lon: 0.620, Km: 2},
					},
				}}
			} else {
				vStatic.Routes[seed.ID] = []movRoute{{
					LineID: seed.ID, Trayecto: 1, Dest: "Centre",
					Stops: []movStop{
						{ID: 4002, Name: "Vallès Orig", Lat: 41.546, Lon: 2.108, Km: 0},
						{ID: 4001, Name: "Vallès Hub", Lat: 41.548, Lon: 2.110, Km: 2},
					},
				}}
			}
		}
		saveMovVallesStaticCache(movVallesCachePath(), vStatic)

		// Defense-in-depth: stub movHTTP so no live network call is ever possible.
		movHTTP = &http.Client{Transport: movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusOK, `[]`, nil), nil
		})}

		mkOp := func(agID, code, routeID, stopID, stopName string, lat, lon float64) *rtCatalogOp {
			return &rtCatalogOp{
				AgencyID: agID,
				Mode:     "bus",
				Lines: []rtRoute{{
					Code: code, Name: code + " Line", RouteIDs: []string{routeID},
				}},
				Profiles: map[string]*rtLineProfile{
					code: {
						Code: code,
						Directions: []rtLineDirection{{
							DirectionID: 0,
							Headsign:    "Centre",
							Stops: []rtLineStop{
								{ID: stopID + "0", Name: stopName + " Orig", Lat: lat - 0.01, Lon: lon - 0.01},
								{ID: stopID, Name: stopName, Lat: lat, Lon: lon},
							},
							Geometry: [][2]float64{{lat - 0.01, lon - 0.01}, {lat, lon}},
						}},
					},
				},
			}
		}

		rtCatalog.Store(movSarfaAgencyID, mkOp(movSarfaAgencyID, "1", "73", "1001", "Sarfa Hub", 41.970, 2.820))
		rtCatalog.Store(movCostaAgencyID, mkOp(movCostaAgencyID, "601", "431", "2001", "Costa Hub", 41.674, 2.790))
		rtCatalog.Store(movTccAgencyID, mkOp(movTccAgencyID, "e16", "501", "3001", "TCC Hub", 41.237, 1.805))
		rtCatalog.Store(movSarbusAgencyID, mkOp(movSarbusAgencyID, "L1", "24", "4001", "Sarbus Hub", 41.473, 2.086))
		rtCatalog.Store(movVallesAgencyID, mkOp(movVallesAgencyID, "B1", "14", "9999", "Shadowed Vallès Hub", 41.548, 2.110))
		rtCatalog.Store(movLleidaAgencyID, mkOp(movLleidaAgencyID, "120", "178", "5001", "Lleida Hub", 41.617, 0.620))

		baseNow := time.Date(2026, 12, 16, 11, 0, 0, 0, madrid)
		var clockUnix atomic.Int64
		clockUnix.Store(baseNow.Unix())
		movNapNow = func() time.Time { return time.Unix(clockUnix.Load(), 0).In(madrid) }

		// Seed an expired observation (>20 min old) that must be pruned on first successful poll.
		movNapObsState.mu.Lock()
		movNapObsState.byStp = map[string]movNapHubObs{
			"STALE_STOP": {stopID: "STALE_STOP", at: baseNow.Add(-25 * time.Minute)},
		}
		movNapObsState.mu.Unlock()
		movNapStopCache.mu.Lock()
		movNapStopCache.entries = map[string]movNapStopCacheEntry{}
		movNapStopCache.until = time.Time{}
		movNapStopCache.mu.Unlock()
		lleidaObsState.mu.Lock()
		lleidaObsState.byStp = map[string]lleidaHubObs{}
		lleidaObsState.mu.Unlock()

		var reqMu sync.Mutex
		var polledStops []string
		var reqCount atomic.Int32
		doneSignal := make(chan struct{})
		var signalOnce sync.Once

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/json/GetTiemposParada/ca/"), "/")
			stopID := ""
			lineID := "73"
			if len(parts) >= 2 {
				stopID = parts[0]
				lineID = parts[1]
			}
			n := reqCount.Add(1)
			reqMu.Lock()
			polledStops = append(polledStops, stopID)
			reqMu.Unlock()

			// First 5 polls succeed (covering all 5 interleaved agencies); next 4 fail to exercise errStreak >= 3 and exponential backoff.
			if n <= 5 {
				_, _ = fmt.Fprintf(w, `[{"idLinea":%s,"trayectos":{"Centre":[{"minutos":"04 min 00 s","real":"S"}]}}]`, lineID)
				if n == 5 {
					// Advance clock past 60s cache TTL and 2m error-log window before error phase.
					clockUnix.Add(180)
				}
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			if n >= 9 {
				signalOnce.Do(func() { close(doneSignal) })
			}
		}))
		defer srv.Close()

		movGapJitterMaxMs = 0
		movBackoffMin = 1 * time.Millisecond
		movBackoffMax = 4 * time.Millisecond
		movNapStartupDelay = 1 * time.Millisecond
		movNapHubPollStep = 2 * time.Millisecond

		movLive.Store(&movPoller{
			baseURL: srv.URL,
			client:  srv.Client(),
			guard:   newUpstreamBackoff(),
			minGap:  time.Millisecond,
			preds:   map[[3]int]movPrediction{},
		})

		stop := startMovNapLivePoller()
		select {
		case <-doneSignal:
		case <-time.After(4 * time.Second):
			stop()
			t.Fatalf("startMovNapLivePoller did not complete 9 polls in time (got %d)", reqCount.Load())
		}

		// Inspect fleet snapshot and state BEFORE stop() clears movNapFleetLive.
		snap := movNapFleetLive.Load()
		if snap == nil || len(snap.vehicles) == 0 {
			stop()
			t.Fatalf("expected rebuilt movNapFleetLive snapshot with vehicles, got %+v", snap)
		}
		movNapObsState.mu.Lock()
		_, staleStillPresent := movNapObsState.byStp["STALE_STOP"]
		obsCount := len(movNapObsState.byStp)
		movNapObsState.mu.Unlock()
		if staleStillPresent {
			stop()
			t.Fatalf("expected >20m STALE_STOP to be expired from movNapObsState")
		}
		if obsCount < 4 {
			stop()
			t.Fatalf("expected >=4 fresh hub observations in movNapObsState, got %d", obsCount)
		}

		lleidaObsState.mu.Lock()
		_, hasLleidaObs := lleidaObsState.byStp["5001"]
		lleidaObsState.mu.Unlock()
		if !hasLleidaObs {
			stop()
			t.Fatalf("expected Lleida hub 5001 to be forwarded into lleidaObsState")
		}

		stop()
		if movNapFleetLive.Load() != nil {
			t.Fatalf("expected stop() to clear movNapFleetLive")
		}

		reqMu.Lock()
		allPolled := append([]string(nil), polledStops...)
		first5 := append([]string(nil), polledStops[:5]...)
		reqMu.Unlock()
		for _, s := range allPolled {
			if s == "9999" {
				t.Fatalf("expected zero polls for retired moventis_valles hub 9999, got %v", allPolled)
			}
		}
		seen := map[string]bool{}
		for _, s := range first5 {
			seen[s] = true
		}
		if len(seen) < 5 || !seen["4001"] || !seen["5001"] {
			t.Fatalf("expected interleaved polling across Sarfa, Costa, TCC, Sarbus (4001), and Lleida (5001) in first 5 polls, got %v", first5)
		}
	})
}

func TestMovSarbusHubSelectionExcludesTADAndValldoreix(t *testing.T) {
	op := &rtCatalogOp{
		AgencyID: movSarbusAgencyID,
		Mode:     "bus",
		Profiles: map[string]*rtLineProfile{},
	}
	// Add 10 regular Vallès/Sant Cugat routes on distinct stops to verify maxHubs=8 cap.
	for i := 1; i <= 10; i++ {
		code := fmt.Sprintf("B%d", i)
		op.Lines = append(op.Lines, rtRoute{Code: code, Name: "Vallès " + code, RouteIDs: []string{fmt.Sprintf("%d", 100+i)}})
		op.Profiles[code] = &rtLineProfile{
			Code: code,
			Directions: []rtLineDirection{{
				DirectionID: 0,
				Stops: []rtLineStop{
					{ID: fmt.Sprintf("REG_%02d_A", i), Name: "Orig"},
					{ID: fmt.Sprintf("REG_%02d_M", i), Name: "Mid"},
					{ID: fmt.Sprintf("REG_%02d_Z", i), Name: "Dest"},
				},
			}},
		}
	}
	// Add TAD on-demand and Valldoreix non-live routes that share a single high-degree stop
	// to prove they are excluded even if they would otherwise win greedy set-cover.
	excluded := []struct {
		code     string
		name     string
		routeID  string
		onDemand bool
	}{
		{"TAD LP", "TRANSPORT A DEMANDA LES PLANES", "701", true},
		{"TAD CT", "TRANSPORT A DEMANDA CAN TRABAL", "702", true},
		{"Línia V1", "VALLDOREIX V1", "711", false},
		{"Línia V2", "VALLDOREIX V2", "712", false},
		{"Línia V3", "VALLDOREIX V3", "713", false},
		{"Línia V4.2", "VALLDOREIX V4.2", "714", false},
	}
	for _, ex := range excluded {
		op.Lines = append(op.Lines, rtRoute{Code: ex.code, Name: ex.name, RouteIDs: []string{ex.routeID}})
		op.Profiles[ex.code] = &rtLineProfile{
			Code:              ex.code,
			IsOnDemandService: ex.onDemand,
			Directions: []rtLineDirection{{
				DirectionID: 0,
				Stops: []rtLineStop{
					{ID: "EX_START", Name: "Ex Start"},
					{ID: "EX_HUB_HIGH_DEGREE", Name: "Excluded Hub"},
					{ID: "EX_END", Name: "Ex End"},
				},
			}},
		}
	}

	hubs := movNapPickHubStops(movSarbusAgencyID, op, movNapLiveCfgs[movSarbusAgencyID].maxHubs)
	if len(hubs) != 8 {
		t.Fatalf("expected exactly 8 moventis_sarbus hubs, got %d (%+v)", len(hubs), hubs)
	}
	for _, h := range hubs {
		if h.stopID == "EX_HUB_HIGH_DEGREE" || strings.HasPrefix(h.stopID, "EX_") {
			t.Fatalf("expected TAD and Valldoreix routes to be excluded from hub selection, got %+v", h)
		}
	}
}

func TestMovNapPerAgencyObsMaxAgeAndReadTimeAging(t *testing.T) {
	prev := movNapFleetLive.Swap(nil)
	t.Cleanup(func() { movNapFleetLive.Store(prev) })

	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	mkVeh := func(id, agencyID string, lat, lon, etaSec float64) estimatedBusRecord {
		o := O(
			"id", id,
			"agencyId", agencyID,
			"lat", lat, "lon", lon,
			"isEstimated", true, "isRealTime", false,
			"nextStopEtaSec", etaSec,
			"predictionAgeSec", 0.0,
		)
		return newEstimatedBusRecord(o, t0, etaSec, true, movNapLiveCfgs[agencyID].obsMaxAge)
	}
	snap := &movNapFleetSnap{
		at: t0,
		vehicles: []estimatedBusRecord{
			mkVeh("costa_short", movCostaAgencyID, 41.67, 2.79, 120),   // 14m maxAge, 120s ETA -> drops past +150s
			mkVeh("costa_long", movCostaAgencyID, 41.68, 2.80, 1500),   // 14m maxAge -> drops past +14m
			mkVeh("valles_long", movVallesAgencyID, 41.55, 2.11, 1500), // 16m maxAge -> drops past +16m
			mkVeh("sarfa_long", movSarfaAgencyID, 41.98, 2.82, 1500),   // 18m maxAge -> drops past +18m
		},
	}
	movNapFleetLive.Store(snap)

	// Concurrent readers under -race must never mutate shared base objects.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(offset int) {
			defer wg.Done()
			ts := t0.Add(time.Duration(offset*60) * time.Second)
			_ = movNapAllVehicles(ts, nil)
			_ = movNapVehicleCounts(ts, nil)
		}(i)
	}
	wg.Wait()
	if snap.vehicles[0].base.Num("predictionAgeSec") != 0 || snap.vehicles[1].base.Num("nextStopEtaSec") != 1500 {
		t.Fatal("shared movNapFleetSnap base *Obj was mutated by concurrent readers")
	}

	checks := []struct {
		offset   time.Duration
		wantIDs  []string
		wantAge  float64
		wantEta0 float64
	}{
		{2 * time.Minute, []string{"costa_short", "costa_long", "valles_long", "sarfa_long"}, 120, 0},
		{3 * time.Minute, []string{"costa_long", "valles_long", "sarfa_long"}, 180, 1320},
		{15 * time.Minute, []string{"valles_long", "sarfa_long"}, 900, 600},
		{17 * time.Minute, []string{"sarfa_long"}, 1020, 480},
		{19 * time.Minute, nil, 0, 0},
	}
	for _, tc := range checks {
		ts := t0.Add(tc.offset)
		got := movNapAllVehicles(ts, nil)
		if len(got) != len(tc.wantIDs) {
			t.Fatalf("at +%v: got %d vehicles, want %d (%v)", tc.offset, len(got), len(tc.wantIDs), tc.wantIDs)
		}
		for i, wantID := range tc.wantIDs {
			o := got[i].(*Obj)
			if o.Str("id") != wantID {
				t.Errorf("at +%v idx %d: id=%q want %q", tc.offset, i, o.Str("id"), wantID)
			}
			if o.Num("predictionAgeSec") != tc.wantAge {
				t.Errorf("at +%v %s: predictionAgeSec=%v want %v", tc.offset, wantID, o.Num("predictionAgeSec"), tc.wantAge)
			}
		}
		if len(got) > 0 && got[0].(*Obj).Num("nextStopEtaSec") != tc.wantEta0 {
			t.Errorf("at +%v first nextStopEtaSec=%v want %v", tc.offset, got[0].(*Obj).Num("nextStopEtaSec"), tc.wantEta0)
		}
		if c := movNapVehicleCounts(ts, nil); c != legacyCountSlice(got) {
			t.Fatalf("at +%v: movNapVehicleCounts=%+v want %+v", tc.offset, c, legacyCountSlice(got))
		}
	}
}

func TestMovNapLiveDeparturesMonotonicCountdown(t *testing.T) {
	resetMovNapStopCache(t)
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")

	prevCat, hadCat := rtCatalog.Load(movSarfaAgencyID)
	t.Cleanup(func() {
		if hadCat {
			rtCatalog.Store(movSarfaAgencyID, prevCat)
		} else {
			rtCatalog.Delete(movSarfaAgencyID)
		}
	})
	rtCatalog.Store(movSarfaAgencyID, &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Lines:    []rtRoute{{Code: "1", RouteIDs: []string{"73"}}},
		Profiles: map[string]*rtLineProfile{"1": {Code: "1"}},
	})

	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	stop := rtLineStop{ID: "10545", Name: "Girona Estació", Lat: 41.979, Lon: 2.817}
	movNapStopCache.mu.Lock()
	movNapStopCache.entries["10545"] = movNapStopCacheEntry{
		at: t0,
		arrivals: []movNapArrival{
			{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 15, RealTime: true},  // elapsed past -30s at +50s
			{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 360, RealTime: true}, // 6 min at t0 -> 5 min at +50s
		},
	}
	movNapStopCache.mu.Unlock()

	ctx := context.Background()
	res0 := movNapLiveDepartures(ctx, movSarfaAgencyID, stop, "1", "0", t0)
	res50 := movNapLiveDepartures(ctx, movSarfaAgencyID, stop, "1", "0", t0.Add(50*time.Second))
	if res0 == nil || res50 == nil {
		t.Fatalf("expected non-nil MovNap departures: res0=%v res50=%v", res0, res50)
	}
	d0 := res0.Arr("departures")
	d50 := res50.Arr("departures")
	if len(d0) != 2 || len(d50) != 1 {
		t.Fatalf("expected 2 departures at t0 and 1 at +50s, got %d and %d", len(d0), len(d50))
	}
	if d0[1].(*Obj).Str("expectedIso") != d50[0].(*Obj).Str("expectedIso") {
		t.Errorf("expectedIso drifted: t0=%q t50=%q", d0[1].(*Obj).Str("expectedIso"), d50[0].(*Obj).Str("expectedIso"))
	}
	if d0[1].(*Obj).Num("minutesAway") != 6 || d50[0].(*Obj).Num("minutesAway") != 5 {
		t.Errorf("minutesAway = (%v -> %v), want (6 -> 5)", d0[1].(*Obj).Num("minutesAway"), d50[0].(*Obj).Num("minutesAway"))
	}
}

func TestMovNapLineMapsAndParseStopTimesEdgeCases(t *testing.T) {
	t.Run("movNapLineMaps_nil_empty_code_and_invalid_route_ids", func(t *testing.T) {
		byID, byCode := movNapLineMaps(nil)
		if len(byID) != 0 || len(byCode) != 0 {
			t.Fatalf("nil op: got byID=%v byCode=%v, want empty", byID, byCode)
		}

		op := &rtCatalogOp{
			Lines: []rtRoute{
				{Code: "", RouteIDs: []string{"73"}},
				{Code: "L1", RouteIDs: []string{"abc", "0", "-5", " 101 ", "102"}},
			},
		}
		byID, byCode = movNapLineMaps(op)
		if len(byID) != 2 || byID[101] != "L1" || byID[102] != "L1" {
			t.Fatalf("unexpected byID: %v", byID)
		}
		if byCode["L1"] != 101 {
			t.Fatalf("expected first valid movID 101 for L1, got %v", byCode)
		}
	})

	t.Run("parseMovNapStopTimes_edge_cases", func(t *testing.T) {
		if _, err := parseMovNapStopTimes([]byte(`{not-json`)); err == nil {
			t.Fatalf("expected error for malformed JSON")
		}

		// String-encoded idLinea, invalid idLinea (<=0), malformed trayectos shapes,
		// out-of-range ETA (>7200s) and unparseable minutos are handled cleanly.
		body := []byte(`[
			{"idLinea": " 73 ", "trayectos": {
				"DEST_VALID": [
					{"minutos": "05 min 00 s", "real": "S"},
					{"minutos": "150 min 00 s", "real": "S"},
					{"minutos": "invalid-eta", "real": "S"},
					"not-an-object"
				],
				"DEST_BAD_LIST": "not-a-slice"
			}},
			{"idLinea": 0, "trayectos": {"ZERO": [{"minutos": "02 min 00 s", "real": "S"}]}},
			{"idLinea": "not-num", "trayectos": {"NAN": [{"minutos": "02 min 00 s", "real": "S"}]}},
			{"idLinea": 74, "trayectos": ["not-a-map"]}
		]`)
		arr, err := parseMovNapStopTimes(body)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(arr) != 1 || arr[0].MovLineID != 73 || arr[0].Headsign != "DEST_VALID" || arr[0].EtaSec != 300 || !arr[0].RealTime {
			t.Fatalf("unexpected parsed arrivals: %+v", arr)
		}

		// Arrival-level "A" throttle sentinels on minutos and real fields.
		sentinelCases := []struct {
			name string
			body string
		}{
			{"minutos_sentinel", `[{"idLinea": 73, "trayectos": {"DEST": [{"minutos": "A", "real": "S"}]}}]`},
			{"real_sentinel", `[{"idLinea": "73", "trayectos": {"DEST": [{"minutos": "04 min 00 s", "real": "a"}]}}]`},
		}
		for _, sc := range sentinelCases {
			t.Run(sc.name, func(t *testing.T) {
				if _, err := parseMovNapStopTimes([]byte(sc.body)); err != errMovThrottled {
					t.Fatalf("%s: expected errMovThrottled, got %v", sc.name, err)
				}
			})
		}
	})
}

func TestFetchMovNapStopTimesRollbackAndHTTPErrors(t *testing.T) {
	resetMovNapStopCache(t)
	prevLive := movLive.Swap(nil)
	t.Cleanup(func() { movLive.Store(prevLive) })
	upstreamGuard.resetAll()
	t.Cleanup(upstreamGuard.resetAll)

	now := time.Date(2026, 10, 7, 10, 0, 0, 0, madrid)

	t.Run("canceled_wait_rolls_back_slot_to_prevSlot", func(t *testing.T) {
		resetMovNapStopCache(t)
		var calls atomic.Int32
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return movResp(http.StatusOK, `[]`, nil), nil
		}))

		prevSlot := time.Now().Add(120 * time.Millisecond)
		movNapStopCache.mu.Lock()
		movNapStopCache.interactiveUntil = prevSlot
		movNapStopCache.mu.Unlock()

		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(15 * time.Millisecond)
			cancel()
		}()

		if _, _, ok := fetchMovNapStopTimes(ctx, "SYN_ROLLBACK", 73, true, now); ok {
			t.Fatalf("expected ok=false when context is canceled during rate-limit wait")
		}
		movNapStopCache.mu.Lock()
		gotSlot := movNapStopCache.interactiveUntil
		movNapStopCache.mu.Unlock()
		if !gotSlot.Equal(prevSlot) {
			t.Fatalf("expected interactiveUntil rollback to %v, got %v", prevSlot, gotSlot)
		}
		if calls.Load() != 0 {
			t.Fatalf("expected 0 HTTP calls on canceled wait, got %d", calls.Load())
		}
	})

	t.Run("bad_request_transport_non200_and_body_read_errors", func(t *testing.T) {
		// Control character in stopID causes http.NewRequestWithContext to fail cleanly.
		resetMovNapStopCache(t)
		upstreamGuard.resetAll()
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "SYN\x7fBAD", 73, true, now); ok {
			t.Fatalf("expected ok=false on invalid request URL")
		}

		// Transport failure with fresh upstreamGuard.
		resetMovNapStopCache(t)
		upstreamGuard.resetAll()
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, errors.New("simulated transport failure")
		}))
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "SYN_TRANS", 73, true, now); ok {
			t.Fatalf("expected ok=false on transport failure")
		}

		// Non-200 non-retryable HTTP status (404).
		resetMovNapStopCache(t)
		upstreamGuard.resetAll()
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusNotFound, "not found", nil), nil
		}))
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "SYN_404", 73, true, now); ok {
			t.Fatalf("expected ok=false on 404 status")
		}

		// Body read failure on HTTP 200.
		resetMovNapStopCache(t)
		upstreamGuard.resetAll()
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       movErrReadCloser{},
			}, nil
		}))
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "SYN_READERR", 73, true, now); ok {
			t.Fatalf("expected ok=false on body read failure")
		}
	})
}

func TestMovNapSarbusExclusionsEstimateClampAndHubEdges(t *testing.T) {
	now := time.Date(2026, 10, 7, 10, 0, 0, 0, madrid)

	t.Run("sarbus_non_live_exclusion_and_empty_fetch_in_departures", func(t *testing.T) {
		t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
		resetMovNapStopCache(t)
		prevLive := movLive.Swap(nil)
		t.Cleanup(func() { movLive.Store(prevLive) })
		upstreamGuard.resetAll()
		t.Cleanup(upstreamGuard.resetAll)

		prevSarbus, hadSarbus := rtCatalog.Load(movSarbusAgencyID)
		t.Cleanup(func() {
			if hadSarbus {
				rtCatalog.Store(movSarbusAgencyID, prevSarbus)
			} else {
				rtCatalog.Delete(movSarbusAgencyID)
			}
		})

		rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{
			AgencyID: movSarbusAgencyID,
			Mode:     "bus",
			Lines: []rtRoute{
				{Code: "Línia V1", RouteIDs: []string{"711"}},
				{Code: "TAD LP", RouteIDs: []string{"701"}},
				{Code: "B1", RouteIDs: []string{"101"}},
			},
			Profiles: map[string]*rtLineProfile{
				"Línia V1": {Code: "Línia V1"},
				"TAD LP":   {Code: "TAD LP", IsOnDemandService: true},
				"B1":       {Code: "B1"},
			},
		})

		var calls atomic.Int32
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return movResp(http.StatusOK, `[]`, nil), nil
		}))

		stop := rtLineStop{ID: "SYN_SARBUS_1", Name: "Synthetic Stop", Lat: 41.480, Lon: 2.090}
		if got := movNapLiveDepartures(context.Background(), movSarbusAgencyID, stop, "Línia V1", "0", now); got != nil {
			t.Fatalf("expected nil for Valldoreix non-live route, got %+v", got)
		}
		if got := movNapLiveDepartures(context.Background(), movSarbusAgencyID, stop, "TAD LP", "0", now); got != nil {
			t.Fatalf("expected nil for Sarbus on-demand TAD route, got %+v", got)
		}
		if calls.Load() != 0 {
			t.Fatalf("expected 0 HTTP calls for excluded Sarbus routes, got %d", calls.Load())
		}

		// Live Sarbus route receiving empty arrivals returns nil.
		if got := movNapLiveDepartures(context.Background(), movSarbusAgencyID, stop, "B1", "0", now); got != nil {
			t.Fatalf("expected nil for empty arrivals response, got %+v", got)
		}
		if calls.Load() != 1 {
			t.Fatalf("expected 1 HTTP call for live Sarbus route B1, got %d", calls.Load())
		}
	})

	t.Run("negative_remSec_clamped_to_zero_in_estimate", func(t *testing.T) {
		cfg := movNapLiveCfgs[movSarfaAgencyID]
		route := rtRoute{Code: "S1", Name: "Synthetic Route", Color: "#FF6B00", TextColor: "#FFFFFF"}
		prof := &rtLineProfile{
			Code: "S1",
			Directions: []rtLineDirection{{
				DirectionID: 0,
				Headsign:    "Dest",
				Stops: []rtLineStop{
					{ID: "SYN_0", Name: "Origin", Lat: 41.900, Lon: 2.800},
					{ID: "SYN_1", Name: "Target", Lat: 41.905, Lon: 2.810},
				},
			}},
		}
		// EtaSec=10, ageSec=25 -> remSec = -15 (in [-30, 0)) -> clamped to 0, STOPPED_AT.
		obs := map[string]movNapHubObs{
			"SYN_1": {
				stopID:   "SYN_1",
				at:       now.Add(-25 * time.Second),
				arrivals: []movNapArrival{{MovLineID: 73, EtaSec: 10, RealTime: true}},
			},
		}
		buses := movNapEstimateLineBuses(cfg, route, 73, prof, "0", obs, now)
		if len(buses) != 1 {
			t.Fatalf("expected 1 estimated bus with clamped negative remSec, got %d", len(buses))
		}
		if buses[0].Str("currentStatus") != "STOPPED_AT" || buses[0].Num("nextStopEtaSec") != 0 {
			t.Fatalf("expected STOPPED_AT with nextStopEtaSec=0, got status=%q eta=%v", buses[0].Str("currentStatus"), buses[0].Num("nextStopEtaSec"))
		}
	})

	t.Run("movNapPickHubStops_edge_cases", func(t *testing.T) {
		if hubs := movNapPickHubStops(movSarfaAgencyID, nil, 5); hubs != nil {
			t.Fatalf("nil op: got %+v, want nil", hubs)
		}
		if hubs := movNapPickHubStops(movSarfaAgencyID, &rtCatalogOp{}, 5); hubs != nil {
			t.Fatalf("nil Profiles: got %+v, want nil", hubs)
		}
		if hubs := movNapPickHubStops(movSarfaAgencyID, &rtCatalogOp{Profiles: map[string]*rtLineProfile{}}, 0); hubs != nil {
			t.Fatalf("maxHubs=0: got %+v, want nil", hubs)
		}

		// Mix of: invalid RouteID (skipped), empty stop ID (skipped), and route with no valid stop IDs (triggers bestStop == "" break).
		op := &rtCatalogOp{
			AgencyID: movSarfaAgencyID,
			Lines: []rtRoute{
				{Code: "BAD_ID", RouteIDs: []string{"not-num"}},
				{Code: "EMPTY_STOPS", RouteIDs: []string{"201"}},
				{Code: "VALID", RouteIDs: []string{"202"}},
			},
			Profiles: map[string]*rtLineProfile{
				"BAD_ID": {
					Code:       "BAD_ID",
					Directions: []rtLineDirection{{DirectionID: 0, Stops: []rtLineStop{{ID: "S_BAD", Name: "Bad"}}}},
				},
				"EMPTY_STOPS": {
					Code:       "EMPTY_STOPS",
					Directions: []rtLineDirection{{DirectionID: 0, Stops: []rtLineStop{{ID: "", Name: "Blank"}}}},
				},
				"VALID": {
					Code: "VALID",
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Stops: []rtLineStop{
							{ID: "SYN_START", Name: "Start"},
							{ID: "", Name: "Blank Mid"},
							{ID: "SYN_MID", Name: "Mid"},
							{ID: "SYN_END", Name: "End"},
						},
					}},
				},
			},
		}
		hubs := movNapPickHubStops(movSarfaAgencyID, op, 5)
		if len(hubs) != 1 || hubs[0].stopID != "SYN_MID" || hubs[0].movLineID != 202 {
			t.Fatalf("expected single hub SYN_MID (movLineID=202), got %+v", hubs)
		}
	})
}

func TestStartMovNapLivePollerGuardsAndPanicRecovery(t *testing.T) {
	prevStartup := movNapStartupDelay
	prevStep := movNapHubPollStep
	prevNowFn := movNapNow
	prevLive := movLive.Load()
	prevFleet := movNapFleetLive.Load()
	prevHTTP := movHTTP
	prevJitter := movGapJitterMaxMs
	prevBMin, prevBMax := movBackoffMin, movBackoffMax

	allAgencies := []string{movSarfaAgencyID, movCostaAgencyID, movTccAgencyID, movSarbusAgencyID, movVallesAgencyID, movLleidaAgencyID}
	prevCatalog := map[string]any{}
	for _, agID := range allAgencies {
		if v, ok := rtCatalog.Load(agID); ok {
			prevCatalog[agID] = v
		}
		rtCatalog.Delete(agID)
	}

	t.Cleanup(func() {
		movNapStartupDelay = prevStartup
		movNapHubPollStep = prevStep
		movNapNow = prevNowFn
		movLive.Store(prevLive)
		movNapFleetLive.Store(prevFleet)
		movHTTP = prevHTTP
		movGapJitterMaxMs = prevJitter
		movBackoffMin = prevBMin
		movBackoffMax = prevBMax
		upstreamGuard.resetAll()
		for _, agID := range allAgencies {
			if v, ok := prevCatalog[agID]; ok {
				rtCatalog.Store(agID, v)
			} else {
				rtCatalog.Delete(agID)
			}
		}
		movNapObsState.mu.Lock()
		movNapObsState.byStp = map[string]movNapHubObs{}
		movNapObsState.mu.Unlock()
		movNapStopCache.mu.Lock()
		movNapStopCache.entries = map[string]movNapStopCacheEntry{}
		movNapStopCache.until = time.Time{}
		movNapStopCache.interactiveUntil = time.Time{}
		movNapStopCache.throttledUntil = time.Time{}
		movNapStopCache.mu.Unlock()
	})

	t.Run("stop_during_startup_delay", func(t *testing.T) {
		t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
		t.Setenv("ARRIBO_MOVENTIS_VALLES", "0")
		movNapStartupDelay = 5 * time.Second
		movNapHubPollStep = 5 * time.Second
		start := time.Now()
		stop := startMovNapLivePoller()
		stop()
		if time.Since(start) > time.Second {
			t.Fatalf("expected stop() during startup delay to return promptly, took %v", time.Since(start))
		}
	})

	t.Run("non_realtime_skip_sarbus_exclusion_and_panic_recovery", func(t *testing.T) {
		t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
		t.Setenv("ARRIBO_MOVENTIS_VALLES", "0")
		upstreamGuard.resetAll()

		// Only load moventis_sarbus so missing agencies (Sarfa/Costa/TCC) are skipped cleanly.
		// Include a live route (B1), a Sarbus non-live Valldoreix route (Línia V1), and a nil-profile route (NOPROF).
		rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{
			AgencyID: movSarbusAgencyID,
			Mode:     "bus",
			Lines: []rtRoute{
				{Code: "B1", Name: "Live Sarbus", RouteIDs: []string{"24"}},
				{Code: "Línia V1", Name: "Valldoreix Non-Live", RouteIDs: []string{"711"}},
				{Code: "NOPROF", Name: "No Profile", RouteIDs: []string{"712"}},
			},
			Profiles: map[string]*rtLineProfile{
				"B1": {
					Code: "B1",
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Headsign:    "Centre",
						Stops: []rtLineStop{
							{ID: "SYN_SB_0", Name: "Orig", Lat: 41.470, Lon: 2.080},
							{ID: "SYN_SB_1", Name: "Hub", Lat: 41.475, Lon: 2.085},
							{ID: "SYN_SB_2", Name: "End", Lat: 41.480, Lon: 2.090},
						},
					}},
				},
				"Línia V1": {
					Code: "Línia V1",
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Headsign:    "Valldoreix",
						Stops: []rtLineStop{
							{ID: "SYN_SB_0", Name: "Orig", Lat: 41.470, Lon: 2.080},
							{ID: "SYN_SB_1", Name: "Hub", Lat: 41.475, Lon: 2.085},
						},
					}},
				},
			},
		})

		baseNow := time.Date(2026, 12, 16, 11, 0, 0, 0, madrid)
		var nowCalls atomic.Int32
		movNapNow = func() time.Time {
			// First call panics inside recoverRun("MoventisNAP", ...) to exercise errStreak++ recovery.
			if nowCalls.Add(1) == 1 {
				panic("simulated poller panic")
			}
			return baseNow
		}

		// Response includes:
		// - non-realtime arrival (real="N") -> skipped in delay scoring
		// - unknown MovLineID (9999) -> skipped in delay scoring
		// - two realtime arrivals for line 24 -> second hits scoredLine[code] duplicate skip
		// - realtime arrival for excluded Valldoreix line 711 -> excluded during fleet rebuild
		const respBody = `[
			{"idLinea": 24, "trayectos": {"Centre": [
				{"minutos": "03 min 00 s", "real": "N"},
				{"minutos": "04 min 00 s", "real": "S"},
				{"minutos": "08 min 00 s", "real": "S"}
			]}},
			{"idLinea": 9999, "trayectos": {"Unknown": [{"minutos": "05 min 00 s", "real": "S"}]}},
			{"idLinea": 711, "trayectos": {"Valldoreix": [{"minutos": "04 min 00 s", "real": "S"}]}}
		]`

		doneSignal := make(chan struct{})
		var signalOnce sync.Once
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(respBody))
			signalOnce.Do(func() { close(doneSignal) })
		}))
		defer srv.Close()

		movGapJitterMaxMs = 0
		movBackoffMin = 1 * time.Millisecond
		movBackoffMax = 4 * time.Millisecond
		movNapStartupDelay = 1 * time.Millisecond
		movNapHubPollStep = 2 * time.Millisecond
		movLive.Store(&movPoller{
			baseURL: srv.URL,
			client:  srv.Client(),
			guard:   newUpstreamBackoff(),
			minGap:  time.Millisecond,
			preds:   map[[3]int]movPrediction{},
		})

		stop := startMovNapLivePoller()
		select {
		case <-doneSignal:
		case <-time.After(3 * time.Second):
			stop()
			t.Fatalf("poller did not recover from panic and complete a poll in time")
		}

		// Wait briefly for snapshot store after HTTP response returns.
		deadline := time.Now().Add(time.Second)
		var snap *movNapFleetSnap
		for time.Now().Before(deadline) {
			if s := movNapFleetLive.Load(); s != nil && len(s.vehicles) > 0 {
				snap = s
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		stop()

		if nowCalls.Load() < 2 {
			t.Fatalf("expected panic on first movNapNow call followed by recovery, got %d calls", nowCalls.Load())
		}
		if snap == nil || len(snap.vehicles) == 0 {
			t.Fatalf("expected fleet snapshot after panic recovery, got %+v", snap)
		}
		for _, v := range snap.vehicles {
			if v.base != nil && v.base.Str("lineCode") == "Línia V1" {
				t.Fatalf("expected Sarbus non-live Valldoreix route to be excluded from fleet snapshot, got %+v", v)
			}
		}
	})
}

type movErrReadCloser struct{}

func (movErrReadCloser) Read([]byte) (int, error) { return 0, errors.New("simulated body read error") }
func (movErrReadCloser) Close() error             { return nil }

func TestMovNapLiveDeparturesDirectionResolution(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	resetMovNapStopCache(t)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	prevCat, hadPrev := rtCatalog.Load(movSarfaAgencyID)
	t.Cleanup(func() {
		if hadPrev {
			rtCatalog.Store(movSarfaAgencyID, prevCat)
		} else {
			rtCatalog.Delete(movSarfaAgencyID)
		}
	})

	// Shared mid-stop 10545 and shared terminal 10999 (final stop of dir 0, origin of dir 1).
	registerSyntheticBusTimetable(t, movSarfaAgencyID, []syntheticGTFSTrip{
		{RouteCode: "1", DirectionID: 0, Headsign: "Palafrugell", StopID: "10545", DepartHHMM: "10:10:00"},
		{RouteCode: "1", DirectionID: 1, Headsign: "Girona", StopID: "10545", DepartHHMM: "10:20:00"},
		{RouteCode: "1", DirectionID: 0, Headsign: "Palafrugell", StopID: "10999", DepartHHMM: "10:15:00"},
		{RouteCode: "1", DirectionID: 1, Headsign: "Girona", StopID: "10999", DepartHHMM: "10:25:00"},
	})

	rtCatalog.Store(movSarfaAgencyID, &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{RouteIDs: []string{"73"}, Code: "1", Name: "Girona - Palafrugell"}},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Code: "1",
				Directions: []rtLineDirection{
					{
						DirectionID: 0,
						Headsign:    "Palafrugell",
						Stops: []rtLineStop{
							{ID: "10001", Name: "Girona Estació", Lat: 41.979, Lon: 2.817},
							{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129},
							{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
						},
					},
					{
						DirectionID: 1,
						Headsign:    "Girona",
						Stops: []rtLineStop{
							{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
							{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129},
							{ID: "10001", Name: "Girona Estació", Lat: 41.979, Lon: 2.817},
						},
					},
				},
			},
		},
	})

	now := time.Date(2026, 10, 7, 10, 0, 0, 0, madrid)
	sharedStop := rtLineStop{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129}
	termStop := rtLineStop{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163}

	movNapStopCache.mu.Lock()
	movNapStopCache.entries[sharedStop.ID] = movNapStopCacheEntry{
		at: now,
		arrivals: []movNapArrival{
			{MovLineID: 73, Headsign: "GIRONA - PALAFRUGELL", EtaSec: 780, RealTime: true},  // 10:13 -> dir 0 (+3m vs 10:10)
			{MovLineID: 73, Headsign: "PALAFRUGELL - GIRONA", EtaSec: 1080, RealTime: true}, // 10:18 -> dir 1 (-2m vs 10:20)
			{MovLineID: 73, Headsign: "", EtaSec: 900, RealTime: true},                      // ambiguous -> excluded
		},
	}
	movNapStopCache.entries[termStop.ID] = movNapStopCacheEntry{
		at: now,
		arrivals: []movNapArrival{
			{MovLineID: 73, Headsign: "GIRONA - PALAFRUGELL", EtaSec: 900, RealTime: true},  // dir 0 terminating (drop-only)
			{MovLineID: 73, Headsign: "PALAFRUGELL - GIRONA", EtaSec: 1500, RealTime: true}, // dir 1 boarding
		},
	}
	movNapStopCache.mu.Unlock()

	// Requesting direction "0" filters out dir 1 and ambiguous arrivals, matches dir 0 GTFS (+3m vs 10:10), stamps "0".
	out0 := movNapLiveDepartures(context.Background(), movSarfaAgencyID, sharedStop, "1", "0", now)
	if out0 == nil {
		t.Fatal("expected non-nil dir 0 departures")
	}
	deps0 := out0.Arr("departures")
	if len(deps0) != 1 {
		t.Fatalf("dir 0: expected 1 departure, got %d (%s)", len(deps0), toJSON(deps0))
	}
	d0 := deps0[0].(*Obj)
	if d0.Str("direction") != "0" || d0.Str("scheduledTime") != "10:10" || d0.Num("delayMins") != 3 {
		t.Fatalf("dir 0 mismatch: %s", toJSON(d0))
	}

	// Requesting direction "1" filters out dir 0 and ambiguous arrivals, matches dir 1 GTFS (-2m vs 10:20), stamps "1".
	out1 := movNapLiveDepartures(context.Background(), movSarfaAgencyID, sharedStop, "1", "1", now)
	if out1 == nil {
		t.Fatal("expected non-nil dir 1 departures")
	}
	deps1 := out1.Arr("departures")
	if len(deps1) != 1 {
		t.Fatalf("dir 1: expected 1 departure, got %d (%s)", len(deps1), toJSON(deps1))
	}
	d1 := deps1[0].(*Obj)
	if d1.Str("direction") != "1" || d1.Str("scheduledTime") != "10:20" || d1.Num("delayMins") != -2 {
		t.Fatalf("dir 1 mismatch: %s", toJSON(d1))
	}

	// Requesting "both" keeps both resolved directions, scores each against its own GTFS direction, stamps "0" and "1".
	outBoth := movNapLiveDepartures(context.Background(), movSarfaAgencyID, sharedStop, "1", "both", now)
	if outBoth == nil {
		t.Fatal("expected non-nil both departures")
	}
	depsBoth := outBoth.Arr("departures")
	if len(depsBoth) != 2 {
		t.Fatalf("both: expected 2 departures, got %d (%s)", len(depsBoth), toJSON(depsBoth))
	}
	b0, b1 := depsBoth[0].(*Obj), depsBoth[1].(*Obj)
	if b0.Str("direction") != "0" || b0.Str("scheduledTime") != "10:10" || b0.Num("delayMins") != 3 {
		t.Fatalf("both[0] mismatch: %s", toJSON(b0))
	}
	if b1.Str("direction") != "1" || b1.Str("scheduledTime") != "10:20" || b1.Num("delayMins") != -2 {
		t.Fatalf("both[1] mismatch: %s", toJSON(b1))
	}

	// At shared terminal 10999, "both" and "" suppress drop-off-only dir 0 arrivals and keep boardable dir 1.
	for _, reqDir := range []string{"both", ""} {
		outTerm := movNapLiveDepartures(context.Background(), movSarfaAgencyID, termStop, "1", reqDir, now)
		if outTerm == nil {
			t.Fatalf("term %q: expected non-nil departures", reqDir)
		}
		termDeps := outTerm.Arr("departures")
		if len(termDeps) != 1 || termDeps[0].(*Obj).Str("direction") != "1" {
			t.Fatalf("term %q: expected only boardable dir 1, got %s", reqDir, toJSON(termDeps))
		}
	}

	// Only ambiguous or opposite-direction arrivals -> nil so caller falls back to GTFS timetable.
	movNapStopCache.mu.Lock()
	movNapStopCache.entries[sharedStop.ID] = movNapStopCacheEntry{
		at: now,
		arrivals: []movNapArrival{
			{MovLineID: 73, Headsign: "PALAFRUGELL - GIRONA", EtaSec: 600, RealTime: true},
			{MovLineID: 73, Headsign: "", EtaSec: 900, RealTime: true},
		},
	}
	movNapStopCache.mu.Unlock()
	if fb := movNapLiveDepartures(context.Background(), movSarfaAgencyID, sharedStop, "1", "0", now); fb != nil {
		t.Fatalf("expected nil GTFS fallback when no unambiguous dir 0 arrival exists, got %s", toJSON(fb))
	}
}

func TestMovNapEstimateLineBusRecordsSharedHubNoGhosts(t *testing.T) {
	cfg := movNapLiveCfgs[movSarfaAgencyID]
	now := time.Date(2026, 10, 7, 10, 0, 0, 0, madrid)
	route := rtRoute{Code: "1", Name: "Girona - Palafrugell"}
	prof := &rtLineProfile{
		Code: "1",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Palafrugell",
				Stops: []rtLineStop{
					{ID: "G0", Name: "Girona", Lat: 41.970, Lon: 2.820},
					{ID: "HUB", Name: "Palamós", Lat: 41.970, Lon: 2.840},
					{ID: "P0", Name: "Palafrugell", Lat: 41.970, Lon: 2.860},
				},
			},
			{
				DirectionID: 1,
				Headsign:    "Girona",
				Stops: []rtLineStop{
					{ID: "P0", Name: "Palafrugell", Lat: 41.970, Lon: 2.860},
					{ID: "HUB", Name: "Palamós", Lat: 41.970, Lon: 2.840},
					{ID: "G0", Name: "Girona", Lat: 41.970, Lon: 2.820},
				},
			},
		},
	}

	obs := map[string]movNapHubObs{
		"HUB": {
			stopID: "HUB",
			at:     now,
			arrivals: []movNapArrival{
				{MovLineID: 73, Headsign: "GIRONA - PALAFRUGELL", EtaSec: 180, RealTime: true},
				{MovLineID: 73, Headsign: "", EtaSec: 240, RealTime: true},
				{MovLineID: 73, Headsign: "FIGUERES", EtaSec: 300, RealTime: true},
			},
		},
	}

	recs := movNapEstimateLineBusRecords(cfg, route, 73, prof, "both", obs, now)
	if len(recs) != 1 {
		t.Fatalf("expected 1 vehicle in dir 0 and 0 opposite-direction ghosts, got %d", len(recs))
	}
	if recs[0].base.Str("direction") != "0" || recs[0].base.Str("destination") != "Palafrugell" {
		t.Fatalf("unexpected vehicle: %s", toJSON(recs[0].base))
	}
	if dir1Recs := movNapEstimateLineBusRecords(cfg, route, 73, prof, "1", obs, now); len(dir1Recs) != 0 {
		t.Fatalf("expected 0 vehicles for opposite dir 1, got %d", len(dir1Recs))
	}
}

func TestStartMovNapLivePollerDirectionScopedDelays(t *testing.T) {
	resetMovNapStopCache(t)
	resetLiveDelaysForAgency(t, movSarfaAgencyID)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	prevLive := movLive.Load()
	prevNow := movNapNow
	prevStartup := movNapStartupDelay
	prevStep := movNapHubPollStep
	prevJitter := movGapJitterMaxMs
	prevFleet := movNapFleetLive.Load()
	prevCatalog := map[string]any{}
	allAgencies := append(append([]string{}, movNapLiveOrder...), movVallesAgencyID, movLleidaAgencyID)
	for _, agID := range allAgencies {
		if v, ok := rtCatalog.Load(agID); ok {
			prevCatalog[agID] = v
		}
		rtCatalog.Delete(agID)
	}
	t.Cleanup(func() {
		movLive.Store(prevLive)
		movNapNow = prevNow
		movNapStartupDelay = prevStartup
		movNapHubPollStep = prevStep
		movGapJitterMaxMs = prevJitter
		movNapFleetLive.Store(prevFleet)
		for _, agID := range allAgencies {
			if v, ok := prevCatalog[agID]; ok {
				rtCatalog.Store(agID, v)
			} else {
				rtCatalog.Delete(agID)
			}
		}
		movNapObsState.mu.Lock()
		movNapObsState.byStp = map[string]movNapHubObs{}
		movNapObsState.mu.Unlock()
	})

	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "0")

	baseNow := time.Date(2026, 12, 16, 11, 0, 0, 0, madrid)
	movNapNow = func() time.Time { return baseNow }

	// Distinct schedules per direction at shared hub stop 10545:
	// dir 0: 11:10, dir 1: 11:20.
	registerSyntheticBusTimetable(t, movSarfaAgencyID, []syntheticGTFSTrip{
		{RouteCode: "1", DirectionID: 0, Headsign: "Palafrugell", StopID: "10545", DepartHHMM: "11:10:00"},
		{RouteCode: "1", DirectionID: 1, Headsign: "Girona", StopID: "10545", DepartHHMM: "11:20:00"},
	})

	rtCatalog.Store(movSarfaAgencyID, &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "1", Name: "Girona - Palafrugell", RouteIDs: []string{"73"}}},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Code: "1",
				Directions: []rtLineDirection{
					{
						DirectionID: 0,
						Headsign:    "Palafrugell",
						Stops: []rtLineStop{
							{ID: "10001", Name: "Girona", Lat: 41.970, Lon: 2.820},
							{ID: "10545", Name: "Palamós Hub", Lat: 41.848, Lon: 3.129},
							{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
						},
					},
					{
						DirectionID: 1,
						Headsign:    "Girona",
						Stops: []rtLineStop{
							{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
							{ID: "10545", Name: "Palamós Hub", Lat: 41.848, Lon: 3.129},
							{ID: "10001", Name: "Girona", Lat: 41.970, Lon: 2.820},
						},
					},
				},
			},
		},
	})

	// Hub response includes:
	// - dir 0 arrival #1 at +14m (11:14 -> +4m vs 11:10)
	// - dir 0 arrival #2 at +17m (deduplicated per line+dir)
	// - dir 1 arrival at +18m (11:18 -> -2m vs 11:20)
	// - ambiguous arrival ("") at +11m (must be skipped, never recorded with dir=-1)
	const hubBody = `[{"idLinea":73,"trayectos":{
		"GIRONA - PALAFRUGELL":[{"minutos":"14 min 00 s","real":"S"},{"minutos":"17 min 00 s","real":"S"}],
		"PALAFRUGELL - GIRONA":[{"minutos":"18 min 00 s","real":"S"}],
		"":[{"minutos":"11 min 00 s","real":"S"}]
	}}]`

	polled := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(hubBody))
		select {
		case polled <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()

	movGapJitterMaxMs = 0
	movNapStartupDelay = 1 * time.Millisecond
	movNapHubPollStep = 50 * time.Millisecond
	movLive.Store(&movPoller{
		baseURL: srv.URL,
		client:  srv.Client(),
		guard:   newUpstreamBackoff(),
		minGap:  time.Millisecond,
		preds:   map[[3]int]movPrediction{},
	})

	stop := startMovNapLivePoller()
	select {
	case <-polled:
	case <-time.After(3 * time.Second):
		stop()
		t.Fatal("startMovNapLivePoller did not poll hub in time")
	}

	deadline := time.Now().Add(2 * time.Second)
	var samples []liveDelaySample
	for time.Now().Before(deadline) {
		samples = snapshotLiveDelaySamples(movSarfaAgencyID)
		if len(samples) >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()

	if len(samples) != 2 {
		t.Fatalf("expected 2 direction-scoped delay samples (dir 0 + dir 1, skipping ambiguous), got %d: %+v", len(samples), samples)
	}
	byTrip := map[string]liveDelaySample{}
	for _, s := range samples {
		byTrip[s.TripKey] = s
	}
	keyDir0 := fmt.Sprintf("1\x00%d\x0010545", time.Date(2026, 12, 16, 11, 10, 0, 0, madrid).Unix())
	keyDir1 := fmt.Sprintf("1\x00%d\x0010545", time.Date(2026, 12, 16, 11, 20, 0, 0, madrid).Unix())
	if s0, ok := byTrip[keyDir0]; !ok || s0.DelayMins != 4 {
		t.Errorf("dir 0 sample = %+v (ok=%v), want tripKey=%q delay=+4", s0, ok, keyDir0)
	}
	if s1, ok := byTrip[keyDir1]; !ok || s1.DelayMins != -2 {
		t.Errorf("dir 1 sample = %+v (ok=%v), want tripKey=%q delay=-2", s1, ok, keyDir1)
	}
}
