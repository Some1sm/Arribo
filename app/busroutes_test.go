package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBusRoutesEncodedAndRaw(t *testing.T) {
	s := newNetworkVehiclesTestServer(t, nil)

	recEnc := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", nil)
	if recEnc.Code != http.StatusOK {
		t.Fatalf("enc=1 status = %d, want 200; body=%s", recEnc.Code, recEnc.Body.String())
	}
	var encPayload struct {
		Success bool `json:"success"`
		Lines   []struct {
			ID           string  `json:"id"`
			Code         string  `json:"code"`
			Name         string  `json:"name"`
			Color        string  `json:"color"`
			Enc          string  `json:"enc"`
			SecondaryEnc *string `json:"secondaryEnc"`
			Coords       any     `json:"coords"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(recEnc.Body.Bytes(), &encPayload); err != nil {
		t.Fatalf("unmarshal enc=1 payload: %v", err)
	}
	if !encPayload.Success {
		t.Fatalf("expected success=true")
	}
	if len(encPayload.Lines) != 8 {
		t.Fatalf("expected 8 Mataró lines, got %d", len(encPayload.Lines))
	}
	for _, l := range encPayload.Lines {
		if l.ID == "" || l.Code == "" || l.Color == "" || l.Enc == "" {
			t.Fatalf("incomplete encoded line metadata: %+v", l)
		}
		if l.Coords != nil {
			t.Fatalf("expected enc=1 response to omit raw coords for line %s", l.Code)
		}
	}

	recRaw := serveReq(s, http.MethodGet, "/api/network/bus-routes", nil)
	if recRaw.Code != http.StatusOK {
		t.Fatalf("raw status = %d, want 200; body=%s", recRaw.Code, recRaw.Body.String())
	}
	var rawPayload struct {
		Success bool `json:"success"`
		Lines   []struct {
			ID              string       `json:"id"`
			Code            string       `json:"code"`
			Coords          [][2]float64 `json:"coords"`
			SecondaryCoords [][2]float64 `json:"secondaryCoords"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(recRaw.Body.Bytes(), &rawPayload); err != nil {
		t.Fatalf("unmarshal raw payload: %v", err)
	}
	if !rawPayload.Success || len(rawPayload.Lines) != 8 {
		t.Fatalf("expected 8 raw Mataró lines, got success=%v count=%d", rawPayload.Success, len(rawPayload.Lines))
	}
	for _, l := range rawPayload.Lines {
		if len(l.Coords) < 2 {
			t.Fatalf("line %s missing primary coords", l.Code)
		}
	}
	if recEnc.Body.Len() >= recRaw.Body.Len() {
		t.Fatalf("expected enc=1 payload (%d B) to be smaller than raw (%d B)", recEnc.Body.Len(), recRaw.Body.Len())
	}
}

func TestBusRoutesGzipETagAndCacheHit(t *testing.T) {
	s := newNetworkVehiclesTestServer(t, nil)

	// 1. First request with Accept-Encoding: gzip -> 200, gzipped body, ETag, Cache-Control.
	rec1 := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", map[string]string{
		"Accept-Encoding": "gzip",
	})
	if rec1.Code != http.StatusOK {
		t.Fatalf("first gzip status = %d, want 200", rec1.Code)
	}
	if got := rec1.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if got := rec1.Header().Get("Cache-Control"); got != "public, max-age=120" {
		t.Fatalf("Cache-Control = %q, want public, max-age=120", got)
	}
	if vary := strings.ToLower(rec1.Header().Get("Vary")); !strings.Contains(vary, "accept-encoding") {
		t.Fatalf("Vary = %q, want Accept-Encoding", rec1.Header().Get("Vary"))
	}
	etagGz := rec1.Header().Get("ETag")
	if etagGz == "" {
		t.Fatal("expected non-empty ETag on gzipped response")
	}

	gr, err := gzip.NewReader(bytes.NewReader(rec1.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	plainBytes, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil {
		t.Fatalf("read gzipped body: %v", err)
	}
	var decoded struct {
		Success bool  `json:"success"`
		Lines   []any `json:"lines"`
	}
	if err := json.Unmarshal(plainBytes, &decoded); err != nil {
		t.Fatalf("unmarshal gunzipped JSON: %v", err)
	}
	if !decoded.Success || len(decoded.Lines) != 8 {
		t.Fatalf("unexpected decoded payload: success=%v lines=%d", decoded.Success, len(decoded.Lines))
	}

	// Verify cache entry was stored and timestamp is preserved on cache hit.
	busRoutesEncCache.mu.RLock()
	cachedAt := busRoutesEncCache.at
	hasGz := len(busRoutesEncCache.gz) > 0
	busRoutesEncCache.mu.RUnlock()
	if !hasGz || cachedAt.IsZero() {
		t.Fatal("expected busRoutesEncCache to be populated with gzipped bytes")
	}

	// 2. Warm cache hit with matching If-None-Match -> 304 Not Modified.
	rec304 := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", map[string]string{
		"Accept-Encoding": "gzip",
		"If-None-Match":   etagGz,
	})
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("gzip If-None-Match status = %d, want 304", rec304.Code)
	}
	busRoutesEncCache.mu.RLock()
	cachedAtAfter := busRoutesEncCache.at
	busRoutesEncCache.mu.RUnlock()
	if !cachedAtAfter.Equal(cachedAt) {
		t.Fatalf("expected cache hit without rebuild (at changed %v -> %v)", cachedAt, cachedAtAfter)
	}

	// 3. Warm cache hit without Accept-Encoding -> plain JSON + raw ETag + 304 check.
	recPlain := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", nil)
	if recPlain.Code != http.StatusOK {
		t.Fatalf("plain status = %d, want 200", recPlain.Code)
	}
	if got := recPlain.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("plain Content-Encoding = %q, want empty", got)
	}
	etagRaw := recPlain.Header().Get("ETag")
	if etagRaw == "" {
		t.Fatal("expected non-empty raw ETag")
	}
	recPlain304 := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", map[string]string{
		"If-None-Match": etagRaw,
	})
	if recPlain304.Code != http.StatusNotModified {
		t.Fatalf("plain If-None-Match status = %d, want 304", recPlain304.Code)
	}
}

