package main

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// --- Stop-name normalization, stop-code fallback & dynamic direction mapping ---

const (
	gironaSpatialMatchMaxKm    = 0.150 // 150 m strict NAP 1570 spatial proximity radius
	gironaGapExtendedSpatialKm = 0.250 // 250 m extended radius inside bounded monotonic gaps
	gironaGapSpatialSanityKm   = 0.350 // 350 m sanity cap for equal-size monotonic gaps
	gironaNeighborMinStepKm    = 0.080 // 80 m minimum spacing to distinguish a separate stop from a co-located one
	gironaMaxEqualGapSize      = 4     // maximum equal-size monotonic gap filled by sequence alignment
)

var (
	reGironaParen            = regexp.MustCompile(`\(([^)]*)\)`)
	reGironaBoilerplateParen = regexp.MustCompile(`^(?:direccio\b.*|sentit\b.*|dir\.?\b.*|per\b.*|tornada|anada|parada(?:\s+bus)?|nomes\s+.*|cap\s+de\s+setmana.*|caps\s+de\s+setmana.*|dissabtes\s+i\s+.*|diumenges\s+i\s+.*|weekend|girona|salt|sarria(?:\s+de\s+ter)?|sant\s+julia(?:\s+de\s+ramis)?|vilablareix|aiguaviva|fornells(?:\s+de\s+la\s+selva)?)$`)
	reGironaNonAlnum         = regexp.MustCompile(`[^a-z0-9]+`)
	reGironaMuniPref         = regexp.MustCompile(`^(?:girona|giro|salt|sarria de ter|sant julia de ramis|vilablareix|aiguaviva|fornells de la selva)\s*[-,:]\s*`)
	reGironaMuniPrefParen    = regexp.MustCompile(`^(?:girona|giro|salt|sarria de ter|sant julia de ramis|vilablareix|aiguaviva|fornells de la selva)\s+\(`)
	reGironaMuniSuff         = regexp.MustCompile(`,\s*(?:girona|salt|sarria de ter|sant julia de ramis|vilablareix|aiguaviva|fornells de la selva)$`)
	reGironaDirClause        = regexp.MustCompile(`,\s*(?:direccio|dir\.?|sentit)\b.*$`)
	reGironaDestPref         = regexp.MustCompile(`^destinacio\s+`)
	reGironaNII              = regexp.MustCompile(`\bn[\s-]+ii[a]?\b`)
	reGironaWeekendRe        = regexp.MustCompile(`\b(?:nomes\s+(?:dissabte|dissabtes|diumenge|diumenges|festiu|festius|cap\s+de\s+setmana|caps\s+de\s+setmana)|cap\s+de\s+setmana|caps\s+de\s+setmana|dissabtes\s+i\s+festius|diumenges\s+i\s+festius|dissabtes\s+i\s+diumenges|weekend)\b`)
)

var gironaStopWords = map[string]bool{
	"c": true, "carrer": true, "av": true, "avgda": true, "avinguda": true,
	"pl": true, "placa": true, "pg": true, "passeig": true, "rbla": true, "rambla": true,
	"ctra": true, "crtra": true, "carretera": true, "de": true, "del": true, "dels": true, "d": true,
	"la": true, "les": true, "el": true, "els": true, "l": true, "i": true, "a": true, "al": true,
	"per": true, "num": true, "n": true, "s": true, "davant": true, "rot": true, "rotonda": true,
	"girona": true, "salt": true, "sarria": true, "ter": true, "julia": true, "ramis": true,
}

var gironaAbbrevMap = map[string]string{
	"sta":       "santa",
	"st":        "sant",
	"term":      "terminal",
	"dr":        "doctor",
	"fr":        "f",
	"crtra":     "ctra",
	"aj":        "ajuntament",
	"montivili": "montilivi",
	"niia":      "nii",
}

var gironaCompoundSplits = map[string][]string{
	"estaciojove": {"estacio", "jove"},
}

