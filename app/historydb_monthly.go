package main

// Port of src/historyDb.js: getMonthlyReport and the CSV exports.

import (
	"log"
	"math"
	"sort"
	"strings"
	"time"
)

const operatingWindowDaily = "horari publicat de cada línia i dia"

func monthlyShell(mr monthRange, errMsg *string) *Obj {
	o := O("month", mr.MonthStr, "startTs", mr.StartTs, "endTs", mr.EndTs)
	if errMsg != nil {
		o.Set("error", *errMsg)
	}
	o.Set("generationTimestamp", isoString(nowMs()))
	o.Set("dataVersion", getDataVersion())
	o.Set("summary", O())
	o.Set("linesPunctuality", []any{})
	o.Set("hourlyPunctuality", []any{})
	o.Set("worstStops", []any{})
	o.Set("dataCoverage", O("activeFeedHours", 0.0, "scheduledServiceHours", 0.0, "coveragePct", nil, "operatingWindowDaily", operatingWindowDaily))
	o.Set("methodology", "")
	return o
}

func (h *HistoryDB) getMonthlyReport(monthStr any, allLinesCatalog any) *Obj {
	if !h.ensureOpen() {
		return monthlyShell(getMadridMonthRange(monthStr), nil)
	}
	res, err := h.monthlyReport(monthStr)
	if err != nil {
		log.Printf("[HistoryDB] getMonthlyReport error: %s", err.Error())
		msg := "Monthly report query failed"
		return monthlyShell(getMadridMonthRange(monthStr), &msg)
	}
	return res
}

func pct1(n any, total float64) float64 { return jsRound(jsNumber(n)*1000/total) / 10 }

func collectScheduledServiceHours(year, month int, startTs, effectiveEndTs float64, hoursForDay func(year, month, day int) map[int]bool) map[string]bool {
	pad2i := func(n int) string { return padStart(numToString(float64(n)), 2, "0") }
	scheduled := map[string]bool{}
	if effectiveEndTs > startTs {
		daysInMonth := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
		for d := 1; d <= daysInMonth; d++ {
			for hr := range hoursForDay(year, month, d) {
				hourTs, ok := toMadridUtcEpoch(year, month, d, hr)
				if ok && hourTs >= startTs && hourTs < effectiveEndTs {
					scheduled[numToString(float64(year))+"-"+pad2i(month)+"-"+pad2i(d)+" "+pad2i(hr)] = true
				}
			}
		}
	}
	return scheduled
}

