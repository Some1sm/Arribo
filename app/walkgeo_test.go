package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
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
