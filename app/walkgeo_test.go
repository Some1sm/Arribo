package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidLatLon(t *testing.T) {
	valid := [][]float64{
		{0, 0}, // zero coordinates are valid
		{41.54, 2.44},
		{-90, -180},
		{90, 180},
	}
	for _, p := range valid {
		if !validLatLon(p) {
			t.Fatalf("validLatLon(%v) = false, want true", p)
		}
	}

	invalid := [][]float64{
		nil,
		{},
		{41.54},
		{41.54, 2.44, 0},
		{90.001, 2.44},
		{-90.001, 2.44},
		{41.54, 180.001},
		{41.54, -180.001},
		{math.NaN(), 2.44},
		{41.54, math.Inf(1)},
	}
	for _, p := range invalid {
		if validLatLon(p) {
			t.Fatalf("validLatLon(%v) = true, want false", p)
		}
	}
}

func TestWalkServiceMoved(t *testing.T) {
	for raw, want := range map[string]string{
		"":                                  "",
		"https://api.openrouteservice.org":  "https://api.heigit.org/openrouteservice",
		"https://api.openrouteservice.org/": "https://api.heigit.org/openrouteservice",
		"https://api.heigit.org/openrouteservice": "https://api.heigit.org/openrouteservice",
		"http://ors.example:8080/ors":             "http://ors.example:8080/ors",
	} {
		if got := walkServiceURL(raw); got != want {
			t.Errorf("walkServiceURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestPedestrianRouterORSPayloadAndConversion(t *testing.T) {
	var gotPath, gotMethod, gotAuth string
	var gotCoords [][]float64
	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotPath = r.URL.Path
		gotMethod = r.Method
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Coordinates [][]float64 `json:"coordinates"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("unmarshal ORS request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotCoords = payload.Coordinates

		// Return GeoJSON [lon, lat] coordinates; walkgeo must convert back to [lat, lon].
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"features": [{
				"properties": {"summary": {"distance": 312.4, "duration": 230.2}},
				"geometry": {
					"type": "LineString",
					"coordinates": [[2.4400, 41.5400], [2.4420, 41.5410], [2.4440, 41.5420]]
				}
			}]
		}`))
	}))
	defer srv.Close()

	pr := &pedestrianRouter{
		url:      srv.URL,
		key:      "test-ors-key",
		timeout:  2 * time.Second,
		maxEntry: 256,
		cache:    map[string]*walkCacheEntry{},
		pending:  map[string]*walkFlight{},
	}

	from := []float64{41.5400, 2.4400}
	to := []float64{41.5420, 2.4440}
	budget := &walkBudget{remaining: 2}

	res, err := pr.route(context.Background(), from, to, 75, budget)
	if err != nil {
		t.Fatalf("pr.route returned error: %v", err)
	}
	if gotMethod != "POST" || gotPath != "/v2/directions/foot-walking/geojson" {
		t.Fatalf("ORS request = %s %s, want POST /v2/directions/foot-walking/geojson", gotMethod, gotPath)
	}
	if gotAuth != "test-ors-key" {
		t.Fatalf("Authorization = %q, want test-ors-key", gotAuth)
	}
	// Verify [lat, lon] -> [lon, lat] conversion in outgoing payload.
	if len(gotCoords) != 2 || gotCoords[0][0] != 2.4400 || gotCoords[0][1] != 41.5400 || gotCoords[1][0] != 2.4440 || gotCoords[1][1] != 41.5420 {
		t.Fatalf("ORS coordinates = %v, want [[2.44 41.54] [2.444 41.542]]", gotCoords)
	}
	if res.source != "openrouteservice" || res.approximate {
		t.Fatalf("res source=%q approximate=%v, want openrouteservice/false", res.source, res.approximate)
	}
	if res.distanceMeters != 313 {
		t.Fatalf("distanceMeters = %v, want 313 (ceil 312.4)", res.distanceMeters)
	}
	// Returned polyline must be converted back to internal [lat, lon].
	if len(res.polyline) != 3 {
		t.Fatalf("polyline len = %d, want 3", len(res.polyline))
	}
	mid := res.polyline[1].([]any)
	if mid[0] != 41.5410 || mid[1] != 2.4420 {
		t.Fatalf("polyline[1] = %v, want [41.541 2.442]", mid)
	}
	if budget.remaining != 1 {
		t.Fatalf("budget.remaining = %d, want 1", budget.remaining)
	}

	// Second call hits cache without another HTTP request or budget decrement.
	res2, err := pr.route(context.Background(), from, to, 75, budget)
	if err != nil || res2.approximate || hits.Load() != 1 || budget.remaining != 1 {
		t.Fatalf("cached call unexpected: err=%v approx=%v hits=%d budget=%d", err, res2.approximate, hits.Load(), budget.remaining)
	}
}

