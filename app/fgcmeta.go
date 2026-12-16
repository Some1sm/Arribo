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
	"fmt"
	"log"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	fgcRidershipBaseURL  = "https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/demanda-mensual-per-estacio-2019-2024/records?limit=100"
	fgcRidershipCacheTTL = 7 * 24 * time.Hour
	fgcAccessCacheTTL    = 24 * time.Hour
	fgcAccessCacheMax    = 128
)

var fgcAccessBaseURL = "https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/accesibilidad-itinerarios/records?limit=1"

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
	var doc struct {
		Results []struct {
			Any     string  `json:"any"`
			Linia   string  `json:"linia"`
			Estacio string  `json:"estacio"`
			Total   float64 `json:"total"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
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
	return out, nil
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
		refresh := func() {
			if cur := fgcRidershipLive.Load(); cur != nil && time.Since(cur.FetchedAt) < fgcRidershipCacheTTL {
				return
			}
			var all []fgcRidership
			const maxPages = 8
			for page := 0; page < maxPages; page++ {
				u := fgcRidershipBaseURL
				if page > 0 {
					u = fmt.Sprintf("%s&offset=%d", u, page*100)
				}
				rctx, rcancel := context.WithTimeout(ctx, 15*time.Second)
				b, err := rtFetch(rctx, u)
				rcancel()
				if err != nil {
					if page == 0 {
						log.Printf("[FGC] ridership fetch failed: %v", err)
						return
					}
					break
				}
				rows, err := parseFgcRidershipPage(b)
				if err != nil {
					if page == 0 {
						log.Printf("[FGC] ridership parse failed: %v", err)
						return
					}
					break
				}
				all = append(all, rows...)
				if len(rows) < 100 {
					break
				}
			}
			if len(all) == 0 {
				return
			}
			snap := &fgcRidershipCache{FetchedAt: time.Now(), ByStation: mergeFgcRidership(all)}
			fgcRidershipLive.Store(snap)
			if path != "" {
				if raw, err := json.Marshal(snap); err == nil {
					_ = os.MkdirAll(filepath.Dir(path), 0755)
					tmp := path + ".tmp"
					if os.WriteFile(tmp, raw, 0644) == nil {
						_ = os.Rename(tmp, path)
					}
				}
			}
		}
		refresh()
		tk := time.NewTicker(24 * time.Hour)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				refresh()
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
	instruction string
	line        string
	found       bool
}

var (
	fgcAccessMu    sync.Mutex
	fgcAccessCache = map[string]fgcAccessEntry{}
)

func fgcAccessibleItinerary(ctx context.Context, from, to string) (instruction, line string, found bool) {
	fKey, tKey := strings.ToUpper(strings.TrimSpace(from)), strings.ToUpper(strings.TrimSpace(to))
	if fKey == "" || tKey == "" {
		return "", "", false
	}
	key := fKey + "->" + tKey
	now := time.Now()
	fgcAccessMu.Lock()
	if e, ok := fgcAccessCache[key]; ok && now.Sub(e.at) < fgcAccessCacheTTL {
		fgcAccessMu.Unlock()
		return e.instruction, e.line, e.found
	}
	fgcAccessMu.Unlock()

	esc := func(s string) string { return strings.ReplaceAll(s, `"`, `\"`) }
	where := fmt.Sprintf(`origen="%s" AND destino="%s"`, esc(fKey), esc(tKey))
	u := fgcAccessBaseURL + "&where=" + url.QueryEscape(where)
	rctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	b, err := rtFetch(rctx, u)
	cancel()
	if err != nil {
		return "", "", false
	}
	var doc struct {
		Results []struct {
			Linea     string `json:"linea"`
			Solucion1 string `json:"solucion_1"`
		} `json:"results"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return "", "", false
	}
	entry := fgcAccessEntry{at: now}
	if len(doc.Results) > 0 && strings.TrimSpace(doc.Results[0].Solucion1) != "" {
		entry.instruction = strings.TrimSpace(doc.Results[0].Solucion1)
		entry.line = strings.TrimSpace(doc.Results[0].Linea)
		entry.found = true
	}
	fgcAccessMu.Lock()
	if len(fgcAccessCache) >= fgcAccessCacheMax {
		for k, v := range fgcAccessCache {
			if now.Sub(v.at) >= fgcAccessCacheTTL {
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
	fgcAccessMu.Unlock()
	return entry.instruction, entry.line, entry.found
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

func (s *Server) hFgcAccessibility(q *xreq, res *xres) error {
	from, _ := qv(q, "from").(string)
	to, _ := qv(q, "to").(string)
	if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
		res.status = 400
		res.json(O("success", false, "error", "from and to station names required"))
		return nil
	}
	parent := context.Background()
	if q != nil && q.r != nil {
		parent = q.r.Context()
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	instr, line, ok := fgcAccessibleItinerary(ctx, from, to)
	res.h.Set("Cache-Control", "public, max-age=3600")
	res.json(O("success", true, "found", ok, "line", strOrNil(line), "instructions", strOrNil(instr), "source", "dadesobertes.fgc.cat"))
	return nil
}
