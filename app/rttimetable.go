package main

// Scheduled times from an imported GTFS timetable (arribo gtfs-import),
// used to turn predicted GTFS-RT times into delays for feeds that send no
// delay field (FGC). The file is opened read-only; it is not the history
// database and the server world never uses it.

import (
	"context"
	"database/sql"
	"errors"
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
	holidays          []*holidayDay       // the last days holidayOn was asked for
	runsOn            map[string]bool     // days feedRuns was asked for
	numMu             sync.Mutex          // guards byNumber, built on first use (gtfsrtld.go)
	byNumber          map[string][]string // train number -> trip ids
}

// openRtTimetable opens the imported timetable at path read-only, or
// returns nil when the file is missing.
func openRtTimetable(p string) (*rtTimetable, error) {
	if _, err := os.Stat(p); err != nil {
		return nil, nil
	}
	db, err := sql.Open("sqlite", "file:"+p+"?mode=ro&immutable=1&_pragma=cache_size(-1024)")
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

// hasTrip reports whether the timetable has trip_id (cached, bounded).
func (t *rtTimetable) hasTrip(ctx context.Context, tripID string) bool {
	_, ok := t.lookupInt64(ctx, "\x01"+tripID, `SELECT 1 FROM trips WHERE trip_id = ? LIMIT 1`, tripID)
	return ok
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
	return tidyName(t.lookupString(ctx, "H\x00"+tripID, `SELECT COALESCE(headsign, '') FROM trips WHERE trip_id = ? LIMIT 1`, tripID))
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

// rtRoute is one line of an imported timetable, for the line catalog.
type rtRoute struct {
	Code, DisplayCode, Name, Color, TextColor, SubAgency string
	SourceCode                                           string // DisplayCode before labelLine changed it
	RouteType                                            int
	RouteIDs                                             []string // underlying GTFS route_id(s) for cross-feed matching
}

// displayCode returns the rider-facing badge code (DisplayCode if set, else Code).
func (r rtRoute) displayCode() string {
	if r.DisplayCode != "" {
		return r.DisplayCode
	}
	return r.Code
}

// defaultRouteColor supplies a contrast-safe brand or network color when a
// GTFS feed ships an empty route_color (all 696 gencat_bus interurban routes
// and EMT Tarragona 71/72/73). Official GTFS colors always win when present.
func defaultRouteColor(agencyID, subAgency, code, name string) string {
	switch agencyID {
	case "emt_tarragona":
		if col, ok := emtTarragonaLineColors[strings.TrimSpace(code)]; ok {
			return col
		}
	case "gencat_bus":
		c := strings.TrimSpace(code)
		cl := strings.ToLower(c)
		nl := strings.ToLower(name)
		// 1. exprés.cat sub-brand (verified official brand green #7CBA07).
		if len(cl) >= 2 && cl[0] == 'e' && cl[1] >= '0' && cl[1] <= '9' {
			return "#7CBA07"
		}
		// 2. Night services (N* or "(SN)").
		if (len(cl) >= 2 && cl[0] == 'n' && cl[1] >= '0' && cl[1] <= '9') || strings.Contains(nl, "(sn)") || strings.Contains(nl, "nocturn") {
			return "#003B7A"
		}
		// 3. Real sub-operator brand colors from GTFS agencies.name.
		ag := strings.ToLower(subAgency)
		switch {
		case strings.Contains(ag, "sagalés") || strings.Contains(ag, "sagales") ||
			strings.Contains(ag, "osona bus") || strings.Contains(ag, "bages bus") ||
			strings.Contains(ag, "cingles bus") || strings.Contains(ag, "barcelona bus"):
			return "#002F6C" // Sagalés group navy
		case strings.Contains(ag, "alsina graells") || strings.Contains(ag, "alsa"):
			return "#0065B3" // ALSA blue
		case strings.Contains(ag, "sarfa") || strings.Contains(ag, "marfina") ||
			strings.Contains(ag, "casas") || strings.Contains(ag, "vallesana") ||
			strings.Contains(ag, "moventis") || strings.Contains(ag, "pujol"):
			return "#FF6B00" // Moventis orange
		case strings.Contains(ag, "plana"):
			return "#E85D04" // Empresa Plana orange-red
		case strings.Contains(ag, "teisa") || strings.Contains(ag, "transports elèctrics interurbans"):
			return "#C8102E" // TEISA red
		case isMonbusSubAgency(subAgency):
			return "#D50055" // Monbus magenta
		case strings.Contains(ag, "hife") || strings.Contains(ag, "fuente en segures"):
			return "#D94E1F" // HIFE terracotta
		case strings.Contains(ag, "soler i sauret"):
			return "#1E5AA8" // Soler i Sauret blue
		case strings.Contains(ag, "olesa") || strings.Contains(ag, "direxis"):
			return "#00875A" // TGO / Direxis green
		case strings.Contains(ag, "penedès") || strings.Contains(ag, "penedes"):
			return "#7C3AED" // Autocars del Penedès violet
		case strings.Contains(ag, "cots alsina"):
			return "#B45309" // Cots Alsina amber
		case strings.Contains(ag, "masats"):
			return "#0E7490" // Masats cyan-teal
		case strings.Contains(ag, "hilarienca") || strings.Contains(ag, "llacunense"):
			return "#9D174D" // Hispano Hilarienca / Llacunense burgundy
		case strings.Contains(ag, "cintoi"):
			return "#4F46E5" // Cintoi Bus indigo
		default:
			return "#475569" // Generalitat interurban neutral slate
		}
	case atmUrbanAgencyID:
		return defaultAtmUrbanRouteColor(subAgency, code)
	}
	return ""
}

// catalogRoutes is the timetable's lines grouped by short name (Renfe's
// feed has several routes per line code), in a stable order: the first
// route's long name and colours win. Colours are returned as "#rrggbb";
// a missing text colour stays empty (the client applies the GTFS default).
func (t *rtTimetable) catalogRoutes(ctx context.Context) ([]rtRoute, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT r.route_id, COALESCE(NULLIF(r.short_name, ''), r.route_id), COALESCE(r.long_name, ''),
	    COALESCE(r.color, ''), COALESCE(r.text_color, ''), COALESCE(r.route_type, 3),
	    COALESCE(r.agency_id, ''), COALESCE(a.name, '')
	  FROM routes r
	  LEFT JOIN agencies a ON a.agency_id = r.agency_id AND a.gtfs_agency_id = r.gtfs_agency_id
	  ORDER BY r.rowid`)
	if err != nil {
		// Fallback for minimal test schemas without an agencies table.
		rows, err = t.db.QueryContext(ctx, `SELECT route_id, COALESCE(NULLIF(short_name, ''), route_id), COALESCE(long_name, ''),
		    COALESCE(color, ''), COALESCE(text_color, ''), COALESCE(route_type, 3),
		    COALESCE(agency_id, ''), ''
		  FROM routes ORDER BY rowid`)
		if err != nil {
			return nil, err
		}
	}
	defer rows.Close()
	byCode := map[string]int{}
	var out []rtRoute
	hex := func(s string) string {
		if len(s) == 6 {
			for _, c := range s {
				if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
					return ""
				}
			}
			return "#" + s
		}
		return ""
	}
	for rows.Next() {
		var rid, agencyID, subAgency string
		var r rtRoute
		if err := rows.Scan(&rid, &r.Code, &r.Name, &r.Color, &r.TextColor, &r.RouteType, &agencyID, &subAgency); err != nil {
			return nil, err
		}
		if r.Code == "" {
			continue
		}
		if agencyID == gencatBusAgencyID {
			if _, exists := byCode[r.Code]; exists && rid != "" {
				r.Code = rid
			}
			r.DisplayCode, r.Name = parseGencatBusRouteCode(r.Code, r.Name)
		} else if idx, exists := byCode[r.Code]; exists {
			if rid != "" {
				out[idx].RouteIDs = append(out[idx].RouteIDs, rid)
			}
			continue
		}
		byCode[r.Code] = len(out)
		r.SubAgency = strings.TrimSpace(subAgency)
		r.Name = strings.Join(strings.Fields(r.Name), " ") // Renfe pads its names with runs of spaces
		r.Color, r.TextColor = hex(r.Color), hex(r.TextColor)
		if r.Color == "" {
			r.Color = defaultRouteColor(agencyID, r.SubAgency, r.displayCode(), r.Name)
		}
		if rid != "" {
			r.RouteIDs = []string{rid}
		}
		out = append(out, r)
	}
	return t.rideable(ctx, out), rows.Err()
}

// rtLineStop is one station of a line profile, in travel order.
type rtLineStop struct {
	ID, Name string
	Lat, Lon float64
	// SubeBaja holds Moventis boarding/alighting restrictions:
	// 0 = unspecified, 1 = board+alight, 2 = board-only, 3 = alight-only.
	SubeBaja int
	Zone     string
	StopCode string
}

// rtLineDirection is one direction of a rail line as the timetable
// describes it: the stations of its longest trip in that direction and
// the trip's GTFS shape (else the way between the stations).
type rtLineDirection struct {
	DirectionID int
	Headsign    string
	Stops       []*rtLineStop // shared between the lines that pass there: never changed in place
	Geometry    [][2]float64  // [lat, lon]; read it with path()
	packed      packedPath    // the same once published, when Geometry is nil
	// No published path; ByRoad: it follows the likely road all the same (roadshapes.go).
	GeometryFromStops, GeometryByRoad bool
	Trips                             int    // trips of the line in this direction in the timetable
	FirstService                      string // "HH:MM" first service when published by operator
	LastService                       string // "HH:MM" last service when published by operator
	Principal                         bool   // main branch vs variant when published
	Sentido                           string // "I" / "V" when published
}

// rtLineProfile is one line (grouped by short name, as in the catalog).
type rtLineProfile struct {
	Code              string
	Directions        []rtLineDirection // ordered by direction id
	IsOnDemandService bool              // e.g. Sagalés Clic.cat or Moventis Sarbus TAD on-demand line
}

// rtMaxShapePoints bounds a direction's geometry; longer shapes keep every
// n-th point plus the last, which is far finer than a phone map shows.
const rtMaxShapePoints = 600

// rtBatchChunkSize bounds SQLite IN (...) lists well below SQLITE_MAX_VARIABLE_NUMBER.
const rtBatchChunkSize = 500

// lineProfiles builds every line's profile from the timetable. Run on the
// poller goroutine when a timetable opens; the result is immutable.
//
// A line's stations per direction are those of its trip with the most
// stops (the first such trip in file order on a tie). Branches and short
// workings are therefore not listed separately: this is a map of the
// line, not its timetable.
func (t *rtTimetable) lineProfiles(ctx context.Context) ([]rtLineProfile, error) {
	type pick struct {
		tripID, headsign, shapeID string
		n, trips                  int
	}
	type key struct {
		code string
		dir  int
	}

	scan := func(withStopCount bool) (map[key]*pick, []string, error) {
		rows, err := t.queryLineProfileTrips(ctx, withStopCount)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		best := map[key]*pick{}
		var order []string
		seenCode := map[string]bool{}
		gencatCodeOwner := map[string]string{} // short_name -> first route_id for gencat_bus
		for rows.Next() {
			var k key
			var rid, agencyID string
			var p pick
			if err := rows.Scan(&k.code, &rid, &agencyID, &k.dir, &p.tripID, &p.headsign, &p.shapeID, &p.n); err != nil {
				return nil, nil, err
			}
			if k.code == "" || p.n < 2 {
				continue
			}
			if agencyID == gencatBusAgencyID && rid != "" {
				if owner, exists := gencatCodeOwner[k.code]; exists && owner != rid {
					k.code = rid
				} else if !exists {
					gencatCodeOwner[k.code] = rid
				}
			}
			if !seenCode[k.code] {
				seenCode[k.code] = true
				order = append(order, k.code)
			}
			cur := best[k]
			if cur == nil {
				p.trips = 1
				best[k] = &p
				continue
			}
			cur.trips++
			if p.n > cur.n {
				p.trips = cur.trips
				best[k] = &p
			}
		}
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
		return best, order, nil
	}

	useStopCount := t.hasStopCount(ctx)
	best, order, err := scan(useStopCount)
	if err != nil {
		return nil, err
	}
	if useStopCount && len(best) == 0 {
		// Fall back to stop_times aggregation when trips.stop_count is unpopulated/zeroed.
		best, order, err = scan(false)
		if err != nil {
			return nil, err
		}
	}

	tripIDs := make([]string, 0, len(best))
	seenTrip := make(map[string]struct{}, len(best))
	var shapeIDs []string
	seenShape := map[string]struct{}{}
	for _, code := range order {
		for dir := 0; dir <= 1; dir++ {
			p := best[key{code, dir}]
			if p == nil {
				continue
			}
			if _, ok := seenTrip[p.tripID]; !ok {
				seenTrip[p.tripID] = struct{}{}
				tripIDs = append(tripIDs, p.tripID)
			}
			if p.shapeID != "" {
				if _, ok := seenShape[p.shapeID]; !ok {
					seenShape[p.shapeID] = struct{}{}
					shapeIDs = append(shapeIDs, p.shapeID)
				}
			}
		}
	}

	stopsByTrip, err := t.tripStopsBatch(ctx, tripIDs)
	if err != nil {
		return nil, err
	}
	shapesByID, err := t.shapePointsBatch(ctx, shapeIDs)
	if err != nil {
		return nil, err
	}

	out := make([]rtLineProfile, 0, len(order))
	for _, code := range order {
		prof := rtLineProfile{Code: code}
		for dir := 0; dir <= 1; dir++ {
			p := best[key{code, dir}]
			if p == nil {
				continue
			}
			d := rtLineDirection{
				DirectionID: dir,
				Headsign:    strings.Join(strings.Fields(p.headsign), " "),
				Trips:       p.trips,
				Stops:       stopsByTrip[p.tripID],
			}
			if p.shapeID != "" {
				d.Geometry = shapesByID[p.shapeID]
				if len(d.Geometry) > 40 {
					d.Geometry = simplifyPath(d.Geometry, 0.0001)
				}
			}
			if len(d.Geometry) < 2 {
				d.Geometry, d.GeometryFromStops = nil, true
				if len(d.Stops) > 0 {
					d.Geometry = make([][2]float64, 0, len(d.Stops))
				}
				for _, s := range d.Stops {
					d.Geometry = append(d.Geometry, [2]float64{s.Lat, s.Lon})
				}
			}
			if d.Headsign == "" && len(d.Stops) > 0 {
				d.Headsign = d.Stops[len(d.Stops)-1].Name
			}
			prof.Directions = append(prof.Directions, d)
		}
		if len(prof.Directions) > 0 {
			out = append(out, prof)
		}
	}
	return t.fitPaths(ctx, out), nil
}

func (t *rtTimetable) queryLineProfileTrips(ctx context.Context, useStopCount bool) (*sql.Rows, error) {
	if useStopCount {
		rows, err := t.db.QueryContext(ctx, `SELECT COALESCE(NULLIF(r.short_name, ''), r.route_id), r.route_id, COALESCE(r.agency_id, ''),
		    COALESCE(tr.direction_id, 0), tr.trip_id, COALESCE(tr.headsign, ''), COALESCE(tr.shape_id, ''), COALESCE(tr.stop_count, 0)
		  FROM trips tr
		  JOIN routes r ON r.route_id = tr.route_id
		  ORDER BY tr.rowid`)
		if err == nil {
			return rows, nil
		}
		// Fallback for minimal test schemas without routes.agency_id.
		return t.db.QueryContext(ctx, `SELECT COALESCE(NULLIF(r.short_name, ''), r.route_id), r.route_id, '',
		    COALESCE(tr.direction_id, 0), tr.trip_id, COALESCE(tr.headsign, ''), COALESCE(tr.shape_id, ''), COALESCE(tr.stop_count, 0)
		  FROM trips tr
		  JOIN routes r ON r.route_id = tr.route_id
		  ORDER BY tr.rowid`)
	}
	rows, err := t.db.QueryContext(ctx, `SELECT COALESCE(NULLIF(r.short_name, ''), r.route_id), r.route_id, COALESCE(r.agency_id, ''),
	    COALESCE(tr.direction_id, 0), tr.trip_id, COALESCE(tr.headsign, ''), COALESCE(tr.shape_id, ''), sc.n
	  FROM trips tr
	  JOIN routes r ON r.route_id = tr.route_id
	  JOIN (SELECT trip_id, COUNT(*) AS n FROM stop_times GROUP BY trip_id) sc ON sc.trip_id = tr.trip_id
	  ORDER BY tr.rowid`)
	if err == nil {
		return rows, nil
	}
	// Fallback for minimal test schemas without routes.agency_id.
	return t.db.QueryContext(ctx, `SELECT COALESCE(NULLIF(r.short_name, ''), r.route_id), r.route_id, '',
	    COALESCE(tr.direction_id, 0), tr.trip_id, COALESCE(tr.headsign, ''), COALESCE(tr.shape_id, ''), sc.n
	  FROM trips tr
	  JOIN routes r ON r.route_id = tr.route_id
	  JOIN (SELECT trip_id, COUNT(*) AS n FROM stop_times GROUP BY trip_id) sc ON sc.trip_id = tr.trip_id
	  ORDER BY tr.rowid`)
}

// tripStops is a trip's stations in stop_sequence order.
func (t *rtTimetable) tripStops(ctx context.Context, tripID string) ([]*rtLineStop, error) {
	stopCodeExpr := "''"
	if t.hasStopCodes(ctx) {
		stopCodeExpr = "COALESCE(s.stop_code, '')"
	}
	rows, err := t.db.QueryContext(ctx, `SELECT st.stop_id, COALESCE(s.name, st.stop_id), s.lat, s.lon, `+stopCodeExpr+`
	  FROM stop_times st LEFT JOIN stops s ON s.stop_id = st.stop_id
	  WHERE st.trip_id = ? ORDER BY st.stop_sequence`, tripID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*rtLineStop
	for rows.Next() {
		s := new(rtLineStop)
		var lat, lon sql.NullFloat64
		if err := rows.Scan(&s.ID, &s.Name, &lat, &lon, &s.StopCode); err != nil {
			return nil, err
		}
		if !lat.Valid || !lon.Valid { // a station without coordinates cannot be drawn
			continue
		}
		s.Name = strings.Join(strings.Fields(s.Name), " ")
		s.StopCode = strings.TrimSpace(s.StopCode)
		s.Lat, s.Lon = lat.Float64, lon.Float64
		out = append(out, s)
	}
	return out, rows.Err()
}

// queryBatchIDs runs a chunked IN (...) query over ids in rtBatchChunkSize
// slices, invoking scan once per returned row and closing rows after each chunk.
func (t *rtTimetable) queryBatchIDs(ctx context.Context, ids []string, buildQuery func(placeholders string) string, scan func(rows *sql.Rows) error) error {
	for start := 0; start < len(ids); start += rtBatchChunkSize {
		end := min(start+rtBatchChunkSize, len(ids))
		chunk := ids[start:end]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		if err := func() error {
			rows, err := t.db.QueryContext(ctx, buildQuery(sqlPlaceholders(len(chunk))), args...)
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
		}(); err != nil {
			return err
		}
	}
	return nil
}

// tripStopsBatch loads stations in stop_sequence order for all tripIDs in 500-ID chunks.
func (t *rtTimetable) tripStopsBatch(ctx context.Context, tripIDs []string) (map[string][]*rtLineStop, error) {
	got := stopsOnce{byTrip: make(map[string][]*rtLineStop, len(tripIDs)), known: map[string]*rtLineStop{}}
	if len(tripIDs) == 0 {
		return got.byTrip, nil
	}
	stopCodeExpr := "''"
	if t.hasStopCodes(ctx) {
		stopCodeExpr = "COALESCE(s.stop_code, '')"
	}
	err := t.queryBatchIDs(ctx, tripIDs, func(ph string) string {
		return `SELECT st.trip_id, st.stop_id, COALESCE(s.name, st.stop_id), s.lat, s.lon, ` + stopCodeExpr + `
		  FROM stop_times st LEFT JOIN stops s ON s.stop_id = st.stop_id
		  WHERE st.trip_id IN (` + ph + `) ORDER BY st.trip_id, st.stop_sequence`
	}, got.add)
	if err != nil {
		return nil, err
	}
	return got.trips(), nil
}

// shapePoints is a shape's points in order, thinned to rtMaxShapePoints.
func (t *rtTimetable) shapePoints(ctx context.Context, shapeID string) ([][2]float64, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT lat, lon FROM shapes WHERE shape_id = ? ORDER BY seq`, shapeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pts [][2]float64
	for rows.Next() {
		var p [2]float64
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			return nil, err
		}
		pts = append(pts, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return thinShapePoints(pts), nil
}

// shapePointsBatch loads points in seq order for all shapeIDs in 500-ID chunks,
// thinning each shape to rtMaxShapePoints.
func (t *rtTimetable) shapePointsBatch(ctx context.Context, shapeIDs []string) (map[string][][2]float64, error) {
	out := make(map[string][][2]float64, len(shapeIDs))
	if len(shapeIDs) == 0 {
		return out, nil
	}
	err := t.queryBatchIDs(ctx, shapeIDs, func(ph string) string {
		return `SELECT shape_id, lat, lon FROM shapes
		  WHERE shape_id IN (` + ph + `) ORDER BY shape_id, seq`
	}, func(rows *sql.Rows) error {
		var shapeID string
		var p [2]float64
		if err := rows.Scan(&shapeID, &p[0], &p[1]); err != nil {
			return err
		}
		out[shapeID] = append(out[shapeID], p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for id, pts := range out {
		out[id] = thinShapePoints(roadShapes().fillJumps(pts))
	}
	return out, nil
}

func thinShapePoints(pts [][2]float64) [][2]float64 {
	if len(pts) <= rtMaxShapePoints {
		return pts
	}
	step := (len(pts) + rtMaxShapePoints - 1) / rtMaxShapePoints
	thin := make([][2]float64, 0, rtMaxShapePoints+1)
	for i := 0; i < len(pts); i += step {
		thin = append(thin, pts[i])
	}
	if last := pts[len(pts)-1]; thin[len(thin)-1] != last {
		thin = append(thin, last)
	}
	return thin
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
