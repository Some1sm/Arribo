package main

// Autobusos de Lleida (Moventis, moventis_lleida, NAP 1579):
//   - Static GTFS (NAP 1579) provides all 14 urban routes (1..10, 16, 20, 70, N1),
//     shapes, stops (whose GTFS stop_id equals Moventis ID_PARADA), and timetables.
//   - Live second-precision stop predictions come from moventis.es
//     /api/json/GetTiemposParada/ca/{stopID}/{movLineID}/0, which returns ALL
//     Lleida lines serving that stop in a single response!
//   - Shares movLive's polite pacing/backoff when movPoller is active (respecting
//     moventis.es Crawl-delay: 10), and polls a minimal greedy set-cover of ~6-8
//     central Lleida hub stops (1 stop every 45 s) to estimate live bus positions
//     on both the homepage network map and single-line view, plus live stop
//     departures and in-memory /dades punctuality vs GTFS schedule (noHistory: true).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	lleidaAttribution   = "Moventis Autobusos de Lleida · Previsions en temps real (font no oficial)"
	lleidaCacheTTL      = 60 * time.Second
	lleidaCacheMax      = 256
	lleidaObsMaxAge     = 7 * time.Minute
	lleidaCommercialKmh = 15.0
	lleidaDedupKm       = 0.45
)

var (
	lleidaStartupDelay = 15 * time.Second
	lleidaHubPollStep  = 45 * time.Second
	lleidaNow          = time.Now
)

// lleidaMovLineID maps Lleida GTFS route_short_name -> Moventis ID_LINEA
// (from moventis.es/es/moventis/ca/lines, ID_ZONA=2, ID_SUBZONA=1), including
// the 4 Lleida interurban lines (120, 121, 122, 401).
var lleidaMovLineID = map[string]int{
	"1":   129,
	"2":   130,
	"3":   131,
	"4":   132,
	"5":   133,
	"6":   134,
	"7":   135,
	"8":   136,
	"9":   137,
	"10":  138,
	"16":  713,
	"20":  332,
	"70":  628,
	"N1":  717,
	"120": 178,
	"121": 177,
	"122": 180,
	"401": 181,
}

func isLleidaInterurbanCode(code string) bool {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "120", "121", "122", "401":
		return true
	default:
		return false
	}
}

var lleidaCodeByMovID = func() map[int]string {
	m := make(map[int]string, len(lleidaMovLineID))
	for code, id := range lleidaMovLineID {
		m[id] = code
	}
	return m
}()

type lleidaArrival struct {
	LineCode string
	Headsign string
	EtaSec   float64
	RealTime bool
}

type lleidaStopCacheEntry struct {
	at       time.Time
	arrivals []lleidaArrival
}

var lleidaStopCache = struct {
	mu               sync.Mutex
	entries          map[string]lleidaStopCacheEntry
	until            time.Time // fallback rate limiter when movLive is nil
	interactiveUntil time.Time
	throttledUntil   time.Time
}{entries: map[string]lleidaStopCacheEntry{}}

