package main

// Reus Transport (reus_transport):
//   - Static GTFS: official NAP feed 1788 (19 urban routes L10..L82, 184 stops;
//     valid through 2027-10-09; noHistory: true).
//   - Live stop predictions (unofficial web JSON used by reustransport.cat):
//       GET https://rtp.amersam.net/timetoarrival_real_time/{routeShort}/{stopId}
//     Returns {"timetoarrival": <minutes_or_"CONSULTEU HORARI">}.
//   - Background poller samples a few stops per line on a gentle 12 s step
//     so estimated live Reus buses appear on both the homepage network map and
//     single-line view, plus live stop departures and in-memory /dades delays.
//   - Opt-in with ARRIBO_REUS=1 (on in compose); requires NAP_API_KEY.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	reusAgencyID      = "reus_transport"
	reusNapStaticURL  = napDownloadBaseURL + "1788"
	reusLiveBaseURL   = "https://rtp.amersam.net/timetoarrival_real_time"
	reusAttribution   = "Reus Transport · Previsions en temps real (font no oficial)"
	reusCacheTTL      = 25 * time.Second
	reusCacheMax      = 512
	reusLineCacheMax  = 64
	reusSamplePerDir  = 4
	reusCommercialKmh = 14.0
	reusDedupKm       = 0.45
	reusPollStep      = 12 * time.Second
	reusLineMaxAge    = 5 * time.Minute
)

var reusOperator = operatorInfo{
	ID: reusAgencyID, Name: "Reus Transport", ShortName: "Reus",
	Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions de pas publicades per rtp.amersam.net (font no oficial) i horaris oficials GTFS de Reus Transport (NAP 1788). Sense GPS.",
}

func reusSource() (rtSource, bool) {
	return napBusSource("ARRIBO_REUS", reusAgencyID, reusNapStaticURL)
}

