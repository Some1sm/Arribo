package main

import (
	"context"
	"math"
)

const (
	mataroRodaliesStopName = "Rodalies"
	mataroRodaliesRailName = "Mataró"
	mataroRodaliesRailLat  = 41.5333852
	mataroRodaliesRailLon  = 2.44553025
	mataroRailBridgeMinM   = 400.0
	mataroRailMaxBridge    = 3
)

func mataroBridgeWalkObj(fromLat, fromLon, toLat, toLon float64, fromName, toName string, speed float64) (*Obj, float64, float64) {
	if speed <= 0 || !isFinite(speed) {
		speed = 80
	}
	m := distM(fromLat, fromLon, toLat, toLon)
	distMeters := math.Round(m * railWalkDetour)
	secs := math.Max(30, math.Round(distMeters/speed*60))
	obj := O(
		"from", []any{fromLat, fromLon}, "to", []any{toLat, toLon},
		"fromName", fromName, "toName", toName,
		"distanceMeters", distMeters, "walkingMinutes", math.Max(1, math.Round(secs/60)),
		"durationSeconds", secs,
		"polyline", []any{[]any{fromLat, fromLon}, []any{toLat, toLon}},
		"source", "approximate", "approximate", true,
	)
	return obj, distMeters, secs
}

func tagMataroBusLegs(legs []any) []any {
	out := make([]any, 0, len(legs))
	for _, raw := range legs {
		lo, _ := raw.(*Obj)
		if lo == nil {
			continue
		}
		cp := lo.Clone()
		if !truthy(cp.Get("mode")) {
			cp.Set("mode", "bus")
		}
		if !truthy(cp.Get("agencyId")) {
			cp.Set("agencyId", mataroAgency.ID)
		}
		out = append(out, cp)
	}
	return out
}

func stitchBridgeItinerary(firstItin, secondItin *Obj, bridgeWalk *Obj, bridgeWalkM, bridgeWalkSec float64, departMs float64, firstIsBus bool) *Obj {
	if firstItin == nil || secondItin == nil {
		return nil
	}
	firstLegs := firstItin.Arr("legs")
	secondLegs := secondItin.Arr("legs")
	if firstIsBus {
		firstLegs = tagMataroBusLegs(firstLegs)
	} else {
		secondLegs = tagMataroBusLegs(secondLegs)
	}
	if len(firstLegs) == 0 || len(secondLegs) == 0 {
		return nil
	}
	legs := make([]any, 0, len(firstLegs)+len(secondLegs))
	legs = append(legs, firstLegs...)
	legs = append(legs, secondLegs...)

	stopsCount := 0.0
	rideMins := 0.0
	for _, raw := range legs {
		lo, _ := raw.(*Obj)
		if lo == nil {
			continue
		}
		stopsCount += jsNumber(or(lo.Get("stopsCount"), lo.Get("stopCount")))
		rideMins += jsNumber(or(lo.Get("durationMinutes"), lo.Get("durationMins")))
	}
	arrMs, okArr := parseDateJS(secondItin.Str("arrivalAt"))
	if !okArr || arrMs <= int64(departMs) {
		return nil
	}
	totalMins := math.Ceil((float64(arrMs) - departMs) / 60000)
	walkMeters := jsNumber(or(firstItin.Get("walkingDistanceMeters"), 0.0)) +
		jsNumber(or(secondItin.Get("walkingDistanceMeters"), 0.0)) + bridgeWalkM
	walkMins := jsNumber(or(firstItin.Get("walkingMinutes"), 0.0)) +
		jsNumber(or(secondItin.Get("walkingMinutes"), 0.0)) + math.Ceil(bridgeWalkSec/60)
	waitMins := math.Max(0, totalMins-rideMins-walkMins)

	var transferWalks []any
	collectWalks := func(it *Obj) {
		if arr, ok := it.Get("transferWalks").([]any); ok && len(arr) > 0 {
			transferWalks = append(transferWalks, arr...)
		} else if tw := objField(it, "transferWalk"); tw != nil {
			transferWalks = append(transferWalks, tw)
		}
	}
	collectWalks(firstItin)
	if bridgeWalk != nil {
		transferWalks = append(transferWalks, bridgeWalk)
	}
	collectWalks(secondItin)

	var primaryTransfer any
	if bridgeWalk != nil {
		primaryTransfer = bridgeWalk
	} else if len(transferWalks) > 0 {
		primaryTransfer = transferWalks[0]
	}

	firstSrc := jsString(or(firstItin.Get("timingSource"), "timetable"))
	secondSrc := jsString(or(secondItin.Get("timingSource"), "timetable"))
	timingSource := "timetable"
	if firstSrc == "heuristic" || secondSrc == "heuristic" {
		timingSource = "heuristic"
	} else if firstSrc == "live" && secondSrc == "live" {
		timingSource = "live"
	}
	isLive := truthy(firstItin.Get("isRealTime")) && truthy(secondItin.Get("isRealTime"))

	notices := []any{}
	if n, ok := firstItin.Get("notices").([]any); ok {
		notices = append(notices, n...)
	}
	if n, ok := secondItin.Get("notices").([]any); ok {
		notices = append(notices, n...)
	}

	out := O(
		"type", "transfer",
		"mode", "rail",
		"transfersCount", float64(len(legs)-1),
		"stopsCount", stopsCount, "stopCount", stopsCount,
		"rideMinutes", rideMins,
		"totalDurationMinutes", totalMins, "totalDurationMins", totalMins,
		"originStop", firstItin.Get("originStop"),
		"destStop", secondItin.Get("destStop"),
		"walkToFirstStop", firstItin.Get("walkToFirstStop"),
		"walkFromLastStop", secondItin.Get("walkFromLastStop"),
		"legs", legs,
		"transferWalk", primaryTransfer,
		"initialWaitMinutes", firstItin.Get("initialWaitMinutes"),
		"id", firstItin.Str("id")+"|"+secondItin.Str("id"),
		"requestedDepartureAt", isoString(int64(departMs)),
		"arrivalAt", secondItin.Get("arrivalAt"),
		"notices", notices,
		"walkingMinutes", walkMins,
		"walkingDistanceMeters", math.Round(walkMeters),
		"waitMinutes", waitMins,
		"departureTime", firstItin.Get("departureTime"),
		"nextDepartureMinutes", firstItin.Get("nextDepartureMinutes"),
		"nextDepartureMins", firstItin.Get("nextDepartureMins"),
		"isRealTime", isLive,
		"isFutureSchedule", truthy(firstItin.Get("isFutureSchedule")) || truthy(secondItin.Get("isFutureSchedule")),
		"timingSource", timingSource,
	)
	if len(transferWalks) > 1 {
		out.Set("transferWalks", transferWalks)
	}
	out.Set("fare", itineraryFare(out))
	return out
}

