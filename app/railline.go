package main

// The single-line view for Rodalies and FGC lines (GUI scalability phase 2,
// bit 4 of docs/catalonia-review/REPORT.md). A rail line is addressed as
// "<agency>:<code>" ("fgc:L6", "renfe_rodalies:R2S"): FGC's L6, L7 and L8
// would otherwise collide with Mataró's lines 6, 7 and 8, which the
// registry also accepts as "L6".
//
// Everything is read from immutable snapshots the GTFS-RT pollers publish
// (rtCatalog for the line profiles, rtLivePollers for the trains): no World
// lock is needed for the data, no SQLite and no upstream request.

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"
)

// railLineRef resolves "<agency>:<code>" to the operator and the line's
// catalog code (matched case-insensitively). ok is false for anything else,
// including Mataró ids, which keep their own resolution.
func railLineRef(lineID any) (info operatorInfo, op *rtCatalogOp, code string, ok bool) {
	s, isStr := lineID.(string)
	if !isStr {
		return
	}
	i := strings.IndexByte(s, ':')
	if i <= 0 || i == len(s)-1 || len(s) > 64 {
		return
	}
	agency, want := strings.ToLower(s[:i]), s[i+1:]
	for _, o := range lineOperators() {
		if o.ID != agency {
			continue
		}
		v, found := rtCatalog.Load(o.ID)
		if !found {
			return
		}
		c := v.(*rtCatalogOp)
		for _, r := range c.Lines {
			if strings.EqualFold(r.Code, want) {
				return o, c, r.Code, true
			}
		}
		// Fallback for legacy gencat_bus:<riderCode> bookmarks/URLs when a
		// single unique route matches that display code.
		if o.ID == gencatBusAgencyID {
			var matchCode string
			matches := 0
			for _, r := range c.Lines {
				if strings.EqualFold(r.displayCode(), want) || strings.EqualFold(r.sourceCode(), want) {
					matchCode = r.Code
					matches++
				}
			}
			if matches == 1 {
				return o, c, matchCode, true
			}
		}
		return
	}
	return
}

