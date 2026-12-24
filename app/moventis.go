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
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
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
	movClickWait      = 2 * time.Second        // after a click that failed, and twice as long after each one more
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
	clickFails       int           // clicks without an answer in a row
	clicksDown       time.Time     // no click asks before this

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
		delays:  startMovDelayTracker(dir),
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
	wait, err := p.takeTurn(ctx)
	if err != nil {
		return nil, err
	}
	if wait > 0 && !sleepWithContext(ctx, wait) {
		return nil, ctx.Err()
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
	if strings.Contains(path, "/GetTiemposParada/") {
		if err := moventisTimesBelieved(path, body, now); err != nil {
			return nil, err
		}
	}
	return body, nil
}

// throttled records a placeholder answer or HTTP 429 and lengthens the backoff
// with full jitter. The polite gap floor grows with it (up to movMaxMinGap) so
// recovery does not resume at the rate that earned the throttle; ok() restores
// it once the site has been quiet for a while.
func (p *movPoller) throttled() {
	sourcesHealth.note(context.Background(), srcMoventis, errMovThrottled, time.Now())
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
	sourcesHealth.note(context.Background(), srcMoventis, nil, time.Now())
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
	sourcesHealth.note(context.Background(), srcMoventis, err, time.Now())
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats.Errors++
	p.stats.LastError = movErrText(err)
	if p.until.Before(time.Now().Add(movBackoffMin)) {
		p.until = time.Now().Add(movBackoffMin)
	}
}

// --------------------------------------------------------------- polling

// movSample is one unique stop to ask. LineID rides along for the
// GetTiemposParada path segment (which must be a valid line id — 0 returns
// an empty "N" placeholder — even though the response includes every line
// serving the stop).
type movSample struct {
	StopID, LineID int
}

// movStopLines maps each stop id to the followed lines that serve it.
func movStopLines(s *movStatic, lineIDs []int) map[int][]int {
	out := map[int][]int{}
	for _, id := range lineIDs {
		for _, rt := range s.Routes[id] {
			for _, st := range rt.Stops {
				ls := out[st.ID]
				if len(ls) == 0 || ls[len(ls)-1] != id {
					dup := false
					for _, l := range ls {
						if l == id {
							dup = true
						}
					}
					if !dup {
						out[st.ID] = append(ls, id)
					}
				}
			}
		}
	}
	return out
}

// movPickStops chooses the stops to sample on one route: the first and last
// always; between them, from each window [last+spacing/2, last+spacing] the
// stop that serves the most followed lines (the furthest on a tie), so a
// stop shared by several lines answers for all of them. When the window
// holds no stop, the first stop at least spacing away.
func movPickStops(stops []movStop, spacing float64, lines map[int][]int) []int {
	n := len(stops)
	if n == 0 {
		return nil
	}
	picks := []int{0}
	last := 0
	for last < n-1 {
		best, bestN := -1, -1
		next := -1
		for j := last + 1; j < n-1; j++ {
			d := stops[j].Km - stops[last].Km
			if d >= spacing/2 && d <= spacing {
				if c := len(lines[stops[j].ID]); c >= bestN {
					best, bestN = j, c
				}
			}
			if d > spacing {
				next = j
				break
			}
		}
		if best < 0 {
			best = next
		}
		if best < 0 {
			break
		}
		picks = append(picks, best)
		last = best
	}
	return append(picks, n-1)
}

// samples picks the stops to ask: per route the first and last stop and
// about one every movSpacingKm (the distance between consecutive buses),
// preferring stops shared by several followed lines, each stop once (a stop
// answers for every line serving it), the routes interleaved so every line
// is refreshed throughout a cycle.
func movSamples(s *movStatic, lineIDs []int) []movSample {
	stopLines := movStopLines(s, lineIDs)
	var perRoute [][]movSample
	for _, id := range lineIDs {
		for _, rt := range s.Routes[id] {
			var picks []movSample
			routeKm := 0.0
			if n := len(rt.Stops); n > 0 {
				routeKm = rt.Stops[n-1].Km
			}
			for _, i := range movPickStops(rt.Stops, movSpacingKm(id, routeKm), stopLines) {
				picks = append(picks, movSample{StopID: rt.Stops[i].ID, LineID: id})
			}
			perRoute = append(perRoute, picks)
		}
	}
	seen := map[int]bool{}
	var out []movSample
	for k := 0; ; k++ {
		added := false
		for _, picks := range perRoute {
			if k < len(picks) {
				added = true
				if !seen[picks[k].StopID] {
					seen[picks[k].StopID] = true
					out = append(out, picks[k])
				}
			}
		}
		if !added {
			return out
		}
	}
}

