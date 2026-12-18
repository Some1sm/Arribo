package main

// Scheduled times from an imported GTFS timetable (arribo gtfs-import),
// used to turn predicted GTFS-RT times into delays for feeds that send no
// delay field (FGC). The file is opened read-only; it is not the history
// database and the server world never uses it.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// rtTimetable answers scheduled-time lookups from one imported GTFS file.
type rtTimetable struct {
	db                *sql.DB
	mu                sync.Mutex
	cache             map[string]int64    // trip_id + "\x00" + stop_id -> scheduled seconds (-1 = none)
	names             map[string]string   // line and stop name lookups
	cols              map[string]bool     // "table.column" -> present (looked up via PRAGMA table_info)
	hours             map[string][]int    // scheduledHoursOn per service day (YYYYMMDD)
	horizonChecked    bool                // feedHorizon queried once per immutable DB handle
	horizon           gtfsFeedHorizon     // cached GTFS calendar horizon metadata
	calDatesChecked   bool                // activeCalendarDates queried once per immutable DB handle
	calDates          []gtfsCalDate       // sorted ascending distinct active calendar_dates (exception_type = 1)
	routeNamesChecked bool                // routeShortNames queried once per immutable DB handle
	routeNames        map[string]struct{} // cached uppercased route short_name/route_id set
	numMu             sync.Mutex          // guards byNumber, built on first use (gtfsrtld.go)
	byNumber          map[string][]string // train number -> trip ids
}

// openRtTimetable opens the imported timetable at path read-only, or
// returns nil when the file is missing.
func openRtTimetable(p string) (*rtTimetable, error) {
	if _, err := os.Stat(p); err != nil {
		return nil, nil
	}
	db, err := sql.Open("sqlite", "file:"+p+"?mode=ro&immutable=1&_pragma=cache_size(-2000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(2 * time.Minute)
	return &rtTimetable{db: db, cache: map[string]int64{}}, nil
}

// scheduledSec is the trip's scheduled arrival (else departure) at stopID,
// in seconds after the service day's reference time. ok is false when the
// timetable has no such stop on that trip. A trip visiting the stop twice
// (a loop) gets its first visit.
func (t *rtTimetable) scheduledSec(ctx context.Context, tripID, stopID string) (int64, bool) {
	return t.lookupInt64(ctx, tripID+"\x00"+stopID, `SELECT COALESCE(arrival_sec, departure_sec) FROM stop_times
	  WHERE trip_id = ? AND stop_id = ? ORDER BY stop_sequence LIMIT 1`, tripID, stopID)
}

// originSec is the trip's scheduled departure (else arrival) from its first
// stop, in seconds after the service day's reference time (cached, bounded).
func (t *rtTimetable) originSec(ctx context.Context, tripID string) (int64, bool) {
	return t.lookupInt64(ctx, "\x02"+tripID, `SELECT COALESCE(departure_sec, arrival_sec) FROM stop_times
	  WHERE trip_id = ? ORDER BY stop_sequence LIMIT 1`, tripID)
}

// gtfsServiceDayRefDate is the reference instant of a GTFS service date in
// Europe/Madrid: "noon minus 12 hours", which is local midnight except on
// DST change days, where GTFS times count from it.
func gtfsServiceDayRefDate(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 12, 0, 0, 0, madrid).Add(-12 * time.Hour)
}

// gtfsServiceDayRef is the reference instant of a GTFS service date
// (YYYYMMDD) in Europe/Madrid: "noon minus 12 hours", which is local
// midnight except on DST change days, where GTFS times count from it.
func gtfsServiceDayRef(date string) (time.Time, error) {
	d, err := time.ParseInLocation("20060102", date, madrid)
	if err != nil {
		return time.Time{}, fmt.Errorf("bad service date %q", date)
	}
	return gtfsServiceDayRefDate(d.Year(), d.Month(), d.Day()), nil
}

// tripUpdateComputedDelay derives a delay from predicted times: at the
// first stop update that has a predicted arrival (else departure) time and
// a scheduled time in the timetable, predicted minus scheduled. It needs the
// trip's start_date; nil when anything is missing.
func tripUpdateComputedDelay(ctx context.Context, tt *rtTimetable, tu *TripUpdate) *int32 {
	if tt == nil || tu.Trip.TripID == "" || tu.Trip.StartDate == "" {
		return nil
	}
	ref, err := gtfsServiceDayRef(tu.Trip.StartDate)
	if err != nil {
		return nil
	}
	for _, s := range tu.StopTimeUpdates {
		ev := s.Arrival
		if ev == nil || ev.Time == nil {
			ev = s.Departure
		}
		if d := s.Departure; d != nil && d.Time != nil && tt.originStop(ctx, tu.Trip.TripID) == s.StopID {
			ev = d // at the trip's first stop: its departure (see originStop)
		}
		if ev == nil || ev.Time == nil || s.StopID == "" {
			continue
		}
		sched, ok := tt.scheduledSec(ctx, tu.Trip.TripID, s.StopID)
		if !ok {
			continue
		}
		d := int32(*ev.Time - (ref.Unix() + sched))
		return &d
	}
	return nil
}

