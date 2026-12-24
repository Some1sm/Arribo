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
			Stops: []*rtLineStop{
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
		{"TEI_1", "TEI_529"},
		{"TEI_1", "TEI_529.1"},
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
		{"BLB_1", "BLB_1"},
		{"BLB_1", "BLB_2"},
		{"ALS_720", "ALS_9403"},
		{"ALS_720", "ALS_9404"},
		{"ALS_720", "ALS_9405"},
		{"ALS_720", "ALS_2241"},
		{"ALS_720", "ALS_2251"},
		{"ALS_720", "ALS_2267"},
		{"ALS_720", "ALS_2209"},
		{"ALS_720", "ALS_2219"},
		{"ALS_720", "ALS_2241.1"},
		{"LIO_31", "LIO_395"},
		{"LIO_66", "LIO_566"},
		{"LIO_66", "LIO_569"},
	}
	for _, tc := range matchCases {
		if !matchGtfsRouteFilter(atmUrbanFilter, tc.agencyID, tc.routeID) {
			t.Errorf("expected (%q, %q) to match atmUrbanFilter", tc.agencyID, tc.routeID)
		}
	}
	if !matchGtfsRouteFilter(rubibusFilter, "RUB_12", "RUB_L1") {
		t.Error("expected RUB_12 to match rubibusFilter by prefix")
	}
	if !matchGtfsRouteFilter(rubibusFilter, "AVZ_99", "AVZ_L1", "Autobusos Urbans de Rubí") {
		t.Error("expected renamed prefix with agency_name containing Rubí to match rubibusFilter")
	}
	if !matchGtfsRouteFilter(rubibusFilter, "AVZ_99", "AVZ_L1", "RUBIBUS S.A.") {
		t.Error("expected renamed prefix with agency_name containing RUBIBUS to match rubibusFilter")
	}
	if matchGtfsRouteFilter(rubibusFilter, "TUS_109", "TUS_979", "TUS Sabadell") {
		t.Error("expected TUS Sabadell not to match rubibusFilter")
	}
	if matchGtfsRouteFilter(tusSabadellFilter, "AVZ_99", "AVZ_L1", "Rubíbus") {
		t.Error("expected Rubíbus not to match tusSabadellFilter")
	}
	if matchGtfsRouteFilter(atmUrbanFilter, "AVZ_99", "AVZ_L1", "Rubíbus") {
		t.Error("expected Rubíbus not to match atmUrbanFilter")
	}

	rejectCases := []struct {
		agencyID string
		routeID  string
	}{
		{"ALS_720", "ALS_2244"},
		{"ALS_720", "ALS_2225"},
		{"ALS_720", "ALS_2235"},
		{"ALS_720", "ALS_1234"},
		{"BLB_1", "BLB_3"},
		{"LIO_31", "LIO_999"},
		{"LIO_66", "LIO_5660"},
	}
	for _, tc := range rejectCases {
		if matchGtfsRouteFilter(atmUrbanFilter, tc.agencyID, tc.routeID) {
			t.Errorf("expected (%q, %q) NOT to match atmUrbanFilter", tc.agencyID, tc.routeID)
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
		{"TEI_1", "TEI_529", "LA", "Les Tries - Estació Autobus - Bonavista", "OLO-LA", "Olot · Les Tries - Estació Autobus - Bonavista"},
		{"TEI_1", "TEI_529.1", "LA", "Les Tries - Estació Autobus - Bonavista", "OLO-LA", "Olot · Les Tries - Estació Autobus - Bonavista"},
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
		{"ALS_720", "ALS_3229", "L1-L4", "Urb. Balaguer Ruta Principal Linea 1 Y 4", "BAL-L1-L4", "Urb. Balaguer Ruta Principal Linea 1 Y 4"},
		{"ALS_720", "ALS_3703", "L2-L3", "Urb. Balaguer Escolar Linea 2 Y 3", "BAL-L2-L3", "Urb. Balaguer Escolar Linea 2 Y 3"},
		{"BLB_1", "BLB_1", "Bos-Bau", "Bossòst - Les - Bausen", "ARAN-Bos-Bau", "Val d'Aran · Bossòst - Les - Bausen"},
		{"BLB_1", "BLB_2", "Bau-Bos", "Basuen - Les - Bossòst", "ARAN-Bau-Bos", "Val d'Aran · Bausen - Les - Bossòst"},
		{"ALS_720", "ALS_9403", "Arro", "Arro-Arros-Vila-Vielha", "ARAN-Arro", "Val d'Aran · Arro-Arros-Vila-Vielha"},
		{"ALS_720", "ALS_9404", "Canejan", "Canejan-Les-Bossost", "ARAN-Canejan", "Val d'Aran · Canejan-Les-Bossost"},
		{"ALS_720", "ALS_9405", "Arros", "Arros-Vila-Vielha", "ARAN-Arros", "Val d'Aran · Arros-Vila-Vielha"},
		{"ALS_720", "ALS_2241", "Bcn-Andor", "Barcelona-Andorra Internaciona", "AND-Bcn-Andor", "Barcelona-Andorra Internacional"},
		{"ALS_720", "ALS_2251", "And-Bcn I", "Andorra-Barcelona Intern.", "AND-And-Bcn I", "Andorra-Barcelona Intern."},
		{"ALS_720", "ALS_2267", "Bcn-Ball-A", "Barcelona-Balltarga-Andorra", "AND-Bcn-Ball-A", "Barcelona-Balltarga-Andorra"},
		{"ALS_720", "ALS_2209", "Llei-Andor", "Lleida-Andorra Int", "AND-Llei-Andor", "Lleida-Andorra Int"},
		{"ALS_720", "ALS_2219", "And-Lleida", "Andorra-Lleida Int.", "AND-And-Lleida", "Andorra-Lleida Int."},
		{"LIO_31", "LIO_395", "395", "LES (VAL D'ARAN) - BARBAZAN - SAINT-GAUDENS", "LIO-395", "LES (VAL D'ARAN) - BARBAZAN - SAINT-GAUDENS"},
		{"LIO_66", "LIO_566", "566", "BOURG MADAME - MONT LOUIS", "LIO-566", "BOURG MADAME - MONT LOUIS"},
		{"LIO_66", "LIO_569", "569", "FORMIGUERES - ERR", "LIO-569", "FORMIGUERES - ERR"},
	}
	for _, tc := range formatCases {
		code, name := formatAtmUrbanRoute(tc.agencyID, "", tc.routeID, tc.shortName, tc.longName)
		if code != tc.wantCode || name != tc.wantName {
			t.Errorf("formatAtmUrbanRoute(%q, %q, %q, %q) = (%q, %q), want (%q, %q)",
				tc.agencyID, tc.routeID, tc.shortName, tc.longName, code, name, tc.wantCode, tc.wantName)
		}
	}

	if got := atmUrbanUnprefixedCode("FIG-L1"); got != "L1" {
		t.Errorf("atmUrbanUnprefixedCode(FIG-L1) = %q, want L1", got)
	}
	if got := atmUrbanUnprefixedCode("BAL-L1-L4"); got != "L1-L4" {
		t.Errorf("atmUrbanUnprefixedCode(BAL-L1-L4) = %q, want L1-L4", got)
	}
	for _, crossBorder := range []string{"LIO-566", "LIO-395", "AND-Bcn-Andor", "AND-Llei-Andor"} {
		if got := atmUrbanUnprefixedCode(crossBorder); got != "" {
			t.Errorf("atmUrbanUnprefixedCode(%q) = %q, want empty", crossBorder, got)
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

func TestRubibusFilterEnvOverride(t *testing.T) {
	t.Setenv("ARRIBO_CATALONIA_URBAN", "1")
	t.Setenv("NAP_API_KEY", "testkey")
	t.Setenv("ARRIBO_RUBIBUS_FILTER", "")
	if got := effectiveRubibusFilter(); got != rubibusFilter {
		t.Fatalf("default effectiveRubibusFilter() = %q, want %q", got, rubibusFilter)
	}

	const custom = "agency:AVZ_;route:RUB_1"
	t.Setenv("ARRIBO_RUBIBUS_FILTER", "  "+custom+"  ")
	if got := effectiveRubibusFilter(); got != custom {
		t.Fatalf("overridden effectiveRubibusFilter() = %q, want %q", got, custom)
	}
	var rubibusSrc rtSource
	for _, src := range cataloniaUrbanSources() {
		if src.AgencyID == rubibusAgencyID {
			rubibusSrc = src
		}
	}
	if rubibusSrc.staticRouteFilter != custom {
		t.Fatalf("rubibus staticRouteFilter = %q, want %q", rubibusSrc.staticRouteFilter, custom)
	}
	if !matchGtfsRouteFilter(rubibusSrc.staticRouteFilter, "AVZ_10", "AVZ_L1") {
		t.Error("expected overridden filter to match AVZ_10")
	}
	if matchGtfsRouteFilter(rubibusSrc.staticRouteFilter, "RUB_10", "RUB_L1") {
		t.Error("expected overridden filter not to match RUB_10 when replaced")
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
		reusStopCache.negUntil = map[string]time.Time{}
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
	if m, _, live := fetchReusStopETA(ctx, "", "42", now); live || m != 0 {
		t.Fatalf("empty lineCode = (%d, %v), want (0, false)", m, live)
	}
	if m, _, live := fetchReusStopETA(ctx, "L10", "non-numeric", now); live || m != 0 {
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
	if m, at, live := fetchReusStopETA(ctx, "l10", "REU_042", now); !live || m != 6 || !at.Equal(now) {
		t.Fatalf("HTTP 200 = (%d, %v, %v), want (6, %v, true)", m, at, live, now)
	}
	if !strings.HasSuffix(gotPath, "/L10/42") {
		t.Errorf("unexpected request path %q, want suffix /L10/42", gotPath)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 HTTP call, got %d", calls.Load())
	}
	// Cache hit within reusCacheTTL returns the original fetch timestamp.
	if m, at, live := fetchReusStopETA(ctx, "L10", "42", now.Add(10*time.Second)); !live || m != 6 || !at.Equal(now) {
		t.Fatalf("cache hit = (%d, %v, %v), want (6, %v, true)", m, at, live, now)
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
	afterTTL := now.Add(reusCacheTTL + time.Second)
	if m, at, live := fetchReusStopETA(ctx, "L10", "42", afterTTL); !live || m != 4 || !at.Equal(afterTTL) {
		t.Fatalf("post-TTL fetch = (%d, %v, %v), want (4, %v, true)", m, at, live, afterTTL)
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
	if m, _, live := fetchReusStopETA(ctx, "L10", "99", now); live || m != 0 {
		t.Fatalf("HTTP 429 = (%d, %v), want (0, false)", m, live)
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 429")
	}
	// Cooldown skips subsequent network call.
	if m, _, live := fetchReusStopETA(ctx, "L10", "100", now); live || m != 0 {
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
	if m, _, live := fetchReusStopETA(ctx, "L10", "101", now); live || m != 0 {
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
	if m, _, live := fetchReusStopETA(ctx, "L10", "102", now); live || m != 0 {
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
	if m, _, live := fetchReusStopETA(ctx, "L10", "103", now); live || m != 0 {
		t.Fatalf("malformed JSON = (%d, %v), want (0, false)", m, live)
	}
	if m, _, live := fetchReusStopETA(ctx, "L10", "103", now.Add(5*time.Second)); live || m != 0 {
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
	if m, _, live := fetchReusStopETA(ctx, "L10", "700", now); !live || m != 2 {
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
	if m, _, live := fetchReusStopETA(ctx, "L10", "701", now); !live || m != 2 {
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
					Stops: []*rtLineStop{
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
	reusStopCache.negUntil = map[string]time.Time{}
	reusStopCache.mu.Unlock()
	reusLineCache.mu.Lock()
	reusLineCache.entries = make(map[string]reusLineCacheEntry, reusLineCacheMax)
	for i := 0; i < reusLineCacheMax; i++ {
		reusLineCache.entries[fmt.Sprintf("OLD%d\x00both", i)] = reusLineCacheEntry{at: now.Add(time.Duration(i-reusLineCacheMax) * time.Millisecond), buses: nil}
	}
	reusLineCache.mu.Unlock()

	status = http.StatusServiceUnavailable
	empty := reusBusLineBuses(ctx, op, "L10", "both", now)
	if len(empty) != 0 {
		t.Fatalf("expected empty fallback on HTTP 503, got %d", len(empty))
	}
	reusLineCache.mu.Lock()
	lineCacheSize := len(reusLineCache.entries)
	_, oldest := reusLineCache.entries["OLD0\x00both"]
	_, second := reusLineCache.entries["OLD1\x00both"]
	_, asked := reusLineCache.entries["L10\x00both"]
	reusLineCache.mu.Unlock()
	if lineCacheSize != reusLineCacheMax || oldest || !second || !asked {
		t.Errorf("a full reusLineCache gives the place of its oldest line to the new one: %d lines, oldest %v, second %v, new %v", lineCacheSize, oldest, second, asked)
	}

	// reusAllVehicles: nil, stale, and fresh with/without bbox.
	if got := reusAllVehicles(now, nil); got != nil {
		t.Fatalf("expected nil when reusFleetLive is empty, got %v", got)
	}
	v1 := O("id", "REUS_1", "lat", 41.155, "lon", 1.105, "nextStopEtaSec", 300.0, "predictionAgeSec", 0.0)
	v2 := O("id", "REUS_2", "lat", 41.200, "lon", 1.200, "nextStopEtaSec", 300.0, "predictionAgeSec", 0.0)
	staleAt := now.Add(-reusLineMaxAge - time.Minute)
	reusFleetLive.Store(&reusFleetSnap{at: staleAt, vehicles: []estimatedBusRecord{newEstimatedBusRecord(v1, staleAt, 300, true, reusLineMaxAge)}})
	if got := reusAllVehicles(now, nil); got != nil {
		t.Fatalf("expected nil for stale snapshot, got %v", got)
	}
	reusFleetLive.Store(&reusFleetSnap{at: now, vehicles: []estimatedBusRecord{
		newEstimatedBusRecord(v1, now, 300, true, reusLineMaxAge),
		newEstimatedBusRecord(v2, now, 300, true, reusLineMaxAge),
	}})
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
		reusStopCache.negUntil = map[string]time.Time{}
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
		liveFB.Str("delayBadgeText") != "Previsió" || liveFB.Str("delaySource") != "reus_amersam_unofficial" {
		t.Errorf("fallback live dep = %s", toJSON(liveFB))
	}
}

func TestReusReadTimeAgingAndExpiration(t *testing.T) {
	resetReusStateForTest(t)
	t.Setenv("ARRIBO_REUS", "1")

	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	route := rtRoute{Code: "L10", Name: "Montserrat - Barri Gaudí", Color: "#c8102e"}
	prof := &rtLineProfile{
		Code: "L10",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    "Barri Gaudí",
			Stops: []*rtLineStop{
				{ID: "1", Name: "Montserrat", Lat: 41.145, Lon: 1.100},
				{ID: "2", Name: "Oques", Lat: 41.155, Lon: 1.105},
				{ID: "3", Name: "Barri Gaudí", Lat: 41.165, Lon: 1.110},
			},
		}},
	}
	recs := reusEstimateLineBusRecords(route, prof, "0", map[string]reusStopSample{
		"1": {mins: 1, at: t0}, // 60s ETA -> expires past +90s
		"3": {mins: 6, at: t0}, // 360s ETA -> expires past 5m maxAge
	}, t0)
	if len(recs) != 2 {
		t.Fatalf("expected 2 Reus records, got %d", len(recs))
	}
	snap := &reusFleetSnap{at: t0, vehicles: recs}
	reusFleetLive.Store(snap)

	// At +70s: bus 0 clamped to 0, bus 1 at 290s, both predictionAgeSec=70.
	t70 := t0.Add(70 * time.Second)
	got70 := reusAllVehicles(t70, nil)
	if len(got70) != 2 {
		t.Fatalf("at +70s: expected 2 vehicles, got %d", len(got70))
	}
	if got70[0].(*Obj).Num("predictionAgeSec") != 70 || got70[0].(*Obj).Num("nextStopEtaSec") != 0 {
		t.Errorf("at +70s bus 0: age=%v eta=%v, want 70/0", got70[0].(*Obj).Num("predictionAgeSec"), got70[0].(*Obj).Num("nextStopEtaSec"))
	}
	if got70[1].(*Obj).Num("predictionAgeSec") != 70 || got70[1].(*Obj).Num("nextStopEtaSec") != 290 {
		t.Errorf("at +70s bus 1: age=%v eta=%v, want 70/290", got70[1].(*Obj).Num("predictionAgeSec"), got70[1].(*Obj).Num("nextStopEtaSec"))
	}
	if c := reusVehicleCounts(t70, nil); c != legacyCountSlice(got70) {
		t.Fatalf("at +70s: counts=%+v want %+v", c, legacyCountSlice(got70))
	}
	if snap.vehicles[0].base.Num("predictionAgeSec") != 0 || snap.vehicles[1].base.Num("nextStopEtaSec") != 360 {
		t.Errorf("shared Reus snapshot base *Obj mutated")
	}

	// At +95s: bus 0 elapsed past -30s and dropped; bus 1 remains.
	t95 := t0.Add(95 * time.Second)
	got95 := reusAllVehicles(t95, nil)
	if len(got95) != 1 || got95[0].(*Obj).Num("predictionAgeSec") != 95 || got95[0].(*Obj).Num("nextStopEtaSec") != 265 {
		t.Fatalf("at +95s: got %s, want 1 vehicle with age=95 eta=265", toJSON(got95))
	}
	if c := reusVehicleCounts(t95, nil); c != legacyCountSlice(got95) {
		t.Fatalf("at +95s: counts=%+v want %+v", c, legacyCountSlice(got95))
	}

	// At +5m1s (> reusLineMaxAge): all vehicles dropped.
	tExpired := t0.Add(reusLineMaxAge + time.Second)
	if got := reusAllVehicles(tExpired, nil); got != nil {
		t.Fatalf("at +5m1s: expected nil, got %d vehicles", len(got))
	}
	if c := reusVehicleCounts(tExpired, nil); c != (feedVehicleCounts{}) {
		t.Fatalf("at +5m1s: counts=%+v want zero", c)
	}

	// Line cache hit in reusBusLineBuses ages predictionAgeSec and decrements nextStopEtaSec.
	reusLineCache.mu.Lock()
	reusLineCache.entries["L10\x000"] = reusLineCacheEntry{at: t0, buses: recs}
	reusLineCache.mu.Unlock()
	op := &rtCatalogOp{AgencyID: reusAgencyID, Lines: []rtRoute{route}, Profiles: map[string]*rtLineProfile{"L10": prof}}
	cached20 := reusBusLineBuses(context.Background(), op, "L10", "0", t0.Add(20*time.Second))
	if len(cached20) != 2 {
		t.Fatalf("reusLineCache at +20s: expected 2 buses, got %d", len(cached20))
	}
	if cached20[0].(*Obj).Num("predictionAgeSec") != 20 || cached20[0].(*Obj).Num("nextStopEtaSec") != 40 {
		t.Errorf("reusLineCache bus 0 at +20s: age=%v eta=%v, want 20/40", cached20[0].(*Obj).Num("predictionAgeSec"), cached20[0].(*Obj).Num("nextStopEtaSec"))
	}
}

func TestReusLiveDeparturesMonotonicCountdown(t *testing.T) {
	resetReusStateForTest(t)
	t.Setenv("ARRIBO_REUS", "1")

	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	stop := rtLineStop{ID: "REU_042", Name: "Oques", Lat: 41.155, Lon: 1.105}
	reusStopCache.mu.Lock()
	reusStopCache.entries["L10|42"] = reusCacheEntry{at: t0, mins: 5, live: true}
	reusStopCache.mu.Unlock()

	ctx := context.Background()
	res0 := reusLiveDepartures(ctx, stop, "L10", "0", t0)
	res20 := reusLiveDepartures(ctx, stop, "L10", "0", t0.Add(20*time.Second))
	if res0 == nil || res20 == nil {
		t.Fatalf("expected non-nil Reus departures: res0=%v res20=%v", res0, res20)
	}
	dep0 := res0.Arr("departures")[0].(*Obj)
	dep20 := res20.Arr("departures")[0].(*Obj)
	if dep0.Str("expectedIso") != dep20.Str("expectedIso") {
		t.Errorf("expectedIso drifted: t0=%q t20=%q", dep0.Str("expectedIso"), dep20.Str("expectedIso"))
	}
	if dep0.Num("minutesAway") != 5 || dep20.Num("minutesAway") != 4 {
		t.Errorf("minutesAway = (%v -> %v), want (5 -> 4)", dep0.Num("minutesAway"), dep20.Num("minutesAway"))
	}

	// Elapsed 0-min prediction beyond -30s returns nil.
	reusStopCache.mu.Lock()
	reusStopCache.entries["L10|42"] = reusCacheEntry{at: t0, mins: 0, live: true}
	reusStopCache.mu.Unlock()
	if got := reusLiveDepartures(ctx, stop, "L10", "0", t0.Add(20*time.Second)); got == nil {
		t.Fatal("expected non-nil for 0-min prediction at +20s (within -30s grace)")
	}
	// If fetched 35s ago, 0-min prediction is elapsed past -30s -> nil.
	reusStopCache.mu.Lock()
	reusStopCache.entries["L10|42"] = reusCacheEntry{at: t0.Add(-35 * time.Second), mins: 0, live: true}
	reusStopCache.mu.Unlock()
	if deps := reusMergeLiveAndGTFSAt(0, t0.Add(-20*time.Second), "0", nil, t0); deps[0].(*Obj).Num("minutesAway") != 0 {
		t.Errorf("reusMergeLiveAndGTFSAt at +20s minutesAway = %v, want 0", deps[0].(*Obj).Num("minutesAway"))
	}
}

func TestReusFetchAndLineStatusSeparation(t *testing.T) {
	resetReusStateForTest(t)
	t.Setenv("ARRIBO_REUS", "1")
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, madrid)
	backoffKey := "reus:" + upstreamHostKey(reusLiveBaseURL)

	var handler func(*http.Request) (*http.Response, error)
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return handler(r)
	})

	// 1. Valid HTTP 200 JSON replies (numeric, CONSULTEU HORARI, null) and fresh cache hits are healthy.
	handler = func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/L31/1"):
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":"CONSULTEU HORARI"}`))}, nil
		case strings.HasSuffix(r.URL.Path, "/L31/2"):
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":null}`))}, nil
		case strings.HasSuffix(r.URL.Path, "/L10/1"):
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":5}`))}, nil
		default:
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{malformed`))}, nil
		}
	}
	if m, _, live, healthy := fetchReusStopETAWithStatus(ctx, "L31", "1", now); !healthy || live || m != 0 {
		t.Fatalf("CONSULTEU HORARI = (%d, live=%v, healthy=%v), want (0, false, true)", m, live, healthy)
	}
	// Fresh cache hit of CONSULTEU HORARI stays healthy.
	if m, _, live, healthy := fetchReusStopETAWithStatus(ctx, "L31", "1", now.Add(5*time.Second)); !healthy || live || m != 0 {
		t.Fatalf("cached CONSULTEU HORARI = (%d, live=%v, healthy=%v), want (0, false, true)", m, live, healthy)
	}
	if m, _, live, healthy := fetchReusStopETAWithStatus(ctx, "L31", "2", now); !healthy || live || m != 0 {
		t.Fatalf("null reply = (%d, live=%v, healthy=%v), want (0, false, true)", m, live, healthy)
	}
	if m, _, live, healthy := fetchReusStopETAWithStatus(ctx, "L10", "1", now); !healthy || !live || m != 5 {
		t.Fatalf("numeric reply = (%d, live=%v, healthy=%v), want (5, true, true)", m, live, healthy)
	}
	if _, _, live, healthy := fetchReusStopETAWithStatus(ctx, "L10", "99", now); healthy || live {
		t.Fatalf("malformed JSON = (live=%v, healthy=%v), want (false, false)", live, healthy)
	}
	if _, _, live, healthy := fetchReusStopETAWithStatus(ctx, "L10", "99", now.Add(5*time.Second)); healthy || live {
		t.Fatalf("cached malformed JSON = (live=%v, healthy=%v), want (false, false)", live, healthy)
	}

	// 2. Non-200, upstreamGuard cooldown, and transport errors are unhealthy.
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("down"))}, nil
	}
	if _, _, _, healthy := fetchReusStopETAWithStatus(ctx, "L10", "10", now); healthy {
		t.Fatal("expected HTTP 503 to be unhealthy")
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 503")
	}
	if _, _, _, healthy := fetchReusStopETAWithStatus(ctx, "L10", "11", now); healthy {
		t.Fatal("expected upstreamGuard cooldown hit to be unhealthy")
	}
	upstreamGuard.reset(backoffKey)

	handler = func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("dial timeout")
	}
	if _, _, _, healthy := fetchReusStopETAWithStatus(ctx, "L10", "12", now); healthy {
		t.Fatal("expected transport error to be unhealthy")
	}

	// 3. reusBusLineBusRecordsWithStatus reports upstreamErr only when zero sampled stops get a healthy reply.
	// Note: tmbSampleStopIndices skips index 0 when len(Stops) > 1, so include 3 stops (samples "2" and "3").
	op := &rtCatalogOp{
		AgencyID: reusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "L31", Name: "Escolar"}},
		Profiles: map[string]*rtLineProfile{
			"L31": {
				Code: "L31",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []*rtLineStop{
						{ID: "1", Name: "S1", Lat: 41.145, Lon: 1.100},
						{ID: "2", Name: "S2", Lat: 41.155, Lon: 1.105},
						{ID: "3", Name: "S3", Lat: 41.165, Lon: 1.110},
					},
				}},
			},
		},
	}
	// All sampled stops return HTTP 200 CONSULTEU HORARI -> 0 buses, upstreamErr=false.
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":"CONSULTEU HORARI"}`))}, nil
	}
	t1 := now.Add(time.Minute)
	recs, upstreamErr := reusBusLineBusRecordsWithStatus(ctx, op, "L31", "both", t1)
	if len(recs) != 0 || upstreamErr {
		t.Fatalf("off-service line = (len=%d, upstreamErr=%v), want (0, false)", len(recs), upstreamErr)
	}

	// Partial failure (stop 2 healthy CONSULTEU HORARI, stop 3 transport error) -> upstreamErr=false.
	handler = func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/L31/2") {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":"CONSULTEU HORARI"}`))}, nil
		}
		return nil, errors.New("partial network error")
	}
	t2 := t1.Add(time.Minute)
	recs, upstreamErr = reusBusLineBusRecordsWithStatus(ctx, op, "L31", "both", t2)
	if len(recs) != 0 || upstreamErr {
		t.Fatalf("partial healthy line = (len=%d, upstreamErr=%v), want (0, false)", len(recs), upstreamErr)
	}

	// Total failure (HTTP 503 + cooldown) -> upstreamErr=true, preserved on fresh line cache hit.
	handler = func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("503"))}, nil
	}
	t3 := t2.Add(time.Minute)
	recs, upstreamErr = reusBusLineBusRecordsWithStatus(ctx, op, "L31", "both", t3)
	if len(recs) != 0 || !upstreamErr {
		t.Fatalf("all-503 line = (len=%d, upstreamErr=%v), want (0, true)", len(recs), upstreamErr)
	}
	recsCached, errCached := reusBusLineBusRecordsWithStatus(ctx, op, "L31", "both", t3.Add(5*time.Second))
	if len(recsCached) != 0 || !errCached {
		t.Fatalf("cached all-503 line = (len=%d, upstreamErr=%v), want (0, true)", len(recsCached), errCached)
	}
}

func makeSyntheticReusCatalog(codes []string) *rtCatalogOp {
	op := &rtCatalogOp{
		AgencyID: reusAgencyID,
		Mode:     "bus",
		Lines:    make([]rtRoute, 0, len(codes)),
		Profiles: make(map[string]*rtLineProfile, len(codes)),
	}
	for i, code := range codes {
		op.Lines = append(op.Lines, rtRoute{Code: code, Name: "Line " + code, Color: "#c8102e"})
		baseID := (i + 1) * 10
		op.Profiles[code] = &rtLineProfile{
			Code: code,
			Directions: []rtLineDirection{{
				DirectionID: 0,
				Headsign:    "Dest " + code,
				Stops: []*rtLineStop{
					{ID: fmt.Sprintf("%d", baseID+1), Name: code + "-S1", Lat: 41.145, Lon: 1.100},
					{ID: fmt.Sprintf("%d", baseID+2), Name: code + "-S2", Lat: 41.155, Lon: 1.105},
					{ID: fmt.Sprintf("%d", baseID+3), Name: code + "-S3", Lat: 41.165, Lon: 1.110},
				},
			}},
		}
	}
	return op
}

func TestReusPollerNoBackoffOnOffServiceLinesAndActiveRetention(t *testing.T) {
	resetReusStateForTest(t)
	t.Setenv("ARRIBO_REUS", "1")
	ctx := context.Background()

	// 16-line catalog matching Reus order with 9+ contiguous off-service lines (L31..L50, L81).
	codes := []string{
		"L10", "L11", "L20", "L21", "L30",
		"L31", "L32", "L33", "L40", "L41", "L42", "L44", "L50", "L81",
		"L60", "L80",
	}
	activeLines := map[string]bool{
		"L10": true, "L11": true, "L20": true, "L21": true, "L30": true, "L60": true, "L80": true,
	}
	op := makeSyntheticReusCatalog(codes)

	pollCounts := map[string]int{}
	minutes := 0 // to the bus; a site that never counts down is not believed
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		lineCode := ""
		if len(parts) >= 2 {
			lineCode = parts[len(parts)-2]
		}
		body := `{"timetoarrival":"CONSULTEU HORARI"}`
		if activeLines[lineCode] {
			body = fmt.Sprintf(`{"timetoarrival":%d}`, minutes)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	state := newReusPollerState()
	now := time.Date(2026, 12, 21, 11, 0, 0, 0, madrid)
	fetchFn := func(c context.Context, o *rtCatalogOp, code string, ts time.Time) ([]estimatedBusRecord, bool) {
		pollCounts[code]++
		return reusBusLineBusRecordsWithStatus(c, o, code, "both", ts)
	}

	// Simulate 60 steps (~12 minutes of virtual time, multiple full rotations).
	for step := 0; step < 60; step++ {
		minutes = 6 - now.Minute()%4
		wait := state.step(ctx, op, now, fetchFn)
		if wait != reusPollStep {
			t.Fatalf("step %d: wait = %v, want %v (errStreak=%d)", step, wait, reusPollStep, state.sched.errStreak)
		}
		if state.sched.errStreak != 0 {
			t.Fatalf("step %d: errStreak = %d, want 0 for healthy off-service lines", step, state.sched.errStreak)
		}
		// After the initial cold-start pass (16 steps), all 7 active urban lines must stay continuously visible.
		if step >= len(codes)-1 {
			vehs := reusAllVehicles(now, nil)
			seen := map[string]bool{}
			for _, raw := range vehs {
				seen[raw.(*Obj).Str("lineCode")] = true
			}
			for code := range activeLines {
				if !seen[code] {
					t.Fatalf("step %d (t=+%v): active urban line %s evicted from reusFleetLive (seen=%v)", step, now.Sub(time.Date(2026, 12, 21, 11, 0, 0, 0, madrid)), code, seen)
				}
			}
		}
		now = now.Add(wait)
	}

	// Off-service lines must be throttled below active urban lines over 12 minutes.
	if pollCounts["L31"] > 3 {
		t.Errorf("off-service L31 polled %d times in 12m, expected <= 3 with %v cooldown", pollCounts["L31"], reusEmptyLineCooldown)
	}
	if pollCounts["L10"] <= pollCounts["L31"] {
		t.Errorf("active L10 polled %d times <= off-service L31 polled %d times", pollCounts["L10"], pollCounts["L31"])
	}
}

func TestReusPollerErrorBackoffAndRecovery(t *testing.T) {
	resetReusStateForTest(t)
	t.Setenv("ARRIBO_REUS", "1")
	ctx := context.Background()
	op := makeSyntheticReusCatalog([]string{"L10", "L20", "L30"})
	state := newReusPollerState()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, madrid)

	// Seed L10 with an active vehicle first.
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":5}`))}, nil
	})
	if wait := state.step(ctx, op, now, func(c context.Context, o *rtCatalogOp, code string, ts time.Time) ([]estimatedBusRecord, bool) {
		return reusBusLineBusRecordsWithStatus(c, o, code, "both", ts)
	}); wait != reusPollStep {
		t.Fatalf("initial active step wait = %v, want %v", wait, reusPollStep)
	}
	now = now.Add(reusPollStep)

	// Trigger consecutive upstream failures (HTTP 503 + upstreamGuard cooldown) and verify 12s -> 24s -> 48s -> 96s.
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("503"))}, nil
	})
	wantWaits := []time.Duration{
		12 * time.Second, // streak 1
		12 * time.Second, // streak 2
		12 * time.Second, // streak 3
		12 * time.Second, // streak 4
		24 * time.Second, // streak 5
		48 * time.Second, // streak 6
		96 * time.Second, // streak 7
		96 * time.Second, // streak 8 (capped)
	}
	for i, want := range wantWaits {
		got := state.step(ctx, op, now, func(c context.Context, o *rtCatalogOp, code string, ts time.Time) ([]estimatedBusRecord, bool) {
			return reusBusLineBusRecordsWithStatus(c, o, code, "both", ts)
		})
		if got != want {
			t.Fatalf("error step %d (streak=%d): wait = %v, want %v", i+1, state.sched.errStreak, got, want)
		}
		// Transient first error must not immediately wipe L10's cached bus before reusLineMaxAge.
		if i == 0 && len(reusAllVehicles(now, nil)) == 0 {
			t.Fatal("transient upstream error wiped L10 cached bus immediately")
		}
		now = now.Add(got)
	}

	// Upstream recovers with healthy HTTP 200 CONSULTEU HORARI -> errStreak resets to 0 and wait returns to 12s.
	upstreamGuard.reset("reus:" + upstreamHostKey(reusLiveBaseURL))
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":"CONSULTEU HORARI"}`))}, nil
	})
	got := state.step(ctx, op, now, func(c context.Context, o *rtCatalogOp, code string, ts time.Time) ([]estimatedBusRecord, bool) {
		return reusBusLineBusRecordsWithStatus(c, o, code, "both", ts)
	})
	if got != reusPollStep || state.sched.errStreak != 0 {
		t.Fatalf("recovery step = (wait=%v, errStreak=%d), want (%v, 0)", got, state.sched.errStreak, reusPollStep)
	}
}

