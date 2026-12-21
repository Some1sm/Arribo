package main

import (
	"database/sql"
	"strings"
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

func qualifyingDeadheadPairsTyped(changes []deadheadChangeCand) []deadheadPair {
	var pairs []deadheadPair
	for i := 1; i < len(changes); i++ {
		out, back := changes[i-1], changes[i]
		if out.vehicleID != back.vehicleID || out.lineCode != back.lineCode {
			continue
		}
		tm := scheduleTripMinutes(out.lineCode, out.direction)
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

func (r *dbReader) insertExcludedBatch(tempName string, chunk []int64) error {
	var qb strings.Builder
	qb.WriteString("INSERT INTO temp.")
	qb.WriteString(tempName)
	qb.WriteString(" (id) VALUES ")
	args := make([]any, len(chunk))
	for i, id := range chunk {
		if i > 0 {
			qb.WriteByte(',')
		}
		qb.WriteString("(?)")
		args[i] = id
	}
	return r.exec(qb.String(), args...)
}

func (r *dbReader) insertExcludedIDs(tempName string, ids []int64) error {
	r.usedTemp = true
	r.clearExcludedGen(tempName)
	if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS " + tempName + " (id INTEGER PRIMARY KEY)"); err != nil {
		return err
	}
	if err := r.exec("DELETE FROM temp." + tempName); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	return r.withDeferredTx(func() error {
		for start := 0; start < len(ids); start += csvFilterInsertBatchSize {
			end := start + csvFilterInsertBatchSize
			if end > len(ids) {
				end = len(ids)
			}
			if err := r.insertExcludedBatch(tempName, ids[start:end]); err != nil {
				return err
			}
		}
		return nil
	})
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

func (r *dbReader) populateExcludedTable(tempName, table, tsCol, filterSQL string, args []any, isVisits bool, idx *anomalyIndex, maxRetainIDs int) ([]int64, bool, error) {
	var q string
	if isVisits {
		q = `SELECT id, vehicle_id, line_code, first_ts, last_ts, delay_mins, stop_name FROM ` + table +
			` WHERE ` + tsCol + ` >= ? AND ` + tsCol + ` <= ?` + filterSQL
	} else {
		q = `SELECT id, vehicle_id, line_code, timestamp, delay_mins, stop_name FROM ` + table +
			` WHERE ` + tsCol + ` >= ? AND ` + tsCol + ` <= ?` + filterSQL
	}
	var (
		retained  []int64
		overLimit bool
	)
	err := r.withDeferredTx(func() error {
		r.usedTemp = true
		r.clearExcludedGen(tempName)
		if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS " + tempName + " (id INTEGER PRIMARY KEY)"); err != nil {
			return err
		}
		if err := r.exec("DELETE FROM temp." + tempName); err != nil {
			return err
		}
		rows, cancel, err := r.queryRows(q, args...)
		if err != nil {
			return err
		}
		defer cancel()
		defer rows.Close()
		var (
			batch                                  = make([]int64, 0, csvFilterInsertBatchSize)
			retain                                 = maxRetainIDs > 0
			excludedCount                          int
			idVal                                  int64
			vehNS, lineNS, stopNS, lastLineNS      sql.NullString
			firstTsVal, lastTsVal, tsVal, delayVal numScan
			lastLineAny                            any
			lineCacheInit                          bool
		)
		for rows.Next() {
			if isVisits {
				err = rows.Scan(&idVal, &vehNS, &lineNS, &firstTsVal, &lastTsVal, &delayVal, &stopNS)
			} else {
				err = rows.Scan(&idVal, &vehNS, &lineNS, &tsVal, &delayVal, &stopNS)
			}
			if err != nil {
				return err
			}
			if !lineCacheInit || lineNS != lastLineNS {
				lastLineNS, lastLineAny, lineCacheInit = lineNS, nullStrToAny(lineNS), true
			}
			excluded := false
			if isVisits {
				if vehNS.Valid && lineNS.Valid && firstTsVal.valid {
					excluded = idx.hasOverlapping(vehNS.String, lineNS.String, firstTsVal.f, lastTsVal.f)
				}
				if !excluded {
					excluded = isTelemetryAnomalyValues(lastTsVal.valid && truthyNum(lastTsVal.f), lastTsVal.f, delayVal.f, stopNS.String, lastLineAny)
				}
			} else {
				if vehNS.Valid && lineNS.Valid {
					excluded = idx.hasCovering(vehNS.String, lineNS.String, tsVal.f)
				}
				if !excluded {
					excluded = isTelemetryAnomalyValues(tsVal.valid && truthyNum(tsVal.f), tsVal.f, delayVal.f, stopNS.String, lastLineAny)
				}
			}
			if !excluded {
				continue
			}
			excludedCount++
			if retain {
				if excludedCount <= maxRetainIDs {
					retained = append(retained, idVal)
				} else {
					retained = nil
					retain = false
					overLimit = true
				}
			}
			batch = append(batch, idVal)
			if len(batch) >= csvFilterInsertBatchSize {
				if err := r.insertExcludedBatch(tempName, batch); err != nil {
					return err
				}
				batch = batch[:0]
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) > 0 {
			if err := r.insertExcludedBatch(tempName, batch); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return retained, overLimit, nil
}

func scanDelayIncidentClusterRows(rdr *dbReader, sqlWhere string, baseParams []any, capHint int) ([]incRow, error) {
	rows, cancel, err := rdr.queryRows(`
        SELECT `+incidentColumns+`
        FROM delay_logs
        WHERE `+sqlWhere+`
        ORDER BY timestamp DESC
        LIMIT 30001
      `, baseParams...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	// Intern only low-cardinality text columns (vehicle, line, agency, stop,
	// direction, hour) and never high-cardinality formattedDate timestamps.
	intern := map[string]any{}
	internStr := func(ns sql.NullString) any {
		if !ns.Valid {
			return nil
		}
		if v, ok := intern[ns.String]; ok {
			return v
		}
		var v any = ns.String
		if len(ns.String) <= internMaxLen && len(intern) < eachOnInternMaxEntries {
			intern[ns.String] = v
		}
		return v
	}

	if capHint < 0 {
		capHint = 0
	} else if capHint > 30001 {
		capHint = 30001
	}
	out := make([]incRow, 0, capHint)
	var (
		discardID, delayVal, discardRt, tsVal                                 numScan
		vehNS, discardLineID, lineCodeNS, agencyNS, discardStopID, stopNameNS sql.NullString
		dirNS, formattedDateNS, hourOfDayNS                                   sql.NullString
	)
	for rows.Next() {
		if err := rows.Scan(
			&discardID, &vehNS, &discardLineID, &lineCodeNS, &agencyNS,
			&discardStopID, &stopNameNS, &dirNS, &delayVal, &discardRt,
			&tsVal, &formattedDateNS, &hourOfDayNS,
		); err != nil {
			return nil, err
		}
		out = append(out, incRow{
			vehicleID:     internStr(vehNS),
			lineCode:      internStr(lineCodeNS),
			agency:        internStr(agencyNS),
			stopName:      internStr(stopNameNS),
			direction:     internStr(dirNS),
			delayMins:     numScanToAny(delayVal),
			formattedDate: formattedDateNS,
			hourOfDay:     internStr(hourOfDayNS),
			ts:            tsVal.f,
			delay:         delayVal.f,
		})
		if len(out) >= 30001 {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
