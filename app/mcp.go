package main

// Read-only Streamable HTTP Model Context Protocol (MCP) endpoint at /mcp.
//
// Exposes Arribo!'s live telemetry, poller health, schedule drift, and
// Observatori analytics to external AI agents (e.g. Google Stitch Loop) without
// touching SQLite directly on the server side (historical queries go through
// the worker bridge, just like the HTTP API).
//
// Configuration:
//   ARRIBO_MCP=1                    enable /mcp without a token (or set ARRIBO_MCP_TOKEN, which also enables it)
//   ARRIBO_MCP_TOKEN=...            optional; when set, enables /mcp and requires "Authorization: Bearer <token>"
//   ARRIBO_MCP_ALLOWED_ORIGINS=...  optional comma-separated CORS Origin allowlist (empty = no cross-origin reflection)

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

func mcpAllowedOrigin(origin string) (string, bool) {
	raw := strings.TrimSpace(os.Getenv("ARRIBO_MCP_ALLOWED_ORIGINS"))
	if raw == "" {
		return "", false
	}
	wildcard := false
	for _, entry := range strings.Split(raw, ",") {
		allowed := strings.TrimSpace(entry)
		if allowed == "" {
			continue
		}
		if allowed == "*" {
			wildcard = true
			continue
		}
		if origin != "" && allowed == origin {
			return origin, true
		}
	}
	if wildcard {
		return "*", true
	}
	return "", false
}

// handleMCP handles /mcp requests before the read-only GET/HEAD guard in
// ServeHTTP. It is strictly read-only: every exposed tool and resource only
// inspects live in-memory telemetry or queries the worker bridge.
func (s *Server) handleMCP(q *xreq, res *xres) {
	res.h.Set("Cache-Control", "no-store")
	res.h.Set("X-Robots-Tag", "noindex, nofollow")

	// Explicit CORS allowlist for remote MCP clients (never reflect untrusted Origins).
	origin := strings.TrimSpace(q.r.Header.Get("Origin"))
	if origin != "" {
		res.h.Set("Vary", "Origin")
	}
	if allowOrigin, ok := mcpAllowedOrigin(origin); ok {
		res.h.Set("Access-Control-Allow-Origin", allowOrigin)
		res.h.Set("Access-Control-Allow-Methods", "POST, DELETE, OPTIONS")
		res.h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Accept, Mcp-Session-Id, MCP-Protocol-Version")
		res.h.Set("Access-Control-Expose-Headers", "Mcp-Session-Id")
	}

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

	if jsString(reqObj.Get("jsonrpc")) != "2.0" {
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
	id := mcpID(reqObj)
	params, _ := reqObj.Get("params").(*Obj)

	// Notifications (no "id") return 202 Accepted with an empty body per MCP Streamable HTTP.
	if !hasID {
		res.status = http.StatusAccepted
		res.ended = true
		_ = res.flush()
		return
	}

	var resp *Obj
	httpStatus := http.StatusOK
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
				"version", "1.0.0",
			),
			"instructions", "Read-only live telemetry, poller health, schedule drift, and Observatori punctuality server for Arribo! (Mataró Bus Urbà + Catalonia transit feeds).",
		))

	case "ping":
		resp = mcpResultObj(id, O())

	case "tools/list":
		resp = mcpResultObj(id, O("tools", mcpToolDefinitions()))

	case "tools/call":
		var retryAfter int
		resp, httpStatus, retryAfter = s.mcpHandleToolCall(q.r.Context(), q.ip, id, params)
		if retryAfter > 0 {
			res.h.Set("Retry-After", itoa(retryAfter))
		}

	case "resources/list":
		resp = mcpResultObj(id, O("resources", mcpResourceDefinitions()))

	case "resources/read":
		resp = s.mcpHandleResourceRead(id, params)

	default:
		resp = mcpErrObj(id, -32601, "Method not found: "+method)
	}

	res.status = httpStatus
	res.json(resp)
	_ = res.flush()
}

