package main

// The line view for Moventis lines (/api/line/moventis:<code>): the same
// shape as the train lines' (railline.go), from the catalog the Moventis
// poller publishes, with the buses estimated from its predictions and, at a
// stop, the tracked predictions it last collected there. A stop the poller
// does not sample, or has not reached yet, says so instead of inventing
// times.

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// movLineIDForCode resolves the followed Moventis line ID matching code in
// snap.Lines. Returns false when snap/static is nil, code is empty, or code is
// not among the followed lines.
func movLineIDForCode(snap *movSnapshot, code string) (int, bool) {
	if snap == nil || snap.Static == nil || code == "" {
		return 0, false
	}
	for _, id := range snap.Lines {
		if snap.Static.Lines[id].Code == code {
			return id, true
		}
	}
	return 0, false
}

// movSnapshotPredsForLine returns the freshest predictions for a single
// Moventis line: a scoped copy of p.preds when p has live entries, falling back
// to snap.Preds when p is nil or p.preds is empty.
func movSnapshotPredsForLine(p *movPoller, snap *movSnapshot, lineID int) map[[3]int]movPrediction {
	if p != nil {
		p.mu.Lock()
		if len(p.preds) > 0 {
			var out map[[3]int]movPrediction
			for k, v := range p.preds {
				if k[0] == lineID {
					if out == nil {
						out = make(map[[3]int]movPrediction)
					}
					out[k] = v
				}
			}
			p.mu.Unlock()
			return out
		}
		p.mu.Unlock()
	}
	if snap != nil {
		return snap.Preds
	}
	return nil
}

// movLineBuses is one line's estimated buses for the line view, in the
// fields the view reads for a train (railLineTrains), in direction
// ("0", "1"... or "both").
func movLineBuses(code, direction string, now time.Time) []any {
	out := []any{}
	p := movLive.Load()
	if p == nil {
		return out
	}
	snap := p.snap.Load()
	lineID, ok := movLineIDForCode(snap, code)
	if !ok {
		return out
	}
	preds := movSnapshotPredsForLine(p, snap, lineID)
	vehicles := movVehiclesWithAMB(snap.Static, []int{lineID}, preds, now)
	return movFormatLineBuses(vehicles, code, direction)
}

// movLineBusesAndTurnaround computes one line's buses for direction and, when
// a single direction has no active buses, derives the opposite-direction
// turnaround hint from the same single-line vehicle slice without running
// movVehiclesWithAMB a second time.
func movLineBusesAndTurnaround(code, direction string, now time.Time) ([]any, *Obj) {
	out := []any{}
	p := movLive.Load()
	if p == nil {
		return out, nil
	}
	snap := p.snap.Load()
	lineID, ok := movLineIDForCode(snap, code)
	if !ok {
		return out, nil
	}
	preds := movSnapshotPredsForLine(p, snap, lineID)
	vehicles := movVehiclesWithAMB(snap.Static, []int{lineID}, preds, now)
	buses := movFormatLineBuses(vehicles, code, direction)
	var turnaround *Obj
	if len(buses) == 0 && direction != "" && direction != "both" {
		turnaround = movTurnaroundHintFromVehicles(snap.Static, lineID, code, direction, vehicles, now)
	}
	return buses, turnaround
}

func movFormatLineBuses(vehicles []any, code, direction string) []any {
	out := []any{}
	for _, v := range vehicles {
		b := v.(*Obj)
		if jsString(b.Get("lineCode")) != code {
			continue
		}
		dir := jsString(b.Get("directionId"))
		if direction != "both" && dir != direction {
			continue
		}
		b.Set("lineId", movAgencyID+":"+code)
		b.Set("vehicleId", b.Get("id"))
		if vr := jsString(b.Get("vehicleRef")); vr != "" && code != "" {
			if strings.HasSuffix(strings.ToLower(vr), strings.ToLower(code)) && len(vr) > len(code) {
				b.Set("vehicleRef", strings.TrimSpace(vr[:len(vr)-len(code)]))
			}
		}
		b.Set("direction", dir)
		b.Set("toStop", b.Get("stopName"))
		b.Set("ageSec", b.Get("predictionAgeSec"))
		hasDelay := b.Get("delayMins") != nil || jsString(b.Get("delayStatus")) == "regulating"
		if !hasDelay {
			b.Set("delayMinutes", nil)
			b.Set("delayStatus", "unknown")
		} else {
			b.Set("delayMinutes", b.Get("delayMins"))
		}
		b.Set("isGhostVehicle", false)
		if truthy(b.Get("isRealTime")) {
			// AMB measured GPS, not a moventis.es prediction.
			if !hasDelay {
				b.Set("delayBadgeText", "Posició GPS")
				b.Set("delayFormatted", "Posició en temps real")
			}
			b.Set("agency", ambOperator.Name)
			b.Set("attribution", ambAttribution)
		} else if jsString(b.Get("positionSource")) == "gps_extrapolated" {
			// Dead-reckoning continuation from AMB's last real GPS ping.
			if !hasDelay {
				b.Set("delayBadgeText", "Posició estimada (GPS)")
				b.Set("delayFormatted", "Posició estimada (últim GPS)")
			}
			b.Set("agency", movOperator.Name)
			b.Set("attribution", movAttributionText())
		} else {
			if !hasDelay {
				b.Set("delayBadgeText", "Posició estimada")
				b.Set("delayFormatted", "Posició estimada")
			}
			b.Set("agency", movOperator.Name)
			b.Set("attribution", movAttributionText())
		}
		out = append(out, b)
	}
	return out
}

const movAttribution = "Moventis (prediccions del seu web de temps real)"

const movOnDemandTTL = 30 * time.Second

type movOnDemandEntry struct {
	etas []movStopETA
	at   time.Time
}

var (
	movOnDemandMu    sync.Mutex
	movOnDemandCache = map[int]movOnDemandEntry{}
)

// movFetchStopLive fetches /api/json/GetTiemposParada on-demand for a clicked
// stop with a 30 s TTL cache so unsampled stops (e.g. Montgat Nord) show live
// Moventis predictions and scheduled departures instead of "not_sampled".
func cloneMovStopETAs(src []movStopETA) []movStopETA {
	if len(src) == 0 {
		return nil
	}
	out := make([]movStopETA, len(src))
	for i, e := range src {
		e.EtaSec = append([]float64(nil), e.EtaSec...)
		e.Sched = append([]string(nil), e.Sched...)
		if len(e.Accessible) > 0 {
			acc := make([]*bool, len(e.Accessible))
			for j, b := range e.Accessible {
				if b != nil {
					v := *b
					acc[j] = &v
				}
			}
			e.Accessible = acc
		}
		out[i] = e
	}
	return out
}

