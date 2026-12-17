package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseReusETA(t *testing.T) {
	t.Parallel()
	cases := []struct {
		body string
		mins int
		live bool
	}{
		{`{"timetoarrival": 5}`, 5, true},
		{`{"timetoarrival": "12"}`, 12, true},
		{`{"timetoarrival": "Imminent"}`, 0, true},
		{`{"timetoarrival": "CONSULTEU HORARI"}`, 0, false},
		{`{"timetoarrival": null}`, 0, false},
		{`not json`, 0, false},
	}
	for _, tc := range cases {
		m, live := parseReusETA([]byte(tc.body))
		if live != tc.live || m != tc.mins {
			t.Errorf("parseReusETA(%s) = (%d, %v), want (%d, %v)", tc.body, m, live, tc.mins, tc.live)
		}
	}
}

func TestReusNumericStopID(t *testing.T) {
	t.Parallel()
	if got := reusNumericStopID("REU_042"); got != "42" {
		t.Fatalf("reusNumericStopID(REU_042) = %q, want 42", got)
	}
	if got := reusNumericStopID("105"); got != "105" {
		t.Fatalf("reusNumericStopID(105) = %q, want 105", got)
	}
	if got := reusNumericStopID("abc"); got != "" {
		t.Fatalf("reusNumericStopID(abc) = %q, want empty", got)
	}
}

func TestReusEstimateLineBuses(t *testing.T) {
	t.Parallel()
	route := rtRoute{Code: "L10", Name: "Montserrat - Barri Gaudí", Color: "#c8102e"}
	prof := &rtLineProfile{
		Code: "L10",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    "Barri Gaudí",
			Stops: []rtLineStop{
				{ID: "1", Name: "Montserrat", Lat: 41.145, Lon: 1.100},
				{ID: "2", Name: "Oques", Lat: 41.155, Lon: 1.105},
				{ID: "3", Name: "Barri Gaudí", Lat: 41.165, Lon: 1.110},
			},
		}},
	}
	buses := reusEstimateLineBusesFromSamples(route, prof, "both", map[string]int{"2": 3}, time.Now())
	if len(buses) != 1 {
		t.Fatalf("expected 1 estimated Reus bus, got %d", len(buses))
	}
	o := buses[0].(*Obj)
	if o.Str("agencyId") != reusAgencyID || o.Str("lineRef") != "reus_transport:L10" {
		t.Errorf("unexpected Reus bus metadata: agencyId=%q lineRef=%q", o.Str("agencyId"), o.Str("lineRef"))
	}
}

