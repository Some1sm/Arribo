package main

// How the server is put together, starts and stops.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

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
	s.w.fr.setHistoryGatewayCtx(func(ctx context.Context, op string, args *Obj) (any, error) {
		timeout := 10000.0
		if op == "getLineDelayStats" {
			timeout = 25000
		}
		return s.bridge.historyQuery(ctx, op, args, timeout)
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
	if err := sortFilesIn(serverDataDir()); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	if !historyFileUsable() {
		return 1
	}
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
	addIdleSweep(func(time.Time) { s.sweepResponseCaches(float64(nowMs())) })
	addIdleSweep(sweepCompression)
	go keepPagesReady()
	port := cmp.Or(os.Getenv("PORT"), "3000")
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
	case <-clockSetBack():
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
