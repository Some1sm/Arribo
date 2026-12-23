package main

import (
	"context"
	"log"
	"math"
	"sort"
)

const (
	mataroRodaliesStopName = "Rodalies"
	mataroRodaliesRailName = "Mataró"
	mataroRodaliesRailLat  = 41.5333852
	mataroRodaliesRailLon  = 2.44553025
	mataroRailBridgeMinM   = 400.0
	mataroRailMaxBridge    = 3
	mataroBridgeExtraWalkM = 200.0      // more walking a later bus may ask for
	sameDepartureMs        = 10 * 60000 // departures this close are the same choice
	sameWalkM              = 100.0      // and so are walks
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
	// Each half counts its minutes from its own start: count them from the trip's.
	prevAlight := int64(0)
	for i, raw := range legs {
		lo, _ := raw.(*Obj)
		if lo == nil {
			return nil
		}
		lo = lo.Clone()
		legs[i] = lo
		board, ok := parseDateJS(lo.Str("boardAt"))
		if !ok {
			continue
		}
		next := math.Max(0, math.Ceil((float64(board)-departMs)/60000))
		lo.Set("nextDepartureMinutes", next)
		lo.Set("nextDepartureMins", next)
		if i == len(firstLegs) && prevAlight > 0 {
			lo.Set("waitMinutes", math.Max(0, math.Round(float64(board-prevAlight)/60000)))
		}
		prevAlight, _ = parseDateJS(lo.Str("alightAt"))
	}
	initialWait := firstItin.Get("initialWaitMinutes")
	if start, ok := parseDateJS(firstItin.Str("requestedDepartureAt")); ok && float64(start) > departMs {
		initialWait = jsNumber(or(initialWait, 0.0)) + math.Round((float64(start)-departMs)/60000)
	}
	firstLeg := legs[0].(*Obj)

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
		"initialWaitMinutes", initialWait,
		"id", firstItin.Str("id")+"|"+secondItin.Str("id"),
		"requestedDepartureAt", isoString(int64(departMs)),
		"arrivalAt", secondItin.Get("arrivalAt"),
		"notices", notices,
		"walkingMinutes", walkMins,
		"walkingDistanceMeters", math.Round(walkMeters),
		"waitMinutes", waitMins,
		"departureTime", firstItin.Get("departureTime"),
		"nextDepartureMinutes", firstLeg.Get("nextDepartureMinutes"),
		"nextDepartureMins", firstLeg.Get("nextDepartureMins"),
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

// localPointTrip says whether one end of the trip, and only one, is a point on
// the map near a Mataró stop. A typed name does not count: stops are matched
// loosely by name, and "Barcelona" would be the stop Ronda Barcelona.
func (s *Server) localPointTrip(origin, destination any) bool {
	origLocal, _, _ := s.isLocalMataroEndpoint(origin)
	destLocal, _, _ := s.isLocalMataroEndpoint(destination)
	if origLocal == destLocal {
		return false
	}
	local := origin
	if destLocal {
		local = destination
	}
	_, isPoint := local.(*Obj)
	return isPoint
}

// bridgeBus is one way to reach the station by Mataró's own bus.
type bridgeBus struct {
	itin        *Obj
	board       int64   // ms, when its bus leaves
	ready       float64 // ms, when a train can be boarded
	walk        *Obj    // from the bus stop to the station
	walkM       float64
	walkSec     float64
	totalWalksM float64
}

func newBridgeBus(itin *Obj, speed float64) (bridgeBus, bool) {
	if itin == nil || len(itin.Arr("legs")) == 0 {
		return bridgeBus{}, false
	}
	arrive, ok := parseDateJS(itin.Str("arrivalAt"))
	if !ok || arrive <= 0 {
		return bridgeBus{}, false
	}
	first, _ := itin.Arr("legs")[0].(*Obj)
	if first == nil {
		return bridgeBus{}, false
	}
	board, _ := parseDateJS(first.Str("boardAt"))
	lat, lon, name := mataroRodaliesRailLat, mataroRodaliesRailLon, mataroRodaliesStopName
	if stop := objField(itin, "destStop"); stop != nil {
		if la, lo := stopLat(stop), stopLon(stop); isFinite(la) && isFinite(lo) && (la != 0 || lo != 0) {
			lat, lon = la, lo
		}
		if n := stop.Str("name"); n != "" {
			name = n
		}
	}
	b := bridgeBus{itin: itin, board: board, totalWalksM: jsNumber(or(itin.Get("walkingDistanceMeters"), 0.0))}
	b.walk, b.walkM, b.walkSec = mataroBridgeWalkObj(lat, lon, mataroRodaliesRailLat, mataroRodaliesRailLon, name, mataroRodaliesRailName, speed)
	b.ready = float64(arrive) + (b.walkSec+railChangeSec)*1000
	return b, true
}

// itinLeaveMs is when the traveller has to be at the start of an itinerary.
func itinLeaveMs(itin *Obj) (int64, bool) {
	legs := itin.Arr("legs")
	if len(legs) == 0 {
		return 0, false
	}
	first, _ := legs[0].(*Obj)
	if first == nil {
		return 0, false
	}
	board, ok := parseDateJS(first.Str("boardAt"))
	if !ok {
		return 0, false
	}
	return board - int64(durationSecondsOf(objField(itin, "walkToFirstStop"))*1000), true
}

// busForTrain picks, for a train that has to be reached at leave, the last bus
// that does, unless it means clearly more walking than the best one (buses[0]).
func busForTrain(buses []bridgeBus, leave int64) bridgeBus {
	best := buses[0]
	for _, b := range buses[1:] {
		// The planner of the trains works in whole seconds.
		if b.ready <= float64(leave)+1000 && b.board > best.board && b.totalWalksM <= buses[0].totalWalksM+mataroBridgeExtraWalkM {
			best = b
		}
	}
	return best
}

// joinBridged puts the journeys by city bus and train together with the
// regional ones, in order, without those that another one beats in something
// and equals in the rest. A few minutes or metres of difference do not count.
func joinBridged(regional, bridged []any, preference string) []any {
	if len(regional) == 0 || len(bridged) == 0 {
		return append(append([]any{}, regional...), bridged...)
	}
	type option struct {
		itin                    any
		leave, arrive           int64
		transfers, walkedMeters float64
	}
	var all []option
	for _, raw := range append(append([]any{}, bridged...), regional...) {
		it, _ := raw.(*Obj)
		if it == nil {
			continue
		}
		leave, ok := itinLeaveMs(it)
		arrive, okA := parseDateJS(it.Str("arrivalAt"))
		if !ok || !okA {
			continue
		}
		all = append(all, option{raw, leave, arrive, it.Num("transfersCount"), it.Num("walkingDistanceMeters")})
	}
	beats := func(a, b option) bool {
		return a.leave >= b.leave-sameDepartureMs && a.arrive <= b.arrive && a.transfers <= b.transfers && a.walkedMeters <= b.walkedMeters+sameWalkM &&
			(a.leave > b.leave+sameDepartureMs || a.arrive < b.arrive || a.transfers < b.transfers || a.walkedMeters < b.walkedMeters-sameWalkM)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if preference == "least_walking" && all[i].walkedMeters != all[j].walkedMeters {
			return all[i].walkedMeters < all[j].walkedMeters
		}
		return all[i].arrive < all[j].arrive
	})
	var out []any
	counts := map[bool]int{}
	for i, o := range all {
		it, _ := o.itin.(*Obj)
		aside := asideItinObj(it)
		beaten := false
		for j, other := range all {
			// A journey to check before going never takes the place of a sure one.
			by, _ := other.itin.(*Obj)
			beaten = beaten || (i != j && (aside || !asideItinObj(by)) && beats(other, o))
		}
		limit := railPlanMaxResults
		if aside {
			limit = railAsideMax
		}
		if !beaten && counts[aside] < limit {
			counts[aside]++
			out = append(out, o.itin)
		}
	}
	return out
}

