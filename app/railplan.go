package main

// Train journeys for the planner (/api/plan): Rodalies and FGC, direct or
// with one change, including a change between operators at nearby stations
// (Renfe's and FGC's Plaça de Catalunya). The bus planner (planner.go) is
// Mataró's own graph; this works on the operators' imported GTFS
// timetables and returns itineraries in the same response format, which
// hPlan merges with the bus ones.
//
// Method: from each end, one query per operator timetable. Leaving the
// origin stations: every trip in the next railPlanLeaveWindow with all its
// later stops. Reaching the destination stations: every trip arriving
// within railPlanArriveWindow with all its earlier stops. A trip found
// from both ends is a direct journey; a first trip's arrival at a station
// from which a second trip leaves after the change time is a journey with
// one change. Live delays count only for trips the operator reports a
// train for (as in the station departures); everything else is timetable.

import (
	"context"
	"log"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"arribo/internal/sqlitec"
)

var (
	railPlatformQueryCount atomic.Int64
	railLegsSQLQueryCount  atomic.Int64
	railPlanNow            = func() int64 { return nowMs() / 1000 } // clock hook for deterministic tests
)

const (
	railPlanLeaveWindow     = 4 * 3600  // seconds after the departure instant
	railPlanArriveWindow    = 8 * 3600  // seconds after the departure instant
	railPlanQuickWindow     = 3 * 1800  // first look: all that arrives this soon
	railPlanExtLeaveWindow  = 12 * 3600 // fallback overnight/morning window when no trips found
	railPlanExtArriveWindow = 16 * 3600
	railPlanLiveWindow      = railDepWindowSec // max seconds ahead of now for live cancellations/delays
	railBridgeMaxStopsPerOp = 12
	railChangeSec           = 180              // minimum change between trains
	railChangeWalkMaxM      = 400              // a change may walk to another station this far
	railWalkDetour          = streetWalkDetour // straight-line distance to walking distance
	railDefaultMaxWalkM     = 2000.0           // default max walking distance when omitted or non-positive
	railPlanMaxResults      = 5                // itineraries returned
	railEndpointNearM       = 2500.0           // stations considered around a point
	railEndpointPerOp       = 3                // nearest stations per operator around a point
	railEndpointMaxPerOp    = 12               // and at most this many with those of other lines
	railEndpointNewLineM    = 500.0            // bus stops this much further than the nearest may add a line
	railEndpointMaxOps      = 6                // operators at one end
	railPlanQueryTimeout    = 8 * time.Second
	railPlanMaxConcurrency  = 6 // max concurrent agency SQLite queries per plan phase
)

// railEnd is a station at one end of the journey, with the walk to or from it.
type railEnd struct {
	Agency, StopID, Name string
	Lat, Lon             float64 // station coordinates
	PointLat, PointLon   float64 // user's origin/destination point (when WalkM > 0)
	PointName            string
	WalkM                float64 // walking metres from the origin point / to the destination point (0 for a named station)
}

// railLeg is one trip ridden between two stops (absolute unix seconds).
type railLeg struct {
	Agency, Trip, Line, Headsign string
	Dir                          int
	BoardStop, AlightStop        string
	BoardName, AlightName        string
	BoardKey, AlightKey          string // station identity: agency + parent station (or stop id)
	BoardLat, BoardLon           float64
	AlightLat, AlightLon         float64
	Board, Alight                int64 // scheduled
	Stops                        int   // stops ridden
	Delay                        int64 // live delay (seconds) when the train is running, else 0
	Live                         bool
	Twin                         bool // of a line its operator publishes too
	Unsure                       bool // and the operator joins the two places, at other times
}

func (l railLeg) boardAt() int64  { return l.Board + l.Delay }
func (l railLeg) alightAt() int64 { return l.Alight + l.Delay }
func (l railLeg) sameTrip(other railLeg) bool {
	return l.Agency == other.Agency && l.Trip == other.Trip
}

// railItin is a candidate journey.
type railItin struct {
	Legs            []railLeg
	From, To        railEnd
	ChangeWalkM     float64
	ChangeWalks     []float64
	Leave, Arrive   int64 // leaving the origin point, arriving at the destination point
	WalkM, WalkSecs float64
}

func walkSecsFor(m, speed float64) float64 {
	if m <= 0 {
		return 0
	}
	return math.Round(m * railWalkDetour / speed * 60)
}

func effectiveRailMaxWalk(maxWalk float64) float64 {
	if !isFinite(maxWalk) || maxWalk <= 0 {
		return railDefaultMaxWalkM
	}
	return maxWalk
}

func railWalkExceedsMax(straightM, maxWalk float64) bool {
	return math.Round(straightM*railWalkDetour) > maxWalk
}

