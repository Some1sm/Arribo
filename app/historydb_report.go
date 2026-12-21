package main

// Port of src/historyDb.js: getJournalismReport, getHourlyTrafficContext,
// getAnomalyContext.

import (
	"database/sql"
	"errors"
	"log"
	"math"
	"regexp"
	"sort"
	"time"
)

// orF is JS `a || b` for numbers (0 and NaN are falsy).
func orF(a, b float64) float64 {
	if a != 0 && !math.IsNaN(a) {
		return a
	}
	return b
}

// sortObjs is Array.prototype.sort with a comparator (stable, like V8).
func sortObjs(list []*Obj, cmp func(a, b *Obj) float64) {
	sort.SliceStable(list, func(i, j int) bool { return cmp(list[i], list[j]) < 0 })
}

// valueKey stands in for JSON.stringify of a SQLite value inside a
// composite key: distinct values give distinct keys.
func valueKey(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case float64:
		return "n" + numToString(x)
	case string:
		return "s" + x
	case []byte:
		return "b" + string(x)
	}
	return "?" + jsString(v)
}

var reNonAZ09 = regexp.MustCompile(`[^A-Z0-9]`)

func normKey(s any) string {
	return reNonAZ09.ReplaceAllLiteralString(jsUpper(jsString(or(s, ""))), "")
}

type trafficContext struct {
	Tag          string
	IsSchoolHour bool
	IsPeak       bool
	Icon         string
	IsDepot      bool
}

func (c trafficContext) obj() *Obj {
	return O("tag", c.Tag, "isSchoolHour", c.IsSchoolHour, "isPeak", c.IsPeak, "icon", c.Icon, "isDepot", c.IsDepot)
}

func getHourlyTrafficContext(hourNum any) trafficContext {
	h := orF(jsNumber(hourNum), 0)
	if isUndef(hourNum) {
		h = 0
	}
	switch {
	case h >= 0 && h < 5:
		return trafficContext{"🔧 Cotxeres / Manteniment nocturn", false, false, "🔧", true}
	case h == 5:
		return trafficContext{"🌅 Primeres sortides", false, false, "🌅", false}
	case h == 6:
		return trafficContext{"🌅 Inici servei matinal", false, false, "🌅", false}
	case h == 7:
		return trafficContext{"🌅 Primer torn de feina", false, false, "🌅", false}
	case h == 8:
		return trafficContext{"🚨 Entrada escolar & feina", true, true, "🎒", false}
	case h == 9:
		return trafficContext{"🏫 Post-entrada escoles", true, false, "📚", false}
	case h >= 10 && h <= 12:
		return trafficContext{"🟢 Vall matinal regular", false, false, "🟢", false}
	case h == 13 || h == 14:
		return trafficContext{"🥪 Migdia escolar & feina", true, true, "🥪", false}
	case h >= 15 && h <= 16:
		return trafficContext{"🟡 Vall tarda regular", false, false, "🟡", false}
	case h == 17:
		return trafficContext{"🚨 Sortida escolar", true, true, "🎒", false}
	case h == 18 || h == 19:
		return trafficContext{"🚗 Punta tornada feina", false, true, "🚗", false}
	case h >= 20 && h <= 22:
		return trafficContext{"🌙 Servei vespre", false, false, "🌙", false}
	}
	return trafficContext{"🌙 Tancament servei", false, false, "🌙", false}
}

func getAnomalyContext(timestamp, delayMins, stopName, lineCode any) *Obj {
	isDepotStop := depotName(jsString(or(stopName, "")))
	if isDepotStop || isOutsideRevenueService(lineCode, jsNumber(timestamp)) {
		return O("anomalyType", "maintenance", "diagnosticBadge", "🔧 Cotxeres / Manteniment nocturn", "anomalyIcon", "🔧")
	}
	return O("anomalyType", "startup_sae", "diagnosticBadge", "⚠️ Desfasament SAE torn matinal", "anomalyIcon", "⚠️")
}

// catalogIndex is validCatalogMap: normalised and raw code/id -> line.
type catalogIndex map[string]*Obj

func buildCatalogIndex(catalog []any) catalogIndex {
	m := catalogIndex{}
	for _, x := range catalog {
		if !truthy(x) {
			continue
		}
		line := asObj(x)
		kCode, kID := normKey(line.Get("code")), normKey(line.Get("id"))
		rawCode := jsUpper(jsString(or(line.Get("code"), "")))
		rawID := jsUpper(jsString(or(line.Get("id"), "")))
		if kCode != "" {
			m[kCode] = line
		}
		if kID != "" {
			m[kID] = line
		}
		if rawCode != "" {
			m[rawCode] = line
		}
		if rawID != "" {
			m[rawID] = line
		}
	}
	return m
}

func (c catalogIndex) lookup(lineCode any) *Obj {
	if l, ok := c[normKey(lineCode)]; ok {
		return l
	}
	return c[jsUpper(jsString(or(lineCode, "")))]
}

