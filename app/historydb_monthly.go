package main

// Port of src/historyDb.js: getMonthlyReport and the CSV exports.

import (
	"context"
	"database/sql"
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
	res, _ := h.getMonthlyReportCtx(context.Background(), monthStr, allLinesCatalog)
	return res
}

func (h *HistoryDB) getMonthlyReportCtx(ctx context.Context, monthStr any, allLinesCatalog any) (*Obj, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if !h.ensureOpen() {
		return monthlyShell(getMadridMonthRange(monthStr), nil), nil
	}
	res, err := h.monthlyReportCtx(ctx, monthStr)
	if err != nil {
		if isCtxErr(err) {
			return nil, err
		}
		log.Printf("[HistoryDB] getMonthlyReport error: %s", err.Error())
		msg := "Monthly report query failed"
		return monthlyShell(getMadridMonthRange(monthStr), &msg), nil
	}
	return res, nil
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

func (a *monthlyAgg) addRow(delay, onTime, early, late, severe float64, hasMax bool) {
	a.cnt++
	a.delaySum += delay
	if hasMax && (!a.hasMax || delay > a.maxDelay) {
		a.maxDelay = delay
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

type monthlyScan struct {
	overall            monthlyAgg
	monitoredLines     map[string]struct{}
	lineAggs           map[sql.NullString]*monthlyLineAgg
	hourAggs           [24]*monthlyHourAgg
	stopAggs           map[sql.NullString]*monthlyStopAgg
	activeFeedHourKeys map[string]struct{}
}

func (r *dbReader) scanMonthlyReport(startTs, endTs, effectiveEndTs float64, useVisits bool, idx *anomalyIndex) (*monthlyScan, error) {
	sc := &monthlyScan{
		monitoredLines:     map[string]struct{}{},
		lineAggs:           map[sql.NullString]*monthlyLineAgg{},
		stopAggs:           map[sql.NullString]*monthlyStopAgg{},
		activeFeedHourKeys: map[string]struct{}{},
	}

	x, err := r.newRowExcluder(idx)
	if err != nil {
		return nil, err
	}
	var (
		hourCache         madridHourCache
		lastLineKey       sql.NullString
		lastLineAgg       *monthlyLineAgg
		lastActiveHourKey string
	)
	add := func(lineCode, stopName sql.NullString, ts, delay float64) error {
		hourKey, hourStr, hourIdx, lookupErr := hourCache.lookupFloat(ts, true)
		if lookupErr != nil {
			return lookupErr
		}
		onTime, early, late, severe := classifyPunctuality(delay)

		sc.overall.addRow(delay, onTime, early, late, severe, true)

		la := lastLineAgg
		if la == nil || lineCode != lastLineKey {
			if lineCode.Valid {
				sc.monitoredLines[lineCode.String] = struct{}{}
			}
			la = sc.lineAggs[lineCode]
			if la == nil {
				la = &monthlyLineAgg{lineCode: nullStrToAny(lineCode)}
				sc.lineAggs[lineCode] = la
			}
			lastLineKey = lineCode
			lastLineAgg = la
		}
		la.agg.addRow(delay, onTime, early, late, severe, true)

		ha := sc.hourAggs[hourIdx]
		if ha == nil {
			ha = &monthlyHourAgg{hourStr: hourStr}
			sc.hourAggs[hourIdx] = ha
		}
		ha.agg.addRow(delay, onTime, early, late, severe, true)

		sa := sc.stopAggs[stopName]
		if sa == nil {
			sa = &monthlyStopAgg{stopName: nullStrToAny(stopName), lines: map[string]struct{}{}}
			sc.stopAggs[stopName] = sa
		}
		sa.agg.addRow(delay, onTime, early, late, severe, true)
		if lineCode.Valid {
			sa.lines[lineCode.String] = struct{}{}
		}

		if ts < effectiveEndTs && hourKey != "" && hourKey != lastActiveHourKey {
			sc.activeFeedHourKeys[hourKey] = struct{}{}
			lastActiveHourKey = hourKey
		}
		return nil
	}

	scope := rowScope{since: startTs, until: endTs, untilOpen: true}
	if useVisits {
		scope.where = mataroVisitsScopeSQL
		err = r.eachVisit(visitScan{rowScope: scope}, func(v *visitRow) error {
			if x.visit(v) {
				return nil
			}
			return add(v.kind.lineCode, v.kind.stopName, v.lastTs, v.delay)
		})
	} else {
		scope.where = mataroScopeSQL
		err = r.eachDelay(delayScan{rowScope: scope}, func(d *delayRow) error {
			if x.delay(d) {
				return nil
			}
			return add(d.kind.lineCode, d.kind.stopName, d.ts, d.delay)
		})
	}
	if err != nil {
		return nil, err
	}
	return sc, nil
}

func (h *HistoryDB) monthlyReportCtx(ctx context.Context, monthStr any) (*Obj, error) {
	mr := getMadridMonthRange(monthStr)
	startTs, endTs := mr.StartTs, mr.EndTs
	rdr, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, err
	}
	defer rdr.close()
	now := float64(nowMs())
	effectiveEndTs := math.Min(now, endTs)
	var useVisits bool
	var basis string
	var scan *monthlyScan
	if err := rdr.withDeferredTx(func() error {
		var err error
		if useVisits, err = rdr.hasVisits(rowScope{since: startTs, until: effectiveEndTs, untilOpen: true, where: mataroVisitsScopeSQL}); err != nil {
			return err
		}
		basis = "delay_logs"
		if useVisits {
			basis = "stop_visits"
		}
		idx, err := rdr.prepareRelinkIndex(serviceFilterOpts{since: startTs, until: effectiveEndTs})
		if err != nil {
			return err
		}
		scan, err = rdr.scanMonthlyReport(startTs, effectiveEndTs, effectiveEndTs, useVisits, idx)
		return err
	}); err != nil {
		return nil, err
	}
	overall := scan.overall
	monitoredLines := scan.monitoredLines
	lineAggs := scan.lineAggs
	stopAggs := scan.stopAggs
	activeFeedHourKeys := scan.activeFeedHourKeys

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

	hourList := make([]*monthlyHourAgg, 0, 24)
	for _, ha := range scan.hourAggs {
		if ha != nil {
			hourList = append(hourList, ha)
		}
	}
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
	methodology := "Aquest informe el fa Arribo!, un projecte independent: no és un document oficial de l'Ajuntament ni de l'operador. Es basa en el retard que el sistema de l'operador (Avanza, canal SIRI) envia per a cada bus, llegit cada 20 segons. " + unitText + " Criteris de puntualitat: avançat (retard < -1 min, no puntual perquè qui arriba a l'hora fixada perd el bus), puntual (-1 a +3 min), retardat (> 3 min) i retard greu (>= 5 min). Queden fora els registres fora de l'horari publicat de cada línia, els de 10 min o més a la primera mitja hora de servei de la línia (un bus que comença torn assignat a una expedició anterior) i els trams en què el retard es mesurava contra una expedició que el bus no feia (reassignacions del SAE, tornades sense servei i salts de retard impossibles). Les parades més afectades requereixen un mínim de 50 passos al mes. La cobertura de dades és la proporció d'hores amb servei publicat, segons l'horari de cada dia, en què s'ha rebut alguna dada."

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

type csvExportSpec struct {
	methodName string
	header     string
	src        csvSource
	formatRow  func(b *strings.Builder, row *csvLine)
}

func (h *HistoryDB) exportCsvTableCtx(ctx context.Context, spec csvExportSpec, hoursBack, page, pageSize any, raw ...any) (*Obj, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if isUndef(hoursBack) {
		hoursBack = 48.0
	}
	rawMode := len(raw) > 0 && truthy(raw[0])
	pageNum, limit, offset := csvPaging(page, pageSize)
	if !h.ensureOpen() {
		return O("csv", spec.header, "total", 0.0, "page", pageNum, "totalPages", 1.0, "error", "History database unavailable"), nil
	}
	res, err := func() (*Obj, error) {
		// A raw export lists everything since the cutoff; it is counted anew
		// for every page.
		counts := &csvRowCounts{byHour: map[int64]int{}}
		scope := rowScope{since: float64(nowMs()) - jsNumber(hoursBack)*3600*1000, until: math.Inf(1)}
		var idx *anomalyIndex
		if !rawMode {
			snap, t, err := h.getCsvFilterSnapshotCtx(ctx, jsNumber(hoursBack), spec.src)
			if err != nil {
				return nil, err
			}
			if pageNum > 1 {
				h.holdCsvSnap(snap)
				defer h.holdCsvSnap(snap) // reading it may have taken long
			}
			counts, idx = t, snap.idx
			scope = rowScope{since: snap.cutoff, until: snap.until, maxID: t.maxID}
		}
		rdr, err := h.acquireReaderCtx(ctx)
		if err != nil {
			return nil, err
		}
		defer rdr.close()
		var b strings.Builder
		b.WriteString(spec.header)
		if err := rdr.withDeferredTx(func() error {
			var x *rowExcluder
			if rawMode {
				if err := rdr.countCsvRowsIn(spec.src, scope, nil, counts); err != nil {
					return err
				}
			} else {
				var err error
				if x, err = rdr.newRowExcluder(idx); err != nil {
					return err
				}
			}
			rows, err := rdr.readCsvPage(spec.src, scope, x, counts, limit, offset)
			if err != nil {
				return err
			}
			for i := range rows {
				spec.formatRow(&b, &rows[i])
			}
			return nil
		}); err != nil {
			return nil, err
		}
		totalPages := math.Max(1, math.Ceil(counts.total/limit))
		return O("csv", b.String(), "total", counts.total, "page", pageNum, "totalPages", totalPages), nil
	}()
	if err != nil {
		if isCtxErr(err) {
			return nil, err
		}
		log.Printf("[HistoryDB] %s error: %s", spec.methodName, err.Error())
		return O("csv", "", "total", 0.0, "page", pageNum, "totalPages", 1.0, "error", "CSV export query failed"), nil
	}
	return res, nil
}

func (h *HistoryDB) exportDelayLogsCsv(hoursBack, page, pageSize any, raw ...any) *Obj {
	res, _ := h.exportDelayLogsCsvCtx(context.Background(), hoursBack, page, pageSize, raw...)
	return res
}

func (h *HistoryDB) exportDelayLogsCsvCtx(ctx context.Context, hoursBack, page, pageSize any, raw ...any) (*Obj, error) {
	return h.exportCsvTableCtx(ctx, csvExportSpec{
		methodName: "exportDelayLogsCsv",
		header:     delayLogsCsvHeader,
		src:        delaysCsvSource,
		formatRow: func(b *strings.Builder, row *csvLine) {
			k := row.delay.kind
			writeCsvStart(b, row, k.lineCode.String, k.directionAny)
			b.WriteString(csvClean(k.agencyAny) + `","` + csvClean(k.stopNameAny) + `",` + numToString(row.delay.delay) + `,"`)
			b.WriteString(row.scheduled.str().String)
			b.WriteString(`","`)
			b.WriteString(row.actual.str().String)
			b.WriteString(`",` + csvQuotedSrc(k.timesSource.String) + `,` + jsString(numScanToAny(k.isRealtime)) + "\n")
		},
	}, hoursBack, page, pageSize, raw...)
}

func (h *HistoryDB) exportStopVisitsCsv(hoursBack, page, pageSize any, raw ...any) *Obj {
	res, _ := h.exportStopVisitsCsvCtx(context.Background(), hoursBack, page, pageSize, raw...)
	return res
}

func (h *HistoryDB) exportStopVisitsCsvCtx(ctx context.Context, hoursBack, page, pageSize any, raw ...any) (*Obj, error) {
	return h.exportCsvTableCtx(ctx, csvExportSpec{
		methodName: "exportStopVisitsCsv",
		header:     stopVisitsCsvHeader,
		src:        visitsCsvSource,
		formatRow: func(b *strings.Builder, row *csvLine) {
			v, k := &row.visit, row.visit.kind
			measured, confirmed, source := "", "", "live"
			if k.measuredMethod.String == "operator_trip" && v.measured.valid {
				measured = numToString(v.measured.f)
			}
			if k.tripAgrees.valid && (k.tripAgrees.f == 1 || k.tripAgrees.f == 0) {
				confirmed = numToString(k.tripAgrees.f)
			}
			if k.source.String != "" {
				source = k.source.String
			}
			writeCsvStart(b, row, k.lineCode.String, nullStrToAny(k.direction))
			b.WriteString(csvClean(k.stopName.String) + `",` + numToString(v.delay) + `,"` + measured + `",` + numToString(v.samples) + `,"`)
			b.WriteString(row.scheduled.str().String)
			b.WriteString(`","`)
			b.WriteString(row.actual.str().String)
			b.WriteString(`",` + csvQuotedSrc(k.timesSource.String) + `,` + jsString(numScanToAny(k.isRealtime)) +
				`,"` + source + `","` + confirmed + "\"\n")
		},
	}, hoursBack, page, pageSize, raw...)
}

// writeCsvStart writes the columns both exports begin with, up to the quote
// that opens the next one.
func writeCsvStart(b *strings.Builder, row *csvLine, lineCode string, direction any) {
	date, _ := madridDatetimeAny(row.ts)
	b.WriteString(`"` + date + `","` + csvClean(row.vehicleID) + `","` + lineCode + `","` + csvClean(direction) + `","`)
}

var delaysCsvSource = csvSource{table: "delays", newer: func(a, b *csvLine) bool {
	if la, lb := a.delay.kind.lineCode.String, b.delay.kind.lineCode.String; la != lb {
		return la > lb
	}
	return a.id > b.id
}, each: func(r *dbReader, sc rowScope, x *rowExcluder, details bool, fn func(*csvLine)) error {
	sc.where = mataroScopeSQL
	var row csvLine
	return r.eachDelay(delayScan{rowScope: sc, withTimes: details}, func(d *delayRow) error {
		if x != nil && x.delay(d) {
			return nil
		}
		row.id, row.ts = d.id, d.ts
		if details {
			row.delay, row.vehicleID, row.scheduled, row.actual = *d, d.vehicleID, d.scheduled, d.actual
		}
		fn(&row)
		return nil
	})
}}

var visitsCsvSource = csvSource{table: "visits", newer: func(a, b *csvLine) bool { return a.id > b.id }, each: func(r *dbReader, sc rowScope, x *rowExcluder, details bool, fn func(*csvLine)) error {
	sc.where = mataroVisitsScopeSQL
	var row csvLine
	return r.eachVisit(visitScan{rowScope: sc, withDetails: details}, func(v *visitRow) error {
		if x != nil && x.visit(v) {
			return nil
		}
		row.id, row.ts = v.id, v.lastTs
		if details {
			row.visit, row.vehicleID, row.scheduled, row.actual = *v, v.vehicleID, v.scheduled, v.actual
		}
		fn(&row)
		return nil
	})
}}