func TestMatchGtfsRouteFilterAndAtmUrbanFormat(t *testing.T) {
	t.Parallel()
	if !matchGtfsRouteFilter(tusSabadellFilter, "TUS_109", "TUS_979") {
		t.Error("expected TUS_109 to match tusSabadellFilter")
	}
	if matchGtfsRouteFilter(tusSabadellFilter, "AMB_44", "AMB_B25") {
		t.Error("expected AMB_44 not to match tusSabadellFilter")
	}
	if !matchGtfsRouteFilter(atmUrbanFilter, "FIG_47", "FIG_416") {
		t.Error("expected FIG_47 to match atmUrbanFilter")
	}
	if !matchGtfsRouteFilter(atmUrbanFilter, "ALS_720", "ALS_3229") {
		t.Error("expected ALS_3229 to match atmUrbanFilter")
	}
	if matchGtfsRouteFilter(atmUrbanFilter, "ALS_720", "ALS_9999") {
		t.Error("expected ALS_9999 not to match atmUrbanFilter")
	}
	if matchGtfsRouteFilter(atmUrbanFilter, "TEI_1", "TEI_53") {
		t.Error("expected invalid Banyoles route TEI_53 not to match atmUrbanFilter")
	}
	if matchGtfsRouteFilter(atmUrbanFilter, "TEI_1", "TEI_999") {
		t.Error("expected unmapped TEI_ route not to match atmUrbanFilter")
	}
	if matchGtfsRouteFilter(atmUrbanFilter, "HIF_1", "TRD_fzvo") {
		t.Error("expected stale TRD_fzvo under HIF_1 not to match atmUrbanFilter")
	}
	if matchGtfsRouteFilter(atmUrbanFilter, "HIF_1", "TRD_zrwf") {
		t.Error("expected stale TRD_zrwf under HIF_1 not to match atmUrbanFilter")
	}

	matchCases := []struct {
		agencyID string
		routeID  string
	}{
		{"TRD_", "TRD_1"},
		{"TRD_1", "TRD_1"},
		{"TOR_1", "TOR_fzvo"},
		{"TOR_1", "TOR_zrwf"},
		{"TOR_1", "TOR_abcd"},
		{"TEI_1", "TEI_1648"},
		{"TEI_1", "TEI_1648.1"},
		{"TEI_1", "TEI_530"},
		{"TEI_1", "TEI_531"},
		{"TEI_1", "TEI_532"},
		{"PIE_1", "PIE_1"},
		{"VHI_1", "VHI_1"},
		{"MAC_1", "MAC_1"},
		{"SUR_1", "SUR_1"},
		{"FOG_1", "FOG_1"},
		{"BIS_1", "BIS_ny71"},
		{"MOR_1", "MOR_1"},
	}
	for _, tc := range matchCases {
		if !matchGtfsRouteFilter(atmUrbanFilter, tc.agencyID, tc.routeID) {
			t.Errorf("expected (%q, %q) to match atmUrbanFilter", tc.agencyID, tc.routeID)
		}
	}

	formatCases := []struct {
		agencyID  string
		routeID   string
		shortName string
		longName  string
		wantCode  string
		wantName  string
	}{
		{"FIG_47", "FIG_416", "L1", "Vilatenim - Geriàtric", "FIG-L1", "Figueres · Vilatenim - Geriàtric"},
		{"TRD_", "TRD_1", "U1", "Urbanitzacions 1", "TRD-U1", "Tordera · Urbanitzacions 1"},
		{"TRD_", "TRD_5", "Citybus", "", "TRD-Citybus", "Tordera · Citybus"},
		{"TOR_1", "TOR_fzvo", "L1", "Pl. del Mar - Rotonda N-340 (C. Comercial)", "TDB-L1", "Torredembarra · Pl. del Mar - Rotonda N-340 (C. Comercial)"},
		{"TOR_1", "TOR_zrwf", "L2", "Pl. del Mar - Rotonda N-340 (C. Comercial) per Poligon Centre Onada", "TDB-L2", "Torredembarra · Pl. del Mar - Rotonda N-340 (C. Comercial) per Poligon Centre Onada"},
		{"TTS_1", "TTS_2", "L2", "Línia 2", "TOR-L2", "Tortosa · Línia 2"},
		{"TEI_1", "TEI_1648", "L053", "Bus Banyoles", "BAN-L053", "Bus Banyoles"},
		{"TEI_1", "TEI_1648.2", "L053", "Circular", "BAN-L053", "Banyoles · Circular"},
		{"TEI_1", "TEI_530", "LB", "Sant Miquel - Hospital - Pla de Dalt", "OLO-LB", "Olot · Sant Miquel - Hospital - Pla de Dalt"},
		{"TEI_1", "TEI_531", "LC", "Les Tries - Hospital - Hostal del Sol", "OLO-LC", "Olot · Les Tries - Hospital - Hostal del Sol"},
		{"TEI_1", "TEI_532.1", "LD", "Sant Pere Màrtir - Estació - Hospital", "OLO-LD", "Olot · Sant Pere Màrtir - Estació - Hospital"},
		{"TEI_1", "TEI_999", "L9", "Interurbà", "L9", "Interurbà"},
		{"PIE_1", "PIE_1", "P1", "Línia P1", "PIE-P1", "Piera · Línia P1"},
		{"VHI_1", "VHI_1", "Alm-Van (lab)", "L'Almadrava-L'Hospitalet-Vandellós", "VHI-Alm-Van (lab)", "Vandellòs i l'Hospitalet de l'Infant · L'Almadrava-L'Hospitalet-Vandellós"},
		{"MAC_1", "MAC_1", "MBRBT-RNF1", "Montbarbat - Renfe", "MAC-MBRBT-RNF1", "Maçanet de la Selva · Montbarbat - Renfe"},
		{"SUR_1", "SUR_1", "Dill-Div", "Dilluns a divendres curs escolar", "SUR-Dill-Div", "Súria · Dilluns a divendres curs escolar"},
		{"FOG_1", "FOG_1", "R1", "Ruta 1", "FOG-R1", "Fogars de la Selva · Ruta 1"},
		{"BIS_1", "BIS_ny71", "L1", "Línia 1", "BIS-L1", "la Bisbal del Penedès · Línia 1"},
		{"MOR_1", "MOR_1", "M1", "La Figuera - Móra d'Ebre (Hospital) - La Figuera", "MOR-M1", "La Figuera - Móra d'Ebre (Hospital) - La Figuera"},
	}
	for _, tc := range formatCases {
		code, name := formatAtmUrbanRoute(tc.agencyID, tc.routeID, tc.shortName, tc.longName)
		if code != tc.wantCode || name != tc.wantName {
			t.Errorf("formatAtmUrbanRoute(%q, %q, %q, %q) = (%q, %q), want (%q, %q)",
				tc.agencyID, tc.routeID, tc.shortName, tc.longName, code, name, tc.wantCode, tc.wantName)
		}
	}
}

