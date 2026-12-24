package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// Opening the history database: one connection that writes, some that read.

func (h *HistoryDB) ensureOpen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed.Load() {
		return false
	}
	h.handleMu.Lock()
	alreadyOpen := h.conn != nil && h.readDB != nil
	h.handleMu.Unlock()
	if alreadyOpen {
		return true
	}
	if h.trouble.tooSoon() {
		return false
	}
	err := h.open()
	if damagedFile(err) {
		// Twice, so that a passing fault does not cost the file its place.
		if err = h.open(); damagedFile(err) {
			if err = h.putDamagedAside(err); err == nil {
				err = h.open()
			}
		}
	}
	h.trouble.noteOpen(err)
	if err != nil {
		return false
	}
	log.Printf("[HistoryDB] SQLite Database Initialized successfully at %s", h.dbPath)
	return true
}

// open opens the file for writing and for reading. The caller holds h.mu.
func (h *HistoryDB) open() error {
	if err := os.MkdirAll(filepath.Dir(h.dbPath), 0o755); err != nil {
		return err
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
			h.handleMu.Lock()
			if h.closed.Load() {
				h.handleMu.Unlock()
				err = errors.New("database closed")
			} else {
				h.db, h.conn = db, conn
				h.handleMu.Unlock()
				err = h.openSchema()
			}
		}
		if err == nil {
			readDSN := "file:" + strings.NewReplacer("?", "%3F", "#", "%23").Replace(filepath.ToSlash(h.dbPath)) +
				"?mode=ro&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-4096)"
			var rdb *sql.DB
			rdb, err = sql.Open("sqlite", readDSN)
			if err == nil {
				rdb.SetMaxOpenConns(historyDBReadMaxOpenConns)
				rdb.SetMaxIdleConns(historyDBReadMaxIdleConns)
				rdb.SetConnMaxLifetime(0)
				idleTime := h.readConnMaxIdle
				if idleTime <= 0 {
					idleTime = historyDBReadConnMaxIdle
				}
				rdb.SetConnMaxIdleTime(idleTime)
				ctx, cancel := context.WithTimeout(context.Background(), historyDBQueryTimeout)
				err = rdb.PingContext(ctx)
				cancel()
				if err != nil {
					_ = rdb.Close()
				} else {
					h.handleMu.Lock()
					if h.closed.Load() {
						h.handleMu.Unlock()
						_ = rdb.Close()
						err = errors.New("database closed")
					} else {
						h.readDB = rdb
						h.handleMu.Unlock()
					}
				}
			}
		}
		if err != nil {
			h.handleMu.Lock()
			rdb, c, wdb := h.readDB, h.conn, h.db
			h.db, h.conn, h.readDB = nil, nil, nil
			h.handleMu.Unlock()
			if rdb != nil {
				_ = rdb.Close()
			}
			if c != nil {
				_ = c.Close()
			} else if conn != nil {
				_ = conn.Close()
			}
			if wdb != nil {
				_ = wdb.Close()
			} else if db != nil {
				_ = db.Close()
			}
		}
	}
	return err
}

// openSchema prepares a file for use: it refuses formats this version must not
// write to and creates what a new file lacks.
func (h *HistoryDB) openSchema() error {
	if err := h.checkFormat(); err != nil {
		return err
	}
	if err := h.createSchema(context.Background()); err != nil {
		return err
	}
	return h.repairSentinelRollups()
}
