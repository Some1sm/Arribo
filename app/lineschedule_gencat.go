package main

// The Generalitat's timetable for a line of Moventis.

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// gencatBusScheduleAliases maps normalized Moventis line codes (Maresme and
// Lleida interurban) to the normalized route code published in the Generalitat
// interurban GTFS feed when the two differ (e.g. C-15 -> 845, C-17 -> 847,
// C-19 -> 848, 805 -> "803 804 805", 807 -> "807 c9", 120 -> l0425,
// 121 -> l0271, 122 -> l0756, 401 -> l0755).
var gencatBusScheduleAliases = map[string]string{
	"c15": "845",
	"c17": "847",
	"c19": "848",
	"805": "803 804 805",
	"807": "807 c9",
	"120": "l0425",
	"121": "l0271",
	"122": "l0756",
	"401": "l0755",
}

type gencatScheduleEntry struct {
	route         rtRoute
	prof          *rtLineProfile
	distinctStops [][2]float64
	bounds        GeoBounds
	dedicatedOps  []string
}

type gencatScheduleIndex struct {
	byCode   map[string][]*gencatScheduleEntry
	byAgency map[string][]*gencatScheduleEntry
}

var (
	gencatSchedIdxMu    sync.RWMutex
	gencatSchedIdxCache = map[*rtCatalogOp]*gencatScheduleIndex{}
)

// buildGencatScheduleIndex indexes gencat_bus routes for stop-verified
// schedule matching. Multi-code display names (e.g. "551 553", "591 BUC",
// "470 L5") are split via gencatNormCodeCandidates, raw r.Code is indexed as
// an exact key for explicit aliases in gencatBusScheduleAliases, and leading
// L0/0 prefixes are stripped ONLY when r.sourceCode() equals r.Code so
// internal concession IDs (e.g. L0618 for B1) never alias unrelated lines.
func buildGencatScheduleIndex(op *rtCatalogOp) *gencatScheduleIndex {
	if op == nil || len(op.Lines) == 0 {
		return nil
	}
	idx := &gencatScheduleIndex{
		byCode:   make(map[string][]*gencatScheduleEntry, len(op.Lines)*2),
		byAgency: map[string][]*gencatScheduleEntry{},
	}
	addCode := func(k string, entry *gencatScheduleEntry) {
		if k == "" {
			return
		}
		for _, existing := range idx.byCode[k] {
			if existing.route.Code == entry.route.Code {
				return
			}
		}
		idx.byCode[k] = append(idx.byCode[k], entry)
	}
	for _, r := range op.Lines {
		if r.Code == "" {
			continue
		}
		p := op.Profiles[r.Code]
		if p == nil || len(p.Directions) == 0 {
			continue
		}
		distinct := dedupGeoPoints(profileStopPoints(p), gencatStopDedupRadiusKm)
		var bounds GeoBounds
		if len(distinct) > 0 {
			bounds = geoBoundsForPoints(distinct, gencatStopBoundsPadDeg)
		}
		dedicatedOps := gencatSubAgencyToDedicatedOperator(r.SubAgency)
		entry := &gencatScheduleEntry{
			route:         r,
			prof:          p,
			distinctStops: distinct,
			bounds:        bounds,
			dedicatedOps:  dedicatedOps,
		}
		disp := r.sourceCode()
		for _, cand := range gencatNormCodeCandidates(disp) {
			addCode(cand, entry)
		}
		// Always index exact raw r.Code for explicit aliases in gencatBusScheduleAliases.
		addCode(ambNormLine(r.Code), entry)
		// Strip L0 / leading zeros only when the route has no separate display code.
		if strings.EqualFold(strings.TrimSpace(disp), strings.TrimSpace(r.Code)) {
			codeTrim := strings.TrimSpace(r.Code)
			if len(codeTrim) > 1 && (codeTrim[0] == 'L' || codeTrim[0] == 'l') && codeTrim[1] >= '0' && codeTrim[1] <= '9' {
				if trimmed := strings.TrimLeft(codeTrim[1:], "0"); trimmed != "" {
					addCode(ambNormLine(trimmed), entry)
				}
			} else if trimmed := strings.TrimLeft(codeTrim, "0"); trimmed != "" && trimmed != codeTrim {
				addCode(ambNormLine(trimmed), entry)
			}
		}
		for _, dedicatedOp := range dedicatedOps {
			if dedicatedOp != "" {
				idx.byAgency[dedicatedOp] = append(idx.byAgency[dedicatedOp], entry)
			}
		}
	}
	return idx
}

