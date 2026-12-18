package main

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTramTokenCacheCachesAndResets(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("grant_type") != "client_credentials" ||
			r.Form.Get("client_id") != "test-id" ||
			r.Form.Get("client_secret") != "test-sec" {
			http.Error(w, "bad creds", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write([]byte(`{"access_token":"tok1","expires_in":3599}`))
		} else {
			_, _ = w.Write([]byte(`{"access_token":"tok2","expires_in":3599}`))
		}
	}))
	defer srv.Close()

	tc := &tramTokenCache{
		tokenURL:     srv.URL,
		clientID:     "test-id",
		clientSecret: "test-sec",
		client:       srv.Client(),
	}
	ctx := context.Background()
	h1, err := tc.token(ctx)
	if err != nil || h1 != "Bearer tok1" {
		t.Fatalf("first token: %q, err=%v", h1, err)
	}
	h2, err := tc.token(ctx)
	if err != nil || h2 != "Bearer tok1" || hits.Load() != 1 {
		t.Fatalf("cached token: %q, hits=%d, err=%v", h2, hits.Load(), err)
	}
	tc.reset()
	h3, err := tc.token(ctx)
	if err != nil || h3 != "Bearer tok2" || hits.Load() != 2 {
		t.Fatalf("refreshed token: %q, hits=%d, err=%v", h3, hits.Load(), err)
	}
}

func TestTramSourcesGateAndNoHistory(t *testing.T) {
	t.Setenv("ARRIBO_TRAM", "0")
	t.Setenv("TRAM_CLIENT_ID", "id")
	t.Setenv("TRAM_CLIENT_SECRET", "sec")
	if got := tramSources(); len(got) != 0 {
		t.Fatalf("expected 0 sources when disabled, got %d", len(got))
	}

	t.Setenv("ARRIBO_TRAM", "1")
	t.Setenv("TRAM_CLIENT_SECRET", "")
	if got := tramSources(); len(got) != 0 {
		t.Fatalf("expected 0 sources without secret, got %d", len(got))
	}

	t.Setenv("TRAM_CLIENT_SECRET", "sec")
	srcs := tramSources()
	if len(srcs) != 2 {
		t.Fatalf("expected 2 sources (tbx+tbs), got %d", len(srcs))
	}
	for _, s := range srcs {
		if !s.noHistory {
			t.Errorf("%s: TRAM terms require noHistory=true", s.AgencyID)
		}
		if s.authHeader == nil || s.tripURL == nil || s.staticURL == "" {
			t.Errorf("%s: missing auth/trip/static config", s.AgencyID)
		}
		if !strings.HasPrefix(trainAttribution[s.AgencyID], "Powered by TRAM Barcelona") {
			t.Errorf("%s: missing required TRAM attribution", s.AgencyID)
		}
	}
}

func TestTramVehiclesFromFeed(t *testing.T) {
	now := time.Unix(1795554000, 0)
	rtCatalog.Store(tramTbxAgencyID, &rtCatalogOp{
		AgencyID: tramTbxAgencyID,
		Mode:     "tram",
		Lines:    []rtRoute{{Code: "T1", Name: "Francesc Macià - Bon Viatge", Color: "#009640", RouteIDs: []string{"1"}}},
		Profiles: map[string]*rtLineProfile{
			"T1": {
				Code: "T1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "S1", Name: "Francesc Macià", Lat: 41.392, Lon: 2.144},
						{ID: "S2", Name: "L'Illa", Lat: 41.389, Lon: 2.135},
						{ID: "S3", Name: "Numància", Lat: 41.387, Lon: 2.131},
					},
				}},
			},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(tramTbxAgencyID) })

	tArr := now.Unix() + 38 // ~halfway between S1 and S2 (75s inter-station)
	delay := int32(60)
	fm := &FeedMessage{
		Header: FeedHeader{Timestamp: uint64(now.Unix())},
		Entities: []Entity{{
			ID: "e1",
			TripUpdate: &TripUpdate{
				Trip:    TripDescriptor{TripID: "TR1", RouteID: "1"},
				Vehicle: &VehicleDescriptor{ID: "101", Label: "101"},
				StopTimeUpdates: []StopTimeUpdate{
					{StopID: "S2", Arrival: &StopTimeEvent{Time: tArr, hasTime: true}},
				},
			},
		}},
	}
	vs := tramVehiclesFromFeed(context.Background(), tramTbxAgencyID, nil, fm, map[string]int32{"TR1": delay}, map[string]bool{}, now)
	if len(vs) != 1 {
		t.Fatalf("expected 1 synthesized tram, got %d", len(vs))
	}
	v := vs[0]
	if v.Mode != "tram" || v.LineCode != "T1" || v.StopName != "L'Illa" || v.CurrentStatus != "IN_TRANSIT_TO" {
		t.Errorf("unexpected tram vehicle: %+v", v)
	}
	if v.Lat >= 41.392 || v.Lat <= 41.389 {
		t.Errorf("expected interpolated lat between 41.389 and 41.392, got %v", v.Lat)
	}
	if !v.HasDelayFromTripUpdate || v.DelaySec == nil || *v.DelaySec != 60 {
		t.Errorf("expected delay 60s on tram, got %+v", v.DelaySec)
	}
}

