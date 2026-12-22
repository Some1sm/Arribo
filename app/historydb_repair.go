package main

// One-time repair of rollups counted with invalid delays. Files converted by
// `arribo migrate` already carry its marker.

import (
	"errors"
	"time"
)

const validDelayRollupRepairMigration = "valid_delay_rollup_repair_v1"

func madridHourWindowMs(dateHour string) (float64, float64, bool) {
	t, err := time.ParseInLocation("2006-01-02 15:04", dateHour, madrid)
	if err != nil {
		return 0, 0, false
	}
	return float64(t.Add(-2 * time.Hour).UnixMilli()), float64(t.Add(3 * time.Hour).UnixMilli()), true
}

func madridDayWindowMs(serviceDate string) (float64, float64, bool) {
	t, err := time.ParseInLocation("2006-01-02", serviceDate, madrid)
	if err != nil {
		return 0, 0, false
	}
	return float64(t.Add(-2 * time.Hour).UnixMilli()), float64(t.Add(27 * time.Hour).UnixMilli()), true
}

// repairSentinelRollups is a one-time idempotent migration that rebuilds any
// rollup buckets within the retained raw window that were tainted by sentinel
// rows (delay_mins <= -15) or bucket-sum mismatches in hourly_line_stats.
// Permanent rollup rows older than the retained raw window are preserved.
func (h *HistoryDB) repairSentinelRollups() error {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.conn == nil {
		return errors.New("database unavailable")
	}
	done, err := h.getWriter("SELECT 1 FROM schema_migrations WHERE name = ?", validDelayRollupRepairMigration)
	if err != nil {
		return err
	}
	if done != nil {
		return nil
	}
	if err := h.exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	needRollback := true
	defer func() {
		if needRollback {
			h.rollbackWriterCleanup()
		}
	}()
	if err := h.repairHourlyLineStatsLocked(); err != nil {
		return err
	}
	if err := h.repairRailRollupsLocked(); err != nil {
		return err
	}
	if _, err := h.run(`INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`,
		validDelayRollupRepairMigration, float64(nowMs())); err != nil {
		return err
	}
	if err := h.exec("COMMIT"); err != nil {
		return err
	}
	needRollback = false
	return nil
}

