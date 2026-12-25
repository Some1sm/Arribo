package main

// Which stop and direction of the web app is which of the timetable.

import (
	"math"
	"strconv"
	"strings"
	"time"
)

var gironaStopWords = map[string]bool{
	"c": true, "carrer": true, "av": true, "avgda": true, "avinguda": true,
	"pl": true, "placa": true, "pg": true, "passeig": true, "rbla": true, "rambla": true,
	"ctra": true, "carretera": true, "de": true, "del": true, "dels": true, "d": true,
	"la": true, "les": true, "el": true, "els": true, "l": true, "i": true, "a": true, "al": true,
	"per": true, "num": true, "n": true, "s": true,
	"girona": true, "salt": true, "sarria": true, "ter": true, "sant": true, "julia": true, "ramis": true,
}

func gironaNormStopName(s string) string {
	n := foldAccents(s)
	n = reGironaDestPref.ReplaceAllString(n, "")
	n = reGironaParen.ReplaceAllString(n, " ")
	n = reGironaMuniPref.ReplaceAllString(n, "")
	n = reGironaNonAlnum.ReplaceAllString(n, " ")
	return strings.TrimSpace(n)
}

func gironaNormTokens(s string) []string {
	n := gironaNormStopName(s)
	if n == "" {
		return nil
	}
	fields := strings.Fields(n)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if gironaStopWords[f] {
			continue
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return fields
	}
	return out
}

