package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func resetGeocodeState(t *testing.T, baseURL string) {
	t.Helper()
	origBase := geocodeBase
	if baseURL != "" {
		geocodeBase = baseURL
	}
	geocodeMu.Lock()
	geocodeCache = map[string]geocodeCacheEntry{}
	geocodeNext = time.Time{}
	geocodeMu.Unlock()
	t.Cleanup(func() {
		geocodeBase = origBase
		geocodeMu.Lock()
		geocodeCache = map[string]geocodeCacheEntry{}
		geocodeNext = time.Time{}
		geocodeMu.Unlock()
	})
}

func TestParseNominatimHits(t *testing.T) {
	raw := `[
		{
			"lat": "41.3912",
			"lon": "2.1598",
			"name": "",
			"display_name": "120, Carrer de Balmes, Eixample, Barcelona, Catalunya",
			"address": {
				"road": "Carrer de Balmes",
				"house_number": "120",
				"suburb": "Eixample",
				"city": "Barcelona"
			}
		},
		{
			"lat": "41.9794",
			"lon": "2.8214",
			"name": "Plaça de la Independència",
			"display_name": "Plaça de la Independència, Girona, Catalunya",
			"address": {
				"city": "Girona"
			}
		}
	]`
	hits, err := parseNominatimHits([]byte(raw))
	if err != nil {
		t.Fatalf("parseNominatimHits: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("want 2 hits, got %d", len(hits))
	}
	if hits[0].Name != "Carrer de Balmes, 120" || hits[0].Subtitle != "Eixample, Barcelona" {
		t.Errorf("hit 0: %+v", hits[0])
	}
	if hits[1].Name != "Plaça de la Independència" || hits[1].Subtitle != "Girona" {
		t.Errorf("hit 1: %+v", hits[1])
	}
}

func TestGeocodeCataloniaCachesAndParses(t *testing.T) {
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("bounded") != "1" || r.URL.Query().Get("viewbox") != cataloniaViewbox {
			t.Errorf("missing Catalonia viewbox bounds: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"lat":"41.3912","lon":"2.1598","name":"","display_name":"Carrer de Balmes, 120, Barcelona","address":{"road":"Carrer de Balmes","house_number":"120","city":"Barcelona"}}]`))
	}))
	defer ts.Close()

	resetGeocodeState(t, ts.URL)

	var s *Server
	h1 := s.geocodeCataloniaWithAwait(context.Background(), "Balmes 120 Barcelona", 5, nil)
	if len(h1) != 1 || h1[0].Name != "Carrer de Balmes, 120" {
		t.Fatalf("unexpected h1: %+v", h1)
	}
	// Second identical query must hit cache without calling upstream again.
	h2 := s.geocodeCataloniaWithAwait(context.Background(), "balmes 120 barcelona", 5, nil)
	if len(h2) != 1 || calls != 1 {
		t.Fatalf("expected cached result with 1 upstream call, got len=%d calls=%d", len(h2), calls)
	}
}

