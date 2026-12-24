package main

// Until when a timetable counts.

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

const gtfsExpiringSoonDays = 14

// gtfsFeedHorizon caches the static calendar end-date metadata for one
// immutable imported GTFS SQLite handle.
type gtfsFeedHorizon struct {
	FeedVersion      string
	ImportedAt       string
	FeedStartDate    string // YYYYMMDD or ""
	FeedEndDate      string // YYYYMMDD or ""
	CalendarEndDate  string // YYYYMMDD or ""
	CalDatesEndDate  string // YYYYMMDD or ""
	FirstDay         string // of service, YYYYMMDD or ""
	ServiceEndDate   string // YYYYMMDD or ""
	EffectiveEndDate string // YYYYMMDD or ""
	watch            *timetableWatch
}

// scheduleEndDate returns the calendar/calendar_dates service end date when
// present, falling back to EffectiveEndDate when service end metadata is empty.
func (h gtfsFeedHorizon) scheduleEndDate() string {
	if isValidGtfsDate(h.ServiceEndDate) {
		return h.ServiceEndDate
	}
	return h.EffectiveEndDate
}

func isValidGtfsDate(s string) bool {
	if len(s) != 8 {
		return false
	}
	_, err := time.Parse("20060102", s)
	return err == nil
}

func formatGtfsDateISO(s string) any {
	if !isValidGtfsDate(s) {
		return nil
	}
	return s[:4] + "-" + s[4:6] + "-" + s[6:8]
}

// computeServiceEndDate returns max(calendar.end_date, calendar_dates.date)
// across valid YYYYMMDD dates.
func computeServiceEndDate(calEnd, calDatesEnd string) string {
	if !isValidGtfsDate(calEnd) {
		calEnd = ""
	}
	if !isValidGtfsDate(calDatesEnd) {
		calDatesEnd = ""
	}
	serviceEnd := calEnd
	if calDatesEnd != "" && (serviceEnd == "" || calDatesEnd > serviceEnd) {
		serviceEnd = calDatesEnd
	}
	return serviceEnd
}

// computeEffectiveEndDate determines the effective end date (YYYYMMDD) from
// gtfs_meta.feed_end_date, MAX(calendar.end_date), and MAX(calendar_dates.date).
func computeEffectiveEndDate(feedEnd, calEnd, calDatesEnd string) string {
	if !isValidGtfsDate(feedEnd) {
		feedEnd = ""
	}
	serviceEnd := computeServiceEndDate(calEnd, calDatesEnd)
	if serviceEnd == "" {
		return feedEnd
	}
	if feedEnd == "" {
		return serviceEnd
	}
	if feedEnd < serviceEnd {
		return feedEnd
	}
	return serviceEnd
}

// feedHorizon reads gtfs_meta, MAX(calendar.end_date), and MAX(calendar_dates.date)
// once per immutable rtTimetable handle and caches the result in memory.
func (t *rtTimetable) feedHorizon(ctx context.Context) gtfsFeedHorizon {
	t.mu.Lock()
	if t.horizonChecked {
		h := t.horizon
		t.mu.Unlock()
		return h
	}
	t.mu.Unlock()

	var h gtfsFeedHorizon
	if rows, err := t.db.QueryContext(ctx, `SELECT key, value FROM gtfs_meta WHERE key IN ('feed_version', 'imported_at', 'feed_start_date', 'feed_end_date', 'holidays_from', 'watch')`); err == nil {
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				v = strings.TrimSpace(v)
				switch k {
				case "feed_version":
					h.FeedVersion = v
				case "imported_at":
					h.ImportedAt = v
				case "holidays_from":
					h.FirstDay = v
				case watchKey:
					h.watch = readWatch(v)
				case "feed_start_date":
					if isValidGtfsDate(v) {
						h.FeedStartDate = v
					}
				case "feed_end_date":
					if isValidGtfsDate(v) {
						h.FeedEndDate = v
					}
				}
			}
		}
		rows.Close()
	}

	var calEnd sql.NullString
	if err := t.db.QueryRowContext(ctx, `
		SELECT MAX(end_date) FROM calendar
		WHERE (monday = 1 OR tuesday = 1 OR wednesday = 1 OR thursday = 1 OR friday = 1 OR saturday = 1 OR sunday = 1)
		  AND length(end_date) = 8`).Scan(&calEnd); err == nil && calEnd.Valid {
		v := strings.TrimSpace(calEnd.String)
		if isValidGtfsDate(v) {
			h.CalendarEndDate = v
		}
	}

	var calDatesEnd sql.NullString
	if err := t.db.QueryRowContext(ctx, `
		SELECT MAX(date) FROM calendar_dates
		WHERE exception_type = 1 AND length(date) = 8`).Scan(&calDatesEnd); err == nil && calDatesEnd.Valid {
		v := strings.TrimSpace(calDatesEnd.String)
		if isValidGtfsDate(v) {
			h.CalDatesEndDate = v
		}
	}

	h.ServiceEndDate = computeServiceEndDate(h.CalendarEndDate, h.CalDatesEndDate)
	h.EffectiveEndDate = computeEffectiveEndDate(h.FeedEndDate, h.CalendarEndDate, h.CalDatesEndDate)

	if ctx.Err() == nil {
		t.mu.Lock()
		t.horizon = h
		t.horizonChecked = true
		t.mu.Unlock()
	}
	return h
}