func TestBusRoutesPartialLineHandling(t *testing.T) {
	s := newNetworkVehiclesTestServer(t, nil)

	// Simulate partial startup: drop line 3's static template and route geometry,
	// and inject an unresolvable line id into the registry cache.
	s.w.tracker.staticLineCache.Delete("3_both")
	delete(s.w.tracker.routesByID, "3")
	all := s.registry.getAllLines()
	s.registry.cachedLines = append(append([]any{}, all...), O("id", "unknown_line", "code", "X99", "name", "Broken"))
	s.registry.hasCache = true

	rec := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("partial-line status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Success bool `json:"success"`
		Lines   []struct {
			ID   string `json:"id"`
			Code string `json:"code"`
			Enc  string `json:"enc"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal partial-line response: %v", err)
	}
	if !payload.Success {
		t.Fatal("expected success=true for partial-line response")
	}
	if len(payload.Lines) != 7 {
		t.Fatalf("expected 7 remaining valid lines, got %d", len(payload.Lines))
	}
	for _, l := range payload.Lines {
		if l.ID == "3" || l.ID == "unknown_line" {
			t.Fatalf("unexpected unavailable line in response: %+v", l)
		}
		if l.Enc == "" {
			t.Fatalf("expected non-empty enc for line %s", l.Code)
		}
	}
}

func TestPrecompressedCacheServe(t *testing.T) {
	newReqRes := func(headers map[string]string) (*xreq, *xres) {
		r := httptest.NewRequest(http.MethodGet, "/test", nil)
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		q := &xreq{r: r, method: r.Method}
		rec := httptest.NewRecorder()
		return q, newXres(rec, q)
	}

	t.Run("miss_hit_and_ttl_expiry", func(t *testing.T) {
		var c precompressedCache
		largeV1 := []byte(`{"v":1,"pad":"` + strings.Repeat("a", 2048) + `"}`)
		largeV2 := []byte(`{"v":2,"pad":"` + strings.Repeat("b", 2048) + `"}`)
		current := largeV1
		builds := 0
		buildRaw := func() []byte {
			builds++
			return current
		}

		// 1. Cold miss with Accept-Encoding: gzip.
		q1, res1 := newReqRes(map[string]string{"Accept-Encoding": "gzip"})
		c.serve(nil, q1, res1, "k1", time.Minute, 90, buildRaw)
		if builds != 1 {
			t.Fatalf("builds after miss = %d, want 1", builds)
		}
		if res1.status != http.StatusOK {
			t.Fatalf("miss status = %d, want 200", res1.status)
		}
		if got := res1.h.Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("Content-Encoding = %q, want gzip", got)
		}
		if got := res1.h.Get("Cache-Control"); got != "public, max-age=90" {
			t.Fatalf("Cache-Control = %q, want public, max-age=90", got)
		}
		if got := gunzipBytes(res1.body); !bytes.Equal(got, largeV1) {
			t.Fatalf("gunzipped body mismatch on miss")
		}
		etagGz := res1.h.Get("ETag")
		if etagGz == "" {
			t.Fatal("expected non-empty gzip ETag")
		}
		if c.raw != nil || len(c.gz) == 0 {
			t.Fatalf("expected raw evicted and gz stored; raw=%d gz=%d", len(c.raw), len(c.gz))
		}
		firstAt := c.at

		// 2. Warm hit (plain client -> deferred gunzip on flush, no rebuild).
		q2, res2 := newReqRes(nil)
		c.serve(nil, q2, res2, "k1", time.Minute, 90, buildRaw)
		if builds != 1 {
			t.Fatalf("builds after warm hit = %d, want 1", builds)
		}
		if got := res2.h.Get("Content-Encoding"); got != "" {
			t.Fatalf("warm plain Content-Encoding = %q, want empty", got)
		}
		if err := res2.flush(); err != nil {
			t.Fatalf("warm plain flush: %v", err)
		}
		if !bytes.Equal(res2.w.(*httptest.ResponseRecorder).Body.Bytes(), largeV1) {
			t.Fatalf("warm plain body mismatch")
		}
		if !c.at.Equal(firstAt) {
			t.Fatalf("expected cache timestamp preserved on hit")
		}

		// 3. Warm hit with matching If-None-Match -> 304 Not Modified.
		q3, res3 := newReqRes(map[string]string{
			"Accept-Encoding": "gzip",
			"If-None-Match":   etagGz,
		})
		c.serve(nil, q3, res3, "k1", time.Minute, 90, buildRaw)
		if builds != 1 {
			t.Fatalf("builds after 304 hit = %d, want 1", builds)
		}
		if res3.status != http.StatusNotModified {
			t.Fatalf("If-None-Match status = %d, want 304", res3.status)
		}

		// 4. TTL expiry triggers rebuild with new payload.
		c.mu.Lock()
		c.at = time.Now().Add(-2 * time.Minute)
		c.mu.Unlock()
		current = largeV2

		q4, res4 := newReqRes(map[string]string{"Accept-Encoding": "gzip"})
		c.serve(nil, q4, res4, "k1", time.Minute, 90, buildRaw)
		if builds != 2 {
			t.Fatalf("builds after TTL expiry = %d, want 2", builds)
		}
		if got := gunzipBytes(res4.body); !bytes.Equal(got, largeV2) {
			t.Fatalf("gunzipped body mismatch after TTL expiry")
		}
		if res4.h.Get("ETag") == etagGz {
			t.Fatalf("expected new ETag after TTL rebuild")
		}
	})

	t.Run("small_uncompressed_payload", func(t *testing.T) {
		var c precompressedCache
		small := []byte(`{"success":true,"lines":[]}`)
		builds := 0
		buildRaw := func() []byte {
			builds++
			return small
		}

		q1, res1 := newReqRes(map[string]string{"Accept-Encoding": "gzip"})
		c.serve(nil, q1, res1, "small", time.Minute, 60, buildRaw)
		if builds != 1 {
			t.Fatalf("builds = %d, want 1", builds)
		}
		if res1.status != http.StatusOK {
			t.Fatalf("status = %d, want 200", res1.status)
		}
		if got := res1.h.Get("Content-Encoding"); got != "" {
			t.Fatalf("Content-Encoding = %q, want empty for <1024B payload", got)
		}
		if !bytes.Equal(res1.body, small) {
			t.Fatalf("body = %q, want %q", res1.body, small)
		}
		if len(c.gz) != 0 || !bytes.Equal(c.raw, small) {
			t.Fatalf("expected raw retained and gz nil; raw=%d gz=%d", len(c.raw), len(c.gz))
		}

		// Warm hit serves cached raw payload without rebuilding.
		q2, res2 := newReqRes(map[string]string{"Accept-Encoding": "gzip"})
		c.serve(nil, q2, res2, "small", time.Minute, 60, buildRaw)
		if builds != 1 {
			t.Fatalf("builds after warm small hit = %d, want 1", builds)
		}
		if !bytes.Equal(res2.body, small) {
			t.Fatalf("warm small body = %q, want %q", res2.body, small)
		}
	})
}

func TestBusRoutesCacheHitAllocationsAndInvalidation(t *testing.T) {
	s := newNetworkVehiclesTestServer(t, nil)

	// 1. Warm the enc=1 gzip cache.
	recWarm := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", map[string]string{
		"Accept-Encoding": "gzip",
	})
	if recWarm.Code != http.StatusOK {
		t.Fatalf("warm status = %d, want 200", recWarm.Code)
	}
	etagGz := recWarm.Header().Get("ETag")
	if etagGz == "" {
		t.Fatal("expected non-empty ETag on warm response")
	}

	// 2. Measure allocations on warm 200 gzip and 304 gzip hits.
	// Baseline before deferring polyline conversion was ~130 KB/op.
	const maxWarmHitBytesPerOp = 32 * 1024
	runWarmBench := func(name string, headers map[string]string, wantStatus int) {
		t.Helper()
		res := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				req := httptest.NewRequest(http.MethodGet, "/api/network/bus-routes?enc=1", nil)
				for k, v := range headers {
					req.Header.Set(k, v)
				}
				q := &xreq{r: req, method: req.Method, query: O("enc", "1")}
				xresObj := newXres(httptest.NewRecorder(), q)
				s.w.mu.Lock()
				err := s.hBusRoutes(q, xresObj)
				s.w.mu.Unlock()
				if err != nil {
					b.Fatalf("hBusRoutes error: %v", err)
				}
				if xresObj.status != wantStatus {
					b.Fatalf("status = %d, want %d", xresObj.status, wantStatus)
				}
			}
		})
		if got := res.AllocedBytesPerOp(); got >= maxWarmHitBytesPerOp {
			t.Errorf("%s allocated %d B/op, want < %d B/op (baseline was ~130 KB/op)", name, got, maxWarmHitBytesPerOp)
		}
	}
	runWarmBench("warm_200_gzip", map[string]string{"Accept-Encoding": "gzip"}, http.StatusOK)
	runWarmBench("warm_304_gzip", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": etagGz}, http.StatusNotModified)

	// 3. Replacing a line's staticLineCache template invalidates and rebuilds the cache.
	newTmpl := O(
		"code", "L1",
		"name", "Updated L1",
		"color", "#123456",
		"coords", []any{[]any{41.54, 2.44}, []any{41.55, 2.45}},
		"secondaryCoords", nil,
	)
	s.w.tracker.staticLineCache.Set("1_both", newTmpl)
	recAfterTmpl := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", map[string]string{
		"Accept-Encoding": "gzip",
	})
	if recAfterTmpl.Code != http.StatusOK {
		t.Fatalf("post-template-update status = %d, want 200", recAfterTmpl.Code)
	}
	etagAfterTmpl := recAfterTmpl.Header().Get("ETag")
	if etagAfterTmpl == etagGz {
		t.Fatalf("expected ETag to change after staticLineCache update (still %q)", etagAfterTmpl)
	}
	var payloadAfterTmpl struct {
		Lines []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Color string `json:"color"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(gunzipBytes(recAfterTmpl.Body.Bytes()), &payloadAfterTmpl); err != nil {
		t.Fatalf("unmarshal post-template-update payload: %v", err)
	}
	foundUpdated := false
	for _, l := range payloadAfterTmpl.Lines {
		if l.ID == "1" {
			foundUpdated = true
			if l.Color != "#123456" || l.Name != "Updated L1" {
				t.Fatalf("line 1 not updated after staticLineCache replacement: %+v", l)
			}
		}
	}
	if !foundUpdated {
		t.Fatal("line 1 missing after staticLineCache replacement")
	}

	// 4. Falling back to routesByID and mutating routesByID invalidates and rebuilds the cache.
	s.w.tracker.staticLineCache.Delete("3_both")
	savedRoutes3 := s.w.tracker.routesByID["3"]
	delete(s.w.tracker.routesByID, "3")

	recMissing3 := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", nil)
	if recMissing3.Code != http.StatusOK {
		t.Fatalf("missing line 3 status = %d, want 200", recMissing3.Code)
	}
	var payloadMissing3 struct {
		Lines []struct {
			ID string `json:"id"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(recMissing3.Body.Bytes(), &payloadMissing3); err != nil {
		t.Fatalf("unmarshal missing line 3 payload: %v", err)
	}
	if len(payloadMissing3.Lines) != 7 {
		t.Fatalf("expected 7 lines without line 3 geometry, got %d", len(payloadMissing3.Lines))
	}

	// Restoring routesByID["3"] with a fallback route must invalidate the cache and include line 3 again.
	s.w.tracker.routesByID["3"] = []*Obj{
		O("id", "fallback3", "coords", []any{
			O("Latitude", 41.540, "Longitude", 2.440),
			O("Latitude", 41.545, "Longitude", 2.445),
		}),
	}
	recFallback3 := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", nil)
	if recFallback3.Code != http.StatusOK {
		t.Fatalf("fallback line 3 status = %d, want 200", recFallback3.Code)
	}
	etagFallback3 := recFallback3.Header().Get("ETag")
	var payloadFallback3 struct {
		Lines []struct {
			ID  string `json:"id"`
			Enc string `json:"enc"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(recFallback3.Body.Bytes(), &payloadFallback3); err != nil {
		t.Fatalf("unmarshal fallback line 3 payload: %v", err)
	}
	if len(payloadFallback3.Lines) != 8 {
		t.Fatalf("expected 8 lines after routesByID fallback restored, got %d", len(payloadFallback3.Lines))
	}

	// Replacing routesByID["3"] with the original routes must invalidate again.
	s.w.tracker.routesByID["3"] = savedRoutes3
	recRestored3 := serveReq(s, http.MethodGet, "/api/network/bus-routes?enc=1", nil)
	if recRestored3.Code != http.StatusOK {
		t.Fatalf("restored line 3 status = %d, want 200", recRestored3.Code)
	}
	if recRestored3.Header().Get("ETag") == etagFallback3 {
		t.Fatalf("expected ETag to change after routesByID replacement (still %q)", etagFallback3)
	}
}

func BenchmarkRoutesCacheHit(b *testing.B) {
	prevRoot := appRoot
	absRoot, err := filepath.Abs("..")
	if err != nil {
		b.Fatalf("resolve repo root: %v", err)
	}
	appRoot = absRoot
	b.Cleanup(func() { appRoot = prevRoot })

	w := newWorld("bench")
	s := &Server{
		w:        w,
		registry: newTrackerRegistry(w.tracker),
	}

	// Warm busRoutesEncCache and capture its gzip ETag.
	warmBusReq := httptest.NewRequest(http.MethodGet, "/api/network/bus-routes?enc=1", nil)
	warmBusReq.Header.Set("Accept-Encoding", "gzip")
	warmBusQ := &xreq{r: warmBusReq, method: warmBusReq.Method, query: O("enc", "1")}
	warmBusRes := newXres(httptest.NewRecorder(), warmBusQ)
	s.w.mu.Lock()
	if err := s.hBusRoutes(warmBusQ, warmBusRes); err != nil {
		s.w.mu.Unlock()
		b.Fatalf("warm hBusRoutes: %v", err)
	}
	s.w.mu.Unlock()
	busETag := warmBusRes.h.Get("ETag")

	// Warm railRoutesEncCache.
	warmRailReq := httptest.NewRequest(http.MethodGet, "/api/network/rail-routes?enc=1", nil)
	warmRailReq.Header.Set("Accept-Encoding", "gzip")
	warmRailQ := &xreq{r: warmRailReq, method: warmRailReq.Method, query: O("enc", "1")}
	warmRailRes := newXres(httptest.NewRecorder(), warmRailQ)
	s.w.mu.Lock()
	if err := s.hRailRoutes(warmRailQ, warmRailRes); err != nil {
		s.w.mu.Unlock()
		b.Fatalf("warm hRailRoutes: %v", err)
	}
	s.w.mu.Unlock()

	b.Run("BusRoutes_200_Gzip", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/network/bus-routes?enc=1", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			q := &xreq{r: req, method: req.Method, query: O("enc", "1")}
			res := newXres(httptest.NewRecorder(), q)
			s.w.mu.Lock()
			_ = s.hBusRoutes(q, res)
			s.w.mu.Unlock()
			if res.status != http.StatusOK {
				b.Fatalf("status = %d, want 200", res.status)
			}
		}
	})

	b.Run("BusRoutes_304_Gzip", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/network/bus-routes?enc=1", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			req.Header.Set("If-None-Match", busETag)
			q := &xreq{r: req, method: req.Method, query: O("enc", "1")}
			res := newXres(httptest.NewRecorder(), q)
			s.w.mu.Lock()
			_ = s.hBusRoutes(q, res)
			s.w.mu.Unlock()
			if res.status != http.StatusNotModified {
				b.Fatalf("status = %d, want 304", res.status)
			}
		}
	})

	b.Run("RailRoutes_200_Gzip", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/network/rail-routes?enc=1", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			q := &xreq{r: req, method: req.Method, query: O("enc", "1")}
			res := newXres(httptest.NewRecorder(), q)
			s.w.mu.Lock()
			_ = s.hRailRoutes(q, res)
			s.w.mu.Unlock()
			if res.status != http.StatusOK {
				b.Fatalf("status = %d, want 200", res.status)
			}
		}
	})
}
