package main

import (
	"math"
	"strings"
	"testing"
)

func TestSearchRailStations(t *testing.T) {
	st := func(id, name string) *rtLineStop { return &rtLineStop{ID: id, Name: name, Lat: 41.4, Lon: 2.1} }
	op := &rtCatalogOp{AgencyID: "fgc", Mode: "rail",
		Lines: []rtRoute{{Code: "L6", Name: "Sarrià - Pl. Catalunya", Color: "#7C7CBF"}, {Code: "S1", Name: "Terrassa - Pl. Catalunya", Color: "#F4802E"}, {Code: "L12", Name: "Sarrià - Reina Elisenda"}},
		Profiles: map[string]*rtLineProfile{
			"L6": {Code: "L6", Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{st("SR1", "Sarrià"), st("GR1", "Gràcia"), st("PC1", "Barcelona - Plaça Catalunya")}},
				{DirectionID: 1, Stops: []*rtLineStop{st("PC2", "Barcelona - Plaça Catalunya"), st("GR2", "Gràcia"), st("SR2", "Sarrià")}},
			}},
			"S1": {Code: "S1", Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{st("TN1", "Terrassa Nacions Unides"), st("GR3", "Gràcia"), st("PC3", "Barcelona - Plaça Catalunya")}},
			}},
			// L12 has no profile in this test: its stations are not searched.
		}}
	rtCatalog.Store("fgc", op)
	t.Cleanup(func() { rtCatalog.Delete("fgc") })

	got := searchOperatorStops(reportOperators, "gracia", 10) // accents and case ignored
	if len(got) != 1 {
		t.Fatalf("gracia: %d results: %s", len(got), toJSON(got))
	}
	g := string(toJSON(got[0]))
	for _, want := range []string{`"type":"stop"`, `"lineId":"fgc:L6"`, `"stopId":"GR1"`, `"stopName":"Gràcia"`, `"lines":["L6","S1"]`, `"zone":"FGC · L6, S1"`, `"isTrain":true`, `"lineColor":"#7C7CBF"`} {
		if !strings.Contains(g, want) {
			t.Errorf("missing %s in %s", want, g)
		}
	}
	// Prefix matches first: "barcelona" starts Pl. Catalunya's name only.
	if r := searchOperatorStops(reportOperators, "catalunya", 10); len(r) != 1 || !strings.Contains(string(toJSON(r[0])), `"stopId":"PC1"`) {
		t.Errorf("catalunya: %s", toJSON(r))
	}
	if r := searchOperatorStops(reportOperators, "s", 10); r != nil {
		t.Errorf("one letter should not search: %s", toJSON(r))
	}
	if r := searchOperatorStops(reportOperators, "nowhere", 10); len(r) != 0 {
		t.Errorf("nowhere: %s", toJSON(r))
	}
	if r := searchOperatorStops(reportOperators, "ar", 1); len(r) != 1 {
		t.Errorf("limit 1: %d", len(r))
	}
}

