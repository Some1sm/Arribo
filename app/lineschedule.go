package main

// GET /api/line/:lineId/schedule[?stopId=...]:
// Full-day departure timetable across weekdays (Mon-Fri), Saturdays, and
// Sundays/holidays for any line in Arribo — both Mataró Bus (from schedules.go)
// and every GTFS-backed rail/metro/tram/bus operator (via sharedRailTT).

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

func todayScheduleDayType(now time.Time) string {
	return scheduleDayType(now, isHoliday(now.UnixMilli()))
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
		if !isRegularWeekday(d) || seen[wd] || isRegionalHoliday(d.UnixMilli()) {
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
			if prev.Format("20060102") <= effectiveEndDate && !isRegionalHoliday(prev.UnixMilli()) {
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

// queryDayScheduleSecs runs the core SQLite departure query for (code, stopID, dir)
// using either the strict active calendar on queryDate (Pass 1) or the weekday
// bitmask alone ignoring date ranges (Pass 2).
func (t *rtTimetable) queryDayScheduleSecs(ctx context.Context, code, stopID string, dir int, col, queryDate string, ignoreDateRange bool) ([]int, error) {
	notLastCond := `EXISTS (SELECT 1 FROM stop_times st2 WHERE st2.trip_id = st.trip_id AND st2.stop_sequence > st.stop_sequence)`
	if t.hasMaxStopSeq(ctx) {
		notLastCond = `st.stop_sequence < t.max_stop_sequence`
	}
	var activeCTE string
	var args []any
	if ignoreDateRange {
		activeCTE = `WITH active(service_id) AS (
			    SELECT service_id FROM calendar WHERE ` + col + ` = 1
			  )`
		args = []any{stopID, code}
	} else {
		activeCTE = `WITH active(service_id) AS (
			    SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND ` + col + ` = 1
			    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
			    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2
			  )`
		args = []any{queryDate, stopID, code}
	}
	pStop, pCode, pDir := "?2", "?3", "?4"
	if ignoreDateRange {
		pStop, pCode, pDir = "?1", "?2", "?3"
	}
	dirClause := ""
	if dir >= 0 {
		dirClause = " AND t.direction_id = " + pDir
		args = append(args, dir)
	}
	q := activeCTE + `, here(stop_id) AS (
		    SELECT stop_id FROM stops WHERE stop_id = ` + pStop + `
		    UNION SELECT stop_id FROM stops WHERE parent_station = ` + pStop + `
		    UNION SELECT s2.stop_id FROM stops s1 JOIN stops s2
		      ON s1.parent_station != '' AND s2.parent_station = s1.parent_station
		      WHERE s1.stop_id = ` + pStop + `
		  )
		  SELECT DISTINCT COALESCE(st.departure_sec, st.arrival_sec)
		  FROM stop_times st
		  JOIN here h ON h.stop_id = st.stop_id
		  JOIN trips t ON t.trip_id = st.trip_id
		  JOIN routes r ON r.route_id = t.route_id
		  JOIN active a ON a.service_id = t.service_id
		  WHERE (LOWER(COALESCE(NULLIF(r.short_name, ''), r.route_id)) = LOWER(` + pCode + `) OR LOWER(r.route_id) = LOWER(` + pCode + `))
		    AND COALESCE(st.departure_sec, st.arrival_sec) IS NOT NULL` + dirClause + `
		    AND ` + notLastCond + `
		  ORDER BY 1`
	rows, err := t.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var sec int
		if err := rows.Scan(&sec); err == nil {
			out = append(out, sec)
		}
	}
	return out, rows.Err()
}

// dayScheduleSecsStrict runs Pass 1 only (strict active calendar + calendar_dates
// on sampleDay) without invoking expired-calendar or past-date fallbacks.
func (t *rtTimetable) dayScheduleSecsStrict(ctx context.Context, code, stopID string, dir int, sampleDay time.Time) ([]int, error) {
	date := sampleDay.Format("20060102")
	col := gtfsWeekdayColumn[sampleDay.Weekday()]
	return t.queryDayScheduleSecs(ctx, code, stopID, dir, col, date, false)
}

// dayScheduleSecsFallback runs horizon-gated fallbacks after strict active probing
// yields no trips. When feedExpired is false (active feed), Pass 2 and past-date
// Pass 3 are blocked so non-operating day types stay empty with calendarExpired=false,
// while forward-looking Pass 3 remains available for active calendar_dates-only feeds
// with single-day gaps (filtering out public holidays on regular weekdays).
func (t *rtTimetable) dayScheduleSecsFallback(ctx context.Context, code, stopID string, dir int, sampleDay time.Time, feedExpired bool) ([]int, bool, error) {
	date := sampleDay.Format("20060102")
	col := gtfsWeekdayColumn[sampleDay.Weekday()]

	if feedExpired {
		// Pass 2: Fallback for expired static calendars (e.g. TMESA Terrassa NAP 1175).
		fb, err := t.queryDayScheduleSecs(ctx, code, stopID, dir, col, date, true)
		if err != nil {
			return nil, false, err
		}
		if len(fb) > 0 {
			return fb, true, nil
		}
	}
	// Pass 3: Fallback for calendar_dates-only feeds (e.g. Generalitat interurban
	// or TMG Girona services whose calendar.days are all 0 and active dates live in
	// calendar_dates with gaps). Filter out public holidays on regular weekdays so
	// holiday-only exceptions never pollute weekday timetables, and only allow past
	// dates when the agency feed horizon is expired.
	skipHolidays := ordinaryDay(sampleDay)
	repDate, isPast := t.findNearestMatchingCalendarDateOpts(ctx, code, stopID, dir, sampleDay, skipHolidays, feedExpired)
	if repDate != "" && repDate != date {
		fb2, err2 := t.queryDayScheduleSecs(ctx, code, stopID, dir, gtfsDateColumn(repDate), repDate, false)
		if err2 == nil && len(fb2) > 0 {
			return fb2, isPast || feedExpired, nil
		}
	}
	return nil, false, nil
}

// dayScheduleSecsForHorizon runs strict active probing followed by horizon-gated fallback.
func (t *rtTimetable) dayScheduleSecsForHorizon(ctx context.Context, code, stopID string, dir int, sampleDay time.Time, feedExpired bool) ([]int, bool, error) {
	secs, err := t.dayScheduleSecsStrict(ctx, code, stopID, dir, sampleDay)
	if err != nil {
		return nil, false, err
	}
	if len(secs) > 0 {
		return secs, false, nil
	}
	return t.dayScheduleSecsFallback(ctx, code, stopID, dir, sampleDay, feedExpired)
}

// dayScheduleSecs queries all scheduled departure seconds (from service-day 00:00)
// for (code, stopID, dir) on sampleDay, gating expired fallbacks on the cached
// agency feed horizon.
func (t *rtTimetable) dayScheduleSecs(ctx context.Context, code, stopID string, dir int, sampleDay time.Time) ([]int, bool, error) {
	h := t.feedHorizon(ctx)
	_, status := classifyGtfsFeedHorizon(h.scheduleEndDate(), sampleDay, gtfsExpiringSoonDays)
	return t.dayScheduleSecsForHorizon(ctx, code, stopID, dir, sampleDay, status == "expired")
}

func (t *rtTimetable) findNearestMatchingCalendarDate(ctx context.Context, code, stopID string, dir int, sampleDay time.Time) (string, bool) {
	return t.findNearestMatchingCalendarDateOpts(ctx, code, stopID, dir, sampleDay, false, true)
}

func (t *rtTimetable) findNearestMatchingCalendarDateOpts(ctx context.Context, code, stopID string, dir int, sampleDay time.Time, skipHolidays, allowPast bool) (string, bool) {
	wantStr := sampleDay.Format("20060102")
	notLastCond := `EXISTS (SELECT 1 FROM stop_times st2 WHERE st2.trip_id = st.trip_id AND st2.stop_sequence > st.stop_sequence)`
	if t.hasMaxStopSeq(ctx) {
		notLastCond = `st.stop_sequence < tr.max_stop_sequence`
	}
	args := []any{code, stopID}
	dirClause := ""
	if dir >= 0 {
		dirClause = " AND tr.direction_id = ?3"
		args = append(args, dir)
	}
	q := `WITH here(stop_id) AS (
		    SELECT stop_id FROM stops WHERE stop_id = ?2
		    UNION SELECT stop_id FROM stops WHERE parent_station = ?2
		    UNION SELECT s2.stop_id FROM stops s1 JOIN stops s2
		      ON COALESCE(s1.parent_station, '') != '' AND s2.parent_station = s1.parent_station
		      WHERE s1.stop_id = ?2
		  )
		  SELECT DISTINCT cd.date
		  FROM stop_times st
		  JOIN here h ON h.stop_id = st.stop_id
		  JOIN trips tr ON tr.trip_id = st.trip_id
		  JOIN routes r ON r.route_id = tr.route_id
		  JOIN calendar_dates cd ON cd.service_id = tr.service_id
		  WHERE cd.exception_type = 1
		    AND NOT EXISTS (
		      SELECT 1 FROM calendar_dates cd2
		      WHERE cd2.service_id = cd.service_id AND cd2.date = cd.date AND cd2.exception_type = 2
		    )
		    AND LOWER(COALESCE(NULLIF(r.short_name, ''), r.route_id)) = LOWER(?1)
		    AND COALESCE(st.departure_sec, st.arrival_sec) IS NOT NULL` + dirClause + `
		    AND ` + notLastCond + `
		  ORDER BY cd.date`
	rows, err := t.db.QueryContext(ctx, q, args...)
	if err != nil {
		return "", false
	}
	defer rows.Close()
	bestFuture := ""
	bestPast := ""
	for rows.Next() {
		var d string
		if rows.Scan(&d) != nil || len(d) != 8 {
			continue
		}
		parsed, err := time.ParseInLocation("20060102", d, madrid)
		if err != nil || !standInDay(sampleDay, parsed.Weekday(), parsed.Add(12*time.Hour).UnixMilli(), skipHolidays) {
			continue
		}
		if d >= wantStr {
			if bestFuture == "" {
				bestFuture = d
			}
		} else if allowPast {
			bestPast = d
		}
	}
	if bestFuture != "" {
		return bestFuture, false
	}
	if bestPast != "" {
		return bestPast, true
	}
	return "", false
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
	return mataroScheduleNote(canon, now, O(
		"lineId", canon,
		"code", l.Code,
		"name", l.LineName,
		"agency", "Mataró Bus",
		"source", "mataro_schedules",
		"todayDayType", todayScheduleDayType(now),
		"calendarExpired", false,
		"directions", dirs,
	))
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
	gaps := tt.probeAround(ctx, queryCode, scheduleEnd, &weekdayDates, &sat, &sun)
	today := scheduleToday{day: serviceNoon(now), known: !feedExpired && tt.lineHasDay(ctx, queryCode, serviceNoon(now))}
	if !feedExpired {
		today.ended = tt.watch(ctx).ended(queryCode, today.day)
	}
	today.holiday, today.reduced = tt.holidayOn(ctx, today.day).kind(queryCode), reducedNotice(info.ID, route.Code, today.day)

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
		if notNow := batch.notNow(today.day); !explicitStop && (len(wkSecs) < 3 || notNow) && len(d.Stops) >= 4 {
			midStop := d.Stops[len(d.Stops)/2]
			if midBatch, merr := tt.loadStopScheduleBatch(ctx, queryCode, midStop.ID, dirParam); merr == nil {
				if midSecs, midExp := midBatch.weekdaySecsForHorizon(weekdayDates, feedExpired); len(midSecs) > len(wkSecs) || notNow && !midBatch.notNow(today.day) {
					targetStop = midStop
					batch = midBatch
					wkSecs = midSecs
					exp1 = midExp
				}
			}
		}
		satSecs, exp2 := batch.daySecsForHorizon(sat, feedExpired)
		sunSecs, exp3 := batch.daySecsForHorizon(sun, feedExpired)
		for _, day := range gaps {
			switch day { // a day that can stand in for it is a public holiday
			case "weekday":
				wkSecs, exp1 = nil, false
			case "saturday":
				satSecs, exp2 = nil, false
			case "sunday":
				sunSecs, exp3 = nil, false
			}
		}
		today.apart = reqStopID != "" && !explicitStop
		if own := today.of(batch); len(own) > 0 {
			sunSecs, exp3 = own, false
		}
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
		"agency", lineCompany(info, route),
		"source", "gtfs_timetable",
		"todayDayType", todayRegionalScheduleDayType(now),
		"calendarExpired", calExpired,
		"directions", dirs,
	)
	if cutover != nil {
		out.Set("cutoverWarning", cutover.toWarningObj())
	}
	if len(gaps) > 0 {
		out.Set("missingDays", stringSliceToAny(gaps))
	}
	today.note(out)
	return out
}

func (s *Server) hLineSchedule(q *xreq, res *xres) error {
	lineID := jsTrim(jsString(q.params.Get("lineId")))
	stopID := jsTrim(qvStr(q, "stopId"))
	if lineID == "" {
		res.status = 400
		res.json(O("success", false, "error", "Missing lineId"))
		return nil
	}
	now := time.UnixMilli(nowMs())
	cacheKey := scheduleCacheKey(lineID, stopID, now)
	if data, hit := cachedSchedule(cacheKey, now); hit {
		res.h.Set("Cache-Control", "public, max-age=120")
		res.json(O("success", true, "data", data))
		return nil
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

	keepSchedule(cacheKey, data, now)

	res.h.Set("Cache-Control", "public, max-age=120")
	res.json(O("success", true, "data", data))
	return nil
}
