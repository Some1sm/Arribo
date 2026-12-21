package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseTmbMetroAndStopCodes(t *testing.T) {
	if got := tmbMetroStationCode("1.111"); got != "111" {
		t.Fatalf("metro code: %q", got)
	}
	if got := tmbMetroStationCode("2.108.680249"); got != "" {
		t.Fatalf("bus id must not match metro: %q", got)
	}
	if got := tmbBusStopCode("2.108.680249"); got != "108" {
		t.Fatalf("bus code: %q", got)
	}

	now := time.UnixMilli(1795554000000)
	body := []byte(`{
		"timestamp": 1795554000000,
		"linies": [{
			"nom_linia": "L1",
			"estacions": [{
				"codi_estacio": 111,
				"codi_via": 1,
				"id_sentit": 1,
				"linies_trajectes": [{
					"nom_linia": "L1",
					"desti_trajecte": "Fondo",
					"propers_trens": [
						{"temps_arribada": 1795554240000, "codi_servei": "104"},
						{"temps_arribada": 1795554120000, "codi_servei": "103"}
					]
				}]
			}]
		}]
	}`)
	snap, err := parseTmbMetro(body, now)
	if err != nil {
		t.Fatal(err)
	}
	arr := snap.ByLineStation["L1\x00111"]
	if len(arr) != 2 || arr[0].VehicleID != "103" || arr[1].VehicleID != "104" {
		t.Fatalf("expected sorted metro arrivals, got: %+v", arr)
	}

	old := tmbMetroLive.Swap(snap)
	t.Cleanup(func() { tmbMetroLive.Store(old) })

	res := tmbLiveDepartures(context.Background(), rtLineStop{ID: "1.111", Name: "Hospital de Bellvitge"}, "L1", "", now)
	if res == nil {
		t.Fatal("expected live metro departures")
	}
	if !strings.Contains(res.Str("attribution"), "Transports Metropolitans de Barcelona") ||
		!strings.Contains(res.Str("attribution"), "Actualitzat ") {
		t.Errorf("attribution must cite TMB and update date: %q", res.Str("attribution"))
	}
	deps := res.Arr("departures")
	if len(deps) != 2 {
		t.Fatalf("expected 2 departures, got %d", len(deps))
	}
	d0 := deps[0].(*Obj)
	if d0.Num("minutesAway") != 2 || d0.Get("isRealTime") != true || d0.Str("platform") != "1" {
		t.Errorf("unexpected first metro departure: %v", d0)
	}
	// L9S has no iTransit data -> nil so caller falls back to GTFS timetable.
	if fallback := tmbLiveDepartures(context.Background(), rtLineStop{ID: "1.901", Name: "Aeroport T1"}, "L9S", "", now); fallback != nil {
		t.Errorf("expected nil fallback for L9S, got: %v", fallback)
	}
}

func TestParseTmbBusStopFiltersAmbAndReadsRamp(t *testing.T) {
	body := []byte(`{
		"timestamp": 1795554000000,
		"parades": [{
			"codi_parada": "108",
			"linies_trajectes": [
				{
					"transit_namespace": "bus",
					"nom_linia": "109",
					"id_sentit": 1,
					"desti_trajecte": "Polígon Zona Franca",
					"propers_busos": [
						{"temps_arribada": 1795554180000, "id_bus": 1825, "info_bus": {"accessibilitat": {"estat_rampa": "SENSE_INCIDENCIA"}}}
					]
				},
				{
					"transit_namespace": "amb",
					"nom_linia": "L95",
					"id_sentit": 1,
					"desti_trajecte": "Castelldefels",
					"propers_busos": [
						{"temps_arribada": 1795554240000, "id_bus": 999}
					]
				}
			]
		}]
	}`)
	arr, _, err := parseTmbBusStop(body, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(arr) != 1 || arr[0].Line != "109" || arr[0].VehicleID != "1825" {
		t.Fatalf("expected AMB dropped and 109 kept, got: %+v", arr)
	}
	if arr[0].Wheelchair == nil || !*arr[0].Wheelchair {
		t.Errorf("expected wheelchair ramp true, got %v", arr[0].Wheelchair)
	}
}

func TestTmbSourceGateAndNoHistory(t *testing.T) {
	t.Setenv("ARRIBO_TMB", "0")
	t.Setenv("TMB_APP_ID", "id")
	t.Setenv("TMB_APP_KEY", "key")
	if _, ok := tmbSource(); ok {
		t.Fatal("expected disabled when ARRIBO_TMB=0")
	}
	t.Setenv("ARRIBO_TMB", "1")
	src, ok := tmbSource()
	if !ok {
		t.Fatal("expected enabled when ARRIBO_TMB=1 and keys set")
	}
	if !src.noHistory || src.tmbMetroURL == "" || src.staticURL == "" {
		t.Errorf("unexpected tmbSource: %+v", src)
	}
}

func TestRouteModeForDistinguishesRailMetroTramBus(t *testing.T) {
	cases := []struct {
		op   operatorInfo
		code string
		want string
	}{
		{reportOperators[0], "R1", "rail"},
		{reportOperators[1], "S2", "rail"},
		{tmbOperator, "L1", "metro"},
		{tmbOperator, "L9S", "metro"},
		{tmbOperator, "FM", "metro"},
		{tmbOperator, "109", "bus"},
		{tmbOperator, "H4", "bus"},
		{tramTbxOperator, "T1", "tram"},
		{movOperator, "C-10", "bus"},
		{ambOperator, "L95", "bus"},
		{sagalesOperator, "550", "bus"},
		{gironaOperator, "L1", "bus"},
	}
	for _, tc := range cases {
		if got := routeModeFor(tc.op, tc.code); got != tc.want {
			t.Errorf("routeModeFor(%s, %s) = %q, want %q", tc.op.ID, tc.code, got, tc.want)
		}
	}
}

func TestTmbMetroTrainFeed(t *testing.T) {
	now := time.UnixMilli(1795554000000)
	snap := &tmbMetroSnapshot{
		At:       now,
		ServerMs: now.UnixMilli(),
		ByLineStation: map[string][]tmbArrival{
			"L1\x00112": {
				{Line: "L1", Direction: "0", Dest: "Fondo", ArriveMs: now.Add(45 * time.Second).UnixMilli(), VehicleID: "103"},
			},
			"L1\x00113": {
				{Line: "L1", Direction: "0", Dest: "Fondo", ArriveMs: now.Add(135 * time.Second).UnixMilli(), VehicleID: "103"},
			},
		},
	}
	oldSnap := tmbMetroLive.Swap(snap)
	t.Cleanup(func() { tmbMetroLive.Store(oldSnap) })

	rtCatalog.Store(tmbAgencyID, &rtCatalogOp{
		AgencyID: tmbAgencyID,
		Mode:     "metro",
		Lines:    []rtRoute{{Code: "L1", Name: "Hospital de Bellvitge - Fondo", Color: "#E2001A"}},
		Profiles: map[string]*rtLineProfile{
			"L1": {
				Code: "L1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "1.111", Name: "Hospital de Bellvitge", Lat: 41.344, Lon: 2.107},
						{ID: "1.112", Name: "Bellvitge", Lat: 41.351, Lon: 2.111},
						{ID: "1.113", Name: "Av. Carrilet", Lat: 41.358, Lon: 2.103},
					},
				}},
			},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(tmbAgencyID) })

	feed, ok := tmbMetroTrainFeed(now)
	if !ok || feed.snap == nil || len(feed.snap.Vehicles) != 1 {
		t.Fatalf("expected 1 live metro train, got ok=%v snap=%+v", ok, feed.snap)
	}
	v := feed.snap.Vehicles[0]
	if v.Mode != "metro" || v.LineCode != "L1" || v.StopName != "Bellvitge" || v.CurrentStatus != "IN_TRANSIT_TO" {
		t.Errorf("unexpected metro vehicle: %+v", v)
	}
	// 45s out of 90s -> halfway between 41.344 and 41.351 (~41.3475).
	if v.Lat < 41.346 || v.Lat > 41.349 {
		t.Errorf("expected interpolated lat near 41.3475, got %v", v.Lat)
	}
}

