package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNodeRequestClientSetsResponseHeaderTimeout(t *testing.T) {
	idle := 3500 * time.Millisecond
	cli := nodeRequestClient("127.0.0.1", "", idle)
	tr, ok := cli.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport = %T, want *http.Transport", cli.Transport)
	}
	if tr.ResponseHeaderTimeout != idle {
		t.Fatalf("ResponseHeaderTimeout = %v, want %v", tr.ResponseHeaderTimeout, idle)
	}
}

func TestSiriShutdownBeginStopAbortsBlockedSoapAndPreservesCircuitBreaker(t *testing.T) {
	origGuard := upstreamGuard
	upstreamGuard = newUpstreamBackoff()
	t.Cleanup(func() { upstreamGuard = origGuard })

	reqStarted := make(chan struct{}, 1)
	releaseServer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case reqStarted <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-releaseServer:
		}
	}))
	t.Cleanup(func() {
		close(releaseServer)
		srv.Close()
	})

	w := newWorld("test-siri-stop")
	w.siri.hostname = "127.0.0.1"
	w.siri.endpointURL = srv.URL
	w.siri.httpClient = nodeRequestClient("127.0.0.1", "", 3500*time.Millisecond)
	d := newIngestionDaemon(w, nil, nil)
	d.start()

	var logBuf bytes.Buffer
	origLogOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origLogOut) })

	// Launch a daemon-tracked task that performs a live SIRI SOAP call via pollCanary.
	d.timersMu.Lock()
	stop := d.stopCh
	d.timersMu.Unlock()
	d.after(stop, 1*time.Millisecond, d.pollCanary)

	select {
	case <-reqStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SIRI SOAP request to reach test server")
	}

	start := time.Now()
	waitDone := d.beginStop()
	select {
	case <-waitDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("d.wg.Wait() did not complete within 500ms after beginStop()")
	}
	elapsed := time.Since(start)
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("beginStop drain took %v, want < 500ms", elapsed)
	}

	w.mu.Lock()
	failures := w.siri.consecutiveFailures
	openUntil := w.siri.circuitOpenUntil
	lastErr := w.siri.lastError
	w.mu.Unlock()

	if failures != 0 || openUntil != 0 || lastErr != nil {
		t.Fatalf("shutdown cancellation polluted SiriClient state: failures=%v openUntil=%v lastErr=%v", failures, openUntil, lastErr)
	}
	if upstreamGuard.inCooldown("siri:127.0.0.1") {
		t.Fatal("shutdown cancellation must not record upstreamGuard cooldown")
	}
	if strings.Contains(logBuf.String(), "[SIRI") {
		t.Fatalf("shutdown cancellation emitted spurious SIRI warning logs: %q", logBuf.String())
	}
}

func TestSiriPollSpecialServiceAbortsOnBeginStop(t *testing.T) {
	origGuard := upstreamGuard
	upstreamGuard = newUpstreamBackoff()
	t.Cleanup(func() { upstreamGuard = origGuard })

	origLastProbe, origLastSeen := specialLastProbe, specialLastSeen
	specialLastProbe, specialLastSeen = 0, 0
	t.Cleanup(func() {
		specialLastProbe, specialLastSeen = origLastProbe, origLastSeen
	})
	t.Setenv("ARRIBO_SPECIAL_LINES", "10,11")

	reqStarted := make(chan struct{}, 2)
	releaseServer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case reqStarted <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-releaseServer:
		}
	}))
	t.Cleanup(func() {
		close(releaseServer)
		srv.Close()
	})

	w := newWorld("test-special-stop")
	w.siri.hostname = "127.0.0.1"
	w.siri.endpointURL = srv.URL
	w.siri.httpClient = nodeRequestClient("127.0.0.1", "", 3500*time.Millisecond)
	d := newIngestionDaemon(w, nil, nil)
	d.start()

	d.timersMu.Lock()
	stop := d.stopCh
	d.timersMu.Unlock()
	d.after(stop, 1*time.Millisecond, d.pollSpecialServiceVehicles)

	select {
	case <-reqStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for special service SIRI request")
	}

	waitDone := d.beginStop()
	select {
	case <-waitDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("pollSpecialServiceVehicles did not drain within 500ms after beginStop()")
	}

	w.mu.Lock()
	failures := w.siri.consecutiveFailures
	w.mu.Unlock()
	if failures != 0 {
		t.Fatalf("consecutiveFailures = %v, want 0 after shutdown cancel", failures)
	}
}

