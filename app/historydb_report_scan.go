package main

// Single-pass SQLite streaming scanner, madridHourCache, numScan, and
// compAccumulator for the journalism report.

import (
	"database/sql"
	"errors"
	"math"
	"sort"
	"time"
)

// madridHourCache caches the Europe/Madrid date-hour ("YYYY-MM-DD HH") and
// hour-of-day ("HH") for the current UTC whole-hour epoch [startMs, endMs).
// Because Europe/Madrid offsets are always whole hours and DST transitions
// occur on UTC whole-hour boundaries, every instant in [startMs, endMs) maps
// to the same Madrid hour without misbucketing spring-forward or repeated
// fall-back hours.
type madridHourCache struct {
	valid   bool
	startMs int64
	endMs   int64
	hourKey string
	hourStr string
	hour    int
}

func (c *madridHourCache) lookupFloat(ts float64, valid bool) (hourKey, hourStr string, hour int, err error) {
	if !valid || !truthyNum(ts) {
		return "", "00", 0, nil
	}
	ms, ok := jsDateMs(ts)
	if !ok {
		return "", "", 0, errInvalidTime
	}
	if c.valid && ms >= c.startMs && ms < c.endMs {
		return c.hourKey, c.hourStr, c.hour, nil
	}
	start := time.UnixMilli(ms).UTC().Truncate(time.Hour)
	startMs := start.UnixMilli()
	endMs := startMs + 3600*1000
	mt := madridTime(ms)
	hk := mt.Format("2006-01-02 15")
	hs := hk[11:13]
	hr := mt.Hour()
	if ms >= startMs && ms < endMs {
		c.startMs = startMs
		c.endMs = endMs
		c.hourKey = hk
		c.hourStr = hs
		c.hour = hr
		c.valid = true
	}
	return hk, hs, hr, nil
}

func (c *madridHourCache) lookup(v any) (hourKey, hourStr string, err error) {
	if !truthy(v) {
		return "", "00", nil
	}
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case int64:
		f = float64(x)
	default:
		f = jsNumber(v)
	}
	hk, hs, _, err := c.lookupFloat(f, true)
	return hk, hs, err
}

func nullStrToAny(s sql.NullString) any {
	if s.Valid {
		return s.String
	}
	return nil
}

func nullStrMax(cur, next sql.NullString) sql.NullString {
	if !next.Valid {
		return cur
	}
	if !cur.Valid || next.String > cur.String {
		return next
	}
	return cur
}

// numScan implements sql.Scanner for numeric SQLite columns without
// database/sql's int64 -> string -> ParseFloat conversion overhead.
type numScan struct {
	f     float64
	valid bool
}

func (n *numScan) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		n.f, n.valid = 0, false
	case int64:
		n.f, n.valid = float64(v), true
	case float64:
		n.f, n.valid = v, true
	default:
		n.f, n.valid = jsNumber(sqlValueToJS(v)), true
	}
	return nil
}

func classifyPunctuality(delay float64) (onTime, early, late, severe float64) {
	if delay >= earlyLimitMin && delay <= lateLimitMin {
		onTime = 1
	} else if delay < earlyLimitMin && delay > validDelayMin {
		early = 1
	} else if delay > lateLimitMin {
		late = 1
		if delay >= severeLateMin {
			severe = 1
		}
	}
	return
}

func sqlStrMax(cur, next any) any {
	if isNullish(next) {
		return cur
	}
	if isNullish(cur) {
		return next
	}
	if jsString(next) > jsString(cur) {
		return next
	}
	return cur
}

type compAgg struct {
	comparedVisits      float64
	operatorDelaySum    float64
	measuredDelaySum    float64
	biasSum             float64
	agreedVisits        float64
	tripCheckedVisits   float64
	tripConfirmedVisits float64
}

type compLineKey struct {
	valid bool
	s     string
}

type compHourKey struct {
	valid bool
	n     float64
}

type compAccumulator struct {
	overall   compAgg
	lineAggs  map[compLineKey]*compAgg
	lineOrder []compLineKey
	hourAggs  map[compHourKey]*compAgg
	hourOrder []compHourKey
}

func newCompAccumulator() *compAccumulator {
	return &compAccumulator{
		lineAggs: map[compLineKey]*compAgg{},
		hourAggs: map[compHourKey]*compAgg{},
	}
}

