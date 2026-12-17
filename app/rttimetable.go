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
	db                           *sql.DB
	mu                           sync.Mutex
	cache                        map[string]int64    // trip_id + "\x00" + stop_id -> scheduled seconds (-1 = none)
	names                        map[string]string   // line and stop name lookups
	platformChecked, platformCol bool                // stops.platform_code looked up / present
	stopCodeChecked, stopCodeCol bool                // stops.stop_code looked up / present
	tripsSchemaChecked           bool                // PRAGMA table_info(trips) looked up once
	maxStopSeqCol, stopCountCol  bool                // trips.max_stop_sequence / trips.stop_count present
	hours                        map[string][]int    // scheduledHoursOn per service day (YYYYMMDD)
	horizonChecked               bool                // feedHorizon queried once per immutable DB handle
	horizon                      gtfsFeedHorizon     // cached GTFS calendar horizon metadata
	calDatesChecked              bool                // activeCalendarDates queried once per immutable DB handle
	calDates                     []gtfsCalDate       // sorted ascending distinct active calendar_dates (exception_type = 1)
	routeNamesChecked            bool                // routeShortNames queried once per immutable DB handle
	routeNames                   map[string]struct{} // cached uppercased route short_name/route_id set
	numMu                        sync.Mutex          // guards byNumber, built on first use (gtfsrtld.go)
	byNumber                     map[string][]string // train number -> trip ids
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
	key := tripID + "\x00" + stopID
	t.mu.Lock()
	if v, hit := t.cache[key]; hit {
		t.mu.Unlock()
		return v, v >= 0
	}
	t.mu.Unlock()
	var sec sql.NullInt64
	err := t.db.QueryRowContext(ctx, `SELECT COALESCE(arrival_sec, departure_sec) FROM stop_times
	  WHERE trip_id = ? AND stop_id = ? ORDER BY stop_sequence LIMIT 1`, tripID, stopID).Scan(&sec)
	v := int64(-1)
	if err == nil && sec.Valid {
		v = sec.Int64
	}
	t.mu.Lock()
	if len(t.cache) > 10000 { // bounded: a day's trips are far fewer
		t.cache = map[string]int64{}
	}
	t.cache[key] = v
	t.mu.Unlock()
	return v, v >= 0
}

