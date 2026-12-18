package main

// Sagalés (plan step 6.2 — Granollers, Mataró–Granollers/Argentona/Canyamars,
// Pineda–Calella, LloretBus, Girona Airport, Vallès):
//
// Polls the public website JSON at
//   https://www.sagales.com/es/real-time-bus/{routeId}/{dir}[?bus=true]
//
// Quirks handled (docs/research/catalonia-2026/03 & 05):
//   - Position key is misspelt `postion` (lat/lon/bearing/speed).
//   - Timestamps (vehicle.timestamp, arrival.time, departure.time) are unix ms.
//   - One physical bus (`vehicle.vehicle.id`) is repeated for each upcoming trip:
//     deduplicated to keep the active/earliest real-time trip per bus.
//   - Route geometry in `ruta.shapes` is a Google encoded polyline (precision 1e5).
//   - Unofficial public source: gated behind ARRIBO_SAGALES=1, labelled
//     "font no oficial", no SQLite history writes.

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	sagalesAgencyID     = "sagales"
	sagalesBaseURL      = "https://www.sagales.com/es/real-time-bus"
	sagalesUserAgent    = "Mozilla/5.0 (compatible; Arribo transit observatory)"
	sagalesAttribution  = "Sagalés (font no oficial)"
	sagalesMaxBackoff   = 60 * time.Second
	sagalesStaticMaxAge = 20 * time.Hour
	sagalesStaleSec     = 540 // 9 min GPS freshness (active dirs refresh every ~1.5-2 min)
	sagalesActiveTTL    = 12 * time.Minute
	sagalesIdleEvery    = 4 // idle dirs probed every 4th cycle to catch buses starting service
)

var (
	sagalesMinGap   = 900 * time.Millisecond
	sagalesJitterMs = 250
)

// sagalesDefaultLines: Catalonia Sagalés catalog across all 4 sagales.com
// categories (expres, nocturnas, urbanas, interurbanas — excluding Mallorca
// 14xx/15xx, Dénia 991-995, expired Osona 971-978, and empty 302/416/805),
// ordered with high-traffic corridors first so cold start populates them quickly.
// Adaptive active-first polling keeps live buses fresh every ~1.5-2 min while
// skipping empty/one-way directions and staggering idle lines.
var sagalesDefaultLines = []int{
	// Priority: Mataró / Maresme, all exprés.cat, all night lines (N70-N73, N82, N83)
	550, 551, 553, 554, 555, 559, 680, 683, 691,
	211, 212, 213, 218, 221, 321, 324, 326, 446, 617, 640, 642,
	280, 380, 381, 480, 580, 581,
	// Girona / Costa Brava / LloretBus / Airport & Eix-Bus
	400, 405, 601, 602, 603, 604, 605, 607, 613, 650, 663, 671, 672, 673, 674, 675, 677, 800,
	// Vallès Oriental / Occidental, Transgran, BusManresa, Vic, Caldes, Alella, Sant Celoni
	201, 291, 293, 295, 296, 298, 299, 320, 329, 330, 340, 348,
	364, 377, 382, 383, 390, 396,
	406, 408, 424, 427, 455, 468, 512, 582, 588, 589, 590, 591, 596, 598, 646, 690,
	901, 903, 907, 914, 920, 921, 922,
	770, 791, 792, 793, 794, 795, 796, 797, 798, 801, 802, 804,
	980, 981, 982, 983, 984, 985, 986, 987, 988, 989,
	// Remaining Catalonia urban lines (sagales.com/es/lineas/1/lineas-urbanas)
	282, 283, 343, 344, 346, 347, 349, 354, 358, 359, 368, 369, 371, 372, 374,
	378, 379, 384, 385, 389, 391, 393, 395, 397, 583, 597,
	// Remaining Catalonia interurban lines (sagales.com/es/lineas/2/lineas-interurbanas)
	202, 203, 220, 230, 231, 232, 233, 234, 236, 240, 245, 248, 250, 251, 252, 253, 254, 260,
	332, 335, 345, 355, 356, 360, 365, 366, 370, 375, 376,
	407, 410, 412, 418, 420, 422, 425, 426, 428, 429, 430, 431, 432, 433, 434, 436, 437, 438,
	441, 449, 460, 462, 463, 464, 465, 466, 467, 469, 470, 471, 472, 476, 479,
	482, 483, 484, 485, 486, 487, 488, 494, 495, 496, 498, 500, 501, 502, 522, 523,
	557, 558, 560, 561, 565, 566, 567, 568, 570, 571, 572, 573, 576,
	612, 618, 619, 621, 622, 625, 627, 628, 629, 641, 644, 648, 649, 651, 656, 662,
	703, 705, 707, 708, 709, 710, 712, 714, 715, 716, 720, 722, 725, 726, 730, 740,
	750, 752, 753, 758, 760, 761, 777, 779, 781, 782, 784, 785, 786, 787, 788, 789,
}