func (ca *compAccumulator) add(lineCode, hour any, visits, opSum, measSum, biasSum, agreed, checked, confirmed float64) {
	addTo := func(a *compAgg) {
		a.comparedVisits += visits
		a.operatorDelaySum += opSum
		a.measuredDelaySum += measSum
		a.biasSum += biasSum
		a.agreedVisits += agreed
		a.tripCheckedVisits += checked
		a.tripConfirmedVisits += confirmed
	}
	addTo(&ca.overall)

	var lk compLineKey
	if s, ok := lineCode.(string); ok {
		lk = compLineKey{valid: true, s: s}
	}
	la := ca.lineAggs[lk]
	if la == nil {
		la = &compAgg{}
		ca.lineAggs[lk] = la
		ca.lineOrder = append(ca.lineOrder, lk)
	}
	addTo(la)

	var hk compHourKey
	if !isNullish(hour) {
		hk = compHourKey{valid: true, n: jsNumber(hour)}
	}
	ha := ca.hourAggs[hk]
	if ha == nil {
		ha = &compAgg{}
		ca.hourAggs[hk] = ha
		ca.hourOrder = append(ca.hourOrder, hk)
	}
	addTo(ha)
}

func (ca *compAccumulator) build() (*Obj, error) {
	if !(ca.overall.comparedVisits > 0) {
		return nil, nil
	}
	round1 := func(x float64) float64 {
		return jsRound(x*10) / 10
	}
	pct := func(part, whole float64) any {
		if whole > 0 {
			return jsRound(part/whole*1000) / 10
		}
		return nil
	}
	shape := func(o *Obj, a *compAgg) *Obj {
		var opAvg, measAvg, bias any
		if a.comparedVisits > 0 {
			opAvg = round1(a.operatorDelaySum / a.comparedVisits)
			measAvg = round1(a.measuredDelaySum / a.comparedVisits)
			bias = round1(a.biasSum / a.comparedVisits)
		}
		o.Set("comparedVisits", a.comparedVisits)
		o.Set("operatorAvgDelay", opAvg)
		o.Set("measuredAvgDelay", measAvg)
		o.Set("biasMins", bias)
		o.Set("agreedVisits", a.agreedVisits)
		o.Set("agreementPct", pct(a.agreedVisits, a.comparedVisits))
		o.Set("tripCheckedVisits", a.tripCheckedVisits)
		o.Set("tripConfirmedVisits", a.tripConfirmedVisits)
		o.Set("tripConfirmedPct", pct(a.tripConfirmedVisits, a.tripCheckedVisits))
		return o
	}

	var byLine []*Obj
	for _, lk := range ca.lineOrder {
		var code any
		if lk.valid {
			code = lk.s
		}
		byLine = append(byLine, shape(O("lineCode", code), ca.lineAggs[lk]))
	}
	if len(byLine) >= 2 {
		for _, r := range byLine {
			if _, ok := r.Get("lineCode").(string); !ok {
				return nil, errors.New("invalid line code")
			}
		}
	}
	lineNum := func(r *Obj) float64 {
		return orF(parseIntJS(reLeadingUpperL.ReplaceAllLiteralString(r.Str("lineCode"), "")), 0)
	}
	sortObjs(byLine, func(a, b *Obj) float64 { return lineNum(a) - lineNum(b) })

	hourOrder := append([]compHourKey(nil), ca.hourOrder...)
	sort.Slice(hourOrder, func(i, j int) bool {
		if hourOrder[i].valid != hourOrder[j].valid {
			return !hourOrder[i].valid
		}
		return hourOrder[i].n < hourOrder[j].n
	})
	byHour := make([]any, 0, len(hourOrder))
	for _, hk := range hourOrder {
		var hr any
		if hk.valid {
			hr = hk.n
		}
		byHour = append(byHour, shape(O("hour", hr), ca.hourAggs[hk]))
	}
	out := O("hasData", true, "method", "operator_trip")
	shape(out, &ca.overall)
	out.Set("byLine", objsToAny(byLine))
	out.Set("byHour", byHour)
	return out, nil
}

type journalismLineAgg struct {
	lineCode       any
	agency         any
	cnt            float64
	rawSampleCount float64
	delaySum       float64
	maxDelay       float64
	hasMax         bool
	onTime         float64
	early          float64
	late           float64
}

type journalismAgencyAgg struct {
	agency         any
	cnt            float64
	rawSampleCount float64
	lines          map[string]struct{}
	delaySum       float64
	onTime         float64
	early          float64
	late           float64
}

