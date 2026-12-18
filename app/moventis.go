package main

// Moventis buses (Empresa Casas, Sarbus, Sarfa... ; moventis.es). Moventis
// publishes no open data, only the arrival predictions its own "Temps
// real" page shows, one stop at a time, from a JSON API the page calls:
//
//   /es/moventis/ca/lines                       every line (id, code, colour)
//   /api/json/GetTrayectos/<line>/<YYYYMMDD>    a line's routes and their stops
//                                               (id, name, coordinates, km)
//   /api/json/GetTiemposParada/ca/<stop>/<line>/0
//                                               the next buses at a stop, for
//                                               every line serving it (any
//                                               valid line id works; 0 returns
//                                               an empty "N" placeholder)
//
// This poller asks for those, politely: one request at a time, at least
// movMinGap apart (the site's robots.txt asks for a 10 s crawl delay, and a
// small jitter is added so scheduled slots do not line up), and when the
// site answers with its placeholder (every field "A", which is how it says
// "too many requests") or an HTTP 429 with Retry-After, it backs off,
// doubling from movBackoffMin up to movBackoffMax. The polite gap floor
// grows with the back-off (up to movMaxMinGap) so recovery does not resume
// at the rate that earned the throttle, and only returns to movMinGap once
// the site has been quiet for ten times the back-off AND five consecutive
// answers came back clean. Routes and stops are cached on disk and
// refreshed once a day. Only predictions the site marks as tracked
// ("real":"S", given to the second) are used; timetable-only ones
// ("real":"N") are ignored.
//
// Bus positions are estimated from those predictions (moventisestimate.go)
// and always say so (isEstimated, positionSource "stop_predictions"): the
// site gives no positions.
//
// Opt-in with ARRIBO_MOVENTIS=1. ARRIBO_MOVENTIS_LINES lists the line ids to
// follow (default: the seven lines through Mataró). The request budget is
// what limits it: movSamples dedupes by stop so each sampled stop costs one
// request per cycle it is asked (fanning the multi-line board out to every
// followed line in record), and every request takes movMinGap.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	movBase           = "https://www.moventis.es"
	movUserAgent      = "Mozilla/5.0 (compatible; Arribo transit observatory)"
	movMinGap         = 11 * time.Second       // robots.txt: Crawl-delay: 10
	movInteractiveGap = 800 * time.Millisecond // interactive click pacing (bypasses background crawl-delay)
	movMaxMinGap      = 30 * time.Second       // the polite gap doubles up to this while the site throttles
	movGapJitterMs    = 2000                   // random 0-2 s spread on each scheduled slot (never below crawl-delay)
	movStopSpacingKm  = 1.5                    // the closest stops are ever sampled (see movSpacingKm)
	movStaticMaxAge   = 20 * time.Hour         // routes and stops are refetched after this
	movObsMaxAge      = 40 * time.Minute       // a stop's predictions are not used after this
	movRetryMissing   = 30 * time.Minute       // a followed line without routes is asked again after this
	movAgencyID       = "moventis"
)

// Package-level timer seams for offline tests (production defaults unchanged).
var (
	movGapJitterMaxMs = movGapJitterMs
	movBackoffMin     = time.Minute
	movBackoffMax     = 10 * time.Minute
)

// movDefaultLines: the primary seven lines through Mataró (zone Maresme,
// subzone Mataró): e11.1, e11.2, 865, C-10, C-20, C-30, N-80 (Empresa Casas).
var movDefaultLines = []int{47, 48, 51, 53, 57, 59, 68}

// movMaresmeExtraLines: Maresme Casas urban/feeder/interurban lines (plan step 6.1):
// C-12 (55), C-15 (56), C-22 (58), C-16 (60), C-14 (64), C-21 (67),
// C-13 (161), C-19 (340), C-18 (385), 862 (627), C-17 (715),
// plus 805 (49), N-81 (70), 808 (266), 806 (335), 849 (603), 807 (623).
// Enabled with ARRIBO_MOVENTIS_MARESME=1; stops serving only secondary lines
// are polled on every second cycle so the primary Mataró lines stay fast.
var movMaresmeExtraLines = []int{55, 56, 58, 60, 64, 67, 161, 340, 385, 627, 715, 49, 70, 266, 335, 603, 623}

