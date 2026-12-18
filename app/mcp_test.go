package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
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

func decodeMCPToolPayload(t *testing.T, rec *httptest.ResponseRecorder) *Obj {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	env, err := parseJSON(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("invalid MCP JSON: %v", err)
	}
	if truthy(field(field(env, "result"), "isError")) {
		t.Fatalf("unexpected MCP tool error: %s", rec.Body.String())
	}
	content, _ := field(field(env, "result"), "content").([]any)
	if len(content) != 1 {
		t.Fatalf("expected 1 content item, got %d", len(content))
	}
	text := jsString(field(content[0], "text"))
	payload, err := parseJSON([]byte(text))
	if err != nil {
		t.Fatalf("invalid tool payload JSON %q: %v", text, err)
	}
	obj, _ := payload.(*Obj)
	if obj == nil {
		t.Fatalf("expected JSON object payload, got %T", payload)
	}
	return obj
}

func TestMCPAnalyticsRepeatedCallsUseCache(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	counts := map[string]int{}
	var lastIncidentArgs *Obj
	s := newTestMCPServer(t, func(op string, args any, _ float64) (any, error) {
		counts[op]++
		if op == "getDelayIncidents" {
			lastIncidentArgs, _ = args.(*Obj)
		}
		switch op {
		case "getOperatorReport":
			return O("operators", []any{O("id", "renfe_rodalies", "visits", 42.0)}), nil
		case "getDelayIncidents":
			return O("lineCode", field(args, "lineCode"), "topIncidents", []any{O("lineCode", "L1", "maxDelayMin", 9.0)}), nil
		case "getGpsGapHotspots":
			return O("cells", []any{}, "gaps", []any{O("lineCode", "L2", "count", 5.0)}, "totals", O("gaps", 5.0)), nil
		default:
			return O(), nil
		}
	})
	// Seed fresh Mataró report so get_punctuality_summary only queries getOperatorReport.
	s.reports.cached["24"] = newReportEntry(O(
		"summary", O("totalVisits", 120.0, "onTimePct", 84.5),
		"meta", O("generatedTimestamp", float64(nowMs())),
	))

	// 1. get_punctuality_summary twice -> 1 getOperatorReport query
	p1 := decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_punctuality_summary","arguments":{"hours":24}}}`, nil))
	p2 := decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_punctuality_summary","arguments":{"hours":24}}}`, nil))
	if counts["getOperatorReport"] != 1 {
		t.Fatalf("expected 1 getOperatorReport query for 2 MCP calls, got %d", counts["getOperatorReport"])
	}
	if !truthy(p1.Get("railOperators")) || !truthy(p2.Get("railOperators")) {
		t.Fatalf("expected railOperators in both responses: p1=%s p2=%s", toJSON(p1), toJSON(p2))
	}

	// 2. get_recent_incidents twice (filtered by lineId) -> 1 getDelayIncidents query with lineCode & minDelay=5
	i1 := decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"lineId":"1","limit":10}}}`, nil))
	i2 := decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"lineId":"1","limit":10}}}`, nil))
	if counts["getDelayIncidents"] != 1 {
		t.Fatalf("expected 1 getDelayIncidents query for 2 MCP calls, got %d", counts["getDelayIncidents"])
	}
	if lastIncidentArgs == nil || jsString(lastIncidentArgs.Get("lineCode")) != "1" || jsNumber(lastIncidentArgs.Get("minDelay")) != 5 {
		t.Fatalf("unexpected getDelayIncidents args: %s", toJSON(lastIncidentArgs))
	}
	if jsString(i1.Get("lineId")) != "1" || jsString(i2.Get("lineId")) != "1" {
		t.Fatalf("unexpected incident envelopes: i1=%s i2=%s", toJSON(i1), toJSON(i2))
	}

	// 3. get_gps_gaps twice -> 1 getGpsGapHotspots query
	g1 := decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":7,"lineCode":"L2"}}}`, nil))
	g2 := decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":7,"lineCode":"L2"}}}`, nil))
	if counts["getGpsGapHotspots"] != 1 {
		t.Fatalf("expected 1 getGpsGapHotspots query for 2 MCP calls, got %d", counts["getGpsGapHotspots"])
	}
	if jsString(g1.Get("lineCode")) != "L2" || jsString(g2.Get("lineCode")) != "L2" {
		t.Fatalf("unexpected gps gaps envelopes: g1=%s g2=%s", toJSON(g1), toJSON(g2))
	}
}