func TestFetchNominatimCancelledBurstDoesNotPoisonQueue(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	var callTimes []time.Time
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		mu.Lock()
		callTimes = append(callTimes, time.Now())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"lat":"41.3912","lon":"2.1598","name":"Plaça Catalunya","display_name":"Plaça Catalunya, Barcelona","address":{"city":"Barcelona"}}]`))
	}))
	defer ts.Close()

	resetGeocodeState(t, ts.URL)

	// Initial valid call establishes geocodeNext = now + catGeocodeMinGap.
	hits, err := fetchNominatimCatalonia(context.Background(), "initial-query", 3)
	if err != nil || len(hits) != 1 {
		t.Fatalf("initial call failed: hits=%+v err=%v", hits, err)
	}

	// Burst of pre-cancelled and short-lived cancelled calls must not advance geocodeNext.
	for i := 0; i < 4; i++ {
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := fetchNominatimCatalonia(cctx, "precancel-query", 3); !errors.Is(err, context.Canceled) {
			t.Fatalf("pre-cancelled call %d: want context.Canceled, got %v", i, err)
		}
	}
	for i := 0; i < 8; i++ {
		cctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		_, err := fetchNominatimCatalonia(cctx, "poison-query", 3)
		cancel()
		if err == nil {
			t.Fatalf("cancelled burst call %d unexpectedly succeeded", i)
		}
	}

	// Subsequent valid call must complete within one catGeocodeMinGap window.
	start := time.Now()
	validCtx, cancel := context.WithTimeout(context.Background(), catGeocodeMinGap+time.Second)
	defer cancel()
	hits, err = fetchNominatimCatalonia(validCtx, "victim-query", 3)
	elapsed := time.Since(start)
	if err != nil || len(hits) != 1 {
		t.Fatalf("subsequent valid call failed after cancelled burst: hits=%+v err=%v (elapsed=%v)", hits, err, elapsed)
	}
	if elapsed > catGeocodeMinGap+500*time.Millisecond {
		t.Fatalf("valid call waited too long after cancelled burst: %v (limit %v)", elapsed, catGeocodeMinGap+500*time.Millisecond)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 upstream calls, got %d", got)
	}
	mu.Lock()
	gap := callTimes[1].Sub(callTimes[0])
	mu.Unlock()
	if gap < catGeocodeMinGap-50*time.Millisecond {
		t.Fatalf("Nominatim 1 req/s gap violated: %v < %v", gap, catGeocodeMinGap)
	}
}

func TestFetchNominatimFailsFastWhenWaitExceedsCapOrDeadline(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("upstream should not be called when failing fast")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()

	resetGeocodeState(t, ts.URL)

	// 1. geocodeNext further ahead than catGeocodeMaxWait -> immediate errGeocodeQueueBusy.
	farNext := time.Now().Add(catGeocodeMaxWait + 500*time.Millisecond)
	geocodeMu.Lock()
	geocodeNext = farNext
	geocodeMu.Unlock()

	start := time.Now()
	_, err := fetchNominatimCatalonia(context.Background(), "cap-exceeded", 3)
	if !errors.Is(err, errGeocodeQueueBusy) {
		t.Fatalf("want errGeocodeQueueBusy when wait > max cap, got %v", err)
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("expected fast fail when wait > max cap, took %v", time.Since(start))
	}
	geocodeMu.Lock()
	afterNext := geocodeNext
	geocodeMu.Unlock()
	if !afterNext.Equal(farNext) {
		t.Fatalf("geocodeNext was modified on fast-fail: %v -> %v", farNext, afterNext)
	}

	// 2. geocodeNext exceeds caller ctx.Deadline() -> immediate errGeocodeQueueBusy.
	nearNext := time.Now().Add(900 * time.Millisecond)
	geocodeMu.Lock()
	geocodeNext = nearNext
	geocodeMu.Unlock()

	shortCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start = time.Now()
	_, err = fetchNominatimCatalonia(shortCtx, "deadline-too-short", 3)
	if !errors.Is(err, errGeocodeQueueBusy) {
		t.Fatalf("want errGeocodeQueueBusy when wait > ctx deadline, got %v", err)
	}
	if time.Since(start) > 150*time.Millisecond {
		t.Fatalf("expected fast fail before sleeping for deadline, took %v", time.Since(start))
	}

	// 3. Saturate waiter queue -> excess concurrent caller rejected immediately.
	geocodeMu.Lock()
	geocodeNext = time.Now().Add(1500 * time.Millisecond)
	geocodeMu.Unlock()

	holderCtx, cancelHolders := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < cap(geocodeWaiters); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = fetchNominatimCatalonia(holderCtx, "waiter", 3)
		}()
	}
	// Wait briefly for all waiter slots to be occupied.
	deadline := time.Now().Add(500 * time.Millisecond)
	for len(geocodeWaiters) < cap(geocodeWaiters) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(geocodeWaiters) < cap(geocodeWaiters) {
		cancelHolders()
		wg.Wait()
		t.Fatalf("expected waiter queue to fill to %d, got %d", cap(geocodeWaiters), len(geocodeWaiters))
	}

	start = time.Now()
	_, err = fetchNominatimCatalonia(context.Background(), "overflow-caller", 3)
	cancelHolders()
	wg.Wait()
	if !errors.Is(err, errGeocodeQueueBusy) {
		t.Fatalf("want errGeocodeQueueBusy on saturated queue, got %v", err)
	}
	if time.Since(start) > 150*time.Millisecond {
		t.Fatalf("expected fast fail on saturated queue, took %v", time.Since(start))
	}
}

func TestGeocodeCataloniaSkipsCacheOnAbortedOrSaturatedLookup(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"lat":"41.5390","lon":"2.4445","name":"La Riera, 10","display_name":"La Riera, 10, Mataró","address":{"road":"La Riera","house_number":"10","city":"Mataró"}}]`))
	}))
	defer ts.Close()

	resetGeocodeState(t, ts.URL)

	var s *Server

	// 1. Cancelled context must not cache an empty result.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if hits := s.geocodeCataloniaWithAwait(cctx, "La Riera 10 Mataro", 5, nil); len(hits) != 0 {
		t.Fatalf("expected no hits on cancelled context, got %+v", hits)
	}

	// 2. Saturated queue must not cache an empty result.
	geocodeMu.Lock()
	geocodeNext = time.Now().Add(catGeocodeMaxWait + time.Second)
	geocodeMu.Unlock()
	if hits := s.geocodeCataloniaWithAwait(context.Background(), "La Riera 10 Mataro", 5, nil); len(hits) != 0 {
		t.Fatalf("expected no hits on saturated queue, got %+v", hits)
	}

	// 3. Once queue is clear, a valid lookup for the same query must hit Nominatim and cache it.
	geocodeMu.Lock()
	geocodeNext = time.Time{}
	geocodeMu.Unlock()
	h1 := s.geocodeCataloniaWithAwait(context.Background(), "La Riera 10 Mataro", 5, nil)
	if len(h1) != 1 || h1[0].Name != "La Riera, 10" {
		t.Fatalf("expected real Nominatim hit after aborted lookups, got %+v", h1)
	}
	h2 := s.geocodeCataloniaWithAwait(context.Background(), "la riera 10 mataro", 5, nil)
	if len(h2) != 1 || calls.Load() != 1 {
		t.Fatalf("expected valid hit to be cached (calls=1), got len=%d calls=%d", len(h2), calls.Load())
	}
}