var sagalesOperator = operatorInfo{
	ID: sagalesAgencyID, Name: "Sagalés", ShortName: "Sagalés",
	Mode: "bus", Tier: "measured", Method: "operator_gps",
	Source: "Posició GPS i previsions de pas publicades per sagales.com (font no oficial).",
}

type sagalesStop struct {
	ID       string
	Code     string
	Name     string
	Lat, Lon float64
	Seq      int
	OnDemand bool
}

type sagalesDirMeta struct {
	DirID    int
	Headsign string
	Stops    []sagalesStop
	Coords   [][2]float64
	ClicCat  bool
	Alerts   []railAlert
}

type sagalesLineMeta struct {
	RouteID   int
	Code      string // shortName (e.g. "550", "e4", "L011")
	Name      string // longName
	Color     string
	TextColor string
	ClicCat   bool
	Dirs      [2]*sagalesDirMeta
	FetchedAt time.Time
}

type sagalesBus struct {
	VehicleID  string
	LineCode   string
	RouteID    int
	DirID      int
	TripID     string
	Headsign   string
	StopID     string
	StopName   string
	Status     string
	Lat, Lon   float64
	Bearing    float64
	Speed      float64
	ObservedMs int64
	DelaySec   *int32
}

type sagalesStopPred struct {
	LineCode  string
	DirID     int
	Headsign  string
	VehicleID string
	TripID    string
	StopID    string
	ArriveMs  int64
	DelaySec  *int32
	RealTime  bool
}

type sagalesPoller struct {
	lineIDs  []int
	baseURL  string
	cacheDir string
	client   *http.Client
	guard    *upstreamBackoff

	mu          sync.RWMutex
	catalogVer  uint64
	lines       map[int]*sagalesLineMeta
	byCode      map[string][]int             // uppercase code -> routeIDs (primary + variants)
	buses       map[string][]sagalesBus      // "routeID:dir" -> deduplicated active buses
	preds       map[string][]sagalesStopPred // "routeID:stopID" -> upcoming stop predictions
	stopName    map[string]string            // stopID -> name
	lastActive  map[string]time.Time         // "routeID:dir" -> last time a live bus/pred was seen
	staticTried map[string]bool              // "routeID:dir" -> static fetch already attempted
	lastPoll    time.Time
	lastErr     string
	cycles      int
}

var sagalesLive atomic.Pointer[sagalesPoller]

func (p *sagalesPoller) backoffGuard() *upstreamBackoff {
	if p != nil && p.guard != nil {
		return p.guard
	}
	return upstreamGuard
}

