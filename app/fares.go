package main

// Indicative ticket prices for planner itineraries (plan steps 4.2 & 4.3).
// The table is src/data/fares.json, imported from the ATM Area de Barcelona
// GTFS-Fares v2 feed (CGIM / NAP 2059) by scripts/import_atm_fares.js, plus
// the non-GTFS override layer (Mataró Bus own tickets, Aerobús, Airport Metro,
// and non-integrated route exclusions such as Cremallera de Núria).
// A price is given only where the data supports it: a journey whose zones or
// integration status are not known gets "fare": null, never a guess.

import (
	"encoding/json"
	"log"
	"math"
	"os"
	"slices"
	"strings"
)

type fareTable struct {
	ValidFrom string   `json:"validFrom"`
	Currency  string   `json:"currency"`
	Sources   []string `json:"sources"`
	ATM       struct {
		Single       []float64 `json:"single"`
		TCasual      []float64 `json:"tCasual"`
		TCasualTrips float64   `json:"tCasualTrips"`
		TUsual       []float64 `json:"tUsual"`
		TJove        float64   `json:"tJove"`
		Transfer     struct {
			WindowSeconds []float64 `json:"windowSeconds"`
			MaxTransfers  int       `json:"maxTransfers"`
		} `json:"transfer"`
	} `json:"atm"`
	MataroBus struct {
		Zone                  int     `json:"zone"`
		Sector                string  `json:"sector"`
		Single                float64 `json:"single"`
		SingleTransferSeconds float64 `json:"singleTransferSeconds"`
		T10                   float64 `json:"t10"`
		T10Trips              float64 `json:"t10Trips"`
	} `json:"mataroBus"`
	Overrides struct {
		Aerobus struct {
			Routes []string `json:"routes"`
			Single float64  `json:"single"`
			Return float64  `json:"return"`
			Note   string   `json:"note"`
		} `json:"aerobus"`
		AirportMetro struct {
			Lines     []string `json:"lines"`
			StopIDs   []string `json:"stopIds"`
			StopNames []string `json:"stopNames"`
			Single    float64  `json:"single"`
			Note      string   `json:"note"`
		} `json:"airportMetro"`
		NonIntegratedRoutes map[string][]string `json:"nonIntegratedRoutes"`
		STIRoutes           map[string][]string `json:"stiRoutes"`
	} `json:"overrides"`
	SectorZones       map[string]map[string]int `json:"sectorZones"`
	BoundaryPairs     [][2]string               `json:"boundaryPairs"`
	BoundaryNamePairs [][2]string               `json:"boundaryNamePairs"`
	StopSectors       map[string]string         `json:"stopSectors"`
	Stations          map[string]string         `json:"stations"`

	// Derived lookup maps populated in readFareTable.
	boundaryStopSet     map[string]bool
	boundaryNameSet     map[string]bool
	nonIntegratedSet    map[string]bool // "agency:LINE" (uppercased line)
	aerobusRouteSet     map[string]bool
	airportMetroLineSet map[string]bool
	airportStopIDs      map[string]bool
	airportStopNames    map[string]bool
}

// fares is set once at start-up (or by a test) and only read afterwards.
var fares *fareTable

func loadFares(path string) {
	t, err := readFareTable(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[Fares] Could not load fares.json: %v", err)
		}
		return
	}
	fares = t
}

func farePairKey(a, b string) string {
	if a < b {
		return a + "|" + b
	}
	return b + "|" + a
}