// bridgeStopsForSecond collects boarding stations from second legs plus nearby
// cross-operator transfer stops within railChangeWalkMaxM, capped per agency.
func bridgeStopsForSecond(second []railLeg) map[string][]string {
	type cand struct {
		agency, stopID string
		score          int
	}
	byStop := map[string]*cand{}
	addCand := func(agency, stopID string, bonus int) {
		k := agency + "\x00" + stopID
		if c, ok := byStop[k]; ok {
			c.score += bonus
			return
		}
		byStop[k] = &cand{agency: agency, stopID: stopID, score: bonus}
	}
	type anchorPt struct {
		lat, lon float64
		count    int
	}
	seenCoord := map[[2]int]*anchorPt{}
	for _, s := range second {
		addCand(s.Agency, s.BoardStop, 2)
		cell := [2]int{int(math.Floor(s.BoardLat * 500)), int(math.Floor(s.BoardLon * 500))}
		if pt, ok := seenCoord[cell]; ok {
			pt.count++
		} else {
			seenCoord[cell] = &anchorPt{lat: s.BoardLat, lon: s.BoardLon, count: 1}
		}
	}
	allowed := map[string]bool{}
	for _, info := range railPlanOperators() {
		allowed[info.ID] = true
	}
	snap := getCatalogSearchSnapshot()
	for _, pt := range seenCoord {
		dLat := (railChangeWalkMaxM / 110574.0) * 1.05
		cosLat := math.Cos(pt.lat * math.Pi / 180)
		if cosLat < 0.1 {
			cosLat = 0.1
		}
		dLon := (railChangeWalkMaxM / (111320.0 * cosLat)) * 1.05
		minCLat := int(math.Floor((pt.lat - dLat) * 100))
		maxCLat := int(math.Floor((pt.lat + dLat) * 100))
		minCLon := int(math.Floor((pt.lon - dLon) * 100))
		maxCLon := int(math.Floor((pt.lon + dLon) * 100))
		for cLat := minCLat; cLat <= maxCLat; cLat++ {
			for cLon := minCLon; cLon <= maxCLon; cLon++ {
				for _, st := range snap.spatialMap[[2]int{cLat, cLon}] {
					if !allowed[st.agency.ID] {
						continue
					}
					if distM(pt.lat, pt.lon, st.lat, st.lon) <= railChangeWalkMaxM {
						addCand(st.agency.ID, st.stopID, pt.count)
					}
				}
			}
		}
	}
	perOp := map[string][]cand{}
	for _, c := range byStop {
		perOp[c.agency] = append(perOp[c.agency], *c)
	}
	out := map[string][]string{}
	for ag, list := range perOp {
		sort.Slice(list, func(i, j int) bool {
			if list[i].score != list[j].score {
				return list[i].score > list[j].score
			}
			return list[i].stopID < list[j].stopID
		})
		if len(list) > railBridgeMaxStopsPerOp {
			list = list[:railBridgeMaxStopsPerOp]
		}
		stops := make([]string, len(list))
		for i, c := range list {
			stops[i] = c.stopID
		}
		out[ag] = stops
	}
	return out
}

// railLegsQuery reads the legs touching the given stops of one timetable,
// on the service days covering [from, to] (absolute unix seconds).
// leaving=true: legs boarding at stops (all later alightings); false: legs
// alighting at stops (all earlier boardings). Platforms of the same parent
// station count as the station.
func (t *rtTimetable) railLegsQuery(ctx context.Context, agency string, stops []string, leaving bool, from, to int64) ([]railLeg, error) {
	if len(stops) == 0 {
		return nil, nil
	}
	ids, err := t.stationPlatforms(ctx, stops)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return t.railLegsQueryWithPlatforms(ctx, agency, ids, leaving, from, to)
}

const railLegsUnionMaxStops = 64

// buildRailLegsSQL builds the per-service-day rail legs SQL query and bind
// arguments. only: the stops at the other end of the ride (none: any). For 1 stop it uses an equality predicate; for 2..64 stops it
// joins per-stop SELECT arms with UNION ALL and orders by the raw indexed time
// column so SQLite merges arms in index order (MERGE (UNION ALL)) without a
// temporary B-tree sort. Above railLegsUnionMaxStops it falls back to IN (...).
func buildRailLegsSQL(activeCTE string, activeArgs []any, ids []string, leaving bool, lo, hi int64, only ...string) (string, []any) {
	anchor, other, timeCol, cmp := "a", "b", "a.departure_sec", "b.stop_sequence > a.stop_sequence"
	boardTimeExpr, alightTimeExpr, orderPos := "a.departure_sec", "COALESCE(b.arrival_sec, b.departure_sec)", "6"
	if !leaving {
		anchor, other, timeCol, cmp = "b", "a", "b.arrival_sec", "a.stop_sequence < b.stop_sequence"
		boardTimeExpr, alightTimeExpr, orderPos = "COALESCE(a.departure_sec, a.arrival_sec)", "b.arrival_sec", "8"
	}

	if len(only) > 0 {
		cmp += " AND +" + other + ".stop_id IN (SELECT stop_id FROM only)"
	}

	// Names and places of the stops are not joined: the same few stops repeat on
	// thousands of rows, so they are read once per timetable (doorStops).
	selectPrefix := `SELECT ` + anchor + `.trip_id, COALESCE(NULLIF(r.short_name, ''), r.route_id), COALESCE(tr.headsign, ''), COALESCE(tr.direction_id, -1),
		      a.stop_id, ` + boardTimeExpr + `,
		      b.stop_id, ` + alightTimeExpr + `,
		      b.stop_sequence - a.stop_sequence
		    FROM stop_times ` + anchor + `
		    JOIN trips tr ON tr.trip_id = ` + anchor + `.trip_id
		    JOIN routes r ON r.route_id = tr.route_id
		    JOIN stop_times ` + other + ` ON ` + other + `.trip_id = ` + anchor + `.trip_id AND ` + cmp

	var qb strings.Builder
	qb.WriteString("WITH active(service_id) AS (\n\t\t    ")
	qb.WriteString(activeCTE)
	qb.WriteString("\n\t\t  )\n\t\t  ")
	if len(only) > 0 {
		qb.WriteString(", only(stop_id) AS (SELECT value FROM json_each(?))\n\t\t  ")
		activeArgs = append(slices.Clone(activeArgs), string(toJSON(only)))
	}

	if len(ids) == 1 {
		args := make([]any, 0, len(activeArgs)+3)
		args = append(args, activeArgs...)
		args = append(args, ids[0], lo, hi)
		qb.WriteString(selectPrefix)
		qb.WriteString("\n\t\t   WHERE ")
		qb.WriteString(anchor)
		qb.WriteString(".stop_id = ?\n\t\t     AND tr.service_id IN (SELECT service_id FROM active)\n\t\t     AND ")
		qb.WriteString(timeCol)
		qb.WriteString(" BETWEEN ? AND ?\n\t\t   ORDER BY ")
		qb.WriteString(timeCol)
		qb.WriteString(" ASC\n\t\t   LIMIT 20000")
		return qb.String(), args
	}

	if len(ids) <= railLegsUnionMaxStops {
		args := make([]any, 0, len(activeArgs)+len(ids)*3)
		args = append(args, activeArgs...)
		armSuffix := "\n\t\t   WHERE " + anchor + ".stop_id = ?\n\t\t     AND tr.service_id IN (SELECT service_id FROM active)\n\t\t     AND " + timeCol + " BETWEEN ? AND ?"
		for i, id := range ids {
			if i > 0 {
				qb.WriteString("\n\t\t  UNION ALL\n\t\t  ")
			}
			qb.WriteString(selectPrefix)
			qb.WriteString(armSuffix)
			args = append(args, id, lo, hi)
		}
		qb.WriteString("\n\t\t   ORDER BY ")
		qb.WriteString(orderPos)
		qb.WriteString(" ASC\n\t\t   LIMIT 20000")
		return qb.String(), args
	}

	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(activeArgs)+len(ids)+2)
	args = append(args, activeArgs...)
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, lo, hi)
	qb.WriteString(selectPrefix)
	qb.WriteString("\n\t\t   WHERE ")
	qb.WriteString(anchor)
	qb.WriteString(".stop_id IN (")
	qb.WriteString(marks)
	qb.WriteString(")\n\t\t     AND tr.service_id IN (SELECT service_id FROM active)\n\t\t     AND ")
	qb.WriteString(timeCol)
	qb.WriteString(" BETWEEN ? AND ?\n\t\t   ORDER BY ")
	qb.WriteString(timeCol)
	qb.WriteString(" ASC\n\t\t   LIMIT 20000")
	return qb.String(), args
}

