package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func allRegisteredCatalogOperators() []operatorInfo {
	all := make([]operatorInfo, 0, 24)
	all = append(all, reportOperators...)
	all = append(all, movOperator, ambOperator, tramTbxOperator, tramTbsOperator, tmbOperator, sagalesOperator, gironaOperator, emtTarragonaOperator, reusOperator)
	all = append(all, cataloniaUrbanOperators...)
	all = append(all, moventisNapOperators...)
	all = append(all, movVallesOperator, gencatBusOperator)
	return all
}

func TestCanonicalOperatorProvenanceContract(t *testing.T) {
	validRealtime := map[string]bool{
		catalogRealtimeGPS:       true,
		catalogRealtimePositions: true,
		catalogRealtimeEstimated: true,
		catalogRealtimePredicted: true,
		catalogRealtimeTimetable: true,
	}
	validPositions := map[string]bool{
		catalogPositionsGPS:       true,
		catalogPositionsPositions: true,
		catalogPositionsEstimated: true,
		catalogPositionsNone:      true,
	}

	// 1. Mataró catalogOperators() uses canonical provenance.
	mataroOps := catalogOperators([]any{O("id", "1")})
	if len(mataroOps) != 1 {
		t.Fatalf("catalogOperators returned %d ops, want 1", len(mataroOps))
	}
	mataroOp := mataroOps[0].(*Obj)
	if got := mataroOp.Str("realtime"); got != catalogRealtimeGPS {
		t.Fatalf("mataro realtime = %q, want %q", got, catalogRealtimeGPS)
	}
	if got := mataroOp.Str("positions"); got != catalogPositionsGPS {
		t.Fatalf("mataro positions = %q, want %q", got, catalogPositionsGPS)
	}

	// 2. Every registered operator maps to canonical tokens.
	for _, info := range allRegisteredCatalogOperators() {
		prov := operatorProvenanceFor(info)
		if !validRealtime[prov.Realtime] {
			t.Errorf("operator %q has non-canonical realtime token %q", info.ID, prov.Realtime)
		}
		if !validPositions[prov.Positions] {
			t.Errorf("operator %q has non-canonical positions value %q", info.ID, prov.Positions)
		}
		if got := catalogRealtime(info); got != prov.Realtime {
			t.Errorf("catalogRealtime(%q) = %q, want %q", info.ID, got, prov.Realtime)
		}
	}

	// 3. railCatalog() emits positions="estimated" for TMB, TRAM TBX, and TRAM TBS,
	//    and canonical realtime tokens for all operators.
	mkSimpleOp := func(agencyID, mode, code string) *rtCatalogOp {
		return &rtCatalogOp{
			AgencyID: agencyID,
			Mode:     mode,
			Lines:    []rtRoute{{Code: code, Name: code}},
			Profiles: map[string]*rtLineProfile{
				code: {
					Code: code,
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Headsign:    "End",
						Stops: []rtLineStop{
							{ID: "S1", Name: "Start", Lat: 41.38, Lon: 2.17},
							{ID: "S2", Name: "End", Lat: 41.39, Lon: 2.18},
						},
					}},
				},
			},
		}
	}
	setTestRTCatalogOp(t, tmbAgencyID, mkSimpleOp(tmbAgencyID, "metro", "L1"))
	setTestRTCatalogOp(t, tramTbxAgencyID, mkSimpleOp(tramTbxAgencyID, "tram", "T1"))
	setTestRTCatalogOp(t, tramTbsAgencyID, mkSimpleOp(tramTbsAgencyID, "tram", "T4"))
	setTestRTCatalogOp(t, "renfe_rodalies", mkSimpleOp("renfe_rodalies", "rail", "R1"))
	setTestRTCatalogOp(t, "fgc", mkSimpleOp("fgc", "rail", "S1"))
	setTestRTCatalogOp(t, emtTarragonaAgencyID, mkSimpleOp(emtTarragonaAgencyID, "bus", "L8"))

	_, ops := railCatalog()
	byID := map[string]*Obj{}
	for _, raw := range ops {
		o := raw.(*Obj)
		byID[o.Str("id")] = o
		if !validRealtime[o.Str("realtime")] {
			t.Errorf("railCatalog operator %q emitted non-canonical realtime %q", o.Str("id"), o.Str("realtime"))
		}
		if !validPositions[o.Str("positions")] {
			t.Errorf("railCatalog operator %q emitted non-canonical positions %q", o.Str("id"), o.Str("positions"))
		}
	}

	for _, id := range []string{tmbAgencyID, tramTbxAgencyID, tramTbsAgencyID} {
		o := byID[id]
		if o == nil {
			t.Fatalf("railCatalog missing operator %q", id)
		}
		if got := o.Str("positions"); got != catalogPositionsEstimated {
			t.Errorf("railCatalog %q positions = %q, want %q", id, got, catalogPositionsEstimated)
		}
		if got := o.Str("realtime"); got != catalogRealtimePredicted {
			t.Errorf("railCatalog %q realtime = %q, want %q", id, got, catalogRealtimePredicted)
		}
	}
	for _, id := range []string{"renfe_rodalies", "fgc"} {
		o := byID[id]
		if o == nil {
			t.Fatalf("railCatalog missing operator %q", id)
		}
		if got := o.Str("positions"); got != catalogPositionsPositions {
			t.Errorf("railCatalog %q positions = %q, want %q", id, got, catalogPositionsPositions)
		}
		if got := o.Str("realtime"); got != catalogRealtimePositions {
			t.Errorf("railCatalog %q realtime = %q, want %q", id, got, catalogRealtimePositions)
		}
	}
	if o := byID[emtTarragonaAgencyID]; o == nil || o.Str("realtime") != catalogRealtimeTimetable || o.Str("positions") != catalogPositionsNone {
		t.Errorf("railCatalog emt_tarragona = %v, want realtime=timetable positions=none", o)
	}

	// 4. Cross-layer contract: sources.js and landing-catalog.js must reference every canonical token.
	sourcesBytes, err := os.ReadFile(filepath.Join("..", "public", "js", "screens", "sources", "sources.js"))
	if err != nil {
		t.Fatalf("read sources.js: %v", err)
	}
	landingBytes, err := os.ReadFile(filepath.Join("..", "public", "js", "screens", "main", "landing-catalog.js"))
	if err != nil {
		t.Fatalf("read landing-catalog.js: %v", err)
	}
	sourcesSrc := string(sourcesBytes)
	landingSrc := string(landingBytes)
	for _, token := range []string{
		catalogRealtimeGPS,
		catalogRealtimePositions,
		catalogRealtimeEstimated,
		catalogRealtimePredicted,
		catalogRealtimeTimetable,
	} {
		if !strings.Contains(sourcesSrc, "case '"+token+"':") {
			t.Errorf("sources.js missing switch case for canonical realtime token %q", token)
		}
		if !strings.Contains(landingSrc, "'"+token+"'") {
			t.Errorf("landing-catalog.js missing canonical realtime token %q", token)
		}
	}
}

