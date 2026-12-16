package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// slowDripHandler writes HTTP 200 headers immediately and then drips 1 byte
// every interval until the request context is canceled or maxBytes is reached.
func slowDripHandler(interval time.Duration, maxBytes int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.WriteHeader(http.StatusOK)
		if flusher != nil {
			flusher.Flush()
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for i := 0; i < maxBytes; i++ {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				if _, err := w.Write([]byte("x")); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	}
}

func TestSiriCallSoapAbortsOnSlowDripAtTotalDeadline(t *testing.T) {
	// Drip 1 byte every 500ms while idleTimeout is 1200ms (so idleConn keeps
	// resetting) and totalTimeout is 1600ms (must abort at total deadline).
	srv := httptest.NewServer(slowDripHandler(500*time.Millisecond, 60))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld("test-siri-drip")
	defer w.shutdown()
	c := w.siri
	c.scheme = "http"
	c.hostname = u.Host
	c.path = "/Siri/SiriWS.asmx"
	c.idleTimeout = 1200 * time.Millisecond
	c.totalTimeout = 1600 * time.Millisecond

	start := time.Now()
	_, _, err = c.callSoap(context.Background(), "GetVehicleMonitoring", "<soap/>")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected timeout error on slow-drip server, got nil after %v", elapsed)
	}
	if elapsed < 1200*time.Millisecond || elapsed > 4*time.Second {
		t.Fatalf("expected abort near 1.6s total deadline, took %v (err=%v)", elapsed, err)
	}
	// Error message must stay compatible with SiriClient.logTransport rate-limiting.
	if !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("expected timeout message compatible with logTransport, got %q", err.Error())
	}
}

func TestFetchAvisosOnlineAbortsOnSlowDripAtTotalDeadline(t *testing.T) {
	srv := httptest.NewServer(slowDripHandler(500*time.Millisecond, 60))
	defer srv.Close()

	origURL, origIdle, origTotal := avisosFetchURL, avisosIdle, avisosTotal
	avisosFetchURL = srv.URL
	avisosIdle = 1200 * time.Millisecond
	avisosTotal = 1600 * time.Millisecond
	t.Cleanup(func() {
		avisosFetchURL = origURL
		avisosIdle = origIdle
		avisosTotal = origTotal
	})

	start := time.Now()
	got := fetchAvisosOnline(context.Background())
	elapsed := time.Since(start)
	if got != nil {
		t.Fatalf("expected nil on slow-drip timeout, got %d items", len(got))
	}
	if elapsed < 1200*time.Millisecond || elapsed > 4*time.Second {
		t.Fatalf("expected abort near 1.6s total deadline, took %v", elapsed)
	}
}

func TestNodeClientCacheEvictionClosesIdleWithoutInterruptingInFlight(t *testing.T) {
	// Reset cache for deterministic eviction count.
	nodeClientMu.Lock()
	origCache := nodeClientCache
	nodeClientCache = map[nodeClientKey]*http.Client{}
	nodeClientMu.Unlock()
	t.Cleanup(func() {
		nodeClientMu.Lock()
		for _, c := range nodeClientCache {
			c.CloseIdleConnections()
		}
		nodeClientCache = origCache
		nodeClientMu.Unlock()
	})

	inFlightStarted := make(chan struct{})
	releaseInFlight := make(chan struct{})
	var idleClosed atomic.Int32
	var mu sync.Mutex
	seenIdle := map[net.Conn]bool{}

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			close(inFlightStarted)
			<-releaseInFlight
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("slow-ok"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fast-ok"))
	}))
	srv.Config.ConnState = func(c net.Conn, st http.ConnState) {
		mu.Lock()
		defer mu.Unlock()
		switch st {
		case http.StateIdle:
			seenIdle[c] = true
		case http.StateClosed:
			if seenIdle[c] {
				idleClosed.Add(1)
				delete(seenIdle, c)
			}
		}
	}
	srv.Start()
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	// Verify nodeClientKey includes total timeout.
	cA := nodeRequestClient(u.Host, "", 2*time.Second, 5*time.Second)
	cB := nodeRequestClient(u.Host, "", 2*time.Second, 9*time.Second)
	if cA == cB {
		t.Fatal("expected distinct clients for different total timeouts")
	}
	if cA.Timeout != 5*time.Second || cB.Timeout != 9*time.Second {
		t.Fatalf("unexpected client timeouts: %v, %v", cA.Timeout, cB.Timeout)
	}

	// 1. Complete a fast request on cA so it parks an idle keep-alive socket.
	resp, err := cA.Get(srv.URL + "/fast")
	if err != nil {
		t.Fatalf("fast request failed: %v", err)
	}
	_, _ = readBoundedBody(resp.Body, 1024)
	resp.Body.Close()

	// 2. Start an active in-flight request on cA (opens a second connection or reuses).
	// Use a second fast request first? No, do fast on cB so cB definitely has an idle
	// connection while cA has an active in-flight request!
	respB, err := cB.Get(srv.URL + "/fast")
	if err != nil {
		t.Fatalf("fast request on cB failed: %v", err)
	}
	_, _ = readBoundedBody(respB.Body, 1024)
	respB.Body.Close()

	inFlightErr := make(chan error, 1)
	go func() {
		r, err := cA.Get(srv.URL + "/slow")
		if err != nil {
			inFlightErr <- err
			return
		}
		body, err := readBoundedBody(r.Body, 1024)
		r.Body.Close()
		if err != nil {
			inFlightErr <- err
			return
		}
		if body != "slow-ok" {
			inFlightErr <- fmt.Errorf("unexpected body %q", body)
			return
		}
		inFlightErr <- nil
	}()
	<-inFlightStarted

	// 3. Fill cache past 32 entries to force eviction of cA and cB.
	for i := 0; i < 35; i++ {
		_ = nodeRequestClient(fmt.Sprintf("evict-%d.invalid", i), "", 2*time.Second, 5*time.Second)
	}

	// Wait briefly for the idle connection on cB to observe CloseIdleConnections.
	deadline := time.Now().Add(2 * time.Second)
	for idleClosed.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if idleClosed.Load() == 0 {
		t.Fatal("expected evicted client's idle connection to be closed")
	}

	// 4. Release the in-flight request on evicted client cA; it must succeed uninterrupted.
	close(releaseInFlight)
	if err := <-inFlightErr; err != nil {
		t.Fatalf("in-flight request on evicted client was interrupted: %v", err)
	}
}

