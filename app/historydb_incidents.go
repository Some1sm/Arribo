package main

// Port of src/historyDb.js: getDelayIncidents, _buildVehicleTrajectory,
// _signalEvidence, _buildEdgeCases, _snapshotTrail, _delayDataQuality.

import (
	"container/heap"
	"context"
	"database/sql"
	"math"
	"regexp"
	"sort"
	"strings"
)

var reLeadingLi = regexp.MustCompile(`(?i)^l`)

// incidentSevereDelayMin is the minute threshold separating commercial delays
// (< threshold) from investigation-worthy severe delays (>= threshold).
const incidentSevereDelayMin = 25

// stopDistanceAny is _getStopDistance with JS falsy checks on the inputs.
func (h *HistoryDB) stopDistanceAny(a, b any) any {
	if !truthy(a) || !truthy(b) {
		return nil
	}
	return h.stopDistance(jsString(a), jsString(b))
}

// includesAny is Array.prototype.includes (SameValueZero).
func includesAny(list []any, v any) bool {
	for _, x := range list {
		if strictEq(x, v) {
			return true
		}
		if a, ok := x.(float64); ok {
			if b, ok := v.(float64); ok && math.IsNaN(a) && math.IsNaN(b) {
				return true
			}
		}
	}
	return false
}

func lastIndexOfAny(list []any, v any) int {
	for i := len(list) - 1; i >= 0; i-- {
		if strictEq(list[i], v) {
			return i
		}
	}
	return -1
}

// andFirst is `(a && a[0])`.
func andFirst(v any) any {
	if !truthy(v) {
		return v
	}
	if arr, ok := v.([]any); ok && len(arr) > 0 {
		return arr[0]
	}
	return Undefined
}

func lenOr0(v any) float64 {
	// (v || []).length
	if !truthy(v) {
		return 0
	}
	switch x := v.(type) {
	case []any:
		return float64(len(x))
	case string:
		return float64(utf16Count(x))
	}
	return math.NaN()
}

func incidentsShell(lineCode, hours, minDelay any, full bool) *Obj {
	summary := O(
		"totalRecordedIncidents", 0.0,
		"rawSamplesOverThreshold", 0.0,
		"listedCommercialEpisodes", 0.0,
		"commercialEpisodeLimit", 0.0,
	)
	if full {
		summary.Set("trajectorySamplesTruncated", false)
	}
	summary.Set("maxDelayMins", nil)
	summary.Set("maxCommercialDelayMins", nil)
	summary.Set("maxDelayIsFromInvestigationTier", false)
	summary.Set("worstStop", "Cap")
	summary.Set("worstStopCount", 0.0)
	summary.Set("worstHour", "--:00")
	summary.Set("worstHourTag", "")
	summary.Set("movingCount", 0.0)
	summary.Set("stationaryCount", 0.0)
	if full {
		summary.Set("maintenanceCount", 0.0)
	}
	summary.Set("movingPct", 0.0)
	if full {
		summary.Set("investigationCount", 0.0)
		summary.Set("tripRelinkEpisodes", 0.0)
		summary.Set("deadheadReturns", 0.0)
		summary.Set("delayJumps", 0.0)
		summary.Set("backwardLegs", 0.0)
	}
	o := O(
		"lineCode", jsUpper(jsString(or(lineCode, "all"))),
		"hoursAnalyzed", orF(jsNumber(hours), 168),
		"minDelayThreshold", orF(jsNumber(minDelay), 5),
		"summary", summary,
	)
	if full {
		o.Set("topIncidents", []any{})
		o.Set("investigationIncidents", []any{})
	} else {
		o.Set("investigationIncidents", []any{})
		o.Set("topIncidents", []any{})
	}
	o.Set("telemetryAnomalies", []any{})
	o.Set("incidentTrips", []any{})
	return o
}

func optOr(opts *Obj, k string, def any) any {
	if opts == nil {
		return def
	}
	if v := opts.Get(k); !isUndef(v) {
		return v
	}
	return def
}

type incTrack struct {
	vehicleID       any
	lineCode        any
	agency          any
	direction       any
	closeReason     any
	firstTs, lastTs float64
	startTime       any
	endTime         any
	hourOfDay       any
	maxDelay        float64
	delaySum        float64
	lastDelay       any
	sampleCount     float64
	stops           []any
	stopProgression []*Obj
	firstStop       any
	lastStop        any
	isDepot         bool

	endReason    any
	endStop      any
	endMomentTs  any
	endDelayMins any
	nextTrip     any
}

// incRow is one clustering sample from an incidentColumns query: the
// values the clustering reads, as the row object would have returned them.
type incRow struct {
	vehicleID, lineCode, agency, stopName, direction any
	delayMins, hourOfDay                             any
	formattedDate                                    sql.NullString
	ts, delay                                        float64
}

const incidentColumns = `
          id,
          vehicle_id as vehicleId,
          line_id as lineId,
          line_code as lineCode,
          agency,
          stop_id as stopId,
          stop_name as stopName,
          direction,
          delay_mins as delayMins,
          is_realtime as isRealTime,
          timestamp,
          madrid_datetime(timestamp) as formattedDate,
          madrid_hour(timestamp) as hourOfDay`

const incidentRawColumns = `
          id,
          vehicle_id,
          line_id,
          line_code,
          agency,
          stop_id,
          stop_name,
          direction,
          delay_mins,
          is_realtime,
          timestamp`

type incidentCand struct {
	id         any
	vehicleID  any
	lineID     any
	lineCode   any
	agency     any
	stopID     any
	stopName   any
	direction  any
	delayMins  any
	isRealTime any
	timestamp  any
	delay      float64
	ts         float64
	seq        int
}

// incidentCandBetter defines the top-K ranking order:
// delay_mins DESC, timestamp DESC, scan order ASC (deterministic tie-breaker).
func incidentCandBetter(a, b incidentCand) bool {
	if a.delay != b.delay {
		return a.delay > b.delay
	}
	if a.ts != b.ts {
		return a.ts > b.ts
	}
	return a.seq < b.seq
}

// incidentTopKHeap is a bounded min-heap keeping the best maxCap candidates
// (the worst retained candidate sits at index 0 for O(1) rejection).
type incidentTopKHeap struct {
	items  []incidentCand
	maxCap int
}

func newIncidentTopKHeap(maxCap int) *incidentTopKHeap {
	return &incidentTopKHeap{maxCap: maxCap}
}

func (h *incidentTopKHeap) Len() int { return len(h.items) }
func (h *incidentTopKHeap) Less(i, j int) bool {
	return incidentCandBetter(h.items[j], h.items[i])
}
func (h *incidentTopKHeap) Swap(i, j int) { h.items[i], h.items[j] = h.items[j], h.items[i] }
func (h *incidentTopKHeap) Push(x any)    { h.items = append(h.items, x.(incidentCand)) }
func (h *incidentTopKHeap) Pop() any {
	n := len(h.items)
	v := h.items[n-1]
	h.items = h.items[:n-1]
	return v
}

func (h *incidentTopKHeap) consider(c incidentCand) {
	if h.maxCap <= 0 {
		return
	}
	if len(h.items) < h.maxCap {
		h.items = append(h.items, c)
		heap.Fix(h, len(h.items)-1)
		return
	}
	if incidentCandBetter(c, h.items[0]) {
		h.items[0] = c
		heap.Fix(h, 0)
	}
}

func (h *incidentTopKHeap) materialize(isAnomaly float64) ([]*Obj, error) {
	if len(h.items) == 0 {
		return []*Obj{}, nil
	}
	sort.Slice(h.items, func(i, j int) bool {
		return incidentCandBetter(h.items[i], h.items[j])
	})
	out := make([]*Obj, len(h.items))
	for i, c := range h.items {
		formattedDate, err := madridDatetimeAny(c.timestamp)
		if err != nil {
			return nil, err
		}
		hourOfDay, err := madridHourAny(c.timestamp)
		if err != nil {
			return nil, err
		}
		out[i] = O(
			"id", c.id,
			"vehicleId", c.vehicleID,
			"lineId", c.lineID,
			"lineCode", c.lineCode,
			"agency", c.agency,
			"stopId", c.stopID,
			"stopName", c.stopName,
			"direction", c.direction,
			"delayMins", c.delayMins,
			"isRealTime", c.isRealTime,
			"timestamp", c.timestamp,
			"formattedDate", formattedDate,
			"hourOfDay", hourOfDay,
			"isAnomaly", isAnomaly,
		)
	}
	return out, nil
}

func (h *HistoryDB) getDelayIncidents(opts *Obj) *Obj {
	res, _ := h.getDelayIncidentsCtx(context.Background(), opts)
	return res
}

