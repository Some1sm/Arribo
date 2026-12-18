package main

// Port of src/core/schedule/transitRouter.js and journeyTimeline.js: the
// "Com anar-hi" journey planner. Itineraries stay *Obj throughout because
// the source builds them with spreads and Object.assign, and the response's
// key order follows from that.

import (
	"bytes"
	"math"
	"regexp"
	"sort"
	"strings"
)

type graphStop struct {
	obj      *Obj
	id, sh   string
	name     string
	lname    string // jsLower(name), compared per stop pair in buildCandidates
	lat, lon float64
}

const maxTransferWalkMeters = 160

type transferEdge struct {
	r2Idx int
	s2Idx int
	dist  float64
}

type cachedCandidate struct {
	itin     *Obj
	origID   string
	destID   string
	first    *graphStop
	last     *graphStop
	baseMins float64
}

type graphRoute struct {
	lineID, lineCode, color, direction string
	routeName, originName, destName    string
	stops                              []*graphStop
	stopIdx                            map[string]int
	coords                             [][]float64
}

func (gr *graphRoute) indexOf(id string) int {
	if idx, ok := gr.stopIdx[id]; ok {
		return idx
	}
	return -1
}

type TransitRouter struct {
	t              *MataroTracker
	routesGraph    []*graphRoute
	routesByKey    map[string]*graphRoute
	transfers      [][][]transferEdge
	isBuilt        bool
	candidateCache *JSMap // canonical stop-ID key -> []cachedCandidate
}

var (
	reShorthand     = regexp.MustCompile(`^10*`)
	reStopNumSuffix = regexp.MustCompile(` - \d+$`)
	reShortID       = regexp.MustCompile(`^[0-9]{1,3}$`)
	reAllDigitsPl   = regexp.MustCompile(`^\d+$`)
	reIsoDate       = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	reClockHM       = regexp.MustCompile(`^([01]?\d|2[0-3]):[0-5]\d$`)
)

func newTransitRouter(t *MataroTracker) *TransitRouter {
	r := &TransitRouter{t: t, candidateCache: newJSMap()}
	r.buildGraph()
	return r
}

// andJS is a && b.
func andJS(a, b any) any {
	if truthy(a) {
		return b
	}
	return a
}

func cleanName(v any) string {
	return jsTrim(reStopNumSuffix.ReplaceAllString(jsString(or(v, "")), ""))
}