func TestGeocodeRateLimiterBucket(t *testing.T) {
	l := newAPILimiter()
	if l.geocodeLimit != 30 {
		t.Fatalf("expected default geocodeLimit=30, got %d", l.geocodeLimit)
	}
	for i := 0; i < l.geocodeLimit; i++ {
		if retry := l.allow("GET", "/api/geocode", "198.51.100.7"); retry != 0 {
			t.Fatalf("geocode request %d unexpectedly limited (retry=%d)", i+1, retry)
		}
	}
	if retry := l.allow("GET", "/api/geocode", "198.51.100.7"); retry == 0 {
		t.Fatal("expected /api/geocode to be rate limited after geocodeLimit requests")
	}
	// General API endpoints remain available for the same IP up to l.limit.
	if retry := l.allow("GET", "/api/lines", "198.51.100.7"); retry != 0 {
		t.Fatalf("expected /api/lines to remain allowed after geocode bucket exhaustion, got retry=%d", retry)
	}
}

func TestHasNearbyGeocodeHit(t *testing.T) {
	// Plaça Catalunya, Barcelona (public landmark coordinates).
	hits := []geocodeHit{
		{Name: "Plaça Catalunya", Lat: 41.3870, Lon: 2.1700, Type: "address"},
	}
	if hasNearbyGeocodeHit(nil, 41.3870, 2.1700, 120) {
		t.Error("expected false for empty hits slice")
	}
	// ~55 m north of Plaça Catalunya -> within 120 m.
	if !hasNearbyGeocodeHit(hits, 41.3875, 2.1700, 120) {
		t.Error("expected true for point ~55 m away with radius 120 m")
	}
	// ~220 m north of Plaça Catalunya -> outside 120 m.
	if hasNearbyGeocodeHit(hits, 41.3890, 2.1700, 120) {
		t.Error("expected false for point ~220 m away with radius 120 m")
	}
}

