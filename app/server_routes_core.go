package main

import (
	"context"
	"fmt"
	"sync"
	"time"
)

func (s *Server) hDataHealth(q *xreq, res *xres) error {
	res.h.Set("Cache-Control", "no-store")
	nowI := nowMs()
	now := float64(nowI)
	worker := s.bridge.getStatus()
	metrics := worker.Get("metrics")
	circuit := or(field(metrics, "upstream"), nil)
	canary := or(field(metrics, "upstreamCanary"), nil)
	anomaly := or(field(metrics, "fleetAnomaly"), nil)
	drift := or(field(metrics, "scheduleDrift"), nil)
	reports := s.reports.getFreshnessStatus()
	validity := getScheduleValidity()
	outlook := getSeasonOutlook(nowI)
	holidaysKnown := isHolidayKnown(nowI)
	holidayCoverage := getHolidayCoverage(nowI)

	ids := mataroAgency.LineIDs
	chans := make([]chan *fleetSummaryResult, len(ids))
	deadline := time.Now().Add(3 * time.Second)
	for i, id := range ids {
		ch := make(chan *fleetSummaryResult, 1)
		chans[i] = ch
		id := id
		s.w.spawn(func() {
			var sum *fleetSummaryResult
			_ = tryJS(func() { sum = s.w.tracker.getFleetSummary(id, "both", nil) })
			ch <- sum
		})
	}
	summaries := make([]*fleetSummaryResult, len(ids))
	s.w.await(func() {
		for i, ch := range chans {
			t := time.NewTimer(time.Until(deadline))
			select {
			case sum := <-ch:
				summaries[i] = sum
			case <-t.C:
			}
			t.Stop()
		}
	})

	linesFleet := []any{}
	var totalLive, totalEst, totalDead, totalSched, totalSchedBuses float64
	complete := true
	for i, id := range ids {
		var fs any = Undefined
		if summaries[i] != nil && summaries[i].fleetStatus != nil {
			fs = summaries[i].fleetStatus
		}
		if !truthy(fs) {
			complete = false
			linesFleet = append(linesFleet, O("lineId", id, "lineCode", "L"+id, "available", false))
			continue
		}
		live := numberOr0(field(fs, "liveGpsVehicles"))
		est := numberOr0(field(fs, "estimatedVehicles"))
		dead := numberOr0(field(fs, "deadReckonedVehicles"))
		sched := numberOr0(field(fs, "scheduledVehicles"))
		schedBuses := sched
		if n := jsNumber(field(fs, "scheduledBuses")); isFinite(n) {
			schedBuses = n
		}
		notDrawn := or(field(fs, "notDrawn"), O())
		totalLive += live
		totalEst += est
		totalDead += dead
		totalSched += sched
		totalSchedBuses += schedBuses
		linesFleet = append(linesFleet, O("lineId", id, "lineCode", "L"+id, "available", true,
			"liveGpsVehicles", live, "estimatedVehicles", est, "deadReckonedVehicles", dead,
			"scheduledVehicles", sched, "scheduledBuses", schedBuses, "notDrawn", notDrawn))
	}

	var canaryOut any = nil
	if truthy(canary) {
		canaryOut = O("ok", truthy(field(canary, "ok")), "error", or(field(canary, "error"), nil),
			"checkedAt", or(field(canary, "checkedAt"), nil))
	}
	var lastErrorAt any = nil
	if truthy(field(circuit, "lastError")) {
		lastErrorAt = or(field(circuit, "lastFailureAt"), nil)
	}
	var fleetAnomaly any = nil
	if truthy(metrics) {
		if truthy(anomaly) {
			msg := jsString(anomaly)
			if strictEq(anomaly, "no_vehicles_during_service") {
				msg = "Cap autobús amb GPS mentre l'horari en preveu en servei."
			}
			fleetAnomaly = O("detected", true, "code", jsString(anomaly), "message", msg)
		} else {
			fleetAnomaly = O("detected", false, "code", nil, "message", nil)
		}
	}
	var season any = nil
	if truthy(validity.Get("season")) {
		season = O("season", validity.Get("season"), "seasonKnown", validity.Get("seasonKnown"),
			"seasonSource", validity.Get("seasonSource"))
	}
	gtfsFeeds := s.getGtfsFeedHealth(reqContext(q), time.UnixMilli(nowI))
	res.json(O(
		"success", true,
		"timestamp", now,
		"upstreamCanary", canaryOut,
		"lastError", or(field(circuit, "lastError"), nil),
		"upstreamKnown", truthy(circuit),
		"lastErrorAt", lastErrorAt,
		"circuitOpen", truthy(field(circuit, "circuitOpen")),
		"fleetAnomaly", fleetAnomaly,
		"fleet", O("totalLiveGps", totalLive, "totalEstimated", totalEst, "totalDeadReckoned", totalDead,
			"totalScheduled", totalSched, "totalScheduledBuses", totalSchedBuses, "complete", complete,
			"source", "tracker-line-details", "lines", linesFleet),
		"scheduleDrift", drift,
		"season", season,
		"seasonOutlook", outlook,
		"holidaysKnownForYear", holidaysKnown,
		"holidayCoverage", holidayCoverage,
		"reportFreshness", reports,
		"gtfsFeeds", gtfsFeeds,
	))
	return nil
}

