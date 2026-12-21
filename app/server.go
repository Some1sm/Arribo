package main

// Port of server.js: the HTTP process. Its world (tracker, SIRI client,
// flight recorder) never touches SQLite or the providers directly; those go
// through the worker bridge, as in Node.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var processStart = time.Now()

type routeEntry struct {
	paths   []*route
	label   any // req.route.path: a string, or []any for an array of paths
	all     bool
	handler func(q *xreq, res *xres) error
}

// errNext is next() from a handler (res.sendFile on a directory).
var errNext = errors.New("next")

type Server struct {
	w                             *World
	reports                       *ReportCache
	bridge                        *WorkerBridge
	registry                      *TrackerRegistry
	router                        *TransitRouter
	fleet                         *fleetBroadcaster
	stopMemTrim                   func()
	trust                         []netip.Prefix
	limiter                       *apiLimiter
	publicDir                     string
	shuttingDown                  bool
	hasBeenReady                  bool
	probeSnap                     atomic.Pointer[probeSnapshot]
	refreshMu                     sync.Mutex // guards incidentRefresh and monthlyRefresh
	incidentCache                 *JSMap
	incidentRefresh               map[string]bool // incident cache keys being recomputed in the background
	inspectCache                  *JSMap          // short-TTL cache for hInspect
	monthlyCache                  *JSMap          // month ("2026-11") -> monthly report (hMonthly)
	monthlyRefresh                map[string]bool // months being recomputed in the background
	gpsGapCache                   *JSMap
	operatorCache, railStatsCache *JSMap
	queryFlights                  map[string]*singleflight       // singleflight dedup for cold/expired historyQuery misses
	csvFlights                    map[csvFlightKey]*singleflight // singleflight dedup for concurrent hCsv exports (guarded by w.mu)
	netVehiclesFlight             *netVehiclesFlight             // singleflight dedup for /api/network/vehicles misses (guarded by w.mu)
	netVehiclesSnap               *netVehiclesSnapshot           // precompressed /api/network/vehicles cache (guarded by w.mu)
	gtfsHealthCache               *gtfsHealthCacheEntry          // 60s TTL cache for /api/data-health gtfsFeeds (guarded by w.mu)
	historyQueryFn                func(ctx context.Context, op string, args any, timeoutMs float64) (any, error)
	sseRoute                      *routeEntry
	routes                        []*routeEntry
}

type singleflight struct {
	done    chan struct{}
	val     any
	err     error
	waiters int
	cancel  context.CancelFunc
}

type csvFlightKey struct {
	which string
	hours float64
	page  float64
	raw   bool
}

type cachedData struct {
	data      any
	timestamp float64
}

const (
	gtfsHealthCacheTTL     = 60 * time.Second
	gtfsHealthQueryTimeout = 2 * time.Second
)

type gtfsHealthCacheEntry struct {
	feeds     []any
	fetchedAt time.Time
	madridDay string
}

// getGtfsFeedHealth returns the GTFS feed horizon summary via the worker bridge,
// caching results for 60s (and rolling over on Europe/Madrid midnight) with
// singleflight deduplication and graceful degradation on worker errors.
// Must be called while holding s.w.mu.
func (s *Server) getGtfsFeedHealth(ctx context.Context, now time.Time) []any {
	day := now.In(madrid).Format("20060102")
	if c := s.gtfsHealthCache; c != nil && c.madridDay == day {
		if age := now.Sub(c.fetchedAt); age >= 0 && age < gtfsHealthCacheTTL {
			return c.feeds
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	qctx, cancel := context.WithTimeout(ctx, gtfsHealthQueryTimeout)
	defer cancel()
	raw, err := s.singleflightQuery(
		qctx,
		"gtfsFeedHealth:"+day,
		"getGtfsFeedHealth",
		O("nowMs", float64(now.UnixMilli())),
		float64(gtfsHealthQueryTimeout/time.Millisecond),
	)
	if err == nil {
		if feeds, ok := raw.([]any); ok {
			if feeds == nil {
				feeds = []any{}
			}
			s.gtfsHealthCache = &gtfsHealthCacheEntry{
				feeds:     feeds,
				fetchedAt: now,
				madridDay: day,
			}
			return feeds
		}
	}
	if s.gtfsHealthCache != nil && s.gtfsHealthCache.feeds != nil {
		return s.gtfsHealthCache.feeds
	}
	return []any{}
}

func reqContext(q *xreq) context.Context {
	if q != nil && q.r != nil {
		return q.r.Context()
	}
	return context.Background()
}

func singleflightDo[K comparable](
	s *Server,
	ctx context.Context,
	flights *map[K]*singleflight,
	key K,
	fn func(flightCtx context.Context) (any, error),
) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if *flights == nil {
		*flights = map[K]*singleflight{}
	}
	f, ok := (*flights)[key]
	if !ok {
		flightCtx, cancel := context.WithCancel(context.Background())
		f = &singleflight{
			done:    make(chan struct{}),
			waiters: 1,
			cancel:  cancel,
		}
		(*flights)[key] = f
		s.w.spawn(func() {
			defer func() {
				cancel()
				if (*flights)[key] == f {
					delete(*flights, key)
				}
				close(f.done)
			}()
			f.val, f.err = fn(flightCtx)
		})
	} else {
		f.waiters++
	}
	var canceled bool
	s.w.await(func() {
		select {
		case <-f.done:
		case <-ctx.Done():
			canceled = true
		}
	})
	f.waiters--
	if canceled {
		if f.waiters == 0 {
			if (*flights)[key] == f {
				delete(*flights, key)
			}
			f.cancel()
		}
		return nil, ctx.Err()
	}
	return f.val, f.err
}

func (s *Server) singleflightQuery(ctx context.Context, key, op string, args any, timeoutMs float64) (any, error) {
	return singleflightDo(s, ctx, &s.queryFlights, key, func(flightCtx context.Context) (any, error) {
		return s.historyQuery(flightCtx, op, args, timeoutMs)
	})
}

func (s *Server) storeOperatorCache(key string, data any, at float64) {
	if s.operatorCache == nil {
		s.operatorCache = newJSMap()
	}
	s.operatorCache.Set(key, &cachedData{data: data, timestamp: at})
	if s.operatorCache.Len() > 64 {
		s.operatorCache.DeleteOldest()
	}
}

// ---------------------------------------------------------------- dispatch

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target := r.RequestURI
	if target == "" {
		target = r.URL.RequestURI()
	}
	pathname, rawQuery, _ := splitTarget(target)
	q := &xreq{r: r, method: r.Method, url: target, pathname: pathname, start: time.Now()}
	q.ip = requestIP(r, s.trust)
	res := newXres(w, q)

	setSecurityHeaders(res.h)
	if q.pathname == "/mcp" {
		s.handleMCP(q, res)
		return
	}
	if res.cors() {
		_ = res.flush()
		return
	}
	if q.method == "GET" || q.method == "HEAD" {
		if kind := probeRoute(q.pathname); kind != "" {
			res.compress = true
			s.serveProbe(kind, res)
			_ = res.flush()
			return
		}
	}
	isAPI := useMatches("/api", q.pathname)
	if isAPI {
		if retry := s.limiter.allow(q.method, q.pathname, clientKey(q.ip)); retry > 0 {
			res.h.Set("Retry-After", itoa(retry))
			res.h.Set("Cache-Control", "no-store")
			res.status = 429
			res.json(O("success", false, "error", "Too many requests; retry shortly."))
			_ = res.flush()
			return
		}
	}
	if q.method != "GET" && q.method != "HEAD" {
		res.status = 405
		res.json(O("success", false, "error", "Method Not Allowed: This transit service is strictly read-only."))
		_ = res.flush()
		return
	}
	q.query = parseQuery(rawQuery)

	if handled, err := s.serveStatic(q, res); handled {
		if err != nil {
			s.w.mu.Lock()
			s.errorHandler(q, res, err)
			s.w.mu.Unlock()
		}
		_ = res.flush()
		return
	}

	func() {
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		s.dispatch(q, res, isAPI)
	}()

	if res.sse != nil {
		s.fleet.serve(res)
		return
	}
	if err := res.flush(); err != nil {
		return
	}
	if q.apiLogged {
		rp := q.routePath
		if rp == "/api/health" || rp == "/api/ready" || rp == "/api/fleet/events" {
			return
		}
		var route any = "unmatched"
		if rp != nil {
			route = rp
		}
		consoleLog(toJSON(O(
			"event", "http_request",
			"requestId", q.requestID,
			"route", route,
			"status", float64(res.status),
			"durationMs", jsRound(float64(time.Since(q.start).Nanoseconds())/1e6),
		)))
	}
}

// dispatch walks the in-world middleware and route stack.
func (s *Server) dispatch(q *xreq, res *xres, isAPI bool) {
	if isAPI {
		q.requestID = randomUUID()
		res.h.Set("X-Request-ID", q.requestID)
		q.apiLogged = true
	}
	if err := s.runRoutes(q, res); err != nil {
		s.errorHandler(q, res, err)
	}
}

func (s *Server) serveStatic(q *xreq, res *xres) (bool, error) {
	versioned := q.query.Get("v") != ""
	r := res.sendPipe(q.pathname, sendOptions{
		root:     s.publicDir,
		maxAgeMs: 5 * 60 * 1000,
		onHeaders: func(res *xres, p string) {
			if strings.HasSuffix(p, ".html") || strings.HasSuffix(p, "sw.js") {
				res.h.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
				res.h.Set("Pragma", "no-cache")
				res.h.Set("Expires", "0")
			} else if versioned && (strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".css")) {
				res.h.Set("Cache-Control", "public, max-age=31536000, immutable")
			}
		},
		directory: directoryRedirect,
	})
	if r.err != nil {
		if r.file || r.err.status >= 500 {
			return true, r.err
		}
		return false, nil
	}
	// Static files are compressed like API responses (gzip/br by
	// Accept-Encoding, compressible types of 1 KiB or more). Only a full 200
	// body: a 206 range is a byte slice of the uncompressed file, and a 304
	// or HEAD has no body.
	if r.file && res.file != nil && res.status == 200 {
		res.compress = true
	}
	return r.file || r.dir, nil
}

func (s *Server) runRoutes(q *xreq, res *xres) error {
	try := func(e *routeEntry) (bool, error) {
		for _, rt := range e.paths {
			params, ok, perr := rt.matchPath(q.pathname)
			if perr != nil {
				return true, perr
			}
			if !ok {
				continue
			}
			if !e.all && q.method != "GET" && q.method != "HEAD" {
				return false, nil
			}
			q.params = params
			q.routePath = e.label
			herr := s.runHandler(e, q, res)
			if herr == errNext {
				return false, nil
			}
			return true, herr
		}
		return false, nil
	}
	if done, err := try(s.sseRoute); done {
		return err
	}
	res.compress = true
	for _, e := range s.routes {
		if done, err := try(e); done {
			return err
		}
	}
	return nil
}

func (s *Server) runHandler(e *routeEntry, q *xreq, res *xres) (err error) {
	var herr error
	if perr := tryJS(func() { herr = e.handler(q, res) }); perr != nil {
		return perr
	}
	return herr
}

func (s *Server) errorHandler(q *xreq, res *xres, err error) {
	if res.headersSent() {
		return
	}
	var he *httpErr
	if errors.As(err, &he) {
		if he.status >= 400 && he.status < 500 {
			res.status = he.status
			res.json(O("success", false, "error", "Bad request"))
			return
		}
		if he.status >= 500 {
			res.status = he.status
			res.json(O("success", false, "error", "Service unavailable"))
			return
		}
	}
	s.sendInternalError(q, res, err, nil)
}

func (s *Server) sendInternalError(q *xreq, res *xres, err error, extra *Obj) {
	var route any = "unmatched"
	if q.routePath != nil {
		route = q.routePath
	}
	var rid any = Undefined
	if q.requestID != "" {
		rid = q.requestID
	}
	consoleError(toJSON(O("event", "http_error", "requestId", rid, "route", route, "errorType", errName(err))))
	res.status = 500
	res.json(O("success", false, "error", "Internal server error").Spread(extra))
}

var reNotFound = regexp.MustCompile(`(?i)not found`)

func (s *Server) handleRouteError(q *xreq, res *xres, err error) {
	if err != nil && reNotFound.MatchString(err.Error()) {
		res.status = 404
		res.json(O("success", false, "error", "Unknown line or stop"))
		return
	}
	s.sendInternalError(q, res, err, nil)
}

func (s *Server) resolveTrackerOr404(res *xres, lineID any) *lineResolution {
	var r *lineResolution
	var err error
	if perr := tryJS(func() { r, err = s.registry.getTrackerForLine(lineID) }); perr != nil || err != nil || r == nil || r.Tracker == nil {
		res.status = 404
		res.json(O("success", false, "error", "Unknown line"))
		return nil
	}
	return r
}

// ---------------------------------------------------------------- helpers

func qv(q *xreq, k string) any { return q.query.Get(k) }

func qvStr(q *xreq, k string) string {
	if q == nil || q.query == nil {
		return ""
	}
	v := q.query.Get(k)
	if v == nil || isUndef(v) {
		return ""
	}
	return jsString(v)
}

func field(x any, k string) any {
	switch o := x.(type) {
	case *Obj:
		if o != nil {
			return o.Get(k)
		}
	case *reportEntry:
		if o != nil {
			return o.get(k)
		}
	}
	return Undefined
}

func spreadCopy(x any) *Obj {
	if o, ok := x.(*Obj); ok && o != nil {
		return o.Clone()
	}
	return O()
}

// spreadAny is { ...dst, ...src } for whatever src the worker returned.
func spreadAny(dst *Obj, src any) *Obj {
	switch x := src.(type) {
	case *reportEntry:
		if x != nil {
			x.spreadInto(dst)
		}
	case *Obj:
		dst.Spread(x)
	case []any:
		for i, v := range x {
			dst.Set(itoa(i), v)
		}
	case string:
		i := 0
		for _, r := range x {
			dst.Set(itoa(i), string(r))
			i++
		}
	}
	return dst
}

func isNumberValue(v any) bool {
	switch v.(type) {
	case float64, int, int64:
		return true
	}
	return false
}

func numberOr0(v any) float64 {
	n := jsNumber(v)
	if math.IsNaN(n) || n == 0 {
		return 0
	}
	return n
}

func objKeysLen(v any) int {
	switch x := v.(type) {
	case *Obj:
		return x.Len()
	case []any:
		return len(x)
	case string:
		return utf16Count(x)
	}
	return 0
}

func objsAny(list []*Obj) []any {
	out := make([]any, len(list))
	for i, o := range list {
		out[i] = o
	}
	return out
}

func (s *Server) calendarInfo() *Obj {
	now := nowMs()
	var info *Obj
	if err := tryJS(func() { info = s.w.tracker.getServiceCalendarInfo(now) }); err != nil || info == nil {
		return serviceCalendarInfoBase(now)
	}
	return info
}

// historyQuery runs a worker request with the server's lock released.
func (s *Server) historyQuery(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.historyQueryFn != nil {
		return s.historyQueryFn(ctx, op, args, timeoutMs)
	}
	var res any
	var err error
	s.w.await(func() { res, err = s.bridge.historyQuery(ctx, op, args, timeoutMs) })
	return res, err
}

// searchStreets is `await streetGeocoder.searchStreets(q, limit)`; a thrown
// error comes back as err.
func (s *Server) searchStreets(query string, limit int) ([]*Obj, error) {
	var catalog func() []*Obj
	if !streetGeocoder.hasCatalog() {
		stops := s.allStops()
		catalog = func() []*Obj { return stops }
	}
	var out []*Obj
	err := tryJS(func() { s.w.await(func() { out = streetGeocoder.searchStreets(query, limit, catalog) }) })
	return out, err
}

