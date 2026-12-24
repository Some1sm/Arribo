package main

// Routes: a line, its vehicles, and what comes to a stop.

import (
	"math"
	"sort"
	"strings"
)

func (s *Server) withResolvedLine(
	q *xreq,
	res *xres,
	railKind string,
	onErr func(*xreq, *xres, error),
	fn func(r *lineResolution, lineID, target, direction any),
) error {
	if s.hRailLine(q, res, railKind) {
		return nil
	}
	lineID := q.params.Get("lineId")
	direction := or(qv(q, "direction"), "0")
	err := tryJS(func() {
		r := s.resolveTrackerOr404(res, lineID)
		if r == nil {
			return
		}
		target := any(r.LineID)
		if r.LineID == "" {
			target = lineID
		}
		fn(r, lineID, target, direction)
	})
	if err != nil {
		if onErr != nil {
			onErr(q, res, err)
		} else {
			s.handleRouteError(q, res, err)
		}
	}
	return nil
}

func (s *Server) hLine(q *xreq, res *xres) error {
	return s.withResolvedLine(q, res, "line", nil, func(r *lineResolution, _, target, direction any) {
		data := r.Tracker.getLineDetails(target, direction, nil)
		if data != nil {
			if arr, ok := data.Get("activeBuses").([]any); ok {
				data.Set("activeBuses", mapStandardize(arr))
			}
			if qv(q, "lite") == "1" {
				// Slim payload for the landing network map: geometry + live buses only.
				data = O(
					"id", data.Get("id"),
					"code", data.Get("code"),
					"name", data.Get("name"),
					"color", data.Get("color"),
					"coords", data.Get("coords"),
					"secondaryCoords", data.Get("secondaryCoords"),
					"activeBuses", data.Get("activeBuses"),
				)
			} else {
				data.Set("delayStats", s.w.fr.getLineStats(or(data.Get("code"), target), target))
			}
		}
		res.json(O("success", true, "data", data))
	})
}

func (s *Server) hLineTargetEta(q *xreq, res *xres) error {
	return s.withResolvedLine(q, res, "eta", nil, func(r *lineResolution, _, target, direction any) {
		stopID := or(qv(q, "stopId"), nil)
		data := withUsualDelays(r.Tracker.getTargetStopETA(target, stopID, direction, liveWaitOpts()), target)
		var d any = data
		if data == nil {
			d = nil
		}
		res.json(O("success", true, "data", s.harmonizeTargetEta(d, direction)))
	})
}

func (s *Server) hLineVehicles(q *xreq, res *xres) error {
	onErr := func(q *xreq, res *xres, err error) {
		s.sendInternalError(q, res, err, O("totalVehicles", 0.0, "vehicles", []any{}))
	}
	return s.withResolvedLine(q, res, "vehicles", onErr, func(r *lineResolution, lineID, target, direction any) {
		code := r.CleanCode
		if code == "" {
			code = jsString(target)
		}
		vehicles := s.w.fr.getLineVehicles(code)
		var details *Obj
		if len(vehicles) == 0 {
			details = r.Tracker.getLineDetails(target, direction, nil)
			list, _ := field(details, "activeBuses").([]any)
			vehicles = mapStandardize(list)
		} else {
			wanted := jsString(direction)
			kept := []any{}
			for _, x := range mapStandardize(vehicles) {
				v, ok := x.(*Obj)
				if !ok || v == nil {
					continue
				}
				d := v.Get("direction")
				if isNullish(d) || jsString(d) == wanted {
					kept = append(kept, v)
				}
			}
			vehicles = kept
		}
		var codeOut any = r.CleanCode
		if c := field(details, "code"); truthy(c) {
			codeOut = c
		} else if r.CleanCode == "" {
			codeOut = jsString(lineID)
		}
		var agency any = "Mataró Bus"
		if a := field(details, "agency"); truthy(a) {
			agency = a
		} else if r.Agency != "" {
			agency = r.Agency
		}
		res.json(O(
			"success", true,
			"lineId", lineID,
			"code", codeOut,
			"name", or(field(details, "name"), nil),
			"agency", agency,
			"direction", jsString(direction),
			"totalVehicles", float64(len(vehicles)),
			"vehicles", vehicles,
			"lastUpdated", isoString(nowMs()),
		))
	})
}

func (s *Server) hLineStopDepartures(q *xreq, res *xres) error {
	return s.withResolvedLine(q, res, "departures", nil, func(r *lineResolution, _, target, direction any) {
		stopID := q.params.Get("stopId")
		data := withUsualDelays(r.Tracker.getStopDepartures(stopID, target, direction, liveWaitOpts()), target)
		var d any = data
		if data == nil {
			d = nil
		}
		res.json(O("success", true, "data", s.harmonizeDeparturesEnvelope(d, target)))
	})
}

