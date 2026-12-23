package main

// Stops an operator publishes in the wrong place: src/data/stop_fixes.json,
// each with where the right place comes from. Applied when a timetable is
// imported, and only while the published place is still far from the right one,
// so a stop its operator corrects or moves is left alone.

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
)

const stopFixMinM = 300.0

type stopFix struct {
	AgencyID string  `json:"agencyId"`
	StopID   string  `json:"stopId"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
}

func readStopFixes(path string) (map[string]stopFix, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file struct{ Stops []stopFix }
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, err
	}
	out := make(map[string]stopFix, len(file.Stops))
	for _, s := range file.Stops {
		out[s.AgencyID+"\x00"+s.StopID] = s
	}
	return out, nil
}

var stopFixes = sync.OnceValue(func() map[string]stopFix {
	fixes, err := readStopFixes(filepath.Join(srcDataDir(), "stop_fixes.json"))
	if err != nil && !os.IsNotExist(err) {
		log.Printf("[GTFS] Could not load stop_fixes.json: %v", err)
	}
	return fixes
})

// rightStopPlace is where a stop is, given where its operator says it is.
func rightStopPlace(agencyID, stopID string, lat, lon float64) (float64, float64) {
	if f, ok := stopFixes()[agencyID+"\x00"+stopID]; ok && distM(lat, lon, f.Lat, f.Lon) > stopFixMinM {
		return f.Lat, f.Lon
	}
	return lat, lon
}
