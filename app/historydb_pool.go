package main

// SQL argument binding, query/exec helpers, read-only connection pool checkout
// (dbReader), TEMP-table snapshot tracking, and HistoryDB query wrappers.
//
// node:sqlite binds every JavaScript number as REAL and returns INTEGER and
// REAL columns alike as numbers; the helpers below do the same (numbers are
// bound as float64 and read back as float64) so SQL arithmetic and the JSON
// produced from rows match.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// bindArgs converts JavaScript-shaped values to what node:sqlite would bind:
// every number as REAL, booleans refused.
func bindArgs(args []any) ([]any, error) {
	out := make([]any, len(args))
	for i, a := range args {
		switch x := a.(type) {
		case nil:
			out[i] = nil
		case float64:
			out[i] = x
		case int:
			out[i] = float64(x)
		case int64:
			out[i] = float64(x)
		case string:
			out[i] = x
		case JSDate:
			return nil, fmt.Errorf("Provided value cannot be bound to SQLite parameter %d.", i+1)
		default:
			if isUndef(a) {
				return nil, fmt.Errorf("Provided value cannot be bound to SQLite parameter %d.", i+1)
			}
			return nil, fmt.Errorf("Provided value cannot be bound to SQLite parameter %d.", i+1)
		}
	}
	return out, nil
}

const historyDBQueryTimeout = 30 * time.Second

type sqlQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (h *HistoryDB) fireQueryHooks(q string) {
	if h == nil {
		return
	}
	if h.onQuery != nil {
		h.onQuery(q)
	}
	if h.queryHook != nil {
		h.queryHook(q)
	}
}

func execOn(ex sqlExecer, q string, args ...any) error {
	b, err := bindArgs(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), historyDBQueryTimeout)
	defer cancel()
	_, err = ex.ExecContext(ctx, q, b...)
	return err
}

type runResult struct{ changes, lastID float64 }

func runOn(ex sqlExecer, q string, args ...any) (runResult, error) {
	b, err := bindArgs(args)
	if err != nil {
		return runResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), historyDBQueryTimeout)
	defer cancel()
	res, err := ex.ExecContext(ctx, q, b...)
	if err != nil {
		return runResult{}, err
	}
	n, _ := res.RowsAffected()
	id, _ := res.LastInsertId()
	return runResult{changes: float64(n), lastID: float64(id)}, nil
}

func (h *HistoryDB) exec(q string, args ...any) error {
	h.fireQueryHooks(q)
	if h.conn == nil {
		return errors.New("database unavailable")
	}
	return execOn(h.conn, q, args...)
}

func (h *HistoryDB) run(q string, args ...any) (runResult, error) {
	h.fireQueryHooks(q)
	if h.conn == nil {
		return runResult{}, errors.New("database unavailable")
	}
	return runOn(h.conn, q, args...)
}

func sqlValueToJS(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case int64:
		return float64(x)
	case float64:
		return x
	case string:
		return v // already boxed
	case []byte:
		return string(x)
	case bool:
		if x {
			return 1.0
		}
		return 0.0
	case time.Time:
		return x.Format(time.RFC3339Nano)
	}
	return v
}

func eachOn(qr sqlQueryer, q string, args []any, fn func(cols []string, vals []any) bool) error {
	b, err := bindArgs(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), historyDBQueryTimeout)
	defer cancel()
	rows, err := qr.QueryContext(ctx, q, b...)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	vals := make([]any, len(cols))
	// Short text values (line codes, vehicle and stop ids, enum-like flags)
	// repeat on most rows; keeping one copy each makes a large result much
	// smaller while it is held. The map keeps the boxed value, so a repeat
	// is not boxed again.
	intern := map[string]any{}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		for i := range raw {
			v := sqlValueToJS(raw[i])
			if str, ok := v.(string); ok && len(str) <= internMaxLen {
				if kept, ok := intern[str]; ok {
					v = kept
				} else {
					intern[str] = v
				}
			}
			vals[i] = v
		}
		if !fn(cols, vals) {
			break
		}
	}
	return rows.Err()
}