var movHTTP = &http.Client{
	Timeout:       20 * time.Second,
	Transport:     newTransport(nil),
	CheckRedirect: safeCheckRedirect,
}

// A stop's answer holds only the next live bus of each line and direction
// (one real:"S" entry), so a bus is seen from any sampled stop between it
// and the bus ahead. Sampled stops therefore need to be no further apart
// than consecutive buses: about speed x headway. Asking every 1.5 km took
// 89 stops, a 16-minute cycle at one request per movMinGap, for the 7 lines
// through Mataró.
//
// movHeadwayMin is each line's day-average headway in minutes, from the
// Generalitat interurban GTFS (17 service hours / trips per direction,
// November 2026): C-10 78 trips a day, C-20 42, C-30 57, e11.1 268, e11.2
// 170, 865 29, N-80 6, plus Maresme town/feeder lines C-12..C-22 & 862.
// A line not listed uses movDefaultHeadwayMin.
var movHeadwayMin = map[int]float64{
	53: 26, 57: 49, 59: 36, 47: 8, 48: 12, 51: 70, 68: 340,
	55: 45, 56: 40, 58: 35, 60: 45, 64: 30, 67: 60, 161: 30, 340: 30, 385: 30, 627: 45, 715: 40,
}

func movStopIsPrimary(stopLines []int, primary map[int]bool) bool {
	if len(primary) == 0 {
		return true
	}
	for _, id := range stopLines {
		if primary[id] {
			return true
		}
	}
	return false
}

func movStaticMissingLines(s *movStatic, ids []int) bool {
	if s == nil {
		return true
	}
	for _, id := range ids {
		if _, ok := s.Lines[id]; !ok {
			return true
		}
	}
	return false
}

// movSpeedKmh is a line's average commercial speed: the motorway expresses
// (e11.1, e11.2, 865) run faster than the N-II and town lines.
var movSpeedKmh = map[int]float64{47: 40, 48: 40, 51: 40}

const (
	movDefaultHeadwayMin = 15 // movDefaultSpeedKmh is in moventisestimate.go
	// movSpacingFactor keeps the spacing under the day-average gap between
	// buses, since peak headways are shorter than the day's average.
	movSpacingFactor = 0.8
)

// movSpacingKm is the distance between sampled stops on a route of routeKm
// of the line: speed x headway x movSpacingFactor, at least movStopSpacingKm
// and at most half the route (so a route keeps a middle stop besides its
// first and last).
func movSpacingKm(lineID int, routeKm float64) float64 {
	h, ok := movHeadwayMin[lineID]
	if !ok {
		h = movDefaultHeadwayMin
	}
	v, ok := movSpeedKmh[lineID]
	if !ok {
		v = movDefaultSpeedKmh
	}
	d := v * h / 60 * movSpacingFactor
	if routeKm > 0 && d > routeKm/2 {
		d = routeKm / 2
	}
	if d < movStopSpacingKm {
		d = movStopSpacingKm
	}
	return d
}

// movLine is one line of the lines list.
type movLine struct {
	ID        int    `json:"id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	Color     string `json:"color"`
	TextColor string `json:"textColor"`
}

// Moventis SUBE_BAJA stop boarding/alighting codes verified against live
// GetTrayectos payloads (C-10, local lines):
//
//	1 = board + alight (normal stop)
//	2 = board-only (pickup only, no drop-off)
//	3 = alight-only (drop-off only, no boarding)
const (
	movSubeBajaBoth       = 1
	movSubeBajaBoardOnly  = 2
	movSubeBajaAlightOnly = 3
)

// movStop is one stop of a route, with its distance from the route's start.
type movStop struct {
	ID       int     `json:"id"`
	Name     string  `json:"name"`
	Town     string  `json:"town"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Km       float64 `json:"km"`
	SubeBaja int     `json:"subeBaja,omitempty"`
	Zone     string  `json:"zone,omitempty"`
	StopCode string  `json:"stopCode,omitempty"`
}