// gironaCleanAndSplitStopName folds accents, strips directional/service-day/
// municipality boilerplate (while keeping landmark parentheticals), and splits
// the result into a base-street part and a landmark/cross-street part.
func gironaCleanAndSplitStopName(raw string) (baseRaw, landmarkRaw string) {
	s := strings.TrimSpace(foldAccents(raw))
	if s == "" {
		return "", ""
	}
	s = reGironaDestPref.ReplaceAllString(s, "")
	s = reGironaDirClause.ReplaceAllString(s, "")
	s = reGironaMuniSuff.ReplaceAllString(s, "")
	s = reGironaMuniPref.ReplaceAllString(s, "")
	if loc := reGironaMuniPrefParen.FindStringIndex(s); loc != nil {
		// Strip leading municipality before a parenthetical such as "Salt (Major) - DR.FERRAN"
		// while leaving the opening "(" intact for selective parenthetical extraction.
		s = s[loc[1]-1:]
	}

	var keptParens []string
	outside := reGironaParen.ReplaceAllStringFunc(s, func(match string) string {
		inner := match[1 : len(match)-1]
		normInner := strings.Join(strings.Fields(reGironaNonAlnum.ReplaceAllString(inner, " ")), " ")
		if normInner == "" || reGironaBoilerplateParen.MatchString(normInner) {
			return " "
		}
		keptParens = append(keptParens, inner)
		return " "
	})
	outside = reGironaMuniPref.ReplaceAllString(strings.TrimSpace(outside), "")
	outside = strings.Join(strings.Fields(outside), " ")

	if strings.HasPrefix(outside, "-") || strings.HasPrefix(outside, "/") {
		trimmed := strings.TrimLeft(outside, "-/ ")
		if len(keptParens) > 0 {
			baseRaw = keptParens[0]
			if len(keptParens) > 1 {
				landmarkRaw = trimmed + " " + strings.Join(keptParens[1:], " ")
			} else {
				landmarkRaw = trimmed
			}
		} else {
			baseRaw = trimmed
		}
		return strings.TrimSpace(baseRaw), strings.TrimSpace(landmarkRaw)
	}
	if outside == "" && len(keptParens) > 0 {
		baseRaw = keptParens[0]
		if len(keptParens) > 1 {
			landmarkRaw = strings.Join(keptParens[1:], " ")
		}
		return strings.TrimSpace(baseRaw), strings.TrimSpace(landmarkRaw)
	}

	// Normalize N-II before splitting on "-" so "N-II" stays together.
	outsideNII := reGironaNII.ReplaceAllString(outside, "nii")
	if idx := gironaFindSeparatorIndex(outsideNII); idx > 0 {
		left := strings.TrimSpace(outsideNII[:idx])
		right := strings.TrimSpace(outsideNII[idx+1:])
		if left != "" && right != "" {
			baseRaw = left
			landmarkRaw = right
			if len(keptParens) > 0 {
				landmarkRaw += " " + strings.Join(keptParens, " ")
			}
			return strings.TrimSpace(baseRaw), strings.TrimSpace(landmarkRaw)
		}
	}

	baseRaw = outsideNII
	if len(keptParens) > 0 {
		landmarkRaw = strings.Join(keptParens, " ")
	}
	return strings.TrimSpace(baseRaw), strings.TrimSpace(landmarkRaw)
}

// gironaFindSeparatorIndex locates the first "-" or "/" separating a base street
// from a cross-street/landmark, ignoring numeric ranges like "45-47" and short
// hyphenated place names like "vila-roja".
func gironaFindSeparatorIndex(s string) int {
	// Prefer spaced separators " - " or " / " first.
	for i := 1; i+1 < len(s); i++ {
		if (s[i] == '-' || s[i] == '/') && s[i-1] == ' ' && s[i+1] == ' ' {
			return i
		}
	}
	// Otherwise accept unspaced "/" or "-" between alphabetic words (except "vila-roja").
	if strings.Contains(s, "vila-roja") {
		for i := 1; i+1 < len(s); i++ {
			if s[i] == '/' && ((s[i-1] >= 'a' && s[i-1] <= 'z') || s[i-1] == ' ') && ((s[i+1] >= 'a' && s[i+1] <= 'z') || s[i+1] == ' ') {
				return i
			}
		}
		return -1
	}
	for i := 1; i+1 < len(s); i++ {
		if s[i] == '/' || s[i] == '-' {
			prevOK := (s[i-1] >= 'a' && s[i-1] <= 'z') || s[i-1] == ' '
			nextOK := (s[i+1] >= 'a' && s[i+1] <= 'z') || s[i+1] == ' '
			if prevOK && nextOK {
				return i
			}
		}
	}
	return -1
}

