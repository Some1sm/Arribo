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

	// Verify colliding display codes stay distinct with clean names and colors.
	want := []struct {
		key, disp, name, color string
	}{
		{"0101", "e1", "Sabadell - Barcelona", "#7CBA07"},
		{"0102", "e1", "Tarragona - El Vendrell", "#7CBA07"},
		{"0201", "L1", "Urbà de Cambrils", "#E85D04"},
		{"0202", "L1", "Urbà de Berga", "#002F6C"},
		{"0502", "502", "Granollers - Cardedeu", "#002F6C"},
		{"0503", "502", "Girona - Banyoles", "#C8102E"},
		{"0901", "Clic.cat", "Moianès Nord", "#002F6C"},
		{"0902", "Clic.cat", "Garrotxa Sud", "#C8102E"},
		{"0211", "e9", "Barcelona - Caldes de Montbui", "#7CBA07"},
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
