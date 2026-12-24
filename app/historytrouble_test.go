package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func fileHistory(t *testing.T) *HistoryDB {
	t.Helper()
	h := &HistoryDB{dbPath: filepath.Join(t.TempDir(), "transit_history.db"), snapshotRetentionHours: 6, delayRetentionDays: 30}
	t.Cleanup(h.close)
	return h
}

func aDelay() *Obj {
	return O("vehicleId", "1", "lineId", "3", "lineCode", "L3", "stopId", "9", "stopName", "Plaça", "delayMins", 2.0, "isRealTime", true, "agencyId", "mataro")
}

func delaysIn(t *testing.T, path string) (n int) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow("SELECT COUNT(*) FROM delays").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A damaged file is kept under another name, and a new one is started.
func TestDamagedHistoryIsPutAside(t *testing.T) {
	h := fileHistory(t)
	if !h.init() || h.trouble.asJSON() != nil {
		t.Fatal("a new history should open without trouble")
	}
	h.recordDelayLog(aDelay())
	h.close()
	f, err := os.OpenFile(h.dbPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(strings.Repeat("x", 4096)), 0); err != nil {
		t.Fatal(err)
	}
	f.Close()
	was, _ := os.ReadFile(h.dbPath)

	again := &HistoryDB{dbPath: h.dbPath, snapshotRetentionHours: 6, delayRetentionDays: 30}
	defer again.close()
	if !again.init() {
		t.Fatal("the server has no history after a damaged file")
	}
	o := again.trouble.asJSON()
	if o == nil || !strictEq(o.Get("ok"), true) {
		t.Fatalf("health says %s", toJSON(o))
	}
	kept, err := os.ReadFile(filepath.Join(filepath.Dir(h.dbPath), o.Str("damagedFile")))
	if err != nil || string(kept) != string(was) {
		t.Fatalf("the damaged file was not kept as it was: %v", err)
	}
	again.recordDelayLog(aDelay())
	again.close()
	if n := delaysIn(t, h.dbPath); n != 1 {
		t.Fatalf("%d delays in the new file, not 1", n)
	}
}