func TestHGeocodeShortQueryAndUTF8Truncation(t *testing.T) {
	var seenQueries []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenQueries = append(seenQueries, r.URL.Query().Get("q"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"lat":"41.3870","lon":"2.1700","name":"Plaça Catalunya","display_name":"Plaça Catalunya, Barcelona","address":{"city":"Barcelona"}}]`))
	}))
	defer ts.Close()
	resetGeocodeState(t, ts.URL)

	s := newTestServer(t, nil)

	// Omitted q and short queries (<2 bytes) return empty results immediately without hitting Nominatim.
	shortCases := []struct {
		name      string
		path      string
		wantQuery string
	}{
		{name: "omitted_q", path: "/api/geocode", wantQuery: ""},
		{name: "empty_q", path: "/api/geocode?q=", wantQuery: ""},
		{name: "single_char", path: "/api/geocode?q=a", wantQuery: "a"},
		{name: "whitespace_only", path: "/api/geocode?q=%20", wantQuery: ""},
	}
	for _, tc := range shortCases {
		res := runHandlerReq(t, s, http.MethodGet, tc.path, nil, s.hGeocode)
		if res.status != 200 {
			t.Fatalf("%s (%s): status = %d, want 200", tc.name, tc.path, res.status)
		}
		var payload struct {
			Success bool   `json:"success"`
			Query   string `json:"query"`
			Results []any  `json:"results"`
		}
		if err := json.Unmarshal(res.body, &payload); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.name, err)
		}
		if !payload.Success || payload.Query != tc.wantQuery || len(payload.Results) != 0 {
			t.Errorf("%s: unexpected payload %s (want query=%q, results=[])", tc.name, string(res.body), tc.wantQuery)
		}
	}
	if len(seenQueries) != 0 {
		t.Fatalf("omitted/short queries should not call Nominatim, got %d calls (%v)", len(seenQueries), seenQueries)
	}

	// >160-byte UTF-8 query with 2-byte rune 'ç' (0xC3 0xA7) straddling byte 160.
	// 159 ASCII 'a' + "ç" + "bbb" = 164 bytes; byte 160 is the continuation byte 0xA7.
	longQ := strings.Repeat("a", 159) + "çbbb"
	res := runHandlerReq(t, s, http.MethodGet, "/api/geocode?q="+longQ, nil, s.hGeocode)
	if res.status != 200 {
		t.Fatalf("long query status = %d, want 200", res.status)
	}
	var longPayload struct {
		Success bool         `json:"success"`
		Query   string       `json:"query"`
		Results []geocodeHit `json:"results"`
	}
	if err := json.Unmarshal(res.body, &longPayload); err != nil {
		t.Fatalf("unmarshal long query: %v", err)
	}
	if !longPayload.Success {
		t.Fatalf("expected success=true, got %s", string(res.body))
	}
	if len(longPayload.Query) > 160 || !utf8.ValidString(longPayload.Query) || len(longPayload.Query) != 159 {
		t.Errorf("UTF-8 safe truncation failed: len=%d valid=%v", len(longPayload.Query), utf8.ValidString(longPayload.Query))
	}
	if len(longPayload.Results) != 1 || longPayload.Results[0].Name != "Plaça Catalunya" || longPayload.Results[0].Type != "address" {
		t.Errorf("unexpected results: %+v", longPayload.Results)
	}
}

func TestGeocodeCataloniaLocalStreetAndCatalogFallbackAndDedup(t *testing.T) {
	// Nominatim returns only 1 hit (< 3), triggering local street fallback and catalog stop supplementation.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"lat":"41.5390","lon":"2.4445","name":"La Riera","display_name":"La Riera, Mataró","address":{"city":"Mataró"}}]`))
	}))
	defer ts.Close()
	resetGeocodeState(t, ts.URL)

	// Pre-seed streetGeocoder cache (offline, no Photon call) and restore on cleanup.
	streetGeocoder.mu.Lock()
	origCache := streetGeocoder.cache
	origOrder := streetGeocoder.order
	origCatalog := streetGeocoder.stopsCatalog
	origCatalogSet := streetGeocoder.catalogSet
	streetGeocoder.cache = map[string]*geocodeEntry{
		"la riera": {
			ts: float64(nowMs()),
			results: []*Obj{
				O("name", "La Riera (dup <120m)", "cityName", "Mataró", "lat", 41.5392, "lon", 2.4445),    // ~22 m away -> deduped
				O("name", "Zero Coord Street", "cityName", "Mataró", "lat", 0.0, "lon", 0.0),              // skipped
				O("name", "   ", "cityName", "Mataró", "lat", 41.5450, "lon", 2.4500),                     // empty name -> skipped
				O("name", "Carrer de la Riera Nord", "cityName", "Mataró", "lat", 41.5440, "lon", 2.4445), // ~556 m away -> kept
			},
		},
	}
	streetGeocoder.order = []string{"la riera"}
	streetGeocoder.catalogSet = true
	streetGeocoder.mu.Unlock()
	t.Cleanup(func() {
		streetGeocoder.mu.Lock()
		streetGeocoder.cache = origCache
		streetGeocoder.order = origOrder
		streetGeocoder.stopsCatalog = origCatalog
		streetGeocoder.catalogSet = origCatalogSet
		streetGeocoder.mu.Unlock()
	})

	// Seed rtCatalog with two matching stops: one within 120m of Nominatim hit (deduped), one far away (included).
	setTestRTCatalogOp(t, "fgc", &rtCatalogOp{
		Lines: []rtRoute{{Code: "L6", Name: "La Riera Line"}},
		Profiles: map[string]*rtLineProfile{
			"L6": {
				Code: "L6",
				Directions: []rtLineDirection{
					{
						Stops: []*rtLineStop{
							{ID: "ST_NEAR", Name: "La Riera Estació", Lat: 41.5391, Lon: 2.4445}, // ~11 m -> deduped
							{ID: "ST_FAR", Name: "La Riera Sud", Lat: 41.5320, Lon: 2.4445},      // ~778 m -> kept
						},
					},
				},
			},
		},
	})

	s := newTestServer(t, nil)
	s.w.mu.Lock()
	hits := s.geocodeCataloniaWithAwait(context.Background(), "La Riera", 5, s.w.await)
	s.w.mu.Unlock()

	if len(hits) != 3 {
		t.Fatalf("expected 3 deduplicated hits (1 Nominatim + 1 local street + 1 catalog stop), got %d: %+v", len(hits), hits)
	}
	if hits[0].Name != "La Riera" || hits[0].Type != "address" {
		t.Errorf("hit[0] = %+v, want Nominatim La Riera", hits[0])
	}
	if hits[1].Name != "Carrer de la Riera Nord" || hits[1].Subtitle != "Mataró" || hits[1].Type != "address" {
		t.Errorf("hit[1] = %+v, want local street Carrer de la Riera Nord", hits[1])
	}
	if hits[2].Name != "La Riera Sud" || hits[2].Type != "stop" {
		t.Errorf("hit[2] = %+v, want catalog stop La Riera Sud", hits[2])
	}

	// Verify cached result respects a tighter limit.
	cachedLimited := s.geocodeCataloniaWithAwait(context.Background(), "la riera", 2, nil)
	if len(cachedLimited) != 2 {
		t.Fatalf("expected cached limit=2 to return 2 hits, got %d", len(cachedLimited))
	}
}

