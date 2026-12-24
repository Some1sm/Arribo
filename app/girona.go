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
	"path/filepath"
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

// --- Girona appbus catalog (app_index.php) sync & dynamic resolution ---

type gironaAppBusStop struct {
	Codi string `json:"codi"`
	Name string `json:"name"`
}

type gironaAppBusLineCatalog struct {
	LineNum      string             `json:"lineNum"`
	AnadaLabel   string             `json:"anadaLabel"`
	TornadaLabel string             `json:"tornadaLabel"`
	AnadaStops   []gironaAppBusStop `json:"anadaStops"`
	TornadaStops []gironaAppBusStop `json:"tornadaStops"`
}

func (c *gironaAppBusLineCatalog) stopsForDir(dirWord string) []gironaAppBusStop {
	if c == nil {
		return nil
	}
	switch dirWord {
	case "anada":
		return c.AnadaStops
	case "tornada":
		return c.TornadaStops
	default:
		out := make([]gironaAppBusStop, 0, len(c.AnadaStops)+len(c.TornadaStops))
		out = append(out, c.AnadaStops...)
		out = append(out, c.TornadaStops...)
		return out
	}
}

func (c *gironaAppBusLineCatalog) stopNameByCodi(dirWord, codi string) string {
	if c == nil || codi == "" {
		return ""
	}
	for _, st := range c.stopsForDir(dirWord) {
		if st.Codi == codi {
			return st.Name
		}
	}
	return ""
}

type gironaAppBusCatalogFile struct {
	SavedAt time.Time                           `json:"savedAt"`
	Lines   map[string]*gironaAppBusLineCatalog `json:"lines"`
}

var gironaCatalog = struct {
	mu         sync.RWMutex
	loaded     bool
	loadedPath string
	savedAt    time.Time
	lines      map[string]*gironaAppBusLineCatalog
}{
	lines: map[string]*gironaAppBusLineCatalog{},
}

func gironaCacheDir() string {
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = filepath.Join(appRoot, "data")
	}
	return filepath.Join(dataDir, "girona")
}

func gironaCatalogPath() string {
	return filepath.Join(gironaCacheDir(), "appbus_catalog.json")
}

// loadGironaCatalogFromDisk loads DATA_DIR/girona/appbus_catalog.json into memory.
// Returns the number of lines loaded.
func loadGironaCatalogFromDisk() int {
	path := gironaCatalogPath()
	b, err := os.ReadFile(path)
	if err != nil {
		gironaCatalog.mu.Lock()
		gironaCatalog.loaded = true
		gironaCatalog.loadedPath = path
		gironaCatalog.mu.Unlock()
		return 0
	}
	var cf gironaAppBusCatalogFile
	if err := json.Unmarshal(b, &cf); err != nil || len(cf.Lines) == 0 {
		gironaCatalog.mu.Lock()
		gironaCatalog.loaded = true
		gironaCatalog.loadedPath = path
		gironaCatalog.mu.Unlock()
		return 0
	}
	valid := make(map[string]*gironaAppBusLineCatalog, len(cf.Lines))
	for k, v := range cf.Lines {
		if v == nil || (len(v.AnadaStops) == 0 && len(v.TornadaStops) == 0) {
			continue
		}
		if v.LineNum == "" {
			v.LineNum = k
		}
		valid[k] = v
	}
	gironaCatalog.mu.Lock()
	gironaCatalog.lines = valid
	gironaCatalog.savedAt = cf.SavedAt
	gironaCatalog.loaded = true
	gironaCatalog.loadedPath = path
	gironaCatalog.mu.Unlock()
	return len(valid)
}

func saveGironaCatalogToDisk() error {
	path := gironaCatalogPath()
	gironaCatalog.mu.RLock()
	if len(gironaCatalog.lines) == 0 {
		gironaCatalog.mu.RUnlock()
		return nil
	}
	cf := gironaAppBusCatalogFile{
		SavedAt: gironaCatalog.savedAt,
		Lines:   make(map[string]*gironaAppBusLineCatalog, len(gironaCatalog.lines)),
	}
	for k, v := range gironaCatalog.lines {
		cf.Lines[k] = v
	}
	gironaCatalog.mu.RUnlock()
	if cf.SavedAt.IsZero() {
		cf.SavedAt = time.Now()
	}
	op, err := writeJSONAtomic(path, cf)
	if err != nil {
		return fmt.Errorf("girona catalog %s %s: %w", op, path, err)
	}
	return nil
}