func TestHTTPAndMCPShareAnalyticsCache(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	counts := map[string]int{}
	s := newTestMCPServer(t, func(op string, args any, _ float64) (any, error) {
		counts[op]++
		switch op {
		case "getOperatorReport":
			return O("operators", []any{O("id", "fgc", "visits", 19.0)}), nil
		case "getDelayIncidents":
			return O("lineCode", field(args, "lineCode"), "topIncidents", []any{O("lineCode", "L1", "maxDelayMin", 11.0)}), nil
		case "getGpsGapHotspots":
			return O("cells", []any{}, "gaps", []any{O("lineCode", "L2", "count", 3.0)}, "totals", O("gaps", 3.0)), nil
		default:
			return O(), nil
		}
	})
	s.reports.cached["24"] = newReportEntry(O(
		"summary", O("totalVisits", 100.0),
		"meta", O("generatedTimestamp", float64(nowMs())),
	))
	s.reports.cached["48"] = newReportEntry(O(
		"summary", O("totalVisits", 200.0),
		"meta", O("generatedTimestamp", float64(nowMs())),
	))

	// Operators: HTTP -> MCP
	opHTTP := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators?hours=24", nil, s.hOperators)
	if opHTTP.status != 200 || opHTTP.h.Get("X-Cache") != "MISS" || opHTTP.h.Get("Cache-Control") != "public, max-age=15" {
		t.Fatalf("HTTP operators MISS unexpected: status=%d X-Cache=%q CC=%q", opHTTP.status, opHTTP.h.Get("X-Cache"), opHTTP.h.Get("Cache-Control"))
	}
	_ = decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_punctuality_summary","arguments":{"hours":24}}}`, nil))
	if counts["getOperatorReport"] != 1 {
		t.Fatalf("HTTP->MCP operators should hit cache: count=%d", counts["getOperatorReport"])
	}

	// Operators: MCP -> HTTP (48h window)
	_ = decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_punctuality_summary","arguments":{"hours":48}}}`, nil))
	opHTTP2 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators?hours=48", nil, s.hOperators)
	if opHTTP2.status != 200 || opHTTP2.h.Get("X-Cache") != "HIT" || counts["getOperatorReport"] != 2 {
		t.Fatalf("MCP->HTTP operators should hit cache: status=%d X-Cache=%q count=%d", opHTTP2.status, opHTTP2.h.Get("X-Cache"), counts["getOperatorReport"])
	}

	// Incidents (filtered line): HTTP -> MCP
	incHTTP := runHandlerReq(t, s, http.MethodGet, "/api/analytics/incidents?line=1&hours=24&limit=10", nil, s.hIncidents)
	if incHTTP.status != 200 || incHTTP.h.Get("X-Cache") != "MISS" || incHTTP.h.Get("Cache-Control") != "public, max-age=30" {
		t.Fatalf("HTTP incidents MISS unexpected: status=%d X-Cache=%q CC=%q", incHTTP.status, incHTTP.h.Get("X-Cache"), incHTTP.h.Get("Cache-Control"))
	}
	_ = decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"lineId":"1","limit":10}}}`, nil))
	if counts["getDelayIncidents"] != 1 {
		t.Fatalf("HTTP->MCP incidents should hit cache: count=%d", counts["getDelayIncidents"])
	}

	// Incidents (unfiltered): MCP -> HTTP
	_ = decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"limit":20}}}`, nil))
	incHTTP2 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/incidents?hours=24&limit=20", nil, s.hIncidents)
	if incHTTP2.status != 200 || incHTTP2.h.Get("X-Cache") != "HIT" || counts["getDelayIncidents"] != 2 {
		t.Fatalf("MCP->HTTP incidents should hit cache: status=%d X-Cache=%q count=%d", incHTTP2.status, incHTTP2.h.Get("X-Cache"), counts["getDelayIncidents"])
	}

	// GPS Gaps: HTTP -> MCP (verify HTTP-only fields present in HTTP and absent from MCP)
	gapHTTP := runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps?days=7&line=L2", nil, s.hGpsGaps)
	if gapHTTP.status != 200 || gapHTTP.h.Get("X-Cache") != "MISS" {
		t.Fatalf("HTTP gps-gaps MISS unexpected: status=%d X-Cache=%q", gapHTTP.status, gapHTTP.h.Get("X-Cache"))
	}
	gapHTTPObj, err := parseJSON(gapHTTP.body)
	if err != nil {
		t.Fatalf("invalid HTTP gps-gaps JSON: %v", err)
	}
	for _, k := range []string{"success", "agency", "signalMode", "lines", "availableAgencies"} {
		if isUndef(field(gapHTTPObj, k)) {
			t.Fatalf("HTTP gps-gaps MISS missing %q: %s", k, string(gapHTTP.body))
		}
	}

	gapMCP := decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":7,"lineCode":"L2"}}}`, nil))
	if counts["getGpsGapHotspots"] != 1 {
		t.Fatalf("HTTP->MCP gps-gaps should hit cache: count=%d", counts["getGpsGapHotspots"])
	}
	if len(gapMCP.Keys()) != 3 || !gapMCP.Has("days") || !gapMCP.Has("lineCode") || !gapMCP.Has("gpsGaps") {
		t.Fatalf("MCP get_gps_gaps envelope keys=%v, want [days lineCode gpsGaps]", gapMCP.Keys())
	}
	innerGaps, _ := gapMCP.Get("gpsGaps").(*Obj)
	for _, forbidden := range []string{"success", "agency", "signalMode", "lines", "availableAgencies"} {
		if innerGaps != nil && innerGaps.Has(forbidden) {
			t.Fatalf("HTTP-only field %q leaked into MCP gpsGaps payload: %s", forbidden, toJSON(innerGaps))
		}
	}

	// GPS Gaps: MCP -> HTTP (14d window; verify HTTP HIT still includes all HTTP-only fields)
	_ = decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":14,"lineCode":"L2"}}}`, nil))
	gapHTTP2 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps?days=14&line=2", nil, s.hGpsGaps)
	if gapHTTP2.status != 200 || gapHTTP2.h.Get("X-Cache") != "HIT" || counts["getGpsGapHotspots"] != 2 {
		t.Fatalf("MCP->HTTP gps-gaps should hit cache: status=%d X-Cache=%q count=%d", gapHTTP2.status, gapHTTP2.h.Get("X-Cache"), counts["getGpsGapHotspots"])
	}
	gapHTTP2Obj, err := parseJSON(gapHTTP2.body)
	if err != nil {
		t.Fatalf("invalid HTTP gps-gaps HIT JSON: %v", err)
	}
	for _, k := range []string{"success", "agency", "signalMode", "lines", "availableAgencies"} {
		if isUndef(field(gapHTTP2Obj, k)) {
			t.Fatalf("HTTP gps-gaps HIT missing %q: %s", k, string(gapHTTP2.body))
		}
	}
}