// movRoute is one direction (trayecto) of a line, its stops in order.
type movRoute struct {
	LineID    int       `json:"lineId"`
	Trayecto  int       `json:"trayecto"`
	Desc      string    `json:"desc"`
	ShortDesc string    `json:"shortDesc,omitempty"`
	Dest      string    `json:"dest"`
	Principal bool      `json:"principal,omitempty"`
	Sentido   string    `json:"sentido,omitempty"`
	FirstMin  int       `json:"firstMin,omitempty"`
	LastMin   int       `json:"lastMin,omitempty"`
	Stops     []movStop `json:"stops"`
	// Geometry is the route's path from the site's KML ([lat, lon]); empty
	// when it could not be fetched (the stops are joined instead).
	Geometry [][2]float64 `json:"geometry,omitempty"`
	// Shape is the Generalitat road shape that fits the route (gencatEnrich;
	// nil: none fits), with each stop's distance along it and the shape's
	// cumulative length, in metres. Not cached: rebuilt from the data file.
	Shape      [][2]float64 `json:"-"`
	ShapeAlong []float64    `json:"-"`
	ShapeCum   []float64    `json:"-"`
}

// movStatic is the cached lines and routes.
type movStatic struct {
	FetchedAt time.Time          `json:"fetchedAt"`
	Lines     map[int]movLine    `json:"lines"`
	Routes    map[int][]movRoute `json:"routes"`
}

// movPrediction is one tracked bus's time to a stop, as observed.
type movPrediction struct {
	LineID   int
	Trayecto int
	StopID   int
	EtaSec   []float64 // tracked buses, soonest first
	At       time.Time
}

// movPoller follows the configured lines.
type movPoller struct {
	lineIDs   []int
	primary   map[int]bool // primary lines polled every cycle (secondary-only stops every 2nd cycle)
	dir       string       // cache directory
	baseURL   string       // optional override for tests (defaults to movBase)
	client    *http.Client // optional override for tests (defaults to movHTTP)
	guard     *upstreamBackoff
	lastRetry time.Time // last retryMissing (poller goroutine only)
	delays    *movDelayTracker
	sched     *movSchedStore

	mu               sync.Mutex
	static           *movStatic
	preds            map[[3]int]movPrediction // line, trayecto, stop
	obs              map[int]movStopObs       // stop -> what its last answer showed
	stats            movStats
	backoff          time.Duration
	minGap           time.Duration // polite gap floor: movMinGap, grown while the site throttles
	okStreak         int           // consecutive good answers since the last throttle
	lastThrottle     time.Time     // when the site last held requests back
	until            time.Time     // background crawler pacing + backoff
	throttledUntil   time.Time     // hard site-throttle backoff (shared with interactive clicks)
	interactiveUntil time.Time     // lightweight 800 ms spacing for user stop clicks

	snap atomic.Pointer[movSnapshot]
}

type movStats struct {
	Requests, Throttled, Errors int
	LastOK                      time.Time
	LastError                   string
	CycleStarted                time.Time
	LastCycleSec                float64
	SampledStops                int // unique stops picked by movSamples for a cycle (1 request each)
	SkippedStops                int // of the last cycle's sampled stops, not asked (no bus due)
	AskedStops                  int // of the last cycle's sampled stops, asked (1 request each)
}

var movLive atomic.Pointer[movPoller]

