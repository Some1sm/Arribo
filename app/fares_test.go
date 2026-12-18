package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testFareTable(t *testing.T) {
	t.Helper()
	tbl, err := readFareTable(filepath.Join("..", "src", "data", "fares.json"))
	if err != nil {
		t.Fatal(err)
	}
	old := fares
	fares = tbl
	t.Cleanup(func() { fares = old })
}

func fareLegObj(mode, from, to, board, alight string) *Obj {
	o := O("lineId", "L1", "fromStop", O("name", from), "toStop", O("name", to), "boardAt", board, "alightAt", alight)
	if mode != "" {
		o.Set("mode", mode)
	}
	return o
}

func fareOf(t *testing.T, legs ...*Obj) *Obj {
	t.Helper()
	l := make([]any, len(legs))
	for i, x := range legs {
		l[i] = x
	}
	f, _ := itineraryFare(O("legs", l)).(*Obj)
	return f
}

func TestFareIntraMataroOneLeg(t *testing.T) {
	testFareTable(t)
	f := fareOf(t, fareLegObj("", "A", "B", "2026-11-24T10:00:00.000Z", "2026-11-24T10:15:00.000Z"))
	if f == nil {
		t.Fatal("no fare")
	}
	if p := f.ObjAt("cheapestSingle"); p.Num("price") != 1.7 || p.Str("product") != "mataro_single" {
		t.Errorf("single: %v", p)
	}
	if p := f.ObjAt("perTripWithTen"); p.Num("price") != 0.485 {
		t.Errorf("ten: %v", p)
	}
	var atm1, atmT float64
	for _, x := range f.Arr("options") {
		o := x.(*Obj)
		switch o.Str("product") {
		case "atm_single_1z":
			atm1 = o.Num("price")
		case "atm_t_casual_1z":
			atmT = o.Num("price")
		}
	}
	if atm1 != 2.9 || atmT != 1.3 {
		t.Errorf("atm alternatives %v %v", atm1, atmT)
	}
	if f.Str("note") != "preu orientatiu" || f.Str("validFrom") != "2026-01-15" || f.Str("currency") != "EUR" {
		t.Errorf("labels: %v", f)
	}
}

func TestFareIntraMataroTwoLegsOneTicket(t *testing.T) {
	testFareTable(t)
	f := fareOf(t,
		fareLegObj("", "A", "B", "2026-11-24T10:00:00.000Z", "2026-11-24T10:15:00.000Z"),
		fareLegObj("", "B", "C", "2026-11-24T10:25:00.000Z", "2026-11-24T10:45:00.000Z"))
	if p := f.ObjAt("cheapestSingle"); p.Num("price") != 1.7 || p.Num("tickets") != 1 {
		t.Errorf("one ticket expected: %v", p)
	}
	if f.Get("needsRevalidation") != false {
		t.Error("no revalidation inside 75 min")
	}
	f = fareOf(t,
		fareLegObj("", "A", "B", "2026-11-24T10:00:00.000Z", "2026-11-24T10:15:00.000Z"),
		fareLegObj("", "B", "C", "2026-11-24T11:30:00.000Z", "2026-11-24T11:45:00.000Z"))
	if p := f.ObjAt("cheapestSingle"); p.Num("tickets") != 2 || p.Num("price") != 3.4 {
		t.Errorf("two tickets expected after 75 min: %v", p)
	}
}