func TestSearchCatalogLinesAndStops(t *testing.T) {
	st := func(id, name string) *rtLineStop { return &rtLineStop{ID: id, Name: name, Lat: 41.5, Lon: 2.4} }
	rtCatalog.Store("moventis", &rtCatalogOp{
		AgencyID: "moventis", Mode: "bus",
		Lines: []rtRoute{{Code: "C-10", Name: "Mataró - Barcelona", Color: "#00A651"}},
		Profiles: map[string]*rtLineProfile{
			"C-10": {Code: "C-10", Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{st("M100", "Plaça Tereses"), st("B200", "Ronda Universitat")}},
			}},
		},
	})
	rtCatalog.Store("renfe_rodalies", &rtCatalogOp{
		AgencyID: "renfe_rodalies", Mode: "rail",
		Lines: []rtRoute{{Code: "R1", Name: "Molins de Rei - Maçanet", Color: "#7DBCEC"}},
		Profiles: map[string]*rtLineProfile{
			"R1": {Code: "R1", Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{st("71801", "Barcelona-Sants")}},
			}},
		},
	})
	t.Cleanup(func() {
		rtCatalog.Delete("moventis")
		rtCatalog.Delete("renfe_rodalies")
	})

	// Compact code match: "c10" finds "C-10" with isLine:true and isTrain:false.
	if got := searchCatalogLines("c10", 10); len(got) != 1 {
		t.Fatalf("c10 lines: %s", toJSON(got))
	} else {
		g := string(toJSON(got[0]))
		for _, want := range []string{`"type":"line"`, `"isLine":true`, `"lineId":"moventis:C-10"`, `"isTrain":false`, `"mode":"bus"`} {
			if !strings.Contains(g, want) {
				t.Errorf("c10 line missing %s in %s", want, g)
			}
		}
	}
	// Exact code match: "R1" finds Rodalies R1 with isTrain:true.
	if got := searchCatalogLines("R1", 10); len(got) != 1 || !strings.Contains(string(toJSON(got[0])), `"lineId":"renfe_rodalies:R1"`) {
		t.Errorf("R1 lines: %s", toJSON(got))
	}
	// Multi-token cross-field queries match code + operator in any order.
	for _, q := range []string{"c10 moventis", "moventis c10", "linia c10 moventis"} {
		if got := searchCatalogLines(q, 10); len(got) != 1 || !strings.Contains(string(toJSON(got[0])), `"lineId":"moventis:C-10"`) {
			t.Errorf("%q lines: %s", q, toJSON(got))
		}
	}
	if got := searchCatalogLines("r1 rodalies", 10); len(got) != 1 || !strings.Contains(string(toJSON(got[0])), `"lineId":"renfe_rodalies:R1"`) {
		t.Errorf("r1 rodalies lines: %s", toJSON(got))
	}
	if got := searchCatalogLines("1 moventis", 10); len(got) != 0 {
		t.Errorf("1 moventis should not spuriously match C-10, got: %s", toJSON(got))
	}
	// Multi-operator stop search finds Moventis bus stop with isTrain:false.
	if got := searchCatalogStops("tereses", 10); len(got) != 1 {
		t.Fatalf("tereses stops: %s", toJSON(got))
	} else {
		g := string(toJSON(got[0]))
		for _, want := range []string{`"type":"stop"`, `"lineId":"moventis:C-10"`, `"stopId":"M100"`, `"isTrain":false`, `"mode":"bus"`} {
			if !strings.Contains(g, want) {
				t.Errorf("tereses stop missing %s in %s", want, g)
			}
		}
	}
}

func TestSimplifyPath(t *testing.T) {
	// A straight line with a 1 m wobble collapses to its ends; a 200 m
	// corner is kept.
	line := [][2]float64{{41.0, 2.0}, {41.001, 2.000005}, {41.002, 2.0}, {41.003, 2.0}}
	if got := simplifyPath(line, railRouteTolerance); len(got) != 2 {
		t.Errorf("straight: %v", got)
	}
	corner := [][2]float64{{41.0, 2.0}, {41.002, 2.0}, {41.002, 2.003}}
	if got := simplifyPath(corner, railRouteTolerance); len(got) != 3 {
		t.Errorf("corner: %v", got)
	}
}

func TestFoldStationName(t *testing.T) {
	for in, want := range map[string]string{"Terrassa - Rambla": "terrassa rambla", "Barcelona-Sants": "barcelona sants", "  Gràcia ": "gracia", "Pl. Catalunya": "pl catalunya"} {
		if got := foldStationName(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestNearbyCatalogStops(t *testing.T) {
	rtCatalog.Store("moventis", &rtCatalogOp{
		AgencyID: "moventis", Mode: "bus",
		Lines: []rtRoute{{Code: "C-10", Name: "Mataró - Barcelona", Color: "#9AFF1F"}},
		Profiles: map[string]*rtLineProfile{
			"C-10": {Code: "C-10", Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{
					{ID: "7193", Name: "Francesc Layret", Lat: 41.4501, Lon: 2.2474},
					{ID: "7204", Name: "Ocata", Lat: 41.4820, Lon: 2.3170},
				}},
			}},
		},
	})
	rtCatalog.Store("renfe_rodalies", &rtCatalogOp{
		AgencyID: "renfe_rodalies", Mode: "rail",
		Lines: []rtRoute{{Code: "R1", Name: "Molins de Rei - Maçanet", Color: "#7DBCEC"}},
		Profiles: map[string]*rtLineProfile{
			"R1": {Code: "R1", Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{
					{ID: "79600", Name: "Badalona", Lat: 41.4485, Lon: 2.2490},
				}},
			}},
		},
	})
	t.Cleanup(func() {
		rtCatalog.Delete("moventis")
		rtCatalog.Delete("renfe_rodalies")
	})

	// Within 500 m of Badalona center: finds both Badalona (R1) and Francesc Layret (C-10), excludes Ocata (~6.8 km).
	got := nearbyCatalogStops(41.4495, 2.2480, 500, 10)
	if len(got) != 2 {
		t.Fatalf("want 2 stops within 500m of Badalona, got %d: %s", len(got), toJSON(got))
	}
	if got[0].Num("distanceMeters") > got[1].Num("distanceMeters") {
		t.Errorf("results not sorted by distance: %v > %v", got[0].Num("distanceMeters"), got[1].Num("distanceMeters"))
	}
}

