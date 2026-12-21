package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestGencatBusImportPreservesCollidingRoutes(t *testing.T) {
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "gencat_bus.zip")
	outDB := filepath.Join(tmpDir, "gencat_bus.db")

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"A1,Empresa Sagalés SA,http://example.com,Europe/Madrid\n" +
			"A2,Empresa Plana SL,http://example.com,Europe/Madrid\n" +
			"A3,TEISA,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"R_E1_SAB,A1,0101,(e1) Sabadell - Barcelona,3,,\n" +
			"R_E1_TAR,A2,0102,(e1) Tarragona - El Vendrell,3,,\n" +
			"R_L1_CAM,A2,0201,(L1) Urbà de Cambrils,3,,\n" +
			"R_L1_BER,A1,0202,(L1) Urbà de Berga,3,,\n" +
			"R_502_A,A1,0502,(502) Granollers - Cardedeu,3,,\n" +
			"R_502_B,A3,0503,(502) Girona - Banyoles,3,,\n" +
			"R_CLIC_A,A1,0901,(Clic.cat) Moianès Nord,3,,\n" +
			"R_CLIC_B,A3,0902,(Clic.cat) Garrotxa Sud,3,,\n" +
			"R_UNIQ,A1,0211,(e9) Barcelona - Caldes de Montbui,3,,\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Sabadell Centre,41.5463,2.1086,0,\n" +
			"S2,Barcelona Sagrera,41.4225,2.1869,0,\n" +
			"S3,Tarragona Estació,41.1189,1.2445,0,\n" +
			"S4,El Vendrell,41.2200,1.5350,0,\n" +
			"S5,Cambrils Port,41.0667,1.0596,0,\n" +
			"S6,Cambrils Vila,41.0748,1.0532,0,\n" +
			"S7,Berga Centre,42.1043,1.8462,0,\n" +
			"S8,Berga Estació,42.1010,1.8420,0,\n" +
			"S9,Granollers,41.6080,2.2876,0,\n" +
			"S10,Cardedeu,41.6403,2.3596,0,\n" +
			"S11,Girona,41.9794,2.8214,0,\n" +
			"S12,Banyoles,42.1190,2.7664,0,\n" +
			"S13,Moià,41.8127,2.0967,0,\n" +
			"S14,Castellterçol,41.7510,2.1210,0,\n" +
			"S15,Olot,42.1810,2.4890,0,\n" +
			"S16,Les Preses,42.1420,2.4600,0,\n" +
			"S17,Caldes de Montbui,41.6340,2.1640,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R_E1_SAB,SV1,T1,Barcelona,0,\n" +
			"R_E1_TAR,SV1,T2,El Vendrell,0,\n" +
			"R_L1_CAM,SV1,T3,Cambrils Vila,0,\n" +
			"R_L1_BER,SV1,T4,Berga Estació,0,\n" +
			"R_502_A,SV1,T5,Cardedeu,0,\n" +
			"R_502_B,SV1,T6,Banyoles,0,\n" +
			"R_CLIC_A,SV1,T7,Castellterçol,0,\n" +
			"R_CLIC_B,SV1,T8,Les Preses,0,\n" +
			"R_UNIQ,SV1,T9,Caldes de Montbui,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,S1,1\nT1,08:30:00,08:30:00,S2,2\n" +
			"T2,08:00:00,08:00:00,S3,1\nT2,08:40:00,08:40:00,S4,2\n" +
			"T3,08:00:00,08:00:00,S5,1\nT3,08:10:00,08:10:00,S6,2\n" +
			"T4,08:00:00,08:00:00,S7,1\nT4,08:10:00,08:10:00,S8,2\n" +
			"T5,08:00:00,08:00:00,S9,1\nT5,08:20:00,08:20:00,S10,2\n" +
			"T6,08:00:00,08:00:00,S11,1\nT6,08:25:00,08:25:00,S12,2\n" +
			"T7,09:00:00,09:00:00,S13,1\nT7,09:15:00,09:15:00,S14,2\n" +
			"T8,09:00:00,09:00:00,S15,1\nT8,09:15:00,09:15:00,S16,2\n" +
			"T9,08:00:00,08:00:00,S2,1\nT9,08:45:00,08:45:00,S17,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SV1,1,1,1,1,1,1,1,20260101,20261231\n",
	}

	writeTestZip(t, zipPath, feed)
	if rc := runGtfsImport([]string{gencatBusAgencyID, zipPath, outDB}); rc != 0 {
		t.Fatalf("runGtfsImport failed with exit code %d", rc)
	}

	tt, err := openRtTimetable(outDB)
	if err != nil || tt == nil {
		t.Fatalf("openRtTimetable: %v", err)
	}
	defer tt.db.Close()

	ctx := context.Background()
	routes, err := tt.catalogRoutes(ctx)
	if err != nil {
		t.Fatalf("catalogRoutes: %v", err)
	}
	if len(routes) != 9 {
		t.Fatalf("want 9 distinct gencat_bus routes, got %d: %+v", len(routes), routes)
	}

	byCode := map[string]rtRoute{}
	for _, r := range routes {
		if len(r.RouteIDs) != 1 {
			t.Errorf("route %s merged %d route_ids: %v", r.Code, len(r.RouteIDs), r.RouteIDs)
		}
		byCode[r.Code] = r
	}

	// Verify colliding display codes stay distinct with clean names, colors, and sub-agencies.
	want := []struct {
		key, disp, name, color, subAgency string
	}{
		{"0101", "e1", "Sabadell - Barcelona", "#7CBA07", "Empresa Sagalés SA"},
		{"0102", "e1", "Tarragona - El Vendrell", "#7CBA07", "Empresa Plana SL"},
		{"0201", "L1", "Urbà de Cambrils", "#E85D04", "Empresa Plana SL"},
		{"0202", "L1", "Urbà de Berga", "#002F6C", "Empresa Sagalés SA"},
		{"0502", "502", "Granollers - Cardedeu", "#002F6C", "Empresa Sagalés SA"},
		{"0503", "502", "Girona - Banyoles", "#C8102E", "TEISA"},
		{"0901", "Clic.cat", "Moianès Nord", "#002F6C", "Empresa Sagalés SA"},
		{"0902", "Clic.cat", "Garrotxa Sud", "#C8102E", "TEISA"},
		{"0211", "e9", "Barcelona - Caldes de Montbui", "#7CBA07", "Empresa Sagalés SA"},
	}
	for _, w := range want {
		r, ok := byCode[w.key]
		if !ok {
			t.Fatalf("missing route key %q in catalogRoutes", w.key)
		}
		if r.displayCode() != w.disp {
			t.Errorf("route %s displayCode = %q, want %q", w.key, r.displayCode(), w.disp)
		}
		if r.Name != w.name {
			t.Errorf("route %s Name = %q, want %q", w.key, r.Name, w.name)
		}
		if r.Color != w.color {
			t.Errorf("route %s Color = %q, want %q", w.key, r.Color, w.color)
		}
		if r.SubAgency != w.subAgency {
			t.Errorf("route %s SubAgency = %q, want %q", w.key, r.SubAgency, w.subAgency)
		}
	}

	profiles, err := tt.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("lineProfiles: %v", err)
	}
	if len(profiles) != 9 {
		t.Fatalf("want 9 distinct lineProfiles, got %d", len(profiles))
	}
	profMap := map[string]*rtLineProfile{}
	for i := range profiles {
		profMap[profiles[i].Code] = &profiles[i]
	}
	for _, w := range want {
		if profMap[w.key] == nil {
			t.Errorf("missing lineProfile for unique key %q", w.key)
		}
	}

	// Store in rtCatalog and verify API emission across /api/lines, /api/routes, /api/stations, and railLineRef.
	op := &rtCatalogOp{AgencyID: gencatBusAgencyID, Mode: "bus", Lines: routes, Profiles: profMap}
	rtCatalog.Store(gencatBusAgencyID, op)
	t.Cleanup(func() { rtCatalog.Delete(gencatBusAgencyID) })

	// 1. railCatalog (/api/lines)
	catLines, _ := railCatalog()
	gcEmitted := map[string]*Obj{}
	for _, raw := range catLines {
		o := raw.(*Obj)
		if o.Str("agencyId") == gencatBusAgencyID {
			gcEmitted[o.Str("lineRef")] = o
		}
	}
	if len(gcEmitted) != 9 {
		t.Fatalf("railCatalog emitted %d gencat_bus lines, want 9", len(gcEmitted))
	}
	if got := gcEmitted["gencat_bus:0101"]; got == nil || got.Str("id") != "0101" || got.Str("code") != "e1" || got.Str("name") != "Sabadell - Barcelona" {
		t.Errorf("gencat_bus:0101 catalog entry wrong: %s", toJSON(got))
	}
	if got := gcEmitted["gencat_bus:0102"]; got == nil || got.Str("id") != "0102" || got.Str("code") != "e1" || got.Str("name") != "Tarragona - El Vendrell" {
		t.Errorf("gencat_bus:0102 catalog entry wrong: %s", toJSON(got))
	}

	// 2. buildRailRoutesJSONMode (/api/network/rail-routes)
	rawRoutes := buildRailRoutesJSONMode([]operatorInfo{gencatBusOperator}, []*rtCatalogOp{op}, false)
	var parsedRoutes struct {
		Lines []struct {
			LineRef string `json:"lineRef"`
			Code    string `json:"code"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(rawRoutes, &parsedRoutes); err != nil {
		t.Fatalf("unmarshal rail routes: %v", err)
	}
	if len(parsedRoutes.Lines) != 9 {
		t.Fatalf("buildRailRoutesJSONMode emitted %d lines, want 9", len(parsedRoutes.Lines))
	}
	routeCodesByRef := map[string]string{}
	for _, l := range parsedRoutes.Lines {
		routeCodesByRef[l.LineRef] = l.Code
	}
	if routeCodesByRef["gencat_bus:0101"] != "e1" || routeCodesByRef["gencat_bus:0102"] != "e1" {
		t.Errorf("rail routes lineRef->code mapping wrong: %+v", routeCodesByRef)
	}

	// 3. searchCatalogLines (/api/search/stops & lines)
	snap := buildCatalogSearchSnapshot("test-gc", []operatorInfo{gencatBusOperator}, []*rtCatalogOp{op})
	if len(snap.lines) != 9 {
		t.Fatalf("catalogSearchSnapshot indexed %d lines, want 9", len(snap.lines))
	}

	// 4. railLineRef exact key + unique legacy rider-code fallback
	if _, _, code, ok := railLineRef("gencat_bus:0101"); !ok || code != "0101" {
		t.Errorf("railLineRef(gencat_bus:0101) = (%q, %v), want (0101, true)", code, ok)
	}
	if _, _, code, ok := railLineRef("gencat_bus:e9"); !ok || code != "0211" {
		t.Errorf("legacy unique fallback railLineRef(gencat_bus:e9) = (%q, %v), want (0211, true)", code, ok)
	}
	if _, _, code, ok := railLineRef("gencat_bus:e1"); ok {
		t.Errorf("ambiguous legacy code railLineRef(gencat_bus:e1) unexpectedly matched %q", code)
	}
}

func TestParseGencatBusRouteCode(t *testing.T) {
	cases := []struct {
		shortName string
		longName  string
		wantCode  string
		wantName  string
	}{
		{"0221", "(221) Sabadell - Caldes - Bigues", "221", "Sabadell - Caldes - Bigues"},
		{"L0440", "Expres.cat E2 l'Estartit - Torroella de Montgrí - Girona", "E2", "l'Estartit - Torroella de Montgrí - Girona"},
		{"L0885", "Expres.cat E4 Girona - Vidreres - Lloret de Mar", "E4", "Girona - Vidreres - Lloret de Mar"},
		{"L1727", "Expres.cat E3) Palafrugell - Palamós - Platja d'Aro - Girona", "E3", "Palafrugell - Palamós - Platja d'Aro - Girona"},
		{"L9999", "Exprés.cat e11.1 Mataró - Barcelona", "e11.1", "Mataró - Barcelona"},
		{"L2216", "389.2 Sant Fost centre - La Conreria", "389.2", "Sant Fost centre - La Conreria"},
		{"L1", "Urbà de Caldes", "L1", "Urbà de Caldes"},
		{"L1148", "Palafrugell - Tamariu", "L1148", "Palafrugell - Tamariu"},
		{"L2178", "R1 Clic.cat Baix Empordà La Bisbal d'Empordà - Fonteta", "L2178", "R1 Clic.cat Baix Empordà La Bisbal d'Empordà - Fonteta"},
	}
	for _, tc := range cases {
		gotCode, gotName := parseGencatBusRouteCode(tc.shortName, tc.longName)
		if gotCode != tc.wantCode || gotName != tc.wantName {
			t.Errorf("parseGencatBusRouteCode(%q, %q) = (%q, %q), want (%q, %q)",
				tc.shortName, tc.longName, gotCode, gotName, tc.wantCode, tc.wantName)
		}
	}
}

func TestGencatBusDedupConsistentAcrossCatalogRoutesAndSearch(t *testing.T) {
	makeProf := func(code string, pts [][2]float64) *rtLineProfile {
		stops := make([]rtLineStop, len(pts))
		for i, p := range pts {
			stops[i] = rtLineStop{ID: code + "_" + itoa(i), Name: code + " Stop " + itoa(i), Lat: p[0], Lon: p[1]}
		}
		return &rtLineProfile{
			Code:       code,
			Directions: []rtLineDirection{{DirectionID: 0, Stops: stops, Geometry: pts}},
		}
	}

	sarfa1Pts := [][2]float64{{41.394, 2.183}, {41.720, 2.931}, {41.849, 3.128}, {41.917, 3.163}}
	tamariuPts := [][2]float64{{41.917, 3.163}, {41.922, 3.185}, {41.919, 3.207}, {41.918, 3.209}, {41.920, 3.205}}
	sagalesE4Pts := [][2]float64{{41.979, 2.817}, {41.898, 2.761}, {41.790, 2.779}, {41.700, 2.846}}
	rosesAirPts := [][2]float64{{42.262, 3.176}, {42.266, 2.961}, {42.119, 2.851}, {41.979, 2.817}, {41.898, 2.761}}

	sarfaOp := &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "1", Name: "Barcelona - Costa Brava"}},
		Profiles: map[string]*rtLineProfile{"1": makeProf("1", sarfa1Pts)},
	}
	sagalesOp := &rtCatalogOp{
		AgencyID: sagalesAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "e4", Name: "Girona - Lloret de Mar"}},
		Profiles: map[string]*rtLineProfile{"e4": makeProf("e4", sagalesE4Pts)},
	}
	gcOp := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "L0134", DisplayCode: "L0134", Name: "Barcelona-Costa Brava", SubAgency: "SARFA SL"},
			{Code: "L1148", DisplayCode: "L1148", Name: "Palafrugell - Tamariu", SubAgency: "SARFA SL"},
			{Code: "L0885", DisplayCode: "E4", Name: "Girona - Vidreres - Lloret de Mar", SubAgency: "Barcelona Bus, SL"},
			{Code: "L1516", DisplayCode: "L1516", Name: "Roses - aeroport de Girona", SubAgency: "Barcelona Bus, SL"},
		},
		Profiles: map[string]*rtLineProfile{
			"L0134": makeProf("L0134", sarfa1Pts),
			"L1148": makeProf("L1148", tamariuPts),
			"L0885": makeProf("L0885", sagalesE4Pts),
			"L1516": makeProf("L1516", rosesAirPts),
		},
	}

	restore := func(id string) func() {
		prev, had := rtCatalog.Load(id)
		return func() {
			if had {
				rtCatalog.Store(id, prev)
			} else {
				rtCatalog.Delete(id)
			}
		}
	}
	t.Cleanup(restore(movSarfaAgencyID))
	t.Cleanup(restore(sagalesAgencyID))
	t.Cleanup(restore(gencatBusAgencyID))

	rtCatalog.Store(movSarfaAgencyID, sarfaOp)
	rtCatalog.Store(sagalesAgencyID, sagalesOp)
	rtCatalog.Store(gencatBusAgencyID, gcOp)

	collectGencat := func(ops []operatorInfo, loaded []*rtCatalogOp) (cat, routes, search map[string]bool) {
		cat = map[string]bool{}
		catLines, _ := railCatalog()
		for _, raw := range catLines {
			o := raw.(*Obj)
			if o.Str("agencyId") == gencatBusAgencyID {
				cat[o.Str("id")] = true
			}
		}
		routes = map[string]bool{}
		rawRoutes := buildRailRoutesJSONMode(ops, loaded, false)
		var parsed struct {
			Lines []struct {
				AgencyID string `json:"agencyId"`
				LineRef  string `json:"lineRef"`
			} `json:"lines"`
		}
		if err := json.Unmarshal(rawRoutes, &parsed); err != nil {
			t.Fatalf("unmarshal routes: %v", err)
		}
		for _, l := range parsed.Lines {
			if l.AgencyID == gencatBusAgencyID {
				routes[l.LineRef] = true
			}
		}
		search = map[string]bool{}
		snap := buildCatalogSearchSnapshot("test-dedup", ops, loaded)
		for _, l := range snap.lines {
			if l.info.ID == gencatBusAgencyID {
				search[l.r.Code] = true
			}
		}
		return cat, routes, search
	}

	ops := []operatorInfo{sagalesOperator, movSarfaOperator, gencatBusOperator}
	loaded := []*rtCatalogOp{sagalesOp, sarfaOp, gcOp}
	cat, routes, search := collectGencat(ops, loaded)

	// Duplicates L0134 and L0885 must be hidden in all three surfaces; uncovered L1148 and L1516 must stay visible.
	for _, hidden := range []string{"L0134", "L0885"} {
		if cat[hidden] || routes["gencat_bus:"+hidden] || search[hidden] {
			t.Errorf("expected duplicate %s hidden across catalog=%v routes=%v search=%v",
				hidden, cat[hidden], routes["gencat_bus:"+hidden], search[hidden])
		}
	}
	for _, kept := range []string{"L1148", "L1516"} {
		if !cat[kept] || !routes["gencat_bus:"+kept] || !search[kept] {
			t.Errorf("expected uncovered %s visible across catalog=%v routes=%v search=%v",
				kept, cat[kept], routes["gencat_bus:"+kept], search[kept])
		}
	}

	// Disabling moventis_sarfa must automatically restore gencat_bus:L0134 across all three surfaces.
	rtCatalog.Delete(movSarfaAgencyID)
	cat2, routes2, search2 := collectGencat([]operatorInfo{sagalesOperator, gencatBusOperator}, []*rtCatalogOp{sagalesOp, gcOp})
	if !cat2["L0134"] || !routes2["gencat_bus:L0134"] || !search2["L0134"] {
		t.Errorf("expected L0134 restored when moventis_sarfa is unloaded: catalog=%v routes=%v search=%v",
			cat2["L0134"], routes2["gencat_bus:L0134"], search2["L0134"])
	}
	if cat2["L0885"] || routes2["gencat_bus:L0885"] || search2["L0885"] {
		t.Errorf("expected L0885 still hidden while sagales remains loaded")
	}
}

func TestGencatBusMultiOperatorSubAgencyAndAtmUrbanUnprefixedDedup(t *testing.T) {
	prof := func(code string, pts ...[2]float64) *rtLineProfile {
		stops := make([]rtLineStop, len(pts))
		for i, p := range pts {
			stops[i] = rtLineStop{ID: code + "_" + itoa(i), Name: code + " Stop " + itoa(i), Lat: p[0], Lon: p[1]}
		}
		return &rtLineProfile{Code: code, Directions: []rtLineDirection{{Stops: stops, Geometry: pts}}}
	}

	// 1. Marfina Bus, SA maps to moventis_lleida, moventis_sarbus, and moventis_valles.
	marfinaOps := gencatSubAgencyToDedicatedOperator("Marfina Bus, SA")
	for _, want := range []string{movLleidaAgencyID, movSarbusAgencyID, movVallesAgencyID} {
		if !containsString(marfinaOps, want) {
			t.Fatalf("gencatSubAgencyToDedicatedOperator(%q) = %v, missing %q", "Marfina Bus, SA", marfinaOps, want)
		}
	}

	// Verify Marfina Bus, SA stop-overlap deduplication against each of its three operators.
	t.Run("marfina bus suppresses against sarbus, valles, and lleida", func(t *testing.T) {
		lleidaPts := [][2]float64{{41.6176, 0.6200}, {41.5640, 0.5250}, {41.5350, 0.5140}}
		sarbusPts := [][2]float64{{41.5463, 2.1086}, {41.5194, 2.1267}, {41.4926, 2.1408}}
		vallesPts := [][2]float64{{41.4730, 2.0860}, {41.4820, 2.0940}, {41.4910, 2.1030}}

		idx := newDedicatedBusIndex()
		recordDedicatedBus(idx, movLleidaAgencyID, "120", prof("120", lleidaPts...))
		recordDedicatedBus(idx, movSarbusAgencyID, "B1", prof("B1", sarbusPts...))
		recordDedicatedBus(idx, movVallesAgencyID, "CV1", prof("CV1", vallesPts...))

		if w, dup := gencatBusDuplicateSuperseder("L0755", "Marfina Bus, SA", prof("L0755", lleidaPts...), idx); !dup || w != movLleidaAgencyID {
			t.Errorf("expected Marfina Lleida overlap superseded by %s, got (%q, %v)", movLleidaAgencyID, w, dup)
		}
		if w, dup := gencatBusDuplicateSuperseder("L0618", "Marfina Bus, SA", prof("L0618", sarbusPts...), idx); !dup || w != movSarbusAgencyID {
			t.Errorf("expected Marfina Sarbus overlap superseded by %s, got (%q, %v)", movSarbusAgencyID, w, dup)
		}
		if w, dup := gencatBusDuplicateSuperseder("L0999", "Marfina Bus, SA", prof("L0999", vallesPts...), idx); !dup || w != movVallesAgencyID {
			t.Errorf("expected Marfina Valles overlap superseded by %s, got (%q, %v)", movVallesAgencyID, w, dup)
		}
	})

	// 2. Sub-agency stop-overlap for moventis_tcc, moventis, amb, tmb, and atm_urban.
	t.Run("sub-agency stop overlap for tcc, moventis, amb, tmb, atm_urban", func(t *testing.T) {
		cases := []struct {
			name      string
			agencyID  string
			dedCode   string
			subAgency string
			gcCode    string
			pts       [][2]float64
		}{
			{
				name:      "moventis_tcc",
				agencyID:  movTccAgencyID,
				dedCode:   "SL1",
				subAgency: "Transports Ciutat Comtal, SA",
				gcCode:    "L0510",
				pts:       [][2]float64{{41.2370, 1.8110}, {41.2420, 1.8250}, {41.2500, 1.8400}},
			},
			{
				name:      "moventis",
				agencyID:  movAgencyID,
				dedCode:   "C-10",
				subAgency: "Empresa Casas, SA",
				gcCode:    "L0010",
				pts:       [][2]float64{{41.5385, 2.4450}, {41.4830, 2.3190}, {41.3910, 2.1810}},
			},
			{
				name:      "amb",
				agencyID:  ambAgencyID,
				dedCode:   "M19",
				subAgency: "TUSGSAL",
				gcCode:    "L0419",
				pts:       [][2]float64{{41.4500, 2.2470}, {41.4420, 2.2300}, {41.4340, 2.2150}},
			},
			{
				name:      "tmb",
				agencyID:  tmbAgencyID,
				dedCode:   "H10",
				subAgency: "Transports de Barcelona, SA",
				gcCode:    "L0810",
				pts:       [][2]float64{{41.3870, 2.1700}, {41.3950, 2.1620}, {41.4040, 2.1540}},
			},
			{
				name:      "atm_urban",
				agencyID:  atmUrbanAgencyID,
				dedCode:   "OLO-A",
				subAgency: "TEISA",
				gcCode:    "L0530",
				pts:       [][2]float64{{42.1820, 2.4890}, {42.1860, 2.4950}, {42.1900, 2.5010}},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				idx := newDedicatedBusIndex()
				recordDedicatedBus(idx, tc.agencyID, tc.dedCode, prof(tc.dedCode, tc.pts...))
				w, dup := gencatBusDuplicateSuperseder(tc.gcCode, tc.subAgency, prof(tc.gcCode, tc.pts...), idx)
				if !dup || w != tc.agencyID {
					t.Errorf("gencatBusDuplicateSuperseder(%q, %q) = (%q, %v), want (%q, true)",
						tc.gcCode, tc.subAgency, w, dup, tc.agencyID)
				}
			})
		}
	})

	// 3. atm_urban unprefixed code deduplication with geographic proximity guard.
	t.Run("atm_urban unprefixed municipal codes match same town only", func(t *testing.T) {
		idx := newDedicatedBusIndex()
		figL1Pts := [][2]float64{{42.2660, 2.9610}, {42.2710, 2.9680}}
		calL1Pts := [][2]float64{{41.1910, 1.5690}, {41.1980, 1.5760}}
		vendrellL1Pts := [][2]float64{{41.2200, 1.5350}, {41.2160, 1.5400}}

		recordDedicatedBus(idx, atmUrbanAgencyID, "FIG-L1", prof("FIG-L1", figL1Pts...))
		recordDedicatedBus(idx, atmUrbanAgencyID, "CAL-L1", prof("CAL-L1", calL1Pts...))

		if w, dup := gencatBusDuplicateSuperseder("L1", "", prof("L0901", figL1Pts...), idx); !dup || w != atmUrbanAgencyID {
			t.Errorf("expected Figueres gencat_bus L1 deduplicated against FIG-L1, got (%q, %v)", w, dup)
		}
		if w, dup := gencatBusDuplicateSuperseder("L1", "", prof("L0902", calL1Pts...), idx); !dup || w != atmUrbanAgencyID {
			t.Errorf("expected Calafell gencat_bus L1 deduplicated against CAL-L1, got (%q, %v)", w, dup)
		}
		if isGencatBusDuplicate("L1", "", prof("L0801", vendrellL1Pts...), idx) {
			t.Error("expected El Vendrell gencat_bus L1 NOT to be shadowed by Calafell CAL-L1")
		}
	})

	// 4. buildGencatScheduleIndex indexes Marfina Bus, SA under all three operators.
	t.Run("buildGencatScheduleIndex indexes multi-operator sub-agency", func(t *testing.T) {
		gcOp := &rtCatalogOp{
			AgencyID: gencatBusAgencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: "L0618", DisplayCode: "B1", SubAgency: "Marfina Bus, SA"}},
			Profiles: map[string]*rtLineProfile{"L0618": prof("L0618", [2]float64{41.5463, 2.1086}, [2]float64{41.5194, 2.1267})},
		}
		schedIdx := buildGencatScheduleIndex(gcOp)
		for _, opID := range []string{movLleidaAgencyID, movSarbusAgencyID, movVallesAgencyID} {
			if len(schedIdx.byAgency[opID]) != 1 || schedIdx.byAgency[opID][0].route.Code != "L0618" {
				t.Errorf("expected buildGencatScheduleIndex.byAgency[%q] to contain L0618, got %v", opID, schedIdx.byAgency[opID])
			}
		}
	})

	// 5. Shared busDedupSnapshot caches by catalog fingerprint and records superseding operator.
	t.Run("shared busDedupSnapshot caches and invalidates on catalog change", func(t *testing.T) {
		pts := [][2]float64{{41.5463, 2.1086}, {41.5194, 2.1267}}
		ambOp := &rtCatalogOp{
			AgencyID: ambAgencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: "B1", Name: "AMB B1"}},
			Profiles: map[string]*rtLineProfile{"B1": prof("B1", pts...)},
		}
		sarbusOp := &rtCatalogOp{
			AgencyID: movSarbusAgencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: "B1", Name: "Sarbus B1"}},
			Profiles: map[string]*rtLineProfile{"B1": prof("B1", pts...)},
		}
		ops := []operatorInfo{ambOperator, movSarbusOperator}
		loaded := []*rtCatalogOp{ambOp, sarbusOp}

		snap1 := getBusDedupSnapshotFor(ops, loaded)
		snap2 := getBusDedupSnapshotFor(ops, loaded)
		if snap1 != snap2 {
			t.Fatal("expected identical catalog state to reuse cached busDedupSnapshot pointer")
		}
		if w, ok := snap1.superseder(movSarbusAgencyID, "B1"); !ok || w != ambAgencyID {
			t.Fatalf("expected moventis_sarbus:B1 superseded by %s, got (%q, %v)", ambAgencyID, w, ok)
		}

		// Removing AMB invalidates the cached snapshot and restores moventis_sarbus:B1.
		snap3 := getBusDedupSnapshotFor([]operatorInfo{movSarbusOperator}, []*rtCatalogOp{sarbusOp})
		if snap3 == snap1 {
			t.Fatal("expected changed catalog state to rebuild busDedupSnapshot")
		}
		if snap3.isSuppressed(movSarbusAgencyID, "B1") {
			t.Fatal("expected moventis_sarbus:B1 restored when AMB is unloaded")
		}
	})

	// 6. Cross-border atm_urban routes (LIO-566, AND-*) must not collide with
	//    sagales/gencat_bus 566 or suppress domestic gencat_bus border routes L0393/L0395.
	t.Run("atm_urban cross-border routes do not collide with 566 or suppress L0393/L0395", func(t *testing.T) {
		idx := newDedicatedBusIndex()
		// Overlapping coordinates near the Puigcerdà / Bourg-Madame border to prove
		// collision avoidance does not rely solely on distance.
		border566Pts := [][2]float64{{42.4317, 1.9281}, {42.4350, 1.9440}}
		andorraPts := [][2]float64{{41.3910, 2.1810}, {42.3588, 1.4614}, {42.4360, 1.4710}}
		lleidaAndPts := [][2]float64{{41.6176, 0.6200}, {42.3588, 1.4614}, {42.4360, 1.4710}}

		recordDedicatedBus(idx, atmUrbanAgencyID, "LIO-566", prof("LIO-566", border566Pts...))
		recordDedicatedBus(idx, atmUrbanAgencyID, "AND-Bcn-Andor", prof("AND-Bcn-Andor", andorraPts...))
		recordDedicatedBus(idx, atmUrbanAgencyID, "AND-Llei-Andor", prof("AND-Llei-Andor", lleidaAndPts...))

		if isBusCatalogDuplicate(sagalesAgencyID, "566", "566", "", prof("566", border566Pts...), idx) {
			t.Error("expected sagales:566 NOT to be suppressed by atm_urban:LIO-566")
		}
		if isGencatBusDuplicate("566", "Empresa Sagalés, SA", prof("L0566", border566Pts...), idx) {
			t.Error("expected gencat_bus:566 NOT to be suppressed by atm_urban:LIO-566")
		}
		if isGencatBusDuplicate("L0393", "Alsina Graells", prof("L0393", andorraPts...), idx) {
			t.Error("expected gencat_bus:L0393 NOT to be suppressed by atm_urban:AND-Bcn-Andor")
		}
		if isGencatBusDuplicate("L0395", "Alsina Graells", prof("L0395", lleidaAndPts...), idx) {
			t.Error("expected gencat_bus:L0395 NOT to be suppressed by atm_urban:AND-Llei-Andor")
		}

		// Conversely, sagales:566 must not suppress atm_urban:LIO-566.
		idxSag := newDedicatedBusIndex()
		recordDedicatedBus(idxSag, sagalesAgencyID, "566", prof("566", border566Pts...))
		if isBusCatalogDuplicate(atmUrbanAgencyID, "LIO-566", "LIO-566", "", prof("LIO-566", border566Pts...), idxSag) {
			t.Error("expected atm_urban:LIO-566 NOT to be suppressed by sagales:566")
		}
	})
}

func TestHasASCIIEdgeDigit(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"L5", true},
		{"6", true},
		{"42A", true},
		{"0", true},
		{"", false},
		{"Nord", false},
		{"BUC", false},
		{"-", false},
	}
	for _, tc := range cases {
		if got := hasASCIIEdgeDigit(tc.in); got != tc.want {
			t.Errorf("hasASCIIEdgeDigit(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestGencatNormCodeCandidates(t *testing.T) {
	cases := []struct {
		name        string
		displayCode string
		wantHas     []string
		wantAbsent  []string
	}{
		{
			name:        "hyphenated all parts with digit splits",
			displayCode: "L5-L6",
			wantHas:     []string{"l5l6", "l5", "5", "l6", "6"},
		},
		{
			name:        "hyphenated numeric parts split with L variants",
			displayCode: "424-425",
			wantHas:     []string{"424425", "424", "l424", "425", "l425"},
		},
		{
			name:        "hyphenated non-digit part does not split",
			displayCode: "E4-Nord",
			wantHas:     []string{"e4nord"},
			wantAbsent:  []string{"e4", "nord"},
		},
		{
			name:        "trailing hyphen empty part does not split",
			displayCode: "L5-",
			wantHas:     []string{"l5", "5"},
			wantAbsent:  []string{""},
		},
		{
			name:        "leading hyphen empty part does not split",
			displayCode: "-L5",
			wantHas:     []string{"l5", "5"},
			wantAbsent:  []string{""},
		},
		{
			name:        "multi-token space separated",
			displayCode: "424 425",
			wantHas:     []string{"424 425", "424", "l424", "425", "l425"},
		},
		{
			name:        "empty input returns empty slice",
			displayCode: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := gencatNormCodeCandidates(tc.displayCode)
			if tc.displayCode == "" && len(got) != 0 {
				t.Fatalf("gencatNormCodeCandidates(%q) = %v, want empty", tc.displayCode, got)
			}
			for _, w := range tc.wantHas {
				if !containsString(got, w) {
					t.Errorf("gencatNormCodeCandidates(%q) = %v, missing %q", tc.displayCode, got, w)
				}
			}
			for _, a := range tc.wantAbsent {
				if containsString(got, a) {
					t.Errorf("gencatNormCodeCandidates(%q) = %v, unexpectedly contained %q", tc.displayCode, got, a)
				}
			}
		})
	}
}

func TestGencatBusDuplicateSupersederScheduleAliasAndCodeFallback(t *testing.T) {
	prof := func(code string, pts ...[2]float64) *rtLineProfile {
		stops := make([]rtLineStop, len(pts))
		for i, p := range pts {
			stops[i] = rtLineStop{ID: code + "_" + itoa(i), Name: code + " Stop " + itoa(i), Lat: p[0], Lon: p[1]}
		}
		return &rtLineProfile{Code: code, Directions: []rtLineDirection{{Stops: stops, Geometry: pts}}}
	}

	t.Run("schedule alias overlap c15 to 845 and 120 to l0425", func(t *testing.T) {
		maresmePts := [][2]float64{{41.5385, 2.4450}, {41.5520, 2.4100}}
		lleidaPts := [][2]float64{{41.6176, 0.6200}, {41.5640, 0.5250}}
		distantPts := [][2]float64{{42.2660, 2.9610}, {42.2710, 2.9680}}

		idx := newDedicatedBusIndex()
		// Record the alias target codes directly so direct lookup on "c15"/"120" misses
		// and gencatBusDuplicateSuperseder must resolve via gencatBusScheduleAliases.
		recordDedicatedBus(idx, movAgencyID, "845", prof("845", maresmePts...))
		recordDedicatedBus(idx, movLleidaAgencyID, "L0425", prof("L0425", lleidaPts...))

		if w, dup := gencatBusDuplicateSuperseder("C-15", "", prof("C-15", maresmePts...), idx); !dup || w != movAgencyID {
			t.Errorf("alias c15->845: got (%q, %v), want (%q, true)", w, dup, movAgencyID)
		}
		if w, dup := gencatBusDuplicateSuperseder("120", "", prof("120", lleidaPts...), idx); !dup || w != movLleidaAgencyID {
			t.Errorf("alias 120->l0425: got (%q, %v), want (%q, true)", w, dup, movLleidaAgencyID)
		}
		if w, dup := gencatBusDuplicateSuperseder("C-15", "", prof("C-15", distantPts...), idx); dup {
			t.Errorf("distant alias c15 should not match 845, got (%q, %v)", w, dup)
		}
	})

	t.Run("busCatalogDuplicateSuperseder gencat_bus secondary code fallback", func(t *testing.T) {
		pts := [][2]float64{{41.4800, 2.2800}, {41.5100, 2.3100}}
		idx := newDedicatedBusIndex()
		recordDedicatedBus(idx, sagalesAgencyID, "L0885", prof("L0885", pts...))

		// displayCode "ALT9" does not match, so gencat_bus falls back to code "L0885".
		w, dup := busCatalogDuplicateSuperseder(gencatBusAgencyID, "L0885", "ALT9", "", prof("L0885", pts...), idx)
		if !dup || w != sagalesAgencyID {
			t.Errorf("gencat_bus secondary code fallback: got (%q, %v), want (%q, true)", w, dup, sagalesAgencyID)
		}
	})
}