func gironaEnsureCatalogLoaded() {
	path := gironaCatalogPath()
	gironaCatalog.mu.RLock()
	need := !gironaCatalog.loaded || gironaCatalog.loadedPath != path
	gironaCatalog.mu.RUnlock()
	if need {
		loadGironaCatalogFromDisk()
	}
}

func gironaCatalogGetLine(lineNum string) *gironaAppBusLineCatalog {
	if lineNum == "" {
		return nil
	}
	gironaEnsureCatalogLoaded()
	gironaCatalog.mu.RLock()
	defer gironaCatalog.mu.RUnlock()
	return gironaCatalog.lines[lineNum]
}

func gironaCatalogNeedsSync(now time.Time) bool {
	gironaEnsureCatalogLoaded()
	gironaCatalog.mu.RLock()
	defer gironaCatalog.mu.RUnlock()
	if len(gironaCatalog.lines) < len(gironaAppBusAllLines) {
		return true
	}
	if gironaCatalog.savedAt.IsZero() || now.Sub(gironaCatalog.savedAt) >= gironaCatalogRefresh {
		return true
	}
	return false
}

var (
	reGironaBotoAnada   = regexp.MustCompile(`(?is)<a\b[^>]*\bid\s*=\s*["']boto_anada["'][^>]*>(.*?)</a>`)
	reGironaBotoTornada = regexp.MustCompile(`(?is)<a\b[^>]*\bid\s*=\s*["']boto_tornada["'][^>]*>(.*?)</a>`)
	reGironaParadesUL   = regexp.MustCompile(`(?is)<ul\b[^>]*\bid\s*=\s*["'](parades_(?:anada|tornada))["'][^>]*>(.*?)</ul>`)
	reGironaStopLI      = regexp.MustCompile(`(?is)<li\b([^>]*)>(.*?)</li>`)
	reGironaAttrCodi    = regexp.MustCompile(`(?i)\bdata-codi\s*=\s*["']([^"']+)["']`)
	reGironaAttrDir     = regexp.MustCompile(`(?i)\bdata-dir\s*=\s*["']([^"']+)["']`)
	reGironaNomP        = regexp.MustCompile(`(?is)<p\b[^>]*\bclass\s*=\s*["'][^"']*\bnom\b[^"']*["'][^>]*>(.*?)</p>`)
	reGironaSpanTag     = regexp.MustCompile(`(?is)<span\b[^>]*>.*?</span>`)
	reGironaLeadCodi    = regexp.MustCompile(`^\d+\s*\|\s*`)
)