// parseLleidaStopTimes decodes Moventis GetTiemposParada JSON into per-line
// arrivals for Lleida urban lines, returning errMovThrottled on placeholder "A".
func parseLleidaStopTimes(body []byte) ([]lleidaArrival, error) {
	var rows []struct {
		IDLinea   any `json:"idLinea"`
		Trayectos any `json:"trayectos"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	var out []lleidaArrival
	throttled := false
	for _, r := range rows {
		if s, ok := r.IDLinea.(string); ok {
			if strings.EqualFold(strings.TrimSpace(s), "A") {
				throttled = true
				continue
			}
		}
		var movID int
		switch v := r.IDLinea.(type) {
		case float64:
			movID = int(v)
		case string:
			movID, _ = strconv.Atoi(strings.TrimSpace(v))
		}
		code, ok := lleidaCodeByMovID[movID]
		if !ok {
			continue
		}
		trMap, ok := r.Trayectos.(map[string]any)
		if !ok {
			continue
		}
		for headsign, rawList := range trMap {
			list, ok := rawList.([]any)
			if !ok {
				continue
			}
			for _, item := range list {
				obj, ok := item.(map[string]any)
				if !ok {
					continue
				}
				minStr, _ := obj["minutos"].(string)
				realStr, _ := obj["real"].(string)
				if strings.EqualFold(strings.TrimSpace(minStr), "A") || strings.EqualFold(strings.TrimSpace(realStr), "A") {
					throttled = true
					continue
				}
				etaSec, ok := parseMovDuration(minStr)
				if !ok || etaSec < 0 || etaSec > 7200 {
					continue
				}
				out = append(out, lleidaArrival{
					LineCode: code,
					Headsign: strings.TrimSpace(headsign),
					EtaSec:   etaSec,
					RealTime: strings.EqualFold(strings.TrimSpace(realStr), "S"),
				})
			}
		}
	}
	if throttled && len(out) == 0 {
		return nil, errMovThrottled
	}
	return out, nil
}

// parseMovDuration parses Moventis Spanish/Catalan ETA strings like
// "19 min 54 s", "01 h 00 min 54 s", "54 s", "Imminent" -> seconds.
func parseMovDuration(s string) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0, false
	}
	if strings.Contains(s, "imminent") || strings.Contains(s, "inminent") || s == "ara" || s == "< 1 min" {
		return 0, true
	}
	fields := strings.Fields(s)
	var total float64
	matched := false
	for i := 0; i < len(fields); i++ {
		n, err := strconv.Atoi(fields[i])
		if err != nil {
			continue
		}
		if i+1 < len(fields) {
			unit := fields[i+1]
			switch {
			case strings.HasPrefix(unit, "h"):
				total += float64(n * 3600)
				matched = true
				i++
			case strings.HasPrefix(unit, "min"):
				total += float64(n * 60)
				matched = true
				i++
			case unit == "s" || strings.HasPrefix(unit, "seg"):
				total += float64(n)
				matched = true
				i++
			}
		}
	}
	return total, matched
}

func fetchLleidaStopTimes(ctx context.Context, stopID string, movLineID int, interactive bool, now time.Time) ([]lleidaArrival, time.Time, bool) {
	if stopID == "" || movLineID <= 0 {
		return nil, time.Time{}, false
	}
	if arr, at, hit := func() ([]lleidaArrival, time.Time, bool) {
		lleidaStopCache.mu.Lock()
		defer lleidaStopCache.mu.Unlock()
		if e, ok := lleidaStopCache.entries[stopID]; ok && now.Sub(e.at) <= lleidaCacheTTL {
			return e.arrivals, e.at, true
		}
		return nil, time.Time{}, false
	}(); hit {
		return arr, at, true
	}

	path := fmt.Sprintf("/api/json/GetTiemposParada/ca/%s/%d/0", stopID, movLineID)
	var body []byte
	var err error
	if p := movLive.Load(); p != nil {
		if interactive {
			body, err = p.getInteractive(ctx, path)
		} else {
			body, err = p.get(ctx, path)
		}
		if err != nil {
			return nil, time.Time{}, false
		}
	} else {
		backoffKey := "lleida:" + upstreamHostKey(movBase)
		if upstreamGuard.inCooldown(backoffKey) {
			return nil, time.Time{}, false
		}
		var (
			wait          time.Duration
			blocked       bool
			slotPtr       *time.Time
			prevSlot      time.Time
			reservedUntil time.Time
		)
		func() {
			lleidaStopCache.mu.Lock()
			defer lleidaStopCache.mu.Unlock()
			nowWall := time.Now()
			if ctx.Err() != nil || nowWall.Before(lleidaStopCache.throttledUntil) {
				blocked = true
				return
			}
			slotPtr = &lleidaStopCache.until
			gap := movMinGap
			if interactive {
				slotPtr = &lleidaStopCache.interactiveUntil
				gap = movInteractiveGap
			}
			slot := *slotPtr
			if nowWall.After(slot) {
				slot = nowWall
			}
			wait = slot.Sub(nowWall)
			if deadline, ok := ctx.Deadline(); ok && (slot.After(deadline) || (wait > 0 && !slot.Before(deadline))) {
				blocked = true
				return
			}
			prevSlot = *slotPtr
			reservedUntil = slot.Add(gap)
			*slotPtr = reservedUntil
		}()
		if blocked {
			return nil, time.Time{}, false
		}
		if wait > 0 {
			if !sleepWithContext(ctx, wait) {
				lleidaStopCache.mu.Lock()
				if *slotPtr == reservedUntil {
					*slotPtr = prevSlot
				}
				lleidaStopCache.mu.Unlock()
				return nil, time.Time{}, false
			}
		}
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, movBase+path, nil)
		if rerr != nil {
			return nil, time.Time{}, false
		}
		req.Header.Set("User-Agent", movUserAgent)
		req.Header.Set("Accept", "application/json")
		resp, derr := movHTTP.Do(req)
		if derr != nil {
			return nil, time.Time{}, false
		}
		defer resp.Body.Close()
		if isRetryableHTTPStatus(resp.StatusCode) {
			wait := upstreamGuard.recordFailure(backoffKey, resp.StatusCode, resp.Header.Get("Retry-After"), upstreamBackoffConfig{
				Base: movBackoffMin,
				Min:  movBackoffMin / 2,
				Max:  movBackoffMax,
			})
			func() {
				lleidaStopCache.mu.Lock()
				defer lleidaStopCache.mu.Unlock()
				until := time.Now().Add(wait)
				if until.After(lleidaStopCache.until) {
					lleidaStopCache.until = until
				}
				if until.After(lleidaStopCache.throttledUntil) {
					lleidaStopCache.throttledUntil = until
				}
			}()
			movLiveBackoff(wait)
			return nil, time.Time{}, false
		}
		if resp.StatusCode != http.StatusOK {
			return nil, time.Time{}, false
		}
		upstreamGuard.recordSuccess(backoffKey)
		body, err = io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err != nil {
			return nil, time.Time{}, false
		}
	}

	arr, err := parseLleidaStopTimes(body)
	if err != nil {
		if err == errMovThrottled {
			if p := movLive.Load(); p != nil {
				p.throttled()
			} else {
				func() {
					lleidaStopCache.mu.Lock()
					defer lleidaStopCache.mu.Unlock()
					until := time.Now().Add(movBackoffMin)
					if until.After(lleidaStopCache.until) {
						lleidaStopCache.until = until
					}
					if until.After(lleidaStopCache.throttledUntil) {
						lleidaStopCache.throttledUntil = until
					}
				}()
			}
		}
		return nil, time.Time{}, false
	}
	func() {
		lleidaStopCache.mu.Lock()
		defer lleidaStopCache.mu.Unlock()
		if len(lleidaStopCache.entries) >= lleidaCacheMax {
			for k, v := range lleidaStopCache.entries {
				if now.Sub(v.at) > lleidaCacheTTL {
					delete(lleidaStopCache.entries, k)
				}
			}
			for len(lleidaStopCache.entries) >= lleidaCacheMax {
				var oldestKey string
				var oldestAt time.Time
				first := true
				for k, v := range lleidaStopCache.entries {
					if first || v.at.Before(oldestAt) {
						oldestKey, oldestAt, first = k, v.at, false
					}
				}
				if first {
					break
				}
				delete(lleidaStopCache.entries, oldestKey)
			}
		}
		lleidaStopCache.entries[stopID] = lleidaStopCacheEntry{at: now, arrivals: arr}
	}()
	return arr, now, true
}

func recordScheduleLiveDelay(ctx context.Context, agencyID, lineCode, stopID, stopName string, dir int, expected, now time.Time) {
	if agencyID == "" || lineCode == "" || stopID == "" {
		return
	}
	tt, err := sharedRailTT.get(agencyID)
	if err != nil || tt == nil {
		return
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	deps, calExpired, err := tt.departuresWithStatus(qctx, lineCode, stopID, dir, now)
	if err != nil || calExpired || len(deps) == 0 {
		return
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
	// Cap match tolerance at half the local headway so frequent lines never
	// attribute a bus to the previous or next scheduled trip.
	if len(deps) >= 2 {
		headway := int64(20 * 60)
		if bestIdx > 0 {
			if h := deps[bestIdx].DepartUnix - deps[bestIdx-1].DepartUnix; h > 0 && h < headway {
				headway = h
			}
		}
		if bestIdx+1 < len(deps) {
			if h := deps[bestIdx+1].DepartUnix - deps[bestIdx].DepartUnix; h > 0 && h < headway {
				headway = h
			}
		}
		if bestAbs > headway/2+90 {
			return
		}
	}
	delaySec := int32(expUnix - deps[bestIdx].DepartUnix)
	tripKey := fmt.Sprintf("%s\x00%d\x00%s", lineCode, deps[bestIdx].DepartUnix, stopID)
	liveDelaysLive.record(agencyID, lineCode, stopName, tripKey, delaySec, now)
}

// lleidaLiveDepartures returns live Moventis predictions for a Lleida stop;
// returns nil so the caller falls back to the GTFS timetable when unavailable.
func lleidaLiveDepartures(ctx context.Context, stop rtLineStop, lineCode, direction string, now time.Time) *Obj {
	interurban := isLleidaInterurbanCode(lineCode)
	if interurban {
		if os.Getenv("ARRIBO_MOVENTIS_VALLES") != "1" && os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
			return nil
		}
	} else if os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
		return nil
	}
	movID, ok := lleidaMovLineID[strings.ToUpper(strings.TrimSpace(lineCode))]
	if !ok || stop.ID == "" {
		return nil
	}
	var arrs []lleidaArrival
	var fetchedAt time.Time
	if interurban {
		napArrs, at, fetched := fetchMovNapStopTimes(ctx, stop.ID, movID, true, now)
		if !fetched || len(napArrs) == 0 {
			return nil
		}
		fetchedAt = at
		for _, a := range napArrs {
			if code, ok := lleidaCodeByMovID[a.MovLineID]; ok {
				arrs = append(arrs, lleidaArrival{
					LineCode: code,
					Headsign: a.Headsign,
					EtaSec:   a.EtaSec,
					RealTime: a.RealTime,
				})
			}
		}
	} else {
		var fetched bool
		arrs, fetchedAt, fetched = fetchLleidaStopTimes(ctx, stop.ID, movID, true, now)
		if !fetched || len(arrs) == 0 {
			return nil
		}
	}
	if len(arrs) == 0 {
		return nil
	}
	if fetchedAt.IsZero() {
		fetchedAt = now
	}
	var prof *rtLineProfile
	if v, ok := rtCatalog.Load(movLleidaAgencyID); ok {
		prof = rtLookupProfile(v.(*rtCatalogOp), lineCode)
	}
	hasProfile := prof != nil && len(prof.Directions) > 0
	specificDir := direction != "" && direction != "both"
	reqDir, reqDirErr := strconv.Atoi(direction)
	reqDirValid := specificDir && reqDirErr == nil
	var dropOnlyDirs map[int]bool
	var hasBoardingDir bool
	if !specificDir && hasProfile {
		dropOnlyDirs, hasBoardingDir = rtDropOnlyDirs(prof, stop.ID)
	}
	type matchedArrival struct {
		arr    lleidaArrival
		dir    int
		dirStr string
	}
	var matching []matchedArrival
	hasLive := false
	for _, a := range arrs {
		if !strings.EqualFold(a.LineCode, lineCode) {
			continue
		}
		exp := fetchedAt.Add(time.Duration(a.EtaSec) * time.Second)
		if exp.Sub(now).Seconds() < estimatedBusElapsedGraceSec {
			continue
		}
		dirInt := -1
		dirStr := direction
		if hasProfile {
			resolvedDir, resolved := resolveMovDirection(prof, stop.ID, a.Headsign)
			if !resolved {
				continue
			}
			if specificDir {
				if reqDirValid && resolvedDir != reqDir {
					continue
				}
			} else if hasBoardingDir && dropOnlyDirs[resolvedDir] {
				continue
			}
			dirInt = resolvedDir
			dirStr = strconv.Itoa(resolvedDir)
		} else if reqDirValid {
			dirInt = reqDir
		}
		matching = append(matching, matchedArrival{arr: a, dir: dirInt, dirStr: dirStr})
		if a.RealTime {
			hasLive = true
		}
	}
	if len(matching) == 0 || (!hasLive && !interurban) {
		return nil
	}
	sort.Slice(matching, func(i, j int) bool { return matching[i].arr.EtaSec < matching[j].arr.EtaSec })
	gtfsDepsByDir := map[int][]railDeparture{}
	if hasLive && !interurban {
		if tt, err := sharedRailTT.get(movLleidaAgencyID); err == nil && tt != nil {
			loaded := map[int]bool{}
			for _, m := range matching {
				if !m.arr.RealTime || loaded[m.dir] {
					continue
				}
				loaded[m.dir] = true
				if list, calExpired, derr := tt.departuresWithStatus(ctx, lineCode, stop.ID, m.dir, now); derr == nil && !calExpired {
					gtfsDepsByDir[m.dir] = list
				}
			}
		}
	}
	deps := make([]any, 0, len(matching))
	for _, m := range matching {
		a := m.arr
		gtfsDeps := gtfsDepsByDir[m.dir]
		exp := fetchedAt.Add(time.Duration(a.EtaSec) * time.Second)
		remSec := exp.Sub(now).Seconds()
		if remSec < 0 {
			remSec = 0
		}
		hhmm := exp.In(madrid).Format("15:04")
		minsAway := math.Floor(remSec / 60.0)
		var schedTime any = hhmm
		var aimedIso any = isoString(exp.UnixMilli())
		var delayMins any
		status, badge := "scheduled", "Horari"
		var src any = nil
		if a.RealTime {
			status, badge, src = "live", "Temps real", "moventis_lleida_unofficial"
			bestIdx := -1
			bestDiff := int64(25 * 60)
			for i, d := range gtfsDeps {
				diff := exp.Unix() - d.DepartUnix
				absDiff := diff
				if absDiff < 0 {
					absDiff = -absDiff
				}
				if diff >= -5*60 && diff <= 25*60 && absDiff < bestDiff {
					bestDiff = absDiff
					bestIdx = i
				}
			}
			if bestIdx >= 0 {
				schedAt := time.Unix(gtfsDeps[bestIdx].DepartUnix, 0)
				dMin := math.Round(exp.Sub(schedAt).Minutes())
				schedTime = schedAt.In(madrid).Format("15:04")
				aimedIso = isoString(schedAt.UnixMilli())
				delayMins = dMin
				status, badge = busDelayLabel(dMin)
				src = "timetable"
			}
		}
		deps = append(deps, O(
			"tripId", nil,
			"vehicleId", nil,
			"destination", strOrNil(a.Headsign),
			"direction", strOrNil(m.dirStr),
			"departureTime", hhmm,
			"scheduledTime", schedTime,
			"aimedIso", aimedIso,
			"expectedIso", isoString(exp.UnixMilli()),
			"minutesAway", minsAway,
			"delayMins", delayMins,
			"delayMinutes", delayMins,
			"delayStatus", status,
			"delayBadgeText", badge,
			"delaySource", src,
			"delayDiscarded", false,
			"isRealTime", a.RealTime,
			"isEstimated", false,
			"isTheoretical", !a.RealTime,
			"isCancelled", false,
			"unofficial", true,
			"platform", nil,
			"platformSource", nil,
			"platformChanged", false,
			"scheduledPlatform", nil,
		))
	}
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", movLleidaAgencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", "moventis_lleida_unofficial",
		"unofficial", true,
		"attribution", lleidaAttribution,
	)
}

// lleidaHubObs stores one stop's most recent Moventis GetTiemposParada snapshot.
type lleidaHubObs struct {
	stopID   string
	at       time.Time
	arrivals []lleidaArrival
}

type lleidaFleetSnap struct {
	at       time.Time
	vehicles []estimatedBusRecord
}

var (
	lleidaFleetLive atomic.Pointer[lleidaFleetSnap]
	lleidaObsState  = struct {
		mu    sync.Mutex
		byStp map[string]lleidaHubObs
	}{byStp: map[string]lleidaHubObs{}}
)

// lleidaEstimateLineBusRecords back-projects live ("real":"S") Moventis Lleida
// stop ETAs onto each direction's GTFS stops and returns read-time ageable
// records anchored to each stop's observation timestamp.
func lleidaEstimateLineBusRecords(route rtRoute, prof *rtLineProfile, direction string, obs map[string]lleidaHubObs, now time.Time) []estimatedBusRecord {
	if prof == nil || len(prof.Directions) == 0 || len(obs) == 0 {
		return nil
	}
	ref := movLleidaAgencyID + ":" + route.Code
	color := route.Color
	if color == "" {
		color = "#007a5a"
	}
	textColor := route.TextColor
	if textColor == "" {
		textColor = "#FFFFFF"
	}

	type cand struct {
		dir        *rtLineDirection
		stopIdx    int
		obsAt      time.Time
		baseEtaSec float64
		etaSec     float64
		ageSec     float64
		busKm      float64
	}
	var out []estimatedBusRecord
	for di := range prof.Directions {
		d := &prof.Directions[di]
		dirStr := strconv.Itoa(d.DirectionID)
		if direction != "both" && direction != "" && dirStr != direction {
			continue
		}
		if len(d.Stops) == 0 {
			continue
		}
		cum := tmbCumKm(d.Stops)
		var cands []cand
		for si, st := range d.Stops {
			o, ok := obs[st.ID]
			if !ok {
				continue
			}
			ageSec := now.Sub(o.at).Seconds()
			if ageSec < 0 || ageSec > lleidaObsMaxAge.Seconds() {
				continue
			}
			for _, a := range o.arrivals {
				if !a.RealTime || !strings.EqualFold(a.LineCode, route.Code) {
					continue
				}
				resolvedDir, resolved := resolveMovDirection(prof, st.ID, a.Headsign)
				if !resolved || resolvedDir != d.DirectionID {
					continue
				}
				remSec := a.EtaSec - ageSec
				if remSec < estimatedBusElapsedGraceSec || remSec > 30*60 {
					continue
				}
				if remSec < 0 {
					remSec = 0
				}
				backKm := (remSec / 3600.0) * lleidaCommercialKmh
				busKm := cum[si] - backKm
				if busKm < 0 {
					busKm = 0
				}
				cands = append(cands, cand{
					dir:        d,
					stopIdx:    si,
					obsAt:      o.at,
					baseEtaSec: a.EtaSec,
					etaSec:     remSec,
					ageSec:     ageSec,
					busKm:      busKm,
				})
			}
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].etaSec < cands[j].etaSec })
		var kept []cand
		for _, c := range cands {
			dup := false
			for _, k := range kept {
				if math.Abs(c.busKm-k.busKm) <= lleidaDedupKm {
					dup = true
					break
				}
			}
			if !dup {
				kept = append(kept, c)
			}
		}
		for idx, c := range kept {
			lat, lon, brg, nextIdx := tmbInterpolateStops(d.Stops, cum, c.busKm)
			status := "IN_TRANSIT_TO"
			if c.etaSec <= 25 {
				status = "STOPPED_AT"
				nextIdx = c.stopIdx
				lat = d.Stops[c.stopIdx].Lat
				lon = d.Stops[c.stopIdx].Lon
			}
			nextStop := d.Stops[nextIdx]
			vid := fmt.Sprintf("EST_%s_%d", dirStr, idx+1)
			obj := O(
				"id", "LLEIDA_BUS_"+route.Code+"_"+vid,
				"agencyId", movLleidaAgencyID,
				"agency", "Moventis Lleida",
				"mode", "bus",
				"vehicleId", vid,
				"vehicleRef", vid,
				"label", route.Code+"-"+vid,
				"lineId", ref,
				"lineCode", route.Code,
				"lineRef", ref,
				"lineName", strOrNil(route.Name),
				"color", color,
				"textColor", textColor,
				"direction", dirStr,
				"directionId", dirStr,
				"destination", strOrNil(d.Headsign),
				"lat", jsRound(lat*1e6)/1e6, "lon", jsRound(lon*1e6)/1e6,
				"latitude", jsRound(lat*1e6)/1e6, "longitude", jsRound(lon*1e6)/1e6,
				"bearing", jsRound(brg),
				"stopId", strOrNil(nextStop.ID),
				"stopName", strOrNil(nextStop.Name),
				"toStop", strOrNil(nextStop.Name),
				"nextStopEtaSec", jsRound(c.etaSec),
				"currentStatus", status,
				"isEstimated", true,
				"isRealTime", false,
				"isTheoretical", false,
				"isGhostVehicle", false,
				"unofficial", true,
				"positionSource", "moventis_lleida_predictions",
				"predictionAgeSec", jsRound(c.ageSec),
				"delayMins", nil,
				"stale", false,
				"attribution", lleidaAttribution,
			)
			out = append(out, newEstimatedBusRecord(obj, c.obsAt, c.baseEtaSec, true, lleidaObsMaxAge))
		}
	}
	return out
}

// lleidaEstimateLineBuses back-projects live ("real":"S") Moventis Lleida stop
// ETAs onto each direction's GTFS stops (advancing by elapsed observation age)
// and deduplicates nearby estimates within lleidaDedupKm.
func lleidaEstimateLineBuses(route rtRoute, prof *rtLineProfile, direction string, obs map[string]lleidaHubObs, now time.Time) []*Obj {
	records := lleidaEstimateLineBusRecords(route, prof, direction, obs, now)
	if len(records) == 0 {
		return nil
	}
	out := make([]*Obj, 0, len(records))
	for i := range records {
		if o := records[i].toJSON(now); o != nil {
			out = append(out, o)
		}
	}
	return out
}

type lleidaHubStop struct {
	stopID    string
	stopName  string
	movLineID int
}

// lleidaPickHubStops chooses a minimal greedy set-cover of central Lleida
// stops that together serve every known Lleida line (typically 5-7 stops).
func lleidaPickHubStops(op *rtCatalogOp) []lleidaHubStop {
	if op == nil || op.Profiles == nil {
		return nil
	}
	stopLines := map[string]map[string]bool{}
	stopNames := map[string]string{}
	stopAnyMovID := map[string]int{}
	uncovered := map[string]bool{}
	for _, r := range op.Lines {
		code := strings.ToUpper(strings.TrimSpace(r.Code))
		if isLleidaInterurbanCode(code) {
			continue
		}
		movID, ok := lleidaMovLineID[code]
		if !ok {
			continue
		}
		prof := op.Profiles[r.Code]
		if prof == nil {
			continue
		}
		uncovered[code] = true
		for _, d := range prof.Directions {
			// Prefer middle-of-route stops (not terminals) so approaching buses have positive ETAs.
			start, end := 1, len(d.Stops)-1
			if end <= start {
				start, end = 0, len(d.Stops)
			}
			for i := start; i < end; i++ {
				st := d.Stops[i]
				if st.ID == "" {
					continue
				}
				if stopLines[st.ID] == nil {
					stopLines[st.ID] = map[string]bool{}
				}
				stopLines[st.ID][code] = true
				if stopNames[st.ID] == "" {
					stopNames[st.ID] = st.Name
				}
				if stopAnyMovID[st.ID] == 0 {
					stopAnyMovID[st.ID] = movID
				}
			}
		}
	}
	var hubs []lleidaHubStop
	for len(uncovered) > 0 && len(hubs) < 10 {
		bestStop := ""
		bestGain := 0
		for sid, lines := range stopLines {
			gain := 0
			for code := range lines {
				if uncovered[code] {
					gain++
				}
			}
			if gain > bestGain || (gain == bestGain && gain > 0 && sid < bestStop) {
				bestGain = gain
				bestStop = sid
			}
		}
		if bestStop == "" || bestGain == 0 {
			break
		}
		hubs = append(hubs, lleidaHubStop{
			stopID:    bestStop,
			stopName:  stopNames[bestStop],
			movLineID: stopAnyMovID[bestStop],
		})
		for code := range stopLines[bestStop] {
			delete(uncovered, code)
		}
	}
	return hubs
}

func startLleidaPoller() (stop func()) {
	if os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			return
		case <-time.After(lleidaStartupDelay):
		}
		var hubs []lleidaHubStop
		idx := 0
		errStreak := 0
		var lastErrLog time.Time
		for {
			if recoverRun("Lleida", func() {
				v, ok := rtCatalog.Load(movLleidaAgencyID)
				if ok {
					op := v.(*rtCatalogOp)
					if len(hubs) == 0 {
						hubs = lleidaPickHubStops(op)
					}
					if len(hubs) > 0 {
						hub := hubs[idx%len(hubs)]
						idx++
						pctx, pcancel := context.WithTimeout(ctx, 20*time.Second)
						defer pcancel()
						arrs, at, fetched := fetchLleidaStopTimes(pctx, hub.stopID, hub.movLineID, false, lleidaNow())
						if fetched {
							now := lleidaNow()
							var obsCopy map[string]lleidaHubObs
							func() {
								lleidaObsState.mu.Lock()
								defer lleidaObsState.mu.Unlock()
								lleidaObsState.byStp[hub.stopID] = lleidaHubObs{stopID: hub.stopID, at: at, arrivals: arrs}
								for k, o := range lleidaObsState.byStp {
									if now.Sub(o.at) > lleidaObsMaxAge {
										delete(lleidaObsState.byStp, k)
									}
								}
								obsCopy = make(map[string]lleidaHubObs, len(lleidaObsState.byStp))
								for k, o := range lleidaObsState.byStp {
									obsCopy[k] = o
								}
							}()

							// Record live vs GTFS timetable delays into /dades (in-memory only).
							type lineDirKey struct {
								code string
								dir  int
							}
							scored := map[lineDirKey]bool{}
							for _, a := range arrs {
								if !a.RealTime {
									continue
								}
								prof := rtLookupProfile(op, a.LineCode)
								dir, resolved := resolveMovDirection(prof, hub.stopID, a.Headsign)
								if !resolved || dir < 0 {
									continue
								}
								key := lineDirKey{code: a.LineCode, dir: dir}
								if scored[key] {
									continue
								}
								scored[key] = true
								recordScheduleLiveDelay(pctx, movLleidaAgencyID, a.LineCode, hub.stopID, hub.stopName, dir, at.Add(time.Duration(a.EtaSec)*time.Second), now)
							}

							// Rebuild estimated fleet across all Lleida lines.
							var vehicles []estimatedBusRecord
							for _, r := range op.Lines {
								if prof := op.Profiles[r.Code]; prof != nil {
									vehicles = append(vehicles, lleidaEstimateLineBusRecords(r, prof, "both", obsCopy, now)...)
								}
							}
							lleidaFleetLive.Store(&lleidaFleetSnap{at: now, vehicles: vehicles})
							errStreak = 0
						} else {
							errStreak++
							now := time.Now()
							if errStreak >= 3 && now.Sub(lastErrLog) >= 2*time.Minute {
								lastErrLog = now
								log.Printf("[Lleida] %d consecutive failed hub polls (latest: stop %s)", errStreak, hub.stopID)
							}
						}
					}
				}
			}) {
				errStreak++
			}
			wait := lleidaHubPollStep
			if errStreak > 0 {
				shift := errStreak
				if shift > 3 {
					shift = 3
				}
				wait = lleidaHubPollStep * time.Duration(1<<shift)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	log.Printf("[Lleida] background hub poller started (ARRIBO_MOVENTIS_ALL=1)")
	return func() {
		cancel()
		<-done
		lleidaFleetLive.Store(nil)
	}
}

// lleidaAllVehicles returns the latest estimated Autobusos de Lleida vehicles
// for /api/moventis?bbox=... on the homepage network map.
func lleidaAllVehicles(now time.Time, box *trainBox) []any {
	snap := lleidaFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > lleidaObsMaxAge {
		return nil
	}
	return materializeEstimatedBusRecords(snap.vehicles, now, box)
}

// lleidaVehicleCounts counts active Autobusos de Lleida vehicles directly from
// the atomic snapshot without allocating an intermediate []any slice.
func lleidaVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	snap := lleidaFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > lleidaObsMaxAge {
		return feedVehicleCounts{}
	}
	return countEstimatedBusRecords(snap.vehicles, now, box)
}

// lleidaIngestExternalHubObs records a Lleida interurban hub observation
// polled by startMovNapLivePoller into lleidaObsState and refreshes
// lleidaFleetLive so interurban buses appear on the map without duplication.
func lleidaIngestExternalHubObs(stopID string, at time.Time, arrs []movNapArrival, now time.Time) {
	if stopID == "" {
		return
	}
	converted := make([]lleidaArrival, 0, len(arrs))
	for _, a := range arrs {
		if code, ok := lleidaCodeByMovID[a.MovLineID]; ok {
			converted = append(converted, lleidaArrival{
				LineCode: code,
				Headsign: a.Headsign,
				EtaSec:   a.EtaSec,
				RealTime: a.RealTime,
			})
		}
	}
	var obsCopy map[string]lleidaHubObs
	func() {
		lleidaObsState.mu.Lock()
		defer lleidaObsState.mu.Unlock()
		lleidaObsState.byStp[stopID] = lleidaHubObs{stopID: stopID, at: at, arrivals: converted}
		for k, o := range lleidaObsState.byStp {
			if now.Sub(o.at) > lleidaObsMaxAge {
				delete(lleidaObsState.byStp, k)
			}
		}
		obsCopy = make(map[string]lleidaHubObs, len(lleidaObsState.byStp))
		for k, o := range lleidaObsState.byStp {
			obsCopy[k] = o
		}
	}()

	if v, ok := rtCatalog.Load(movLleidaAgencyID); ok {
		op := v.(*rtCatalogOp)
		var vehicles []estimatedBusRecord
		for _, r := range op.Lines {
			if prof := op.Profiles[r.Code]; prof != nil {
				vehicles = append(vehicles, lleidaEstimateLineBusRecords(r, prof, "both", obsCopy, now)...)
			}
		}
		lleidaFleetLive.Store(&lleidaFleetSnap{at: now, vehicles: vehicles})
	}
}

// lleidaBusLineBuses returns estimated bus positions for a single opened Lleida
// line, reusing hub observations and fetching 1-2 mid-route stops interactively
// if the line has no recent observation yet.
func lleidaBusLineBuses(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) []any {
	interurban := isLleidaInterurbanCode(code)
	if interurban {
		if os.Getenv("ARRIBO_MOVENTIS_VALLES") != "1" && os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
			return []any{}
		}
	} else if os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
		return []any{}
	}
	if op == nil || op.Profiles == nil {
		return []any{}
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 {
		return []any{}
	}
	var route rtRoute
	for _, r := range op.Lines {
		if strings.EqualFold(r.Code, code) {
			route = r
			break
		}
	}
	if route.Code == "" {
		route.Code = code
	}

	var obsCopy map[string]lleidaHubObs
	func() {
		lleidaObsState.mu.Lock()
		defer lleidaObsState.mu.Unlock()
		obsCopy = make(map[string]lleidaHubObs, len(lleidaObsState.byStp))
		for k, o := range lleidaObsState.byStp {
			if now.Sub(o.at) <= lleidaObsMaxAge {
				obsCopy[k] = o
			}
		}
	}()

	objs := lleidaEstimateLineBuses(route, prof, direction, obsCopy, now)
	if len(objs) == 0 {
		if movID, ok := lleidaMovLineID[strings.ToUpper(strings.TrimSpace(code))]; ok {
			var stopIDs []string
			seenStop := map[string]bool{}
			for di := range prof.Directions {
				d := &prof.Directions[di]
				dirStr := strconv.Itoa(d.DirectionID)
				if direction != "both" && direction != "" && dirStr != direction {
					continue
				}
				if len(d.Stops) == 0 {
					continue
				}
				mid := d.Stops[len(d.Stops)/2]
				if mid.ID == "" || seenStop[mid.ID] {
					continue
				}
				seenStop[mid.ID] = true
				stopIDs = append(stopIDs, mid.ID)
			}
			if len(stopIDs) > 0 {
				var (
					fmu     sync.Mutex
					wg      sync.WaitGroup
					fetched []lleidaHubObs
				)
				sem := make(chan struct{}, 4)
				for _, sid := range stopIDs {
					wg.Add(1)
					go func(stopID string) {
						defer wg.Done()
						recoverRun("Lleida:busLineBuses", func() {
							select {
							case sem <- struct{}{}:
								defer func() { <-sem }()
							case <-ctx.Done():
								return
							}
							arrs, at, ok := fetchLleidaStopTimes(ctx, stopID, movID, true, now)
							if !ok {
								return
							}
							fmu.Lock()
							fetched = append(fetched, lleidaHubObs{stopID: stopID, at: at, arrivals: arrs})
							fmu.Unlock()
						})
					}(sid)
				}
				wg.Wait()
				if len(fetched) > 0 {
					lleidaObsState.mu.Lock()
					for _, o := range fetched {
						obsCopy[o.stopID] = o
						lleidaObsState.byStp[o.stopID] = o
					}
					lleidaObsState.mu.Unlock()
					objs = lleidaEstimateLineBuses(route, prof, direction, obsCopy, now)
				}
			}
		}
	}
	out := make([]any, len(objs))
	for i, o := range objs {
		out[i] = o
	}
	return out
}
