package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func resetFgcMetaTestState(t *testing.T, accessURL, ridershipURL string) {
	t.Helper()
	origAccess := fgcAccessBaseURL
	origRidership := fgcRidershipBaseURL
	origRidershipLive := fgcRidershipLive.Swap(nil)
	origTransport := rtHTTP.Transport
	rtHTTP.Transport = http.DefaultTransport

	if accessURL != "" {
		fgcAccessBaseURL = accessURL
	}
	if ridershipURL != "" {
		fgcRidershipBaseURL = ridershipURL
	}
	fgcAccessMu.Lock()
	fgcAccessCache = map[string]fgcAccessEntry{}
	fgcAccessFlights = map[string]*fgcAccessFlight{}
	fgcAccessMu.Unlock()
	upstreamGuard.reset(fgcMetaBackoffKey)

	t.Cleanup(func() {
		rtHTTP.Transport = origTransport
		fgcAccessBaseURL = origAccess
		fgcRidershipBaseURL = origRidership
		fgcRidershipLive.Store(origRidershipLive)
		fgcAccessMu.Lock()
		fgcAccessCache = map[string]fgcAccessEntry{}
		fgcAccessFlights = map[string]*fgcAccessFlight{}
		fgcAccessMu.Unlock()
		upstreamGuard.reset(fgcMetaBackoffKey)
	})
}

func withUpstreamGuardClock(t *testing.T, start time.Time) func(time.Duration) {
	t.Helper()
	now := start
	var clockMu sync.Mutex

	upstreamGuard.mu.Lock()
	origNow := upstreamGuard.nowFn
	upstreamGuard.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	upstreamGuard.mu.Unlock()

	t.Cleanup(func() {
		upstreamGuard.mu.Lock()
		upstreamGuard.nowFn = origNow
		upstreamGuard.mu.Unlock()
	})
	return func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}
}

func makeFgcAccessReq(ctx context.Context, from, to string) (*xreq, *xres, *httptest.ResponseRecorder) {
	req := httptest.NewRequest(http.MethodGet, "/api/fgc/accessibility", nil).WithContext(ctx)
	q := &xreq{
		r:        req,
		method:   http.MethodGet,
		pathname: "/api/fgc/accessibility",
		query:    O("from", from, "to", to),
	}
	rec := httptest.NewRecorder()
	res := newXres(rec, q)
	return q, res, rec
}

