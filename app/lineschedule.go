package main

// GET /api/line/:lineId/schedule[?stopId=...]:
// Full-day departure timetable across weekdays (Mon-Fri), Saturdays, and
// Sundays/holidays for any line in Arribo — both Mataró Bus (from schedules.go)
// and every GTFS-backed rail/metro/tram/bus operator (via sharedRailTT).

import (
	"context"
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	lineScheduleCacheTTL = 10 * time.Minute
	lineScheduleCacheMax = 128
)

type lineScheduleCacheEntry struct {
	at   time.Time
	data *Obj
}

var lineScheduleCache = struct {
	mu      sync.Mutex
	entries map[string]lineScheduleCacheEntry
}{entries: map[string]lineScheduleCacheEntry{}}

func todayScheduleDayType(now time.Time) string {
	if isHoliday(now.UnixMilli()) {
		return "sunday"
	}
	switch now.In(madrid).Weekday() {
	case time.Saturday:
		return "saturday"
	case time.Sunday:
		return "sunday"
	default:
		return "weekday"
	}
}

// nextWeekdayDate returns the next date (including today) whose weekday equals target.
func nextWeekdayDate(now time.Time, target time.Weekday) time.Time {
	t := now.In(madrid)
	base := time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, madrid)
	diff := (int(target) - int(base.Weekday()) + 7) % 7
	return base.AddDate(0, 0, diff)
}

func isRegularWeekday(d time.Time) bool {
	wd := d.Weekday()
	return wd >= time.Monday && wd <= time.Friday
}

// candidateWeekdayDates returns up to 5 upcoming non-holiday weekdays
// (covering Monday through Friday) in chronological order starting from today
// when today is a non-holiday weekday, or the nearest upcoming non-holiday
// weekday otherwise.
func candidateWeekdayDates(now time.Time) []time.Time {
	t := now.In(madrid)
	base := time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, madrid)
	out := make([]time.Time, 0, 5)
	var seen [7]bool
	for offset := 0; offset < 28 && len(out) < 5; offset++ {
		d := base.AddDate(0, 0, offset)
		wd := d.Weekday()
		if !isRegularWeekday(d) || seen[wd] || isHoliday(d.UnixMilli()) {
			continue
		}
		seen[wd] = true
		out = append(out, d)
	}
	return out
}

// resolveWeekdayProbeDates orders candidate non-holiday weekdays chronologically.
// When the feed is active and some upcoming weekdays fall past effectiveEndDate,
// dates within the active feed window are probed first, followed by the most
// recent matching non-holiday weekday within the active feed window for any
// remaining weekday.
func resolveWeekdayProbeDates(now time.Time, feedActive bool, effectiveEndDate string) []time.Time {
	cands := candidateWeekdayDates(now)
	if !feedActive || !isValidGtfsDate(effectiveEndDate) {
		return cands
	}
	inWindow := make([]time.Time, 0, len(cands))
	shifted := make([]time.Time, 0, len(cands))
	for _, d := range cands {
		if d.Format("20060102") <= effectiveEndDate {
			inWindow = append(inWindow, d)
			continue
		}
		found := false
		for w := 1; w <= 6; w++ {
			prev := d.AddDate(0, 0, -7*w)
			if prev.Format("20060102") <= effectiveEndDate && !isHoliday(prev.UnixMilli()) {
				shifted = append(shifted, prev)
				found = true
				break
			}
		}
		if !found {
			shifted = append(shifted, d)
		}
	}
	return append(inWindow, shifted...)
}

// resolveWeekendProbeDate returns the next upcoming Saturday or Sunday, unless
// the feed is active and that date falls past effectiveEndDate, in which case it
// steps back to the most recent matching Saturday or Sunday within the active
// feed window.
func resolveWeekendProbeDate(now time.Time, target time.Weekday, feedActive bool, effectiveEndDate string) time.Time {
	d := nextWeekdayDate(now, target)
	if feedActive && isValidGtfsDate(effectiveEndDate) && d.Format("20060102") > effectiveEndDate {
		prev := d.AddDate(0, 0, -7)
		if prev.Format("20060102") <= effectiveEndDate {
			return prev
		}
	}
	return d
}