func readFareTable(path string) (*fareTable, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t := &fareTable{}
	if err := json.Unmarshal(b, t); err != nil {
		return nil, err
	}
	if len(t.ATM.Single) != 7 || len(t.ATM.TCasual) != 7 || len(t.ATM.Transfer.WindowSeconds) != 7 {
		return nil, os.ErrInvalid
	}
	if t.ATM.Transfer.MaxTransfers <= 0 {
		t.ATM.Transfer.MaxTransfers = 3
	}
	t.boundaryStopSet = make(map[string]bool, len(t.BoundaryPairs))
	for _, p := range t.BoundaryPairs {
		if p[0] != "" && p[1] != "" {
			t.boundaryStopSet[farePairKey(p[0], p[1])] = true
		}
	}
	t.boundaryNameSet = make(map[string]bool, len(t.BoundaryNamePairs))
	for _, p := range t.BoundaryNamePairs {
		if p[0] != "" && p[1] != "" {
			t.boundaryNameSet[farePairKey(p[0], p[1])] = true
		}
	}
	t.nonIntegratedSet = make(map[string]bool)
	for ag, lines := range t.Overrides.NonIntegratedRoutes {
		ag = strings.ToLower(strings.TrimSpace(ag))
		for _, l := range lines {
			t.nonIntegratedSet[ag+":"+strings.ToUpper(strings.TrimSpace(l))] = true
		}
	}
	t.aerobusRouteSet = make(map[string]bool, len(t.Overrides.Aerobus.Routes))
	for _, r := range t.Overrides.Aerobus.Routes {
		t.aerobusRouteSet[strings.ToUpper(strings.TrimSpace(r))] = true
	}
	t.airportMetroLineSet = make(map[string]bool, len(t.Overrides.AirportMetro.Lines))
	for _, l := range t.Overrides.AirportMetro.Lines {
		if norm := strings.ToUpper(strings.TrimSpace(l)); norm != "" {
			t.airportMetroLineSet[norm] = true
		}
	}
	t.airportStopIDs = make(map[string]bool, len(t.Overrides.AirportMetro.StopIDs))
	for _, id := range t.Overrides.AirportMetro.StopIDs {
		t.airportStopIDs[strings.TrimSpace(id)] = true
	}
	t.airportStopNames = make(map[string]bool, len(t.Overrides.AirportMetro.StopNames))
	for _, n := range t.Overrides.AirportMetro.StopNames {
		t.airportStopNames[foldStationName(n)] = true
	}
	return t, nil
}

func fareRound(x float64) float64 { return math.Round(x*1000) / 1000 }

// sectorZoneCount is the ATM zone count between two sectors, from the
// checked-in ATM GTFS-Fares v2 matrix (reverse direction only as fallback).
func (t *fareTable) sectorZoneCount(from, to string) (int, bool) {
	if n, ok := t.SectorZones[from][to]; ok {
		return n, true
	}
	if n, ok := t.SectorZones[to][from]; ok {
		return n, true
	}
	return 0, false
}

func normalizeFareAgency(agency string) string {
	ag := strings.ToLower(strings.TrimSpace(agency))
	switch ag {
	case "renfe_rodalies", "rodalies", "renfe":
		return "rodalies"
	case "tmb", "tmb_metro", "tmb_bus":
		return "tmb"
	default:
		return ag
	}
}

func canonicalFareStopKey(agency, stopID string) string {
	ag := normalizeFareAgency(agency)
	id := strings.TrimSpace(stopID)
	if ag == "" || id == "" {
		return ""
	}
	return ag + ":" + id
}

func isZone1DefaultAgency(agency string) bool {
	switch normalizeFareAgency(agency) {
	case "tmb", tramTbxAgencyID, tramTbsAgencyID:
		return true
	default:
		return false
	}
}