func movFetchStopLive(ctx context.Context, p *movPoller, s *movStatic, lineID, stopID int, now time.Time) ([]movStopETA, time.Time, bool) {
	if p == nil || ctx == nil {
		return nil, time.Time{}, false
	}
	// GetTiemposParada returns ETAs for all lines serving this stop, so key
	// the cache by stopID alone.
	key := stopID
	checkNow := time.Now()
	movOnDemandMu.Lock()
	if ent, ok := movOnDemandCache[key]; ok && checkNow.Sub(ent.at) < movOnDemandTTL {
		etas := cloneMovStopETAs(ent.etas)
		at := ent.at
		movOnDemandMu.Unlock()
		return etas, at, true
	}
	movOnDemandMu.Unlock()

	body, err := p.getInteractive(ctx, fmt.Sprintf("/api/json/GetTiemposParada/ca/%d/%d/0", stopID, lineID))
	if err != nil {
		if ctx.Err() == nil {
			p.failed(err)
		}
		return nil, time.Time{}, false
	}
	etas, err := parseMovStopTimes(body)
	if err != nil {
		if err == errMovThrottled {
			p.throttled()
		} else {
			p.failed(err)
		}
		return nil, time.Time{}, false
	}
	p.ok()
	fetchedAt := time.Now()
	cachedETAs := cloneMovStopETAs(etas)
	movOnDemandMu.Lock()
	if len(movOnDemandCache) > 256 {
		for k, v := range movOnDemandCache {
			if fetchedAt.Sub(v.at) >= movOnDemandTTL {
				delete(movOnDemandCache, k)
			}
		}
		if len(movOnDemandCache) > 256 {
			var oldestKey int
			var oldestAt time.Time
			hasOldest := false
			for k, v := range movOnDemandCache {
				if !hasOldest || v.at.Before(oldestAt) {
					oldestKey, oldestAt, hasOldest = k, v.at, true
				}
			}
			if hasOldest {
				delete(movOnDemandCache, oldestKey)
			}
		}
	}
	movOnDemandCache[key] = movOnDemandEntry{etas: cachedETAs, at: fetchedAt}
	movOnDemandMu.Unlock()
	if s != nil {
		p.record(s, stopID, etas, fetchedAt)
	}
	return cloneMovStopETAs(cachedETAs), fetchedAt, true
}

// movCleanDest returns a readable destination label for a matched route.
func movCleanDest(rawDest string, matched *movRoute) string {
	if matched != nil && strings.Contains(rawDest, "(") && matched.Dest != "" {
		return movTitle(matched.Dest)
	}
	return movTitle(rawDest)
}

// movMatchRoute finds the best direction index and clean destination label
// for a Moventis trayecto string (handling both short destinations like
// "Barcelona" and full route labels like "(C10) BCN - MATARÓ (PER LA NII)").
func movMatchRoute(routes []movRoute, dest string) (string, string) {
	// If the label has "ORIGIN - DEST", match the destination side first so
	// "(C10) BCN - MATARÓ" matches Mataró rather than BCN.
	destSide := dest
	if idx := strings.Index(dest, " - "); idx >= 0 {
		destSide = dest[idx+3:]
	}
	matchIn := func(candidate string) *movRoute {
		norm := foldStationName(candidate)
		if norm == "" {
			return nil
		}
		for i := range routes {
			rd := foldStationName(routes[i].Dest)
			if rd == "" {
				continue
			}
			if rd == norm || strings.Contains(norm, rd) || strings.Contains(rd, norm) ||
				(rd == "bcn" && strings.Contains(norm, "barcelona")) ||
				(rd == "barcelona" && strings.Contains(norm, "bcn")) {
				return &routes[i]
			}
		}
		return nil
	}
	rt := matchIn(destSide)
	if rt == nil && destSide != dest {
		rt = matchIn(dest)
	}
	if rt != nil {
		return numToString(float64(movDirectionOf(routes, rt.Trayecto))), movCleanDest(dest, rt)
	}
	return "0", movCleanDest(dest, nil)
}

// movSchedTime resolves a Madrid-local "HH:MM" schedule string to a time.Time
// near now (handling midnight rollover) and returns false if outside [-2m, 120m].
func movSchedTime(hhmm string, now time.Time) (time.Time, bool) {
	m := reMovHora.FindStringSubmatch(hhmm)
	if m == nil {
		return time.Time{}, false
	}
	hh, _ := strconv.Atoi(m[1])
	mm, _ := strconv.Atoi(m[2])
	locNow := now.In(madrid)
	cand := time.Date(locNow.Year(), locNow.Month(), locNow.Day(), hh, mm, 0, 0, madrid)
	diff := cand.Sub(now)
	if diff < -12*time.Hour {
		cand = cand.Add(24 * time.Hour)
		diff = cand.Sub(now)
	}
	if diff < -2*time.Minute || diff > 180*time.Minute {
		return time.Time{}, false
	}
	return cand, true
}

type movClaimed struct {
	dir string
	at  time.Time
}

// movTimeClaimed reports whether t falls within 3 minutes of any already-listed
// live arrival, claimed scheduled slot, or scheduled departure in the same
// direction.
const movStopMatchLate = 45 * time.Minute

func movTimeClaimed(dir string, t time.Time, claimed []movClaimed) bool {
	for _, c := range claimed {
		if c.dir == dir && math.Abs(t.Sub(c.at).Seconds()) <= 180 {
			return true
		}
	}
	return false
}