// gtfsCalDate holds one distinct active calendar_dates date (exception_type = 1)
// with precomputed Europe/Madrid weekday and noon timestamp for holiday checks.
type gtfsCalDate struct {
	date    string       // YYYYMMDD
	weekday time.Weekday // weekday in Europe/Madrid
	noonMs  int64        // 12:00 Europe/Madrid unix milliseconds
}

// activeCalendarDates loads distinct active calendar_dates dates (exception_type = 1
// not cancelled by exception_type = 2 for the same service_id) once per immutable
// rtTimetable handle using idx_calendar_dates_date, sorted ascending by date.
func (t *rtTimetable) activeCalendarDates(ctx context.Context) []gtfsCalDate {
	if ctx == nil {
		ctx = context.Background()
	}
	t.mu.Lock()
	if t.calDatesChecked {
		out := t.calDates
		t.mu.Unlock()
		return out
	}
	t.mu.Unlock()

	rows, err := t.db.QueryContext(ctx, `
		SELECT DISTINCT cd.date
		FROM calendar_dates cd
		WHERE cd.exception_type = 1
		  AND length(cd.date) = 8
		  AND NOT EXISTS (
		    SELECT 1 FROM calendar_dates cd2
		    WHERE cd2.service_id = cd.service_id AND cd2.date = cd.date AND cd2.exception_type = 2
		  )
		ORDER BY cd.date`)
	if err != nil {
		return nil
	}
	var dates []gtfsCalDate
	for rows.Next() {
		var d string
		if rows.Scan(&d) != nil || len(d) != 8 {
			continue
		}
		parsed, perr := time.ParseInLocation("20060102", d, madrid)
		if perr != nil {
			continue
		}
		noon := time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 12, 0, 0, 0, madrid)
		dates = append(dates, gtfsCalDate{
			date:    d,
			weekday: parsed.Weekday(),
			noonMs:  noon.UnixMilli(),
		})
	}
	rowErr := rows.Err()
	rows.Close()
	if rowErr == nil && ctx.Err() == nil {
		t.mu.Lock()
		t.calDates = dates
		t.calDatesChecked = true
		t.mu.Unlock()
	}
	return dates
}

// nearestMatchingCalendarDates selects up to maxCandidates distinct YYYYMMDD dates
// from sorted calDates matching day.Weekday(). It returns nil when day itself is
// already present in calDates (already queried in Pass 1). Future dates are
// preferred over past dates; past dates are included only when allowPast is true.
// When skipHolidays is true, Catalan public holidays are excluded.
func nearestMatchingCalendarDates(calDates []gtfsCalDate, day time.Time, skipHolidays, allowPast bool, maxCandidates int) []string {
	if len(calDates) == 0 || maxCandidates <= 0 {
		return nil
	}
	wantStr := day.Format("20060102")
	var future []string
	var past []string
	for _, cd := range calDates {
		if cd.date == wantStr {
			return nil
		}
		if !standInDay(day, cd.weekday, cd.noonMs, skipHolidays) {
			continue
		}
		if cd.date > wantStr {
			if len(future) < maxCandidates {
				future = append(future, cd.date)
			}
		} else if allowPast {
			past = append(past, cd.date)
		}
	}
	out := make([]string, 0, maxCandidates)
	out = append(out, future...)
	for i := len(past) - 1; i >= 0 && len(out) < maxCandidates; i-- {
		out = append(out, past[i])
	}
	return out
}