func TestCataloniaUrbanSourcesGate(t *testing.T) {
	t.Setenv("ARRIBO_CATALONIA_URBAN", "0")
	t.Setenv("NAP_API_KEY", "testkey")
	if got := cataloniaUrbanSources(); len(got) != 0 {
		t.Fatalf("expected 0 sources when disabled, got %d", len(got))
	}
	t.Setenv("ARRIBO_CATALONIA_URBAN", "1")
	got := cataloniaUrbanSources()
	if len(got) != 4 {
		t.Fatalf("expected 4 Catalonia urban sources, got %d", len(got))
	}
}

func TestReusMergeLiveAndGTFSSuppressesOnlyMatchedTrip(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 16, 9, 55, 0, 0, madrid)
	ts := func(hh, mm, ss int) int64 {
		return time.Date(2026, 12, 16, hh, mm, ss, 0, madrid).Unix()
	}

	// 10-minute headway (10:00, 10:10, 10:20) plus a neighbouring trip at 10:07 within 3 min of
	// an 8-min (10:08) or 9-min (10:09) late arrival: matchedIdx >= 0 must hide only the matched
	// trip and keep the neighbouring trip within 3 minutes of exp visible.
	gtfsDeps := []railDeparture{
		{TripID: "t1000", DirectionID: 0, Headsign: "Barri Gaudí", DepartUnix: ts(10, 0, 0)},
		{TripID: "t1007", DirectionID: 0, Headsign: "Barri Gaudí", DepartUnix: ts(10, 7, 0)},
		{TripID: "t1010", DirectionID: 0, Headsign: "Barri Gaudí", DepartUnix: ts(10, 10, 0)},
		{TripID: "t1020", DirectionID: 0, Headsign: "Barri Gaudí", DepartUnix: ts(10, 20, 0)},
	}
	for _, tc := range []struct {
		mins      int
		wantSched string
		wantTrips []string
	}{
		{13, "10:07", []string{"t1000", "t1010", "t1020"}}, // 10:08 matches 10:07 (+1m), keeps 10:10 (2m away)
		{14, "10:10", []string{"t1000", "t1007", "t1020"}}, // 10:09 matches 10:10 (-1m), keeps 10:07 (2m away)
	} {
		deps := reusMergeLiveAndGTFS(tc.mins, "0", gtfsDeps, now)
		if len(deps) != 4 {
			t.Fatalf("mins=%d: expected 4 deps (1 live + 3 theoretical), got %d: %s", tc.mins, len(deps), toJSON(deps))
		}
		live := deps[0].(*Obj)
		if !truthy(live.Get("isRealTime")) || jsString(live.Get("scheduledTime")) != tc.wantSched {
			t.Fatalf("mins=%d: expected live dep matched to %s, got %s", tc.mins, tc.wantSched, toJSON(live))
		}
		gotTrips := []string{}
		for _, raw := range deps[1:] {
			gotTrips = append(gotTrips, jsString(raw.(*Obj).Get("tripId")))
		}
		if len(gotTrips) != len(tc.wantTrips) || gotTrips[0] != tc.wantTrips[0] || gotTrips[1] != tc.wantTrips[1] || gotTrips[2] != tc.wantTrips[2] {
			t.Fatalf("mins=%d: expected theoretical trips %v, got %v", tc.mins, tc.wantTrips, gotTrips)
		}
	}

	// Matched early/on-time trip (10:02 matching 10:00, +2m) with a neighbouring trip at 10:04:30
	// (2.5 min from exp): matchedIdx == 0 hides only t1000 and keeps t1004 visible.
	tightGTFS := []railDeparture{
		{TripID: "t1000", DirectionID: 0, Headsign: "Barri Gaudí", DepartUnix: ts(10, 0, 0)},
		{TripID: "t1004", DirectionID: 0, Headsign: "Barri Gaudí", DepartUnix: ts(10, 4, 30)},
		{TripID: "t1010", DirectionID: 0, Headsign: "Barri Gaudí", DepartUnix: ts(10, 10, 0)},
	}
	tightDeps := reusMergeLiveAndGTFS(7, "0", tightGTFS, now) // 10:02
	if len(tightDeps) != 3 {
		t.Fatalf("tight: expected 3 deps (10:02 live + 10:04 + 10:10), got %d: %s", len(tightDeps), toJSON(tightDeps))
	}
	if jsString(tightDeps[0].(*Obj).Get("scheduledTime")) != "10:00" {
		t.Fatalf("tight: expected live dep matched to 10:00, got %s", toJSON(tightDeps[0]))
	}
	if jsString(tightDeps[1].(*Obj).Get("tripId")) != "t1004" {
		t.Fatalf("tight: expected neighbouring trip t1004 to stay visible, got %s", toJSON(tightDeps[1]))
	}

	// Unmatched live bus (matchedIdx < 0: exp=10:00, earliest GTFS trip at 10:10 is 10m away > 5m max early):
	// live bus stays unmatched and all future GTFS trips remain visible.
	unmatchedGTFS := []railDeparture{
		{TripID: "t1010", DirectionID: 0, Headsign: "Barri Gaudí", DepartUnix: ts(10, 10, 0)},
		{TripID: "t1020", DirectionID: 0, Headsign: "Barri Gaudí", DepartUnix: ts(10, 20, 0)},
	}
	unmatchedDeps := reusMergeLiveAndGTFS(5, "0", unmatchedGTFS, now) // 10:00
	if len(unmatchedDeps) != 3 {
		t.Fatalf("unmatched: expected 3 deps (10:00 live + 10:10 + 10:20), got %d: %s", len(unmatchedDeps), toJSON(unmatchedDeps))
	}
	liveUnmatched := unmatchedDeps[0].(*Obj)
	if jsString(liveUnmatched.Get("delaySource")) != "reus_amersam_unofficial" || liveUnmatched.Get("delayMins") != nil {
		t.Fatalf("unmatched: expected unmatched live metadata, got %s", toJSON(liveUnmatched))
	}
}