// movInferPriorSched infers the immediately preceding scheduled departure
// when moventis.es has already dropped a late bus's past slot from sched.
func movInferPriorSched(sched []string, expected, now time.Time) (time.Time, bool) {
	locNow := now.In(madrid)
	var times []time.Time
	for _, s := range sched {
		hh, mm, ok := parseMovHora(s)
		if !ok {
			continue
		}
		cand := time.Date(locNow.Year(), locNow.Month(), locNow.Day(), hh, mm, 0, 0, madrid)
		diff := cand.Sub(now)
		if diff < -12*time.Hour {
			cand = cand.Add(24 * time.Hour)
			diff = cand.Sub(now)
		}
		if diff < -2*time.Minute || diff > 6*time.Hour {
			continue
		}
		times = append(times, cand)
	}
	if len(times) < 2 {
		return time.Time{}, false
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
	uniq := times[:0]
	for _, t := range times {
		if len(uniq) == 0 || !t.Equal(uniq[len(uniq)-1]) {
			uniq = append(uniq, t)
		}
	}
	if len(uniq) < 2 {
		return time.Time{}, false
	}
	t0, t1 := uniq[0], uniq[1]
	h := t1.Sub(t0)
	if h < 10*time.Minute || h > 185*time.Minute {
		return time.Time{}, false
	}
	if !expected.Before(t0.Add(-movDelayMaxEarly)) {
		return time.Time{}, false
	}
	prev := t0.Add(-h)
	if prev.After(now) {
		return time.Time{}, false
	}
	delay := expected.Sub(prev)
	if delay < time.Minute || delay > movStopMatchLate {
		return time.Time{}, false
	}
	return prev, true
}

// movEstimateDelay compares a live Moventis predicted arrival (expected)
// against the direction-matched live scheduled times (extraSched), the
// rolling 24h schedule cache filtered by direction (p.sched), or the bundled
// Generalitat GTFS schedule (gencatData) to compute scheduledTime, delayMins,
// status, and badge text.
// Returns the matched scheduled time so the caller can suppress duplicate
// theoretical rows when a live bus is running late or early.
func movEstimateDelay(p *movPoller, lineID, stopID int, dirStr string, routes []movRoute, expected, now time.Time, extraSched []string) (matched time.Time, hasMatch bool, schedTime, aimedIso, delayMins any, delayStatus, badgeText, delaySource string) {
	delayStatus = "unknown"
	badgeText = "Previsió de Moventis"
	delaySource = "operator_prediction"

	var cachedDirTimes []string
	if len(extraSched) > 0 {
		matched, hasMatch = matchMovSched(extraSched, expected, movDelayMaxEarly, movStopMatchLate)
	}
	if !hasMatch && p != nil && p.sched != nil {
		if byDest := p.sched.lookup(lineID, stopID, now); len(byDest) > 0 {
			for dest, list := range byDest {
				if d, _ := movMatchRoute(routes, dest); d == dirStr {
					cachedDirTimes = append(cachedDirTimes, list...)
				}
			}
			if len(cachedDirTimes) > 0 {
				matched, hasMatch = matchMovSched(cachedDirTimes, expected, movDelayMaxEarly, movStopMatchLate)
			}
		}
	}
	gc := gencatData()
	if !hasMatch && gc != nil {
		gcDir := -1
		for _, rt := range routes {
			if numToString(float64(movDirectionOf(routes, rt.Trayecto))) == dirStr {
				gcDir = gc.dirIDForRoute(lineID, rt)
				break
			}
		}
		matched, hasMatch = gc.nearestDepartureForDir(lineID, stopID, gcDir, expected, movDelayMaxEarly, movStopMatchLate)
	}
	if !hasMatch {
		combined := make([]string, 0, len(extraSched)+len(cachedDirTimes))
		combined = append(combined, extraSched...)
		combined = append(combined, cachedDirTimes...)
		if len(combined) >= 2 {
			matched, hasMatch = movInferPriorSched(combined, expected, now)
		}
	}
	if !hasMatch {
		return
	}
	expMin := expected.In(madrid).Truncate(time.Minute)
	matchMin := matched.In(madrid).Truncate(time.Minute)
	dMin := math.Round(expMin.Sub(matchMin).Minutes())
	schedTime = matched.In(madrid).Format("15:04")
	aimedIso = isoString(matched.UnixMilli())
	delayMins = dMin
	delayStatus, badgeText = busDelayLabel(dMin)
	delaySource = "timetable"
	return
}

// movDropOnlyDirs reports which directions are drop-off-only at stopNum: the
// stop appears mid-route only with the alight-only flag, or is the final
// drop-off stop of the direction. hasBoardingDir is true if any route lets
// passengers board at the stop.
func movDropOnlyDirs(routes []movRoute, stopNum int) (map[string]bool, bool) {
	dropOnlyDirs := map[string]bool{}
	hasBoardingDir := false
	for _, rt := range routes {
		if len(rt.Stops) < 2 {
			continue
		}
		dStr := numToString(float64(movDirectionOf(routes, rt.Trayecto)))
		lastIdx := len(rt.Stops) - 1
		isLast := rt.Stops[lastIdx].ID == stopNum
		isBoardable := false
		for i := 0; i < lastIdx; i++ {
			if rt.Stops[i].ID == stopNum {
				if rt.Stops[i].SubeBaja == movSubeBajaAlightOnly {
					dropOnlyDirs[dStr] = true
				} else {
					isBoardable = true
				}
				break
			}
		}
		if isBoardable {
			hasBoardingDir = true
		} else if isLast {
			dropOnlyDirs[dStr] = true
		}
	}
	return dropOnlyDirs, hasBoardingDir
}

// movFilterDepsByDir filters Moventis stop departures by the requested
// direction ("0", "1", ... or ""/"both"). At a shared terminal stop (e.g.
// Metro La Pau 19946 or Hospital de Mataró 7340, which is the final drop-off
// stop of one direction and the origin boarding stop of the opposite
// direction), ""/"both" suppresses the drop-off-only terminating direction so
// "Sortides" lists only boardable departures instead of mixing in arrivals.
func movFilterDepsByDir(deps []any, direction string, routes []movRoute, stopNum int) []any {
	if len(deps) == 0 {
		return deps
	}
	if direction != "" && direction != "both" {
		out := make([]any, 0, len(deps))
		for _, raw := range deps {
			if o, ok := raw.(*Obj); ok && jsString(o.Get("direction")) == direction {
				out = append(out, raw)
			}
		}
		return out
	}
	dropOnlyDirs, hasBoardingDir := movDropOnlyDirs(routes, stopNum)
	if !hasBoardingDir || len(dropOnlyDirs) == 0 {
		return deps
	}
	out := make([]any, 0, len(deps))
	for _, raw := range deps {
		if o, ok := raw.(*Obj); ok && !dropOnlyDirs[jsString(o.Get("direction"))] {
			out = append(out, raw)
		}
	}
	return out
}

func movTheoDep(destTitle any, dirStr string, at, now time.Time) *Obj {
	left := math.Max(0, at.Sub(now).Seconds())
	return O(
		"tripId", nil,
		"vehicleId", nil,
		"destination", destTitle,
		"direction", dirStr,
		"departureTime", at.In(madrid).Format("15:04"),
		"scheduledTime", at.In(madrid).Format("15:04"),
		"expectedIso", isoString(at.UnixMilli()),
		"minutesAway", math.Floor(left/60),
		"delayMins", nil,
		"delayMinutes", nil,
		"delayStatus", "unknown",
		"delayBadgeText", "Horari teòric",
		"delaySource", "timetable",
		"isRealTime", false,
		"isEstimated", false,
		"isTheoretical", true,
		"isCancelled", false,
		"predictionAgeSec", nil,
	)
}

func movLiveDep(destTitle any, dirStr string, at time.Time, left, age float64, sTime, aIso, dMins any, dStatus, dBadge, dSource string, accAny any) *Obj {
	depObj := O(
		"tripId", nil,
		"vehicleId", nil,
		"destination", destTitle,
		"direction", dirStr,
		"departureTime", at.In(madrid).Format("15:04"),
		"scheduledTime", sTime,
		"aimedIso", aIso,
		"expectedIso", isoString(at.UnixMilli()),
		"minutesAway", math.Floor(left/60),
		"delayMins", dMins,
		"delayMinutes", dMins,
		"delayStatus", dStatus,
		"delayBadgeText", dBadge,
		"delaySource", dSource,
		"isRealTime", true,
		"isEstimated", false,
		"isTheoretical", false,
		"isCancelled", false,
		"predictionAgeSec", math.Round(age),
	)
	if accAny != nil {
		depObj.Set("accessible", accAny)
	}
	return depObj
}

// movBuildLiveAndSchedDeps merges live real-time predictions and scheduled
// departures for one line at a stop. Live departures run first so any
// scheduled slot claimed by a late/early live bus (e.g. 16:55 bus running at
// 17:04, +9 min) is suppressed instead of duplicating as a phantom theoretical
// arrival.
func movBuildLiveAndSchedDeps(p *movPoller, lineID, stopNum int, routes []movRoute, etas []movStopETA, age float64, now time.Time) (deps []any, claimed []movClaimed) {
	schedByDir := map[string][]string{}
	for _, e := range etas {
		if e.LineID == lineID && len(e.Sched) > 0 {
			dirStr, _ := movMatchRoute(routes, e.Dest)
			schedByDir[dirStr] = append(schedByDir[dirStr], e.Sched...)
		}
	}
	// Pass 1: live real-time predictions.
	// Track claims per completed trayecto entry so multiple ETAs within one
	// trayecto (genuine bunched buses) are kept, while the same bus repeated
	// under two trayectos destination keys for the same direction is deduped.
	var prevKeyClaimed []movClaimed
	for _, e := range etas {
		if e.LineID != lineID || len(e.EtaSec) == 0 {
			continue
		}
		dirStr, cleanDest := movMatchRoute(routes, e.Dest)
		destTitle := strOrNil(cleanDest)
		dirSched := schedByDir[dirStr]
		var curKeyClaimed []movClaimed
		for idx, sec := range e.EtaSec {
			left := sec - age
			if left < -movPassedTolSec {
				continue
			}
			left = math.Max(left, 0)
			at := now.Add(time.Duration(left) * time.Second)
			matched, hasMatch, sTime, aIso, dMins, dStatus, dBadge, dSource := movEstimateDelay(p, lineID, stopNum, dirStr, routes, at, now, dirSched)
			if movTimeClaimed(dirStr, at, prevKeyClaimed) || (hasMatch && movTimeClaimed(dirStr, matched, prevKeyClaimed)) {
				continue
			}
			cAt := movClaimed{dir: dirStr, at: at}
			curKeyClaimed = append(curKeyClaimed, cAt)
			if hasMatch {
				cMatch := movClaimed{dir: dirStr, at: matched}
				claimed = append(claimed, cMatch)
				curKeyClaimed = append(curKeyClaimed, cMatch)
			} else {
				claimed = append(claimed, cAt)
			}
			var accAny any
			if idx < len(e.Accessible) && e.Accessible[idx] != nil {
				accAny = *e.Accessible[idx]
			}
			deps = append(deps, movLiveDep(destTitle, dirStr, at, left, age, sTime, aIso, dMins, dStatus, dBadge, dSource, accAny))
		}
		prevKeyClaimed = append(prevKeyClaimed, curKeyClaimed...)
	}
	// Pass 2: scheduled times in the same direction not already claimed by a live bus.
	for _, e := range etas {
		if e.LineID != lineID || len(e.Sched) == 0 {
			continue
		}
		dirStr, cleanDest := movMatchRoute(routes, e.Dest)
		destTitle := strOrNil(cleanDest)
		for _, hhmm := range e.Sched {
			at, ok := movSchedTime(hhmm, now)
			if !ok || movTimeClaimed(dirStr, at, claimed) {
				continue
			}
			claimed = append(claimed, movClaimed{dir: dirStr, at: at})
			deps = append(deps, movTheoDep(destTitle, dirStr, at, now))
		}
	}
	return deps, claimed
}

// movStopDepartures is the line view's departures at a stop of a Moventis
// line: live on-demand predictions + scheduled departures (30 s TTL cache),
// filtered to direction ("0", "1", ... or ""/"both"), falling back to the
// background poller's last snapshot.
func movStopDepartures(ctx context.Context, stop rtLineStop, code, direction string, now time.Time) *Obj {
	deps := []any{}
	note := "not_sampled"
	p := movLive.Load()
	var snap *movSnapshot
	if p != nil {
		snap = p.snap.Load()
	}
	if snap != nil && snap.Static != nil {
		for _, id := range snap.Lines {
			l := snap.Static.Lines[id]
			if l.Code != code {
				continue
			}
			routes := snap.Static.Routes[id]
			stopNum := 0
			for _, rt := range routes {
				for _, st := range rt.Stops {
					if numToString(float64(st.ID)) == stop.ID {
						stopNum = st.ID
						break
					}
				}
				if stopNum != 0 {
					break
				}
			}
			if stopNum == 0 {
				continue
			}

			var lineDeps []any
			var claimed []movClaimed
			// 1. Try live on-demand fetch (30 s cache) for real-time + scheduled departures.
			if etas, fetchedAt, ok := movFetchStopLive(ctx, p, snap.Static, id, stopNum, now); ok {
				age := math.Max(0, now.Sub(fetchedAt).Seconds())
				note = "no_tracked_bus"
				liveDeps, liveClaimed := movBuildLiveAndSchedDeps(p, id, stopNum, routes, etas, age, now)
				if len(liveDeps) > 0 {
					note = ""
					lineDeps = append(lineDeps, liveDeps...)
				}
				claimed = append(claimed, liveClaimed...)
			} else {
				// 2. Fallback: background poller snapshot.
				for _, rt := range routes {
					for _, st := range rt.Stops {
						if numToString(float64(st.ID)) != stop.ID {
							continue
						}
						if movSampled(snap.Static, snap.Lines, st.ID) {
							note = "no_tracked_bus"
						}
						pr, ok := snap.Preds[[3]int{id, rt.Trayecto, st.ID}]
						if !ok {
							continue
						}
						age := now.Sub(pr.At).Seconds()
						if age > movObsMaxAge.Seconds() {
							continue
						}
						note = ""
						dirStr := numToString(float64(movDirectionOf(routes, rt.Trayecto)))
						for _, e := range pr.EtaSec {
							left := e - age
							if left < -movPassedTolSec {
								continue
							}
							left = math.Max(left, 0)
							at := now.Add(time.Duration(left) * time.Second)
							matched, hasMatch, sTime, aIso, dMins, dStatus, dBadge, dSource := movEstimateDelay(p, id, st.ID, dirStr, routes, at, now, nil)
							if hasMatch {
								claimed = append(claimed, movClaimed{dir: dirStr, at: matched})
							} else {
								claimed = append(claimed, movClaimed{dir: dirStr, at: at})
							}
							lineDeps = append(lineDeps, movLiveDep(strOrNil(movCleanDest(rt.Dest, &rt)), dirStr, at, left, age, sTime, aIso, dMins, dStatus, dBadge, dSource, nil))
						}
					}
				}
			}

			// 2b. Live AMB GPS fallback: if a bus is currently tracked via AMB GPS
			// upstream of this stop and Moventis did not provide a prediction for it,
			// estimate its arrival time from remaining route distance and speed.
			if ambDeps, ambClaimed := movAmbGpsStopDeps(p, id, code, stopNum, routes, claimed, now); len(ambDeps) > 0 {
				note = ""
				lineDeps = append(lineDeps, ambDeps...)
				claimed = append(claimed, ambClaimed...)
			}

			// 3. Rolling 24h schedule cache (DATA_DIR/moventis/schedules.json):
			// supplements both live and fallback responses with cached day-type
			// departures not already claimed by a live bus (even if late/early).
			if p != nil && p.sched != nil {
				if byDest := p.sched.lookup(id, stopNum, now); len(byDest) > 0 {
					for dest, hhList := range byDest {
						dirStr, cleanDest := movMatchRoute(routes, dest)
						destTitle := strOrNil(cleanDest)
						for _, hhmm := range hhList {
							at, ok := movSchedTime(hhmm, now)
							if !ok || movTimeClaimed(dirStr, at, claimed) {
								continue
							}
							claimed = append(claimed, movClaimed{dir: dirStr, at: at})
							note = ""
							lineDeps = append(lineDeps, movTheoDep(destTitle, dirStr, at, now))
						}
					}
				}
			}

			lineDeps = movFilterDepsByDir(lineDeps, direction, routes, stopNum)

			// Determine if the stop is strictly a drop-off-only terminus for the
			// requested direction so we never fabricate outbound departures there.
			isDropOnlyForDir := false
			if direction != "" && direction != "both" {
				dropOnlyDirs, _ := movDropOnlyDirs(routes, stopNum)
				isDropOnlyForDir = dropOnlyDirs[direction]
			}

			// 4. Last-resort fallback: bundled Generalitat timetable (direction-scoped,
			// excluding final drop-off stops) so boardable stops do not show empty
			// when moventis.es has no upcoming slot in view or is throttled/down.
			if len(lineDeps) == 0 && !isDropOnlyForDir {
				if gc := gencatData(); gc != nil {
					destFallback := ""
					dirFallback := "0"
					gcDir := -1
					for _, rt := range routes {
						dStr := numToString(float64(movDirectionOf(routes, rt.Trayecto)))
						if direction != "" && direction != "both" && dStr != direction {
							continue
						}
						for i, st := range rt.Stops {
							if st.ID == stopNum && i < len(rt.Stops)-1 {
								destFallback = movTitle(rt.Dest)
								dirFallback = dStr
								gcDir = gc.dirIDForRoute(id, rt)
								break
							}
						}
						if destFallback != "" {
							break
						}
					}
					if destFallback != "" {
						times := gc.upcomingDeparturesForDir(id, stopNum, gcDir, now, 180*time.Minute)
						for _, at := range times {
							note = ""
							lineDeps = append(lineDeps, movTheoDep(strOrNil(destFallback), dirFallback, at, now))
						}
					}
				}
			}
			// 5. Propagate known upstream live delays to downstream theoretical
			// departures that sit beyond Moventis's ~40-minute real-time horizon.
			movPropagateUpstreamDelay(p, movSnapshotPreds(p, snap), id, stopNum, routes, lineDeps, now)
			// 6. If the selected direction has no live buses yet, check if an
			// incoming bus on the opposite direction will arrive at the terminus
			// too late for the next scheduled return departure.
			if turnaround := movTurnaroundHint(code, direction, now); turnaround != nil {
				movAnnotateTurnaroundDelay(id, stopNum, routes, direction, lineDeps, turnaround, now)
			}
			deps = append(deps, lineDeps...)
		}
	}
	sort.SliceStable(deps, func(i, j int) bool {
		return jsString(deps[i].(*Obj).Get("expectedIso")) < jsString(deps[j].(*Obj).Get("expectedIso"))
	})
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", movAgencyID),
		"departures", deps,
		"source", "moventis_predictions",
		// not_sampled: the poller does not ask this stop (it samples about
		// one stop per 1.5 km); no_tracked_bus: asked, no tracked bus coming.
		"note", strOrNil(note),
		"attribution", movAttributionText(),
	)
}