// startMoventisPoller starts the poller when ARRIBO_MOVENTIS=1 and returns a
// function that stops it.
func startMoventisPoller() (stop func()) {
	if os.Getenv("ARRIBO_MOVENTIS") != "1" {
		return func() {}
	}
	ids := append([]int(nil), movDefaultLines...)
	primary := map[int]bool{}
	for _, id := range movDefaultLines {
		primary[id] = true
	}
	if s := strings.TrimSpace(os.Getenv("ARRIBO_MOVENTIS_LINES")); s != "" {
		ids = nil
		primary = nil
		for _, part := range strings.Split(s, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && n > 0 {
				ids = append(ids, n)
			}
		}
	} else if os.Getenv("ARRIBO_MOVENTIS_MARESME") == "1" {
		ids = append(ids, movMaresmeExtraLines...)
	}
	dir := movCacheDir()
	p := &movPoller{
		lineIDs: ids,
		primary: primary,
		dir:     dir,
		delays:  newMovDelayTracker(dir),
		sched:   newMovSchedStore(dir),
		preds:   map[[3]int]movPrediction{},
		minGap:  movMinGap,
	}
	ctx, cancel := context.WithCancel(context.Background())
	var alertsWG sync.WaitGroup
	startMovAlertsPoller(ctx, &alertsWG)
	done := make(chan struct{})
	go func() {
		defer close(done)
		recoverRun("Moventis", func() {
			p.run(ctx)
		})
	}()
	movLive.Store(p)
	log.Printf("[Moventis] following %d lines (ARRIBO_MOVENTIS=1)", len(ids))
	return func() {
		movLive.CompareAndSwap(p, nil)
		movAlertsLive.Store(nil)
		rtCatalog.Delete(movAgencyID)
		cancel()
		<-done
		alertsWG.Wait()
		if p.delays != nil {
			p.delays.save(true)
		}
		if p.sched != nil {
			p.sched.save(true)
		}
	}
}

// errMovThrottled is the site's placeholder answer.
var errMovThrottled = errors.New("throttled by the site (placeholder answer)")

// errMovRateLimited is an HTTP 429: the site asked us to wait Retry-After.
var errMovRateLimited = errors.New("rate limited by the site (HTTP 429)")

// get fetches one API path, spacing requests and honouring the backoff.
// Each scheduled slot carries a small random jitter (movGapJitterMs) so the
// request pattern is not a metronome; it never falls below the crawl delay.
func (p *movPoller) get(ctx context.Context, path string) ([]byte, error) {
	var wait time.Duration
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		now := time.Now()
		nextAt := now
		if p.until.After(nextAt) {
			nextAt = p.until
		}
		wait = nextAt.Sub(now)
		p.until = nextAt.Add(p.effectiveGapLocked())
	}()
	if wait > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return p.doGet(ctx, path, true)
}

// effectiveGapLocked returns the polite gap for the next slot: the adaptive
// floor plus a random 0-movGapJitterMs jitter. Callers hold p.mu.
func (p *movPoller) effectiveGapLocked() time.Duration {
	gap := p.minGap
	if gap <= 0 {
		gap = movMinGap
	}
	if movGapJitterMaxMs > 0 {
		gap += time.Duration(rand.IntN(movGapJitterMaxMs)) * time.Millisecond
	}
	return gap
}

// getInteractive fetches a stop's live predictions for an interactive user
// click without blocking on the background crawler's 11 s movMinGap. It still
// respects site-level throttling (throttledUntil) and spaces interactive
// requests 800 ms apart.
func (p *movPoller) getInteractive(ctx context.Context, path string) ([]byte, error) {
	var wait time.Duration
	throttled := false
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if time.Now().Before(p.throttledUntil) {
			throttled = true
			return
		}
		wait = time.Until(p.interactiveUntil)
		nextAt := time.Now()
		if wait > 0 {
			nextAt = nextAt.Add(wait)
		}
		p.interactiveUntil = nextAt.Add(movInteractiveGap)
	}()
	if throttled {
		return nil, errMovThrottled
	}
	if wait > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return p.doGet(ctx, path, false)
}

func (p *movPoller) backoffGuard() *upstreamBackoff {
	if p != nil && p.guard != nil {
		return p.guard
	}
	return upstreamGuard
}

func (p *movPoller) base() string {
	if p != nil && p.baseURL != "" {
		return p.baseURL
	}
	return movBase
}

