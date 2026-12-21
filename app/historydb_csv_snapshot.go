package main

import (
	"context"
	"errors"
	"log"
	"runtime/debug"
	"sync"
	"time"
)

const (
	csvFilterCacheTTL            = 60 * time.Second
	csvFilterCacheMaxEntries     = 8
	csvFilterMaxExcludedIDs      = 250_000
	csvFilterMaxTotalExcludedIDs = 250_000
	csvFilterInsertBatchSize     = 500
)

type csvTableSnapshot struct {
	total       float64
	maxID       int64
	excludedIDs []int64
	hasIDs      bool
	gen         uint64
}

// errCsvFlightPanic is what waiters get when a detached CSV flight panics.
var errCsvFlightPanic = errors.New("csv snapshot computation panicked")

type csvTableFlight struct {
	done    chan struct{}
	snap    *csvTableSnapshot
	err     error
	rdr     *dbReader
	waiters int
	cancel  context.CancelFunc
}

type csvPhantomSnapshot struct {
	hoursBack  float64
	cutoff     float64
	until      float64
	createdAt  time.Time
	windows    []relinkWindow
	evictTimer *time.Timer // protected by HistoryDB.csvSnapMu

	mu           sync.Mutex
	logs         *csvTableSnapshot
	logsFlight   *csvTableFlight
	visits       *csvTableSnapshot
	visitsFlight *csvTableFlight
}

type csvSnapFlight struct {
	done    chan struct{}
	snap    *csvPhantomSnapshot
	err     error
	rdr     *dbReader
	waiters int
	cancel  context.CancelFunc
}

func (h *HistoryDB) csvFilterTTL() time.Duration {
	if h.csvSnapTTL > 0 {
		return h.csvSnapTTL
	}
	return csvFilterCacheTTL
}

func (h *HistoryDB) csvFilterMaxIDs() int {
	if h.csvSnapMaxIDs > 0 {
		return h.csvSnapMaxIDs
	}
	return csvFilterMaxExcludedIDs
}

func (h *HistoryDB) csvFilterMaxTotalIDs() int {
	if h.csvSnapMaxTotalIDs > 0 {
		return h.csvSnapMaxTotalIDs
	}
	return csvFilterMaxTotalExcludedIDs
}

func (h *HistoryDB) deleteCsvSnapLocked(key float64) {
	if h.csvSnaps == nil {
		return
	}
	if prev := h.csvSnaps[key]; prev != nil && prev.evictTimer != nil {
		prev.evictTimer.Stop()
		prev.evictTimer = nil
	}
	delete(h.csvSnaps, key)
}

func (h *HistoryDB) pruneExpiredCsvSnapsLocked(now time.Time, ttl time.Duration) {
	for k, v := range h.csvSnaps {
		if v == nil || now.Sub(v.createdAt) >= ttl {
			h.deleteCsvSnapLocked(k)
		}
	}
}

func (h *HistoryDB) clearCsvSnaps() {
	h.csvSnapMu.Lock()
	for _, snap := range h.csvSnaps {
		if snap != nil && snap.evictTimer != nil {
			snap.evictTimer.Stop()
			snap.evictTimer = nil
		}
	}
	h.csvSnaps = nil
	h.csvSnapFlights = nil
	h.readerSnaps = nil
	h.csvSnapMu.Unlock()
}