func gironaNormPartTokens(part string, allowFallback bool) []string {
	if part == "" {
		return nil
	}
	p := reGironaNII.ReplaceAllString(part, "nii")
	n := strings.TrimSpace(reGironaNonAlnum.ReplaceAllString(p, " "))
	if n == "" {
		return nil
	}
	rawFields := strings.Fields(n)
	expanded := make([]string, 0, len(rawFields))
	for i, f := range rawFields {
		if split, ok := gironaCompoundSplits[f]; ok {
			expanded = append(expanded, split...)
			continue
		}
		if f == "p" {
			if i+1 < len(rawFields) && rawFields[i+1] == "catalans" {
				expanded = append(expanded, "paisos")
			}
			// Standalone "p" before street/square names (e.g. P.CATALUNYA, P.ST.CUGAT)
			// acts as a Pl./Pg. prefix and is dropped.
			continue
		}
		if canon, ok := gironaAbbrevMap[f]; ok {
			expanded = append(expanded, canon)
			continue
		}
		expanded = append(expanded, f)
	}
	out := make([]string, 0, len(expanded))
	for _, f := range expanded {
		if gironaStopWords[f] || isNumericStopCode(f) {
			continue
		}
		out = append(out, f)
	}
	if len(out) == 0 && allowFallback {
		return expanded
	}
	return out
}

func gironaParseStopName(s string) (baseTokens, landmarkTokens []string) {
	baseRaw, landRaw := gironaCleanAndSplitStopName(s)
	baseTokens = gironaNormPartTokens(baseRaw, false)
	landmarkTokens = gironaNormPartTokens(landRaw, false)
	if len(baseTokens) == 0 && len(landmarkTokens) > 0 {
		baseTokens, landmarkTokens = landmarkTokens, nil
	}
	if len(baseTokens) == 0 {
		baseTokens = gironaNormPartTokens(baseRaw, true)
	}
	return baseTokens, landmarkTokens
}

func gironaNormStopName(s string) string {
	base, land := gironaParseStopName(s)
	if len(base) == 0 && len(land) == 0 {
		return ""
	}
	all := make([]string, 0, len(base)+len(land))
	all = append(all, base...)
	all = append(all, land...)
	return strings.Join(all, " ")
}

func gironaNormTokens(s string) []string {
	base, land := gironaParseStopName(s)
	if len(base) == 0 && len(land) == 0 {
		return nil
	}
	out := make([]string, 0, len(base)+len(land))
	out = append(out, base...)
	out = append(out, land...)
	return out
}

// gironaTokenSetOverlap computes the weighted intersection of two token slices,
// matching exact tokens (weight 1.0) and single-letter initials against full
// words of length >= 3 (weight 0.85, e.g. "v" <-> "virgili", "j" <-> "joan").
func gironaTokenSetOverlap(ta, tb []string) (inter float64, lenA, lenB int) {
	setA := make(map[string]bool, len(ta))
	for _, t := range ta {
		setA[t] = true
	}
	setB := make(map[string]bool, len(tb))
	for _, t := range tb {
		setB[t] = true
	}
	lenA, lenB = len(setA), len(setB)
	if lenA == 0 || lenB == 0 {
		return 0, lenA, lenB
	}
	remA := make([]string, 0, lenA)
	matchedB := make(map[string]bool, lenB)
	for t := range setA {
		if setB[t] {
			inter += 1.0
			matchedB[t] = true
		} else {
			remA = append(remA, t)
		}
	}
	if inter == 0 {
		return 0, lenA, lenB
	}
	remB := make([]string, 0, lenB)
	for t := range setB {
		if !matchedB[t] {
			remB = append(remB, t)
		}
	}
	// Deterministic order for single-letter initial matching.
	sort.Strings(remA)
	sort.Strings(remB)
	usedA := make(map[string]bool)
	usedB := make(map[string]bool)
	for _, a := range remA {
		if len(a) == 1 && a[0] >= 'a' && a[0] <= 'z' {
			for _, b := range remB {
				if !usedB[b] && len(b) >= 3 && b[0] == a[0] {
					inter += 0.85
					usedA[a] = true
					usedB[b] = true
					break
				}
			}
		}
	}
	for _, b := range remB {
		if !usedB[b] && len(b) == 1 && b[0] >= 'a' && b[0] <= 'z' {
			for _, a := range remA {
				if !usedA[a] && len(a) >= 3 && a[0] == b[0] {
					inter += 0.85
					usedA[a] = true
					usedB[b] = true
					break
				}
			}
		}
	}
	return inter, lenA, lenB
}

