package main

import (
	"database/sql"
)

const phantomLookbackMs = 3 * 3600 * 1000

// filterEpisodesSince retains only phantom episodes overlapping [cutoff, now].
func filterEpisodesSince(episodes []*Obj, toKey string, cutoff float64) []*Obj {
	var out []*Obj
	for _, ep := range episodes {
		if ep.Num(toKey) >= cutoff {
			out = append(out, ep)
		}
	}
	return out
}

type lineScope struct {
	since, until float64
	lineWhereSQL string
	lineParams   []any
}

func (s lineScope) args(extra ...any) []any {
	out := []any{s.since, s.until}
	out = append(out, s.lineParams...)
	return append(out, extra...)
}

// hhmm is timeEngine.formatTimeToTimezone(v, 'Europe/Madrid').
func hhmm(v any) string {
	if !truthy(v) {
		return "--:--"
	}
	d := newDate(v)
	return formatTimeToTimezone(d.ms(), d.Valid())
}

func numScanToAny(n numScan) any {
	if n.valid {
		return boxNumber(n.f)
	}
	return nil
}

func (h *incidentTopKHeap) wouldAccept(delay, ts float64, seq int) bool {
	if h.maxCap <= 0 {
		return false
	}
	if len(h.items) < h.maxCap {
		return true
	}
	w := h.items[0]
	if delay != w.delay {
		return delay > w.delay
	}
	if ts != w.ts {
		return ts > w.ts
	}
	return seq < w.seq
}

func scanVehicleSampleChunk(rdr *dbReader, q string, args []any, chunk []mergedVehicleRange, needSchedTime bool, budgetRemaining int) (int, bool, error) {
	rows, cancel, err := rdr.queryRows(q, args...)
	if err != nil {
		return 0, false, err
	}
	defer cancel()
	defer rows.Close()

	var (
		idxVal, delayVal, tsVal             numScan
		vehNS, lineNS, dirNS, stopNS, schNS sql.NullString
		scanned                             int
	)
	for rows.Next() {
		if needSchedTime {
			err = rows.Scan(&idxVal, &vehNS, &lineNS, &dirNS, &delayVal, &tsVal, &stopNS, &schNS)
		} else {
			err = rows.Scan(&idxVal, &vehNS, &lineNS, &dirNS, &delayVal, &tsVal, &stopNS)
		}
		if err != nil {
			return 0, false, err
		}
		idx := int(idxVal.f)
		if idx < 0 || idx >= len(chunk) {
			continue
		}
		if budgetRemaining >= 0 && scanned >= budgetRemaining {
			// Discard the partially scanned range and stop preloading further ranges.
			chunk[idx].rows = nil
			return idx, true, nil
		}
		scanned++
		chunk[idx].rows = append(chunk[idx].rows, vehicleSample{
			vehicleID:     vehNS.String,
			lineCode:      lineNS.String,
			direction:     dirNS.String,
			delayMins:     delayVal.f,
			timestamp:     tsVal.f,
			stopName:      stopNS.String,
			scheduledTime: schNS.String,
			hasSchedTime:  needSchedTime,
		})
	}
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	return len(chunk), false, nil
}

type relinkDropCand struct {
	vehicleID string
	timestamp float64
}

type deadheadChangeCand struct {
	vehicleID string
	lineCode  string
	direction string
	timestamp float64
}

type delayJumpRiseCand struct {
	vehicleID string
	prevTs    float64
}