type journalismStopKey struct {
	agency    sql.NullString
	recLineID sql.NullString
	stopID    sql.NullString
}

type journalismStopHourKey struct {
	hour uint8
	stop journalismStopKey
}

type journalismStopAgg struct {
	stopId         any
	recordedLineId any
	stopName       any
	stopNameNS     sql.NullString
	lineCode       any
	lineCodeNS     sql.NullString
	agency         any
	cnt            float64
	rawSampleCount float64
	delaySum       float64
	maxDelay       float64
	hasMax         bool
	severe         float64
}

type journalismStopHourAgg struct {
	hourOfDay      string
	stopId         any
	recordedLineId any
	stopName       any
	stopNameNS     sql.NullString
	lineCode       any
	lineCodeNS     sql.NullString
	agency         any
	cnt            float64
	delaySum       float64
	maxDelay       float64
	hasMax         bool
	severe         float64
}

type journalismHourAgg struct {
	hourOfDay      string
	cnt            float64
	rawSampleCount float64
	delaySum       float64
	maxDelay       float64
	hasMax         bool
	onTime         float64
	early          float64
	late           float64
	severe         float64
}

type journalismScan struct {
	totalArrivals      float64
	monitoredLines     map[string]struct{}
	delaySum           float64
	maxDelay           float64
	hasMax             bool
	totalOnTime        float64
	totalEarly         float64
	totalLate          float64
	totalSevere        float64
	nonRealtimeSamples float64
	rawSampleCount     float64
	lines              map[sql.NullString]*journalismLineAgg
	agencies           map[sql.NullString]*journalismAgencyAgg
	stopHours          map[journalismStopHourKey]*journalismStopHourAgg
	allStops           map[journalismStopKey]*journalismStopAgg
	hours              [24]*journalismHourAgg
	comp               *compAccumulator
}

type journalismScanState struct {
	lastLineKey   sql.NullString
	lastLineAgg   *journalismLineAgg
	lastAgencyKey sql.NullString
	lastAgencyAgg *journalismAgencyAgg
}