// gironaHasLandmarkConflict reports whether two stops share a base street
// (e.g. "Passeig dels Països Catalans" or "Passeig d'Olot") while specifying
// disjoint landmark/cross-street qualifiers (e.g. "Mercadona" vs "Estació Jove").
func gironaHasLandmarkConflict(baseA, landA, baseB, landB []string) bool {
	if len(baseA) == 0 || len(landA) == 0 || len(baseB) == 0 || len(landB) == 0 {
		return false
	}
	baseInter, _, _ := gironaTokenSetOverlap(baseA, baseB)
	if baseInter == 0 {
		return false
	}
	landInter, _, _ := gironaTokenSetOverlap(landA, landB)
	return landInter == 0
}

func gironaNameSimilarity(a, b string) float64 {
	baseA, landA := gironaParseStopName(a)
	baseB, landB := gironaParseStopName(b)
	if len(baseA) == 0 || len(baseB) == 0 {
		return 0
	}
	if gironaHasLandmarkConflict(baseA, landA, baseB, landB) {
		return 0.15
	}
	allA := make([]string, 0, len(baseA)+len(landA))
	allA = append(allA, baseA...)
	allA = append(allA, landA...)
	allB := make([]string, 0, len(baseB)+len(landB))
	allB = append(allB, baseB...)
	allB = append(allB, landB...)

	inter, lenA, lenB := gironaTokenSetOverlap(allA, allB)
	if inter == 0 {
		return 0
	}
	union := float64(lenA+lenB) - inter
	jaccard := 0.0
	if union > 0 {
		jaccard = inter / union
	}
	minLen := lenA
	if lenB < minLen {
		minLen = lenB
	}
	containment := inter / float64(minLen)
	score := 0.6*jaccard + 0.4*containment
	if containment >= 0.99 && minLen >= 2 {
		score = math.Max(score, 0.85)
	}
	// If only one stop specifies a landmark and none of its landmark tokens
	// appear in the other stop, cap below the 0.60 text threshold so a bare
	// avenue name does not blindly match every stop on the same avenue.
	if (len(landA) > 0 && len(landB) == 0) || (len(landB) > 0 && len(landA) == 0) {
		landToks := landA
		otherAll := allB
		if len(landB) > 0 {
			landToks = landB
			otherAll = allA
		}
		if landInter, _, _ := gironaTokenSetOverlap(landToks, otherAll); landInter == 0 {
			if score > 0.48 {
				score = 0.48
			}
		}
	}
	return score
}

// gironaIsWeekendOnlyStop reports whether a stop's GTFS or appbus name marks
// it as weekend/holiday-only service when queried on a Monday–Friday weekday.
func gironaIsWeekendOnlyStop(stopName, catName string, now time.Time) bool {
	wd := now.In(madrid).Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return false
	}
	if stopName != "" && reGironaWeekendRe.MatchString(foldAccents(stopName)) {
		return true
	}
	if catName != "" && reGironaWeekendRe.MatchString(foldAccents(catName)) {
		return true
	}
	return false
}

// --- NAP 1570 coordinate index & cached per-direction monotonic resolver ---

type gironaResolvedDirTable struct {
	cat        *gironaAppBusLineCatalog
	catVersion uint64
	prof       *rtLineProfile
	gironaOp   *rtCatalogOp
	byIndex    []string
	byStopID   map[string]string
}

