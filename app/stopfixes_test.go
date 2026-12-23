package main

import (
	"path/filepath"
	"testing"
)

func TestAStopPublishedFarAwayIsPutRight(t *testing.T) {
	prev := stopFixes
	stopFixes = func() map[string]stopFix {
		return map[string]stopFix{"gencat_bus\x00S1": {Lat: 42.0228, Lon: 2.8258}}
	}
	t.Cleanup(func() { stopFixes = prev })
	for _, c := range []struct {
		agency, id       string
		lat, lon         float64
		wantLat, wantLon float64
		what             string
	}{
		{"gencat_bus", "S1", 42.1866, 3.2616, 42.0228, 2.8258, "published 40 km away"},
		{"gencat_bus", "S1", 42.0230, 2.8260, 42.0230, 2.8260, "the operator put it right itself"},
		{"gencat_bus", "S2", 42.1866, 3.2616, 42.1866, 3.2616, "another stop"},
		{"amb", "S1", 42.1866, 3.2616, 42.1866, 3.2616, "another operator's"},
	} {
		if lat, lon := rightStopPlace(c.agency, c.id, c.lat, c.lon); lat != c.wantLat || lon != c.wantLon {
			t.Errorf("%s: %v, %v", c.what, lat, lon)
		}
	}
}

func TestEveryStopFixSaysWhereItIsAndWhy(t *testing.T) {
	fixes, err := readStopFixes(filepath.Join("..", "src", "data", "stop_fixes.json"))
	if err != nil || len(fixes) == 0 {
		t.Fatalf("src/data/stop_fixes.json: %d stops, %v", len(fixes), err)
	}
	for key, f := range fixes {
		if f.Lat < 40.5 || f.Lat > 43 || f.Lon < 0 || f.Lon > 3.4 || f.AgencyID == "" || f.StopID == "" {
			t.Errorf("%q: %+v", key, f)
		}
	}
}