func TestTmbMetroTrainFeedPlacementBranches(t *testing.T) {
	now := time.UnixMilli(1795554000000)
	snap := &tmbMetroSnapshot{
		At:       now,
		ServerMs: now.UnixMilli(),
		ByLineStation: map[string][]tmbArrival{
			// STOPPED_AT because etaSec (10s) <= 15.
			"L1\x00112": {
				{Line: "L1", Direction: "0", Dest: "Fondo", ArriveMs: now.Add(10 * time.Second).UnixMilli(), VehicleID: "stop_eta"},
				// Lower clamp: etaSec (200s) -> 1 - 200/90 < 0.05 -> clamped to 0.05.
				{Line: "L1", Direction: "0", Dest: "Fondo", ArriveMs: now.Add(200 * time.Second).UnixMilli(), VehicleID: "clamp_low"},
			},
			// STOPPED_AT because stopIdx == 0 even though etaSec (60s) > 15.
			"L1\x00111": {
				{Line: "L1", Direction: "0", Dest: "Fondo", ArriveMs: now.Add(60 * time.Second).UnixMilli(), VehicleID: "stop_first"},
			},
			// Pass 2 fallback: station 202 exists only in direction 1, feed reports direction "0".
			"L1\x00202": {
				{Line: "L1", Direction: "0", Dest: "Bellvitge", ArriveMs: now.Add(45 * time.Second).UnixMilli(), VehicleID: "fallback_dir"},
			},
			// Unmatched station: skipped.
			"L1\x00999": {
				{Line: "L1", Direction: "0", Dest: "Unknown", ArriveMs: now.Add(30 * time.Second).UnixMilli(), VehicleID: "unmatched"},
			},
		},
	}
	oldSnap := tmbMetroLive.Swap(snap)
	t.Cleanup(func() { tmbMetroLive.Store(oldSnap) })

	rtCatalog.Store(tmbAgencyID, &rtCatalogOp{
		AgencyID: tmbAgencyID,
		Mode:     "metro",
		Lines:    []rtRoute{{Code: "L1", Name: "Hospital de Bellvitge - Fondo", Color: "#E2001A"}},
		Profiles: map[string]*rtLineProfile{
			"L1": {
				Code: "L1",
				Directions: []rtLineDirection{
					{
						DirectionID: 0,
						Stops: []rtLineStop{
							{ID: "1.111", Name: "Hospital de Bellvitge", Lat: 41.344, Lon: 2.107},
							{ID: "1.112", Name: "Bellvitge", Lat: 41.351, Lon: 2.111},
						},
					},
					{
						DirectionID: 1,
						Stops: []rtLineStop{
							{ID: "1.201", Name: "Fondo", Lat: 41.450, Lon: 2.220},
							{ID: "1.202", Name: "Santa Coloma", Lat: 41.440, Lon: 2.210},
						},
					},
				},
			},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(tmbAgencyID) })

	feed, ok := tmbMetroTrainFeed(now)
	if !ok || feed.snap == nil {
		t.Fatalf("expected valid metro feed, got ok=%v snap=%+v", ok, feed.snap)
	}
	byID := map[string]rtVehicle{}
	for _, v := range feed.snap.Vehicles {
		byID[v.VehicleID] = v
	}
	if len(byID) != 4 {
		t.Fatalf("expected 4 placed vehicles (unmatched skipped), got %d: %+v", len(byID), byID)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

	if v := byID["TMB_M_L1_stop_eta"]; v.CurrentStatus != "STOPPED_AT" || !near(v.Lat, 41.351) || !near(v.Lon, 2.111) {
		t.Errorf("stop_eta: unexpected %+v", v)
	}
	if v := byID["TMB_M_L1_stop_first"]; v.CurrentStatus != "STOPPED_AT" || !near(v.Lat, 41.344) || !near(v.Lon, 2.107) {
		t.Errorf("stop_first: unexpected %+v", v)
	}
	wantClampLat := 41.344 + (41.351-41.344)*0.05
	wantClampLon := 2.107 + (2.111-2.107)*0.05
	if v := byID["TMB_M_L1_clamp_low"]; v.CurrentStatus != "IN_TRANSIT_TO" || !near(v.Lat, wantClampLat) || !near(v.Lon, wantClampLon) {
		t.Errorf("clamp_low: got (%v,%v) %s, want (%v,%v) IN_TRANSIT_TO", v.Lat, v.Lon, v.CurrentStatus, wantClampLat, wantClampLon)
	}
	if v := byID["TMB_M_L1_fallback_dir"]; v.DirectionID != 1 || v.CurrentStatus != "IN_TRANSIT_TO" || v.StopID != "1.202" || !near(v.Lat, 41.445) || !near(v.Lon, 2.215) {
		t.Errorf("fallback_dir: unexpected %+v", v)
	}
}

func TestTmbBusEstimateLinePositions(t *testing.T) {
	now := time.UnixMilli(1795554000000)
	route := rtRoute{Code: "H10", Name: "Pl. Sants - Olímpic de Badalona", Color: "#0072CE", TextColor: "#FFFFFF"}
	prof := &rtLineProfile{
		Code: "H10",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Olímpic de Badalona",
				Stops: []rtLineStop{
					{ID: "2.100", Name: "Pl. Sants", Lat: 41.375, Lon: 2.135},
					{ID: "2.101", Name: "Mallorca - Viladomat", Lat: 41.385, Lon: 2.150},
					{ID: "2.102", Name: "València - Balmes", Lat: 41.392, Lon: 2.162},
					{ID: "2.103", Name: "Clot", Lat: 41.408, Lon: 2.187},
				},
			},
			{
				DirectionID: 1,
				Headsign:    "Pl. Sants",
				Stops: []rtLineStop{
					{ID: "2.200", Name: "Clot", Lat: 41.408, Lon: 2.187},
					{ID: "2.201", Name: "Pl. Sants", Lat: 41.375, Lon: 2.135},
				},
			},
		},
	}

	rampOK := true
	samples := map[string][]tmbArrival{
		// Bus 1825 is 3 min from stop 2.102 and 12 min from 2.103 -> deduplicated to earliest (2.102).
		"102": {
			{Line: "H10", Direction: "0", Dest: "Olímpic de Badalona", ArriveMs: now.Add(3 * time.Minute).UnixMilli(), VehicleID: "1825", Wheelchair: &rampOK},
			{Line: "V15", Direction: "0", Dest: "Barceloneta", ArriveMs: now.Add(2 * time.Minute).UnixMilli(), VehicleID: "9999"}, // other line ignored
		},
		"103": {
			{Line: "H10", Direction: "0", Dest: "Olímpic de Badalona", ArriveMs: now.Add(12 * time.Minute).UnixMilli(), VehicleID: "1825"},
			{Line: "H10", Direction: "0", Dest: "Olímpic de Badalona", ArriveMs: now.Add(10 * time.Second).UnixMilli(), VehicleID: "1840"},
		},
		"201": {
			{Line: "H10", Direction: "1", Dest: "Pl. Sants", ArriveMs: now.Add(4 * time.Minute).UnixMilli(), VehicleID: "1901"},
		},
	}

	// Direction 0: 2 unique buses (1825 back-projected before 2.102, 1840 STOPPED_AT 2.103).
	dir0 := tmbEstimateLineBusesFromSamples(route, prof, "0", samples, now)
	if len(dir0) != 2 {
		t.Fatalf("expected 2 estimated buses in dir 0, got %d (%s)", len(dir0), toJSON(dir0))
	}
	b1825 := dir0[0].(*Obj)
	b1840 := dir0[1].(*Obj)
	if b1825.Str("vehicleId") != "1825" || b1825.Get("isEstimated") != true || b1825.Get("isRealTime") != false {
		t.Errorf("unexpected 1825: %s", toJSON(b1825))
	}
	if b1825.Str("positionSource") != "tmb_stop_predictions" || b1825.Str("mode") != "bus" || b1825.Get("wheelchairAccessible") != true {
		t.Errorf("unexpected 1825 metadata: %s", toJSON(b1825))
	}
	if !strings.Contains(b1825.Str("attribution"), "Transports Metropolitans de Barcelona") {
		t.Errorf("missing TMB attribution: %q", b1825.Str("attribution"))
	}
	// Back-projected 3 min (~0.65 km) before 2.102 (41.392, 2.162) toward 2.101 (41.385, 2.150).
	if b1825.Num("lat") >= 41.392 || b1825.Num("lat") <= 41.385 {
		t.Errorf("expected 1825 lat between 2.101 and 2.102, got %v", b1825.Num("lat"))
	}
	if b1840.Str("vehicleId") != "1840" || b1840.Str("currentStatus") != "STOPPED_AT" || b1840.Str("stopName") != "Clot" {
		t.Errorf("expected 1840 STOPPED_AT Clot, got %s", toJSON(b1840))
	}

	// Both directions: 3 unique buses total.
	both := tmbEstimateLineBusesFromSamples(route, prof, "both", samples, now)
	if len(both) != 3 {
		t.Fatalf("expected 3 estimated buses in both dirs, got %d", len(both))
	}

	// Sample indices helper: 30 stops -> 6 evenly spaced indices in [1, 29].
	idxs := tmbSampleStopIndices(30, 6)
	if len(idxs) != 6 || idxs[0] < 1 || idxs[len(idxs)-1] != 29 {
		t.Fatalf("unexpected sample indices for 30 stops: %v", idxs)
	}
}

