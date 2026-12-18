package main

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDataHealthAnomaliesCanaryAndUnavailableFleet(t *testing.T) {
	ensureTestSchedules(t)
	now := float64(nowMs())

	// 1. Degraded state: unavailable fleet lines, upstream canary, circuit error with lastFailureAt,
	// and no_vehicles_during_service anomaly.
	s := newTestServer(t, nil)
	s.w.tracker = nil
	s.bridge = &WorkerBridge{
		isHealthy: true,
		workerMetrics: O(
			"upstream", O("lastError", "siri timeout", "lastFailureAt", now-5000, "circuitOpen", true),
			"upstreamCanary", O("ok", false, "error", "canary 503", "checkedAt", now-1000),
			"fleetAnomaly", "no_vehicles_during_service",
		),
	}

	res := runHandlerReq(t, s, http.MethodGet, "/api/data/health", nil, s.hDataHealth)
	if res.status != http.StatusOK {
		t.Fatalf("hDataHealth degraded status = %d, want 200", res.status)
	}
	body := decodeObj(t, res.body)
	if truthy(field(body.Get("fleet"), "complete")) {
		t.Fatalf("expected fleet.complete=false when tracker unavailable, got %s", string(res.body))
	}
	lines, _ := field(body.Get("fleet"), "lines").([]any)
	if len(lines) != len(mataroAgency.LineIDs) {
		t.Fatalf("expected %d fleet lines, got %d", len(mataroAgency.LineIDs), len(lines))
	}
	for _, item := range lines {
		if truthy(field(item, "available")) {
			t.Fatalf("expected available=false for line %s", toJSON(item))
		}
	}
	canary, _ := body.Get("upstreamCanary").(*Obj)
	if canary == nil || truthy(canary.Get("ok")) || jsString(canary.Get("error")) != "canary 503" {
		t.Fatalf("unexpected upstreamCanary: %s", toJSON(canary))
	}
	if jsString(body.Get("lastError")) != "siri timeout" || jsNumber(body.Get("lastErrorAt")) != now-5000 {
		t.Fatalf("unexpected circuit error fields: lastError=%v lastErrorAt=%v", body.Get("lastError"), body.Get("lastErrorAt"))
	}
	anom, _ := body.Get("fleetAnomaly").(*Obj)
	if anom == nil || !truthy(anom.Get("detected")) || jsString(anom.Get("code")) != "no_vehicles_during_service" ||
		!strings.Contains(jsString(anom.Get("message")), "Cap autobús amb GPS") {
		t.Fatalf("unexpected no_vehicles_during_service anomaly: %s", toJSON(anom))
	}

	// 2. Custom anomaly code uses the code itself as message.
	s.bridge.workerMetrics = O("fleetAnomaly", "custom_feed_drift")
	res = runHandlerReq(t, s, http.MethodGet, "/api/data/health", nil, s.hDataHealth)
	body = decodeObj(t, res.body)
	anom, _ = body.Get("fleetAnomaly").(*Obj)
	if anom == nil || !truthy(anom.Get("detected")) || jsString(anom.Get("code")) != "custom_feed_drift" ||
		jsString(anom.Get("message")) != "custom_feed_drift" {
		t.Fatalf("unexpected custom anomaly: %s", toJSON(anom))
	}

	// 3. Healthy metrics without anomaly emit detected=false with live offline fleet.
	healthySrv := newOfflineAPITestServer(t, nil)
	healthySrv.bridge = &WorkerBridge{
		isHealthy: true,
		workerMetrics: O(
			"upstream", O("circuitOpen", false),
			"upstreamCanary", O("ok", true, "checkedAt", now),
		),
	}
	res = runHandlerReq(t, healthySrv, http.MethodGet, "/api/data/health", nil, healthySrv.hDataHealth)
	if res.status != http.StatusOK {
		t.Fatalf("hDataHealth healthy status = %d, want 200", res.status)
	}
	body = decodeObj(t, res.body)
	anom, _ = body.Get("fleetAnomaly").(*Obj)
	if anom == nil || truthy(anom.Get("detected")) || anom.Get("code") != nil || anom.Get("message") != nil {
		t.Fatalf("expected detected=false anomaly, got %s", toJSON(anom))
	}
	if !truthy(field(body.Get("fleet"), "complete")) {
		t.Fatalf("expected fleet.complete=true on healthy offline server, got %s", string(res.body))
	}
}