func gironaNameSimilarity(a, b string) float64 {
	na := gironaNormStopName(a)
	nb := gironaNormStopName(b)
	if na == "" || nb == "" {
		return 0
	}
	if na == nb {
		return 1.0
	}
	ta := gironaNormTokens(a)
	tb := gironaNormTokens(b)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	setA := make(map[string]bool, len(ta))
	for _, t := range ta {
		setA[t] = true
	}
	setB := make(map[string]bool, len(tb))
	for _, t := range tb {
		setB[t] = true
	}
	inter := 0
	for t := range setA {
		if setB[t] {
			inter++
		}
	}
	if inter == 0 {
		return 0
	}
	union := len(setA) + len(setB) - inter
	jaccard := float64(inter) / float64(union)
	minLen := len(setA)
	if len(setB) < minLen {
		minLen = len(setB)
	}
	containment := float64(inter) / float64(minLen)
	if containment == 1.0 && minLen >= 2 {
		return math.Max(jaccard, 0.85)
	}
	return 0.6*jaccard + 0.4*containment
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

// gironaStopCodiForLine resolves the valid appbus `codi` for a stop on a given
// line and direction ("anada", "tornada", or ""). When the app_index.php
// catalog is loaded for lineNum, numeric stop_codes are validated against the
// line's known appbus codes; missing, "null", or non-appbus Generalitat codes
// are resolved via normalized stop-name and direction-sequence matching.
func gironaStopCodiForLine(agencyID, lineNum, dirWord string, stop rtLineStop, stopIdx, totalStops int) string {
	cat := gironaCatalogGetLine(lineNum)
	if cat == nil {
		return gironaStopCodi(agencyID, stop)
	}
	dirStops := cat.stopsForDir(dirWord)
	if len(dirStops) == 0 {
		dirStops = cat.stopsForDir("")
	}
	if agencyID == teisaAgencyID && dirWord != "" {
		return teisaGironaCodi(lineNum, dirWord, stop, stopIdx, totalStops, dirStops)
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
	if strings.TrimSpace(stop.Name) == "" || len(dirStops) == 0 {
		return ""
	}
	bestCodi := ""
	bestScore := 0.0
	for ci, cs := range dirStops {
		sim := gironaNameSimilarity(stop.Name, cs.Name)
		if sim < 0.60 {
			continue
		}
		score := sim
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

func gironaScoreDirection(agencyID string, d *rtLineDirection, catStops []gironaAppBusStop, oppStops []gironaAppBusStop, dirLabel string) float64 {
	if d == nil || len(d.Stops) == 0 || len(catStops) == 0 {
		return 0
	}
	catCodeIdx := make(map[string]int, len(catStops))
	for i, s := range catStops {
		catCodeIdx[s.Codi] = i
	}
	oppCodes := make(map[string]bool, len(oppStops))
	for _, s := range oppStops {
		oppCodes[s.Codi] = true
	}
	oppNames := make(map[string]bool, len(oppStops))
	for _, s := range oppStops {
		if n := gironaNormStopName(s.Name); n != "" {
			oppNames[n] = true
		}
	}

	score := 0.0
	matchedIndices := make([]int, 0, len(d.Stops))
	for _, st := range d.Stops {
		code := gironaStopCodi(agencyID, *st)
		if code != "" {
			if idx, ok := catCodeIdx[code]; ok {
				if oppCodes[code] {
					score += 3.0
				} else {
					score += 6.0
				}
				matchedIndices = append(matchedIndices, idx)
				continue
			}
		}
		bestIdx := -1
		bestSim := 0.0
		for ci, cs := range catStops {
			sim := gironaNameSimilarity(st.Name, cs.Name)
			if sim > bestSim {
				bestSim = sim
				bestIdx = ci
			}
		}
		if bestIdx >= 0 && bestSim >= 0.70 {
			pts := 3.0 * bestSim
			if n := gironaNormStopName(catStops[bestIdx].Name); n != "" && !oppNames[n] {
				pts += 1.5
			}
			score += pts
			matchedIndices = append(matchedIndices, bestIdx)
		}
	}

	// Sequence order signal: stops in the matching direction progress forward
	// through catStops, whereas the opposite direction runs backward.
	for i := 1; i < len(matchedIndices); i++ {
		if matchedIndices[i] > matchedIndices[i-1] {
			score += 2.0
		} else if matchedIndices[i] < matchedIndices[i-1] {
			score -= 2.0
		}
	}

	// Terminus / headsign label signal against #boto_anada / #boto_tornada.
	if dirLabel != "" {
		if d.Headsign != "" {
			if sim := gironaNameSimilarity(d.Headsign, dirLabel); sim >= 0.50 {
				score += 8.0 * sim
			}
		}
		lastStop := d.Stops[len(d.Stops)-1].Name
		if sim := gironaNameSimilarity(lastStop, dirLabel); sim >= 0.50 {
			score += 6.0 * sim
		}
		firstStop := d.Stops[0].Name
		if sim := gironaNameSimilarity(firstStop, dirLabel); sim >= 0.65 && gironaNameSimilarity(lastStop, dirLabel) < 0.50 {
			score -= 4.0 * sim
		}
	}
	return score
}

// gironaResolveDirectionMap derives the per-line GTFS direction_id ("0"/"1")
// to appbus direction word ("anada"/"tornada") mapping dynamically by matching
// GTFS stop codes, normalized stop names, stop sequence order, and terminus
// labels against the cached app_index.php lists.
func gironaResolveDirectionMap(agencyID string, prof *rtLineProfile, cat *gironaAppBusLineCatalog) map[string]string {
	def := map[string]string{"0": "anada", "1": "tornada"}
	if prof == nil || cat == nil || (len(cat.AnadaStops) == 0 && len(cat.TornadaStops) == 0) {
		return def
	}
	var d0, d1 *rtLineDirection
	for i := range prof.Directions {
		switch prof.Directions[i].DirectionID {
		case 0:
			d0 = &prof.Directions[i]
		case 1:
			d1 = &prof.Directions[i]
		}
	}
	if d0 == nil && d1 == nil {
		return def
	}
	normalScore := 0.0
	invertedScore := 0.0
	if d0 != nil {
		normalScore += gironaScoreDirection(agencyID, d0, cat.AnadaStops, cat.TornadaStops, cat.AnadaLabel)
		invertedScore += gironaScoreDirection(agencyID, d0, cat.TornadaStops, cat.AnadaStops, cat.TornadaLabel)
	}
	if d1 != nil {
		normalScore += gironaScoreDirection(agencyID, d1, cat.TornadaStops, cat.AnadaStops, cat.TornadaLabel)
		invertedScore += gironaScoreDirection(agencyID, d1, cat.AnadaStops, cat.TornadaStops, cat.AnadaLabel)
	}
	if invertedScore > normalScore {
		return map[string]string{"0": "tornada", "1": "anada"}
	}
	return def
}

func gironaProfileForLine(agencyID, lineCode string) *rtLineProfile {
	v, ok := rtCatalog.Load(agencyID)
	if !ok {
		return nil
	}
	op, _ := v.(*rtCatalogOp)
	if op == nil || op.Profiles == nil {
		return nil
	}
	if p := op.Profiles[lineCode]; p != nil {
		return p
	}
	for k, p := range op.Profiles {
		if strings.EqualFold(k, lineCode) {
			return p
		}
	}
	return nil
}

func gironaFindStopInProfile(prof *rtLineProfile, dirStr, stopID string) (int, int) {
	if prof == nil || stopID == "" {
		return -1, 0
	}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		if strconv.Itoa(d.DirectionID) != dirStr {
			continue
		}
		for si, st := range d.Stops {
			if st.ID == stopID {
				return si, len(d.Stops)
			}
		}
	}
	return -1, 0
}
