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
	skipHolidays := isRegularWeekday(sampleDay)
	repDate, isPast := t.findNearestMatchingCalendarDateOpts(ctx, code, stopID, dir, sampleDay, skipHolidays, feedExpired)
	if repDate != "" && repDate != date {
		fb2, err2 := t.queryDayScheduleSecs(ctx, code, stopID, dir, col, repDate, false)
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
	wantWD := sampleDay.Weekday()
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
		if err != nil || parsed.Weekday() != wantWD {
			continue
		}
		if skipHolidays {
			noon := time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 12, 0, 0, 0, madrid)
			if isHoliday(noon.UnixMilli()) {
				continue
			}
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

const scheduleServiceChunkSize = 500

type gtfsCalendarRow struct {
	days      [7]bool // indexed by time.Weekday (0=Sunday .. 6=Saturday)
	startDate string
	endDate   string
}

type batchCalDate struct {
	date string
	wd   time.Weekday
}

// stopScheduleBatch holds all non-terminal departure seconds and calendar rules
// for a single (code, stopID, dir) so weekday, Saturday, and Sunday schedules
// (including Pass 1, Pass 2, and Pass 3 fallbacks) can be resolved in memory
// without issuing per-day SQLite queries.
type stopScheduleBatch struct {
	byService       map[string][]int
	calendars       map[string][]gtfsCalendarRow
	addedByDate     map[string]map[string]struct{}
	removedByDate   map[string]map[string]struct{}
	validAddedDates []batchCalDate
	horizonEnd      string
}

func schedulePlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

// loadStopScheduleBatch loads all distinct (service_id, departure_sec) pairs
// for (code, stopID, dir) and the calendar / calendar_dates rows for the
// matched service_ids in at most 3 indexed SQLite queries (1 when empty).
func (t *rtTimetable) loadStopScheduleBatch(ctx context.Context, code, stopID string, dir int) (*stopScheduleBatch, error) {
	notLastCond := `EXISTS (SELECT 1 FROM stop_times st2 WHERE st2.trip_id = st.trip_id AND st2.stop_sequence > st.stop_sequence)`
	if t.hasMaxStopSeq(ctx) {
		notLastCond = `st.stop_sequence < t.max_stop_sequence`
	}
	args := []any{stopID, code}
	dirClause := ""
	if dir >= 0 {
		dirClause = " AND t.direction_id = ?3"
		args = append(args, dir)
	}
	q := `WITH here(stop_id) AS (
		    SELECT stop_id FROM stops WHERE stop_id = ?1
		    UNION SELECT stop_id FROM stops WHERE parent_station = ?1
		    UNION SELECT s2.stop_id FROM stops s1 JOIN stops s2
		      ON COALESCE(s1.parent_station, '') != '' AND s2.parent_station = s1.parent_station
		      WHERE s1.stop_id = ?1
		  )
		  SELECT DISTINCT t.service_id, COALESCE(st.departure_sec, st.arrival_sec)
		  FROM stop_times st
		  JOIN here h ON h.stop_id = st.stop_id
		  JOIN trips t ON t.trip_id = st.trip_id
		  JOIN routes r ON r.route_id = t.route_id
		  WHERE (LOWER(COALESCE(NULLIF(r.short_name, ''), r.route_id)) = LOWER(?2) OR LOWER(r.route_id) = LOWER(?2))
		    AND COALESCE(st.departure_sec, st.arrival_sec) IS NOT NULL` + dirClause + `
		    AND ` + notLastCond
	rows, err := t.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	byService := map[string][]int{}
	var serviceIDs []string
	for rows.Next() {
		var svcID string
		var sec int
		if err := rows.Scan(&svcID, &sec); err == nil {
			if _, seen := byService[svcID]; !seen {
				serviceIDs = append(serviceIDs, svcID)
			}
			byService[svcID] = append(byService[svcID], sec)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	if len(serviceIDs) == 0 {
		return &stopScheduleBatch{}, nil
	}

	batch := &stopScheduleBatch{
		byService:     byService,
		calendars:     map[string][]gtfsCalendarRow{},
		addedByDate:   map[string]map[string]struct{}{},
		removedByDate: map[string]map[string]struct{}{},
	}

	// Query 2: calendar rows for matched service_ids (chunked to stay below SQLite variable limits).
	for start := 0; start < len(serviceIDs); start += scheduleServiceChunkSize {
		end := start + scheduleServiceChunkSize
		if end > len(serviceIDs) {
			end = len(serviceIDs)
		}
		chunk := serviceIDs[start:end]
		cArgs := make([]any, len(chunk))
		for i, id := range chunk {
			cArgs[i] = id
		}
		cq := `SELECT service_id,
		    COALESCE(sunday, 0), COALESCE(monday, 0), COALESCE(tuesday, 0),
		    COALESCE(wednesday, 0), COALESCE(thursday, 0), COALESCE(friday, 0), COALESCE(saturday, 0),
		    COALESCE(start_date, ''), COALESCE(end_date, '')
		  FROM calendar
		  WHERE service_id IN (` + schedulePlaceholders(len(chunk)) + `)`
		cRows, err := t.db.QueryContext(ctx, cq, cArgs...)
		if err != nil {
			return nil, err
		}
		for cRows.Next() {
			var svcID, startDate, endDate string
			var d0, d1, d2, d3, d4, d5, d6 int
			if err := cRows.Scan(&svcID, &d0, &d1, &d2, &d3, &d4, &d5, &d6, &startDate, &endDate); err == nil {
				batch.calendars[svcID] = append(batch.calendars[svcID], gtfsCalendarRow{
					days:      [7]bool{d0 == 1, d1 == 1, d2 == 1, d3 == 1, d4 == 1, d5 == 1, d6 == 1},
					startDate: startDate,
					endDate:   endDate,
				})
			}
		}
		if err := cRows.Err(); err != nil {
			cRows.Close()
			return nil, err
		}
		cRows.Close()
	}

	// Query 3: calendar_dates rows for matched service_ids using idx_calendar_dates_service.
	for start := 0; start < len(serviceIDs); start += scheduleServiceChunkSize {
		end := start + scheduleServiceChunkSize
		if end > len(serviceIDs) {
			end = len(serviceIDs)
		}
		chunk := serviceIDs[start:end]
		cdArgs := make([]any, len(chunk))
		for i, id := range chunk {
			cdArgs[i] = id
		}
		cdq := `SELECT service_id, COALESCE(date, ''), COALESCE(exception_type, 0)
		  FROM calendar_dates
		  WHERE service_id IN (` + schedulePlaceholders(len(chunk)) + `)`
		cdRows, err := t.db.QueryContext(ctx, cdq, cdArgs...)
		if err != nil {
			return nil, err
		}
		for cdRows.Next() {
			var svcID, date string
			var excType int
			if err := cdRows.Scan(&svcID, &date, &excType); err == nil {
				switch excType {
				case 1:
					m := batch.addedByDate[date]
					if m == nil {
						m = map[string]struct{}{}
						batch.addedByDate[date] = m
					}
					m[svcID] = struct{}{}
				case 2:
					m := batch.removedByDate[date]
					if m == nil {
						m = map[string]struct{}{}
						batch.removedByDate[date] = m
					}
					m[svcID] = struct{}{}
				}
			}
		}
		if err := cdRows.Err(); err != nil {
			cdRows.Close()
			return nil, err
		}
		cdRows.Close()
	}

	// Precompute sorted candidate dates for Pass 3: dates with at least one
	// matched service_id having exception_type=1 and not exception_type=2.
	if len(batch.addedByDate) > 0 {
		dates := make([]string, 0, len(batch.addedByDate))
		for d, added := range batch.addedByDate {
			if len(d) != 8 {
				continue
			}
			removed := batch.removedByDate[d]
			hasValid := false
			for svcID := range added {
				if _, cancelled := removed[svcID]; !cancelled {
					hasValid = true
					break
				}
			}
			if hasValid {
				dates = append(dates, d)
			}
		}
		sort.Strings(dates)
		batch.validAddedDates = make([]batchCalDate, 0, len(dates))
		for _, d := range dates {
			parsed, err := time.ParseInLocation("20060102", d, madrid)
			if err != nil {
				continue
			}
			batch.validAddedDates = append(batch.validAddedDates, batchCalDate{date: d, wd: parsed.Weekday()})
		}
	}

	batch.horizonEnd = t.feedHorizon(ctx).scheduleEndDate()
	return batch, nil
}

func (b *stopScheduleBatch) collectDistinctSecs(active map[string]struct{}) []int {
	if len(active) == 0 {
		return nil
	}
	seen := map[int]struct{}{}
	var out []int
	for svcID := range active {
		for _, sec := range b.byService[svcID] {
			if _, ok := seen[sec]; !ok {
				seen[sec] = struct{}{}
				out = append(out, sec)
			}
		}
	}
	sort.Ints(out)
	return out
}

func (b *stopScheduleBatch) pass1Secs(date string, wd time.Weekday) []int {
	added := b.addedByDate[date]
	removed := b.removedByDate[date]
	active := map[string]struct{}{}
	for svcID := range b.byService {
		if _, cancelled := removed[svcID]; cancelled {
			continue
		}
		if _, isAdded := added[svcID]; isAdded {
			active[svcID] = struct{}{}
			continue
		}
		for _, cal := range b.calendars[svcID] {
			if cal.days[wd] && cal.startDate <= date && cal.endDate >= date {
				active[svcID] = struct{}{}
				break
			}
		}
	}
	return b.collectDistinctSecs(active)
}

func (b *stopScheduleBatch) pass2Secs(wd time.Weekday) []int {
	active := map[string]struct{}{}
	for svcID := range b.byService {
		for _, cal := range b.calendars[svcID] {
			if cal.days[wd] {
				active[svcID] = struct{}{}
				break
			}
		}
	}
	return b.collectDistinctSecs(active)
}

func (b *stopScheduleBatch) findNearestDateOpts(wantStr string, wantWD time.Weekday, skipHolidays, allowPast bool) (string, bool) {
	bestFuture := ""
	bestPast := ""
	for _, cd := range b.validAddedDates {
		if cd.wd != wantWD {
			continue
		}
		if skipHolidays {
			if parsed, err := time.ParseInLocation("20060102", cd.date, madrid); err == nil {
				noon := time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 12, 0, 0, 0, madrid)
				if isHoliday(noon.UnixMilli()) {
					continue
				}
			}
		}
		if cd.date >= wantStr {
			if bestFuture == "" {
				bestFuture = cd.date
			}
		} else {
			bestPast = cd.date
		}
	}
	if bestFuture != "" {
		return bestFuture, false
	}
	if allowPast && bestPast != "" {
		return bestPast, true
	}
	return "", false
}

func (b *stopScheduleBatch) daySecsStrict(sampleDay time.Time) []int {
	if b == nil || len(b.byService) == 0 {
		return nil
	}
	return b.pass1Secs(sampleDay.Format("20060102"), sampleDay.Weekday())
}

func (b *stopScheduleBatch) daySecsFallback(sampleDay time.Time, feedExpired bool) ([]int, bool) {
	if b == nil || len(b.byService) == 0 {
		return nil, false
	}
	date := sampleDay.Format("20060102")
	wd := sampleDay.Weekday()
	if feedExpired {
		if fb := b.pass2Secs(wd); len(fb) > 0 {
			return fb, true
		}
	}
	skipHolidays := isRegularWeekday(sampleDay)
	repDate, isPast := b.findNearestDateOpts(date, wd, skipHolidays, feedExpired)
	if repDate != "" && repDate != date {
		if fb2 := b.pass1Secs(repDate, wd); len(fb2) > 0 {
			return fb2, isPast || feedExpired
		}
	}
	return nil, false
}

// daySecsForHorizon resolves scheduled departure seconds for sampleDay from the
// preloaded batch using strict active probing followed by horizon-gated fallback.
func (b *stopScheduleBatch) daySecsForHorizon(sampleDay time.Time, feedExpired bool) ([]int, bool) {
	if secs := b.daySecsStrict(sampleDay); len(secs) > 0 {
		return secs, false
	}
	return b.daySecsFallback(sampleDay, feedExpired)
}

// daySecs resolves scheduled departure seconds for sampleDay from the preloaded
// batch, gating expired fallbacks on the cached agency feed horizon (matching
// dayScheduleSecs).
func (b *stopScheduleBatch) daySecs(sampleDay time.Time) ([]int, bool) {
	if b == nil || len(b.byService) == 0 {
		return nil, false
	}
	_, status := classifyGtfsFeedHorizon(b.horizonEnd, sampleDay, gtfsExpiringSoonDays)
	return b.daySecsForHorizon(sampleDay, status == "expired")
}

func (b *stopScheduleBatch) weekdaySecsForHorizon(dates []time.Time, feedExpired bool) ([]int, bool) {
	if b == nil || len(b.byService) == 0 {
		return nil, false
	}
	for _, day := range dates {
		if secs := b.daySecsStrict(day); len(secs) > 0 {
			return secs, false
		}
	}
	for _, day := range dates {
		if secs, exp := b.daySecsFallback(day, feedExpired); len(secs) > 0 {
			return secs, exp
		}
	}
	return nil, false
}

func (b *stopScheduleBatch) weekdaySecs(dates []time.Time) ([]int, bool) {
	return b.weekdaySecsForHorizon(dates, true)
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
	dedicatedOp   string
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
// L0/0 prefixes are stripped ONLY when r.displayCode() equals r.Code so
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
		dedicatedOp := gencatSubAgencyToDedicatedOperator(r.SubAgency)
		entry := &gencatScheduleEntry{
			route:         r,
			prof:          p,
			distinctStops: distinct,
			bounds:        bounds,
			dedicatedOp:   dedicatedOp,
		}
		disp := r.displayCode()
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
		if dedicatedOp != "" {
			idx.byAgency[dedicatedOp] = append(idx.byAgency[dedicatedOp], entry)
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
	idx = buildGencatScheduleIndex(op)
	gencatSchedIdxMu.Lock()
	if len(gencatSchedIdxCache) > 32 {
		liveOps := map[*rtCatalogOp]bool{}
		rtCatalog.Range(func(_, v any) bool {
			if c, ok := v.(*rtCatalogOp); ok && c != nil {
				liveOps[c] = true
			}
			return true
		})
		for k := range gencatSchedIdxCache {
			if !liveOps[k] {
				delete(gencatSchedIdxCache, k)
			}
		}
	}
	gencatSchedIdxCache[op] = idx
	gencatSchedIdxMu.Unlock()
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
			agencyMatch := agencyID != "" && cand.dedicatedOp == agencyID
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
	wed := nextWeekdayDate(now, time.Wednesday)
	sat := nextWeekdayDate(now, time.Saturday)
	sun := nextWeekdayDate(now, time.Sunday)
	wedStr, satStr, sunStr := wed.Format("20060102"), sat.Format("20060102"), sun.Format("20060102")

	// Collect departure seconds at stopIdx in direction d for a given date & weekday (0=Mon..6=Sun).
	collectSecs := func(d *gcDir, stopIdx int, date string, monIdx int) []int {
		var secs []int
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
			svcID := tr.Service.String()
			runs := g.runs(svcID, date)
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
			if !runs {
				continue
			}
			if s := gcClock(tr.Times[pos]); s >= 0 {
				secs = append(secs, s)
			}
		}
		if len(secs) > 0 {
			return secs
		}
		// Pass 2: Fallback to weekday bitmask if bundled calendar range rolled over.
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
			svc, ok := g.Services[tr.Service.String()]
			if !ok || svc.Days[monIdx] == 0 {
				continue
			}
			if s := gcClock(tr.Times[pos]); s >= 0 {
				secs = append(secs, s)
			}
		}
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
			var candSecs []int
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
				if !g.runs(tr.Service.String(), repDate) {
					continue
				}
				if s := gcClock(tr.Times[pos]); s >= 0 {
					candSecs = append(candSecs, s)
				}
			}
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
			for si, st := range d.Stops {
				if st.ID == reqStopID || st.Code == reqStopID {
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
	return O(
		"lineId", info.ID+":"+code,
		"code", code,
		"name", line.Name,
		"agency", info.Name,
		"source", "gencat_casas",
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