func cleanGironaHTMLText(raw string) string {
	s := reTag.ReplaceAllString(raw, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

func cleanGironaStopName(liBody string) string {
	src := liBody
	if m := reGironaNomP.FindStringSubmatch(liBody); len(m) == 2 {
		src = m[1]
	}
	src = reGironaSpanTag.ReplaceAllString(src, " ")
	name := cleanGironaHTMLText(src)
	name = reGironaLeadCodi.ReplaceAllString(name, "")
	return strings.TrimSpace(name)
}

// parseGironaAppIndexHTML extracts #boto_anada, #boto_tornada, and all
// <li data-codi="..." data-dir="..."> stop entries from #parades_anada and
// #parades_tornada on web2.girona.cat/appbus/cat/app_index.php?linia=<n>.
func parseGironaAppIndexHTML(lineNum string, body []byte) (*gironaAppBusLineCatalog, error) {
	src := string(body)
	cat := &gironaAppBusLineCatalog{LineNum: lineNum}
	if m := reGironaBotoAnada.FindStringSubmatch(src); len(m) == 2 {
		cat.AnadaLabel = cleanGironaHTMLText(m[1])
	}
	if m := reGironaBotoTornada.FindStringSubmatch(src); len(m) == 2 {
		cat.TornadaLabel = cleanGironaHTMLText(m[1])
	}

	seenAnada := map[string]bool{}
	seenTornada := map[string]bool{}
	addStop := func(dirWord, codi, name string) {
		codi = strings.TrimSpace(codi)
		if !isNumericStopCode(codi) {
			return
		}
		switch dirWord {
		case "anada":
			if !seenAnada[codi] {
				seenAnada[codi] = true
				cat.AnadaStops = append(cat.AnadaStops, gironaAppBusStop{Codi: codi, Name: name})
			}
		case "tornada":
			if !seenTornada[codi] {
				seenTornada[codi] = true
				cat.TornadaStops = append(cat.TornadaStops, gironaAppBusStop{Codi: codi, Name: name})
			}
		}
	}

	parseBlock := func(defaultDir, block string) {
		for _, m := range reGironaStopLI.FindAllStringSubmatch(block, -1) {
			attrs, inner := m[1], m[2]
			cm := reGironaAttrCodi.FindStringSubmatch(attrs)
			if len(cm) < 2 {
				continue
			}
			dirWord := defaultDir
			if dm := reGironaAttrDir.FindStringSubmatch(attrs); len(dm) == 2 {
				d := strings.ToLower(strings.TrimSpace(dm[1]))
				if d == "anada" || d == "tornada" {
					dirWord = d
				}
			}
			addStop(dirWord, cm[1], cleanGironaStopName(inner))
		}
	}

	ulMatches := reGironaParadesUL.FindAllStringSubmatch(src, -1)
	if len(ulMatches) > 0 {
		for _, m := range ulMatches {
			ulID := strings.ToLower(m[1])
			defaultDir := "anada"
			if ulID == "parades_tornada" {
				defaultDir = "tornada"
			}
			parseBlock(defaultDir, m[2])
		}
	} else {
		// Fallback if UL wrappers change: scan all <li> with explicit data-dir.
		parseBlock("", src)
	}

	if len(cat.AnadaStops) == 0 && len(cat.TornadaStops) == 0 {
		return nil, fmt.Errorf("no appbus stops parsed for line %s", lineNum)
	}
	return cat, nil
}

func fetchGironaAppIndexLine(ctx context.Context, lineNum string) (*gironaAppBusLineCatalog, error) {
	backoffKey := "girona:" + upstreamHostKey(gironaAppIndexURL)
	if upstreamGuard.inCooldown(backoffKey) {
		return nil, errors.New("girona appbus host in cooldown")
	}
	q := url.Values{}
	q.Set("linia", lineNum)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gironaAppIndexURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Arribo transit observatory)")
	req.Header.Set("Referer", gironaAppBusReferer)
	res, err := rtHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		upstreamGuard.recordResponse(backoffKey, res, upstreamBackoffConfig{
			Base: gironaNegTTL,
			Min:  gironaNegTTL / 2,
			Max:  5 * time.Minute,
		})
		return nil, fmt.Errorf("app_index.php?linia=%s HTTP %d", lineNum, res.StatusCode)
	}
	upstreamGuard.recordSuccess(backoffKey)
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return parseGironaAppIndexHTML(lineNum, body)
}

// syncGironaAppBusCatalog fetches all 13 app_index.php pages with polite
// spacing, merges successful results into memory (preserving existing cached
// lines on partial failure), and atomically writes DATA_DIR/girona/appbus_catalog.json.
func syncGironaAppBusCatalog(ctx context.Context, now time.Time) int {
	gironaEnsureCatalogLoaded()
	updated := make(map[string]*gironaAppBusLineCatalog, len(gironaAppBusAllLines))
	for i, lineNum := range gironaAppBusAllLines {
		if ctx.Err() != nil {
			break
		}
		if i > 0 && gironaCatalogFetchDelay > 0 {
			select {
			case <-ctx.Done():
				break
			case <-time.After(gironaCatalogFetchDelay):
			}
		}
		lctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		cat, err := fetchGironaAppIndexLine(lctx, lineNum)
		cancel()
		if err != nil {
			continue
		}
		updated[lineNum] = cat
	}
	if len(updated) == 0 {
		return 0
	}
	path := gironaCatalogPath()
	gironaCatalog.mu.Lock()
	if gironaCatalog.lines == nil {
		gironaCatalog.lines = map[string]*gironaAppBusLineCatalog{}
	}
	for k, v := range updated {
		gironaCatalog.lines[k] = v
	}
	gironaCatalog.savedAt = now
	gironaCatalog.loaded = true
	gironaCatalog.loadedPath = path
	gironaCatalog.mu.Unlock()
	if err := saveGironaCatalogToDisk(); err != nil {
		log.Printf("[Girona] %v", err)
	}
	return len(updated)
}

