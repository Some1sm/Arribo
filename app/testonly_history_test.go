package main

// What only the tests of the history use: short ways to call it, and the
// queries of before the stored totals, against which those are checked.

import (
	"arribo/internal/sqlitec"
	"context"
	"database/sql"
	"log"
	"math"
	"strings"
)

func (f *FlightRecorder) setHistoryGateway(fn func(op string, args *Obj) (any, error)) {
	f.gateway = fn
	f.gatewayCtx = nil
}

func (h *HistoryDB) getVehicleTrail(vehicleID any, minutesBack float64) []any {
	res, _ := h.getVehicleTrailCtx(context.Background(), vehicleID, minutesBack)
	if res == nil {
		return []any{}
	}
	return res
}

func (h *HistoryDB) close() {
	h.closeWithContext(context.Background())
}

func (h *HistoryDB) getGpsGapsByIds(ids any) ([]*Obj, error) {
	return h.getGpsGapsByIdsCtx(context.Background(), ids)
}

func (h *HistoryDB) getGpsGapHotspots(o gapOpts) *Obj {
	res, _ := h.getGpsGapHotspotsCtx(context.Background(), o)
	return res
}

func (h *HistoryDB) getGpsGapPasses(ids any, days any, now float64) *Obj {
	res, _ := h.getGpsGapPassesCtx(context.Background(), ids, days, now)
	return res
}

func (h *HistoryDB) getLineDelayStats(lineCode, hoursBack, lineID any) *Obj {
	res, _ := h.getLineDelayStatsCtx(context.Background(), lineCode, hoursBack, lineID)
	return res
}

func (h *HistoryDB) snapshotTrail(vehicleID any, from, to float64) []*Obj {
	return h.snapshotTrailCtx(context.Background(), vehicleID, from, to)
}

func (h *HistoryDB) journalismReport(hoursBack any, catalog []any) (*Obj, error) {
	return h.journalismReportCtx(context.Background(), hoursBack, catalog)
}

func (h *HistoryDB) monthlyReport(monthStr any) (*Obj, error) {
	return h.monthlyReportCtx(context.Background(), monthStr)
}

func (h *HistoryDB) delayIncidents(lineCode, hours, limit, minDelay any) (*Obj, error) {
	return h.delayIncidentsCtx(context.Background(), lineCode, hours, limit, minDelay)
}

func (h *HistoryDB) getOrComputeCsvPhantomSnapshot(hoursBack float64) (*csvPhantomSnapshot, error) {
	return h.getOrComputeCsvPhantomSnapshotCtx(context.Background(), hoursBack)
}

func (h *HistoryDB) getCsvFilterSnapshot(hoursBack float64, src csvSource) (*csvPhantomSnapshot, *csvRowCounts, error) {
	return h.getCsvFilterSnapshotCtx(context.Background(), hoursBack, src)
}

func (h *HistoryDB) signalEvidence(vehicleID, fromTs, toTs any) *Obj {
	return h.signalEvidenceCtx(context.Background(), vehicleID, fromTs, toTs)
}

func emptyDataQuality() *Obj {
	return O("totalRawRows", 0.0, "distinctEpisodes", 0.0, "episodeGapMinutes", float64(episodeGapMs)/60000, "episodesNote", "",
		"rowsWithoutVehicleId", 0.0, "rowsWithoutProvenance", 0.0, "feedTailCap", "")
}

func (a *delayDataQualityAcc) add(lineCode, stopName, vehicleID sql.NullString, ts float64, scheduledTime, actualTime sql.NullString) {
	a.totalRawRows++
	if vehicleID.String == "" {
		a.rowsWithoutVehicleId++
	}
	if scheduledTime.String == "" || actualTime.String == "" {
		a.rowsWithoutProvenance++
	}
	spans := a.spansOf(lineCode, stopName, vehicleID)
	*spans = insertEpisodeSample(*spans, ts)
}

type hookedSQLQueryer struct {
	h  *HistoryDB
	qr sqlQueryer
}

func (q hookedSQLQueryer) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	q.h.fireQueryHooks(query)
	return q.qr.QueryContext(ctx, query, args...)
}

