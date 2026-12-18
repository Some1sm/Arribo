package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var (
	testSchedOnce   sync.Once
	testSchedErr    error
	testSchedGrids  map[string]*schedGrid
	testSchedKeys   []string
	testSchedMeta   *Obj
	testSchedLegacy *schedGrid
)

// loadTestSchedules parses the checked-in Mataró schedule files once per test
// process and installs the cached read-only grids under scheduleMu.
func loadTestSchedules(tb testing.TB) {
	tb.Helper()
	testSchedOnce.Do(func() {
		scheduleMu.Lock()
		defer scheduleMu.Unlock()
		origGrids, origKeys, origMeta, origLegacy, origCache := seasonGrids, seasonKeys, seasonsMeta, legacyGrid, activeCache
		data := filepath.Join("..", "src", "data")
		testSchedErr = loadSchedules(
			filepath.Join(data, "mataro_schedules.seasons.json"),
			filepath.Join(data, "mataro_schedules.json"),
		)
		if testSchedErr == nil {
			testSchedGrids = seasonGrids
			testSchedKeys = append([]string(nil), seasonKeys...)
			testSchedMeta = seasonsMeta
			testSchedLegacy = legacyGrid
		}
		seasonGrids, seasonKeys, seasonsMeta, legacyGrid, activeCache = origGrids, origKeys, origMeta, origLegacy, origCache
	})
	if testSchedErr != nil {
		tb.Fatalf("loadSchedules failed: %v", testSchedErr)
	}
	scheduleMu.Lock()
	seasonGrids = testSchedGrids
	seasonKeys = append([]string(nil), testSchedKeys...)
	seasonsMeta = testSchedMeta
	legacyGrid = testSchedLegacy
	activeCache = nil
	scheduleMu.Unlock()
}

// Keep in sync with the connection/WAL PRAGMAs at the top of historySchema in historydb.go.
const testHistoryConnPragmas = `
	PRAGMA auto_vacuum = INCREMENTAL;
	PRAGMA journal_mode = WAL;
	PRAGMA busy_timeout = 5000;
	PRAGMA synchronous = NORMAL;
	PRAGMA cache_size = -4096;
	PRAGMA mmap_size = 0;
	PRAGMA wal_autocheckpoint = 200;
	PRAGMA journal_size_limit = 67108864;
	PRAGMA temp_store = MEMORY;
`

var (
	testHistoryTemplateOnce  sync.Once
	testHistoryTemplateBytes []byte
	testHistoryTemplateErr   error
)

func loadTestHistoryTemplate(tb testing.TB) []byte {
	tb.Helper()
	testHistoryTemplateOnce.Do(func() {
		tmpDir, err := os.MkdirTemp("", "arribo-historydb-template-*")
		if err != nil {
			testHistoryTemplateErr = err
			return
		}
		defer os.RemoveAll(tmpDir)
		tmplPath := filepath.Join(tmpDir, "template.db")
		h := &HistoryDB{
			dbPath:                 tmplPath,
			snapshotRetentionHours: defaultSnapshotHours,
			delayRetentionDays:     30,
		}
		if !h.init() {
			testHistoryTemplateErr = os.ErrInvalid
			return
		}
		h.close()
		testHistoryTemplateBytes, testHistoryTemplateErr = os.ReadFile(tmplPath)
	})
	if testHistoryTemplateErr != nil {
		tb.Fatalf("build HistoryDB test template: %v", testHistoryTemplateErr)
	}
	return testHistoryTemplateBytes
}

// openSeededTestHistoryDB writes a fresh copy of a real migrated HistoryDB
// template to dbPath and opens it with identical WAL/read-pool settings so
// tests skip repeating full schema DDL/migrations ~100+ times.
func openSeededTestHistoryDB(tb testing.TB, dbPath string, snapshotHours, delayDays float64) *HistoryDB {
	tb.Helper()
	tmpl := loadTestHistoryTemplate(tb)
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		tb.Fatalf("mkdir test db dir: %v", err)
	}
	if err := os.WriteFile(dbPath, tmpl, 0o600); err != nil {
		tb.Fatalf("write test db template: %v", err)
	}
	if snapshotHours <= 0 {
		snapshotHours = defaultSnapshotHours
	}
	if delayDays <= 0 {
		delayDays = 30
	}
	registerSQLFunctions()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		tb.Fatalf("open test db: %v", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	conn, err := db.Conn(context.Background())
	if err != nil {
		_ = db.Close()
		tb.Fatalf("acquire test db conn: %v", err)
	}
	h := &HistoryDB{
		dbPath:                 dbPath,
		snapshotRetentionHours: snapshotHours,
		delayRetentionDays:     delayDays,
		db:                     db,
		conn:                   conn,
	}
	if err := h.exec(testHistoryConnPragmas); err != nil {
		_ = conn.Close()
		_ = db.Close()
		tb.Fatalf("apply test db pragmas: %v", err)
	}
	readDSN := "file:" + strings.NewReplacer("?", "%3F", "#", "%23").Replace(filepath.ToSlash(dbPath)) +
		"?mode=ro&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-4096)"
	rdb, err := sql.Open("sqlite", readDSN)
	if err != nil {
		_ = conn.Close()
		_ = db.Close()
		tb.Fatalf("open test read db: %v", err)
	}
	rdb.SetMaxOpenConns(historyDBReadMaxOpenConns)
	rdb.SetMaxIdleConns(historyDBReadMaxIdleConns)
	rdb.SetConnMaxLifetime(0)
	rdb.SetConnMaxIdleTime(historyDBReadConnMaxIdle)
	ctx, cancel := context.WithTimeout(context.Background(), historyDBQueryTimeout)
	err = rdb.PingContext(ctx)
	cancel()
	if err != nil {
		_ = rdb.Close()
		_ = conn.Close()
		_ = db.Close()
		tb.Fatalf("ping test read db: %v", err)
	}
	h.readDB = rdb
	tb.Cleanup(h.close)
	return h
}