// --- Stop-name normalization, stop-code fallback & dynamic direction mapping ---

var (
	reGironaParen     = regexp.MustCompile(`\([^)]*\)`)
	reGironaNonAlnum  = regexp.MustCompile(`[^a-z0-9]+`)
	reGironaMuniPref  = regexp.MustCompile(`^(?:girona|salt|sarria de ter|sant julia de ramis|vilablareix|aiguaviva|fornells de la selva)\s*[-,:]\s*`)
	reGironaDestPref  = regexp.MustCompile(`^destinacio\s+`)
	reGironaWeekendRe = regexp.MustCompile(`\b(?:nomes\s+(?:dissabte|dissabtes|diumenge|diumenges|festiu|festius|cap\s+de\s+setmana|caps\s+de\s+setmana)|cap\s+de\s+setmana|caps\s+de\s+setmana|dissabtes\s+i\s+festius|diumenges\s+i\s+festius|dissabtes\s+i\s+diumenges|weekend)\b`)
)

var gironaStopWords = map[string]bool{
	"c": true, "carrer": true, "av": true, "avgda": true, "avinguda": true,
	"pl": true, "placa": true, "pg": true, "passeig": true, "rbla": true, "rambla": true,
	"ctra": true, "carretera": true, "de": true, "del": true, "dels": true, "d": true,
	"la": true, "les": true, "el": true, "els": true, "l": true, "i": true, "a": true, "al": true,
	"per": true, "num": true, "n": true, "s": true,
	"girona": true, "salt": true, "sarria": true, "ter": true, "sant": true, "julia": true, "ramis": true,
}

func gironaNormStopName(s string) string {
	n := foldAccents(s)
	n = reGironaDestPref.ReplaceAllString(n, "")
	n = reGironaParen.ReplaceAllString(n, " ")
	n = reGironaMuniPref.ReplaceAllString(n, "")
	n = reGironaNonAlnum.ReplaceAllString(n, " ")
	return strings.TrimSpace(n)
}

func gironaNormTokens(s string) []string {
	n := gironaNormStopName(s)
	if n == "" {
		return nil
	}
	fields := strings.Fields(n)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if gironaStopWords[f] {
			continue
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return fields
	}
	return out
}

func gironaNameSimilarity(a, b string) float64 {
	na := gironaNormStopName(a)
	nb := gironaNormStopName(b)
	if na == "" || nb == "" {
		return 0
	}
	if na == nb {
		return 1.0
	}
	ta := gironaNormTokens(a)
	tb := gironaNormTokens(b)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	setA := make(map[string]bool, len(ta))
	for _, t := range ta {
		setA[t] = true
	}
	setB := make(map[string]bool, len(tb))
	for _, t := range tb {
		setB[t] = true
	}
	inter := 0
	for t := range setA {
		if setB[t] {
			inter++
		}
	}
	if inter == 0 {
		return 0
	}
	union := len(setA) + len(setB) - inter
	jaccard := float64(inter) / float64(union)
	minLen := len(setA)
	if len(setB) < minLen {
		minLen = len(setB)
	}
	containment := float64(inter) / float64(minLen)
	if containment == 1.0 && minLen >= 2 {
		return math.Max(jaccard, 0.85)
	}
	return 0.6*jaccard + 0.4*containment
}

// gironaIsWeekendOnlyStop reports whether a stop's GTFS or appbus name marks
// it as weekend/holiday-only service when queried on a Monday–Friday weekday.
func gironaIsWeekendOnlyStop(stopName, catName string, now time.Time) bool {
	wd := now.In(madrid).Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return false
	}
	if stopName != "" && reGironaWeekendRe.MatchString(foldAccents(stopName)) {
		return true
	}
	if catName != "" && reGironaWeekendRe.MatchString(foldAccents(catName)) {
		return true
	}
	return false
}