func formatScheduleDayObj(secs []int) *Obj {
	if len(secs) == 0 {
		return O("times", []any{}, "count", 0.0, "first", nil, "last", nil, "avgHeadwayMin", nil)
	}
	sort.Ints(secs)
	// Deduplicate identical minute slots while preserving post-midnight order.
	times := make([]any, 0, len(secs))
	uniqSecs := make([]int, 0, len(secs))
	lastMin := -1
	for _, s := range secs {
		m := s / 60
		if m == lastMin {
			continue
		}
		lastMin = m
		uniqSecs = append(uniqSecs, s)
		mod := ((s % 86400) + 86400) % 86400
		hh := mod / 3600
		mm := (mod % 3600) / 60
		times = append(times, fmt.Sprintf("%02d:%02d", hh, mm))
	}
	var avgHeadway any
	if len(uniqSecs) >= 2 {
		span := uniqSecs[len(uniqSecs)-1] - uniqSecs[0]
		if span > 0 {
			avgHeadway = math.Round(float64(span)/float64(len(uniqSecs)-1)/60.0*10) / 10
		}
	}
	return O(
		"times", times,
		"count", float64(len(times)),
		"first", times[0],
		"last", times[len(times)-1],
		"avgHeadwayMin", avgHeadway,
	)
}

func formatScheduleTimesFromStrings(raw []string) *Obj {
	secs := make([]int, 0, len(raw))
	for _, hhmm := range raw {
		parts := strings.Split(strings.TrimSpace(hhmm), ":")
		if len(parts) < 2 {
			continue
		}
		hh, err1 := strconv.Atoi(parts[0])
		mm, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil || hh < 0 || mm < 0 || mm >= 60 {
			continue
		}
		s := hh*3600 + mm*60
		// Keep post-midnight service times (00:00..03:59) after 23:59 when mixed with daytime trips.
		if hh < 4 && len(raw) > 5 {
			s += 86400
		}
		secs = append(secs, s)
	}
	return formatScheduleDayObj(secs)
}

func (s *Server) buildMataroLineSchedule(lineID, reqStopID string, now time.Time) *Obj {
	grid := gridFor("")
	if grid == nil {
		return nil
	}
	want := strings.TrimSpace(lineID)
	want = strings.TrimPrefix(strings.ToLower(want), "mataro:")
	var canon string
	var l *SchedLine
	for _, k := range grid.keys {
		cand := grid.lines[k]
		if cand == nil {
			continue
		}
		if strings.EqualFold(k, want) || strings.EqualFold(cand.Code, want) || strings.EqualFold("l"+k, want) {
			canon = k
			l = cand
			break
		}
	}
	if l == nil {
		return nil
	}
	order := l.DirKeys
	if l.HasIndexOrder {
		order = l.DirectionIndexOrder
	}
	dirs := make([]any, 0, len(order))
	for _, dk := range order {
		d := l.Directions[dk]
		if d == nil || d.Invalid != "" || len(d.Stops) == 0 {
			continue
		}
		targetStop := d.Stops[0]
		if reqStopID != "" {
			for _, st := range d.Stops {
				if st.ID == reqStopID {
					targetStop = st
					break
				}
			}
		}
		stopsList := make([]any, 0, len(d.Stops))
		for _, st := range d.Stops {
			stopsList = append(stopsList, O("id", st.ID, "name", st.Name))
		}
		wk := getDeparturesForStop(canon, dk, targetStop.ID, "weekday", "")
		sat := getDeparturesForStop(canon, dk, targetStop.ID, "saturday", "")
		sun := getDeparturesForStop(canon, dk, targetStop.ID, "sunday", "")
		dirs = append(dirs, O(
			"direction", dk,
			"name", d.DirectionName,
			"selectedStop", O("id", targetStop.ID, "name", targetStop.Name),
			"stops", stopsList,
			"days", O(
				"weekday", formatScheduleTimesFromStrings(wk),
				"saturday", formatScheduleTimesFromStrings(sat),
				"sunday", formatScheduleTimesFromStrings(sun),
			),
		))
	}
	return O(
		"lineId", canon,
		"code", l.Code,
		"name", l.LineName,
		"agency", "Mataró Bus",
		"source", "mataro_schedules",
		"todayDayType", todayScheduleDayType(now),
		"calendarExpired", false,
		"directions", dirs,
	)
}

