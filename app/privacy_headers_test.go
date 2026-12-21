package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestExpressNoStoreAndPrivacyHeadersSuppressETagAnd304(t *testing.T) {
	// nil guard must not panic.
	setNoStorePrivacyHeaders(nil)

	payload := O("success", true, "value", 42.0)
	expectedBody := toJSON(payload)
	matchingETag := bodyETag(expectedBody)

	t.Run("setNoStorePrivacyHeaders_suppresses_etag_and_304", func(t *testing.T) {
		for _, inm := range []string{"", matchingETag, "*"} {
			headers := map[string]string{}
			if inm != "" {
				headers["If-None-Match"] = inm
			}
			rec := httptest.NewRecorder()
			res := newXres(rec, newTestXreq(http.MethodGet, "/api/test", headers))
			res.h.Set("ETag", `"preexisting"`)
			setNoStorePrivacyHeaders(res)
			res.json(payload)
			if err := res.flush(); err != nil {
				t.Fatalf("flush (If-None-Match=%q): %v", inm, err)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("If-None-Match=%q: status = %d, want 200", inm, rec.Code)
			}
			if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
				t.Fatalf("Cache-Control = %q, want private, no-store", got)
			}
			if got := rec.Header().Get("ETag"); got != "" {
				t.Fatalf("ETag = %q, want empty", got)
			}
			if !bytes.Equal(rec.Body.Bytes(), expectedBody) {
				t.Fatalf("body = %q, want %q", rec.Body.String(), string(expectedBody))
			}
		}
	})

	t.Run("cache_control_no_store_directive_suppresses_etag_and_304", func(t *testing.T) {
		for _, cc := range []string{"no-store", "private, NO-STORE, max-age=0", "no-cache, no-store"} {
			rec := httptest.NewRecorder()
			res := newXres(rec, newTestXreq(http.MethodGet, "/api/test", map[string]string{
				"If-None-Match": matchingETag,
			}))
			res.h.Set("Cache-Control", cc)
			res.json(payload)
			if err := res.flush(); err != nil {
				t.Fatalf("flush (%q): %v", cc, err)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("Cache-Control=%q: status = %d, want 200", cc, rec.Code)
			}
			if got := rec.Header().Get("ETag"); got != "" {
				t.Fatalf("Cache-Control=%q: ETag = %q, want empty", cc, got)
			}
		}
	})

	t.Run("public_response_keeps_weak_etag_and_304", func(t *testing.T) {
		rec1 := httptest.NewRecorder()
		res1 := newXres(rec1, newTestXreq(http.MethodGet, "/api/public", nil))
		res1.json(payload)
		if err := res1.flush(); err != nil {
			t.Fatalf("flush 1: %v", err)
		}
		if rec1.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec1.Code)
		}
		etag := rec1.Header().Get("ETag")
		if etag != matchingETag || !strings.HasPrefix(etag, `W/"`) {
			t.Fatalf("ETag = %q, want %q", etag, matchingETag)
		}

		rec2 := httptest.NewRecorder()
		res2 := newXres(rec2, newTestXreq(http.MethodGet, "/api/public", map[string]string{
			"If-None-Match": etag,
		}))
		res2.json(payload)
		if res2.status != http.StatusNotModified {
			t.Fatalf("conditional status = %d, want 304", res2.status)
		}
		if len(res2.body) != 0 {
			t.Fatalf("304 body len = %d, want 0", len(res2.body))
		}
	})
}

func TestTruncateGeocodeQueryUTF8Boundaries(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		wantLen int
	}{
		{"empty", "", 0},
		{"short_ascii", "La Riera 10", 11},
		{"exact_160_ascii", strings.Repeat("a", 160), 160},
		{"over_160_ascii", strings.Repeat("a", 200), 160},
		{"2byte_rune_straddling_160", strings.Repeat("a", 159) + "çbbb", 159},
		{"2byte_rune_ending_at_160", strings.Repeat("a", 158) + "çbbb", 160},
		{"3byte_rune_straddling_160", strings.Repeat("a", 158) + "€tail", 158},
		{"4byte_emoji_straddling_160", strings.Repeat("a", 158) + "🚌tail", 158},
		{"4byte_emoji_ending_at_160", strings.Repeat("a", 156) + "🚌tail", 160},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateGeocodeQuery(tc.in)
			if len(got) != tc.wantLen {
				t.Fatalf("len(truncateGeocodeQuery) = %d, want %d (got=%q)", len(got), tc.wantLen, got)
			}
			if len(got) > maxGeocodeQueryBytes {
				t.Fatalf("len(got) = %d exceeds %d", len(got), maxGeocodeQueryBytes)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("result is not valid UTF-8: %x", []byte(got))
			}
			if !strings.HasPrefix(tc.in, got) {
				t.Fatalf("result %q is not a prefix of input", got)
			}
		})
	}
}

