package main

import (
	"encoding/json"
	"math"
)

// packedPath is a drawn path that stays in memory: points of [lat, lon] in
// ten-millionths of a degree (about a centimetre), in half the room of two
// floats. The sources give 5 to 7 decimals; what some write after that is noise.
type packedPath [][2]int32

const packedPerDegree = 1e7

func packPath(pts [][2]float64) packedPath {
	if pts == nil {
		return nil
	}
	out := make(packedPath, len(pts))
	for i, p := range pts {
		out[i] = [2]int32{int32(math.Round(p[0] * packedPerDegree)), int32(math.Round(p[1] * packedPerDegree))}
	}
	return out
}

// A saved path is in degrees, as before paths were packed: a file written by
// one version is read right by the other.
func (p packedPath) MarshalJSON() ([]byte, error) { return json.Marshal(p.points()) }

func (p *packedPath) UnmarshalJSON(b []byte) error {
	var pts [][2]float64
	if err := json.Unmarshal(b, &pts); err != nil {
		return err
	}
	*p = packPath(pts)
	return nil
}

func (p packedPath) at(i int) [2]float64 {
	return [2]float64{float64(p[i][0]) / packedPerDegree, float64(p[i][1]) / packedPerDegree}
}

// points gives a new list, which the caller may change.
func (p packedPath) points() [][2]float64 {
	if p == nil {
		return nil
	}
	out := make([][2]float64, len(p))
	for i := range p {
		out[i] = p.at(i)
	}
	return out
}

// path is the direction's drawn path. Only the code that builds a path writes
// Geometry; the rest reads it here, because a published one may be packed.
func (d *rtLineDirection) path() [][2]float64 {
	if d.Geometry != nil {
		return d.Geometry
	}
	return d.packed.points()
}

func (d *rtLineDirection) pathLen() int {
	if d.Geometry != nil {
		return len(d.Geometry)
	}
	return len(d.packed)
}

func (d *rtLineDirection) pathAt(i int) [2]float64 {
	if d.Geometry != nil {
		return d.Geometry[i]
	}
	return d.packed.at(i)
}

// packPaths packs the paths of a catalog that is about to be published.
func (op *rtCatalogOp) packPaths() *rtCatalogOp {
	for _, p := range op.Profiles {
		if p == nil {
			continue
		}
		for i := range p.Directions {
			if d := &p.Directions[i]; d.Geometry != nil {
				d.packed, d.Geometry = packPath(d.Geometry), nil
			}
		}
	}
	return op
}
