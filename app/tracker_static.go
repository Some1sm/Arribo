package main

import (
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// mataroStaticData holds the immutable Mataró transit datasets, precompiled
// polyline caches, and static line route templates shared across worlds in the
// same process. Once loadMataroStaticData returns, frozen is true and none of
// its maps, slices, or objects may be mutated at runtime.
type mataroStaticData struct {
	linesData       []*Obj
	routesData      *Obj
	routesByID      map[string][]*Obj  // routesData[lId] when it is an array
	coordsCache     map[*Obj][]LatLon  // parseFloat(Latitude/Longitude), normalised
	polyTableCache  map[*Obj]PolyTable // cumulative distance table per route object
	allStopsMap     *JSMap             // sId -> *Obj
	staticLineCache *JSMap             // `${lId}_${dir}` -> *Obj
	frozen          bool
}

func loadMataroStaticData() *mataroStaticData {
	s := &mataroStaticData{
		routesData:      O(),
		routesByID:      map[string][]*Obj{},
		coordsCache:     map[*Obj][]LatLon{},
		polyTableCache:  map[*Obj]PolyTable{},
		allStopsMap:     newJSMap(),
		staticLineCache: newJSMap(),
	}
	s.loadDatasets()
	s.precompileStaticRoutes()
	s.frozen = true
	return s
}

func (s *mataroStaticData) routes(lID string) []*Obj { return s.routesByID[lID] }

func (s *mataroStaticData) stopObj(sID string) *Obj {
	v, _ := s.allStopsMap.Get(sID)
	o, _ := v.(*Obj)
	return o
}

func parseRouteCoords(r *Obj) []LatLon {
	raw, _ := r.Get("coords").([]any)
	out := make([]LatLon, 0, len(raw))
	for _, x := range raw {
		c, _ := x.(*Obj)
		if c == nil {
			continue
		}
		la := c.Get("Latitude")
		if isUndef(la) {
			la = or(c.Get("lat"), 0.0)
		}
		lo := c.Get("Longitude")
		if isUndef(lo) {
			lo = or(c.Get("lon"), 0.0)
		}
		lat, lon := parseFloatJS(la), parseFloatJS(lo)
		if !math.IsNaN(lat) && !math.IsNaN(lon) && (lat != 0 || lon != 0) {
			out = append(out, LatLon{lat, lon})
		}
	}
	return out
}

func (s *mataroStaticData) precompileRoute(r *Obj) {
	if r == nil {
		return
	}
	raw, ok := s.coordsCache[r]
	if !ok {
		raw = parseRouteCoords(r)
		s.coordsCache[r] = raw
	}
	if len(raw) < 2 {
		return
	}
	if _, ok := s.polyTableCache[r]; !ok {
		s.polyTableCache[r] = buildPolylineDistanceTable(raw)
	}
}

func (s *mataroStaticData) loadDatasets() {
	getFilePath := func(name string) string {
		pCity := filepath.Join(appRoot, "data", "cities", "mataro", name)
		if _, err := os.Stat(pCity); err == nil {
			return pCity
		}
		p1 := filepath.Join(appRoot, "data", name)
		if _, err := os.Stat(p1); err == nil {
			return p1
		}
		return pCity
	}
	readJSON := func(p string) (*Obj, bool) {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, false
		}
		v, err := parseJSON(b)
		if err != nil {
			log.Printf("[MataroTracker] Error loading datasets: %v", err)
			return nil, false
		}
		o, _ := v.(*Obj)
		return o, true
	}

	if raw, ok := readJSON(getFilePath("mataro_lineas.json")); ok {
		s.linesData = objList(raw.Get("message"))
	}
	if raw, ok := readJSON(getFilePath("mataro_routes_full.json")); ok && raw != nil {
		s.routesData = raw
		for _, k := range raw.Keys() {
			if arr, ok := raw.Get(k).([]any); ok {
				_ = arr
				s.routesByID[k] = objList(raw.Get(k))
			}
		}
	}

	stopDirections := newJSMap() // sId -> []string (insertion-ordered set)
	for _, k := range s.routesData.Keys() {
		if _, ok := s.routesData.Get(k).([]any); !ok {
			continue
		}
		for _, route := range s.routesByID[k] {
			stops, ok := route.Get("stops").([]any)
			if !ok {
				continue
			}
			term := ""
			if len(stops) > 0 {
				if last, _ := stops[len(stops)-1].(*Obj); last != nil {
					if n, ok := last.Get("name").(string); ok {
						term = reStopSuffix.ReplaceAllLiteralString(n, "")
					}
				}
			}
			if term == "" {
				term = jsString(or(route.Get("name"), ""))
			}
			for _, x := range stops {
				st, _ := x.(*Obj)
				if st == nil {
					continue
				}
				sID := jsString(st.Get("id"))
				if !stopDirections.Has(sID) {
					stopDirections.Set(sID, []string{})
				}
				if term != "" {
					cur, _ := stopDirections.Get(sID)
					set := cur.([]string)
					found := false
					for _, existing := range set {
						if existing == term {
							found = true
							break
						}
					}
					if !found {
						stopDirections.Set(sID, append(set, term))
					}
				}
			}
		}
	}

	if raw, ok := readJSON(getFilePath("mataro_paradas.json")); ok {
		for _, p := range objList(raw.Get("message")) {
			sID := jsString(p.Get("id"))
			var rawDests []string
			if v, ok := stopDirections.Get(sID); ok {
				rawDests = v.([]string)
			}
			var clean []string
			for _, d := range rawDests {
				clean = append(clean, jsTrim(reStopSuffix.ReplaceAllLiteralString(d, "")))
			}
			clean = uniqueStrings(clean)
			dests := []string{}
			for _, d := range clean {
				if d != "" {
					dests = append(dests, d)
				}
			}
			dirText := ""
			if len(dests) > 0 {
				n := min(2, len(dests))
				dirText = "Sentit " + strings.Join(dests[:n], " / ")
			}
			lineas := or(p.Get("lineas"), []any{})
			s.allStopsMap.Set(sID, O(
				"id", sID,
				"name", reStopSuffix.ReplaceAllLiteralString(jsString(p.Get("name")), ""),
				"lat", p.Get("latitude"),
				"lon", p.Get("longitude"),
				"lineas", lineas,
				"directionText", dirText,
				"destinations", stringsToAny(dests),
			))
		}
	}
	log.Printf("[MataroTracker] Loaded %d lines, %d stops.", len(s.linesData), s.allStopsMap.Len())
}