func cachedGencatScheduleIndex(op *rtCatalogOp) *gencatScheduleIndex {
	if op == nil {
		return nil
	}
	gencatSchedIdxMu.RLock()
	idx := gencatSchedIdxCache[op]
	gencatSchedIdxMu.RUnlock()
	if idx != nil {
		return idx
	}
	if idx = buildGencatScheduleIndex(op); idx == nil {
		return nil
	}
	gencatSchedIdxMu.Lock()
	defer gencatSchedIdxMu.Unlock()
	if existing := gencatSchedIdxCache[op]; existing != nil {
		return existing
	}
	if len(gencatSchedIdxCache) > 0 {
		liveOps := liveRTCatalogOps()
		for k := range gencatSchedIdxCache {
			if _, live := liveOps[k]; !live {
				delete(gencatSchedIdxCache, k)
			}
		}
	}
	gencatSchedIdxCache[op] = idx
	return idx
}

type stopOverlapMetrics struct {
	matchedCount int
	overlapRatio float64
	medianDistKm float64
}

func geoBoundsDisjoint(a, b GeoBounds) bool {
	return a.MaxLat < b.MinLat || a.MinLat > b.MaxLat || a.MaxLon < b.MinLon || a.MinLon > b.MaxLon
}

// computeStopOverlap measures distinct stop overlap within gencatStopMatchRadiusKm
// (0.5 km) between two already-deduplicated stop coordinate sets. Counting
// min(srcMatched, candMatched) prevents two nearby platforms at a single shared
// hub from falsely counting as 2 distinct overlapping corridor stops.
func computeStopOverlap(srcStops [][2]float64, srcBounds GeoBounds, candStops [][2]float64, candBounds GeoBounds) stopOverlapMetrics {
	if len(srcStops) == 0 || len(candStops) == 0 || geoBoundsDisjoint(srcBounds, candBounds) {
		return stopOverlapMetrics{}
	}
	candMatchedFlags := make([]bool, len(candStops))
	var dists []float64
	srcMatched := 0
	for _, sp := range srcStops {
		if !candBounds.contains(sp[0], sp[1]) {
			continue
		}
		bestIdx := -1
		bestDist := gencatStopMatchRadiusKm + 1
		for ci, cp := range candStops {
			if d := haversineKm(sp[0], sp[1], cp[0], cp[1]); d <= gencatStopMatchRadiusKm && d < bestDist {
				bestDist = d
				bestIdx = ci
			}
		}
		if bestIdx >= 0 {
			srcMatched++
			candMatchedFlags[bestIdx] = true
			dists = append(dists, bestDist)
		}
	}
	if srcMatched == 0 {
		return stopOverlapMetrics{}
	}
	candMatched := 0
	for _, hit := range candMatchedFlags {
		if hit {
			candMatched++
		}
	}
	matched := min(srcMatched, candMatched)
	smaller := min(len(srcStops), len(candStops))
	sort.Float64s(dists)
	var median float64
	mid := len(dists) / 2
	if len(dists)%2 == 0 {
		median = (dists[mid-1] + dists[mid]) / 2
	} else {
		median = dists[mid]
	}
	return stopOverlapMetrics{
		matchedCount: matched,
		overlapRatio: float64(matched) / float64(smaller),
		medianDistKm: median,
	}
}

