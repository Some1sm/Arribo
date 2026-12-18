package main

// SQLite schema migrations, per-agency rollup rebuilds, and one-time sentinel
// rollup repair routines.

import (
	"errors"
	"fmt"
	"time"
)

// rollupPerAgencyDDL is the shape of the two hourly rollup tables once they
// are keyed per operator: agency_id joins the unique key, so line codes
// shared by several operators (Mataró bus L1, metro L1) get separate
// buckets. historySchema still creates the original shape; a table without
// agency_id is rebuilt into this one, keeping every row and id. %s is the
// table name.
var rollupPerAgencyDDL = map[string]struct{ ddl, cols string }{
	"hourly_line_stats": {`CREATE TABLE %s (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            agency_id TEXT NOT NULL DEFAULT 'mataro',
            line_code TEXT NOT NULL,
            agency TEXT,
            date_hour TEXT NOT NULL,
            sample_count INTEGER DEFAULT 0,
            avg_delay_mins REAL DEFAULT 0,
            max_delay_mins INTEGER DEFAULT 0,
            on_time_count INTEGER DEFAULT 0,
            late_count INTEGER DEFAULT 0,
            timestamp INTEGER NOT NULL,
            delay_sum REAL,
            early_count INTEGER,
            UNIQUE(agency_id, line_code, date_hour)
          )`, "id, line_code, agency, date_hour, sample_count, avg_delay_mins, max_delay_mins, on_time_count, late_count, timestamp, delay_sum, early_count"},
	"hourly_line_visit_stats": {`CREATE TABLE %s (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            agency_id TEXT NOT NULL DEFAULT 'mataro',
            line_code TEXT NOT NULL,
            agency TEXT,
            date_hour TEXT NOT NULL,
            visit_count INTEGER DEFAULT 0,
            sample_count INTEGER DEFAULT 0,
            delay_sum REAL DEFAULT 0,
            avg_delay_mins REAL DEFAULT 0,
            max_delay_mins INTEGER DEFAULT 0,
            on_time_count INTEGER DEFAULT 0,
            early_count INTEGER DEFAULT 0,
            late_count INTEGER DEFAULT 0,
            timestamp INTEGER NOT NULL,
            UNIQUE(agency_id, line_code, date_hour)
          )`, "id, line_code, agency, date_hour, visit_count, sample_count, delay_sum, avg_delay_mins, max_delay_mins, on_time_count, early_count, late_count, timestamp"},
}

// rebuildRollupsPerAgency rebuilds each rollup table that has no agency_id
// column into rollupPerAgencyDDL, in one transaction per table. Existing
// rows are all Mataró's, which the column default records.
func (h *HistoryDB) rebuildRollupsPerAgency() error {
	for _, table := range []string{"hourly_line_stats", "hourly_line_visit_stats"} {
		ok, err := h.hasColumn(table, "agency_id")
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		spec := rollupPerAgencyDDL[table]
		tmp := table + "_per_agency"
		if err := h.exec("BEGIN IMMEDIATE; DROP TABLE IF EXISTS " + tmp + "; " +
			fmt.Sprintf(spec.ddl, tmp) + "; " +
			"INSERT INTO " + tmp + " (" + spec.cols + ") SELECT " + spec.cols + " FROM " + table + "; " +
			"DROP TABLE " + table + "; ALTER TABLE " + tmp + " RENAME TO " + table + "; COMMIT;"); err != nil {
			_ = h.exec("ROLLBACK")
			return err
		}
	}
	return nil
}