func resetTmbStateForTest(t *testing.T) {
	t.Helper()
	clearCaches := func() {
		tmbBusCache.mu.Lock()
		tmbBusCache.entries = map[string]tmbBusCacheEntry{}
		tmbBusCache.negUntil = map[string]time.Time{}
		tmbBusCache.inflight = map[string]chan struct{}{}
		tmbBusCache.mu.Unlock()
		tmbBusLineCache.mu.Lock()
		tmbBusLineCache.entries = map[string]tmbBusLineCacheEntry{}
		tmbBusLineCache.mu.Unlock()
		upstreamGuard.reset(tmbBusBackoffKey())
		tmbErrLog.Store(0)
	}
	origTransport := rtHTTP.Transport
	origMetro := tmbMetroLive.Swap(nil)
	clearCaches()
	t.Cleanup(func() {
		rtHTTP.Transport = origTransport
		tmbMetroLive.Store(origMetro)
		clearCaches()
	})
}

func TestPollTmbMetroOffline(t *testing.T) {
	resetTmbStateForTest(t)
	ctx := context.Background()

	var calls atomic.Int32
	var handler func(*http.Request) (*http.Response, error)
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return handler(r)
	})

	// 1. Empty tmbMetroURL is a no-op.
	pEmpty := &rtPoller{src: rtSource{AgencyID: tmbAgencyID}}
	if err := pEmpty.pollTmbMetro(ctx); err != nil || calls.Load() != 0 {
		t.Fatalf("empty URL: err=%v calls=%d", err, calls.Load())
	}

	p := &rtPoller{src: rtSource{
		AgencyID:    tmbAgencyID,
		tmbMetroURL: tmbAuthedURL(tmbBaseURL, "/itransit/metro/estacions", "test-id", "test-key"),
	}}

	// 2. HTTP 200 stores fresh snapshot in tmbMetroLive.
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{
				"timestamp": 1795554000000,
				"linies": [{
					"nom_linia": "L1",
					"estacions": [{
						"codi_estacio": 111,
						"codi_via": 1,
						"id_sentit": 1,
						"linies_trajectes": [{
							"nom_linia": "L1",
							"desti_trajecte": "Fondo",
							"propers_trens": [{"temps_arribada": 1795554120000, "codi_servei": "103"}]
						}]
					}]
				}]
			}`)),
		}, nil
	}
	if err := p.pollTmbMetro(ctx); err != nil {
		t.Fatalf("pollTmbMetro HTTP 200 failed: %v", err)
	}
	snap := tmbMetroLive.Load()
	if snap == nil || len(snap.ByLineStation["L1\x00111"]) != 1 {
		t.Fatalf("expected stored metro snapshot, got %+v", snap)
	}

	// 3. HTTP 503 returns *upstreamHTTPError and preserves previous snapshot.
	handler = func(r *http.Request) (*http.Response, error) {
		h := make(http.Header)
		h.Set("Retry-After", "20")
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader("unavailable")),
		}, nil
	}
	err := p.pollTmbMetro(ctx)
	var httpErr *upstreamHTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("HTTP 503 err = %v, want *upstreamHTTPError(503)", err)
	}
	if tmbMetroLive.Load() != snap {
		t.Error("expected previous snapshot preserved on HTTP 503")
	}

	// 4. Transport error returns error.
	handler = func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("synthetic tls timeout")
	}
	if err := p.pollTmbMetro(ctx); err == nil {
		t.Fatal("expected error on transport failure")
	}

	// 5. Malformed JSON returns error.
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{bad-json`)),
		}, nil
	}
	if err := p.pollTmbMetro(ctx); err == nil {
		t.Fatal("expected error on malformed JSON")
	}
}