func (p *sagalesPoller) fetch(ctx context.Context, routeID, dirID int, busOnly bool) ([]byte, error) {
	u := fmt.Sprintf("%s/%d/%d", p.baseURL, routeID, dirID)
	if busOnly {
		u += "?bus=true"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", sagalesUserAgent)
	req.Header.Set("Accept", "application/json")
	cli := p.client
	if cli == nil {
		cli = rtHTTP
	}
	res, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		ra, hasRA := parseRetryAfter(res.Header.Get("Retry-After"), p.backoffGuard().now(), sagalesMaxBackoff)
		return nil, &upstreamHTTPError{StatusCode: res.StatusCode, RetryAfter: ra, HasRetry: hasRA}
	}
	return io.ReadAll(io.LimitReader(res.Body, 4<<20))
}

func (p *sagalesPoller) pollOne(ctx context.Context, routeID, dirID int, wantStatic bool) error {
	if dirID < 0 || dirID >= len(sagalesLineMeta{}.Dirs) {
		return nil
	}
	body, err := p.fetch(ctx, routeID, dirID, !wantStatic)
	if err != nil {
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.lastErr = err.Error()
		}()
		return err
	}
	now := time.Now()
	var fallbackCode string
	var snames map[string]string
	func() {
		p.mu.RLock()
		defer p.mu.RUnlock()
		if lm := p.lines[routeID]; lm != nil {
			fallbackCode = lm.Code
		}
		snames = p.stopName
	}()

	meta, code, name, color, textColor, buses, preds, err := parseSagalesResponse(routeID, dirID, fallbackCode, snames, body, now)
	if err != nil {
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.lastErr = err.Error()
		}()
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastPoll = now
	p.lastErr = ""

	dirKey := fmt.Sprintf("%d:%d", routeID, dirID)
	if wantStatic {
		if p.staticTried == nil {
			p.staticTried = map[string]bool{}
		}
		p.staticTried[dirKey] = true
		lm := p.lines[routeID]
		if lm == nil {
			lm = &sagalesLineMeta{RouteID: routeID, Code: code}
			p.lines[routeID] = lm
		}
		if code != "" {
			lm.Code = code
		}
		if name != "" {
			lm.Name = name
		}
		if color != "" {
			lm.Color = color
		}
		if textColor != "" {
			lm.TextColor = textColor
		}
		if meta != nil {
			lm.Dirs[dirID] = meta
			if meta.ClicCat {
				lm.ClicCat = true
			}
			for _, s := range meta.Stops {
				p.stopName[s.ID] = s.Name
			}
		}
		lm.FetchedAt = now
		if lm.Code != "" {
			up := strings.ToUpper(lm.Code)
			exists := false
			for _, existingID := range p.byCode[up] {
				if existingID == routeID {
					exists = true
					break
				}
			}
			if !exists {
				p.byCode[up] = append(p.byCode[up], routeID)
			}
		}
		p.catalogVer++
	}

	if buses != nil {
		p.buses[dirKey] = buses
	}
	hasLive := len(buses) > 0
	if !hasLive {
		for _, pr := range preds {
			if pr.RealTime {
				hasLive = true
				break
			}
		}
	}
	if hasLive {
		if p.lastActive == nil {
			p.lastActive = map[string]time.Time{}
		}
		p.lastActive[dirKey] = now
	}
	for _, b := range buses {
		if b.DelaySec != nil && b.LineCode != "" {
			tk := b.TripID
			if tk == "" {
				tk = b.VehicleID
			}
			liveDelaysLive.record(sagalesAgencyID, b.LineCode, b.StopName, tk, *b.DelaySec, now)
		}
	}
	if bg := busGapsLive.Load(); bg != nil {
		dirStr := strconv.Itoa(dirID)
		for _, b := range buses {
			if b.VehicleID == "" || (b.Lat == 0 && b.Lon == 0) {
				continue
			}
			obsMs := float64(b.ObservedMs)
			if obsMs <= 0 {
				obsMs = float64(now.UnixMilli())
			}
			bg.observeGPS(sagalesAgencyID, b.VehicleID, b.LineCode, dirStr, b.StopName, b.Lat, b.Lon, obsMs)
		}
	}

	// Rebuild predictions for this (routeID, dirID) across stops.
	byStop := map[string][]sagalesStopPred{}
	for _, pr := range preds {
		key := fmt.Sprintf("%d:%s", routeID, pr.StopID)
		byStop[key] = append(byStop[key], pr)
	}
	// Replace only entries belonging to this direction, and drop stale predictions.
	nowMs := now.UnixMilli()
	prefix := strconv.Itoa(routeID) + ":"
	for k, existing := range p.preds {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		var kept []sagalesStopPred
		for _, e := range existing {
			if e.DirID != dirID && e.ArriveMs >= nowMs-60_000 {
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 {
			delete(p.preds, k)
		} else {
			p.preds[k] = kept
		}
	}
	for k, list := range byStop {
		merged := append(p.preds[k], list...)
		sort.Slice(merged, func(i, j int) bool { return merged[i].ArriveMs < merged[j].ArriveMs })
		p.preds[k] = merged
	}
	return nil
}

func sagalesLineStopCount(lm *sagalesLineMeta) int {
	if lm == nil {
		return 0
	}
	n := 0
	for d := 0; d < 2; d++ {
		if lm.Dirs[d] != nil {
			n += len(lm.Dirs[d].Stops)
		}
	}
	return n
}

// sagalesLinesNear returns true when at least one stop of a lies within maxKm
// of a stop of b, preventing cross-region variants sharing a short code from
// merging buses, predictions, or alerts.
func sagalesLinesNear(a, b *sagalesLineMeta, maxKm float64) bool {
	if a == nil || b == nil {
		return false
	}
	if a.RouteID == b.RouteID {
		return true
	}
	var ptsA, ptsB [][2]float64
	for d := 0; d < 2; d++ {
		if a.Dirs[d] != nil {
			for _, s := range a.Dirs[d].Stops {
				if s.Lat != 0 || s.Lon != 0 {
					ptsA = append(ptsA, [2]float64{s.Lat, s.Lon})
				}
			}
		}
		if b.Dirs[d] != nil {
			for _, s := range b.Dirs[d].Stops {
				if s.Lat != 0 || s.Lon != 0 {
					ptsB = append(ptsB, [2]float64{s.Lat, s.Lon})
				}
			}
		}
	}
	if len(ptsA) == 0 || len(ptsB) == 0 {
		return false
	}
	for _, pa := range ptsA {
		for _, pb := range ptsB {
			if haversineKm(pa[0], pa[1], pb[0], pb[1]) <= maxKm {
				return true
			}
		}
	}
	return false
}

// primaryRouteForCodeLocked picks the single best non-empty route for code
// (highest stop count, breaking ties by byCode / lineIDs order) so catalog
// name, color, and stop profile always come from the same route.
func (p *sagalesPoller) primaryRouteForCodeLocked(code string) *sagalesLineMeta {
	ids := p.byCode[strings.ToUpper(strings.TrimSpace(code))]
	var best *sagalesLineMeta
	bestStops := 0
	for _, id := range ids {
		lm := p.lines[id]
		if lm == nil {
			continue
		}
		n := sagalesLineStopCount(lm)
		if n > bestStops {
			best = lm
			bestStops = n
		}
	}
	return best
}

// routesForCodeLocked returns the primary route for code plus any same-code
// variants within 15 km (e.g. e9/e19/N71/N73 branches), excluding empty or
// geographically unrelated routes.
func (p *sagalesPoller) routesForCodeLocked(code string) []int {
	primary := p.primaryRouteForCodeLocked(code)
	if primary == nil {
		return nil
	}
	ids := p.byCode[strings.ToUpper(strings.TrimSpace(code))]
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		lm := p.lines[id]
		if lm == nil || sagalesLineStopCount(lm) == 0 {
			continue
		}
		if id == primary.RouteID || sagalesLinesNear(primary, lm, 15.0) {
			out = append(out, id)
		}
	}
	return out
}