func (sc *journalismScan) ingestRow(
	st *journalismScanState,
	agency, lineCode, recLineID, stopID, stopName sql.NullString,
	hourOfDay string,
	hourIdx int,
	delay, onTime, early, late, severe, rawSampleCount, nonRt float64,
	hasMax bool,
) {
	sc.totalArrivals++
	sc.delaySum += delay
	if hasMax && (!sc.hasMax || delay > sc.maxDelay) {
		sc.maxDelay = delay
		sc.hasMax = true
	}
	sc.totalOnTime += onTime
	sc.totalEarly += early
	sc.totalLate += late
	sc.totalSevere += severe
	sc.nonRealtimeSamples += nonRt
	sc.rawSampleCount += rawSampleCount

	// Per-line rollup (all hours)
	la := st.lastLineAgg
	if la == nil || lineCode != st.lastLineKey {
		if lineCode.Valid {
			sc.monitoredLines[lineCode.String] = struct{}{}
		}
		la = sc.lines[lineCode]
		if la == nil {
			la = &journalismLineAgg{lineCode: nullStrToAny(lineCode), agency: nullStrToAny(agency)}
			sc.lines[lineCode] = la
		}
		st.lastLineKey = lineCode
		st.lastLineAgg = la
	}
	la.cnt++
	la.rawSampleCount += rawSampleCount
	la.delaySum += delay
	if hasMax && (!la.hasMax || delay > la.maxDelay) {
		la.maxDelay = delay
		la.hasMax = true
	}
	la.onTime += onTime
	la.early += early
	la.late += late

	// Per-agency rollup (all hours)
	aa := st.lastAgencyAgg
	if aa == nil || agency != st.lastAgencyKey {
		aa = sc.agencies[agency]
		if aa == nil {
			aa = &journalismAgencyAgg{agency: nullStrToAny(agency), lines: map[string]struct{}{}}
			sc.agencies[agency] = aa
		}
		st.lastAgencyKey = agency
		st.lastAgencyAgg = aa
	}
	aa.cnt++
	aa.rawSampleCount += rawSampleCount
	aa.delaySum += delay
	aa.onTime += onTime
	aa.early += early
	aa.late += late
	if lineCode.Valid {
		aa.lines[lineCode.String] = struct{}{}
	}

	if hourIdx < 5 {
		return
	}

	// Per-stop-hour rollup (non-night)
	sk := journalismStopKey{agency: agency, recLineID: recLineID, stopID: stopID}
	shk := journalismStopHourKey{hour: uint8(hourIdx), stop: sk}
	sha := sc.stopHours[shk]
	if sha == nil {
		sha = &journalismStopHourAgg{
			hourOfDay:      hourOfDay,
			stopId:         nullStrToAny(stopID),
			recordedLineId: nullStrToAny(recLineID),
			stopName:       nullStrToAny(stopName),
			stopNameNS:     stopName,
			lineCode:       nullStrToAny(lineCode),
			lineCodeNS:     lineCode,
			agency:         nullStrToAny(agency),
		}
		sc.stopHours[shk] = sha
	} else {
		if next := nullStrMax(sha.stopNameNS, stopName); next != sha.stopNameNS {
			sha.stopNameNS = next
			sha.stopName = nullStrToAny(next)
		}
		if next := nullStrMax(sha.lineCodeNS, lineCode); next != sha.lineCodeNS {
			sha.lineCodeNS = next
			sha.lineCode = nullStrToAny(next)
		}
	}
	sha.cnt++
	sha.delaySum += delay
	if hasMax && (!sha.hasMax || delay > sha.maxDelay) {
		sha.maxDelay = delay
		sha.hasMax = true
	}
	sha.severe += severe

	// Per-stop rollup (non-night)
	sa := sc.allStops[sk]
	if sa == nil {
		sa = &journalismStopAgg{
			stopId:         nullStrToAny(stopID),
			recordedLineId: nullStrToAny(recLineID),
			stopName:       nullStrToAny(stopName),
			stopNameNS:     stopName,
			lineCode:       nullStrToAny(lineCode),
			lineCodeNS:     lineCode,
			agency:         nullStrToAny(agency),
		}
		sc.allStops[sk] = sa
	} else {
		if next := nullStrMax(sa.stopNameNS, stopName); next != sa.stopNameNS {
			sa.stopNameNS = next
			sa.stopName = nullStrToAny(next)
		}
		if next := nullStrMax(sa.lineCodeNS, lineCode); next != sa.lineCodeNS {
			sa.lineCodeNS = next
			sa.lineCode = nullStrToAny(next)
		}
	}
	sa.cnt++
	sa.rawSampleCount += rawSampleCount
	sa.delaySum += delay
	if hasMax && (!sa.hasMax || delay > sa.maxDelay) {
		sa.maxDelay = delay
		sa.hasMax = true
	}
	sa.severe += severe

	// Per-hour rollup (non-night)
	ha := sc.hours[hourIdx]
	if ha == nil {
		ha = &journalismHourAgg{hourOfDay: hourOfDay}
		sc.hours[hourIdx] = ha
	}
	ha.cnt++
	ha.rawSampleCount += rawSampleCount
	ha.delaySum += delay
	if hasMax && (!ha.hasMax || delay > ha.maxDelay) {
		ha.maxDelay = delay
		ha.hasMax = true
	}
	ha.onTime += onTime
	ha.early += early
	ha.late += late
	ha.severe += severe
}