func betterGencatScheduleCandidate(agencyMatch bool, m stopOverlapMetrics, code string, bestAgencyMatch bool, bestM stopOverlapMetrics, bestCode string) bool {
	if agencyMatch != bestAgencyMatch {
		return agencyMatch
	}
	if math.Abs(m.overlapRatio-bestM.overlapRatio) > 1e-6 {
		return m.overlapRatio > bestM.overlapRatio
	}
	if math.Abs(m.medianDistKm-bestM.medianDistKm) > 1e-6 {
		return m.medianDistKm < bestM.medianDistKm
	}
	if m.matchedCount != bestM.matchedCount {
		return m.matchedCount > bestM.matchedCount
	}
	return code < bestCode
}

// findGencatBusScheduleMatch locates the matching route & profile in gencat_bus
// for live web-polled operators (Moventis Casas, Moventis Vallès/Lleida,
// Sagalés) that do not have their own static GTFS SQLite file. Matches against
// the dedicated schedule route index (splitting multi-code display names without
// aliasing unrelated L0NNN concession IDs), verifies stop-level overlap within
// 0.5 km, prioritizes candidates whose GTFS sub-agency maps to agencyID, and
// falls back to Sagalés sub-agency stop-overlap matching when code lookup misses.
func findGencatBusScheduleMatch(agencyID, code string, srcProf *rtLineProfile) (string, *rtLineProfile, bool) {
	v, ok := rtCatalog.Load(gencatBusAgencyID)
	if !ok {
		return "", nil, false
	}
	gbOp := v.(*rtCatalogOp)
	wantNorm := ambNormLine(code)
	if wantNorm == "" {
		return "", nil, false
	}
	srcStops := dedupGeoPoints(profileStopPoints(srcProf), gencatStopDedupRadiusKm)
	if len(srcStops) == 0 {
		return "", nil, false
	}
	srcBounds := geoBoundsForPoints(srcStops, gencatStopBoundsPadDeg)
	idx := cachedGencatScheduleIndex(gbOp)
	if idx == nil {
		return "", nil, false
	}

	targetNorms := []string{wantNorm}
	if alias, ok := gencatBusScheduleAliases[wantNorm]; ok && alias != wantNorm {
		targetNorms = append(targetNorms, alias)
	}

	for _, targetNorm := range targetNorms {
		candidates := idx.byCode[targetNorm]
		if len(candidates) == 0 {
			continue
		}
		var best *gencatScheduleEntry
		var bestAgencyMatch bool
		var bestMetrics stopOverlapMetrics
		for _, cand := range candidates {
			if len(cand.distinctStops) == 0 {
				continue
			}
			smaller := min(len(srcStops), len(cand.distinctStops))
			minRequired := gencatMinStopOverlapCount
			if smaller < minRequired {
				minRequired = 1
			}
			m := computeStopOverlap(srcStops, srcBounds, cand.distinctStops, cand.bounds)
			if m.matchedCount < minRequired {
				continue
			}
			agencyMatch := agencyID != "" && containsString(cand.dedicatedOps, agencyID)
			if best == nil || betterGencatScheduleCandidate(agencyMatch, m, cand.route.Code, bestAgencyMatch, bestMetrics, best.route.Code) {
				best = cand
				bestAgencyMatch = agencyMatch
				bestMetrics = m
			}
		}
		if best != nil {
			return best.route.Code, best.prof, true
		}
	}

	// Secondary sub-agency stop-overlap fallback for Sagalés routes whose code
	// differs from Generalitat's published code (e.g. Eix-Bus L-28 vs L0324).
	if agencyID == sagalesAgencyID && len(srcStops) >= gencatMinStopOverlapCount {
		var best *gencatScheduleEntry
		var bestMetrics stopOverlapMetrics
		for _, cand := range idx.byAgency[sagalesAgencyID] {
			if len(cand.distinctStops) < gencatMinStopOverlapCount {
				continue
			}
			m := computeStopOverlap(srcStops, srcBounds, cand.distinctStops, cand.bounds)
			if m.matchedCount < gencatMinStopOverlapCount || m.overlapRatio < gencatMinStopOverlapRatio {
				continue
			}
			if best == nil || betterGencatScheduleCandidate(true, m, cand.route.Code, true, bestMetrics, best.route.Code) {
				best = cand
				bestMetrics = m
			}
		}
		if best != nil {
			return best.route.Code, best.prof, true
		}
	}

	return "", nil, false
}

