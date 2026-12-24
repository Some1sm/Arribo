package main

// Direction inference for timetables without direction_id. Neither
// Renfe's Cercanías GTFS nor FGC's sends a direction_id column (checked
// 2026-11-21), so every trip and every live train had an unknown direction:
// a line had one "direction" holding both ways, and the line view's
// one-direction mode showed no trains at all. This derives the direction
// from the operator's own stop order and nothing else: per line (route
// short name), its trip with the most stations is the reference; a trip
// that visits two of the reference's stations in the same order is
// direction 0, in the reverse order direction 1. A trip sharing fewer than
// two stations with the reference, or only stations the reference visits
// twice, stays unknown (NULL). Lines whose trips already carry a
// direction_id are left as the operator sent them.

import (
	"context"
	"database/sql"
	"math"
	"sort"
)

// gtfsImportFormat is written to gtfs_meta as "import_format". A timetable
// imported by an older format (no direction inference) is re-imported at
// the next refresh check, even when it is not yet stale.
// 3: stops.platform_code (FGC names each platform; Renfe sends none).
// 4: stop_times(stop_id, arrival_sec) index and trips.max_stop_sequence.
// 5: stops.stop_code (Generalitat GTFS stop_code matches Girona appbus codi).
// 6: trips.stop_count (exact stop count per trip for lineProfiles).
// 7: spatial stop pairing and endpoint-reversal direction inference.
// 8: stops published in the wrong place are put right (stopfixes.go), and the
// indexes hold what the planner reads of a departure: twice as fast. service_id
// goes last, or SQLite looks each trip up once per service of the day.
// 9: which stops and trips one can use in a wheelchair, and the times to change
// that the file gives (gtfschanges.go).
const gtfsImportFormat = "9"

const (
	// spatialStopPairMaxM is the maximum distance between opposite-curb stops
	// when pairing an unoriented pattern against an oriented pattern.
	spatialStopPairMaxM = 200.0
	// endpointReversalMaxM is the maximum terminal distance for the strict
	// endpoint-reversal fallback and the circular-loop start/end guard.
	endpointReversalMaxM = 250.0
	// endpointReversalMinBearingDeg is the minimum angular difference between
	// start-to-end bearings required by the endpoint-reversal fallback.
	endpointReversalMinBearingDeg = 120.0
)