func TestObservatoriCachedDelayIncidentsClampingAndLazyRefresh(t *testing.T) {
	var seen []*Obj
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		if op == "getDelayIncidents" {
			if o, ok := args.(*Obj); ok {
				seen = append(seen, o)
			}
		}
		return O("topIncidents", []any{}), nil
	})

	s.w.mu.Lock()
	// Below-min / NaN clamping -> defaults (hours=168, limit=20, minDelay=5).
	_, status, err := s.cachedDelayIncidents(context.Background(), "", 0, math.NaN(), -3)
	if err != nil || status != cacheMiss {
		s.w.mu.Unlock()
		t.Fatalf("low clamp query failed: status=%v err=%v", status, err)
	}
	// Above-max clamping -> caps (hours=720, limit=100, minDelay=180).
	_, status, err = s.cachedDelayIncidents(context.Background(), "l1", 9999, 500, 999)
	s.w.mu.Unlock()
	if err != nil || status != cacheMiss {
		t.Fatalf("high clamp query failed: status=%v err=%v", status, err)
	}
	if len(seen) != 2 {
		t.Fatalf("expected 2 worker queries, got %d", len(seen))
	}
	low, high := seen[0], seen[1]
	if jsNumber(low.Get("hours")) != 168 || jsNumber(low.Get("limit")) != 20 || jsNumber(low.Get("minDelay")) != 5 || jsString(low.Get("lineCode")) != "all" {
		t.Fatalf("unexpected low-clamped args: %s", toJSON(low))
	}
	if jsNumber(high.Get("hours")) != 720 || jsNumber(high.Get("limit")) != 100 || jsNumber(high.Get("minDelay")) != 180 || jsString(high.Get("lineCode")) != "L1" {
		t.Fatalf("unexpected high-clamped args: %s", toJSON(high))
	}

	// Lazy incidentRefresh map initialization on stale refresh.
	refreshDone := make(chan struct{}, 1)
	s.incidentRefresh = nil
	s.historyQueryFn = func(_ context.Context, op string, _ any, _ float64) (any, error) {
		defer func() {
			select {
			case refreshDone <- struct{}{}:
			default:
			}
		}()
		return O("version", "refreshed"), nil
	}
	staleAt := float64(nowMs()) - 2*60*1000
	s.w.mu.Lock()
	s.storeIncidents("ALL_24_20_5", O("version", "stale"), staleAt)
	data, st, err := s.cachedDelayIncidents(context.Background(), "all", 24, 20, 5)
	s.w.mu.Unlock()
	if err != nil || st != cacheStale || jsString(field(data, "version")) != "stale" {
		t.Fatalf("expected stale cache hit, got st=%v err=%v data=%s", st, err, toJSON(data))
	}
	select {
	case <-refreshDone:
	case <-time.After(2 * time.Second):
		t.Fatal("background incident refresh did not complete")
	}
	// Wait briefly for the spawned goroutine's deferred cleanup to release refreshMu.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.refreshMu.Lock()
		inited := s.incidentRefresh != nil
		busy := inited && s.incidentRefresh["ALL_24_20_5"]
		s.refreshMu.Unlock()
		if inited && !busy {
			break
		}
		time.Sleep(time.Millisecond)
	}
	s.refreshMu.Lock()
	inited := s.incidentRefresh != nil
	s.refreshMu.Unlock()
	if !inited {
		t.Fatalf("expected s.incidentRefresh to be lazily initialized")
	}
}