func (r *dbReader) cleanupTempTables(cleanupCtx context.Context) {
	if r == nil || r.conn == nil {
		return
	}
	key := r.rawConnKey()
	usedTemp := r.usedTemp
	r.usedTemp = false

	var dropLogs, dropVisits, dropRelink bool
	if r.h == nil || key == nil {
		dropLogs = usedTemp
		dropVisits = usedTemp
		dropRelink = usedTemp
	} else {
		r.h.csvSnapMu.Lock()
		st := r.h.readerSnaps[key]
		if usedTemp || st != nil {
			if !r.h.closed.Load() {
				r.h.pruneExpiredCsvSnapsLocked(time.Now(), r.h.csvFilterTTL())
			}
			var keepLogs, keepVisits bool
			if st != nil && !r.h.closed.Load() && (st.logsGen != 0 || st.visitsGen != 0) {
				for _, s := range r.h.csvSnaps {
					if s == nil {
						continue
					}
					s.mu.Lock()
					if st.logsGen != 0 && s.logs != nil && s.logs.hasIDs && s.logs.gen == st.logsGen {
						keepLogs = true
					}
					if st.visitsGen != 0 && s.visits != nil && s.visits.hasIDs && s.visits.gen == st.visitsGen {
						keepVisits = true
					}
					s.mu.Unlock()
					if (st.logsGen == 0 || keepLogs) && (st.visitsGen == 0 || keepVisits) {
						break
					}
				}
			}
			dropLogs = !keepLogs && (usedTemp || (st != nil && st.logsGen != 0))
			dropVisits = !keepVisits && (usedTemp || (st != nil && st.visitsGen != 0))
			dropRelink = usedTemp
			if st != nil {
				if !keepLogs {
					st.logsGen = 0
				}
				if !keepVisits {
					st.visitsGen = 0
				}
				if st.logsGen == 0 && st.visitsGen == 0 {
					delete(r.h.readerSnaps, key)
				}
			}
		}
		r.h.csvSnapMu.Unlock()
	}

	if dropLogs {
		_ = execOn(cleanupCtx, r.conn, "DROP TABLE IF EXISTS temp.excluded_logs;")
	}
	if dropVisits {
		_ = execOn(cleanupCtx, r.conn, "DROP TABLE IF EXISTS temp.excluded_visits;")
	}
	if dropRelink {
		_ = execOn(cleanupCtx, r.conn, "DROP TABLE IF EXISTS temp.relink_windows;")
	}
}

func (h *HistoryDB) totalCsvCachedIDsLocked() int {
	total := 0
	for _, s := range h.csvSnaps {
		if s == nil {
			continue
		}
		total += len(s.windows)
		s.mu.Lock()
		if s.logs != nil && s.logs.hasIDs {
			total += len(s.logs.excludedIDs)
		}
		if s.visits != nil && s.visits.hasIDs {
			total += len(s.visits.excludedIDs)
		}
		s.mu.Unlock()
	}
	return total
}

func (h *HistoryDB) nextCsvSnapGen() uint64 {
	h.csvSnapMu.Lock()
	h.csvSnapGen++
	gen := h.csvSnapGen
	h.csvSnapMu.Unlock()
	return gen
}

func (r *dbReader) setRelinkWindowsCached(rs []relinkWindow) error {
	return r.writeRelinkWindows(len(rs), func(i int) (any, any, any, any) {
		row := rs[i]
		return row.vehicleID, row.lineCode, row.staleFromTs, row.staleToTs
	})
}

func (h *HistoryDB) computeCsvPhantomSnapshot(ctx context.Context, hoursBack float64, cacheable bool, ttl time.Duration) (*csvPhantomSnapshot, *dbReader, error) {
	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, nil, err
	}
	handedOver := false
	defer func() {
		if !handedOver {
			r.close()
		}
	}()
	now := float64(nowMs())
	cutoff := now - hoursBack*3600*1000
	sc := lineScope{since: cutoff - 3*3600*1000, until: now, lineWhereSQL: mataroScopeSQL}
	var p *phantomStretches
	if err := r.withDeferredTx(func() error {
		var txErr error
		p, txErr = r.findPhantomStretches(sc)
		return txErr
	}); err != nil {
		return nil, nil, err
	}
	wins := make([]relinkWindow, len(p.windows))
	for i, w := range p.windows {
		wins[i] = relinkWindow{
			vehicleID:   jsString(w.Get("vehicleId")),
			lineCode:    jsString(w.Get("lineCode")),
			staleFromTs: jsNumber(w.Get("staleFromTs")),
			staleToTs:   jsNumber(w.Get("staleToTs")),
		}
	}
	snap := &csvPhantomSnapshot{
		hoursBack: hoursBack,
		cutoff:    cutoff,
		until:     now,
		createdAt: time.Now(),
		windows:   wins,
	}
	if cacheable {
		h.csvSnapMu.Lock()
		if !h.closed.Load() {
			if h.csvSnaps == nil {
				h.csvSnaps = map[float64]*csvPhantomSnapshot{}
			}
			h.pruneExpiredCsvSnapsLocked(snap.createdAt, ttl)
			h.deleteCsvSnapLocked(hoursBack)
			h.csvSnaps[hoursBack] = snap
			snap.evictTimer = time.AfterFunc(ttl, func() {
				h.csvSnapMu.Lock()
				if !h.closed.Load() && h.csvSnaps != nil && h.csvSnaps[hoursBack] == snap {
					snap.evictTimer = nil
					delete(h.csvSnaps, hoursBack)
				}
				h.csvSnapMu.Unlock()
			})
			for len(h.csvSnaps) > csvFilterCacheMaxEntries {
				var oldestKey float64
				var oldestTime time.Time
				first := true
				for k, v := range h.csvSnaps {
					if k == hoursBack {
						continue
					}
					if first || v.createdAt.Before(oldestTime) {
						oldestKey = k
						oldestTime = v.createdAt
						first = false
					}
				}
				if first {
					break
				}
				h.deleteCsvSnapLocked(oldestKey)
			}
		}
		h.csvSnapMu.Unlock()
	}
	handedOver = true
	return snap, r, nil
}

