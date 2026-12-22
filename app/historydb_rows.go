package main

// Fast reading of the two big tables (historydb_schema.go): rows arrive as
// plain numbers, and the descriptive columns come from the kinds, which are
// loaded once per read.

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"

	"arribo/internal/sqlitec"
)

// rowScope selects rows of visits or delays: a period, both ends included,
// and conditions on the descriptive columns.
type rowScope struct {
	since, until float64
	untilOpen    bool    // leave out rows exactly at until
	afterID      int64   // only rows after this id; 0 = all
	maxID        int64   // only rows up to this id; 0 = all
	where        string  // " AND ..." over the kind columns and agency_id
	args         []any   // its parameters
	minDelay     float64 // together with hasMinDelay
	hasMinDelay  bool
	anyDelay     bool // also rows whose delay is not valid
}

// cond is the scope as SQL, without where, for the time column ts.
func (s rowScope) cond(ts string) (string, []any) {
	op := "<="
	if s.untilOpen {
		op = "<"
	}
	q := ts + " >= ? AND " + ts + " " + op + " ?"
	args := []any{s.since, s.until}
	if !s.anyDelay {
		q += " AND " + validDelaySQL
	}
	if s.hasMinDelay {
		q += " AND delay_mins >= ?"
		args = append(args, s.minDelay)
	}
	if s.afterID > 0 {
		q += " AND id > ?"
		args = append(args, s.afterID)
	}
	if s.maxID > 0 {
		q += " AND id <= ?"
		args = append(args, s.maxID)
	}
	return q, args
}

// endOfTime is after every timestamp.
const endOfTime = float64(1 << 52)

type visitScan struct {
	rowScope
	withDetails bool // also read the vehicle and the clock times
}

type visitKind struct {
	id                                                                 int
	operator                                                           int64
	agencyID                                                           string
	lineCode, stopName, direction, source, measuredMethod, timesSource sql.NullString
	lineAny                                                            any // lineCode boxed once
	depot                                                              bool
	isRealtime, tripAgrees                                             numScan
}

type visitRow struct {
	id, vehicle     int64
	kind            *visitKind
	firstTs, lastTs float64
	delay, samples  float64
	measured        numScan
	// Only read withDetails.
	vehicleID         string
	scheduled, actual clockValue
}

type delayKind struct {
	id                                                                  int
	operator                                                            int64
	lineCode, lineID, agency, stopID, stopName, direction, timesSource  sql.NullString
	lineUpper                                                           string
	lineAny, lineIDAny, agencyAny, stopIDAny, stopNameAny, directionAny any
	depot                                                               bool
	isRealtime                                                          numScan
}

type delayRow struct {
	id, vehicle int64
	vehicleID   string
	kind        *delayKind
	ts, delay   float64
	// Only read when asked for: packed clock times.
	scheduled, actual clockValue
}

// clockValue is a stored clock time (packClockSQL). text is only used for
// values that are not one.
type clockValue struct {
	kind byte // 0 NULL, 1 packed, 2 text
	n    int64
	text string
}

func readClock(w *sqlitec.Row, i int) clockValue {
	switch {
	case w.Null(i):
		return clockValue{}
	case w.IsText(i):
		return clockValue{kind: 2, text: w.Text(i)}
	}
	return clockValue{kind: 1, n: w.Int(i)}
}

func (c clockValue) empty() bool { return c.kind == 0 || (c.kind == 2 && c.text == "") }

func (c clockValue) str() sql.NullString {
	switch c.kind {
	case 0:
		return sql.NullString{}
	case 2:
		return sql.NullString{String: c.text, Valid: true}
	}
	var b [8]byte
	two := func(i int, v int64) { b[i], b[i+1] = byte('0'+v/10), byte('0'+v%10) }
	if c.n < 0 {
		m := -1 - c.n
		two(0, m/60)
		b[2] = ':'
		two(3, m%60)
		return sql.NullString{String: string(b[:5]), Valid: true}
	}
	two(0, c.n/3600)
	b[2] = ':'
	two(3, c.n/60%60)
	b[5] = ':'
	two(6, c.n%60)
	return sql.NullString{String: string(b[:]), Valid: true}
}

