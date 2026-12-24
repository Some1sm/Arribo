package main

// Routes: the worst delays and one of them in detail.

import (
	"context"
	"math"
	"strings"
)

type cacheStatus string

const (
	cacheHit   cacheStatus = "HIT"
	cacheStale cacheStatus = "STALE"
	cacheMiss  cacheStatus = "MISS"
)

// cachedDelayIncidents serves delay incidents through the shared 60s fresh
// cache, 10m stale-while-revalidate window, and singleflight group. Caller
// must hold s.w.mu.
func (s *Server) cachedDelayIncidents(ctx context.Context, lineCode string, hours, limit, minDelay float64) (any, cacheStatus, error) {
	if !isFinite(hours) || hours < 1 {
		hours = 168
	} else if hours > 720 {
		hours = 720
	}
	if !isFinite(limit) || limit < 1 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	if !isFinite(minDelay) || minDelay < 1 {
		minDelay = 5
	} else if minDelay > 180 {
		minDelay = 180
	}

	upper := jsUpper(jsTrim(lineCode))
	queryLine := upper
	if upper == "" || upper == "ALL" {
		upper = "ALL"
		queryLine = "all"
	}

	cacheKey := upper + "_" + numToString(hours) + "_" + numToString(limit) + "_" + numToString(minDelay)
	now := float64(nowMs())
	if data, ok := cacheGetFresh(s.incidentCache, cacheKey, now); ok {
		return data, cacheHit, nil
	}
	args := O("lineCode", queryLine, "hours", hours, "limit", limit, "minDelay", minDelay)
	// A result up to incidentStaleMs old is served at once while one
	// background query replaces it: the analysis covers past hours or days,
	// and computing it takes seconds (a 7-day view about 2 s on the VPS),
	// which with a 60 s cache nearly every visit used to wait for.
	if s.incidentCache != nil {
		if v, ok := s.incidentCache.Get(cacheKey); ok {
			if e := v.(*cachedData); now-e.timestamp < incidentStaleMs {
				s.refreshMu.Lock()
				if s.incidentRefresh == nil {
					s.incidentRefresh = map[string]bool{}
				}
				refreshing := s.incidentRefresh[cacheKey]
				s.incidentRefresh[cacheKey] = true
				s.refreshMu.Unlock()
				if !refreshing {
					s.w.spawn(func() {
						defer func() {
							s.refreshMu.Lock()
							delete(s.incidentRefresh, cacheKey)
							s.refreshMu.Unlock()
						}()
						fresh, err := s.historyQuery(context.Background(), "getDelayIncidents", args, 35000)
						if err == nil && truthy(fresh) && isUndef(field(fresh, "error")) {
							s.storeIncidents(cacheKey, fresh, float64(nowMs()))
						}
					})
				}
				return e.data, cacheStale, nil
			}
		}
	}
	data, err := s.singleflightQuery(ctx, "incidents:"+cacheKey, "getDelayIncidents", args, 35000)
	if err != nil {
		return nil, cacheMiss, err
	}
	if truthy(data) && isUndef(field(data, "error")) {
		s.storeIncidents(cacheKey, data, float64(nowMs()))
	}
	return data, cacheMiss, nil
}

func (s *Server) hIncidents(q *xreq, res *xres) error {
	lineParam := or(or(field(q.params, "lineId"), qv(q, "line")), "all")
	hours := clampHours(qv(q, "hours"), 168, 720)
	limit := math.Max(1, math.Min(100, parseIntOr(qv(q, "limit"), 20)))
	minDelay := math.Max(1, math.Min(180, parseIntOr(qv(q, "minDelay"), 5)))
	upper := jsUpper(jsTrim(jsString(lineParam)))
	if upper != "ALL" && !reGapLine.MatchString(upper) {
		res.status = 400
		res.json(O("success", false, "error", "Unknown line"))
		return nil
	}
	data, status, err := s.cachedDelayIncidents(reqContext(q), upper, hours, limit, minDelay)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "lineCode", upper, "hoursAnalyzed", hours,
			"summary", O(), "topIncidents", []any{}, "incidentTrips", []any{}))
		return nil
	}
	res.h.Set("X-Cache", string(status))
	if status == cacheMiss && truthy(field(data, "error")) {
		res.status = 503
		res.h.Set("Cache-Control", "no-store")
		body := spreadAny(O("success", false, "lineCode", upper, "hoursAnalyzed", hours,
			"summary", O(), "topIncidents", []any{}, "incidentTrips", []any{}), data)
		body.Set("success", false)
		res.json(body)
		return nil
	}
	res.h.Set("Cache-Control", "public, max-age=30")
	res.json(spreadAny(O("success", true), data))
	return nil
}

func (s *Server) hInspect(q *xreq, res *xres) error {
	rawLine := jsUpper(jsTrim(jsString(or(qv(q, "line"), "all"))))
	lineParam := "all"
	switch {
	case rawLine == "" || rawLine == "ALL" || rawLine == "TOTES":
		lineParam = "all"
	case reGapLine.MatchString(rawLine):
		lineParam = "L" + strings.TrimPrefix(rawLine, "L")
	default:
		res.status = 400
		res.json(O("success", false, "error", "Unknown line"))
		return nil
	}
	now := float64(nowMs())
	at := jsNumber(or(qv(q, "at"), 0.0))
	if !isFinite(at) || at < 0 {
		at = 0
	} else if at > now {
		at = now
	}
	windowMins := math.Max(5, math.Min(240, parseIntOr(qv(q, "windowMins"), 60)))
	minDelay := math.Max(1, math.Min(180, parseIntOr(qv(q, "minDelay"), 5)))
	stopName := jsString(or(qv(q, "stop"), ""))
	if len(stopName) > 128 {
		stopName = stopName[:128]
	}
	vehID := jsString(or(qv(q, "vehicle"), ""))
	if len(vehID) > 64 {
		vehID = vehID[:64]
	}
	cacheKey := lineParam + "|" + stopName + "|" + vehID + "|" + numToString(at) + "|" + numToString(windowMins) + "|" + numToString(minDelay)
	if cached, ok := cacheGetFreshTTL(s.inspectCache, cacheKey, now, inspectCacheTTLMs); ok {
		res.h.Set("X-Cache", "HIT")
		res.json(cached)
		return nil
	}
	data, err := s.singleflightQuery(reqContext(q), "inspect:"+cacheKey, "inspectDelayIncident", O(
		"lineCode", lineParam,
		"stopName", stopName,
		"vehicleId", vehID,
		"at", at,
		"windowMins", windowMins,
		"minDelay", minDelay,
	), 35000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "found", false, "episode", nil, "dataQuality", O()))
		return nil
	}
	errStr := jsString(or(field(data, "error"), ""))
	if errStr == "database unavailable" || errStr == "incident inspection failed" {
		res.status = 503
		res.h.Set("X-Cache", "MISS")
		res.h.Set("Cache-Control", "no-store")
		res.json(O("success", false, "found", false,
			"error", errStr,
			"episode", nil,
			"dataQuality", or(field(data, "dataQuality"), O())))
		return nil
	}
	var body *Obj
	if truthy(data) && truthy(field(data, "found")) {
		body = spreadAny(O("success", true), data)
	} else {
		body = O("success", true, "found", false,
			"error", or(field(data, "error"), "no data in window"),
			"episode", nil,
			"dataQuality", or(field(data, "dataQuality"), O()))
	}
	if truthy(data) {
		s.storeInspectCache(cacheKey, body, now)
	}
	res.h.Set("X-Cache", "MISS")
	res.json(body)
	return nil
}
