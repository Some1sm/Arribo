package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func resetHubCatalogSearchCache() {
	catSearchMu.Lock()
	catSearchCache.Store(nil)
	catSearchMu.Unlock()
}

func invokeHubConnections(t *testing.T, s *Server, query *Obj) (*xres, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/hub/connections", nil)
	q := &xreq{
		r:      req,
		method: http.MethodGet,
		params: O(),
		query:  query,
	}
	rec := httptest.NewRecorder()
	res := newXres(rec, q)
	if err := s.hHubConnections(q, res); err != nil {
		t.Fatalf("hHubConnections returned error: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(res.body, &payload); err != nil {
		t.Fatalf("invalid JSON response: %v (%s)", err, string(res.body))
	}
	return res, payload
}

func TestHHubConnectionsInvalidCoords(t *testing.T) {
	s := &Server{}
	cases := []struct {
		name  string
		query *Obj
	}{
		{"missing", O()},
		{"nan_lat", O("lat", "abc", "lon", "2.40")},
		{"nan_lon", O("lat", "41.50", "lon", "xyz")},
		{"lat_too_low", O("lat", "-91", "lon", "2.40")},
		{"lat_too_high", O("lat", "91", "lon", "2.40")},
		{"lon_too_low", O("lat", "41.50", "lon", "-181")},
		{"lon_too_high", O("lat", "41.50", "lon", "181")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, payload := invokeHubConnections(t, s, tc.query)
			if res.status != 400 {
				t.Fatalf("status = %d, want 400", res.status)
			}
			if payload["success"] != false || payload["error"] != "Invalid lat/lon" {
				t.Fatalf("unexpected payload: %#v", payload)
			}
		})
	}
}

func TestHHubConnectionsRadiusClampingAndExclude(t *testing.T) {
	resetHubCatalogSearchCache()
	t.Cleanup(func() {
		rtCatalog.Delete("fgc")
		resetHubCatalogSearchCache()
	})

	// Synthetic origin (41.5000, 2.4000).
	const baseLat, baseLon = 41.5000, 2.4000

	// Synthetic FGC station ~30 m north of origin.
	fgcOp := &rtCatalogOp{
		AgencyID: "fgc",
		Mode:     "rail",
		Lines: []rtRoute{
			{Code: "L6", Name: "L6 Test", Color: "#7C7CBF", TextColor: "#FFFFFF"},
		},
		Profiles: map[string]*rtLineProfile{
			"L6": {
				Code: "L6",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []*rtLineStop{
						{ID: "FGC_ST1", Name: "Estació Nord", Lat: baseLat + 0.00027, Lon: baseLon},
					},
				}},
			},
		},
	}
	rtCatalog.Store("fgc", fgcOp)
	resetHubCatalogSearchCache()

	stops := newJSMap()
	stops.Set("M1", O(
		"id", "M1",
		"name", "Parada Centre",
		"lat", baseLat+0.00018, // ~20 m
		"lon", baseLon,
		"lineas", []any{
			O("id", "1", "name", "Línia 1", "color", "#FF0000"),
		},
	))
	tr := &MataroTracker{allStopsMap: stops}
	reg := newTrackerRegistry(tr)
	reg.hasCache = true
	reg.lastCacheTime = float64(nowMs())
	reg.cachedLines = []any{
		O("id", "1", "code", "L1", "name", "L1 Circular", "color", "#EE0000", "textColor", "#FFFFFF"),
	}
	s := &Server{w: &World{tracker: tr}, registry: reg}

	radiusCases := []struct {
		name string
		rad  any
		want float64
	}{
		{"default_omitted", nil, 180},
		{"default_zero", "0", 180},
		{"default_negative", "-25", 180},
		{"clamp_min", "10", 50},
		{"clamp_max", "999", 400},
		{"in_range", "250", 250},
	}
	for _, tc := range radiusCases {
		t.Run(tc.name, func(t *testing.T) {
			q := O("lat", fmt.Sprintf("%.4f", baseLat), "lon", fmt.Sprintf("%.4f", baseLon))
			if tc.rad != nil {
				q.Set("radius", tc.rad)
			}
			res, payload := invokeHubConnections(t, s, q)
			if res.status != 200 {
				t.Fatalf("status = %d, want 200", res.status)
			}
			if cc := res.h.Get("Cache-Control"); cc != "private, no-store" {
				t.Errorf("Cache-Control = %q, want private, no-store", cc)
			}
			if etag := res.h.Get("ETag"); etag != "" {
				t.Errorf("ETag = %q, want empty on no-store response", etag)
			}
			if payload["radiusMeters"] != tc.want {
				t.Errorf("radiusMeters = %v, want %v", payload["radiusMeters"], tc.want)
			}
			if payload["success"] != true || payload["truncated"] != false {
				t.Errorf("unexpected flags: %#v", payload)
			}
		})
	}

	// Exclude Mataró Bus line "1" (case-insensitive, trimmed).
	_, payload := invokeHubConnections(t, s, O("lat", "41.5000", "lon", "2.4000", "excludeLineId", " 1 "))
	conns := payload["connections"].([]any)
	if len(conns) != 1 || conns[0].(map[string]any)["lineId"] != "fgc:L6" {
		t.Fatalf("exclude Mataró line 1: got %#v", conns)
	}

	// Exclude Catalonia line "fgc:L6" (case-insensitive).
	_, payload = invokeHubConnections(t, s, O("lat", "41.5000", "lon", "2.4000", "excludeLineId", " FGC:l6 "))
	conns = payload["connections"].([]any)
	if len(conns) != 1 {
		t.Fatalf("exclude fgc:L6: got %#v", conns)
	}
	mConn := conns[0].(map[string]any)
	if mConn["lineId"] != "1" || mConn["code"] != "L1" || mConn["name"] != "L1 Circular" || mConn["textColor"] != "#FFFFFF" {
		t.Fatalf("Mataró metadata enrichment failed: %#v", mConn)
	}
}

