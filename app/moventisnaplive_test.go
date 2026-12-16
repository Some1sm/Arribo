package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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
	movNapStopCache.entries = map[string]movNapStopCacheEntry{}
	movNapStopCache.until = time.Time{}
	movNapStopCache.mu.Unlock()
	t.Cleanup(func() {
		movNapStopCache.mu.Lock()
		movNapStopCache.entries = prevEntries
		movNapStopCache.until = prevUntil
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

		// Standalone HTTP 200 advances movNapStopCache.until by movMinGap.
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusOK, napValidBody, nil), nil
		}))
		before := time.Now()
		arr, _, ok := fetchMovNapStopTimes(context.Background(), "30001", 73, true, now)
		if !ok || len(arr) != 1 {
			t.Fatalf("standalone 200: ok=%v arr=%+v", ok, arr)
		}
		movNapStopCache.mu.Lock()
		untilAfter200 := movNapStopCache.until
		movNapStopCache.mu.Unlock()
		if untilAfter200.Before(before.Add(movMinGap)) {
			t.Fatalf("standalone 200 did not advance until: %v", untilAfter200)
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
				movNapStopCache.mu.Unlock()
				if d < tc.wantMinWait || d > tc.wantMaxWait {
					t.Fatalf("429 until delta=%v not in [%v, %v]", d, tc.wantMinWait, tc.wantMaxWait)
				}
			})
		}

		// Non-200 status, transport error, and invalid JSON all return false.
		movNapStopCache.mu.Lock()
		movNapStopCache.until = time.Time{}
		movNapStopCache.mu.Unlock()
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusInternalServerError, "err", nil), nil
		}))
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "32001", 73, true, now); ok {
			t.Fatalf("500 should return ok=false")
		}

		movNapStopCache.mu.Lock()
		movNapStopCache.until = time.Time{}
		movNapStopCache.mu.Unlock()
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, errors.New("network down")
		}))
		if _, _, ok := fetchMovNapStopTimes(context.Background(), "32002", 73, true, now); ok {
			t.Fatalf("transport error should return ok=false")
		}

		movNapStopCache.mu.Lock()
		movNapStopCache.until = time.Time{}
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
