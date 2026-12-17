package main

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func seedSyntheticTrainPollers(t *testing.T) {
	t.Helper()
	prev := rtLivePollers.Load()
	t.Cleanup(func() { rtLivePollers.Store(prev) })

	now := time.Now()
	renfePoller := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies", Mode: "rail"}}
	renfePoller.snap.Store(&rtSnapshot{
		AgencyID:      "renfe_rodalies",
		FetchedAt:     now.Add(-5 * time.Second),
		FeedTimestamp: uint64(now.Unix() - 10),
		Vehicles: []rtVehicle{
			{
				AgencyID: "renfe_rodalies", Mode: "rail", VehicleID: "28001", Label: "R2S-28001",
				TripID: "t1", LineCode: "R2S", Lat: 41.20, Lon: 1.70, ObservedAt: now.Unix() - 10,
			},
			{
				AgencyID: "renfe_rodalies", Mode: "rail", VehicleID: "28002", Label: "R1-28002",
				TripID: "t2", LineCode: "R1", Lat: 41.54, Lon: 2.44, ObservedAt: now.Unix() - 10,
			},
		},
	})

	fgcPoller := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail"}}
	fgcPoller.snap.Store(&rtSnapshot{
		AgencyID:      "fgc",
		FetchedAt:     now.Add(-5 * time.Second),
		FeedTimestamp: uint64(now.Unix() - 10),
		Vehicles: []rtVehicle{
			{
				AgencyID: "fgc", Mode: "rail", VehicleID: "11301", Label: "S1-11301",
				TripID: "f1", LineCode: "S1", Lat: 41.40, Lon: 2.10, ObservedAt: now.Unix() - 10,
			},
		},
	})

	pollers := []*rtPoller{renfePoller, fgcPoller}
	rtLivePollers.Store(&pollers)
}

// ---------------------------------------------------------------- Requirement 6: hTrains HTTP handler

func TestHTrainsQueryGuardsAndJSONDispatch(t *testing.T) {
	seedSyntheticTrainPollers(t)
	s := newDispatchTestServer("")

	t.Run("default returns all synthetic trains as JSON", func(t *testing.T) {
		rec := serveReq(s, http.MethodGet, "/api/trains", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("enabled") != true || body.Get("count") != 3.0 {
			t.Fatalf("enabled=%v count=%v, want true/3", body.Get("enabled"), body.Get("count"))
		}
		if body.Get("bbox") != nil {
			t.Errorf("bbox = %v, want nil", body.Get("bbox"))
		}
	})

	t.Run("trims agency and line parameters", func(t *testing.T) {
		rec := serveReq(s, http.MethodGet, "/api/trains?agency=%20renfe_rodalies%20&line=%20r2s%20", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("count") != 1.0 {
			t.Fatalf("count = %v, want 1", body.Get("count"))
		}
		tr := trainsOf(t, body)
		if tr[0].Get("id") != "renfe_rodalies:28001" || tr[0].Get("lineCode") != "R2S" {
			t.Fatalf("unexpected train: %s", string(toJSON(tr[0])))
		}
	})

	t.Run("rejects agency longer than 32 characters", func(t *testing.T) {
		longAgency := strings.Repeat("a", 33)
		rec := serveReq(s, http.MethodGet, "/api/trains?agency="+longAgency, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("count") != 0.0 {
			t.Fatalf("overlong agency count = %v, want 0", body.Get("count"))
		}
	})

	t.Run("rejects line longer than 32 characters", func(t *testing.T) {
		longLine := strings.Repeat("R", 33)
		rec := serveReq(s, http.MethodGet, "/api/trains?line="+longLine, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("count") != 0.0 {
			t.Fatalf("overlong line count = %v, want 0", body.Get("count"))
		}
	})

	t.Run("applies valid bbox within 120 characters", func(t *testing.T) {
		rec := serveReq(s, http.MethodGet, "/api/trains?bbox=41.10,1.50,41.30,1.90", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("count") != 1.0 {
			t.Fatalf("bbox count = %v, want 1", body.Get("count"))
		}
		if body.Get("bbox") == nil {
			t.Errorf("expected applied bbox in response")
		}
	})

	t.Run("ignores bbox longer than 120 characters", func(t *testing.T) {
		// Valid coordinates padded with decoded spaces past 120 chars must be clamped away.
		longBBox := strings.Repeat("%20", 110) + "41.10,1.50,41.30,1.90"
		rec := serveReq(s, http.MethodGet, "/api/trains?bbox="+longBBox, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("count") != 3.0 {
			t.Fatalf("overlong bbox should not filter trains: count = %v, want 3", body.Get("count"))
		}
		if body.Get("bbox") != nil {
			t.Errorf("overlong bbox should yield nil bbox, got %v", body.Get("bbox"))
		}
	})

	t.Run("nil rtLivePollers returns disabled empty payload", func(t *testing.T) {
		rtLivePollers.Store(nil)
		rec := serveReq(s, http.MethodGet, "/api/trains", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("enabled") != false || body.Get("count") != 0.0 {
			t.Fatalf("nil pollers enabled=%v count=%v, want false/0", body.Get("enabled"), body.Get("count"))
		}
	})
}
