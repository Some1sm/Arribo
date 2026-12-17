package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseMovDuration(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"19 min 54 s", 19*60 + 54, true},
		{"01 h 00 min 54 s", 3654, true},
		{"45 s", 45, true},
		{"Imminent", 0, true},
		{"< 1 min", 0, true},
		{"", 0, false},
		{"A", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseMovDuration(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseMovDuration(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseLleidaStopTimes(t *testing.T) {
	t.Parallel()
	body := []byte(`[
		{"idLinea":129,"desc_linea":"1 - INTERIOR","trayectos":{"ESTACIO":[{"minutos":"5 min 30 s","real":"S"}]}},
		{"idLinea":132,"desc_linea":"4 - PARDINYES","trayectos":{"MARIOLA":[{"minutos":"12 min 00 s","real":"N"},{"minutos":"01 h 00 min 10 s","real":"S"}]}}
	]`)
	arr, err := parseLleidaStopTimes(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(arr) != 3 {
		t.Fatalf("got %d arrivals, want 3", len(arr))
	}
	if arr[0].LineCode != "1" || !arr[0].RealTime || arr[0].EtaSec != 330 {
		t.Errorf("arr[0] = %+v", arr[0])
	}

	throttled := []byte(`[{"idLinea":"A","trayectos":{"A":[{"minutos":"A","real":"A"}]}}]`)
	if _, err := parseLleidaStopTimes(throttled); err != errMovThrottled {
		t.Errorf("throttled err = %v, want errMovThrottled", err)
	}
}

func TestLleidaEstimateAndHubPick(t *testing.T) {
	t.Parallel()
	op := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "1", Name: "Interior", Color: "#007a5a"},
			{Code: "4", Name: "Pardinyes", Color: "#0055aa"},
		},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Code: "1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Estació",
					Stops: []rtLineStop{
						{ID: "10001", Name: "Start", Lat: 41.610, Lon: 0.620},
						{ID: "10380", Name: "Universitat", Lat: 41.615, Lon: 0.623},
						{ID: "10002", Name: "End", Lat: 41.620, Lon: 0.626},
					},
				}},
			},
			"4": {
				Code: "4",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Mariola",
					Stops: []rtLineStop{
						{ID: "10003", Name: "Start4", Lat: 41.611, Lon: 0.619},
						{ID: "10380", Name: "Universitat", Lat: 41.615, Lon: 0.623},
						{ID: "10004", Name: "End4", Lat: 41.621, Lon: 0.627},
					},
				}},
			},
		},
	}
	hubs := lleidaPickHubStops(op)
	if len(hubs) != 1 || hubs[0].stopID != "10380" {
		t.Fatalf("expected single shared hub 10380, got %+v", hubs)
	}
	now := time.Now()
	obs := map[string]lleidaHubObs{
		"10380": {
			stopID: "10380",
			at:     now.Add(-30 * time.Second),
			arrivals: []lleidaArrival{
				{LineCode: "1", Headsign: "Estació", EtaSec: 180, RealTime: true},
				{LineCode: "1", Headsign: "Estació", EtaSec: 900, RealTime: false}, // timetable ignored
			},
		},
	}
	buses := lleidaEstimateLineBuses(op.Lines[0], op.Profiles["1"], "both", obs, now)
	if len(buses) != 1 {
		t.Fatalf("expected 1 estimated Lleida bus, got %d", len(buses))
	}
	if buses[0].Str("agencyId") != movLleidaAgencyID || buses[0].Str("lineRef") != "moventis_lleida:1" {
		t.Errorf("unexpected bus metadata: agencyId=%q lineRef=%q", buses[0].Str("agencyId"), buses[0].Str("lineRef"))
	}
	if buses[0].Get("isEstimated") != true || buses[0].Get("isRealTime") != false {
		t.Errorf("expected isEstimated=true isRealTime=false")
	}
}

func TestEmtTarragonaSourceGate(t *testing.T) {
	t.Setenv("ARRIBO_TARRAGONA", "0")
	t.Setenv("NAP_API_KEY", "testkey")
	if _, ok := emtTarragonaSource(); ok {
		t.Fatal("expected emtTarragonaSource disabled when ARRIBO_TARRAGONA=0")
	}
	t.Setenv("ARRIBO_TARRAGONA", "1")
	src, ok := emtTarragonaSource()
	if !ok || src.AgencyID != emtTarragonaAgencyID || !src.noHistory {
		t.Fatalf("unexpected emtTarragonaSource: ok=%v src=%+v", ok, src)
	}
}