func resetReusStateForTest(t *testing.T) {
	t.Helper()
	backoffKey := "reus:" + upstreamHostKey(reusLiveBaseURL)
	clearState := func() {
		reusStopCache.mu.Lock()
		reusStopCache.entries = map[string]reusCacheEntry{}
		reusStopCache.mu.Unlock()
		reusLineCache.mu.Lock()
		reusLineCache.entries = map[string]reusLineCacheEntry{}
		reusLineCache.mu.Unlock()
		reusFleetLive.Store(nil)
		upstreamGuard.reset(backoffKey)
	}
	clearState()
	origTransport := rtHTTP.Transport
	t.Cleanup(func() {
		rtHTTP.Transport = origTransport
		clearState()
	})
}

func TestReusSourceGate(t *testing.T) {
	t.Setenv("ARRIBO_REUS", "0")
	t.Setenv("NAP_API_KEY", "test-key")
	if _, ok := reusSource(); ok {
		t.Fatal("expected reusSource disabled when ARRIBO_REUS=0")
	}
	t.Setenv("ARRIBO_REUS", "1")
	t.Setenv("NAP_API_KEY", "")
	if _, ok := reusSource(); ok {
		t.Fatal("expected reusSource disabled without NAP_API_KEY")
	}
	t.Setenv("NAP_API_KEY", "test-key")
	src, ok := reusSource()
	if !ok || src.AgencyID != reusAgencyID || !src.noHistory || src.staticHeaders["ApiKey"] != "test-key" {
		t.Fatalf("unexpected reusSource: ok=%v src=%+v", ok, src)
	}
}