func buildRailLineSchedule(ctx context.Context, info operatorInfo, op *rtCatalogOp, code, reqStopID string, now time.Time) *Obj {
	if info.ID == movAgencyID {
		if bundled := buildMoventisGencatSchedule(info, code, reqStopID, now); bundled != nil {
			return bundled
		}
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 {
		return nil
	}
	var route rtRoute
	for _, r := range op.Lines {
		if strings.EqualFold(r.Code, code) {
			route = r
			break
		}
	}
	if route.Code == "" {
		route.Code = code
	}

	ttAgency := info.ID
	queryCode := route.Code
	schedProf := prof
	if ttAgency == movAgencyID || ttAgency == sagalesAgencyID ||
		ttAgency == movVallesAgencyID ||
		(ttAgency == movLleidaAgencyID && isLleidaInterurbanCode(route.Code)) {
		if gbCode, gbProf, found := findGencatBusScheduleMatch(info.ID, route.Code, prof); found {
			ttAgency = gencatBusAgencyID
			queryCode = gbCode
			schedProf = gbProf
		} else {
			return nil
		}
	}
	tt, err := sharedRailTT.get(ttAgency)
	if err != nil || tt == nil {
		return nil
	}

	horizon := tt.feedHorizon(ctx)
	scheduleEnd := horizon.scheduleEndDate()
	_, horizonStatus := classifyGtfsFeedHorizon(scheduleEnd, now, gtfsExpiringSoonDays)
	cutover := evaluateGtfsCutover(ctx, ttAgency, tt, now)
	feedExpired := horizonStatus == "expired"
	feedActive := horizonStatus == "ok" || horizonStatus == "expiring_soon"

	weekdayDates := resolveWeekdayProbeDates(now, feedActive, scheduleEnd)
	sat := resolveWeekendProbeDate(now, time.Saturday, feedActive, scheduleEnd)
	sun := resolveWeekendProbeDate(now, time.Sunday, feedActive, scheduleEnd)

	calExpired := cutover != nil
	dirs := make([]any, 0, len(schedProf.Directions))
	for _, d := range schedProf.Directions {
		if len(d.Stops) == 0 {
			continue
		}
		targetStop := d.Stops[0]
		explicitStop := false
		if reqStopID != "" {
			for _, st := range d.Stops {
				if st.ID == reqStopID {
					targetStop = st
					explicitStop = true
					break
				}
			}
		}
		stopsList := make([]any, 0, len(d.Stops))
		for _, st := range d.Stops {
			stopsList = append(stopsList, O("id", st.ID, "name", st.Name))
		}
		dirParam := d.DirectionID
		batch, err := tt.loadStopScheduleBatch(ctx, queryCode, targetStop.ID, dirParam)
		if err != nil {
			batch = nil
		}
		wkSecs, exp1 := batch.weekdaySecsForHorizon(weekdayDates, feedExpired)
		// If no stop was explicitly picked and the longest-trip first stop is a
		// rare branch extension (0 or very few weekday trips), try the midpoint stop.
		if !explicitStop && len(wkSecs) < 3 && len(d.Stops) >= 4 {
			midStop := d.Stops[len(d.Stops)/2]
			if midBatch, merr := tt.loadStopScheduleBatch(ctx, queryCode, midStop.ID, dirParam); merr == nil {
				if midSecs, midExp := midBatch.weekdaySecsForHorizon(weekdayDates, feedExpired); len(midSecs) > len(wkSecs) {
					targetStop = midStop
					batch = midBatch
					wkSecs = midSecs
					exp1 = midExp
				}
			}
		}
		satSecs, exp2 := batch.daySecsForHorizon(sat, feedExpired)
		sunSecs, exp3 := batch.daySecsForHorizon(sun, feedExpired)
		if exp1 || exp2 || exp3 {
			calExpired = true
		}
		dirName := d.Headsign
		if dirName == "" && len(d.Stops) > 0 {
			dirName = d.Stops[len(d.Stops)-1].Name
		}
		dirs = append(dirs, O(
			"direction", strconv.Itoa(d.DirectionID),
			"name", dirName,
			"selectedStop", O("id", targetStop.ID, "name", targetStop.Name),
			"stops", stopsList,
			"days", O(
				"weekday", formatScheduleDayObj(wkSecs),
				"saturday", formatScheduleDayObj(satSecs),
				"sunday", formatScheduleDayObj(sunSecs),
			),
		))
	}
	out := O(
		"lineId", info.ID+":"+route.Code,
		"code", route.displayCode(),
		"name", route.Name,
		"agency", info.Name,
		"source", "gtfs_timetable",
		"todayDayType", todayScheduleDayType(now),
		"calendarExpired", calExpired,
		"directions", dirs,
	)
	if cutover != nil {
		out.Set("cutoverWarning", cutover.toWarningObj())
	}
	return out
}

func (s *Server) hLineSchedule(q *xreq, res *xres) error {
	lineID := jsTrim(jsString(q.params.Get("lineId")))
	stopID := jsTrim(jsString(qv(q, "stopId")))
	if lineID == "" {
		res.status = 400
		res.json(O("success", false, "error", "Missing lineId"))
		return nil
	}
	now := time.Now()
	cacheKey := lineID + "\x00" + stopID + "\x00" + now.In(madrid).Format("2006-01-02")
	lineScheduleCache.mu.Lock()
	if e, hit := lineScheduleCache.entries[cacheKey]; hit && now.Sub(e.at) <= lineScheduleCacheTTL {
		data := e.data
		lineScheduleCache.mu.Unlock()
		res.h.Set("Cache-Control", "public, max-age=120")
		res.json(O("success", true, "data", data))
		return nil
	}
	lineScheduleCache.mu.Unlock()

	// Diagnostics: the Gencat bundle builder matches reqStopID against the
	// bundle's stop IDs/codes only. The live UI sometimes passes Moventis ids
	// (7045, 13492) that match nothing → silent fallback to the first stop.
	// Log the crosswalk resolution and any miss so the mismatch is visible.
	if gc := gencatData(); gc != nil && stopID != "" {
		if x, ok := gc.Crosswalk.Stops[stopID]; ok {
			log.Printf("[sched] line=%s stopId=%s crosswalk→ code=%s gtfs=%s", lineID, stopID, x.Code, x.Gtfs)
		}
		var gl *gcLine
		want := ambNormLine(strings.TrimPrefix(strings.ToLower(lineID), "moventis:"))
		for i := range gc.Lines {
			if ambNormLine(gc.Lines[i].Code) == want || ambNormLine(gc.Lines[i].GtfsCode) == want {
				gl = &gc.Lines[i]
				break
			}
		}
		if gl != nil {
			matched := false
			for _, d := range gl.Directions {
				for _, st := range d.Stops {
					if st.ID == stopID || st.Code == stopID {
						matched = true
					}
				}
			}
			if !matched {
				var firsts []string
				for i, d := range gl.Directions {
					if len(d.Stops) > 0 {
						firsts = append(firsts, fmt.Sprintf("dir%d=%s/%s", i, d.Stops[0].ID, d.Stops[0].Code))
					}
				}
				log.Printf("[sched] line=%s stopId=%s NO MATCH in bundle — fallback stops: %s", lineID, stopID, strings.Join(firsts, ", "))
			}
		}
	}

	var data *Obj
	if info, op, code, ok := railLineRef(lineID); ok {
		run := func() {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			data = buildRailLineSchedule(ctx, info, op, code, stopID, now)
			cancel()
		}
		if s != nil && s.w != nil {
			s.w.await(run)
		} else {
			run()
		}
	} else {
		data = s.buildMataroLineSchedule(lineID, stopID, now)
	}

	if data == nil {
		res.status = 404
		res.json(O("success", false, "error", "Schedule not available for this line"))
		return nil
	}

	lineScheduleCache.mu.Lock()
	if len(lineScheduleCache.entries) >= lineScheduleCacheMax {
		for k, v := range lineScheduleCache.entries {
			if now.Sub(v.at) > lineScheduleCacheTTL {
				delete(lineScheduleCache.entries, k)
			}
		}
		if len(lineScheduleCache.entries) >= lineScheduleCacheMax {
			lineScheduleCache.entries = map[string]lineScheduleCacheEntry{}
		}
	}
	lineScheduleCache.entries[cacheKey] = lineScheduleCacheEntry{at: now, data: data}
	lineScheduleCache.mu.Unlock()

	res.h.Set("Cache-Control", "public, max-age=120")
	res.json(O("success", true, "data", data))
	return nil
}