// movAmbGpsStopDeps estimates stop departures from live AMB GPS buses when
// Moventis's per-stop prediction feed has no live slot for them.
func movAmbGpsStopDeps(p *movPoller, id int, code string, stopNum int, routes []movRoute, claimed []movClaimed, now time.Time) ([]any, []movClaimed) {
	ap := ambVehLive.Load()
	if ap == nil {
		return nil, nil
	}
	asnap := ap.snap.Load()
	if asnap == nil || now.Sub(asnap.At) > ambVehMaxAge {
		return nil, nil
	}
	vs := ambByLineLookup(asnap.ByLine, code)
	if len(vs) == 0 {
		return nil, nil
	}
	var out []any
	var newClaimed []movClaimed
	for _, v := range vs {
		obsAt := v.ObservedAt
		if obsAt.IsZero() {
			obsAt = asnap.At
		}
		age := now.Sub(obsAt)
		if age > ambVehMaxAge {
			continue
		}
		var rt *movRoute
		for i := range routes {
			if routes[i].Trayecto == v.Dir {
				rt = &routes[i]
				break
			}
		}
		if rt == nil && len(routes) > 0 {
			bestKm := 1.5
			for i := range routes {
				cand := &routes[i]
				for _, st := range cand.Stops {
					if d := haversineKm(v.Lat, v.Lon, st.Lat, st.Lon); d < bestKm {
						bestKm = d
						rt = cand
					}
				}
			}
		}
		if rt == nil || len(rt.Stops) < 2 {
			continue
		}
		stopIdx := -1
		for i, st := range rt.Stops {
			if st.ID == stopNum {
				stopIdx = i
				break
			}
		}
		if stopIdx < 0 {
			continue
		}
		busKm, ok := movKmNear(*rt, v.Lat, v.Lon)
		if !ok {
			continue
		}
		// Skip buses sitting in layover at the origin terminus.
		if busKm <= rt.Stops[0].Km+0.15 && !v.MoveAt.IsZero() && now.Sub(v.MoveAt) > 2*time.Minute {
			continue
		}
		remKm := rt.Stops[stopIdx].Km - busKm
		if remKm < -passedStopToleranceM/1000.0 {
			continue
		}
		remKm = math.Max(0, remKm)
		stopsBetween := 0
		for i := 0; i < stopIdx; i++ {
			if rt.Stops[i].Km > busKm+0.05 {
				stopsBetween++
			}
		}
		speedKmh := v.SpeedKmh
		if speedKmh < 12 || speedKmh > 65 {
			speedKmh = movDefaultSpeedKmh
		}
		speedKmh = math.Max(18, math.Min(50, speedKmh))
		etaSec := (remKm/speedKmh)*3600 + float64(stopsBetween)*15 - math.Max(0, age.Seconds())
		if etaSec < 0 {
			etaSec = 0
		}
		if etaSec > 90*60 {
			continue
		}
		at := now.Add(time.Duration(etaSec) * time.Second)
		dirStr := numToString(float64(movDirectionOf(routes, rt.Trayecto)))
		matched, hasMatch, sTime, aIso, dMins, dStatus, dBadge, dSource := movEstimateDelay(p, id, stopNum, dirStr, routes, at, now, nil)
		claimAt := at
		if hasMatch {
			claimAt = matched
		}
		if movTimeClaimed(dirStr, claimAt, claimed) || movTimeClaimed(dirStr, claimAt, newClaimed) {
			continue
		}
		newClaimed = append(newClaimed, movClaimed{dir: dirStr, at: claimAt})
		out = append(out, O(
			"tripId", nil,
			"vehicleId", strOrNil(v.VehID),
			"destination", strOrNil(movCleanDest(rt.Dest, rt)),
			"direction", dirStr,
			"departureTime", at.In(madrid).Format("15:04"),
			"scheduledTime", sTime,
			"aimedIso", aIso,
			"expectedIso", isoString(at.UnixMilli()),
			"minutesAway", math.Floor(etaSec/60),
			"delayMins", dMins,
			"delayMinutes", dMins,
			"delayStatus", dStatus,
			"delayBadgeText", dBadge,
			"delaySource", dSource,
			"isRealTime", false,
			"isEstimated", true,
			"isTheoretical", false,
			"isCancelled", false,
			"etaSource", "amb_gps",
			"predictionAgeSec", math.Round(math.Max(0, age.Seconds())),
		))
	}
	return out, newClaimed
}

