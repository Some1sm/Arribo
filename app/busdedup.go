package main

// One line, two sources: which copy of a bus line is listed. The Generalitat's
// and the ATM's files repeat many lines of the operators that have their own.

import (
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

const (
	gencatStopMatchRadiusKm   = 0.5
	gencatStopDedupRadiusKm   = 0.05
	gencatMinStopOverlapCount = 2
	gencatMinStopOverlapRatio = 0.5
	gencatStopBoundsPadDeg    = 0.006

	twinMinStops = 5
	twinStopKm   = 0.15
	twinRatio    = 0.9 // of the Generalitat's stops
	twinBack     = 0.6 // of the town's: its longest trip can have more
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
// "591 BUC", "L5-L6") and L-prefix variants (e.g. "1361" <-> "L1361").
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
		if len(norm) >= 2 && norm[0] == 'l' && norm[1] >= '0' && norm[1] <= '9' {
			add(norm[1:])
		} else if norm[0] >= '0' && norm[0] <= '9' {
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
	if idx == nil || (agencyID == atmUrbanAgencyID && isAtmUrbanCrossBorderCode(code)) {
		return
	}
	pts := profileStopPoints(prof)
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
		deduped := dedupGeoPoints(pts, gencatStopDedupRadiusKm)
		if len(deduped) > 0 {
			idx.byAgency[agencyID] = append(idx.byAgency[agencyID], dedicatedBusLine{
				code:   code,
				stops:  deduped,
				bounds: geoBoundsForPoints(deduped, gencatStopBoundsPadDeg),
			})
		}
	}
}

func hasCodeGeographicOverlap(prof *rtLineProfile, candSamples, candStops, dedPts [][2]float64) bool {
	if len(dedPts) == 0 || len(candSamples) == 0 {
		return false
	}
	matchedSamples := 0
	for _, cp := range candSamples {
		for _, dp := range dedPts {
			if haversineKm(cp[0], cp[1], dp[0], dp[1]) <= 2.0 {
				matchedSamples++
				break
			}
		}
	}
	if matchedSamples >= 2 {
		return true
	}
	for _, cp := range candStops {
		for _, dp := range dedPts {
			if haversineKm(cp[0], cp[1], dp[0], dp[1]) <= gencatStopMatchRadiusKm {
				return true
			}
		}
	}
	return false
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

// sharesStops reports whether at least two of the stops, and half of them, are
// also stops of the other line.
func sharesStops(stops, other [][2]float64, bounds GeoBounds) bool {
	matched := 0
	for _, cp := range stops {
		if !bounds.contains(cp[0], cp[1]) {
			continue
		}
		for _, dp := range other {
			if haversineKm(cp[0], cp[1], dp[0], dp[1]) <= gencatStopMatchRadiusKm {
				matched++
				break
			}
		}
	}
	return matched >= gencatMinStopOverlapCount && float64(matched)/float64(len(stops)) >= gencatMinStopOverlapRatio
}

// findSameStopsLine finds a dedicated line with this code that shares the
// candidate's stops (sharesStops).
func findSameStopsLine(norm string, candStops [][2]float64, dedicated *dedicatedBusIndex) (string, bool) {
	entries := dedicated.byCode[norm]
	if len(entries) == 0 || len(candStops) == 0 {
		return "", false
	}
	stops := dedupGeoPoints(candStops, gencatStopDedupRadiusKm)
	for _, e := range entries {
		if e.agencyID != gencatBusAgencyID && sharesStops(stops, e.pts, geoBoundsForPoints(e.pts, gencatStopBoundsPadDeg)) {
			return e.agencyID, true
		}
	}
	return "", false
}

// twinOfTownLine finds the town lines that are in both files under other codes
// and companies, such as Banyoles' L053, the Generalitat's L1423: nearly all
// its stops are the town line's, and most of the town line's are its own. A line
// of the ATM's file that is no town's (L57A) shares its road with others (e17,
// 567), so there nearly all must match both ways.
func twinOfTownLine(candStops [][2]float64, dedicated *dedicatedBusIndex) bool {
	stops := dedupGeoPoints(candStops, gencatStopDedupRadiusKm)
	if len(stops) < twinMinStops {
		return false
	}
	on := func(a, b [][2]float64, ratio float64) bool {
		n := 0
		for _, p := range a {
			for _, q := range b {
				if haversineKm(p[0], p[1], q[0], q[1]) <= twinStopKm {
					n++
					break
				}
			}
		}
		return float64(n) >= ratio*float64(len(a))
	}
	mid := stops[len(stops)/2]
	for _, dl := range dedicated.byAgency[atmUrbanAgencyID] {
		back := twinBack
		if atmUrbanUnprefixedCode(dl.code) == "" {
			back = twinRatio
		}
		if len(dl.stops) >= twinMinStops && dl.bounds.contains(mid[0], mid[1]) && !isAtmUrbanCrossBorderCode(dl.code) && on(stops, dl.stops, twinRatio) && on(dl.stops, stops, back) {
			return true
		}
	}
	return false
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
		prev := ""
		for _, norm := range gencatNormCodeCandidates(displayCode) {
			// "L63" and "63" are the same line only if they share their stops:
			// the Generalitat's L63 to el Palau is not TMB's 63.
			lVariant := prev != "" && (norm == "l"+prev || prev == "l"+norm)
			prev = norm
			if lVariant {
				if winner, ok := findSameStopsLine(norm, candStops, dedicated); ok {
					return winner, true
				}
				continue
			}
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

	if twinOfTownLine(candStops, dedicated) {
		return atmUrbanAgencyID, true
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
		for _, dl := range dedicated.byAgency[targetAgency] {
			if targetAgency == atmUrbanAgencyID && isAtmUrbanCrossBorderCode(dl.code) {
				continue
			}
			if sharesStops(distinctStops, dl.stops, dl.bounds) {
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
// such as "424 425" / "591 BUC") with geographic proximity guards so
// neighboring towns reusing generic codes (e.g. Vila-seca L11/L33 vs Reus, El
// Vendrell L1/L2 vs Calafell) are never shadowed. A code that only matches with
// an "L" added or taken away ("1361" vs "L1361", but also L63 vs TMB's 63) must
// share its stops too.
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
	return getBusDedupSnapshotWithKey(catalogKey(ops, loaded), ops, loaded)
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