func TestSiriCallSoapCtxTerminatesSlowDripAtTotalDeadline(t *testing.T) {
	origGuard := upstreamGuard
	upstreamGuard = newUpstreamBackoff()
	t.Cleanup(func() { upstreamGuard = origGuard })

	releaseServer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if ok {
			flusher.Flush()
		}
		// Trickle 1 byte every 500ms (faster than the 3.5s idleConn timeout,
		// so only the total deadline in callSoapCtx can terminate this).
		tk := time.NewTicker(500 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-releaseServer:
				return
			case <-tk.C:
				if _, err := w.Write([]byte(" ")); err != nil {
					return
				}
				if ok {
					flusher.Flush()
				}
			}
		}
	}))
	t.Cleanup(func() {
		close(releaseServer)
		srv.Close()
	})

	_, c := newTestSiriClient(t)
	c.hostname = "127.0.0.1"
	c.endpointURL = srv.URL
	c.httpClient = nodeRequestClient("127.0.0.1", "", 3500*time.Millisecond)
	c.soapTotalTimeout = 700 * time.Millisecond

	start := time.Now()
	_, _, err := c.callSoapCtx(context.Background(), "GetVehicleMonitoring", "<env/>")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected total deadline timeout error on slow-drip SIRI response")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed < 500*time.Millisecond || elapsed > 1800*time.Millisecond {
		t.Fatalf("slow-drip SIRI call took %v, expected around %v", elapsed, c.soapTotalTimeout)
	}
}

func TestSiriCallSoapCtxTotalDeadlineCoversWafFallbackRetry(t *testing.T) {
	origGuard := upstreamGuard
	upstreamGuard = newUpstreamBackoff()
	t.Cleanup(func() { upstreamGuard = origGuard })

	waf := `<html><head><title>Request Rejected</title></head><body>The requested URL was rejected.</body></html>`
	var attempts atomic.Int32
	releaseServer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			// Primary attempt takes 350ms then returns WAF rejection page.
			select {
			case <-time.After(350 * time.Millisecond):
			case <-r.Context().Done():
				return
			case <-releaseServer:
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(waf))
			return
		}
		// Fallback attempt stalls until canceled by the shared total deadline.
		select {
		case <-r.Context().Done():
		case <-releaseServer:
		}
	}))
	t.Cleanup(func() {
		close(releaseServer)
		srv.Close()
	})

	_, c := newTestSiriClient(t)
	c.hostname = "127.0.0.1"
	c.endpointURL = srv.URL
	c.httpClient = nodeRequestClient("127.0.0.1", "", 3500*time.Millisecond)
	c.soapTotalTimeout = 600 * time.Millisecond

	start := time.Now()
	_, _, err := c.callSoapCtx(context.Background(), "GetVehicleMonitoring", "<env/>")
	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempts = %d, want 2 (primary + fallback)", attempts.Load())
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("WAF retry exceeded shared total deadline: elapsed=%v", elapsed)
	}
}

