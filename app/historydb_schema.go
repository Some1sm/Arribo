package main

// SQLite schema DDL, WAL pragmas, custom SQL scalar function registration,
// and table column introspection helpers.

import (
	"database/sql/driver"
	"sync"

	sqlite "modernc.org/sqlite"
)

var sqlFuncsOnce sync.Once

func registerSQLFunctions() {
	sqlFuncsOnce.Do(func() {
		must := func(err error) {
			if err != nil {
				panic(err)
			}
		}
		must(sqlite.RegisterDeterministicScalarFunction("madrid_hour", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			if !argTruthy(args[0]) {
				return "00", nil
			}
			ms, ok := jsDateMs(argNum(args[0]))
			if !ok {
				return nil, errInvalidTime
			}
			return pad2(madridTime(ms).Hour()), nil
		}))
		must(sqlite.RegisterDeterministicScalarFunction("madrid_datetime", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			if !argTruthy(args[0]) {
				return "", nil
			}
			ms, ok := jsDateMs(argNum(args[0]))
			if !ok {
				return nil, errInvalidTime
			}
			return madridTime(ms).Format("2006-01-02 15:04:05"), nil
		}))
		must(sqlite.RegisterDeterministicScalarFunction("is_telemetry_anomaly", 4, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			if !argTruthy(args[0]) {
				return 0.0, nil
			}
			name := ""
			if nv, ok := args[2].(string); ok {
				name = nv
			} else {
				name = jsString(or(sqlArgToJS(args[2]), ""))
			}
			if isTelemetryAnomalyValues(true, argNum(args[0]), argNum(args[1]), name, sqlArgToJS(args[3])) {
				return 1.0, nil
			}
			return 0.0, nil
		}))
	})
}

