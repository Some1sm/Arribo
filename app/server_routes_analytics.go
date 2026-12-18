package main

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strings"
)

func clampHours(v any, def, max float64) float64 {
	return math.Max(1, math.Min(max, parseIntOr(v, def)))
}

// latestReport is reportCacheService.getLatestReport: nil when missing.
func (s *Server) latestReport(hours float64) any {
	if e := s.reports.getLatestReport(hours); e != nil {
		return e
	}
	return nil
}

func reportTruthy(r any) bool { return r != nil && truthy(r) }

func (s *Server) hJournalism(q *xreq, res *xres) error {
	hours := clampHours(qv(q, "hours"), 24, 168)
	allLines := s.registry.getAllLines()
	err := tryJS(func() {
		report := s.latestReport(hours)
		if !reportTruthy(report) || !truthy(field(report, "summary")) || objKeysLen(field(report, "summary")) == 0 {
			if r, err := s.singleflightQuery(reqContext(q), "report:"+numToString(hours), "generateReport", O("hours", hours, "allLinesCatalog", allLines), 30000); err == nil {
				report = r
			}
		}
		if !reportTruthy(report) {
			res.status = 503
			res.json(O("success", false, "error", "Report is warming up, retry shortly."))
			return
		}
		if errMsg := field(report, "error"); truthy(errMsg) {
			s.sendInternalError(q, res, errors.New(jsString(errMsg)), nil)
			return
		}
		out := spreadAny(O("success", true), report)
		out.Set("report", report)
		res.h.Set("Cache-Control", "public, max-age=30")
		res.json(out)
	})
	if err != nil {
		s.sendInternalError(q, res, err, nil)
	}
	return nil
}

var reMonth = regexp.MustCompile(`^\d{4}-\d{2}$`)

// The monthly report reads a whole month of stop visits (about 2.4 s on
// the VPS) and changes slowly, so it is cached per month: a result under
// monthlyFreshMs old is served as is (X-Cache: HIT); one under
// monthlyStaleMs is served at once (X-Cache: STALE) while one background
// query replaces it. A failed or empty report, or one that carries an
// error, is never cached.
const (
	monthlyFreshMs = 5 * 60 * 1000
	monthlyStaleMs = 30 * 60 * 1000
)

func isValidYearMonth(m string) bool {
	if !reMonth.MatchString(m) {
		return false
	}
	yr := (int(m[0]-'0')*1000 + int(m[1]-'0')*100 + int(m[2]-'0')*10 + int(m[3]-'0'))
	mo := int(m[5]-'0')*10 + int(m[6]-'0')
	return yr >= 2020 && yr <= 2100 && mo >= 1 && mo <= 12
}

func (s *Server) hMonthly(q *xreq, res *xres) error {
	var month any = nil
	if m, ok := qv(q, "month").(string); ok && isValidYearMonth(m) {
		month = m
	}
	key := getMadridMonthRange(month).MonthStr
	now := float64(nowMs())
	args := func() *Obj { return O("month", month, "allLinesCatalog", s.registry.getAllLines()) }
	if v, ok := s.monthlyCache.Get(key); ok {
		e := v.(*cachedData)
		switch age := now - e.timestamp; {
		case age < monthlyFreshMs:
			res.h.Set("X-Cache", "HIT")
			res.h.Set("Cache-Control", "public, max-age=60")
			res.json(spreadAny(O("success", true), e.data))
			return nil
		case age < monthlyStaleMs:
			s.refreshMu.Lock()
			refreshing := s.monthlyRefresh[key]
			s.monthlyRefresh[key] = true
			s.refreshMu.Unlock()
			if !refreshing {
				a := args()
				s.w.spawn(func() {
					defer func() {
						s.refreshMu.Lock()
						delete(s.monthlyRefresh, key)
						s.refreshMu.Unlock()
					}()
					fresh, err := s.historyQuery(context.Background(), "getMonthlyReport", a, 30000)
					if err == nil && reportTruthy(fresh) && isUndef(field(fresh, "error")) {
						s.storeMonthly(key, fresh, float64(nowMs()))
					}
				})
			}
			res.h.Set("X-Cache", "STALE")
			res.h.Set("Cache-Control", "public, max-age=60")
			res.json(spreadAny(O("success", true), e.data))
			return nil
		}
	}
	report, err := s.singleflightQuery(reqContext(q), "monthly:"+key, "getMonthlyReport", args(), 30000)
	if err != nil {
		s.sendInternalError(q, res, err, nil)
		return nil
	}
	if !reportTruthy(report) {
		res.status = 503
		res.json(O("success", false, "error", "Monthly report service unavailable."))
		return nil
	}
	if isUndef(field(report, "error")) {
		s.storeMonthly(key, report, now)
		res.h.Set("Cache-Control", "public, max-age=60")
	}
	res.h.Set("X-Cache", "MISS")
	res.json(spreadAny(O("success", true), report))
	return nil
}