func TestAvisosShutdownBeginStopAbortsListingAndDetailFetches(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)
	origTotal := avisosTotalTimeout
	origDetail := avisosDetailTimeout
	t.Cleanup(func() {
		avisosTotalTimeout = origTotal
		avisosDetailTimeout = origDetail
	})

	t.Run("blocked on listing page", func(t *testing.T) {
		resetAvisosDetailCache()
		upstreamGuard = newUpstreamBackoff()

		reqStarted := make(chan struct{}, 1)
		releaseServer := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case reqStarted <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-releaseServer:
			}
		}))
		t.Cleanup(func() {
			close(releaseServer)
			srv.Close()
		})

		restoreAvisosGlobals(t)
		avisosURL = srv.URL + "/ca/avisos"
		avisosHTTPClient = nodeRequestClient("127.0.0.1", "", 6000*time.Millisecond)

		var logBuf bytes.Buffer
		origLogOut := log.Writer()
		log.SetOutput(&logBuf)
		t.Cleanup(func() { log.SetOutput(origLogOut) })

		w := newWorld("test-avisos-stop-listing")
		d := newIngestionDaemon(w, nil, nil)
		d.start()

		d.timersMu.Lock()
		stop := d.stopCh
		d.timersMu.Unlock()
		d.after(stop, 1*time.Millisecond, d.pollDisruptions)

		select {
		case <-reqStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Avisos listing request")
		}

		start := time.Now()
		waitDone := d.beginStop()
		select {
		case <-waitDone:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("d.wg.Wait() did not complete within 500ms while blocked on Avisos listing")
		}
		if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
			t.Fatalf("beginStop drain took %v, want < 500ms", elapsed)
		}
		if upstreamGuard.inCooldown("avisos:mataro.avanzagrupo.com") {
			t.Fatal("shutdown cancellation must not record Avisos upstreamGuard cooldown")
		}
		if strings.Contains(logBuf.String(), "Avisos fetch failed") {
			t.Fatalf("shutdown cancellation emitted spurious Avisos warning: %q", logBuf.String())
		}
	})

	t.Run("blocked mid-way through detail page fetches", func(t *testing.T) {
		resetAvisosDetailCache()
		upstreamGuard = newUpstreamBackoff()

		detailStarted := make(chan struct{}, 1)
		releaseServer := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/ca/avisos":
				_, _ = w.Write([]byte(`
					<div class="aviso-card"><h3 class="aviso-card__titulo">Avís 1</h3><p class="aviso-card__resumen">Resum 1</p><a class="aviso-card__link" href="/w/a1">Ver</a></div>
					<div class="aviso-card"><h3 class="aviso-card__titulo">Avís 2</h3><p class="aviso-card__resumen">Resum 2</p><a class="aviso-card__link" href="/w/a2">Ver</a></div>
				`))
			case "/ca/w/a1":
				_, _ = w.Write([]byte(`<h2 class="component-heading">Avís 1</h2><div class="component-html" data-lfr-editable-id="element-html"><p>Detall 1 L1</p></div>`))
			case "/ca/w/a2":
				select {
				case detailStarted <- struct{}{}:
				default:
				}
				select {
				case <-r.Context().Done():
				case <-releaseServer:
				}
			}
		}))
		t.Cleanup(func() {
			close(releaseServer)
			srv.Close()
		})

		restoreAvisosGlobals(t)
		avisosURL = srv.URL + "/ca/avisos"
		avisosHTTPClient = nodeRequestClient("127.0.0.1", "", 6000*time.Millisecond)

		var logBuf bytes.Buffer
		origLogOut := log.Writer()
		log.SetOutput(&logBuf)
		t.Cleanup(func() { log.SetOutput(origLogOut) })

		w := newWorld("test-avisos-stop-detail")
		d := newIngestionDaemon(w, nil, nil)
		d.start()

		d.timersMu.Lock()
		stop := d.stopCh
		d.timersMu.Unlock()
		d.after(stop, 1*time.Millisecond, d.pollDisruptions)

		select {
		case <-detailStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for second Avisos detail request")
		}

		start := time.Now()
		waitDone := d.beginStop()
		select {
		case <-waitDone:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("d.wg.Wait() did not complete within 500ms while blocked on Avisos detail fetch")
		}
		if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
			t.Fatalf("beginStop drain took %v, want < 500ms", elapsed)
		}
		if strings.Contains(logBuf.String(), "Avisos detail fetch failed") {
			t.Fatalf("shutdown cancellation emitted spurious Avisos detail warning: %q", logBuf.String())
		}
	})
}

