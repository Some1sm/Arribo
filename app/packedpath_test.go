package main

import (
	"math"
	"testing"
)

func TestPackedPathKeepsTheSourcesDecimals(t *testing.T) {
	pts := [][2]float64{{41.5381234, 2.4447891}, {41.53812, 2.4}, {-12.3456789, -179.9999999}, {0, 0}, {41.123456789012, 2.000000049}}
	d := rtLineDirection{Geometry: pts}
	op := &rtCatalogOp{Profiles: map[string]*rtLineProfile{"A": {Directions: []rtLineDirection{d}}, "B": nil}}
	op.packPaths()
	got := &op.Profiles["A"].Directions[0]
	if got.Geometry != nil || got.pathLen() != len(pts) {
		t.Fatalf("not packed: %d points, Geometry %v", got.pathLen(), got.Geometry)
	}
	for i, p := range got.path() {
		if i < 4 && p != pts[i] { // up to 7 decimals come back exactly the same
			t.Errorf("point %d is %v, was %v", i, p, pts[i])
		}
		if math.Abs(p[0]-pts[i][0]) > 5.1e-8 || math.Abs(p[1]-pts[i][1]) > 5.1e-8 {
			t.Errorf("point %d moved: %v, was %v", i, p, pts[i])
		}
		if got.pathAt(i) != p {
			t.Errorf("pathAt(%d) = %v, path gives %v", i, got.pathAt(i), p)
		}
	}
	// A path that is written later takes the place of the packed one.
	got.Geometry = [][2]float64{{1, 2}, {3, 4}, {5, 6}, {7, 8}, {9, 10}, {11, 12}}
	if len(got.path()) != 6 || got.pathLen() != 6 || got.pathAt(5) != [2]float64{11, 12} {
		t.Errorf("the packed path hides the new one")
	}
	if (&rtLineDirection{}).path() != nil {
		t.Error("a direction without a path has one")
	}
}