func (s *Server) hLines(q *xreq, res *xres) error {
	var lines []any
	if err := tryJS(func() { lines = s.registry.getAllLines() }); err != nil {
		s.sendInternalError(q, res, err, O("count", 0.0, "lines", []any{}))
		return nil
	}
	catKey, _ := railRoutesCatalogKey(lineOperators())
	key := fmt.Sprintf("m:%d|%s", len(lines), catKey)
	linesCache.serve(s, q, res, key, linesCacheTTL, 60, func() []byte {
		out := make([]any, 0, len(lines))
		for _, x := range lines {
			if l, ok := x.(*Obj); ok {
				out = append(out, catalogLine(l))
			}
		}
		ops := catalogOperators(lines)
		if railLines, railOps := railCatalog(); len(railOps) > 0 {
			out = append(out, railLines...)
			ops = append(ops, railOps...)
		}
		return toJSON(O("success", true, "count", float64(len(out)), "lines", out, "operators", ops))
	})
	return nil
}

func (s *Server) hSearchStops(q *xreq, res *xres) error {
	qs, _ := qv(q, "q").(string)
	if jsTrim(qs) == "" {
		res.json(O("success", true, "query", "", "results", []any{}, "stops", []any{}, "streets", []any{}))
		return nil
	}
	if !streetGeocoder.hasCatalog() && s.w.tracker.allStopsMap != nil {
		streetGeocoder.setStopsCatalog(s.allStops())
	}
	mataroResults := s.registry.searchStopsAndLines(qs, 25)
	var mataroLines, mataroStops []any
	for _, x := range mataroResults {
		if r, ok := x.(*Obj); ok && r != nil && strictEq(r.Get("type"), "line") {
			mataroLines = append(mataroLines, x)
		} else {
			mataroStops = append(mataroStops, x)
		}
	}
	// Openable lines and stops across all Catalonia operators (Rodalies, FGC,
	// Moventis, AMB, TMB, TRAM, Sagalés, Girona). Lines first, then stops.
	catLines := searchCatalogLines(qs, 15)
	catStops := searchCatalogStops(qs, 20)
	results := make([]any, 0, len(mataroLines)+len(catLines)+len(mataroStops)+len(catStops))
	results = append(results, mataroLines...)
	results = append(results, catLines...)
	results = append(results, mataroStops...)
	results = append(results, catStops...)
	stops := []any{}
	seenStopKey := map[string]bool{}
	for _, x := range results {
		r, _ := x.(*Obj)
		if r == nil || !strictEq(r.Get("type"), "stop") {
			continue
		}
		sid := jsString(or(r.Get("stopId"), r.Get("code")))
		ag := jsString(or(r.Get("agencyId"), "mataro"))
		dedupKey := ag + "\x00" + sid
		if sid != "" && seenStopKey[dedupKey] {
			continue
		}
		if sid != "" {
			seenStopKey[dedupKey] = true
		}
		stops = append(stops, O(
			"id", sid,
			"name", r.Get("stopName"),
			"code", or(r.Get("code"), r.Get("stopId")),
			"zone", or(r.Get("zone"), "Mataró Urbà"),
			"directionText", or(r.Get("directionText"), ""),
			"destinations", or(r.Get("destinations"), []any{}),
			"lineCode", r.Get("lineCode"),
			"lineId", r.Get("lineId"),
			"agencyId", ag,
			"mode", or(r.Get("mode"), "bus"),
			"lines", or(r.Get("lines"), []any{}),
			"lat", r.Get("lat"),
			"lon", r.Get("lon"),
		))
	}
	streets := []any{}
	if utf16Count(jsTrim(qs)) >= 3 {
		if found, err := s.searchStreets(jsTrim(qs), 4); err == nil {
			streets = objsAny(found)
		}
		// Supplement with Catalonia-wide geocoding when Mataró local streets
		// return few/no hits so /plan autocomplete works across all of Catalonia.
		if len(streets) < 2 {
			var awaitFn func(func())
			if s.w != nil {
				awaitFn = s.w.await
			}
			ctx, cancel := context.WithTimeout(q.r.Context(), 3*time.Second)
			catHits := s.geocodeCataloniaWithAwait(ctx, jsTrim(qs), 4, awaitFn)
			cancel()
			for _, h := range catHits {
				if h.Type == "stop" {
					continue
				}
				streets = append(streets, O(
					"name", h.Name,
					"subtitle", h.Subtitle,
					"cityName", h.Subtitle,
					"lat", h.Lat,
					"lon", h.Lon,
				))
				if len(streets) >= 4 {
					break
				}
			}
		}
	}
	res.json(O("success", true, "query", qs, "results", results, "stops", stops, "streets", streets))
	return nil
}