func TestBuildRailRoutesJSON(t *testing.T) {
	t.Parallel()
	op := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "1", Name: "Interior", Color: "#007a5a"}},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Code: "1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Geometry:    [][2]float64{{41.61, 0.62}, {41.62, 0.63}},
				}},
			},
		},
	}
	raw := string(buildRailRoutesJSON([]operatorInfo{movLleidaOperator}, []*rtCatalogOp{op}))
	if len(raw) < 40 || raw == "{}" {
		t.Fatalf("buildRailRoutesJSON returned empty/invalid payload: %s", raw)
	}
	if !containsAll(raw, `"success":true`, `"lines":[`, `"lineRef":"moventis_lleida:1"`, `"path":[[41.61,0.62],[41.62,0.63]]`) {
		t.Fatalf("unexpected rail-routes JSON: %s", raw)
	}
	// Verify gzipBytes produces valid compressed output for large payloads.
	big := make([]byte, 4096)
	for i := range big {
		big[i] = byte('a' + (i % 26))
	}
	gz := gzipBytes(big)
	if len(gz) == 0 || len(gz) >= len(big) {
		t.Fatalf("expected compressed gzipBytes < %d, got %d", len(big), len(gz))
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func resetLleidaStateForTest(t *testing.T) {
	t.Helper()
	backoffKey := "lleida:" + upstreamHostKey(movBase)
	clearState := func() {
		lleidaStopCache.mu.Lock()
		lleidaStopCache.entries = map[string]lleidaStopCacheEntry{}
		lleidaStopCache.until = time.Time{}
		lleidaStopCache.interactiveUntil = time.Time{}
		lleidaStopCache.throttledUntil = time.Time{}
		lleidaStopCache.mu.Unlock()
		lleidaObsState.mu.Lock()
		lleidaObsState.byStp = map[string]lleidaHubObs{}
		lleidaObsState.mu.Unlock()
		lleidaFleetLive.Store(nil)
		upstreamGuard.reset(backoffKey)
	}
	prevMovLive := movLive.Swap(nil)
	prevCatalog, hadCatalog := rtCatalog.Load(movLleidaAgencyID)
	clearState()
	t.Cleanup(func() {
		movLive.Store(prevMovLive)
		if hadCatalog {
			rtCatalog.Store(movLleidaAgencyID, prevCatalog)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
		clearState()
	})
}

func resetLleidaPacingSlot() {
	lleidaStopCache.mu.Lock()
	lleidaStopCache.until = time.Time{}
	lleidaStopCache.interactiveUntil = time.Time{}
	lleidaStopCache.throttledUntil = time.Time{}
	lleidaStopCache.mu.Unlock()
}

func TestFetchLleidaStopTimesFaultsAndCache(t *testing.T) {
	resetLleidaStateForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 11, 0, 0, 0, madrid)
	backoffKey := "lleida:" + upstreamHostKey(movBase)

	var calls atomic.Int32
	var handler func(*http.Request) (*http.Response, error)
	swapMovHTTP(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return handler(r)
	}))

	// 1. Invalid inputs make 0 HTTP calls.
	if arr, _, ok := fetchLleidaStopTimes(ctx, "", 129, true, now); ok || len(arr) != 0 {
		t.Fatalf("empty stopID = (%v, %v), want (nil, false)", arr, ok)
	}
	if arr, _, ok := fetchLleidaStopTimes(ctx, "10380", 0, true, now); ok || len(arr) != 0 {
		t.Fatalf("non-positive movLineID = (%v, %v), want (nil, false)", arr, ok)
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls for invalid args, got %d", calls.Load())
	}

	// 2. HTTP 200 happy path, cache hit, and re-fetch after lleidaCacheTTL.
	okBody := `[{"idLinea":129,"trayectos":{"ESTACIO":[{"minutos":"4 min 30 s","real":"S"}]}}]`
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(okBody)),
		}, nil
	}
	arr, at, ok := fetchLleidaStopTimes(ctx, "10380", 129, true, now)
	if !ok || len(arr) != 1 || arr[0].LineCode != "1" || arr[0].EtaSec != 270 || !at.Equal(now) {
		t.Fatalf("HTTP 200 = (%+v, %v, %v)", arr, at, ok)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 HTTP call, got %d", calls.Load())
	}
	// Cache hit within TTL.
	arr2, _, ok2 := fetchLleidaStopTimes(ctx, "10380", 129, true, now.Add(20*time.Second))
	if !ok2 || len(arr2) != 1 || calls.Load() != 1 {
		t.Fatalf("expected cache hit (ok=%v len=%d calls=%d)", ok2, len(arr2), calls.Load())
	}
	// Post-TTL re-fetch.
	resetLleidaPacingSlot()
	if _, _, ok3 := fetchLleidaStopTimes(ctx, "10380", 129, true, now.Add(lleidaCacheTTL+time.Second)); !ok3 || calls.Load() != 2 {
		t.Fatalf("expected post-TTL re-fetch (ok=%v calls=%d)", ok3, calls.Load())
	}

	// 3. Retryable HTTP 429 with Retry-After activates upstreamGuard cooldown.
	calls.Store(0)
	resetLleidaPacingSlot()
	handler = func(r *http.Request) (*http.Response, error) {
		h := make(http.Header)
		h.Set("Retry-After", "45")
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader("too many requests")),
		}, nil
	}
	if _, _, ok := fetchLleidaStopTimes(ctx, "10381", 129, true, now); ok {
		t.Fatal("expected false on HTTP 429")
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 429")
	}
	// Cooldown suppresses subsequent request.
	resetLleidaPacingSlot()
	if _, _, ok := fetchLleidaStopTimes(ctx, "10382", 129, true, now); ok {
		t.Fatal("expected false during cooldown")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected cooldown to block 2nd HTTP call, got %d", calls.Load())
	}
	upstreamGuard.reset(backoffKey)

	// 4. Retryable HTTP 503 also sets cooldown.
	resetLleidaPacingSlot()
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("unavailable")),
		}, nil
	}
	if _, _, ok := fetchLleidaStopTimes(ctx, "10383", 129, true, now); ok {
		t.Fatal("expected false on HTTP 503")
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 503")
	}
	upstreamGuard.reset(backoffKey)

	// 5. Non-retryable HTTP 404 returns false without setting cooldown.
	resetLleidaPacingSlot()
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("not found")),
		}, nil
	}
	if _, _, ok := fetchLleidaStopTimes(ctx, "10384", 129, true, now); ok {
		t.Fatal("expected false on HTTP 404")
	}
	if upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("did not expect cooldown after non-retryable HTTP 404")
	}

	// 6. Transport error returns false.
	resetLleidaPacingSlot()
	handler = func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("synthetic connection reset")
	}
	if _, _, ok := fetchLleidaStopTimes(ctx, "10385", 129, true, now); ok {
		t.Fatal("expected false on transport error")
	}

	// 7. Malformed JSON returns false.
	resetLleidaPacingSlot()
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`not-json`)),
		}, nil
	}
	if _, _, ok := fetchLleidaStopTimes(ctx, "10386", 129, true, now); ok {
		t.Fatal("expected false on malformed JSON")
	}

	// 8. errMovThrottled placeholder "A" returns false and notifies movLive when present.
	resetLleidaPacingSlot()
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`[{"idLinea":"A","trayectos":{"A":[{"minutos":"A","real":"A"}]}}]`)),
		}, nil
	}
	if _, _, ok := fetchLleidaStopTimes(ctx, "10387", 129, true, now); ok {
		t.Fatal("expected false on errMovThrottled placeholder")
	}
	// With movLive active, errMovThrottled calls p.throttled() and increments stats.Throttled + backoff.
	mp := &movPoller{guard: newUpstreamBackoff()}
	movLive.Store(mp)
	if _, _, ok := fetchLleidaStopTimes(ctx, "10388", 129, true, now); ok {
		t.Fatal("expected false on movLive errMovThrottled placeholder")
	}
	mp.mu.Lock()
	throttledCount := mp.stats.Throttled
	backoffDur := mp.backoff
	mp.mu.Unlock()
	if throttledCount != 1 || backoffDur < movBackoffMin {
		t.Errorf("expected movLive.throttled() to record throttle (count=%d backoff=%v)", throttledCount, backoffDur)
	}
	movLive.Store(nil)

	// 9. Cache eviction at lleidaCacheMax (expired first, then oldest fresh).
	lleidaStopCache.mu.Lock()
	lleidaStopCache.entries = make(map[string]lleidaStopCacheEntry, lleidaCacheMax)
	for i := 0; i < lleidaCacheMax; i++ {
		ts := now.Add(-time.Duration(lleidaCacheMax-i) * time.Millisecond)
		if i == 0 {
			ts = now.Add(-lleidaCacheTTL - time.Minute)
		}
		lleidaStopCache.entries[fmt.Sprintf("S%d", i)] = lleidaStopCacheEntry{at: ts}
	}
	lleidaStopCache.until = time.Time{}
	lleidaStopCache.interactiveUntil = time.Time{}
	lleidaStopCache.throttledUntil = time.Time{}
	lleidaStopCache.mu.Unlock()

	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(okBody)),
		}, nil
	}
	if _, _, ok := fetchLleidaStopTimes(ctx, "NEW1", 129, true, now); !ok {
		t.Fatal("expected eviction insert 1 to succeed")
	}
	lleidaStopCache.mu.Lock()
	_, expiredPresent := lleidaStopCache.entries["S0"]
	lleidaStopCache.until = time.Time{}
	lleidaStopCache.interactiveUntil = time.Time{}
	lleidaStopCache.throttledUntil = time.Time{}
	lleidaStopCache.mu.Unlock()
	if expiredPresent {
		t.Error("expected expired entry S0 evicted")
	}
	if _, _, ok := fetchLleidaStopTimes(ctx, "NEW2", 129, true, now); !ok {
		t.Fatal("expected eviction insert 2 to succeed")
	}
	lleidaStopCache.mu.Lock()
	_, oldestPresent := lleidaStopCache.entries["S1"]
	cacheLen := len(lleidaStopCache.entries)
	lleidaStopCache.mu.Unlock()
	if oldestPresent {
		t.Error("expected oldest fresh entry S1 evicted")
	}
	if cacheLen > lleidaCacheMax {
		t.Errorf("cache len %d > lleidaCacheMax %d", cacheLen, lleidaCacheMax)
	}
}

