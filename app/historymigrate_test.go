package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func openRawDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	registerSQLFunctions()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func execRaw(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("exec %s: %v", q, err)
	}
}

// rawRows returns each row of q as text, in sorted order.
func rawRows(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	rows, err := db.Query(q)
	if err != nil {
		t.Fatalf("query %s: %v", q, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatalf("columns %s: %v", q, err)
	}
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatalf("scan %s: %v", q, err)
		}
		out = append(out, fmt.Sprintf("%#v", vals))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows %s: %v", q, err)
	}
	slices.Sort(out)
	return out
}

var oldClocks = []any{"", "12:00", "07:05:09", "24:10", "about noon", nil}

// seedOldVisits and seedOldDelays add rows from..to-1 with several operators,
// vehicles and lines, and NULL wherever the old columns allowed it.
func seedOldVisits(t *testing.T, db *sql.DB, from, to int) {
	t.Helper()
	for i := from; i < to; i++ {
		ts := 1763546400000 + int64(i/2)*1000 // pairs share a timestamp
		orNull := func(every int, v any) any {
			if i%every == 0 {
				return nil
			}
			return v
		}
		execRaw(t, db, `INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count,
			scheduled_time, actual_time, times_source, is_realtime, measured_delay_mins, source, measured_method, trip_agrees, agency_id, mode)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]string{"2601", "2602", "", "T-9"}[i%4], []string{"L1", "L2", "R1"}[i%3], orNull(11, "0"), []string{"Rodalies", "Mataró"}[i%2],
			ts-int64(i%5)*100, ts, i%23-3, 1+i%4,
			oldClocks[i%len(oldClocks)], oldClocks[(i+1)%len(oldClocks)], orNull(13, "siri"), orNull(17, i%2),
			orNull(3, i%7), orNull(19, "live"), orNull(5, "gps"), orNull(2, i%2), []string{"mataro", "renfe_rodalies"}[i%2], []string{"bus", "rail"}[i%2])
	}
}

func seedOldDelays(t *testing.T, db *sql.DB, from, to int) {
	t.Helper()
	for i := from; i < to; i++ {
		ts := 1763546400000 + int64(i/2)*1000
		orNull := func(every int, v any) any {
			if i%every == 0 {
				return nil
			}
			return v
		}
		execRaw(t, db, `INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time,
			is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			[]string{"2601", "2602", "", "T-9"}[i%4], "1", []string{"L1", "L2", "R1"}[i%3], orNull(7, "Mataró Bus"),
			orNull(5, "S1"), orNull(9, "Rodalies"), orNull(29, i%23-3),
			oldClocks[i%len(oldClocks)], oldClocks[(i+1)%len(oldClocks)], orNull(17, i%2), orNull(31, i%2),
			ts, orNull(11, "1"), orNull(13, "siri"), orNull(3, ts+int64(i%50)), []string{"mataro", "renfe_rodalies"}[i%2], "bus")
	}
}

// fillSmallTables puts rows into every other table of an old file.
func fillSmallTables(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, name := range rawStrings(t, db, `SELECT name FROM sqlite_master WHERE type = 'table'
		AND name NOT LIKE 'sqlite_%' AND name NOT IN ('delay_logs', 'stop_visits', 'schema_migrations')`) {
		rows, err := db.Query("SELECT name, type, \"notnull\", pk FROM pragma_table_info(?)", name)
		if err != nil {
			t.Fatalf("columns of %s: %v", name, err)
		}
		type column struct {
			name, typ   string
			notNull, pk int
		}
		var cols []column
		for rows.Next() {
			var c column
			if err := rows.Scan(&c.name, &c.typ, &c.notNull, &c.pk); err != nil {
				t.Fatalf("column of %s: %v", name, err)
			}
			cols = append(cols, c)
		}
		rows.Close()
		n := 4
		if slices.ContainsFunc(cols, func(c column) bool { return c.name == "singleton" }) {
			n = 1
		}
		for i := range n {
			var names, marks []string
			var args []any
			for _, c := range cols {
				var v any
				switch {
				case c.name == "id":
					continue
				case c.name == "singleton":
					v = 1
				case c.name == "agency_id":
					v = "mataro"
				case i == 1 && c.notNull == 0 && c.pk == 0:
					v = nil
				case c.typ == "TEXT":
					v = fmt.Sprintf("%s-%d", c.name, i)
				case c.typ == "REAL":
					v = float64(i) + 0.25
				default:
					v = 1000 + i
				}
				names, marks, args = append(names, c.name), append(marks, "?"), append(args, v)
			}
			execRaw(t, db, "INSERT INTO "+name+" ("+strings.Join(names, ", ")+") VALUES ("+strings.Join(marks, ", ")+")", args...)
		}
	}
}