// stopSector resolves an ATM sector for a stop, preferring the exact
// agency:stopId entry from stop_areas.txt, then defaulting TMB and TRAM urban
// stops to ATM sector "1", and falling back to folded station name for rail
// agencies.
func (t *fareTable) stopSector(agency, stopID, name string) (string, bool) {
	if key := canonicalFareStopKey(agency, stopID); key != "" {
		if sec, ok := t.StopSectors[key]; ok {
			return sec, true
		}
		// FGC platform stop IDs (e.g. "PC1") strip trailing digits to parent "PC".
		if strings.EqualFold(agency, "fgc") {
			trimmed := strings.TrimRight(stopID, "0123456789")
			if trimmed != "" && trimmed != stopID {
				if sec, ok := t.StopSectors["fgc:"+trimmed]; ok {
					return sec, true
				}
			}
		}
	}
	if isZone1DefaultAgency(agency) {
		return "1", true
	}
	if sec, ok := t.Stations[foldStationName(name)]; ok {
		return sec, true
	}
	return "", false
}

// isBoundaryPair reports whether (from, to) has a priority-1 ROD_Z1/FGC_Z1
// 1-zone boundary override (applies to multi-trip products like T-casual only).
func (t *fareTable) isBoundaryPair(fromAg, fromID, fromName, toAg, toID, toName string) bool {
	if fk, tk := canonicalFareStopKey(fromAg, fromID), canonicalFareStopKey(toAg, toID); fk != "" && tk != "" {
		if t.boundaryStopSet[farePairKey(fk, tk)] {
			return true
		}
		// Also try stripping FGC platform digits.
		if strings.EqualFold(fromAg, "fgc") {
			if tr := strings.TrimRight(fromID, "0123456789"); tr != "" && tr != fromID {
				fk = "fgc:" + tr
			}
		}
		if strings.EqualFold(toAg, "fgc") {
			if tr := strings.TrimRight(toID, "0123456789"); tr != "" && tr != toID {
				tk = "fgc:" + tr
			}
		}
		if t.boundaryStopSet[farePairKey(fk, tk)] {
			return true
		}
	}
	fn, tn := foldStationName(fromName), foldStationName(toName)
	if fn != "" && tn != "" && t.boundaryNameSet[farePairKey(fn, tn)] {
		return true
	}
	return false
}

func (t *fareTable) legZones(fromAg, fromID, fromName, toAg, toID, toName string) (n int, fromSec, toSec string, boundary bool, ok bool) {
	fromSec, ok1 := t.stopSector(fromAg, fromID, fromName)
	toSec, ok2 := t.stopSector(toAg, toID, toName)
	if !ok1 || !ok2 {
		return 0, "", "", false, false
	}
	n, ok = t.sectorZoneCount(fromSec, toSec)
	if !ok {
		return 0, "", "", false, false
	}
	if n > 1 && t.isBoundaryPair(fromAg, fromID, fromName, toAg, toID, toName) {
		boundary = true
	}
	return n, fromSec, toSec, boundary, true
}

func (t *fareTable) isNonIntegratedLeg(l fareLeg) bool {
	if l.agency == "" || l.lineCode == "" {
		return false
	}
	return t.nonIntegratedSet[normalizeFareAgency(l.agency)+":"+strings.ToUpper(l.lineCode)]
}

func (t *fareTable) isAerobusLeg(l fareLeg) bool {
	if l.lineCode == "" {
		return false
	}
	code := strings.ToUpper(strings.TrimSpace(l.lineCode))
	if !t.aerobusRouteSet[code] {
		return false
	}
	return l.agency == "" || strings.EqualFold(l.agency, "amb") || strings.EqualFold(l.agency, "aerobus")
}

func (t *fareTable) isAirportMetroLeg(l fareLeg) bool {
	mode := strings.ToLower(strings.TrimSpace(l.mode))
	if mode == "bus" || mode == "tram" {
		return false
	}
	checkStop := func(id, name string) bool {
		if id != "" && t.airportStopIDs[strings.TrimSpace(id)] {
			return true
		}
		if name != "" && t.airportStopNames[foldStationName(name)] {
			return true
		}
		return false
	}
	if !checkStop(l.fromID, l.fromName) && !checkStop(l.toID, l.toName) {
		return false
	}
	code := strings.ToUpper(strings.TrimSpace(l.lineCode))
	if code == "" {
		return false
	}
	if len(t.airportMetroLineSet) > 0 {
		return t.airportMetroLineSet[code]
	}
	return code == "L9S" || code == "L9 SUD"
}