// scan runs a query on the reader's connection and calls fn for every row,
// without building a value per column. fn must not query r and must not keep
// the row.
func (r *dbReader) scan(q string, args []any, fn func(*sqlitec.Row) bool) error {
	r.h.fireQueryHooks(q)
	bound, err := bindArgs(args)
	if err != nil {
		return err
	}
	named := make([]driver.NamedValue, len(bound))
	for i, a := range bound {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: a}
	}
	ctx, cancel := r.stmtContext()
	defer cancel()
	return normalizeCtxErr(ctx, withDriverConn(r.conn, func(c *sqlitec.Conn) error { return c.Each(ctx, q, named, fn) }))
}

func withDriverConn(conn *sql.Conn, fn func(*sqlitec.Conn) error) error {
	return conn.Raw(func(dc any) error {
		c, ok := dc.(*sqlitec.Conn)
		if !ok {
			return errors.New("unexpected SQLite driver")
		}
		return fn(c)
	})
}

func (r *dbReader) execInts(q string, values []int64) error {
	r.h.fireQueryHooks(q)
	ctx, cancel := r.stmtContext()
	defer cancel()
	return normalizeCtxErr(ctx, withDriverConn(r.conn, func(c *sqlitec.Conn) error { return c.ExecInts(ctx, q, values) }))
}

func rowNullStr(w *sqlitec.Row, i int) sql.NullString {
	if w.Null(i) {
		return sql.NullString{}
	}
	return sql.NullString{String: strings.Clone(w.Text(i)), Valid: true}
}

func rowNum(w *sqlitec.Row, i int) numScan {
	return numScan{f: w.Float(i), valid: !w.Null(i)}
}

// kindTable holds the kinds of a scope, indexed by id; the others are nil.
type kindTable[K any] struct {
	byID       []*K
	n          int
	operators  []int64
	byOperator map[int64]int // how many kinds each operator has
	maxID      int64
}

func (t *kindTable[K]) add(id, operator int64, k *K) {
	for int64(len(t.byID)) <= id {
		t.byID = append(t.byID, nil)
	}
	t.byID[id] = k
	t.n++
	t.maxID = max(t.maxID, id)
	if t.byOperator == nil {
		t.byOperator = map[int64]int{}
	}
	if t.byOperator[operator]++; t.byOperator[operator] == 1 {
		t.operators = append(t.operators, operator)
	}
}

// kindsOf returns the kinds of a table that match where. Kinds are only ever
// added, so the last full list read is kept and used while it is complete.
func kindsOf[K any](r *dbReader, table string, kept *atomic.Pointer[kindTable[K]], load func(*kindTable[K]) error, operator func(*K) int64, where string, args []any) (*kindTable[K], error) {
	seen := struct{ n, maxID int64 }{}
	if err := r.scan("SELECT COUNT(*), COALESCE(MAX(id), 0) FROM "+table, nil, func(w *sqlitec.Row) bool {
		seen.n, seen.maxID = w.Int(0), w.Int(1)
		return true
	}); err != nil {
		return nil, err
	}
	all := kept.Load()
	if all == nil || int64(all.n) != seen.n || all.maxID != seen.maxID {
		all = &kindTable[K]{}
		if err := load(all); err != nil {
			return nil, err
		}
		kept.Store(all)
	}
	if where == "" {
		return all, nil
	}
	t := &kindTable[K]{byID: make([]*K, 0, len(all.byID))}
	err := r.scan("SELECT id FROM (SELECT k.*, o.agency_id FROM "+table+" k JOIN operators o ON o.id = k.operator) WHERE 1 = 1"+where, args, func(w *sqlitec.Row) bool {
		if k := all.get(w.Int(0)); k != nil {
			t.add(w.Int(0), operator(k), k)
		}
		return true
	})
	return t, err
}

func (t *kindTable[K]) get(id int64) *K {
	if id < 0 || id >= int64(len(t.byID)) {
		return nil
	}
	return t.byID[id]
}

// ids lists the kinds as SQL.
func (t *kindTable[K]) ids() string {
	var b strings.Builder
	for id, k := range t.byID {
		if k != nil {
			if b.Len() > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.Itoa(id))
		}
	}
	return b.String()
}

