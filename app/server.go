package main

// Port of server.js: the HTTP process. Its world (tracker, SIRI client,
// flight recorder) never touches SQLite or the providers directly; those go
// through the worker bridge, as in Node.

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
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
	w                 *World
	reports           *ReportCache
	bridge            *WorkerBridge
	registry          *TrackerRegistry
	router            *TransitRouter
	fleet             *fleetBroadcaster
	stopMemTrim       func()
	trust             []netip.Prefix
	limiter           *apiLimiter
	publicDir         string
	shuttingDown      bool
	hasBeenReady      bool
	probeSnap         atomic.Pointer[probeSnapshot]
	refreshMu         sync.Mutex // guards incidentRefresh and monthlyRefresh
	incidentCache     *JSMap
	incidentRefresh   map[string]bool // incident cache keys being recomputed in the background
	inspectCache      *JSMap          // short-TTL cache for hInspect
	monthlyCache      *JSMap          // month ("2026-11") -> monthly report (hMonthly)
	monthlyRefresh    map[string]bool // months being recomputed in the background
	gpsGapCache       *JSMap
	operatorCache     *JSMap
	queryFlights      map[string]*singleflight       // singleflight dedup for cold/expired historyQuery misses
	csvFlights        map[csvFlightKey]*singleflight // singleflight dedup for concurrent hCsv exports (guarded by w.mu)
	netVehiclesFlight *netVehiclesFlight             // singleflight dedup for /api/network/vehicles misses (guarded by w.mu)
	netVehiclesSnap   *netVehiclesSnapshot           // precompressed /api/network/vehicles cache (guarded by w.mu)
	gtfsHealthCache   *gtfsHealthCacheEntry          // 60s TTL cache for /api/data-health gtfsFeeds (guarded by w.mu)
	historyQueryFn    func(ctx context.Context, op string, args any, timeoutMs float64) (any, error)
	sseRoute          *routeEntry
	routes            []*routeEntry
}

// ---------------------------------------------------------------- dispatch

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target := r.RequestURI
	if target == "" {
		target = r.URL.RequestURI()
	}
	pathname, rawQuery, _ := splitTarget(target)
	q := &xreq{r: r, method: r.Method, url: target, pathname: pathname, start: time.Now()}
	q.ip = s.clientIP(r)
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

	if s.pageGate(q, res, isAPI) {
		return
	}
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
		if res.stream != nil {
			panic(http.ErrAbortHandler) // ending the answer normally would pass it off as whole
		}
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
	assets := filepath.Join(s.publicDir, "assets") + string(filepath.Separator) // Vite puts a content hash in the name
	r := res.sendPipe(q.pathname, sendOptions{
		root:     s.publicDir,
		maxAgeMs: 5 * 60 * 1000,
		onHeaders: func(res *xres, p string) {
			if strings.HasSuffix(p, ".html") || strings.HasSuffix(p, "sw.js") {
				res.h.Set("Cache-Control", pageCaching)
			} else if strings.HasPrefix(p, assets) || versioned && (strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".css")) {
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
	res.h.Set("Cache-Control", pageCaching)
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
	s.get(p("/api/line/:lineId"), renamedLine(s.hLine))
	s.get(p("/api/line/:lineId/target-eta"), renamedLine(s.hLineTargetEta))
	s.get(p("/api/line/:lineId/vehicles"), renamedLine(s.hLineVehicles))
	s.get(p("/api/line/:lineId/stop/:stopId/departures"), renamedLine(s.hLineStopDepartures))
	s.get(p("/api/mataro/lines"), func(q *xreq, res *xres) error {
		res.json(O("success", true, "lines", s.w.tracker.getLines()))
		return nil
	})
	s.get(p("/api/mataro/line/:lineId"), s.onlyMataroLine(s.hMataroLine))
	s.get(p("/api/mataro/target-eta"), s.onlyMataroLine(s.hMataroTargetEta))
	s.get(p("/api/mataro/stop/:stopId/departures"), s.onlyMataroLine(s.hMataroStopDepartures))
	s.get(p("/api/mataro/stops/departures"), s.onlyMataroLine(s.hMataroStopsDepartures))
	s.get(p("/api/mataro/stops/nearby", "/api/mataro/nearby", "/api/stops/nearby"), s.hNearby)
	s.get(p("/api/hub/connections"), s.hHubConnections)
	s.get(p("/api/mataro/plan", "/api/plan"), s.hPlan)
	s.get(p("/api/plan/live"), s.hPlanLive)
	s.get(p("/api/mataro/line/:lineId/traffic"), s.onlyMataroLine(s.hTraffic))
	s.get(p("/api/disruptions"), s.hDisruptions)
	s.get(p("/api/vehicles"), s.hVehicles)
	s.get(p("/api/fleet/live"), s.hFleetLive)
	s.get(p("/api/trains"), s.hTrains)
	s.get(p("/api/vehicle/:vehicleId/trail"), s.hTrail)
	s.get(p("/api/line/:lineId/stats"), renamedLine(s.railOr("stats", s.onlyMataroLine(s.hLineStats))))
	s.get(p("/api/line/:lineId/schedule"), renamedLine(s.hLineSchedule))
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
	s.get(p("/api/analytics/speeds"), s.hSpeeds)
	s.get(p("/api/analytics/compare"), s.hCompare)
	s.get(p("/api/analytics/since"), s.hSince)
	s.get(p("/api/analytics/arrivals"), s.hArrivals)
	s.get(p("/api/moventis"), s.hMoventis)
	s.get(p("/api/analytics/gps-gaps/paths"), s.hGpsGapPaths)
	s.get(p("/api/analytics/gps-gaps/passes"), s.hGpsGapPasses)
	s.get(p("/api/diagnostics/upstream"), s.hDiagUpstream)
	s.get(p("/api/diagnostics/test"), s.hDiagTest)
	s.pageRoutes()
	s.get(p("/api/stop/:a/:b"), s.hStopBoard)
	s.get(p("/sw.js"), func(q *xreq, res *xres) error { return s.sendPage(res, "sw.js") })

	s.get(p("/api/*"), func(q *xreq, res *xres) error {
		res.status = 404
		res.json(O("success", false, "error", "API endpoint '"+q.pathname+"' not found."))
		return nil
	})
	s.routes[len(s.routes)-1].all = true
	s.get(p("*"), s.sendNotFoundOrHome)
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