const movUpstreamMaxAge = 8 * time.Minute

// movSnapshotPreds returns a copy of the freshest prediction map available:
// p.preds (which includes recent interactive stop clicks recorded by
// movFetchStopLive as well as background poller samples), falling back to
// snap.Preds when p is nil.
func movSnapshotPreds(p *movPoller, snap *movSnapshot) map[[3]int]movPrediction {
	if p != nil {
		p.mu.Lock()
		out := make(map[[3]int]movPrediction, len(p.preds))
		for k, v := range p.preds {
			out[k] = v
		}
		p.mu.Unlock()
		return out
	}
	if snap != nil {
		return snap.Preds
	}
	return nil
}

// movPropagateUpstreamDelay estimates arrival times for downstream theoretical
// departures beyond Moventis's ~40-minute real-time horizon by carrying forward
// the delay of a live tracked bus observed at an upstream stop on the same
// route. Upgraded rows are clearly marked isEstimated:true, isRealTime:false,
// delaySource:"upstream_propagated".
func movPropagateUpstreamDelay(p *movPoller, preds map[[3]int]movPrediction, lineID, stopNum int, routes []movRoute, deps []any, now time.Time) {
	if len(preds) == 0 || len(deps) == 0 {
		return
	}
	speedKmh := movSpeedKmh[lineID]
	if speedKmh <= 0 {
		speedKmh = movDefaultSpeedKmh
	}
	type theoCand struct {
		obj      *Obj
		at       time.Time
		upgraded bool
	}
	for _, rt := range routes {
		targetIdx := -1
		for i, st := range rt.Stops {
			if st.ID == stopNum {
				targetIdx = i
				break
			}
		}
		if targetIdx <= 0 {
			continue
		}
		dirStr := numToString(float64(movDirectionOf(routes, rt.Trayecto)))
		var cands []*theoCand
		var liveSchedTimes []time.Time
		for _, raw := range deps {
			o, ok := raw.(*Obj)
			if !ok || jsString(o.Get("direction")) != dirStr {
				continue
			}
			if truthy(o.Get("isRealTime")) {
				if iso := jsString(o.Get("aimedIso")); iso != "" {
					if parsed, err := time.Parse(time.RFC3339Nano, iso); err == nil {
						liveSchedTimes = append(liveSchedTimes, parsed)
						continue
					}
				}
				if iso := jsString(o.Get("expectedIso")); iso != "" {
					if parsed, err := time.Parse(time.RFC3339Nano, iso); err == nil {
						liveSchedTimes = append(liveSchedTimes, parsed)
					}
				}
				continue
			}
			if !truthy(o.Get("isTheoretical")) {
				continue
			}
			var at time.Time
			if iso := jsString(o.Get("expectedIso")); iso != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, iso); err == nil {
					at = parsed
				}
			}
			if at.IsZero() {
				var okSched bool
				at, okSched = movSchedTime(jsString(o.Get("scheduledTime")), now)
				if !okSched {
					continue
				}
			}
			cands = append(cands, &theoCand{obj: o, at: at})
		}
		if len(cands) == 0 {
			continue
		}
		// Walk upstream stops closest-first so downstream stops inherit the
		// most recent accumulated delay along the route.
		for upIdx := targetIdx - 1; upIdx >= 0; upIdx-- {
			upStop := rt.Stops[upIdx]
			pr, ok := preds[[3]int{lineID, rt.Trayecto, upStop.ID}]
			if !ok || len(pr.EtaSec) == 0 {
				continue
			}
			age := now.Sub(pr.At).Seconds()
			if age < -30 || age > movUpstreamMaxAge.Seconds() {
				continue
			}
			distKm := rt.Stops[targetIdx].Km - upStop.Km
			if distKm < 0 {
				distKm = 0
			}
			estTravelMin := distKm / speedKmh * 60
			minSchedMin := math.Max(0, estTravelMin*0.35-5)
			maxSchedMin := math.Max(12, estTravelMin*2.2+12)

			for _, sec := range pr.EtaSec {
				upLeft := sec - age
				if upLeft < -movPassedTolSec {
					continue
				}
				upAt := now.Add(time.Duration(math.Max(0, upLeft)) * time.Second)
				upSched, hasMatch, _, _, dMinsAny, _, _, _ := movEstimateDelay(p, lineID, upStop.ID, dirStr, routes, upAt, now, nil)
				if !hasMatch {
					continue
				}
				dMin, ok := dMinsAny.(float64)
				if !ok || math.IsNaN(dMin) {
					continue
				}
				upDelay := upAt.Sub(upSched)
				var best *theoCand
				bestErr := math.MaxFloat64
				for _, c := range cands {
					if c.upgraded {
						continue
					}
					schedDiffMin := c.at.Sub(upSched).Minutes()
					if schedDiffMin < minSchedMin || schedDiffMin > maxSchedMin {
						continue
					}
					errMin := math.Abs(schedDiffMin - estTravelMin)
					if errMin < bestErr {
						bestErr = errMin
						best = c
					}
				}
				if best == nil {
					continue
				}
				// Guard against cross-trip grafting: if the upstream bus's expected
				// scheduled slot at targetIdx is far from best.at or closer to an
				// already-live departure at targetIdx, do not graft onto the next trip.
				if bestErr > math.Max(15, estTravelMin*0.45) {
					continue
				}
				estTargetSched := upSched.Add(time.Duration(estTravelMin * float64(time.Minute)))
				ownedByLive := false
				for _, lt := range liveSchedTimes {
					if math.Abs(lt.Sub(estTargetSched).Minutes()) < bestErr && math.Abs(lt.Sub(estTargetSched).Minutes()) <= 20 {
						ownedByLive = true
						break
					}
				}
				if ownedByLive {
					continue
				}
				estAt := best.at.Add(upDelay)
				// Enforce monotonicity: a downstream stop cannot arrive earlier
				// than the upstream live bus plus minimum travel time.
				minTravel := time.Duration(math.Max(30, estTravelMin*60*0.4)) * time.Second
				if floorAt := upAt.Add(minTravel); estAt.Before(floorAt) {
					estAt = floorAt
				}
				left := math.Max(0, estAt.Sub(now).Seconds())
				propDelayMin := math.Round(estAt.Sub(best.at).Minutes())
				dStatus, dBadge := busDelayLabel(propDelayMin)
				best.obj.Set("departureTime", estAt.In(madrid).Format("15:04"))
				best.obj.Set("scheduledTime", best.at.In(madrid).Format("15:04"))
				best.obj.Set("aimedIso", isoString(best.at.UnixMilli()))
				best.obj.Set("expectedIso", isoString(estAt.UnixMilli()))
				best.obj.Set("minutesAway", math.Floor(left/60))
				best.obj.Set("delayMins", propDelayMin)
				best.obj.Set("delayMinutes", propDelayMin)
				best.obj.Set("delayStatus", dStatus)
				best.obj.Set("delayBadgeText", dBadge)
				best.obj.Set("delaySource", "upstream_propagated")
				best.obj.Set("isRealTime", false)
				best.obj.Set("isEstimated", true)
				best.obj.Set("isTheoretical", false)
				best.obj.Set("predictionAgeSec", math.Round(math.Max(0, age)))
				best.upgraded = true
			}
		}
	}
}

