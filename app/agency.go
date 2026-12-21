package main

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

// Operators Arribo tracks. Phase 1 of the Catalonia plan
// (docs/catalonia-review/REPORT.md): line resolution goes through this list
// instead of hard-coding Mataró, so a second operator (Rodalies, FGC) is a
// new entry rather than a new code path. Today the list holds Mataró only
// and every answer is the same as before.

// Agency is one transit operator.
type Agency struct {
	// ID is stored in the history tables' agency_id column and used as the
	// line resolution's Type.
	ID string
	// Name is the operator label line resolution reports.
	Name string
	// Mode is stored in the history tables' mode column (GTFS-style: bus,
	// rail, metro, tram).
	Mode string
	// DefaultColor is used when a line's own colour is unknown.
	DefaultColor string
	// LineIDs are the operator's line ids, in catalog order. Read-only:
	// callers must not modify the slice.
	LineIDs []string
	// Bounds is the box a vehicle fix must fall in to be accepted.
	Bounds GeoBounds
	// LineInk is the text colour on each line's colour (GTFS route_text_color;
	// for Mataró the design system's on-line-N values). Data, never computed.
	LineInk map[string]string
	// Center and Zoom are the map's starting view when this is the only operator.
	Center [2]float64
	Zoom   float64
	// matchLine takes a lower-cased line id with any "line-" / "linia-"
	// prefix removed and returns the operator's own id for that line, or
	// ok=false when the line is not this operator's.
	matchLine func(clean string) (id string, ok bool)
}

// GeoBounds is a lat/lon box, edges included.
type GeoBounds struct{ MinLat, MaxLat, MinLon, MaxLon float64 }

// contains reports whether a finite fix lies in the box.
func (b GeoBounds) contains(lat, lon float64) bool {
	return isFinite(lat) && isFinite(lon) && lat >= b.MinLat && lat <= b.MaxLat && lon >= b.MinLon && lon <= b.MaxLon
}

// hasLine reports whether id is exactly one of the operator's line ids.
func (a *Agency) hasLine(id string) bool { return containsString(a.LineIDs, id) }

// lineIDsAny is LineIDs as a fresh []any, for JSON values.
func (a *Agency) lineIDsAny() []any {
	out := make([]any, len(a.LineIDs))
	for i, id := range a.LineIDs {
		out[i] = id
	}
	return out
}

var mataroAgency = &Agency{
	ID:           "mataro",
	Name:         "Mataró Bus",
	Mode:         "bus",
	DefaultColor: "#009485",
	LineIDs:      mataroLineIDList,
	Bounds:       GeoBounds{MinLat: 41.45, MaxLat: 41.65, MinLon: 2.30, MaxLon: 2.55},
	Center:       [2]float64{41.54, 2.44},
	Zoom:         13,
	LineInk: map[string]string{
		"1": "#09090b", "2": "#ffffff", "3": "#09090b", "4": "#09090b",
		"5": "#09090b", "6": "#09090b", "7": "#09090b", "8": "#ffffff",
	},
	matchLine: func(clean string) (string, bool) {
		id := reRegMataroPrefix.ReplaceAllLiteralString(clean, "")
		if reRegL18.MatchString(id) {
			id = id[1:]
		}
		if !containsString(mataroLineIDList, id) {
			return "", false
		}
		return id, true
	},
}

// agencies is checked in order; the first operator that claims a line id
// resolves it.
var agencies = []*Agency{mataroAgency}

// agencyForLine finds the operator a cleaned line id belongs to.
func agencyForLine(clean string) (*Agency, string, bool) {
	for _, a := range agencies {
		if id, ok := a.matchLine(clean); ok {
			return a, id, true
		}
	}
	return nil, "", false
}

// mataroLineIDList is Mataró's lines. A separate variable so the matcher
// above can use it without referring to mataroAgency itself (Go rejects a
// package variable whose initializer refers to the variable).
var mataroLineIDList = []string{"1", "2", "3", "4", "5", "6", "7", "8"}