// reusNumericStopID extracts the numeric stop ID expected by rtp.amersam.net
// from a GTFS stop_id (e.g. "123" or "REU_123" -> "123").
func reusNumericStopID(stopID string) string {
	s := strings.TrimSpace(stopID)
	if idx := strings.LastIndexByte(s, '_'); idx >= 0 {
		s = s[idx+1:]
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return ""
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return s
}

// parseReusETA parses {"timetoarrival": 5} or {"timetoarrival": "5"} or
// {"timetoarrival": "CONSULTEU HORARI"}. Returns (minutes, true) only for
// live numeric predictions.
func parseReusETA(body []byte) (int, bool) {
	var raw struct {
		TimeToArrival any `json:"timetoarrival"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || raw.TimeToArrival == nil {
		return 0, false
	}
	switch v := raw.TimeToArrival.(type) {
	case float64:
		m := int(math.Round(v))
		if m >= 0 && m <= 120 {
			return m, true
		}
	case string:
		s := strings.TrimSpace(v)
		low := strings.ToLower(s)
		if low == "" || strings.Contains(low, "consulteu") || strings.Contains(low, "horari") {
			return 0, false
		}
		if strings.Contains(low, "imminent") || strings.Contains(low, "ara") || low == "<1" {
			return 0, true
		}
		s = strings.TrimSuffix(low, "min")
		s = strings.TrimSpace(s)
		if m, err := strconv.Atoi(s); err == nil && m >= 0 && m <= 120 {
			return m, true
		}
	}
	return 0, false
}

type reusCacheEntry struct {
	at   time.Time
	mins int
	live bool
}

var reusStopCache = struct {
	mu      sync.Mutex
	entries map[string]reusCacheEntry
}{entries: map[string]reusCacheEntry{}}

func fetchReusStopETA(ctx context.Context, lineCode, stopID string, now time.Time) (int, bool) {
	numID := reusNumericStopID(stopID)
	code := strings.ToUpper(strings.TrimSpace(lineCode))
	if code == "" || numID == "" {
		return 0, false
	}
	key := code + "|" + numID
	reusStopCache.mu.Lock()
	if e, hit := reusStopCache.entries[key]; hit && now.Sub(e.at) <= reusCacheTTL {
		m, live := e.mins, e.live
		reusStopCache.mu.Unlock()
		return m, live
	}
	reusStopCache.mu.Unlock()

	u := fmt.Sprintf("%s/%s/%s", reusLiveBaseURL, url.PathEscape(code), url.PathEscape(numID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Arribo transit observatory)")
	req.Header.Set("Accept", "application/json")
	resp, err := rtHTTP.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	if err != nil {
		return 0, false
	}
	mins, live := parseReusETA(body)
	reusStopCache.mu.Lock()
	if len(reusStopCache.entries) >= reusCacheMax {
		for k, v := range reusStopCache.entries {
			if now.Sub(v.at) > reusCacheTTL {
				delete(reusStopCache.entries, k)
			}
		}
		if len(reusStopCache.entries) >= reusCacheMax {
			var oldestKey string
			var oldestAt time.Time
			first := true
			for k, v := range reusStopCache.entries {
				if first || v.at.Before(oldestAt) {
					oldestKey, oldestAt, first = k, v.at, false
				}
			}
			if !first {
				delete(reusStopCache.entries, oldestKey)
			}
		}
	}
	reusStopCache.entries[key] = reusCacheEntry{at: now, mins: mins, live: live}
	reusStopCache.mu.Unlock()
	return mins, live
}

func reusLiveDepartures(ctx context.Context, stop rtLineStop, lineCode, direction string, now time.Time) *Obj {
	if os.Getenv("ARRIBO_REUS") != "1" || stop.ID == "" {
		return nil
	}
	mins, live := fetchReusStopETA(ctx, lineCode, stop.ID, now)
	if !live {
		return nil
	}
	exp := now.Add(time.Duration(mins) * time.Minute)
	hhmm := exp.In(madrid).Format("15:04")
	var schedTime any = hhmm
	var aimedIso any = isoString(exp.UnixMilli())
	var delayMins any
	delayStatus := "live"
	delayBadge := "Temps real"
	delaySource := "reus_amersam_unofficial"

	// Overlay live next bus onto GTFS timetable so subsequent scheduled departures
	// stay visible and the live bus shows its delay vs. official schedule.
	var gtfsDeps []railDeparture
	if tt, err := sharedRailTT.get(reusAgencyID); err == nil && tt != nil {
		dirInt := -1
		if direction == "0" {
			dirInt = 0
		} else if direction == "1" {
			dirInt = 1
		}
		if list, derr := tt.departures(ctx, lineCode, stop.ID, dirInt, now); derr == nil {
			gtfsDeps = list
		}
	}
	matchedIdx := -1
	bestDiff := int64(25 * 60)
	for i, d := range gtfsDeps {
		diff := exp.Unix() - d.DepartUnix
		absDiff := diff
		if absDiff < 0 {
			absDiff = -absDiff
		}
		if diff >= -5*60 && diff <= 25*60 && absDiff < bestDiff {
			bestDiff = absDiff
			matchedIdx = i
		}
	}
	if matchedIdx >= 0 {
		schedAt := time.Unix(gtfsDeps[matchedIdx].DepartUnix, 0)
		dMin := math.Round(exp.Sub(schedAt).Minutes())
		schedTime = schedAt.In(madrid).Format("15:04")
		aimedIso = isoString(schedAt.UnixMilli())
		delayMins = dMin
		delayStatus, delayBadge = busDelayLabel(dMin)
		delaySource = "timetable"
	}

	var dest any
	if matchedIdx >= 0 && gtfsDeps[matchedIdx].Headsign != "" {
		dest = gtfsDeps[matchedIdx].Headsign
	}
	deps := []any{
		O(
			"tripId", nil,
			"vehicleId", nil,
			"destination", dest,
			"direction", strOrNil(direction),
			"departureTime", hhmm,
			"scheduledTime", schedTime,
			"aimedIso", aimedIso,
			"expectedIso", isoString(exp.UnixMilli()),
			"minutesAway", float64(mins),
			"delayMins", delayMins,
			"delayMinutes", delayMins,
			"delayStatus", delayStatus,
			"delayBadgeText", delayBadge,
			"delaySource", delaySource,
			"delayDiscarded", false,
			"isRealTime", true,
			"isEstimated", false,
			"isTheoretical", false,
			"isCancelled", false,
			"unofficial", true,
			"platform", nil,
			"platformSource", nil,
			"platformChanged", false,
			"scheduledPlatform", nil,
		),
	}
	// Append subsequent scheduled GTFS departures beyond the live next bus.
	for i, d := range gtfsDeps {
		if i == matchedIdx {
			continue
		}
		at := time.Unix(d.DepartUnix, 0)
		if at.Before(now.Add(-time.Minute)) || math.Abs(at.Sub(exp).Minutes()) < 3 {
			continue
		}
		if len(deps) >= railDepShown {
			break
		}
		dStr := direction
		if d.DirectionID >= 0 {
			dStr = strconv.Itoa(d.DirectionID)
		}
		left := math.Max(0, at.Sub(now).Seconds())
		sHH := at.In(madrid).Format("15:04")
		deps = append(deps, O(
			"tripId", strOrNil(d.TripID),
			"vehicleId", nil,
			"destination", strOrNil(d.Headsign),
			"direction", strOrNil(dStr),
			"departureTime", sHH,
			"scheduledTime", sHH,
			"aimedIso", isoString(at.UnixMilli()),
			"expectedIso", isoString(at.UnixMilli()),
			"minutesAway", math.Floor(left/60),
			"delayMins", nil,
			"delayMinutes", nil,
			"delayStatus", "unknown",
			"delayBadgeText", "Horari teòric",
			"delaySource", "timetable",
			"delayDiscarded", false,
			"isRealTime", false,
			"isEstimated", false,
			"isTheoretical", true,
			"isCancelled", false,
			"unofficial", false,
			"platform", nil,
			"platformSource", nil,
			"platformChanged", false,
			"scheduledPlatform", nil,
		))
	}
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", reusAgencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", "reus_amersam_unofficial",
		"unofficial", true,
		"attribution", reusAttribution,
	)
}

var reusLineCache = urbanBusLineCache{
	ttl:     reusCacheTTL,
	maxSize: reusLineCacheMax,
}

var reusEstimatorConfig = urbanBusEstimatorConfig{
	agencyID:       reusAgencyID,
	agencyName:     reusOperator.Name,
	defaultColor:   "#c8102e",
	idPrefix:       "REUS_BUS_",
	positionSource: "reus_stop_predictions",
	attribution:    reusAttribution,
	commercialKmh:  reusCommercialKmh,
	dedupKm:        reusDedupKm,
}

func reusEstimateLineBusesFromSamples(route rtRoute, prof *rtLineProfile, direction string, samples map[string]int, now time.Time) []any {
	if len(samples) == 0 {
		return []any{}
	}
	return estimateUrbanBusLineFromSamples(reusEstimatorConfig, route, prof, direction, func(_, stopID string) []int {
		if etaMin, ok := samples[stopID]; ok {
			return []int{etaMin}
		}
		return nil
	})
}

func reusBusLineBuses(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) []any {
	return fetchUrbanBusLineBuses(ctx, urbanBusLineFetchConfig{
		envVar:       "ARRIBO_REUS",
		estimator:    reusEstimatorConfig,
		cache:        &reusLineCache,
		samplePerDir: reusSamplePerDir,
		concurrency:  3,
		dirScoped:    false,
		fetchStop: func(ctx context.Context, route rtRoute, _ int, stopID string, now time.Time) []int {
			mins, live := fetchReusStopETA(ctx, route.Code, stopID, now)
			if !live {
				return nil
			}
			return []int{mins}
		},
	}, op, code, direction, now)
}

var reusFleetLive atomic.Pointer[urbanFleetSnap]

func startReusPoller() (stop func()) {
	return startUrbanBusPoller(urbanBusPollerConfig{
		envVar:       "ARRIBO_REUS",
		agencyID:     reusAgencyID,
		logPrefix:    "[Reus]",
		startupDelay: 14 * time.Second,
		pollStep:     reusPollStep,
		pollTimeout:  8 * time.Second,
		lineMaxAge:   reusLineMaxAge,
		live:         &reusFleetLive,
		fetchLine:    reusBusLineBuses,
	})
}

func reusAllVehicles(now time.Time, box *trainBox) []any {
	return urbanFleetVehicles(&reusFleetLive, reusLineMaxAge, now, box)
}