func TestSiriCoalesceWaiterCancelDoesNotCancelLeader(t *testing.T) {
	reqStarted := make(chan struct{}, 1)
	releaseReq := make(chan struct{})
	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case reqStarted <- struct{}{}:
		default:
		}
		select {
		case <-releaseReq:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		_, _ = w.Write([]byte(siriEmptyAnswer))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld("test-siri-coalesce")
	defer w.shutdown()
	w.siri.scheme = "http"
	w.siri.hostname = u.Host
	w.siri.path = "/Siri/SiriWS.asmx"
	w.siri.idleTimeout = 3 * time.Second
	w.siri.totalTimeout = 5 * time.Second

	type result struct {
		list *[]any
		err  error
	}
	leaderCh := make(chan result, 1)
	waiter1Ch := make(chan result, 1)
	waiter2Ch := make(chan result, 1)

	go func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		list, err := w.siri.getLiveVehiclesCtx(context.Background(), "1")
		leaderCh <- result{list, err}
	}()
	<-reqStarted

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	go func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		list, err := w.siri.getLiveVehiclesCtx(ctx1, "1")
		waiter1Ch <- result{list, err}
	}()
	go func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		list, err := w.siri.getLiveVehiclesCtx(context.Background(), "1")
		waiter2Ch <- result{list, err}
	}()

	// Give waiters a moment to join the inflight flight, then cancel waiter 1.
	time.Sleep(40 * time.Millisecond)
	cancel1()

	select {
	case r1 := <-waiter1Ch:
		if !errors.Is(r1.err, context.Canceled) {
			t.Fatalf("waiter 1 expected context.Canceled, got %v", r1.err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("waiter 1 did not unblock promptly on context cancellation")
	}

	// Release upstream; leader and waiter 2 must both succeed with only 1 upstream call.
	close(releaseReq)
	for name, ch := range map[string]chan result{"leader": leaderCh, "waiter2": waiter2Ch} {
		select {
		case r := <-ch:
			if r.err != nil || r.list == nil {
				t.Fatalf("%s expected success, got list=%v err=%v", name, r.list, r.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not complete after leader released", name)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 coalesced SOAP request, got %d", hits.Load())
	}
}

func TestAvisosSingleflightWaiterCancelDoesNotCancelLeader(t *testing.T) {
	reqStarted := make(chan struct{}, 1)
	releaseReq := make(chan struct{})
	var hits atomic.Int32

	sampleHTML := `<div class="tab-pane"><h2 class="warning-title">Avís L1</h2><div class="warning-detail">Desviament temporal</div></div>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case reqStarted <- struct{}{}:
		default:
		}
		select {
		case <-releaseReq:
		case <-r.Context().Done():
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sampleHTML))
	}))
	defer srv.Close()

	origURL, origIdle, origTotal := avisosFetchURL, avisosIdle, avisosTotal
	avisosFetchURL = srv.URL
	avisosIdle = 3 * time.Second
	avisosTotal = 5 * time.Second
	t.Cleanup(func() {
		avisosFetchURL = origURL
		avisosIdle = origIdle
		avisosTotal = origTotal
	})

	w := newWorld("test-avisos-coalesce")
	defer w.shutdown()

	leaderCh := make(chan []any, 1)
	waiter1Ch := make(chan []any, 1)
	waiter2Ch := make(chan []any, 1)

	go func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		leaderCh <- w.tracker.fetchAvisos(context.Background())
	}()
	<-reqStarted

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	go func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		waiter1Ch <- w.tracker.fetchAvisos(ctx1)
	}()
	go func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		waiter2Ch <- w.tracker.fetchAvisos(context.Background())
	}()

	time.Sleep(40 * time.Millisecond)
	cancel1()

	select {
	case <-waiter1Ch:
	case <-time.After(1 * time.Second):
		t.Fatal("avisos waiter 1 did not unblock promptly on context cancellation")
	}

	close(releaseReq)
	for name, ch := range map[string]chan []any{"leader": leaderCh, "waiter2": waiter2Ch} {
		select {
		case res := <-ch:
			if len(res) != 1 {
				t.Fatalf("%s expected 1 parsed aviso, got %d", name, len(res))
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not complete after leader released", name)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 coalesced avisos request, got %d", hits.Load())
	}
}

func TestWalkRouterSingleflightWaiterCancelDoesNotCancelLeader(t *testing.T) {
	reqStarted := make(chan struct{}, 1)
	releaseReq := make(chan struct{})
	var hits atomic.Int32

	orsJSON := `{"features":[{"properties":{"summary":{"distance":120,"duration":95}},"geometry":{"type":"LineString","coordinates":[[2.44,41.53],[2.441,41.531]]}}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case reqStarted <- struct{}{}:
		default:
		}
		select {
		case <-releaseReq:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(orsJSON))
	}))
	defer srv.Close()

	pr := &pedestrianRouter{
		url:      srv.URL,
		timeout:  3 * time.Second,
		maxEntry: 32,
		cache:    map[string]*walkCacheEntry{},
		pending:  map[string]*walkFlight{},
	}
	from := []float64{41.530, 2.440}
	to := []float64{41.531, 2.441}

	type result struct {
		wr  *walkResult
		err error
	}
	leaderCh := make(chan result, 1)
	waiter1Ch := make(chan result, 1)
	waiter2Ch := make(chan result, 1)

	go func() {
		wr, err := pr.route(context.Background(), from, to, 80, &walkBudget{remaining: 2})
		leaderCh <- result{wr, err}
	}()
	<-reqStarted

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	go func() {
		wr, err := pr.route(ctx1, from, to, 80, &walkBudget{remaining: 2})
		waiter1Ch <- result{wr, err}
	}()
	go func() {
		wr, err := pr.route(context.Background(), from, to, 80, &walkBudget{remaining: 2})
		waiter2Ch <- result{wr, err}
	}()

	time.Sleep(40 * time.Millisecond)
	cancel1()

	select {
	case r1 := <-waiter1Ch:
		if !errors.Is(r1.err, context.Canceled) {
			t.Fatalf("walk waiter 1 expected context.Canceled, got %v", r1.err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("walk waiter 1 did not unblock promptly on context cancellation")
	}

	close(releaseReq)
	for name, ch := range map[string]chan result{"leader": leaderCh, "waiter2": waiter2Ch} {
		select {
		case r := <-ch:
			if r.err != nil || r.wr == nil || r.wr.source != "openrouteservice" {
				t.Fatalf("%s expected openrouteservice result, got wr=%+v err=%v", name, r.wr, r.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not complete after leader released", name)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 coalesced ORS request, got %d", hits.Load())
	}
}

func TestOutboundFetchersCancelImmediatelyOnParentContextCancel(t *testing.T) {
	newHangingServer := func() (*httptest.Server, chan struct{}, func()) {
		started := make(chan struct{}, 1)
		stop := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				_, _ = readBoundedBody(r.Body, 4096)
			}
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-stop:
			}
		}))
		cleanup := func() {
			close(stop)
			srv.Close()
		}
		return srv, started, cleanup
	}

	t.Run("hFgcAccessibility", func(t *testing.T) {
		srv, started, cleanup := newHangingServer()
		defer cleanup()

		origURL := fgcAccessBaseURL
		fgcAccessBaseURL = srv.URL + "?limit=1"
		fgcAccessMu.Lock()
		origCache := fgcAccessCache
		fgcAccessCache = map[string]fgcAccessEntry{}
		fgcAccessMu.Unlock()
		t.Cleanup(func() {
			fgcAccessBaseURL = origURL
			fgcAccessMu.Lock()
			fgcAccessCache = origCache
			fgcAccessMu.Unlock()
		})

		reqCtx, cancel := context.WithCancel(context.Background())
		req := httptest.NewRequest("GET", "/api/fgc/accessibility?from=PlCat&to=Sarria", nil).WithContext(reqCtx)
		q := &xreq{r: req, query: parseQuery("from=PlCat&to=Sarria")}
		res := newXres(httptest.NewRecorder(), q)

		done := make(chan error, 1)
		go func() {
			var s Server
			done <- s.hFgcAccessibility(q, res)
		}()
		<-started
		cancel()

		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("hFgcAccessibility did not return promptly after request context cancellation")
		}
	})

	t.Run("searchStreets", func(t *testing.T) {
		srv, started, cleanup := newHangingServer()
		defer cleanup()

		origURL := photonBaseURL
		photonBaseURL = srv.URL + "/"
		t.Cleanup(func() { photonBaseURL = origURL })

		g := &streetGeocoderT{cache: map[string]*geocodeEntry{}}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan []*Obj, 1)
		go func() {
			done <- g.searchStreets(ctx, "La Riera", 4, nil)
		}()
		<-started
		cancel()

		select {
		case got := <-done:
			if len(got) != 0 {
				t.Fatalf("expected empty list on cancel, got %d", len(got))
			}
		case <-time.After(1 * time.Second):
			t.Fatal("searchStreets did not return promptly after context cancellation")
		}
	})

	t.Run("fetchRoute", func(t *testing.T) {
		srv, started, cleanup := newHangingServer()
		defer cleanup()

		pr := &pedestrianRouter{url: srv.URL, timeout: 10 * time.Second}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := pr.fetchRoute(ctx, []float64{41.53, 2.44}, []float64{41.54, 2.45})
			done <- err
		}()
		<-started
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got %v", err)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("fetchRoute did not return promptly after context cancellation")
		}
	})

	t.Run("fetchTimetablePage", func(t *testing.T) {
		srv, started, cleanup := newHangingServer()
		defer cleanup()

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := fetchTimetablePage(ctx, srv.URL+"/timetable")
			done <- err
		}()
		<-started
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got %v", err)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("fetchTimetablePage did not return promptly after context cancellation")
		}
	})

	t.Run("readInputBytes", func(t *testing.T) {
		srv, started, cleanup := newHangingServer()
		defer cleanup()

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := readInputBytes(ctx, srv.URL+"/feed.pb")
			done <- err
		}()
		<-started
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got %v", err)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("readInputBytes did not return promptly after context cancellation")
		}
	})
}

