package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var loadNetVehiclesSchedulesOnce sync.Once

func newNetworkVehiclesTestServer(t *testing.T, rpcFn func(op string, args *Obj) (any, error)) *Server {
	t.Helper()
	prevRoot := appRoot
	absRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	appRoot = absRoot
	t.Cleanup(func() { appRoot = prevRoot })

	var schedErr error
	loadNetVehiclesSchedulesOnce.Do(func() {
		schedErr = loadSchedules(
			filepath.Join(srcDataDir(), "mataro_schedules.seasons.json"),
			filepath.Join(srcDataDir(), "mataro_schedules.json"),
		)
	})
	if schedErr != nil {
		t.Fatalf("loadSchedules: %v", schedErr)
	}

	s := newTestServer(t, nil)
	s.limiter = newAPILimiter()
	s.bridge = newWorkerBridge(s.w, s.reports)
	s.fleet = newFleetBroadcaster(s)
	s.buildRoutes()
	if rpcFn != nil {
		s.w.siri.setRpcBackend(rpcFn)
	}
	return s
}

func mockLiveVehicleForLine(lineRef string, idx int) *Obj {
	now := float64(nowMs())
	return O(
		"vehicleId", "26"+lineRef+itoa(idx),
		"lineId", lineRef,
		"lineName", "L"+lineRef,
		"directionName", "Circular",
		"origin", "Mataró",
		"destination", "Hospital",
		"lat", 41.5381+float64(idx)*0.001,
		"lon", 2.4445+float64(idx)*0.001,
		"bearing", 90.0,
		"speedKmh", 24.0,
		"hasSpeed", true,
		"delayMins", 1.0,
		"hasDelay", true,
		"delayFormatted", "+1 min",
		"recordedAt", time.Now().UTC().Format(time.RFC3339),
		"isEstimated", false,
		"freshness", O("source", "live", "fetchedAt", now, "observedAt", now),
		"timestamp", now,
	)
}

func serveReq(s *Server, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestNetworkVehiclesConcurrentNoDeadlock(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{}, 16)
	var rpcCalls atomic.Int32

	s := newNetworkVehiclesTestServer(t, func(op string, args *Obj) (any, error) {
		rpcCalls.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-gate
		lineRef := jsString(args.Get("lineRef"))
		return []any{mockLiveVehicleForLine(lineRef, 1)}, nil
	})

	const numVehicleReqs = 4
	const numHealthReqs = 3

	var wg sync.WaitGroup
	vehCodes := make([]int, numVehicleReqs)
	healthCodes := make([]int, numHealthReqs)
	healthDone := make(chan struct{})

	for i := 0; i < numVehicleReqs; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := serveReq(s, http.MethodGet, "/api/network/vehicles", nil)
			vehCodes[i] = rec.Code
		}()
	}

	// Wait until at least one SIRI RPC is blocked inside World.await.
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mock SIRI RPC to start")
	}

	// While /api/network/vehicles requests are in flight and blocked on SIRI I/O,
	// /api/health must still complete promptly without being wedged on s.w.mu.
	go func() {
		var hwg sync.WaitGroup
		for i := 0; i < numHealthReqs; i++ {
			i := i
			hwg.Add(1)
			go func() {
				defer hwg.Done()
				rec := serveReq(s, http.MethodGet, "/api/health", nil)
				healthCodes[i] = rec.Code
			}()
		}
		hwg.Wait()
		close(healthDone)
	}()

	select {
	case <-healthDone:
	case <-time.After(2 * time.Second):
		close(gate)
		t.Fatal("deadlock: /api/health blocked while /api/network/vehicles was awaiting SIRI")
	}

	// Unblock SIRI RPCs and ensure all concurrent /api/network/vehicles requests finish.
	close(gate)

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock: concurrent /api/network/vehicles requests did not complete")
	}

	for i, code := range healthCodes {
		if code != http.StatusOK && code != http.StatusServiceUnavailable {
			t.Errorf("health[%d] status = %d, want 200 or 503", i, code)
		}
	}
	for i, code := range vehCodes {
		if code != http.StatusOK {
			t.Errorf("vehicles[%d] status = %d, want 200", i, code)
		}
	}
	// Singleflight should deduplicate concurrent misses to 1 RPC per line (8 lines total).
	if got := rpcCalls.Load(); got != 8 {
		t.Errorf("rpcCalls = %d, want 8 (singleflight deduplication across %d callers)", got, numVehicleReqs)
	}
}