func containsString(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// catalogOperators describes the registered operators for the line catalog:
// id, name, mode, how many lines and the map area their vehicles cover.
func catalogOperators(lines []any) []any {
	counts := map[string]float64{}
	for _, x := range lines {
		if l, ok := x.(*Obj); ok {
			if a, _, ok := agencyForLine(jsLower(jsString(l.Get("id")))); ok {
				counts[a.ID]++
			}
		}
	}
	out := []any{}
	for _, a := range agencies {
		b := a.Bounds
		prov := operatorProvenanceFor(operatorInfo{ID: a.ID, Mode: a.Mode, Tier: "measured", Method: "gps"})
		out = append(out, O(
			"id", a.ID, "name", a.Name, "shortName", a.Name, "mode", a.Mode, "lineCount", counts[a.ID],
			"bounds", O("minLat", b.MinLat, "maxLat", b.MaxLat, "minLon", b.MinLon, "maxLon", b.MaxLon),
			"center", []any{a.Center[0], a.Center[1]}, "zoom", a.Zoom,
			"trackable", true,
			// Additive: live GPS from the operator's SIRI feed, and the credit.
			"positions", prov.Positions, "realtime", prov.Realtime, "attribution", mataroAttribution,
		))
	}
	return out
}

// catalogLine is a catalog line with its operator id and text colour added.
func catalogLine(l *Obj) *Obj {
	out := spreadAny(O(), l)
	a, id, ok := agencyForLine(jsLower(jsString(l.Get("id"))))
	if !ok {
		return out
	}
	out.Set("agencyId", a.ID)
	out.Set("trackable", true)
	if ink, ok := a.LineInk[id]; ok {
		out.Set("textColor", ink)
	} else {
		out.Set("textColor", nil)
	}
	return out
}

// railCatalog adds the GTFS-RT operators' lines (Rodalies, FGC: names and
// colours from their imported timetables) to the line catalog, in the order
// of reportOperators. They are not trackable yet (no live line view), so the
// client lists them for colours and Dades but not as lines to follow.
// profileSamplePoints returns up to 3 representative [lat, lon] points (start,
// middle, end) for a line profile so spatial deduplication matches express/long
// interurban routes even when Directions[0] is reversed or stops cluster at one end.
func profileSamplePoints(prof *rtLineProfile) [][2]float64 {
	if prof == nil || len(prof.Directions) == 0 {
		return nil
	}
	d := prof.Directions[0]
	var pts [][2]float64
	add := func(lat, lon float64) {
		if lat == 0 && lon == 0 {
			return
		}
		pts = append(pts, [2]float64{lat, lon})
	}
	if n := len(d.Stops); n > 0 {
		add(d.Stops[0].Lat, d.Stops[0].Lon)
		if n > 2 {
			add(d.Stops[n/2].Lat, d.Stops[n/2].Lon)
		}
		if n > 1 {
			add(d.Stops[n-1].Lat, d.Stops[n-1].Lon)
		}
		return pts
	}
	if n := len(d.Geometry); n > 0 {
		add(d.Geometry[0][0], d.Geometry[0][1])
		if n > 2 {
			add(d.Geometry[n/2][0], d.Geometry[n/2][1])
		}
		if n > 1 {
			add(d.Geometry[n-1][0], d.Geometry[n-1][1])
		}
	}
	return pts
}

func profileMidpoint(prof *rtLineProfile) (float64, float64, bool) {
	pts := profileSamplePoints(prof)
	if len(pts) == 0 {
		return 0, 0, false
	}
	p := pts[len(pts)/2]
	return p[0], p[1], true
}

// profileStopPoints returns all non-zero stop coordinates across directions of
// prof, falling back to profileSamplePoints when stops are absent.
func profileStopPoints(prof *rtLineProfile) [][2]float64 {
	if prof == nil || len(prof.Directions) == 0 {
		return nil
	}
	var pts [][2]float64
	for _, d := range prof.Directions {
		for _, st := range d.Stops {
			if st.Lat == 0 && st.Lon == 0 {
				continue
			}
			pts = append(pts, [2]float64{st.Lat, st.Lon})
		}
	}
	if len(pts) > 0 {
		return pts
	}
	return profileSamplePoints(prof)
}

const (
	gencatStopMatchRadiusKm   = 0.5
	gencatStopDedupRadiusKm   = 0.05
	gencatMinStopOverlapCount = 2
	gencatMinStopOverlapRatio = 0.5
	gencatStopBoundsPadDeg    = 0.006
)

type dedicatedBusLine struct {
	code   string
	stops  [][2]float64
	bounds GeoBounds
}

type dedicatedBusCodeEntry struct {
	agencyID string
	pts      [][2]float64
}

type dedicatedBusIndex struct {
	byCode   map[string][]dedicatedBusCodeEntry
	byAgency map[string][]dedicatedBusLine
}

func newDedicatedBusIndex() *dedicatedBusIndex {
	return &dedicatedBusIndex{
		byCode:   map[string][]dedicatedBusCodeEntry{},
		byAgency: map[string][]dedicatedBusLine{},
	}
}

func dedupGeoPoints(pts [][2]float64, minDistKm float64) [][2]float64 {
	if len(pts) == 0 {
		return nil
	}
	out := make([][2]float64, 0, len(pts))
	for _, p := range pts {
		if p[0] == 0 && p[1] == 0 {
			continue
		}
		dup := false
		for _, q := range out {
			if haversineKm(p[0], p[1], q[0], q[1]) <= minDistKm {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, p)
		}
	}
	return out
}

func geoBoundsForPoints(pts [][2]float64, padDeg float64) GeoBounds {
	b := GeoBounds{MinLat: pts[0][0], MaxLat: pts[0][0], MinLon: pts[0][1], MaxLon: pts[0][1]}
	for _, p := range pts[1:] {
		if p[0] < b.MinLat {
			b.MinLat = p[0]
		}
		if p[0] > b.MaxLat {
			b.MaxLat = p[0]
		}
		if p[1] < b.MinLon {
			b.MinLon = p[1]
		}
		if p[1] > b.MaxLon {
			b.MaxLon = p[1]
		}
	}
	b.MinLat -= padDeg
	b.MaxLat += padDeg
	b.MinLon -= padDeg
	b.MaxLon += padDeg
	return b
}

func hasASCIIEdgeDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			return true
		}
	}
	return false
}