func TestGeocodeCataloniaUsesExpandedPhotonFallbackWhenNominatimBusy(t *testing.T) {
	const photonKey = "photon:photon.komoot.io"
	t.Cleanup(func() { upstreamGuard.recordSuccess(photonKey) })
	upstreamGuard.recordSuccess(photonKey)
	resetStreetGeocoder(t, streetGeocoder)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("Nominatim should not be called while queue is busy")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer ts.Close()
	resetGeocodeState(t, ts.URL)

	// Force Nominatim queue busy so geocodeCataloniaWithAwait falls back to Photon searchStreets.
	geocodeMu.Lock()
	geocodeNext = time.Now().Add(catGeocodeMaxWait + time.Second)
	geocodeMu.Unlock()

	stubDefaultTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("bbox") != cataloniaPhotonBBox {
			t.Errorf("Photon fallback bbox = %q, want %q", r.URL.Query().Get("bbox"), cataloniaPhotonBBox)
		}
		payload := `{
			"features": [
				{"properties": {"name": "Carrer de Balmes", "city": "Barcelona", "osm_id": 601}, "geometry": {"coordinates": [2.1598, 41.3912]}},
				{"properties": {"name": "Rambla Nova", "city": "Tarragona", "osm_id": 602}, "geometry": {"coordinates": [1.2445, 41.1189]}}
			]
		}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(payload)),
		}, nil
	})

	s := newTestServer(t, nil)
	s.w.mu.Lock()
	hits := s.geocodeCataloniaWithAwait(context.Background(), "Carrer de Balmes Barcelona", 4, s.w.await)
	s.w.mu.Unlock()

	if len(hits) != 2 {
		t.Fatalf("expected 2 Catalonia Photon fallback hits, got %d: %+v", len(hits), hits)
	}
	if hits[0].Name != "Carrer de Balmes" || hits[0].Subtitle != "Barcelona" || hits[0].Lat != 41.3912 || hits[0].Lon != 2.1598 {
		t.Errorf("unexpected hit[0]: %+v", hits[0])
	}
	if hits[1].Name != "Rambla Nova" || hits[1].Subtitle != "Tarragona" {
		t.Errorf("unexpected hit[1]: %+v", hits[1])
	}
}

func TestParseNominatimHitsEdgeCases(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		wantErr   bool
		wantCount int
		wantFirst *geocodeHit
	}{
		{
			name:    "invalid_json",
			raw:     `{not valid json`,
			wantErr: true,
		},
		{
			name:      "invalid_and_zero_coords_skipped",
			raw:       `[{"lat":"abc","lon":"2.15","name":"Bad Lat"},{"lat":"41.39","lon":"xyz","name":"Bad Lon"},{"lat":"0","lon":"0","name":"Null Island"}]`,
			wantCount: 0,
		},
		{
			name:      "road_only_without_name_or_house_number",
			raw:       `[{"lat":"41.3912","lon":"2.1598","name":"","display_name":"Carrer de Balmes, Barcelona","address":{"road":"Carrer de Balmes","city":"Barcelona"}}]`,
			wantCount: 1,
			wantFirst: &geocodeHit{Name: "Carrer de Balmes", Subtitle: "Barcelona", Lat: 41.3912, Lon: 2.1598, Type: "address"},
		},
		{
			name:      "name_preserved_when_road_has_no_house_number",
			raw:       `[{"lat":"41.3912","lon":"2.1598","name":"Casa Batlló","display_name":"Casa Batlló, Passeig de Gràcia, Barcelona","address":{"road":"Passeig de Gràcia","city":"Barcelona"}}]`,
			wantCount: 1,
			wantFirst: &geocodeHit{Name: "Casa Batlló", Subtitle: "Barcelona", Lat: 41.3912, Lon: 2.1598, Type: "address"},
		},
		{
			name:      "display_name_comma_fallback_for_primary_and_subtitle",
			raw:       `[{"lat":"41.5400","lon":"2.4450","name":"","display_name":"Parc Central, Mataró, Maresme, Catalunya","address":{}}]`,
			wantCount: 1,
			wantFirst: &geocodeHit{Name: "Parc Central", Subtitle: "Mataró,  Maresme", Lat: 41.5400, Lon: 2.4450, Type: "address"},
		},
		{
			name:      "display_name_without_comma_leaves_subtitle_empty",
			raw:       `[{"lat":"41.5400","lon":"2.4450","name":"","display_name":"Catalunya","address":{}}]`,
			wantCount: 1,
			wantFirst: &geocodeHit{Name: "Catalunya", Subtitle: "", Lat: 41.5400, Lon: 2.4450, Type: "address"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hits, err := parseNominatimHits([]byte(tc.raw))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (hits=%+v)", hits)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(hits) != tc.wantCount {
				t.Fatalf("got %d hits, want %d: %+v", len(hits), tc.wantCount, hits)
			}
			if tc.wantFirst != nil {
				got := hits[0]
				if got.Name != tc.wantFirst.Name || got.Subtitle != tc.wantFirst.Subtitle || got.Lat != tc.wantFirst.Lat || got.Lon != tc.wantFirst.Lon || got.Type != tc.wantFirst.Type {
					t.Errorf("got %+v, want %+v", got, *tc.wantFirst)
				}
			}
		})
	}
}

func TestGeocodeCataloniaCacheEviction(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"lat":"41.3912","lon":"2.1598","name":"Plaça Nova","display_name":"Plaça Nova, Barcelona","address":{"city":"Barcelona"}}]`))
	}))
	defer ts.Close()
	resetGeocodeState(t, ts.URL)

	var s *Server

	// 1. Seed cache to catGeocodeCacheMax with expired + fresh entries -> TTL pruning keeps fresh entries.
	geocodeMu.Lock()
	now := time.Now()
	for i := 0; i < catGeocodeCacheMax; i++ {
		at := now
		if i < 10 {
			at = now.Add(-catGeocodeCacheTTL - time.Minute)
		}
		geocodeCache["seed-"+strconv.Itoa(i)] = geocodeCacheEntry{at: at}
	}
	geocodeMu.Unlock()

	hits := s.geocodeCataloniaWithAwait(context.Background(), "Placa Nova Pruning", 5, nil)
	if len(hits) != 1 {
		t.Fatalf("expected 1 hit, got %+v", hits)
	}
	geocodeMu.Lock()
	gotLen := len(geocodeCache)
	_, expiredStillPresent := geocodeCache["seed-0"]
	_, freshStillPresent := geocodeCache["seed-10"]
	_, newEntryPresent := geocodeCache["placa nova pruning"]
	geocodeMu.Unlock()
	if gotLen != catGeocodeCacheMax-10+1 {
		t.Fatalf("cache len after TTL pruning = %d, want %d", gotLen, catGeocodeCacheMax-10+1)
	}
	if expiredStillPresent {
		t.Error("expected expired entry seed-0 to be pruned")
	}
	if !freshStillPresent || !newEntryPresent {
		t.Errorf("expected fresh entry and new entry to remain (fresh=%v new=%v)", freshStillPresent, newEntryPresent)
	}

	// 2. Seed cache to catGeocodeCacheMax with all fresh entries -> full cache reset, only new key remains.
	geocodeMu.Lock()
	geocodeCache = map[string]geocodeCacheEntry{}
	geocodeNext = time.Time{}
	now = time.Now()
	for i := 0; i < catGeocodeCacheMax; i++ {
		geocodeCache["fresh-"+strconv.Itoa(i)] = geocodeCacheEntry{at: now}
	}
	geocodeMu.Unlock()

	hits = s.geocodeCataloniaWithAwait(context.Background(), "Placa Nova Reset", 5, nil)
	if len(hits) != 1 {
		t.Fatalf("expected 1 hit, got %+v", hits)
	}
	geocodeMu.Lock()
	gotLen = len(geocodeCache)
	_, oldFreshPresent := geocodeCache["fresh-0"]
	_, resetEntryPresent := geocodeCache["placa nova reset"]
	geocodeMu.Unlock()
	if gotLen != 1 || oldFreshPresent || !resetEntryPresent {
		t.Fatalf("expected full cache reset with only new entry: len=%d old=%v new=%v", gotLen, oldFreshPresent, resetEntryPresent)
	}
}

