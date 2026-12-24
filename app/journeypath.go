package main

// Where a ride goes and where it calls, for the map. The catalogue has one path for each
// line and direction, ready to use. A bus that takes another way, or that starts where
// the others only pass, is not on it: then it is the path of its own trip in the
// timetable, or the stops it calls at when the file has none.

import (
	"context"
	"maps"
	"math"
	"slices"

	"arribo/internal/sqlitec"
)

const (
	legPathOffM = 400.0 // how far from its path a stop can be and still be on it
	legPathAtM  = 60.0  // nearer than this makes no difference
	legPathSame = 180.0 // two stops as near as this are the same one in two files
	legPathWays = 500   // the ways between two stops that are kept of an operator
)

type legPath struct {
	stops   []railStop // between its ends
	points  []any      // [lat, lon]
	guessed bool       // not the road, but from stop to stop
}

func latLonPoint(lat, lon float64) []any { return []any{lat, lon} }

func (n *netTimetable) pathOf(ctx context.Context, r *journeyRide, l *railLeg) (*legPath, error) {
	calls := n.stopsOf(&n.patterns[r.pattern])[r.board : r.alight+1]
	w := &legPath{}
	for _, c := range calls[1 : len(calls)-1] {
		w.stops = append(w.stops, n.stops.all[c])
	}
	same, seen := true, 0
	_, points, guessed := railLegGeometryAndStops(l.Agency, l.Line, l.BoardStop, l.AlightStop, l.BoardLat, l.BoardLon, l.AlightLat, l.AlightLon,
		func(id, _ string, lat, lon float64) *Obj {
			same = same && seen < len(w.stops) && (w.stops[seen].id == id || distM(w.stops[seen].lat, w.stops[seen].lon, lat, lon) < legPathSame)
			seen++
			return nil
		}, latLonPoint)
	if !guessed && same && seen == len(w.stops) {
		w.points = points
		return w, nil
	}
	own, err := n.ownPath(ctx, r.trip)
	if err != nil {
		return nil, err
	}
	if part := pathBetween(own, l.BoardLat, l.BoardLon, l.AlightLat, l.AlightLon); part != nil {
		w.points = append(w.points, latLonPoint(l.BoardLat, l.BoardLon))
		for _, p := range simplifyPath(part, roadSimplifyTo) {
			w.points = append(w.points, latLonPoint(p[0], p[1]))
		}
		w.points = append(w.points, latLonPoint(l.AlightLat, l.AlightLon))
		return w, nil
	}
	if !guessed && w.goesBy(points) {
		w.points = points
		return w, nil
	}
	n.byNeighbours(w, calls)
	if kind := n.routes[n.patterns[r.pattern].route].kind; kind != 1 && kind != 2 {
		w.guessed = true // a bus can take another road than the one that is known
	}
	if len(w.points) <= len(calls) && len(points) > len(w.points) {
		w.points, w.guessed = points, true // no way is known: by stations this one does not call at
	}
	return w, nil
}

// goesBy is whether a path goes by all the stops.
func (w *legPath) goesBy(points []any) bool {
	at := func(i int) [2]float64 { p := points[i].([]any); return [2]float64{p[0].(float64), p[1].(float64)} }
	for _, s := range w.stops {
		on := false
		for i := 0; i+1 < len(points) && !on; i++ {
			m, _ := offPath(at(i), at(i+1), s.lat, s.lon)
			on = m <= legPathOffM
		}
		if !on {
			return false
		}
	}
	return true
}

// byNeighbours goes from stop to stop, by the way another line of the operator takes there
// or by the known track or road (pathfill.go).
func (n *netTimetable) byNeighbours(w *legPath, calls []uint16) {
	last := -1
	for _, c := range calls {
		s := &n.stops.all[c]
		if s.lat == 0 && s.lon == 0 {
			continue
		}
		if last >= 0 {
			way := n.wayBetween(uint16(last), c)
			w.guessed = w.guessed || way == nil
			for _, p := range way {
				w.points = append(w.points, latLonPoint(p[0], p[1]))
			}
		}
		w.points = append(w.points, latLonPoint(s.lat, s.lon))
		last = int(c)
	}
	w.guessed = w.guessed || len(w.points) < 2
}

