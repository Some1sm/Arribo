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
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	dir       string // set on a board: the direction it runs in
	unclear   bool   // set on a board: that is not known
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
			for _, item := range movTripRows(rawList) {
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
	sort.Slice(out, func(i, j int) bool {
		if out[i].EtaSec != out[j].EtaSec {
			return out[i].EtaSec < out[j].EtaSec
		}
		if out[i].MovLineID != out[j].MovLineID {
			return out[i].MovLineID < out[j].MovLineID
		}
		if out[i].Headsign != out[j].Headsign {
			return out[i].Headsign < out[j].Headsign
		}
		return out[i].RealTime && !out[j].RealTime
	})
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
	if !interactive {
		now = movNapNow() // the wait for a turn may be minutes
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
	prof := op.Profiles[lineCode]
	var matching []movNapArrival
	hasLive := false
	for _, a := range arrs {
		if a.MovLineID != movID {
			continue
		}
		exp := fetchedAt.Add(time.Duration(a.EtaSec) * time.Second)
		if exp.Sub(now).Seconds() < estimatedBusElapsedGraceSec {
			continue
		}
		dir, listed, compare := boardDirection(prof, stop.ID, a.Headsign, direction)
		if !listed {
			continue
		}
		a.dir, a.unclear = dir, !compare
		matching = append(matching, a)
		if a.RealTime {
			hasLive = true
		}
	}
	if len(matching) == 0 || (!hasLive && agencyID != movVallesAgencyID) {
		return nil
	}
	sort.Slice(matching, func(i, j int) bool { return matching[i].EtaSec < matching[j].EtaSec })
	var gtfsDeps []railDeparture
	if hasLive && agencyID != movVallesAgencyID {
		if tt, err := sharedRailTT.get(agencyID); err == nil && tt != nil {
			dirInt := -1
			if direction == "0" {
				dirInt = 0
			} else if direction == "1" {
				dirInt = 1
			}
			gtfsDeps = tt.knownDepartures(ctx, lineCode, stop.ID, dirInt, now)
		}
	}
	deps := make([]any, 0, len(matching))
	expected := make([]time.Time, len(matching))
	for i, item := range matching {
		if item.RealTime && !item.unclear {
			expected[i] = fetchedAt.Add(time.Duration(item.EtaSec) * time.Second)
		}
	}
	trips := matchForecasts(expected, gtfsDeps)
	for i, a := range matching {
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
			status, badge, src = "live", "Previsió", cfg.sourceTag
			if bestIdx := trips[i]; bestIdx >= 0 {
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
			"destination", strOrNil(tidyName(a.Headsign)),
			"direction", strOrNil(a.dir),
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
