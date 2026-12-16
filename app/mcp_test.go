package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestMCPServer(t *testing.T, queryFn func(op string, args any, timeoutMs float64) (any, error)) *Server {
	t.Helper()
	ensureTestSchedules(t)
	s := newTestServer(t, queryFn)
	s.bridge = newWorkerBridge(s.w, s.reports)
	s.limiter = newAPILimiter()
	s.w.tracker.setAvisosRpcBackend(func() (*Obj, error) { return O("avisos", []any{}), nil })
	s.buildRoutes()
	s.w.mu.Lock()
	s.publishProbeSnapshot()
	s.w.mu.Unlock()
	return s
}

func doMCPReq(t *testing.T, s *Server, method, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, "/mcp", strings.NewReader(body))
	} else {
		req = httptest.NewRequest(method, "/mcp", nil)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestMCPDisabledByDefault(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "")
	t.Setenv("ARRIBO_MCP_TOKEN", "")
	s := newTestMCPServer(t, nil)

	rec := doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when disabled, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMCPBearerAuth(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "0")
	t.Setenv("ARRIBO_MCP_TOKEN", "secret-token-123")
	s := newTestMCPServer(t, nil)

	// Missing token -> 401
	rec := doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}
	if rec.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("expected WWW-Authenticate header on 401")
	}

	// Wrong token -> 401
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{
		"Authorization": "Bearer wrong-token",
	})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong token, got %d", rec.Code)
	}

	// Correct token -> 200
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{
		"Authorization": "Bearer secret-token-123",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid token, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMCPMethodsAndLimits(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")
	s := newTestMCPServer(t, nil)

	// OPTIONS -> 204 CORS preflight
	rec := doMCPReq(t, s, "OPTIONS", "", map[string]string{"Origin": "https://stitch.withgoogle.com"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for OPTIONS, got %d", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://stitch.withgoogle.com" {
		t.Fatalf("unexpected ACAO header: %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}

	// GET -> 405 with Allow header
	rec = doMCPReq(t, s, "GET", "", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET, got %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Allow"), "POST") {
		t.Fatalf("expected Allow header containing POST, got %q", rec.Header().Get("Allow"))
	}

	// DELETE -> 200
	rec = doMCPReq(t, s, "DELETE", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for DELETE, got %d", rec.Code)
	}

	// Body > 16 KiB -> 413
	bigBody := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + string(bytes.Repeat([]byte("a"), mcpMaxBodyBytes)) + `"}}`
	rec = doMCPReq(t, s, "POST", bigBody, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized body, got %d", rec.Code)
	}

	// Malformed JSON -> 400 + -32700
	rec = doMCPReq(t, s, "POST", `{not-json`, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "-32700") {
		t.Fatalf("expected 400/-32700 for malformed JSON, got %d: %s", rec.Code, rec.Body.String())
	}

	// Existing API routes remain strictly GET/HEAD read-only
	req := httptest.NewRequest("POST", "/api/health", strings.NewReader("{}"))
	apiRec := httptest.NewRecorder()
	s.ServeHTTP(apiRec, req)
	if apiRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected POST /api/health to stay 405, got %d", apiRec.Code)
	}
}

func TestMCPLifecycleToolsAndResources(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	var seenOps []string
	s := newTestMCPServer(t, func(op string, args any, timeoutMs float64) (any, error) {
		seenOps = append(seenOps, op)
		switch op {
		case "generateReport":
			return O("summary", O("totalVisits", 120.0, "onTimePct", 84.5)), nil
		case "getOperatorReport":
			return O("operators", []any{O("id", "renfe_rodalies", "visits", 40.0)}), nil
		case "getDelayIncidents":
			return O("incidents", []any{O("lineCode", "L1", "maxDelayMin", 9.0)}), nil
		case "getGpsGapHotspots":
			return O("gaps", []any{O("lineCode", "L2", "count", 5.0)}), nil
		default:
			return O(), nil
		}
	})

	// 1. initialize
	rec := doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize failed: %d %s", rec.Code, rec.Body.String())
	}
	v, err := parseJSON(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("initialize invalid json: %v", err)
	}
	resObj, _ := field(v, "result").(*Obj)
	if jsString(resObj.Get("protocolVersion")) != "2025-03-26" {
		t.Fatalf("unexpected protocolVersion: %v", resObj.Get("protocolVersion"))
	}
	if jsString(field(field(resObj, "serverInfo"), "name")) != "arribo-telemetry" {
		t.Fatalf("unexpected serverInfo: %v", resObj.Get("serverInfo"))
	}

	// 2. notification -> 202 Accepted
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for notification, got %d", rec.Code)
	}

	// 3. tools/list
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list failed: %d", rec.Code)
	}
	v, _ = parseJSON(rec.Body.Bytes())
	tools, _ := field(field(v, "result"), "tools").([]any)
	if len(tools) != 6 {
		t.Fatalf("expected 6 tools, got %d", len(tools))
	}

	// 4. Call each tool
	toolCalls := []string{
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_service_health","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_mataro_fleet_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"get_catalonia_feeds_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"get_punctuality_summary","arguments":{"hours":24}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"lineId":"1","limit":10}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":7,"lineCode":"L2"}}}`,
	}
	for _, body := range toolCalls {
		rec = doMCPReq(t, s, "POST", body, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("tool call %s failed: %d %s", body, rec.Code, rec.Body.String())
		}
		tv, err := parseJSON(rec.Body.Bytes())
		if err != nil {
			t.Fatalf("tool call returned invalid json: %v", err)
		}
		if truthy(field(field(tv, "result"), "isError")) {
			t.Fatalf("tool call %s returned isError=true: %s", body, rec.Body.String())
		}
		content, _ := field(field(tv, "result"), "content").([]any)
		if len(content) != 1 || jsString(field(content[0], "text")) == "" {
			t.Fatalf("tool call %s returned empty content: %s", body, rec.Body.String())
		}
	}

	// Verify historical tools went through the worker bridge ops
	joinedOps := strings.Join(seenOps, ",")
	for _, want := range []string{"generateReport", "getOperatorReport", "getDelayIncidents", "getGpsGapHotspots"} {
		if !strings.Contains(joinedOps, want) {
			t.Fatalf("expected bridge op %q in %q", want, joinedOps)
		}
	}

	// 5. Unknown tool -> -32602
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"no_such_tool","arguments":{}}}`, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "-32602") {
		t.Fatalf("expected -32602 for unknown tool, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. resources/list & resources/read
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":10,"method":"resources/list"}`, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "arribo://health") {
		t.Fatalf("resources/list failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":11,"method":"resources/read","params":{"uri":"arribo://feeds"}}`, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "busPollers") {
		t.Fatalf("resources/read failed: %d %s", rec.Code, rec.Body.String())
	}
}

func doMCPReqFrom(t *testing.T, s *Server, remoteAddr, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	req.RemoteAddr = remoteAddr
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestMCPRateLimitTiersAndNoDoubleCount(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")
	t.Setenv("BENCHMARK_MODE", "")
	t.Setenv("RATE_LIMIT_ANALYTICS_MAX", "")
	t.Setenv("RATE_LIMIT_MAP_MAX", "")

	s := newTestMCPServer(t, func(op string, args any, timeoutMs float64) (any, error) {
		switch op {
		case "generateReport":
			return O("summary", O("totalVisits", 10.0)), nil
		case "getOperatorReport":
			return O("operators", []any{}), nil
		case "getDelayIncidents":
			return O("incidents", []any{}), nil
		case "getGpsGapHotspots":
			return O("gaps", []any{}), nil
		default:
			return O(), nil
		}
	})

	// 1. Analytics tools (get_punctuality_summary + get_recent_incidents) share the 12 req/min analytics bucket.
	analyticsClient := "198.51.100.10:1234"
	for i := 0; i < 6; i++ {
		rec := doMCPReqFrom(t, s, analyticsClient, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_punctuality_summary","arguments":{"hours":24}}}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("punctuality call %d failed: %d %s", i+1, rec.Code, rec.Body.String())
		}
		rec = doMCPReqFrom(t, s, analyticsClient, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"lineId":"1"}}}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("incidents call %d failed: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}

	// Verify st.total was counted once per request (12, not 24).
	s.limiter.mu.Lock()
	st := s.limiter.clients["198.51.100.10"]
	gotTotal, gotAnalytics := st.total, st.analytics
	s.limiter.mu.Unlock()
	if gotTotal != 12 || gotAnalytics != 12 {
		t.Fatalf("expected total=12, analytics=12 (no double-counting); got total=%d, analytics=%d", gotTotal, gotAnalytics)
	}

	// 13th analytics call must be rejected with 429, Retry-After, and JSON-RPC -32029.
	rec := doMCPReqFrom(t, s, analyticsClient, `{"jsonrpc":"2.0","id":99,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24}}}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 13th analytics call, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429")
	}
	if !strings.Contains(rec.Body.String(), "-32029") {
		t.Fatalf("expected JSON-RPC -32029 on 429, got %s", rec.Body.String())
	}

	// Standard tools/methods still succeed for the same client while total < 120.
	rec = doMCPReqFrom(t, s, analyticsClient, `{"jsonrpc":"2.0","id":100,"method":"ping"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected ping to succeed after analytics bucket exhausted, got %d", rec.Code)
	}

	// 2. Map tool (get_gps_gaps) obeys the 60 req/min map bucket without double-counting st.total.
	mapClient := "198.51.100.20:5678"
	for i := 0; i < 60; i++ {
		rec = doMCPReqFrom(t, s, mapClient, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":7,"lineCode":"L1"}}}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("gps_gaps call %d failed: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	s.limiter.mu.Lock()
	mst := s.limiter.clients["198.51.100.20"]
	gotMapTotal, gotMapped := mst.total, mst.mapped
	s.limiter.mu.Unlock()
	if gotMapTotal != 60 || gotMapped != 60 {
		t.Fatalf("expected total=60, mapped=60 (no double-counting); got total=%d, mapped=%d", gotMapTotal, gotMapped)
	}

	rec = doMCPReqFrom(t, s, mapClient, `{"jsonrpc":"2.0","id":61,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":7,"lineCode":"L1"}}}`)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "-32029") {
		t.Fatalf("expected 429/-32029 with Retry-After on 61st gps_gaps call, got %d (Retry-After=%q): %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
}

func TestMCPHealthLockFreeAndWedged(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")
	s := newTestMCPServer(t, nil)

	// Publish a wedged snapshot while hasBeenReady is false so readiness must report "unhealthy" via isWedged.
	s.w.mu.Lock()
	s.hasBeenReady = false
	s.bridge.wedged = true
	s.bridge.isHealthy = false
	s.publishProbeSnapshot()
	// Deliberately KEEP s.w.mu locked while invoking MCP health tool and resource!
	defer s.w.mu.Unlock()

	checkPayload := func(label string, payloadJSON string) {
		t.Helper()
		v, err := parseJSON([]byte(payloadJSON))
		if err != nil {
			t.Fatalf("%s: invalid payload json: %v (%s)", label, err, payloadJSON)
		}
		if !truthy(field(field(v, "worker"), "isWedged")) {
			t.Fatalf("%s: expected worker.isWedged=true, got %v", label, field(v, "worker"))
		}
		if got := jsString(field(field(v, "readiness"), "status")); got != "unhealthy" {
			t.Fatalf("%s: expected readiness.status=unhealthy when wedged, got %q", label, got)
		}
	}

	done := make(chan error, 2)
	go func() {
		rec := doMCPReqFrom(t, s, "198.51.100.30:1111", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_service_health","arguments":{}}}`)
		if rec.Code != http.StatusOK {
			done <- context.DeadlineExceeded
			return
		}
		tv, err := parseJSON(rec.Body.Bytes())
		if err != nil {
			done <- err
			return
		}
		content, _ := field(field(tv, "result"), "content").([]any)
		checkPayload("get_service_health", jsString(field(content[0], "text")))
		done <- nil
	}()
	go func() {
		rec := doMCPReqFrom(t, s, "198.51.100.31:1111", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"arribo://health"}}`)
		if rec.Code != http.StatusOK {
			done <- context.DeadlineExceeded
			return
		}
		tv, err := parseJSON(rec.Body.Bytes())
		if err != nil {
			done <- err
			return
		}
		contents, _ := field(field(tv, "result"), "contents").([]any)
		checkPayload("arribo://health", jsString(field(contents[0], "text")))
		done <- nil
	}()

	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("lock-free health check failed: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("MCP health check blocked on s.w.mu")
		}
	}
}

func TestMCPInvalidLineFiltersRejected(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	var workerCalls atomic.Int32
	s := newTestMCPServer(t, func(op string, args any, timeoutMs float64) (any, error) {
		workerCalls.Add(1)
		return O(), nil
	})

	badCalls := []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"lineId":"9"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"lineId":"L9"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"lineId":"../bad"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"lineId":123}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"lineCode":"9"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"lineCode":"L9"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"lineCode":"invalid"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"lineCode":42}}}`,
	}

	for _, body := range badCalls {
		rec := doMCPReqFrom(t, s, "198.51.100.40:1234", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 JSON-RPC error for %s, got %d: %s", body, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "-32602") {
			t.Fatalf("expected JSON-RPC -32602 for %s, got %s", body, rec.Body.String())
		}
	}
	if got := workerCalls.Load(); got != 0 {
		t.Fatalf("expected 0 worker calls for invalid line filters, got %d", got)
	}
}

func TestMCPAndHTTPSharedCacheAndSingleflight(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	// Part 1: Shared cache between HTTP and MCP.
	var incCalls, gapCalls atomic.Int32
	s := newTestMCPServer(t, func(op string, args any, timeoutMs float64) (any, error) {
		switch op {
		case "getDelayIncidents":
			incCalls.Add(1)
			return O("incidents", []any{O("lineCode", "L1", "maxDelayMin", 8.0)}), nil
		case "getGpsGapHotspots":
			gapCalls.Add(1)
			return O("gaps", []any{O("lineCode", "L2", "count", 3.0)}), nil
		default:
			return O(), nil
		}
	})

	// HTTP populates incidentCache -> MCP hits the same cache entry.
	httpReq := httptest.NewRequest(http.MethodGet, "/api/analytics/incidents?hours=24&line=1&limit=10", nil)
	httpReq.RemoteAddr = "198.51.100.50:1111"
	httpRec := httptest.NewRecorder()
	s.ServeHTTP(httpRec, httpReq)
	if httpRec.Code != http.StatusOK || httpRec.Header().Get("X-Cache") != "MISS" {
		t.Fatalf("expected HTTP incidents MISS/200, got %d (X-Cache=%q): %s", httpRec.Code, httpRec.Header().Get("X-Cache"), httpRec.Body.String())
	}

	mcpRec := doMCPReqFrom(t, s, "198.51.100.51:1111", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"lineId":"1","limit":10}}}`)
	if mcpRec.Code != http.StatusOK || strings.Contains(mcpRec.Body.String(), `"isError":true`) {
		t.Fatalf("MCP incidents cache hit failed: %d %s", mcpRec.Code, mcpRec.Body.String())
	}
	if incCalls.Load() != 1 {
		t.Fatalf("expected 1 getDelayIncidents call shared across HTTP->MCP cache, got %d", incCalls.Load())
	}

	// MCP populates gpsGapCache -> HTTP hits the same cache entry with X-Cache: HIT.
	mcpRec = doMCPReqFrom(t, s, "198.51.100.51:1111", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":7,"lineCode":"L2"}}}`)
	if mcpRec.Code != http.StatusOK || strings.Contains(mcpRec.Body.String(), `"isError":true`) {
		t.Fatalf("MCP gps_gaps failed: %d %s", mcpRec.Code, mcpRec.Body.String())
	}

	httpReq = httptest.NewRequest(http.MethodGet, "/api/analytics/gps-gaps?days=7&line=L2", nil)
	httpReq.RemoteAddr = "198.51.100.50:1111"
	httpRec = httptest.NewRecorder()
	s.ServeHTTP(httpRec, httpReq)
	if httpRec.Code != http.StatusOK || httpRec.Header().Get("X-Cache") != "HIT" {
		t.Fatalf("expected HTTP gps-gaps HIT/200 after MCP call, got %d (X-Cache=%q): %s", httpRec.Code, httpRec.Header().Get("X-Cache"), httpRec.Body.String())
	}
	if gapCalls.Load() != 1 {
		t.Fatalf("expected 1 getGpsGapHotspots call shared across MCP->HTTP cache, got %d", gapCalls.Load())
	}

	// Part 2: Concurrent HTTP + MCP cold misses coalesce via singleflightQuery.
	incStarted := make(chan struct{}, 2)
	incRelease := make(chan struct{})
	gapStarted := make(chan struct{}, 2)
	gapRelease := make(chan struct{})
	var sfIncCalls, sfGapCalls atomic.Int32

	s2 := newTestMCPServer(t, nil)
	s2.historyQueryFn = func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
		switch op {
		case "getDelayIncidents":
			sfIncCalls.Add(1)
			incStarted <- struct{}{}
			s2.w.await(func() { <-incRelease })
			return O("incidents", []any{O("lineCode", "L2")}), nil
		case "getGpsGapHotspots":
			sfGapCalls.Add(1)
			gapStarted <- struct{}{}
			s2.w.await(func() { <-gapRelease })
			return O("gaps", []any{O("lineCode", "L3")}), nil
		default:
			return O(), nil
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodGet, "/api/analytics/incidents?hours=24&line=2&limit=20", nil)
		req.RemoteAddr = "198.51.100.60:1111"
		rec := httptest.NewRecorder()
		s2.ServeHTTP(rec, req)
	}()
	<-incStarted
	go func() {
		defer wg.Done()
		_ = doMCPReqFrom(t, s2, "198.51.100.61:1111", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"lineId":"2","limit":20}}}`)
	}()
	time.Sleep(30 * time.Millisecond)
	close(incRelease)
	wg.Wait()
	if got := sfIncCalls.Load(); got != 1 {
		t.Fatalf("expected HTTP+MCP incidents singleflight to run once, got %d", got)
	}

	wg.Add(2)
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodGet, "/api/analytics/gps-gaps?days=7&line=L3", nil)
		req.RemoteAddr = "198.51.100.60:1111"
		rec := httptest.NewRecorder()
		s2.ServeHTTP(rec, req)
	}()
	<-gapStarted
	go func() {
		defer wg.Done()
		_ = doMCPReqFrom(t, s2, "198.51.100.61:1111", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":7,"lineCode":"L3"}}}`)
	}()
	time.Sleep(30 * time.Millisecond)
	close(gapRelease)
	wg.Wait()
	if got := sfGapCalls.Load(); got != 1 {
		t.Fatalf("expected HTTP+MCP gps-gaps singleflight to run once, got %d", got)
	}
}