func TestObservatoriInspectEdgeCases(t *testing.T) {
	var lastArgs *Obj
	var returnErr error
	var returnPayload any

	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		if op == "inspectDelayIncident" {
			lastArgs, _ = args.(*Obj)
		}
		return returnPayload, returnErr
	})

	// 1. Negative at clamping, stopName >128 truncation, vehID >64 truncation, and found=false formatting.
	longStop := strings.Repeat("S", 150)
	longVeh := strings.Repeat("V", 80)
	returnPayload = O("found", false)
	returnErr = nil

	target := "/api/analytics/inspect?line=1&at=-500&stop=" + longStop + "&vehicle=" + longVeh
	res := runHandlerReq(t, s, http.MethodGet, target, nil, s.hInspect)
	if res.status != http.StatusOK {
		t.Fatalf("hInspect found=false status = %d, want 200: %s", res.status, string(res.body))
	}
	if lastArgs == nil {
		t.Fatalf("expected inspectDelayIncident query args")
	}
	if jsNumber(lastArgs.Get("at")) != 0 {
		t.Fatalf("expected negative at clamped to 0, got %v", lastArgs.Get("at"))
	}
	if got := len(jsString(lastArgs.Get("stopName"))); got != 128 {
		t.Fatalf("expected stopName truncated to 128 bytes, got %d", got)
	}
	if got := len(jsString(lastArgs.Get("vehicleId"))); got != 64 {
		t.Fatalf("expected vehicleId truncated to 64 bytes, got %d", got)
	}
	body := decodeObj(t, res.body)
	if !truthy(body.Get("success")) || truthy(body.Get("found")) || jsString(body.Get("error")) != "no data in window" {
		t.Fatalf("unexpected found=false envelope: %s", string(res.body))
	}

	// 2. Query error returns 500 fallback envelope.
	returnPayload = nil
	returnErr = errors.New("inspect worker down")
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/inspect?line=2&at=1000", nil, s.hInspect)
	if res.status != http.StatusInternalServerError {
		t.Fatalf("expected 500 on inspect query error, got %d: %s", res.status, string(res.body))
	}
	body = decodeObj(t, res.body)
	if truthy(body.Get("success")) || truthy(body.Get("found")) {
		t.Fatalf("unexpected inspect error envelope: %s", string(res.body))
	}
}

func TestObservatoriGpsGapsOperatorsFiltersAndBusStore(t *testing.T) {
	var seenArgs []*Obj
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		if op == "getGpsGapHotspots" {
			if o, ok := args.(*Obj); ok {
				seenArgs = append(seenArgs, o)
			}
		}
		return O("cells", []any{}, "gaps", []any{}, "totals", O("gaps", 0.0)), nil
	})

	// 1. Unknown operator -> 400.
	res := runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps?agency=no_such_op", nil, s.hGpsGaps)
	if res.status != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown operator, got %d: %s", res.status, string(res.body))
	}

	// 2. reportOperators match (renfe_rodalies), catalog line/vehicle regexes, Mataró vehicle regex, and hide=suspect / hide=watch.
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps?line=1&vehicle=1234", nil, s.hGpsGaps)
	if res.status != http.StatusOK || res.h.Get("X-Cache") != "MISS" {
		t.Fatalf("mataro vehicle gps-gaps failed: status=%d X-Cache=%q body=%s", res.status, res.h.Get("X-Cache"), string(res.body))
	}
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps?agency=renfe_rodalies&line=R1&vehicle=UNIT_42&hide=suspect", nil, s.hGpsGaps)
	if res.status != http.StatusOK || res.h.Get("X-Cache") != "MISS" {
		t.Fatalf("renfe_rodalies gps-gaps failed: status=%d X-Cache=%q body=%s", res.status, res.h.Get("X-Cache"), string(res.body))
	}
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps?agency=fgc&line=S1&vehicle=TRAIN-9&hide=watch", nil, s.hGpsGaps)
	if res.status != http.StatusOK || res.h.Get("X-Cache") != "MISS" {
		t.Fatalf("fgc gps-gaps failed: status=%d X-Cache=%q body=%s", res.status, res.h.Get("X-Cache"), string(res.body))
	}
	if len(seenArgs) != 3 {
		t.Fatalf("expected 3 worker queries, got %d", len(seenArgs))
	}
	if jsString(seenArgs[0].Get("lineCode")) != "L1" || jsString(seenArgs[0].Get("vehicleId")) != "1234" {
		t.Fatalf("unexpected mataro args: %s", toJSON(seenArgs[0]))
	}
	if jsString(seenArgs[1].Get("agency")) != "renfe_rodalies" || jsString(seenArgs[1].Get("lineCode")) != "R1" ||
		jsString(seenArgs[1].Get("vehicleId")) != "UNIT_42" || jsString(seenArgs[1].Get("hide")) != "suspect" {
		t.Fatalf("unexpected renfe_rodalies args: %s", toJSON(seenArgs[1]))
	}
	if jsString(seenArgs[2].Get("agency")) != "fgc" || jsString(seenArgs[2].Get("lineCode")) != "S1" ||
		jsString(seenArgs[2].Get("vehicleId")) != "TRAIN-9" || jsString(seenArgs[2].Get("hide")) != "watch" {
		t.Fatalf("unexpected fgc args: %s", toJSON(seenArgs[2]))
	}

	// 3. Server-side busGapStore (Moventis mode=stop) with empty lines hitting gapLinesForAgency fallback + cache HIT.
	prevStore := busGapsLive.Swap(newBusGapStore(""))
	t.Cleanup(func() { busGapsLive.Store(prevStore) })

	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps?agency=moventis&mode=stop&line=C-10&vehicle=BUS_1&days=7", nil, s.hGpsGaps)
	if res.status != http.StatusOK || res.h.Get("X-Cache") != "MISS" {
		t.Fatalf("moventis stop gps-gaps MISS failed: status=%d X-Cache=%q body=%s", res.status, res.h.Get("X-Cache"), string(res.body))
	}
	body := decodeObj(t, res.body)
	if !truthy(body.Get("success")) || jsString(body.Get("signalMode")) != "stop" || !body.Has("lines") || !body.Has("availableAgencies") {
		t.Fatalf("unexpected moventis stop payload: %s", string(res.body))
	}

	// Second identical request hits cache.
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps?agency=moventis&mode=stop&line=C-10&vehicle=BUS_1&days=7", nil, s.hGpsGaps)
	if res.status != http.StatusOK || res.h.Get("X-Cache") != "HIT" {
		t.Fatalf("moventis stop gps-gaps HIT failed: status=%d X-Cache=%q", res.status, res.h.Get("X-Cache"))
	}
}