func (r *dbReader) delayDataQuality(hours, lineCode, minDelay any) *Obj {
	ctx, cancel := r.stmtContext()
	defer cancel()
	return delayDataQualityOn(ctx, hookedSQLQueryer{h: r.h, qr: r.conn}, hours, lineCode, minDelay)
}

func delayDataQualityOn(ctx context.Context, qr sqlQueryer, hours, lineCode, minDelay any) *Obj {
	res, err := func() (*Obj, error) {
		cutoff := float64(nowMs()) - math.Max(1, math.Min(720, orF(jsNumber(hours), 168)))*3600*1000
		minDelayNum := math.Max(1, orF(jsNumber(minDelay), 5))
		cleanCode := jsTrim(jsUpper(jsString(or(lineCode, ""))))
		isAll := cleanCode == "" || cleanCode == "ALL" || cleanCode == "TOTES"
		codeWithL := cleanCode
		if !strings.HasPrefix(cleanCode, "L") {
			codeWithL = "L" + cleanCode
		}
		codeWithoutL := reLeadingUpperL.ReplaceAllLiteralString(cleanCode, "")
		wh := "timestamp >= ? AND " + validDelaySQL + " AND delay_mins >= ?"
		wp := []any{cutoff, minDelayNum}
		if !isAll {
			wh += mataroAgencySQL + " AND line_code IN (?, ?)"
			wp = append(wp, codeWithL, codeWithoutL)
		}
		wh = appendMataroScope(wh, isAll)
		q := `SELECT line_code, stop_name, vehicle_id, timestamp, scheduled_time, actual_time FROM delay_logs WHERE ` + wh
		b, err := bindArgs(wp)
		if err != nil {
			return nil, err
		}
		stmtCtx, cancel := deriveStmtContext(ctx, nil, historyDBQueryTimeout)
		defer cancel()
		rows, err := qr.QueryContext(stmtCtx, q, b...)
		if err != nil {
			return nil, normalizeCtxErr(stmtCtx, err)
		}
		defer rows.Close()
		var (
			acc                                                      delayDataQualityAcc
			lineCodeNS, stopNameNS, vehNS, schedTimeNS, actualTimeNS sql.NullString
			tsVal                                                    numScan
		)
		for rows.Next() {
			if err := rows.Scan(&lineCodeNS, &stopNameNS, &vehNS, &tsVal, &schedTimeNS, &actualTimeNS); err != nil {
				return nil, normalizeCtxErr(stmtCtx, err)
			}
			acc.add(lineCodeNS, stopNameNS, vehNS, tsVal.f, schedTimeNS, actualTimeNS)
		}
		if err := rows.Err(); err != nil {
			return nil, normalizeCtxErr(stmtCtx, err)
		}
		return acc.build(), nil
	}()
	if err != nil {
		return emptyDataQuality()
	}
	return res
}

func (h *HistoryDB) getDelayIncidents(opts *Obj) *Obj {
	res, _ := h.getDelayIncidentsCtx(context.Background(), opts)
	return res
}

func (h *HistoryDB) inspectDelayIncident(opts *Obj) *Obj {
	res, _ := h.inspectDelayIncidentCtx(context.Background(), opts)
	return res
}

type lineDelayStatsRawSpec struct {
	src              string
	totalSamplesExpr string
	table            string
	filterCol        string
	tsCol            string
	extraFilter      string
}