func (s *Server) allStops() []*Obj {
	m := s.w.tracker.allStopsMap
	out := make([]*Obj, 0, m.Len())
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		if o, ok := v.(*Obj); ok {
			out = append(out, o)
		}
	}
	return out
}

// ---------------------------------------------------------------- harmonizers

func standardizeVehicle(raw any) *Obj {
	v := spreadCopy(raw)
	rawDelay := v.Get("delayMinutes")
	if isUndef(rawDelay) {
		rawDelay = v.Get("delayMins")
	}
	delay := 0.0
	if n := jsNumber(rawDelay); isFinite(n) {
		delay = n
	}
	v.Set("delayMinutes", delay)
	v.Set("delayMins", delay)

	var isReal bool
	switch {
	case !v.IsUndef("isRealTime"):
		isReal = truthy(v.Get("isRealTime"))
	case !v.IsUndef("isRealtime"):
		isReal = truthy(v.Get("isRealtime"))
	default:
		isReal = !truthy(v.Get("isEstimated"))
	}
	v.Set("isRealTime", isReal)
	v.Set("isRealtime", isReal)

	rawSpeed := v.Get("speedKmh")
	if isUndef(rawSpeed) {
		rawSpeed = v.Get("speed")
	}
	speed := 0.0
	if n := jsNumber(rawSpeed); isFinite(n) {
		speed = n
	}
	v.Set("speedKmh", speed)
	v.Set("speed", speed)

	if truthy(v.Get("isGhostVehicle")) || (truthy(v.Get("vehicleId")) && strings.HasPrefix(jsString(v.Get("vehicleId")), "EST_")) {
		v.Set("isGhostVehicle", true)
		v.Set("isEstimated", true)
		v.Set("isRealTime", false)
		v.Set("isRealtime", false)
		if !truthy(v.Get("delayBadgeText")) {
			v.Set("delayBadgeText", "⚡ Estimat (sense GPS)")
		}
		if !truthy(v.Get("delayFormatted")) {
			v.Set("delayFormatted", "Horari teòric")
		}
		if !truthy(v.Get("statusText")) {
			v.Set("statusText", "⚡ Vehicle estimat segons horari oficial (sense GPS)")
		}
	}

	if v.IsUndef("lat") {
		if n := jsNumber(v.Get("latitude")); isFinite(n) {
			v.Set("lat", n)
		}
	}
	if v.IsUndef("lon") {
		if n := jsNumber(v.Get("longitude")); isFinite(n) {
			v.Set("lon", n)
		}
	}
	if n := jsNumber(v.Get("lat")); isFinite(n) {
		v.Set("latitude", n)
	}
	if n := jsNumber(v.Get("lon")); isFinite(n) {
		v.Set("longitude", n)
	}

	if !truthy(v.Get("lastUpdate")) {
		lu := v.Get("recordedAt")
		if !truthy(lu) {
			lu = isoString(nowMs())
		}
		v.Set("lastUpdate", lu)
	}

	if v.IsUndef("isElectric") {
		fleet := getVehicleFleetInfo(or(v.Get("vehicleId"), v.Get("tripId")))
		v.Set("propulsion", fleet.Get("propulsion"))
		v.Set("isElectric", fleet.Get("isElectric"))
		v.Set("isHybrid", fleet.Get("isHybrid"))
		v.Set("propulsionBadge", fleet.Get("propulsionBadge"))
		v.Set("propulsionIcon", fleet.Get("badgeIcon"))
		v.Set("propulsionClass", fleet.Get("badgeClass"))
		v.Set("modelName", fleet.Get("modelName"))
		v.Set("isAccessible", fleet.Get("isAccessible"))
	}
	return v
}

func mapStandardize(list []any) []any {
	out := make([]any, len(list))
	for i, x := range list {
		out[i] = standardizeVehicle(x)
	}
	return out
}

func harmonizeDeparture(dep any) *Obj {
	d := spreadCopy(dep)
	rawDelay := d.Get("delayMinutes")
	if isUndef(rawDelay) {
		rawDelay = d.Get("delayMins")
	}
	delay := 0.0
	if n := jsNumber(rawDelay); isFinite(n) {
		delay = jsRound(n)
	}
	d.Set("delayMinutes", delay)
	d.Set("delayMins", delay)

	rt := d.Get("isRealTime")
	if isUndef(rt) {
		rt = d.Get("isRealtime")
	}
	isRealTime := truthy(rt)
	d.Set("isRealTime", isRealTime)
	d.Set("isRealtime", isRealTime)

	if !truthy(d.Get("delayStatus")) {
		ev := computeDelayStatus(delay, isRealTime, O(
			"scheduledTime", or(d.Get("scheduledTime"), d.Get("departureTime")),
			"isFirstOfDay", truthy(d.Get("isFirstOfDay")),
			"isNextService", truthy(d.Get("isNextService")),
			"isPassed", truthy(d.Get("isPassed")),
			"isEstimated", truthy(d.Get("isEstimated")),
			"isRegulating", truthy(d.Get("isRegulating")),
			"isOriginRegulating", truthy(d.Get("isOriginRegulating")),
			"originTerminalName", d.Get("originTerminalName"),
			"originDepartureTime", d.Get("originDepartureTime"),
		))
		d.Set("delayStatus", ev.Get("delayStatus"))
		if !truthy(d.Get("delayBadgeText")) {
			d.Set("delayBadgeText", ev.Get("delayBadgeText"))
		}
		if !truthy(d.Get("delayFormatted")) {
			d.Set("delayFormatted", ev.Get("delayFormatted"))
		}
		if !truthy(d.Get("comparisonText")) {
			d.Set("comparisonText", ev.Get("comparisonText"))
		}
	}
	if !truthy(d.Get("formattedStatus")) {
		d.Set("formattedStatus", formatCountdownStatus(d.Get("minutesAway")))
	}
	return d
}

func mapHarmonize(list []any) []any {
	out := make([]any, len(list))
	for i, x := range list {
		out[i] = harmonizeDeparture(x)
	}
	return out
}

func (s *Server) harmonizeDeparturesEnvelope(data any, lineID any) any {
	o, ok := data.(*Obj)
	if !ok || o == nil {
		return data
	}
	stopRaw := or(o.Get("stop"), O())
	stopID := or(or(o.Get("stopId"), field(stopRaw, "id")), nil)
	stopName := or(or(o.Get("stopName"), field(stopRaw, "name")), "")
	departures := []any{}
	if arr, ok := o.Get("departures").([]any); ok {
		departures = mapHarmonize(arr)
	}
	stop := O(
		"id", or(field(stopRaw, "id"), stopID),
		"code", or(field(stopRaw, "code"), stopID),
		"name", stopName,
		"zone", or(field(stopRaw, "zone"), "Mataró Urbà"),
	)
	if v := field(stopRaw, "lat"); !isUndef(v) {
		stop.Set("lat", v)
	} else if v := field(stopRaw, "latitude"); isNumberValue(v) {
		stop.Set("lat", v)
	}
	if v := field(stopRaw, "lon"); !isUndef(v) {
		stop.Set("lon", v)
	} else if v := field(stopRaw, "longitude"); isNumberValue(v) {
		stop.Set("lon", v)
	}
	out := o.Clone()
	out.Set("lineId", or(o.Get("lineId"), jsString(or(lineID, ""))))
	out.Set("stopId", stopID)
	out.Set("stopName", stopName)
	out.Set("stop", stop)
	out.Set("departures", departures)
	if isNumberValue(o.Get("totalDepartures")) {
		out.Set("totalDepartures", o.Get("totalDepartures"))
	} else {
		out.Set("totalDepartures", float64(len(departures)))
	}
	if truthy(o.Get("calendarInfo")) {
		out.Set("calendarInfo", o.Get("calendarInfo"))
	} else {
		out.Set("calendarInfo", s.calendarInfo())
	}
	out.Set("lastUpdated", or(o.Get("lastUpdated"), isoString(nowMs())))
	return out
}

func (s *Server) harmonizeTargetEta(data any, direction any) any {
	o, ok := data.(*Obj)
	if !ok || o == nil {
		return data
	}
	tsRaw := or(o.Get("targetStop"), O())
	coords := field(tsRaw, "coords")
	tsLat := field(tsRaw, "lat")
	if isUndef(tsLat) {
		tsLat = Undefined
		if truthy(coords) {
			tsLat = field(coords, "lat")
		}
	}
	tsLon := field(tsRaw, "lon")
	if isUndef(tsLon) {
		tsLon = Undefined
		if truthy(coords) {
			tsLon = field(coords, "lon")
		}
	}
	nested := spreadCopy(or(coords, O()))
	if !isUndef(tsLat) {
		nested.Set("lat", tsLat)
	}
	if !isUndef(tsLon) {
		nested.Set("lon", tsLon)
	}
	targetStop := spreadCopy(tsRaw)
	if !isUndef(tsLat) {
		targetStop.Set("lat", tsLat)
	}
	if !isUndef(tsLon) {
		targetStop.Set("lon", tsLon)
	}
	if !nested.IsUndef("lat") || !nested.IsUndef("lon") {
		targetStop.Set("coords", nested)
	}
	var upcoming []any
	if arr, ok := o.Get("upcomingDepartures").([]any); ok {
		upcoming = arr
	} else if arr, ok := o.Get("allDepartures").([]any); ok {
		upcoming = arr
	} else {
		upcoming = []any{}
	}
	allDepartures := upcoming
	if arr, ok := o.Get("allDepartures").([]any); ok {
		allDepartures = arr
	}
	out := o.Clone()
	out.Set("targetStop", targetStop)
	if !o.IsUndef("direction") {
		out.Set("direction", jsString(o.Get("direction")))
	} else {
		out.Set("direction", jsString(or(direction, "0")))
	}
	out.Set("directionName", or(o.Get("directionName"), nil))
	if truthy(o.Get("nextBus")) {
		out.Set("nextBus", harmonizeDeparture(o.Get("nextBus")))
	} else {
		out.Set("nextBus", nil)
	}
	out.Set("upcomingDepartures", mapHarmonize(upcoming))
	out.Set("allDepartures", mapHarmonize(allDepartures))
	if truthy(o.Get("calendarInfo")) {
		out.Set("calendarInfo", o.Get("calendarInfo"))
	} else {
		out.Set("calendarInfo", s.calendarInfo())
	}
	out.Set("serviceStatus", or(o.Get("serviceStatus"), nil))
	out.Set("lastUpdated", or(o.Get("lastUpdated"), isoString(nowMs())))
	return out
}

// ---------------------------------------------------------------- SSE

var ssePingFrame = []byte(": ping\n\n")

type sseClient struct {
	key         string
	queue       *msgQueue[[]byte]
	rc          *http.ResponseController // guarded by queue.mu
	pingPending bool                     // guarded by queue.mu
	removed     bool
}

func (c *sseClient) extendWriteDeadline() *http.ResponseController {
	q := c.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || c.rc == nil {
		return nil
	}
	_ = c.rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
	return c.rc
}

func (c *sseClient) closeAndAbort() {
	q := c.queue
	q.mu.Lock()
	q.closed = true
	q.cond.Broadcast()
	rc := c.rc
	c.rc = nil
	if rc != nil {
		_ = rc.SetWriteDeadline(time.Now())
	}
	q.mu.Unlock()
}

func (c *sseClient) signalPing() {
	q := c.queue
	q.mu.Lock()
	if !q.closed {
		c.pingPending = true
		q.cond.Signal()
	}
	q.mu.Unlock()
}

func (c *sseClient) clearPing() {
	q := c.queue
	q.mu.Lock()
	c.pingPending = false
	q.mu.Unlock()
}

func (c *sseClient) nextFrame() (frame []byte, isPing bool, ok bool) {
	q := c.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.head == len(q.items) && !c.pingPending && !q.closed {
		q.cond.Wait()
	}
	if q.closed {
		c.pingPending = false
		return nil, false, false
	}
	if f, has := q.popLocked(); has {
		c.pingPending = false
		return f, false, true
	}
	if c.pingPending {
		c.pingPending = false
		return ssePingFrame, true, true
	}
	return nil, false, false
}

type fleetBroadcaster struct {
	s              *Server
	clients        []*sseClient
	perClient      map[string]int
	latestSnapshot *Obj   // latest immutable snapshot passed to broadcast; nil before first
	latest         []byte // cached JSON of latestSnapshot, lazily populated when a client connects
	stop           chan struct{}
	closed         bool
}

const sseMaxClients = 200
const sseMaxPerClient = 8

// sseMaxQueued frames may wait for a client before the backlog is replaced
// by the newest frame (each fleet frame is a full snapshot, so nothing is
// lost). sseWriteTimeout bounds one frame's write: a client that has stopped
// reading is dropped instead of holding its connection open indefinitely.
const sseMaxQueued = 4
const sseWriteTimeout = 30 * time.Second

func newFleetBroadcaster(s *Server) *fleetBroadcaster {
	return &fleetBroadcaster{s: s, perClient: map[string]int{}}
}

// fleetSnapshotReadyForSSE reports whether every vehicle in snapshot already
// omits "history" and has normalized lat/lon/latitude/longitude coordinates,
// allowing SSE framing to skip stripFleetHistory's per-vehicle rebuild.
func fleetSnapshotReadyForSSE(snapshot *Obj) bool {
	if snapshot == nil {
		return true
	}
	raw, ok := snapshot.Get("vehicles").([]any)
	if !ok || len(raw) == 0 {
		return true
	}
	for _, item := range raw {
		o, ok := item.(*Obj)
		if !ok || o == nil || o.fleetSnapshot {
			continue
		}
		if o.Has("history") {
			return false
		}
		if o.IsUndef("lat") {
			if rawLat := o.Get("latitude"); !isNullish(rawLat) && isFinite(jsNumber(rawLat)) {
				return false
			}
		}
		if o.IsUndef("lon") {
			if rawLon := o.Get("longitude"); !isNullish(rawLon) && isFinite(jsNumber(rawLon)) {
				return false
			}
		}
		if o.IsUndef("latitude") {
			if rawLat := o.Get("lat"); !isNullish(rawLat) && isFinite(jsNumber(rawLat)) {
				return false
			}
		}
		if o.IsUndef("longitude") {
			if rawLon := o.Get("lon"); !isNullish(rawLon) && isFinite(jsNumber(rawLon)) {
				return false
			}
		}
	}
	return true
}

func (b *fleetBroadcaster) frame() []byte {
	if b.latest == nil && b.latestSnapshot != nil {
		snap := b.latestSnapshot
		if !fleetSnapshotReadyForSSE(snap) {
			snap = stripFleetHistory(snap)
		}
		b.latest = toJSON(snap)
	}
	if b.latest != nil {
		return append(append([]byte("event: fleet\ndata: "), b.latest...), '\n', '\n')
	}
	return []byte("event: waiting\ndata: {}\n\n")
}

func (b *fleetBroadcaster) removeClient(c *sseClient) {
	if c.removed {
		return
	}
	c.removed = true
	for i, x := range b.clients {
		if x == c {
			b.clients = append(b.clients[:i:i], b.clients[i+1:]...)
			break
		}
	}
	left := b.perClient[c.key] - 1
	if _, ok := b.perClient[c.key]; !ok {
		left = 0
	}
	if left > 0 {
		b.perClient[c.key] = left
	} else {
		delete(b.perClient, c.key)
	}
	c.closeAndAbort()
}