// railLineDetails is the /api/line/:lineId body for a rail line, in the
// shape the single-line view reads for a Mataró line (app/tracker.go,
// precompileStaticRoutes), plus what a rail line needs said about its data.
// direction is "0", "1" or "both" (anything else is "0").
func railLineDetails(info operatorInfo, op *rtCatalogOp, code, direction string, feeds []trainFeed, now time.Time) *Obj {
	var route rtRoute
	for _, r := range op.Lines {
		if r.Code == code {
			route = r
			break
		}
	}
	var prof *rtLineProfile
	if op.Profiles != nil {
		prof = op.Profiles[code]
	}
	ref := info.ID + ":" + code
	color := any(nil)
	if route.Color != "" {
		color = route.Color
	}
	ink := any(nil)
	if route.TextColor != "" {
		ink = route.TextColor
	}

	isBoth := direction == "both"
	if !isBoth && direction != "1" {
		direction = "0"
	}

	var dirs []rtLineDirection
	if prof != nil {
		dirs = prof.Directions
	}
	stopsJSON := func(d rtLineDirection) []any {
		out := make([]any, 0, len(d.Stops))
		for i, st := range d.Stops {
			stObj := O(
				"id", st.ID, "seq", float64(i+1), "name", st.Name,
				"lat", st.Lat, "lon", st.Lon, "code", or(strOrNil(st.StopCode), st.ID), "zone", strOrNil(st.Zone), "color", color,
			)
			if st.SubeBaja > 0 {
				stObj.Set("subeBaja", float64(st.SubeBaja))
				if st.SubeBaja == movSubeBajaBoardOnly {
					stObj.Set("boardOnly", true)
				} else if st.SubeBaja == movSubeBajaAlightOnly {
					stObj.Set("alightOnly", true)
				}
			}
			out = append(out, stObj)
		}
		return out
	}
	dirName := func(d rtLineDirection) string {
		if d.Headsign == "" {
			return "Sentit " + numToString(float64(d.DirectionID))
		}
		return "Cap a " + d.Headsign
	}

	directions := []any{}
	allDirections := []any{}
	var dir0Stops []any
	for i, d := range dirs {
		id := numToString(float64(d.DirectionID))
		dirObj := O(
			"dirId", id, "routeId", nil, "name", dirName(d), "stopsCount", float64(len(d.Stops)),
		)
		if d.FirstService != "" {
			dirObj.Set("firstService", d.FirstService)
		}
		if d.LastService != "" {
			dirObj.Set("lastService", d.LastService)
		}
		directions = append(directions, dirObj)
		if isBoth {
			ds := stopsJSON(d)
			if i == 0 {
				dir0Stops = ds
			}
			allDirections = append(allDirections, O(
				"dirId", id, "name", dirName(d), "stops", ds,
			))
		}
	}

	// The selected direction: the one asked for, else the first there is.
	var sel *rtLineDirection
	for i := range dirs {
		if !isBoth && numToString(float64(dirs[i].DirectionID)) == direction {
			sel = &dirs[i]
		}
	}
	if sel == nil && len(dirs) > 0 {
		sel = &dirs[0]
		if !isBoth {
			direction = numToString(float64(sel.DirectionID))
		}
	}
	stops := []any{}
	var coords [][2]float64
	directionName := any("Ambdós sentits")
	fromStops, byRoad := false, false
	if sel != nil {
		if isBoth && dir0Stops != nil {
			stops = dir0Stops
		} else {
			stops = stopsJSON(*sel)
		}
		coords, fromStops, byRoad = sel.path(), sel.GeometryFromStops, sel.GeometryByRoad
		if !isBoth {
			directionName = dirName(*sel)
		}
	}
	var secCoords, secStops any = nil, nil
	if isBoth && len(dirs) > 1 {
		secCoords = dirs[1].path()
		if len(allDirections) < 2 {
			secStops = stopsJSON(dirs[1])
		}
		fromStops, byRoad = fromStops || dirs[1].GeometryFromStops, byRoad || dirs[1].GeometryByRoad
	}
	geometrySource := "gtfs_shape"
	if fromStops {
		geometrySource = "gtfs_stops"
		if byRoad {
			geometrySource = "roads"
			if info.ID == renfeLDAgencyID {
				geometrySource = "rails"
			}
		}
	}

	headsign := map[int]string{}
	for _, d := range dirs {
		headsign[d.DirectionID] = d.Headsign
	}
	buses, stale := railLineTrains(info, code, ref, direction, headsign, feeds, now)
	prov := operatorProvenanceFor(info)
	source := prov.RailPositionSource
	if isTramAgency(info.ID) && len(buses) > 0 {
		source = buses[0].(*Obj).Str("positionSource") // the predictions stand in for the GPS
	}
	var turnaround any
	switch info.ID {
	case movAgencyID:
		// Moventis: estimated from its stop predictions, or AMB real GPS for a
		// Casas line while AMB has it live (movLineBusesAndTurnaround overlays it
		// and reuses the same single-line vehicles for any empty-direction hint).
		var th *Obj
		buses, th = movLineBusesAndTurnaround(code, direction, now)
		stale, source = 0, "moventis_predictions"
		if anyMeasured(buses) {
			source = "moventis_predictions+amb_gps"
		}
		if len(buses) == 0 && !isBoth && th != nil {
			turnaround = th
		}
	case sagalesAgencyID:
		// Sagalés: real GPS vehicles from sagales.com (unofficial).
		buses, stale = sagalesLineBuses(code, direction, now)
		source = "sagales_gps_unofficial"
	case ambAgencyID:
		// AMB Bus Metropolità: live GPS from AMB's vehicles feed.
		if ambBuses, ambStale := ambLineBuses(info.ID, code, direction, now); len(ambBuses) > 0 || ambVehLive.Load() != nil {
			buses, stale = ambBuses, ambStale
			source = "amb_gps_unofficial"
		}
	case gencatBusAgencyID:
		// Generalitat interurban lines: Girona appbus predictions for the 5 TEISA
		// Girona/Salt urban lines, live AMB GPS only when active buses match this
		// route, Monbus' own predictions, and timetable-only otherwise.
		if isGironaAppBusLine(info.ID, code) && gironaEnabled() {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			buses = gironaBusLineBuses(ctx, info.ID, op, code, direction, now)
			cancel()
			stale = 0
			source = "girona_bus_predictions"
		} else if ambBuses, ambStale := ambLineBuses(info.ID, code, direction, now); len(ambBuses) > 0 {
			buses, stale = ambBuses, ambStale
			source = "amb_gps_unofficial"
		} else if monbusLive.Load() != nil && isMonbusSubAgency(route.SubAgency) {
			buses, stale = monbusLineBuses(op, code, direction, now), 0
			source = monbusSourceName
		} else {
			buses, stale = []any{}, 0
			source = "timetable"
		}
	case atmUrbanAgencyID:
		// Calafell: real GPS from HIFE's website (unofficial).
		if gps, ok := hifeLineBuses(op, info.ID, code, direction, now); ok {
			buses, stale = gps, 0
			source = hifeSourceName
		} else if ambBuses, ambStale := ambLineBuses(info.ID, code, direction, now); len(ambBuses) > 0 {
			// Soler i Sauret's motorway lines, which the AMB follows.
			buses, stale = ambBuses, ambStale
			source = "amb_gps_unofficial"
		} else if monbusLive.Load() != nil && code == monbusTownLines["Urbà Abrera"] {
			buses, stale = monbusLineBuses(op, code, direction, now), 0
			source = monbusSourceName
		}
	case movSarfaAgencyID, movCostaAgencyID, movTccAgencyID, movSarbusAgencyID, movVallesAgencyID:
		// Moventis Sarfa / Costa / TCC / Sarbus / Vallès: non-live Sarbus routes (TAD,
		// Valldoreix) stay on static GTFS schedules; otherwise prefer AMB real
		// GPS if present, else estimate positions from live moventis.es
		// hub/stop predictions.
		if info.ID == movSarbusAgencyID && isMovSarbusNonLiveRoute(code, prof) {
			buses, stale = []any{}, 0
			source = "gtfs_schedule"
		} else if ambBuses, ambStale := ambLineBuses(info.ID, code, direction, now); len(ambBuses) > 0 {
			buses, stale = ambBuses, ambStale
			source = "amb_gps_unofficial"
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			buses = movNapBusLineBuses(ctx, info.ID, op, code, direction, now)
			cancel()
			stale = 0
			source = info.ID + "_predictions"
		}
	case tmbAgencyID:
		// TMB city buses have no GPS feed: positions are estimated from the
		// predictions of T-mobilitat's open data or, for a line it lacks, from
		// sampled iTransit stop predictions (20 s cache).
		if tmobBuses, ok := tmobLineBuses(op, code, direction, now); ok {
			buses, stale = tmobBuses, 0
			source = "tmb_bus_predictions"
		} else if !tmbIsMetroCode(code) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			buses = tmbBusLineBuses(ctx, op, code, direction, now)
			cancel()
			stale = 0
			source = "tmb_bus_predictions"
		}
	case gironaAgencyID:
		// TMG Girona city buses: estimate positions along the opened line from
		// sampled appbus live predictions (unofficial, 20 s cache).
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		buses = gironaBusLineBuses(ctx, info.ID, op, code, direction, now)
		cancel()
		stale = 0
		source = "girona_bus_predictions"
	case movLleidaAgencyID:
		// Autobusos de Lleida (Moventis): estimate positions from hub/stop live
		// predictions on moventis.es (unofficial, 60 s cache).
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		buses = lleidaBusLineBuses(ctx, op, code, direction, now)
		cancel()
		stale = 0
		source = "moventis_lleida_predictions"
	case rubibusAgencyID:
		// Rubíbus: real GPS from the operator's website (unofficial).
		if rubibusLive.Load() != nil {
			buses, stale = rubibusLineBuses(op, code, direction, now), 0
			source = rubibusSourceName
		}
	case reusAgencyID:
		// Reus Transport: estimate positions from sampled rtp.amersam.net live
		// stop ETAs (unofficial, 25 s cache).
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		buses = reusBusLineBuses(ctx, op, code, direction, now)
		cancel()
		stale = 0
		source = "reus_bus_predictions"
	}

	disp := route.displayCode()
	if disp == "" {
		disp = code
	}
	name := route.Name
	if name == "" {
		name = disp
	}
	attribution := railAttribution(info.ID)
	subLabel := catalogSubOperatorLabel(info, route.SubAgency, code)
	switch {
	case source == "girona_bus_predictions":
		// TMG Girona and the 5 TEISA lines under gencat_bus.
		attribution = gironaAttribution
	case info.ID == gencatBusAgencyID:
		attribution = gencatBusLineAttribution(route.SubAgency)
	case info.ID == atmUrbanAgencyID && subLabel != "":
		if base, ok := attribution.(string); ok && base != "" {
			attribution = subLabel + " · " + base
		}
	}
	details := O(
		"lineId", ref,
		"id", ref,
		"code", disp,
		"name", name,
		"color", color,
		"textColor", ink,
		"agency", lineCompany(info, route),
		"agencyId", info.ID,
		"group", info.ID,
		"mode", catalogLineModeLabel(info, disp),
		"direction", direction,
		"directionName", directionName,
		"directions", directions,
		"totalStops", float64(len(stops)),
		"stops", stops,
		"coords", coords,
		// "gtfs_stops": straight segments between stations, because the
		// operator publishes no track shape for this line. "roads": the
		// likely road between the stops instead (roadshapes.go).
		"geometrySource", geometrySource,
		"geometryEstimated", fromStops,
		"secondaryCoords", secCoords,
		"secondaryStops", secStops,
		"secondaryColor", color,
		"allDirections", allDirections,
		"activeBuses", buses,
		"turnaround", turnaround,
		"isOnDemandService", prof != nil && prof.IsOnDemandService,
		"delayStats", nil,
		"railData", O(
			"source", source,
			"attribution", attribution,
			"positionsEstimated", railLinePositionsEstimated(info, code, prof, source, buses),
			"stopsFrom", "longest_trip",
			"staleAfterSec", trainStaleAfter(info.ID),
			"staleTrains", float64(stale),
			"liveFeed", feeds != nil && source != "timetable",
			"profileAvailable", prof != nil,
		),
	)
	if subLabel != "" {
		details.Set("subAgency", subLabel)
	}
	for _, f := range feeds {
		if f.info.ID == info.ID && len(buses) == 0 && f.snap.feedDown(info.ID, now) {
			details.Get("railData").(*Obj).Set("feedDown", true) // no trains seen is not "no trains"
		}
	}
	return details
}