func (h *HistoryDB) delayIncidentsCtx(ctx context.Context, lineCode, hours, limit, minDelay any) (*Obj, error) {
	hoursNum := math.Max(1, math.Min(720, orF(jsNumber(hours), 168)))
	limitNum := math.Max(1, math.Min(100, orF(jsNumber(limit), 20)))
	minDelayNum := math.Max(1, orF(jsNumber(minDelay), 5))
	now := float64(nowMs())
	cutoff := now - hoursNum*3600*1000

	cleanCode := jsTrim(jsUpper(jsString(or(lineCode, ""))))
	isAll := cleanCode == "" || cleanCode == "ALL" || cleanCode == "TOTES"
	codeWithL := cleanCode
	if !strings.HasPrefix(cleanCode, "L") {
		codeWithL = "L" + cleanCode
	}
	codeWithoutL := reLeadingUpperL.ReplaceAllLiteralString(cleanCode, "")

	sqlWhere := "timestamp >= ? AND timestamp <= ? AND delay_mins >= ?"
	baseParams := []any{cutoff, now, minDelayNum}
	if !isAll {
		sqlWhere += mataroAgencySQL + " AND line_code IN (?, ?)"
		baseParams = append(baseParams, codeWithL, codeWithoutL)
	}
	sqlWhere = appendMataroScope(sqlWhere, isAll)

	rdr, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, err
	}
	defer rdr.close()

	type stopCountAgg struct {
		stopName any
		key      string
		cnt      float64
	}
	type hourVisitAgg struct {
		hourOfDay string
		visits    float64
		cnt       float64
	}

	var (
		relinks, deadheads, jumps, backs                        []*Obj
		relinkIdx, deadheadIdx, jumpIdx, backIdx, allWindowsIdx *anomalyIndex
		totalVisits                                             float64
		visitStopCounts                                         = map[string]*stopCountAgg{}
		visitHourCounts                                         = map[string]*hourVisitAgg{}
		hasVisits                                               bool
		worstStopRow, worstHourRow                              *Obj
		worstBasis                                              = "samples"
		regularHeap                                             = newIncidentTopKHeap(3000)
		investigationHeap                                       = newIncidentTopKHeap(2000)
		rawAnomalyHeap                                          = newIncidentTopKHeap(2000)
		relinkHeap                                              = newIncidentTopKHeap(2000)
		aggTotalCount                                           float64
		aggMaxDelay                                             float64
		aggHasMaxDelay                                          bool
		aggMaxCommercialDelay                                   float64
		aggHasMaxCommercialDelay                                bool
		aggNonRealtimeCount                                     float64
		fallbackStopCounts                                      map[string]*stopCountAgg
		fallbackHourCounts                                      map[string]float64
		scanSeq                                                 int
		scanErr                                                 error
		clusterRowsDesc                                         []incRow
	)

	if err := rdr.withDeferredTx(func() error {
		sc := lineScope{since: cutoff - phantomLookbackMs, until: now}
		if isAll {
			sc.lineWhereSQL = mataroScopeSQL
		} else {
			sc.lineWhereSQL = mataroAgencySQL + " AND line_code IN (?, ?)"
			sc.lineParams = []any{codeWithL, codeWithoutL}
		}
		ph, err := rdr.findPhantomStretches(sc)
		if err != nil {
			return err
		}
		relinks = filterEpisodesSince(ph.relinks, "staleToTs", cutoff)
		deadheads = filterEpisodesSince(ph.deadheads, "phantomToTs", cutoff)
		jumps = filterEpisodesSince(ph.jumps, "staleToTs", cutoff)
		backs = filterEpisodesSince(ph.backs, "staleToTs", cutoff)
		relinkIdx = newAnomalyIndex(relinks, "staleFromTs", "staleToTs")
		deadheadIdx = newDeadheadIndex(deadheads)
		jumpIdx = newAnomalyIndex(jumps, "staleFromTs", "staleToTs")
		backIdx = newAnomalyIndex(backs, "staleFromTs", "staleToTs")
		allWindowsIdx = newAnomalyIndex(ph.windows, "staleFromTs", "staleToTs")

		visitLineWhere := mataroVisitsScopeSQL
		var visitLineParams []any
		if !isAll {
			visitLineWhere = mataroAgencySQL + " AND line_code IN (?, ?)"
			visitLineParams = []any{codeWithL, codeWithoutL}
		}
		visitServiceWhere := "last_ts >= ? AND last_ts <= ? AND " + validDelaySQL + visitLineWhere

		visitArgs := make([]any, 0, 2+len(visitLineParams))
		visitArgs = append(visitArgs, cutoff, now)
		visitArgs = append(visitArgs, visitLineParams...)
		err = func() error {
			rows, cancel, err := rdr.queryRows(`
              SELECT
                vehicle_id,
                line_code,
                stop_name,
                first_ts,
                last_ts,
                delay_mins
              FROM stop_visits
              WHERE `+visitServiceWhere+`
            `, visitArgs...)
			if err != nil {
				return err
			}
			defer cancel()
			defer rows.Close()

			var (
				hourCache                     madridHourCache
				vehicleID, lineCode, stopName sql.NullString
				firstTs, lastTs, delayVal     numScan
			)
			for rows.Next() {
				if err := rows.Scan(&vehicleID, &lineCode, &stopName, &firstTs, &lastTs, &delayVal); err != nil {
					return err
				}
				if isVisitRowExcluded(allWindowsIdx, vehicleID, lineCode, stopName, firstTs, lastTs, delayVal) {
					continue
				}
				_, hourOfDay, _, lookupErr := hourCache.lookupFloat(lastTs.f, lastTs.valid)
				if lookupErr != nil {
					return lookupErr
				}
				totalVisits++
				var lateCnt float64
				if delayVal.valid && delayVal.f >= minDelayNum {
					lateCnt = 1
					stopNameAny := nullStrToAny(stopName)
					sk := valueKey(stopNameAny)
					sa := visitStopCounts[sk]
					if sa == nil {
						sa = &stopCountAgg{stopName: stopNameAny, key: sk}
						visitStopCounts[sk] = sa
					}
					sa.cnt++
				}
				ha := visitHourCounts[hourOfDay]
				if ha == nil {
					ha = &hourVisitAgg{hourOfDay: hourOfDay}
					visitHourCounts[hourOfDay] = ha
				}
				ha.visits++
				ha.cnt += lateCnt
			}
			return rows.Err()
		}()
		if err != nil {
			return err
		}

		hasVisits = totalVisits > 0
		if !hasVisits {
			fallbackStopCounts = map[string]*stopCountAgg{}
			fallbackHourCounts = map[string]float64{}
		}

		err = func() error {
			rows, cancel, err := rdr.queryRows(`
        SELECT `+incidentRawColumns+`
        FROM delay_logs
        WHERE `+sqlWhere+`
      `, baseParams...)
			if err != nil {
				return err
			}
			defer cancel()
			defer rows.Close()

			var (
				idVal, delayVal, isRtVal, tsVal                                    numScan
				vehNS, lineIDNS, lineCodeNS, agencyNS, stopIDNS, stopNameNS, dirNS sql.NullString
				lastLineNS                                                         sql.NullString
				lastLineAny                                                        any
				lineCacheInit                                                      bool
				hourCache                                                          madridHourCache
			)
			buildCand := func(seq int) incidentCand {
				return incidentCand{
					id: numScanToAny(idVal), vehicleID: nullStrToAny(vehNS), lineID: nullStrToAny(lineIDNS),
					lineCode: lastLineAny, agency: nullStrToAny(agencyNS), stopID: nullStrToAny(stopIDNS),
					stopName: nullStrToAny(stopNameNS), direction: nullStrToAny(dirNS),
					delayMins: numScanToAny(delayVal), isRealTime: numScanToAny(isRtVal),
					timestamp: numScanToAny(tsVal), delay: delayVal.f, ts: tsVal.f, seq: seq,
				}
			}
			for rows.Next() {
				if err := rows.Scan(&idVal, &vehNS, &lineIDNS, &lineCodeNS, &agencyNS, &stopIDNS, &stopNameNS, &dirNS, &delayVal, &isRtVal, &tsVal); err != nil {
					return err
				}
				if !lineCacheInit || lineCodeNS != lastLineNS {
					lastLineNS, lastLineAny, lineCacheInit = lineCodeNS, nullStrToAny(lineCodeNS), true
				}
				delayNum, tsNum := delayVal.f, tsVal.f
				seq := scanSeq
				scanSeq++

				if isTelemetryAnomalyValues(tsVal.valid && truthyNum(tsNum), tsNum, delayNum, stopNameNS.String, lastLineAny) {
					if rawAnomalyHeap.wouldAccept(delayNum, tsNum, seq) {
						rawAnomalyHeap.consider(buildCand(seq))
					}
					continue
				}
				if vehNS.Valid && vehNS.String != "" && allWindowsIdx.hasCovering(vehNS.String, lineCodeNS.String, tsNum) {
					if relinkHeap.wouldAccept(delayNum, tsNum, seq) {
						relinkHeap.consider(buildCand(seq))
					}
					continue
				}

				aggTotalCount++
				if !aggHasMaxDelay || delayNum > aggMaxDelay {
					aggMaxDelay, aggHasMaxDelay = delayNum, true
				}
				if delayNum < incidentSevereDelayMin {
					if !aggHasMaxCommercialDelay || delayNum > aggMaxCommercialDelay {
						aggMaxCommercialDelay, aggHasMaxCommercialDelay = delayNum, true
					}
				}
				if isRtVal.valid && isRtVal.f == 0 {
					aggNonRealtimeCount++
				}
				if !hasVisits {
					sk := "null"
					if stopNameNS.Valid {
						sk = "s" + stopNameNS.String
					}
					sa := fallbackStopCounts[sk]
					if sa == nil {
						sa = &stopCountAgg{stopName: nullStrToAny(stopNameNS), key: sk}
						fallbackStopCounts[sk] = sa
					}
					sa.cnt++
					_, hr, _, herr := hourCache.lookupFloat(tsNum, tsVal.valid)
					if herr != nil {
						scanErr = herr
						break
					}
					fallbackHourCounts[hr]++
				}
				if delayNum < incidentSevereDelayMin {
					if regularHeap.wouldAccept(delayNum, tsNum, seq) {
						regularHeap.consider(buildCand(seq))
					}
				} else if investigationHeap.wouldAccept(delayNum, tsNum, seq) {
					investigationHeap.consider(buildCand(seq))
				}
			}
			return rows.Err()
		}()
		if err != nil {
			return err
		}
		if scanErr != nil {
			return scanErr
		}

		// Up to 30 000 samples feed the clustering; fetch 30 001 so an exact
		// 30 000-row result is not misreported as truncated.
		clusterRowsDesc, err = scanDelayIncidentClusterRows(rdr, sqlWhere, baseParams, scanSeq)
		return err
	}); err != nil {
		return nil, err
	}

	if hasVisits {
		worstBasis = "visits"
		var bestStop *stopCountAgg
		for _, sa := range visitStopCounts {
			if sa.cnt <= 0 {
				continue
			}
			if bestStop == nil || sa.cnt > bestStop.cnt || (sa.cnt == bestStop.cnt && sa.key < bestStop.key) {
				bestStop = sa
			}
		}
		if bestStop != nil {
			worstStopRow = O("stopName", bestStop.stopName, "cnt", bestStop.cnt)
		}
		var bestQualifiedHour, bestAnyHour *hourVisitAgg
		for _, ha := range visitHourCounts {
			if ha.cnt <= 0 {
				continue
			}
			if bestAnyHour == nil || ha.cnt > bestAnyHour.cnt || (ha.cnt == bestAnyHour.cnt && ha.hourOfDay < bestAnyHour.hourOfDay) {
				bestAnyHour = ha
			}
			if ha.visits >= worstHourMinVisits {
				if bestQualifiedHour == nil || ha.cnt > bestQualifiedHour.cnt || (ha.cnt == bestQualifiedHour.cnt && ha.hourOfDay < bestQualifiedHour.hourOfDay) {
					bestQualifiedHour = ha
				}
			}
		}
		chosenHour := bestQualifiedHour
		if chosenHour == nil {
			chosenHour = bestAnyHour
		}
		if chosenHour != nil {
			worstHourRow = O(
				"hourOfDay", chosenHour.hourOfDay,
				"visits", chosenHour.visits,
				"cnt", chosenHour.cnt,
				"latePct", jsRound(chosenHour.cnt/chosenHour.visits*100),
			)
		}
	}

	var maxCommercialAny any
	if aggHasMaxCommercialDelay {
		maxCommercialAny = aggMaxCommercialDelay
	}
	agg := O(
		"totalCount", aggTotalCount,
		"maxDelay", aggMaxDelay,
		"maxCommercialDelay", maxCommercialAny,
		"nonRealtimeCount", aggNonRealtimeCount,
	)

	if !hasVisits {
		var bestStop *stopCountAgg
		for _, sa := range fallbackStopCounts {
			if bestStop == nil || sa.cnt > bestStop.cnt || (sa.cnt == bestStop.cnt && sa.key < bestStop.key) {
				bestStop = sa
			}
		}
		if bestStop != nil {
			worstStopRow = O("stopName", bestStop.stopName, "cnt", bestStop.cnt)
		}
		var bestHour string
		var bestHourCnt float64
		for hr, cnt := range fallbackHourCounts {
			if bestHour == "" || cnt > bestHourCnt || (cnt == bestHourCnt && hr < bestHour) {
				bestHour = hr
				bestHourCnt = cnt
			}
		}
		if bestHour != "" {
			worstHourRow = O("hourOfDay", bestHour, "cnt", bestHourCnt)
		}
	}

	regularCandidates, err := regularHeap.materialize(0.0)
	if err != nil {
		return nil, err
	}
	investigationCandidates, err := investigationHeap.materialize(0.0)
	if err != nil {
		return nil, err
	}
	rawAnomalyRows, err := rawAnomalyHeap.materialize(1.0)
	if err != nil {
		return nil, err
	}
	var allAnomalyCandidates []*Obj
	for _, r := range rawAnomalyRows {
		allAnomalyCandidates = append(allAnomalyCandidates, r.Clone().Spread(getAnomalyContext(r.Get("timestamp"), r.Get("delayMins"), r.Get("stopName"), r.Get("lineCode"))))
	}
	relinkRows, err := relinkHeap.materialize(1.0)
	if err != nil {
		return nil, err
	}
	for _, r := range relinkRows {
		v, l, ts := r.Get("vehicleId"), r.Get("lineCode"), r.Get("timestamp")
		o := r.Clone()
		if dh := deadheadIdx.covering(v, l, ts); dh != nil {
			o.Set("anomalyType", "deadhead_return")
			o.Set("diagnosticBadge", "↩️ Tornada sense servei")
			o.Set("anomalyIcon", "↩️")
			o.Set("deadhead", O("lastServedStop", dh.Get("lastServedStop"), "resumeStop", dh.Get("resumeStop"), "returnMinutes", dh.Get("returnMinutes"), "oppositeTripMinutes", dh.Get("oppositeTripMinutes")))
			allAnomalyCandidates = append(allAnomalyCandidates, o)
			continue
		}
		rl := relinkIdx.covering(v, l, ts)
		if bk := backIdx.covering(v, l, ts); bk != nil {
			o.Set("anomalyType", "backward_leg")
			o.Set("diagnosticBadge", "⏪ Recorregut en sentit invers")
			o.Set("anomalyIcon", "⏪")
			o.Set("backwardLeg", O("lastServedStop", bk.Get("lastServedStop"), "lowestStop", bk.Get("lowestStop"), "stepsBack", bk.Get("stepsBack"), "visitCount", bk.Get("visitCount"), "lastServedDelay", bk.Get("lastServedDelay")))
			allAnomalyCandidates = append(allAnomalyCandidates, o)
			continue
		}
		var jp *Obj
		if rl == nil {
			jp = jumpIdx.covering(v, l, ts)
		}
		if jp != nil {
			o.Set("anomalyType", "delay_jump")
			o.Set("diagnosticBadge", "⏫ Salt de retard impossible")
			o.Set("anomalyIcon", "⏫")
			o.Set("delayJump", O("delayBefore", jp.Get("delayBefore"), "delayAfter", jp.Get("delayAfter"), "beforeStop", jp.Get("beforeStop"), "jumpStop", jp.Get("jumpStop"), "elapsedMins", jp.Get("elapsedMins"), "jumpTs", jp.Get("jumpTs")))
			allAnomalyCandidates = append(allAnomalyCandidates, o)
			continue
		}
		o.Set("anomalyType", "trip_relink")
		o.Set("diagnosticBadge", "🔀 Viatge reassignat pel SAE")
		o.Set("anomalyIcon", "🔀")
		if rl != nil {
			o.Set("relink", O("delayBefore", rl.Get("delayBefore"), "delayAfter", rl.Get("delayAfter"), "stopName", rl.Get("relinkStop"), "relinkTs", rl.Get("relinkTs")))
		} else {
			o.Set("relink", nil)
		}
		allAnomalyCandidates = append(allAnomalyCandidates, o)
	}
	sortObjs(allAnomalyCandidates, func(a, b *Obj) float64 {
		return orF(b.Num("delayMins")-a.Num("delayMins"), b.Num("timestamp")-a.Num("timestamp"))
	})

	const tripGapMs = 12 * 60 * 1000
	tripOf := map[*Obj]int{}
	tripCounter := 0
	assignTrips := func(rows []*Obj) {
		byBus := newJSMap()
		for _, r := range rows {
			if !truthy(r.Get("vehicleId")) {
				continue
			}
			k := jsString(r.Get("lineCode")) + "|" + jsString(r.Get("vehicleId"))
			cur, _ := byBus.Get(k)
			list, _ := cur.([]*Obj)
			byBus.Set(k, append(list, r))
		}
		for _, k := range byBus.Keys() {
			cur, _ := byBus.Get(k)
			list := append([]*Obj(nil), cur.([]*Obj)...)
			sortObjs(list, func(a, b *Obj) float64 { return a.Num("timestamp") - b.Num("timestamp") })
			var prev *Obj
			for _, r := range list {
				directionChanged := prev != nil && truthy(prev.Get("direction")) && truthy(r.Get("direction")) &&
					jsString(prev.Get("direction")) != jsString(r.Get("direction"))
				if prev == nil || r.Num("timestamp")-prev.Num("timestamp") > tripGapMs || directionChanged {
					tripCounter++
				}
				tripOf[r] = tripCounter
				prev = r
			}
		}
	}
	dedupe := func(rows []*Obj, maxLimit float64) []*Obj {
		var deduped []*Obj
		windows := map[string][]float64{}
		seenTrips := map[int]bool{}
		const tripWindowMs = 20 * 60 * 1000
		for _, r := range rows {
			if trip, ok := tripOf[r]; ok {
				if seenTrips[trip] {
					continue
				}
				seenTrips[trip] = true
				deduped = append(deduped, r)
				if float64(len(deduped)) >= maxLimit {
					break
				}
				continue
			}
			var lk string
			if truthy(r.Get("vehicleId")) {
				lk = jsString(r.Get("lineCode")) + "_" + jsString(r.Get("vehicleId"))
			} else {
				lk = jsString(r.Get("lineCode")) + "|" + jsString(or(r.Get("stopName"), ""))
			}
			accepted := windows[lk]
			same := false
			for _, ts := range accepted {
				if math.Abs(r.Num("timestamp")-ts) < tripWindowMs {
					same = true
					break
				}
			}
			if same {
				continue
			}
			windows[lk] = append(accepted, r.Num("timestamp"))
			deduped = append(deduped, r)
			if float64(len(deduped)) >= maxLimit {
				break
			}
		}
		return deduped
	}
	assignTrips(append(append([]*Obj(nil), regularCandidates...), investigationCandidates...))
	assignTrips(allAnomalyCandidates)
	dedupedRegular := dedupe(regularCandidates, limitNum)
	dedupedInvestigation := dedupe(investigationCandidates, limitNum)
	dedupedAnomalies := dedupe(allAnomalyCandidates, limitNum)

	enrichedTop := []any{}
	for idx, r := range dedupedRegular {
		ctx := getHourlyTrafficContext(parseIntJS(r.Get("hourOfDay")))
		o := O("rank", float64(idx+1)).Spread(r)
		o.Set("isRealTime", truthy(r.Get("isRealTime")))
		o.Set("trafficTag", ctx.Tag)
		o.Set("trafficIcon", ctx.Icon)
		o.Set("isPeak", ctx.IsPeak)
		o.Set("isSchoolHour", ctx.IsSchoolHour)
		enrichedTop = append(enrichedTop, o)
	}
	enrichedInvestigation := []any{}
	for idx, r := range dedupedInvestigation {
		ctx := getHourlyTrafficContext(parseIntJS(r.Get("hourOfDay")))
		o := O("rank", float64(idx+1)).Spread(r)
		o.Set("isRealTime", truthy(r.Get("isRealTime")))
		o.Set("trafficTag", "🔬 En investigació")
		o.Set("trafficIcon", "🔬")
		o.Set("investigationReason", "Horari no habitual (≥25 min) — Pendent d'investigació de telemetria / SAE")
		o.Set("isPeak", ctx.IsPeak)
		o.Set("isSchoolHour", ctx.IsSchoolHour)
		enrichedInvestigation = append(enrichedInvestigation, o)
	}
	enrichedAnomalies := []any{}
	for idx, r := range dedupedAnomalies {
		o := O("rank", float64(idx+1)).Spread(r)
		o.Set("isRealTime", truthy(r.Get("isRealTime")))
		o.Set("trafficTag", r.Get("diagnosticBadge"))
		o.Set("trafficIcon", r.Get("anomalyIcon"))
		o.Set("diagnosticBadge", r.Get("diagnosticBadge"))
		o.Set("anomalyType", r.Get("anomalyType"))
		enrichedAnomalies = append(enrichedAnomalies, o)
	}

	trajectorySamplesTruncated := len(clusterRowsDesc) > 30000
	if trajectorySamplesTruncated {
		clusterRowsDesc = clusterRowsDesc[:30000]
	}
	var clusterRows []*incRow
	for i := len(clusterRowsDesc) - 1; i >= 0; i-- {
		r := &clusterRowsDesc[i]
		vehStr, _ := r.vehicleID.(string)
		lineStr, _ := r.lineCode.(string)
		if !(vehStr != "" && (deadheadIdx.hasCovering(vehStr, lineStr, r.ts) ||
			backIdx.hasCovering(vehStr, lineStr, r.ts) ||
			jumpIdx.hasCovering(vehStr, lineStr, r.ts))) {
			clusterRows = append(clusterRows, r)
		}
	}
	sort.SliceStable(clusterRows, func(i, j int) bool {
		a, b := clusterRows[i], clusterRows[j]
		return orF(float64(localeCompareJS(jsString(a.lineCode), jsString(b.lineCode), false)), a.ts-b.ts) < 0
	})

	byLine := newJSMap()
	for _, r := range clusterRows {
		k := valueKey(r.lineCode)
		cur, _ := byLine.Get(k)
		list, _ := cur.([]*incRow)
		byLine.Set(k, append(list, r))
	}
	var allClusters []*incTrack
	for _, key := range byLine.Keys() {
		cur, _ := byLine.Get(key)
		rows := cur.([]*incRow)
		lk := rows[0].lineCode
		var activeTracks []*incTrack
		for _, r := range rows {
			rts := r.ts
			rDelay := r.delay
			isDepotHour := isOutsideRevenueService(r.lineCode, rts)
			for i := len(activeTracks) - 1; i >= 0; i-- {
				t := activeTracks[i]
				gap := rts - t.lastTs
				dur := rts - t.firstTs
				newTrip := truthy(t.vehicleID) && truthy(r.vehicleID) && strictEq(t.vehicleID, r.vehicleID) &&
					truthy(t.direction) && truthy(r.direction) && jsString(t.direction) != jsString(r.direction)
				capped := !truthy(t.vehicleID) && dur > 45*60*1000
				if gap > 12*60*1000 || capped || newTrip {
					switch {
					case newTrip:
						t.closeReason = "end_of_line"
					case capped:
						t.closeReason = "split"
					default:
						t.closeReason = "gap"
					}
					allClusters = append(allClusters, t)
					activeTracks = append(activeTracks[:i], activeTracks[i+1:]...)
				}
			}
			var bestTrack *incTrack
			bestScore := -1.0
			for _, t := range activeTracks {
				if isDepotHour != t.isDepot {
					continue
				}
				if truthy(r.vehicleID) && truthy(t.vehicleID) {
					if strictEq(r.vehicleID, t.vehicleID) {
						bestTrack = t
						break
					}
					continue
				}
				dtSec := math.Max(1, (rts-t.lastTs)/1000)
				dDelay := math.Abs(rDelay - jsNumber(t.lastDelay))
				if dtSec < 180 && dDelay > 6 {
					continue
				}
				if dv := h.stopDistanceAny(t.lastStop, r.stopName); dv != nil {
					distMeters := dv.(float64)
					impliedSpeed := distMeters / dtSec
					isSyncTestFixture := dtSec <= 2 && dDelay <= 3
					if !isSyncTestFixture {
						if impliedSpeed > 25 && distMeters > 400 {
							continue
						}
						if distMeters > 1400 && dtSec < 90 {
							continue
						}
					}
				}
				score := 1000 - dtSec/10 - dDelay*20
				if score > bestScore {
					bestScore = score
					bestTrack = t
				}
			}
			if bestTrack != nil {
				bestTrack.lastTs = rts
				if !truthy(bestTrack.direction) && truthy(r.direction) {
					bestTrack.direction = r.direction
				}
				bestTrack.endTime = nullStrToAny(r.formattedDate)
				bestTrack.sampleCount++
				bestTrack.delaySum += rDelay
				bestTrack.lastDelay = r.delayMins
				if truthy(r.vehicleID) && !truthy(bestTrack.vehicleID) {
					bestTrack.vehicleID = r.vehicleID
				}
				if rDelay > bestTrack.maxDelay {
					bestTrack.maxDelay = rDelay
				}
				if !includesAny(bestTrack.stops, r.stopName) {
					bestTrack.stops = append(bestTrack.stops, r.stopName)
					bestTrack.stopProgression = append(bestTrack.stopProgression, O("stopName", r.stopName, "delayMins", r.delayMins, "isRecovered", false))
				} else if n := len(bestTrack.stopProgression); n > 0 {
					lastEntry := bestTrack.stopProgression[n-1]
					if strictEq(lastEntry.Get("stopName"), r.stopName) && rDelay > lastEntry.Num("delayMins") {
						lastEntry.Set("delayMins", r.delayMins)
					}
				}
				bestTrack.lastStop = r.stopName
			} else {
				activeTracks = append(activeTracks, &incTrack{
					vehicleID:       or(r.vehicleID, ""),
					lineCode:        lk,
					agency:          r.agency,
					direction:       or(r.direction, ""),
					closeReason:     nil,
					firstTs:         rts,
					lastTs:          rts,
					startTime:       nullStrToAny(r.formattedDate),
					endTime:         nullStrToAny(r.formattedDate),
					hourOfDay:       r.hourOfDay,
					maxDelay:        rDelay,
					delaySum:        rDelay,
					lastDelay:       r.delayMins,
					sampleCount:     1,
					stops:           []any{r.stopName},
					stopProgression: []*Obj{O("stopName", r.stopName, "delayMins", r.delayMins, "isRecovered", false)},
					firstStop:       r.stopName,
					lastStop:        r.stopName,
					isDepot:         isDepotHour,
				})
			}
		}
		for _, t := range activeTracks {
			t.closeReason = or(t.closeReason, "open")
			allClusters = append(allClusters, t)
		}
	}
	clusterRows = nil
	clusterRowsDesc = nil
	byLine = nil

	resetRecovered := func(ps []*Obj) []*Obj {
		out := make([]*Obj, len(ps))
		for i, p := range ps {
			out[i] = p.Clone().Set("isRecovered", false)
		}
		return out
	}
	stopNames := func(ps []*Obj) []any {
		out := make([]any, len(ps))
		for i, p := range ps {
			out[i] = p.Get("stopName")
		}
		return out
	}
	type rankedCluster struct {
		track    *incTrack
		relink   *Obj
		deadhead *Obj
		backward *Obj
		isRelink bool
	}
	ranked := make([]rankedCluster, len(allClusters))
	movingCount, stationaryCount, maintenanceCount := 0.0, 0.0, 0.0
	for i, c := range allClusters {
		var relink, deadhead, backward *Obj
		if truthy(c.vehicleID) {
			relink = relinkIdx.overlapping(c.vehicleID, c.lineCode, c.firstTs, c.lastTs)
			if relink == nil {
				deadhead = deadheadIdx.touching(c.vehicleID, c.lineCode, c.firstTs, c.lastTs)
			}
			if relink == nil && deadhead == nil {
				backward = backIdx.overlapping(c.vehicleID, c.lineCode, c.firstTs, c.lastTs+15*60*1000)
			}
		}
		stopsLen := len(c.stops)
		if deadhead != nil {
			if at := lastIndexOfAny(c.stops, deadhead.Get("lastServedStop")); at >= 0 {
				stopsLen = at + 1
			}
		} else if backward != nil {
			if at := lastIndexOfAny(c.stops, backward.Get("lastServedStop")); at >= 0 {
				stopsLen = at + 1
			}
		}
		isRelinkCluster := relink != nil && !c.isDepot
		switch {
		case c.isDepot:
			maintenanceCount++
		case isRelinkCluster:
		case stopsLen > 1:
			movingCount++
		default:
			stationaryCount++
		}
		ranked[i] = rankedCluster{
			track:    c,
			relink:   relink,
			deadhead: deadhead,
			backward: backward,
			isRelink: isRelinkCluster,
		}
	}
	totalClusters := float64(len(ranked))
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		var ar, br float64
		if a.isRelink {
			ar = 1
		}
		if b.isRelink {
			br = 1
		}
		return orF(orF(ar-br, b.track.maxDelay-a.track.maxDelay), b.track.sampleCount-a.track.sampleCount) < 0
	})
	keptLen := len(ranked)
	if float64(keptLen) > limitNum {
		keptLen = int(limitNum)
	}
	if keptLen < 0 {
		keptLen = 0
	}
	kept := make([]rankedCluster, keptLen)
	copy(kept, ranked[:keptLen])
	allClusters = nil
	ranked = nil

	var vehClusters []*incTrack
	var noVehClusters []*incTrack
	for _, rc := range kept {
		c := rc.track
		c.endReason = nil
		c.endStop = c.lastStop
		c.endMomentTs = c.lastTs
		c.endDelayMins = c.lastDelay
		c.nextTrip = nil
		if !c.isDepot && len(c.stops) > 1 {
			if truthy(c.vehicleID) {
				vehClusters = append(vehClusters, c)
			} else {
				noVehClusters = append(noVehClusters, c)
			}
		}
	}

	if len(vehClusters) > 0 {
		trajRowsByCluster, trajBatchErr := rdr.fetchTrajectoryRowsBatch(vehClusters)
		if trajBatchErr == nil {
			stopIndex := scheduleStopIndex()
			for i, c := range vehClusters {
				traj := buildVehicleTrajectoryFromRows(c, minDelayNum, trajRowsByCluster[i], stopIndex)
				if len(traj.progression) > 0 {
					c.stopProgression = traj.progression
					c.stops = stopNames(traj.progression)
					c.lastStop = traj.endStop
				}
				c.endReason = traj.endReason
				c.endStop = traj.endStop
				c.endMomentTs = traj.endTs
				c.endDelayMins = traj.endDelayMins
				c.nextTrip = traj.nextTrip
			}
		}
		trajRowsByCluster = nil
		vehClusters = nil
	}

	if len(noVehClusters) > 0 {
		fallbackRowsByCluster, fallbackBatchErr := rdr.fetchFallbackRowsBatch(noVehClusters, minDelayNum)
		for i, c := range noVehClusters {
			if fallbackBatchErr == nil {
				candidates := fallbackRowsByCluster[i]
				var ping *fallbackRow
				for j := range candidates {
					cand := &candidates[j]
					var hit bool
					if truthy(c.vehicleID) && truthy(cand.vehicleID) {
						hit = strictEq(cand.vehicleID, c.vehicleID)
					} else {
						d := h.stopDistanceAny(c.lastStop, cand.stopName)
						hit = d == nil || d.(float64) < 1500
					}
					if hit {
						ping = cand
						break
					}
				}
				if ping != nil && truthy(ping.stopName) && !includesAny(c.stops, ping.stopName) {
					c.stops = append(c.stops, ping.stopName)
					c.stopProgression = append(c.stopProgression, O("stopName", ping.stopName, "delayMins", ping.delayMins, "isRecovered", true))
					c.lastStop = ping.stopName
				}
			}
			c.endReason = "unknown"
			for _, p := range c.stopProgression {
				if truthy(p.Get("isRecovered")) {
					c.endReason = "recovered"
					break
				}
			}
			c.endStop = c.lastStop
		}
		fallbackRowsByCluster = nil
		noVehClusters = nil
	}

	enrichedClusters := make([]*Obj, 0, len(kept))
	for _, rc := range kept {
		c := rc.track

		relink, deadhead, backward := rc.relink, rc.deadhead, rc.backward
		if relink != nil {
			c.endReason = "relinked"
			c.stopProgression = resetRecovered(c.stopProgression)
		}
		if deadhead != nil {
			progression := c.stopProgression
			at := lastIndexOfAny(stopNames(progression), deadhead.Get("lastServedStop"))
			if at >= 0 {
				progression = progression[:at+1]
			}
			c.stopProgression = resetRecovered(progression)
			c.stops = stopNames(c.stopProgression)
			c.lastStop = deadhead.Get("lastServedStop")
			c.endReason = "deadhead_return"
			c.endStop = deadhead.Get("lastServedStop")
			c.endMomentTs = c.lastTs
			c.nextTrip = nil
		}
		if backward != nil {
			progression := c.stopProgression
			at := lastIndexOfAny(stopNames(progression), backward.Get("lastServedStop"))
			if at >= 0 {
				progression = progression[:at+1]
			}
			c.stopProgression = resetRecovered(progression)
			c.stops = stopNames(c.stopProgression)
			c.lastStop = backward.Get("lastServedStop")
			c.endReason = "backward_leg"
			c.endStop = backward.Get("lastServedStop")
			c.endMomentTs = backward.Get("lastServedTs")
			c.endDelayMins = backward.Get("lastServedDelay")
			c.nextTrip = nil
		}

		durMins := jsRound((c.lastTs - c.firstTs) / 60000)
		ctx := getHourlyTrafficContext(parseIntJS(c.hourOfDay))
		isDepot := c.isDepot
		isMovingTraffic := !isDepot && len(c.stops) > 1
		incidentType, incidentTypeLabel := "traffic", "🚗 Trànsit en Ruta"
		if isDepot {
			incidentType, incidentTypeLabel = "maintenance", "🔧 Cotxeres / Manteniment"
		} else if !isMovingTraffic {
			incidentType, incidentTypeLabel = "layover", "⏱️ Regulació / Capçalera"
		}
		if relink != nil && !isDepot {
			incidentType, incidentTypeLabel = "trip_relink", "🔀 Viatge reassignat (SAE)"
		}
		var relinkOut, deadheadOut, backwardOut any
		if relink != nil {
			relinkOut = O("delayBefore", relink.Get("delayBefore"), "delayAfter", relink.Get("delayAfter"), "stopName", relink.Get("relinkStop"), "relinkTs", relink.Get("relinkTs"), "staleStops", relink.Get("staleStops"))
		}
		if deadhead != nil {
			deadheadOut = O("lastServedStop", deadhead.Get("lastServedStop"), "resumeStop", deadhead.Get("resumeStop"), "returnMinutes", deadhead.Get("returnMinutes"),
				"oppositeTripMinutes", deadhead.Get("oppositeTripMinutes"), "towards", directionTerminus(deadhead.Get("lineCode"), deadhead.Get("oppositeDirection")))
		}
		if backward != nil {
			backwardOut = O("lastServedStop", backward.Get("lastServedStop"), "lowestStop", backward.Get("lowestStop"), "stepsBack", backward.Get("stepsBack"),
				"visitCount", backward.Get("visitCount"), "lastServedDelay", backward.Get("lastServedDelay"))
		}
		enrichedClusters = append(enrichedClusters, O(
			"vehicleId", or(c.vehicleID, ""),
			"lineCode", c.lineCode,
			"agency", c.agency,
			"direction", or(c.direction, ""),
			"endReason", or(c.endReason, "unknown"),
			"endStop", or(c.endStop, c.lastStop),
			"endMomentTs", c.endMomentTs,
			"endDelayMins", c.endDelayMins,
			"nextTrip", c.nextTrip,
			"startTime", c.startTime,
			"startTs", c.firstTs,
			"endTs", c.lastTs,
			"endTime", c.endTime,
			"durationMinutes", durMins,
			"maxDelayMins", c.maxDelay,
			"avgDelayMins", jsRound(c.delaySum/c.sampleCount*10)/10,
			"sampleCount", c.sampleCount,
			"stopsTraversed", c.stops,
			"stopProgression", objsToAny(c.stopProgression),
			"firstStop", c.firstStop,
			"lastStop", c.lastStop,
			"stopsCount", float64(len(c.stops)),
			"isMovingTraffic", isMovingTraffic,
			"isDepot", isDepot,
			"incidentType", incidentType,
			"incidentTypeLabel", incidentTypeLabel,
			"trafficTag", ctx.Tag,
			"trafficIcon", ctx.Icon,
			"relink", relinkOut,
			"deadhead", deadheadOut,
			"backwardLeg", backwardOut,
		))
	}

	edgeCases := rdr.buildEdgeCases(relinks, deadheads, jumps, backs, enrichedClusters)

	worstHourStr := "--:00"
	worstHourTag := ""
	if worstHourRow != nil && !isNullish(worstHourRow.Get("hourOfDay")) {
		worstHourStr = padStart(jsString(worstHourRow.Get("hourOfDay")), 2, "0") + ":00"
		worstHourTag = getHourlyTrafficContext(parseIntJS(worstHourRow.Get("hourOfDay"))).Tag
	}
	trueMaxDelay := or(agg.Get("maxDelay"), 0.0)
	var commercialMaxDelay any
	if !isNullish(agg.Get("maxCommercialDelay")) {
		commercialMaxDelay = agg.Get("maxCommercialDelay")
	}
	maxDelayIsFromInvestigationTier := jsNumber(trueMaxDelay) >= incidentSevereDelayMin && commercialMaxDelay == nil

	totalCount := or(agg.Get("totalCount"), 0.0)
	var nonRealtimeSamplePct any
	if jsNumber(totalCount) > 0 {
		nonRealtimeSamplePct = jsRound(jsNumber(or(agg.Get("nonRealtimeCount"), 0.0))/jsNumber(agg.Get("totalCount"))*1000) / 10
	}
	var worstStop, worstStopCount any = "Cap", 0.0
	if worstStopRow != nil {
		worstStop = or(worstStopRow.Get("stopName"), "Cap")
		worstStopCount = or(worstStopRow.Get("cnt"), 0.0)
	}
	var worstHourLatePct any
	if worstHourRow != nil && !worstHourRow.IsUndef("latePct") {
		worstHourLatePct = worstHourRow.Get("latePct")
	}
	movingPct := 0.0
	if totalClusters > 0 {
		movingPct = jsRound(movingCount / totalClusters * 100)
	}
	incidentTrips := enrichedClusters
	if float64(len(incidentTrips)) > limitNum {
		incidentTrips = incidentTrips[:int(limitNum)]
	}
	lineOut := codeWithL
	if isAll {
		lineOut = "ALL"
	}
	return O(
		"lineCode", lineOut,
		"hoursAnalyzed", hoursNum,
		"minDelayThreshold", minDelayNum,
		"summary", O(
			"totalRecordedIncidents", totalCount,
			"rawSamplesOverThreshold", totalCount,
			"listedCommercialEpisodes", float64(len(enrichedTop)),
			"commercialEpisodeLimit", limitNum,
			"trajectorySamplesTruncated", trajectorySamplesTruncated,
			"kpiBasis", "totalRecordedIncidents / rawSamplesOverThreshold count RAW SAMPLES at or above the threshold; topIncidents and investigationIncidents are those same samples DEDUPED into per-trip episodes (20-minute sliding window, keyed by line+vehicle, or line+stop when vehicle_id is missing). listedCommercialEpisodes is that deduped list after the per-list limit.",
			"maxDelayMins", trueMaxDelay,
			"maxCommercialDelayMins", commercialMaxDelay,
			"maxDelayIsFromInvestigationTier", maxDelayIsFromInvestigationTier,
			"nonRealtimeSampleCount", or(agg.Get("nonRealtimeCount"), 0.0),
			"nonRealtimeSamplePct", nonRealtimeSamplePct,
			"worstStop", worstStop,
			"worstStopCount", worstStopCount,
			"worstBasis", worstBasis,
			"worstHourLatePct", worstHourLatePct,
			"worstHour", worstHourStr,
			"worstHourTag", worstHourTag,
			"movingCount", movingCount,
			"stationaryCount", stationaryCount,
			"maintenanceCount", maintenanceCount,
			"movingPct", movingPct,
			"investigationCount", float64(len(enrichedInvestigation)),
			"tripRelinkEpisodes", float64(len(relinks)),
			"deadheadReturns", float64(len(deadheads)),
			"delayJumps", float64(len(jumps)),
			"backwardLegs", float64(len(backs)),
			"dataQuality", rdr.delayDataQuality(hoursNum, lineCode, minDelayNum),
		),
		"topIncidents", enrichedTop,
		"investigationIncidents", enrichedInvestigation,
		"telemetryAnomalies", enrichedAnomalies,
		"incidentTrips", objsToAny(incidentTrips),
		"edgeCases", objsToAny(edgeCases),
		"snapshotRetentionHours", h.snapshotRetentionHours,
	), nil
}