// stripFleetHistory returns a shallow copy of the SSE fleet snapshot with
// each vehicle's breadcrumb "history" array omitted (~83% of raw frame bytes;
// unused by SSE clients, which fetch /api/vehicle/:id/trail on demand).
// The original in-memory flightRecorder objects are never mutated.
func stripFleetHistory(snapshot *Obj) *Obj {
	if snapshot == nil {
		return nil
	}
	raw, ok := snapshot.Get("vehicles").([]any)
	if !ok || len(raw) == 0 {
		return snapshot
	}
	slim := make([]any, len(raw))
	for i, item := range raw {
		o, ok := item.(*Obj)
		if !ok || o == nil {
			slim[i] = item
			continue
		}
		cp := O()
		for _, kv := range o.kvs {
			if kv.k == "history" {
				continue
			}
			cp.Set(kv.k, kv.v)
		}
		if cp.IsUndef("lat") {
			if rawLat := cp.Get("latitude"); !isNullish(rawLat) {
				if n := jsNumber(rawLat); isFinite(n) {
					cp.Set("lat", n)
				}
			}
		}
		if cp.IsUndef("lon") {
			if rawLon := cp.Get("longitude"); !isNullish(rawLon) {
				if n := jsNumber(rawLon); isFinite(n) {
					cp.Set("lon", n)
				}
			}
		}
		if cp.IsUndef("latitude") {
			if rawLat := cp.Get("lat"); !isNullish(rawLat) {
				if n := jsNumber(rawLat); isFinite(n) {
					cp.Set("latitude", n)
				}
			}
		}
		if cp.IsUndef("longitude") {
			if rawLon := cp.Get("lon"); !isNullish(rawLon) {
				if n := jsNumber(rawLon); isFinite(n) {
					cp.Set("longitude", n)
				}
			}
		}
		slim[i] = cp
	}
	out := O()
	for _, kv := range snapshot.kvs {
		if kv.k == "vehicles" {
			out.Set("vehicles", slim)
		} else {
			out.Set(kv.k, kv.v)
		}
	}
	return out
}

func (b *fleetBroadcaster) broadcast(snapshot *Obj) {
	b.latestSnapshot = snapshot
	b.latest = nil
	if len(b.clients) == 0 {
		return
	}
	f := b.frame()
	for _, c := range append([]*sseClient(nil), b.clients...) {
		c.queue.pushLatest(f, sseMaxQueued)
	}
}

func (b *fleetBroadcaster) handleRequest(q *xreq, res *xres) error {
	if q.method == "HEAD" {
		res.status = 405
		res.json(O("success", false, "error", "SSE stream requires GET."))
		return nil
	}
	if b.closed || (b.s != nil && b.s.shuttingDown) {
		res.status = 503
		res.json(O("success", false, "error", "Server is shutting down."))
		return nil
	}
	if len(b.clients) >= sseMaxClients {
		res.status = 503
		res.json(O("success", false, "error", "Too many fleet stream clients."))
		return nil
	}
	key := clientKey(q.ip)
	if b.perClient[key] >= sseMaxPerClient {
		res.status = 429
		res.json(O("success", false, "error", "Too many fleet streams from this client."))
		return nil
	}
	res.status = 200
	res.h.Set("Content-Type", "text/event-stream; charset=utf-8")
	res.h.Set("Cache-Control", "no-cache, no-store, no-transform")
	res.h.Set("Connection", "keep-alive")
	res.h.Set("X-Accel-Buffering", "no")
	var rc *http.ResponseController
	if res.w != nil {
		rc = http.NewResponseController(res.w)
	}
	c := &sseClient{key: key, queue: newMsgQueue[[]byte](), rc: rc}
	b.clients = append(b.clients, c)
	b.perClient[key]++
	res.sse = c
	c.queue.push(b.frame())
	return nil
}

// serve streams one client's frames, outside the world lock.
func (b *fleetBroadcaster) serve(res *xres) {
	c := res.sse
	done := make(chan struct{})
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[SSE] Recovered panic in fleet stream: %v", r)
		}
		b.s.w.mu.Lock()
		b.removeClient(c)
		b.s.w.mu.Unlock()
		close(done)
	}()
	w := res.w
	res.h.Del("Connection") // hop-by-hop: net/http manages keep-alive itself
	rc := c.extendWriteDeadline()
	if rc == nil {
		return
	}
	w.WriteHeader(200)
	if err := rc.Flush(); err != nil {
		return
	}
	ctx := res.req.r.Context()
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[SSE] Recovered panic in fleet disconnect watcher: %v", r)
			}
		}()
		select {
		case <-ctx.Done():
			b.s.w.mu.Lock()
			defer b.s.w.mu.Unlock()
			b.removeClient(c)
		case <-done:
			return
		}
	}()
	for {
		f, isPing, ok := c.nextFrame()
		if !ok {
			return
		}
		if c.extendWriteDeadline() == nil {
			return
		}
		if _, err := w.Write(f); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
		if !isPing {
			c.clearPing()
		}
	}
}

var ssePingInterval = 25 * time.Second

func (b *fleetBroadcaster) pingAll() {
	b.s.w.mu.Lock()
	defer b.s.w.mu.Unlock()
	for _, c := range append([]*sseClient(nil), b.clients...) {
		c.signalPing()
	}
}

func (b *fleetBroadcaster) start() {
	if b.closed || b.stop != nil {
		return
	}
	b.stop = make(chan struct{})
	stop := b.stop
	go func() {
		t := time.NewTicker(ssePingInterval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				recoverRun("SSE:pingAll", b.pingAll)
			}
		}
	}()
}

func (b *fleetBroadcaster) shutdown() {
	b.closed = true
	if b.stop != nil {
		close(b.stop)
		b.stop = nil
	}
	for _, c := range append([]*sseClient(nil), b.clients...) {
		b.removeClient(c)
	}
}

// ---------------------------------------------------------------- startup

func newServer() (*Server, error) {
	trust, err := parseTrustedProxies(os.Getenv("TRUSTED_PROXIES"))
	if err != nil {
		return nil, err
	}
	s := &Server{
		trust:           trust,
		limiter:         newAPILimiter(),
		publicDir:       filepath.Join(appRoot, "public"),
		incidentCache:   newJSMap(),
		incidentRefresh: map[string]bool{},
		inspectCache:    newJSMap(),
		monthlyCache:    newJSMap(),
		monthlyRefresh:  map[string]bool{},
		gpsGapCache:     newJSMap(),
		operatorCache:   newJSMap(),
	}
	s.w = newWorld("server")
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	s.reports = newReportCache(s.w)
	s.registry = newTrackerRegistry(s.w.tracker)
	s.router = newTransitRouter(s.w.tracker)
	s.bridge = newWorkerBridge(s.w, s.reports)
	s.bridge.onStatusChange(s.publishProbeSnapshot)

	s.bridge.start()
	s.w.fr.setAutoExtrapolation(false)
	s.w.fr.setHistoryGateway(func(op string, args *Obj) (any, error) {
		timeout := 10000.0
		if op == "getLineDelayStats" {
			timeout = 25000
		}
		return s.bridge.historyQuery(context.Background(), op, args, timeout)
	})
	s.w.siri.setRpcBackend(func(op string, args *Obj) (any, error) {
		return s.bridge.historyQuery(context.Background(), op, args, 1200)
	})
	s.w.tracker.setAvisosRpcBackend(func() (*Obj, error) {
		res, err := s.bridge.historyQuery(context.Background(), "getMataroAvisos", O(), 7000)
		if err != nil {
			return nil, err
		}
		if isNullish(res) {
			return nil, errors.New("Cannot read properties of null (reading 'avisos')")
		}
		if o, ok := res.(*Obj); ok {
			return o, nil
		}
		return O(), nil
	})
	s.fleet = newFleetBroadcaster(s)
	s.bridge.onFleetUpdate(func(payload *Obj) {
		if payload == nil {
			return
		}
		if v, ok := payload.Get("vehicles").([]any); ok {
			s.w.tracker.syncFleetVehicles(v)
			ts := payload.Get("timestamp")
			if !truthy(ts) {
				ts = float64(nowMs())
			}
			s.fleet.broadcast(O("timestamp", ts, "vehicles", v))
		}
	})
	s.fleet.start()
	s.buildRoutes()
	s.publishProbeSnapshot()
	return s, nil
}

var reCoreDump = regexp.MustCompile(`^core(\.\d+)?$`)

func cleanCoreDumps() {
	entries, err := os.ReadDir(appRoot)
	if err != nil {
		return
	}
	for _, e := range entries {
		if reCoreDump.MatchString(e.Name()) {
			if os.Remove(filepath.Join(appRoot, e.Name())) == nil {
				log.Printf("[Startup] Cleaned residual core dump file: %s", e.Name())
			}
		}
	}
}

const (
	serverReadHeaderTimeout = 10 * time.Second
	serverReadTimeout       = 15 * time.Second
	serverIdleTimeout       = 5 * time.Second
)

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: serverReadHeaderTimeout,
		ReadTimeout:       serverReadTimeout,
		IdleTimeout:       serverIdleTimeout,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(os.Stderr, "", 0),
	}
}

func runServer() int {
	log.SetFlags(0)
	log.SetOutput(os.Stdout)
	cleanCoreDumps()
	startPprof()
	stopMemTrim := startMemTrimmer()
	defer stopMemTrim()
	loadHolidays(filepath.Join(srcDataDir(), "holidays.json"))
	loadFares(filepath.Join(srcDataDir(), "fares.json"))
	if err := loadSchedules(filepath.Join(srcDataDir(), "mataro_schedules.seasons.json"), filepath.Join(srcDataDir(), "mataro_schedules.json")); err != nil {
		fmt.Fprintln(os.Stderr, "[MataroSchedules] Could not load timetables:", err)
		return 1
	}
	s, err := newServer()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	s.stopMemTrim = stopMemTrim
	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}
	httpSrv := newHTTPServer(":"+port, s)
	listenErr := make(chan error, 1)
	go func() { listenErr <- httpSrv.ListenAndServe() }()
	fmt.Println("\n======================================================")
	fmt.Println("🚌 Arribo! Mataró Bus Tracker HTTP Server")
	fmt.Println("📡 URL: http://localhost:" + port)
	fmt.Println("📊 Lines: Mataró Bus Urbà (L1 - L8)")
	fmt.Println("🛰️ SIRI: sirimataro.avanzagrupo.com")
	fmt.Print("======================================================\n\n")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-listenErr:
		fmt.Fprintln(os.Stderr, err)
		return 1
	case <-sig:
	}
	deadline := time.Now().Add(shutdownDeadline)
	done := make(chan struct{})
	go func() {
		s.shutdown(httpSrv, deadline)
		close(done)
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-done:
		return 0
	case <-timer.C:
		return 1
	}
}

const (
	shutdownDeadline    = 12 * time.Second
	httpShutdownTimeout = 3 * time.Second
)

func (s *Server) shutdown(httpSrv *http.Server, deadline time.Time) {
	if deadline.IsZero() {
		deadline = time.Now().Add(shutdownDeadline)
	}
	s.w.mu.Lock()
	s.shuttingDown = true
	s.publishProbeSnapshot()
	s.fleet.shutdown()
	s.w.mu.Unlock()
	if s.stopMemTrim != nil {
		s.stopMemTrim()
	}
	if httpSrv != nil {
		httpBudget := min(httpShutdownTimeout, max(0, time.Until(deadline)))
		ctx, cancel := context.WithTimeout(context.Background(), httpBudget)
		if err := httpSrv.Shutdown(ctx); err != nil {
			httpSrv.Close()
		}
		cancel()
	}
	if s.bridge != nil {
		workerBudget := max(0, time.Until(deadline))
		s.w.mu.Lock()
		s.bridge.shutdown(workerBudget)
		s.w.mu.Unlock()
	}
	consoleLog([]byte(`{"event":"shutdown_complete"}`))
}

// ---------------------------------------------------------------- routes

func (s *Server) get(paths []string, h func(q *xreq, res *xres) error) {
	e := &routeEntry{handler: h}
	if len(paths) == 1 {
		e.label = paths[0]
	} else {
		e.label = stringsToAny(paths)
	}
	for _, p := range paths {
		e.paths = append(e.paths, compileRoute(p))
	}
	s.routes = append(s.routes, e)
}

func p(paths ...string) []string { return paths }

func (s *Server) sendPage(res *xres, file string) error {
	res.h.Set("Cache-Control", "no-store, no-cache, must-revalidate, proxy-revalidate, max-age=0")
	res.h.Set("Pragma", "no-cache")
	res.h.Set("Expires", "0")
	r := res.sendPipe(filepath.Join(s.publicDir, file), sendOptions{maxAgeMs: 0})
	if r.dir {
		return errNext
	}
	if r.err != nil {
		return r.err
	}
	return nil
}

func (s *Server) buildRoutes() {
	s.sseRoute = &routeEntry{label: "/api/fleet/events", paths: []*route{compileRoute("/api/fleet/events")},
		handler: s.fleet.handleRequest}

	planPages := p("/plan", "/com-anar-hi", "/rutes", "/itinerari")
	dadesPages := p("/dades", "/observatori", "/analytics")
	fontsPages := p("/fonts", "/sources", "/fuentes")
	sobrePages := p("/sobre", "/about", "/info", "/contacte", "/contacto")
	s.get(planPages, func(q *xreq, res *xres) error { return s.sendPage(res, "plan.html") })
	s.get(dadesPages, func(q *xreq, res *xres) error { return s.sendPage(res, "dades.html") })
	s.get(fontsPages, func(q *xreq, res *xres) error { return s.sendPage(res, "fonts.html") })
	s.get(sobrePages, func(q *xreq, res *xres) error { return s.sendPage(res, "sobre.html") })

	s.get(p("/api/ready", "/ready"), s.hReady)
	s.get(p("/api/health", "/health"), s.hHealth)
	s.get(p("/api/data-health"), s.hDataHealth)
	s.get(p("/api/lines"), s.hLines)
	s.get(p("/api/search/stops"), s.hSearchStops)
	s.get(p("/api/geocode"), s.hGeocode)
	s.get(p("/api/network/vehicles"), s.hNetworkVehicles)
	s.get(p("/api/network/bus-routes"), s.hBusRoutes)
	s.get(p("/api/network/rail-routes"), s.hRailRoutes)
	s.get(p("/api/rail/alerts"), s.hRailAlerts)
	s.get(p("/api/fgc/ridership"), s.hFgcRidership)
	s.get(p("/api/fgc/accessibility"), s.hFgcAccessibility)
	s.get(p("/api/line/:lineId"), s.hLine)
	s.get(p("/api/line/:lineId/target-eta"), s.hLineTargetEta)
	s.get(p("/api/line/:lineId/vehicles"), s.hLineVehicles)
	s.get(p("/api/line/:lineId/stop/:stopId/departures"), s.hLineStopDepartures)
	s.get(p("/api/mataro/lines"), func(q *xreq, res *xres) error {
		res.json(O("success", true, "lines", s.w.tracker.getLines()))
		return nil
	})
	s.get(p("/api/mataro/line/:lineId"), s.hMataroLine)
	s.get(p("/api/mataro/target-eta"), s.hMataroTargetEta)
	s.get(p("/api/mataro/stop/:stopId/departures"), s.hMataroStopDepartures)
	s.get(p("/api/mataro/stops/departures"), s.hMataroStopsDepartures)
	s.get(p("/api/mataro/stops/nearby", "/api/mataro/nearby", "/api/stops/nearby"), s.hNearby)
	s.get(p("/api/hub/connections"), s.hHubConnections)
	s.get(p("/api/mataro/plan", "/api/plan"), s.hPlan)
	s.get(p("/api/mataro/line/:lineId/traffic"), s.hTraffic)
	s.get(p("/api/disruptions"), s.hDisruptions)
	s.get(p("/api/vehicles"), s.hVehicles)
	s.get(p("/api/fleet/live"), s.hFleetLive)
	s.get(p("/api/trains"), s.hTrains)
	s.get(p("/api/vehicle/:vehicleId/trail"), s.hTrail)
	s.get(p("/api/line/:lineId/stats"), s.hLineStats)
	s.get(p("/api/line/:lineId/schedule"), s.hLineSchedule)
	s.get(p("/api/analytics/journalism", "/api/retards/journalism"), s.hJournalism)
	s.get(p("/api/analytics/report/monthly", "/api/retards/report/monthly"), s.hMonthly)
	s.get(p("/api/analytics/export/csv", "/api/retards/export/csv"), func(q *xreq, res *xres) error {
		return s.hCsv(q, res, "exportCsv", "transit_delays_")
	})
	s.get(p("/api/analytics/export/visits.csv", "/api/retards/export/visits.csv"), func(q *xreq, res *xres) error {
		return s.hCsv(q, res, "exportVisitsCsv", "transit_stop_visits_")
	})
	s.get(p("/api/retards/ranking", "/api/analytics/ranking"), s.hRanking)
	s.get(p("/api/analytics/termometre", "/api/retards/termometre"), s.hTermometre)
	s.get(p("/api/analytics/incidents", "/api/retards/incidents", "/api/analytics/line/:lineId/incidents"), s.hIncidents)
	s.get(p("/api/analytics/incidents/inspect"), s.hInspect)
	s.get(p("/api/analytics/gps-gaps"), s.hGpsGaps)
	s.get(p("/api/analytics/operators"), s.hOperators)
	s.get(p("/api/analytics/operators/line"), s.hOperatorLine)
	s.get(p("/api/analytics/operators/history"), s.hOperatorHistory)
	s.get(p("/api/analytics/network"), s.hNetwork)
	s.get(p("/api/moventis"), s.hMoventis)
	s.get(p("/api/analytics/gps-gaps/paths"), s.hGpsGapPaths)
	s.get(p("/api/analytics/gps-gaps/passes"), s.hGpsGapPasses)
	s.get(p("/api/diagnostics/upstream"), s.hDiagUpstream)
	s.get(p("/api/diagnostics/test"), s.hDiagTest)
	s.get(p("/sw.js"), func(q *xreq, res *xres) error { return s.sendPage(res, "sw.js") })

	s.get(p("/api/*"), func(q *xreq, res *xres) error {
		res.status = 404
		res.json(O("success", false, "error", "API endpoint '"+q.pathname+"' not found."))
		return nil
	})
	s.routes[len(s.routes)-1].all = true
	s.get(p("*"), s.sendNotFoundOrHome)
}