func TestFetchTmbBusStopFaultsCacheCoalescingAndAmb(t *testing.T) {
	resetTmbStateForTest(t)
	ctx := context.Background()
	now := time.UnixMilli(1795554000000)

	var calls atomic.Int32
	var handler func(*http.Request) (*http.Response, error)
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return handler(r)
	})

	// 1. Missing credentials or empty stopCode makes 0 HTTP calls.
	t.Setenv("ARRIBO_TMB", "0")
	t.Setenv("TMB_APP_ID", "id")
	t.Setenv("TMB_APP_KEY", "key")
	if _, _, ok := fetchTmbBusStop(ctx, "108", now); ok || calls.Load() != 0 {
		t.Fatalf("disabled gate: ok=%v calls=%d", ok, calls.Load())
	}
	t.Setenv("ARRIBO_TMB", "1")
	if _, _, ok := fetchTmbBusStop(ctx, "", now); ok || calls.Load() != 0 {
		t.Fatalf("empty stopCode: ok=%v calls=%d", ok, calls.Load())
	}

	busAndAmbBody := `{
		"timestamp": 1795554000000,
		"parades": [{
			"codi_parada": "108",
			"linies_trajectes": [
				{
					"transit_namespace": "bus",
					"nom_linia": "109",
					"id_sentit": 1,
					"desti_trajecte": "Polígon Zona Franca",
					"propers_busos": [{"temps_arribada": 1795554180000, "id_bus": 1825, "info_bus": {"accessibilitat": {"estat_rampa": "SENSE_INCIDENCIA"}}}]
				},
				{
					"transit_namespace": "amb",
					"nom_linia": "L95",
					"id_sentit": 1,
					"desti_trajecte": "Castelldefels",
					"propers_busos": [{"temps_arribada": 1795554240000, "id_bus": 999}]
				}
			]
		}]
	}`

	// 2. ARRIBO_AMB=1 drops transit_namespace="amb", caches result, and re-fetches after TTL.
	t.Setenv("ARRIBO_AMB", "1")
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(busAndAmbBody)),
		}, nil
	}
	arr, _, ok := fetchTmbBusStop(ctx, "108", now)
	if !ok || len(arr) != 1 || arr[0].Line != "109" {
		t.Fatalf("ARRIBO_AMB=1: ok=%v arr=%+v", ok, arr)
	}
	// Cache hit within tmbBusCacheTTL.
	if arr2, _, ok2 := fetchTmbBusStop(ctx, "108", now.Add(5*time.Second)); !ok2 || len(arr2) != 1 || calls.Load() != 1 {
		t.Fatalf("expected cache hit (ok=%v len=%d calls=%d)", ok2, len(arr2), calls.Load())
	}
	// ARRIBO_AMB=0 after TTL expiry keeps both bus and amb arrivals.
	t.Setenv("ARRIBO_AMB", "0")
	arrBoth, _, okBoth := fetchTmbBusStop(ctx, "108", now.Add(tmbBusCacheTTL+time.Second))
	if !okBoth || len(arrBoth) != 2 || calls.Load() != 2 {
		t.Fatalf("ARRIBO_AMB=0 post-TTL: ok=%v len=%d calls=%d", okBoth, len(arrBoth), calls.Load())
	}

	// 3. HTTP 500 sets negUntil negative cache for tmbBusNegTTL.
	calls.Store(0)
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("server error")),
		}, nil
	}
	if _, _, ok := fetchTmbBusStop(ctx, "201", now); ok {
		t.Fatal("expected false on HTTP 500")
	}
	if _, _, ok := fetchTmbBusStop(ctx, "201", now.Add(5*time.Second)); ok || calls.Load() != 1 {
		t.Fatalf("expected negUntil cache to suppress retry (ok=%v calls=%d)", ok, calls.Load())
	}
	// After tmbBusNegTTL and host cooldown expire, retry hits server again and succeeds.
	upstreamGuard.reset(tmbBusBackoffKey())
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(busAndAmbBody)),
		}, nil
	}
	if _, _, ok := fetchTmbBusStop(ctx, "201", now.Add(tmbBusNegTTL+time.Second)); !ok || calls.Load() != 2 {
		t.Fatalf("expected retry after negUntil expiry to succeed (ok=%v calls=%d)", ok, calls.Load())
	}

	// 4. Malformed JSON sets negUntil.
	calls.Store(0)
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{not-json`)),
		}, nil
	}
	if _, _, ok := fetchTmbBusStop(ctx, "202", now); ok {
		t.Fatal("expected false on malformed JSON")
	}
	if _, _, ok := fetchTmbBusStop(ctx, "202", now.Add(5*time.Second)); ok || calls.Load() != 1 {
		t.Fatalf("expected malformed JSON negUntil suppression (ok=%v calls=%d)", ok, calls.Load())
	}

	// 5. Transport error sets negUntil.
	calls.Store(0)
	handler = func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("synthetic dial error")
	}
	if _, _, ok := fetchTmbBusStop(ctx, "203", now); ok {
		t.Fatal("expected false on transport error")
	}
	if _, _, ok := fetchTmbBusStop(ctx, "203", now.Add(5*time.Second)); ok || calls.Load() != 1 {
		t.Fatalf("expected transport error negUntil suppression (ok=%v calls=%d)", ok, calls.Load())
	}

	// 6. Concurrent inflight coalescing: 8 goroutines -> 1 upstream HTTP request.
	upstreamGuard.reset(tmbBusBackoffKey())
	calls.Store(0)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	t.Setenv("ARRIBO_AMB", "1")
	handler = func(r *http.Request) (*http.Response, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(busAndAmbBody)),
		}, nil
	}
	const callers = 8
	var wg sync.WaitGroup
	var okCount atomic.Int32
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, _, ok := fetchTmbBusStop(ctx, "300", now)
			if ok && len(got) == 1 && got[0].Line == "109" {
				okCount.Add(1)
			}
		}()
	}
	<-started
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("expected inflight coalescing to issue 1 HTTP request, got %d", calls.Load())
	}
	if okCount.Load() != callers {
		t.Fatalf("expected all %d callers to receive shared result, got %d", callers, okCount.Load())
	}

	// 7. Cache eviction at tmbBusCacheMaxSize (expired first, then oldest fresh).
	tmbBusCache.mu.Lock()
	tmbBusCache.entries = make(map[string]tmbBusCacheEntry, tmbBusCacheMaxSize)
	for i := 0; i < tmbBusCacheMaxSize; i++ {
		ts := now.Add(-time.Duration(tmbBusCacheMaxSize-i) * time.Millisecond)
		if i == 0 {
			ts = now.Add(-tmbBusCacheTTL - time.Minute)
		}
		tmbBusCache.entries[fmt.Sprintf("ST%d", i)] = tmbBusCacheEntry{at: ts}
	}
	tmbBusCache.mu.Unlock()
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(busAndAmbBody)),
		}, nil
	}
	if _, _, ok := fetchTmbBusStop(ctx, "NEW1", now); !ok {
		t.Fatal("expected eviction insert 1 to succeed")
	}
	tmbBusCache.mu.Lock()
	_, expiredStillThere := tmbBusCache.entries["ST0"]
	tmbBusCache.mu.Unlock()
	if expiredStillThere {
		t.Error("expected expired entry ST0 evicted")
	}
	if _, _, ok := fetchTmbBusStop(ctx, "NEW2", now); !ok {
		t.Fatal("expected eviction insert 2 to succeed")
	}
	tmbBusCache.mu.Lock()
	_, oldestStillThere := tmbBusCache.entries["ST1"]
	cacheLen := len(tmbBusCache.entries)
	tmbBusCache.mu.Unlock()
	if oldestStillThere {
		t.Error("expected oldest fresh entry ST1 evicted")
	}
	if cacheLen > tmbBusCacheMaxSize {
		t.Errorf("tmbBusCache len %d > %d", cacheLen, tmbBusCacheMaxSize)
	}
}

func TestTmbLiveDeparturesBusBranchAndLineBuses(t *testing.T) {
	resetTmbStateForTest(t)
	t.Setenv("ARRIBO_TMB", "1")
	t.Setenv("TMB_APP_ID", "id")
	t.Setenv("TMB_APP_KEY", "key")
	t.Setenv("ARRIBO_AMB", "1")

	ctx := context.Background()
	now := time.UnixMilli(1795554000000)

	var calls atomic.Int32
	status := http.StatusOK
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if status != http.StatusOK {
			return &http.Response{
				StatusCode: status,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("error")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{
				"timestamp": 1795554000000,
				"parades": [{
					"codi_parada": "108",
					"linies_trajectes": [{
						"transit_namespace": "bus",
						"nom_linia": "H10",
						"id_sentit": 1,
						"desti_trajecte": "Olímpic de Badalona",
						"propers_busos": [{"temps_arribada": 1795554180000, "id_bus": 1825, "info_bus": {"accessibilitat": {"estat_rampa": "SENSE_INCIDENCIA"}}}]
					}]
				}]
			}`)),
		}, nil
	})

	// 1. tmbLiveDepartures bus branch returns filtered live departures.
	busStop := rtLineStop{ID: "2.108.680249", Name: "Mallorca - Viladomat", Lat: 41.385, Lon: 2.150}
	res := tmbLiveDepartures(ctx, busStop, "H10", "0", now)
	if res == nil {
		t.Fatal("expected live TMB bus departures, got nil")
	}
	deps := res.Arr("departures")
	if len(deps) != 1 || deps[0].(*Obj).Str("vehicleId") != "1825" || deps[0].(*Obj).Get("wheelchairAccessible") != true {
		t.Errorf("unexpected TMB bus departures: %s", toJSON(deps))
	}
	// Unmatched line returns nil (GTFS fallback).
	if fallback := tmbLiveDepartures(ctx, busStop, "V15", "0", now); fallback != nil {
		t.Fatalf("expected nil fallback for unmatched line, got %s", toJSON(fallback))
	}
	// Unknown stop format returns nil.
	if fallback := tmbLiveDepartures(ctx, rtLineStop{ID: "invalid"}, "H10", "0", now); fallback != nil {
		t.Fatalf("expected nil for invalid stop ID, got %s", toJSON(fallback))
	}

	// 2. tmbBusLineBuses samples stops, returns estimated buses, and caches per line.
	op := &rtCatalogOp{
		AgencyID: tmbAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "H10", Name: "Pl. Sants - Olímpic", Color: "#0072CE"}},
		Profiles: map[string]*rtLineProfile{
			"H10": {
				Code: "H10",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Olímpic de Badalona",
					Stops: []rtLineStop{
						{ID: "2.100", Name: "Pl. Sants", Lat: 41.375, Lon: 2.135},
						{ID: "2.108", Name: "Mallorca - Viladomat", Lat: 41.385, Lon: 2.150},
						{ID: "2.109", Name: "València - Balmes", Lat: 41.392, Lon: 2.162},
					},
				}},
			},
		},
	}
	if got := tmbBusLineBuses(ctx, nil, "H10", "0", now); len(got) != 0 {
		t.Fatalf("expected empty for nil op, got %d", len(got))
	}
	buses := tmbBusLineBuses(ctx, op, "H10", "0", now)
	if len(buses) != 1 || buses[0].(*Obj).Str("vehicleId") != "1825" {
		t.Fatalf("expected 1 estimated H10 bus, got %s", toJSON(buses))
	}
	callsAfterFirst := calls.Load()
	cached := tmbBusLineBuses(ctx, op, "H10", "0", now.Add(5*time.Second))
	if len(cached) != 1 || calls.Load() != callsAfterFirst {
		t.Fatalf("expected cached line buses with no new HTTP calls (%d == %d)", calls.Load(), callsAfterFirst)
	}

	// 3. Eviction at tmbBusLineCacheMax + upstream HTTP 503 fallback.
	tmbBusCache.mu.Lock()
	tmbBusCache.entries = map[string]tmbBusCacheEntry{}
	tmbBusCache.negUntil = map[string]time.Time{}
	tmbBusCache.mu.Unlock()
	tmbBusLineCache.mu.Lock()
	tmbBusLineCache.entries = make(map[string]tmbBusLineCacheEntry, tmbBusLineCacheMax)
	for i := 0; i < tmbBusLineCacheMax; i++ {
		tmbBusLineCache.entries[fmt.Sprintf("L%d\x00both", i)] = tmbBusLineCacheEntry{at: now}
	}
	tmbBusLineCache.mu.Unlock()
	status = http.StatusServiceUnavailable
	empty := tmbBusLineBuses(ctx, op, "H10", "both", now)
	if len(empty) != 0 {
		t.Fatalf("expected empty fallback on HTTP 503, got %d", len(empty))
	}
	tmbBusLineCache.mu.Lock()
	lineCacheLen := len(tmbBusLineCache.entries)
	tmbBusLineCache.mu.Unlock()
	if lineCacheLen != 1 {
		t.Errorf("expected full tmbBusLineCache to reset to 1 entry, got %d", lineCacheLen)
	}
}