func TestFareRailKnownAndUnknownZones(t *testing.T) {
	testFareTable(t)
	f := fareOf(t, fareLegObj("rail", "Mataró", "Barcelona-Sants", "2026-11-24T10:00:00.000Z", "2026-11-24T10:45:00.000Z"))
	if f == nil {
		t.Fatal("no fare for Mataró - Sants")
	}
	if f.ObjAt("zones").Num("count") != 3 || f.ObjAt("cheapestSingle").Num("price") != 5.4 {
		t.Errorf("3 zones, 5.40 expected: %v", f)
	}
	if f.ObjAt("perTripWithTen").Num("price") != 3.47 {
		t.Errorf("T-casual 3 zones per trip: %v", f.ObjAt("perTripWithTen"))
	}
	// Sants -> Mataró: reverse pair, same count.
	if g := fareOf(t, fareLegObj("rail", "Barcelona-Sants", "Mataró", "2026-11-24T10:00:00.000Z", "2026-11-24T10:45:00.000Z")); g == nil || g.ObjAt("zones").Num("count") != 3 {
		t.Errorf("reverse: %v", g)
	}
	if fareOf(t, fareLegObj("rail", "Mataró", "Estació Desconeguda", "2026-11-24T10:00:00.000Z", "2026-11-24T10:45:00.000Z")) != nil {
		t.Error("unknown station must have no fare")
	}
	itin := O("legs", []any{fareLegObj("rail", "Mataró", "Nowhere", "2026-11-24T10:00:00.000Z", "2026-11-24T10:45:00.000Z")})
	if itineraryFare(itin) != nil {
		t.Error("unknown zone must give nil")
	}
}

func fareLegFull(mode, agency, lineCode, fromID, fromName, toID, toName, board, alight string) *Obj {
	o := O(
		"agencyId", agency,
		"lineId", lineCode,
		"lineCode", lineCode,
		"fromStop", O("id", fromID, "name", fromName),
		"toStop", O("id", toID, "name", toName),
		"boardAt", board,
		"alightAt", alight,
	)
	if mode != "" {
		o.Set("mode", mode)
	}
	return o
}

func TestFareAtmFullMatrixAndPrimeSectors(t *testing.T) {
	testFareTable(t)
	// FGC Bellaterra (2C') <-> Pl. Catalunya (1): prime sector counts as 1 zone from zone 1.
	f := fareOf(t, fareLegFull("rail", "fgc", "S2", "BT1", "Bellaterra", "PC1", "Pl. Catalunya",
		"2026-11-24T10:00:00.000Z", "2026-11-24T10:30:00.000Z"))
	if f == nil {
		t.Fatal("expected ATM fare for FGC Bellaterra -> Pl. Catalunya")
	}
	if f.ObjAt("zones").Num("count") != 1 || f.ObjAt("cheapestSingle").Num("price") != 2.9 {
		t.Errorf("prime sector 2C'->1 expected 1 zone / 2.90, got: %v", f)
	}
	// Mataró (3E) -> Girona (outside ATM): no sector -> nil.
	if g := fareOf(t, fareLegFull("rail", "rodalies", "RG1", "79500", "Mataró", "79300", "Girona",
		"2026-11-24T10:00:00.000Z", "2026-11-24T11:30:00.000Z")); g != nil {
		t.Errorf("outside-ATM station must return nil, got: %v", g)
	}
}

func TestFareBoundaryOverrideAppliesOnlyToMultiTrip(t *testing.T) {
	testFareTable(t)
	// Mataró (3E, 79500) <-> Cabrera de Mar - Vilassar de Mar (2E, 79412):
	// Matrix says 2 zones (BS2 = 4.15 €), but ROD_Z1 priority-1 gives TC1 (1.30 €/trip).
	// Use the real planner agencyId ("renfe_rodalies") to verify alias normalization.
	f := fareOf(t, fareLegFull("rail", "renfe_rodalies", "R1", "79500", "Mataró", "79412", "Cabrera de Mar - Vilassar de Mar",
		"2026-11-24T10:00:00.000Z", "2026-11-24T10:05:00.000Z"))
	if f == nil {
		t.Fatal("expected fare for Mataró -> Cabrera de Mar")
	}
	if f.ObjAt("zones").Num("count") != 2 {
		t.Errorf("matrix zones should remain 2, got %v", f.ObjAt("zones"))
	}
	if f.ObjAt("cheapestSingle").Num("price") != 4.15 {
		t.Errorf("single ticket should NOT get boundary override (expected 4.15), got %v", f.ObjAt("cheapestSingle"))
	}
	if f.ObjAt("perTripWithTen").Num("price") != 1.3 {
		t.Errorf("T-casual SHOULD get 1-zone boundary override (expected 1.30), got %v", f.ObjAt("perTripWithTen"))
	}
	if f.ObjAt("zones").Get("boundaryOneZoneMultiTrip") != true {
		t.Errorf("expected boundaryOneZoneMultiTrip=true for direct single-leg boundary trip, got %v", f.ObjAt("zones"))
	}
}