func TestGeocodeCataloniaEdgeCases(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"lat":"41.5390","lon":"2.4445","name":"Rambla Centre","display_name":"Rambla Centre, Mataró","address":{"city":"Mataró"}}]`))
	}))
	defer ts.Close()
	resetGeocodeState(t, ts.URL)

	// 1. Punctuation-only query folds to "" and returns nil without upstream call.
	var nilSrv *Server
	if got := nilSrv.geocodeCataloniaWithAwait(context.Background(), "---!!!", 5, nil); got != nil {
		t.Fatalf("expected nil for punctuation-only query, got %+v", got)
	}
	if calls.Load() != 0 {
		t.Fatalf("punctuation-only query should not call upstream, got %d calls", calls.Load())
	}

	// 2. Zero-coordinate catalog stop is skipped and post-merge limit slicing caps total hits.
	setTestRTCatalogOp(t, "fgc", &rtCatalogOp{
		AgencyID: "fgc", Mode: "rail",
		Lines: []rtRoute{{Code: "L6", Name: "Rambla Line"}},
		Profiles: map[string]*rtLineProfile{
			"L6": {
				Code: "L6",
				Directions: []rtLineDirection{
					{
						Stops: []*rtLineStop{
							{ID: "ZERO_ST", Name: "Rambla Zero", Lat: 0, Lon: 0},
							{ID: "FAR_1", Name: "Rambla Nord", Lat: 41.5500, Lon: 2.4445},
							{ID: "FAR_2", Name: "Rambla Sud", Lat: 41.5200, Lon: 2.4445},
							{ID: "FAR_3", Name: "Rambla Est", Lat: 41.5390, Lon: 2.4700},
						},
					},
				},
			},
		},
	})

	hits := nilSrv.geocodeCataloniaWithAwait(context.Background(), "Rambla", 2, nil)
	if len(hits) != 2 {
		t.Fatalf("expected post-merge limit=2 to return 2 hits, got %d: %+v", len(hits), hits)
	}
	for _, h := range hits {
		if h.Lat == 0 && h.Lon == 0 {
			t.Errorf("zero-coordinate catalog stop should have been skipped: %+v", h)
		}
	}

	// 3. Invalid geocodeBase URL returns url.Parse error.
	geocodeBase = "://invalid-base-url"
	geocodeMu.Lock()
	geocodeNext = time.Time{}
	geocodeMu.Unlock()
	if _, err := fetchNominatimCatalonia(context.Background(), "Rambla", 3); err == nil {
		t.Fatal("expected error for invalid geocodeBase URL, got nil")
	}

	// 4. Truncated response body triggers io.ReadAll error.
	truncTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[{"lat":"41.39"`))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	}))
	defer truncTS.Close()
	geocodeBase = truncTS.URL
	geocodeMu.Lock()
	geocodeNext = time.Time{}
	geocodeMu.Unlock()
	if _, err := fetchNominatimCatalonia(context.Background(), "Rambla", 3); err == nil {
		t.Fatal("expected body read error on truncated HTTP response, got nil")
	}
}