func TestPedestrianRouterFallbacksAndZeroCoords(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	pr := &pedestrianRouter{
		url:      srv.URL,
		timeout:  2 * time.Second,
		maxEntry: 256,
		cache:    map[string]*walkCacheEntry{},
		pending:  map[string]*walkFlight{},
	}

	// 1. Provider HTTP 500 falls back to labeled approximate result.
	resFail, err := pr.route(context.Background(), []float64{41.5400, 2.4400}, []float64{41.5420, 2.4440}, 75, &walkBudget{remaining: 2})
	if err != nil {
		t.Fatalf("provider failure returned error: %v", err)
	}
	if !resFail.approximate || resFail.source != "approximate" {
		t.Fatalf("provider failure fallback = %+v, want approximate=true source=approximate", resFail)
	}

	// 2. Exhausted budget falls back to labeled approximate without hitting ORS.
	beforeHits := hits.Load()
	resNoBudget, err := pr.route(context.Background(), []float64{41.5450, 2.4400}, []float64{41.5480, 2.4450}, 75, &walkBudget{remaining: 0})
	if err != nil {
		t.Fatalf("exhausted budget returned error: %v", err)
	}
	if !resNoBudget.approximate || resNoBudget.source != "approximate" {
		t.Fatalf("exhausted budget fallback = %+v, want approximate=true", resNoBudget)
	}
	if hits.Load() != beforeHits {
		t.Fatalf("exhausted budget unexpectedly made HTTP call (hits %d -> %d)", beforeHits, hits.Load())
	}

	// 3. Zero coordinates [0, 0] are accepted (not rejected as errInvalidWalk).
	prOffline := &pedestrianRouter{maxEntry: 256, cache: map[string]*walkCacheEntry{}, pending: map[string]*walkFlight{}}
	resZero, err := prOffline.route(context.Background(), []float64{0, 0}, []float64{0, 0.001}, 75, &walkBudget{remaining: 1})
	if err != nil {
		t.Fatalf("zero coordinates rejected: %v", err)
	}
	if !resZero.approximate || resZero.distanceMeters <= 0 {
		t.Fatalf("zero coordinates result unexpected: %+v", resZero)
	}

	// 4. Invalid inputs return errInvalidWalk.
	if _, err := prOffline.route(context.Background(), []float64{95, 0}, []float64{41.54, 2.44}, 75, &walkBudget{remaining: 1}); err != errInvalidWalk {
		t.Fatalf("invalid lat error = %v, want errInvalidWalk", err)
	}
	if _, err := prOffline.route(context.Background(), []float64{41.54, 2.44}, []float64{41.55, 2.45}, 0, &walkBudget{remaining: 1}); err != errInvalidWalk {
		t.Fatalf("zero speed error = %v, want errInvalidWalk", err)
	}
}

func TestPedestrianRouterLRUCacheBounds(t *testing.T) {
	pr := &pedestrianRouter{
		maxEntry: 256,
		cache:    map[string]*walkCacheEntry{},
		pending:  map[string]*walkFlight{},
	}

	for i := 0; i < 260; i++ {
		key := fmt.Sprintf("k-%03d", i)
		pr.cacheSet(key, &walkCacheEntry{expires: float64(nowMs()) + 60000})
	}

	if len(pr.cache) != 256 || len(pr.order) != 256 {
		t.Fatalf("cache len=%d order len=%d, want 256/256", len(pr.cache), len(pr.order))
	}
	// Oldest 4 keys (k-000..k-003) must be evicted.
	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("k-%03d", i)
		if _, ok := pr.cache[key]; ok {
			t.Fatalf("expected oldest key %q to be evicted", key)
		}
	}
	// Newest key and k-004 must still be present.
	if _, ok := pr.cache["k-004"]; !ok {
		t.Fatal("expected k-004 to remain in cache")
	}
	if _, ok := pr.cache["k-259"]; !ok {
		t.Fatal("expected k-259 to remain in cache")
	}

	// Updating k-004 refreshes its recency so k-005 is evicted on next insert.
	pr.cacheSet("k-004", &walkCacheEntry{expires: float64(nowMs()) + 60000})
	pr.cacheSet("k-260", &walkCacheEntry{expires: float64(nowMs()) + 60000})
	if len(pr.cache) != 256 {
		t.Fatalf("cache len after refresh+insert = %d, want 256", len(pr.cache))
	}
	if _, ok := pr.cache["k-004"]; !ok {
		t.Fatal("expected refreshed key k-004 to survive eviction")
	}
	if _, ok := pr.cache["k-005"]; ok {
		t.Fatal("expected stale key k-005 to be evicted after k-004 was refreshed")
	}
}

func stubDefaultTransport(t *testing.T, fn roundTripFunc) {
	t.Helper()
	orig := defaultHTTPClient.Transport
	defaultHTTPClient.Transport = fn
	t.Cleanup(func() {
		defaultHTTPClient.Transport = orig
	})
}

func resetStreetGeocoder(t *testing.T, g *streetGeocoderT) {
	t.Helper()
	g.mu.Lock()
	origCache := g.cache
	origOrder := g.order
	origCatalog := g.stopsCatalog
	origCatalogSet := g.catalogSet
	g.cache = map[string]*geocodeEntry{}
	g.order = nil
	g.stopsCatalog = nil
	g.catalogSet = false
	g.mu.Unlock()
	t.Cleanup(func() {
		g.mu.Lock()
		g.cache = origCache
		g.order = origOrder
		g.stopsCatalog = origCatalog
		g.catalogSet = origCatalogSet
		g.mu.Unlock()
	})
}