func (c catalogIndex) has(lineCode any) bool {
	_, a := c[normKey(lineCode)]
	_, b := c[jsUpper(jsString(or(lineCode, "")))]
	return a || b
}

func roundAvg1(r *Obj) *Obj {
	c := r.Clone()
	c.Set("avgDelay", jsRound(jsNumber(or(r.Get("avgDelay"), 0.0))*10)/10)
	return c
}

// onTimeOf / earlyOf follow `x.onTimePercentage !== undefined ? ... : ...`.
func onTimeOf(r *Obj) float64 {
	if !r.IsUndef("onTimePercentage") {
		return jsNumber(r.Get("onTimePercentage"))
	}
	return 100 - jsNumber(or(r.Get("latePercentage"), 0.0))
}

func earlyOf(r *Obj) float64 {
	if !r.IsUndef("earlyPercentage") {
		return jsNumber(r.Get("earlyPercentage"))
	}
	return 0
}

func punctualityCmp(a, b *Obj) float64 {
	oa, ob := onTimeOf(a), onTimeOf(b)
	if ob != oa {
		return ob - oa
	}
	ea, eb := earlyOf(a), earlyOf(b)
	if ea != eb {
		return ea - eb
	}
	return a.Num("avgDelay") - b.Num("avgDelay")
}

func emptyJournalism() *Obj {
	return O("summary", O(), "termometre", nil, "rankingMostDelayed", []any{}, "rankingBestPunctuality", []any{}, "rankingWorstStops", []any{}, "allStopDelays", []any{}, "agencyStats", []any{})
}

func (h *HistoryDB) getJournalismReport(hoursBack any, allLinesCatalog any) *Obj {
	if isUndef(hoursBack) {
		hoursBack = 24.0
	}
	catalog, _ := allLinesCatalog.([]any)
	if !h.ensureOpen() {
		return emptyJournalism().Set("error", "History database unavailable")
	}
	res, err := h.journalismReport(hoursBack, catalog)
	if err != nil {
		log.Printf("[HistoryDB] getJournalismReport error: %s", err.Error())
		return emptyJournalism().Set("error", "Journalism report query failed")
	}
	return res
}

func sqlRound1(x float64) float64 {
	r := math.Round(x*10) / 10
	if r == 0 {
		return 0
	}
	return r
}

func isNightHour(h string) bool {
	return h == "00" || h == "01" || h == "02" || h == "03" || h == "04"
}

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

