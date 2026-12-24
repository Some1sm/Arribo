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
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	reusAgencyID           = "reus_transport"
	reusNapStaticURL       = napDownloadBaseURL + "1788"
	reusLiveBaseURL        = "https://rtp.amersam.net/timetoarrival_real_time"
	reusAttribution        = "Reus Transport · Previsions en temps real (font no oficial)"
	reusCacheTTL           = 25 * time.Second
	reusCacheMax           = 512
	reusLineCacheMax       = 64
	reusSamplePerDir       = 4
	reusCommercialKmh      = 14.0
	reusDedupKm            = 0.45
	reusPollStep           = 12 * time.Second
	reusLineMaxAge         = 5 * time.Minute
	reusEmptyLineCooldown  = 5 * time.Minute
	reusDefaultMaxETAMin   = 25
	reusLongRouteMaxETAMin = 60
)

var reusOperator = operatorInfo{
	ID: reusAgencyID, Name: "Reus Transport", ShortName: "Reus",
	Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions de pas publicades per rtp.amersam.net (font no oficial) i horaris oficials GTFS de Reus Transport (NAP 1788). Sense GPS.",
}

func reusSource() (rtSource, bool) {
	if os.Getenv("ARRIBO_REUS") != "1" {
		return rtSource{}, false
	}
	napKey := strings.TrimSpace(os.Getenv("NAP_API_KEY"))
	if napKey == "" {
		return rtSource{}, false
	}
	return rtSource{
		AgencyID:      reusAgencyID,
		Mode:          "bus",
		vehicleEvery:  time.Minute,
		tripEvery:     time.Minute,
		staticURL:     reusNapStaticURL,
		staticHeaders: map[string]string{"ApiKey": napKey},
		noHistory:     true,
	}, true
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
	at      time.Time
	mins    int
	live    bool
	invalid bool
}

var reusStopCache = struct {
	mu      sync.Mutex
	entries map[string]reusCacheEntry
}{entries: map[string]reusCacheEntry{}}

func fetchReusStopETA(ctx context.Context, lineCode, stopID string, now time.Time) (int, time.Time, bool) {
	mins, at, live, _ := fetchReusStopETAWithStatus(ctx, lineCode, stopID, now)
	return mins, at, live
}

// fetchReusStopETAWithStatus returns (mins, fetchedAt, live, healthy).
// healthy is true for fresh healthy cache hits and valid HTTP 200 JSON replies
// (including "CONSULTEU HORARI" and null), and false for upstream errors,
// non-200 responses, read errors, malformed JSON, invalid args, or cooldowns.
func fetchReusStopETAWithStatus(ctx context.Context, lineCode, stopID string, now time.Time) (int, time.Time, bool, bool) {
	numID := reusNumericStopID(stopID)
	code := strings.ToUpper(strings.TrimSpace(lineCode))
	if code == "" || numID == "" {
		return 0, time.Time{}, false, false
	}
	key := code + "|" + numID
	if m, at, live, healthy, hit := func() (int, time.Time, bool, bool, bool) {
		reusStopCache.mu.Lock()
		defer reusStopCache.mu.Unlock()
		if e, ok := reusStopCache.entries[key]; ok && now.Sub(e.at) <= reusCacheTTL {
			return e.mins, e.at, e.live, !e.invalid, true
		}
		return 0, time.Time{}, false, false, false
	}(); hit {
		return m, at, live, healthy
	}

	backoffKey := "reus:" + upstreamHostKey(reusLiveBaseURL)
	if upstreamGuard.inCooldown(backoffKey) {
		return 0, time.Time{}, false, false
	}

	u := fmt.Sprintf("%s/%s/%s", reusLiveBaseURL, url.PathEscape(code), url.PathEscape(numID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, time.Time{}, false, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Arribo transit observatory)")
	req.Header.Set("Accept", "application/json")
	answered := errNoAnswer
	defer func() { sourcesHealth.note(ctx, srcReus, answered, now) }()
	resp, err := rtHTTP.Do(req)
	if err != nil {
		return 0, time.Time{}, false, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		upstreamGuard.recordResponse(backoffKey, resp, upstreamBackoffConfig{
			Base: 15 * time.Second,
			Min:  5 * time.Second,
			Max:  5 * time.Minute,
		})
		return 0, time.Time{}, false, false
	}
	upstreamGuard.recordSuccess(backoffKey)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	if err != nil {
		return 0, time.Time{}, false, false
	}
	healthy := json.Valid(body)
	mins, live := parseReusETA(body)
	said := ""
	if live {
		said = strconv.Itoa(mins)
	}
	if reusAnswer.repeats(key, said, now) {
		return 0, time.Time{}, false, false
	}
	if healthy {
		answered = nil
	}
	func() {
		reusStopCache.mu.Lock()
		defer reusStopCache.mu.Unlock()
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
		reusStopCache.entries[key] = reusCacheEntry{at: now, mins: mins, live: live, invalid: !healthy}
	}()
	return mins, now, live, healthy
}

func reusLiveDepartures(ctx context.Context, stop rtLineStop, lineCode, direction string, now time.Time) *Obj {
	if os.Getenv("ARRIBO_REUS") != "1" || stop.ID == "" {
		return nil
	}
	mins, fetchedAt, live := fetchReusStopETA(ctx, lineCode, stop.ID, now)
	if !live {
		return nil
	}
	if fetchedAt.IsZero() {
		fetchedAt = now
	}
	exp := fetchedAt.Add(time.Duration(mins) * time.Minute)
	if exp.Sub(now).Seconds() < estimatedBusElapsedGraceSec {
		return nil
	}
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
		gtfsDeps = tt.knownDepartures(ctx, lineCode, stop.ID, dirInt, now)
	}
	deps := reusMergeLiveAndGTFSAt(mins, fetchedAt, direction, gtfsDeps, now)
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", reusAgencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", "reus_amersam_unofficial",
		"unofficial", true,
		"attribution", reusAttribution,
	)
}