func (r *TransitRouter) buildGraph() {
	r.candidateCache.Clear()
	r.routesGraph = nil
	r.routesByKey = nil
	r.transfers = nil
	t := r.t
	if t == nil || t.routesData == nil {
		return
	}
	cfgs := map[string]*Obj{}
	for _, l := range t.linesData {
		k := jsString(l.Get("id"))
		if _, ok := cfgs[k]; !ok {
			cfgs[k] = l
		}
		cfgs[k] = l
	}
	for _, lineID := range t.routesData.Keys() {
		cfg := cfgs[lineID]
		color := "#009485"
		if cfg != nil && truthy(cfg.Get("color")) {
			color = jsString(cfg.Get("color"))
		}
		dirRoutes, _ := t.routesData.Get(lineID).([]any)
		for dirIdx, rr := range dirRoutes {
			route, _ := rr.(*Obj)
			if route == nil {
				continue
			}
			rawStops, _ := route.Get("stops").([]any)
			var stops []*graphStop
			for idx, sr := range rawStops {
				s, _ := sr.(*Obj)
				if s == nil {
					s = O()
				}
				id := jsString(s.Get("id"))
				coords := s.Get("coords")
				lat := parseFloatJS(coalesce(coalesce(s.Get("latitude"), andJS(coords, fieldOf(coords, "lat"))), 0.0))
				lon := parseFloatJS(coalesce(coalesce(s.Get("longitude"), andJS(coords, fieldOf(coords, "lon"))), 0.0))
				name := cleanName(s.Get("name"))
				gs := &graphStop{id: id, sh: reShorthand.ReplaceAllString(id, ""), name: name, lname: jsLower(name), lat: lat, lon: lon}
				gs.obj = O("seq", float64(idx), "id", gs.id, "shorthandId", gs.sh, "name", gs.name, "lat", lat, "lon", lon)
				stops = append(stops, gs)
			}
			rawCoords, _ := route.Get("coords").([]any)
			var coords [][]float64
			for _, cr := range rawCoords {
				c, _ := cr.(*Obj)
				if c == nil {
					continue
				}
				la := parseFloatJS(coalesce(coalesce(c.Get("Latitude"), c.Get("lat")), c.Get("latitude")))
				lo := parseFloatJS(coalesce(coalesce(c.Get("Longitude"), c.Get("lon")), c.Get("longitude")))
				if isFinite(la) && isFinite(lo) {
					coords = append(coords, []float64{la, lo})
				}
			}
			if len(stops) > 1 {
				name := jsString(route.Get("name"))
				if !truthy(route.Get("name")) {
					name = stops[0].name + " ➔ " + stops[len(stops)-1].name
				}
				stopIdx := make(map[string]int, len(stops)*2)
				for idx, s := range stops {
					if _, ok := stopIdx[s.id]; !ok {
						stopIdx[s.id] = idx
					}
					if _, ok := stopIdx[s.sh]; !ok {
						stopIdx[s.sh] = idx
					}
				}
				r.routesGraph = append(r.routesGraph, &graphRoute{
					lineID: lineID, lineCode: "L" + lineID, color: color, direction: itoa(dirIdx),
					routeName: name, originName: stops[0].name, destName: stops[len(stops)-1].name,
					stops: stops, stopIdx: stopIdx, coords: coords,
				})
			}
		}
	}
	r.routesByKey = make(map[string]*graphRoute, len(r.routesGraph))
	for _, gr := range r.routesGraph {
		r.routesByKey[gr.lineID+":"+gr.direction] = gr
	}
	r.transfers = make([][][]transferEdge, len(r.routesGraph))
	for r1Idx, r1 := range r.routesGraph {
		edgesByStop := make([][]transferEdge, len(r1.stops))
		for t1 := 1; t1 < len(r1.stops); t1++ {
			ts := r1.stops[t1]
			var edges []transferEdge
			for r2Idx, r2 := range r.routesGraph {
				if r2.lineID == r1.lineID && r2.direction == r1.direction {
					continue
				}
				for s2Idx, s2 := range r2.stops {
					if s2.id == ts.id || s2.sh == ts.id {
						edges = append(edges, transferEdge{r2Idx: r2Idx, s2Idx: s2Idx, dist: 0})
					} else if s2.lname == ts.lname {
						edges = append(edges, transferEdge{r2Idx: r2Idx, s2Idx: s2Idx, dist: distM(ts.lat, ts.lon, s2.lat, s2.lon)})
					} else if dist := distM(ts.lat, ts.lon, s2.lat, s2.lon); dist <= maxTransferWalkMeters {
						edges = append(edges, transferEdge{r2Idx: r2Idx, s2Idx: s2Idx, dist: dist})
					}
				}
			}
			edgesByStop[t1] = edges
		}
		r.transfers[r1Idx] = edgesByStop
	}
	r.isBuilt = true
}

// routeSlice is a leg polyline: raw[i:j] of a route's coordinates with the
// first and last points replaced by the stops'. It serializes exactly as the
// [][]float64 it stands for, without copying the route's points (cached
// plans hold many legs; the route coordinates are never modified).
type routeSlice struct {
	raw         [][]float64
	i, j        int // raw[i:j], at least two points
	first, last [2]float64
}

func (rs *routeSlice) Len() int { return rs.j - rs.i }

func (rs *routeSlice) At(k int) []float64 {
	switch k {
	case 0:
		return rs.first[:]
	case rs.Len() - 1:
		return rs.last[:]
	}
	return rs.raw[rs.i+k]
}

func (rs *routeSlice) WriteJSON(b *bytes.Buffer) {
	b.WriteByte('[')
	for k := 0; k < rs.Len(); k++ {
		if k > 0 {
			b.WriteByte(',')
		}
		writeJSON(b, rs.At(k))
	}
	b.WriteByte(']')
}

// polylineMeters sums the segment lengths of n points (at(k) is point k),
// skipping segments with a missing or non-finite latitude.
func polylineMeters(n int, at func(int) []float64) float64 {
	m := 0.0
	for p := 0; p < n-1; p++ {
		p1, p2 := at(p), at(p+1)
		if len(p1) > 0 && len(p2) > 0 && isFinite(p1[0]) && isFinite(p2[0]) {
			m += distM(p1[0], p1[1], p2[0], p2[1])
		}
	}
	return m
}

