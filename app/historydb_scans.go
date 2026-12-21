package main

import "database/sql"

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

func scanVehicleSampleChunk(rdr *dbReader, q string, args []any, chunk []mergedVehicleRange, needSchedTime bool) error {
	rows, cancel, err := rdr.queryRows(q, args...)
	if err != nil {
		return err
	}
	defer cancel()
	defer rows.Close()

	var (
		idxVal, delayVal, tsVal             numScan
		vehNS, lineNS, dirNS, stopNS, schNS sql.NullString
	)
	for rows.Next() {
		if needSchedTime {
			err = rows.Scan(&idxVal, &vehNS, &lineNS, &dirNS, &delayVal, &tsVal, &stopNS, &schNS)
		} else {
			err = rows.Scan(&idxVal, &vehNS, &lineNS, &dirNS, &delayVal, &tsVal, &stopNS)
		}
		if err != nil {
			return err
		}
		idx := int(idxVal.f)
		if idx < 0 || idx >= len(chunk) {
			continue
		}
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
	return rows.Err()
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
