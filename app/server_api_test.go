package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newOfflineAPITestServer(t *testing.T, queryFn func(op string, args any, timeoutMs float64) (any, error)) *Server {
	t.Helper()
	s := newNetworkVehiclesTestServer(t, func(op string, args *Obj) (any, error) {
		lineRef := jsString(args.Get("lineRef"))
		if lineRef == "" {
			lineRef = "1"
		}
		return []any{mockLiveVehicleForLine(lineRef, 1)}, nil
	})
	if queryFn != nil {
		s.historyQueryFn = func(_ context.Context, op string, args any, timeoutMs float64) (any, error) {
			return queryFn(op, args, timeoutMs)
		}
	}
	return s
}

func firstMataroStopID(t *testing.T, s *Server, lineID string) string {
	t.Helper()
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	st := s.w.tracker.staticTemplate(lineID + "_0")
	if st == nil {
		t.Fatalf("staticTemplate(%q) returned nil", lineID+"_0")
	}
	stops, _ := st.Get("stops").([]any)
	if len(stops) == 0 {
		t.Fatalf("no static stops for line %q", lineID)
	}
	return jsString(stops[0].(*Obj).Get("id"))
}

func decodeObj(t *testing.T, body []byte) *Obj {
	t.Helper()
	v, err := parseJSON(body)
	if err != nil {
		t.Fatalf("parseJSON(%q): %v", string(body), err)
	}
	o, ok := v.(*Obj)
	if !ok || o == nil {
		t.Fatalf("expected JSON object, got %T (%s)", v, string(body))
	}
	return o
}

// ---------------------------------------------------------------- Requirement 1: Harmonization helpers

func TestHarmonizeDepartureAndMapHarmonize(t *testing.T) {
	// Legacy delayMins & isRealtime aliasing + rounding + delayStatus & formattedStatus fallback.
	dep := harmonizeDeparture(O(
		"delayMins", 2.6,
		"isRealtime", true,
		"scheduledTime", "09:15",
		"minutesAway", 4.0,
	))
	if dep.Get("delayMinutes") != 3.0 || dep.Get("delayMins") != 3.0 {
		t.Errorf("delay aliasing failed: delayMinutes=%v delayMins=%v", dep.Get("delayMinutes"), dep.Get("delayMins"))
	}
	if dep.Get("isRealTime") != true || dep.Get("isRealtime") != true {
		t.Errorf("realtime aliasing failed: isRealTime=%v isRealtime=%v", dep.Get("isRealTime"), dep.Get("isRealtime"))
	}
	if !truthy(dep.Get("delayStatus")) || !truthy(dep.Get("delayBadgeText")) || !truthy(dep.Get("delayFormatted")) {
		t.Errorf("expected computed delayStatus fields, got %s", string(toJSON(dep)))
	}
	if !truthy(dep.Get("formattedStatus")) {
		t.Errorf("expected computed formattedStatus, got %v", dep.Get("formattedStatus"))
	}

	// Explicit delayMinutes/isRealTime/delayStatus/formattedStatus must be preserved, non-finite delay -> 0.
	preserved := harmonizeDeparture(O(
		"delayMinutes", "not-a-number",
		"delayMins", 9.0,
		"isRealTime", false,
		"isRealtime", true,
		"delayStatus", "custom_status",
		"formattedStatus", "Ara mateix",
	))
	if preserved.Get("delayMinutes") != 0.0 || preserved.Get("delayMins") != 0.0 {
		t.Errorf("non-finite delayMinutes should become 0, got %v", preserved.Get("delayMinutes"))
	}
	if preserved.Get("isRealTime") != false || preserved.Get("isRealtime") != false {
		t.Errorf("isRealTime=false should take precedence over isRealtime=true")
	}
	if preserved.Get("delayStatus") != "custom_status" || preserved.Get("formattedStatus") != "Ara mateix" {
		t.Errorf("existing status fields should be preserved: %s", string(toJSON(preserved)))
	}

	// mapHarmonize transforms every item in slice.
	mapped := mapHarmonize([]any{
		O("delayMins", 1.0, "isRealtime", true, "minutesAway", 2.0),
		O("delayMins", -1.0, "isRealtime", false, "minutesAway", 10.0),
	})
	if len(mapped) != 2 {
		t.Fatalf("mapHarmonize len = %d, want 2", len(mapped))
	}
	if mapped[0].(*Obj).Get("delayMinutes") != 1.0 || mapped[1].(*Obj).Get("delayMinutes") != -1.0 {
		t.Errorf("mapHarmonize items not harmonized: %s", string(toJSON(mapped)))
	}
}

func TestHarmonizeDeparturesEnvelope(t *testing.T) {
	s := newOfflineAPITestServer(t, nil)

	// Nil and non-*Obj passthrough.
	if got := s.harmonizeDeparturesEnvelope(nil, "1"); got != nil {
		t.Errorf("expected nil passthrough, got %v", got)
	}
	if got := s.harmonizeDeparturesEnvelope("raw", "1"); got != "raw" {
		t.Errorf("expected non-*Obj passthrough, got %v", got)
	}

	// Normalization from latitude/longitude, default totalDepartures, default calendarInfo & lineId.
	s.w.mu.Lock()
	raw := O(
		"stop", O("id", "101", "name", "Plaça Santa Anna", "latitude", 41.5390, "longitude", 2.4445),
		"departures", []any{
			O("delayMins", 2.0, "isRealtime", true, "minutesAway", 3.0),
			O("delayMins", 0.0, "isRealtime", false, "minutesAway", 12.0),
		},
	)
	out := s.harmonizeDeparturesEnvelope(raw, "1").(*Obj)
	s.w.mu.Unlock()

	if out.Get("lineId") != "1" || out.Get("stopId") != "101" || out.Get("stopName") != "Plaça Santa Anna" {
		t.Errorf("envelope top-level fields mismatch: %s", string(toJSON(out)))
	}
	stop := out.Get("stop").(*Obj)
	if stop.Get("lat") != 41.5390 || stop.Get("lon") != 2.4445 || stop.Get("zone") != "Mataró Urbà" {
		t.Errorf("stop normalization failed: %s", string(toJSON(stop)))
	}
	if out.Get("totalDepartures") != 2.0 {
		t.Errorf("totalDepartures = %v, want 2", out.Get("totalDepartures"))
	}
	if !truthy(out.Get("calendarInfo")) || !truthy(out.Get("lastUpdated")) {
		t.Errorf("expected default calendarInfo and lastUpdated")
	}
	deps := out.Get("departures").([]any)
	if deps[0].(*Obj).Get("delayMinutes") != 2.0 || deps[0].(*Obj).Get("isRealTime") != true {
		t.Errorf("departures not harmonized: %s", string(toJSON(deps)))
	}

	// Explicit lat/lon, totalDepartures, and calendarInfo are preserved.
	customCal := O("dayType", "weekday")
	s.w.mu.Lock()
	out2 := s.harmonizeDeparturesEnvelope(O(
		"lineId", "2",
		"stopId", "202",
		"stopName", "Hospital",
		"stop", O("lat", 41.5525, "lon", 2.4310, "zone", "Custom Zone"),
		"departures", []any{},
		"totalDepartures", 7.0,
		"calendarInfo", customCal,
		"lastUpdated", "2026-10-01T10:00:00Z",
	), "1").(*Obj)
	s.w.mu.Unlock()

	if out2.Get("lineId") != "2" || out2.Get("totalDepartures") != 7.0 || out2.Get("calendarInfo") != customCal || out2.Get("lastUpdated") != "2026-10-01T10:00:00Z" {
		t.Errorf("explicit fields not preserved: %s", string(toJSON(out2)))
	}
	if out2.Get("stop").(*Obj).Get("lat") != 41.5525 || out2.Get("stop").(*Obj).Get("lon") != 2.4310 {
		t.Errorf("explicit lat/lon not preserved: %s", string(toJSON(out2.Get("stop"))))
	}
}