func TestPedestrianRouterFetchRouteValidationAndErrors(t *testing.T) {
	from := []float64{41.5400, 2.4400}
	to := []float64{41.5430, 2.4440}

	// 1. Invalid ORS URL scheme (and nil context).
	prBadURL := &pedestrianRouter{url: "ftp://ors.invalid", timeout: time.Second}
	if _, err := prBadURL.fetchRoute(nil, from, to); err == nil || !strings.Contains(err.Error(), "Invalid ORS URL") {
		t.Fatalf("invalid URL err = %v, want Invalid ORS URL", err)
	}

	// 2. Upstream cooldown guard short-circuits before making any HTTP call.
	cooldownHost := "ors-cooldown.test"
	cooldownKey := "ors:" + cooldownHost
	upstreamGuard.recordResponse(cooldownKey, &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}}, upstreamBackoffConfig{
		Base: time.Minute, Min: time.Minute, Max: time.Minute,
	})
	t.Cleanup(func() { upstreamGuard.recordSuccess(cooldownKey) })
	prCooldown := &pedestrianRouter{url: "https://" + cooldownHost, timeout: time.Second}
	if _, err := prCooldown.fetchRoute(context.Background(), from, to); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("cooldown err = %v, want Walking provider unavailable", err)
	}

	// 3. Invalid GeoJSON / oversized / malformed responses via httptest.NewServer.
	cases := []struct {
		name    string
		body    string
		wantErr string
	}{
		{
			name:    "oversized_body",
			body:    strings.Repeat("a", 270000),
			wantErr: "too large",
		},
		{
			name:    "malformed_json",
			body:    `{not json`,
			wantErr: "invalid",
		},
		{
			name:    "empty_features",
			body:    `{"features":[]}`,
			wantErr: "Invalid walking response",
		},
		{
			name:    "non_linestring_geometry",
			body:    `{"features":[{"properties":{"summary":{"distance":100,"duration":80}},"geometry":{"type":"Point","coordinates":[[2.44,41.54],[2.444,41.543]]}}]}`,
			wantErr: "Invalid walking response",
		},
		{
			name:    "single_coord",
			body:    `{"features":[{"properties":{"summary":{"distance":100,"duration":80}},"geometry":{"type":"LineString","coordinates":[[2.44,41.54]]}}]}`,
			wantErr: "Invalid walking response",
		},
		{
			name:    "malformed_coord_element",
			body:    `{"features":[{"properties":{"summary":{"distance":100,"duration":80}},"geometry":{"type":"LineString","coordinates":[["bad",41.54],[2.444,41.543]]}}]}`,
			wantErr: "Invalid walking response",
		},
		{
			name:    "out_of_range_coord",
			body:    `{"features":[{"properties":{"summary":{"distance":100,"duration":80}},"geometry":{"type":"LineString","coordinates":[[2.44,95.0],[2.444,41.543]]}}]}`,
			wantErr: "Invalid walking response",
		},
		{
			name:    "negative_summary_distance",
			body:    `{"features":[{"properties":{"summary":{"distance":-5,"duration":80}},"geometry":{"type":"LineString","coordinates":[[2.44,41.54],[2.444,41.543]]}}]}`,
			wantErr: "Invalid walking response",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			t.Cleanup(func() { upstreamGuard.recordSuccess("ors:" + upstreamHostKey(srv.URL)) })

			pr := &pedestrianRouter{
				url:      srv.URL,
				timeout:  2 * time.Second,
				maxEntry: 16,
				cache:    map[string]*walkCacheEntry{},
				pending:  map[string]*walkFlight{},
			}
			_, err := pr.fetchRoute(context.Background(), from, to)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestPedestrianRouterContextCancelAndInFlightDedup(t *testing.T) {
	from := []float64{41.5400, 2.4400}
	to := []float64{41.5430, 2.4440}

	// Pre-canceled context returns ctx.Err() immediately.
	prIdle := &pedestrianRouter{maxEntry: 16, cache: map[string]*walkCacheEntry{}, pending: map[string]*walkFlight{}}
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := prIdle.route(cctx, from, to, 75, &walkBudget{remaining: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled route err = %v, want context.Canceled", err)
	}

	// In-flight deduplication: second caller waits on pending flight; third caller cancels while waiting.
	started := make(chan struct{})
	release := make(chan struct{})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(started)
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"features": [{
				"properties": {"summary": {"distance": 210, "duration": 160}},
				"geometry": {"type": "LineString", "coordinates": [[2.4400, 41.5400], [2.4440, 41.5430]]}
			}]
		}`))
	}))
	defer srv.Close()
	t.Cleanup(func() { upstreamGuard.recordSuccess("ors:" + upstreamHostKey(srv.URL)) })

	pr := &pedestrianRouter{
		url:      srv.URL,
		timeout:  3 * time.Second,
		maxEntry: 16,
		cache:    map[string]*walkCacheEntry{},
		pending:  map[string]*walkFlight{},
	}

	var wg sync.WaitGroup
	var res1, res2 *walkResult
	var err1, err2 error
	wg.Add(1)
	go func() {
		defer wg.Done()
		res1, err1 = pr.route(context.Background(), from, to, 75, &walkBudget{remaining: 2})
	}()
	<-started

	// Joiner that cancels before flight finishes.
	cancelJoinCtx, cancelJoin := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelJoin()
	if _, err := pr.route(cancelJoinCtx, from, to, 75, &walkBudget{remaining: 2}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled pending waiter err = %v, want context.DeadlineExceeded", err)
	}

	// Joiner that waits for the in-flight request to complete.
	wg.Add(1)
	go func() {
		defer wg.Done()
		res2, err2 = pr.route(context.Background(), from, to, 75, &walkBudget{remaining: 2})
	}()
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()

	if err1 != nil || err2 != nil || res1 == nil || res2 == nil {
		t.Fatalf("in-flight dedup failed: err1=%v err2=%v res1=%v res2=%v", err1, err2, res1, res2)
	}
	if hits.Load() != 1 || res2.approximate || res2.distanceMeters != 210 {
		t.Fatalf("expected 1 HTTP hit and shared result, hits=%d res2=%+v", hits.Load(), res2)
	}

	// Context canceled during active HTTP fetch returns context error without caching failure.
	cancelFetchCtx, cancelFetch := context.WithCancel(context.Background())
	unblockCancelSrv := make(chan struct{})
	srvCancel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancelFetch()
		select {
		case <-r.Context().Done():
		case <-unblockCancelSrv:
		}
	}))
	defer func() {
		close(unblockCancelSrv)
		srvCancel.Close()
	}()
	prCancel := &pedestrianRouter{
		url:      srvCancel.URL,
		timeout:  3 * time.Second,
		maxEntry: 16,
		cache:    map[string]*walkCacheEntry{},
		pending:  map[string]*walkFlight{},
	}
	if _, err := prCancel.route(cancelFetchCtx, from, to, 75, &walkBudget{remaining: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled in-flight fetch err = %v, want context.Canceled", err)
	}
}

func TestStreetGeocoderFindNearestStopAndUTF16Count(t *testing.T) {
	g := &streetGeocoderT{cache: map[string]*geocodeEntry{}}

	// Empty catalog returns nil.
	if got := g.findNearestStop(41.5388, 2.4445); got != nil {
		t.Fatalf("empty catalog findNearestStop = %v, want nil", got)
	}

	g.setStopsCatalog([]*Obj{
		O("id", "bad", "name", "Bad Stop", "lat", "not-a-num", "lon", 2.4445),
		O("id", "far", "name", "Far Stop - 99", "lat", 41.5500, "lon", 2.4550, "directionText", "Nord"),
		O("id", "near", "name", "Plaça Santa Anna - 104", "latitude", 41.5390, "longitude", 2.4446),
	})

	nearest := g.findNearestStop(41.5388, 2.4445)
	if nearest == nil {
		t.Fatal("expected nearest stop, got nil")
	}
	if nearest.Str("id") != "near" || nearest.Str("name") != "Plaça Santa Anna" {
		t.Fatalf("unexpected nearest stop: %s", string(toJSON(nearest)))
	}
	if nearest.Num("walkingMinutes") < 1 {
		t.Fatalf("walkingMinutes = %v, want >= 1", nearest.Num("walkingMinutes"))
	}

	// Surrogate pair rune (>= 0x10000) counts as 2 UTF-16 code units.
	if got := utf16Count("A😀"); got != 3 {
		t.Fatalf("utf16Count(\"A😀\") = %d, want 3", got)
	}
}

func TestStreetGeocoderSearchStreetsOffline(t *testing.T) {
	const photonKey = "photon:photon.komoot.io"
	t.Cleanup(func() { upstreamGuard.recordSuccess(photonKey) })

	g := &streetGeocoderT{cache: map[string]*geocodeEntry{}}

	// 1. Short query guard (< 2 UTF-16 code units) makes no HTTP call.
	stubDefaultTransport(t, func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected HTTP call for short query: %s", r.URL.String())
		return nil, nil
	})
	if res := g.searchStreets(" a ", 5, nil); len(res) != 0 {
		t.Fatalf("short query returned %d results, want 0", len(res))
	}

	// 2. Cooldown guard returns empty without HTTP call.
	upstreamGuard.recordResponse(photonKey, &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{}}, upstreamBackoffConfig{
		Base: time.Minute, Min: time.Minute, Max: time.Minute,
	})
	if res := g.searchStreets("La Riera", 5, nil); len(res) != 0 {
		t.Fatalf("cooldown query returned %d results, want 0", len(res))
	}
	upstreamGuard.recordSuccess(photonKey)

	// 3. Transport error, non-2xx, oversized body, malformed JSON, null root, null feature.
	errorPayloads := []struct {
		name   string
		status int
		body   string
		err    error
	}{
		{"transport_err", 0, "", errors.New("offline dial blocked")},
		{"http_502", http.StatusBadGateway, `{"error":"bad gateway"}`, nil},
		{"oversized", http.StatusOK, strings.Repeat("x", (1<<20)+100), nil},
		{"malformed_json", http.StatusOK, `{bad`, nil},
		{"null_root", http.StatusOK, `null`, nil},
		{"null_feature", http.StatusOK, `{"features":[null]}`, nil},
	}
	for _, tc := range errorPayloads {
		t.Run(tc.name, func(t *testing.T) {
			upstreamGuard.recordSuccess(photonKey)
			stubDefaultTransport(t, func(r *http.Request) (*http.Response, error) {
				if tc.err != nil {
					return nil, tc.err
				}
				return &http.Response{
					StatusCode: tc.status,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(tc.body)),
				}, nil
			})
			if res := g.searchStreets("Query "+tc.name, 5, nil); len(res) != 0 {
				t.Fatalf("%s returned %d results, want 0", tc.name, len(res))
			}
		})
	}
	upstreamGuard.recordSuccess(photonKey)

	// 4. Full feature parsing, Catalonia bbox filtering, deduplication, 2000m nearest-stop cap,
	// Photon relevance ordering, diacritic cache hit, and limit slicing.
	var calls atomic.Int32
	stubDefaultTransport(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		qv := r.URL.Query()
		if qv.Get("bbox") != cataloniaPhotonBBox {
			t.Errorf("Photon bbox = %q, want %q", qv.Get("bbox"), cataloniaPhotonBBox)
		}
		if qv.Has("lat") || qv.Has("lon") {
			t.Errorf("Photon request unexpectedly includes Mataró lat/lon bias: %s", r.URL.RawQuery)
		}
		payload := `{
			"features": [
				{"geometry": {"coordinates": [2.4445]}},
				{"properties": {"name": "Gran Via", "city": "Madrid"}, "geometry": {"coordinates": [-3.7038, 40.4168]}},
				{"properties": {"name": ""}, "geometry": {"coordinates": [2.4445, 41.5388]}},
				{"properties": {"name": 12345}, "geometry": {"coordinates": [2.4445, 41.5388]}},
				{"properties": {"name": "   "}, "geometry": {"coordinates": [2.4445, 41.5388]}},
				{"properties": {"name": "Carrer de Balmes", "city": "Barcelona", "osm_id": 100}, "geometry": {"coordinates": [2.1598, 41.3912]}},
				{"properties": {"name": "Carrer Argentona", "city": "Argentona", "osm_id": 101}, "geometry": {"coordinates": [2.4010, 41.5550]}},
				{"properties": {"street": "Camí Sense Ciutat", "city": 999}, "geometry": {"coordinates": [2.8214, 41.9794]}},
				{"properties": {"name": "La Riera", "locality": "Mataró", "osm_id": 303}, "geometry": {"coordinates": [2.4446, 41.5390]}},
				{"properties": {"name": "La Riera", "city": "Mataró", "osm_id": 304}, "geometry": {"coordinates": [2.4447, 41.5391]}}
			]
		}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(payload)),
		}, nil
	})

	catalogCalled := 0
	catalogFn := func() []*Obj {
		catalogCalled++
		return []*Obj{
			O("id", "S1", "name", "Plaça Santa Anna - 1", "lat", 41.5389, "lon", 2.4445),
		}
	}

	res := g.searchStreets("La Ríera", 3, catalogFn)
	if catalogCalled != 1 {
		t.Fatalf("catalogFn calls = %d, want 1", catalogCalled)
	}
	if len(res) != 3 {
		t.Fatalf("expected 3 results, got %d", len(res))
	}
	// Photon relevance order is preserved (no Mataró-first reordering); Madrid is filtered out.
	if res[0].Str("name") != "Carrer de Balmes" || res[1].Str("name") != "Carrer Argentona" || res[2].Str("name") != "Camí Sense Ciutat" {
		t.Fatalf("unexpected order: [%s, %s, %s]", res[0].Str("name"), res[1].Str("name"), res[2].Str("name"))
	}
	// Barcelona and Argentona are >2000m from the Mataró stop, so nearestStop is nil and city subtitle is shown.
	if res[0].ObjAt("nearestStop") != nil || res[0].Str("subtitle") != "Carrer • Barcelona" || res[0].Str("cityName") != "Barcelona" {
		t.Fatalf("unexpected Barcelona result: %s", string(toJSON(res[0])))
	}
	if res[1].ObjAt("nearestStop") != nil || res[1].Str("subtitle") != "Carrer • Argentona" {
		t.Fatalf("unexpected Argentona result: %s", string(toJSON(res[1])))
	}
	// Missing/non-string city metadata does NOT default to "Mataró".
	if res[2].Str("cityName") != "" || res[2].Str("subtitle") != "Carrer" || res[2].ObjAt("nearestStop") != nil || !strings.HasPrefix(res[2].Str("id"), "street_") {
		t.Fatalf("unexpected missing-city result on res[2]: %s", string(toJSON(res[2])))
	}

	// Diacritic-stripped cache hit with tighter limit (2) and larger limit (4) makes no extra HTTP call.
	cached := g.searchStreets("la riera", 2, catalogFn)
	if len(cached) != 2 || calls.Load() != 1 {
		t.Fatalf("expected cached slice of 2 with 1 HTTP call, got len=%d calls=%d", len(cached), calls.Load())
	}
	cachedAll := g.searchStreets("la riera", 5, catalogFn)
	// Duplicate "La Riera" in Mataró is deduplicated, leaving 4 unique Catalonia results.
	if len(cachedAll) != 4 || calls.Load() != 1 || cachedAll[3].Str("name") != "La Riera" {
		t.Fatalf("expected all 4 deduplicated cached results with 1 HTTP call, got len=%d calls=%d", len(cachedAll), calls.Load())
	}
	// Mataró street within 2000m of a catalog stop keeps nearestStop walking metadata.
	if cachedAll[3].ObjAt("nearestStop") == nil || !strings.Contains(cachedAll[3].Str("subtitle"), "Plaça Santa Anna") {
		t.Fatalf("expected Mataró nearestStop subtitle on cachedAll[3], got %s", string(toJSON(cachedAll[3])))
	}

	// 5. LRU eviction at geocodeCacheMax (250) and refresh of expired existing key.
	g.mu.Lock()
	g.cache = map[string]*geocodeEntry{}
	g.order = nil
	for i := 0; i < geocodeCacheMax; i++ {
		k := fmt.Sprintf("old-%03d", i)
		g.cache[k] = &geocodeEntry{ts: float64(nowMs()), results: []*Obj{}}
		g.order = append(g.order, k)
	}
	// Mark an existing key as expired so re-querying refreshes its position in g.order.
	g.cache["old-001"].ts = float64(nowMs()) - geocodeCacheTTLms - 1000
	g.mu.Unlock()

	_ = g.searchStreets("fresh-entry", 2, nil)
	g.mu.Lock()
	_, hasOld0 := g.cache["old-000"]
	_, hasFresh := g.cache["fresh-entry"]
	cacheLen := len(g.cache)
	g.mu.Unlock()
	if hasOld0 || !hasFresh || cacheLen != geocodeCacheMax {
		t.Fatalf("LRU eviction failed: hasOld0=%v hasFresh=%v len=%d", hasOld0, hasFresh, cacheLen)
	}

	// Re-query expired existing key "old-001" to hit the existing-key order refresh branch.
	_ = g.searchStreets("old-001", 2, nil)
	g.mu.Lock()
	lastKey := g.order[len(g.order)-1]
	g.mu.Unlock()
	if lastKey != "old-001" {
		t.Fatalf("expected refreshed key old-001 at tail of order, got %q", lastKey)
	}

	// 6. Test searchStreets when catalog is empty (nearestStop == nil -> "Carrer • <city>" subtitle).
	gNoStops := &streetGeocoderT{cache: map[string]*geocodeEntry{}, catalogSet: true}
	resNoStops := gNoStops.searchStreets("La Riera", 2, nil)
	if len(resNoStops) != 2 {
		t.Fatalf("expected 2 results without stops catalog, got %d", len(resNoStops))
	}
	if !strings.HasPrefix(resNoStops[0].Str("subtitle"), "Carrer • ") {
		t.Fatalf("expected fallback street subtitle, got %q", resNoStops[0].Str("subtitle"))
	}
}

