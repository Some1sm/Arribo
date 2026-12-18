package main

import (
	"math"
	"testing"
	"time"
)

// ---------------------------------------------------------------- Requirement 7: app/httpguard.go unit tests

func TestClientKeyEdgeInputs(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "unknown"},
		{"192.0.2.42", "192.0.2.42"},
		{"::ffff:192.0.2.42", "192.0.2.42"},
		{"2001:db8:1:2:3:4:5:6", "[2001:db8:1:2::/64]"},
		{"fe80::1%eth0", "[fe80::/64]"},
		{"not-an-ip-address", "not-an-ip-address"},
	}
	for _, tc := range cases {
		if got := clientKey(tc.in); got != tc.want {
			t.Errorf("clientKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNewAPILimiterBenchmarkModeAndEnv(t *testing.T) {
	t.Run("default analytics limit without BENCHMARK_MODE", func(t *testing.T) {
		t.Setenv("BENCHMARK_MODE", "")
		t.Setenv("RATE_LIMIT_ANALYTICS_MAX", "")
		l := newAPILimiter()
		if l.analyticsLimit != 12 {
			t.Fatalf("analyticsLimit = %d, want 12", l.analyticsLimit)
		}
	})

	t.Run("BENCHMARK_MODE=true raises analytics default to 120", func(t *testing.T) {
		t.Setenv("BENCHMARK_MODE", "true")
		t.Setenv("RATE_LIMIT_ANALYTICS_MAX", "")
		l := newAPILimiter()
		if l.analyticsLimit != 120 {
			t.Fatalf("analyticsLimit = %d, want 120", l.analyticsLimit)
		}
	})

	t.Run("explicit RATE_LIMIT_ANALYTICS_MAX overrides default and invalid falls back", func(t *testing.T) {
		t.Setenv("BENCHMARK_MODE", "true")
		t.Setenv("RATE_LIMIT_ANALYTICS_MAX", "25")
		if got := newAPILimiter().analyticsLimit; got != 25 {
			t.Fatalf("explicit analyticsLimit = %d, want 25", got)
		}

		t.Setenv("RATE_LIMIT_ANALYTICS_MAX", "-5")
		if got := newAPILimiter().analyticsLimit; got != 120 {
			t.Fatalf("invalid negative override analyticsLimit = %d, want 120", got)
		}
	})
}

func TestAPILimiterAllowSweepsAndCaps(t *testing.T) {
	t.Run("non-GET/HEAD and probe paths bypass limiter", func(t *testing.T) {
		l := newAPILimiter()
		l.limit = 1
		if retry := l.allow("POST", "/api/lines", "c1"); retry != 0 {
			t.Fatalf("POST retry = %d, want 0", retry)
		}
		if retry := l.allow("GET", "/api/health", "c1"); retry != 0 {
			t.Fatalf("/api/health retry = %d, want 0", retry)
		}
		if retry := l.allow("HEAD", "/ready", "c1"); retry != 0 {
			t.Fatalf("/ready retry = %d, want 0", retry)
		}
		if len(l.clients) != 0 {
			t.Fatalf("bypassed requests should not create client entries: %d", len(l.clients))
		}
	})

	t.Run("periodic sweep deletes expired entries and keeps active ones", func(t *testing.T) {
		l := newAPILimiter()
		now := float64(nowMs())
		l.lastSweep = now - l.windowMs - 5000
		l.clients["expired-1"] = &limiterState{until: now - 1000, total: 5}
		l.clients["active-1"] = &limiterState{until: now + 30000, total: 2}
		l.order = []string{"expired-1", "ghost-missing", "active-1"}

		if retry := l.allow("GET", "/api/lines", "fresh-1"); retry != 0 {
			t.Fatalf("fresh-1 retry = %d, want 0", retry)
		}
		if _, exists := l.clients["expired-1"]; exists {
			t.Errorf("expired-1 should have been swept")
		}
		if _, exists := l.clients["active-1"]; !exists {
			t.Errorf("active-1 should have been kept")
		}
		if _, exists := l.clients["fresh-1"]; !exists {
			t.Errorf("fresh-1 should have been recorded")
		}
		if l.lastSweep < now {
			t.Errorf("lastSweep should have been updated: %v < %v", l.lastSweep, now)
		}
	})

	t.Run("maxClients sweep removes expired entries without evicting active clients", func(t *testing.T) {
		l := newAPILimiter()
		l.maxClients = 2
		now := float64(nowMs())
		// Prevent the periodic sweep branch so the maxClients sweep branch executes.
		l.lastSweep = now
		l.clients["expired-a"] = &limiterState{until: now - 100, total: 1}
		l.clients["active-b"] = &limiterState{until: now + 30000, total: 1}
		l.order = []string{"expired-a", "active-b"}

		if retry := l.allow("GET", "/api/lines", "new-c"); retry != 0 {
			t.Fatalf("new-c retry = %d, want 0", retry)
		}
		if _, exists := l.clients["expired-a"]; exists {
			t.Errorf("expired-a should be swept at maxClients")
		}
		if _, exists := l.clients["active-b"]; !exists {
			t.Errorf("active-b should not be evicted when expired-a was freed")
		}
		if _, exists := l.clients["new-c"]; !exists {
			t.Errorf("new-c should be admitted")
		}
	})

	t.Run("maxClients evicts oldest active client when all entries are active", func(t *testing.T) {
		l := newAPILimiter()
		l.maxClients = 2
		now := float64(nowMs())
		l.lastSweep = now
		l.clients["active-1"] = &limiterState{until: now + 30000, total: 1}
		l.clients["active-2"] = &limiterState{until: now + 30000, total: 1}
		l.order = []string{"active-1", "active-2"}

		if retry := l.allow("GET", "/api/lines", "active-3"); retry != 0 {
			t.Fatalf("active-3 retry = %d, want 0", retry)
		}
		if _, exists := l.clients["active-1"]; exists {
			t.Errorf("oldest active-1 should be evicted when full")
		}
		if _, exists := l.clients["active-2"]; !exists {
			t.Errorf("active-2 should remain")
		}
		if _, exists := l.clients["active-3"]; !exists {
			t.Errorf("active-3 should be admitted")
		}
	})

	t.Run("category limits enforce Retry-After", func(t *testing.T) {
		l := newAPILimiter()
		l.analyticsLimit = 1
		l.mapLimit = 1
		l.geocodeLimit = 1
		l.fgcAccessLimit = 1

		paths := []string{
			"/api/analytics/ranking",
			"/api/analytics/gps-gaps",
			"/api/geocode",
			"/api/fgc/accessibility",
		}
		for _, p := range paths {
			key := "client-" + p
			if retry := l.allow("GET", p, key); retry != 0 {
				t.Fatalf("first %s retry = %d, want 0", p, retry)
			}
			if retry := l.allow("GET", p, key); retry < 1 {
				t.Fatalf("second %s retry = %d, want >= 1", p, retry)
			}
		}
	})
}

func TestServiceStatusCanaryAndFleetAnomaly(t *testing.T) {
	now := 1_800_000_000_000.0

	t.Run("recent upstreamCanary failure marks service degraded and reports canary fields", func(t *testing.T) {
		worker := O(
			"isHealthy", true,
			"isRunning", true,
			"metrics", O(
				"upstream", O("lastVehicleSuccessAt", now-5000, "lastArrivalsSuccessAt", now-5000),
				"noticesUpdatedAt", now-5000,
				"lastObservationAt", now-5000,
				"upstreamCanary", O("ok", false, "error", "HTTP 503", "checkedAt", now-10_000),
			),
		)
		st := serviceStatus(worker, O(), true, false, true, now)
		if st.Get("ready") != true || st.Get("status") != "degraded" {
			t.Fatalf("ready=%v status=%v, want true/degraded", st.Get("ready"), st.Get("status"))
		}
		up := st.ObjAt("upstream")
		if up.Get("canaryOk") != false || up.Get("canaryError") != "HTTP 503" || up.Get("canaryCheckedAt") != now-10_000 {
			t.Fatalf("unexpected upstream canary fields: %s", string(toJSON(up)))
		}
	})

	t.Run("Undefined fleetAnomaly normalizes to nil and keeps ready status", func(t *testing.T) {
		worker := O(
			"isHealthy", true,
			"isRunning", true,
			"metrics", O(
				"upstream", O("lastVehicleSuccessAt", now-5000),
				"noticesUpdatedAt", now-5000,
				"fleetAnomaly", Undefined,
				"upstreamCanary", O("ok", true, "checkedAt", now-5000),
			),
		)
		st := serviceStatus(worker, O(), true, false, true, now)
		if st.Get("status") != "ready" {
			t.Fatalf("status = %v, want ready", st.Get("status"))
		}
		if got := st.ObjAt("fleet").Get("anomaly"); got != nil {
			t.Fatalf("fleet.anomaly = %#v, want nil", got)
		}
		if st.ObjAt("upstream").Get("canaryOk") != true {
			t.Errorf("canaryOk = %v, want true", st.ObjAt("upstream").Get("canaryOk"))
		}
	})

	t.Run("stopping, starting, and unhealthy states", func(t *testing.T) {
		healthyWorker := O("isHealthy", true, "isRunning", true, "metrics", O())
		if got := serviceStatus(healthyWorker, O(), true, true, true, now).Get("status"); got != "stopping" {
			t.Errorf("shuttingDown status = %v, want stopping", got)
		}
		if got := serviceStatus(O("isHealthy", false, "isRunning", true, "metrics", O()), O(), true, false, false, now).Get("status"); got != "starting" {
			t.Errorf("starting status = %v, want starting", got)
		}
		if got := serviceStatus(O("isHealthy", false, "isRunning", true, "isWedged", true, "metrics", O()), O(), true, false, false, now).Get("status"); got != "unhealthy" {
			t.Errorf("wedged status = %v, want unhealthy", got)
		}
		wedgedHealthy := serviceStatus(O("isHealthy", true, "isRunning", true, "isWedged", true, "metrics", O()), O(), true, false, true, now)
		if wedgedHealthy.Get("ready") != false || wedgedHealthy.Get("status") != "unhealthy" {
			t.Errorf("wedged healthy worker: ready=%v status=%v, want false/unhealthy", wedgedHealthy.Get("ready"), wedgedHealthy.Get("status"))
		}
		wedgedStopping := serviceStatus(O("isHealthy", true, "isRunning", true, "isWedged", true, "metrics", O()), O(), true, true, true, now)
		if wedgedStopping.Get("ready") != false || wedgedStopping.Get("status") != "stopping" {
			t.Errorf("wedged shuttingDown worker: ready=%v status=%v, want false/stopping", wedgedStopping.Get("ready"), wedgedStopping.Get("status"))
		}
	})
}

func TestRandFloatAndComputeDelayLockedClamping(t *testing.T) {
	t.Run("randFloat clamps NaN, negative, >=1, and handles nil receiver", func(t *testing.T) {
		var nilBackoff *upstreamBackoff
		if r := nilBackoff.randFloat(); r < 0 || r >= 1 {
			t.Fatalf("nil receiver randFloat() = %v, want [0,1)", r)
		}

		b := &upstreamBackoff{randFn: func() float64 { return math.NaN() }}
		if got := b.randFloat(); got != 0 {
			t.Errorf("NaN randFloat = %v, want 0", got)
		}

		b.randFn = func() float64 { return -0.25 }
		if got := b.randFloat(); got != 0 {
			t.Errorf("negative randFloat = %v, want 0", got)
		}

		b.randFn = func() float64 { return 1.5 }
		if got := b.randFloat(); got != math.Nextafter(1, 0) {
			t.Errorf(">=1 randFloat = %v, want Nextafter(1,0)", got)
		}
	})

	t.Run("computeDelayLocked clamps Base, Max, Min, exp overflow, floor, and Retry-After", func(t *testing.T) {
		b := &upstreamBackoff{randFn: func() float64 { return 0.5 }}

		// Base <= 0 defaults to 1s; Max <= 0 clamps to base (1s); Min < 0 clamps to 0.
		got := b.computeDelayLocked(1, 0, false, upstreamBackoffConfig{
			Base: 0,
			Min:  -5 * time.Second,
			Max:  0,
		})
		if got != 500*time.Millisecond {
			t.Errorf("zero Base/Max negative Min delay = %v, want 500ms", got)
		}

		// Min > Max clamps Min to Max; Max < Base clamps Max to Base.
		got = b.computeDelayLocked(1, 0, false, upstreamBackoffConfig{
			Base: 4 * time.Second,
			Min:  10 * time.Second,
			Max:  2 * time.Second,
		})
		if got != 4*time.Second {
			t.Errorf("Min>Max and Max<Base delay = %v, want 4s", got)
		}

		// exp > maxD/2 caps exp at maxD without overflowing.
		b.randFn = func() float64 { return 1.0 } // clamped to Nextafter(1,0)
		got = b.computeDelayLocked(20, 0, false, upstreamBackoffConfig{
			Base: 3 * time.Second,
			Min:  0,
			Max:  5 * time.Second,
		})
		if got < 4900*time.Millisecond || got > 5*time.Second {
			t.Errorf("exp cap delay = %v, want ~5s", got)
		}

		// floor > exp clamps floor down to exp on attempt 1.
		b.randFn = func() float64 { return 0.0 }
		got = b.computeDelayLocked(1, 0, false, upstreamBackoffConfig{
			Base: 2 * time.Second,
			Min:  5 * time.Second,
			Max:  10 * time.Second,
		})
		if got != 2*time.Second {
			t.Errorf("floor>exp delay = %v, want 2s", got)
		}

		// Negative Retry-After clamps to 0 (does not reduce delay).
		b.randFn = func() float64 { return 0.5 }
		got = b.computeDelayLocked(1, -10*time.Second, true, upstreamBackoffConfig{
			Base: 4 * time.Second,
			Min:  0,
			Max:  10 * time.Second,
		})
		if got != 2*time.Second {
			t.Errorf("negative Retry-After delay = %v, want 2s", got)
		}

		// Excessive Retry-After clamps to Max.
		got = b.computeDelayLocked(1, 999*time.Second, true, upstreamBackoffConfig{
			Base: 4 * time.Second,
			Min:  0,
			Max:  10 * time.Second,
		})
		if got != 10*time.Second {
			t.Errorf("excessive Retry-After delay = %v, want 10s", got)
		}
	})
}