func TestObservatoriCachedGpsGapHotspotsClampingAndAgency(t *testing.T) {
	var seen []*Obj
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		if op == "getGpsGapHotspots" {
			if o, ok := args.(*Obj); ok {
				seen = append(seen, o)
			}
		}
		return O("cells", []any{}, "gaps", []any{}), nil
	})

	s.w.mu.Lock()
	// days < 1 clamps to 7; mataroAgency.ID normalizes to "" (no agency arg) and line "1" -> "L1".
	_, st1, err1 := s.cachedGpsGapHotspots(context.Background(), mataroAgency.ID, 0, "1", "", "invalid")
	// days > 30 clamps to 30; non-Mataró agency sets args.agency and prefixes cache key.
	_, st2, err2 := s.cachedGpsGapHotspots(context.Background(), "fgc", 99, "S1", "V1", "watch")
	// Repeat non-Mataró call verifies prefixed cache key HIT.
	_, st3, err3 := s.cachedGpsGapHotspots(context.Background(), "fgc", 99, "S1", "V1", "watch")
	s.w.mu.Unlock()

	if err1 != nil || st1 != cacheMiss || err2 != nil || st2 != cacheMiss || err3 != nil || st3 != cacheHit {
		t.Fatalf("unexpected cache statuses/errs: (%v,%v) (%v,%v) (%v,%v)", st1, err1, st2, err2, st3, err3)
	}
	if len(seen) != 2 {
		t.Fatalf("expected 2 worker calls, got %d", len(seen))
	}
	if jsNumber(seen[0].Get("days")) != 7 || seen[0].Has("agency") || jsString(seen[0].Get("lineCode")) != "L1" || jsString(seen[0].Get("hide")) != "" {
		t.Fatalf("unexpected Mataró normalized args: %s", toJSON(seen[0]))
	}
	if jsNumber(seen[1].Get("days")) != 30 || jsString(seen[1].Get("agency")) != "fgc" || jsString(seen[1].Get("lineCode")) != "S1" {
		t.Fatalf("unexpected non-Mataró args: %s", toJSON(seen[1]))
	}
}

func TestGapIDsValidationAndCap(t *testing.T) {
	got := gapIDs(" ,abc, 0, -5, 1.5, 2, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15")
	if len(got) != 12 {
		t.Fatalf("gapIDs len = %d, want 12 (%v)", len(got), got)
	}
	for i, want := range []float64{2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13} {
		if got[i] != want {
			t.Fatalf("gapIDs[%d] = %v, want %v", i, got[i], want)
		}
	}
	if empty := gapIDs("abc,0,-1,2.5"); len(empty) != 0 {
		t.Fatalf("expected empty slice for all-invalid ids, got %v", empty)
	}
}

