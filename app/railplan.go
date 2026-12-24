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
	"math"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

var (
	railPlatformQueryCount atomic.Int64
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
	Guessed                      bool // one of the two times is not published: worked out from its neighbours
	Twin                         bool // of a line its operator publishes too
	Unsure                       bool // and the operator joins the two places, at other times
	Holiday                      legHoliday
	Access                       *legAccess // when it was asked for
	Path                         *legPath   // nil for the catalogue's
}

func (l railLeg) boardAt() int64  { return l.Board + l.Delay }
func (l railLeg) alightAt() int64 { return l.Alight + l.Delay }

// railItin is a candidate journey.
type railItin struct {
	Legs            []railLeg
	From, To        railEnd
	ChangeWalkM     float64
	ChangeWalks     []float64
	Leave, Arrive   int64 // leaving the origin point, arriving at the destination point
	WalkM, WalkSecs float64
	Changes         []railChange
	Next, Last      *railAround // by the same lines, leaving with the first ride; Last can be itself
	Linked          bool        // the trip of the link that was opened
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

const railPlanCalDateFallbackCandidates = 3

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

// railPlanOperators returns all GTFS-SQLite-backed Catalonia operators that
// can participate in multimodal journey planning (Rodalies, FGC, TMB Metro/Bus,
// TRAM, AMB, Girona, Lleida, Reus, Tarragona, Sabadell, Terrassa, Rubíbus,
// ATM urban networks, Moventis NAP, and Generalitat interurban buses).
func railPlanOperators() []operatorInfo { return currentCatalog().planOps }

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
	live, guessed := true, false
	ride := int64(0)
	stops := 0
	prevAlight := int64(0)
	accessWalkSec := int64(walkSecsFor(it.From.WalkM, speed))
	for i, l := range it.Legs {
		ref := l.Agency + ":" + l.Line
		shown, color := shownLine(l.Agency, l.Line)
		wait := l.boardAt() - (depart + accessWalkSec)
		if i > 0 {
			wait = l.boardAt() - prevAlight
		}
		timing := "timetable"
		switch {
		case l.Guessed:
			timing, live, guessed = "heuristic", false, true
		case l.Live:
			timing = "live"
		default:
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
		if l.Agency == mataroAgency.ID {
			legMode = "bus"
		}
		for _, info := range lineOperators() {
			if info.ID == l.Agency {
				legMode = routeModeFor(info, l.Line)
				break
			}
		}
		var interStops, poly []any
		geomEst := true
		if w := l.Path; w != nil {
			interStops, poly, geomEst = []any{}, w.points, w.guessed
			for _, s := range w.stops {
				interStops = append(interStops, stopObj(s.id, s.name, s.lat, s.lon))
			}
		} else {
			interStops, poly, geomEst = railLegGeometryAndStops(l.Agency, l.Line, l.BoardStop, l.AlightStop, l.BoardLat, l.BoardLon, l.AlightLat, l.AlightLon, stopObj, pt)
		}
		legs = append(legs, O(
			"mode", legMode, "agencyId", l.Agency,
			"lineId", ref, "lineCode", shown, "lineColor", color, "color", color,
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
		if l.Delay != 0 {
			legs[i].(*Obj).Set("delaySeconds", float64(l.Delay))
		}
		if l.Access != nil {
			legs[i].(*Obj).Set("stepFree", l.Access.json())
		}
		l.addMarks(legs[i].(*Obj))
	}
	first, last := it.Legs[0], it.Legs[len(it.Legs)-1]
	kind, transfers := "direct", 0.0
	var transferWalk any = nil
	var transferWalks, connections []any
	if len(it.Legs) > 1 {
		kind, transfers = "transfer", float64(len(it.Legs)-1)
		walk0 := it.ChangeWalkM
		if len(it.ChangeWalks) > 0 {
			walk0 = it.ChangeWalks[0]
		}
		transferWalk = walk(first.AlightLat, first.AlightLon, it.Legs[1].BoardLat, it.Legs[1].BoardLon, first.AlightName, it.Legs[1].BoardName, walk0)
		for i, c := range it.Changes {
			a, b := it.Legs[i], it.Legs[i+1]
			w := walk(a.AlightLat, a.AlightLon, b.BoardLat, b.BoardLon, a.AlightName, b.BoardName, it.ChangeWalks[i])
			late := int64(0)
			if a.Live {
				late = a.Delay
			}
			connections = append(connections, connection(w, b.boardAt()-a.alightAt(), c.Need, late, c.Next))
		}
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
	} else if guessed {
		timingSource = "heuristic"
	}
	total := it.Arrive - depart
	idParts := []string{"rail"}
	for _, l := range it.Legs {
		trip := l.Trip
		if trip == "" {
			trip = clock(l.Board) // Mataró's have no name
		}
		idParts = append(idParts, l.Agency+":"+l.Line+":"+trip+":"+l.BoardStop+":"+l.AlightStop)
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
		"notices", stopNoticesOf(it.Legs),
		"walkingMinutes", mins(int64(it.WalkSecs)), "walkingDistanceMeters", math.Round(it.WalkM*railWalkDetour),
		"waitMinutes", mins(total-ride-int64(it.WalkSecs)),
		"departureTime", clock(first.boardAt()),
		"nextDepartureMinutes", mins(first.boardAt()-depart), "nextDepartureMins", mins(first.boardAt()-depart),
		"isRealTime", live, "isFutureSchedule", !inLiveWindow, "timingSource", timingSource,
	)
	if len(transferWalks) > 0 {
		out.Set("transferWalks", transferWalks)
	}
	if len(connections) > 0 {
		out.Set("connections", connections)
	}
	if it.Next != nil {
		out.Set("nextOne", it.Next.json())
	}
	if it.Last != nil {
		out.Set("lastOne", it.Last.json())
		out.Set("isLast", it.Last.Leave == first.boardAt())
	}
	out.Set("fare", itineraryFare(out))
	if it.Linked {
		out.Set("linked", true)
	}
	return out
}

// finalizePlanWithRail puts the answers of the city's planner and of the one for
// all operators together, and says which end had no stop near it.
func finalizePlanWithRail(plan *Obj, railItins []any, rail railAnswer, preference string) {
	mergeRailItineraries(plan, railItins, preference)
	addMataroDoubts(plan) // first: one to check takes no sure one's place
	dropBeatenItineraries(plan)
	setAside(plan)
	defer sayLeftOut(plan, rail)
	if !truthy(plan.Get("success")) {
		if rail.near {
			plan.Set("success", true)
			plan.Delete("error")
			plan.Set("itineraries", []any{})
			plan.Set("message", railNearText)
		} else if rail.failed {
			plan.Set("error", railFailedText)
		} else if rail.originFound && rail.destFound {
			plan.Set("success", true)
			plan.Delete("error")
			plan.Set("itineraries", []any{})
		} else if !rail.originFound && rail.destFound {
			plan.Set("error", "No hem trobat cap parada de connexió a prop de l'origen.")
		} else if rail.originFound && !rail.destFound {
			plan.Set("error", "No hem trobat cap parada de connexió a prop de la destinació.")
		}
	}
}

// railPlanFor asks the worker for the journeys between the planner's two endpoints (a
// name, or an *Obj with lat/lon/name after geocoding). Nothing when they are points
// less than railPlanMinTripM apart in Mataró: a trip across the town is the bus
// planner's.
func (s *Server) railPlanFor(ctx context.Context, wish *planWish) ([]any, railAnswer) {
	list, o := s.planOnStreets(ctx, wish.args())
	if o == nil {
		return nil, railAnswer{failed: true}
	}
	found := s.cityLegs(list, wish)
	said := railAnswer{originFound: truthy(o.Get("originFound")), destFound: truthy(o.Get("destFound")), tooLate: truthy(o.Get("tooLate")), near: truthy(o.Get("near")),
		expired: o.Arr("expired"), missing: o.Arr("missing")}
	if now := float64(nowMs()); wish.arrive && wish.at > now && len(found) == 0 && len(list) > 0 {
		// Mataró's buses are late, and all of them too late: the soonest ones from now.
		args := wish.args()
		args.Delete("arriveBy")
		args.Set("departUnix", math.Floor(now/1000))
		soon := *wish
		soon.arrive, soon.at = false, now
		if list, o = s.planOnStreets(ctx, args); o != nil {
			found, said.tooLate = s.cityLegs(list, &soon), true
		}
	}
	return found, said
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