// ---------------------------------------------------------------- probes

type probeReportEntry struct {
	hours     int
	metaTs    float64
	hasMetaTs bool
}

const defaultProbeHeartbeatTimeoutMs = 60_000.0

// probeSnapshot is an immutable snapshot of server/worker/report state published
// via atomic.Pointer so /api/health, /health, /api/ready, and /ready never
// acquire s.w.mu, b.mu, or k.w.mu.
type probeSnapshot struct {
	publishedAt             float64
	heartbeatTimeoutMs      float64
	workerHealthy           bool
	workerRunning           bool
	workerWedged            bool
	pendingReplacement      bool
	pendingReplacementSince float64
	workerLastHeartbeat     any
	workerRestarts          float64
	workerMetrics           *Obj
	reports                 []probeReportEntry
	catalogReady            bool
	shuttingDown            bool
	hasBeenReady            bool
}

func probeRoute(pathname string) string {
	p := strings.TrimSuffix(strings.ToLower(pathname), "/")
	switch p {
	case "/api/health", "/health":
		return "health"
	case "/api/ready", "/ready":
		return "ready"
	default:
		return ""
	}
}

// publishProbeSnapshot captures an immutable probeSnapshot and stores it
// atomically. Caller must hold s.w.mu.
func (s *Server) publishProbeSnapshot() {
	snap := &probeSnapshot{
		publishedAt:        float64(nowMs()),
		heartbeatTimeoutMs: defaultProbeHeartbeatTimeoutMs,
		shuttingDown:       s.shuttingDown,
	}
	if s.bridge != nil {
		snap.workerHealthy = s.bridge.isHealthy
		snap.workerRunning = s.bridge.isRunning()
		snap.workerWedged = s.bridge.wedged
		snap.pendingReplacement = s.bridge.pendingReplacement
		snap.pendingReplacementSince = s.bridge.pendingReplacementSince
		snap.workerLastHeartbeat = s.bridge.lastHeartbeat
		snap.workerRestarts = s.bridge.restarts
		if isFinite(s.bridge.pingTimeout) && s.bridge.pingTimeout > 0 {
			snap.heartbeatTimeoutMs = s.bridge.pingTimeout
		}
		if s.bridge.workerMetrics != nil {
			if cloned, ok := passJSON(s.bridge.workerMetrics).(*Obj); ok {
				snap.workerMetrics = cloned
			}
		}
	}
	if s.reports != nil {
		entries := make([]probeReportEntry, 0, len(s.reports.supportedHours))
		for _, h := range s.reports.supportedHours {
			e := s.reports.cached[itoa(h)]
			pe := probeReportEntry{hours: h}
			if e != nil && e.hasMetaTs {
				pe.metaTs = e.metaTs
				pe.hasMetaTs = true
			}
			entries = append(entries, pe)
		}
		snap.reports = entries
	}
	if s.registry != nil {
		snap.catalogReady = len(s.registry.getAllLines()) > 0
	}
	if snap.catalogReady && snap.workerHealthy && snap.workerRunning && !snap.shuttingDown {
		s.hasBeenReady = true
	}
	snap.hasBeenReady = s.hasBeenReady
	s.probeSnap.Store(snap)
}

func (snap *probeSnapshot) stalenessCeilingMs() float64 {
	timeout := snap.heartbeatTimeoutMs
	if !isFinite(timeout) || timeout <= 0 {
		timeout = defaultProbeHeartbeatTimeoutMs
	}
	return timeout * 2
}

func (snap *probeSnapshot) isWedged(now float64) bool {
	if snap == nil {
		return false
	}
	if snap.workerWedged || (snap.pendingReplacement && snap.pendingReplacementSince > 0 && now-snap.pendingReplacementSince > 3*60*1000) {
		return true
	}
	if snap.shuttingDown {
		return false
	}
	hb, hasHeartbeat := snap.workerLastHeartbeat.(float64)
	hasHeartbeat = hasHeartbeat && isFinite(hb) && hb > 0
	if !snap.hasBeenReady && !hasHeartbeat {
		return false
	}
	ceiling := snap.stalenessCeilingMs()
	if hasHeartbeat && now-hb > ceiling {
		return true
	}
	if isFinite(snap.publishedAt) && snap.publishedAt > 0 && now-snap.publishedAt > ceiling {
		return true
	}
	return false
}

func (snap *probeSnapshot) reportFreshness(now float64) ([]any, bool) {
	if snap == nil || len(snap.reports) == 0 {
		return []any{}, true
	}
	out := make([]any, 0, len(snap.reports))
	allFresh := true
	for _, r := range snap.reports {
		var ts, age any = nil, nil
		fresh := false
		if r.hasMetaTs {
			ts = r.metaTs
			age = maxF(0, now-r.metaTs)
			fresh = now-r.metaTs < reportDefaultTTLMs
		}
		if !fresh {
			allFresh = false
		}
		out = append(out, O(
			"hours", float64(r.hours),
			"generatedTimestamp", ts,
			"ageMs", age,
			"fresh", fresh,
		))
	}
	return out, allFresh
}

func (s *Server) serveProbe(kind string, res *xres) {
	snap := s.probeSnap.Load()
	if snap == nil {
		snap = &probeSnapshot{}
	}
	res.h.Set("Cache-Control", "no-store")
	nowI := nowMs()
	now := float64(nowI)
	reports, allFresh := snap.reportFreshness(now)
	wedged := snap.isWedged(now)

	if kind == "ready" {
		worker := O(
			"isHealthy", snap.workerHealthy && !wedged,
			"isRunning", snap.workerRunning,
			"isWedged", wedged,
			"metrics", snap.workerMetrics,
		)
		status := serviceStatus(worker, reports, snap.catalogReady, snap.shuttingDown, snap.hasBeenReady, now)
		if truthy(status.Get("ready")) {
			res.status = 200
		} else {
			res.status = 503
		}
		res.json(status)
		return
	}

	v := getScheduleValidity()
	var dataReady any = snap.workerHealthy
	if truthy(dataReady) {
		dataReady = allFresh
	}
	statusStr := "ok"
	if wedged {
		res.status = 503
		statusStr = "unhealthy"
	}
	res.json(O(
		"status", statusStr,
		"uptime", time.Since(processStart).Seconds(),
		"timestamp", now,
		"agency", "Mataró Bus Urbà",
		"worker", O(
			"healthy", snap.workerHealthy,
			"running", snap.workerRunning,
			"lastHeartbeat", snap.workerLastHeartbeat,
			"heartbeatAgeMs", heartbeatAge(now, snap.workerLastHeartbeat),
			"restarts", snap.workerRestarts,
		),
		"reports", reports,
		"schedule", O(
			"season", v.Get("season"),
			"seasonSource", v.Get("seasonSource"),
			"seasonKnown", v.Get("seasonKnown"),
			"seasonsAvailable", v.Get("seasonsAvailable"),
			"usingSeasonsFile", v.Get("usingSeasonsFile"),
			"validUntil", v.Get("validUntil"),
			"expired", v.Get("expired"),
			"source", v.Get("source"),
			"drift", or(field(snap.workerMetrics, "scheduleDrift"), nil),
			"holidaysKnownForYear", isHolidayKnown(nowI),
			"holidayCoverage", getHolidayCoverage(nowI),
			"seasonOutlook", getSeasonOutlook(nowI),
		),
		"dataReady", dataReady,
	))
}

// ---------------------------------------------------------------- handlers

func (s *Server) hReady(q *xreq, res *xres) error {
	s.serveProbe("ready", res)
	return nil
}

func heartbeatAge(now float64, hb any) any {
	if f, ok := hb.(float64); ok && isFinite(f) {
		return math.Max(0, now-f)
	}
	return nil
}

func (s *Server) hHealth(q *xreq, res *xres) error {
	s.serveProbe("health", res)
	return nil
}

func (s *Server) hDataHealth(q *xreq, res *xres) error {
	res.h.Set("Cache-Control", "no-store")
	nowI := nowMs()
	now := float64(nowI)
	worker := s.bridge.getStatus()
	metrics := worker.Get("metrics")
	circuit := or(field(metrics, "upstream"), nil)
	canary := or(field(metrics, "upstreamCanary"), nil)
	anomaly := or(field(metrics, "fleetAnomaly"), nil)
	drift := or(field(metrics, "scheduleDrift"), nil)
	reports := s.reports.getFreshnessStatus()
	validity := getScheduleValidity()
	outlook := getSeasonOutlook(nowI)
	holidaysKnown := isHolidayKnown(nowI)
	holidayCoverage := getHolidayCoverage(nowI)

	ids := mataroAgency.LineIDs
	chans := make([]chan *fleetSummaryResult, len(ids))
	deadline := time.Now().Add(3 * time.Second)
	for i, id := range ids {
		ch := make(chan *fleetSummaryResult, 1)
		chans[i] = ch
		id := id
		s.w.spawn(func() {
			var sum *fleetSummaryResult
			_ = tryJS(func() { sum = s.w.tracker.getFleetSummary(id, "both", nil) })
			ch <- sum
		})
	}
	summaries := make([]*fleetSummaryResult, len(ids))
	s.w.await(func() {
		for i, ch := range chans {
			t := time.NewTimer(time.Until(deadline))
			select {
			case sum := <-ch:
				summaries[i] = sum
			case <-t.C:
			}
			t.Stop()
		}
	})

	linesFleet := []any{}
	var totalLive, totalEst, totalDead, totalSched, totalSchedBuses float64
	complete := true
	for i, id := range ids {
		var fs any = Undefined
		if summaries[i] != nil && summaries[i].fleetStatus != nil {
			fs = summaries[i].fleetStatus
		}
		if !truthy(fs) {
			complete = false
			linesFleet = append(linesFleet, O("lineId", id, "lineCode", "L"+id, "available", false))
			continue
		}
		live := numberOr0(field(fs, "liveGpsVehicles"))
		est := numberOr0(field(fs, "estimatedVehicles"))
		dead := numberOr0(field(fs, "deadReckonedVehicles"))
		sched := numberOr0(field(fs, "scheduledVehicles"))
		schedBuses := sched
		if n := jsNumber(field(fs, "scheduledBuses")); isFinite(n) {
			schedBuses = n
		}
		notDrawn := or(field(fs, "notDrawn"), O())
		totalLive += live
		totalEst += est
		totalDead += dead
		totalSched += sched
		totalSchedBuses += schedBuses
		linesFleet = append(linesFleet, O("lineId", id, "lineCode", "L"+id, "available", true,
			"liveGpsVehicles", live, "estimatedVehicles", est, "deadReckonedVehicles", dead,
			"scheduledVehicles", sched, "scheduledBuses", schedBuses, "notDrawn", notDrawn))
	}

	var canaryOut any = nil
	if truthy(canary) {
		canaryOut = O("ok", truthy(field(canary, "ok")), "error", or(field(canary, "error"), nil),
			"checkedAt", or(field(canary, "checkedAt"), nil))
	}
	var lastErrorAt any = nil
	if truthy(field(circuit, "lastError")) {
		lastErrorAt = or(field(circuit, "lastFailureAt"), nil)
	}
	var fleetAnomaly any = nil
	if truthy(metrics) {
		if truthy(anomaly) {
			msg := jsString(anomaly)
			if strictEq(anomaly, "no_vehicles_during_service") {
				msg = "Cap autobús amb GPS mentre l'horari en preveu en servei."
			}
			fleetAnomaly = O("detected", true, "code", jsString(anomaly), "message", msg)
		} else {
			fleetAnomaly = O("detected", false, "code", nil, "message", nil)
		}
	}
	var season any = nil
	if truthy(validity.Get("season")) {
		season = O("season", validity.Get("season"), "seasonKnown", validity.Get("seasonKnown"),
			"seasonSource", validity.Get("seasonSource"))
	}
	gtfsFeeds := s.getGtfsFeedHealth(reqContext(q), time.UnixMilli(nowI))
	res.json(O(
		"success", true,
		"timestamp", now,
		"upstreamCanary", canaryOut,
		"lastError", or(field(circuit, "lastError"), nil),
		"upstreamKnown", truthy(circuit),
		"lastErrorAt", lastErrorAt,
		"circuitOpen", truthy(field(circuit, "circuitOpen")),
		"fleetAnomaly", fleetAnomaly,
		"fleet", O("totalLiveGps", totalLive, "totalEstimated", totalEst, "totalDeadReckoned", totalDead,
			"totalScheduled", totalSched, "totalScheduledBuses", totalSchedBuses, "complete", complete,
			"source", "tracker-line-details", "lines", linesFleet),
		"scheduleDrift", drift,
		"season", season,
		"seasonOutlook", outlook,
		"holidaysKnownForYear", holidaysKnown,
		"holidayCoverage", holidayCoverage,
		"reportFreshness", reports,
		"gtfsFeeds", gtfsFeeds,
	))
	return nil
}

func (s *Server) hLines(q *xreq, res *xres) error {
	var lines []any
	if err := tryJS(func() { lines = s.registry.getAllLines() }); err != nil {
		s.sendInternalError(q, res, err, O("count", 0.0, "lines", []any{}))
		return nil
	}
	catKey, _ := railRoutesCatalogKey(lineOperators())
	key := fmt.Sprintf("m:%d|%s", len(lines), catKey)
	linesCache.serve(s, q, res, key, linesCacheTTL, 60, func() []byte {
		out := make([]any, 0, len(lines))
		for _, x := range lines {
			if l, ok := x.(*Obj); ok {
				out = append(out, catalogLine(l))
			}
		}
		ops := catalogOperators(lines)
		if railLines, railOps := railCatalog(); len(railOps) > 0 {
			out = append(out, railLines...)
			ops = append(ops, railOps...)
		}
		return toJSON(O("success", true, "count", float64(len(out)), "lines", out, "operators", ops))
	})
	return nil
}

