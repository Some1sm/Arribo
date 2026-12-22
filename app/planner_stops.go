package main

// Finding the stops a trip can start and end at.

import (
	"math"
	"sort"
	"strings"
)

// stopCand is one origin/destination candidate: its JSON object plus the
// fields the planner reads back.
type stopCand struct {
	obj *Obj
	id  string
}

func stopLat(s *Obj) float64 { return parseFloatJS(coalesce(s.Get("lat"), s.Get("latitude"))) }
func stopLon(s *Obj) float64 { return parseFloatJS(coalesce(s.Get("lon"), s.Get("longitude"))) }

// listedStop is a stop with what a search compares, worked out once.
type listedStop struct {
	obj       *Obj
	id, sh    string
	name      string // without its number suffix
	lower     string // name in lower case
	fullLower string // the published name in lower case
	lat, lon  float64
}

type stopIndex struct {
	of   *JSMap
	size int
	list []listedStop
}

// stopList is the tracker's stops, in its order.
func (r *TransitRouter) stopList() []listedStop {
	all := r.t.allStopsMap
	if x := r.stops.Load(); x != nil && x.of == all && x.size == all.Len() {
		return x.list
	}
	x := &stopIndex{of: all, size: all.Len(), list: make([]listedStop, 0, all.Len())}
	for _, k := range all.Keys() {
		raw, _ := all.Get(k)
		s, _ := raw.(*Obj)
		if s == nil {
			continue
		}
		id, name := jsString(s.Get("id")), cleanName(s.Get("name"))
		x.list = append(x.list, listedStop{obj: s, id: id, sh: reShorthand.ReplaceAllString(id, ""), name: name,
			lower: jsLower(name), fullLower: jsLower(jsString(or(s.Get("name"), ""))), lat: stopLat(s), lon: stopLon(s)})
	}
	r.stops.Store(x)
	return x.list
}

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
	all, stops := t.allStopsMap, r.stopList()
	if q, ok := query.(*Obj); ok && !q.IsUndef("lat") && !q.IsUndef("lon") {
		nLat, nLon := parseFloatJS(q.Get("lat")), parseFloatJS(q.Get("lon"))
		if !isFinite(nLat) || !isFinite(nLon) {
			return nil, nil
		}
		maxR := jsNumber(or(q.Get("radiusMeters"), 500.0))
		var nearby []*stopCand
		for i := range stops {
			s := &stops[i]
			sLat, sLon := s.lat, s.lon
			if !isFinite(sLat) || !isFinite(sLon) {
				continue
			}
			d := distM(nLat, nLon, sLat, sLon)
			if isFinite(d) && d <= maxR {
				id := s.id
				nearby = append(nearby, &stopCand{id: id, obj: O(
					"id", id, "shorthandId", s.sh, "name", s.name,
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
	for i := range stops {
		s, sName := &stops[i], stops[i].fullLower
		if sName != "" && lower != "" && (strings.Contains(sName, lower) || strings.Contains(lower, sName)) {
			dup := false
			for _, b := range base {
				if b != nil && jsString(b.Get("id")) == s.id {
					dup = true
					break
				}
			}
			if !dup {
				base = append(base, s.obj)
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
		for i := range stops {
			s := &stops[i]
			sID, sClean, sLat, sLon := s.id, s.lower, s.lat, s.lon
			if cands.Has(sID) {
				continue
			}
			mk := func(dist float64) *stopCand {
				return &stopCand{id: sID, obj: O("id", sID, "shorthandId", s.sh,
					"name", s.name, "lat", sLat, "lon", sLon, "distanceMeters", jsRound(dist),
					"walkingMinutes", walkMinutesFor(dist), "requestedStop", ro)}
			}
			if sClean != "" && sClean == bClean {
				cands.Set(sID, mk(distM(bLat, bLon, sLat, sLon)))
				continue
			}
			// A degree of latitude is over 111 km.
			if isFinite(bLat) && isFinite(sLat) && !(math.Abs(bLat-sLat)*111000 > 150) {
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
	stops := r.stopList()
	for i := range stops {
		s := &stops[i]
		sLat, sLon := s.lat, s.lon
		if !isFinite(sLat) || !isFinite(sLon) {
			continue
		}
		d := distM(lat, lon, sLat, sLon)
		if isFinite(d) && d < minD && d <= maxD {
			name, ok := s.obj.Get("name").(string)
			if !ok {
				return nil, errTypeError
			}
			minD = d
			closest = &stopCand{id: s.id, obj: O("id", s.id, "shorthandId", s.sh,
				"name", reStopNumSuffix.ReplaceAllString(name, ""), "lat", sLat, "lon", sLon,
				"distanceMeters", jsRound(d), "walkingMinutes", math.Max(1, jsRound(d/80)))}
		}
	}
	return closest, nil
}