// hNetworkVehicles serves the landing network map's buses for every trackable
// line in one response: each line's activeBuses exactly as
// /api/line/:id?direction=both builds them (getLineDetails, mapStandardize),
// without the geometry, stops and departures, which the map loads once.
const netVehiclesCacheTTL = 5 * time.Second

type netVehiclesSnapshot struct {
	at      time.Time
	raw     []byte
	gz      []byte
	etagRaw string
	etagGz  string
}

type netVehiclesFlight struct {
	done chan struct{}
	snap *netVehiclesSnapshot
	err  error
}

func (s *Server) hNetworkVehicles(q *xreq, res *xres) error {
	if snap := s.netVehiclesSnap; snap != nil && time.Since(snap.at) < netVehiclesCacheTTL {
		sendPrecompressedJSONWithETag(q, res, snap.raw, snap.gz, snap.etagRaw, snap.etagGz, 5)
		return nil
	}

	if f := s.netVehiclesFlight; f != nil {
		s.w.await(func() { <-f.done })
		if f.err != nil {
			s.handleRouteError(q, res, f.err)
			return nil
		}
		if f.snap != nil {
			sendPrecompressedJSONWithETag(q, res, f.snap.raw, f.snap.gz, f.snap.etagRaw, f.snap.etagGz, 5)
			return nil
		}
	}

	f := &netVehiclesFlight{done: make(chan struct{})}
	s.netVehiclesFlight = f
	defer func() {
		if s.netVehiclesFlight == f {
			s.netVehiclesFlight = nil
		}
		close(f.done)
	}()

	type lineTarget struct {
		id   string
		code any
		res  *lineResolution
	}
	var targets []lineTarget
	resolveErr := tryJS(func() {
		for _, x := range s.registry.getAllLines() {
			l, _ := x.(*Obj)
			if l == nil {
				continue
			}
			id := jsString(l.Get("id"))
			r, rerr := s.registry.getTrackerForLine(id)
			if rerr != nil || r == nil || r.Tracker == nil {
				continue
			}
			targets = append(targets, lineTarget{
				id:   id,
				code: or(l.Get("code"), id),
				res:  r,
			})
		}
	})
	if resolveErr != nil {
		f.err = resolveErr
		s.handleRouteError(q, res, resolveErr)
		return nil
	}

	slots := make([]any, len(targets))
	slotErrs := make([]error, len(targets))
	if len(targets) > 0 {
		var wg sync.WaitGroup
		wg.Add(len(targets))
		for i, target := range targets {
			i, target := i, target
			s.w.spawn(func() {
				defer wg.Done()
				slotErrs[i] = tryJS(func() {
					buses := []any{}
					if summary := target.res.Tracker.getFleetSummary(target.res.LineID, "both", nil); summary != nil && summary.activeBuses != nil {
						buses = mapStandardize(summary.activeBuses)
					}
					slots[i] = O("id", target.id, "code", target.code, "activeBuses", buses)
				})
			})
		}
		s.w.await(func() {
			wg.Wait()
		})
	}

	for _, serr := range slotErrs {
		if serr != nil {
			f.err = serr
			s.handleRouteError(q, res, serr)
			return nil
		}
	}

	body := O("success", true, "timestamp", float64(nowMs()), "lines", slots)
	var raw, gz []byte
	var eRaw, eGz string
	s.w.await(func() {
		raw = toJSON(body)
		gz = gzipBytes(raw)
		eRaw = weakETagBytes(raw)
		eGz = weakETagBytes(gz)
	})

	snap := &netVehiclesSnapshot{
		at:      time.Now(),
		raw:     raw,
		gz:      gz,
		etagRaw: eRaw,
		etagGz:  eGz,
	}
	s.netVehiclesSnap = snap
	f.snap = snap
	sendPrecompressedJSONWithETag(q, res, snap.raw, snap.gz, snap.etagRaw, snap.etagGz, 5)
	return nil
}