func TestHarmonizeTargetEta(t *testing.T) {
	s := newOfflineAPITestServer(t, nil)

	if got := s.harmonizeTargetEta(nil, "0"); got != nil {
		t.Errorf("expected nil passthrough, got %v", got)
	}

	// Coordinates supplied inside targetStop.coords should populate top-level lat/lon and preserve coords.
	s.w.mu.Lock()
	out := s.harmonizeTargetEta(O(
		"targetStop", O("id", "101", "name", "Plaça Santa Anna", "coords", O("lat", 41.5390, "lon", 2.4445)),
		"nextBus", O("delayMins", 4.0, "isRealtime", true, "minutesAway", 5.0),
		"allDepartures", []any{
			O("delayMins", 4.0, "isRealtime", true, "minutesAway", 5.0),
		},
	), "1").(*Obj)
	s.w.mu.Unlock()

	ts := out.Get("targetStop").(*Obj)
	if ts.Get("lat") != 41.5390 || ts.Get("lon") != 2.4445 {
		t.Errorf("targetStop lat/lon not extracted from coords: %s", string(toJSON(ts)))
	}
	coords := ts.Get("coords").(*Obj)
	if coords.Get("lat") != 41.5390 || coords.Get("lon") != 2.4445 {
		t.Errorf("targetStop coords mismatch: %s", string(toJSON(coords)))
	}
	if out.Get("direction") != "1" {
		t.Errorf("direction = %v, want '1'", out.Get("direction"))
	}
	if out.Get("nextBus").(*Obj).Get("delayMinutes") != 4.0 || out.Get("nextBus").(*Obj).Get("isRealTime") != true {
		t.Errorf("nextBus not harmonized: %s", string(toJSON(out.Get("nextBus"))))
	}
	if len(out.Get("upcomingDepartures").([]any)) != 1 || len(out.Get("allDepartures").([]any)) != 1 {
		t.Errorf("upcomingDepartures/allDepartures fallback failed")
	}
	if !truthy(out.Get("calendarInfo")) || !truthy(out.Get("lastUpdated")) {
		t.Errorf("expected default calendarInfo and lastUpdated")
	}

	// Top-level lat/lon populates coords; missing nextBus -> nil; explicit direction preserved.
	s.w.mu.Lock()
	out2 := s.harmonizeTargetEta(O(
		"direction", 0.0,
		"targetStop", O("id", "202", "lat", 41.5525, "lon", 2.4310),
		"upcomingDepartures", []any{O("delayMins", 1.0, "isRealtime", false, "minutesAway", 8.0)},
	), "1").(*Obj)
	s.w.mu.Unlock()

	if out2.Get("direction") != "0" || out2.Get("nextBus") != nil {
		t.Errorf("expected direction='0' and nextBus=nil, got dir=%v nextBus=%v", out2.Get("direction"), out2.Get("nextBus"))
	}
	ts2 := out2.Get("targetStop").(*Obj)
	if ts2.Get("coords").(*Obj).Get("lat") != 41.5525 || ts2.Get("coords").(*Obj).Get("lon") != 2.4310 {
		t.Errorf("coords not populated from top-level lat/lon: %s", string(toJSON(ts2)))
	}
	if len(out2.Get("allDepartures").([]any)) != 1 {
		t.Errorf("allDepartures should mirror upcomingDepartures when omitted")
	}
}

// ---------------------------------------------------------------- Requirement 2: Error & probe handlers

func TestErrorHandlerHandleRouteErrorAndResolveTracker(t *testing.T) {
	s := newOfflineAPITestServer(t, nil)

	newReqRes := func(target string) (*xreq, *xres) {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		q := &xreq{r: req, method: http.MethodGet, url: target, pathname: target, query: O(), params: O(), requestID: "req-1", routePath: target}
		return q, newXres(httptest.NewRecorder(), q)
	}

	// errorHandler: 4xx
	q, res := newReqRes("/api/test")
	s.errorHandler(q, res, &httpErr{status: 400, msg: "bad"})
	if res.status != 400 || decodeObj(t, res.body).Get("error") != "Bad request" {
		t.Errorf("4xx errorHandler: status=%d body=%s", res.status, string(res.body))
	}

	// errorHandler: 5xx httpErr
	q, res = newReqRes("/api/test")
	s.errorHandler(q, res, &httpErr{status: 503, msg: "down"})
	if res.status != 503 || decodeObj(t, res.body).Get("error") != "Service unavailable" {
		t.Errorf("5xx errorHandler: status=%d body=%s", res.status, string(res.body))
	}

	// errorHandler: generic error -> 500
	q, res = newReqRes("/api/test")
	s.errorHandler(q, res, errors.New("boom"))
	if res.status != 500 || decodeObj(t, res.body).Get("error") != "Internal server error" {
		t.Errorf("generic errorHandler: status=%d body=%s", res.status, string(res.body))
	}

	// errorHandler: already-sent response must be a no-op
	q, res = newReqRes("/api/test")
	res.status = 200
	res.json(O("ok", true))
	s.errorHandler(q, res, &httpErr{status: 500, msg: "late"})
	if res.status != 200 || !truthy(decodeObj(t, res.body).Get("ok")) {
		t.Errorf("already-sent errorHandler overwrote response: status=%d body=%s", res.status, string(res.body))
	}

	// handleRouteError: "not found" -> 404, other -> 500
	q, res = newReqRes("/api/line/1")
	s.handleRouteError(q, res, errors.New("Stop NOT FOUND in schedule"))
	if res.status != 404 || decodeObj(t, res.body).Get("error") != "Unknown line or stop" {
		t.Errorf("handleRouteError 404: status=%d body=%s", res.status, string(res.body))
	}

	q, res = newReqRes("/api/line/1")
	s.handleRouteError(q, res, errors.New("unexpected failure"))
	if res.status != 500 || decodeObj(t, res.body).Get("error") != "Internal server error" {
		t.Errorf("handleRouteError 500: status=%d body=%s", res.status, string(res.body))
	}

	// resolveTrackerOr404: valid Mataró line vs unknown line
	_, resOK := newReqRes("/api/line/1")
	r := s.resolveTrackerOr404(resOK, "L1")
	if r == nil || r.LineID != "1" || r.Tracker == nil {
		t.Fatalf("resolveTrackerOr404('L1') failed: %+v", r)
	}
	_, res404 := newReqRes("/api/line/Z99")
	if r2 := s.resolveTrackerOr404(res404, "Z99"); r2 != nil || res404.status != 404 {
		t.Errorf("resolveTrackerOr404('Z99'): r=%v status=%d, want nil/404", r2, res404.status)
	}
}