func (s *Server) hSearchStops(q *xreq, res *xres) error {
	setNoStorePrivacyHeaders(res)
	qs, _ := qv(q, "q").(string)
	if jsTrim(qs) == "" {
		res.json(O("success", true, "query", "", "results", []any{}, "stops", []any{}, "streets", []any{}))
		return nil
	}
	if !streetGeocoder.hasCatalog() && s.w.tracker.allStopsMap != nil {
		streetGeocoder.setStopsCatalog(s.allStops())
	}
	mataroResults := s.registry.searchStopsAndLines(qs, 25)
	var mataroLines, mataroStops []any
	for _, x := range mataroResults {
		if r, ok := x.(*Obj); ok && r != nil && strictEq(r.Get("type"), "line") {
			mataroLines = append(mataroLines, x)
		} else {
			mataroStops = append(mataroStops, x)
		}
	}
	// Openable lines and stops across all Catalonia operators (Rodalies, FGC,
	// Moventis, AMB, TMB, TRAM, Sagalés, Girona). Lines first, then stops.
	catLines := searchCatalogLines(qs, 15)
	catStops := searchCatalogStops(qs, 20)
	results := make([]any, 0, len(mataroLines)+len(catLines)+len(mataroStops)+len(catStops))
	results = append(results, mataroLines...)
	results = append(results, catLines...)
	results = append(results, mataroStops...)
	results = append(results, catStops...)
	stops := []any{}
	seenStopKey := map[string]bool{}
	for _, x := range results {
		r, _ := x.(*Obj)
		if r == nil || !strictEq(r.Get("type"), "stop") {
			continue
		}
		sid := jsString(or(r.Get("stopId"), r.Get("code")))
		ag := jsString(or(r.Get("agencyId"), "mataro"))
		dedupKey := ag + "\x00" + sid
		if sid != "" && seenStopKey[dedupKey] {
			continue
		}
		if sid != "" {
			seenStopKey[dedupKey] = true
		}
		stops = append(stops, O(
			"id", sid,
			"name", r.Get("stopName"),
			"code", or(r.Get("code"), r.Get("stopId")),
			"zone", or(r.Get("zone"), "Mataró Urbà"),
			"directionText", or(r.Get("directionText"), ""),
			"destinations", or(r.Get("destinations"), []any{}),
			"lineCode", r.Get("lineCode"),
			"lineId", r.Get("lineId"),
			"agencyId", ag,
			"mode", or(r.Get("mode"), "bus"),
			"lines", or(r.Get("lines"), []any{}),
			"lat", r.Get("lat"),
			"lon", r.Get("lon"),
		))
	}
	streets := []any{}
	trimmed := jsTrim(qs)
	if utf16Count(trimmed) >= 3 {
		geoQ := truncateGeocodeQuery(trimmed)
		if found, err := s.searchStreets(geoQ, 4); err == nil {
			streets = objsAny(found)
		}
		// Supplement with Catalonia-wide geocoding when Mataró local streets
		// return few/no hits so /plan autocomplete works across all of Catalonia.
		if len(streets) < 2 {
			var awaitFn func(func())
			if s.w != nil {
				awaitFn = s.w.await
			}
			ctx, cancel := context.WithTimeout(q.r.Context(), 3*time.Second)
			catHits := s.geocodeCataloniaWithAwait(ctx, geoQ, 4, awaitFn)
			cancel()
			for _, h := range catHits {
				if h.Type == "stop" {
					continue
				}
				streets = append(streets, O(
					"name", h.Name,
					"subtitle", h.Subtitle,
					"cityName", h.Subtitle,
					"lat", h.Lat,
					"lon", h.Lon,
				))
				if len(streets) >= 4 {
					break
				}
			}
		}
	}
	res.json(O("success", true, "query", qs, "results", results, "stops", stops, "streets", streets))
	return nil
}

// hNetworkVehicles serves the landing network map's buses for every trackable
// line in one response: each line's activeBuses exactly as
// /api/line/:id?direction=both builds them (getLineDetails, mapStandardize),
// without the geometry, stops and departures, which the map loads once.
const netVehiclesCacheTTL = 5 * time.Second

type netVehiclesSnapshot struct {
	at      time.Time
	raw     []byte
	gz      []byte
	etagRaw string
	etagGz  string
}

type netVehiclesFlight struct {
	done chan struct{}
	snap *netVehiclesSnapshot
	err  error
}

func (s *Server) hNetworkVehicles(q *xreq, res *xres) error {
	if snap := s.netVehiclesSnap; snap != nil && time.Since(snap.at) < netVehiclesCacheTTL {
		sendPrecompressedJSONWithETag(q, res, snap.raw, snap.gz, snap.etagRaw, snap.etagGz, 5)
		return nil
	}

	if f := s.netVehiclesFlight; f != nil {
		s.w.await(func() { <-f.done })
		if f.err != nil {
			s.handleRouteError(q, res, f.err)
			return nil
		}
		if f.snap != nil {
			sendPrecompressedJSONWithETag(q, res, f.snap.raw, f.snap.gz, f.snap.etagRaw, f.snap.etagGz, 5)
			return nil
		}
	}

	f := &netVehiclesFlight{done: make(chan struct{})}
	s.netVehiclesFlight = f
	defer func() {
		if s.netVehiclesFlight == f {
			s.netVehiclesFlight = nil
		}
		close(f.done)
	}()

	type lineTarget struct {
		id   string
		code any
		res  *lineResolution
	}
	var targets []lineTarget
	resolveErr := tryJS(func() {
		for _, x := range s.registry.getAllLines() {
			l, _ := x.(*Obj)
			if l == nil {
				continue
			}
			id := jsString(l.Get("id"))
			r, rerr := s.registry.getTrackerForLine(id)
			if rerr != nil || r == nil || r.Tracker == nil {
				continue
			}
			targets = append(targets, lineTarget{
				id:   id,
				code: or(l.Get("code"), id),
				res:  r,
			})
		}
	})
	if resolveErr != nil {
		f.err = resolveErr
		s.handleRouteError(q, res, resolveErr)
		return nil
	}

	slots := make([]any, len(targets))
	slotErrs := make([]error, len(targets))
	if len(targets) > 0 {
		var wg sync.WaitGroup
		wg.Add(len(targets))
		for i, target := range targets {
			i, target := i, target
			s.w.spawn(func() {
				defer wg.Done()
				slotErrs[i] = tryJS(func() {
					buses := []any{}
					if summary := target.res.Tracker.getFleetSummary(target.res.LineID, "both", nil); summary != nil && summary.activeBuses != nil {
						buses = mapStandardize(summary.activeBuses)
					}
					slots[i] = O("id", target.id, "code", target.code, "activeBuses", buses)
				})
			})
		}
		s.w.await(func() {
			wg.Wait()
		})
	}

	for _, serr := range slotErrs {
		if serr != nil {
			f.err = serr
			s.handleRouteError(q, res, serr)
			return nil
		}
	}

	body := O("success", true, "timestamp", float64(nowMs()), "lines", slots)
	var raw, gz []byte
	var eRaw, eGz string
	s.w.await(func() {
		raw = toJSON(body)
		gz = gzipBytes(raw)
		eRaw = weakETagBytes(raw)
		eGz = weakETagBytes(gz)
	})

	snap := &netVehiclesSnapshot{
		at:      time.Now(),
		raw:     raw,
		gz:      gz,
		etagRaw: eRaw,
		etagGz:  eGz,
	}
	s.netVehiclesSnap = snap
	f.snap = snap
	sendPrecompressedJSONWithETag(q, res, snap.raw, snap.gz, snap.etagRaw, snap.etagGz, 5)
	return nil
}

func (s *Server) withResolvedLine(
	q *xreq,
	res *xres,
	railKind string,
	onErr func(*xreq, *xres, error),
	fn func(r *lineResolution, lineID, target, direction any),
) error {
	if s.hRailLine(q, res, railKind) {
		return nil
	}
	lineID := q.params.Get("lineId")
	direction := or(qv(q, "direction"), "0")
	err := tryJS(func() {
		r := s.resolveTrackerOr404(res, lineID)
		if r == nil {
			return
		}
		target := any(r.LineID)
		if r.LineID == "" {
			target = lineID
		}
		fn(r, lineID, target, direction)
	})
	if err != nil {
		if onErr != nil {
			onErr(q, res, err)
		} else {
			s.handleRouteError(q, res, err)
		}
	}
	return nil
}

func (s *Server) hLine(q *xreq, res *xres) error {
	return s.withResolvedLine(q, res, "line", nil, func(r *lineResolution, _, target, direction any) {
		data := r.Tracker.getLineDetails(target, direction, nil)
		if data != nil {
			if arr, ok := data.Get("activeBuses").([]any); ok {
				data.Set("activeBuses", mapStandardize(arr))
			}
			if qv(q, "lite") == "1" {
				// Slim payload for the landing network map: geometry + live buses only.
				data = O(
					"id", data.Get("id"),
					"code", data.Get("code"),
					"name", data.Get("name"),
					"color", data.Get("color"),
					"coords", data.Get("coords"),
					"secondaryCoords", data.Get("secondaryCoords"),
					"activeBuses", data.Get("activeBuses"),
				)
			} else {
				data.Set("delayStats", s.w.fr.getLineStats(or(data.Get("code"), target), target))
			}
		}
		res.json(O("success", true, "data", data))
	})
}

func (s *Server) hLineTargetEta(q *xreq, res *xres) error {
	return s.withResolvedLine(q, res, "eta", nil, func(r *lineResolution, _, target, direction any) {
		stopID := or(qv(q, "stopId"), nil)
		data := r.Tracker.getTargetStopETA(target, stopID, direction, nil)
		var d any = data
		if data == nil {
			d = nil
		}
		res.json(O("success", true, "data", s.harmonizeTargetEta(d, direction)))
	})
}

func (s *Server) hLineVehicles(q *xreq, res *xres) error {
	onErr := func(q *xreq, res *xres, err error) {
		s.sendInternalError(q, res, err, O("totalVehicles", 0.0, "vehicles", []any{}))
	}
	return s.withResolvedLine(q, res, "vehicles", onErr, func(r *lineResolution, lineID, target, direction any) {
		code := r.CleanCode
		if code == "" {
			code = jsString(target)
		}
		vehicles := s.w.fr.getLineVehicles(code)
		var details *Obj
		if len(vehicles) == 0 {
			details = r.Tracker.getLineDetails(target, direction, nil)
			list, _ := field(details, "activeBuses").([]any)
			vehicles = mapStandardize(list)
		} else {
			wanted := jsString(direction)
			kept := []any{}
			for _, x := range mapStandardize(vehicles) {
				v, ok := x.(*Obj)
				if !ok || v == nil {
					continue
				}
				d := v.Get("direction")
				if isNullish(d) || jsString(d) == wanted {
					kept = append(kept, v)
				}
			}
			vehicles = kept
		}
		var codeOut any = r.CleanCode
		if c := field(details, "code"); truthy(c) {
			codeOut = c
		} else if r.CleanCode == "" {
			codeOut = jsString(lineID)
		}
		var agency any = "Mataró Bus"
		if a := field(details, "agency"); truthy(a) {
			agency = a
		} else if r.Agency != "" {
			agency = r.Agency
		}
		res.json(O(
			"success", true,
			"lineId", lineID,
			"code", codeOut,
			"name", or(field(details, "name"), nil),
			"agency", agency,
			"direction", jsString(direction),
			"totalVehicles", float64(len(vehicles)),
			"vehicles", vehicles,
			"lastUpdated", isoString(nowMs()),
		))
	})
}

func (s *Server) hLineStopDepartures(q *xreq, res *xres) error {
	return s.withResolvedLine(q, res, "departures", nil, func(r *lineResolution, _, target, direction any) {
		stopID := q.params.Get("stopId")
		data := r.Tracker.getStopDepartures(stopID, target, direction, nil)
		var d any = data
		if data == nil {
			d = nil
		}
		res.json(O("success", true, "data", s.harmonizeDeparturesEnvelope(d, target)))
	})
}

func (s *Server) hMataroLine(q *xreq, res *xres) error {
	lineID := q.params.Get("lineId")
	direction := "0"
	if strictEq(qv(q, "direction"), "both") {
		direction = "both"
	} else if strictEq(qv(q, "direction"), "1") {
		direction = "1"
	}
	err := tryJS(func() {
		res.json(O("success", true, "data", s.w.tracker.getLineDetails(lineID, direction, nil)))
	})
	if err != nil {
		s.handleRouteError(q, res, err)
	}
	return nil
}

func (s *Server) hMataroTargetEta(q *xreq, res *xres) error {
	lineID := or(qv(q, "lineId"), "1")
	stopID := or(qv(q, "stopId"), nil)
	direction := "0"
	if strictEq(qv(q, "direction"), "1") {
		direction = "1"
	}
	err := tryJS(func() {
		res.json(O("success", true, "data", s.w.tracker.getTargetStopETA(lineID, stopID, direction, nil)))
	})
	if err != nil {
		s.handleRouteError(q, res, err)
	}
	return nil
}

func (s *Server) hMataroStopDepartures(q *xreq, res *xres) error {
	stopID := q.params.Get("stopId")
	lineID := or(qv(q, "lineId"), "")
	err := tryJS(func() {
		res.json(O("success", true, "data", s.w.tracker.getStopDepartures(stopID, lineID, Undefined, nil)))
	})
	if err != nil {
		s.handleRouteError(q, res, err)
	}
	return nil
}

func parseBatchStopIDs(raw any) []string {
	var parts []string
	switch v := raw.(type) {
	case string:
		parts = strings.Split(v, ",")
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				parts = append(parts, strings.Split(s, ",")...)
			}
		}
	default:
		return nil
	}
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		id := strings.TrimSpace(p)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (s *Server) hMataroStopsDepartures(q *xreq, res *xres) error {
	stopIDs := parseBatchStopIDs(qv(q, "stopIds"))
	if len(stopIDs) == 0 {
		res.status = 400
		res.json(O("success", false, "error", `Query parameter "stopIds" must include at least one stop ID.`))
		return nil
	}
	if len(stopIDs) > maxBatchStopDepartures {
		res.status = 400
		res.json(O("success", false, "error", `Query parameter "stopIds" cannot exceed 50 unique stop IDs.`))
		return nil
	}
	lineID := or(qv(q, "lineId"), "")
	err := tryJS(func() {
		res.json(O("success", true, "data", s.w.tracker.getMultiStopDepartures(stopIDs, lineID, nil)))
	})
	if err != nil {
		s.handleRouteError(q, res, err)
	}
	return nil
}

func (s *Server) hNearby(q *xreq, res *xres) error {
	setNoStorePrivacyHeaders(res)
	lat := qv(q, "lat")
	lon := qv(q, "lon")
	radius := math.Max(100, math.Min(10000, parseIntOr(qv(q, "radius"), 800)))
	limit := math.Max(1, math.Min(parseIntOr(qv(q, "limit"), 12), 50))
	includeDepartures := !strictEq(qv(q, "departures"), "false")
	if !truthy(lat) || !truthy(lon) {
		res.status = 400
		res.json(O("success", false, "error", `Query parameters "lat" and "lon" are required.`))
		return nil
	}
	err := tryJS(func() {
		userLat := parseFloatJS(lat)
		userLon := parseFloatJS(lon)
		if !isFinite(userLat) || !isFinite(userLon) || userLat < -90 || userLat > 90 || userLon < -180 || userLon > 180 {
			res.status = 400
			res.json(O("success", false, "error", `Query parameters "lat" and "lon" must be valid coordinates.`))
			return
		}
		var mataroStops []any
		if includeDepartures {
			mataroStops = s.w.tracker.getNearbyStopsWithDepartures(lat, lon, radius, limit)
		} else {
			mataroStops = s.w.tracker.getNearbyStops(lat, lon, radius, limit)
		}
		merged := make([]*Obj, 0, len(mataroStops)+int(limit))
		for _, raw := range mataroStops {
			if o, _ := raw.(*Obj); o != nil {
				if !truthy(o.Get("agency")) {
					o.Set("agency", "Mataró Bus")
					o.Set("agencyId", "mataro")
					o.Set("mode", "bus")
				}
				merged = append(merged, o)
			}
		}
		catStops := nearbyCatalogStops(userLat, userLon, radius, int(limit))
		merged = append(merged, catStops...)
		sort.SliceStable(merged, func(i, j int) bool {
			return merged[i].Num("distanceMeters") < merged[j].Num("distanceMeters")
		})
		if len(merged) > int(limit) {
			merged = merged[:int(limit)]
		}
		stops := make([]any, len(merged))
		for i, o := range merged {
			stops[i] = o
		}
		res.json(O(
			"success", true,
			"coords", O("lat", userLat, "lon", userLon),
			"radiusMeters", radius,
			"count", float64(len(stops)),
			"stops", stops,
		))
	})
	if err != nil {
		s.sendInternalError(q, res, err, O("count", 0.0, "stops", []any{}))
	}
	return nil
}

