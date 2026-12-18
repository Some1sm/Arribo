package main

// Connection-scoped temp-table builders (serviceFilter, populateExcludedTable,
// writeRelinkWindows) and singleflight CSV phantom filter cache.

import (
	"strings"
	"sync"
	"time"
)

type serviceFilterOpts struct {
	since, until float64
	lineCode     any // nil = all lines
	tables       []string
	windowsReady bool
}

type serviceSQL struct{ visits, logs string }

func (r *dbReader) insertExcludedIDs(tempName string, ids []int64) error {
	r.clearExcludedGen(tempName)
	if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS " + tempName + " (id INTEGER PRIMARY KEY)"); err != nil {
		return err
	}
	if err := r.exec("DELETE FROM temp." + tempName); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	return r.withDeferredTx(func() error {
		for start := 0; start < len(ids); start += csvFilterInsertBatchSize {
			end := start + csvFilterInsertBatchSize
			if end > len(ids) {
				end = len(ids)
			}
			chunk := ids[start:end]
			var qb strings.Builder
			qb.WriteString("INSERT INTO temp.")
			qb.WriteString(tempName)
			qb.WriteString(" (id) VALUES ")
			args := make([]any, len(chunk))
			for i, id := range chunk {
				if i > 0 {
					qb.WriteByte(',')
				}
				qb.WriteString("(?)")
				args[i] = id
			}
			if err := r.exec(qb.String(), args...); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *dbReader) relinkIndex() (*anomalyIndex, error) {
	if r.relinkIdxValid {
		return r.relinkIdx, nil
	}
	var wins []relinkWindow
	err := r.each("SELECT vehicle_id, line_code, from_ts, to_ts FROM temp.relink_windows", nil, func(_ []string, vals []any) bool {
		if vals[0] == nil || vals[1] == nil || vals[2] == nil || vals[3] == nil {
			return true
		}
		wins = append(wins, relinkWindow{
			vehicleID:   sqlStr(vals[0]),
			lineCode:    sqlStr(vals[1]),
			staleFromTs: jsNumber(vals[2]),
			staleToTs:   jsNumber(vals[3]),
		})
		return true
	})
	if err != nil {
		return nil, err
	}
	idx := newRelinkWindowIndex(len(wins), func(i int) (string, string, float64, float64) {
		w := wins[i]
		return w.vehicleID, w.lineCode, w.staleFromTs, w.staleToTs
	})
	r.relinkIdx = idx
	r.relinkIdxValid = true
	return idx, nil
}

func (r *dbReader) populateExcludedTable(tempName, table, tsCol, filterSQL string, args []any, isVisits bool, idx *anomalyIndex) ([]int64, error) {
	var q string
	if isVisits {
		q = `SELECT id, vehicle_id, line_code, first_ts, last_ts, delay_mins, stop_name FROM ` + table +
			` WHERE ` + tsCol + ` >= ? AND ` + tsCol + ` <= ?` + filterSQL
	} else {
		q = `SELECT id, vehicle_id, line_code, timestamp, delay_mins, stop_name FROM ` + table +
			` WHERE ` + tsCol + ` >= ? AND ` + tsCol + ` <= ?` + filterSQL
	}
	var excludedIDs []int64
	err := r.each(q, args, func(_ []string, vals []any) bool {
		if isVisits {
			lastTsTruthy := truthy(vals[4])
			lastTs := jsNumber(vals[4])
			excluded := false
			if vals[1] != nil && vals[2] != nil && vals[3] != nil {
				excluded = idx.hasOverlapping(sqlStr(vals[1]), sqlStr(vals[2]), jsNumber(vals[3]), lastTs)
			}
			if !excluded {
				excluded = isTelemetryAnomalyValues(lastTsTruthy, lastTs, jsNumber(vals[5]), sqlStr(vals[6]), vals[2])
			}
			if excluded {
				excludedIDs = append(excludedIDs, int64(jsNumber(vals[0])))
			}
		} else {
			tsTruthy := truthy(vals[3])
			ts := jsNumber(vals[3])
			excluded := false
			if vals[1] != nil && vals[2] != nil {
				excluded = idx.hasCovering(sqlStr(vals[1]), sqlStr(vals[2]), ts)
			}
			if !excluded {
				excluded = isTelemetryAnomalyValues(tsTruthy, ts, jsNumber(vals[4]), sqlStr(vals[5]), vals[2])
			}
			if excluded {
				excludedIDs = append(excludedIDs, int64(jsNumber(vals[0])))
			}
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	if err := r.insertExcludedIDs(tempName, excludedIDs); err != nil {
		return nil, err
	}
	return excludedIDs, nil
}

func (r *dbReader) serviceFilter(o serviceFilterOpts) (serviceSQL, error) {
	code := ""
	if truthy(o.lineCode) {
		code = jsUpper(jsString(o.lineCode))
	}
	var codeWithL, codeWithoutL string
	if code != "" {
		codeWithoutL = reLeadingUpperL.ReplaceAllLiteralString(code, "")
		codeWithL = code
		if !strings.HasPrefix(codeWithL, "L") {
			codeWithL = "L" + code
		}
	}
	if o.tables == nil {
		o.tables = []string{"visits", "logs"}
	}
	if !o.windowsReady {
		sc := lineScope{since: o.since - 3*3600*1000, until: o.until}
		if code != "" {
			sc.lineWhereSQL = mataroAgencySQL + " AND (line_code = ? OR line_code = ?)"
			sc.lineParams = []any{codeWithL, codeWithoutL}
		} else {
			sc.lineWhereSQL, sc.lineParams = mataroScopeSQL, nil
		}
		p, err := r.findPhantomStretches(sc)
		if err != nil {
			return serviceSQL{}, err
		}
		if err := r.setRelinkWindows(p.windows); err != nil {
			return serviceSQL{}, err
		}
	}
	idx, err := r.relinkIndex()
	if err != nil {
		return serviceSQL{}, err
	}
	exclude := func(name, table, tsCol, scopeSQL string, isVisits bool) (string, error) {
		filter := scopeSQL
		args := []any{o.since, o.until}
		if code != "" {
			filter = mataroAgencySQL + " AND (line_code = ? OR line_code = ?)"
			args = append(args, codeWithL, codeWithoutL)
		}
		if _, err := r.populateExcludedTable(name, table, tsCol, filter, args, isVisits, idx); err != nil {
			return "", err
		}
		return " AND id NOT IN (SELECT id FROM temp." + name + ")", nil
	}
	var out serviceSQL
	for _, t := range o.tables {
		if t == "visits" {
			if out.visits, err = exclude("excluded_visits", "stop_visits", "last_ts", mataroVisitsScopeSQL, true); err != nil {
				return out, err
			}
		}
	}
	for _, t := range o.tables {
		if t == "logs" {
			if out.logs, err = exclude("excluded_logs", "delay_logs", "timestamp", mataroScopeSQL, false); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

func (r *dbReader) writeRelinkWindows(n int, rowArgs func(i int) (vehicleID, lineCode, fromTs, toTs any)) error {
	r.relinkIdx = nil
	r.relinkIdxValid = false
	if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS relink_windows (vehicle_id TEXT, line_code TEXT, from_ts INTEGER, to_ts INTEGER)"); err != nil {
		return err
	}
	if err := r.exec("CREATE INDEX IF NOT EXISTS temp.idx_relink_windows_vehicle ON relink_windows (vehicle_id, line_code)"); err != nil {
		return err
	}
	if err := r.exec("DELETE FROM temp.relink_windows"); err != nil {
		return err
	}
	if n == 0 {
		r.relinkIdx = &anomalyIndex{}
		r.relinkIdxValid = true
		return nil
	}
	wins := make([]relinkWindow, 0, n)
	if err := r.withDeferredTx(func() error {
		for i := range n {
			vehicleID, lineCode, fromTs, toTs := rowArgs(i)
			if _, err := r.run("INSERT INTO temp.relink_windows (vehicle_id, line_code, from_ts, to_ts) VALUES (?, ?, ?, ?)",
				vehicleID, lineCode, fromTs, toTs); err != nil {
				return err
			}
			if vehicleID != nil && lineCode != nil && fromTs != nil && toTs != nil {
				wins = append(wins, relinkWindow{
					vehicleID:   sqlStr(vehicleID),
					lineCode:    sqlStr(lineCode),
					staleFromTs: jsNumber(fromTs),
					staleToTs:   jsNumber(toTs),
				})
			}
		}
		return nil
	}); err != nil {
		return err
	}
	r.relinkIdx = newRelinkWindowIndex(len(wins), func(i int) (string, string, float64, float64) {
		w := wins[i]
		return w.vehicleID, w.lineCode, w.staleFromTs, w.staleToTs
	})
	r.relinkIdxValid = true
	return nil
}

func (r *dbReader) setRelinkWindows(rs []*Obj) error {
	return r.writeRelinkWindows(len(rs), func(i int) (any, any, any, any) {
		row := rs[i]
		return row.Get("vehicleId"), row.Get("lineCode"), row.Get("staleFromTs"), row.Get("staleToTs")
	})
}

const (
	csvFilterCacheTTL        = 60 * time.Second
	csvFilterCacheMaxEntries = 8
	csvFilterMaxExcludedIDs  = 250_000
	csvFilterInsertBatchSize = 500
)

type relinkWindow struct {
	vehicleID   string
	lineCode    string
	staleFromTs float64
	staleToTs   float64
}

type csvTableSnapshot struct {
	total       float64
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
	hoursBack float64
	cutoff    float64
	until     float64
	createdAt time.Time
	windows   []relinkWindow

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

func (h *HistoryDB) getOrComputeCsvPhantomSnapshot(hoursBack float64) (*csvPhantomSnapshot, *dbReader, error) {
	cacheable := isFinite(hoursBack)
	ttl := h.csvFilterTTL()
	nowTime := time.Now()

	var flight *csvSnapFlight
	if cacheable {
		h.csvSnapMu.Lock()
		if e := h.csvSnaps[hoursBack]; e != nil && nowTime.Sub(e.createdAt) < ttl {
			h.csvSnapMu.Unlock()
			return e, nil, nil
		}
		if f := h.csvSnapFlights[hoursBack]; f != nil {
			h.csvSnapMu.Unlock()
			<-f.done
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

	r, err := h.acquireReader()
	if err != nil {
		outErr = err
		return nil, nil, err
	}
	now := float64(nowMs())
	cutoff := now - hoursBack*3600*1000
	sc := lineScope{since: cutoff - 3*3600*1000, until: now, lineWhereSQL: mataroScopeSQL}
	p, err := r.findPhantomStretches(sc)
	if err != nil {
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
			h.csvSnaps[hoursBack] = snap
			if len(h.csvSnaps) > csvFilterCacheMaxEntries {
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
				if !first {
					delete(h.csvSnaps, oldestKey)
				}
			}
		}
		h.csvSnapMu.Unlock()
	}
	outSnap = snap
	return snap, r, nil
}

func (h *HistoryDB) getCsvFilterSnapshot(hoursBack float64, table string) (*csvPhantomSnapshot, *csvTableSnapshot, *dbReader, bool, error) {
	snap, rdr, err := h.getOrComputeCsvPhantomSnapshot(hoursBack)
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
		<-existingFlight.done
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
		rdr, err = h.acquireReader()
		if err != nil {
			outErr = err
			return nil, nil, nil, false, err
		}
	}

	if err := rdr.setRelinkWindowsCached(snap.windows); err != nil {
		rdr.close()
		outErr = err
		return nil, nil, nil, false, err
	}
	idx, err := rdr.relinkIndex()
	if err != nil {
		rdr.close()
		outErr = err
		return nil, nil, nil, false, err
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
        WHERE timestamp >= ? AND timestamp <= ? AND delay_mins > -15` + mataroScopeSQL + ` AND id NOT IN (SELECT id FROM temp.excluded_logs)
      `
	} else {
		tempName = "excluded_visits"
		srcTable = "stop_visits"
		tsCol = "last_ts"
		scopeSQL = mataroVisitsScopeSQL
		countSQL = `
        SELECT COUNT(*) as total
        FROM stop_visits
        WHERE last_ts >= ? AND last_ts <= ? AND ` + validDelaySQL + mataroVisitsScopeSQL + ` AND id NOT IN (SELECT id FROM temp.excluded_visits)
      `
	}

	excludedIDs, err := rdr.populateExcludedTable(tempName, srcTable, tsCol, scopeSQL, []any{snap.cutoff, snap.until}, isVisits, idx)
	if err != nil {
		rdr.close()
		outErr = err
		return nil, nil, nil, false, err
	}

	c, err := rdr.get(countSQL, snap.cutoff, snap.until)
	if err != nil {
		rdr.close()
		outErr = err
		return nil, nil, nil, false, err
	}
	total := 0.0
	if c != nil {
		total = jsNumber(or(c.Get("total"), 0.0))
	}

	tSnap := &csvTableSnapshot{total: total}
	if len(excludedIDs) <= h.csvFilterMaxIDs() {
		gen := h.nextCsvSnapGen()
		tSnap.excludedIDs = excludedIDs
		tSnap.hasIDs = true
		tSnap.gen = gen
		rdr.setExcludedGen(table, gen)
	}

	snap.mu.Lock()
	if table == "logs" {
		snap.logs = tSnap
	} else {
		snap.visits = tSnap
	}
	snap.mu.Unlock()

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