func TestSearchCatalogLinesRankingAndEdges(t *testing.T) {
	// Guard clauses: empty/punctuation queries and limit <= 0 return nil.
	for _, q := range []string{"", "   ", "---"} {
		if got := searchCatalogLines(q, 10); got != nil {
			t.Errorf("searchCatalogLines(%q, 10) = %v, want nil", q, got)
		}
	}
	if got := searchCatalogLines("L1", 0); got != nil {
		t.Errorf("searchCatalogLines(L1, 0) = %v, want nil", got)
	}
	if got := searchCatalogLines("L1", -3); got != nil {
		t.Errorf("searchCatalogLines(L1, -3) = %v, want nil", got)
	}

	origMovShort := movOperator.ShortName
	movOperator.ShortName = ""
	t.Cleanup(func() {
		movOperator.ShortName = origMovShort
		catSearchMu.Lock()
		catSearchCache.Store(nil)
		catSearchMu.Unlock()
	})

	mkProf := func(code string) *rtLineProfile {
		return &rtLineProfile{
			Code: code,
			Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{{ID: code + "_S1", Name: "Stop " + code, Lat: 41.4, Lon: 2.1}}},
			},
		}
	}

	// Seed multi-operator lines to exercise all rank tiers (0..5), mode order (rail < metro < tram < bus),
	// displayCode length tie-breaker, catalog idx tie-breaker, limit slicing, and empty ShortName fallback.
	setTestRTCatalogOp(t, "fgc", &rtCatalogOp{
		AgencyID: "fgc", Mode: "rail",
		Lines: []rtRoute{
			{Code: "L100", Name: "Vallès Long"},
			{Code: "L10", Name: "Vallès Short"},
			{Code: "L11", Name: "Vallès Second"},
			{Code: "X9", Name: "L1 Express Corridor"},
			{Code: "BL1", Name: "Coastal Branch"},
			{Code: "L1", Name: "Rail Exact", Color: "#112233"},
		},
		Profiles: map[string]*rtLineProfile{
			"L100": mkProf("L100"),
			"L10":  mkProf("L10"),
			"L11":  mkProf("L11"),
			"X9":   mkProf("X9"),
			"BL1":  mkProf("BL1"),
			"L1":   mkProf("L1"),
		},
	})
	setTestRTCatalogOp(t, "tmb", &rtCatalogOp{
		AgencyID: "tmb", Mode: "bus",
		Lines:    []rtRoute{{Code: "L1", Name: "Hospital de Bellvitge - Fondo"}},
		Profiles: map[string]*rtLineProfile{"L1": mkProf("L1")},
	})
	setTestRTCatalogOp(t, "tram_tbx", &rtCatalogOp{
		AgencyID: "tram_tbx", Mode: "tram",
		Lines:    []rtRoute{{Code: "L1", Name: "Trambaix L1"}},
		Profiles: map[string]*rtLineProfile{"L1": mkProf("L1")},
	})
	setTestRTCatalogOp(t, "moventis", &rtCatalogOp{
		AgencyID: "moventis", Mode: "bus",
		Lines:    []rtRoute{{Code: "L1", Name: "Bus Exact"}},
		Profiles: map[string]*rtLineProfile{"L1": mkProf("L1")},
	})

	// Query "L1":
	// Rank 0 (exact code): fgc:L1 (rail), tmb:L1 (metro), tram_tbx:L1 (tram), moventis:L1 (bus)
	// Rank 1 (prefix code): fgc:L10 (len 3, idx 2), fgc:L11 (len 3, idx 3), fgc:L100 (len 4, idx 1)
	// Rank 2 (prefix name): fgc:X9 ("L1 Express Corridor")
	// Rank 3 (substring code): fgc:BL1 ("Coastal Branch")
	got := searchCatalogLines("L1", 20)
	wantOrder := []string{
		"fgc:L1",
		"tmb:L1",
		"tram_tbx:L1",
		"moventis:L1",
		"fgc:L10",
		"fgc:L11",
		"fgc:L100",
		"fgc:X9",
		"fgc:BL1",
	}
	if len(got) != len(wantOrder) {
		t.Fatalf("searchCatalogLines(L1) len = %d, want %d: %s", len(got), len(wantOrder), toJSON(got))
	}
	for i, wantID := range wantOrder {
		o := got[i].(*Obj)
		if id := jsString(o.Get("lineId")); id != wantID {
			t.Errorf("rank[%d] lineId = %q, want %q (full=%s)", i, id, wantID, toJSON(got))
		}
	}
	// Verify empty ShortName fell back to operator Name for moventis:L1.
	if zone := jsString(got[3].(*Obj).Get("zone")); zone != movOperator.Name {
		t.Errorf("moventis zone = %q, want fallback Name %q", zone, movOperator.Name)
	}

	// Limit truncation returns only top N results.
	limited := searchCatalogLines("L1", 3)
	if len(limited) != 3 {
		t.Fatalf("searchCatalogLines(L1, 3) len = %d, want 3", len(limited))
	}

	// Multi-token rank 4 (exact code + operator) and rank 5 (non-exact multi-token).
	r4 := searchCatalogLines("l10 fgc", 10)
	if len(r4) != 1 || jsString(r4[0].(*Obj).Get("lineId")) != "fgc:L10" {
		t.Errorf("multi-token rank 4 (l10 fgc): got %s", toJSON(r4))
	}
	r5 := searchCatalogLines("express fgc", 10)
	if len(r5) != 1 || jsString(r5[0].(*Obj).Get("lineId")) != "fgc:X9" {
		t.Errorf("multi-token rank 5 (express fgc): got %s", toJSON(r5))
	}
}