var gironaResolverCache = struct {
	mu       sync.RWMutex
	coordOp  *rtCatalogOp
	coords   map[string][2]float64
	dirCache map[string]*gironaResolvedDirTable
}{
	dirCache: map[string]*gironaResolvedDirTable{},
}

func gironaResetResolvedStopCache() {
	gironaResolverCache.mu.Lock()
	gironaResolverCache.coordOp = nil
	gironaResolverCache.coords = nil
	gironaResolverCache.dirCache = map[string]*gironaResolvedDirTable{}
	gironaResolverCache.mu.Unlock()
}

// gironaNAPCoordIndex returns an in-memory map of numeric stop codes to
// (Lat, Lon) built from the already-loaded TMG Girona NAP 1570 rtCatalog.
func gironaNAPCoordIndex() (map[string][2]float64, *rtCatalogOp) {
	v, ok := rtCatalog.Load(gironaAgencyID)
	if !ok {
		return nil, nil
	}
	op, _ := v.(*rtCatalogOp)
	if op == nil || len(op.Profiles) == 0 {
		return nil, nil
	}
	gironaResolverCache.mu.RLock()
	if gironaResolverCache.coordOp == op && gironaResolverCache.coords != nil {
		coords := gironaResolverCache.coords
		gironaResolverCache.mu.RUnlock()
		return coords, op
	}
	gironaResolverCache.mu.RUnlock()

	coords := make(map[string][2]float64, 256)
	for _, prof := range op.Profiles {
		if prof == nil {
			continue
		}
		for i := range prof.Directions {
			for _, st := range prof.Directions[i].Stops {
				if st.Lat == 0 && st.Lon == 0 {
					continue
				}
				if sc := strings.TrimSpace(st.StopCode); isNumericStopCode(sc) {
					coords[sc] = [2]float64{st.Lat, st.Lon}
				}
				if id := strings.TrimSpace(st.ID); isNumericStopCode(id) {
					coords[id] = [2]float64{st.Lat, st.Lon}
				}
			}
		}
	}
	gironaResolverCache.mu.Lock()
	gironaResolverCache.coordOp = op
	gironaResolverCache.coords = coords
	gironaResolverCache.mu.Unlock()
	return coords, op
}

func gironaHasValidCoords(lat, lon float64) bool {
	return lat != 0 || lon != 0
}