func (s *mataroStaticData) staticStops(route *Obj, line *Obj) []any {
	out := []any{}
	for idx, st := range objList(route.Get("stops")) {
		g := s.stopObj(jsString(st.Get("id")))
		out = append(out, O(
			"id", jsString(st.Get("id")),
			"seq", float64(idx+1),
			"name", reStopSuffix.ReplaceAllLiteralString(jsString(st.Get("name")), ""),
			"lat", or(st.Get("latitude"), g.Get("lat")),
			"lon", or(st.Get("longitude"), g.Get("lon")),
			"code", jsString(st.Get("id")),
			"zone", "Mataró Urbà",
			"color", line.Get("color"),
		))
	}
	return out
}

func (s *mataroStaticData) precompileStaticRoutes() {
	// A route's polyline is the same in every variant of its line; the
	// templates are only read (responses copy them), so they share one slice.
	polylines := map[*Obj][]any{}
	routePolyline := func(r *Obj) []any {
		if p, ok := polylines[r]; ok {
			return p
		}
		p := polylinePairs(r)
		polylines[r] = p
		return p
	}
	for _, line := range s.linesData {
		lID := jsString(line.Get("id"))
		routes := s.routes(lID)
		for _, r := range routes {
			s.precompileRoute(r)
		}
		for _, dir := range []string{"0", "1", "both"} {
			isBoth := dir == "both"
			dirIdx := 0
			if !isBoth {
				dirIdx = int(parseIntOr(dir, 0))
			}
			var selected *Obj
			if dirIdx < len(routes) && routes[dirIdx] != nil {
				selected = routes[dirIdx]
			} else if len(routes) > 0 && routes[0] != nil {
				selected = routes[0]
			} else {
				selected = O("coords", []any{}, "stops", []any{})
			}
			polyline := routePolyline(selected)
			stops := s.staticStops(selected, line)
			allDirections := []any{}
			for idx, r := range routes {
				allDirections = append(allDirections, O(
					"dirId", numToString(float64(idx)),
					"name", r.Get("name"),
					"polyline", routePolyline(r),
					"stops", s.staticStops(r, line),
				))
			}
			directions := []any{}
			for idx, r := range routes {
				sc := 0.0
				if st, ok := r.Get("stops").([]any); ok {
					sc = float64(len(st))
				} else if truthy(r.Get("stops")) {
					sc = jsNumber(lengthOf(r.Get("stops")))
				}
				directions = append(directions, O(
					"dirId", numToString(float64(idx)),
					"routeId", r.Get("id"),
					"name", r.Get("name"),
					"stopsCount", sc,
				))
			}
			direction := "both"
			directionName := any("Ambdós sentits")
			if !isBoth {
				direction = numToString(float64(dirIdx))
				directionName = or(selected.Get("name"), jsString(line.Get("name")))
			}
			var secCoords, secStops any = nil, nil
			if isBoth && len(allDirections) > 1 {
				secCoords = allDirections[1].(*Obj).Get("polyline")
				secStops = allDirections[1].(*Obj).Get("stops")
			}
			s.staticLineCache.Set(lID+"_"+dir, O(
				"lineId", lID,
				"code", "L"+lID,
				"name", jsTrim(jsString(line.Get("name"))),
				"color", or(line.Get("color"), "#009485"),
				"agency", "Mataró Bus (Avanza)",
				"group", "mataro",
				"direction", direction,
				"directionName", directionName,
				"directions", directions,
				"totalStops", float64(len(stops)),
				"stops", stops,
				"coords", polyline,
				"polyline", polyline,
				"geometrySource", "gtfs",
				"geometryEstimated", false,
				"secondaryCoords", secCoords,
				"secondaryStops", secStops,
				"secondaryColor", "#38bdf8",
				"allDirections", allDirections,
			))
		}
	}
	// Ensure any routes present in routesByID beyond linesData are also precompiled
	// before freezing coordsCache and polyTableCache.
	for _, routes := range s.routesByID {
		for _, r := range routes {
			s.precompileRoute(r)
		}
	}
	log.Printf("[MataroTracker] ⚡ Pre-compiled %d static line route variants in memory.", s.staticLineCache.Len())
}

