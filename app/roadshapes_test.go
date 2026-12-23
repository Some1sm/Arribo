package main

import (
	"path/filepath"
	"testing"
)

// a -> b goes round by (41.5, 2.1); b -> c has no known road.
var (
	roadA, roadB, roadC = [2]float64{41.5, 2.0}, [2]float64{41.6, 2.1}, [2]float64{41.7, 2.1}
	roadTestIndex       = roadIndex{roadCell(roadA): {{From: roadA, To: roadB,
		Path: encodePolyline5([][2]float64{roadA, {41.5, 2.1}, roadB})}}}
)

func roadDirection(stops ...[2]float64) *rtLineDirection {
	d := &rtLineDirection{GeometryFromStops: true}
	for _, s := range stops {
		d.Stops = append(d.Stops, &rtLineStop{Lat: s[0], Lon: s[1]})
		d.Geometry = append(d.Geometry, s)
	}
	return d
}

func TestLinesWithoutAPathFollowTheRoad(t *testing.T) {
	d := roadDirection(roadA, roadB)
	roadTestIndex.follow(d)
	if len(d.Geometry) != 3 || !d.GeometryByRoad || !d.GeometryFromStops {
		t.Fatalf("a known road: %+v", d)
	}
	// The stop moved 20 m: the same road, up to where the stop is now.
	moved := [2]float64{41.60018, 2.1}
	d = roadDirection(roadA, moved)
	roadTestIndex.follow(d)
	if len(d.Geometry) != 3 || d.Geometry[2] != moved {
		t.Fatalf("a stop that moved a little: %+v", d.Geometry)
	}
	// An unknown piece stays straight, and the line says it is not by road.
	d = roadDirection(roadA, roadB, roadC)
	roadTestIndex.follow(d)
	if len(d.Geometry) != 4 || d.GeometryByRoad {
		t.Fatalf("an unknown piece: %+v", d)
	}
	// The way back is another road, and a published path is not touched.
	d = roadDirection(roadB, roadA)
	roadTestIndex.follow(d)
	if len(d.Geometry) != 2 || d.GeometryByRoad {
		t.Fatalf("the way back: %+v", d)
	}
	d = roadDirection(roadA, roadB)
	d.GeometryFromStops = false
	roadTestIndex.follow(d)
	if len(d.Geometry) != 2 {
		t.Fatalf("a published path was replaced: %+v", d)
	}
}

func TestOnlyBusesFollowTheRoad(t *testing.T) {
	prev := roadShapes
	roadShapes = func() roadIndex { return roadTestIndex }
	defer func() { roadShapes = prev }()
	for mode, want := range map[string]bool{"rail": false, "bus": true} {
		profiles := []rtLineProfile{{Code: "X", Directions: []rtLineDirection{*roadDirection(roadA, roadB)}}}
		p := profilesByCode(profiles, operatorInfo{ID: "x", Mode: mode})["X"]
		if p == nil || p.Directions[0].GeometryByRoad != want {
			t.Errorf("%s: by road is not %v: %+v", mode, want, p)
		}
	}
}

func TestFillJumps(t *testing.T) {
	path := [][2]float64{{41.499, 2.0}, roadA, roadB, {41.601, 2.1}}
	got := roadTestIndex.fillJumps(path)
	if len(got) != 5 || got[2] != [2]float64{41.5, 2.1} || got[4] != path[3] {
		t.Fatalf("filled: %v", got)
	}
	whole := [][2]float64{roadB, {41.601, 2.1}}
	if got := roadTestIndex.fillJumps(whole); len(got) != 2 {
		t.Fatalf("a path without jumps changed: %v", got)
	}
}

// The file in the repository: Barcelona - La Seu d'Urgell is a road, not a line.
func TestRoadShapesFile(t *testing.T) {
	idx, err := readRoadShapes(filepath.Join("..", "src", "data", "road_shapes.json"))
	if err != nil {
		t.Fatal(err)
	}
	road := idx.between([2]float64{41.3940659, 2.1829441}, [2]float64{42.3596077, 1.459905}, roadStopM)
	total := 0.0
	for i := 1; i < len(road); i++ {
		total += distM(road[i-1][0], road[i-1][1], road[i][0], road[i][1])
	}
	if len(road) < 200 || total < 140e3 || total > 220e3 {
		t.Fatalf("%d points, %.0f km", len(road), total/1000)
	}
}