// gironaStopCodiForLine resolves the valid appbus `codi` for a stop on a given
// line and direction ("anada", "tornada", or ""). When the app_index.php
// catalog is loaded for lineNum, numeric stop_codes are validated against the
// line's known appbus codes; missing, "null", or non-appbus Generalitat codes
// are resolved via normalized stop-name and direction-sequence matching.
func gironaStopCodiForLine(agencyID, lineNum, dirWord string, stop rtLineStop, stopIdx, totalStops int) string {
	cat := gironaCatalogGetLine(lineNum)
	if cat == nil {
		return gironaStopCodi(agencyID, stop)
	}
	dirStops := cat.stopsForDir(dirWord)
	if len(dirStops) == 0 {
		dirStops = cat.stopsForDir("")
	}
	validCodes := make(map[string]bool, len(dirStops))
	for _, s := range dirStops {
		validCodes[s.Codi] = true
	}
	if sc := strings.TrimSpace(stop.StopCode); isNumericStopCode(sc) && validCodes[sc] {
		return sc
	}
	if agencyID != gencatBusAgencyID {
		if id := strings.TrimSpace(stop.ID); isNumericStopCode(id) && validCodes[id] {
			return id
		}
	}
	if strings.TrimSpace(stop.Name) == "" || len(dirStops) == 0 {
		return ""
	}
	bestCodi := ""
	bestScore := 0.0
	for ci, cs := range dirStops {
		sim := gironaNameSimilarity(stop.Name, cs.Name)
		if sim < 0.60 {
			continue
		}
		score := sim
		// Tie-break duplicate/similar names using relative sequence position.
		if stopIdx >= 0 && totalStops > 1 && len(dirStops) > 1 {
			relGTFS := float64(stopIdx) / float64(totalStops-1)
			relCat := float64(ci) / float64(len(dirStops)-1)
			dist := math.Abs(relGTFS - relCat)
			score += 0.15 * (1.0 - dist)
		}
		if score > bestScore {
			bestScore = score
			bestCodi = cs.Codi
		}
	}
	return bestCodi
}

func gironaScoreDirection(agencyID string, d *rtLineDirection, catStops []gironaAppBusStop, oppStops []gironaAppBusStop, dirLabel string) float64 {
	if d == nil || len(d.Stops) == 0 || len(catStops) == 0 {
		return 0
	}
	catCodeIdx := make(map[string]int, len(catStops))
	for i, s := range catStops {
		catCodeIdx[s.Codi] = i
	}
	oppCodes := make(map[string]bool, len(oppStops))
	for _, s := range oppStops {
		oppCodes[s.Codi] = true
	}
	oppNames := make(map[string]bool, len(oppStops))
	for _, s := range oppStops {
		if n := gironaNormStopName(s.Name); n != "" {
			oppNames[n] = true
		}
	}

	score := 0.0
	matchedIndices := make([]int, 0, len(d.Stops))
	for _, st := range d.Stops {
		code := gironaStopCodi(agencyID, *st)
		if code != "" {
			if idx, ok := catCodeIdx[code]; ok {
				if oppCodes[code] {
					score += 3.0
				} else {
					score += 6.0
				}
				matchedIndices = append(matchedIndices, idx)
				continue
			}
		}
		bestIdx := -1
		bestSim := 0.0
		for ci, cs := range catStops {
			sim := gironaNameSimilarity(st.Name, cs.Name)
			if sim > bestSim {
				bestSim = sim
				bestIdx = ci
			}
		}
		if bestIdx >= 0 && bestSim >= 0.70 {
			pts := 3.0 * bestSim
			if n := gironaNormStopName(catStops[bestIdx].Name); n != "" && !oppNames[n] {
				pts += 1.5
			}
			score += pts
			matchedIndices = append(matchedIndices, bestIdx)
		}
	}

	// Sequence order signal: stops in the matching direction progress forward
	// through catStops, whereas the opposite direction runs backward.
	for i := 1; i < len(matchedIndices); i++ {
		if matchedIndices[i] > matchedIndices[i-1] {
			score += 2.0
		} else if matchedIndices[i] < matchedIndices[i-1] {
			score -= 2.0
		}
	}

	// Terminus / headsign label signal against #boto_anada / #boto_tornada.
	if dirLabel != "" {
		if d.Headsign != "" {
			if sim := gironaNameSimilarity(d.Headsign, dirLabel); sim >= 0.50 {
				score += 8.0 * sim
			}
		}
		lastStop := d.Stops[len(d.Stops)-1].Name
		if sim := gironaNameSimilarity(lastStop, dirLabel); sim >= 0.50 {
			score += 6.0 * sim
		}
		firstStop := d.Stops[0].Name
		if sim := gironaNameSimilarity(firstStop, dirLabel); sim >= 0.65 && gironaNameSimilarity(lastStop, dirLabel) < 0.50 {
			score -= 4.0 * sim
		}
	}
	return score
}

