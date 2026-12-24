package main

// The storage format of the two big history tables.
//
// visits and delays hold one compact row per observation: small integers
// only, with every repeated text (operator, vehicle, line, stop, flags) kept
// once in a lookup table. A "kind" is one combination of the descriptive
// columns; a month of data has about a thousand of them.
//
//	visits  clustered by (operator, last_ts, id): reports read one operator
//	        over a period, which is then one run of neighbouring pages.
//	delays  clustered by (vehicle, timestamp, id): the incident and phantom
//	        readers walk each bus through time.
//
// stop_visits and delay_logs are views with the columns the tables of those
// names had, plus triggers that let them be written to. Queries that read
// many rows use visits and delays directly (historydb_rows.go).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
)

// historyFormat is PRAGMA user_version of a finished history file. 0 is a new
// file or one from before v10; historyFormatBuilding marks a file `arribo
// migrate` has not finished.
const (
	historyFormat         = 10
	historyFormatBuilding = -10
)

// packClockSQL turns "HH:MM:SS" into seconds of the day and "HH:MM" into
// -1 - minutes of the day; anything else stays as it is. unpackClockSQL is
// the reverse.
func packClockSQL(x string) string {
	return strings.ReplaceAll(`CASE
            WHEN @ GLOB '[0-9][0-9]:[0-5][0-9]:[0-5][0-9]' THEN substr(@, 1, 2) * 3600 + substr(@, 4, 2) * 60 + substr(@, 7, 2)
            WHEN @ GLOB '[0-9][0-9]:[0-5][0-9]' THEN -1 - substr(@, 1, 2) * 60 - substr(@, 4, 2)
            ELSE @ END`, "@", x)
}

func unpackClockSQL(x string) string {
	return strings.ReplaceAll(`CASE
            WHEN typeof(@) <> 'integer' THEN @
            WHEN @ >= 0 THEN printf('%02d:%02d:%02d', @ / 3600, @ / 60 % 60, @ % 60)
            ELSE printf('%02d:%02d', (-1 - @) / 60, (-1 - @) % 60) END`, "@", x)
}

const (
	visitKindCols = "operator, line_code, stop_name, direction, mode, times_source, is_realtime, source, measured_method, trip_agrees"
	delayKindCols = "operator, line_code, stop_name, direction, mode, line_id, agency, stop_id, times_source, is_realtime, is_delayed"
)

// kindMatchSQL compares the columns of a kind (alias k) with those of row,
// NULL being equal to NULL. defaults replaces NULL in a column.
func kindMatchSQL(cols, row string, defaults map[string]string) string {
	var b strings.Builder
	for _, c := range strings.Split(cols, ", ") {
		if c == "operator" {
			continue
		}
		fmt.Fprintf(&b, " AND k.%s IS %s", c, rowColSQL(row, c, defaults))
	}
	return b.String()
}

func rowColSQL(row, col string, defaults map[string]string) string {
	if d := defaults[col]; d != "" {
		return "COALESCE(" + row + "." + col + ", " + d + ")"
	}
	return row + "." + col
}

func kindValuesSQL(cols, row string, defaults map[string]string) string {
	var out []string
	for _, c := range strings.Split(cols, ", ") {
		if c != "operator" {
			out = append(out, rowColSQL(row, c, defaults))
		}
	}
	return strings.Join(out, ", ")
}

// What the columns of the former tables defaulted to when an INSERT left them
// out. A view passes them to its trigger as NULL.
var (
	visitDefaults = map[string]string{
		"direction": "''", "mode": "'bus'", "times_source": "''", "is_realtime": "1", "source": "'live'", "measured_method": "''",
	}
	delayDefaults = map[string]string{
		"direction": "''", "mode": "'bus'", "times_source": "''", "is_realtime": "1", "is_delayed": "0",
	}
)