func railLinePositionsEstimated(info operatorInfo, code string, prof *rtLineProfile, source string, buses []any) bool {
	if source == "gtfs_schedule" {
		return false
	}
	if source == "girona_bus_predictions" || source == feedTramPredicted || source == monbusSourceName {
		return true
	}
	if info.ID == movSarbusAgencyID && isMovSarbusNonLiveRoute(code, prof) {
		return false
	}
	prov := operatorProvenanceFor(info)
	if prov.Positions != catalogPositionsEstimated {
		return false
	}
	if (info.ID == movAgencyID || isMovNapLiveAgency(info.ID)) && anyMeasured(buses) {
		return false
	}
	return true
}

// railLineTrains is the line's trains for the view, built on trainJSON so
// they carry the same honesty fields as /api/trains. Trains whose position
// has gone stale are left out of the map and only counted: a train the
// operator stopped reporting must not sit on the line as if it were live.
// A train of unknown direction is only shown with both directions.
func railLineTrains(info operatorInfo, code, ref, direction string, headsign map[int]string, feeds []trainFeed, now time.Time) (buses []any, stale int) {
	buses = []any{}
	for _, f := range feeds {
		if f.info.ID != info.ID || f.snap == nil {
			continue
		}
		for i := range f.snap.Vehicles {
			v := &f.snap.Vehicles[i]
			if !strings.EqualFold(v.LineCode, code) {
				continue
			}
			dir := ""
			if v.DirectionID >= 0 {
				dir = numToString(float64(v.DirectionID))
			}
			if direction != "both" && dir != direction {
				continue
			}
			t := trainJSON(info, f.snap, v, now)
			if t.Get("stale") == true {
				stale++
				continue
			}
			t.Set("lineId", ref)
			t.Set("direction", strOrNil(dir))
			dest := v.headsign // a train can end before the line does
			if dest == "" && v.DirectionID >= 0 {
				dest = headsign[v.DirectionID]
			}
			t.Set("destination", strOrNil(dest))
			t.Set("toStop", strOrNil(v.StopName))
			if f.snap.RenfeMap != nil {
				if isNullish(t.Get("currentStatus")) {
					if st := renfeMapStatusFor(f.snap.RenfeMap, v.TripID, v.Label, now); st != "" {
						t.Set("currentStatus", st)
					}
				}
				if isNullish(t.Get("delayMins")) {
					if dm, ok := renfeMapDelayFor(f.snap.RenfeMap, v.TripID, v.Label, now); ok {
						t.Set("delayMins", dm)
						t.Set("delaySource", renfeMapSourceTag)
					}
				}
			}
			t.Set("delayMinutes", t.Get("delayMins"))
			status, badge := railDelayLabel(t.Get("delayMins"), t.Get("delayDiscarded") == true)
			t.Set("delayStatus", status)
			t.Set("delayBadgeText", badge)
			t.Set("delayFormatted", badge)
			t.Set("isGhostVehicle", false)
			t.Set("agency", info.Name)
			t.Set("attribution", trainAttribution[info.ID])
			buses = append(buses, t)
		}
		if len(buses) == 0 && info.ID == "renfe_rodalies" && f.snap.RenfeMap != nil {
			if fb := renfeMapFallbackBuses(f.snap.RenfeMap, info, code, ref, now); len(fb) > 0 {
				buses = append(buses, fb...)
			}
		}
	}
	return buses, stale
}