func withFakeUpstreamGuardClock(t *testing.T, initial time.Time) func(time.Duration) {
	t.Helper()
	var mu sync.Mutex
	cur := initial
	upstreamGuard.mu.Lock()
	origNow := upstreamGuard.nowFn
	upstreamGuard.nowFn = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return cur
	}
	upstreamGuard.mu.Unlock()
	t.Cleanup(func() {
		upstreamGuard.mu.Lock()
		upstreamGuard.nowFn = origNow
		upstreamGuard.mu.Unlock()
	})
	return func(d time.Duration) {
		mu.Lock()
		cur = cur.Add(d)
		mu.Unlock()
	}
}

func TestFetchTmbBusStopUpstreamGuard(t *testing.T) {
	resetTmbStateForTest(t)
	t.Setenv("ARRIBO_TMB", "1")
	t.Setenv("TMB_APP_ID", "id")
	t.Setenv("TMB_APP_KEY", "key")
	t.Setenv("ARRIBO_AMB", "1")

	ctx := context.Background()
	now := time.UnixMilli(1795554000000)
	advanceClock := withFakeUpstreamGuardClock(t, now)
	backoffKey := tmbBusBackoffKey()

	okBody := `{
		"timestamp": 1795554000000,
		"parades": [{
			"codi_parada": "108",
			"linies_trajectes": [{
				"transit_namespace": "bus",
				"nom_linia": "H10",
				"id_sentit": 1,
				"desti_trajecte": "Olímpic de Badalona",
				"propers_busos": [{"temps_arribada": 1795554180000, "id_bus": 1825}]
			}]
		}]
	}`

	var calls atomic.Int32
	var handler func(*http.Request) (*http.Response, error)
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return handler(r)
	})

	// 1. HTTP 429 with Retry-After activates host cooldown, blocks other stops,
	// extends negUntil to at least Retry-After, and clears state on recovery.
	handler = func(r *http.Request) (*http.Response, error) {
		h := make(http.Header)
		h.Set("Retry-After", "45")
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader("rate limited")),
		}, nil
	}
	if _, _, ok := fetchTmbBusStop(ctx, "401", now); ok {
		t.Fatal("expected false on HTTP 429")
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 429")
	}
	if rem := upstreamGuard.cooldownRemaining(backoffKey); rem < 45*time.Second {
		t.Fatalf("expected Retry-After cooldown >= 45s, got %v", rem)
	}
	tmbBusCache.mu.Lock()
	negUntil401 := tmbBusCache.negUntil["401"]
	tmbBusCache.mu.Unlock()
	if negUntil401.Sub(now) < 45*time.Second {
		t.Fatalf("expected negUntil >= 45s from Retry-After, got %v", negUntil401.Sub(now))
	}
	// Different stop is suppressed while host is in cooldown.
	if _, _, ok := fetchTmbBusStop(ctx, "402", now); ok || calls.Load() != 1 {
		t.Fatalf("expected host cooldown to suppress other stop (ok=%v calls=%d)", ok, calls.Load())
	}
	// After cooldown expires, HTTP 200 succeeds and recordSuccess clears failure state.
	advanceClock(46 * time.Second)
	now = now.Add(46 * time.Second)
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(okBody)),
		}, nil
	}
	if arr, _, ok := fetchTmbBusStop(ctx, "401", now); !ok || len(arr) != 1 || calls.Load() != 2 {
		t.Fatalf("expected clean recovery after cooldown (ok=%v len=%d calls=%d)", ok, len(arr), calls.Load())
	}
	if upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected recordSuccess to clear upstreamGuard state")
	}

	// 2. HTTP 503 activates host cooldown and suppresses other stops.
	calls.Store(0)
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("unavailable")),
		}, nil
	}
	if _, _, ok := fetchTmbBusStop(ctx, "403", now); ok {
		t.Fatal("expected false on HTTP 503")
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 503")
	}
	if _, _, ok := fetchTmbBusStop(ctx, "404", now); ok || calls.Load() != 1 {
		t.Fatalf("expected HTTP 503 cooldown to suppress other stop (ok=%v calls=%d)", ok, calls.Load())
	}
	upstreamGuard.reset(backoffKey)

	// 3. Transport error (status 0) activates host cooldown and suppresses other stops.
	calls.Store(0)
	handler = func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("synthetic connection reset")
	}
	if _, _, ok := fetchTmbBusStop(ctx, "405", now); ok {
		t.Fatal("expected false on transport error")
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after transport error")
	}
	if _, _, ok := fetchTmbBusStop(ctx, "406", now); ok || calls.Load() != 1 {
		t.Fatalf("expected transport error cooldown to suppress other stop (ok=%v calls=%d)", ok, calls.Load())
	}
	upstreamGuard.reset(backoffKey)

	// 4. Non-retryable HTTP 404 sets per-stop negUntil without host cooldown.
	calls.Store(0)
	handler = func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/407") {
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("not found")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(okBody)),
		}, nil
	}
	if _, _, ok := fetchTmbBusStop(ctx, "407", now); ok {
		t.Fatal("expected false on HTTP 404")
	}
	if upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("did not expect host cooldown on non-retryable HTTP 404")
	}
	// Another stop still succeeds immediately.
	if arr, _, ok := fetchTmbBusStop(ctx, "408", now); !ok || len(arr) != 1 || calls.Load() != 2 {
		t.Fatalf("expected other stop to succeed after HTTP 404 (ok=%v len=%d calls=%d)", ok, len(arr), calls.Load())
	}

	// 5. Caller context.Canceled does not activate host cooldown or poison negUntil.
	calls.Store(0)
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	handler = func(r *http.Request) (*http.Response, error) {
		return nil, r.Context().Err()
	}
	if _, _, ok := fetchTmbBusStop(cctx, "409", now); ok {
		t.Fatal("expected false on cancelled context")
	}
	if upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("context.Canceled must not activate upstreamGuard cooldown")
	}
	tmbBusCache.mu.Lock()
	_, poisoned := tmbBusCache.negUntil["409"]
	tmbBusCache.mu.Unlock()
	if poisoned {
		t.Fatal("context.Canceled must not record negUntil for stop")
	}
}