// sliceRoutePolyline returns a *routeSlice, or a two-point [][]float64 when
// the route has no usable stretch between the stops.
func (r *TransitRouter) sliceRoutePolyline(raw [][]float64, from, to *graphStop) any {
	fallback := [][]float64{{from.lat, from.lon}, {to.lat, to.lon}}
	if len(raw) < 2 {
		return fallback
	}
	closest := func(lat, lon float64, start int) int {
		best := start
		bestD := inf
		for i := start; i < len(raw); i++ {
			p := raw[i]
			if !isFinite(p[0]) || !isFinite(p[1]) {
				continue
			}
			if d := distM(lat, lon, p[0], p[1]); isFinite(d) && d < bestD {
				bestD, best = d, i
			}
		}
		return best
	}
	iStart := closest(from.lat, from.lon, 0)
	iEnd := closest(to.lat, to.lon, iStart)
	if iEnd+1-iStart < 2 {
		return fallback
	}
	return &routeSlice{raw: raw, i: iStart, j: iEnd + 1,
		first: [2]float64{from.lat, from.lon}, last: [2]float64{to.lat, to.lon}}
}

// stopCand is one origin/destination candidate: its JSON object plus the
// fields the planner reads back.
type stopCand struct {
	obj *Obj
	id  string
}

func stopLat(s *Obj) float64 { return parseFloatJS(coalesce(s.Get("lat"), s.Get("latitude"))) }
func stopLon(s *Obj) float64 { return parseFloatJS(coalesce(s.Get("lon"), s.Get("longitude"))) }

func walkMinutesFor(d float64) float64 {
	if d < 30 {
		return 0
	}
	return math.Max(1, jsRound(d/80))
}