func isTMBMetroLeg(l fareLeg) bool {
	mode := strings.ToLower(strings.TrimSpace(l.mode))
	if mode != "metro" && mode != "rail" {
		return false
	}
	ag := strings.ToLower(strings.TrimSpace(l.agency))
	return ag == "tmb" || ag == "tmb_metro"
}

type fareLeg struct {
	mode              string
	agency            string
	lineCode          string
	fromID, toID      string
	fromName, toName  string
	boardMs, alightMs int64
}

func isMataroBusLeg(l fareLeg) bool {
	if l.mode != "" && l.mode != "bus" {
		return false
	}
	return l.agency == "" || l.agency == mataroAgency.ID
}

func isATMIntegratedLeg(l fareLeg) bool {
	switch l.mode {
	case "rail", "metro", "tram":
		return true
	case "bus":
		return normalizeFareAgency(l.agency) == "tmb"
	default:
		return false
	}
}

// closedGateNetwork returns the closed-gate network identifier for ATM-integrated
// legs whose fare gates allow in-station transfers on a single ticket.
// Open-gate modes (bus, tram) and unknown operators return "".
func closedGateNetwork(l fareLeg) string {
	ag := normalizeFareAgency(l.agency)
	switch l.mode {
	case "metro":
		if ag == "tmb" {
			return "tmb_metro"
		}
	case "rail":
		switch ag {
		case "rodalies", "fgc":
			return ag
		}
	}
	return ""
}

func canonicalClosedGateStopID(agency, stopID string) string {
	ag := normalizeFareAgency(agency)
	id := strings.TrimSpace(stopID)
	if ag == "" || id == "" {
		return ""
	}
	if ag == "fgc" {
		if trimmed := strings.TrimRight(id, "0123456789"); trimmed != "" {
			id = trimmed
		}
	}
	return ag + ":" + id
}

// sameClosedGateStation reports whether two consecutive legs stay inside the
// same closed-gate network and transfer at the same station.
func sameClosedGateStation(prev, next fareLeg) bool {
	net := closedGateNetwork(prev)
	if net == "" || net != closedGateNetwork(next) {
		return false
	}
	if prevID, nextID := canonicalClosedGateStopID(prev.agency, prev.toID), canonicalClosedGateStopID(next.agency, next.fromID); prevID != "" && prevID == nextID {
		return true
	}
	if prevName, nextName := foldStationName(prev.toName), foldStationName(next.fromName); prevName != "" && prevName == nextName {
		return true
	}
	return false
}

// maxSectorSpan returns the maximum pairwise ATM zone count across all sectors.
func (t *fareTable) maxSectorSpan(sectors []string) (int, bool) {
	if len(sectors) == 0 {
		return 0, false
	}
	if len(sectors) == 1 {
		z, ok := t.sectorZoneCount(sectors[0], sectors[0])
		if !ok || z < 1 || z > 7 {
			return 0, false
		}
		return z, true
	}
	maxZ := 0
	for i := range sectors {
		for j := i + 1; j < len(sectors); j++ {
			z, ok := t.sectorZoneCount(sectors[i], sectors[j])
			if !ok || z < 1 || z > 7 {
				return 0, false
			}
			if z > maxZ {
				maxZ = z
			}
		}
	}
	if maxZ < 1 || maxZ > 7 {
		return 0, false
	}
	return maxZ, true
}

