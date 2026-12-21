package main

// Port of src/historyDb.js: the phantom-stretch finders (trip relinks,
// deadhead returns, delay jumps, backward legs), their descriptions, and
// _serviceFilter / _setRelinkWindows.

import (
	"database/sql"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

type lineScope struct {
	since, until float64
	lineWhereSQL string
	lineParams   []any
}

func (s lineScope) args(extra ...any) []any {
	out := []any{s.since, s.until}
	out = append(out, s.lineParams...)
	return append(out, extra...)
}

// hhmm is timeEngine.formatTimeToTimezone(v, 'Europe/Madrid').
func hhmm(v any) string {
	if !truthy(v) {
		return "--:--"
	}
	d := newDate(v)
	return formatTimeToTimezone(d.ms(), d.Valid())
}

const (
	phantomSampleCap      = 3000
	phantomBatchMaxRanges = 32
	phantomBatchRangeCap  = 15000
)

const samplesByVehicleSQL = `
      SELECT vehicle_id AS vehicleId, line_code AS lineCode, direction, delay_mins AS delayMins, timestamp, stop_name AS stopName
      FROM delay_logs
      WHERE vehicle_id = ? AND timestamp >= ? AND timestamp <= ? AND ` + validDelaySQL + `
      ORDER BY timestamp ASC
      LIMIT 3000
    `

const samplesByVehicleWithSchedSQL = `
      SELECT vehicle_id AS vehicleId, line_code AS lineCode, direction, delay_mins AS delayMins, timestamp,
        stop_name AS stopName, scheduled_time AS scheduledTime
      FROM delay_logs
      WHERE vehicle_id = ? AND timestamp >= ? AND timestamp <= ? AND ` + validDelaySQL + `
      ORDER BY timestamp ASC
      LIMIT 3000
    `

type vehicleTimeWindow struct {
	vehicleID string
	fromTs    float64
	toTs      float64
}

type vehicleSample struct {
	vehicleID     string
	lineCode      string
	direction     string
	delayMins     float64
	timestamp     float64
	stopName      string
	scheduledTime string
	hasSchedTime  bool
}

type mergedVehicleRange struct {
	vehicleID string
	fromTs    float64
	toTs      float64
	count     int
	rows      []vehicleSample
	truncated bool
}

type vehicleSampleCache struct {
	byVehicle    map[string][]mergedVehicleRange
	hasSchedTime bool
}

func (rdr *dbReader) loadVehicleSampleCache(windows []vehicleTimeWindow, needSchedTime bool) (*vehicleSampleCache, error) {
	cache := &vehicleSampleCache{
		byVehicle:    map[string][]mergedVehicleRange{},
		hasSchedTime: needSchedTime,
	}
	if len(windows) == 0 {
		return cache, nil
	}
	byVeh := map[string][]vehicleTimeWindow{}
	for _, w := range windows {
		byVeh[w.vehicleID] = append(byVeh[w.vehicleID], w)
	}
	vehs := make([]string, 0, len(byVeh))
	for v := range byVeh {
		vehs = append(vehs, v)
	}
	sort.Strings(vehs)

	var allRanges []mergedVehicleRange
	for _, v := range vehs {
		ws := byVeh[v]
		sort.Slice(ws, func(i, j int) bool {
			if ws[i].fromTs != ws[j].fromTs {
				return ws[i].fromTs < ws[j].fromTs
			}
			return ws[i].toTs < ws[j].toTs
		})
		cur := mergedVehicleRange{vehicleID: v, fromTs: ws[0].fromTs, toTs: ws[0].toTs, count: 1}
		for _, w := range ws[1:] {
			if w.fromTs <= cur.toTs {
				if w.toTs > cur.toTs {
					cur.toTs = w.toTs
				}
				cur.count++
			} else {
				allRanges = append(allRanges, cur)
				cur = mergedVehicleRange{vehicleID: v, fromTs: w.fromTs, toTs: w.toTs, count: 1}
			}
		}
		allRanges = append(allRanges, cur)
	}

	colsSQL := "vehicle_id AS vehicleId, line_code AS lineCode, direction, delay_mins AS delayMins, timestamp, stop_name AS stopName"
	if needSchedTime {
		colsSQL += ", scheduled_time AS scheduledTime"
	}

	for start := 0; start < len(allRanges); start += phantomBatchMaxRanges {
		end := start + phantomBatchMaxRanges
		if end > len(allRanges) {
			end = len(allRanges)
		}
		chunk := allRanges[start:end]
		limits := make([]int, len(chunk))
		var b strings.Builder
		args := make([]any, 0, len(chunk)*5)
		for i, r := range chunk {
			lim := phantomSampleCap
			if r.count > 1 {
				lim = r.count * phantomSampleCap
				if lim > phantomBatchRangeCap {
					lim = phantomBatchRangeCap
				}
			}
			limits[i] = lim
			if i > 0 {
				b.WriteString("\nUNION ALL\n")
			}
			b.WriteString("SELECT * FROM (SELECT ? AS _rangeIdx, " + colsSQL + " FROM delay_logs WHERE vehicle_id = ? AND timestamp >= ? AND timestamp <= ? AND " + validDelaySQL + " ORDER BY timestamp ASC LIMIT ?)")
			args = append(args, float64(i), r.vehicleID, r.fromTs, r.toTs, float64(lim))
		}
		if err := scanVehicleSampleChunk(rdr, b.String(), args, chunk, needSchedTime); err != nil {
			return nil, err
		}
		for i := range chunk {
			if chunk[i].count > 1 && len(chunk[i].rows) >= limits[i] {
				chunk[i].truncated = true
			}
			cache.byVehicle[chunk[i].vehicleID] = append(cache.byVehicle[chunk[i].vehicleID], chunk[i])
		}
	}
	return cache, nil
}

func (c *vehicleSampleCache) slice(rdr *dbReader, vehicleID string, fromTs, toTs float64, needSchedTime bool) ([]*Obj, error) {
	if c != nil && (!needSchedTime || c.hasSchedTime) {
		for i := range c.byVehicle[vehicleID] {
			r := &c.byVehicle[vehicleID][i]
			if fromTs >= r.fromTs && toTs <= r.toTs {
				if r.truncated {
					break
				}
				start := sort.Search(len(r.rows), func(j int) bool {
					return r.rows[j].timestamp >= fromTs
				})
				end := start
				for end < len(r.rows) && r.rows[end].timestamp <= toTs && end-start < phantomSampleCap {
					end++
				}
				out := make([]*Obj, end-start)
				for k, s := range r.rows[start:end] {
					if s.hasSchedTime {
						out[k] = O(
							"vehicleId", s.vehicleID,
							"lineCode", s.lineCode,
							"direction", s.direction,
							"delayMins", s.delayMins,
							"timestamp", s.timestamp,
							"stopName", s.stopName,
							"scheduledTime", s.scheduledTime,
						)
					} else {
						out[k] = O(
							"vehicleId", s.vehicleID,
							"lineCode", s.lineCode,
							"direction", s.direction,
							"delayMins", s.delayMins,
							"timestamp", s.timestamp,
							"stopName", s.stopName,
						)
					}
				}
				return out, nil
			}
		}
	}
	q := samplesByVehicleSQL
	if needSchedTime {
		q = samplesByVehicleWithSchedSQL
	}
	return rdr.all(q, vehicleID, fromTs, toTs)
}

func delayLogsLagSubquerySQL(lineWhereSQL string) string {
	return `
        SELECT vehicle_id AS vehicleId, UPPER(line_code) AS lineCode, direction, timestamp, delay_mins AS delayMins,
          LAG(delay_mins) OVER w AS prevDelay,
          LAG(timestamp) OVER w AS prevTs,
          LAG(UPPER(line_code)) OVER w AS prevLine,
          LAG(direction) OVER w AS prevDirection
        FROM delay_logs
        WHERE vehicle_id <> '' AND timestamp >= ? AND timestamp <= ?` + lineWhereSQL + ` AND ` + validDelaySQL + `
        WINDOW w AS (PARTITION BY vehicle_id ORDER BY timestamp)`
}

func (r *dbReader) findTripRelinksDBWithCache(sc lineScope, candidates []*Obj, cache *vehicleSampleCache) ([]*Obj, error) {
	drops := candidates
	if drops == nil {
		var err error
		drops, err = r.all(`
      SELECT vehicleId, timestamp FROM (`+delayLogsLagSubquerySQL(sc.lineWhereSQL)+`
      )
      WHERE prevDelay - delayMins >= ? AND timestamp - prevTs <= ?
        AND lineCode = prevLine AND direction <> '' AND direction = prevDirection
      ORDER BY vehicleId, timestamp
    `, sc.args(relinkDropMins, relinkWindowMs)...)
		if err != nil {
			return nil, err
		}
	}
	relinks := []*Obj{}
	if len(drops) == 0 {
		return relinks, nil
	}
	if cache == nil {
		ws := make([]vehicleTimeWindow, 0, len(drops))
		for _, d := range drops {
			ts := jsNumber(d.Get("timestamp"))
			ws = append(ws, vehicleTimeWindow{vehicleID: jsString(d.Get("vehicleId")), fromTs: ts - 3*3600*1000, toTs: ts})
		}
		var err error
		cache, err = r.loadVehicleSampleCache(ws, false)
		if err != nil {
			return nil, err
		}
	}
	stopIndex := scheduleStopIndex()
	for _, d := range drops {
		ts := jsNumber(d.Get("timestamp"))
		rows, err := cache.slice(r, jsString(d.Get("vehicleId")), ts-3*3600*1000, ts, false)
		if err != nil {
			return nil, err
		}
		for _, r := range findTripRelinks(rows, stopIndex) {
			if strictEq(r.Get("relinkTs"), d.Get("timestamp")) {
				relinks = append(relinks, r)
				break
			}
		}
	}
	return relinks, nil
}

type deadheadPair struct {
	vehicleID string
	outTs     float64
	fromTs    float64
	toTs      float64
}

func qualifyingDeadheadPairs(changes []*Obj) []deadheadPair {
	var pairs []deadheadPair
	for i := 1; i < len(changes); i++ {
		out, back := changes[i-1], changes[i]
		if !strictEq(out.Get("vehicleId"), back.Get("vehicleId")) || !strictEq(out.Get("lineCode"), back.Get("lineCode")) {
			continue
		}
		tm := scheduleTripMinutes(jsString(out.Get("lineCode")), jsString(out.Get("direction")))
		if !truthy(tm) || jsNumber(back.Get("timestamp"))-jsNumber(out.Get("timestamp")) >= dhSpeedFactor*jsNumber(tm)*60000 {
			continue
		}
		outTs := jsNumber(out.Get("timestamp"))
		pairs = append(pairs, deadheadPair{
			vehicleID: jsString(out.Get("vehicleId")),
			outTs:     outTs,
			fromTs:    outTs - 3*3600*1000,
			toTs:      jsNumber(back.Get("timestamp")) + 45*60*1000,
		})
	}
	return pairs
}

func (r *dbReader) findDeadheadReturnsDBWithCache(sc lineScope, candidates []*Obj, cache *vehicleSampleCache) ([]*Obj, error) {
	changes := candidates
	if changes == nil {
		var err error
		changes, err = r.all(`
      SELECT vehicleId, lineCode, direction, timestamp FROM (
        SELECT vehicle_id AS vehicleId, UPPER(line_code) AS lineCode, direction, timestamp,
          LAG(direction) OVER w AS prevDirection,
          LAG(UPPER(line_code)) OVER w AS prevLine
        FROM delay_logs
        WHERE vehicle_id <> '' AND timestamp >= ? AND timestamp <= ?`+sc.lineWhereSQL+` AND `+validDelaySQL+`
        WINDOW w AS (PARTITION BY vehicle_id ORDER BY timestamp)
      )
      WHERE direction <> '' AND prevDirection <> '' AND direction <> prevDirection AND lineCode = prevLine
      ORDER BY vehicleId, timestamp
    `, sc.args()...)
		if err != nil {
			return nil, err
		}
	}
	if len(changes) < 2 {
		return []*Obj{}, nil
	}
	pairs := qualifyingDeadheadPairs(changes)
	if len(pairs) == 0 {
		return []*Obj{}, nil
	}
	if cache == nil {
		ws := make([]vehicleTimeWindow, 0, len(pairs))
		for _, p := range pairs {
			ws = append(ws, vehicleTimeWindow{vehicleID: p.vehicleID, fromTs: p.fromTs, toTs: p.toTs})
		}
		var err error
		cache, err = r.loadVehicleSampleCache(ws, true)
		if err != nil {
			return nil, err
		}
	}
	stopIndex := scheduleStopIndex()
	found := newJSMap()
	for _, p := range pairs {
		rows, err := cache.slice(r, p.vehicleID, p.fromTs, p.toTs, true)
		if err != nil {
			return nil, err
		}
		for _, d := range findDeadheadReturns(rows, stopIndex, scheduleTripMinutes) {
			if jsNumber(d.Get("phantomFromTs")) <= p.outTs && jsNumber(d.Get("phantomToTs")) >= p.outTs {
				found.Set(jsString(d.Get("vehicleId"))+"|"+jsString(d.Get("resumeTs")), d)
			}
		}
	}
	res := []*Obj{}
	for _, k := range found.Keys() {
		v, _ := found.Get(k)
		res = append(res, v.(*Obj))
	}
	return res, nil
}

func (h *HistoryDB) describeBackwardLeg(b *Obj) *Obj {
	return O(
		"vehicleId", b.Get("vehicleId"),
		"lineCode", b.Get("lineCode"),
		"lastServedStop", b.Get("lastServedStop"),
		"lastServedTime", hhmm(b.Get("lastServedTs")),
		"lastServedDelay", b.Get("lastServedDelay"),
		"lowestStop", b.Get("lowestStop"),
		"stepsBack", b.Get("stepsBack"),
		"fromTime", hhmm(b.Get("staleFromTs")),
		"toTime", hhmm(b.Get("staleToTs")),
		"visitCount", b.Get("visitCount"),
		"staleStops", b.Get("staleStops"),
	)
}

func (h *HistoryDB) describeDeadhead(d *Obj) (*Obj, error) {
	skipped, err := h.skippedTrip(d)
	if err != nil {
		return nil, err
	}
	var skippedFrom any = ""
	if names := directionStopNames(d.Get("lineCode"), d.Get("oppositeDirection")); len(names) > 0 {
		skippedFrom = or(names[0], "")
	}
	phantoms := []any{}
	for _, x := range listOf(d.Get("phantoms")) {
		p := asObj(x)
		phantoms = append(phantoms, O("stopName", p.Get("stopName"), "delayMins", p.Get("delayMins"), "time", hhmm(p.Get("firstTs"))))
	}
	var departure, gap any = "", nil
	if skipped != nil {
		departure = skipped.Get("departure")
		gap = skipped.Get("gap")
	}
	return O(
		"vehicleId", d.Get("vehicleId"),
		"lineCode", d.Get("lineCode"),
		"lastServedStop", d.Get("lastServedStop"),
		"lastServedTime", hhmm(d.Get("lastServedTs")),
		"lastServedDelay", d.Get("lastServedDelay"),
		"resumeStop", d.Get("resumeStop"),
		"resumeTime", hhmm(d.Get("resumeTs")),
		"returnMinutes", d.Get("returnMinutes"),
		"oppositeTripMinutes", d.Get("oppositeTripMinutes"),
		"towards", directionTerminus(d.Get("lineCode"), d.Get("direction")),
		"skippedFrom", skippedFrom,
		"skippedTo", directionTerminus(d.Get("lineCode"), d.Get("oppositeDirection")),
		"skippedDeparture", departure,
		"phantoms", phantoms,
		"unservedGap", gap,
	), nil
}

func daySecJS(sec float64) float64 { return math.Mod(math.Mod(sec, 86400)+86400, 86400) }

func (h *HistoryDB) skippedTrip(d *Obj) (*Obj, error) {
	closed, _ := d.Get("closedTrip").(*Obj)
	if closed == nil || !truthy(closed.Get("scheduledTime")) {
		return nil, nil
	}
	target := timeStringToSeconds(jsString(closed.Get("scheduledTime")))
	if !isFinite(target) {
		return nil, nil
	}
	cts := jsNumber(closed.Get("timestamp"))
	dt := resolveDayType(int64(cts))
	ds := getDirectionSchedule(lineIDFromCode(d.Get("lineCode")), dirArg(closed.Get("direction")), dt.DayType, "")
	if ds == nil || len(ds.Stops) < 2 || ds.Trips == nil {
		return nil, nil
	}
	wanted := normalizeStopName(strOr(closed.Get("stopName"), ""))
	var at []int
	for i, s := range ds.Stops {
		if normalizeStopName(strOr(s.Raw.Get("name"), "")) == wanted {
			at = append(at, i)
		}
	}
	tripIdx := -1
	for ti, t := range ds.Trips {
		hit := false
		for _, i := range at {
			if i < len(t.S) && isFinite(t.S[i]) && daySecJS(t.S[i]) == target {
				hit = true
				break
			}
		}
		if hit {
			tripIdx = ti
			break
		}
	}
	if tripIdx < 0 {
		return nil, nil
	}
	const probe = 1
	secs := ds.Trips[tripIdx].S
	if len(secs) <= probe || !isFinite(secs[0]) || !isFinite(secs[probe]) {
		return nil, nil
	}
	departure := jsSlice(secondsToTimeString(daySecJS(secs[0])), 0, 5)
	c := dt.C
	dueOn := func(off int) float64 {
		sec := secs[probe]
		s := daySecJS(sec)
		return float64(localTimeToUtcDate(c.Year, c.MonthIndex, c.Day+off+int(math.Floor(sec/86400)),
			int(math.Floor(s/3600)), int(math.Floor(math.Mod(s, 3600)/60)), int(math.Mod(s, 60))))
	}
	due := dueOn(-1)
	if b := dueOn(0); math.Abs(b-cts) < math.Abs(due-cts) {
		due = b
	}
	probeName := normalizeStopName(strOr(ds.Stops[probe].Raw.Get("name"), ""))
	rows, err := h.all(`
      SELECT vehicle_id AS vehicleId, stop_name AS stopName, timestamp
      FROM delay_logs
      WHERE line_code = ? AND direction = ? AND vehicle_id <> '' AND timestamp >= ? AND timestamp <= ? AND `+validDelaySQL+`
      ORDER BY timestamp ASC
    `, jsUpper(jsString(or(d.Get("lineCode"), ""))), jsString(closed.Get("direction")), due-3*3600*1000, due+3*3600*1000)
	if err != nil {
		return nil, err
	}
	pf, pt := jsNumber(d.Get("phantomFromTs")), jsNumber(d.Get("phantomToTs"))
	var passes []float64
	lastByBus := map[string]float64{}
	for _, r := range rows {
		if normalizeStopName(strOr(r.Get("stopName"), "")) != probeName {
			continue
		}
		ts := jsNumber(r.Get("timestamp"))
		if strictEq(r.Get("vehicleId"), d.Get("vehicleId")) && ts >= pf && ts <= pt {
			continue
		}
		vid := jsString(r.Get("vehicleId"))
		prev, ok := lastByBus[vid]
		if !ok || ts-prev > 10*60*1000 {
			passes = append(passes, ts)
		}
		lastByBus[vid] = ts
	}
	sort.Float64s(passes)
	before, after := math.NaN(), math.NaN()
	for _, ts := range passes {
		if ts <= due {
			before = ts
		}
	}
	for _, ts := range passes {
		if ts > due {
			after = ts
			break
		}
	}
	var gap any
	if !math.IsNaN(before) && !math.IsNaN(after) {
		probeAt := func(i int) (float64, bool) {
			if i < 0 || i >= len(ds.Trips) {
				return 0, false
			}
			s := ds.Trips[i].S
			if probe < len(s) && isFinite(s[probe]) {
				return s[probe], true
			}
			return 0, false
		}
		prevDue, hasPrev := probeAt(tripIdx - 1)
		nextDue, hasNext := probeAt(tripIdx + 1)
		var planned any
		switch {
		case hasPrev && hasNext:
			planned = (nextDue - prevDue) / 2
		case hasPrev:
			planned = secs[probe] - prevDue
		case hasNext:
			planned = nextDue - secs[probe]
		}
		var plannedMin any
		if planned != nil {
			plannedMin = jsRound(planned.(float64) / 60)
		}
		gap = O(
			"stopName", strOr(ds.Stops[probe].Raw.Get("name"), ""),
			"fromTime", hhmm(before),
			"toTime", hhmm(after),
			"minutes", jsRound((after-before)/60000),
			"plannedHeadwayMinutes", plannedMin,
		)
	}
	return O("departure", departure, "gap", gap), nil
}

func (r *dbReader) findDelayJumpsDBWithCache(sc lineScope, candidates []*Obj, cache *vehicleSampleCache) ([]*Obj, error) {
	rises := candidates
	if rises == nil {
		var err error
		rises, err = r.all(`
      SELECT vehicleId, prevTs FROM (
        SELECT vehicle_id AS vehicleId, UPPER(line_code) AS lineCode, timestamp, delay_mins AS delayMins,
          LAG(delay_mins) OVER w AS prevDelay,
          LAG(timestamp) OVER w AS prevTs,
          LAG(UPPER(line_code)) OVER w AS prevLine
        FROM delay_logs
        WHERE vehicle_id <> '' AND timestamp >= ? AND timestamp <= ?`+sc.lineWhereSQL+` AND `+validDelaySQL+`
        WINDOW w AS (PARTITION BY vehicle_id ORDER BY timestamp)
      )
      WHERE lineCode = prevLine AND prevDelay >= ? AND delayMins - prevDelay >= ?
        AND timestamp - prevTs <= ? AND (delayMins - prevDelay) * 60000 > (timestamp - prevTs) + ?
      ORDER BY vehicleId, timestamp
    `, sc.args(jumpFromMinMins, jumpMinMins, jumpMaxGapMs, jumpSlackMins*60000)...)
		if err != nil {
			return nil, err
		}
	}
	if len(rises) == 0 {
		return []*Obj{}, nil
	}
	if cache == nil {
		ws := make([]vehicleTimeWindow, 0, len(rises))
		for _, r := range rises {
			pts := jsNumber(r.Get("prevTs"))
			ws = append(ws, vehicleTimeWindow{vehicleID: jsString(r.Get("vehicleId")), fromTs: pts, toTs: math.Min(sc.until, pts+3*3600*1000)})
		}
		var err error
		cache, err = r.loadVehicleSampleCache(ws, false)
		if err != nil {
			return nil, err
		}
	}
	found := newJSMap()
	for _, row := range rises {
		pts := jsNumber(row.Get("prevTs"))
		rows, err := cache.slice(r, jsString(row.Get("vehicleId")), pts, math.Min(sc.until, pts+3*3600*1000), false)
		if err != nil {
			return nil, err
		}
		for _, j := range findDelayJumps(rows) {
			k := jsString(j.Get("vehicleId")) + "|" + jsString(j.Get("jumpTs"))
			if !found.Has(k) {
				found.Set(k, j)
			}
		}
	}
	res := []*Obj{}
	for _, k := range found.Keys() {
		v, _ := found.Get(k)
		res = append(res, v.(*Obj))
	}
	sort.SliceStable(res, func(i, j int) bool {
		if c := localeCompareJS(jsString(res[i].Get("vehicleId")), jsString(res[j].Get("vehicleId")), false); c != 0 {
			return c < 0
		}
		return res[i].Num("jumpTs") < res[j].Num("jumpTs")
	})
	return res, nil
}

const backwardLegRowCap = 200000

// backwardLegScanner streams ordered (vehicle_id, timestamp, id) rows through
// the same visit-coalescing and leg-detection rules as findBackwardLegs in
// app/anomalies.go without buffering raw *Obj rows in memory.
type backwardLegScanner struct {
	stopIndex StopIndexFn
	rowCount  int
	hitCap    bool

	hasVeh        bool
	curVeh        string
	hasPending    bool
	pending       backVisit
	hasPrevVisit  bool
	prevLineCode  string
	prevDirection string
	prevLastTs    float64
	hasPeak       bool
	peak          backVisit
	legActive     bool
	legPeak       backVisit
	legVisits     []backVisit
	legs          []*Obj
}

func newBackwardLegScanner(stopIndex StopIndexFn) *backwardLegScanner {
	return &backwardLegScanner{
		stopIndex: stopIndex,
		legs:      []*Obj{},
	}
}

func (s *backwardLegScanner) add(vehID, lineUpper, dir, stopName string, ts, delay float64) {
	if delay < backMinDelayMins || s.rowCount >= backwardLegRowCap {
		return
	}
	s.rowCount++
	if s.rowCount == backwardLegRowCap {
		s.hitCap = true
	}
	if s.stopIndex == nil || vehID == "" || !isFinite(ts) || !isFinite(delay) {
		return
	}
	if !s.hasVeh {
		s.curVeh = vehID
		s.hasVeh = true
	} else if vehID != s.curVeh {
		s.flushVehicle()
		s.curVeh = vehID
	}
	if s.hasPending &&
		s.pending.lineCode == lineUpper &&
		s.pending.direction == dir &&
		s.pending.stopName == stopName &&
		ts-s.pending.lastTs <= backVisitGapMs {
		s.pending.lastTs = ts
		s.pending.delay = delay
		return
	}
	if s.hasPending {
		s.processVisit(s.pending)
	}
	v := backVisit{
		lineCode:  lineUpper,
		direction: dir,
		stopName:  stopName,
		firstTs:   ts,
		lastTs:    ts,
		delay:     delay,
	}
	if dir != "" {
		if pos := s.stopIndex(lineUpper, dir, stopName); pos != nil && len(pos.Indexes) == 1 {
			v.known, v.low, v.high = true, pos.Indexes[0], pos.Indexes[0]
		}
	}
	s.pending = v
	s.hasPending = true
}

func (s *backwardLegScanner) closeLeg(returned bool) {
	if s.legActive && !returned && len(s.legVisits) >= backMinVisits {
		names := make([]any, 0, len(s.legVisits))
		for i := range s.legVisits {
			name := s.legVisits[i].stopName
			if len(names) == 0 || names[len(names)-1] != name {
				names = append(names, name)
			}
		}
		lowest := s.legVisits[0]
		for i := 1; i < len(s.legVisits); i++ {
			if s.legVisits[i].high < lowest.high {
				lowest = s.legVisits[i]
			}
		}
		s.legs = append(s.legs, O(
			"vehicleId", s.curVeh,
			"lineCode", s.legPeak.lineCode,
			"direction", s.legPeak.direction,
			"lastServedStop", s.legPeak.stopName,
			"lastServedTs", s.legPeak.lastTs,
			"lastServedDelay", s.legPeak.delay,
			"staleFromTs", s.legVisits[0].firstTs,
			"staleToTs", s.legVisits[len(s.legVisits)-1].lastTs,
			"lowestStop", lowest.stopName,
			"stepsBack", s.legPeak.low-lowest.high,
			"staleStops", names,
			"visitCount", len(s.legVisits),
		))
	}
	s.legActive = false
	s.legVisits = s.legVisits[:0]
	s.hasPeak = false
}

func (s *backwardLegScanner) processVisit(v backVisit) {
	if s.hasPrevVisit {
		if s.prevLineCode != v.lineCode || s.prevDirection != v.direction || v.firstTs-s.prevLastTs > backRunGapMs {
			s.closeLeg(false)
		}
	}
	s.hasPrevVisit = true
	s.prevLineCode = v.lineCode
	s.prevDirection = v.direction
	s.prevLastTs = v.lastTs
	if !v.known {
		return
	}
	if s.legActive {
		behind := s.legPeak.low - v.high
		if behind >= backKeepStops && math.Abs(v.delay-s.legPeak.delay) <= backDelayToleranceMn {
			s.legVisits = append(s.legVisits, v)
			return
		}
		s.closeLeg(v.high >= s.legPeak.low-1)
	}
	if !s.hasPeak || v.high >= s.peak.high {
		s.peak = v
		s.hasPeak = true
		return
	}
	if s.peak.low-v.high >= backMinStops && math.Abs(v.delay-s.peak.delay) <= backDelayToleranceMn {
		s.legPeak = s.peak
		s.legVisits = append(s.legVisits[:0], v)
		s.legActive = true
	}
}

func (s *backwardLegScanner) flushVehicle() {
	if s.hasPending {
		s.processVisit(s.pending)
		s.hasPending = false
	}
	s.closeLeg(false)
	s.hasPrevVisit = false
}

func (s *backwardLegScanner) finish() ([]*Obj, bool) {
	if s.hasVeh {
		s.flushVehicle()
	}
	sort.SliceStable(s.legs, func(i, j int) bool {
		return localeCompareJS(s.legs[i].Str("vehicleId"), s.legs[j].Str("vehicleId"), false) < 0
	})
	return s.legs, s.hitCap
}

type phantomCands struct{ drops, changes, rises []*Obj }

func sqlStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return jsString(v)
}

