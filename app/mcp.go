package main

// Read-only Streamable HTTP Model Context Protocol (MCP) endpoint at /mcp.
//
// Exposes Arribo!'s live telemetry, poller health, schedule drift, and
// Observatori analytics to external AI agents (e.g. Google Stitch Loop) without
// touching SQLite directly on the server side (historical queries go through
// the worker bridge, just like the HTTP API).
//
// Configuration:
//   ARRIBO_MCP=1          enable /mcp (or set ARRIBO_MCP_TOKEN, which also enables it)
//   ARRIBO_MCP_TOKEN=...  optional; when set, requires "Authorization: Bearer <token>"

import (
	"context"
	"crypto/subtle"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	mcpMaxBodyBytes        = 16 * 1024
	mcpProtocolVersion     = "2025-03-26"
	mcpPrevProtocolVersion = "2024-11-05"
)

func mcpToken() string {
	return strings.TrimSpace(os.Getenv("ARRIBO_MCP_TOKEN"))
}

func mcpEnabled() bool {
	if mcpToken() != "" {
		return true
	}
	v := strings.TrimSpace(os.Getenv("ARRIBO_MCP"))
	return v == "1" || strings.EqualFold(v, "true")
}

func mcpCheckAuth(r *http.Request) bool {
	tok := mcpToken()
	if tok == "" {
		return true
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return false
	}
	got := auth[len(prefix):]
	return subtle.ConstantTimeCompare([]byte(got), []byte(tok)) == 1
}

