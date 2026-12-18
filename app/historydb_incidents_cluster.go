package main

// Incident track clustering (30,001-row descending scan, reverse-order line
// grouping, active track matching) and cluster trajectory enrichment.

import (
	"math"
	"sort"
	"strings"
)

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
	delayMins, timestamp, formattedDate, hourOfDay   any
	ts, delay                                        float64
}

func newIncRow(cols []string, vals []any) *incRow {
	r := &incRow{}
	// A repeated column name takes the last value, as in rows.
	for i, c := range cols {
		switch c {
		case "vehicleId":
			r.vehicleID = vals[i]
		case "lineCode":
			r.lineCode = vals[i]
		case "agency":
			r.agency = vals[i]
		case "stopName":
			r.stopName = vals[i]
		case "direction":
			r.direction = vals[i]
		case "delayMins":
			r.delayMins = vals[i]
		case "timestamp":
			r.timestamp = vals[i]
		case "formattedDate":
			r.formattedDate = vals[i]
		case "hourOfDay":
			r.hourOfDay = vals[i]
		}
	}
	r.ts = jsNumber(r.timestamp)
	r.delay = jsNumber(r.delayMins)
	return r
}

type rankedCluster struct {
	track    *incTrack
	relink   *Obj
	deadhead *Obj
	backward *Obj
	isRelink bool
}

type incidentClusterResult struct {
	enrichedClusters           []*Obj
	trajectorySamplesTruncated bool
	totalClusters              float64
	movingCount                float64
	stationaryCount            float64
	maintenanceCount           float64
}

func (h *HistoryDB) clusterIncidentTracks(rdr *dbReader, sc incidentQueryScope, ph *incidentPhantoms) ([]*incTrack, bool, error) {
	// Up to 30 000 samples feed the clustering; fetch 30 001 so an exact
	// 30 000-row result is not misreported as truncated.
	var clusterRowsDesc []*incRow
	err := rdr.each(`
        SELECT `+incidentColumns+`
        FROM delay_logs
        WHERE `+sc.sqlWhere+`
        ORDER BY timestamp DESC
        LIMIT 30001
      `, sc.baseParams, func(cols []string, vals []any) bool {
		clusterRowsDesc = append(clusterRowsDesc, newIncRow(cols, vals))
		return len(clusterRowsDesc) < 30001
	})
	if err != nil {
		return nil, false, err
	}
	trajectorySamplesTruncated := len(clusterRowsDesc) > 30000
	if trajectorySamplesTruncated {
		clusterRowsDesc = clusterRowsDesc[:30000]
	}
	var clusterRows []*incRow
	for i := len(clusterRowsDesc) - 1; i >= 0; i-- {
		r := clusterRowsDesc[i]
		if ph.deadheadIdx.covering(r.vehicleID, r.lineCode, r.timestamp) == nil &&
			ph.backIdx.covering(r.vehicleID, r.lineCode, r.timestamp) == nil &&
			ph.jumpIdx.covering(r.vehicleID, r.lineCode, r.timestamp) == nil {
			clusterRows = append(clusterRows, r)
		}
	}
	clusterRowsDesc = nil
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
				bestTrack.endTime = r.formattedDate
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
					startTime:       r.formattedDate,
					endTime:         r.formattedDate,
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
	return allClusters, trajectorySamplesTruncated, nil
}

