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
					Stops: []*rtLineStop{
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
					Stops: []*rtLineStop{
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
	raw := string(buildRailRoutesJSONMode([]operatorInfo{movLleidaOperator}, []*rtCatalogOp{op}, false))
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
					Stops: []*rtLineStop{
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
					Stops: []*rtLineStop{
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

type syntheticGTFSTrip struct {
	RouteCode   string
	DirectionID int
	Headsign    string
	StopID      string
	DepartHHMM  string // "HH:MM:SS"
}

// registerSyntheticBusTimetable builds a minimal offline SQLite GTFS timetable
// for agencyID, points ARRIBO_GTFS_DIR at its temporary directory, and registers
// it in sharedRailTT using the registerTestSharedTimetable pattern.
func registerSyntheticBusTimetable(t *testing.T, agencyID string, trips []syntheticGTFSTrip) *rtTimetable {
	t.Helper()
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)

	var routesBuf, stopsBuf, tripsBuf, stopTimesBuf strings.Builder
	routesBuf.WriteString("route_id,agency_id,route_short_name,route_long_name,route_type\n")
	stopsBuf.WriteString("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n")
	stopsBuf.WriteString("SYNTH_END,Synthetic Terminus,41.610,1.510,0,\n")
	tripsBuf.WriteString("route_id,service_id,trip_id,trip_headsign,direction_id\n")
	stopTimesBuf.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")

	seenRoute := map[string]string{}
	seenStop := map[string]bool{"SYNTH_END": true}
	for i, tr := range trips {
		routeID, ok := seenRoute[tr.RouteCode]
		if !ok {
			routeID = fmt.Sprintf("R_%d", len(seenRoute)+1)
			seenRoute[tr.RouteCode] = routeID
			fmt.Fprintf(&routesBuf, "%s,SYNTH,%s,Line %s,3\n", routeID, tr.RouteCode, tr.RouteCode)
		}
		if !seenStop[tr.StopID] {
			seenStop[tr.StopID] = true
			fmt.Fprintf(&stopsBuf, "%s,Stop %s,41.600,1.500,0,\n", tr.StopID, tr.StopID)
		}
		depParsed, err := time.Parse("15:04:05", tr.DepartHHMM)
		if err != nil {
			t.Fatalf("parse DepartHHMM %q: %v", tr.DepartHHMM, err)
		}
		endHHMM := depParsed.Add(10 * time.Minute).Format("15:04:05")
		tripID := fmt.Sprintf("T_%d", i+1)
		headsign := tr.Headsign
		if headsign == "" {
			headsign = "Terminus"
		}
		fmt.Fprintf(&tripsBuf, "%s,SVC_ALL,%s,%s,%d\n", routeID, tripID, headsign, tr.DirectionID)
		fmt.Fprintf(&stopTimesBuf, "%s,%s,%s,%s,1\n", tripID, tr.DepartHHMM, tr.DepartHHMM, tr.StopID)
		fmt.Fprintf(&stopTimesBuf, "%s,%s,%s,SYNTH_END,2\n", tripID, endHHMM, endHHMM)
	}

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"SYNTH,Synthetic Bus,http://example.invalid,Europe/Madrid\n",
		"routes.txt":     routesBuf.String(),
		"stops.txt":      stopsBuf.String(),
		"trips.txt":      tripsBuf.String(),
		"stop_times.txt": stopTimesBuf.String(),
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_ALL,1,1,1,1,1,1,1,20260101,20261231\n",
	}

	tt, dbPath := importTestTimetableInDir(t, tmpDir, agencyID, feed)
	registerTestSharedTimetable(t, agencyID, dbPath, tt)
	return tt
}

func resetLiveDelaysForAgency(t *testing.T, agencyID string) {
	t.Helper()
	liveDelaysLive.mu.Lock()
	prev, had := liveDelaysLive.byAgency[agencyID]
	delete(liveDelaysLive.byAgency, agencyID)
	liveDelaysLive.mu.Unlock()
	t.Cleanup(func() {
		liveDelaysLive.mu.Lock()
		if had {
			liveDelaysLive.byAgency[agencyID] = prev
		} else {
			delete(liveDelaysLive.byAgency, agencyID)
		}
		liveDelaysLive.mu.Unlock()
	})
}

func snapshotLiveDelaySamples(agencyID string) []liveDelaySample {
	liveDelaysLive.mu.Lock()
	defer liveDelaysLive.mu.Unlock()
	b := liveDelaysLive.byAgency[agencyID]
	if b == nil {
		return nil
	}
	return append([]liveDelaySample(nil), b.samples...)
}

func TestRecordScheduleLiveDelayOffline(t *testing.T) {
	const testAgency = "test_synth_delay"
	resetLiveDelaysForAgency(t, testAgency)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	at := func(hh, mm, ss int) time.Time {
		return time.Date(2026, 12, 16, hh, mm, ss, 0, madrid)
	}

	// 1. Empty input early exits.
	recordScheduleLiveDelay(ctx, "", "L1", "S1", "Centre", 0, at(10, 12, 0), now)
	recordScheduleLiveDelay(ctx, testAgency, "", "S1", "Centre", 0, at(10, 12, 0), now)
	recordScheduleLiveDelay(ctx, testAgency, "L1", "", "Centre", 0, at(10, 12, 0), now)
	if got := snapshotLiveDelaySamples(testAgency); len(got) != 0 {
		t.Fatalf("expected 0 samples after empty inputs, got %+v", got)
	}

	// 2. Missing timetable early exit.
	t.Setenv("ARRIBO_GTFS_DIR", t.TempDir())
	recordScheduleLiveDelay(ctx, "missing_agency_tt", "L1", "S1", "Centre", 0, at(10, 12, 0), now)
	if got := snapshotLiveDelaySamples("missing_agency_tt"); len(got) != 0 {
		t.Fatalf("expected 0 samples when timetable missing, got %+v", got)
	}

	// Register synthetic timetable:
	// - L1 at S1 (dir 0): 10:10, 10:40 (30-min headway) -> tests nearest match (late & early) and 20-min cap.
	// - L2 at S2 (dir 0): 10:10, 10:16, 10:35 -> tests frequent-trip headway/2+90 guard on both sides.
	// - L3 at S3 (dir 0): 10:10 (single trip) -> tests 20-min cap rejection (>20m away).
	registerSyntheticBusTimetable(t, testAgency, []syntheticGTFSTrip{
		{RouteCode: "L1", DirectionID: 0, StopID: "S1", DepartHHMM: "10:10:00"},
		{RouteCode: "L1", DirectionID: 0, StopID: "S1", DepartHHMM: "10:40:00"},
		{RouteCode: "L2", DirectionID: 0, StopID: "S2", DepartHHMM: "10:10:00"},
		{RouteCode: "L2", DirectionID: 0, StopID: "S2", DepartHHMM: "10:16:00"},
		{RouteCode: "L2", DirectionID: 0, StopID: "S2", DepartHHMM: "10:35:00"},
		{RouteCode: "L3", DirectionID: 0, StopID: "S3", DepartHHMM: "10:10:00"},
	})

	// 3. No departures for stop/line early exit.
	recordScheduleLiveDelay(ctx, testAgency, "L1", "NO_SUCH_STOP", "Ghost", 0, at(10, 12, 0), now)
	if got := snapshotLiveDelaySamples(testAgency); len(got) != 0 {
		t.Fatalf("expected 0 samples for unknown stop, got %+v", got)
	}

	// 4. Nearest-departure matching: late (+4 min vs 10:10) and early (-2 min vs 10:40).
	recordScheduleLiveDelay(ctx, testAgency, "L1", "S1", "Plaça Central", 0, at(10, 14, 0), now)
	recordScheduleLiveDelay(ctx, testAgency, "L1", "S1", "Plaça Central", 0, at(10, 38, 0), now)
	samples := snapshotLiveDelaySamples(testAgency)
	if len(samples) != 2 {
		t.Fatalf("expected 2 recorded delay samples, got %d (%+v)", len(samples), samples)
	}
	wantKey1 := fmt.Sprintf("L1\x000\x00%d\x00S1", at(10, 10, 0).Unix())
	if samples[0].Line != "L1" || samples[0].Stop != "Plaça Central" || samples[0].TripKey != wantKey1 || samples[0].DelayMins != 4 {
		t.Errorf("sample[0] = %+v, want line=L1 stop='Plaça Central' tripKey=%q delay=4", samples[0], wantKey1)
	}
	wantKey2 := fmt.Sprintf("L1\x000\x00%d\x00S1", at(10, 40, 0).Unix())
	if samples[1].Line != "L1" || samples[1].TripKey != wantKey2 || samples[1].DelayMins != -2 {
		t.Errorf("sample[1] = %+v, want line=L1 tripKey=%q delay=-2", samples[1], wantKey2)
	}

	// 5. 20-minute cap rejection: L3 has only 10:10; expected 10:35 (+25 min > 20 min) must be rejected.
	recordScheduleLiveDelay(ctx, testAgency, "L3", "S3", "Estació", 0, at(10, 35, 0), now)
	if got := snapshotLiveDelaySamples(testAgency); len(got) != 2 {
		t.Fatalf("expected 20-min cap to reject +25m delay, got %+v", got)
	}

	// 6. Frequent-trip headway/2+90 guard on L2 (10:10, 10:16, 10:35 -> 6-min headway = 360s -> max abs = 270s = 4m30s):
	//    a) expected 10:21 (+5m = 300s after 10:16, bestIdx=1 with prev headway 360s): rejected.
	recordScheduleLiveDelay(ctx, testAgency, "L2", "S2", "Mercat", 0, at(10, 21, 0), now)
	//    b) expected 10:05 (-5m = 300s before 10:10, bestIdx=0 with next headway 360s): rejected.
	recordScheduleLiveDelay(ctx, testAgency, "L2", "S2", "Mercat", 0, at(10, 5, 0), now)
	if got := snapshotLiveDelaySamples(testAgency); len(got) != 2 {
		t.Fatalf("expected headway/2+90 guard to reject both 5m diffs on 6m headway, got %+v", got)
	}
	//    c) expected 10:18 (+2m = 120s <= 270s after 10:16, bestIdx=1): accepted.
	recordScheduleLiveDelay(ctx, testAgency, "L2", "S2", "Mercat", 0, at(10, 18, 0), now)
	samples = snapshotLiveDelaySamples(testAgency)
	if len(samples) != 3 {
		t.Fatalf("expected 3rd sample accepted within headway guard, got %d (%+v)", len(samples), samples)
	}
	wantKey3 := fmt.Sprintf("L2\x000\x00%d\x00S2", at(10, 16, 0).Unix())
	if samples[2].Line != "L2" || samples[2].TripKey != wantKey3 || samples[2].DelayMins != 2 {
		t.Errorf("sample[2] = %+v, want line=L2 tripKey=%q delay=2", samples[2], wantKey3)
	}
}

func TestLleidaLiveDeparturesGTFSDelayOverlay(t *testing.T) {
	resetLleidaStateForTest(t)
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 11, 15, 0, 0, madrid)
	stop := rtLineStop{ID: "10380", Name: "Universitat", Lat: 41.600, Lon: 1.500}

	registerSyntheticBusTimetable(t, movLleidaAgencyID, []syntheticGTFSTrip{
		{RouteCode: "1", DirectionID: 0, Headsign: "Estació", StopID: "10380", DepartHHMM: "11:20:00"},
		{RouteCode: "1", DirectionID: 0, Headsign: "Estació", StopID: "10380", DepartHHMM: "11:28:00"},
		{RouteCode: "1", DirectionID: 0, Headsign: "Estació", StopID: "10380", DepartHHMM: "11:50:00"},
		{RouteCode: "1", DirectionID: 1, Headsign: "Interior", StopID: "10380", DepartHHMM: "11:25:00"},
	})

	var body string
	swapMovHTTP(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	}))

	// 1. Direction "0":
	//    - 3 min (11:18) matches 11:20 -> -2 min ("early", "−2 min", "timetable")
	//    - 17 min (11:32) matches 11:28 -> +4 min ("delayed", "+4 min", "timetable")
	//    - 70 min (12:25) is >25 min after 11:50 -> out-of-window fallback ("live", "Previsió", "moventis_lleida_unofficial")
	body = `[{"idLinea":129,"trayectos":{"ESTACIO":[
		{"minutos":"3 min 00 s","real":"S"},
		{"minutos":"17 min 00 s","real":"S"},
		{"minutos":"01 h 10 min 00 s","real":"S"}
	]}}]`
	gotDir0 := lleidaLiveDepartures(ctx, stop, "1", "0", now)
	if gotDir0 == nil {
		t.Fatal("expected Lleida dir=0 departures, got nil")
	}
	deps0 := gotDir0.Arr("departures")
	if len(deps0) != 3 {
		t.Fatalf("dir=0: expected 3 departures, got %d (%s)", len(deps0), toJSON(deps0))
	}
	early := deps0[0].(*Obj)
	if early.Str("scheduledTime") != "11:20" || early.Num("delayMins") != -2 ||
		early.Str("delayStatus") != "early" || early.Str("delayBadgeText") != "−2 min" ||
		early.Str("delaySource") != "timetable" {
		t.Errorf("dir=0 early dep = %s", toJSON(early))
	}
	delayed := deps0[1].(*Obj)
	if delayed.Str("scheduledTime") != "11:28" || delayed.Num("delayMins") != 4 ||
		delayed.Str("delayStatus") != "delayed" || delayed.Str("delayBadgeText") != "+4 min" ||
		delayed.Str("delaySource") != "timetable" {
		t.Errorf("dir=0 delayed dep = %s", toJSON(delayed))
	}
	outOfWindow := deps0[2].(*Obj)
	if outOfWindow.Get("delayMins") != nil || outOfWindow.Str("delayStatus") != "live" ||
		outOfWindow.Str("delayBadgeText") != "Previsió" || outOfWindow.Str("delaySource") != "moventis_lleida_unofficial" {
		t.Errorf("dir=0 out-of-window dep = %s", toJSON(outOfWindow))
	}

	// 2. Direction "1": 10 min (11:25) matches 11:25 -> 0 min ("on_time", "A l'hora", "timetable").
	lleidaStopCache.mu.Lock()
	lleidaStopCache.entries = map[string]lleidaStopCacheEntry{}
	lleidaStopCache.until = time.Time{}
	lleidaStopCache.mu.Unlock()
	body = `[{"idLinea":129,"trayectos":{"INTERIOR":[{"minutos":"10 min 00 s","real":"S"}]}}]`
	gotDir1 := lleidaLiveDepartures(ctx, stop, "1", "1", now)
	if gotDir1 == nil {
		t.Fatal("expected Lleida dir=1 departures, got nil")
	}
	deps1 := gotDir1.Arr("departures")
	if len(deps1) != 1 {
		t.Fatalf("dir=1: expected 1 departure, got %d", len(deps1))
	}
	onTime := deps1[0].(*Obj)
	if onTime.Str("scheduledTime") != "11:25" || onTime.Num("delayMins") != 0 ||
		onTime.Str("delayStatus") != "on_time" || onTime.Str("delayBadgeText") != "A l'hora" ||
		onTime.Str("delaySource") != "timetable" {
		t.Errorf("dir=1 on-time dep = %s", toJSON(onTime))
	}

	// 3. Direction "" (both directions): 11 min (11:26) matches 11:25 -> +1 min ("on_time", "+1 min", "timetable").
	lleidaStopCache.mu.Lock()
	lleidaStopCache.entries = map[string]lleidaStopCacheEntry{}
	lleidaStopCache.until = time.Time{}
	lleidaStopCache.mu.Unlock()
	body = `[{"idLinea":129,"trayectos":{"INTERIOR":[{"minutos":"11 min 00 s","real":"S"}]}}]`
	gotBoth := lleidaLiveDepartures(ctx, stop, "1", "", now)
	if gotBoth == nil {
		t.Fatal("expected Lleida dir='' departures, got nil")
	}
	depsBoth := gotBoth.Arr("departures")
	if len(depsBoth) != 1 {
		t.Fatalf("dir='': expected 1 departure, got %d", len(depsBoth))
	}
	plusOne := depsBoth[0].(*Obj)
	if plusOne.Str("scheduledTime") != "11:25" || plusOne.Num("delayMins") != 1 ||
		plusOne.Str("delayStatus") != "on_time" || plusOne.Str("delayBadgeText") != "+1 min" ||
		plusOne.Str("delaySource") != "timetable" {
		t.Errorf("dir='' +1m dep = %s", toJSON(plusOne))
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
							Stops: []*rtLineStop{
								{ID: "10379", Name: "Start 0", Lat: 41.610, Lon: 0.620},
								{ID: "10380", Name: "Mid 0", Lat: 41.615, Lon: 0.625},
								{ID: "10381", Name: "End 0", Lat: 41.620, Lon: 0.630},
							},
						},
						{
							DirectionID: 1,
							Headsign:    "Centre",
							Stops: []*rtLineStop{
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
		if len(buses) != 1 { // one bus: it only goes one way
			t.Fatalf("shared mid-stop both: got %d buses, want 1", len(buses))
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

func TestLleidaReadTimeAgingAndExpiration(t *testing.T) {
	resetLleidaStateForTest(t)

	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	route := rtRoute{Code: "1", Name: "Interior", Color: "#007a5a"}
	prof := &rtLineProfile{
		Code: "1",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    "Estació",
			Stops: []*rtLineStop{
				{ID: "10001", Name: "Start", Lat: 41.600, Lon: 0.600},
				{ID: "10380", Name: "Universitat", Lat: 41.625, Lon: 0.625},
				{ID: "10002", Name: "End", Lat: 41.650, Lon: 0.650},
			},
		}},
	}
	obs := map[string]lleidaHubObs{
		"10380": {
			stopID: "10380",
			at:     t0,
			arrivals: []lleidaArrival{
				{LineCode: "1", Headsign: "Estació", EtaSec: 90, RealTime: true},  // expires past +120s
				{LineCode: "1", Headsign: "Estació", EtaSec: 600, RealTime: true}, // expires past 7m maxAge
			},
		},
	}
	recs := lleidaEstimateLineBusRecords(route, prof, "0", obs, t0)
	if len(recs) != 2 {
		t.Fatalf("expected 2 Lleida records, got %d", len(recs))
	}
	snap := &lleidaFleetSnap{at: t0, vehicles: recs}
	lleidaFleetLive.Store(snap)

	// At +100s: bus 0 has rem=-10s -> clamped to 0; bus 1 has rem=500s; age=100s.
	t100 := t0.Add(100 * time.Second)
	got100 := lleidaAllVehicles(t100, nil)
	if len(got100) != 2 {
		t.Fatalf("at +100s: expected 2 vehicles, got %d", len(got100))
	}
	if got100[0].(*Obj).Num("predictionAgeSec") != 100 || got100[0].(*Obj).Num("nextStopEtaSec") != 0 {
		t.Errorf("at +100s bus 0: age=%v eta=%v, want 100/0", got100[0].(*Obj).Num("predictionAgeSec"), got100[0].(*Obj).Num("nextStopEtaSec"))
	}
	if got100[1].(*Obj).Num("predictionAgeSec") != 100 || got100[1].(*Obj).Num("nextStopEtaSec") != 500 {
		t.Errorf("at +100s bus 1: age=%v eta=%v, want 100/500", got100[1].(*Obj).Num("predictionAgeSec"), got100[1].(*Obj).Num("nextStopEtaSec"))
	}
	if c := lleidaVehicleCounts(t100, nil); c != legacyCountSlice(got100) {
		t.Fatalf("at +100s: counts=%+v want %+v", c, legacyCountSlice(got100))
	}
	if snap.vehicles[0].base.Num("predictionAgeSec") != 0 || snap.vehicles[1].base.Num("nextStopEtaSec") != 600 {
		t.Errorf("shared Lleida snapshot base *Obj mutated")
	}

	// At +125s: bus 0 elapsed past -30s (90-125=-35) -> dropped; bus 1 remains.
	t125 := t0.Add(125 * time.Second)
	got125 := lleidaAllVehicles(t125, nil)
	if len(got125) != 1 || got125[0].(*Obj).Num("predictionAgeSec") != 125 || got125[0].(*Obj).Num("nextStopEtaSec") != 475 {
		t.Fatalf("at +125s: got %s, want 1 vehicle with age=125 eta=475", toJSON(got125))
	}
	if c := lleidaVehicleCounts(t125, nil); c != legacyCountSlice(got125) {
		t.Fatalf("at +125s: counts=%+v want %+v", c, legacyCountSlice(got125))
	}

	// At +7m1s (> lleidaObsMaxAge): all vehicles dropped.
	tExpired := t0.Add(lleidaObsMaxAge + time.Second)
	if got := lleidaAllVehicles(tExpired, nil); got != nil {
		t.Fatalf("at +7m1s: expected nil, got %d vehicles", len(got))
	}
	if c := lleidaVehicleCounts(tExpired, nil); c != (feedVehicleCounts{}) {
		t.Fatalf("at +7m1s: counts=%+v want zero", c)
	}
}

func TestLleidaLiveDeparturesMonotonicCountdown(t *testing.T) {
	resetLleidaStateForTest(t)
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")

	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	stop := rtLineStop{ID: "10380", Name: "Universitat", Lat: 41.615, Lon: 0.623}
	lleidaStopCache.mu.Lock()
	lleidaStopCache.entries["10380"] = lleidaStopCacheEntry{
		at: t0,
		arrivals: []lleidaArrival{
			{LineCode: "1", Headsign: "Estació", EtaSec: 20, RealTime: true},  // elapsed past -30s at +55s
			{LineCode: "1", Headsign: "Estació", EtaSec: 300, RealTime: true}, // 5 min at t0 -> 4 min at +40s
		},
	}
	lleidaStopCache.mu.Unlock()

	ctx := context.Background()
	res0 := lleidaLiveDepartures(ctx, stop, "1", "0", t0)
	res55 := lleidaLiveDepartures(ctx, stop, "1", "0", t0.Add(55*time.Second))
	if res0 == nil || res55 == nil {
		t.Fatalf("expected non-nil Lleida departures: res0=%v res55=%v", res0, res55)
	}
	d0 := res0.Arr("departures")
	d55 := res55.Arr("departures")
	if len(d0) != 2 {
		t.Fatalf("at t0: expected 2 departures, got %d", len(d0))
	}
	if len(d55) != 1 {
		t.Fatalf("at +55s: expected 1 departure (20s arrival elapsed past -30s), got %d", len(d55))
	}
	if d0[1].(*Obj).Str("expectedIso") != d55[0].(*Obj).Str("expectedIso") {
		t.Errorf("expectedIso drifted: t0=%q t55=%q", d0[1].(*Obj).Str("expectedIso"), d55[0].(*Obj).Str("expectedIso"))
	}
	if d0[1].(*Obj).Num("minutesAway") != 5 || d55[0].(*Obj).Num("minutesAway") != 4 {
		t.Errorf("minutesAway = (%v -> %v), want (5 -> 4)", d0[1].(*Obj).Num("minutesAway"), d55[0].(*Obj).Num("minutesAway"))
	}
}

func TestRecordScheduleLiveDelayDirectionScoped(t *testing.T) {
	const testAgency = "test_dir_scoped_delay"
	resetLiveDelaysForAgency(t, testAgency)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	at := func(hh, mm, ss int) time.Time {
		return time.Date(2026, 12, 16, hh, mm, ss, 0, madrid)
	}

	registerSyntheticBusTimetable(t, testAgency, []syntheticGTFSTrip{
		// Cross-direction mismatch stop S1: dir 0 (Estació) at 10:10/10:40, dir 1 (Interior) at 10:15/10:45.
		{RouteCode: "L1", DirectionID: 0, Headsign: "Estació", StopID: "S1", DepartHHMM: "10:10:00"},
		{RouteCode: "L1", DirectionID: 0, Headsign: "Estació", StopID: "S1", DepartHHMM: "10:40:00"},
		{RouteCode: "L1", DirectionID: 1, Headsign: "Interior", StopID: "S1", DepartHHMM: "10:15:00"},
		{RouteCode: "L1", DirectionID: 1, Headsign: "Interior", StopID: "S1", DepartHHMM: "10:45:00"},
		// Symmetric origin-dest headsigns at S_SYM.
		{RouteCode: "L2", DirectionID: 0, Headsign: "Lleida - Almacelles", StopID: "S_SYM", DepartHHMM: "10:10:00"},
		{RouteCode: "L2", DirectionID: 1, Headsign: "Almacelles - Lleida", StopID: "S_SYM", DepartHHMM: "10:12:00"},
		// Single-direction stop S_ONE (only dir 0).
		{RouteCode: "L3", DirectionID: 0, Headsign: "Estació", StopID: "S_ONE", DepartHHMM: "10:10:00"},
		// Opposite-direction headway collapse stop S_HW: dir 0 every 30m, dir 1 1m after dir 0.
		{RouteCode: "L4", DirectionID: 0, Headsign: "Estació", StopID: "S_HW", DepartHHMM: "10:10:00"},
		{RouteCode: "L4", DirectionID: 0, Headsign: "Estació", StopID: "S_HW", DepartHHMM: "10:40:00"},
		{RouteCode: "L4", DirectionID: 1, Headsign: "Interior", StopID: "S_HW", DepartHHMM: "10:11:00"},
		// Simultaneous opposite-direction departures at S_SAME (both at 10:20).
		{RouteCode: "L5", DirectionID: 0, Headsign: "Estació", StopID: "S_SAME", DepartHHMM: "10:20:00"},
		{RouteCode: "L5", DirectionID: 1, Headsign: "Interior", StopID: "S_SAME", DepartHHMM: "10:20:00"},
	})

	// 1. Late dir 0 bus (+4m vs 10:10) must NOT match dir 1 (10:15, -1m).
	recordScheduleLiveDelayWithHeadsign(ctx, testAgency, "L1", "S1", "Centre", -1, "Estació", at(10, 14, 0), now)
	samples := snapshotLiveDelaySamples(testAgency)
	if len(samples) != 1 {
		t.Fatalf("cross-direction: expected 1 sample, got %+v", samples)
	}
	wantL1Key := fmt.Sprintf("L1\x000\x00%d\x00S1", at(10, 10, 0).Unix())
	if samples[0].TripKey != wantL1Key || samples[0].DelayMins != 4 {
		t.Fatalf("cross-direction sample = %+v, want tripKey=%q delay=4", samples[0], wantL1Key)
	}

	// 2. Unmatched or empty headsign at multi-direction stop returns early rather than guessing.
	recordScheduleLiveDelayWithHeadsign(ctx, testAgency, "L1", "S1", "Centre", -1, "", at(10, 14, 0), now)
	recordScheduleLiveDelayWithHeadsign(ctx, testAgency, "L1", "S1", "Centre", -1, "NoSuchDest", at(10, 14, 0), now)
	if got := snapshotLiveDelaySamples(testAgency); len(got) != 1 {
		t.Fatalf("unmatched headsign at multi-dir stop should not record, got %+v", got)
	}

	// 3. Symmetric "Origin - Dest" headsigns match destination side first ("Almacelles" -> dir 0).
	recordScheduleLiveDelayWithHeadsign(ctx, testAgency, "L2", "S_SYM", "Estació", -1, "Almacelles", at(10, 13, 0), now)
	samples = snapshotLiveDelaySamples(testAgency)
	if len(samples) != 2 {
		t.Fatalf("symmetric headsign: expected 2 samples, got %+v", samples)
	}
	wantL2Key := fmt.Sprintf("L2\x000\x00%d\x00S_SYM", at(10, 10, 0).Unix())
	if samples[1].TripKey != wantL2Key || samples[1].DelayMins != 3 {
		t.Fatalf("symmetric sample = %+v, want tripKey=%q delay=3", samples[1], wantL2Key)
	}

	// 4. Single-direction stop scores even when headsign text differs from GTFS.
	recordScheduleLiveDelayWithHeadsign(ctx, testAgency, "L3", "S_ONE", "Unidireccional", -1, "Altres Destinacions", at(10, 13, 0), now)
	samples = snapshotLiveDelaySamples(testAgency)
	if len(samples) != 3 {
		t.Fatalf("single-dir differing headsign: expected 3 samples, got %+v", samples)
	}
	wantL3Key := fmt.Sprintf("L3\x000\x00%d\x00S_ONE", at(10, 10, 0).Unix())
	if samples[2].TripKey != wantL3Key || samples[2].DelayMins != 3 {
		t.Fatalf("single-dir sample = %+v, want tripKey=%q delay=3", samples[2], wantL3Key)
	}

	// 5. Opposite-direction departure 60s away must NOT collapse local headway for dir 0.
	recordScheduleLiveDelayWithHeadsign(ctx, testAgency, "L4", "S_HW", "Hub", -1, "Estació", at(10, 14, 0), now)
	samples = snapshotLiveDelaySamples(testAgency)
	if len(samples) != 4 {
		t.Fatalf("opposite-dir headway: expected 4 samples, got %+v", samples)
	}
	wantL4Key := fmt.Sprintf("L4\x000\x00%d\x00S_HW", at(10, 10, 0).Unix())
	if samples[3].TripKey != wantL4Key || samples[3].DelayMins != 4 {
		t.Fatalf("headway sample = %+v, want tripKey=%q delay=4", samples[3], wantL4Key)
	}

	// 6. Simultaneous same-minute opposite-direction departures must NOT collide on tripKey.
	recordScheduleLiveDelayWithHeadsign(ctx, testAgency, "L5", "S_SAME", "Cruïlla", -1, "Estació", at(10, 22, 0), now)
	recordScheduleLiveDelayWithHeadsign(ctx, testAgency, "L5", "S_SAME", "Cruïlla", -1, "Interior", at(10, 24, 0), now)
	samples = snapshotLiveDelaySamples(testAgency)
	if len(samples) != 6 {
		t.Fatalf("same-minute opposite-dir: expected 6 samples, got %d (%+v)", len(samples), samples)
	}
	wantL5Dir0 := fmt.Sprintf("L5\x000\x00%d\x00S_SAME", at(10, 20, 0).Unix())
	wantL5Dir1 := fmt.Sprintf("L5\x001\x00%d\x00S_SAME", at(10, 20, 0).Unix())
	if samples[4].TripKey != wantL5Dir0 || samples[4].DelayMins != 2 {
		t.Errorf("same-minute dir0 = %+v, want tripKey=%q delay=2", samples[4], wantL5Dir0)
	}
	if samples[5].TripKey != wantL5Dir1 || samples[5].DelayMins != 4 {
		t.Errorf("same-minute dir1 = %+v, want tripKey=%q delay=4", samples[5], wantL5Dir1)
	}
}

func TestParseMoventisStopTimesDeterministicSort(t *testing.T) {
	t.Parallel()
	lleidaBody := []byte(`[
		{"idLinea": 129, "trayectos": {
			"Interior": [{"minutos": "12 min", "real": "S"}, {"minutos": "4 min", "real": "S"}],
			"Estació":  [{"minutos": "4 min", "real": "N"}, {"minutos": "4 min", "real": "S"}, {"minutos": "1 min", "real": "S"}]
		}},
		{"idLinea": 130, "trayectos": {
			"Ronda": [{"minutos": "4 min", "real": "S"}]
		}}
	]`)
	wantLleida := []lleidaArrival{
		{LineCode: "1", Headsign: "Estació", EtaSec: 60, RealTime: true},
		{LineCode: "1", Headsign: "Estació", EtaSec: 240, RealTime: true},
		{LineCode: "1", Headsign: "Estació", EtaSec: 240, RealTime: false},
		{LineCode: "1", Headsign: "Interior", EtaSec: 240, RealTime: true},
		{LineCode: "2", Headsign: "Ronda", EtaSec: 240, RealTime: true},
		{LineCode: "1", Headsign: "Interior", EtaSec: 720, RealTime: true},
	}
	for iter := 0; iter < 25; iter++ {
		got, err := parseLleidaStopTimes(lleidaBody)
		if err != nil {
			t.Fatalf("parseLleidaStopTimes iter %d error: %v", iter, err)
		}
		if len(got) != len(wantLleida) {
			t.Fatalf("parseLleidaStopTimes iter %d len=%d, want %d", iter, len(got), len(wantLleida))
		}
		for i := range wantLleida {
			if got[i] != wantLleida[i] {
				t.Fatalf("parseLleidaStopTimes iter %d [%d] = %+v, want %+v", iter, i, got[i], wantLleida[i])
			}
		}
	}

	napBody := []byte(`[
		{"idLinea": 502, "trayectos": {
			"Girona": [{"minutos": "4 min", "real": "S"}]
		}},
		{"idLinea": 501, "trayectos": {
			"Palamós": [{"minutos": "10 min", "real": "S"}, {"minutos": "4 min", "real": "S"}],
			"Begur":   [{"minutos": "4 min", "real": "N"}, {"minutos": "4 min", "real": "S"}, {"minutos": "2 min", "real": "S"}]
		}}
	]`)
	wantNap := []movNapArrival{
		{MovLineID: 501, Headsign: "Begur", EtaSec: 120, RealTime: true},
		{MovLineID: 501, Headsign: "Begur", EtaSec: 240, RealTime: true},
		{MovLineID: 501, Headsign: "Begur", EtaSec: 240, RealTime: false},
		{MovLineID: 501, Headsign: "Palamós", EtaSec: 240, RealTime: true},
		{MovLineID: 502, Headsign: "Girona", EtaSec: 240, RealTime: true},
		{MovLineID: 501, Headsign: "Palamós", EtaSec: 600, RealTime: true},
	}
	for iter := 0; iter < 25; iter++ {
		got, err := parseMovNapStopTimes(napBody)
		if err != nil {
			t.Fatalf("parseMovNapStopTimes iter %d error: %v", iter, err)
		}
		if len(got) != len(wantNap) {
			t.Fatalf("parseMovNapStopTimes iter %d len=%d, want %d", iter, len(got), len(wantNap))
		}
		for i := range wantNap {
			if got[i] != wantNap[i] {
				t.Fatalf("parseMovNapStopTimes iter %d [%d] = %+v, want %+v", iter, i, got[i], wantNap[i])
			}
		}
	}
}

func TestPollerLiveDelayDirectionAndDedup(t *testing.T) {
	resetLiveDelaysForAgency(t, movLleidaAgencyID)
	resetLiveDelaysForAgency(t, movSarfaAgencyID)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	at := func(hh, mm, ss int) time.Time {
		return time.Date(2026, 12, 16, hh, mm, ss, 0, madrid)
	}

	prof := &rtLineProfile{
		Code: "1",
		Directions: []rtLineDirection{
			{DirectionID: 0, Headsign: "Estació", Stops: []*rtLineStop{{ID: "HUB"}, {ID: "ONLY0"}}},
			{DirectionID: 1, Headsign: "Interior", Stops: []*rtLineStop{{ID: "HUB"}, {ID: "ONLY1"}}},
		},
	}
	if got := resolveProfileLiveDelayDirection(prof, "ONLY0", "Different Label"); got != 0 {
		t.Fatalf("single-dir stop resolve = %d, want 0", got)
	}
	if got := resolveProfileLiveDelayDirection(prof, "HUB", "Interior"); got != 1 {
		t.Fatalf("shared stop headsign resolve = %d, want 1", got)
	}
	if got := resolveProfileLiveDelayDirection(prof, "HUB", "Unknown"); got != -1 {
		t.Fatalf("shared stop unknown headsign resolve = %d, want -1", got)
	}

	// Lleida poller helper scores soonest RealTime arrival per direction and deduplicates later ones in the same direction.
	registerSyntheticBusTimetable(t, movLleidaAgencyID, []syntheticGTFSTrip{
		{RouteCode: "1", DirectionID: 0, Headsign: "Estació", StopID: "HUB", DepartHHMM: "10:10:00"},
		{RouteCode: "1", DirectionID: 0, Headsign: "Estació", StopID: "HUB", DepartHHMM: "10:40:00"},
		{RouteCode: "1", DirectionID: 1, Headsign: "Interior", StopID: "HUB", DepartHHMM: "10:10:00"},
	})
	lleidaOp := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Profiles: map[string]*rtLineProfile{"1": prof},
	}
	recordLleidaPollerLiveDelays(ctx, lleidaOp, "HUB", "Estació Hub", []lleidaArrival{
		{LineCode: "1", Headsign: "Estació", EtaSec: 12 * 60, RealTime: true},  // 10:12 (+2m vs 10:10 dir 0)
		{LineCode: "1", Headsign: "Interior", EtaSec: 14 * 60, RealTime: true}, // 10:14 (+4m vs 10:10 dir 1)
		{LineCode: "1", Headsign: "Estació", EtaSec: 45 * 60, RealTime: true},  // 2nd dir 0 arrival -> deduped
	}, now, now)
	lSamples := snapshotLiveDelaySamples(movLleidaAgencyID)
	if len(lSamples) != 2 {
		t.Fatalf("lleida poller: expected 2 samples (1 per dir), got %+v", lSamples)
	}
	if lSamples[0].TripKey != fmt.Sprintf("1\x000\x00%d\x00HUB", at(10, 10, 0).Unix()) || lSamples[0].DelayMins != 2 {
		t.Errorf("lleida dir0 sample = %+v", lSamples[0])
	}
	if lSamples[1].TripKey != fmt.Sprintf("1\x001\x00%d\x00HUB", at(10, 10, 0).Unix()) || lSamples[1].DelayMins != 4 {
		t.Errorf("lleida dir1 sample = %+v", lSamples[1])
	}

	// Moventis NAP poller helper does the same per (lineCode, direction).
	registerSyntheticBusTimetable(t, movSarfaAgencyID, []syntheticGTFSTrip{
		{RouteCode: "1", DirectionID: 0, Headsign: "Estació", StopID: "HUB", DepartHHMM: "10:10:00"},
		{RouteCode: "1", DirectionID: 1, Headsign: "Interior", StopID: "HUB", DepartHHMM: "10:10:00"},
	})
	sarfaOp := &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Lines:    []rtRoute{{Code: "1", RouteIDs: []string{"501"}}},
		Profiles: map[string]*rtLineProfile{"1": prof},
	}
	recordMovNapPollerLiveDelays(ctx, sarfaOp, movSarfaAgencyID, "HUB", "Estació Hub", []movNapArrival{
		{MovLineID: 501, Headsign: "Estació", EtaSec: 11 * 60, RealTime: true},  // +1m dir 0
		{MovLineID: 501, Headsign: "Interior", EtaSec: 13 * 60, RealTime: true}, // +3m dir 1
	}, now, now)
	sSamples := snapshotLiveDelaySamples(movSarfaAgencyID)
	if len(sSamples) != 2 {
		t.Fatalf("moventis nap poller: expected 2 samples (1 per dir), got %+v", sSamples)
	}
	if sSamples[0].DelayMins != 1 || sSamples[1].DelayMins != 3 {
		t.Errorf("moventis nap samples = %+v, want delays 1 and 3", sSamples)
	}
}