func reusMergeLiveAndGTFS(mins int, direction string, gtfsDeps []railDeparture, now time.Time) []any {
	return reusMergeLiveAndGTFSAt(mins, now, direction, gtfsDeps, now)
}

func reusMergeLiveAndGTFSAt(mins int, fetchedAt time.Time, direction string, gtfsDeps []railDeparture, now time.Time) []any {
	if fetchedAt.IsZero() {
		fetchedAt = now
	}
	exp := fetchedAt.Add(time.Duration(mins) * time.Minute)
	remSec := exp.Sub(now).Seconds()
	if remSec < 0 {
		remSec = 0
	}
	minsAway := math.Floor(remSec / 60.0)
	hhmm := exp.In(madrid).Format("15:04")
	var schedTime any = hhmm
	var aimedIso any = isoString(exp.UnixMilli())
	var delayMins any
	delayStatus := "live"
	delayBadge := "Previsió"
	delaySource := "reus_amersam_unofficial"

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
			"minutesAway", minsAway,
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
		if at.Before(now.Add(-time.Minute)) || (matchedIdx < 0 && math.Abs(at.Sub(exp).Minutes()) < 3) {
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
	return deps
}

type reusStopSample struct {
	mins int
	at   time.Time
}

type reusLineCacheEntry struct {
	at          time.Time
	buses       []estimatedBusRecord
	upstreamErr bool
}

var reusLineCache = struct {
	mu      sync.Mutex
	entries map[string]reusLineCacheEntry
}{entries: map[string]reusLineCacheEntry{}}

func reusEstimateLineBusRecords(route rtRoute, prof *rtLineProfile, direction string, samples map[string]reusStopSample, now time.Time) []estimatedBusRecord {
	var records []estimatedBusRecord
	if prof == nil || len(prof.Directions) == 0 || len(samples) == 0 {
		return records
	}
	ref := reusAgencyID + ":" + route.Code
	color := route.Color
	if color == "" {
		color = "#c8102e"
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
		maxEtaSec := float64(reusDefaultMaxETAMin * 60)
		if len(cum) > 0 {
			routeDurSec := (cum[len(cum)-1] / reusCommercialKmh) * 3600.0
			if routeDurSec > maxEtaSec {
				maxEtaSec = math.Min(routeDurSec, float64(reusLongRouteMaxETAMin*60))
			}
		}
		maxEtaMin := int(math.Ceil(maxEtaSec / 60.0))
		var cands []cand
		for si, st := range d.Stops {
			sample, ok := samples[st.ID]
			if !ok || sample.mins < 0 || sample.mins > maxEtaMin {
				continue
			}
			obsAt := sample.at
			if obsAt.IsZero() {
				obsAt = now
			}
			ageSec := now.Sub(obsAt).Seconds()
			if ageSec < 0 {
				ageSec = 0
			}
			if ageSec > reusLineMaxAge.Seconds() {
				continue
			}
			baseEtaSec := float64(sample.mins * 60)
			remSec := baseEtaSec - ageSec
			if remSec < estimatedBusElapsedGraceSec || remSec > maxEtaSec {
				continue
			}
			if remSec < 0 {
				remSec = 0
			}
			backKm := (remSec / 3600.0) * reusCommercialKmh
			busKm, onRoute := estimatedKmFromOrigin(cum[si], backKm)
			if !onRoute || (backKm > cum[si] && sample.mins > reusDefaultMaxETAMin) {
				continue
			}
			cands = append(cands, cand{
				dir:        d,
				stopIdx:    si,
				obsAt:      obsAt,
				baseEtaSec: baseEtaSec,
				etaSec:     remSec,
				ageSec:     ageSec,
				busKm:      busKm,
			})
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].etaSec < cands[j].etaSec })
		var kept []cand
		for _, c := range cands {
			dup := false
			for _, k := range kept {
				if math.Abs(c.busKm-k.busKm) <= reusDedupKm {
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
			if c.etaSec == 0 {
				status = "STOPPED_AT"
				nextIdx = c.stopIdx
				lat = d.Stops[c.stopIdx].Lat
				lon = d.Stops[c.stopIdx].Lon
			}
			nextStop := d.Stops[nextIdx]
			vid := fmt.Sprintf("EST_%s_%d", dirStr, idx+1)
			obj := O(
				"id", "REUS_BUS_"+route.Code+"_"+vid,
				"agencyId", reusAgencyID,
				"agency", reusOperator.Name,
				"mode", "bus",
				"vehicleId", vid,
				"vehicleRef", vid,
				"label", route.Code+"-"+vid,
				"lineId", ref,
				"lineCode", route.displayCode(),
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
				"positionSource", "reus_stop_predictions",
				"predictionAgeSec", jsRound(c.ageSec),
				"delayMins", nil,
				"stale", false,
				"attribution", reusAttribution,
			)
			records = append(records, newEstimatedBusRecord(obj, c.obsAt, c.baseEtaSec, true, reusLineMaxAge))
		}
	}
	return records
}

func reusEstimateLineBusesFromSamples(route rtRoute, prof *rtLineProfile, direction string, samples map[string]int, now time.Time) []any {
	wrapped := make(map[string]reusStopSample, len(samples))
	for k, mins := range samples {
		wrapped[k] = reusStopSample{mins: mins, at: now}
	}
	records := reusEstimateLineBusRecords(route, prof, direction, wrapped, now)
	out := materializeEstimatedBusRecords(records, now, nil)
	if out == nil {
		return []any{}
	}
	return out
}

func reusBusLineBusRecords(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) []estimatedBusRecord {
	recs, _ := reusBusLineBusRecordsWithStatus(ctx, op, code, direction, now)
	return recs
}

// reusBusLineBusRecordsWithStatus returns estimated bus records for a Reus line
// and whether the poll encountered an upstream error (true only when no sampled
// stop received a valid HTTP 200 JSON response or fresh healthy cache hit).
func reusBusLineBusRecordsWithStatus(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) ([]estimatedBusRecord, bool) {
	if os.Getenv("ARRIBO_REUS") != "1" || op == nil || op.Profiles == nil {
		return nil, false
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 {
		return nil, false
	}
	cacheKey := strings.ToUpper(strings.TrimSpace(code)) + "\x00" + direction
	if out, upstreamErr, hit := func() ([]estimatedBusRecord, bool, bool) {
		reusLineCache.mu.Lock()
		defer reusLineCache.mu.Unlock()
		if e, ok := reusLineCache.entries[cacheKey]; ok && now.Sub(e.at) <= reusCacheTTL {
			return append([]estimatedBusRecord(nil), e.buses...), e.upstreamErr, true
		}
		return nil, false, false
	}(); hit {
		return out, upstreamErr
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

	var stopIDs []string
	seen := map[string]bool{}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		dirStr := strconv.Itoa(d.DirectionID)
		if direction != "both" && direction != "" && dirStr != direction {
			continue
		}
		for _, idx := range tmbSampleStopIndices(len(d.Stops), reusSamplePerDir) {
			sid := d.Stops[idx].ID
			if sid != "" && !seen[sid] {
				seen[sid] = true
				stopIDs = append(stopIDs, sid)
			}
		}
	}
	if len(stopIDs) == 0 {
		return nil, false
	}

	samples := make(map[string]reusStopSample, len(stopIDs))
	healthyStops := 0
	var smu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3)
	for _, sid := range stopIDs {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			recoverRun("Reus:busLineBuses", func() {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				mins, fetchedAt, live, healthy := fetchReusStopETAWithStatus(ctx, route.Code, id, now)
				if !healthy {
					return
				}
				if fetchedAt.IsZero() {
					fetchedAt = now
				}
				smu.Lock()
				defer smu.Unlock()
				healthyStops++
				if live {
					samples[id] = reusStopSample{mins: mins, at: fetchedAt}
				}
			})
		}(sid)
	}
	wg.Wait()

	upstreamErr := healthyStops == 0
	records := reusEstimateLineBusRecords(route, prof, direction, samples, now)
	stopDirs := make(map[string]map[int]struct{})
	for di := range prof.Directions {
		d := &prof.Directions[di]
		for _, st := range d.Stops {
			if st.ID == "" {
				continue
			}
			dirs := stopDirs[st.ID]
			if dirs == nil {
				dirs = make(map[int]struct{}, 2)
				stopDirs[st.ID] = dirs
			}
			dirs[d.DirectionID] = struct{}{}
		}
	}
	for di := range prof.Directions {
		d := &prof.Directions[di]
		for _, st := range d.Stops {
			if len(stopDirs[st.ID]) != 1 {
				continue
			}
			if s, ok := samples[st.ID]; ok && s.mins >= 0 && s.mins <= reusLongRouteMaxETAMin {
				obsAt := s.at
				if obsAt.IsZero() {
					obsAt = now
				}
				recordScheduleLiveDelay(ctx, reusAgencyID, route.Code, st.ID, st.Name, d.DirectionID, obsAt.Add(time.Duration(s.mins)*time.Minute), now)
			}
		}
	}

	func() {
		reusLineCache.mu.Lock()
		defer reusLineCache.mu.Unlock()
		if len(reusLineCache.entries) >= reusLineCacheMax {
			for k, v := range reusLineCache.entries {
				if now.Sub(v.at) > reusCacheTTL {
					delete(reusLineCache.entries, k)
				}
			}
			if len(reusLineCache.entries) >= reusLineCacheMax {
				reusLineCache.entries = map[string]reusLineCacheEntry{}
			}
		}
		reusLineCache.entries[cacheKey] = reusLineCacheEntry{
			at:          now,
			buses:       append([]estimatedBusRecord(nil), records...),
			upstreamErr: upstreamErr,
		}
	}()
	return records, upstreamErr
}