func phantomScanQuerySQL(lineWhereSQL string) string {
	return `
      SELECT vehicle_id, line_code, direction, timestamp, delay_mins, stop_name
      FROM delay_logs INDEXED BY idx_delay_veh_cover
      WHERE vehicle_id <> '' AND timestamp >= ? AND timestamp <= ?` + lineWhereSQL + ` AND ` + validDelaySQL + `
      ORDER BY vehicle_id, timestamp, id
    `
}

func (r *dbReader) scanPhantomCandidates(sc lineScope, collectBacks bool) (phantomCands, []*Obj, error) {
	pc := phantomCands{drops: []*Obj{}, changes: []*Obj{}, rises: []*Obj{}}
	var backScanner *backwardLegScanner
	if collectBacks {
		backScanner = newBackwardLegScanner(scheduleStopIndex())
	}

	var (
		hasPrev, prevHasLine         bool
		prevVehID, prevLineUpper     string
		prevDirNS                    sql.NullString
		prevTs, prevDelay            float64
		vehNS, lineNS, dirNS, stopNS sql.NullString
		tsVal, delayVal              numScan
	)

	rows, cancel, err := r.queryRows(phantomScanQuerySQL(sc.lineWhereSQL), sc.args()...)
	if err != nil {
		return phantomCands{}, nil, err
	}
	defer cancel()
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(&vehNS, &lineNS, &dirNS, &tsVal, &delayVal, &stopNS); err != nil {
			return phantomCands{}, nil, err
		}
		vehID := vehNS.String
		hasLine := lineNS.Valid
		lineUpper := ""
		if hasLine {
			lineUpper = upperStringFast(lineNS.String)
		}
		dirStr := dirNS.String
		ts, delay := tsVal.f, delayVal.f

		if hasPrev && vehID == prevVehID && hasLine && prevHasLine && lineUpper == prevLineUpper {
			prevDir := prevDirNS.String
			isDrop := prevDelay-delay >= relinkDropMins && ts-prevTs <= relinkWindowMs && dirStr != "" && dirStr == prevDir
			isChange := dirStr != "" && prevDir != "" && dirStr != prevDir
			isRise := prevDelay >= jumpFromMinMins && delay-prevDelay >= jumpMinMins && ts-prevTs <= jumpMaxGapMs && (delay-prevDelay)*60000 > (ts-prevTs)+jumpSlackMins*60000
			if isDrop || isChange || isRise {
				row := O(
					"vehicleId", vehID, "lineCode", lineUpper,
					"direction", nullStrToAny(dirNS), "timestamp", ts, "delayMins", delay,
					"prevTs", prevTs, "prevDelay", prevDelay, "prevDirection", nullStrToAny(prevDirNS),
				)
				if isDrop {
					pc.drops = append(pc.drops, row)
				}
				if isChange {
					pc.changes = append(pc.changes, row)
				}
				if isRise {
					pc.rises = append(pc.rises, row)
				}
			}
		}

		prevVehID, prevHasLine, prevLineUpper = vehID, hasLine, lineUpper
		prevDirNS, prevTs, prevDelay, hasPrev = dirNS, ts, delay, true

		if backScanner != nil && delay >= backMinDelayMins {
			backScanner.add(vehID, lineUpper, dirStr, stopNS.String, ts, delay)
		}
	}
	if err := rows.Err(); err != nil {
		return phantomCands{}, nil, err
	}
	if backScanner == nil {
		return pc, nil, nil
	}
	backs, hitCap := backScanner.finish()
	if hitCap {
		log.Printf("[HistoryDB] findBackwardLegsDB hit row cap %d", backwardLegRowCap)
	}
	return pc, backs, nil
}

