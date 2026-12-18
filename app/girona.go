package main

// TMG Girona — Transports Municipals del Gironès (plan step 6.7):
//   - Static GTFS: NAP feed 1570 (L1, L2, L5, L7, L8, L10, L11, L12; 251 stops,
//     shapes, Fires & Temps de Flors calendars), downloaded daily with
//     NAP_API_KEY (never logged).
//   - Live stop predictions (unofficial, ARRIBO_GIRONA=1): on-demand GET to
//     web2.girona.cat/appbus/cat/busos_json.php?linia=<n>&dir=<anada|tornada>&codi=<stop_id>
//     with a 20 s per-(line,dir,stop) TTL cache. Parses HTML `contingut` for
//     "N min" / "Imminent" live predictions and "HH:MM" scheduled fallback,
//     falling back cleanly to the GTFS timetable when "(sense informació)".
//     Also covers the 5 TEISA Girona/Salt urban lines (L3/L0968, L4/L1383,
//     L6/L1665, L9/L1800, L16/L2021) under gencat_bus using GTFS stop_code.
//   - Labelled "font no oficial"; noHistory: true.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	gironaAgencyID        = "girona"
	gironaNapStaticURL    = napDownloadBaseURL + "1570"
	gironaAppBusReferer   = "https://web2.girona.cat/appbus/cat/app_index.php"
	gironaAttribution     = "TMG Girona · Previsions en temps real (font no oficial)"
	gironaCacheTTL        = 20 * time.Second
	gironaCacheMaxEntries = 512
	gironaLineCacheMax    = 64
	gironaSamplePerDir    = 6
	gironaCommercialKmh   = 14.0
	gironaDedupKm         = 0.45
)

var gironaAppBusURL = "https://web2.girona.cat/appbus/cat/busos_json.php"

// gironaTeisaLines maps Generalitat interurban GTFS line codes for the 5 TEISA
// Girona and Salt urban lines to their line numbers on web2.girona.cat/appbus.
var gironaTeisaLines = map[string]string{
	"L0968": "3",
	"L1383": "4",
	"L1665": "6",
	"L1800": "9",
	"L2021": "16",
}

func gironaEnabled() bool {
	return os.Getenv("ARRIBO_GIRONA") == "1"
}

func gironaAgencyName(agencyID string) string {
	if agencyID == gencatBusAgencyID {
		return gencatBusOperator.Name
	}
	return gironaOperator.Name
}

// gironaAppBusLineNumber resolves a line code for either TMG Girona or the
// 5 TEISA Girona/Salt lines under gencat_bus to the numeric appbus `linia`.
func gironaAppBusLineNumber(agencyID, code string) string {
	switch agencyID {
	case gironaAgencyID:
		return gironaLineNumber(code)
	case gencatBusAgencyID:
		return gironaTeisaLines[strings.ToUpper(strings.TrimSpace(code))]
	default:
		return ""
	}
}

func isGironaAppBusLine(agencyID, code string) bool {
	return gironaAppBusLineNumber(agencyID, code) != ""
}

