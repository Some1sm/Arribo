package main

// The lines and stops that Girona's web app lists.

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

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
	q := url.Values{}
	q.Set("linia", lineNum)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gironaAppIndexURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", gironaAppBusReferer)
	body, err := gironaWeb(gironaAppIndexURL, 1<<20).ask(rtHTTP, req)
	if err != nil {
		return nil, fmt.Errorf("app_index.php?linia=%s: %w", lineNum, err)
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