func (h *HistoryDB) migrate() error {
	if err := h.exec(historySchema); err != nil {
		return err
	}
	type add struct{ table, col, ddl string }
	for _, a := range []add{
		{"hourly_line_stats", "delay_sum", "ALTER TABLE hourly_line_stats ADD COLUMN delay_sum REAL;"},
		{"hourly_line_stats", "early_count", "ALTER TABLE hourly_line_stats ADD COLUMN early_count INTEGER;"},
		{"delay_logs", "vehicle_id", "ALTER TABLE delay_logs ADD COLUMN vehicle_id TEXT DEFAULT '';"},
		{"delay_logs", "direction", "ALTER TABLE delay_logs ADD COLUMN direction TEXT DEFAULT '';"},
		{"delay_logs", "times_source", "ALTER TABLE delay_logs ADD COLUMN times_source TEXT DEFAULT '';"},
		{"delay_logs", "observed_at", "ALTER TABLE delay_logs ADD COLUMN observed_at INTEGER;"},
		// Multi-agency groundwork (docs/catalonia-review/REPORT.md, phase 1):
		// which operator and transport mode a row belongs to. Every existing
		// and current row is Mataró's urban bus, so the defaults are exact;
		// no query reads these yet. SQLite adds a column with a constant
		// default without rewriting the table.
		{"delay_logs", "agency_id", "ALTER TABLE delay_logs ADD COLUMN agency_id TEXT NOT NULL DEFAULT 'mataro';"},
		{"delay_logs", "mode", "ALTER TABLE delay_logs ADD COLUMN mode TEXT NOT NULL DEFAULT 'bus';"},
		{"stop_visits", "agency_id", "ALTER TABLE stop_visits ADD COLUMN agency_id TEXT NOT NULL DEFAULT 'mataro';"},
		{"stop_visits", "mode", "ALTER TABLE stop_visits ADD COLUMN mode TEXT NOT NULL DEFAULT 'bus';"},
		{"vehicle_snapshots", "agency_id", "ALTER TABLE vehicle_snapshots ADD COLUMN agency_id TEXT NOT NULL DEFAULT 'mataro';"},
		{"vehicle_snapshots", "mode", "ALTER TABLE vehicle_snapshots ADD COLUMN mode TEXT NOT NULL DEFAULT 'bus';"},
		{"gps_gaps", "agency_id", "ALTER TABLE gps_gaps ADD COLUMN agency_id TEXT NOT NULL DEFAULT 'mataro';"},
		{"gps_gaps", "mode", "ALTER TABLE gps_gaps ADD COLUMN mode TEXT NOT NULL DEFAULT 'bus';"},
	} {
		ok, err := h.hasColumn(a.table, a.col)
		if err != nil {
			return err
		}
		if !ok {
			if err := h.exec(a.ddl); err != nil {
				return err
			}
		}
	}
	if err := h.rebuildRollupsPerAgency(); err != nil {
		return err
	}
	visitCols, err := h.columnNames("stop_visits")
	if err != nil {
		return err
	}
	has := func(c string) bool {
		for _, x := range visitCols {
			if x == c {
				return true
			}
		}
		return false
	}
	if !has("measured_method") {
		if err := h.exec("ALTER TABLE stop_visits ADD COLUMN measured_method TEXT DEFAULT '';"); err != nil {
			return err
		}
	}
	if !has("trip_agrees") {
		if err := h.exec("ALTER TABLE stop_visits ADD COLUMN trip_agrees INTEGER;"); err != nil {
			return err
		}
	}
	// The incident and phantom-stretch readers walk delay_logs vehicle by
	// vehicle in time order (window functions PARTITION BY vehicle_id ORDER
	// BY timestamp, per-vehicle sample reads), and with (vehicle_id,
	// timestamp) alone every row also cost a table lookup. This index
	// replaces it and carries the columns those readers use, so they read
	// the index alone. id follows timestamp so rows with equal timestamps
	// keep the order the old index gave them (by rowid): the window
	// functions' "previous sample" must not change. Rebuilt from 7 days of
	// production delay logs (190k rows): 7-day phantom candidates 340 -> 228
	// ms, backward legs 101 -> 11 ms, data quality 55 -> 34 ms (C SQLite;
	// the Go build gains more), file +11%.
	if err := h.exec(`
          DROP INDEX IF EXISTS idx_delay_veh_time;
          CREATE INDEX IF NOT EXISTS idx_delay_veh_cover ON delay_logs(vehicle_id, timestamp, id, line_code, line_id, agency_id, direction, delay_mins, stop_name);
        `); err != nil {
		return err
	}
	// Every report reads one operator's visits over a time window, often
	// grouped by stop. With rail polling on, trains write about five times as
	// many visits as Mataró's buses, and with only (last_ts, line_code) and
	// (stop_name, last_ts) each Mataró report also read every train row in
	// its window. (agency_id, stop_name, last_ts) replaces (stop_name,
	// last_ts): the one query that filters by stop names also filters by
	// agency. On a synthetic 30-day table at today's volume (1.7M rows, with
	// ANALYZE run, as PRAGMA optimize does here): Mataró per-stop 7 d
	// 272 -> 57 ms and 30 d 1346 -> 252 ms, counts about 2x faster, a
	// Rodalies line's stations 285 -> 131 ms; Rodalies per-station 24 h
	// 18 -> 33 ms; file +23%.
	if err := h.exec(`
          DROP INDEX IF EXISTS idx_visits_stop;
          CREATE INDEX IF NOT EXISTS idx_visits_agency_stop ON stop_visits(agency_id, stop_name, last_ts);
          CREATE INDEX IF NOT EXISTS idx_visits_agency_time ON stop_visits(agency_id, last_ts);
          -- Cancellations the operators announce in their GTFS-RT trip updates
          -- (railcancel.go): one row per operator, trip and service day.
          CREATE TABLE IF NOT EXISTS rail_cancellations (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            agency_id TEXT NOT NULL,
            trip_id TEXT NOT NULL,
            service_date TEXT NOT NULL,
            line_code TEXT NOT NULL,
            headsign TEXT DEFAULT '',
            scheduled_start INTEGER,
            first_seen INTEGER NOT NULL,
            last_seen INTEGER NOT NULL,
            UNIQUE(agency_id, trip_id, service_date)
          );
          CREATE INDEX IF NOT EXISTS idx_cancel_agency_start ON rail_cancellations(agency_id, scheduled_start);
          -- Platforms Renfe announced for trains approaching a station
          -- (railplatforms.go): sightings per station, line, direction, platform.
          CREATE TABLE IF NOT EXISTS rail_platforms (
            agency_id TEXT NOT NULL,
            stop_id TEXT NOT NULL,
            line_code TEXT NOT NULL,
            direction INTEGER NOT NULL,
            platform TEXT NOT NULL,
            sightings INTEGER NOT NULL,
            first_seen INTEGER NOT NULL,
            last_seen INTEGER NOT NULL,
            PRIMARY KEY (agency_id, stop_id, line_code, direction, platform)
          );
          -- Train punctuality kept beyond the raw retention (railhistory.go).
          CREATE TABLE IF NOT EXISTS rail_hourly_stats (
            agency_id TEXT NOT NULL,
            line_code TEXT NOT NULL,
            date_hour TEXT NOT NULL,
            visits INTEGER NOT NULL,
            delay_sum REAL NOT NULL,
            max_delay INTEGER NOT NULL,
            early INTEGER NOT NULL,
            on_time INTEGER NOT NULL,
            late15 INTEGER NOT NULL,
            late30 INTEGER NOT NULL,
            late60 INTEGER NOT NULL,
            late_over60 INTEGER NOT NULL,
            first_ts INTEGER NOT NULL,
            PRIMARY KEY (agency_id, line_code, date_hour)
          );
          CREATE TABLE IF NOT EXISTS rail_daily_station_stats (
            agency_id TEXT NOT NULL,
            line_code TEXT NOT NULL,
            stop_name TEXT NOT NULL,
            service_date TEXT NOT NULL,
            visits INTEGER NOT NULL,
            delay_sum REAL NOT NULL,
            max_delay INTEGER NOT NULL,
            early INTEGER NOT NULL,
            on_time INTEGER NOT NULL,
            late15 INTEGER NOT NULL,
            late30 INTEGER NOT NULL,
            late60 INTEGER NOT NULL,
            late_over60 INTEGER NOT NULL,
            first_ts INTEGER NOT NULL,
            PRIMARY KEY (agency_id, line_code, stop_name, service_date)
          );
          CREATE INDEX IF NOT EXISTS idx_rail_daily_agency_date ON rail_daily_station_stats(agency_id, service_date);
          CREATE INDEX IF NOT EXISTS idx_rail_daily_agency_line_date ON rail_daily_station_stats(agency_id, line_code, service_date);
          CREATE TABLE IF NOT EXISTS rail_rollup_progress (
            singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
            last_id INTEGER NOT NULL
          );
          -- Rolling 8-day per-station hourly rollup for getNetworkReport's
          -- allStopDelays and 24-hour station heatmap (railhistory.go, networkreport.go).
          CREATE TABLE IF NOT EXISTS rail_hourly_station_stats (
            agency_id TEXT NOT NULL,
            line_code TEXT NOT NULL,
            stop_name TEXT NOT NULL,
            date_hour TEXT NOT NULL,
            visits INTEGER NOT NULL,
            delay_sum REAL NOT NULL,
            max_delay INTEGER NOT NULL,
            severe INTEGER NOT NULL,
            PRIMARY KEY (agency_id, line_code, stop_name, date_hour)
          );
          CREATE INDEX IF NOT EXISTS idx_rail_hourly_station_agency_hour ON rail_hourly_station_stats(agency_id, date_hour);
          CREATE INDEX IF NOT EXISTS idx_rail_hourly_station_hour ON rail_hourly_station_stats(date_hour);
          CREATE TABLE IF NOT EXISTS rail_station_hourly_progress (
            singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
            last_id INTEGER NOT NULL
          );
          -- Cancellations per operator, line and Madrid day of the scheduled
          -- start, kept beyond the raw retention (railhistory.go).
          CREATE TABLE IF NOT EXISTS rail_daily_cancellations (
            agency_id TEXT NOT NULL,
            line_code TEXT NOT NULL,
            service_date TEXT NOT NULL,
            cancelled INTEGER NOT NULL,
            PRIMARY KEY (agency_id, line_code, service_date)
          );
          CREATE TABLE IF NOT EXISTS rail_cancel_rollup_progress (
            singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
            last_id INTEGER NOT NULL
          );
          -- The Mataró hourly visit rollup is Mataró's only: train rows there
          -- used the bus on-time rule and nothing read them.
          DELETE FROM hourly_line_visit_stats WHERE agency_id <> 'mataro';
          CREATE TABLE IF NOT EXISTS schema_migrations (
            name TEXT PRIMARY KEY,
            applied_at INTEGER NOT NULL
          );
          -- Indexes for incident signal lookup, per-line operator queries, and hourly pruning.
          CREATE INDEX IF NOT EXISTS idx_gps_gaps_veh ON gps_gaps(agency_id, vehicle_id, lost_ts, regained_ts);
          CREATE INDEX IF NOT EXISTS idx_gps_gaps_agency_time ON gps_gaps(agency_id, lost_ts, line_code);
          CREATE INDEX IF NOT EXISTS idx_visits_agency_line_time ON stop_visits(agency_id, line_code, last_ts);
          CREATE INDEX IF NOT EXISTS idx_delay_line_time ON delay_logs(line_code, timestamp);
          CREATE INDEX IF NOT EXISTS idx_rail_cancels_seen ON rail_cancellations(last_seen);
          CREATE INDEX IF NOT EXISTS idx_rail_platforms_seen ON rail_platforms(last_seen);
        `); err != nil {
		return err
	}
	if err := h.exec(`
          DROP INDEX IF EXISTS idx_delay_line;
          DROP INDEX IF EXISTS idx_delay_timestamp;
          DROP INDEX IF EXISTS idx_delay_line_timestamp;
          DROP INDEX IF EXISTS idx_delay_stop_timestamp;
          DROP INDEX IF EXISTS idx_hourly_stats;
          DROP INDEX IF EXISTS idx_line_time;
        `); err != nil {
		return err
	}
	return h.repairSentinelRollups()
}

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
			_ = h.exec("ROLLBACK")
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
	needRollback = false
	return h.exec("COMMIT")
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