func TestHHubConnectionsDedupSortCapAndTruncated(t *testing.T) {
	resetHubCatalogSearchCache()
	t.Cleanup(func() {
		for _, id := range []string{"fgc", tmbAgencyID, tramTbxAgencyID, ambAgencyID} {
			rtCatalog.Delete(id)
		}
		resetHubCatalogSearchCache()
	})

	const baseLat, baseLon = 41.5000, 2.4000

	// FGC (rail, rank 0) with two stops for L6: ~90 m and ~40 m -> shortest (~40 m) wins.
	rtCatalog.Store("fgc", &rtCatalogOp{
		AgencyID: "fgc",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "L6", Name: "Rail L6", Color: "#7C7CBF", TextColor: "#FFFFFF"}},
		Profiles: map[string]*rtLineProfile{
			"L6": {
				Code: "L6",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []*rtLineStop{
						{ID: "FGC_FAR", Name: "FGC Lluny", Lat: baseLat + 0.00081, Lon: baseLon},
						{ID: "FGC_NEAR", Name: "FGC Prop", Lat: baseLat + 0.00036, Lon: baseLon},
					},
				}},
			},
		},
	})
	// TMB Metro (metro, rank 1) at ~60 m.
	rtCatalog.Store(tmbAgencyID, &rtCatalogOp{
		AgencyID: tmbAgencyID,
		Mode:     "metro",
		Lines:    []rtRoute{{Code: "L1", Name: "Metro L1", Color: "#E2001A", TextColor: "#FFFFFF"}},
		Profiles: map[string]*rtLineProfile{
			"L1": {
				Code: "L1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []*rtLineStop{
						{ID: "1.101", Name: "Metro Centre", Lat: baseLat + 0.00054, Lon: baseLon},
					},
				}},
			},
		},
	})
	// TRAM (tram, rank 2) at ~30 m.
	rtCatalog.Store(tramTbxAgencyID, &rtCatalogOp{
		AgencyID: tramTbxAgencyID,
		Mode:     "tram",
		Lines:    []rtRoute{{Code: "T1", Name: "Tram T1", Color: "#008B5C", TextColor: "#FFFFFF"}},
		Profiles: map[string]*rtLineProfile{
			"T1": {
				Code: "T1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []*rtLineStop{
						{ID: "TRAM_1", Name: "Tram Plaça", Lat: baseLat + 0.00027, Lon: baseLon},
					},
				}},
			},
		},
	})
	// AMB Bus (bus, rank 3) at ~15 m.
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		AgencyID: ambAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "H10", Name: "Bus H10", Color: "#0055AA", TextColor: "#FFFFFF"}},
		Profiles: map[string]*rtLineProfile{
			"H10": {
				Code: "H10",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []*rtLineStop{
						{ID: "AMB_1", Name: "AMB Parada", Lat: baseLat + 0.00013, Lon: baseLon},
					},
				}},
			},
		},
	})
	resetHubCatalogSearchCache()

	// Mataró Bus stops: zero coords (skipped), out of radius (skipped), far & near for line 2 (deduped), empty line id (skipped).
	stops := newJSMap()
	stops.Set("ZERO", O("id", "ZERO", "name", "Zero", "lat", 0.0, "lon", 0.0, "lineas", []any{O("id", "9")}))
	stops.Set("OUTSIDE", O("id", "OUTSIDE", "name", "Lluny", "lat", baseLat+0.01, "lon", baseLon, "lineas", []any{O("id", "8")}))
	stops.Set("M_FAR", O("code", "M_FAR", "name", "Mataró Lluny", "lat", baseLat+0.00090, "lon", baseLon, "lineas", []any{
		O("id", "2", "name", "L2", "color", "#00AA00"),
		O("id", "", "name", "Empty"),
	}))
	stops.Set("M_NEAR", O("id", "M_NEAR", "name", "Mataró Prop", "lat", baseLat+0.00020, "lon", baseLon, "lineas", []any{
		O("id", "2", "name", "L2", "color", "#00AA00"),
	}))
	s := &Server{w: &World{tracker: &MataroTracker{allStopsMap: stops}}}

	_, payload := invokeHubConnections(t, s, O("lat", "41.5000", "lon", "2.4000", "radius", "180"))
	conns := payload["connections"].([]any)
	if len(conns) != 5 {
		t.Fatalf("got %d connections, want 5: %#v", len(conns), conns)
	}
	// Expected mode-rank + distance order: rail (fgc:L6), metro (tmb:L1), tram (tram_tbx:T1), bus ~15m (amb_bus:H10), bus ~22m (2).
	wantIDs := []string{"fgc:L6", tmbAgencyID + ":L1", tramTbxAgencyID + ":T1", ambAgencyID + ":H10", "2"}
	for i, want := range wantIDs {
		got := conns[i].(map[string]any)["lineId"]
		if got != want {
			t.Errorf("connections[%d].lineId = %v, want %q (all=%#v)", i, got, want, conns)
		}
	}
	if fgcStop := conns[0].(map[string]any)["stopId"]; fgcStop != "FGC_NEAR" {
		t.Errorf("fgc dedup stopId = %v, want FGC_NEAR", fgcStop)
	}
	if matStop := conns[4].(map[string]any)["stopId"]; matStop != "M_NEAR" {
		t.Errorf("mataro dedup stopId = %v, want M_NEAR", matStop)
	}

	// Verify 16-connection cap and truncated=true when >= 24 nearby catalog stops match.
	manyRoutes := make([]rtRoute, 0, 26)
	manyProfiles := make(map[string]*rtLineProfile, 26)
	for i := 1; i <= 26; i++ {
		code := fmt.Sprintf("B%02d", i)
		manyRoutes = append(manyRoutes, rtRoute{Code: code, Name: "Bus " + code})
		manyProfiles[code] = &rtLineProfile{
			Code: code,
			Directions: []rtLineDirection{{
				DirectionID: 0,
				Stops: []*rtLineStop{{
					ID:   fmt.Sprintf("AMB_S%02d", i),
					Name: fmt.Sprintf("Parada %02d", i),
					Lat:  baseLat + float64(i)*0.00002,
					Lon:  baseLon,
				}},
			}},
		}
	}
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		AgencyID: ambAgencyID,
		Mode:     "bus",
		Lines:    manyRoutes,
		Profiles: manyProfiles,
	})
	resetHubCatalogSearchCache()

	_, capped := invokeHubConnections(t, s, O("lat", "41.5000", "lon", "2.4000", "radius", "180"))
	cappedConns := capped["connections"].([]any)
	if len(cappedConns) != 16 || capped["count"] != float64(16) {
		t.Fatalf("cap failed: count=%v len=%d", capped["count"], len(cappedConns))
	}
	if capped["truncated"] != true {
		t.Errorf("truncated = %v, want true when >= 24 catalog stops hit", capped["truncated"])
	}
}