func TestHTTPAndMCPConcurrentSingleflightCoalescing(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	cases := []struct {
		name      string
		op        string
		httpPath  string
		httpFn    func(*Server) func(*xreq, *xres) error
		mcpBody   string
		queryResp any
	}{
		{
			name:      "operators",
			op:        "getOperatorReport",
			httpPath:  "/api/analytics/operators?hours=24",
			httpFn:    func(s *Server) func(*xreq, *xres) error { return s.hOperators },
			mcpBody:   `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_punctuality_summary","arguments":{"hours":24}}}`,
			queryResp: O("operators", []any{O("id", "renfe_rodalies", "visits", 12.0)}),
		},
		{
			name:      "incidents",
			op:        "getDelayIncidents",
			httpPath:  "/api/analytics/incidents?line=1&hours=24&limit=10",
			httpFn:    func(s *Server) func(*xreq, *xres) error { return s.hIncidents },
			mcpBody:   `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"lineId":"1","limit":10}}}`,
			queryResp: O("lineCode", "1", "topIncidents", []any{O("lineCode", "L1", "maxDelayMin", 8.0)}),
		},
		{
			name:      "gpsgaps",
			op:        "getGpsGapHotspots",
			httpPath:  "/api/analytics/gps-gaps?days=7&line=L2",
			httpFn:    func(s *Server) func(*xreq, *xres) error { return s.hGpsGaps },
			mcpBody:   `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":7,"lineCode":"L2"}}}`,
			queryResp: O("cells", []any{}, "gaps", []any{O("lineCode", "L2", "count", 4.0)}, "totals", O("gaps", 4.0)),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{}, 4)
			release := make(chan struct{})
			var calls atomic.Int32

			var s *Server
			s = newTestMCPServer(t, nil)
			s.reports.cached["24"] = newReportEntry(O(
				"summary", O("totalVisits", 50.0),
				"meta", O("generatedTimestamp", float64(nowMs())),
			))
			s.historyQueryFn = func(_ context.Context, op string, _ any, _ float64) (any, error) {
				if op != tc.op {
					return O(), nil
				}
				calls.Add(1)
				s.w.await(func() {
					started <- struct{}{}
					<-release
				})
				return tc.queryResp, nil
			}

			var wg sync.WaitGroup
			wg.Add(2)

			var httpRes *xres
			go func() {
				defer wg.Done()
				httpRes = runHandlerReq(t, s, http.MethodGet, tc.httpPath, nil, tc.httpFn(s))
			}()

			var mcpRec *httptest.ResponseRecorder
			go func() {
				defer wg.Done()
				mcpRec = doMCPReq(t, s, "POST", tc.mcpBody, nil)
			}()

			// Wait for the singleflight query to start, then give the second caller
			// a brief window to join the in-flight query before releasing.
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatalf("%s: worker query did not start", tc.name)
			}
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				s.w.mu.Lock()
				joined := false
				for _, f := range s.queryFlights {
					if f.waiters >= 2 {
						joined = true
					}
				}
				s.w.mu.Unlock()
				if joined {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			close(release)
			wg.Wait()

			if got := calls.Load(); got != 1 {
				t.Fatalf("%s: expected 1 coalesced worker query, got %d", tc.name, got)
			}
			if httpRes == nil || httpRes.status != http.StatusOK {
				t.Fatalf("%s: unexpected HTTP status: %v", tc.name, httpRes)
			}
			_ = decodeMCPToolPayload(t, mcpRec)
		})
	}
}