// hasTrip reports whether the timetable has trip_id (cached, bounded).
func (t *rtTimetable) hasTrip(ctx context.Context, tripID string) bool {
	_, ok := t.lookupInt64(ctx, "\x01"+tripID, `SELECT 1 FROM trips WHERE trip_id = ? LIMIT 1`, tripID)
	return ok
}

// lookupInt64 runs a one-value integer query with a bounded cache keyed by key.
// Negative values (specifically -1) represent cached misses.
func (t *rtTimetable) lookupInt64(ctx context.Context, key, query string, args ...any) (int64, bool) {
	t.mu.Lock()
	if v, hit := t.cache[key]; hit {
		t.mu.Unlock()
		return v, v >= 0
	}
	t.mu.Unlock()
	var val sql.NullInt64
	v := int64(-1)
	if t.db.QueryRowContext(ctx, query, args...).Scan(&val) == nil && val.Valid {
		v = val.Int64
	}
	t.mu.Lock()
	if t.cache == nil || len(t.cache) > 10000 { // bounded: a day's trips are far fewer
		t.cache = map[string]int64{}
	}
	t.cache[key] = v
	t.mu.Unlock()
	return v, v >= 0
}

// lookupString runs a one-value query with a bounded cache keyed by key.
func (t *rtTimetable) lookupString(ctx context.Context, key, q, arg string) string {
	t.mu.Lock()
	if t.names == nil {
		t.names = map[string]string{}
	}
	if v, hit := t.names[key]; hit {
		t.mu.Unlock()
		return v
	}
	t.mu.Unlock()
	var s sql.NullString
	_ = t.db.QueryRowContext(ctx, q, arg).Scan(&s)
	t.mu.Lock()
	if len(t.names) > 50000 {
		t.names = map[string]string{}
	}
	t.names[key] = s.String
	t.mu.Unlock()
	return s.String
}

// tripLine is the trip's route short name (else long name), "" if unknown.
func (t *rtTimetable) tripLine(ctx context.Context, tripID string) string {
	return t.lookupString(ctx, "L\x00"+tripID, `SELECT COALESCE(NULLIF(r.short_name, ''), r.long_name)
	  FROM trips t JOIN routes r ON r.route_id = t.route_id WHERE t.trip_id = ? LIMIT 1`, tripID)
}

// routeLine is a route id's line code as the catalog names it (short name,
// else route id), or "" when the timetable has no such route.
// tripHeadsign is a trip's headsign (the import fills a missing one with its
// last station), or "".
func (t *rtTimetable) tripHeadsign(ctx context.Context, tripID string) string {
	return t.lookupString(ctx, "H\x00"+tripID, `SELECT COALESCE(headsign, '') FROM trips WHERE trip_id = ? LIMIT 1`, tripID)
}

func (t *rtTimetable) routeLine(ctx context.Context, routeID string) string {
	return t.lookupString(ctx, "Q\x00"+routeID, `SELECT COALESCE(NULLIF(short_name, ''), route_id) FROM routes WHERE route_id = ? LIMIT 1`, routeID)
}

// tripDirection is the trip's direction_id, -1 if unknown.
func (t *rtTimetable) tripDirection(ctx context.Context, tripID string) int {
	v := t.lookupString(ctx, "D\x00"+tripID, `SELECT CAST(direction_id AS TEXT) FROM trips WHERE trip_id = ? LIMIT 1`, tripID)
	switch v {
	case "0":
		return 0
	case "1":
		return 1
	}
	return -1
}

// stopName is the stop's name, "" if unknown.
func (t *rtTimetable) stopName(ctx context.Context, stopID string) string {
	return t.lookupString(ctx, "S\x00"+stopID, `SELECT name FROM stops WHERE stop_id = ? LIMIT 1`, stopID)
}

// hasColumn reports whether table contains column, caching successful probes
// in t.cols. One PRAGMA table_info call records every column of the table
// (plus a "table.*" marker), so probing several columns of the same table
// costs a single SQLite query. Only internal literal table names are
// accepted; query or scan errors return false without caching so a
// transient/canceled call cannot poison subsequent probes.
func (t *rtTimetable) hasColumn(ctx context.Context, table, column string) bool {
	var pragma string
	switch table {
	case "stops":
		pragma = `PRAGMA table_info(stops)`
	case "trips":
		pragma = `PRAGMA table_info(trips)`
	default:
		return false
	}
	key := table + "." + column
	inspected := table + ".*"
	t.mu.Lock()
	if v, ok := t.cols[key]; ok {
		t.mu.Unlock()
		return v
	}
	if t.cols[inspected] {
		t.mu.Unlock()
		return false
	}
	t.mu.Unlock()
	rows, err := t.db.QueryContext(ctx, pragma)
	if err != nil {
		return false
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return false
	}
	has := false
	t.mu.Lock()
	if t.cols == nil {
		t.cols = map[string]bool{}
	}
	for _, name := range names {
		k := table + "." + name
		if _, set := t.cols[k]; !set {
			t.cols[k] = true
		}
		if name == column {
			has = true
		}
	}
	t.cols[inspected] = true
	if _, set := t.cols[key]; !set {
		t.cols[key] = has
	}
	v := t.cols[key]
	t.mu.Unlock()
	return v
}