// bridgeMataroRail connects Mataró urban bus stops (L1–L8, e.g. Mataró Parc,
// Hospital de Mataró, Cirera) to the regional rail/bus network via Mataró
// Rodalies station (79500). The regional planner does not know these buses.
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
		return itoa(dc.Year) + "-" + pad2(dc.Month) + "-" + pad2(dc.Day), pad2(dc.Hour) + ":" + pad2(dc.Minute)
	}

	if origLocal {
		if distM(origLat, origLon, mataroRodaliesRailLat, mataroRodaliesRailLon) <= mataroRailBridgeMinM {
			return nil, false, false
		}
		busPlan, err := s.router.planJourney(s.w, origin, mataroRodaliesStopName, planOptions{
			ctx:            ctx,
			preference:     preference,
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
		bestItin, _ := busItins[0].(*Obj)
		best, ok := newBridgeBus(bestItin, walkSpeed)
		if !ok {
			return nil, true, false
		}
		buses := []bridgeBus{best}
		addBuses := func(itins []any) {
			for _, raw := range itins {
				itin, _ := raw.(*Obj)
				if b, ok := newBridgeBus(itin, walkSpeed); ok {
					buses = append(buses, b)
				}
			}
		}
		addBuses(busItins[1:])
		trainsAt := func(ready float64) ([]any, bool) {
			list, found := s.railPlanFor(ctx, mataroRodaliesRailName, to, hubObj, railDest, true, explicitTo, ready, speed, maxWalk, preference)
			return firstItins(list, mataroRailMaxBridge), found.destFound
		}
		railList, rDF := trainsAt(best.ready)
		if !rDF {
			return nil, true, false
		}
		// The next bus, and the trains it reaches.
		if best.board > 0 {
			lDate, lTime := formatMadridClock(best.board + 60000)
			known := len(buses)
			if later, err := s.router.planJourney(s.w, origin, mataroRodaliesStopName, planOptions{
				ctx:            ctx,
				preference:     preference,
				walkingSpeed:   speed,
				maxWalkingDist: maxWalk,
				departureTime:  lTime,
				departureDate:  lDate,
				avisos:         s.w.tracker.avisosList(),
			}); err == nil && later != nil {
				addBuses(later.Arr("itineraries"))
			}
			if len(buses) > known && buses[known].ready > best.ready {
				more, _ := trainsAt(buses[known].ready)
				railList = append(railList, more...)
			}
		}
		out := make([]any, 0, len(railList))
		seen := map[string]bool{}
		for _, raw := range railList {
			ri, _ := raw.(*Obj)
			if ri == nil || seen[ri.Str("id")] {
				continue
			}
			seen[ri.Str("id")] = true
			bus := best
			if leave, ok := itinLeaveMs(ri); ok {
				bus = busForTrain(buses, leave)
			}
			if stitched := stitchBridgeItinerary(bus.itin, ri, bus.walk, bus.walkM, bus.walkSec, departMs, true); stitched != nil {
				out = append(out, stitched)
			}
		}
		return out, true, true
	}

	// Inbound: outside Mataró -> Mataró urban stop via Rodalies.
	if distM(destLat, destLon, mataroRodaliesRailLat, mataroRodaliesRailLon) <= mataroRailBridgeMinM {
		return nil, false, false
	}
	railList, rail := s.railPlanFor(ctx, from, mataroRodaliesRailName, railOrigin, hubObj, explicitFrom, true, departMs, speed, maxWalk, preference)
	rOF := rail.originFound
	if !rOF || len(railList) == 0 {
		return nil, rOF, destLocal
	}
	bw, bwM, bwSec := mataroBridgeWalkObj(mataroRodaliesRailLat, mataroRodaliesRailLon, 41.5333, 2.44474, mataroRodaliesRailName, mataroRodaliesStopName, walkSpeed)
	var out []any
	for i, raw := range firstItins(railList, mataroRailMaxBridge) {
		train, _ := raw.(*Obj)
		if train == nil {
			continue
		}
		railArrMs, okArr := parseDateJS(train.Str("arrivalAt"))
		if !okArr || railArrMs <= 0 {
			continue
		}
		bDate, bTime := formatMadridClock(railArrMs + int64((bwSec+railChangeSec)*1000) + 59999) // whole minutes, not before it
		busPlan, err := s.router.planJourney(s.w, mataroRodaliesStopName, destination, planOptions{
			ctx:            ctx,
			preference:     preference,
			walkingSpeed:   speed,
			maxWalkingDist: maxWalk,
			departureTime:  bTime,
			departureDate:  bDate,
			avisos:         s.w.tracker.avisosList(),
		})
		if err != nil || busPlan == nil || !truthy(busPlan.Get("success")) {
			continue
		}
		// Every way home from the first train; the best one from the next.
		buses := busPlan.Arr("itineraries")
		if i > 0 {
			buses = firstItins(buses, 1)
		}
		for _, rawBus := range firstItins(buses, mataroRailMaxBridge) {
			bus, _ := rawBus.(*Obj)
			if stitched := stitchBridgeItinerary(train, bus, bw, bwM, bwSec, departMs, false); stitched != nil {
				out = append(out, stitched)
			}
		}
	}
	return out, true, true
}

func firstItins(list []any, n int) []any { return list[:min(n, len(list))] }

// cityBusAndTrain are the journeys by Mataró's bus and a train for a request
// that localPointTrip accepts. Without them the other journeys still stand.
func (s *Server) cityBusAndTrain(ctx context.Context, q *xreq, origin, destination, railOrigin, railDest any, explicitFrom, explicitTo bool, departMs float64) (itins []any) {
	if journeyPlanner || s.router == nil || !s.localPointTrip(origin, destination) {
		return nil
	}
	if err := tryJS(func() {
		itins, _, _ = s.bridgeMataroRail(ctx, qv(q, "from"), qv(q, "to"), origin, destination, railOrigin, railDest,
			explicitFrom, explicitTo, departMs, qv(q, "walkingSpeed"), qv(q, "maxWalkingDistance"), or(qv(q, "preference"), "fastest"),
			or(or(qv(q, "departureTime"), qv(q, "time")), nil), or(or(qv(q, "departureDate"), qv(q, "date")), nil))
	}); err != nil {
		log.Printf("[Planner] ⚠️ The journeys by city bus and train failed; the others are shown.")
		return nil
	}
	return itins
}

// finalizePlanWithRail merges regional itineraries with those by Mataró's bus
// and train (bridged, or worked out here if nobody did and nothing else was
// found) and reports accurate origin/destination errors instead of blaming the
// destination when only the origin was missing.
func (s *Server) finalizePlanWithRail(
	ctx context.Context,
	plan *Obj,
	railItins, bridged []any,
	rail railAnswer,
	from, to, origin, destination, railOrigin, railDest any,
	explicitFrom, explicitTo bool,
	departMs float64,
	speed, maxWalk, preference, depTime, depDate any,
) {
	if len(bridged) > 0 {
		railItins = joinBridged(railItins, bridged, jsString(preference))
	} else if !journeyPlanner && len(railItins) == 0 && !truthy(plan.Get("success")) && ctx.Err() == nil {
		bridged, bOrig, bDest := s.bridgeMataroRail(
			ctx, from, to, origin, destination, railOrigin, railDest,
			explicitFrom, explicitTo, departMs, speed, maxWalk, preference, depTime, depDate,
		)
		if len(bridged) > 0 {
			railItins = bridged
		}
		rail = rail.or(bOrig, bDest)
	}
	mergeRailItineraries(plan, railItins, jsString(preference))
	addMataroDoubts(plan) // first: one to check takes no sure one's place
	dropBeatenItineraries(plan)
	setAside(plan)
	defer sayLeftOut(plan, rail)
	if !truthy(plan.Get("success")) {
		if rail.originFound && rail.destFound {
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