func TestNearbyCatalogStopsAndSnapshotEdges(t *testing.T) {
	// Guard clauses: NaN coords, non-positive radius or limit return nil.
	if got := nearbyCatalogStops(math.NaN(), 2.248, 500, 10); got != nil {
		t.Errorf("NaN lat: want nil, got %v", got)
	}
	if got := nearbyCatalogStops(41.449, math.NaN(), 500, 10); got != nil {
		t.Errorf("NaN lon: want nil, got %v", got)
	}
	if got := nearbyCatalogStops(41.449, 2.248, 0, 10); got != nil {
		t.Errorf("radius=0: want nil, got %v", got)
	}
	if got := nearbyCatalogStops(41.449, 2.248, 500, 0); got != nil {
		t.Errorf("limit=0: want nil, got %v", got)
	}

	origMovShort := movOperator.ShortName
	movOperator.ShortName = ""
	t.Cleanup(func() {
		movOperator.ShortName = origMovShort
		catSearchMu.Lock()
		catSearchCache.Store(nil)
		catSearchMu.Unlock()
	})

	// Seed moventis with:
	// - non-consecutive duplicate route code ("C-10", "C-11", "C-10") to hit duplicate line dedup loop
	// - unnamed stop ("---") to hit nameKey = st.ID fallback
	// - empty-ID stop at same coords to hit primaryStopID == "" fallback
	// - stop in same 0.01° cell (4144, 224) but outside dLat/dLon bounding box
	setTestRTCatalogOp(t, "moventis", &rtCatalogOp{
		AgencyID: "moventis", Mode: "bus",
		Lines: []rtRoute{
			{Code: "C-10", Name: "Mataró - Barcelona"},
			{Code: "C-11", Name: "Mataró - Granollers"},
			{Code: "C-10", Name: "Mataró - Barcelona Dup"},
		},
		Profiles: map[string]*rtLineProfile{
			"C-10": {Code: "C-10", Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{
					{ID: "MULTI_STOP", Name: "Estació Central", Lat: 41.4450, Lon: 2.2450},
					{ID: "UNNAMED_1", Name: "---", Lat: 41.4450, Lon: 2.2450},
					{ID: "", Name: "Sense Codi", Lat: 41.4450, Lon: 2.2450},
					{ID: "SAME_CELL_FAR", Name: "Cell Edge", Lat: 41.4495, Lon: 2.2450},
				}},
			}},
			"C-11": {Code: "C-11", Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{
					{ID: "MULTI_STOP", Name: "Estació Central", Lat: 41.4450, Lon: 2.2450},
				}},
			}},
		},
	})

	// Query at (41.4450, 2.2450) with 50m radius:
	// - SAME_CELL_FAR is in cell (4144, 224) but |lat-41.4450|=0.0045 > dLat (~0.00047), skipped by bbox guard.
	// - MULTI_STOP has 2 deduplicated lines (C-10, C-11) and ranks before single-line stops at same distance (0m).
	got := nearbyCatalogStops(41.4450, 2.2450, 50, 10)
	if len(got) != 3 {
		t.Fatalf("want 3 stops within 50m, got %d: %s", len(got), toJSON(got))
	}
	if name := jsString(got[0].Get("name")); name != "Estació Central" {
		t.Errorf("first stop = %q, want Estació Central (2 lines tie-breaker)", name)
	}
	lines, _ := got[0].Get("lines").([]any)
	if len(lines) != 2 {
		t.Errorf("Estació Central lines = %d, want 2 (duplicate C-10 deduped): %s", len(lines), toJSON(lines))
	}
	if agency := jsString(got[0].Get("agency")); agency != movOperator.Name {
		t.Errorf("agency = %q, want empty ShortName fallback %q", agency, movOperator.Name)
	}

	// Limit truncation in nearbyCatalogStops.
	limited := nearbyCatalogStops(41.4450, 2.2450, 50, 1)
	if len(limited) != 1 {
		t.Fatalf("nearbyCatalogStops limit=1: got %d", len(limited))
	}

	// High-latitude query exercises cosLat < 0.1 clamp without panicking or returning bad results.
	if polar := nearbyCatalogStops(89.0, 0.0, 100, 5); len(polar) != 0 {
		t.Errorf("polar query expected 0 stops, got %d", len(polar))
	}
}