func TestMCPIncidentsStaleWhileRevalidate(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	refreshStarted := make(chan struct{}, 2)
	refreshDone := make(chan struct{})
	var calls atomic.Int32

	var s *Server
	s = newTestMCPServer(t, nil)
	s.historyQueryFn = func(_ context.Context, op string, _ any, _ float64) (any, error) {
		if op == "getDelayIncidents" {
			calls.Add(1)
			s.w.await(func() {
				refreshStarted <- struct{}{}
				<-refreshDone
			})
			return O("lineCode", "ALL", "version", "fresh"), nil
		}
		return O(), nil
	}

	// Seed a 2-minute-old entry (> 60s fresh TTL, < 10m incidentStaleMs).
	staleAt := float64(nowMs()) - 2*60*1000
	s.storeIncidents("ALL_24_20_5", O("lineCode", "ALL", "version", "stale"), staleAt)

	// Two immediate MCP calls while refresh is in flight should both return stale
	// immediately and only spawn one background refresh.
	p1 := decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"limit":20}}}`, nil))
	if jsString(field(p1.Get("incidents"), "version")) != "stale" {
		t.Fatalf("expected stale payload on first SWR call, got %s", toJSON(p1))
	}
	select {
	case <-refreshStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background SWR refresh did not start")
	}

	p2 := decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"limit":20}}}`, nil))
	if jsString(field(p2.Get("incidents"), "version")) != "stale" {
		t.Fatalf("expected stale payload on second SWR call, got %s", toJSON(p2))
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 background refresh, got %d", calls.Load())
	}

	// Let background refresh complete and wait until incidentRefresh clears.
	close(refreshDone)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.refreshMu.Lock()
		busy := s.incidentRefresh["ALL_24_20_5"]
		s.refreshMu.Unlock()
		if !busy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Next HTTP call should serve the freshly updated cache entry as HIT with no new query.
	httpRes := runHandlerReq(t, s, http.MethodGet, "/api/analytics/incidents?hours=24&limit=20", nil, s.hIncidents)
	if httpRes.status != 200 || httpRes.h.Get("X-Cache") != "HIT" {
		t.Fatalf("expected HIT after SWR refresh, got status=%d X-Cache=%q", httpRes.status, httpRes.h.Get("X-Cache"))
	}
	if !strings.Contains(string(httpRes.body), `"version":"fresh"`) {
		t.Fatalf("expected refreshed payload, got %s", string(httpRes.body))
	}
	if calls.Load() != 1 {
		t.Fatalf("expected no extra query after SWR refresh, got %d", calls.Load())
	}
}

