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
	"errors"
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

// mcpToolTimeout bounds the total execution time of a single /mcp tools/call.
var mcpToolTimeout = 30 * time.Second

func mcpToolLimitBucket(name string) limitBucket {
	switch name {
	case "get_punctuality_summary", "get_recent_incidents":
		return limitBucketAnalytics
	case "get_gps_gaps":
		return limitBucketMap
	default:
		return limitBucketStandard
	}
}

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

	client := clientKey(q.ip)
	if retry := s.limiter.allowBucket(limitBucketStandard, client, true); retry > 0 {
		res.h.Set("Retry-After", itoa(retry))
		res.status = http.StatusTooManyRequests
		res.json(mcpErrObj(nil, -32029, "Too many requests; retry shortly."))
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
		if params != nil {
			if toolName, _ := params.Get("name").(string); toolName != "" {
				if bucket := mcpToolLimitBucket(toolName); bucket != limitBucketStandard {
					if retry := s.limiter.allowBucket(bucket, client, false); retry > 0 {
						res.h.Set("Retry-After", itoa(retry))
						res.status = http.StatusTooManyRequests
						res.json(mcpErrObj(id, -32029, "Too many requests; retry shortly."))
						_ = res.flush()
						return
					}
				}
			}
		}
		toolCtx, cancel := context.WithTimeout(q.r.Context(), mcpToolTimeout)
		resp = s.mcpHandleToolCall(toolCtx, id, params)
		cancel()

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

func (s *Server) mcpHandleToolCall(ctx context.Context, id any, params *Obj) *Obj {
	if params == nil {
		return mcpErrObj(id, -32602, "Invalid params: missing tool name")
	}
	name, _ := params.Get("name").(string)
	if name == "" {
		return mcpErrObj(id, -32602, "Invalid params: missing tool name")
	}
	args, _ := params.Get("arguments").(*Obj)

	switch name {
	case "get_service_health":
		return mcpToolTextResult(id, s.mcpBuildServiceHealth(), false)
	case "get_mataro_fleet_status":
		return mcpToolTextResult(id, s.mcpBuildMataroFleetStatus(), false)
	case "get_catalonia_feeds_status":
		return mcpToolTextResult(id, s.mcpBuildCataloniaFeedsStatus(), false)
	case "get_punctuality_summary":
		hours := mcpClampInt(args, "hours", 24, 1, 168)
		data, err := s.mcpBuildPunctualitySummary(ctx, hours)
		if err != nil {
			return mcpToolTextResult(id, O("error", err.Error()), true)
		}
		return mcpToolTextResult(id, data, false)
	case "get_recent_incidents":
		hours := mcpClampInt(args, "hours", 24, 1, 168)
		limit := mcpClampInt(args, "limit", 20, 1, 50)
		lineID := ""
		if args != nil && args.Has("lineId") {
			v := args.Get("lineId")
			if v != nil && !isUndef(v) {
				raw, ok := v.(string)
				if !ok {
					return mcpErrObj(id, -32602, "Invalid params: lineId must be a Mataró line ID (\"1\"..\"8\" or \"L1\"..\"L8\")")
				}
				lineID = strings.TrimSpace(raw)
			}
		}
		data, err := s.mcpBuildRecentIncidents(ctx, hours, lineID, limit)
		if errors.Is(err, errInvalidLineFilter) {
			return mcpErrObj(id, -32602, "Invalid params: unknown lineId")
		}
		if err != nil {
			return mcpToolTextResult(id, O("error", err.Error()), true)
		}
		return mcpToolTextResult(id, data, false)
	case "get_gps_gaps":
		days := mcpClampInt(args, "days", 7, 1, 30)
		lineCode := ""
		if args != nil && args.Has("lineCode") {
			v := args.Get("lineCode")
			if v != nil && !isUndef(v) {
				raw, ok := v.(string)
				if !ok {
					return mcpErrObj(id, -32602, "Invalid params: lineCode must be a Mataró line code (\"L1\"..\"L8\" or \"1\"..\"8\")")
				}
				lineCode = strings.TrimSpace(raw)
			}
		}
		data, err := s.mcpBuildGpsGaps(ctx, days, lineCode)
		if errors.Is(err, errInvalidLineFilter) {
			return mcpErrObj(id, -32602, "Invalid params: unknown lineCode")
		}
		if err != nil {
			return mcpToolTextResult(id, O("error", err.Error()), true)
		}
		return mcpToolTextResult(id, data, false)
	default:
		return mcpErrObj(id, -32602, "Unknown tool: "+name)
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
	snap := s.probeSnap.Load()
	if snap == nil {
		snap = &probeSnapshot{}
	}

	nowI := nowMs()
	now := float64(nowI)
	reports, _ := snap.reportFreshness(now)
	wedged := snap.isWedged(now)
	worker := O(
		"isHealthy", snap.workerHealthy,
		"isRunning", snap.workerRunning,
		"isWedged", wedged,
		"metrics", snap.workerMetrics,
	)
	ready := serviceStatus(worker, reports, snap.catalogReady, snap.shuttingDown, snap.hasBeenReady, now)
	v := getScheduleValidity()

	return O(
		"timestamp", now,
		"uptimeSec", math.Round(time.Since(processStart).Seconds()),
		"readiness", ready,
		"worker", O(
			"healthy", snap.workerHealthy,
			"running", snap.workerRunning,
			"isWedged", wedged,
			"heartbeatAgeMs", heartbeatAge(now, snap.workerLastHeartbeat),
			"restarts", snap.workerRestarts,
		),
		"schedule", O(
			"season", v.Get("season"),
			"seasonSource", v.Get("seasonSource"),
			"seasonKnown", v.Get("seasonKnown"),
			"validUntil", v.Get("validUntil"),
			"expired", v.Get("expired"),
			"drift", or(field(snap.workerMetrics, "scheduleDrift"), nil),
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

	h := float64(hours)
	mataroReport := s.latestReport(h)
	if !reportTruthy(mataroReport) || !truthy(field(mataroReport, "summary")) || objKeysLen(field(mataroReport, "summary")) == 0 {
		allLines := s.registry.getAllLines()
		r, err := s.singleflightQuery(
			ctx,
			"report:"+numToString(h),
			"generateReport",
			O("hours", h, "allLinesCatalog", allLines),
			remainingTimeoutMs(ctx, 30000),
		)
		if err != nil {
			return nil, err
		}
		mataroReport = r
	}

	opReport, opErr := s.singleflightQuery(
		ctx,
		"operators:"+numToString(h),
		"getOperatorReport",
		O("hours", h),
		remainingTimeoutMs(ctx, 15000),
	)
	if opErr != nil && ctx.Err() != nil {
		return nil, opErr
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

func (s *Server) mcpBuildRecentIncidents(ctx context.Context, hours int, lineID string, limit int) (*Obj, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()

	data, _, _, err := s.queryIncidents(ctx, lineID, float64(hours), float64(limit), 5)
	if err != nil {
		return nil, err
	}
	return O("hours", float64(hours), "lineId", strOrNil(lineID), "incidents", data), nil
}

func (s *Server) mcpBuildGpsGaps(ctx context.Context, days int, lineCode string) (*Obj, error) {
	normLine, err := normalizeMataroGapLine(lineCode)
	if err != nil {
		return nil, err
	}

	s.w.mu.Lock()
	defer s.w.mu.Unlock()

	data, _, err := s.queryGpsGaps(ctx, "", float64(days), normLine, "", "")
	if err != nil {
		return nil, err
	}
	return O("days", float64(days), "lineCode", strOrNil(normLine), "gpsGaps", data), nil
}