// gencatNormCodeCandidates returns normalized lookup keys for a gencat_bus
// display code, supporting compound multi-token codes (e.g. "424 425",
// "591 BUC", "L5-L6") and one-way numeric-to-L expansion (e.g. "1361" -> "L1361").
func gencatNormCodeCandidates(displayCode string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(norm string) {
		if norm == "" || seen[norm] {
			return
		}
		seen[norm] = true
		out = append(out, norm)
	}
	addWithLVariant := func(norm string) {
		if norm == "" {
			return
		}
		add(norm)
		if norm[0] >= '0' && norm[0] <= '9' {
			add("l" + norm)
		}
	}

	addWithLVariant(ambNormLine(displayCode))

	tokens := strings.FieldsFunc(displayCode, func(r rune) bool {
		return unicode.IsSpace(r) || r == '/' || r == ','
	})
	for _, tok := range tokens {
		addWithLVariant(ambNormLine(tok))
		if strings.Contains(tok, "-") {
			parts := strings.Split(tok, "-")
			allHaveDigit := len(parts) > 1
			for _, p := range parts {
				if !hasASCIIEdgeDigit(p) {
					allHaveDigit = false
					break
				}
			}
			if allHaveDigit {
				for _, p := range parts {
					addWithLVariant(ambNormLine(p))
				}
			}
		}
	}
	return out
}

// gencatSubAgencyToDedicatedOperator maps Generalitat GTFS concessionaire names
// to the dedicated operator IDs that cover their network when loaded.
func gencatSubAgencyToDedicatedOperator(subAgency string) []string {
	switch strings.ToLower(strings.TrimSpace(subAgency)) {
	case "sarfa sl", "sarfa, sl", "sarfa, s.l.":
		return []string{movSarfaAgencyID}
	case "marfina bus, sa", "marfina bus sa", "marfina bus, s.a.":
		return []string{movLleidaAgencyID, movSarbusAgencyID, movVallesAgencyID}
	case "circuitos ruri slu", "empresa pujol i pujol, sl", "pujol i pujol, sl":
		return []string{movCostaAgencyID}
	case "barcelona bus, sl", "barcelona bus sl i sarfa", "eix-bus, sa", "empresa sagalés, sa", "empresa sagales, sa":
		return []string{sagalesAgencyID}
	case "transports ciutat comtal, sa", "transports ciutat comtal sa", "transports ciutat comtal, s.a.", "tcc", "moventis tcc":
		return []string{movTccAgencyID}
	case "empresa casas, sa", "empresa casas sa", "empresa casas, s.a.", "casas, sa", "moventis":
		return []string{movAgencyID}
	case "amb", "amb mobilitat", "àrea metropolitana de barcelona", "area metropolitana de barcelona",
		"tusgsal", "transports urbans i serveis generals, sal", "direxis tusgsal",
		"mohn, sl", "mohn sl", "oliveras, sl", "oliveras sl", "rosanbus, sl", "rosanbus sl",
		"baixbus", "baixas bus", "authosa", "autos hospi, sa":
		return []string{ambAgencyID}
	case "tmb", "transports metropolitans de barcelona", "transports de barcelona, sa", "transports de barcelona sa":
		return []string{tmbAgencyID}
	case "atm", "atm urban", "urbans de catalunya",
		"fisa", "transports públics de figueres", "transports publics de figueres",
		"teisa", "transports elèctrics interurbans, sa", "transports electrics interurbans, sa",
		"empresa plana", "empresa plana, sl", "autocars plana",
		"hife", "hife, sa", "hife s.a.",
		"alsina graells", "alsa":
		return []string{atmUrbanAgencyID}
	default:
		return nil
	}
}