// routeShortNames returns the set of uppercased, trimmed route short names
// (falling back to route_id when short_name is empty) in this immutable GTFS DB.
func (t *rtTimetable) routeShortNames(ctx context.Context) map[string]struct{} {
	t.mu.Lock()
	if t.routeNamesChecked {
		out := t.routeNames
		t.mu.Unlock()
		return out
	}
	t.mu.Unlock()

	names := map[string]struct{}{}
	if rows, err := t.db.QueryContext(ctx, `SELECT COALESCE(NULLIF(TRIM(short_name), ''), TRIM(route_id)) FROM routes`); err == nil {
		for rows.Next() {
			var s sql.NullString
			if rows.Scan(&s) == nil {
				code := strings.ToUpper(strings.TrimSpace(s.String))
				if code != "" {
					names[code] = struct{}{}
				}
			}
		}
		rows.Close()
	}
	if ctx == nil || ctx.Err() == nil {
		t.mu.Lock()
		t.routeNames = names
		t.routeNamesChecked = true
		t.mu.Unlock()
	}
	return names
}

// httpValidators reads stored upstream ETag and Last-Modified headers from gtfs_meta.
func (t *rtTimetable) httpValidators(ctx context.Context) gtfsHTTPValidators {
	var v gtfsHTTPValidators
	if rows, err := t.db.QueryContext(ctx, `SELECT key, value FROM gtfs_meta WHERE key IN ('http_etag', 'http_last_modified')`); err == nil {
		for rows.Next() {
			var k, val string
			if rows.Scan(&k, &val) == nil {
				val = strings.TrimSpace(val)
				switch k {
				case "http_etag":
					v.ETag = val
				case "http_last_modified":
					v.LastModified = val
				}
			}
		}
		rows.Close()
	}
	return v
}

func allGTFSFeedOperators() []operatorInfo {
	ops := make([]operatorInfo, 0, len(reportOperators)+7+len(cataloniaUrbanOperators)+len(moventisNapOperators)+1)
	ops = append(ops, reportOperators...)
	ops = append(ops, ambOperator, tramTbxOperator, tramTbsOperator, tmbOperator, gironaOperator, emtTarragonaOperator, reusOperator)
	ops = append(ops, cataloniaUrbanOperators...)
	ops = append(ops, moventisNapOperators...)
	ops = append(ops, gencatBusOperator, renfeLDOperator)
	return ops
}

// gtfsExpiringSoonThreshold returns the expiring_soon warning threshold in days.
// For rolling feeds whose feed_end_date ends earlier than the underlying service
// calendar and whose window span is at most gtfsExpiringSoonDays (14 days), the
// threshold scales to max(1, spanDays/2), as it does for one without feed dates
// that only has days of service close together, so healthy daily rolling exports stay
// "ok" while stalled imports still warn and expire.
func gtfsExpiringSoonThreshold(h gtfsFeedHorizon) int {
	if h.FeedEndDate == "" && isValidGtfsDate(h.FirstDay) && isValidGtfsDate(h.ServiceEndDate) {
		// Rubíbus gives no feed_info: six days of service, a new file every day.
		h.FeedStartDate, h.FeedEndDate = h.FirstDay, h.ServiceEndDate
	} else if !isValidGtfsDate(h.FeedEndDate) || !isValidGtfsDate(h.ServiceEndDate) || h.FeedEndDate >= h.ServiceEndDate {
		return gtfsExpiringSoonDays
	}
	var startUTC time.Time
	if isValidGtfsDate(h.FeedStartDate) {
		startParsed, err := time.Parse("20060102", h.FeedStartDate)
		if err != nil {
			return gtfsExpiringSoonDays
		}
		startUTC = time.Date(startParsed.Year(), startParsed.Month(), startParsed.Day(), 0, 0, 0, 0, time.UTC)
	} else if h.ImportedAt != "" {
		imp, err := time.Parse(time.RFC3339, h.ImportedAt)
		if err != nil {
			return gtfsExpiringSoonDays
		}
		impLocal := imp.In(madrid)
		startUTC = time.Date(impLocal.Year(), impLocal.Month(), impLocal.Day(), 0, 0, 0, 0, time.UTC)
	} else {
		return gtfsExpiringSoonDays
	}

	endParsed, err := time.Parse("20060102", h.FeedEndDate)
	if err != nil {
		return gtfsExpiringSoonDays
	}
	endUTC := time.Date(endParsed.Year(), endParsed.Month(), endParsed.Day(), 0, 0, 0, 0, time.UTC)
	spanDays := int(endUTC.Sub(startUTC) / (24 * time.Hour))
	if spanDays < 0 || spanDays > gtfsExpiringSoonDays {
		return gtfsExpiringSoonDays
	}
	threshold := spanDays / 2
	if threshold < 1 {
		threshold = 1
	}
	return threshold
}