func TestProbeHandlersReadyAndHealth(t *testing.T) {
	s := newOfflineAPITestServer(t, nil)

	// Not ready (shutting down) -> 503 on hReady.
	s.probeSnap.Store(&probeSnapshot{
		workerHealthy: true,
		workerRunning: true,
		catalogReady:  true,
		shuttingDown:  true,
	})
	rReadyDown := runHandlerReq(t, s, http.MethodGet, "/api/ready", nil, s.hReady)
	if rReadyDown.status != 503 {
		t.Fatalf("hReady while shutting down: status=%d, want 503", rReadyDown.status)
	}

	// Ready and healthy -> 200 on hReady and hHealth.
	now := float64(nowMs())
	s.probeSnap.Store(&probeSnapshot{
		workerHealthy:       true,
		workerRunning:       true,
		workerLastHeartbeat: now,
		catalogReady:        true,
		hasBeenReady:        true,
	})
	rReadyOK := runHandlerReq(t, s, http.MethodGet, "/api/ready", nil, s.hReady)
	if rReadyOK.status != 200 || !truthy(decodeObj(t, rReadyOK.body).Get("ready")) {
		t.Fatalf("hReady ready: status=%d body=%s", rReadyOK.status, string(rReadyOK.body))
	}
	rHealthOK := runHandlerReq(t, s, http.MethodGet, "/api/health", nil, s.hHealth)
	if rHealthOK.status != 200 || decodeObj(t, rHealthOK.body).Get("status") != "ok" {
		t.Fatalf("hHealth ok: status=%d body=%s", rHealthOK.status, string(rHealthOK.body))
	}

	// Wedged worker -> 503 unhealthy on hHealth.
	s.probeSnap.Store(&probeSnapshot{
		workerHealthy: false,
		workerRunning: true,
		workerWedged:  true,
	})
	rHealthWedged := runHandlerReq(t, s, http.MethodGet, "/api/health", nil, s.hHealth)
	if rHealthWedged.status != 503 || decodeObj(t, rHealthWedged.body).Get("status") != "unhealthy" {
		t.Fatalf("hHealth wedged: status=%d body=%s", rHealthWedged.status, string(rHealthWedged.body))
	}
}

// ---------------------------------------------------------------- Requirement 3: Core HTTP handlers

func TestHSearchStopsOffline(t *testing.T) {
	// Stub Nominatim so 3+ char street fallback never touches the network.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"lat":"41.5420","lon":"2.4445","name":"La Riera, 1","display_name":"La Riera, 1, Mataró","address":{"road":"La Riera","house_number":"1","city":"Mataró"}}]`))
	}))
	defer ts.Close()
	resetGeocodeState(t, ts.URL)

	// Pre-seed streetGeocoder cache and restore on cleanup.
	streetGeocoder.mu.Lock()
	origCache := streetGeocoder.cache
	origOrder := streetGeocoder.order
	origCatalog := streetGeocoder.stopsCatalog
	origCatalogSet := streetGeocoder.catalogSet
	streetGeocoder.cache = map[string]*geocodeEntry{
		"santa anna": {
			ts: float64(nowMs()),
			results: []*Obj{
				O("name", "Plaça de Santa Anna", "cityName", "Mataró", "lat", 41.5391, "lon", 2.4446),
			},
		},
	}
	streetGeocoder.order = []string{"santa anna"}
	streetGeocoder.catalogSet = true
	streetGeocoder.mu.Unlock()
	t.Cleanup(func() {
		streetGeocoder.mu.Lock()
		streetGeocoder.cache = origCache
		streetGeocoder.order = origOrder
		streetGeocoder.stopsCatalog = origCatalog
		streetGeocoder.catalogSet = origCatalogSet
		streetGeocoder.mu.Unlock()
	})

	s := newOfflineAPITestServer(t, nil)

	// Empty query -> empty results, stops, streets.
	recEmpty := serveReq(s, http.MethodGet, "/api/search/stops?q=%20%20", nil)
	if recEmpty.Code != 200 {
		t.Fatalf("empty search status = %d, want 200", recEmpty.Code)
	}
	emptyObj := decodeObj(t, recEmpty.Body.Bytes())
	if len(emptyObj.Get("results").([]any)) != 0 || len(emptyObj.Get("stops").([]any)) != 0 || len(emptyObj.Get("streets").([]any)) != 0 {
		t.Errorf("empty search should return empty arrays: %s", recEmpty.Body.String())
	}

	// Non-empty 3+ char query -> matches Mataró stops + cached street + Catalonia geocode supplement.
	rec := serveReq(s, http.MethodGet, "/api/search/stops?q=santa+anna", nil)
	if rec.Code != 200 {
		t.Fatalf("search status = %d, want 200", rec.Code)
	}
	obj := decodeObj(t, rec.Body.Bytes())
	if !truthy(obj.Get("success")) {
		t.Fatalf("expected success=true: %s", rec.Body.String())
	}
	if len(obj.Get("stops").([]any)) == 0 {
		t.Errorf("expected matching Mataró stops for 'santa anna', got none")
	}
	if len(obj.Get("streets").([]any)) < 2 {
		t.Errorf("expected cached street + Catalonia geocode supplement (>=2), got %d", len(obj.Get("streets").([]any)))
	}
}

// The home search shows no streets: with streets=0 it gets the same stops and
// lines, and what was typed goes to no street service.
func TestHSearchStopsWithoutStreetsAsksNobody(t *testing.T) {
	var asked atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		_, _ = w.Write([]byte("[]"))
	}))
	defer ts.Close()
	resetGeocodeState(t, ts.URL)
	streetGeocoder.mu.Lock()
	origCache, origOrder := streetGeocoder.cache, streetGeocoder.order
	streetGeocoder.cache = map[string]*geocodeEntry{"santa anna": {ts: float64(nowMs()), results: []*Obj{
		O("name", "Plaça de Santa Anna", "cityName", "Mataró", "lat", 41.5391, "lon", 2.4446),
	}}}
	streetGeocoder.order = []string{"santa anna"}
	streetGeocoder.mu.Unlock()
	t.Cleanup(func() {
		streetGeocoder.mu.Lock()
		streetGeocoder.cache, streetGeocoder.order = origCache, origOrder
		streetGeocoder.mu.Unlock()
	})

	s := newOfflineAPITestServer(t, nil)
	without := decodeObj(t, serveReq(s, http.MethodGet, "/api/search/stops?q=santa+anna&streets=0", nil).Body.Bytes())
	if n := asked.Load(); n != 0 {
		t.Errorf("street service asked %d times, want 0", n)
	}
	if n := len(without.Get("streets").([]any)); n != 0 {
		t.Errorf("streets = %d, want none", n)
	}
	with := decodeObj(t, serveReq(s, http.MethodGet, "/api/search/stops?q=santa+anna", nil).Body.Bytes())
	if asked.Load() == 0 || len(with.Get("streets").([]any)) == 0 {
		t.Error("the planner's search must still look for streets")
	}
	for _, k := range []string{"results", "stops"} {
		if a, b := string(toJSON(without.Get(k))), string(toJSON(with.Get(k))); a != b || a == "[]" {
			t.Errorf("%s differ without streets:\n%s\n%s", k, a, b)
		}
	}
}