func mcpID(req *Obj) any {
	if req == nil || !req.Has("id") {
		return nil
	}
	v := req.Get("id")
	if isUndef(v) {
		return nil
	}
	return v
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

func mcpToolDefinitions() []any {
	return []any{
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
					"hours", O("type", "integer", "description", "Lookback window in hours (1-168, default 24).", "minimum", 1.0, "maximum", 168.0),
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
					"lineId", O("type", "string", "description", "Optional Mataró line ID filter (e.g. \"1\"..\"8\")."),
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
					"lineCode", O("type", "string", "description", "Optional Mataró line code filter (e.g. \"L1\"..\"L8\")."),
				),
				"additionalProperties", false,
			),
			"annotations", mcpReadOnlyAnnotations(),
		),
	}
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
	if params == nil {
		return mcpErrObj(id, -32602, "Invalid params: missing uri")
	}
	uri, _ := params.Get("uri").(string)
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

func mcpIsAnalyticsTool(name string) bool {
	return name == "get_punctuality_summary" || name == "get_recent_incidents" || name == "get_gps_gaps"
}

// mcpNormalizeLineParam validates an optional Mataró line parameter ("1".."8",
// "L1".."L8", "", or "ALL") with reGapLine. Empty / "ALL" returns ("", true);
// valid lines normalize to "L1".."L8".
func mcpNormalizeLineParam(args *Obj, key string) (string, bool) {
	if args == nil || !args.Has(key) {
		return "", true
	}
	v := args.Get(key)
	if v == nil || isUndef(v) {
		return "", true
	}
	raw, ok := v.(string)
	if !ok {
		return "", false
	}
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if upper == "" || upper == "ALL" {
		return "", true
	}
	if !reGapLine.MatchString(upper) {
		return "", false
	}
	return "L" + strings.TrimPrefix(upper, "L"), true
}

func (s *Server) mcpHandleToolCall(ctx context.Context, clientIP string, id any, params *Obj) (*Obj, int, int) {
	if params == nil {
		return mcpErrObj(id, -32602, "Invalid params: missing tool name"), http.StatusOK, 0
	}
	name, _ := params.Get("name").(string)
	if name == "" {
		return mcpErrObj(id, -32602, "Invalid params: missing tool name"), http.StatusOK, 0
	}
	args, _ := params.Get("arguments").(*Obj)

	if mcpIsAnalyticsTool(name) && s.limiter != nil {
		if retry := s.limiter.allow("GET", "/api/analytics/mcp", clientKey(clientIP)); retry > 0 {
			return mcpErrObj(id, -32029, "Too many analytics requests; retry shortly."), http.StatusTooManyRequests, retry
		}
	}

	switch name {
	case "get_service_health":
		return mcpToolTextResult(id, s.mcpBuildServiceHealth(), false), http.StatusOK, 0
	case "get_mataro_fleet_status":
		return mcpToolTextResult(id, s.mcpBuildMataroFleetStatus(), false), http.StatusOK, 0
	case "get_catalonia_feeds_status":
		return mcpToolTextResult(id, s.mcpBuildCataloniaFeedsStatus(), false), http.StatusOK, 0
	case "get_punctuality_summary":
		hours := mcpClampInt(args, "hours", 24, 1, 168)
		data, err := s.mcpBuildPunctualitySummary(ctx, hours)
		if err != nil {
			return mcpToolTextResult(id, O("error", err.Error()), true), http.StatusOK, 0
		}
		return mcpToolTextResult(id, data, false), http.StatusOK, 0
	case "get_recent_incidents":
		hours := mcpClampInt(args, "hours", 24, 1, 168)
		limit := mcpClampInt(args, "limit", 20, 1, 50)
		lineCode, ok := mcpNormalizeLineParam(args, "lineId")
		if !ok {
			return mcpErrObj(id, -32602, "Invalid params: unknown lineId"), http.StatusOK, 0
		}
		data, err := s.mcpBuildRecentIncidents(ctx, hours, lineCode, limit)
		if err != nil {
			return mcpToolTextResult(id, O("error", err.Error()), true), http.StatusOK, 0
		}
		return mcpToolTextResult(id, data, false), http.StatusOK, 0
	case "get_gps_gaps":
		days := mcpClampInt(args, "days", 7, 1, 30)
		lineCode, ok := mcpNormalizeLineParam(args, "lineCode")
		if !ok {
			return mcpErrObj(id, -32602, "Invalid params: unknown lineCode"), http.StatusOK, 0
		}
		data, err := s.mcpBuildGpsGaps(ctx, days, lineCode)
		if err != nil {
			return mcpToolTextResult(id, O("error", err.Error()), true), http.StatusOK, 0
		}
		return mcpToolTextResult(id, data, false), http.StatusOK, 0
	default:
		return mcpErrObj(id, -32602, "Unknown tool: "+name), http.StatusOK, 0
	}
}