func (p *movPoller) doGet(ctx context.Context, path string, updateMinGap bool) ([]byte, error) {
	const movMaxBody = 8 << 20
	base := p.base()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", movUserAgent)
	req.Header.Set("Accept", "application/json")
	cli := p.client
	if cli == nil {
		cli = movHTTP
	}
	resp, err := cli.Do(req)
	guard := p.backoffGuard()
	now := guard.now()
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.stats.Requests++
		if updateMinGap {
			if end := now.Add(p.effectiveGapLocked()); end.After(p.until) {
				p.until = end
			}
		}
	}()
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	backoffKey := "moventis:" + upstreamHostKey(base)
	movCfg := upstreamBackoffConfig{
		Base: movBackoffMin,
		Min:  movBackoffMin / 2,
		Max:  movBackoffMax,
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		raHeader := resp.Header.Get("Retry-After")
		ra, hasRA := parseRetryAfter(raHeader, now, movBackoffMax)
		wait := guard.recordFailureWithRetryAfter(backoffKey, resp.StatusCode, ra, hasRA, movCfg)
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			until := now.Add(wait)
			if until.After(p.until) {
				p.until = until
			}
			if until.After(p.throttledUntil) {
				p.throttledUntil = until
			}
		}()
		return nil, fmt.Errorf("%w: %w", errMovRateLimited, &upstreamHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: ra,
			HasRetry:   hasRA,
		})
	}
	if resp.StatusCode >= 500 && resp.StatusCode <= 599 {
		raHeader := resp.Header.Get("Retry-After")
		ra, hasRA := parseRetryAfter(raHeader, now, movBackoffMax)
		wait := guard.recordFailureWithRetryAfter(backoffKey, resp.StatusCode, ra, hasRA, movCfg)
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if until := now.Add(wait); until.After(p.until) {
				p.until = until
			}
		}()
		return nil, &upstreamHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: ra,
			HasRetry:   hasRA,
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, movMaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > movMaxBody {
		return nil, fmt.Errorf("response body exceeded %d bytes", movMaxBody)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &upstreamHTTPError{StatusCode: resp.StatusCode}
	}
	return body, nil
}

// throttled records a placeholder answer or HTTP 429 and lengthens the backoff
// with full jitter. The polite gap floor grows with it (up to movMaxMinGap) so
// recovery does not resume at the rate that earned the throttle; ok() restores
// it once the site has been quiet for a while.
func (p *movPoller) throttled() {
	guard := p.backoffGuard()
	now := guard.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats.Throttled++
	p.okStreak = 0
	p.lastThrottle = now
	if p.backoff == 0 {
		log.Printf("[Moventis] the site is holding requests back; waiting %s", movBackoffMin)
	}
	if p.backoff < movBackoffMin {
		p.backoff = movBackoffMin
	} else if p.backoff < movBackoffMax {
		p.backoff *= 2
		if p.backoff > movBackoffMax {
			p.backoff = movBackoffMax
		}
	}
	if p.minGap < movMaxMinGap {
		p.minGap *= 2
		if p.minGap > movMaxMinGap {
			p.minGap = movMaxMinGap
		}
	}
	floor := p.backoff / 2
	if floor < movBackoffMin/2 {
		floor = movBackoffMin / 2
	}
	delay := floor + time.Duration(guard.randFloat()*float64(p.backoff-floor))
	until := now.Add(delay)
	if until.After(p.until) {
		p.until = until
	}
	if until.After(p.throttledUntil) {
		p.throttledUntil = until
	}
}

// ok records a good answer. One good answer does not clear the penalty: the
// backoff and the grown gap floor stay until the site has been quiet for ten
// times the current backoff AND five consecutive answers came back clean
// (hysteresis, so a single lucky response does not resume the rate that
// earned the throttle and get throttled again).
func (p *movPoller) ok() {
	p.backoffGuard().recordSuccess("moventis:" + upstreamHostKey(p.base()))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats.LastOK = time.Now()
	p.okStreak++
	if p.backoff == 0 {
		return
	}
	quiet := p.lastThrottle.IsZero() || time.Since(p.lastThrottle) > 10*p.backoff
	if p.okStreak >= 5 && quiet {
		p.backoff = 0
		p.okStreak = 0
		p.minGap = movMinGap
	}
}

func (p *movPoller) failed(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats.Errors++
	p.stats.LastError = movErrText(err)
	if p.until.Before(time.Now().Add(movBackoffMin)) {
		p.until = time.Now().Add(movBackoffMin)
	}
}
