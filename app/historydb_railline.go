package main

// getRailLineStats is the line header's summary for a train line over the
// last hours: the shape the single-line view reads for Mataró's lines
// (totalVisits, avgDelayMins, latePct), with the operator's on-time bound
// (rail: late means more than OnTimeMaxMins). Early is below -1 min, as in
// the Dades train report. nil when the operator is unknown or nothing was
// recorded.
func (h *HistoryDB) getRailLineStats(agencyID, line string, hours float64) (*Obj, error) {
	var op *operatorInfo
	for i := range reportOperators {
		if reportOperators[i].ID == agencyID {
			op = &reportOperators[i]
		}
	}
	if op == nil || !h.ensureOpen() {
		return nil, nil
	}
	r, err := h.acquireReader()
	if err != nil {
		return nil, err
	}
	defer r.close()

	on := op.OnTimeMaxMins
	cutoff := float64(nowMs()) - hours*3600000

	var (
		n        float64
		delaySum float64
		maxDelay float64
		late     float64
		early    float64
		onTime   float64
	)
	mergeRow := func(row *Obj) {
		if row == nil {
			return
		}
		rn := jsNumber(row.Get("n"))
		if !(rn > 0) {
			return
		}
		rmax := jsNumber(row.Get("maxDelay"))
		if n == 0 || rmax > maxDelay {
			maxDelay = rmax
		}
		n += rn
		delaySum += jsNumber(row.Get("delaySum"))
		late += jsNumber(row.Get("late"))
		early += jsNumber(row.Get("early"))
		onTime += jsNumber(row.Get("onTime"))
	}

	const rawSelect = `SELECT COUNT(*) AS n, SUM(delay_mins) AS delaySum, MAX(delay_mins) AS maxDelay,
	    SUM(CASE WHEN delay_mins > ? THEN 1 ELSE 0 END) AS late,
	    SUM(CASE WHEN delay_mins < -1 THEN 1 ELSE 0 END) AS early,
	    SUM(CASE WHEN delay_mins >= -1 AND delay_mins <= ? THEN 1 ELSE 0 END) AS onTime
	  FROM stop_visits `

	if err := r.withDeferredTx(func() error {
		lastID, err := r.railRollupLastID()
		if err != nil {
			return err
		}
		if lastID == 0 {
			row, err := r.get(rawSelect+`WHERE agency_id = ? AND line_code = ? AND last_ts >= ? AND `+validDelaySQL,
				on, on, agencyID, line, cutoff)
			if err != nil {
				return err
			}
			mergeRow(row)
			return nil
		}

		maxID, err := r.stopVisitsMaxID()
		if err != nil {
			return err
		}
		cutoffHour, hourBoundaryEnd := railHourCutoff(cutoff)

		// 1. Folded full Madrid hours from rail_hourly_stats.
		foldedRow, err := r.get(`SELECT SUM(visits) AS n, SUM(delay_sum) AS delaySum, MAX(max_delay) AS maxDelay,
		    SUM(late15 + late30 + late60 + late_over60) AS late,
		    SUM(early) AS early,
		    SUM(on_time) AS onTime
		  FROM rail_hourly_stats
		  WHERE agency_id = ? AND line_code = ? AND date_hour > ?`,
			agencyID, line, cutoffHour)
		if err != nil {
			return err
		}
		mergeRow(foldedRow)

		// 2. Partial cutoff hour from stop_visits (id <= lastID).
		partialRow, err := r.get(rawSelect+`WHERE agency_id = ? AND line_code = ? AND last_ts >= ? AND last_ts < ? AND id <= ? AND `+validDelaySQL,
			on, on, agencyID, line, cutoff, hourBoundaryEnd, lastID)
		if err != nil {
			return err
		}
		mergeRow(partialRow)

		// 3. Unfolded tail from stop_visits (id > lastID), if any.
		if maxID > lastID {
			tailRow, err := r.get(rawSelect+`WHERE id > ? AND +agency_id = ? AND line_code = ? AND last_ts >= ? AND `+validDelaySQL,
				on, on, lastID, agencyID, line, cutoff)
			if err != nil {
				return err
			}
			mergeRow(tailRow)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	if !(n > 0) {
		return nil, nil
	}
	pct := func(v float64) float64 { return jsRound(v*1000/n) / 10 }
	return O(
		"totalVisits", n,
		"avgDelayMins", jsRound((delaySum/n)*10)/10,
		"maxDelayMins", maxDelay,
		"latePct", pct(late),
		"earlyPct", pct(early),
		"onTimePct", pct(onTime),
		"onTimeMaxMins", on,
		"source", "gtfsrt_trip_update",
	), nil
}