// hasPlatformCodes reports whether this timetable has stops.platform_code
// (imported since format 3; an older file lacks it until its next import).
func (t *rtTimetable) hasPlatformCodes(ctx context.Context) bool {
	return t.hasColumn(ctx, "stops", "platform_code")
}

// hasStopCodes reports whether this timetable has stops.stop_code
// (imported since format 5; an older file lacks it until its next import).
func (t *rtTimetable) hasStopCodes(ctx context.Context) bool {
	return t.hasColumn(ctx, "stops", "stop_code")
}

// hasMaxStopSeq reports whether this timetable has trips.max_stop_sequence
// (imported since format 4; an older file lacks it until its next import).
func (t *rtTimetable) hasMaxStopSeq(ctx context.Context) bool {
	return t.hasColumn(ctx, "trips", "max_stop_sequence")
}

// hasStopCount reports whether this timetable has trips.stop_count
// (imported since format 6; an older file lacks it until its next import).
func (t *rtTimetable) hasStopCount(ctx context.Context) bool {
	return t.hasColumn(ctx, "trips", "stop_count")
}

// platformSQL is an SQL expression for the platform code of the stop in
// col ("" when the timetable has none).
func (t *rtTimetable) platformSQL(col string) string {
	if !t.hasPlatformCodes(context.Background()) {
		return "''"
	}
	return "COALESCE((SELECT platform_code FROM stops ps WHERE ps.stop_id = " + col + "), '')"
}

// platformCodes lists the platforms of stopID's station as [stop id, code],
// only those with a code.
func (t *rtTimetable) platformCodes(ctx context.Context, stopID string) ([][2]string, error) {
	if !t.hasPlatformCodes(ctx) {
		return nil, nil
	}
	ids, err := t.stationPlatforms(ctx, []string{stopID})
	if err != nil {
		return nil, err
	}
	var out [][2]string
	for _, id := range ids {
		var code sql.NullString
		if t.db.QueryRowContext(ctx, `SELECT platform_code FROM stops WHERE stop_id = ?`, id).Scan(&code) == nil && code.String != "" {
			out = append(out, [2]string{id, code.String})
		}
	}
	return out, nil
}

// scheduledHoursOn is the hours after the service day's reference time
// (0, 1, ... 24, 25 for trips past midnight) in which trains run on one
// service day (calendar and calendar_dates, as for the departures), cached
// per day for the life of the opened timetable. The Dades charts show only
// the clock hours these fall in: an hour with nothing scheduled is not a
// gap in the data.
func (t *rtTimetable) scheduledHoursOn(ctx context.Context, day time.Time) ([]int, error) {
	date := day.Format("20060102")
	t.mu.Lock()
	if h, ok := t.hours[date]; ok {
		t.mu.Unlock()
		return h, nil
	}
	t.mu.Unlock()
	col := gtfsWeekdayColumn[day.Weekday()]
	rows, err := t.db.QueryContext(ctx, `WITH active(service_id) AS (
	    SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND `+col+` = 1
	    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
	    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2
	  )
	  SELECT DISTINCT COALESCE(st.departure_sec, st.arrival_sec) / 3600 AS h
	    FROM stop_times st JOIN trips tr ON tr.trip_id = st.trip_id
	   WHERE tr.service_id IN (SELECT service_id FROM active)
	     AND COALESCE(st.departure_sec, st.arrival_sec) IS NOT NULL
	   ORDER BY h`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int{}
	for rows.Next() {
		var h int
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	t.mu.Lock()
	if t.hours == nil || len(t.hours) > 32 {
		t.hours = map[string][]int{}
	}
	t.hours[date] = out
	t.mu.Unlock()
	return out, nil
}

// originStop is the trip's first stop ("" if unknown), cached and bounded.
// At that stop a feed's arrival time is the vehicle reaching its terminus
// before it sets off, so it reads as early by the layover: TRAM sent
// arrivals 3 to 8 minutes before the scheduled departure and departures on
// time (2026-11-24), and every Trambesòs trip read 2 to 15 minutes early.
// The trip's departure is the time that compares with the timetable there.
func (t *rtTimetable) originStop(ctx context.Context, tripID string) string {
	if t == nil || tripID == "" {
		return ""
	}
	key := "\x04" + tripID
	t.mu.Lock()
	if v, hit := t.names[key]; hit {
		t.mu.Unlock()
		return v
	}
	t.mu.Unlock()
	var stop string
	if err := t.db.QueryRowContext(ctx, `SELECT stop_id FROM stop_times WHERE trip_id = ? ORDER BY stop_sequence LIMIT 1`, tripID).Scan(&stop); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return "" // a read error: not cached
		}
	}
	stop = strings.TrimSpace(stop)
	t.mu.Lock()
	if t.names == nil || len(t.names) > 50000 {
		t.names = map[string]string{}
	}
	t.names[key] = stop
	t.mu.Unlock()
	return stop
}