func TestSharedAnalyticsCachesDoNotStoreErrorsOrFalsy(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	// 1. Go errors must not be cached.
	errSrv := newTestMCPServer(t, func(op string, _ any, _ float64) (any, error) {
		return nil, errors.New("worker timeout")
	})
	_ = runHandlerReq(t, errSrv, http.MethodGet, "/api/analytics/operators?hours=24", nil, errSrv.hOperators)
	_ = runHandlerReq(t, errSrv, http.MethodGet, "/api/analytics/incidents?hours=24", nil, errSrv.hIncidents)
	_ = runHandlerReq(t, errSrv, http.MethodGet, "/api/analytics/gps-gaps?days=7", nil, errSrv.hGpsGaps)
	if errSrv.operatorCache.Len() != 0 || errSrv.incidentCache.Len() != 0 || errSrv.gpsGapCache.Len() != 0 {
		t.Fatalf("errors should not be cached: op=%d inc=%d gap=%d",
			errSrv.operatorCache.Len(), errSrv.incidentCache.Len(), errSrv.gpsGapCache.Len())
	}

	// 2. Payload-level error objects must not be cached.
	payloadErrSrv := newTestMCPServer(t, func(op string, _ any, _ float64) (any, error) {
		return O("error", "query failed"), nil
	})
	_ = runHandlerReq(t, payloadErrSrv, http.MethodGet, "/api/analytics/operators?hours=24", nil, payloadErrSrv.hOperators)
	incRes := runHandlerReq(t, payloadErrSrv, http.MethodGet, "/api/analytics/incidents?hours=24", nil, payloadErrSrv.hIncidents)
	_ = runHandlerReq(t, payloadErrSrv, http.MethodGet, "/api/analytics/gps-gaps?days=7", nil, payloadErrSrv.hGpsGaps)
	if payloadErrSrv.operatorCache.Len() != 0 || payloadErrSrv.incidentCache.Len() != 0 || payloadErrSrv.gpsGapCache.Len() != 0 {
		t.Fatalf("error payloads should not be cached: op=%d inc=%d gap=%d",
			payloadErrSrv.operatorCache.Len(), payloadErrSrv.incidentCache.Len(), payloadErrSrv.gpsGapCache.Len())
	}
	if incRes.h.Get("Cache-Control") != "" {
		t.Fatalf("incidents error payload should not set Cache-Control, got %q", incRes.h.Get("Cache-Control"))
	}

	// 3. Falsy/nil payloads must not be cached.
	nilSrv := newTestMCPServer(t, func(op string, _ any, _ float64) (any, error) {
		return nil, nil
	})
	_ = runHandlerReq(t, nilSrv, http.MethodGet, "/api/analytics/operators?hours=24", nil, nilSrv.hOperators)
	_ = runHandlerReq(t, nilSrv, http.MethodGet, "/api/analytics/incidents?hours=24", nil, nilSrv.hIncidents)
	_ = runHandlerReq(t, nilSrv, http.MethodGet, "/api/analytics/gps-gaps?days=7", nil, nilSrv.hGpsGaps)
	if nilSrv.operatorCache.Len() != 0 || nilSrv.incidentCache.Len() != 0 || nilSrv.gpsGapCache.Len() != 0 {
		t.Fatalf("nil payloads should not be cached: op=%d inc=%d gap=%d",
			nilSrv.operatorCache.Len(), nilSrv.incidentCache.Len(), nilSrv.gpsGapCache.Len())
	}
}

type failingReader struct {
	err error
}