// railDelayLabel is a train's delay status and label for the line view,
// with rail's punctuality rule (on time up to 5 min late). A missing delay
// is said to be missing, never shown as on time.
func railDelayLabel(mins any, discarded bool) (status, label string) {
	m, ok := mins.(float64)
	switch {
	case discarded:
		return "unknown", "Previsió no fiable"
	case !ok:
		return "unknown", "Sense dada de retard"
	case m > 5:
		return "delayed", "+" + numToString(m) + " min"
	case m < -1:
		return "early", "−" + numToString(-m) + " min"
	case m == 0:
		return "on_time", "A l'hora"
	case m > 0:
		return "on_time", "+" + numToString(m) + " min"
	default:
		return "on_time", "−" + numToString(-m) + " min"
	}
}

// busDelayLabel classifies a live bus delay using the 3-minute bus on-time
// threshold (matching /dades bus scoring) instead of the 5-minute rail rule.
func busDelayLabel(m float64) (status, badge string) {
	switch {
	case m > 3:
		return "delayed", "+" + numToString(m) + " min"
	case m < -1:
		return "early", "−" + numToString(-m) + " min"
	case m == 0:
		return "on_time", "A l'hora"
	case m > 0:
		return "on_time", "+" + numToString(m) + " min"
	default:
		return "on_time", "−" + numToString(-m) + " min"
	}
}