func TestHHubConnectionsOmittedExcludeLineId(t *testing.T) {
	resetHubCatalogSearchCache()
	t.Cleanup(func() {
		rtCatalog.Delete("fgc")
		resetHubCatalogSearchCache()
	})

	const baseLat, baseLon = 41.5000, 2.4000
	rtCatalog.Store("fgc", &rtCatalogOp{
		AgencyID: "fgc",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "L6", Name: "L6 Test", Color: "#7C7CBF", TextColor: "#FFFFFF"}},
		Profiles: map[string]*rtLineProfile{
			"L6": {
				Code: "L6",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []*rtLineStop{
						{ID: "FGC_ST1", Name: "Estació Nord", Lat: baseLat + 0.00027, Lon: baseLon},
					},
				}},
			},
		},
	})
	resetHubCatalogSearchCache()

	stops := newJSMap()
	stops.Set("M1", O(
		"id", "M1",
		"name", "Parada Centre",
		"lat", baseLat+0.00018,
		"lon", baseLon,
		"lineas", []any{
			O("id", "1", "name", "Línia 1", "color", "#FF0000"),
			O("id", "undefined", "name", "Literal Undefined Line", "color", "#00FF00"),
		},
	))
	s := &Server{w: &World{tracker: &MataroTracker{allStopsMap: stops}}}

	// Omitted excludeLineId via HTTP request must not coerce to "undefined" or filter out any line.
	res := runHandlerReq(t, s, http.MethodGet, "/api/hub/connections?lat=41.5000&lon=2.4000", nil, s.hHubConnections)
	if res.status != 200 {
		t.Fatalf("omitted excludeLineId status = %d, want 200", res.status)
	}
	var payload map[string]any
	if err := json.Unmarshal(res.body, &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	conns := payload["connections"].([]any)
	if len(conns) != 3 {
		t.Fatalf("omitted excludeLineId: got %d connections, want 3 (all lines kept): %#v", len(conns), conns)
	}

	// Explicit ?excludeLineId=undefined still filters only the literal "undefined" line.
	resExplicit := runHandlerReq(t, s, http.MethodGet, "/api/hub/connections?lat=41.5000&lon=2.4000&excludeLineId=undefined", nil, s.hHubConnections)
	if resExplicit.status != 200 {
		t.Fatalf("explicit excludeLineId=undefined status = %d, want 200", resExplicit.status)
	}
	var payloadExplicit map[string]any
	if err := json.Unmarshal(resExplicit.body, &payloadExplicit); err != nil {
		t.Fatalf("unmarshal explicit response: %v", err)
	}
	connsExplicit := payloadExplicit["connections"].([]any)
	if len(connsExplicit) != 2 {
		t.Fatalf("explicit excludeLineId=undefined: got %d connections, want 2: %#v", len(connsExplicit), connsExplicit)
	}
}