func TestWorldShutdownCancelsInFlightSiriAndAvisos(t *testing.T) {
	siriStarted := make(chan struct{}, 1)
	avisosStarted := make(chan struct{}, 1)
	stop := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			_, _ = readBoundedBody(r.Body, 8192)
		}
		if strings.Contains(r.URL.Path, "SiriWS") {
			select {
			case siriStarted <- struct{}{}:
			default:
			}
		} else {
			select {
			case avisosStarted <- struct{}{}:
			default:
			}
		}
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	defer func() {
		close(stop)
		srv.Close()
	}()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	origURL, origIdle, origTotal := avisosFetchURL, avisosIdle, avisosTotal
	avisosFetchURL = srv.URL + "/ca/avisos"
	avisosIdle = 10 * time.Second
	avisosTotal = 20 * time.Second
	t.Cleanup(func() {
		avisosFetchURL = origURL
		avisosIdle = origIdle
		avisosTotal = origTotal
	})

	w := newWorld("test-shutdown")
	w.siri.scheme = "http"
	w.siri.hostname = u.Host
	w.siri.path = "/Siri/SiriWS.asmx"
	w.siri.idleTimeout = 10 * time.Second
	w.siri.totalTimeout = 20 * time.Second

	siriDone := make(chan struct{})
	avisosDone := make(chan struct{})

	go func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		_, _ = w.siri.getLiveVehicles("1")
		close(siriDone)
	}()
	go func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		_ = w.tracker.fetchAvisos(w.context())
		close(avisosDone)
	}()

	<-siriStarted
	<-avisosStarted

	start := time.Now()
	w.shutdown()

	select {
	case <-siriDone:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("in-flight SIRI request did not abort promptly on world shutdown")
	}
	select {
	case <-avisosDone:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("in-flight avisos request did not abort promptly on world shutdown")
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("shutdown took too long: %v", elapsed)
	}
}
