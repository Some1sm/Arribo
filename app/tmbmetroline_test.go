package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The metro has no GPS: its line page must list the trains the station
// predictions place, and say that their position is estimated.
func TestMetroLinePageListsPredictedTrains(t *testing.T) {
	now := time.Now()
	oldSnap := tmbMetroLive.Swap(&tmbMetroSnapshot{
		At:       now,
		ServerMs: now.UnixMilli(),
		ByLineStation: map[string][]tmbArrival{
			"L1\x00112": {{Line: "L1", Direction: "0", Dest: "Fondo", ArriveMs: now.Add(45 * time.Second).UnixMilli(), VehicleID: "103"}},
			"L1\x00113": {{Line: "L1", Direction: "0", Dest: "Fondo", ArriveMs: now.Add(135 * time.Second).UnixMilli(), VehicleID: "103"}},
		},
	})
	t.Cleanup(func() { tmbMetroLive.Store(oldSnap) })
	rtCatalog.Store(tmbAgencyID, &rtCatalogOp{
		AgencyID: tmbAgencyID,
		Mode:     "metro",
		Lines:    []rtRoute{{Code: "L1", Name: "Hospital de Bellvitge - Fondo", Color: "#E2001A"}},
		Profiles: map[string]*rtLineProfile{"L1": {Code: "L1", Directions: []rtLineDirection{{Stops: []*rtLineStop{
			{ID: "1.111", Name: "Hospital de Bellvitge", Lat: 41.344, Lon: 2.107},
			{ID: "1.112", Name: "Bellvitge", Lat: 41.351, Lon: 2.111},
			{ID: "1.113", Name: "Av. Carrilet", Lat: 41.358, Lon: 2.103},
		}}}}},
	})
	t.Cleanup(func() { rtCatalog.Delete(tmbAgencyID) })

	q := &xreq{
		r:      httptest.NewRequest(http.MethodGet, "/api/line/tmb:L1?direction=both", nil),
		method: http.MethodGet,
		params: O("lineId", "tmb:L1"),
		query:  O("direction", "both"),
	}
	res := newXres(httptest.NewRecorder(), q)
	if !(&Server{}).hRailLine(q, res, "line") {
		t.Fatal("hRailLine returned false for tmb:L1")
	}
	var payload struct {
		Data struct {
			ActiveBuses []struct {
				PositionSource string `json:"positionSource"`
			} `json:"activeBuses"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.body, &payload); err != nil {
		t.Fatal(err)
	}
	if n := len(payload.Data.ActiveBuses); n != 1 {
		t.Fatalf("%d trains on the metro line page, want 1: %s", n, res.body)
	}
	if got := payload.Data.ActiveBuses[0].PositionSource; got != "metro_predictions" {
		t.Errorf("positionSource = %q, want metro_predictions", got)
	}
}