func (p *sagalesPoller) publishCatalog() {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.lines) == 0 {
		return
	}
	op := &rtCatalogOp{
		AgencyID: sagalesAgencyID,
		Mode:     "bus",
		Profiles: map[string]*rtLineProfile{},
	}
	seenCode := map[string]bool{}
	for _, id := range p.lineIDs {
		lm := p.lines[id]
		if lm == nil || lm.Code == "" || sagalesLineStopCount(lm) == 0 {
			continue
		}
		upCode := strings.ToUpper(lm.Code)
		if seenCode[upCode] {
			continue
		}
		seenCode[upCode] = true
		win := p.primaryRouteForCodeLocked(lm.Code)
		if win == nil {
			win = lm
		}
		prof := &rtLineProfile{Code: win.Code, IsOnDemandService: win.ClicCat}
		for d := 0; d < 2; d++ {
			dm := win.Dirs[d]
			if dm == nil || len(dm.Stops) == 0 {
				continue
			}
			rd := rtLineDirection{
				DirectionID:       d,
				Headsign:          dm.Headsign,
				Geometry:          dm.Coords,
				GeometryFromStops: len(dm.Coords) == 0,
			}
			for _, s := range dm.Stops {
				rd.Stops = append(rd.Stops, rtLineStop{ID: s.ID, Name: s.Name, Lat: s.Lat, Lon: s.Lon})
			}
			prof.Directions = append(prof.Directions, rd)
		}
		if len(prof.Directions) == 0 {
			continue
		}
		color := win.Color
		if color == "" {
			color = "#002F6C"
		}
		op.Lines = append(op.Lines, rtRoute{
			Code:      win.Code,
			Name:      win.Name,
			Color:     color,
			TextColor: win.TextColor,
		})
		op.Profiles[win.Code] = prof
	}
	if len(op.Lines) > 0 {
		rtCatalog.Store(sagalesAgencyID, op)
	}
}

