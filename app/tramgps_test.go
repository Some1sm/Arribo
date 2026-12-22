package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A real answer of the operator for the Trambesòs, one evening at 21:20.
const tramGPSAnswer = "CgsKAzIuMBibt6vZBhJkCgEzIl8KJgoJMTk4N18wNzcwEggyMToyNTozMBoIMjAyNjEyMjIgACoBNTAAEh0ND40lQhXFRQxAHRRNBkMhAAAAptE/okEtAAAAACiWt6vZBjoBMkINCgEzEgVDLTAwMxoBMxJlCgE0ImAKJgoJMTk4N18wMDc0EggyMToxNTozMBoIMjAyNjEyMjIgACoBNDAAEh0NPZwlQhULxwtAHSJ2jkEhAAAALOcMokEtjuP4QCiWt6vZBjoCNzFCDQoBNBIFQy0wMDQaATQSZAoBNiJfCiYKCTE5ODdfMDU3MhIIMjE6MjA6MDAaCDIwMjYxMjIyIAAqATUwARIdDf+aJUIVdvYLQB0bmoZDIQAAgHYXxs1BLQAAIEAomrer2QY6ATlCDQoBNhIFQy0wMDYaATYSZAoBNyJfCiYKCTE5ODdfMDM3MxIIMjE6MTg6MDAaCDIwMjYxMjIyIAAqATUwABIdDUWXJUIV7/YLQB08TbJCIQAAAPaZiKNBLQAAAAAomrer2QY6ATdCDQoBNxIFQy0wMDcaATcSaAoCMTAiYgomCgkxOTg3XzAxODQSCDIxOjA3OjMwGggyMDI2MTIyMiAAKgE0MAASHQ1JoiVCFa9ODUAdTamNQSEAAAA2vZCkQS0cxzFBKJi3q9kGOgI0OUIPCgIxMBIFQy0wMTAaAjEwEmgKAjEzImIKJgoJMTk4N18wMTQ1EggyMToxNjowMBoIMjAyNjEyMjIgACoBNDABEh0NjaUlQhX1Dg5AHXo1bEMhAAAAomotqUEtAAAAACiUt6vZBjoCNDRCDwoCMTMSBUMtMDEzGgIxMxJoCgIxNCJiCiYKCTE5ODdfMDI4NhIIMjE6MTc6MzAaCDIwMjYxMjIyIAAqATUwABIdDY+qJUIV2xwNQB1KdjFCIQAAABJrL6lBLQAAAAAomrer2QY6AjE3Qg8KAjE0EgVDLTAxNBoCMTQSaAoCMTUiYgomCgkxOTg3XzA0NzQSCDIxOjE5OjQwGggyMDI2MTIyMiAAKgE1MAESHQ2evSVCFZuUDkAdALVlQyEAAABSf3qiQS05jsNAKJq3q9kGOgIzM0IPCgIxNRIFQy0wMTUaAjE1EmgKAjE3ImIKJgoJMTk4N18wNjk3EggyMTowOTozMBoIMjAyNjEyMjIgACoBNjAAEh0NPa0lQhXwEA5AHWkinUMhAAAA5pJuoUEtq6q6QCiWt6vZBjoCMjNCDwoCMTcSBUMtMDE3GgIxNxJoCgIyMCJiCiYKCTE5ODdfMDY1NhIIMjE6MTQ6MDAaCDIwMjYxMjIyIAAqATYwARIdDV2rJUIVBagNQB3koQZDIQAAANjbMohBLQAAAAAolLer2QY6AjIyQg8KAjIwEgVDLTAyMBoCMjA="

func tramTestPoller(t *testing.T, h http.HandlerFunc) *rtPoller {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	withTestRTTransport(t, srv.Client().Transport)
	return &rtPoller{src: rtSource{
		AgencyID: tramTbsAgencyID, Mode: "tram", noHistory: true, vehicleURL: fixedURL(srv.URL),
		authHeader: func(context.Context) (string, error) { return "Bearer test", nil },
	}}
}