func lineDelayStatsRawQuery(spec lineDelayStatsRawSpec, values []string, cutoff, until float64) (string, []any) {
	sql := `
        SELECT
          '` + spec.src + `' as src,
          COUNT(*) as totalVisits,
          ` + spec.totalSamplesExpr + ` as totalSamples,
          AVG(delay_mins) as avgDelayMins,
          MAX(delay_mins) as maxDelayMins,
          SUM(CASE WHEN ` + onTimeSQL + ` THEN 1 ELSE 0 END) as onTimeCount,
          SUM(CASE WHEN ` + earlySQL + ` THEN 1 ELSE 0 END) as earlyCount,
          SUM(CASE WHEN ` + lateSQL + ` THEN 1 ELSE 0 END) as lateCount,
          SUM(CASE WHEN delay_mins > 3 AND delay_mins < 5 THEN 1 ELSE 0 END) as moderateLateCount,
          SUM(CASE WHEN ` + severeLateSQL + ` THEN 1 ELSE 0 END) as severeLateCount,
          0 as legacyHours
        FROM ` + spec.table + `
        WHERE ` + spec.filterCol + ` IN (` + sqlPlaceholders(len(values)) + `) AND ` + spec.tsCol + ` >= ? AND ` + spec.tsCol + ` <= ? AND ` + validDelaySQL + spec.extraFilter + `
        HAVING COUNT(*) > 0`
	args := append(stringsToAny(values), cutoff, until)
	return sql, args
}

func lineDelayStatsStopVisitsQuery(codes []string, cutoff, until float64, serviceVisits string) (string, []any) {
	return lineDelayStatsRawQuery(lineDelayStatsRawSpec{
		src:              "stop_visits",
		totalSamplesExpr: "SUM(sample_count)",
		table:            "stop_visits",
		filterCol:        "line_code",
		tsCol:            "last_ts",
		extraFilter:      mataroAgencySQL + serviceVisits,
	}, codes, cutoff, until)
}

func lineDelayStatsDelayLogsByCodeQuery(codes []string, cutoff, until float64, serviceLogs string) (string, []any) {
	return lineDelayStatsRawQuery(lineDelayStatsRawSpec{
		src:              "delay_logs",
		totalSamplesExpr: "COUNT(*)",
		table:            "delay_logs",
		filterCol:        "line_code",
		tsCol:            "timestamp",
		extraFilter:      mataroAgencySQL + serviceLogs,
	}, codes, cutoff, until)
}

func lineDelayStatsDelayLogsByIDQuery(ids []string, cutoff, until float64, serviceLogs string) (string, []any) {
	return lineDelayStatsRawQuery(lineDelayStatsRawSpec{
		src:              "delay_logs",
		totalSamplesExpr: "COUNT(*)",
		table:            "delay_logs",
		filterCol:        "line_id",
		tsCol:            "timestamp",
		extraFilter:      mataroAgencySQL + serviceLogs,
	}, ids, cutoff, until)
}

func (h *HistoryDB) checkpointTruncateLocked() bool {
	return h.checkpointTruncateLockedCtx(context.Background())
}

func (h *HistoryDB) getMonthlyReport(monthStr any, allLinesCatalog any) *Obj {
	res, _ := h.getMonthlyReportCtx(context.Background(), monthStr, allLinesCatalog)
	return res
}

func (h *HistoryDB) exportDelayLogsCsv(hoursBack, page, pageSize any, raw ...any) *Obj {
	res, _ := h.exportDelayLogsCsvCtx(context.Background(), hoursBack, page, pageSize, raw...)
	return res
}

func (h *HistoryDB) exportStopVisitsCsv(hoursBack, page, pageSize any, raw ...any) *Obj {
	res, _ := h.exportStopVisitsCsvCtx(context.Background(), hoursBack, page, pageSize, raw...)
	return res
}

func (h *HistoryDB) railRollupLastID() (float64, error) {
	p, err := h.get("SELECT last_id FROM rail_rollup_progress WHERE singleton = 1")
	if err != nil || p == nil {
		return 0, err
	}
	return jsNumber(p.Get("last_id")), nil
}

func (h *HistoryDB) railStationHourlyLastID() (float64, error) {
	p, err := h.get("SELECT last_id FROM rail_station_hourly_progress WHERE singleton = 1")
	if err != nil || p == nil {
		return 0, err
	}
	return jsNumber(p.Get("last_id")), nil
}

func (h *HistoryDB) railTripRollupLastID() (float64, error) {
	p, err := h.get("SELECT last_id FROM rail_trip_rollup_progress WHERE singleton = 1")
	if err != nil || p == nil {
		return 0, err
	}
	return jsNumber(p.Get("last_id")), nil
}