func TestFgcAccessibilityReleasesServerLockDuringSlowUpstream(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"linea":"S1","solucion_1":"Ascensor directe andana 1"}]}`))
	}))
	defer ts.Close()

	resetFgcMetaTestState(t, ts.URL+"?limit=1", "")

	s := &Server{w: &World{}}
	q, res, rec := makeFgcAccessReq(context.Background(), "Pl. Catalunya", "Gràcia")

	handlerDone := make(chan error, 1)
	go func() {
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		handlerDone <- s.hFgcAccessibility(q, res)
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for slow upstream request to start")
	}

	// Prove another goroutine (e.g. concurrent API handler, SSE ping, or worker FLEET_UPDATE)
	// can acquire s.w.mu immediately while hFgcAccessibility is waiting on the slow upstream.
	lockAcquired := make(chan struct{})
	go func() {
		s.w.mu.Lock()
		s.w.mu.Unlock()
		close(lockAcquired)
	}()

	select {
	case <-lockAcquired:
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("s.w.mu remained blocked while /api/fgc/accessibility waited on slow upstream")
	}

	close(release)
	if err := <-handlerDone; err != nil {
		t.Fatalf("hFgcAccessibility returned error: %v", err)
	}
	if err := res.flush(); err != nil {
		t.Fatalf("res.flush: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	if payload["success"] != true || payload["found"] != true || payload["line"] != "S1" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

func TestFgcAccessibilityCancelUnblocksBeforeTimeout(t *testing.T) {
	entered := make(chan struct{})
	upstreamCanceled := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(upstreamCanceled)
	}))
	defer ts.Close()

	resetFgcMetaTestState(t, ts.URL+"?limit=1", "")

	s := &Server{w: &World{}}
	reqCtx, cancel := context.WithCancel(context.Background())
	q, res, _ := makeFgcAccessReq(reqCtx, "Pl. Catalunya", "Sarrià")

	start := time.Now()
	done := make(chan error, 1)
	go func() {
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		done <- s.hFgcAccessibility(q, res)
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for upstream request")
	}

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("hFgcAccessibility error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("hFgcAccessibility did not unblock promptly on request cancellation")
	}
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatalf("hFgcAccessibility took too long after cancel: %v", elapsed)
	}

	select {
	case <-upstreamCanceled:
	case <-time.After(time.Second):
		t.Fatal("upstream request was not cancelled after the last waiter disconnected")
	}

	// Caller cancellation must not trip upstreamGuard cooldown.
	if upstreamGuard.inCooldown(fgcMetaBackoffKey) {
		t.Fatal("caller cancellation should not activate upstreamGuard cooldown")
	}
}

func TestFgcAccessibilitySingleflightCoalescesAndDetachesContext(t *testing.T) {
	var calls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			t.Errorf("upstream flight was cancelled while waiters were still active")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"linea":"L6","solucion_1":"Rampa i ascensor"}]}`))
	}))
	defer ts.Close()

	resetFgcMetaTestState(t, ts.URL+"?limit=1", "")

	type result struct {
		instr string
		line  string
		found bool
	}

	// Start waiter 1 with a cancellable context.
	c1Ctx, cancel1 := context.WithCancel(context.Background())
	w1Done := make(chan result, 1)
	go func() {
		instr, line, ok := fgcAccessibleItinerary(c1Ctx, "Pl. Catalunya", "Gràcia")
		w1Done <- result{instr, line, ok}
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		cancel1()
		t.Fatal("timed out waiting for initial singleflight request")
	}

	// Join 3 more concurrent waiters with varying case/whitespace for the same normalized key.
	const remainingWaiters = 3
	results := make(chan result, remainingWaiters)
	pairs := [][2]string{
		{"pl. catalunya", "gràcia"},
		{"  PL. CATALUNYA  ", "  GRÀCIA "},
		{"Pl. Catalunya", "Gràcia"},
	}
	for _, p := range pairs {
		go func(from, to string) {
			instr, line, ok := fgcAccessibleItinerary(context.Background(), from, to)
			results <- result{instr, line, ok}
		}(p[0], p[1])
	}

	// Wait until all 4 waiters are registered on the shared flight.
	deadline := time.Now().Add(2 * time.Second)
	for {
		fgcAccessMu.Lock()
		f := fgcAccessFlights["PL. CATALUNYA->GRÀCIA"]
		w := 0
		if f != nil {
			w = f.waiters
		}
		fgcAccessMu.Unlock()
		if w == 1+remainingWaiters {
			break
		}
		if time.Now().After(deadline) {
			close(release)
			t.Fatalf("expected %d waiters on shared flight, got %d", 1+remainingWaiters, w)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Cancel waiter 1: it must unblock immediately without aborting the upstream flight.
	cancel1()
	select {
	case r := <-w1Done:
		if r.found {
			t.Fatalf("cancelled waiter unexpectedly got found=true: %+v", r)
		}
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("cancelled waiter did not unblock immediately")
	}

	// Complete the upstream request and verify all remaining waiters receive the result.
	close(release)
	for i := 0; i < remainingWaiters; i++ {
		select {
		case r := <-results:
			if !r.found || r.line != "L6" || r.instr != "Rampa i ascensor" {
				t.Fatalf("waiter %d got unexpected result: %+v", i, r)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for waiter %d", i)
		}
	}

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 upstream HTTP request, got %d", got)
	}

	// Subsequent call must hit cache without making another upstream request.
	instr, line, ok := fgcAccessibleItinerary(context.Background(), "Pl. Catalunya", "Gràcia")
	if !ok || line != "L6" || instr != "Rampa i ascensor" {
		t.Fatalf("cached lookup failed: ok=%v line=%q instr=%q", ok, line, instr)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected cache hit with 1 total upstream call, got %d", got)
	}
}

func TestFgcAccessibility429RetryAfterActivatesSharedCooldown(t *testing.T) {
	var accessCalls atomic.Int32
	var ridershipCalls atomic.Int32
	var return429 atomic.Bool
	return429.Store(true)

	accessSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accessCalls.Add(1)
		if return429.Load() {
			w.Header().Set("Retry-After", "45")
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"linea":"S2","solucion_1":"Accés adaptat"}]}`))
	}))
	defer accessSrv.Close()

	ridershipSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ridershipCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"any":"2024","linia":"BV","estacio":"GRÀCIA","total":1000}]}`))
	}))
	defer ridershipSrv.Close()

	resetFgcMetaTestState(t, accessSrv.URL+"?limit=1", ridershipSrv.URL+"?limit=100")
	baseNow := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	advanceClock := withUpstreamGuardClock(t, baseNow)

	// 1. Trigger 429 with Retry-After: 45 on accessibility fetcher.
	if _, _, ok := fgcAccessibleItinerary(context.Background(), "Gràcia", "Sant Cugat"); ok {
		t.Fatal("expected found=false on HTTP 429")
	}
	if !upstreamGuard.inCooldown(fgcMetaBackoffKey) {
		t.Fatal("expected upstreamGuard cooldown to activate on HTTP 429")
	}
	if rem := upstreamGuard.cooldownRemaining(fgcMetaBackoffKey); rem < 45*time.Second {
		t.Fatalf("cooldownRemaining = %v, want >= 45s", rem)
	}

	// 2. Subsequent accessibility and ridership fetches during cooldown must be suppressed.
	if _, _, ok := fgcAccessibleItinerary(context.Background(), "Gràcia", "Sant Cugat"); ok {
		t.Fatal("expected found=false during active cooldown")
	}
	refreshFgcRidership(context.Background(), "")
	if accessCalls.Load() != 1 {
		t.Fatalf("expected cooldown to suppress accessibility fetch (calls=1), got %d", accessCalls.Load())
	}
	if ridershipCalls.Load() != 0 {
		t.Fatalf("expected shared cooldown to suppress ridership fetch (calls=0), got %d", ridershipCalls.Load())
	}

	// 3. Advance clock past cooldown and allow HTTP 200; verify transient 429 was not negatively cached.
	return429.Store(false)
	advanceClock(46 * time.Second)

	instr, line, ok := fgcAccessibleItinerary(context.Background(), "Gràcia", "Sant Cugat")
	if !ok || line != "S2" || instr != "Accés adaptat" {
		t.Fatalf("expected fetch to succeed after cooldown expiry, got ok=%v line=%q instr=%q", ok, line, instr)
	}
	if accessCalls.Load() != 2 {
		t.Fatalf("expected 2 total accessibility calls after cooldown expiry, got %d", accessCalls.Load())
	}
	if upstreamGuard.inCooldown(fgcMetaBackoffKey) {
		t.Fatal("expected recordSuccess to clear upstreamGuard cooldown")
	}
}