func fareLegsOf(itin *Obj) ([]fareLeg, bool) {
	raw := itin.Arr("legs")
	if len(raw) == 0 {
		return nil, false
	}
	out := make([]fareLeg, 0, len(raw))
	for _, r := range raw {
		l, _ := r.(*Obj)
		if l == nil {
			return nil, false
		}
		b, okb := parseDateJS(l.Str("boardAt"))
		a, oka := parseDateJS(l.Str("alightAt"))
		if !okb || !oka {
			return nil, false
		}
		lineCode := l.Str("lineCode")
		if lineCode == "" {
			lineCode = l.Str("lineId")
		}
		fl := fareLeg{
			lineCode: lineCode,
			boardMs:  int64(b),
			alightMs: int64(a),
		}
		if m, ok := l.Get("mode").(string); ok {
			fl.mode = strings.ToLower(strings.TrimSpace(m))
		}
		if ag, ok := l.Get("agencyId").(string); ok {
			fl.agency = ag
		}
		if fs := l.ObjAt("fromStop"); fs != nil {
			fl.fromID = fs.Str("id")
			fl.fromName = fs.Str("name")
		}
		if ts := l.ObjAt("toStop"); ts != nil {
			fl.toID = ts.Str("id")
			fl.toName = ts.Str("name")
		}
		out = append(out, fl)
	}
	return out, true
}

func (t *fareTable) maxTransfers() int {
	if t.ATM.Transfer.MaxTransfers > 0 {
		return t.ATM.Transfer.MaxTransfers
	}
	return 3
}

func closedNetworkKey(l fareLeg) string {
	if l.mode != "metro" && l.mode != "rail" {
		return ""
	}
	ag := normalizeFareAgency(l.agency)
	if ag == "" {
		return ""
	}
	return l.mode + ":" + ag
}

func normalizedStationID(agency, stopID string) string {
	id := strings.TrimSpace(stopID)
	if id == "" {
		return ""
	}
	if normalizeFareAgency(agency) == "fgc" {
		if tr := strings.TrimRight(id, "0123456789"); tr != "" {
			id = tr
		}
	}
	return id
}

func isSameClosedStation(prev, curr fareLeg) bool {
	if pID, cID := normalizedStationID(prev.agency, prev.toID), normalizedStationID(curr.agency, curr.fromID); pID != "" && cID != "" && pID == cID {
		return true
	}
	if pName, cName := foldStationName(prev.toName), foldStationName(curr.fromName); pName != "" && cName != "" && pName == cName {
		return true
	}
	return false
}

type resolvedFareLeg struct {
	leg      fareLeg
	zones    int
	fromSec  string
	toSec    string
	boundary bool
	closed   string
}

func countBusWindows(legs []fareLeg, windowSec float64, maxTransfers int) int {
	if len(legs) == 0 {
		return 0
	}
	windows := 1
	winStartMs := legs[0].boardMs
	transfers := 0
	for i := 1; i < len(legs); i++ {
		elapsedSec := float64(legs[i].boardMs-winStartMs) / 1000
		if elapsedSec > windowSec || (maxTransfers > 0 && transfers >= maxTransfers) {
			windows++
			winStartMs = legs[i].boardMs
			transfers = 0
		} else {
			transfers++
		}
	}
	return windows
}

func (t *fareTable) windowZoneCount(legs []resolvedFareLeg) (int, bool) {
	m := len(legs)
	if m == 0 {
		return 0, false
	}
	if m == 1 {
		if legs[0].boundary {
			return 1, true
		}
		return legs[0].zones, true
	}
	endpoint := func(idx int) string {
		if idx%2 == 0 {
			return legs[idx/2].fromSec
		}
		return legs[idx/2].toSec
	}
	maxZ := 0
	totalEndpoints := 2 * m
	for i := 0; i < totalEndpoints; i++ {
		si := endpoint(i)
		for j := i + 1; j < totalEndpoints; j++ {
			z, ok := t.sectorZoneCount(si, endpoint(j))
			if !ok || z < 1 || z > 7 {
				return 0, false
			}
			if z > maxZ {
				maxZ = z
			}
		}
	}
	if maxZ < 1 || maxZ > 7 {
		return 0, false
	}
	return maxZ, true
}