// inferDirections fills trips.direction_id for routes where no trip has
// one, and returns how many trips got a direction.
func inferDirections(ctx context.Context, db *sql.DB) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	lines, err := queryStrings(ctx, db, `SELECT `+gtfsLineKeySQL+` FROM trips t JOIN routes r ON r.route_id = t.route_id
	  GROUP BY `+gtfsLineKeySQL+` HAVING COUNT(t.direction_id) = 0`)
	if err != nil {
		return 0, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	upd, err := tx.PrepareContext(ctx, `UPDATE trips SET direction_id = ? WHERE trip_id = ?`)
	if err != nil {
		return 0, err
	}
	defer upd.Close()
	set := 0
	for _, line := range lines {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		seqs, coords, err := tripStopSequences(ctx, tx, line)
		if err != nil {
			return 0, err
		}
		dirs := inferRouteDirectionsWithCoords(seqs, coords)
		ids := make([]string, 0, len(dirs))
		for id := range dirs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			if _, err := upd.ExecContext(ctx, dirs[id], id); err != nil {
				return 0, err
			}
			set++
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return set, nil
}

// inferRouteDirections maps trip id -> 0 or 1 for the trips whose direction
// can be told from exact station IDs alone.
func inferRouteDirections(seqs map[string][]string) map[string]int {
	return inferRouteDirectionsWithCoords(seqs, nil)
}

// inferRouteDirectionsWithCoords maps trip id -> 0 or 1 for the trips whose
// direction can be told. The reference is the trip with the most stations (on
// a tie, the smallest trip id): direction 0.
//
// Pass 1 spreads from oriented trips to unoriented trips that share two exact
// stations with them (BFS), preserving rail and shared-stop behavior.
// If unoriented patterns remain and stop coordinates are available, pass 2
// pairs opposite-curb stops within spatialStopPairMaxM and pass 3 applies a
// strict endpoint-reversal fallback, propagating each newly oriented pattern
// through the same exact-station BFS loop.
func inferRouteDirectionsWithCoords(seqs map[string][]string, coords map[string]LatLon) map[string]int {
	type pattern struct {
		key   string
		stops []string
		trips []string
		dir   int // -1 unknown
	}
	byKey := map[string]*pattern{}
	refTrip := ""
	for id, s := range seqs {
		if refTrip == "" || len(s) > len(seqs[refTrip]) || (len(s) == len(seqs[refTrip]) && id < refTrip) {
			refTrip = id
		}
		k := ""
		for _, st := range s {
			k += st + "\x00"
		}
		p := byKey[k]
		if p == nil {
			p = &pattern{key: k, stops: s, dir: -1}
			byKey[k] = p
		}
		p.trips = append(p.trips, id)
	}
	out := map[string]int{}
	if refTrip == "" {
		return out
	}
	pats := make([]*pattern, 0, len(byKey))
	for _, p := range byKey {
		pats = append(pats, p)
	}
	sort.Slice(pats, func(i, j int) bool {
		if len(pats[i].stops) != len(pats[j].stops) {
			return len(pats[i].stops) > len(pats[j].stops)
		}
		return pats[i].key < pats[j].key
	})
	// Spread from the reference, breadth first: each newly oriented pattern
	// is compared once with the still unknown patterns that share a station
	// with it (in the fixed pattern order), using its station positions.
	byStation := map[string][]int{}
	for i, p := range pats {
		seen := map[string]bool{}
		for _, st := range p.stops {
			if !seen[st] {
				seen[st] = true
				byStation[st] = append(byStation[st], i)
			}
		}
	}
	runExactBFS := func(queue []int) {
		for len(queue) > 0 {
			o := pats[queue[0]]
			queue = queue[1:]
			pos, twice := stationPositions(o.stops)
			var cand []int
			seenCand := map[int]bool{}
			for st := range pos {
				for _, i := range byStation[st] {
					if !seenCand[i] && pats[i].dir < 0 {
						seenCand[i] = true
						cand = append(cand, i)
					}
				}
			}
			sort.Ints(cand)
			for _, i := range cand {
				if same, ok := orderAgainst(pos, twice, pats[i].stops); ok {
					pats[i].dir = o.dir
					if !same {
						pats[i].dir = 1 - o.dir
					}
					queue = append(queue, i)
				}
			}
		}
	}
	var queue []int
	for i, p := range pats {
		for _, t := range p.trips {
			if t == refTrip {
				p.dir = 0
				queue = append(queue, i)
			}
		}
	}
	// Pass 1: exact-station BFS.
	runExactBFS(queue)

	// Pass 2 & 3: spatial opposite-curb stop pairing and endpoint-reversal
	// fallback, only when unoriented patterns remain and coordinates exist.
	hasUnoriented := func() bool {
		for _, p := range pats {
			if p.dir < 0 {
				return true
			}
		}
		return false
	}
	if len(coords) > 0 && hasUnoriented() {
		for hasUnoriented() {
			orientedIdx := -1
			// Pass 2: deterministic spatial stop pairing.
			for _, o := range pats {
				if o.dir < 0 {
					continue
				}
				pos, twice := stationPositions(o.stops)
				for j, c := range pats {
					if c.dir >= 0 {
						continue
					}
					if same, ok := spatialOrderAgainst(o.stops, pos, twice, c.stops, coords); ok {
						c.dir = o.dir
						if !same {
							c.dir = 1 - o.dir
						}
						orientedIdx = j
						break
					}
				}
				if orientedIdx >= 0 {
					break
				}
			}
			// Pass 3: strict endpoint-reversal fallback when spatial pairing
			// found no new orientation.
			if orientedIdx < 0 {
				for _, o := range pats {
					if o.dir < 0 {
						continue
					}
					for j, c := range pats {
						if c.dir >= 0 {
							continue
						}
						if isEndpointReversal(o.stops, c.stops, coords) {
							c.dir = 1 - o.dir
							orientedIdx = j
							break
						}
					}
					if orientedIdx >= 0 {
						break
					}
				}
			}
			if orientedIdx < 0 {
				break
			}
			// Propagate the newly oriented pattern via exact-station BFS so
			// secondary variants sharing exact stops with it get oriented first.
			runExactBFS([]int{orientedIdx})
		}
	}

	for _, p := range pats {
		if p.dir >= 0 {
			for _, t := range p.trips {
				out[t] = p.dir
			}
		}
	}
	return out
}

func validStopCoord(c LatLon) bool {
	if math.IsNaN(c.Lat) || math.IsInf(c.Lat, 0) || math.IsNaN(c.Lon) || math.IsInf(c.Lon, 0) {
		return false
	}
	if c.Lat == 0 && c.Lon == 0 {
		return false
	}
	return c.Lat >= -90 && c.Lat <= 90 && c.Lon >= -180 && c.Lon <= 180
}

// spatialOrderAgainst pairs each stop of b with its nearest stop in a within
// spatialStopPairMaxM (breaking ties by smallest distance then stop ID), skips
// stops that a visits more than once, and determines whether b traverses those
// paired stops in ascending (same=true) or descending (same=false) order.
func spatialOrderAgainst(aStops []string, pos map[string]int, twice map[string]bool, bStops []string, coords map[string]LatLon) (same, ok bool) {
	// Deduplicate aStops with valid coordinates in deterministic order for nearest search.
	type aNode struct {
		id    string
		coord LatLon
	}
	aNodes := make([]aNode, 0, len(pos))
	seenA := make(map[string]bool, len(pos))
	for _, st := range aStops {
		if seenA[st] {
			continue
		}
		seenA[st] = true
		c, has := coords[st]
		if !has || !validStopCoord(c) {
			continue
		}
		aNodes = append(aNodes, aNode{id: st, coord: c})
	}
	if len(aNodes) < 2 {
		return false, false
	}

	var matched []int
	distinct := map[int]bool{}
	for _, bst := range bStops {
		bc, has := coords[bst]
		if !has || !validStopCoord(bc) {
			continue
		}
		bestStop := ""
		bestD := math.Inf(1)
		for _, an := range aNodes {
			d := distM(bc.Lat, bc.Lon, an.coord.Lat, an.coord.Lon)
			if d <= spatialStopPairMaxM && (d < bestD || (d == bestD && an.id < bestStop)) {
				bestD = d
				bestStop = an.id
			}
		}
		if bestStop == "" || twice[bestStop] {
			continue
		}
		p := pos[bestStop]
		if len(matched) == 0 || matched[len(matched)-1] != p {
			matched = append(matched, p)
		}
		distinct[p] = true
	}
	if len(distinct) < 2 || len(matched) < 2 {
		return false, false
	}
	asc, desc := 0, 0
	for i := 1; i < len(matched); i++ {
		if matched[i] > matched[i-1] {
			asc++
		} else if matched[i] < matched[i-1] {
			desc++
		}
	}
	if asc > 0 && desc == 0 {
		return true, true
	}
	if desc > 0 && asc == 0 {
		return false, true
	}
	// Allow minor opposite-curb stagger on longer corridors only when one
	// direction strongly dominates and agrees with overall start-to-end order.
	if len(distinct) >= 3 {
		if asc >= 2*desc && matched[len(matched)-1] > matched[0] {
			return true, true
		}
		if desc >= 2*asc && matched[len(matched)-1] < matched[0] {
			return false, true
		}
	}
	return false, false
}

func hasRepeatedStop(stops []string) bool {
	seen := make(map[string]bool, len(stops))
	for _, st := range stops {
		if seen[st] {
			return true
		}
		seen[st] = true
	}
	return false
}

func bearingDiffDeg(a, b float64) float64 {
	d := math.Abs(a - b)
	if d > 180 {
		d = 360 - d
	}
	return d
}

// isEndpointReversal reports whether b is a reverse-direction counterpart of a
// based on bidirectional terminal proximity (<= endpointReversalMaxM) and
// opposing start-to-end bearings (>= endpointReversalMinBearingDeg). Circular
// loops (repeated stops or start/end within endpointReversalMaxM) are skipped.
func isEndpointReversal(aStops, bStops []string, coords map[string]LatLon) bool {
	if len(aStops) < 2 || len(bStops) < 2 {
		return false
	}
	if hasRepeatedStop(aStops) || hasRepeatedStop(bStops) {
		return false
	}
	aStart, ok1 := coords[aStops[0]]
	aEnd, ok2 := coords[aStops[len(aStops)-1]]
	bStart, ok3 := coords[bStops[0]]
	bEnd, ok4 := coords[bStops[len(bStops)-1]]
	if !ok1 || !ok2 || !ok3 || !ok4 ||
		!validStopCoord(aStart) || !validStopCoord(aEnd) ||
		!validStopCoord(bStart) || !validStopCoord(bEnd) {
		return false
	}
	// Guard circular loops: start and end must be separated by > 250 m.
	if distM(aStart.Lat, aStart.Lon, aEnd.Lat, aEnd.Lon) <= endpointReversalMaxM ||
		distM(bStart.Lat, bStart.Lon, bEnd.Lat, bEnd.Lon) <= endpointReversalMaxM {
		return false
	}
	if distM(bStart.Lat, bStart.Lon, aEnd.Lat, aEnd.Lon) > endpointReversalMaxM ||
		distM(bEnd.Lat, bEnd.Lon, aStart.Lat, aStart.Lon) > endpointReversalMaxM {
		return false
	}
	aBrg := bearing(aStart.Lat, aStart.Lon, aEnd.Lat, aEnd.Lon)
	bBrg := bearing(bStart.Lat, bStart.Lon, bEnd.Lat, bEnd.Lon)
	return bearingDiffDeg(aBrg, bBrg) >= endpointReversalMinBearingDeg
}

// sameOrder compares b's station order with a's: at the first two stations
// of b that a visits exactly once (at different places), same is whether b
// meets them in a's order. ok is false when they share no such pair.
func sameOrder(a, b []string) (same, ok bool) {
	pos, twice := stationPositions(a)
	return orderAgainst(pos, twice, b)
}

// stationPositions maps each station of a to its first position, and marks
// the stations a visits more than once.
func stationPositions(a []string) (map[string]int, map[string]bool) {
	pos := map[string]int{}
	twice := map[string]bool{}
	for i, st := range a {
		if _, seen := pos[st]; seen {
			twice[st] = true
			continue
		}
		pos[st] = i
	}
	return pos, twice
}

// orderAgainst is sameOrder with a's positions already built.
func orderAgainst(pos map[string]int, twice map[string]bool, b []string) (same, ok bool) {
	first := -1
	for _, st := range b {
		p, in := pos[st]
		if !in || twice[st] {
			continue
		}
		if first < 0 {
			first = p
			continue
		}
		if p == first {
			continue
		}
		return p > first, true
	}
	return false, false
}

// gtfsLineKeySQL is the line a trip belongs to, as riders and the catalog
// see it: the route short name, else the route id. Renfe splits a line into
// one route per direction (51T0001R1 and 51T0002R1 are both R1), so
// grouping by route id would compare trips that all run the same way.
const gtfsLineKeySQL = "COALESCE(NULLIF(r.short_name, ''), r.route_id)"

// tripStopSequences returns each trip of a line with its stations in
// stop_sequence order, plus valid coordinates keyed by station ID. A station
// is the stop's parent station when it has one: FGC gives each direction its
// own platform (GR1, GR2 under GR), so trips running opposite ways share no
// stop id, only the station.
func tripStopSequences(ctx context.Context, tx *sql.Tx, line string) (map[string][]string, map[string]LatLon, error) {
	rows, err := tx.QueryContext(ctx, `SELECT st.trip_id, COALESCE(NULLIF(s.parent_station, ''), st.stop_id),
	    COALESCE(ps.lat, s.lat), COALESCE(ps.lon, s.lon)
	  FROM stop_times st
	  JOIN trips t ON t.trip_id = st.trip_id
	  JOIN routes r ON r.route_id = t.route_id
	  LEFT JOIN stops s ON s.stop_id = st.stop_id
	  LEFT JOIN stops ps ON ps.stop_id = NULLIF(s.parent_station, '')
	  WHERE `+gtfsLineKeySQL+` = ? ORDER BY st.trip_id, st.stop_sequence`, line)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	coords := map[string]LatLon{}
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		var trip, stop string
		var lat, lon sql.NullFloat64
		if err := rows.Scan(&trip, &stop, &lat, &lon); err != nil {
			return nil, nil, err
		}
		out[trip] = append(out[trip], stop)
		if _, seen := coords[stop]; !seen && lat.Valid && lon.Valid {
			c := LatLon{Lat: lat.Float64, Lon: lon.Float64}
			if validStopCoord(c) {
				coords[stop] = c
			}
		}
	}
	return out, coords, rows.Err()
}

func queryStrings(ctx context.Context, db *sql.DB, q string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var s sql.NullString
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s.String)
	}
	return out, rows.Err()
}

// gtfsImportCurrent reports whether the timetable at path was written by
// the current import format and matches expectedBBox & expectedRouteFilter.
func gtfsImportCurrent(path, expectedBBox, expectedRouteFilter string) bool {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return false
	}
	defer db.Close()
	var v sql.NullString
	if db.QueryRow(`SELECT value FROM gtfs_meta WHERE key = 'import_format'`).Scan(&v) != nil {
		return false
	}
	if v.String != gtfsImportFormat {
		return false
	}
	if expectedBBox != "" {
		var bb sql.NullString
		if db.QueryRow(`SELECT value FROM gtfs_meta WHERE key = 'bbox'`).Scan(&bb) != nil || bb.String != expectedBBox {
			return false
		}
	}
	if expectedRouteFilter != "" {
		var rf sql.NullString
		if db.QueryRow(`SELECT value FROM gtfs_meta WHERE key = 'route_filter'`).Scan(&rf) != nil || rf.String != expectedRouteFilter {
			return false
		}
	}
	return true
}
