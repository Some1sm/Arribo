// Package sqlitec is the database/sql driver "sqlite": SQLite's own C library
// (compiled by github.com/mattn/go-sqlite3) behind a thin layer that crosses
// between Go and C once per batch of rows instead of several times per row.
//
// It accepts the same connection strings as the pure-Go driver it replaced:
// a path or a file: URI, with _pragma=name(value) parameters run on every new
// connection. Values come back as int64, float64, string, []byte or nil,
// whatever type the column was declared with.
package sqlitec

/*
#cgo CFLAGS: -O2 -std=gnu11
#cgo LDFLAGS: -lm
#cgo noescape ax_bind
#cgo nocallback ax_bind
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"strings"
	"sync"
	"time"
	"unsafe"

	_ "github.com/mattn/go-sqlite3" // compiles and links the SQLite library
)

// DriverName is the name the driver registers with database/sql.
const DriverName = "sqlite"

const (
	sqliteRow  = 100
	sqliteDone = 101
	sqliteBusy = 5

	stmtCacheSize = 48
	firstRowsBuf  = 4 << 10
	fullRowsBuf   = 64 << 10
)

// fullRows lends the large row buffers. Only the queries with many rows need
// one, so a connection keeps no more than the small one.
var fullRows = sync.Pool{New: func() any { return new([fullRowsBuf]byte) }}

func init() {
	if rc := C.ax_init(); rc != 0 {
		panic(fmt.Sprintf("sqlite: initialisation failed (%d)", int(rc)))
	}
	sql.Register(DriverName, Driver{})
}

// errNoStat4: without the detailed statistics SQLite picks plans for the
// history reports that take minutes instead of milliseconds.
var errNoStat4 = errors.New("SQLite was built without STAT4: build with -tags sqlite_stat4 (app/build.sh, or GOFLAGS=-tags=sqlite_stat4)")

// Version is the version of the SQLite library.
func Version() string { return C.GoString(C.ax_version()) }

// Error is an error reported by SQLite.
type Error struct {
	msg  string
	code int
}

func (e *Error) Error() string { return e.msg }

// Code returns SQLite's (extended) result code.
func (e *Error) Code() int { return e.code }

// ---------------------------------------------------------------- functions

// Function is a deterministic SQL function. Arguments and result are int64,
// float64, string, []byte (arguments only) or nil.
type Function func(args []driver.Value) (driver.Value, error)

type function struct {
	name  string
	nargs int
	fn    Function
}

var (
	funcsMu       sync.RWMutex
	funcs         []function
	localTimeFrom = -1 // index in funcs of the hour function; the datetime one follows
)

// RegisterFunction makes fn available on every connection opened afterwards.
func RegisterFunction(name string, nargs int, fn Function) {
	funcsMu.Lock()
	defer funcsMu.Unlock()
	funcs = append(funcs, function{name, nargs, fn})
}

// RegisterLocalTime registers two functions of one argument, a time in
// milliseconds: the hour ("07") and the date and time ("2026-12-22 07:05:00")
// in loc. Numbers between 1970 and 2100 are converted in C; hour and datetime
// answer everything else and define the expected results.
func RegisterLocalTime(hourName, datetimeName string, loc *time.Location, hour, datetime Function) {
	var starts []C.int64_t
	var offsets []C.int32_t
	offset := func(sec int64) int {
		_, off := time.Unix(sec, 0).In(loc).Zone()
		return off
	}
	add := func(sec int64) {
		starts = append(starts, C.int64_t(sec*1000))
		offsets = append(offsets, C.int32_t(offset(sec)))
	}
	end := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	add(0)
	// Compare the offset day by day and search each day it changes in for
	// the exact second. (Time.ZoneBounds would be shorter, but with the zone
	// data embedded in the binary it does not get past the last listed rule.)
	const day = 86400
	for t := int64(0); t < end.Unix(); t += day {
		if offset(t) == offset(t+day) {
			continue
		}
		lo, hi := t, t+day
		for hi-lo > 1 {
			if mid := (lo + hi) / 2; offset(mid) == offset(lo) {
				lo = mid
			} else {
				hi = mid
			}
		}
		add(hi)
	}
	starts = append(starts, C.int64_t(end.UnixMilli()))
	offsets = append(offsets, 0)
	C.ax_set_zone(&starts[0], &offsets[0], C.int(len(starts)))
	funcsMu.Lock()
	defer funcsMu.Unlock()
	localTimeFrom = len(funcs)
	funcs = append(funcs, function{hourName, 1, hour}, function{datetimeName, 1, datetime})
}

//export axCallGo
func axCallGo(id, argc C.int, argv *C.axValue, res *C.axResult) {
	funcsMu.RLock()
	fn := funcs[int(id)].fn
	funcsMu.RUnlock()
	var buf [8]driver.Value
	for i, a := range unsafe.Slice(argv, int(argc)) {
		switch a._type {
		case C.AX_INT:
			buf[i] = int64(a.i)
		case C.AX_FLOAT:
			buf[i] = float64(a.d)
		case C.AX_TEXT:
			buf[i] = C.GoStringN(a.p, a.n)
		case C.AX_BLOB:
			buf[i] = C.GoBytes(unsafe.Pointer(a.p), a.n)
		}
	}
	v, err := callFunction(fn, buf[:argc])
	if err != nil {
		msg := err.Error()
		res._type, res.p, res.n = C.AX_BLOB, C.CString(msg), C.int(len(msg))
		return
	}
	switch x := v.(type) {
	case nil:
	case int64:
		res._type, res.i = C.AX_INT, C.int64_t(x)
	case float64:
		res._type, res.d = C.AX_FLOAT, C.double(x)
	case string:
		res._type, res.p, res.n = C.AX_TEXT, C.CString(x), C.int(len(x))
	default:
		const msg = "unsupported function result"
		res._type, res.p, res.n = C.AX_BLOB, C.CString(msg), C.int(len(msg))
	}
}

// callFunction turns a panic into an error: it must not unwind through C.
func callFunction(fn Function, args []driver.Value) (v driver.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			v, err = nil, fmt.Errorf("function failed: %v", r)
		}
	}()
	return fn(args)
}

// ---------------------------------------------------------------- driver

// Driver implements driver.Driver.
type Driver struct{}

// Open opens a connection.
func (Driver) Open(dsn string) (driver.Conn, error) {
	var query string
	if pos := strings.IndexByte(dsn, '?'); pos >= 1 {
		query = dsn[pos+1:]
		if !strings.HasPrefix(dsn, "file:") {
			dsn = dsn[:pos]
		}
	}
	params, err := url.ParseQuery(query)
	if err != nil {
		return nil, err
	}
	name := C.CString(dsn)
	defer C.free(unsafe.Pointer(name))
	if C.ax_has_stat4() == 0 {
		return nil, errNoStat4
	}
	c := &Conn{stmts: map[string]*cachedStmt{}}
	if rc := C.ax_open(name, &c.db); rc != 0 {
		err := c.error(int(rc))
		if c.db != nil {
			C.ax_close(c.db)
		}
		return nil, err
	}
	if err := c.setUp(params["_pragma"]); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// Conn is one connection. Like every driver.Conn it is used by one goroutine
// at a time.
type Conn struct {
	db      *C.sqlite3
	stmts   map[string]*cachedStmt
	order   []string // least recently used first
	argbuf  []byte
	rowsBuf []byte // the buffer of the last finished Rows
}

type cachedStmt struct {
	st     *C.sqlite3_stmt
	params int
	inUse  bool
}

func (c *Conn) setUp(pragmas []string) error {
	funcsMu.RLock()
	list, local := funcs, localTimeFrom
	funcsMu.RUnlock()
	for i, f := range list {
		name := C.CString(f.name)
		rc := C.ax_create_go_function(c.db, name, C.int(f.nargs), C.int(i))
		C.free(unsafe.Pointer(name))
		if rc != 0 {
			return c.error(int(rc))
		}
	}
	if local >= 0 {
		hour, datetime := C.CString(list[local].name), C.CString(list[local+1].name)
		rc := C.ax_create_local_time(c.db, hour, C.int(local), datetime, C.int(local+1))
		C.free(unsafe.Pointer(hour))
		C.free(unsafe.Pointer(datetime))
		if rc != 0 {
			return c.error(int(rc))
		}
	}
	// The lock wait applies to the other pragmas too, so it goes first.
	for _, busy := range []bool{true, false} {
		for _, p := range pragmas {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(p)), "busy_timeout") != busy {
				continue
			}
			if _, err := c.ExecContext(context.Background(), "PRAGMA "+p, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Conn) error(rc int) error {
	str := C.GoString(C.ax_errstr(C.int(rc)))
	busy := ""
	if rc == sqliteBusy {
		busy = " (SQLITE_BUSY)"
	}
	if c.db != nil {
		if msg := C.GoString(C.ax_errmsg(c.db)); msg != str {
			str += ": " + msg
		}
	}
	return &Error{msg: fmt.Sprintf("%s (%d)%s", str, rc, busy), code: rc}
}

// Close implements driver.Conn.
func (c *Conn) Close() error {
	if c.db == nil {
		return nil
	}
	c.dropStmts()
	rc := C.ax_close(c.db)
	c.db = nil
	c.rowsBuf, c.argbuf = nil, nil
	if rc != 0 {
		return &Error{msg: fmt.Sprintf("close failed (%d)", int(rc)), code: int(rc)}
	}
	return nil
}

func (c *Conn) dropStmts() {
	for q, s := range c.stmts {
		if !s.inUse {
			C.ax_finalize(s.st)
		}
		delete(c.stmts, q)
	}
	c.order = c.order[:0]
}

// IsValid implements driver.Validator.
func (c *Conn) IsValid() bool { return c.db != nil }

// ResetSession implements driver.SessionResetter.
func (c *Conn) ResetSession(context.Context) error {
	if c.db == nil {
		return driver.ErrBadConn
	}
	return nil
}

// watch interrupts the running statement when ctx ends. The returned function
// must be called when the statement is finished; after it returns no
// interrupt can reach a later statement.
func (c *Conn) watch(ctx context.Context) func() {
	if ctx == nil || ctx.Done() == nil {
		return func() {}
	}
	released, done := make(chan struct{}), make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		// SQLite forgets an interrupt that arrives while nothing runs, so
		// repeat it until the statement has noticed.
		t := time.NewTicker(2 * time.Millisecond)
		defer t.Stop()
		for {
			C.ax_interrupt(c.db)
			select {
			case <-released:
				return
			case <-t.C:
			}
		}
	})
	return func() {
		close(released)
		if !stop() {
			<-done
		}
	}
}

func ctxErr(ctx context.Context, err error) error {
	if err != nil && ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// prepare compiles the first statement of query. st is nil when there is
// none (white space or a comment); tail is where the next one starts.
func (c *Conn) prepare(query string) (st *C.sqlite3_stmt, tail int, err error) {
	if query == "" {
		return nil, 0, nil
	}
	var n C.int
	rc := C.ax_prepare(c.db, (*C.char)(unsafe.Pointer(unsafe.StringData(query))), C.int(len(query)), &st, &n)
	if rc != 0 {
		return nil, 0, c.error(int(rc))
	}
	return st, int(n), nil
}

// acquire returns a statement for query, from the cache when the query holds
// exactly one. rest is the remaining text after the first statement.
func (c *Conn) acquire(query string) (s *cachedStmt, rest string, err error) {
	if s = c.stmts[query]; s != nil && !s.inUse {
		s.inUse = true
		for i, q := range c.order {
			if q == query {
				c.order = append(append(c.order[:i:i], c.order[i+1:]...), query)
				break
			}
		}
		return s, "", nil
	}
	st, tail, err := c.prepare(query)
	if err != nil {
		return nil, "", err
	}
	rest = query[tail:]
	if st == nil {
		return nil, rest, nil
	}
	return &cachedStmt{st: st, params: int(C.ax_param_count(st)), inUse: true}, rest, nil
}

// release resets the statement and keeps it for the next use of the same
// query, or finalises it.
func (c *Conn) release(query string, s *cachedStmt, keep bool) {
	s.inUse = false
	if c.stmts[query] == s {
		C.ax_reset(s.st)
		return
	}
	if !keep || c.stmts[query] != nil {
		C.ax_finalize(s.st)
		return
	}
	C.ax_reset(s.st)
	if len(c.order) >= stmtCacheSize {
		for i, q := range c.order {
			if old := c.stmts[q]; !old.inUse {
				C.ax_finalize(old.st)
				delete(c.stmts, q)
				c.order = append(c.order[:i], c.order[i+1:]...)
				break
			}
		}
	}
	c.stmts[query] = s
	c.order = append(c.order, query)
}

// Only statements that read or change rows are worth keeping. PRAGMA and
// schema statements are one-off, and a kept one would pin its schema.
func cacheable(query string) bool {
	q := strings.TrimLeft(query, " \t\r\n")
	if len(q) < 6 {
		return false
	}
	switch strings.ToUpper(q[:6]) {
	case "SELECT", "INSERT", "UPDATE", "DELETE", "REPLAC":
		return true
	}
	return strings.EqualFold(q[:4], "WITH")
}

func (c *Conn) encodeArgs(args []driver.NamedValue) ([]byte, error) {
	b := c.argbuf[:0]
	for _, a := range args {
		if a.Name != "" {
			return nil, errors.New("sqlite: named parameters are not supported")
		}
		switch x := a.Value.(type) {
		case nil:
			b = append(b, C.AX_NULL)
		case int64:
			b = binary.NativeEndian.AppendUint64(append(b, C.AX_INT), uint64(x))
		case bool:
			var v uint64
			if x {
				v = 1
			}
			b = binary.NativeEndian.AppendUint64(append(b, C.AX_INT), v)
		case float64:
			b = binary.NativeEndian.AppendUint64(append(b, C.AX_FLOAT), math.Float64bits(x))
		case string:
			b = append(binary.NativeEndian.AppendUint32(append(b, C.AX_TEXT), uint32(len(x))), x...)
		case []byte:
			b = append(binary.NativeEndian.AppendUint32(append(b, C.AX_BLOB), uint32(len(x))), x...)
		default:
			return nil, fmt.Errorf("sqlite: unsupported argument type %T", x)
		}
	}
	c.argbuf = b
	return b, nil
}

func bytePtr(b []byte) *C.uchar { return (*C.uchar)(unsafe.Pointer(unsafe.SliceData(b))) }

var errOneParam = errors.New("sqlite: ExecInts needs a statement with one parameter")

type result struct{ changes, lastID int64 }

func (r result) LastInsertId() (int64, error) { return r.lastID, nil }
func (r result) RowsAffected() (int64, error) { return r.changes, nil }

func (c *Conn) run(s *cachedStmt, args []driver.NamedValue) (result, error) {
	if len(args) < s.params {
		return result{}, fmt.Errorf("missing argument with index %d", len(args)+1)
	}
	b, err := c.encodeArgs(args[:s.params])
	if err != nil {
		return result{}, err
	}
	var changes, lastID C.int64_t
	if rc := C.ax_run(c.db, s.st, bytePtr(b), C.int(len(b)), &changes, &lastID); rc != 0 {
		return result{}, c.error(int(rc))
	}
	return result{int64(changes), int64(lastID)}, nil
}

// ExecContext implements driver.ExecerContext. The query may hold several
// statements; each takes the arguments it needs, in order.
func (c *Conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer c.watch(ctx)()
	var res result
	for first := true; strings.TrimSpace(query) != "" || first; first = false {
		s, rest, err := c.acquire(query)
		if err != nil {
			return nil, ctxErr(ctx, err)
		}
		if s != nil {
			r, err := c.run(s, args)
			if err == nil {
				res = r
				args = args[s.params:]
			}
			c.release(query, s, err == nil && rest == "" && cacheable(query))
			if err != nil {
				return nil, ctxErr(ctx, err)
			}
		}
		query = rest
	}
	return res, nil
}

// QueryContext implements driver.QueryerContext. Statements before the last
// one are run to completion.
func (c *Conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	unwatch := c.watch(ctx)
	for {
		s, rest, err := c.acquire(query)
		if err != nil {
			unwatch()
			return nil, ctxErr(ctx, err)
		}
		last := strings.TrimSpace(rest) == ""
		if s == nil {
			if last {
				unwatch()
				return &Rows{c: c, done: true}, nil
			}
			query = rest
			continue
		}
		if !last {
			_, err := c.run(s, args)
			if err == nil {
				args = args[s.params:]
			}
			c.release(query, s, false)
			if err != nil {
				unwatch()
				return nil, ctxErr(ctx, err)
			}
			query = rest
			continue
		}
		return c.rows(ctx, query, s, args, rest == "" && cacheable(query), unwatch)
	}
}

func (c *Conn) rows(ctx context.Context, query string, s *cachedStmt, args []driver.NamedValue, keep bool, unwatch func()) (driver.Rows, error) {
	r := &Rows{c: c, ctx: ctx, s: s, query: query, keep: keep, unwatch: unwatch}
	fail := func(err error) (driver.Rows, error) {
		r.keep = false
		_ = r.Close()
		return nil, ctxErr(ctx, err)
	}
	if len(args) < s.params {
		return fail(fmt.Errorf("missing argument with index %d", len(args)+1))
	}
	b, err := c.encodeArgs(args[:s.params])
	if err != nil {
		return fail(err)
	}
	if len(b) > 0 {
		if rc := C.ax_bind(s.st, bytePtr(b), C.int(len(b))); rc != 0 {
			return fail(c.error(int(rc)))
		}
	}
	// The first batch is small: most queries return a handful of rows, and a
	// caller that stops early should not pay for rows it never reads.
	r.buf, c.rowsBuf = c.rowsBuf, nil
	if r.buf == nil {
		r.buf = make([]byte, firstRowsBuf)
	}
	if err := r.fill(min(firstRowsBuf, len(r.buf))); err != nil {
		return fail(err)
	}
	n := int(C.ax_column_count(s.st))
	r.columns = make([]string, n)
	for i := range r.columns {
		r.columns[i] = C.GoString(C.ax_column_name(s.st, C.int(i)))
	}
	return r, nil
}

// BeginTx implements driver.ConnBeginTx.
func (c *Conn) BeginTx(ctx context.Context, _ driver.TxOptions) (driver.Tx, error) {
	if _, err := c.ExecContext(ctx, "BEGIN", nil); err != nil {
		return nil, err
	}
	return tx{c}, nil
}

// Begin implements driver.Conn.
func (c *Conn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

type tx struct{ c *Conn }

func (t tx) Commit() error {
	_, err := t.c.ExecContext(context.Background(), "COMMIT", nil)
	return err
}

func (t tx) Rollback() error {
	// SQLite itself has already rolled back after some errors.
	if C.ax_autocommit(t.c.db) != 0 {
		return nil
	}
	_, err := t.c.ExecContext(context.Background(), "ROLLBACK", nil)
	return err
}

// Prepare implements driver.Conn.
func (c *Conn) Prepare(query string) (driver.Stmt, error) {
	s, rest, err := c.acquire(query)
	if err != nil {
		return nil, err
	}
	if s == nil || strings.TrimSpace(rest) != "" {
		if s != nil {
			c.release(query, s, false)
		}
		return &Stmt{c: c, query: query, params: -1}, nil
	}
	params := s.params
	c.release(query, s, cacheable(query))
	return &Stmt{c: c, query: query, params: params}, nil
}

// Stmt is a prepared statement: a query whose compiled form normally stays in
// the connection's cache.
type Stmt struct {
	c      *Conn
	query  string
	params int
}

// Close implements driver.Stmt.
func (s *Stmt) Close() error { return nil }

// NumInput implements driver.Stmt.
func (s *Stmt) NumInput() int { return s.params }

// ExecContext implements driver.StmtExecContext.
func (s *Stmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return s.c.ExecContext(ctx, s.query, args)
}

// QueryContext implements driver.StmtQueryContext.
func (s *Stmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return s.c.QueryContext(ctx, s.query, args)
}

func named(args []driver.Value) []driver.NamedValue {
	out := make([]driver.NamedValue, len(args))
	for i, a := range args {
		out[i] = driver.NamedValue{Ordinal: i + 1, Value: a}
	}
	return out
}

// Exec implements driver.Stmt.
func (s *Stmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.ExecContext(context.Background(), named(args))
}

// Query implements driver.Stmt.
func (s *Stmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), named(args))
}

// ---------------------------------------------------------------- rows

const internSlots = 256

// Rows is a result set, read from C a buffer at a time.
type Rows struct {
	c       *Conn
	ctx     context.Context
	s       *cachedStmt
	query   string
	keep    bool
	unwatch func()
	columns []string

	buf     []byte
	pos     int
	end     int
	left    int  // rows still in buf
	pending bool // the statement stands on a row that did not fit in buf
	done    bool // no rows after those in buf
	err     error

	// Text repeats a lot (line codes, stop names). Each slot keeps the last
	// boxed string that hashed to it, so a repeated value costs no allocation.
	intern *[internSlots]driver.Value
}

// Columns implements driver.Rows.
func (r *Rows) Columns() []string { return r.columns }

// Close implements driver.Rows.
func (r *Rows) Close() error {
	if r.unwatch != nil {
		r.unwatch()
		r.unwatch = nil
	}
	if r.s != nil {
		r.c.release(r.query, r.s, r.keep)
		r.s = nil
	}
	switch {
	case len(r.buf) == fullRowsBuf:
		fullRows.Put((*[fullRowsBuf]byte)(r.buf))
	case len(r.buf) <= firstRowsBuf:
		r.c.rowsBuf = r.buf
	}
	r.buf = nil
	r.left, r.done = 0, true
	return nil
}

func (r *Rows) fill(size int) error {
	for {
		var used, n C.int
		pending := C.int(0)
		if r.pending {
			pending = 1
		}
		rc := C.ax_step_rows(r.s.st, pending, bytePtr(r.buf), C.int(size), &used, &n)
		if rc == C.AX_GROW {
			r.pending = true
			size = int(used)
			if size > len(r.buf) {
				r.buf = make([]byte, size)
			}
			continue
		}
		r.pos, r.end, r.left = 0, int(used), int(n)
		r.pending = rc == sqliteRow
		switch rc {
		case sqliteRow:
		case sqliteDone:
			r.done = true
		default:
			// The rows read before the error are still delivered.
			r.done = true
			r.err = ctxErr(r.ctx, r.c.error(int(rc)))
			if r.left == 0 {
				return r.err
			}
		}
		return nil
	}
}

// more makes sure a row is left in the buffer, reading the next batch when it
// is empty. It returns false after the last row.
func (r *Rows) more() (bool, error) {
	if r.left > 0 {
		return true, nil
	}
	if r.err != nil {
		return false, r.err
	}
	if r.done {
		return false, nil
	}
	if r.ctx != nil {
		if err := r.ctx.Err(); err != nil {
			return false, err
		}
	}
	if len(r.buf) < fullRowsBuf {
		r.buf = fullRows.Get().(*[fullRowsBuf]byte)[:]
	}
	if err := r.fill(len(r.buf)); err != nil {
		return false, err
	}
	return r.left > 0, nil
}

// Next implements driver.Rows.
func (r *Rows) Next(dest []driver.Value) error {
	more, err := r.more()
	if err != nil {
		return err
	}
	if !more {
		return io.EOF
	}
	r.left--
	b, p := r.buf[:r.end], r.pos
	for i := range dest {
		tag := b[p]
		p++
		switch tag {
		case C.AX_NULL:
			dest[i] = nil
		case C.AX_INT:
			dest[i] = int64(binary.NativeEndian.Uint64(b[p:]))
			p += 8
		case C.AX_FLOAT:
			dest[i] = math.Float64frombits(binary.NativeEndian.Uint64(b[p:]))
			p += 8
		case C.AX_TEXT:
			n := int(binary.NativeEndian.Uint32(b[p:]))
			p += 4
			dest[i] = r.text(b[p : p+n])
			p += n
		default:
			n := int(binary.NativeEndian.Uint32(b[p:]))
			p += 4
			dest[i] = append(make([]byte, 0, n), b[p:p+n]...)
			p += n
		}
	}
	r.pos = p
	return nil
}

func (r *Rows) text(b []byte) driver.Value {
	if len(b) == 0 {
		return ""
	}
	if len(b) > 64 {
		return string(b)
	}
	h := uint32(2166136261)
	for _, x := range b {
		h = (h ^ uint32(x)) * 16777619
	}
	if r.intern == nil {
		r.intern = new([internSlots]driver.Value)
	}
	slot := &r.intern[(h^h>>16)%internSlots]
	if s, ok := (*slot).(string); ok && s == string(b) {
		return *slot
	}
	v := driver.Value(string(b))
	*slot = v
	return v
}