func hasClosedNetwork(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func (t *fareTable) groupATMWindows(legs []resolvedFareLeg, windowSec float64, maxTransfers int) (windowCount int, maxZones int, ok bool) {
	if len(legs) == 0 {
		return 0, 0, false
	}
	winStartIdx := 0
	winStartMs := legs[0].leg.boardMs
	transfers := 0
	prevNet := legs[0].closed
	var visitedBuf [4]string
	visited := visitedBuf[:0]
	if prevNet != "" {
		visited = append(visited, prevNet)
	}
	closeWindow := func(endIdx int) bool {
		wz, wok := t.windowZoneCount(legs[winStartIdx:endIdx])
		if !wok {
			return false
		}
		windowCount++
		if wz > maxZones {
			maxZones = wz
		}
		return true
	}
	for i := 1; i < len(legs); i++ {
		curr := legs[i]
		currNet := curr.closed
		inNetwork := currNet != "" && currNet == prevNet && isSameClosedStation(legs[i-1].leg, curr.leg)
		elapsedSec := float64(curr.leg.boardMs-winStartMs) / 1000
		reentry := !inNetwork && currNet != "" && hasClosedNetwork(visited, currNet)
		overTransfers := !inNetwork && maxTransfers > 0 && transfers >= maxTransfers
		if elapsedSec > windowSec || reentry || overTransfers {
			if !closeWindow(i) {
				return 0, 0, false
			}
			winStartIdx = i
			winStartMs = curr.leg.boardMs
			transfers = 0
			visited = visitedBuf[:0]
			if currNet != "" {
				visited = append(visited, currNet)
			}
			prevNet = currNet
			continue
		}
		if !inNetwork {
			transfers++
		}
		if currNet != "" && !hasClosedNetwork(visited, currNet) {
			visited = append(visited, currNet)
		}
		prevNet = currNet
	}
	if !closeWindow(len(legs)) {
		return 0, 0, false
	}
	return windowCount, maxZones, true
}

func fareOpt(product, operator, kind string, price float64, tickets int, note string) *Obj {
	o := O("product", product, "operator", operator, "kind", kind, "price", fareRound(price), "tickets", float64(tickets))
	if note != "" {
		o.Set("note", note)
	}
	return o
}

// itineraryFare prices one planner itinerary: an *Obj, or nil when the
// price is not known or the route is not integrated.
func itineraryFare(itin *Obj) any {
	t := fares
	if t == nil {
		return nil
	}
	legs, ok := fareLegsOf(itin)
	if !ok {
		return nil
	}

	// Renfe's AVE, Avant and long-distance trains have their own fares, which
	// no open data gives: say nothing rather than an ATM or Rodalies price.
	if slices.ContainsFunc(legs, func(l fareLeg) bool { return l.agency == renfeLDAgencyID }) {
		return nil
	}
	n := len(legs)

	// Override 1: Aerobús (not ATM-integrated).
	aerobusCount := 0
	for _, l := range legs {
		if t.isAerobusLeg(l) {
			aerobusCount++
		}
	}
	if aerobusCount > 0 {
		if aerobusCount != n || t.Overrides.Aerobus.Single <= 0 {
			return nil
		}
		s := fareOpt("aerobus_single", "aerobus", "single", t.Overrides.Aerobus.Single*float64(n), n, t.Overrides.Aerobus.Note)
		return O(
			"currency", t.Currency, "validFrom", t.ValidFrom, "note", "preu orientatiu",
			"zones", nil,
			"cheapestSingle", s, "perTripWithTen", nil,
			"options", []any{s},
			"transferWindowMinutes", 0.0,
			"needsRevalidation", false,
		)
	}

	// Override 2: Airport Metro L9 Sud (Bitllet Aeroport; T-casual not valid).
	for _, l := range legs {
		if t.isAirportMetroLeg(l) {
			if t.Overrides.AirportMetro.Single <= 0 {
				return nil
			}
			if n > 1 {
				for _, leg := range legs {
					if !isTMBMetroLeg(leg) {
						return nil
					}
				}
			}
			s := fareOpt("tmb_airport_single", "tmb", "single", t.Overrides.AirportMetro.Single, 1, t.Overrides.AirportMetro.Note)
			return O(
				"currency", t.Currency, "validFrom", t.ValidFrom, "note", "preu orientatiu",
				"zones", O("count", 1.0, "from", "1", "to", "1", "basis", "Bitllet Aeroport (L9 Sud)"),
				"cheapestSingle", s, "perTripWithTen", nil,
				"options", []any{s},
				"transferWindowMinutes", 0.0,
				"needsRevalidation", false,
			)
		}
	}

	// Override 3: Non-STI routes (Cremallera de Núria, Montserrat, FGC RL1/RL2, Rodalies RT1/RL3/RL4).
	for _, l := range legs {
		if t.isNonIntegratedLeg(l) {
			return nil
		}
	}

	mataroLegs, atmLegs := 0, 0
	for _, l := range legs {
		if isMataroBusLeg(l) {
			mataroLegs++
		}
		if isATMIntegratedLeg(l) {
			atmLegs++
		}
	}
	if mataroLegs != n && atmLegs != n {
		return nil
	}
	var options []any
	var zonesObj *Obj
	var singles, tens []*Obj
	revalidate := false
	var windowSec float64

	if mataroLegs == n {
		// Mataro Bus: every stop is sector 3E, one ATM zone for a trip.
		zonesObj = O("count", 1.0, "from", t.MataroBus.Sector, "to", t.MataroBus.Sector,
			"basis", "Mataró Bus, tot dins el sector "+t.MataroBus.Sector)
		own := countBusWindows(legs, t.MataroBus.SingleTransferSeconds, 0)
		windowSec = t.MataroBus.SingleTransferSeconds
		atmTen := countBusWindows(legs, t.ATM.Transfer.WindowSeconds[0], t.maxTransfers())
		revalidate = own > 1 || atmTen > 1
		s1 := fareOpt("mataro_single", "mataro_bus", "single", t.MataroBus.Single*float64(own), own, "")
		t10 := fareOpt("mataro_t10", "mataro_bus", "ten", t.MataroBus.T10/t.MataroBus.T10Trips*float64(own), own, "")
		s2 := fareOpt("atm_single_1z", "atm", "single", t.ATM.Single[0]*float64(n), n, "")
		t2 := fareOpt("atm_t_casual_1z", "atm", "ten", t.ATM.TCasual[0]/t.ATM.TCasualTrips*float64(atmTen), atmTen, "")
		singles, tens = []*Obj{s1, s2}, []*Obj{t10, t2}
		options = []any{s1, t10, s2, t2}
	} else {
		visited := make([]string, 0, 2*n)
		singleGroups := make([][]string, 0, n)
		resolved := make([]resolvedFareLeg, 0, n)
		boundary := false
		for i, l := range legs {
			z, fSec, tSec, legBoundary, lok := t.legZones(l.agency, l.fromID, l.fromName, l.agency, l.toID, l.toName)
			if !lok || z < 1 || z > 7 {
				return nil
			}
			visited = append(visited, fSec, tSec)
			if i == 0 || !sameClosedGateStation(legs[i-1], l) {
				singleGroups = append(singleGroups, []string{fSec, tSec})
			} else {
				last := len(singleGroups) - 1
				singleGroups[last] = append(singleGroups[last], fSec, tSec)
			}
			resolved = append(resolved, resolvedFareLeg{
				leg:      l,
				zones:    z,
				fromSec:  fSec,
				toSec:    tSec,
				boundary: legBoundary,
				closed:   closedNetworkKey(l),
			})
			if n == 1 && i == 0 {
				boundary = legBoundary
			}
		}
		fromSec, toSec := visited[0], visited[len(visited)-1]
		total, ok := t.maxSectorSpan(visited)
		if !ok {
			return nil
		}
		// Priority-1 ROD_Z1/FGC_Z1 boundary overrides reduce multi-trip (T-casual)
		// to 1 zone on direct single-leg trips only; single ticket stays at the
		// sector-matrix zone count.
		tenZones := total
		tenNote := ""
		if boundary {
			tenZones = 1
			tenNote = "tarifa frontera 1 zona"
		}
		zonesObj = O("count", float64(total), "from", fromSec, "to", toSec,
			"basis", "sectors ATM "+fromSec+" → "+toSec)
		if boundary {
			zonesObj.Set("boundaryOneZoneMultiTrip", true)
		}
		// Size T-casual to the maximum zone count across all sequential validation
		// windows and iterate until cardZones stabilizes (at most 7 iterations).
		cardZones := tenZones
		windowCount := 1
		if n > 1 {
			var seen [8]bool
			bestValidZones := 0
			bestValidWindows := 0
			for iter := 0; iter < 7; iter++ {
				seen[cardZones] = true
				wc, maxZ, gok := t.groupATMWindows(resolved, t.ATM.Transfer.WindowSeconds[cardZones-1], t.maxTransfers())
				if !gok {
					return nil
				}
				windowCount = wc
				if maxZ <= cardZones && (bestValidZones == 0 || cardZones < bestValidZones) {
					bestValidZones = cardZones
					bestValidWindows = wc
				}
				if maxZ == cardZones {
					break
				}
				if seen[maxZ] {
					if bestValidZones > 0 {
						cardZones = bestValidZones
						windowCount = bestValidWindows
					} else if maxZ > cardZones {
						cardZones = maxZ
					}
					break
				}
				cardZones = maxZ
			}
		}
		windowSec = t.ATM.Transfer.WindowSeconds[cardZones-1]
		// Single tickets cover consecutive in-station transfers within the same
		// closed-gate network (TMB Metro, Rodalies, FGC); other transfers require
		// a new ticket. Boundary overrides do not apply to single tickets.
		singleTotal := 0.0
		for _, groupSectors := range singleGroups {
			gz, gok := t.maxSectorSpan(groupSectors)
			if !gok {
				return nil
			}
			singleTotal += t.ATM.Single[gz-1]
		}
		singleTickets := len(singleGroups)
		singleNote := ""
		if singleTickets > 1 {
			if singleTickets == n {
				singleNote = "un bitllet per tram"
			} else {
				singleNote = "bitllets separats per operador o estació"
			}
		}
		s := fareOpt("atm_single", "atm", "single", singleTotal, singleTickets, singleNote)
		singles = []*Obj{s}
		options = append(options, s)
		revalidate = windowCount > 1
		if revalidate {
			tenNote = "cal validar de nou: fora de la finestra de transbord"
		}
		c := fareOpt("atm_t_casual", "atm", "ten", float64(windowCount)*(t.ATM.TCasual[cardZones-1]/t.ATM.TCasualTrips), windowCount, tenNote)
		tens = []*Obj{c}
		options = append(options, c)
	}
	if len(singles) == 0 && len(tens) == 0 {
		return nil
	}
	cheapest := func(list []*Obj) any {
		var best *Obj
		for _, o := range list {
			if best == nil || o.Num("price") < best.Num("price") {
				best = o
			}
		}
		if best == nil {
			return nil
		}
		return best
	}
	return O(
		"currency", t.Currency, "validFrom", t.ValidFrom, "note", "preu orientatiu",
		"zones", zonesObj,
		"cheapestSingle", cheapest(singles), "perTripWithTen", cheapest(tens),
		"options", options,
		"transferWindowMinutes", math.Round(windowSec/60),
		"needsRevalidation", revalidate,
	)
}