// resolveStopName matches an accent-free stop name to the catalog's.
func (s *Server) resolveStopName(query string) string {
	target := jsLower(normalizeStopName(query))
	if target == "" || s.w.tracker.allStopsMap == nil {
		return ""
	}
	for _, stop := range s.allStops() {
		name := jsString(stop.Get("name"))
		if jsLower(normalizeStopName(name)) == target {
			return name
		}
	}
	return ""
}

func (s *Server) geocodeEndpoint(baseCtx context.Context, v any) any {
	str, ok := v.(string)
	if !ok || reAllDigits.MatchString(str) {
		return v
	}
	if canonical := s.resolveStopName(str); canonical != "" {
		return canonical
	}
	geoQ := truncateGeocodeQuery(jsTrim(str))
	found, err := s.searchStreets(geoQ, 1)
	if err == nil && len(found) > 0 {
		return O("lat", found[0].Get("lat"), "lon", found[0].Get("lon"), "name", or(found[0].Get("name"), str))
	}
	// Catalonia-wide fallback: resolve addresses & POIs outside Mataró.
	var awaitFn func(func())
	if s.w != nil {
		awaitFn = s.w.await
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 4*time.Second)
	catHits := s.geocodeCataloniaWithAwait(ctx, geoQ, 1, awaitFn)
	cancel()
	if len(catHits) > 0 && (catHits[0].Lat != 0 || catHits[0].Lon != 0) {
		return O("lat", catHits[0].Lat, "lon", catHits[0].Lon, "name", catHits[0].Name)
	}
	return v
}

func (s *Server) hPlan(q *xreq, res *xres) error {
	setNoStorePrivacyHeaders(res)
	numeric := func(name string, min, max float64) bool {
		v := qv(q, name)
		if isUndef(v) {
			return true
		}
		str, ok := v.(string)
		if !ok || jsTrim(str) == "" {
			return false
		}
		n := stringToNumber(str)
		return isFinite(n) && n >= min && n <= max
	}
	preference := or(qv(q, "preference"), "fastest")
	validPref := strictEq(preference, "fastest") || strictEq(preference, "least_walking") || strictEq(preference, "direct_only")
	if !validPref || !numeric("walkingSpeed", 30, 120) || !numeric("maxWalkingDistance", 50, 5000) ||
		!numeric("fromLat", -90, 90) || !numeric("toLat", -90, 90) || !numeric("fromLon", -180, 180) || !numeric("toLon", -180, 180) ||
		isUndef(qv(q, "fromLat")) != isUndef(qv(q, "fromLon")) || isUndef(qv(q, "toLat")) != isUndef(qv(q, "toLon")) {
		res.status = 400
		res.json(O("success", false, "error", "Paràmetres del trajecte no vàlids."))
		return nil
	}
	if _, err := requestedInstant(or(qv(q, "departureDate"), qv(q, "date")), or(qv(q, "departureTime"), qv(q, "time")), float64(nowMs())); err != nil {
		res.status = 400
		res.json(O("success", false, "error", err.Error()))
		return nil
	}
	from := qv(q, "from")
	to := qv(q, "to")
	if !truthy(from) || !truthy(to) {
		res.status = 400
		res.json(O("success", false, "error", `Query parameters "from" and "to" are required.`))
		return nil
	}
	origin := from
	destination := to
	if truthy(qv(q, "fromLat")) && truthy(qv(q, "fromLon")) {
		origin = O("lat", parseFloatJS(qv(q, "fromLat")), "lon", parseFloatJS(qv(q, "fromLon")), "name", or(qv(q, "fromName"), from))
	}
	if truthy(qv(q, "toLat")) && truthy(qv(q, "toLon")) {
		destination = O("lat", parseFloatJS(qv(q, "toLat")), "lon", parseFloatJS(qv(q, "toLon")), "name", or(qv(q, "toName"), to))
	}
	_, explicitFrom := origin.(*Obj)
	_, explicitTo := destination.(*Obj)
	reqCtx := context.Background()
	if q != nil && q.r != nil {
		reqCtx = q.r.Context()
	}
	var geoWG sync.WaitGroup
	geoWG.Add(2)
	s.w.spawn(func() {
		defer geoWG.Done()
		origin = s.geocodeEndpoint(reqCtx, origin)
	})
	s.w.spawn(func() {
		defer geoWG.Done()
		destination = s.geocodeEndpoint(reqCtx, destination)
	})
	s.w.await(geoWG.Wait)
	// If either end is a Mataró urban bus stop name without coordinates, attach its
	// coordinates for the Catalonia-wide multimodal planner so trips from a Mataró
	// stop (e.g. "Caminet") to anywhere in Catalonia find nearby Rodalies/interurban hubs.
	railOrigin, railDest := origin, destination
	if s.router != nil {
		attachMataroCoords := func(v any) any {
			if _, ok := v.(*Obj); ok {
				return v
			}
			if !s.router.isBuilt {
				s.router.buildGraph()
			}
			if cands, cerr := s.router.resolveStopCandidates(v); cerr == nil && len(cands) > 0 && cands[0].obj != nil {
				lat, lon := stopLat(cands[0].obj), stopLon(cands[0].obj)
				if isFinite(lat) && isFinite(lon) && (lat != 0 || lon != 0) {
					return O("lat", lat, "lon", lon, "name", or(cands[0].obj.Get("name"), v))
				}
			}
			return v
		}
		railOrigin = attachMataroCoords(railOrigin)
		railDest = attachMataroCoords(railDest)
	}
	// Train & Catalonia interurban journeys, merged with the Mataró bus planner's below.
	departMs, _ := requestedInstant(or(qv(q, "departureDate"), qv(q, "date")), or(qv(q, "departureTime"), qv(q, "time")), float64(nowMs()))
	label := func(v any, nameKey string, raw any) any {
		if o, ok := v.(*Obj); ok && truthy(o.Get("name")) {
			return o.Get("name")
		}
		return or(qv(q, nameKey), raw)
	}
	var (
		railItins     []any
		railEndsFound bool
		plan          *Obj
		busErr        error
		planWG        sync.WaitGroup
	)
	planWG.Add(2)
	s.w.spawn(func() {
		defer planWG.Done()
		railItins, railEndsFound = s.railPlanFor(reqCtx, from, to, railOrigin, railDest, explicitFrom, explicitTo, departMs, qv(q, "walkingSpeed"), qv(q, "maxWalkingDistance"), preference)
	})
	s.w.spawn(func() {
		defer planWG.Done()
		busErr = tryJS(func() {
			p, perr := s.router.planJourney(s.w, origin, destination, planOptions{
				ctx:            reqCtx,
				originName:     label(origin, "fromName", from),
				destName:       label(destination, "toName", to),
				preference:     or(qv(q, "preference"), "fastest"),
				walkingSpeed:   qv(q, "walkingSpeed"),
				maxWalkingDist: qv(q, "maxWalkingDistance"),
				departureTime:  or(or(qv(q, "departureTime"), qv(q, "time")), nil),
				departureDate:  or(or(qv(q, "departureDate"), qv(q, "date")), nil),
				avisos:         s.w.tracker.avisosList(),
			})
			if perr != nil {
				panic(perr)
			}
			plan = p
		})
	})
	s.w.await(planWG.Wait)

	err := busErr
	if err == nil {
		err = tryJS(func() {
			mergeRailItineraries(plan, railItins, jsString(or(qv(q, "preference"), "fastest")))
			if !truthy(plan.Get("success")) && railEndsFound {
				plan.Set("success", true)
				plan.Delete("error")
				plan.Set("itineraries", []any{})
			}
			res.json(plan)
		})
	}
	if err != nil {
		var jp *jsPanic
		if errors.As(err, &jp) {
			if e, ok := jp.v.(error); ok {
				err = e
			}
		}
		s.sendInternalError(q, res, err, O("success", false, "itineraries", []any{}))
	}
	return nil
}

func (s *Server) hTraffic(q *xreq, res *xres) error {
	lineID := q.params.Get("lineId")
	direction := or(qv(q, "direction"), "0")
	err := tryJS(func() {
		traffic := s.w.tracker.getLineCongestion(lineID, direction)
		res.json(O("success", true).Spread(traffic))
	})
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "segments", []any{}))
	}
	return nil
}

func (s *Server) hDisruptions(q *xreq, res *xres) error {
	err := tryJS(func() {
		d := s.w.tracker.getDisruptions(or(qv(q, "line"), nil))
		if d == nil {
			d = []any{}
		}
		// Dated diversions (mataroevents.go), for the same line filter.
		line := ""
		if lv := qv(q, "line"); truthy(lv) {
			line = s.w.tracker.normalizeLineId(lv)
		}
		d = append(d, calendarNotices(line, nowMs())...)
		if line == "" {
			d = append(d, disruptionAlerts(time.Now())...)
		}
		res.json(O("success", true, "count", float64(len(d)), "disruptions", d))
	})
	if err != nil {
		s.sendInternalError(q, res, err, O("count", 0.0, "disruptions", []any{}))
	}
	return nil
}

func (s *Server) hVehicles(q *xreq, res *xres) error {
	rawLine := jsTrim(qvStr(q, "line"))
	vehicles := s.w.fr.getAllVehicles()
	if rawLine != "" {
		filter := "L" + reLeadingL.ReplaceAllString(rawLine, "")
		kept := []any{}
		for _, x := range vehicles {
			if jsUpper(jsString(or(field(x, "lineCode"), ""))) == filter {
				kept = append(kept, x)
			}
		}
		vehicles = kept
	}
	std := mapStandardize(vehicles)
	res.json(O("success", true, "count", float64(len(std)), "timestamp", float64(nowMs()), "vehicles", std))
	return nil
}

func (s *Server) hFleetLive(q *xreq, res *xres) error {
	vehicles := s.w.fr.getAllVehicles()
	if vehicles == nil {
		vehicles = []any{}
	}
	std := mapStandardize(vehicles)
	metrics := s.bridge.getStatus().Get("metrics")
	res.json(O(
		"success", true,
		"count", float64(len(std)),
		"timestamp", float64(nowMs()),
		"anomaly", or(field(metrics, "fleetAnomaly"), nil),
		"upstreamCanary", or(field(metrics, "upstreamCanary"), nil),
		"vehicles", std,
	))
	return nil
}

func (s *Server) hTrail(q *xreq, res *xres) error {
	vehicleID := q.params.Get("vehicleId")
	var trail any
	var terr error
	perr := tryJS(func() { trail, terr = s.w.fr.getVehicleTrail(vehicleID) })
	if perr != nil {
		terr = perr
	}
	if terr == nil {
		var count any
		switch t := trail.(type) {
		case []any:
			count = float64(len(t))
		case string:
			count = float64(utf16Count(t))
		case *Obj:
			count = t.Get("length")
		case nil, undefinedT:
			terr = &jsPanic{v: "Cannot read properties of null (reading 'length')"}
		default:
			count = Undefined
		}
		if terr == nil {
			res.json(O("success", true, "vehicleId", vehicleID, "pointsCount", count, "trail", trail))
			return nil
		}
	}
	s.handleRouteError(q, res, terr)
	return nil
}

func (s *Server) hLineStats(q *xreq, res *xres) error {
	if s.hRailLine(q, res, "stats") {
		return nil
	}
	lineID := jsString(q.params.Get("lineId"))
	cleanCode := "L" + reLeadingL.ReplaceAllString(lineID, "")
	err := tryJS(func() {
		stats := s.w.fr.getLineStats(cleanCode, lineID)
		res.json(O("success", true, "lineId", lineID, "code", cleanCode, "hoursMonitored", 24.0, "stats", stats))
	})
	if err != nil {
		s.handleRouteError(q, res, err)
	}
	return nil
}

func clampHours(v any, def, max float64) float64 {
	return math.Max(1, math.Min(max, parseIntOr(v, def)))
}

// latestReport is reportCacheService.getLatestReport: nil when missing.
func (s *Server) latestReport(hours float64) any {
	if e := s.reports.getLatestReport(hours); e != nil {
		return e
	}
	return nil
}

func reportTruthy(r any) bool { return r != nil && truthy(r) }

func reportHasSummary(r any) bool {
	if e, ok := r.(*reportEntry); ok {
		return e != nil && e.hasSummary
	}
	sum := field(r, "summary")
	return truthy(sum) && objKeysLen(sum) > 0
}

func reportErrorMsg(r any) string {
	if e, ok := r.(*reportEntry); ok {
		if e == nil {
			return ""
		}
		return e.errorMsg
	}
	if errMsg := field(r, "error"); truthy(errMsg) {
		return jsString(errMsg)
	}
	return ""
}

func (s *Server) hJournalism(q *xreq, res *xres) error {
	hours := clampHours(qv(q, "hours"), 24, 168)
	err := tryJS(func() {
		report := s.latestReport(hours)
		if !reportTruthy(report) || !reportHasSummary(report) {
			allLines := s.registry.getAllLines()
			if r, err := s.singleflightQuery(reqContext(q), "report:"+numToString(hours), "generateReport", O("hours", hours, "allLinesCatalog", allLines), 30000); err == nil {
				report = r
			}
		}
		if !reportTruthy(report) {
			res.status = 503
			res.json(O("success", false, "error", "Report is warming up, retry shortly."))
			return
		}
		if errMsg := reportErrorMsg(report); errMsg != "" {
			s.sendInternalError(q, res, errors.New(errMsg), nil)
			return
		}
		if entry, ok := report.(*reportEntry); ok && entry != nil && (len(entry.respGz) > 0 || len(entry.respRaw) > 0) {
			sendPrecompressedJSONWithETag(q, res, entry.respRaw, entry.respGz, entry.respETagRaw, entry.respETagGz, 30)
			return
		}
		res.h.Set("Cache-Control", "public, max-age=30")
		res.json(O("success", true, "report", report))
	})
	if err != nil {
		s.sendInternalError(q, res, err, nil)
	}
	return nil
}

var reMonth = regexp.MustCompile(`^\d{4}-\d{2}$`)

// The monthly report reads a whole month of stop visits (about 2.4 s on
// the VPS) and changes slowly, so it is cached per month: a result under
// monthlyFreshMs old is served as is (X-Cache: HIT); one under
// monthlyStaleMs is served at once (X-Cache: STALE) while one background
// query replaces it. A failed or empty report, or one that carries an
// error, is never cached.
const (
	monthlyFreshMs = 5 * 60 * 1000
	monthlyStaleMs = 30 * 60 * 1000
)

func isValidYearMonth(m string) bool {
	if !reMonth.MatchString(m) {
		return false
	}
	yr := (int(m[0]-'0')*1000 + int(m[1]-'0')*100 + int(m[2]-'0')*10 + int(m[3]-'0'))
	mo := int(m[5]-'0')*10 + int(m[6]-'0')
	return yr >= 2020 && yr <= 2100 && mo >= 1 && mo <= 12
}

