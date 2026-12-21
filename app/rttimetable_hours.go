package main

import (
	"container/list"
	"context"
	"time"
)

const scheduledHoursCacheMax = 32

type scheduledHoursEntry struct {
	date  string
	hours []int
}

// hasServiceHours reports whether this timetable has the precomputed
// service_hours table (imported since format 8; older format-7 files fall back
// to scanning stop_times until their next import). Only a successful probe is
// cached so a transient or canceled call cannot poison subsequent lookups.
func (t *rtTimetable) hasServiceHours(ctx context.Context) (bool, error) {
	t.mu.Lock()
	if t.serviceHoursChecked {
		v := t.hasServiceHoursVal
		t.mu.Unlock()
		return v, nil
	}
	t.mu.Unlock()

	var count int
	if err := t.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'service_hours'`).Scan(&count); err != nil {
		return false, err
	}
	has := count > 0
	t.mu.Lock()
	t.hasServiceHoursVal = has
	t.serviceHoursChecked = true
	t.mu.Unlock()
	return has, nil
}

// scheduledHoursOn is the hours after the service day's reference time
// (0, 1, ... 24, 25 for trips past midnight) in which trains run on one
// service day (calendar and calendar_dates, as for the departures), cached
// per day in a bounded LRU cache for the life of the opened timetable. The
// Dades charts show only the clock hours these fall in: an hour with nothing
// scheduled is not a gap in the data.
func (t *rtTimetable) scheduledHoursOn(ctx context.Context, day time.Time) ([]int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	date := day.Format("20060102")
	t.mu.Lock()
	if elem, ok := t.hours[date]; ok {
		t.hoursOrder.MoveToFront(elem)
		h := elem.Value.(scheduledHoursEntry).hours
		t.mu.Unlock()
		return h, nil
	}
	t.mu.Unlock()

	usePrecomputed, err := t.hasServiceHours(ctx)
	if err != nil {
		return nil, err
	}

	col := gtfsWeekdayColumn[day.Weekday()]
	var query string
	if usePrecomputed {
		query = `WITH active(service_id) AS (
	    SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND ` + col + ` = 1
	    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
	    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2
	  )
	  SELECT DISTINCT sh.hour AS h
	    FROM active a JOIN service_hours sh ON sh.service_id = a.service_id
	   ORDER BY h`
	} else {
		query = `WITH active(service_id) AS (
	    SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND ` + col + ` = 1
	    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
	    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2
	  )
	  SELECT DISTINCT COALESCE(st.departure_sec, st.arrival_sec) / 3600 AS h
	    FROM stop_times st JOIN trips tr ON tr.trip_id = st.trip_id
	   WHERE tr.service_id IN (SELECT service_id FROM active)
	     AND COALESCE(st.departure_sec, st.arrival_sec) IS NOT NULL
	   ORDER BY h`
	}
	rows, err := t.db.QueryContext(ctx, query, date)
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
	if t.hours == nil {
		t.hours = map[string]*list.Element{}
		t.hoursOrder = list.New()
	}
	if elem, ok := t.hours[date]; ok {
		elem.Value = scheduledHoursEntry{date: date, hours: out}
		t.hoursOrder.MoveToFront(elem)
	} else {
		if len(t.hours) >= scheduledHoursCacheMax {
			if oldest := t.hoursOrder.Back(); oldest != nil {
				evicted := oldest.Value.(scheduledHoursEntry)
				delete(t.hours, evicted.date)
				t.hoursOrder.Remove(oldest)
			}
		}
		elem := t.hoursOrder.PushFront(scheduledHoursEntry{date: date, hours: out})
		t.hours[date] = elem
	}
	t.mu.Unlock()
	return out, nil
}
