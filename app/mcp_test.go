package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