// originSec is the trip's scheduled departure (else arrival) from its first
// stop, in seconds after the service day's reference time (cached, bounded).
func (t *rtTimetable) originSec(ctx context.Context, tripID string) (int64, bool) {
	key := "\x02" + tripID
	t.mu.Lock()
	if v, hit := t.cache[key]; hit {
		t.mu.Unlock()
		return v, v >= 0
	}
	t.mu.Unlock()
	var sec sql.NullInt64
	err := t.db.QueryRowContext(ctx, `SELECT COALESCE(departure_sec, arrival_sec) FROM stop_times
	  WHERE trip_id = ? ORDER BY stop_sequence LIMIT 1`, tripID).Scan(&sec)
	v := int64(-1)
	if err == nil && sec.Valid {
		v = sec.Int64
	}
	t.mu.Lock()
	if len(t.cache) > 10000 {
		t.cache = map[string]int64{}
	}
	t.cache[key] = v
	t.mu.Unlock()
	return v, v >= 0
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
	key := "\x01" + tripID
	t.mu.Lock()
	if v, hit := t.cache[key]; hit {
		t.mu.Unlock()
		return v >= 0
	}
	t.mu.Unlock()
	var one int
	v := int64(-1)
	if t.db.QueryRowContext(ctx, `SELECT 1 FROM trips WHERE trip_id = ? LIMIT 1`, tripID).Scan(&one) == nil {
		v = 1
	}
	t.mu.Lock()
	if len(t.cache) > 10000 {
		t.cache = map[string]int64{}
	}
	t.cache[key] = v
	t.mu.Unlock()
	return v >= 0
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

// rtRoute is one line of an imported timetable, for the line catalog.
type rtRoute struct {
	Code, DisplayCode, Name, Color, TextColor, SubAgency string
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
		switch strings.TrimSpace(code) {
		case "71":
			return "#00A6A6"
		case "72":
			return "#D6006E"
		case "73":
			return "#F39200"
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
		case strings.Contains(ag, "hispano igualadina") || strings.Contains(ag, "monbus") || strings.Contains(ag, "castromil"):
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
	return out, rows.Err()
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
// the trip's GTFS shape (else the straight segments between the
// stations, which GeometryFromStops says).
type rtLineDirection struct {
	DirectionID       int
	Headsign          string
	Stops             []rtLineStop
	Geometry          [][2]float64 // [lat, lon]
	GeometryFromStops bool
	Trips             int    // trips of the line in this direction in the timetable
	FirstService      string // "HH:MM" first service when published by operator
	LastService       string // "HH:MM" last service when published by operator
	Principal         bool   // main branch vs variant when published
	Sentido           string // "I" / "V" when published
}

// rtLineProfile is one line (grouped by short name, as in the catalog).
type rtLineProfile struct {
	Code              string
	Directions        []rtLineDirection // ordered by direction id
	IsOnDemandService bool              // e.g. Sagalés Clic.cat on-demand line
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
	return out, nil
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
func (t *rtTimetable) tripStops(ctx context.Context, tripID string) ([]rtLineStop, error) {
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
	var out []rtLineStop
	for rows.Next() {
		var s rtLineStop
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

// tripStopsBatch loads stations in stop_sequence order for all tripIDs in 500-ID chunks.
func (t *rtTimetable) tripStopsBatch(ctx context.Context, tripIDs []string) (map[string][]rtLineStop, error) {
	out := make(map[string][]rtLineStop, len(tripIDs))
	if len(tripIDs) == 0 {
		return out, nil
	}
	stopCodeExpr := "''"
	if t.hasStopCodes(ctx) {
		stopCodeExpr = "COALESCE(s.stop_code, '')"
	}
	for start := 0; start < len(tripIDs); start += rtBatchChunkSize {
		end := start + rtBatchChunkSize
		if end > len(tripIDs) {
			end = len(tripIDs)
		}
		chunk := tripIDs[start:end]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := t.db.QueryContext(ctx, `SELECT st.trip_id, st.stop_id, COALESCE(s.name, st.stop_id), s.lat, s.lon, `+stopCodeExpr+`
		  FROM stop_times st LEFT JOIN stops s ON s.stop_id = st.stop_id
		  WHERE st.trip_id IN (`+sqlPlaceholders(len(chunk))+`) ORDER BY st.trip_id, st.stop_sequence`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var tripID string
			var s rtLineStop
			var lat, lon sql.NullFloat64
			if err := rows.Scan(&tripID, &s.ID, &s.Name, &lat, &lon, &s.StopCode); err != nil {
				rows.Close()
				return nil, err
			}
			if !lat.Valid || !lon.Valid { // a station without coordinates cannot be drawn
				continue
			}
			s.Name = strings.Join(strings.Fields(s.Name), " ")
			s.StopCode = strings.TrimSpace(s.StopCode)
			s.Lat, s.Lon = lat.Float64, lon.Float64
			out[tripID] = append(out[tripID], s)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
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
	for start := 0; start < len(shapeIDs); start += rtBatchChunkSize {
		end := start + rtBatchChunkSize
		if end > len(shapeIDs) {
			end = len(shapeIDs)
		}
		chunk := shapeIDs[start:end]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := t.db.QueryContext(ctx, `SELECT shape_id, lat, lon FROM shapes
		  WHERE shape_id IN (`+sqlPlaceholders(len(chunk))+`) ORDER BY shape_id, seq`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var shapeID string
			var p [2]float64
			if err := rows.Scan(&shapeID, &p[0], &p[1]); err != nil {
				rows.Close()
				return nil, err
			}
			out[shapeID] = append(out[shapeID], p)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	for id, pts := range out {
		out[id] = thinShapePoints(pts)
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

// hasPlatformCodes reports whether this timetable has stops.platform_code
// (imported since format 3; an older file lacks it until its next import).
func (t *rtTimetable) hasPlatformCodes(ctx context.Context) bool {
	t.mu.Lock()
	if t.platformChecked {
		v := t.platformCol
		t.mu.Unlock()
		return v
	}
	t.mu.Unlock()
	has := false
	if rows, err := t.db.QueryContext(ctx, `PRAGMA table_info(stops)`); err == nil {
		for rows.Next() {
			var cid, notnull, pk int
			var name, typ string
			var dflt sql.NullString
			if rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk) == nil && name == "platform_code" {
				has = true
			}
		}
		rows.Close()
	}
	t.mu.Lock()
	t.platformChecked, t.platformCol = true, has
	t.mu.Unlock()
	return has
}

// hasStopCodes reports whether this timetable has stops.stop_code
// (imported since format 5; an older file lacks it until its next import).
func (t *rtTimetable) hasStopCodes(ctx context.Context) bool {
	t.mu.Lock()
	if t.stopCodeChecked {
		v := t.stopCodeCol
		t.mu.Unlock()
		return v
	}
	t.mu.Unlock()
	rows, err := t.db.QueryContext(ctx, `PRAGMA table_info(stops)`)
	if err != nil {
		return false
	}
	has := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk) == nil && name == "stop_code" {
			has = true
		}
	}
	rows.Close()
	t.mu.Lock()
	t.stopCodeChecked, t.stopCodeCol = true, has
	t.mu.Unlock()
	return has
}

// inspectTripsSchema inspects PRAGMA table_info(trips) once per timetable
// handle so checking trips.max_stop_sequence and trips.stop_count shares a
// single SQLite query.
func (t *rtTimetable) inspectTripsSchema(ctx context.Context) (hasMaxSeq, hasStopCount bool) {
	t.mu.Lock()
	if t.tripsSchemaChecked {
		hasMaxSeq, hasStopCount = t.maxStopSeqCol, t.stopCountCol
		t.mu.Unlock()
		return hasMaxSeq, hasStopCount
	}
	t.mu.Unlock()
	rows, err := t.db.QueryContext(ctx, `PRAGMA table_info(trips)`)
	if err != nil {
		return false, false
	}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk) != nil {
			continue
		}
		switch name {
		case "max_stop_sequence":
			hasMaxSeq = true
		case "stop_count":
			hasStopCount = true
		}
	}
	rows.Close()
	t.mu.Lock()
	t.tripsSchemaChecked = true
	t.maxStopSeqCol = hasMaxSeq
	t.stopCountCol = hasStopCount
	t.mu.Unlock()
	return hasMaxSeq, hasStopCount
}

// hasMaxStopSeq reports whether this timetable has trips.max_stop_sequence
// (imported since format 4; an older file lacks it until its next import).
func (t *rtTimetable) hasMaxStopSeq(ctx context.Context) bool {
	hasMaxSeq, _ := t.inspectTripsSchema(ctx)
	return hasMaxSeq
}

// hasStopCount reports whether this timetable has trips.stop_count
// (imported since format 6; an older file lacks it until its next import).
func (t *rtTimetable) hasStopCount(ctx context.Context) bool {
	_, hasStopCount := t.inspectTripsSchema(ctx)
	return hasStopCount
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
	ServiceEndDate   string // YYYYMMDD or ""
	EffectiveEndDate string // YYYYMMDD or ""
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
	if rows, err := t.db.QueryContext(ctx, `SELECT key, value FROM gtfs_meta WHERE key IN ('feed_version', 'imported_at', 'feed_start_date', 'feed_end_date')`); err == nil {
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				v = strings.TrimSpace(v)
				switch k {
				case "feed_version":
					h.FeedVersion = v
				case "imported_at":
					h.ImportedAt = v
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
	wantWD := day.Weekday()
	wantStr := day.Format("20060102")
	var future []string
	var past []string
	for _, cd := range calDates {
		if cd.date == wantStr {
			return nil
		}
		if cd.weekday != wantWD {
			continue
		}
		if skipHolidays && isHoliday(cd.noonMs) {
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
	ops = append(ops, gencatBusOperator)
	return ops
}

// gtfsExpiringSoonThreshold returns the expiring_soon warning threshold in days.
// For rolling feeds whose feed_end_date ends earlier than the underlying service
// calendar and whose window span is at most gtfsExpiringSoonDays (14 days), the
// threshold scales to max(1, spanDays/2) so healthy daily rolling exports stay
// "ok" while stalled imports still warn and expire.
func gtfsExpiringSoonThreshold(h gtfsFeedHorizon) int {
	if !isValidGtfsDate(h.FeedEndDate) || !isValidGtfsDate(h.ServiceEndDate) || h.FeedEndDate >= h.ServiceEndDate {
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