// handleMCP handles /mcp requests before the read-only GET/HEAD guard in
// ServeHTTP. It is strictly read-only: every exposed tool and resource only
// inspects live in-memory telemetry or queries the worker bridge.
func (s *Server) handleMCP(q *xreq, res *xres) {
	res.h.Set("Cache-Control", "no-store")
	res.h.Set("X-Robots-Tag", "noindex, nofollow")

	// CORS for remote MCP clients (e.g. Stitch Loop, browser inspectors).
	if origin := q.r.Header.Get("Origin"); origin != "" {
		res.h.Set("Access-Control-Allow-Origin", origin)
		res.h.Set("Vary", "Origin")
	} else {
		res.h.Set("Access-Control-Allow-Origin", "*")
	}
	res.h.Set("Access-Control-Allow-Methods", "POST, DELETE, OPTIONS")
	res.h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Accept, Mcp-Session-Id, MCP-Protocol-Version")
	res.h.Set("Access-Control-Expose-Headers", "Mcp-Session-Id")

	if q.method == "OPTIONS" {
		res.status = http.StatusNoContent
		res.ended = true
		_ = res.flush()
		return
	}

	if !mcpEnabled() {
		res.status = http.StatusNotFound
		res.json(O("success", false, "error", "MCP endpoint is disabled."))
		_ = res.flush()
		return
	}

	if !mcpCheckAuth(q.r) {
		res.h.Set("WWW-Authenticate", `Bearer realm="arribo-mcp"`)
		res.status = http.StatusUnauthorized
		res.json(O("jsonrpc", "2.0", "id", nil, "error", O("code", -32001.0, "message", "Unauthorized")))
		_ = res.flush()
		return
	}

	if retry := s.limiter.allow("GET", "/mcp", clientKey(q.ip)); retry > 0 {
		res.h.Set("Retry-After", itoa(retry))
		res.status = http.StatusTooManyRequests
		res.json(O("jsonrpc", "2.0", "id", nil, "error", O("code", -32029.0, "message", "Too many requests; retry shortly.")))
		_ = res.flush()
		return
	}

	switch q.method {
	case "DELETE":
		// Stateless server: acknowledge session termination cleanly.
		res.status = http.StatusOK
		res.ended = true
		_ = res.flush()
		return
	case "POST":
		// handled below
	default:
		res.h.Set("Allow", "POST, DELETE, OPTIONS")
		res.status = http.StatusMethodNotAllowed
		res.json(O("jsonrpc", "2.0", "id", nil, "error", O("code", -32600.0, "message", "Method Not Allowed: POST JSON-RPC 2.0 to /mcp.")))
		_ = res.flush()
		return
	}

	raw, err := io.ReadAll(io.LimitReader(q.r.Body, mcpMaxBodyBytes+1))
	if err != nil {
		res.status = http.StatusBadRequest
		res.json(mcpErrObj(nil, -32700, "Failed to read request body"))
		_ = res.flush()
		return
	}
	if len(raw) > mcpMaxBodyBytes {
		res.status = http.StatusRequestEntityTooLarge
		res.json(mcpErrObj(nil, -32600, "Request body exceeds 16 KiB limit"))
		_ = res.flush()
		return
	}

	parsed, perr := parseJSON(raw)
	if perr != nil {
		res.status = http.StatusBadRequest
		res.json(mcpErrObj(nil, -32700, "Parse error: invalid JSON"))
		_ = res.flush()
		return
	}

	reqObj, ok := parsed.(*Obj)
	if !ok || reqObj == nil {
		res.status = http.StatusBadRequest
		res.json(mcpErrObj(nil, -32600, "Invalid Request: expected JSON-RPC object"))
		_ = res.flush()
		return
	}

	if v, ok := reqObj.Get("jsonrpc").(string); !ok || v != "2.0" {
		res.status = http.StatusBadRequest
		res.json(mcpErrObj(mcpID(reqObj), -32600, "Invalid Request: jsonrpc must be \"2.0\""))
		_ = res.flush()
		return
	}

	method, _ := reqObj.Get("method").(string)
	if method == "" {
		res.status = http.StatusBadRequest
		res.json(mcpErrObj(mcpID(reqObj), -32600, "Invalid Request: missing method"))
		_ = res.flush()
		return
	}

	hasID := reqObj.Has("id")
	var id any
	if hasID {
		var ok bool
		id, ok = mcpValidID(reqObj.Get("id"))
		if !ok {
			res.status = http.StatusBadRequest
			res.json(mcpErrObj(nil, -32600, "Invalid Request: id must be a string or number"))
			_ = res.flush()
			return
		}
	}

	// Notifications (no "id") return 202 Accepted with an empty body per MCP Streamable HTTP.
	if !hasID {
		res.status = http.StatusAccepted
		res.ended = true
		_ = res.flush()
		return
	}

	var params *Obj
	if reqObj.Has("params") {
		p, ok := reqObj.Get("params").(*Obj)
		if !ok || p == nil {
			res.status = http.StatusOK
			res.json(mcpErrObj(id, -32602, "Invalid params: params must be an object"))
			_ = res.flush()
			return
		}
		params = p
	}

	var resp *Obj
	switch method {
	case "initialize":
		proto := mcpProtocolVersion
		if params != nil {
			if cp, ok := params.Get("protocolVersion").(string); ok && (cp == mcpProtocolVersion || cp == mcpPrevProtocolVersion) {
				proto = cp
			}
		}
		resp = mcpResultObj(id, O(
			"protocolVersion", proto,
			"capabilities", O(
				"tools", O("listChanged", false),
				"resources", O("subscribe", false, "listChanged", false),
			),
			"serverInfo", O(
				"name", "arribo-telemetry",
				"version", "1.1.0",
			),
			"instructions", mcpInstructions,
		))

	case "ping":
		resp = mcpResultObj(id, O())

	case "tools/list":
		resp = mcpResultObj(id, O("tools", mcpToolDefinitions()))

	case "tools/call":
		resp = s.mcpHandleToolCall(q, id, params)

	case "resources/list":
		resp = mcpResultObj(id, O("resources", mcpResourceDefinitions()))

	case "resources/read":
		resp = s.mcpHandleResourceRead(id, params)

	default:
		resp = mcpErrObj(id, -32601, "Method not found: "+method)
	}

	res.status = http.StatusOK
	res.json(resp)
	_ = res.flush()
}

func mcpValidID(v any) (any, bool) {
	switch id := v.(type) {
	case string:
		return id, true
	case float64:
		if isFinite(id) {
			return id, true
		}
	case int:
		return float64(id), true
	case int64:
		return float64(id), true
	}
	return nil, false
}