func (s *Server) storeMonthly(key string, data any, at float64) {
	s.monthlyCache.Set(key, &cachedData{data: data, timestamp: at})
	if s.monthlyCache.Len() > 24 {
		s.monthlyCache.DeleteOldest()
	}
}

func (s *Server) singleflightCsv(ctx context.Context, which string, hours, page float64, raw bool) (any, error) {
	key := csvFlightKey{which: which, hours: hours, page: page, raw: raw}
	return singleflightDo(s, ctx, &s.csvFlights, key, func(_ context.Context) (any, error) {
		if which == "exportCsv" {
			return s.w.fr.exportCsv(hours, page, raw)
		}
		return s.w.fr.exportVisitsCsv(hours, page, raw)
	})
}

func (s *Server) hCsv(q *xreq, res *xres, which, prefix string) error {
	hours := clampHours(qv(q, "hours"), 48, 720)
	page := math.Max(1, math.Min(1000, parseIntOr(qv(q, "page"), 1)))
	raw := strictEq(qv(q, "raw"), "1")
	result, err := s.singleflightCsv(reqContext(q), which, hours, page, raw)
	if err != nil {
		s.sendInternalError(q, res, err, nil)
		return nil
	}
	if errMsg := field(result, "error"); truthy(errMsg) {
		s.sendInternalError(q, res, errors.New(jsString(errMsg)), nil)
		return nil
	}
	var csv any
	if str, ok := result.(string); ok {
		csv = str
	} else {
		csv = or(field(result, "csv"), "")
	}
	total := coalesce(field(result, "total"), 0.0)
	totalPages := coalesce(field(result, "totalPages"), 1.0)
	res.h.Set("Content-Type", "text/csv; charset=utf-8")
	res.h.Set("Content-Disposition", `attachment; filename="`+prefix+numToString(hours)+"h_p"+numToString(page)+`.csv"`)
	res.h.Set("X-Total-Rows", jsString(total))
	res.h.Set("X-Page", numToString(page))
	res.h.Set("X-Pages", jsString(totalPages))
	if str, ok := csv.(string); ok {
		res.send([]byte(str))
	} else {
		res.h.Set("Content-Type", "application/json; charset=utf-8")
		res.json(csv)
	}
	return nil
}

func (s *Server) hRanking(q *xreq, res *xres) error {
	allLines := s.registry.getAllLines()
	err := tryJS(func() {
		report := s.latestReport(24)
		if !reportTruthy(report) {
			if r, err := s.singleflightQuery(reqContext(q), "report:24", "generateReport", O("hours", 24.0, "allLinesCatalog", allLines), 30000); err == nil {
				report = r
			}
		}
		if errMsg := field(report, "error"); truthy(errMsg) {
			s.sendInternalError(q, res, errors.New(jsString(errMsg)), O("ranking", []any{}, "rankingMostDelayed", []any{}, "agencyStats", []any{}, "timeframeHours", 24.0))
			return
		}
		var ranking, agency any = []any{}, []any{}
		if reportTruthy(report) {
			ranking = or(field(report, "rankingMostDelayed"), []any{})
			agency = or(field(report, "agencyStats"), []any{})
		}
		res.h.Set("Cache-Control", "public, max-age=30")
		res.json(O("success", true, "timeframe", "24h", "timeframeHours", 24.0,
			"ranking", ranking, "rankingMostDelayed", ranking, "agencyStats", agency))
	})
	if err != nil {
		s.sendInternalError(q, res, err, O("ranking", []any{}, "rankingMostDelayed", []any{}, "agencyStats", []any{}, "timeframeHours", 24.0))
	}
	return nil
}