func (r *dbReader) phantomCandidates(sc lineScope) (phantomCands, error) {
	pc, _, err := r.scanPhantomCandidates(sc, false)
	return pc, err
}

func (r *dbReader) findBackwardLegsDB(sc lineScope) ([]*Obj, error) {
	args := []any{backMinDelayMins, sc.since, sc.until}
	args = append(args, sc.lineParams...)
	scanner := newBackwardLegScanner(scheduleStopIndex())
	err := r.each(`
      SELECT vehicle_id, line_code, direction, delay_mins, timestamp, stop_name
      FROM delay_logs INDEXED BY idx_delay_veh_cover
      WHERE vehicle_id <> '' AND delay_mins >= ? AND timestamp >= ? AND timestamp <= ?`+sc.lineWhereSQL+`
      ORDER BY vehicle_id, timestamp, id
      LIMIT 200000
    `, args, func(_ []string, vals []any) bool {
		vehID := sqlStr(vals[0])
		lineUpper := ""
		if vals[1] != nil {
			lineUpper = upperStringFast(sqlStr(vals[1]))
		}
		scanner.add(vehID, lineUpper, sqlStr(vals[2]), sqlStr(vals[5]), jsNumber(vals[4]), jsNumber(vals[3]))
		return true
	})
	if err != nil {
		return nil, err
	}
	backs, hitCap := scanner.finish()
	if hitCap {
		log.Printf("[HistoryDB] findBackwardLegsDB hit row cap %d", backwardLegRowCap)
	}
	return backs, nil
}