func mcpID(req *Obj) any {
	if req == nil || !req.Has("id") {
		return nil
	}
	if id, ok := mcpValidID(req.Get("id")); ok {
		return id
	}
	return nil
}

func mcpResultObj(id any, result any) *Obj {
	return O("jsonrpc", "2.0", "id", id, "result", result)
}

func mcpErrObj(id any, code int, msg string) *Obj {
	return O("jsonrpc", "2.0", "id", id, "error", O("code", float64(code), "message", msg))
}

func mcpToolTextResult(id any, payload any, isError bool) *Obj {
	text := string(toJSON(payload))
	return mcpResultObj(id, O(
		"content", []any{O("type", "text", "text", text)},
		"isError", isError,
	))
}

func mcpReadOnlyAnnotations() *Obj {
	return O(
		"readOnlyHint", true,
		"destructiveHint", false,
		"idempotentHint", true,
		"openWorldHint", false,
	)
}

var mcpPunctualityHours = []int{24, 48, 168}

func mcpMataroLineCodes() []string {
	out := make([]string, len(mataroAgency.LineIDs))
	for i, id := range mataroAgency.LineIDs {
		out[i] = "L" + id
	}
	return out
}

func mcpStringSliceAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func mcpIntSliceAny(ns []int) []any {
	out := make([]any, len(ns))
	for i, n := range ns {
		out[i] = float64(n)
	}
	return out
}

func mcpToolDefinitions() []any {
	return append(mcpTripToolDefinitions(),
		O(
			"name", "get_service_health",
			"description", "Returns Arribo! liveness, readiness, worker heartbeat/restarts, report freshness, and Mataró timetable season validity & nightly maresme.net schedule drift.",
			"inputSchema", O("type", "object", "properties", O(), "additionalProperties", false),
			"annotations", mcpReadOnlyAnnotations(),
		),
		O(
			"name", "get_mataro_fleet_status",
			"description", "Returns Mataró Bus Urbà (L1-L8) live GPS vs estimated vs dead-reckoned vs scheduled bus counts, fleet coverage %, and upstream SIRI circuit/canary/anomaly state.",
			"inputSchema", O("type", "object", "properties", O(), "additionalProperties", false),
			"annotations", mcpReadOnlyAnnotations(),
		),
		O(
			"name", "get_catalonia_feeds_status",
			"description", "Returns live poller health and active vehicle counts across all Catalonia rail and bus operators (Rodalies, FGC, TRAM, TMB, AMB, Moventis, Sagalés, Girona, Lleida, Reus, Moventis NAP).",
			"inputSchema", O("type", "object", "properties", O(), "additionalProperties", false),
			"annotations", mcpReadOnlyAnnotations(),
		),
		O(
			"name", "get_punctuality_summary",
			"description", "Returns Observatori punctuality metrics (early/on-time/late/severe-late bands, per-line averages, distinct episodes) for Mataró Bus Urbà and Rodalies/FGC over the requested window.",
			"inputSchema", O(
				"type", "object",
				"properties", O(
					"hours", O(
						"type", "integer",
						"description", "Lookback window in hours (24, 48, or 168; default 24).",
						"enum", mcpIntSliceAny(mcpPunctualityHours),
						"default", 24.0,
					),
				),
				"additionalProperties", false,
			),
			"annotations", mcpReadOnlyAnnotations(),
		),
		O(
			"name", "get_recent_incidents",
			"description", "Returns recent forensic delay episodes (grouped by line+vehicle) from the Observatori over the requested window.",
			"inputSchema", O(
				"type", "object",
				"properties", O(
					"hours", O("type", "integer", "description", "Lookback window in hours (1-168, default 24).", "minimum", 1.0, "maximum", 168.0),
					"lineId", O("type", "string", "description", "Optional Mataró line ID filter (\"1\"..\"8\").", "enum", mataroAgency.lineIDsAny()),
					"limit", O("type", "integer", "description", "Maximum incidents to return (1-50, default 20).", "minimum", 1.0, "maximum", 50.0),
				),
				"additionalProperties", false,
			),
			"annotations", mcpReadOnlyAnnotations(),
		),
		O(
			"name", "get_gps_gaps",
			"description", "Returns Mataró GPS blind spots / phantom stretches observed over the requested window.",
			"inputSchema", O(
				"type", "object",
				"properties", O(
					"days", O("type", "integer", "description", "Lookback window in days (1-30, default 7).", "minimum", 1.0, "maximum", 30.0),
					"lineCode", O("type", "string", "description", "Optional Mataró line code filter (\"L1\"..\"L8\").", "enum", mcpStringSliceAny(mcpMataroLineCodes())),
				),
				"additionalProperties", false,
			),
			"annotations", mcpReadOnlyAnnotations(),
		),
	)
}