func (r *dbReader) visitKinds(where string, args []any) (*kindTable[visitKind], error) {
	return kindsOf(r, "visit_kinds", &r.h.visitKindsKept, func(t *kindTable[visitKind]) error {
		return r.scan(`
        SELECT k.id, operator, line_code, stop_name, direction, source, measured_method, is_realtime, trip_agrees, times_source, o.agency_id
        FROM visit_kinds k JOIN operators o ON o.id = k.operator`, nil, func(w *sqlitec.Row) bool {
			k := &visitKind{
				id: int(w.Int(0)), operator: w.Int(1), lineCode: rowNullStr(w, 2), stopName: rowNullStr(w, 3), direction: rowNullStr(w, 4),
				source: rowNullStr(w, 5), measuredMethod: rowNullStr(w, 6), isRealtime: rowNum(w, 7), tripAgrees: rowNum(w, 8), timesSource: rowNullStr(w, 9),
				agencyID: strings.Clone(w.Text(10)),
			}
			k.lineAny = nullStrToAny(k.lineCode)
			k.depot = depotName(k.stopName.String)
			t.add(w.Int(0), k.operator, k)
			return true
		})
	}, func(k *visitKind) int64 { return k.operator }, where, args)
}

func (r *dbReader) delayKinds(where string, args []any) (*kindTable[delayKind], error) {
	return kindsOf(r, "delay_kinds", &r.h.delayKindsKept, func(t *kindTable[delayKind]) error {
		return r.scan(`
        SELECT id, operator, line_code, line_id, agency, stop_id, stop_name, direction, is_realtime, times_source
        FROM delay_kinds`, nil, func(w *sqlitec.Row) bool {
			k := &delayKind{
				id: int(w.Int(0)), operator: w.Int(1), lineCode: rowNullStr(w, 2), lineID: rowNullStr(w, 3), agency: rowNullStr(w, 4),
				stopID: rowNullStr(w, 5), stopName: rowNullStr(w, 6), direction: rowNullStr(w, 7), isRealtime: rowNum(w, 8), timesSource: rowNullStr(w, 9),
			}
			k.lineUpper = upperStringFast(k.lineCode.String)
			k.lineAny, k.lineIDAny, k.agencyAny = nullStrToAny(k.lineCode), nullStrToAny(k.lineID), nullStrToAny(k.agency)
			k.stopIDAny, k.stopNameAny, k.directionAny = nullStrToAny(k.stopID), nullStrToAny(k.stopName), nullStrToAny(k.direction)
			k.depot = depotName(k.stopName.String)
			t.add(w.Int(0), k.operator, k)
			return true
		})
	}, func(k *delayKind) int64 { return k.operator }, where, args)
}

// Share of an operator's kinds up to which its rows are looked up by kind
// instead of reading the whole period.
const kindLookupShare = 40