func TestFetchReusStopETAFaultsAndCache(t *testing.T) {
	resetReusStateForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	backoffKey := "reus:" + upstreamHostKey(reusLiveBaseURL)

	var calls atomic.Int32
	var handler func(*http.Request) (*http.Response, error)
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return handler(r)
	})

	// 1. Invalid inputs do not issue HTTP requests.
	if m, live := fetchReusStopETA(ctx, "", "42", now); live || m != 0 {
		t.Fatalf("empty lineCode = (%d, %v), want (0, false)", m, live)
	}
	if m, live := fetchReusStopETA(ctx, "L10", "non-numeric", now); live || m != 0 {
		t.Fatalf("non-numeric stopID = (%d, %v), want (0, false)", m, live)
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls for invalid args, got %d", calls.Load())
	}

	// 2. HTTP 200 happy path, cache hit within TTL, and re-fetch after TTL expiry.
	var gotPath string
	handler = func(r *http.Request) (*http.Response, error) {
		gotPath = r.URL.Path
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"timetoarrival": 6}`)),
		}, nil
	}
	if m, live := fetchReusStopETA(ctx, "l10", "REU_042", now); !live || m != 6 {
		t.Fatalf("HTTP 200 = (%d, %v), want (6, true)", m, live)
	}
	if !strings.HasSuffix(gotPath, "/L10/42") {
		t.Errorf("unexpected request path %q, want suffix /L10/42", gotPath)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 HTTP call, got %d", calls.Load())
	}
	// Cache hit within reusCacheTTL.
	if m, live := fetchReusStopETA(ctx, "L10", "42", now.Add(10*time.Second)); !live || m != 6 {
		t.Fatalf("cache hit = (%d, %v), want (6, true)", m, live)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected cache hit (still 1 HTTP call), got %d", calls.Load())
	}
	// Expired TTL triggers fresh fetch.
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"timetoarrival": 4}`)),
		}, nil
	}
	if m, live := fetchReusStopETA(ctx, "L10", "42", now.Add(reusCacheTTL+time.Second)); !live || m != 4 {
		t.Fatalf("post-TTL fetch = (%d, %v), want (4, true)", m, live)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 HTTP calls after TTL expiry, got %d", calls.Load())
	}

	// 3. HTTP 429 with Retry-After activates upstreamGuard cooldown.
	calls.Store(0)
	handler = func(r *http.Request) (*http.Response, error) {
		h := make(http.Header)
		h.Set("Retry-After", "30")
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader("rate limited")),
		}, nil
	}
	if m, live := fetchReusStopETA(ctx, "L10", "99", now); live || m != 0 {
		t.Fatalf("HTTP 429 = (%d, %v), want (0, false)", m, live)
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 429")
	}
	// Cooldown skips subsequent network call.
	if m, live := fetchReusStopETA(ctx, "L10", "100", now); live || m != 0 {
		t.Fatalf("cooldown call = (%d, %v), want (0, false)", m, live)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected cooldown to suppress 2nd HTTP call, got %d", calls.Load())
	}
	upstreamGuard.reset(backoffKey)

	// 4. HTTP 503 activates upstreamGuard cooldown.
	calls.Store(0)
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("unavailable")),
		}, nil
	}
	if m, live := fetchReusStopETA(ctx, "L10", "101", now); live || m != 0 {
		t.Fatalf("HTTP 503 = (%d, %v), want (0, false)", m, live)
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 503")
	}
	upstreamGuard.reset(backoffKey)

	// 5. Transport error returns (0, false) cleanly.
	handler = func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("synthetic dial failure")
	}
	if m, live := fetchReusStopETA(ctx, "L10", "102", now); live || m != 0 {
		t.Fatalf("transport error = (%d, %v), want (0, false)", m, live)
	}

	// 6. Malformed JSON returns (0, false) and caches the non-live entry.
	calls.Store(0)
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{malformed json`)),
		}, nil
	}
	if m, live := fetchReusStopETA(ctx, "L10", "103", now); live || m != 0 {
		t.Fatalf("malformed JSON = (%d, %v), want (0, false)", m, live)
	}
	if m, live := fetchReusStopETA(ctx, "L10", "103", now.Add(5*time.Second)); live || m != 0 {
		t.Fatalf("cached malformed JSON = (%d, %v), want (0, false)", m, live)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected malformed non-live entry cached (1 call), got %d", calls.Load())
	}

	// 7. Cache eviction at reusCacheMax: expired entries evicted first, then oldest fresh entry.
	reusStopCache.mu.Lock()
	reusStopCache.entries = make(map[string]reusCacheEntry, reusCacheMax)
	for i := 0; i < reusCacheMax; i++ {
		at := now.Add(-time.Duration(reusCacheMax-i) * time.Millisecond)
		if i == 0 {
			at = now.Add(-reusCacheTTL - time.Minute) // expired
		}
		reusStopCache.entries[fmt.Sprintf("L99|%d", i)] = reusCacheEntry{at: at, mins: 1, live: true}
	}
	reusStopCache.mu.Unlock()

	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"timetoarrival": 2}`)),
		}, nil
	}
	if m, live := fetchReusStopETA(ctx, "L10", "700", now); !live || m != 2 {
		t.Fatalf("eviction insert 1 = (%d, %v), want (2, true)", m, live)
	}
	reusStopCache.mu.Lock()
	_, expiredStillPresent := reusStopCache.entries["L99|0"]
	sizeAfterExpired := len(reusStopCache.entries)
	reusStopCache.mu.Unlock()
	if expiredStillPresent {
		t.Error("expected expired entry L99|0 to be evicted")
	}
	if sizeAfterExpired > reusCacheMax {
		t.Errorf("cache size %d exceeded reusCacheMax %d", sizeAfterExpired, reusCacheMax)
	}

	// Now all reusCacheMax entries are fresh; inserting another must evict the oldest (L99|1).
	if m, live := fetchReusStopETA(ctx, "L10", "701", now); !live || m != 2 {
		t.Fatalf("eviction insert 2 = (%d, %v), want (2, true)", m, live)
	}
	reusStopCache.mu.Lock()
	_, oldestStillPresent := reusStopCache.entries["L99|1"]
	sizeAfterOldest := len(reusStopCache.entries)
	reusStopCache.mu.Unlock()
	if oldestStillPresent {
		t.Error("expected oldest fresh entry L99|1 to be evicted")
	}
	if sizeAfterOldest > reusCacheMax {
		t.Errorf("cache size %d exceeded reusCacheMax %d", sizeAfterOldest, reusCacheMax)
	}
}