func TestFgcRidership429StopsPaginationAndActivatesSharedCooldown(t *testing.T) {
	var ridershipCalls atomic.Int32
	var accessCalls atomic.Int32
	var failPage1 atomic.Bool
	failPage1.Store(true)

	// Build a full 100-row page so refreshFgcRidership attempts page 1 (offset=100).
	var rows100 strings.Builder
	rows100.WriteString(`{"results":[`)
	for i := 0; i < 100; i++ {
		if i > 0 {
			rows100.WriteByte(',')
		}
		fmt.Fprintf(&rows100, `{"any":"2024","linia":"BV","estacio":"EST_%03d","total":%d}`, i, 1000+i)
	}
	rows100.WriteString(`]}`)
	page0Body := []byte(rows100.String())

	ridershipSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ridershipCalls.Add(1)
		offset := r.URL.Query().Get("offset")
		if offset == "" {
			w.Header().Set("Content-Type", "application/json")
			if failPage1.Load() {
				_, _ = w.Write(page0Body)
			} else {
				_, _ = w.Write([]byte(`{"results":[{"any":"2024","linia":"BV","estacio":"GRÀCIA","total":3251842}]}`))
			}
			return
		}
		if offset == "100" && failPage1.Load() {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		t.Errorf("unexpected pagination request after 429: offset=%q", offset)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ridershipSrv.Close()

	accessSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accessCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"linea":"S1","solucion_1":"OK"}]}`))
	}))
	defer accessSrv.Close()

	resetFgcMetaTestState(t, accessSrv.URL+"?limit=1", ridershipSrv.URL+"?limit=100")
	baseNow := time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC)
	advanceClock := withUpstreamGuardClock(t, baseNow)

	// Page 0 succeeds (100 rows), page 1 returns 429 with Retry-After: 60 -> pagination stops immediately.
	refreshFgcRidership(context.Background(), "")
	if got := ridershipCalls.Load(); got != 2 {
		t.Fatalf("expected pagination to stop at page 1 (2 calls), got %d", got)
	}
	if !upstreamGuard.inCooldown(fgcMetaBackoffKey) {
		t.Fatal("expected upstreamGuard cooldown to activate after ridership 429")
	}
	if rem := upstreamGuard.cooldownRemaining(fgcMetaBackoffKey); rem < 60*time.Second {
		t.Fatalf("cooldownRemaining = %v, want >= 60s", rem)
	}

	// Both accessibility and subsequent ridership calls must be suppressed during cooldown.
	if _, _, ok := fgcAccessibleItinerary(context.Background(), "Pl. Catalunya", "Terrassa"); ok {
		t.Fatal("expected accessibility lookup to be suppressed during shared cooldown")
	}
	if accessCalls.Load() != 0 {
		t.Fatalf("expected 0 accessibility upstream calls during shared cooldown, got %d", accessCalls.Load())
	}
	fgcRidershipLive.Store(nil)
	refreshFgcRidership(context.Background(), "")
	if got := ridershipCalls.Load(); got != 2 {
		t.Fatalf("expected ridership refresh to be suppressed during cooldown (calls=2), got %d", got)
	}

	// Advance clock past cooldown -> ridership fetch succeeds and clears cooldown.
	failPage1.Store(false)
	advanceClock(61 * time.Second)

	refreshFgcRidership(context.Background(), "")
	if got := ridershipCalls.Load(); got != 3 {
		t.Fatalf("expected ridership fetch to resume after cooldown (calls=3), got %d", got)
	}
	if upstreamGuard.inCooldown(fgcMetaBackoffKey) {
		t.Fatal("expected successful ridership fetch to clear cooldown")
	}
	r, ok := fgcStationRidership("Gràcia")
	if !ok || r.Total != 3251842 {
		t.Fatalf("unexpected ridership after recovery: ok=%v r=%+v", ok, r)
	}
}

func TestFgcAccessibilityRateLimiterBucket(t *testing.T) {
	l := newAPILimiter()
	if l.fgcAccessLimit != 30 {
		t.Fatalf("expected default fgcAccessLimit=30, got %d", l.fgcAccessLimit)
	}
	const ip = "198.51.100.42"
	for i := 0; i < l.fgcAccessLimit; i++ {
		if retry := l.allow("GET", "/api/fgc/accessibility", ip); retry != 0 {
			t.Fatalf("fgc accessibility request %d unexpectedly limited (retry=%d)", i+1, retry)
		}
	}
	if retry := l.allow("GET", "/api/fgc/accessibility", ip); retry == 0 {
		t.Fatal("expected /api/fgc/accessibility to be rate limited after fgcAccessLimit requests")
	}
	// Unrelated general API routes and /api/fgc/ridership remain allowed up to l.limit.
	if retry := l.allow("GET", "/api/lines", ip); retry != 0 {
		t.Fatalf("expected /api/lines to remain allowed after fgc accessibility exhaustion, got retry=%d", retry)
	}
	if retry := l.allow("GET", "/api/fgc/ridership", ip); retry != 0 {
		t.Fatalf("expected /api/fgc/ridership to remain allowed after fgc accessibility exhaustion, got retry=%d", retry)
	}
}

func TestFgcAccessibilityNilWorldSafe(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"linea":"L7","solucion_1":"Ascensor disponible"}]}`))
	}))
	defer ts.Close()

	resetFgcMetaTestState(t, ts.URL+"?limit=1", "")

	s := &Server{} // s.w == nil
	q, res, rec := makeFgcAccessReq(context.Background(), "Pl. Catalunya", "Av. Tibidabo")
	if err := s.hFgcAccessibility(q, res); err != nil {
		t.Fatalf("hFgcAccessibility with nil world returned error: %v", err)
	}
	if err := res.flush(); err != nil {
		t.Fatalf("res.flush: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestFgcAccessibilityRejectsInvalidStationInputs(t *testing.T) {
	var upstreamCalls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer ts.Close()

	resetFgcMetaTestState(t, ts.URL+"?limit=1", "")
	s := &Server{}

	cases := []struct {
		name string
		from string
		to   string
	}{
		{name: "backslash_breakout", from: `A\`, to: " OR 1=1"},
		{name: "backslash_quote_breakout", from: `A\" OR 1=1`, to: "B"},
		{name: "double_quote_injection", from: `Gràcia" OR 1=1`, to: "Sarrià"},
		{name: "equals_operator", from: "Pl. Catalunya", to: "1=1"},
		{name: "semicolon", from: "Pl. Catalunya;DROP", to: "Gràcia"},
		{name: "control_nul", from: "Pl.\x00Catalunya", to: "Gràcia"},
		{name: "control_newline", from: "Pl. Catalunya\n", to: "Gràcia"},
		{name: "control_leading_tab", from: "\tPl. Catalunya", to: "Gràcia"},
		{name: "control_cr", from: "Pl. Catalunya", to: "Gràcia\r"},
		{name: "invalid_utf8", from: "Pl.\xffCatalunya", to: "Gràcia"},
		{name: "oversized_ascii", from: strings.Repeat("A", fgcStationMaxRunes+1), to: "Gràcia"},
		{name: "oversized_multibyte", from: "Gràcia", to: strings.Repeat("à", fgcStationMaxRunes+1)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Handler must reject with HTTP 400 and make zero upstream calls.
			for attempt := 0; attempt < 2; attempt++ {
				q, res, rec := makeFgcAccessReq(context.Background(), tc.from, tc.to)
				if err := s.hFgcAccessibility(q, res); err != nil {
					t.Fatalf("hFgcAccessibility returned error: %v", err)
				}
				if err := res.flush(); err != nil {
					t.Fatalf("res.flush: %v", err)
				}
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("attempt %d: status = %d, want 400 (body=%s)", attempt+1, rec.Code, rec.Body.String())
				}
				var payload map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
					t.Fatalf("invalid JSON response: %v", err)
				}
				if payload["success"] != false {
					t.Fatalf("expected success=false, got %+v", payload)
				}
			}

			// Direct helper call must also reject without touching upstream.
			if instr, line, ok := fgcAccessibleItinerary(context.Background(), tc.from, tc.to); ok || instr != "" || line != "" {
				t.Fatalf("fgcAccessibleItinerary accepted invalid input: ok=%v line=%q instr=%q", ok, line, instr)
			}
		})
	}

	if got := upstreamCalls.Load(); got != 0 {
		t.Fatalf("expected 0 upstream calls for invalid inputs, got %d", got)
	}
}

