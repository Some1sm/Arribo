package sqlitec

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

var madrid = func() *time.Location {
	l, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		panic(err)
	}
	return l
}()

func num(v driver.Value) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), x != 0
	case float64:
		return x, x != 0 && !math.IsNaN(x)
	}
	return 0, false
}

func goLocal(layout, empty string) Function {
	return func(a []driver.Value) (driver.Value, error) {
		if s, ok := a[0].(string); ok {
			return "go:" + s, nil
		}
		f, ok := num(a[0])
		if !ok {
			return empty, nil
		}
		if math.IsInf(f, 0) || math.Abs(f) > 8.64e15 {
			return nil, errors.New("Invalid time value")
		}
		return time.UnixMilli(int64(f)).In(madrid).Format(layout), nil
	}
}

func init() {
	RegisterLocalTime("t_hour", "t_datetime", madrid, goLocal("15", "00"), goLocal("2006-01-02 15:04:05", ""))
	RegisterFunction("t_echo", 1, func(a []driver.Value) (driver.Value, error) { return a[0], nil })
	RegisterFunction("t_fail", 1, func(a []driver.Value) (driver.Value, error) { return nil, errors.New("no good") })
	RegisterFunction("t_panic", 1, func(a []driver.Value) (driver.Value, error) { panic("boom") })
}