func TestTMBMetroAndBusLineProvenance(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	op := &rtCatalogOp{
		AgencyID: tmbAgencyID,
		Mode:     "metro",
		Lines: []rtRoute{
			{Code: "L1", Name: "Hospital de Bellvitge - Fondo", RouteType: 1},
			{Code: "H12", Name: "Gornal - Besòs/Verneda", RouteType: 3},
		},
		Profiles: map[string]*rtLineProfile{
			"L1": {
				Code: "L1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Fondo",
					Stops: []rtLineStop{
						{ID: "1.111", Name: "Catalunya", Lat: 41.387, Lon: 2.170},
						{ID: "1.112", Name: "Urquinaona", Lat: 41.389, Lon: 2.173},
					},
					Geometry: [][2]float64{{41.387, 2.170}, {41.389, 2.173}},
				}},
			},
			"H12": {
				Code: "H12",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Besòs",
					Stops: []rtLineStop{
						{ID: "2.108", Name: "Gran Via", Lat: 41.385, Lon: 2.165},
						{ID: "2.109", Name: "Tetuan", Lat: 41.394, Lon: 2.175},
					},
					Geometry: [][2]float64{{41.385, 2.165}, {41.394, 2.175}},
				}},
			},
		},
	}

	feeds := []trainFeed{{
		info: tmbOperator,
		snap: &rtSnapshot{
			FetchedAt:     now.Add(-5 * time.Second),
			FeedTimestamp: uint64(now.Add(-5 * time.Second).Unix()),
			Vehicles: []rtVehicle{{
				VehicleID:   "L1-0-1",
				LineCode:    "L1",
				DirectionID: 0,
				Lat:         41.388,
				Lon:         2.171,
				ObservedAt:  now.Add(-5 * time.Second).Unix(),
			}},
		},
	}}

	resMetro := railLineDetails(tmbOperator, op, "L1", "0", feeds, now)
	rdMetro := resMetro.ObjAt("railData")
	if rdMetro.Get("positionsEstimated") != true {
		t.Fatalf("TMB Metro L1 positionsEstimated = %v, want true", rdMetro.Get("positionsEstimated"))
	}
	if got := rdMetro.Str("source"); got != "metro_predictions" {
		t.Fatalf("TMB Metro L1 source = %q, want metro_predictions", got)
	}
	metroVehs := resMetro.Arr("activeBuses")
	if len(metroVehs) != 1 {
		t.Fatalf("TMB Metro L1 activeBuses len = %d, want 1", len(metroVehs))
	}
	v0 := metroVehs[0].(*Obj)
	if v0.Get("isEstimated") != true || v0.Get("isRealTime") != false || v0.Str("positionSource") != "metro_predictions" {
		t.Fatalf("TMB Metro L1 vehicle provenance mismatch: %s", toJSON(v0))
	}

	resBus := railLineDetails(tmbOperator, op, "H12", "0", feeds, now)
	rdBus := resBus.ObjAt("railData")
	if rdBus.Get("positionsEstimated") != true {
		t.Fatalf("TMB Bus H12 positionsEstimated = %v, want true", rdBus.Get("positionsEstimated"))
	}
	if got := rdBus.Str("source"); got != "tmb_bus_predictions" {
		t.Fatalf("TMB Bus H12 source = %q, want tmb_bus_predictions", got)
	}
}