func (h *HistoryDB) monthlyReport(monthStr any) (*Obj, error) {
	mr := getMadridMonthRange(monthStr)
	startTs, endTs := mr.StartTs, mr.EndTs
	rdr, err := h.acquireReader()
	if err != nil {
		return nil, err
	}
	defer rdr.close()
	hv, err := rdr.get("SELECT 1 FROM stop_visits WHERE last_ts >= ? AND last_ts < ? AND "+validDelaySQL+mataroVisitsScopeSQL+" LIMIT 1", startTs, endTs)
	if err != nil {
		return nil, err
	}
	useVisits := hv != nil
	tbl, tsCol, scopeSQL, which, basis := "delay_logs", "timestamp", mataroScopeSQL, "logs", "delay_logs"
	if useVisits {
		tbl, tsCol, scopeSQL, which, basis = "stop_visits", "last_ts", mataroVisitsScopeSQL, "visits", "stop_visits"
	}
	now := float64(nowMs())
	effectiveEndTs := math.Min(now, endTs)
	sf, err := rdr.serviceFilter(serviceFilterOpts{since: startTs, until: effectiveEndTs, tables: []string{which}})
	if err != nil {
		return nil, err
	}
	serviceSQL := sf.logs
	if useVisits {
		serviceSQL = sf.visits
	}
	where := `WHERE ` + tsCol + ` >= ? AND ` + tsCol + ` < ? AND ` + validDelaySQL + scopeSQL + serviceSQL

	type monthlyAgg struct {
		cnt        float64
		delaySum   float64
		maxDelay   float64
		hasMax     bool
		onTime     float64
		early      float64
		late       float64
		severeLate float64
	}
	addAgg := func(a *monthlyAgg, cnt, delaySum, maxDelay, onTime, early, late, severe float64, hasMax bool) {
		a.cnt += cnt
		a.delaySum += delaySum
		if hasMax && (!a.hasMax || maxDelay > a.maxDelay) {
			a.maxDelay = maxDelay
			a.hasMax = true
		}
		a.onTime += onTime
		a.early += early
		a.late += late
		a.severeLate += severe
	}

	type monthlyLineAgg struct {
		lineCode any
		agg      monthlyAgg
	}
	type monthlyHourAgg struct {
		hourStr string
		agg     monthlyAgg
	}
	type monthlyStopAgg struct {
		stopName any
		lines    map[string]struct{}
		agg      monthlyAgg
	}

	var overall monthlyAgg
	monitoredLines := map[string]struct{}{}
	lineAggs := map[string]*monthlyLineAgg{}
	hourAggs := map[string]*monthlyHourAgg{}
	stopAggs := map[string]*monthlyStopAgg{}
	activeFeedHourKeys := map[string]struct{}{}

	err = rdr.each(`
        SELECT
          line_code as lineCode,
          stop_name as stopName,
          substr(madrid_datetime(`+tsCol+`), 1, 13) as hourKey,
          COUNT(*) as cnt,
          SUM(delay_mins) as delaySum,
          MAX(delay_mins) as maxDelay,
          SUM(CASE WHEN `+onTimeSQL+` THEN 1 ELSE 0 END) as onTimeCount,
          SUM(CASE WHEN `+earlySQL+` THEN 1 ELSE 0 END) as earlyCount,
          SUM(CASE WHEN `+lateSQL+` THEN 1 ELSE 0 END) as lateCount,
          SUM(CASE WHEN `+severeLateSQL+` THEN 1 ELSE 0 END) as severeLateCount,
          MAX(CASE WHEN `+tsCol+` < ? THEN 1 ELSE 0 END) as inFeedWindow
        FROM `+tbl+`
        `+where+`
        GROUP BY line_code, stop_name, hourKey
      `, []any{effectiveEndTs, startTs, endTs}, func(_ []string, vals []any) bool {
		lineCode := vals[0]
		stopName := vals[1]
		hourKey := ""
		if s, ok := vals[2].(string); ok {
			hourKey = s
		}
		hourStr := "00"
		if len(hourKey) >= 13 {
			hourStr = hourKey[11:13]
		}
		cnt := jsNumber(or(vals[3], 0.0))
		delaySum := jsNumber(or(vals[4], 0.0))
		hasMax := !isNullish(vals[5])
		maxDelay := jsNumber(or(vals[5], 0.0))
		onTime := jsNumber(or(vals[6], 0.0))
		early := jsNumber(or(vals[7], 0.0))
		late := jsNumber(or(vals[8], 0.0))
		severe := jsNumber(or(vals[9], 0.0))
		inFeed := jsNumber(or(vals[10], 0.0)) > 0

		addAgg(&overall, cnt, delaySum, maxDelay, onTime, early, late, severe, hasMax)
		if !isNullish(lineCode) {
			monitoredLines[valueKey(lineCode)] = struct{}{}
		}

		lk := valueKey(lineCode)
		la := lineAggs[lk]
		if la == nil {
			la = &monthlyLineAgg{lineCode: lineCode}
			lineAggs[lk] = la
		}
		addAgg(&la.agg, cnt, delaySum, maxDelay, onTime, early, late, severe, hasMax)

		ha := hourAggs[hourStr]
		if ha == nil {
			ha = &monthlyHourAgg{hourStr: hourStr}
			hourAggs[hourStr] = ha
		}
		addAgg(&ha.agg, cnt, delaySum, maxDelay, onTime, early, late, severe, hasMax)

		sk := valueKey(stopName)
		sa := stopAggs[sk]
		if sa == nil {
			sa = &monthlyStopAgg{stopName: stopName, lines: map[string]struct{}{}}
			stopAggs[sk] = sa
		}
		addAgg(&sa.agg, cnt, delaySum, maxDelay, onTime, early, late, severe, hasMax)
		if s, ok := lineCode.(string); ok {
			sa.lines[s] = struct{}{}
		} else if !isNullish(lineCode) {
			sa.lines[jsString(lineCode)] = struct{}{}
		}

		if inFeed && hourKey != "" {
			activeFeedHourKeys[hourKey] = struct{}{}
		}
		return true
	})
	if err != nil {
		return nil, err
	}

	totalVisits := overall.cnt
	share := func(n float64) any {
		if totalVisits > 0 {
			return pct1(n, totalVisits)
		}
		return nil
	}
	var avgDelay, maxDelay any
	if totalVisits > 0 {
		avgDelay = jsRound((overall.delaySum/totalVisits)*10) / 10
		if overall.hasMax {
			maxDelay = overall.maxDelay
		}
	}
	summary := O(
		"totalVisits", totalVisits,
		"monitoredLinesCount", float64(len(monitoredLines)),
		"avgDelayMins", avgDelay,
		"maxDelayMins", maxDelay,
		"onTimePct", share(overall.onTime),
		"earlyPct", share(overall.early),
		"latePct", share(overall.late),
		"severeLatePct", share(overall.severeLate),
		"basis", basis,
	)

	pctOr0 := func(n, v float64) float64 {
		if v > 0 {
			return pct1(n, v)
		}
		return 0
	}
	lineList := make([]*monthlyLineAgg, 0, len(lineAggs))
	for _, la := range lineAggs {
		lineList = append(lineList, la)
	}
	sort.Slice(lineList, func(i, j int) bool {
		return sqlValCmp(lineList[i].lineCode, lineList[j].lineCode) < 0
	})
	linesPunctuality := []any{}
	for _, la := range lineList {
		v := la.agg.cnt
		maxD := 0.0
		if la.agg.hasMax {
			maxD = la.agg.maxDelay
		}
		linesPunctuality = append(linesPunctuality, O(
			"lineCode", la.lineCode,
			"visitCount", v,
			"avgDelayMins", jsRound((la.agg.delaySum/v)*10)/10,
			"maxDelayMins", maxD,
			"onTimePct", pctOr0(la.agg.onTime, v),
			"earlyPct", pctOr0(la.agg.early, v),
			"latePct", pctOr0(la.agg.late, v),
			"severeLatePct", pctOr0(la.agg.severeLate, v),
		))
	}

	hourList := make([]*monthlyHourAgg, 0, len(hourAggs))
	for _, ha := range hourAggs {
		hourList = append(hourList, ha)
	}
	sort.Slice(hourList, func(i, j int) bool {
		return hourList[i].hourStr < hourList[j].hourStr
	})
	hourlyPunctuality := []any{}
	for _, ha := range hourList {
		v := ha.agg.cnt
		hNum := parseIntJS(ha.hourStr)
		hs := padStart(numToString(hNum), 2, "0")
		hourlyPunctuality = append(hourlyPunctuality, O(
			"hour", hNum,
			"hourLabel", hs+":00 - "+hs+":59",
			"visitCount", v,
			"avgDelayMins", jsRound((ha.agg.delaySum/v)*10)/10,
			"onTimePct", pctOr0(ha.agg.onTime, v),
			"earlyPct", pctOr0(ha.agg.early, v),
			"latePct", pctOr0(ha.agg.late, v),
			"severeLatePct", pctOr0(ha.agg.severeLate, v),
		))
	}

	stopList := make([]*monthlyStopAgg, 0, len(stopAggs))
	for _, sa := range stopAggs {
		if sa.agg.cnt >= 50 {
			stopList = append(stopList, sa)
		}
	}
	sort.Slice(stopList, func(i, j int) bool {
		ai := stopList[i].agg.delaySum / stopList[i].agg.cnt
		aj := stopList[j].agg.delaySum / stopList[j].agg.cnt
		if ai != aj {
			return ai > aj
		}
		return sqlValCmp(stopList[i].stopName, stopList[j].stopName) < 0
	})
	if len(stopList) > 20 {
		stopList = stopList[:20]
	}
	worstStops := []any{}
	for _, sa := range stopList {
		v := sa.agg.cnt
		lines := make([]string, 0, len(sa.lines))
		for l := range sa.lines {
			lines = append(lines, l)
		}
		sort.Strings(lines)
		var linesServed any
		if len(lines) > 0 {
			linesServed = strings.Join(lines, ",")
		}
		var maxD any
		if sa.agg.hasMax {
			maxD = sa.agg.maxDelay
		}
		worstStops = append(worstStops, O(
			"stopName", sa.stopName,
			"linesCount", float64(len(lines)),
			"linesServed", linesServed,
			"visitCount", v,
			"avgDelayMins", jsRound((sa.agg.delaySum/v)*10)/10,
			"maxDelayMins", maxD,
			"onTimePct", sqlRound1((sa.agg.onTime/v)*100),
			"earlyPct", sqlRound1((sa.agg.early/v)*100),
			"latePct", sqlRound1((sa.agg.late/v)*100),
			"severeLatePct", sqlRound1((sa.agg.severeLate/v)*100),
		))
	}

	scheduled := collectScheduledServiceHours(mr.Year, mr.Month, startTs, effectiveEndTs, serviceHoursOnDate)
	scheduledServiceHours := float64(len(scheduled))
	activeFeedHours := 0.0
	for k := range activeFeedHourKeys {
		if scheduled[k] {
			activeFeedHours++
		}
	}
	var coveragePct any
	if scheduledServiceHours > 0 {
		coveragePct = math.Min(100, jsRound(activeFeedHours*1000/scheduledServiceHours)/10)
	}

	unitText := "Aquest mes no té passos consolidats per parada: les xifres es calculen sobre mostres individuals del feed, i un mateix bus pot comptar diverses vegades a la mateixa parada."
	if useVisits {
		unitText = "La unitat d'anàlisi és el pas consolidat per parada (stop_visits): un bus a una parada compta una sola vegada, sense el biaix de cues, retencions o mostreig repetit."
	}
	methodology := "L'Informe Mensual de Puntualitat i Qualitat de Servei de Mataró Bus Urbà es basa en el retard que el sistema de l'operador (Avanza, feed SIRI) informa per a cada bus, registrat per Arribo! cada 20 segons en horari Europe/Madrid. " + unitText + " Criteris de puntualitat: avançat (retard < -1 min, no puntual perquè qui arriba a l'hora fixada perd el bus), puntual (-1 a +3 min), retardat (> 3 min) i retard greu (>= 5 min). Queden fora els registres fora de l'horari publicat de cada línia, els de 10 min o més a la primera mitja hora de servei de la línia (un bus que comença torn assignat a una expedició anterior) i els trams en què el retard es mesurava contra una expedició que el bus no feia (reassignacions del SAE, tornades sense servei i salts de retard impossibles). Les parades més afectades requereixen un mínim de 50 passos al mes. La cobertura de dades és la proporció d'hores amb servei publicat, segons l'horari de cada dia, en què s'ha rebut alguna dada."

	return O(
		"month", mr.MonthStr,
		"startTs", startTs,
		"endTs", endTs,
		"generationTimestamp", isoString(nowMs()),
		"dataVersion", getDataVersion(),
		"summary", summary,
		"linesPunctuality", linesPunctuality,
		"hourlyPunctuality", hourlyPunctuality,
		"worstStops", worstStops,
		"dataCoverage", O(
			"activeFeedHours", activeFeedHours,
			"scheduledServiceHours", scheduledServiceHours,
			"coveragePct", coveragePct,
			"operatingWindowDaily", operatingWindowDaily,
		),
		"methodology", methodology,
	), nil
}