// recordDedicatedBus registers a non-gencat_bus bus line's normalized code and
// per-agency stop coordinates so overlapping Generalitat interurban copies
// (e.g. gencat_bus C10 duplicating moventis:C-10, gencat_bus N82 duplicating
// sagales:N82, or raw L#### routes duplicating moventis_sarfa / sagales) are
// hidden from the rider catalog without shadowing unrelated towns or operators.
func recordDedicatedBus(idx *dedicatedBusIndex, agencyID, code string, prof *rtLineProfile) {
	if idx == nil {
		return
	}
	pts := dedupGeoPoints(profileStopPoints(prof), gencatStopDedupRadiusKm)
	if len(pts) == 0 {
		// Never shadow unrelated gencat_bus lines across Catalonia when a
		// dedicated operator line has no geometry to prove geographic overlap.
		return
	}
	entry := dedicatedBusCodeEntry{agencyID: agencyID, pts: pts}
	addCode := func(norm string) {
		if norm == "" {
			return
		}
		idx.byCode[norm] = append(idx.byCode[norm], entry)
		if alias, ok := gencatBusScheduleAliases[norm]; ok && alias != "" && alias != norm {
			idx.byCode[alias] = append(idx.byCode[alias], entry)
		}
	}
	norm := ambNormLine(code)
	addCode(norm)
	if agencyID == atmUrbanAgencyID {
		if unpref := atmUrbanUnprefixedCode(code); unpref != "" {
			if unprefNorm := ambNormLine(unpref); unprefNorm != "" && unprefNorm != norm {
				addCode(unprefNorm)
			}
		}
	}
	if agencyID != "" {
		idx.byAgency[agencyID] = append(idx.byAgency[agencyID], dedicatedBusLine{
			code:   code,
			stops:  pts,
			bounds: geoBoundsForPoints(pts, gencatStopBoundsPadDeg),
		})
	}
}

func countMatchedGeoPoints(pts, ref [][2]float64, radiusKm float64) int {
	matched := 0
	for _, cp := range pts {
		for _, dp := range ref {
			if haversineKm(cp[0], cp[1], dp[0], dp[1]) <= radiusKm {
				matched++
				break
			}
		}
	}
	return matched
}

func hasCodeGeographicOverlap(prof *rtLineProfile, candSamples, candStops, dedPts [][2]float64) bool {
	if len(dedPts) == 0 || len(candSamples) == 0 {
		return false
	}
	if countMatchedGeoPoints(candSamples, dedPts, 2.0) >= 2 && countMatchedGeoPoints(dedPts, candSamples, 2.0) >= 2 {
		return true
	}
	distinctStops := dedupGeoPoints(candStops, gencatStopDedupRadiusKm)
	if len(distinctStops) == 0 {
		return false
	}
	minStops := min(gencatMinStopOverlapCount, len(distinctStops))
	matchedStops := countMatchedGeoPoints(distinctStops, dedPts, gencatStopMatchRadiusKm)
	return matchedStops >= minStops && float64(matchedStops)/float64(len(distinctStops)) >= gencatMinStopOverlapRatio
}

func findDedicatedCodeOverlap(agencyID, norm string, prof *rtLineProfile, candSamples, candStops [][2]float64, dedicated *dedicatedBusIndex) (string, bool) {
	if norm == "" {
		return "", false
	}
	for _, entry := range dedicated.byCode[norm] {
		if agencyID != "" && entry.agencyID == agencyID {
			continue
		}
		if hasCodeGeographicOverlap(prof, candSamples, candStops, entry.pts) {
			return entry.agencyID, true
		}
	}
	return "", false
}

func hasDedicatedCodeOverlap(agencyID, norm string, prof *rtLineProfile, candSamples, candStops [][2]float64, dedicated *dedicatedBusIndex) bool {
	_, ok := findDedicatedCodeOverlap(agencyID, norm, prof, candSamples, candStops, dedicated)
	return ok
}

// busCatalogDuplicateSuperseder reports whether a bus route duplicates an
// already emitted higher-precedence bus route in dedicated and returns the
// superseding operator ID.
func busCatalogDuplicateSuperseder(agencyID, code, displayCode, subAgency string, prof *rtLineProfile, dedicated *dedicatedBusIndex) (string, bool) {
	if dedicated == nil || prof == nil {
		return "", false
	}
	if agencyID == gencatBusAgencyID {
		if winner, ok := gencatBusDuplicateSuperseder(displayCode, subAgency, prof, dedicated); ok {
			return winner, true
		}
		if code != "" && code != displayCode {
			if winner, ok := gencatBusDuplicateSuperseder(code, subAgency, prof, dedicated); ok {
				return winner, true
			}
		}
		return "", false
	}
	candSamples := profileSamplePoints(prof)
	if len(candSamples) == 0 {
		return "", false
	}
	candStops := profileStopPoints(prof)
	if norm := ambNormLine(displayCode); norm != "" {
		if winner, ok := findDedicatedCodeOverlap(agencyID, norm, prof, candSamples, candStops, dedicated); ok {
			return winner, true
		}
	}
	if code != "" && code != displayCode {
		if norm := ambNormLine(code); norm != "" {
			if winner, ok := findDedicatedCodeOverlap(agencyID, norm, prof, candSamples, candStops, dedicated); ok {
				return winner, true
			}
		}
	}
	return "", false
}

