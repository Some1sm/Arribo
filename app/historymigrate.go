package main

// `arribo migrate <old.db> <new.db>` converts a history database from before
// format 10. The old file is only read, and may be in use by a running
// server.
//
// The conversion works in short steps and can be stopped and repeated: a
// second run continues, or, when the new file is complete but no server has
// used it yet, copies what the old file has gained since. So the long run can
// happen while the old server is up, and only the short one while it is down.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/maphash"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"arribo/internal/sqlitec"
)

// migrateStepRows is about how many rows one transaction copies.
const migrateStepRows = 50000

type historyMigration struct {
	ctx  context.Context
	conn *sql.Conn
	log  func(format string, args ...any)
}

func runMigrate(args []string) int {
	if len(args) == 2 && args[0] == "--check" {
		return checkMigrated(args[1])
	}
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: arribo migrate <old.db> <new.db>\n       arribo migrate --check <file.db>")
		return 2
	}
	start := time.Now()
	logf := func(format string, a ...any) {
		fmt.Printf("%6.1fs  %s\n", time.Since(start).Seconds(), fmt.Sprintf(format, a...))
	}
	if err := migrateHistory(context.Background(), args[0], args[1], logf); err != nil {
		fmt.Fprintf(os.Stderr, "migrate: %s\n", err.Error())
		return 1
	}
	return 0
}

// checkMigrated is 0 when this version can work with the history file, or
// would create it. The deploy asks before it replaces the running server.
func checkMigrated(path string) int {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Println("no history file yet")
		return 0
	}
	if err == nil {
		err = readHistoryFormat(path)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "migrate: %s\n", err.Error())
		return 1
	}
	fmt.Println("the history file has the current format")
	return 0
}