func TestFgcAccessibilityAllowsValidCatalanStationNames(t *testing.T) {
	var seenWhere []string
	var mu sync.Mutex
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenWhere = append(seenWhere, r.URL.Query().Get("where"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"linea":"S1","solucion_1":"Ascensor disponible"}]}`))
	}))
	defer ts.Close()

	resetFgcMetaTestState(t, ts.URL+"?limit=1", "")
	s := &Server{}

	maxValid := strings.Repeat("à", fgcStationMaxRunes)
	cases := []struct {
		name string
		from string
		to   string
	}{
		{name: "catalan_accents_and_period", from: "Pl. Catalunya", to: "Gràcia"},
		{name: "apostrophe_and_abbreviation", from: "L'Hospitalet Av. Carrilet", to: "Sarrià"},
		{name: "typographic_apostrophe", from: "L\u2019Hospitalet Av. Carrilet", to: "Pl. Espanya"},
		{name: "middle_dot_and_hyphen", from: "Col\u00b7legi - Sant Boi", to: "Molí Nou-Ciutat Cooperativa"},
		{name: "slash_and_parentheses", from: "Europa / Fira", to: "Universitat Autònoma (UAB)"},
		{name: "digits_and_spaces", from: "  Sant Vicenç dels Horts 2  ", to: "Martorell Enllaç"},
		{name: "exact_max_runes", from: maxValid, to: "Sarrià"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, res, rec := makeFgcAccessReq(context.Background(), tc.from, tc.to)
			if err := s.hFgcAccessibility(q, res); err != nil {
				t.Fatalf("hFgcAccessibility returned error: %v", err)
			}
			if err := res.flush(); err != nil {
				t.Fatalf("res.flush: %v", err)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
			}
			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("invalid JSON response: %v", err)
			}
			if payload["success"] != true || payload["found"] != true {
				t.Fatalf("unexpected payload: %+v", payload)
			}
		})
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seenWhere) != len(cases) {
		t.Fatalf("expected %d upstream queries, got %d", len(cases), len(seenWhere))
	}
}

func TestFetchFgcAccessibleItineraryEscapesBackslashesBeforeQuotes(t *testing.T) {
	var seenWhere []string
	var mu sync.Mutex
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenWhere = append(seenWhere, r.URL.Query().Get("where"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer ts.Close()

	resetFgcMetaTestState(t, ts.URL+"?limit=1", "")

	if _, ok := fetchFgcAccessibleItinerary(context.Background(), `A\`, `OR 1=1`); !ok {
		t.Fatal("expected cacheable result for first direct fetch")
	}
	if _, ok := fetchFgcAccessibleItinerary(context.Background(), `A\" OR 1=1`, `B`); !ok {
		t.Fatal("expected cacheable result for second direct fetch")
	}

	mu.Lock()
	defer mu.Unlock()
	want := []string{
		`origen="A\\" AND destino="OR 1=1"`,
		`origen="A\\\" OR 1=1" AND destino="B"`,
	}
	if len(seenWhere) != len(want) {
		t.Fatalf("got %d queries, want %d", len(seenWhere), len(want))
	}
	for i := range want {
		if seenWhere[i] != want[i] {
			t.Fatalf("query[%d] = %q, want %q", i, seenWhere[i], want[i])
		}
	}
}