func (r *dbReader) scanJournalismVisits(sc *journalismScan, st *journalismScanState, hourCache *madridHourCache, cutoff float64, serviceSQL string) error {
	where := `WHERE last_ts >= ? AND ` + validDelaySQL + mataroVisitsScopeSQL + serviceSQL
	mataroVisitAgency := sql.NullString{String: "Mataró Bus (Avanza)", Valid: true}
	rows, cancel, err := r.queryRows(`
        SELECT
          line_code,
          stop_name,
          last_ts,
          delay_mins,
          sample_count,
          is_realtime,
          measured_delay_mins,
          measured_method,
          trip_agrees
        FROM stop_visits
        `+where+`
      `, cutoff)
	if err != nil {
		return err
	}
	defer cancel()
	defer rows.Close()

	var (
		lineCode, stopName, measMethod  sql.NullString
		ts, delayVal, sampleCount, isRt numScan
		measDelay, tripAgrees           numScan
		lastCompLine                    sql.NullString
		lastCompUpper                   any
		lastRecLineKey, lastRecLineVal  sql.NullString
	)
	for rows.Next() {
		if err := rows.Scan(&lineCode, &stopName, &ts, &delayVal, &sampleCount, &isRt, &measDelay, &measMethod, &tripAgrees); err != nil {
			return err
		}
		_, hourOfDay, hourIdx, lookupErr := hourCache.lookupFloat(ts.f, ts.valid)
		if lookupErr != nil {
			return lookupErr
		}
		delay := delayVal.f
		onTime, early, late, severe := classifyPunctuality(delay)
		rawSampleCount := sampleCount.f
		var nonRt float64
		if isRt.valid && isRt.f == 0 {
			nonRt = rawSampleCount
		}
		recLineID := lastRecLineVal
		if lineCode != lastRecLineKey || !lastRecLineKey.Valid {
			recLineID = lineCode
			if lineCode.Valid && len(lineCode.String) > 0 && (lineCode.String[0] == 'L' || lineCode.String[0] == 'l') {
				recLineID = sql.NullString{String: lineCode.String[1:], Valid: true}
			}
			lastRecLineKey = lineCode
			lastRecLineVal = recLineID
		}
		sc.ingestRow(st, mataroVisitAgency, lineCode, recLineID, stopName, stopName, hourOfDay, hourIdx,
			delay, onTime, early, late, severe, rawSampleCount, nonRt, delayVal.valid)

		if measMethod.Valid && measMethod.String == "operator_trip" && measDelay.valid {
			var agreed, checked, confirmed float64
			if math.Abs(delay-measDelay.f) <= 1 {
				agreed = 1
			}
			if tripAgrees.valid {
				checked = 1
				if tripAgrees.f == 1 {
					confirmed = 1
				}
			}
			if lineCode != lastCompLine || !lastCompLine.Valid {
				lastCompLine = lineCode
				if lineCode.Valid {
					lastCompUpper = jsUpper(lineCode.String)
				} else {
					lastCompUpper = nil
				}
			}
			sc.comp.add(lastCompUpper, float64(hourIdx), 1,
				delay, measDelay.f, measDelay.f-delay,
				agreed, checked, confirmed)
		}
	}
	return rows.Err()
}

func (r *dbReader) scanJournalismDelayLogs(sc *journalismScan, st *journalismScanState, hourCache *madridHourCache, cutoff float64, serviceSQL string) error {
	where := `WHERE timestamp >= ? AND ` + validDelaySQL + mataroScopeSQL + serviceSQL
	rows, cancel, err := r.queryRows(`
      SELECT
        agency,
        line_code,
        line_id,
        stop_id,
        stop_name,
        timestamp,
        delay_mins,
        is_realtime
      FROM delay_logs
      `+where+`
    `, cutoff)
	if err != nil {
		return err
	}
	defer cancel()
	defer rows.Close()

	var (
		agency, lineCode, lineID, stopID, stopName sql.NullString
		ts, delayVal, isRt                         numScan
	)
	for rows.Next() {
		if err := rows.Scan(&agency, &lineCode, &lineID, &stopID, &stopName, &ts, &delayVal, &isRt); err != nil {
			return err
		}
		_, hourOfDay, hourIdx, lookupErr := hourCache.lookupFloat(ts.f, ts.valid)
		if lookupErr != nil {
			return lookupErr
		}
		delay := delayVal.f
		onTime, early, late, severe := classifyPunctuality(delay)
		var nonRt float64
		if isRt.valid && isRt.f == 0 {
			nonRt = 1
		}
		sc.ingestRow(st, agency, lineCode, lineID, stopID, stopName, hourOfDay, hourIdx,
			delay, onTime, early, late, severe, 1, nonRt, delayVal.valid)
	}
	return rows.Err()
}

func (r *dbReader) scanJournalismReport(cutoff float64, useVisits bool, serviceSQL string) (*journalismScan, error) {
	sc := &journalismScan{
		monitoredLines: map[string]struct{}{},
		lines:          map[sql.NullString]*journalismLineAgg{},
		agencies:       map[sql.NullString]*journalismAgencyAgg{},
		stopHours:      map[journalismStopHourKey]*journalismStopHourAgg{},
		allStops:       map[journalismStopKey]*journalismStopAgg{},
		comp:           newCompAccumulator(),
	}
	var st journalismScanState
	var hourCache madridHourCache

	if useVisits {
		if err := r.scanJournalismVisits(sc, &st, &hourCache, cutoff, serviceSQL); err != nil {
			return nil, err
		}
		return sc, nil
	}
	if err := r.scanJournalismDelayLogs(sc, &st, &hourCache, cutoff, serviceSQL); err != nil {
		return nil, err
	}
	return sc, nil
}