func newMataroTrackerWithStatic(w *World, static *mataroStaticData) *MataroTracker {
	shared := static != nil
	if static == nil {
		static = loadMataroStaticData()
	}
	return &MataroTracker{
		w:                         w,
		agencyTimezone:            "Europe/Madrid",
		static:                    static,
		staticFrozen:              shared || static.frozen,
		linesData:                 static.linesData,
		routesData:                static.routesData,
		routesByID:                static.routesByID,
		coordsCache:               static.coordsCache,
		polyTableCache:            static.polyTableCache,
		allStopsMap:               static.allStopsMap,
		staticLineCache:           static.staticLineCache,
		vehicleHistory:            newJSMap(),
		ghostHysteresisMemory:     newJSMap(),
		stopDeparturesMemoryCache: newJSMap(),
		stopCacheTtlMs:            35000,
		avisosCacheTtlMs:          5 * 60 * 1000,
		lineDetailsCache:          newJSMap(),
		lineDetailsInflight:       map[string]*inflight{},
		fleetSummaryCache:         newJSMap(),
		fleetSummaryInflight:      map[string]*inflight{},
	}
}

func newWorldWithStatic(name string, static *mataroStaticData) *World {
	w := &World{name: name}
	w.siri = newSiriClient(w)
	w.fr = newFlightRecorder(w)
	w.tracker = newMataroTrackerWithStatic(w, static)
	return w
}

func newWorkerWithStatic(out func(serverMsg), static *mataroStaticData) *Worker {
	w := newWorldWithStatic("worker", static)
	k := &Worker{
		w:      w,
		db:     newHistoryDB(),
		railTT: &sharedRailTT,
		inbox:  newMsgQueue[workerMsg](),
		out:    out,
		born:   time.Now(),
		exited: make(chan struct{}),
	}
	k.reports = newReportCache(w)
	k.registry = newTrackerRegistry(w.tracker)
	k.daemon = newIngestionDaemon(w, k.db, k.reports)
	k.daemon.setIpcCallback(k.sendToMaster)
	return k
}

func (t *MataroTracker) travelTimeFallback(stops any, sID string) float64 {
	tt := estimateStopTravelTimes(objList(stops), O("speedMps", 4.8, "dwellSecPerStop", 25.0, "defaultSegmentMeters", 300.0))
	return getTravelTimeToStop(tt, sID)
}

func dateKeyOf(v any) string {
	if d, ok := v.(JSDate); ok {
		return "D" + numToString(d.Ms)
	}
	return jsString(v)
}
