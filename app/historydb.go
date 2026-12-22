package main

// Port of src/historyDb.js, part 1: opening the database (schema, pragmas,
// custom SQL functions, migrations), the write paths, and the query helpers.
//
// node:sqlite binds every JavaScript number as REAL and returns INTEGER and
// REAL columns alike as numbers; the helpers below do the same (numbers are
// bound as float64 and read back as float64) so SQL arithmetic and the JSON
// produced from rows match.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"arribo/internal/sqlitec"
)

const (
	timesSourceDerivedLive     = "derived_timetable"
	timesSourceDerivedBackfill = "derived_timetable_backfill"
	provObserved               = "observed"
	provMixed                  = "mixed"
	provNone                   = "none"
)

func hasStoredTimes(row *Obj) bool {
	if row == nil {
		return false
	}
	return truthy(row.Get("scheduledTime")) && row.Get("scheduledTime") != "" && truthy(row.Get("actualTime")) && row.Get("actualTime") != ""
}

func classifyTimes(row *Obj) string {
	if !hasStoredTimes(row) {
		return provNone
	}
	ts := row.Get("timesSource")
	if ts == timesSourceDerivedBackfill {
		return timesSourceDerivedBackfill
	}
	if ts == timesSourceDerivedLive {
		return timesSourceDerivedLive
	}
	return provObserved
}

type provCounts struct{ observed, derived, backfill, none float64 }

func countTimesProvenance(rows []*Obj) provCounts {
	var c provCounts
	for _, r := range rows {
		switch classifyTimes(r) {
		case provObserved:
			c.observed++
		case timesSourceDerivedLive:
			c.derived++
		case timesSourceDerivedBackfill:
			c.backfill++
		default:
			c.none++
		}
	}
	return c
}

func summariseTimesProvenance(c provCounts) string {
	var present []string
	if c.observed > 0 {
		present = append(present, provObserved)
	}
	if c.derived > 0 {
		present = append(present, timesSourceDerivedLive)
	}
	if c.backfill > 0 {
		present = append(present, timesSourceDerivedBackfill)
	}
	if len(present) == 0 {
		return provNone
	}
	if len(present) == 1 {
		return present[0]
	}
	return provMixed
}

var mataroLineIDs = mataroAgency.LineIDs
var mataroLineCodes = func() []string {
	out := make([]string, len(mataroLineIDs))
	for i, id := range mataroLineIDs {
		out[i] = "L" + id
	}
	return out
}()

func quotedList(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = "'" + x + "'"
	}
	return strings.Join(q, ", ")
}

// The "all lines" scope of the delay_logs and stop_visits reports: Mataró's rows
// (agency_id) on Mataró's line codes. Every row is Mataró's today, so the
// agency_id term changes no result; it keeps the reports Mataró-only once
// other operators are ingested.
var mataroScopeSQL = " AND agency_id = '" + mataroAgency.ID + "' AND (line_code IN (" + quotedList(mataroLineCodes) + ") AND line_id IN (" +
	quotedList(append(append([]string{}, mataroLineIDs...), mataroLineCodes...)) + "))"
var mataroVisitsScopeSQL = " AND agency_id = '" + mataroAgency.ID + "' AND (line_code IN (" + quotedList(mataroLineCodes) + "))"

// mataroAgencySQL keeps a per-line or per-stop Mataró query on Mataró's
// rows. stop_visits also holds the GTFS-RT operators' station visits under
// their own line codes, and FGC's L6, L7 and L8 share Mataró's codes: a
// filter on line_code alone mixed FGC trains into Mataró's lines 6-8.
var mataroAgencySQL = " AND agency_id = '" + mataroAgency.ID + "'"

func appendMataroScope(where string, isAll bool) string {
	if isAll {
		return where + mataroScopeSQL
	}
	return where
}

const (
	episodeGapMs         = 5 * 60 * 1000
	worstHourMinVisits   = 20
	snapshotContextMs    = 5 * 60 * 1000
	edgeCaseLimit        = 150
	signalMarginMs       = 60 * 1000
	defaultSnapshotHours = 6
)

func noLineStatsDB() *Obj {
	return O("totalVisits", 0.0, "totalSamples", 0.0, "sampleCount", 0.0, "avgDelayMins", nil, "maxDelayMins", nil,
		"onTimePct", nil, "earlyPct", nil, "latePct", nil, "moderateLatePct", nil, "severeLatePct", nil, "isBaseline", true)
}