// With a damaged page inside, questions get an error and not half an answer.
func TestHistoryDamagedInside(t *testing.T) {
	k, db := newTestWorkerWithDB(t)
	for i := range 3000 {
		e := aDelay()
		e.Set("vehicleId", strconv.Itoa(i%50))
		e.Set("timestamp", float64(nowMs()-int64(i)*1000))
		db.recordDelayLog(e)
	}
	ask := func() (any, error) {
		return execOpLocked(k, context.Background(), "getLineDelayStats", O("lineCode", "L3", "hours", 24.0))
	}
	if _, err := ask(); err != nil || db.trouble.asJSON() != nil {
		t.Fatalf("a whole file: %v, %s", err, toJSON(db.trouble.asJSON()))
	}
	path := db.dbPath
	db.close()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for p := 0; p+4096 <= len(b); p += 4096 {
		if rows := int(b[p+3])<<8 | int(b[p+4]); b[p] == 13 && rows > 40 { // a page full of rows
			copy(b[p:p+2048], bytes.Repeat([]byte("x"), 2048))
		}
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	k.db = &HistoryDB{dbPath: path, snapshotRetentionHours: 6, delayRetentionDays: 30}
	defer k.db.close()
	if !k.db.init() {
		t.Fatal("no history")
	}
	if k.db.trouble.keptAs != "" {
		t.Fatal("the damage was met when opening: that is TestDamagedHistoryIsPutAside")
	}
	if res, err := ask(); err == nil {
		t.Fatalf("answered from a damaged file: %.200s", toJSON(res))
	}
	if o := k.db.trouble.asJSON(); o == nil || o.Str("problem") != "damaged" {
		t.Fatalf("health says %s", toJSON(o))
	}
}

// A clock a year ahead does not empty the history.
func TestRetentionWithAWrongClock(t *testing.T) {
	defer retentionHeld.Store(retentionHeld.Load())
	db := filepath.Join(t.TempDir(), "transit_history.db")
	if err := os.WriteFile(db, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	for _, c := range []struct {
		off, later time.Duration
		held       bool
	}{
		{time.Hour, 0, false},
		{40 * time.Hour, 0, false},
		{365 * 24 * time.Hour, 0, true},
		{365 * 24 * time.Hour, 23 * time.Hour, true},
		{365 * 24 * time.Hour, 25 * time.Hour, false},
		{-365 * 24 * time.Hour, 0, false},
	} {
		retentionHeld.Store(nil)
		_ = os.Remove(heldRetentionPath(db))
		now := at.Add(c.off)
		watchRetention(db, now)
		now = now.Add(c.later)
		if got := retentionTime(now); got.Equal(now) == c.held || got.After(now) {
			t.Errorf("%s after the last write and %s later: ages count to %s", c.off, c.later, got)
		}
	}

	// It starts again an hour later: the history was written a moment ago then,
	// but the clock is as wrong as it was.
	starts := func(now time.Time) bool {
		retentionHeld.Store(nil)
		if err := os.Chtimes(db, now, now); err != nil {
			t.Fatal(err)
		}
		watchRetention(db, now)
		return !retentionTime(now).Equal(now)
	}
	watchRetention(db, at.Add(365*24*time.Hour))
	if !starts(at.Add(365*24*time.Hour + time.Hour)) {
		t.Error("forgotten at the second start")
	}
	if starts(at.Add(time.Hour)) {
		t.Error("the clock is right again")
	}
	if starts(at.Add(2 * time.Hour)) {
		t.Error("and stays right")
	}
}

// A history that cannot be opened is tried again, not at every write.
func TestHistoryOpensWhenItCan(t *testing.T) {
	h := fileHistory(t)
	dir := filepath.Dir(h.dbPath)
	h.dbPath = filepath.Join(dir, "sub", "transit_history.db")
	blocked := filepath.Join(dir, "sub")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil { // a file where the folder should be
		t.Fatal(err)
	}
	onVirtualClock(t, func(t *testing.T) {
		if h.init() {
			t.Fatal("opened without a folder")
		}
		if o := h.trouble.asJSON(); o == nil || o.Str("problem") != "unavailable" {
			t.Fatalf("health says %s", toJSON(o))
		}
		if err := os.Remove(blocked); err != nil {
			t.Fatal(err)
		}
		h.recordDelayLog(aDelay())
		if h.trouble.what == "" {
			t.Fatal("tried again at once")
		}
		time.Sleep(historyRetryAfter)
		h.recordDelayLog(aDelay())
		if o := h.trouble.asJSON(); o != nil {
			t.Fatalf("health still says %s", toJSON(o))
		}
		h.close()
	})
	if n := delaysIn(t, h.dbPath); n != 1 {
		t.Fatalf("%d delays, not 1", n)
	}
}

// While another program holds the file only the first write waits for it.
func TestHistoryHeldByAnotherProgram(t *testing.T) {
	h := fileHistory(t)
	if !h.init() {
		t.Fatal("no history")
	}
	if err := h.exec("PRAGMA busy_timeout = 100"); err != nil {
		t.Fatal(err)
	}
	other, err := sql.Open("sqlite", h.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	conn, err := other.Conn(context.Background())
	if err == nil {
		_, err = conn.ExecContext(context.Background(), "BEGIN IMMEDIATE")
	}
	if err != nil {
		t.Fatal(err)
	}
	waits := func() (ms int64) {
		if err := h.conn.QueryRowContext(context.Background(), "PRAGMA busy_timeout").Scan(&ms); err != nil {
			t.Fatal(err)
		}
		return ms
	}
	h.recordDelayLog(aDelay())
	if o := h.trouble.asJSON(); o == nil || o.Str("problem") != "notSaving" || waits() != 50 {
		t.Fatalf("health says %s, waits %d ms", toJSON(o), waits())
	}
	if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	h.recordDelayLog(aDelay())
	if o := h.trouble.asJSON(); o != nil || waits() != 5000 {
		t.Fatalf("health still says %s, waits %d ms", toJSON(o), waits())
	}
}

// A file saved by hand in the wrong way is not written over.
func TestUnreadableFileIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live_speeds.json")
	half := `{"mataro|L3|1|2026`
	if err := os.WriteFile(path, []byte(half), 0o600); err != nil {
		t.Fatal(err)
	}
	(&busSpeedStore{path: path}).load()
	if b, _ := os.ReadFile(path + ".unreadable"); string(b) != half {
		t.Fatalf("kept %q", b)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the file is still in its place")
	}
}

func TestClockSetBack(t *testing.T) {
	for _, c := range []struct {
		passed, onTheClock time.Duration
		back               bool
	}{
		{10 * time.Second, 10 * time.Second, false},
		{10 * time.Second, 9 * time.Second, false},
		{10 * time.Second, time.Hour, false},
		{10 * time.Second, -time.Hour, true},
		{10 * time.Second, -30 * time.Second, true},
	} {
		if got := setBack(c.passed, c.onTheClock) >= clockBackMin; got != c.back {
			t.Errorf("%s passed and the clock moved %s: set back %v", c.passed, c.onTheClock, got)
		}
	}
}