func profileStopCount(p *rtLineProfile) int {
	if p == nil {
		return 0
	}
	n := 0
	for _, d := range p.Directions {
		n += len(d.Stops)
	}
	return n
}

// shouldPollDir implements adaptive active-first polling for Sagalés:
//   - Static metadata is fetched once on startup and refreshed every 20h.
//   - If a direction had no stops after static fetch (one-way/circular), skip live polls.
//   - Active directions (live bus/pred within sagalesActiveTTL) poll every cycle.
//   - Idle directions poll every sagalesIdleEvery cycles (staggered by routeID) to
//     discover buses starting service without slowing down active lines.
func (p *sagalesPoller) shouldPollDir(routeID, dirID, cycle int, now time.Time) (poll, wantStatic bool) {
	if dirID < 0 || dirID >= len(sagalesLineMeta{}.Dirs) {
		return false, false
	}
	dirKey := fmt.Sprintf("%d:%d", routeID, dirID)
	lm := p.lines[routeID]
	if lm == nil || !p.staticTried[dirKey] || now.Sub(lm.FetchedAt) > sagalesStaticMaxAge {
		return true, true
	}
	dm := lm.Dirs[dirID]
	if dm == nil || len(dm.Stops) == 0 {
		return false, false
	}
	if last, ok := p.lastActive[dirKey]; ok && now.Sub(last) <= sagalesActiveTTL {
		return true, false
	}
	if routeID%sagalesIdleEvery == cycle%sagalesIdleEvery {
		return true, false
	}
	return false, false
}

