package main

// Core HistoryDB lifecycle: struct definition, constructor, WAL/pool
// initialization, IMMEDIATE transaction wrapper, and shutdown.

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// HistoryDB is the worker's SQLite store.
type HistoryDB struct {
	mu                     sync.Mutex
	writeMu                sync.Mutex
	dbPath                 string
	snapshotRetentionHours float64
	delayRetentionDays     float64
	db                     *sql.DB
	conn                   *sql.Conn
	readDB                 *sql.DB
	closed                 atomic.Bool
	stopCoords             map[string][2]float64
	stopCoordsLoaded       bool
	lastWriteErrMs         atomic.Int64
	onQuery                func(string)
	queryHook              func(q string)
	csvSnapMu              sync.Mutex
	csvSnaps               map[float64]*csvPhantomSnapshot
	csvSnapFlights         map[float64]*csvSnapFlight
	csvSnapGen             uint64
	readerSnaps            map[any]*readerSnapState
	csvSnapTTL             time.Duration // optional override for tests; 0 = csvFilterCacheTTL
	csvSnapMaxIDs          int           // optional override for tests; 0 = csvFilterMaxExcludedIDs
}

func (h *HistoryDB) isClosed() bool { return h.closed.Load() }

func (h *HistoryDB) logWriteErr(op string, err error) {
	if err == nil {
		return
	}
	now := nowMs()
	prev := h.lastWriteErrMs.Load()
	if now-prev < 30000 {
		return
	}
	if !h.lastWriteErrMs.CompareAndSwap(prev, now) {
		return
	}
	log.Printf("[HistoryDB] %s failed: %v", op, err)
}

func newHistoryDB() *HistoryDB {
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = filepath.Join(appRoot, "data")
	}
	p := os.Getenv("DB_PATH")
	if p == "" {
		p = filepath.Join(dataDir, "transit_history.db")
	}
	sh := parseFloatJS(strOr(os.Getenv("SNAPSHOT_RETENTION_HOURS"), "6"))
	if !(isFinite(sh) && sh > 0) {
		sh = defaultSnapshotHours
	}
	dd := parseIntJS(strOr(os.Getenv("DELAY_RETENTION_DAYS"), "30"))
	if !(isFinite(dd) && dd > 0) {
		dd = 30
	}
	return &HistoryDB{dbPath: p, snapshotRetentionHours: sh, delayRetentionDays: dd}
}

func (h *HistoryDB) init() bool { return h.ensureOpen() }

func (h *HistoryDB) ensureOpen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed.Load() {
		return false
	}
	if h.conn != nil && h.readDB != nil {
		return true
	}
	if err := os.MkdirAll(filepath.Dir(h.dbPath), 0o755); err != nil {
		log.Printf("[HistoryDB] Failed to initialize SQLite: %s", err.Error())
		return false
	}
	registerSQLFunctions()
	db, err := sql.Open("sqlite", h.dbPath)
	if err == nil {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		db.SetConnMaxLifetime(0)
		var conn *sql.Conn
		conn, err = db.Conn(context.Background())
		if err == nil {
			h.db, h.conn = db, conn
			err = h.migrate()
		}
		if err == nil {
			readDSN := "file:" + strings.NewReplacer("?", "%3F", "#", "%23").Replace(filepath.ToSlash(h.dbPath)) +
				"?mode=ro&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-4096)"
			var rdb *sql.DB
			rdb, err = sql.Open("sqlite", readDSN)
			if err == nil {
				rdb.SetMaxOpenConns(4)
				rdb.SetMaxIdleConns(4)
				rdb.SetConnMaxLifetime(0)
				ctx, cancel := context.WithTimeout(context.Background(), historyDBQueryTimeout)
				err = rdb.PingContext(ctx)
				cancel()
				if err != nil {
					_ = rdb.Close()
				} else {
					h.readDB = rdb
				}
			}
		}
		if err != nil {
			if h.readDB != nil {
				_ = h.readDB.Close()
			}
			if h.conn != nil {
				_ = h.conn.Close()
			}
			_ = db.Close()
			h.db, h.conn, h.readDB = nil, nil, nil
		}
	}
	if err != nil {
		log.Printf("[HistoryDB] Failed to initialize SQLite: %s", err.Error())
		return false
	}
	log.Printf("[HistoryDB] SQLite Database Initialized successfully at %s", h.dbPath)
	return true
}

// withTx runs fn inside a single IMMEDIATE transaction with panic-safe rollback.
func (h *HistoryDB) withTx(fn func() error) error {
	if !h.ensureOpen() {
		return errors.New("database unavailable")
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.conn == nil {
		return errors.New("database unavailable")
	}
	if err := h.exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	needRollback := true
	defer func() {
		if needRollback {
			_ = h.exec("ROLLBACK")
		}
	}()
	if err := fn(); err != nil {
		return err
	}
	needRollback = false
	if err := h.exec("COMMIT"); err != nil {
		return err
	}
	return nil
}

func (h *HistoryDB) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed.Store(true)
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	h.closeDBLocked()
}