// isBusCatalogDuplicate reports whether a bus route duplicates an already
// emitted higher-precedence bus route in dedicated.
//
// For gencat_bus it delegates to isGencatBusDuplicate (checking both
// displayCode and code when they differ, including multi-token/L-prefix
// variants and sub-agency stop-overlap deduplication).
//
// For dedicated bus operators it requires both exact normalized code equality
// (ambNormLine) and geographic proximity (hasCodeGeographicOverlap) against a
// higher-precedence operator (never the same agency), so cross-agency overlaps
// such as moventis_sarbus vs amb or sagales:808/849 vs moventis:808/849 are
// suppressed while non-overlapping same-code routes in other towns remain
// visible.
func isBusCatalogDuplicate(agencyID, code, displayCode, subAgency string, prof *rtLineProfile, dedicated *dedicatedBusIndex) bool {
	_, dup := busCatalogDuplicateSuperseder(agencyID, code, displayCode, subAgency, prof, dedicated)
	return dup
}

// gencatBusDuplicateSuperseder reports whether a gencat_bus route duplicates an
// already registered dedicated bus line and returns the superseding operator ID.
func gencatBusDuplicateSuperseder(displayCode, subAgency string, prof *rtLineProfile, dedicated *dedicatedBusIndex) (string, bool) {
	if dedicated == nil || prof == nil {
		return "", false
	}
	candSamples := profileSamplePoints(prof)
	candStops := profileStopPoints(prof)
	if len(candSamples) > 0 {
		for _, norm := range gencatNormCodeCandidates(displayCode) {
			if winner, ok := findDedicatedCodeOverlap(gencatBusAgencyID, norm, prof, candSamples, candStops, dedicated); ok {
				return winner, true
			}
			if alias, ok := gencatBusScheduleAliases[norm]; ok && alias != "" && alias != norm {
				if winner, ok := findDedicatedCodeOverlap(gencatBusAgencyID, alias, prof, candSamples, candStops, dedicated); ok {
					return winner, true
				}
			}
		}
	}

	targetAgencies := gencatSubAgencyToDedicatedOperator(subAgency)
	if len(targetAgencies) == 0 {
		return "", false
	}
	distinctStops := dedupGeoPoints(candStops, gencatStopDedupRadiusKm)
	if len(distinctStops) < gencatMinStopOverlapCount {
		return "", false
	}
	for _, targetAgency := range targetAgencies {
		agencyLines := dedicated.byAgency[targetAgency]
		if len(agencyLines) == 0 {
			continue
		}
		for _, dl := range agencyLines {
			matched := 0
			for _, cp := range distinctStops {
				if !dl.bounds.contains(cp[0], cp[1]) {
					continue
				}
				for _, dp := range dl.stops {
					if haversineKm(cp[0], cp[1], dp[0], dp[1]) <= gencatStopMatchRadiusKm {
						matched++
						break
					}
				}
			}
			if matched >= gencatMinStopOverlapCount && float64(matched)/float64(len(distinctStops)) >= gencatMinStopOverlapRatio {
				return targetAgency, true
			}
		}
	}
	return "", false
}

// isGencatBusDuplicate reports whether a gencat_bus route duplicates an already
// registered dedicated bus line.
//
// First, it checks normalized code candidates (including multi-token splits
// such as "424 425" / "591 BUC" and one-way numeric-to-L expansion such as
// "1361" -> "L1361") with geographic proximity guards so neighboring towns
// reusing generic codes (e.g. Vila-seca L11/L33 vs Reus, El Vendrell L1/L2 vs
// Calafell) are never shadowed.
//
// Second, when the route's GTFS sub-agency maps to loaded dedicated operators,
// it checks stop-level overlap against each single dedicated line of those
// operators, requiring both at least 2 distinct matched stops within 0.5 km and
// at least 50% coverage of the candidate's distinct stops.
func isGencatBusDuplicate(displayCode, subAgency string, prof *rtLineProfile, dedicated *dedicatedBusIndex) bool {
	_, dup := gencatBusDuplicateSuperseder(displayCode, subAgency, prof, dedicated)
	return dup
}

type busDedupRouteKey struct {
	agencyID  string
	routeCode string
}

type busDedupSnapshot struct {
	key        string
	suppressed map[busDedupRouteKey]string  // (agencyID, routeCode) -> superseding operator ID
	byAgency   map[string]map[string]string // agencyID -> routeCode -> superseding operator ID
}