const railPlanCalDateFallbackCandidates = 3

// railLegsRead reads the legs of [from, to], or with prev the ones it does not
// have, and notes in look what it read.
func (t *rtTimetable) railLegsRead(ctx context.Context, agency string, ids []string, leaving bool, from, to int64, prev, look *railLook, only ...string) ([]railLeg, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(ids))
	uniq := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	ids = uniq

	start := time.Unix(from, 0).In(madrid)
	endT := time.Unix(to, 0).In(madrid)
	days := []int{1, 0}
	if endT.Year() != start.Year() || endT.Month() != start.Month() || endT.Day() != start.Day() {
		days = append(days, -1)
	}
	serviceDay := func(back int) time.Time {
		return time.Date(start.Year(), start.Month(), start.Day()-back, 12, 0, 0, 0, madrid)
	}
	standardActiveCTE := func(col string) string {
		return `SELECT service_id FROM calendar WHERE start_date <= ? AND end_date >= ? AND ` + col + ` = 1
		    UNION SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 1
		    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 2`
	}
	stops, err := railStopsOf(ctx, agency, t)
	if err != nil {
		return nil, err
	}
	reader, bufs := newRailRowReader(agency, stops, leaving), railBufsOf(ctx)
	queryDay := func(dst *[]railLeg, day time.Time, activeCTE string, activeArgs []any) error {
		date := day.Format("20060102")
		from, room := prev.rest(date, from)
		ref, err := gtfsServiceDayRef(date)
		if err != nil {
			return err
		}
		refUnix := ref.Unix()
		lo, hi, read := from-refUnix, to-refUnix, 0
		defer func() { look.rows[date] = railLegsDayLimit - room + read }()
		called, err := stops.calledAt(ctx, ids, leaving, lo, hi)
		if err != nil || len(called) == 0 || room <= 0 {
			return err // the trips of that day are over, have not begun, or are read
		}
		q, args := buildRailLegsSQL(activeCTE, activeArgs, called, leaving, lo, hi, only...)
		railLegsSQLQueryCount.Add(1)
		return eachRow(ctx, t.db, q, args, func(w *sqlitec.Row) bool {
			read++
			if l := reader.ride(w, refUnix); l != nil {
				*dst = bufs.add(*dst, *l)
			}
			return read < room
		})
	}

	// Pass 1: strict active calendar + calendar_dates on each queried service day.
	var out []railLeg
	for _, back := range days {
		day := serviceDay(back)
		date := day.Format("20060102")
		col := gtfsWeekdayColumn[day.Weekday()]
		if err := queryDay(&out, day, standardActiveCTE(col), []any{date, date, date, date}); err != nil {
			return nil, err
		}
	}
	if len(out) > 0 || prev != nil {
		return out, nil
	}

	look.otherDay = true
	h := t.feedHorizon(ctx)
	endDate := h.scheduleEndDate()

	// Pass 2: horizon-gated fallback for expired static calendar.txt feeds
	// (weekday bitmask without start_date/end_date bounds).
	if h.CalendarEndDate != "" {
		var fb []railLeg
		var ferr error
		for _, back := range days {
			day := serviceDay(back)
			_, status := classifyGtfsFeedHorizon(endDate, day, gtfsExpiringSoonDays)
			if status != "expired" {
				continue
			}
			col := gtfsWeekdayColumn[day.Weekday()]
			if err := queryDay(&fb, day, `SELECT service_id FROM calendar WHERE `+col+` = 1`, nil); err != nil {
				ferr = err
				break
			}
		}
		if ferr != nil {
			log.Printf("[RailPlan] fallback pass failed for %s: %v", agency, ferr)
		} else if len(fb) > 0 {
			return fb, nil
		}
	}

	// Pass 3: horizon-gated fallback for calendar_dates-only feeds.
	// Active feeds with a single-day gap only consider future matching weekdays;
	// expired feeds also allow nearest past matching weekdays (skipping Catalan
	// public holidays on regular weekdays) and try up to 3 candidates per service
	// day to handle stop- or route-specific calendar exceptions.
	if ctx.Err() != nil {
		return nil, nil
	}
	calDates := t.activeCalendarDates(ctx)
	if len(calDates) == 0 {
		return nil, nil
	}
	var fb3 []railLeg
	for _, back := range days {
		if ctx.Err() != nil {
			break
		}
		day := serviceDay(back)
		date := day.Format("20060102")
		_, status := classifyGtfsFeedHorizon(endDate, day, gtfsExpiringSoonDays)
		dayExpired := status == "expired"
		if !dayExpired && h.CalendarEndDate != "" && date <= h.CalendarEndDate {
			continue
		}
		candidates := nearestMatchingCalendarDates(calDates, day, isRegularWeekday(day), dayExpired, railPlanCalDateFallbackCandidates)
		if len(candidates) == 0 {
			continue
		}
		col := gtfsWeekdayColumn[day.Weekday()]
		cte := standardActiveCTE(col)
		for _, repDate := range candidates {
			before := len(fb3)
			if err := queryDay(&fb3, day, cte, []any{repDate, repDate, repDate, repDate}); err != nil {
				clear(fb3[before:])
				fb3 = fb3[:before]
				log.Printf("[RailPlan] calendar_dates fallback pass failed for %s (%s): %v", agency, repDate, err)
				if ctx.Err() != nil {
					break
				}
				continue
			}
			if len(fb3) > before {
				break
			}
		}
	}
	if len(fb3) > 0 {
		return fb3, nil
	}
	return nil, nil
}