// compactTablesSQL creates the tables, without the secondary indexes.
const compactTablesSQL = `
          CREATE TABLE IF NOT EXISTS operators (
            id INTEGER PRIMARY KEY,
            agency_id TEXT NOT NULL UNIQUE
          );
          CREATE TABLE IF NOT EXISTS vehicles (
            id INTEGER PRIMARY KEY,
            vehicle_id TEXT NOT NULL UNIQUE
          );
          CREATE TABLE IF NOT EXISTS visit_kinds (
            id INTEGER PRIMARY KEY,
            operator INTEGER NOT NULL,
            line_code TEXT NOT NULL,
            stop_name TEXT NOT NULL,
            direction TEXT,
            mode TEXT NOT NULL,
            times_source TEXT,
            is_realtime INTEGER,
            source TEXT,
            measured_method TEXT,
            trip_agrees INTEGER
          );
          CREATE INDEX IF NOT EXISTS idx_visit_kinds ON visit_kinds(operator, line_code, stop_name);
          CREATE TABLE IF NOT EXISTS visits (
            operator INTEGER NOT NULL,
            last_ts INTEGER NOT NULL,
            id INTEGER NOT NULL,
            kind INTEGER NOT NULL,
            vehicle INTEGER NOT NULL,
            dwell_ms INTEGER NOT NULL, -- last_ts - first_ts
            delay_mins INTEGER NOT NULL,
            sample_count INTEGER NOT NULL,
            scheduled,                 -- packed clock times, see packClockSQL
            actual,
            measured_delay_mins INTEGER,
            PRIMARY KEY (operator, last_ts, id)
          ) WITHOUT ROWID;
          CREATE TABLE IF NOT EXISTS delay_kinds (
            id INTEGER PRIMARY KEY,
            operator INTEGER NOT NULL,
            line_code TEXT NOT NULL,
            stop_name TEXT,
            direction TEXT,
            mode TEXT NOT NULL,
            line_id TEXT NOT NULL,
            agency TEXT,
            stop_id TEXT,
            times_source TEXT,
            is_realtime INTEGER,
            is_delayed INTEGER
          );
          CREATE INDEX IF NOT EXISTS idx_delay_kinds ON delay_kinds(operator, line_code, stop_name);
          CREATE TABLE IF NOT EXISTS delays (
            vehicle INTEGER NOT NULL,
            timestamp INTEGER NOT NULL,
            id INTEGER NOT NULL,
            kind INTEGER NOT NULL,
            delay_mins INTEGER,
            scheduled,
            actual,
            observed_after INTEGER, -- observed_at - timestamp
            PRIMARY KEY (vehicle, timestamp, id)
          ) WITHOUT ROWID;
`

// compactIndexesSQL: (kind, last_ts) finds a line's or a stop's visits, id
// the rows added since a rollup last ran.
const compactIndexesSQL = `
          CREATE INDEX IF NOT EXISTS idx_visits_kind_time ON visits(kind, last_ts);
          CREATE UNIQUE INDEX IF NOT EXISTS idx_visits_id ON visits(id);
          CREATE UNIQUE INDEX IF NOT EXISTS idx_delays_id ON delays(id);
`

// nextIDSQL never gives out an id a rollup has already passed, even when
// every row up to it has been pruned.
func nextIDSQL(table string, progress ...string) string {
	q := "(SELECT MAX(n) + 1 FROM (SELECT COALESCE(MAX(id), 0) AS n FROM " + table
	for _, p := range progress {
		q += " UNION ALL SELECT last_id FROM " + p
	}
	return q + "))"
}