func TestHLineAndMataroLineEndpoints(t *testing.T) {
	s := newOfflineAPITestServer(t, nil)
	stopID := firstMataroStopID(t, s, "1")

	// hLine: full payload (with delayStats) and lite=1 (without delayStats), plus 404.
	recFull := serveReq(s, http.MethodGet, "/api/line/1?direction=0", nil)
	if recFull.Code != 200 {
		t.Fatalf("/api/line/1 status = %d, want 200", recFull.Code)
	}
	fullData := decodeObj(t, recFull.Body.Bytes()).Get("data").(*Obj)
	if !truthy(fullData.Get("delayStats")) || isUndef(fullData.Get("activeBuses")) {
		t.Errorf("full /api/line/1 missing delayStats or activeBuses")
	}

	recLite := serveReq(s, http.MethodGet, "/api/line/1?direction=0&lite=1", nil)
	if recLite.Code != 200 {
		t.Fatalf("/api/line/1?lite=1 status = %d, want 200", recLite.Code)
	}
	liteData := decodeObj(t, recLite.Body.Bytes()).Get("data").(*Obj)
	if !liteData.IsUndef("delayStats") || isUndef(liteData.Get("coords")) {
		t.Errorf("lite /api/line/1 should omit delayStats and keep coords")
	}

	if rec404 := serveReq(s, http.MethodGet, "/api/line/NOPE", nil); rec404.Code != 404 {
		t.Errorf("/api/line/NOPE status = %d, want 404", rec404.Code)
	}

	// hLineTargetEta: valid & 404.
	recEta := serveReq(s, http.MethodGet, "/api/line/1/target-eta?direction=0&stopId="+stopID, nil)
	if recEta.Code != 200 {
		t.Fatalf("/api/line/1/target-eta status = %d, want 200", recEta.Code)
	}
	etaData := decodeObj(t, recEta.Body.Bytes()).Get("data").(*Obj)
	if etaData.Get("direction") != "0" || !truthy(etaData.Get("calendarInfo")) {
		t.Errorf("harmonized target-eta missing direction or calendarInfo: %s", recEta.Body.String())
	}
	if recEta404 := serveReq(s, http.MethodGet, "/api/line/NOPE/target-eta", nil); recEta404.Code != 404 {
		t.Errorf("/api/line/NOPE/target-eta status = %d, want 404", recEta404.Code)
	}

	// hLineVehicles: first via getLineDetails fallback (empty flight recorder), then via flight recorder filtered by direction.
	recVehFallback := serveReq(s, http.MethodGet, "/api/line/1/vehicles?direction=0", nil)
	if recVehFallback.Code != 200 {
		t.Fatalf("/api/line/1/vehicles fallback status = %d, want 200", recVehFallback.Code)
	}
	if decodeObj(t, recVehFallback.Body.Bytes()).Get("code") != "L1" {
		t.Errorf("expected code=L1, got %s", recVehFallback.Body.String())
	}

	now := float64(nowMs())
	s.w.mu.Lock()
	s.w.fr.ingestVehicle(O(
		"vehicleId", "2670", "lineId", "1", "lineCode", "L1", "direction", "0",
		"lat", 41.5390, "lon", 2.4445, "delayMins", 1.0, "timestamp", now, "observedAt", now,
	))
	s.w.fr.ingestVehicle(O(
		"vehicleId", "2671", "lineId", "1", "lineCode", "L1", "direction", "1",
		"lat", 41.5410, "lon", 2.4455, "delayMins", 2.0, "timestamp", now, "observedAt", now,
	))
	s.w.mu.Unlock()

	recVehFR := serveReq(s, http.MethodGet, "/api/line/1/vehicles?direction=1", nil)
	if recVehFR.Code != 200 {
		t.Fatalf("/api/line/1/vehicles FR status = %d, want 200", recVehFR.Code)
	}
	vehObj := decodeObj(t, recVehFR.Body.Bytes())
	if vehObj.Get("totalVehicles") != 1.0 {
		t.Errorf("expected 1 vehicle in direction=1, got %v (%s)", vehObj.Get("totalVehicles"), recVehFR.Body.String())
	}
	if recVeh404 := serveReq(s, http.MethodGet, "/api/line/NOPE/vehicles", nil); recVeh404.Code != 404 {
		t.Errorf("/api/line/NOPE/vehicles status = %d, want 404", recVeh404.Code)
	}

	// hLineStopDepartures: valid, unknown line 404, unknown stop 404.
	recDep := serveReq(s, http.MethodGet, "/api/line/1/stop/"+stopID+"/departures?direction=0", nil)
	if recDep.Code != 200 {
		t.Fatalf("/api/line/1/stop/%s/departures status = %d, want 200", stopID, recDep.Code)
	}
	depData := decodeObj(t, recDep.Body.Bytes()).Get("data").(*Obj)
	if depData.Get("lineId") != "1" || !truthy(depData.Get("calendarInfo")) {
		t.Errorf("harmonized departures missing lineId/calendarInfo: %s", recDep.Body.String())
	}
	if recDep404 := serveReq(s, http.MethodGet, "/api/line/NOPE/stop/"+stopID+"/departures", nil); recDep404.Code != 404 {
		t.Errorf("unknown line departures status = %d, want 404", recDep404.Code)
	}
	if recStopEmpty := serveReq(s, http.MethodGet, "/api/line/1/stop/NONEXISTENT_STOP_999/departures", nil); recStopEmpty.Code != 200 {
		t.Errorf("unknown stop departures status = %d, want 200", recStopEmpty.Code)
	} else {
		emptyDep := decodeObj(t, recStopEmpty.Body.Bytes()).Get("data").(*Obj)
		if emptyDep.Get("totalDepartures") != 0.0 {
			t.Errorf("unknown stop expected totalDepartures=0, got %v", emptyDep.Get("totalDepartures"))
		}
	}

	// hMataroLine: direction=0, direction=1, direction=both.
	for _, dir := range []string{"0", "1", "both"} {
		recM := serveReq(s, http.MethodGet, "/api/mataro/line/1?direction="+dir, nil)
		if recM.Code != 200 || !truthy(decodeObj(t, recM.Body.Bytes()).Get("success")) {
			t.Errorf("/api/mataro/line/1?direction=%s failed: status=%d", dir, recM.Code)
		}
	}

	// hMataroTargetEta: default lineId=1, direction=1.
	recMEta := serveReq(s, http.MethodGet, "/api/mataro/target-eta?lineId=1&direction=1&stopId="+stopID, nil)
	if recMEta.Code != 200 || !truthy(decodeObj(t, recMEta.Body.Bytes()).Get("success")) {
		t.Errorf("/api/mataro/target-eta failed: status=%d body=%s", recMEta.Code, recMEta.Body.String())
	}

	// hMataroStopDepartures: valid stop and unknown stop (returns 200 with 0 departures).
	recMDep := serveReq(s, http.MethodGet, "/api/mataro/stop/"+stopID+"/departures?lineId=1", nil)
	if recMDep.Code != 200 || !truthy(decodeObj(t, recMDep.Body.Bytes()).Get("success")) {
		t.Errorf("/api/mataro/stop/%s/departures failed: status=%d", stopID, recMDep.Code)
	}
	recMDepEmpty := serveReq(s, http.MethodGet, "/api/mataro/stop/NONEXISTENT_STOP_999/departures", nil)
	if recMDepEmpty.Code != 200 || !truthy(decodeObj(t, recMDepEmpty.Body.Bytes()).Get("success")) {
		t.Errorf("unknown stop /api/mataro/stop/.../departures status = %d, want 200", recMDepEmpty.Code)
	}
}