type vehicleTrajectory struct {
	progression  []*Obj
	endReason    any
	endStop      any
	endTs        any
	endDelayMins any
	nextTrip     any
}

const sqlInChunkSize = 200

func sqlPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

func (r *dbReader) eachChunkedIn(
	ids []string,
	buildQuery func(placeholders string) string,
	extraArgs []any,
	fn func(cols []string, vals []any) bool,
) error {
	stopped := false
	for start := 0; start < len(ids) && !stopped; start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		args := make([]any, 0, len(chunk)+len(extraArgs))
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, extraArgs...)
		err := r.each(buildQuery(sqlPlaceholders(len(chunk))), args, func(cols []string, vals []any) bool {
			if !fn(cols, vals) {
				stopped = true
				return false
			}
			return true
		})
		if err != nil {
			return err
		}
	}
	return nil
}

const (
	trajRowCap                = 2000
	fallbackCandidateCap      = 10
	maxMergedWindowPredicates = 32
)

type tsWindow struct {
	lo float64
	hi float64
}

// mergeTimeWindows sorts and merges overlapping or touching intervals.
// Merging on w.lo <= cur.hi is exact for both closed [lo, hi] and
// half-open (lo, hi] intervals.
func mergeTimeWindows(windows []tsWindow) []tsWindow {
	if len(windows) <= 1 {
		return windows
	}
	sort.Slice(windows, func(i, j int) bool {
		if windows[i].lo != windows[j].lo {
			return windows[i].lo < windows[j].lo
		}
		return windows[i].hi < windows[j].hi
	})
	merged := windows[:1]
	for _, w := range windows[1:] {
		last := &merged[len(merged)-1]
		if w.lo <= last.hi {
			if w.hi > last.hi {
				last.hi = w.hi
			}
		} else {
			merged = append(merged, w)
		}
	}
	return merged
}

