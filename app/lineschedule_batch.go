package main

// The departures from all the stops of a line, read in one go.

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"
)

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
	approx          bool // the stop has no hours of its own: guessTimes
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
		    AND ` + notLastCond + `
		  UNION ALL SELECT '', NULL WHERE EXISTS (SELECT 1 FROM here h JOIN stop_times st ON st.stop_id = h.stop_id AND st.departure_sec IS NULL)`
	rows, err := t.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	byService, untimed := map[string][]int{}, false
	for rows.Next() {
		var svcID string
		var sec sql.NullInt64
		if err := rows.Scan(&svcID, &sec); err != nil {
			continue
		}
		if sec.Valid {
			byService[svcID] = append(byService[svcID], int(sec.Int64))
		} else {
			untimed = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(byService) > 0 || !untimed {
		return t.scheduleBatch(ctx, byService)
	}
	runs, err := t.guessTimes(ctx, code, stopID, dir)
	if err != nil {
		return nil, err
	}
	batch, err := t.scheduleBatch(ctx, secsOf(runs))
	if batch != nil {
		batch.approx = len(runs) > 0
	}
	return batch, err
}

// scheduleBatch reads the days of some services, whose departures are known.
func (t *rtTimetable) scheduleBatch(ctx context.Context, byService map[string][]int) (*stopScheduleBatch, error) {
	if len(byService) == 0 {
		return &stopScheduleBatch{}, nil
	}
	serviceIDs := slices.Sorted(maps.Keys(byService))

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
	return b.collectDistinctSecs(b.activeOn(date, wd))
}

// runningOn is the services of a day.
func (b *stopScheduleBatch) runningOn(date string) map[string]struct{} {
	day, err := time.ParseInLocation("20060102", date, madrid)
	if err != nil {
		return nil
	}
	return b.activeOn(date, day.Weekday())
}

func (b *stopScheduleBatch) activeOn(date string, wd time.Weekday) map[string]struct{} {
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
	return active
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
				if isRegionalHoliday(noon.UnixMilli()) {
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
	skipHolidays := ordinaryDay(sampleDay)
	repDate, isPast := b.findNearestDateOpts(date, wd, skipHolidays, feedExpired)
	if repDate != "" && repDate != date && !b.anotherSeason(sampleDay, repDate) {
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