// ---------------------------------------------------------------- CSV

const (
	delayLogsCsvHeader  = "Data i Hora,Vehicle,Linia,Direcció,Operador,Parada,Retard (min),Horari Teoric,Horari Real,Origen horari,Es Temps Real\n"
	stopVisitsCsvHeader = "Data i Hora,Vehicle,Linia,Direcció,Parada,Retard informat (min),Retard mesurat (min),Mostres,Horari Teoric,Horari Real,Origen horari,Es Temps Real,Font,Viatge confirmat\n"
)

const (
	csvDefaultPageSize = 10000.0
	csvMaxPageSize     = 25000.0
)

func csvPaging(page, pageSize any) (pageNum, limit, offset float64) {
	if isUndef(page) {
		page = 1.0
	}
	if isUndef(pageSize) {
		pageSize = csvDefaultPageSize
	}
	pageNum = math.Max(1, orF(parseIntJS(page), 1))
	limit = math.Max(1, math.Min(csvMaxPageSize, orF(parseIntJS(pageSize), csvDefaultPageSize)))
	offset = (pageNum - 1) * limit
	return
}

// csvClean escapes quotes as "" and neutralizes spreadsheet formula injection
// by prefixing a leading =, +, -, @, \t, or \r with a single quote.
func csvClean(v any) string {
	s := strings.ReplaceAll(jsString(or(v, "")), `"`, `""`)
	if len(s) > 0 {
		switch s[0] {
		case '=', '+', '-', '@', '\t', '\r':
			s = "'" + s
		}
	}
	return s
}