// Skipping stops with no bus due: a sampled stop is not asked in a cycle
// when its last answer showed no live bus for any followed line and none is
// scheduled within movSkipAhead, except that every stop is asked at least
// every movMaxAskGap, to notice extra trips.
const (
	movSkipAhead  = 60 * time.Minute // next timetable departure further than this
	movObsFresh   = 60 * time.Minute // an answer older than this tells nothing
	movMaxAskGap  = 30 * time.Minute // longest a stop goes unasked
	movIdleAskGap = 2 * time.Hour    // the same while the timetable has nothing due there
)

// movLineObs is what a stop's answer showed for one followed line.
type movLineObs struct {
	Live      bool      // a tracked bus (real:"S") was listed
	NextSched time.Time // the soonest timetable departure listed; zero if none
}

// movStopObs is a stop's last answer.
type movStopObs struct {
	At    time.Time
	Lines map[int]movLineObs
}

// movNextSched is the soonest of the "HH:MM" Madrid times at or after at
// (a time more than 10 minutes past is read as the next day; the answer
// carries no date), zero when none parses.
func movNextSched(horas []string, at time.Time) time.Time {
	var best time.Time
	c := getDateComponents(at.UnixMilli())
	for _, h := range horas {
		hh, mm, ok := parseMovHora(h)
		if !ok {
			continue
		}
		t := time.UnixMilli(localTimeToUtcDate(c.Year, c.MonthIndex, c.Day, hh, mm, 0))
		if t.Before(at.Add(-10 * time.Minute)) {
			t = time.UnixMilli(localTimeToUtcDate(c.Year, c.MonthIndex, c.Day+1, hh, mm, 0))
		}
		if best.IsZero() || t.Before(best) {
			best = t
		}
	}
	return best
}

// movShouldAsk decides whether a sampled stop is asked at now. followed are
// the followed lines serving it; obs is its last answer (ok false: never
// asked, or forgotten). due, when not nil, is the Generalitat timetable: when
// a line is next due at the stop (ok false: it does not know). A stop is
// asked when a bus was live there, or a departure is due within
// movSkipAhead by the last answer or by the timetable, and at least every
// movMaxAskGap to notice extra trips; that gap stretches to movIdleAskGap
// while the timetable knows every followed line there and has none due.
func movShouldAsk(now time.Time, obs movStopObs, ok bool, followed []int, due func(lineID int) (time.Time, bool)) bool {
	if !ok || obs.At.IsZero() {
		return true
	}
	age := now.Sub(obs.At)
	if age < 0 {
		return true
	}
	if age < movObsFresh {
		for _, l := range followed {
			o := obs.Lines[l] // a line the answer did not list: no bus shown
			if o.Live {
				return true
			}
			if !o.NextSched.IsZero() && o.NextSched.Sub(now) <= movSkipAhead {
				return true
			}
		}
	}
	idle := due != nil && len(followed) > 0
	for _, l := range followed {
		if due == nil {
			break
		}
		t, known := due(l)
		if known && !t.IsZero() && t.Sub(now) <= movSkipAhead {
			return true
		}
		if !known || !t.IsZero() && t.Sub(now) <= movIdleAskGap {
			idle = false
		}
	}
	if idle {
		return age >= movIdleAskGap
	}
	return age >= movMaxAskGap
}

