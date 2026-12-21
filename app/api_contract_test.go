package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func decodeContractJSON(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("json.Unmarshal(%q): %v", string(raw), err)
	}
	return m
}

func TestAPIContractOperatorLineByHourStringParity(t *testing.T) {
	// 1. Database-backed operator (FGC) via HistoryDB -> getOperatorLineReport
	dbPath := filepath.Join(t.TempDir(), "contract_ophour.db")
	t.Setenv("DB_PATH", dbPath)
	h := openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)

	// Record visits at hours 00, 09, 23 (using relative timestamps within 24h of real nowMs() for DB query)
	realNow := time.UnixMilli(nowMs()).In(madrid)
	hourAgo := func(targetHour int) float64 {
		cand := time.Date(realNow.Year(), realNow.Month(), realNow.Day(), targetHour, 10, 0, 0, madrid)
		if cand.After(realNow) {
			cand = cand.AddDate(0, 0, -1)
		}
		return float64(cand.UnixMilli())
	}
	for _, hr := range []int{0, 9, 23} {
		ts := hourAgo(hr)
		h.recordStopVisit(O(
			"vehicleId", "fgc-v-"+pad2(hr),
			"lineCode", "L6",
			"stopName", "Gràcia",
			"firstTs", ts,
			"lastTs", ts,
			"delayMins", 2.0,
			"sampleCount", 1.0,
			"isRealTime", true,
			"agencyId", "fgc",
			"mode", "rail",
		))
	}

	setTestRTCatalogOp(t, "fgc", nil)
	setTestRTCatalogOp(t, ambAgencyID, nil)

	// Populate live-delay store for AMB with hours 00, 09, 23 within last 24h of realNow.
	prevStore := liveDelaysLive
	liveDelaysLive = &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	t.Cleanup(func() { liveDelaysLive = prevStore })
	for _, hr := range []int{0, 9, 23} {
		tSample := time.UnixMilli(int64(hourAgo(hr)))
		liveDelaysLive.record(ambAgencyID, "B25", "Pomar", "amb-t-"+pad2(hr), 120, tSample)
	}

	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		if op == "getOperatorLineReport" {
			o := args.(*Obj)
			return h.getOperatorLineReport(o.Str("agencyId"), o.Str("line"), o.Num("hours"))
		}
		return nil, nil
	})

	for _, tc := range []struct {
		name string
		url  string
	}{
		{"db_backed_fgc", "/api/analytics/operators/line?agency=fgc&line=L6&hours=24"},
		{"live_delay_amb", "/api/analytics/operators/line?agency=amb&line=B25&hours=24"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := runHandlerReq(t, s, http.MethodGet, tc.url, nil, s.hOperatorLine)
			if res.status != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body=%s)", res.status, string(res.body))
			}
			body := decodeContractJSON(t, res.body)
			if body["success"] != true {
				t.Fatalf("success = %v, want true", body["success"])
			}
			rows, ok := body["byHour"].([]any)
			if !ok || len(rows) != 3 {
				t.Fatalf("byHour = %#v, want 3 rows", body["byHour"])
			}
			want := []string{"00", "09", "23"}
			for i, w := range want {
				row, ok := rows[i].(map[string]any)
				if !ok {
					t.Fatalf("byHour[%d] is not an object: %#v", i, rows[i])
				}
				hr, ok := row["hour"].(string)
				if !ok {
					t.Fatalf("byHour[%d].hour has JSON type %T (%v), want string %q", i, row["hour"], row["hour"], w)
				}
				if hr != w {
					t.Errorf("byHour[%d].hour = %q, want %q", i, hr, w)
				}
			}
		})
	}
}

