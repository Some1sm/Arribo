package main

// The road between stops for bus lines whose operator publishes no path
// (GTFS without shapes): src/data/road_shapes.json, computed beforehand by
// scripts/road_shapes.js from OpenStreetMap (paths that end before their line
// does: pathfill.go). It is the way a bus most likely
// takes, not one the operator confirms, so a direction drawn with it still
// says GeometryFromStops: the line view labels it as estimated.

import (
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
)

const (
	roadStopM      = 50.0   // a stop may have moved this much since the road was computed
	roadJumpM      = 1500.0 // JUMP_M in the script
	roadJumpEndM   = 3.0
	roadMaxGap     = 0.1 // share of a direction that may stay straight
	roadCellDeg    = 0.001
	roadSimplifyTo = 0.0001 // degrees, as the published shapes
)

type roadSegment struct {
	From [2]float64 `json:"from"`
	To   [2]float64 `json:"to"`
	Path string     `json:"path"` // encoded polyline
}

type roadIndex map[[2]int][]roadSegment

func roadCell(p [2]float64) [2]int {
	return [2]int{int(math.Floor(p[0] / roadCellDeg)), int(math.Floor(p[1] / roadCellDeg))}
}

func readRoadShapes(path string) (roadIndex, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file struct{ Segments []roadSegment }
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, err
	}
	idx := make(roadIndex, len(file.Segments))
	for _, s := range file.Segments {
		c := roadCell(s.From)
		idx[c] = append(idx[c], s)
	}
	return idx, nil
}

var roadShapes = sync.OnceValue(func() roadIndex {
	idx, err := readRoadShapes(filepath.Join(srcDataDir(), "road_shapes.json"))
	if err != nil && !os.IsNotExist(err) {
		log.Printf("[GTFS] Could not load road_shapes.json: %v", err)
	}
	return idx
})

// between is the known road from a to b (both included), nil if there is none
// whose ends are within tolerance metres of them.
func (idx roadIndex) between(a, b [2]float64, tolerance float64) [][2]float64 {
	cell := roadCell(a)
	best, bestOff := "", math.Inf(1)
	for y := cell[0] - 1; y <= cell[0]+1; y++ {
		for x := cell[1] - 1; x <= cell[1]+1; x++ {
			for _, s := range idx[[2]int{y, x}] {
				da, db := distM(a[0], a[1], s.From[0], s.From[1]), distM(b[0], b[1], s.To[0], s.To[1])
				if da <= tolerance && db <= tolerance && da+db < bestOff {
					best, bestOff = s.Path, da+db
				}
			}
		}
	}
	road := decodePolyline(best)
	if len(road) < 2 {
		return nil
	}
	out := make([][2]float64, len(road))
	for i, p := range road {
		out[i] = [2]float64{p.Lat, p.Lon}
	}
	out[0], out[len(out)-1] = a, b
	return out
}

// follow draws a direction without a published path along the roads between
// its stops. A pair of stops without a known road stays a straight line; with
// more than a few of those the direction does not count as drawn by road.
func (idx roadIndex) follow(d *rtLineDirection) {
	if !d.GeometryFromStops || len(d.Stops) < 2 || len(idx) == 0 {
		return
	}
	at := func(i int) [2]float64 { return [2]float64{d.Stops[i].Lat, d.Stops[i].Lon} }
	path, straight, total := [][2]float64{at(0)}, 0.0, 0.0
	for i := 1; i < len(d.Stops); i++ {
		if at(i) == at(i-1) {
			continue
		}
		gap := distM(at(i - 1)[0], at(i - 1)[1], at(i)[0], at(i)[1])
		total += gap
		road := idx.between(at(i-1), at(i), roadStopM)
		if road == nil {
			straight += gap
			path = append(path, at(i))
			continue
		}
		path = append(path, road[1:]...)
	}
	if len(path) > rtMaxShapePoints {
		path = simplifyPath(path, roadSimplifyTo)
	}
	d.Geometry, d.GeometryByRoad = path, straight <= total*roadMaxGap
}

// followRoads does it for every direction of a bus line.
func followRoads(prof *rtLineProfile) *rtLineProfile {
	for i := range prof.Directions {
		roadShapes().follow(&prof.Directions[i])
	}
	return prof
}

// ldRailShapes are the railway paths of Renfe's long-distance trains, which
// publish none (scripts/ld_rail_shapes.js). Each is good both ways.
var ldRailShapes = sync.OnceValue(func() roadIndex {
	idx, err := readRoadShapes(filepath.Join(srcDataDir(), "renfe_ld_shapes.json"))
	if err != nil && !os.IsNotExist(err) {
		log.Printf("[GTFS] Could not load renfe_ld_shapes.json: %v", err)
	}
	return idx.bothWays()
})

// bothWays adds every segment turned round.
func (idx roadIndex) bothWays() roadIndex {
	out := roadIndex{}
	for cell, segments := range idx {
		out[cell] = append(out[cell], segments...)
		for _, s := range segments {
			path := decodePolyline(s.Path)
			turned := make([][2]float64, len(path))
			for i, p := range path {
				turned[len(path)-1-i] = [2]float64{p.Lat, p.Lon}
			}
			back := roadSegment{From: s.To, To: s.From, Path: encodePolyline5(turned)}
			out[roadCell(back.From)] = append(out[roadCell(back.From)], back)
		}
	}
	return out
}

// profilesByCode indexes the profiles of a timetable; a bus follows the road.
func profilesByCode(profiles []rtLineProfile, info operatorInfo) map[string]*rtLineProfile {
	out := make(map[string]*rtLineProfile, len(profiles))
	for i := range profiles {
		p := &profiles[i]
		if routeModeFor(info, p.Code) == "bus" {
			followRoads(p)
		} else if info.ID == renfeLDAgencyID {
			for j := range p.Directions {
				ldRailShapes().follow(&p.Directions[j])
			}
		}
		out[p.Code] = p
	}
	return out
}

// fillJumps puts the road into the holes of a published path.
func (idx roadIndex) fillJumps(pts [][2]float64) [][2]float64 {
	if len(idx) == 0 {
		return pts
	}
	var out [][2]float64
	copied := 0
	for i := 1; i < len(pts); i++ {
		if distM(pts[i-1][0], pts[i-1][1], pts[i][0], pts[i][1]) <= roadJumpM {
			continue
		}
		if road := idx.between(pts[i-1], pts[i], roadJumpEndM); road != nil {
			out = append(append(out, pts[copied:i]...), road[1:len(road)-1]...)
			copied = i
		}
	}
	if out == nil {
		return pts
	}
	return append(out, pts[copied:]...)
}