func (s *Server) hTermometre(q *xreq, res *xres) error {
	hours := clampHours(qv(q, "hours"), 24, 168)
	allLines := s.registry.getAllLines()
	err := tryJS(func() {
		report := s.latestReport(hours)
		if !reportTruthy(report) {
			if r, err := s.singleflightQuery(reqContext(q), "report:"+numToString(hours), "generateReport", O("hours", hours, "allLinesCatalog", allLines), 30000); err == nil {
				report = r
			}
		}
		var summary any = Undefined
		if reportTruthy(report) {
			summary = field(report, "summary")
		}
		var termometre any = Undefined
		if reportTruthy(report) {
			termometre = field(report, "termometre")
		}
		var term any = termometre
		if !truthy(termometre) {
			// No report (or one without a termòmetre): say so. This used to
			// answer with a made-up scorecard (grade A, 92 %, "Pl. de les
			// Tereses" as the bottleneck) that the API, the share text and the
			// exports passed on as measurements. Same keys as a real
			// termòmetre (historydb_report.go), with nulls and noData.
			term = O(
				"title", "El Termòmetre del Bus ("+numToString(hours)+"h)",
				"timeframeHours", hours,
				"noData", true,
				"noDataReason", "Encara no hi ha cap informe de puntualitat per a aquest període.",
				"grade", nil,
				"punctualityPct", nil,
				"earlyPct", nil,
				"latePct", nil,
				"networkAvgDelay", nil,
				"championLine", nil,
				"worstBottleneck", nil,
				"peakHour", nil,
				"peakHourDelay", nil,
				"totalTripsAnalyzed", 0.0,
				"totalStopVisits", 0.0,
			)
		}
		res.json(O("success", true, "termometre", term, "summary", or(summary, O())))
	})
	if err != nil {
		s.sendInternalError(q, res, err, nil)
	}
	return nil
}

func cacheGetFreshTTL(c *JSMap, key string, now, ttlMs float64) (any, bool) {
	if c == nil {
		return nil, false
	}
	if v, ok := c.Get(key); ok {
		e := v.(*cachedData)
		if now-e.timestamp < ttlMs {
			return e.data, true
		}
	}
	return nil, false
}

func cacheGetFresh(c *JSMap, key string, now float64) (any, bool) {
	return cacheGetFreshTTL(c, key, now, 60000)
}

const (
	gpsGapCacheMaxEntries  = 32
	inspectCacheTTLMs      = 30 * 1000
	inspectCacheMaxEntries = 64
)

func (s *Server) storeGpsGapCache(key string, data any, at float64) {
	if s.gpsGapCache == nil {
		s.gpsGapCache = newJSMap()
	}
	s.gpsGapCache.Set(key, &cachedData{data: data, timestamp: at})
	if s.gpsGapCache.Len() > gpsGapCacheMaxEntries {
		s.gpsGapCache.DeleteOldest()
	}
}

func (s *Server) storeInspectCache(key string, data any, at float64) {
	if s.inspectCache == nil {
		s.inspectCache = newJSMap()
	}
	s.inspectCache.Set(key, &cachedData{data: data, timestamp: at})
	if s.inspectCache.Len() > inspectCacheMaxEntries {
		s.inspectCache.DeleteOldest()
	}
}

type cacheStatus string

const (
	cacheHit   cacheStatus = "HIT"
	cacheStale cacheStatus = "STALE"
	cacheMiss  cacheStatus = "MISS"
)

// incidentStaleMs: how old a cached incidents result may be and still be
// served (marked X-Cache: STALE) while a background query refreshes it.
const incidentStaleMs = 10 * 60 * 1000

func (s *Server) storeIncidents(key string, data any, at float64) {
	if s.incidentCache == nil {
		s.incidentCache = newJSMap()
	}
	s.incidentCache.Set(key, &cachedData{data: data, timestamp: at})
	if s.incidentCache.Len() > 40 {
		s.incidentCache.DeleteOldest()
	}
}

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
	if status != cacheMiss || isUndef(field(data, "error")) {
		res.h.Set("Cache-Control", "public, max-age=30")
	}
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
	var body *Obj
	if truthy(data) && truthy(field(data, "found")) {
		body = spreadAny(O("success", true), data)
	} else {
		body = O("success", true, "found", false,
			"error", or(field(data, "error"), "no data in window"),
			"episode", nil,
			"dataQuality", or(field(data, "dataQuality"), O()))
	}
	errStr := jsString(or(field(data, "error"), ""))
	if truthy(data) && errStr != "database unavailable" && errStr != "incident inspection failed" {
		s.storeInspectCache(cacheKey, body, now)
	}
	res.h.Set("X-Cache", "MISS")
	res.json(body)
	return nil
}