// movSampled reports whether the poller asks this stop.
func movSampled(s *movStatic, lineIDs []int, stopID int) bool {
	for _, sm := range movSamples(s, lineIDs) {
		if sm.StopID == stopID {
			return true
		}
	}
	return false
}

// movLegAllowed enforces Moventis SUBE_BAJA boarding/alighting restrictions in
// the journey planner: returns false when the board stop is alight-only (3) or
// the alight stop is board-only (2) on the matching Moventis route direction.
func movLegAllowed(lineCode string, boardLat, boardLon, alightLat, alightLon float64) bool {
	p := movLive.Load()
	if p == nil {
		return true
	}
	return movLegAllowedInSnapshot(p.snap.Load(), lineCode, boardLat, boardLon, alightLat, alightLon)
}

func movLegAllowedInSnapshot(snap *movSnapshot, lineCode string, boardLat, boardLon, alightLat, alightLon float64) bool {
	if snap == nil || snap.Static == nil {
		return true
	}
	want := ambNormLine(lineCode)
	if want == "" {
		return true
	}
	routes := snap.routesForNormLine(want)
	if len(routes) == 0 {
		return true
	}
	const (
		maxStopDistM  = 140.0
		maxStopLatDeg = 0.002 // ~222 m, conservatively wider than maxStopDistM
		maxStopLonDeg = 0.003 // ~244 m at 43°N, conservatively wider than maxStopDistM
	)
	for ri := range routes {
		rt := &routes[ri]
		bIdx, aIdx := -1, -1
		bBest, aBest := maxStopDistM, maxStopDistM
		for i := range rt.Stops {
			st := &rt.Stops[i]
			if math.Abs(boardLat-st.Lat) <= maxStopLatDeg && math.Abs(boardLon-st.Lon) <= maxStopLonDeg {
				if bd := distM(boardLat, boardLon, st.Lat, st.Lon); bd < bBest {
					bBest, bIdx = bd, i
				}
			}
			if math.Abs(alightLat-st.Lat) <= maxStopLatDeg && math.Abs(alightLon-st.Lon) <= maxStopLonDeg {
				if ad := distM(alightLat, alightLon, st.Lat, st.Lon); ad < aBest {
					aBest, aIdx = ad, i
				}
			}
		}
		if bIdx >= 0 && aIdx > bIdx {
			if rt.Stops[bIdx].SubeBaja == movSubeBajaAlightOnly {
				return false
			}
			if rt.Stops[aIdx].SubeBaja == movSubeBajaBoardOnly {
				return false
			}
			return true
		}
	}
	return true
}