func TestSearchOperatorStopsTieBreakersAndFallbacks(t *testing.T) {
	if got := searchOperatorStops(reportOperators, "sants", 0); got != nil {
		t.Errorf("limit=0: want nil, got %v", got)
	}

	origMovShort := movOperator.ShortName
	movOperator.ShortName = ""
	t.Cleanup(func() {
		movOperator.ShortName = origMovShort
		catSearchMu.Lock()
		catSearchCache.Store(nil)
		catSearchMu.Unlock()
	})

	setTestRTCatalogOp(t, "moventis", &rtCatalogOp{
		AgencyID: "moventis", Mode: "bus",
		Lines: []rtRoute{
			{Code: "B1", Name: "Line B1"},
			{Code: "B2", Name: "Line B2"},
		},
		Profiles: map[string]*rtLineProfile{
			"B1": {Code: "B1", Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{
					{ID: "S_SUB", Name: "Barcelona-Sants", Lat: 41.379, Lon: 2.140},
					{ID: "S_PREF_B", Name: "Sants Rambla", Lat: 41.375, Lon: 2.135},
					{ID: "S_PREF_A", Name: "Sants Estació", Lat: 41.378, Lon: 2.139},
					{ID: "S_EXACT", Name: "Sants", Lat: 41.377, Lon: 2.138},
				}},
			}},
			"B2": {Code: "B2", Directions: []rtLineDirection{
				{DirectionID: 0, Stops: []*rtLineStop{
					{ID: "S_PREF_B", Name: "Sants Rambla", Lat: 41.375, Lon: 2.135},
				}},
			}},
		},
	})

	got := searchOperatorStops([]operatorInfo{movOperator}, "sants", 10)
	// Expected order:
	// 1. "Sants" (exact match)
	// 2. "Sants Rambla" (prefix match, 2 lines)
	// 3. "Sants Estació" (prefix match, 1 line)
	// 4. "Barcelona-Sants" (substring match)
	wantNames := []string{"Sants", "Sants Rambla", "Sants Estació", "Barcelona-Sants"}
	if len(got) != len(wantNames) {
		t.Fatalf("got %d stops, want %d: %s", len(got), len(wantNames), toJSON(got))
	}
	for i, want := range wantNames {
		o := got[i].(*Obj)
		if name := jsString(o.Get("stopName")); name != want {
			t.Errorf("stop[%d] = %q, want %q", i, name, want)
		}
	}
	// Verify empty ShortName fell back to movOperator.Name in zone.
	if zone := jsString(got[0].(*Obj).Get("zone")); !strings.HasPrefix(zone, movOperator.Name+" · ") {
		t.Errorf("zone = %q, want prefix %q", zone, movOperator.Name+" · ")
	}
}