func TestAMBOperatorProvenanceRuntimeToggle(t *testing.T) {
	prevAmb := ambVehLive.Load()
	t.Cleanup(func() { ambVehLive.Store(prevAmb) })

	ambOp := &rtCatalogOp{
		AgencyID: ambAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "L80", Name: "Gavà - Barcelona"}},
		Profiles: map[string]*rtLineProfile{
			"L80": {
				Code: "L80",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Barcelona",
					Stops: []rtLineStop{
						{ID: "S1", Name: "Gavà", Lat: 41.306, Lon: 2.001},
						{ID: "S2", Name: "Pl. Espanya", Lat: 41.375, Lon: 2.149},
					},
				}},
			},
		},
	}
	setTestRTCatalogOp(t, ambAgencyID, ambOp)

	findAmbCatalogOp := func() *Obj {
		t.Helper()
		_, ops := railCatalog()
		for _, raw := range ops {
			o := raw.(*Obj)
			if o.Str("id") == ambAgencyID {
				return o
			}
		}
		t.Fatalf("railCatalog missing %q", ambAgencyID)
		return nil
	}

	// 1. AMB vehicle poller disabled (ambVehLive == nil).
	ambVehLive.Store(nil)
	if ambVehiclesActive() {
		t.Fatalf("ambVehiclesActive() = true when ambVehLive is nil, want false")
	}
	provOff := operatorProvenanceFor(ambOperator)
	if provOff.Realtime != catalogRealtimePredicted || provOff.Positions != catalogPositionsNone || provOff.RailPositionSource != "amb_predictions" {
		t.Fatalf("operatorProvenanceFor(amb) when off = %+v, want realtime=predicted positions=none source=amb_predictions", provOff)
	}
	if catOff := findAmbCatalogOp(); catOff.Str("realtime") != catalogRealtimePredicted || catOff.Str("positions") != catalogPositionsNone {
		t.Fatalf("railCatalog amb when off = %s, want realtime=predicted positions=none", toJSON(catOff))
	}

	// 2. AMB vehicle poller enabled (ambVehLive != nil).
	ambVehLive.Store(&ambVehPoller{})
	if !ambVehiclesActive() {
		t.Fatalf("ambVehiclesActive() = false when ambVehLive is non-nil, want true")
	}
	provOn := operatorProvenanceFor(ambOperator)
	if provOn.Realtime != catalogRealtimeGPS || provOn.Positions != catalogPositionsGPS || provOn.RailPositionSource != "amb_gps_unofficial" {
		t.Fatalf("operatorProvenanceFor(amb) when on = %+v, want realtime=gps positions=gps source=amb_gps_unofficial", provOn)
	}
	if catOn := findAmbCatalogOp(); catOn.Str("realtime") != catalogRealtimeGPS || catOn.Str("positions") != catalogPositionsGPS {
		t.Fatalf("railCatalog amb when on = %s, want realtime=gps positions=gps", toJSON(catOn))
	}
}