// wayBetween is the known way between two stops, nil without one.
func (n *netTimetable) wayBetween(a, b uint16) [][2]float64 {
	var op *rtCatalogOp
	if v, ok := rtCatalog.Load(n.agency); ok {
		op, _ = v.(*rtCatalogOp)
	}
	n.mu.Lock()
	if n.filler == nil || n.fillerOf != op {
		var profiles []*rtLineProfile
		if op != nil {
			for _, code := range slices.Sorted(maps.Keys(op.Profiles)) {
				if p := op.Profiles[code]; p != nil {
					profiles = append(profiles, p)
				}
			}
		}
		n.filler, n.fillerOf, n.ways = newPathFiller(profiles), op, nil
	}
	filler := n.filler
	way, known := n.ways[[2]uint16{a, b}]
	n.mu.Unlock()
	if known {
		return way
	}
	from, to := &n.stops.all[a], &n.stops.all[b]
	// The file does not say which rides of Rodalies are buses in place of a train. Those
	// go far without a stop, and not by the track.
	if n.agency != "renfe_rodalies" || distM(from.lat, from.lon, to.lat, to.lon) < 12000 {
		way = filler.between(&rtLineStop{ID: from.id, Lat: from.lat, Lon: from.lon}, &rtLineStop{ID: to.id, Lat: to.lat, Lon: to.lon})
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.filler != filler {
		return way // of a catalogue replaced meanwhile
	}
	if n.ways == nil || len(n.ways) >= legPathWays {
		n.ways = map[[2]uint16][][2]float64{}
	}
	n.ways[[2]uint16{a, b}] = way
	return way
}

// ownPath is the path of a trip in its timetable, nil when it has none.
func (n *netTimetable) ownPath(ctx context.Context, trip int32) (out [][2]float64, err error) {
	err = eachRow(ctx, n.tt.db, `SELECT lat, lon FROM shapes WHERE shape_id = (SELECT shape_id FROM trips WHERE rowid = ?) ORDER BY seq`, []any{int64(n.trips[trip].row)}, func(w *sqlitec.Row) bool {
		out = append(out, [2]float64{w.Float(0), w.Float(1)})
		return true
	})
	return out, err
}

// pathBetween is the part of a path from one place to another further on, nil when it does
// not go by both. A path may go by a place twice: the shortest part counts.
func pathBetween(path [][2]float64, fromLat, fromLon, toLat, toLon float64) [][2]float64 {
	near, nearM := 0.0, math.Inf(1) // along the path, counted in its points
	first, last, least := 0.0, -1.0, math.Inf(1)
	for i := 0; i+1 < len(path); i++ {
		m, t := offPath(path[i], path[i+1], fromLat, fromLon)
		if m = max(legPathAtM, m); m <= nearM {
			near, nearM = float64(i)+t, m
		}
		m, t = offPath(path[i], path[i+1], toLat, toLon)
		if at := float64(i) + t; at > near && nearM <= legPathOffM && m <= legPathOffM && nearM+max(legPathAtM, m) < least {
			first, last, least = near, at, nearM+max(legPathAtM, m)
		}
	}
	if last < 0 {
		return nil
	}
	at := func(along float64) [2]float64 {
		i := min(int(along), len(path)-2)
		a, b, t := path[i], path[i+1], along-float64(i)
		return [2]float64{a[0] + t*(b[0]-a[0]), a[1] + t*(b[1]-a[1])}
	}
	out := [][2]float64{at(first)}
	for i := int(first) + 1; float64(i) < last; i++ {
		out = append(out, path[i])
	}
	return append(out, at(last))
}

// offPath is how far a place is from the straight line between two points, in metres, and
// how far along it, from 0 to 1.
func offPath(a, b [2]float64, lat, lon float64) (metres, along float64) {
	k := math.Cos(toRad(lat))
	x, y := (b[1]-a[1])*k, b[0]-a[0]
	px, py := (lon-a[1])*k, lat-a[0]
	if l := x*x + y*y; l > 0 {
		along = min(max(0, (px*x+py*y)/l), 1)
	}
	return math.Hypot(px-along*x, py-along*y) * 111195, along
}