func (s *busDedupSnapshot) superseder(agencyID, routeCode string) (string, bool) {
	if s == nil || len(s.suppressed) == 0 {
		return "", false
	}
	winner, ok := s.suppressed[busDedupRouteKey{agencyID: agencyID, routeCode: routeCode}]
	return winner, ok
}

func (s *busDedupSnapshot) isSuppressed(agencyID, routeCode string) bool {
	_, ok := s.superseder(agencyID, routeCode)
	return ok
}

var (
	busDedupMu    sync.RWMutex
	busDedupCache *busDedupSnapshot
)

func busDedupCatalogKey(ops []operatorInfo, loaded []*rtCatalogOp) string {
	var b strings.Builder
	for i, info := range ops {
		if i >= len(loaded) || loaded[i] == nil {
			continue
		}
		op := loaded[i]
		fmt.Fprintf(&b, "%s:%p:%d|", info.ID, op, len(op.Lines))
	}
	return b.String()
}

func buildBusDedupSnapshot(key string, ops []operatorInfo, loaded []*rtCatalogOp) *busDedupSnapshot {
	snap := &busDedupSnapshot{
		key:        key,
		suppressed: map[busDedupRouteKey]string{},
		byAgency:   map[string]map[string]string{},
	}
	dedicatedBus := newDedicatedBusIndex()
	for i, info := range ops {
		if i >= len(loaded) || loaded[i] == nil {
			continue
		}
		op := loaded[i]
		for _, r := range op.Lines {
			prof := op.Profiles[r.Code]
			if info.ID == movSarbusAgencyID && op.Profiles != nil && profileTotalStops(prof) == 0 {
				continue
			}
			disp := r.displayCode()
			mode := routeModeFor(info, disp)
			if mode != "bus" {
				continue
			}
			if winner, dup := busCatalogDuplicateSuperseder(info.ID, r.Code, disp, r.SubAgency, prof, dedicatedBus); dup {
				snap.suppressed[busDedupRouteKey{agencyID: info.ID, routeCode: r.Code}] = winner
				byRoute := snap.byAgency[info.ID]
				if byRoute == nil {
					byRoute = map[string]string{}
					snap.byAgency[info.ID] = byRoute
				}
				byRoute[r.Code] = winner
				continue
			}
			if info.ID != gencatBusAgencyID {
				recordDedicatedBus(dedicatedBus, info.ID, disp, prof)
			}
		}
	}
	return snap
}

func getBusDedupSnapshotWithKey(key string, ops []operatorInfo, loaded []*rtCatalogOp) *busDedupSnapshot {
	busDedupMu.RLock()
	if busDedupCache != nil && busDedupCache.key == key {
		snap := busDedupCache
		busDedupMu.RUnlock()
		return snap
	}
	busDedupMu.RUnlock()

	snap := buildBusDedupSnapshot(key, ops, loaded)
	busDedupMu.Lock()
	busDedupCache = snap
	busDedupMu.Unlock()
	return snap
}

func getBusDedupSnapshotFor(ops []operatorInfo, loaded []*rtCatalogOp) *busDedupSnapshot {
	return getBusDedupSnapshotWithKey(busDedupCatalogKey(ops, loaded), ops, loaded)
}

func getBusDedupSnapshot() *busDedupSnapshot {
	ops := lineOperators()
	key, loaded := railRoutesCatalogKey(ops)
	return getBusDedupSnapshotWithKey(key, ops, loaded)
}

type busRouteKey struct {
	agencyID string
	code     string
}

const maxBusCatalogOps = 32

type busCatalogPrecedence struct {
	ops        [maxBusCatalogOps]*rtCatalogOp
	lineLens   [maxBusCatalogOps]int
	opCount    int
	suppressed map[busRouteKey]bool
}

var (
	busCatalogOps       []operatorInfo
	busCatalogPrecCache atomic.Pointer[busCatalogPrecedence]
)

func init() {
	ops := make([]operatorInfo, 0, 10+len(cataloniaUrbanOperators)+len(moventisNapOperators))
	ops = append(ops,
		movOperator,
		ambOperator,
		tmbOperator,
		sagalesOperator,
		gironaOperator,
		emtTarragonaOperator,
		reusOperator,
	)
	ops = append(ops, cataloniaUrbanOperators...)
	ops = append(ops, moventisNapOperators...)
	ops = append(ops, movVallesOperator, gencatBusOperator)
	if len(ops) > maxBusCatalogOps {
		panic("busCatalogOps exceeds maxBusCatalogOps")
	}
	busCatalogOps = ops
}