// routeFor is the route of a followed line that a prediction at stopID
// towards dest belongs to: the only route of the line through that stop,
// else the one whose destination matches.
func (s *movStatic) routeFor(lineID, stopID int, dest string) (movRoute, bool) {
	var cands []movRoute
	for _, rt := range s.Routes[lineID] {
		for _, st := range rt.Stops {
			if st.ID == stopID {
				cands = append(cands, rt)
				break
			}
		}
	}
	if len(cands) == 1 {
		return cands[0], true
	}
	nd := movNorm(dest)
	for _, rt := range cands {
		if nd != "" && (strings.Contains(movNorm(rt.Dest), nd) || strings.Contains(nd, movNorm(rt.Dest))) {
			return rt, true
		}
	}
	return movRoute{}, false
}

func (p *movPoller) run(ctx context.Context) {
	var static *movStatic
	// enriched is the last static given the Generalitat shapes (gencatEnrich
	// makes a new value, so a changed static is noticed by its pointer).
	var enriched *movStatic
	enrich := func() {
		if static != nil && static != enriched {
			static = gencatEnrich(static)
			enriched = static
		}
	}
	recoverRun("Moventis:init", func() {
		static = p.loadCache()
		enrich()
		if static != nil {
			// The cached lines are listed at once, also while a refresh runs.
			func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				p.static = static
			}()
			static.publishCatalog(p.lineIDs)
		}
		p.publish(time.Now())
	})
	cycle := 0
	for ctx.Err() == nil {
		var samples []movSample
		var needSleep time.Duration
		panicked := recoverRun("Moventis:cycle", func() {
			if static == nil || time.Since(static.FetchedAt) > movStaticMaxAge || movStaticMissingLines(static, p.lineIDs) {
				fresh, err := p.refreshStatic(ctx, static)
				switch {
				case err == nil:
					static = fresh
					p.saveCache(static)
				case errors.Is(err, errMovThrottled):
					p.throttled()
				case ctx.Err() == nil:
					p.failed(err)
				}
				p.publish(time.Now())
				if static == nil {
					needSleep = movBackoffMin
					return
				}
			}
			enrich()
			if static != nil {
				static = p.retryMissing(ctx, static)
				enrich()
			}
			func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				p.static = static
			}()
			static.publishCatalog(p.lineIDs)
			p.publish(time.Now())
			samples = movSamples(static, p.lineIDs)
			func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				p.stats.SampledStops = len(samples)
				p.stats.CycleStarted = time.Now()
			}()
			if len(samples) == 0 {
				needSleep = movBackoffMax
			}
		})
		if panicked {
			if !movSleep(ctx, movBackoffMin) {
				return
			}
			continue
		}
		if needSleep > 0 {
			if !movSleep(ctx, needSleep) {
				return
			}
			continue
		}
		start := time.Now()
		var stopLines map[int][]int
		if recoverRun("Moventis:stopLines", func() {
			stopLines = movStopLines(static, p.lineIDs)
		}) {
			if !movSleep(ctx, movBackoffMin) {
				return
			}
			continue
		}
		asked, skipped := 0, 0
		for _, sm := range samples {
			if ctx.Err() != nil {
				return
			}
			// Secondary-only Maresme stops are polled on even cycles so the
			// primary Mataró lines keep their ~6 min refresh cadence.
			if cycle%2 == 1 && !movStopIsPrimary(stopLines[sm.StopID], p.primary) {
				skipped++
				continue
			}
			var obs movStopObs
			var seenBefore bool
			func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				obs, seenBefore = p.obs[sm.StopID]
			}()
			if now := time.Now(); !movShouldAsk(now, obs, seenBefore, stopLines[sm.StopID], movDueFunc(sm.StopID, now)) {
				skipped++
				continue
			}
			asked++
			recoverRun("Moventis:stop", func() {
				body, err := p.get(ctx, fmt.Sprintf("/api/json/GetTiemposParada/ca/%d/%d/0", sm.StopID, sm.LineID))
				if err != nil {
					if errors.Is(err, errMovRateLimited) {
						p.throttled()
					} else if ctx.Err() == nil {
						p.failed(err)
					}
					return
				}
				etas, err := parseMovStopTimes(body)
				if errors.Is(err, errMovThrottled) {
					p.throttled()
					return
				}
				if err != nil {
					p.failed(err)
					return
				}
				p.ok()
				p.record(static, sm.StopID, etas, time.Now())
				p.publish(time.Now())
			})
		}
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.stats.LastCycleSec = math.Round(time.Since(start).Seconds())
			p.stats.AskedStops, p.stats.SkippedStops = asked, skipped
		}()
		cycle++
		if asked == 0 && !movSleep(ctx, movBackoffMin) {
			return // nothing due: do not spin
		}
		recoverRun("Moventis:retryMissing", func() {
			static = p.retryMissing(ctx, static)
		})
	}
}

func movSleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// record fans a single multi-line stop board out to every followed line at
// stopID. A followed line at the stop with no tracked bus clears its entry
// for the stop (no bus is coming soon).
func (p *movPoller) record(s *movStatic, stopID int, etas []movStopETA, at time.Time) {
	if p.sched != nil {
		p.sched.record(stopID, etas, at)
	}
	if bg := busGapsLive.Load(); bg != nil {
		bg.observeMovStopArrivals(s, stopID, etas, at)
	}
	noteMovArrivals(s, stopID, etas, at)
	followed := map[int]bool{}
	for _, id := range p.lineIDs {
		followed[id] = true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// Clear what this stop said before, for every followed line.
	for k := range p.preds {
		if k[2] == stopID {
			delete(p.preds, k)
		}
	}
	// Collect scheduled HH:MM departures per (line, direction) from both this
	// stop's response and the 24h schedule cache so opposite directions never
	// cross-contaminate delay scoring.
	schedByLineDir := map[[2]string][]string{}
	for _, e := range etas {
		if followed[e.LineID] && len(e.Sched) > 0 {
			dirStr, _, ok := movMatchRouteStrict(s.Routes[e.LineID], e.Dest)
			if !ok {
				continue
			}
			k := [2]string{strconv.Itoa(e.LineID), dirStr}
			schedByLineDir[k] = append(schedByLineDir[k], e.Sched...)
		}
	}
	ob := movStopObs{At: at, Lines: map[int]movLineObs{}}
	for _, e := range etas {
		if !followed[e.LineID] {
			continue
		}
		lo := ob.Lines[e.LineID]
		lo.Live = lo.Live || len(e.EtaSec) > 0
		if t := movNextSched(e.Sched, at); !t.IsZero() && (lo.NextSched.IsZero() || t.Before(lo.NextSched)) {
			lo.NextSched = t
		}
		ob.Lines[e.LineID] = lo
		if len(e.EtaSec) == 0 {
			continue
		}
		rt, ok := s.routeFor(e.LineID, stopID, e.Dest)
		if !ok {
			continue
		}
		k := [3]int{e.LineID, rt.Trayecto, stopID}
		p.preds[k] = movPrediction{LineID: e.LineID, Trayecto: rt.Trayecto, StopID: stopID, EtaSec: e.EtaSec, At: at}
		if p.delays != nil {
			code, routes := s.Lines[e.LineID].Code, s.Routes[e.LineID]
			dirStr := numToString(float64(movDirectionOf(routes, rt.Trayecto)))
			dirKey := [2]string{strconv.Itoa(e.LineID), dirStr}
			schedForDay := movSchedForDirDay(p.sched, e.LineID, stopID, dirStr, routes, schedByLineDir[dirKey], at)
			gc := gencatData()
			gcDir := -1
			if gc != nil {
				gcDir = gc.dirIDForRoute(e.LineID, rt)
			}
			p.delays.observeDirByDay(e.LineID, code, stopID, gcDir, e.EtaSec, schedForDay, at, gc)
		}
	}
	if p.obs == nil {
		p.obs = map[int]movStopObs{}
	}
	p.obs[stopID] = ob
	// Drop predictions too old to use.
	for k, v := range p.preds {
		if at.Sub(v.At) > movObsMaxAge {
			delete(p.preds, k)
		}
	}
}

// movCacheDir is where the routes are cached: DATA_DIR/moventis (the data
// directory, like the history database), not under the timetables' folder.
func movCacheDir() string {
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = filepath.Join(appRoot, "data")
	}
	return filepath.Join(dataDir, "moventis")
}