func TestAPIContractDiagnosticsTestStrictStatusAndValidation(t *testing.T) {
	t.Run("valid lineId formats succeed with no-store", func(t *testing.T) {
		s := newOfflineAPITestServer(t, nil)
		for _, tc := range []struct {
			url      string
			wantLine string
		}{
			{"/api/diagnostics/test", "1"},
			{"/api/diagnostics/test?lineId=2", "2"},
			{"/api/diagnostics/test?lineId=L3", "3"},
		} {
			rec := serveReq(s, http.MethodGet, tc.url, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: status = %d, want 200", tc.url, rec.Code)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("%s: Cache-Control = %q, want no-store", tc.url, cc)
			}
			body := decodeContractJSON(t, rec.Body.Bytes())
			if body["success"] != true || body["lineId"] != tc.wantLine {
				t.Errorf("%s: body = %v, want success=true lineId=%q", tc.url, body, tc.wantLine)
			}
		}
	})

	t.Run("invalid lineId values return 400 with success false and no-store", func(t *testing.T) {
		s := newDispatchTestServer("")
		s.w.tracker = nil
		for _, bad := range []string{"0", "9", "99", "invalid", "R1", "fgc:L6", "%20"} {
			rec := serveReq(s, http.MethodGet, "/api/diagnostics/test?lineId="+bad, nil)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("lineId=%s: status = %d, want 400", bad, rec.Code)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("lineId=%s: Cache-Control = %q, want no-store", bad, cc)
			}
			body := decodeContractJSON(t, rec.Body.Bytes())
			if body["success"] != false {
				t.Errorf("lineId=%s: success = %v, want false", bad, body["success"])
			}
		}
	})

	t.Run("upstream failure returns 502 with success false, offline status, and no-store", func(t *testing.T) {
		s := newDispatchTestServer("")
		s.w.tracker = nil
		rec := serveReq(s, http.MethodGet, "/api/diagnostics/test?lineId=4", nil)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", cc)
		}
		body := decodeContractJSON(t, rec.Body.Bytes())
		if body["success"] != false || body["status"] != "offline" || body["statusCode"] != 502.0 || body["lineId"] != "4" {
			t.Fatalf("unexpected 502 body: %v", body)
		}
	})
}

