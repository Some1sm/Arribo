package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
)

var reGapLine = regexp.MustCompile(`^L?[1-8]$`)
var reGapCatalogLine = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._/-]{0,15}$`)
var reGapVehicle = regexp.MustCompile(`^\d{3,6}$`)
var reGapCatalogVehicle = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

func (s *Server) hGpsGaps(q *xreq, res *xres) error {
	days := clampHours(qv(q, "days"), 7, 30)
	// ?agency=<operator> reads that operator's GPS/signal losses (Mataró Bus,
	// Moventis, AMB Bus, Sagalés, Rodalies, FGC); without it, Mataró's buses.
	agency := ""
	if a := jsTrim(jsString(or(qv(q, "agency"), ""))); a != "" && a != mataroAgency.ID {
		if isBusGapStoreAgency(a) {
			agency = a
		} else {
			for _, op := range reportOperators {
				if op.ID == a {
					agency = a
				}
			}
		}
		if agency == "" {
			res.status = 400
			res.json(O("success", false, "error", "Unknown operator"))
			return nil
		}
	}
	signalMode := "gps"
	if strings.EqualFold(jsTrim(jsString(or(qv(q, "mode"), "gps"))), "stop") && agency == movAgencyID {
		signalMode = "stop"
	}
	rawLine := jsUpper(jsTrim(jsString(or(qv(q, "line"), "all"))))
	lineCode := ""
	if agency == "" && reGapLine.MatchString(rawLine) {
		lineCode = "L" + strings.TrimPrefix(rawLine, "L")
	} else if agency != "" && rawLine != "ALL" && reGapCatalogLine.MatchString(rawLine) {
		lineCode = rawLine
	}
	rawVehicle := jsTrim(jsString(or(qv(q, "vehicle"), "")))
	vehicleID := ""
	if agency == "" && reGapVehicle.MatchString(rawVehicle) {
		vehicleID = rawVehicle
	} else if agency != "" && reGapCatalogVehicle.MatchString(rawVehicle) {
		vehicleID = rawVehicle
	}
	hideRaw := jsString(or(qv(q, "hide"), ""))
	hide := ""
	if hideRaw == "suspect" || hideRaw == "watch" {
		hide = hideRaw
	}
	now := float64(nowMs())
	// Server-side real-time bus feeds (Moventis GPS + per-stop, AMB GPS, Sagalés GPS).
	if isBusGapStoreAgency(agency) {
		cacheKey := fmt.Sprintf("busgap:%s:%s:%s:%s:%v", agency, signalMode, lineCode, vehicleID, days)
		if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
			res.h.Set("X-Cache", "HIT")
			res.json(cached)
			return nil
		}
		var data *Obj
		s.w.await(func() {
			data = busGapsLive.Load().hotspots(agency, signalMode, lineCode, vehicleID, days, now)
		})
		if len(data.Arr("lines")) == 0 {
			data.Set("lines", gapLinesForAgency(agency))
		}
		data.Set("availableAgencies", gapAgenciesMeta())
		body := spreadAny(O("success", true), data)
		s.storeGpsGapCache(cacheKey, body, now)
		res.h.Set("X-Cache", "MISS")
		res.json(body)
		return nil
	}
	data, status, err := s.cachedGpsGapHotspots(reqContext(q), agency, days, lineCode, vehicleID, hide)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "cells", []any{}, "gaps", []any{}, "totals", O()))
		return nil
	}
	body := spreadAny(O("success", true), data)
	body.Set("agency", or(strOrNil(agency), mataroAgency.ID))
	body.Set("signalMode", "gps")
	body.Set("lines", gapLinesForAgency(agency))
	body.Set("availableAgencies", gapAgenciesMeta())
	res.h.Set("X-Cache", string(status))
	res.json(body)
	return nil
}

// cachedGpsGapHotspots serves raw getGpsGapHotspots payloads through the shared
// 60s cache and singleflight group. Caller must hold s.w.mu.
func (s *Server) cachedGpsGapHotspots(ctx context.Context, agency string, days float64, lineCode, vehicleID, hide string) (any, cacheStatus, error) {
	if !isFinite(days) || days < 1 {
		days = 7
	} else if days > 30 {
		days = 30
	}
	agency = jsTrim(agency)
	if agency == mataroAgency.ID {
		agency = ""
	}
	rawLine := jsUpper(jsTrim(lineCode))
	normLine := ""
	if rawLine != "" && rawLine != "ALL" {
		if agency == "" && reGapLine.MatchString(rawLine) {
			normLine = "L" + strings.TrimPrefix(rawLine, "L")
		} else {
			normLine = rawLine
		}
	}
	vehicleID = jsTrim(vehicleID)
	if hide != "suspect" && hide != "watch" {
		hide = ""
	}

	keyLine, keyVeh, keyHide := normLine, vehicleID, hide
	if keyLine == "" {
		keyLine = "ALL"
	}
	if keyVeh == "" {
		keyVeh = "all"
	}
	if keyHide == "" {
		keyHide = "none"
	}
	cacheKey := keyLine + "_" + numToString(days) + "_" + keyVeh + "_" + keyHide
	if agency != "" {
		cacheKey = agency + ":" + cacheKey
	}
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
		return cached, cacheHit, nil
	}
	args := O("days", days, "lineCode", normLine, "vehicleId", vehicleID, "hide", hide)
	if agency != "" {
		args.Set("agency", agency)
	}
	data, err := s.singleflightQuery(ctx, "gpsgaps:"+cacheKey, "getGpsGapHotspots", args, 15000)
	if err != nil {
		return nil, cacheMiss, err
	}
	if truthy(data) && isUndef(field(data, "error")) {
		s.storeGpsGapCache(cacheKey, data, float64(nowMs()))
	}
	return data, cacheMiss, nil
}

// gapIDs is the ?ids= list: unique positive integers, at most 12.
func gapIDs(v any) []any {
	out := []any{}
	seen := map[float64]bool{}
	for _, part := range strings.Split(jsString(or(v, "")), ",") {
		n := stringToNumber(jsTrim(part))
		if !isFinite(n) || math.Trunc(n) != n || !(n > 0) || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

func gapIDsKey(ids []any) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = numToString(jsNumber(id))
	}
	return strings.Join(parts, ",")
}

func (s *Server) hGpsGapPaths(q *xreq, res *xres) error {
	ids := gapIDs(qv(q, "ids"))
	if len(ids) == 0 {
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(O("success", true, "paths", []any{}))
		return nil
	}
	cacheKey := "paths:" + gapIDsKey(ids)
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
		res.h.Set("X-Cache", "HIT")
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(cached)
		return nil
	}
	paths, err := s.singleflightQuery(reqContext(q), "gpsgappaths:"+cacheKey, "getGpsGapPaths", O("ids", ids), 15000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "paths", []any{}))
		return nil
	}
	if _, ok := paths.([]any); !ok {
		paths = []any{}
	}
	body := O("success", true, "paths", paths)
	s.storeGpsGapCache(cacheKey, body, now)
	res.h.Set("X-Cache", "MISS")
	res.h.Set("Cache-Control", "public, max-age=60")
	res.json(body)
	return nil
}

func (s *Server) hGpsGapPasses(q *xreq, res *xres) error {
	ids := gapIDs(qv(q, "ids"))
	days := clampHours(qv(q, "days"), 7, 30)
	if len(ids) == 0 {
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(O("success", true, "stops", []any{}, "buses", []any{}, "totals", nil))
		return nil
	}
	cacheKey := "passes:" + gapIDsKey(ids) + ":" + numToString(days)
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
		res.h.Set("X-Cache", "HIT")
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(cached)
		return nil
	}
	data, err := s.singleflightQuery(reqContext(q), "gpsgappasses:"+cacheKey, "getGpsGapPasses", O("ids", ids, "days", days), 15000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "buses", []any{}))
		return nil
	}
	if errMsg := field(data, "error"); truthy(errMsg) {
		s.sendInternalError(q, res, errors.New(jsString(errMsg)), O("success", false, "buses", []any{}))
		return nil
	}
	body := spreadAny(O("success", true), data)
	s.storeGpsGapCache(cacheKey, body, now)
	res.h.Set("X-Cache", "MISS")
	res.h.Set("Cache-Control", "public, max-age=60")
	res.json(body)
	return nil
}

func (s *Server) hDiagUpstream(q *xreq, res *xres) error {
	res.h.Set("Cache-Control", "no-store")
	now := float64(nowMs())
	status := s.bridge.getStatus()
	metrics := status.Get("metrics")
	circuit := or(field(metrics, "upstream"), nil)
	canary := or(field(metrics, "upstreamCanary"), nil)
	snapshotAt := or(field(circuit, "timestamp"), nil)
	var snapshotAge any = nil
	if f, ok := snapshotAt.(float64); ok && isFinite(f) {
		snapshotAge = math.Max(0, now-f)
	}
	var canaryAge any = nil
	if truthy(field(canary, "checkedAt")) {
		canaryAge = math.Max(0, now-jsNumber(field(canary, "checkedAt")))
	}
	var canaryOut any = nil
	if truthy(canary) {
		canaryOut = O("ok", truthy(field(canary, "ok")), "error", or(field(canary, "error"), nil),
			"checkedAt", or(field(canary, "checkedAt"), nil), "ageMs", canaryAge)
	}
	var upstream *Obj
	if truthy(circuit) {
		vds := field(circuit, "vehicleDeliveryStatus")
		if isUndef(vds) {
			vds = nil
		}
		upstream = O(
			"circuitOpen", truthy(field(circuit, "circuitOpen")),
			"circuitOpenUntil", or(field(circuit, "circuitOpenUntil"), nil),
			"consecutiveFailures", coalesce(field(circuit, "consecutiveFailures"), nil),
			"cooldownMs", coalesce(field(circuit, "cooldownMs"), nil),
			"lastError", or(field(circuit, "lastError"), nil),
			"vehicleDeliveryStatus", vds,
			"lastSuccess", O("vehicles", or(field(circuit, "lastVehicleSuccessAt"), nil), "arrivals", or(field(circuit, "lastArrivalsSuccessAt"), nil)),
			"lastFailureAt", or(field(circuit, "lastFailureAt"), nil),
			"snapshotAgeMs", snapshotAge,
			"canary", canaryOut,
		)
	} else {
		upstream = O("available", false, "snapshotAgeMs", snapshotAge, "canary", canaryOut)
	}
	res.json(O(
		"success", true,
		"timestamp", now,
		"worker", O(
			"running", status.Get("isRunning"),
			"healthy", status.Get("isHealthy"),
			"lastHeartbeatAgeMs", heartbeatAge(now, status.Get("lastHeartbeat")),
		),
		"upstream", upstream,
	))
	return nil
}

func (s *Server) hDiagTest(q *xreq, res *xres) error {
	lineID := or(qv(q, "lineId"), "1")
	start := nowMs()
	var result *Obj
	err := tryJS(func() { result = s.w.tracker.getLineDetails(lineID, "0", nil) })
	if err != nil {
		consoleError(toJSON(O("event", "diagnostics_test_failed", "requestId", q.requestID, "errorType", errName(err))))
		res.json(O("success", false, "lineId", lineID, "provider", "Mataró Bus Urbà", "host", "sirimataro.avanzagrupo.com",
			"status", "offline", "statusCode", 502.0, "error", "Upstream check failed"))
		return nil
	}
	latency := float64(nowMs() - start)
	active := 0.0
	if arr, ok := field(result, "activeBuses").([]any); ok {
		active = float64(len(arr))
	}
	status := "online"
	if latency > 3000 {
		status = "slow"
	}
	t := madridTime(nowMs())
	res.json(O(
		"success", true,
		"lineId", lineID,
		"provider", "Mataró Bus Urbà (Avanza SIRI Gateway)",
		"host", "sirimataro.avanzagrupo.com",
		"auth", "SIRI-Lite Protocol",
		"type", "SOAP / XML VehicleMonitoring",
		"latencyMs", latency,
		"status", status,
		"statusCode", 200.0,
		"activeVehicles", active,
		"message", "Connexió correcta amb sirimataro.avanzagrupo.com ("+numToString(latency)+"ms). "+numToString(active)+" vehicles actius.",
		"testedAt", fmt.Sprintf("%d:%02d:%02d", t.Hour(), t.Minute(), t.Second()),
	))
	return nil
}

// cachedOperatorReport serves per-operator punctuality reports through the
// shared 60s cache and singleflight group. Caller must hold s.w.mu.
func (s *Server) cachedOperatorReport(ctx context.Context, hours, trendDays float64) (any, cacheStatus, error) {
	if !isFinite(hours) || hours < 1 {
		hours = 24
	} else if hours > 168 {
		hours = 168
	}
	switch trendDays {
	case 7, 30, 90, 365:
	default:
		trendDays = 0
	}
	key := numToString(hours)
	if trendDays > 0 {
		key += ":t" + numToString(trendDays)
	}
	now := float64(nowMs())
	if data, ok := cacheGetFresh(s.operatorCache, key, now); ok {
		return data, cacheHit, nil
	}
	args := O("hours", hours)
	if trendDays > 0 {
		args.Set("trendDays", trendDays)
	}
	data, err := s.singleflightQuery(ctx, "operators:"+key, "getOperatorReport", args, 15000)
	if err != nil {
		return nil, cacheMiss, err
	}
	if truthy(data) && isUndef(field(data, "error")) {
		s.storeOperatorCache(key, data, float64(nowMs()))
	}
	return data, cacheMiss, nil
}

// hOperators serves per-operator punctuality for the GTFS-RT operators
// (Rodalies, FGC): /api/analytics/operators?hours=24|168. Cached 60 s.
func (s *Server) hOperators(q *xreq, res *xres) error {
	hours := clampHours(qv(q, "hours"), 24, 168)
	trendDays := 0.0
	if rawTD := qv(q, "trendDays"); !isUndef(rawTD) {
		switch v := parseIntOr(rawTD, 0); v {
		case 7, 30, 90, 365:
			trendDays = v
		}
	}
	res.h.Set("Cache-Control", "public, max-age=15")
	data, status, err := s.cachedOperatorReport(reqContext(q), hours, trendDays)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "operators", []any{}))
		return nil
	}
	res.h.Set("X-Cache", string(status))
	res.json(spreadAny(O("success", true), data))
	return nil
}
