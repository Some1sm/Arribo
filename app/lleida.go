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
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	lleidaAttribution   = "Moventis Autobusos de Lleida · Previsions en temps real (font no oficial)"
	lleidaCacheTTL      = 60 * time.Second
	lleidaCacheMax      = 256
	lleidaHubPollStep   = 45 * time.Second
	lleidaObsMaxAge     = 7 * time.Minute
	lleidaCommercialKmh = 15.0
	lleidaDedupKm       = 0.45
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
	if interurban {
		napArrs, _, fetched := fetchMovNapStopTimes(ctx, stop.ID, movID, true, now)
		if !fetched || len(napArrs) == 0 {
			return nil
		}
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
		arrs, _, fetched = fetchLleidaStopTimes(ctx, stop.ID, movID, true, now)
		if !fetched || len(arrs) == 0 {
			return nil
		}
	}
	if len(arrs) == 0 {
		return nil
	}
	var matching []lleidaArrival
	hasLive := false
	for _, a := range arrs {
		if !strings.EqualFold(a.LineCode, lineCode) {
			continue
		}
		matching = append(matching, a)
		if a.RealTime {
			hasLive = true
		}
	}
	if len(matching) == 0 || (!hasLive && !interurban) {
		return nil
	}
	sort.Slice(matching, func(i, j int) bool { return matching[i].EtaSec < matching[j].EtaSec })
	var gtfsDeps []railDeparture
	if hasLive && !interurban {
		if tt, err := sharedRailTT.get(movLleidaAgencyID); err == nil && tt != nil {
			dirInt := -1
			if direction == "0" {
				dirInt = 0
			} else if direction == "1" {
				dirInt = 1
			}
			if list, calExpired, derr := tt.departuresWithStatus(ctx, lineCode, stop.ID, dirInt, now); derr == nil && !calExpired {
				gtfsDeps = list
			}
		}
	}
	deps := make([]any, 0, len(matching))
	for _, a := range matching {
		exp := now.Add(time.Duration(a.EtaSec) * time.Second)
		hhmm := exp.In(madrid).Format("15:04")
		minsAway := math.Floor(a.EtaSec / 60.0)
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
			"direction", strOrNil(direction),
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