func (h *HistoryDB) stopVisitsMaxID() (float64, error) {
	r, err := h.get("SELECT COALESCE(MAX(id), 0) AS id FROM visits")
	if err != nil || r == nil {
		return 0, err
	}
	return jsNumber(r.Get("id")), nil
}

func (h *HistoryDB) getOperatorReport(hours float64, feeds map[string]*Obj) (*Obj, error) {
	return h.getOperatorReportCtx(context.Background(), hours, feeds)
}

func (h *HistoryDB) getOperatorLineReport(agencyID, line string, hours float64) (*Obj, error) {
	return h.getOperatorLineReportCtx(context.Background(), agencyID, line, hours)
}

func (h *HistoryDB) getRailLineStats(agencyID, line string, hours float64) (*Obj, error) {
	return h.getRailLineStatsCtx(context.Background(), agencyID, line, hours)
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
	return r.findTripRelinksDBWith(sc, candidates, cache, nil)
}

func (r *dbReader) findTripRelinksDBWith(sc lineScope, candidates []*Obj, cache *vehicleSampleCache, stopIndex StopIndexFn) ([]*Obj, error) {
	var drops []relinkDropCand
	if candidates == nil {
		var err error
		drops, err = r.scanTripRelinkCandidates(sc)
		if err != nil {
			return nil, err
		}
	} else {
		drops = make([]relinkDropCand, len(candidates))
		for i, d := range candidates {
			drops[i] = relinkDropCand{
				vehicleID: jsString(d.Get("vehicleId")),
				timestamp: jsNumber(d.Get("timestamp")),
			}
		}
	}
	relinks := []*Obj{}
	if len(drops) == 0 {
		return relinks, nil
	}
	if cache == nil {
		ws := make([]vehicleTimeWindow, 0, len(drops))
		for _, d := range drops {
			ws = append(ws, vehicleTimeWindow{vehicleID: d.vehicleID, fromTs: d.timestamp - 3*3600*1000, toTs: d.timestamp})
		}
		var err error
		cache, err = r.loadVehicleSampleCache(ws, false)
		if err != nil {
			return nil, err
		}
	}
	if stopIndex == nil {
		stopIndex = scheduleStopIndex()
	}
	for _, d := range drops {
		rows, err := cache.sliceSamples(r, d.vehicleID, d.timestamp-3*3600*1000, d.timestamp, false)
		if err != nil {
			return nil, err
		}
		if rl := relinkAt(rows, stopIndex, d.timestamp); rl != nil {
			relinks = append(relinks, rl)
		}
	}
	return relinks, nil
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
	return r.findDeadheadReturnsDBWith(sc, candidates, cache, nil)
}

func (r *dbReader) findDeadheadReturnsDBWith(sc lineScope, candidates []*Obj, cache *vehicleSampleCache, stopIndex StopIndexFn) ([]*Obj, error) {
	var pairs []deadheadPair
	if candidates == nil {
		changes, err := r.scanDeadheadReturnCandidates(sc)
		if err != nil {
			return nil, err
		}
		if len(changes) < 2 {
			return []*Obj{}, nil
		}
		pairs = qualifyingDeadheadPairsTyped(changes, scheduleTripMinutes)
	} else {
		if len(candidates) < 2 {
			return []*Obj{}, nil
		}
		pairs = qualifyingDeadheadPairs(candidates)
	}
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
	if stopIndex == nil {
		stopIndex = scheduleStopIndex()
	}
	found := make([][]*Obj, len(pairs))
	for i, p := range pairs {
		rows, err := cache.sliceSamples(r, p.vehicleID, p.fromTs, p.toTs, true)
		if err != nil {
			return nil, err
		}
		found[i] = deadheadsAt(rows, stopIndex, scheduleTripMinutes, p.outTs)
	}
	return joinDeadheads(found), nil
}

