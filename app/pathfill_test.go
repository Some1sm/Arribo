package main

import (
	"math"
	"math/rand"
	"path/filepath"
	"slices"
	"testing"
)

// Stations every 0.1 degrees along a parallel; line A's path covers 1 to 3.
func fillStops(from, to int) (out []*rtLineStop) {
	step := 1
	if to < from {
		step = -1
	}
	for i := from; i != to+step; i += step {
		out = append(out, &rtLineStop{Lat: 41, Lon: 1 + float64(i)/10})
	}
	return out
}

func fillPath(from, to int, lat float64) (out [][2]float64) {
	for _, s := range fillStops(from, to) {
		out = append(out, [2]float64{lat, s.Lon})
	}
	return out
}

func fillLine(code string, stops []*rtLineStop, path [][2]float64) rtLineProfile {
	return rtLineProfile{Code: code, Directions: []rtLineDirection{{Stops: stops, Geometry: path}}}
}

func ends(p rtLineProfile) (from, to, km float64) {
	m := measurePath(p.Directions[0].Geometry)
	return m.pts[0].Lon, m.pts[len(m.pts)-1].Lon, m.cum[len(m.cum)-1] / 1000
}

func TestAPathGoesOnToTheStopsBeyondItsEnds(t *testing.T) {
	prev := railShapes
	railShapes = func() roadIndex {
		a, b := [2]float64{41, 1.5}, [2]float64{41, 1.6}
		return roadIndex{roadCell(a): {{From: a, To: b, Path: encodePolyline5([][2]float64{a, {41.01, 1.55}, b})}}}
	}
	t.Cleanup(func() { railShapes = prev })
	short := fillPath(1, 3, 41)
	got := completePaths([]rtLineProfile{
		fillLine("A", fillStops(0, 7), short),                   // borrows 0-1 and 3-5, has the track 5-6, nothing for 6-7
		fillLine("B", fillStops(5, 0), fillPath(5, 0, 41.0005)), // the other way, 55 m beside
		fillLine("C", fillStops(3, 1), short),                   // published against its stops
		fillLine("D", fillStops(1, 3), short),
		fillLine("E", fillStops(20, 22), short), // another place altogether
	})
	near := func(name string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 0.02*math.Abs(want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	from, to, km := ends(got[0])
	near("start of A", from, 1.0)
	near("end of A", to, 1.6)
	near("length of A", km, 6*8.4)
	from, to, _ = ends(got[2])
	if from != 1.3 || to != 1.1 {
		t.Errorf("C runs from %v to %v, against its stops", from, to)
	}
	for _, i := range []int{3, 4} {
		if g := got[i].Directions[0].Geometry; len(g) != 3 || g[0] != short[0] || g[2] != short[2] {
			t.Errorf("the path of %s changed: %v", got[i].Code, g)
		}
	}
}

// Sagalés 250, Sitges on demand: the path of a trip that skips some stops.
func TestAPathGoesThroughTheStopsItSkips(t *testing.T) {
	prev := roadShapes
	stops := fillStops(0, 4)
	stops[2].Lat = 41.05 // 5.5 km off the way
	roadShapes = func() roadIndex {
		idx := roadIndex{}
		for i := 1; i < 3; i++ {
			a, b := [2]float64{stops[i].Lat, stops[i].Lon}, [2]float64{stops[i+1].Lat, stops[i+1].Lon}
			idx[roadCell(a)] = append(idx[roadCell(a)], roadSegment{From: a, To: b, Path: encodePolyline5([][2]float64{a, b})})
		}
		return idx
	}
	t.Cleanup(func() { roadShapes = prev })
	path := fillPath(0, 4, 41)
	got := completePaths([]rtLineProfile{
		fillLine("A", stops, path),
		fillLine("B", append(fillStops(0, 1), &rtLineStop{Lat: 41.05, Lon: 1.3}, &rtLineStop{Lat: 41, Lon: 1.4}), path), // no road known
	})
	m := measurePath(got[0].Directions[0].Geometry)
	for i, s := range stops {
		if off, _ := m.nearest(s); off > 1 {
			t.Errorf("stop %d is %.0f m off the path", i, off)
		}
	}
	if _, at := m.nearest(stops[3]); math.Abs(at-m.cum[len(m.cum)-1]*3/4) > 2000 {
		t.Errorf("the path passes the fourth stop at %.0f of %.0f m", at, m.cum[len(m.cum)-1])
	}
	if g := got[1].Directions[0].Geometry; !slices.Equal(g, path) {
		t.Errorf("a path changed without a road to put in: %v", g)
	}
	if path[2] != [2]float64{41, 1.2} {
		t.Error("the shared path was changed in place")
	}
}

// FGC's path of the L8 goes on where no train of the line does.
func TestAPathEndsWithItsLine(t *testing.T) {
	long := fillPath(0, 9, 41)
	line := func(all []*rtLineStop) (from, to float64) {
		got := []rtLineProfile{fillLine("L8", fillStops(3, 5), long)}
		trimPaths(got, func([]string) map[string][]*rtLineStop { return map[string][]*rtLineStop{"L8": all} })
		from, to, _ = ends(got[0])
		return from, to
	}
	if from, to := line(fillStops(3, 5)); math.Abs(from-1.3) > 1e-6 || math.Abs(to-1.5) > 1e-6 {
		t.Errorf("the path runs from %v to %v, its line from 1.3 to 1.5", from, to)
	}
	if from, to := line(fillStops(3, 8)); math.Abs(from-1.3) > 1e-6 || to != 1.9 {
		t.Errorf("other trips go on to 1.8: the path runs from %v to %v", from, to)
	}
	if from, to := line(nil); from != 1 || to != 1.9 {
		t.Errorf("without the stops of the line nothing may go: %v to %v", from, to)
	}
}

func TestTheR15HasATrackToQuinto(t *testing.T) {
	idx, err := readRoadShapes(filepath.Join("..", "src", "data", "rail_shapes.json"))
	if err != nil {
		t.Fatal(err)
	}
	stations := [][2]float64{{41.24856, 0.48103}, {41.22506, 0.3511}, {41.21379, 0.24247}, {41.23441, 0.14328}, {41.23974, -0.0427},
		{41.18218, -0.36876}, {41.2244, -0.43859}, {41.32054, -0.42711}, {41.41953, -0.49067}}
	for i := 1; i < len(stations); i++ {
		if len(idx.between(stations[i-1], stations[i], roadStopM)) < 3 || len(idx.between(stations[i], stations[i-1], roadStopM)) < 3 {
			t.Errorf("no track between %v and %v", stations[i-1], stations[i])
		}
	}
}

// Skipping the far parts of a path gives what measuring every segment gives.
func TestNearestSkipsOnlyWhatIsFarther(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	for range 300 {
		n := 2 + rnd.Intn(120)
		path := make([][2]float64, n)
		lat, lon := 41.5, 2.4
		for i := range path {
			lat, lon = lat+(rnd.Float64()-0.5)*0.004, lon+(rnd.Float64()-0.5)*0.004
			path[i] = [2]float64{lat, lon}
		}
		m := measurePath(path)
		s := &rtLineStop{Lat: 41.5 + (rnd.Float64()-0.5)*0.03, Lon: 2.4 + (rnd.Float64()-0.5)*0.03}
		off, along := math.Inf(1), 0.0
		for i := 0; i+1 < n; i++ {
			if _, d, a := segmentProjection(LatLon{s.Lat, s.Lon}, m.pts, m.cum, i); d < off {
				off, along = d, a
			}
		}
		if o, a := m.nearest(s); o != off || a != along {
			t.Fatalf("nearest = %v at %v, want %v at %v", o, a, off, along)
		}
		near := math.Max(off+30, 60)
		first, last := along, along
		for i := 0; i+1 < n; i++ {
			if _, d, a := segmentProjection(LatLon{s.Lat, s.Lon}, m.pts, m.cum, i); d <= near {
				first, last = math.Min(first, a), math.Max(last, a)
			}
		}
		if f, l := m.passes(s); f != first || l != last {
			t.Fatalf("passes = %v, %v, want %v, %v", f, l, first, last)
		}
		o, a := m.nearestWithin(s, fillNearM)
		if off <= fillNearM && (o != off || a != along) || off > fillNearM && o <= fillNearM {
			t.Fatalf("nearestWithin = %v at %v, want %v at %v", o, a, off, along)
		}
	}
}
