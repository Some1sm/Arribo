package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// dumpAndRestore does what `sqlite3 old .dump | sqlite3 new` does: schema and
// rows, no user_version.
func dumpAndRestore(t *testing.T, from, to string) {
	t.Helper()
	db, err := sql.Open("sqlite", to)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	must := func(q string, a ...any) {
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	must("ATTACH DATABASE ? AS src", from)
	type obj struct{ typ, name, sql string }
	var objs []obj
	rows, err := db.Query("SELECT type, name, sql FROM src.sqlite_master WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var o obj
		if err := rows.Scan(&o.typ, &o.name, &o.sql); err != nil {
			t.Fatal(err)
		}
		objs = append(objs, o)
	}
	rows.Close()
	for _, o := range objs {
		if o.typ == "table" {
			must(o.sql)
			must(`INSERT INTO main."` + o.name + `" SELECT * FROM src."` + o.name + `"`)
		}
	}
	for _, typ := range []string{"index", "view", "trigger"} {
		for _, o := range objs {
			if o.typ == typ {
				must(o.sql)
			}
		}
	}
	must("DETACH DATABASE src")
}

func TestHistoryRestoredFromADumpOpens(t *testing.T) {
	registerSQLFunctions()
	dir := t.TempDir()
	src := filepath.Join(dir, "live.db")
	h := openSeededTestHistoryDB(t, src, defaultSnapshotHours, 30)
	for i := 0; i < 5; i++ {
		insertStopVisitRow(t, h, "mataro", float64(nowMs())-3600000+float64(i)*60000, "2601", "L1", "0", "Stop", 2)
	}
	h.closeWithContext(context.Background())
	restored := filepath.Join(dir, "restored.db")
	dumpAndRestore(t, src, restored)

	if err := readHistoryFormat(restored); err != nil {
		t.Fatalf("the format check refuses it: %v", err)
	}
	r := &HistoryDB{dbPath: restored, snapshotRetentionHours: 6, delayRetentionDays: 30}
	if !r.ensureOpen() {
		t.Fatal("the server does not open it")
	}
	defer r.closeWithContext(context.Background())
	var visits, format int
	if err := r.conn.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM visits").Scan(&visits); err != nil || visits != 5 {
		t.Fatalf("visits = %d (%v), want 5", visits, err)
	}
	if err := r.conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&format); err != nil || format != historyFormat {
		t.Fatalf("format = %d (%v), want %d", format, err, historyFormat)
	}
}

func TestIncidentsOfABrokenDatabaseAreAnErrorAndNotKept(t *testing.T) {
	ensureIncidentTestSchedules(t)
	h := newIsolatedTestHistoryDB(t)
	if _, err := h.run("ALTER TABLE visit_kinds RENAME TO vk2"); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		return h.getDelayIncidents(args.(*Obj)), nil
	})
	res := runHandlerReq(t, s, http.MethodGet, "/api/analytics/incidents?hours=168", nil, s.hIncidents)
	if res.status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", res.status, res.body)
	}
	if n := len(s.incidentCache.Keys()); n != 0 {
		t.Fatalf("%d false answers kept", n)
	}
}

func csvTestDB(t *testing.T, rows int) *HistoryDB {
	t.Helper()
	ensureIncidentTestSchedules(t)
	h := newIsolatedTestHistoryDB(t)
	stops := l1Stops(t, "0")
	if err := h.withTx(func() error {
		for i := 0; i < rows; i++ {
			ts := testDayBaseMs(i%6+1, 9) + float64((i/6)%600)*60000 + float64(i%7)*1000
			insertDelayRow(t, h, ts, fmt.Sprintf("26%02d", i%30), "1", "L1", "0", stops[1+i%5], 2)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return h
}

// getCsv asks for a file through a real connection.
func getCsv(t *testing.T, s *Server, query string) (*http.Response, string, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathname, rawQuery, _ := splitTarget(r.URL.RequestURI())
		q := &xreq{r: r, method: r.Method, url: r.URL.RequestURI(), pathname: pathname, query: parseQuery(rawQuery), params: O()}
		res := newXres(w, q)
		s.w.mu.Lock()
		_ = s.hCsv(q, res, "exportCsv", "transit_delays_")
		s.w.mu.Unlock()
		if err := res.flush(); err != nil {
			panic(http.ErrAbortHandler)
		}
	}))
	defer srv.Close()
	res, err := http.Get(srv.URL + "/api/analytics/export/csv?" + query)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	return res, string(body), err
}