func rowsOn(qr sqlQueryer, q string, max int, args ...any) ([]*Obj, error) {
	out := []*Obj{}
	err := eachOn(qr, q, args, func(cols []string, vals []any) bool {
		o := &Obj{kvs: make([]objKV, 0, len(cols))}
		for i, c := range cols {
			o.Set(c, vals[i])
		}
		out = append(out, o)
		return max < 0 || len(out) < max
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func getOn(qr sqlQueryer, q string, args ...any) (*Obj, error) {
	rows, err := rowsOn(qr, q, 1, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// dbReader is a scoped read-only SQLite connection checked out from readDB.
// Queries that create connection-local TEMP tables (serviceFilter,
// setRelinkWindows) run all their statements on one dbReader so concurrent
// readers stay isolated and never contend for the writer connection.
type dbReader struct {
	h              *HistoryDB
	conn           *sql.Conn
	relinkIdx      *anomalyIndex
	relinkIdxValid bool
}

func (h *HistoryDB) readPool() (*sql.DB, error) {
	h.mu.Lock()
	rdb := h.readDB
	h.mu.Unlock()
	if rdb == nil {
		return nil, errors.New("database unavailable")
	}
	return rdb, nil
}

func (h *HistoryDB) acquireReader() (*dbReader, error) {
	if !h.ensureOpen() {
		return nil, errors.New("database unavailable")
	}
	rdb, err := h.readPool()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), historyDBQueryTimeout)
	defer cancel()
	conn, err := rdb.Conn(ctx)
	if err != nil {
		return nil, err
	}
	return &dbReader{h: h, conn: conn}, nil
}

func (r *dbReader) close() {
	if r != nil && r.conn != nil {
		_ = r.conn.Close()
		r.conn = nil
	}
}

func (r *dbReader) exec(q string, args ...any) error {
	r.h.fireQueryHooks(q)
	return execOn(r.conn, q, args...)
}

func (r *dbReader) run(q string, args ...any) (runResult, error) {
	r.h.fireQueryHooks(q)
	return runOn(r.conn, q, args...)
}

func (r *dbReader) all(q string, args ...any) ([]*Obj, error) {
	r.h.fireQueryHooks(q)
	return rowsOn(r.conn, q, -1, args...)
}

func (r *dbReader) rows(q string, max int, args ...any) ([]*Obj, error) {
	r.h.fireQueryHooks(q)
	return rowsOn(r.conn, q, max, args...)
}

func (r *dbReader) each(q string, args []any, fn func(cols []string, vals []any) bool) error {
	r.h.fireQueryHooks(q)
	return eachOn(r.conn, q, args, fn)
}

func (r *dbReader) get(q string, args ...any) (*Obj, error) {
	r.h.fireQueryHooks(q)
	return getOn(r.conn, q, args...)
}

func (r *dbReader) queryRows(q string, args ...any) (*sql.Rows, context.CancelFunc, error) {
	r.h.fireQueryHooks(q)
	b, err := bindArgs(args)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), historyDBQueryTimeout)
	rows, err := r.conn.QueryContext(ctx, q, b...)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	return rows, cancel, nil
}

func (r *dbReader) queryInt64s(q string, args ...any) ([]int64, error) {
	r.h.fireQueryHooks(q)
	b, err := bindArgs(args)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), historyDBQueryTimeout)
	defer cancel()
	rows, err := r.conn.QueryContext(ctx, q, b...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

type readerSnapState struct {
	logsGen   uint64
	visitsGen uint64
}

func (r *dbReader) rawConnKey() any {
	if r == nil || r.conn == nil {
		return nil
	}
	var key any
	_ = r.conn.Raw(func(driverConn any) error {
		key = driverConn
		return nil
	})
	return key
}

func (r *dbReader) hasExcludedGen(table string, gen uint64) bool {
	if gen == 0 || r == nil || r.h == nil {
		return false
	}
	key := r.rawConnKey()
	if key == nil {
		return false
	}
	r.h.csvSnapMu.Lock()
	defer r.h.csvSnapMu.Unlock()
	st := r.h.readerSnaps[key]
	if st == nil {
		return false
	}
	if table == "logs" {
		return st.logsGen == gen
	}
	if table == "visits" {
		return st.visitsGen == gen
	}
	return false
}

func (r *dbReader) setExcludedGen(table string, gen uint64) {
	if r == nil || r.h == nil {
		return
	}
	key := r.rawConnKey()
	if key == nil {
		return
	}
	r.h.csvSnapMu.Lock()
	defer r.h.csvSnapMu.Unlock()
	if r.h.readerSnaps == nil {
		r.h.readerSnaps = map[any]*readerSnapState{}
	}
	st := r.h.readerSnaps[key]
	if st == nil {
		st = &readerSnapState{}
		r.h.readerSnaps[key] = st
	}
	if table == "logs" {
		st.logsGen = gen
	} else if table == "visits" {
		st.visitsGen = gen
	}
}

func (r *dbReader) clearExcludedGen(tempTableName string) {
	switch tempTableName {
	case "excluded_logs":
		r.setExcludedGen("logs", 0)
	case "excluded_visits":
		r.setExcludedGen("visits", 0)
	}
}

// withDeferredTx wraps temp-table batches on a mode=ro connection using a
// deferred BEGIN (never BEGIN IMMEDIATE, which would request a write lock on
// the read-only main database).
func (r *dbReader) withDeferredTx(fn func() error) error {
	if err := r.exec("BEGIN"); err != nil {
		return err
	}
	needRollback := true
	defer func() {
		if needRollback {
			_ = r.exec("ROLLBACK")
		}
	}()
	if err := fn(); err != nil {
		return err
	}
	needRollback = false
	return r.exec("COMMIT")
}

// allWriter and getWriter query the pinned writer connection directly.
// Callers must hold h.writeMu (or h.mu during migrate).
func (h *HistoryDB) allWriter(q string, args ...any) ([]*Obj, error) {
	h.fireQueryHooks(q)
	if h.conn == nil {
		return nil, errors.New("database unavailable")
	}
	return rowsOn(h.conn, q, -1, args...)
}

func (h *HistoryDB) getWriter(q string, args ...any) (*Obj, error) {
	h.fireQueryHooks(q)
	if h.conn == nil {
		return nil, errors.New("database unavailable")
	}
	return getOn(h.conn, q, args...)
}

// all is stmt.all(...): every row as an object keyed by column name, on readDB.
func (h *HistoryDB) all(q string, args ...any) ([]*Obj, error) {
	return h.rows(q, -1, args...)
}

// rows runs q on readDB and returns up to max rows (all when max < 0). Each
// row is an object keyed by column name; a repeated column name keeps its
// first position and takes the last value, as in better-sqlite3.
func (h *HistoryDB) rows(q string, max int, args ...any) ([]*Obj, error) {
	h.fireQueryHooks(q)
	rdb, err := h.readPool()
	if err != nil {
		return nil, err
	}
	return rowsOn(rdb, q, max, args...)
}

// each runs q on readDB and calls fn with every row's values (converted as in
// rows) until fn returns false; vals is reused between calls.
func (h *HistoryDB) each(q string, args []any, fn func(cols []string, vals []any) bool) error {
	h.fireQueryHooks(q)
	rdb, err := h.readPool()
	if err != nil {
		return err
	}
	return eachOn(rdb, q, args, fn)
}

// get is stmt.get(...): the first row, or nil where the source gets undefined.
// Like better-sqlite3 it stops stepping after that row.
func (h *HistoryDB) get(q string, args ...any) (*Obj, error) {
	h.fireQueryHooks(q)
	rdb, err := h.readPool()
	if err != nil {
		return nil, err
	}
	return getOn(rdb, q, args...)
}

// objs converts rows to []any for JSON output.
func objsToAny(rows []*Obj) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = r
	}
	return out
}