// compactViewsSQL creates the views and their triggers.
func compactViewsSQL() string {
	r := strings.NewReplacer(
		"@visitSched", unpackClockSQL("v.scheduled"), "@visitActual", unpackClockSQL("v.actual"),
		"@delaySched", unpackClockSQL("d.scheduled"), "@delayActual", unpackClockSQL("d.actual"),
		"@packSched", packClockSQL("NEW.scheduled_time"), "@packActual", packClockSQL("NEW.actual_time"),
		"@visitCols", visitKindCols, "@delayCols", delayKindCols,
		"@visitVals", kindValuesSQL(visitKindCols, "NEW", visitDefaults), "@delayVals", kindValuesSQL(delayKindCols, "NEW", delayDefaults),
		"@visitMatch", kindMatchSQL(visitKindCols, "NEW", visitDefaults), "@delayMatch", kindMatchSQL(delayKindCols, "NEW", delayDefaults),
		"@nextVisit", nextIDSQL("visits", "hourly_visit_rollup_progress", "rail_rollup_progress", "rail_station_hourly_progress", "rail_trip_rollup_progress"),
		"@nextDelay", nextIDSQL("delays", "hourly_rollup_progress"),
	)
	return r.Replace(`
          CREATE VIEW IF NOT EXISTS stop_visits AS
          SELECT v.id AS id, w.vehicle_id AS vehicle_id, k.line_code AS line_code, k.direction AS direction, k.stop_name AS stop_name,
            v.last_ts - v.dwell_ms AS first_ts, v.last_ts AS last_ts, v.delay_mins AS delay_mins, v.sample_count AS sample_count,
            @visitSched AS scheduled_time, @visitActual AS actual_time,
            k.times_source AS times_source, k.is_realtime AS is_realtime, v.measured_delay_mins AS measured_delay_mins,
            k.source AS source, k.measured_method AS measured_method, k.trip_agrees AS trip_agrees,
            o.agency_id AS agency_id, k.mode AS mode
          FROM visits v
            LEFT JOIN operators o ON o.id = v.operator
            LEFT JOIN visit_kinds k ON k.id = v.kind
            LEFT JOIN vehicles w ON w.id = v.vehicle;

          CREATE TRIGGER IF NOT EXISTS stop_visits_insert INSTEAD OF INSERT ON stop_visits BEGIN
            INSERT OR IGNORE INTO operators (agency_id) VALUES (COALESCE(NEW.agency_id, 'mataro'));
            INSERT INTO vehicles (vehicle_id) SELECT NEW.vehicle_id WHERE NOT EXISTS (SELECT 1 FROM vehicles WHERE vehicle_id = NEW.vehicle_id);
            INSERT INTO visit_kinds (@visitCols)
              SELECT o.id, @visitVals FROM operators o
              WHERE o.agency_id = COALESCE(NEW.agency_id, 'mataro')
                AND NOT EXISTS (SELECT 1 FROM visit_kinds k WHERE k.operator = o.id@visitMatch);
            INSERT INTO visits (operator, last_ts, id, kind, vehicle, dwell_ms, delay_mins, sample_count, scheduled, actual, measured_delay_mins)
              VALUES (
                (SELECT id FROM operators WHERE agency_id = COALESCE(NEW.agency_id, 'mataro')),
                NEW.last_ts,
                COALESCE(NEW.id, @nextVisit),
                (SELECT k.id FROM operators o JOIN visit_kinds k ON k.operator = o.id WHERE o.agency_id = COALESCE(NEW.agency_id, 'mataro')@visitMatch),
                (SELECT id FROM vehicles WHERE vehicle_id = NEW.vehicle_id),
                NEW.last_ts - NEW.first_ts, NEW.delay_mins, NEW.sample_count,
                COALESCE(@packSched, ''), COALESCE(@packActual, ''),
                NEW.measured_delay_mins);
          END;

          CREATE TRIGGER IF NOT EXISTS stop_visits_delete INSTEAD OF DELETE ON stop_visits BEGIN
            DELETE FROM visits WHERE id = OLD.id;
          END;

          CREATE VIEW IF NOT EXISTS delay_logs AS
          SELECT d.id AS id, w.vehicle_id AS vehicle_id, k.line_id AS line_id, k.line_code AS line_code, k.agency AS agency,
            k.stop_id AS stop_id, k.stop_name AS stop_name, d.delay_mins AS delay_mins,
            @delaySched AS scheduled_time, @delayActual AS actual_time,
            k.is_realtime AS is_realtime, k.is_delayed AS is_delayed, d.timestamp AS timestamp, k.direction AS direction,
            k.times_source AS times_source, d.timestamp + d.observed_after AS observed_at,
            o.agency_id AS agency_id, k.mode AS mode
          FROM delays d
            LEFT JOIN delay_kinds k ON k.id = d.kind
            LEFT JOIN operators o ON o.id = k.operator
            LEFT JOIN vehicles w ON w.id = d.vehicle;

          CREATE TRIGGER IF NOT EXISTS delay_logs_insert INSTEAD OF INSERT ON delay_logs BEGIN
            INSERT OR IGNORE INTO operators (agency_id) VALUES (COALESCE(NEW.agency_id, 'mataro'));
            INSERT INTO vehicles (vehicle_id) SELECT COALESCE(NEW.vehicle_id, '') WHERE NOT EXISTS (SELECT 1 FROM vehicles WHERE vehicle_id = COALESCE(NEW.vehicle_id, ''));
            INSERT INTO delay_kinds (@delayCols)
              SELECT o.id, @delayVals FROM operators o
              WHERE o.agency_id = COALESCE(NEW.agency_id, 'mataro')
                AND NOT EXISTS (SELECT 1 FROM delay_kinds k WHERE k.operator = o.id@delayMatch);
            INSERT INTO delays (vehicle, timestamp, id, kind, delay_mins, scheduled, actual, observed_after)
              VALUES (
                (SELECT id FROM vehicles WHERE vehicle_id = COALESCE(NEW.vehicle_id, '')),
                NEW.timestamp,
                COALESCE(NEW.id, @nextDelay),
                (SELECT k.id FROM operators o JOIN delay_kinds k ON k.operator = o.id WHERE o.agency_id = COALESCE(NEW.agency_id, 'mataro')@delayMatch),
                COALESCE(NEW.delay_mins, 0),
                @packSched, @packActual,
                NEW.observed_at - NEW.timestamp);
          END;

          CREATE TRIGGER IF NOT EXISTS delay_logs_delete INSTEAD OF DELETE ON delay_logs BEGIN
            DELETE FROM delays WHERE id = OLD.id;
          END;
`)
}

