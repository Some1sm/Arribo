package main

import (
	"math"
	"strings"
	"testing"
)

func TestStripFleetHistoryPreservesOriginal(t *testing.T) {
	origVeh := O(
		"vehicleId", "2675",
		"lat", 41.54,
		"lon", 2.44,
		"history", []any{O("lat", 41.53, "lon", 2.43), O("lat", 41.54, "lon", 2.44)},
	)
	snap := O("timestamp", float64(1700000000000), "vehicles", []any{origVeh})
	slim := stripFleetHistory(snap)

	raw := string(toJSON(slim))
	if strings.Contains(raw, `"history"`) {
		t.Fatalf("expected SSE snapshot to omit history, got: %s", raw)
	}
	if !strings.Contains(raw, `"vehicleId":"2675"`) {
		t.Fatalf("expected vehicleId preserved, got: %s", raw)
	}
	// Original flightRecorder object must remain untouched for /api/vehicle/:id/trail.
	if hist, ok := origVeh.Get("history").([]any); !ok || len(hist) != 2 {
		t.Fatalf("expected original vehicle history untouched, got: %#v", origVeh.Get("history"))
	}
}

func TestEncodePolyline5RoundTripAndRailRoutesEnc(t *testing.T) {
	pts := [][2]float64{{38.5, -120.2}, {40.7, -120.95}, {43.252, -126.453}}
	enc := encodePolyline5(pts)
	// Reference Google Polyline vector from the official spec.
	if enc != "_p~iF~ps|U_ulLnnqC_mqNvxq`@" {
		t.Fatalf("unexpected encoded polyline: got %q", enc)
	}

	// Verify buildRailRoutesJSONMode(..., true) emits "enc" instead of "path".
	op := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "1", Name: "Interior", Color: "#007a5a"}},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Geometry:    [][2]float64{{41.61000, 0.62000}, {41.62000, 0.63000}},
				}},
			},
		},
	}
	encJSON := string(buildRailRoutesJSONMode([]operatorInfo{movLleidaOperator}, []*rtCatalogOp{op}, true))
	if !strings.Contains(encJSON, `"enc":"`) || strings.Contains(encJSON, `"path":[`) {
		t.Fatalf("expected encoded rail-routes payload without path array, got: %s", encJSON)
	}
	// Sanity-check precision stays within ~1.1 m (1e-5 deg).
	if math.Abs(round5(41.610004)-41.61) > 1e-5 {
		t.Fatalf("unexpected round5 drift")
	}
}