func TestTmbBusLineBusesUpstreamGuardFanOut(t *testing.T) {
	resetTmbStateForTest(t)
	t.Setenv("ARRIBO_TMB", "1")
	t.Setenv("TMB_APP_ID", "id")
	t.Setenv("TMB_APP_KEY", "key")
	t.Setenv("ARRIBO_AMB", "1")

	ctx := context.Background()
	now := time.UnixMilli(1795554000000)
	backoffKey := tmbBusBackoffKey()

	var calls atomic.Int32
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		h := make(http.Header)
		h.Set("Retry-After", "30")
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader("rate limited")),
		}, nil
	})

	makeStops := func(prefix int) []rtLineStop {
		stops := make([]rtLineStop, 12)
		for i := range stops {
			stops[i] = rtLineStop{
				ID:   fmt.Sprintf("2.%d", prefix+i),
				Name: fmt.Sprintf("Stop %d", prefix+i),
				Lat:  41.38 + float64(i)*0.002,
				Lon:  2.15 + float64(i)*0.002,
			}
		}
		return stops
	}
	op := &rtCatalogOp{
		AgencyID: tmbAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "H10", Name: "Line H10", Color: "#0072CE"},
			{Code: "V15", Name: "Line V15", Color: "#0072CE"},
		},
		Profiles: map[string]*rtLineProfile{
			"H10": {
				Code: "H10",
				Directions: []rtLineDirection{
					{DirectionID: 0, Stops: makeStops(1000)},
					{DirectionID: 1, Stops: makeStops(2000)},
				},
			},
			"V15": {
				Code: "V15",
				Directions: []rtLineDirection{
					{DirectionID: 0, Stops: makeStops(3000)},
					{DirectionID: 1, Stops: makeStops(4000)},
				},
			},
		},
	}

	if got := tmbBusLineBuses(ctx, op, "H10", "both", now); len(got) != 0 {
		t.Fatalf("expected 0 buses on HTTP 429, got %d", len(got))
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 429 during fan-out")
	}
	firstWaveCalls := calls.Load()
	if firstWaveCalls < 1 || firstWaveCalls > 4 {
		t.Fatalf("expected fan-out to stop after initial concurrent wave (1..4 calls), got %d", firstWaveCalls)
	}

	// Second line fan-out during cooldown must make 0 HTTP calls.
	if got := tmbBusLineBuses(ctx, op, "V15", "both", now); len(got) != 0 {
		t.Fatalf("expected 0 buses during cooldown, got %d", len(got))
	}
	if calls.Load() != firstWaveCalls {
		t.Fatalf("expected 0 additional HTTP calls during cooldown, got %d -> %d", firstWaveCalls, calls.Load())
	}
}