var (
	dataVersionOnce sync.Once
	dataVersion     string
)

// getDataVersion: the source asks git, then package.json. The image has no
// git, so the package.json version is what production reports.
func getDataVersion() string {
	dataVersionOnce.Do(func() {
		if v := os.Getenv("ARRIBO_DATA_VERSION"); v != "" {
			dataVersion = v
			return
		}
		b, err := os.ReadFile(filepath.Join(appRoot, "package.json"))
		if err == nil {
			if pkg, ok := parseJSONValue(b).(*Obj); ok && !isUndef(pkg.Get("version")) {
				dataVersion = "v" + jsString(pkg.Get("version"))
				return
			}
		}
		dataVersion = "v3.0.0"
	})
	return dataVersion
}

func matchesMadridHour(t time.Time, yr, mo, da, hr int) bool {
	return t.Year() == yr && int(t.Month()) == mo && t.Day() == da && t.Hour() == hr && t.Minute() == 0 && t.Second() == 0
}

// toMadridUtcEpoch converts a Europe/Madrid wall-clock hour (yr-mo-da hr:00:00)
// to UTC epoch milliseconds. Nonexistent spring-forward hours return ok=false,
// and repeated autumn fall-back hours resolve to the earlier occurrence.
func toMadridUtcEpoch(yr, mo, da, hr int) (float64, bool) {
	ms := localTimeToUtcDate(yr, mo-1, da, hr, 0, 0)
	if earlier := ms - 3600000; matchesMadridHour(madridTime(earlier), yr, mo, da, hr) {
		ms = earlier
	}
	if !matchesMadridHour(madridTime(ms), yr, mo, da, hr) {
		return 0, false
	}
	return float64(ms), true
}

var reMonthStr = regexp.MustCompile(`^\d{4}-\d{2}$`)

type monthRange struct {
	Year, Month    int
	MonthStr       string
	StartTs, EndTs float64
}

func getMadridMonthRange(monthStr any) monthRange {
	var y, m int
	if s, ok := monthStr.(string); ok && reMonthStr.MatchString(s) {
		y = int(parseIntJS(s[:4]))
		m = int(parseIntJS(s[5:]))
	} else {
		t := madridTime(nowMs())
		y, m = t.Year(), int(t.Month())
	}
	nextY, nextM := y, m+1
	if m == 12 {
		nextY, nextM = y+1, 1
	}
	startTs, _ := toMadridUtcEpoch(y, m, 1, 0)
	endTs, _ := toMadridUtcEpoch(nextY, nextM, 1, 0)
	return monthRange{
		Year: y, Month: m,
		MonthStr: numToString(float64(y)) + "-" + padStart(numToString(float64(m)), 2, "0"),
		StartTs:  startTs,
		EndTs:    endTs,
	}
}

// HistoryDB is the worker's SQLite store.
type HistoryDB struct {
	mu                     sync.Mutex
	writeMu                sync.Mutex
	handleMu               sync.Mutex
	dbPath                 string
	snapshotRetentionHours float64
	delayRetentionDays     float64
	db                     *sql.DB
	conn                   *sql.Conn
	readDB                 *sql.DB
	closed                 atomic.Bool
	lifeCtx                context.Context
	lifeCancel             context.CancelFunc
	readCtx                context.Context
	readCancel             context.CancelFunc
	maintCtx               context.Context
	maintCancel            context.CancelFunc
	stopCoords             map[string][2]float64
	stopCoordsLoaded       bool
	lastWriteErrMs         atomic.Int64
	onQuery                func(string)
	queryHook              func(q string)
	csvSnapMu              sync.Mutex
	csvSnaps               map[float64]*csvPhantomSnapshot
	csvSnapCalls           map[float64]*sharedCall[*csvPhantomSnapshot]
	csvSnapTTL             time.Duration // optional override for tests; 0 = csvFilterCacheTTL
	readConnMaxIdle        time.Duration // optional override for tests; 0 = historyDBReadConnMaxIdle

	vehiclesPrunedOn string // Madrid date of the last pruneVehicles

	// The last full lists of kinds read (historydb_rows.go).
	visitKindsKept atomic.Pointer[kindTable[visitKind]]
	delayKindsKept atomic.Pointer[kindTable[delayKind]]
}