func TestAPIContractAnalyticsBackendFailuresReturn503NoStore(t *testing.T) {
	t.Run("monthly worker error payload returns 503 success false no-store and is not cached", func(t *testing.T) {
		calls := 0
		s := newTestServer(t, func(op string, _ any, _ float64) (any, error) {
			calls++
			msg := "History database unavailable"
			return monthlyShell(getMadridMonthRange("2026-11"), &msg), nil
		})
		r1 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/report/monthly?month=2026-11", nil, s.hMonthly)
		r2 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/report/monthly?month=2026-11", nil, s.hMonthly)
		for i, r := range []*xres{r1, r2} {
			if r.status != http.StatusServiceUnavailable {
				t.Fatalf("req %d: status = %d, want 503", i+1, r.status)
			}
			if cc := r.h.Get("Cache-Control"); cc != "no-store" {
				t.Errorf("req %d: Cache-Control = %q, want no-store", i+1, cc)
			}
			body := decodeContractJSON(t, r.body)
			if body["success"] != false || body["error"] != "History database unavailable" {
				t.Errorf("req %d: unexpected body: %v", i+1, body)
			}
		}
		if calls != 2 || s.monthlyCache.Len() != 0 {
			t.Errorf("expected uncached retries (calls=%d cacheLen=%d)", calls, s.monthlyCache.Len())
		}
	})

	t.Run("monthly nil report returns 503 success false no-store", func(t *testing.T) {
		s := newTestServer(t, func(op string, _ any, _ float64) (any, error) {
			return nil, nil
		})
		r := runHandlerReq(t, s, http.MethodGet, "/api/analytics/report/monthly?month=2026-11", nil, s.hMonthly)
		if r.status != http.StatusServiceUnavailable || r.h.Get("Cache-Control") != "no-store" {
			t.Fatalf("status=%d CC=%q, want 503 and no-store", r.status, r.h.Get("Cache-Control"))
		}
		body := decodeContractJSON(t, r.body)
		if body["success"] != false {
			t.Fatalf("success = %v, want false", body["success"])
		}
	})

	t.Run("incidents worker error payload on cache miss returns 503 success false no-store with fallback fields", func(t *testing.T) {
		calls := 0
		s := newTestServer(t, func(op string, _ any, _ float64) (any, error) {
			calls++
			return incidentsShell("L2", 168.0, 5.0, true).Set("error", "Incidents query failed"), nil
		})
		r := runHandlerReq(t, s, http.MethodGet, "/api/analytics/incidents?line=L2&hours=168", nil, s.hIncidents)
		if r.status != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", r.status)
		}
		if cc := r.h.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", cc)
		}
		if xc := r.h.Get("X-Cache"); xc != "MISS" {
			t.Errorf("X-Cache = %q, want MISS", xc)
		}
		body := decodeContractJSON(t, r.body)
		if body["success"] != false {
			t.Fatalf("success = %v, want false", body["success"])
		}
		if body["error"] == nil || body["error"] == "" {
			t.Errorf("expected error message in body: %v", body)
		}
		if _, ok := body["summary"].(map[string]any); !ok {
			t.Errorf("missing fallback summary object: %#v", body["summary"])
		}
		if _, ok := body["topIncidents"].([]any); !ok {
			t.Errorf("missing fallback topIncidents array: %#v", body["topIncidents"])
		}
		if _, ok := body["incidentTrips"].([]any); !ok {
			t.Errorf("missing fallback incidentTrips array: %#v", body["incidentTrips"])
		}
		if calls != 1 || s.incidentCache.Len() != 0 {
			t.Errorf("expected 1 uncached call, got calls=%d cacheLen=%d", calls, s.incidentCache.Len())
		}
	})

	t.Run("inspect backend errors return 503 success false found false no-store; empty window stays 200 success true", func(t *testing.T) {
		for _, backendErr := range []string{"database unavailable", "incident inspection failed"} {
			calls := 0
			s := newTestServer(t, func(op string, _ any, _ float64) (any, error) {
				calls++
				return O("found", false, "error", backendErr, "episode", nil, "dataQuality", O()), nil
			})
			r := runHandlerReq(t, s, http.MethodGet, "/api/analytics/incidents/inspect?line=L1&at=1700000000000", nil, s.hInspect)
			if r.status != http.StatusServiceUnavailable {
				t.Fatalf("%q: status = %d, want 503", backendErr, r.status)
			}
			if cc := r.h.Get("Cache-Control"); cc != "no-store" {
				t.Errorf("%q: Cache-Control = %q, want no-store", backendErr, cc)
			}
			body := decodeContractJSON(t, r.body)
			if body["success"] != false || body["found"] != false || body["error"] != backendErr {
				t.Errorf("%q: unexpected body: %v", backendErr, body)
			}
			if s.inspectCache.Len() != 0 {
				t.Errorf("%q: backend failure should not be cached (len=%d)", backendErr, s.inspectCache.Len())
			}
		}

		// Empty window miss must remain HTTP 200 with success: true and found: false.
		emptyCalls := 0
		emptySrv := newTestServer(t, func(op string, _ any, _ float64) (any, error) {
			emptyCalls++
			return O("found", false, "error", "no data in window", "episode", nil, "dataQuality", O()), nil
		})
		r1 := runHandlerReq(t, emptySrv, http.MethodGet, "/api/analytics/incidents/inspect?line=L1&at=1700000000000", nil, emptySrv.hInspect)
		if r1.status != http.StatusOK {
			t.Fatalf("empty window status = %d, want 200", r1.status)
		}
		b1 := decodeContractJSON(t, r1.body)
		if b1["success"] != true || b1["found"] != false || b1["error"] != "no data in window" {
			t.Fatalf("empty window body = %v, want success=true found=false error='no data in window'", b1)
		}
		r2 := runHandlerReq(t, emptySrv, http.MethodGet, "/api/analytics/incidents/inspect?line=L1&at=1700000000000", nil, emptySrv.hInspect)
		if r2.status != http.StatusOK || r2.h.Get("X-Cache") != "HIT" || emptyCalls != 1 {
			t.Errorf("empty window should cache: status=%d X-Cache=%q calls=%d", r2.status, r2.h.Get("X-Cache"), emptyCalls)
		}
	})
}