func TestMCPToolCallTimeout(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	origTimeout := mcpToolTimeout
	mcpToolTimeout = 80 * time.Millisecond
	t.Cleanup(func() { mcpToolTimeout = origTimeout })

	// Slow generateReport + slow getOperatorReport: overall deadline must cancel promptly
	// without stacking sequential timeouts.
	s := newTestMCPServer(t, nil)
	s.historyQueryFn = func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
		switch op {
		case "generateReport":
			var err error
			s.w.await(func() {
				select {
				case <-time.After(40 * time.Millisecond):
				case <-ctx.Done():
					err = ctx.Err()
				}
			})
			if err != nil {
				return nil, err
			}
			return O("summary", O("totalVisits", 5.0)), nil
		case "getOperatorReport":
			var err error
			s.w.await(func() {
				select {
				case <-time.After(2 * time.Second):
				case <-ctx.Done():
					err = ctx.Err()
				}
			})
			if err != nil {
				return nil, err
			}
			return O("operators", []any{}), nil
		default:
			return O(), nil
		}
	}

	start := time.Now()
	rec := doMCPReqFrom(t, s, "198.51.100.70:1111", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_punctuality_summary","arguments":{"hours":24}}}`)
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("expected tool call to time out near 80ms, took %v", elapsed)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 JSON-RPC tool error on timeout, got %d: %s", rec.Code, rec.Body.String())
	}
	tv, err := parseJSON(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("invalid json response: %v", err)
	}
	if !truthy(field(field(tv, "result"), "isError")) {
		t.Fatalf("expected isError=true on tool timeout, got %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "deadline exceeded") {
		t.Fatalf("expected deadline exceeded message, got %s", rec.Body.String())
	}
}
