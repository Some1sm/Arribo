package main

// Port of src/historyDb.js: getDelayIncidents, _buildVehicleTrajectory,
// _signalEvidence, _buildEdgeCases, _snapshotTrail, _delayDataQuality.

import (
	"container/heap"
	"log"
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
		heap.Push(h, c)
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
	lineCode := optOr(opts, "lineCode", "all")
	hours := optOr(opts, "hours", 168.0)
	limit := optOr(opts, "limit", 20.0)
	minDelay := optOr(opts, "minDelay", 5.0)
	if !h.ensureOpen() {
		return incidentsShell(lineCode, hours, minDelay, false)
	}
	res, err := h.delayIncidents(lineCode, hours, limit, minDelay)
	if err != nil {
		log.Printf("[HistoryDB] getDelayIncidents error: %s", err.Error())
		return incidentsShell(lineCode, hours, minDelay, true)
	}
	return res
}

type incidentQueryScope struct {
	hoursNum     float64
	limitNum     float64
	minDelayNum  float64
	cutoff       float64
	isAll        bool
	codeWithL    string
	codeWithoutL string
	sqlWhere     string
	baseParams   []any
}

type incidentPhantoms struct {
	relinks       []*Obj
	deadheads     []*Obj
	jumps         []*Obj
	backs         []*Obj
	relinkIdx     *anomalyIndex
	deadheadIdx   *anomalyIndex
	jumpIdx       *anomalyIndex
	backIdx       *anomalyIndex
	allWindowsIdx *anomalyIndex
}

type incidentStopCountAgg struct {
	stopName any
	key      string
	cnt      float64
}

type incidentVisitSummary struct {
	hasVisits    bool
	worstStopRow *Obj
	worstHourRow *Obj
	worstBasis   string
}

type incidentLogScanResult struct {
	agg               *Obj
	regularHeap       *incidentTopKHeap
	investigationHeap *incidentTopKHeap
	rawAnomalyHeap    *incidentTopKHeap
	relinkHeap        *incidentTopKHeap
	worstStopRow      *Obj
	worstHourRow      *Obj
}

func resolveIncidentScope(lineCode, hours, limit, minDelay any) incidentQueryScope {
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

	sqlWhere := "timestamp >= ? AND delay_mins >= ?"
	baseParams := []any{cutoff, minDelayNum}
	if !isAll {
		sqlWhere += mataroAgencySQL + " AND line_code IN (?, ?)"
		baseParams = append(baseParams, codeWithL, codeWithoutL)
	}
	sqlWhere = appendMataroScope(sqlWhere, isAll)

	return incidentQueryScope{
		hoursNum:     hoursNum,
		limitNum:     limitNum,
		minDelayNum:  minDelayNum,
		cutoff:       cutoff,
		isAll:        isAll,
		codeWithL:    codeWithL,
		codeWithoutL: codeWithoutL,
		sqlWhere:     sqlWhere,
		baseParams:   baseParams,
	}
}

func (r *dbReader) loadIncidentPhantoms(sc incidentQueryScope) (*incidentPhantoms, error) {
	ls := lineScope{since: sc.cutoff, until: float64(nowMs())}
	if sc.isAll {
		ls.lineWhereSQL = mataroScopeSQL
	} else {
		ls.lineWhereSQL = mataroAgencySQL + " AND line_code IN (?, ?)"
		ls.lineParams = []any{sc.codeWithL, sc.codeWithoutL}
	}
	ph, err := r.findPhantomStretches(ls)
	if err != nil {
		return nil, err
	}
	if err := r.setRelinkWindows(ph.windows); err != nil {
		return nil, err
	}
	return &incidentPhantoms{
		relinks:       ph.relinks,
		deadheads:     ph.deadheads,
		jumps:         ph.jumps,
		backs:         ph.backs,
		relinkIdx:     newAnomalyIndex(ph.relinks, "staleFromTs", "staleToTs"),
		deadheadIdx:   newDeadheadIndex(ph.deadheads),
		jumpIdx:       newAnomalyIndex(ph.jumps, "staleFromTs", "staleToTs"),
		backIdx:       newAnomalyIndex(ph.backs, "staleFromTs", "staleToTs"),
		allWindowsIdx: newAnomalyIndex(ph.windows, "staleFromTs", "staleToTs"),
	}, nil
}

