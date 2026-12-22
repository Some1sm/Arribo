package main

// Helpers shared by the storage tests.

import (
	"context"
	"database/sql"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// waitUntil polls cond for up to two seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// seedCsvSnapshot puts a snapshot of the last day into the cache, with no
// phantom stretches and no counts yet.
func seedCsvSnapshot(h *HistoryDB, hours float64) *csvPhantomSnapshot {
	now := float64(nowMs())
	snap := &csvPhantomSnapshot{
		hoursBack: hours,
		cutoff:    now - hours*3600*1000,
		until:     now,
		createdAt: time.Now(),
		tables:    map[string]*csvRowCounts{},
		calls:     map[string]*sharedCall[*csvRowCounts]{},
	}
	h.csvSnapMu.Lock()
	defer h.csvSnapMu.Unlock()
	h.csvSnaps = map[float64]*csvPhantomSnapshot{hours: snap}
	return snap
}

func cachedCsvSnapshot(t *testing.T, h *HistoryDB, hours float64) *csvPhantomSnapshot {
	t.Helper()
	h.csvSnapMu.Lock()
	defer h.csvSnapMu.Unlock()
	snap := h.csvSnaps[hours]
	if snap == nil {
		t.Fatalf("expected a cached snapshot for %v hours", hours)
	}
	return snap
}

// storageQueryCounts counts, through HistoryDB.queryHook, the walks over the
// delay samples (the phantom finder and each read of delays do one) and the
// counting passes of the CSV export.
type storageQueryCounts struct{ delayWalks, csvCounts atomic.Int64 }

func countStorageQueries(h *HistoryDB) *storageQueryCounts {
	c := &storageQueryCounts{}
	h.queryHook = func(q string) {
		if strings.Contains(q, "WITH RECURSIVE seen(v)") {
			c.delayWalks.Add(1)
		}
		if strings.HasPrefix(q, "SELECT COALESCE(MAX(id), 0) FROM ") {
			c.csvCounts.Add(1)
		}
	}
	return c
}

// csvAllPages reads every page of an export and checks that the pages agree on
// the total and that together they hold each row once.
func csvAllPages(t *testing.T, export func(page float64) *Obj, pageSize int) []string {
	t.Helper()
	var rows []string
	seen := map[string]bool{}
	first := export(1)
	for page := 1; ; page++ {
		res := export(float64(page))
		if !res.IsUndef("error") {
			t.Fatalf("page %d: %v", page, res.Get("error"))
		}
		if res.Num("total") != first.Num("total") || res.Num("totalPages") != first.Num("totalPages") {
			t.Fatalf("page %d says total=%v pages=%v, page 1 said %v/%v",
				page, res.Num("total"), res.Num("totalPages"), first.Num("total"), first.Num("totalPages"))
		}
		lines := strings.Split(strings.TrimSpace(res.Str("csv")), "\n")[1:]
		if len(lines) > pageSize {
			t.Fatalf("page %d holds %d rows, page size is %d", page, len(lines), pageSize)
		}
		for _, l := range lines {
			if seen[l] {
				t.Fatalf("page %d repeats row %s", page, l)
			}
			seen[l] = true
			rows = append(rows, l)
		}
		if float64(page) >= res.Num("totalPages") {
			break
		}
	}
	if float64(len(rows)) != first.Num("total") {
		t.Fatalf("pages hold %d rows, total says %v", len(rows), first.Num("total"))
	}
	return rows
}

// The statements with which eachVisit and eachDelay read their rows.
func isVisitPass(q string) bool { return strings.HasPrefix(q, "SELECT id, vehicle, kind, last_ts") }
func isDelayPass(q string) bool {
	return strings.HasPrefix(q, "SELECT id, timestamp, kind, delay_mins")
}

// isVisitKindsLoad matches the statement with which every eachVisit and
// countVisits (and each other use of the kinds) starts.
func isVisitKindsLoad(q string) bool {
	return q == "SELECT COUNT(*), COALESCE(MAX(id), 0) FROM visit_kinds"
}

// timedWalks counts the eachDelay walks that also read the clock times: the
// main pass of the incident report.
type timedWalks struct {
	open bool
	n    int
}

func (w *timedWalks) see(q string) {
	switch {
	case strings.Contains(q, "WITH RECURSIVE seen(v)"):
		w.open = true
	case w.open && isDelayPass(q):
		w.open = false
		if strings.Contains(q, "scheduled, actual") {
			w.n++
		}
	}
}

// openSchemaErr opens path the way the server does and returns what the schema
// step says about it.
func openSchemaErr(t *testing.T, path string) error {
	t.Helper()
	registerSQLFunctions()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatalf("connect %s: %v", path, err)
	}
	defer conn.Close()
	h := &HistoryDB{dbPath: path, db: db, conn: conn}
	return h.openSchema()
}

func countContaining(queries []string, part string) int {
	n := 0
	for _, q := range queries {
		if strings.Contains(q, part) {
			n++
		}
	}
	return n
}