func mcpResourceDefinitions() []any {
	return []any{
		O(
			"uri", "arribo://health",
			"name", "Arribo Service Health & Schedule Drift",
			"description", "Live liveness, readiness, worker status, and Mataró timetable season/drift snapshot.",
			"mimeType", "application/json",
		),
		O(
			"uri", "arribo://feeds",
			"name", "Catalonia Live Feeds Status",
			"description", "Per-operator poller freshness, error state, and live vehicle counts across Catalonia.",
			"mimeType", "application/json",
		),
	}
}

func (s *Server) mcpHandleResourceRead(id any, params *Obj) *Obj {
	if params == nil || !params.Has("uri") {
		return mcpErrObj(id, -32602, "Invalid params: missing uri")
	}
	uri, ok := params.Get("uri").(string)
	if !ok {
		return mcpErrObj(id, -32602, "Invalid params: uri must be a string")
	}
	var data any
	switch uri {
	case "arribo://health":
		data = s.mcpBuildServiceHealth()
	case "arribo://feeds":
		data = s.mcpBuildCataloniaFeedsStatus()
	default:
		return mcpErrObj(id, -32002, "Resource not found: "+uri)
	}
	return mcpResultObj(id, O(
		"contents", []any{
			O("uri", uri, "mimeType", "application/json", "text", string(toJSON(data))),
		},
	))
}

func (s *Server) mcpHandleToolCall(q *xreq, id any, params *Obj) *Obj {
	ctx := q.r.Context()
	if params == nil || !params.Has("name") {
		return mcpErrObj(id, -32602, "Invalid params: missing tool name")
	}
	name, ok := params.Get("name").(string)
	if !ok || name == "" {
		return mcpErrObj(id, -32602, "Invalid params: missing tool name")
	}
	var args *Obj
	if params.Has("arguments") {
		a, ok := params.Get("arguments").(*Obj)
		if !ok || a == nil {
			return mcpErrObj(id, -32602, "Invalid params: arguments must be an object")
		}
		args = a
	}

	if answer := s.mcpTripCall(q, id, name, args); answer != nil {
		return answer
	}
	switch name {
	case "get_punctuality_summary", "get_recent_incidents", "get_gps_gaps": // they read the history
		if s.limiter.spend(kindAnalytics, clientKey(q.ip)) > 0 {
			return mcpErrObj(id, -32029, "Too many requests; retry shortly.")
		}
	}
	switch name {
	case "get_service_health":
		if errMsg := mcpRejectUnknownKeys(args); errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		return mcpToolTextResult(id, s.mcpBuildServiceHealth(), false)
	case "get_mataro_fleet_status":
		if errMsg := mcpRejectUnknownKeys(args); errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		return mcpToolTextResult(id, s.mcpBuildMataroFleetStatus(), false)
	case "get_catalonia_feeds_status":
		if errMsg := mcpRejectUnknownKeys(args); errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		return mcpToolTextResult(id, s.mcpBuildCataloniaFeedsStatus(), false)
	case "get_punctuality_summary":
		if errMsg := mcpRejectUnknownKeys(args, "hours"); errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		hours, errMsg := mcpStrictIntEnum(args, "hours", 24, mcpPunctualityHours)
		if errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		data, err := s.mcpBuildPunctualitySummary(ctx, hours)
		if err != nil {
			return mcpToolTextResult(id, O("error", err.Error()), true)
		}
		isErr := mcpHasPayloadError(data) || mcpHasPayloadError(data.Get("mataro")) || mcpHasPayloadError(data.Get("railOperators"))
		return mcpToolTextResult(id, data, isErr)
	case "get_recent_incidents":
		if errMsg := mcpRejectUnknownKeys(args, "hours", "lineId", "limit"); errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		hours, errMsg := mcpStrictInt(args, "hours", 24, 1, 168)
		if errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		limit, errMsg := mcpStrictInt(args, "limit", 20, 1, 50)
		if errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		lineID, errMsg := mcpStrictStringEnum(args, "lineId", mataroAgency.LineIDs)
		if errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		data, err := s.mcpBuildRecentIncidents(ctx, hours, lineID, limit)
		if err != nil {
			return mcpToolTextResult(id, O("error", err.Error()), true)
		}
		isErr := mcpHasPayloadError(data) || mcpHasPayloadError(data.Get("incidents"))
		return mcpToolTextResult(id, data, isErr)
	case "get_gps_gaps":
		if errMsg := mcpRejectUnknownKeys(args, "days", "lineCode"); errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		days, errMsg := mcpStrictInt(args, "days", 7, 1, 30)
		if errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		lineCode, errMsg := mcpStrictStringEnum(args, "lineCode", mcpMataroLineCodes())
		if errMsg != "" {
			return mcpErrObj(id, -32602, errMsg)
		}
		data, err := s.mcpBuildGpsGaps(ctx, days, lineCode)
		if err != nil {
			return mcpToolTextResult(id, O("error", err.Error()), true)
		}
		isErr := mcpHasPayloadError(data) || mcpHasPayloadError(data.Get("gpsGaps"))
		return mcpToolTextResult(id, data, isErr)
	default:
		return mcpErrObj(id, -32602, "Unknown tool: "+name)
	}
}