func classifyGtfsFeedHorizon(effectiveEndDate string, now time.Time, expiringSoonDays int) (daysRemaining any, status string) {
	if !isValidGtfsDate(effectiveEndDate) {
		return nil, "unknown"
	}
	endParsed, err := time.Parse("20060102", effectiveEndDate)
	if err != nil {
		return nil, "unknown"
	}
	if expiringSoonDays <= 0 {
		expiringSoonDays = gtfsExpiringSoonDays
	}
	nowLocal := now.In(madrid)
	todayUTC := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, time.UTC)
	endUTC := time.Date(endParsed.Year(), endParsed.Month(), endParsed.Day(), 0, 0, 0, 0, time.UTC)
	days := int(endUTC.Sub(todayUTC) / (24 * time.Hour))
	switch {
	case days < 0:
		return float64(days), "expired"
	case days <= expiringSoonDays:
		return float64(days), "expiring_soon"
	default:
		return float64(days), "ok"
	}
}

func gtfsFeedHealthListFrom(ctx context.Context, ttPool *railTimetables, now time.Time) []any {
	if ctx == nil {
		ctx = context.Background()
	}
	if ttPool == nil {
		ttPool = &sharedRailTT
	}
	out := []any{}
	for _, info := range allGTFSFeedOperators() {
		if ctx.Err() != nil {
			break
		}
		tt, err := ttPool.get(info.ID)
		if err != nil || tt == nil {
			continue
		}
		h := tt.feedHorizon(ctx)
		if ctx.Err() != nil {
			break
		}
		daysRem, status := classifyGtfsFeedHorizon(h.EffectiveEndDate, now, gtfsExpiringSoonThreshold(h))
		cutover := evaluateGtfsCutover(ctx, info.ID, tt, now)
		if ctx.Err() != nil {
			break
		}
		if cutover != nil {
			status = "cutover_stale"
		}
		var feedVer any
		if h.FeedVersion != "" {
			feedVer = h.FeedVersion
		}
		var importedAt any
		if h.ImportedAt != "" {
			importedAt = h.ImportedAt
		}
		entry := O(
			"agencyId", info.ID,
			"name", info.Name,
			"tier", info.Tier,
			"feedVersion", feedVer,
			"importedAt", importedAt,
			"feedEndDate", formatGtfsDateISO(h.FeedEndDate),
			"calendarEndDate", formatGtfsDateISO(h.CalendarEndDate),
			"calendarDatesEndDate", formatGtfsDateISO(h.CalDatesEndDate),
			"effectiveEndDate", formatGtfsDateISO(h.EffectiveEndDate),
			"daysRemaining", daysRem,
			"status", status,
		)
		tt.addWatch(ctx, entry, now, h.EffectiveEndDate)
		if cutover != nil {
			entry.Set("cutoverEffectiveDate", cutover.Cutover.EffectiveDate)
			if cutover.Cutover.ReferenceURL != "" {
				entry.Set("cutoverReferenceUrl", cutover.Cutover.ReferenceURL)
			}
			entry.Set("missingExpectedRoutes", stringSliceToAny(cutover.MissingExpected))
			entry.Set("presentRetiredRoutes", stringSliceToAny(cutover.PresentRetired))
		}
		out = append(out, entry)
	}
	return out
}