func TestPrivacyHeadersAllFiveEndpointsAndAliasesOffline(t *testing.T) {
	const photonKey = "photon:photon.komoot.io"
	t.Cleanup(func() { upstreamGuard.recordSuccess(photonKey) })
	upstreamGuard.recordSuccess(photonKey)
	resetStreetGeocoder(t, streetGeocoder)

	nomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"lat":"41.5390","lon":"2.4445","name":"La Riera","display_name":"La Riera, Mataró","address":{"city":"Mataró"}}]`))
	}))
	defer nomSrv.Close()
	resetGeocodeState(t, nomSrv.URL)

	stubDefaultTransport(t, func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"features":[{"properties":{"name":"La Riera","city":"Mataró","osm_id":101},"geometry":{"coordinates":[2.4445,41.5390]}}]}`)),
		}, nil
	})

	s := newOfflineAPITestServer(t, func(op string, args any, timeoutMs float64) (any, error) {
		if op == "planRail" {
			return O("itineraries", []any{}, "originFound", true, "destFound", true), nil
		}
		return O("itineraries", []any{}), nil
	})
	s.w.mu.Lock()
	if s.router == nil {
		s.router = newTransitRouter(s.w.tracker)
	}
	s.w.mu.Unlock()

	cases := []struct {
		name       string
		target     string
		wantStatus int
	}{
		{"geocode_200", "/api/geocode?q=La+Riera", http.StatusOK},
		{"geocode_short_200", "/api/geocode?q=a", http.StatusOK},
		{"nearby_200", "/api/stops/nearby?lat=41.5390&lon=2.4445&departures=false", http.StatusOK},
		{"nearby_400_missing", "/api/stops/nearby", http.StatusBadRequest},
		{"nearby_400_invalid", "/api/stops/nearby?lat=999&lon=2.4445", http.StatusBadRequest},
		{"mataro_stops_nearby_200", "/api/mataro/stops/nearby?lat=41.5390&lon=2.4445&departures=false", http.StatusOK},
		{"mataro_stops_nearby_400", "/api/mataro/stops/nearby", http.StatusBadRequest},
		{"mataro_nearby_200", "/api/mataro/nearby?lat=41.5390&lon=2.4445&departures=false", http.StatusOK},
		{"mataro_nearby_400", "/api/mataro/nearby", http.StatusBadRequest},
		{"plan_200", "/api/plan?from=Girona&to=Tarragona&departureDate=2026-10-06&departureTime=10:00", http.StatusOK},
		{"plan_400_missing", "/api/plan?from=A", http.StatusBadRequest},
		{"plan_400_invalid_pref", "/api/plan?from=A&to=B&preference=teleport", http.StatusBadRequest},
		{"mataro_plan_200", "/api/mataro/plan?from=Girona&to=Tarragona&departureDate=2026-10-06&departureTime=10:00", http.StatusOK},
		{"mataro_plan_400", "/api/mataro/plan", http.StatusBadRequest},
		{"search_stops_200", "/api/search/stops?q=Riera", http.StatusOK},
		{"search_stops_empty_200", "/api/search/stops?q=", http.StatusOK},
		{"hub_connections_200", "/api/hub/connections?lat=41.5390&lon=2.4445", http.StatusOK},
		{"hub_connections_400", "/api/hub/connections?lat=abc&lon=2.4445", http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := serveReq(s, http.MethodGet, tc.target, nil)
			if rec.Code != tc.wantStatus {
				t.Fatalf("GET %s: status = %d, want %d; body=%s", tc.target, rec.Code, tc.wantStatus, rec.Body.String())
			}
			if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
				t.Fatalf("GET %s: Cache-Control = %q, want private, no-store", tc.target, got)
			}
			if got := rec.Header().Get("ETag"); got != "" {
				t.Fatalf("GET %s: ETag = %q, want empty", tc.target, got)
			}

			// Verify ordered JSON response shape for /api/stops/nearby preserves coords.
			if tc.name == "nearby_200" {
				body := rec.Body.String()
				if !strings.Contains(body, `"success":true,"coords":{"lat":41.539,"lon":2.4445},"radiusMeters":`) {
					t.Fatalf("nearby_200 unexpected ordered JSON shape: %s", body)
				}
			}

			// Conditional If-None-Match (matching weak ETag and wildcard) must NOT return 304.
			firstBody := rec.Body.Bytes()
			for _, inm := range []string{bodyETag(firstBody), "*"} {
				recCond := serveReq(s, http.MethodGet, tc.target, map[string]string{
					"If-None-Match": inm,
				})
				if recCond.Code != tc.wantStatus {
					t.Fatalf("GET %s (If-None-Match=%q): status = %d, want %d (must not be 304)", tc.target, inm, recCond.Code, tc.wantStatus)
				}
				if got := recCond.Header().Get("Cache-Control"); got != "private, no-store" {
					t.Fatalf("GET %s (If-None-Match=%q): Cache-Control = %q, want private, no-store", tc.target, inm, got)
				}
				if got := recCond.Header().Get("ETag"); got != "" {
					t.Fatalf("GET %s (If-None-Match=%q): ETag = %q, want empty", tc.target, inm, got)
				}
				if !bytes.Equal(recCond.Body.Bytes(), firstBody) {
					t.Fatalf("GET %s (If-None-Match=%q): body mismatch", tc.target, inm)
				}
			}
		})
	}

	// Verify internal 500 error path on /api/plan still carries private, no-store and no ETag.
	t.Run("plan_500_internal_error_keeps_privacy_headers", func(t *testing.T) {
		sNilRouter := newOfflineAPITestServer(t, nil)
		sNilRouter.w.mu.Lock()
		sNilRouter.router = nil
		sNilRouter.w.mu.Unlock()
		rec500 := serveReq(sNilRouter, http.MethodGet, "/api/plan?from=Girona&to=Tarragona&departureDate=2026-10-06&departureTime=10:00", nil)
		if rec500.Code != http.StatusInternalServerError {
			t.Fatalf("GET /api/plan (nil router): status = %d, want 500", rec500.Code)
		}
		if got := rec500.Header().Get("Cache-Control"); got != "private, no-store" {
			t.Fatalf("500 Cache-Control = %q, want private, no-store", got)
		}
		if got := rec500.Header().Get("ETag"); got != "" {
			t.Fatalf("500 ETag = %q, want empty", got)
		}
	})

	// Verify public catalog route continues to emit weak ETag and support 304.
	t.Run("public_catalog_route_keeps_etag_and_304", func(t *testing.T) {
		rec1 := serveReq(s, http.MethodGet, "/api/mataro/lines", nil)
		if rec1.Code != http.StatusOK {
			t.Fatalf("GET /api/mataro/lines: status = %d, want 200", rec1.Code)
		}
		etag := rec1.Header().Get("ETag")
		if !strings.HasPrefix(etag, `W/"`) {
			t.Fatalf("GET /api/mataro/lines: ETag = %q, want weak ETag", etag)
		}
		if strings.Contains(strings.ToLower(rec1.Header().Get("Cache-Control")), "no-store") {
			t.Fatalf("GET /api/mataro/lines: unexpected no-store Cache-Control %q", rec1.Header().Get("Cache-Control"))
		}

		rec2 := serveReq(s, http.MethodGet, "/api/mataro/lines", map[string]string{
			"If-None-Match": etag,
		})
		if rec2.Code != http.StatusNotModified {
			t.Fatalf("GET /api/mataro/lines conditional: status = %d, want 304", rec2.Code)
		}
	})
}

