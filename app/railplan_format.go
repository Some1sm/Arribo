package main

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"
)

const railPlanMinTripM = 3000.0

// railItinJSON writes an itinerary in the planner's response format
// (OPERATIONS.md, "Planner contract"): legs with boardAt / alightAt, walks
// marked approximate (straight lines with a detour factor), timingSource.
func railItinJSON(it railItin, depart int64, speed float64) *Obj {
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
		"isRealTime", live, "isFutureSchedule", false, "timingSource", timingSource,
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
func (s *Server) railPlanFor(ctx context.Context, typedFrom, typedTo, origin, destination any, explicitFrom, explicitTo bool, departMs float64, speed, maxWalk, preference any) ([]any, bool) {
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
		return nil, false
	}
	o, _ := data.(*Obj)
	if o == nil {
		return nil, false
	}
	list, _ := o.Get("itineraries").([]any)
	return list, truthy(o.Get("originFound")) && truthy(o.Get("destFound"))
}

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
	findStopIdx := func(stops []rtLineStop, id string, lat, lon float64) int {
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
		if len(d.Geometry) >= 2 {
			nearestPt := func(lat, lon float64) int {
				best, bestD := 0, math.MaxFloat64
				for j, g := range d.Geometry {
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
					poly = append(poly, pt(d.Geometry[k][0], d.Geometry[k][1]))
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

// mergeRailItineraries adds the train journeys to the bus planner's answer,
// ordered as the preference says (fastest: arrival; least_walking: walking
// then arrival; direct_only: no changes).
func mergeRailItineraries(plan *Obj, rail []any, preference string) {
	if plan == nil || len(rail) == 0 {
		return
	}
	if preference == "direct_only" {
		kept := rail[:0]
		for _, x := range rail {
			if o, _ := x.(*Obj); o != nil && o.Num("transfersCount") == 0 {
				kept = append(kept, x)
			}
		}
		rail = kept
		if len(rail) == 0 {
			return
		}
	}
	all, _ := plan.Get("itineraries").([]any)
	all = append(append([]any{}, all...), rail...)
	key := func(x any) (string, float64) {
		o, _ := x.(*Obj)
		if o == nil {
			return "", 0
		}
		return jsString(o.Get("arrivalAt")), o.Num("walkingDistanceMeters")
	}
	sort.SliceStable(all, func(i, j int) bool {
		ai, wi := key(all[i])
		aj, wj := key(all[j])
		if preference == "least_walking" && wi != wj {
			return wi < wj
		}
		return ai < aj
	})
	plan.Set("itineraries", all)
	plan.Set("count", float64(len(all)))
	if !truthy(plan.Get("success")) {
		plan.Set("success", true)
		plan.Delete("error")
	}
}