func (h *HistoryDB) waitCsvSnapFlight(ctx context.Context, hoursBack float64, flight *csvSnapFlight) (*csvPhantomSnapshot, *dbReader, error) {
	waitErr := waitFlightCtx(ctx, flight.done)
	var toClose *dbReader
	var claimedRdr *dbReader
	var outSnap *csvPhantomSnapshot
	var outErr error
	var cancelFn context.CancelFunc

	h.csvSnapMu.Lock()
	flight.waiters--
	if waitErr != nil {
		if flight.waiters == 0 {
			if h.csvSnapFlights[hoursBack] == flight {
				delete(h.csvSnapFlights, hoursBack)
			}
			toClose = flight.rdr
			flight.rdr = nil
			cancelFn = flight.cancel
		}
		h.csvSnapMu.Unlock()
		if toClose != nil {
			toClose.close()
		}
		if cancelFn != nil {
			cancelFn()
		}
		return nil, nil, waitErr
	}
	outSnap = flight.snap
	outErr = flight.err
	if outErr == nil && flight.rdr != nil {
		claimedRdr = flight.rdr
		flight.rdr = nil
	} else if flight.waiters == 0 && flight.rdr != nil {
		toClose = flight.rdr
		flight.rdr = nil
	}
	h.csvSnapMu.Unlock()

	if toClose != nil {
		toClose.close()
	}
	if claimedRdr != nil {
		claimedRdr.ctx = ctx
	}
	return outSnap, claimedRdr, outErr
}

func (h *HistoryDB) getOrComputeCsvPhantomSnapshotCtx(ctx context.Context, hoursBack float64) (*csvPhantomSnapshot, *dbReader, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	cacheable := isFinite(hoursBack)
	ttl := h.csvFilterTTL()
	if !cacheable {
		return h.computeCsvPhantomSnapshot(ctx, hoursBack, false, ttl)
	}
	nowTime := time.Now()

	h.csvSnapMu.Lock()
	h.pruneExpiredCsvSnapsLocked(nowTime, ttl)
	if e := h.csvSnaps[hoursBack]; e != nil {
		h.csvSnapMu.Unlock()
		return e, nil, nil
	}
	if f := h.csvSnapFlights[hoursBack]; f != nil {
		f.waiters++
		h.csvSnapMu.Unlock()
		return h.waitCsvSnapFlight(ctx, hoursBack, f)
	}
	if h.csvSnapFlights == nil {
		h.csvSnapFlights = map[float64]*csvSnapFlight{}
	}
	flightCtx, cancel := context.WithCancel(context.Background())
	flight := &csvSnapFlight{
		done:    make(chan struct{}),
		waiters: 1,
		cancel:  cancel,
	}
	h.csvSnapFlights[hoursBack] = flight
	h.csvSnapMu.Unlock()

	go func() {
		var outSnap *csvPhantomSnapshot
		var rdr *dbReader
		outErr := errCsvFlightPanic
		// Detached from the worker op, so its recover does not cover this
		// goroutine: an unrecovered panic here would end the process.
		recoverRun("HistoryDB CSV snapshot", func() {
			outSnap, rdr, outErr = h.computeCsvPhantomSnapshot(flightCtx, hoursBack, true, ttl)
		})
		var toClose *dbReader
		h.csvSnapMu.Lock()
		flight.snap = outSnap
		flight.err = outErr
		if outErr == nil && rdr != nil && flight.waiters > 0 {
			flight.rdr = rdr
		} else {
			toClose = rdr
		}
		if h.csvSnapFlights[hoursBack] == flight {
			delete(h.csvSnapFlights, hoursBack)
		}
		h.csvSnapMu.Unlock()
		if toClose != nil {
			toClose.close()
		}
		cancel()
		close(flight.done)
	}()

	return h.waitCsvSnapFlight(ctx, hoursBack, flight)
}