func (r *dbReader) aggregateIncidentVisits(sc incidentQueryScope) (*incidentVisitSummary, error) {
	visitLineWhere := mataroVisitsScopeSQL
	var visitLineParams []any
	var visitCode any
	if !sc.isAll {
		visitLineWhere = mataroAgencySQL + " AND line_code IN (?, ?)"
		visitLineParams = []any{sc.codeWithL, sc.codeWithoutL}
		visitCode = sc.codeWithL
	}
	vf, err := r.serviceFilter(serviceFilterOpts{since: sc.cutoff, until: float64(nowMs()), lineCode: visitCode, tables: []string{"visits"}, windowsReady: true})
	if err != nil {
		return nil, err
	}
	visitServiceWhere := "last_ts >= ? AND " + validDelaySQL + visitLineWhere + vf.visits

	type hourVisitAgg struct {
		hourOfDay string
		visits    float64
		cnt       float64
	}
	var totalVisits float64
	visitStopCounts := map[string]*incidentStopCountAgg{}
	visitHourCounts := map[string]*hourVisitAgg{}
	visitArgs := make([]any, 0, 2+len(visitLineParams))
	visitArgs = append(visitArgs, sc.minDelayNum, sc.cutoff)
	visitArgs = append(visitArgs, visitLineParams...)
	err = r.each(`
          SELECT
            stop_name as stopName,
            madrid_hour(last_ts) as hourOfDay,
            COUNT(*) as visits,
            SUM(CASE WHEN delay_mins >= ? THEN 1 ELSE 0 END) as lateCnt
          FROM stop_visits
          WHERE `+visitServiceWhere+`
          GROUP BY stop_name, hourOfDay
        `, visitArgs, func(_ []string, vals []any) bool {
		stopName := vals[0]
		hourOfDay := jsString(vals[1])
		visits := jsNumber(or(vals[2], 0.0))
		lateCnt := jsNumber(or(vals[3], 0.0))
		totalVisits += visits
		if lateCnt > 0 {
			sk := valueKey(stopName)
			sa := visitStopCounts[sk]
			if sa == nil {
				sa = &incidentStopCountAgg{stopName: stopName, key: sk}
				visitStopCounts[sk] = sa
			}
			sa.cnt += lateCnt
		}
		ha := visitHourCounts[hourOfDay]
		if ha == nil {
			ha = &hourVisitAgg{hourOfDay: hourOfDay}
			visitHourCounts[hourOfDay] = ha
		}
		ha.visits += visits
		ha.cnt += lateCnt
		return true
	})
	if err != nil {
		return nil, err
	}

	out := &incidentVisitSummary{
		hasVisits:  totalVisits > 0,
		worstBasis: "samples",
	}
	if !out.hasVisits {
		return out, nil
	}
	out.worstBasis = "visits"
	var bestStop *incidentStopCountAgg
	for _, sa := range visitStopCounts {
		if sa.cnt <= 0 {
			continue
		}
		if bestStop == nil || sa.cnt > bestStop.cnt || (sa.cnt == bestStop.cnt && sa.key < bestStop.key) {
			bestStop = sa
		}
	}
	if bestStop != nil {
		out.worstStopRow = O("stopName", bestStop.stopName, "cnt", bestStop.cnt)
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
		out.worstHourRow = O(
			"hourOfDay", chosenHour.hourOfDay,
			"visits", chosenHour.visits,
			"cnt", chosenHour.cnt,
			"latePct", jsRound(chosenHour.cnt/chosenHour.visits*100),
		)
	}
	return out, nil
}