func busDelayLabelAny(delayMins any) (status, badge string) {
	if delayMins == nil {
		return "unknown", "Sense dada de retard"
	}
	return busDelayLabel(jsNumber(delayMins))
}

// findNearestProfileStop returns the stop in prof closest to stop within maxKm.
func findNearestProfileStop(prof *rtLineProfile, stop rtLineStop, maxKm float64) (rtLineStop, bool) {
	if prof == nil || (stop.Lat == 0 && stop.Lon == 0) {
		return rtLineStop{}, false
	}
	var best rtLineStop
	bestDist := maxKm + 1
	for _, d := range prof.Directions {
		for _, st := range d.Stops {
			if st.ID == "" || (st.Lat == 0 && st.Lon == 0) {
				continue
			}
			dist := haversineKm(stop.Lat, stop.Lon, st.Lat, st.Lon)
			if dist <= maxKm && dist < bestDist {
				bestDist = dist
				best = *st
			}
		}
	}
	if best.ID == "" {
		return rtLineStop{}, false
	}
	return best, true
}

// lineDirectionAsked is the direction as it was asked for when the line has it,
// "both", or none: it is part of the key of a shared request.
func lineDirectionAsked(op *rtCatalogOp, code, asked string) string {
	if asked == "0" || asked == "1" || asked == "both" {
		return asked
	}
	if prof := op.Profiles[code]; prof != nil {
		for _, d := range prof.Directions {
			if strconv.Itoa(d.DirectionID) == asked {
				return asked
			}
		}
	}
	return ""
}