func reusBusLineBuses(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) []any {
	records := reusBusLineBusRecords(ctx, op, code, direction, now)
	out := materializeEstimatedBusRecords(records, now, nil)
	if out == nil {
		return []any{}
	}
	return out
}

type reusFleetSnap struct {
	at       time.Time
	vehicles []estimatedBusRecord
}

var reusFleetLive atomic.Pointer[reusFleetSnap]

type reusPollerLineEntry struct {
	at    time.Time
	buses []estimatedBusRecord
}

// reusPollerScheduler separates global upstream error backoff from per-line
// cooldowns for healthy off-service routes so active urban lines stay fresh.
type reusPollerScheduler struct {
	errStreak  int
	lastErrLog time.Time
	emptyUntil map[string]time.Time
}

func newReusPollerScheduler() *reusPollerScheduler {
	return &reusPollerScheduler{
		emptyUntil: map[string]time.Time{},
	}
}

func (s *reusPollerScheduler) lineReady(code string, now time.Time) bool {
	due, ok := s.emptyUntil[code]
	return !ok || !now.Before(due)
}

func (s *reusPollerScheduler) errorWait() time.Duration {
	if s.errStreak < 5 {
		return reusPollStep
	}
	shift := s.errStreak - 4
	if shift > 3 {
		shift = 3
	}
	return reusPollStep * time.Duration(1<<shift)
}