type phantomStretches struct {
	relinks, deadheads, jumps, backs, windows []*Obj
}

func (r *dbReader) findPhantomStretches(sc lineScope) (*phantomStretches, error) {
	c, backs, err := r.scanPhantomCandidates(sc, true)
	if err != nil {
		return nil, err
	}
	dhPairs := qualifyingDeadheadPairs(c.changes)
	windows := make([]vehicleTimeWindow, 0, len(c.drops)+len(dhPairs)+len(c.rises))
	for _, d := range c.drops {
		ts := jsNumber(d.Get("timestamp"))
		windows = append(windows, vehicleTimeWindow{vehicleID: jsString(d.Get("vehicleId")), fromTs: ts - 3*3600*1000, toTs: ts})
	}
	for _, p := range dhPairs {
		windows = append(windows, vehicleTimeWindow{vehicleID: p.vehicleID, fromTs: p.fromTs, toTs: p.toTs})
	}
	for _, r := range c.rises {
		pts := jsNumber(r.Get("prevTs"))
		windows = append(windows, vehicleTimeWindow{vehicleID: jsString(r.Get("vehicleId")), fromTs: pts, toTs: math.Min(sc.until, pts+3*3600*1000)})
	}
	cache, err := r.loadVehicleSampleCache(windows, len(dhPairs) > 0)
	if err != nil {
		return nil, err
	}

	p := &phantomStretches{backs: backs}
	if p.relinks, err = r.findTripRelinksDBWithCache(sc, c.drops, cache); err != nil {
		return nil, err
	}
	if p.deadheads, err = r.findDeadheadReturnsDBWithCache(sc, c.changes, cache); err != nil {
		return nil, err
	}
	if p.jumps, err = r.findDelayJumpsDBWithCache(sc, c.rises, cache); err != nil {
		return nil, err
	}
	p.windows = append(p.windows, p.relinks...)
	for _, d := range p.deadheads {
		p.windows = append(p.windows, O("vehicleId", d.Get("vehicleId"), "lineCode", d.Get("lineCode"), "staleFromTs", d.Get("phantomFromTs"), "staleToTs", d.Get("phantomToTs")))
	}
	p.windows = append(p.windows, p.jumps...)
	for _, b := range p.backs {
		p.windows = append(p.windows, O("vehicleId", b.Get("vehicleId"), "lineCode", b.Get("lineCode"), "staleFromTs", b.Get("staleFromTs"), "staleToTs", b.Get("staleToTs")))
	}
	return p, nil
}

