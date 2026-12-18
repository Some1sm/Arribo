package main

// Train journeys for the planner (/api/plan): Rodalies and FGC, direct or
// with one change, including a change between operators at nearby stations
// (Renfe's and FGC's Plaça de Catalunya). The bus planner (planner_*.go) is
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
	"database/sql"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	railPlatformQueryCount atomic.Int64
	railLegsSQLQueryCount  atomic.Int64
)

const (
	railPlanLeaveWindow               = 4 * 3600  // seconds after the departure instant
	railPlanArriveWindow              = 8 * 3600  // seconds after the departure instant
	railPlanExtLeaveWindow            = 12 * 3600 // fallback overnight/morning window when no trips found
	railPlanExtArriveWindow           = 16 * 3600
	railEndpointNearM                 = 2500.0 // stations considered around a point
	railEndpointPerOp                 = 3      // nearest stations per operator around a point
	railPlanQueryTimeout              = 8 * time.Second
	railPlanMaxConcurrency            = 6 // max concurrent agency SQLite queries per plan phase
	railLegsUnionMaxStops             = 64
	railPlanCalDateFallbackCandidates = 3
)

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

// buildRailLegsSQL builds the per-service-day rail legs SQL query and bind
// arguments. For 1 stop it uses an equality predicate; for 2..64 stops it
// joins per-stop SELECT arms with UNION ALL and orders by the raw indexed time
// column so SQLite merges arms in index order (MERGE (UNION ALL)) without a
// temporary B-tree sort. Above railLegsUnionMaxStops it falls back to IN (...).
func buildRailLegsSQL(activeCTE string, activeArgs []any, ids []string, leaving bool, lo, hi int64) (string, []any) {
	anchor, other, timeCol, cmp := "a", "b", "a.departure_sec", "b.stop_sequence > a.stop_sequence"
	boardTimeExpr, alightTimeExpr, orderPos := "a.departure_sec", "COALESCE(b.arrival_sec, b.departure_sec)", "10"
	if !leaving {
		anchor, other, timeCol, cmp = "b", "a", "b.arrival_sec", "a.stop_sequence < b.stop_sequence"
		boardTimeExpr, alightTimeExpr, orderPos = "COALESCE(a.departure_sec, a.arrival_sec)", "b.arrival_sec", "16"
	}

	selectPrefix := `SELECT ` + anchor + `.trip_id, COALESCE(NULLIF(r.short_name, ''), r.route_id), COALESCE(tr.headsign, ''), COALESCE(tr.direction_id, -1),
		      a.stop_id, COALESCE(sa.name, a.stop_id), COALESCE(NULLIF(sa.parent_station, ''), a.stop_id), COALESCE(sa.lat, 0), COALESCE(sa.lon, 0),
		      ` + boardTimeExpr + `,
		      b.stop_id, COALESCE(sb.name, b.stop_id), COALESCE(NULLIF(sb.parent_station, ''), b.stop_id), COALESCE(sb.lat, 0), COALESCE(sb.lon, 0),
		      ` + alightTimeExpr + `,
		      b.stop_sequence - a.stop_sequence
		    FROM stop_times ` + anchor + `
		    JOIN trips tr ON tr.trip_id = ` + anchor + `.trip_id
		    JOIN routes r ON r.route_id = tr.route_id
		    JOIN stop_times ` + other + ` ON ` + other + `.trip_id = ` + anchor + `.trip_id AND ` + cmp + `
		    LEFT JOIN stops sa ON sa.stop_id = a.stop_id
		    LEFT JOIN stops sb ON sb.stop_id = b.stop_id`

	var qb strings.Builder
	qb.WriteString("WITH active(service_id) AS (\n\t\t    ")
	qb.WriteString(activeCTE)
	qb.WriteString("\n\t\t  )\n\t\t  ")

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

// railLegsQueryWithPlatforms executes railLegsQuery using pre-expanded platform
// stop IDs so callers that already expanded platforms do not query stops twice.
func (t *rtTimetable) railLegsQueryWithPlatforms(ctx context.Context, agency string, ids []string, leaving bool, from, to int64) ([]railLeg, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var movSnap *movSnapshot
	if agency == gencatBusAgencyID || strings.HasPrefix(agency, "moventis") {
		if p := movLive.Load(); p != nil {
			if snap := p.snap.Load(); snap != nil && snap.Static != nil {
				movSnap = snap
			}
		}
	}
	type movLegKey struct {
		line, boardStop, alightStop string
	}
	var movAllowedCache map[movLegKey]bool
	if movSnap != nil {
		movAllowedCache = make(map[movLegKey]bool, 64)
	}
	seen := make(map[string]struct{}, len(ids))
	uniq := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			uniq = append(uniq, id)
		}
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
	queryDay := func(day time.Time, activeCTE string, activeArgs []any) ([]railLeg, error) {
		date := day.Format("20060102")
		ref, err := gtfsServiceDayRef(date)
		if err != nil {
			return nil, err
		}
		lo, hi := from-ref.Unix(), to-ref.Unix()
		q, args := buildRailLegsSQL(activeCTE, activeArgs, ids, leaving, lo, hi)
		railLegsSQLQueryCount.Add(1)
		rows, err := t.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		var out []railLeg
		for rows.Next() {
			var l railLeg
			var bsec, asec sql.NullInt64
			if err := rows.Scan(&l.Trip, &l.Line, &l.Headsign, &l.Dir,
				&l.BoardStop, &l.BoardName, &l.BoardKey, &l.BoardLat, &l.BoardLon, &bsec,
				&l.AlightStop, &l.AlightName, &l.AlightKey, &l.AlightLat, &l.AlightLon, &asec, &l.Stops); err != nil {
				rows.Close()
				return nil, err
			}
			if !bsec.Valid || !asec.Valid {
				continue
			}
			if movSnap != nil {
				key := movLegKey{line: l.Line, boardStop: l.BoardStop, alightStop: l.AlightStop}
				allowed, ok := movAllowedCache[key]
				if !ok {
					allowed = movLegAllowedInSnapshot(movSnap, l.Line, l.BoardLat, l.BoardLon, l.AlightLat, l.AlightLon)
					movAllowedCache[key] = allowed
				}
				if !allowed {
					continue
				}
			}
			l.Agency = agency
			l.BoardKey, l.AlightKey = agency+":"+l.BoardKey, agency+":"+l.AlightKey
			l.Board, l.Alight = ref.Unix()+bsec.Int64, ref.Unix()+asec.Int64
			out = append(out, l)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		return out, nil
	}

	// Pass 1: strict active calendar + calendar_dates on each queried service day.
	var out []railLeg
	for _, back := range days {
		day := serviceDay(back)
		date := day.Format("20060102")
		col := gtfsWeekdayColumn[day.Weekday()]
		dayLegs, err := queryDay(day, standardActiveCTE(col), []any{date, date, date, date})
		if err != nil {
			return nil, err
		}
		out = append(out, dayLegs...)
	}
	if len(out) > 0 {
		return out, nil
	}

	h := t.feedHorizon(ctx)
	endDate := h.scheduleEndDate()

	// Pass 2: horizon-gated fallback for expired static calendar.txt feeds
	// (weekday bitmask without start_date/end_date bounds).
	if h.CalendarEndDate != "" {
		var fb []railLeg
		var ferr error
		for _, back := range days {
			day := serviceDay(back)
			if _, status := classifyGtfsFeedHorizon(endDate, day, gtfsExpiringSoonDays); status != "expired" {
				continue
			}
			col := gtfsWeekdayColumn[day.Weekday()]
			dayLegs, err := queryDay(day, `SELECT service_id FROM calendar WHERE `+col+` = 1`, nil)
			if err != nil {
				ferr = err
				break
			}
			fb = append(fb, dayLegs...)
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
		cte := standardActiveCTE(gtfsWeekdayColumn[day.Weekday()])
		for _, repDate := range candidates {
			dayLegs, err := queryDay(day, cte, []any{repDate, repDate, repDate, repDate})
			if err != nil {
				log.Printf("[RailPlan] calendar_dates fallback pass failed for %s (%s): %v", agency, repDate, err)
				if ctx.Err() != nil {
					break
				}
				continue
			}
			if len(dayLegs) > 0 {
				fb3 = append(fb3, dayLegs...)
				break
			}
		}
	}
	if len(fb3) > 0 {
		return fb3, nil
	}
	return nil, nil
}

func repeatStopArgs(stops []string) (string, []any) {
	marks := strings.TrimSuffix(strings.Repeat("?,", len(stops)), ",")
	args := make([]any, 0, len(stops)*3)
	for range 3 {
		for _, s := range stops {
			args = append(args, s)
		}
	}
	return marks, args
}

// stationPlatforms expands stop ids to every platform of their parent station.
func (t *rtTimetable) stationPlatforms(ctx context.Context, stops []string) ([]string, error) {
	if len(stops) == 0 {
		return nil, nil
	}
	marks, args := repeatStopArgs(stops)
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
	marks, args := repeatStopArgs(uniq)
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

// railEndsFor resolves one end of the journey to stations/stops: confident
// named matches across operators when there is no point (so hubs like
// "Plaça Catalunya" match Rodalies + FGC + TMB Metro together), else the
// nearest stops per operator within railEndpointNearM via the O(1) spatial grid.
func railEndsFor(name string, lat, lon float64, hasPoint bool, maxWalk float64) map[string]railEnd {
	ends := map[string]railEnd{}
	if !hasPoint {
		hits := searchOperatorStops(railPlanOperators(), name, 8)
		if len(hits) == 0 {
			return ends
		}
		fq := foldStationName(name)
		seenAg := map[string]bool{}
		for _, raw := range hits {
			h, _ := raw.(*Obj)
			if h == nil {
				continue
			}
			fn := foldStationName(h.Str("stopName"))
			if fn != fq && !strings.HasPrefix(fn, fq) && !strings.HasSuffix(fn, fq) {
				continue
			}
			ag, id := h.Str("agencyId"), h.Str("stopId")
			if seenAg[ag] {
				continue
			}
			seenAg[ag] = true
			ends[ag+"\x00"+id] = railEnd{Agency: ag, StopID: id, Name: h.Str("stopName"), Lat: h.Num("lat"), Lon: h.Num("lon")}
			if len(seenAg) >= 5 {
				break
			}
		}
		return ends
	}
	limit := math.Min(railEndpointNearM, maxWalk)
	snap := getCatalogSearchSnapshot()
	minCLat, maxCLat, minCLon, maxCLon := spatialGridBounds(lat, lon, limit)

	allowed := map[string]bool{}
	for _, info := range railPlanOperators() {
		allowed[info.ID] = true
	}
	type nearEnd struct {
		end       railEnd
		lineCount int
	}
	byOp := map[string][]nearEnd{}
	seenStop := map[string]bool{}
	for cLat := minCLat; cLat <= maxCLat; cLat++ {
		for cLon := minCLon; cLon <= maxCLon; cLon++ {
			for _, st := range snap.spatialMap[[2]int{cLat, cLon}] {
				if !allowed[st.agency.ID] {
					continue
				}
				k := st.agency.ID + "\x00" + st.stopID
				if seenStop[k] {
					continue
				}
				seenStop[k] = true
				m := distM(lat, lon, st.lat, st.lon)
				if m > limit {
					continue
				}
				byOp[st.agency.ID] = append(byOp[st.agency.ID], nearEnd{
					end: railEnd{
						Agency: st.agency.ID, StopID: st.stopID, Name: st.name,
						Lat: st.lat, Lon: st.lon,
						PointLat: lat, PointLon: lon, PointName: name,
						WalkM: math.Round(m),
					},
					lineCount: len(st.lines),
				})
			}
		}
	}
	type opPick struct {
		agency  string
		minWalk float64
		rank    int
		list    []nearEnd
	}
	var picks []opPick
	for ag, near := range byOp {
		sort.Slice(near, func(i, j int) bool {
			if near[i].end.WalkM != near[j].end.WalkM {
				return near[i].end.WalkM < near[j].end.WalkM
			}
			if near[i].lineCount != near[j].lineCount {
				return near[i].lineCount > near[j].lineCount
			}
			return near[i].end.StopID < near[j].end.StopID
		})
		r := 3
		switch ag {
		case "renfe_rodalies", "fgc":
			r = 0
		case tmbAgencyID:
			r = 1
		case tramTbxAgencyID, tramTbsAgencyID:
			r = 2
		}
		picks = append(picks, opPick{agency: ag, minWalk: near[0].end.WalkM, rank: r, list: near})
	}
	sort.Slice(picks, func(i, j int) bool {
		if picks[i].rank != picks[j].rank {
			return picks[i].rank < picks[j].rank
		}
		return picks[i].minWalk < picks[j].minWalk
	})
	if len(picks) > 6 {
		picks = picks[:6]
	}
	for _, pk := range picks {
		perOp := railEndpointPerOp
		if pk.rank >= 3 {
			perOp = 2 // keep bus endpoints lean so SQLite queries stay fast
		}
		bestHubIdx := -1
		for i, ne := range pk.list {
			if i < perOp {
				ends[ne.end.Agency+"\x00"+ne.end.StopID] = ne.end
			} else if ne.lineCount > 1 && (bestHubIdx < 0 || ne.lineCount > pk.list[bestHubIdx].lineCount) {
				bestHubIdx = i
			}
		}
		// Always include the busiest hub stop within walking range (e.g. a town's
		// central bus station with 10+ regional lines) even if smaller local stops
		// are slightly closer to the clicked point.
		if bestHubIdx >= 0 {
			hub := pk.list[bestHubIdx].end
			ends[hub.Agency+"\x00"+hub.StopID] = hub
		}
	}
	return ends
}

// railQueryGroup coordinates bounded-concurrency GTFS SQLite queries with
// first-error cancellation and panic recovery.
type railQueryGroup struct {
	ctx    context.Context
	cancel context.CancelFunc
	label  string
	sem    chan struct{}
	wg     sync.WaitGroup
	errMu  sync.Mutex
	err    error
}

func newRailQueryGroup(parent context.Context, label string) *railQueryGroup {
	ctx, cancel := context.WithCancel(parent)
	return &railQueryGroup{
		ctx:    ctx,
		cancel: cancel,
		label:  label,
		sem:    make(chan struct{}, railPlanMaxConcurrency),
	}
}

func (g *railQueryGroup) recordErr(err error) {
	g.errMu.Lock()
	if g.err == nil {
		g.err = err
		g.cancel()
	}
	g.errMu.Unlock()
}

func (g *railQueryGroup) spawn(fn func()) bool {
	select {
	case g.sem <- struct{}{}:
	case <-g.ctx.Done():
		return false
	}
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		defer func() { <-g.sem }()
		if recoverRun(g.label, fn) {
			g.recordErr(errRecoveredPanic)
		}
	}()
	return true
}

func (g *railQueryGroup) wait(parent context.Context) error {
	g.wg.Wait()
	g.cancel()
	if g.err == nil && parent.Err() != nil {
		g.err = parent.Err()
	}
	return g.err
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
	maxWalk := orF(jsNumber(args.Get("maxWalkingDistance")), 2000)
	depNum := jsNumber(args.Get("departUnix"))
	depart := time.Now().Unix()
	if isFinite(depNum) && depNum > 0 {
		depart = int64(depNum)
	}
	preference := jsString(or(args.Get("preference"), "fastest"))
	end := func(key string) map[string]railEnd {
		o := args.ObjAt(key)
		if o == nil {
			return nil
		}
		lat, lon := jsNumber(o.Get("lat")), jsNumber(o.Get("lon"))
		hasPoint := isFinite(lat) && isFinite(lon) && truthy(o.Get("hasPoint"))
		// Coordinates the visitor sent win; then the text as typed, when it
		// names a station; then the point the street geocoder found.
		if !truthy(o.Get("explicitPoint")) {
			if named := railEndsFor(o.Str("typed"), 0, 0, false, maxWalk); len(named) > 0 {
				return named
			}
		}
		if !hasPoint {
			return nil
		}
		return railEndsFor(o.Str("name"), lat, lon, true, maxWalk)
	}
	origins, dests := end("from"), end("to")
	if len(origins) == 0 || len(dests) == 0 {
		return O("itineraries", []any{}, "originFound", len(origins) > 0, "destFound", len(dests) > 0), nil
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
		if inMataro {
			minM = railPlanMinTripM // let Mataró's urban bus graph handle short intra-Mataró trips
		}
		if tripM < minM {
			return O("itineraries", []any{}), nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, railPlanQueryTimeout)
	defer cancel()

	originsByAg, originAgencies := railEndsByAgency(origins)
	destsByAg, destAgencies := railEndsByAgency(dests)

	var expOrigins, expDests map[string]railEnd
	var originPlatforms, destPlatforms map[string][]string
	runPlan := func(leaveWin, arriveWin int64) ([]railItin, error) {
		var first, second []railLeg
		var queryErr error
		// Run read-only GTFS SQLite queries outside the worker World lock so
		// heavy planner queries cannot stall SIRI polling or PING heartbeats.
		runQueries := func() {
			qg := newRailQueryGroup(ctx, "RailPlan:query")
			needOriginExp := expOrigins == nil
			needDestExp := expDests == nil
			firstByIdx := make([][]railLeg, len(originAgencies))
			secondByIdx := make([][]railLeg, len(destAgencies))
			originGroupsByIdx := make([]map[string][]string, len(originAgencies))
			destGroupsByIdx := make([]map[string][]string, len(destAgencies))
			originPlatsByIdx := make([][]string, len(originAgencies))
			destPlatsByIdx := make([][]string, len(destAgencies))
			originHasPlats := make([]bool, len(originAgencies))
			destHasPlats := make([]bool, len(destAgencies))

			for i, agency := range originAgencies {
				idx, ag := i, agency
				stops := originsByAg[ag]
				cachedPlats, hasCached := originPlatforms[ag]
				if !qg.spawn(func() {
					tt, err := k.railTT.get(ag)
					if err != nil {
						return
					}
					ids := cachedPlats
					if !hasCached {
						groups, err := tt.stationPlatformGroups(qg.ctx, stops)
						if err != nil {
							qg.recordErr(err)
							return
						}
						originGroupsByIdx[idx] = groups
						ids = flattenPlatformGroups(groups)
						originPlatsByIdx[idx] = ids
						originHasPlats[idx] = true
					}
					ls, err := tt.railLegsQueryWithPlatforms(qg.ctx, ag, ids, true, depart, depart+leaveWin)
					if err != nil {
						qg.recordErr(err)
						return
					}
					firstByIdx[idx] = ls
				}) {
					break
				}
			}
			if preference != "direct_only" || needDestExp {
				for i, agency := range destAgencies {
					idx, ag := i, agency
					stops := destsByAg[ag]
					cachedPlats, hasCached := destPlatforms[ag]
					if !qg.spawn(func() {
						tt, err := k.railTT.get(ag)
						if err != nil {
							return
						}
						ids := cachedPlats
						if !hasCached {
							groups, err := tt.stationPlatformGroups(qg.ctx, stops)
							if err != nil {
								if preference != "direct_only" || qg.ctx.Err() != nil {
									qg.recordErr(err)
								}
								return
							}
							destGroupsByIdx[idx] = groups
							ids = flattenPlatformGroups(groups)
							destPlatsByIdx[idx] = ids
							destHasPlats[idx] = true
						}
						if preference == "direct_only" {
							return
						}
						ls, err := tt.railLegsQueryWithPlatforms(qg.ctx, ag, ids, false, depart, depart+arriveWin)
						if err != nil {
							qg.recordErr(err)
							return
						}
						secondByIdx[idx] = ls
					}) {
						break
					}
				}
			}

			queryErr = qg.wait(ctx)
			if queryErr != nil {
				return
			}
			for _, ls := range firstByIdx {
				first = append(first, ls...)
			}
			for _, ls := range secondByIdx {
				second = append(second, ls...)
			}
			if needOriginExp {
				expOrigins, originPlatforms = collectAgencyPlatforms(origins, originAgencies, originGroupsByIdx, originPlatsByIdx, originHasPlats)
			}
			if needDestExp {
				expDests, destPlatforms = collectAgencyPlatforms(dests, destAgencies, destGroupsByIdx, destPlatsByIdx, destHasPlats)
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
		first = applyLiveRailDelays(first)
		second = applyLiveRailDelays(second)
		itins := combineRailLegs(first, second, expOrigins, expDests, depart, speed)
		if len(itins) == 0 && preference != "direct_only" && len(first) > 0 && len(second) > 0 && ctx.Err() == nil {
			bridgeByAgency := bridgeStopsForSecond(second)
			if len(bridgeByAgency) > 0 {
				minFirstAlight := first[0].alightAt()
				for _, f := range first[1:] {
					minFirstAlight = min(minFirstAlight, f.alightAt())
				}
				maxSecondBoard := second[0].boardAt()
				for _, s := range second[1:] {
					maxSecondBoard = max(maxSecondBoard, s.boardAt())
				}
				if minFirstAlight < maxSecondBoard {
					var middle []railLeg
					var midErr error
					runMid := func() {
						mg := newRailQueryGroup(ctx, "RailPlan:midQuery")
						midAgencies := sortedMapKeys(bridgeByAgency)
						midByIdx := make([][]railLeg, len(midAgencies))
						for i, agency := range midAgencies {
							idx, ag := i, agency
							stops := bridgeByAgency[ag]
							if !mg.spawn(func() {
								tt, err := k.railTT.get(ag)
								if err != nil {
									return
								}
								ls, err := tt.railLegsQuery(mg.ctx, ag, stops, false, minFirstAlight, maxSecondBoard)
								if err != nil {
									mg.recordErr(err)
									return
								}
								midByIdx[idx] = ls
							}) {
								break
							}
						}
						midErr = mg.wait(ctx)
						if midErr != nil {
							return
						}
						for _, ls := range midByIdx {
							middle = append(middle, ls...)
						}
					}
					if k.w != nil {
						k.w.await(runMid)
					} else {
						runMid()
					}
					if midErr == nil && len(middle) > 0 {
						middle = applyLiveRailDelays(middle)
						itins = combineRailLegs3(first, middle, second, expOrigins, expDests, depart, speed)
					}
				}
			}
		}
		return itins, nil
	}

	itins, queryErr := runPlan(railPlanLeaveWindow, railPlanArriveWindow)
	if queryErr != nil {
		return nil, queryErr
	}
	if len(itins) == 0 && ctx.Err() == nil {
		if ext, err := runPlan(railPlanExtLeaveWindow, railPlanExtArriveWindow); err == nil && len(ext) > 0 {
			itins = ext
		}
	}
	list := make([]any, 0, len(itins))
	for _, it := range itins {
		list = append(list, railItinJSON(it, depart, speed))
	}
	return O("itineraries", list, "originFound", true, "destFound", true), nil
}

// expandRailEnds keys each end by every platform of its station, since the
// legs name the platform a train calls at. Candidate stops are grouped by
// agency and expanded with one batched stationPlatformGroups query per agency
// in parallel.
func (k *Worker) expandRailEnds(ctx context.Context, m map[string]railEnd) map[string]railEnd {
	if len(m) == 0 {
		return map[string]railEnd{}
	}
	byAg, agencies := railEndsByAgency(m)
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