// pickNext selects the next eligible line starting at *cursor, skipping lines
// currently in per-line empty cooldown. If every line is in cooldown, ok is
// false and wait returns the delay until the earliest line is due (clamped to
// [reusPollStep, reusPollStep*8]).
func (s *reusPollerScheduler) pickNext(lines []rtRoute, cursor *int, now time.Time) (rtRoute, bool, time.Duration) {
	n := len(lines)
	if n == 0 {
		return rtRoute{}, false, reusPollStep
	}
	for tries := 0; tries < n; tries++ {
		line := lines[*cursor%n]
		*cursor++
		if s.lineReady(line.Code, now) {
			return line, true, reusPollStep
		}
	}
	var earliest time.Time
	for _, line := range lines {
		if due, has := s.emptyUntil[line.Code]; has {
			if earliest.IsZero() || due.Before(earliest) {
				earliest = due
			}
		}
	}
	if earliest.IsZero() || !earliest.After(now) {
		return rtRoute{}, false, reusPollStep
	}
	w := earliest.Sub(now)
	if w < reusPollStep {
		w = reusPollStep
	}
	if maxWait := reusPollStep * 8; w > maxWait {
		w = maxWait
	}
	return rtRoute{}, false, w
}

func (s *reusPollerScheduler) recordResult(lineCode string, busCount int, upstreamErr bool, now time.Time) time.Duration {
	if upstreamErr {
		s.errStreak++
		if s.errStreak >= 5 && now.Sub(s.lastErrLog) >= 2*time.Minute {
			s.lastErrLog = now
			log.Printf("[Reus] %d consecutive upstream poll errors (latest: %s)", s.errStreak, lineCode)
		}
		return s.errorWait()
	}
	s.errStreak = 0
	if busCount == 0 {
		s.emptyUntil[lineCode] = now.Add(reusEmptyLineCooldown)
	} else {
		delete(s.emptyUntil, lineCode)
	}
	return reusPollStep
}