func TestAPIContractRailTargetEtaMatchesVehicles404(t *testing.T) {
	storeRailTestCatalog(t)
	s := newOfflineAPITestServer(t, nil)

	for _, path := range []string{
		"/api/line/fgc:L6/target-eta",
		"/api/line/fgc:L6/vehicles",
	} {
		rec := serveReq(s, http.MethodGet, path, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404 (body=%s)", path, rec.Code, rec.Body.String())
		}
		body := decodeContractJSON(t, rec.Body.Bytes())
		if body["success"] != false || body["error"] != "Not available for rail lines yet" {
			t.Fatalf("%s: unexpected body = %v", path, body)
		}
	}
}

func TestAPIContractIncidentsRealDBErrorsAndCacheBehavior(t *testing.T) {
	routes := []string{
		"/api/analytics/incidents?line=L2&hours=168",
		"/api/retards/incidents?line=L2&hours=168",
		"/api/analytics/line/L2/incidents?hours=168",
	}

	makeRealDBServer := func(t *testing.T, h *HistoryDB, onQuery func()) *Server {
		t.Helper()
		return newOfflineAPITestServer(t, func(op string, args any, _ float64) (any, error) {
			if op != "getDelayIncidents" {
				return nil, nil
			}
			if onQuery != nil {
				defer onQuery()
			}
			opts, _ := args.(*Obj)
			return h.getDelayIncidents(opts), nil
		})
	}

	for _, tc := range []struct {
		name      string
		setupDB   func(t *testing.T) *HistoryDB
		wantError string
	}{
		{
			name: "closed_db",
			setupDB: func(t *testing.T) *HistoryDB {
				h := newIsolatedTestHistoryDB(t)
				h.close()
				return h
			},
			wantError: "History database unavailable",
		},
		{
			name: "dropped_delay_logs_table",
			setupDB: func(t *testing.T) *HistoryDB {
				h := newIsolatedTestHistoryDB(t)
				if _, err := h.run("DROP TABLE delay_logs"); err != nil {
					t.Fatalf("DROP TABLE delay_logs: %v", err)
				}
				return h
			},
			wantError: "Incidents query failed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := tc.setupDB(t)
			dbPath := h.dbPath
			calls := 0
			s := makeRealDBServer(t, h, func() { calls++ })

			for i, path := range routes {
				rec := serveReq(s, http.MethodGet, path, nil)
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("%s: status = %d, want 503 (body=%s)", path, rec.Code, rec.Body.String())
				}
				if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
					t.Errorf("%s: Cache-Control = %q, want no-store", path, cc)
				}
				if xc := rec.Header().Get("X-Cache"); xc != "MISS" {
					t.Errorf("%s: X-Cache = %q, want MISS", path, xc)
				}
				body := decodeContractJSON(t, rec.Body.Bytes())
				if body["success"] != false {
					t.Errorf("%s: success = %v, want false", path, body["success"])
				}
				errStr, _ := body["error"].(string)
				if errStr != tc.wantError {
					t.Errorf("%s: error = %q, want %q", path, errStr, tc.wantError)
				}
				if strings.Contains(errStr, "no such table") || strings.Contains(errStr, dbPath) || strings.Contains(strings.ToLower(errStr), "sqlite") {
					t.Errorf("%s: error leaked raw SQLite detail: %q", path, errStr)
				}
				if _, ok := body["summary"].(map[string]any); !ok {
					t.Errorf("%s: missing fallback summary object: %#v", path, body["summary"])
				}
				for _, k := range []string{"topIncidents", "investigationIncidents", "telemetryAnomalies", "incidentTrips"} {
					if _, ok := body[k].([]any); !ok {
						t.Errorf("%s: missing fallback %s array: %#v", path, k, body[k])
					}
				}
				s.w.mu.Lock()
				cacheLen := s.incidentCache.Len()
				s.w.mu.Unlock()
				if cacheLen != 0 {
					t.Errorf("%s: expected empty incidentCache after error, got len=%d", path, cacheLen)
				}
				if calls != i+1 {
					t.Errorf("%s: expected uncached query count %d, got %d", path, i+1, calls)
				}
			}
		})
	}

	t.Run("stale_while_revalidate_error_preserves_valid_cache_entry", func(t *testing.T) {
		h := newIsolatedTestHistoryDB(t)
		h.close()

		refreshDone := make(chan struct{}, 1)
		s := makeRealDBServer(t, h, func() {
			select {
			case refreshDone <- struct{}{}:
			default:
			}
		})

		const cacheKey = "L2_168_20_5"
		prior := incidentsShell("L2", 168.0, 5.0, true).Set("sentinel", "valid-prior")
		staleAt := float64(nowMs()) - 2*60*1000
		s.w.mu.Lock()
		s.storeIncidents(cacheKey, prior, staleAt)
		s.w.mu.Unlock()

		rec := serveReq(s, http.MethodGet, "/api/analytics/incidents?line=L2&hours=168", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		if xc := rec.Header().Get("X-Cache"); xc != "STALE" {
			t.Errorf("X-Cache = %q, want STALE", xc)
		}
		body := decodeContractJSON(t, rec.Body.Bytes())
		if body["success"] != true || body["sentinel"] != "valid-prior" {
			t.Fatalf("unexpected stale response body: %v", body)
		}

		select {
		case <-refreshDone:
		case <-time.After(2 * time.Second):
			t.Fatal("background incident refresh did not execute")
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			s.refreshMu.Lock()
			busy := s.incidentRefresh[cacheKey]
			s.refreshMu.Unlock()
			if !busy {
				break
			}
			time.Sleep(time.Millisecond)
		}

		s.w.mu.Lock()
		v, ok := s.incidentCache.Get(cacheKey)
		s.w.mu.Unlock()
		if !ok {
			t.Fatalf("expected prior cached entry %q to remain in incidentCache", cacheKey)
		}
		entry := v.(*cachedData)
		if jsString(field(entry.data, "sentinel")) != "valid-prior" || !isUndef(field(entry.data, "error")) {
			t.Fatalf("cached entry was corrupted by failed refresh: %s", toJSON(entry.data))
		}
	})

	t.Run("healthy_empty_db_returns_200_success_true_and_caches", func(t *testing.T) {
		h := newIsolatedTestHistoryDB(t)
		calls := 0
		s := makeRealDBServer(t, h, func() { calls++ })

		rec1 := serveReq(s, http.MethodGet, "/api/analytics/incidents?line=L2&hours=168", nil)
		if rec1.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec1.Code, rec1.Body.String())
		}
		if cc := rec1.Header().Get("Cache-Control"); cc != "public, max-age=30" {
			t.Errorf("Cache-Control = %q, want %q", cc, "public, max-age=30")
		}
		body := decodeContractJSON(t, rec1.Body.Bytes())
		if body["success"] != true {
			t.Fatalf("success = %v, want true", body["success"])
		}
		if _, hasErr := body["error"]; hasErr {
			t.Errorf("unexpected error key on healthy empty response: %v", body["error"])
		}

		rec2 := serveReq(s, http.MethodGet, "/api/analytics/line/L2/incidents?hours=168", nil)
		if rec2.Code != http.StatusOK || rec2.Header().Get("X-Cache") != "HIT" || calls != 1 {
			t.Errorf("expected cached HIT on second request: status=%d X-Cache=%q calls=%d", rec2.Code, rec2.Header().Get("X-Cache"), calls)
		}
	})
}
