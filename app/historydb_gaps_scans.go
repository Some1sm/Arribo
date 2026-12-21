package main

import "database/sql"

// Line delay-stat scans (stop_visits / delay_logs) used by getLineDelayStatsCtx.

func lineDelayStatsStopVisitsScanQuery(codes []string, cutoff, until float64) (string, []any) {
	q := `
        SELECT
          vehicle_id,
          line_code,
          stop_name,
          first_ts,
          last_ts,
          delay_mins,
          sample_count
        FROM stop_visits
        WHERE line_code IN (` + sqlPlaceholders(len(codes)) + `) AND last_ts >= ? AND last_ts <= ? AND ` + validDelaySQL + mataroAgencySQL
	args := append(stringsToAny(codes), cutoff, until)
	return q, args
}

func lineDelayStatsDelayLogsScanQuery(filterCol string, values []string, cutoff, until float64) (string, []any) {
	q := `
        SELECT
          vehicle_id,
          line_code,
          stop_name,
          timestamp,
          delay_mins
        FROM delay_logs
        WHERE ` + filterCol + ` IN (` + sqlPlaceholders(len(values)) + `) AND timestamp >= ? AND timestamp <= ? AND ` + validDelaySQL + mataroAgencySQL
	args := append(stringsToAny(values), cutoff, until)
	return q, args
}

func (r *dbReader) scanLineDelayStatsVisits(codes []string, cutoff, until float64, idx *anomalyIndex) (*Obj, error) {
	q, args := lineDelayStatsStopVisitsScanQuery(codes, cutoff, until)
	rows, cancel, err := r.queryRows(q, args...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		vehicleID, lineCode, stopName             sql.NullString
		firstTs, lastTs, delayVal, sampleCountVal numScan
		cnt, delaySum, maxDelay                   float64
		sampleSum                                 float64
		hasMax, hasSampleSum                      bool
		onTime, early, late, moderateLate, severe float64
	)
	for rows.Next() {
		if err := rows.Scan(&vehicleID, &lineCode, &stopName, &firstTs, &lastTs, &delayVal, &sampleCountVal); err != nil {
			return nil, err
		}
		if isVisitRowExcluded(idx, vehicleID, lineCode, stopName, firstTs, lastTs, delayVal) {
			continue
		}
		cnt++
		if sampleCountVal.valid {
			sampleSum += sampleCountVal.f
			hasSampleSum = true
		}
		d := delayVal.f
		delaySum += d
		if delayVal.valid && (!hasMax || d > maxDelay) {
			maxDelay = d
			hasMax = true
		}
		ot, ea, la, sv := classifyPunctuality(d)
		onTime += ot
		early += ea
		late += la
		severe += sv
		if la > 0 && sv == 0 {
			moderateLate++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if cnt == 0 {
		return nil, nil
	}
	var totalSamples any
	if hasSampleSum {
		totalSamples = sampleSum
	}
	var maxDelayAny any
	if hasMax {
		maxDelayAny = maxDelay
	}
	return O(
		"src", "stop_visits",
		"totalVisits", cnt,
		"totalSamples", totalSamples,
		"avgDelayMins", delaySum/cnt,
		"maxDelayMins", maxDelayAny,
		"onTimeCount", onTime,
		"earlyCount", early,
		"lateCount", late,
		"moderateLateCount", moderateLate,
		"severeLateCount", severe,
		"legacyHours", 0.0,
	), nil
}

func (r *dbReader) scanLineDelayStatsLogs(filterCol string, values []string, cutoff, until float64, idx *anomalyIndex) (*Obj, error) {
	q, args := lineDelayStatsDelayLogsScanQuery(filterCol, values, cutoff, until)
	rows, cancel, err := r.queryRows(q, args...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		vehicleID, lineCode, stopName             sql.NullString
		tsVal, delayVal                           numScan
		cnt, delaySum, maxDelay                   float64
		hasMax                                    bool
		onTime, early, late, moderateLate, severe float64
	)
	for rows.Next() {
		if err := rows.Scan(&vehicleID, &lineCode, &stopName, &tsVal, &delayVal); err != nil {
			return nil, err
		}
		if isLogRowExcluded(idx, vehicleID, lineCode, stopName, tsVal, delayVal) {
			continue
		}
		cnt++
		d := delayVal.f
		delaySum += d
		if delayVal.valid && (!hasMax || d > maxDelay) {
			maxDelay = d
			hasMax = true
		}
		ot, ea, la, sv := classifyPunctuality(d)
		onTime += ot
		early += ea
		late += la
		severe += sv
		if la > 0 && sv == 0 {
			moderateLate++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if cnt == 0 {
		return nil, nil
	}
	var maxDelayAny any
	if hasMax {
		maxDelayAny = maxDelay
	}
	return O(
		"src", "delay_logs",
		"totalVisits", cnt,
		"totalSamples", cnt,
		"avgDelayMins", delaySum/cnt,
		"maxDelayMins", maxDelayAny,
		"onTimeCount", onTime,
		"earlyCount", early,
		"lateCount", late,
		"moderateLateCount", moderateLate,
		"severeLateCount", severe,
		"legacyHours", 0.0,
	), nil
}