func buildWindowFilterSQL(merged []tsWindow, exclusiveLower bool) (string, []any) {
	if len(merged) <= 1 || len(merged) > maxMergedWindowPredicates {
		return "", nil
	}
	lowerOp := ">="
	if exclusiveLower {
		lowerOp = ">"
	}
	var sb strings.Builder
	sb.WriteString(" AND (")
	args := make([]any, 0, len(merged)*2)
	for i, w := range merged {
		if i > 0 {
			sb.WriteString(" OR ")
		}
		sb.WriteString("(timestamp ")
		sb.WriteString(lowerOp)
		sb.WriteString(" ? AND timestamp <= ?)")
		args = append(args, w.lo, w.hi)
	}
	sb.WriteByte(')')
	return sb.String(), args
}

type trajRow struct {
	lineCode  string
	stopName  any
	delayMins any
	direction any
	timestamp any
	ts        float64
}

func (r *dbReader) fetchTrajectoryRowsBatch(clusters []*incTrack) ([][]trajRow, error) {
	if len(clusters) == 0 {
		return nil, nil
	}
	type trajTarget struct {
		idx      int
		fromTs   float64
		toTs     float64
		lineCode string
	}
	seenVeh := make(map[string]bool, len(clusters))
	vehIDs := make([]string, 0, len(clusters))
	targetsByVeh := make(map[string][]trajTarget, len(clusters))
	for i, c := range clusters {
		vid := jsString(c.vehicleID)
		if vid == "" || !isFinite(c.firstTs) || !isFinite(c.lastTs) {
			continue
		}
		if !seenVeh[vid] {
			seenVeh[vid] = true
			vehIDs = append(vehIDs, vid)
		}
		targetsByVeh[vid] = append(targetsByVeh[vid], trajTarget{
			idx:      i,
			fromTs:   c.firstTs,
			toTs:     c.lastTs + 15*60*1000,
			lineCode: jsString(c.lineCode),
		})
	}
	if len(vehIDs) == 0 {
		return make([][]trajRow, len(clusters)), nil
	}
	out := make([][]trajRow, len(clusters))
	for start := 0; start < len(vehIDs); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(vehIDs) {
			end = len(vehIDs)
		}
		chunk := vehIDs[start:end]
		windows := make([]tsWindow, 0, len(chunk))
		activeTargets := 0
		for _, vid := range chunk {
			for _, t := range targetsByVeh[vid] {
				windows = append(windows, tsWindow{lo: t.fromTs, hi: t.toTs})
				activeTargets++
			}
		}
		if len(windows) == 0 {
			continue
		}
		merged := mergeTimeWindows(windows)
		minTs := merged[0].lo
		maxTs := merged[len(merged)-1].hi
		winSQL, winArgs := buildWindowFilterSQL(merged, false)

		args := make([]any, 0, len(chunk)+2+len(winArgs))
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, minTs, maxTs)
		args = append(args, winArgs...)

		query := `
        SELECT vehicle_id, line_code, stop_name, delay_mins, direction, timestamp
        FROM delay_logs
        WHERE vehicle_id IN (` + sqlPlaceholders(len(chunk)) + `)
          AND timestamp >= ? AND timestamp <= ?` + winSQL + `
          AND is_telemetry_anomaly(timestamp, delay_mins, stop_name, line_code) = 0
          AND ` + validDelaySQL + `
        ORDER BY vehicle_id ASC, timestamp ASC, id ASC
      `
		err := r.each(query, args, func(_ []string, vals []any) bool {
			vid := jsString(vals[0])
			targets := targetsByVeh[vid]
			if len(targets) == 0 {
				return true
			}
			lc := jsString(vals[1])
			ts := jsNumber(vals[5])
			for _, t := range targets {
				if len(out[t.idx]) >= trajRowCap {
					continue
				}
				if ts < t.fromTs || ts > t.toTs {
					continue
				}
				if t.lineCode != "" && lc != t.lineCode {
					continue
				}
				out[t.idx] = append(out[t.idx], trajRow{
					lineCode:  lc,
					stopName:  vals[2],
					delayMins: vals[3],
					direction: vals[4],
					timestamp: vals[5],
					ts:        ts,
				})
				if len(out[t.idx]) >= trajRowCap {
					activeTargets--
				}
			}
			return activeTargets > 0
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

type fallbackRow struct {
	vehicleID any
	stopName  any
	delayMins any
	timestamp any
	ts        float64
	seq       int
}

func insertFallbackCandidate(dst []fallbackRow, row fallbackRow) []fallbackRow {
	n := len(dst)
	if n == 0 || row.ts > dst[n-1].ts || (row.ts == dst[n-1].ts && row.seq >= dst[n-1].seq) {
		if n < fallbackCandidateCap {
			return append(dst, row)
		}
		return dst
	}
	pos := sort.Search(n, func(i int) bool {
		return dst[i].ts > row.ts || (dst[i].ts == row.ts && dst[i].seq > row.seq)
	})
	if pos >= fallbackCandidateCap {
		return dst
	}
	if n < fallbackCandidateCap {
		dst = append(dst, fallbackRow{})
	}
	copy(dst[pos+1:], dst[pos:])
	dst[pos] = row
	return dst
}

func (r *dbReader) fetchFallbackRowsBatch(clusters []*incTrack, minDelay float64) ([][]fallbackRow, error) {
	if len(clusters) == 0 {
		return nil, nil
	}
	type fallbackTarget struct {
		idx     int
		lkWithL string
		lkNoL   string
		afterTs float64
		toTs    float64
	}
	targets := make([]fallbackTarget, 0, len(clusters))
	lineChunk := make(map[string]int, len(clusters)*2)
	var chunks [][]string
	var curChunk []string
	for i, c := range clusters {
		lkStr, ok := c.lineCode.(string)
		if !ok || !isFinite(c.lastTs) {
			continue
		}
		lkWithL := lkStr
		if !strings.HasPrefix(lkStr, "L") {
			lkWithL = "L" + lkStr
		}
		lkNoL := reLeadingLi.ReplaceAllLiteralString(lkStr, "")
		targets = append(targets, fallbackTarget{
			idx:     i,
			lkWithL: lkWithL,
			lkNoL:   lkNoL,
			afterTs: c.lastTs,
			toTs:    c.lastTs + 15*60*1000,
		})
		var toAdd [2]string
		nAdd := 0
		if _, seen := lineChunk[lkWithL]; !seen {
			toAdd[nAdd] = lkWithL
			nAdd++
		}
		if lkNoL != lkWithL {
			if _, seen := lineChunk[lkNoL]; !seen {
				toAdd[nAdd] = lkNoL
				nAdd++
			}
		}
		if nAdd > 0 {
			if len(curChunk)+nAdd > sqlInChunkSize && len(curChunk) > 0 {
				chunks = append(chunks, curChunk)
				curChunk = nil
			}
			chunkIdx := len(chunks)
			for k := 0; k < nAdd; k++ {
				lineChunk[toAdd[k]] = chunkIdx
				curChunk = append(curChunk, toAdd[k])
			}
		}
	}
	if len(curChunk) > 0 {
		chunks = append(chunks, curChunk)
	}
	out := make([][]fallbackRow, len(clusters))
	if len(chunks) == 0 {
		return out, nil
	}

	seq := 0
	for chunkIdx, chunk := range chunks {
		type chunkTarget struct {
			localIdx        int
			idx             int
			afterTs         float64
			toTs            float64
			allLinesInChunk bool
		}
		targetsByLine := make(map[string][]int, len(chunk))
		var chunkTargets []chunkTarget
		windows := make([]tsWindow, 0, len(targets))
		for _, t := range targets {
			inWithL := lineChunk[t.lkWithL] == chunkIdx
			inNoL := lineChunk[t.lkNoL] == chunkIdx
			if !inWithL && !inNoL {
				continue
			}
			localIdx := len(chunkTargets)
			chunkTargets = append(chunkTargets, chunkTarget{
				localIdx:        localIdx,
				idx:             t.idx,
				afterTs:         t.afterTs,
				toTs:            t.toTs,
				allLinesInChunk: inWithL && inNoL,
			})
			if inWithL {
				targetsByLine[t.lkWithL] = append(targetsByLine[t.lkWithL], localIdx)
			}
			if inNoL && t.lkNoL != t.lkWithL {
				targetsByLine[t.lkNoL] = append(targetsByLine[t.lkNoL], localIdx)
			}
			windows = append(windows, tsWindow{lo: t.afterTs, hi: t.toTs})
		}
		if len(chunkTargets) == 0 {
			continue
		}

		byExpiry := make([]int, len(chunkTargets))
		for i := range byExpiry {
			byExpiry[i] = i
		}
		sort.Slice(byExpiry, func(i, j int) bool {
			return chunkTargets[byExpiry[i]].toTs < chunkTargets[byExpiry[j]].toTs
		})
		done := make([]bool, len(chunkTargets))
		activeCount := len(chunkTargets)
		nextExpiry := 0

		merged := mergeTimeWindows(windows)
		minTs := merged[0].lo
		maxTs := merged[len(merged)-1].hi
		winSQL, winArgs := buildWindowFilterSQL(merged, true)

		args := make([]any, 0, len(chunk)+3+len(winArgs))
		for _, lc := range chunk {
			args = append(args, lc)
		}
		args = append(args, minTs, maxTs, minDelay)
		args = append(args, winArgs...)

		query := `
        SELECT line_code, vehicle_id, stop_name, delay_mins, timestamp
        FROM delay_logs
        WHERE line_code IN (` + sqlPlaceholders(len(chunk)) + `)
          AND timestamp > ?
          AND timestamp <= ?
          AND delay_mins < ?` + winSQL + `
          AND is_telemetry_anomaly(timestamp, delay_mins, stop_name, line_code) = 0
          AND ` + validDelaySQL + `
        ORDER BY timestamp ASC, id ASC
      `
		err := r.each(query, args, func(_ []string, vals []any) bool {
			ts := jsNumber(vals[4])
			for nextExpiry < len(byExpiry) && chunkTargets[byExpiry[nextExpiry]].toTs < ts {
				li := byExpiry[nextExpiry]
				if !done[li] {
					done[li] = true
					activeCount--
				}
				nextExpiry++
			}
			if activeCount == 0 {
				return false
			}
			lc := jsString(vals[0])
			matched := targetsByLine[lc]
			if len(matched) == 0 {
				return true
			}
			seq++
			row := fallbackRow{
				vehicleID: vals[1],
				stopName:  vals[2],
				delayMins: vals[3],
				timestamp: vals[4],
				ts:        ts,
				seq:       seq,
			}
			for _, li := range matched {
				if done[li] {
					continue
				}
				ct := chunkTargets[li]
				if ts <= ct.afterTs {
					continue
				}
				cands := insertFallbackCandidate(out[ct.idx], row)
				out[ct.idx] = cands
				if len(cands) == fallbackCandidateCap && (ct.allLinesInChunk || ts >= cands[fallbackCandidateCap-1].ts) {
					done[li] = true
					activeCount--
				}
			}
			return activeCount > 0
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func buildVehicleTrajectoryFromRows(c *incTrack, minDelay float64, rows []trajRow, stopIndex StopIndexFn) *vehicleTrajectory {
	type visit struct {
		stopName, delayMins, firstTs, lastTs any
	}
	var visits []*visit
	var endReason, nextTrip any
	for _, row := range rows {
		var last *visit
		if len(visits) > 0 {
			last = visits[len(visits)-1]
		}
		if last != nil && jsNumber(last.firstTs) > c.lastTs && jsNumber(last.delayMins) < minDelay && !strictEq(last.stopName, row.stopName) {
			break
		}
		if truthy(c.direction) && truthy(row.direction) && jsString(row.direction) != jsString(c.direction) {
			endReason = "end_of_line"
			nextTrip = O("stopName", row.stopName, "delayMins", row.delayMins, "ts", row.timestamp)
			break
		}
		if last != nil && strictEq(last.stopName, row.stopName) {
			last.delayMins = row.delayMins
			last.lastTs = row.timestamp
		} else {
			visits = append(visits, &visit{row.stopName, row.delayMins, row.timestamp, row.timestamp})
		}
	}
	if endReason == nil && len(visits) > 0 {
		lastVisit := visits[len(visits)-1]
		if jsNumber(lastVisit.firstTs) > c.lastTs && jsNumber(lastVisit.delayMins) < minDelay {
			var before *visit
			if len(visits) >= 2 {
				before = visits[len(visits)-2]
			}
			if stopIndex == nil {
				stopIndex = scheduleStopIndex()
			}
			var from *StopPos
			if before != nil {
				from = stopIndex(c.lineCode, c.direction, before.stopName)
			}
			to := stopIndex(c.lineCode, c.direction, lastVisit.stopName)
			droppedAtOnce := before != nil && jsNumber(before.delayMins)-jsNumber(lastVisit.delayMins) >= relinkDropMins
			jumpedBack := from != nil && to != nil && minIdx(from.Indexes)-maxIdx(to.Indexes) >= runJumpBackMinStops
			if before != nil && (droppedAtOnce || jumpedBack) {
				endReason = "trip_change"
				nextTrip = O("stopName", lastVisit.stopName, "delayMins", lastVisit.delayMins, "ts", lastVisit.firstTs)
				visits = visits[:len(visits)-1]
			} else {
				endReason = "recovered"
			}
		}
	}
	if endReason == nil && c.closeReason == "end_of_line" {
		endReason = "end_of_line"
	}
	if endReason == nil {
		if float64(nowMs())-c.lastTs < 5*60*1000 {
			endReason = "ongoing"
		} else {
			endReason = "signal_lost"
		}
	}
	for len(visits) > 1 {
		lv := visits[len(visits)-1]
		if jsNumber(lv.firstTs) > c.lastTs && endReason != "recovered" && endReason != "trip_change" && jsNumber(lv.delayMins) >= minDelay {
			visits = visits[:len(visits)-1]
			continue
		}
		break
	}
	progression := make([]*Obj, len(visits))
	for i, v := range visits {
		progression[i] = O("stopName", v.stopName, "delayMins", v.delayMins,
			"isRecovered", endReason == "recovered" && i == len(visits)-1,
			"belowThreshold", jsNumber(v.delayMins) < minDelay)
	}
	t := &vehicleTrajectory{progression: progression, endReason: endReason, nextTrip: nextTrip}
	if len(progression) > 0 {
		t.endStop = progression[len(progression)-1].Get("stopName")
	} else {
		t.endStop = c.lastStop
	}
	if len(visits) > 0 {
		fv := visits[len(visits)-1]
		t.endTs, t.endDelayMins = fv.lastTs, fv.delayMins
	} else {
		t.endTs, t.endDelayMins = c.lastTs, c.lastDelay
	}
	return t
}

func (h *HistoryDB) signalEvidenceCtx(ctx context.Context, vehicleID, fromTs, toTs any) *Obj {
	rdb, err := h.readPool()
	if err != nil {
		return O("signal", "unknown", "gaps", []any{}, "snapshots", 0.0, "fromTs", fromTs, "toTs", toTs)
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.readContext(), historyDBQueryTimeout)
	defer cancel()
	return signalEvidenceOn(stmtCtx, rdb, vehicleID, fromTs, toTs)
}

func signalEvidenceOn(ctx context.Context, qr sqlQueryer, vehicleID, fromTs, toTs any) *Obj {
	empty := O("signal", "unknown", "gaps", []any{}, "snapshots", 0.0, "fromTs", fromTs, "toTs", toTs)
	f, t := jsNumber(fromTs), jsNumber(toTs)
	if !truthy(vehicleID) || !isFinite(f) || !isFinite(t) || t < f {
		return empty
	}
	rows, err := rowsOn(ctx, qr, `
        SELECT lost_ts AS lostTs, regained_ts AS regainedTs, gap_sec AS gapSec, stop_name AS stopName,
               at_terminal AS atTerminal, feed_wide AS feedWide
        FROM gps_gaps
        WHERE vehicle_id = ? AND lost_ts >= ? AND lost_ts <= ? AND regained_ts >= ?`+mataroAgencySQL+`
        ORDER BY lost_ts ASC
        LIMIT 5
      `, -1, jsString(vehicleID), (f-signalMarginMs)-gapMaxMs, t+signalMarginMs, f-signalMarginMs)
	if err != nil {
		return empty
	}
	gaps := make([]any, len(rows))
	lost, stalled, terminal := false, false, false
	for i, g := range rows {
		at, fw := truthy(g.Get("atTerminal")), truthy(g.Get("feedWide"))
		gaps[i] = g.Clone().Set("atTerminal", at).Set("feedWide", fw)
		if !fw && !at {
			lost = true
		}
		if fw {
			stalled = true
		}
		if at {
			terminal = true
		}
	}
	sn, err := getOn(ctx, qr, "SELECT COUNT(*) AS c FROM vehicle_snapshots WHERE vehicle_id = ? AND is_realtime = 1 AND timestamp >= ? AND timestamp <= ?", jsString(vehicleID), f, t)
	if err != nil || sn == nil {
		return empty
	}
	snapshots := sn.Get("c")
	signal := "unknown"
	switch {
	case lost:
		signal = "lost"
	case stalled:
		signal = "feed_stalled"
	case terminal:
		signal = "terminal"
	case jsNumber(snapshots) >= 2:
		signal = "kept"
	}
	return O("signal", signal, "gaps", gaps, "snapshots", snapshots, "fromTs", fromTs, "toTs", toTs)
}

func (h *HistoryDB) snapshotTrailCtx(ctx context.Context, vehicleID any, from, to float64) []*Obj {
	rdb, err := h.readPool()
	if err != nil {
		return []*Obj{}
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.readContext(), historyDBQueryTimeout)
	defer cancel()
	return snapshotTrailOn(stmtCtx, rdb, vehicleID, from, to)
}

func snapshotTrailOn(ctx context.Context, qr sqlQueryer, vehicleID any, from, to float64) []*Obj {
	rows, err := rowsOn(ctx, qr, `SELECT lat, lon, speed_kmh as speedKmh, delay_mins as delayMins, timestamp FROM vehicle_snapshots WHERE vehicle_id = ? AND timestamp >= ? AND timestamp <= ? ORDER BY timestamp ASC LIMIT 50`,
		-1, jsString(vehicleID), from, to)
	if err != nil {
		return []*Obj{}
	}
	return rows
}

func edgeBase(kind string, o *Obj) *Obj {
	dir := ""
	if !isNullish(o.Get("direction")) {
		dir = jsString(o.Get("direction"))
	}
	finiteOrNull := func(v any) any {
		if n := jsNumber(v); isFinite(n) {
			return n
		}
		return nil
	}
	sigFrom := o.Get("sigFromTs")
	if isUndef(sigFrom) {
		sigFrom = o.Get("fromTs")
	}
	sigTo := o.Get("sigToTs")
	if isUndef(sigTo) {
		sigTo = o.Get("toTs")
	}
	return O(
		"kind", kind,
		"lineCode", jsUpper(jsString(or(o.Get("lineCode"), ""))),
		"vehicleId", jsString(or(o.Get("vehicleId"), "")),
		"direction", dir,
		"fromTs", o.Get("fromTs"),
		"toTs", o.Get("toTs"),
		"fromStop", jsString(or(o.Get("fromStop"), "")),
		"toStop", jsString(or(o.Get("toStop"), "")),
		"delayBefore", finiteOrNull(o.Get("delayBefore")),
		"delayAfter", finiteOrNull(o.Get("delayAfter")),
		"stop", jsString(or(o.Get("stop"), or(o.Get("fromStop"), ""))),
		"at", o.Get("at"),
		"sigFromTs", sigFrom,
		"sigToTs", sigTo,
		"detail", or(o.Get("detail"), O()),
	)
}

// with is `{ ...src, k1: v1, ... }`.
func with(src *Obj, kv ...any) *Obj {
	o := src.Clone()
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func (r *dbReader) buildEdgeCases(relinks, deadheads, jumps, backs, clusters []*Obj) []*Obj {
	var cases []*Obj
	for _, r := range relinks {
		first := or(andFirst(r.Get("staleStops")), r.Get("relinkStop"))
		cases = append(cases, edgeBase("relink", with(r,
			"fromTs", r.Get("staleFromTs"), "toTs", r.Get("relinkTs"), "fromStop", first, "toStop", r.Get("relinkStop"),
			"stop", first, "at", r.Get("staleFromTs"), "sigFromTs", r.Get("staleToTs"), "sigToTs", r.Get("relinkTs"),
			"detail", O("samples", r.Get("staleSampleCount"), "stops", lenOr0(r.Get("staleStops"))))))
	}
	for _, d := range deadheads {
		cases = append(cases, edgeBase("deadhead_return", with(d,
			"fromTs", d.Get("lastServedTs"), "toTs", d.Get("resumeTs"), "fromStop", d.Get("lastServedStop"), "toStop", d.Get("resumeStop"),
			"delayBefore", d.Get("lastServedDelay"), "stop", d.Get("lastServedStop"), "at", d.Get("lastServedTs"),
			"detail", O("returnMinutes", d.Get("returnMinutes"), "oppositeTripMinutes", d.Get("oppositeTripMinutes"), "records", lenOr0(d.Get("phantoms"))))))
	}
	for _, j := range jumps {
		cases = append(cases, edgeBase("delay_jump", with(j,
			"fromTs", j.Get("beforeTs"), "toTs", j.Get("staleToTs"), "fromStop", j.Get("beforeStop"), "toStop", j.Get("jumpStop"),
			"stop", j.Get("jumpStop"), "at", j.Get("jumpTs"), "sigFromTs", j.Get("beforeTs"), "sigToTs", j.Get("jumpTs"),
			"detail", O("elapsedMins", j.Get("elapsedMins"), "samples", j.Get("staleSampleCount")))))
	}
	for _, b := range backs {
		cases = append(cases, edgeBase("backward_leg", with(b,
			"fromTs", b.Get("lastServedTs"), "toTs", b.Get("staleToTs"), "fromStop", b.Get("lastServedStop"), "toStop", b.Get("lowestStop"),
			"delayBefore", b.Get("lastServedDelay"), "delayAfter", b.Get("lastServedDelay"),
			"stop", or(andFirst(b.Get("staleStops")), b.Get("lowestStop")), "at", b.Get("staleFromTs"),
			"detail", O("stepsBack", b.Get("stepsBack"), "visits", b.Get("visitCount")))))
	}
	for _, c := range clusters {
		nt, _ := c.Get("nextTrip").(*Obj)
		if c.Get("endReason") != "trip_change" || nt == nil {
			continue
		}
		cases = append(cases, edgeBase("trip_change", with(c,
			"fromTs", c.Get("endMomentTs"), "toTs", nt.Get("ts"), "fromStop", c.Get("endStop"), "toStop", nt.Get("stopName"),
			"delayBefore", c.Get("endDelayMins"), "delayAfter", nt.Get("delayMins"), "stop", c.Get("endStop"), "at", c.Get("endMomentTs"),
			"detail", O("silentMinutes", jsRound((jsNumber(nt.Get("ts"))-jsNumber(c.Get("endMomentTs")))/60000)))))
	}
	sortObjs(cases, func(a, b *Obj) float64 { return b.Num("fromTs") - a.Num("fromTs") })
	shown := cases
	if len(shown) > edgeCaseLimit {
		shown = shown[:edgeCaseLimit]
	}
	if len(shown) == 0 {
		return []*Obj{}
	}
	now := float64(nowMs())
	keptMs := r.h.snapshotRetentionHours * 3600 * 1000

	type snapPoint struct {
		ts         float64
		isRealtime bool
	}
	type gpsGapRow struct {
		lostTs     float64
		regainedTs float64
		gapSec     float64
		atTerminal bool
		feedWide   bool
	}

	var hasAnySnapshots bool
	var minRetainedTs float64
	if minRow, err := r.get("SELECT MIN(timestamp) AS minTs FROM vehicle_snapshots"); err == nil && minRow != nil && !isNullish(minRow.Get("minTs")) {
		minRetainedTs = jsNumber(minRow.Get("minTs"))
		hasAnySnapshots = isFinite(minRetainedTs)
	}

	var snapsByVeh map[string][]snapPoint
	if hasAnySnapshots {
		seenVeh := make(map[string]bool, len(shown))
		var vehIDs []string
		minSnapTs := math.Inf(1)
		maxSnapTs := math.Inf(-1)
		for _, c := range shown {
			vidVal := c.Get("vehicleId")
			if !truthy(vidVal) {
				continue
			}
			vid := jsString(vidVal)
			trailFrom := c.Num("fromTs") - snapshotContextMs
			trailTo := c.Num("toTs") + snapshotContextMs
			sigFrom := jsNumber(c.Get("sigFromTs"))
			sigTo := jsNumber(c.Get("sigToTs"))
			need := false
			if isFinite(trailFrom) && isFinite(trailTo) && trailTo >= trailFrom && trailTo >= minRetainedTs {
				need = true
				if trailFrom < minSnapTs {
					minSnapTs = trailFrom
				}
				if trailTo > maxSnapTs {
					maxSnapTs = trailTo
				}
			}
			if isFinite(sigFrom) && isFinite(sigTo) && sigTo >= sigFrom && sigTo >= minRetainedTs {
				need = true
				if sigFrom < minSnapTs {
					minSnapTs = sigFrom
				}
				if sigTo > maxSnapTs {
					maxSnapTs = sigTo
				}
			}
			if need && !seenVeh[vid] {
				seenVeh[vid] = true
				vehIDs = append(vehIDs, vid)
			}
		}
		if len(vehIDs) > 0 && isFinite(minSnapTs) && isFinite(maxSnapTs) {
			if minSnapTs < minRetainedTs {
				minSnapTs = minRetainedTs
			}
			snapsByVeh = make(map[string][]snapPoint, len(vehIDs))
			if err := r.eachChunkedIn(
				vehIDs,
				func(placeholders string) string {
					return `SELECT vehicle_id, timestamp, is_realtime FROM vehicle_snapshots WHERE vehicle_id IN (` + placeholders + `) AND timestamp >= ? AND timestamp <= ? ORDER BY vehicle_id ASC, timestamp ASC`
				},
				[]any{minSnapTs, maxSnapTs},
				func(_ []string, vals []any) bool {
					vid := jsString(vals[0])
					snapsByVeh[vid] = append(snapsByVeh[vid], snapPoint{
						ts:         jsNumber(vals[1]),
						isRealtime: truthy(vals[2]),
					})
					return true
				},
			); err != nil {
				snapsByVeh = nil
			}
		}
	}

	var gapsByVeh map[string][]gpsGapRow
	{
		seenVeh := make(map[string]bool, len(shown))
		var vehIDs []string
		minGapFrom := math.Inf(1)
		maxGapTo := math.Inf(-1)
		for _, c := range shown {
			vidVal := c.Get("vehicleId")
			sigFrom := jsNumber(c.Get("sigFromTs"))
			sigTo := jsNumber(c.Get("sigToTs"))
			if !truthy(vidVal) || !isFinite(sigFrom) || !isFinite(sigTo) || sigTo < sigFrom {
				continue
			}
			vid := jsString(vidVal)
			if !seenVeh[vid] {
				seenVeh[vid] = true
				vehIDs = append(vehIDs, vid)
			}
			if f := sigFrom - signalMarginMs; f < minGapFrom {
				minGapFrom = f
			}
			if t := sigTo + signalMarginMs; t > maxGapTo {
				maxGapTo = t
			}
		}
		if len(vehIDs) > 0 && isFinite(minGapFrom) && isFinite(maxGapTo) {
			gapsByVeh = make(map[string][]gpsGapRow, len(vehIDs))
			if err := r.eachChunkedIn(
				vehIDs,
				func(placeholders string) string {
					return `SELECT vehicle_id, lost_ts, regained_ts, gap_sec, at_terminal, feed_wide FROM gps_gaps WHERE agency_id = '` + mataroAgency.ID + `' AND vehicle_id IN (` + placeholders + `) AND lost_ts >= ? AND lost_ts <= ? AND regained_ts >= ? ORDER BY vehicle_id ASC, lost_ts ASC`
				},
				[]any{minGapFrom - gapMaxMs, maxGapTo, minGapFrom},
				func(_ []string, vals []any) bool {
					vid := jsString(vals[0])
					gapsByVeh[vid] = append(gapsByVeh[vid], gpsGapRow{
						lostTs:     jsNumber(vals[1]),
						regainedTs: jsNumber(vals[2]),
						gapSec:     jsNumber(vals[3]),
						atTerminal: truthy(vals[4]),
						feedWide:   truthy(vals[5]),
					})
					return true
				},
			); err != nil {
				gapsByVeh = nil
			}
		}
	}

	for _, c := range shown {
		vidVal := c.Get("vehicleId")
		vid := jsString(vidVal)
		var n int
		if truthy(vidVal) {
			trailFrom := c.Num("fromTs") - snapshotContextMs
			trailTo := c.Num("toTs") + snapshotContextMs
			if snaps := snapsByVeh[vid]; len(snaps) > 0 && isFinite(trailFrom) && isFinite(trailTo) && trailTo >= trailFrom {
				lo := sort.Search(len(snaps), func(i int) bool { return snaps[i].ts >= trailFrom })
				for i := lo; i < len(snaps) && snaps[i].ts <= trailTo; i++ {
					n++
					if n >= 50 {
						break
					}
				}
			}
		}
		c.Set("gpsPoints", float64(n))
		c.Set("gpsExpired", n == 0 && c.Num("toTs")+snapshotContextMs < now-keptMs)

		sigFrom := jsNumber(c.Get("sigFromTs"))
		sigTo := jsNumber(c.Get("sigToTs"))
		signal := "unknown"
		maxGapSec := 0.0
		if truthy(vidVal) && isFinite(sigFrom) && isFinite(sigTo) && sigTo >= sigFrom {
			lost, stalled, terminal := false, false, false
			gapCount := 0
			gapMaxLost := sigTo + signalMarginMs
			gapMinRegained := sigFrom - signalMarginMs
			for _, g := range gapsByVeh[vid] {
				if g.lostTs > gapMaxLost {
					break
				}
				if g.regainedTs < gapMinRegained {
					continue
				}
				if !g.feedWide && !g.atTerminal {
					lost = true
				}
				if g.feedWide {
					stalled = true
				}
				if g.atTerminal {
					terminal = true
				}
				maxGapSec = jsMathMax(maxGapSec, g.gapSec)
				gapCount++
				if gapCount >= 5 {
					break
				}
			}
			rtSnaps := 0
			if snaps := snapsByVeh[vid]; len(snaps) > 0 {
				lo := sort.Search(len(snaps), func(i int) bool { return snaps[i].ts >= sigFrom })
				for i := lo; i < len(snaps) && snaps[i].ts <= sigTo; i++ {
					if snaps[i].isRealtime {
						rtSnaps++
					}
				}
			}
			switch {
			case lost:
				signal = "lost"
			case stalled:
				signal = "feed_stalled"
			case terminal:
				signal = "terminal"
			case rtSnaps >= 2:
				signal = "kept"
			}
		}
		c.Set("signal", signal)
		c.Set("signalGapSec", maxGapSec)
	}
	return shown
}

// jsMathMax is Math.max(a, b): NaN wins.
func jsMathMax(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	return math.Max(a, b)
}

func emptyDataQuality() *Obj {
	return O("totalRawRows", 0.0, "distinctEpisodes", 0.0, "episodeGapMinutes", float64(episodeGapMs)/60000, "episodesNote", "",
		"rowsWithoutVehicleId", 0.0, "rowsWithoutProvenance", 0.0, "feedTailCap", "")
}

func (r *dbReader) delayDataQuality(hours, lineCode, minDelay any) *Obj {
	ctx, cancel := r.stmtContext()
	defer cancel()
	return delayDataQualityOn(ctx, r.conn, hours, lineCode, minDelay)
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
			wh += " AND (line_code = ? OR line_code = ? OR line_id = ?)"
			wp = append(wp, codeWithL, codeWithoutL, codeWithoutL)
		}
		wh = appendMataroScope(wh, isAll)
		agg, err := getOn(ctx, qr, `SELECT COUNT(*) as n, SUM(CASE WHEN vehicle_id = '' OR vehicle_id IS NULL THEN 1 ELSE 0 END) as noVeh, SUM(CASE WHEN scheduled_time = '' OR scheduled_time IS NULL OR actual_time = '' OR actual_time IS NULL THEN 1 ELSE 0 END) as noProv, COUNT(DISTINCT CASE WHEN vehicle_id != '' AND vehicle_id IS NOT NULL THEN vehicle_id END) as vehIds FROM delay_logs WHERE `+wh, wp...)
		if err != nil {
			return nil, err
		}
		ep, err := getOn(ctx, qr, `
        WITH scoped AS (
          SELECT line_code, stop_name, vehicle_id, timestamp,
            CASE WHEN vehicle_id IS NULL OR vehicle_id = ''
              THEN COALESCE(line_code, '') || '|__novehicle__:' || COALESCE(stop_name, '')
              ELSE COALESCE(line_code, '') || '|veh:' || vehicle_id
            END AS epKey
          FROM delay_logs WHERE `+wh+`
        ),
        marked AS (
          SELECT epKey, timestamp,
            LAG(timestamp) OVER (PARTITION BY epKey ORDER BY timestamp) AS prevTs
          FROM scoped
        )
        SELECT COUNT(*) as n FROM marked WHERE prevTs IS NULL OR (timestamp - prevTs) > ?
      `, append(append([]any{}, wp...), float64(episodeGapMs))...)
		if err != nil {
			return nil, err
		}
		return O(
			"totalRawRows", or(agg.Get("n"), 0.0),
			"rowsWithoutVehicleId", or(agg.Get("noVeh"), 0.0),
			"rowsWithoutProvenance", or(agg.Get("noProv"), 0.0),
			"distinctEpisodes", or(ep.Get("n"), 0.0),
			"episodeGapMinutes", float64(episodeGapMs)/60000,
			"episodesNote", "distinctEpisodes counts groups of consecutive samples that are ≤ 5 min apart, grouped by line+vehicle — the same key and the same boundary inspectDelayIncident uses, so this figure and the drill-down table agree. Rows with no stored vehicle_id (before the 2026-09-19 column existed) fall back to line+stop. It is NOT a count of delay causes.",
			"feedTailCap", "Delays ≥ 25 min appear to be the upstream SIRI feed tail cap, not real-world outliers",
		), nil
	}()
	if err != nil {
		return emptyDataQuality()
	}
	return res
}
