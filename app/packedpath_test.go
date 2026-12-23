package main

import (
	"encoding/json"
	"testing"
)

// The Sagalés cache on disk holds paths in degrees. A version that packs them
// must read an older file, and leave one an older version can read.
func TestPackedPathIsSavedInDegrees(t *testing.T) {
	old := []byte(`{"DirID":1,"Coords":[[41.5381,2.44474],[-0.5,0]]}`)
	var dir sagalesDirMeta
	if err := json.Unmarshal(old, &dir); err != nil {
		t.Fatal(err)
	}
	if len(dir.Coords) != 2 || dir.Coords.at(0) != [2]float64{41.5381, 2.44474} || dir.Coords.at(1) != [2]float64{-0.5, 0} {
		t.Fatalf("read %v", dir.Coords)
	}
	saved, err := json.Marshal(dir)
	if err != nil {
		t.Fatal(err)
	}
	var before struct{ Coords [][2]float64 }
	if err := json.Unmarshal(saved, &before); err != nil || len(before.Coords) != 2 || before.Coords[0] != [2]float64{41.5381, 2.44474} {
		t.Fatalf("saved %s, %v", saved, err)
	}
	if b, _ := json.Marshal(sagalesDirMeta{}); string(b) == "" || json.Unmarshal(b, &dir) != nil || dir.Coords != nil {
		t.Fatalf("no path: %s gives %v", b, dir.Coords)
	}
}