func (h *HistoryDB) repairHourlyLineStatsLocked() error {
	hasStats, err := h.getWriter("SELECT 1 FROM hourly_line_stats LIMIT 1")
	if err != nil || hasStats == nil {
		return err
	}
	prog, err := h.getWriter("SELECT last_id FROM hourly_rollup_progress WHERE singleton = 1")
	if err != nil {
		return err
	}
	var maxID float64
	if prog != nil && !isNullish(prog.Get("last_id")) {
		maxID = jsNumber(prog.Get("last_id"))
	} else {
		mx, err := h.getWriter("SELECT COALESCE(MAX(id), 0) AS id FROM delay_logs")
		if err != nil {
			return err
		}
		maxID = jsNumber(mx.Get("id"))
	}
	if maxID <= 0 {
		return nil
	}
	type hourlyKey struct{ agencyID, lineCode, dateHour string }
	affected := map[hourlyKey]bool{}
	sentinelRows, err := h.allWriter(`
          SELECT DISTINCT agency_id, line_code,
            substr(madrid_datetime(timestamp), 1, 13) || ':00' AS date_hour
          FROM delay_logs
          WHERE id <= ? AND (NOT (`+validDelaySQL+`) OR delay_mins IS NULL)
        `, maxID)
	if err != nil {
		return err
	}
	for _, r := range sentinelRows {
		affected[hourlyKey{
			agencyID: jsString(r.Get("agency_id")),
			lineCode: jsString(r.Get("line_code")),
			dateHour: jsString(r.Get("date_hour")),
		}] = true
	}
	mismatchRows, err := h.allWriter(`
          SELECT agency_id, line_code, date_hour
          FROM hourly_line_stats
          WHERE early_count IS NOT NULL
            AND (COALESCE(on_time_count, 0) + early_count + COALESCE(late_count, 0)) != COALESCE(sample_count, 0)
        `)
	if err != nil {
		return err
	}
	for _, r := range mismatchRows {
		affected[hourlyKey{
			agencyID: jsString(r.Get("agency_id")),
			lineCode: jsString(r.Get("line_code")),
			dateHour: jsString(r.Get("date_hour")),
		}] = true
	}
	if len(affected) == 0 {
		return nil
	}
	aggSelect := `SELECT COUNT(*) AS raw_count,
          MIN(CASE WHEN ` + validDelaySQL + ` THEN agency END) AS agency,
          SUM(CASE WHEN ` + validDelaySQL + ` THEN 1 ELSE 0 END) AS samples,
          SUM(CASE WHEN ` + validDelaySQL + ` THEN delay_mins ELSE 0 END) AS delay_sum,
          MAX(CASE WHEN ` + validDelaySQL + ` THEN delay_mins END) AS max_delay,
          SUM(CASE WHEN ` + validDelaySQL + ` AND ` + onTimeSQL + ` THEN 1 ELSE 0 END) AS on_time,
          SUM(CASE WHEN ` + validDelaySQL + ` AND ` + earlySQL + ` THEN 1 ELSE 0 END) AS early,
          SUM(CASE WHEN ` + validDelaySQL + ` AND ` + lateSQL + ` THEN 1 ELSE 0 END) AS late,
          MIN(CASE WHEN ` + validDelaySQL + ` THEN timestamp END) AS timestamp
        FROM delay_logs`
	for k := range affected {
		var agg *Obj
		if startMs, endMs, ok := madridHourWindowMs(k.dateHour); ok {
			agg, err = h.getWriter(aggSelect+`
              WHERE timestamp >= ? AND timestamp < ? AND line_code = ? AND agency_id = ? AND id <= ?
                AND substr(madrid_datetime(timestamp), 1, 13) || ':00' = ?`,
				startMs, endMs, k.lineCode, k.agencyID, maxID, k.dateHour)
		} else {
			agg, err = h.getWriter(aggSelect+`
              WHERE line_code = ? AND agency_id = ? AND id <= ?
                AND substr(madrid_datetime(timestamp), 1, 13) || ':00' = ?`,
				k.lineCode, k.agencyID, maxID, k.dateHour)
		}
		if err != nil {
			return err
		}
		if agg == nil || jsNumber(agg.Get("raw_count")) == 0 {
			// Outside the retained raw window: preserve historical rollup row.
			continue
		}
		samples := jsNumber(agg.Get("samples"))
		if samples == 0 {
			if _, err := h.run(`DELETE FROM hourly_line_stats WHERE agency_id = ? AND line_code = ? AND date_hour = ?`,
				k.agencyID, k.lineCode, k.dateHour); err != nil {
				return err
			}
			continue
		}
		delaySum := jsNumber(agg.Get("delay_sum"))
		if _, err := h.run(`
          INSERT INTO hourly_line_stats
            (agency_id, line_code, agency, date_hour, sample_count, delay_sum, avg_delay_mins, max_delay_mins, on_time_count, early_count, late_count, timestamp)
          VALUES (?, ?, ?, ?, ?, ?, ROUND(? * 1.0 / ?, 2), ?, ?, ?, ?, ?)
          ON CONFLICT(agency_id, line_code, date_hour) DO UPDATE SET
            agency = COALESCE(hourly_line_stats.agency, excluded.agency),
            sample_count = excluded.sample_count,
            delay_sum = excluded.delay_sum,
            avg_delay_mins = excluded.avg_delay_mins,
            max_delay_mins = excluded.max_delay_mins,
            on_time_count = excluded.on_time_count,
            early_count = excluded.early_count,
            late_count = excluded.late_count,
            timestamp = excluded.timestamp`,
			k.agencyID, k.lineCode, agg.Get("agency"), k.dateHour,
			samples, delaySum, delaySum, samples, agg.Get("max_delay"),
			jsNumber(agg.Get("on_time")), jsNumber(agg.Get("early")), jsNumber(agg.Get("late")),
			agg.Get("timestamp")); err != nil {
			return err
		}
	}
	return nil
}

