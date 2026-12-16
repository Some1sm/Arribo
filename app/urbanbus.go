package main

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// napBusSource constructs a static-GTFS NAP bus rtSource gated on envVar=="1"
// and a non-empty NAP_API_KEY. Shared by urban bus adapters (Girona, Reus,
// EMT Tarragona).
func napBusSource(envVar, agencyID, staticURL string) (rtSource, bool) {
	if os.Getenv(envVar) != "1" {
		return rtSource{}, false
	}
	napKey := strings.TrimSpace(os.Getenv("NAP_API_KEY"))
	if napKey == "" {
		return rtSource{}, false
	}
	return rtSource{
		AgencyID:      agencyID,
		Mode:          "bus",
		vehicleEvery:  time.Minute,
		tripEvery:     time.Minute,
		staticURL:     staticURL,
		staticHeaders: map[string]string{"ApiKey": napKey},
		noHistory:     true,
	}, true
}

// urbanBusEstimatorConfig holds per-adapter metadata and tuning constants for
// back-projecting stop ETA predictions onto a GTFS stop polyline.
type urbanBusEstimatorConfig struct {
	agencyID       string
	agencyName     string
	defaultColor   string
	idPrefix       string
	positionSource string
	attribution    string
	commercialKmh  float64
	dedupKm        float64
}