func (r *TransitRouter) resolveStopCandidates(query any) ([]*stopCand, error) {
	t := r.t
	if t == nil || t.allStopsMap == nil || isNullish(query) {
		return nil, nil
	}
	all := t.allStopsMap
	if q, ok := query.(*Obj); ok && !q.IsUndef("lat") && !q.IsUndef("lon") {
		nLat, nLon := parseFloatJS(q.Get("lat")), parseFloatJS(q.Get("lon"))
		if !isFinite(nLat) || !isFinite(nLon) {
			return nil, nil
		}
		maxR := jsNumber(or(q.Get("radiusMeters"), 500.0))
		var nearby []*stopCand
		for _, k := range all.Keys() {
			raw, _ := all.Get(k)
			s, _ := raw.(*Obj)
			if s == nil {
				continue
			}
			sLat, sLon := stopLat(s), stopLon(s)
			if !isFinite(sLat) || !isFinite(sLon) {
				continue
			}
			d := distM(nLat, nLon, sLat, sLon)
			if isFinite(d) && d <= maxR {
				id := jsString(s.Get("id"))
				nearby = append(nearby, &stopCand{id: id, obj: O(
					"id", id, "shorthandId", reShorthand.ReplaceAllString(id, ""), "name", cleanName(s.Get("name")),
					"lat", sLat, "lon", sLon, "distanceMeters", jsRound(d), "walkingMinutes", walkMinutesFor(d),
					"isWalkPoint", true, "pointName", or(q.Get("name"), nil), "pointCoord", O("lat", nLat, "lon", nLon),
				)})
			}
		}
		sort.SliceStable(nearby, func(i, j int) bool {
			return nearby[i].obj.Num("distanceMeters") < nearby[j].obj.Num("distanceMeters")
		})
		if len(nearby) > 0 {
			if len(nearby) > 5 {
				nearby = nearby[:5]
			}
			return nearby, nil
		}
		nearest, err := r.findNearestStop(nLat, nLon, 800)
		if err != nil {
			return nil, err
		}
		if nearest != nil {
			nearest.obj.Set("isWalkPoint", true)
			nearest.obj.Set("pointName", or(q.Get("name"), nil))
			nearest.obj.Set("pointCoord", O("lat", nLat, "lon", nLon))
			return []*stopCand{nearest}, nil
		}
		return nil, nil
	}
	qStr := jsTrim(jsString(or(query, "")))
	if qStr == "" {
		return nil, nil
	}
	lower := jsLower(qStr)
	var base []*Obj
	if raw, ok := all.Get(qStr); ok {
		s, _ := raw.(*Obj)
		base = append(base, s)
	}
	if len(base) == 0 && reShortID.MatchString(qStr) {
		if raw, ok := all.Get("1" + padStart(qStr, 3, "0")); ok {
			s, _ := raw.(*Obj)
			base = append(base, s)
		}
	}
	for _, k := range all.Keys() {
		raw, _ := all.Get(k)
		s, _ := raw.(*Obj)
		if s == nil {
			continue
		}
		sName := jsLower(jsString(or(s.Get("name"), "")))
		if sName != "" && lower != "" && (strings.Contains(sName, lower) || strings.Contains(lower, sName)) {
			dup := false
			for _, b := range base {
				if b != nil && jsString(b.Get("id")) == jsString(s.Get("id")) {
					dup = true
					break
				}
			}
			if !dup {
				base = append(base, s)
			}
		}
	}
	if len(base) == 0 {
		return nil, nil
	}
	cands := newJSMap()
	reqObj := func(b *Obj) *Obj {
		id := jsString(b.Get("id"))
		return O("id", id, "shorthandId", reShorthand.ReplaceAllString(id, ""), "name", cleanName(b.Get("name")),
			"lat", stopLat(b), "lon", stopLon(b))
	}
	for _, b := range base {
		if b == nil {
			return nil, errTypeError
		}
		bID := jsString(b.Get("id"))
		if !cands.Has(bID) {
			ro := reqObj(b)
			cands.Set(bID, &stopCand{id: bID, obj: O("id", bID, "shorthandId", ro.Get("shorthandId"), "name", ro.Get("name"),
				"lat", ro.Get("lat"), "lon", ro.Get("lon"), "walkingMinutes", 0.0, "requestedStop", ro)})
		}
	}
	for _, b := range base {
		bLat, bLon := stopLat(b), stopLon(b)
		bClean := jsLower(cleanName(b.Get("name")))
		ro := reqObj(b)
		for _, k := range all.Keys() {
			raw, _ := all.Get(k)
			s, _ := raw.(*Obj)
			if s == nil {
				continue
			}
			sID := jsString(s.Get("id"))
			if cands.Has(sID) {
				continue
			}
			sClean := jsLower(cleanName(s.Get("name")))
			sLat, sLon := stopLat(s), stopLon(s)
			mk := func(dist float64) *stopCand {
				return &stopCand{id: sID, obj: O("id", sID, "shorthandId", reShorthand.ReplaceAllString(sID, ""),
					"name", cleanName(s.Get("name")), "lat", sLat, "lon", sLon, "distanceMeters", jsRound(dist),
					"walkingMinutes", walkMinutesFor(dist), "requestedStop", ro)}
			}
			if sClean != "" && sClean == bClean {
				cands.Set(sID, mk(distM(bLat, bLon, sLat, sLon)))
				continue
			}
			if isFinite(bLat) && isFinite(sLat) {
				if dist := distM(bLat, bLon, sLat, sLon); dist <= 150 {
					cands.Set(sID, mk(dist))
				}
			}
		}
	}
	out := make([]*stopCand, 0, cands.Len())
	for _, k := range cands.Keys() {
		v, _ := cands.Get(k)
		out = append(out, v.(*stopCand))
	}
	return out, nil
}

func (r *TransitRouter) findNearestStop(lat, lon, maxD float64) (*stopCand, error) {
	if r.t == nil || r.t.allStopsMap == nil || !isFinite(lat) || !isFinite(lon) {
		return nil, nil
	}
	var closest *stopCand
	minD := inf
	all := r.t.allStopsMap
	for _, k := range all.Keys() {
		raw, _ := all.Get(k)
		s, _ := raw.(*Obj)
		if s == nil {
			continue
		}
		sLat, sLon := stopLat(s), stopLon(s)
		if !isFinite(sLat) || !isFinite(sLon) {
			continue
		}
		d := distM(lat, lon, sLat, sLon)
		if isFinite(d) && d < minD && d <= maxD {
			name, ok := s.Get("name").(string)
			if !ok {
				return nil, errTypeError
			}
			minD = d
			id := jsString(s.Get("id"))
			closest = &stopCand{id: id, obj: O("id", id, "shorthandId", reShorthand.ReplaceAllString(id, ""),
				"name", reStopNumSuffix.ReplaceAllString(name, ""), "lat", sLat, "lon", sLon,
				"distanceMeters", jsRound(d), "walkingMinutes", math.Max(1, jsRound(d/80)))}
		}
	}
	return closest, nil
}