func migrateHistory(ctx context.Context, oldPath, newPath string, logf func(string, ...any)) (err error) {
	oldInfo, err := os.Stat(oldPath)
	if err != nil {
		return err
	}
	if newInfo, statErr := os.Stat(newPath); statErr == nil && os.SameFile(oldInfo, newInfo) {
		return errors.New("the old and the new file are the same")
	}
	// Large sorts go to a file next to the new database: the container has no
	// /tmp.
	if os.Getenv("SQLITE_TMPDIR") == "" {
		if err := os.Setenv("SQLITE_TMPDIR", filepath.Dir(newPath)); err != nil {
			return err
		}
	}
	registerSQLFunctions()
	db, err := sql.Open("sqlite", newPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	m := &historyMigration{ctx: ctx, conn: conn, log: logf}
	return m.run(oldPath, newPath)
}

func (m *historyMigration) exec(q string, args ...any) error {
	_, err := m.conn.ExecContext(m.ctx, q, args...)
	return err
}

func (m *historyMigration) num(q string, args ...any) (int64, error) {
	var n sql.NullInt64
	err := m.conn.QueryRowContext(m.ctx, q, args...).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n.Int64, err
}

func (m *historyMigration) tx(fn func() error) error {
	if err := m.exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	if err := fn(); err != nil {
		_, _ = m.conn.ExecContext(context.Background(), "ROLLBACK")
		return err
	}
	return m.exec("COMMIT")
}

func (m *historyMigration) run(oldPath, newPath string) error {
	uri := "file:" + strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(filepath.ToSlash(oldPath)) + "?mode=ro"
	if err := m.exec("ATTACH DATABASE ? AS old", uri); err != nil {
		return fmt.Errorf("open %s: %w", oldPath, err)
	}
	if err := m.checkOld(); err != nil {
		return err
	}
	if err := m.prepareNew(); err != nil {
		return err
	}
	for _, q := range []string{"PRAGMA cache_size = -32000", "PRAGMA temp_store = FILE", "PRAGMA wal_autocheckpoint = 2000"} {
		if err := m.exec(q); err != nil {
			return err
		}
	}
	if err := m.copyBig(); err != nil {
		return err
	}
	// Everything from here on sees one state of the old file.
	if err := m.tx(func() error {
		if err := m.catchUp(); err != nil {
			return err
		}
		if err := m.copySmall(); err != nil {
			return err
		}
		if err := m.verify(); err != nil {
			return err
		}
		m.log("collecting statistics")
		return m.exec("ANALYZE main")
	}); err != nil {
		return err
	}
	if err := m.exec(fmt.Sprintf("PRAGMA main.user_version = %d", historyFormat)); err != nil {
		return err
	}
	if err := m.exec("PRAGMA main.wal_checkpoint(TRUNCATE)"); err != nil {
		return err
	}
	size := func(schema string) float64 {
		pages, _ := m.num("PRAGMA " + schema + ".page_count")
		bytes, _ := m.num("PRAGMA " + schema + ".page_size")
		return float64(pages*bytes) / 1e6
	}
	m.log("done: %s is complete (%.0f MB, the old file %.0f MB)", newPath, size("main"), size("old"))
	return nil
}

// checkOld makes sure the old file has the last shape of its format. An
// older one is brought there by starting the last version that used it.
func (m *historyMigration) checkOld() error {
	version, err := m.num("PRAGMA old.user_version")
	if err != nil {
		return err
	}
	if version != 0 {
		return fmt.Errorf("the old file already has format %d", version)
	}
	for _, t := range bigTables {
		cols, err := m.columns("old", t.view)
		if err != nil {
			return err
		}
		want, err := t.columnNames()
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, c := range cols {
			have[c] = true
		}
		for _, c := range want {
			if !have[c] {
				return fmt.Errorf("the old file has no column %s.%s: start the last version before format 10 on it once, then convert it", t.view, c)
			}
		}
	}
	repaired, err := m.num("SELECT COUNT(*) FROM old.schema_migrations WHERE name = ?", validDelayRollupRepairMigration)
	if err != nil {
		return err
	}
	if repaired == 0 {
		return errors.New("the old file lacks a repair: start the last version before format 10 on it once, then convert it")
	}
	return nil
}

func (m *historyMigration) columns(schema, table string) ([]string, error) {
	rows, err := m.conn.QueryContext(m.ctx, "SELECT name FROM pragma_table_info(?, ?)", table, schema)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// mainPragmas are the usual settings, for the new file only: without a schema
// name some of them would also apply to the attached old file.
var mainPragmas = strings.ReplaceAll(historyPragmas, "PRAGMA ", "PRAGMA main.")

func (m *historyMigration) prepareNew() error {
	version, err := m.num("PRAGMA main.user_version")
	if err != nil {
		return err
	}
	tables, err := m.num("SELECT COUNT(*) FROM main.sqlite_master")
	if err != nil {
		return err
	}
	state, err := m.num("SELECT COUNT(*) FROM main.sqlite_master WHERE name = 'migration_state'")
	if err != nil {
		return err
	}
	switch {
	case version == 0 && tables == 0:
		m.log("creating the new file")
		if err := m.exec(mainPragmas); err != nil {
			return err
		}
		return m.tx(func() error {
			return m.exec(compactTablesSQL + migrationStateSQL + fmt.Sprintf("PRAGMA main.user_version = %d", historyFormatBuilding))
		})
	case state == 0:
		return errors.New("the new file exists and is not the output of an earlier conversion, or a server has already used it")
	}
	m.log("continuing with the file of the last run")
	if err := m.exec(mainPragmas); err != nil {
		return err
	}
	return m.exec(fmt.Sprintf("PRAGMA user_version = %d", historyFormatBuilding))
}

// migration_state holds, per table, the highest id of the first copy
// ("max:<table>"), the end of the last step ("at:<table>:<run>") and whether
// the copy is complete ("done:<table>"). The server drops it on first use.
const migrationStateSQL = `
          CREATE TABLE migration_state (name TEXT PRIMARY KEY, value INTEGER NOT NULL) WITHOUT ROWID;
`

func (m *historyMigration) state(name string) (int64, error) {
	return m.num("SELECT value FROM migration_state WHERE name = ?", name)
}

func (m *historyMigration) setState(name string, v int64) error {
	return m.exec("INSERT INTO migration_state (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value", name, v)
}

// bigTable describes how rows of a former table become rows of a compact one.
type bigTable struct {
	view, table, kinds, kindCols string
	tsCol                        string
	runCol                       string // the text column rows are clustered by first
	insert                       string // INSERT ... SELECT, up to the WHERE clause
	order                        string
}

func (t bigTable) columnNames() ([]string, error) {
	switch t.view {
	case "stop_visits":
		return strings.Split("id,vehicle_id,line_code,direction,stop_name,first_ts,last_ts,delay_mins,sample_count,scheduled_time,actual_time,times_source,is_realtime,measured_delay_mins,source,measured_method,trip_agrees,agency_id,mode", ","), nil
	case "delay_logs":
		return strings.Split("id,vehicle_id,line_id,line_code,agency,stop_id,stop_name,delay_mins,scheduled_time,actual_time,is_realtime,is_delayed,timestamp,direction,times_source,observed_at,agency_id,mode", ","), nil
	}
	return nil, fmt.Errorf("unknown table %s", t.view)
}

var bigTables = []bigTable{
	{
		view: "stop_visits", table: "visits", kinds: "visit_kinds", kindCols: visitKindCols, tsCol: "last_ts", runCol: "agency_id",
		insert: `INSERT INTO visits (operator, last_ts, id, kind, vehicle, dwell_ms, delay_mins, sample_count, scheduled, actual, measured_delay_mins)
          SELECT o.id, v.last_ts, v.id, k.id, w.id, v.last_ts - v.first_ts, v.delay_mins, v.sample_count, ` +
			packClockSQL("v.scheduled_time") + `, ` + packClockSQL("v.actual_time") + `, v.measured_delay_mins
          FROM old.stop_visits v CROSS JOIN operators o ON o.agency_id = v.agency_id CROSS JOIN vehicles w ON w.vehicle_id = v.vehicle_id
            LEFT JOIN visit_kinds k ON k.operator = o.id` + kindMatchSQL(visitKindCols, "v", nil),
		order: "v.last_ts, v.id",
	},
	{
		view: "delay_logs", table: "delays", kinds: "delay_kinds", kindCols: delayKindCols, tsCol: "timestamp", runCol: "vehicle_id",
		insert: `INSERT INTO delays (vehicle, timestamp, id, kind, delay_mins, scheduled, actual, observed_after)
          SELECT w.id, v.timestamp, v.id, k.id, v.delay_mins, ` +
			packClockSQL("v.scheduled_time") + `, ` + packClockSQL("v.actual_time") + `, v.observed_at - v.timestamp
          FROM old.delay_logs v CROSS JOIN operators o ON o.agency_id = v.agency_id CROSS JOIN vehicles w ON w.vehicle_id = COALESCE(v.vehicle_id, '')
            LEFT JOIN delay_kinds k ON k.operator = o.id` + kindMatchSQL(delayKindCols, "v", nil),
		order: "v.timestamp, v.id",
	},
}

// copyRows copies the rows a WHERE clause over v selects, adding the
// operators, vehicles and kinds they need.
func (m *historyMigration) copyRows(t bigTable, where string, args ...any) (int64, error) {
	from := " FROM old." + t.view + " v " + where
	for _, q := range []string{
		"INSERT OR IGNORE INTO operators (agency_id) SELECT DISTINCT v.agency_id" + from,
		"INSERT OR IGNORE INTO vehicles (vehicle_id) SELECT DISTINCT COALESCE(v.vehicle_id, '')" + from,
		"INSERT INTO " + t.kinds + " (" + t.kindCols + ") SELECT o.id, d." + strings.ReplaceAll(strings.TrimPrefix(t.kindCols, "operator, "), ", ", ", d.") +
			" FROM (SELECT DISTINCT v.agency_id, " + kindValuesSQL(t.kindCols, "v", nil) + from + ") d JOIN operators o ON o.agency_id = d.agency_id" +
			" WHERE NOT EXISTS (SELECT 1 FROM " + t.kinds + " k WHERE k.operator = o.id" + kindMatchSQL(t.kindCols, "d", nil) + ")",
	} {
		if err := m.exec(q, args...); err != nil {
			return 0, err
		}
	}
	res, err := m.conn.ExecContext(m.ctx, t.insert+" "+where+" ORDER BY "+t.order, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// copyBig copies the rows that existed when the first run began, in the order
// they are stored, which fills the pages completely.
func (m *historyMigration) copyBig() error {
	for _, t := range bigTables {
		done, err := m.state("done:" + t.table)
		if err != nil {
			return err
		}
		if done != 0 {
			continue
		}
		maxID, err := m.state("max:" + t.table)
		if err != nil {
			return err
		}
		if maxID == 0 {
			if maxID, err = m.num("SELECT MAX(id) FROM old." + t.view); err != nil {
				return err
			}
			if err := m.setState("max:"+t.table, maxID); err != nil {
				return err
			}
		}
		total, err := m.num("SELECT COUNT(*) FROM old." + t.view)
		if err != nil {
			return err
		}
		m.log("copying %d rows of %s", total, t.view)
		if err := m.copyRuns(t, maxID); err != nil {
			return err
		}
		if err := m.setState("done:"+t.table, 1); err != nil {
			return err
		}
	}
	m.log("creating the indexes")
	return m.exec(compactIndexesSQL)
}

func (m *historyMigration) copyRuns(t bigTable, maxID int64) error {
	runs, err := m.texts("SELECT DISTINCT COALESCE(" + t.runCol + ", '') FROM old." + t.view + " ORDER BY 1")
	if err != nil {
		return err
	}
	// Give the runs ascending ids, so each is appended after the last.
	lookup := map[string]string{"agency_id": "operators", "vehicle_id": "vehicles"}[t.runCol]
	for _, run := range runs {
		if err := m.exec("INSERT OR IGNORE INTO "+lookup+" ("+t.runCol+") VALUES (?)", run); err != nil {
			return err
		}
	}
	for _, run := range runs {
		runID, err := m.num("SELECT id FROM "+lookup+" WHERE "+t.runCol+" = ?", run)
		if err != nil {
			return err
		}
		key := fmt.Sprintf("at:%s:%d", t.table, runID)
		of := "WHERE v." + t.runCol + " = ?"
		if run == "" {
			of = "WHERE COALESCE(v." + t.runCol + ", '') = ?"
		}
		last, err := m.num("SELECT MAX(v."+t.tsCol+") FROM old."+t.view+" v "+of, run)
		if err != nil {
			return err
		}
		from, err := m.state(key)
		if err != nil {
			return err
		}
		if from == 0 {
			if from, err = m.num("SELECT MIN(v."+t.tsCol+") FROM old."+t.view+" v "+of, run); err != nil {
				return err
			}
		}
		for from <= last {
			// A step ends at the time of its last row, so rows of the same
			// moment stay together.
			to, err := m.num("SELECT v."+t.tsCol+" FROM old."+t.view+" v "+of+" AND v."+t.tsCol+" >= ? ORDER BY v."+t.tsCol+" LIMIT 1 OFFSET ?", run, from, migrateStepRows)
			if err != nil {
				return err
			}
			if to == 0 {
				to = last
			}
			if err := m.tx(func() error {
				if _, err := m.copyRows(t, of+" AND v."+t.tsCol+" >= ? AND v."+t.tsCol+" <= ? AND v.id <= ?", run, from, to, maxID); err != nil {
					return err
				}
				return m.setState(key, to+1)
			}); err != nil {
				return err
			}
			from = to + 1
		}
	}
	return nil
}

func (m *historyMigration) texts(q string) ([]string, error) {
	rows, err := m.conn.QueryContext(m.ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// catchUp adds the rows the old file has gained since the first copy and
// removes those it has pruned.
func (m *historyMigration) catchUp() error {
	for _, t := range bigTables {
		newest, err := m.num("SELECT MAX(id) FROM " + t.table)
		if err != nil {
			return err
		}
		added, err := m.copyRows(t, "WHERE v.id > ?", newest)
		if err != nil {
			return err
		}
		res, err := m.conn.ExecContext(m.ctx, "DELETE FROM "+t.table+" WHERE id NOT IN (SELECT id FROM old."+t.view+")")
		if err != nil {
			return err
		}
		removed, _ := res.RowsAffected()
		m.log("%s: %d rows added since, %d removed", t.view, added, removed)
	}
	return m.exec("DELETE FROM vehicles WHERE id NOT IN (SELECT vehicle FROM visits) AND id NOT IN (SELECT vehicle FROM delays)")
}

// copySmall copies the other tables whole.
func (m *historyMigration) copySmall() error {
	if err := m.exec(smallTablesSQL + compactViewsSQL()); err != nil {
		return err
	}
	tables, err := m.smallTables()
	if err != nil {
		return err
	}
	for _, t := range tables {
		cols, err := m.columns("main", t)
		if err != nil {
			return err
		}
		list := strings.Join(cols, ", ")
		if err := m.exec("DELETE FROM main." + t); err != nil {
			return err
		}
		if err := m.exec("INSERT INTO main." + t + " (" + list + ") SELECT " + list + " FROM old." + t); err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
	}
	// Ids of deleted rows must not be given out again.
	in := "('" + strings.Join(tables, "', '") + "')"
	return m.exec("DELETE FROM main.sqlite_sequence WHERE name IN " + in + ";" +
		"INSERT INTO main.sqlite_sequence (name, seq) SELECT name, seq FROM old.sqlite_sequence WHERE name IN " + in)
}

// smallTables lists the tables both files have besides the big ones.
func (m *historyMigration) smallTables() ([]string, error) {
	return m.texts(`SELECT name FROM main.sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
          AND name NOT IN ('operators', 'vehicles', 'visit_kinds', 'visits', 'delay_kinds', 'delays', 'migration_state')
          AND name IN (SELECT name FROM old.sqlite_master WHERE type = 'table') ORDER BY name`)
}

// verify compares every value of every table: the number of rows and the sum
// of a hash per row, which does not depend on their order.
func (m *historyMigration) verify() error {
	tables, err := m.smallTables()
	if err != nil {
		return err
	}
	seed := maphash.MakeSeed()
	total := 0
	check := func(table string, cols []string) error {
		list := strings.Join(cols, ", ")
		oldList := list
		if table == "delay_logs" { // NULL there became the vehicle without a name
			oldList = strings.Replace(list, "vehicle_id", "CASE WHEN vehicle_id IS NULL THEN '' ELSE vehicle_id END", 1)
		}
		oldRows, oldSum, err := m.checksum(seed, "SELECT "+oldList+" FROM old."+table)
		if err != nil {
			return err
		}
		newRows, newSum, err := m.checksum(seed, "SELECT "+list+" FROM main."+table)
		if err != nil {
			return err
		}
		if oldRows != newRows || oldSum != newSum {
			return fmt.Errorf("%s differs after copying: %d rows in the old file, %d in the new one", table, oldRows, newRows)
		}
		total += newRows
		return nil
	}
	m.log("comparing every value of both files")
	for _, t := range bigTables {
		cols, err := t.columnNames()
		if err != nil {
			return err
		}
		if err := check(t.view, cols); err != nil {
			return err
		}
	}
	for _, t := range tables {
		cols, err := m.columns("main", t)
		if err != nil {
			return err
		}
		if err := check(t, cols); err != nil {
			return err
		}
	}
	m.log("%d rows are identical", total)
	return nil
}

func (m *historyMigration) checksum(seed maphash.Seed, q string) (rows int, sum uint64, err error) {
	cols := strings.Count(q[:strings.Index(q, " FROM ")], ",") + 1
	var buf []byte
	err = withDriverConn(m.conn, func(c *sqlitec.Conn) error {
		return c.Each(m.ctx, q, []driver.NamedValue{}, func(w *sqlitec.Row) bool {
			buf = buf[:0]
			for i := range cols {
				switch {
				case w.Null(i):
					buf = append(buf, 0)
				case w.IsText(i):
					b := w.Bytes(i)
					buf = append(binary.NativeEndian.AppendUint32(append(buf, 1), uint32(len(b))), b...)
				default:
					buf = binary.NativeEndian.AppendUint64(append(buf, 2), math.Float64bits(w.Float(i)))
				}
			}
			rows++
			sum += maphash.Bytes(seed, buf)
			return true
		})
	})
	return rows, sum, err
}