func (s *Server) hTraffic(q *xreq, res *xres) error {
	lineID := q.params.Get("lineId")
	direction := or(qv(q, "direction"), "0")
	err := tryJS(func() {
		traffic := s.w.tracker.getLineCongestion(lineID, direction)
		res.json(O("success", true).Spread(traffic))
	})
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "segments", []any{}))
	}
	return nil
}

func (s *Server) hDisruptions(q *xreq, res *xres) error {
	err := tryJS(func() {
		d := s.w.tracker.getDisruptions(or(qv(q, "line"), nil))
		if d == nil {
			d = []any{}
		}
		// Dated diversions (mataroevents.go), for the same line filter.
		line := ""
		if lv := qv(q, "line"); truthy(lv) {
			line = s.w.tracker.normalizeLineId(lv)
		}
		d = append(d, calendarNotices(line, nowMs())...)
		if line == "" {
			d = append(d, disruptionAlerts(time.Now())...)
		}
		res.json(O("success", true, "count", float64(len(d)), "disruptions", d))
	})
	if err != nil {
		s.sendInternalError(q, res, err, O("count", 0.0, "disruptions", []any{}))
	}
	return nil
}

func (s *Server) hVehicles(q *xreq, res *xres) error {
	rawLine := ""
	if !isUndef(qv(q, "line")) {
		rawLine = jsTrim(jsString(qv(q, "line")))
	}
	vehicles := s.w.fr.getAllVehicles()
	if rawLine != "" {
		filter := "L" + reLeadingL.ReplaceAllString(rawLine, "")
		kept := []any{}
		for _, x := range vehicles {
			if jsUpper(jsString(or(field(x, "lineCode"), ""))) == filter {
				kept = append(kept, x)
			}
		}
		vehicles = kept
	}
	std := mapStandardize(vehicles)
	res.json(O("success", true, "count", float64(len(std)), "timestamp", float64(nowMs()), "vehicles", std))
	return nil
}

func (s *Server) hFleetLive(q *xreq, res *xres) error {
	vehicles := s.w.fr.getAllVehicles()
	if vehicles == nil {
		vehicles = []any{}
	}
	std := mapStandardize(vehicles)
	metrics := s.bridge.getStatus().Get("metrics")
	res.json(O(
		"success", true,
		"count", float64(len(std)),
		"timestamp", float64(nowMs()),
		"anomaly", or(field(metrics, "fleetAnomaly"), nil),
		"upstreamCanary", or(field(metrics, "upstreamCanary"), nil),
		"vehicles", std,
	))
	return nil
}

func (s *Server) hTrail(q *xreq, res *xres) error {
	vehicleID := q.params.Get("vehicleId")
	var trail any
	var terr error
	perr := tryJS(func() { trail, terr = s.w.fr.getVehicleTrail(vehicleID) })
	if perr != nil {
		terr = perr
	}
	if terr == nil {
		var count any
		switch t := trail.(type) {
		case []any:
			count = float64(len(t))
		case string:
			count = float64(utf16Count(t))
		case *Obj:
			count = t.Get("length")
		case nil, undefinedT:
			terr = &jsPanic{v: "Cannot read properties of null (reading 'length')"}
		default:
			count = Undefined
		}
		if terr == nil {
			res.json(O("success", true, "vehicleId", vehicleID, "pointsCount", count, "trail", trail))
			return nil
		}
	}
	s.handleRouteError(q, res, terr)
	return nil
}

func (s *Server) hLineStats(q *xreq, res *xres) error {
	if s.hRailLine(q, res, "stats") {
		return nil
	}
	lineID := jsString(q.params.Get("lineId"))
	cleanCode := "L" + reLeadingL.ReplaceAllString(lineID, "")
	err := tryJS(func() {
		stats := s.w.fr.getLineStats(cleanCode, lineID)
		res.json(O("success", true, "lineId", lineID, "code", cleanCode, "hoursMonitored", 24.0, "stats", stats))
	})
	if err != nil {
		s.handleRouteError(q, res, err)
	}
	return nil
}