func TestFgcAccessibilityNegativeCachesUpstream400(t *testing.T) {
	var calls atomic.Int32
	var return400 atomic.Bool
	return400.Store(true)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if return400.Load() {
			http.Error(w, "bad odsql query", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"linea":"S1","solucion_1":"Ascensor operatiu"}]}`))
	}))
	defer ts.Close()

	resetFgcMetaTestState(t, ts.URL+"?limit=1", "")

	// First request hits upstream and receives HTTP 400 -> negative-cached for short TTL.
	if _, _, ok := fgcAccessibleItinerary(context.Background(), "Pl. Catalunya", "Terrassa"); ok {
		t.Fatal("expected found=false on upstream HTTP 400")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 upstream call, got %d", got)
	}
	if upstreamGuard.inCooldown(fgcMetaBackoffKey) {
		t.Fatal("HTTP 400 should not trip shared upstreamGuard cooldown")
	}

	// Second identical request must hit the short-TTL negative cache without calling upstream.
	if _, _, ok := fgcAccessibleItinerary(context.Background(), "Pl. Catalunya", "Terrassa"); ok {
		t.Fatal("expected found=false from negative cache")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected negative cache hit (1 total upstream call), got %d", got)
	}

	// Verify entry uses the shorter bad-request TTL and retries once expired.
	const cacheKey = "PL. CATALUNYA->TERRASSA"
	fgcAccessMu.Lock()
	entry, exists := fgcAccessCache[cacheKey]
	if !exists {
		fgcAccessMu.Unlock()
		t.Fatalf("expected %q to be present in fgcAccessCache", cacheKey)
	}
	if entry.ttl != fgcAccessBadReqCacheTTL {
		fgcAccessMu.Unlock()
		t.Fatalf("cache entry ttl = %v, want %v", entry.ttl, fgcAccessBadReqCacheTTL)
	}
	entry.at = time.Now().Add(-fgcAccessBadReqCacheTTL - time.Second)
	fgcAccessCache[cacheKey] = entry
	fgcAccessMu.Unlock()

	return400.Store(false)
	instr, line, ok := fgcAccessibleItinerary(context.Background(), "Pl. Catalunya", "Terrassa")
	if !ok || line != "S1" || instr != "Ascensor operatiu" {
		t.Fatalf("expected retry after negative cache expiry to succeed, got ok=%v line=%q instr=%q", ok, line, instr)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 2 total upstream calls after negative cache expiry, got %d", got)
	}
}

func TestHFgcRidership(t *testing.T) {
	resetFgcMetaTestState(t, "", "")
	s := &Server{}

	call := func(limitParam any) (int, string, map[string]any) {
		t.Helper()
		query := O()
		if limitParam != nil {
			query.Set("limit", limitParam)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/fgc/ridership", nil)
		q := &xreq{r: req, method: http.MethodGet, pathname: "/api/fgc/ridership", query: query}
		rec := httptest.NewRecorder()
		res := newXres(rec, q)
		if err := s.hFgcRidership(q, res); err != nil {
			t.Fatalf("hFgcRidership error: %v", err)
		}
		if err := res.flush(); err != nil {
			t.Fatalf("res.flush: %v", err)
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		return rec.Code, rec.Header().Get("Cache-Control"), payload
	}

	// Empty cache returns 0 stations.
	code, cc, payload := call(nil)
	if code != http.StatusOK || cc != "public, max-age=3600" {
		t.Fatalf("empty: code=%d cc=%q", code, cc)
	}
	if payload["success"] != true || payload["count"] != float64(0) {
		t.Fatalf("unexpected empty payload: %+v", payload)
	}

	// Populated cache with tie on Total to verify deterministic station-name sorting and limit clamping.
	fgcRidershipLive.Store(&fgcRidershipCache{
		FetchedAt: time.Now(),
		ByStation: map[string]fgcRidership{
			"pl. catalunya": {Station: "Pl. Catalunya", Line: "BV", Year: "2024", Total: 9000000},
			"gracia":        {Station: "Gràcia", Line: "BV", Year: "2024", Total: 3000000},
			"provença":      {Station: "Provença", Line: "BV", Year: "2024", Total: 3000000},
		},
	})

	// Explicit valid limit=2.
	code, _, payload = call("2")
	if code != http.StatusOK || payload["count"] != float64(2) {
		t.Fatalf("limit=2: code=%d payload=%+v", code, payload)
	}
	stations := payload["stations"].([]any)
	first := stations[0].(map[string]any)
	second := stations[1].(map[string]any)
	if first["station"] != "Pl. Catalunya" || second["station"] != "Gràcia" {
		t.Fatalf("unexpected top-2 order: %+v", stations)
	}

	// Invalid / out-of-range limits fall back to default (20) and return all 3 stations.
	for _, bad := range []any{"0", "-5", "201", "abc"} {
		_, _, p := call(bad)
		if p["count"] != float64(3) {
			t.Fatalf("limit=%v: count=%v, want 3", bad, p["count"])
		}
	}
}

func TestRefreshFgcRidershipPaths(t *testing.T) {
	t.Run("fresh cache skips fetch", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
		}))
		defer srv.Close()
		resetFgcMetaTestState(t, "", srv.URL+"?limit=100")

		fgcRidershipLive.Store(&fgcRidershipCache{
			FetchedAt: time.Now(),
			ByStation: map[string]fgcRidership{"gracia": {Station: "Gràcia", Total: 100}},
		})
		refreshFgcRidership(context.Background(), "")
		if calls.Load() != 0 {
			t.Fatalf("expected 0 calls when cache is fresh, got %d", calls.Load())
		}
	})

	t.Run("page-zero fetch error, parse error, and empty results keep prior state", func(t *testing.T) {
		var mode atomic.Int32 // 0=500, 1=bad json, 2=empty results
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch mode.Load() {
			case 0:
				http.Error(w, "boom", http.StatusInternalServerError)
			case 1:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{not-json`))
			default:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"results":[]}`))
			}
		}))
		defer srv.Close()
		resetFgcMetaTestState(t, "", srv.URL+"?limit=100")

		outPath := filepath.Join(t.TempDir(), "fgc_ridership.json")
		// Mode 0: HTTP 500
		refreshFgcRidership(context.Background(), outPath)
		if fgcRidershipLive.Load() != nil {
			t.Fatal("expected nil cache after HTTP 500")
		}
		upstreamGuard.reset(fgcMetaBackoffKey)

		// Mode 1: malformed JSON
		mode.Store(1)
		refreshFgcRidership(context.Background(), outPath)
		if fgcRidershipLive.Load() != nil {
			t.Fatal("expected nil cache after malformed JSON")
		}

		// Mode 2: empty results
		mode.Store(2)
		refreshFgcRidership(context.Background(), outPath)
		if fgcRidershipLive.Load() != nil {
			t.Fatal("expected nil cache after empty results")
		}
		if _, err := os.Stat(outPath); !os.IsNotExist(err) {
			t.Fatalf("expected no disk file written on empty results, stat err=%v", err)
		}
	})

	t.Run("page-one parse error keeps page-zero rows and writes atomic disk cache", func(t *testing.T) {
		var rows100 strings.Builder
		rows100.WriteString(`{"results":[`)
		for i := 0; i < 100; i++ {
			if i > 0 {
				rows100.WriteByte(',')
			}
			fmt.Fprintf(&rows100, `{"any":"2024","linia":"BV","estacio":"ST_%03d","total":%d}`, i, 500+i)
		}
		rows100.WriteString(`]}`)
		page0 := []byte(rows100.String())

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("offset") == "" {
				_, _ = w.Write(page0)
				return
			}
			_, _ = w.Write([]byte(`{"results":[broken`))
		}))
		defer srv.Close()
		resetFgcMetaTestState(t, "", srv.URL+"?limit=100")

		outPath := filepath.Join(t.TempDir(), "fgc_ridership.json")
		refreshFgcRidership(context.Background(), outPath)

		snap := fgcRidershipLive.Load()
		if snap == nil || len(snap.ByStation) != 100 {
			t.Fatalf("expected 100 stations from page 0, got %+v", snap)
		}
		raw, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatalf("expected atomic cache file written: %v", err)
		}
		var disk fgcRidershipCache
		if err := json.Unmarshal(raw, &disk); err != nil || len(disk.ByStation) != 100 {
			t.Fatalf("invalid disk cache: err=%v len=%d", err, len(disk.ByStation))
		}
	})
}

func TestStartFgcRidershipSyncPreloadTickerAndShutdown(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"results":[{"any":"2024","linia":"BV","estacio":"SARRIÀ","total":%d}]}`, 100000+n)
	}))
	defer srv.Close()

	resetFgcMetaTestState(t, "", srv.URL+"?limit=100")
	origEvery := fgcRidershipRefreshEvery
	fgcRidershipRefreshEvery = 10 * time.Millisecond
	t.Cleanup(func() { fgcRidershipRefreshEvery = origEvery })

	// 1. Preload fresh cache from disk: initial refresh skips HTTP.
	dir := t.TempDir()
	diskSnap := fgcRidershipCache{
		FetchedAt: time.Now(),
		ByStation: map[string]fgcRidership{
			foldStationName("Pl. Catalunya"): {Station: "Pl. Catalunya", Line: "BV", Year: "2024", Total: 888888},
		},
	}
	b, err := json.Marshal(diskSnap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fgc_ridership.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	stop := startFgcRidershipSync(dir)
	r, ok := fgcStationRidership("Pl. Catalunya")
	if !ok || r.Total != 888888 {
		stop()
		t.Fatalf("expected disk preload for Pl. Catalunya, got ok=%v r=%+v", ok, r)
	}

	// 2. Clear live cache so the periodic ticker triggers an offline refresh.
	fgcRidershipLive.Store(nil)
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 0 {
		if time.Now().After(deadline) {
			stop()
			t.Fatal("timed out waiting for startFgcRidershipSync ticker refresh")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Wait until refreshed data is published, then verify clean shutdown.
	for {
		if got, ok := fgcStationRidership("Sarrià"); ok && got.Total > 100000 {
			break
		}
		if time.Now().After(deadline) {
			stop()
			t.Fatal("timed out waiting for refreshed ridership station")
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
}

func TestStoreFgcAccessCacheLockedEviction(t *testing.T) {
	resetFgcMetaTestState(t, "", "")
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	fgcAccessMu.Lock()
	defer fgcAccessMu.Unlock()

	// Case 1: At capacity with expired entries -> purge expired entries first.
	for i := 0; i < fgcAccessCacheMax-2; i++ {
		fgcAccessCache[fmt.Sprintf("FRESH_%03d", i)] = fgcAccessEntry{
			at:    now.Add(-time.Duration(i+1) * time.Minute),
			found: true,
		}
	}
	fgcAccessCache["EXPIRED_1"] = fgcAccessEntry{at: now.Add(-fgcAccessCacheTTL - time.Minute), found: true}
	fgcAccessCache["EXPIRED_2"] = fgcAccessEntry{at: now.Add(-fgcAccessCacheTTL - 2*time.Minute), found: true}

	storeFgcAccessCacheLocked("NEW_AFTER_TTL", fgcAccessEntry{at: now, instruction: "OK", found: true})
	if _, ok := fgcAccessCache["EXPIRED_1"]; ok {
		t.Error("expected EXPIRED_1 to be purged")
	}
	if _, ok := fgcAccessCache["EXPIRED_2"]; ok {
		t.Error("expected EXPIRED_2 to be purged")
	}
	if _, ok := fgcAccessCache["NEW_AFTER_TTL"]; !ok {
		t.Error("expected NEW_AFTER_TTL to be stored")
	}
	if len(fgcAccessCache) != fgcAccessCacheMax-1 {
		t.Fatalf("len(fgcAccessCache) = %d, want %d", len(fgcAccessCache), fgcAccessCacheMax-1)
	}

	// Case 2: At capacity with all fresh entries -> evict the single oldest entry.
	fgcAccessCache = map[string]fgcAccessEntry{}
	for i := 0; i < fgcAccessCacheMax; i++ {
		k := fmt.Sprintf("K_%03d", i)
		fgcAccessCache[k] = fgcAccessEntry{
			at:    now.Add(-time.Duration(i+1) * time.Minute),
			found: true,
		}
	}
	oldestKey := fmt.Sprintf("K_%03d", fgcAccessCacheMax-1)
	storeFgcAccessCacheLocked("NEW_AFTER_OLDEST", fgcAccessEntry{at: now, instruction: "EVICT", found: true})
	if _, ok := fgcAccessCache[oldestKey]; ok {
		t.Errorf("expected oldest entry %s to be evicted", oldestKey)
	}
	if _, ok := fgcAccessCache["NEW_AFTER_OLDEST"]; !ok {
		t.Error("expected NEW_AFTER_OLDEST to be stored")
	}
	if len(fgcAccessCache) != fgcAccessCacheMax {
		t.Fatalf("len(fgcAccessCache) = %d, want %d", len(fgcAccessCache), fgcAccessCacheMax)
	}
}
