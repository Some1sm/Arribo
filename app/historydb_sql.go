package main

// Running SQL: arguments, rows, readers and transactions.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ---------------------------------------------------------------- helpers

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

func execOn(ctx context.Context, ex sqlExecer, q string, args ...any) error {
	b, err := bindArgs(args)
	if err != nil {
		return err
	}
	stmtCtx, cancel := deriveStmtContext(ctx, nil, historyDBQueryTimeout)
	defer cancel()
	_, err = ex.ExecContext(stmtCtx, q, b...)
	return normalizeCtxErr(stmtCtx, err)
}

type runResult struct{ changes, lastID float64 }

func runOn(ctx context.Context, ex sqlExecer, q string, args ...any) (runResult, error) {
	b, err := bindArgs(args)
	if err != nil {
		return runResult{}, err
	}
	stmtCtx, cancel := deriveStmtContext(ctx, nil, historyDBQueryTimeout)
	defer cancel()
	res, err := ex.ExecContext(stmtCtx, q, b...)
	if err != nil {
		return runResult{}, normalizeCtxErr(stmtCtx, err)
	}
	n, _ := res.RowsAffected()
	id, _ := res.LastInsertId()
	return runResult{changes: float64(n), lastID: float64(id)}, nil
}

func (h *HistoryDB) exec(q string, args ...any) error {
	return h.execCtx(context.Background(), q, args...)
}

func (h *HistoryDB) run(q string, args ...any) (runResult, error) {
	return h.runCtx(context.Background(), q, args...)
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

func eachOn(ctx context.Context, qr sqlQueryer, q string, args []any, fn func(cols []string, vals []any) bool) error {
	b, err := bindArgs(args)
	if err != nil {
		return err
	}
	stmtCtx, cancel := deriveStmtContext(ctx, nil, historyDBQueryTimeout)
	defer cancel()
	rows, err := qr.QueryContext(stmtCtx, q, b...)
	if err != nil {
		return normalizeCtxErr(stmtCtx, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return normalizeCtxErr(stmtCtx, err)
	}
	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	vals := make([]any, len(cols))
	// Short text values (line codes, vehicle/stop ids, enum flags) repeat on
	// most rows; keeping one boxed copy up to eachOnInternMaxEntries avoids
	// repeated boxing without letting high-cardinality scans grow unbounded.
	intern := map[string]any{}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return normalizeCtxErr(stmtCtx, err)
		}
		for i := range raw {
			v := sqlValueToJS(raw[i])
			if str, ok := v.(string); ok && len(str) <= internMaxLen {
				if kept, ok := intern[str]; ok {
					v = kept
				} else if len(intern) < eachOnInternMaxEntries {
					intern[str] = v
				}
			}
			vals[i] = v
		}
		if !fn(cols, vals) {
			break
		}
	}
	return normalizeCtxErr(stmtCtx, rows.Err())
}