// railDepartures serves /api/line/<agency>:<code>/stop/:stopId/departures:
// the timetable's next departures from the worker, with live delays added
// here from the pollers' snapshot.
func (s *Server) railDepartures(q *xreq, res *xres, info operatorInfo, op *rtCatalogOp, code string) {
	stopID := jsString(q.params.Get("stopId"))
	stop, ok := lineStop(op, code, stopID)
	if !ok {
		res.status = 404
		res.json(O("success", false, "error", "Unknown station for this line"))
		return
	}
	direction := ""
	if v := qv(q, "direction"); !isUndef(v) {
		direction = lineDirectionAsked(op, code, jsTrim(jsString(v)))
	}
	now := time.UnixMilli(nowMs())
	reqCtx := context.Background()
	if q != nil && q.r != nil {
		reqCtx = q.r.Context()
	}
	if info.ID == sagalesAgencyID {
		var out *Obj
		s.w.await(func() {
			out = sagalesStopDepartures(stop, code, direction, now)
		})
		addUsualDelays(out, info.ID, code, now)
		res.json(O("success", true, "data", out))
		return
	}
	// Operators asked when someone opens a stop (each keeps its answer for 20
	// to 60 s). A slow one does not hold the timetable back (livewait.go).
	pending := false
	send := func(out *Obj) {
		if pending {
			out.Set("livePending", true)
		}
		addUsualDelays(out, info.ID, code, now)
		s.w.await(func() {
			addHoliday(reqCtx, out, info.ID, code, now)
			addStopNotices(reqCtx, out, info.ID, code, stopID, stop.Name, now)
		})
		res.json(O("success", true, "data", out))
	}
	if ask := onDemandBoard(info, stop, code, direction, now); ask != nil {
		var live *Obj
		s.w.await(func() {
			live, pending = liveDepartureBoards.within(reqCtx, info.ID+"\x00"+code+"\x00"+stopID+"\x00"+direction, liveWait, 8*time.Second, ask)
			if live == nil && info.ID == movAgencyID {
				// Its board has the timetable in it: made again without asking.
				live = movStopDepartures(context.WithValue(reqCtx, cachedOnlyKey{}, true), stop, code, direction, now)
			}
		})
		if live != nil {
			send(live)
			return
		}
	}
	if info.ID == movVallesAgencyID || (info.ID == movLleidaAgencyID && isLleidaInterurbanCode(code)) {
		// No local SQLite timetable exists for moventis_valles or Lleida interurban
		// lines (NAP 1579 only covers urban Lleida). Fall back to a matched
		// gencat_bus stop departure query when available, or return an empty HTTP
		// 200 payload with operator attribution instead of failing with HTTP 500.
		if prof := op.Profiles[code]; prof != nil && (s.historyQueryFn != nil || s.bridge != nil) {
			if gbCode, gbProf, found := findGencatBusScheduleMatch(info.ID, code, prof); found {
				if gbStop, ok := findNearestProfileStop(gbProf, stop, 0.5); ok {
					if data, err := s.historyQuery(reqCtx, "getRailDepartures", O("agencyId", gencatBusAgencyID, "code", gbCode, "stopId", gbStop.ID, "direction", ""), 8000); err == nil {
						sched, _ := field(data, "departures").([]any)
						platforms, _ := field(data, "platforms").(*Obj)
						usual, _ := field(data, "usualPlatforms").(*Obj)
						calExpired, _ := field(data, "calendarExpired").(bool)
						out := railDeparturesResponse(info, stop, sched, nil, platforms, usual, now, calExpired)
						if deps, _ := out.Get("departures").([]any); len(deps) > 0 {
							out.Set("attribution", gencatBusAttribution)
						}
						send(out)
						return
					}
				}
			}
		}
		send(railDeparturesResponse(info, stop, nil, nil, nil, nil, now))
		return
	}
	data, err := s.historyQuery(reqCtx, "getRailDepartures", O("agencyId", info.ID, "code", code, "stopId", stopID, "direction", direction), 8000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false))
		return
	}
	var snap *rtSnapshot
	for _, f := range liveLineFeeds() {
		if f.info.ID == info.ID && f.snap != nil {
			if snap == nil || f.snap.FetchedAt.After(snap.FetchedAt) {
				snap = f.snap
			}
		}
	}
	sched, _ := field(data, "departures").([]any)
	platforms, _ := field(data, "platforms").(*Obj)
	usual, _ := field(data, "usualPlatforms").(*Obj)
	calExpired, _ := field(data, "calendarExpired").(bool)
	out := railDeparturesResponse(info, stop, sched, snap, platforms, usual, now, calExpired)
	for _, key := range []string{"noServiceToday", "timetableGap", "timetableMissing"} {
		if v := field(data, key); truthy(v) && (key == "timetableGap" || len(out.Arr("departures")) == 0) {
			out.Set(key, v)
		}
	}
	if info.ID == tmbAgencyID {
		out.Set("attribution", tmbAttributionWithDate(now))
		out.Set("dataUpdatedAt", now.In(madrid).Format("2006-01-02"))
	}
	if info.ID == "fgc" {
		if r, ok := fgcStationRidership(stop.Name); ok {
			out.Set("annualRidership", float64(r.Total))
			out.Set("ridershipYear", r.Year)
		}
	}
	send(out)
}

