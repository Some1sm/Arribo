package main

// Live Moventis stop-prediction polling and position estimation for the
// additional Moventis Catalonia NAP networks (ARRIBO_MOVENTIS_ALL=1):
//   - moventis_sarfa (NAP 1576): 27 Girona / Costa Brava routes
//   - moventis_costa (NAP 1577): 10 Blanes, Lloret, Tossa, Malgrat, Palafolls routes
//   - moventis_tcc   (NAP 1580):  7 Sitges, Sant Sadurní d'Anoia, Garraf routes
//
// In all three NAP GTFS feeds, route_id equals Moventis ID_LINEA and stop_id
// equals Moventis ID_PARADA, so we derive the line maps straight from rtCatalog
// and poll /api/json/GetTiemposParada/ca/{stopID}/{movLineID}/0 through the
// shared movLive polite rate-limiter (respecting Crawl-delay: 10 and adaptive
// backoff). Bus positions are estimated from live ("real":"S") predictions
// (noHistory: true) and surfaced on both the Catalonia map (/api/moventis) and
// single-line / stop-departure views, plus in-memory /dades punctuality.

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

type movNapLiveCfg struct {
	agencyID      string
	agencyName    string
	idPrefix      string
	attribution   string
	sourceTag     string
	commercialKmh float64
	dedupKm       float64
	obsMaxAge     time.Duration
	maxEtaSec     float64
	maxHubs       int
	defaultColor  string
}

const (
	movSarfaAttribution  = "Moventis Sarfa · Previsions en temps real (font no oficial)"
	movCostaAttribution  = "Moventis Costa · Previsions en temps real (font no oficial)"
	movTccAttribution    = "Moventis TCC · Previsions en temps real (font no oficial)"
	movSarbusAttribution = "Moventis Sarbus (Vallès Occidental i Sant Cugat) · Previsions en temps real (font no oficial)"

	movNapCacheTTL = 60 * time.Second
	movNapCacheMax = 512
)

// Package-level timer and clock seams for offline tests (production defaults unchanged).
var (
	movNapStartupDelay = 25 * time.Second
	movNapHubPollStep  = 40 * time.Second
	movNapNow          = time.Now
)

var movNapLiveCfgs = map[string]movNapLiveCfg{
	movSarfaAgencyID: {
		agencyID:      movSarfaAgencyID,
		agencyName:    "Moventis Sarfa",
		idPrefix:      "SARFA_BUS_",
		attribution:   movSarfaAttribution,
		sourceTag:     "moventis_sarfa_predictions",
		commercialKmh: 42.0,
		dedupKm:       1.2,
		obsMaxAge:     18 * time.Minute,
		maxEtaSec:     45 * 60,
		maxHubs:       12,
		defaultColor:  "#FF6B00",
	},
	movCostaAgencyID: {
		agencyID:      movCostaAgencyID,
		agencyName:    "Moventis Costa",
		idPrefix:      "COSTA_BUS_",
		attribution:   movCostaAttribution,
		sourceTag:     "moventis_costa_predictions",
		commercialKmh: 24.0,
		dedupKm:       0.7,
		obsMaxAge:     14 * time.Minute,
		maxEtaSec:     35 * 60,
		maxHubs:       6,
		defaultColor:  "#FF6B00",
	},
	movTccAgencyID: {
		agencyID:      movTccAgencyID,
		agencyName:    "Moventis TCC",
		idPrefix:      "TCC_BUS_",
		attribution:   movTccAttribution,
		sourceTag:     "moventis_tcc_predictions",
		commercialKmh: 18.0,
		dedupKm:       0.5,
		obsMaxAge:     14 * time.Minute,
		maxEtaSec:     30 * 60,
		maxHubs:       5,
		defaultColor:  "#FF6B00",
	},
	movSarbusAgencyID: {
		agencyID:      movSarbusAgencyID,
		agencyName:    "Moventis Sarbus",
		idPrefix:      "SARBUS_BUS_",
		attribution:   movSarbusAttribution,
		sourceTag:     "moventis_sarbus_predictions",
		commercialKmh: 20.0,
		dedupKm:       0.5,
		obsMaxAge:     14 * time.Minute,
		maxEtaSec:     30 * 60,
		maxHubs:       8,
		defaultColor:  "#FF6B00",
	},
	movVallesAgencyID: {
		agencyID:      movVallesAgencyID,
		agencyName:    "Moventis Sarbus Vallès",
		idPrefix:      "VALLES_BUS_",
		attribution:   movVallesAttribution,
		sourceTag:     "moventis_valles_predictions",
		commercialKmh: 28.0,
		dedupKm:       0.8,
		obsMaxAge:     16 * time.Minute,
		maxEtaSec:     40 * 60,
		maxHubs:       movVallesMaxHubs,
		defaultColor:  "#0A8BA0",
	},
}