func (r *dbReader) findDelayJumpsDBWithCache(sc lineScope, candidates []*Obj, cache *vehicleSampleCache) ([]*Obj, error) {
	var rises []delayJumpRiseCand
	if candidates == nil {
		var err error
		rises, err = r.scanDelayJumpCandidates(sc)
		if err != nil {
			return nil, err
		}
	} else {
		rises = make([]delayJumpRiseCand, len(candidates))
		for i, row := range candidates {
			rises[i] = delayJumpRiseCand{
				vehicleID: jsString(row.Get("vehicleId")),
				prevTs:    jsNumber(row.Get("prevTs")),
			}
		}
	}
	if len(rises) == 0 {
		return []*Obj{}, nil
	}
	if cache == nil {
		ws := make([]vehicleTimeWindow, 0, len(rises))
		for _, row := range rises {
			ws = append(ws, vehicleTimeWindow{vehicleID: row.vehicleID, fromTs: row.prevTs, toTs: math.Min(sc.until, row.prevTs+3*3600*1000)})
		}
		var err error
		cache, err = r.loadVehicleSampleCache(ws, false)
		if err != nil {
			return nil, err
		}
	}
	found := make([][]*Obj, len(rises))
	for i, row := range rises {
		rows, err := cache.sliceSamples(r, row.vehicleID, row.prevTs, math.Min(sc.until, row.prevTs+3*3600*1000), false)
		if err != nil {
			return nil, err
		}
		found[i] = findDelayJumpsSamples(rows)
	}
	return joinDelayJumps(found), nil
}

func (r *dbReader) findBackwardLegsDB(sc lineScope) ([]*Obj, error) {
	scan := sc.phantomScan()
	scan.minDelay, scan.hasMinDelay = backMinDelayMins, true
	scanner := newBackwardLegScanner(scheduleStopIndex())
	if err := r.eachDelay(scan, func(d *delayRow) error {
		scanner.add(d.vehicleID, d.kind.lineUpper, d.kind.direction.String, d.kind.stopName.String, d.ts, d.delay)
		return nil
	}); err != nil {
		return nil, err
	}
	backs, hitCap := scanner.finish()
	if hitCap {
		log.Printf("[HistoryDB] findBackwardLegsDB hit row cap %d", backwardLegRowCap)
	}
	return backs, nil
}

func (rdr *dbReader) loadVehicleSampleCache(windows []vehicleTimeWindow, needSchedTime bool) (*vehicleSampleCache, error) {
	return rdr.loadVehicleSampleCacheWithCap(windows, needSchedTime, phantomCacheMaxTotalRows)
}

func (rdr *dbReader) loadVehicleSampleCacheWithCap(windows []vehicleTimeWindow, needSchedTime bool, maxTotalRows int) (*vehicleSampleCache, error) {
	return rdr.loadVehicleRanges(mergeVehicleWindows(windows), needSchedTime, maxTotalRows)
}