// estimateUrbanBusLineFromSamples back-projects live stop ETA predictions
// (0..25 min) onto each matching direction's GTFS stop polyline, deduplicates
// nearby predictions within cfg.dedupKm (keeping the smaller-ETA observation),
// and builds ordered Obj vehicle payloads.
func estimateUrbanBusLineFromSamples(
	cfg urbanBusEstimatorConfig,
	route rtRoute,
	prof *rtLineProfile,
	direction string,
	stopETAs func(dirStr, stopID string) []int,
) []any {
	buses := []any{}
	if prof == nil || len(prof.Directions) == 0 || stopETAs == nil {
		return buses
	}
	ref := cfg.agencyID + ":" + route.Code
	color := route.Color
	if color == "" {
		color = cfg.defaultColor
	}
	textColor := route.TextColor
	if textColor == "" {
		textColor = "#FFFFFF"
	}

	type cand struct {
		dir     *rtLineDirection
		stopIdx int
		etaMin  int
		busKm   float64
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
			etas := stopETAs(dirStr, st.ID)
			if len(etas) == 0 {
				continue
			}
			for _, etaMin := range etas {
				if etaMin < 0 || etaMin > 25 {
					continue
				}
				backKm := (float64(etaMin) / 60.0) * cfg.commercialKmh
				busKm := cum[si] - backKm
				if busKm < 0 {
					busKm = 0
				}
				cands = append(cands, cand{dir: d, stopIdx: si, etaMin: etaMin, busKm: busKm})
			}
		}
		// Keep closest/smallest-ETA observations first, deduplicating within cfg.dedupKm.
		sort.Slice(cands, func(i, j int) bool {
			return cands[i].etaMin < cands[j].etaMin
		})
		var kept []cand
		for _, c := range cands {
			dup := false
			for _, k := range kept {
				if math.Abs(c.busKm-k.busKm) <= cfg.dedupKm {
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
			if c.etaMin == 0 {
				status = "STOPPED_AT"
				nextIdx = c.stopIdx
				lat = d.Stops[c.stopIdx].Lat
				lon = d.Stops[c.stopIdx].Lon
			}
			nextStop := d.Stops[nextIdx]
			vid := fmt.Sprintf("EST_%s_%d", dirStr, idx+1)
			buses = append(buses, O(
				"id", cfg.idPrefix+route.Code+"_"+vid,
				"agencyId", cfg.agencyID,
				"agency", cfg.agencyName,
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
				"nextStopEtaSec", float64(c.etaMin*60),
				"currentStatus", status,
				"isEstimated", true,
				"isRealTime", false,
				"isTheoretical", false,
				"isGhostVehicle", false,
				"unofficial", true,
				"positionSource", cfg.positionSource,
				"predictionAgeSec", 0.0,
				"delayMins", nil,
				"stale", false,
				"attribution", cfg.attribution,
			))
		}
	}
	return buses
}

// urbanBusLineCache is a bounded per-line TTL cache for estimated bus slices.
type urbanBusLineCacheEntry struct {
	at    time.Time
	buses []any
}

type urbanBusLineCache struct {
	mu      sync.Mutex
	entries map[string]urbanBusLineCacheEntry
	ttl     time.Duration
	maxSize int
}

func (c *urbanBusLineCache) get(key string, now time.Time) ([]any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, hit := c.entries[key]; hit && now.Sub(e.at) <= c.ttl {
		return append([]any(nil), e.buses...), true
	}
	return nil, false
}

func (c *urbanBusLineCache) set(key string, buses []any, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]urbanBusLineCacheEntry{}
	}
	if c.maxSize > 0 && len(c.entries) >= c.maxSize {
		for k, v := range c.entries {
			if now.Sub(v.at) > c.ttl {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= c.maxSize {
			c.entries = map[string]urbanBusLineCacheEntry{}
		}
	}
	c.entries[key] = urbanBusLineCacheEntry{at: now, buses: append([]any(nil), buses...)}
}

// urbanBusLineFetchConfig configures stop sampling, bounded concurrent fetches,
// delay recording, and TTL caching for fetchUrbanBusLineBuses.
type urbanBusLineFetchConfig struct {
	envVar       string
	estimator    urbanBusEstimatorConfig
	cache        *urbanBusLineCache
	samplePerDir int
	concurrency  int
	dirScoped    bool
	fetchStop    func(ctx context.Context, route rtRoute, dirID int, stopID string, now time.Time) []int
}

// fetchUrbanBusLineBuses samples stops along the requested direction(s), fetches
// live stop ETAs with bounded concurrency, estimates bus positions, records live
// schedule delays, and caches the result.
func fetchUrbanBusLineBuses(
	ctx context.Context,
	cfg urbanBusLineFetchConfig,
	op *rtCatalogOp,
	code, direction string,
	now time.Time,
) []any {
	if (cfg.envVar != "" && os.Getenv(cfg.envVar) != "1") || op == nil || op.Profiles == nil {
		return []any{}
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 {
		return []any{}
	}
	cacheKey := strings.ToUpper(strings.TrimSpace(code)) + "\x00" + direction
	if cfg.cache != nil {
		if cached, hit := cfg.cache.get(cacheKey, now); hit {
			return cached
		}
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
		key    string
		dirID  int
		stopID string
	}
	var reqs []reqItem
	seen := map[string]bool{}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		dirStr := strconv.Itoa(d.DirectionID)
		if direction != "both" && direction != "" && dirStr != direction {
			continue
		}
		for _, idx := range tmbSampleStopIndices(len(d.Stops), cfg.samplePerDir) {
			sid := d.Stops[idx].ID
			if sid == "" {
				continue
			}
			k := sid
			if cfg.dirScoped {
				k = dirStr + "\x00" + sid
			}
			if !seen[k] {
				seen[k] = true
				reqs = append(reqs, reqItem{key: k, dirID: d.DirectionID, stopID: sid})
			}
		}
	}
	if len(reqs) == 0 {
		return []any{}
	}

	conc := cfg.concurrency
	if conc <= 0 {
		conc = 1
	}
	samples := make(map[string][]int, len(reqs))
	var smu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, conc)
	for _, r := range reqs {
		wg.Add(1)
		go func(item reqItem) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			etas := cfg.fetchStop(ctx, route, item.dirID, item.stopID, now)
			if len(etas) == 0 {
				return
			}
			smu.Lock()
			samples[item.key] = etas
			smu.Unlock()
		}(r)
	}
	wg.Wait()

	lookupKey := func(dirStr, stopID string) string {
		if cfg.dirScoped {
			return dirStr + "\x00" + stopID
		}
		return stopID
	}

	var buses []any
	if len(samples) == 0 {
		buses = []any{}
	} else {
		buses = estimateUrbanBusLineFromSamples(cfg.estimator, route, prof, direction, func(dirStr, stopID string) []int {
			return samples[lookupKey(dirStr, stopID)]
		})
	}

	// Record live prediction vs GTFS timetable delays into /dades (in-memory only).
	for di := range prof.Directions {
		d := &prof.Directions[di]
		dirStr := strconv.Itoa(d.DirectionID)
		for _, st := range d.Stops {
			etas := samples[lookupKey(dirStr, st.ID)]
			if len(etas) == 0 {
				continue
			}
			for _, mins := range etas {
				if mins >= 0 && mins <= 25 {
					recordScheduleLiveDelay(ctx, cfg.estimator.agencyID, route.Code, st.ID, st.Name, d.DirectionID, now.Add(time.Duration(mins)*time.Minute), now)
					break // score soonest live bus per sampled stop
				}
			}
		}
	}

	if cfg.cache != nil {
		cfg.cache.set(cacheKey, buses, now)
	}
	return buses
}