func TestFareOverridesNonIntegratedAerobusAndAirport(t *testing.T) {
	testFareTable(t)
	// Cremallera de Núria (FGC L1): stops sit in sector 7H, MUST NOT be priced with ATM.
	if f := fareOf(t, fareLegFull("rail", "fgc", "L1", "QL", "Queralbs", "NU", "Núria",
		"2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z")); f != nil {
		t.Errorf("Cremallera de Núria must not get ATM fare, got: %v", f)
	}
	// Rodalies RT1 (not in STI_Barcelona): must return nil with real agencyId "renfe_rodalies".
	if f := fareOf(t, fareLegFull("rail", "renfe_rodalies", "RT1", "79500", "Mataró", "71801", "Barcelona-Sants",
		"2026-11-24T10:00:00.000Z", "2026-11-24T10:45:00.000Z")); f != nil {
		t.Errorf("RT1 (non-STI) must return nil, got: %v", f)
	}
	// Aerobús A1: non-integrated 7.75 € single, no T-casual.
	ab := fareOf(t, fareLegFull("", "amb", "A1", "1", "Pl. Catalunya", "2", "Aeroport T1",
		"2026-11-24T10:00:00.000Z", "2026-11-24T10:35:00.000Z"))
	if ab == nil || ab.ObjAt("cheapestSingle").Num("price") != 7.75 || ab.Get("perTripWithTen") != nil {
		t.Errorf("Aerobús override expected 7.75 single / nil ten, got: %v", ab)
	}
	// Airport Metro L9 Sud: Bitllet Aeroport 5.90 €, T-casual not valid.
	am := fareOf(t, fareLegFull("rail", "tmb", "L9S", "1.901", "Aeroport T1", "1.111", "Zona Universitària",
		"2026-11-24T10:00:00.000Z", "2026-11-24T10:32:00.000Z"))
	if am == nil || am.ObjAt("cheapestSingle").Num("price") != 5.9 || am.Get("perTripWithTen") != nil {
		t.Errorf("Airport metro override expected 5.90 single / nil ten, got: %v", am)
	}
}

const syntheticFareTableJSON = `{
	"validFrom": "2026-01-01",
	"currency": "EUR",
	"sources": ["synthetic-test"],
	"atm": {
		"single": [2.9, 4.15, 5.4, 6.9, 8.5, 9.8, 11.2],
		"tCasual": [13.0, 25.5, 34.7, 44.5, 51.0, 54.0, 60.0],
		"tCasualTrips": 10,
		"tUsual": [22.0, 29.65, 41.6, 50.9, 58.35, 62.55, 68.0],
		"tJove": 44.0,
		"transfer": {
			"windowSeconds": [4500, 5400, 6300, 7200, 8100, 9000, 9900]
		}
	},
	"mataroBus": {
		"zone": 1,
		"sector": "3E",
		"single": 1.7,
		"singleTransferSeconds": 4500,
		"t10": 4.85,
		"t10Trips": 10
	},
	"overrides": {
		"aerobus": {
			"routes": ["A1", "A2"],
			"single": 7.75,
			"return": 13.45,
			"note": "Aerobús no integrat"
		},
		"airportMetro": {
			"lines": ["L9S"],
			"stopIds": ["1.901"],
			"stopNames": ["Aeroport T1"],
			"single": 5.9,
			"note": "Bitllet Aeroport"
		},
		"nonIntegratedRoutes": {
			"fgc": ["L1"]
		}
	},
	"sectorZones": {
		"1": { "1": 1, "2A": 2, "3A": 3 },
		"2A": { "2A": 1, "3A": 2 },
		"3A": { "3A": 1 }
	},
	"boundaryPairs": [
		["fgc:PC", "fgc:SC"],
		["rodalies:1001", "rodalies:1002"]
	],
	"boundaryNamePairs": [
		["estacio alfa", "estacio beta"]
	],
	"stopSectors": {
		"fgc:PC": "1",
		"fgc:SC": "2A",
		"rodalies:1001": "1",
		"rodalies:1002": "2A",
		"rodalies:1003": "3A",
		"rodalies:9999": "ISO"
	},
	"stations": {
		"estacio alfa": "1",
		"estacio beta": "2A",
		"estacio gamma": "3A"
	}
}`

