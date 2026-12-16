package main

import (
	"bufio"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func indexOfKey(keys []string, target string) int {
	for i, k := range keys {
		if k == target {
			return i
		}
	}
	return -1
}

func TestFlightRecorderIngestAndExtrapolateCoordinates(t *testing.T) {
	w := newWorld("test")
	fr := w.fr
	now := float64(nowMs())

	// Initial ingest with normal coordinates.
	fr.ingestVehicle(O(
		"vehicleId", "2675",
		"lineId", "1",
		"lineCode", "L1",
		"lat", 41.54,
		"lon", 2.44,
		"speedKmh", 36.0,
		"bearing", 45.0,
		"observedAt", now,
		"isRealTime", true,
	))

	// Zero-coordinate vehicle must preserve 0.0 for both lat/lon and latitude/longitude.
	fr.ingestVehicle(O(
		"vehicleId", "zero-bus",
		"lineId", "2",
		"lineCode", "L2",
		"lat", 0.0,
		"lon", 0.0,
		"observedAt", now,
		"isRealTime", true,
	))

	// Non-finite coordinate vehicle must not emit latitude/longitude.
	fr.ingestVehicle(O(
		"vehicleId", "nan-bus",
		"lineId", "3",
		"lineCode", "L3",
		"lat", math.NaN(),
		"lon", math.Inf(1),
		"observedAt", now,
		"isRealTime", true,
	))

	vRaw, ok := fr.vehicles.Get("2675")
	if !ok {
		t.Fatal("expected vehicle 2675 in FlightRecorder")
	}
	v := vRaw.(*Obj)
	if v.Num("lat") != 41.54 || v.Num("latitude") != 41.54 || v.Num("lon") != 2.44 || v.Num("longitude") != 2.44 {
		t.Fatalf("expected matching coordinates on ingest, got lat=%v latitude=%v lon=%v longitude=%v",
			v.Get("lat"), v.Get("latitude"), v.Get("lon"), v.Get("longitude"))
	}

	// Verify jsobj.go insertion order places latitude/longitude right after lat/lon.
	keys := v.Keys()
	latIdx := indexOfKey(keys, "lat")
	lonIdx := indexOfKey(keys, "lon")
	latitudeIdx := indexOfKey(keys, "latitude")
	longitudeIdx := indexOfKey(keys, "longitude")
	if latIdx < 0 || lonIdx != latIdx+1 || latitudeIdx != lonIdx+1 || longitudeIdx != latitudeIdx+1 {
		t.Fatalf("unexpected coordinate key order: lat=%d lon=%d latitude=%d longitude=%d in %v",
			latIdx, lonIdx, latitudeIdx, longitudeIdx, keys)
	}

	// Update existing vehicle and ensure both pairs update together without changing key order.
	fr.ingestVehicle(O(
		"vehicleId", "2675",
		"lineId", "1",
		"lineCode", "L1",
		"lat", 41.55,
		"lon", 2.45,
		"speedKmh", 36.0,
		"bearing", 45.0,
		"observedAt", now-20000, // stale enough for extrapolation
		"isRealTime", true,
	))
	if v.Num("lat") != 41.55 || v.Num("latitude") != 41.55 || v.Num("lon") != 2.45 || v.Num("longitude") != 2.45 {
		t.Fatalf("expected matching coordinates after update, got lat=%v latitude=%v lon=%v longitude=%v",
			v.Get("lat"), v.Get("latitude"), v.Get("lon"), v.Get("longitude"))
	}

	// Extrapolate stale vehicle and verify dead-reckoned latitude/longitude stay equal to lat/lon.
	fr.extrapolateStaleVehicles()
	if v.Num("lat") == 41.55 || v.Num("lon") == 2.45 {
		t.Fatalf("expected extrapolateStaleVehicles to advance position, got lat=%v lon=%v", v.Get("lat"), v.Get("lon"))
	}
	if v.Num("latitude") != v.Num("lat") || v.Num("longitude") != v.Num("lon") {
		t.Fatalf("extrapolated coordinates drifted: lat=%v latitude=%v lon=%v longitude=%v",
			v.Get("lat"), v.Get("latitude"), v.Get("lon"), v.Get("longitude"))
	}

	// Verify zero coordinates serialize cleanly.
	zRaw, ok := fr.vehicles.Get("zero-bus")
	if !ok {
		t.Fatal("expected zero-bus in FlightRecorder")
	}
	zJSON := string(toJSON(zRaw))
	for _, want := range []string{`"lat":0`, `"lon":0`, `"latitude":0`, `"longitude":0`} {
		if !strings.Contains(zJSON, want) {
			t.Fatalf("expected zero-bus JSON to contain %s, got: %s", want, zJSON)
		}
	}

	// Verify non-finite coordinates omit latitude/longitude in JSON.
	nRaw, ok := fr.vehicles.Get("nan-bus")
	if !ok {
		t.Fatal("expected nan-bus in FlightRecorder")
	}
	nJSON := string(toJSON(nRaw))
	if strings.Contains(nJSON, `"latitude"`) || strings.Contains(nJSON, `"longitude"`) {
		t.Fatalf("expected nan-bus JSON to omit latitude/longitude, got: %s", nJSON)
	}
}

func TestFlightRecorderSyncFleetFromWorkerCoordinates(t *testing.T) {
	w := newWorld("test")
	fr := w.fr
	now := float64(nowMs())

	fr.syncFleetFromWorker([]any{
		O("vehicleId", "2680", "lineCode", "L4", "lat", 41.531, "lon", 2.441, "observedAt", now),
		O("vehicleId", "zero-sync", "lineCode", "L4", "lat", 0.0, "lon", 0.0, "observedAt", now),
		O("vehicleId", "nan-sync", "lineCode", "L4", "lat", math.NaN(), "lon", Undefined, "observedAt", now),
	})

	v2680Raw, ok := fr.vehicles.Get("2680")
	if !ok {
		t.Fatal("expected 2680 in FlightRecorder")
	}
	v2680 := v2680Raw.(*Obj)
	if v2680.Num("lat") != 41.531 || v2680.Num("latitude") != 41.531 || v2680.Num("lon") != 2.441 || v2680.Num("longitude") != 2.441 {
		t.Fatalf("unexpected synced coordinates: lat=%v latitude=%v lon=%v longitude=%v",
			v2680.Get("lat"), v2680.Get("latitude"), v2680.Get("lon"), v2680.Get("longitude"))
	}
	keys := v2680.Keys()
	latIdx := indexOfKey(keys, "lat")
	if latIdx < 0 || keys[latIdx+1] != "lon" || keys[latIdx+2] != "latitude" || keys[latIdx+3] != "longitude" {
		t.Fatalf("unexpected key order from syncFleetFromWorker: %v", keys)
	}

	zRaw, ok := fr.vehicles.Get("zero-sync")
	if !ok {
		t.Fatal("expected zero-sync in FlightRecorder")
	}
	zJSON := string(toJSON(zRaw))
	for _, want := range []string{`"lat":0`, `"lon":0`, `"latitude":0`, `"longitude":0`} {
		if !strings.Contains(zJSON, want) {
			t.Fatalf("expected synced zero-coordinate JSON to contain %s, got: %s", want, zJSON)
		}
	}

	nRaw, ok := fr.vehicles.Get("nan-sync")
	if !ok {
		t.Fatal("expected nan-sync in FlightRecorder")
	}
	nJSON := string(toJSON(nRaw))
	if strings.Contains(nJSON, `"latitude"`) || strings.Contains(nJSON, `"longitude"`) {
		t.Fatalf("expected synced NaN JSON to omit latitude/longitude, got: %s", nJSON)
	}
}

func TestStripFleetHistoryPopulatesCoordinatesWithoutMutatingSource(t *testing.T) {
	origNormal := O(
		"vehicleId", "2675",
		"lat", 41.54,
		"lon", 2.44,
		"history", []any{O("lat", 41.53, "lon", 2.43)},
		"status", "active",
	)
	origZero := O(
		"vehicleId", "zero-1",
		"lat", 0.0,
		"lon", 0.0,
		"history", []any{O("lat", 0.0, "lon", 0.0)},
	)
	origNaN := O(
		"vehicleId", "nan-1",
		"lat", math.NaN(),
		"lon", math.Inf(-1),
		"history", []any{},
	)

	snap := O("timestamp", float64(1700000000000), "vehicles", []any{origNormal, origZero, origNaN})
	slim := stripFleetHistory(snap)

	vehicles := slim.Get("vehicles").([]any)
	if len(vehicles) != 3 {
		t.Fatalf("expected 3 vehicles, got %d", len(vehicles))
	}

	// Normal vehicle: history omitted, original key order preserved, latitude/longitude populated.
	v0 := vehicles[0].(*Obj)
	wantKeys := []string{"vehicleId", "lat", "lon", "status", "latitude", "longitude"}
	gotKeys := v0.Keys()
	if len(gotKeys) != len(wantKeys) {
		t.Fatalf("unexpected keys on stripped vehicle: got %v, want %v", gotKeys, wantKeys)
	}
	for i := range wantKeys {
		if gotKeys[i] != wantKeys[i] {
			t.Fatalf("key order mismatch at %d: got %v, want %v", i, gotKeys, wantKeys)
		}
	}
	if v0.Num("latitude") != 41.54 || v0.Num("longitude") != 2.44 {
		t.Fatalf("expected latitude=41.54 longitude=2.44, got %v %v", v0.Get("latitude"), v0.Get("longitude"))
	}

	// Zero-coordinate vehicle: 0.0 preserved.
	v1JSON := string(toJSON(vehicles[1]))
	for _, want := range []string{`"lat":0`, `"lon":0`, `"latitude":0`, `"longitude":0`} {
		if !strings.Contains(v1JSON, want) {
			t.Fatalf("expected zero-coordinate SSE vehicle to contain %s, got: %s", want, v1JSON)
		}
	}
	if strings.Contains(v1JSON, `"history"`) {
		t.Fatalf("expected history omitted, got: %s", v1JSON)
	}

	// Non-finite vehicle: latitude/longitude not written.
	v2JSON := string(toJSON(vehicles[2]))
	if strings.Contains(v2JSON, `"latitude"`) || strings.Contains(v2JSON, `"longitude"`) {
		t.Fatalf("expected NaN/Inf vehicle to omit latitude/longitude, got: %s", v2JSON)
	}

	// Source objects must not be mutated.
	if !origNormal.IsUndef("latitude") || !origNormal.IsUndef("longitude") {
		t.Fatalf("expected origNormal not mutated with latitude/longitude, got keys %v", origNormal.Keys())
	}
	if hist, ok := origNormal.Get("history").([]any); !ok || len(hist) != 1 {
		t.Fatalf("expected origNormal history untouched, got %#v", origNormal.Get("history"))
	}
}

func newFleetCoordsTestServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer(t, nil)
	s.limiter = newAPILimiter()
	s.bridge = newWorkerBridge(s.w, s.reports)
	s.fleet = newFleetBroadcaster(s)
	s.buildRoutes()
	t.Cleanup(func() { s.fleet.shutdown() })
	return s
}