func rawStrings(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	rows, err := db.Query(q)
	if err != nil {
		t.Fatalf("query %s: %v", q, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatalf("scan %s: %v", q, err)
		}
		out = append(out, s)
	}
	return out
}

// newOldHistory creates a file of the format before version 10.
func newOldHistory(t *testing.T, path string) *sql.DB {
	t.Helper()
	ddl, err := os.ReadFile("testdata/history_format9.sql")
	if err != nil {
		t.Fatalf("read old schema: %v", err)
	}
	db := openRawDB(t, path)
	execRaw(t, db, string(ddl))
	execRaw(t, db, "INSERT INTO schema_migrations (name, applied_at) VALUES (?, 1)", validDelayRollupRepairMigration)
	return db
}

func migrateQuietly(ctx context.Context, oldPath, newPath string) error {
	return migrateHistory(ctx, oldPath, newPath, func(string, ...any) {})
}

func readFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b
}

// assertSameHistory compares every table of the old file with the new one.
func assertSameHistory(t *testing.T, oldDB, newDB *sql.DB) {
	t.Helper()
	tables := rawStrings(t, oldDB, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	for _, table := range tables {
		cols := strings.Join(rawStrings(t, oldDB, "SELECT name FROM pragma_table_info('"+table+"') ORDER BY name"), ", ")
		want := rawRows(t, oldDB, "SELECT "+cols+" FROM "+table)
		got := rawRows(t, newDB, "SELECT "+cols+" FROM "+table)
		if len(want) == 0 {
			t.Errorf("%s: nothing seeded", table)
		}
		diffRows(t, table, got, want)
	}
	const seq = "SELECT name, seq FROM sqlite_sequence WHERE name NOT IN ('delay_logs', 'stop_visits') ORDER BY name"
	diffRows(t, "sqlite_sequence", rawRows(t, newDB, seq), rawRows(t, oldDB, seq))
}

func TestMigrateHistoryCopiesEverythingAndResumes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SQLITE_TMPDIR", dir)
	oldPath, newPath := filepath.Join(dir, "old.db"), filepath.Join(dir, "new.db")
	oldDB := newOldHistory(t, oldPath)
	seedOldVisits(t, oldDB, 0, 600)
	seedOldDelays(t, oldDB, 0, 600)
	fillSmallTables(t, oldDB)
	execRaw(t, oldDB, "UPDATE sqlite_sequence SET seq = seq + 50 WHERE name = 'gps_gaps'")

	// Interrupted between the two big tables.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := migrateHistory(ctx, oldPath, newPath, func(format string, args ...any) {
		if strings.HasPrefix(format, "copying") && args[1] == "delay_logs" {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted migrate = %v, want context.Canceled", err)
	}
	if err := openSchemaErr(t, newPath); !errors.Is(err, errUnfinishedHistory) {
		t.Fatalf("opening an unfinished file = %v, want errUnfinishedHistory", err)
	}

	// Interrupted in the middle of a table, after some vehicles are through.
	newDB := openRawDB(t, newPath)
	execRaw(t, newDB, `CREATE TRIGGER stop_here BEFORE INSERT ON delays
		WHEN (SELECT vehicle_id FROM vehicles WHERE id = NEW.vehicle) = 'T-9' BEGIN SELECT RAISE(ABORT, 'stop here'); END`)
	if err := migrateQuietly(context.Background(), oldPath, newPath); err == nil || !strings.Contains(err.Error(), "stop here") {
		t.Fatalf("migrate with a failing insert = %v", err)
	}
	if got := rawStrings(t, newDB, "SELECT CAST(COUNT(*) AS TEXT) FROM delays")[0]; got == "0" || got == "600" {
		t.Fatalf("expected part of the delays to be copied, got %s", got)
	}
	execRaw(t, newDB, "DROP TRIGGER stop_here")

	// The old server went on writing and pruning meanwhile.
	seedOldVisits(t, oldDB, 600, 620)
	seedOldDelays(t, oldDB, 600, 620)
	execRaw(t, oldDB, "DELETE FROM stop_visits WHERE id <= 40")
	execRaw(t, oldDB, "DELETE FROM delay_logs WHERE id <= 40")

	before := readFileBytes(t, oldPath)
	if err := migrateQuietly(context.Background(), oldPath, newPath); err != nil {
		t.Fatalf("resumed migrate: %v", err)
	}
	if !bytes.Equal(before, readFileBytes(t, oldPath)) {
		t.Fatal("migrate changed the old file")
	}
	assertSameHistory(t, oldDB, newDB)

	// A second run on the finished file picks up what is new and drops what
	// was pruned, including the newest rows.
	seedOldVisits(t, oldDB, 620, 660)
	seedOldDelays(t, oldDB, 620, 660)
	execRaw(t, oldDB, "DELETE FROM stop_visits WHERE id <= 100 OR id > 655")
	execRaw(t, oldDB, "DELETE FROM delay_logs WHERE id <= 100 OR id > 655")
	execRaw(t, oldDB, "UPDATE vehicle_snapshots SET speed_kmh = 33 WHERE id = 1")
	execRaw(t, oldDB, "UPDATE hourly_rollup_progress SET last_id = 660")
	before = readFileBytes(t, oldPath)
	if err := migrateQuietly(context.Background(), oldPath, newPath); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	if !bytes.Equal(before, readFileBytes(t, oldPath)) {
		t.Fatal("the second migrate changed the old file")
	}
	assertSameHistory(t, oldDB, newDB)
	if err := newDB.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// The server opens the result and writes to it.
	t.Setenv("DB_PATH", newPath)
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("the server does not open the converted file")
	}
	for _, q := range []string{
		`INSERT INTO delay_logs (vehicle_id, line_id, line_code, stop_name, delay_mins, timestamp) VALUES ('after', '1', 'L1', 'Rodalies', 2, 1763547000000)`,
		`INSERT INTO stop_visits (vehicle_id, line_code, stop_name, first_ts, last_ts, delay_mins, sample_count) VALUES ('after', 'L1', 'Rodalies', 1763547000000, 1763547000000, 2, 1)`,
	} {
		if _, err := h.run(q); err != nil {
			t.Fatalf("write to the converted file: %v", err)
		}
	}
	row, err := h.get("SELECT id FROM delay_logs WHERE vehicle_id = 'after'")
	if err != nil || row == nil || row.Num("id") <= 660 {
		t.Fatalf("new delay id must be past what the rollup has seen: %s, %v", toJSON(row), err)
	}
	h.close()

	if err := migrateQuietly(context.Background(), oldPath, newPath); err == nil || !strings.Contains(err.Error(), "a server has already used it") {
		t.Fatalf("migrate onto a used file = %v, want a refusal", err)
	}
}