func TestTmbBusNegCacheBoundedAndPruned(t *testing.T) {
	resetTmbStateForTest(t)
	t.Setenv("ARRIBO_TMB", "1")
	t.Setenv("TMB_APP_ID", "id")
	t.Setenv("TMB_APP_KEY", "key")

	ctx := context.Background()
	now := time.UnixMilli(1795554000000)

	// Return HTTP 404 (non-retryable) so each stop records negUntil without tripping host cooldown.
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("not found")),
		}, nil
	})

	// 1. Expired negUntil entry is deleted on read when !now.Before(until).
	tmbBusCache.mu.Lock()
	tmbBusCache.negUntil["EXPIRED_READ"] = now.Add(-time.Second)
	tmbBusCache.mu.Unlock()
	// Make the subsequent fetch cancel so no new negUntil entry is written,
	// letting us verify the read path deleted the expired key.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	fetchTmbBusStop(cctx, "EXPIRED_READ", now)
	tmbBusCache.mu.Lock()
	_, expiredStillPresent := tmbBusCache.negUntil["EXPIRED_READ"]
	tmbBusCache.mu.Unlock()
	if expiredStillPresent {
		t.Fatal("expected expired negUntil entry to be deleted on read")
	}

	// 2. Full map sweeps expired entries first, then evicts earliest-expiring entry.
	tmbBusCache.mu.Lock()
	tmbBusCache.negUntil = make(map[string]time.Time, tmbBusCacheMaxSize)
	for i := 0; i < tmbBusCacheMaxSize; i++ {
		exp := now.Add(time.Duration(i+1) * time.Second)
		if i == 0 {
			exp = now.Add(-time.Second) // expired
		}
		tmbBusCache.negUntil[fmt.Sprintf("NEG%d", i)] = exp
	}
	tmbBusCache.mu.Unlock()

	fetchTmbBusStop(ctx, "NEW_NEG_1", now)
	tmbBusCache.mu.Lock()
	_, neg0Present := tmbBusCache.negUntil["NEG0"]
	_, newNeg1Present := tmbBusCache.negUntil["NEW_NEG_1"]
	lenAfterSweep := len(tmbBusCache.negUntil)
	tmbBusCache.mu.Unlock()
	if neg0Present {
		t.Error("expected expired NEG0 to be swept")
	}
	if !newNeg1Present || lenAfterSweep != tmbBusCacheMaxSize {
		t.Fatalf("expected NEW_NEG_1 present and len=%d, got present=%v len=%d", tmbBusCacheMaxSize, newNeg1Present, lenAfterSweep)
	}

	// Map is now full of fresh entries; NEG1 has the earliest expiry (now+2s).
	fetchTmbBusStop(ctx, "NEW_NEG_2", now)
	tmbBusCache.mu.Lock()
	_, neg1Present := tmbBusCache.negUntil["NEG1"]
	lenAfterEvict := len(tmbBusCache.negUntil)
	tmbBusCache.mu.Unlock()
	if neg1Present {
		t.Error("expected earliest-expiring NEG1 to be evicted")
	}
	if lenAfterEvict > tmbBusCacheMaxSize {
		t.Fatalf("tmbBusCache.negUntil len %d > %d", lenAfterEvict, tmbBusCacheMaxSize)
	}

	// 3. Burst of > tmbBusCacheMaxSize distinct failing stops never exceeds 512 keys.
	for i := 0; i < tmbBusCacheMaxSize+40; i++ {
		fetchTmbBusStop(ctx, fmt.Sprintf("BURST_%d", i), now)
	}
	tmbBusCache.mu.Lock()
	finalLen := len(tmbBusCache.negUntil)
	tmbBusCache.mu.Unlock()
	if finalLen > tmbBusCacheMaxSize {
		t.Fatalf("tmbBusCache.negUntil grew to %d, want <= %d", finalLen, tmbBusCacheMaxSize)
	}
}