func (s *Server) isLocalMataroEndpoint(v any) (bool, float64, float64) {
	if s.router == nil {
		return false, 0, 0
	}
	if !s.router.isBuilt {
		s.router.buildGraph()
	}
	cands, err := s.router.resolveStopCandidates(v)
	if err != nil || len(cands) == 0 || cands[0].obj == nil {
		return false, 0, 0
	}
	lat, lon := stopLat(cands[0].obj), stopLon(cands[0].obj)
	if !isFinite(lat) || !isFinite(lon) || (lat == 0 && lon == 0) {
		return false, 0, 0
	}
	return true, lat, lon
}

// bridgeMataroRail connects Mataró urban bus stops (L1–L8, e.g. Mataró Parc,
// Hospital de Mataró, Cirera) to the regional rail/bus network via Mataró
// Rodalies station (79500) when no direct regional itinerary was found.
func (s *Server) bridgeMataroRail(
	ctx context.Context,
	from, to, origin, destination, railOrigin, railDest any,
	explicitFrom, explicitTo bool,
	departMs float64,
	speed, maxWalk, preference, depTime, depDate any,
) (itins []any, originFound, destFound bool) {
	if s.router == nil || jsString(preference) == "direct_only" {
		return nil, false, false
	}
	origLocal, origLat, origLon := s.isLocalMataroEndpoint(origin)
	destLocal, destLat, destLon := s.isLocalMataroEndpoint(destination)
	if origLocal == destLocal {
		return nil, false, false
	}
	walkSpeed := parseFloatJS(or(speed, "80"))
	if !isFinite(walkSpeed) || walkSpeed <= 0 {
		walkSpeed = 80
	}
	hubObj := O("lat", mataroRodaliesRailLat, "lon", mataroRodaliesRailLon, "name", mataroRodaliesRailName)

	formatMadridClock := func(ms int64) (string, string) {
		dc := getDateComponents(ms)
		return dc.DateStr, pad2(dc.Hour) + ":" + pad2(dc.Minute)
	}

	if origLocal {
		if distM(origLat, origLon, mataroRodaliesRailLat, mataroRodaliesRailLon) <= mataroRailBridgeMinM {
			return nil, false, false
		}
		busPlan, err := s.router.planJourney(s.w, origin, mataroRodaliesStopName, planOptions{
			ctx:            ctx,
			preference:     "fastest",
			walkingSpeed:   speed,
			maxWalkingDist: maxWalk,
			departureTime:  depTime,
			departureDate:  depDate,
			avisos:         s.w.tracker.avisosList(),
		})
		if err != nil || busPlan == nil || !truthy(busPlan.Get("success")) {
			return nil, origLocal, false
		}
		busItins := busPlan.Arr("itineraries")
		if len(busItins) == 0 {
			return nil, true, false
		}
		bestBus, _ := busItins[0].(*Obj)
		if bestBus == nil {
			return nil, true, false
		}
		busArrMs, okArr := parseDateJS(bestBus.Str("arrivalAt"))
		if !okArr || busArrMs <= 0 {
			return nil, true, false
		}
		busDest := objField(bestBus, "destStop")
		bLat, bLon := mataroRodaliesRailLat, mataroRodaliesRailLon
		bName := mataroRodaliesStopName
		if busDest != nil {
			if la, lo := stopLat(busDest), stopLon(busDest); isFinite(la) && isFinite(lo) && (la != 0 || lo != 0) {
				bLat, bLon = la, lo
			}
			if n := busDest.Str("name"); n != "" {
				bName = n
			}
		}
		bw, bwM, bwSec := mataroBridgeWalkObj(bLat, bLon, mataroRodaliesRailLat, mataroRodaliesRailLon, bName, mataroRodaliesRailName, walkSpeed)
		railDepartMs := float64(busArrMs) + (bwSec+railChangeSec)*1000
		railList, _, rDF := s.railPlanFor(ctx, mataroRodaliesRailName, to, hubObj, railDest, true, explicitTo, railDepartMs, speed, maxWalk, preference)
		if !rDF {
			return nil, true, false
		}
		out := make([]any, 0, mataroRailMaxBridge)
		for _, raw := range railList {
			ri, _ := raw.(*Obj)
			if ri == nil {
				continue
			}
			if stitched := stitchBridgeItinerary(bestBus, ri, bw, bwM, bwSec, departMs, true); stitched != nil {
				out = append(out, stitched)
				if len(out) >= mataroRailMaxBridge {
					break
				}
			}
		}
		return out, true, true
	}

	// Inbound: outside Mataró -> Mataró urban stop via Rodalies.
	if distM(destLat, destLon, mataroRodaliesRailLat, mataroRodaliesRailLon) <= mataroRailBridgeMinM {
		return nil, false, false
	}
	railList, rOF, _ := s.railPlanFor(ctx, from, mataroRodaliesRailName, railOrigin, hubObj, explicitFrom, true, departMs, speed, maxWalk, preference)
	if !rOF || len(railList) == 0 {
		return nil, rOF, destLocal
	}
	bestRail, _ := railList[0].(*Obj)
	if bestRail == nil {
		return nil, rOF, true
	}
	railArrMs, okArr := parseDateJS(bestRail.Str("arrivalAt"))
	if !okArr || railArrMs <= 0 {
		return nil, rOF, true
	}
	bw, bwM, bwSec := mataroBridgeWalkObj(mataroRodaliesRailLat, mataroRodaliesRailLon, 41.5333, 2.44474, mataroRodaliesRailName, mataroRodaliesStopName, walkSpeed)
	busDepartMs := railArrMs + int64((bwSec+railChangeSec)*1000)
	bDate, bTime := formatMadridClock(busDepartMs)
	busPlan, err := s.router.planJourney(s.w, mataroRodaliesStopName, destination, planOptions{
		ctx:            ctx,
		preference:     "fastest",
		walkingSpeed:   speed,
		maxWalkingDist: maxWalk,
		departureTime:  bTime,
		departureDate:  bDate,
		avisos:         s.w.tracker.avisosList(),
	})
	if err != nil || busPlan == nil || !truthy(busPlan.Get("success")) {
		return nil, true, true
	}
	out := make([]any, 0, mataroRailMaxBridge)
	for _, raw := range busPlan.Arr("itineraries") {
		bi, _ := raw.(*Obj)
		if bi == nil {
			continue
		}
		if stitched := stitchBridgeItinerary(bestRail, bi, bw, bwM, bwSec, departMs, false); stitched != nil {
			out = append(out, stitched)
			if len(out) >= mataroRailMaxBridge {
				break
			}
		}
	}
	return out, true, true
}