func TestReusLiveDeparturesAndFallback(t *testing.T) {
	resetReusStateForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 15, 0, 0, madrid)
	stop := rtLineStop{ID: "REU_042", Name: "Oques", Lat: 41.155, Lon: 1.105}

	var calls atomic.Int32
	var body string
	status := http.StatusOK
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{
			StatusCode: status,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	// Disabled env gate returns nil without HTTP calls.
	t.Setenv("ARRIBO_REUS", "0")
	if got := reusLiveDepartures(ctx, stop, "L10", "0", now); got != nil {
		t.Fatalf("expected nil when ARRIBO_REUS=0, got %s", toJSON(got))
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls when disabled, got %d", calls.Load())
	}

	// Enabled with live numeric ETA returns departure board.
	t.Setenv("ARRIBO_REUS", "1")
	body = `{"timetoarrival": 4}`
	got := reusLiveDepartures(ctx, stop, "L10", "0", now)
	if got == nil {
		t.Fatal("expected live Reus departures, got nil")
	}
	if got.Str("source") != "reus_amersam_unofficial" || got.Get("unofficial") != true || got.Str("attribution") != reusAttribution {
		t.Errorf("unexpected response metadata: %s", toJSON(got))
	}
	deps := got.Arr("departures")
	if len(deps) < 1 || deps[0].(*Obj).Num("minutesAway") != 4 || deps[0].(*Obj).Get("isRealTime") != true {
		t.Errorf("unexpected departures: %s", toJSON(deps))
	}

	// CONSULTEU HORARI returns nil so caller falls back to GTFS timetable.
	stop2 := rtLineStop{ID: "REU_043", Name: "Pl. Llibertat", Lat: 41.156, Lon: 1.108}
	body = `{"timetoarrival": "CONSULTEU HORARI"}`
	if fallback := reusLiveDepartures(ctx, stop2, "L10", "0", now); fallback != nil {
		t.Fatalf("expected nil fallback for CONSULTEU HORARI, got %s", toJSON(fallback))
	}

	// Upstream HTTP 500 returns nil so caller falls back to GTFS timetable.
	stop3 := rtLineStop{ID: "REU_044", Name: "Estació", Lat: 41.158, Lon: 1.110}
	status = http.StatusInternalServerError
	body = "error"
	if fallback := reusLiveDepartures(ctx, stop3, "L10", "0", now); fallback != nil {
		t.Fatalf("expected nil fallback for HTTP 500, got %s", toJSON(fallback))
	}
}