// cachedBusCatalogPrecedence returns a cached, read-only bus route suppression
// index derived from lineOperators() precedence and isBusCatalogDuplicate.
// The hot read path is lock-free and performs zero heap allocations.
func cachedBusCatalogPrecedence() *busCatalogPrecedence {
	var curOps [maxBusCatalogOps]*rtCatalogOp
	var curLens [maxBusCatalogOps]int
	n := len(busCatalogOps)
	for i, info := range busCatalogOps {
		if v, ok := rtCatalog.Load(info.ID); ok {
			if op, _ := v.(*rtCatalogOp); op != nil {
				curOps[i] = op
				curLens[i] = len(op.Lines)
			}
		}
	}
	if cached := busCatalogPrecCache.Load(); cached != nil && cached.opCount == n && cached.ops == curOps && cached.lineLens == curLens {
		return cached
	}

	dedicatedBus := newDedicatedBusIndex()
	suppressed := map[busRouteKey]bool{}
	kept := map[busRouteKey]bool{}
	for i, info := range busCatalogOps {
		op := curOps[i]
		if op == nil {
			continue
		}
		var agSuppressed []string
		for _, r := range op.Lines {
			prof := op.Profiles[r.Code]
			if info.ID == movSarbusAgencyID && op.Profiles != nil && profileTotalStops(prof) == 0 {
				continue
			}
			disp := r.displayCode()
			mode := routeModeFor(info, disp)
			if mode == "bus" && isBusCatalogDuplicate(info.ID, r.Code, disp, r.SubAgency, prof, dedicatedBus) {
				suppressed[busRouteKey{agencyID: info.ID, code: r.Code}] = true
				agSuppressed = append(agSuppressed, r.Code)
				continue
			}
			if mode == "bus" {
				kept[busRouteKey{agencyID: info.ID, code: r.Code}] = true
				if info.ID != gencatBusAgencyID {
					recordDedicatedBus(dedicatedBus, info.ID, disp, prof)
				}
			}
		}
		for _, code := range agSuppressed {
			if up := strings.ToUpper(code); up != code && !kept[busRouteKey{agencyID: info.ID, code: up}] {
				suppressed[busRouteKey{agencyID: info.ID, code: up}] = true
			}
			if lo := strings.ToLower(code); lo != code && !kept[busRouteKey{agencyID: info.ID, code: lo}] {
				suppressed[busRouteKey{agencyID: info.ID, code: lo}] = true
			}
		}
	}

	prec := &busCatalogPrecedence{
		ops:        curOps,
		lineLens:   curLens,
		opCount:    n,
		suppressed: suppressed,
	}
	busCatalogPrecCache.Store(prec)
	return prec
}

// isSuppressed reports whether (agencyID, code) is shadowed by a higher-precedence
// bus operator in the current route catalog.
func (p *busCatalogPrecedence) isSuppressed(agencyID, code string) bool {
	if p == nil || len(p.suppressed) == 0 || agencyID == "" || code == "" {
		return false
	}
	return p.suppressed[busRouteKey{agencyID: agencyID, code: code}]
}

func railCatalog() (lines []any, ops []any) {
	allOps := lineOperators()
	key, loaded := railRoutesCatalogKey(allOps)
	dedup := getBusDedupSnapshotWithKey(key, allOps, loaded)
	for i, info := range allOps {
		op := loaded[i]
		if op == nil {
			continue
		}
		emitted := 0
		for _, r := range op.Lines {
			prof, hasProfile := op.Profiles[r.Code]
			if info.ID == movSarbusAgencyID && op.Profiles != nil && profileTotalStops(prof) == 0 {
				continue
			}
			disp := r.displayCode()
			mode := routeModeFor(info, disp)
			if mode == "bus" && dedup.isSuppressed(info.ID, r.Code) {
				continue
			}
			var color, ink any = nil, nil
			if r.Color != "" {
				color = r.Color
			}
			if r.TextColor != "" {
				ink = r.TextColor
			}
			// lineRef opens the line view (/api/line/<agency>:<key>);
			// openable says a line profile exists to draw it.
			lines = append(lines, O(
				"id", r.Code, "code", disp, "name", r.Name, "color", color, "textColor", ink,
				"agency", info.Name, "agencyId", info.ID, "group", info.ID, "mode", catalogLineModeLabel(info, disp),
				"directions", []any{}, "trackable", false,
				"lineRef", info.ID+":"+r.Code, "openable", hasProfile,
			))
			emitted++
		}
		if emitted == 0 {
			continue
		}
		b := cataloniaBounds
		o := O(
			"id", info.ID, "name", info.Name, "shortName", info.ShortName, "mode", op.Mode, "lineCount", float64(emitted),
			"bounds", O("minLat", b.MinLat, "maxLat", b.MaxLat, "minLon", b.MinLon, "maxLon", b.MaxLon),
			"center", nil, "zoom", nil, "trackable", false,
		)
		prov := operatorProvenanceFor(info)
		// Additive: canonical position provenance, realtime tier token, and credit.
		o.Set("positions", prov.Positions)
		o.Set("realtime", prov.Realtime)
		o.Set("attribution", railAttribution(info.ID))
		ops = append(ops, o)
	}
	return lines, ops
}