// finalizePlanWithRail merges regional itineraries (attempting the Mataró urban
// bus <-> Rodalies bridge when needed) and reports accurate origin/destination
// errors instead of blaming the destination when only the origin was missing.
func (s *Server) finalizePlanWithRail(
	ctx context.Context,
	plan *Obj,
	railItins []any,
	railOriginFound, railDestFound bool,
	from, to, origin, destination, railOrigin, railDest any,
	explicitFrom, explicitTo bool,
	departMs float64,
	speed, maxWalk, preference, depTime, depDate any,
) {
	if len(railItins) == 0 && !truthy(plan.Get("success")) && ctx.Err() == nil {
		bridged, bOrig, bDest := s.bridgeMataroRail(
			ctx, from, to, origin, destination, railOrigin, railDest,
			explicitFrom, explicitTo, departMs, speed, maxWalk, preference, depTime, depDate,
		)
		if len(bridged) > 0 {
			railItins = bridged
		}
		railOriginFound = railOriginFound || bOrig
		railDestFound = railDestFound || bDest
	}
	mergeRailItineraries(plan, railItins, jsString(preference))
	if !truthy(plan.Get("success")) {
		if railOriginFound && railDestFound {
			plan.Set("success", true)
			plan.Delete("error")
			plan.Set("itineraries", []any{})
		} else if !railOriginFound && railDestFound {
			plan.Set("error", "No hem trobat cap parada de connexió a prop de l'origen.")
		} else if railOriginFound && !railDestFound {
			plan.Set("error", "No hem trobat cap parada de connexió a prop de la destinació.")
		}
	}
}

