package main

// Routes: the punctuality reports of Dades and their CSV files.

import (
	"context"
	"errors"
	"math"
	"regexp"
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

func reportHasSummary(r any) bool {
	if e, ok := r.(*reportEntry); ok {
		return e != nil && e.hasSummary
	}
	sum := field(r, "summary")
	return truthy(sum) && objKeysLen(sum) > 0
}

func reportErrorMsg(r any) string {
	if e, ok := r.(*reportEntry); ok {
		if e == nil {
			return ""
		}
		return e.errorMsg
	}
	if errMsg := field(r, "error"); truthy(errMsg) {
		return jsString(errMsg)
	}
	return ""
}

func (s *Server) hJournalism(q *xreq, res *xres) error {
	hours := clampHours(qv(q, "hours"), 24, 168)
	err := tryJS(func() {
		report := s.latestReport(hours)
		if !reportTruthy(report) || !reportHasSummary(report) {
			allLines := s.registry.getAllLines()
			if r, err := s.singleflightQuery(reqContext(q), "report:"+numToString(hours), "generateReport", O("hours", hours, "allLinesCatalog", allLines), 30000); err == nil {
				report = r
			}
		}
		if !reportTruthy(report) {
			res.status = 503
			res.json(O("success", false, "error", "Report is warming up, retry shortly."))
			return
		}
		if errMsg := reportErrorMsg(report); errMsg != "" {
			s.sendInternalError(q, res, errors.New(errMsg), nil)
			return
		}
		if entry, ok := report.(*reportEntry); ok && entry != nil && (len(entry.respGz) > 0 || len(entry.respRaw) > 0) {
			sendPrecompressedJSONWithETag(q, res, entry.respRaw, entry.respGz, entry.respETagRaw, entry.respETagGz, 30)
			return
		}
		res.h.Set("Cache-Control", "public, max-age=30")
		res.json(O("success", true, "report", report))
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
		res.h.Set("Cache-Control", "no-store")
		res.json(O("success", false, "error", "Monthly report service unavailable."))
		return nil
	}
	if truthy(field(report, "error")) {
		res.status = 503
		res.h.Set("X-Cache", "MISS")
		res.h.Set("Cache-Control", "no-store")
		body := spreadAny(O("success", false), report)
		body.Set("success", false)
		res.json(body)
		return nil
	}
	s.storeMonthly(key, report, now)
	res.h.Set("Cache-Control", "public, max-age=60")
	res.h.Set("X-Cache", "MISS")
	res.json(spreadAny(O("success", true), report))
	return nil
}

func (s *Server) singleflightCsv(ctx context.Context, which string, hours, page float64, raw bool) (any, error) {
	key := csvFlightKey{which: which, hours: hours, page: page, raw: raw}
	return singleflightDo(s, ctx, &s.csvFlights, key, func(flightCtx context.Context) (any, error) {
		if which == "exportCsv" {
			return s.w.fr.exportCsvCtx(flightCtx, hours, page, raw)
		}
		return s.w.fr.exportVisitsCsvCtx(flightCtx, hours, page, raw)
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
	res.h.Set("Content-Disposition", `attachment; filename="`+prefix+s.csvPeriod(reqContext(q), hours)+"_p"+numToString(page)+`.csv"`)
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