const historySchema = `
          PRAGMA auto_vacuum = INCREMENTAL;
          PRAGMA journal_mode = WAL;
          PRAGMA busy_timeout = 5000;
          PRAGMA synchronous = NORMAL;
          PRAGMA cache_size = -4096;
          PRAGMA mmap_size = 0;
          PRAGMA wal_autocheckpoint = 200;
          PRAGMA journal_size_limit = 67108864;
          PRAGMA temp_store = MEMORY;

          CREATE TABLE IF NOT EXISTS vehicle_snapshots (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            vehicle_id TEXT NOT NULL,
            line_id TEXT NOT NULL,
            line_code TEXT NOT NULL,
            agency TEXT,
            lat REAL NOT NULL,
            lon REAL NOT NULL,
            speed_kmh REAL DEFAULT 0,
            bearing REAL DEFAULT 0,
            delay_mins INTEGER DEFAULT 0,
            is_realtime INTEGER DEFAULT 1,
            status TEXT DEFAULT 'active',
            timestamp INTEGER NOT NULL
          );

          CREATE INDEX IF NOT EXISTS idx_veh_time ON vehicle_snapshots(vehicle_id, timestamp);
          CREATE INDEX IF NOT EXISTS idx_line_time ON vehicle_snapshots(line_code, timestamp);
          CREATE INDEX IF NOT EXISTS idx_veh_timestamp ON vehicle_snapshots(timestamp);

          CREATE TABLE IF NOT EXISTS delay_logs (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            vehicle_id TEXT DEFAULT '',
            line_id TEXT NOT NULL,
            line_code TEXT NOT NULL,
            agency TEXT,
            stop_id TEXT,
            stop_name TEXT,
            delay_mins INTEGER DEFAULT 0,
            scheduled_time TEXT,
            actual_time TEXT,
            is_realtime INTEGER DEFAULT 1,
            is_delayed INTEGER DEFAULT 0,
            timestamp INTEGER NOT NULL,
            direction TEXT DEFAULT '',
            times_source TEXT DEFAULT '',
            observed_at INTEGER
          );

          -- idx_delay_line / idx_delay_line_timestamp (exact duplicates of each
          -- other) and idx_delay_timestamp (prefix-covered by idx_delay_time_line)
          -- removed as redundant.
          CREATE INDEX IF NOT EXISTS idx_delay_stop ON delay_logs(stop_id, timestamp);
          CREATE INDEX IF NOT EXISTS idx_delay_time_line ON delay_logs(timestamp, line_code);

          -- Stop Visits: One row per bus per stop (Phase 6.4)
          CREATE TABLE IF NOT EXISTS stop_visits (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            vehicle_id TEXT NOT NULL,
            line_code TEXT NOT NULL,
            direction TEXT DEFAULT '',
            stop_name TEXT NOT NULL,
            first_ts INTEGER NOT NULL,
            last_ts INTEGER NOT NULL,
            delay_mins INTEGER NOT NULL,
            sample_count INTEGER NOT NULL,
            scheduled_time TEXT DEFAULT '',
            actual_time TEXT DEFAULT '',
            times_source TEXT DEFAULT '',
            is_realtime INTEGER DEFAULT 1,
            measured_delay_mins INTEGER,
            source TEXT DEFAULT 'live',
            measured_method TEXT DEFAULT '',
            trip_agrees INTEGER
          );
          CREATE INDEX IF NOT EXISTS idx_visits_time_line ON stop_visits(last_ts, line_code);

          -- Incremental visit rollup progress
          CREATE TABLE IF NOT EXISTS hourly_visit_rollup_progress (
            singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
            last_id INTEGER NOT NULL
          );

          -- Hourly Aggregated Visit Rollup Table
          CREATE TABLE IF NOT EXISTS hourly_line_visit_stats (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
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
            UNIQUE(line_code, date_hour)
          );

          -- Incremental rollup progress. last_id = highest delay_logs.id folded
          -- into hourly_line_stats so successive runs only touch new rows.
          CREATE TABLE IF NOT EXISTS hourly_rollup_progress (
            singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
            last_id INTEGER NOT NULL
          );

          -- Option B: Hourly Aggregated Rollup Table (Kept indefinitely with <1 MB/day footprint)
          CREATE TABLE IF NOT EXISTS hourly_line_stats (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            line_code TEXT NOT NULL,
            agency TEXT,
            date_hour TEXT NOT NULL,
            sample_count INTEGER DEFAULT 0,
            avg_delay_mins REAL DEFAULT 0,
            max_delay_mins INTEGER DEFAULT 0,
            on_time_count INTEGER DEFAULT 0,
            late_count INTEGER DEFAULT 0,
            timestamp INTEGER NOT NULL,
            UNIQUE(line_code, date_hour)
          );


          -- GPS gaps: one row per silence of 90 s - 15 min in a bus's fixes
          -- (src/core/geo/gpsGapDetector.js). Where the signal was lost and
          -- where it came back; terminal layovers and feed-wide stalls are
          -- kept but flagged, so they can be left off the map.
          CREATE TABLE IF NOT EXISTS gps_gaps (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            vehicle_id TEXT NOT NULL,
            line_code TEXT NOT NULL,
            direction TEXT DEFAULT '',
            lost_ts INTEGER NOT NULL,
            regained_ts INTEGER NOT NULL,
            gap_sec INTEGER NOT NULL,
            lost_lat REAL NOT NULL,
            lost_lon REAL NOT NULL,
            regained_lat REAL NOT NULL,
            regained_lon REAL NOT NULL,
            stop_name TEXT DEFAULT '',
            at_terminal INTEGER DEFAULT 0,
            feed_wide INTEGER DEFAULT 0
          );
          CREATE INDEX IF NOT EXISTS idx_gps_gaps_time ON gps_gaps(lost_ts, line_code);
        `

func (h *HistoryDB) columnNames(table string) ([]string, error) {
	rows, err := h.allWriter("PRAGMA table_info(" + table + ")")
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = jsString(r.Get("name"))
	}
	return out, nil
}

func (h *HistoryDB) hasColumn(table, col string) (bool, error) {
	cols, err := h.columnNames(table)
	if err != nil {
		return false, err
	}
	for _, c := range cols {
		if c == col {
			return true, nil
		}
	}
	return false, nil
}