func (h *HistoryDB) waitCsvTableFlight(ctx context.Context, snap *csvPhantomSnapshot, table string, flight *csvTableFlight) (*csvPhantomSnapshot, *csvTableSnapshot, *dbReader, bool, error) {
	waitErr := waitFlightCtx(ctx, flight.done)
	var toClose *dbReader
	var claimedRdr *dbReader
	var outTbl *csvTableSnapshot
	var outErr error
	var cancelFn context.CancelFunc

	snap.mu.Lock()
	flight.waiters--
	if waitErr != nil {
		if flight.waiters == 0 {
			if table == "logs" && snap.logsFlight == flight {
				snap.logsFlight = nil
			} else if table != "logs" && snap.visitsFlight == flight {
				snap.visitsFlight = nil
			}
			toClose = flight.rdr
			flight.rdr = nil
			cancelFn = flight.cancel
		}
		snap.mu.Unlock()
		if toClose != nil {
			toClose.close()
		}
		if cancelFn != nil {
			cancelFn()
		}
		return nil, nil, nil, false, waitErr
	}
	outTbl = flight.snap
	outErr = flight.err
	if outErr == nil && flight.rdr != nil {
		claimedRdr = flight.rdr
		flight.rdr = nil
	} else if flight.waiters == 0 && flight.rdr != nil {
		toClose = flight.rdr
		flight.rdr = nil
	}
	snap.mu.Unlock()

	if toClose != nil {
		toClose.close()
	}
	if outErr != nil {
		return nil, nil, nil, false, outErr
	}
	if claimedRdr != nil {
		claimedRdr.ctx = ctx
		return snap, outTbl, claimedRdr, true, nil
	}
	return snap, outTbl, nil, false, nil
}

