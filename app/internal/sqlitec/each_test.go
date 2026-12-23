package sqlitec

import (
	"context"
	"database/sql/driver"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// rawConn gives fn the driver connection of a one-connection database.
func rawConn(t *testing.T) func(fn func(*Conn)) {
	t.Helper()
	conn, err := open(t, ":memory:").Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return func(fn func(*Conn)) {
		t.Helper()
		if err := conn.Raw(func(dc any) error { fn(dc.(*Conn)); return nil }); err != nil {
			t.Fatal(err)
		}
	}
}

func params(values ...any) []driver.NamedValue {
	out := make([]driver.NamedValue, len(values))
	for i, v := range values {
		out[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return out
}

func mustExec(t *testing.T, c *Conn, q string, args ...any) {
	t.Helper()
	if _, err := c.ExecContext(context.Background(), q, params(args...)); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// usable checks that the connection still runs statements.
func usable(t *testing.T, c *Conn) {
	t.Helper()
	n := int64(0)
	err := c.Each(context.Background(), "SELECT count(*) FROM (SELECT 1 UNION ALL SELECT 2)", nil, func(w *Row) bool {
		n = w.Int(0)
		return true
	})
	if err != nil || n != 2 {
		t.Fatalf("connection not usable afterwards: %d, %v", n, err)
	}
}

func TestEachValues(t *testing.T) {
	long := strings.Repeat("ñ", fullRowsBuf) // two bytes each: more than the buffer
	rawConn(t)(func(c *Conn) {
		type got struct {
			null, isText bool
			i            int64
			f            float64
			text         string
		}
		for _, tc := range []struct {
			value any
			want  got
		}{
			{nil, got{null: true}},
			{int64(-7), got{i: -7, f: -7}},
			{int64(1) << 60, got{i: 1 << 60, f: 1 << 60}},
			{2.75, got{i: 2, f: 2.75}},
			{"", got{isText: true}},
			{"Plaça", got{isText: true, text: "Plaça"}},
			{strings.Repeat("a", 65), got{isText: true, text: strings.Repeat("a", 65)}},
			{long, got{isText: true, text: long}},
		} {
			rows := 0
			// The value between two others, in three rows, so a wrong offset shows.
			err := c.Each(context.Background(), "SELECT 1, ?, 'end' UNION ALL SELECT 2, ?, 'end' UNION ALL SELECT 3, ?, 'end'",
				params(tc.value, tc.value, tc.value), func(w *Row) bool {
					rows++
					g := got{null: w.Null(1), isText: w.IsText(1), i: w.Int(1), f: w.Float(1)}
					if g.isText {
						g.text = w.Text(1)
						if string(w.Bytes(1)) != g.text {
							t.Errorf("Bytes and Text differ for %.20q", g.text)
						}
					}
					if g != tc.want || w.Int(0) != int64(rows) || w.Text(2) != "end" {
						t.Errorf("row %d of %.20v: %+v", rows, tc.value, g)
					}
					return true
				})
			if err != nil || rows != 3 {
				t.Fatalf("%.20v: %d rows, %v", tc.value, rows, err)
			}
		}
	})
}

func TestEachManyRowsAndEarlyStop(t *testing.T) {
	const count = "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?) SELECT i, 'row ' || i FROM n"
	rawConn(t)(func(c *Conn) {
		for _, stopAfter := range []int{1, 2, 5000, 20000} {
			seen := 0
			if err := c.Each(context.Background(), count, params(int64(20000)), func(w *Row) bool {
				seen++
				if w.Int(0) != int64(seen) {
					t.Fatalf("row %d holds %d", seen, w.Int(0))
				}
				return seen < stopAfter
			}); err != nil {
				t.Fatal(err)
			}
			if seen != stopAfter {
				t.Fatalf("saw %d rows, want %d", seen, stopAfter)
			}
			usable(t, c)
		}
		if err := c.Each(context.Background(), "SELECT 1 WHERE 0", nil, func(*Row) bool {
			t.Error("callback for an empty result")
			return true
		}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestEachErrors(t *testing.T) {
	rawConn(t)(func(c *Conn) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		seen := 0
		err := c.Each(ctx, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n) SELECT i FROM n", nil, func(*Row) bool {
			if seen++; seen == 10000 {
				cancel()
			}
			return seen < 10_000_000
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel mid-scan: %v after %d rows", err, seen)
		}
		usable(t, c)

		none := func(*Row) bool { return true }
		if err := c.Each(ctx, "SELECT 1", nil, none); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled before the start: %v", err)
		}
		if err := c.Each(context.Background(), "SELECT ?, ?", params(int64(1)), none); err == nil {
			t.Fatal("a missing parameter is not reported")
		}
		if err := c.Each(context.Background(), "SELECT nothing FROM nowhere", nil, none); err == nil {
			t.Fatal("a wrong statement is not reported")
		}
		usable(t, c)
	})
}

func readInts(t *testing.T, c *Conn, q string) []int64 {
	t.Helper()
	var out []int64
	if err := c.Each(context.Background(), q, nil, func(w *Row) bool {
		out = append(out, w.Int(0))
		return true
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestExecInts(t *testing.T) {
	rawConn(t)(func(c *Conn) {
		ctx := context.Background()
		mustExec(t, c, "CREATE TABLE t(a INTEGER PRIMARY KEY)")
		values := []int64{-1 << 62, -1, 0, 1, 1 << 62}
		for i := int64(2); i < 5000; i++ {
			values = append(values, i)
		}
		const insert = "INSERT INTO t VALUES (?)"
		if err := c.ExecInts(ctx, insert, values); err != nil {
			t.Fatal(err)
		}
		want := slices.Sorted(slices.Values(values))
		if got := readInts(t, c, "SELECT a FROM t ORDER BY a"); !slices.Equal(got, want) {
			t.Fatalf("%d rows, want %d", len(got), len(want))
		}

		if err := c.ExecInts(ctx, insert, nil); err != nil {
			t.Fatalf("no values: %v", err)
		}
		for _, q := range []string{"DELETE FROM t", "DELETE FROM t WHERE a = ? OR a = ?", "  "} {
			if err := c.ExecInts(ctx, q, []int64{1}); !errors.Is(err, errOneParam) {
				t.Fatalf("%q: %v, want errOneParam", q, err)
			}
		}
		if len(readInts(t, c, "SELECT a FROM t")) != len(want) {
			t.Fatal("a statement with the wrong parameter count was run")
		}

		// The error of one value ends the run; the statement works again after.
		if err := c.ExecInts(ctx, insert, []int64{100_000, 1, 100_001}); err == nil {
			t.Fatal("a constraint violation is not reported")
		}
		if got := readInts(t, c, "SELECT a FROM t WHERE a BETWEEN 100000 AND 100009"); !slices.Equal(got, []int64{100_000}) {
			t.Fatalf("after the violation: %v", got)
		}
		if err := c.ExecInts(ctx, insert, []int64{100_001}); err != nil {
			t.Fatalf("reuse after an error: %v", err)
		}
		usable(t, c)

		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if err := c.ExecInts(canceled, insert, []int64{200_000}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled before the start: %v", err)
		}
		slow := "INSERT INTO t SELECT NULL FROM (WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 20000) SELECT i FROM n) WHERE ? IS NOT NULL"
		timed, stop := context.WithTimeout(ctx, 50*time.Millisecond)
		defer stop()
		if err := c.ExecInts(timed, slow, make([]int64, 100_000)); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cancel mid-run: %v", err)
		}
		usable(t, c)
	})
}

// A connection that has read many rows keeps the small buffer only.
func TestConnectionKeepsSmallRowBuffer(t *testing.T) {
	rawConn(t)(func(c *Conn) {
		mustExec(t, c, "CREATE TABLE t(s TEXT)")
		for range 300 {
			mustExec(t, c, "INSERT INTO t VALUES(?)", strings.Repeat("x", 100))
		}
		for range 2 {
			rows := 0
			err := c.Each(context.Background(), "SELECT s FROM t", nil, func(w *Row) bool {
				rows++
				return true
			})
			if err != nil || rows != 300 {
				t.Fatalf("%d rows, %v", rows, err)
			}
			if len(c.rowsBuf) > firstRowsBuf {
				t.Fatalf("the connection keeps %d bytes", len(c.rowsBuf))
			}
		}
	})
}