func TestNetworkVehiclesParallelColdMissLatency(t *testing.T) {
	const perLineDelay = 30 * time.Millisecond
	var rpcCalls atomic.Int32
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var firstStart atomic.Int64
	var lastEnd atomic.Int64

	s := newNetworkVehiclesTestServer(t, func(op string, args *Obj) (any, error) {
		rpcCalls.Add(1)
		now := time.Now().UnixNano()
		firstStart.CompareAndSwap(0, now)
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(perLineDelay)
		inFlight.Add(-1)
		lastEnd.Store(time.Now().UnixNano())
		lineRef := jsString(args.Get("lineRef"))
		return []any{mockLiveVehicleForLine(lineRef, 1)}, nil
	})

	start := time.Now()
	rec := serveReq(s, http.MethodGet, "/api/network/vehicles", nil)
	elapsed := time.Since(start)
	rpcWall := time.Duration(lastEnd.Load() - firstStart.Load())
	t.Logf("cold-miss across 8 lines (30ms mock SIRI each): total=%v rpcWall=%v maxInFlight=%d rpcCalls=%d",
		elapsed, rpcWall, maxInFlight.Load(), rpcCalls.Load())

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	var payload struct {
		Success   bool    `json:"success"`
		Timestamp float64 `json:"timestamp"`
		Lines     []struct {
			ID          string `json:"id"`
			Code        string `json:"code"`
			ActiveBuses []any  `json:"activeBuses"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if !payload.Success {
		t.Fatalf("expected success=true")
	}
	if payload.Timestamp <= 0 {
		t.Fatalf("expected positive timestamp, got %v", payload.Timestamp)
	}
	if len(payload.Lines) != 8 {
		t.Fatalf("len(lines) = %d, want 8", len(payload.Lines))
	}
	for i, line := range payload.Lines {
		wantID := itoa(i + 1)
		if line.ID != wantID || line.Code != "L"+wantID {
			t.Errorf("lines[%d] = {id:%q code:%q}, want {id:%q code:%q}", i, line.ID, line.Code, wantID, "L"+wantID)
		}
	}

	// Sequential 8 * 30ms = 240ms. Parallel execution should overlap all 8 SIRI
	// fetches and complete the RPC window near a single 30ms delay.
	if maxInFlight.Load() < 4 {
		t.Fatalf("maxInFlight = %d, want >= 4 (expected parallel per-line SIRI fetches)", maxInFlight.Load())
	}
	if rpcWall >= 150*time.Millisecond {
		t.Fatalf("rpcWall %v >= 150ms (expected parallel fetch near %v, not sequential %v)", rpcWall, perLineDelay, 8*perLineDelay)
	}
}

func TestNetworkVehiclesWarmCacheGzipAnd304(t *testing.T) {
	freezeTestClock(t, 1780480800000) // 2026-06-03 12:00:00 Europe/Madrid (ensures >1 KiB payload for gzip)
	var rpcCalls atomic.Int32
	s := newNetworkVehiclesTestServer(t, func(op string, args *Obj) (any, error) {
		rpcCalls.Add(1)
		lineRef := jsString(args.Get("lineRef"))
		return []any{
			mockLiveVehicleForLine(lineRef, 1),
			mockLiveVehicleForLine(lineRef, 2),
		}, nil
	})

	// 1. Cold miss with Accept-Encoding: gzip.
	rec1 := serveReq(s, http.MethodGet, "/api/network/vehicles", map[string]string{
		"Accept-Encoding": "gzip",
	})
	if rec1.Code != http.StatusOK {
		t.Fatalf("cold miss status = %d, want 200", rec1.Code)
	}
	if got := rec1.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if got := rec1.Header().Get("Cache-Control"); got != "public, max-age=5" {
		t.Fatalf("Cache-Control = %q, want public, max-age=5", got)
	}
	etagGz := rec1.Header().Get("ETag")
	if etagGz == "" {
		t.Fatal("expected non-empty ETag on gzipped response")
	}

	gr, err := gzip.NewReader(bytes.NewReader(rec1.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	decompressed, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	var body1 map[string]any
	if err := json.Unmarshal(decompressed, &body1); err != nil {
		t.Fatalf("unmarshal decompressed JSON: %v", err)
	}
	if body1["success"] != true {
		t.Fatalf("expected success=true in gzipped payload")
	}

	// 2. Warm cache hit with gzip + matching If-None-Match -> HTTP 304.
	rec304 := serveReq(s, http.MethodGet, "/api/network/vehicles", map[string]string{
		"Accept-Encoding": "gzip",
		"If-None-Match":   etagGz,
	})
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional gzip status = %d, want 304", rec304.Code)
	}
	if rec304.Body.Len() != 0 {
		t.Fatalf("304 body length = %d, want 0", rec304.Body.Len())
	}

	// 3. Warm cache hit without Accept-Encoding -> plain JSON + raw ETag + 304 check.
	recRaw := serveReq(s, http.MethodGet, "/api/network/vehicles", nil)
	if recRaw.Code != http.StatusOK {
		t.Fatalf("warm raw status = %d, want 200", recRaw.Code)
	}
	if got := recRaw.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("plain Content-Encoding = %q, want empty", got)
	}
	etagRaw := recRaw.Header().Get("ETag")
	if etagRaw == "" {
		t.Fatal("expected non-empty ETag on plain response")
	}
	if !bytes.Equal(recRaw.Body.Bytes(), decompressed) {
		t.Fatalf("plain cached body differs from decompressed gzip body")
	}

	recRaw304 := serveReq(s, http.MethodGet, "/api/network/vehicles", map[string]string{
		"If-None-Match": etagRaw,
	})
	if recRaw304.Code != http.StatusNotModified {
		t.Fatalf("conditional plain status = %d, want 304", recRaw304.Code)
	}

	// Warm hits must not trigger additional SIRI RPC calls.
	if got := rpcCalls.Load(); got != 8 {
		t.Errorf("rpcCalls = %d, want 8 (no extra RPCs on warm cache hits)", got)
	}
}

func TestNetworkVehiclesFlightCleanupOnError(t *testing.T) {
	var shouldPanic atomic.Bool
	shouldPanic.Store(true)
	gate := make(chan struct{})
	started := make(chan struct{}, 16)

	s := newNetworkVehiclesTestServer(t, func(op string, args *Obj) (any, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		if shouldPanic.Load() {
			<-gate
			if jsString(args.Get("lineRef")) == "3" {
				panic("simulated SIRI line failure")
			}
		}
		lineRef := jsString(args.Get("lineRef"))
		return []any{mockLiveVehicleForLine(lineRef, 1)}, nil
	})

	// Launch two concurrent callers while the flight is in progress and will panic on line 3.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := 0; i < 2; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := serveReq(s, http.MethodGet, "/api/network/vehicles", nil)
			codes[i] = rec.Code
		}()
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mock SIRI RPC")
	}
	// Give the second goroutine a brief moment to join the in-flight request.
	time.Sleep(15 * time.Millisecond)
	close(gate)

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("queued caller did not unblock after tryJS error")
	}

	for i, code := range codes {
		if code != http.StatusInternalServerError {
			t.Errorf("error-flight caller[%d] status = %d, want 500", i, code)
		}
	}

	// Verify flight was cleared and no partial snapshot was cached.
	s.w.mu.Lock()
	flightNil := s.netVehiclesFlight == nil
	snapNil := s.netVehiclesSnap == nil
	s.w.mu.Unlock()
	if !flightNil {
		t.Fatal("expected s.netVehiclesFlight == nil after error")
	}
	if !snapNil {
		t.Fatal("expected s.netVehiclesSnap == nil after error (must not cache partial snapshot)")
	}

	// Next request after clearing the failure must succeed cleanly.
	shouldPanic.Store(false)
	rec := serveReq(s, http.MethodGet, "/api/network/vehicles", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("recovery request status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
}