// railPlanForQuery forwards timeMode, arriveUnix, and transit mode filters
// to the worker's planRail operation.
func (s *Server) railPlanForQuery(
	ctx context.Context,
	typedFrom, typedTo, origin, destination any,
	explicitFrom, explicitTo bool,
	pq planQueryParams,
	speed, maxWalk, preference any,
) ([]any, bool, bool) {
	if pq.timeMode != "arrive_by" && !pq.hasModeFilt {
		return s.railPlanFor(ctx, typedFrom, typedTo, origin, destination, explicitFrom, explicitTo, pq.targetMs, speed, maxWalk, preference)
	}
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
	args := O(
		"from", end(typedFrom, origin, explicitFrom),
		"to", end(typedTo, destination, explicitTo),
		"departUnix", math.Floor(pq.targetMs/1000),
		"timeMode", pq.timeMode,
		"walkingSpeed", parseFloatJS(or(speed, "80")),
		"maxWalkingDistance", parseFloatJS(or(maxWalk, "2000")),
		"preference", jsString(or(preference, "fastest")),
	)
	if pq.timeMode == "arrive_by" {
		args.Set("arriveUnix", math.Floor(pq.targetMs/1000))
	}
	if len(pq.modesList) > 0 {
		mArr := make([]any, len(pq.modesList))
		for i, m := range pq.modesList {
			mArr[i] = m
		}
		args.Set("modes", mArr)
	}
	data, err := s.historyQuery(ctx, "planRail", args, 12000)
	if err != nil {
		return nil, false, false
	}
	o, _ := data.(*Obj)
	if o == nil {
		return nil, false, false
	}
	list, _ := o.Get("itineraries").([]any)
	return list, truthy(o.Get("originFound")), truthy(o.Get("destFound"))
}

// finalizePlanWithRailQuery merges regional and bus itineraries with support
// for arrive-by ordering and mode-filtered Mataró bus bridging.
func (s *Server) finalizePlanWithRailQuery(
	ctx context.Context,
	plan *Obj,
	railItins []any,
	railOriginFound, railDestFound bool,
	from, to, origin, destination, railOrigin, railDest any,
	explicitFrom, explicitTo bool,
	pq planQueryParams,
	speed, maxWalk, preference any,
) {
	if pq.timeMode != "arrive_by" && !pq.hasModeFilt {
		s.finalizePlanWithRail(ctx, plan, railItins, railOriginFound, railDestFound,
			from, to, origin, destination, railOrigin, railDest, explicitFrom, explicitTo,
			pq.targetMs, speed, maxWalk, preference, pq.depTime, pq.depDate)
		return
	}
	if len(railItins) == 0 && !truthy(plan.Get("success")) && ctx.Err() == nil && modeAllowed(pq.modes, "bus") && pq.timeMode != "arrive_by" {
		bridged, bOrig, bDest := s.bridgeMataroRail(
			ctx, from, to, origin, destination, railOrigin, railDest,
			explicitFrom, explicitTo, pq.targetMs, speed, maxWalk, preference, pq.depTime, pq.depDate,
		)
		if len(bridged) > 0 {
			railItins = bridged
		}
		railOriginFound = railOriginFound || bOrig
		railDestFound = railDestFound || bDest
	}
	mergeRailItineraries(plan, railItins, jsString(preference))
	if pq.timeMode == "arrive_by" {
		sortMergedArriveBy(plan, jsString(preference))
	}
	if !truthy(plan.Get("success")) {
		if railOriginFound && railDestFound {
			plan.Set("success", true)
			plan.Delete("error")
			plan.Set("itineraries", []any{})
		} else if !railOriginFound && railDestFound {
			plan.Set("error", "No hem trobat cap parada de connexió a prop de l'origen.")
		} else if railOriginFound && !railDestFound {
			plan.Set("error", "No hem trobat cap parada de connexió a prop de la destinació.")
		}
	}
}