func (s *Server) hMataroLine(q *xreq, res *xres) error {
	lineID := q.params.Get("lineId")
	direction := "0"
	if strictEq(qv(q, "direction"), "both") {
		direction = "both"
	} else if strictEq(qv(q, "direction"), "1") {
		direction = "1"
	}
	err := tryJS(func() {
		res.json(O("success", true, "data", s.w.tracker.getLineDetails(lineID, direction, nil)))
	})
	if err != nil {
		s.handleRouteError(q, res, err)
	}
	return nil
}

func (s *Server) hMataroTargetEta(q *xreq, res *xres) error {
	lineID := or(qv(q, "lineId"), "1")
	stopID := or(qv(q, "stopId"), nil)
	direction := "0"
	if strictEq(qv(q, "direction"), "1") {
		direction = "1"
	}
	err := tryJS(func() {
		res.json(O("success", true, "data", withUsualDelays(s.w.tracker.getTargetStopETA(lineID, stopID, direction, liveWaitOpts()), lineID)))
	})
	if err != nil {
		s.handleRouteError(q, res, err)
	}
	return nil
}

func (s *Server) hMataroStopDepartures(q *xreq, res *xres) error {
	stopID := q.params.Get("stopId")
	lineID := or(qv(q, "lineId"), "")
	err := tryJS(func() {
		res.json(O("success", true, "data", withUsualDelays(s.w.tracker.getStopDepartures(stopID, lineID, Undefined, liveWaitOpts()), lineID)))
	})
	if err != nil {
		s.handleRouteError(q, res, err)
	}
	return nil
}

func parseBatchStopIDs(raw any) []string {
	var parts []string
	switch v := raw.(type) {
	case string:
		parts = strings.Split(v, ",")
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				parts = append(parts, strings.Split(s, ",")...)
			}
		}
	default:
		return nil
	}
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		id := strings.TrimSpace(p)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (s *Server) hMataroStopsDepartures(q *xreq, res *xres) error {
	stopIDs := parseBatchStopIDs(qv(q, "stopIds"))
	if len(stopIDs) == 0 {
		res.status = 400
		res.json(O("success", false, "error", `Query parameter "stopIds" must include at least one stop ID.`))
		return nil
	}
	if len(stopIDs) > maxBatchStopDepartures {
		res.status = 400
		res.json(O("success", false, "error", `Query parameter "stopIds" cannot exceed 50 unique stop IDs.`))
		return nil
	}
	lineID := or(qv(q, "lineId"), "")
	err := tryJS(func() {
		res.json(O("success", true, "data", withUsualDelaysEach(s.w.tracker.getMultiStopDepartures(stopIDs, lineID, liveWaitOpts()), lineID)))
	})
	if err != nil {
		s.handleRouteError(q, res, err)
	}
	return nil
}

func (s *Server) hNearby(q *xreq, res *xres) error {
	setNoStorePrivacyHeaders(res)
	lat := qv(q, "lat")
	lon := qv(q, "lon")
	radius := math.Max(100, math.Min(10000, parseIntOr(qv(q, "radius"), 800)))
	limit := math.Max(1, math.Min(parseIntOr(qv(q, "limit"), 12), 50))
	includeDepartures := !strictEq(qv(q, "departures"), "false")
	if !truthy(lat) || !truthy(lon) {
		res.status = 400
		res.json(O("success", false, "error", `Query parameters "lat" and "lon" are required.`))
		return nil
	}
	err := tryJS(func() {
		userLat := parseFloatJS(lat)
		userLon := parseFloatJS(lon)
		if !isFinite(userLat) || !isFinite(userLon) || userLat < -90 || userLat > 90 || userLon < -180 || userLon > 180 {
			res.status = 400
			res.json(O("success", false, "error", `Query parameters "lat" and "lon" must be valid coordinates.`))
			return
		}
		var mataroStops []any
		if includeDepartures {
			mataroStops = s.w.tracker.getNearbyStopsWithDepartures(lat, lon, radius, limit)
		} else {
			mataroStops = s.w.tracker.getNearbyStops(lat, lon, radius, limit)
		}
		merged := make([]*Obj, 0, len(mataroStops)+int(limit))
		for _, raw := range mataroStops {
			if o, _ := raw.(*Obj); o != nil {
				if !truthy(o.Get("agency")) {
					o.Set("agency", "Mataró Bus")
					o.Set("agencyId", "mataro")
					o.Set("mode", "bus")
				}
				merged = append(merged, o)
			}
		}
		catStops := nearbyCatalogStops(userLat, userLon, radius, int(limit))
		merged = append(merged, catStops...)
		sort.SliceStable(merged, func(i, j int) bool {
			return merged[i].Num("distanceMeters") < merged[j].Num("distanceMeters")
		})
		if len(merged) > int(limit) {
			merged = merged[:int(limit)]
		}
		stops := make([]any, len(merged))
		for i, o := range merged {
			stops[i] = o
		}
		res.json(O(
			"success", true,
			"coords", O("lat", userLat, "lon", userLon),
			"radiusMeters", radius,
			"count", float64(len(stops)),
			"stops", stops,
		))
	})
	if err != nil {
		s.sendInternalError(q, res, err, O("count", 0.0, "stops", []any{}))
	}
	return nil
}