func TestCsvOfAllPages(t *testing.T) {
	const rows = 23_000
	h := csvTestDB(t, rows)
	afterPage := func(page float64) {}
	s := newTestServer(t, nil)
	s.w.fr.setHistoryGateway(func(op string, args *Obj) (any, error) {
		page := jsNumber(args.Get("page"))
		out := h.exportDelayLogsCsv(jsNumber(args.Get("hours")), page, Undefined, false)
		afterPage(page)
		return out, nil
	})

	res, body, err := getCsv(t, s, "hours=168&page=all")
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if err != nil || res.StatusCode != 200 || len(lines) != rows+1 {
		t.Fatalf("status %d, %d lines, %v", res.StatusCode, len(lines), err)
	}
	if n := strings.Count(body, strings.TrimSpace(delayLogsCsvHeader)); n != 1 {
		t.Fatalf("%d headers", n)
	}
	if name := res.Header.Get("Content-Disposition"); strings.Contains(name, "_p") {
		t.Fatalf("the whole file is named as a page: %s", name)
	}

	// Rows arriving meanwhile, and a window past its time, change nothing: the
	// file is of the moment it was asked for.
	h.csvSnapTTL = 600 * time.Millisecond
	h.clearCsvSnaps()
	afterPage = func(page float64) {
		time.Sleep(400 * time.Millisecond)
		if page == 2 {
			insertDelayRow(t, h, float64(nowMs())-3600_000, "2601", "1", "L1", "0", l1Stops(t, "0")[2], 2)
		}
	}
	if _, body, err = getCsv(t, s, "hours=168&page=all"); err != nil || strings.Count(body, "\n") != rows+1 {
		t.Fatalf("%d lines, %v", strings.Count(body, "\n"), err)
	}

	// A page that fails breaks the connection off.
	s.w.fr.setHistoryGateway(func(op string, args *Obj) (any, error) {
		page := jsNumber(args.Get("page"))
		if page == 3 {
			return nil, errors.New("disk error")
		}
		return h.exportDelayLogsCsv(jsNumber(args.Get("hours")), page, Undefined, false), nil
	})
	if _, body, err = getCsv(t, s, "hours=168&page=all"); err == nil {
		t.Fatalf("a file cut at %d bytes ended as if it were whole", len(body))
	}
	for _, query := range []string{"hours=720&page=all", "hours=24&page=all&raw=1"} {
		if res, _, _ := getCsv(t, s, query); res.StatusCode != 400 {
			t.Fatalf("%s: status %d, want 400", query, res.StatusCode)
		}
	}
}

func TestVisitsTheDatabaseRefusedAreTriedAgain(t *testing.T) {
	h := newIsolatedTestHistoryDB(t)
	w := newWorld("worker")
	d := newIngestionDaemon(w, h, nil)
	if err := h.exec(`CREATE TRIGGER full BEFORE INSERT ON visits BEGIN SELECT RAISE(ABORT, 'disk full'); END;`); err != nil {
		t.Fatal(err)
	}
	now := float64(nowMs())
	d.openVisits.Set("2699", &openVisit{
		key: "L1|0|Pl. Tereses", vehicleID: "2699", lineCode: "L1", direction: "0", stopName: "Pl. Tereses",
		firstTs: now - visitExpiryMs - 60_000, lastTs: now - visitExpiryMs - 1000, lastDelay: 2.0, count: 3, isRealTime: true,
	})
	flush := func(now float64) int {
		w.mu.Lock()
		d.flushExpiredVisits(now)
		w.mu.Unlock()
		row, err := h.get("SELECT COUNT(*) AS n FROM visits")
		if err != nil {
			t.Fatal(err)
		}
		return int(row.Num("n"))
	}
	if n := flush(now); n != 0 || len(d.retryVisits) != 1 {
		t.Fatalf("%d written, %d kept, want 0 and 1", n, len(d.retryVisits))
	}
	k := newWorker(func(serverMsg) {})
	k.db = h
	status := field(k.pongPayload(), "historyWrites")
	if jsNumber(field(status, "failed")) != 1 || !truthy(field(status, "lastFailedAt")) || truthy(field(status, "lastGoodAt")) {
		t.Fatalf("health shows %s", toJSON(status))
	}
	if err := h.exec("DROP TRIGGER full"); err != nil {
		t.Fatal(err)
	}
	if n := flush(now); n != 1 || len(d.retryVisits) != 0 {
		t.Fatalf("%d written, %d kept, want 1 and 0", n, len(d.retryVisits))
	}
	if status := k.historyWriteStatus(); !truthy(field(status, "lastGoodAt")) {
		t.Fatalf("no good write shown: %s", toJSON(status))
	}
	if n := flush(now); n != 1 {
		t.Fatalf("written twice: %d", n)
	}
}

func TestShutdownWritesTheRailQueues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	h := openSeededTestHistoryDB(t, path, defaultSnapshotHours, 30)
	poller := &rtPoller{}
	prev := gtfsRtPollers
	gtfsRtPollers = []*rtPoller{poller}
	t.Cleanup(func() { gtfsRtPollers = prev })
	now := time.Now()
	poller.pendingCancels = []railCancel{{AgencyID: "fgc", TripID: "T1", ServiceDate: "2026-12-24", Line: "S1", Start: now.Unix(), Seen: now.Unix()}}
	poller.pendingPlatforms = []railPlatformSighting{{AgencyID: "fgc", StopID: "S1", Line: "S1", Platform: "2", Seen: now.Unix()}}
	k := newWorker(func(serverMsg) {})
	k.db, k.daemon.db = h, h
	k.w.mu.Lock()
	k.shutdownPersistence(now.Add(5 * time.Second))
	k.w.mu.Unlock()

	again := &HistoryDB{dbPath: path, snapshotRetentionHours: 6, delayRetentionDays: 30}
	if !again.ensureOpen() {
		t.Fatal("cannot open the history again")
	}
	defer again.close()
	for _, table := range []string{"rail_cancellations", "rail_platforms"} {
		row, err := again.get("SELECT COUNT(*) AS n FROM " + table)
		if err != nil || row.Num("n") != 1 {
			t.Errorf("%s: %v rows (%v), want 1", table, row, err)
		}
	}
}