func sqlValCmp(a, b any) int {
	an, bn := isNullish(a), isNullish(b)
	if an != bn {
		if an {
			return -1
		}
		return 1
	}
	if an && bn {
		return 0
	}
	sa, sb := jsString(a), jsString(b)
	if sa < sb {
		return -1
	}
	if sa > sb {
		return 1
	}
	return 0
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

func (r *dbReader) scanJournalismReport(cutoff, until float64, useVisits bool, idx *anomalyIndex) (*journalismScan, error) {
	sc := &journalismScan{
		monitoredLines: map[string]struct{}{},
		lines:          map[sql.NullString]*journalismLineAgg{},
		agencies:       map[sql.NullString]*journalismAgencyAgg{},
		stopHours:      map[journalismStopHourKey]*journalismStopHourAgg{},
		allStops:       map[journalismStopKey]*journalismStopAgg{},
		comp:           newCompAccumulator(),
	}

	var lastLineKey sql.NullString
	var lastLineAgg *journalismLineAgg
	var lastAgencyKey sql.NullString
	var lastAgencyAgg *journalismAgencyAgg

	ingestRow := func(agency, lineCode, recLineID, stopID, stopName sql.NullString, hourOfDay string, hourIdx int,
		delay, onTime, early, late, severe, rawSampleCount, nonRt float64,
		hasMax bool) {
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
		la := lastLineAgg
		if la == nil || lineCode != lastLineKey {
			if lineCode.Valid {
				sc.monitoredLines[lineCode.String] = struct{}{}
			}
			la = sc.lines[lineCode]
			if la == nil {
				la = &journalismLineAgg{lineCode: nullStrToAny(lineCode), agency: nullStrToAny(agency)}
				sc.lines[lineCode] = la
			}
			lastLineKey = lineCode
			lastLineAgg = la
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
		aa := lastAgencyAgg
		if aa == nil || agency != lastAgencyKey {
			aa = sc.agencies[agency]
			if aa == nil {
				aa = &journalismAgencyAgg{agency: nullStrToAny(agency), lines: map[string]struct{}{}}
				sc.agencies[agency] = aa
			}
			lastAgencyKey = agency
			lastAgencyAgg = aa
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

	var hourCache madridHourCache

	if useVisits {
		where := `WHERE last_ts >= ? AND last_ts <= ? AND ` + validDelaySQL + mataroVisitsScopeSQL
		mataroVisitAgency := sql.NullString{String: "Mataró Bus (Avanza)", Valid: true}
		rows, cancel, err := r.queryRows(`
        SELECT
          vehicle_id,
          line_code,
          stop_name,
          first_ts,
          last_ts,
          delay_mins,
          sample_count,
          is_realtime,
          measured_delay_mins,
          measured_method,
          trip_agrees
        FROM stop_visits
        `+where+`
      `, cutoff, until)
		if err != nil {
			return nil, err
		}
		defer cancel()
		defer rows.Close()

		var (
			vehicleID, lineCode, stopName, measMethod sql.NullString
			firstTs, ts, delayVal, sampleCount, isRt  numScan
			measDelay, tripAgrees                     numScan
			lastCompLine                              sql.NullString
			lastCompUpper                             any
			lastRecLineKey, lastRecLineVal            sql.NullString
		)
		for rows.Next() {
			if err := rows.Scan(&vehicleID, &lineCode, &stopName, &firstTs, &ts, &delayVal, &sampleCount, &isRt, &measDelay, &measMethod, &tripAgrees); err != nil {
				return nil, err
			}
			if isVisitRowExcluded(idx, vehicleID, lineCode, stopName, firstTs, ts, delayVal) {
				continue
			}
			_, hourOfDay, hourIdx, lookupErr := hourCache.lookupFloat(ts.f, ts.valid)
			if lookupErr != nil {
				return nil, lookupErr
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
			ingestRow(mataroVisitAgency, lineCode, recLineID, stopName, stopName, hourOfDay, hourIdx,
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
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return sc, nil
	}

	where := `WHERE timestamp >= ? AND timestamp <= ? AND ` + validDelaySQL + mataroScopeSQL
	rows, cancel, err := r.queryRows(`
      SELECT
        vehicle_id,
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
    `, cutoff, until)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		vehicleID, agency, lineCode, lineID, stopID, stopName sql.NullString
		ts, delayVal, isRt                                    numScan
	)
	for rows.Next() {
		if err := rows.Scan(&vehicleID, &agency, &lineCode, &lineID, &stopID, &stopName, &ts, &delayVal, &isRt); err != nil {
			return nil, err
		}
		if isLogRowExcluded(idx, vehicleID, lineCode, stopName, ts, delayVal) {
			continue
		}
		_, hourOfDay, hourIdx, lookupErr := hourCache.lookupFloat(ts.f, ts.valid)
		if lookupErr != nil {
			return nil, lookupErr
		}
		delay := delayVal.f
		onTime, early, late, severe := classifyPunctuality(delay)
		var nonRt float64
		if isRt.valid && isRt.f == 0 {
			nonRt = 1
		}
		ingestRow(agency, lineCode, lineID, stopID, stopName, hourOfDay, hourIdx,
			delay, onTime, early, late, severe, 1, nonRt, delayVal.valid)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return sc, nil
}

func (h *HistoryDB) journalismReport(hoursBack any, catalog []any) (*Obj, error) {
	hb := jsNumber(hoursBack)
	if !isFinite(hb) || hb <= 0 {
		hb = 24
	} else if hb > 720 {
		hb = 720
	}
	now := float64(nowMs())
	cutoff := now - hb*3600*1000

	r, err := h.acquireReader()
	if err != nil {
		return nil, err
	}
	defer r.close()

	var useVisits bool
	var scan *journalismScan
	if err := r.withDeferredTx(func() error {
		hv, err := r.get("SELECT 1 FROM stop_visits WHERE last_ts >= ? AND last_ts <= ? AND "+validDelaySQL+mataroVisitsScopeSQL+" LIMIT 1", cutoff, now)
		if err != nil {
			return err
		}
		useVisits = hv != nil
		idx, err := r.prepareRelinkIndex(serviceFilterOpts{since: cutoff, until: now})
		if err != nil {
			return err
		}

		scan, err = r.scanJournalismReport(cutoff, now, useVisits, idx)
		if err != nil {
			return err
		}
		if useVisits && scan.totalArrivals == 0 {
			useVisits = false
			scan, err = r.scanJournalismReport(cutoff, now, false, idx)
			if err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	totalArrivals := scan.totalArrivals
	nonRealtimeSamples := scan.nonRealtimeSamples
	var sumNetAvg, sumNetMax, sumRawCount any
	if totalArrivals > 0 {
		sumNetAvg = scan.delaySum / totalArrivals
		if scan.hasMax {
			sumNetMax = scan.maxDelay
		}
		sumRawCount = scan.rawSampleCount
	}
	sum := O(
		"totalRecordedArrivals", totalArrivals,
		"monitoredLinesCount", float64(len(scan.monitoredLines)),
		"networkAvgDelay", sumNetAvg,
		"networkMaxDelay", sumNetMax,
		"totalOnTime", scan.totalOnTime,
		"totalEarly", scan.totalEarly,
		"totalLate", scan.totalLate,
		"totalSignificantDelay", scan.totalSevere,
		"nonRealtimeSamples", nonRealtimeSamples,
		"rawSampleCount", sumRawCount,
	)

	// Build delayedRows equivalent (GROUP BY line_code HAVING sampleCount >= 1 ORDER BY avgDelay DESC LIMIT 2000)
	lineAggList := make([]*journalismLineAgg, 0, len(scan.lines))
	for _, la := range scan.lines {
		if la.cnt >= 1 {
			lineAggList = append(lineAggList, la)
		}
	}
	sort.Slice(lineAggList, func(i, j int) bool {
		ai := lineAggList[i].delaySum / lineAggList[i].cnt
		aj := lineAggList[j].delaySum / lineAggList[j].cnt
		if ai != aj {
			return ai > aj
		}
		return sqlValCmp(lineAggList[i].lineCode, lineAggList[j].lineCode) < 0
	})
	if len(lineAggList) > 2000 {
		lineAggList = lineAggList[:2000]
	}
	delayedRows := make([]*Obj, 0, len(lineAggList))
	for _, la := range lineAggList {
		var maxD any
		if la.hasMax {
			maxD = la.maxDelay
		}
		delayedRows = append(delayedRows, O(
			"lineCode", la.lineCode,
			"agency", la.agency,
			"sampleCount", la.cnt,
			"visitCount", la.cnt,
			"rawSampleCount", la.rawSampleCount,
			"avgDelay", la.delaySum/la.cnt,
			"maxDelay", maxD,
			"onTimePercentage", sqlRound1((la.onTime/la.cnt)*100),
			"earlyPercentage", sqlRound1((la.early/la.cnt)*100),
			"latePercentage", sqlRound1((la.late/la.cnt)*100),
		))
	}

	idx := buildCatalogIndex(catalog)
	var rankingMostDelayed []*Obj
	for _, raw := range delayedRows {
		r := roundAvg1(raw)
		if jsNumber(or(r.Get("sampleCount"), 0.0)) < 1 {
			continue
		}
		cl := idx.lookup(r.Get("lineCode"))
		if cl == nil && len(idx) > 0 {
			continue
		}
		o := r.Clone()
		if cl != nil {
			o.Set("lineId", cl.Get("id"))
			o.Set("lineCode", cl.Get("code"))
			o.Set("name", cl.Get("name"))
			o.Set("color", cl.Get("color"))
			o.Set("agency", or(cl.Get("agency"), r.Get("agency")))
		} else {
			o.Set("lineId", r.Get("lineCode"))
			o.Set("lineCode", r.Get("lineCode"))
			o.Set("name", or(r.Get("name"), r.Get("lineCode")))
			o.Set("color", or(r.Get("color"), "#009485"))
			o.Set("agency", r.Get("agency"))
		}
		rankingMostDelayed = append(rankingMostDelayed, o)
	}
	sortObjs(rankingMostDelayed, func(a, b *Obj) float64 {
		if b.Num("avgDelay") != a.Num("avgDelay") {
			return b.Num("avgDelay") - a.Num("avgDelay")
		}
		if !strictEq(b.Get("sampleCount"), a.Get("sampleCount")) {
			return b.Num("sampleCount") - a.Num("sampleCount")
		}
		return float64(localeCompareJS(jsString(or(a.Get("lineCode"), "")), jsString(or(b.Get("lineCode"), "")), true))
	})

	rankingBestPunctuality := append([]*Obj(nil), rankingMostDelayed...)
	sortObjs(rankingBestPunctuality, punctualityCmp)
	if len(rankingBestPunctuality) > 1000 {
		rankingBestPunctuality = rankingBestPunctuality[:1000]
	}

	// Build agencyRows equivalent (GROUP BY agency HAVING totalSamples >= 1 ORDER BY avgDelay DESC)
	agencyAggList := make([]*journalismAgencyAgg, 0, len(scan.agencies))
	for _, aa := range scan.agencies {
		if aa.cnt >= 1 {
			agencyAggList = append(agencyAggList, aa)
		}
	}
	sort.Slice(agencyAggList, func(i, j int) bool {
		ai := agencyAggList[i].delaySum / agencyAggList[i].cnt
		aj := agencyAggList[j].delaySum / agencyAggList[j].cnt
		if ai != aj {
			return ai > aj
		}
		return sqlValCmp(agencyAggList[i].agency, agencyAggList[j].agency) < 0
	})
	var agencyStats []*Obj
	for _, aa := range agencyAggList {
		a := roundAvg1(O(
			"agency", aa.agency,
			"totalSamples", aa.cnt,
			"totalVisits", aa.cnt,
			"rawSampleCount", aa.rawSampleCount,
			"linesCount", float64(len(aa.lines)),
			"avgDelay", aa.delaySum/aa.cnt,
			"onTimePct", sqlRound1((aa.onTime/aa.cnt)*100),
			"earlyPct", sqlRound1((aa.early/aa.cnt)*100),
			"latePct", sqlRound1((aa.late/aa.cnt)*100),
		))
		if jsNumber(or(a.Get("totalSamples"), 0.0)) >= 1 {
			agencyStats = append(agencyStats, a)
		}
	}
	sortObjs(agencyStats, func(a, b *Obj) float64 { return b.Num("totalSamples") - a.Num("totalSamples") })

	stopKey := func(r *Obj) string {
		return valueKey(r.Get("agency")) + "\x00" + valueKey(r.Get("recordedLineId")) + "\x00" + valueKey(r.Get("stopId"))
	}

	type opHours struct{ minH, maxH float64 }
	lineOperatingHours := map[string]opHours{}
	for l := 1; l <= 8; l++ {
		s := numToString(float64(l))
		if mn, mx, ok := operatingHours(s, ""); ok {
			lineOperatingHours[s] = opHours{float64(mn), float64(mx)}
			lineOperatingHours["L"+s] = opHours{float64(mn), float64(mx)}
		}
	}

	// Build stopHourlyRows equivalent (ORDER BY hourOfDay ASC, avgDelay DESC, arrivalCount DESC)
	stopHourList := make([]*journalismStopHourAgg, 0, len(scan.stopHours))
	for _, sha := range scan.stopHours {
		stopHourList = append(stopHourList, sha)
	}
	sort.Slice(stopHourList, func(i, j int) bool {
		a, b := stopHourList[i], stopHourList[j]
		if a.hourOfDay != b.hourOfDay {
			return a.hourOfDay < b.hourOfDay
		}
		aa, ba := sqlRound1(a.delaySum/a.cnt), sqlRound1(b.delaySum/b.cnt)
		if aa != ba {
			return aa > ba
		}
		if a.cnt != b.cnt {
			return a.cnt > b.cnt
		}
		if c := sqlValCmp(a.agency, b.agency); c != 0 {
			return c < 0
		}
		if c := sqlValCmp(a.recordedLineId, b.recordedLineId); c != 0 {
			return c < 0
		}
		return sqlValCmp(a.stopId, b.stopId) < 0
	})
	stopHoursMap := map[string][]*Obj{}
	hourlyStopsMap := map[string][]*Obj{}
	for _, sha := range stopHourList {
		var maxD any
		if sha.hasMax {
			maxD = sha.maxDelay
		}
		r := O(
			"hourOfDay", sha.hourOfDay,
			"stopId", sha.stopId,
			"recordedLineId", sha.recordedLineId,
			"stopName", sha.stopName,
			"lineCode", sha.lineCode,
			"agency", sha.agency,
			"arrivalCount", sha.cnt,
			"avgDelay", sqlRound1(sha.delaySum/sha.cnt),
			"maxDelay", maxD,
			"severeLatePct", sqlRound1((sha.severe/sha.cnt)*100),
		)
		k := stopKey(r)
		stopHoursMap[k] = append(stopHoursMap[k], r)
		hk := padStart(jsString(r.Get("hourOfDay")), 2, "0")
		hourlyStopsMap[hk] = append(hourlyStopsMap[hk], r)
	}

	// Build allStopsRows equivalent (HAVING arrivalCount >= 1 ORDER BY avgDelay DESC, maxDelay DESC)
	allStopList := make([]*journalismStopAgg, 0, len(scan.allStops))
	for _, sa := range scan.allStops {
		if sa.cnt >= 1 {
			allStopList = append(allStopList, sa)
		}
	}
	sort.Slice(allStopList, func(i, j int) bool {
		a, b := allStopList[i], allStopList[j]
		aa, ba := a.delaySum/a.cnt, b.delaySum/b.cnt
		if aa != ba {
			return aa > ba
		}
		if a.maxDelay != b.maxDelay {
			return a.maxDelay > b.maxDelay
		}
		if c := sqlValCmp(a.agency, b.agency); c != 0 {
			return c < 0
		}
		if c := sqlValCmp(a.recordedLineId, b.recordedLineId); c != 0 {
			return c < 0
		}
		return sqlValCmp(a.stopId, b.stopId) < 0
	})
	var allStopDelays []*Obj
	for _, sa := range allStopList {
		var maxD any
		if sa.hasMax {
			maxD = sa.maxDelay
		}
		raw := O(
			"stopId", sa.stopId,
			"recordedLineId", sa.recordedLineId,
			"stopName", sa.stopName,
			"lineCode", sa.lineCode,
			"agency", sa.agency,
			"arrivalCount", sa.cnt,
			"visitCount", sa.cnt,
			"sampleCount", sa.rawSampleCount,
			"avgDelay", sa.delaySum/sa.cnt,
			"maxDelay", maxD,
			"severeLatePct", sqlRound1((sa.severe/sa.cnt)*100),
		)
		r := roundAvg1(raw)
		if len(idx) > 0 && !idx.has(r.Get("lineCode")) {
			continue
		}
		cleanKey := normKey(r.Get("lineCode"))
		rawKey := jsUpper(jsString(or(r.Get("lineCode"), "")))
		cl := idx.lookup(r.Get("lineCode"))
		sk := stopKey(r)
		hoursForStop := stopHoursMap[sk]
		sortObjs(hoursForStop, func(a, b *Obj) float64 {
			return orF(b.Num("avgDelay")-a.Num("avgDelay"), b.Num("arrivalCount")-a.Num("arrivalCount"))
		})
		var criticalHour any = "--"
		criticalHourAvgDelay := r.Get("avgDelay")
		var criticalHourArrivals any = 0.0
		criticalHourTag, criticalHourIcon, isSchoolHour := "Regular", "📍", false
		if len(hoursForStop) > 0 {
			critical := hoursForStop[0]
			hNum := parseIntJS(critical.Get("hourOfDay"))
			nextH := padStart(numToString(jsMod(hNum+1, 24)), 2, "0")
			ctx := getHourlyTrafficContext(hNum)
			criticalHour = jsString(critical.Get("hourOfDay")) + ":00 - " + nextH + ":00"
			criticalHourAvgDelay = critical.Get("avgDelay")
			criticalHourArrivals = critical.Get("arrivalCount")
			criticalHourTag, criticalHourIcon, isSchoolHour = ctx.Tag, ctx.Icon, ctx.IsSchoolHour
		}
		op, ok := lineOperatingHours[cleanKey]
		if !ok {
			op, ok = lineOperatingHours[rawKey]
		}
		if !ok {
			op = opHours{5, 22}
		}
		isBottleneck := jsNumber(or(r.Get("avgDelay"), 0.0)) >= 1.5 || jsNumber(or(r.Get("severeLatePct"), 0.0)) >= 20.0
		hourly := make([]any, 24)
		for hour := 0; hour < 24; hour++ {
			hourKey := padStart(numToString(float64(hour)), 2, "0")
			var bucket *Obj
			if float64(hour) >= op.minH && float64(hour) <= op.maxH {
				for _, row := range hoursForStop {
					if strictEq(row.Get("hourOfDay"), hourKey) {
						bucket = row
						break
					}
				}
			}
			cell := O("hour", hourKey, "sampleCount", 0.0, "avgDelay", nil, "maxDelay", nil, "severeLatePct", nil)
			if bucket != nil {
				cell.Set("sampleCount", or(bucket.Get("arrivalCount"), 0.0))
				cell.Set("avgDelay", coalesce(bucket.Get("avgDelay"), nil))
				cell.Set("maxDelay", coalesce(bucket.Get("maxDelay"), nil))
				cell.Set("severeLatePct", coalesce(bucket.Get("severeLatePct"), nil))
			}
			hourly[hour] = cell
		}
		o := r.Clone()
		o.Set("isBottleneck", isBottleneck)
		o.Set("hourly", hourly)
		if cl != nil {
			o.Set("lineId", cl.Get("id"))
			o.Set("lineCode", cl.Get("code"))
			o.Set("agency", or(cl.Get("agency"), r.Get("agency")))
		} else {
			o.Set("lineId", r.Get("recordedLineId"))
			o.Set("lineCode", r.Get("lineCode"))
			o.Set("agency", r.Get("agency"))
		}
		o.Set("criticalHour", criticalHour)
		o.Set("criticalHourAvgDelay", criticalHourAvgDelay)
		o.Set("criticalHourArrivals", criticalHourArrivals)
		o.Set("criticalHourTag", criticalHourTag)
		o.Set("criticalHourIcon", criticalHourIcon)
		o.Set("isSchoolHour", isSchoolHour)
		allStopDelays = append(allStopDelays, o)
	}
	var rankingWorstStops []*Obj
	for _, r := range allStopDelays {
		if truthy(r.Get("isBottleneck")) && len(rankingWorstStops) < 100 {
			rankingWorstStops = append(rankingWorstStops, r)
		}
	}
	var totalMonitoredCount float64
	if len(catalog) > 0 {
		totalMonitoredCount = float64(len(catalog))
	} else {
		totalMonitoredCount = math.Max(jsNumber(or(sum.Get("monitoredLinesCount"), 0.0)), float64(len(rankingMostDelayed)))
	}

	hourlyMap := map[string]*Obj{}
	for _, ha := range scan.hours {
		if ha == nil {
			continue
		}
		hk := ha.hourOfDay
		var maxD any
		if ha.hasMax {
			maxD = ha.maxDelay
		}
		hourlyMap[padStart(hk, 2, "0")] = O(
			"hourOfDay", hk,
			"sampleCount", ha.cnt,
			"visitCount", ha.cnt,
			"rawSampleCount", ha.rawSampleCount,
			"avgDelay", sqlRound1(ha.delaySum/ha.cnt),
			"maxDelay", maxD,
			"lateCount", ha.late,
			"onTimePercentage", sqlRound1((ha.onTime/ha.cnt)*100),
			"earlyPercentage", sqlRound1((ha.early/ha.cnt)*100),
			"latePercentage", sqlRound1((ha.late/ha.cnt)*100),
			"severeLatePercentage", sqlRound1((ha.severe/ha.cnt)*100),
		)
	}
	var hourlyDelays []*Obj
	for hr := 0; hr < 24; hr++ {
		hStr := padStart(numToString(float64(hr)), 2, "0")
		nextHStr := padStart(numToString(float64((hr+1)%24)), 2, "0")
		ctx := getHourlyTrafficContext(float64(hr))
		row := hourlyMap[hStr]
		f := func(k string) any {
			if row == nil {
				return 0.0
			}
			return or(row.Get(k), 0.0)
		}
		hourlyDelays = append(hourlyDelays, O(
			"hour", hStr,
			"timeWindow", hStr+":00 - "+nextHStr+":00",
			"sampleCount", f("sampleCount"),
			"visitCount", f("visitCount"),
			"avgDelay", f("avgDelay"),
			"maxDelay", f("maxDelay"),
			"lateCount", f("lateCount"),
			"onTimePercentage", f("onTimePercentage"),
			"earlyPercentage", f("earlyPercentage"),
			"latePercentage", f("latePercentage"),
			"severeLatePercentage", f("severeLatePercentage"),
			"trafficTag", ctx.Tag,
			"isSchoolHour", ctx.IsSchoolHour,
			"isPeak", ctx.IsPeak,
			"icon", ctx.Icon,
		))
	}
	var activeHours []*Obj
	for _, x := range hourlyDelays {
		if x.Num("sampleCount") > 0 {
			activeHours = append(activeHours, x)
		}
	}
	sortObjs(activeHours, func(a, b *Obj) float64 {
		return orF(b.Num("avgDelay")-a.Num("avgDelay"), b.Num("latePercentage")-a.Num("latePercentage"))
	})
	if len(activeHours) > 5 {
		activeHours = activeHours[:5]
	}
	peakHours := []any{}
	for _, ph := range activeHours {
		worst := []any{}
		for i, st := range hourlyStopsMap[jsString(ph.Get("hour"))] {
			if i >= 3 {
				break
			}
			worst = append(worst, O("stopName", st.Get("stopName"), "lineCode", st.Get("lineCode"), "agency", st.Get("agency"),
				"avgDelay", st.Get("avgDelay"), "arrivalCount", st.Get("arrivalCount")))
		}
		peakHours = append(peakHours, ph.Clone().Set("worstStopsDuringHour", worst))
	}

	hasSamples := totalArrivals > 0
	var peakHour *Obj
	if len(peakHours) > 0 {
		peakHour = peakHours[0].(*Obj)
	}
	var punctualityPct any
	var grade any
	if hasSamples {
		p := jsRound(jsNumber(sum.Get("totalOnTime")) / totalArrivals * 100)
		punctualityPct = p
		switch {
		case p >= 92:
			grade = "A+"
		case p >= 84:
			grade = "A"
		case p >= 74:
			grade = "B"
		case p >= 62:
			grade = "C"
		default:
			grade = "D"
		}
	}

	var candidateLines []*Obj
	for _, r := range rankingBestPunctuality {
		var early float64
		if !r.IsUndef("earlyPercentage") {
			early = jsNumber(r.Get("earlyPercentage"))
		} else {
			early = jsNumber(or(r.Get("earlyPct"), 0.0))
		}
		if early <= 10.0 {
			candidateLines = append(candidateLines, r)
		}
	}
	maxLineVisits := 0.0
	for _, c := range candidateLines {
		maxLineVisits = math.Max(maxLineVisits, jsNumber(or(c.Get("sampleCount"), 0.0)))
	}
	minVisitsThreshold := 1.0
	if maxLineVisits >= 200 {
		minVisitsThreshold = 200
	}
	var eligible []*Obj
	for _, c := range candidateLines {
		if jsNumber(or(c.Get("sampleCount"), 0.0)) >= minVisitsThreshold {
			eligible = append(eligible, c)
		}
	}
	sortObjs(eligible, punctualityCmp)

	pctRound := func(k string) any {
		if !hasSamples {
			return nil
		}
		return jsRound(jsNumber(or(sum.Get(k), 0.0)) / totalArrivals * 100)
	}
	var networkAvgDelay any
	if hasSamples {
		networkAvgDelay = jsRound(jsNumber(or(sum.Get("networkAvgDelay"), 0.0))*10) / 10
	}
	var championLine any
	if len(eligible) > 0 {
		c := eligible[0]
		var onTime, early, late any
		if !c.IsUndef("onTimePercentage") {
			onTime = c.Get("onTimePercentage")
		} else {
			onTime = or(c.Get("onTimePct"), jsRound(100-jsNumber(or(c.Get("latePercentage"), 0.0))))
		}
		if !c.IsUndef("earlyPercentage") {
			early = c.Get("earlyPercentage")
		} else {
			early = or(c.Get("earlyPct"), 0.0)
		}
		if !c.IsUndef("latePercentage") {
			late = c.Get("latePercentage")
		} else {
			late = or(c.Get("latePct"), 0.0)
		}
		championLine = O(
			"code", or(c.Get("lineCode"), c.Get("id")),
			"name", or(c.Get("name"), "Línia "+jsString(c.Get("lineCode"))),
			"onTimePct", onTime,
			"earlyPct", early,
			"latePct", late,
			"avgDelay", c.Get("avgDelay"),
		)
	}
	var worstBottleneck any
	if len(rankingWorstStops) > 0 {
		b := rankingWorstStops[0]
		worstBottleneck = O("stopName", b.Get("stopName"), "lineCode", b.Get("lineCode"), "avgDelay", b.Get("avgDelay"),
			"severeLatePct", b.Get("severeLatePct"), "criticalHour", b.Get("criticalHour"), "criticalHourTag", b.Get("criticalHourTag"))
	}
	var window string
	switch {
	case hb == 24:
		window = "24h"
	case hb == 48:
		window = "48h"
	case hb == 168:
		window = "7 dies"
	case hb < 48:
		window = numToString(math.Round(hb)) + "h"
	default:
		window = numToString(math.Round(hb/24)) + " dies"
	}
	noDataReason := ""
	if !hasSamples {
		noDataReason = "No hi ha cap mostra de retard registrada en aquesta finestra temporal."
	}
	var peakHourWindow, peakHourDelay, peakHourTag, peakHourIcon any
	if peakHour != nil {
		peakHourWindow = peakHour.Get("timeWindow")
		peakHourDelay = coalesce(peakHour.Get("avgDelay"), nil)
		peakHourTag = or(peakHour.Get("trafficTag"), nil)
		peakHourIcon = or(peakHour.Get("icon"), nil)
	}
	termometre := O(
		"title", "El Termòmetre del Bus ("+window+")",
		"timeframeHours", hoursBack,
		"noData", !hasSamples,
		"noDataReason", noDataReason,
		"grade", grade,
		"punctualityPct", punctualityPct,
		"earlyPct", pctRound("totalEarly"),
		"latePct", pctRound("totalLate"),
		"networkAvgDelay", networkAvgDelay,
		"championLine", championLine,
		"worstBottleneck", worstBottleneck,
		"peakHour", peakHourWindow,
		"peakHourDelay", peakHourDelay,
		"peakHourTag", peakHourTag,
		"peakHourIcon", peakHourIcon,
		"totalTripsAnalyzed", totalArrivals,
		"totalStopVisits", totalArrivals,
	)

	comparison := O(
		"hasData", false,
		"method", "operator_trip",
		"comparedVisits", 0.0,
		"operatorAvgDelay", nil,
		"measuredAvgDelay", nil,
		"biasMins", nil,
		"agreedVisits", 0.0,
		"agreementPct", nil,
		"tripCheckedVisits", 0.0,
		"tripConfirmedVisits", 0.0,
		"tripConfirmedPct", nil,
		"byLine", []any{},
		"byHour", []any{},
	)
	if useVisits {
		if c, err := scan.comp.build(); err == nil && c != nil {
			comparison = c
		}
	}

	var totalSamples any = or(sum.Get("rawSampleCount"), totalArrivals)
	var nonRealtimePct any
	if ts := jsNumber(totalSamples); hasSamples && ts > 0 {
		nonRealtimePct = jsRound(nonRealtimeSamples/ts*1000) / 10
	}
	var networkMaxDelay any
	if hasSamples {
		networkMaxDelay = coalesce(sum.Get("networkMaxDelay"), nil)
	}
	return O(
		"summary", O(
			"totalRecordedArrivals", totalArrivals,
			"totalStopVisits", totalArrivals,
			"totalSamples", totalSamples,
			"monitoredLinesCount", totalMonitoredCount,
			"networkAvgDelay", networkAvgDelay,
			"networkMaxDelay", networkMaxDelay,
			"networkPunctualityPct", punctualityPct,
			"delayMeasurementComparison", comparison,
			"onTimePct", punctualityPct,
			"earlyPct", pctRound("totalEarly"),
			"latePct", pctRound("totalLate"),
			"hasSamples", hasSamples,
			"hoursAnalyzed", hoursBack,
			"samplingBreakdown", O(
				"totalSamples", totalSamples,
				"totalVisits", totalArrivals,
				"realtimeSamples", math.Max(0, jsNumber(totalSamples)-nonRealtimeSamples),
				"nonRealtimeSamples", nonRealtimeSamples,
				"nonRealtimePct", nonRealtimePct,
				"note", "Les dades reflecteixen passos per parada (stop_visits). Les mostres amb is_realtime = 0 són posicions extrapolades (dead-reckoning), no GPS fresc.",
			),
		),
		"termometre", termometre,
		"hourlyDelays", objsToAny(hourlyDelays),
		"peakHours", peakHours,
		"rankingMostDelayed", objsToAny(rankingMostDelayed),
		"rankingBestPunctuality", objsToAny(rankingBestPunctuality),
		"rankingWorstStops", objsToAny(rankingWorstStops),
		"allStopDelays", objsToAny(allStopDelays),
		"agencyStats", objsToAny(agencyStats),
	), nil
}

var reLeadingUpperL = regexp.MustCompile(`^L`)