// gironaResolveDirectionMap derives the per-line GTFS direction_id ("0"/"1")
// to appbus direction word ("anada"/"tornada") mapping dynamically by matching
// GTFS stop codes, normalized stop names, stop sequence order, and terminus
// labels against the cached app_index.php lists.
func gironaResolveDirectionMap(agencyID string, prof *rtLineProfile, cat *gironaAppBusLineCatalog) map[string]string {
	def := map[string]string{"0": "anada", "1": "tornada"}
	if prof == nil || cat == nil || (len(cat.AnadaStops) == 0 && len(cat.TornadaStops) == 0) {
		return def
	}
	var d0, d1 *rtLineDirection
	for i := range prof.Directions {
		switch prof.Directions[i].DirectionID {
		case 0:
			d0 = &prof.Directions[i]
		case 1:
			d1 = &prof.Directions[i]
		}
	}
	if d0 == nil && d1 == nil {
		return def
	}
	normalScore := 0.0
	invertedScore := 0.0
	if d0 != nil {
		normalScore += gironaScoreDirection(agencyID, d0, cat.AnadaStops, cat.TornadaStops, cat.AnadaLabel)
		invertedScore += gironaScoreDirection(agencyID, d0, cat.TornadaStops, cat.AnadaStops, cat.TornadaLabel)
	}
	if d1 != nil {
		normalScore += gironaScoreDirection(agencyID, d1, cat.TornadaStops, cat.AnadaStops, cat.TornadaLabel)
		invertedScore += gironaScoreDirection(agencyID, d1, cat.AnadaStops, cat.TornadaStops, cat.AnadaLabel)
	}
	if invertedScore > normalScore {
		return map[string]string{"0": "tornada", "1": "anada"}
	}
	return def
}

func gironaProfileForLine(agencyID, lineCode string) *rtLineProfile {
	v, ok := rtCatalog.Load(agencyID)
	if !ok {
		return nil
	}
	op, _ := v.(*rtCatalogOp)
	if op == nil || op.Profiles == nil {
		return nil
	}
	if p := op.Profiles[lineCode]; p != nil {
		return p
	}
	for k, p := range op.Profiles {
		if strings.EqualFold(k, lineCode) {
			return p
		}
	}
	return nil
}

func gironaFindStopInProfile(prof *rtLineProfile, dirStr, stopID string) (int, int) {
	if prof == nil || stopID == "" {
		return -1, 0
	}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		if strconv.Itoa(d.DirectionID) != dirStr {
			continue
		}
		for si, st := range d.Stops {
			if st.ID == stopID {
				return si, len(d.Stops)
			}
		}
	}
	return -1, 0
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

func fetchGironaAppBus(ctx context.Context, lineNum, dirWord, stopID string, now time.Time) ([]gironaArrival, time.Time, bool) {
	gtfsDir := "0"
	if dirWord == "tornada" {
		gtfsDir = "1"
	}
	return fetchGironaAppBusWithDir(ctx, lineNum, dirWord, gtfsDir, stopID, now)
}

