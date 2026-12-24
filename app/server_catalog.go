package main

// Routes: the lines, the search of stops and the vehicles of the whole network.

import (
	"fmt"
	"sync"
	"time"
)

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
		currentPages().addTo(out, ops)
		return toJSON(O("success", true, "count", float64(len(out)), "lines", out, "operators", ops))
	})
	return nil
}

func (s *Server) hSearchStops(q *xreq, res *xres) error {
	setNoStorePrivacyHeaders(res)
	qs, _ := qv(q, "q").(string)
	if jsTrim(qs) == "" {
		res.json(O("success", true, "query", "", "results", []any{}, "stops", []any{}, "streets", []any{}, "towns", []any{}))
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
	// Moventis, AMB, TMB, TRAM, Sagalés, Girona).
	// streets=0: the caller shows no streets (the home search), so it does not
	// wait for the street services and they are not sent what was typed.
	geoQ := ""
	if trimmed := jsTrim(qs); utf16Count(trimmed) >= 3 && qvStr(q, "streets") != "0" {
		geoQ = truncateGeocodeQuery(trimmed)
	}
	var catLines, catStops, towns []any
	streets := []any{}
	askCtx := s.withAddressShare(q)
	s.searchAside(askCtx, geoQ, 4, func(found []*Obj, err error) {
		if err == nil {
			streets = objsAny(found)
		}
	}, func() {
		catLines = searchCatalogLines(qs, 15)
		catStops = searchCatalogStops(qs, 20)
		towns = currentPages().searchTowns(qs, 3)
	})
	results := orderSearchResults(qs, mataroLines, catLines, mataroStops, catStops)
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
	if geoQ != "" && len(streets) < 2 {
		streets = s.appendCataloniaStreetHits(askCtx, geoQ, streets, 4)
	}
	res.json(O("success", true, "query", qs, "results", results, "stops", stops, "streets", streets, "towns", towns))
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
