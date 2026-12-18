package main

// SQLite per-day schedule queries and in-memory stopScheduleBatch loaders
// backing /api/line/:lineId/schedule for GTFS timetables.

import (
	"context"
	"sort"
	"strings"
	"time"
)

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