func TestReusPollerEmptyCooldownExpiryAndOvernight(t *testing.T) {
	resetReusStateForTest(t)
	t.Setenv("ARRIBO_REUS", "1")
	ctx := context.Background()
	op := makeSyntheticReusCatalog([]string{"L10", "L31"})
	state := newReusPollerState()
	now := time.Date(2026, 12, 21, 4, 0, 0, 0, madrid)

	liveL31 := false
	var httpCalls atomic.Int32
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		httpCalls.Add(1)
		if liveL31 && strings.Contains(r.URL.Path, "/L31/") {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":6}`))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":"CONSULTEU HORARI"}`))}, nil
	})
	fetchFn := func(c context.Context, o *rtCatalogOp, code string, ts time.Time) ([]estimatedBusRecord, bool) {
		return reusBusLineBusRecordsWithStatus(c, o, code, "both", ts)
	}

	// Both lines return CONSULTEU HORARI -> both enter 3m per-line cooldown.
	if w := state.step(ctx, op, now, fetchFn); w != reusPollStep {
		t.Fatalf("L10 empty wait = %v, want %v", w, reusPollStep)
	}
	now = now.Add(reusPollStep)
	if w := state.step(ctx, op, now, fetchFn); w != reusPollStep {
		t.Fatalf("L31 empty wait = %v, want %v", w, reusPollStep)
	}
	now = now.Add(reusPollStep)

	// Overnight: all lines in cooldown -> no HTTP calls, bounded wait in [12s, 96s], heartbeat refreshed.
	callsBefore := httpCalls.Load()
	overnightWait := state.step(ctx, op, now, fetchFn)
	if httpCalls.Load() != callsBefore {
		t.Fatalf("expected 0 HTTP calls when all lines in cooldown, got %d new calls", httpCalls.Load()-callsBefore)
	}
	if overnightWait < reusPollStep || overnightWait > reusPollStep*8 {
		t.Fatalf("overnight wait = %v, want within [%v, %v]", overnightWait, reusPollStep, reusPollStep*8)
	}
	snap := reusFleetLive.Load()
	if snap == nil || !snap.at.Equal(now) {
		t.Fatalf("expected reusFleetLive heartbeat refreshed at %v, got %+v", now, snap)
	}

	// Advance past L31's 3m cooldown and start service on L31 -> L31 is re-polled and emits a vehicle.
	liveL31 = true
	now = now.Add(reusEmptyLineCooldown)
	// First due line is L10 (still empty), next step polls L31 (now live).
	state.step(ctx, op, now, fetchFn)
	now = now.Add(reusPollStep)
	state.step(ctx, op, now, fetchFn)
	vehs := reusAllVehicles(now, nil)
	if len(vehs) == 0 || vehs[0].(*Obj).Str("lineCode") != "L31" {
		t.Fatalf("expected L31 vehicle after cooldown expiry, got %s", toJSON(vehs))
	}
	if _, stillCooling := state.sched.emptyUntil["L31"]; stillCooling {
		t.Error("expected L31 removed from emptyUntil once live")
	}
}

func TestReusLongRouteL50PredictionsAndDelaySampling(t *testing.T) {
	resetReusStateForTest(t)
	t.Setenv("ARRIBO_REUS", "1")
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, madrid)

	// Short urban loop (~2.5 km, implied duration ~11 min <= 25 min).
	shortRoute := rtRoute{Code: "L10", Name: "Urban Loop", Color: "#c8102e"}
	shortProf := &rtLineProfile{
		Code: "L10",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    "Centre",
			Stops: []*rtLineStop{
				{ID: "1", Name: "Start", Lat: 41.145, Lon: 1.100},
				{ID: "2", Name: "Mid", Lat: 41.155, Lon: 1.105},
				{ID: "3", Name: "End", Lat: 41.165, Lon: 1.110},
			},
		}},
	}
	if recs := reusEstimateLineBusRecords(shortRoute, shortProf, "0", map[string]reusStopSample{"3": {mins: 38, at: now}}, now); len(recs) != 0 {
		t.Fatalf("short urban loop accepted 38m ETA, want 0 records, got %d", len(recs))
	}
	if recs := reusEstimateLineBusRecords(shortRoute, shortProf, "0", map[string]reusStopSample{"3": {mins: 15, at: now}}, now); len(recs) != 1 {
		t.Fatalf("short urban loop rejected 15m ETA, want 1 record, got %d", len(recs))
	}

	// Long hourly airport route L50 (~11.1 km, implied duration ~47.6 min > 25 min).
	l50Route := rtRoute{Code: "L50", Name: "Aeroport", Color: "#0055a5"}
	l50Prof := &rtLineProfile{
		Code: "L50",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    "Aeroport de Reus",
			Stops: []*rtLineStop{
				{ID: "1", Name: "Estació", Lat: 41.150, Lon: 1.100},
				{ID: "2", Name: "Centre", Lat: 41.150, Lon: 1.150},
				{ID: "3", Name: "Aeroport", Lat: 41.150, Lon: 1.235},
			},
		}},
	}
	// Downstream stop (cum ~= 11.3 km >= backKm ~= 8.87 km for 38m): valid vehicle along route, not clamped to stop 0.
	recsDownstream := reusEstimateLineBusRecords(l50Route, l50Prof, "0", map[string]reusStopSample{"3": {mins: 38, at: now}}, now)
	if len(recsDownstream) != 1 {
		t.Fatalf("L50 downstream 38m ETA = %d records, want 1", len(recsDownstream))
	}
	lon := recsDownstream[0].base.Num("lon")
	if lon <= 1.101 || lon >= 1.234 {
		t.Errorf("L50 downstream 38m bus lon = %v, want strictly between origin (1.100) and terminus (1.235)", lon)
	}

	// Unstarted trip at terminal stop 0 (cum[0] = 0 < backKm): rejected so no phantom bus piles up at stop 0.
	recsTerminal := reusEstimateLineBusRecords(l50Route, l50Prof, "0", map[string]reusStopSample{"1": {mins: 38, at: now}}, now)
	if len(recsTerminal) != 0 {
		t.Fatalf("L50 terminal 38m ETA = %d records, want 0 (unstarted trip rejected)", len(recsTerminal))
	}

	// Above 60m cap: rejected.
	if recs := reusEstimateLineBusRecords(l50Route, l50Prof, "0", map[string]reusStopSample{"3": {mins: 65, at: now}}, now); len(recs) != 0 {
		t.Fatalf("L50 65m ETA = %d records, want 0", len(recs))
	}

	// /dades delay sampling records 38-minute L50 prediction (up to 60m threshold) even when
	// backKm > cum[si] rejects vehicle placement (stop "2" has cum ~= 4.2 km < backKm ~= 8.87 km).
	registerSyntheticBusTimetable(t, reusAgencyID, []syntheticGTFSTrip{
		{RouteCode: "L50", DirectionID: 0, Headsign: "Aeroport de Reus", StopID: "2", DepartHHMM: "10:35:00"},
	})
	resetLiveDelaysForAgency(t, reusAgencyID)
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/L50/2") {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":38}`))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"timetoarrival":"CONSULTEU HORARI"}`))}, nil
	})
	op := &rtCatalogOp{
		AgencyID: reusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{l50Route},
		Profiles: map[string]*rtLineProfile{"L50": l50Prof},
	}
	recs, upstreamErr := reusBusLineBusRecordsWithStatus(ctx, op, "L50", "0", now)
	if upstreamErr {
		t.Fatal("expected L50 poll to be healthy (upstreamErr=false)")
	}
	if len(recs) != 0 {
		t.Fatalf("expected 0 vehicle records when backKm > cum[si] at stop 2, got %d", len(recs))
	}
	delaySamples := snapshotLiveDelaySamples(reusAgencyID)
	if len(delaySamples) != 1 || delaySamples[0].Line != "L50" || delaySamples[0].DelayMins != 3 {
		t.Fatalf("expected 1 L50 /dades delay sample (+3 min vs 10:35), got %+v", delaySamples)
	}
}

func TestReusBusLineBusRecordsSkipsSharedStopLiveDelay(t *testing.T) {
	resetReusStateForTest(t)
	resetLiveDelaysForAgency(t, reusAgencyID)
	t.Setenv("ARRIBO_REUS", "1")

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	at := func(hh, mm, ss int) time.Time {
		return time.Date(2026, 12, 16, hh, mm, ss, 0, madrid)
	}

	registerSyntheticBusTimetable(t, reusAgencyID, []syntheticGTFSTrip{
		{RouteCode: "L10", DirectionID: 0, Headsign: "Barri Gaudí", StopID: "1", DepartHHMM: "10:10:00"},
		{RouteCode: "L10", DirectionID: 0, Headsign: "Barri Gaudí", StopID: "2", DepartHHMM: "10:12:00"},
		{RouteCode: "L10", DirectionID: 1, Headsign: "Montserrat", StopID: "2", DepartHHMM: "10:18:00"},
		{RouteCode: "L10", DirectionID: 1, Headsign: "Montserrat", StopID: "3", DepartHHMM: "10:15:00"},
	})

	// Seed stop cache so reusBusLineBusRecords runs completely offline.
	reusStopCache.mu.Lock()
	reusStopCache.entries["L10|1"] = reusCacheEntry{at: now, mins: 13, live: true} // +3m vs 10:10 (dir 0 only)
	reusStopCache.entries["L10|2"] = reusCacheEntry{at: now, mins: 14, live: true} // shared stop (dir 0 & dir 1) -> must be skipped
	reusStopCache.entries["L10|3"] = reusCacheEntry{at: now, mins: 17, live: true} // +2m vs 10:15 (dir 1 only)
	reusStopCache.entries["L10|4"] = reusCacheEntry{at: now, mins: 0, live: false}
	reusStopCache.entries["L10|5"] = reusCacheEntry{at: now, mins: 0, live: false}
	reusStopCache.mu.Unlock()

	route := rtRoute{Code: "L10", Name: "Montserrat - Barri Gaudí", Color: "#c8102e"}
	prof := &rtLineProfile{
		Code: "L10",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Barri Gaudí",
				Stops: []*rtLineStop{
					{ID: "4", Name: "Origen 0", Lat: 41.140, Lon: 1.095},
					{ID: "1", Name: "Montserrat", Lat: 41.145, Lon: 1.100},
					{ID: "2", Name: "Oques", Lat: 41.155, Lon: 1.105},
				},
			},
			{
				DirectionID: 1,
				Headsign:    "Montserrat",
				Stops: []*rtLineStop{
					{ID: "5", Name: "Origen 1", Lat: 41.170, Lon: 1.115},
					{ID: "2", Name: "Oques", Lat: 41.155, Lon: 1.105},
					{ID: "3", Name: "Barri Gaudí", Lat: 41.165, Lon: 1.110},
				},
			},
		},
	}
	op := &rtCatalogOp{
		AgencyID: reusAgencyID,
		Lines:    []rtRoute{route},
		Profiles: map[string]*rtLineProfile{"L10": prof},
	}

	_ = reusBusLineBusRecords(context.Background(), op, "L10", "both", now)

	samples := snapshotLiveDelaySamples(reusAgencyID)
	if len(samples) != 2 {
		t.Fatalf("expected 2 live delay samples (single-dir stops only, skipping shared stop 2), got %d (%+v)", len(samples), samples)
	}
	wantDir0 := fmt.Sprintf("L10\x000\x00%d\x001", at(10, 10, 0).Unix())
	wantDir1 := fmt.Sprintf("L10\x001\x00%d\x003", at(10, 15, 0).Unix())
	if samples[0].TripKey != wantDir0 || samples[0].DelayMins != 3 {
		t.Errorf("sample[0] = %+v, want tripKey=%q delay=3", samples[0], wantDir0)
	}
	if samples[1].TripKey != wantDir1 || samples[1].DelayMins != 2 {
		t.Errorf("sample[1] = %+v, want tripKey=%q delay=2", samples[1], wantDir1)
	}
}