// sagalesNextGap computes the next inter-request delay for Sagalés, retaining
// jitter during exponential error backoff and honoring Retry-After headers.
func sagalesNextGap(guard *upstreamBackoff, key string, err error) time.Duration {
	if guard == nil {
		guard = upstreamGuard
	}
	if err == nil {
		guard.recordSuccess(key)
		return sagalesMinGap + time.Duration(guard.randFloat()*float64(sagalesJitterMs))*time.Millisecond
	}
	status, ra, hasRA := upstreamErrorMeta(err)
	return guard.recordFailureWithRetryAfter(key, status, ra, hasRA, upstreamBackoffConfig{
		Base: sagalesMinGap * 2,
		Min:  sagalesMinGap,
		Max:  sagalesMaxBackoff,
	})
}

func (p *sagalesPoller) run(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	guard := p.backoffGuard()
	backoffKey := "sagales:" + upstreamHostKey(p.baseURL)
	dirtyCache := false
	defer func() {
		if dirtyCache {
			recoverRun("Sagalés:saveCache", p.saveCache)
		}
	}()
	for {
		staticChanged := false
		pendingStatic := 0
		lastPublish := time.Time{}
		var cycle int
		func() {
			p.mu.RLock()
			defer p.mu.RUnlock()
			cycle = p.cycles
		}()
		for _, id := range p.lineIDs {
			for d := 0; d < 2; d++ {
				if ctx.Err() != nil {
					return
				}
				var poll, wantStatic bool
				func() {
					p.mu.RLock()
					defer p.mu.RUnlock()
					poll, wantStatic = p.shouldPollDir(id, d, cycle, time.Now())
				}()
				if !poll {
					continue
				}
				var pollErr error
				if recoverRun("Sagalés", func() {
					pollErr = p.pollOne(ctx, id, d, wantStatic)
					if wantStatic {
						staticChanged = true
						dirtyCache = true
						pendingStatic++
						// Debounce catalog publication during cold start so railRoutesCache
						// and linesCache are not invalidated on every single line.
						if lastPublish.IsZero() || pendingStatic >= 15 || time.Since(lastPublish) >= 30*time.Second {
							p.publishCatalog()
							p.saveCache()
							dirtyCache = false
							pendingStatic = 0
							lastPublish = time.Now()
						}
					}
				}) {
					pollErr = errRecoveredPanic
				}
				gap := sagalesNextGap(guard, backoffKey, pollErr)
				if !sleepWithContext(ctx, gap) {
					return
				}
			}
		}
		if staticChanged && pendingStatic > 0 {
			recoverRun("Sagalés:publish", func() {
				p.publishCatalog()
				p.saveCache()
				dirtyCache = false
			})
		}
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.cycles++
		}()
	}
}

func startSagalesPoller() (stop func()) {
	if os.Getenv("ARRIBO_SAGALES") != "1" {
		return func() {}
	}
	ids := sagalesDefaultLines
	if s := strings.TrimSpace(os.Getenv("ARRIBO_SAGALES_LINES")); s != "" {
		ids = nil
		for _, part := range strings.Split(s, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && n > 0 {
				ids = append(ids, n)
			}
		}
		if len(ids) == 0 {
			return func() {}
		}
	}
	p := &sagalesPoller{
		lineIDs:     ids,
		baseURL:     sagalesBaseURL,
		cacheDir:    sagalesCacheDir(),
		lines:       map[int]*sagalesLineMeta{},
		byCode:      map[string][]int{},
		buses:       map[string][]sagalesBus{},
		preds:       map[string][]sagalesStopPred{},
		stopName:    map[string]string{},
		lastActive:  map[string]time.Time{},
		staticTried: map[string]bool{},
	}
	if n := p.loadCache(); n > 0 {
		p.publishCatalog()
		log.Printf("[Sagalés] loaded %d cached lines from %s", n, p.cachePath())
	}
	sagalesLive.Store(p)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go p.run(ctx, &wg)
	log.Printf("[Sagalés] polling %d lines (ARRIBO_SAGALES=1, font no oficial)", len(ids))
	return func() {
		sagalesLive.CompareAndSwap(p, nil)
		cancel()
		wg.Wait()
	}
}