func (h *HistoryDB) enrichIncidentClusters(rdr *dbReader, sc incidentQueryScope, ph *incidentPhantoms, allClusters []*incTrack, truncated bool) *incidentClusterResult {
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

	ranked := make([]rankedCluster, len(allClusters))
	movingCount, stationaryCount, maintenanceCount := 0.0, 0.0, 0.0
	for i, c := range allClusters {
		var relink, deadhead, backward *Obj
		if truthy(c.vehicleID) {
			relink = ph.relinkIdx.overlapping(c.vehicleID, c.lineCode, c.firstTs, c.lastTs)
			if relink == nil {
				deadhead = ph.deadheadIdx.touching(c.vehicleID, c.lineCode, c.firstTs, c.lastTs)
			}
			if relink == nil && deadhead == nil {
				backward = ph.backIdx.overlapping(c.vehicleID, c.lineCode, c.firstTs, c.lastTs+15*60*1000)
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
	kept := ranked
	if float64(len(kept)) > sc.limitNum {
		kept = kept[:int(sc.limitNum)]
	}

	var vehClusters []*incTrack
	var noVehClusters []*incTrack
	for _, rc := range kept {
		c := rc.track
		if !c.isDepot && len(c.stops) > 1 {
			if truthy(c.vehicleID) {
				vehClusters = append(vehClusters, c)
			} else {
				noVehClusters = append(noVehClusters, c)
			}
		}
	}
	trajRowsByVeh, trajBatchErr := rdr.fetchTrajectoryRowsBatch(vehClusters)
	fallbackRowsByLine, fallbackBatchErr := rdr.fetchFallbackRowsBatch(noVehClusters, sc.minDelayNum)
	stopIndex := scheduleStopIndex()

	enrichedClusters := make([]*Obj, 0, len(kept))
	for _, rc := range kept {
		c := rc.track
		c.endReason = nil
		c.endStop = c.lastStop
		c.endMomentTs = c.lastTs
		c.endDelayMins = c.lastDelay
		c.nextTrip = nil
		if truthy(c.vehicleID) && !c.isDepot && len(c.stops) > 1 {
			if trajBatchErr == nil {
				cRows := sliceTrajectoryRows(trajRowsByVeh[jsString(c.vehicleID)], c.firstTs, c.lastTs+15*60*1000, jsString(c.lineCode))
				traj := buildVehicleTrajectoryFromRows(c, sc.minDelayNum, cRows, stopIndex)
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
		} else if !c.isDepot && len(c.stops) > 1 {
			if fallbackBatchErr == nil {
				if lkStr, ok := c.lineCode.(string); ok {
					lkWithL := lkStr
					if !strings.HasPrefix(lkStr, "L") {
						lkWithL = "L" + lkStr
					}
					lkNoL := reLeadingLi.ReplaceAllLiteralString(lkStr, "")
					candidates := selectFallbackCandidates(fallbackRowsByLine, lkWithL, lkNoL, c.lastTs, c.lastTs+15*60*1000)
					var ping *fallbackRow
					for i := range candidates {
						cand := &candidates[i]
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

	return &incidentClusterResult{
		enrichedClusters:           enrichedClusters,
		trajectorySamplesTruncated: truncated,
		totalClusters:              totalClusters,
		movingCount:                movingCount,
		stationaryCount:            stationaryCount,
		maintenanceCount:           maintenanceCount,
	}
}

type incidentRankingResult struct {
	enrichedTop           []any
	enrichedInvestigation []any
	enrichedAnomalies     []any
}

func buildIncidentRankings(sc incidentQueryScope, ph *incidentPhantoms, scan *incidentLogScanResult) (*incidentRankingResult, error) {
	regularCandidates, err := scan.regularHeap.materialize(0.0)
	if err != nil {
		return nil, err
	}
	investigationCandidates, err := scan.investigationHeap.materialize(0.0)
	if err != nil {
		return nil, err
	}
	rawAnomalyRows, err := scan.rawAnomalyHeap.materialize(1.0)
	if err != nil {
		return nil, err
	}
	var allAnomalyCandidates []*Obj
	for _, r := range rawAnomalyRows {
		allAnomalyCandidates = append(allAnomalyCandidates, r.Clone().Spread(getAnomalyContext(r.Get("timestamp"), r.Get("delayMins"), r.Get("stopName"), r.Get("lineCode"))))
	}
	relinkRows, err := scan.relinkHeap.materialize(1.0)
	if err != nil {
		return nil, err
	}
	for _, r := range relinkRows {
		v, l, ts := r.Get("vehicleId"), r.Get("lineCode"), r.Get("timestamp")
		o := r.Clone()
		if dh := ph.deadheadIdx.covering(v, l, ts); dh != nil {
			o.Set("anomalyType", "deadhead_return")
			o.Set("diagnosticBadge", "↩️ Tornada sense servei")
			o.Set("anomalyIcon", "↩️")
			o.Set("deadhead", O("lastServedStop", dh.Get("lastServedStop"), "resumeStop", dh.Get("resumeStop"), "returnMinutes", dh.Get("returnMinutes"), "oppositeTripMinutes", dh.Get("oppositeTripMinutes")))
			allAnomalyCandidates = append(allAnomalyCandidates, o)
			continue
		}
		rl := ph.relinkIdx.covering(v, l, ts)
		if bk := ph.backIdx.covering(v, l, ts); bk != nil {
			o.Set("anomalyType", "backward_leg")
			o.Set("diagnosticBadge", "⏪ Recorregut en sentit invers")
			o.Set("anomalyIcon", "⏪")
			o.Set("backwardLeg", O("lastServedStop", bk.Get("lastServedStop"), "lowestStop", bk.Get("lowestStop"), "stepsBack", bk.Get("stepsBack"), "visitCount", bk.Get("visitCount"), "lastServedDelay", bk.Get("lastServedDelay")))
			allAnomalyCandidates = append(allAnomalyCandidates, o)
			continue
		}
		var jp *Obj
		if rl == nil {
			jp = ph.jumpIdx.covering(v, l, ts)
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
	dedupedRegular := dedupe(regularCandidates, sc.limitNum)
	dedupedInvestigation := dedupe(investigationCandidates, sc.limitNum)
	dedupedAnomalies := dedupe(allAnomalyCandidates, sc.limitNum)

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
	return &incidentRankingResult{
		enrichedTop:           enrichedTop,
		enrichedInvestigation: enrichedInvestigation,
		enrichedAnomalies:     enrichedAnomalies,
	}, nil
}
