package main

// Port of src/historyDb.js: the phantom-stretch finders (trip relinks,
// deadhead returns, delay jumps, backward legs), their descriptions, and
// _serviceFilter / _setRelinkWindows.

import (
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

type mergedVehicleRange struct {
	vehicleID string
	fromTs    float64
	toTs      float64
	count     int
	rows      []*Obj
	truncated bool
}

type vehicleSampleCache struct {
	byVehicle map[string][]mergedVehicleRange
}

func (rdr *dbReader) loadVehicleSampleCache(windows []vehicleTimeWindow, needSchedTime bool) (*vehicleSampleCache, error) {
	cache := &vehicleSampleCache{byVehicle: map[string][]mergedVehicleRange{}}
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
		err := rdr.each(b.String(), args, func(cols []string, vals []any) bool {
			idx := int(jsNumber(vals[0]))
			if idx < 0 || idx >= len(chunk) {
				return true
			}
			o := &Obj{kvs: make([]objKV, 0, len(cols)-1)}
			for ci := 1; ci < len(cols); ci++ {
				o.Set(cols[ci], vals[ci])
			}
			chunk[idx].rows = append(chunk[idx].rows, o)
			return true
		})
		if err != nil {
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
	if c != nil {
		for i := range c.byVehicle[vehicleID] {
			r := &c.byVehicle[vehicleID][i]
			if fromTs >= r.fromTs && toTs <= r.toTs {
				if r.truncated {
					break
				}
				start := sort.Search(len(r.rows), func(j int) bool {
					return jsNumber(r.rows[j].Get("timestamp")) >= fromTs
				})
				end := start
				for end < len(r.rows) && jsNumber(r.rows[end].Get("timestamp")) <= toTs && end-start < phantomSampleCap {
					end++
				}
				return r.rows[start:end], nil
			}
		}
	}
	q := samplesByVehicleSQL
	if needSchedTime {
		q = samplesByVehicleWithSchedSQL
	}
	return rdr.all(q, vehicleID, fromTs, toTs)
}

func (r *dbReader) findTripRelinksDB(sc lineScope, candidates []*Obj) ([]*Obj, error) {
	return r.findTripRelinksDBWithCache(sc, candidates, nil)
}

func (r *dbReader) findTripRelinksDBWithCache(sc lineScope, candidates []*Obj, cache *vehicleSampleCache) ([]*Obj, error) {
	drops := candidates
	if drops == nil {
		var err error
		drops, err = r.all(`
      SELECT vehicleId, timestamp FROM (
        SELECT vehicle_id AS vehicleId, UPPER(line_code) AS lineCode, direction, timestamp, delay_mins AS delayMins,
          LAG(delay_mins) OVER w AS prevDelay,
          LAG(timestamp) OVER w AS prevTs,
          LAG(UPPER(line_code)) OVER w AS prevLine,
          LAG(direction) OVER w AS prevDirection
        FROM delay_logs
        WHERE vehicle_id <> '' AND timestamp >= ? AND timestamp <= ?`+sc.lineWhereSQL+` AND `+validDelaySQL+`
        WINDOW w AS (PARTITION BY vehicle_id ORDER BY timestamp)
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

func (r *dbReader) findDeadheadReturnsDB(sc lineScope, candidates []*Obj) ([]*Obj, error) {
	return r.findDeadheadReturnsDBWithCache(sc, candidates, nil)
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

func (r *dbReader) findDelayJumpsDB(sc lineScope, candidates []*Obj) ([]*Obj, error) {
	return r.findDelayJumpsDBWithCache(sc, candidates, nil)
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

type phantomCands struct{ drops, changes, rises []*Obj }

func (r *dbReader) phantomCandidates(sc lineScope) (phantomCands, error) {
	rows, err := r.all(`
      SELECT vehicleId, lineCode, direction, timestamp, delayMins, prevTs, prevDelay, prevDirection FROM (
        SELECT vehicle_id AS vehicleId, UPPER(line_code) AS lineCode, direction, timestamp, delay_mins AS delayMins,
          LAG(delay_mins) OVER w AS prevDelay,
          LAG(timestamp) OVER w AS prevTs,
          LAG(UPPER(line_code)) OVER w AS prevLine,
          LAG(direction) OVER w AS prevDirection
        FROM delay_logs
        WHERE vehicle_id <> '' AND timestamp >= ? AND timestamp <= ?`+sc.lineWhereSQL+` AND `+validDelaySQL+`
        WINDOW w AS (PARTITION BY vehicle_id ORDER BY timestamp)
      )
      WHERE lineCode = prevLine AND (
        (direction <> '' AND prevDirection <> '' AND direction <> prevDirection)
        OR (prevDelay - delayMins >= ? AND timestamp - prevTs <= ? AND direction <> '' AND direction = prevDirection)
        OR (prevDelay >= ? AND delayMins - prevDelay >= ? AND timestamp - prevTs <= ? AND (delayMins - prevDelay) * 60000 > (timestamp - prevTs) + ?)
      )
      ORDER BY vehicleId, timestamp
    `, sc.args(relinkDropMins, relinkWindowMs, jumpFromMinMins, jumpMinMins, jumpMaxGapMs, jumpSlackMins*60000)...)
	if err != nil {
		return phantomCands{}, err
	}
	dir := func(v any) string {
		if isNullish(v) {
			return ""
		}
		return jsString(v)
	}
	var pc phantomCands
	pc.drops, pc.changes, pc.rises = []*Obj{}, []*Obj{}, []*Obj{}
	for _, r := range rows {
		pd, d := jsNumber(r.Get("prevDelay")), jsNumber(r.Get("delayMins"))
		ts, pts := jsNumber(r.Get("timestamp")), jsNumber(r.Get("prevTs"))
		cd, pdir := dir(r.Get("direction")), dir(r.Get("prevDirection"))
		if pd-d >= relinkDropMins && ts-pts <= relinkWindowMs && cd != "" && cd == pdir {
			pc.drops = append(pc.drops, r)
		}
		if cd != "" && pdir != "" && cd != pdir {
			pc.changes = append(pc.changes, r)
		}
		if pd >= jumpFromMinMins && d-pd >= jumpMinMins && ts-pts <= jumpMaxGapMs && (d-pd)*60000 > (ts-pts)+jumpSlackMins*60000 {
			pc.rises = append(pc.rises, r)
		}
	}
	return pc, nil
}

func (r *dbReader) findBackwardLegsDB(sc lineScope) ([]*Obj, error) {
	args := []any{backMinDelayMins, sc.since, sc.until}
	args = append(args, sc.lineParams...)
	rows, err := r.all(`
      SELECT vehicle_id AS vehicleId, line_code AS lineCode, direction, delay_mins AS delayMins, timestamp, stop_name AS stopName
      FROM delay_logs
      WHERE vehicle_id <> '' AND delay_mins >= ? AND timestamp >= ? AND timestamp <= ?`+sc.lineWhereSQL+`
      ORDER BY vehicle_id, timestamp ASC
      LIMIT 200000
    `, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 200000 {
		log.Printf("[HistoryDB] findBackwardLegsDB hit row cap %d", 200000)
	}
	return findBackwardLegs(rows, scheduleStopIndex()), nil
}

type phantomStretches struct {
	relinks, deadheads, jumps, backs, windows []*Obj
}

func (r *dbReader) findPhantomStretches(sc lineScope) (*phantomStretches, error) {
	c, err := r.phantomCandidates(sc)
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

	p := &phantomStretches{}
	if p.relinks, err = r.findTripRelinksDBWithCache(sc, c.drops, cache); err != nil {
		return nil, err
	}
	if p.deadheads, err = r.findDeadheadReturnsDBWithCache(sc, c.changes, cache); err != nil {
		return nil, err
	}
	if p.jumps, err = r.findDelayJumpsDBWithCache(sc, c.rises, cache); err != nil {
		return nil, err
	}
	if p.backs, err = r.findBackwardLegsDB(sc); err != nil {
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

func (h *HistoryDB) findPhantomStretches(sc lineScope) (*phantomStretches, error) {
	r, err := h.acquireReader()
	if err != nil {
		return nil, err
	}
	defer r.close()
	return r.findPhantomStretches(sc)
}

type serviceFilterOpts struct {
	since, until float64
	lineCode     any // nil = all lines
	tables       []string
	windowsReady bool
}

type serviceSQL struct{ visits, logs string }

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
	exclude := func(name, table, tsCol, inRelink, scopeSQL string) (string, error) {
		r.clearExcludedGen(name)
		if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS " + name + " (id INTEGER PRIMARY KEY)"); err != nil {
			return "", err
		}
		if err := r.exec("DELETE FROM temp." + name); err != nil {
			return "", err
		}
		filter := scopeSQL
		args := []any{o.since, o.until}
		if code != "" {
			filter = mataroAgencySQL + " AND (line_code = ? OR line_code = ?)"
			args = append(args, codeWithL, codeWithoutL)
		}
		if _, err := r.run(`
        INSERT INTO temp.`+name+` (id)
        SELECT id FROM `+table+`
        WHERE `+tsCol+` >= ? AND `+tsCol+` <= ?`+filter+`
          AND (`+inRelink+` OR is_telemetry_anomaly(`+tsCol+`, delay_mins, stop_name, line_code) = 1)
      `, args...); err != nil {
			return "", err
		}
		return " AND id NOT IN (SELECT id FROM temp." + name + ")", nil
	}
	var out serviceSQL
	var err error
	for _, t := range o.tables {
		if t == "visits" {
			if out.visits, err = exclude("excluded_visits", "stop_visits", "last_ts", visitInRelinkSQL, mataroVisitsScopeSQL); err != nil {
				return out, err
			}
		}
	}
	for _, t := range o.tables {
		if t == "logs" {
			if out.logs, err = exclude("excluded_logs", "delay_logs", "timestamp", inRelinkSQL, mataroScopeSQL); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

func (r *dbReader) setRelinkWindows(rs []*Obj) error {
	if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS relink_windows (vehicle_id TEXT, line_code TEXT, from_ts INTEGER, to_ts INTEGER)"); err != nil {
		return err
	}
	if err := r.exec("CREATE INDEX IF NOT EXISTS temp.idx_relink_windows_vehicle ON relink_windows (vehicle_id, line_code)"); err != nil {
		return err
	}
	if err := r.exec("DELETE FROM temp.relink_windows"); err != nil {
		return err
	}
	if len(rs) == 0 {
		return nil
	}
	return r.withDeferredTx(func() error {
		for _, row := range rs {
			if _, err := r.run("INSERT INTO temp.relink_windows (vehicle_id, line_code, from_ts, to_ts) VALUES (?, ?, ?, ?)",
				row.Get("vehicleId"), row.Get("lineCode"), row.Get("staleFromTs"), row.Get("staleToTs")); err != nil {
				return err
			}
		}
		return nil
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
	if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS relink_windows (vehicle_id TEXT, line_code TEXT, from_ts INTEGER, to_ts INTEGER)"); err != nil {
		return err
	}
	if err := r.exec("CREATE INDEX IF NOT EXISTS temp.idx_relink_windows_vehicle ON relink_windows (vehicle_id, line_code)"); err != nil {
		return err
	}
	if err := r.exec("DELETE FROM temp.relink_windows"); err != nil {
		return err
	}
	if len(rs) == 0 {
		return nil
	}
	return r.withDeferredTx(func() error {
		for _, row := range rs {
			if _, err := r.run("INSERT INTO temp.relink_windows (vehicle_id, line_code, from_ts, to_ts) VALUES (?, ?, ?, ?)",
				row.vehicleID, row.lineCode, row.staleFromTs, row.staleToTs); err != nil {
				return err
			}
		}
		return nil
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

	var tempName, srcTable, tsCol, inRelink, scopeSQL, countSQL string
	if table == "logs" {
		tempName = "excluded_logs"
		srcTable = "delay_logs"
		tsCol = "timestamp"
		inRelink = inRelinkSQL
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
		inRelink = visitInRelinkSQL
		scopeSQL = mataroVisitsScopeSQL
		countSQL = `
        SELECT COUNT(*) as total
        FROM stop_visits
        WHERE last_ts >= ? AND last_ts <= ? AND ` + validDelaySQL + mataroVisitsScopeSQL + ` AND id NOT IN (SELECT id FROM temp.excluded_visits)
      `
	}

	rdr.clearExcludedGen(tempName)
	if err := rdr.exec("CREATE TEMP TABLE IF NOT EXISTS " + tempName + " (id INTEGER PRIMARY KEY)"); err != nil {
		rdr.close()
		outErr = err
		return nil, nil, nil, false, err
	}
	if err := rdr.exec("DELETE FROM temp." + tempName); err != nil {
		rdr.close()
		outErr = err
		return nil, nil, nil, false, err
	}
	insRes, err := rdr.run(`
        INSERT INTO temp.`+tempName+` (id)
        SELECT id FROM `+srcTable+`
        WHERE `+tsCol+` >= ? AND `+tsCol+` <= ?`+scopeSQL+`
          AND (`+inRelink+` OR is_telemetry_anomaly(`+tsCol+`, delay_mins, stop_name, line_code) = 1)
      `, snap.cutoff, snap.until)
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
	if int(insRes.changes) <= h.csvFilterMaxIDs() {
		var ids []int64
		if insRes.changes > 0 {
			ids, err = rdr.queryInt64s("SELECT id FROM temp." + tempName)
			if err != nil {
				rdr.close()
				outErr = err
				return nil, nil, nil, false, err
			}
		}
		gen := h.nextCsvSnapGen()
		tSnap.excludedIDs = ids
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
	r.clearExcludedGen(tempName)
	if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS " + tempName + " (id INTEGER PRIMARY KEY)"); err != nil {
		return "", err
	}
	if err := r.exec("DELETE FROM temp." + tempName); err != nil {
		return "", err
	}
	ids := tbl.excludedIDs
	err := r.withDeferredTx(func() error {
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
	if err != nil {
		return "", err
	}
	r.setExcludedGen(table, tbl.gen)
	return clause, nil
}