func TestAcquireNominatimSlotContention(t *testing.T) {
	resetGeocodeState(t, "")

	// Helper to wait until a waiter enters geocodeWaiters.
	waitForWaiters := func(want int) {
		t.Helper()
		deadline := time.Now().Add(500 * time.Millisecond)
		for len(geocodeWaiters) < want && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
		}
		if len(geocodeWaiters) < want {
			t.Fatalf("timed out waiting for geocodeWaiters >= %d (got %d)", want, len(geocodeWaiters))
		}
	}

	// 1. Post-slot wait-cap bailout: caller passes pre-check with geocodeNext=zero,
	// blocks on geocodeSlot, then sees updated geocodeNext > waitDeadline upon slot release.
	geocodeSlot <- struct{}{}
	released := false
	releaseSlot := func() {
		if !released {
			released = true
			<-geocodeSlot
		}
	}
	defer releaseSlot()

	errCh := make(chan error, 1)
	ctx1, cancel1 := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel1()
	go func() {
		errCh <- acquireNominatimSlot(ctx1)
	}()
	waitForWaiters(1)

	geocodeMu.Lock()
	geocodeNext = time.Now().Add(catGeocodeMaxWait + time.Second)
	geocodeMu.Unlock()
	releaseSlot()

	if err := <-errCh; !errors.Is(err, errGeocodeQueueBusy) {
		t.Fatalf("post-slot wait-cap bailout: want errGeocodeQueueBusy, got %v", err)
	}

	// 2. Context cancellation while blocked waiting for geocodeSlot.
	geocodeMu.Lock()
	geocodeNext = time.Time{}
	geocodeMu.Unlock()
	geocodeSlot <- struct{}{}
	released = false

	ctx2, cancel2 := context.WithCancel(context.Background())
	go func() {
		errCh <- acquireNominatimSlot(ctx2)
	}()
	waitForWaiters(1)
	cancel2()
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		releaseSlot()
		t.Fatalf("cancel while waiting for slot: want context.Canceled, got %v", err)
	}
	releaseSlot()

	// 3. Context cancellation while sleeping on waitTimer for geocodeNext.
	geocodeMu.Lock()
	geocodeNext = time.Now().Add(300 * time.Millisecond)
	geocodeMu.Unlock()

	ctx3, cancel3 := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel3)
	if err := acquireNominatimSlot(ctx3); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel during waitTimer: want context.Canceled, got %v", err)
	}

	// 4. slotTimer expiry returns errGeocodeQueueBusy when slot stays held past catGeocodeMaxWait.
	geocodeMu.Lock()
	geocodeNext = time.Time{}
	geocodeMu.Unlock()
	geocodeSlot <- struct{}{}
	released = false

	if err := acquireNominatimSlot(context.Background()); !errors.Is(err, errGeocodeQueueBusy) {
		releaseSlot()
		t.Fatalf("slotTimer expiry: want errGeocodeQueueBusy, got %v", err)
	}
	releaseSlot()
}