func TestOversizedGeocoderQueriesTruncatedOffline(t *testing.T) {
	const photonKey = "photon:photon.komoot.io"
	t.Cleanup(func() { upstreamGuard.recordSuccess(photonKey) })
	upstreamGuard.recordSuccess(photonKey)
	resetStreetGeocoder(t, streetGeocoder)

	var (
		mu          sync.Mutex
		photonQs    []string
		nominatimQs []string
	)

	nomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		mu.Lock()
		nominatimQs = append(nominatimQs, q)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer nomSrv.Close()
	resetGeocodeState(t, nomSrv.URL)

	stubDefaultTransport(t, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Host, "photon.komoot.io") {
			q := r.URL.Query().Get("q")
			mu.Lock()
			photonQs = append(photonQs, q)
			mu.Unlock()
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"features":[]}`)),
		}, nil
	})

	s := newOfflineAPITestServer(t, func(op string, args any, timeoutMs float64) (any, error) {
		return O("itineraries", []any{}), nil
	})
	s.w.mu.Lock()
	if s.router == nil {
		s.router = newTransitRouter(s.w.tracker)
	}
	s.w.mu.Unlock()

	// 1. Direct streetGeocoderT.searchStreets with 4-byte emoji straddling byte 160.
	g := &streetGeocoderT{cache: map[string]*geocodeEntry{}, catalogSet: true}
	longEmoji := strings.Repeat("z", 158) + "🚌oversized-street-query"
	_ = g.searchStreets(longEmoji, 4, nil)

	// 2. /api/search/stops with 2-byte UTF-8 rune straddling byte 160.
	longSearch := strings.Repeat("a", 159) + "çoversized-search-stops"
	recSearch := serveReq(s, http.MethodGet, "/api/search/stops?q="+url.QueryEscape(longSearch), nil)
	if recSearch.Code != http.StatusOK {
		t.Fatalf("/api/search/stops status = %d, want 200", recSearch.Code)
	}

	// Reset Nominatim rate-limit window so subsequent offline test calls hit Nominatim immediately.
	geocodeMu.Lock()
	geocodeNext = geocodeNext.Add(-catGeocodeMinGap * 2)
	geocodeMu.Unlock()

	// 3. /api/plan with oversized free-text origin and destination.
	longFrom := strings.Repeat("b", 159) + "çoversized-plan-origin"
	longTo := strings.Repeat("c", 158) + "€oversized-plan-dest"
	recPlan := serveReq(s, http.MethodGet, "/api/plan?from="+url.QueryEscape(longFrom)+"&to="+url.QueryEscape(longTo)+"&departureDate=2026-10-06&departureTime=10:00", nil)
	if recPlan.Code != http.StatusOK {
		t.Fatalf("/api/plan status = %d, want 200", recPlan.Code)
	}

	// Reset Nominatim rate-limit window before /api/geocode.
	geocodeMu.Lock()
	geocodeNext = geocodeNext.Add(-catGeocodeMinGap * 2)
	geocodeMu.Unlock()

	// 4. /api/geocode with oversized query.
	longGeo := strings.Repeat("d", 159) + "çoversized-geocode-query"
	recGeo := serveReq(s, http.MethodGet, "/api/geocode?q="+url.QueryEscape(longGeo), nil)
	if recGeo.Code != http.StatusOK {
		t.Fatalf("/api/geocode status = %d, want 200", recGeo.Code)
	}

	mu.Lock()
	gotPhoton := append([]string(nil), photonQs...)
	gotNom := append([]string(nil), nominatimQs...)
	mu.Unlock()

	if len(gotPhoton) < 4 {
		t.Fatalf("expected at least 4 mocked Photon calls (direct + search/stops + plan from/to), got %d: %v", len(gotPhoton), gotPhoton)
	}
	if len(gotNom) < 3 {
		t.Fatalf("expected at least 3 mocked Nominatim calls (search/stops + plan + geocode), got %d: %v", len(gotNom), gotNom)
	}

	for i, q := range gotPhoton {
		if len(q) > maxGeocodeQueryBytes || !utf8.ValidString(q) {
			t.Errorf("Photon query[%d] invalid truncation: len=%d validUTF8=%v q=%q", i, len(q), utf8.ValidString(q), q)
		}
	}
	for i, q := range gotNom {
		if len(q) > maxGeocodeQueryBytes || !utf8.ValidString(q) {
			t.Errorf("Nominatim query[%d] invalid truncation: len=%d validUTF8=%v q=%q", i, len(q), utf8.ValidString(q), q)
		}
	}
}

func TestPrivacyHeadersLiveMapAnd405Offline(t *testing.T) {
	// Save and restore all global live bus poller pointers so disabled and
	// active /api/moventis subtests are deterministic and isolated.
	prevMov := movLive.Swap(nil)
	prevAmb := ambVehLive.Swap(nil)
	prevSagales := sagalesLive.Swap(nil)
	prevGirona := gironaFleetLive.Swap(nil)
	prevLleida := lleidaFleetLive.Swap(nil)
	prevMovNap := movNapFleetLive.Swap(nil)
	prevReus := reusFleetLive.Swap(nil)
	t.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
		sagalesLive.Store(prevSagales)
		gironaFleetLive.Store(prevGirona)
		lleidaFleetLive.Store(prevLleida)
		movNapFleetLive.Store(prevMovNap)
		reusFleetLive.Store(prevReus)
	})

	s := newOfflineAPITestServer(t, nil)

	assertNoStore := func(t *testing.T, method, target string, wantStatus int, wantCacheControl, wantBodySubstr string, checkExactBody bool) {
		t.Helper()
		rec := serveReq(s, method, target, nil)
		if rec.Code != wantStatus {
			t.Fatalf("%s %s: status = %d, want %d; body=%s", method, target, rec.Code, wantStatus, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != wantCacheControl {
			t.Fatalf("%s %s: Cache-Control = %q, want %q", method, target, got, wantCacheControl)
		}
		if got := rec.Header().Get("ETag"); got != "" {
			t.Fatalf("%s %s: ETag = %q, want empty", method, target, got)
		}
		if wantBodySubstr != "" && !strings.Contains(rec.Body.String(), wantBodySubstr) {
			t.Fatalf("%s %s: body %q missing %q", method, target, rec.Body.String(), wantBodySubstr)
		}

		firstBody := rec.Body.Bytes()
		for _, inm := range []string{bodyETag(firstBody), "*"} {
			recCond := serveReq(s, method, target, map[string]string{
				"If-None-Match": inm,
			})
			if recCond.Code != wantStatus {
				t.Fatalf("%s %s (If-None-Match=%q): status = %d, want %d (must not be 304)", method, target, inm, recCond.Code, wantStatus)
			}
			if got := recCond.Header().Get("Cache-Control"); got != wantCacheControl {
				t.Fatalf("%s %s (If-None-Match=%q): Cache-Control = %q, want %q", method, target, inm, got, wantCacheControl)
			}
			if got := recCond.Header().Get("ETag"); got != "" {
				t.Fatalf("%s %s (If-None-Match=%q): ETag = %q, want empty", method, target, inm, got)
			}
			if checkExactBody {
				if !bytes.Equal(recCond.Body.Bytes(), firstBody) {
					t.Fatalf("%s %s (If-None-Match=%q): body mismatch", method, target, inm)
				}
			} else if len(recCond.Body.Bytes()) == 0 {
				t.Fatalf("%s %s (If-None-Match=%q): empty body", method, target, inm)
			}
		}
	}

	t.Run("trains_without_bbox", func(t *testing.T) {
		assertNoStore(t, http.MethodGet, "/api/trains", http.StatusOK, "private, no-store", `"bbox":null`, false)
	})

	t.Run("trains_with_bbox", func(t *testing.T) {
		assertNoStore(t, http.MethodGet, "/api/trains?bbox=41.5200,2.4100,41.5600,2.4700", http.StatusOK, "private, no-store", `"bbox":[41.52,2.41,41.56,2.47]`, false)
	})

	t.Run("moventis_disabled", func(t *testing.T) {
		assertNoStore(t, http.MethodGet, "/api/moventis", http.StatusOK, "private, no-store", `"enabled":false`, true)
	})

	t.Run("moventis_disabled_include_vehicles_false", func(t *testing.T) {
		assertNoStore(t, http.MethodGet, "/api/moventis?includeVehicles=false", http.StatusOK, "private, no-store", `"enabled":false`, true)
	})

	t.Run("moventis_active_with_bbox_and_summary", func(t *testing.T) {
		mp := &movPoller{}
		mp.snap.Store(&movSnapshot{
			Lines:  []int{53},
			Static: &movStatic{Lines: map[int]movLine{53: {ID: 53, Code: "C-10", Name: "Mataró - Barcelona"}}},
		})
		movLive.Store(mp)
		defer movLive.Store(nil)

		assertNoStore(t, http.MethodGet, "/api/moventis?bbox=41.5200,2.4100,41.5600,2.4700", http.StatusOK, "private, no-store", `"bbox":[41.52,2.41,41.56,2.47]`, true)
		assertNoStore(t, http.MethodGet, "/api/moventis?includeVehicles=false", http.StatusOK, "private, no-store", `"enabled":true`, true)
	})

	t.Run("method_not_allowed_405_post_plan", func(t *testing.T) {
		assertNoStore(t, http.MethodPost, "/api/plan?fromLat=41.5390&fromLon=2.4445", http.StatusMethodNotAllowed, "no-store", `"Method Not Allowed`, true)
	})

	t.Run("method_not_allowed_405_post_moventis", func(t *testing.T) {
		assertNoStore(t, http.MethodPost, "/api/moventis", http.StatusMethodNotAllowed, "no-store", `"Method Not Allowed`, true)
	})
}
