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

type deadheadChangeCand struct {
	vehicleID string
	lineCode  string
	direction string
	timestamp float64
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