func TestTramVehiclesFromFeedPlacementBranches(t *testing.T) {
	now := time.Unix(1795554000, 0)
	rtCatalog.Store(tramTbxAgencyID, &rtCatalogOp{
		AgencyID: tramTbxAgencyID,
		Mode:     "tram",
		Lines:    []rtRoute{{Code: "T1", Name: "Francesc Macià - Bon Viatge", Color: "#009640", RouteIDs: []string{"1"}}},
		Profiles: map[string]*rtLineProfile{
			"T1": {
				Code: "T1",
				Directions: []rtLineDirection{
					{
						DirectionID: 0,
						Stops: []rtLineStop{
							{ID: "S1", Name: "Francesc Macià", Lat: 41.392, Lon: 2.144},
							{ID: "S2", Name: "L'Illa", Lat: 41.389, Lon: 2.135},
						},
					},
					{
						DirectionID: 1,
						Stops: []rtLineStop{
							{ID: "R1", Name: "Bon Viatge", Lat: 41.370, Lon: 2.050},
							{ID: "R2", Name: "Fontsanta", Lat: 41.374, Lon: 2.060},
						},
					},
				},
			},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(tramTbxAgencyID) })

	// Cached timetable lookups avoid opening SQLite while exercising wantDir >= 0
	// (TR_FB requests direction 0, forcing Pass 2 fallback to direction 1) and
	// wantDir == -1 (other trips).
	tt := &rtTimetable{
		names: map[string]string{
			"L\x00TR_STOP_ETA":   "T1",
			"D\x00TR_STOP_ETA":   "",
			"L\x00TR_STOP_FIRST": "T1",
			"D\x00TR_STOP_FIRST": "",
			"L\x00TR_CLAMP":      "T1",
			"D\x00TR_CLAMP":      "",
			"L\x00TR_FB":         "T1",
			"D\x00TR_FB":         "0",
			"L\x00TR_UNMATCHED":  "T1",
			"D\x00TR_UNMATCHED":  "",
		},
	}

	at := func(sec int64) int64 {
		return now.Unix() + sec
	}
	fm := &FeedMessage{
		Header: FeedHeader{Timestamp: uint64(now.Unix())},
		Entities: []Entity{
			{
				ID: "e_stop_eta",
				TripUpdate: &TripUpdate{
					Trip:            TripDescriptor{TripID: "TR_STOP_ETA", RouteID: "1"},
					StopTimeUpdates: []StopTimeUpdate{{StopID: "S2", Arrival: &StopTimeEvent{Time: at(15), hasTime: true}}},
				},
			},
			{
				ID: "e_stop_first",
				TripUpdate: &TripUpdate{
					Trip:            TripDescriptor{TripID: "TR_STOP_FIRST", RouteID: "1"},
					StopTimeUpdates: []StopTimeUpdate{{StopID: "S1", Arrival: &StopTimeEvent{Time: at(50), hasTime: true}}},
				},
			},
			{
				ID: "e_clamp",
				TripUpdate: &TripUpdate{
					Trip:            TripDescriptor{TripID: "TR_CLAMP", RouteID: "1"},
					StopTimeUpdates: []StopTimeUpdate{{StopID: "S2", Arrival: &StopTimeEvent{Time: at(150), hasTime: true}}},
				},
			},
			{
				ID: "e_fb",
				TripUpdate: &TripUpdate{
					Trip:            TripDescriptor{TripID: "TR_FB", RouteID: "1"},
					StopTimeUpdates: []StopTimeUpdate{{StopID: "R2", Arrival: &StopTimeEvent{Time: at(37), hasTime: true}}},
				},
			},
			{
				ID: "e_unmatched",
				TripUpdate: &TripUpdate{
					Trip:            TripDescriptor{TripID: "TR_UNMATCHED", RouteID: "1"},
					StopTimeUpdates: []StopTimeUpdate{{StopID: "NO_SUCH_STOP", Arrival: &StopTimeEvent{Time: at(30), hasTime: true}}},
				},
			},
		},
	}

	vs := tramVehiclesFromFeed(context.Background(), tramTbxAgencyID, tt, fm, nil, nil, now)
	byTrip := map[string]rtVehicle{}
	for _, v := range vs {
		byTrip[v.TripID] = v
	}
	if len(byTrip) != 4 {
		t.Fatalf("expected 4 placed trams (unmatched skipped), got %d: %+v", len(byTrip), byTrip)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

	if v := byTrip["TR_STOP_ETA"]; v.CurrentStatus != "STOPPED_AT" || !near(v.Lat, 41.389) || !near(v.Lon, 2.135) {
		t.Errorf("TR_STOP_ETA: unexpected %+v", v)
	}
	if v := byTrip["TR_STOP_FIRST"]; v.CurrentStatus != "STOPPED_AT" || !near(v.Lat, 41.392) || !near(v.Lon, 2.144) {
		t.Errorf("TR_STOP_FIRST: unexpected %+v", v)
	}
	wantClampLat := 41.392 + (41.389-41.392)*0.05
	wantClampLon := 2.144 + (2.135-2.144)*0.05
	if v := byTrip["TR_CLAMP"]; v.CurrentStatus != "IN_TRANSIT_TO" || !near(v.Lat, wantClampLat) || !near(v.Lon, wantClampLon) {
		t.Errorf("TR_CLAMP: got (%v,%v) %s, want (%v,%v) IN_TRANSIT_TO", v.Lat, v.Lon, v.CurrentStatus, wantClampLat, wantClampLon)
	}
	wantFbFrac := 1.0 - 37.0/75.0
	wantFbLat := 41.370 + (41.374-41.370)*wantFbFrac
	wantFbLon := 2.050 + (2.060-2.050)*wantFbFrac
	if v := byTrip["TR_FB"]; v.DirectionID != 1 || v.CurrentStatus != "IN_TRANSIT_TO" || v.StopID != "R2" || !near(v.Lat, wantFbLat) || !near(v.Lon, wantFbLon) {
		t.Errorf("TR_FB: unexpected %+v", v)
	}
}

func TestTramVehiclesFromFeedTimestampPreservation(t *testing.T) {
	now := time.Unix(1795554000, 0)
	rtCatalog.Store(tramTbxAgencyID, &rtCatalogOp{
		AgencyID: tramTbxAgencyID,
		Mode:     "tram",
		Lines:    []rtRoute{{Code: "T1", Name: "T1", RouteIDs: []string{"1"}}},
		Profiles: map[string]*rtLineProfile{
			"T1": {
				Code: "T1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "S1", Name: "Francesc Macià", Lat: 41.392, Lon: 2.144},
						{ID: "S2", Name: "L'Illa", Lat: 41.389, Lon: 2.135},
					},
				}},
			},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(tramTbxAgencyID) })

	tArr := now.Unix() + 30
	makeFeed := func(headerTS uint64) *FeedMessage {
		return &FeedMessage{
			Header: FeedHeader{Timestamp: headerTS},
			Entities: []Entity{{
				ID: "e1",
				TripUpdate: &TripUpdate{
					Trip:            TripDescriptor{TripID: "TR1", RouteID: "1"},
					StopTimeUpdates: []StopTimeUpdate{{StopID: "S2", Arrival: &StopTimeEvent{Time: tArr, hasTime: true}}},
				},
			}},
		}
	}

	// 1. 10-minute-old past feed timestamp is preserved -> ageSec=600, stale=true in trainJSON.
	staleTS := uint64(now.Unix() - 600)
	staleVs := tramVehiclesFromFeed(context.Background(), tramTbxAgencyID, nil, makeFeed(staleTS), nil, nil, now)
	if len(staleVs) != 1 {
		t.Fatalf("expected 1 stale tram, got %d", len(staleVs))
	}
	if staleVs[0].ObservedAt != int64(staleTS) {
		t.Fatalf("ObservedAt = %d, want %d", staleVs[0].ObservedAt, staleTS)
	}
	staleJSON := trainJSON(tramTbxOperator, &rtSnapshot{FeedTimestamp: staleTS}, &staleVs[0], now)
	if staleJSON.Num("ageSec") != 600 || staleJSON.Get("stale") != true || staleJSON.Get("isRealTime") != false {
		t.Fatalf("expected ageSec=600, stale=true, isRealTime=false, got %s", toJSON(staleJSON))
	}

	// 2. Future-skewed feed timestamp is clamped to nowUnix -> ageSec=0, stale=false.
	futureTS := uint64(now.Unix() + 600)
	futureVs := tramVehiclesFromFeed(context.Background(), tramTbxAgencyID, nil, makeFeed(futureTS), nil, nil, now)
	if len(futureVs) != 1 {
		t.Fatalf("expected 1 future-clamped tram, got %d", len(futureVs))
	}
	if futureVs[0].ObservedAt != now.Unix() {
		t.Fatalf("future ObservedAt = %d, want %d", futureVs[0].ObservedAt, now.Unix())
	}
	futureJSON := trainJSON(tramTbxOperator, &rtSnapshot{FeedTimestamp: futureTS}, &futureVs[0], now)
	if futureJSON.Num("ageSec") != 0 || futureJSON.Get("stale") != false {
		t.Fatalf("expected ageSec=0, stale=false for future-clamped tram, got %s", toJSON(futureJSON))
	}
}
