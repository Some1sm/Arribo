package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"
)

func assertSecurityHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Content-Security-Policy"); got == "" {
		t.Error("missing Content-Security-Policy header")
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want %q", got, "nosniff")
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Errorf("Referrer-Policy = %q, want %q", got, "strict-origin-when-cross-origin")
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q, want %q", got, "DENY")
	}
}

func assertAPIHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	assertSecurityHeaders(t, rec)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "*")
	}
}

type serveHTTPRouteContract struct {
	// pattern is the exact route pattern registered in Server.buildRoutes() (or "/mcp").
	pattern string
	// aliases are any additional route patterns sharing the same handler entry.
	aliases []string
	// run executes happy-path and error-path assertions through s.ServeHTTP.
	run func(t *testing.T, s *Server, failS *Server, stopID string)
}

func newRouteMatrixServers(t *testing.T) (okServer *Server, failServer *Server, stopID string) {
	t.Helper()

	okQueryFn := func(op string, args any, timeoutMs float64) (any, error) {
		switch op {
		case "generateReport":
			return O(
				"summary", O("totalVisits", 120.0, "onTimePct", 84.5, "avgDelay", 1.8),
				"rankingMostDelayed", []any{O("lineCode", "L1", "avgDelay", 3.2, "visits", 40.0)},
				"agencyStats", []any{O("agencyId", mataroAgency.ID, "onTimePct", 84.5)},
				"termometre", O("title", "El Termòmetre del Bus (24h)", "timeframeHours", 24.0, "grade", "B", "noData", false),
			), nil
		case "getMonthlyReport":
			return O("month", "2026-10", "summary", O("totalVisits", 3200.0, "onTimePct", 82.0)), nil
		case "getDelayIncidents":
			return O("hoursAnalyzed", 168.0, "summary", O("total", 1.0), "topIncidents", []any{O("lineCode", "L1", "maxDelayMin", 9.0)}, "incidentTrips", []any{}), nil
		case "inspectDelayIncident":
			return O("found", true, "episode", O("lineCode", "L1", "maxDelayMin", 9.0), "dataQuality", O("samples", 4.0)), nil
		case "getGpsGapHotspots":
			return O("cells", []any{}, "gaps", []any{O("id", 1.0, "lineCode", "L1")}, "totals", O("gaps", 1.0)), nil
		case "getGpsGapPaths":
			return []any{O("id", 1.0, "lineCode", "L1", "coords", []any{[]any{41.539, 2.4445}})}, nil
		case "getGpsGapPasses":
			return O("stops", []any{O("name", "Pl. Santa Anna")}, "buses", []any{O("vehicleId", "2670", "passes", 3.0)}, "totals", O("passes", 3.0)), nil
		case "getOperatorReport":
			return O("hours", 24.0, "operators", []any{O("agencyId", "renfe_rodalies", "visits", 40.0)}), nil
		case "getOperatorLineReport":
			return O("agencyId", "renfe_rodalies", "line", "R1", "stations", []any{O("station", "Mataró", "avgDelay", 2.1)}), nil
		case "getRailHistory":
			return O("agencyId", "renfe_rodalies", "line", "R1", "days", []any{O("date", "2026-10-05", "onTimePct", 80.0)}), nil
		case "getNetworkReport":
			return O("hours", 24.0, "generatedAt", float64(nowMs()), "operators", []any{
				O("agencyId", "renfe_rodalies", "rankingMostDelayed", []any{O("lineCode", "R1", "avgDelay", 3.5)}),
			}), nil
		case "getLineStats":
			return O("lineId", "1", "avgDelay", 1.5, "onTimePct", 85.0), nil
		case "getGtfsFeedHealth":
			return O("feeds", []any{}), nil
		case "planRail":
			return O("itineraries", []any{}, "originFound", false, "destFound", false), nil
		default:
			return O(), nil
		}
	}

	okServer = newOfflineAPITestServer(t, okQueryFn)
	okServer.router = newTransitRouter(okServer.w.tracker)
	okServer.w.tracker.setAvisosRpcBackend(func() (*Obj, error) { return O("avisos", []any{}), nil })
	okServer.w.fr.gateway = func(op string, args *Obj) (any, error) {
		switch op {
		case "exportDelayLogsCsv":
			return O("csv", "timestamp,line,delay\n2026-10-06T10:00:00Z,L1,2\n", "total", 1.0, "totalPages", 1.0), nil
		case "exportStopVisitsCsv":
			return O("csv", "timestamp,line,stop,delay\n2026-10-06T10:00:00Z,L1,Pl. Santa Anna,1\n", "total", 1.0, "totalPages", 1.0), nil
		default:
			return O(), nil
		}
	}

	failQueryFn := func(op string, args any, timeoutMs float64) (any, error) {
		switch op {
		case "generateReport":
			return O("error", "simulated report failure"), nil
		default:
			return nil, errors.New("simulated history query failure")
		}
	}
	failServer = newOfflineAPITestServer(t, failQueryFn)
	failServer.w.tracker.setAvisosRpcBackend(func() (*Obj, error) { return O("avisos", []any{}), nil })
	failServer.w.fr.gateway = func(op string, args *Obj) (any, error) {
		return nil, errors.New("simulated csv export failure")
	}

	stopID = firstMataroStopID(t, okServer, "1")
	return okServer, failServer, stopID
}

