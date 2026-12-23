package main

import (
	"context"
	"slices"
)

// rideable leaves out the lines without a single trip that goes from one stop to
// another. Some files list them without trips (FGC's replacement bus, four of
// Sabadell) or with one stop per trip (Sitges' SL5): a rider could only open
// them to find nothing.
func (t *rtTimetable) rideable(ctx context.Context, lines []rtRoute) []rtRoute {
	rows, err := t.db.QueryContext(ctx, "SELECT route_id, MAX(COALESCE(stop_count, 0)) FROM trips GROUP BY route_id")
	if err != nil {
		return lines // an old timetable without the counts
	}
	defer rows.Close()
	longest, known := map[string]int{}, false
	for rows.Next() {
		var id string
		var n int
		if rows.Scan(&id, &n) != nil {
			return lines
		}
		longest[id] = n
		known = known || n > 0
	}
	if rows.Err() != nil || !known {
		return lines
	}
	return slices.DeleteFunc(lines, func(r rtRoute) bool {
		return !slices.ContainsFunc(r.RouteIDs, func(id string) bool { return longest[id] >= 2 })
	})
}
