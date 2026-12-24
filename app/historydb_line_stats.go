package main

// Port of src/historyDb.js: getLineDelayStats.

import (
	"context"
	"errors"
	"log"
	"math"
	"regexp"
	"strings"
)

var reHyphenWS = jsRe(`[-_\s]`)
var reUpToUnderscore = regexp.MustCompile(`^.*_`)

func pctOf(n, total any) float64 { return jsRound(jsNumber(n) / jsNumber(total) * 100) }

func clampPct(n, total any) float64 {
	return math.Max(0, math.Min(100, pctOf(n, total)))
}

type lineStatsCandidates struct {
	codeWithL       string
	visitLineCodes  []string
	logLineCodes    []string
	logLineIDs      []string
	hourlyLineCodes []string
}

func uniqueNonEmptyStrings(vals ...string) []string {
	seen := make(map[string]struct{}, len(vals))
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func buildLineStatsCandidates(lineCode, lineID any) lineStatsCandidates {
	raw := jsTrim(jsString(or(lineCode, "")))
	codeUpper := jsUpper(raw)
	codeNoHyphen := reHyphenWS.ReplaceAllLiteralString(codeUpper, "")
	codeWithL, codeWithoutL := "L"+codeUpper, codeUpper
	if strings.HasPrefix(codeUpper, "L") {
		codeWithL, codeWithoutL = codeUpper, codeUpper[1:]
	}
	noHyphenWithL, noHyphenWithoutL := "", ""
	if codeNoHyphen != "" {
		if strings.HasPrefix(codeNoHyphen, "L") {
			noHyphenWithL, noHyphenWithoutL = codeNoHyphen, codeNoHyphen[1:]
		} else {
			noHyphenWithL, noHyphenWithoutL = "L"+codeNoHyphen, codeNoHyphen
		}
	}
	rawID := ""
	idUpper := codeUpper
	if truthy(lineID) {
		rawID = jsTrim(jsString(lineID))
		idUpper = jsUpper(rawID)
	}
	idClean := reUpToUnderscore.ReplaceAllLiteralString(strings.Replace(idUpper, "CAT_GEN_", "", 1), "")
	visitCodes := uniqueNonEmptyStrings(codeUpper, codeNoHyphen, codeWithL, codeWithoutL, noHyphenWithL, noHyphenWithoutL)
	logCodes := uniqueNonEmptyStrings(append(append([]string{}, visitCodes...), idClean)...)
	logIDs := uniqueNonEmptyStrings(idUpper, codeUpper, rawID)
	hourlyCodes := uniqueNonEmptyStrings(codeUpper, codeNoHyphen, codeWithL, noHyphenWithL)
	return lineStatsCandidates{
		codeWithL:       codeWithL,
		visitLineCodes:  visitCodes,
		logLineCodes:    logCodes,
		logLineIDs:      logIDs,
		hourlyLineCodes: hourlyCodes,
	}
}

type lineDelayStatsRawSpec struct {
	src              string
	totalSamplesExpr string
	table            string
	filterCol        string
	tsCol            string
	extraFilter      string
}

func lineDelayStatsRawQuery(spec lineDelayStatsRawSpec, values []string, cutoff, until float64) (string, []any) {
	sql := `
        SELECT
          '` + spec.src + `' as src,
          COUNT(*) as totalVisits,
          ` + spec.totalSamplesExpr + ` as totalSamples,
          AVG(delay_mins) as avgDelayMins,
          MAX(delay_mins) as maxDelayMins,
          SUM(CASE WHEN ` + onTimeSQL + ` THEN 1 ELSE 0 END) as onTimeCount,
          SUM(CASE WHEN ` + earlySQL + ` THEN 1 ELSE 0 END) as earlyCount,
          SUM(CASE WHEN ` + lateSQL + ` THEN 1 ELSE 0 END) as lateCount,
          SUM(CASE WHEN delay_mins > 3 AND delay_mins < 5 THEN 1 ELSE 0 END) as moderateLateCount,
          SUM(CASE WHEN ` + severeLateSQL + ` THEN 1 ELSE 0 END) as severeLateCount,
          0 as legacyHours
        FROM ` + spec.table + `
        WHERE ` + spec.filterCol + ` IN (` + sqlPlaceholders(len(values)) + `) AND ` + spec.tsCol + ` >= ? AND ` + spec.tsCol + ` <= ? AND ` + validDelaySQL + spec.extraFilter + `
        HAVING COUNT(*) > 0`
	args := append(stringsToAny(values), cutoff, until)
	return sql, args
}

func lineDelayStatsStopVisitsQuery(codes []string, cutoff, until float64, serviceVisits string) (string, []any) {
	return lineDelayStatsRawQuery(lineDelayStatsRawSpec{
		src:              "stop_visits",
		totalSamplesExpr: "SUM(sample_count)",
		table:            "stop_visits",
		filterCol:        "line_code",
		tsCol:            "last_ts",
		extraFilter:      mataroAgencySQL + serviceVisits,
	}, codes, cutoff, until)
}

func lineDelayStatsDelayLogsByCodeQuery(codes []string, cutoff, until float64, serviceLogs string) (string, []any) {
	return lineDelayStatsRawQuery(lineDelayStatsRawSpec{
		src:              "delay_logs",
		totalSamplesExpr: "COUNT(*)",
		table:            "delay_logs",
		filterCol:        "line_code",
		tsCol:            "timestamp",
		extraFilter:      mataroAgencySQL + serviceLogs,
	}, codes, cutoff, until)
}

func lineDelayStatsDelayLogsByIDQuery(ids []string, cutoff, until float64, serviceLogs string) (string, []any) {
	return lineDelayStatsRawQuery(lineDelayStatsRawSpec{
		src:              "delay_logs",
		totalSamplesExpr: "COUNT(*)",
		table:            "delay_logs",
		filterCol:        "line_id",
		tsCol:            "timestamp",
		extraFilter:      mataroAgencySQL + serviceLogs,
	}, ids, cutoff, until)
}

func lineDelayStatsHourlyVisitsQuery(codes []string, cutoff float64) (string, []any) {
	cutoffHour, _ := railHourCutoff(cutoff)
	sql := `
        SELECT
          'hourly_visits' as src,
          SUM(visit_count) as totalVisits,
          SUM(sample_count) as totalSamples,
          -- Weighted by volume: a plain AVG of hourly averages counts an hour
          -- with one visit as much as an hour with two hundred.
          SUM(delay_sum) * 1.0 / NULLIF(SUM(visit_count), 0) as avgDelayMins,
          MAX(max_delay_mins) as maxDelayMins,
          SUM(on_time_count) as onTimeCount,
          SUM(early_count) as earlyCount,
          SUM(late_count) as lateCount,
          NULL as moderateLateCount,
          NULL as severeLateCount,
          0 as legacyHours
        FROM hourly_line_visit_stats
        WHERE agency_id = ? AND line_code IN (` + sqlPlaceholders(len(codes)) + `) AND date_hour >= ? AND timestamp >= ?
        HAVING SUM(visit_count) > 0`
	args := make([]any, 0, len(codes)+3)
	args = append(args, mataroAgency.ID)
	args = append(args, stringsToAny(codes)...)
	args = append(args, cutoffHour, cutoff)
	return sql, args
}

func lineDelayStatsHourlyLogsQuery(codes []string, cutoff float64) (string, []any) {
	cutoffHour, _ := railHourCutoff(cutoff)
	sql := `
        SELECT
          'hourly_logs' as src,
          SUM(sample_count) as totalVisits,
          SUM(sample_count) as totalSamples,
          SUM(COALESCE(delay_sum, avg_delay_mins * sample_count)) * 1.0 / NULLIF(SUM(sample_count), 0) as avgDelayMins,
          MAX(max_delay_mins) as maxDelayMins,
          SUM(on_time_count) as onTimeCount,
          SUM(early_count) as earlyCount,
          SUM(late_count) as lateCount,
          NULL as moderateLateCount,
          NULL as severeLateCount,
          SUM(CASE WHEN early_count IS NULL OR delay_sum IS NULL THEN 1 ELSE 0 END) as legacyHours
        FROM hourly_line_stats
        WHERE agency_id = ? AND line_code IN (` + sqlPlaceholders(len(codes)) + `) AND date_hour >= ? AND timestamp >= ?
        HAVING SUM(sample_count) > 0`
	args := make([]any, 0, len(codes)+3)
	args = append(args, mataroAgency.ID)
	args = append(args, stringsToAny(codes)...)
	args = append(args, cutoffHour, cutoff)
	return sql, args
}

func (h *HistoryDB) getLineDelayStatsCtx(ctx context.Context, lineCode, hoursBack, lineID any) (*Obj, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if isUndef(hoursBack) {
		hoursBack = 24.0
	}
	if isUndef(lineID) {
		lineID = nil
	}
	if !h.ensureOpen() {
		return noLineStatsDB(), nil
	}
	res, err := func() (*Obj, error) {
		now := float64(nowMs())
		cutoff := now - jsNumber(hoursBack)*3600*1000
		until := now
		cand := buildLineStatsCandidates(lineCode, lineID)
		r, err := h.acquireReaderCtx(ctx)
		if err != nil {
			return nil, err
		}
		defer r.close()
		var row *Obj
		if err := r.withDeferredTx(func() error {
			var idx *anomalyIndex
			if len(cand.visitLineCodes) > 0 || len(cand.logLineCodes) > 0 || len(cand.logLineIDs) > 0 {
				var err error
				idx, err = r.prepareRelinkIndex(serviceFilterOpts{
					since:     cutoff,
					until:     until,
					lineCodes: cand.logLineCodes,
					lineIDs:   cand.logLineIDs,
				})
				if err != nil {
					return err
				}
			}
			if len(cand.visitLineCodes) > 0 {
				var err error
				row, err = r.scanLineDelayStatsVisits(cand.visitLineCodes, cutoff, until, idx)
				if err != nil {
					return err
				}
			}
			if row == nil && len(cand.logLineCodes) > 0 {
				var err error
				row, err = r.scanLineDelayStatsLogs("line_code", cand.logLineCodes, cutoff, until, idx)
				if err != nil {
					return err
				}
			}
			if row == nil && len(cand.logLineIDs) > 0 {
				var err error
				row, err = r.scanLineDelayStatsLogs("line_id", cand.logLineIDs, cutoff, until, idx)
				if err != nil {
					return err
				}
			}
			if row == nil && len(cand.hourlyLineCodes) > 0 {
				q, args := lineDelayStatsHourlyVisitsQuery(cand.hourlyLineCodes, cutoff)
				row, err = r.get(q, args...)
				if err != nil {
					return err
				}
			}
			if row == nil && len(cand.hourlyLineCodes) > 0 {
				q, args := lineDelayStatsHourlyLogsQuery(cand.hourlyLineCodes, cutoff)
				row, err = r.get(q, args...)
				if err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if row == nil {
			return noLineStatsDB(), nil
		}
		switch row.Str("src") {
		case "stop_visits":
			total := row.Get("totalVisits")
			return O(
				"totalVisits", total,
				"totalSamples", or(row.Get("totalSamples"), total),
				"sampleCount", or(row.Get("totalSamples"), total),
				"avgDelayMins", jsRound(jsNumber(or(row.Get("avgDelayMins"), 0.0))*10)/10,
				"maxDelayMins", or(row.Get("maxDelayMins"), 0.0),
				"onTimePct", pctOf(row.Get("onTimeCount"), total),
				"earlyPct", pctOf(row.Get("earlyCount"), total),
				"latePct", pctOf(row.Get("lateCount"), total),
				"moderateLatePct", pctOf(row.Get("moderateLateCount"), total),
				"severeLatePct", pctOf(row.Get("severeLateCount"), total),
				"severitySplitMeasured", true,
			), nil
		case "delay_logs":
			total := row.Get("totalSamples")
			return O(
				"totalVisits", total,
				"totalSamples", total,
				"sampleCount", total,
				"avgDelayMins", jsRound(jsNumber(or(row.Get("avgDelayMins"), 0.0))*10)/10,
				"maxDelayMins", or(row.Get("maxDelayMins"), 0.0),
				"onTimePct", pctOf(row.Get("onTimeCount"), total),
				"earlyPct", pctOf(row.Get("earlyCount"), total),
				"latePct", pctOf(row.Get("lateCount"), total),
				"moderateLatePct", pctOf(row.Get("moderateLateCount"), total),
				"severeLatePct", pctOf(row.Get("severeLateCount"), total),
				"severitySplitMeasured", true,
			), nil
		case "hourly_visits":
			total := row.Get("totalVisits")
			return O(
				"totalVisits", total,
				"totalSamples", or(row.Get("totalSamples"), total),
				"sampleCount", or(row.Get("totalSamples"), total),
				"avgDelayMins", jsRound(jsNumber(or(row.Get("avgDelayMins"), 0.0))*10)/10,
				"maxDelayMins", or(row.Get("maxDelayMins"), 0.0),
				"onTimePct", clampPct(row.Get("onTimeCount"), total),
				"earlyPct", clampPct(row.Get("earlyCount"), total),
				"latePct", clampPct(row.Get("lateCount"), total),
				"moderateLatePct", nil,
				"severeLatePct", nil,
				"severitySplitMeasured", false,
				"severitySplitNote", "hourly rollups keep a single late bucket (> 3 min)",
			), nil
		case "hourly_logs":
			total := row.Get("totalSamples")
			split := !truthy(row.Get("legacyHours"))
			var onTime, early any
			note := "rolled-up hours before early buses were counted apart: on-time and early cannot be separated"
			if split {
				onTime = clampPct(row.Get("onTimeCount"), total)
				early = clampPct(or(row.Get("earlyCount"), 0.0), total)
				note = ""
			}
			return O(
				"totalVisits", total,
				"totalSamples", total,
				"sampleCount", total,
				"avgDelayMins", jsRound(jsNumber(or(row.Get("avgDelayMins"), 0.0))*10)/10,
				"maxDelayMins", or(row.Get("maxDelayMins"), 0.0),
				"onTimePct", onTime,
				"earlyPct", early,
				"latePct", clampPct(row.Get("lateCount"), total),
				"moderateLatePct", nil,
				"severeLatePct", nil,
				"severitySplitMeasured", false,
				"severitySplitNote", `hourly_line_stats keeps a single "late > 3 min" bucket, so the moderate/severe split cannot be measured for rolled-up hours`,
				"earlySplitNote", note,
			), nil
		}
		return noLineStatsDB(), nil
	}()
	if err != nil {
		if isCtxErr(err) {
			return nil, err
		}
		log.Printf("[HistoryDB] getLineDelayStats error: %s", err.Error())
		return nil, errors.New("Line statistics query failed")
	}
	return res, nil
}
