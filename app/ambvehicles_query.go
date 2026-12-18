package main

import (
	"math"
	"strings"
	"time"
)

func (rec *ambPrecomputedVeh) toJSON(now time.Time, liveTrips map[string]ambVehTripLive) *Obj {
	age := now.Sub(rec.obsAt)
	if age < 0 {
		age = 0
	}
	if age > ambVehMaxAge {
		return nil
	}
	ageSec := jsRound(age.Seconds())
	kvs := make([]objKV, ambKVCount)
	copy(kvs, rec.baseKVs[:])
	kvs[ambKVPredictionAgeSec].v = ageSec
	kvs[ambKVAgeSec].v = ageSec
	if rec.agencyID == ambAgencyID && rec.rawVehID != "" && len(liveTrips) > 0 {
		if live, ok := liveTrips[rec.rawVehID]; ok {
			if live.hasDelay {
				kvs[ambKVDelayMins].v = live.delayMins
				kvs[ambKVDelayMinutes].v = live.delayMins
				st, bd := busDelayLabel(live.delayMins)
				kvs[ambKVDelayStatus].v = st
				kvs[ambKVDelayBadgeText].v = bd
			}
			if live.stopID != "" {
				if sn := ambStopNameFromProfile(rec.op, rec.code, live.stopID); sn != "" {
					kvs[ambKVStopName].v = sn
					kvs[ambKVToStop].v = sn
				}
			}
		}
	}
	return &Obj{kvs: kvs}
}

func ambCatalogVehicleJSONWithTrips(v ambVeh, snapAt, now time.Time, info operatorInfo, op *rtCatalogOp, route rtRoute, inCatalog bool, liveTrips map[string]ambVehTripLive) *Obj {
	obsAt := v.ObservedAt
	if obsAt.IsZero() {
		obsAt = snapAt
	}
	if now.Sub(obsAt) > ambVehMaxAge {
		return nil
	}
	rec := precomputeAmbCatalogVeh(v, snapAt, info, op, route, inCatalog)
	return rec.toJSON(now, liveTrips)
}

func ambStopNameFromProfile(op *rtCatalogOp, code, stopID string) string {
	if op == nil || op.Profiles == nil || stopID == "" {
		return ""
	}
	if prof := op.Profiles[code]; prof != nil {
		for _, d := range prof.Directions {
			for _, st := range d.Stops {
				if st.ID == stopID {
					return st.Name
				}
			}
		}
	}
	return ""
}

// ambCatalogVehicles returns all live GPS buses from AMB's feed (excluding
// Moventis-followed lines already emitted by movVehiclesWithAMB and Sagalés
// lines already emitted by sagalesAllVehicles), matched against every loaded
// bus catalog (AMB, Moventis Sarbus/Costa/Sarfa/TCC/Lleida, Generalitat
// interurban) and optionally filtered to box.
func ambCatalogVehicles(now time.Time, box *trainBox) []any {
	p := ambVehLive.Load()
	if p == nil {
		return nil
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return nil
	}
	precomputed := ambPrecomputedVehicles(snap)
	if len(precomputed) == 0 {
		return nil
	}
	liveTrips := ambLiveTripMap()
	var out []any
	for i := range precomputed {
		rec := &precomputed[i]
		if !box.has(rec.lat, rec.lon) {
			continue
		}
		if obj := rec.toJSON(now, liveTrips); obj != nil {
			out = append(out, obj)
		}
	}
	return out
}

// ambCatalogVehicleCounts counts fresh live GPS buses from AMB's catalog feed
// without resolving ambLiveTripMap() or allocating per-vehicle *Obj maps.
func ambCatalogVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	p := ambVehLive.Load()
	if p == nil {
		return feedVehicleCounts{}
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return feedVehicleCounts{}
	}
	precomputed := ambPrecomputedVehicles(snap)
	if len(precomputed) == 0 {
		return feedVehicleCounts{}
	}
	var c feedVehicleCounts
	for i := range precomputed {
		rec := &precomputed[i]
		if !box.has(rec.lat, rec.lon) {
			continue
		}
		if now.Sub(rec.obsAt) > ambVehMaxAge {
			continue
		}
		c.Total++
		c.LiveGps++
	}
	return c
}

