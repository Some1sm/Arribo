package main

// FGC Open Data station ridership & PRM accessibility (Phase 4):
//   - demanda-mensual-per-estacio-2019-2024: annual & monthly ridership per FGC
//     station (cached atomically to DATA_DIR/fgc_ridership.json, refreshed once
//     every 7 days so it adds virtually zero load to FGC's 5,000 req/day quota).
//   - accesibilidad-itinerarios: step-by-step PRM/wheelchair route instructions
//     between two FGC stations, fetched on demand with a bounded 24h cache.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	fgcRidershipCacheTTL    = 7 * 24 * time.Hour
	fgcAccessCacheTTL       = 24 * time.Hour
	fgcAccessBadReqCacheTTL = 10 * time.Minute
	fgcAccessCacheMax       = 128
	fgcAccessFetchTimeout   = 8 * time.Second
	fgcStationMaxRunes      = 80
	fgcMetaBackoffKey       = "fgc:opendata:meta"
)

var (
	fgcRidershipBaseURL      = "https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/demanda-mensual-per-estacio-2019-2024/records?limit=100"
	fgcAccessBaseURL         = "https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/accesibilidad-itinerarios/records?limit=1"
	fgcRidershipRefreshEvery = 24 * time.Hour
	fgcMetaBackoffCfg        = upstreamBackoffConfig{
		Base: 15 * time.Second,
		Min:  5 * time.Second,
		Max:  rtMaxBackoff,
	}
	errFgcMetaCooldown = errors.New("fgc metadata upstream in cooldown")
)

func fgcMetaFetch(ctx context.Context, rawURL string) ([]byte, error) {
	if upstreamGuard.inCooldown(fgcMetaBackoffKey) {
		return nil, errFgcMetaCooldown
	}
	b, err := rtFetch(ctx, rawURL)
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			status, ra, hasRA := upstreamErrorMeta(err)
			if isRetryableHTTPStatus(status) || status == 0 {
				upstreamGuard.recordFailureWithRetryAfter(fgcMetaBackoffKey, status, ra, hasRA, fgcMetaBackoffCfg)
			}
		}
		return nil, err
	}
	upstreamGuard.recordSuccess(fgcMetaBackoffKey)
	return b, nil
}

type fgcRidership struct {
	Station string `json:"station"`
	Line    string `json:"line"`
	Year    string `json:"year"`
	Total   int64  `json:"total"`
}

type fgcRidershipCache struct {
	FetchedAt time.Time               `json:"fetchedAt"`
	ByStation map[string]fgcRidership `json:"byStation"` // keyed by foldStationName(station)
}

var fgcRidershipLive atomic.Pointer[fgcRidershipCache]

func parseFgcRidershipPage(b []byte) ([]fgcRidership, error) {
	rows, _, err := readFgcRidershipPage(b)
	return rows, err
}