func TestStreetGeocoderPreservesCataloniaOrderAndCachesAllFeaturesBeforeSlicing(t *testing.T) {
	const photonKey = "photon:photon.komoot.io"
	t.Cleanup(func() { upstreamGuard.recordSuccess(photonKey) })
	upstreamGuard.recordSuccess(photonKey)

	g := &streetGeocoderT{cache: map[string]*geocodeEntry{}}

	var calls atomic.Int32
	stubDefaultTransport(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		var payload string
		if strings.Contains(r.URL.RawQuery, "OutsideCatalonia") {
			payload = `{
				"features": [
					{"properties": {"name": "Gran Via", "city": "Madrid", "osm_id": 901}, "geometry": {"coordinates": [-3.7038, 40.4168]}}
				]
			}`
		} else {
			// Barcelona feature appears BEFORE Mataró feature in Photon's relevance-ranked response.
			payload = `{
				"features": [
					{"properties": {"name": "Carrer de Balmes", "city": "Barcelona", "osm_id": 501}, "geometry": {"coordinates": [2.1598, 41.3912]}},
					{"properties": {"name": "Carrer de Balmes", "city": "Mataró", "osm_id": 502}, "geometry": {"coordinates": [2.4446, 41.5390]}},
					{"properties": {"name": "Carrer de Balmes", "city": "Girona", "osm_id": 503}, "geometry": {"coordinates": [2.8214, 41.9794]}}
				]
			}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(payload)),
		}, nil
	})

	catalogFn := func() []*Obj {
		return []*Obj{
			O("id", "S1", "name", "Plaça Santa Anna - 1", "lat", 41.5389, "lon", 2.4445),
		}
	}

	// First call with limit=1 (like geocodeEndpoint during /api/plan) must preserve
	// Barcelona as the top match instead of boosting Mataró ahead of it.
	one := g.searchStreets("Carrer de Balmes, Barcelona", 1, catalogFn)
	if calls.Load() != 1 {
		t.Fatalf("HTTP calls = %d, want 1", calls.Load())
	}
	if len(one) != 1 {
		t.Fatalf("limit=1 returned %d results, want 1", len(one))
	}
	if one[0].Str("cityName") != "Barcelona" || one[0].Str("name") != "Carrer de Balmes" || one[0].ObjAt("nearestStop") != nil {
		t.Fatalf("limit=1 returned %s, want Carrer de Balmes (Barcelona) without nearestStop", string(toJSON(one[0])))
	}

	// Follow-up call with limit=4 hits cache and returns all 3 Catalonia matches in Photon order.
	four := g.searchStreets("carrer de balmes, barcelona", 4, catalogFn)
	if calls.Load() != 1 {
		t.Fatalf("expected cache hit with 1 total HTTP call, got %d", calls.Load())
	}
	if len(four) != 3 {
		t.Fatalf("limit=4 returned %d results, want 3", len(four))
	}
	if four[0].Str("id") != "street_501" || four[1].Str("id") != "street_502" || four[2].Str("id") != "street_503" {
		t.Fatalf("unexpected cached order: [%s, %s, %s]", four[0].Str("id"), four[1].Str("id"), four[2].Str("id"))
	}
	if four[1].ObjAt("nearestStop") == nil || four[2].ObjAt("nearestStop") != nil {
		t.Fatalf("expected nearestStop only for Mataró hit: mataro=%v girona=%v", four[1].ObjAt("nearestStop"), four[2].ObjAt("nearestStop"))
	}

	// Edge cases: limit <= 0 returns empty slice safely without panic.
	if got := g.searchStreets("carrer de balmes, barcelona", 0, catalogFn); len(got) != 0 {
		t.Fatalf("limit=0 returned %d results, want 0", len(got))
	}
	if got := g.searchStreets("carrer de balmes, barcelona", -1, catalogFn); len(got) != 0 {
		t.Fatalf("limit=-1 returned %d results, want 0", len(got))
	}

	// Edge case: zero valid features after Catalonia bbox filtering returns empty slice.
	if got := g.searchStreets("OutsideCatalonia", 4, catalogFn); len(got) != 0 {
		t.Fatalf("outside-Catalonia query returned %d results, want 0", len(got))
	}
}

func TestPedestrianRouterFallbackDetourFactor(t *testing.T) {
	if streetWalkDetour != 1.25 || railWalkDetour != streetWalkDetour {
		t.Fatalf("detour constants mismatch: streetWalkDetour=%v railWalkDetour=%v, want 1.25", streetWalkDetour, railWalkDetour)
	}

	// Build two points separated by exactly ~320m straight-line distance.
	from := []float64{41.5400, 2.4400}
	dLat320 := 320.0 / (6371000.0 * math.Pi / 180.0)
	to320 := []float64{from[0] + dLat320, from[1]}
	straight := distM(from[0], from[1], to320[0], to320[1])
	if math.Abs(straight-320.0) > 0.01 {
		t.Fatalf("test fixture straight-line distance = %.4f, want 320.0", straight)
	}

	// 1. Offline / fallback route applies 1.25x street detour to both distance and duration.
	prOffline := &pedestrianRouter{maxEntry: 16, cache: map[string]*walkCacheEntry{}, pending: map[string]*walkFlight{}}
	res, err := prOffline.route(context.Background(), from, to320, 80, &walkBudget{remaining: 1})
	if err != nil {
		t.Fatalf("offline route error: %v", err)
	}
	if !res.approximate || res.source != "approximate" {
		t.Fatalf("expected approximate fallback, got source=%q approximate=%v", res.source, res.approximate)
	}
	if res.distanceMeters != 400 {
		t.Fatalf("fallback distanceMeters = %v, want 400 (320 * 1.25)", res.distanceMeters)
	}
	if res.durationSeconds != 300 {
		t.Fatalf("fallback durationSeconds = %v, want 300 (ceil(400 / 80 * 60))", res.durationSeconds)
	}

	// 2. Same-point and sub-1m legs short-circuit without calling ORS (even if 0.85 * 1.25 > 1).
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"features": [{
				"properties": {"summary": {"distance": 350, "duration": 260}},
				"geometry": {"type": "LineString", "coordinates": [[2.4400, 41.5400], [2.4400, 41.5429]]}
			}]
		}`))
	}))
	defer srv.Close()
	t.Cleanup(func() { upstreamGuard.recordSuccess("ors:" + upstreamHostKey(srv.URL)) })

	prOnline := &pedestrianRouter{
		url:      srv.URL,
		timeout:  2 * time.Second,
		maxEntry: 16,
		cache:    map[string]*walkCacheEntry{},
		pending:  map[string]*walkFlight{},
	}

	sameRes, err := prOnline.route(context.Background(), from, from, 80, &walkBudget{remaining: 4})
	if err != nil {
		t.Fatalf("same-point route error: %v", err)
	}
	if sameRes.distanceMeters != 0 || sameRes.durationSeconds != 0 || hits.Load() != 0 {
		t.Fatalf("same-point unexpected: dist=%v dur=%v hits=%d", sameRes.distanceMeters, sameRes.durationSeconds, hits.Load())
	}

	dLatSub1m := 0.85 / (6371000.0 * math.Pi / 180.0)
	sub1mTo := []float64{from[0] + dLatSub1m, from[1]}
	if d := distM(from[0], from[1], sub1mTo[0], sub1mTo[1]); d >= 1 {
		t.Fatalf("sub-1m fixture dist = %.4f, want < 1", d)
	}
	sub1mRes, err := prOnline.route(context.Background(), from, sub1mTo, 80, &walkBudget{remaining: 4})
	if err != nil {
		t.Fatalf("sub-1m route error: %v", err)
	}
	if !sub1mRes.approximate || hits.Load() != 0 {
		t.Fatalf("sub-1m leg should short-circuit without ORS call: approx=%v hits=%d", sub1mRes.approximate, hits.Load())
	}

	// 3. ORS-routed results are NOT multiplied by streetWalkDetour.
	orsRes, err := prOnline.route(context.Background(), from, to320, 80, &walkBudget{remaining: 4})
	if err != nil {
		t.Fatalf("ORS route error: %v", err)
	}
	if orsRes.approximate || orsRes.source != "openrouteservice" {
		t.Fatalf("expected ORS result, got %+v", orsRes)
	}
	if orsRes.distanceMeters != 350 {
		t.Fatalf("ORS distanceMeters = %v, want 350 (no 1.25x detour applied)", orsRes.distanceMeters)
	}
	wantORSDur := math.Max(260, math.Ceil(350.0/80.0*60.0))
	if orsRes.durationSeconds != wantORSDur {
		t.Fatalf("ORS durationSeconds = %v, want %v", orsRes.durationSeconds, wantORSDur)
	}
}

