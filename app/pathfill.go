package main

// Published paths that do not fit their line. Renfe's path of the R15 ends at
// Riba-roja d'Ebre although some trains go on to Quinto, the one of the R2
// leaves out both its ends, and most of its paths run against the train. The
// stops beyond the end of a path are joined by the path of another line of the
// operator that goes the same way, or by the known track or road; where there
// is neither, the path ends where it was published.

import (
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
)

const (
	fillMissM   = 700.0 // a stop farther from the path is not on it
	fillNearM   = 250.0 // a borrowed path runs this near both stops
	fillDetour  = 1.8   // times the straight way
	fillDetourM = 500.0
)

var railShapes = sync.OnceValue(func() roadIndex {
	idx, err := readRoadShapes(filepath.Join(srcDataDir(), "rail_shapes.json"))
	if err != nil && !os.IsNotExist(err) {
		log.Printf("[GTFS] Could not load rail_shapes.json: %v", err)
	}
	return idx
})

type measuredPath struct {
	pts []LatLon
	cum []float64
}

func measurePath(path [][2]float64) measuredPath {
	m := measuredPath{make([]LatLon, len(path)), make([]float64, len(path))}
	for i, p := range path {
		m.pts[i] = LatLon{p[0], p[1]}
		if i > 0 {
			m.cum[i] = m.cum[i-1] + distM(path[i-1][0], path[i-1][1], p[0], p[1])
		}
	}
	return m
}

// nearest is how far s is from the path, and where along it.
func (m measuredPath) nearest(s rtLineStop) (off, along float64) {
	off = math.Inf(1)
	for i := 0; i+1 < len(m.pts); i++ {
		if _, d, a := segmentProjection(LatLon{s.Lat, s.Lon}, m.pts, m.cum, i); d < off {
			off, along = d, a
		}
	}
	return off, along
}

func (m measuredPath) at(along float64) [2]float64 {
	for i := 0; i+1 < len(m.pts); i++ {
		if along <= m.cum[i+1] {
			t := 0.0
			if l := m.cum[i+1] - m.cum[i]; l > 0 {
				t = math.Max(0, (along-m.cum[i])/l)
			}
			return [2]float64{m.pts[i].Lat + t*(m.pts[i+1].Lat-m.pts[i].Lat), m.pts[i].Lon + t*(m.pts[i+1].Lon-m.pts[i].Lon)}
		}
	}
	return [2]float64{m.pts[len(m.pts)-1].Lat, m.pts[len(m.pts)-1].Lon}
}

// cut is the path from one point along it to another, backwards if from > to.
func (m measuredPath) cut(from, to float64) [][2]float64 {
	lo, hi := math.Min(from, to), math.Max(from, to)
	out := [][2]float64{m.at(lo)}
	for i, c := range m.cum {
		if c > lo && c < hi {
			out = append(out, [2]float64{m.pts[i].Lat, m.pts[i].Lon})
		}
	}
	if out = append(out, m.at(hi)); from > to {
		return backwards(out)
	}
	return out
}

func backwards(path [][2]float64) [][2]float64 {
	out := make([][2]float64, len(path))
	for i, p := range path {
		out[len(path)-1-i] = p
	}
	return out
}

// pathFiller holds what a missing stretch can be taken from.
type pathFiller struct {
	paths  func() []measuredPath
	tracks []roadIndex
}

// between is the best known way from a to b, nil without one.
func (f *pathFiller) between(a, b rtLineStop) [][2]float64 {
	straight := distM(a.Lat, a.Lon, b.Lat, b.Lon)
	var best [][2]float64
	bestLen := straight*fillDetour + fillDetourM
	for _, m := range f.paths() {
		offA, from := m.nearest(a)
		if offA > fillNearM {
			continue
		}
		offB, to := m.nearest(b)
		if long := math.Abs(to-from) + offA + offB; offB <= fillNearM && long < bestLen {
			best, bestLen = m.cut(from, to), long
		}
	}
	for i := 0; best == nil && i < len(f.tracks); i++ {
		best = f.tracks[i].between([2]float64{a.Lat, a.Lon}, [2]float64{b.Lat, b.Lon}, roadStopM)
	}
	return best
}

// complete turns the path of a direction the way of its stops and leads it on
// to the stops beyond its ends.
func (f *pathFiller) complete(d *rtLineDirection) {
	n := len(d.Stops)
	if d.GeometryFromStops || n < 2 || len(d.Geometry) < 2 {
		return
	}
	m := measurePath(d.Geometry)
	first, last, up, down, before := -1, -1, 0, 0, 0.0
	along := make([]float64, n)
	for i, s := range d.Stops {
		off, a := m.nearest(s)
		if off > fillMissM {
			continue
		}
		if along[i] = a; first < 0 {
			first = i
		} else if a > before {
			up++
		} else if a < before {
			down++
		}
		last, before = i, a
	}
	if last <= first || (first == 0 && last == n-1 && down <= 4*up) {
		return
	}
	path := d.Geometry // shared with other directions: never changed in place
	if down > 4*up {
		path, m = backwards(path), measurePath(backwards(path))
		_, along[first] = m.nearest(d.Stops[first])
		_, along[last] = m.nearest(d.Stops[last])
	}
	var head, tail [][2]float64
	for i := first; i > 0; i-- {
		way := f.between(d.Stops[i-1], d.Stops[i])
		if way == nil {
			break
		}
		head = append(way, head...)
	}
	for i := last; i+1 < n; i++ {
		way := f.between(d.Stops[i], d.Stops[i+1])
		if way == nil {
			break
		}
		tail = append(tail, way...)
	}
	if head != nil || tail != nil {
		from, to := 0.0, m.cum[len(m.cum)-1]
		if head != nil {
			from = along[first]
		}
		if tail != nil {
			to = along[last]
		}
		if from >= to {
			return
		}
		path = append(append(head, m.cut(from, to)...), tail...)
		if len(path) > rtMaxShapePoints {
			path = simplifyPath(path, roadSimplifyTo)
		}
	}
	d.Geometry = path
}

func completePaths(profiles []rtLineProfile) []rtLineProfile {
	f := pathFiller{tracks: []roadIndex{railShapes(), roadShapes()}}
	f.paths = sync.OnceValue(func() (out []measuredPath) { // few timetables need it
		for _, p := range profiles {
			for _, d := range p.Directions {
				if !d.GeometryFromStops && len(d.Geometry) > 1 {
					out = append(out, measurePath(d.Geometry))
				}
			}
		}
		return out
	})
	for i := range profiles {
		for j := range profiles[i].Directions {
			f.complete(&profiles[i].Directions[j])
		}
	}
	return profiles
}