// stationPlatforms expands stop ids to every platform of their parent station.
func (t *rtTimetable) stationPlatforms(ctx context.Context, stops []string) ([]string, error) {
	if len(stops) == 0 {
		return nil, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(stops)), ",")
	args := make([]any, 0, len(stops)*3)
	for range 3 {
		for _, s := range stops {
			args = append(args, s)
		}
	}
	railPlatformQueryCount.Add(1)
	rows, err := t.db.QueryContext(ctx, `SELECT stop_id FROM stops WHERE stop_id IN (`+marks+`)
	  UNION SELECT s.stop_id FROM stops s JOIN stops p ON p.stop_id IN (`+marks+`)
	    WHERE COALESCE(p.parent_station, '') != '' AND s.parent_station = p.parent_station
	  UNION SELECT s.stop_id FROM stops s WHERE s.parent_station IN (`+marks+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// stationPlatformGroups expands each seed stop id to every platform of its
// parent station in a single batched 3-way UNION query, returning a map from
// seed_stop_id to its sorted platform stop IDs.
func (t *rtTimetable) stationPlatformGroups(ctx context.Context, stops []string) (map[string][]string, error) {
	if len(stops) == 0 {
		return nil, nil
	}
	seenStop := make(map[string]bool, len(stops))
	uniq := make([]string, 0, len(stops))
	for _, s := range stops {
		if !seenStop[s] {
			seenStop[s] = true
			uniq = append(uniq, s)
		}
	}
	sort.Strings(uniq)
	marks := strings.TrimSuffix(strings.Repeat("?,", len(uniq)), ",")
	args := make([]any, 0, len(uniq)*3)
	for range 3 {
		for _, s := range uniq {
			args = append(args, s)
		}
	}
	railPlatformQueryCount.Add(1)
	rows, err := t.db.QueryContext(ctx, `SELECT stop_id, stop_id FROM stops WHERE stop_id IN (`+marks+`)
	  UNION SELECT p.stop_id, s.stop_id FROM stops s JOIN stops p ON p.stop_id IN (`+marks+`)
	    WHERE COALESCE(p.parent_station, '') != '' AND s.parent_station = p.parent_station
	  UNION SELECT s.parent_station, s.stop_id FROM stops s WHERE s.parent_station IN (`+marks+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make(map[string][]string, len(uniq))
	for rows.Next() {
		var seed, plat string
		if err := rows.Scan(&seed, &plat); err != nil {
			return nil, err
		}
		groups[seed] = append(groups[seed], plat)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for seed := range groups {
		sort.Strings(groups[seed])
	}
	return groups, nil
}

// flattenPlatformGroups collects all unique platform stop IDs across groups
// in sorted order.
func flattenPlatformGroups(groups map[string][]string) []string {
	if len(groups) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(groups))
	var out []string
	for _, plats := range groups {
		for _, id := range plats {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	return out
}

// railPlanOperators returns all GTFS-SQLite-backed Catalonia operators that
// can participate in multimodal journey planning (Rodalies, FGC, TMB Metro/Bus,
// TRAM, AMB, Girona, Lleida, Reus, Tarragona, Sabadell, Terrassa, Rubíbus,
// ATM urban networks, Moventis NAP, and Generalitat interurban buses).
func railPlanOperators() []operatorInfo { return currentCatalog().planOps }

// railPlanLookbackSec returns the SQLite lower-bound lookback for live-window
// queries so delayed trains scheduled before depart are still read before
// applyLiveRailDelays runs. Future-date (and distant past) queries use 0.
func railPlanLookbackSec(depart, now int64) int64 {
	if depart < now-railDepLookbackSec || depart > now+railDepLookbackSec {
		return 0
	}
	return int64(railDepLookbackSec)
}

// railPlanOp is the worker op behind the planner's train journeys. args:
// from / to (name, and lat/lon when a point), departUnix, walkingSpeed,
// maxWalkingDistance. It answers with the itineraries, ready to merge.
func (k *Worker) railPlanOp(ctx context.Context, args *Obj) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	speed := orF(jsNumber(args.Get("walkingSpeed")), 80)
	if speed <= 0 {
		speed = 80
	}
	maxWalk := effectiveRailMaxWalk(orF(jsNumber(args.Get("maxWalkingDistance")), railDefaultMaxWalkM))
	now := railPlanNow()
	depNum := jsNumber(args.Get("departUnix"))
	depart := now
	if isFinite(depNum) && depNum > 0 {
		depart = int64(depNum)
	}
	lookbackSec := int64(0)
	if rtLivePollers.Load() != nil {
		lookbackSec = railPlanLookbackSec(depart, now)
	}
	preference := jsString(or(args.Get("preference"), "fastest"))
	ctx, bufs := withRailBufs(ctx)
	defer bufs.giveBack()
	ctx, cancel := context.WithTimeout(ctx, railPlanQueryTimeout)
	defer cancel()
	var origins, dests map[string]railEnd
	var expired []any
	// The first look at a timetable reads all its stops: not under the World lock.
	findEnds := func() {
		ranOut := expiredOps{}
		origins = k.railEndsOf(ctx, args.ObjAt("from"), maxWalk, now, ranOut)
		dests = k.railEndsOf(ctx, args.ObjAt("to"), maxWalk, now, ranOut)
		expired = ranOut.names()
	}
	if k.w != nil {
		k.w.await(findEnds)
	} else {
		findEnds()
	}
	if len(origins) == 0 || len(dests) == 0 {
		return O("itineraries", []any{}, "originFound", len(origins) > 0, "destFound", len(dests) > 0, "expired", expired), nil
	}
	// Two points close together (both ends found by coordinates, not by a
	// station name) are a trip across one town: the bus planner's.
	byPoint := func(m map[string]railEnd) bool {
		for _, e := range m {
			if e.WalkM == 0 {
				return false // a named station
			}
		}
		return true
	}
	if byPoint(origins) && byPoint(dests) {
		f, t := args.ObjAt("from"), args.ObjAt("to")
		fLat, fLon := jsNumber(f.Get("lat")), jsNumber(f.Get("lon"))
		tLat, tLon := jsNumber(t.Get("lat")), jsNumber(t.Get("lon"))
		tripM := distM(fLat, fLon, tLat, tLon)
		inMataro := mataroAgency.Bounds.contains(fLat, fLon) && mataroAgency.Bounds.contains(tLat, tLon)
		minM := 350.0
		if inMataro && cityBusHours(depart) {
			minM = railPlanMinTripM // let Mataró's urban bus graph handle short intra-Mataró trips
		}
		if tripM < minM {
			return O("itineraries", []any{}), nil
		}
	}
	orig, dest := newRailSide(origins, true), newRailSide(dests, false)
	var expOrigins, expDests map[string]railEnd
	runPlan := func(leaveWin, arriveWin int64, prune bool) ([]railItin, error) {
		var first, second []railLeg
		var queryErr error
		// Run read-only GTFS SQLite queries outside the worker World lock so
		// heavy planner queries cannot stall SIRI polling or PING heartbeats.
		runQueries := func() {
			quick := leaveWin == railPlanQuickWindow
			queryErr = k.readRailSides(ctx, orig, dest, depart-lookbackSec, depart+leaveWin, depart+arriveWin, preference == "direct_only", prune)
			if queryErr != nil {
				return
			}
			first, second = mergeRailLooks(orig.looks, quick, bufs), mergeRailLooks(dest.looks, quick, bufs)
			if expOrigins == nil {
				expOrigins, expDests = buildExpandedRailEnds(origins, orig.groups), buildExpandedRailEnds(dests, dest.groups)
			}
		}
		if k.w != nil {
			k.w.await(runQueries)
		} else {
			runQueries()
		}
		if queryErr != nil {
			return nil, queryErr
		}
		first = settleTwins(applyLiveRailDelays(first, now), expDests)
		second = settleTwins(applyLiveRailDelays(second, now), expDests)
		sure, itins := combineRailAside(first, second, expOrigins, expDests, depart, speed, maxWalk, preference)
		if len(sure) == 0 && (orig.pruned || dest.pruned) {
			return nil, nil // a journey with two changes may use any ride: read them all
		}
		if len(sure) == 0 && leaveWin > railPlanQuickWindow && preference != "direct_only" && len(first) > 0 && len(second) > 0 && ctx.Err() == nil {
			bridgeByAgency := bridgeStopsForSecond(second)
			maps.DeleteFunc(bridgeByAgency, func(ag string, _ []string) bool { return k.timetableExpired(ctx, ag, now) })
			if len(bridgeByAgency) > 0 {
				minFirstAlight := int64(0)
				for _, f := range first {
					if f.boardAt() < depart {
						continue
					}
					if a := f.alightAt(); minFirstAlight == 0 || a < minFirstAlight {
						minFirstAlight = a
					}
				}
				maxSecondBoard := second[0].boardAt()
				for _, s := range second[1:] {
					if b := s.boardAt(); b > maxSecondBoard {
						maxSecondBoard = b
					}
				}
				if minFirstAlight > 0 && minFirstAlight < maxSecondBoard {
					var middle []railLeg
					var midErr error
					runMid := func() {
						mCtx, mCancel := context.WithCancel(ctx)
						defer mCancel()

						midAgencies := slices.Sorted(maps.Keys(bridgeByAgency))
						midByIdx := make([][]railLeg, len(midAgencies))
						sem := make(chan struct{}, railPlanMaxConcurrency)
						var wg sync.WaitGroup
						var errMu sync.Mutex
						recordErr := func(err error) {
							errMu.Lock()
							if midErr == nil {
								midErr = err
								mCancel()
							}
							errMu.Unlock()
						}
					midLoop:
						for i, agency := range midAgencies {
							idx, ag := i, agency
							stops := bridgeByAgency[ag]
							select {
							case sem <- struct{}{}:
							case <-mCtx.Done():
								break midLoop
							}
							wg.Add(1)
							go func() {
								defer wg.Done()
								defer func() { <-sem }()
								if recoverRun("RailPlan:midQuery", func() {
									tt, err := k.railTT.get(ag)
									if err != nil {
										return
									}
									ls, err := tt.railLegsQuery(mCtx, ag, stops, false, minFirstAlight-lookbackSec, maxSecondBoard)
									if err != nil {
										recordErr(err)
										return
									}
									midByIdx[idx] = ls
								}) {
									recordErr(errRecoveredPanic)
								}
							}()
						}
						wg.Wait()
						if midErr == nil && ctx.Err() != nil {
							midErr = ctx.Err()
						}
						if midErr != nil {
							return
						}
						middle = mergeRailLegSlices(midByIdx)
					}
					if k.w != nil {
						k.w.await(runMid)
					} else {
						runMid()
					}
					if midErr == nil && len(middle) > 0 {
						middle = applyLiveRailDelays(middle, now)
						itins = addAside(combineRailLegs3(sureRailLegs(first), middle, sureRailLegs(second), expOrigins, expDests, depart, speed, maxWalk, preference), itins, preference)
					}
				}
			}
		}
		return itins, nil
	}

	// Most trips are settled by what arrives soon; only the others read the
	// whole window.
	var itins []railItin
	var queryErr error
	enough := false
	if railEndsApart(origins, dests) < railQuickMaxM {
		itins, queryErr = runPlan(railPlanQuickWindow, railPlanQuickWindow, false)
		var direct bool
		enough, direct = railQuickEnough(sureRailItins(itins), depart+railPlanQuickWindow, preference)
		if enough && !direct && orig.stops[renfeLDAgencyID] != nil && dest.stops[renfeLDAgencyID] != nil {
			enough = false // its trains are listed too, and may leave later
		}
		if queryErr == nil && enough && !direct {
			// All but a later one without changes, for the last place.
			itins, queryErr = k.addLaterDirect(ctx, itins, orig, dest, expOrigins, expDests, depart, now, speed, maxWalk)
		}
	}
	if queryErr == nil && !enough {
		if itins, queryErr = runPlan(railPlanLeaveWindow, railPlanArriveWindow, true); queryErr == nil && len(itins) == 0 && (orig.pruned || dest.pruned) {
			itins, queryErr = runPlan(railPlanLeaveWindow, railPlanArriveWindow, false)
		}
	}
	if queryErr != nil {
		return nil, queryErr
	}
	if len(sureRailItins(itins)) == 0 && ctx.Err() == nil {
		if ext, err := runPlan(railPlanExtLeaveWindow, railPlanExtArriveWindow, false); err == nil && len(ext) > 0 {
			itins = ext
		}
	}
	list := make([]any, 0, len(itins))
	for _, it := range itins {
		list = append(list, railItinJSON(it, depart, now, speed))
	}
	return O("itineraries", list, "originFound", true, "destFound", true, "expired", expired), nil
}

// buildExpandedRailEnds maps every expanded platform back to its originating
// railEnd. When two candidate stops share a parent station, the winner is
// chosen deterministically by lowest WalkM, then StopID.
func buildExpandedRailEnds(m map[string]railEnd, groupsByAgency map[string]map[string][]string) map[string]railEnd {
	out := make(map[string]railEnd, len(m))
	if len(m) == 0 {
		return out
	}
	entries := make([]railEnd, 0, len(m))
	for _, e := range m {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Agency != entries[j].Agency {
			return entries[i].Agency < entries[j].Agency
		}
		if entries[i].WalkM != entries[j].WalkM {
			return entries[i].WalkM < entries[j].WalkM
		}
		return entries[i].StopID < entries[j].StopID
	})
	setIfUnset := func(key string, e railEnd) {
		if _, exists := out[key]; !exists {
			out[key] = e
		}
	}
	for _, e := range entries {
		setIfUnset(e.Agency+"\x00"+e.StopID, e)
		if groups := groupsByAgency[e.Agency]; groups != nil {
			for _, id := range groups[e.StopID] {
				setIfUnset(e.Agency+"\x00"+id, e)
			}
		}
	}
	return out
}

// expandRailEnds keys each end by every platform of its station, since the
// legs name the platform a train calls at. Candidate stops are grouped by
// agency and expanded with one batched stationPlatformGroups query per agency
// in parallel.
func (k *Worker) expandRailEnds(ctx context.Context, m map[string]railEnd) map[string]railEnd {
	if len(m) == 0 {
		return map[string]railEnd{}
	}
	byAg := map[string][]string{}
	for _, e := range m {
		byAg[e.Agency] = append(byAg[e.Agency], e.StopID)
	}
	agencies := make([]string, 0, len(byAg))
	for ag := range byAg {
		sort.Strings(byAg[ag])
		agencies = append(agencies, ag)
	}
	sort.Strings(agencies)

	results := make([]map[string][]string, len(agencies))
	sem := make(chan struct{}, railPlanMaxConcurrency)
	var wg sync.WaitGroup
expLoop:
	for i, agency := range agencies {
		idx, ag := i, agency
		stops := byAg[ag]
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break expLoop
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			recoverRun("RailPlan:expandEnds", func() {
				tt, err := k.railTT.get(ag)
				if err != nil {
					return
				}
				if groups, err := tt.stationPlatformGroups(ctx, stops); err == nil {
					results[idx] = groups
				}
			})
		}()
	}
	wg.Wait()

	groupsByAgency := make(map[string]map[string][]string, len(agencies))
	for i, ag := range agencies {
		if results[i] != nil {
			groupsByAgency[ag] = results[i]
		}
	}
	return buildExpandedRailEnds(m, groupsByAgency)
}

// applyLiveRailDelays drops the legs of trips the operator has cancelled
// and shifts those of trips it reports a vehicle for by that trip's delay
// (when plausible), gated per leg to scheduled departures within
// [now - railMaxDelaySec, now + railPlanLiveWindow]; others stay timetable.
func applyLiveRailDelays(legs []railLeg, now int64) []railLeg {
	pp := rtLivePollers.Load()
	if pp == nil {
		return legs
	}
	nowTime := time.Unix(now, 0)
	snaps := map[string]*rtSnapshot{}
	running := map[string]bool{}
	for _, p := range *pp {
		if s := p.snap.Load(); s != nil && rtTripsFresh(p.src.AgencyID, s, nowTime) {
			snaps[p.src.AgencyID] = s
			for i := range s.Vehicles {
				v := &s.Vehicles[i]
				if v.TripID != "" && rtVehicleFresh(p.src.AgencyID, s, v, nowTime) {
					running[p.src.AgencyID+"\x00"+v.TripID] = true
				}
			}
			for id := range s.TripVehicles {
				if id != "" {
					running[p.src.AgencyID+"\x00"+id] = true
				}
			}
		}
	}
	liveMin := now - railMaxDelaySec
	liveMax := now + railPlanLiveWindow
	kept := legs[:0]
	for _, l := range legs {
		if l.Board < liveMin || l.Board > liveMax {
			kept = append(kept, l)
			continue
		}
		s := snaps[l.Agency]
		if s != nil && s.Canceled[l.Trip] {
			continue
		}
		if s != nil && running[l.Agency+"\x00"+l.Trip] {
			if d, ok := s.TripDelays[l.Trip]; ok && int(d) >= railMinDelaySec && int(d) <= railMaxDelaySec {
				l.Delay, l.Live = int64(d), true
			}
		}
		kept = append(kept, l)
	}
	return kept
}

// railItinJSON writes an itinerary in the planner's response format
// (OPERATIONS.md, "Planner contract"): legs with boardAt / alightAt, walks
// marked approximate (straight lines with a detour factor), timingSource.
func railItinJSON(it railItin, depart, now int64, speed float64) *Obj {
	if speed <= 0 {
		speed = 80
	}
	iso := func(u int64) string { return isoString(u * 1000) }
	clock := func(u int64) string { return time.Unix(u, 0).In(madrid).Format("15:04") }
	mins := func(s int64) float64 { return math.Max(0, math.Round(float64(s)/60)) }
	signedMins := func(s int64) float64 { return math.Round(float64(s) / 60) }
	pt := func(lat, lon float64) []any { return []any{lat, lon} }
	stopObj := func(id, name string, lat, lon float64) *Obj {
		return O("id", id, "name", name, "lat", lat, "lon", lon)
	}
	walk := func(fromLat, fromLon, toLat, toLon float64, fromName, toName string, m float64) any {
		if m <= 0 {
			return nil
		}
		secs := walkSecsFor(m, speed)
		return O("from", pt(fromLat, fromLon), "to", pt(toLat, toLon), "fromName", fromName, "toName", toName,
			"distanceMeters", math.Round(m*railWalkDetour), "walkingMinutes", math.Max(1, math.Round(secs/60)),
			"durationSeconds", secs, "polyline", []any{pt(fromLat, fromLon), pt(toLat, toLon)},
			"source", "approximate", "approximate", true)
	}
	legs := []any{}
	live := true
	ride := int64(0)
	stops := 0
	prevAlight := int64(0)
	accessWalkSec := int64(walkSecsFor(it.From.WalkM, speed))
	for i, l := range it.Legs {
		ref := l.Agency + ":" + l.Line
		color := any(nil)
		if v, ok := rtCatalog.Load(l.Agency); ok {
			for _, r := range v.(*rtCatalogOp).Lines {
				if r.Code == l.Line && r.Color != "" {
					color = r.Color
				}
			}
		}
		wait := l.boardAt() - (depart + accessWalkSec)
		if i > 0 {
			wait = l.boardAt() - prevAlight
		}
		timing := "timetable"
		if l.Live {
			timing = "live"
		} else {
			live = false
		}
		ride += l.alightAt() - l.boardAt()
		stops += l.Stops
		prevAlight = l.alightAt()
		var dir any = nil
		if l.Dir >= 0 {
			dir = numToString(float64(l.Dir))
		}
		legMode := "rail"
		for _, info := range lineOperators() {
			if info.ID == l.Agency {
				legMode = routeModeFor(info, l.Line)
				break
			}
		}
		interStops, poly, geomEst := railLegGeometryAndStops(l.Agency, l.Line, l.BoardStop, l.AlightStop, l.BoardLat, l.BoardLon, l.AlightLat, l.AlightLon, stopObj, pt)
		legs = append(legs, O(
			"mode", legMode, "agencyId", l.Agency,
			"lineId", ref, "lineCode", l.Line, "lineColor", color, "color", color,
			"direction", dir, "destination", strOrNil(l.Headsign), "tripId", l.Trip,
			"fromStop", stopObj(l.BoardStop, l.BoardName, l.BoardLat, l.BoardLon),
			"toStop", stopObj(l.AlightStop, l.AlightName, l.AlightLat, l.AlightLon),
			"intermediateStops", interStops,
			"polyline", poly,
			"geometryEstimated", geomEst,
			"stopsCount", float64(l.Stops), "stopCount", float64(l.Stops),
			"durationMinutes", mins(l.alightAt()-l.boardAt()), "durationMins", mins(l.alightAt()-l.boardAt()),
			"travelTimeMins", mins(l.alightAt()-l.boardAt()),
			"boardAt", iso(l.boardAt()), "alightAt", iso(l.alightAt()),
			"departureTime", clock(l.boardAt()), "scheduledDepartureTime", clock(l.Board),
			"delayMinutes", signedMins(l.Delay), "isRealTime", l.Live, "timingSource", timing,
			"waitMinutes", mins(wait), "nextDepartureMinutes", mins(l.boardAt()-depart), "nextDepartureMins", mins(l.boardAt()-depart),
		))
		if l.Unsure {
			legs[i].(*Obj).Set("unconfirmed", true)
		}
	}
	first, last := it.Legs[0], it.Legs[len(it.Legs)-1]
	kind, transfers := "direct", 0.0
	var transferWalk any = nil
	var transferWalks []any
	if len(it.Legs) > 1 {
		kind, transfers = "transfer", float64(len(it.Legs)-1)
		walk0 := it.ChangeWalkM
		if len(it.ChangeWalks) > 0 {
			walk0 = it.ChangeWalks[0]
		}
		transferWalk = walk(first.AlightLat, first.AlightLon, it.Legs[1].BoardLat, it.Legs[1].BoardLon, first.AlightName, it.Legs[1].BoardName, walk0)
		if len(it.Legs) > 2 {
			for i := 0; i < len(it.Legs)-1; i++ {
				wM := 0.0
				if i < len(it.ChangeWalks) {
					wM = it.ChangeWalks[i]
				}
				if wM > 0 {
					a, b := it.Legs[i], it.Legs[i+1]
					transferWalks = append(transferWalks, walk(a.AlightLat, a.AlightLon, b.BoardLat, b.BoardLon, a.AlightName, b.BoardName, wM))
				}
			}
		}
	}
	timingSource := "timetable"
	if live {
		timingSource = "live"
	}
	total := it.Arrive - depart
	idParts := []string{"rail"}
	for _, l := range it.Legs {
		idParts = append(idParts, l.Agency+":"+l.Line+":"+l.Trip+":"+l.BoardStop+":"+l.AlightStop)
	}
	fromWalkLat, fromWalkLon := it.From.PointLat, it.From.PointLon
	if fromWalkLat == 0 && fromWalkLon == 0 {
		fromWalkLat, fromWalkLon = it.From.Lat, it.From.Lon
	}
	toWalkLat, toWalkLon := it.To.PointLat, it.To.PointLon
	if toWalkLat == 0 && toWalkLon == 0 {
		toWalkLat, toWalkLon = it.To.Lat, it.To.Lon
	}
	inLiveWindow := math.Abs(float64(depart-now)) < 1200
	out := O(
		"type", kind, "mode", "rail", "transfersCount", transfers,
		"stopsCount", float64(stops), "stopCount", float64(stops),
		"rideMinutes", mins(ride), "totalDurationMinutes", mins(total), "totalDurationMins", mins(total),
		"originStop", stopObj(first.BoardStop, first.BoardName, first.BoardLat, first.BoardLon),
		"destStop", stopObj(last.AlightStop, last.AlightName, last.AlightLat, last.AlightLon),
		"walkToFirstStop", walk(fromWalkLat, fromWalkLon, first.BoardLat, first.BoardLon, it.From.PointName, first.BoardName, it.From.WalkM),
		"walkFromLastStop", walk(last.AlightLat, last.AlightLon, toWalkLat, toWalkLon, last.AlightName, it.To.PointName, it.To.WalkM),
		"legs", legs, "transferWalk", transferWalk,
		"initialWaitMinutes", mins(first.boardAt()-depart-accessWalkSec),
		"id", strings.Join(idParts, "|"),
		"requestedDepartureAt", iso(depart), "arrivalAt", iso(it.Arrive),
		"notices", []any{},
		"walkingMinutes", mins(int64(it.WalkSecs)), "walkingDistanceMeters", math.Round(it.WalkM*railWalkDetour),
		"waitMinutes", mins(total-ride-int64(it.WalkSecs)),
		"departureTime", clock(first.boardAt()),
		"nextDepartureMinutes", mins(first.boardAt()-depart), "nextDepartureMins", mins(first.boardAt()-depart),
		"isRealTime", live, "isFutureSchedule", !inLiveWindow, "timingSource", timingSource,
	)
	if len(transferWalks) > 0 {
		out.Set("transferWalks", transferWalks)
	}
	out.Set("fare", itineraryFare(out))
	return out
}

// railPlanFor asks the worker for train journeys between the planner's two
// endpoints (a name, or an *Obj with lat/lon/name after geocoding). Nothing
// when the endpoints are points less than railPlanMinTripM apart: a trip
// across one town is the bus planner's.
func (s *Server) railPlanFor(ctx context.Context, typedFrom, typedTo, origin, destination any, explicitFrom, explicitTo bool, departMs float64, speed, maxWalk, preference any) ([]any, railAnswer) {
	end := func(typed, v any, explicit bool) *Obj {
		e := O("typed", jsString(or(typed, "")), "explicitPoint", explicit)
		if o, ok := v.(*Obj); ok {
			e.Set("name", jsString(or(o.Get("name"), "")))
			if lat, lon := jsNumber(o.Get("lat")), jsNumber(o.Get("lon")); isFinite(lat) && isFinite(lon) {
				e.Set("lat", lat)
				e.Set("lon", lon)
				e.Set("hasPoint", true)
			}
		} else {
			e.Set("name", jsString(or(v, "")))
		}
		return e
	}
	args := O("from", end(typedFrom, origin, explicitFrom), "to", end(typedTo, destination, explicitTo),
		"departUnix", math.Floor(departMs/1000),
		"walkingSpeed", parseFloatJS(or(speed, "80")), "maxWalkingDistance", parseFloatJS(or(maxWalk, "2000")),
		"preference", jsString(or(preference, "fastest")))
	data, err := s.historyQuery(ctx, "planRail", args, 12000)
	if err != nil {
		return nil, railAnswer{}
	}
	o, _ := data.(*Obj)
	if o == nil {
		return nil, railAnswer{}
	}
	list, _ := o.Get("itineraries").([]any)
	expired, _ := o.Get("expired").([]any)
	return list, railAnswer{truthy(o.Get("originFound")), truthy(o.Get("destFound")), expired}
}

const railPlanMinTripM = 3000.0

// railLegGeometryAndStops extracts the real GTFS track/road polyline slice and
// intermediate stops between board and alight from rtCatalog, falling back to
// a straight line only when the catalog profile has no matching shape.
func railLegGeometryAndStops(
	agency, lineCode, boardStop, alightStop string,
	boardLat, boardLon, alightLat, alightLon float64,
	stopObj func(id, name string, lat, lon float64) *Obj,
	pt func(lat, lon float64) []any,
) (interStops []any, poly []any, geomEst bool) {
	interStops = []any{}
	fallback := []any{pt(boardLat, boardLon), pt(alightLat, alightLon)}
	v, ok := rtCatalog.Load(agency)
	if !ok {
		return interStops, fallback, true
	}
	op := v.(*rtCatalogOp)
	if op == nil || op.Profiles == nil {
		return interStops, fallback, true
	}
	prof := op.Profiles[lineCode]
	if prof == nil {
		return interStops, fallback, true
	}
	findStopIdx := func(stops []*rtLineStop, id string, lat, lon float64) int {
		for i, s := range stops {
			if s.ID == id {
				return i
			}
		}
		best, bestD := -1, 180.0
		for i, s := range stops {
			if d := distM(lat, lon, s.Lat, s.Lon); d < bestD {
				bestD = d
				best = i
			}
		}
		return best
	}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		bi := findStopIdx(d.Stops, boardStop, boardLat, boardLon)
		ai := findStopIdx(d.Stops, alightStop, alightLat, alightLon)
		if bi < 0 || ai < 0 || bi >= ai {
			continue
		}
		for k := bi + 1; k < ai; k++ {
			st := d.Stops[k]
			interStops = append(interStops, stopObj(st.ID, st.Name, st.Lat, st.Lon))
		}
		if path := d.path(); len(path) >= 2 {
			nearestPt := func(lat, lon float64) int {
				best, bestD := 0, math.MaxFloat64
				for j, g := range path {
					if dist := distM(lat, lon, g[0], g[1]); dist < bestD {
						bestD = dist
						best = j
					}
				}
				return best
			}
			gi := nearestPt(boardLat, boardLon)
			gj := nearestPt(alightLat, alightLon)
			if gi <= gj {
				poly = make([]any, 0, gj-gi+3)
				poly = append(poly, pt(boardLat, boardLon))
				for k := gi; k <= gj; k++ {
					poly = append(poly, pt(path[k][0], path[k][1]))
				}
				poly = append(poly, pt(alightLat, alightLon))
				return interStops, poly, d.GeometryFromStops
			}
		}
		// Fallback to stop-to-stop polyline if shape wasn't monotonic.
		poly = make([]any, 0, ai-bi+1)
		for k := bi; k <= ai; k++ {
			poly = append(poly, pt(d.Stops[k].Lat, d.Stops[k].Lon))
		}
		return interStops, poly, true
	}
	return interStops, fallback, true
}