type serviceFilterOpts struct {
	since, until float64
	lineCode     any // nil = all lines
	lineCodes    []string
	lineIDs      []string
	tables       []string
	windowsReady bool
}

type serviceSQL struct{ visits, logs string }

func (r *dbReader) insertExcludedIDs(tempName string, ids []int64) error {
	r.usedTemp = true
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
	rows, cancel, err := r.queryRows(q, args...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()
	var (
		excludedIDs                            []int64
		idVal                                  int64
		vehNS, lineNS, stopNS, lastLineNS      sql.NullString
		firstTsVal, lastTsVal, tsVal, delayVal numScan
		lastLineAny                            any
		lineCacheInit                          bool
	)
	for rows.Next() {
		if isVisits {
			err = rows.Scan(&idVal, &vehNS, &lineNS, &firstTsVal, &lastTsVal, &delayVal, &stopNS)
		} else {
			err = rows.Scan(&idVal, &vehNS, &lineNS, &tsVal, &delayVal, &stopNS)
		}
		if err != nil {
			return nil, err
		}
		if !lineCacheInit || lineNS != lastLineNS {
			lastLineNS, lastLineAny, lineCacheInit = lineNS, nullStrToAny(lineNS), true
		}
		excluded := false
		if isVisits {
			if vehNS.Valid && lineNS.Valid && firstTsVal.valid {
				excluded = idx.hasOverlapping(vehNS.String, lineNS.String, firstTsVal.f, lastTsVal.f)
			}
			if !excluded {
				excluded = isTelemetryAnomalyValues(lastTsVal.valid && truthyNum(lastTsVal.f), lastTsVal.f, delayVal.f, stopNS.String, lastLineAny)
			}
		} else {
			if vehNS.Valid && lineNS.Valid {
				excluded = idx.hasCovering(vehNS.String, lineNS.String, tsVal.f)
			}
			if !excluded {
				excluded = isTelemetryAnomalyValues(tsVal.valid && truthyNum(tsVal.f), tsVal.f, delayVal.f, stopNS.String, lastLineAny)
			}
		}
		if excluded {
			excludedIDs = append(excludedIDs, idVal)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := r.insertExcludedIDs(tempName, excludedIDs); err != nil {
		return nil, err
	}
	return excludedIDs, nil
}

func (r *dbReader) serviceFilter(o serviceFilterOpts) (serviceSQL, error) {
	var lineCodes []string
	if len(o.lineCodes) > 0 {
		lineCodes = uniqueNonEmptyStrings(o.lineCodes...)
	} else if truthy(o.lineCode) {
		code := jsUpper(jsString(o.lineCode))
		if code != "" {
			codeWithoutL := reLeadingUpperL.ReplaceAllLiteralString(code, "")
			codeWithL := code
			if !strings.HasPrefix(codeWithL, "L") {
				codeWithL = "L" + code
			}
			lineCodes = uniqueNonEmptyStrings(codeWithL, codeWithoutL)
		}
	}
	lineIDs := uniqueNonEmptyStrings(o.lineIDs...)

	buildDelayLogsScope := func() (string, []any) {
		switch {
		case len(lineCodes) > 0 && len(lineIDs) > 0:
			params := make([]any, 0, len(lineCodes)+len(lineIDs))
			params = append(params, stringsToAny(lineCodes)...)
			params = append(params, stringsToAny(lineIDs)...)
			return mataroAgencySQL + " AND (line_code IN (" + sqlPlaceholders(len(lineCodes)) + ") OR line_id IN (" + sqlPlaceholders(len(lineIDs)) + "))", params
		case len(lineCodes) > 0:
			return mataroAgencySQL + " AND line_code IN (" + sqlPlaceholders(len(lineCodes)) + ")", stringsToAny(lineCodes)
		case len(lineIDs) > 0:
			return mataroAgencySQL + " AND line_id IN (" + sqlPlaceholders(len(lineIDs)) + ")", stringsToAny(lineIDs)
		default:
			return mataroScopeSQL, nil
		}
	}

	if o.tables == nil {
		o.tables = []string{"visits", "logs"}
	}
	if !o.windowsReady {
		sc := lineScope{since: o.since - 3*3600*1000, until: o.until}
		sc.lineWhereSQL, sc.lineParams = buildDelayLogsScope()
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
		if isVisits {
			if len(lineCodes) > 0 {
				filter = mataroAgencySQL + " AND line_code IN (" + sqlPlaceholders(len(lineCodes)) + ")"
				args = append(args, stringsToAny(lineCodes)...)
			}
		} else if len(lineCodes) > 0 || len(lineIDs) > 0 {
			var extraParams []any
			filter, extraParams = buildDelayLogsScope()
			args = append(args, extraParams...)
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
	r.usedTemp = true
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
	csvFilterCacheTTL            = 60 * time.Second
	csvFilterCacheMaxEntries     = 8
	csvFilterMaxExcludedIDs      = 250_000
	csvFilterMaxTotalExcludedIDs = 250_000
	csvFilterInsertBatchSize     = 500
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

func (h *HistoryDB) getOrComputeCsvPhantomSnapshot(hoursBack float64) (*csvPhantomSnapshot, *dbReader, error) {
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
	var assignedGen uint64
	h.csvSnapMu.Lock()
	h.pruneExpiredCsvSnapsLocked(time.Now(), h.csvFilterTTL())
	if len(excludedIDs) <= h.csvFilterMaxIDs() && h.totalCsvCachedIDsLocked()+len(excludedIDs) <= h.csvFilterMaxTotalIDs() {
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