// buildServeHTTPRouteContracts returns the authoritative ServeHTTP contract matrix
// covering every registered /api/* route (including aliases, /api/fleet/events,
// and the /api/* 404 catch-all) plus /mcp.
func buildServeHTTPRouteContracts() []serveHTTPRouteContract {
	return []serveHTTPRouteContract{
		{
			pattern: "/api/ready",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/ready", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("GET /api/ready status = %d", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("status") == nil {
					t.Errorf("GET /api/ready missing status field: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/health",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/health", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/health status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Str("status") == "" {
					t.Errorf("GET /api/health missing status: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/data-health",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/data-health", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/data-health status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/data-health success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/lines",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/lines", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/lines status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Fatalf("GET /api/lines success != true: %s", rec.Body.String())
				}
				lines := o.Arr("lines")
				if len(lines) == 0 || o.Num("count") != float64(len(lines)) {
					t.Fatalf("GET /api/lines count=%v len(lines)=%d", o.Get("count"), len(lines))
				}
				first := asObj(lines[0])
				if first == nil || first.Str("id") == "" || first.Str("code") == "" {
					t.Errorf("GET /api/lines first line missing id/code: %s", string(toJSON(first)))
				}
				if len(o.Arr("operators")) == 0 {
					t.Errorf("GET /api/lines expected non-empty operators array")
				}
				// Error path: read-only 405 on POST.
				errRec := serveReq(s, http.MethodPost, "/api/lines", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusMethodNotAllowed {
					t.Errorf("POST /api/lines status = %d, want 405", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/search/stops",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/search/stops?q=Santa", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/search/stops status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("results") == nil {
					t.Errorf("GET /api/search/stops schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/geocode",
			run: func(t *testing.T, s, _ *Server, _ string) {
				// Use local loopback httptest server for Nominatim so geocode stays strictly offline.
				nomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`[{"lat":"41.5390","lon":"2.4445","name":"Plaça Santa Anna","display_name":"Plaça Santa Anna, Mataró","address":{"city":"Mataró"}}]`))
				}))
				defer nomSrv.Close()
				resetGeocodeState(t, nomSrv.URL)
				resetStreetGeocoder(t, streetGeocoder)

				rec := serveReq(s, http.MethodGet, "/api/geocode?q=Santa+Anna", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/geocode status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Str("query") != "Santa Anna" {
					t.Fatalf("GET /api/geocode schema mismatch: %s", rec.Body.String())
				}
				results := o.Arr("results")
				if len(results) == 0 {
					t.Fatalf("GET /api/geocode expected >=1 hit, got 0")
				}
				hit := asObj(results[0])
				if hit == nil || hit.Str("name") == "" || hit.Num("lat") == 0 || hit.Num("lon") == 0 {
					t.Errorf("GET /api/geocode hit schema mismatch: %s", string(toJSON(hit)))
				}

				// Short query (<2 chars) returns empty results without dialing upstream.
				shortRec := serveReq(s, http.MethodGet, "/api/geocode?q=a", nil)
				assertAPIHeaders(t, shortRec)
				if shortRec.Code != http.StatusOK {
					t.Fatalf("GET /api/geocode?q=a status = %d, want 200", shortRec.Code)
				}
				shortObj := decodeObj(t, shortRec.Body.Bytes())
				if shortObj.Get("success") != true || len(shortObj.Arr("results")) != 0 {
					t.Errorf("GET /api/geocode?q=a expected empty results: %s", shortRec.Body.String())
				}

				// Error path: read-only 405 on POST.
				errRec := serveReq(s, http.MethodPost, "/api/geocode?q=Mataro", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusMethodNotAllowed {
					t.Errorf("POST /api/geocode status = %d, want 405", errRec.Code)
				}
				errObj := decodeObj(t, errRec.Body.Bytes())
				if errObj.Get("success") != false || errObj.Str("error") == "" {
					t.Errorf("POST /api/geocode error schema mismatch: %s", errRec.Body.String())
				}
			},
		},
		{
			pattern: "/api/network/vehicles",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/network/vehicles", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/network/vehicles status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("vehicles") == nil {
					t.Errorf("GET /api/network/vehicles schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/network/bus-routes",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/network/bus-routes", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/network/bus-routes status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("routes") == nil {
					t.Errorf("GET /api/network/bus-routes schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/network/rail-routes",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/network/rail-routes", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/network/rail-routes status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("routes") == nil {
					t.Errorf("GET /api/network/rail-routes schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/rail/alerts",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/rail/alerts?agency=renfe_rodalies&line=R1", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/rail/alerts status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("count") == nil || o.Get("alerts") == nil {
					t.Errorf("GET /api/rail/alerts schema mismatch: %s", rec.Body.String())
				}

				// Error path: read-only 405 on POST.
				errRec := serveReq(s, http.MethodPost, "/api/rail/alerts", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusMethodNotAllowed {
					t.Errorf("POST /api/rail/alerts status = %d, want 405", errRec.Code)
				}
				errObj := decodeObj(t, errRec.Body.Bytes())
				if errObj.Get("success") != false || errObj.Str("error") == "" {
					t.Errorf("POST /api/rail/alerts error schema mismatch: %s", errRec.Body.String())
				}
			},
		},
		{
			pattern: "/api/fgc/ridership",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/fgc/ridership?limit=5", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/fgc/ridership status = %d, want 200", rec.Code)
				}
				if got := rec.Header().Get("Cache-Control"); got != "public, max-age=3600" {
					t.Errorf("GET /api/fgc/ridership Cache-Control = %q, want public, max-age=3600", got)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Str("source") != "dadesobertes.fgc.cat" || o.Get("count") == nil || o.Get("stations") == nil {
					t.Errorf("GET /api/fgc/ridership schema mismatch: %s", rec.Body.String())
				}

				// Invalid limit falls back cleanly; POST returns 405 error path.
				badLimitRec := serveReq(s, http.MethodGet, "/api/fgc/ridership?limit=-9", nil)
				assertAPIHeaders(t, badLimitRec)
				if badLimitRec.Code != http.StatusOK {
					t.Errorf("GET /api/fgc/ridership?limit=-9 status = %d, want 200", badLimitRec.Code)
				}
				errRec := serveReq(s, http.MethodPost, "/api/fgc/ridership", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusMethodNotAllowed {
					t.Errorf("POST /api/fgc/ridership status = %d, want 405", errRec.Code)
				}
				errObj := decodeObj(t, errRec.Body.Bytes())
				if errObj.Get("success") != false || errObj.Str("error") == "" {
					t.Errorf("POST /api/fgc/ridership error schema mismatch: %s", errRec.Body.String())
				}
			},
		},
		{
			pattern: "/api/fgc/accessibility",
			run: func(t *testing.T, s, _ *Server, _ string) {
				// Seed cache for deterministic offline happy-path without hitting dadesobertes.fgc.cat.
				const cacheKey = "PLAÇA CATALUNYA->SARRIÀ"
				fgcAccessMu.Lock()
				prev, hadPrev := fgcAccessCache[cacheKey]
				fgcAccessCache[cacheKey] = fgcAccessEntry{
					instruction: "Ascensor disponible a l'andana",
					line:        "S1",
					found:       true,
					at:          time.Now(),
					ttl:         time.Hour,
				}
				fgcAccessMu.Unlock()
				t.Cleanup(func() {
					fgcAccessMu.Lock()
					if hadPrev {
						fgcAccessCache[cacheKey] = prev
					} else {
						delete(fgcAccessCache, cacheKey)
					}
					fgcAccessMu.Unlock()
				})

				rec := serveReq(s, http.MethodGet, "/api/fgc/accessibility?from=Pla%C3%A7a+Catalunya&to=Sarri%C3%A0", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/fgc/accessibility status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("found") != true || o.Str("line") != "S1" || o.Str("source") != "dadesobertes.fgc.cat" {
					t.Errorf("GET /api/fgc/accessibility schema mismatch: %s", rec.Body.String())
				}

				// Error path 1: missing from/to -> 400.
				missRec := serveReq(s, http.MethodGet, "/api/fgc/accessibility", nil)
				assertAPIHeaders(t, missRec)
				if missRec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/fgc/accessibility (missing params) status = %d, want 400", missRec.Code)
				}
				missObj := decodeObj(t, missRec.Body.Bytes())
				if missObj.Get("success") != false || missObj.Str("error") == "" {
					t.Errorf("GET /api/fgc/accessibility error schema mismatch: %s", missRec.Body.String())
				}

				// Error path 2: invalid station name -> 400.
				badRec := serveReq(s, http.MethodGet, "/api/fgc/accessibility?from=A%3BDROP&to=B", nil)
				assertAPIHeaders(t, badRec)
				if badRec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/fgc/accessibility (invalid station) status = %d, want 400", badRec.Code)
				}
			},
		},
		{
			pattern: "/api/line/:lineId",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/line/1", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/line/1 status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/line/1 success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/line/:lineId/target-eta",
			run: func(t *testing.T, s, _ *Server, stopID string) {
				rec := serveReq(s, http.MethodGet, "/api/line/1/target-eta?stopId="+stopID, nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/line/1/target-eta status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/line/1/target-eta success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/line/:lineId/vehicles",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/line/1/vehicles", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/line/1/vehicles status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("vehicles") == nil {
					t.Errorf("GET /api/line/1/vehicles schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/line/:lineId/stop/:stopId/departures",
			run: func(t *testing.T, s, _ *Server, stopID string) {
				rec := serveReq(s, http.MethodGet, "/api/line/1/stop/"+stopID+"/departures", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/line/1/stop/%s/departures status = %d, want 200", stopID, rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("departures") == nil {
					t.Errorf("GET /api/line/1/stop/%s/departures schema mismatch: %s", stopID, rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/mataro/lines",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/mataro/lines", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/mataro/lines status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Fatalf("GET /api/mataro/lines success != true: %s", rec.Body.String())
				}
				lines := o.Arr("lines")
				if len(lines) != 8 {
					t.Fatalf("GET /api/mataro/lines len = %d, want 8", len(lines))
				}
				first := asObj(lines[0])
				if first == nil || first.Str("id") == "" || first.Str("name") == "" {
					t.Errorf("GET /api/mataro/lines first item missing id/name: %s", string(toJSON(first)))
				}
				// Error path: read-only 405 on POST.
				errRec := serveReq(s, http.MethodPost, "/api/mataro/lines", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusMethodNotAllowed {
					t.Errorf("POST /api/mataro/lines status = %d, want 405", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/mataro/line/:lineId",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/mataro/line/1", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/mataro/line/1 status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/mataro/line/1 success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/mataro/target-eta",
			run: func(t *testing.T, s, _ *Server, stopID string) {
				rec := serveReq(s, http.MethodGet, "/api/mataro/target-eta?line=1&stopId="+stopID, nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/mataro/target-eta status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/mataro/target-eta success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/mataro/stop/:stopId/departures",
			run: func(t *testing.T, s, _ *Server, stopID string) {
				rec := serveReq(s, http.MethodGet, "/api/mataro/stop/"+stopID+"/departures", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/mataro/stop/%s/departures status = %d, want 200", stopID, rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/mataro/stop/%s/departures success != true: %s", stopID, rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/mataro/stops/departures",
			run: func(t *testing.T, s, _ *Server, stopID string) {
				rec := serveReq(s, http.MethodGet, "/api/mataro/stops/departures?stopIds="+stopID, nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/mataro/stops/departures status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/mataro/stops/departures success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/mataro/stops/nearby",
			aliases: []string{"/api/mataro/nearby", "/api/stops/nearby"},
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/mataro/stops/nearby?lat=41.5390&lon=2.4445", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/mataro/stops/nearby status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("stops") == nil {
					t.Errorf("GET /api/mataro/stops/nearby schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/hub/connections",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/hub/connections?lat=41.5390&lon=2.4445&radius=250", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/hub/connections status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("connections") == nil || o.Get("count") == nil {
					t.Errorf("GET /api/hub/connections schema mismatch: %s", rec.Body.String())
				}

				// Error path: invalid lat/lon -> 400.
				badRec := serveReq(s, http.MethodGet, "/api/hub/connections?lat=999&lon=2.4", nil)
				assertAPIHeaders(t, badRec)
				if badRec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/hub/connections (invalid lat) status = %d, want 400", badRec.Code)
				}
				badObj := decodeObj(t, badRec.Body.Bytes())
				if badObj.Get("success") != false || badObj.Str("error") == "" {
					t.Errorf("GET /api/hub/connections error schema mismatch: %s", badRec.Body.String())
				}
			},
		},
		{
			// Of a stop with a page, the board; the data is checked in pages_test.go.
			pattern: "/api/stop/:a/:b",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/stop/enlloc/cap-parada", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusNotFound {
					t.Fatalf("GET /api/stop/:a/:b of no stop: status = %d, want 404", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != false || o.Str("error") == "" {
					t.Errorf("GET /api/stop/:a/:b schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/mataro/plan",
			aliases: []string{"/api/plan"},
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/plan?from=Origin&to=Dest&fromLat=41.5390&fromLon=2.4445&toLat=41.5525&toLon=2.4310", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/plan status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/plan success != true: %s", rec.Body.String())
				}
				// Error path: missing destination -> 400.
				badRec := serveReq(s, http.MethodGet, "/api/plan?from=A", nil)
				assertAPIHeaders(t, badRec)
				if badRec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/plan (missing to) status = %d, want 400", badRec.Code)
				}
			},
		},
		{
			pattern: "/api/plan/live",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, tripParam("a", "b", 5), nil)
				assertAPIHeaders(t, rec)
				if o := decodeObj(t, rec.Body.Bytes()); rec.Code != http.StatusOK || o.Get("success") != true {
					t.Errorf("GET /api/plan/live: %d %s", rec.Code, rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/mataro/line/:lineId/traffic",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/mataro/line/1/traffic", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/mataro/line/1/traffic status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/mataro/line/1/traffic success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/disruptions",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/disruptions", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/disruptions status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/disruptions success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/vehicles",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/vehicles", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/vehicles status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("vehicles") == nil {
					t.Errorf("GET /api/vehicles schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/fleet/live",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/fleet/live", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/fleet/live status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/fleet/live success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/trains",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/trains", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/trains status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("trains") == nil {
					t.Errorf("GET /api/trains schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/vehicle/:vehicleId/trail",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/vehicle/2670/trail", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/vehicle/2670/trail status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("trail") == nil {
					t.Errorf("GET /api/vehicle/2670/trail schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/line/:lineId/stats",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/line/1/stats", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/line/1/stats status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/line/1/stats success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/line/:lineId/schedule",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/line/1/schedule", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/line/1/schedule status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/line/1/schedule success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/analytics/journalism",
			aliases: []string{"/api/retards/journalism"},
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/journalism?hours=24", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/journalism status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.ObjAt("report") == nil || o.ObjAt("report").ObjAt("summary") == nil {
					t.Errorf("GET /api/analytics/journalism schema mismatch: %s", rec.Body.String())
				}

				// Alias path also works through ServeHTTP.
				aliasRec := serveReq(s, http.MethodGet, "/api/retards/journalism?hours=24", nil)
				assertAPIHeaders(t, aliasRec)
				if aliasRec.Code != http.StatusOK {
					t.Errorf("GET /api/retards/journalism status = %d, want 200", aliasRec.Code)
				}

				// Error path: report containing error -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/journalism?hours=24", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/journalism (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/report/monthly",
			aliases: []string{"/api/retards/report/monthly"},
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/report/monthly?month=2026-10", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/report/monthly status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				if got := rec.Header().Get("X-Cache"); got != "MISS" {
					t.Errorf("first GET /api/analytics/report/monthly X-Cache = %q, want MISS", got)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Str("month") != "2026-10" || o.ObjAt("summary") == nil {
					t.Errorf("GET /api/analytics/report/monthly schema mismatch: %s", rec.Body.String())
				}

				// Second call hits monthly cache.
				hitRec := serveReq(s, http.MethodGet, "/api/retards/report/monthly?month=2026-10", nil)
				assertAPIHeaders(t, hitRec)
				if hitRec.Code != http.StatusOK || hitRec.Header().Get("X-Cache") != "HIT" {
					t.Errorf("cached GET /api/retards/report/monthly code=%d X-Cache=%q, want 200 HIT", hitRec.Code, hitRec.Header().Get("X-Cache"))
				}

				// Error path: query failure -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/report/monthly?month=2026-10", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/report/monthly (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/export/csv",
			aliases: []string{"/api/retards/export/csv"},
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/export/csv?hours=48&page=1", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/export/csv status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
					t.Errorf("Content-Type = %q, want text/csv", ct)
				}
				if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "transit_delays_") {
					t.Errorf("Content-Disposition = %q, want transit_delays_", cd)
				}
				if rec.Header().Get("X-Total-Rows") != "1" || rec.Header().Get("X-Page") != "1" || rec.Header().Get("X-Pages") != "1" {
					t.Errorf("unexpected CSV pagination headers: rows=%q page=%q pages=%q",
						rec.Header().Get("X-Total-Rows"), rec.Header().Get("X-Page"), rec.Header().Get("X-Pages"))
				}
				if !strings.Contains(rec.Body.String(), "timestamp,line,delay") {
					t.Errorf("unexpected CSV body: %q", rec.Body.String())
				}

				// Error path: gateway failure -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/export/csv?hours=48&page=1", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/export/csv (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/export/visits.csv",
			aliases: []string{"/api/retards/export/visits.csv"},
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/export/visits.csv?hours=48&page=1", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/export/visits.csv status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
					t.Errorf("Content-Type = %q, want text/csv", ct)
				}
				if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "transit_stop_visits_") {
					t.Errorf("Content-Disposition = %q, want transit_stop_visits_", cd)
				}
				if !strings.Contains(rec.Body.String(), "timestamp,line,stop,delay") {
					t.Errorf("unexpected visits CSV body: %q", rec.Body.String())
				}

				// Error path: gateway failure -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/export/visits.csv?hours=48&page=1", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/export/visits.csv (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/retards/ranking",
			aliases: []string{"/api/analytics/ranking"},
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/retards/ranking", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/retards/ranking status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Str("timeframe") != "24h" || o.Num("timeframeHours") != 24 ||
					len(o.Arr("ranking")) == 0 || len(o.Arr("rankingMostDelayed")) == 0 || len(o.Arr("agencyStats")) == 0 {
					t.Errorf("GET /api/retards/ranking schema mismatch: %s", rec.Body.String())
				}

				// Error path: report with error field -> 500 with fallback schema arrays.
				errRec := serveReq(failS, http.MethodGet, "/api/retards/ranking", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Fatalf("GET /api/retards/ranking (error) status = %d, want 500", errRec.Code)
				}
				errObj := decodeObj(t, errRec.Body.Bytes())
				if errObj.Get("success") != false || errObj.Get("ranking") == nil || errObj.Get("agencyStats") == nil {
					t.Errorf("GET /api/retards/ranking error schema mismatch: %s", errRec.Body.String())
				}
			},
		},
		{
			pattern: "/api/analytics/termometre",
			aliases: []string{"/api/retards/termometre"},
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/termometre?hours=24", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/termometre status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.ObjAt("termometre") == nil {
					t.Errorf("GET /api/analytics/termometre schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/analytics/incidents",
			aliases: []string{"/api/retards/incidents"},
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/incidents?hours=168&limit=10", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/incidents status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				if rec.Header().Get("X-Cache") == "" {
					t.Errorf("GET /api/analytics/incidents missing X-Cache header")
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("topIncidents") == nil {
					t.Errorf("GET /api/analytics/incidents schema mismatch: %s", rec.Body.String())
				}

				// Error path 1: unknown line -> 400.
				badRec := serveReq(s, http.MethodGet, "/api/analytics/incidents?line=INVALID99", nil)
				assertAPIHeaders(t, badRec)
				if badRec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/analytics/incidents?line=INVALID99 status = %d, want 400", badRec.Code)
				}

				// Error path 2: history query failure -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/incidents?hours=168", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/incidents (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/line/:lineId/incidents",
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/line/L1/incidents?hours=168", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/line/L1/incidents status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("topIncidents") == nil {
					t.Errorf("GET /api/analytics/line/L1/incidents schema mismatch: %s", rec.Body.String())
				}

				// Error path: invalid line param -> 400.
				badRec := serveReq(s, http.MethodGet, "/api/analytics/line/BADLINE/incidents", nil)
				assertAPIHeaders(t, badRec)
				if badRec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/analytics/line/BADLINE/incidents status = %d, want 400", badRec.Code)
				}

				// Error path: history query error -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/line/L1/incidents", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/line/L1/incidents (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/incidents/inspect",
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/incidents/inspect?line=L1&windowMins=60", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/incidents/inspect status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("found") != true || o.ObjAt("episode") == nil {
					t.Errorf("GET /api/analytics/incidents/inspect schema mismatch: %s", rec.Body.String())
				}

				// Error path 1: invalid line -> 400.
				badRec := serveReq(s, http.MethodGet, "/api/analytics/incidents/inspect?line=INVALID99", nil)
				assertAPIHeaders(t, badRec)
				if badRec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/analytics/incidents/inspect?line=INVALID99 status = %d, want 400", badRec.Code)
				}

				// Error path 2: query error -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/incidents/inspect?line=L1", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/incidents/inspect (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/gps-gaps",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/gps-gaps?days=7", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/gps-gaps status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("gaps") == nil {
					t.Errorf("GET /api/analytics/gps-gaps schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/analytics/operators",
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/operators?hours=24&trendDays=7", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/operators status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				if rec.Header().Get("X-Cache") == "" {
					t.Errorf("GET /api/analytics/operators missing X-Cache header")
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || len(o.Arr("operators")) == 0 {
					t.Errorf("GET /api/analytics/operators schema mismatch: %s", rec.Body.String())
				}

				// Error path: query failure -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/operators?hours=24", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/operators (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/operators/line",
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/operators/line?agency=renfe_rodalies&line=R1&hours=24", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/operators/line status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Str("name") == "" || o.Str("stationOrder") == "" {
					t.Errorf("GET /api/analytics/operators/line schema mismatch: %s", rec.Body.String())
				}

				// Error path 1: unknown operator/missing line -> 400.
				badRec := serveReq(s, http.MethodGet, "/api/analytics/operators/line?agency=unknown_op", nil)
				assertAPIHeaders(t, badRec)
				if badRec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/analytics/operators/line (invalid) status = %d, want 400", badRec.Code)
				}

				// Error path 2: query failure -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/operators/line?agency=renfe_rodalies&line=R1", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/operators/line (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/compare",
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/compare?lines=renfe_rodalies:R1", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/compare status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				if o := decodeObj(t, rec.Body.Bytes()); o.Get("success") != true || len(objList(o.Get("lines"))) != 1 {
					t.Errorf("GET /api/analytics/compare schema mismatch: %s", rec.Body.String())
				}
				if rec := serveReq(s, http.MethodGet, "/api/analytics/compare?lines=unknown_op:1", nil); rec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/analytics/compare (invalid) status = %d, want 400", rec.Code)
				}
				if rec := serveReq(failS, http.MethodGet, "/api/analytics/compare?lines=renfe_rodalies:R1", nil); rec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/compare (error) status = %d, want 500", rec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/since",
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/since", nil)
				assertAPIHeaders(t, rec)
				o := decodeObj(t, rec.Body.Bytes())
				if _, ok := o.Get("delays").(*Obj); rec.Code != http.StatusOK || o.Get("success") != true || !ok {
					t.Errorf("GET /api/analytics/since = %d: %s", rec.Code, rec.Body.String())
				}
				if rec := serveReq(failS, http.MethodGet, "/api/analytics/since", nil); rec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/since (error) status = %d, want 500", rec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/arrivals",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/arrivals", nil)
				assertAPIHeaders(t, rec)
				o := decodeObj(t, rec.Body.Bytes())
				if _, ok := o.Get("operators").([]any); rec.Code != http.StatusOK || o.Get("success") != true || !ok {
					t.Errorf("GET /api/analytics/arrivals = %d: %s", rec.Code, rec.Body.String())
				}
				if rec := serveReq(s, http.MethodGet, "/api/analytics/arrivals?agency=unknown_op", nil); rec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/analytics/arrivals (invalid) status = %d, want 400", rec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/speeds",
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/speeds?agency=girona&line=L1", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/speeds status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				if o := decodeObj(t, rec.Body.Bytes()); o.Get("success") != true || o.Get("basis") != nil {
					t.Errorf("GET /api/analytics/speeds schema mismatch: %s", rec.Body.String())
				}
				if rec := serveReq(s, http.MethodGet, "/api/analytics/speeds?agency=unknown_op&line=1", nil); rec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/analytics/speeds (invalid) status = %d, want 400", rec.Code)
				}
				if rec := serveReq(failS, http.MethodGet, "/api/analytics/speeds?agency=mataro&line=L1", nil); rec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/speeds (error) status = %d, want 500", rec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/operators/history",
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/operators/history?agency=renfe_rodalies&line=R1&days=30", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/operators/history status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Str("name") == "" || o.Get("days") == nil {
					t.Errorf("GET /api/analytics/operators/history schema mismatch: %s", rec.Body.String())
				}

				// Error path 1: unknown operator -> 400.
				badRec := serveReq(s, http.MethodGet, "/api/analytics/operators/history?agency=unknown_op", nil)
				assertAPIHeaders(t, badRec)
				if badRec.Code != http.StatusBadRequest {
					t.Errorf("GET /api/analytics/operators/history (invalid) status = %d, want 400", badRec.Code)
				}

				// Error path 2: query failure -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/operators/history?agency=renfe_rodalies&line=R1", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/operators/history (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/analytics/network",
			run: func(t *testing.T, s, failS *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/analytics/network?hours=24", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/network status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				if rec.Header().Get("X-Cache") != "MISS" {
					t.Errorf("GET /api/analytics/network X-Cache = %q, want MISS", rec.Header().Get("X-Cache"))
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || len(o.Arr("operators")) == 0 {
					t.Errorf("GET /api/analytics/network schema mismatch: %s", rec.Body.String())
				}

				// Error path: query failure -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/network?hours=24", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Errorf("GET /api/analytics/network (error) status = %d, want 500", errRec.Code)
				}
			},
		},
		{
			pattern: "/api/moventis",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/moventis", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/moventis status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || o.Get("lines") == nil || o.Get("vehicles") == nil {
					t.Errorf("GET /api/moventis schema mismatch: %s", rec.Body.String())
				}

				// Summary-only mode (?includeVehicles=false) returns counts.
				sumRec := serveReq(s, http.MethodGet, "/api/moventis?includeVehicles=false&bbox=invalid", nil)
				assertAPIHeaders(t, sumRec)
				if sumRec.Code != http.StatusOK {
					t.Fatalf("GET /api/moventis?includeVehicles=false status = %d, want 200", sumRec.Code)
				}
				sumObj := decodeObj(t, sumRec.Body.Bytes())
				if sumObj.Get("success") != true || sumObj.Get("vehicleCount") == nil || sumObj.ObjAt("vehicleCountsByLine") == nil {
					t.Errorf("GET /api/moventis?includeVehicles=false schema mismatch: %s", sumRec.Body.String())
				}

				// Error path: read-only 405 on POST.
				errRec := serveReq(s, http.MethodPost, "/api/moventis", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusMethodNotAllowed {
					t.Errorf("POST /api/moventis status = %d, want 405", errRec.Code)
				}
				errObj := decodeObj(t, errRec.Body.Bytes())
				if errObj.Get("success") != false || errObj.Str("error") == "" {
					t.Errorf("POST /api/moventis error schema mismatch: %s", errRec.Body.String())
				}
			},
		},
		{
			pattern: "/api/analytics/gps-gaps/paths",
			run: func(t *testing.T, s, failS *Server, _ string) {
				// Empty ids returns empty paths cleanly.
				emptyRec := serveReq(s, http.MethodGet, "/api/analytics/gps-gaps/paths", nil)
				assertAPIHeaders(t, emptyRec)
				if emptyRec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/gps-gaps/paths (empty) status = %d, want 200", emptyRec.Code)
				}
				emptyObj := decodeObj(t, emptyRec.Body.Bytes())
				if emptyObj.Get("success") != true || len(emptyObj.Arr("paths")) != 0 {
					t.Errorf("GET /api/analytics/gps-gaps/paths (empty) schema mismatch: %s", emptyRec.Body.String())
				}

				// Valid ids returns paths with X-Cache: MISS.
				rec := serveReq(s, http.MethodGet, "/api/analytics/gps-gaps/paths?ids=1,2", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK || rec.Header().Get("X-Cache") != "MISS" {
					t.Fatalf("GET /api/analytics/gps-gaps/paths?ids=1,2 code=%d X-Cache=%q", rec.Code, rec.Header().Get("X-Cache"))
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || len(o.Arr("paths")) != 1 {
					t.Errorf("GET /api/analytics/gps-gaps/paths?ids=1,2 schema mismatch: %s", rec.Body.String())
				}

				// Error path: query failure -> 500 with fallback paths array.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/gps-gaps/paths?ids=1", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Fatalf("GET /api/analytics/gps-gaps/paths (error) status = %d, want 500", errRec.Code)
				}
				errObj := decodeObj(t, errRec.Body.Bytes())
				if errObj.Get("success") != false || errObj.Get("paths") == nil {
					t.Errorf("GET /api/analytics/gps-gaps/paths error schema mismatch: %s", errRec.Body.String())
				}
			},
		},
		{
			pattern: "/api/analytics/gps-gaps/passes",
			run: func(t *testing.T, s, failS *Server, _ string) {
				// Empty ids returns empty stops/buses cleanly.
				emptyRec := serveReq(s, http.MethodGet, "/api/analytics/gps-gaps/passes", nil)
				assertAPIHeaders(t, emptyRec)
				if emptyRec.Code != http.StatusOK {
					t.Fatalf("GET /api/analytics/gps-gaps/passes (empty) status = %d, want 200", emptyRec.Code)
				}
				emptyObj := decodeObj(t, emptyRec.Body.Bytes())
				if emptyObj.Get("success") != true || emptyObj.Get("stops") == nil || emptyObj.Get("buses") == nil {
					t.Errorf("GET /api/analytics/gps-gaps/passes (empty) schema mismatch: %s", emptyRec.Body.String())
				}

				// Valid ids returns passes with X-Cache: MISS.
				rec := serveReq(s, http.MethodGet, "/api/analytics/gps-gaps/passes?ids=1&days=7", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK || rec.Header().Get("X-Cache") != "MISS" {
					t.Fatalf("GET /api/analytics/gps-gaps/passes?ids=1 code=%d X-Cache=%q", rec.Code, rec.Header().Get("X-Cache"))
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true || len(o.Arr("buses")) != 1 || o.ObjAt("totals") == nil {
					t.Errorf("GET /api/analytics/gps-gaps/passes?ids=1 schema mismatch: %s", rec.Body.String())
				}

				// Error path: query failure -> 500.
				errRec := serveReq(failS, http.MethodGet, "/api/analytics/gps-gaps/passes?ids=1", nil)
				assertAPIHeaders(t, errRec)
				if errRec.Code != http.StatusInternalServerError {
					t.Fatalf("GET /api/analytics/gps-gaps/passes (error) status = %d, want 500", errRec.Code)
				}
				errObj := decodeObj(t, errRec.Body.Bytes())
				if errObj.Get("success") != false || errObj.Get("buses") == nil {
					t.Errorf("GET /api/analytics/gps-gaps/passes error schema mismatch: %s", errRec.Body.String())
				}
			},
		},
		{
			pattern: "/api/diagnostics/upstream",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/diagnostics/upstream", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/diagnostics/upstream status = %d, want 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != true {
					t.Errorf("GET /api/diagnostics/upstream success != true: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/diagnostics/test",
			run: func(t *testing.T, s, _ *Server, _ string) {
				// Disabled in production unless explicitly enabled, returns 403 or 200; both exercise ServeHTTP.
				rec := serveReq(s, http.MethodGet, "/api/diagnostics/test", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusForbidden && rec.Code != http.StatusOK {
					t.Fatalf("GET /api/diagnostics/test status = %d, want 403 or 200", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") == nil {
					t.Errorf("GET /api/diagnostics/test missing success field: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/api/fleet/events",
			run: func(t *testing.T, s, _ *Server, _ string) {
				// Cancel context immediately so SSE handler exits cleanly after emitting headers.
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil).WithContext(ctx)
				rec := httptest.NewRecorder()
				s.ServeHTTP(rec, req)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/fleet/events status = %d, want 200", rec.Code)
				}
				if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
					t.Errorf("GET /api/fleet/events Content-Type = %q, want text/event-stream", ct)
				}
				// Error path: HEAD /api/fleet/events -> 405.
				headRec := serveReq(s, http.MethodHead, "/api/fleet/events", nil)
				assertAPIHeaders(t, headRec)
				if headRec.Code != http.StatusMethodNotAllowed {
					t.Errorf("HEAD /api/fleet/events status = %d, want 405", headRec.Code)
				}
			},
		},
		{
			pattern: "/api/*",
			run: func(t *testing.T, s, _ *Server, _ string) {
				rec := serveReq(s, http.MethodGet, "/api/nonexistent-contract-route", nil)
				assertAPIHeaders(t, rec)
				if rec.Code != http.StatusNotFound {
					t.Fatalf("GET /api/nonexistent-contract-route status = %d, want 404", rec.Code)
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Get("success") != false || !strings.Contains(o.Str("error"), "not found") {
					t.Errorf("GET /api/* 404 schema mismatch: %s", rec.Body.String())
				}
			},
		},
		{
			pattern: "/mcp",
			run: func(t *testing.T, s, _ *Server, _ string) {
				t.Setenv("ARRIBO_MCP", "1")
				t.Setenv("ARRIBO_MCP_TOKEN", "")
				req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				s.ServeHTTP(rec, req)
				assertSecurityHeaders(t, rec)
				if rec.Code != http.StatusOK {
					t.Fatalf("POST /mcp ping status = %d, want 200: %s", rec.Code, rec.Body.String())
				}
				o := decodeObj(t, rec.Body.Bytes())
				if o.Str("jsonrpc") != "2.0" {
					t.Errorf("POST /mcp ping schema mismatch: %s", rec.Body.String())
				}

				// Error path: GET /mcp -> 405.
				errRec := serveReq(s, http.MethodGet, "/mcp", nil)
				assertSecurityHeaders(t, errRec)
				if errRec.Code != http.StatusMethodNotAllowed {
					t.Errorf("GET /mcp status = %d, want 405", errRec.Code)
				}
			},
		},
	}
}

func TestServeHTTPRouteContractMatrix(t *testing.T) {
	contracts := buildServeHTTPRouteContracts()
	okServer, failServer, stopID := newRouteMatrixServers(t)

	for _, c := range contracts {
		t.Run(c.pattern, func(t *testing.T) {
			okServer.limiter = newAPILimiter()
			failServer.limiter = newAPILimiter()

			// Verify CORS preflight (OPTIONS -> 204) for every /api/* route.
			if strings.HasPrefix(c.pattern, "/api/") {
				probePath := strings.NewReplacer(":lineId", "1", ":stopId", stopID, ":vehicleId", "2670", "*", "missing").Replace(c.pattern)
				optRec := serveReq(okServer, http.MethodOptions, probePath, map[string]string{
					"Access-Control-Request-Headers": "Content-Type",
				})
				assertAPIHeaders(t, optRec)
				if optRec.Code != http.StatusNoContent {
					t.Errorf("OPTIONS %s status = %d, want 204", probePath, optRec.Code)
				}
				if got := optRec.Header().Get("Access-Control-Allow-Methods"); !strings.Contains(got, "GET") {
					t.Errorf("OPTIONS %s Access-Control-Allow-Methods = %q, want GET", probePath, got)
				}
			}

			c.run(t, okServer, failServer, stopID)
		})
	}
}

func TestAllRegisteredAPIRoutesCoveredInServeHTTPMatrix(t *testing.T) {
	s := newOfflineAPITestServer(t, nil)

	covered := map[string]bool{}
	for _, c := range buildServeHTTPRouteContracts() {
		covered[c.pattern] = true
		for _, a := range c.aliases {
			covered[a] = true
		}
	}

	var registered []string
	if s.sseRoute != nil {
		for _, rt := range s.sseRoute.paths {
			if strings.HasPrefix(rt.path, "/api/") {
				registered = append(registered, rt.path)
			}
		}
	}
	for _, entry := range s.routes {
		for _, rt := range entry.paths {
			if strings.HasPrefix(rt.path, "/api/") {
				registered = append(registered, rt.path)
			}
		}
	}
	registered = append(registered, "/mcp")
	sort.Strings(registered)

	var missing []string
	for _, p := range registered {
		if !covered[p] {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("registered public routes missing from ServeHTTP contract matrix (%d): %v", len(missing), missing)
	}
}