func TestTramVehiclesHaveTheOperatorsPositions(t *testing.T) {
	body, err := base64.StdEncoding.DecodeString(tramGPSAnswer)
	if err != nil {
		t.Fatal(err)
	}
	p := tramTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(body)
	})
	if err := p.pollVehicles(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := p.snap.Load()
	if len(s.Vehicles) < 10 {
		t.Fatalf("%d trams", len(s.Vehicles))
	}
	for i := range s.Vehicles {
		v := &s.Vehicles[i]
		if v.TripID == "" || v.VehicleID == "" || v.ObservedAt == 0 || haversineKm(v.Lat, v.Lon, 41.42, 2.21) > 10 {
			t.Errorf("tram %+v", v)
		}
	}
	at := time.Unix(int64(s.FeedTimestamp), 0)
	o := trainJSON(tramTbsOperator, s, &s.Vehicles[0], at)
	if o.Get("isRealTime") != true || o.Get("isEstimated") != false || o.Get("positionSource") != "gtfsrt" {
		t.Errorf("a tram with its own position: %s", toJSON(o))
	}
	meta := trainOperatorMeta(trainFeed{info: tramTbsOperator, snap: s}, at)
	if meta.Num("livePositions") != float64(len(s.Vehicles)) || meta.Num("estimatedPositions") != 0 || meta.Get("positionMode") != "positions" {
		t.Errorf("operator: %s", toJSON(meta))
	}
	if p.noteGaps(s); len(p.pendingGaps) != 0 {
		t.Error("the operator's terms keep its data out of the database")
	}
}

func TestTramPredictionsStandInForThePositions(t *testing.T) {
	now := time.Now()
	fail := true
	p := tramTestPoller(t, func(w http.ResponseWriter, _ *http.Request) {
		if fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(pollTestFeed(uint64(now.Unix())))
	})
	synth := []rtVehicle{{AgencyID: tramTbsAgencyID, Mode: "tram", VehicleID: "T1", TripID: "T1", LineCode: "T4", Lat: 41.4, Lon: 2.2, ObservedAt: now.Unix(), Feed: feedTramPredicted}}
	p.synthVehicles, p.tripFeedTS = synth, uint64(now.Unix())

	// Fresh positions outlive one failed request.
	p.snap.Store(&rtSnapshot{AgencyID: tramTbsAgencyID, FeedTimestamp: uint64(now.Unix()), Vehicles: []rtVehicle{{VehicleID: "21", Lat: 41.41, Lon: 2.2, ObservedAt: now.Unix()}}})
	if err := p.pollVehicles(context.Background()); err == nil {
		t.Fatal("no error")
	}
	if s := p.snap.Load(); len(s.Vehicles) != 1 || s.Vehicles[0].VehicleID != "21" {
		t.Fatalf("the last positions are a moment old: %+v", s.Vehicles)
	}

	// Old ones give way to the estimates, which say what they are.
	old := now.Add(-time.Duration(trainStaleAfter(tramTbsAgencyID)+60) * time.Second).Unix()
	for name, feedFails := range map[string]bool{"failing": true, "empty": false} {
		fail = feedFails
		p.snap.Store(&rtSnapshot{AgencyID: tramTbsAgencyID, FeedTimestamp: uint64(old), Vehicles: []rtVehicle{{VehicleID: "21", Lat: 41.41, Lon: 2.2, ObservedAt: old}}})
		_ = p.pollVehicles(context.Background())
		s := p.snap.Load()
		if len(s.Vehicles) != 1 || s.Vehicles[0].VehicleID != "T1" {
			t.Fatalf("%s feed: %+v", name, s.Vehicles)
		}
		o := trainJSON(tramTbsOperator, s, &s.Vehicles[0], now)
		if o.Get("isRealTime") != false || o.Get("isEstimated") != true || o.Get("positionSource") != "tram_predictions" {
			t.Errorf("%s feed: an estimated tram: %s", name, toJSON(o))
		}
		if meta := trainOperatorMeta(trainFeed{info: tramTbsOperator, snap: s}, now); meta.Num("estimatedPositions") != 1 || meta.Num("livePositions") != 0 {
			t.Errorf("%s feed: operator: %s", name, toJSON(meta))
		}
	}
}