// formatError says that this version does not work with a history file.
type formatError string

func (e formatError) Error() string { return string(e) }

const (
	errOldHistory = formatError("this history database is in the format from before version 10. " +
		"Convert it with `arribo migrate <old.db> <new.db>` and put the new file in its place (see OPERATIONS.md); the old file is never changed")
	errUnfinishedHistory = formatError("this history database is the unfinished output of `arribo migrate`. Run the same command again to finish it")
)

// checkFormat refuses files this version must not write to: the two big
// tables of older versions, and a conversion that was interrupted.
func (h *HistoryDB) checkFormat() error { return checkFormatOn(h.conn) }

func checkFormatOn(conn *sql.Conn) error {
	ctx := context.Background()
	var version int64
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case historyFormat:
		return nil
	case historyFormatBuilding:
		return errUnfinishedHistory
	case 0:
	default:
		return formatError(fmt.Sprintf("this history database has format %d, which this version does not know", version))
	}
	// The SQL text of a backup leaves the number out: the file is of this format
	// when the two big tables are, and it gets its number when it is opened
	// (createSchema).
	var compact int64
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('visits', 'delays', 'visit_kinds', 'delay_kinds')").Scan(&compact); err != nil {
		return err
	}
	if compact == 4 {
		return nil
	}
	var old int64
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE name IN ('delay_logs', 'stop_visits', 'vehicle_snapshots', 'hourly_line_stats')").Scan(&old); err != nil {
		return err
	}
	if old > 0 {
		return errOldHistory
	}
	return nil
}

// checkHistoryFile is checkFormat for a file nobody has opened yet. A file
// that does not exist or cannot be read is left for the worker to deal with.
func checkHistoryFile(path string) error {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	err := readHistoryFormat(path)
	var refused formatError
	if errors.As(err, &refused) {
		return err
	}
	return nil
}

// readHistoryFormat is checkFormat for a file that exists.
func readHistoryFormat(path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		return err
	}
	defer conn.Close()
	return checkFormatOn(conn)
}

// createSchema creates whatever a history file lacks. It must run after
// checkFormat. All or nothing: a new file left with tables but without its
// format number would be taken for one of an older version.
func (h *HistoryDB) createSchema(ctx context.Context) error {
	for _, q := range []string{historyPragmas, "BEGIN IMMEDIATE"} {
		if err := h.execCtx(ctx, q); err != nil {
			return err
		}
	}
	for _, q := range []string{compactTablesSQL, compactIndexesSQL, smallTablesSQL, compactViewsSQL(),
		"DROP TABLE IF EXISTS migration_state",
		fmt.Sprintf("PRAGMA user_version = %d", historyFormat),
		"COMMIT"} {
		if err := h.execCtx(ctx, q); err != nil {
			h.rollbackWriterCleanup()
			return err
		}
	}
	return nil
}