func open(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open(DriverName, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	return db
}

func TestValuesRoundTrip(t *testing.T) {
	db := open(t, ":memory:")
	if _, err := db.Exec("CREATE TABLE v(a, b TIMESTAMP, c TEXT)"); err != nil {
		t.Fatal(err)
	}
	vals := []any{nil, int64(0), int64(math.MinInt64), 1.5, math.Inf(1), "", "Plaça de les Tereses", "a\x00b", []byte{0, 1, 255}, strings.Repeat("ñ", 100000)}
	for i, v := range vals {
		if _, err := db.Exec("INSERT INTO v VALUES (?, ?, ?)", v, "2026-12-22", i); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Query("SELECT a, b FROM v ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	i := 0
	for ; rows.Next(); i++ {
		var a, b any
		if err := rows.Scan(&a, &b); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, vals[i]) {
			t.Errorf("row %d: got %#v", i, a)
		}
		if b != "2026-12-22" {
			t.Errorf("row %d: declared type changed the value: %#v", i, b)
		}
	}
	if rows.Err() != nil || i != len(vals) {
		t.Fatalf("%d rows, %v", i, rows.Err())
	}
}

func TestBatchBoundaries(t *testing.T) {
	db := open(t, ":memory:")
	// Rows of growing size cross both buffer sizes many times.
	const q = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 3000)
	           SELECT i, substr(replace(hex(zeroblob(5000)), '0', 'x'), 1, (i * 37) % 9001), i * 0.5 FROM n`
	rows, err := db.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
		var i int
		var s string
		var f float64
		if err := rows.Scan(&i, &s, &f); err != nil {
			t.Fatal(err)
		}
		if i != n || len(s) != (n*37)%9001 || f != float64(n)/2 {
			t.Fatalf("row %d: %d %d %v", n, i, len(s), f)
		}
	}
	if n != 3000 || rows.Err() != nil {
		t.Fatal(n, rows.Err())
	}
}

func TestLocalTimeMatchesGo(t *testing.T) {
	db := open(t, ":memory:")
	check := func(v any) {
		t.Helper()
		var h, d string
		err := db.QueryRow("SELECT t_hour(?), t_datetime(?)", v, v).Scan(&h, &d)
		wh, e1 := goLocal("15", "00")([]driver.Value{v})
		wd, _ := goLocal("2006-01-02 15:04:05", "")([]driver.Value{v})
		if e1 != nil {
			if err == nil || !strings.Contains(err.Error(), "Invalid time value") {
				t.Errorf("%v: want an error, got %v", v, err)
			}
			return
		}
		if err != nil || h != wh || d != wd {
			t.Errorf("%v: got %q %q %v, want %v %v", v, h, d, err, wh, wd)
		}
	}
	for _, v := range []any{nil, int64(0), 0.0, "text", int64(1), 1.9, -1.9, int64(-1), int64(8640000000000000), 8.65e15, math.Inf(1),
		int64(4102444799999), int64(4102444800000), 1797886146000.0} {
		check(v)
	}
	// Every hour around each offset change up to 2099, one day per month.
	changes := 0
	for y := 1970; y < 2100; y++ {
		for m := 1; m <= 12; m++ {
			t0 := time.Date(y, time.Month(m), 1+(y*m)%28, 0, 0, 0, 0, time.UTC)
			check(t0.UnixMilli() + int64(y*m*7919)%86400000)
		}
		for h := range int64(366 * 24) {
			at := time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC).Unix() + h*3600
			_, before := time.Unix(at-1, 0).In(madrid).Zone()
			_, after := time.Unix(at, 0).In(madrid).Zone()
			if before == after {
				continue
			}
			changes++
			for _, off := range []int64{-3600000, -1, 0, 1, 3599999, 3600000} {
				check(at*1000 + off)
			}
		}
	}
	if changes < 200 {
		t.Fatalf("only %d offset changes tested", changes)
	}
}

func TestFunctionsAndErrors(t *testing.T) {
	db := open(t, ":memory:")
	for _, v := range []any{nil, int64(7), 2.5, "Mataró"} {
		var got any
		if err := db.QueryRow("SELECT t_echo(?)", v).Scan(&got); err != nil || !reflect.DeepEqual(got, v) {
			t.Errorf("%#v came back as %#v, %v", v, got, err)
		}
	}
	for q, want := range map[string]string{
		"SELECT t_fail(1)":        "no good",
		"SELECT t_panic(1)":       "boom",
		"SELECT * FROM missing":   "SQL logic error: no such table: missing (1)",
		"SELECT ?, ?":             "missing argument",
		"INSERT INTO nothing SET": "syntax error",
	} {
		if _, err := db.Exec(q); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Exec %s: %v", q, err)
		}
		if rows, err := db.Query(q); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Query %s: %v", q, err)
			if rows != nil {
				rows.Close()
			}
		}
	}
	if _, err := db.Exec("CREATE TABLE u(a UNIQUE); INSERT INTO u VALUES (?); INSERT INTO u VALUES (?), (?)", 1, 2, 3); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT sum(a) FROM u").Scan(&n); err != nil || n != 6 {
		t.Fatal(n, err)
	}
	_, err := db.Exec("INSERT INTO u VALUES (1)")
	var se *Error
	if !errors.As(err, &se) || se.Code() != 2067 {
		t.Fatalf("unique violation: %v", err)
	}
	// An error after some rows: the rows come first.
	rows, err := db.Query("SELECT CASE WHEN a = 3 THEN t_fail(a) ELSE a END FROM u ORDER BY a")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for rows.Next() {
		seen++
	}
	if seen != 2 || rows.Err() == nil || !strings.Contains(rows.Err().Error(), "no good") {
		t.Fatal(seen, rows.Err())
	}
}

func TestPragmasApplied(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a b.db")
	w := open(t, p)
	if _, err := w.Exec("PRAGMA journal_mode=WAL; CREATE TABLE t(a); INSERT INTO t VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	r := open(t, "file:"+p+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-4096)")
	for q, want := range map[string]int{"PRAGMA busy_timeout": 5000, "PRAGMA temp_store": 2, "PRAGMA cache_size": -4096} {
		var got int
		if err := r.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %d, %v", q, got, err)
		}
	}
	if _, err := r.Exec("INSERT INTO t VALUES (2)"); err == nil || !strings.Contains(err.Error(), "readonly") {
		t.Errorf("read-only connection wrote: %v", err)
	}
}

const endless = "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n) SELECT count(*) FROM n"

func TestContextStopsAStatement(t *testing.T) {
	db := open(t, ":memory:")
	for i := range 30 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i)*200*time.Microsecond)
		var n int
		err := db.QueryRowContext(ctx, endless).Scan(&n)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("query: %v", err)
		}
		ctx, cancel = context.WithTimeout(context.Background(), time.Millisecond)
		_, err = db.ExecContext(ctx, endless)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("exec: %v", err)
		}
		// The interrupt must not leak into the next statement.
		if err := db.QueryRow("SELECT count(*) FROM (WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 20000) SELECT i FROM n)").Scan(&n); err != nil || n != 20000 {
			t.Fatalf("next statement: %d %v", n, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rows, err := db.QueryContext(ctx, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n) SELECT i FROM n")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; rows.Next(); i++ {
		if i == 10000 {
			cancel()
		}
	}
	if !errors.Is(rows.Err(), context.Canceled) {
		t.Fatal(rows.Err())
	}
}

func TestStatementReuse(t *testing.T) {
	db := open(t, ":memory:")
	if _, err := db.Exec("CREATE TABLE t(a)"); err != nil {
		t.Fatal(err)
	}
	for i := range 3 * stmtCacheSize {
		if _, err := db.Exec("INSERT INTO t VALUES (?)", i); err != nil {
			t.Fatal(err)
		}
		var a int
		if err := db.QueryRow(fmt.Sprintf("SELECT a FROM t WHERE rowid = %d", i+1)).Scan(&a); err != nil || a != i {
			t.Fatal(a, err)
		}
	}
	const all = "SELECT * FROM t LIMIT 1"
	cols := func() int {
		rows, err := db.Query(all)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		c, _ := rows.Columns()
		for rows.Next() {
			dst := make([]any, len(c))
			for i := range dst {
				dst[i] = new(any)
			}
			if err := rows.Scan(dst...); err != nil {
				t.Fatal(err)
			}
		}
		return len(c)
	}
	if n := cols(); n != 1 {
		t.Fatal(n)
	}
	// The kept statement must notice a changed table.
	if _, err := db.Exec("ALTER TABLE t ADD COLUMN b DEFAULT 5"); err != nil {
		t.Fatal(err)
	}
	if n := cols(); n != 2 {
		t.Fatalf("%d columns after ALTER TABLE", n)
	}
	// Two open result sets of the same query on one connection.
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	a, err := conn.QueryContext(context.Background(), "SELECT a FROM t ORDER BY a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := conn.QueryContext(context.Background(), "SELECT a FROM t ORDER BY a")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 * stmtCacheSize {
		var x, y int
		if !a.Next() || !b.Next() || a.Scan(&x) != nil || b.Scan(&y) != nil || x != i || y != i {
			t.Fatal(i, x, y)
		}
	}
	a.Close()
	b.Close()
}

func TestTransactions(t *testing.T) {
	db := open(t, ":memory:")
	if _, err := db.Exec("CREATE TABLE t(a UNIQUE)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	st, err := tx.Prepare("INSERT INTO t VALUES (?)")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 100 {
		if _, err := st.Exec(i); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Exec(); err == nil {
		t.Fatal("a missing argument was accepted")
	}
	st.Close()
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM t").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	tx, _ = db.Begin()
	if _, err := tx.Exec("INSERT INTO t VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT OR ROLLBACK INTO t VALUES (1)"); err == nil {
		t.Fatal("duplicate accepted")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback after SQLite rolled back: %v", err)
	}
}