func (r *dbReader) scanTripRelinkCandidates(sc lineScope) ([]relinkDropCand, error) {
	rows, cancel, err := r.queryRows(`
      SELECT vehicleId, timestamp FROM (`+delayLogsLagSubquerySQL(sc.lineWhereSQL)+`
      )
      WHERE prevDelay - delayMins >= ? AND timestamp - prevTs <= ?
        AND lineCode = prevLine AND direction <> '' AND direction = prevDirection
      ORDER BY vehicleId, timestamp
    `, sc.args(relinkDropMins, relinkWindowMs)...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		out   []relinkDropCand
		vehNS sql.NullString
		tsVal numScan
	)
	for rows.Next() {
		if err := rows.Scan(&vehNS, &tsVal); err != nil {
			return nil, err
		}
		out = append(out, relinkDropCand{vehicleID: vehNS.String, timestamp: tsVal.f})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *dbReader) scanDeadheadReturnCandidates(sc lineScope) ([]deadheadChangeCand, error) {
	rows, cancel, err := r.queryRows(`
      SELECT vehicleId, lineCode, direction, timestamp FROM (
        SELECT vehicle_id AS vehicleId, UPPER(line_code) AS lineCode, direction, timestamp,
          LAG(direction) OVER w AS prevDirection,
          LAG(UPPER(line_code)) OVER w AS prevLine
        FROM delay_logs
        WHERE vehicle_id <> '' AND timestamp >= ? AND timestamp <= ?`+sc.lineWhereSQL+` AND `+validDelaySQL+`
        WINDOW w AS (PARTITION BY vehicle_id ORDER BY timestamp)
      )
      WHERE direction <> '' AND prevDirection <> '' AND direction <> prevDirection AND lineCode = prevLine
      ORDER BY vehicleId, timestamp
    `, sc.args()...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		out                 []deadheadChangeCand
		vehNS, lineNS, dirS sql.NullString
		tsVal               numScan
	)
	for rows.Next() {
		if err := rows.Scan(&vehNS, &lineNS, &dirS, &tsVal); err != nil {
			return nil, err
		}
		out = append(out, deadheadChangeCand{
			vehicleID: vehNS.String,
			lineCode:  lineNS.String,
			direction: dirS.String,
			timestamp: tsVal.f,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *dbReader) scanDelayJumpCandidates(sc lineScope) ([]delayJumpRiseCand, error) {
	rows, cancel, err := r.queryRows(`
      SELECT vehicleId, prevTs FROM (
        SELECT vehicle_id AS vehicleId, UPPER(line_code) AS lineCode, timestamp, delay_mins AS delayMins,
          LAG(delay_mins) OVER w AS prevDelay,
          LAG(timestamp) OVER w AS prevTs,
          LAG(UPPER(line_code)) OVER w AS prevLine
        FROM delay_logs
        WHERE vehicle_id <> '' AND timestamp >= ? AND timestamp <= ?`+sc.lineWhereSQL+` AND `+validDelaySQL+`
        WINDOW w AS (PARTITION BY vehicle_id ORDER BY timestamp)
      )
      WHERE lineCode = prevLine AND prevDelay >= ? AND delayMins - prevDelay >= ?
        AND timestamp - prevTs <= ? AND (delayMins - prevDelay) * 60000 > (timestamp - prevTs) + ?
      ORDER BY vehicleId, timestamp
    `, sc.args(jumpFromMinMins, jumpMinMins, jumpMaxGapMs, jumpSlackMins*60000)...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		out      []delayJumpRiseCand
		vehNS    sql.NullString
		prevTsNs numScan
	)
	for rows.Next() {
		if err := rows.Scan(&vehNS, &prevTsNs); err != nil {
			return nil, err
		}
		out = append(out, delayJumpRiseCand{vehicleID: vehNS.String, prevTs: prevTsNs.f})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func qualifyingDeadheadPairsTyped(changes []deadheadChangeCand, tripMinutes func(lineCode, direction string) any) []deadheadPair {
	var pairs []deadheadPair
	for i := 1; i < len(changes); i++ {
		out, back := changes[i-1], changes[i]
		if out.vehicleID != back.vehicleID || out.lineCode != back.lineCode {
			continue
		}
		tm := tripMinutes(out.lineCode, out.direction)
		if !truthy(tm) || back.timestamp-out.timestamp >= dhSpeedFactor*jsNumber(tm)*60000 {
			continue
		}
		pairs = append(pairs, deadheadPair{
			vehicleID: out.vehicleID,
			outTs:     out.timestamp,
			fromTs:    out.timestamp - 3*3600*1000,
			toTs:      back.timestamp + 45*60*1000,
		})
	}
	return pairs
}

// isVisitRowExcluded mirrors populateExcludedTable for a single stop_visits row
// scanned into sql.NullString/numScan values.
func isVisitRowExcluded(idx *anomalyIndex, vehicleID, lineCode, stopName sql.NullString, firstTs, lastTs, delay numScan) bool {
	if vehicleID.Valid && lineCode.Valid && firstTs.valid {
		if idx.hasOverlapping(vehicleID.String, lineCode.String, firstTs.f, lastTs.f) {
			return true
		}
	}
	var lineCodeAny any
	if lineCode.Valid {
		lineCodeAny = lineCode.String
	}
	return isTelemetryAnomalyValues(lastTs.valid && truthyNum(lastTs.f), lastTs.f, delay.f, stopName.String, lineCodeAny)
}

// isLogRowExcluded mirrors populateExcludedTable for a single delay_logs row
// scanned into sql.NullString/numScan values.
func isLogRowExcluded(idx *anomalyIndex, vehicleID, lineCode, stopName sql.NullString, ts, delay numScan) bool {
	if vehicleID.Valid && lineCode.Valid {
		if idx.hasCovering(vehicleID.String, lineCode.String, ts.f) {
			return true
		}
	}
	var lineCodeAny any
	if lineCode.Valid {
		lineCodeAny = lineCode.String
	}
	return isTelemetryAnomalyValues(ts.valid && truthyNum(ts.f), ts.f, delay.f, stopName.String, lineCodeAny)
}