const (
	historyDBReadMaxOpenConns = 4
	historyDBReadMaxIdleConns = 1
	historyDBReadConnMaxIdle  = 2 * time.Minute
)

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

var sqlFuncsOnce sync.Once

// jsDateMs is new Date(n).getTime(), ok=false for an Invalid Date.
func jsDateMs(n float64) (int64, bool) {
	if !isFinite(n) || math.Abs(n) > 8.64e15 {
		return 0, false
	}
	return int64(math.Trunc(n)), true
}

func sqlArgToJS(v driver.Value) any {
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
		return float64(x.UnixMilli())
	}
	return v
}

// argTruthy and argNum are truthy / Number() of a SQL function argument as
// the JS callback sees it (sqlArgToJS), without boxing the common numbers.
func argTruthy(v driver.Value) bool {
	switch x := v.(type) {
	case nil:
		return false
	case int64:
		return x != 0
	case float64:
		return truthyNum(x)
	}
	return truthy(sqlArgToJS(v))
}

func argNum(v driver.Value) float64 {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case float64:
		return x
	}
	return jsNumber(sqlArgToJS(v))
}

// depotName is /cotxeres|depot|taller/ on the lower-cased name. For ASCII
// names it compares without building the lower-cased copy.
func depotName(name string) bool {
	for i := 0; i < len(name); i++ {
		if name[i] >= utf8.RuneSelf {
			l := jsLower(name)
			return strings.Contains(l, "cotxeres") || strings.Contains(l, "depot") || strings.Contains(l, "taller")
		}
	}
	return asciiContainsFold(name, "cotxeres") || asciiContainsFold(name, "depot") || asciiContainsFold(name, "taller")
}

// asciiContainsFold: ASCII s contains lower-case ASCII pat, ignoring case.
func asciiContainsFold(s, pat string) bool {
	for i := 0; i+len(pat) <= len(s); i++ {
		j := 0
		for ; j < len(pat); j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != pat[j] {
				break
			}
		}
		if j == len(pat) {
			return true
		}
	}
	return false
}

var errInvalidTime = errors.New("Invalid time value")

func madridHourAny(v any) (string, error) {
	if !truthy(v) {
		return "00", nil
	}
	ms, ok := jsDateMs(jsNumber(v))
	if !ok {
		return "", errInvalidTime
	}
	return pad2(madridTime(ms).Hour()), nil
}

func madridDatetimeAny(v any) (string, error) {
	if !truthy(v) {
		return "", nil
	}
	ms, ok := jsDateMs(jsNumber(v))
	if !ok {
		return "", errInvalidTime
	}
	return madridTime(ms).Format("2006-01-02 15:04:05"), nil
}

func isTelemetryAnomalyValues(tsTruthy bool, t, d float64, stopName string, lineCode any) bool {
	if !tsTruthy {
		return false
	}
	if depotName(stopName) {
		return true
	}
	if isOutsideRevenueService(lineCode, t) {
		return true
	}
	if isFinite(d) && d >= 10 && isServiceStartup(lineCode, t, float64(startupWindowMin)) {
		return true
	}
	return false
}

func isTelemetryAnomalyAny(ts, delay, stopName, lineCode any) bool {
	if !truthy(ts) {
		return false
	}
	name := ""
	if nv, ok := stopName.(string); ok {
		name = nv
	} else {
		name = jsString(or(stopName, ""))
	}
	return isTelemetryAnomalyValues(true, jsNumber(ts), jsNumber(delay), name, lineCode)
}

func registerSQLFunctions() {
	sqlFuncsOnce.Do(func() {
		one := func(f func(any) (string, error)) sqlitec.Function {
			return func(args []driver.Value) (driver.Value, error) {
				return f(sqlArgToJS(args[0]))
			}
		}
		sqlitec.RegisterLocalTime("madrid_hour", "madrid_datetime", madrid, one(madridHourAny), one(madridDatetimeAny))
		sqlitec.RegisterFunction("is_telemetry_anomaly", 4, func(args []driver.Value) (driver.Value, error) {
			if !argTruthy(args[0]) {
				return 0.0, nil
			}
			name := ""
			if nv, ok := args[2].(string); ok {
				name = nv
			} else {
				name = jsString(or(sqlArgToJS(args[2]), ""))
			}
			if isTelemetryAnomalyValues(true, argNum(args[0]), argNum(args[1]), name, sqlArgToJS(args[3])) {
				return 1.0, nil
			}
			return 0.0, nil
		})
	})
}

