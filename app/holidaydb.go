package main

// The holidays of an imported timetable (holidayservice.go), written into it:
// calendar_dates gets the changes, so that everything that asks which trips run
// a day agrees, holiday_service what to say of each line, and holiday_changes
// how it was, to work it out again when the list of holidays changes.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// holidayMethod changes when findHolidayFix or findTimetableHoles does.
const holidayMethod = "3"

const holidayTables = `
CREATE TABLE IF NOT EXISTS holiday_service (date TEXT, route_id TEXT, kind TEXT, PRIMARY KEY (date, route_id)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS holiday_changes (service_id TEXT, date TEXT, before INTEGER, PRIMARY KEY (service_id, date)) WITHOUT ROWID;`

// dbRunner is a database or a transaction.
type dbRunner interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func eachSQLRow(ctx context.Context, db dbRunner, q string, scan func(*sql.Rows) error) error {
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// readServices reads when each service of a timetable runs and how many trips
// each line has in it, with the first and last day of all.
func readServices(ctx context.Context, db dbRunner) (services map[string]*serviceDays, lines []routeService, from, to string, err error) {
	services = map[string]*serviceDays{}
	get := func(id string) *serviceDays {
		if services[id] == nil {
			services[id] = &serviceDays{added: map[string]bool{}, removed: map[string]bool{}}
		}
		return services[id]
	}
	widen := func(a, b string) {
		if isValidGtfsDate(a) && (from == "" || a < from) {
			from = a
		}
		if isValidGtfsDate(b) && b > to {
			to = b
		}
	}
	err = eachSQLRow(ctx, db, `SELECT service_id, COALESCE(sunday, 0), COALESCE(monday, 0), COALESCE(tuesday, 0), COALESCE(wednesday, 0),
	  COALESCE(thursday, 0), COALESCE(friday, 0), COALESCE(saturday, 0), COALESCE(start_date, ''), COALESCE(end_date, '') FROM calendar`, func(r *sql.Rows) error {
		var id string
		var d [7]int
		var w serviceWeek
		if err := r.Scan(&id, &d[0], &d[1], &d[2], &d[3], &d[4], &d[5], &d[6], &w.start, &w.end); err != nil {
			return err
		}
		for i, on := range d {
			w.days[i] = on == 1
		}
		if w.days != ([7]bool{}) {
			get(id).weeks = append(get(id).weeks, w)
			widen(w.start, w.end)
		}
		return nil
	})
	if err == nil {
		err = eachSQLRow(ctx, db, `SELECT service_id, COALESCE(date, ''), COALESCE(exception_type, 0) FROM calendar_dates`, func(r *sql.Rows) error {
			var id, date string
			var kind int
			if err := r.Scan(&id, &date, &kind); err != nil {
				return err
			}
			switch kind {
			case 1:
				get(id).added[date] = true
				widen(date, date)
			case 2:
				get(id).removed[date] = true
			}
			return nil
		})
	}
	if err == nil {
		err = eachSQLRow(ctx, db, `SELECT t.route_id, COALESCE(NULLIF(MAX(r.short_name), ''), t.route_id), COALESCE(MAX(r.gtfs_agency_id), ''), t.service_id, COUNT(*), COALESCE(MAX(r.route_type), 3)
		  FROM (SELECT route_id, service_id FROM trips) t LEFT JOIN routes r ON r.route_id = t.route_id GROUP BY 1, 4 ORDER BY 1, 4`, func(r *sql.Rows) error {
			var l routeService
			if err := r.Scan(&l.route, &l.name, &l.company, &l.service, &l.trips, &l.mode); err != nil {
				return err
			}
			lines = append(lines, l)
			return nil
		})
	}
	return services, lines, from, to, err
}

// holidayKey says with which holidays and which method a timetable was put
// right.
func holidayKey(from, to string) string {
	h := fnv.New64a()
	for _, d := range regionalHolidaysBetween(from, to) {
		_, _ = io.WriteString(h, gtfsDay(d)+" ")
	}
	return holidayMethod + ":" + from + ":" + to + ":" + strconv.FormatUint(h.Sum64(), 36)
}

// fixHolidays puts the holidays of a timetable right, and writes what it did.
func fixHolidays(ctx context.Context, db dbRunner) error {
	if _, err := db.ExecContext(ctx, holidayTables); err != nil {
		return err
	}
	// Back to what the operator published.
	for _, q := range []string{
		`DELETE FROM calendar_dates WHERE EXISTS (SELECT 1 FROM holiday_changes h WHERE h.service_id = calendar_dates.service_id AND h.date = calendar_dates.date)`,
		`INSERT INTO calendar_dates (agency_id, service_id, date, exception_type)
		  SELECT (SELECT value FROM gtfs_meta WHERE key = 'agency_id'), service_id, date, before FROM holiday_changes WHERE before > 0`,
		`DELETE FROM holiday_changes`, `DELETE FROM holiday_service`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if err := ownServices(ctx, db); err != nil {
		return err
	}
	services, lines, from, to, err := readServices(ctx, db)
	if err != nil {
		return err
	}
	fix := findHolidayFix(services, lines, regionalHolidaysBetween(from, to))
	for _, c := range fix.changes {
		s, before, now := services[c.service], 0, 2
		if s.added[c.date] {
			before = 1
		}
		if s.removed[c.date] {
			before = 2
		}
		if c.on {
			now = 1
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO holiday_changes (service_id, date, before) VALUES (?, ?, ?)`, c.service, c.date, before); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM calendar_dates WHERE service_id = ? AND date = ?`, c.service, c.date); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO calendar_dates (agency_id, service_id, date, exception_type)
		  VALUES ((SELECT value FROM gtfs_meta WHERE key = 'agency_id'), ?, ?, ?)`, c.service, c.date, now); err != nil {
			return err
		}
	}
	if err := writeWatch(ctx, db, services, lines, from, to); err != nil {
		return err
	}
	for date, marks := range fix.marks {
		for route, kind := range marks {
			if _, err := db.ExecContext(ctx, `INSERT INTO holiday_service (date, route_id, kind) VALUES (?, ?, ?)`, date, route, kind); err != nil {
				return err
			}
		}
	}
	_, err = db.ExecContext(ctx, `INSERT OR REPLACE INTO gtfs_meta (key, value) VALUES ('holidays', ?), ('holidays_from', ?), ('holidays_to', ?)`,
		holidayKey(from, to), from, to)
	return err
}

// holidaysCurrent is whether the timetable at path has its holidays put right
// with the list we have now.
func holidaysCurrent(path string) bool {
	tt, err := openRtTimetable(path)
	if err != nil || tt == nil {
		return true // no timetable: nothing to put right
	}
	defer tt.db.Close()
	meta := func(key string) string {
		var v sql.NullString
		_ = tt.db.QueryRow(`SELECT value FROM gtfs_meta WHERE key = ?`, key).Scan(&v)
		return v.String
	}
	return meta("holidays") == holidayKey(meta("holidays_from"), meta("holidays_to"))
}

// refixHolidays does it to a timetable already imported, in a copy that takes
// its place: the readers have the old one open. It keeps its age, which says
// when it is to be downloaded again.
func refixHolidays(ctx context.Context, path string) (err error) {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+tmp)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	err = func() error {
		defer db.Close()
		if _, err := db.ExecContext(ctx, `PRAGMA journal_mode = OFF; PRAGMA synchronous = OFF; PRAGMA temp_store = MEMORY`); err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := fixHolidays(ctx, tx); err != nil {
			return errors.Join(err, tx.Rollback())
		}
		return tx.Commit()
	}()
	if err != nil {
		return err
	}
	// A new time, so that the readers open it, and next to the old one.
	when := fi.ModTime().Add(time.Millisecond)
	if err = os.Chtimes(tmp, when, when); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// refixHolidaysOf brings the timetables of srcs up to the holidays we know.
func refixHolidaysOf(ctx context.Context, srcs []rtSource) {
	for _, src := range srcs {
		if ctx.Err() != nil {
			return
		}
		path := gtfsTimetablePath(src.AgencyID)
		if holidaysCurrent(path) {
			continue
		}
		start := time.Now()
		if err := refixHolidays(ctx, path); err != nil {
			log.Printf("[GTFS] %s: holidays not worked out: %v", src.AgencyID, err)
			continue
		}
		log.Printf("[GTFS] %s: holidays worked out in %v", src.AgencyID, time.Since(start).Round(time.Millisecond))
	}
}

// ---- reading it ----

// holidayDay is what is known of an operator's lines on one holiday.
type holidayDay struct {
	date  string
	lines map[string]string // code -> deduced or unsure
}

// holidayOn is nil on an ordinary day and for a timetable that has nothing to
// say of that one. The lines are looked up by the code they are asked with.
func (t *rtTimetable) holidayOn(ctx context.Context, day time.Time) *holidayDay {
	if t == nil || t.db == nil || !isRegionalHoliday(day.UnixMilli()) {
		return nil
	}
	date := gtfsDay(day)
	t.mu.Lock()
	for _, h := range t.holidays {
		if h.date == date {
			t.mu.Unlock()
			return h
		}
	}
	t.mu.Unlock()
	h := &holidayDay{date: date, lines: map[string]string{}}
	rows, err := t.db.QueryContext(ctx, `SELECT COALESCE(NULLIF(r.short_name, ''), r.route_id), r.route_id, h.kind
	  FROM holiday_service h JOIN routes r ON r.route_id = h.route_id WHERE h.date = ?`, date)
	if err != nil {
		return nil // imported before there were holidays in it
	}
	defer rows.Close()
	for rows.Next() {
		var code, route, kind string
		if rows.Scan(&code, &route, &kind) != nil {
			return nil
		}
		for _, k := range []string{code, route} {
			if h.lines[strings.ToLower(k)] != holidayUnsure {
				h.lines[strings.ToLower(k)] = kind
			}
		}
	}
	if rows.Err() != nil {
		return nil
	}
	t.mu.Lock()
	if len(t.holidays) >= 3 {
		t.holidays = t.holidays[1:]
	}
	t.holidays = append(t.holidays[:len(t.holidays):len(t.holidays)], h)
	t.mu.Unlock()
	return h
}

// kind is "" for a line there is nothing to say of.
func (h *holidayDay) kind(code string) string {
	if h == nil {
		return ""
	}
	return h.lines[strings.ToLower(code)]
}

// holidayNote is what a visitor is told of a line that day; nil when nothing.
func holidayNote(day time.Time, kind string) *Obj {
	if kind == "" {
		return nil
	}
	var name any
	if info := holidayInfo(day.UnixMilli()); info != nil {
		name = info.Get("name")
	}
	return O("date", fmt.Sprintf("%04d-%02d-%02d", day.Year(), day.Month(), day.Day()), "name", name, "kind", kind)
}