func TestObservatoriGpsGapPathsAndPassesEdgeCases(t *testing.T) {
	var calls atomic.Int32
	var mode string

	s := newTestServer(t, func(op string, _ any, _ float64) (any, error) {
		calls.Add(1)
		switch mode {
		case "err":
			return nil, errors.New("worker " + op + " failed")
		case "non-slice":
			return O("unexpected", true), nil
		case "payload-err":
			return O("error", "passes db error"), nil
		default:
			if op == "getGpsGapPaths" {
				return []any{O("id", 1.0)}, nil
			}
			return O("stops", []any{}, "buses", []any{}, "totals", O("passes", 1.0)), nil
		}
	})

	// 1. Empty-ID fast paths for both handlers (zero worker queries).
	res := runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/paths?ids=bad,0,-1", nil, s.hGpsGapPaths)
	if res.status != http.StatusOK || res.h.Get("Cache-Control") != "public, max-age=60" {
		t.Fatalf("paths empty-ids failed: status=%d CC=%q", res.status, res.h.Get("Cache-Control"))
	}
	body := decodeObj(t, res.body)
	if !truthy(body.Get("success")) || len(body.Arr("paths")) != 0 {
		t.Fatalf("unexpected empty paths payload: %s", string(res.body))
	}

	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/passes?ids=", nil, s.hGpsGapPasses)
	if res.status != http.StatusOK || res.h.Get("Cache-Control") != "public, max-age=60" {
		t.Fatalf("passes empty-ids failed: status=%d CC=%q", res.status, res.h.Get("Cache-Control"))
	}
	body = decodeObj(t, res.body)
	if !truthy(body.Get("success")) || len(body.Arr("stops")) != 0 || len(body.Arr("buses")) != 0 || body.Get("totals") != nil {
		t.Fatalf("unexpected empty passes payload: %s", string(res.body))
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 worker queries for empty-ID fast paths, got %d", calls.Load())
	}

	// 2. Worker errors return HTTP 500 for both handlers.
	mode = "err"
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/paths?ids=1,2", nil, s.hGpsGapPaths)
	if res.status != http.StatusInternalServerError {
		t.Fatalf("expected 500 on paths error, got %d: %s", res.status, string(res.body))
	}
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/passes?ids=1,2", nil, s.hGpsGapPasses)
	if res.status != http.StatusInternalServerError {
		t.Fatalf("expected 500 on passes error, got %d: %s", res.status, string(res.body))
	}

	// 3. Payload-level error on hGpsGapPasses returns HTTP 500.
	mode = "payload-err"
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/passes?ids=3", nil, s.hGpsGapPasses)
	if res.status != http.StatusInternalServerError {
		t.Fatalf("expected 500 on passes payload error, got %d: %s", res.status, string(res.body))
	}

	// 4. Non-slice paths fallback coerces to []any{} and caches for subsequent HIT.
	mode = "non-slice"
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/paths?ids=4", nil, s.hGpsGapPaths)
	if res.status != http.StatusOK || res.h.Get("X-Cache") != "MISS" {
		t.Fatalf("expected 200 MISS on non-slice paths, got %d X-Cache=%q", res.status, res.h.Get("X-Cache"))
	}
	body = decodeObj(t, res.body)
	if !truthy(body.Get("success")) || len(body.Arr("paths")) != 0 {
		t.Fatalf("expected empty paths slice fallback, got %s", string(res.body))
	}
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/paths?ids=4", nil, s.hGpsGapPaths)
	if res.status != http.StatusOK || res.h.Get("X-Cache") != "HIT" {
		t.Fatalf("expected 200 HIT on cached paths, got %d X-Cache=%q", res.status, res.h.Get("X-Cache"))
	}

	// 5. Happy path + cache HIT for hGpsGapPasses.
	mode = "ok"
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/passes?ids=5&days=7", nil, s.hGpsGapPasses)
	if res.status != http.StatusOK || res.h.Get("X-Cache") != "MISS" {
		t.Fatalf("expected 200 MISS on passes, got %d X-Cache=%q", res.status, res.h.Get("X-Cache"))
	}
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/passes?ids=5&days=7", nil, s.hGpsGapPasses)
	if res.status != http.StatusOK || res.h.Get("X-Cache") != "HIT" {
		t.Fatalf("expected 200 HIT on cached passes, got %d X-Cache=%q", res.status, res.h.Get("X-Cache"))
	}
}