// ambByLineLookup resolves live AMB feed vehicles for a line code, trying the
// normalized key plus L-prefix, leading-zero, and dot-stripped aliases so feeds
// sending "L0256", "010", or "e112" match catalog codes "256", "10", or "e11.2".
func ambByLineLookup(byLine map[string][]ambVeh, code string) []ambVeh {
	if len(byLine) == 0 {
		return nil
	}
	norm := ambNormLine(code)
	if norm == "" {
		return nil
	}
	if vs := byLine[norm]; len(vs) > 0 {
		return vs
	}
	// Strip dots (e.g. "E11.2" -> "E112").
	if nodot := strings.ReplaceAll(norm, ".", ""); nodot != norm {
		if vs := byLine[nodot]; len(vs) > 0 {
			return vs
		}
	}
	// Strip leading l and/or leading zeros (e.g. "l0256" -> "256", "010" -> "10").
	digits := strings.TrimPrefix(norm, "l")
	trimmed := strings.TrimLeft(digits, "0")
	if trimmed != "" && trimmed != norm {
		if vs := byLine[trimmed]; len(vs) > 0 {
			return vs
		}
	}
	// Also try l-prefixed / zero-padded variants when catalog code is bare digits.
	if trimmed != "" && trimmed == norm {
		if vs := byLine["l"+trimmed]; len(vs) > 0 {
			return vs
		}
		if len(trimmed) < 4 {
			padded := "l" + strings.Repeat("0", 4-len(trimmed)) + trimmed
			if vs := byLine[padded]; len(vs) > 0 {
				return vs
			}
		}
	}
	return nil
}

// ambLineBuses returns the live GPS buses for one AMB / Moventis NAP /
// Generalitat interurban line in the single-line view (/api/line/<agency>:<code>).
// When multiple operators share a line code (e.g. amb:A1 vs moventis_sarbus:A1),
// vehicles > 3 km from the opened line's route are excluded.
func ambLineBuses(agencyID, code, direction string, now time.Time) (buses []any, stale int) {
	buses = []any{}
	p := ambVehLive.Load()
	if p == nil {
		return buses, 0
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return buses, 0
	}
	info := ambOperator
	for _, o := range lineOperators() {
		if o.ID == agencyID {
			info = o
			break
		}
	}
	var op *rtCatalogOp
	var route rtRoute
	inCatalog := false
	if v, ok := rtCatalog.Load(agencyID); ok {
		op = v.(*rtCatalogOp)
		for _, r := range op.Lines {
			if strings.EqualFold(r.Code, code) {
				route = r
				inCatalog = true
				break
			}
		}
		if !inCatalog {
			if cands := cachedAmbRouteIndex(op)[ambNormLine(code)]; len(cands) > 0 {
				route = cands[0]
				inCatalog = true
			}
		}
	}
	var prof *rtLineProfile
	if op != nil && op.Profiles != nil {
		if inCatalog && route.Code != "" {
			prof = op.Profiles[route.Code]
		} else {
			prof = op.Profiles[code]
		}
	}
	liveTrips := ambLiveTripMap()
	lookupKeys := []string{code}
	if inCatalog {
		if disp := route.displayCode(); disp != "" && !strings.EqualFold(disp, code) {
			lookupKeys = append([]string{disp}, lookupKeys...)
		}
		for _, rid := range route.RouteIDs {
			if rid != "" {
				lookupKeys = append(lookupKeys, rid)
			}
		}
	}
	var vs []ambVeh
	seenVeh := map[string]bool{}
	for _, lk := range lookupKeys {
		for _, v := range ambByLineLookup(snap.ByLine, lk) {
			vk := v.VehID
			if vk == "" {
				vk = fmtCoordKey(v.Lat, v.Lon)
			}
			if seenVeh[vk] {
				continue
			}
			seenVeh[vk] = true
			vs = append(vs, v)
		}
	}
	if len(vs) == 0 {
		return buses, 0
	}
	for _, v := range vs {
		if prof != nil {
			if dist := ambProfileMinDistKm(prof, v.Lat, v.Lon); !math.IsInf(dist, 1) && dist > 3.0 {
				continue
			}
		}
		dirStr := ambDirToGTFS(v.Dir)
		if direction != "both" && direction != "" && dirStr != "" && dirStr != direction {
			continue
		}
		obsAt := v.ObservedAt
		if obsAt.IsZero() {
			obsAt = snap.At
		}
		if now.Sub(obsAt) > ambVehMaxAge {
			stale++
			continue
		}
		if obj := ambCatalogVehicleJSONWithTrips(v, snap.At, now, info, op, route, inCatalog, liveTrips); obj != nil {
			buses = append(buses, obj)
		}
	}
	return buses, stale
}