// urbanFleetSnap holds an atomic snapshot of estimated vehicles for an urban
// bus operator.
type urbanFleetSnap struct {
	at       time.Time
	vehicles []*Obj
}

// urbanBusPollerConfig configures a background round-robin line poller for an
// urban bus adapter.
type urbanBusPollerConfig struct {
	envVar       string
	agencyID     string
	logPrefix    string
	startupDelay time.Duration
	pollStep     time.Duration
	pollTimeout  time.Duration
	lineMaxAge   time.Duration
	live         *atomic.Pointer[urbanFleetSnap]
	fetchLine    func(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) []any
}

// urbanBusBackoffWait computes the poll sleep interval with exponential backoff
// starting after 5 consecutive empty line polls, capped at 8x baseStep.
func urbanBusBackoffWait(baseStep time.Duration, errStreak int) time.Duration {
	if errStreak < 5 {
		return baseStep
	}
	shift := errStreak - 4
	if shift > 3 {
		shift = 3
	}
	return baseStep * time.Duration(1<<shift)
}

// startUrbanBusPoller runs a round-robin background poller that samples one
// line per step, prunes stale lines, backs off on consecutive empty polls, and
// publishes atomic snapshots into cfg.live.
func startUrbanBusPoller(cfg urbanBusPollerConfig) (stop func()) {
	if cfg.envVar != "" && os.Getenv(cfg.envVar) != "1" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		byLine := map[string]struct {
			at    time.Time
			buses []*Obj
		}{}
		idx := 0
		errStreak := 0
		var lastErrLog time.Time
		publish := func(now time.Time) {
			var out []*Obj
			for k, v := range byLine {
				if now.Sub(v.at) > cfg.lineMaxAge {
					delete(byLine, k)
					continue
				}
				out = append(out, v.buses...)
			}
			if cfg.live != nil {
				cfg.live.Store(&urbanFleetSnap{at: now, vehicles: out})
			}
		}
		if cfg.startupDelay > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(cfg.startupDelay):
			}
		}
		for {
			if v, ok := rtCatalog.Load(cfg.agencyID); ok {
				op := v.(*rtCatalogOp)
				if len(op.Lines) > 0 {
					line := op.Lines[idx%len(op.Lines)]
					idx++
					pctx := ctx
					var pcancel context.CancelFunc
					if cfg.pollTimeout > 0 {
						pctx, pcancel = context.WithTimeout(ctx, cfg.pollTimeout)
					}
					raw := cfg.fetchLine(pctx, op, line.Code, "both", time.Now())
					if pcancel != nil {
						pcancel()
					}
					now := time.Now()
					objs := make([]*Obj, 0, len(raw))
					for _, item := range raw {
						if o, _ := item.(*Obj); o != nil {
							objs = append(objs, o)
						}
					}
					byLine[line.Code] = struct {
						at    time.Time
						buses []*Obj
					}{at: now, buses: objs}
					publish(now)
					if len(objs) == 0 {
						errStreak++
						if errStreak >= 5 && now.Sub(lastErrLog) >= 2*time.Minute {
							lastErrLog = now
							log.Printf("%s %d consecutive empty line polls (latest: %s)", cfg.logPrefix, errStreak, line.Code)
						}
					} else {
						errStreak = 0
					}
				}
			}
			wait := urbanBusBackoffWait(cfg.pollStep, errStreak)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	log.Printf("%s background bus estimator started (%s=1)", cfg.logPrefix, cfg.envVar)
	return func() {
		cancel()
		<-done
		if cfg.live != nil {
			cfg.live.Store(nil)
		}
	}
}

// urbanFleetVehicles returns non-stale estimated vehicles from live, optionally
// filtered to a bounding box.
func urbanFleetVehicles(live *atomic.Pointer[urbanFleetSnap], maxAge time.Duration, now time.Time, box *trainBox) []any {
	if live == nil {
		return nil
	}
	snap := live.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > maxAge {
		return nil
	}
	out := make([]any, 0, len(snap.vehicles))
	for _, o := range snap.vehicles {
		if box != nil && !box.has(o.Num("lat"), o.Num("lon")) {
			continue
		}
		out = append(out, o)
	}
	return out
}
