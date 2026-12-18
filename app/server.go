package main

// Port of server.js: the HTTP process. Its world (tracker, SIRI client,
// flight recorder) never touches SQLite or the providers directly; those go
// through the worker bridge, as in Node.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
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
	done := make(chan struct{})
	go func() {
		s.shutdown(httpSrv)
		close(done)
	}()
	select {
	case <-done:
		return 0
	case <-time.After(22 * time.Second):
		return 1
	}
}

func (s *Server) shutdown(httpSrv *http.Server) {
	s.w.mu.Lock()
	s.shuttingDown = true
	s.publishProbeSnapshot()
	s.fleet.shutdown()
	s.w.mu.Unlock()
	if s.stopMemTrim != nil {
		s.stopMemTrim()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := httpSrv.Shutdown(ctx); err != nil {
		httpSrv.Close()
	}
	cancel()
	s.w.mu.Lock()
	s.bridge.shutdown(15 * time.Second)
	s.w.mu.Unlock()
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
	s.get(p("*"), func(q *xreq, res *xres) error { return s.sendPage(res, "index.html") })
}