// gironaAlignDirectionStops aligns ordered GTFS stops against ordered appbus
// dirStops using a two-stage monotonic one-to-one dynamic program:
//   - Stage 1 anchors exact valid codes, strong text similarity (>= 0.60), and
//     NAP 1570 spatial proximity (<= 150 m).
//   - Stage 2 resolves remaining divergent-name stops within bounded monotonic
//     gaps when relative order, neighbor spacing, and optional coordinates agree.
func gironaAlignDirectionStops(agencyID string, gtfsStops []rtLineStop, dirStops []gironaAppBusStop, coords map[string][2]float64) []string {
	m, n := len(gtfsStops), len(dirStops)
	out := make([]string, m)
	if m == 0 || n == 0 {
		return out
	}

	// Pre-parse stop names once.
	gBase := make([][]string, m)
	gLand := make([][]string, m)
	for i, st := range gtfsStops {
		gBase[i], gLand[i] = gironaParseStopName(st.Name)
	}
	aBase := make([][]string, n)
	aLand := make([][]string, n)
	for j, cs := range dirStops {
		aBase[j], aLand[j] = gironaParseStopName(cs.Name)
	}

	// Stage 1: build anchor weight matrix.
	weights := make([][]float64, m)
	for i, st := range gtfsStops {
		row := make([]float64, n)
		sc := strings.TrimSpace(st.StopCode)
		scNum := isNumericStopCode(sc)
		id := strings.TrimSpace(st.ID)
		idNum := agencyID != gencatBusAgencyID && isNumericStopCode(id)
		hasGCoords := gironaHasValidCoords(st.Lat, st.Lon)

		for j, cs := range dirStops {
			sim := gironaNameSimilarity(st.Name, cs.Name)
			conflict := gironaHasLandmarkConflict(gBase[i], gLand[i], aBase[j], aLand[j])

			relBonus := 0.0
			if m > 1 && n > 1 {
				relG := float64(i) / float64(m-1)
				relA := float64(j) / float64(n-1)
				relBonus = 0.05 * (1.0 - math.Abs(relG-relA))
			}

			exactCode := (scNum && sc == cs.Codi) || (idNum && id == cs.Codi)
			if exactCode {
				if agencyID != gencatBusAgencyID {
					row[j] = 5.0 + relBonus
				} else if sim > 0 {
					row[j] = 3.5 + sim + relBonus
				} else {
					// For gencat_bus, an exact code with zero name overlap gets
					// moderate weight so an adjacent stop's exact name/spatial
					// match wins if Generalitat's stop_code is shifted.
					row[j] = 1.5 + relBonus
				}
				continue
			}

			if conflict {
				continue
			}

			var w float64
			if sim >= 0.60 {
				w += 1.0 + sim + relBonus
			}
			if hasGCoords && coords != nil {
				if c, ok := coords[cs.Codi]; ok {
					distKm := haversineKm(st.Lat, st.Lon, c[0], c[1])
					if distKm <= gironaSpatialMatchMaxKm {
						w += 1.0 + 0.5*(1.0-distKm/gironaSpatialMatchMaxKm) + relBonus
					}
				}
			}
			row[j] = w
		}
		weights[i] = row
	}

	// Monotonic one-to-one DP over Stage 1 anchors.
	dp := make([][]float64, m+1)
	choice := make([][]uint8, m+1) // 1=skipG, 2=skipA, 3=match
	for i := 0; i <= m; i++ {
		dp[i] = make([]float64, n+1)
		choice[i] = make([]uint8, n+1)
	}
	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			best := dp[i-1][j]
			ch := uint8(1)
			if dp[i][j-1] > best {
				best = dp[i][j-1]
				ch = 2
			}
			if w := weights[i-1][j-1]; w > 0 && dp[i-1][j-1]+w > best {
				best = dp[i-1][j-1] + w
				ch = 3
			}
			dp[i][j] = best
			choice[i][j] = ch
		}
	}

	type anchorPair struct{ gi, aj int }
	var anchors []anchorPair
	for i, j := m, n; i > 0 && j > 0; {
		switch choice[i][j] {
		case 3:
			anchors = append(anchors, anchorPair{gi: i - 1, aj: j - 1})
			out[i-1] = dirStops[j-1].Codi
			i--
			j--
		case 1:
			i--
		default:
			j--
		}
	}
	for l, r := 0, len(anchors)-1; l < r; l, r = l+1, r-1 {
		anchors[l], anchors[r] = anchors[r], anchors[l]
	}

	// Stage 2: bounded monotonic gap resolution between consecutive anchors.
	neighborSpacingOK := func(gi int) bool {
		st := gtfsStops[gi]
		if !gironaHasValidCoords(st.Lat, st.Lon) {
			return true
		}
		if gi > 0 && gironaHasValidCoords(gtfsStops[gi-1].Lat, gtfsStops[gi-1].Lon) {
			if haversineKm(gtfsStops[gi-1].Lat, gtfsStops[gi-1].Lon, st.Lat, st.Lon) < gironaNeighborMinStepKm {
				return false
			}
		}
		if gi+1 < m && gironaHasValidCoords(gtfsStops[gi+1].Lat, gtfsStops[gi+1].Lon) {
			if haversineKm(st.Lat, st.Lon, gtfsStops[gi+1].Lat, gtfsStops[gi+1].Lon) < gironaNeighborMinStepKm {
				return false
			}
		}
		return true
	}

	bounds := make([]anchorPair, 0, len(anchors)+2)
	bounds = append(bounds, anchorPair{gi: -1, aj: -1})
	bounds = append(bounds, anchors...)
	bounds = append(bounds, anchorPair{gi: m, aj: n})

	for b := 0; b+1 < len(bounds); b++ {
		i1, j1 := bounds[b].gi, bounds[b].aj
		i2, j2 := bounds[b+1].gi, bounds[b+1].aj
		gapG := i2 - i1 - 1
		gapA := j2 - j1 - 1
		if gapG <= 0 || gapA <= 0 {
			continue
		}

		// Equal-size bounded gap anchored on at least one side (interior or terminus).
		if gapG == gapA && gapG <= gironaMaxEqualGapSize && (i1 >= 0 || i2 < m) {
			for k := 1; k <= gapG; k++ {
				gi, aj := i1+k, j1+k
				if !neighborSpacingOK(gi) {
					continue
				}
				if gironaHasValidCoords(gtfsStops[gi].Lat, gtfsStops[gi].Lon) && coords != nil {
					if c, ok := coords[dirStops[aj].Codi]; ok {
						if haversineKm(gtfsStops[gi].Lat, gtfsStops[gi].Lon, c[0], c[1]) > gironaGapSpatialSanityKm {
							continue
						}
					}
				}
				out[gi] = dirStops[aj].Codi
			}
			continue
		}

		// Unequal gap: require secondary text similarity (>= 0.30) or extended
		// NAP 1570 spatial proximity (<= 250 m) with no landmark conflict.
		subDP := make([][]float64, gapG+1)
		subCh := make([][]uint8, gapG+1)
		for a := 0; a <= gapG; a++ {
			subDP[a] = make([]float64, gapA+1)
			subCh[a] = make([]uint8, gapA+1)
		}
		for a := 1; a <= gapG; a++ {
			gi := i1 + a
			st := gtfsStops[gi]
			hasGCoords := gironaHasValidCoords(st.Lat, st.Lon)
			for cIdx := 1; cIdx <= gapA; cIdx++ {
				aj := j1 + cIdx
				best := subDP[a-1][cIdx]
				ch := uint8(1)
				if subDP[a][cIdx-1] > best {
					best = subDP[a][cIdx-1]
					ch = 2
				}
				if !gironaHasLandmarkConflict(gBase[gi], gLand[gi], aBase[aj], aLand[aj]) {
					var w float64
					if sim := gironaNameSimilarity(st.Name, dirStops[aj].Name); sim >= 0.30 {
						w += sim
					}
					if hasGCoords && coords != nil {
						if coord, ok := coords[dirStops[aj].Codi]; ok {
							if distKm := haversineKm(st.Lat, st.Lon, coord[0], coord[1]); distKm <= gironaGapExtendedSpatialKm {
								w += 0.6 + 0.4*(1.0-distKm/gironaGapExtendedSpatialKm)
							}
						}
					}
					if w > 0 && subDP[a-1][cIdx-1]+w > best {
						best = subDP[a-1][cIdx-1] + w
						ch = 3
					}
				}
				subDP[a][cIdx] = best
				subCh[a][cIdx] = ch
			}
		}
		for a, cIdx := gapG, gapA; a > 0 && cIdx > 0; {
			switch subCh[a][cIdx] {
			case 3:
				out[i1+a] = dirStops[j1+cIdx].Codi
				a--
				cIdx--
			case 1:
				a--
			default:
				cIdx--
			}
		}
	}

	return out
}

