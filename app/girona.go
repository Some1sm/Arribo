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
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	gironaCatalogRefresh  = 24 * time.Hour
)

var (
	gironaAppBusURL         = "https://web2.girona.cat/appbus/cat/busos_json.php"
	gironaAppIndexURL       = "https://web2.girona.cat/appbus/cat/app_index.php"
	gironaCatalogFetchDelay = 500 * time.Millisecond
)

// gironaAppBusAllLines lists all 13 lines published by web2.girona.cat/appbus
// (8 TMG Girona urban lines + 5 TEISA Girona/Salt urban lines).
var gironaAppBusAllLines = []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "16"}

// gironaTeisaOwn are the same lines under TEISA's own codes (teisa.go).
var gironaTeisaOwn = map[string]string{"L3": "3", "L4": "4", "L6": "6", "L9": "9", "L16": "16"}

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

func gironaAgencyName(agencyID string, route rtRoute) string {
	if agencyID == gencatBusAgencyID {
		return lineCompany(gencatBusOperator, route)
	}
	if agencyID == teisaAgencyID {
		return teisaOperator.Name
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
	case teisaAgencyID:
		return gironaTeisaOwn[strings.ToUpper(strings.TrimSpace(code))]
	default:
		return ""
	}
}

// gironaTeisaAgency is whose copy of TEISA's lines in Girona is listed.
func gironaTeisaAgency() string {
	if op := catalogOp(teisaAgencyID); op != nil && len(op.Lines) > 0 {
		return teisaAgencyID
	}
	return gencatBusAgencyID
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
	if agencyID == teisaAgencyID {
		return "" // its codes are its own: found by name (gironaStopCodiForLine)
	}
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

// --- Stop-name normalization, stop-code fallback & dynamic direction mapping ---

var (
	reGironaParen     = regexp.MustCompile(`\([^)]*\)`)
	reGironaNonAlnum  = regexp.MustCompile(`[^a-z0-9]+`)
	reGironaMuniPref  = regexp.MustCompile(`^(?:girona|salt|sarria de ter|sant julia de ramis|vilablareix|aiguaviva|fornells de la selva)\s*[-,:]\s*`)
	reGironaDestPref  = regexp.MustCompile(`^destinacio\s+`)
	reGironaWeekendRe = regexp.MustCompile(`\b(?:nomes\s+(?:dissabte|dissabtes|diumenge|diumenges|festiu|festius|cap\s+de\s+setmana|caps\s+de\s+setmana)|cap\s+de\s+setmana|caps\s+de\s+setmana|dissabtes\s+i\s+festius|diumenges\s+i\s+festius|dissabtes\s+i\s+diumenges|weekend)\b`)
)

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

func (e gironaCacheEntry) when() time.Time { return e.at }

var gironaCache = newAnswers[gironaCacheEntry](gironaCacheTTL, gironaCacheMaxEntries)

const gironaNegTTL = 15 * time.Second

// gironaWeb is the host of a page of Girona's web app.
func gironaWeb(page string, max int64) webSource {
	return webSource{"girona:" + upstreamHostKey(page), upstreamBackoffConfig{Base: gironaNegTTL, Min: gironaNegTTL / 2, Max: 5 * time.Minute}, max}
}

func stampGironaArrivalsDir(arr []gironaArrival, gtfsDir string) []gironaArrival {
	if len(arr) == 0 || gtfsDir == "" {
		return arr
	}
	out := make([]gironaArrival, len(arr))
	for i, a := range arr {
		a.Direction = gtfsDir
		out[i] = a
	}
	return out
}

func fetchGironaAppBusWithDir(ctx context.Context, lineNum, dirWord, gtfsDir, stopID string, now time.Time) ([]gironaArrival, time.Time, bool) {
	if gtfsDir == "" {
		gtfsDir = "0"
		if dirWord == "tornada" {
			gtfsDir = "1"
		}
	}
	key := lineNum + "|" + dirWord + "|" + stopID
	e, ok := gironaCache.get(ctx, key, now, func() (gironaCacheEntry, time.Duration, bool) {
		arr, rest, err := askGironaAppBus(ctx, key, lineNum, dirWord, gtfsDir, stopID, now)
		return gironaCacheEntry{at: now, arrivals: arr}, rest, err == nil
	})
	if !ok {
		return nil, time.Time{}, false
	}
	return stampGironaArrivalsDir(e.arrivals, gtfsDir), e.at, true
}

// askGironaAppBus asks the web app about a stop, and says how long to leave the
// stop alone when that fails.
func askGironaAppBus(ctx context.Context, key, lineNum, dirWord, gtfsDir, stopID string, now time.Time) (arr []gironaArrival, rest time.Duration, err error) {
	src := gironaWeb(gironaAppBusURL, 256<<10)
	if src.resting() {
		return nil, 0, errResting
	}
	q := url.Values{}
	q.Set("linia", lineNum)
	q.Set("dir", dirWord)
	q.Set("codi", stopID)
	q.Set("_", strconv.FormatInt(now.UnixMilli(), 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gironaAppBusURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Referer", gironaAppBusReferer)
	defer func() { sourcesHealth.note(ctx, srcGirona, err, now) }()
	body, err := src.ask(rtHTTP, req)
	if err != nil {
		rest = gironaNegTTL
		if refused := (*httpStatusError)(nil); errors.As(err, &refused) {
			rest = max(rest, refused.rest)
		}
		return nil, rest, err
	}
	if arr, err = parseGironaBusosJSON(body, gtfsDir, now); err != nil {
		return nil, 0, err
	}
	if gironaAnswer.repeats(key, gironaSaid(arr), now) {
		return nil, 0, errNoAnswer // minutes that never pass: at night too
	}
	for i := range arr {
		arr[i].FetchedAt = now
	}
	return arr, 0, nil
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
	if lineNum == "" {
		return nil
	}
	cat := gironaCatalogGetLine(lineNum)
	prof := gironaProfileForLine(agencyID, lineCode)
	dirMap := gironaResolveDirectionMap(agencyID, prof, cat)

	type dirQuery struct {
		gtfsDir string
		dirWord string
		codi    string
	}
	wantDirs := []string{"0", "1"}
	if direction == "0" || direction == "1" {
		wantDirs = []string{direction}
	} else if own := gironaStopDirections(cat, dirMap, agencyID, stop); len(own) > 0 {
		wantDirs = own
	}
	var queries []dirQuery
	for _, gd := range wantDirs {
		dw := dirMap[gd]
		if dw == "" {
			if gd == "1" {
				dw = "tornada"
			} else {
				dw = "anada"
			}
		}
		stopIdx, totalStops := gironaFindStopInProfile(prof, gd, stop.ID)
		codi := gironaStopCodiForLine(agencyID, lineNum, dw, stop, stopIdx, totalStops)
		if codi == "" {
			continue
		}
		queries = append(queries, dirQuery{gtfsDir: gd, dirWord: dw, codi: codi})
	}
	if len(queries) == 0 {
		return nil
	}
	type gironaFetchedArrival struct {
		arr       gironaArrival
		fetchedAt time.Time
	}
	var all []gironaFetchedArrival
	if len(queries) == 1 {
		q := queries[0]
		if arr, fetchedAt, ok := fetchGironaAppBusWithDir(ctx, lineNum, q.dirWord, q.gtfsDir, q.codi, now); ok {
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
		// relative to appbus anada/tornada. Without its own stop lists to tell,
		// ask the opposite one when the primary returns no live predictions.
		primaryHasLive := false
		for _, item := range all {
			if item.arr.RealTime {
				primaryHasLive = true
				break
			}
		}
		if agencyID == gironaAgencyID && cat == nil && !primaryHasLive {
			if altArr, altFetchedAt, ok := fetchGironaAppBusWithDir(ctx, lineNum, oppositeGironaDirWord(q.dirWord), q.gtfsDir, q.codi, now); ok && hasLiveGironaArrival(altArr) {
				if altFetchedAt.IsZero() {
					altFetchedAt = now
				}
				all = all[:0]
				for _, a := range cloneGironaArrivalsWithDir(altArr, q.gtfsDir) {
					ts := a.FetchedAt
					if ts.IsZero() {
						ts = altFetchedAt
					}
					all = append(all, gironaFetchedArrival{arr: a, fetchedAt: ts})
				}
			}
		}
	} else {
		results := make([][]gironaFetchedArrival, len(queries))
		var wg sync.WaitGroup
		for i, q := range queries {
			wg.Add(1)
			go func(idx int, dq dirQuery) {
				defer wg.Done()
				recoverRun("Girona:liveDepartures", func() {
					if arr, fetchedAt, ok := fetchGironaAppBusWithDir(ctx, lineNum, dq.dirWord, dq.gtfsDir, dq.codi, now); ok {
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
			}(i, q)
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
	due := func(f gironaFetchedArrival) time.Time {
		return f.fetchedAt.Add(time.Duration(f.arr.MinutesAway) * time.Minute)
	}
	sort.SliceStable(active, func(i, j int) bool { return due(active[i]).Before(due(active[j])) })
	// Load GTFS scheduled departures once so live arrivals show delay vs. timetable.
	var gtfsDeps []railDeparture
	if tt, err := sharedRailTT.get(agencyID); err == nil && tt != nil {
		dirInt := -1
		if direction == "0" {
			dirInt = 0
		} else if direction == "1" {
			dirInt = 1
		}
		gtfsDeps = tt.knownDepartures(ctx, lineCode, stop.ID, dirInt, now)
	}
	deps := []any{}
	expected := make([]time.Time, len(active))
	for i, item := range active {
		if item.arr.RealTime {
			expected[i] = item.fetchedAt.Add(time.Duration(item.arr.MinutesAway) * time.Minute)
		}
	}
	trips := matchForecasts(expected, gtfsDeps)
	for i, item := range active {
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
			status, badge, src = "live", "Previsió", "girona_appbus_unofficial"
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

// Background poller for TMG Girona city buses so estimated live pins appear
// on the homepage network map (1 line every 12 s across ~8 lines = ~96 s cycle).
const (
	gironaPollStep   = 12 * time.Second
	gironaLineMaxAge = 4 * time.Minute
)
