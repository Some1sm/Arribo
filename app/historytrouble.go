package main

// When the history database fails. The live part of the site does not need it,
// so a database that cannot be opened or written stops nothing else: it is
// tried again every now and then, and /api/health says it for as long as it
// lasts ("history"). A file SQLite calls damaged is never written over: it is
// put aside under another name and a new one is started.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"arribo/internal/sqlitec"
)

const (
	historyRetryAfter = 30 * time.Second
	historyLogAgain   = time.Hour

	// Primary result codes of SQLite.
	sqliteBusy    = 5
	sqliteCorrupt = 11
	sqliteNotADB  = 26

	busyWait      = "PRAGMA busy_timeout = 5000"
	busyWaitShort = "PRAGMA busy_timeout = 50"
)

type historyTrouble struct {
	failing atomic.Bool // the last write failed
	busy    atomic.Bool // another program holds the file: do not wait long

	mu       sync.Mutex
	what     string // "unavailable", "notSaving", "damaged" or ""
	since    int64
	keptAs   string // the damaged file, put aside at this start
	failedAt time.Time
	seen     int64 // historyDamageSeen when it was last opened, or not
	loggedAt time.Time
}

// sqliteCode is the primary result code of an error, or 0.
func sqliteCode(err error) int {
	var e *sqlitec.Error
	if errors.As(err, &e) {
		return e.Code() & 0xff
	}
	return 0
}

func damagedFile(err error) bool {
	c := sqliteCode(err)
	return c == sqliteCorrupt || c == sqliteNotADB
}

func (t *historyTrouble) set(what string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.what == "damaged" && what != "" || t.what == what {
		return
	}
	t.what, t.since = what, nowMs()
}

// savesAgain ends "notSaving"; a damaged file stays damaged until it is replaced.
func (t *historyTrouble) savesAgain() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.what == "notSaving" {
		t.what = ""
	}
}

// noteOpen remembers how an attempt to open the database went.
func (t *historyTrouble) noteOpen(err error) {
	t.mu.Lock()
	t.seen = historyDamageSeen.Load()
	t.mu.Unlock()
	if err == nil {
		t.set("")
		t.mu.Lock()
		t.failedAt, t.loggedAt = time.Time{}, time.Time{}
		t.mu.Unlock()
		return
	}
	t.set("unavailable")
	t.mu.Lock()
	defer t.mu.Unlock()
	t.failedAt = time.Now()
	if t.loggedAt.IsZero() || time.Since(t.loggedAt) >= historyLogAgain {
		t.loggedAt = t.failedAt
		log.Printf("[HistoryDB] Failed to initialize SQLite: %s", err.Error())
	}
}

// tooSoon tells whether opening failed so recently that it is not tried again.
func (t *historyTrouble) tooSoon() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.failedAt.IsZero() && time.Since(t.failedAt) < historyRetryAfter
}

func (t *historyTrouble) damageAtOpen() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.seen
}

// asJSON is the "history" part of /api/health, nil when all is well.
func (t *historyTrouble) asJSON() *Obj {
	if historyDamageSeen.Load() > t.damageAtOpen() { // met by the nightly work, not by a question
		t.set("damaged")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.what == "" && t.keptAs == "" {
		return nil
	}
	o := O("ok", t.what == "", "problem", nil, "since", nil, "damagedFile", nil)
	if t.what != "" {
		o.Set("problem", t.what)
		o.Set("since", float64(t.since))
	}
	if t.keptAs != "" {
		o.Set("damagedFile", t.keptAs)
	}
	return o
}

var errNoHistory = errors.New("History database unavailable")

// needsHistory tells which questions to the worker are about what was recorded.
// Without the database they get an error, never an empty answer.
func needsHistory(op string) bool {
	return isReadOnlyDbOp(op) && op != "getRailDepartures" && op != "getGtfsFeedHealth"
}

func isReadOnlyDbOp(op string) bool {
	switch op {
	case "getVehicleTrail", "getLineDelayStats", "getJournalismReport", "getMonthlyReport",
		"exportDelayLogsCsv", "exportStopVisitsCsv", "getDelayIncidents", "inspectDelayIncident",
		"getRailLineStats", "getNetworkReport", "getRailHistory", "getOperatorLineReport",
		"getRailDepartures", "getOperatorReport", "getGpsGapHotspots", "getGpsGapPasses",
		"getGpsGapPaths", "getGtfsFeedHealth", "getSpeedSections", "getLineDelayProfile",
		"getDataSince":
		return true
	}
	return false
}

// historyDamageSeen counts the statements that ran into a damaged page.
var historyDamageSeen atomic.Int64

var errDamagedHistory = errors.New("History database damaged")

// answered ends a question to the history that began when seen statements had
// failed for damage. Some answer what they could read, or nothing, after an
// error; with damaged pages that is not the truth.
func (h *HistoryDB) answered(op string, seen int64, res any, err error) (any, error) {
	if !needsHistory(op) || historyDamageSeen.Load() == seen {
		return res, err
	}
	h.trouble.set("damaged")
	if err == nil {
		return nil, errDamagedHistory
	}
	return res, err
}

// noteWrite remembers how a statement of the writer went, and returns its
// error. While another program holds the file, one write waits for it and the
// rest give up at once: the buses do not wait for the history.
func (h *HistoryDB) noteWrite(conn *sql.Conn, err error) error {
	t := &h.trouble
	if err == nil {
		if t.failing.Load() && t.failing.CompareAndSwap(true, false) {
			t.savesAgain()
			if t.busy.CompareAndSwap(true, false) {
				_ = execOn(context.Background(), conn, busyWait)
			}
		}
		return nil
	}
	switch code := sqliteCode(err); {
	case damagedFile(err):
		t.set("damaged")
	case code == sqliteBusy:
		if t.busy.CompareAndSwap(false, true) {
			_ = execOn(context.Background(), conn, busyWaitShort)
		}
		t.failing.Store(true)
		t.set("notSaving")
	case code == 8 || code == 10 || code == 13 || code == 14: // read-only, input/output, full, cannot open
		t.failing.Store(true)
		t.set("notSaving")
	}
	return err
}

// putDamagedAside renames a damaged database and its two companions. What is
// in it may still be recovered (OPERATIONS.md), so it is never deleted.
func (h *HistoryDB) putDamagedAside(cause error) error {
	base := strings.TrimSuffix(h.dbPath, ".db")
	kept := fmt.Sprintf("%s.damaged-%s.db", base, time.Now().In(madrid).Format("20060102-150405"))
	if _, err := os.Lstat(kept); err == nil {
		return fmt.Errorf("%s exists already", kept)
	}
	// The database goes last: if this stops half way, the next start sees a
	// damaged file again and not an empty one beside somebody else's log.
	for _, suffix := range []string{"-wal", "-shm", ""} {
		if err := os.Rename(h.dbPath+suffix, kept+suffix); err != nil && (suffix == "" || !errors.Is(err, os.ErrNotExist)) {
			return err
		}
	}
	name := kept[strings.LastIndexByte(kept, os.PathSeparator)+1:]
	h.trouble.mu.Lock()
	h.trouble.keptAs = name
	h.trouble.mu.Unlock()
	log.Printf("[HistoryDB] ERROR: the database is damaged (%v). It is kept as %s and a new one is started: see OPERATIONS.md, \"When the history database is damaged\"", cause, name)
	return nil
}