func (h *HistoryDB) init() bool { return h.ensureOpen() }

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
	if err != nil {
		log.Printf("[HistoryDB] Failed to initialize SQLite: %s", err.Error())
		return false
	}
	log.Printf("[HistoryDB] SQLite Database Initialized successfully at %s", h.dbPath)
	return true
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
			h.rollbackWriterCleanup()
		}
	}()
	if err := fn(); err != nil {
		return err
	}
	if err := h.exec("COMMIT"); err != nil {
		return err
	}
	needRollback = false
	return nil
}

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

// objs converts rows to []any for JSON output.
func objsToAny(rows []*Obj) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = r
	}
	return out
}

// ---------------------------------------------------------------- writes

func finiteOr(v any, def any) any {
	if n := jsNumber(v); isFinite(n) {
		return n
	}
	return def
}

func (h *HistoryDB) recordVehicleSnapshot(snap *Obj) {
	if snap == nil || !truthy(snap.Get("vehicleId")) {
		return
	}
	if !h.ensureOpen() {
		return
	}
	ts := snap.Get("timestamp")
	if !truthy(ts) {
		ts = float64(nowMs())
	}
	rt := 0.0
	if snap.Get("isRealTime") != false {
		rt = 1
	}
	agencyID, mode := rowAgency(snap)
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.conn == nil {
		return
	}
	if _, err := h.run(`
          INSERT INTO vehicle_snapshots
          (vehicle_id, line_id, line_code, agency, lat, lon, speed_kmh, bearing, delay_mins, is_realtime, status, timestamp, agency_id, mode)
          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        `,
		jsString(snap.Get("vehicleId")),
		jsString(or(snap.Get("lineId"), "")),
		jsUpper(jsString(or(snap.Get("lineCode"), ""))),
		jsString(or(snap.Get("agency"), "Transit")),
		finiteOr(snap.Get("lat"), 0.0),
		finiteOr(snap.Get("lon"), 0.0),
		finiteOr(snap.Get("speedKmh"), nil),
		finiteOr(snap.Get("bearing"), 0.0),
		finiteOr(snap.Get("delayMins"), nil),
		rt,
		jsString(or(snap.Get("status"), "active")),
		bindNumberish(ts),
		agencyID, mode,
	); err != nil {
		h.logWriteErr("recordSnapshot", err)
	}
}

// rowAgency is the operator and transport mode a history row is stored
// under: the record's agencyId / mode when the caller gives them, else
// Mataró's urban bus, which every caller is today.
func rowAgency(o *Obj) (string, string) {
	return jsString(or(o.Get("agencyId"), "mataro")), jsString(or(o.Get("mode"), "bus"))
}

// bindNumberish binds a value the way the source passes it straight through
// (a number, or whatever the caller put there).
func bindNumberish(v any) any {
	switch x := v.(type) {
	case float64, string, nil:
		return x
	case bool:
		return v // refused by bindArgs, like node:sqlite
	}
	return v
}

func (h *HistoryDB) stopCoordsMap() map[string][2]float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopCoordsLoaded {
		return h.stopCoords
	}
	b, err := os.ReadFile(filepath.Join(appRoot, "data", "cities", "mataro", "mataro_paradas.json"))
	if err != nil {
		return map[string][2]float64{}
	}
	coords := map[string][2]float64{}
	raw := parseJSONValue(b)
	var list []any
	if a, ok := raw.([]any); ok {
		list = a
	} else if o, ok := raw.(*Obj); ok {
		list, _ = or(o.Get("message"), []any{}).([]any)
	}
	for _, x := range list {
		p, _ := x.(*Obj)
		if p == nil {
			continue
		}
		name, ok := p.Get("name").(string)
		lat, ok1 := p.Get("latitude").(float64)
		lon, ok2 := p.Get("longitude").(float64)
		if !ok || name == "" || !ok1 || !ok2 || !isFinite(lat) || !isFinite(lon) {
			continue
		}
		clean := jsLower(jsTrim(strings.SplitN(name, " - ", 2)[0]))
		coords[clean] = [2]float64{lat, lon}
	}
	h.stopCoords = coords
	h.stopCoordsLoaded = true
	return h.stopCoords
}