// eachVisit calls fn for every valid visit in scope, each operator's in the
// order they ended (by id with afterID, which is for reading the newest few). fn must not query r or keep v.
func (r *dbReader) eachVisit(sc visitScan, fn func(v *visitRow) error) error {
	return r.withDeferredTx(func() error {
		kinds, err := r.visitKinds(sc.where, sc.args)
		if err != nil || kinds.n == 0 {
			return err
		}
		all := 0
		if kept := r.h.visitKindsKept.Load(); kept != nil {
			for _, o := range kinds.operators {
				all += kept.byOperator[o]
			}
		}
		cond, args := sc.cond("last_ts")
		cols := "SELECT id, vehicle, kind, last_ts, dwell_ms, delay_mins, sample_count, measured_delay_mins"
		if sc.withDetails {
			cols += ", (SELECT vehicle_id FROM vehicles w WHERE w.id = vehicle), scheduled, actual"
		}
		cols += " FROM visits "
		var queries []string
		if sc.afterID > 0 {
			queries = []string{cols + "INDEXED BY idx_visits_id WHERE " + cond}
		} else if kinds.n*kindLookupShare <= all {
			queries = []string{cols + "INDEXED BY idx_visits_kind_time WHERE kind IN (" + kinds.ids() + ") AND " + cond}
		} else {
			for _, o := range kinds.operators {
				queries = append(queries, cols+"WHERE operator = "+strconv.FormatInt(o, 10)+" AND "+cond+" ORDER BY last_ts, id")
			}
		}
		var (
			v     visitRow
			fnErr error
		)
		for _, q := range queries {
			err := r.scan(q, args, func(w *sqlitec.Row) bool {
				v.kind = kinds.get(w.Int(2))
				if v.kind == nil {
					return true
				}
				v.id, v.vehicle = w.Int(0), w.Int(1)
				v.lastTs = w.Float(3)
				v.firstTs = v.lastTs - w.Float(4)
				v.delay, v.samples = w.Float(5), w.Float(6)
				v.measured = rowNum(w, 7)
				if sc.withDetails {
					v.vehicleID, v.scheduled, v.actual = w.Text(8), readClock(w, 9), readClock(w, 10)
				}
				fnErr = fn(&v)
				return fnErr == nil
			})
			if fnErr != nil {
				return fnErr
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

var errStopScan = errors.New("stop")

// hasVisits reports whether scope has any valid visit.
func (r *dbReader) hasVisits(sc rowScope) (bool, error) {
	err := r.eachVisit(visitScan{rowScope: sc}, func(*visitRow) error { return errStopScan })
	if errors.Is(err, errStopScan) {
		return true, nil
	}
	return false, err
}

func joinInts(v []int64) string {
	var b strings.Builder
	for i, n := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatInt(n, 10))
	}
	return b.String()
}

type vehicleName struct {
	id   int64
	name string
}

// delayVehicles lists the vehicles that have delay samples, by name.
func (r *dbReader) delayVehicles() ([]vehicleName, error) {
	var out []vehicleName
	err := r.scan(`
        WITH RECURSIVE seen(v) AS (
          SELECT MIN(vehicle) FROM delays
          UNION ALL
          SELECT (SELECT MIN(vehicle) FROM delays WHERE vehicle > v) FROM seen WHERE v IS NOT NULL
        )
        SELECT w.id, w.vehicle_id FROM seen JOIN vehicles w ON w.id = seen.v ORDER BY w.vehicle_id`, nil, func(w *sqlitec.Row) bool {
		out = append(out, vehicleName{w.Int(0), strings.Clone(w.Text(1))})
		return true
	})
	return out, err
}

// visitCount is how many visits a vehicle made on a line.
type visitCount struct {
	vehicleID, lineCode string
	n                   float64
}

// countVisits counts the visits in scope per vehicle and line, ordered by
// both.
func (r *dbReader) countVisits(sc rowScope) ([]visitCount, error) {
	type key struct {
		vehicle int64
		line    string
	}
	counts := map[key]*visitCount{}
	names := map[int64]string{}
	if err := r.withDeferredTx(func() error {
		kinds, err := r.visitKinds(sc.where, sc.args)
		if err != nil || kinds.n == 0 {
			return err
		}
		cond, args := sc.cond("last_ts")
		for _, o := range kinds.operators {
			var (
				last  key
				count *visitCount
			)
			if err := r.scan("SELECT vehicle, kind FROM visits WHERE operator = "+strconv.FormatInt(o, 10)+" AND "+cond, args, func(w *sqlitec.Row) bool {
				k := kinds.get(w.Int(1))
				if k == nil {
					return true
				}
				if at := (key{w.Int(0), k.lineCode.String}); count == nil || at != last {
					if count = counts[at]; count == nil {
						count = &visitCount{lineCode: at.line}
						counts[at] = count
						names[at.vehicle] = ""
					}
					last = at
				}
				count.n++
				return true
			}); err != nil {
				return err
			}
		}
		return r.vehicleNames(names)
	}); err != nil {
		return nil, err
	}
	out := make([]visitCount, 0, len(counts))
	for k, c := range counts {
		c.vehicleID = names[k.vehicle]
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].vehicleID != out[j].vehicleID {
			return out[i].vehicleID < out[j].vehicleID
		}
		return out[i].lineCode < out[j].lineCode
	})
	return out, nil
}

// vehicleNames fills in the names of the vehicles that are keys of names.
func (r *dbReader) vehicleNames(names map[int64]string) error {
	return r.scan("SELECT id, vehicle_id FROM vehicles", nil, func(w *sqlitec.Row) bool {
		if _, ok := names[w.Int(0)]; ok {
			names[w.Int(0)] = strings.Clone(w.Text(1))
		}
		return true
	})
}

// delaysInWindowsSQL is a condition on delay_logs: samples after lo and up to
// hi of one of the windows. delays is kept vehicle by vehicle through time, so
// it looks up each vehicle's stretch instead of reading the table.
func delaysInWindowsSQL(windows []tsWindow) (string, []any) {
	args := make([]any, 0, 2*len(windows))
	for _, w := range windows {
		args = append(args, w.lo, w.hi)
	}
	return ` AND id IN (
          WITH RECURSIVE veh(v) AS (
            SELECT min(vehicle) FROM delays
            UNION ALL
            SELECT (SELECT min(vehicle) FROM delays WHERE vehicle > v) FROM veh WHERE v IS NOT NULL
          ), win(lo, hi) AS (VALUES ` + strings.TrimSuffix(strings.Repeat("(?, ?),", len(windows)), ",") + `)
          SELECT d.id FROM veh CROSS JOIN win CROSS JOIN delays d
          WHERE d.vehicle = veh.v AND d.timestamp > win.lo AND d.timestamp <= win.hi)`, args
}

type delayScan struct {
	rowScope
	withTimes    bool // also read the scheduled and actual times
	namedVehicle bool // leave out samples without a vehicle
}

// eachDelay calls fn for every valid delay sample in scope, vehicle by
// vehicle (in the order of their names) through time. fn must not query r or
// keep d.
func (r *dbReader) eachDelay(sc delayScan, fn func(d *delayRow) error) error {
	return r.withDeferredTx(func() error {
		kinds, err := r.delayKinds(sc.where, sc.args)
		if err != nil || kinds.n == 0 {
			return err
		}
		vehicles, err := r.delayVehicles()
		if err != nil {
			return err
		}
		q := "SELECT id, timestamp, kind, delay_mins"
		if sc.withTimes {
			q += ", scheduled, actual"
		}
		cond, scopeArgs := sc.cond("timestamp")
		q += " FROM delays WHERE vehicle = ? AND " + cond
		args := append([]any{nil}, scopeArgs...)
		q += " ORDER BY timestamp, id"
		var (
			d     delayRow
			fnErr error
		)
		for _, veh := range vehicles {
			if sc.namedVehicle && veh.name == "" {
				continue
			}
			args[0] = veh.id
			d.vehicle, d.vehicleID = veh.id, veh.name
			err := r.scan(q, args, func(w *sqlitec.Row) bool {
				d.kind = kinds.get(w.Int(2))
				if d.kind == nil {
					return true
				}
				d.id, d.ts, d.delay = w.Int(0), w.Float(1), w.Float(3)
				if sc.withTimes {
					d.scheduled, d.actual = readClock(w, 4), readClock(w, 5)
				}
				fnErr = fn(&d)
				return fnErr == nil
			})
			if fnErr != nil {
				return fnErr
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// rowExcluder decides which rows the statistics leave out: those inside a
// phantom stretch of their vehicle, and telemetry anomalies.
type rowExcluder struct {
	idx     *anomalyIndex
	windows map[int64]string // vehicles that have stretches
	lastVeh int64
	lastWin string
	hasWin  bool
}

func (r *dbReader) newRowExcluder(idx *anomalyIndex) (*rowExcluder, error) {
	x := &rowExcluder{idx: idx, windows: map[int64]string{}, lastVeh: -1}
	names := map[string]bool{}
	if idx != nil {
		for k := range idx.byKey {
			names[k.vehicleID] = true
		}
	}
	for name := range names {
		ids, err := r.queryInt64s("SELECT id FROM vehicles WHERE vehicle_id = ?", name)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			x.windows[id] = name
		}
	}
	return x, nil
}

func (x *rowExcluder) window(vehicle int64) (string, bool) {
	if vehicle != x.lastVeh {
		x.lastVeh = vehicle
		x.lastWin, x.hasWin = x.windows[vehicle]
	}
	return x.lastWin, x.hasWin
}

func (x *rowExcluder) visit(v *visitRow) bool {
	if name, ok := x.window(v.vehicle); ok && x.idx.hasOverlapping(name, v.kind.lineCode.String, v.firstTs, v.lastTs) {
		return true
	}
	return telemetryAnomaly(v.lastTs, v.delay, v.kind.depot, v.kind.lineAny)
}

// phantomDelay reports whether a sample lies in a phantom stretch.
func (x *rowExcluder) phantomDelay(d *delayRow) bool {
	name, ok := x.window(d.vehicle)
	return ok && x.idx.hasCovering(name, d.kind.lineCode.String, d.ts)
}

func (x *rowExcluder) delay(d *delayRow) bool {
	return x.phantomDelay(d) || telemetryAnomaly(d.ts, d.delay, d.kind.depot, d.kind.lineAny)
}

// telemetryAnomaly is isTelemetryAnomalyValues with the depot test done.
func telemetryAnomaly(ts, delay float64, depot bool, lineCode any) bool {
	if !truthyNum(ts) {
		return false
	}
	return depot || isOutsideRevenueService(lineCode, ts) ||
		(isFinite(delay) && delay >= 10 && isServiceStartup(lineCode, ts, float64(startupWindowMin)))
}