func mcpClampInt(args *Obj, key string, def, minV, maxV int) int {
	if args == nil || !args.Has(key) {
		return def
	}
	n := jsNumber(args.Get(key))
	if !isFinite(n) {
		return def
	}
	v := int(math.Round(n))
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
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
		var d *Obj
		_ = tryJS(func() { d = s.w.tracker.getLineDetails(id, "both", nil) })
		var fs any = Undefined
		if d != nil {
			fs = d.Get("fleetStatus")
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
	now := time.Now()
	tr := trainsResponse(liveTrainFeeds(), now, "", "", nil)
	railOps := tr.Get("operators")

	// Summarize bus pollers from their atomic snapshots (no lock, no DB).
	busFeeds := []any{}
	countSnap := func(id, name string, enabled bool, vehicles []any, extra *Obj) {
		liveCount := 0.0
		estCount := 0.0
		for _, item := range vehicles {
			o, _ := item.(*Obj)
			if o == nil {
				continue
			}
			if truthy(o.Get("isRealTime")) && !truthy(o.Get("isEstimated")) {
				liveCount++
			} else {
				estCount++
			}
		}
		entry := O(
			"id", id,
			"name", name,
			"enabled", enabled,
			"totalVehicles", float64(len(vehicles)),
			"liveGps", liveCount,
			"estimated", estCount,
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
	var movVehicles []any
	var movExtra *Obj
	if movP != nil {
		if snap := movP.snap.Load(); snap != nil && snap.Static != nil {
			movVehicles = movVehiclesWithAMB(snap.Static, snap.Lines, snap.Preds, now)
			movExtra = O("configuredLines", float64(len(snap.Lines)))
		}
	}
	countSnap("moventis_mataro", "Moventis Mataró & Maresme", movP != nil, movVehicles, movExtra)
	countSnap("amb_vehicles", "AMB Bus GPS (app API)", ambVehLive.Load() != nil, ambCatalogVehicles(now, nil), nil)
	countSnap("sagales", "Sagalés Live GPS", sagalesLive.Load() != nil, sagalesAllVehicles(now, nil), nil)
	countSnap("girona", "TMG Girona", gironaFleetLive.Load() != nil, gironaAllVehicles(now, nil), nil)
	countSnap("lleida", "Moventis Autobusos de Lleida", lleidaFleetLive.Load() != nil, lleidaAllVehicles(now, nil), nil)
	countSnap("moventis_nap", "Moventis Sarfa / Costa / TCC / Sarbus", movNapFleetLive.Load() != nil, movNapAllVehicles(now, nil), nil)
	countSnap("reus", "Reus Transport", reusFleetLive.Load() != nil, reusAllVehicles(now, nil), nil)

	return O(
		"timestamp", float64(now.UnixMilli()),
		"gtfsRtAndRail", railOps,
		"busPollers", busFeeds,
	)
}

func (s *Server) mcpBuildPunctualitySummary(ctx context.Context, hours int) (*Obj, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()

	normHours := 24
	if s.reports != nil {
		normHours = s.reports.normalizeHours(hours)
	} else if hours > 96 {
		normHours = 168
	} else if hours > 36 {
		normHours = 48
	}
	h := float64(normHours)
	hKey := numToString(h)
	now := float64(nowMs())

	mataroReport := s.latestReport(h)
	if !reportTruthy(mataroReport) || !truthy(field(mataroReport, "summary")) || objKeysLen(field(mataroReport, "summary")) == 0 {
		reportCacheKey := "mcp:report:" + hKey
		if cached, ok := cacheGetFresh(s.operatorCache, reportCacheKey, now); ok {
			mataroReport = cached
		} else {
			allLines := s.registry.getAllLines()
			r, err := s.singleflightQuery(
				ctx,
				"report:"+hKey,
				"generateReport",
				O("hours", h, "allLinesCatalog", allLines),
				30000,
			)
			if err != nil {
				return nil, err
			}
			if truthy(r) {
				s.storeOperatorCache(reportCacheKey, r, now)
			}
			mataroReport = r
		}
	}

	var opReport any
	var opErr error
	if cached, ok := cacheGetFresh(s.operatorCache, hKey, now); ok {
		opReport = cached
	} else {
		opReport, opErr = s.singleflightQuery(
			ctx,
			"operators:"+hKey,
			"getOperatorReport",
			O("hours", h),
			15000,
		)
		if opErr == nil && truthy(opReport) {
			s.storeOperatorCache(hKey, opReport, now)
		}
	}

	out := O(
		"hours", h,
		"mataro", mataroReport,
	)
	if opErr == nil && truthy(opReport) {
		out.Set("railOperators", opReport)
	}
	return out, nil
}

func (s *Server) mcpBuildRecentIncidents(ctx context.Context, hours int, lineCode string, limit int) (*Obj, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()

	keyLine := lineCode
	lineArg := lineCode
	if keyLine == "" {
		keyLine = "ALL"
		lineArg = "all"
	}
	const minDelay = 5.0
	cacheKey := keyLine + "_" + numToString(float64(hours)) + "_" + numToString(float64(limit)) + "_" + numToString(minDelay)
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.incidentCache, cacheKey, now); ok {
		return O("hours", float64(hours), "lineId", strOrNil(lineCode), "incidents", cached), nil
	}

	args := O("lineCode", lineArg, "hours", float64(hours), "limit", float64(limit), "minDelay", minDelay)
	data, err := s.singleflightQuery(ctx, "incidents:"+cacheKey, "getDelayIncidents", args, 15000)
	if err != nil {
		return nil, err
	}
	if truthy(data) {
		s.storeIncidents(cacheKey, data, now)
	}
	return O("hours", float64(hours), "lineId", strOrNil(lineCode), "incidents", data), nil
}

func (s *Server) mcpBuildGpsGaps(ctx context.Context, days int, lineCode string) (*Obj, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()

	keyLine := lineCode
	if keyLine == "" {
		keyLine = "ALL"
	}
	sfKey := keyLine + "_" + numToString(float64(days)) + "_all_none"
	cacheKey := "mcp:" + sfKey
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
		return O("days", float64(days), "lineCode", strOrNil(lineCode), "gpsGaps", cached), nil
	}

	args := O("days", float64(days), "lineCode", lineCode, "vehicleId", "", "hide", "")
	data, err := s.singleflightQuery(ctx, "gpsgaps:"+sfKey, "getGpsGapHotspots", args, 15000)
	if err != nil {
		return nil, err
	}
	if truthy(data) {
		s.storeGpsGapCache(cacheKey, data, now)
	}
	return O("days", float64(days), "lineCode", strOrNil(lineCode), "gpsGaps", data), nil
}
