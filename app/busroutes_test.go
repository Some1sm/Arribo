package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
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
