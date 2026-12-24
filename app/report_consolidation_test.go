package main

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Legacy multi-query reference implementations (test-only) used for
// golden-output equivalence checks and before/after benchmarks.
// ---------------------------------------------------------------------------

func legacyJournalismReport(db *HistoryDB, hoursBack any, catalog []any) (*Obj, error) {
	h, err := db.acquireReader()
	if err != nil {
		return nil, err
	}
	defer h.close()
	hb := jsNumber(hoursBack)
	if !isFinite(hb) || hb <= 0 {
		hb = 24
	} else if hb > 720 {
		hb = 720
	}
	now := float64(nowMs())
	cutoff := now - hb*3600*1000

	sf, err := h.serviceFilter(serviceFilterOpts{since: cutoff, until: now, tables: []string{"visits", "logs"}})
	if err != nil {
		return nil, err
	}
	hv, err := h.get("SELECT COUNT(*) as c FROM stop_visits WHERE last_ts >= ? AND "+validDelaySQL+mataroVisitsScopeSQL+sf.visits, cutoff)
	if err != nil {
		return nil, err
	}
	hasVisitsCount := 0.0
	if hv != nil {
		hasVisitsCount = jsNumber(or(hv.Get("c"), 0.0))
	}
	useVisits := hasVisitsCount > 0
	tbl, tsCol, scopeSQL := "delay_logs", "timestamp", mataroScopeSQL
	agencyCol, rawCountCol, nonRtCol := "agency", "COUNT(*)", "SUM(CASE WHEN is_realtime = 0 THEN 1 ELSE 0 END)"
	stopIDCol, lineIDCol := "stop_id", "line_id"
	serviceSQL := sf.logs
	if useVisits {
		tbl, tsCol, scopeSQL = "stop_visits", "last_ts", mataroVisitsScopeSQL
		agencyCol, rawCountCol, nonRtCol = "'Mataró Bus (Avanza)'", "SUM(sample_count)", "SUM(CASE WHEN is_realtime = 0 THEN sample_count ELSE 0 END)"
		stopIDCol, lineIDCol = "stop_name", "CASE WHEN line_code LIKE 'L%' THEN SUBSTR(line_code, 2) ELSE line_code END"
		serviceSQL = sf.visits
	}
	where := `WHERE ` + tsCol + ` >= ? AND ` + validDelaySQL + scopeSQL + serviceSQL

	sum, err := h.get(`
        SELECT
          COUNT(*) as totalRecordedArrivals,
          COUNT(DISTINCT line_code) as monitoredLinesCount,
          AVG(delay_mins) as networkAvgDelay,
          MAX(delay_mins) as networkMaxDelay,
          SUM(CASE WHEN `+onTimeSQL+` THEN 1 ELSE 0 END) as totalOnTime,
          SUM(CASE WHEN `+earlySQL+` THEN 1 ELSE 0 END) as totalEarly,
          SUM(CASE WHEN `+lateSQL+` THEN 1 ELSE 0 END) as totalLate,
          SUM(CASE WHEN `+severeLateSQL+` THEN 1 ELSE 0 END) as totalSignificantDelay,
          `+nonRtCol+` as nonRealtimeSamples,
          `+rawCountCol+` as rawSampleCount
        FROM `+tbl+`
        `+where+`
      `, cutoff)
	if err != nil {
		return nil, err
	}
	if sum == nil {
		sum = O()
	}
	totalArrivals := jsNumber(or(sum.Get("totalRecordedArrivals"), 0.0))
	nonRealtimeSamples := jsNumber(or(sum.Get("nonRealtimeSamples"), 0.0))

	delayedRows, err := h.all(`
        SELECT
          line_code as lineCode,
          `+agencyCol+` as agency,
          COUNT(*) as sampleCount,
          COUNT(*) as visitCount,
          `+rawCountCol+` as rawSampleCount,
          AVG(delay_mins) as avgDelay,
          MAX(delay_mins) as maxDelay,
          ROUND((SUM(CASE WHEN `+onTimeSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as onTimePercentage,
          ROUND((SUM(CASE WHEN `+earlySQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as earlyPercentage,
          ROUND((SUM(CASE WHEN `+lateSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as latePercentage
        FROM `+tbl+`
        `+where+`
        GROUP BY line_code
        HAVING sampleCount >= 1
        ORDER BY avgDelay DESC
        LIMIT 2000
      `, cutoff)
	if err != nil {
		return nil, err
	}

	idx := buildCatalogIndex(catalog)
	var rankingMostDelayed []*Obj
	for _, raw := range delayedRows {
		r := roundAvg1(raw)
		if jsNumber(or(r.Get("sampleCount"), 0.0)) < 1 {
			continue
		}
		cl := idx.lookup(r.Get("lineCode"))
		if cl == nil && len(idx) > 0 {
			continue
		}
		o := r.Clone()
		if cl != nil {
			o.Set("lineId", cl.Get("id"))
			o.Set("lineCode", cl.Get("code"))
			o.Set("name", cl.Get("name"))
			o.Set("color", cl.Get("color"))
			o.Set("agency", or(cl.Get("agency"), r.Get("agency")))
		} else {
			o.Set("lineId", r.Get("lineCode"))
			o.Set("lineCode", r.Get("lineCode"))
			o.Set("name", or(r.Get("name"), r.Get("lineCode")))
			o.Set("color", or(r.Get("color"), "#009485"))
			o.Set("agency", r.Get("agency"))
		}
		rankingMostDelayed = append(rankingMostDelayed, o)
	}
	sortObjs(rankingMostDelayed, func(a, b *Obj) float64 {
		if b.Num("avgDelay") != a.Num("avgDelay") {
			return b.Num("avgDelay") - a.Num("avgDelay")
		}
		if !strictEq(b.Get("sampleCount"), a.Get("sampleCount")) {
			return b.Num("sampleCount") - a.Num("sampleCount")
		}
		return float64(localeCompareJS(jsString(or(a.Get("lineCode"), "")), jsString(or(b.Get("lineCode"), "")), true))
	})
	rankingBestPunctuality := append([]*Obj(nil), rankingMostDelayed...)
	sortObjs(rankingBestPunctuality, punctualityCmp)
	if len(rankingBestPunctuality) > 1000 {
		rankingBestPunctuality = rankingBestPunctuality[:1000]
	}

	groupBy := "agency"
	if useVisits {
		groupBy = "1"
	}
	agencyRows, err := h.all(`
        SELECT
          `+agencyCol+` as agency,
          COUNT(*) as totalSamples,
          COUNT(*) as totalVisits,
          `+rawCountCol+` as rawSampleCount,
          COUNT(DISTINCT line_code) as linesCount,
          AVG(delay_mins) as avgDelay,
          ROUND((SUM(CASE WHEN `+onTimeSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as onTimePct,
          ROUND((SUM(CASE WHEN `+earlySQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as earlyPct,
          ROUND((SUM(CASE WHEN `+lateSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as latePct
        FROM `+tbl+`
        `+where+`
        GROUP BY `+groupBy+`
        HAVING totalSamples >= 1
        ORDER BY avgDelay DESC
      `, cutoff)
	if err != nil {
		return nil, err
	}
	var agencyStats []*Obj
	for _, a := range agencyRows {
		a = roundAvg1(a)
		if jsNumber(or(a.Get("totalSamples"), 0.0)) >= 1 {
			agencyStats = append(agencyStats, a)
		}
	}
	sortObjs(agencyStats, func(a, b *Obj) float64 { return b.Num("totalSamples") - a.Num("totalSamples") })

	notNight := ` AND madrid_hour(` + tsCol + `) NOT IN ('00', '01', '02', '03', '04')`
	stopKey := func(r *Obj) string {
		return valueKey(r.Get("agency")) + "\x00" + valueKey(r.Get("recordedLineId")) + "\x00" + valueKey(r.Get("stopId"))
	}
	type opHours struct{ minH, maxH float64 }
	lineOperatingHours := map[string]opHours{}
	for l := 1; l <= 8; l++ {
		s := numToString(float64(l))
		if mn, mx, ok := operatingHours(s, ""); ok {
			lineOperatingHours[s] = opHours{float64(mn), float64(mx)}
			lineOperatingHours["L"+s] = opHours{float64(mn), float64(mx)}
		}
	}
	stopHourlyRows, err := h.all(`
        SELECT
          madrid_hour(`+tsCol+`) as hourOfDay,
          `+stopIDCol+` as stopId,
          `+lineIDCol+` as recordedLineId,
          MAX(stop_name) as stopName,
          MAX(line_code) as lineCode,
          `+agencyCol+` as agency,
          COUNT(*) as arrivalCount,
          ROUND(AVG(delay_mins), 1) as avgDelay,
          MAX(delay_mins) as maxDelay,
          ROUND((SUM(CASE WHEN `+severeLateSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as severeLatePct
        FROM `+tbl+`
        `+where+notNight+`
        GROUP BY hourOfDay, agency, recordedLineId, stopId
        ORDER BY hourOfDay ASC, avgDelay DESC, arrivalCount DESC
      `, cutoff)
	if err != nil {
		return nil, err
	}
	stopHoursMap := map[string][]*Obj{}
	hourlyStopsMap := map[string][]*Obj{}
	for _, r := range stopHourlyRows {
		k := stopKey(r)
		stopHoursMap[k] = append(stopHoursMap[k], r)
		hk := padStart(jsString(r.Get("hourOfDay")), 2, "0")
		hourlyStopsMap[hk] = append(hourlyStopsMap[hk], r)
	}
	allStopsRows, err := h.all(`
        SELECT
          `+stopIDCol+` as stopId,
          `+lineIDCol+` as recordedLineId,
          MAX(stop_name) as stopName,
          MAX(line_code) as lineCode,
          `+agencyCol+` as agency,
          COUNT(*) as arrivalCount,
          COUNT(*) as visitCount,
          `+rawCountCol+` as sampleCount,
          AVG(delay_mins) as avgDelay,
          MAX(delay_mins) as maxDelay,
          ROUND((SUM(CASE WHEN `+severeLateSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as severeLatePct
        FROM `+tbl+`
        `+where+notNight+`
        GROUP BY agency, recordedLineId, stopId
        HAVING arrivalCount >= 1
        ORDER BY avgDelay DESC, maxDelay DESC
      `, cutoff)
	if err != nil {
		return nil, err
	}
	var allStopDelays []*Obj
	for _, raw := range allStopsRows {
		r := roundAvg1(raw)
		if len(idx) > 0 && !idx.has(r.Get("lineCode")) {
			continue
		}
		cleanKey := normKey(r.Get("lineCode"))
		rawKey := jsUpper(jsString(or(r.Get("lineCode"), "")))
		cl := idx.lookup(r.Get("lineCode"))
		sk := stopKey(r)
		hoursForStop := stopHoursMap[sk]
		sortObjs(hoursForStop, func(a, b *Obj) float64 {
			return orF(b.Num("avgDelay")-a.Num("avgDelay"), b.Num("arrivalCount")-a.Num("arrivalCount"))
		})
		var criticalHour any = "--"
		criticalHourAvgDelay := r.Get("avgDelay")
		var criticalHourArrivals any = 0.0
		criticalHourTag, criticalHourIcon, isSchoolHour := "Regular", "📍", false
		if len(hoursForStop) > 0 {
			critical := hoursForStop[0]
			hNum := parseIntJS(critical.Get("hourOfDay"))
			nextH := padStart(numToString(jsMod(hNum+1, 24)), 2, "0")
			ctx := getHourlyTrafficContext(hNum)
			criticalHour = jsString(critical.Get("hourOfDay")) + ":00 - " + nextH + ":00"
			criticalHourAvgDelay = critical.Get("avgDelay")
			criticalHourArrivals = critical.Get("arrivalCount")
			criticalHourTag, criticalHourIcon, isSchoolHour = ctx.Tag, ctx.Icon, ctx.IsSchoolHour
		}
		op, ok := lineOperatingHours[cleanKey]
		if !ok {
			op, ok = lineOperatingHours[rawKey]
		}
		if !ok {
			op = opHours{5, 22}
		}
		isBottleneck := jsNumber(or(r.Get("avgDelay"), 0.0)) >= 1.5 || jsNumber(or(r.Get("severeLatePct"), 0.0)) >= 20.0
		hourly := make([]any, 24)
		for hour := 0; hour < 24; hour++ {
			hourKey := padStart(numToString(float64(hour)), 2, "0")
			var bucket *Obj
			if float64(hour) >= op.minH && float64(hour) <= op.maxH {
				for _, row := range hoursForStop {
					if strictEq(row.Get("hourOfDay"), hourKey) {
						bucket = row
						break
					}
				}
			}
			cell := O("hour", hourKey, "sampleCount", 0.0, "avgDelay", nil, "maxDelay", nil, "severeLatePct", nil)
			if bucket != nil {
				cell.Set("sampleCount", or(bucket.Get("arrivalCount"), 0.0))
				cell.Set("avgDelay", coalesce(bucket.Get("avgDelay"), nil))
				cell.Set("maxDelay", coalesce(bucket.Get("maxDelay"), nil))
				cell.Set("severeLatePct", coalesce(bucket.Get("severeLatePct"), nil))
			}
			hourly[hour] = cell
		}
		o := r.Clone()
		o.Set("isBottleneck", isBottleneck)
		o.Set("hourly", hourly)
		if cl != nil {
			o.Set("lineId", cl.Get("id"))
			o.Set("lineCode", cl.Get("code"))
			o.Set("agency", or(cl.Get("agency"), r.Get("agency")))
		} else {
			o.Set("lineId", r.Get("recordedLineId"))
			o.Set("lineCode", r.Get("lineCode"))
			o.Set("agency", r.Get("agency"))
		}
		o.Set("criticalHour", criticalHour)
		o.Set("criticalHourAvgDelay", criticalHourAvgDelay)
		o.Set("criticalHourArrivals", criticalHourArrivals)
		o.Set("criticalHourTag", criticalHourTag)
		o.Set("criticalHourIcon", criticalHourIcon)
		o.Set("isSchoolHour", isSchoolHour)
		allStopDelays = append(allStopDelays, o)
	}
	var rankingWorstStops []*Obj
	for _, r := range allStopDelays {
		if truthy(r.Get("isBottleneck")) && len(rankingWorstStops) < 100 {
			rankingWorstStops = append(rankingWorstStops, r)
		}
	}
	var totalMonitoredCount float64
	if len(catalog) > 0 {
		totalMonitoredCount = float64(len(catalog))
	} else {
		totalMonitoredCount = math.Max(jsNumber(or(sum.Get("monitoredLinesCount"), 0.0)), float64(len(rankingMostDelayed)))
	}
	dbHourly, err := h.all(`
        SELECT
          madrid_hour(`+tsCol+`) as hourOfDay,
          COUNT(*) as sampleCount,
          COUNT(*) as visitCount,
          `+rawCountCol+` as rawSampleCount,
          ROUND(AVG(delay_mins), 1) as avgDelay,
          MAX(delay_mins) as maxDelay,
          SUM(CASE WHEN `+lateSQL+` THEN 1 ELSE 0 END) as lateCount,
          ROUND((SUM(CASE WHEN `+onTimeSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as onTimePercentage,
          ROUND((SUM(CASE WHEN `+earlySQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as earlyPercentage,
          ROUND((SUM(CASE WHEN `+lateSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as latePercentage,
          ROUND((SUM(CASE WHEN `+severeLateSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as severeLatePercentage
        FROM `+tbl+`
        `+where+notNight+`
        GROUP BY hourOfDay
        ORDER BY hourOfDay ASC
      `, cutoff)
	if err != nil {
		return nil, err
	}
	hourlyMap := map[string]*Obj{}
	for _, row := range dbHourly {
		hourlyMap[padStart(jsString(row.Get("hourOfDay")), 2, "0")] = row
	}
	var hourlyDelays []*Obj
	for hr := 0; hr < 24; hr++ {
		hStr := padStart(numToString(float64(hr)), 2, "0")
		nextHStr := padStart(numToString(float64((hr+1)%24)), 2, "0")
		ctx := getHourlyTrafficContext(float64(hr))
		row := hourlyMap[hStr]
		f := func(k string) any {
			if row == nil {
				return 0.0
			}
			return or(row.Get(k), 0.0)
		}
		hourlyDelays = append(hourlyDelays, O(
			"hour", hStr, "timeWindow", hStr+":00 - "+nextHStr+":00",
			"sampleCount", f("sampleCount"), "visitCount", f("visitCount"),
			"avgDelay", f("avgDelay"), "maxDelay", f("maxDelay"),
			"lateCount", f("lateCount"), "onTimePercentage", f("onTimePercentage"),
			"earlyPercentage", f("earlyPercentage"), "latePercentage", f("latePercentage"),
			"severeLatePercentage", f("severeLatePercentage"),
			"trafficTag", ctx.Tag, "isSchoolHour", ctx.IsSchoolHour, "isPeak", ctx.IsPeak, "icon", ctx.Icon,
		))
	}
	var activeHours []*Obj
	for _, x := range hourlyDelays {
		if x.Num("sampleCount") >= minRateSamples {
			activeHours = append(activeHours, x)
		}
	}
	sortObjs(activeHours, func(a, b *Obj) float64 {
		return orF(b.Num("avgDelay")-a.Num("avgDelay"), b.Num("latePercentage")-a.Num("latePercentage"))
	})
	if len(activeHours) > 5 {
		activeHours = activeHours[:5]
	}
	peakHours := []any{}
	for _, ph := range activeHours {
		worst := []any{}
		for i, st := range hourlyStopsMap[jsString(ph.Get("hour"))] {
			if i >= 3 {
				break
			}
			worst = append(worst, O("stopName", st.Get("stopName"), "lineCode", st.Get("lineCode"), "agency", st.Get("agency"),
				"avgDelay", st.Get("avgDelay"), "arrivalCount", st.Get("arrivalCount")))
		}
		peakHours = append(peakHours, ph.Clone().Set("worstStopsDuringHour", worst))
	}
	hasSamples := totalArrivals > 0
	var peakHour *Obj
	if len(peakHours) > 0 {
		peakHour = peakHours[0].(*Obj)
	}
	var punctualityPct, grade any
	if hasSamples {
		p := jsRound(jsNumber(sum.Get("totalOnTime")) / totalArrivals * 100)
		punctualityPct = p
		switch {
		case p >= 92:
			grade = "A+"
		case p >= 84:
			grade = "A"
		case p >= 74:
			grade = "B"
		case p >= 62:
			grade = "C"
		default:
			grade = "D"
		}
	}
	var candidateLines []*Obj
	for _, r := range rankingBestPunctuality {
		var early float64
		if !r.IsUndef("earlyPercentage") {
			early = jsNumber(r.Get("earlyPercentage"))
		} else {
			early = jsNumber(or(r.Get("earlyPct"), 0.0))
		}
		if early <= 10.0 {
			candidateLines = append(candidateLines, r)
		}
	}
	maxLineVisits := 0.0
	for _, c := range candidateLines {
		maxLineVisits = math.Max(maxLineVisits, jsNumber(or(c.Get("sampleCount"), 0.0)))
	}
	minVisitsThreshold := 1.0
	if maxLineVisits >= 200 {
		minVisitsThreshold = 200
	}
	var eligible []*Obj
	for _, c := range candidateLines {
		if jsNumber(or(c.Get("sampleCount"), 0.0)) >= minVisitsThreshold {
			eligible = append(eligible, c)
		}
	}
	sortObjs(eligible, punctualityCmp)
	pctRound := func(k string) any {
		if !hasSamples {
			return nil
		}
		return jsRound(jsNumber(or(sum.Get(k), 0.0)) / totalArrivals * 100)
	}
	var networkAvgDelay any
	if hasSamples {
		networkAvgDelay = jsRound(jsNumber(or(sum.Get("networkAvgDelay"), 0.0))*10) / 10
	}
	var championLine any
	if len(eligible) > 0 {
		c := eligible[0]
		championLine = O(
			"code", or(c.Get("lineCode"), c.Get("id")),
			"name", or(c.Get("name"), "Línia "+jsString(c.Get("lineCode"))),
			"onTimePct", c.Get("onTimePercentage"),
			"earlyPct", c.Get("earlyPercentage"),
			"latePct", c.Get("latePercentage"),
			"avgDelay", c.Get("avgDelay"),
		)
	}
	var worstBottleneck any
	for _, b := range allStopDelays {
		if truthy(b.Get("isBottleneck")) && b.Num("arrivalCount") >= minRateSamples {
			worstBottleneck = O("stopName", b.Get("stopName"), "lineCode", b.Get("lineCode"), "avgDelay", b.Get("avgDelay"),
				"severeLatePct", b.Get("severeLatePct"), "criticalHour", b.Get("criticalHour"), "criticalHourTag", b.Get("criticalHourTag"))
			break
		}
	}
	var window string
	switch {
	case hb == 24:
		window = "24h"
	case hb == 48:
		window = "48h"
	case hb == 168:
		window = "7 dies"
	case hb < 48:
		window = numToString(math.Round(hb)) + "h"
	default:
		window = numToString(math.Round(hb/24)) + " dies"
	}
	noDataReason := ""
	if !hasSamples {
		noDataReason = "No hi ha cap mostra de retard registrada en aquesta finestra temporal."
	}
	var peakHourWindow, peakHourDelay, peakHourTag, peakHourIcon any
	if peakHour != nil {
		peakHourWindow = peakHour.Get("timeWindow")
		peakHourDelay = coalesce(peakHour.Get("avgDelay"), nil)
		peakHourTag = or(peakHour.Get("trafficTag"), nil)
		peakHourIcon = or(peakHour.Get("icon"), nil)
	}
	termometre := O(
		"title", "El Termòmetre del Bus ("+window+")", "timeframeHours", hoursBack,
		"noData", !hasSamples, "noDataReason", noDataReason, "grade", grade,
		"punctualityPct", punctualityPct, "earlyPct", pctRound("totalEarly"), "latePct", pctRound("totalLate"),
		"networkAvgDelay", networkAvgDelay, "championLine", championLine, "worstBottleneck", worstBottleneck,
		"peakHour", peakHourWindow, "peakHourDelay", peakHourDelay, "peakHourTag", peakHourTag, "peakHourIcon", peakHourIcon,
		"totalTripsAnalyzed", totalArrivals, "totalStopVisits", totalArrivals,
	)
	comparison := O(
		"hasData", false, "method", "operator_trip", "comparedVisits", 0.0,
		"operatorAvgDelay", nil, "measuredAvgDelay", nil, "biasMins", nil,
		"agreedVisits", 0.0, "agreementPct", nil,
		"tripCheckedVisits", 0.0, "tripConfirmedVisits", 0.0, "tripConfirmedPct", nil,
		"byLine", []any{}, "byHour", []any{},
	)
	if useVisits {
		if c, err := legacyDelayMeasurementComparison(h, cutoff, scopeSQL, serviceSQL); err == nil && c != nil {
			comparison = c
		}
	}
	var totalSamples any = or(sum.Get("rawSampleCount"), totalArrivals)
	var nonRealtimePct any
	if ts := jsNumber(totalSamples); hasSamples && ts > 0 {
		nonRealtimePct = jsRound(nonRealtimeSamples/ts*1000) / 10
	}
	var networkMaxDelay any
	if hasSamples {
		networkMaxDelay = coalesce(sum.Get("networkMaxDelay"), nil)
	}
	return O(
		"summary", O(
			"totalRecordedArrivals", totalArrivals, "totalStopVisits", totalArrivals, "totalSamples", totalSamples,
			"monitoredLinesCount", totalMonitoredCount, "networkAvgDelay", networkAvgDelay, "networkMaxDelay", networkMaxDelay,
			"networkPunctualityPct", punctualityPct, "delayMeasurementComparison", comparison,
			"onTimePct", punctualityPct, "earlyPct", pctRound("totalEarly"), "latePct", pctRound("totalLate"),
			"hasSamples", hasSamples, "hoursAnalyzed", hoursBack,
			"samplingBreakdown", O(
				"totalSamples", totalSamples, "totalVisits", totalArrivals,
				"realtimeSamples", math.Max(0, jsNumber(totalSamples)-nonRealtimeSamples),
				"nonRealtimeSamples", nonRealtimeSamples, "nonRealtimePct", nonRealtimePct,
				"note", "Les dades reflecteixen passos per parada (stop_visits). Les mostres amb is_realtime = 0 són posicions extrapolades (dead-reckoning), no GPS fresc.",
			),
		),
		"termometre", termometre,
		"hourlyDelays", objsToAny(hourlyDelays),
		"peakHours", peakHours,
		"rankingMostDelayed", objsToAny(rankingMostDelayed),
		"rankingBestPunctuality", objsToAny(rankingBestPunctuality),
		"rankingWorstStops", objsToAny(rankingWorstStops),
		"allStopDelays", objsToAny(allStopDelays),
		"agencyStats", objsToAny(agencyStats),
	), nil
}

func legacyMonthlyReport(db *HistoryDB, monthStr any) (*Obj, error) {
	h, err := db.acquireReader()
	if err != nil {
		return nil, err
	}
	defer h.close()
	mr := getMadridMonthRange(monthStr)
	startTs, endTs := mr.StartTs, mr.EndTs
	hv, err := h.get("SELECT COUNT(*) as c FROM stop_visits WHERE last_ts >= ? AND last_ts < ? AND "+validDelaySQL+mataroVisitsScopeSQL, startTs, endTs)
	if err != nil {
		return nil, err
	}
	hasVisitsCount := 0.0
	if hv != nil {
		hasVisitsCount = jsNumber(or(hv.Get("c"), 0.0))
	}
	useVisits := hasVisitsCount > 0
	tbl, tsCol, scopeSQL, which, basis := "delay_logs", "timestamp", mataroScopeSQL, "logs", "delay_logs"
	if useVisits {
		tbl, tsCol, scopeSQL, which, basis = "stop_visits", "last_ts", mataroVisitsScopeSQL, "visits", "stop_visits"
	}
	sf, err := h.serviceFilter(serviceFilterOpts{since: startTs, until: math.Min(float64(nowMs()), endTs), tables: []string{which}})
	if err != nil {
		return nil, err
	}
	serviceSQL := sf.logs
	if useVisits {
		serviceSQL = sf.visits
	}
	where := `WHERE ` + tsCol + ` >= ? AND ` + tsCol + ` < ? AND ` + validDelaySQL + scopeSQL + serviceSQL
	sumRow, err := h.get(`SELECT COUNT(*) as totalVisits, COUNT(DISTINCT line_code) as monitoredLinesCount,
		AVG(delay_mins) as networkAvgDelay, MAX(delay_mins) as networkMaxDelay,
		SUM(CASE WHEN `+onTimeSQL+` THEN 1 ELSE 0 END) as onTimeCount,
		SUM(CASE WHEN `+earlySQL+` THEN 1 ELSE 0 END) as earlyCount,
		SUM(CASE WHEN `+lateSQL+` THEN 1 ELSE 0 END) as lateCount,
		SUM(CASE WHEN `+severeLateSQL+` THEN 1 ELSE 0 END) as severeLateCount
		FROM `+tbl+` `+where, startTs, endTs)
	if err != nil {
		return nil, err
	}
	if sumRow == nil {
		sumRow = O()
	}
	totalVisits := jsNumber(or(sumRow.Get("totalVisits"), 0.0))
	share := func(n any) any {
		if totalVisits > 0 {
			return pct1(n, totalVisits)
		}
		return nil
	}
	var avgDelay, maxDelay any
	if totalVisits > 0 {
		avgDelay = jsRound(jsNumber(or(sumRow.Get("networkAvgDelay"), 0.0))*10) / 10
		maxDelay = coalesce(sumRow.Get("networkMaxDelay"), nil)
	}
	summary := O(
		"totalVisits", totalVisits, "monitoredLinesCount", or(sumRow.Get("monitoredLinesCount"), 0.0),
		"avgDelayMins", avgDelay, "maxDelayMins", maxDelay,
		"onTimePct", share(sumRow.Get("onTimeCount")), "earlyPct", share(sumRow.Get("earlyCount")),
		"latePct", share(sumRow.Get("lateCount")), "severeLatePct", share(sumRow.Get("severeLateCount")),
		"basis", basis,
	)
	lineRows, err := h.all(`SELECT line_code as lineCode, COUNT(*) as visitCount, AVG(delay_mins) as avgDelayMins,
		MAX(delay_mins) as maxDelayMins,
		SUM(CASE WHEN `+onTimeSQL+` THEN 1 ELSE 0 END) as onTimeCount,
		SUM(CASE WHEN `+earlySQL+` THEN 1 ELSE 0 END) as earlyCount,
		SUM(CASE WHEN `+lateSQL+` THEN 1 ELSE 0 END) as lateCount,
		SUM(CASE WHEN `+severeLateSQL+` THEN 1 ELSE 0 END) as severeLateCount
		FROM `+tbl+` `+where+` GROUP BY line_code ORDER BY line_code ASC`, startTs, endTs)
	if err != nil {
		return nil, err
	}
	pctOr0 := func(n any, v float64) float64 {
		if v > 0 {
			return pct1(n, v)
		}
		return 0
	}
	linesPunctuality := []any{}
	for _, r := range lineRows {
		v := jsNumber(or(r.Get("visitCount"), 0.0))
		linesPunctuality = append(linesPunctuality, O(
			"lineCode", r.Get("lineCode"), "visitCount", v,
			"avgDelayMins", jsRound(jsNumber(or(r.Get("avgDelayMins"), 0.0))*10)/10,
			"maxDelayMins", or(r.Get("maxDelayMins"), 0.0),
			"onTimePct", pctOr0(r.Get("onTimeCount"), v), "earlyPct", pctOr0(r.Get("earlyCount"), v),
			"latePct", pctOr0(r.Get("lateCount"), v), "severeLatePct", pctOr0(r.Get("severeLateCount"), v),
		))
	}
	hourRows, err := h.all(`SELECT madrid_hour(`+tsCol+`) as hourStr, COUNT(*) as visitCount, AVG(delay_mins) as avgDelayMins,
		SUM(CASE WHEN `+onTimeSQL+` THEN 1 ELSE 0 END) as onTimeCount,
		SUM(CASE WHEN `+earlySQL+` THEN 1 ELSE 0 END) as earlyCount,
		SUM(CASE WHEN `+lateSQL+` THEN 1 ELSE 0 END) as lateCount,
		SUM(CASE WHEN `+severeLateSQL+` THEN 1 ELSE 0 END) as severeLateCount
		FROM `+tbl+` `+where+` GROUP BY hourStr ORDER BY hourStr ASC`, startTs, endTs)
	if err != nil {
		return nil, err
	}
	hourlyPunctuality := []any{}
	for _, r := range hourRows {
		v := jsNumber(or(r.Get("visitCount"), 0.0))
		hNum := parseIntJS(r.Get("hourStr"))
		hs := padStart(numToString(hNum), 2, "0")
		hourlyPunctuality = append(hourlyPunctuality, O(
			"hour", hNum, "hourLabel", hs+":00 - "+hs+":59", "visitCount", v,
			"avgDelayMins", jsRound(jsNumber(or(r.Get("avgDelayMins"), 0.0))*10)/10,
			"onTimePct", pctOr0(r.Get("onTimeCount"), v), "earlyPct", pctOr0(r.Get("earlyCount"), v),
			"latePct", pctOr0(r.Get("lateCount"), v), "severeLatePct", pctOr0(r.Get("severeLateCount"), v),
		))
	}
	worstRows, err := h.all(`SELECT stop_name as stopName, COUNT(DISTINCT line_code) as linesCount,
		GROUP_CONCAT(DISTINCT line_code) as linesServed, COUNT(*) as visitCount,
		AVG(delay_mins) as avgDelayMins, MAX(delay_mins) as maxDelayMins,
		ROUND((SUM(CASE WHEN `+onTimeSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as onTimePct,
		ROUND((SUM(CASE WHEN `+earlySQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as earlyPct,
		ROUND((SUM(CASE WHEN `+lateSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as latePct,
		ROUND((SUM(CASE WHEN `+severeLateSQL+` THEN 1.0 ELSE 0.0 END) / COUNT(*)) * 100, 1) as severeLatePct
		FROM `+tbl+` `+where+` GROUP BY stop_name HAVING visitCount >= 50 ORDER BY avgDelayMins DESC LIMIT 20`, startTs, endTs)
	if err != nil {
		return nil, err
	}
	worstStops := []any{}
	for _, r := range worstRows {
		c := r.Clone()
		c.Set("avgDelayMins", jsRound(jsNumber(or(r.Get("avgDelayMins"), 0.0))*10)/10)
		if s, ok := r.Get("linesServed").(string); ok && s != "" {
			parts := strings.Split(s, ",")
			sort.Strings(parts)
			c.Set("linesServed", strings.Join(parts, ","))
		}
		worstStops = append(worstStops, c)
	}
	now := float64(nowMs())
	effectiveEndTs := math.Min(now, endTs)
	pad2i := func(n int) string { return padStart(numToString(float64(n)), 2, "0") }
	scheduled := map[string]bool{}
	if effectiveEndTs > startTs {
		daysInMonth := time.Date(mr.Year, time.Month(mr.Month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
		for d := 1; d <= daysInMonth; d++ {
			for hr := range serviceHoursOnDate(mr.Year, mr.Month, d) {
				hourTs, ok := toMadridUtcEpoch(mr.Year, mr.Month, d, hr)
				if ok && hourTs >= startTs && hourTs < effectiveEndTs {
					scheduled[numToString(float64(mr.Year))+"-"+pad2i(mr.Month)+"-"+pad2i(d)+" "+pad2i(hr)] = true
				}
			}
		}
	}
	scheduledServiceHours := float64(len(scheduled))
	feedRows, err := h.all(`SELECT DISTINCT substr(madrid_datetime(`+tsCol+`), 1, 13) as hourKey
		FROM `+tbl+` WHERE `+tsCol+` >= ? AND `+tsCol+` < ? AND `+validDelaySQL+scopeSQL+serviceSQL, startTs, effectiveEndTs)
	if err != nil {
		return nil, err
	}
	activeFeedHours := 0.0
	for _, r := range feedRows {
		if k, ok := r.Get("hourKey").(string); ok && scheduled[k] {
			activeFeedHours++
		}
	}
	var coveragePct any
	if scheduledServiceHours > 0 {
		coveragePct = math.Min(100, jsRound(activeFeedHours*1000/scheduledServiceHours)/10)
	}
	unitText := "Aquest mes no té passos consolidats per parada: les xifres es calculen sobre mostres individuals del feed, i un mateix bus pot comptar diverses vegades a la mateixa parada."
	if useVisits {
		unitText = "La unitat d'anàlisi és el pas consolidat per parada (stop_visits): un bus a una parada compta una sola vegada, sense el biaix de cues, retencions o mostreig repetit."
	}
	methodology := "Aquest informe el fa Arribo!, un projecte independent: no és un document oficial de l'Ajuntament ni de l'operador. Es basa en el retard que el sistema de l'operador (Avanza, canal SIRI) envia per a cada bus, llegit cada 20 segons. " + unitText + " Criteris de puntualitat: avançat (retard < -1 min, no puntual perquè qui arriba a l'hora fixada perd el bus), puntual (-1 a +3 min), retardat (> 3 min) i retard greu (>= 5 min). Queden fora els registres fora de l'horari publicat de cada línia, els de 10 min o més a la primera mitja hora de servei de la línia (un bus que comença torn assignat a una expedició anterior) i els trams en què el retard es mesurava contra una expedició que el bus no feia (reassignacions del SAE, tornades sense servei i salts de retard impossibles). Les parades més afectades requereixen un mínim de 50 passos al mes. La cobertura de dades és la proporció d'hores amb servei publicat, segons l'horari de cada dia, en què s'ha rebut alguna dada."
	return O(
		"month", mr.MonthStr, "startTs", startTs, "endTs", endTs,
		"generationTimestamp", isoString(nowMs()), "dataVersion", getDataVersion(),
		"summary", summary, "linesPunctuality", linesPunctuality,
		"hourlyPunctuality", hourlyPunctuality, "worstStops", worstStops,
		"dataCoverage", O("activeFeedHours", activeFeedHours, "scheduledServiceHours", scheduledServiceHours, "coveragePct", coveragePct, "operatingWindowDaily", operatingWindowDaily),
		"methodology", methodology,
	), nil
}

func legacyNetworkReport(h *HistoryDB, hours float64, feeds map[string]*Obj, sched map[string][]int) (*Obj, error) {
	cutoff := float64(nowMs()) - hours*3600000
	round1 := func(v any) any {
		if isNullish(v) {
			return nil
		}
		return jsRound(jsNumber(v)*10) / 10
	}
	pct := func(part, total any) any {
		n := jsNumber(total)
		if !(n > 0) {
			return nil
		}
		return jsRound(jsNumber(part)*1000/n) / 10
	}
	ops := []any{}
	for _, op := range reportOperators {
		on := op.OnTimeMaxMins
		counts := `COUNT(*) AS visits, AVG(delay_mins) AS avgDelay, MAX(delay_mins) AS maxDelay,
		  SUM(CASE WHEN delay_mins < -1 THEN 1 ELSE 0 END) AS early,
		  SUM(CASE WHEN delay_mins >= -1 AND delay_mins <= ? THEN 1 ELSE 0 END) AS onTime,
		  SUM(CASE WHEN delay_mins > ? THEN 1 ELSE 0 END) AS late,
		  SUM(CASE WHEN delay_mins > ? THEN 1 ELSE 0 END) AS severe`
		sum, err := h.get(`SELECT `+counts+`, COUNT(DISTINCT line_code) AS lines
		  FROM stop_visits WHERE agency_id = ? AND last_ts >= ?`, on, on, railSevereLateMins, op.ID, cutoff)
		if err != nil {
			return nil, err
		}
		visits := jsNumber(field(sum, "visits"))
		stats := O(
			"agency", op.Name, "agencyId", op.ID, "mode", op.Mode,
			"totalVisits", visits, "totalSamples", visits,
			"linesCount", jsNumber(field(sum, "lines")),
			"avgDelay", round1(field(sum, "avgDelay")), "maxDelay", field(sum, "maxDelay"),
			"onTimePct", pct(field(sum, "onTime"), visits),
			"earlyPct", pct(field(sum, "early"), visits),
			"latePct", pct(field(sum, "late"), visits),
			"severeLatePct", pct(field(sum, "severe"), visits),
		)
		lineRows, err := h.all(`SELECT line_code AS line, `+counts+`
		  FROM stop_visits WHERE agency_id = ? AND last_ts >= ?
		  GROUP BY line_code ORDER BY AVG(delay_mins) DESC, line_code ASC`, on, on, railSevereLateMins, op.ID, cutoff)
		if err != nil {
			return nil, err
		}
		cancelled, cancelledByLine := h.railCancelCounts(op.ID, cutoff, float64(nowMs()))
		stats.Set("cancelled", cancelled)
		lines := make([]any, 0, len(lineRows))
		for _, r := range lineRows {
			n := r.Get("visits")
			lines = append(lines, O(
				"cancelled", cancelledByLine[jsString(r.Get("line"))],
				"lineCode", r.Get("line"), "agency", op.ShortName, "agencyId", op.ID,
				"visitCount", n, "sampleCount", n,
				"avgDelay", round1(r.Get("avgDelay")), "maxDelay", r.Get("maxDelay"),
				"onTimePercentage", pct(r.Get("onTime"), n),
				"earlyPercentage", pct(r.Get("early"), n),
				"latePercentage", pct(r.Get("late"), n),
			))
		}
		stopRows, err := h.all(`SELECT stop_name AS stop, line_code AS line, COUNT(*) AS visits,
		    AVG(delay_mins) AS avgDelay, MAX(delay_mins) AS maxDelay,
		    SUM(CASE WHEN delay_mins > ? THEN 1 ELSE 0 END) AS severe
		  FROM stop_visits WHERE agency_id = ? AND last_ts >= ?
		  GROUP BY line_code, stop_name HAVING COUNT(*) >= ?
		  ORDER BY AVG(delay_mins) DESC, MAX(delay_mins) DESC, line_code, stop_name LIMIT ?`,
			railSevereLateMins, op.ID, cutoff, railNetworkMinVisits, railNetworkStops)
		if err != nil {
			return nil, err
		}
		totals, err := h.all(`SELECT AVG(delay_mins) AS avgDelay, COUNT(*) AS visits,
		    SUM(CASE WHEN delay_mins > ? THEN 1 ELSE 0 END) AS severe
		  FROM stop_visits WHERE agency_id = ? AND last_ts >= ?
		  GROUP BY line_code, stop_name HAVING COUNT(*) >= ?`, railSevereLateMins, op.ID, cutoff, railNetworkMinVisits)
		if err != nil {
			return nil, err
		}
		bottlenecks := 0.0
		for _, r := range totals {
			if jsNumber(round1(r.Get("avgDelay"))) >= 5 || jsNumber(pct(r.Get("severe"), r.Get("visits"))) >= 20 {
				bottlenecks++
			}
		}
		type stopKey struct{ line, stop string }
		kept := map[stopKey]*Obj{}
		stops := make([]any, 0, len(stopRows))
		for _, r := range stopRows {
			n := r.Get("visits")
			avg := round1(r.Get("avgDelay"))
			severe := pct(r.Get("severe"), n)
			o := O(
				"stopId", r.Get("stop"), "stopName", r.Get("stop"), "lineCode", r.Get("line"),
				"agency", op.ShortName, "agencyId", op.ID,
				"arrivalCount", n, "visitCount", n, "sampleCount", n,
				"avgDelay", avg, "maxDelay", r.Get("maxDelay"), "severeLatePct", severe,
				"isBottleneck", jsNumber(avg) >= railBottleneckAvgMins || jsNumber(severe) >= railBottleneckSevere,
			)
			kept[stopKey{jsString(r.Get("line")), jsString(r.Get("stop"))}] = o
			stops = append(stops, o)
		}
		hourly := map[stopKey][]any{}
		if len(kept) > 0 {
			cells, err := h.all(`SELECT stop_name AS stop, line_code AS line, madrid_hour(last_ts) AS hour,
			    COUNT(*) AS visits, AVG(delay_mins) AS avgDelay, MAX(delay_mins) AS maxDelay,
			    SUM(CASE WHEN delay_mins > ? THEN 1 ELSE 0 END) AS severe
			  FROM stop_visits WHERE agency_id = ? AND last_ts >= ?
			  GROUP BY line_code, stop_name, madrid_hour(last_ts)`, railSevereLateMins, op.ID, cutoff)
			if err != nil {
				return nil, err
			}
			byKey := map[stopKey]map[int]*Obj{}
			for _, c := range cells {
				k := stopKey{jsString(c.Get("line")), jsString(c.Get("stop"))}
				if kept[k] == nil {
					continue
				}
				if byKey[k] == nil {
					byKey[k] = map[int]*Obj{}
				}
				byKey[k][int(jsNumber(c.Get("hour")))] = c
			}
			for k, m := range byKey {
				row := make([]any, 0, 24)
				for hr := 0; hr < 24; hr++ {
					cell := O("hour", padStart(numToString(float64(hr)), 2, "0"), "sampleCount", 0.0, "avgDelay", nil, "maxDelay", nil, "severeLatePct", nil)
					if c := m[hr]; c != nil {
						cell.Set("sampleCount", c.Get("visits"))
						cell.Set("avgDelay", round1(c.Get("avgDelay")))
						cell.Set("maxDelay", c.Get("maxDelay"))
						cell.Set("severeLatePct", pct(c.Get("severe"), c.Get("visits")))
					}
					row = append(row, cell)
				}
				hourly[k] = row
			}
		}
		for k, o := range kept {
			o.Set("hourly", hourly[k])
		}
		hourRows, err := h.all(`SELECT madrid_hour(last_ts) AS hour, `+counts+`
		  FROM stop_visits WHERE agency_id = ? AND last_ts >= ?
		  GROUP BY madrid_hour(last_ts)`, on, on, railSevereLateMins, op.ID, cutoff)
		if err != nil {
			return nil, err
		}
		byHour := map[int]*Obj{}
		for _, r := range hourRows {
			byHour[int(jsNumber(r.Get("hour")))] = r
		}
		hours24 := make([]any, 0, 24)
		for hr := 0; hr < 24; hr++ {
			hh := padStart(numToString(float64(hr)), 2, "0")
			next := padStart(numToString(float64((hr+1)%24)), 2, "0")
			o := O("hour", hh, "timeWindow", hh+":00 - "+next+":00", "visitCount", 0.0, "sampleCount", 0.0,
				"avgDelay", nil, "maxDelay", nil, "onTimePercentage", nil, "earlyPercentage", nil,
				"latePercentage", nil, "severeLatePercentage", nil)
			if r := byHour[hr]; r != nil {
				n := r.Get("visits")
				o.Set("visitCount", n)
				o.Set("sampleCount", n)
				o.Set("avgDelay", round1(r.Get("avgDelay")))
				o.Set("maxDelay", r.Get("maxDelay"))
				o.Set("onTimePercentage", pct(r.Get("onTime"), n))
				o.Set("earlyPercentage", pct(r.Get("early"), n))
				o.Set("latePercentage", pct(r.Get("late"), n))
				o.Set("severeLatePercentage", pct(r.Get("severe"), n))
			}
			hours24 = append(hours24, o)
		}
		ops = append(ops, O(
			"agencyId", op.ID, "agency", op.Name, "shortName", op.ShortName, "mode", op.Mode,
			"tier", op.Tier, "method", op.Method,
			"onTimeMaxMins", on, "severeLateMins", float64(railSevereLateMins),
			"bottleneckRule", O("avgDelayMins", float64(railBottleneckAvgMins), "severeLatePct", float64(railBottleneckSevere)),
			"agencyStats", stats, "rankingMostDelayed", lines, "allStopDelays", stops,
			"stopsTotal", float64(len(totals)), "bottleneckStopsTotal", bottlenecks, "hourlyDelays", hours24,
			"delayMeasurementComparison", nil, "gpsGaps", nil,
			"feed", feedOrNil(feeds, op.ID), "staleAfterSec", trainStaleAfter(op.ID), "scheduledHours", hoursOrNil(sched, op.ID),
		))
	}
	ops = append(ops, liveDelaysLive.networkReports(hours, feeds, time.UnixMilli(nowMs()))...)
	sort.SliceStable(ops, func(i, j int) bool {
		vi := jsNumber(field(field(ops[i], "agencyStats"), "totalVisits"))
		vj := jsNumber(field(field(ops[j], "agencyStats"), "totalVisits"))
		if (vi > 0) != (vj > 0) {
			return vi > 0
		}
		return vi > vj
	})
	return O("hours", hours, "generatedAt", float64(nowMs()), "operators", ops), nil
}

func legacyFindPhantomStretches(db *HistoryDB, sc lineScope) (*phantomStretches, error) {
	h, err := db.acquireReader()
	if err != nil {
		return nil, err
	}
	defer h.close()
	c, err := h.phantomCandidates(sc)
	if err != nil {
		return nil, err
	}
	stopIndex := scheduleStopIndex()
	p := &phantomStretches{relinks: []*Obj{}, deadheads: []*Obj{}, jumps: []*Obj{}}
	for _, d := range c.drops {
		ts := jsNumber(d.Get("timestamp"))
		rows, err := h.all(samplesByVehicleSQL, d.Get("vehicleId"), ts-3*3600*1000, d.Get("timestamp"))
		if err != nil {
			return nil, err
		}
		for _, r := range findTripRelinks(rows, stopIndex) {
			if strictEq(r.Get("relinkTs"), d.Get("timestamp")) {
				p.relinks = append(p.relinks, r)
				break
			}
		}
	}
	if len(c.changes) >= 2 {
		found := newJSMap()
		for i := 1; i < len(c.changes); i++ {
			out, back := c.changes[i-1], c.changes[i]
			if !strictEq(out.Get("vehicleId"), back.Get("vehicleId")) || !strictEq(out.Get("lineCode"), back.Get("lineCode")) {
				continue
			}
			tm := scheduleTripMinutes(jsString(out.Get("lineCode")), jsString(out.Get("direction")))
			if !truthy(tm) || jsNumber(back.Get("timestamp"))-jsNumber(out.Get("timestamp")) >= dhSpeedFactor*jsNumber(tm)*60000 {
				continue
			}
			outTs := jsNumber(out.Get("timestamp"))
			rows, err := h.all(samplesByVehicleWithSchedSQL, out.Get("vehicleId"), outTs-3*3600*1000, jsNumber(back.Get("timestamp"))+45*60*1000)
			if err != nil {
				return nil, err
			}
			for _, d := range findDeadheadReturns(rows, stopIndex, scheduleTripMinutes) {
				if jsNumber(d.Get("phantomFromTs")) <= outTs && jsNumber(d.Get("phantomToTs")) >= outTs {
					found.Set(jsString(d.Get("vehicleId"))+"|"+jsString(d.Get("resumeTs")), d)
				}
			}
		}
		for _, k := range found.Keys() {
			v, _ := found.Get(k)
			p.deadheads = append(p.deadheads, v.(*Obj))
		}
	}
	if len(c.rises) > 0 {
		found := newJSMap()
		for _, r := range c.rises {
			pts := jsNumber(r.Get("prevTs"))
			rows, err := h.all(samplesByVehicleSQL, r.Get("vehicleId"), r.Get("prevTs"), math.Min(sc.until, pts+3*3600*1000))
			if err != nil {
				return nil, err
			}
			for _, j := range findDelayJumps(rows) {
				k := jsString(j.Get("vehicleId")) + "|" + jsString(j.Get("jumpTs"))
				if !found.Has(k) {
					found.Set(k, j)
				}
			}
		}
		for _, k := range found.Keys() {
			v, _ := found.Get(k)
			p.jumps = append(p.jumps, v.(*Obj))
		}
		sort.SliceStable(p.jumps, func(i, j int) bool {
			if c := localeCompareJS(jsString(p.jumps[i].Get("vehicleId")), jsString(p.jumps[j].Get("vehicleId")), false); c != 0 {
				return c < 0
			}
			return p.jumps[i].Num("jumpTs") < p.jumps[j].Num("jumpTs")
		})
	}
	if p.backs, err = h.findBackwardLegsDB(sc); err != nil {
		return nil, err
	}
	p.windows = append(p.windows, p.relinks...)
	for _, d := range p.deadheads {
		p.windows = append(p.windows, O("vehicleId", d.Get("vehicleId"), "lineCode", d.Get("lineCode"), "staleFromTs", d.Get("phantomFromTs"), "staleToTs", d.Get("phantomToTs")))
	}
	p.windows = append(p.windows, p.jumps...)
	for _, b := range p.backs {
		p.windows = append(p.windows, O("vehicleId", b.Get("vehicleId"), "lineCode", b.Get("lineCode"), "staleFromTs", b.Get("staleFromTs"), "staleToTs", b.Get("staleToTs")))
	}
	return p, nil
}

// ---------------------------------------------------------------------------
// Fixture builders & SQL query counter
// ---------------------------------------------------------------------------

type sqlStats struct {
	total             int
	stopVisitsScans   int // full/grouped SELECT scans against stop_visits (excluding LIMIT 1 probe and INSERT INTO temp.excluded_visits) // SELECT 1 ... FROM stop_visits ... LIMIT 1
	delayLogsScans    int // SELECT scans against delay_logs
	excludedLogsTouch int // any statement mentioning excluded_logs
	excludedVisTouch  int // any statement mentioning excluded_visits
	phantomBatches    int // batched UNION ALL or per-vehicle samples queries against delay_logs
}

func captureSQL(h *HistoryDB, fn func()) sqlStats {
	var st sqlStats
	prev := h.queryHook
	h.queryHook = func(q string) {
		st.total++
		u := strings.ToUpper(strings.Join(strings.Fields(q), " "))
		if strings.Contains(u, "EXCLUDED_LOGS") {
			st.excludedLogsTouch++
		}
		if strings.Contains(u, "EXCLUDED_VISITS") {
			st.excludedVisTouch++
		}
		if isVisitKindsLoad(q) {
			st.stopVisitsScans++
		}
		if strings.HasPrefix(u, "SELECT ") && strings.Contains(u, "FROM STOP_VISITS") {
			if !strings.HasPrefix(u, "SELECT ID, VEHICLE_ID, LINE_CODE, FIRST_TS, LAST_TS, DELAY_MINS, STOP_NAME FROM STOP_VISITS") {
				st.stopVisitsScans++
			}
		}
		if strings.HasPrefix(u, "SELECT ") && strings.Contains(u, "FROM DELAY_LOGS") {
			st.delayLogsScans++
			if strings.Contains(u, "VEHICLE_ID = ?") {
				st.phantomBatches++
			}
		}
	}
	defer func() { h.queryHook = prev }()
	fn()
	return st
}

func seedRichFixtureDB(t testing.TB, h *HistoryDB, days int, includeVisits bool) (monthStr string, sc lineScope) {
	t.Helper()
	// Anchor to a fixed recent daytime window inside the current month so 24h, 7d, 30d, and monthly all see rows.
	now := nowMs()
	nowT := madridTime(now)
	monthStr = fmt.Sprintf("%04d-%02d", nowT.Year(), int(nowT.Month()))

	lines := []string{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8"}
	stops := []string{"Pl. Santa Anna", "Parc Central", "Rodalies", "Hospital", "Cirera", "La Riera", "Cerdanyola", "Rocafonda"}
	delays := []float64{-2.0, -1.25, -0.5, 0.0, 1.0, 2.5, 3.5, 5.0, 7.5, 12.0}

	err := h.withTx(func() error {
		// 1. Mataró bus stop_visits & delay_logs
		for d := 0; d < days; d++ {
			dayBase := now - int64(d)*24*3600*1000
			// Pick daytime hours (8, 9, 13, 17, 18) plus a night hour (02) to test notNight filtering.
			for _, hr := range []int{2, 8, 9, 13, 17, 18} {
				lt := madridTime(dayBase)
				ts := float64(localTimeToUtcDate(lt.Year(), int(lt.Month())-1, lt.Day(), hr, 15, 0))
				if ts > float64(now)-60000 {
					continue
				}
				for li, lc := range lines {
					lineID := lc[1:]
					for si, st := range stops {
						del := delays[(d+hr+li+si)%len(delays)]
						isRT := 1.0
						if (d+li+si)%5 == 0 {
							isRT = 0.0
						}
						veh := fmt.Sprintf("26%02d", 50+li*2+(si%2))
						if includeVisits {
							var meas, agrees any
							method := ""
							if (d+si)%2 == 0 {
								method = "operator_trip"
								meas = del + 0.5*float64((li%3)-1)
								if (d+li)%3 == 0 {
									agrees = 1.0
								} else if (d+li)%3 == 1 {
									agrees = 0.0
								}
							}
							if _, err := h.run(
								`INSERT INTO stop_visits (agency_id, mode, vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, measured_delay_mins, measured_method, trip_agrees, sample_count, is_realtime, source)
								 VALUES ('mataro', 'bus', ?, ?, '0', ?, ?, ?, ?, ?, ?, ?, ?, ?, 'live')`,
								veh, lc, st, ts-20000, ts, del, meas, method, agrees, float64(1+(si%4)), isRT,
							); err != nil {
								return err
							}
						}
						if _, err := h.run(
							`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_id, stop_name, delay_mins, scheduled_time, is_realtime)
							 VALUES (?, ?, ?, ?, '0', 'Mataró Bus (Avanza)', 'mataro', ?, ?, ?, '10:00', ?)`,
							ts, veh, lineID, lc, fmt.Sprintf("S%d", si), st, del, isRT,
						); err != nil {
							return err
						}
					}
				}
			}
		}

		// 2. Phantom candidates in delay_logs across multiple vehicles (trip relinks + delay jumps + deadhead direction flips)
		baseT := float64(now) - 12*3600*1000
		for vIdx := 0; vIdx < 12; vIdx++ {
			veh := fmt.Sprintf("27%02d", vIdx)
			for ev := 0; ev < 4; ev++ {
				t0 := baseT + float64(ev)*35*60*1000
				// High delay followed by sudden drop (relink candidate)
				for step := 0; step < 3; step++ {
					if _, err := h.run(
						`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_id, stop_name, delay_mins, scheduled_time, is_realtime)
						 VALUES (?, ?, '1', 'L1', '0', 'Mataró Bus (Avanza)', 'mataro', 'S1', 'Pl. Santa Anna', ?, '10:00', 1)`,
						t0+float64(step)*60000, veh, 25.0,
					); err != nil {
						return err
					}
				}
				if _, err := h.run(
					`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_id, stop_name, delay_mins, scheduled_time, is_realtime)
					 VALUES (?, ?, '1', 'L1', '0', 'Mataró Bus (Avanza)', 'mataro', 'S2', 'Parc Central', 1.0, '10:05', 1)`,
					t0+4*60000, veh,
				); err != nil {
					return err
				}
				// Sudden impossible delay jump (+1 -> +24 in 1 minute)
				if _, err := h.run(
					`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_id, stop_name, delay_mins, scheduled_time, is_realtime)
					 VALUES (?, ?, '1', 'L1', '0', 'Mataró Bus (Avanza)', 'mataro', 'S3', 'Rodalies', 24.0, '10:06', 1)`,
					t0+5*60000, veh,
				); err != nil {
					return err
				}
				// Quick direction flip for deadhead candidate
				if _, err := h.run(
					`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_id, stop_name, delay_mins, scheduled_time, is_realtime)
					 VALUES (?, ?, '1', 'L1', '1', 'Mataró Bus (Avanza)', 'mataro', 'S4', 'Hospital', 2.0, '10:10', 1)`,
					t0+8*60000, veh,
				); err != nil {
					return err
				}
				if _, err := h.run(
					`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_id, stop_name, delay_mins, scheduled_time, is_realtime)
					 VALUES (?, ?, '1', 'L1', '0', 'Mataró Bus (Avanza)', 'mataro', 'S1', 'Pl. Santa Anna', 1.0, '10:15', 1)`,
					t0+12*60000, veh,
				); err != nil {
					return err
				}
			}
		}

		// 3. Rail stop_visits (renfe_rodalies + fgc) for getNetworkReport
		railOps := []struct {
			id    string
			lines []string
			stops []string
		}{
			{"renfe_rodalies", []string{"R1", "R2", "R3", "R4"}, []string{"Mataró", "Sants", "Clot", "Arc de Triomf", "Pl. Catalunya", "Badalona"}},
			{"fgc", []string{"S1", "S2", "L6", "L7"}, []string{"Pl. Catalunya", "Provença", "Sarrià", "Sant Cugat", "Sabadell"}},
		}
		railDays := days
		if railDays > 7 {
			railDays = 7
		}
		for _, ro := range railOps {
			for d := 0; d < railDays; d++ {
				for _, hr := range []int{7, 8, 9, 14, 18, 20} {
					lt := madridTime(now - int64(d)*24*3600*1000)
					ts := float64(localTimeToUtcDate(lt.Year(), int(lt.Month())-1, lt.Day(), hr, 20, 0))
					if ts > float64(now)-60000 {
						continue
					}
					for li, lc := range ro.lines {
						for si, st := range ro.stops {
							del := float64((d*3+hr+li*5+si*7)%25) - 2.0
							if _, err := h.run(
								`INSERT INTO stop_visits (agency_id, mode, vehicle_id, line_code, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source)
								 VALUES (?, 'rail', ?, ?, ?, ?, ?, ?, 1, 1, 'gtfsrt')`,
								ro.id, fmt.Sprintf("T-%s-%d-%d-%d", lc, d, hr, si), lc, st, ts, ts, del,
							); err != nil {
								return err
							}
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seedRichFixtureDB: %v", err)
	}
	sc = lineScope{since: float64(now) - 24*3600*1000, until: float64(now), lineWhereSQL: mataroScopeSQL}
	return monthStr, sc
}

// ---------------------------------------------------------------------------
// Golden-output equivalence tests
// ---------------------------------------------------------------------------

func TestReportConsolidationGoldenEquivalence(t *testing.T) {
	loadTestSchedules(t)

	t.Run("journalismReport_visits_and_comparison", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		seedRichFixtureDB(t, h, 3, true)
		catalog := []any{
			O("id", "1", "code", "L1", "name", "Línia 1", "color", "#e53935", "agency", "Mataró Bus"),
			O("id", "2", "code", "L2", "name", "Línia 2", "color", "#1e88e5", "agency", "Mataró Bus"),
			O("id", "3", "code", "L3", "name", "Línia 3", "color", "#43a047", "agency", "Mataró Bus"),
		}
		for _, hours := range []float64{24, 168} {
			want, err := legacyJournalismReport(h, hours, catalog)
			if err != nil {
				t.Fatalf("legacy journalism (%gh): %v", hours, err)
			}
			got, err := h.journalismReport(hours, catalog)
			if err != nil {
				t.Fatalf("new journalism (%gh): %v", hours, err)
			}
			if string(toJSON(want)) != string(toJSON(got)) {
				t.Fatalf("journalismReport(%gh) mismatch!\nWANT: %s\nGOT:  %s", hours, toJSON(want), toJSON(got))
			}
		}
	})

	t.Run("journalismReport_delay_logs_fallback", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		seedRichFixtureDB(t, h, 2, false)
		want, err := legacyJournalismReport(h, 48.0, nil)
		if err != nil {
			t.Fatalf("legacy journalism fallback: %v", err)
		}
		got, err := h.journalismReport(48.0, nil)
		if err != nil {
			t.Fatalf("new journalism fallback: %v", err)
		}
		if string(toJSON(want)) != string(toJSON(got)) {
			t.Fatalf("journalismReport fallback mismatch!\nWANT: %s\nGOT:  %s", toJSON(want), toJSON(got))
		}
	})

	t.Run("monthlyReport_visits_and_fallback", func(t *testing.T) {
		t.Parallel()
		for _, includeVisits := range []bool{true, false} {
			name := "visits"
			if !includeVisits {
				name = "delay_logs_fallback"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				h := newIsolatedTestHistoryDB(t)
				monthStr, _ := seedRichFixtureDB(t, h, 4, includeVisits)
				want, err := legacyMonthlyReport(h, monthStr)
				if err != nil {
					t.Fatalf("legacy monthly (%s): %v", name, err)
				}
				got, err := h.monthlyReport(monthStr)
				if err != nil {
					t.Fatalf("new monthly (%s): %v", name, err)
				}
				want.Set("generationTimestamp", "FIXED")
				got.Set("generationTimestamp", "FIXED")
				if string(toJSON(want)) != string(toJSON(got)) {
					t.Fatalf("monthlyReport(%s) mismatch!\nWANT: %s\nGOT:  %s", name, toJSON(want), toJSON(got))
				}
			})
		}
	})

	t.Run("getNetworkReport", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		seedRichFixtureDB(t, h, 3, true)
		sched := map[string][]int{"renfe_rodalies": {6, 7, 8, 9}, "fgc": {6, 7, 8}}
		for _, hours := range []float64{24, 168} {
			want, err := legacyNetworkReport(h, hours, nil, sched)
			if err != nil {
				t.Fatalf("legacy network (%gh): %v", hours, err)
			}
			got, err := h.getNetworkReport(hours, nil, sched)
			if err != nil {
				t.Fatalf("new network (%gh): %v", hours, err)
			}
			want.Set("generatedAt", 0.0)
			got.Set("generatedAt", 0.0)
			if string(toJSON(want)) != string(toJSON(got)) {
				t.Fatalf("getNetworkReport(%gh) mismatch!\nWANT: %s\nGOT:  %s", hours, toJSON(want), toJSON(got))
			}
		}
	})

	t.Run("findPhantomStretches", func(t *testing.T) {
		t.Parallel()
		h := newIsolatedTestHistoryDB(t)
		_, sc := seedRichFixtureDB(t, h, 2, true)
		want, err := legacyFindPhantomStretches(h, sc)
		if err != nil {
			t.Fatalf("legacy phantom: %v", err)
		}
		rdr, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader: %v", err)
		}
		got, err := rdr.findPhantomStretches(sc)
		rdr.close()
		if err != nil {
			t.Fatalf("new phantom: %v", err)
		}
		pack := func(p *phantomStretches) string {
			return string(toJSON(O(
				"relinks", objsToAny(p.relinks),
				"deadheads", objsToAny(p.deadheads),
				"jumps", objsToAny(p.jumps),
				"backs", objsToAny(p.backs),
				"windows", objsToAny(p.windows),
			)))
		}
		if pack(want) != pack(got) {
			t.Fatalf("findPhantomStretches mismatch!\nWANT: %s\nGOT:  %s", pack(want), pack(got))
		}
		if len(got.windows) == 0 {
			t.Fatalf("expected non-empty phantom windows in fixture")
		}
	})
}

// ---------------------------------------------------------------------------
// SQL statement count regression tests
// ---------------------------------------------------------------------------

func TestReportSQLStatementCountRegression(t *testing.T) {
	loadTestSchedules(t)
	h := newTestHistoryDB(t)
	monthStr, sc := seedRichFixtureDB(t, h, 3, true)

	// 1. journalismReport: 1 visit probe and 1 visit pass, 0 excluded_logs touches
	jStats := captureSQL(h, func() {
		if _, err := h.journalismReport(24.0, nil); err != nil {
			t.Fatalf("journalismReport: %v", err)
		}
	})
	// The hasVisits probe and the report's pass are the same statements.
	if jStats.stopVisitsScans != 2 {
		t.Errorf("journalismReport visit passes = %d, want 2 (probe and pass)", jStats.stopVisitsScans)
	}
	if jStats.excludedLogsTouch != 0 {
		t.Errorf("journalismReport touched temp.excluded_logs %d times when there are visits, want 0", jStats.excludedLogsTouch)
	}
	if jStats.excludedVisTouch != 0 {
		t.Errorf("journalismReport touched temp.excluded_visits %d times, want 0", jStats.excludedVisTouch)
	}

	// 2. monthlyReport: 1 visit probe and 1 visit pass, 0 excluded_logs and 0 excluded_visits touches
	mStats := captureSQL(h, func() {
		if _, err := h.monthlyReport(monthStr); err != nil {
			t.Fatalf("monthlyReport: %v", err)
		}
	})
	// The hasVisits probe and the report's pass are the same statements.
	if mStats.stopVisitsScans != 2 {
		t.Errorf("monthlyReport visit passes = %d, want 2 (probe and pass)", mStats.stopVisitsScans)
	}
	if mStats.excludedLogsTouch != 0 {
		t.Errorf("monthlyReport touched temp.excluded_logs %d times when there are visits, want 0", mStats.excludedLogsTouch)
	}
	if mStats.excludedVisTouch != 0 {
		t.Errorf("monthlyReport touched temp.excluded_visits %d times, want 0", mStats.excludedVisTouch)
	}

	// 3. getNetworkReport: exactly 1 stop_visits scan across all rail operators
	nStats := captureSQL(h, func() {
		if _, err := h.getNetworkReport(24.0, nil, nil); err != nil {
			t.Fatalf("getNetworkReport: %v", err)
		}
	})
	if nStats.stopVisitsScans != 1 {
		t.Errorf("getNetworkReport stop_visits scans = %d, want 1", nStats.stopVisitsScans)
	}

	// 4. findPhantomStretches: bounded batched vehicle queries vs legacy N+1
	legacyPStats := captureSQL(h, func() {
		if _, err := legacyFindPhantomStretches(h, sc); err != nil {
			t.Fatalf("legacyFindPhantomStretches: %v", err)
		}
	})
	newPStats := captureSQL(h, func() {
		rdr, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader: %v", err)
		}
		defer rdr.close()
		if _, err := rdr.findPhantomStretches(sc); err != nil {
			t.Fatalf("findPhantomStretches: %v", err)
		}
	})
	if legacyPStats.phantomBatches < 20 {
		t.Fatalf("expected legacy phantom detection to run >= 20 per-candidate queries, got %d", legacyPStats.phantomBatches)
	}
	if newPStats.phantomBatches > 2 {
		t.Errorf("findPhantomStretches batched sample queries = %d, want <= 2 (legacy ran %d)", newPStats.phantomBatches, legacyPStats.phantomBatches)
	}
}

// ---------------------------------------------------------------------------
// 30-day synthetic SQLite fixture benchmarks (before vs after)
// ---------------------------------------------------------------------------

func BenchmarkReportConsolidation30d(b *testing.B) {
	loadTestSchedules(b)
	b.Setenv("DB_PATH", filepath.Join(b.TempDir(), "bench30d.db"))
	h := newHistoryDB()
	if !h.init() {
		b.Fatal("HistoryDB init failed")
	}
	defer h.close()

	monthStr, sc := seedRichFixtureDB(b, h, 30, true)

	runBench := func(name string, fn func() error) {
		b.Run(name, func(b *testing.B) {
			var qCount int
			st := captureSQL(h, func() {
				if err := fn(); err != nil {
					b.Fatal(err)
				}
			})
			qCount = st.total
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := fn(); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(qCount), "sql_stmts/op")
			b.ReportMetric(float64(st.stopVisitsScans), "sv_scans/op")
		})
	}

	runBench("Journalism30d_Legacy", func() error { _, err := legacyJournalismReport(h, 720.0, nil); return err })
	runBench("Journalism30d_Consolidated", func() error { _, err := h.journalismReport(720.0, nil); return err })

	runBench("Monthly30d_Legacy", func() error { _, err := legacyMonthlyReport(h, monthStr); return err })
	runBench("Monthly30d_Consolidated", func() error { _, err := h.monthlyReport(monthStr); return err })

	runBench("Network7d_Legacy", func() error { _, err := legacyNetworkReport(h, 168.0, nil, nil); return err })
	runBench("Network7d_Consolidated", func() error { _, err := h.getNetworkReport(168.0, nil, nil); return err })

	runBench("Phantom_Legacy", func() error { _, err := legacyFindPhantomStretches(h, sc); return err })
	runBench("Phantom_Batched", func() error {
		rdr, err := h.acquireReader()
		if err != nil {
			return err
		}
		defer rdr.close()
		_, err = rdr.findPhantomStretches(sc)
		return err
	})
}

func legacyDelayMeasurementComparison(r *dbReader, cutoff float64, scopeSQL, serviceSQL string) (*Obj, error) {
	compWhere := `WHERE last_ts >= ? AND measured_method = 'operator_trip' AND measured_delay_mins IS NOT NULL AND ` + validDelaySQL + scopeSQL + serviceSQL
	ca := newCompAccumulator()
	err := r.each(`
              SELECT
                UPPER(line_code) as lineCode,
                madrid_hour(last_ts) as hour,
                COUNT(*) as comparedVisits,
                SUM(delay_mins) as operatorDelaySum,
                SUM(measured_delay_mins) as measuredDelaySum,
                SUM(measured_delay_mins - delay_mins) as biasSum,
                SUM(CASE WHEN ABS(delay_mins - measured_delay_mins) <= 1 THEN 1 ELSE 0 END) as agreedVisits,
                SUM(CASE WHEN trip_agrees IS NOT NULL THEN 1 ELSE 0 END) as tripCheckedVisits,
                SUM(CASE WHEN trip_agrees = 1 THEN 1 ELSE 0 END) as tripConfirmedVisits
              FROM stop_visits `+compWhere+`
              GROUP BY UPPER(line_code), madrid_hour(last_ts)
            `, []any{cutoff}, func(_ []string, vals []any) bool {
		ca.add(vals[0], vals[1],
			jsNumber(or(vals[2], 0.0)), jsNumber(or(vals[3], 0.0)), jsNumber(or(vals[4], 0.0)),
			jsNumber(or(vals[5], 0.0)), jsNumber(or(vals[6], 0.0)), jsNumber(or(vals[7], 0.0)),
			jsNumber(or(vals[8], 0.0)))
		return true
	})
	if err != nil {
		return nil, err
	}
	return ca.build()
}