// gironaResolveDirectionStops returns the cached per-(agency, line, direction)
// stop-code resolution table, recomputing automatically whenever gironaCatalog
// or rtCatalog (including NAP 1570 coordinates) changes.
func gironaResolveDirectionStops(agencyID, lineCode, lineNum, gtfsDir, dirWord string, prof *rtLineProfile, cat *gironaAppBusLineCatalog, catVersion uint64) *gironaResolvedDirTable {
	if prof == nil || cat == nil {
		return nil
	}
	var dir *rtLineDirection
	for i := range prof.Directions {
		if strconv.Itoa(prof.Directions[i].DirectionID) == gtfsDir {
			dir = &prof.Directions[i]
			break
		}
	}
	if dir == nil || len(dir.Stops) == 0 {
		return nil
	}
	dirStops := cat.stopsForDir(dirWord)
	if len(dirStops) == 0 {
		dirStops = cat.stopsForDir("")
	}
	if len(dirStops) == 0 {
		return nil
	}

	coords, gironaOp := gironaNAPCoordIndex()
	cacheKey := agencyID + "\x00" + strings.ToUpper(strings.TrimSpace(lineCode)) + "\x00" + lineNum + "\x00" + gtfsDir + "\x00" + dirWord

	gironaResolverCache.mu.RLock()
	if entry := gironaResolverCache.dirCache[cacheKey]; entry != nil &&
		entry.cat == cat && entry.catVersion == catVersion &&
		entry.prof == prof && entry.gironaOp == gironaOp {
		gironaResolverCache.mu.RUnlock()
		return entry
	}
	gironaResolverCache.mu.RUnlock()

	byIdx := gironaAlignDirectionStops(agencyID, dir.Stops, dirStops, coords)
	byID := make(map[string]string, len(dir.Stops))
	for i, st := range dir.Stops {
		if st.ID == "" {
			continue
		}
		if _, exists := byID[st.ID]; !exists || byIdx[i] != "" {
			byID[st.ID] = byIdx[i]
		}
	}
	entry := &gironaResolvedDirTable{
		cat:        cat,
		catVersion: catVersion,
		prof:       prof,
		gironaOp:   gironaOp,
		byIndex:    byIdx,
		byStopID:   byID,
	}
	gironaResolverCache.mu.Lock()
	gironaResolverCache.dirCache[cacheKey] = entry
	gironaResolverCache.mu.Unlock()
	return entry
}

