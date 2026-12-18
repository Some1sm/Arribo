package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

// resolveStopName matches an accent-free stop name to the catalog's.
func (s *Server) resolveStopName(query string) string {
	target := jsLower(normalizeStopName(query))
	if target == "" || s.w.tracker.allStopsMap == nil {
		return ""
	}
	for _, stop := range s.allStops() {
		name := jsString(stop.Get("name"))
		if jsLower(normalizeStopName(name)) == target {
			return name
		}
	}
	return ""
}

func (s *Server) geocodeEndpoint(baseCtx context.Context, v any) any {
	str, ok := v.(string)
	if !ok || reAllDigits.MatchString(str) {
		return v
	}
	if canonical := s.resolveStopName(str); canonical != "" {
		return canonical
	}
	found, err := s.searchStreets(str, 1)
	if err == nil && len(found) > 0 {
		return O("lat", found[0].Get("lat"), "lon", found[0].Get("lon"), "name", or(found[0].Get("name"), str))
	}
	// Catalonia-wide fallback: resolve addresses & POIs outside Mataró.
	var awaitFn func(func())
	if s.w != nil {
		awaitFn = s.w.await
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 4*time.Second)
	catHits := s.geocodeCataloniaWithAwait(ctx, str, 1, awaitFn)
	cancel()
	if len(catHits) > 0 && (catHits[0].Lat != 0 || catHits[0].Lon != 0) {
		return O("lat", catHits[0].Lat, "lon", catHits[0].Lon, "name", catHits[0].Name)
	}
	return v
}