func useSyntheticFareTable(t *testing.T, rawJSON string) *fareTable {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fares.json")
	if err := os.WriteFile(path, []byte(rawJSON), 0o600); err != nil {
		t.Fatalf("write synthetic fares: %v", err)
	}
	tbl, err := readFareTable(path)
	if err != nil {
		t.Fatalf("readFareTable synthetic: %v", err)
	}
	old := fares
	fares = tbl
	t.Cleanup(func() { fares = old })
	return tbl
}

func TestFareLoadAndReadTable(t *testing.T) {
	old := fares
	t.Cleanup(func() { fares = old })

	dir := t.TempDir()

	// 1. readFareTable: missing / unreadable path.
	missingPath := filepath.Join(dir, "missing.json")
	if _, err := readFareTable(missingPath); !os.IsNotExist(err) {
		t.Fatalf("expected not-exist error, got %v", err)
	}

	// 2. readFareTable: malformed JSON.
	badJSONPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badJSONPath, []byte(`{"atm":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readFareTable(badJSONPath); err == nil {
		t.Fatal("expected JSON unmarshal error for malformed file")
	}

	// 3. readFareTable: invalid ATM slice lengths.
	shortSlicePath := filepath.Join(dir, "short.json")
	shortJSON := `{"atm":{"single":[2.9],"tCasual":[13.0,25.5,34.7,44.5,51.0,54.0,60.0],"transfer":{"windowSeconds":[4500,5400,6300,7200,8100,9000,9900]}}}`
	if err := os.WriteFile(shortSlicePath, []byte(shortJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readFareTable(shortSlicePath); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("expected os.ErrInvalid for short ATM slices, got %v", err)
	}

	// 4. loadFares: missing file leaves global fares untouched.
	fares = nil
	loadFares(missingPath)
	if fares != nil {
		t.Fatal("loadFares on missing file must leave fares nil")
	}

	// 5. loadFares: malformed file logs error and leaves global fares untouched.
	loadFares(badJSONPath)
	if fares != nil {
		t.Fatal("loadFares on malformed file must leave fares nil")
	}

	// 6. loadFares: valid file populates global fares and derived maps.
	validPath := filepath.Join(dir, "valid.json")
	if err := os.WriteFile(validPath, []byte(syntheticFareTableJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	loadFares(validPath)
	if fares == nil {
		t.Fatal("loadFares on valid file must set global fares")
	}
	if fares.Currency != "EUR" || !fares.aerobusRouteSet["A1"] || !fares.nonIntegratedSet["fgc:L1"] {
		t.Errorf("unexpected loaded fare table derived sets: %+v", fares)
	}
}

func TestFareLookupFallbacks(t *testing.T) {
	tbl := useSyntheticFareTable(t, syntheticFareTableJSON)

	// sectorZoneCount: direct, reverse-only, and missing.
	if n, ok := tbl.sectorZoneCount("1", "2A"); !ok || n != 2 {
		t.Errorf("direct sectorZoneCount(1, 2A) = (%d, %v), want (2, true)", n, ok)
	}
	if n, ok := tbl.sectorZoneCount("3A", "1"); !ok || n != 3 {
		t.Errorf("reverse sectorZoneCount(3A, 1) = (%d, %v), want (3, true)", n, ok)
	}
	if n, ok := tbl.sectorZoneCount("1", "ISO"); ok || n != 0 {
		t.Errorf("missing sectorZoneCount(1, ISO) = (%d, %v), want (0, false)", n, ok)
	}

	// stopSector: exact key, FGC trailing-digit stripping, station-name fallback, unknown.
	if sec, ok := tbl.stopSector("fgc", "PC", ""); !ok || sec != "1" {
		t.Errorf("exact stopSector = (%q, %v), want (1, true)", sec, ok)
	}
	if sec, ok := tbl.stopSector("FGC", "PC12", "Unknown Name"); !ok || sec != "1" {
		t.Errorf("FGC digit-stripped stopSector = (%q, %v), want (1, true)", sec, ok)
	}
	if sec, ok := tbl.stopSector("fgc", "UNKNOWN", "Estació Alfa"); !ok || sec != "1" {
		t.Errorf("station-name fallback stopSector = (%q, %v), want (1, true)", sec, ok)
	}
	if sec, ok := tbl.stopSector("fgc", "NOPE", "No Such Station"); ok || sec != "" {
		t.Errorf("unknown stopSector = (%q, %v), want ('', false)", sec, ok)
	}

	// isBoundaryPair: direct stop IDs, FGC trailing-digit stripping (both ends), station-name fallback, false.
	if !tbl.isBoundaryPair("rodalies", "1001", "", "rodalies", "1002", "") {
		t.Error("expected direct stop-ID boundary pair")
	}
	if !tbl.isBoundaryPair("fgc", "PC1", "", "fgc", "SC2", "") {
		t.Error("expected FGC digit-stripped boundary pair")
	}
	if !tbl.isBoundaryPair("rodalies", "UNKNOWN1", "Estació Alfa", "rodalies", "UNKNOWN2", "Estació Beta") {
		t.Error("expected station-name fallback boundary pair")
	}
	if tbl.isBoundaryPair("rodalies", "1001", "Estació Alfa", "rodalies", "1003", "Estació Gamma") {
		t.Error("non-boundary pair must return false")
	}

	// legZones: known stops whose sectors have no matrix entry.
	if _, _, _, _, ok := tbl.legZones("rodalies", "1001", "", "rodalies", "9999", ""); ok {
		t.Error("expected legZones ok=false when sector matrix entry is missing")
	}

	// isAerobusLeg: empty lineCode, unknown route, valid agencies, wrong agency.
	if tbl.isAerobusLeg(fareLeg{agency: "amb", lineCode: ""}) {
		t.Error("empty lineCode must not match Aerobús")
	}
	if tbl.isAerobusLeg(fareLeg{agency: "amb", lineCode: "H10"}) {
		t.Error("non-Aerobús lineCode must not match")
	}
	if !tbl.isAerobusLeg(fareLeg{agency: "aerobus", lineCode: "a1"}) {
		t.Error("aerobus A1 must match")
	}
	if tbl.isAerobusLeg(fareLeg{agency: "tmb", lineCode: "A1"}) {
		t.Error("tmb agency must not match Aerobús")
	}

	// isAirportMetroLeg: stop-name fallback and L9S / L9 Sud fallback for non-TMB agency.
	if !tbl.isAirportMetroLeg(fareLeg{agency: "tmb", fromID: "unknown", fromName: "Aeroport T1"}) {
		t.Error("expected stop-name fallback to match Airport Metro")
	}
	if !tbl.isAirportMetroLeg(fareLeg{agency: "other_op", lineCode: "L9S", toID: "1.901"}) {
		t.Error("expected L9S lineCode fallback to match Airport Metro")
	}
	if !tbl.isAirportMetroLeg(fareLeg{agency: "other_op", lineCode: "L9 Sud", toName: "Aeroport T1"}) {
		t.Error("expected L9 Sud lineCode fallback to match Airport Metro")
	}
	if tbl.isAirportMetroLeg(fareLeg{agency: "other_op", lineCode: "L1", toID: "1.901"}) {
		t.Error("non-TMB non-L9S leg must not match Airport Metro")
	}
}

func TestFareLegsOfAndMultiLegItinerary(t *testing.T) {
	// nil global fares must return nil.
	old := fares
	fares = nil
	if got := itineraryFare(O("legs", []any{})); got != nil {
		t.Fatalf("expected nil fare when fares is nil, got %v", got)
	}
	fares = old

	tbl := useSyntheticFareTable(t, syntheticFareTableJSON)

	// fareLegsOf: empty legs, non-object element, invalid timestamps, lineId fallback.
	if _, ok := fareLegsOf(O("legs", []any{})); ok {
		t.Error("empty legs must return ok=false")
	}
	if _, ok := fareLegsOf(O("legs", []any{"not-an-object"})); ok {
		t.Error("non-object leg must return ok=false")
	}
	if _, ok := fareLegsOf(O("legs", []any{
		O("boardAt", "not-a-date", "alightAt", "2026-11-24T10:15:00.000Z"),
	})); ok {
		t.Error("invalid boardAt must return ok=false")
	}
	if _, ok := fareLegsOf(O("legs", []any{
		O("boardAt", "2026-11-24T10:00:00.000Z", "alightAt", "bad-date"),
	})); ok {
		t.Error("invalid alightAt must return ok=false")
	}
	if got := itineraryFare(O("legs", []any{"bad"})); got != nil {
		t.Errorf("itineraryFare with malformed leg must return nil, got %v", got)
	}
	parsed, ok := fareLegsOf(O("legs", []any{
		O("mode", "rail", "lineCode", "", "lineId", "R1", "boardAt", "2026-11-24T10:00:00.000Z", "alightAt", "2026-11-24T10:10:00.000Z"),
	}))
	if !ok || len(parsed) != 1 || parsed[0].lineCode != "R1" {
		t.Fatalf("expected lineId fallback to R1, got %+v (ok=%v)", parsed, ok)
	}

	// Mixed Aerobús + non-Aerobús -> nil.
	if got := fareOf(t,
		fareLegFull("", "amb", "A1", "1", "Stop A", "2", "Stop B", "2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("", mataroAgency.ID, "L1", "3", "Stop B", "4", "Stop C", "2026-11-24T10:25:00.000Z", "2026-11-24T10:40:00.000Z"),
	); got != nil {
		t.Errorf("mixed Aerobús itinerary must return nil, got %v", got)
	}

	// Multi-leg Airport Metro -> nil.
	if got := fareOf(t,
		fareLegFull("rail", "tmb", "L9S", "1.901", "Aeroport T1", "1.111", "Zona U", "2026-11-24T10:00:00.000Z", "2026-11-24T10:30:00.000Z"),
		fareLegFull("rail", "rodalies", "R1", "1001", "Estació Alfa", "1002", "Estació Beta", "2026-11-24T10:40:00.000Z", "2026-11-24T10:55:00.000Z"),
	); got != nil {
		t.Errorf("multi-leg Airport Metro must return nil, got %v", got)
	}

	// Mixed rail + bus -> nil.
	if got := fareOf(t,
		fareLegFull("rail", "rodalies", "R1", "1001", "Estació Alfa", "1002", "Estació Beta", "2026-11-24T10:00:00.000Z", "2026-11-24T10:15:00.000Z"),
		fareLegFull("", mataroAgency.ID, "L1", "1", "Stop A", "2", "Stop B", "2026-11-24T10:20:00.000Z", "2026-11-24T10:35:00.000Z"),
	); got != nil {
		t.Errorf("mixed rail-bus itinerary must return nil, got %v", got)
	}

	// Non-Mataró bus agency -> nil.
	if got := fareOf(t,
		fareLegFull("", "amb", "H10", "1", "Stop A", "2", "Stop B", "2026-11-24T10:00:00.000Z", "2026-11-24T10:15:00.000Z"),
	); got != nil {
		t.Errorf("non-Mataró bus must return nil, got %v", got)
	}

	// Multi-leg rail within transfer window:
	// Leg 1: 1001 (1) -> 1002 (2A) = 2 zones (single 4.15, boundary 1-zone T-casual 1.30)
	// Leg 2: 1002 (2A) -> 1003 (3A) = 2 zones (single 4.15, T-casual 2.55)
	// Total origin->dest: 1001 (1) -> 1003 (3A) = 3 zones (window 6300s = 105m, T-casual 3.47).
	inWin := fareOf(t,
		fareLegFull("rail", "rodalies", "R1", "1001", "Estació Alfa", "1002", "Estació Beta", "2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("rail", "rodalies", "R2", "1002", "Estació Beta", "1003", "Estació Gamma", "2026-11-24T10:30:00.000Z", "2026-11-24T10:50:00.000Z"),
	)
	if inWin == nil {
		t.Fatal("expected fare for 2-leg rail journey within window")
	}
	if s := inWin.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 8.3 || s.Num("tickets") != 2 || s.Str("note") != "un bitllet per tram" {
		t.Errorf("multi-leg single = %v, want 8.30 / 2 tickets", s)
	}
	if ten := inWin.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 3.47 || ten.Num("tickets") != 1 {
		t.Errorf("in-window T-casual = %v, want 3.47 / 1 ticket", ten)
	}
	if inWin.Get("needsRevalidation") != false {
		t.Error("expected needsRevalidation=false inside transfer window")
	}

	// Multi-leg rail outside transfer window (span 120 min > 105 min):
	// Needs revalidation; T-casual sums per-leg (leg 1 boundary -> 1.30, leg 2 2-zone -> 2.55 => 3.85).
	outWin := fareOf(t,
		fareLegFull("rail", "rodalies", "R1", "1001", "Estació Alfa", "1002", "Estació Beta", "2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("rail", "rodalies", "R2", "1002", "Estació Beta", "1003", "Estació Gamma", "2026-11-24T12:00:00.000Z", "2026-11-24T12:20:00.000Z"),
	)
	if outWin == nil {
		t.Fatal("expected fare for 2-leg rail journey outside window")
	}
	if outWin.Get("needsRevalidation") != true {
		t.Error("expected needsRevalidation=true outside transfer window")
	}
	if ten := outWin.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 3.85 || ten.Num("tickets") != 2 {
		t.Errorf("out-of-window T-casual = %v, want 3.85 / 2 tickets", ten)
	}

	// Multi-leg rail with unknown intermediate stop:
	// Any unknown leg endpoint must return nil (never guess from outer endpoints alone).
	if unkIn := fareOf(t,
		fareLegFull("rail", "rodalies", "R1", "1001", "Estació Alfa", "NOPE", "Unknown Mid", "2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("rail", "rodalies", "R2", "NOPE", "Unknown Mid", "1003", "Estació Gamma", "2026-11-24T10:30:00.000Z", "2026-11-24T10:50:00.000Z"),
	); unkIn != nil {
		t.Errorf("expected nil fare for in-window journey with unknown intermediate stop, got %v", unkIn)
	}

	// Outside window with unknown intermediate stop -> nil.
	if unkOut := fareOf(t,
		fareLegFull("rail", "rodalies", "R1", "1001", "Estació Alfa", "NOPE", "Unknown Mid", "2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("rail", "rodalies", "R2", "NOPE", "Unknown Mid", "1003", "Estació Gamma", "2026-11-24T12:00:00.000Z", "2026-11-24T12:20:00.000Z"),
	); unkOut != nil {
		t.Errorf("expected nil fare for out-of-window journey with unknown intermediate leg, got %v", unkOut)
	}

	// Zero-price override guards.
	tbl.Overrides.Aerobus.Single = 0
	if got := fareOf(t, fareLegFull("", "amb", "A1", "1", "A", "2", "B", "2026-11-24T10:00:00.000Z", "2026-11-24T10:30:00.000Z")); got != nil {
		t.Errorf("zero-price Aerobús override must return nil, got %v", got)
	}
	tbl.Overrides.AirportMetro.Single = 0
	if got := fareOf(t, fareLegFull("rail", "tmb", "L9S", "1.901", "Aeroport T1", "1.111", "Zona U", "2026-11-24T10:00:00.000Z", "2026-11-24T10:30:00.000Z")); got != nil {
		t.Errorf("zero-price Airport Metro override must return nil, got %v", got)
	}
}

func TestFareMultiLegMaxZoneSpanAndBoundaryDetour(t *testing.T) {
	testFareTable(t)

	// 1. Cross-corridor Zone 1 transfer:
	// Mataró (79500, 3E) -> Barcelona-El Clot (79009, 1) -> Granollers Centre (79100, 3D).
	// Outer endpoints 3E->3D are 2 zones, but transferring via Zone 1 requires 3 zones
	// (3.47 EUR T-casual, 105-minute transfer window, 5.40 + 5.40 = 10.80 EUR single).
	cross := fareOf(t,
		fareLegFull("rail", "renfe_rodalies", "R1", "79500", "Mataró", "79009", "Barcelona-El Clot",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:35:00.000Z"),
		fareLegFull("rail", "renfe_rodalies", "R2N", "79009", "Barcelona-El Clot", "79100", "Granollers Centre",
			"2026-11-24T10:45:00.000Z", "2026-11-24T11:10:00.000Z"),
	)
	if cross == nil {
		t.Fatal("expected fare for Mataró -> El Clot -> Granollers Centre")
	}
	if z := cross.ObjAt("zones"); z == nil || z.Num("count") != 3 || z.Str("from") != "3E" || z.Str("to") != "3D" {
		t.Errorf("cross-corridor zones = %v, want count=3 from=3E to=3D", z)
	}
	if ten := cross.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 3.47 || ten.Num("tickets") != 1 {
		t.Errorf("cross-corridor T-casual = %v, want 3.47 / 1 ticket", ten)
	}
	if cross.Num("transferWindowMinutes") != 105 {
		t.Errorf("cross-corridor transferWindowMinutes = %v, want 105", cross.Num("transferWindowMinutes"))
	}
	if s := cross.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 10.8 || s.Num("tickets") != 2 {
		t.Errorf("cross-corridor single = %v, want 10.80 / 2 tickets", s)
	}
	if cross.ObjAt("zones").Has("boundaryOneZoneMultiTrip") {
		t.Errorf("cross-corridor must not set boundaryOneZoneMultiTrip, got %v", cross.ObjAt("zones"))
	}

	// 2. Multi-leg detour between boundary-pair stations:
	// Mataró (79500, 3E) -> Barcelona-Sants (71801, 1) -> Cabrera de Mar (79412, 2E).
	// Must return 3 zones (3.47 EUR T-casual, 105 min window, 5.40 + 4.15 = 9.55 EUR single)
	// and must NOT apply the 1-zone boundary override.
	detour := fareOf(t,
		fareLegFull("rail", "renfe_rodalies", "R1", "79500", "Mataró", "71801", "Barcelona-Sants",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:45:00.000Z"),
		fareLegFull("rail", "renfe_rodalies", "R1", "71801", "Barcelona-Sants", "79412", "Cabrera de Mar - Vilassar de Mar",
			"2026-11-24T10:55:00.000Z", "2026-11-24T11:35:00.000Z"),
	)
	if detour == nil {
		t.Fatal("expected fare for Mataró -> Barcelona-Sants -> Cabrera de Mar")
	}
	if z := detour.ObjAt("zones"); z == nil || z.Num("count") != 3 || z.Has("boundaryOneZoneMultiTrip") {
		t.Errorf("boundary detour zones = %v, want count=3 without boundaryOneZoneMultiTrip", z)
	}
	if ten := detour.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 3.47 || ten.Num("tickets") != 1 {
		t.Errorf("boundary detour T-casual = %v, want 3.47 / 1 ticket", ten)
	}
	if detour.Num("transferWindowMinutes") != 105 {
		t.Errorf("boundary detour transferWindowMinutes = %v, want 105", detour.Num("transferWindowMinutes"))
	}
	if s := detour.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 9.55 || s.Num("tickets") != 2 {
		t.Errorf("boundary detour single = %v, want 9.55 / 2 tickets", s)
	}

	// 3. Unknown intermediate transfer stop with real table -> nil.
	if unk := fareOf(t,
		fareLegFull("rail", "renfe_rodalies", "R1", "79500", "Mataró", "99999", "Estació Desconeguda",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("rail", "renfe_rodalies", "R2N", "99999", "Estació Desconeguda", "79100", "Granollers Centre",
			"2026-11-24T10:30:00.000Z", "2026-11-24T10:55:00.000Z"),
	); unk != nil {
		t.Errorf("unknown intermediate transfer station must return nil, got %v", unk)
	}
}