func (s *Server) hMonthly(q *xreq, res *xres) error {
	var month any = nil
	if m, ok := qv(q, "month").(string); ok && isValidYearMonth(m) {
		month = m
	}
	key := getMadridMonthRange(month).MonthStr
	now := float64(nowMs())
	args := func() *Obj { return O("month", month, "allLinesCatalog", s.registry.getAllLines()) }
	if v, ok := s.monthlyCache.Get(key); ok {
		e := v.(*cachedData)
		switch age := now - e.timestamp; {
		case age < monthlyFreshMs:
			res.h.Set("X-Cache", "HIT")
			res.h.Set("Cache-Control", "public, max-age=60")
			res.json(spreadAny(O("success", true), e.data))
			return nil
		case age < monthlyStaleMs:
			s.refreshMu.Lock()
			refreshing := s.monthlyRefresh[key]
			s.monthlyRefresh[key] = true
			s.refreshMu.Unlock()
			if !refreshing {
				a := args()
				s.w.spawn(func() {
					defer func() {
						s.refreshMu.Lock()
						delete(s.monthlyRefresh, key)
						s.refreshMu.Unlock()
					}()
					fresh, err := s.historyQuery(context.Background(), "getMonthlyReport", a, 30000)
					if err == nil && reportTruthy(fresh) && isUndef(field(fresh, "error")) {
						s.storeMonthly(key, fresh, float64(nowMs()))
					}
				})
			}
			res.h.Set("X-Cache", "STALE")
			res.h.Set("Cache-Control", "public, max-age=60")
			res.json(spreadAny(O("success", true), e.data))
			return nil
		}
	}
	report, err := s.singleflightQuery(reqContext(q), "monthly:"+key, "getMonthlyReport", args(), 30000)
	if err != nil {
		s.sendInternalError(q, res, err, nil)
		return nil
	}
	if !reportTruthy(report) {
		res.status = 503
		res.h.Set("Cache-Control", "no-store")
		res.json(O("success", false, "error", "Monthly report service unavailable."))
		return nil
	}
	if truthy(field(report, "error")) {
		res.status = 503
		res.h.Set("X-Cache", "MISS")
		res.h.Set("Cache-Control", "no-store")
		body := spreadAny(O("success", false), report)
		body.Set("success", false)
		res.json(body)
		return nil
	}
	s.storeMonthly(key, report, now)
	res.h.Set("Cache-Control", "public, max-age=60")
	res.h.Set("X-Cache", "MISS")
	res.json(spreadAny(O("success", true), report))
	return nil
}

func (s *Server) storeMonthly(key string, data any, at float64) {
	s.monthlyCache.Set(key, &cachedData{data: data, timestamp: at})
	if s.monthlyCache.Len() > 24 {
		s.monthlyCache.DeleteOldest()
	}
}

func (s *Server) singleflightCsv(ctx context.Context, which string, hours, page float64, raw bool) (any, error) {
	key := csvFlightKey{which: which, hours: hours, page: page, raw: raw}
	return singleflightDo(s, ctx, &s.csvFlights, key, func(_ context.Context) (any, error) {
		if which == "exportCsv" {
			return s.w.fr.exportCsv(hours, page, raw)
		}
		return s.w.fr.exportVisitsCsv(hours, page, raw)
	})
}

func (s *Server) hCsv(q *xreq, res *xres, which, prefix string) error {
	hours := clampHours(qv(q, "hours"), 48, 720)
	page := math.Max(1, math.Min(1000, parseIntOr(qv(q, "page"), 1)))
	raw := strictEq(qv(q, "raw"), "1")
	result, err := s.singleflightCsv(reqContext(q), which, hours, page, raw)
	if err != nil {
		s.sendInternalError(q, res, err, nil)
		return nil
	}
	if errMsg := field(result, "error"); truthy(errMsg) {
		s.sendInternalError(q, res, errors.New(jsString(errMsg)), nil)
		return nil
	}
	var csv any
	if str, ok := result.(string); ok {
		csv = str
	} else {
		csv = or(field(result, "csv"), "")
	}
	total := coalesce(field(result, "total"), 0.0)
	totalPages := coalesce(field(result, "totalPages"), 1.0)
	res.h.Set("Content-Type", "text/csv; charset=utf-8")
	res.h.Set("Content-Disposition", `attachment; filename="`+prefix+numToString(hours)+"h_p"+numToString(page)+`.csv"`)
	res.h.Set("X-Total-Rows", jsString(total))
	res.h.Set("X-Page", numToString(page))
	res.h.Set("X-Pages", jsString(totalPages))
	if str, ok := csv.(string); ok {
		res.send([]byte(str))
	} else {
		res.h.Set("Content-Type", "application/json; charset=utf-8")
		res.json(csv)
	}
	return nil
}

func (s *Server) hRanking(q *xreq, res *xres) error {
	allLines := s.registry.getAllLines()
	err := tryJS(func() {
		report := s.latestReport(24)
		if !reportTruthy(report) {
			if r, err := s.singleflightQuery(reqContext(q), "report:24", "generateReport", O("hours", 24.0, "allLinesCatalog", allLines), 30000); err == nil {
				report = r
			}
		}
		if errMsg := field(report, "error"); truthy(errMsg) {
			s.sendInternalError(q, res, errors.New(jsString(errMsg)), O("ranking", []any{}, "rankingMostDelayed", []any{}, "agencyStats", []any{}, "timeframeHours", 24.0))
			return
		}
		var ranking, agency any = []any{}, []any{}
		if reportTruthy(report) {
			ranking = or(field(report, "rankingMostDelayed"), []any{})
			agency = or(field(report, "agencyStats"), []any{})
		}
		res.h.Set("Cache-Control", "public, max-age=30")
		res.json(O("success", true, "timeframe", "24h", "timeframeHours", 24.0,
			"ranking", ranking, "rankingMostDelayed", ranking, "agencyStats", agency))
	})
	if err != nil {
		s.sendInternalError(q, res, err, O("ranking", []any{}, "rankingMostDelayed", []any{}, "agencyStats", []any{}, "timeframeHours", 24.0))
	}
	return nil
}

func (s *Server) hTermometre(q *xreq, res *xres) error {
	hours := clampHours(qv(q, "hours"), 24, 168)
	allLines := s.registry.getAllLines()
	err := tryJS(func() {
		report := s.latestReport(hours)
		if !reportTruthy(report) {
			if r, err := s.singleflightQuery(reqContext(q), "report:"+numToString(hours), "generateReport", O("hours", hours, "allLinesCatalog", allLines), 30000); err == nil {
				report = r
			}
		}
		var summary any = Undefined
		if reportTruthy(report) {
			summary = field(report, "summary")
		}
		var termometre any = Undefined
		if reportTruthy(report) {
			termometre = field(report, "termometre")
		}
		var term any = termometre
		if !truthy(termometre) {
			// No report (or one without a termòmetre): say so. This used to
			// answer with a made-up scorecard (grade A, 92 %, "Pl. de les
			// Tereses" as the bottleneck) that the API, the share text and the
			// exports passed on as measurements. Same keys as a real
			// termòmetre (historydb_report.go), with nulls and noData.
			term = O(
				"title", "El Termòmetre del Bus ("+numToString(hours)+"h)",
				"timeframeHours", hours,
				"noData", true,
				"noDataReason", "Encara no hi ha cap informe de puntualitat per a aquest període.",
				"grade", nil,
				"punctualityPct", nil,
				"earlyPct", nil,
				"latePct", nil,
				"networkAvgDelay", nil,
				"championLine", nil,
				"worstBottleneck", nil,
				"peakHour", nil,
				"peakHourDelay", nil,
				"totalTripsAnalyzed", 0.0,
				"totalStopVisits", 0.0,
			)
		}
		res.json(O("success", true, "termometre", term, "summary", or(summary, O())))
	})
	if err != nil {
		s.sendInternalError(q, res, err, nil)
	}
	return nil
}

func cacheGetFreshTTL(c *JSMap, key string, now, ttlMs float64) (any, bool) {
	if c == nil {
		return nil, false
	}
	if v, ok := c.Get(key); ok {
		e := v.(*cachedData)
		if now-e.timestamp < ttlMs {
			return e.data, true
		}
	}
	return nil, false
}

func cacheGetFresh(c *JSMap, key string, now float64) (any, bool) {
	return cacheGetFreshTTL(c, key, now, 60000)
}

const (
	gpsGapCacheMaxEntries  = 32
	inspectCacheTTLMs      = 30 * 1000
	inspectCacheMaxEntries = 64
)

func (s *Server) storeGpsGapCache(key string, data any, at float64) {
	if s.gpsGapCache == nil {
		s.gpsGapCache = newJSMap()
	}
	s.gpsGapCache.Set(key, &cachedData{data: data, timestamp: at})
	if s.gpsGapCache.Len() > gpsGapCacheMaxEntries {
		s.gpsGapCache.DeleteOldest()
	}
}

func (s *Server) storeInspectCache(key string, data any, at float64) {
	if s.inspectCache == nil {
		s.inspectCache = newJSMap()
	}
	s.inspectCache.Set(key, &cachedData{data: data, timestamp: at})
	if s.inspectCache.Len() > inspectCacheMaxEntries {
		s.inspectCache.DeleteOldest()
	}
}

type cacheStatus string

const (
	cacheHit   cacheStatus = "HIT"
	cacheStale cacheStatus = "STALE"
	cacheMiss  cacheStatus = "MISS"
)

// incidentStaleMs: how old a cached incidents result may be and still be
// served (marked X-Cache: STALE) while a background query refreshes it.
const incidentStaleMs = 10 * 60 * 1000

func (s *Server) storeIncidents(key string, data any, at float64) {
	if s.incidentCache == nil {
		s.incidentCache = newJSMap()
	}
	s.incidentCache.Set(key, &cachedData{data: data, timestamp: at})
	if s.incidentCache.Len() > 40 {
		s.incidentCache.DeleteOldest()
	}
}

// cachedDelayIncidents serves delay incidents through the shared 60s fresh
// cache, 10m stale-while-revalidate window, and singleflight group. Caller
// must hold s.w.mu.
func (s *Server) cachedDelayIncidents(ctx context.Context, lineCode string, hours, limit, minDelay float64) (any, cacheStatus, error) {
	if !isFinite(hours) || hours < 1 {
		hours = 168
	} else if hours > 720 {
		hours = 720
	}
	if !isFinite(limit) || limit < 1 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	if !isFinite(minDelay) || minDelay < 1 {
		minDelay = 5
	} else if minDelay > 180 {
		minDelay = 180
	}

	upper := jsUpper(jsTrim(lineCode))
	queryLine := upper
	if upper == "" || upper == "ALL" {
		upper = "ALL"
		queryLine = "all"
	}

	cacheKey := upper + "_" + numToString(hours) + "_" + numToString(limit) + "_" + numToString(minDelay)
	now := float64(nowMs())
	if data, ok := cacheGetFresh(s.incidentCache, cacheKey, now); ok {
		return data, cacheHit, nil
	}
	args := O("lineCode", queryLine, "hours", hours, "limit", limit, "minDelay", minDelay)
	// A result up to incidentStaleMs old is served at once while one
	// background query replaces it: the analysis covers past hours or days,
	// and computing it takes seconds (a 7-day view about 2 s on the VPS),
	// which with a 60 s cache nearly every visit used to wait for.
	if s.incidentCache != nil {
		if v, ok := s.incidentCache.Get(cacheKey); ok {
			if e := v.(*cachedData); now-e.timestamp < incidentStaleMs {
				s.refreshMu.Lock()
				if s.incidentRefresh == nil {
					s.incidentRefresh = map[string]bool{}
				}
				refreshing := s.incidentRefresh[cacheKey]
				s.incidentRefresh[cacheKey] = true
				s.refreshMu.Unlock()
				if !refreshing {
					s.w.spawn(func() {
						defer func() {
							s.refreshMu.Lock()
							delete(s.incidentRefresh, cacheKey)
							s.refreshMu.Unlock()
						}()
						fresh, err := s.historyQuery(context.Background(), "getDelayIncidents", args, 35000)
						if err == nil && truthy(fresh) && isUndef(field(fresh, "error")) {
							s.storeIncidents(cacheKey, fresh, float64(nowMs()))
						}
					})
				}
				return e.data, cacheStale, nil
			}
		}
	}
	data, err := s.singleflightQuery(ctx, "incidents:"+cacheKey, "getDelayIncidents", args, 35000)
	if err != nil {
		return nil, cacheMiss, err
	}
	if truthy(data) && isUndef(field(data, "error")) {
		s.storeIncidents(cacheKey, data, float64(nowMs()))
	}
	return data, cacheMiss, nil
}

func (s *Server) hIncidents(q *xreq, res *xres) error {
	lineParam := or(or(field(q.params, "lineId"), qv(q, "line")), "all")
	hours := clampHours(qv(q, "hours"), 168, 720)
	limit := math.Max(1, math.Min(100, parseIntOr(qv(q, "limit"), 20)))
	minDelay := math.Max(1, math.Min(180, parseIntOr(qv(q, "minDelay"), 5)))
	upper := jsUpper(jsTrim(jsString(lineParam)))
	if upper != "ALL" && !reGapLine.MatchString(upper) {
		res.status = 400
		res.json(O("success", false, "error", "Unknown line"))
		return nil
	}
	data, status, err := s.cachedDelayIncidents(reqContext(q), upper, hours, limit, minDelay)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "lineCode", upper, "hoursAnalyzed", hours,
			"summary", O(), "topIncidents", []any{}, "incidentTrips", []any{}))
		return nil
	}
	res.h.Set("X-Cache", string(status))
	if status == cacheMiss && truthy(field(data, "error")) {
		res.status = 503
		res.h.Set("Cache-Control", "no-store")
		body := spreadAny(O("success", false, "lineCode", upper, "hoursAnalyzed", hours,
			"summary", O(), "topIncidents", []any{}, "incidentTrips", []any{}), data)
		body.Set("success", false)
		res.json(body)
		return nil
	}
	res.h.Set("Cache-Control", "public, max-age=30")
	res.json(spreadAny(O("success", true), data))
	return nil
}

func (s *Server) hInspect(q *xreq, res *xres) error {
	rawLine := jsUpper(jsTrim(jsString(or(qv(q, "line"), "all"))))
	lineParam := "all"
	switch {
	case rawLine == "" || rawLine == "ALL" || rawLine == "TOTES":
		lineParam = "all"
	case reGapLine.MatchString(rawLine):
		lineParam = "L" + strings.TrimPrefix(rawLine, "L")
	default:
		res.status = 400
		res.json(O("success", false, "error", "Unknown line"))
		return nil
	}
	now := float64(nowMs())
	at := jsNumber(or(qv(q, "at"), 0.0))
	if !isFinite(at) || at < 0 {
		at = 0
	} else if at > now {
		at = now
	}
	windowMins := math.Max(5, math.Min(240, parseIntOr(qv(q, "windowMins"), 60)))
	minDelay := math.Max(1, math.Min(180, parseIntOr(qv(q, "minDelay"), 5)))
	stopName := jsString(or(qv(q, "stop"), ""))
	if len(stopName) > 128 {
		stopName = stopName[:128]
	}
	vehID := jsString(or(qv(q, "vehicle"), ""))
	if len(vehID) > 64 {
		vehID = vehID[:64]
	}
	cacheKey := lineParam + "|" + stopName + "|" + vehID + "|" + numToString(at) + "|" + numToString(windowMins) + "|" + numToString(minDelay)
	if cached, ok := cacheGetFreshTTL(s.inspectCache, cacheKey, now, inspectCacheTTLMs); ok {
		res.h.Set("X-Cache", "HIT")
		res.json(cached)
		return nil
	}
	data, err := s.singleflightQuery(reqContext(q), "inspect:"+cacheKey, "inspectDelayIncident", O(
		"lineCode", lineParam,
		"stopName", stopName,
		"vehicleId", vehID,
		"at", at,
		"windowMins", windowMins,
		"minDelay", minDelay,
	), 35000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "found", false, "episode", nil, "dataQuality", O()))
		return nil
	}
	errStr := jsString(or(field(data, "error"), ""))
	if errStr == "database unavailable" || errStr == "incident inspection failed" {
		res.status = 503
		res.h.Set("X-Cache", "MISS")
		res.h.Set("Cache-Control", "no-store")
		res.json(O("success", false, "found", false,
			"error", errStr,
			"episode", nil,
			"dataQuality", or(field(data, "dataQuality"), O())))
		return nil
	}
	var body *Obj
	if truthy(data) && truthy(field(data, "found")) {
		body = spreadAny(O("success", true), data)
	} else {
		body = O("success", true, "found", false,
			"error", or(field(data, "error"), "no data in window"),
			"episode", nil,
			"dataQuality", or(field(data, "dataQuality"), O()))
	}
	if truthy(data) {
		s.storeInspectCache(cacheKey, body, now)
	}
	res.h.Set("X-Cache", "MISS")
	res.json(body)
	return nil
}

