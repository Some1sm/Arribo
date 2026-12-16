package main

import (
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

	matchCases := []struct {
		agencyID string
		routeID  string
	}{
		{"TRD_1", "TRD_1"},
		{"HIF_1", "TRD_fzvo"},
		{"HIF_1", "TRD_zrwf"},
		{"HIF_1", "TRD_fzvo.1"},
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
		{"TRD_1", "TRD_1", "U1", "Urbanitzacions 1", "TRD-U1", "Tordera · Urbanitzacions 1"},
		{"HIF_1", "TRD_fzvo", "L1", "Pl. del Mar - Rotonda N-340", "TDB-L1", "Torredembarra · Pl. del Mar - Rotonda N-340"},
		{"TRD_1", "TRD_zrwf.1", "L2", "Pl. del Mar - Centre Onada", "TDB-L2", "Torredembarra · Pl. del Mar - Centre Onada"},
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