func TestSearchOperatorStopsRanksHubsAboveLocalBusStops(t *testing.T) {
	rtCatalog.Store("tus_sabadell", &rtCatalogOp{
		AgencyID: "tus_sabadell", Mode: "bus",
		Lines: []rtRoute{{Code: "L1", Name: "Sab1"}},
		Profiles: map[string]*rtLineProfile{
			"L1": {Code: "L1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{
				{ID: "TUS_14255", Name: "Barcelona", Lat: 41.5316, Lon: 2.1158},
			}}}},
		},
	})
	rtCatalog.Store("sagales", &rtCatalogOp{
		AgencyID: "sagales", Mode: "bus",
		Lines: []rtRoute{{Code: "L2", Name: "Manresa"}},
		Profiles: map[string]*rtLineProfile{
			"L2": {Code: "L2", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{
				{ID: "8133", Name: "Barcelona", Lat: 41.7334, Lon: 1.8227},
			}}}},
		},
	})
	rtCatalog.Store("renfe_rodalies", &rtCatalogOp{
		AgencyID: "renfe_rodalies", Mode: "rail",
		Lines: []rtRoute{{Code: "R1", Name: "R1"}, {Code: "R2", Name: "R2"}},
		Profiles: map[string]*rtLineProfile{
			"R1": {Code: "R1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{
				{ID: "71801", Name: "Barcelona-Sants", Lat: 41.3799, Lon: 2.1410},
			}}}},
			"R2": {Code: "R2", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{
				{ID: "71801", Name: "Barcelona-Sants", Lat: 41.3799, Lon: 2.1410},
			}}}},
		},
	})
	rtCatalog.Store("fgc", &rtCatalogOp{
		AgencyID: "fgc", Mode: "rail",
		Lines: []rtRoute{{Code: "L6", Name: "L6"}},
		Profiles: map[string]*rtLineProfile{
			"L6": {Code: "L6", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{
				{ID: "PC1", Name: "Barcelona - Plaça Catalunya", Lat: 41.3856, Lon: 2.1687},
			}}}},
		},
	})
	rtCatalog.Store("gencat_bus", &rtCatalogOp{
		AgencyID: "gencat_bus", Mode: "bus",
		Lines: []rtRoute{{Code: "L0415", Name: "Interurbà"}},
		Profiles: map[string]*rtLineProfile{
			"L0415": {Code: "L0415", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{
				{ID: "PF08019212", Name: "Barcelona Nord (estació d'autobusos)", Lat: 41.3940, Lon: 2.1823},
			}}}},
		},
	})
	t.Cleanup(func() {
		rtCatalog.Delete("tus_sabadell")
		rtCatalog.Delete("sagales")
		rtCatalog.Delete("renfe_rodalies")
		rtCatalog.Delete("fgc")
		rtCatalog.Delete("gencat_bus")
		catSearchMu.Lock()
		catSearchCache.Store(nil)
		catSearchMu.Unlock()
	})
	catSearchMu.Lock()
	catSearchCache.Store(nil)
	catSearchMu.Unlock()

	got := searchCatalogStops("Barcelona", 10)
	want := []string{
		"Barcelona-Sants",
		"Barcelona - Plaça Catalunya",
		"Barcelona Nord (estació d'autobusos)",
		"Barcelona",
		"Barcelona",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d stops, want %d: %s", len(got), len(want), toJSON(got))
	}
	for i, w := range want {
		name := jsString(got[i].(*Obj).Get("stopName"))
		if name != w {
			t.Errorf("stop[%d] = %q, want %q (all: %s)", i, name, w, toJSON(got))
		}
	}
}

