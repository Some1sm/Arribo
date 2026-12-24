package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"math"
	"sync"
	"time"
)

const (
	dbReaderCleanupTimeout   = 2 * time.Second
	mutexTryLockPollInterval = 5 * time.Millisecond
)

func isCtxErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// normalizeCtxErr ensures that when a SQLite statement fails while its context
// is already done (for example, returning SQLITE_INTERRUPT), the caller sees
// the standard context error.
func normalizeCtxErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if isCtxErr(err) {
		return err
	}
	if ctx != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
	}
	if damagedFile(err) {
		historyDamageSeen.Add(1)
	}
	return err
}

// deriveStmtContext derives a statement context bounded by callerCtx, lifeCtx,
// and maxTimeout (defaulting to historyDBQueryTimeout).
func deriveStmtContext(callerCtx, lifeCtx context.Context, maxTimeout time.Duration) (context.Context, context.CancelFunc) {
	if callerCtx == nil {
		callerCtx = context.Background()
	}
	if maxTimeout <= 0 {
		maxTimeout = historyDBQueryTimeout
	}
	if err := callerCtx.Err(); err != nil {
		ctx, cancel := context.WithCancel(callerCtx)
		return ctx, cancel
	}
	if lifeCtx != nil {
		if err := lifeCtx.Err(); err != nil {
			ctx, cancel := context.WithCancel(lifeCtx)
			return ctx, cancel
		}
	}
	ctx, cancel := context.WithTimeout(callerCtx, maxTimeout)
	if lifeCtx == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(lifeCtx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// tryLockMutexCtx acquires mu without leaking a goroutine if ctx expires.
func tryLockMutexCtx(ctx context.Context, mu *sync.Mutex) bool {
	if mu.TryLock() {
		return true
	}
	if ctx == nil {
		mu.Lock()
		return true
	}
	if ctx.Err() != nil {
		return false
	}
	t := time.NewTicker(mutexTryLockPollInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			if mu.TryLock() {
				return true
			}
		}
	}
}

func (h *HistoryDB) ensureLifecycleContextsLocked() {
	if h.lifeCtx != nil {
		return
	}
	h.lifeCtx, h.lifeCancel = context.WithCancel(context.Background())
	h.readCtx, h.readCancel = context.WithCancel(h.lifeCtx)
	h.maintCtx, h.maintCancel = context.WithCancel(h.lifeCtx)
	if h.closed.Load() {
		h.lifeCancel()
	}
}

func (h *HistoryDB) lifeContext() context.Context {
	if h == nil {
		return context.Background()
	}
	h.handleMu.Lock()
	h.ensureLifecycleContextsLocked()
	ctx := h.lifeCtx
	h.handleMu.Unlock()
	return ctx
}

func (h *HistoryDB) readContext() context.Context {
	if h == nil {
		return context.Background()
	}
	h.handleMu.Lock()
	h.ensureLifecycleContextsLocked()
	ctx := h.readCtx
	h.handleMu.Unlock()
	return ctx
}

func (h *HistoryDB) maintContext() context.Context {
	if h == nil {
		return context.Background()
	}
	h.handleMu.Lock()
	h.ensureLifecycleContextsLocked()
	ctx := h.maintCtx
	h.handleMu.Unlock()
	return ctx
}

// cancelReadsAndMaintenance cancels active readDB queries and background
// maintenance loops without canceling shutdown persistence writes or
// checkpointing.
func (h *HistoryDB) cancelReadsAndMaintenance() {
	if h == nil {
		return
	}
	h.handleMu.Lock()
	h.ensureLifecycleContextsLocked()
	readCancel := h.readCancel
	maintCancel := h.maintCancel
	h.handleMu.Unlock()
	if readCancel != nil {
		readCancel()
	}
	if maintCancel != nil {
		maintCancel()
	}
}

func (h *HistoryDB) cancelLifecycle() {
	if h == nil {
		return
	}
	h.handleMu.Lock()
	h.ensureLifecycleContextsLocked()
	lifeCancel := h.lifeCancel
	h.handleMu.Unlock()
	if lifeCancel != nil {
		lifeCancel()
	}
}

// ctxRows wraps *sql.Rows with its derived statement context so mid-scan
// cancellation or deadline errors (such as SQLITE_INTERRUPT) returned by
// Scan or Err are normalized to standard context errors.
type ctxRows struct {
	rows *sql.Rows
	ctx  context.Context
}

func (r *ctxRows) Close() error {
	if r == nil || r.rows == nil {
		return nil
	}
	return r.rows.Close()
}

func (r *ctxRows) Next() bool {
	if r == nil || r.rows == nil {
		return false
	}
	return r.rows.Next()
}

func (r *ctxRows) Scan(dest ...any) error {
	if r == nil || r.rows == nil {
		return nil
	}
	return normalizeCtxErr(r.ctx, r.rows.Scan(dest...))
}

func (r *ctxRows) Err() error {
	if r == nil || r.rows == nil {
		return nil
	}
	return normalizeCtxErr(r.ctx, r.rows.Err())
}

func (r *dbReader) queryRows(q string, args ...any) (*ctxRows, context.CancelFunc, error) {
	r.h.fireQueryHooks(q)
	b, err := bindArgs(args)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := r.stmtContext()
	rows, err := r.conn.QueryContext(ctx, q, b...)
	if err != nil {
		cancel()
		return nil, nil, normalizeCtxErr(ctx, err)
	}
	return &ctxRows{rows: rows, ctx: ctx}, cancel, nil
}

func (r *dbReader) stmtContext() (context.Context, context.CancelFunc) {
	var lifeCtx context.Context
	if r != nil && r.h != nil {
		lifeCtx = r.h.readContext()
	}
	var callerCtx context.Context
	if r != nil {
		callerCtx = r.ctx
	}
	return deriveStmtContext(callerCtx, lifeCtx, historyDBQueryTimeout)
}

func (h *HistoryDB) execCtx(ctx context.Context, q string, args ...any) error {
	h.fireQueryHooks(q)
	if h.conn == nil {
		return errors.New("database unavailable")
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.lifeContext(), historyDBQueryTimeout)
	defer cancel()
	return h.noteWrite(h.conn, execOn(stmtCtx, h.conn, q, args...))
}

func (h *HistoryDB) runCtx(ctx context.Context, q string, args ...any) (runResult, error) {
	h.fireQueryHooks(q)
	if h.conn == nil {
		return runResult{}, errors.New("database unavailable")
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.lifeContext(), historyDBQueryTimeout)
	defer cancel()
	res, err := runOn(stmtCtx, h.conn, q, args...)
	return res, h.noteWrite(h.conn, err)
}

func (h *HistoryDB) allWriterCtx(ctx context.Context, q string, args ...any) ([]*Obj, error) {
	h.fireQueryHooks(q)
	if h.conn == nil {
		return nil, errors.New("database unavailable")
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.lifeContext(), historyDBQueryTimeout)
	defer cancel()
	return rowsOn(stmtCtx, h.conn, q, -1, args...)
}

func (h *HistoryDB) getWriterCtx(ctx context.Context, q string, args ...any) (*Obj, error) {
	h.fireQueryHooks(q)
	if h.conn == nil {
		return nil, errors.New("database unavailable")
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.lifeContext(), historyDBQueryTimeout)
	defer cancel()
	return getOn(stmtCtx, h.conn, q, args...)
}

func (h *HistoryDB) allCtx(ctx context.Context, q string, args ...any) ([]*Obj, error) {
	return h.rowsCtx(ctx, q, -1, args...)
}

func (h *HistoryDB) rowsCtx(ctx context.Context, q string, max int, args ...any) ([]*Obj, error) {
	h.fireQueryHooks(q)
	rdb, err := h.readPool()
	if err != nil {
		return nil, err
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.readContext(), historyDBQueryTimeout)
	defer cancel()
	return rowsOn(stmtCtx, rdb, q, max, args...)
}

func (h *HistoryDB) eachCtx(ctx context.Context, q string, args []any, fn func(cols []string, vals []any) bool) error {
	h.fireQueryHooks(q)
	rdb, err := h.readPool()
	if err != nil {
		return err
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.readContext(), historyDBQueryTimeout)
	defer cancel()
	return eachOn(stmtCtx, rdb, q, args, fn)
}

func (h *HistoryDB) queryRowsCtx(ctx context.Context, q string, args ...any) (*sql.Rows, context.CancelFunc, error) {
	h.fireQueryHooks(q)
	rdb, err := h.readPool()
	if err != nil {
		return nil, nil, err
	}
	b, err := bindArgs(args)
	if err != nil {
		return nil, nil, err
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.readContext(), historyDBQueryTimeout)
	rows, err := rdb.QueryContext(stmtCtx, q, b...)
	if err != nil {
		cancel()
		return nil, nil, normalizeCtxErr(stmtCtx, err)
	}
	return rows, cancel, nil
}

func (h *HistoryDB) getCtx(ctx context.Context, q string, args ...any) (*Obj, error) {
	h.fireQueryHooks(q)
	rdb, err := h.readPool()
	if err != nil {
		return nil, err
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.readContext(), historyDBQueryTimeout)
	defer cancel()
	return getOn(stmtCtx, rdb, q, args...)
}

func (h *HistoryDB) acquireReaderCtx(ctx context.Context) (*dbReader, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if !h.ensureOpen() {
		return nil, errors.New("database unavailable")
	}
	rdb, err := h.readPool()
	if err != nil {
		return nil, err
	}
	connCtx, cancel := deriveStmtContext(ctx, h.readContext(), historyDBQueryTimeout)
	defer cancel()
	conn, err := rdb.Conn(connCtx)
	if err != nil {
		return nil, normalizeCtxErr(connCtx, err)
	}
	return &dbReader{h: h, conn: conn, ctx: ctx}, nil
}

func (h *HistoryDB) withTxCtx(ctx context.Context, fn func() error) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if !h.ensureOpen() {
		return errors.New("database unavailable")
	}
	if !tryLockMutexCtx(ctx, &h.writeMu) {
		return ctx.Err()
	}
	defer h.writeMu.Unlock()
	if h.conn == nil {
		return errors.New("database unavailable")
	}
	if err := h.execCtx(ctx, "BEGIN IMMEDIATE"); err != nil {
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
	if err := h.execCtx(ctx, "COMMIT"); err != nil {
		return err
	}
	needRollback = false
	return nil
}

func (h *HistoryDB) recordStopVisitCtx(ctx context.Context, v *Obj) error {
	if v == nil || !truthy(v.Get("lineCode")) || !truthy(v.Get("vehicleId")) || !truthy(v.Get("stopName")) {
		return nil
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if !h.ensureOpen() {
		return errors.New("database unavailable")
	}
	if !tryLockMutexCtx(ctx, &h.writeMu) {
		return ctx.Err()
	}
	defer h.writeMu.Unlock()
	return h.recordStopVisitLockedCtx(ctx, v)
}

func (h *HistoryDB) recordStopVisitLockedCtx(ctx context.Context, v *Obj) error {
	if v == nil || !truthy(v.Get("lineCode")) || !truthy(v.Get("vehicleId")) || !truthy(v.Get("stopName")) {
		return nil
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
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
	if _, err := h.runCtx(ctx, `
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

// closeWithContext bounds h.mu, h.writeMu, and PRAGMA wal_checkpoint(TRUNCATE)
// to ctx, falling back to forceClose if the deadline expires.
func (h *HistoryDB) closeWithContext(ctx context.Context) bool {
	if h == nil {
		return true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	h.cancelReadsAndMaintenance()
	h.closed.Store(true)
	if !tryLockMutexCtx(ctx, &h.mu) {
		log.Printf("[HistoryDB] closeWithContext timed out acquiring h.mu; falling back to forceClose")
		h.forceClose()
		return false
	}
	if !tryLockMutexCtx(ctx, &h.writeMu) {
		h.mu.Unlock()
		log.Printf("[HistoryDB] closeWithContext timed out acquiring h.writeMu; falling back to forceClose")
		h.forceClose()
		return false
	}
	defer h.mu.Unlock()
	defer h.writeMu.Unlock()
	ok := h.closeDBLockedCtx(ctx)
	h.cancelLifecycle()
	return ok
}

func (h *HistoryDB) getVehicleTrailCtx(ctx context.Context, vehicleID any, minutesBack float64) ([]any, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if !h.ensureOpen() {
		return []any{}, nil
	}
	cutoff := float64(nowMs()) - minutesBack*60*1000
	rows, err := h.allCtx(ctx, `
        SELECT lat, lon, speed_kmh as speedKmh, bearing, delay_mins as delayMins, timestamp
        FROM vehicle_snapshots
        WHERE vehicle_id = ? AND timestamp >= ?
        ORDER BY timestamp ASC
        LIMIT 100
      `, jsString(vehicleID), cutoff)
	if err != nil {
		if isCtxErr(err) {
			return nil, err
		}
		log.Printf("[HistoryDB] getVehicleTrail error: %s", err.Error())
		return []any{}, nil
	}
	return objsToAny(rows), nil
}

func (h *HistoryDB) getJournalismReportCtx(ctx context.Context, hoursBack any, allLinesCatalog any) (*Obj, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if isUndef(hoursBack) {
		hoursBack = 24.0
	}
	catalog, _ := allLinesCatalog.([]any)
	if !h.ensureOpen() {
		return emptyJournalism().Set("error", "History database unavailable"), nil
	}
	res, err := h.journalismReportCtx(ctx, hoursBack, catalog)
	if err != nil {
		if isCtxErr(err) {
			return nil, err
		}
		log.Printf("[HistoryDB] getJournalismReport error: %s", err.Error())
		return emptyJournalism().Set("error", "Journalism report query failed"), nil
	}
	return res, nil
}

func (h *HistoryDB) getDelayIncidentsCtx(ctx context.Context, opts *Obj) (*Obj, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	lineCode := optOr(opts, "lineCode", "all")
	hours := optOr(opts, "hours", 168.0)
	limit := optOr(opts, "limit", 20.0)
	minDelay := optOr(opts, "minDelay", 5.0)
	if !h.ensureOpen() {
		return incidentsShell(lineCode, hours, minDelay, false), nil
	}
	res, err := h.delayIncidentsCtx(ctx, lineCode, hours, limit, minDelay)
	if err != nil {
		if isCtxErr(err) {
			return nil, err
		}
		log.Printf("[HistoryDB] getDelayIncidents error: %s", err.Error())
		return incidentsShell(lineCode, hours, minDelay, true), nil
	}
	return res, nil
}

func waitFlightCtx(ctx context.Context, done <-chan struct{}) error {
	if ctx == nil {
		<-done
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return nil
	}
}

func cleanGapIDs(ids any) []any {
	list, _ := ids.([]any)
	seen := map[float64]bool{}
	var out []any
	for _, x := range list {
		n := jsNumber(x)
		if !isFinite(n) || n != math.Trunc(n) || n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
		if len(out) == 12 {
			break
		}
	}
	return out
}

func (h *HistoryDB) getGpsGapsByIdsECtx(ctx context.Context, ids any) ([]*Obj, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !h.ensureOpen() {
		return nil, errors.New("History database unavailable")
	}
	clean := cleanGapIDs(ids)
	if len(clean) == 0 {
		return []*Obj{}, nil
	}
	marks := sqlPlaceholders(len(clean))
	return h.allCtx(ctx, `
        SELECT id, vehicle_id AS vehicleId, line_code AS lineCode, direction, lost_ts AS lostTs, gap_sec AS gapSec, stop_name AS stopName,
               lost_lat AS lostLat, lost_lon AS lostLon, regained_lat AS regainedLat, regained_lon AS regainedLon
        FROM gps_gaps WHERE id IN (`+marks+`)
      `, clean...)
}

func (h *HistoryDB) getGpsGapsByIds(ids any) ([]*Obj, error) {
	return h.getGpsGapsByIdsCtx(context.Background(), ids)
}

func (h *HistoryDB) getGpsGapsByIdsCtx(ctx context.Context, ids any) ([]*Obj, error) {
	rows, err := h.getGpsGapsByIdsECtx(ctx, ids)
	if err != nil {
		if !isCtxErr(err) {
			log.Printf("[HistoryDB] getGpsGapsByIds error: %s", err.Error())
		}
		return nil, err
	}
	return rows, nil
}

func (h *HistoryDB) getGpsGapHotspots(o gapOpts) *Obj {
	res, _ := h.getGpsGapHotspotsCtx(context.Background(), o)
	return res
}

func (h *HistoryDB) getGpsGapPasses(ids any, days any, now float64) *Obj {
	res, _ := h.getGpsGapPassesCtx(context.Background(), ids, days, now)
	return res
}

func (h *HistoryDB) getLineDelayStats(lineCode, hoursBack, lineID any) *Obj {
	res, _ := h.getLineDelayStatsCtx(context.Background(), lineCode, hoursBack, lineID)
	return res
}

func (h *HistoryDB) snapshotTrail(vehicleID any, from, to float64) []*Obj {
	return h.snapshotTrailCtx(context.Background(), vehicleID, from, to)
}

func (h *HistoryDB) journalismReport(hoursBack any, catalog []any) (*Obj, error) {
	return h.journalismReportCtx(context.Background(), hoursBack, catalog)
}

func (h *HistoryDB) monthlyReport(monthStr any) (*Obj, error) {
	return h.monthlyReportCtx(context.Background(), monthStr)
}

func (h *HistoryDB) delayIncidents(lineCode, hours, limit, minDelay any) (*Obj, error) {
	return h.delayIncidentsCtx(context.Background(), lineCode, hours, limit, minDelay)
}

func (h *HistoryDB) inspectIncident(opts *Obj) (*Obj, error) {
	return h.inspectIncidentCtx(context.Background(), opts)
}

func (h *HistoryDB) getOrComputeCsvPhantomSnapshot(hoursBack float64) (*csvPhantomSnapshot, error) {
	return h.getOrComputeCsvPhantomSnapshotCtx(context.Background(), hoursBack)
}

func (h *HistoryDB) getCsvFilterSnapshot(hoursBack float64, src csvSource) (*csvPhantomSnapshot, *csvRowCounts, error) {
	return h.getCsvFilterSnapshotCtx(context.Background(), hoursBack, src)
}

func (h *HistoryDB) signalEvidence(vehicleID, fromTs, toTs any) *Obj {
	return h.signalEvidenceCtx(context.Background(), vehicleID, fromTs, toTs)
}