func TestHHubConnectionsDeterminismAtCutoff(t *testing.T) {
	const baseLat, baseLon = 41.5000, 2.4000
	for _, ag := range []string{"fgc", "renfe_rodalies"} {
		ag := ag
		prev, had := rtCatalog.Load(ag)
		t.Cleanup(func() {
			if had {
				rtCatalog.Store(ag, prev)
			} else {
				rtCatalog.Delete(ag)
			}
			resetHubCatalogSearchCache()
		})
	}

	// Subtest 1: 2 rail agencies x 10 shared codes = 20 lines all at (baseLat, baseLon),
	// tying on (mode="rail", distM=0, code) so agencyID breaks ties across the 16-item cutoff.
	for _, ag := range []string{"fgc", "renfe_rodalies"} {
		routes := make([]rtRoute, 0, 10)
		profs := make(map[string]*rtLineProfile, 10)
		for i := 1; i <= 10; i++ {
			code := fmt.Sprintf("R%02d", i)
			routes = append(routes, rtRoute{Code: code, Name: "Line " + code})
			profs[code] = &rtLineProfile{
				Code: code,
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []*rtLineStop{{
						ID:   ag + "_S",
						Name: "Hub Stop",
						Lat:  baseLat,
						Lon:  baseLon,
					}},
				}},
			}
		}
		rtCatalog.Store(ag, &rtCatalogOp{
			AgencyID: ag,
			Mode:     "rail",
			Lines:    routes,
			Profiles: profs,
		})
	}
	resetHubCatalogSearchCache()

	q := O("lat", fmt.Sprintf("%.4f", baseLat), "lon", fmt.Sprintf("%.4f", baseLon), "radius", "180")
	t.Run("agencyID_tiebreaker_at_cutoff", func(t *testing.T) {
		s := &Server{}
		var baseline string
		for iter := 0; iter < 50; iter++ {
			res, payload := invokeHubConnections(t, s, q)
			if res.status != 200 {
				t.Fatalf("iter %d status = %d", iter, res.status)
			}
			got := string(res.body)
			if iter == 0 {
				baseline = got
				conns := payload["connections"].([]any)
				if len(conns) != 16 {
					t.Fatalf("expected 16 connections at cap, got %d", len(conns))
				}
				for i := 1; i < len(conns); i++ {
					a := conns[i-1].(map[string]any)
					b := conns[i].(map[string]any)
					ca, cb := a["code"].(string), b["code"].(string)
					aa, ab := a["agencyId"].(string), b["agencyId"].(string)
					la, lb := a["lineId"].(string), b["lineId"].(string)
					if ca > cb || (ca == cb && (aa > ab || (aa == ab && la >= lb))) {
						t.Fatalf("out of deterministic order at %d: %v >= %v", i, a, b)
					}
				}
			} else if got != baseline {
				t.Fatalf("hHubConnections drifted on iter %d:\ngot:  %s\nwant: %s", iter, got, baseline)
			}
		}
	})

	// Subtest 2: 20 Mataró Bus lines all at (baseLat, baseLon) sharing mode="bus", distM=0,
	// code="L1", and agencyID="mataro" with distinct lineIDs ("m01".."m20") so lineID
	// breaks ties across the 16-item cutoff.
	t.Run("lineID_tiebreaker_at_cutoff", func(t *testing.T) {
		rtCatalog.Delete("fgc")
		rtCatalog.Delete("renfe_rodalies")
		resetHubCatalogSearchCache()

		lineas := make([]any, 0, 20)
		cachedLines := make([]any, 0, 20)
		for i := 20; i >= 1; i-- {
			lid := fmt.Sprintf("m%02d", i)
			lineas = append(lineas, O("id", lid, "name", "Line "+lid, "color", "#111111"))
			cachedLines = append(cachedLines, O("id", lid, "code", "L1", "name", "Line "+lid, "color", "#111111"))
		}
		stops := newJSMap()
		stops.Set("M_HUB", O(
			"id", "M_HUB",
			"name", "Hub Mataro",
			"lat", baseLat,
			"lon", baseLon,
			"lineas", lineas,
		))
		tr := &MataroTracker{allStopsMap: stops}
		reg := newTrackerRegistry(tr)
		reg.hasCache = true
		reg.lastCacheTime = float64(nowMs())
		reg.cachedLines = cachedLines
		s := &Server{w: &World{tracker: tr}, registry: reg}

		var baseline string
		for iter := 0; iter < 50; iter++ {
			res, payload := invokeHubConnections(t, s, q)
			if res.status != 200 {
				t.Fatalf("iter %d status = %d", iter, res.status)
			}
			got := string(res.body)
			if iter == 0 {
				baseline = got
				conns := payload["connections"].([]any)
				if len(conns) != 16 {
					t.Fatalf("expected 16 connections at cap, got %d", len(conns))
				}
				for i := 0; i < 16; i++ {
					wantID := fmt.Sprintf("m%02d", i+1)
					if gotID := conns[i].(map[string]any)["lineId"]; gotID != wantID {
						t.Fatalf("connections[%d].lineId = %v, want %q", i, gotID, wantID)
					}
				}
			} else if got != baseline {
				t.Fatalf("hHubConnections drifted on iter %d:\ngot:  %s\nwant: %s", iter, got, baseline)
			}
		}
	})
}