// mataroAttribution is the credit for Mataró Bus data.
const mataroAttribution = "Mataró Bus Urbà (Avanza / Ajuntament de Mataró)"

// Canonical operator provenance tokens shared across /api/lines, /api/line/:id,
// /api/trains, and MCP get_catalonia_feeds_status.
const (
	catalogRealtimeGPS       = "gps"
	catalogRealtimePositions = "positions"
	catalogRealtimeEstimated = "estimated"
	catalogRealtimePredicted = "predicted"
	catalogRealtimeTimetable = "timetable"

	catalogPositionsGPS       = "gps"
	catalogPositionsPositions = "positions"
	catalogPositionsEstimated = "estimated"
	catalogPositionsNone      = "none"
)

// operatorProvenance is the single source of truth for an operator's telemetry
// classification across catalog, line, train, and MCP endpoints.
type operatorProvenance struct {
	Realtime               string // "gps" | "positions" | "estimated" | "predicted" | "timetable"
	Positions              string // "gps" | "positions" | "estimated" | "none"
	RailPositionsEstimated bool   // true for projected rail/train feeds (TMB Metro, TRAM)
	RailPositionSource     string // "gtfsrt" | "metro_predictions" | "tram_predictions" | "gtfs_schedule"
}

func operatorProvenanceFor(info operatorInfo) operatorProvenance {
	prov := operatorProvenance{
		Realtime:           catalogRealtimePredicted,
		Positions:          catalogPositionsNone,
		RailPositionSource: "gtfsrt",
	}

	switch {
	case info.Tier == "timetable":
		prov.Realtime = catalogRealtimeTimetable
	case info.ID == "mataro" || info.Method == "gps" || info.Method == "operator_gps":
		prov.Realtime = catalogRealtimeGPS
	case info.ID == movAgencyID:
		prov.Realtime = catalogRealtimeEstimated
	case info.Mode == "rail" || info.ID == "renfe_rodalies" || info.ID == "fgc":
		prov.Realtime = catalogRealtimePositions
	default:
		prov.Realtime = catalogRealtimePredicted
	}

	switch {
	case info.ID == "mataro" || info.Method == "gps" || info.Method == "operator_gps" || info.ID == ambAgencyID:
		prov.Positions = catalogPositionsGPS
	case (info.Mode == "rail" || info.ID == "renfe_rodalies" || info.ID == "fgc") && info.Tier != "timetable":
		prov.Positions = catalogPositionsPositions
	case info.ID == movAgencyID,
		info.ID == gironaAgencyID,
		info.ID == movLleidaAgencyID,
		info.ID == movSarfaAgencyID,
		info.ID == movCostaAgencyID,
		info.ID == movTccAgencyID,
		info.ID == movSarbusAgencyID,
		info.ID == movVallesAgencyID,
		info.ID == reusAgencyID,
		info.ID == tramTbxAgencyID,
		info.ID == tramTbsAgencyID,
		info.ID == tmbAgencyID:
		prov.Positions = catalogPositionsEstimated
	default:
		prov.Positions = catalogPositionsNone
	}

	switch {
	case info.ID == tmbAgencyID:
		prov.RailPositionsEstimated = true
		prov.RailPositionSource = "metro_predictions"
	case isTramAgency(info.ID):
		prov.RailPositionsEstimated = true
		prov.RailPositionSource = "tram_predictions"
	case info.Tier == "timetable":
		prov.RailPositionSource = "gtfs_schedule"
	default:
		prov.RailPositionSource = "gtfsrt"
	}

	return prov
}

// catalogRealtime says what an operator's live data is, from its canonical
// provenance: "gps" (its buses' own GPS), "positions" (vehicle positions the
// operator reports: Rodalies, FGC), "estimated" (positions estimated from stop
// predictions: Moventis), "predicted" (predicted times at stops) or
// "timetable" (no live data).
func catalogRealtime(info operatorInfo) string {
	return operatorProvenanceFor(info).Realtime
}

// catalogModeLabel is the catalog's mode word for an operator's lines.
func catalogModeLabel(info operatorInfo) string {
	return modeWord(info.Mode)
}

func catalogLineModeLabel(info operatorInfo, code string) string {
	return modeWord(routeModeFor(info, code))
}

func modeWord(mode string) string {
	switch mode {
	case "bus":
		return "Bus"
	case "tram":
		return "Tramvia"
	case "metro":
		return "Metro"
	default:
		return "Tren"
	}
}
