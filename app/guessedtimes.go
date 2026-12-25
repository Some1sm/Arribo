package main

// The hours an operator does not publish. TMB's timetable has those of the main
// stops of each bus line, and TEISA's lacks a few: at the rest they are worked out
// from the distance between the stops that have one, as the journey planner does
// (fillTimes), and always said to be approximate.

import (
	"context"
	"math"
)

// stretch is the part of a trip between two stops with an hour.
type stretch struct {
	fromSeq, toSeq, seq int
	fromStop, toStop    string
}

// guessTimes is when a line leaves a stop its timetable has no hour for, by
// service: nil when it has them, or when there is nothing to work them out from.
func (t *rtTimetable) guessTimes(ctx context.Context, code, stopID string, dir int) (map[string][]stopRun, error) {
	near := func(what, side, order string) string {
		return `(SELECT ` + what + ` FROM stop_times n WHERE n.trip_id = st.trip_id AND n.stop_sequence ` + side + ` st.stop_sequence
		    AND COALESCE(n.departure_sec, n.arrival_sec) IS NOT NULL ORDER BY n.stop_sequence ` + order + ` LIMIT 1)`
	}
	rows, err := t.db.QueryContext(ctx, `WITH here(stop_id) AS (
		    SELECT stop_id FROM stops WHERE stop_id = ?1
		    UNION SELECT stop_id FROM stops WHERE parent_station = ?1
		    UNION SELECT s2.stop_id FROM stops s1 JOIN stops s2
		      ON COALESCE(s1.parent_station, '') != '' AND s2.parent_station = s1.parent_station
		      WHERE s1.stop_id = ?1
		  ), asked AS MATERIALIZED (
		    SELECT t.service_id, st.trip_id, st.stop_sequence, `+near("n.rowid", "<", "DESC")+` AS a, `+near("n.rowid", ">", "ASC")+` AS b
		      FROM here h CROSS JOIN stop_times st ON st.stop_id = h.stop_id AND st.departure_sec IS NULL
		      CROSS JOIN trips t ON t.trip_id = st.trip_id JOIN routes r ON r.route_id = t.route_id
		     WHERE st.arrival_sec IS NULL AND (?3 < 0 OR t.direction_id = ?3)
		       AND (LOWER(COALESCE(NULLIF(r.short_name, ''), r.route_id)) = LOWER(?2) OR LOWER(r.route_id) = LOWER(?2))
		  )
		  SELECT q.service_id, q.trip_id, q.stop_sequence, a.stop_sequence, a.stop_id, COALESCE(a.departure_sec, a.arrival_sec),
		         b.stop_sequence, b.stop_id, COALESCE(b.arrival_sec, b.departure_sec),
		         (SELECT l.stop_id FROM stop_times l WHERE l.trip_id = q.trip_id ORDER BY l.stop_sequence DESC LIMIT 1)
		    FROM asked q CROSS JOIN stop_times a ON a.rowid = q.a CROSS JOIN stop_times b ON b.rowid = q.b`, stopID, code, dir)
	if err != nil {
		return nil, err
	}
	type trip struct {
		service, id, last string
		on                stretch
		left, reached     int
	}
	var trips []trip
	for rows.Next() {
		var r trip
		if rows.Scan(&r.service, &r.id, &r.on.seq, &r.on.fromSeq, &r.on.fromStop, &r.left, &r.on.toSeq, &r.on.toStop, &r.reached, &r.last) == nil && r.reached >= r.left {
			trips = append(trips, r)
		}
	}
	err = rows.Err()
	rows.Close() // before the next question: a connection each
	if err != nil {
		return nil, err
	}
	var out map[string][]stopRun
	parts := map[stretch]float64{}
	for _, r := range trips {
		part, ok := parts[r.on]
		if !ok {
			if part, err = t.partOfStretch(ctx, r.id, r.on); err != nil {
				return nil, err
			}
			parts[r.on] = part
		}
		if out == nil {
			out = map[string][]stopRun{}
		}
		sec := r.left + int(math.Round(float64(r.reached-r.left)*part))
		out[r.service] = append(out[r.service], stopRun{sec, r.last})
	}
	return out, nil
}

// partOfStretch is how far along its stretch a stop is, from 0 to 1.
func (t *rtTimetable) partOfStretch(ctx context.Context, trip string, on stretch) (float64, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT st.stop_sequence, s.lat, s.lon FROM stop_times st JOIN stops s ON s.stop_id = st.stop_id
	  WHERE st.trip_id = ? AND st.stop_sequence BETWEEN ? AND ? ORDER BY st.stop_sequence`, trip, on.fromSeq, on.toSeq)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var lat, lon, gone, here float64
	n, at := 0, 0
	for rows.Next() {
		var seq int
		var y, x float64
		if err := rows.Scan(&seq, &y, &x); err != nil {
			return 0, err
		}
		if n > 0 {
			gone += distM(lat, lon, y, x)
		}
		lat, lon = y, x
		if seq == on.seq {
			here, at = gone, n
		}
		n++
	}
	switch {
	case gone > 0:
		return here / gone, rows.Err()
	case n > 1:
		return float64(at) / float64(n-1), rows.Err()
	}
	return 0, rows.Err()
}

// fillGuessed gives a visit the approximate hours of its day, when its timetable
// has none for the stop.
func (tt *rtTimetable) fillGuessed(ctx context.Context, v *stopVisit, date string) error {
	runs, err := tt.guessTimes(ctx, v.code, v.stopID, v.dir)
	if err != nil || len(runs) == 0 {
		return err
	}
	b, err := tt.scheduleBatch(ctx, secsOf(runs))
	if err != nil {
		return err
	}
	found := map[lineAt][]stopRun{}
	for service := range b.runningOn(date) {
		found[lineAt{}] = append(found[lineAt{}], runs[service]...)
	}
	v.fill(found[lineAt{}], tt.lastStops(ctx, found))
	for _, d := range withShort([]*stopLineDay{v.out}) {
		d.Approx = true
	}
	return nil
}

func secsOf(runs map[string][]stopRun) map[string][]int {
	out := make(map[string][]int, len(runs))
	for service, list := range runs {
		for _, r := range list {
			out[service] = append(out[service], r.sec)
		}
	}
	return out
}