func (h *HistoryDB) stopDistance(a, b string) any {
	if a == "" || b == "" {
		return nil
	}
	if jsLower(a) == jsLower(b) {
		return 0.0
	}
	m := h.stopCoordsMap()
	pa, okA := m[jsLower(jsTrim(strings.SplitN(a, " - ", 2)[0]))]
	pb, okB := m[jsLower(jsTrim(strings.SplitN(b, " - ", 2)[0]))]
	if !okA || !okB {
		return nil
	}
	return distM(pa[0], pa[1], pb[0], pb[1])
}

func (h *HistoryDB) recordDelayLog(e *Obj) {
	if e == nil || !truthy(e.Get("lineCode")) {
		return
	}
	if !h.ensureOpen() {
		return
	}
	delay := jsNumber(e.Get("delayMins"))
	if !isFinite(delay) || delay <= -15 || delay > 300 {
		return
	}
	rt, delayed := 0.0, 0.0
	if truthy(e.Get("isRealTime")) {
		rt = 1
	}
	if delay > 3 {
		delayed = 1
	}
	ts := e.Get("timestamp")
	if !truthy(ts) {
		ts = float64(nowMs())
	}
	agencyID, mode := rowAgency(e)
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.conn == nil {
		return
	}
	if _, err := h.run(`
          INSERT INTO delay_logs
          (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time, is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        `,
		jsString(or(e.Get("vehicleId"), "")),
		jsUpper(jsString(or(e.Get("lineId"), ""))),
		jsUpper(jsString(or(e.Get("lineCode"), ""))),
		jsString(or(e.Get("agency"), "Transit")),
		jsString(or(e.Get("stopId"), "")),
		jsString(or(e.Get("stopName"), "")),
		delay,
		jsString(or(e.Get("scheduledTime"), "")),
		jsString(or(e.Get("actualTime"), "")),
		rt, delayed,
		bindNumberish(ts),
		jsString(or(e.Get("direction"), "")),
		jsString(or(e.Get("timesSource"), "")),
		finiteOr(e.Get("observedAt"), nil),
		agencyID, mode,
	); err != nil {
		h.logWriteErr("recordDelayLog", err)
	}
}