func rowsOn(ctx context.Context, qr sqlQueryer, q string, max int, args ...any) ([]*Obj, error) {
	out := []*Obj{}
	err := eachOn(ctx, qr, q, args, func(cols []string, vals []any) bool {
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

func getOn(ctx context.Context, qr sqlQueryer, q string, args ...any) (*Obj, error) {
	rows, err := rowsOn(ctx, qr, q, 1, args...)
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
	ctx            context.Context
	relinkIdx      *anomalyIndex
	relinkIdxValid bool
	inDeferredTx   bool
}

func (h *HistoryDB) readPool() (*sql.DB, error) {
	h.handleMu.Lock()
	rdb := h.readDB
	h.handleMu.Unlock()
	if rdb == nil || h.closed.Load() {
		return nil, errors.New("database unavailable")
	}
	return rdb, nil
}

func (h *HistoryDB) acquireReader() (*dbReader, error) {
	return h.acquireReaderCtx(context.Background())
}

func (r *dbReader) close() {
	if r == nil || r.conn == nil {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), dbReaderCleanupTimeout)
	defer cancel()
	r.relinkIdx = nil
	r.relinkIdxValid = false
	_ = execOn(cleanupCtx, r.conn, "PRAGMA shrink_memory;")
	_ = r.conn.Close()
	r.conn = nil
}

func (r *dbReader) exec(q string, args ...any) error {
	r.h.fireQueryHooks(q)
	ctx, cancel := r.stmtContext()
	defer cancel()
	return execOn(ctx, r.conn, q, args...)
}

func (r *dbReader) run(q string, args ...any) (runResult, error) {
	r.h.fireQueryHooks(q)
	ctx, cancel := r.stmtContext()
	defer cancel()
	return runOn(ctx, r.conn, q, args...)
}

func (r *dbReader) all(q string, args ...any) ([]*Obj, error) {
	r.h.fireQueryHooks(q)
	ctx, cancel := r.stmtContext()
	defer cancel()
	return rowsOn(ctx, r.conn, q, -1, args...)
}

func (r *dbReader) rows(q string, max int, args ...any) ([]*Obj, error) {
	r.h.fireQueryHooks(q)
	ctx, cancel := r.stmtContext()
	defer cancel()
	return rowsOn(ctx, r.conn, q, max, args...)
}

func (r *dbReader) each(q string, args []any, fn func(cols []string, vals []any) bool) error {
	r.h.fireQueryHooks(q)
	ctx, cancel := r.stmtContext()
	defer cancel()
	return eachOn(ctx, r.conn, q, args, fn)
}

func (r *dbReader) get(q string, args ...any) (*Obj, error) {
	r.h.fireQueryHooks(q)
	ctx, cancel := r.stmtContext()
	defer cancel()
	return getOn(ctx, r.conn, q, args...)
}

func (r *dbReader) queryInt64s(q string, args ...any) ([]int64, error) {
	r.h.fireQueryHooks(q)
	b, err := bindArgs(args)
	if err != nil {
		return nil, err
	}
	ctx, cancel := r.stmtContext()
	defer cancel()
	rows, err := r.conn.QueryContext(ctx, q, b...)
	if err != nil {
		return nil, normalizeCtxErr(ctx, err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, normalizeCtxErr(ctx, err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, normalizeCtxErr(ctx, err)
	}
	return out, nil
}

// withDeferredTx wraps temp-table batches and multi-statement reads on a
// mode=ro connection using a deferred BEGIN (never BEGIN IMMEDIATE, which
// would request a write lock on the read-only main database). Calls are
// re-entrant so nested helpers join an active outer WAL read snapshot.
func (r *dbReader) withDeferredTx(fn func() error) error {
	if r.inDeferredTx {
		return fn()
	}
	if err := r.exec("BEGIN"); err != nil {
		return err
	}
	r.inDeferredTx = true
	needRollback := true
	defer func() {
		r.inDeferredTx = false
		if needRollback {
			rbCtx, rbCancel := context.WithTimeout(context.Background(), dbReaderCleanupTimeout)
			defer rbCancel()
			_ = execOn(rbCtx, r.conn, "ROLLBACK")
		}
	}()
	if err := fn(); err != nil {
		return err
	}
	if err := r.exec("COMMIT"); err != nil {
		return err
	}
	needRollback = false
	return nil
}

func (h *HistoryDB) allWriter(q string, args ...any) ([]*Obj, error) {
	return h.allWriterCtx(context.Background(), q, args...)
}

func (h *HistoryDB) getWriter(q string, args ...any) (*Obj, error) {
	return h.getWriterCtx(context.Background(), q, args...)
}

func (h *HistoryDB) all(q string, args ...any) ([]*Obj, error) {
	return h.rowsCtx(context.Background(), q, -1, args...)
}

func (h *HistoryDB) rows(q string, max int, args ...any) ([]*Obj, error) {
	return h.rowsCtx(context.Background(), q, max, args...)
}

func (h *HistoryDB) each(q string, args []any, fn func(cols []string, vals []any) bool) error {
	return h.eachCtx(context.Background(), q, args, fn)
}

func (h *HistoryDB) get(q string, args ...any) (*Obj, error) {
	return h.getCtx(context.Background(), q, args...)
}