func TestFleetLiveEndpointEmitsLatitudeLongitude(t *testing.T) {
	s := newFleetCoordsTestServer(t)
	now := float64(nowMs())

	// Seed one vehicle via ingestVehicle and one raw vehicle without latitude/longitude
	// to verify both FlightRecorder and mapStandardize paths.
	s.w.fr.ingestVehicle(O(
		"vehicleId", "2675",
		"lineId", "1",
		"lineCode", "L1",
		"lat", 41.5401,
		"lon", 2.4412,
		"observedAt", now,
		"isRealTime", true,
	))
	rawZero := O(
		"vehicleId", "zero-live",
		"lineId", "2",
		"lineCode", "L2",
		"lat", 0.0,
		"lon", 0.0,
		"observedAt", now,
		"isRealTime", true,
	)
	s.w.fr.vehicles.Set("zero-live", rawZero)

	rec := serveReq(s, http.MethodGet, "/api/fleet/live", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fleet/live status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	// Check top-level ordered JSON keys.
	if !strings.HasPrefix(body, `{"success":true,"count":2,"timestamp":`) {
		t.Fatalf("unexpected /api/fleet/live JSON key order: %s", body)
	}

	var parsed struct {
		Success  bool             `json:"success"`
		Count    int              `json:"count"`
		Vehicles []map[string]any `json:"vehicles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal /api/fleet/live: %v", err)
	}
	if !parsed.Success || parsed.Count != 2 || len(parsed.Vehicles) != 2 {
		t.Fatalf("unexpected /api/fleet/live payload: %+v", parsed)
	}

	byID := map[string]map[string]any{}
	for _, v := range parsed.Vehicles {
		byID[v["vehicleId"].(string)] = v
	}

	v2675 := byID["2675"]
	if v2675["lat"] != 41.5401 || v2675["latitude"] != 41.5401 || v2675["lon"] != 2.4412 || v2675["longitude"] != 2.4412 {
		t.Fatalf("unexpected 2675 coords on /api/fleet/live: %+v", v2675)
	}

	vZero := byID["zero-live"]
	if vZero["lat"] != 0.0 || vZero["latitude"] != 0.0 || vZero["lon"] != 0.0 || vZero["longitude"] != 0.0 {
		t.Fatalf("unexpected zero-live coords on /api/fleet/live: %+v", vZero)
	}

	// Stored FlightRecorder object must not have been mutated by mapStandardize.
	if !rawZero.IsUndef("latitude") || !rawZero.IsUndef("longitude") || !rawZero.IsUndef("delayMinutes") {
		t.Fatalf("expected stored FlightRecorder vehicle unmutated, got keys %v", rawZero.Keys())
	}
}

func TestFleetEventsSSEEmitsLatitudeLongitudeWithoutHistory(t *testing.T) {
	s := newFleetCoordsTestServer(t)
	ts := float64(nowMs())

	rawVeh := O(
		"vehicleId", "2678",
		"lineCode", "L1",
		"lat", 41.539,
		"lon", 2.443,
		"history", []any{O("lat", 41.538, "lon", 2.442)},
	)
	zeroVeh := O(
		"vehicleId", "zero-sse",
		"lineCode", "L2",
		"lat", 0.0,
		"lon", 0.0,
		"history", []any{O("lat", 0.0, "lon", 0.0)},
	)
	s.fleet.broadcast(O("timestamp", ts, "vehicles", []any{rawVeh, zeroVeh}))

	srv := httptest.NewServer(s)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/fleet/events", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("GET /api/fleet/events: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/fleet/events status = %d, want 200", resp.StatusCode)
	}

	scanner := bufio.NewScanner(resp.Body)
	var eventName, dataLine string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			eventName = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") {
			dataLine = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	cancel()

	if eventName != "fleet" {
		t.Fatalf("expected SSE event 'fleet', got %q", eventName)
	}
	if dataLine == "" {
		t.Fatal("expected non-empty SSE data line")
	}
	if strings.Contains(dataLine, `"history"`) {
		t.Fatalf("expected SSE frame to omit history, got: %s", dataLine)
	}
	if !strings.HasPrefix(dataLine, `{"timestamp":`) {
		t.Fatalf("unexpected SSE JSON key order: %s", dataLine)
	}

	var frame struct {
		Vehicles []map[string]any `json:"vehicles"`
	}
	if err := json.Unmarshal([]byte(dataLine), &frame); err != nil {
		t.Fatalf("unmarshal SSE data: %v", err)
	}
	if len(frame.Vehicles) != 2 {
		t.Fatalf("expected 2 vehicles in SSE frame, got %d", len(frame.Vehicles))
	}

	v0 := frame.Vehicles[0]
	if v0["lat"] != 41.539 || v0["latitude"] != 41.539 || v0["lon"] != 2.443 || v0["longitude"] != 2.443 {
		t.Fatalf("unexpected SSE vehicle 2678 coords: %+v", v0)
	}
	v1 := frame.Vehicles[1]
	if v1["lat"] != 0.0 || v1["latitude"] != 0.0 || v1["lon"] != 0.0 || v1["longitude"] != 0.0 {
		t.Fatalf("unexpected SSE zero vehicle coords: %+v", v1)
	}

	// Ensure source vehicle objects were not mutated by broadcast/stripFleetHistory.
	if !rawVeh.IsUndef("latitude") || !rawVeh.IsUndef("longitude") {
		t.Fatalf("expected rawVeh not mutated, got keys %v", rawVeh.Keys())
	}
	if hist, ok := rawVeh.Get("history").([]any); !ok || len(hist) != 1 {
		t.Fatalf("expected rawVeh history untouched, got %#v", rawVeh.Get("history"))
	}
}
