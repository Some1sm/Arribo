package main

import (
	"testing"
	"time"
)

func TestParseMovNapStopTimes(t *testing.T) {
	body := []byte(`[
		{"idLinea": 73, "trayectos": {"GIRONA - PALAFRUGELL": [{"minutos": "12 min 30 s", "real": "S"}]}},
		{"idLinea": 431, "trayectos": {"LLORET - BLANES RENFE": [{"minutos": "20 min 39 s", "real": "S"}, {"minutos": "45 min 00 s", "real": "N"}]}}
	]`)
	arr, err := parseMovNapStopTimes(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(arr) != 3 {
		t.Fatalf("expected 3 arrivals, got %d", len(arr))
	}
	if arr[0].MovLineID != 73 || !arr[0].RealTime || arr[0].EtaSec != 750 {
		t.Fatalf("unexpected first arrival: %+v", arr[0])
	}
	if arr[1].MovLineID != 431 || !arr[1].RealTime || arr[1].EtaSec != 1239 {
		t.Fatalf("unexpected second arrival: %+v", arr[1])
	}
	if arr[2].MovLineID != 431 || arr[2].RealTime {
		t.Fatalf("unexpected third arrival: %+v", arr[2])
	}

	throttled := []byte(`[{"idLinea": "A", "trayectos": {"A": [{"minutos": "A", "real": "A"}]}}]`)
	if _, err := parseMovNapStopTimes(throttled); err != errMovThrottled {
		t.Fatalf("expected errMovThrottled, got %v", err)
	}
}

func TestMovNapPickHubsAndEstimate(t *testing.T) {
	op := &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{RouteIDs: []string{"73"}, Code: "1", Name: "Aeroport BCN - Costa Brava Centre", Color: "#FF6B00", TextColor: "#FFFFFF"},
			{RouteIDs: []string{"342"}, Code: "44", Name: "E3 Girona - Palamós", Color: "#7CBA07", TextColor: "#FFFFFF"},
		},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Palafrugell",
					Stops: []rtLineStop{
						{ID: "10001", Name: "Girona Estació", Lat: 41.979, Lon: 2.817},
						{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129},
						{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
					},
				}},
			},
			"44": {
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Palafrugell",
					Stops: []rtLineStop{
						{ID: "10001", Name: "Girona Estació", Lat: 41.979, Lon: 2.817},
						{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129},
						{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
					},
				}},
			},
		},
	}

	byID, byCode := movNapLineMaps(op)
	if byID[73] != "1" || byCode["44"] != 342 {
		t.Fatalf("unexpected line maps: byID=%v byCode=%v", byID, byCode)
	}

	hubs := movNapPickHubStops(movSarfaAgencyID, op, 12)
	if len(hubs) != 1 || hubs[0].stopID != "10545" {
		t.Fatalf("expected 1 hub stop 10545 covering both routes, got %+v", hubs)
	}

	now := time.Now()
	obs := map[string]movNapHubObs{
		"10545": {
			stopID: "10545",
			at:     now.Add(-30 * time.Second),
			arrivals: []movNapArrival{
				{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 600, RealTime: true},
				{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 1200, RealTime: false},
			},
		},
	}
	cfg := movNapLiveCfgs[movSarfaAgencyID]
	buses := movNapEstimateLineBuses(cfg, op.Lines[0], 73, op.Profiles["1"], "both", obs, now)
	if len(buses) != 1 {
		t.Fatalf("expected 1 estimated Sarfa bus, got %d", len(buses))
	}
	if buses[0].Str("agencyId") != movSarfaAgencyID || buses[0].Str("lineRef") != "moventis_sarfa:1" {
		t.Fatalf("unexpected bus identity: agencyId=%q lineRef=%q", buses[0].Str("agencyId"), buses[0].Str("lineRef"))
	}
	if buses[0].Str("positionSource") != "moventis_sarfa_predictions" {
		t.Fatalf("unexpected positionSource: %q", buses[0].Str("positionSource"))
	}
}

func TestMovMaresmeExtraLinesExpanded(t *testing.T) {
	seen := map[int]bool{}
	for _, id := range movMaresmeExtraLines {
		seen[id] = true
	}
	for _, want := range []int{49, 70, 266, 335, 603, 623} {
		if !seen[want] {
			t.Fatalf("expected Maresme line ID %d in movMaresmeExtraLines", want)
		}
	}
}