func TestTmbEstimateApproachFilterAlignmentAndCacheAging(t *testing.T) {
	resetTmbStateForTest(t)
	t.Setenv("ARRIBO_TMB", "1")
	t.Setenv("TMB_APP_ID", "test-id")
	t.Setenv("TMB_APP_KEY", "test-key")

	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, madrid)
	route := rtRoute{Code: "H10", Name: "Pl. Sants - Olímpic", Color: "#0072CE"}
	prof := &rtLineProfile{
		Code: "H10",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    "Olímpic de Badalona",
			Stops: []rtLineStop{
				{ID: "2.100", Name: "Origin", Lat: 41.380, Lon: 2.100},
				{ID: "2.101", Name: "Stop 1", Lat: 41.380, Lon: 2.112},
				{ID: "2.102", Name: "Stop 2", Lat: 41.380, Lon: 2.124},
				{ID: "2.103", Name: "End", Lat: 41.380, Lon: 2.136},
			},
		}},
	}
	cum := tmbCumKm(prof.Directions[0].Stops)

	// 1. Undeparted (busKm < -0.3 km) is dropped; within 0.3 km of stops[0] renders at stops[0].
	approachBuses := tmbEstimateLineBusesFromSamples(route, prof, "0", map[string][]tmbArrival{
		"100": {
			{Line: "H10", Direction: "0", ArriveMs: t0.Add(5 * time.Minute).UnixMilli(), VehicleID: "undeparted"},   // -1.08 km -> dropped
			{Line: "H10", Direction: "0", ArriveMs: t0.Add(60 * time.Second).UnixMilli(), VehicleID: "approaching"}, // -0.217 km -> kept at Origin
		},
	}, t0)
	if len(approachBuses) != 1 || approachBuses[0].(*Obj).Str("vehicleId") != "approaching" || approachBuses[0].(*Obj).Str("stopId") != "2.100" {
		t.Fatalf("expected only approaching bus at 2.100, got %s", toJSON(approachBuses))
	}

	// 2. Multi-stop back-projection aligns stopId/stopName/toStop with proportional nextStopEtaSec.
	multiBuses := tmbEstimateLineBusesFromSamples(route, prof, "0", map[string][]tmbArrival{
		"103": {
			{Line: "H10", Direction: "0", ArriveMs: t0.Add(600 * time.Second).UnixMilli(), VehicleID: "mid"}, // 2.17 km back -> between Stop 0 and Stop 1
		},
	}, t0)
	if len(multiBuses) != 1 {
		t.Fatalf("expected 1 bus, got %d", len(multiBuses))
	}
	mo := multiBuses[0].(*Obj)
	wantEta := jsRound(((cum[1] - (cum[3] - (600.0/3600.0)*tmbBusCommercialKmh)) / tmbBusCommercialKmh) * 3600.0)
	if mo.Str("stopId") != "2.101" || mo.Str("stopName") != "Stop 1" || mo.Str("toStop") != "Stop 1" || mo.Num("nextStopEtaSec") != wantEta {
		t.Fatalf("expected Stop 1 with eta=%v, got %s", wantEta, toJSON(mo))
	}

	// 3. Cached tmbBusLineBuses ages predictionAgeSec and decrements nextStopEtaSec on read,
	// preserves base *Obj immutability, and drops vehicles past estimatedBusElapsedGraceSec.
	var calls atomic.Int32
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if strings.HasSuffix(r.URL.Path, "/parades/101") {
			body := fmt.Sprintf(`{
				"timestamp": %d,
				"parades": [{
					"codi_parada": "101",
					"linies_trajectes": [{
						"transit_namespace": "bus",
						"nom_linia": "H10",
						"id_sentit": 1,
						"desti_trajecte": "Olímpic de Badalona",
						"propers_busos": [
							{"temps_arribada": %d, "id_bus": 2001},
							{"temps_arribada": %d, "id_bus": 2002}
						]
					}]
				}]
			}`, t0.UnixMilli(), t0.Add(180*time.Second).UnixMilli(), t0.Add(10*time.Second).UnixMilli())
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"timestamp":0,"parades":[]}`)),
		}, nil
	})

	op := &rtCatalogOp{
		AgencyID: tmbAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{route},
		Profiles: map[string]*rtLineProfile{"H10": prof},
	}
	ctx := context.Background()

	got0 := tmbBusLineBuses(ctx, op, "H10", "0", t0)
	if len(got0) != 2 {
		t.Fatalf("at t0: expected 2 buses, got %d (%s)", len(got0), toJSON(got0))
	}
	if got0[0].(*Obj).Str("vehicleId") != "2001" || got0[0].(*Obj).Num("predictionAgeSec") != 0 || got0[0].(*Obj).Num("nextStopEtaSec") != 180 {
		t.Fatalf("at t0 bus 2001: got %s", toJSON(got0[0]))
	}
	if got0[1].(*Obj).Str("vehicleId") != "2002" || got0[1].(*Obj).Str("currentStatus") != "STOPPED_AT" || got0[1].(*Obj).Num("nextStopEtaSec") != 0 {
		t.Fatalf("at t0 bus 2002: got %s", toJSON(got0[1]))
	}
	callsAfterFetch := calls.Load()

	// Read 5 seconds later from line cache: zero new HTTP calls, age=+5s, eta=-5s.
	got5 := tmbBusLineBuses(ctx, op, "H10", "0", t0.Add(5*time.Second))
	if calls.Load() != callsAfterFetch {
		t.Fatalf("expected cache hit with no new HTTP calls: got %d vs %d", calls.Load(), callsAfterFetch)
	}
	if len(got5) != 2 {
		t.Fatalf("at +5s: expected 2 buses, got %d", len(got5))
	}
	if got5[0].(*Obj).Num("predictionAgeSec") != 5 || got5[0].(*Obj).Num("nextStopEtaSec") != 175 {
		t.Errorf("at +5s bus 2001: age=%v eta=%v, want 5/175", got5[0].(*Obj).Num("predictionAgeSec"), got5[0].(*Obj).Num("nextStopEtaSec"))
	}
	if got5[1].(*Obj).Num("predictionAgeSec") != 5 || got5[1].(*Obj).Num("nextStopEtaSec") != 0 {
		t.Errorf("at +5s bus 2002: age=%v eta=%v, want 5/0", got5[1].(*Obj).Num("predictionAgeSec"), got5[1].(*Obj).Num("nextStopEtaSec"))
	}

	// Cached base *Obj must never be mutated by read-time aging.
	tmbBusLineCache.mu.Lock()
	entry := tmbBusLineCache.entries["H10\x000"]
	baseAge := entry.buses[0].base.Num("predictionAgeSec")
	baseEta := entry.buses[0].base.Num("nextStopEtaSec")
	tmbBusLineCache.mu.Unlock()
	if baseAge != 0 || baseEta != 180 {
		t.Errorf("cached base *Obj mutated: age=%v eta=%v, want 0/180", baseAge, baseEta)
	}

	// Vehicle past estimatedBusElapsedGraceSec (-30s) is dropped on read even if line cache entry is still present.
	tmbBusLineCache.mu.Lock()
	// Simulate a stop observation fetched 35s earlier while the line cache entry is fresh:
	// bus 2002 (baseEta=0 at obsAt) has remSec=-35 < -30 -> dropped, while bus 2001 (maxAge extended for grace test) stays.
	graceRecs := []estimatedBusRecord{
		newEstimatedBusRecord(entry.buses[0].base, t0, 180, true, time.Minute),
		newEstimatedBusRecord(entry.buses[1].base, t0, 0, true, time.Minute),
	}
	tmbBusLineCache.entries["H10\x000"] = tmbBusLineCacheEntry{at: t0.Add(30 * time.Second), buses: graceRecs}
	tmbBusLineCache.mu.Unlock()

	got35 := tmbBusLineBuses(ctx, op, "H10", "0", t0.Add(35*time.Second))
	if len(got35) != 1 || got35[0].(*Obj).Str("vehicleId") != "2001" || got35[0].(*Obj).Num("predictionAgeSec") != 35 || got35[0].(*Obj).Num("nextStopEtaSec") != 145 {
		t.Fatalf("at +35s: expected only bus 2001 (age=35, eta=145) with bus 2002 dropped past grace, got %s", toJSON(got35))
	}
}