func (h *HistoryDB) recordStopVisit(v *Obj) {
	if v == nil || !truthy(v.Get("lineCode")) || !truthy(v.Get("vehicleId")) || !truthy(v.Get("stopName")) {
		return
	}
	if !h.ensureOpen() {
		return
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	_ = h.recordStopVisitLocked(v)
}

func (h *HistoryDB) recordStopVisitLocked(v *Obj) error {
	if v == nil || !truthy(v.Get("lineCode")) || !truthy(v.Get("vehicleId")) || !truthy(v.Get("stopName")) {
		return nil
	}
	if h.conn == nil {
		return errors.New("database unavailable")
	}
	delay := jsNumber(v.Get("delayMins"))
	if !isFinite(delay) || delay <= -15 || delay > 300 {
		return nil
	}
	now := float64(nowMs())
	dir := ""
	if !v.IsUndef("direction") {
		dir = jsString(v.Get("direction"))
	}
	rt := 0.0
	if v.Get("isRealTime") != false {
		rt = 1
	}
	var measured any
	if m := v.Get("measuredDelayMins"); !isNullish(m) {
		measured = jsNumber(m)
	}
	var agrees any
	if a, ok := v.Get("tripAgrees").(float64); ok && (a == 1 || a == 0) {
		agrees = a
	}
	agencyID, mode := rowAgency(v)
	if _, err := h.run(`
          INSERT INTO stop_visits
          (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, scheduled_time, actual_time, times_source, is_realtime, measured_delay_mins, source, measured_method, trip_agrees, agency_id, mode)
          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        `,
		jsString(or(v.Get("vehicleId"), "")),
		jsUpper(jsString(or(v.Get("lineCode"), ""))),
		dir,
		jsString(or(v.Get("stopName"), "")),
		jsNumber(or(v.Get("firstTs"), or(v.Get("lastTs"), now))),
		jsNumber(or(v.Get("lastTs"), now)),
		delay,
		jsNumber(or(v.Get("sampleCount"), 1.0)),
		jsString(or(v.Get("scheduledTime"), "")),
		jsString(or(v.Get("actualTime"), "")),
		jsString(or(v.Get("timesSource"), "")),
		rt,
		measured,
		jsString(or(v.Get("source"), "live")),
		jsString(or(v.Get("measuredMethod"), "")),
		agrees,
		agencyID, mode,
	); err != nil {
		h.logWriteErr("recordStopVisit", err)
		return err
	}
	return nil
}

func (h *HistoryDB) recordGpsGap(g *Obj) {
	if g == nil || !truthy(g.Get("vehicleId")) {
		return
	}
	if !h.ensureOpen() {
		return
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	h.recordGpsGapLocked(g)
}

func (h *HistoryDB) recordGpsGapLocked(g *Obj) {
	if g == nil || !truthy(g.Get("vehicleId")) {
		return
	}
	if h.conn == nil {
		return
	}
	b2f := func(v any) float64 {
		if truthy(v) {
			return 1
		}
		return 0
	}
	gap := jsNumber(g.Get("gapSec"))
	if math.IsNaN(gap) || gap == 0 {
		gap = 0
	}
	agencyID, mode := rowAgency(g)
	if _, err := h.run(`
          INSERT INTO gps_gaps
          (vehicle_id, line_code, direction, lost_ts, regained_ts, gap_sec, lost_lat, lost_lon, regained_lat, regained_lon, stop_name, at_terminal, feed_wide, agency_id, mode)
          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        `,
		jsString(g.Get("vehicleId")),
		jsUpper(jsString(or(g.Get("lineCode"), ""))),
		jsString(or(g.Get("direction"), "")),
		jsNumber(g.Get("lostTs")),
		jsNumber(g.Get("regainedTs")),
		jsRound(gap),
		jsNumber(g.Get("lostLat")),
		jsNumber(g.Get("lostLon")),
		jsNumber(g.Get("regainedLat")),
		jsNumber(g.Get("regainedLon")),
		jsString(or(g.Get("stopName"), "")),
		b2f(g.Get("atTerminal")),
		b2f(g.Get("feedWide")),
		agencyID, mode,
	); err != nil {
		h.logWriteErr("recordGpsGap", err)
	}
}

func (h *HistoryDB) getVehicleTrail(vehicleID any, minutesBack float64) []any {
	res, _ := h.getVehicleTrailCtx(context.Background(), vehicleID, minutesBack)
	if res == nil {
		return []any{}
	}
	return res
}

func (h *HistoryDB) close() {
	h.closeWithContext(context.Background())
}

// forceClose tears down SQLite pools for a wedged worker without blocking on
// h.mu or h.writeMu. It marks the database closed immediately, skips the WAL
// truncate checkpoint, and closes the underlying *sql.DB pools directly when
// a wedged goroutine still holds h.mu or h.writeMu.
func (h *HistoryDB) forceClose() {
	if h == nil {
		return
	}
	h.closed.Store(true)
	h.cancelLifecycle()
	h.clearCsvSnaps()

	gotMu := h.mu.TryLock()
	if gotMu {
		defer h.mu.Unlock()
	}
	gotWrite := h.writeMu.TryLock()
	if gotWrite {
		defer h.writeMu.Unlock()
	}

	h.handleMu.Lock()
	rdb := h.readDB
	h.readDB = nil
	wdb := h.db
	h.db = nil
	var conn *sql.Conn
	if gotMu && gotWrite {
		conn = h.conn
		h.conn = nil
	}
	h.handleMu.Unlock()

	if rdb != nil {
		if err := rdb.Close(); err != nil {
			log.Printf("[HistoryDB] forceClose readDB error: %s", err.Error())
		}
	}
	if conn != nil {
		if err := conn.Close(); err != nil && !errors.Is(err, sql.ErrConnDone) {
			log.Printf("[HistoryDB] forceClose conn error: %s", err.Error())
		}
	}
	if wdb != nil {
		if err := wdb.Close(); err != nil {
			log.Printf("[HistoryDB] forceClose db error: %s", err.Error())
		}
	}
}

// parseJSONValue is JSON.parse for a file's bytes (undefined on error).
func parseJSONValue(b []byte) any {
	v, err := parseJSON(b)
	if err != nil {
		return Undefined
	}
	return v
}