func TestAvisosFetchOnlineCtxTerminatesSlowDripAtTotalDeadline(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)
	origTotal := avisosTotalTimeout
	t.Cleanup(func() { avisosTotalTimeout = origTotal })

	resetAvisosDetailCache()
	upstreamGuard = newUpstreamBackoff()

	releaseServer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if ok {
			flusher.Flush()
		}
		// Trickle 1 byte every 500ms (faster than 6s idleConn timeout).
		tk := time.NewTicker(500 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-releaseServer:
				return
			case <-tk.C:
				if _, err := w.Write([]byte(" ")); err != nil {
					return
				}
				if ok {
					flusher.Flush()
				}
			}
		}
	}))
	t.Cleanup(func() {
		close(releaseServer)
		srv.Close()
	})

	restoreAvisosGlobals(t)
	avisosURL = srv.URL + "/ca/avisos"
	avisosHTTPClient = nodeRequestClient("127.0.0.1", "", 6000*time.Millisecond)
	avisosTotalTimeout = 700 * time.Millisecond

	start := time.Now()
	got := fetchAvisosOnlineCtx(context.Background())
	elapsed := time.Since(start)

	if got != nil {
		t.Fatalf("expected nil on slow-drip listing timeout, got %d notices", len(got))
	}
	if elapsed < 500*time.Millisecond || elapsed > 1800*time.Millisecond {
		t.Fatalf("slow-drip Avisos fetch took %v, expected around %v", elapsed, avisosTotalTimeout)
	}
}

func TestAvisosFetchOnlineCtxExitsDetailLoopWhenTotalBudgetExpires(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)
	origTotal := avisosTotalTimeout
	origDetail := avisosDetailTimeout
	t.Cleanup(func() {
		avisosTotalTimeout = origTotal
		avisosDetailTimeout = origDetail
	})

	resetAvisosDetailCache()
	upstreamGuard = newUpstreamBackoff()

	const totalCards = 15
	var detailHits atomic.Int32
	releaseServer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ca/avisos" {
			var sb strings.Builder
			for i := 1; i <= totalCards; i++ {
				fmt.Fprintf(&sb,
					`<div class="aviso-card"><h3 class="aviso-card__titulo">Avís %d</h3><p class="aviso-card__resumen">Resum %d L1</p><a class="aviso-card__link" href="/w/card-%d">Ver</a></div>`,
					i, i, i,
				)
			}
			_, _ = w.Write([]byte(sb.String()))
			return
		}
		n := detailHits.Add(1)
		// First 2 detail pages respond in 60ms; remaining detail pages stall 2s each.
		delay := 60 * time.Millisecond
		if n > 2 {
			delay = 2 * time.Second
		}
		select {
		case <-time.After(delay):
			fmt.Fprintf(w, `<h2 class="component-heading">Detall %d</h2><div class="component-html" data-lfr-editable-id="element-html"><p>Text detallat %d L1</p></div>`, n, n)
		case <-r.Context().Done():
			return
		case <-releaseServer:
			return
		}
	}))
	t.Cleanup(func() {
		close(releaseServer)
		srv.Close()
	})

	restoreAvisosGlobals(t)
	avisosURL = srv.URL + "/ca/avisos"
	avisosHTTPClient = nodeRequestClient("127.0.0.1", "", 6000*time.Millisecond)
	avisosTotalTimeout = 350 * time.Millisecond
	avisosDetailTimeout = 1 * time.Second

	start := time.Now()
	got := fetchAvisosOnlineCtx(context.Background())
	elapsed := time.Since(start)

	if elapsed > 1200*time.Millisecond {
		t.Fatalf("detail loop exceeded total budget: elapsed=%v", elapsed)
	}
	if len(got) < 2 || len(got) >= totalCards {
		t.Fatalf("len(got) = %d, want partial notices (>= 2 and < %d)", len(got), totalCards)
	}
	if !strings.Contains(got[0].(*Obj).Str("description"), "Text detallat 1") {
		t.Fatalf("expected first processed card to contain fetched detail text, got %s", toJSON(got[0]))
	}
	if detailHits.Load() >= totalCards {
		t.Fatalf("detailHits = %d, expected loop to stop before fetching all %d cards", detailHits.Load(), totalCards)
	}
}

// restoreAvisosGlobals puts the package-level avisos target back after the
// test, so later tests (parseAvisosHTML URL normalization) see the real host.
func restoreAvisosGlobals(t *testing.T) {
	t.Helper()
	origURL, origClient := avisosURL, avisosHTTPClient
	t.Cleanup(func() { avisosURL, avisosHTTPClient = origURL, origClient })
}