func TestHNearbyOffline(t *testing.T) {
	s := newOfflineAPITestServer(t, nil)

	// Missing lat/lon -> 400.
	if rec := serveReq(s, http.MethodGet, "/api/stops/nearby", nil); rec.Code != 400 {
		t.Fatalf("missing coords status = %d, want 400", rec.Code)
	}
	// Out-of-range lat -> 400.
	if rec := serveReq(s, http.MethodGet, "/api/stops/nearby?lat=999&lon=2.4445", nil); rec.Code != 400 {
		t.Fatalf("invalid coords status = %d, want 400", rec.Code)
	}

	// Seed a synthetic catalog stop near Plaça Santa Anna, Mataró to test cross-agency merge.
	setTestRTCatalogOp(t, "rodalies", &rtCatalogOp{
		Lines: []rtRoute{{Code: "R1", Name: "L'Hospitalet - Maçanet"}},
		Profiles: map[string]*rtLineProfile{
			"R1": {
				Code: "R1",
				Directions: []rtLineDirection{
					{Stops: []*rtLineStop{{ID: "RENFE_MATARO", Name: "Mataró", Lat: 41.5345, Lon: 2.4445}}},
				},
			},
		},
	})

	// Valid Mataró coordinates with departures=false and limit=5.
	recNoDep := serveReq(s, http.MethodGet, "/api/stops/nearby?lat=41.5390&lon=2.4445&radius=1200&limit=5&departures=false", nil)
	if recNoDep.Code != 200 {
		t.Fatalf("/api/stops/nearby?departures=false status = %d, want 200", recNoDep.Code)
	}
	objNoDep := decodeObj(t, recNoDep.Body.Bytes())
	stopsNoDep := objNoDep.Get("stops").([]any)
	if len(stopsNoDep) == 0 || len(stopsNoDep) > 5 {
		t.Fatalf("expected 1..5 nearby stops, got %d", len(stopsNoDep))
	}

	// Valid Mataró coordinates with departures=true (default).
	recWithDep := serveReq(s, http.MethodGet, "/api/stops/nearby?lat=41.5390&lon=2.4445&radius=600&limit=3", nil)
	if recWithDep.Code != 200 {
		t.Fatalf("/api/stops/nearby status = %d, want 200", recWithDep.Code)
	}
	objWithDep := decodeObj(t, recWithDep.Body.Bytes())
	if !truthy(objWithDep.Get("success")) || objWithDep.Get("radiusMeters") != 600.0 {
		t.Errorf("unexpected nearby response: %s", recWithDep.Body.String())
	}
}

