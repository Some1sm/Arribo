package main

// TMG Girona — Transports Municipals del Gironès (plan step 6.7):
//   - Static GTFS: NAP feed 1570 (L1, L2, L5, L7, L8, L10, L11, L12; 251 stops,
//     shapes, Fires & Temps de Flors calendars), downloaded daily with
//     NAP_API_KEY (never logged).
//   - Live stop predictions (unofficial, ARRIBO_GIRONA=1): on-demand GET to
//     web2.girona.cat/appbus/cat/busos_json.php?linia=<n>&dir=<anada|torna>&codi=<stop_id>
//     with a 20 s per-(line,dir,stop) TTL cache. Parses HTML `contingut` for
//     "N min" / "Imminent" live predictions and "HH:MM" scheduled fallback,
//     falling back cleanly to the GTFS timetable when "(sense informació)".
//   - Labelled "font no oficial"; noHistory: true.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	gironaAgencyID        = "girona"
	gironaNapStaticURL    = napDownloadBaseURL + "1570"
	gironaAppBusURL       = "https://web2.girona.cat/appbus/cat/busos_json.php"
	gironaAppBusReferer   = "https://web2.girona.cat/appbus/cat/app_index.php"
	gironaAttribution     = "TMG Girona · Previsions en temps real (font no oficial)"
	gironaCacheTTL        = 20 * time.Second
	gironaCacheMaxEntries = 512
	gironaLineCacheMax    = 64
	gironaSamplePerDir    = 6
	gironaCommercialKmh   = 14.0
	gironaDedupKm         = 0.45
)

var gironaOperator = operatorInfo{
	ID: gironaAgencyID, Name: "TMG Girona", ShortName: "Girona",
	Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions de pas publicades per web2.girona.cat/appbus (font no oficial) i horaris GTFS TMG (NAP 1570). Sense GPS.",
}

func gironaSource() (rtSource, bool) {
	return napBusSource("ARRIBO_GIRONA", gironaAgencyID, gironaNapStaticURL)
}