type reusPollerState struct {
	byLine map[string]reusPollerLineEntry
	cursor int
	sched  *reusPollerScheduler
}

func newReusPollerState() *reusPollerState {
	return &reusPollerState{
		byLine: map[string]reusPollerLineEntry{},
		sched:  newReusPollerScheduler(),
	}
}

func (p *reusPollerState) publish(now time.Time) []estimatedBusRecord {
	var out []estimatedBusRecord
	for k, v := range p.byLine {
		if now.Sub(v.at) > reusLineMaxAge {
			delete(p.byLine, k)
			continue
		}
		out = append(out, v.buses...)
	}
	reusFleetLive.Store(&reusFleetSnap{at: now, vehicles: out})
	return out
}

func (p *reusPollerState) step(ctx context.Context, op *rtCatalogOp, now time.Time, fetch func(context.Context, *rtCatalogOp, string, time.Time) ([]estimatedBusRecord, bool)) time.Duration {
	if op == nil || len(op.Lines) == 0 {
		return reusPollStep
	}
	line, ok, wait := p.sched.pickNext(op.Lines, &p.cursor, now)
	if !ok {
		p.publish(now)
		return wait
	}
	recs, upstreamErr := fetch(ctx, op, line.Code, now)
	if !upstreamErr {
		p.byLine[line.Code] = reusPollerLineEntry{at: now, buses: recs}
	}
	p.publish(now)
	return p.sched.recordResult(line.Code, len(recs), upstreamErr, now)
}

func startReusPoller() (stop func()) {
	if os.Getenv("ARRIBO_REUS") != "1" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		state := newReusPollerState()
		select {
		case <-ctx.Done():
			return
		case <-time.After(14 * time.Second):
		}
		for {
			wait := reusPollStep
			if recoverRun("Reus", func() {
				if v, ok := rtCatalog.Load(reusAgencyID); ok {
					op := v.(*rtCatalogOp)
					if len(op.Lines) > 0 {
						pctx, pcancel := context.WithTimeout(ctx, 8*time.Second)
						defer pcancel()
						wait = state.step(pctx, op, time.Now(), func(c context.Context, o *rtCatalogOp, code string, t time.Time) ([]estimatedBusRecord, bool) {
							return reusBusLineBusRecordsWithStatus(c, o, code, "both", t)
						})
					}
				}
			}) {
				wait = state.sched.recordResult("panic", 0, true, time.Now())
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	log.Printf("[Reus] background bus estimator started (ARRIBO_REUS=1)")
	return func() {
		cancel()
		<-done
		reusFleetLive.Store(nil)
	}
}

func reusAllVehicles(now time.Time, box *trainBox) []any {
	snap := reusFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > reusLineMaxAge {
		return nil
	}
	return materializeEstimatedBusRecords(snap.vehicles, now, box)
}

// reusVehicleCounts counts active Reus Transport vehicles directly from the
// atomic snapshot without allocating an intermediate []any slice.
func reusVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	snap := reusFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > reusLineMaxAge {
		return feedVehicleCounts{}
	}
	return countEstimatedBusRecords(snap.vehicles, now, box)
}