func TestHTrafficDisruptionsVehiclesTrailStatsAndTermometre(t *testing.T) {
	var termometreReport any
	var termometreErr error
	s := newOfflineAPITestServer(t, func(op string, args any, _ float64) (any, error) {
		if op == "generateReport" {
			return termometreReport, termometreErr
		}
		return nil, nil
	})

	// Seed flight recorder with two buses on L1 and L2.
	now := float64(nowMs())
	s.w.mu.Lock()
	s.w.fr.ingestVehicle(O(
		"vehicleId", "2672", "lineId", "1", "lineCode", "L1", "direction", "0",
		"lat", 41.5390, "lon", 2.4445, "delayMins", 2.0, "timestamp", now, "observedAt", now,
	))
	s.w.fr.ingestVehicle(O(
		"vehicleId", "2673", "lineId", "2", "lineCode", "L2", "direction", "0",
		"lat", 41.5450, "lon", 2.4390, "delayMins", 0.0, "timestamp", now, "observedAt", now,
	))
	s.w.mu.Unlock()

	// hTraffic
	recTraffic := serveReq(s, http.MethodGet, "/api/mataro/line/1/traffic?direction=0", nil)
	if recTraffic.Code != 200 || !truthy(decodeObj(t, recTraffic.Body.Bytes()).Get("success")) {
		t.Errorf("/api/mataro/line/1/traffic failed: status=%d body=%s", recTraffic.Code, recTraffic.Body.String())
	}

	// hDisruptions (unfiltered multi-operator cards and line-filtered exclusion)
	prevPollers := rtLivePollers.Load()
	prevMov := movAlertsLive.Load()
	prevSag := sagalesLive.Load()
	t.Cleanup(func() {
		rtLivePollers.Store(prevPollers)
		movAlertsLive.Store(prevMov)
		sagalesLive.Store(prevSag)
	})

	s.w.mu.Lock()
	s.w.tracker.setAvisosCache([]any{
		O(
			"id", "mataro_l1_warn",
			"title", "Obres L1 Mataró",
			"description", "Desviament puntual fins a nou avís",
			"severity", "warning",
			"linesAffected", []any{"1"},
			"affectedLines", "L1",
			"active", true,
		),
		O(
			"id", "mataro_l2_warn",
			"title", "Obres L2 Mataró",
			"description", "Desviament puntual fins a nou avís",
			"severity", "warning",
			"linesAffected", []any{"2"},
			"affectedLines", "L2",
			"active", true,
		),
	}, now)
	s.w.mu.Unlock()

	fgcAlerts := []railAlert{
		{ID: "fgc-api-1", AgencyID: "fgc", Header: "Tall FGC L6", Description: "Servei parcial", Lines: []string{"L6"}},
	}
	pFGC := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	pFGC.alerts.Store(&fgcAlerts)
	pollers := []*rtPoller{pFGC}
	rtLivePollers.Store(&pollers)

	movAlerts := []railAlert{
		{ID: "mov-api-1", AgencyID: movAgencyID, Header: "Desviament C-10", Description: "Afectació a Mataró", Lines: []string{"C-10"}},
	}
	movAlertsLive.Store(&movAlerts)
	sagalesLive.Store(nil)

	recDisAll := serveReq(s, http.MethodGet, "/api/disruptions", nil)
	if recDisAll.Code != 200 {
		t.Fatalf("/api/disruptions failed: status=%d body=%s", recDisAll.Code, recDisAll.Body.String())
	}
	disAllObj := decodeObj(t, recDisAll.Body.Bytes())
	if !truthy(disAllObj.Get("success")) {
		t.Fatalf("/api/disruptions success != true: %s", recDisAll.Body.String())
	}
	allIDs := map[string]*Obj{}
	for _, raw := range disAllObj.Arr("disruptions") {
		if card, ok := raw.(*Obj); ok {
			allIDs[card.Str("id")] = card
		}
	}
	if allIDs["mataro_l1_warn"] == nil || allIDs["mataro_l2_warn"] == nil {
		t.Errorf("/api/disruptions missing Mataró notices: %s", recDisAll.Body.String())
	}
	if card := allIDs["fgc-api-1"]; card == nil || card.Str("agencyId") != "fgc" || card.Str("affectedCities") != "Ferrocarrils de la Generalitat (FGC)" || card.Str("affectedLines") != "L6" {
		t.Errorf("/api/disruptions missing/invalid FGC card: %s", recDisAll.Body.String())
	}
	if card := allIDs["mov-api-1"]; card == nil || card.Str("agencyId") != movAgencyID || card.Str("affectedLines") != "C-10" {
		t.Errorf("/api/disruptions missing/invalid Moventis card: %s", recDisAll.Body.String())
	}
	if int(jsNumber(disAllObj.Get("count"))) != len(disAllObj.Arr("disruptions")) {
		t.Errorf("/api/disruptions count=%v != len=%d", disAllObj.Get("count"), len(disAllObj.Arr("disruptions")))
	}

	recDisLine := serveReq(s, http.MethodGet, "/api/disruptions?line=1", nil)
	if recDisLine.Code != 200 {
		t.Fatalf("/api/disruptions?line=1 failed: status=%d body=%s", recDisLine.Code, recDisLine.Body.String())
	}
	disLineObj := decodeObj(t, recDisLine.Body.Bytes())
	if !truthy(disLineObj.Get("success")) {
		t.Fatalf("/api/disruptions?line=1 success != true: %s", recDisLine.Body.String())
	}
	lineIDs := map[string]bool{}
	for _, raw := range disLineObj.Arr("disruptions") {
		if card, ok := raw.(*Obj); ok {
			lineIDs[card.Str("id")] = true
			if card.Str("agencyId") == "fgc" || card.Str("agencyId") == movAgencyID {
				t.Errorf("/api/disruptions?line=1 must exclude non-Mataró alert: %s", toJSON(card))
			}
		}
	}
	if !lineIDs["mataro_l1_warn"] || lineIDs["mataro_l2_warn"] || lineIDs["fgc-api-1"] || lineIDs["mov-api-1"] {
		t.Errorf("/api/disruptions?line=1 unexpected IDs=%v body=%s", lineIDs, recDisLine.Body.String())
	}

	// hVehicles (unfiltered and filtered by line=1 / line=L2)
	recVehAll := serveReq(s, http.MethodGet, "/api/vehicles", nil)
	if recVehAll.Code != 200 || decodeObj(t, recVehAll.Body.Bytes()).Get("count") != 2.0 {
		t.Errorf("/api/vehicles expected count=2, got status=%d body=%s", recVehAll.Code, recVehAll.Body.String())
	}
	recVehL1 := serveReq(s, http.MethodGet, "/api/vehicles?line=1", nil)
	if recVehL1.Code != 200 || decodeObj(t, recVehL1.Body.Bytes()).Get("count") != 1.0 {
		t.Errorf("/api/vehicles?line=1 expected count=1, got status=%d body=%s", recVehL1.Code, recVehL1.Body.String())
	}

	// hTrail: existing vehicle with history breadcrumb, and gateway error path.
	recTrail := serveReq(s, http.MethodGet, "/api/vehicle/2672/trail", nil)
	if recTrail.Code != 200 {
		t.Fatalf("/api/vehicle/2672/trail status = %d, want 200", recTrail.Code)
	}
	trailObj := decodeObj(t, recTrail.Body.Bytes())
	if trailObj.Get("vehicleId") != "2672" || jsNumber(trailObj.Get("pointsCount")) < 1 {
		t.Errorf("unexpected trail response: %s", recTrail.Body.String())
	}

	s.w.mu.Lock()
	s.w.fr.setHistoryGateway(func(op string, args *Obj) (any, error) {
		if op == "getVehicleTrail" {
			return nil, errors.New("trail not found")
		}
		if op == "getLineDelayStats" {
			return O("totalVisits", 10.0, "avgDelayMins", 1.5, "onTimePct", 90.0), nil
		}
		return nil, nil
	})
	s.w.mu.Unlock()
	if recTrail404 := serveReq(s, http.MethodGet, "/api/vehicle/UNKNOWN_BUS/trail", nil); recTrail404.Code != 404 {
		t.Errorf("missing vehicle trail error status = %d, want 404", recTrail404.Code)
	}

	// hLineStats
	recStats := serveReq(s, http.MethodGet, "/api/line/1/stats", nil)
	if recStats.Code != 200 {
		t.Fatalf("/api/line/1/stats status = %d, want 200", recStats.Code)
	}
	statsObj := decodeObj(t, recStats.Body.Bytes())
	if statsObj.Get("code") != "L1" || statsObj.Get("hoursMonitored") != 24.0 || statsObj.Get("stats").(*Obj).Get("totalVisits") != 10.0 {
		t.Errorf("unexpected /api/line/1/stats body: %s", recStats.Body.String())
	}

	// hTermometre: noData fallback when worker returns nil/error.
	termometreReport = nil
	termometreErr = errors.New("warming up")
	recTermNoData := serveReq(s, http.MethodGet, "/api/analytics/termometre?hours=24", nil)
	if recTermNoData.Code != 200 {
		t.Fatalf("/api/analytics/termometre noData status = %d, want 200", recTermNoData.Code)
	}
	var noDataResp struct {
		Success    bool `json:"success"`
		Termometre struct {
			NoData         bool    `json:"noData"`
			TimeframeHours float64 `json:"timeframeHours"`
			Grade          any     `json:"grade"`
		} `json:"termometre"`
	}
	if err := json.Unmarshal(recTermNoData.Body.Bytes(), &noDataResp); err != nil {
		t.Fatalf("unmarshal noData termometre: %v", err)
	}
	if !noDataResp.Success || !noDataResp.Termometre.NoData || noDataResp.Termometre.TimeframeHours != 24 || noDataResp.Termometre.Grade != nil {
		t.Errorf("unexpected noData termometre payload: %s", recTermNoData.Body.String())
	}

	// hTermometre: real scorecard returned by worker.
	termometreErr = nil
	termometreReport = O(
		"summary", O("totalVisits", 42.0),
		"termometre", O("grade", "B", "punctualityPct", 84.5, "noData", false),
	)
	recTermReal := serveReq(s, http.MethodGet, "/api/analytics/termometre?hours=48", nil)
	if recTermReal.Code != 200 {
		t.Fatalf("/api/analytics/termometre real status = %d, want 200", recTermReal.Code)
	}
	termRealObj := decodeObj(t, recTermReal.Body.Bytes())
	if termRealObj.Get("termometre").(*Obj).Get("grade") != "B" || termRealObj.Get("summary").(*Obj).Get("totalVisits") != 42.0 {
		t.Errorf("unexpected real termometre payload: %s", recTermReal.Body.String())
	}
}

// ---------------------------------------------------------------- hPlan & geocodeEndpoint offline tests