// gironaStopCodiForLine resolves the valid appbus `codi` for a single stop on a
// given line and direction ("anada", "tornada", or ""). When the app_index.php
// catalog is loaded for lineNum, numeric stop_codes are validated against the
// line's known appbus codes; missing, "null", or non-appbus Generalitat codes
// are resolved via normalized stop-name similarity and NAP 1570 spatial fallback.
func gironaStopCodiForLine(agencyID, lineNum, dirWord string, stop rtLineStop, stopIdx, totalStops int) string {
	cat := gironaCatalogGetLine(lineNum)
	if cat == nil {
		return gironaStopCodi(agencyID, stop)
	}
	dirStops := cat.stopsForDir(dirWord)
	if len(dirStops) == 0 {
		dirStops = cat.stopsForDir("")
	}
	validCodes := make(map[string]bool, len(dirStops))
	for _, s := range dirStops {
		validCodes[s.Codi] = true
	}
	if sc := strings.TrimSpace(stop.StopCode); isNumericStopCode(sc) && validCodes[sc] {
		return sc
	}
	if agencyID != gencatBusAgencyID {
		if id := strings.TrimSpace(stop.ID); isNumericStopCode(id) && validCodes[id] {
			return id
		}
	}
	if len(dirStops) == 0 {
		return ""
	}

	gBase, gLand := gironaParseStopName(stop.Name)
	coords, _ := gironaNAPCoordIndex()
	hasCoords := gironaHasValidCoords(stop.Lat, stop.Lon)

	bestCodi := ""
	bestScore := 0.0
	for ci, cs := range dirStops {
		aBase, aLand := gironaParseStopName(cs.Name)
		if gironaHasLandmarkConflict(gBase, gLand, aBase, aLand) {
			continue
		}
		var score float64
		if strings.TrimSpace(stop.Name) != "" {
			if sim := gironaNameSimilarity(stop.Name, cs.Name); sim >= 0.60 {
				score += sim
			}
		}
		if hasCoords && coords != nil {
			if c, ok := coords[cs.Codi]; ok {
				if distKm := haversineKm(stop.Lat, stop.Lon, c[0], c[1]); distKm <= gironaSpatialMatchMaxKm {
					score += 0.75 + 0.25*(1.0-distKm/gironaSpatialMatchMaxKm)
				}
			}
		}
		if score == 0 {
			continue
		}
		// Tie-break duplicate/similar names using relative sequence position.
		if stopIdx >= 0 && totalStops > 1 && len(dirStops) > 1 {
			relGTFS := float64(stopIdx) / float64(totalStops-1)
			relCat := float64(ci) / float64(len(dirStops)-1)
			dist := math.Abs(relGTFS - relCat)
			score += 0.15 * (1.0 - dist)
		}
		if score > bestScore {
			bestScore = score
			bestCodi = cs.Codi
		}
	}
	return bestCodi
}