// buildMoventisGencatSchedule builds a full weekday/Saturday/Sunday schedule
// from Arribo's bundled src/data/gencat_casas.json for all 24 Moventis Maresme
// / Empresa Casas lines (7 primary Mataró + 17 Maresme extra lines), preserving
// telemetry tiers (predicted unofficial for Moventis live ETAs and timetable
// official Generalitat GTFS for static schedules).
func buildMoventisGencatSchedule(info operatorInfo, code, reqStopID string, now time.Time) *Obj {
	g := gencatData()
	if g == nil {
		return nil
	}
	want := ambNormLine(code)
	var line *gcLine
	for i := range g.Lines {
		if ambNormLine(g.Lines[i].Code) == want || ambNormLine(g.Lines[i].GtfsCode) == want {
			line = &g.Lines[i]
			break
		}
	}
	if line == nil || len(line.Directions) == 0 {
		return nil
	}
	wed := nextOrdinaryDate(now, time.Wednesday)
	sat := nextOrdinaryDate(now, time.Saturday)
	sun := nextOrdinaryDate(now, time.Sunday)
	wedStr, satStr, sunStr := wed.Format("20060102"), sat.Format("20060102"), sun.Format("20060102")
	today := serviceNoon(now)
	lineID := g.Crosswalk.LineIds[line.Code]
	holiday := g.holidayKind(lineID, today)
	if isRegionalHoliday(today.UnixMilli()) && holiday != holidayUnsure && g.lineRuns(lineID, gtfsDay(today)) {
		sunStr = gtfsDay(today)
	}

	// Collect departure seconds at stopIdx in direction d for a given date & weekday (0=Mon..6=Sun).
	collectSecs := func(d *gcDir, stopIdx int, date string, monIdx int) []int {
		scanTrips := func(match func(tr gcTrip) bool) []int {
			var out []int
			for _, tr := range d.Trips {
				if tr.Pattern < 0 || tr.Pattern >= len(d.Patterns) {
					continue
				}
				pat := d.Patterns[tr.Pattern]
				pos := -1
				for pi, si := range pat.Stops {
					if si == stopIdx {
						pos = pi
						break
					}
				}
				if pos < 0 || pos >= len(tr.Times) || pos == len(pat.Stops)-1 {
					continue
				}
				if !match(tr) {
					continue
				}
				if s := gcClock(tr.Times[pos]); s >= 0 {
					out = append(out, s)
				}
			}
			return out
		}
		secs := scanTrips(func(tr gcTrip) bool {
			runs := g.runs(tr.Service.String(), date)
			if !runs {
				// Respect note overrides if present
				for _, a := range tr.NoteAdded {
					if a == date {
						runs = true
						break
					}
				}
			}
			for _, rem := range tr.NoteRemoved {
				if rem == date {
					runs = false
					break
				}
			}
			return runs
		})
		if len(secs) > 0 {
			return secs
		}
		// Pass 2: Fallback to weekday bitmask if bundled calendar range rolled over.
		secs = scanTrips(func(tr gcTrip) bool {
			svc, ok := g.Services[tr.Service.String()]
			return ok && svc.Days[monIdx] != 0
		})
		if len(secs) > 0 {
			return secs
		}
		// Pass 3: Fallback for calendar_dates-only services (days=[0,0,0,0,0,0,0]
		// with active dates listed in svc.Added, e.g. C-10 weekday svc 184910).
		// Check up to 3 distinct candidate dates matching wantWD (skipping holiday
		// Wednesdays like Jan 6 that have far fewer trips than a normal weekday)
		// and keep the one with the most trips.
		wantWD := time.Weekday((monIdx + 1) % 7)
		var candDates []string
		seenDate := map[string]bool{}
		for _, tr := range d.Trips {
			svc, ok := g.Services[tr.Service.String()]
			if !ok {
				continue
			}
			for _, ad := range svc.Added {
				if len(ad) != 8 || ad == date || seenDate[ad] {
					continue
				}
				parsed, err := time.ParseInLocation("20060102", ad, madrid)
				if err != nil || parsed.Weekday() != wantWD {
					continue
				}
				seenDate[ad] = true
				candDates = append(candDates, ad)
			}
		}
		sort.Strings(candDates)
		// Prefer future dates >= date first, then test up to 4 candidates to skip holidays.
		var ordered []string
		for _, ad := range candDates {
			if ad >= date {
				ordered = append(ordered, ad)
			}
		}
		if len(ordered) == 0 {
			ordered = candDates
		}
		if len(ordered) > 4 {
			ordered = ordered[:4]
		}
		for _, repDate := range ordered {
			candSecs := scanTrips(func(tr gcTrip) bool {
				return g.runs(tr.Service.String(), repDate)
			})
			if len(candSecs) > len(secs) {
				secs = candSecs
			}
		}
		return secs
	}

	dirs := make([]any, 0, len(line.Directions))
	for di := range line.Directions {
		d := &line.Directions[di]
		if len(d.Stops) == 0 {
			continue
		}
		targetIdx := 0
		explicit := false
		if reqStopID != "" {
			asked := reqStopID
			if id, err := strconv.Atoi(asked); err == nil { // the app knows the stops by Moventis's numbers
				asked = firstNonEmpty(g.resolveGtfsStopInDir(line, id, d.DirectionID), asked)
			}
			for si, st := range d.Stops {
				if st.ID == asked || st.Code == asked {
					targetIdx = si
					explicit = true
					break
				}
			}
		}
		wkSecs := collectSecs(d, targetIdx, wedStr, 2)
		if !explicit && len(d.Stops) >= 4 {
			midIdx := len(d.Stops) / 2
			if midSecs := collectSecs(d, midIdx, wedStr, 2); len(midSecs) > len(wkSecs) {
				targetIdx = midIdx
				wkSecs = midSecs
			}
		}
		satSecs := collectSecs(d, targetIdx, satStr, 5)
		sunSecs := collectSecs(d, targetIdx, sunStr, 6)

		stopsList := make([]any, 0, len(d.Stops))
		for _, st := range d.Stops {
			stopsList = append(stopsList, O("id", st.ID, "name", st.Name))
		}
		dirName := d.Headsign
		if dirName == "" {
			dirName = d.Stops[len(d.Stops)-1].Name
		}
		dirs = append(dirs, O(
			"direction", strconv.Itoa(d.DirectionID),
			"name", dirName,
			"selectedStop", O("id", d.Stops[targetIdx].ID, "name", d.Stops[targetIdx].Name),
			"stops", stopsList,
			"days", O(
				"weekday", formatScheduleDayObj(wkSecs),
				"saturday", formatScheduleDayObj(satSecs),
				"sunday", formatScheduleDayObj(sunSecs),
			),
		))
	}
	out := O(
		"lineId", info.ID+":"+code,
		"code", code,
		"name", line.Name,
		"agency", info.Name,
		"source", "gencat_casas",
		"todayDayType", todayRegionalScheduleDayType(now),
		"calendarExpired", false,
		"directions", dirs,
	)
	(&scheduleToday{day: today, holiday: holiday, reduced: reducedNotice(info.ID, code, today)}).note(out)
	return out
}