func (r failingReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestMCPErrorEnvelopesAndRateLimit(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	// 1. Rate-limit 429 with Retry-After and JSON-RPC -32029.
	limitedSrv := newTestMCPServer(t, nil)
	limitedSrv.limiter = newAPILimiter()
	limitedSrv.limiter.limit = 1

	rec := doMCPReq(t, limitedSrv, "POST", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("first request under limit failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doMCPReq(t, limitedSrv, "POST", `{"jsonrpc":"2.0","id":2,"method":"ping"}`, nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when rate-limited, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429")
	}
	env := decodeObj(t, rec.Body.Bytes())
	if jsNumber(field(env.Get("error"), "code")) != -32029 {
		t.Fatalf("expected JSON-RPC -32029, got %s", rec.Body.String())
	}

	s := newTestMCPServer(t, nil)

	// 2. Failing io.Reader body -> 400 and JSON-RPC -32700.
	req := httptest.NewRequest("POST", "/mcp", io.NopCloser(failingReader{err: errors.New("read boom")}))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on body read error, got %d: %s", rec.Code, rec.Body.String())
	}
	env = decodeObj(t, rec.Body.Bytes())
	if jsNumber(field(env.Get("error"), "code")) != -32700 {
		t.Fatalf("expected JSON-RPC -32700 on body read error, got %s", rec.Body.String())
	}

	// 3. Non-object JSON-RPC payload -> 400 and -32600.
	rec = doMCPReq(t, s, "POST", `[1,2,3]`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on array payload, got %d: %s", rec.Code, rec.Body.String())
	}
	env = decodeObj(t, rec.Body.Bytes())
	if jsNumber(field(env.Get("error"), "code")) != -32600 {
		t.Fatalf("expected -32600 on array payload, got %s", rec.Body.String())
	}

	// 4. Wrong jsonrpc version -> 400 and -32600, preserving id.
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"1.0","id":7,"method":"ping"}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on wrong jsonrpc version, got %d: %s", rec.Code, rec.Body.String())
	}
	env = decodeObj(t, rec.Body.Bytes())
	if jsNumber(field(env.Get("error"), "code")) != -32600 || jsNumber(env.Get("id")) != 7 {
		t.Fatalf("expected -32600 with id=7, got %s", rec.Body.String())
	}

	// 5. Missing/empty method -> 400 and -32600, preserving id.
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":8,"method":""}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty method, got %d: %s", rec.Code, rec.Body.String())
	}
	env = decodeObj(t, rec.Body.Bytes())
	if jsNumber(field(env.Get("error"), "code")) != -32600 || jsNumber(env.Get("id")) != 8 {
		t.Fatalf("expected -32600 with id=8, got %s", rec.Body.String())
	}

	// 6. Unknown method -> 200 and -32601.
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":9,"method":"unknown/op"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on unknown method, got %d: %s", rec.Code, rec.Body.String())
	}
	env = decodeObj(t, rec.Body.Bytes())
	if jsNumber(field(env.Get("error"), "code")) != -32601 || jsNumber(env.Get("id")) != 9 {
		t.Fatalf("expected -32601 with id=9, got %s", rec.Body.String())
	}
}

func TestMCPIDAndClampInt(t *testing.T) {
	if got := mcpID(nil); got != nil {
		t.Fatalf("mcpID(nil) = %v, want nil", got)
	}
	if got := mcpID(O()); got != nil {
		t.Fatalf("mcpID(empty) = %v, want nil", got)
	}
	if got := mcpID(O("id", Undefined)); got != nil {
		t.Fatalf("mcpID(Undefined) = %v, want nil", got)
	}
	if got := mcpID(O("id", 42.0)); got != 42.0 {
		t.Fatalf("mcpID(42) = %v, want 42", got)
	}

	if got := mcpClampInt(nil, "hours", 24, 1, 168); got != 24 {
		t.Fatalf("mcpClampInt(nil) = %d, want 24", got)
	}
	if got := mcpClampInt(O("other", 5.0), "hours", 24, 1, 168); got != 24 {
		t.Fatalf("mcpClampInt(missing) = %d, want 24", got)
	}
	if got := mcpClampInt(O("hours", math.NaN()), "hours", 24, 1, 168); got != 24 {
		t.Fatalf("mcpClampInt(NaN) = %d, want 24", got)
	}
	if got := mcpClampInt(O("hours", "not-a-num"), "hours", 24, 1, 168); got != 24 {
		t.Fatalf("mcpClampInt(non-numeric) = %d, want 24", got)
	}
	if got := mcpClampInt(O("hours", 0.0), "hours", 24, 1, 168); got != 1 {
		t.Fatalf("mcpClampInt(below min) = %d, want 1", got)
	}
	if got := mcpClampInt(O("hours", 999.0), "hours", 24, 1, 168); got != 168 {
		t.Fatalf("mcpClampInt(above max) = %d, want 168", got)
	}
	if got := mcpClampInt(O("hours", 12.6), "hours", 24, 1, 168); got != 13 {
		t.Fatalf("mcpClampInt(in range) = %d, want 13", got)
	}
}

