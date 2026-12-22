-- The schema of a history file before format 10, taken from app/historydb.go
-- on main: historySchema, then what migrate() added to it. Used by
-- historymigrate_test.go only.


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
          -- removed as redundant; idx_delay_stop because no query filters or
          -- sorts delay_logs by stop_id.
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
        
          ALTER TABLE delay_logs ADD COLUMN agency_id TEXT NOT NULL DEFAULT 'mataro';
          ALTER TABLE delay_logs ADD COLUMN mode TEXT NOT NULL DEFAULT 'bus';
          ALTER TABLE stop_visits ADD COLUMN agency_id TEXT NOT NULL DEFAULT 'mataro';
          ALTER TABLE stop_visits ADD COLUMN mode TEXT NOT NULL DEFAULT 'bus';
          ALTER TABLE vehicle_snapshots ADD COLUMN agency_id TEXT NOT NULL DEFAULT 'mataro';
          ALTER TABLE vehicle_snapshots ADD COLUMN mode TEXT NOT NULL DEFAULT 'bus';
          ALTER TABLE gps_gaps ADD COLUMN agency_id TEXT NOT NULL DEFAULT 'mataro';
          ALTER TABLE gps_gaps ADD COLUMN mode TEXT NOT NULL DEFAULT 'bus';
          DROP TABLE hourly_line_stats;
          CREATE TABLE hourly_line_stats (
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
          );
DROP TABLE hourly_line_visit_stats;
          CREATE TABLE hourly_line_visit_stats (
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
          );

          DROP INDEX IF EXISTS idx_delay_veh_time;
          CREATE INDEX IF NOT EXISTS idx_delay_veh_cover ON delay_logs(vehicle_id, timestamp, id, line_code, line_id, agency_id, direction, delay_mins, stop_name);
        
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
          CREATE INDEX IF NOT EXISTS idx_rail_hourly_agency_hour ON rail_hourly_stats(agency_id, date_hour);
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
          -- Per-trip latest valid timestamp for getOperatorReport distinct trip
          -- counts and lastTs (railhistory.go, historydb_operators.go).
          CREATE TABLE IF NOT EXISTS rail_trip_last_seen (
            agency_id TEXT NOT NULL,
            vehicle_id TEXT NOT NULL,
            last_ts INTEGER NOT NULL,
            PRIMARY KEY (agency_id, vehicle_id)
          );
          CREATE INDEX IF NOT EXISTS idx_rail_trip_last_seen_agency_ts ON rail_trip_last_seen(agency_id, last_ts);
          CREATE INDEX IF NOT EXISTS idx_rail_trip_last_seen_ts ON rail_trip_last_seen(last_ts);
          CREATE TABLE IF NOT EXISTS rail_trip_rollup_progress (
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
          CREATE INDEX IF NOT EXISTS idx_rail_daily_cancels_agency_date ON rail_daily_cancellations(agency_id, service_date);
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
          CREATE INDEX IF NOT EXISTS idx_gps_gaps_agency_stop_time ON gps_gaps(agency_id, stop_name, lost_ts);
          CREATE INDEX IF NOT EXISTS idx_visits_agency_line_time ON stop_visits(agency_id, line_code, last_ts);
          CREATE INDEX IF NOT EXISTS idx_delay_line_time ON delay_logs(line_code, timestamp);
          CREATE INDEX IF NOT EXISTS idx_rail_cancels_seen ON rail_cancellations(last_seen);
          CREATE INDEX IF NOT EXISTS idx_rail_platforms_seen ON rail_platforms(last_seen);
          CREATE INDEX IF NOT EXISTS idx_hourly_visits_agency_hour ON hourly_line_visit_stats(agency_id, date_hour);
          CREATE INDEX IF NOT EXISTS idx_hourly_logs_agency_hour ON hourly_line_stats(agency_id, date_hour);
        
          DROP INDEX IF EXISTS idx_delay_line;
          DROP INDEX IF EXISTS idx_delay_timestamp;
          DROP INDEX IF EXISTS idx_delay_line_timestamp;
          DROP INDEX IF EXISTS idx_delay_stop_timestamp;
          DROP INDEX IF EXISTS idx_delay_stop;
          DROP INDEX IF EXISTS idx_hourly_stats;
          DROP INDEX IF EXISTS idx_line_time;