func isNumericStopCode(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// gironaStopCodi returns the numeric `codi` expected by busos_json.php.
// It prefers stop.StopCode when numeric; for gencat_bus it returns "" if
// stop_code is missing or non-numeric so PF... stop_ids are never sent.
func gironaStopCodi(agencyID string, stop rtLineStop) string {
	if sc := strings.TrimSpace(stop.StopCode); isNumericStopCode(sc) {
		return sc
	}
	if agencyID == gencatBusAgencyID {
		return ""
	}
	if id := strings.TrimSpace(stop.ID); isNumericStopCode(id) {
		return id
	}
	return ""
}

var gironaOperator = operatorInfo{
	ID: gironaAgencyID, Name: "TMG Girona", ShortName: "Girona",
	Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions de pas publicades per web2.girona.cat/appbus (font no oficial) i horaris GTFS TMG (NAP 1570). Sense GPS.",
}

func gironaSource() (rtSource, bool) {
	if os.Getenv("ARRIBO_GIRONA") != "1" {
		return rtSource{}, false
	}
	napKey := strings.TrimSpace(os.Getenv("NAP_API_KEY"))
	if napKey == "" {
		return rtSource{}, false
	}
	return rtSource{
		AgencyID:      gironaAgencyID,
		Mode:          "bus",
		vehicleEvery:  time.Minute,
		tripEvery:     time.Minute,
		staticURL:     gironaNapStaticURL,
		staticHeaders: map[string]string{"ApiKey": napKey},
		noHistory:     true,
	}, true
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
	ClockHHMM   string    // non-empty when parsed from "HH:MM"
	RealTime    bool      // true for "N min" / "Imminent"; false for "HH:MM"
	Direction   string    // "0" (anada) or "1" (tornada)
	FetchedAt   time.Time // upstream observation timestamp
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
		var hitArr []gironaArrival
		var hitAt time.Time
		var waitCh chan struct{}
		var ownCh chan struct{}
		var status int // 1=hit, 2=neg, 3=busy, 4=own
		func() {
			gironaCache.mu.Lock()
			defer gironaCache.mu.Unlock()
			if e, hit := gironaCache.entries[key]; hit && now.Sub(e.at) <= gironaCacheTTL {
				hitArr, hitAt, status = e.arrivals, e.at, 1
				return
			}
			if until, neg := gironaCache.negUntil[key]; neg {
				if now.Before(until) {
					status = 2
					return
				}
				delete(gironaCache.negUntil, key)
			}
			if ch, busy := gironaCache.inflight[key]; busy {
				waitCh, status = ch, 3
				return
			}
			ownCh = make(chan struct{})
			gironaCache.inflight[key] = ownCh
			status = 4
		}()
		switch status {
		case 1:
			return hitArr, hitAt, true
		case 2:
			return nil, time.Time{}, false
		case 3:
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return nil, time.Time{}, false
			}
		case 4:
			ch := ownCh
			defer func() {
				func() {
					gironaCache.mu.Lock()
					defer gironaCache.mu.Unlock()
					delete(gironaCache.inflight, key)
				}()
				close(ch)
			}()
		}
		break
	}

	backoffKey := "girona:" + upstreamHostKey(gironaAppBusURL)
	if upstreamGuard.inCooldown(backoffKey) {
		return nil, time.Time{}, false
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
		func() {
			gironaCache.mu.Lock()
			defer gironaCache.mu.Unlock()
			setNegUntil(gironaCache.negUntil, key, now.Add(gironaNegTTL), now, gironaCacheMaxEntries)
		}()
		return nil, time.Time{}, false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		neg := gironaNegTTL
		if delay, retryable := upstreamGuard.recordResponse(backoffKey, res, upstreamBackoffConfig{
			Base: gironaNegTTL,
			Min:  gironaNegTTL / 2,
			Max:  5 * time.Minute,
		}); retryable && delay > neg {
			neg = delay
		}
		func() {
			gironaCache.mu.Lock()
			defer gironaCache.mu.Unlock()
			setNegUntil(gironaCache.negUntil, key, now.Add(neg), now, gironaCacheMaxEntries)
		}()
		return nil, time.Time{}, false
	}
	upstreamGuard.recordSuccess(backoffKey)
	body, err := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if err != nil {
		return nil, time.Time{}, false
	}
	dirCode := "0"
	if dirWord == "tornada" {
		dirCode = "1"
	}
	arr, err := parseGironaBusosJSON(body, dirCode, now)
	if err != nil {
		return nil, time.Time{}, false
	}
	for i := range arr {
		arr[i].FetchedAt = now
	}
	func() {
		gironaCache.mu.Lock()
		defer gironaCache.mu.Unlock()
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
	}()
	return arr, now, true
}

