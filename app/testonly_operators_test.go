package main

// What only the tests of the operators use.

import (
	"context"
	"database/sql"
	"log"
	"strings"
	"time"
)

func fetchGironaAppBus(ctx context.Context, lineNum, dirWord, stopID string, now time.Time) ([]gironaArrival, time.Time, bool) {
	gtfsDir := "0"
	if dirWord == "tornada" {
		gtfsDir = "1"
	}
	return fetchGironaAppBusWithDir(ctx, lineNum, dirWord, gtfsDir, stopID, now)
}

// gironaEstimateLineBusesFromSamples back-projects live appbus stop
// predictions ("N min" / "Imminent") onto the GTFS stop polyline for each
// direction and deduplicates nearby predictions within gironaDedupKm (keeping
// the closer/smaller-ETA observation).
func gironaEstimateLineBusesFromSamples(agencyID string, route rtRoute, prof *rtLineProfile, direction string, samples map[string][]gironaArrival, now time.Time) []any {
	records := gironaEstimateLineBusRecords(agencyID, route, prof, direction, samples, now)
	out := materializeEstimatedBusRecords(records, now, nil)
	if out == nil {
		return []any{}
	}
	return out
}

// inferRouteDirections maps trip id -> 0 or 1 for the trips whose direction
// can be told from exact station IDs alone.
func inferRouteDirections(seqs map[string][]string) map[string]int {
	return inferRouteDirectionsWithCoords(seqs, nil)
}

// refreshTimetableWithZip downloads and imports one operator's static GTFS.
func refreshTimetableWithZip(ctx context.Context, src rtSource, sharedZip string) error {
	_, err := refreshTimetableConditional(ctx, src, sharedZip, gtfsHTTPValidators{}, false)
	return err
}

// matchMovSched finds the nearest scheduled time to expected from a stop's
// moventis.es "real":"N" HH:MM list within [-maxEarly, +maxLate].
func matchMovSched(sched []string, expected time.Time, maxEarly, maxLate time.Duration) (time.Time, bool) {
	if len(sched) == 0 {
		return time.Time{}, false
	}
	return matchMovSchedByDay(func(time.Time) []string { return sched }, expected, maxEarly, maxLate)
}

// observeDir inspects a stop's live predictions for one line and records a delay
// observation when an approaching bus (eta <= movDelayMaxApproach) matches a
// scheduled departure from the Generalitat GTFS or moventis.es timetable.
func (t *movDelayTracker) observeDir(lineID int, lineCode string, stopID, dirID int, etas []float64, sched []string, at time.Time, g *gcData) {
	var schedForDay func(time.Time) []string
	if len(sched) > 0 {
		schedForDay = func(time.Time) []string { return sched }
	}
	t.observeDirByDay(lineID, lineCode, stopID, dirID, etas, schedForDay, at, g)
}

// countSnapshotVehicles counts vehicles in a pre-built snapshot slice directly
// without allocating an intermediate []any copy.
func countSnapshotVehicles(vehicles []*Obj, box *trainBox) feedVehicleCounts {
	var c feedVehicleCounts
	for _, o := range vehicles {
		if o == nil {
			if box == nil {
				c.Total++
			}
			continue
		}
		if box != nil && !box.has(o.Num("lat"), o.Num("lon")) {
			continue
		}
		c.Total++
		if truthy(o.Get("isRealTime")) && !truthy(o.Get("isEstimated")) {
			c.LiveGps++
		} else {
			c.Estimated++
		}
	}
	return c
}

// movLineBuses is one line's estimated buses for the line view, in the
// fields the view reads for a train (railLineTrains), in direction
// ("0", "1"... or "both").
func movLineBuses(code, direction string, now time.Time) []any {
	out := []any{}
	p := movLive.Load()
	if p == nil {
		return out
	}
	snap := p.snap.Load()
	lineID, ok := movLineIDForCode(snap, code)
	if !ok {
		return out
	}
	preds := movSnapshotPredsForLine(p, snap, lineID)
	vehicles := movVehiclesWithAMB(snap.Static, []int{lineID}, preds, now)
	return movFormatLineBuses(vehicles, code, direction)
}

func movLegAllowed(lineCode string, boardLat, boardLon, alightLat, alightLon float64) bool {
	p := movLive.Load()
	if p == nil {
		return true
	}
	return movLegAllowedInSnapshot(p.snap.Load(), lineCode, boardLat, boardLon, alightLat, alightLon)
}

func (c *movEnrichedProfileCache) reset() {
	c.mu.Lock()
	clear(c.entries)
	c.mu.Unlock()
}

func enrichMovProfileWithGencatGeometry(code string, prof *rtLineProfile) {
	enrichMovProfileWithGencatGeometryForAgency("", code, prof)
}

func syncMovVallesOnCatalogStore(agencyID string) {
	switch agencyID {
	case movSarbusAgencyID:
		// The timetable now owns its lines: shrink moventis_valles to the ones
		// it does not have, or drop it if none loaded.
		if st := movLleidaInterurbanStatic.Load(); st != nil {
			publishMovVallesAndLleidaStatic(st)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
			movVallesProfileCache.prune(movVallesAgencyID, nil, currentGencatBusCatalog())
		}
	case gencatBusAgencyID:
		if st := movLleidaInterurbanStatic.Load(); st != nil {
			publishMovVallesAndLleidaStatic(st)
		} else {
			movVallesProfileCache.prune("", nil, currentGencatBusCatalog())
		}
	}
}

// railCancelCounts is the cancellations of one operator whose scheduled
// start falls in [from, to] (ms), per line.
func (h *HistoryDB) railCancelCounts(agencyID string, from, to float64) (total float64, byLine map[string]float64) {
	byLine = map[string]float64{}
	if !h.ensureOpen() {
		return 0, byLine
	}
	rows, err := h.all(`SELECT line_code AS line, COUNT(*) AS n FROM rail_cancellations
	  WHERE agency_id = ? AND scheduled_start >= ? AND scheduled_start <= ? GROUP BY line_code`, agencyID, from, to)
	if err != nil {
		log.Printf("[RailCancel] counts %s: %v", agencyID, err)
		return 0, byLine
	}
	return sumRailCancelRows(rows)
}

func (r *railTimetables) close() {
	r.closeWithContext(context.Background())
}

func (t *rtTimetable) departures(ctx context.Context, code, stopID string, dir int, now time.Time) ([]railDeparture, error) {
	deps, _, err := t.departuresWithStatus(ctx, code, stopID, dir, now)
	return deps, err
}

func sendPrecompressedJSON(q *xreq, res *xres, raw, gz []byte, maxAgeSec int) {
	sendPrecompressedJSONWithETag(q, res, raw, gz, "", "", maxAgeSec)
}

func reusMergeLiveAndGTFS(mins int, direction string, gtfsDeps []railDeparture, now time.Time) []any {
	return reusMergeLiveAndGTFSAt(mins, now, direction, gtfsDeps, now)
}

func reusEstimateLineBusesFromSamples(route rtRoute, prof *rtLineProfile, direction string, samples map[string]int, now time.Time) []any {
	wrapped := make(map[string]reusStopSample, len(samples))
	for k, mins := range samples {
		wrapped[k] = reusStopSample{mins: mins, at: now}
	}
	records := reusEstimateLineBusRecords(route, prof, direction, wrapped, now)
	out := materializeEstimatedBusRecords(records, now, nil)
	if out == nil {
		return []any{}
	}
	return out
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

func profileStopCount(p *rtLineProfile) int {
	if p == nil {
		return 0
	}
	n := 0
	for _, d := range p.Directions {
		n += len(d.Stops)
	}
	return n
}