// movTurnaroundHint returns an honest incoming-bus hint when a Moventis line's
// selected direction currently has 0 active buses but the opposite direction has
// a tracked bus approaching the terminus (within 45 min). Never marks the return
// trip as live, because Moventis does not publish block_id assignments.
func movTurnaroundHint(code, direction string, now time.Time) *Obj {
	if code == "" || direction == "" || direction == "both" {
		return nil
	}
	p := movLive.Load()
	if p == nil {
		return nil
	}
	snap := p.snap.Load()
	lineID, ok := movLineIDForCode(snap, code)
	if !ok || lineID == 0 || len(snap.Static.Routes[lineID]) < 2 {
		return nil
	}
	preds := movSnapshotPredsForLine(p, snap, lineID)
	vehicles := movVehiclesWithAMB(snap.Static, []int{lineID}, preds, now)
	return movTurnaroundHintFromVehicles(snap.Static, lineID, code, direction, vehicles, now)
}

// movTurnaroundHintFromVehicles selects the earliest opposite-direction bus
// approaching the terminus from precomputed vehicles for lineID.
func movTurnaroundHintFromVehicles(static *movStatic, lineID int, code, direction string, vehicles []any, now time.Time) *Obj {
	if static == nil || lineID == 0 || code == "" || direction == "" || direction == "both" {
		return nil
	}
	routes := static.Routes[lineID]
	if len(routes) < 2 {
		return nil
	}
	ordered := movOrderedRoutes(routes)
	speedKmh := movSpeedKmh[lineID]
	if speedKmh <= 0 {
		speedKmh = movDefaultSpeedKmh
	}
	var best *Obj
	bestEta := math.MaxFloat64
	for _, v := range vehicles {
		b, ok := v.(*Obj)
		if !ok || jsString(b.Get("lineCode")) != code {
			continue
		}
		dir := jsString(b.Get("directionId"))
		if dir == direction {
			return nil // selected direction already has an active bus
		}
		dirIdx, err := strconv.Atoi(dir)
		if err != nil || dirIdx < 0 || dirIdx >= len(ordered) {
			continue
		}
		rt := ordered[dirIdx]
		if len(rt.Stops) < 2 {
			continue
		}
		lat, lon := jsNumber(b.Get("lat")), jsNumber(b.Get("lon"))
		busKm, ok := movKmNear(rt, lat, lon)
		if !ok {
			continue
		}
		totalKm := rt.Stops[len(rt.Stops)-1].Km
		if totalKm <= 0 {
			continue
		}
		remKm := math.Max(0, totalKm-busKm)
		etaMin := remKm / speedKmh * 60
		if etaMin > 45 {
			continue
		}
		if etaMin < bestEta {
			bestEta = etaMin
			etaAt := now.Add(time.Duration(math.Round(etaMin)) * time.Minute)
			best = O(
				"vehicleId", b.Get("id"),
				"fromDirection", dir,
				"fromDestination", strOrNil(movTitle(rt.Dest)),
				"terminusName", strOrNil(cleanMovStopName(rt.Stops[len(rt.Stops)-1].Name)),
				"etaMinutes", math.Round(etaMin),
				"etaTime", etaAt.In(madrid).Format("15:04"),
				"etaUnixMs", float64(etaAt.UnixMilli()),
				"remainingKm", math.Round(remKm*10)/10,
				"isRealTime", truthy(b.Get("isRealTime")),
			)
		}
	}
	return best
}