func csvQuotedSrc(v any) string {
	if s := csvClean(v); s != "" {
		return `"` + s + `"`
	}
	return `""`
}

func (h *HistoryDB) exportDelayLogsCsv(hoursBack, page, pageSize any, raw ...any) *Obj {
	if isUndef(hoursBack) {
		hoursBack = 48.0
	}
	rawMode := len(raw) > 0 && truthy(raw[0])
	pageNum, limit, offset := csvPaging(page, pageSize)
	if !h.ensureOpen() {
		return O("csv", delayLogsCsvHeader, "total", 0.0, "page", pageNum, "totalPages", 1.0, "error", "History database unavailable")
	}
	res, err := func() (*Obj, error) {
		var rdr *dbReader
		var err error
		var cutoff, until, total float64
		serviceSQL := ""
		whereBounds := "timestamp >= ?"
		queryArgsPrefix := []any{}
		if !rawMode {
			snap, tbl, snapRdr, alreadyApplied, err := h.getCsvFilterSnapshot(jsNumber(hoursBack), "logs")
			if err != nil {
				return nil, err
			}
			if snapRdr != nil {
				rdr = snapRdr
			} else {
				rdr, err = h.acquireReader()
				if err != nil {
					return nil, err
				}
			}
			defer rdr.close()
			serviceSQL, err = h.applyCsvTableFilter(rdr, snap, tbl, "logs", alreadyApplied)
			if err != nil {
				return nil, err
			}
			cutoff = snap.cutoff
			until = snap.until
			total = tbl.total
			whereBounds = "timestamp >= ? AND timestamp <= ?"
			queryArgsPrefix = []any{cutoff, until}
		} else {
			rdr, err = h.acquireReader()
			if err != nil {
				return nil, err
			}
			defer rdr.close()
			now := float64(nowMs())
			cutoff = now - jsNumber(hoursBack)*3600*1000
			c, err := rdr.get(`
        SELECT COUNT(*) as total
        FROM delay_logs
        WHERE timestamp >= ? AND delay_mins > -15`+mataroScopeSQL+`
      `, cutoff)
			if err != nil {
				return nil, err
			}
			if c != nil {
				total = jsNumber(or(c.Get("total"), 0.0))
			}
			queryArgsPrefix = []any{cutoff}
		}
		totalPages := math.Max(1, math.Ceil(total/limit))
		var b strings.Builder
		b.WriteString(delayLogsCsvHeader)
		queryArgs := append(queryArgsPrefix, limit, offset)
		err = rdr.each(`
        SELECT
          madrid_datetime(timestamp) as formatted_date,
          vehicle_id,
          line_code,
          direction,
          agency,
          stop_name,
          delay_mins,
          scheduled_time,
          actual_time,
          times_source,
          is_realtime
        FROM delay_logs
        WHERE `+whereBounds+` AND delay_mins > -15`+mataroScopeSQL+serviceSQL+`
        ORDER BY timestamp DESC
        LIMIT ? OFFSET ?
      `, queryArgs, func(_ []string, vals []any) bool {
			b.WriteString(`"` + jsString(vals[0]) + `","` + csvClean(vals[1]) + `","` + jsString(vals[2]) +
				`","` + csvClean(vals[3]) + `","` + csvClean(vals[4]) + `","` + csvClean(vals[5]) + `",` +
				jsString(vals[6]) + `,"` + jsString(or(vals[7], "")) + `","` + jsString(or(vals[8], "")) +
				`",` + csvQuotedSrc(vals[9]) + `,` + jsString(vals[10]) + "\n")
			return true
		})
		if err != nil {
			return nil, err
		}
		return O("csv", b.String(), "total", total, "page", pageNum, "totalPages", totalPages), nil
	}()
	if err != nil {
		log.Printf("[HistoryDB] exportDelayLogsCsv error: %s", err.Error())
		return O("csv", "", "total", 0.0, "page", pageNum, "totalPages", 1.0, "error", "CSV export query failed")
	}
	return res
}

