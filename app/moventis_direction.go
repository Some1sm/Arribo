package main

import "strings"

// rtLookupProfile finds a line's profile in an rtCatalogOp, checking the exact
// code first and falling back to an uppercased, trimmed key.
func rtLookupProfile(op *rtCatalogOp, lineCode string) *rtLineProfile {
	if op == nil || op.Profiles == nil {
		return nil
	}
	if prof := op.Profiles[lineCode]; prof != nil {
		return prof
	}
	return op.Profiles[strings.ToUpper(strings.TrimSpace(lineCode))]
}

// movDestSide extracts the destination portion of an "ORIGIN - DEST" label,
// following the movMatchRoute convention (using LastIndex so multi-segment
// labels like "L1 - GIRONA - PALAFRUGELL" keep the final destination).
func movDestSide(s string) string {
	if idx := strings.LastIndex(s, " - "); idx >= 0 {
		return s[idx+3:]
	}
	return s
}

// movNormTextMatches compares two non-empty foldStationName strings using the
// exact, substring, and BCN/Barcelona alias rules from movMatchRoute.
func movNormTextMatches(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b || strings.Contains(a, b) || strings.Contains(b, a) {
		return true
	}
	return (a == "bcn" && strings.Contains(b, "barcelona")) ||
		(a == "barcelona" && strings.Contains(b, "bcn")) ||
		(b == "bcn" && strings.Contains(a, "barcelona")) ||
		(b == "barcelona" && strings.Contains(a, "bcn"))
}

// matchUniqueDirection checks pred against all candidate directions and
// returns the matched DirectionID only when exactly one distinct DirectionID
// matches. Zero or multiple matches return (-1, false).
func matchUniqueDirection(cands []rtLineDirection, pred func(rtLineDirection) bool) (int, bool) {
	matched := -1
	for _, d := range cands {
		if !pred(d) {
			continue
		}
		if matched >= 0 && matched != d.DirectionID {
			return -1, false
		}
		matched = d.DirectionID
	}
	if matched >= 0 {
		return matched, true
	}
	return -1, false
}

// resolveMovDirection resolves a Moventis NAP or Lleida stop arrival's
// DirectionID from the line profile, stop ID, and arrival Headsign.
//
// Resolution order:
//  1. If only one direction in prof.Directions serves stopID, return it
//     immediately (even when headsign is empty).
//  2. If stopID is not listed in any direction's longest-trip stops:
//     - single-direction/circular profiles resolve immediately;
//     - multi-direction profiles fall back to all directions as candidates.
//  3. With multiple candidate directions, match normalized headsign text
//     (using foldStationName and "ORIGIN - DEST" destination-side splitting)
//     against candidate d.Headsign values first, then terminus stop names,
//     succeeding only when a tier uniquely identifies one DirectionID.
func resolveMovDirection(prof *rtLineProfile, stopID, headsign string) (int, bool) {
	if prof == nil || len(prof.Directions) == 0 {
		return -1, false
	}
	var cands []rtLineDirection
	if stopID != "" {
		for _, d := range prof.Directions {
			for _, st := range d.Stops {
				if st.ID == stopID {
					cands = append(cands, d)
					break
				}
			}
		}
	}
	if len(cands) == 1 {
		return cands[0].DirectionID, true
	}
	if len(cands) == 0 {
		if len(prof.Directions) == 1 {
			return prof.Directions[0].DirectionID, true
		}
		cands = prof.Directions
	}

	normFull := foldStationName(headsign)
	if normFull == "" {
		return -1, false
	}
	normDest := foldStationName(movDestSide(headsign))
	if normDest == "" {
		normDest = normFull
	}

	// Tier 1: exact normalized match against candidate direction Headsign.
	if dir, ok := matchUniqueDirection(cands, func(d rtLineDirection) bool {
		nh := foldStationName(d.Headsign)
		return nh != "" && nh == normFull
	}); ok {
		return dir, true
	}

	// Tier 2a: exact normalized match on destination sides of Headsign.
	if dir, ok := matchUniqueDirection(cands, func(d rtLineDirection) bool {
		nh := foldStationName(movDestSide(d.Headsign))
		return nh != "" && nh == normDest
	}); ok {
		return dir, true
	}

	// Tier 2b: substring / BCN-Barcelona alias match on destination sides.
	if dir, ok := matchUniqueDirection(cands, func(d rtLineDirection) bool {
		nh := foldStationName(movDestSide(d.Headsign))
		return movNormTextMatches(normDest, nh)
	}); ok {
		return dir, true
	}

	// Tier 3: full normalized headsign match against full candidate Headsign.
	if dir, ok := matchUniqueDirection(cands, func(d rtLineDirection) bool {
		nh := foldStationName(d.Headsign)
		return movNormTextMatches(normFull, nh)
	}); ok {
		return dir, true
	}

	// Tier 4: terminus stop name fallback (destination side exact, destination
	// side substring/alias, then full headsign substring/alias).
	terminusOf := func(d rtLineDirection) string {
		if len(d.Stops) == 0 {
			return ""
		}
		return foldStationName(d.Stops[len(d.Stops)-1].Name)
	}
	if dir, ok := matchUniqueDirection(cands, func(d rtLineDirection) bool {
		nt := terminusOf(d)
		return nt != "" && nt == normDest
	}); ok {
		return dir, true
	}
	if dir, ok := matchUniqueDirection(cands, func(d rtLineDirection) bool {
		return movNormTextMatches(normDest, terminusOf(d))
	}); ok {
		return dir, true
	}
	if normFull != normDest {
		if dir, ok := matchUniqueDirection(cands, func(d rtLineDirection) bool {
			return movNormTextMatches(normFull, terminusOf(d))
		}); ok {
			return dir, true
		}
	}

	return -1, false
}

// rtDropOnlyDirs reports which directions in prof are drop-off-only at stopID
// (either mid-route alight-only or the final terminus stop with no earlier
// boarding visit), and whether any direction lets passengers board at stopID.
func rtDropOnlyDirs(prof *rtLineProfile, stopID string) (map[int]bool, bool) {
	if prof == nil || stopID == "" {
		return nil, false
	}
	dropOnlyDirs := map[int]bool{}
	hasBoardingDir := false
	for _, d := range prof.Directions {
		if len(d.Stops) < 2 {
			continue
		}
		lastIdx := len(d.Stops) - 1
		isLast := d.Stops[lastIdx].ID == stopID
		isBoardable := false
		midAlightOnly := false
		for i := 0; i < lastIdx; i++ {
			if d.Stops[i].ID == stopID {
				if d.Stops[i].SubeBaja == movSubeBajaAlightOnly {
					midAlightOnly = true
				} else {
					isBoardable = true
				}
				break
			}
		}
		if isBoardable {
			hasBoardingDir = true
		} else if midAlightOnly || isLast {
			dropOnlyDirs[d.DirectionID] = true
		}
	}
	return dropOnlyDirs, hasBoardingDir
}