func (r *dbReader) scanIncidentDelayLogs(sc incidentQueryScope, ph *incidentPhantoms, visits *incidentVisitSummary) (*incidentLogScanResult, error) {
	regularHeap := newIncidentTopKHeap(3000)
	investigationHeap := newIncidentTopKHeap(2000)
	rawAnomalyHeap := newIncidentTopKHeap(2000)
	relinkHeap := newIncidentTopKHeap(2000)

	var (
		aggTotalCount            float64
		aggMaxDelay              float64
		aggHasMaxDelay           bool
		aggMaxCommercialDelay    float64
		aggHasMaxCommercialDelay bool
		aggNonRealtimeCount      float64
		fallbackStopCounts       map[string]*incidentStopCountAgg
		fallbackHourCounts       map[string]float64
		scanSeq                  int
		scanErr                  error
	)
	if !visits.hasVisits {
		fallbackStopCounts = map[string]*incidentStopCountAgg{}
		fallbackHourCounts = map[string]float64{}
	}

	err := r.each(`
        SELECT `+incidentRawColumns+`
        FROM delay_logs
        WHERE `+sc.sqlWhere+`
      `, sc.baseParams, func(_ []string, vals []any) bool {
		tsVal := vals[10]
		delayVal := vals[8]
		stopNameVal := vals[6]
		lineCodeVal := vals[3]
		vehicleIDVal := vals[1]
		delayNum := jsNumber(delayVal)
		tsNum := jsNumber(tsVal)
		cand := incidentCand{
			id:         vals[0],
			vehicleID:  vehicleIDVal,
			lineID:     vals[2],
			lineCode:   lineCodeVal,
			agency:     vals[4],
			stopID:     vals[5],
			stopName:   stopNameVal,
			direction:  vals[7],
			delayMins:  delayVal,
			isRealTime: vals[9],
			timestamp:  tsVal,
			delay:      delayNum,
			ts:         tsNum,
			seq:        scanSeq,
		}
		scanSeq++

		if isTelemetryAnomalyAny(tsVal, delayVal, stopNameVal, lineCodeVal) {
			rawAnomalyHeap.consider(cand)
			return true
		}
		if ph.allWindowsIdx.covering(vehicleIDVal, lineCodeVal, tsVal) != nil {
			relinkHeap.consider(cand)
			return true
		}

		aggTotalCount++
		if !aggHasMaxDelay || delayNum > aggMaxDelay {
			aggMaxDelay = delayNum
			aggHasMaxDelay = true
		}
		if delayNum < incidentSevereDelayMin {
			if !aggHasMaxCommercialDelay || delayNum > aggMaxCommercialDelay {
				aggMaxCommercialDelay = delayNum
				aggHasMaxCommercialDelay = true
			}
		}
		if !isNullish(vals[9]) && jsNumber(vals[9]) == 0 {
			aggNonRealtimeCount++
		}
		if !visits.hasVisits {
			sk := valueKey(stopNameVal)
			sa := fallbackStopCounts[sk]
			if sa == nil {
				sa = &incidentStopCountAgg{stopName: stopNameVal, key: sk}
				fallbackStopCounts[sk] = sa
			}
			sa.cnt++
			hr, herr := madridHourAny(tsVal)
			if herr != nil {
				scanErr = herr
				return false
			}
			fallbackHourCounts[hr]++
		}
		if delayNum < incidentSevereDelayMin {
			regularHeap.consider(cand)
		} else {
			investigationHeap.consider(cand)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	if scanErr != nil {
		return nil, scanErr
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

	worstStopRow := visits.worstStopRow
	worstHourRow := visits.worstHourRow
	if !visits.hasVisits {
		var bestStop *incidentStopCountAgg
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

	return &incidentLogScanResult{
		agg:               agg,
		regularHeap:       regularHeap,
		investigationHeap: investigationHeap,
		rawAnomalyHeap:    rawAnomalyHeap,
		relinkHeap:        relinkHeap,
		worstStopRow:      worstStopRow,
		worstHourRow:      worstHourRow,
	}, nil
}

func (h *HistoryDB) assembleDelayIncidentsResponse(
	rdr *dbReader,
	lineCode any,
	sc incidentQueryScope,
	ph *incidentPhantoms,
	visits *incidentVisitSummary,
	scan *incidentLogScanResult,
	rankings *incidentRankingResult,
	clusters *incidentClusterResult,
) *Obj {
	edgeCases := rdr.buildEdgeCases(ph.relinks, ph.deadheads, ph.jumps, ph.backs, clusters.enrichedClusters)

	worstHourStr := "--:00"
	worstHourTag := ""
	if scan.worstHourRow != nil && !isNullish(scan.worstHourRow.Get("hourOfDay")) {
		worstHourStr = padStart(jsString(scan.worstHourRow.Get("hourOfDay")), 2, "0") + ":00"
		worstHourTag = getHourlyTrafficContext(parseIntJS(scan.worstHourRow.Get("hourOfDay"))).Tag
	}
	trueMaxDelay := or(scan.agg.Get("maxDelay"), 0.0)
	var commercialMaxDelay any
	if !isNullish(scan.agg.Get("maxCommercialDelay")) {
		commercialMaxDelay = scan.agg.Get("maxCommercialDelay")
	}
	maxDelayIsFromInvestigationTier := jsNumber(trueMaxDelay) >= incidentSevereDelayMin && commercialMaxDelay == nil

	totalCount := or(scan.agg.Get("totalCount"), 0.0)
	var nonRealtimeSamplePct any
	if jsNumber(totalCount) > 0 {
		nonRealtimeSamplePct = jsRound(jsNumber(or(scan.agg.Get("nonRealtimeCount"), 0.0))/jsNumber(scan.agg.Get("totalCount"))*1000) / 10
	}
	var worstStop, worstStopCount any = "Cap", 0.0
	if scan.worstStopRow != nil {
		worstStop = or(scan.worstStopRow.Get("stopName"), "Cap")
		worstStopCount = or(scan.worstStopRow.Get("cnt"), 0.0)
	}
	var worstHourLatePct any
	if scan.worstHourRow != nil && !scan.worstHourRow.IsUndef("latePct") {
		worstHourLatePct = scan.worstHourRow.Get("latePct")
	}
	movingPct := 0.0
	if clusters.totalClusters > 0 {
		movingPct = jsRound(clusters.movingCount / clusters.totalClusters * 100)
	}
	incidentTrips := clusters.enrichedClusters
	if float64(len(incidentTrips)) > sc.limitNum {
		incidentTrips = incidentTrips[:int(sc.limitNum)]
	}
	lineOut := sc.codeWithL
	if sc.isAll {
		lineOut = "ALL"
	}
	return O(
		"lineCode", lineOut,
		"hoursAnalyzed", sc.hoursNum,
		"minDelayThreshold", sc.minDelayNum,
		"summary", O(
			"totalRecordedIncidents", totalCount,
			"rawSamplesOverThreshold", totalCount,
			"listedCommercialEpisodes", float64(len(rankings.enrichedTop)),
			"commercialEpisodeLimit", sc.limitNum,
			"trajectorySamplesTruncated", clusters.trajectorySamplesTruncated,
			"kpiBasis", "totalRecordedIncidents / rawSamplesOverThreshold count RAW SAMPLES at or above the threshold; topIncidents and investigationIncidents are those same samples DEDUPED into per-trip episodes (20-minute sliding window, keyed by line+vehicle, or line+stop when vehicle_id is missing). listedCommercialEpisodes is that deduped list after the per-list limit.",
			"maxDelayMins", trueMaxDelay,
			"maxCommercialDelayMins", commercialMaxDelay,
			"maxDelayIsFromInvestigationTier", maxDelayIsFromInvestigationTier,
			"nonRealtimeSampleCount", or(scan.agg.Get("nonRealtimeCount"), 0.0),
			"nonRealtimeSamplePct", nonRealtimeSamplePct,
			"worstStop", worstStop,
			"worstStopCount", worstStopCount,
			"worstBasis", visits.worstBasis,
			"worstHourLatePct", worstHourLatePct,
			"worstHour", worstHourStr,
			"worstHourTag", worstHourTag,
			"movingCount", clusters.movingCount,
			"stationaryCount", clusters.stationaryCount,
			"maintenanceCount", clusters.maintenanceCount,
			"movingPct", movingPct,
			"investigationCount", float64(len(rankings.enrichedInvestigation)),
			"tripRelinkEpisodes", float64(len(ph.relinks)),
			"deadheadReturns", float64(len(ph.deadheads)),
			"delayJumps", float64(len(ph.jumps)),
			"backwardLegs", float64(len(ph.backs)),
			"dataQuality", rdr.delayDataQuality(sc.hoursNum, lineCode, sc.minDelayNum),
		),
		"topIncidents", rankings.enrichedTop,
		"investigationIncidents", rankings.enrichedInvestigation,
		"telemetryAnomalies", rankings.enrichedAnomalies,
		"incidentTrips", objsToAny(incidentTrips),
		"edgeCases", objsToAny(edgeCases),
		"snapshotRetentionHours", h.snapshotRetentionHours,
	)
}

func (h *HistoryDB) delayIncidents(lineCode, hours, limit, minDelay any) (*Obj, error) {
	sc := resolveIncidentScope(lineCode, hours, limit, minDelay)

	rdr, err := h.acquireReader()
	if err != nil {
		return nil, err
	}
	defer rdr.close()

	ph, err := rdr.loadIncidentPhantoms(sc)
	if err != nil {
		return nil, err
	}
	visits, err := rdr.aggregateIncidentVisits(sc)
	if err != nil {
		return nil, err
	}
	scan, err := rdr.scanIncidentDelayLogs(sc, ph, visits)
	if err != nil {
		return nil, err
	}
	rankings, err := buildIncidentRankings(sc, ph, scan)
	if err != nil {
		return nil, err
	}
	allClusters, truncated, err := h.clusterIncidentTracks(rdr, sc, ph)
	if err != nil {
		return nil, err
	}
	clusters := h.enrichIncidentClusters(rdr, sc, ph, allClusters, truncated)
	return h.assembleDelayIncidentsResponse(rdr, lineCode, sc, ph, visits, scan, rankings, clusters), nil
}