// gironaLineNumber strips leading "L"/"l" from a TMG line code ("L10" -> "10").
func gironaLineNumber(code string) string {
	s := strings.TrimSpace(code)
	if len(s) > 1 && (s[0] == 'L' || s[0] == 'l') {
		s = s[1:]
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return s
}

type gironaArrival struct {
	MinutesAway int
	ClockHHMM   string // non-empty when parsed from "HH:MM"
	RealTime    bool   // true for "N min" / "Imminent"; false for "HH:MM"
	Direction   string // "0" (anada) or "1" (torna)
}

var (
	reGironaMin      = regexp.MustCompile(`(?i)\b(\d{1,3})\s*min(?:uts?)?\b`)
	reGironaImminent = regexp.MustCompile(`(?i)\b(?:imminent|ara|< ?1\s*min)\b`)
	reGironaClock    = regexp.MustCompile(`\b([01]?\d|2[0-3]):([0-5]\d)\b`)
)

// parseGironaBusosJSON extracts arrival predictions from the HTML `contingut`
// returned by web2.girona.cat/appbus/cat/busos_json.php.
func parseGironaBusosJSON(body []byte, dirCode string, now time.Time) ([]gironaArrival, error) {
	var raw struct {
		Contingut string `json:"contingut"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	// Drop links ("Afegir a 'Les meves parades'", PDF links) before stripping tags.
	text := reTag.ReplaceAllString(raw.Contingut, " ")
	text = html.UnescapeString(text)
	text = strings.Join(strings.Fields(text), " ")
	low := strings.ToLower(text)
	if text == "" || strings.Contains(low, "sense informaci") || strings.Contains(low, "no hi ha") {
		return nil, nil
	}

	var out []gironaArrival
	seen := map[int]bool{}
	if reGironaImminent.MatchString(text) {
		out = append(out, gironaArrival{MinutesAway: 0, RealTime: true, Direction: dirCode})
		seen[0] = true
	}
	for _, m := range reGironaMin.FindAllStringSubmatch(text, 10) {
		mins, err := strconv.Atoi(m[1])
		if err != nil || mins < 0 || mins > 180 || seen[mins] {
			continue
		}
		seen[mins] = true
		out = append(out, gironaArrival{MinutesAway: mins, RealTime: true, Direction: dirCode})
	}
	if len(out) == 0 {
		// Fall back to absolute HH:MM strings in the fragment (timetable times).
		locNow := now.In(madrid)
		for _, m := range reGironaClock.FindAllStringSubmatch(text, 10) {
			hh, _ := strconv.Atoi(m[1])
			mm, _ := strconv.Atoi(m[2])
			cand := time.Date(locNow.Year(), locNow.Month(), locNow.Day(), hh, mm, 0, 0, madrid)
			if cand.Before(locNow.Add(-2 * time.Minute)) {
				cand = cand.Add(24 * time.Hour)
			}
			diff := int(math.Floor(cand.Sub(locNow).Minutes()))
			if diff >= 0 && diff <= 180 {
				out = append(out, gironaArrival{
					MinutesAway: diff,
					ClockHHMM:   fmt.Sprintf("%02d:%02d", hh, mm),
					RealTime:    false,
					Direction:   dirCode,
				})
			}
		}
	}
	return out, nil
}

type gironaCacheEntry struct {
	at       time.Time
	arrivals []gironaArrival
}

var gironaCache = struct {
	mu       sync.Mutex
	entries  map[string]gironaCacheEntry
	negUntil map[string]time.Time
	inflight map[string]chan struct{}
}{
	entries:  map[string]gironaCacheEntry{},
	negUntil: map[string]time.Time{},
	inflight: map[string]chan struct{}{},
}

const gironaNegTTL = 15 * time.Second

func fetchGironaAppBus(ctx context.Context, lineNum, dirWord, stopID string, now time.Time) ([]gironaArrival, time.Time, bool) {
	key := lineNum + "|" + dirWord + "|" + stopID
	for {
		gironaCache.mu.Lock()
		if e, hit := gironaCache.entries[key]; hit && now.Sub(e.at) <= gironaCacheTTL {
			arr, at := e.arrivals, e.at
			gironaCache.mu.Unlock()
			return arr, at, true
		}
		if until, neg := gironaCache.negUntil[key]; neg && now.Before(until) {
			gironaCache.mu.Unlock()
			return nil, time.Time{}, false
		}
		if ch, busy := gironaCache.inflight[key]; busy {
			gironaCache.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return nil, time.Time{}, false
			}
		}
		ch := make(chan struct{})
		gironaCache.inflight[key] = ch
		gironaCache.mu.Unlock()
		defer func() {
			gironaCache.mu.Lock()
			delete(gironaCache.inflight, key)
			gironaCache.mu.Unlock()
			close(ch)
		}()
		break
	}

	q := url.Values{}
	q.Set("linia", lineNum)
	q.Set("dir", dirWord)
	q.Set("codi", stopID)
	q.Set("_", strconv.FormatInt(now.UnixMilli(), 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gironaAppBusURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, time.Time{}, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Arribo transit observatory)")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Referer", gironaAppBusReferer)
	res, err := rtHTTP.Do(req)
	if err != nil {
		gironaCache.mu.Lock()
		gironaCache.negUntil[key] = now.Add(gironaNegTTL)
		gironaCache.mu.Unlock()
		return nil, time.Time{}, false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		gironaCache.mu.Lock()
		gironaCache.negUntil[key] = now.Add(gironaNegTTL)
		gironaCache.mu.Unlock()
		return nil, time.Time{}, false
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if err != nil {
		return nil, time.Time{}, false
	}
	dirCode := "0"
	if dirWord == "torna" {
		dirCode = "1"
	}
	arr, err := parseGironaBusosJSON(body, dirCode, now)
	if err != nil {
		return nil, time.Time{}, false
	}
	gironaCache.mu.Lock()
	delete(gironaCache.negUntil, key)
	if len(gironaCache.entries) >= gironaCacheMaxEntries {
		for k, v := range gironaCache.entries {
			if now.Sub(v.at) > gironaCacheTTL {
				delete(gironaCache.entries, k)
			}
		}
		if len(gironaCache.entries) >= gironaCacheMaxEntries {
			var oldestKey string
			var oldestAt time.Time
			first := true
			for k, v := range gironaCache.entries {
				if first || v.at.Before(oldestAt) {
					oldestKey, oldestAt, first = k, v.at, false
				}
			}
			if !first {
				delete(gironaCache.entries, oldestKey)
			}
		}
	}
	gironaCache.entries[key] = gironaCacheEntry{at: now, arrivals: arr}
	gironaCache.mu.Unlock()
	return arr, now, true
}

// gironaLiveDepartures returns live unofficial predictions for a TMG Girona
// stop when available; returns nil so the caller falls back to GTFS timetable.
func gironaLiveDepartures(ctx context.Context, stop rtLineStop, lineCode, direction string, now time.Time) *Obj {
	if os.Getenv("ARRIBO_GIRONA") != "1" {
		return nil
	}
	lineNum := gironaLineNumber(lineCode)
	if lineNum == "" || stop.ID == "" {
		return nil
	}
	dirs := []string{"anada", "torna"}
	if direction == "0" {
		dirs = []string{"anada"}
	} else if direction == "1" {
		dirs = []string{"torna"}
	}
	var all []gironaArrival
	if len(dirs) == 1 {
		if arr, _, ok := fetchGironaAppBus(ctx, lineNum, dirs[0], stop.ID, now); ok {
			all = append(all, arr...)
		}
	} else {
		results := make([][]gironaArrival, len(dirs))
		var wg sync.WaitGroup
		for i, d := range dirs {
			wg.Add(1)
			go func(idx int, dirWord string) {
				defer wg.Done()
				if arr, _, ok := fetchGironaAppBus(ctx, lineNum, dirWord, stop.ID, now); ok {
					results[idx] = arr
				}
			}(i, d)
		}
		wg.Wait()
		for _, r := range results {
			all = append(all, r...)
		}
	}
	// Only override GTFS when at least one live (RealTime) prediction was found.
	hasLive := false
	for _, a := range all {
		if a.RealTime {
			hasLive = true
			break
		}
	}
	if !hasLive {
		return nil
	}
	// Load GTFS scheduled departures once so live arrivals show delay vs. timetable.
	var gtfsDeps []railDeparture
	if tt, err := sharedRailTT.get(gironaAgencyID); err == nil && tt != nil {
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
	deps := []any{}
	for _, a := range all {
		exp := now.Add(time.Duration(a.MinutesAway) * time.Minute)
		hhmm := exp.In(madrid).Format("15:04")
		if a.ClockHHMM != "" {
			hhmm = a.ClockHHMM
		}
		var schedTime any = hhmm
		var aimedIso any = isoString(exp.UnixMilli())
		var delayMins any
		status, badge := "scheduled", "Horari"
		var src any = nil
		if a.RealTime {
			status, badge, src = "live", "Temps real", "girona_appbus_unofficial"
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
			"destination", nil,
			"direction", a.Direction,
			"departureTime", hhmm,
			"scheduledTime", schedTime,
			"aimedIso", aimedIso,
			"expectedIso", isoString(exp.UnixMilli()),
			"minutesAway", float64(a.MinutesAway),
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
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", gironaAgencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", "girona_appbus_unofficial",
		"unofficial", true,
		"attribution", gironaAttribution,
	)
}

var errGironaBadInput = errors.New("invalid girona request")

// Per-line TTL cache for estimated TMG Girona city bus positions.
var gironaLineCache = urbanBusLineCache{
	ttl:     gironaCacheTTL,
	maxSize: gironaLineCacheMax,
}

var gironaEstimatorConfig = urbanBusEstimatorConfig{
	agencyID:       gironaAgencyID,
	agencyName:     gironaOperator.Name,
	defaultColor:   "#007a5a",
	idPrefix:       "GIRONA_BUS_",
	positionSource: "girona_stop_predictions",
	attribution:    gironaAttribution,
	commercialKmh:  gironaCommercialKmh,
	dedupKm:        gironaDedupKm,
}

// gironaEstimateLineBusesFromSamples back-projects live appbus stop
// predictions ("N min" / "Imminent") onto the GTFS stop polyline for each
// direction and deduplicates nearby predictions within gironaDedupKm (keeping
// the closer/smaller-ETA observation).
func gironaEstimateLineBusesFromSamples(route rtRoute, prof *rtLineProfile, direction string, samples map[string][]gironaArrival, now time.Time) []any {
	if len(samples) == 0 {
		return []any{}
	}
	return estimateUrbanBusLineFromSamples(gironaEstimatorConfig, route, prof, direction, func(dirStr, stopID string) []int {
		arrs := samples[dirStr+"\x00"+stopID]
		if len(arrs) == 0 {
			return nil
		}
		etas := make([]int, 0, len(arrs))
		for _, a := range arrs {
			if a.RealTime {
				etas = append(etas, a.MinutesAway)
			}
		}
		return etas
	})
}

// gironaBusLineBuses samples up to gironaSamplePerDir stops per visible
// direction via TMG Girona's appbus endpoint (sharing the 20 s per-stop cache
// plus a 20 s per-line cache) to estimate bus positions on the single-line view.
func gironaBusLineBuses(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) []any {
	lineNum := gironaLineNumber(code)
	if lineNum == "" {
		return []any{}
	}
	return fetchUrbanBusLineBuses(ctx, urbanBusLineFetchConfig{
		envVar:       "ARRIBO_GIRONA",
		estimator:    gironaEstimatorConfig,
		cache:        &gironaLineCache,
		samplePerDir: gironaSamplePerDir,
		concurrency:  4,
		dirScoped:    true,
		fetchStop: func(ctx context.Context, _ rtRoute, dirID int, stopID string, now time.Time) []int {
			dirWord := "anada"
			if dirID == 1 {
				dirWord = "torna"
			}
			arr, _, ok := fetchGironaAppBus(ctx, lineNum, dirWord, stopID, now)
			if !ok || len(arr) == 0 {
				return nil
			}
			etas := make([]int, 0, len(arr))
			for _, a := range arr {
				if a.RealTime {
					etas = append(etas, a.MinutesAway)
				}
			}
			return etas
		},
	}, op, code, direction, now)
}

// Background poller for TMG Girona city buses so estimated live pins appear
// on the homepage network map (1 line every 12 s across ~8 lines = ~96 s cycle).
const (
	gironaPollStep   = 12 * time.Second
	gironaLineMaxAge = 4 * time.Minute
)

var gironaFleetLive atomic.Pointer[urbanFleetSnap]

func startGironaPoller() (stop func()) {
	return startUrbanBusPoller(urbanBusPollerConfig{
		envVar:       "ARRIBO_GIRONA",
		agencyID:     gironaAgencyID,
		logPrefix:    "[Girona]",
		startupDelay: 8 * time.Second,
		pollStep:     gironaPollStep,
		pollTimeout:  15 * time.Second,
		lineMaxAge:   gironaLineMaxAge,
		live:         &gironaFleetLive,
		fetchLine:    gironaBusLineBuses,
	})
}

// gironaAllVehicles returns the latest estimated TMG Girona city buses for
// /api/moventis?bbox=... on the homepage network map.
func gironaAllVehicles(now time.Time, box *trainBox) []any {
	return urbanFleetVehicles(&gironaFleetLive, gironaLineMaxAge, now, box)
}
