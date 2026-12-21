package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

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

func (s *Server) shutdownContext() context.Context {
	if s == nil || s.shutdownCtx == nil {
		return context.Background()
	}
	return s.shutdownCtx
}

func newHTTPServer(addr string, handler http.Handler, baseCtx context.Context) *http.Server {
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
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
	httpSrv := newHTTPServer(":"+port, s, s.shutdownContext())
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
	if s.fleet != nil {
		s.fleet.shutdown()
	}
	if s.shutdownCancel != nil {
		s.shutdownCancel()
	}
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