// vehicle_id was nullable in delay_logs.
func TestMigrateHistoryDelayWithoutVehicle(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SQLITE_TMPDIR", dir)
	oldPath := filepath.Join(dir, "old.db")
	oldDB := newOldHistory(t, oldPath)
	execRaw(t, oldDB, `INSERT INTO delay_logs (vehicle_id, line_id, line_code, timestamp) VALUES (NULL, '1', 'L1', 1763546400000)`)
	if err := migrateQuietly(context.Background(), oldPath, filepath.Join(dir, "new.db")); err != nil {
		t.Fatalf("migrate with a NULL vehicle_id: %v", err)
	}
}

func TestMigrateHistoryRefuses(t *testing.T) {
	refuse := func(name, want string, prepare func(t *testing.T, oldDB *sql.DB, dir string) (newPath string)) {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("SQLITE_TMPDIR", dir)
			oldPath := filepath.Join(dir, "old.db")
			oldDB := newOldHistory(t, oldPath)
			seedOldVisits(t, oldDB, 0, 5)
			newPath := prepare(t, oldDB, dir)
			before := readFileBytes(t, oldPath)
			var newBefore []byte
			if _, err := os.Stat(newPath); err == nil {
				newBefore = readFileBytes(t, newPath)
			}
			err := migrateQuietly(context.Background(), oldPath, newPath)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("migrate = %v, want an error with %q", err, want)
			}
			if !bytes.Equal(before, readFileBytes(t, oldPath)) {
				t.Fatal("the refused migrate changed the old file")
			}
			if newBefore != nil && !bytes.Equal(newBefore, readFileBytes(t, newPath)) {
				t.Fatal("the refused migrate changed the existing new file")
			}
		})
	}
	fresh := func(dir string) string { return filepath.Join(dir, "new.db") }
	refuse("same file", "are the same", func(t *testing.T, _ *sql.DB, dir string) string {
		return filepath.Join(dir, "old.db")
	})
	refuse("foreign file", "not the output of an earlier conversion", func(t *testing.T, _ *sql.DB, dir string) string {
		execRaw(t, openRawDB(t, fresh(dir)), "CREATE TABLE mine (x)")
		return fresh(dir)
	})
	refuse("no repair marker", "lacks a repair", func(t *testing.T, oldDB *sql.DB, dir string) string {
		execRaw(t, oldDB, "DELETE FROM schema_migrations")
		return fresh(dir)
	})
	refuse("missing column", "no column delay_logs.observed_at", func(t *testing.T, oldDB *sql.DB, dir string) string {
		execRaw(t, oldDB, "ALTER TABLE delay_logs DROP COLUMN observed_at")
		return fresh(dir)
	})
}