func (h *HistoryDB) exportStopVisitsCsv(hoursBack, page, pageSize any, raw ...any) *Obj {
	if isUndef(hoursBack) {
		hoursBack = 48.0
	}
	rawMode := len(raw) > 0 && truthy(raw[0])
	pageNum, limit, offset := csvPaging(page, pageSize)
	if !h.ensureOpen() {
		return O("csv", stopVisitsCsvHeader, "total", 0.0, "page", pageNum, "totalPages", 1.0, "error", "History database unavailable")
	}
	res, err := func() (*Obj, error) {
		var rdr *dbReader
		var err error
		var cutoff, until, total float64
		serviceSQL := ""
		whereBounds := "last_ts >= ?"
		queryArgsPrefix := []any{}
		if !rawMode {
			snap, tbl, snapRdr, alreadyApplied, err := h.getCsvFilterSnapshot(jsNumber(hoursBack), "visits")
			if err != nil {
				return nil, err
			}
			if snapRdr != nil {
				rdr = snapRdr
			} else {
				rdr, err = h.acquireReader()
				if err != nil {
					return nil, err
				}
			}
			defer rdr.close()
			serviceSQL, err = h.applyCsvTableFilter(rdr, snap, tbl, "visits", alreadyApplied)
			if err != nil {
				return nil, err
			}
			cutoff = snap.cutoff
			until = snap.until
			total = tbl.total
			whereBounds = "last_ts >= ? AND last_ts <= ?"
			queryArgsPrefix = []any{cutoff, until}
		} else {
			rdr, err = h.acquireReader()
			if err != nil {
				return nil, err
			}
			defer rdr.close()
			now := float64(nowMs())
			cutoff = now - jsNumber(hoursBack)*3600*1000
			c, err := rdr.get(`
        SELECT COUNT(*) as total
        FROM stop_visits
        WHERE last_ts >= ? AND `+validDelaySQL+mataroVisitsScopeSQL+`
      `, cutoff)
			if err != nil {
				return nil, err
			}
			if c != nil {
				total = jsNumber(or(c.Get("total"), 0.0))
			}
			queryArgsPrefix = []any{cutoff}
		}
		totalPages := math.Max(1, math.Ceil(total/limit))
		var b strings.Builder
		b.WriteString(stopVisitsCsvHeader)
		queryArgs := append(queryArgsPrefix, limit, offset)
		err = rdr.each(`
        SELECT
          madrid_datetime(last_ts) as formatted_date,
          vehicle_id,
          line_code,
          direction,
          stop_name,
          delay_mins,
          measured_delay_mins,
          measured_method,
          trip_agrees,
          sample_count,
          scheduled_time,
          actual_time,
          times_source,
          is_realtime,
          source
        FROM stop_visits
        WHERE `+whereBounds+` AND `+validDelaySQL+mataroVisitsScopeSQL+serviceSQL+`
        ORDER BY last_ts DESC
        LIMIT ? OFFSET ?
      `, queryArgs, func(_ []string, vals []any) bool {
			var measured any = ""
			if vals[7] == "operator_trip" && !isNullish(vals[6]) {
				measured = vals[6]
			}
			var tripConfirmed any = ""
			if ta := vals[8]; strictEq(ta, 1.0) || strictEq(ta, 0.0) {
				tripConfirmed = ta
			}
			b.WriteString(`"` + jsString(vals[0]) + `","` + csvClean(vals[1]) + `","` + jsString(vals[2]) +
				`","` + csvClean(vals[3]) + `","` + csvClean(vals[4]) + `",` + jsString(vals[5]) +
				`,"` + jsString(measured) + `",` + jsString(vals[9]) + `,"` + jsString(or(vals[10], "")) +
				`","` + jsString(or(vals[11], "")) + `",` + csvQuotedSrc(vals[12]) + `,` + jsString(vals[13]) +
				`,"` + jsString(or(vals[14], "live")) + `","` + jsString(tripConfirmed) + "\"\n")
			return true
		})
		if err != nil {
			return nil, err
		}
		return O("csv", b.String(), "total", total, "page", pageNum, "totalPages", totalPages), nil
	}()
	if err != nil {
		log.Printf("[HistoryDB] exportStopVisitsCsv error: %s", err.Error())
		return O("csv", "", "total", 0.0, "page", pageNum, "totalPages", 1.0, "error", "CSV export query failed")
	}
	return res
}
