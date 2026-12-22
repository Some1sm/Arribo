package main

// Port of src/core/schedule/transitRouter.js and journeyTimeline.js: the
// "Com anar-hi" journey planner. Itineraries stay *Obj throughout because
// the source builds them with spreads and Object.assign, and the response's
// key order follows from that.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

type graphStop struct {
	obj      *Obj
	id, sh   string
	name     string
	lname    string // jsLower(name), compared per stop pair in buildCandidates
	lat, lon float64
	at       []float64 // {lat, lon}
}

func (s *graphStop) latLon() []float64 { return s.at }

const maxTransferWalkMeters = 160

type transferEdge struct {
	r2Idx int
	s2Idx int
	dist  float64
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
	stops          atomic.Pointer[stopIndex]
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
				gs := &graphStop{id: id, sh: reShorthand.ReplaceAllString(id, ""), name: name, lname: jsLower(name), lat: lat, lon: lon, at: []float64{lat, lon}}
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
			// A degree of latitude is over 111 km: too far already.
			if math.Abs(p[0]-lat)*111000 > bestD {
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

// planOptions are the options server.js passes to planJourney.
type planOptions struct {
	ctx                          context.Context
	originName, destName         any
	preference                   any
	walkingSpeed, maxWalkingDist any
	departureTime, departureDate any
	avisos                       any
}

var errTrim = errors.New("trim is not a function")

// trimStrict is v.trim(), which throws on anything but a string.
func trimStrict(v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", errTrim
	}
	return jsTrim(s), nil
}

func latLonOf(o *Obj) []float64       { return []float64{o.Num("lat"), o.Num("lon")} }
func gsLatLon(s *graphStop) []float64 { return []float64{s.lat, s.lon} }

// walkTo builds walkToFirstStop for candidate o boarding at first.
func walkTo(o *stopCand, first *graphStop, opt planOptions, origin any) (any, error) {
	if truthy(o.obj.Get("pointCoord")) && truthy(o.obj.Get("distanceMeters")) {
		rawV := or(or(or(o.obj.Get("pointName"), opt.originName), objectName(origin)), "")
		raw, err := trimStrict(rawV)
		if err != nil {
			return nil, err
		}
		fromName := "l'origen"
		if raw != "" && !reAllDigitsPl.MatchString(raw) {
			fromName = raw
		}
		pc := o.obj.ObjAt("pointCoord")
		dm := o.obj.Num("distanceMeters")
		return O("from", latLonOf(pc), "to", gsLatLon(first), "fromName", fromName, "toName", first.name,
			"distanceMeters", o.obj.Get("distanceMeters"),
			"walkingMinutes", or(o.obj.Get("walkingMinutes"), math.Max(1, jsRound(dm/80)))), nil
	}
	if rq := o.obj.ObjAt("requestedStop"); rq != nil && o.id != rq.Str("id") {
		var dist float64
		if dmv, isNum := o.obj.Get("distanceMeters").(float64); isNum && isFinite(dmv) {
			dist = dmv
		} else {
			dist = jsRound(distM(rq.Num("lat"), rq.Num("lon"), first.lat, first.lon))
		}
		return O("from", latLonOf(rq), "to", gsLatLon(first), "fromStop", rq, "toStop", first.obj,
			"fromName", rq.Get("name"), "toName", first.name, "distanceMeters", dist, "walkingMinutes", walkMinutesFor(dist)), nil
	}
	return nil, nil
}

func walkFrom(d *stopCand, last *graphStop, opt planOptions, destination any) (any, error) {
	if truthy(d.obj.Get("pointCoord")) && truthy(d.obj.Get("distanceMeters")) {
		rawV := or(or(or(d.obj.Get("pointName"), opt.destName), objectName(destination)), "")
		raw, err := trimStrict(rawV)
		if err != nil {
			return nil, err
		}
		toName := "la destinació"
		if raw != "" && !reAllDigitsPl.MatchString(raw) {
			toName = raw
		}
		pc := d.obj.ObjAt("pointCoord")
		dm := d.obj.Num("distanceMeters")
		return O("from", gsLatLon(last), "to", latLonOf(pc), "fromName", last.name, "toName", toName,
			"distanceMeters", d.obj.Get("distanceMeters"),
			"walkingMinutes", or(d.obj.Get("walkingMinutes"), math.Max(1, jsRound(dm/80)))), nil
	}
	if rq := d.obj.ObjAt("requestedStop"); rq != nil && d.id != rq.Str("id") {
		var dist float64
		if dmv, isNum := d.obj.Get("distanceMeters").(float64); isNum && isFinite(dmv) {
			dist = dmv
		} else {
			dist = jsRound(distM(last.lat, last.lon, rq.Num("lat"), rq.Num("lon")))
		}
		return O("from", gsLatLon(last), "to", latLonOf(rq), "fromStop", last.obj, "toStop", rq,
			"fromName", last.name, "toName", rq.Get("name"), "distanceMeters", dist, "walkingMinutes", walkMinutesFor(dist)), nil
	}
	return nil, nil
}

// objectName is (typeof x === 'object' ? x.name : ”).
func objectName(x any) any {
	switch v := x.(type) {
	case *Obj:
		return v.Get("name")
	case []any:
		return Undefined
	case nil:
		return Undefined // typeof null is 'object'; null.name throws, but origin is never null here
	}
	return ""
}

func walkMins(w any) float64 {
	if o, ok := w.(*Obj); ok {
		if v := o.Get("walkingMinutes"); truthy(v) {
			return jsNumber(v)
		}
	}
	return 0
}

func stopObjs(s []*graphStop) []any {
	out := make([]any, len(s))
	for i, x := range s {
		out[i] = x.obj
	}
	return out
}

func (r *TransitRouter) makeLeg(route *graphRoute, stops []*graphStop, ride float64) *Obj {
	first, last := stops[0], stops[len(stops)-1]
	dest := route.destName
	if dest == "" {
		dest = last.name
		if dest == "" {
			dest = "Destinació"
		}
	}
	n := float64(len(stops) - 1)
	return O(
		"lineId", route.lineID, "lineCode", route.lineCode, "lineColor", route.color, "color", route.color,
		"direction", route.direction, "destination", dest,
		"fromStop", first.obj, "toStop", last.obj, "intermediateStops", stopObjs(stops),
		"polyline", nil,
		"stopsCount", n, "stopCount", n,
		"durationMinutes", ride, "durationMins", ride, "travelTimeMins", ride,
	)
}

// planJourney runs on the server's event loop (walking routes await).
func (r *TransitRouter) planJourney(w *World, origin, destination any, opt planOptions) (*Obj, error) {
	if !r.isBuilt {
		r.buildGraph()
	}
	orig, err := r.resolveStopCandidates(origin)
	if err != nil {
		return nil, err
	}
	dest, err := r.resolveStopCandidates(destination)
	if err != nil {
		return nil, err
	}
	if len(orig) == 0 || len(dest) == 0 {
		msg := "No hem trobat la parada de destinació."
		if len(orig) == 0 {
			msg = "No hem trobat la parada d'origen."
		}
		return O("success", false, "error", msg, "itineraries", []any{}), nil
	}
	oq, dq := "", ""
	if s, ok := origin.(string); ok {
		oq = jsLower(jsTrim(s))
	}
	if s, ok := destination.(string); ok {
		dq = jsLower(jsTrim(s))
	}
	if (oq != "" && oq == dq) || orig[0].id == dest[0].id {
		return O("success", true, "originStop", orig[0].obj, "destStop", dest[0].obj,
			"message", "L'origen i la destinació són la mateixa parada.", "itineraries", []any{}), nil
	}
	cacheKey := candidateCacheKey(orig, dest)
	var candidates []cachedCandidate
	if v, ok := r.candidateCache.Get(cacheKey); ok {
		candidates = v.([]cachedCandidate)
	} else {
		candidates = r.buildCandidates(orig, dest)
		r.candidateCache.Set(cacheKey, candidates)
		if r.candidateCache.Len() > 32 {
			r.candidateCache.DeleteOldest()
		}
	}
	origByID := make(map[string]*stopCand, len(orig))
	for _, o := range orig {
		if _, ok := origByID[o.id]; !ok {
			origByID[o.id] = o
		}
	}
	destByID := make(map[string]*stopCand, len(dest))
	for _, d := range dest {
		if _, ok := destByID[d.id]; !ok {
			destByID[d.id] = d
		}
	}
	journeys, err := r.candidateJourneys(candidates, origByID, destByID, opt, origin, destination)
	if err != nil {
		return nil, err
	}
	times, journeys, err := timeJourneys(w, journeys, r.t, opt)
	if err != nil {
		return nil, err
	}
	itineraries := times.itineraries(journeys, opt)
	for _, itin := range itineraries {
		total := 0.0
		for _, l := range itin.Arr("legs") {
			leg := l.(*Obj)
			if leg.Get("polyline") == nil {
				fromObj := leg.ObjAt("fromStop")
				toObj := leg.ObjAt("toStop")
				if fromObj != nil && toObj != nil {
					fromStop := &graphStop{lat: fromObj.Num("lat"), lon: fromObj.Num("lon")}
					toStop := &graphStop{lat: toObj.Num("lat"), lon: toObj.Num("lon")}
					var raw [][]float64
					if route := r.routesByKey[leg.Str("lineId")+":"+leg.Str("direction")]; route != nil {
						raw = route.coords
					}
					leg.Set("polyline", r.sliceRoutePolyline(raw, fromStop, toStop))
				}
			}
			m := 0.0
			switch pl := leg.Get("polyline").(type) {
			case *routeSlice:
				m = polylineMeters(pl.Len(), pl.At)
			case [][]float64:
				m = polylineMeters(len(pl), func(k int) []float64 { return pl[k] })
			}
			if m < 100 && truthy(leg.Get("stopsCount")) {
				m = leg.Num("stopsCount") * 400
			}
			leg.Set("distanceMeters", jsRound(m))
			total += m
		}
		km := parseFloatJS(toFixed(total/1000, 1))
		grams := jsRound(km * 90)
		kg := parseFloatJS(toFixed(grams/1000, 2))
		formatted := "~" + numToString(grams) + " g"
		if grams >= 1000 {
			formatted = "~" + numToString(kg) + " kg"
		}
		itin.Set("transitDistanceKm", km)
		itin.Set("co2SavedGrams", grams)
		itin.Set("co2SavedKg", kg)
		itin.Set("co2Formatted", formatted)
		itin.Set("co2Label", "🌱 "+formatted+" CO₂ estalviats (aprox.)")
		itin.Set("co2BadgeHtml", "🌱 Estalvi aprox. "+formatted+" CO₂ respecte al cotxe")
		itin.Set("plannedDepartureTime", or(opt.departureTime, nil))
		itin.Set("plannedDepartureDate", or(opt.departureDate, nil))
		itin.Set("fare", itineraryFare(itin))
	}
	list := make([]any, len(itineraries))
	for i, x := range itineraries {
		list[i] = x
	}
	return O("success", true, "originStop", orig[0].obj, "destStop", dest[0].obj,
		"count", float64(len(itineraries)), "itineraries", list), nil
}

// ---------------------------------------------------------------- journeyTimeline

// resolveScheduledLocalTime converts a Europe/Madrid wall-clock time (1-indexed
// month) to UTC epoch milliseconds, rejecting nonexistent spring-forward gap
// times and disambiguating fall-back hours to their first (CEST) occurrence.
func resolveScheduledLocalTime(y, m, d, h, mi, s int) (float64, bool) {
	candidate := float64(localTimeToUtcDate(y, m-1, d, h, mi, s))
	matches := func(v float64) bool {
		k := getDateComponents(int64(v))
		return k.Year == y && k.Month == m && k.Day == d && k.Hour%24 == h && k.Minute == mi && k.Second == s
	}
	if !matches(candidate) {
		return 0, false
	}
	if matches(candidate - 3600000) {
		return candidate - 3600000, true
	}
	return candidate, true
}

// requestedInstant is the departure instant asked for, or now.
func requestedInstant(depDate, depTime any, now float64) (float64, error) {
	if !truthy(depDate) && !truthy(depTime) {
		return now, nil
	}
	c := getDateComponents(int64(now))
	date := depDate
	if !truthy(date) {
		date = itoa(c.Year) + "-" + padStart(itoa(c.Month), 2, "0") + "-" + padStart(itoa(c.Day), 2, "0")
	}
	clock := depTime
	if !truthy(clock) {
		clock = padStart(itoa(c.Hour%24), 2, "0") + ":" + padStart(itoa(c.Minute), 2, "0")
	}
	if !reIsoDate.MatchString(jsString(date)) || !reClockHM.MatchString(jsString(clock)) {
		return 0, errors.New("Data o hora no vàlida")
	}
	ds, ok := date.(string)
	if !ok {
		return 0, errors.New("date.split is not a function")
	}
	cs, ok := clock.(string)
	if !ok {
		return 0, errors.New("clock.split is not a function")
	}
	dp := strings.Split(ds, "-")
	cp := strings.Split(cs, ":")
	y, m, d := int(stringToNumber(dp[0])), int(stringToNumber(dp[1])), int(stringToNumber(dp[2]))
	h, mi := int(stringToNumber(cp[0])), int(stringToNumber(cp[1]))
	instant, ok := resolveScheduledLocalTime(y, m, d, h, mi, 0)
	if !ok {
		return 0, errors.New("Data o hora inexistent a Europe/Madrid")
	}
	return instant, nil
}

func objField(o *Obj, k string) *Obj {
	v, _ := o.Get(k).(*Obj)
	return v
}

func durationSecondsOf(o *Obj) float64 {
	if o == nil {
		return 0
	}
	v := o.Get("durationSeconds")
	if truthy(v) {
		return jsNumber(v)
	}
	return 0
}

// stopKeyNum is offsets[id] as Number.isFinite sees it.
func finiteOffset(m *Obj, id string) (float64, bool) {
	if m == nil {
		return 0, false
	}
	v, ok := m.Get(id).(float64)
	return v, ok && isFinite(v)
}

const (
	plannerBoardConcurrency = 6
	plannerShortlistLimit   = 8
	plannerWalkConcurrency  = 3
)

func approximateWalk(from, to []float64, speed float64) (*walkResult, error) {
	if !validLatLon(from) || !validLatLon(to) || !isFinite(speed) || speed <= 0 {
		return nil, errInvalidWalk
	}
	return buildApproximateWalk(from, to, distM(from[0], from[1], to[0], to[1]), speed), nil
}

func applyWalkResult(wo *Obj, res *walkResult) float64 {
	under := res.distanceMeters < 30
	wm, ds := 0.0, 0.0
	if !under {
		wm = math.Ceil(res.durationSeconds / 60)
		ds = res.durationSeconds
	}
	wo.Spread(res.toObj())
	wo.Set("durationSeconds", ds)
	wo.Set("walkingMinutes", wm)
	return res.distanceMeters
}

func walkLegKey(from, to []float64) string {
	return fmt.Sprintf("%.5f,%.5f->%.5f,%.5f", from[0], from[1], to[0], to[1])
}

// safeStopDepartures is the live board, only to be read, or nil when it fails.
func safeStopDepartures(trk *MataroTracker, stopID, lineID, direction string) (b *Obj) {
	defer func() {
		if r := recover(); r != nil {
			b = nil
		}
	}()
	b, _ = trk.stopDepartures(stopID, lineID, direction, nil)
	return b
}

func msUTC(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// stringIndexOf is list.findIndex(x => String(x) === id).
func stringIndexOf(list []any, id string) int {
	for i, x := range list {
		if jsString(x) == id {
			return i
		}
	}
	return -1
}

// includesStrict is list.includes(s) for a string s.
func includesStrict(list []any, s string) bool {
	for _, x := range list {
		if v, ok := x.(string); ok && v == s {
			return true
		}
	}
	return false
}

// mapKeyOf keys a Map by a primitive's identity (1 and "1" differ).
func mapKeyOf(v any) string {
	switch x := v.(type) {
	case string:
		return "s:" + x
	case float64:
		return "n:" + numToString(x)
	case nil:
		return "null"
	case undefinedT:
		return "undefined"
	case bool:
		if x {
			return "b:true"
		}
		return "b:false"
	}
	return "o:" + jsString(v)
}

const minRideSec = 180.0

func fallbackRideSec(leg *Obj) float64 {
	return math.Max(minRideSec, jsNumber(or(leg.Get("durationMinutes"), 3.0))*60)
}
