package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseRetryAfterDeltaAndHTTPDate(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	maxWait := 5 * time.Minute

	cases := []struct {
		name   string
		header string
		wantD  time.Duration
		wantOK bool
	}{
		{"empty", "", 0, false},
		{"whitespace", "   ", 0, false},
		{"negative", "-10", 0, false},
		{"invalid", "not-a-date", 0, false},
		{"zero_seconds", "0", 0, true},
		{"delta_seconds", "45", 45 * time.Second, true},
		{"delta_seconds_trimmed", "  120  ", 120 * time.Second, true},
		{"delta_seconds_capped", "9999", maxWait, true},
		{"delta_seconds_overflow", "99999999999999999999999999", maxWait, true},
		{"imf_fixdate", now.Add(90 * time.Second).Format(http.TimeFormat), 90 * time.Second, true},
		{"imf_fixdate_capped", now.Add(2 * time.Hour).Format(http.TimeFormat), maxWait, true},
		{"imf_fixdate_past", now.Add(-30 * time.Second).Format(http.TimeFormat), 0, true},
		{"rfc850_date", now.Add(75 * time.Second).Format(time.RFC850), 75 * time.Second, true},
		{"ansic_date", now.Add(60 * time.Second).Format(time.ANSIC), 60 * time.Second, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, ok := parseRetryAfter(tc.header, now, maxWait)
			if ok != tc.wantOK || d != tc.wantD {
				t.Fatalf("parseRetryAfter(%q) = (%v, %v), want (%v, %v)", tc.header, d, ok, tc.wantD, tc.wantOK)
			}
		})
	}
}

func TestUpstreamBackoffExponentialJitterAndRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	randVal := 0.5
	b := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return randVal },
	}
	cfg := upstreamBackoffConfig{
		Base: 10 * time.Second,
		Min:  2 * time.Second,
		Max:  60 * time.Second,
	}

	// Attempt 1: exp=10s, floor=2s, rand=0.5 -> 2s + 0.5*(8s) = 6s
	d1 := b.recordFailure("svc", http.StatusServiceUnavailable, "", cfg)
	if d1 != 6*time.Second {
		t.Fatalf("attempt 1 delay = %v, want 6s", d1)
	}
	if !b.inCooldown("svc") || b.cooldownRemaining("svc") != 6*time.Second {
		t.Fatalf("cooldownRemaining = %v, want 6s", b.cooldownRemaining("svc"))
	}

	// Attempt 2 with rand=0.0: exp=20s, floor=2s -> 2s (floor respected)
	randVal = 0.0
	d2 := b.recordFailure("svc", http.StatusServiceUnavailable, "", cfg)
	if d2 != 2*time.Second {
		t.Fatalf("attempt 2 delay (rand=0) = %v, want 2s", d2)
	}
	// Cooldown must not be shortened from existing 6s window.
	if rem := b.cooldownRemaining("svc"); rem != 6*time.Second {
		t.Fatalf("cooldown should not shorten: got %v, want 6s", rem)
	}

	// Attempt 3 with rand=1.0 (clamped < 1): exp=40s, floor=2s -> ~40s
	randVal = 0.999999
	d3 := b.recordFailure("svc", http.StatusBadGateway, "", cfg)
	if d3 < 39*time.Second || d3 > 40*time.Second {
		t.Fatalf("attempt 3 delay = %v, want ~40s", d3)
	}

	// Attempt 4 with HTTP-date Retry-After of 55s (> jittered delay at rand=0.0)
	randVal = 0.0
	raDate := now.Add(55 * time.Second).Format(http.TimeFormat)
	d4 := b.recordFailure("svc", http.StatusTooManyRequests, raDate, cfg)
	if d4 != 55*time.Second {
		t.Fatalf("attempt 4 Retry-After date delay = %v, want 55s", d4)
	}

	// Attempt 5 with excessive Retry-After capped at cfg.Max (60s)
	d5 := b.recordFailure("svc", http.StatusTooManyRequests, "3600", cfg)
	if d5 != 60*time.Second {
		t.Fatalf("attempt 5 capped delay = %v, want 60s", d5)
	}

	// Advance clock past cooldown
	now = now.Add(61 * time.Second)
	if b.inCooldown("svc") {
		t.Fatal("expected cooldown to expire after clock advance")
	}

	// Record success resets attempt count back to 1
	b.recordSuccess("svc")
	randVal = 0.5
	dReset := b.recordFailure("svc", http.StatusServiceUnavailable, "", cfg)
	if dReset != 6*time.Second {
		t.Fatalf("post-reset delay = %v, want 6s", dReset)
	}

	// Pure [0, exp] full jitter when Min == 0
	randVal = 0.0
	dZeroMin := b.recordFailure("zero-min", http.StatusTooManyRequests, "", upstreamBackoffConfig{
		Base: 10 * time.Second,
		Min:  0,
		Max:  60 * time.Second,
	})
	if dZeroMin != 0 {
		t.Fatalf("Min=0 rand=0 delay = %v, want 0", dZeroMin)
	}
}