func oppositeGironaDirWord(dirWord string) string {
	if dirWord == "tornada" {
		return "anada"
	}
	return "tornada"
}

func hasLiveGironaArrival(arr []gironaArrival) bool {
	for _, a := range arr {
		if a.RealTime {
			return true
		}
	}
	return false
}

func cloneGironaArrivalsWithDir(arr []gironaArrival, dirCode string) []gironaArrival {
	out := make([]gironaArrival, len(arr))
	for i, a := range arr {
		a.Direction = dirCode
		out[i] = a
	}
	return out
}

// gironaLiveDepartures returns live unofficial predictions for a TMG Girona
// or mapped TEISA Girona/Salt stop when available; returns nil so the caller
// falls back to GTFS timetable.
func gironaLiveDepartures(ctx context.Context, agencyID string, stop rtLineStop, lineCode, direction string, now time.Time) *Obj {
	if !gironaEnabled() {
		return nil
	}
	if agencyID == "" {
		agencyID = gironaAgencyID
	}
	lineNum := gironaAppBusLineNumber(agencyID, lineCode)
	codi := gironaStopCodi(agencyID, stop)
	if lineNum == "" || codi == "" {
		return nil
	}
	dirs := []string{"anada", "tornada"}
	if direction == "0" {
		dirs = []string{"anada"}
	} else if direction == "1" {
		dirs = []string{"tornada"}
	}
	type gironaFetchedArrival struct {
		arr       gironaArrival
		fetchedAt time.Time
	}
	var all []gironaFetchedArrival
	if len(dirs) == 1 {
		if arr, fetchedAt, ok := fetchGironaAppBus(ctx, lineNum, dirs[0], codi, now); ok {
			if fetchedAt.IsZero() {
				fetchedAt = now
			}
			for _, a := range arr {
				ts := a.FetchedAt
				if ts.IsZero() {
					ts = fetchedAt
				}
				all = append(all, gironaFetchedArrival{arr: a, fetchedAt: ts})
			}
		}
		// TMG Girona omits direction_id in GTFS, so inferred 0/1 may be inverted
		// relative to appbus anada/tornada. Fall back to the opposite appbus
		// direction when the primary direction returns no live predictions.
		primaryHasLive := false
		for _, item := range all {
			if item.arr.RealTime {
				primaryHasLive = true
				break
			}
		}
		if agencyID == gironaAgencyID && !primaryHasLive {
			if altArr, altFetchedAt, ok := fetchGironaAppBus(ctx, lineNum, oppositeGironaDirWord(dirs[0]), codi, now); ok && hasLiveGironaArrival(altArr) {
				if altFetchedAt.IsZero() {
					altFetchedAt = now
				}
				all = all[:0]
				for _, a := range cloneGironaArrivalsWithDir(altArr, direction) {
					ts := a.FetchedAt
					if ts.IsZero() {
						ts = altFetchedAt
					}
					all = append(all, gironaFetchedArrival{arr: a, fetchedAt: ts})
				}
			}
		}
	} else {
		results := make([][]gironaFetchedArrival, len(dirs))
		var wg sync.WaitGroup
		for i, d := range dirs {
			wg.Add(1)
			go func(idx int, dirWord string) {
				defer wg.Done()
				recoverRun("Girona:liveDepartures", func() {
					if arr, fetchedAt, ok := fetchGironaAppBus(ctx, lineNum, dirWord, codi, now); ok {
						if fetchedAt.IsZero() {
							fetchedAt = now
						}
						wrapped := make([]gironaFetchedArrival, 0, len(arr))
						for _, a := range arr {
							ts := a.FetchedAt
							if ts.IsZero() {
								ts = fetchedAt
							}
							wrapped = append(wrapped, gironaFetchedArrival{arr: a, fetchedAt: ts})
						}
						results[idx] = wrapped
					}
				})
			}(i, d)
		}
		wg.Wait()
		for _, r := range results {
			all = append(all, r...)
		}
	}
	// Filter out elapsed predictions beyond -30 seconds and require at least
	// one remaining live (RealTime) prediction before overriding GTFS.
	var active []gironaFetchedArrival
	hasLive := false
	for _, item := range all {
		exp := item.fetchedAt.Add(time.Duration(item.arr.MinutesAway) * time.Minute)
		if exp.Sub(now).Seconds() < estimatedBusElapsedGraceSec {
			continue
		}
		active = append(active, item)
		if item.arr.RealTime {
			hasLive = true
		}
	}
	if !hasLive {
		return nil
	}
	// Load GTFS scheduled departures once so live arrivals show delay vs. timetable.
	var gtfsDeps []railDeparture
	if tt, err := sharedRailTT.get(agencyID); err == nil && tt != nil {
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
	deps := []any{}
	for _, item := range active {
		a := item.arr
		exp := item.fetchedAt.Add(time.Duration(a.MinutesAway) * time.Minute)
		remSec := exp.Sub(now).Seconds()
		if remSec < 0 {
			remSec = 0
		}
		minsAway := math.Floor(remSec / 60.0)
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
		"source", "girona_appbus_unofficial",
		"unofficial", true,
		"attribution", gironaAttribution,
	)
}

var errGironaBadInput = errors.New("invalid girona request")

// Per-line TTL cache for estimated TMG Girona city bus positions.
type gironaLineCacheEntry struct {
	at    time.Time
	buses []estimatedBusRecord
}

var gironaLineCache = struct {
	mu      sync.Mutex
	entries map[string]gironaLineCacheEntry
}{entries: map[string]gironaLineCacheEntry{}}

// gironaEstimateLineBusRecords back-projects live appbus stop predictions onto
// the GTFS stop polyline for each direction and returns read-time ageable
// records anchored to each stop's upstream fetch timestamp.
func gironaEstimateLineBusRecords(agencyID string, route rtRoute, prof *rtLineProfile, direction string, samples map[string][]gironaArrival, now time.Time) []estimatedBusRecord {
	var records []estimatedBusRecord
	if prof == nil || len(prof.Directions) == 0 || len(samples) == 0 {
		return records
	}
	if agencyID == "" {
		agencyID = gironaAgencyID
	}
	ref := agencyID + ":" + route.Code
	agencyName := gironaAgencyName(agencyID)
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
			arrs, ok := samples[dirStr+"\x00"+st.ID]
			if !ok || len(arrs) == 0 {
				continue
			}
			for _, a := range arrs {
				if !a.RealTime || a.MinutesAway < 0 || a.MinutesAway > 25 {
					continue
				}
				obsAt := a.FetchedAt
				if obsAt.IsZero() {
					obsAt = now
				}
				ageSec := now.Sub(obsAt).Seconds()
				if ageSec < 0 {
					ageSec = 0
				}
				if ageSec > gironaLineMaxAge.Seconds() {
					continue
				}
				baseEtaSec := float64(a.MinutesAway * 60)
				remSec := baseEtaSec - ageSec
				if remSec < estimatedBusElapsedGraceSec || remSec > 25*60 {
					continue
				}
				if remSec < 0 {
					remSec = 0
				}
				backKm := (remSec / 3600.0) * gironaCommercialKmh
				busKm := cum[si] - backKm
				if busKm < 0 {
					busKm = 0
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
		}
		// Keep closest/smallest-ETA observations first, deduplicating within gironaDedupKm.
		sort.Slice(cands, func(i, j int) bool {
			return cands[i].etaSec < cands[j].etaSec
		})
		var kept []cand
		for _, c := range cands {
			dup := false
			for _, k := range kept {
				if math.Abs(c.busKm-k.busKm) <= gironaDedupKm {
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
				"id", "GIRONA_BUS_"+route.Code+"_"+vid,
				"agencyId", agencyID,
				"agency", agencyName,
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
				"positionSource", "girona_stop_predictions",
				"predictionAgeSec", jsRound(c.ageSec),
				"delayMins", nil,
				"stale", false,
				"attribution", gironaAttribution,
			)
			records = append(records, newEstimatedBusRecord(obj, c.obsAt, c.baseEtaSec, true, gironaLineMaxAge))
		}
	}
	return records
}

// gironaEstimateLineBusesFromSamples back-projects live appbus stop
// predictions ("N min" / "Imminent") onto the GTFS stop polyline for each
// direction and deduplicates nearby predictions within gironaDedupKm (keeping
// the closer/smaller-ETA observation).
func gironaEstimateLineBusesFromSamples(agencyID string, route rtRoute, prof *rtLineProfile, direction string, samples map[string][]gironaArrival, now time.Time) []any {
	records := gironaEstimateLineBusRecords(agencyID, route, prof, direction, samples, now)
	out := materializeEstimatedBusRecords(records, now, nil)
	if out == nil {
		return []any{}
	}
	return out
}

// gironaBusLineBusRecords samples up to gironaSamplePerDir stops per visible
// direction via Girona's appbus endpoint (sharing the 20 s per-stop cache
// plus a 20 s per-line cache) and returns ageable bus records.
func gironaBusLineBusRecords(ctx context.Context, agencyID string, op *rtCatalogOp, code, direction string, now time.Time) []estimatedBusRecord {
	if !gironaEnabled() || op == nil || op.Profiles == nil {
		return nil
	}
	if agencyID == "" {
		agencyID = gironaAgencyID
	}
	lineNum := gironaAppBusLineNumber(agencyID, code)
	if lineNum == "" {
		return nil
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 {
		return nil
	}
	cacheKey := agencyID + "\x00" + strings.ToUpper(strings.TrimSpace(code)) + "\x00" + direction
	if out, hit := func() ([]estimatedBusRecord, bool) {
		gironaLineCache.mu.Lock()
		defer gironaLineCache.mu.Unlock()
		if e, ok := gironaLineCache.entries[cacheKey]; ok && now.Sub(e.at) <= gironaCacheTTL {
			return append([]estimatedBusRecord(nil), e.buses...), true
		}
		return nil, false
	}(); hit {
		return out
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

	type reqItem struct {
		dirStr  string
		dirWord string
		stopID  string
		codi    string
	}
	var reqs []reqItem
	seen := map[string]bool{}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		dirStr := strconv.Itoa(d.DirectionID)
		if direction != "both" && direction != "" && dirStr != direction {
			continue
		}
		dirWord := "anada"
		if d.DirectionID == 1 {
			dirWord = "tornada"
		}
		for _, idx := range tmbSampleStopIndices(len(d.Stops), gironaSamplePerDir) {
			st := d.Stops[idx]
			codi := gironaStopCodi(agencyID, st)
			k := dirStr + "\x00" + st.ID
			if st.ID != "" && codi != "" && !seen[k] {
				seen[k] = true
				reqs = append(reqs, reqItem{dirStr: dirStr, dirWord: dirWord, stopID: st.ID, codi: codi})
			}
		}
	}
	if len(reqs) == 0 {
		return nil
	}

	samples := make(map[string][]gironaArrival, len(reqs))
	var smu sync.Mutex
	fetchReqs := func(batch []reqItem, normalizeDir bool) {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for _, r := range batch {
			wg.Add(1)
			go func(item reqItem) {
				defer wg.Done()
				recoverRun("Girona:busLineBuses", func() {
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-ctx.Done():
						return
					}
					arr, fetchedAt, ok := fetchGironaAppBus(ctx, lineNum, item.dirWord, item.codi, now)
					if !ok || len(arr) == 0 {
						return
					}
					if fetchedAt.IsZero() {
						fetchedAt = now
					}
					if normalizeDir {
						arr = cloneGironaArrivalsWithDir(arr, item.dirStr)
					} else {
						stamped := make([]gironaArrival, len(arr))
						copy(stamped, arr)
						arr = stamped
					}
					for i := range arr {
						if arr[i].FetchedAt.IsZero() {
							arr[i].FetchedAt = fetchedAt
						}
					}
					smu.Lock()
					defer smu.Unlock()
					samples[item.dirStr+"\x00"+item.stopID] = arr
				})
			}(r)
		}
		wg.Wait()
	}
	fetchReqs(reqs, false)

	// TMG Girona omits direction_id in GTFS, so inferred 0/1 may be inverted
	// relative to appbus anada/tornada. If a sampled direction produced zero
	// live predictions, retry its sampled stops with the opposite dirWord.
	if agencyID == gironaAgencyID {
		dirHasLive := map[string]bool{}
		for _, r := range reqs {
			if hasLiveGironaArrival(samples[r.dirStr+"\x00"+r.stopID]) {
				dirHasLive[r.dirStr] = true
			}
		}
		var fallbackReqs []reqItem
		for _, r := range reqs {
			if !dirHasLive[r.dirStr] {
				r.dirWord = oppositeGironaDirWord(r.dirWord)
				fallbackReqs = append(fallbackReqs, r)
			}
		}
		if len(fallbackReqs) > 0 {
			fetchReqs(fallbackReqs, true)
		}
	}

	records := gironaEstimateLineBusRecords(agencyID, route, prof, direction, samples, now)

	// Record live prediction vs GTFS timetable delays into /dades (in-memory only).
	for di := range prof.Directions {
		d := &prof.Directions[di]
		dirStr := strconv.Itoa(d.DirectionID)
		for _, st := range d.Stops {
			arrs, ok := samples[dirStr+"\x00"+st.ID]
			if !ok || len(arrs) == 0 {
				continue
			}
			for _, a := range arrs {
				if a.RealTime && a.MinutesAway >= 0 && a.MinutesAway <= 25 {
					obsAt := a.FetchedAt
					if obsAt.IsZero() {
						obsAt = now
					}
					recordScheduleLiveDelay(ctx, agencyID, route.Code, st.ID, st.Name, d.DirectionID, obsAt.Add(time.Duration(a.MinutesAway)*time.Minute), now)
					break // score soonest live bus per sampled stop
				}
			}
		}
	}

	func() {
		gironaLineCache.mu.Lock()
		defer gironaLineCache.mu.Unlock()
		if len(gironaLineCache.entries) >= gironaLineCacheMax {
			for k, v := range gironaLineCache.entries {
				if now.Sub(v.at) > gironaCacheTTL {
					delete(gironaLineCache.entries, k)
				}
			}
			if len(gironaLineCache.entries) >= gironaLineCacheMax {
				gironaLineCache.entries = map[string]gironaLineCacheEntry{}
			}
		}
		gironaLineCache.entries[cacheKey] = gironaLineCacheEntry{at: now, buses: append([]estimatedBusRecord(nil), records...)}
	}()

	return records
}

// gironaBusLineBuses samples up to gironaSamplePerDir stops per visible
// direction via Girona's appbus endpoint (sharing the 20 s per-stop cache
// plus a 20 s per-line cache) to estimate bus positions on the single-line view.
func gironaBusLineBuses(ctx context.Context, agencyID string, op *rtCatalogOp, code, direction string, now time.Time) []any {
	records := gironaBusLineBusRecords(ctx, agencyID, op, code, direction, now)
	out := materializeEstimatedBusRecords(records, now, nil)
	if out == nil {
		return []any{}
	}
	return out
}

// Background poller for TMG Girona city buses so estimated live pins appear
// on the homepage network map (1 line every 12 s across ~8 lines = ~96 s cycle).
const (
	gironaPollStep   = 12 * time.Second
	gironaLineMaxAge = 4 * time.Minute
)

type gironaFleetSnap struct {
	at       time.Time
	vehicles []estimatedBusRecord
}

var gironaFleetLive atomic.Pointer[gironaFleetSnap]

func startGironaPoller() (stop func()) {
	if os.Getenv("ARRIBO_GIRONA") != "1" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		byLine := map[string]struct {
			at    time.Time
			buses []estimatedBusRecord
		}{}
		idx := 0
		errStreak := 0
		var lastErrLog time.Time
		publish := func(now time.Time) {
			var out []estimatedBusRecord
			for k, v := range byLine {
				if now.Sub(v.at) > gironaLineMaxAge {
					delete(byLine, k)
					continue
				}
				out = append(out, v.buses...)
			}
			gironaFleetLive.Store(&gironaFleetSnap{at: now, vehicles: out})
		}
		// Short initial delay so GTFS catalog finishes loading first.
		select {
		case <-ctx.Done():
			return
		case <-time.After(8 * time.Second):
		}
		for {
			if recoverRun("Girona", func() {
				type pollTarget struct {
					agencyID string
					op       *rtCatalogOp
					code     string
				}
				var targets []pollTarget
				if v, ok := rtCatalog.Load(gironaAgencyID); ok {
					op := v.(*rtCatalogOp)
					for _, line := range op.Lines {
						if isGironaAppBusLine(gironaAgencyID, line.Code) {
							targets = append(targets, pollTarget{agencyID: gironaAgencyID, op: op, code: line.Code})
						}
					}
				}
				if v, ok := rtCatalog.Load(gencatBusAgencyID); ok {
					op := v.(*rtCatalogOp)
					for _, line := range op.Lines {
						if isGironaAppBusLine(gencatBusAgencyID, line.Code) {
							targets = append(targets, pollTarget{agencyID: gencatBusAgencyID, op: op, code: line.Code})
						}
					}
				}
				if len(targets) > 0 {
					t := targets[idx%len(targets)]
					idx++
					pctx, pcancel := context.WithTimeout(ctx, 15*time.Second)
					defer pcancel()
					recs := gironaBusLineBusRecords(pctx, t.agencyID, t.op, t.code, "both", time.Now())
					now := time.Now()
					key := t.agencyID + ":" + t.code
					byLine[key] = struct {
						at    time.Time
						buses []estimatedBusRecord
					}{at: now, buses: recs}
					publish(now)
					if len(recs) == 0 {
						errStreak++
						if errStreak >= 5 && now.Sub(lastErrLog) >= 2*time.Minute {
							lastErrLog = now
							log.Printf("[Girona] %d consecutive empty line polls (latest: %s)", errStreak, key)
						}
					} else {
						errStreak = 0
					}
				}
			}) {
				errStreak++
			}
			wait := gironaPollStep
			if errStreak >= 5 {
				shift := errStreak - 4
				if shift > 3 {
					shift = 3
				}
				wait = gironaPollStep * time.Duration(1<<shift)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	log.Printf("[Girona] background bus estimator started (ARRIBO_GIRONA=1)")
	return func() {
		cancel()
		<-done
		gironaFleetLive.Store(nil)
	}
}

// gironaAllVehicles returns the latest estimated TMG Girona city buses for
// /api/moventis?bbox=... on the homepage network map.
func gironaAllVehicles(now time.Time, box *trainBox) []any {
	snap := gironaFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > gironaLineMaxAge {
		return nil
	}
	return materializeEstimatedBusRecords(snap.vehicles, now, box)
}

// gironaVehicleCounts counts active TMG Girona buses directly from the atomic
// snapshot without allocating an intermediate []any slice.
func gironaVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	snap := gironaFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > gironaLineMaxAge {
		return feedVehicleCounts{}
	}
	return countEstimatedBusRecords(snap.vehicles, now, box)
}