func TestLleidaLiveDeparturesAndFallback(t *testing.T) {
	resetLleidaStateForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 11, 15, 0, 0, madrid)
	stop := rtLineStop{ID: "10380", Name: "Universitat", Lat: 41.615, Lon: 0.623}

	var calls atomic.Int32
	status := http.StatusOK
	body := `[{"idLinea":129,"trayectos":{"ESTACIO":[{"minutos":"9 min 00 s","real":"N"},{"minutos":"3 min 00 s","real":"S"}]}}]`
	swapMovHTTP(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{
			StatusCode: status,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	}))

	// Env gate disabled -> nil.
	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")
	if got := lleidaLiveDepartures(ctx, stop, "1", "0", now); got != nil {
		t.Fatalf("expected nil when ARRIBO_MOVENTIS_ALL=0, got %s", toJSON(got))
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls when disabled, got %d", calls.Load())
	}

	// Enabled with live arrival -> returns sorted departures.
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	if got := lleidaLiveDepartures(ctx, stop, "UNKNOWN", "0", now); got != nil {
		t.Fatalf("expected nil for unknown line code, got %s", toJSON(got))
	}
	got := lleidaLiveDepartures(ctx, stop, "1", "0", now)
	if got == nil {
		t.Fatal("expected live Lleida departures, got nil")
	}
	if got.Str("source") != "moventis_lleida_unofficial" || got.Str("attribution") != lleidaAttribution {
		t.Errorf("unexpected response metadata: %s", toJSON(got))
	}
	deps := got.Arr("departures")
	if len(deps) != 2 || deps[0].(*Obj).Num("minutesAway") != 3 || deps[0].(*Obj).Get("isRealTime") != true {
		t.Errorf("unexpected sorted departures: %s", toJSON(deps))
	}

	// Scheduled-only ("real":"N") returns nil so caller falls back to GTFS timetable.
	resetLleidaPacingSlot()
	stop2 := rtLineStop{ID: "10381", Name: "Estació", Lat: 41.620, Lon: 0.626}
	body = `[{"idLinea":129,"trayectos":{"ESTACIO":[{"minutos":"9 min 00 s","real":"N"}]}}]`
	if fallback := lleidaLiveDepartures(ctx, stop2, "1", "0", now); fallback != nil {
		t.Fatalf("expected nil fallback when no real-time arrivals, got %s", toJSON(fallback))
	}

	// Upstream HTTP 500 returns nil fallback.
	resetLleidaPacingSlot()
	stop3 := rtLineStop{ID: "10382", Name: "Pardinyes", Lat: 41.622, Lon: 0.630}
	status = http.StatusInternalServerError
	if fallback := lleidaLiveDepartures(ctx, stop3, "1", "0", now); fallback != nil {
		t.Fatalf("expected nil fallback on HTTP 500, got %s", toJSON(fallback))
	}
}