func fetchGironaAppBusWithDir(ctx context.Context, lineNum, dirWord, gtfsDir, stopID string, now time.Time) ([]gironaArrival, time.Time, bool) {
	if gtfsDir == "" {
		gtfsDir = "0"
		if dirWord == "tornada" {
			gtfsDir = "1"
		}
	}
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
			return stampGironaArrivalsDir(hitArr, gtfsDir), hitAt, true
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
	arr, err := parseGironaBusosJSON(body, gtfsDir, now)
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
	agencyName := gironaAgencyName(agencyID, route)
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
				busKm, onRoute := estimatedKmFromOrigin(cum[si], backKm)
				if !onRoute {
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

	cat := gironaCatalogGetLine(lineNum)
	dirMap := gironaResolveDirectionMap(agencyID, prof, cat)

	type reqItem struct {
		dirStr  string
		dirWord string
		stopID  string
		codi    string
	}
	type eligibleStop struct {
		stop rtLineStop
		codi string
	}
	var reqs []reqItem
	seen := map[string]bool{}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		dirStr := strconv.Itoa(d.DirectionID)
		if direction != "both" && direction != "" && dirStr != direction {
			continue
		}
		dirWord := dirMap[dirStr]
		if dirWord == "" {
			dirWord = "anada"
			if d.DirectionID == 1 {
				dirWord = "tornada"
			}
		}
		// Pre-filter to stops with a valid resolved appbus codi (and exclude
		// weekend-only notices on weekdays) before sampling indices.
		eligible := make([]eligibleStop, 0, len(d.Stops))
		for si, st := range d.Stops {
			if st.ID == "" {
				continue
			}
			codi := gironaStopCodiForLine(agencyID, lineNum, dirWord, *st, si, len(d.Stops))
			if codi == "" {
				continue
			}
			if gironaIsWeekendOnlyStop(st.Name, cat.stopNameByCodi(dirWord, codi), now) {
				continue
			}
			eligible = append(eligible, eligibleStop{stop: *st, codi: codi})
		}
		for _, idx := range tmbSampleStopIndices(len(eligible), gironaSamplePerDir) {
			es := eligible[idx]
			k := dirStr + "\x00" + es.stop.ID
			if !seen[k] {
				seen[k] = true
				reqs = append(reqs, reqItem{dirStr: dirStr, dirWord: dirWord, stopID: es.stop.ID, codi: es.codi})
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
					arr, fetchedAt, ok := fetchGironaAppBusWithDir(ctx, lineNum, item.dirWord, item.dirStr, item.codi, now)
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
	// relative to appbus anada/tornada. Without its own stop lists to tell, retry
	// a direction with no live predictions with the opposite dirWord.
	if agencyID == gironaAgencyID && gironaCatalogGetLine(lineNum) == nil {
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

type gironaPollTarget struct {
	agencyID string
	op       *rtCatalogOp
	code     string
}

// gironaInterleavePollTargets alternates TMG and TEISA poll targets so neither
// agency monopolizes consecutive poller slots.
func gironaInterleavePollTargets(tmg, teisa []gironaPollTarget) []gironaPollTarget {
	out := make([]gironaPollTarget, 0, len(tmg)+len(teisa))
	maxLen := len(tmg)
	if len(teisa) > maxLen {
		maxLen = len(teisa)
	}
	for i := 0; i < maxLen; i++ {
		if i < len(tmg) {
			out = append(out, tmg[i])
		}
		if i < len(teisa) {
			out = append(out, teisa[i])
		}
	}
	return out
}

// gironaPollerBackoff tracks consecutive empty-poll streaks and cooldown
// deadlines independently per agency so empty TEISA polls never throttle TMG.
type gironaPollerBackoff struct {
	errStreak  map[string]int
	nextDue    map[string]time.Time
	lastErrLog map[string]time.Time
}

func newGironaPollerBackoff() *gironaPollerBackoff {
	return &gironaPollerBackoff{
		errStreak:  map[string]int{},
		nextDue:    map[string]time.Time{},
		lastErrLog: map[string]time.Time{},
	}
}

func (b *gironaPollerBackoff) recordResult(agencyID, key string, busCount int, now time.Time) {
	if busCount > 0 {
		b.errStreak[agencyID] = 0
		delete(b.nextDue, agencyID)
		return
	}
	b.errStreak[agencyID]++
	streak := b.errStreak[agencyID]
	if streak >= 5 {
		if now.Sub(b.lastErrLog[agencyID]) >= 2*time.Minute {
			b.lastErrLog[agencyID] = now
			log.Printf("[Girona] %d consecutive empty line polls for %s (latest: %s)", streak, agencyID, key)
		}
		shift := streak - 4
		if shift > 3 {
			shift = 3
		}
		b.nextDue[agencyID] = now.Add(gironaPollStep * time.Duration(1<<shift))
	}
}

func (b *gironaPollerBackoff) agencyReady(agencyID string, now time.Time) bool {
	due, ok := b.nextDue[agencyID]
	return !ok || !now.Before(due)
}

// pickNext selects the next eligible target starting at *cursor, skipping
// agencies currently in backoff. If all targets' agencies are in backoff,
// ok is false and wait returns the delay until the earliest agency is ready.
func (b *gironaPollerBackoff) pickNext(targets []gironaPollTarget, cursor *int, now time.Time) (target gironaPollTarget, ok bool, wait time.Duration) {
	n := len(targets)
	if n == 0 {
		return gironaPollTarget{}, false, gironaPollStep
	}
	for tries := 0; tries < n; tries++ {
		t := targets[*cursor%n]
		*cursor++
		if b.agencyReady(t.agencyID, now) {
			return t, true, gironaPollStep
		}
	}
	// All agencies are in backoff; wait until the earliest nextDue.
	var earliest time.Time
	for _, t := range targets {
		if due, has := b.nextDue[t.agencyID]; has {
			if earliest.IsZero() || due.Before(earliest) {
				earliest = due
			}
		}
	}
	if earliest.IsZero() || !earliest.After(now) {
		return gironaPollTarget{}, false, gironaPollStep
	}
	w := earliest.Sub(now)
	if w < gironaPollStep {
		w = gironaPollStep
	}
	if maxWait := gironaPollStep * 8; w > maxWait {
		w = maxWait
	}
	return gironaPollTarget{}, false, w
}

func startGironaPoller() (stop func()) {
	if os.Getenv("ARRIBO_GIRONA") != "1" {
		return func() {}
	}
	// Load any cached app_index.php catalog from disk immediately so handlers
	// have valid stop codes and direction mappings on startup.
	loadGironaCatalogFromDisk()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	catDone := make(chan struct{})

	// Daily app_index.php catalog sync (13 requests per 24 h with polite spacing).
	go func() {
		defer close(catDone)
		if gironaCatalogNeedsSync(time.Now()) {
			recoverRun("Girona:catalogSync", func() {
				if n := syncGironaAppBusCatalog(ctx, time.Now()); n > 0 {
					log.Printf("[Girona] synced appbus stop catalog (%d/%d lines)", n, len(gironaAppBusAllLines))
				}
			})
		}
		ticker := time.NewTicker(gironaCatalogRefresh)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				recoverRun("Girona:catalogSync", func() {
					if n := syncGironaAppBusCatalog(ctx, now); n > 0 {
						log.Printf("[Girona] refreshed appbus stop catalog (%d/%d lines)", n, len(gironaAppBusAllLines))
					}
				})
			}
		}
	}()

	go func() {
		defer close(done)
		byLine := map[string]struct {
			at    time.Time
			buses []estimatedBusRecord
		}{}
		idx := 0
		backoff := newGironaPollerBackoff()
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
			wait := gironaPollStep
			var activeAgency, activeKey string
			if recoverRun("Girona", func() {
				var tmgTargets, teisaTargets []gironaPollTarget
				if v, ok := rtCatalog.Load(gironaAgencyID); ok {
					op := v.(*rtCatalogOp)
					for _, line := range op.Lines {
						if isGironaAppBusLine(gironaAgencyID, line.Code) {
							tmgTargets = append(tmgTargets, gironaPollTarget{agencyID: gironaAgencyID, op: op, code: line.Code})
						}
					}
				}
				if v, ok := rtCatalog.Load(gencatBusAgencyID); ok {
					op := v.(*rtCatalogOp)
					for _, line := range op.Lines {
						if isGironaAppBusLine(gencatBusAgencyID, line.Code) {
							teisaTargets = append(teisaTargets, gironaPollTarget{agencyID: gencatBusAgencyID, op: op, code: line.Code})
						}
					}
				}
				targets := gironaInterleavePollTargets(tmgTargets, teisaTargets)
				if len(targets) > 0 {
					now := time.Now()
					t, ok, nextWait := backoff.pickNext(targets, &idx, now)
					wait = nextWait
					if !ok {
						return
					}
					activeAgency = t.agencyID
					activeKey = t.agencyID + ":" + t.code
					pctx, pcancel := context.WithTimeout(ctx, 15*time.Second)
					defer pcancel()
					recs := gironaBusLineBusRecords(pctx, t.agencyID, t.op, t.code, "both", time.Now())
					now = time.Now()
					byLine[activeKey] = struct {
						at    time.Time
						buses []estimatedBusRecord
					}{at: now, buses: recs}
					publish(now)
					backoff.recordResult(activeAgency, activeKey, len(recs), now)
				}
			}) && activeAgency != "" {
				backoff.recordResult(activeAgency, activeKey, 0, time.Now())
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
		<-catDone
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