func TestGeocodeEndpointBranchesOffline(t *testing.T) {
	const photonKey = "photon:photon.komoot.io"
	t.Cleanup(func() { upstreamGuard.recordSuccess(photonKey) })
	upstreamGuard.recordSuccess(photonKey)
	resetStreetGeocoder(t, streetGeocoder)

	// Nominatim httptest server for Catalonia-wide fallback.
	nomHits := 0
	nomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nomHits++
		q := r.URL.Query().Get("q")
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(q, "Girona") {
			_, _ = w.Write([]byte(`[{"lat":"41.9794","lon":"2.8214","name":"Estació de Girona","display_name":"Estació de Girona, Girona","address":{"city":"Girona"}}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer nomSrv.Close()
	resetGeocodeState(t, nomSrv.URL)

	// Stub Photon transport for Catalonia-wide street search.
	stubDefaultTransport(t, func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query().Get("q")
		body := `{"features":[]}`
		if strings.Contains(q, "La Riera") {
			body = `{"features":[{"properties":{"name":"La Riera","city":"Mataró","osm_id":777},"geometry":{"coordinates":[2.4445,41.5390]}}]}`
		} else if strings.Contains(q, "Balmes") {
			body = `{"features":[
				{"properties":{"name":"Carrer de Balmes","city":"Barcelona","osm_id":778},"geometry":{"coordinates":[2.1598,41.3912]}},
				{"properties":{"name":"Carrer de Balmes","city":"Mataró","osm_id":779},"geometry":{"coordinates":[2.4446,41.5390]}}
			]}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(body)),
		}, nil
	})

	s := newOfflineAPITestServer(t, nil)

	// 1. Non-string and all-digits pass through unchanged.
	objIn := O("lat", 41.54, "lon", 2.44)
	if got := s.geocodeEndpoint(context.Background(), objIn); got != objIn {
		t.Fatalf("non-string geocodeEndpoint = %v, want passthrough", got)
	}
	if got := s.geocodeEndpoint(context.Background(), "1042"); got != "1042" {
		t.Fatalf("all-digits geocodeEndpoint = %v, want \"1042\"", got)
	}

	// 2. Canonical Mataró stop name resolution via resolveStopName.
	s.w.mu.Lock()
	var sampleStopName string
	for _, st := range s.allStops() {
		if n := jsString(st.Get("name")); n != "" {
			sampleStopName = n
			break
		}
	}
	s.w.mu.Unlock()
	if sampleStopName == "" {
		t.Fatal("expected at least one stop name in Mataró tracker")
	}
	s.w.mu.Lock()
	gotCanonical := s.geocodeEndpoint(context.Background(), strings.ToLower(sampleStopName))
	s.w.mu.Unlock()
	if gotCanonical != sampleStopName {
		t.Fatalf("canonical stop resolution = %v, want %q", gotCanonical, sampleStopName)
	}

	// 3. Local Mataró street search hit via stubbed Photon transport.
	s.w.mu.Lock()
	gotStreet := s.geocodeEndpoint(context.Background(), "La Riera 55")
	s.w.mu.Unlock()
	streetObj, ok := gotStreet.(*Obj)
	if !ok || streetObj.Str("name") != "La Riera" || streetObj.Num("lat") == 0 {
		t.Fatalf("street geocodeEndpoint = %v, want *Obj for La Riera", gotStreet)
	}

	// 3b. Catalonia query with explicit city outside Mataró resolves to Barcelona even when Mataró shares the name.
	s.w.mu.Lock()
	gotBcn := s.geocodeEndpoint(context.Background(), "Carrer de Balmes, Barcelona")
	s.w.mu.Unlock()
	bcnObj, ok := gotBcn.(*Obj)
	if !ok || bcnObj.Str("name") != "Carrer de Balmes" || bcnObj.Num("lat") != 41.3912 || bcnObj.Num("lon") != 2.1598 {
		t.Fatalf("Barcelona geocodeEndpoint = %v, want Barcelona coords (41.3912, 2.1598)", gotBcn)
	}

	// 4. Catalonia-wide Nominatim fallback (with nil baseCtx to cover nil-ctx guard), including when Photon is in cooldown.
	upstreamGuard.recordResponse(photonKey, &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{}}, upstreamBackoffConfig{
		Base: time.Minute, Min: time.Minute, Max: time.Minute,
	})
	s.w.mu.Lock()
	gotCat := s.geocodeEndpoint(nil, "Estació de Girona")
	s.w.mu.Unlock()
	catObj, ok := gotCat.(*Obj)
	if !ok || catObj.Str("name") != "Estació de Girona" || catObj.Num("lat") != 41.9794 {
		t.Fatalf("Catalonia fallback = %v, want Estació de Girona *Obj", gotCat)
	}
	if nomHits == 0 {
		t.Fatal("expected Nominatim httptest server to be called")
	}
	upstreamGuard.recordSuccess(photonKey)

	// 5. Unresolved query falls back to returning original string.
	s.w.mu.Lock()
	gotUnresolved := s.geocodeEndpoint(context.Background(), "LlocInexistentXYZ")
	s.w.mu.Unlock()
	if gotUnresolved != "LlocInexistentXYZ" {
		t.Fatalf("unresolved geocodeEndpoint = %v, want original string", gotUnresolved)
	}
}