func mcpHasPayloadError(v any) bool {
	if !truthy(v) {
		return false
	}
	e := field(v, "error")
	return !isUndef(e) && e != nil && truthy(e)
}

func mcpRejectUnknownKeys(args *Obj, allowed ...string) string {
	if args == nil {
		return ""
	}
	for _, k := range args.Keys() {
		if !containsString(allowed, k) {
			return "Invalid params: unknown argument " + k
		}
	}
	return ""
}

func mcpStrictInt(args *Obj, key string, def, minV, maxV int) (int, string) {
	if args == nil || !args.Has(key) {
		return def, ""
	}
	f, ok := args.Get(key).(float64)
	if !ok || !isFinite(f) || math.Trunc(f) != f {
		return 0, "Invalid params: " + key + " must be an integer"
	}
	if f < float64(minV) || f > float64(maxV) {
		return 0, "Invalid params: " + key + " out of range"
	}
	return int(f), ""
}

func mcpStrictIntEnum(args *Obj, key string, def int, allowed []int) (int, string) {
	if args == nil || !args.Has(key) {
		return def, ""
	}
	f, ok := args.Get(key).(float64)
	if !ok || !isFinite(f) || math.Trunc(f) != f {
		return 0, "Invalid params: " + key + " must be an integer"
	}
	for _, a := range allowed {
		if f == float64(a) {
			return a, ""
		}
	}
	return 0, "Invalid params: " + key + " must be one of 24, 48, 168"
}

func mcpStrictStringEnum(args *Obj, key string, allowed []string) (string, string) {
	if args == nil || !args.Has(key) {
		return "", ""
	}
	s, ok := args.Get(key).(string)
	if !ok {
		return "", "Invalid params: " + key + " must be a string"
	}
	if !containsString(allowed, s) {
		return "", "Invalid params: invalid " + key
	}
	return s, ""
}

// ---------------------------------------------------------------- tool builders