func TestMCPResourceAndToolErrorContracts(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")

	s := newTestMCPServer(t, func(op string, _ any, _ float64) (any, error) {
		return nil, errors.New("worker failed: " + op)
	})

	// 1. resources/read: nil params (-32602), arribo://health, unknown URI (-32002).
	rec := doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":1,"method":"resources/read"}`, nil)
	env := decodeObj(t, rec.Body.Bytes())
	if jsNumber(field(env.Get("error"), "code")) != -32602 {
		t.Fatalf("expected -32602 for nil resources/read params, got %s", rec.Body.String())
	}

	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"arribo://health"}}`, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "readiness") {
		t.Fatalf("arribo://health resource read failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"arribo://unknown"}}`, nil)
	env = decodeObj(t, rec.Body.Bytes())
	if jsNumber(field(env.Get("error"), "code")) != -32002 {
		t.Fatalf("expected -32002 for unknown URI, got %s", rec.Body.String())
	}

	// 2. tools/call: nil params (-32602) and empty tool name (-32602).
	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":4,"method":"tools/call"}`, nil)
	env = decodeObj(t, rec.Body.Bytes())
	if jsNumber(field(env.Get("error"), "code")) != -32602 {
		t.Fatalf("expected -32602 for nil tools/call params, got %s", rec.Body.String())
	}

	rec = doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":""}}`, nil)
	env = decodeObj(t, rec.Body.Bytes())
	if jsNumber(field(env.Get("error"), "code")) != -32602 {
		t.Fatalf("expected -32602 for empty tool name, got %s", rec.Body.String())
	}

	// 3. Worker errors wrap as isError: true for all three historical query tools.
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"punctuality", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"get_punctuality_summary","arguments":{"hours":24}}}`, "worker failed: generateReport"},
		{"incidents", `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_recent_incidents","arguments":{"hours":24,"limit":5}}}`, "worker failed: getDelayIncidents"},
		{"gps_gaps", `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"get_gps_gaps","arguments":{"days":7}}}`, "worker failed: getGpsGapHotspots"},
	} {
		rec = doMCPReq(t, s, "POST", tc.body, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", tc.name, rec.Code)
		}
		env = decodeObj(t, rec.Body.Bytes())
		resObj, _ := env.Get("result").(*Obj)
		if resObj == nil || !truthy(resObj.Get("isError")) {
			t.Fatalf("%s: expected isError=true, got %s", tc.name, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s: expected error text %q in %s", tc.name, tc.want, rec.Body.String())
		}
	}

	// 4. mcpBuildMataroFleetStatus emits available: false when line fleet summary is unavailable.
	s.w.tracker = nil
	fleet := decodeMCPToolPayload(t, doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"get_mataro_fleet_status","arguments":{}}}`, nil))
	lines, _ := fleet.Get("lines").([]any)
	if len(lines) != len(mataroAgency.LineIDs) {
		t.Fatalf("expected %d lines, got %d", len(mataroAgency.LineIDs), len(lines))
	}
	for _, item := range lines {
		if truthy(field(item, "available")) {
			t.Fatalf("expected available=false when tracker unavailable, got %s", toJSON(item))
		}
	}
	if field(fleet.Get("totals"), "fleetCoveragePct") != nil {
		t.Fatalf("expected nil fleetCoveragePct when no scheduled vehicles, got %v", field(fleet.Get("totals"), "fleetCoveragePct"))
	}
}
