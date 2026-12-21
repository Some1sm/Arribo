package main

import (
	"context"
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

type csvTableFlight struct {
	done chan struct{}
	snap *csvTableSnapshot
	err  error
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
	done chan struct{}
	snap *csvPhantomSnapshot
	err  error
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

func (h *HistoryDB) totalCsvCachedIDsLocked() int {
	total := 0
	for _, s := range h.csvSnaps {
		if s == nil {
			continue
		}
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

func (h *HistoryDB) getOrComputeCsvPhantomSnapshotCtx(ctx context.Context, hoursBack float64) (*csvPhantomSnapshot, *dbReader, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	cacheable := isFinite(hoursBack)
	ttl := h.csvFilterTTL()
	nowTime := time.Now()

	var flight *csvSnapFlight
	if cacheable {
		h.csvSnapMu.Lock()
		h.pruneExpiredCsvSnapsLocked(nowTime, ttl)
		if e := h.csvSnaps[hoursBack]; e != nil {
			h.csvSnapMu.Unlock()
			return e, nil, nil
		}
		if f := h.csvSnapFlights[hoursBack]; f != nil {
			h.csvSnapMu.Unlock()
			if err := waitFlightCtx(ctx, f.done); err != nil {
				return nil, nil, err
			}
			return f.snap, nil, f.err
		}
		if h.csvSnapFlights == nil {
			h.csvSnapFlights = map[float64]*csvSnapFlight{}
		}
		flight = &csvSnapFlight{done: make(chan struct{})}
		h.csvSnapFlights[hoursBack] = flight
		h.csvSnapMu.Unlock()
	}

	var outSnap *csvPhantomSnapshot
	var outErr error
	if flight != nil {
		defer func() {
			flight.snap = outSnap
			flight.err = outErr
			h.csvSnapMu.Lock()
			if h.csvSnapFlights[hoursBack] == flight {
				delete(h.csvSnapFlights, hoursBack)
			}
			h.csvSnapMu.Unlock()
			close(flight.done)
		}()
	}

	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		outErr = err
		return nil, nil, err
	}
	now := float64(nowMs())
	cutoff := now - hoursBack*3600*1000
	sc := lineScope{since: cutoff - 3*3600*1000, until: now, lineWhereSQL: mataroScopeSQL}
	var p *phantomStretches
	if err := r.withDeferredTx(func() error {
		var txErr error
		p, txErr = r.findPhantomStretches(sc)
		return txErr
	}); err != nil {
		r.close()
		outErr = err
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
	outSnap = snap
	return snap, r, nil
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
		snap.mu.Unlock()
		if rdr != nil {
			rdr.close()
			rdr = nil
		}
		if err := waitFlightCtx(ctx, existingFlight.done); err != nil {
			return nil, nil, nil, false, err
		}
		if existingFlight.err != nil {
			return nil, nil, nil, false, existingFlight.err
		}
		return snap, existingFlight.snap, nil, false, nil
	}
	flight := &csvTableFlight{done: make(chan struct{})}
	if table == "logs" {
		snap.logsFlight = flight
	} else {
		snap.visitsFlight = flight
	}
	snap.mu.Unlock()

	var outTbl *csvTableSnapshot
	var outErr error
	defer func() {
		flight.snap = outTbl
		flight.err = outErr
		snap.mu.Lock()
		if table == "logs" && snap.logsFlight == flight {
			snap.logsFlight = nil
		} else if table != "logs" && snap.visitsFlight == flight {
			snap.visitsFlight = nil
		}
		snap.mu.Unlock()
		close(flight.done)
	}()

	if rdr == nil {
		rdr, err = h.acquireReaderCtx(ctx)
		if err != nil {
			outErr = err
			return nil, nil, nil, false, err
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
		rdr.close()
		outErr = err
		return nil, nil, nil, false, err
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
	return snap, tSnap, rdr, true, nil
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