func (s *Server) mcpBuildServiceHealth() *Obj {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()

	nowI := nowMs()
	now := float64(nowI)
	worker := s.bridge.getStatus()
	reports := s.reports.getFreshnessStatus()
	ready := serviceStatus(worker, reports, len(s.registry.getAllLines()) > 0, s.shuttingDown, s.hasBeenReady, now)
	v := getScheduleValidity()

	return O(
		"timestamp", now,
		"uptimeSec", math.Round(time.Since(processStart).Seconds()),
		"readiness", ready,
		"worker", O(
			"healthy", worker.Get("isHealthy"),
			"running", worker.Get("isRunning"),
			"heartbeatAgeMs", heartbeatAge(now, worker.Get("lastHeartbeat")),
			"restarts", worker.Get("restarts"),
		),
		"schedule", O(
			"season", v.Get("season"),
			"seasonSource", v.Get("seasonSource"),
			"seasonKnown", v.Get("seasonKnown"),
			"validUntil", v.Get("validUntil"),
			"expired", v.Get("expired"),
			"drift", or(field(worker.Get("metrics"), "scheduleDrift"), nil),
			"holidaysKnownForYear", isHolidayKnown(nowI),
			"seasonOutlook", getSeasonOutlook(nowI),
		),
		"reports", reports,
	)
}

func (s *Server) mcpBuildMataroFleetStatus() *Obj {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()

	nowI := nowMs()
	worker := s.bridge.getStatus()
	metrics := worker.Get("metrics")
	ids := mataroAgency.LineIDs
	lines := make([]any, 0, len(ids))
	var totalLive, totalEst, totalDead, totalSched float64

	for _, id := range ids {
		var summary *fleetSummaryResult
		_ = tryJS(func() { summary = s.w.tracker.getFleetSummary(id, "both", nil) })
		var fs any = Undefined
		if summary != nil && summary.fleetStatus != nil {
			fs = summary.fleetStatus
		}
		if !truthy(fs) {
			lines = append(lines, O("lineId", id, "lineCode", "L"+id, "available", false))
			continue
		}
		live := numberOr0(field(fs, "liveGpsVehicles"))
		est := numberOr0(field(fs, "estimatedVehicles"))
		dead := numberOr0(field(fs, "deadReckonedVehicles"))
		sched := numberOr0(field(fs, "scheduledVehicles"))
		totalLive += live
		totalEst += est
		totalDead += dead
		totalSched += sched
		lines = append(lines, O(
			"lineId", id,
			"lineCode", "L"+id,
			"available", true,
			"liveGps", live,
			"estimated", est,
			"deadReckoned", dead,
			"scheduled", sched,
			"coveragePct", field(fs, "fleetCoveragePct"),
		))
	}

	var covPct any = nil
	if totalSched > 0 {
		covPct = math.Round((totalLive / totalSched) * 100)
	}

	return O(
		"timestamp", float64(nowI),
		"agency", "Mataró Bus Urbà",
		"totals", O(
			"liveGps", totalLive,
			"estimated", totalEst,
			"deadReckoned", totalDead,
			"scheduled", totalSched,
			"fleetCoveragePct", covPct,
		),
		"upstream", or(field(metrics, "upstream"), nil),
		"canary", or(field(metrics, "upstreamCanary"), nil),
		"fleetAnomaly", or(field(metrics, "fleetAnomaly"), nil),
		"lines", lines,
	)
}

func (s *Server) mcpBuildCataloniaFeedsStatus() *Obj {
	return s.mcpBuildCataloniaFeedsStatusAt(time.Now())
}