func TestReusBusLineBusesAndAllVehicles(t *testing.T) {
	resetReusStateForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 30, 0, 0, madrid)

	op := &rtCatalogOp{
		AgencyID: reusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "L10", Name: "Montserrat - Barri Gaudí", Color: "#c8102e"}},
		Profiles: map[string]*rtLineProfile{
			"L10": {
				Code: "L10",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Barri Gaudí",
					Stops: []rtLineStop{
						{ID: "1", Name: "Montserrat", Lat: 41.145, Lon: 1.100},
						{ID: "2", Name: "Oques", Lat: 41.155, Lon: 1.105},
						{ID: "3", Name: "Barri Gaudí", Lat: 41.165, Lon: 1.110},
					},
				}},
			},
		},
	}

	var calls atomic.Int32
	status := http.StatusOK
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if status != http.StatusOK {
			return &http.Response{
				StatusCode: status,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("fail")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"timetoarrival": 3}`)),
		}, nil
	})

	t.Setenv("ARRIBO_REUS", "0")
	if got := reusBusLineBuses(ctx, op, "L10", "0", now); len(got) != 0 {
		t.Fatalf("expected empty when disabled, got %d", len(got))
	}

	t.Setenv("ARRIBO_REUS", "1")
	if got := reusBusLineBuses(ctx, nil, "L10", "0", now); len(got) != 0 {
		t.Fatalf("expected empty for nil op, got %d", len(got))
	}
	if got := reusBusLineBuses(ctx, op, "L99", "0", now); len(got) != 0 {
		t.Fatalf("expected empty for unknown line, got %d", len(got))
	}

	// Happy path populates reusLineCache; second call hits cache with 0 extra HTTP requests.
	buses := reusBusLineBuses(ctx, op, "L10", "0", now)
	if len(buses) == 0 {
		t.Fatal("expected at least 1 estimated Reus bus")
	}
	firstCalls := calls.Load()
	if firstCalls == 0 {
		t.Fatal("expected HTTP calls to sample stops")
	}
	cached := reusBusLineBuses(ctx, op, "L10", "0", now.Add(5*time.Second))
	if len(cached) != len(buses) || calls.Load() != firstCalls {
		t.Fatalf("expected cached line buses (%d == %d) with no new HTTP calls (%d == %d)", len(cached), len(buses), calls.Load(), firstCalls)
	}

	// Pre-fill reusLineCache to reusLineCacheMax and verify eviction on upstream failure fallback.
	reusStopCache.mu.Lock()
	reusStopCache.entries = map[string]reusCacheEntry{}
	reusStopCache.mu.Unlock()
	reusLineCache.mu.Lock()
	reusLineCache.entries = make(map[string]reusLineCacheEntry, reusLineCacheMax)
	for i := 0; i < reusLineCacheMax; i++ {
		reusLineCache.entries[fmt.Sprintf("OLD%d\x00both", i)] = reusLineCacheEntry{at: now, buses: nil}
	}
	reusLineCache.mu.Unlock()

	status = http.StatusServiceUnavailable
	empty := reusBusLineBuses(ctx, op, "L10", "both", now)
	if len(empty) != 0 {
		t.Fatalf("expected empty fallback on HTTP 503, got %d", len(empty))
	}
	reusLineCache.mu.Lock()
	lineCacheSize := len(reusLineCache.entries)
	reusLineCache.mu.Unlock()
	if lineCacheSize != 1 {
		t.Errorf("expected full reusLineCache to reset to 1 entry, got %d", lineCacheSize)
	}

	// reusAllVehicles: nil, stale, and fresh with/without bbox.
	if got := reusAllVehicles(now, nil); got != nil {
		t.Fatalf("expected nil when reusFleetLive is empty, got %v", got)
	}
	v1 := O("id", "REUS_1", "lat", 41.155, "lon", 1.105)
	v2 := O("id", "REUS_2", "lat", 41.200, "lon", 1.200)
	reusFleetLive.Store(&reusFleetSnap{at: now.Add(-reusLineMaxAge - time.Minute), vehicles: []*Obj{v1}})
	if got := reusAllVehicles(now, nil); got != nil {
		t.Fatalf("expected nil for stale snapshot, got %v", got)
	}
	reusFleetLive.Store(&reusFleetSnap{at: now, vehicles: []*Obj{v1, v2}})
	if got := reusAllVehicles(now, nil); len(got) != 2 {
		t.Fatalf("expected 2 vehicles without bbox, got %d", len(got))
	}
	box := &trainBox{minLat: 41.14, maxLat: 41.17, minLon: 1.09, maxLon: 1.12}
	if got := reusAllVehicles(now, box); len(got) != 1 || got[0].(*Obj).Str("id") != "REUS_1" {
		t.Fatalf("expected only REUS_1 inside bbox, got %v", got)
	}
}

func TestReusLiveDeparturesGTFSDelayOverlay(t *testing.T) {
	resetReusStateForTest(t)
	t.Setenv("ARRIBO_REUS", "1")
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 15, 0, 0, madrid)
	stop := rtLineStop{ID: "REU_042", Name: "Oques", Lat: 41.600, Lon: 1.500}
	outOfWindowStop := rtLineStop{ID: "REU_043", Name: "Mercat", Lat: 41.600, Lon: 1.500}

	registerSyntheticBusTimetable(t, reusAgencyID, []syntheticGTFSTrip{
		{RouteCode: "L10", DirectionID: 0, Headsign: "Barri Gaudí", StopID: "REU_042", DepartHHMM: "10:20:00"},
		{RouteCode: "L10", DirectionID: 0, Headsign: "Barri Gaudí", StopID: "REU_042", DepartHHMM: "10:35:00"},
		{RouteCode: "L10", DirectionID: 1, Headsign: "Montserrat", StopID: "REU_042", DepartHHMM: "10:25:00"},
		{RouteCode: "L10", DirectionID: 0, Headsign: "Barri Gaudí", StopID: "REU_043", DepartHHMM: "10:35:00"},
	})

	var etaBody string
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(etaBody)),
		}, nil
	})
	clearCache := func() {
		reusStopCache.mu.Lock()
		reusStopCache.entries = map[string]reusCacheEntry{}
		reusStopCache.mu.Unlock()
	}

	// 1. Direction "0": live ETA 9 min (10:24) matches 10:20 (+4 min delayed) and keeps 10:35 visible.
	etaBody = `{"timetoarrival": 9}`
	got0 := reusLiveDepartures(ctx, stop, "L10", "0", now)
	if got0 == nil {
		t.Fatal("expected Reus dir=0 departures, got nil")
	}
	deps0 := got0.Arr("departures")
	if len(deps0) != 2 {
		t.Fatalf("dir=0: expected 2 departures (1 live + 1 scheduled), got %d (%s)", len(deps0), toJSON(deps0))
	}
	live0 := deps0[0].(*Obj)
	if live0.Str("scheduledTime") != "10:20" || live0.Num("delayMins") != 4 ||
		live0.Str("delayStatus") != "delayed" || live0.Str("delayBadgeText") != "+4 min" ||
		live0.Str("delaySource") != "timetable" {
		t.Errorf("dir=0 live dep = %s", toJSON(live0))
	}
	if deps0[1].(*Obj).Str("scheduledTime") != "10:35" || deps0[1].(*Obj).Get("isTheoretical") != true {
		t.Errorf("dir=0 theoretical dep = %s", toJSON(deps0[1]))
	}

	// 2. Direction "1": live ETA 10 min (10:25) matches 10:25 (0 min on_time).
	clearCache()
	etaBody = `{"timetoarrival": 10}`
	got1 := reusLiveDepartures(ctx, stop, "L10", "1", now)
	if got1 == nil {
		t.Fatal("expected Reus dir=1 departures, got nil")
	}
	deps1 := got1.Arr("departures")
	if len(deps1) != 1 {
		t.Fatalf("dir=1: expected 1 departure, got %d (%s)", len(deps1), toJSON(deps1))
	}
	live1 := deps1[0].(*Obj)
	if live1.Str("scheduledTime") != "10:25" || live1.Num("delayMins") != 0 ||
		live1.Str("delayStatus") != "on_time" || live1.Str("delayBadgeText") != "A l'hora" ||
		live1.Str("delaySource") != "timetable" {
		t.Errorf("dir=1 live dep = %s", toJSON(live1))
	}

	// 3. Direction "" (both directions): live ETA 3 min (10:18) matches 10:20 (-2 min early).
	clearCache()
	etaBody = `{"timetoarrival": 3}`
	gotBoth := reusLiveDepartures(ctx, stop, "L10", "", now)
	if gotBoth == nil {
		t.Fatal("expected Reus dir='' departures, got nil")
	}
	depsBoth := gotBoth.Arr("departures")
	if len(depsBoth) != 3 {
		t.Fatalf("dir='': expected 3 departures (1 live + 2 remaining scheduled), got %d (%s)", len(depsBoth), toJSON(depsBoth))
	}
	liveBoth := depsBoth[0].(*Obj)
	if liveBoth.Str("scheduledTime") != "10:20" || liveBoth.Num("delayMins") != -2 ||
		liveBoth.Str("delayStatus") != "early" || liveBoth.Str("delayBadgeText") != "−2 min" ||
		liveBoth.Str("delaySource") != "timetable" {
		t.Errorf("dir='' live dep = %s", toJSON(liveBoth))
	}

	// 4. Out-of-window fallback: REU_043 only has 10:35; live ETA 4 min (10:19, -16 min < -5m window)
	//    keeps fallback live metadata ("reus_amersam_unofficial") and preserves 10:35 theoretical departure.
	clearCache()
	etaBody = `{"timetoarrival": 4}`
	gotFallback := reusLiveDepartures(ctx, outOfWindowStop, "L10", "0", now)
	if gotFallback == nil {
		t.Fatal("expected Reus out-of-window departures, got nil")
	}
	depsFB := gotFallback.Arr("departures")
	if len(depsFB) != 2 {
		t.Fatalf("fallback: expected 2 departures, got %d (%s)", len(depsFB), toJSON(depsFB))
	}
	liveFB := depsFB[0].(*Obj)
	if liveFB.Get("delayMins") != nil || liveFB.Str("delayStatus") != "live" ||
		liveFB.Str("delayBadgeText") != "Temps real" || liveFB.Str("delaySource") != "reus_amersam_unofficial" {
		t.Errorf("fallback live dep = %s", toJSON(liveFB))
	}
}