func (h *HistoryDB) repairRailRollupsLocked() error {
	hasHourly, err := h.getWriter("SELECT 1 FROM rail_hourly_stats LIMIT 1")
	if err != nil {
		return err
	}
	hasDaily, err := h.getWriter("SELECT 1 FROM rail_daily_station_stats LIMIT 1")
	if err != nil {
		return err
	}
	if hasHourly == nil && hasDaily == nil {
		return nil
	}
	prog, err := h.getWriter("SELECT last_id FROM rail_rollup_progress WHERE singleton = 1")
	if err != nil {
		return err
	}
	var maxID float64
	if prog != nil && !isNullish(prog.Get("last_id")) {
		maxID = jsNumber(prog.Get("last_id"))
	} else {
		mx, err := h.getWriter("SELECT COALESCE(MAX(id), 0) AS id FROM stop_visits")
		if err != nil {
			return err
		}
		maxID = jsNumber(mx.Get("id"))
	}
	if maxID <= 0 {
		return nil
	}
	in, on := railHistoryAgencies()
	cols := railBucketsSQL(on)
	sentinelRows, err := h.allWriter(`
          SELECT DISTINCT agency_id, line_code,
            substr(madrid_datetime(last_ts), 1, 13) || ':00' AS date_hour,
            stop_name,
            substr(madrid_datetime(last_ts), 1, 10) AS service_date
          FROM stop_visits
          WHERE id <= ? AND agency_id IN `+in+` AND (NOT (`+validDelaySQL+`) OR delay_mins IS NULL)
        `, maxID)
	if err != nil {
		return err
	}
	if len(sentinelRows) == 0 {
		return nil
	}
	type railHourKey struct{ agencyID, lineCode, dateHour string }
	type railDayKey struct{ agencyID, lineCode, stopName, serviceDate string }
	hourlyKeys := map[railHourKey]bool{}
	dailyKeys := map[railDayKey]bool{}
	for _, r := range sentinelRows {
		ag := jsString(r.Get("agency_id"))
		line := jsString(r.Get("line_code"))
		hourlyKeys[railHourKey{ag, line, jsString(r.Get("date_hour"))}] = true
		dailyKeys[railDayKey{ag, line, jsString(r.Get("stop_name")), jsString(r.Get("service_date"))}] = true
	}
	const railCountersReplace = `visits = excluded.visits, delay_sum = excluded.delay_sum,
          max_delay = excluded.max_delay, early = excluded.early,
          on_time = excluded.on_time, late15 = excluded.late15,
          late30 = excluded.late30, late60 = excluded.late60,
          late_over60 = excluded.late_over60, first_ts = excluded.first_ts`
	if hasHourly != nil {
		for k := range hourlyKeys {
			var agg *Obj
			if startMs, endMs, ok := madridHourWindowMs(k.dateHour); ok {
				agg, err = h.getWriter(`SELECT `+cols+`
                  FROM stop_visits
                  WHERE agency_id = ? AND line_code = ? AND last_ts >= ? AND last_ts < ? AND id <= ?
                    AND substr(madrid_datetime(last_ts), 1, 13) || ':00' = ? AND `+validDelaySQL,
					k.agencyID, k.lineCode, startMs, endMs, maxID, k.dateHour)
			} else {
				agg, err = h.getWriter(`SELECT `+cols+`
                  FROM stop_visits
                  WHERE agency_id = ? AND line_code = ? AND id <= ?
                    AND substr(madrid_datetime(last_ts), 1, 13) || ':00' = ? AND `+validDelaySQL,
					k.agencyID, k.lineCode, maxID, k.dateHour)
			}
			if err != nil {
				return err
			}
			if agg == nil || jsNumber(agg.Get("visits")) == 0 {
				if _, err := h.run(`DELETE FROM rail_hourly_stats WHERE agency_id = ? AND line_code = ? AND date_hour = ?`,
					k.agencyID, k.lineCode, k.dateHour); err != nil {
					return err
				}
				continue
			}
			if _, err := h.run(`INSERT INTO rail_hourly_stats
                (agency_id, line_code, date_hour, visits, delay_sum, max_delay, early, on_time, late15, late30, late60, late_over60, first_ts)
              VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
              ON CONFLICT(agency_id, line_code, date_hour) DO UPDATE SET `+railCountersReplace,
				k.agencyID, k.lineCode, k.dateHour,
				agg.Get("visits"), agg.Get("delay_sum"), agg.Get("max_delay"),
				agg.Get("early"), agg.Get("on_time"), agg.Get("late15"),
				agg.Get("late30"), agg.Get("late60"), agg.Get("late_over60"), agg.Get("first_ts")); err != nil {
				return err
			}
		}
	}
	if hasDaily != nil {
		for k := range dailyKeys {
			var agg *Obj
			if startMs, endMs, ok := madridDayWindowMs(k.serviceDate); ok {
				agg, err = h.getWriter(`SELECT `+cols+`
                  FROM stop_visits
                  WHERE agency_id = ? AND line_code = ? AND stop_name = ? AND last_ts >= ? AND last_ts < ? AND id <= ?
                    AND substr(madrid_datetime(last_ts), 1, 10) = ? AND `+validDelaySQL,
					k.agencyID, k.lineCode, k.stopName, startMs, endMs, maxID, k.serviceDate)
			} else {
				agg, err = h.getWriter(`SELECT `+cols+`
                  FROM stop_visits
                  WHERE agency_id = ? AND line_code = ? AND stop_name = ? AND id <= ?
                    AND substr(madrid_datetime(last_ts), 1, 10) = ? AND `+validDelaySQL,
					k.agencyID, k.lineCode, k.stopName, maxID, k.serviceDate)
			}
			if err != nil {
				return err
			}
			if agg == nil || jsNumber(agg.Get("visits")) == 0 {
				if _, err := h.run(`DELETE FROM rail_daily_station_stats WHERE agency_id = ? AND line_code = ? AND stop_name = ? AND service_date = ?`,
					k.agencyID, k.lineCode, k.stopName, k.serviceDate); err != nil {
					return err
				}
				continue
			}
			if _, err := h.run(`INSERT INTO rail_daily_station_stats
                (agency_id, line_code, stop_name, service_date, visits, delay_sum, max_delay, early, on_time, late15, late30, late60, late_over60, first_ts)
              VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
              ON CONFLICT(agency_id, line_code, stop_name, service_date) DO UPDATE SET `+railCountersReplace,
				k.agencyID, k.lineCode, k.stopName, k.serviceDate,
				agg.Get("visits"), agg.Get("delay_sum"), agg.Get("max_delay"),
				agg.Get("early"), agg.Get("on_time"), agg.Get("late15"),
				agg.Get("late30"), agg.Get("late60"), agg.Get("late_over60"), agg.Get("first_ts")); err != nil {
				return err
			}
		}
	}
	return nil
}
