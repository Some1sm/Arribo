package main

// Walks between stops that are near each other on the map but not on foot, for a
// river, a motorway or the railway between them: src/data/stop_walks.json, worked out
// beforehand by scripts/stop_walks.js from OpenStreetMap. All others are taken to be a
// quarter longer than the straight line (streetWalkDetour).

import (
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
)

const (
	stopWalkCells = 1e4  // the file's places are to a ten-thousandth of a degree
	stopWalkOffM  = 25.0 // a stop may have moved this much since
	stopWalkNone  = math.MaxUint16
	stopWalkFarM  = 3000.0 // FAR_M in the script: without a way there is none shorter
)

// stopWalks numbers the places of the file, and has the metres on foot by the numbers
// of two of them, the lower first.
type stopWalks struct {
	places map[[2]int32]uint32
	metres map[uint64]uint16
}

func stopWalkCell(lat, lon float64) [2]int32 {
	return [2]int32{int32(math.Round(lat * stopWalkCells)), int32(math.Round(lon * stopWalkCells))}
}

func readStopWalks(path string) (*stopWalks, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file struct{ Walks [][5]*float64 }
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, err
	}
	w := &stopWalks{map[[2]int32]uint32{}, make(map[uint64]uint16, len(file.Walks))}
	place := func(lat, lon *float64) uint32 {
		if lat == nil || lon == nil {
			return 0
		}
		c := stopWalkCell(*lat, *lon)
		if w.places[c] == 0 {
			w.places[c] = uint32(len(w.places) + 1)
		}
		return w.places[c]
	}
	for _, l := range file.Walks {
		metres := uint16(stopWalkNone)
		if l[4] != nil {
			metres = uint16(min(max(0, *l[4]), stopWalkNone-1))
		}
		w.metres[stopWalkKey(place(l[0], l[1]), place(l[2], l[3]))] = metres
	}
	return w, nil
}

func stopWalkKey(a, b uint32) uint64 { return uint64(min(a, b))<<32 | uint64(max(a, b)) }

var knownStopWalks = sync.OnceValue(func() *stopWalks {
	w, err := readStopWalks(filepath.Join(srcDataDir(), "stop_walks.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[Planner] Could not load stop_walks.json: %v", err)
		}
		return &stopWalks{}
	}
	return w
})

// place is the number of the place of the file at a point, 0 for none.
func (w *stopWalks) place(lat, lon float64) uint32 {
	if len(w.places) == 0 {
		return 0
	}
	at := stopWalkCell(lat, lon)
	if p := w.places[at]; p != 0 {
		return p
	}
	best, least := uint32(0), stopWalkOffM
	for y := at[0] - 3; y <= at[0]+3; y++ {
		for x := at[1] - 3; x <= at[1]+3; x++ {
			if p := w.places[[2]int32{y, x}]; p != 0 {
				if m := distM(lat, lon, float64(y)/stopWalkCells, float64(x)/stopWalkCells); m < least {
					best, least = p, m
				}
			}
		}
	}
	return best
}

// straightWalkM is the distance between two points, or what the walk between two stops is
// of it when the file knows better.
func straightWalkM(from, to []float64) float64 {
	straight := distM(from[0], from[1], to[0], to[1])
	w := knownStopWalks()
	a := w.places[stopWalkCell(from[0], from[1])]
	if a == 0 {
		return straight
	}
	metres, ok := w.between(a, w.places[stopWalkCell(to[0], to[1])], straight)
	if !ok {
		return stopWalkFarM / streetWalkDetour
	}
	return metres
}

// between is the walk from one place to another, as metres of straight line: what
// there are of it, or more when the way round is longer. There may be no way.
func (w *stopWalks) between(a, b uint32, straight float64) (metres float64, ok bool) {
	if a == 0 || b == 0 {
		return straight, true
	}
	onFoot, known := w.metres[stopWalkKey(a, b)]
	if !known {
		return straight, true
	}
	return max(straight, float64(onFoot)/streetWalkDetour), onFoot != stopWalkNone
}