func TestLleidaIngestExternalHubObsAndBusLineBuses(t *testing.T) {
	resetLleidaStateForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 11, 30, 0, 0, madrid)

	op := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "1", Name: "Interior", Color: "#007a5a"},
			{Code: "120", Name: "Lleida - Alcarràs", Color: "#0055aa"},
		},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Code: "1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Estació",
					Stops: []rtLineStop{
						{ID: "10001", Name: "Start", Lat: 41.610, Lon: 0.620},
						{ID: "10380", Name: "Universitat", Lat: 41.615, Lon: 0.623},
						{ID: "10002", Name: "End", Lat: 41.620, Lon: 0.626},
					},
				}},
			},
			"120": {
				Code: "120",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Alcarràs",
					Stops: []rtLineStop{
						{ID: "20001", Name: "Lleida Estació", Lat: 41.620, Lon: 0.632},
						{ID: "20002", Name: "Ronda", Lat: 41.612, Lon: 0.618},
						{ID: "20003", Name: "Alcarràs", Lat: 41.564, Lon: 0.524},
					},
				}},
			},
		},
	}
	rtCatalog.Store(movLleidaAgencyID, op)

	// 1. lleidaIngestExternalHubObs: empty stopID is a no-op; valid obs updates fleet and prunes stale obs.
	lleidaIngestExternalHubObs("", now, nil, now)
	if got := lleidaAllVehicles(now, nil); got != nil {
		t.Fatalf("expected nil fleet after empty stopID ingest, got %v", got)
	}
	lleidaObsState.mu.Lock()
	lleidaObsState.byStp["STALE_STOP"] = lleidaHubObs{stopID: "STALE_STOP", at: now.Add(-lleidaObsMaxAge - time.Minute)}
	lleidaObsState.mu.Unlock()

	lleidaIngestExternalHubObs("20002", now, []movNapArrival{
		{MovLineID: 178, Headsign: "Alcarràs", EtaSec: 120, RealTime: true}, // 178 -> line "120"
		{MovLineID: 99999, Headsign: "Unknown", EtaSec: 60, RealTime: true},
	}, now)

	lleidaObsState.mu.Lock()
	_, staleStillThere := lleidaObsState.byStp["STALE_STOP"]
	lleidaObsState.mu.Unlock()
	if staleStillThere {
		t.Error("expected STALE_STOP to be pruned by lleidaIngestExternalHubObs")
	}

	all := lleidaAllVehicles(now, nil)
	if len(all) != 1 || all[0].(*Obj).Str("lineCode") != "120" {
		t.Fatalf("expected 1 interurban Lleida vehicle for line 120, got %v", all)
	}
	missBox := &trainBox{minLat: 42.0, maxLat: 42.5, minLon: 2.0, maxLon: 2.5}
	if filtered := lleidaAllVehicles(now, missBox); len(filtered) != 0 {
		t.Fatalf("expected 0 vehicles outside bbox, got %d", len(filtered))
	}
	if stale := lleidaAllVehicles(now.Add(lleidaObsMaxAge+time.Minute), nil); stale != nil {
		t.Fatalf("expected nil when fleet snapshot is stale, got %v", stale)
	}

	// 2. lleidaBusLineBuses: env gate, interactive mid-route fallback, hub reuse, and error fallback.
	var calls atomic.Int32
	status := http.StatusOK
	swapMovHTTP(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if status != http.StatusOK {
			return &http.Response{
				StatusCode: status,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("error")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`[{"idLinea":129,"trayectos":{"Estació":[{"minutos":"3 min 00 s","real":"S"}]}}]`)),
		}, nil
	}))

	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")
	if got := lleidaBusLineBuses(ctx, op, "1", "0", now); len(got) != 0 {
		t.Fatalf("expected empty when disabled, got %d", len(got))
	}

	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	if got := lleidaBusLineBuses(ctx, nil, "1", "0", now); len(got) != 0 {
		t.Fatalf("expected empty for nil op, got %d", len(got))
	}
	if got := lleidaBusLineBuses(ctx, op, "UNKNOWN", "0", now); len(got) != 0 {
		t.Fatalf("expected empty for unknown line, got %d", len(got))
	}

	// No observation yet for line "1" -> fetches mid-route stop 10380 interactively and stores in lleidaObsState.
	buses := lleidaBusLineBuses(ctx, op, "1", "0", now)
	if len(buses) != 1 || calls.Load() != 1 {
		t.Fatalf("interactive mid-route fallback: len=%d calls=%d, want 1, 1", len(buses), calls.Load())
	}
	// Second call reuses lleidaObsState without any HTTP request.
	buses2 := lleidaBusLineBuses(ctx, op, "1", "0", now.Add(5*time.Second))
	if len(buses2) != 1 || calls.Load() != 1 {
		t.Fatalf("expected reuse of hub obs (len=%d calls=%d)", len(buses2), calls.Load())
	}

	// Clear obs + cache and inject HTTP 503 -> clean empty fallback.
	lleidaObsState.mu.Lock()
	lleidaObsState.byStp = map[string]lleidaHubObs{}
	lleidaObsState.mu.Unlock()
	lleidaStopCache.mu.Lock()
	lleidaStopCache.entries = map[string]lleidaStopCacheEntry{}
	lleidaStopCache.until = time.Time{}
	lleidaStopCache.interactiveUntil = time.Time{}
	lleidaStopCache.throttledUntil = time.Time{}
	lleidaStopCache.mu.Unlock()
	status = http.StatusServiceUnavailable
	if got := lleidaBusLineBuses(ctx, op, "1", "0", now); len(got) != 0 {
		t.Fatalf("expected empty fallback on HTTP 503, got %d", len(got))
	}
}