func (s *Server) hPlan(q *xreq, res *xres) error {
	numeric := func(name string, min, max float64) bool {
		v := qv(q, name)
		if isUndef(v) {
			return true
		}
		str, ok := v.(string)
		if !ok || jsTrim(str) == "" {
			return false
		}
		n := stringToNumber(str)
		return isFinite(n) && n >= min && n <= max
	}
	preference := or(qv(q, "preference"), "fastest")
	validPref := strictEq(preference, "fastest") || strictEq(preference, "least_walking") || strictEq(preference, "direct_only")
	if !validPref || !numeric("walkingSpeed", 30, 120) || !numeric("maxWalkingDistance", 50, 5000) ||
		!numeric("fromLat", -90, 90) || !numeric("toLat", -90, 90) || !numeric("fromLon", -180, 180) || !numeric("toLon", -180, 180) ||
		isUndef(qv(q, "fromLat")) != isUndef(qv(q, "fromLon")) || isUndef(qv(q, "toLat")) != isUndef(qv(q, "toLon")) {
		res.status = 400
		res.json(O("success", false, "error", "Paràmetres del trajecte no vàlids."))
		return nil
	}
	if _, err := requestedInstant(or(qv(q, "departureDate"), qv(q, "date")), or(qv(q, "departureTime"), qv(q, "time")), float64(nowMs())); err != nil {
		res.status = 400
		res.json(O("success", false, "error", err.Error()))
		return nil
	}
	from := qv(q, "from")
	to := qv(q, "to")
	if !truthy(from) || !truthy(to) {
		res.status = 400
		res.json(O("success", false, "error", `Query parameters "from" and "to" are required.`))
		return nil
	}
	origin := from
	destination := to
	if truthy(qv(q, "fromLat")) && truthy(qv(q, "fromLon")) {
		origin = O("lat", parseFloatJS(qv(q, "fromLat")), "lon", parseFloatJS(qv(q, "fromLon")), "name", or(qv(q, "fromName"), from))
	}
	if truthy(qv(q, "toLat")) && truthy(qv(q, "toLon")) {
		destination = O("lat", parseFloatJS(qv(q, "toLat")), "lon", parseFloatJS(qv(q, "toLon")), "name", or(qv(q, "toName"), to))
	}
	_, explicitFrom := origin.(*Obj)
	_, explicitTo := destination.(*Obj)
	reqCtx := context.Background()
	if q != nil && q.r != nil {
		reqCtx = q.r.Context()
	}
	var geoWG sync.WaitGroup
	geoWG.Add(2)
	s.w.spawn(func() {
		defer geoWG.Done()
		origin = s.geocodeEndpoint(reqCtx, origin)
	})
	s.w.spawn(func() {
		defer geoWG.Done()
		destination = s.geocodeEndpoint(reqCtx, destination)
	})
	s.w.await(geoWG.Wait)
	// If either end is a Mataró urban bus stop name without coordinates, attach its
	// coordinates for the Catalonia-wide multimodal planner so trips from a Mataró
	// stop (e.g. "Caminet") to anywhere in Catalonia find nearby Rodalies/interurban hubs.
	railOrigin, railDest := origin, destination
	if s.router != nil {
		attachMataroCoords := func(v any) any {
			if _, ok := v.(*Obj); ok {
				return v
			}
			if !s.router.isBuilt {
				s.router.buildGraph()
			}
			if cands, cerr := s.router.resolveStopCandidates(v); cerr == nil && len(cands) > 0 && cands[0].obj != nil {
				lat, lon := stopLat(cands[0].obj), stopLon(cands[0].obj)
				if isFinite(lat) && isFinite(lon) && (lat != 0 || lon != 0) {
					return O("lat", lat, "lon", lon, "name", or(cands[0].obj.Get("name"), v))
				}
			}
			return v
		}
		railOrigin = attachMataroCoords(railOrigin)
		railDest = attachMataroCoords(railDest)
	}
	// Train & Catalonia interurban journeys, merged with the Mataró bus planner's below.
	departMs, _ := requestedInstant(or(qv(q, "departureDate"), qv(q, "date")), or(qv(q, "departureTime"), qv(q, "time")), float64(nowMs()))
	label := func(v any, nameKey string, raw any) any {
		if o, ok := v.(*Obj); ok && truthy(o.Get("name")) {
			return o.Get("name")
		}
		return or(qv(q, nameKey), raw)
	}
	var (
		railItins     []any
		railEndsFound bool
		plan          *Obj
		busErr        error
		planWG        sync.WaitGroup
	)
	planWG.Add(2)
	s.w.spawn(func() {
		defer planWG.Done()
		railItins, railEndsFound = s.railPlanFor(reqCtx, from, to, railOrigin, railDest, explicitFrom, explicitTo, departMs, qv(q, "walkingSpeed"), qv(q, "maxWalkingDistance"), preference)
	})
	s.w.spawn(func() {
		defer planWG.Done()
		busErr = tryJS(func() {
			p, perr := s.router.planJourney(s.w, origin, destination, planOptions{
				ctx:            reqCtx,
				originName:     label(origin, "fromName", from),
				destName:       label(destination, "toName", to),
				preference:     or(qv(q, "preference"), "fastest"),
				walkingSpeed:   qv(q, "walkingSpeed"),
				maxWalkingDist: qv(q, "maxWalkingDistance"),
				departureTime:  or(or(qv(q, "departureTime"), qv(q, "time")), nil),
				departureDate:  or(or(qv(q, "departureDate"), qv(q, "date")), nil),
				avisos:         s.w.tracker.avisosList(),
			})
			if perr != nil {
				panic(perr)
			}
			plan = p
		})
	})
	s.w.await(planWG.Wait)

	err := busErr
	if err == nil {
		err = tryJS(func() {
			mergeRailItineraries(plan, railItins, jsString(or(qv(q, "preference"), "fastest")))
			if !truthy(plan.Get("success")) && railEndsFound {
				plan.Set("success", true)
				plan.Delete("error")
				plan.Set("itineraries", []any{})
			}
			res.json(plan)
		})
	}
	if err != nil {
		var jp *jsPanic
		if errors.As(err, &jp) {
			if e, ok := jp.v.(error); ok {
				err = e
			}
		}
		s.sendInternalError(q, res, err, O("success", false, "itineraries", []any{}))
	}
	return nil
}