// hRailLine answers the /api/line/:lineId family for a rail line. It
// returns false when lineId is not a rail line, so the caller continues
// with Mataró's resolution.
func (s *Server) hRailLine(q *xreq, res *xres, kind string) bool {
	info, op, code, ok := railLineRef(q.params.Get("lineId"))
	if !ok {
		return false
	}
	switch kind {
	case "line":
		direction := ""
		if v := qv(q, "direction"); !isUndef(v) {
			direction = jsTrim(jsString(v))
		}
		now := time.Now()
		var body []byte
		build := func() {
			feeds := liveLineFeeds()
			if info.ID == tmbAgencyID {
				// The metro has no poller of its own: its trains come from the station predictions.
				if mf, ok := tmbMetroTrainFeed(now); ok {
					feeds = append(feeds, mf)
				}
			}
			data := railLineDetails(info, op, code, direction, feeds, now)
			// The operator's active service alerts for this line: those naming
			// it, and those naming only stations it stops at.
			lineStops := map[string]bool{}
			if prof := op.Profiles[code]; prof != nil {
				for _, d := range prof.Directions {
					for _, st := range d.Stops {
						lineStops[st.ID] = true
					}
				}
			}
			data.Set("railAlerts", railAlertsJSON(info.ID, code, lineStops, now))
			body = toJSON(O("success", true, "data", data))
		}
		if s != nil && s.w != nil {
			s.w.await(build)
		} else {
			build()
		}
		if res.h.Get("Content-Type") == "" {
			res.setContentType("application/json")
		}
		res.send(body)
	case "stats":
		// The line header's 24 h summary, from the station visits the
		// operator's trip updates produced (the Dades train report's data),
		// or from liveDelaysLive / movDelayTracker for bus & tram operators.
		var stats any
		if _, ok := isLiveDelayOperator(info.ID); ok {
			if st := liveDelaysLive.lineStats24h(info.ID, code, time.Now()); st != nil {
				stats = st
			}
		} else if info.ID == movAgencyID {
			if p := movLive.Load(); p != nil && p.delays != nil {
				if st := p.delays.lineStats24h(code, time.Now()); st != nil {
					stats = st
				}
			}
		} else if data, err := s.historyQuery(reqContext(q), "getRailLineStats", O("agencyId", info.ID, "line", code, "hours", 24.0), 8000); err == nil {
			stats = data
		} else {
			log.Printf("[RailLine] stats query failed for %s:%s: %v", info.ID, code, err)
		}
		disp := code
		for _, r := range op.Lines {
			if r.Code == code {
				disp = r.displayCode()
				break
			}
		}
		res.json(O("success", true, "lineId", info.ID+":"+code, "code", disp, "hoursMonitored", 24.0, "stats", stats))
	case "departures":
		s.railDepartures(q, res, info, op, code)
	case "eta":
		// target-eta: not built for rail yet; matches /vehicles 404.
		res.status = 404
		res.json(O("success", false, "error", "Not available for rail lines yet"))
	default:
		// vehicles: not built for rail yet.
		// Said plainly rather than answered with Mataró's empty shapes.
		res.status = 404
		res.json(O("success", false, "error", "Not available for rail lines yet"))
	}
	return true
}

// railAttribution is the attribution an operator's licence asks for.
func railAttribution(agencyID string) any {
	switch agencyID {
	case movAgencyID:
		return movAttributionText()
	case tmbAgencyID:
		at := time.Now()
		if s := tmbMetroLive.Load(); s != nil && !s.At.IsZero() {
			at = s.At
		}
		if tmobEnabled() {
			return tmbAttributionWithDate(at) + " · " + tmobAttribution
		}
		return tmbAttributionWithDate(at)
	case tramTbxAgencyID, tramTbsAgencyID:
		return tramAttribution + " · Actualitzat " + time.Now().In(madrid).Format("2006-01-02")
	}
	return trainAttribution[agencyID]
}
