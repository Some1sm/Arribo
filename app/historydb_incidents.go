package main

// Port of src/historyDb.js: getDelayIncidents, _buildVehicleTrajectory,
// _signalEvidence, _buildEdgeCases, _snapshotTrail, _delayDataQuality.

import (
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
		visitStopCounts                                         = map[sql.NullString]*stopCountAgg{}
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
		clusterRowsDesc                                         []incRow
		vehicles                                                []string // of clusterRowsDesc
		dataQualityAcc                                          delayDataQualityAcc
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
		x, err := rdr.newRowExcluder(allWindowsIdx)
		if err != nil {
			return err
		}
		var hourCache madridHourCache
		err = rdr.eachVisit(visitScan{rowScope: rowScope{since: cutoff, until: now, where: visitLineWhere, args: visitLineParams}}, func(v *visitRow) error {
			if x.visit(v) {
				return nil
			}
			_, hourOfDay, _, lookupErr := hourCache.lookupFloat(v.lastTs, true)
			if lookupErr != nil {
				return lookupErr
			}
			totalVisits++
			var lateCnt float64
			if v.delay >= minDelayNum {
				lateCnt = 1
				sa := visitStopCounts[v.kind.stopName]
				if sa == nil {
					stopNameAny := nullStrToAny(v.kind.stopName)
					sa = &stopCountAgg{stopName: stopNameAny, key: valueKey(stopNameAny)}
					visitStopCounts[v.kind.stopName] = sa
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
			return nil
		})
		if err != nil {
			return err
		}

		hasVisits = totalVisits > 0
		if !hasVisits {
			fallbackStopCounts = map[string]*stopCountAgg{}
			fallbackHourCounts = map[string]float64{}
		}

		newest := newestIncRows(30001)
		scope := rowScope{since: cutoff, until: now, where: visitLineWhere, args: visitLineParams, minDelay: minDelayNum, hasMinDelay: true}
		if isAll {
			scope.where = mataroScopeSQL
		}
		if err := rdr.eachDelay(delayScan{rowScope: scope, withTimes: true}, func(d *delayRow) error {
			dataQualityAcc.addDelay(d)
			newest.add(d)
			if telemetryAnomaly(d.ts, d.delay, d.kind.depot, d.kind.lineAny) {
				rawAnomalyHeap.offer(d)
				return nil
			}
			if d.vehicleID != "" && x.phantomDelay(d) {
				relinkHeap.offer(d)
				return nil
			}
			aggTotalCount++
			if !aggHasMaxDelay || d.delay > aggMaxDelay {
				aggMaxDelay, aggHasMaxDelay = d.delay, true
			}
			if d.delay < incidentSevereDelayMin {
				if !aggHasMaxCommercialDelay || d.delay > aggMaxCommercialDelay {
					aggMaxCommercialDelay, aggHasMaxCommercialDelay = d.delay, true
				}
			}
			if d.kind.isRealtime.valid && d.kind.isRealtime.f == 0 {
				aggNonRealtimeCount++
			}
			if !hasVisits {
				sk := "null"
				if d.kind.stopName.Valid {
					sk = "s" + d.kind.stopName.String
				}
				sa := fallbackStopCounts[sk]
				if sa == nil {
					sa = &stopCountAgg{stopName: d.kind.stopNameAny, key: sk}
					fallbackStopCounts[sk] = sa
				}
				sa.cnt++
				_, hr, _, err := hourCache.lookupFloat(d.ts, true)
				if err != nil {
					return err
				}
				fallbackHourCounts[hr]++
			}
			if d.delay < incidentSevereDelayMin {
				regularHeap.offer(d)
			} else {
				investigationHeap.offer(d)
			}
			return nil
		}); err != nil {
			return err
		}

		// Up to 30 000 samples feed the clustering; 30 001 are kept so an exact
		// 30 000-row result is not misreported as truncated.
		clusterRowsDesc, vehicles = newest.sorted(), newest.vehicles
		return nil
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
		o.Set("diagnosticBadge", "🔀 Viatge canviat al sistema de l'operador")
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
		o.Set("trafficTag", "🔎 Sense comprovar")
		o.Set("trafficIcon", "🔬")
		o.Set("investigationReason", "Retard de 25 min o més: pot ser real o un error de dades, no ho hem comprovat")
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
		vehStr, lineStr := vehicles[r.vehicle], r.kind.lineCode.String
		if !(vehStr != "" && (deadheadIdx.hasCovering(vehStr, lineStr, r.ts) ||
			backIdx.hasCovering(vehStr, lineStr, r.ts) ||
			jumpIdx.hasCovering(vehStr, lineStr, r.ts))) {
			clusterRows = append(clusterRows, r)
		}
	}
	sort.SliceStable(clusterRows, func(i, j int) bool {
		a, b := clusterRows[i], clusterRows[j]
		return orF(float64(localeCompareJS(jsString(a.kind.lineAny), jsString(b.kind.lineAny), false)), a.ts-b.ts) < 0
	})

	byLine := newJSMap()
	for _, r := range clusterRows {
		k := valueKey(r.kind.lineAny)
		cur, _ := byLine.Get(k)
		list, _ := cur.([]*incRow)
		byLine.Set(k, append(list, r))
	}
	var allClusters []*incTrack
	for _, key := range byLine.Keys() {
		cur, _ := byLine.Get(key)
		rows := cur.([]*incRow)
		lk := rows[0].kind.lineAny
		var activeTracks []*incTrack
		for _, r := range rows {
			rts := r.ts
			rDelay, rVehicle := r.delay, vehicles[r.vehicle]
			isDepotHour := isOutsideRevenueService(r.kind.lineAny, rts)
			for i := len(activeTracks) - 1; i >= 0; i-- {
				t := activeTracks[i]
				gap := rts - t.lastTs
				dur := rts - t.firstTs
				newTrip := truthy(t.vehicleID) && rVehicle != "" && strictEq(t.vehicleID, rVehicle) &&
					truthy(t.direction) && truthy(r.kind.directionAny) && jsString(t.direction) != jsString(r.kind.directionAny)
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
				if rVehicle != "" && truthy(t.vehicleID) {
					if strictEq(rVehicle, t.vehicleID) {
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
				if dv := h.stopDistanceAny(t.lastStop, r.kind.stopNameAny); dv != nil {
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
				if !truthy(bestTrack.direction) && truthy(r.kind.directionAny) {
					bestTrack.direction = r.kind.directionAny
				}
				bestTrack.sampleCount++
				bestTrack.delaySum += rDelay
				bestTrack.lastDelay = boxNumber(r.delay)
				if rVehicle != "" && !truthy(bestTrack.vehicleID) {
					bestTrack.vehicleID = rVehicle
				}
				if rDelay > bestTrack.maxDelay {
					bestTrack.maxDelay = rDelay
				}
				if !includesAny(bestTrack.stops, r.kind.stopNameAny) {
					bestTrack.stops = append(bestTrack.stops, r.kind.stopNameAny)
					bestTrack.stopProgression = append(bestTrack.stopProgression, O("stopName", r.kind.stopNameAny, "delayMins", boxNumber(r.delay), "isRecovered", false))
				} else if n := len(bestTrack.stopProgression); n > 0 {
					lastEntry := bestTrack.stopProgression[n-1]
					if strictEq(lastEntry.Get("stopName"), r.kind.stopNameAny) && rDelay > lastEntry.Num("delayMins") {
						lastEntry.Set("delayMins", boxNumber(r.delay))
					}
				}
				bestTrack.lastStop = r.kind.stopNameAny
			} else {
				hourOfDay, err := madridHourAny(rts)
				if err != nil {
					return nil, err
				}
				activeTracks = append(activeTracks, &incTrack{
					vehicleID:       rVehicle,
					lineCode:        lk,
					agency:          r.kind.agencyAny,
					direction:       or(r.kind.directionAny, ""),
					closeReason:     nil,
					firstTs:         rts,
					lastTs:          rts,
					hourOfDay:       hourOfDay,
					maxDelay:        rDelay,
					delaySum:        rDelay,
					lastDelay:       boxNumber(r.delay),
					sampleCount:     1,
					stops:           []any{r.kind.stopNameAny},
					stopProgression: []*Obj{O("stopName", r.kind.stopNameAny, "delayMins", boxNumber(r.delay), "isRecovered", false)},
					firstStop:       r.kind.stopNameAny,
					lastStop:        r.kind.stopNameAny,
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
		incidentType, incidentTypeLabel := "traffic", "🚌 En ruta"
		if isDepot {
			incidentType, incidentTypeLabel = "maintenance", "🔧 Fora de l'horari de servei"
		} else if !isMovingTraffic {
			incidentType, incidentTypeLabel = "layover", "⏱️ Regulació / Capçalera"
		}
		if relink != nil && !isDepot {
			incidentType, incidentTypeLabel = "trip_relink", "🔀 Viatge canviat al sistema de l'operador"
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
			"startTime", clusterTime(c.firstTs),
			"startTs", c.firstTs,
			"endTs", c.lastTs,
			"endTime", clusterTime(c.lastTs),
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
			"dataQuality", dataQualityAcc.build(),
		),
		"topIncidents", enrichedTop,
		"investigationIncidents", enrichedInvestigation,
		"telemetryAnomalies", enrichedAnomalies,
		"incidentTrips", objsToAny(incidentTrips),
		"edgeCases", objsToAny(edgeCases),
		"snapshotRetentionHours", h.snapshotRetentionHours,
	), nil
}

// jsMathMax is Math.max(a, b): NaN wins.
func jsMathMax(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	return math.Max(a, b)
}

func clusterTime(ts float64) any {
	s, err := madridDatetimeAny(ts)
	if err != nil {
		return nil
	}
	return s
}