func TestLleidaBusLineBusesDirectionFilterAndStandalonePacing(t *testing.T) {
	resetLleidaStateForTest(t)
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)

	makeTwoDirOp := func(dir1MidID string) *rtCatalogOp {
		return &rtCatalogOp{
			AgencyID: movLleidaAgencyID,
			Lines: []rtRoute{
				{Code: "1", RouteIDs: []string{"129"}, Color: "#E30613", TextColor: "#FFFFFF"},
			},
			Profiles: map[string]*rtLineProfile{
				"1": {
					Directions: []rtLineDirection{
						{
							DirectionID: 0,
							Headsign:    "Estació",
							Stops: []rtLineStop{
								{ID: "10379", Name: "Start 0", Lat: 41.610, Lon: 0.620},
								{ID: "10380", Name: "Mid 0", Lat: 41.615, Lon: 0.625},
								{ID: "10381", Name: "End 0", Lat: 41.620, Lon: 0.630},
							},
						},
						{
							DirectionID: 1,
							Headsign:    "Centre",
							Stops: []rtLineStop{
								{ID: "20379", Name: "Start 1", Lat: 41.620, Lon: 0.630},
								{ID: dir1MidID, Name: "Mid 1", Lat: 41.615, Lon: 0.625},
								{ID: "20381", Name: "End 1", Lat: 41.610, Lon: 0.620},
							},
						},
					},
				},
			},
		}
	}

	const okBody = `[{"idLinea":129,"trayectos":{"Estació":[{"minutos":"3 min 00 s","real":"S"}]}}]`

	t.Run("single_direction_fetches_only_requested_direction", func(t *testing.T) {
		resetLleidaStateForTest(t)
		var mu sync.Mutex
		var paths []string
		swapMovHTTP(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			paths = append(paths, r.URL.Path)
			mu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(okBody)),
			}, nil
		}))

		buses := lleidaBusLineBuses(context.Background(), makeTwoDirOp("20380"), "1", "0", now)
		if len(buses) != 1 {
			t.Fatalf("single direction: got %d buses, want 1", len(buses))
		}
		if len(paths) != 1 || !strings.Contains(paths[0], "/10380/") {
			t.Fatalf("single direction should fetch only dir 0 stop 10380, got paths=%v", paths)
		}
	})

	t.Run("both_deduplicates_shared_mid_stop", func(t *testing.T) {
		resetLleidaStateForTest(t)
		var calls atomic.Int32
		swapMovHTTP(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(okBody)),
			}, nil
		}))

		buses := lleidaBusLineBuses(context.Background(), makeTwoDirOp("10380"), "1", "both", now)
		if len(buses) != 2 {
			t.Fatalf("shared mid-stop both: got %d buses, want 2", len(buses))
		}
		if calls.Load() != 1 {
			t.Fatalf("shared mid-stop should be deduplicated to 1 HTTP call, got %d", calls.Load())
		}
	})

	t.Run("both_concurrent_standalone_pacing_completes_under_5s_timeout", func(t *testing.T) {
		resetLleidaStateForTest(t)
		var calls atomic.Int32
		swapMovHTTP(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			time.Sleep(250 * time.Millisecond)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(okBody)),
			}, nil
		}))

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		start := time.Now()
		buses := lleidaBusLineBuses(ctx, makeTwoDirOp("20380"), "1", "both", now)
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

	t.Run("interactive_vs_background_pacing_and_deadline_non_poisoning", func(t *testing.T) {
		resetLleidaStateForTest(t)
		var calls atomic.Int32
		swapMovHTTP(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(okBody)),
			}, nil
		}))

		// Background call advances until by movMinGap and leaves interactiveUntil untouched.
		beforeBG := time.Now()
		if _, _, ok := fetchLleidaStopTimes(context.Background(), "30001", 129, false, now); !ok {
			t.Fatal("background fetch failed")
		}
		lleidaStopCache.mu.Lock()
		bgUntil := lleidaStopCache.until
		intUntilAfterBG := lleidaStopCache.interactiveUntil
		lleidaStopCache.mu.Unlock()
		if bgUntil.Before(beforeBG.Add(movMinGap)) {
			t.Fatalf("background fetch did not advance until by movMinGap: %v", bgUntil)
		}
		if !intUntilAfterBG.IsZero() {
			t.Fatalf("background fetch should not touch interactiveUntil: %v", intUntilAfterBG)
		}

		// Interactive call advances interactiveUntil by movInteractiveGap and leaves until untouched.
		beforeInt := time.Now()
		if _, _, ok := fetchLleidaStopTimes(context.Background(), "30002", 129, true, now); !ok {
			t.Fatal("interactive fetch failed")
		}
		lleidaStopCache.mu.Lock()
		bgUntilAfterInt := lleidaStopCache.until
		intUntil := lleidaStopCache.interactiveUntil
		lleidaStopCache.mu.Unlock()
		if !bgUntilAfterInt.Equal(bgUntil) {
			t.Fatalf("interactive fetch should not modify until: got %v want %v", bgUntilAfterInt, bgUntil)
		}
		if intUntil.Before(beforeInt.Add(movInteractiveGap)) || intUntil.After(beforeInt.Add(movInteractiveGap+time.Second)) {
			t.Fatalf("interactive fetch did not advance interactiveUntil by movInteractiveGap: delta=%v", intUntil.Sub(beforeInt))
		}

		// Tight deadline shorter than remaining interactive wait rejects immediately without advancing slot.
		tightCtx, tightCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer tightCancel()
		t0 := time.Now()
		if _, _, ok := fetchLleidaStopTimes(tightCtx, "30003", 129, true, now); ok {
			t.Fatal("expected false when wait exceeds ctx.Deadline()")
		}
		if d := time.Since(t0); d > 50*time.Millisecond {
			t.Fatalf("tight deadline should return immediately, took %v", d)
		}
		lleidaStopCache.mu.Lock()
		gotInt := lleidaStopCache.interactiveUntil
		lleidaStopCache.mu.Unlock()
		if !gotInt.Equal(intUntil) {
			t.Fatalf("tight deadline poisoned interactiveUntil: got %v want %v", gotInt, intUntil)
		}
		if calls.Load() != 2 {
			t.Fatalf("expected 2 HTTP calls total, got %d", calls.Load())
		}
	})

	t.Run("placeholder_throttle_blocks_interactive_until_expiry", func(t *testing.T) {
		resetLleidaStateForTest(t)
		var calls atomic.Int32
		swapMovHTTP(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`[{"idLinea":"A","trayectos":{"A":[{"minutos":"A","real":"A"}]}}]`)),
			}, nil
		}))

		if _, _, ok := fetchLleidaStopTimes(context.Background(), "40001", 129, true, now); ok {
			t.Fatal("placeholder should return ok=false")
		}
		if _, _, ok := fetchLleidaStopTimes(context.Background(), "40002", 129, true, now); ok {
			t.Fatal("interactive call should be blocked while throttledUntil is active")
		}
		if calls.Load() != 1 {
			t.Fatalf("throttledUntil should prevent 2nd HTTP call, got %d", calls.Load())
		}
	})
}