func TestStreetGeocoderCacheEvictionAndRefreshNoRetention(t *testing.T) {
	const photonKey = "photon:photon.komoot.io"
	upstreamGuard.recordSuccess(photonKey)
	t.Cleanup(func() { upstreamGuard.recordSuccess(photonKey) })

	stubDefaultTransport(t, func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"features":[]}`)),
		}, nil
	})

	g := &streetGeocoderT{
		cache:      make(map[string]*geocodeEntry, geocodeCacheMax),
		order:      make([]string, 0, geocodeCacheMax),
		catalogSet: true,
	}
	now := float64(nowMs())
	for i := 0; i < geocodeCacheMax; i++ {
		k := fmt.Sprintf("key-%03d", i)
		g.cache[k] = &geocodeEntry{ts: now, results: []*Obj{}}
		g.order = append(g.order, k)
	}
	steadyCap := cap(g.order)

	// Steady-state evictions: insert 50 new keys at full capacity.
	for i := 0; i < 50; i++ {
		_ = g.searchStreets(fmt.Sprintf("new-%03d", i), 2, nil)
	}
	if len(g.cache) != geocodeCacheMax || len(g.order) != geocodeCacheMax {
		t.Fatalf("cache=%d order=%d, want %d", len(g.cache), len(g.order), geocodeCacheMax)
	}
	if cap(g.order) != steadyCap {
		t.Fatalf("steady-state evictions grew g.order cap from %d to %d", steadyCap, cap(g.order))
	}
	if g.order[0] != "key-050" || g.order[len(g.order)-1] != "new-049" {
		t.Fatalf("unexpected order bounds after evictions: first=%q last=%q", g.order[0], g.order[len(g.order)-1])
	}

	// Refresh an expired non-head existing key while below capacity to exercise the in-place shift branch.
	g.mu.Lock()
	delete(g.cache, g.order[0])
	copy(g.order, g.order[1:])
	g.order[len(g.order)-1] = ""
	g.order = g.order[:len(g.order)-1]
	g.cache["key-100"].ts = now - geocodeCacheTTLms - 1000
	g.mu.Unlock()

	_ = g.searchStreets("key-100", 2, nil)
	if cap(g.order) != steadyCap {
		t.Fatalf("existing-key refresh grew g.order cap from %d to %d", steadyCap, cap(g.order))
	}
	if g.order[len(g.order)-1] != "key-100" {
		t.Fatalf("expected refreshed key-100 at tail, got %q", g.order[len(g.order)-1])
	}
	// Ensure no duplicate "key-100" and vacated tail slots in backing array are cleared.
	seen := 0
	for _, k := range g.order {
		if k == "key-100" {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("expected key-100 once in g.order, saw %d", seen)
	}
	backing := g.order[:cap(g.order)]
	for i := len(g.order); i < len(backing); i++ {
		if backing[i] != "" {
			t.Fatalf("vacated backing slot %d not cleared: %q", i, backing[i])
		}
	}
}

// Adding a walk forgets the expired ones.
func TestWalkCacheDropsExpired(t *testing.T) {
	pr := &pedestrianRouter{maxEntry: 256, cache: map[string]*walkCacheEntry{}}
	later := float64(nowMs()) + 60000
	pr.cacheSet("a", &walkCacheEntry{expires: later})
	pr.cacheSet("old", &walkCacheEntry{expires: float64(nowMs()) - 1})
	pr.cacheSet("b", &walkCacheEntry{expires: later})
	if len(pr.cache) != 2 || !slices.Equal(pr.order, []string{"a", "b"}) {
		t.Fatalf("kept %d walks, order %v", len(pr.cache), pr.order)
	}
}
