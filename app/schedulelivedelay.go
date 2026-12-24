package main

import (
	"context"
	"fmt"
	"strings"
	"time"
)

func recordScheduleLiveDelay(ctx context.Context, agencyID, lineCode, stopID, stopName string, dir int, expected, now time.Time) {
	recordScheduleLiveDelayWithHeadsign(ctx, agencyID, lineCode, stopID, stopName, dir, "", expected, now)
}

func recordScheduleLiveDelayWithHeadsign(ctx context.Context, agencyID, lineCode, stopID, stopName string, dir int, headsign string, expected, now time.Time) {
	if agencyID == "" || lineCode == "" || stopID == "" {
		return
	}
	if delaysByGPS(agencyID, lineCode) {
		return // counted from where its buses are (gpsclock.go)
	}
	tt, err := sharedRailTT.get(agencyID)
	if err != nil || tt == nil {
		return
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	deps := tt.knownDepartures(qctx, lineCode, stopID, dir, now)
	if len(deps) == 0 {
		return
	}
	if dir < 0 && hasMultipleDirections(deps) {
		deps = filterDeparturesByHeadsign(deps, headsign)
		if len(deps) == 0 || hasMultipleDirections(deps) {
			return
		}
	}
	expUnix := expected.Unix()
	bestIdx := -1
	bestAbs := int64(1 << 60)
	for i, d := range deps {
		diff := expUnix - d.DepartUnix
		if diff < 0 {
			diff = -diff
		}
		if diff < bestAbs {
			bestAbs = diff
			bestIdx = i
		}
	}
	if bestIdx < 0 || bestAbs > 20*60 {
		return
	}
	// Cap match tolerance at half the local same-direction headway so frequent
	// lines never attribute a bus to the previous or next scheduled trip.
	bestDir := deps[bestIdx].DirectionID
	bestDepart := deps[bestIdx].DepartUnix
	var before, after int64 // to the times next to it; 0 without one
	for i := bestIdx - 1; i >= 0; i-- {
		if deps[i].DirectionID != bestDir {
			continue
		}
		if before = max(0, bestDepart-deps[i].DepartUnix); before > 0 {
			break
		}
	}
	for i := bestIdx + 1; i < len(deps); i++ {
		if deps[i].DirectionID != bestDir {
			continue
		}
		if after = max(0, deps[i].DepartUnix-bestDepart); after > 0 {
			break
		}
	}
	headway := before
	if after > 0 && (before == 0 || after < before) {
		headway = after
	}
	if headway > 0 && bestAbs > headway/2+90 {
		return
	}
	delaySec := int32(expUnix - bestDepart)
	if !delayMatches().knowable(agencyID, strings.ToUpper(lineCode), int64(delaySec), before, after, now) {
		return
	}
	tripKey := fmt.Sprintf("%s\x00%d\x00%d\x00%s", lineCode, bestDir, bestDepart, stopID)
	liveDelaysLive.record(agencyID, lineCode, stopName, tripKey, delaySec, now)
}

func hasMultipleDirections(deps []railDeparture) bool {
	if len(deps) < 2 {
		return false
	}
	first := deps[0].DirectionID
	for _, d := range deps[1:] {
		if d.DirectionID != first {
			return true
		}
	}
	return false
}

func headsignDestSide(s string) string {
	if idx := strings.LastIndex(s, " - "); idx >= 0 {
		return s[idx+3:]
	}
	return s
}

func headsignFoldMatch(candidate, target string) bool {
	norm := foldStationName(candidate)
	rd := foldStationName(target)
	if norm == "" || rd == "" {
		return false
	}
	return rd == norm || strings.Contains(norm, rd) || strings.Contains(rd, norm) ||
		(rd == "bcn" && strings.Contains(norm, "barcelona")) ||
		(rd == "barcelona" && strings.Contains(norm, "bcn"))
}

func filterDeparturesByHeadsign(deps []railDeparture, headsign string) []railDeparture {
	if strings.TrimSpace(headsign) == "" {
		return nil
	}
	destSide := headsignDestSide(headsign)
	filter := func(cand string, useTargetDest bool) []railDeparture {
		var out []railDeparture
		for _, d := range deps {
			target := d.Headsign
			if useTargetDest {
				target = headsignDestSide(target)
			}
			if headsignFoldMatch(cand, target) {
				out = append(out, d)
			}
		}
		return out
	}
	if out := filter(destSide, true); len(out) > 0 {
		return out
	}
	if out := filter(destSide, false); len(out) > 0 {
		return out
	}
	if destSide != headsign {
		if out := filter(headsign, false); len(out) > 0 {
			return out
		}
	}
	return nil
}

func resolveProfileLiveDelayDirection(prof *rtLineProfile, stopID, headsign string) int {
	if prof == nil || len(prof.Directions) == 0 {
		return -1
	}
	var serving []rtLineDirection
	if stopID != "" {
		for _, d := range prof.Directions {
			for _, st := range d.Stops {
				if st.ID == stopID {
					serving = append(serving, d)
					break
				}
			}
		}
	}
	uniqueDir := func(dirs []rtLineDirection) (int, bool) {
		if len(dirs) == 0 {
			return -1, false
		}
		first := dirs[0].DirectionID
		for _, d := range dirs[1:] {
			if d.DirectionID != first {
				return -1, false
			}
		}
		return first, true
	}
	if dir, ok := uniqueDir(serving); ok {
		return dir
	}
	candidates := serving
	if len(candidates) == 0 {
		candidates = prof.Directions
	}
	if dir, ok := uniqueDir(candidates); ok {
		return dir
	}
	if strings.TrimSpace(headsign) == "" {
		return -1
	}
	destSide := headsignDestSide(headsign)
	matchDirs := func(cand string, useTargetDest bool) []rtLineDirection {
		var out []rtLineDirection
		for _, d := range candidates {
			target := d.Headsign
			if useTargetDest {
				target = headsignDestSide(target)
			}
			if headsignFoldMatch(cand, target) {
				out = append(out, d)
			}
		}
		return out
	}
	matched := matchDirs(destSide, true)
	if len(matched) == 0 {
		matched = matchDirs(destSide, false)
	}
	if len(matched) == 0 && destSide != headsign {
		matched = matchDirs(headsign, false)
	}
	if dir, ok := uniqueDir(matched); ok {
		return dir
	}
	return -1
}

func liveDelayDedupKey(lineCode string, dir int, headsign string) string {
	if dir >= 0 {
		return fmt.Sprintf("%s\x00d:%d", lineCode, dir)
	}
	return fmt.Sprintf("%s\x00h:%s", lineCode, foldStationName(headsign))
}

func recordLleidaPollerLiveDelays(ctx context.Context, op *rtCatalogOp, stopID, stopName string, arrs []lleidaArrival, at, now time.Time) {
	scored := map[string]bool{}
	for _, a := range arrs {
		if !a.RealTime {
			continue
		}
		var prof *rtLineProfile
		if op != nil {
			prof = op.Profiles[a.LineCode]
		}
		dir := resolveProfileLiveDelayDirection(prof, stopID, a.Headsign)
		key := liveDelayDedupKey(a.LineCode, dir, a.Headsign)
		if scored[key] {
			continue
		}
		scored[key] = true
		recordScheduleLiveDelayWithHeadsign(ctx, movLleidaAgencyID, a.LineCode, stopID, stopName, dir, a.Headsign, at.Add(time.Duration(a.EtaSec)*time.Second), now)
	}
}

func recordMovNapPollerLiveDelays(ctx context.Context, op *rtCatalogOp, agencyID, stopID, stopName string, arrs []movNapArrival, at, now time.Time) {
	if op == nil {
		return
	}
	byID, _ := movNapLineMaps(op)
	scored := map[string]bool{}
	for _, a := range arrs {
		if !a.RealTime {
			continue
		}
		code, ok := byID[a.MovLineID]
		if !ok {
			continue
		}
		dir := resolveProfileLiveDelayDirection(op.Profiles[code], stopID, a.Headsign)
		key := liveDelayDedupKey(code, dir, a.Headsign)
		if scored[key] {
			continue
		}
		scored[key] = true
		recordScheduleLiveDelayWithHeadsign(ctx, agencyID, code, stopID, stopName, dir, a.Headsign, at.Add(time.Duration(a.EtaSec)*time.Second), now)
	}
}