// movAnnotateTurnaroundDelay flags the first theoretical departure in direction
// if an incoming bus on the opposite direction is projected to reach the
// terminus + stop later than the scheduled time (by 2..45 min). Keeps
// isTheoretical=true so we never misrepresent a turnaround estimate as live.
func movAnnotateTurnaroundDelay(lineID, stopNum int, routes []movRoute, direction string, deps []any, turnaround *Obj, now time.Time) {
	if turnaround == nil || direction == "" || direction == "both" || len(deps) == 0 {
		return
	}
	etaMs := jsNumber(turnaround.Get("etaUnixMs"))
	if !(etaMs > 0) {
		return
	}
	ordered := movOrderedRoutes(routes)
	dirIdx, err := strconv.Atoi(direction)
	if err != nil || dirIdx < 0 || dirIdx >= len(ordered) {
		return
	}
	rt := ordered[dirIdx]
	stopKm := -1.0
	for _, st := range rt.Stops {
		if st.ID == stopNum {
			stopKm = st.Km
			break
		}
	}
	if stopKm < 0 {
		return
	}
	speedKmh := movSpeedKmh[lineID]
	if speedKmh <= 0 {
		speedKmh = movDefaultSpeedKmh
	}
	const minTurnaroundDwell = 2 * time.Minute
	travelDur := time.Duration(stopKm/speedKmh*3600) * time.Second
	earliestAtStop := time.UnixMilli(int64(etaMs)).Add(minTurnaroundDwell + travelDur)

	for _, raw := range deps {
		o, ok := raw.(*Obj)
		if !ok || jsString(o.Get("direction")) != direction {
			continue
		}
		if truthy(o.Get("isRealTime")) {
			return // already has a real-time bus in this direction
		}
		if !truthy(o.Get("isTheoretical")) {
			continue
		}
		iso := jsString(o.Get("expectedIso"))
		if iso == "" {
			continue
		}
		schedAt, err := time.Parse(time.RFC3339Nano, iso)
		if err != nil {
			continue
		}
		lateMin := math.Round(earliestAtStop.Sub(schedAt).Minutes())
		if lateMin >= 2 && lateMin <= 45 {
			o.Set("turnaroundDelayMins", lateMin)
			turnaroundSource := "opposite_direction_estimated"
			if truthy(turnaround.Get("isRealTime")) {
				turnaroundSource = "opposite_direction_gps"
			}
			o.Set("turnaroundSource", turnaroundSource)
		}
		return
	}
}