func TestPlanSpatialMapIncludesSuppressedGTFSBusStops(t *testing.T) {
	c10Pts := []*rtLineStop{
		{ID: "MP", Name: "Mataró Parc (c. Brussel·les) (AH)", Lat: 41.5549, Lon: 2.4320},
		{ID: "BCN", Name: "Ronda Universitat", Lat: 41.3865, Lon: 2.1670},
	}
	rtCatalog.Store(movAgencyID, &rtCatalogOp{
		AgencyID: movAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "C-10", Name: "Mataró - Barcelona"}},
		Profiles: map[string]*rtLineProfile{
			"C-10": {Code: "C-10", Directions: []rtLineDirection{{DirectionID: 0, Stops: c10Pts}}},
		},
	})
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "L0498", DisplayCode: "C10", Name: "(C10) Mataró - Barcelona"}},
		Profiles: map[string]*rtLineProfile{
			"L0498": {Code: "L0498", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{
				{ID: "PF08121098", Name: "Mataró Parc (c. Brussel·les) (AH)", Lat: 41.5549, Lon: 2.4320},
				{ID: "PF08019210", Name: "Ronda Universitat", Lat: 41.3865, Lon: 2.1670},
			}}}},
		},
	})
	t.Cleanup(func() {
		rtCatalog.Delete(movAgencyID)
		rtCatalog.Delete(gencatBusAgencyID)
		catSearchMu.Lock()
		catSearchCache.Store(nil)
		catSearchMu.Unlock()
	})
	catSearchMu.Lock()
	catSearchCache.Store(nil)
	catSearchMu.Unlock()

	// Display catalog stays deduplicated: only moventis appears in search & nearby.
	for _, raw := range searchCatalogStops("Brussel", 10) {
		if o := raw.(*Obj); jsString(o.Get("agencyId")) == gencatBusAgencyID {
			t.Fatalf("suppressed gencat_bus stop leaked into searchCatalogStops: %s", toJSON(o))
		}
	}
	for _, o := range nearbyCatalogStops(41.5546, 2.4313, 300, 10) {
		if jsString(o.Get("agencyId")) == gencatBusAgencyID {
			t.Fatalf("suppressed gencat_bus stop leaked into nearbyCatalogStops: %s", toJSON(o))
		}
	}
	// The planner looks at the timetables, and does have it.
	at := func(clock int64) int64 { return dayAt(2026, 12, 22, 8, 0).Unix() + clock }
	tt, _ := importRailPlanTB(t, t.TempDir(), gencatBusAgencyID, feedsOfRides([]railLeg{{Agency: gencatBusAgencyID, Trip: "t", Line: "L0498",
		BoardStop: "PF08121098", BoardLat: 41.5549, BoardLon: 2.4320, AlightStop: "PF08019210", AlightLat: 41.3865, AlightLon: 2.1670,
		Board: at(0), Alight: at(3600)}})[gencatBusAgencyID])
	n, err := packTimetable(t.Context(), gencatBusAgencyID, tt)
	if err != nil {
		t.Fatal(err)
	}
	net, found := newJourneyNet([]*netTimetable{n}), ""
	net.around(41.5546, 2.4313, 2000, func(stop int32, _ float64) { found += net.stop(stop).id })
	if found != "PF08121098" {
		t.Fatalf("the planner finds %q near the point", found)
	}
}