var movNapLiveOrder = []string{movSarfaAgencyID, movCostaAgencyID, movTccAgencyID, movSarbusAgencyID}

func isMovNapLiveAgency(id string) bool {
	_, ok := movNapLiveCfgs[id]
	return ok
}

func movNapAgencyEnabled(agencyID string) bool {
	if agencyID == movVallesAgencyID {
		return os.Getenv("ARRIBO_MOVENTIS_VALLES") == "1"
	}
	return os.Getenv("ARRIBO_MOVENTIS_ALL") == "1"
}

type movNapArrival struct {
	MovLineID int
	LineCode  string
	Headsign  string
	EtaSec    float64
	RealTime  bool
}

type movNapStopCacheEntry struct {
	at       time.Time
	arrivals []movNapArrival
}

var movNapStopCache = struct {
	mu               sync.Mutex
	entries          map[string]movNapStopCacheEntry
	until            time.Time
	interactiveUntil time.Time
	throttledUntil   time.Time
}{entries: map[string]movNapStopCacheEntry{}}

// movNapLineMaps builds movID->code and UPPER(code)->movID from a Moventis NAP
// rtCatalogOp, where GTFS route_id is the numeric Moventis ID_LINEA.
func movNapLineMaps(op *rtCatalogOp) (map[int]string, map[string]int) {
	byID := map[int]string{}
	byCode := map[string]int{}
	if op == nil {
		return byID, byCode
	}
	for _, r := range op.Lines {
		if r.Code == "" {
			continue
		}
		codeKey := strings.ToUpper(strings.TrimSpace(r.Code))
		for _, rid := range r.RouteIDs {
			id, err := strconv.Atoi(strings.TrimSpace(rid))
			if err != nil || id <= 0 {
				continue
			}
			byID[id] = r.Code
			if byCode[codeKey] == 0 {
				byCode[codeKey] = id
			}
		}
	}
	return byID, byCode
}