// readFgcRidershipPage also says how many rows the page had: those without a
// total are left out, and must not make a full page look like the last one.
func readFgcRidershipPage(b []byte) (kept []fgcRidership, received int, err error) {
	var doc struct {
		Results []struct {
			Any     string  `json:"any"`
			Linia   string  `json:"linia"`
			Estacio string  `json:"estacio"`
			Total   float64 `json:"total"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, 0, err
	}
	out := make([]fgcRidership, 0, len(doc.Results))
	for _, r := range doc.Results {
		st := strings.TrimSpace(r.Estacio)
		if st == "" || r.Total <= 0 {
			continue
		}
		out = append(out, fgcRidership{
			Station: st,
			Line:    strings.TrimSpace(r.Linia),
			Year:    strings.TrimSpace(r.Any),
			Total:   int64(r.Total),
		})
	}
	return out, len(doc.Results), nil
}

func mergeFgcRidership(rows []fgcRidership) map[string]fgcRidership {
	byStation := map[string]fgcRidership{}
	for _, r := range rows {
		key := foldStationName(r.Station)
		if key == "" {
			continue
		}
		cur, ok := byStation[key]
		if !ok || r.Year > cur.Year || (r.Year == cur.Year && r.Total > cur.Total) {
			byStation[key] = r
		}
	}
	return byStation
}

func refreshFgcRidership(ctx context.Context, path string) {
	if cur := fgcRidershipLive.Load(); cur != nil && time.Since(cur.FetchedAt) < fgcRidershipCacheTTL {
		return
	}
	if upstreamGuard.inCooldown(fgcMetaBackoffKey) {
		return
	}
	var all []fgcRidership
	const maxPages = 8
	for page := 0; page < maxPages; page++ {
		if upstreamGuard.inCooldown(fgcMetaBackoffKey) {
			break
		}
		u := fgcRidershipBaseURL
		if page > 0 {
			u = fmt.Sprintf("%s&offset=%d", u, page*100)
		}
		rctx, rcancel := context.WithTimeout(ctx, 15*time.Second)
		b, err := fgcMetaFetch(rctx, u)
		rcancel()
		if err != nil {
			if page == 0 {
				if !errors.Is(err, errFgcMetaCooldown) && ctx.Err() == nil {
					log.Printf("[FGC] ridership fetch failed: %v", err)
				}
				return
			}
			break
		}
		rows, received, err := readFgcRidershipPage(b)
		if err != nil {
			if page == 0 {
				log.Printf("[FGC] ridership parse failed: %v", err)
				return
			}
			break
		}
		all = append(all, rows...)
		if received < 100 {
			break
		}
	}
	if len(all) == 0 {
		return
	}
	snap := &fgcRidershipCache{FetchedAt: time.Now(), ByStation: mergeFgcRidership(all)}
	fgcRidershipLive.Store(snap)
	if path != "" {
		_, _ = writeJSONAtomic(path, snap)
	}
}

func startFgcRidershipSync(dataDir string) (stop func()) {
	path := ""
	if dataDir != "" {
		path = filepath.Join(dataDir, "fgc_ridership.json")
		if b, err := os.ReadFile(path); err == nil {
			var cached fgcRidershipCache
			if json.Unmarshal(b, &cached) == nil && len(cached.ByStation) > 0 {
				fgcRidershipLive.Store(&cached)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		safeRefresh := func() {
			recoverRun("FGC-Meta:ridership", func() {
				refreshFgcRidership(ctx, path)
			})
		}
		safeRefresh()
		tk := time.NewTicker(fgcRidershipRefreshEvery)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				safeRefresh()
			}
		}
	}()
	return func() {
		cancel()
		wg.Wait()
	}
}

func fgcStationRidership(stationName string) (fgcRidership, bool) {
	snap := fgcRidershipLive.Load()
	if snap == nil || len(snap.ByStation) == 0 {
		return fgcRidership{}, false
	}
	r, ok := snap.ByStation[foldStationName(stationName)]
	return r, ok
}

func fgcTopRidership(limit int) []fgcRidership {
	snap := fgcRidershipLive.Load()
	if snap == nil || len(snap.ByStation) == 0 {
		return nil
	}
	out := make([]fgcRidership, 0, len(snap.ByStation))
	for _, r := range snap.ByStation {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Total != out[j].Total {
			return out[i].Total > out[j].Total
		}
		return out[i].Station < out[j].Station
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

type fgcAccessEntry struct {
	at          time.Time
	ttl         time.Duration
	instruction string
	line        string
	found       bool
}

func (e fgcAccessEntry) expired(now time.Time) bool {
	ttl := e.ttl
	if ttl <= 0 {
		ttl = fgcAccessCacheTTL
	}
	return now.Sub(e.at) >= ttl
}

type fgcAccessFlight struct {
	done        chan struct{}
	cancel      context.CancelFunc
	waiters     int
	instruction string
	line        string
	found       bool
}

var (
	fgcAccessMu      sync.Mutex
	fgcAccessCache   = map[string]fgcAccessEntry{}
	fgcAccessFlights = map[string]*fgcAccessFlight{}
	fgcODSQLReplacer = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
)

func validateFgcStationName(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	s := strings.Trim(raw, " ")
	if s == "" || utf8.RuneCountInString(s) > fgcStationMaxRunes {
		return "", false
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		switch r {
		case ' ', '.', '-', '\'', '\u2019', '\u00b7', '/', '(', ')':
			continue
		default:
			return "", false
		}
	}
	return s, true
}

func storeFgcAccessCacheLocked(key string, entry fgcAccessEntry) {
	now := entry.at
	if len(fgcAccessCache) >= fgcAccessCacheMax {
		for k, v := range fgcAccessCache {
			if v.expired(now) {
				delete(fgcAccessCache, k)
			}
		}
		if len(fgcAccessCache) >= fgcAccessCacheMax {
			var oldestK string
			var oldestAt time.Time
			for k, v := range fgcAccessCache {
				if oldestK == "" || v.at.Before(oldestAt) {
					oldestK, oldestAt = k, v.at
				}
			}
			if oldestK != "" {
				delete(fgcAccessCache, oldestK)
			}
		}
	}
	fgcAccessCache[key] = entry
}

func fetchFgcAccessibleItinerary(ctx context.Context, fKey, tKey string) (fgcAccessEntry, bool) {
	where := fmt.Sprintf(`origen="%s" AND destino="%s"`, fgcODSQLReplacer.Replace(fKey), fgcODSQLReplacer.Replace(tKey))
	u := fgcAccessBaseURL + "&where=" + url.QueryEscape(where)
	b, err := fgcMetaFetch(ctx, u)
	if err != nil {
		if status, _, _ := upstreamErrorMeta(err); status == http.StatusBadRequest {
			return fgcAccessEntry{at: time.Now(), ttl: fgcAccessBadReqCacheTTL}, true
		}
		return fgcAccessEntry{}, false
	}
	var doc struct {
		Results []struct {
			Linea     string `json:"linea"`
			Solucion1 string `json:"solucion_1"`
		} `json:"results"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return fgcAccessEntry{}, false
	}
	entry := fgcAccessEntry{at: time.Now()}
	if len(doc.Results) > 0 && strings.TrimSpace(doc.Results[0].Solucion1) != "" {
		entry.instruction = strings.TrimSpace(doc.Results[0].Solucion1)
		entry.line = strings.TrimSpace(doc.Results[0].Linea)
		entry.found = true
	}
	return entry, true
}

func runFgcAccessFlight(flightCtx context.Context, key, fKey, tKey string, f *fgcAccessFlight) {
	defer func() {
		f.cancel()
		func() {
			fgcAccessMu.Lock()
			defer fgcAccessMu.Unlock()
			if fgcAccessFlights[key] == f {
				delete(fgcAccessFlights, key)
			}
		}()
		close(f.done)
	}()
	recoverRun("FGC-Meta:accessFlight", func() {
		entry, cacheable := fetchFgcAccessibleItinerary(flightCtx, fKey, tKey)
		f.instruction = entry.instruction
		f.line = entry.line
		f.found = entry.found
		if cacheable {
			fgcAccessMu.Lock()
			defer fgcAccessMu.Unlock()
			storeFgcAccessCacheLocked(key, entry)
		}
	})
}

func fgcAccessibleItinerary(ctx context.Context, from, to string) (instruction, line string, found bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanFrom, okFrom := validateFgcStationName(from)
	cleanTo, okTo := validateFgcStationName(to)
	if !okFrom || !okTo {
		return "", "", false
	}
	fKey, tKey := strings.ToUpper(cleanFrom), strings.ToUpper(cleanTo)
	key := fKey + "->" + tKey
	now := time.Now()
	var f *fgcAccessFlight
	var cached fgcAccessEntry
	var hit, abort bool
	func() {
		fgcAccessMu.Lock()
		defer fgcAccessMu.Unlock()
		if e, ok := fgcAccessCache[key]; ok && !e.expired(now) {
			cached, hit = e, true
			return
		}
		if ctx.Err() != nil {
			abort = true
			return
		}
		var ok bool
		f, ok = fgcAccessFlights[key]
		if !ok {
			if upstreamGuard.inCooldown(fgcMetaBackoffKey) {
				abort = true
				return
			}
			flightCtx, cancel := context.WithTimeout(context.Background(), fgcAccessFetchTimeout)
			f = &fgcAccessFlight{
				done:    make(chan struct{}),
				cancel:  cancel,
				waiters: 1,
			}
			fgcAccessFlights[key] = f
			go runFgcAccessFlight(flightCtx, key, fKey, tKey, f)
		} else {
			f.waiters++
		}
	}()
	if hit {
		return cached.instruction, cached.line, cached.found
	}
	if abort {
		return "", "", false
	}

	select {
	case <-f.done:
		func() {
			fgcAccessMu.Lock()
			defer fgcAccessMu.Unlock()
			f.waiters--
		}()
		return f.instruction, f.line, f.found
	case <-ctx.Done():
		func() {
			fgcAccessMu.Lock()
			defer fgcAccessMu.Unlock()
			f.waiters--
			if f.waiters == 0 {
				if fgcAccessFlights[key] == f {
					delete(fgcAccessFlights, key)
				}
				f.cancel()
			}
		}()
		return "", "", false
	}
}

func (s *Server) hFgcRidership(q *xreq, res *xres) error {
	limit := 20
	if v := parseIntJS(qv(q, "limit")); !math.IsNaN(v) && v > 0 && v <= 200 {
		limit = int(v)
	}
	top := fgcTopRidership(limit)
	items := make([]any, 0, len(top))
	for _, r := range top {
		items = append(items, O("station", r.Station, "line", r.Line, "year", r.Year, "annualTrips", float64(r.Total)))
	}
	res.h.Set("Cache-Control", "public, max-age=3600")
	res.json(O("success", true, "source", "dadesobertes.fgc.cat", "count", float64(len(items)), "stations", items))
	return nil
}

// fgcAccessShare keeps one visitor from using up the questions FGC allows us in
// a day (fgcbudget.go).
var fgcAccessShare dailyShare

const fgcAccessPerClient = 20

func fgcAccessKnown(from, to string, now time.Time) bool {
	fgcAccessMu.Lock()
	defer fgcAccessMu.Unlock()
	e, ok := fgcAccessCache[strings.ToUpper(from)+"->"+strings.ToUpper(to)]
	return ok && !e.expired(now)
}

func (s *Server) hFgcAccessibility(q *xreq, res *xres) error {
	from, _ := qv(q, "from").(string)
	to, _ := qv(q, "to").(string)
	if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
		res.status = 400
		res.json(O("success", false, "error", "from and to station names required"))
		return nil
	}
	cleanFrom, okFrom := validateFgcStationName(from)
	cleanTo, okTo := validateFgcStationName(to)
	if !okFrom || !okTo {
		res.status = 400
		res.json(O("success", false, "error", "invalid station name"))
		return nil
	}
	if s != nil && !fgcAccessKnown(cleanFrom, cleanTo, time.Now()) && !fgcAccessShare.take(clientKey(q.ip), fgcAccessPerClient, time.Now()) {
		res.status = 429
		res.json(O("success", false, "error", "Too many requests; retry tomorrow."))
		return nil
	}
	ctx, cancel := context.WithTimeout(reqContext(q), 10*time.Second)
	defer cancel()
	var instr, line string
	var ok bool
	if s != nil && s.w != nil {
		s.w.await(func() {
			instr, line, ok = fgcAccessibleItinerary(ctx, cleanFrom, cleanTo)
		})
	} else {
		instr, line, ok = fgcAccessibleItinerary(ctx, cleanFrom, cleanTo)
	}
	res.h.Set("Cache-Control", "public, max-age=3600")
	res.json(O("success", true, "found", ok, "line", strOrNil(line), "instructions", strOrNil(instr), "source", "dadesobertes.fgc.cat"))
	return nil
}