func (s *Server) mcpBuildCataloniaFeedsStatusAt(now time.Time) *Obj {
	railOps := trainOperatorsSummary(liveTrainFeeds(), now, "")

	// Summarize bus pollers from their atomic snapshots (no lock, no DB).
	busFeeds := make([]any, 0, 7)
	addBusFeed := func(id, name string, enabled bool, counts feedVehicleCounts, extra *Obj) {
		entry := O(
			"id", id,
			"name", name,
			"enabled", enabled,
			"totalVehicles", float64(counts.Total),
			"liveGps", float64(counts.LiveGps),
			"estimated", float64(counts.Estimated),
		)
		if extra != nil {
			for _, k := range extra.Keys() {
				entry.Set(k, extra.Get(k))
			}
		}
		busFeeds = append(busFeeds, entry)
	}

	// Moventis (Mataró + Maresme Casas)
	movP := movLive.Load()
	var movCounts feedVehicleCounts
	var movExtra *Obj
	if movP != nil {
		if snap := movP.snap.Load(); snap != nil && snap.Static != nil {
			movCounts = movVehiclesWithAMBSummary(snap.Static, snap.Lines, snap.Preds, now, nil, nil)
			movExtra = O("configuredLines", float64(len(snap.Lines)))
		}
	}
	addBusFeed("moventis_mataro", "Moventis Mataró & Maresme", movP != nil, movCounts, movExtra)
	addBusFeed("amb_vehicles", "AMB Bus GPS (app API)", ambVehLive.Load() != nil, ambCatalogVehicleCounts(now, nil), nil)
	addBusFeed("sagales", "Sagalés Live GPS", sagalesLive.Load() != nil, sagalesVehicleCounts(now, nil), nil)
	addBusFeed("girona", "TMG Girona", gironaFleetLive.Load() != nil, gironaVehicleCounts(now, nil), nil)
	addBusFeed("lleida", "Moventis Autobusos de Lleida", lleidaFleetLive.Load() != nil, lleidaVehicleCounts(now, nil), nil)
	addBusFeed("moventis_nap", "Moventis Sarfa / Costa / TCC / Sarbus", movNapFleetLive.Load() != nil, movNapVehicleCounts(now, nil), nil)
	addBusFeed("reus", "Reus Transport", reusFleetLive.Load() != nil, reusVehicleCounts(now, nil), nil)
	addBusFeed("rubibus", "Rubíbus GPS", rubibusLive.Load() != nil, rubibusVehicleCounts(now), nil)
	addBusFeed("hife", "HIFE Calafell GPS", hifeLive.Load() != nil, hifeVehicleCounts(now), nil)
	addBusFeed("monbus", "Monbus", monbusLive.Load() != nil, monbusVehicleCounts(now), nil)
	addBusFeed("tmb_bus", "TMB Bus (T-mobilitat)", tmobLive.Load() != nil, tmobVehicleCounts(now), nil)

	return O(
		"timestamp", float64(now.UnixMilli()),
		"gtfsRtAndRail", railOps,
		"busPollers", busFeeds,
	)
}

func (s *Server) mcpBuildPunctualitySummary(ctx context.Context, hours int) (*Obj, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()

	h := float64(hours)
	mataroReport := s.latestReport(h)
	if !reportTruthy(mataroReport) || !truthy(field(mataroReport, "summary")) || objKeysLen(field(mataroReport, "summary")) == 0 {
		allLines := s.registry.getAllLines()
		r, err := s.singleflightQuery(
			ctx,
			"report:"+numToString(h),
			"generateReport",
			O("hours", h, "allLinesCatalog", allLines),
			30000,
		)
		if err != nil {
			return nil, err
		}
		mataroReport = r
	}

	opReport, _, opErr := s.cachedOperatorReport(ctx, h, 0)

	out := O(
		"hours", h,
		"mataro", mataroReport,
	)
	if opErr == nil && truthy(opReport) {
		out.Set("railOperators", opReport)
	}
	if since, err := s.dataSince(ctx); err == nil {
		out.Set("dataSince", since) // a report over a longer period is only partly covered
	}
	return out, nil
}

func (s *Server) mcpBuildRecentIncidents(ctx context.Context, hours int, lineID string, limit int) (*Obj, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()

	data, _, err := s.cachedDelayIncidents(ctx, lineID, float64(hours), float64(limit), 5)
	if err != nil {
		return nil, err
	}
	return O("hours", float64(hours), "lineId", strOrNil(lineID), "incidents", data), nil
}

func (s *Server) mcpBuildGpsGaps(ctx context.Context, days int, lineCode string) (*Obj, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()

	data, _, err := s.cachedGpsGapHotspots(ctx, "", float64(days), lineCode, "", "")
	if err != nil {
		return nil, err
	}
	return O("days", float64(days), "lineCode", strOrNil(lineCode), "gpsGaps", data), nil
}