func TestMigrateCheckSaysWhetherTheFileCanBeUsed(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SQLITE_TMPDIR", dir)
	oldPath, newPath := filepath.Join(dir, "old.db"), filepath.Join(dir, "new.db")
	seedOldVisits(t, newOldHistory(t, oldPath), 0, 5)
	if err := migrateQuietly(context.Background(), oldPath, newPath); err != nil {
		t.Fatal(err)
	}
	junk := filepath.Join(dir, "junk.db")
	if err := os.WriteFile(junk, bytes.Repeat([]byte("not a database "), 100), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{oldPath: 1, newPath: 0, junk: 1, filepath.Join(dir, "missing.db"): 0} {
		if got := runMigrate([]string{"--check", path}); got != want {
			t.Errorf("migrate --check %s = %d, want %d", filepath.Base(path), got, want)
		}
	}
}

// A new file whose first start was cut short is still a new file.
func TestSchemaIsCreatedWholeOrNotAtAll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.db")
	db := openRawDB(t, path)
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &HistoryDB{dbPath: path, db: db, conn: conn}
	h.queryHook = func(q string) {
		if strings.HasPrefix(q, "PRAGMA user_version") {
			cancel()
		}
	}
	if err := h.createSchema(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("createSchema = %v, want context.Canceled", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := openSchemaErr(t, path); err != nil {
		t.Fatalf("the next start: %v", err)
	}
}