func TestUpstreamBackoffConcurrentSafety(t *testing.T) {
	b := newUpstreamBackoff()
	cfg := upstreamBackoffConfig{Base: 10 * time.Millisecond, Min: 2 * time.Millisecond, Max: 100 * time.Millisecond}
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := "host-" + itoa(id%4)
			for i := 0; i < 50; i++ {
				b.recordFailure(key, http.StatusTooManyRequests, "1", cfg)
				_ = b.inCooldown(key)
				_ = b.cooldownRemaining(key)
				if i%10 == 0 {
					b.recordSuccess(key)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestUpstreamBackoffWaitCooldownRespectsCancellation(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	b := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return 0.5 },
	}
	b.recordFailure("slow", http.StatusTooManyRequests, "300", upstreamBackoffConfig{
		Base: time.Minute, Min: 30 * time.Second, Max: 5 * time.Minute,
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	err := b.waitCooldown(ctx, "slow")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("waitCooldown cancelled ctx err = %v, want context.Canceled", err)
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatalf("waitCooldown did not return immediately on cancelled ctx")
	}
}

func TestFetchResolvedAuthResetsOnlyOn401And403(t *testing.T) {
	var feedStatus atomic.Int32
	var tokenHits atomic.Int32

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"secret-tok","expires_in":3600}`))
	}))
	defer tokenSrv.Close()

	feedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := int(feedStatus.Load())
		if st == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "45")
		}
		http.Error(w, "err", st)
	}))
	defer feedSrv.Close()
	withTestRTTransport(t, feedSrv.Client().Transport)

	tc := &tramTokenCache{
		tokenURL:     tokenSrv.URL,
		clientID:     "cid",
		clientSecret: "csec",
		client:       tokenSrv.Client(),
		guard:        newUpstreamBackoff(),
	}
	resets := 0
	resetFn := func() {
		resets++
		tc.reset()
	}

	ctx := context.Background()

	// HTTP 429 must NOT reset the OAuth token cache.
	feedStatus.Store(http.StatusTooManyRequests)
	_, err := fetchResolvedAuth(ctx, fixedURL(feedSrv.URL), resetFn, tc.token)
	if err == nil {
		t.Fatal("expected error on HTTP 429")
	}
	if resets != 0 || tokenHits.Load() != 1 {
		t.Fatalf("HTTP 429 reset token unexpectedly: resets=%d tokenHits=%d", resets, tokenHits.Load())
	}
	status, ra, hasRA := upstreamErrorMeta(err)
	if status != http.StatusTooManyRequests || !hasRA || ra != 45*time.Second {
		t.Fatalf("429 metadata = (%d, %v, %v), want (429, 45s, true)", status, ra, hasRA)
	}
	if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "secret-tok") {
		t.Fatalf("error leaked URL or credential: %q", err.Error())
	}

	// HTTP 503 must NOT reset the OAuth token cache.
	feedStatus.Store(http.StatusServiceUnavailable)
	_, err = fetchResolvedAuth(ctx, fixedURL(feedSrv.URL), resetFn, tc.token)
	if err == nil {
		t.Fatal("expected error on HTTP 503")
	}
	if resets != 0 || tokenHits.Load() != 1 {
		t.Fatalf("HTTP 503 reset token unexpectedly: resets=%d tokenHits=%d", resets, tokenHits.Load())
	}

	// HTTP 401 MUST reset the OAuth token cache, triggering a fresh token POST on next call.
	feedStatus.Store(http.StatusUnauthorized)
	_, err = fetchResolvedAuth(ctx, fixedURL(feedSrv.URL), resetFn, tc.token)
	if err == nil {
		t.Fatal("expected error on HTTP 401")
	}
	if resets != 1 {
		t.Fatalf("HTTP 401 expected resets=1, got %d", resets)
	}

	// HTTP 403 MUST also reset the OAuth token cache (and first fetches a new token).
	feedStatus.Store(http.StatusForbidden)
	_, err = fetchResolvedAuth(ctx, fixedURL(feedSrv.URL), resetFn, tc.token)
	if err == nil {
		t.Fatal("expected error on HTTP 403")
	}
	if resets != 2 || tokenHits.Load() != 2 {
		t.Fatalf("HTTP 403 expected resets=2 tokenHits=2, got resets=%d tokenHits=%d", resets, tokenHits.Load())
	}

	// Without authFn (e.g. FGC URL resolver): 429/503 do not reset, 404/410 do reset.
	urlResets := 0
	urlResetFn := func() { urlResets++ }
	feedStatus.Store(http.StatusTooManyRequests)
	_, _ = fetchResolved(ctx, fixedURL(feedSrv.URL), urlResetFn)
	feedStatus.Store(http.StatusBadGateway)
	_, _ = fetchResolved(ctx, fixedURL(feedSrv.URL), urlResetFn)
	if urlResets != 0 {
		t.Fatalf("expected 0 URL resets on 429/502, got %d", urlResets)
	}
	feedStatus.Store(http.StatusNotFound)
	_, _ = fetchResolved(ctx, fixedURL(feedSrv.URL), urlResetFn)
	if urlResets != 1 {
		t.Fatalf("expected 1 URL reset on 404, got %d", urlResets)
	}
}

func TestTramTokenCacheCooldownOn429(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	guard := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return 0.5 },
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "90")
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	tc := &tramTokenCache{
		tokenURL:     srv.URL,
		clientID:     "cid",
		clientSecret: "csec",
		client:       srv.Client(),
		guard:        guard,
	}

	_, err := tc.token(context.Background())
	if err == nil || hits.Load() != 1 {
		t.Fatalf("first token call: err=%v hits=%d", err, hits.Load())
	}
	// Second call during cooldown must fail fast without hitting OAuth server.
	_, err = tc.token(context.Background())
	if err == nil || hits.Load() != 1 {
		t.Fatalf("second token call during cooldown should not hit server: err=%v hits=%d", err, hits.Load())
	}
	// After cooldown expires, request goes through again.
	now = now.Add(91 * time.Second)
	_, _ = tc.token(context.Background())
	if hits.Load() != 2 {
		t.Fatalf("expected 2nd OAuth attempt after cooldown, got %d", hits.Load())
	}
}

func TestRtNextIntervalBackoffAndRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	randVal := 0.5
	guard := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return randVal },
	}
	const normal = 30 * time.Second

	// Error 1: Base=60s, Min=30s, rand=0.5 -> 45s
	d1 := rtNextInterval(guard, "rt:test:trips", normal, &upstreamHTTPError{StatusCode: http.StatusServiceUnavailable})
	if d1 != 45*time.Second {
		t.Fatalf("d1 = %v, want 45s", d1)
	}
	// Error 2 with Retry-After=120s -> honors 120s
	d2 := rtNextInterval(guard, "rt:test:trips", normal, &upstreamHTTPError{
		StatusCode: http.StatusTooManyRequests,
		RetryAfter: 120 * time.Second,
		HasRetry:   true,
	})
	if d2 != 120*time.Second {
		t.Fatalf("d2 = %v, want 120s", d2)
	}
	// Success resets back to normalEvery
	dOK := rtNextInterval(guard, "rt:test:trips", normal, nil)
	if dOK != normal {
		t.Fatalf("dOK = %v, want %v", dOK, normal)
	}
}

func TestMovPoller429And5xxBackoffAndThrottled(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	randVal := 0.5
	guard := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return randVal },
	}
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			// HTTP 429 with HTTP-date Retry-After (+180s)
			w.Header().Set("Retry-After", now.Add(180*time.Second).Format(http.TimeFormat))
			http.Error(w, "rate limited", http.StatusTooManyRequests)
		case 1:
			// HTTP 503 with delta-seconds Retry-After
			w.Header().Set("Retry-After", "95")
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	p := &movPoller{
		baseURL: srv.URL,
		client:  srv.Client(),
		guard:   guard,
		minGap:  movMinGap,
	}

	// HTTP 429 with HTTP-date Retry-After
	mode.Store(0)
	_, err := p.doGet(context.Background(), "/test", true)
	if !errors.Is(err, errMovRateLimited) {
		t.Fatalf("expected errMovRateLimited, got %v", err)
	}
	if p.throttledUntil.Sub(now) != 180*time.Second {
		t.Fatalf("throttledUntil delta = %v, want 180s", p.throttledUntil.Sub(now))
	}

	// Routing errMovRateLimited to throttled() must escalate p.backoff and preserve longer Retry-After.
	p.throttled()
	if p.backoff != movBackoffMin {
		t.Fatalf("after 1st throttled: backoff=%v, want %v", p.backoff, movBackoffMin)
	}
	if p.throttledUntil.Sub(now) != 180*time.Second {
		t.Fatalf("throttled() shortened Retry-After: got %v, want 180s", p.throttledUntil.Sub(now))
	}
	p.throttled()
	if p.backoff != 2*movBackoffMin {
		t.Fatalf("after 2nd throttled: backoff=%v, want %v", p.backoff, 2*movBackoffMin)
	}

	// HTTP 503 with delta-seconds Retry-After
	p2 := &movPoller{
		baseURL: srv.URL,
		client:  srv.Client(),
		guard:   guard,
		minGap:  movMinGap,
	}
	mode.Store(1)
	_, err = p2.doGet(context.Background(), "/test", true)
	if err == nil {
		t.Fatal("expected error on HTTP 503")
	}
	if p2.until.Sub(now) != 95*time.Second {
		t.Fatalf("503 until delta = %v, want 95s", p2.until.Sub(now))
	}
}

func TestMovAlertsDirectFallbackBackoffWhenMovLiveNil(t *testing.T) {
	prevLive := movLive.Swap(nil)
	t.Cleanup(func() { movLive.Store(prevLive) })

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	guard := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return 0.5 },
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", now.Add(150*time.Second).Format(http.TimeFormat))
		http.Error(w, "too many", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	var lastErr string
	wait1 := pollMovAlertsDirect(context.Background(), guard, srv.Client(), srv.URL, &lastErr)
	if wait1 != 150*time.Second {
		t.Fatalf("wait1 = %v, want 150s (Retry-After date)", wait1)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1", hits.Load())
	}

	// Subsequent call before cooldown expires must not hit upstream and must return remaining cooldown.
	now = now.Add(50 * time.Second)
	wait2 := pollMovAlertsDirect(context.Background(), guard, srv.Client(), srv.URL, &lastErr)
	if wait2 != 100*time.Second || hits.Load() != 1 {
		t.Fatalf("cooldown call: wait2=%v hits=%d, want 100s and 1 hit", wait2, hits.Load())
	}
}

func TestSagalesJitterAndRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	randVal := 0.25
	guard := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return randVal },
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "25")
		http.Error(w, "throttled", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	p := &sagalesPoller{
		baseURL: srv.URL,
		client:  srv.Client(),
		guard:   guard,
	}
	_, err := p.fetch(context.Background(), 550, 0, true)
	if err == nil {
		t.Fatal("expected error from sagales fetch on 429")
	}
	status, ra, hasRA := upstreamErrorMeta(err)
	if status != http.StatusTooManyRequests || !hasRA || ra != 25*time.Second {
		t.Fatalf("sagales 429 meta = (%d, %v, %v), want (429, 25s, true)", status, ra, hasRA)
	}

	// Retry-After is honored on error backoff.
	gapRA := sagalesNextGap(guard, "sagales:test", err)
	if gapRA != 25*time.Second {
		t.Fatalf("sagalesNextGap with Retry-After=25s = %v, want 25s", gapRA)
	}

	// Without Retry-After, error backoff retains jitter (different randFn -> different delays).
	guard.reset("sagales:jitter")
	randVal = 0.0
	gLow := sagalesNextGap(guard, "sagales:jitter", &upstreamHTTPError{StatusCode: http.StatusBadGateway})
	guard.reset("sagales:jitter")
	randVal = 0.9
	gHigh := sagalesNextGap(guard, "sagales:jitter", &upstreamHTTPError{StatusCode: http.StatusBadGateway})
	if gLow >= gHigh {
		t.Fatalf("expected jittered error backoff to vary: gLow=%v gHigh=%v", gLow, gHigh)
	}
	if gLow < sagalesMinGap || gHigh > sagalesMinGap*2 {
		t.Fatalf("jittered error backoff out of bounds [%v, %v]: gLow=%v gHigh=%v", sagalesMinGap, sagalesMinGap*2, gLow, gHigh)
	}
}

func TestOnDemandGeocodeFastFailsDuringCooldown(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "60")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	prevBase := geocodeBase
	prevClient := geocodeHTTP
	geocodeBase = srv.URL
	geocodeHTTP = srv.Client()
	backoffKey := "nominatim:" + upstreamHostKey(srv.URL)
	upstreamGuard.reset(backoffKey)
	t.Cleanup(func() {
		geocodeBase = prevBase
		geocodeHTTP = prevClient
		upstreamGuard.reset(backoffKey)
	})

	// Reset rate limiter slot so first call runs immediately.
	geocodeMu.Lock()
	geocodeNext = time.Time{}
	geocodeMu.Unlock()

	_, err := fetchNominatimCatalonia(context.Background(), "Mataro", 5)
	if err == nil || hits.Load() != 1 {
		t.Fatalf("first geocode call: err=%v hits=%d", err, hits.Load())
	}

	// Second call must fast-fail immediately without hitting Nominatim or blocking.
	start := time.Now()
	_, err = fetchNominatimCatalonia(context.Background(), "Mataro", 5)
	if err == nil || hits.Load() != 1 {
		t.Fatalf("second geocode call during cooldown should fast-fail: err=%v hits=%d", err, hits.Load())
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatalf("on-demand geocode blocked during cooldown: %v", time.Since(start))
	}
}