var reGapLine = regexp.MustCompile(`^L?[1-8]$`)
var reGapCatalogLine = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._/-]{0,15}$`)
var reGapVehicle = regexp.MustCompile(`^\d{3,6}$`)
var reGapCatalogVehicle = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

func (s *Server) hGpsGaps(q *xreq, res *xres) error {
	days := clampHours(qv(q, "days"), 7, 30)
	// ?agency=<operator> reads that operator's GPS/signal losses (Mataró Bus,
	// Moventis, AMB Bus, Sagalés, Rodalies, FGC); without it, Mataró's buses.
	agency := ""
	if a := jsTrim(jsString(or(qv(q, "agency"), ""))); a != "" && a != mataroAgency.ID {
		if isBusGapStoreAgency(a) {
			agency = a
		} else {
			for _, op := range reportOperators {
				if op.ID == a {
					agency = a
				}
			}
		}
		if agency == "" {
			res.status = 400
			res.json(O("success", false, "error", "Unknown operator"))
			return nil
		}
	}
	signalMode := "gps"
	if strings.EqualFold(jsTrim(jsString(or(qv(q, "mode"), "gps"))), "stop") && agency == movAgencyID {
		signalMode = "stop"
	}
	rawLine := jsUpper(jsTrim(jsString(or(qv(q, "line"), "all"))))
	lineCode := ""
	if agency == "" && reGapLine.MatchString(rawLine) {
		lineCode = "L" + strings.TrimPrefix(rawLine, "L")
	} else if agency != "" && rawLine != "ALL" && reGapCatalogLine.MatchString(rawLine) {
		lineCode = rawLine
	}
	rawVehicle := jsTrim(jsString(or(qv(q, "vehicle"), "")))
	vehicleID := ""
	if agency == "" && reGapVehicle.MatchString(rawVehicle) {
		vehicleID = rawVehicle
	} else if agency != "" && reGapCatalogVehicle.MatchString(rawVehicle) {
		vehicleID = rawVehicle
	}
	hideRaw := jsString(or(qv(q, "hide"), ""))
	hide := ""
	if hideRaw == "suspect" || hideRaw == "watch" {
		hide = hideRaw
	}
	now := float64(nowMs())
	// Server-side real-time bus feeds (Moventis GPS + per-stop, AMB GPS, Sagalés GPS).
	if isBusGapStoreAgency(agency) {
		cacheKey := fmt.Sprintf("busgap:%s:%s:%s:%s:%v", agency, signalMode, lineCode, vehicleID, days)
		if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
			res.h.Set("X-Cache", "HIT")
			res.json(cached)
			return nil
		}
		var data *Obj
		s.w.await(func() {
			data = busGapsLive.Load().hotspots(agency, signalMode, lineCode, vehicleID, days, now)
		})
		if len(data.Arr("lines")) == 0 {
			data.Set("lines", gapLinesForAgency(agency))
		}
		data.Set("availableAgencies", gapAgenciesMeta())
		body := spreadAny(O("success", true), data)
		s.storeGpsGapCache(cacheKey, body, now)
		res.h.Set("X-Cache", "MISS")
		res.json(body)
		return nil
	}
	data, status, err := s.cachedGpsGapHotspots(reqContext(q), agency, days, lineCode, vehicleID, hide)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "cells", []any{}, "gaps", []any{}, "totals", O()))
		return nil
	}
	body := spreadAny(O("success", true), data)
	body.Set("agency", or(strOrNil(agency), mataroAgency.ID))
	body.Set("signalMode", "gps")
	body.Set("lines", gapLinesForAgency(agency))
	body.Set("availableAgencies", gapAgenciesMeta())
	res.h.Set("X-Cache", string(status))
	res.json(body)
	return nil
}

// cachedGpsGapHotspots serves raw getGpsGapHotspots payloads through the shared
// 60s cache and singleflight group. Caller must hold s.w.mu.
func (s *Server) cachedGpsGapHotspots(ctx context.Context, agency string, days float64, lineCode, vehicleID, hide string) (any, cacheStatus, error) {
	if !isFinite(days) || days < 1 {
		days = 7
	} else if days > 30 {
		days = 30
	}
	agency = jsTrim(agency)
	if agency == mataroAgency.ID {
		agency = ""
	}
	rawLine := jsUpper(jsTrim(lineCode))
	normLine := ""
	if rawLine != "" && rawLine != "ALL" {
		if agency == "" && reGapLine.MatchString(rawLine) {
			normLine = "L" + strings.TrimPrefix(rawLine, "L")
		} else {
			normLine = rawLine
		}
	}
	vehicleID = jsTrim(vehicleID)
	if hide != "suspect" && hide != "watch" {
		hide = ""
	}

	keyLine, keyVeh, keyHide := normLine, vehicleID, hide
	if keyLine == "" {
		keyLine = "ALL"
	}
	if keyVeh == "" {
		keyVeh = "all"
	}
	if keyHide == "" {
		keyHide = "none"
	}
	cacheKey := keyLine + "_" + numToString(days) + "_" + keyVeh + "_" + keyHide
	if agency != "" {
		cacheKey = agency + ":" + cacheKey
	}
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
		return cached, cacheHit, nil
	}
	args := O("days", days, "lineCode", normLine, "vehicleId", vehicleID, "hide", hide)
	if agency != "" {
		args.Set("agency", agency)
	}
	data, err := s.singleflightQuery(ctx, "gpsgaps:"+cacheKey, "getGpsGapHotspots", args, 15000)
	if err != nil {
		return nil, cacheMiss, err
	}
	if truthy(data) && isUndef(field(data, "error")) {
		s.storeGpsGapCache(cacheKey, data, float64(nowMs()))
	}
	return data, cacheMiss, nil
}

// gapIDs is the ?ids= list: unique positive integers, at most 12.
func gapIDs(v any) []any {
	out := []any{}
	seen := map[float64]bool{}
	for _, part := range strings.Split(jsString(or(v, "")), ",") {
		n := stringToNumber(jsTrim(part))
		if !isFinite(n) || math.Trunc(n) != n || !(n > 0) || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

func gapIDsKey(ids []any) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = numToString(jsNumber(id))
	}
	return strings.Join(parts, ",")
}

func (s *Server) hGpsGapPaths(q *xreq, res *xres) error {
	ids := gapIDs(qv(q, "ids"))
	if len(ids) == 0 {
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(O("success", true, "paths", []any{}))
		return nil
	}
	cacheKey := "paths:" + gapIDsKey(ids)
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
		res.h.Set("X-Cache", "HIT")
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(cached)
		return nil
	}
	paths, err := s.singleflightQuery(reqContext(q), "gpsgappaths:"+cacheKey, "getGpsGapPaths", O("ids", ids), 15000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "paths", []any{}))
		return nil
	}
	if _, ok := paths.([]any); !ok {
		paths = []any{}
	}
	body := O("success", true, "paths", paths)
	s.storeGpsGapCache(cacheKey, body, now)
	res.h.Set("X-Cache", "MISS")
	res.h.Set("Cache-Control", "public, max-age=60")
	res.json(body)
	return nil
}

func (s *Server) hGpsGapPasses(q *xreq, res *xres) error {
	ids := gapIDs(qv(q, "ids"))
	days := clampHours(qv(q, "days"), 7, 30)
	if len(ids) == 0 {
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(O("success", true, "stops", []any{}, "buses", []any{}, "totals", nil))
		return nil
	}
	cacheKey := "passes:" + gapIDsKey(ids) + ":" + numToString(days)
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
		res.h.Set("X-Cache", "HIT")
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(cached)
		return nil
	}
	data, err := s.singleflightQuery(reqContext(q), "gpsgappasses:"+cacheKey, "getGpsGapPasses", O("ids", ids, "days", days), 15000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "buses", []any{}))
		return nil
	}
	if errMsg := field(data, "error"); truthy(errMsg) {
		s.sendInternalError(q, res, errors.New(jsString(errMsg)), O("success", false, "buses", []any{}))
		return nil
	}
	body := spreadAny(O("success", true), data)
	s.storeGpsGapCache(cacheKey, body, now)
	res.h.Set("X-Cache", "MISS")
	res.h.Set("Cache-Control", "public, max-age=60")
	res.json(body)
	return nil
}

func (s *Server) hDiagUpstream(q *xreq, res *xres) error {
	res.h.Set("Cache-Control", "no-store")
	now := float64(nowMs())
	status := s.bridge.getStatus()
	metrics := status.Get("metrics")
	circuit := or(field(metrics, "upstream"), nil)
	canary := or(field(metrics, "upstreamCanary"), nil)
	snapshotAt := or(field(circuit, "timestamp"), nil)
	var snapshotAge any = nil
	if f, ok := snapshotAt.(float64); ok && isFinite(f) {
		snapshotAge = math.Max(0, now-f)
	}
	var canaryAge any = nil
	if truthy(field(canary, "checkedAt")) {
		canaryAge = math.Max(0, now-jsNumber(field(canary, "checkedAt")))
	}
	var canaryOut any = nil
	if truthy(canary) {
		canaryOut = O("ok", truthy(field(canary, "ok")), "error", or(field(canary, "error"), nil),
			"checkedAt", or(field(canary, "checkedAt"), nil), "ageMs", canaryAge)
	}
	var upstream *Obj
	if truthy(circuit) {
		vds := field(circuit, "vehicleDeliveryStatus")
		if isUndef(vds) {
			vds = nil
		}
		upstream = O(
			"circuitOpen", truthy(field(circuit, "circuitOpen")),
			"circuitOpenUntil", or(field(circuit, "circuitOpenUntil"), nil),
			"consecutiveFailures", coalesce(field(circuit, "consecutiveFailures"), nil),
			"cooldownMs", coalesce(field(circuit, "cooldownMs"), nil),
			"lastError", or(field(circuit, "lastError"), nil),
			"vehicleDeliveryStatus", vds,
			"lastSuccess", O("vehicles", or(field(circuit, "lastVehicleSuccessAt"), nil), "arrivals", or(field(circuit, "lastArrivalsSuccessAt"), nil)),
			"lastFailureAt", or(field(circuit, "lastFailureAt"), nil),
			"snapshotAgeMs", snapshotAge,
			"canary", canaryOut,
		)
	} else {
		upstream = O("available", false, "snapshotAgeMs", snapshotAge, "canary", canaryOut)
	}
	res.json(O(
		"success", true,
		"timestamp", now,
		"worker", O(
			"running", status.Get("isRunning"),
			"healthy", status.Get("isHealthy"),
			"lastHeartbeatAgeMs", heartbeatAge(now, status.Get("lastHeartbeat")),
		),
		"upstream", upstream,
	))
	return nil
}

func (s *Server) hDiagTest(q *xreq, res *xres) error {
	res.h.Set("Cache-Control", "no-store")
	rawLineID := jsTrim(jsString(or(qv(q, "lineId"), "1")))
	cleanLineID := reRegLinePrefix.ReplaceAllLiteralString(jsLower(rawLineID), "")
	lineID, ok := mataroAgency.matchLine(cleanLineID)
	if !ok {
		res.status = 400
		res.json(O("success", false, "error", "Unknown line"))
		return nil
	}
	start := nowMs()
	var result *Obj
	err := tryJS(func() { result = s.w.tracker.getLineDetails(lineID, "0", nil) })
	if err != nil {
		consoleError(toJSON(O("event", "diagnostics_test_failed", "requestId", q.requestID, "errorType", errName(err))))
		res.status = 502
		res.json(O("success", false, "lineId", lineID, "provider", "Mataró Bus Urbà", "host", "sirimataro.avanzagrupo.com",
			"status", "offline", "statusCode", 502.0, "error", "Upstream check failed"))
		return nil
	}
	latency := float64(nowMs() - start)
	active := 0.0
	if arr, ok := field(result, "activeBuses").([]any); ok {
		active = float64(len(arr))
	}
	status := "online"
	if latency > 3000 {
		status = "slow"
	}
	t := madridTime(nowMs())
	res.json(O(
		"success", true,
		"lineId", lineID,
		"provider", "Mataró Bus Urbà (Avanza SIRI Gateway)",
		"host", "sirimataro.avanzagrupo.com",
		"auth", "SIRI-Lite Protocol",
		"type", "SOAP / XML VehicleMonitoring",
		"latencyMs", latency,
		"status", status,
		"statusCode", 200.0,
		"activeVehicles", active,
		"message", "Connexió correcta amb sirimataro.avanzagrupo.com ("+numToString(latency)+"ms). "+numToString(active)+" vehicles actius.",
		"testedAt", fmt.Sprintf("%d:%02d:%02d", t.Hour(), t.Minute(), t.Second()),
	))
	return nil
}

// cachedOperatorReport serves per-operator punctuality reports through the
// shared 60s cache and singleflight group. Caller must hold s.w.mu.
func (s *Server) cachedOperatorReport(ctx context.Context, hours, trendDays float64) (any, cacheStatus, error) {
	if !isFinite(hours) || hours < 1 {
		hours = 24
	} else if hours > 168 {
		hours = 168
	}
	switch trendDays {
	case 7, 30, 90, 365:
	default:
		trendDays = 0
	}
	key := numToString(hours)
	if trendDays > 0 {
		key += ":t" + numToString(trendDays)
	}
	now := float64(nowMs())
	if data, ok := cacheGetFresh(s.operatorCache, key, now); ok {
		return data, cacheHit, nil
	}
	args := O("hours", hours)
	if trendDays > 0 {
		args.Set("trendDays", trendDays)
	}
	data, err := s.singleflightQuery(ctx, "operators:"+key, "getOperatorReport", args, 15000)
	if err != nil {
		return nil, cacheMiss, err
	}
	if truthy(data) && isUndef(field(data, "error")) {
		s.storeOperatorCache(key, data, float64(nowMs()))
	}
	return data, cacheMiss, nil
}

// hOperators serves per-operator punctuality for the GTFS-RT operators
// (Rodalies, FGC): /api/analytics/operators?hours=24|168. Cached 60 s.
func (s *Server) hOperators(q *xreq, res *xres) error {
	hours := clampHours(qv(q, "hours"), 24, 168)
	trendDays := 0.0
	if rawTD := qv(q, "trendDays"); !isUndef(rawTD) {
		switch v := parseIntOr(rawTD, 0); v {
		case 7, 30, 90, 365:
			trendDays = v
		}
	}
	res.h.Set("Cache-Control", "public, max-age=15")
	data, status, err := s.cachedOperatorReport(reqContext(q), hours, trendDays)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "operators", []any{}))
		return nil
	}
	res.h.Set("X-Cache", string(status))
	res.json(spreadAny(O("success", true), data))
	return nil
}
