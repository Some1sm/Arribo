package sqlitec

import (
	"database/sql/driver"
	"runtime"
	"testing"
)

func init() {
	// Go moves a goroutine's stack when it has to grow. A SQL function that
	// needs much stack makes that happen in the middle of a call into C.
	RegisterFunction("t_deep", 1, func(a []driver.Value) (driver.Value, error) {
		return a[0].(int64) + useStack(200) - 200, nil
	})
}

//go:noinline
func useStack(n int64) int64 {
	var pad [1024]byte
	pad[n%1024] = 1
	if n == 0 {
		return 0
	}
	return useStack(n-1) + int64(pad[n%1024])
}

// The memory C writes its results to must stay where it is while SQLite runs
// a function written in Go.
func TestResultsSurviveAMovedStack(t *testing.T) {
	db := open(t, ":memory:")
	if _, err := db.Exec("CREATE TABLE moved (v)"); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		done := make(chan error, 1)
		go func() { // a new goroutine starts with a small stack
			var n, sum int64
			err := db.QueryRow("WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM c WHERE i < 50) SELECT COUNT(*), SUM(t_deep(i)) FROM c").Scan(&n, &sum)
			if err == nil && (n != 50 || sum != 1275) {
				t.Errorf("count %d, sum %d, want 50 and 1275", n, sum)
			}
			done <- err
		}()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		go func() {
			res, err := db.Exec("INSERT INTO moved (v) SELECT t_deep(7)")
			if err == nil {
				if changes, _ := res.RowsAffected(); changes != 1 {
					t.Errorf("%d rows affected, want 1", changes)
				}
			}
			done <- err
		}()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		runtime.GC() // shrinks the stacks again
	}
}