func (h *HistoryDB) getCsvFilterSnapshotCtx(ctx context.Context, hoursBack float64, table string) (*csvPhantomSnapshot, *csvTableSnapshot, *dbReader, bool, error) {
	snap, rdr, err := h.getOrComputeCsvPhantomSnapshotCtx(ctx, hoursBack)
	if err != nil {
		return nil, nil, nil, false, err
	}

	snap.mu.Lock()
	var existing *csvTableSnapshot
	var existingFlight *csvTableFlight
	if table == "logs" {
		existing = snap.logs
		existingFlight = snap.logsFlight
	} else {
		existing = snap.visits
		existingFlight = snap.visitsFlight
	}
	if existing != nil {
		snap.mu.Unlock()
		return snap, existing, rdr, false, nil
	}
	if existingFlight != nil {
		existingFlight.waiters++
		snap.mu.Unlock()
		if rdr != nil {
			rdr.close()
			rdr = nil
		}
		return h.waitCsvTableFlight(ctx, snap, table, existingFlight)
	}
	flightCtx, cancel := context.WithCancel(context.Background())
	flight := &csvTableFlight{
		done:    make(chan struct{}),
		waiters: 1,
		cancel:  cancel,
	}
	if table == "logs" {
		snap.logsFlight = flight
	} else {
		snap.visitsFlight = flight
	}
	snap.mu.Unlock()

	if rdr != nil {
		rdr.ctx = flightCtx
	}

	go func() {
		var outTbl *csvTableSnapshot
		var outErr error
		var toClose *dbReader
		defer func() {
			// Same as the phantom flight: the worker op's recover is not on this stack.
			if p := recover(); p != nil {
				log.Printf("[HistoryDB CSV filter] Recovered panic: %v\n%s", p, debug.Stack())
				outTbl, outErr = nil, errCsvFlightPanic
			}
			snap.mu.Lock()
			flight.snap = outTbl
			flight.err = outErr
			if outErr == nil && rdr != nil && flight.waiters > 0 {
				flight.rdr = rdr
				rdr = nil
			} else {
				toClose = rdr
				rdr = nil
			}
			if table == "logs" && snap.logsFlight == flight {
				snap.logsFlight = nil
			} else if table != "logs" && snap.visitsFlight == flight {
				snap.visitsFlight = nil
			}
			snap.mu.Unlock()
			if toClose != nil {
				toClose.close()
			}
			cancel()
			close(flight.done)
		}()

		if rdr == nil {
			var acqErr error
			rdr, acqErr = h.acquireReaderCtx(flightCtx)
			if acqErr != nil {
				outErr = acqErr
				return
			}
		}

		var tempName, srcTable, tsCol, scopeSQL, countSQL string
		isVisits := table != "logs"
		if table == "logs" {
			tempName = "excluded_logs"
			srcTable = "delay_logs"
			tsCol = "timestamp"
			scopeSQL = mataroScopeSQL
			countSQL = `
        SELECT COUNT(*) as total
        FROM delay_logs
        WHERE timestamp >= ? AND timestamp <= ? AND id <= ? AND delay_mins > -15` + mataroScopeSQL + ` AND id NOT IN (SELECT id FROM temp.excluded_logs)
      `
		} else {
			tempName = "excluded_visits"
			srcTable = "stop_visits"
			tsCol = "last_ts"
			scopeSQL = mataroVisitsScopeSQL
			countSQL = `
        SELECT COUNT(*) as total
        FROM stop_visits
        WHERE last_ts >= ? AND last_ts <= ? AND id <= ? AND ` + validDelaySQL + mataroVisitsScopeSQL + ` AND id NOT IN (SELECT id FROM temp.excluded_visits)
      `
		}

		var maxID int64
		var excludedIDs []int64
		var excludedOverLimit bool
		total := 0.0
		if err := rdr.withDeferredTx(func() error {
			if err := rdr.setRelinkWindowsCached(snap.windows); err != nil {
				return err
			}
			idx, err := rdr.relinkIndex()
			if err != nil {
				return err
			}
			m, err := rdr.get("SELECT COALESCE(MAX(id), 0) AS max_id FROM " + srcTable)
			if err != nil {
				return err
			}
			if m != nil {
				maxID = int64(jsNumber(or(m.Get("max_id"), 0.0)))
			}
			excludedIDs, excludedOverLimit, err = rdr.populateExcludedTable(tempName, srcTable, tsCol, scopeSQL, []any{snap.cutoff, snap.until}, isVisits, idx, h.csvFilterMaxIDs())
			if err != nil {
				return err
			}
			c, err := rdr.get(countSQL, snap.cutoff, snap.until, maxID)
			if err != nil {
				return err
			}
			if c != nil {
				total = jsNumber(or(c.Get("total"), 0.0))
			}
			return nil
		}); err != nil {
			outErr = err
			return
		}

		tSnap := &csvTableSnapshot{total: total, maxID: maxID}
		var assignedGen uint64
		h.csvSnapMu.Lock()
		h.pruneExpiredCsvSnapsLocked(time.Now(), h.csvFilterTTL())
		if !excludedOverLimit && len(excludedIDs) <= h.csvFilterMaxIDs() && h.totalCsvCachedIDsLocked()+len(excludedIDs) <= h.csvFilterMaxTotalIDs() {
			h.csvSnapGen++
			assignedGen = h.csvSnapGen
			tSnap.excludedIDs = excludedIDs
			tSnap.hasIDs = true
			tSnap.gen = assignedGen
		}
		snap.mu.Lock()
		if table == "logs" {
			snap.logs = tSnap
		} else {
			snap.visits = tSnap
		}
		snap.mu.Unlock()
		h.csvSnapMu.Unlock()

		if assignedGen != 0 {
			rdr.setExcludedGen(table, assignedGen)
		}

		outTbl = tSnap
	}()

	return h.waitCsvTableFlight(ctx, snap, table, flight)
}

func (h *HistoryDB) applyCsvTableFilter(r *dbReader, snap *csvPhantomSnapshot, tbl *csvTableSnapshot, table string, alreadyApplied bool) (string, error) {
	tempName := "excluded_logs"
	if table != "logs" {
		tempName = "excluded_visits"
	}
	clause := " AND id NOT IN (SELECT id FROM temp." + tempName + ")"
	if tbl.hasIDs && len(tbl.excludedIDs) == 0 {
		return "", nil
	}
	if alreadyApplied {
		return clause, nil
	}
	if !tbl.hasIDs {
		if err := r.setRelinkWindowsCached(snap.windows); err != nil {
			return "", err
		}
		sf, err := r.serviceFilter(serviceFilterOpts{
			since:        snap.cutoff,
			until:        snap.until,
			tables:       []string{table},
			windowsReady: true,
			hasMaxID:     true,
			maxID:        tbl.maxID,
		})
		if err != nil {
			return "", err
		}
		if table == "logs" {
			return sf.logs, nil
		}
		return sf.visits, nil
	}
	if r.hasExcludedGen(table, tbl.gen) {
		return clause, nil
	}
	if err := r.insertExcludedIDs(tempName, tbl.excludedIDs); err != nil {
		return "", err
	}
	r.setExcludedGen(table, tbl.gen)
	return clause, nil
}