func (c *vehicleSampleCache) slice(rdr *dbReader, vehicleID string, fromTs, toTs float64, needSchedTime bool) ([]*Obj, error) {
	samples, err := c.sliceSamples(rdr, vehicleID, fromTs, toTs, needSchedTime)
	if err != nil {
		return nil, err
	}
	out := make([]*Obj, len(samples))
	for k, s := range samples {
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

func (c trafficContext) obj() *Obj {
	return O("tag", c.Tag, "isSchoolHour", c.IsSchoolHour, "isPeak", c.IsPeak, "icon", c.Icon, "isDepot", c.IsDepot)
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

func (r *dbReader) execInts(q string, values []int64) error {
	r.h.fireQueryHooks(q)
	ctx, cancel := r.stmtContext()
	defer cancel()
	return normalizeCtxErr(ctx, withDriverConn(r.conn, func(c *sqlitec.Conn) error { return c.ExecInts(ctx, q, values) }))
}

func (s lineScope) args(extra ...any) []any {
	out := []any{s.since, s.until}
	out = append(out, s.lineParams...)
	return append(out, extra...)
}

type relinkDropCand struct {
	vehicleID string
	timestamp float64
}

type delayJumpRiseCand struct {
	vehicleID string
	prevTs    float64
}

func (r *dbReader) scanTripRelinkCandidates(sc lineScope) ([]relinkDropCand, error) {
	rows, cancel, err := r.queryRows(`
      SELECT vehicleId, timestamp FROM (`+delayLogsLagSubquerySQL(sc.lineWhereSQL)+`
      )
      WHERE prevDelay - delayMins >= ? AND timestamp - prevTs <= ?
        AND lineCode = prevLine AND direction <> '' AND direction = prevDirection
      ORDER BY vehicleId, timestamp
    `, sc.args(relinkDropMins, relinkWindowMs)...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		out   []relinkDropCand
		vehNS sql.NullString
		tsVal numScan
	)
	for rows.Next() {
		if err := rows.Scan(&vehNS, &tsVal); err != nil {
			return nil, err
		}
		out = append(out, relinkDropCand{vehicleID: vehNS.String, timestamp: tsVal.f})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *dbReader) scanDeadheadReturnCandidates(sc lineScope) ([]deadheadChangeCand, error) {
	rows, cancel, err := r.queryRows(`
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
	defer cancel()
	defer rows.Close()

	var (
		out                 []deadheadChangeCand
		vehNS, lineNS, dirS sql.NullString
		tsVal               numScan
	)
	for rows.Next() {
		if err := rows.Scan(&vehNS, &lineNS, &dirS, &tsVal); err != nil {
			return nil, err
		}
		out = append(out, deadheadChangeCand{
			vehicleID: vehNS.String,
			lineCode:  lineNS.String,
			direction: dirS.String,
			timestamp: tsVal.f,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *dbReader) scanDelayJumpCandidates(sc lineScope) ([]delayJumpRiseCand, error) {
	rows, cancel, err := r.queryRows(`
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
	defer cancel()
	defer rows.Close()

	var (
		out      []delayJumpRiseCand
		vehNS    sql.NullString
		prevTsNs numScan
	)
	for rows.Next() {
		if err := rows.Scan(&vehNS, &prevTsNs); err != nil {
			return nil, err
		}
		out = append(out, delayJumpRiseCand{vehicleID: vehNS.String, prevTs: prevTsNs.f})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// isVisitRowExcluded mirrors populateExcludedTable for a single stop_visits row
// scanned into sql.NullString/numScan values.
func isVisitRowExcluded(idx *anomalyIndex, vehicleID, lineCode, stopName sql.NullString, firstTs, lastTs, delay numScan) bool {
	if vehicleID.Valid && lineCode.Valid && firstTs.valid {
		if idx.hasOverlapping(vehicleID.String, lineCode.String, firstTs.f, lastTs.f) {
			return true
		}
	}
	var lineCodeAny any
	if lineCode.Valid {
		lineCodeAny = lineCode.String
	}
	return isTelemetryAnomalyValues(lastTs.valid && truthyNum(lastTs.f), lastTs.f, delay.f, stopName.String, lineCodeAny)
}

func (h *HistoryDB) acquireReader() (*dbReader, error) {
	return h.acquireReaderCtx(context.Background())
}

func (r *dbReader) run(q string, args ...any) (runResult, error) {
	r.h.fireQueryHooks(q)
	ctx, cancel := r.stmtContext()
	defer cancel()
	return runOn(ctx, r.conn, q, args...)
}

func (h *HistoryDB) get(q string, args ...any) (*Obj, error) {
	return h.getCtx(context.Background(), q, args...)
}

func (h *HistoryDB) getNetworkReport(hours float64, feeds map[string]*Obj, sched map[string][]int) (*Obj, error) {
	return h.getNetworkReportCtx(context.Background(), hours, feeds, sched)
}

func (h *HistoryDB) foldRailChunk(in, cols string, from, to float64, includeStationHourly bool) error {
	return h.foldRailChunkOpts(in, cols, from, to, includeStationHourly, includeStationHourly)
}

func (h *HistoryDB) getRailHistory(agencyID, line string, days float64) (*Obj, error) {
	return h.getRailHistoryCtx(context.Background(), agencyID, line, days)
}

// newReportEntry serializes v (a JSON object) as JSON.stringify would.
func newReportEntry(v any) *reportEntry {
	e, err := reportEntryFromJSON(toJSON(v))
	if err != nil {
		return nil
	}
	return e
}
