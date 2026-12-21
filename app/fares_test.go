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
	am := fareOf(t, fareLegFull("metro", "tmb", "L9S", "1.901", "Aeroport T1", "1.111", "Zona Universitària",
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
			"lines": ["L9S", "L9 Sud"],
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
	if fares.Currency != "EUR" || !fares.aerobusRouteSet["A1"] || !fares.nonIntegratedSet["fgc:L1"] || !fares.airportMetroLineSet["L9S"] || !fares.airportMetroLineSet["L9 SUD"] {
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

	// isAirportMetroLeg: stop-name fallback, configured line matching, and mode guards.
	if !tbl.isAirportMetroLeg(fareLeg{mode: "metro", agency: "tmb", lineCode: "L9S", fromID: "unknown", fromName: "Aeroport T1"}) {
		t.Error("expected stop-name fallback with L9S to match Airport Metro")
	}
	if tbl.isAirportMetroLeg(fareLeg{agency: "tmb", fromID: "unknown", fromName: "Aeroport T1"}) {
		t.Error("tmb leg without matching lineCode must not match Airport Metro")
	}
	if tbl.isAirportMetroLeg(fareLeg{mode: "bus", agency: "tmb", lineCode: "46", toName: "Aeroport T1"}) {
		t.Error("TMB Bus 46 to Aeroport T1 must not match Airport Metro")
	}
	if tbl.isAirportMetroLeg(fareLeg{mode: "bus", agency: "tmb", lineCode: "L9S", toID: "1.901"}) {
		t.Error("bus mode must never match Airport Metro even with L9S lineCode")
	}
	if tbl.isAirportMetroLeg(fareLeg{mode: "tram", agency: "tmb", lineCode: "L9S", toID: "1.901"}) {
		t.Error("tram mode must never match Airport Metro")
	}
	if !tbl.isAirportMetroLeg(fareLeg{agency: "other_op", lineCode: " l9s ", toID: "1.901"}) {
		t.Error("expected trimmed/uppercased L9S lineCode to match Airport Metro")
	}
	if !tbl.isAirportMetroLeg(fareLeg{agency: "other_op", lineCode: "L9 Sud", toName: "Aeroport T1"}) {
		t.Error("expected L9 Sud lineCode to match Airport Metro")
	}
	if tbl.isAirportMetroLeg(fareLeg{agency: "other_op", lineCode: "L1", toID: "1.901"}) {
		t.Error("non-L9S leg must not match Airport Metro")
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
	// Leg 1: 1001 (1) -> 1002 (2A) = 2 zones (boundary 1-zone T-casual 1.30)
	// Leg 2: 1002 (2A) -> 1003 (3A) = 2 zones (T-casual 2.55)
	// Total origin->dest: 1001 (1) -> 1003 (3A) = 3 zones (window 6300s = 105m, T-casual 3.47, single 5.40 / 1 ticket).
	inWin := fareOf(t,
		fareLegFull("rail", "rodalies", "R1", "1001", "Estació Alfa", "1002", "Estació Beta", "2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("rail", "rodalies", "R2", "1002", "Estació Beta", "1003", "Estació Gamma", "2026-11-24T10:30:00.000Z", "2026-11-24T10:50:00.000Z"),
	)
	if inWin == nil {
		t.Fatal("expected fare for 2-leg rail journey within window")
	}
	if s := inWin.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 5.4 || s.Num("tickets") != 1 || s.Has("note") {
		t.Errorf("multi-leg single = %v, want 5.40 / 1 ticket / no note", s)
	}
	if ten := inWin.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 3.47 || ten.Num("tickets") != 1 {
		t.Errorf("in-window T-casual = %v, want 3.47 / 1 ticket", ten)
	}
	if inWin.Get("needsRevalidation") != false {
		t.Error("expected needsRevalidation=false inside transfer window")
	}

	// Multi-leg rail outside transfer window (span 120 min > 105 min):
	// Needs revalidation; both windows are priced on one consistent 2-zone T-casual card
	// (leg 1 boundary window = 1 zone, leg 2 window = 2 zones => 2-zone card: 2 * 2.55 = 5.10).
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
	if ten := outWin.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 5.1 || ten.Num("tickets") != 2 {
		t.Errorf("out-of-window T-casual = %v, want 5.10 / 2 tickets", ten)
	}

	// Multi-leg rail with unknown intermediate stop:
	// Any unknown leg endpoint must return nil (never guess from outer endpoints alone).
	if unkIn := fareOf(t,
		fareLegFull("rail", "rodalies", "R1", "1001", "Estació Alfa", "NOPE", "Unknown Mid", "2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("rail", "rodalies", "R2", "NOPE", "Unknown Mid", "1003", "Estació Gamma", "2026-11-24T10:30:00.000Z", "2026-11-24T10:50:00.000Z"),
	); unkIn != nil {
		t.Errorf("expected nil fare for in-window journey with unknown intermediate stop, got %v", unkIn)
	}

	// Outside window with unknown intermediate stop -> neither single nor T-casual known -> nil.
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
	if got := fareOf(t, fareLegFull("metro", "tmb", "L9S", "1.901", "Aeroport T1", "1.111", "Zona U", "2026-11-24T10:00:00.000Z", "2026-11-24T10:30:00.000Z")); got != nil {
		t.Errorf("zero-price Airport Metro override must return nil, got %v", got)
	}
}

func TestFareAirportMetroModeAndLines(t *testing.T) {
	testFareTable(t)

	// TMB Bus 46 to Aeroport T1 and Aeroport T2 must NOT trigger tmb_airport_single (5.90 EUR).
	for _, dest := range []struct {
		id   string
		name string
	}{
		{id: "2.3119", name: "Aeroport T1"},
		{id: "2.3120", name: "Aeroport T2"},
		{id: "1.901", name: "Aeroport T1"},
	} {
		f := fareOf(t, fareLegFull("bus", "tmb", "46", "2.108", "Pl. Espanya", dest.id, dest.name,
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:35:00.000Z"))
		if f != nil {
			if s := f.ObjAt("cheapestSingle"); s != nil && s.Str("product") == "tmb_airport_single" {
				t.Errorf("TMB Bus 46 to %s (%s) must not get Airport Metro surcharge, got: %v", dest.name, dest.id, f)
			}
		}
	}

	// TMB Metro L9S (mode: "metro" and legacy mode: "rail") and case/whitespace variants
	// must still return 5.90 EUR Bitllet Aeroport (L9 Sud) with perTripWithTen == nil.
	for _, tc := range []struct {
		name     string
		mode     string
		lineCode string
		fromID   string
		fromName string
	}{
		{name: "metro L9S T1", mode: "metro", lineCode: "L9S", fromID: "1.901", fromName: "Aeroport T1"},
		{name: "metro L9S T2", mode: "metro", lineCode: "L9S", fromID: "1.903", fromName: "Aeroport T2"},
		{name: "legacy rail L9S", mode: "rail", lineCode: "L9S", fromID: "1.901", fromName: "Aeroport T1"},
		{name: "lowercase trimmed l9s", mode: "metro", lineCode: " l9s ", fromID: "1.901", fromName: "Aeroport T1"},
		{name: "mixed case L9 Sud", mode: "metro", lineCode: "L9 Sud", fromID: "unknown", fromName: "Aeroport T2"},
	} {
		f := fareOf(t, fareLegFull(tc.mode, "tmb", tc.lineCode, tc.fromID, tc.fromName, "1.111", "Zona Universitària",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:32:00.000Z"))
		if f == nil {
			t.Fatalf("%s: expected Airport Metro fare, got nil", tc.name)
		}
		if s := f.ObjAt("cheapestSingle"); s == nil || s.Str("product") != "tmb_airport_single" || s.Num("price") != 5.9 {
			t.Errorf("%s: expected 5.90 tmb_airport_single, got %v", tc.name, s)
		}
		if f.Get("perTripWithTen") != nil {
			t.Errorf("%s: expected nil perTripWithTen, got %v", tc.name, f.Get("perTripWithTen"))
		}
		if z := f.ObjAt("zones"); z == nil || z.Str("basis") != "Bitllet Aeroport (L9 Sud)" {
			t.Errorf("%s: expected Bitllet Aeroport (L9 Sud) basis, got %v", tc.name, z)
		}
	}

	// isTMBMetroLeg helper: accepts TMB metro/rail legs, rejects bus/tram/empty/other agencies.
	for _, tc := range []struct {
		name string
		leg  fareLeg
		want bool
	}{
		{name: "tmb metro", leg: fareLeg{agency: "tmb", mode: "metro"}, want: true},
		{name: "tmb_metro metro", leg: fareLeg{agency: "tmb_metro", mode: "metro"}, want: true},
		{name: "tmb legacy rail", leg: fareLeg{agency: "tmb", mode: "rail"}, want: true},
		{name: "trimmed uppercase", leg: fareLeg{agency: " TMB_METRO ", mode: " METRO "}, want: true},
		{name: "tmb bus mode", leg: fareLeg{agency: "tmb", mode: "bus"}, want: false},
		{name: "tmb_bus agency", leg: fareLeg{agency: "tmb_bus", mode: "metro"}, want: false},
		{name: "tmb tram mode", leg: fareLeg{agency: "tmb", mode: "tram"}, want: false},
		{name: "empty mode", leg: fareLeg{agency: "tmb", mode: ""}, want: false},
		{name: "rodalies rail", leg: fareLeg{agency: "rodalies", mode: "rail"}, want: false},
		{name: "fgc rail", leg: fareLeg{agency: "fgc", mode: "rail"}, want: false},
		{name: "empty agency", leg: fareLeg{agency: "", mode: "metro"}, want: false},
	} {
		if got := isTMBMetroLeg(tc.leg); got != tc.want {
			t.Errorf("isTMBMetroLeg(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}

	// Multi-leg TMB Metro transfers onto L9S return one 5.90 EUR Bitllet Aeroport ticket.
	for _, tc := range []struct {
		name string
		legs []*Obj
	}{
		{
			name: "2-leg L3 to L9S (T1)",
			legs: []*Obj{
				fareLegFull("metro", "tmb", "L3", "1.318", "Liceu", "1.111", "Zona Universitària",
					"2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
				fareLegFull("metro", "tmb", "L9S", "1.111", "Zona Universitària", "1.901", "Aeroport T1",
					"2026-11-24T10:25:00.000Z", "2026-11-24T10:57:00.000Z"),
			},
		},
		{
			name: "2-leg L9S (T2) to L1 with tmb_metro and legacy rail",
			legs: []*Obj{
				fareLegFull("rail", "tmb_metro", "L9S", "1.903", "Aeroport T2", "1.112", "Torrassa",
					"2026-11-24T10:00:00.000Z", "2026-11-24T10:25:00.000Z"),
				fareLegFull("metro", "tmb", "L1", "1.112", "Torrassa", "1.120", "Catalunya",
					"2026-11-24T10:30:00.000Z", "2026-11-24T10:45:00.000Z"),
			},
		},
		{
			name: "3-leg L4 to L3 to L9S (T1)",
			legs: []*Obj{
				fareLegFull("metro", "tmb", "L4", "1.410", "Barceloneta", "1.412", "Passeig de Gràcia",
					"2026-11-24T10:00:00.000Z", "2026-11-24T10:08:00.000Z"),
				fareLegFull("metro", "tmb_metro", "L3", "1.320", "Passeig de Gràcia", "1.111", "Zona Universitària",
					"2026-11-24T10:12:00.000Z", "2026-11-24T10:30:00.000Z"),
				fareLegFull("metro", "tmb", "L9S", "1.111", "Zona Universitària", "1.901", "Aeroport T1",
					"2026-11-24T10:35:00.000Z", "2026-11-24T11:07:00.000Z"),
			},
		},
	} {
		f := fareOf(t, tc.legs...)
		if f == nil {
			t.Fatalf("%s: expected Airport Metro fare, got nil", tc.name)
		}
		if s := f.ObjAt("cheapestSingle"); s == nil || s.Str("product") != "tmb_airport_single" || s.Num("price") != 5.9 || s.Num("tickets") != 1 {
			t.Errorf("%s: expected 5.90 tmb_airport_single / 1 ticket, got %v", tc.name, s)
		}
		if f.Get("perTripWithTen") != nil {
			t.Errorf("%s: expected nil perTripWithTen, got %v", tc.name, f.Get("perTripWithTen"))
		}
		if f.Get("needsRevalidation") != false {
			t.Errorf("%s: expected needsRevalidation=false, got %v", tc.name, f.Get("needsRevalidation"))
		}
		if z := f.ObjAt("zones"); z == nil || z.Str("basis") != "Bitllet Aeroport (L9 Sud)" {
			t.Errorf("%s: expected Bitllet Aeroport (L9 Sud) basis, got %v", tc.name, z)
		}
	}

	// Mixed itineraries pairing L9S with non-TMB-Metro legs must still return nil.
	for _, tc := range []struct {
		name string
		legs []*Obj
	}{
		{
			name: "TMB Bus (tmb) + L9S",
			legs: []*Obj{
				fareLegFull("bus", "tmb", "H10", "2.108", "Pl. Espanya", "2.200", "Zona Universitària",
					"2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
				fareLegFull("metro", "tmb", "L9S", "1.111", "Zona Universitària", "1.901", "Aeroport T1",
					"2026-11-24T10:25:00.000Z", "2026-11-24T10:57:00.000Z"),
			},
		},
		{
			name: "TMB Bus (tmb_bus) + L9S",
			legs: []*Obj{
				fareLegFull("bus", "tmb_bus", "V7", "2.108", "Pl. Espanya", "2.200", "Zona Universitària",
					"2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
				fareLegFull("metro", "tmb", "L9S", "1.111", "Zona Universitària", "1.901", "Aeroport T1",
					"2026-11-24T10:25:00.000Z", "2026-11-24T10:57:00.000Z"),
			},
		},
		{
			name: "FGC + L9S",
			legs: []*Obj{
				fareLegFull("rail", "fgc", "L8", "PE", "Pl. Espanya", "EF", "Europa | Fira",
					"2026-11-24T10:00:00.000Z", "2026-11-24T10:10:00.000Z"),
				fareLegFull("metro", "tmb", "L9S", "1.915", "Europa | Fira", "1.901", "Aeroport T1",
					"2026-11-24T10:15:00.000Z", "2026-11-24T10:40:00.000Z"),
			},
		},
		{
			name: "TRAM + L9S",
			legs: []*Obj{
				fareLegFull("tram", "tram_tbx", "T1", "10", "Francesc Macià", "15", "Zona Universitària",
					"2026-11-24T10:00:00.000Z", "2026-11-24T10:15:00.000Z"),
				fareLegFull("metro", "tmb", "L9S", "1.111", "Zona Universitària", "1.901", "Aeroport T1",
					"2026-11-24T10:20:00.000Z", "2026-11-24T10:52:00.000Z"),
			},
		},
		{
			name: "empty mode TMB + L9S",
			legs: []*Obj{
				fareLegFull("", "tmb", "L3", "1.318", "Liceu", "1.111", "Zona Universitària",
					"2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
				fareLegFull("metro", "tmb", "L9S", "1.111", "Zona Universitària", "1.901", "Aeroport T1",
					"2026-11-24T10:25:00.000Z", "2026-11-24T10:57:00.000Z"),
			},
		},
	} {
		if got := fareOf(t, tc.legs...); got != nil {
			t.Errorf("%s: mixed Airport Metro itinerary must return nil, got %v", tc.name, got)
		}
	}

	// Zero-price override guard still returns nil on multi-leg TMB Metro + L9S.
	zeroPriceJSON := `{
		"validFrom": "2026-01-01",
		"currency": "EUR",
		"atm": {
			"single": [2.9, 4.15, 5.4, 6.9, 8.5, 9.8, 11.2],
			"tCasual": [13.0, 25.5, 34.7, 44.5, 51.0, 54.0, 60.0],
			"tCasualTrips": 10,
			"transfer": { "windowSeconds": [4500, 5400, 6300, 7200, 8100, 9000, 9900] }
		},
		"overrides": {
			"airportMetro": {
				"lines": ["L9S"],
				"stopIds": ["1.901"],
				"stopNames": ["Aeroport T1"],
				"single": 0
			}
		}
	}`
	useSyntheticFareTable(t, zeroPriceJSON)
	if got := fareOf(t,
		fareLegFull("metro", "tmb", "L3", "1.318", "Liceu", "1.111", "Zona Universitària",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("metro", "tmb", "L9S", "1.111", "Zona Universitària", "1.901", "Aeroport T1",
			"2026-11-24T10:25:00.000Z", "2026-11-24T10:57:00.000Z"),
	); got != nil {
		t.Errorf("zero-price multi-leg Airport Metro override must return nil, got %v", got)
	}

	// Synthetic table with AirportMetro.Lines omitted falls back to L9S / L9 SUD.
	noLinesJSON := `{
		"validFrom": "2026-01-01",
		"currency": "EUR",
		"atm": {
			"single": [2.9, 4.15, 5.4, 6.9, 8.5, 9.8, 11.2],
			"tCasual": [13.0, 25.5, 34.7, 44.5, 51.0, 54.0, 60.0],
			"tCasualTrips": 10,
			"transfer": { "windowSeconds": [4500, 5400, 6300, 7200, 8100, 9000, 9900] }
		},
		"overrides": {
			"airportMetro": {
				"stopIds": ["1.901"],
				"stopNames": ["Aeroport T1"],
				"single": 5.9
			}
		}
	}`
	fallbackTbl := useSyntheticFareTable(t, noLinesJSON)
	if !fallbackTbl.isAirportMetroLeg(fareLeg{mode: "metro", agency: "tmb", lineCode: "l9s", toID: "1.901"}) {
		t.Error("omitted AirportMetro.Lines should fall back to L9S")
	}
	if !fallbackTbl.isAirportMetroLeg(fareLeg{mode: "metro", agency: "tmb", lineCode: " L9 Sud ", toName: "Aeroport T1"}) {
		t.Error("omitted AirportMetro.Lines should fall back to L9 SUD")
	}
	if fallbackTbl.isAirportMetroLeg(fareLeg{mode: "bus", agency: "tmb", lineCode: "46", toName: "Aeroport T1"}) {
		t.Error("omitted AirportMetro.Lines must still reject TMB Bus 46")
	}
	if fallbackTbl.isAirportMetroLeg(fareLeg{mode: "metro", agency: "tmb", lineCode: "L1", toName: "Aeroport T1"}) {
		t.Error("omitted AirportMetro.Lines must still reject non-L9S metro lines")
	}

	// Configured AirportMetro.Lines restricts matching to the configured lines only.
	customLinesJSON := `{
		"validFrom": "2026-01-01",
		"currency": "EUR",
		"atm": {
			"single": [2.9, 4.15, 5.4, 6.9, 8.5, 9.8, 11.2],
			"tCasual": [13.0, 25.5, 34.7, 44.5, 51.0, 54.0, 60.0],
			"tCasualTrips": 10,
			"transfer": { "windowSeconds": [4500, 5400, 6300, 7200, 8100, 9000, 9900] }
		},
		"overrides": {
			"airportMetro": {
				"lines": ["L9S"],
				"stopIds": ["1.901"],
				"stopNames": ["Aeroport T1"],
				"single": 5.9
			}
		}
	}`
	customTbl := useSyntheticFareTable(t, customLinesJSON)
	if !customTbl.isAirportMetroLeg(fareLeg{mode: "metro", agency: "tmb", lineCode: "L9S", toID: "1.901"}) {
		t.Error("configured AirportMetro.Lines should match L9S")
	}
	if customTbl.isAirportMetroLeg(fareLeg{mode: "metro", agency: "tmb", lineCode: "L9 Sud", toID: "1.901"}) {
		t.Error("configured AirportMetro.Lines [\"L9S\"] should not match L9 Sud")
	}
}

func TestFareATMIntegratedModesAndZone1Defaults(t *testing.T) {
	testFareTable(t)

	// 1. Single-leg TMB Metro L3 inside Barcelona (mode: "metro") -> 1 zone, 2.90 single, 1.30 T-casual.
	metro := fareOf(t, fareLegFull("metro", "tmb", "L3", "1.318", "Liceu", "1.322", "Diagonal",
		"2026-11-24T10:00:00.000Z", "2026-11-24T10:08:00.000Z"))
	if metro == nil {
		t.Fatal("expected ATM fare for TMB Metro L3")
	}
	if z := metro.ObjAt("zones"); z == nil || z.Num("count") != 1 || z.Str("from") != "1" || z.Str("to") != "1" {
		t.Errorf("TMB Metro zones = %v, want 1 zone (1 -> 1)", z)
	}
	if s := metro.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 2.9 || s.Str("product") != "atm_single" {
		t.Errorf("TMB Metro single = %v, want 2.90 atm_single", s)
	}
	if ten := metro.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 1.3 || ten.Str("product") != "atm_t_casual" {
		t.Errorf("TMB Metro T-casual = %v, want 1.30 atm_t_casual", ten)
	}

	// 2. Single-leg TRAM (tram_tbx and tram_tbs, mode: "tram") -> 1 zone, 2.90 single, 1.30 T-casual.
	for _, tc := range []struct {
		agency, line, fromID, fromName, toID, toName string
	}{
		{"tram_tbx", "T1", "101", "Francesc Macià", "105", "Maria Cristina"},
		{"tram_tbs", "T4", "201", "Ciutadella | Vila Olímpica", "204", "Glòries"},
	} {
		tr := fareOf(t, fareLegFull("tram", tc.agency, tc.line, tc.fromID, tc.fromName, tc.toID, tc.toName,
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:12:00.000Z"))
		if tr == nil {
			t.Fatalf("expected ATM fare for TRAM %s %s", tc.agency, tc.line)
		}
		if z := tr.ObjAt("zones"); z == nil || z.Num("count") != 1 || z.Str("from") != "1" || z.Str("to") != "1" {
			t.Errorf("TRAM %s zones = %v, want 1 zone (1 -> 1)", tc.agency, z)
		}
		if s := tr.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 2.9 {
			t.Errorf("TRAM %s single = %v, want 2.90", tc.agency, s)
		}
		if ten := tr.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 1.3 {
			t.Errorf("TRAM %s T-casual = %v, want 1.30", tc.agency, ten)
		}
	}

	// 3. Single-leg TMB Bus (mode: "bus", agencyId: "tmb" / "tmb_bus") -> 1 zone ATM fare (not Mataró Bus).
	for _, ag := range []string{"tmb", "tmb_bus"} {
		bus := fareOf(t, fareLegFull("bus", ag, "H10", "2.108", "Pl. Sants", "2.412", "Glòries",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:22:00.000Z"))
		if bus == nil {
			t.Fatalf("expected ATM fare for TMB bus (%s)", ag)
		}
		if s := bus.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 2.9 || s.Str("product") != "atm_single" {
			t.Errorf("TMB bus (%s) single = %v, want 2.90 atm_single", ag, s)
		}
		if ten := bus.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 1.3 || ten.Str("product") != "atm_t_casual" {
			t.Errorf("TMB bus (%s) T-casual = %v, want 1.30 atm_t_casual", ag, ten)
		}
	}

	// 4. Multimodal Rodalies (mode: "rail") + TMB Metro (mode: "metro"): Mataró -> Barcelona-El Clot -> Universitat.
	// 3 zones (3E -> 1), 105-min transfer window, 3.47 EUR T-casual (1 ticket), 8.30 EUR single (5.40 + 2.90, 2 tickets).
	multi := fareOf(t,
		fareLegFull("rail", "renfe_rodalies", "R1", "79500", "Mataró", "79009", "Barcelona-El Clot",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:35:00.000Z"),
		fareLegFull("metro", "tmb", "L1", "1.126", "Clot", "1.120", "Universitat",
			"2026-11-24T10:42:00.000Z", "2026-11-24T10:52:00.000Z"),
	)
	if multi == nil {
		t.Fatal("expected ATM fare for Rodalies + TMB Metro transfer")
	}
	if z := multi.ObjAt("zones"); z == nil || z.Num("count") != 3 || z.Str("from") != "3E" || z.Str("to") != "1" {
		t.Errorf("Rodalies+Metro zones = %v, want 3 zones (3E -> 1)", z)
	}
	if ten := multi.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 3.47 || ten.Num("tickets") != 1 {
		t.Errorf("Rodalies+Metro T-casual = %v, want 3.47 / 1 ticket", ten)
	}
	if s := multi.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 8.3 || s.Num("tickets") != 2 {
		t.Errorf("Rodalies+Metro single = %v, want 8.30 / 2 tickets", s)
	}
	if multi.Num("transferWindowMinutes") != 105 || multi.Get("needsRevalidation") != false {
		t.Errorf("Rodalies+Metro transfer window = %v, needsRevalidation = %v; want 105 / false",
			multi.Num("transferWindowMinutes"), multi.Get("needsRevalidation"))
	}

	// 5. Multimodal FGC (mode: "rail") + TRAM (mode: "tram"): Bellaterra -> Pl. Catalunya + TRAM T4.
	fgcTram := fareOf(t,
		fareLegFull("rail", "fgc", "S2", "BT1", "Bellaterra", "PC1", "Pl. Catalunya",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:30:00.000Z"),
		fareLegFull("tram", "tram_tbs", "T4", "201", "Ciutadella | Vila Olímpica", "204", "Glòries",
			"2026-11-24T10:40:00.000Z", "2026-11-24T10:50:00.000Z"),
	)
	if fgcTram == nil {
		t.Fatal("expected ATM fare for FGC + TRAM transfer")
	}
	if ten := fgcTram.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 1.3 || ten.Num("tickets") != 1 {
		t.Errorf("FGC+TRAM T-casual = %v, want 1.30 / 1 ticket", ten)
	}

	// 6. Mode normalization (uppercase / whitespace) works in fareLegsOf.
	norm := fareOf(t, fareLegFull(" METRO ", "tmb_metro", "L3", "1.318", "Liceu", "1.322", "Diagonal",
		"2026-11-24T10:00:00.000Z", "2026-11-24T10:08:00.000Z"))
	if norm == nil || norm.ObjAt("cheapestSingle").Num("price") != 2.9 {
		t.Errorf("normalized mode ' METRO ' expected 2.90 single, got %v", norm)
	}

	// 7. Unknown / non-integrated bus agencies still return nil; mixed Mataró Bus + TMB Metro returns nil.
	if got := fareOf(t, fareLegFull("bus", "sagales", "E11.1", "S1", "Stop 1", "S2", "Stop 2",
		"2026-11-24T10:00:00.000Z", "2026-11-24T10:25:00.000Z")); got != nil {
		t.Errorf("unknown bus agency must return nil, got %v", got)
	}
	if got := fareOf(t,
		fareLegFull("bus", mataroAgency.ID, "L1", "M1", "Pl. Tereses", "M2", "Estació Rodalies",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:10:00.000Z"),
		fareLegFull("metro", "tmb", "L1", "1.126", "Clot", "1.120", "Universitat",
			"2026-11-24T10:45:00.000Z", "2026-11-24T10:55:00.000Z"),
	); got != nil {
		t.Errorf("mixed Mataró Bus + TMB Metro must return nil, got %v", got)
	}

	// 8. Colliding TMB and TRAM stop names (matching outer rail stations in stations map)
	// must still resolve to Zone 1 instead of outer sectors (2C', 3E, 3A, 6F).
	for _, tc := range []struct {
		mode, agency, line, fromID, fromName, toID, toName string
	}{
		{"tram", "tram_tbx", "T1", "101", "Francesc Macià", "118", "Sant Joan"},
		{"bus", "tmb_bus", "H10", "2.108", "Pl. Sants", "2.901", "Mataró"},
		{"bus", "tmb", "V15", "2.108", "Pl. Sants", "2.902", "Sitges"},
		{"metro", "tmb_metro", "L3", "1.318", "Liceu", "1.903", "Vic"},
		{"tram", "tram_tbs", "T4", "201", "Ciutadella | Vila Olímpica", "210", "Mataró"},
	} {
		got := fareOf(t, fareLegFull(tc.mode, tc.agency, tc.line, tc.fromID, tc.fromName, tc.toID, tc.toName,
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:15:00.000Z"))
		if got == nil {
			t.Fatalf("expected ATM fare for %s (%s) -> %s", tc.agency, tc.mode, tc.toName)
		}
		if z := got.ObjAt("zones"); z == nil || z.Num("count") != 1 || z.Str("from") != "1" || z.Str("to") != "1" {
			t.Errorf("%s -> %s zones = %v, want 1 zone (1 -> 1)", tc.agency, tc.toName, z)
		}
		if s := got.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 2.9 || s.Str("product") != "atm_single" {
			t.Errorf("%s -> %s single = %v, want 2.90 atm_single", tc.agency, tc.toName, s)
		}
		if ten := got.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 1.3 || ten.Str("product") != "atm_t_casual" {
			t.Errorf("%s -> %s T-casual = %v, want 1.30 atm_t_casual", tc.agency, tc.toName, ten)
		}
	}

	// 9. Multimodal Rodalies (3E -> 1) + TRAM to colliding stop "Sant Joan" (must stay Zone 1, not 2C').
	// 3 zones (3E -> 1), 3.47 EUR T-casual, 8.30 EUR single (5.40 + 2.90), NOT 4 zones (3E -> 2C').
	rodTramSantJoan := fareOf(t,
		fareLegFull("rail", "renfe_rodalies", "R1", "79500", "Mataró", "79009", "Barcelona-El Clot",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:35:00.000Z"),
		fareLegFull("tram", "tram_tbx", "T1", "101", "Francesc Macià", "118", "Sant Joan",
			"2026-11-24T10:50:00.000Z", "2026-11-24T11:10:00.000Z"),
	)
	if rodTramSantJoan == nil {
		t.Fatal("expected ATM fare for Rodalies + TRAM to Sant Joan")
	}
	if z := rodTramSantJoan.ObjAt("zones"); z == nil || z.Num("count") != 3 || z.Str("from") != "3E" || z.Str("to") != "1" {
		t.Errorf("Rodalies+TRAM (Sant Joan) zones = %v, want 3 zones (3E -> 1)", z)
	}
	if ten := rodTramSantJoan.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 3.47 || ten.Num("tickets") != 1 {
		t.Errorf("Rodalies+TRAM (Sant Joan) T-casual = %v, want 3.47 / 1 ticket", ten)
	}
	if s := rodTramSantJoan.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 8.3 || s.Num("tickets") != 2 {
		t.Errorf("Rodalies+TRAM (Sant Joan) single = %v, want 8.30 / 2 tickets", s)
	}

	// 10. Explicit stopSectors entry takes precedence over Zone 1 default, while Zone 1
	// default takes precedence over rail stations name fallback.
	tbl := useSyntheticFareTable(t, syntheticFareTableJSON)
	tbl.StopSectors["tmb:9.999"] = "2A"
	if sec, ok := tbl.stopSector("tmb", "9.999", "Custom Stop"); !ok || sec != "2A" {
		t.Errorf("explicit tmb stopSector = (%q, %v), want ('2A', true)", sec, ok)
	}
	if sec, ok := tbl.stopSector("tmb_bus", "9.999", "Estació Gamma"); !ok || sec != "2A" {
		t.Errorf("explicit tmb_bus stopSector override = (%q, %v), want ('2A', true)", sec, ok)
	}
	if sec, ok := tbl.stopSector("tmb_bus", "unknown", "Estació Gamma"); !ok || sec != "1" {
		t.Errorf("colliding tmb_bus stopSector = (%q, %v), want ('1', true)", sec, ok)
	}
	if sec, ok := tbl.stopSector("tram_tbx", "unknown", "Estació Gamma"); !ok || sec != "1" {
		t.Errorf("colliding tram_tbx stopSector = (%q, %v), want ('1', true)", sec, ok)
	}
	if sec, ok := tbl.stopSector("tmb_bus", "unknown", "Unmapped Stop"); !ok || sec != "1" {
		t.Errorf("default tmb_bus stopSector = (%q, %v), want ('1', true)", sec, ok)
	}
	if sec, ok := tbl.stopSector("tram_tbx", "unknown", "Unmapped Tram"); !ok || sec != "1" {
		t.Errorf("default tram_tbx stopSector = (%q, %v), want ('1', true)", sec, ok)
	}
	if sec, ok := tbl.stopSector("tram_tbs", "unknown", "Unmapped Tram"); !ok || sec != "1" {
		t.Errorf("default tram_tbs stopSector = (%q, %v), want ('1', true)", sec, ok)
	}
}

func TestFareMultiLegMaxZoneSpanAndBoundaryDetour(t *testing.T) {
	testFareTable(t)

	// 1. Cross-corridor Zone 1 transfer:
	// Mataró (79500, 3E) -> Barcelona-El Clot (79009, 1) -> Granollers Centre (79100, 3D).
	// Outer endpoints 3E->3D are 2 zones, but transferring via Zone 1 requires 3 zones
	// (3.47 EUR T-casual, 105-minute transfer window, 5.40 EUR single / 1 ticket).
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
	if s := cross.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 5.4 || s.Num("tickets") != 1 || s.Has("note") {
		t.Errorf("cross-corridor single = %v, want 5.40 / 1 ticket / no note", s)
	}
	if cross.ObjAt("zones").Has("boundaryOneZoneMultiTrip") {
		t.Errorf("cross-corridor must not set boundaryOneZoneMultiTrip, got %v", cross.ObjAt("zones"))
	}

	// 2. Multi-leg detour between boundary-pair stations:
	// Mataró (79500, 3E) -> Barcelona-Sants (71801, 1) -> Cabrera de Mar (79412, 2E).
	// Must return 3 zones (3.47 EUR T-casual, 105 min window, 5.40 EUR single / 1 ticket)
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
	if s := detour.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 5.4 || s.Num("tickets") != 1 || s.Has("note") {
		t.Errorf("boundary detour single = %v, want 5.40 / 1 ticket / no note", s)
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

func TestFareSymmetric7GAnd4H(t *testing.T) {
	testFareTable(t)

	for _, tc := range []struct {
		fromName, toName string
		fromSec, toSec   string
	}{
		{fromName: "Ripoll", toName: "Arenys de Mar", fromSec: "7G", toSec: "4H"},
		{fromName: "Arenys de Mar", toName: "Ripoll", fromSec: "4H", toSec: "7G"},
	} {
		f := fareOf(t, fareLegObj("rail", tc.fromName, tc.toName,
			"2026-11-24T10:00:00.000Z", "2026-11-24T12:15:00.000Z"))
		if f == nil {
			t.Fatalf("expected ATM fare for %s -> %s", tc.fromName, tc.toName)
		}
		if z := f.ObjAt("zones"); z == nil || z.Num("count") != 7 || z.Str("from") != tc.fromSec || z.Str("to") != tc.toSec {
			t.Errorf("%s -> %s zones = %v, want count=7 from=%s to=%s", tc.fromName, tc.toName, z, tc.fromSec, tc.toSec)
		}
		if s := f.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 11.6 {
			t.Errorf("%s -> %s cheapestSingle = %v, want 11.60", tc.fromName, tc.toName, s)
		}
		if ten := f.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 5.76 {
			t.Errorf("%s -> %s perTripWithTen = %v, want 5.76", tc.fromName, tc.toName, ten)
		}
	}
}

func TestFareClosedNetworkSingleTicketGrouping(t *testing.T) {
	testFareTable(t)

	// 1. 2-leg TMB Metro transfer at shared station (different line stop IDs, same name) -> 1 ticket, 2.90 EUR, empty note.
	metro2 := fareOf(t,
		fareLegFull("metro", "tmb", "L1", "1.126", "Clot", "1.121", "Catalunya",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:10:00.000Z"),
		fareLegFull("metro", "tmb_metro", "L3", "1.319", "Catalunya", "1.322", "Diagonal",
			"2026-11-24T10:14:00.000Z", "2026-11-24T10:20:00.000Z"),
	)
	if metro2 == nil {
		t.Fatal("expected fare for 2-leg TMB Metro transfer")
	}
	if s := metro2.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 2.9 || s.Num("tickets") != 1 || s.Has("note") {
		t.Errorf("2-leg TMB Metro single = %v, want 2.90 / 1 ticket / no note", s)
	}

	// 2. 3-leg TMB Metro transfer at shared stations -> 1 ticket, 2.90 EUR, empty note.
	metro3 := fareOf(t,
		fareLegFull("metro", "tmb", "L1", "1.126", "Clot", "1.121", "Catalunya",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:10:00.000Z"),
		fareLegFull("metro", "tmb", "L3", "1.319", "Catalunya", "1.322", "Diagonal",
			"2026-11-24T10:14:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("metro", "tmb", "L5", "1.522", "Diagonal", "1.518", "Sants Estació",
			"2026-11-24T10:24:00.000Z", "2026-11-24T10:32:00.000Z"),
	)
	if metro3 == nil {
		t.Fatal("expected fare for 3-leg TMB Metro transfer")
	}
	if s := metro3.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 2.9 || s.Num("tickets") != 1 || s.Has("note") {
		t.Errorf("3-leg TMB Metro single = %v, want 2.90 / 1 ticket / no note", s)
	}

	// 3. 2-leg FGC transfer (S1 -> L7) at shared station with platform-digit IDs (PC1 -> PC2) -> 1 ticket, empty note.
	fgc2 := fareOf(t,
		fareLegFull("rail", "fgc", "S1", "BT1", "Bellaterra", "PC1", "Pl. Catalunya",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:30:00.000Z"),
		fareLegFull("rail", "fgc", "L7", "PC2", "Plaça Catalunya", "TB1", "Av. Tibidabo",
			"2026-11-24T10:35:00.000Z", "2026-11-24T10:45:00.000Z"),
	)
	if fgc2 == nil {
		t.Fatal("expected fare for 2-leg FGC transfer")
	}
	if s := fgc2.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 2.9 || s.Num("tickets") != 1 || s.Has("note") {
		t.Errorf("2-leg FGC single = %v, want 2.90 / 1 ticket / no note", s)
	}

	// 4. 3-leg mixed itinerary: 2 same-station Rodalies legs + 1 TMB Metro leg -> 2 single tickets (5.40 + 2.90 = 8.30 EUR).
	mixed3 := fareOf(t,
		fareLegFull("rail", "renfe_rodalies", "R1", "79500", "Mataró", "79009", "Barcelona-El Clot",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:35:00.000Z"),
		fareLegFull("rail", "renfe_rodalies", "R2N", "79009", "Barcelona-El Clot", "71801", "Barcelona-Sants",
			"2026-11-24T10:42:00.000Z", "2026-11-24T10:52:00.000Z"),
		fareLegFull("metro", "tmb", "L3", "1.312", "Sants Estació", "1.322", "Diagonal",
			"2026-11-24T10:58:00.000Z", "2026-11-24T11:08:00.000Z"),
	)
	if mixed3 == nil {
		t.Fatal("expected fare for 2 Rodalies + 1 TMB Metro itinerary")
	}
	if s := mixed3.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 8.3 || s.Num("tickets") != 2 || !s.Has("note") || s.Str("note") == "" {
		t.Errorf("2 Rodalies + 1 Metro single = %v, want 8.30 / 2 tickets / non-empty note", s)
	}
	if ten := mixed3.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 3.47 || ten.Num("tickets") != 1 {
		t.Errorf("2 Rodalies + 1 Metro T-casual = %v, want 3.47 / 1 ticket", ten)
	}

	// 5. Open-gate modes must NEVER merge single tickets:
	// 5a. TMB Bus -> TMB Bus at the same stop.
	bus2 := fareOf(t,
		fareLegFull("bus", "tmb", "H10", "2.108", "Pl. Sants", "2.412", "Glòries",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
		fareLegFull("bus", "tmb_bus", "7", "2.412", "Glòries", "2.501", "Fòrum",
			"2026-11-24T10:25:00.000Z", "2026-11-24T10:40:00.000Z"),
	)
	if bus2 == nil {
		t.Fatal("expected fare for 2-leg TMB Bus transfer")
	}
	if s := bus2.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 5.8 || s.Num("tickets") != 2 || !s.Has("note") || s.Str("note") == "" {
		t.Errorf("2-leg TMB Bus single = %v, want 5.80 / 2 tickets / non-empty note", s)
	}

	// 5b. TMB Metro -> TMB Bus at the same station name (same normalized agency "tmb", different mode).
	metroBus := fareOf(t,
		fareLegFull("metro", "tmb", "L1", "1.126", "Clot", "1.125", "Glòries",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:04:00.000Z"),
		fareLegFull("bus", "tmb", "7", "2.412", "Glòries", "2.501", "Fòrum",
			"2026-11-24T10:10:00.000Z", "2026-11-24T10:25:00.000Z"),
	)
	if metroBus == nil {
		t.Fatal("expected fare for TMB Metro + TMB Bus transfer")
	}
	if s := metroBus.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 5.8 || s.Num("tickets") != 2 || !s.Has("note") || s.Str("note") == "" {
		t.Errorf("TMB Metro + TMB Bus single = %v, want 5.80 / 2 tickets / non-empty note", s)
	}

	// 5c. TRAM -> TRAM at the same stop.
	tram2 := fareOf(t,
		fareLegFull("tram", "tram_tbx", "T1", "101", "Francesc Macià", "105", "Maria Cristina",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:10:00.000Z"),
		fareLegFull("tram", "tram_tbx", "T2", "105", "Maria Cristina", "110", "Zona Universitària",
			"2026-11-24T10:15:00.000Z", "2026-11-24T10:22:00.000Z"),
	)
	if tram2 == nil {
		t.Fatal("expected fare for 2-leg TRAM transfer")
	}
	if s := tram2.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 5.8 || s.Num("tickets") != 2 || !s.Has("note") || s.Str("note") == "" {
		t.Errorf("2-leg TRAM single = %v, want 5.80 / 2 tickets / non-empty note", s)
	}

	// 6. Street-walk transfers between different stations of the same closed-gate operator must NOT merge:
	// 6a. TMB Metro different stations (Catalunya -> Urquinaona).
	metroWalk := fareOf(t,
		fareLegFull("metro", "tmb", "L1", "1.126", "Clot", "1.121", "Catalunya",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:10:00.000Z"),
		fareLegFull("metro", "tmb", "L4", "1.425", "Urquinaona", "1.421", "Barceloneta",
			"2026-11-24T10:18:00.000Z", "2026-11-24T10:26:00.000Z"),
	)
	if metroWalk == nil {
		t.Fatal("expected fare for street-walk TMB Metro transfer")
	}
	if s := metroWalk.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 5.8 || s.Num("tickets") != 2 || !s.Has("note") || s.Str("note") == "" {
		t.Errorf("street-walk TMB Metro single = %v, want 5.80 / 2 tickets / non-empty note", s)
	}

	// 6b. Rodalies different stations (Barcelona-El Clot -> Barcelona-Sants).
	rodWalk := fareOf(t,
		fareLegFull("rail", "renfe_rodalies", "R1", "79500", "Mataró", "79009", "Barcelona-El Clot",
			"2026-11-24T10:00:00.000Z", "2026-11-24T10:35:00.000Z"),
		fareLegFull("rail", "renfe_rodalies", "R2N", "71801", "Barcelona-Sants", "79100", "Granollers Centre",
			"2026-11-24T10:50:00.000Z", "2026-11-24T11:20:00.000Z"),
	)
	if rodWalk == nil {
		t.Fatal("expected fare for street-walk Rodalies transfer")
	}
	if s := rodWalk.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 10.8 || s.Num("tickets") != 2 || !s.Has("note") || s.Str("note") == "" {
		t.Errorf("street-walk Rodalies single = %v, want 10.80 / 2 tickets / non-empty note", s)
	}
}

func TestFareTransferValidationWindows(t *testing.T) {
	t.Run("maxTransfers decoded from fares.json and defaults to 3 when omitted", func(t *testing.T) {
		testFareTable(t)
		if fares.ATM.Transfer.MaxTransfers != 3 {
			t.Errorf("real fares.json maxTransfers = %d, want 3", fares.ATM.Transfer.MaxTransfers)
		}
		synth := useSyntheticFareTable(t, syntheticFareTableJSON)
		if synth.ATM.Transfer.MaxTransfers != 3 {
			t.Errorf("synthetic fares.json without maxTransfers = %d, want default 3", synth.ATM.Transfer.MaxTransfers)
		}
	})

	t.Run("3-leg Zone 1 trip at 0 30 80 min uses 2 validations not 3", func(t *testing.T) {
		testFareTable(t)
		f := fareOf(t,
			fareLegFull("bus", "tmb", "H10", "2.101", "Stop 1", "2.102", "Stop 2",
				"2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
			fareLegFull("bus", "tmb", "V15", "2.102", "Stop 2", "2.103", "Stop 3",
				"2026-11-24T10:30:00.000Z", "2026-11-24T10:55:00.000Z"),
			fareLegFull("tram", "tram_tbs", "T4", "201", "Ciutadella", "204", "Glòries",
				"2026-11-24T11:20:00.000Z", "2026-11-24T11:35:00.000Z"),
		)
		if f == nil {
			t.Fatal("expected fare for 3-leg Zone 1 trip")
		}
		if f.Get("needsRevalidation") != true {
			t.Errorf("needsRevalidation = %v, want true", f.Get("needsRevalidation"))
		}
		if ten := f.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 2.6 || ten.Num("tickets") != 2 {
			t.Errorf("T-casual = %v, want 2.60 / 2 tickets", ten)
		}
		if s := f.ObjAt("cheapestSingle"); s == nil || s.Num("price") != 8.7 || s.Num("tickets") != 3 {
			t.Errorf("single = %v, want 8.70 / 3 tickets", s)
		}
	})

	t.Run("4-leg Zone 1 trip at 0 30 80 110 min groups into 2 sequential windows", func(t *testing.T) {
		testFareTable(t)
		f := fareOf(t,
			fareLegFull("bus", "tmb", "H10", "2.101", "Stop 1", "2.102", "Stop 2",
				"2026-11-24T10:00:00.000Z", "2026-11-24T10:20:00.000Z"),
			fareLegFull("bus", "tmb", "V15", "2.102", "Stop 2", "2.103", "Stop 3",
				"2026-11-24T10:30:00.000Z", "2026-11-24T10:55:00.000Z"),
			fareLegFull("bus", "tmb", "D20", "2.103", "Stop 3", "2.104", "Stop 4",
				"2026-11-24T11:20:00.000Z", "2026-11-24T11:40:00.000Z"),
			fareLegFull("tram", "tram_tbs", "T4", "201", "Ciutadella", "204", "Glòries",
				"2026-11-24T11:50:00.000Z", "2026-11-24T12:05:00.000Z"),
		)
		if f == nil {
			t.Fatal("expected fare for 4-leg Zone 1 trip")
		}
		if ten := f.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 2.6 || ten.Num("tickets") != 2 {
			t.Errorf("T-casual = %v, want 2.60 / 2 tickets", ten)
		}
		if f.Get("needsRevalidation") != true {
			t.Errorf("needsRevalidation = %v, want true", f.Get("needsRevalidation"))
		}
	})

	t.Run("5-leg Zone 1 trip within 60 min splits on maxTransfers=3", func(t *testing.T) {
		testFareTable(t)
		f := fareOf(t,
			fareLegFull("bus", "tmb", "H10", "2.101", "S1", "2.102", "S2",
				"2026-11-24T10:00:00.000Z", "2026-11-24T10:10:00.000Z"),
			fareLegFull("bus", "tmb", "V15", "2.102", "S2", "2.103", "S3",
				"2026-11-24T10:15:00.000Z", "2026-11-24T10:25:00.000Z"),
			fareLegFull("bus", "tmb", "D20", "2.103", "S3", "2.104", "S4",
				"2026-11-24T10:30:00.000Z", "2026-11-24T10:40:00.000Z"),
			fareLegFull("tram", "tram_tbs", "T4", "201", "S4", "202", "S5",
				"2026-11-24T10:45:00.000Z", "2026-11-24T10:55:00.000Z"),
			fareLegFull("bus", "tmb", "H12", "2.105", "S5", "2.106", "S6",
				"2026-11-24T11:00:00.000Z", "2026-11-24T11:10:00.000Z"),
		)
		if f == nil {
			t.Fatal("expected fare for 5-leg Zone 1 trip")
		}
		if f.Get("needsRevalidation") != true {
			t.Errorf("needsRevalidation = %v, want true", f.Get("needsRevalidation"))
		}
		if ten := f.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 2.6 || ten.Num("tickets") != 2 {
			t.Errorf("5-leg T-casual = %v, want 2.60 / 2 tickets", ten)
		}
	})

	t.Run("closed network metro re-entry after bus forces new validation", func(t *testing.T) {
		testFareTable(t)
		f := fareOf(t,
			fareLegFull("metro", "tmb", "L1", "1.126", "Clot", "1.121", "Catalunya",
				"2026-11-24T10:00:00.000Z", "2026-11-24T10:12:00.000Z"),
			fareLegFull("bus", "tmb", "H10", "2.101", "Catalunya", "2.202", "Diagonal",
				"2026-11-24T10:18:00.000Z", "2026-11-24T10:30:00.000Z"),
			fareLegFull("metro", "tmb_metro", "L3", "1.322", "Diagonal", "1.318", "Liceu",
				"2026-11-24T10:38:00.000Z", "2026-11-24T10:48:00.000Z"),
		)
		if f == nil {
			t.Fatal("expected fare for Metro -> Bus -> Metro")
		}
		if f.Get("needsRevalidation") != true {
			t.Errorf("needsRevalidation = %v, want true", f.Get("needsRevalidation"))
		}
		if ten := f.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 2.6 || ten.Num("tickets") != 2 {
			t.Errorf("Metro->Bus->Metro T-casual = %v, want 2.60 / 2 tickets", ten)
		}
	})

	t.Run("closed network metro re-entry at different station forces new validation", func(t *testing.T) {
		testFareTable(t)
		f := fareOf(t,
			fareLegFull("metro", "tmb", "L1", "1.126", "Clot", "1.121", "Catalunya",
				"2026-11-24T10:00:00.000Z", "2026-11-24T10:12:00.000Z"),
			fareLegFull("metro", "tmb", "L3", "1.320", "Passeig de Gràcia", "1.322", "Diagonal",
				"2026-11-24T10:25:00.000Z", "2026-11-24T10:32:00.000Z"),
		)
		if f == nil {
			t.Fatal("expected fare for different-station Metro -> Metro")
		}
		if f.Get("needsRevalidation") != true {
			t.Errorf("needsRevalidation = %v, want true", f.Get("needsRevalidation"))
		}
		if ten := f.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 2.6 || ten.Num("tickets") != 2 {
			t.Errorf("different-station Metro->Metro T-casual = %v, want 2.60 / 2 tickets", ten)
		}
	})

	t.Run("same-station Metro interchange stays in 1 validation and consumes 0 transfers", func(t *testing.T) {
		testFareTable(t)
		// 2-leg same-station Metro -> Metro (different line stop IDs, same station name).
		twoLeg := fareOf(t,
			fareLegFull("metro", "tmb", "L1", "1.126", "Clot", "1.121", "Catalunya",
				"2026-11-24T10:00:00.000Z", "2026-11-24T10:12:00.000Z"),
			fareLegFull("metro", "tmb", "L3", "1.319", "Catalunya", "1.322", "Diagonal",
				"2026-11-24T10:18:00.000Z", "2026-11-24T10:26:00.000Z"),
		)
		if twoLeg == nil {
			t.Fatal("expected fare for same-station Metro -> Metro")
		}
		if twoLeg.Get("needsRevalidation") != false {
			t.Errorf("needsRevalidation = %v, want false", twoLeg.Get("needsRevalidation"))
		}
		if ten := twoLeg.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 1.3 || ten.Num("tickets") != 1 {
			t.Errorf("same-station Metro->Metro T-casual = %v, want 1.30 / 1 ticket", ten)
		}

		// 5-leg trip: Metro -> Metro (same station, 0 transfers) -> Bus (1) -> TRAM (2) -> Rodalies (3) => 1 validation!
		fiveLeg := fareOf(t,
			fareLegFull("metro", "tmb", "L1", "1.126", "Clot", "1.121", "Catalunya",
				"2026-11-24T10:00:00.000Z", "2026-11-24T10:08:00.000Z"),
			fareLegFull("metro", "tmb", "L3", "1.319", "Catalunya", "1.322", "Diagonal",
				"2026-11-24T10:12:00.000Z", "2026-11-24T10:18:00.000Z"),
			fareLegFull("bus", "tmb", "H10", "2.202", "Diagonal", "2.205", "Glòries",
				"2026-11-24T10:24:00.000Z", "2026-11-24T10:34:00.000Z"),
			fareLegFull("tram", "tram_tbs", "T4", "204", "Glòries", "201", "Ciutadella",
				"2026-11-24T10:40:00.000Z", "2026-11-24T10:48:00.000Z"),
			fareLegFull("rail", "renfe_rodalies", "R1", "79009", "Barcelona-El Clot", "71801", "Barcelona-Sants",
				"2026-11-24T10:55:00.000Z", "2026-11-24T11:05:00.000Z"),
		)
		if fiveLeg == nil {
			t.Fatal("expected fare for 5-leg trip with in-network metro interchange")
		}
		if fiveLeg.Get("needsRevalidation") != false {
			t.Errorf("needsRevalidation = %v, want false (in-network interchange uses 0 transfers)", fiveLeg.Get("needsRevalidation"))
		}
		if ten := fiveLeg.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 1.3 || ten.Num("tickets") != 1 {
			t.Errorf("5-leg with in-network interchange T-casual = %v, want 1.30 / 1 ticket", ten)
		}
	})

	t.Run("closed network rail re-entry and FGC platform interchange", func(t *testing.T) {
		testFareTable(t)
		// Rodalies -> Bus -> Rodalies within 75 min forces new validation.
		rodReentry := fareOf(t,
			fareLegFull("rail", "renfe_rodalies", "R1", "79009", "Barcelona-El Clot", "71801", "Barcelona-Sants",
				"2026-11-24T10:00:00.000Z", "2026-11-24T10:10:00.000Z"),
			fareLegFull("bus", "tmb", "H10", "2.108", "Pl. Sants", "2.109", "Arc de Triomf",
				"2026-11-24T10:18:00.000Z", "2026-11-24T10:30:00.000Z"),
			fareLegFull("rail", "rodalies", "R4", "71801", "Barcelona-Sants", "79009", "Barcelona-El Clot",
				"2026-11-24T10:40:00.000Z", "2026-11-24T10:50:00.000Z"),
		)
		if rodReentry == nil || rodReentry.Get("needsRevalidation") != true {
			t.Fatalf("expected Rodalies re-entry to require revalidation, got %v", rodReentry)
		}
		if ten := rodReentry.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 2.6 || ten.Num("tickets") != 2 {
			t.Errorf("Rodalies re-entry T-casual = %v, want 2.60 / 2 tickets", ten)
		}

		// FGC same-station platform interchange (PC1 -> PC2) stays in 1 validation.
		fgcSame := fareOf(t,
			fareLegFull("rail", "fgc", "S2", "BT1", "Bellaterra", "PC1", "Pl. Catalunya",
				"2026-11-24T10:00:00.000Z", "2026-11-24T10:30:00.000Z"),
			fareLegFull("rail", "fgc", "L6", "PC2", "Pl. Catalunya", "SR1", "Sarrià",
				"2026-11-24T10:38:00.000Z", "2026-11-24T10:48:00.000Z"),
		)
		if fgcSame == nil || fgcSame.Get("needsRevalidation") != false {
			t.Fatalf("expected FGC same-station interchange to stay in 1 validation, got %v", fgcSame)
		}
		if ten := fgcSame.ObjAt("perTripWithTen"); ten == nil || ten.Num("price") != 1.3 || ten.Num("tickets") != 1 {
			t.Errorf("FGC same-station T-casual = %v, want 1.30 / 1 ticket", ten)
		}
	})

	t.Run("3-leg expired Mataro Bus trip groups into 2 sequential windows", func(t *testing.T) {
		testFareTable(t)
		f := fareOf(t,
			fareLegObj("", "A", "B", "2026-11-24T10:00:00.000Z", "2026-11-24T10:15:00.000Z"),
			fareLegObj("", "B", "C", "2026-11-24T10:30:00.000Z", "2026-11-24T10:45:00.000Z"),
			fareLegObj("", "C", "D", "2026-11-24T11:20:00.000Z", "2026-11-24T11:35:00.000Z"),
		)
		if f == nil {
			t.Fatal("expected fare for 3-leg Mataró Bus trip")
		}
		if f.Get("needsRevalidation") != true {
			t.Errorf("needsRevalidation = %v, want true", f.Get("needsRevalidation"))
		}
		if s := f.ObjAt("cheapestSingle"); s == nil || s.Num("tickets") != 2 || s.Num("price") != 3.4 {
			t.Errorf("Mataró single = %v, want 3.40 / 2 tickets", s)
		}
		if ten := f.ObjAt("perTripWithTen"); ten == nil || ten.Num("tickets") != 2 || ten.Num("price") != 0.97 {
			t.Errorf("Mataró T-10 = %v, want 0.97 / 2 tickets", ten)
		}
		var atmTen *Obj
		for _, x := range f.Arr("options") {
			o := x.(*Obj)
			if o.Str("product") == "atm_t_casual_1z" {
				atmTen = o
			}
		}
		if atmTen == nil || atmTen.Num("tickets") != 2 || atmTen.Num("price") != 2.6 {
			t.Errorf("Mataró ATM T-casual = %v, want 2.60 / 2 tickets", atmTen)
		}
	})
}
