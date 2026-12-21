package main

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func TestTramTokenCacheEdgeCasesAndConcurrency(t *testing.T) {
	t.Run("concurrent_double_checked_cache_hit_under_refreshMu", func(t *testing.T) {
		var hits atomic.Int32
		started := make(chan struct{})
		release := make(chan struct{})
		client := &http.Client{Transport: tramRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			hits.Add(1)
			close(started)
			<-release
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"access_token":"tok-concurrent","expires_in":3600}`)),
			}, nil
		})}

		tc := &tramTokenCache{
			tokenURL:     "https://tram.example.invalid/connect/token",
			clientID:     "cid",
			clientSecret: "csec",
			client:       client,
			guard:        newUpstreamBackoff(),
		}

		ctx := context.Background()
		const workers = 4
		results := make([]string, workers)
		errs := make([]error, workers)
		var wg sync.WaitGroup

		// Launch leader that enters the HTTP round-trip while holding refreshMu.
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[0], errs[0] = tc.token(ctx)
		}()

		<-started

		// Launch concurrent waiters that miss the fast path and block on refreshMu,
		// then hit the double-checked cache under refreshMu once released.
		for i := 1; i < workers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				results[idx], errs[idx] = tc.token(ctx)
			}(i)
		}
		time.Sleep(15 * time.Millisecond)
		close(release)
		wg.Wait()

		if hits.Load() != 1 {
			t.Fatalf("expected exactly 1 token request under concurrent refresh, got %d", hits.Load())
		}
		for i := 0; i < workers; i++ {
			if errs[i] != nil || results[i] != "Bearer tok-concurrent" {
				t.Fatalf("worker %d: got (%q, %v), want (%q, nil)", i, results[i], errs[i], "Bearer tok-concurrent")
			}
		}
	})

	t.Run("invalid_url_and_read_error", func(t *testing.T) {
		tcBadURL := &tramTokenCache{
			tokenURL:     "://bad-url",
			clientID:     "cid",
			clientSecret: "csec",
			guard:        newUpstreamBackoff(),
		}
		if _, err := tcBadURL.token(context.Background()); err == nil || !strings.Contains(err.Error(), "bad request") {
			t.Fatalf("expected bad request error for invalid URL, got %v", err)
		}

		tcReadErr := &tramTokenCache{
			tokenURL:     "https://tram.example.invalid/connect/token",
			clientID:     "cid",
			clientSecret: "csec",
			guard:        newUpstreamBackoff(),
			client: &http.Client{Transport: tramRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{},
					Body:       tramErrReadCloser{},
				}, nil
			})},
		}
		if _, err := tcReadErr.token(context.Background()); err == nil || !strings.Contains(err.Error(), "read failed") {
			t.Fatalf("expected read failed error, got %v", err)
		}
	})

	t.Run("malformed_json_and_empty_access_token", func(t *testing.T) {
		cases := []struct {
			name string
			body string
		}{
			{"malformed_json", `{not-valid-json`},
			{"empty_access_token", `{"access_token":"","expires_in":3600}`},
		}
		for _, tcCase := range cases {
			t.Run(tcCase.name, func(t *testing.T) {
				tc := &tramTokenCache{
					tokenURL:     "https://tram.example.invalid/connect/token",
					clientID:     "cid",
					clientSecret: "csec",
					guard:        newUpstreamBackoff(),
					client: &http.Client{Transport: tramRoundTripFunc(func(req *http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{},
							Body:       io.NopCloser(strings.NewReader(tcCase.body)),
						}, nil
					})},
				}
				if _, err := tc.token(context.Background()); err == nil || !strings.Contains(err.Error(), "response invalid") {
					t.Fatalf("%s: expected response invalid error, got %v", tcCase.name, err)
				}
			})
		}
	})

	t.Run("ttl_default_and_half_ttl_clamping", func(t *testing.T) {
		cases := []struct {
			name    string
			body    string
			wantMin time.Duration
			wantMax time.Duration
		}{
			{
				name:    "expires_in_zero_defaults_to_10m",
				body:    `{"access_token":"tok-zero","expires_in":0}`,
				wantMin: 9*time.Minute + 55*time.Second,
				wantMax: 10*time.Minute + 5*time.Second,
			},
			{
				name:    "expires_in_negative_defaults_to_10m",
				body:    `{"access_token":"tok-neg","expires_in":-30}`,
				wantMin: 9*time.Minute + 55*time.Second,
				wantMax: 10*time.Minute + 5*time.Second,
			},
			{
				name:    "ttl_60s_clamped_to_half",
				body:    `{"access_token":"tok-60","expires_in":60}`,
				wantMin: 28 * time.Second,
				wantMax: 32 * time.Second,
			},
			{
				name:    "ttl_120s_clamped_to_half",
				body:    `{"access_token":"tok-120","expires_in":120}`,
				wantMin: 58 * time.Second,
				wantMax: 62 * time.Second,
			},
		}
		for _, tcCase := range cases {
			t.Run(tcCase.name, func(t *testing.T) {
				tc := &tramTokenCache{
					tokenURL:     "https://tram.example.invalid/connect/token",
					clientID:     "cid",
					clientSecret: "csec",
					guard:        newUpstreamBackoff(),
					client: &http.Client{Transport: tramRoundTripFunc(func(req *http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{},
							Body:       io.NopCloser(strings.NewReader(tcCase.body)),
						}, nil
					})},
				}
				before := time.Now()
				hdr, err := tc.token(context.Background())
				if err != nil || !strings.HasPrefix(hdr, "Bearer tok-") {
					t.Fatalf("%s: unexpected token result (%q, %v)", tcCase.name, hdr, err)
				}
				tc.mu.Lock()
				ttl := tc.expires.Sub(before)
				tc.mu.Unlock()
				if ttl < tcCase.wantMin || ttl > tcCase.wantMax {
					t.Fatalf("%s: cached TTL=%v, want in [%v, %v]", tcCase.name, ttl, tcCase.wantMin, tcCase.wantMax)
				}
			})
		}
	})
}

func TestTramVehiclesFromFeedGuardsAndFallbacks(t *testing.T) {
	now := time.Unix(1795554000, 0)
	prevTbx, hadTbx := rtCatalog.Load(tramTbxAgencyID)
	prevTbs, hadTbs := rtCatalog.Load(tramTbsAgencyID)
	t.Cleanup(func() {
		if hadTbx {
			rtCatalog.Store(tramTbxAgencyID, prevTbx)
		} else {
			rtCatalog.Delete(tramTbxAgencyID)
		}
		if hadTbs {
			rtCatalog.Store(tramTbsAgencyID, prevTbs)
		} else {
			rtCatalog.Delete(tramTbsAgencyID)
		}
	})

	at := func(sec int64) *int64 {
		v := now.Unix() + sec
		return &v
	}
	zero := int64(0)

	t.Run("guard_returns", func(t *testing.T) {
		fm := &FeedMessage{Header: FeedHeader{Timestamp: uint64(now.Unix())}}
		if got := tramVehiclesFromFeed(context.Background(), tramTbxAgencyID, nil, nil, nil, nil, now); got != nil {
			t.Fatalf("nil feed: got %+v, want nil", got)
		}
		if got := tramVehiclesFromFeed(context.Background(), "renfe_rodalies", nil, fm, nil, nil, now); got != nil {
			t.Fatalf("non-tram agency: got %+v, want nil", got)
		}
		rtCatalog.Delete(tramTbsAgencyID)
		if got := tramVehiclesFromFeed(context.Background(), tramTbsAgencyID, nil, fm, nil, nil, now); got != nil {
			t.Fatalf("missing catalog entry: got %+v, want nil", got)
		}
		rtCatalog.Store(tramTbsAgencyID, (*rtCatalogOp)(nil))
		if got := tramVehiclesFromFeed(context.Background(), tramTbsAgencyID, nil, fm, nil, nil, now); got != nil {
			t.Fatalf("nil catalog op: got %+v, want nil", got)
		}
		rtCatalog.Store(tramTbsAgencyID, &rtCatalogOp{AgencyID: tramTbsAgencyID, Mode: "tram"})
		if got := tramVehiclesFromFeed(context.Background(), tramTbsAgencyID, nil, fm, nil, nil, now); got != nil {
			t.Fatalf("nil profiles: got %+v, want nil", got)
		}
	})

	// Seed synthetic TRAM catalog with T1 (with profile) and T9 (without profile).
	rtCatalog.Store(tramTbxAgencyID, &rtCatalogOp{
		AgencyID: tramTbxAgencyID,
		Mode:     "tram",
		Lines: []rtRoute{
			{Code: "T1", Name: "Synthetic Line T1", Color: "#009640", RouteIDs: []string{"R_T1"}},
			{Code: "T9", Name: "Synthetic No-Profile Line", Color: "#009640", RouteIDs: []string{"R_NOPROF"}},
		},
		Profiles: map[string]*rtLineProfile{
			"T1": {
				Code: "T1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "SYN_S1", Name: "Stop One", Lat: 41.400, Lon: 2.150},
						{ID: "SYN_S2", Name: "Stop Two", Lat: 41.402, Lon: 2.154},
					},
				}},
			},
		},
	})

	t.Run("timestamp_fallback_and_clock_skew_clamping", func(t *testing.T) {
		cases := []struct {
			name    string
			feedTS  uint64
			wantLen int
			wantTS  int64
		}{
			{"zero_timestamp_fails_closed", 0, 0, 0},
			{"future_skew_over_300s_clamps_to_now", uint64(now.Unix() + 600), 1, now.Unix()},
			{"past_skew_over_300s_preserved", uint64(now.Unix() - 600), 1, now.Unix() - 600},
			{"within_300s_keeps_feed_timestamp", uint64(now.Unix() - 120), 1, now.Unix() - 120},
		}
		for _, tcCase := range cases {
			t.Run(tcCase.name, func(t *testing.T) {
				fm := &FeedMessage{
					Header: FeedHeader{Timestamp: tcCase.feedTS},
					Entities: []Entity{{
						ID: "e_ts",
						TripUpdate: &TripUpdate{
							Trip:            TripDescriptor{TripID: "TR_TS", RouteID: "R_T1"},
							StopTimeUpdates: []StopTimeUpdate{{StopID: "SYN_S2", Arrival: &StopTimeEvent{Time: *at(30), hasTime: true}}},
						},
					}},
				}
				vs := tramVehiclesFromFeed(context.Background(), tramTbxAgencyID, nil, fm, nil, nil, now)
				if len(vs) != tcCase.wantLen {
					t.Fatalf("%s: got %d vehicles (%+v), want %d", tcCase.name, len(vs), vs, tcCase.wantLen)
				}
				if tcCase.wantLen > 0 && vs[0].ObservedAt != tcCase.wantTS {
					t.Fatalf("%s: got ObservedAt=%d, want %d", tcCase.name, vs[0].ObservedAt, tcCase.wantTS)
				}
			})
		}
	})

	t.Run("filtering_departure_fallback_and_route_resolution", func(t *testing.T) {
		// Cached timetable: TR_ROUTELINE has no tripLine ("") so it falls back to routeLine("R_TT" -> "T1").
		// TR_CASE has neither tripLine nor routeLine so it falls back to case-insensitive op.Lines match ("t1" -> "T1").
		// TR_NOLINE has unknown RouteID and no timetable entry -> skipped.
		// TR_NOPROF resolves to "T9" which has no profile -> skipped.
		tt := &rtTimetable{
			names: map[string]string{
				"L\x00TR_DEP":       "T1",
				"D\x00TR_DEP":       "",
				"L\x00TR_ROUTELINE": "",
				"Q\x00R_TT":         "T1",
				"D\x00TR_ROUTELINE": "",
				"L\x00TR_CASE":      "",
				"Q\x00t1":           "",
				"D\x00TR_CASE":      "",
				"L\x00TR_NOLINE":    "",
				"Q\x00R_UNKNOWN":    "",
				"D\x00TR_NOLINE":    "",
				"L\x00TR_NOPROF":    "T9",
				"D\x00TR_NOPROF":    "",
			},
		}

		fm := &FeedMessage{
			Header: FeedHeader{Timestamp: uint64(now.Unix())},
			Entities: []Entity{
				{ID: "e_deleted", IsDeleted: true, TripUpdate: &TripUpdate{Trip: TripDescriptor{TripID: "TR_DEL", RouteID: "R_T1"}}},
				{ID: "e_nil_tu"},
				{ID: "e_empty_trip", TripUpdate: &TripUpdate{Trip: TripDescriptor{TripID: "", RouteID: "R_T1"}}},
				{
					ID: "e_canceled",
					TripUpdate: &TripUpdate{
						Trip:            TripDescriptor{TripID: "TR_CANC", RouteID: "R_T1", ScheduleRelationship: gtfsTripCanceled},
						StopTimeUpdates: []StopTimeUpdate{{StopID: "SYN_S2", Arrival: &StopTimeEvent{Time: *at(30), hasTime: true}}},
					},
				},
				{
					// Exercises empty StopID skip, tUnix <= 0 skip, and Departure.Time fallback.
					ID: "e_dep_fallback",
					TripUpdate: &TripUpdate{
						Trip: TripDescriptor{TripID: "TR_DEP", RouteID: "R_T1"},
						StopTimeUpdates: []StopTimeUpdate{
							{StopID: "", Arrival: &StopTimeEvent{Time: *at(10), hasTime: true}},
							{StopID: "SYN_S1", Arrival: &StopTimeEvent{Time: zero, hasTime: true}},
							{StopID: "SYN_S2", Departure: &StopTimeEvent{Time: *at(40), hasTime: true}},
						},
					},
				},
				{
					// Duplicate TripID must be skipped.
					ID: "e_dep_duplicate",
					TripUpdate: &TripUpdate{
						Trip:            TripDescriptor{TripID: "TR_DEP", RouteID: "R_T1"},
						StopTimeUpdates: []StopTimeUpdate{{StopID: "SYN_S2", Arrival: &StopTimeEvent{Time: *at(10), hasTime: true}}},
					},
				},
				{
					// All stop ETAs outside [-30s, +240s] -> bestStopID == "" -> skipped.
					ID: "e_no_best_stop",
					TripUpdate: &TripUpdate{
						Trip: TripDescriptor{TripID: "TR_NOBEST", RouteID: "R_T1"},
						StopTimeUpdates: []StopTimeUpdate{
							{StopID: "SYN_S1", Arrival: &StopTimeEvent{Time: *at(-60), hasTime: true}},
							{StopID: "SYN_S2", Arrival: &StopTimeEvent{Time: *at(400), hasTime: true}},
						},
					},
				},
				{
					// Timetable routeLine fallback when tripLine is empty.
					ID: "e_routeline",
					TripUpdate: &TripUpdate{
						Trip:            TripDescriptor{TripID: "TR_ROUTELINE", RouteID: "R_TT"},
						StopTimeUpdates: []StopTimeUpdate{{StopID: "SYN_S2", Arrival: &StopTimeEvent{Time: *at(25), hasTime: true}}},
					},
				},
				{
					// Case-insensitive RouteID match against op.Lines Code ("t1" -> "T1").
					ID: "e_case_route",
					TripUpdate: &TripUpdate{
						Trip:            TripDescriptor{TripID: "TR_CASE", RouteID: "t1"},
						StopTimeUpdates: []StopTimeUpdate{{StopID: "SYN_S2", Arrival: &StopTimeEvent{Time: *at(30), hasTime: true}}},
					},
				},
				{
					// Unresolvable lineCode -> skipped.
					ID: "e_no_line",
					TripUpdate: &TripUpdate{
						Trip:            TripDescriptor{TripID: "TR_NOLINE", RouteID: "R_UNKNOWN"},
						StopTimeUpdates: []StopTimeUpdate{{StopID: "SYN_S2", Arrival: &StopTimeEvent{Time: *at(30), hasTime: true}}},
					},
				},
				{
					// Resolved lineCode "T9" has nil profile -> skipped.
					ID: "e_no_prof",
					TripUpdate: &TripUpdate{
						Trip:            TripDescriptor{TripID: "TR_NOPROF", RouteID: "R_NOPROF"},
						StopTimeUpdates: []StopTimeUpdate{{StopID: "SYN_S2", Arrival: &StopTimeEvent{Time: *at(30), hasTime: true}}},
					},
				},
			},
		}

		vs := tramVehiclesFromFeed(context.Background(), tramTbxAgencyID, tt, fm, nil, nil, now)
		byTrip := map[string]rtVehicle{}
		for _, v := range vs {
			byTrip[v.TripID] = v
		}
		if len(byTrip) != 3 {
			t.Fatalf("expected 3 valid trams (TR_DEP, TR_ROUTELINE, TR_CASE), got %d: %+v", len(byTrip), byTrip)
		}
		for _, wantTrip := range []string{"TR_DEP", "TR_ROUTELINE", "TR_CASE"} {
			v, ok := byTrip[wantTrip]
			if !ok {
				t.Fatalf("missing expected trip %s in %+v", wantTrip, byTrip)
			}
			if v.LineCode != "T1" || v.StopID != "SYN_S2" {
				t.Fatalf("trip %s: unexpected line/stop %+v", wantTrip, v)
			}
		}
	})
}

type tramRoundTripFunc func(*http.Request) (*http.Response, error)

func (f tramRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type tramErrReadCloser struct{}

func (tramErrReadCloser) Read([]byte) (int, error) { return 0, errors.New("simulated body read error") }
func (tramErrReadCloser) Close() error             { return nil }