// parseMovNapStopTimes decodes Moventis GetTiemposParada JSON into raw arrivals
// keyed by numeric idLinea, returning errMovThrottled on placeholder "A".
func parseMovNapStopTimes(body []byte) ([]movNapArrival, error) {
	var rows []struct {
		IDLinea   any `json:"idLinea"`
		Trayectos any `json:"trayectos"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	var out []movNapArrival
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
		if movID <= 0 {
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
				out = append(out, movNapArrival{
					MovLineID: movID,
					Headsign:  strings.TrimSpace(headsign),
					EtaSec:    etaSec,
					RealTime:  strings.EqualFold(strings.TrimSpace(realStr), "S"),
				})
			}
		}
	}
	if throttled && len(out) == 0 {
		return nil, errMovThrottled
	}
	return out, nil
}

func fetchMovNapStopTimes(ctx context.Context, stopID string, movLineID int, interactive bool, now time.Time) ([]movNapArrival, time.Time, bool) {
	if stopID == "" || movLineID <= 0 {
		return nil, time.Time{}, false
	}
	if arr, at, hit := func() ([]movNapArrival, time.Time, bool) {
		movNapStopCache.mu.Lock()
		defer movNapStopCache.mu.Unlock()
		if e, ok := movNapStopCache.entries[stopID]; ok && now.Sub(e.at) <= movNapCacheTTL {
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
		backoffKey := "movnap:" + upstreamHostKey(movBase)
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
			movNapStopCache.mu.Lock()
			defer movNapStopCache.mu.Unlock()
			nowWall := time.Now()
			if ctx.Err() != nil || nowWall.Before(movNapStopCache.throttledUntil) {
				blocked = true
				return
			}
			slotPtr = &movNapStopCache.until
			gap := movMinGap
			if interactive {
				slotPtr = &movNapStopCache.interactiveUntil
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
				movNapStopCache.mu.Lock()
				if *slotPtr == reservedUntil {
					*slotPtr = prevSlot
				}
				movNapStopCache.mu.Unlock()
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
				movNapStopCache.mu.Lock()
				defer movNapStopCache.mu.Unlock()
				until := time.Now().Add(wait)
				if until.After(movNapStopCache.until) {
					movNapStopCache.until = until
				}
				if until.After(movNapStopCache.throttledUntil) {
					movNapStopCache.throttledUntil = until
				}
			}()
			movLiveBackoff(wait)
			return nil, time.Time{}, false
		}
		if resp.StatusCode != 200 {
			return nil, time.Time{}, false
		}
		upstreamGuard.recordSuccess(backoffKey)
		body, err = io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		if err != nil {
			return nil, time.Time{}, false
		}
	}

	arr, err := parseMovNapStopTimes(body)
	if err != nil {
		if err == errMovThrottled {
			if p := movLive.Load(); p != nil {
				p.throttled()
			} else {
				func() {
					movNapStopCache.mu.Lock()
					defer movNapStopCache.mu.Unlock()
					until := time.Now().Add(movBackoffMin)
					if until.After(movNapStopCache.until) {
						movNapStopCache.until = until
					}
					if until.After(movNapStopCache.throttledUntil) {
						movNapStopCache.throttledUntil = until
					}
				}()
			}
		}
		return nil, time.Time{}, false
	}
	if p := movLive.Load(); p != nil {
		p.ok()
	}
	func() {
		movNapStopCache.mu.Lock()
		defer movNapStopCache.mu.Unlock()
		if len(movNapStopCache.entries) >= movNapCacheMax {
			for k, v := range movNapStopCache.entries {
				if now.Sub(v.at) > movNapCacheTTL {
					delete(movNapStopCache.entries, k)
				}
			}
			for len(movNapStopCache.entries) >= movNapCacheMax {
				var oldestKey string
				var oldestAt time.Time
				for k, v := range movNapStopCache.entries {
					if oldestKey == "" || v.at.Before(oldestAt) {
						oldestKey = k
						oldestAt = v.at
					}
				}
				delete(movNapStopCache.entries, oldestKey)
			}
		}
		movNapStopCache.entries[stopID] = movNapStopCacheEntry{at: now, arrivals: arr}
	}()
	return arr, now, true
}

// movNapLiveDepartures returns live Moventis predictions for a Sarfa/Costa/TCC/
// Sarbus/Vallès stop, or nil so the caller falls back to GTFS when unavailable.
func movNapLiveDepartures(ctx context.Context, agencyID string, stop rtLineStop, lineCode, direction string, now time.Time) *Obj {
	if !movNapAgencyEnabled(agencyID) {
		return nil
	}
	cfg, ok := movNapLiveCfgs[agencyID]
	if !ok || stop.ID == "" {
		return nil
	}
	v, ok := rtCatalog.Load(agencyID)
	if !ok {
		return nil
	}
	op := v.(*rtCatalogOp)
	if agencyID == movSarbusAgencyID && isMovSarbusNonLiveRoute(lineCode, op.Profiles[lineCode]) {
		return nil
	}
	_, byCode := movNapLineMaps(op)
	movID, ok := byCode[strings.ToUpper(strings.TrimSpace(lineCode))]
	if !ok || movID <= 0 {
		return nil
	}
	arrs, fetchedAt, ok := fetchMovNapStopTimes(ctx, stop.ID, movID, true, now)
	if !ok || len(arrs) == 0 {
		return nil
	}
	if fetchedAt.IsZero() {
		fetchedAt = now
	}
	prof := rtLookupProfile(op, lineCode)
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
		arr    movNapArrival
		dir    int
		dirStr string
	}
	var matching []matchedArrival
	hasLive := false
	for _, a := range arrs {
		if a.MovLineID != movID {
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
	if len(matching) == 0 || (!hasLive && agencyID != movVallesAgencyID) {
		return nil
	}
	sort.Slice(matching, func(i, j int) bool { return matching[i].arr.EtaSec < matching[j].arr.EtaSec })
	gtfsDepsByDir := map[int][]railDeparture{}
	if hasLive && agencyID != movVallesAgencyID {
		if tt, err := sharedRailTT.get(agencyID); err == nil && tt != nil {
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
			status, badge, src = "live", "Temps real", cfg.sourceTag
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
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", agencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", cfg.sourceTag,
		"unofficial", true,
		"attribution", cfg.attribution,
	)
}

type movNapHubObs struct {
	stopID   string
	at       time.Time
	arrivals []movNapArrival
}

type movNapFleetSnap struct {
	at       time.Time
	byAgency map[string][]estimatedBusRecord
	vehicles []estimatedBusRecord
}

var (
	movNapFleetLive atomic.Pointer[movNapFleetSnap]
	movNapObsState  = struct {
		mu    sync.Mutex
		byStp map[string]movNapHubObs
	}{byStp: map[string]movNapHubObs{}}
)

// movNapEstimateLineBusRecords back-projects live ("real":"S") Moventis stop
// ETAs onto each direction's GTFS stops and returns read-time ageable records
// tagged with each agency's obsMaxAge.
func movNapEstimateLineBusRecords(cfg movNapLiveCfg, route rtRoute, movID int, prof *rtLineProfile, direction string, obs map[string]movNapHubObs, now time.Time) []estimatedBusRecord {
	if prof == nil || len(prof.Directions) == 0 || len(obs) == 0 || movID <= 0 {
		return nil
	}
	ref := cfg.agencyID + ":" + route.Code
	color := route.Color
	if color == "" {
		color = cfg.defaultColor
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
			if ageSec < 0 || ageSec > cfg.obsMaxAge.Seconds() {
				continue
			}
			for _, a := range o.arrivals {
				if !a.RealTime || a.MovLineID != movID {
					continue
				}
				resolvedDir, resolved := resolveMovDirection(prof, st.ID, a.Headsign)
				if !resolved || resolvedDir != d.DirectionID {
					continue
				}
				remSec := a.EtaSec - ageSec
				if remSec < estimatedBusElapsedGraceSec || remSec > cfg.maxEtaSec {
					continue
				}
				if remSec < 0 {
					remSec = 0
				}
				backKm := (remSec / 3600.0) * cfg.commercialKmh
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
				if math.Abs(c.busKm-k.busKm) <= cfg.dedupKm {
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
				"id", cfg.idPrefix+route.Code+"_"+vid,
				"agencyId", cfg.agencyID,
				"agency", cfg.agencyName,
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
				"positionSource", cfg.sourceTag,
				"predictionAgeSec", jsRound(c.ageSec),
				"delayMins", nil,
				"stale", false,
				"attribution", cfg.attribution,
			)
			out = append(out, newEstimatedBusRecord(obj, c.obsAt, c.baseEtaSec, true, cfg.obsMaxAge))
		}
	}
	return out
}

// movNapEstimateLineBuses back-projects live ("real":"S") Moventis stop ETAs
// onto each direction's GTFS stops and deduplicates nearby estimates.
func movNapEstimateLineBuses(cfg movNapLiveCfg, route rtRoute, movID int, prof *rtLineProfile, direction string, obs map[string]movNapHubObs, now time.Time) []*Obj {
	records := movNapEstimateLineBusRecords(cfg, route, movID, prof, direction, obs, now)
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

type movNapHubStop struct {
	agencyID  string
	stopID    string
	stopName  string
	movLineID int
}

// movNapPickHubStops chooses a minimal greedy set-cover of mid-route hub stops
// covering as many routes of a Moventis NAP operator as possible.
func movNapPickHubStops(agencyID string, op *rtCatalogOp, maxHubs int) []movNapHubStop {
	if op == nil || op.Profiles == nil || maxHubs <= 0 {
		return nil
	}
	prec := cachedBusCatalogPrecedence()
	_, byCode := movNapLineMaps(op)
	stopLines := map[string]map[string]bool{}
	stopNames := map[string]string{}
	stopAnyMovID := map[string]int{}
	uncovered := map[string]bool{}
	for _, r := range op.Lines {
		if prec.isSuppressed(agencyID, r.Code) {
			continue
		}
		code := strings.ToUpper(strings.TrimSpace(r.Code))
		movID, ok := byCode[code]
		if !ok || movID <= 0 {
			continue
		}
		prof := op.Profiles[r.Code]
		if prof == nil || prof.IsOnDemandService {
			continue
		}
		if agencyID == movSarbusAgencyID && isMovSarbusNonLiveRoute(r.Code, prof) {
			continue
		}
		uncovered[code] = true
		for _, d := range prof.Directions {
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
	var hubs []movNapHubStop
	for len(uncovered) > 0 && len(hubs) < maxHubs {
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
		hubs = append(hubs, movNapHubStop{
			agencyID:  agencyID,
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

func startMovNapLivePoller() (stop func()) {
	napOn := os.Getenv("ARRIBO_MOVENTIS_ALL") == "1"
	vallesOn := os.Getenv("ARRIBO_MOVENTIS_VALLES") == "1"
	if !napOn && !vallesOn {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	var staticWG sync.WaitGroup
	if vallesOn {
		staticWG.Add(1)
		go func() {
			defer staticWG.Done()
			runMovVallesStaticSync(ctx)
		}()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			return
		case <-time.After(movNapStartupDelay):
		}
		hubsByAgency := map[string][]movNapHubStop{}
		var vallesLleidaHubs []movNapHubStop
		var vallesLineCount, lleidaLineCount int
		var lastPrec *busCatalogPrecedence
		var flatHubs []movNapHubStop
		idx := 0
		errStreak := 0
		var lastErrLog time.Time
		for {
			if recoverRun("MoventisNAP", func() {
				rebuilt := false
				if curPrec := cachedBusCatalogPrecedence(); curPrec != lastPrec {
					lastPrec = curPrec
					clear(hubsByAgency)
					vallesLineCount, lleidaLineCount = -1, -1
					rebuilt = true
				}
				if napOn {
					for _, agID := range movNapLiveOrder {
						if len(hubsByAgency[agID]) > 0 {
							continue
						}
						if v, ok := rtCatalog.Load(agID); ok {
							op := v.(*rtCatalogOp)
							cfg := movNapLiveCfgs[agID]
							if picked := movNapPickHubStops(agID, op, cfg.maxHubs); len(picked) > 0 {
								hubsByAgency[agID] = picked
								rebuilt = true
							}
						}
					}
				}
				if vallesOn {
					// moventis_valles holds every Vallès seed while NAP 1581 is
					// off, and only the lines it does not publish (Cerdanyola
					// CV1-CV5) while it is on; either way its hubs share the
					// budget with the Lleida interurban lines.
					var vallesOp, lleidaOp *rtCatalogOp
					if v, ok := rtCatalog.Load(movVallesAgencyID); ok {
						vallesOp = filterMovVallesOpForNap(v.(*rtCatalogOp))
					}
					if v, ok := rtCatalog.Load(movLleidaAgencyID); ok {
						lleidaOp = v.(*rtCatalogOp)
					}
					vc, lc := 0, 0
					if vallesOp != nil {
						vc = len(vallesOp.Lines)
					}
					if lleidaOp != nil {
						lc = len(lleidaOp.Lines)
					}
					if vc != vallesLineCount || lc != lleidaLineCount {
						vallesLineCount, lleidaLineCount = vc, lc
						vallesLleidaHubs = movPickVallesLleidaHubs(vallesOp, lleidaOp, movVallesMaxHubs)
						rebuilt = true
					}
				}
				if rebuilt {
					flatHubs = nil
					var groups [][]movNapHubStop
					if napOn {
						for _, agID := range movNapLiveOrder {
							if len(hubsByAgency[agID]) > 0 {
								groups = append(groups, hubsByAgency[agID])
							}
						}
					}
					if vallesOn && len(vallesLleidaHubs) > 0 {
						groups = append(groups, vallesLleidaHubs)
					}
					maxLen := 0
					for _, g := range groups {
						if len(g) > maxLen {
							maxLen = len(g)
						}
					}
					// Interleave agencies so Sarfa, Costa, TCC, Sarbus, and Vallès/Lleida interurban all get early coverage.
					for i := 0; i < maxLen; i++ {
						for _, g := range groups {
							if i < len(g) {
								flatHubs = append(flatHubs, g[i])
							}
						}
					}
				}
				if len(flatHubs) > 0 {
					hub := flatHubs[idx%len(flatHubs)]
					idx++
					pctx, pcancel := context.WithTimeout(ctx, 20*time.Second)
					defer pcancel()
					arrs, at, fetched := fetchMovNapStopTimes(pctx, hub.stopID, hub.movLineID, false, movNapNow())
					if fetched {
						now := movNapNow()
						var obsCopy map[string]movNapHubObs
						func() {
							movNapObsState.mu.Lock()
							defer movNapObsState.mu.Unlock()
							movNapObsState.byStp[hub.stopID] = movNapHubObs{stopID: hub.stopID, at: at, arrivals: arrs}
							for k, o := range movNapObsState.byStp {
								if now.Sub(o.at) > 20*time.Minute {
									delete(movNapObsState.byStp, k)
								}
							}
							obsCopy = make(map[string]movNapHubObs, len(movNapObsState.byStp))
							for k, o := range movNapObsState.byStp {
								obsCopy[k] = o
							}
						}()

						// Feed Lleida interurban hub observations into lleidaObsState / lleidaFleetLive
						// so vehicles are surfaced cleanly without duplicating between pollers.
						if hub.agencyID == movLleidaAgencyID {
							lleidaIngestExternalHubObs(hub.stopID, at, arrs, now)
						}

						// Record live vs GTFS timetable delays into /dades (in-memory only).
						if hub.agencyID != movVallesAgencyID {
							if v, ok := rtCatalog.Load(hub.agencyID); ok {
								op := v.(*rtCatalogOp)
								byID, _ := movNapLineMaps(op)
								type lineDirKey struct {
									code string
									dir  int
								}
								scored := map[lineDirKey]bool{}
								for _, a := range arrs {
									if !a.RealTime {
										continue
									}
									code, ok := byID[a.MovLineID]
									if !ok {
										continue
									}
									prof := rtLookupProfile(op, code)
									dir, resolved := resolveMovDirection(prof, hub.stopID, a.Headsign)
									if !resolved || dir < 0 {
										continue
									}
									key := lineDirKey{code: code, dir: dir}
									if scored[key] {
										continue
									}
									scored[key] = true
									recordScheduleLiveDelay(pctx, hub.agencyID, code, hub.stopID, hub.stopName, dir, at.Add(time.Duration(a.EtaSec)*time.Second), now)
								}
							}
						}

						// Rebuild estimated fleet across active Moventis NAP + Vallès agencies.
						prec := cachedBusCatalogPrecedence()
						ambEntry := ambFreshCatalogEntry(now)
						var fleetAgencies []string
						if napOn {
							fleetAgencies = append(fleetAgencies, movNapLiveOrder...)
						}
						if vallesOn {
							fleetAgencies = append(fleetAgencies, movVallesAgencyID)
						}
						byAgency := map[string][]estimatedBusRecord{}
						var all []estimatedBusRecord
						for _, agID := range fleetAgencies {
							v, ok := rtCatalog.Load(agID)
							if !ok {
								continue
							}
							op := v.(*rtCatalogOp)
							if agID == movVallesAgencyID {
								op = filterMovVallesOpForNap(op)
								if op == nil {
									continue
								}
							}
							cfg := movNapLiveCfgs[agID]
							_, byCode := movNapLineMaps(op)
							var agVeh []estimatedBusRecord
							for _, r := range op.Lines {
								if prec.isSuppressed(agID, r.Code) {
									continue
								}
								if ambEntry.hasFreshRoute(agID, r.Code, now) {
									continue
								}
								movID := byCode[strings.ToUpper(strings.TrimSpace(r.Code))]
								prof := op.Profiles[r.Code]
								if prof == nil || movID <= 0 || prof.IsOnDemandService {
									continue
								}
								if agID == movSarbusAgencyID && isMovSarbusNonLiveRoute(r.Code, prof) {
									continue
								}
								agVeh = append(agVeh, movNapEstimateLineBusRecords(cfg, r, movID, prof, "both", obsCopy, now)...)
							}
							byAgency[agID] = agVeh
							all = append(all, agVeh...)
						}
						movNapFleetLive.Store(&movNapFleetSnap{at: now, byAgency: byAgency, vehicles: all})
						errStreak = 0
					} else {
						errStreak++
						now := movNapNow()
						if errStreak >= 3 && now.Sub(lastErrLog) >= 2*time.Minute {
							lastErrLog = now
							log.Printf("[MoventisNAP] %d consecutive failed hub polls (latest: %s stop %s)", errStreak, hub.agencyID, hub.stopID)
						}
					}
				}
			}) {
				errStreak++
			}
			wait := movNapHubPollStep
			if errStreak > 0 {
				shift := errStreak
				if shift > 3 {
					shift = 3
				}
				wait = movNapHubPollStep * time.Duration(1<<shift)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	log.Printf("[MoventisNAP] background hub poller started (all=%v valles=%v)", napOn, vallesOn)
	return func() {
		cancel()
		<-done
		staticWG.Wait()
		movNapFleetLive.Store(nil)
		if vallesOn {
			rtCatalog.Delete(movVallesAgencyID)
			movLleidaInterurbanStatic.Store(nil)
		}
	}
}

func movNapVehicleSuppressed(o *Obj, prec *busCatalogPrecedence, ambEntry *ambCatalogCacheEntry, now time.Time) bool {
	if o == nil {
		return false
	}
	agID := o.Str("agencyId")
	code := o.Str("lineCode")
	if agID == "" || code == "" {
		return false
	}
	if prec.isSuppressed(agID, code) {
		return true
	}
	return ambEntry.hasFreshRoute(agID, code, now)
}

// movNapAllVehicles returns the latest estimated Moventis Sarfa/Costa/TCC
// vehicles for /api/moventis?bbox=... on the homepage network map.
func movNapAllVehicles(now time.Time, box *trainBox) []any {
	snap := movNapFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 {
		return nil
	}
	prec := cachedBusCatalogPrecedence()
	ambEntry := ambFreshCatalogEntry(now)
	active := make([]estimatedBusRecord, 0, len(snap.vehicles))
	for _, rec := range snap.vehicles {
		if movNapVehicleSuppressed(rec.base, prec, ambEntry, now) {
			continue
		}
		active = append(active, rec)
	}
	return materializeEstimatedBusRecords(active, now, box)
}

// movNapVehicleCounts counts active Moventis Sarfa/Costa/TCC/Sarbus vehicles
// directly from the atomic snapshot without allocating an intermediate []any slice.
func movNapVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	snap := movNapFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 {
		return feedVehicleCounts{}
	}
	prec := cachedBusCatalogPrecedence()
	ambEntry := ambFreshCatalogEntry(now)
	active := make([]estimatedBusRecord, 0, len(snap.vehicles))
	for _, rec := range snap.vehicles {
		if movNapVehicleSuppressed(rec.base, prec, ambEntry, now) {
			continue
		}
		active = append(active, rec)
	}
	return countEstimatedBusRecords(active, now, box)
}

// movNapBusLineBuses returns estimated bus positions for a single opened
// Moventis Sarfa/Costa/TCC/Vallès line, reusing hub observations and fetching
// 1-2 mid-route stops interactively if the line has no recent observation yet.
func movNapBusLineBuses(ctx context.Context, agencyID string, op *rtCatalogOp, code, direction string, now time.Time) []any {
	if !movNapAgencyEnabled(agencyID) || op == nil || op.Profiles == nil {
		return []any{}
	}
	cfg, ok := movNapLiveCfgs[agencyID]
	if !ok {
		return []any{}
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 || prof.IsOnDemandService {
		return []any{}
	}
	if agencyID == movSarbusAgencyID && isMovSarbusNonLiveRoute(code, prof) {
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
	_, byCode := movNapLineMaps(op)
	movID := byCode[strings.ToUpper(strings.TrimSpace(code))]
	if movID <= 0 {
		return []any{}
	}

	var obsCopy map[string]movNapHubObs
	func() {
		movNapObsState.mu.Lock()
		defer movNapObsState.mu.Unlock()
		obsCopy = make(map[string]movNapHubObs, len(movNapObsState.byStp))
		for k, o := range movNapObsState.byStp {
			if now.Sub(o.at) <= cfg.obsMaxAge {
				obsCopy[k] = o
			}
		}
	}()

	objs := movNapEstimateLineBuses(cfg, route, movID, prof, direction, obsCopy, now)
	if len(objs) == 0 {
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
				fetched []movNapHubObs
			)
			sem := make(chan struct{}, 4)
			for _, sid := range stopIDs {
				wg.Add(1)
				go func(stopID string) {
					defer wg.Done()
					recoverRun("MovNap:busLineBuses", func() {
						select {
						case sem <- struct{}{}:
							defer func() { <-sem }()
						case <-ctx.Done():
							return
						}
						arrs, at, ok := fetchMovNapStopTimes(ctx, stopID, movID, true, now)
						if !ok {
							return
						}
						fmu.Lock()
						fetched = append(fetched, movNapHubObs{stopID: stopID, at: at, arrivals: arrs})
						fmu.Unlock()
					})
				}(sid)
			}
			wg.Wait()
			if len(fetched) > 0 {
				movNapObsState.mu.Lock()
				for _, o := range fetched {
					obsCopy[o.stopID] = o
					movNapObsState.byStp[o.stopID] = o
				}
				movNapObsState.mu.Unlock()
				objs = movNapEstimateLineBuses(cfg, route, movID, prof, direction, obsCopy, now)
			}
		}
	}
	out := make([]any, len(objs))
	for i, o := range objs {
		out[i] = o
	}
	return out
}