func TestHSearchStopsCataloniaStreetsAndFallbackDedupOffline(t *testing.T) {
	const photonKey = "photon:photon.komoot.io"
	t.Cleanup(func() { upstreamGuard.recordSuccess(photonKey) })
	upstreamGuard.recordSuccess(photonKey)
	resetStreetGeocoder(t, streetGeocoder)

	nomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "Balmes"):
			// Return one hit ~15m from the Photon hit (must be deduplicated) and one distinct Barcelona hit.
			_, _ = w.Write([]byte(`[
				{"lat":"41.3913","lon":"2.1598","name":"Carrer de Balmes","display_name":"Carrer de Balmes, Barcelona","address":{"city":"Barcelona"}},
				{"lat":"41.3960","lon":"2.1550","name":"Carrer de Balmes Alt","display_name":"Carrer de Balmes Alt, Barcelona","address":{"city":"Barcelona"}}
			]`))
		case strings.Contains(q, "Girona"):
			_, _ = w.Write([]byte(`[
				{"lat":"41.9794","lon":"2.8214","name":"Plaça de la Independència","display_name":"Plaça de la Independència, Girona","address":{"city":"Girona"}}
			]`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer nomSrv.Close()
	resetGeocodeState(t, nomSrv.URL)

	stubDefaultTransport(t, func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query().Get("q")
		body := `{"features":[]}`
		switch {
		case strings.Contains(q, "Balmes"):
			// Single Photon hit (< 2) triggers Nominatim supplementation + proximity dedup.
			body = `{"features":[{"properties":{"name":"Carrer de Balmes","city":"Barcelona","osm_id":801},"geometry":{"coordinates":[2.1598,41.3912]}}]}`
		case strings.Contains(q, "La Riera"):
			body = `{"features":[
				{"properties":{"name":"La Riera","city":"Mataró","osm_id":802},"geometry":{"coordinates":[2.4445,41.5390]}},
				{"properties":{"name":"La Riera Alta","city":"Mataró","osm_id":803},"geometry":{"coordinates":[2.4446,41.5400]}}
			]}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	s := newOfflineAPITestServer(t, nil)

	type streetResp struct {
		Name        string         `json:"name"`
		CityName    string         `json:"cityName"`
		Subtitle    string         `json:"subtitle"`
		Lat         float64        `json:"lat"`
		Lon         float64        `json:"lon"`
		NearestStop map[string]any `json:"nearestStop"`
	}
	type searchResp struct {
		Success bool         `json:"success"`
		Streets []streetResp `json:"streets"`
	}

	// 1. Catalonia address outside Mataró: accurate Barcelona subtitle, no bogus nearestStop,
	// and Nominatim duplicate within 120m is deduplicated while distinct hit is appended.
	recBcn := serveReq(s, http.MethodGet, "/api/search/stops?q="+url.QueryEscape("Carrer de Balmes, Barcelona"), nil)
	if recBcn.Code != http.StatusOK {
		t.Fatalf("Barcelona /api/search/stops status = %d, want 200", recBcn.Code)
	}
	var bcnData searchResp
	if err := json.Unmarshal(recBcn.Body.Bytes(), &bcnData); err != nil {
		t.Fatalf("unmarshal Barcelona response: %v", err)
	}
	if len(bcnData.Streets) != 2 {
		t.Fatalf("expected 2 deduplicated Barcelona streets, got %d: %+v", len(bcnData.Streets), bcnData.Streets)
	}
	if bcnData.Streets[0].Name != "Carrer de Balmes" || bcnData.Streets[0].Subtitle != "Carrer • Barcelona" || bcnData.Streets[0].NearestStop != nil {
		t.Fatalf("unexpected Barcelona street[0]: %+v", bcnData.Streets[0])
	}
	if bcnData.Streets[1].Name != "Carrer de Balmes Alt" || bcnData.Streets[1].CityName != "Barcelona" {
		t.Fatalf("unexpected deduplicated Nominatim street[1]: %+v", bcnData.Streets[1])
	}

	// 2. Mataró street near a Mataró bus stop keeps nearestStop walking metadata.
	recMat := serveReq(s, http.MethodGet, "/api/search/stops?q="+url.QueryEscape("La Riera"), nil)
	if recMat.Code != http.StatusOK {
		t.Fatalf("Mataró /api/search/stops status = %d, want 200", recMat.Code)
	}
	var matData searchResp
	if err := json.Unmarshal(recMat.Body.Bytes(), &matData); err != nil {
		t.Fatalf("unmarshal Mataró response: %v", err)
	}
	if len(matData.Streets) < 1 || matData.Streets[0].NearestStop == nil || !strings.Contains(matData.Streets[0].Subtitle, "min a peu") {
		t.Fatalf("expected Mataró street with nearestStop walking subtitle, got %+v", matData.Streets)
	}

	// 3. When Photon is in cooldown, /api/search/stops falls back to Nominatim and resolves Catalonia addresses.
	geocodeMu.Lock()
	geocodeNext = time.Time{}
	geocodeMu.Unlock()
	upstreamGuard.recordResponse(photonKey, &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{}}, upstreamBackoffConfig{
		Base: time.Minute, Min: time.Minute, Max: time.Minute,
	})
	recGir := serveReq(s, http.MethodGet, "/api/search/stops?q="+url.QueryEscape("Independència Girona"), nil)
	if recGir.Code != http.StatusOK {
		t.Fatalf("Girona cooldown fallback status = %d, want 200", recGir.Code)
	}
	var girData searchResp
	if err := json.Unmarshal(recGir.Body.Bytes(), &girData); err != nil {
		t.Fatalf("unmarshal Girona response: %v", err)
	}
	if len(girData.Streets) != 1 || girData.Streets[0].Name != "Plaça de la Independència" || girData.Streets[0].CityName != "Girona" {
		t.Fatalf("expected Girona fallback hit during Photon cooldown, got %+v", girData.Streets)
	}
}

func TestHPlanValidationLazyGraphAndRailOnlyFallbackOffline(t *testing.T) {
	const photonKey = "photon:photon.komoot.io"
	t.Cleanup(func() { upstreamGuard.recordSuccess(photonKey) })
	upstreamGuard.recordSuccess(photonKey)
	resetStreetGeocoder(t, streetGeocoder)

	// Empty Nominatim + Photon stubs so no live network call can happen.
	nomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer nomSrv.Close()
	resetGeocodeState(t, nomSrv.URL)

	stubDefaultTransport(t, func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"features":[]}`)),
		}, nil
	})

	railStubFound := false
	s := newOfflineAPITestServer(t, func(op string, args any, timeoutMs float64) (any, error) {
		if op == "planRail" {
			return O("itineraries", []any{}, "originFound", railStubFound, "destFound", railStubFound), nil
		}
		return O("itineraries", []any{}), nil
	})

	// 1. Validation failures -> HTTP 400.
	badQueries := []struct {
		name  string
		query string
	}{
		{"invalid_preference", "from=A&to=B&preference=teleport"},
		{"empty_walking_speed", "from=A&to=B&walkingSpeed="},
		{"out_of_range_walking_speed", "from=A&to=B&walkingSpeed=500"},
		{"mismatched_from_lat_only", "from=A&to=B&fromLat=41.54"},
		{"mismatched_to_lon_only", "from=A&to=B&toLon=2.44"},
		{"invalid_departure_date", "from=A&to=B&departureDate=2026-99-99"},
		{"invalid_departure_time", "from=A&to=B&departureTime=99:99"},
		{"missing_from", "to=B"},
		{"missing_to", "from=A"},
	}
	for _, tc := range badQueries {
		t.Run(tc.name, func(t *testing.T) {
			rec := serveReq(s, http.MethodGet, "/api/plan?"+tc.query, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s: status = %d, want 400; body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// 2. Lazy graph initialization in attachMataroCoords + Mataró stop name resolution.
	s.w.mu.Lock()
	if s.router == nil {
		s.router = newTransitRouter(s.w.tracker)
	}
	var stopName string
	for _, st := range s.allStops() {
		if n := jsString(st.Get("name")); n != "" {
			stopName = n
			break
		}
	}
	s.router.isBuilt = false
	s.w.mu.Unlock()

	recLazy := serveReq(s, http.MethodGet, "/api/plan?from="+url.QueryEscape(stopName)+"&to=EstacioInexistent&departureDate=2026-10-06&departureTime=10:00", nil)
	if recLazy.Code != http.StatusOK {
		t.Fatalf("lazy graph /api/plan status = %d, want 200; body=%s", recLazy.Code, recLazy.Body.String())
	}
	s.w.mu.Lock()
	built := s.router.isBuilt
	s.w.mu.Unlock()
	if !built {
		t.Fatal("expected hPlan attachMataroCoords to lazily build router graph")
	}

	// 3. Rail-only fallback: Mataró bus planner fails (unknown stops), but rail planner reports railEndsFound=true.
	railStubFound = true
	recRailOnly := serveReq(s, http.MethodGet, "/api/plan?from=Girona&to=Tarragona&departureDate=2026-10-06&departureTime=10:00", nil)
	if recRailOnly.Code != http.StatusOK {
		t.Fatalf("rail-only fallback status = %d, want 200; body=%s", recRailOnly.Code, recRailOnly.Body.String())
	}
	body := decodeObj(t, recRailOnly.Body.Bytes())
	if !truthy(body.Get("success")) {
		t.Fatalf("expected rail-only fallback success=true, got %s", recRailOnly.Body.String())
	}
	if !body.IsUndef("error") {
		t.Fatalf("expected rail-only fallback to clear error field, got %v", body.Get("error"))
	}
}

func TestQvStr(t *testing.T) {
	cases := []struct {
		name string
		req  *xreq
		key  string
		want string
	}{
		{name: "nil_request", req: nil, key: "q", want: ""},
		{name: "nil_query", req: &xreq{}, key: "q", want: ""},
		{name: "omitted_key", req: &xreq{query: O("other", "1")}, key: "q", want: ""},
		{name: "explicit_undefined", req: &xreq{query: O("q", Undefined)}, key: "q", want: ""},
		{name: "explicit_nil", req: &xreq{query: O("q", nil)}, key: "q", want: ""},
		{name: "empty_string", req: &xreq{query: O("q", "")}, key: "q", want: ""},
		{name: "literal_undefined_string", req: &xreq{query: O("q", "undefined")}, key: "q", want: "undefined"},
		{name: "present_string", req: &xreq{query: O("q", "Mataró")}, key: "q", want: "Mataró"},
		{name: "numeric_value", req: &xreq{query: O("q", 42.0)}, key: "q", want: "42"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := qvStr(tc.req, tc.key); got != tc.want {
				t.Errorf("qvStr(%q) = %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}
