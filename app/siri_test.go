package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const (
	testSiriAccountID  = "TestMataroAccount"
	testSiriAccountKey = "TestSecret*Key99"
)

func newTestSiriClient(t *testing.T) (*World, *SiriClient) {
	t.Helper()
	w := &World{name: "test-siri"}
	c := newSiriClient(w)
	c.accountID = testSiriAccountID
	c.accountKey = testSiriAccountKey
	w.siri = c
	return w, c
}

func captureLog(t *testing.T, fn func()) string {
	t.Helper()
	origOut := log.Writer()
	origFlags := log.Flags()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(origOut)
		log.SetFlags(origFlags)
	}()
	fn()
	return buf.String()
}

type fakeTimeoutNetErr struct{ msg string }

func (e fakeTimeoutNetErr) Error() string   { return e.msg }
func (e fakeTimeoutNetErr) Timeout() bool   { return true }
func (e fakeTimeoutNetErr) Temporary() bool { return false }

func TestNewSiriClientDefaultsAndEnv(t *testing.T) {
	t.Setenv("MATARO_SIRI_ACCOUNT_ID", "")
	t.Setenv("MATARO_SIRI_ACCOUNT_KEY", "")
	w := &World{name: "test-siri-env"}
	c := newSiriClient(w)
	if c.accountID != "Mataro" || c.accountKey != "Mataro*WS" {
		t.Fatalf("unexpected defaults: id=%q key=%q", c.accountID, c.accountKey)
	}
	if c.cacheTtlMs != 20000 || c.staleFallbackTtlMs != 10*60*1000 || c.circuitCooldownMs != 30000 {
		t.Fatalf("unexpected TTLs: cache=%v stale=%v cooldown=%v", c.cacheTtlMs, c.staleFallbackTtlMs, c.circuitCooldownMs)
	}

	t.Setenv("MATARO_SIRI_ACCOUNT_ID", testSiriAccountID)
	t.Setenv("MATARO_SIRI_ACCOUNT_KEY", testSiriAccountKey)
	c2 := newSiriClient(w)
	if c2.accountID != testSiriAccountID || c2.accountKey != testSiriAccountKey {
		t.Fatalf("env override failed: id=%q key=%q", c2.accountID, c2.accountKey)
	}
}

func TestSiriSetCacheEviction(t *testing.T) {
	t.Run("evicts expired entries first at capacity", func(t *testing.T) {
		_, c := newTestSiriClient(t)
		now := float64(nowMs())
		for i := 0; i < siriMaxCacheEntries; i++ {
			ts := now - float64(i)*100
			if i == 10 || i == 20 {
				ts = now - c.staleFallbackTtlMs - 5000 // expired
			}
			c.setCache(fmt.Sprintf("k%03d", i), &siriCacheEntry{ts: ts, data: emptyArr()})
		}
		if len(c.cache) != siriMaxCacheEntries {
			t.Fatalf("cache len = %d, want %d", len(c.cache), siriMaxCacheEntries)
		}

		// Updating an existing key at capacity does not evict anything.
		c.setCache("k000", &siriCacheEntry{ts: now, data: emptyArr()})
		if len(c.cache) != siriMaxCacheEntries {
			t.Fatalf("overwrite changed len to %d, want %d", len(c.cache), siriMaxCacheEntries)
		}

		// Inserting a new key evicts both expired entries and keeps fresh ones.
		c.setCache("new-key", &siriCacheEntry{ts: now, data: emptyArr()})
		if c.cacheEntry("k010") != nil || c.cacheEntry("k020") != nil {
			t.Fatalf("expected expired entries k010 and k020 to be evicted")
		}
		if c.cacheEntry("new-key") == nil {
			t.Fatalf("expected new-key to be cached")
		}
		if len(c.cache) != siriMaxCacheEntries-1 {
			t.Fatalf("cache len = %d, want %d", len(c.cache), siriMaxCacheEntries-1)
		}
	})

	t.Run("evicts oldest fresh entry when none expired", func(t *testing.T) {
		_, c := newTestSiriClient(t)
		now := float64(nowMs())
		for i := 0; i < siriMaxCacheEntries; i++ {
			// k000 is oldest, k255 is newest, all within staleFallbackTtlMs.
			ts := now - float64(siriMaxCacheEntries-i)*1000
			c.setCache(fmt.Sprintf("k%03d", i), &siriCacheEntry{ts: ts, data: emptyArr()})
		}
		c.setCache("overflow", &siriCacheEntry{ts: now, data: emptyArr()})
		if len(c.cache) != siriMaxCacheEntries {
			t.Fatalf("cache len = %d, want %d", len(c.cache), siriMaxCacheEntries)
		}
		if c.cacheEntry("k000") != nil {
			t.Fatalf("expected oldest entry k000 to be evicted")
		}
		if c.cacheEntry("k001") == nil || c.cacheEntry("overflow") == nil {
			t.Fatalf("expected k001 and overflow to remain in cache")
		}
	})
}

func TestSiriObservationTimestamp(t *testing.T) {
	_, c := newTestSiriClient(t)
	now := nowMs()

	cases := []struct {
		name   string
		input  any
		wantOK bool
	}{
		{name: "nil input", input: nil, wantOK: false},
		{name: "numeric input", input: 12345.0, wantOK: false},
		{name: "invalid date string", input: "not-a-timestamp", wantOK: false},
		{name: "epoch zero", input: "1970-01-01T00:00:00Z", wantOK: false},
		{name: "too old beyond stale TTL", input: isoString(now - int64(c.staleFallbackTtlMs) - 30000), wantOK: false},
		{name: "too far in future", input: isoString(now + 120000), wantOK: false},
		{name: "current timestamp", input: isoString(now), wantOK: true},
		{name: "within 30s future skew", input: isoString(now + 30000), wantOK: true},
		{name: "within stale TTL past", input: isoString(now - 5*60*1000), wantOK: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := c.observationTimestamp(tc.input)
			if tc.wantOK {
				v, ok := got.(float64)
				if !ok || v <= 0 {
					t.Fatalf("observationTimestamp(%v) = %v, want positive float64", tc.input, got)
				}
			} else if got != nil {
				t.Fatalf("observationTimestamp(%v) = %v, want nil", tc.input, got)
			}
		})
	}
}

func TestSiriClassifyDelivery(t *testing.T) {
	_, c := newTestSiriClient(t)

	cases := []struct {
		name       string
		status     int
		xml        string
		tag        string
		wantOK     bool
		wantErr    string
		wantStatus any
	}{
		{
			name:    "non-200 HTTP 503",
			status:  503,
			xml:     `<VehicleMonitoringDelivery/>`,
			tag:     "VehicleMonitoringDelivery",
			wantErr: "http_503",
		},
		{
			name:    "non-200 HTTP 401",
			status:  401,
			xml:     "Unauthorized",
			tag:     "StopMonitoringDelivery",
			wantErr: "http_401",
		},
		{
			name:    "empty body",
			status:  200,
			xml:     "",
			tag:     "VehicleMonitoringDelivery",
			wantErr: "malformed",
		},
		{
			name:    "whitespace-only body",
			status:  200,
			xml:     "   \n\t\r  ",
			tag:     "VehicleMonitoringDelivery",
			wantErr: "malformed",
		},
		{
			name:    "SOAP Fault envelope",
			status:  200,
			xml:     `<soap:Envelope><soap:Body><soap:Fault><faultstring>boom</faultstring></soap:Fault></soap:Body></soap:Envelope>`,
			tag:     "VehicleMonitoringDelivery",
			wantErr: "soap_fault",
		},
		{
			name:    "unprefixed Fault element",
			status:  200,
			xml:     `<Envelope><Body><Fault><faultcode>Server</faultcode></Fault></Body></Envelope>`,
			tag:     "StopMonitoringDelivery",
			wantErr: "soap_fault",
		},
		{
			name:   "empty self-closing Answer with valid ResponseTimestamp",
			status: 200,
			xml:    `<Envelope><ResponseTimestamp>2026-12-16T10:00:00Z</ResponseTimestamp><siri:Answer/></Envelope>`,
			tag:    "VehicleMonitoringDelivery",
			wantOK: true,
		},
		{
			name:   "empty open-close Answer with valid ResponseTimestamp",
			status: 200,
			xml:    `<Envelope><ResponseTimestamp>2026-12-16T10:00:00Z</ResponseTimestamp><Answer>   </Answer></Envelope>`,
			tag:    "StopMonitoringDelivery",
			wantOK: true,
		},
		{
			name:    "empty Answer with sentinel 0001-01-01 timestamp",
			status:  200,
			xml:     `<Envelope><ResponseTimestamp>0001-01-01T00:00:00</ResponseTimestamp><Answer/></Envelope>`,
			tag:     "VehicleMonitoringDelivery",
			wantErr: "upstream_error",
		},
		{
			name:    "no delivery tag and no items",
			status:  200,
			xml:     `<Envelope><Body><Unexpected/></Body></Envelope>`,
			tag:     "VehicleMonitoringDelivery",
			wantErr: "malformed",
		},
		{
			name:    "ErrorCondition with auth keyword invalid user",
			status:  200,
			xml:     `<VehicleMonitoringDelivery><ErrorCondition><Description>Invalid user or token</Description></ErrorCondition></VehicleMonitoringDelivery>`,
			tag:     "VehicleMonitoringDelivery",
			wantErr: "auth",
		},
		{
			name:    "ErrorCondition with auth keyword credential",
			status:  200,
			xml:     `<StopMonitoringDelivery><siri:ErrorCondition><siri:Description>Bad credentials</siri:Description></siri:ErrorCondition></StopMonitoringDelivery>`,
			tag:     "StopMonitoringDelivery",
			wantErr: "auth",
		},
		{
			name:    "ErrorCondition with generic description",
			status:  200,
			xml:     `<VehicleMonitoringDelivery><ErrorCondition><Description>Service temporarily unavailable</Description></ErrorCondition></VehicleMonitoringDelivery>`,
			tag:     "VehicleMonitoringDelivery",
			wantErr: "upstream_error",
		},
		{
			name:    "delivery with sentinel 0001-01-01 ResponseTimestamp",
			status:  200,
			xml:     `<VehicleMonitoringDelivery><ResponseTimestamp>0001-01-01T00:00:00Z</ResponseTimestamp><Status>true</Status></VehicleMonitoringDelivery>`,
			tag:     "VehicleMonitoringDelivery",
			wantErr: "upstream_error",
		},
		{
			name:       "valid delivery with Status true",
			status:     200,
			xml:        `<siri:VehicleMonitoringDelivery><ResponseTimestamp>2026-12-16T10:00:00Z</ResponseTimestamp><Status>true</Status></siri:VehicleMonitoringDelivery>`,
			tag:        "VehicleMonitoringDelivery",
			wantOK:     true,
			wantStatus: true,
		},
		{
			name:       "valid delivery with Status false",
			status:     200,
			xml:        `<StopMonitoringDelivery><ResponseTimestamp>2026-12-16T10:00:00Z</ResponseTimestamp><Status>FALSE</Status></StopMonitoringDelivery>`,
			tag:        "StopMonitoringDelivery",
			wantOK:     true,
			wantStatus: false,
		},
		{
			name:       "valid items without Status element",
			status:     200,
			xml:        `<Envelope><VehicleActivity><LineRef>1</LineRef></VehicleActivity></Envelope>`,
			tag:        "VehicleMonitoringDelivery",
			wantOK:     true,
			wantStatus: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := c.classifyDelivery(tc.status, tc.xml, tc.tag)
			if got.ok != tc.wantOK || got.err != tc.wantErr || got.statusFlag != tc.wantStatus {
				t.Fatalf("classifyDelivery(%d, ...) = %+v, want {ok:%v err:%q statusFlag:%v}",
					tc.status, got, tc.wantOK, tc.wantErr, tc.wantStatus)
			}
		})
	}
}

func TestSiriCircuitBreakerAndUpstreamStatus(t *testing.T) {
	_, c := newTestSiriClient(t)

	// 1st failure: circuit stays closed.
	out1 := captureLog(t, func() {
		c.recordFailure("first failure")
	})
	if out1 != "" {
		t.Fatalf("expected no circuit log on 1st failure, got %q", out1)
	}
	if c.isCircuitOpen() {
		t.Fatalf("circuit should remain closed after 1 failure")
	}
	st := c.getUpstreamStatus()
	if st.Get("circuitOpen") != false || st.Get("circuitOpenUntil") != nil || st.Num("consecutiveFailures") != 1 {
		t.Fatalf("unexpected status after 1 failure: %+v", st)
	}

	// 2nd failure with empty errMsg: trips circuit and logs default "upstream unavailable".
	out2 := captureLog(t, func() {
		c.recordFailure("")
	})
	if !c.isCircuitOpen() {
		t.Fatalf("circuit should be open after 2 consecutive failures")
	}
	if !strings.Contains(out2, "Circuit breaker tripped (upstream unavailable)") {
		t.Fatalf("expected default circuit breaker log, got %q", out2)
	}
	st = c.getUpstreamStatus()
	if st.Get("circuitOpen") != true || st.Get("circuitOpenUntil") == nil || st.Num("consecutiveFailures") != 2 {
		t.Fatalf("unexpected status after 2 failures: %+v", st)
	}

	// 3rd failure within 60s warning throttle: suppresses duplicate log.
	out3 := captureLog(t, func() {
		c.recordFailure("still failing")
	})
	if out3 != "" {
		t.Fatalf("expected throttled log within 60s window, got %q", out3)
	}

	// Simulate >60s elapsed since lastWarnTime without sleeping: warning logs again.
	c.lastWarnTime = float64(nowMs()) - 61000
	out4 := captureLog(t, func() {
		c.recordFailure("still failing after window")
	})
	if !strings.Contains(out4, "Circuit breaker tripped (still failing after window)") {
		t.Fatalf("expected log after 60s throttle window, got %q", out4)
	}

	// Simulate 30s cooldown expiry without sleeping.
	c.circuitOpenUntil = float64(nowMs()) - 1
	if c.isCircuitOpen() {
		t.Fatalf("expected circuit to close after cooldown expiry")
	}

	// recordSuccess resets failures and records per-kind timestamps.
	c.lastError = "soap_fault"
	c.recordSuccess("vehicles")
	if c.consecutiveFailures != 0 || c.circuitOpenUntil != 0 || c.lastError != nil || c.lastVehicleSuccessAt == nil {
		t.Fatalf("recordSuccess(vehicles) did not reset state properly")
	}
	c.recordSuccess("arrivals")
	if c.lastArrivalsSuccessAt == nil {
		t.Fatalf("recordSuccess(arrivals) did not set lastArrivalsSuccessAt")
	}
}

func TestSiriRedactNoteErrorAndLogTransport(t *testing.T) {
	_, c := newTestSiriClient(t)

	// redact replaces all occurrences of accountKey.
	raw := "request failed for key=" + testSiriAccountKey + " retry=" + testSiriAccountKey
	redacted := c.redact(raw)
	if strings.Contains(redacted, testSiriAccountKey) {
		t.Fatalf("accountKey leaked in redact output: %q", redacted)
	}
	if strings.Count(redacted, "[REDACTED]") != 2 {
		t.Fatalf("expected 2 [REDACTED] markers, got %q", redacted)
	}

	// redact handles empty key safely.
	cEmpty := &SiriClient{accountKey: ""}
	if got := cEmpty.redact("unchanged message"); got != "unchanged message" {
		t.Fatalf("redact with empty key = %q, want unchanged", got)
	}

	// noteError strips "SIRI " prefix, maps non-SIRI errors to "network_error", and preserves first error.
	c.lastError = nil
	c.noteError(errors.New("SIRI soap_fault"))
	if c.lastError != "soap_fault" {
		t.Fatalf("noteError(SIRI soap_fault) set lastError=%v, want soap_fault", c.lastError)
	}
	c.noteError(errors.New("should not overwrite"))
	if c.lastError != "soap_fault" {
		t.Fatalf("noteError overwrote existing lastError: %v", c.lastError)
	}
	c.lastError = nil
	c.noteError(errors.New("dial tcp timeout"))
	if c.lastError != "network_error" {
		t.Fatalf("noteError(non-SIRI) set lastError=%v, want network_error", c.lastError)
	}

	// logTransport: transient error logs throttled warning and redacts accountKey.
	c.lastWarnTime = 0
	outTransient := captureLog(t, func() {
		c.logTransport("GetVehicleMonitoring", "1", "SIRI request timeout with "+testSiriAccountKey)
	})
	if !strings.Contains(outTransient, "transient issue") || !strings.Contains(outTransient, "[REDACTED]") {
		t.Fatalf("unexpected transient log: %q", outTransient)
	}
	if strings.Contains(outTransient, testSiriAccountKey) {
		t.Fatalf("accountKey leaked in transient log: %q", outTransient)
	}

	// Second transient error within 60s is throttled.
	outThrottled := captureLog(t, func() {
		c.logTransport("GetVehicleMonitoring", "1", "read ECONNRESET "+testSiriAccountKey)
	})
	if outThrottled != "" {
		t.Fatalf("expected throttled transient log, got %q", outThrottled)
	}

	// After 60s window, ECONNREFUSED logs again.
	c.lastWarnTime = float64(nowMs()) - 61000
	outRefused := captureLog(t, func() {
		c.logTransport("GetStopMonitoring", "1042", "connect ECONNREFUSED "+testSiriAccountKey)
	})
	if !strings.Contains(outRefused, "ECONNREFUSED [REDACTED]") || strings.Contains(outRefused, testSiriAccountKey) {
		t.Fatalf("unexpected ECONNREFUSED log: %q", outRefused)
	}

	// Non-transient error logs [SIRI Error] with accountKey redacted.
	outNonTransient := captureLog(t, func() {
		c.logTransport("GetStopMonitoring", "1042", "SIRI auth failed for "+testSiriAccountKey)
	})
	if !strings.Contains(outNonTransient, "[SIRI Error] GetStopMonitoring(1042): SIRI auth failed for [REDACTED]") {
		t.Fatalf("unexpected non-transient log: %q", outNonTransient)
	}
	if strings.Contains(outNonTransient, testSiriAccountKey) {
		t.Fatalf("accountKey leaked in error log: %q", outNonTransient)
	}
}

func TestSiriStaleFallbacksAndEmptyArr(t *testing.T) {
	_, c := newTestSiriClient(t)

	empty := emptyArr()
	if empty == nil || len(*empty) != 0 {
		t.Fatalf("emptyArr() = %v, want non-nil pointer to empty slice", empty)
	}

	// staleVehicles clones entries and does not mutate cached objects.
	origVeh := O("vehicleId", "2670", "isEstimated", false, "isRealTime", true, "delayBadgeText", "Puntual")
	vehSlice := []any{origVeh}
	staleVehs := c.staleVehicles(&siriCacheEntry{ts: float64(nowMs()) - 60000, data: &vehSlice})
	if len(*staleVehs) != 1 {
		t.Fatalf("staleVehicles len = %d, want 1", len(*staleVehs))
	}
	sv := (*staleVehs)[0].(*Obj)
	if sv == origVeh {
		t.Fatalf("staleVehicles returned original pointer instead of clone")
	}
	if sv.Get("isEstimated") != true || sv.Get("isRealTime") != false {
		t.Fatalf("stale vehicle flags wrong: isEstimated=%v isRealTime=%v", sv.Get("isEstimated"), sv.Get("isRealTime"))
	}
	if sv.Str("delayBadgeText") == "Puntual" || sv.Str("statusText") == "" {
		t.Fatalf("stale vehicle badge/status not updated: %+v", sv)
	}
	if origVeh.Get("isEstimated") != false || origVeh.Get("isRealTime") != true || origVeh.Str("delayBadgeText") != "Puntual" {
		t.Fatalf("staleVehicles mutated cached vehicle: %+v", origVeh)
	}

	// staleArrivals clones entries + freshness (both existing and missing) without mutating cached items.
	origFreshness := O("source", "live", "fallback", false)
	origArrWithFresh := O("lineId", "1", "isEstimated", false, "isRealTime", true, "freshness", origFreshness)
	origArrNoFresh := O("lineId", "2", "isRealTime", true)
	arrSlice := []any{origArrWithFresh, origArrNoFresh}
	staleArrs := c.staleArrivals(&siriCacheEntry{ts: float64(nowMs()) - 60000, data: &arrSlice})
	if len(*staleArrs) != 2 {
		t.Fatalf("staleArrivals len = %d, want 2", len(*staleArrs))
	}

	sa0 := (*staleArrs)[0].(*Obj)
	if sa0 == origArrWithFresh {
		t.Fatalf("staleArrivals returned original arrival pointer")
	}
	fr0 := sa0.Get("freshness").(*Obj)
	if fr0 == origFreshness {
		t.Fatalf("staleArrivals did not clone freshness object")
	}
	if fr0.Get("fallback") != true || sa0.Get("isEstimated") != true || sa0.Get("isRealTime") != false {
		t.Fatalf("stale arrival 0 flags wrong: %+v", sa0)
	}
	if origFreshness.Get("fallback") != false || origArrWithFresh.Get("isRealTime") != true || origArrWithFresh.Get("isEstimated") != false {
		t.Fatalf("staleArrivals mutated cached arrival/freshness")
	}

	sa1 := (*staleArrs)[1].(*Obj)
	fr1, ok := sa1.Get("freshness").(*Obj)
	if !ok || fr1.Get("fallback") != true {
		t.Fatalf("stale arrival without freshness did not create freshness.fallback=true: %+v", sa1)
	}
}

func TestSiriNodeErrMessageAndWrapNodeErr(t *testing.T) {
	if got := wrapNodeErr(nil); got != nil {
		t.Fatalf("wrapNodeErr(nil) = %v, want nil", got)
	}

	tcpAddr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 443}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "errSiriTimeout", err: errSiriTimeout, want: "SIRI request timeout"},
		{name: "DNS ENOTFOUND", err: &net.DNSError{Name: "siri.test", IsNotFound: true}, want: "getaddrinfo ENOTFOUND siri.test"},
		{name: "DNS EAI_AGAIN", err: &net.DNSError{Name: "siri.test", IsNotFound: false}, want: "getaddrinfo EAI_AGAIN siri.test"},
		{name: "net.Error timeout", err: fakeTimeoutNetErr{msg: "i/o timeout"}, want: "SIRI request timeout"},
		{name: "ECONNRESET", err: syscall.ECONNRESET, want: "read ECONNRESET"},
		{name: "bare ECONNREFUSED", err: syscall.ECONNREFUSED, want: "connect ECONNREFUSED"},
		{name: "OpError ECONNREFUSED with addr", err: &net.OpError{Op: "dial", Addr: tcpAddr, Err: syscall.ECONNREFUSED}, want: "connect ECONNREFUSED 127.0.0.1:443"},
		{name: "ENETUNREACH", err: syscall.ENETUNREACH, want: "connect ENETUNREACH"},
		{name: "EHOSTUNREACH", err: syscall.EHOSTUNREACH, want: "connect EHOSTUNREACH"},
		{name: "ETIMEDOUT", err: syscall.ETIMEDOUT, want: "SIRI request timeout"},
		{name: "url.Error strips URL", err: &url.Error{Op: "Post", URL: "https://secret.example/Siri", Err: errors.New("tls handshake failed")}, want: "tls handshake failed"},
		{name: "generic error", err: errors.New("unexpected EOF"), want: "unexpected EOF"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := wrapNodeErr(tc.err)
			if wrapped == nil {
				t.Fatalf("wrapNodeErr returned nil")
			}
			if wrapped.Error() != tc.want {
				t.Fatalf("wrapNodeErr(%v).Error() = %q, want %q", tc.err, wrapped.Error(), tc.want)
			}
			if !errors.Is(wrapped, tc.err) {
				t.Fatalf("errors.Is(wrapped, orig) = false")
			}
		})
	}
}

func TestSiriParseDurationMinutes(t *testing.T) {
	_, c := newTestSiriClient(t)

	cases := []struct {
		in      string
		want    float64
		wantNaN bool
	}{
		{in: "", wantNaN: true},
		{in: "INVALID", wantNaN: true},
		{in: "PT", wantNaN: true},
		{in: "PT0S", want: 0},
		{in: "PT2M", want: 2},
		{in: "-PT5M", want: -5},
		{in: "PT30S", want: 1},
		{in: "PT1H30M", want: 90},
		{in: "-PT1H15M30S", want: -76},
	}

	for _, tc := range cases {
		got := c.parseDurationMinutes(tc.in)
		if tc.wantNaN {
			if !math.IsNaN(got) {
				t.Fatalf("parseDurationMinutes(%q) = %v, want NaN", tc.in, got)
			}
		} else if got != tc.want {
			t.Fatalf("parseDurationMinutes(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestSiriParseIntRadix16AndDecodeXMLEntities(t *testing.T) {
	hexCases := []struct {
		in   string
		want float64
	}{
		{in: "0", want: 0},
		{in: "9", want: 9},
		{in: "a", want: 10},
		{in: "f", want: 15},
		{in: "A", want: 10},
		{in: "FF", want: 255},
		{in: "1aF", want: 431},
		{in: "1F68C", want: 0x1F68C},
	}
	for _, tc := range hexCases {
		if got := parseIntRadix16(tc.in); got != tc.want {
			t.Fatalf("parseIntRadix16(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	in := "Matar&#x00f3; &amp; Pla&#231;a &lt;L1&gt; &quot;Bus&quot; &apos;ok&apos; &nbsp;&aacute;&eacute;&iacute;&oacute;&uacute;&agrave;&egrave;&ograve;&uuml;&iuml;&ntilde;&ccedil;&middot; &#x1F68C; &#0; &#x110000;"
	want := "Mataró & Plaça <L1> \"Bus\" 'ok' \u00a0áéíóúàèòüïñç· 🚌 &#0; &#x110000;"
	if got := decodeXMLEntities(in); got != want {
		t.Fatalf("decodeXMLEntities mismatch:\n got: %q\nwant: %q", got, want)
	}
}

func TestSiriAssertSafeRefAndNormalizeStopId(t *testing.T) {
	if err := assertSafeRef("", "lineRef"); err != nil {
		t.Fatalf("empty ref should be allowed, got %v", err)
	}
	if err := assertSafeRef("L1_a-b.2", "lineRef"); err != nil {
		t.Fatalf("safe ref rejected: %v", err)
	}
	longBad := strings.Repeat("A", 35) + "<script>alert(1)</script>"
	err := assertSafeRef(longBad, "stopId")
	if err == nil {
		t.Fatalf("expected error for unsafe ref")
	}
	if !strings.Contains(err.Error(), "Invalid characters in stopId") || strings.Contains(err.Error(), "alert(1)") {
		t.Fatalf("unexpected assertSafeRef error formatting: %v", err)
	}

	_, c := newTestSiriClient(t)
	stopCases := []struct{ in, want string }{
		{"", ""},
		{" 42 ", "1042"},
		{"1", "1001"},
		{"999", "1999"},
		{"1000", "1000"},
		{"1042", "1042"},
		{"0", "0"},
		{"-5", "-5"},
		{"S01", "S01"},
	}
	for _, tc := range stopCases {
		if got := c.normalizeStopId(tc.in); got != tc.want {
			t.Fatalf("normalizeStopId(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSiriNodeUTF8(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{name: "valid ASCII fast path", in: []byte("Mataro Bus"), want: "Mataro Bus"},
		{name: "valid multi-byte fast path", in: []byte("Mataró € 🚌"), want: "Mataró € 🚌"},
		{name: "invalid single byte 0x80", in: []byte{'A', 0x80, 'B'}, want: "A\uFFFDB"},
		{name: "invalid lead 0xC0 and 0xF5", in: []byte{0xC0, 0xF5}, want: "\uFFFD\uFFFD"},
		{name: "valid 2-byte mixed with invalid", in: []byte{0xFF, 0xC3, 0xB3}, want: "\uFFFDó"},
		{name: "valid 3-byte E0 boundary mixed with invalid", in: []byte{0xFF, 0xE0, 0xA0, 0x80}, want: "\uFFFD\u0800"},
		{name: "invalid overlong 3-byte E0 < A0", in: []byte{0xE0, 0x80, 'x'}, want: "\uFFFD\uFFFDx"},
		{name: "valid 3-byte ED boundary <= 9F", in: []byte{0xFF, 0xED, 0x9F, 0xBF}, want: "\uFFFD\uD7FF"},
		{name: "invalid surrogate 3-byte ED > 9F", in: []byte{0xED, 0xA0, 0x80}, want: "\uFFFD\uFFFD\uFFFD"},
		{name: "valid 4-byte F0 >= 90 mixed with invalid", in: []byte{0xFF, 0xF0, 0x9F, 0x9A, 0x8C}, want: "\uFFFD🚌"},
		{name: "invalid overlong 4-byte F0 < 90", in: []byte{0xF0, 0x80, 'A'}, want: "\uFFFD\uFFFDA"},
		{name: "valid 4-byte F4 <= 8F mixed with invalid", in: []byte{0xFF, 0xF4, 0x8F, 0xBF, 0xBF}, want: "\uFFFD\U0010FFFF"},
		{name: "invalid above Unicode 4-byte F4 > 8F", in: []byte{0xF4, 0x90, 'Z'}, want: "\uFFFD\uFFFDZ"},
		{name: "reprocess ASCII after bad continuation", in: []byte{0xC3, 'X'}, want: "\uFFFDX"},
		{name: "truncated multi-byte at EOF", in: []byte{'A', 0xE2, 0x82}, want: "A\uFFFD"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := nodeUTF8(tc.in); got != tc.want {
				t.Fatalf("nodeUTF8(% x) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSiriParseVehiclesEdgeCases(t *testing.T) {
	w, c := newTestSiriClient(t)
	now := nowMs()
	recentISO := isoString(now - 10000)

	xml := fmt.Sprintf(`<VehicleMonitoringDelivery><Status>true</Status>
		<VehicleActivity>
			<RecordedAtTime>%s</RecordedAtTime>
			<LineRef>1</LineRef>
			<PublishedLineName>L1</PublishedLineName>
			<DirectionName>Anada</DirectionName>
			<OriginName>Hospital</OriginName>
			<DestinationName>Matar&oacute; Parc</DestinationName>
			<VehicleRef>2670</VehicleRef>
			<Latitude>41.5412345</Latitude>
			<Longitude>2.4412345</Longitude>
			<Bearing>-90</Bearing>
			<Velocity>10</Velocity>
			<Delay>PT3M</Delay>
		</VehicleActivity>
		<VehicleActivity>
			<Latitude>41.542</Latitude>
			<Longitude>2.442</Longitude>
			<Velocity>-5</Velocity>
			<Delay>-PT2M</Delay>
		</VehicleActivity>
		<VehicleActivity>
			<VehicleRef>2672</VehicleRef>
			<Latitude>41.543</Latitude>
			<Longitude>2.443</Longitude>
			<Delay>PT0S</Delay>
		</VehicleActivity>
		<VehicleActivity>
			<VehicleRef>2673</VehicleRef>
			<Latitude>41.544</Latitude>
			<Longitude>2.444</Longitude>
		</VehicleActivity>
		<VehicleActivity>
			<VehicleRef>OOB-1</VehicleRef>
			<Latitude>40.4168</Latitude>
			<Longitude>-3.7038</Longitude>
		</VehicleActivity>
		<VehicleActivity>
			<VehicleRef>NO-COORDS</VehicleRef>
		</VehicleActivity>
	</VehicleMonitoringDelivery>`, recentISO)

	c.soap = func(action, body string) (int, string, error) {
		return 200, xml, nil
	}

	w.mu.Lock()
	vehs, err := c.parseVehicles("7", recentISO, "<env/>")
	w.mu.Unlock()
	if err != nil {
		t.Fatalf("parseVehicles error: %v", err)
	}
	if len(vehs) != 4 {
		t.Fatalf("got %d vehicles, want 4", len(vehs))
	}
	// Only OOB-1 had lat/lon tags and was invalid; NO-COORDS had neither tag.
	if c.rejectedFixes != 1 {
		t.Fatalf("rejectedFixes = %v, want 1", c.rejectedFixes)
	}
	if c.vehicleDeliveryStatus != true {
		t.Fatalf("vehicleDeliveryStatus = %v, want true", c.vehicleDeliveryStatus)
	}

	v0 := vehs[0].(*Obj)
	if v0.Str("vehicleId") != "2670" || v0.Str("lineId") != "1" || v0.Str("destination") != "Mataró Parc" {
		t.Fatalf("v0 identity mismatch: %+v", v0)
	}
	if v0.Num("lat") != 41.541235 || v0.Num("lon") != 2.441235 {
		t.Fatalf("v0 coords rounding mismatch: lat=%v lon=%v", v0.Num("lat"), v0.Num("lon"))
	}
	if v0.Num("bearing") != 270 || v0.Get("hasSpeed") != true || v0.Num("speedKmh") != 36 {
		t.Fatalf("v0 kinematics mismatch: bearing=%v hasSpeed=%v speedKmh=%v", v0.Num("bearing"), v0.Get("hasSpeed"), v0.Num("speedKmh"))
	}
	if v0.Str("delayFormatted") != "+3 min retard" || v0.Num("delayMins") != 3 {
		t.Fatalf("v0 delay mismatch: %v %q", v0.Get("delayMins"), v0.Str("delayFormatted"))
	}
	if v0.Get("freshness").(*Obj).Get("observedAt") == nil {
		t.Fatalf("v0 expected non-nil observedAt")
	}

	// Missing VehicleRef defaults to "Bus", missing LineRef falls back to requested "7",
	// negative velocity gives hasSpeed=false, negative delay formats as avançat, missing RecordedAtTime falls back to ts.
	v1 := vehs[1].(*Obj)
	if v1.Str("vehicleId") != "Bus" || v1.Str("lineId") != "7" {
		t.Fatalf("v1 defaults mismatch: vehicleId=%q lineId=%q", v1.Str("vehicleId"), v1.Str("lineId"))
	}
	if v1.Get("hasSpeed") != false || v1.Get("speedKmh") != nil {
		t.Fatalf("v1 negative velocity should disable speed: %+v", v1)
	}
	if v1.Str("delayFormatted") != "-2 min avançat" || v1.Str("recordedAt") != recentISO {
		t.Fatalf("v1 delay/recordedAt mismatch: %q %q", v1.Str("delayFormatted"), v1.Str("recordedAt"))
	}
	if v1.Get("freshness").(*Obj).Get("observedAt") != nil {
		t.Fatalf("v1 missing RecordedAtTime should yield nil observedAt")
	}

	// Zero delay -> "Puntual".
	v2 := vehs[2].(*Obj)
	if v2.Str("delayFormatted") != "Puntual" || v2.Num("delayMins") != 0 {
		t.Fatalf("v2 zero delay mismatch: %v %q", v2.Get("delayMins"), v2.Str("delayFormatted"))
	}

	// Missing delay -> "Sense dades de retard".
	v3 := vehs[3].(*Obj)
	if v3.Get("hasDelay") != false || v3.Str("delayFormatted") != "Sense dades de retard" {
		t.Fatalf("v3 missing delay mismatch: %v %q", v3.Get("hasDelay"), v3.Str("delayFormatted"))
	}
}

func TestSiriParseArrivalsEdgeCases(t *testing.T) {
	w, c := newTestSiriClient(t)
	now := nowMs()
	recentISO := isoString(now - 5000)

	// 1. Live delayed (+3 min), arriving in 8 min, valid coords.
	expDelayed := isoString(now + 8*60*1000)
	aimDelayed := isoString(now + 5*60*1000)
	// 2. Live early (-2 min), arriving in -1 min (clamped to minutesAway=0), out-of-bounds coords.
	expEarly := isoString(now - 1*60*1000)
	aimEarly := isoString(now + 1*60*1000)
	// 3. Timetable-only (no ExpectedArrivalTime) with <Delay>PT0S</Delay> -> on-time, arriving in 4 min.
	aimOnTime := isoString(now + 4*60*1000)
	// 4. Timetable-only with no Delay -> scheduled, arriving in 12 min.
	aimScheduled := isoString(now + 12*60*1000)
	// 5. Stale arrival (-10 min, diffMin < -2) -> filtered out.
	expStale := isoString(now - 10*60*1000)
	// 6. Very old arrival (>1h ago) -> filtered out.
	expAncient := isoString(now - 2*3600*1000)

	xml := fmt.Sprintf(`<StopMonitoringDelivery><Status>true</Status>
		<MonitoredStopVisit>
			<RecordedAtTime>%s</RecordedAtTime>
			<LineRef>1</LineRef>
			<PublishedLineName>L1</PublishedLineName>
			<DestinationName>Hospital</DestinationName>
			<VehicleRef>2670</VehicleRef>
			<ExpectedArrivalTime>%s</ExpectedArrivalTime>
			<AimedArrivalTime>%s</AimedArrivalTime>
			<Latitude>41.545</Latitude>
			<Longitude>2.445</Longitude>
		</MonitoredStopVisit>
		<MonitoredStopVisit>
			<LineRef>2</LineRef>
			<VehicleRef>2671</VehicleRef>
			<ExpectedArrivalTime>%s</ExpectedArrivalTime>
			<AimedArrivalTime>%s</AimedArrivalTime>
			<Latitude>39.0</Latitude>
			<Longitude>1.0</Longitude>
		</MonitoredStopVisit>
		<MonitoredStopVisit>
			<LineRef>3</LineRef>
			<AimedArrivalTime>%s</AimedArrivalTime>
			<Delay>PT0S</Delay>
		</MonitoredStopVisit>
		<MonitoredStopVisit>
			<LineRef>4</LineRef>
			<AimedArrivalTime>%s</AimedArrivalTime>
		</MonitoredStopVisit>
		<MonitoredStopVisit>
			<LineRef>5</LineRef>
			<ExpectedArrivalTime>%s</ExpectedArrivalTime>
		</MonitoredStopVisit>
		<MonitoredStopVisit>
			<LineRef>6</LineRef>
			<ExpectedArrivalTime>%s</ExpectedArrivalTime>
		</MonitoredStopVisit>
		<MonitoredStopVisit>
			<LineRef>7</LineRef>
			<ExpectedArrivalTime>not-a-date</ExpectedArrivalTime>
		</MonitoredStopVisit>
		<MonitoredStopVisit>
			<LineRef>8</LineRef>
		</MonitoredStopVisit>
	</StopMonitoringDelivery>`,
		recentISO, expDelayed, aimDelayed,
		expEarly, aimEarly,
		aimOnTime,
		aimScheduled,
		expStale,
		expAncient,
	)

	c.soap = func(action, body string) (int, string, error) {
		return 200, xml, nil
	}

	w.mu.Lock()
	arrivals, err := c.parseArrivals("<env/>")
	w.mu.Unlock()
	if err != nil {
		t.Fatalf("parseArrivals error: %v", err)
	}
	if len(arrivals) != 4 {
		t.Fatalf("got %d arrivals, want 4", len(arrivals))
	}
	if c.rejectedFixes != 1 {
		t.Fatalf("rejectedFixes = %v, want 1", c.rejectedFixes)
	}

	// Sorted by rawDiff ascending: L2 (-1m), L3 (4m), L1 (8m), L4 (12m).
	a0 := arrivals[0].(*Obj)
	if a0.Str("lineId") != "2" || a0.Num("minutesAway") != 0 || a0.Str("delayStatus") != "early" || a0.Str("delayBadgeText") != "2 min avançat" {
		t.Fatalf("a0 mismatch: %+v", a0)
	}
	if a0.Get("busCoords") != nil || a0.Get("isRealTime") != true {
		t.Fatalf("a0 coords/realtime mismatch: %+v", a0)
	}

	a1 := arrivals[1].(*Obj)
	if a1.Str("lineId") != "3" || a1.Str("delayStatus") != "on-time" || a1.Str("delayBadgeText") != "Puntual" {
		t.Fatalf("a1 mismatch: %+v", a1)
	}
	if a1.Get("isRealTime") != false || a1.Get("freshness").(*Obj).Str("source") != "timetable" {
		t.Fatalf("a1 should be timetable: %+v", a1)
	}

	a2 := arrivals[2].(*Obj)
	if a2.Str("lineId") != "1" || a2.Str("delayStatus") != "delayed" || a2.Str("delayBadgeText") != "+3 min retard" {
		t.Fatalf("a2 mismatch: %+v", a2)
	}
	coords, ok := a2.Get("busCoords").(*Obj)
	if !ok || coords.Num("lat") != 41.545 || coords.Num("lon") != 2.445 {
		t.Fatalf("a2 busCoords mismatch: %+v", a2.Get("busCoords"))
	}

	a3 := arrivals[3].(*Obj)
	if a3.Str("lineId") != "4" || a3.Str("delayStatus") != "scheduled" || a3.Str("delayBadgeText") != "Horari previst" || a3.Get("delayMins") != nil {
		t.Fatalf("a3 mismatch: %+v", a3)
	}
}

func TestSiriGetLiveVehiclesCacheBreakerSoapAndRPC(t *testing.T) {
	t.Run("invalid lineRef rejected", func(t *testing.T) {
		w, c := newTestSiriClient(t)
		w.mu.Lock()
		_, err := c.getLiveVehicles("1<bad>")
		w.mu.Unlock()
		if err == nil {
			t.Fatalf("expected error for unsafe lineRef")
		}
	})

	t.Run("SOAP success, fresh cache hit, SOAP failures with stale fallback, circuit open, and redaction", func(t *testing.T) {
		w, c := newTestSiriClient(t)
		var soapCalls int
		failMode := false
		c.soap = func(action, body string) (int, string, error) {
			soapCalls++
			if failMode {
				return 0, "", errors.New("upstream error exposing " + testSiriAccountKey)
			}
			return 200, `<VehicleMonitoringDelivery><Status>true</Status>
				<VehicleActivity>
					<LineRef>1</LineRef>
					<VehicleRef>2670</VehicleRef>
					<Latitude>41.5400</Latitude>
					<Longitude>2.4400</Longitude>
				</VehicleActivity>
			</VehicleMonitoringDelivery>`, nil
		}

		// 1. Cold fetch populates cache.
		w.mu.Lock()
		v1, err := c.getLiveVehicles("1")
		w.mu.Unlock()
		if err != nil || len(*v1) != 1 || soapCalls != 1 {
			t.Fatalf("cold fetch failed: err=%v len=%d calls=%d", err, len(*v1), soapCalls)
		}

		// 2. Fresh cache hit within 20s TTL does not call SOAP.
		w.mu.Lock()
		v2, err := c.getLiveVehicles("1")
		w.mu.Unlock()
		if err != nil || v2 != v1 || soapCalls != 1 {
			t.Fatalf("expected fresh cache hit without SOAP call: calls=%d", soapCalls)
		}

		// 3. Expire 20s cache TTL (keep within 10m stale window) and fail SOAP twice to trip breaker.
		failMode = true
		c.cache["veh_1"].ts = float64(nowMs()) - c.cacheTtlMs - 1000
		firstLogs := captureLog(t, func() {
			w.mu.Lock()
			stale1, err1 := c.getLiveVehicles("1")
			w.mu.Unlock()
			if err1 != nil || len(*stale1) != 1 {
				t.Fatalf("1st failure fallback failed: err=%v len=%d", err1, len(*stale1))
			}
			if (*stale1)[0].(*Obj).Get("isEstimated") != true {
				t.Fatalf("expected stale vehicle to be marked isEstimated=true")
			}
			// Cached original remains unmutated.
			if (*c.cache["veh_1"].data)[0].(*Obj).Get("isEstimated") != false {
				t.Fatalf("cached vehicle was mutated by fallback")
			}
		})
		if strings.Contains(firstLogs, testSiriAccountKey) {
			t.Fatalf("accountKey leaked in transport error log: %q", firstLogs)
		}
		if !strings.Contains(firstLogs, "[SIRI Error] GetVehicleMonitoring(1): upstream error exposing [REDACTED]") {
			t.Fatalf("expected redacted transport error log, got: %q", firstLogs)
		}

		// 2nd failure trips the circuit breaker; transport error log still redacts accountKey.
		secondLogs := captureLog(t, func() {
			w.mu.Lock()
			stale2, err2 := c.getLiveVehicles("1")
			w.mu.Unlock()
			if err2 != nil || len(*stale2) != 1 {
				t.Fatalf("2nd failure fallback failed: err=%v len=%d", err2, len(*stale2))
			}
		})
		if !strings.Contains(secondLogs, "[SIRI Error] GetVehicleMonitoring(1): upstream error exposing [REDACTED]") {
			t.Fatalf("expected redacted transport error log on 2nd failure, got: %q", secondLogs)
		}
		if !c.isCircuitOpen() || soapCalls != 3 {
			t.Fatalf("expected circuit open after 2 failures: open=%v calls=%d", c.isCircuitOpen(), soapCalls)
		}

		// 4. While circuit is open with valid stale cache, serves staleVehicles without calling SOAP.
		w.mu.Lock()
		staleOpen, err := c.getLiveVehicles("1")
		w.mu.Unlock()
		if err != nil || len(*staleOpen) != 1 || soapCalls != 3 {
			t.Fatalf("open circuit stale fallback failed: err=%v len=%d calls=%d", err, len(*staleOpen), soapCalls)
		}

		// 5. While circuit is open with expired stale cache (>10m), returns empty slice without calling SOAP.
		c.cache["veh_1"].ts = float64(nowMs()) - c.staleFallbackTtlMs - 1000
		w.mu.Lock()
		emptyOpen, err := c.getLiveVehicles("1")
		w.mu.Unlock()
		if err != nil || len(*emptyOpen) != 0 || soapCalls != 3 {
			t.Fatalf("open circuit expired cache should return empty: err=%v len=%d calls=%d", err, len(*emptyOpen), soapCalls)
		}

		// 6. Close circuit, keep cache expired, fail SOAP -> returns emptyArr().
		c.circuitOpenUntil = float64(nowMs()) - 1
		captureLog(t, func() {
			w.mu.Lock()
			emptyFail, err := c.getLiveVehicles("1")
			w.mu.Unlock()
			if err != nil || len(*emptyFail) != 0 {
				t.Fatalf("expired cache SOAP failure should return empty: err=%v len=%d", err, len(*emptyFail))
			}
		})
	})

	t.Run("RPC success, failure with stale fallback, and non-slice empty fallback", func(t *testing.T) {
		w, c := newTestSiriClient(t)
		mode := "ok"
		c.setRpcBackend(func(op string, args *Obj) (any, error) {
			if op != "getMataroLiveVehicles" {
				t.Fatalf("unexpected RPC op: %q", op)
			}
			switch mode {
			case "ok":
				return []any{O("vehicleId", "2680", "isEstimated", false, "isRealTime", true)}, nil
			case "err":
				return nil, errors.New("rpc down")
			default:
				return "not-a-slice", nil
			}
		})

		w.mu.Lock()
		res, err := c.getLiveVehicles("2")
		w.mu.Unlock()
		if err != nil || len(*res) != 1 {
			t.Fatalf("RPC success failed: err=%v len=%d", err, len(*res))
		}

		// Expire fresh TTL, keep within stale window, fail RPC -> serves stale fallback.
		c.cache["veh_2"].ts = float64(nowMs()) - c.cacheTtlMs - 1000
		mode = "err"
		captureLog(t, func() {
			w.mu.Lock()
			stale, err := c.getLiveVehicles("2")
			w.mu.Unlock()
			if err != nil || len(*stale) != 1 || (*stale)[0].(*Obj).Get("isEstimated") != true {
				t.Fatalf("RPC failure stale fallback failed: err=%v stale=%+v", err, stale)
			}
		})

		// Expire stale window and return non-slice -> returns emptyArr().
		c.cache["veh_2"].ts = float64(nowMs()) - c.staleFallbackTtlMs - 1000
		mode = "badtype"
		w.mu.Lock()
		empty, err := c.getLiveVehicles("2")
		w.mu.Unlock()
		if err != nil || len(*empty) != 0 {
			t.Fatalf("RPC non-slice should return empty: err=%v len=%d", err, len(*empty))
		}
	})
}

func TestSiriGetStopArrivalsCacheBreakerSoapAndRPC(t *testing.T) {
	t.Run("invalid stopId or lineRef rejected", func(t *testing.T) {
		w, c := newTestSiriClient(t)
		w.mu.Lock()
		_, err1 := c.getStopArrivals("bad<id>", "1")
		_, err2 := c.getStopArrivals("42", "bad<line>")
		w.mu.Unlock()
		if err1 == nil || err2 == nil {
			t.Fatalf("expected assertSafeRef errors: err1=%v err2=%v", err1, err2)
		}
	})

	t.Run("SOAP success, fresh cache, bypassCache, SOAP fault fallback, circuit open", func(t *testing.T) {
		w, c := newTestSiriClient(t)
		expISO := isoString(nowMs() + 5*60*1000)
		var soapCalls int
		failMode := false
		c.soap = func(action, body string) (int, string, error) {
			soapCalls++
			if failMode {
				return 200, `<soap:Envelope><soap:Body><soap:Fault><faultstring>bad</faultstring></soap:Fault></soap:Body></soap:Envelope>`, nil
			}
			return 200, fmt.Sprintf(`<StopMonitoringDelivery><Status>true</Status>
				<MonitoredStopVisit>
					<LineRef>1</LineRef>
					<VehicleRef>2675</VehicleRef>
					<ExpectedArrivalTime>%s</ExpectedArrivalTime>
					<AimedArrivalTime>%s</AimedArrivalTime>
				</MonitoredStopVisit>
			</StopMonitoringDelivery>`, expISO, expISO), nil
		}

		// 1. Cold fetch via getStopArrivals (normalizes "42" -> "1042").
		w.mu.Lock()
		a1, err := c.getStopArrivals("42", "1")
		w.mu.Unlock()
		if err != nil || len(a1) != 1 || soapCalls != 1 {
			t.Fatalf("cold arrivals fetch failed: err=%v len=%d calls=%d", err, len(a1), soapCalls)
		}

		// 2. Fresh cache hit.
		w.mu.Lock()
		a2, err := c.getStopArrivals("42", "1")
		w.mu.Unlock()
		if err != nil || len(a2) != 1 || soapCalls != 1 {
			t.Fatalf("expected fresh arrivals cache hit: calls=%d", soapCalls)
		}

		// 3. bypassCache=true calls SOAP even while cache is fresh.
		w.mu.Lock()
		_, err = c.getStopArrivalsOpt("42", "1", true, false)
		w.mu.Unlock()
		if err != nil || soapCalls != 2 {
			t.Fatalf("bypassCache should call SOAP: err=%v calls=%d", err, soapCalls)
		}

		// 4. Expire 20s TTL (keep within 10m stale window), trigger SOAP fault twice to trip breaker.
		failMode = true
		c.cache["stop_1042_1"].ts = float64(nowMs()) - c.cacheTtlMs - 1000
		captureLog(t, func() {
			w.mu.Lock()
			stale1, err1 := c.getStopArrivals("42", "1")
			w.mu.Unlock()
			if err1 != nil || len(stale1) != 1 {
				t.Fatalf("1st arrivals fallback failed: err=%v len=%d", err1, len(stale1))
			}
			item := stale1[0].(*Obj)
			if item.Get("isEstimated") != true || item.Get("isRealTime") != false || item.Get("freshness").(*Obj).Get("fallback") != true {
				t.Fatalf("stale arrival flags wrong: %+v", item)
			}
			// Cached item must remain unmutated.
			cachedItem := (*c.cache["stop_1042_1"].data)[0].(*Obj)
			if cachedItem.Get("isRealTime") != true || cachedItem.Get("freshness").(*Obj).Get("fallback") == true {
				t.Fatalf("cached arrival was mutated by stale fallback")
			}

			// 2nd failure trips circuit breaker.
			w.mu.Lock()
			_, _ = c.getStopArrivals("42", "1")
			w.mu.Unlock()
		})
		if !c.isCircuitOpen() || soapCalls != 4 {
			t.Fatalf("expected circuit open after 2 SOAP faults: open=%v calls=%d", c.isCircuitOpen(), soapCalls)
		}

		// 5. Open circuit serves stale cache without calling SOAP.
		w.mu.Lock()
		staleOpen, err := c.getStopArrivals("42", "1")
		w.mu.Unlock()
		if err != nil || len(staleOpen) != 1 || soapCalls != 4 {
			t.Fatalf("open circuit stale arrivals failed: err=%v len=%d calls=%d", err, len(staleOpen), soapCalls)
		}

		// 6. Open circuit with expired stale cache returns empty slice.
		c.cache["stop_1042_1"].ts = float64(nowMs()) - c.staleFallbackTtlMs - 1000
		w.mu.Lock()
		emptyOpen, err := c.getStopArrivals("42", "1")
		w.mu.Unlock()
		if err != nil || len(emptyOpen) != 0 || soapCalls != 4 {
			t.Fatalf("open circuit expired arrivals should return empty: err=%v len=%d calls=%d", err, len(emptyOpen), soapCalls)
		}

		// 7. Closed circuit + expired cache + SOAP failure returns empty slice.
		c.circuitOpenUntil = float64(nowMs()) - 1
		captureLog(t, func() {
			w.mu.Lock()
			emptyFail, err := c.getStopArrivals("42", "1")
			w.mu.Unlock()
			if err != nil || len(emptyFail) != 0 {
				t.Fatalf("expired arrivals SOAP failure should return empty: err=%v len=%d", err, len(emptyFail))
			}
		})
	})

	t.Run("RPC success, RPC error stale fallback, direct=true bypasses RPC", func(t *testing.T) {
		w, c := newTestSiriClient(t)
		rpcMode := "ok"
		var rpcCalls, soapCalls int
		c.setRpcBackend(func(op string, args *Obj) (any, error) {
			rpcCalls++
			if op != "getMataroStopArrivals" {
				t.Fatalf("unexpected RPC op: %q", op)
			}
			switch rpcMode {
			case "ok":
				return []any{O("lineId", "1", "isRealTime", true, "freshness", O("source", "live"))}, nil
			case "err":
				return nil, errors.New("SIRI upstream_error")
			default:
				return 42, nil
			}
		})
		expISO := isoString(nowMs() + 6*60*1000)
		c.soap = func(action, body string) (int, string, error) {
			soapCalls++
			return 200, fmt.Sprintf(`<StopMonitoringDelivery><Status>true</Status>
				<MonitoredStopVisit><LineRef>1</LineRef><ExpectedArrivalTime>%s</ExpectedArrivalTime></MonitoredStopVisit>
			</StopMonitoringDelivery>`, expISO), nil
		}

		// RPC success.
		w.mu.Lock()
		a1, err := c.getStopArrivals("50", "1")
		w.mu.Unlock()
		if err != nil || len(a1) != 1 || rpcCalls != 1 || soapCalls != 0 {
			t.Fatalf("RPC arrivals failed: err=%v len=%d rpc=%d soap=%d", err, len(a1), rpcCalls, soapCalls)
		}

		// Expire fresh TTL, fail RPC -> serves stale fallback & records error.
		c.cache["stop_1050_1"].ts = float64(nowMs()) - c.cacheTtlMs - 1000
		rpcMode = "err"
		captureLog(t, func() {
			w.mu.Lock()
			stale, err := c.getStopArrivals("50", "1")
			w.mu.Unlock()
			if err != nil || len(stale) != 1 || stale[0].(*Obj).Get("freshness").(*Obj).Get("fallback") != true {
				t.Fatalf("RPC error stale fallback failed: err=%v stale=%+v", err, stale)
			}
		})
		if c.lastError != "upstream_error" {
			t.Fatalf("expected lastError=upstream_error, got %v", c.lastError)
		}

		// Expire stale window, non-slice RPC result -> empty slice.
		c.cache["stop_1050_1"].ts = float64(nowMs()) - c.staleFallbackTtlMs - 1000
		rpcMode = "badtype"
		w.mu.Lock()
		empty, err := c.getStopArrivals("50", "1")
		w.mu.Unlock()
		if err != nil || len(empty) != 0 {
			t.Fatalf("RPC non-slice should return empty: err=%v len=%d", err, len(empty))
		}

		// direct=true bypasses RPC and calls SOAP directly.
		w.mu.Lock()
		directRes, err := c.getStopArrivalsOpt("50", "1", true, true)
		w.mu.Unlock()
		if err != nil || len(*directRes) != 1 || soapCalls != 1 {
			t.Fatalf("direct=true should use SOAP: err=%v len=%d soap=%d", err, len(*directRes), soapCalls)
		}
	})
}

func TestSiriRequestCoalescing(t *testing.T) {
	t.Run("getLiveVehicles coalesces concurrent callers", func(t *testing.T) {
		w, c := newTestSiriClient(t)
		entered := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32
		c.soap = func(action, body string) (int, string, error) {
			calls.Add(1)
			close(entered)
			<-release
			return 200, `<VehicleMonitoringDelivery><Status>true</Status>
				<VehicleActivity><LineRef>1</LineRef><VehicleRef>2670</VehicleRef><Latitude>41.54</Latitude><Longitude>2.44</Longitude></VehicleActivity>
			</VehicleMonitoringDelivery>`, nil
		}

		var res1, res2 *[]any
		var err1, err2 error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			w.mu.Lock()
			res1, err1 = c.getLiveVehicles("1")
			w.mu.Unlock()
		}()
		<-entered

		g2Locked := make(chan struct{})
		go func() {
			defer wg.Done()
			w.mu.Lock()
			close(g2Locked)
			res2, err2 = c.getLiveVehicles("1")
			w.mu.Unlock()
		}()
		<-g2Locked
		// Acquiring w.mu succeeds only after goroutine 2 enters w.await(<-f.done).
		w.mu.Lock()
		w.mu.Unlock()
		close(release)
		wg.Wait()

		if err1 != nil || err2 != nil || calls.Load() != 1 || res1 != res2 || len(*res1) != 1 {
			t.Fatalf("vehicles coalesce failed: calls=%d err1=%v err2=%v samePtr=%v", calls.Load(), err1, err2, res1 == res2)
		}
	})

	t.Run("getStopArrivalsOpt and coalesce share inflight flight", func(t *testing.T) {
		w, c := newTestSiriClient(t)
		expISO := isoString(nowMs() + 5*60*1000)
		entered := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32
		c.soap = func(action, body string) (int, string, error) {
			calls.Add(1)
			close(entered)
			<-release
			return 200, fmt.Sprintf(`<StopMonitoringDelivery><Status>true</Status>
				<MonitoredStopVisit><LineRef>1</LineRef><ExpectedArrivalTime>%s</ExpectedArrivalTime></MonitoredStopVisit>
			</StopMonitoringDelivery>`, expISO), nil
		}

		var res1, res2, res3 *[]any
		var err1, err2 error
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			w.mu.Lock()
			res1, err1 = c.getStopArrivalsOpt("42", "1", false, false)
			w.mu.Unlock()
		}()
		<-entered

		g2Locked := make(chan struct{})
		go func() {
			defer wg.Done()
			w.mu.Lock()
			close(g2Locked)
			res2, err2 = c.getStopArrivalsOpt("42", "1", false, false)
			w.mu.Unlock()
		}()
		<-g2Locked
		w.mu.Lock()
		w.mu.Unlock()

		// Also join directly via c.coalesce on the same inflight key.
		g3Locked := make(chan struct{})
		go func() {
			defer wg.Done()
			w.mu.Lock()
			close(g3Locked)
			res3 = c.coalesce("stop_1042_1", func() *[]any { return emptyArr() })
			w.mu.Unlock()
		}()
		<-g3Locked
		w.mu.Lock()
		w.mu.Unlock()

		close(release)
		wg.Wait()

		if err1 != nil || err2 != nil || calls.Load() != 1 || res1 != res2 || res1 != res3 || len(*res1) != 1 {
			t.Fatalf("arrivals coalesce failed: calls=%d err1=%v err2=%v same12=%v same13=%v", calls.Load(), err1, err2, res1 == res2, res1 == res3)
		}
	})
}

func TestSiriCallSoapFallsBackToBrowserUserAgentOnWafPage(t *testing.T) {
	waf := `<html><head><title>Request Rejected</title></head><body>The requested URL was rejected.</body></html>`
	okXML := `<soap:Envelope><soap:Body><VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery></soap:Body></soap:Envelope>`

	t.Run("primary app UA rejected, browser UA fallback serves SOAP", func(t *testing.T) {
		_, c := newTestSiriClient(t)
		var uas []string
		c.soapUA = func(action, body, ua string) (int, string, error) {
			uas = append(uas, ua)
			if ua == siriPrimaryUserAgent {
				return 200, waf, nil
			}
			return 200, okXML, nil
		}
		status, body, err := c.callSoap("GetVehicleMonitoring", "<env/>")
		if err != nil || status != 200 || body != okXML {
			t.Fatalf("fallback result mismatch: status=%d err=%v body=%q", status, err, body)
		}
		if len(uas) != 2 || uas[0] != siriPrimaryUserAgent || uas[1] != siriFallbackUserAgent {
			t.Fatalf("UA attempts = %q, want app then browser fallback", uas)
		}
	})

	t.Run("primary app UA succeeds and no fallback is made", func(t *testing.T) {
		_, c := newTestSiriClient(t)
		var calls int
		c.soapUA = func(action, body, ua string) (int, string, error) {
			calls++
			if ua != siriPrimaryUserAgent {
				t.Fatalf("unexpected UA %q", ua)
			}
			return 200, okXML, nil
		}
		status, body, err := c.callSoap("GetVehicleMonitoring", "<env/>")
		if err != nil || status != 200 || body != okXML || calls != 1 {
			t.Fatalf("primary attempt failed: status=%d err=%v calls=%d", status, err, calls)
		}
	})

	t.Run("transport error is not retried with another UA", func(t *testing.T) {
		_, c := newTestSiriClient(t)
		var calls int
		c.soapUA = func(action, body, ua string) (int, string, error) {
			calls++
			return 0, "", errors.New("dial failed")
		}
		if _, _, err := c.callSoap("GetVehicleMonitoring", "<env/>"); err == nil {
			t.Fatalf("expected transport error")
		}
		if calls != 1 {
			t.Fatalf("calls = %d, want 1", calls)
		}
	})

	t.Run("non-WAF error responses are not retried", func(t *testing.T) {
		_, c := newTestSiriClient(t)
		var calls int
		c.soapUA = func(action, body, ua string) (int, string, error) {
			calls++
			return 500, "<soap:Envelope/>", nil
		}
		status, _, err := c.callSoap("GetVehicleMonitoring", "<env/>")
		if err != nil || status != 500 || calls != 1 {
			t.Fatalf("expected single 500 attempt: status=%d err=%v calls=%d", status, err, calls)
		}
	})

	t.Run("both attempts rejected returns rejected response after two calls", func(t *testing.T) {
		_, c := newTestSiriClient(t)
		var calls int
		c.soapUA = func(action, body, ua string) (int, string, error) {
			calls++
			return 200, waf, nil
		}
		status, body, err := c.callSoap("GetVehicleMonitoring", "<env/>")
		if err != nil || status != 200 || body != waf || calls != 2 {
			t.Fatalf("expected two WAF attempts: status=%d err=%v calls=%d", status, err, calls)
		}
	})

	t.Run("403 WAF page triggers fallback to browser UA", func(t *testing.T) {
		_, c := newTestSiriClient(t)
		var uas []string
		c.soapUA = func(action, body, ua string) (int, string, error) {
			uas = append(uas, ua)
			if ua == siriPrimaryUserAgent {
				return 403, waf, nil
			}
			return 200, okXML, nil
		}
		status, body, err := c.callSoap("GetVehicleMonitoring", "<env/>")
		if err != nil || status != 200 || body != okXML {
			t.Fatalf("403 fallback mismatch: status=%d err=%v body=%q", status, err, body)
		}
		if len(uas) != 2 || uas[0] != siriPrimaryUserAgent || uas[1] != siriFallbackUserAgent {
			t.Fatalf("UA attempts = %q, want app then browser fallback", uas)
		}
	})

	t.Run("large SOAP response mentioning rejected text is not retried", func(t *testing.T) {
		_, c := newTestSiriClient(t)
		largeXML := `<soap:Envelope><soap:Body><Description>The requested URL was rejected</Description>` +
			strings.Repeat("x", siriWafMaxBodyBytes) + `</soap:Body></soap:Envelope>`
		var calls int
		c.soapUA = func(action, body, ua string) (int, string, error) {
			calls++
			return 200, largeXML, nil
		}
		status, body, err := c.callSoap("GetVehicleMonitoring", "<env/>")
		if err != nil || status != 200 || body != largeXML || calls != 1 {
			t.Fatalf("expected single attempt for large XML: status=%d err=%v calls=%d", status, err, calls)
		}
	})
}

func TestSiriNewSoapRequestSetsRequiredHeaders(t *testing.T) {
	_, c := newTestSiriClient(t)
	for _, ua := range []string{siriPrimaryUserAgent, siriFallbackUserAgent} {
		req, err := c.newSoapRequest("GetVehicleMonitoring", "<env/>", ua)
		if err != nil {
			t.Fatalf("newSoapRequest(%q) error: %v", ua, err)
		}
		if got := req.Header.Get("Accept"); got != "*/*" {
			t.Fatalf("Accept header = %q, want %q (WAF rejects missing Accept)", got, "*/*")
		}
		if got := req.Header.Get("User-Agent"); got != ua {
			t.Fatalf("User-Agent = %q, want %q", got, ua)
		}
		if got := req.Header.Get("Content-Type"); got != "text/xml; charset=utf-8" {
			t.Fatalf("Content-Type = %q, want text/xml; charset=utf-8", got)
		}
		if got := req.Header.Get("SOAPAction"); got != "http://tempuri.org/GetVehicleMonitoring" {
			t.Fatalf("SOAPAction = %q, want http://tempuri.org/GetVehicleMonitoring", got)
		}
		if req.ContentLength != int64(len("<env/>")) {
			t.Fatalf("ContentLength = %d, want %d", req.ContentLength, len("<env/>"))
		}
	}
}

func TestSiriParseVehiclesRejectsExpiredRecordedAtTime(t *testing.T) {
	w, c := newTestSiriClient(t)
	now := nowMs()
	expiredISO := isoString(now - 11*60*1000)
	stale60sISO := isoString(now - 60*1000)
	nowISO := isoString(now)

	xml := fmt.Sprintf(`<VehicleMonitoringDelivery><Status>true</Status>
		<VehicleActivity>
			<RecordedAtTime>%s</RecordedAtTime>
			<LineRef>1</LineRef>
			<VehicleRef>2670</VehicleRef>
			<Latitude>41.541</Latitude>
			<Longitude>2.441</Longitude>
		</VehicleActivity>
		<VehicleActivity>
			<RecordedAtTime>%s</RecordedAtTime>
			<LineRef>1</LineRef>
			<VehicleRef>2671</VehicleRef>
			<Latitude>41.542</Latitude>
			<Longitude>2.442</Longitude>
		</VehicleActivity>
		<VehicleActivity>
			<LineRef>1</LineRef>
			<VehicleRef>2672</VehicleRef>
			<Latitude>41.543</Latitude>
			<Longitude>2.443</Longitude>
		</VehicleActivity>
	</VehicleMonitoringDelivery>`, expiredISO, stale60sISO)

	c.soap = func(action, body string) (int, string, error) {
		return 200, xml, nil
	}

	w.mu.Lock()
	vehs, err := c.parseVehicles("1", nowISO, "<env/>")
	w.mu.Unlock()
	if err != nil {
		t.Fatalf("parseVehicles error: %v", err)
	}
	if len(vehs) != 2 {
		t.Fatalf("got %d vehicles, want 2 (expired 11-min vehicle must be excluded)", len(vehs))
	}
	if c.rejectedFixes != 1 {
		t.Fatalf("rejectedFixes = %v, want 1", c.rejectedFixes)
	}

	v0 := vehs[0].(*Obj)
	if v0.Str("vehicleId") != "2671" {
		t.Fatalf("v0 vehicleId = %q, want 2671", v0.Str("vehicleId"))
	}
	if v0.ObjAt("freshness").Get("observedAt") == nil {
		t.Fatalf("v0 expected non-nil freshness.observedAt")
	}

	v1 := vehs[1].(*Obj)
	if v1.Str("vehicleId") != "2672" {
		t.Fatalf("v1 vehicleId = %q, want 2672", v1.Str("vehicleId"))
	}
	if v1.ObjAt("freshness").Get("observedAt") != nil {
		t.Fatalf("v1 missing RecordedAtTime should yield nil freshness.observedAt, got %v", v1.ObjAt("freshness").Get("observedAt"))
	}
	if v1.Str("recordedAt") != nowISO {
		t.Fatalf("v1 recordedAt = %q, want %q", v1.Str("recordedAt"), nowISO)
	}
}

type siriRoundTripFunc func(*http.Request) (*http.Response, error)

func (f siriRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type siriErrReadCloser struct {
	err    error
	closed bool
}

func (r *siriErrReadCloser) Read(_ []byte) (int, error) {
	return 0, r.err
}

func (r *siriErrReadCloser) Close() error {
	r.closed = true
	return nil
}

type siriRepeatReader byte

func (b siriRepeatReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}

// newTestSiriTransportClient wires a SiriClient with nil c.soap and c.soapUA to
// an in-memory http.RoundTripper in nodeClientCache and a deterministic clock in
// upstreamGuard. Callers must not use t.Parallel() because nodeClientCache and
// upstreamGuard.nowFn are package-level globals.
func newTestSiriTransportClient(t *testing.T, host string, rt http.RoundTripper) (*SiriClient, string, func(time.Duration)) {
	t.Helper()

	_, c := newTestSiriClient(t)
	c.hostname = host
	c.soap = nil
	c.soapUA = nil

	lowerHost := strings.ToLower(host)
	backoffKey := "siri:" + lowerHost
	cacheKey := nodeClientKey{
		host:    lowerHost,
		dataDir: srcDataDir(),
		idle:    3500 * time.Millisecond,
	}

	nodeClientMu.Lock()
	prevClient, hadPrev := nodeClientCache[cacheKey]
	nodeClientCache[cacheKey] = &http.Client{
		Transport: rt,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	nodeClientMu.Unlock()

	var clockMu sync.Mutex
	curNow := time.Date(2026, time.December, 21, 12, 0, 0, 0, time.UTC)

	upstreamGuard.reset(backoffKey)
	upstreamGuard.mu.Lock()
	origNowFn := upstreamGuard.nowFn
	upstreamGuard.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	}
	upstreamGuard.mu.Unlock()

	t.Cleanup(func() {
		nodeClientMu.Lock()
		if hadPrev {
			nodeClientCache[cacheKey] = prevClient
		} else {
			delete(nodeClientCache, cacheKey)
		}
		nodeClientMu.Unlock()

		upstreamGuard.reset(backoffKey)
		upstreamGuard.mu.Lock()
		upstreamGuard.nowFn = origNowFn
		upstreamGuard.mu.Unlock()
	})

	advance := func(d time.Duration) {
		clockMu.Lock()
		curNow = curNow.Add(d)
		clockMu.Unlock()
	}

	return c, backoffKey, advance
}

func TestSiriPostSoapTransportAndErrors(t *testing.T) {
	const testHost = "Siri-Transport.Invalid"
	const okXML = `<soap:Envelope><soap:Body><VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery></soap:Body></soap:Envelope>`

	t.Run("200 non-WAF response sends request, reads body, and clears active cooldown", func(t *testing.T) {
		var gotMethod, gotURL, gotCT, gotAction, gotUA, gotAccept, gotReqBody string
		var gotContentLength int64
		var calls int

		rt := siriRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			gotMethod = req.Method
			gotURL = req.URL.String()
			gotCT = req.Header.Get("Content-Type")
			gotAction = req.Header.Get("SOAPAction")
			gotUA = req.Header.Get("User-Agent")
			gotAccept = req.Header.Get("Accept")
			gotContentLength = req.ContentLength
			raw, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("failed reading request body: %v", err)
			}
			gotReqBody = string(raw)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/xml; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(okXML)),
				Request:    req,
			}, nil
		})

		c, backoffKey, _ := newTestSiriTransportClient(t, testHost, rt)
		upstreamGuard.recordFailure(backoffKey, http.StatusServiceUnavailable, "30", upstreamBackoffConfig{
			Base: 10 * time.Second,
			Min:  5 * time.Second,
			Max:  2 * time.Minute,
		})
		if !upstreamGuard.inCooldown(backoffKey) {
			t.Fatalf("expected pre-seeded cooldown to be active")
		}

		status, body, err := c.postSoap("GetVehicleMonitoring", "<env/>", siriPrimaryUserAgent)
		if err != nil {
			t.Fatalf("postSoap returned unexpected error: %v", err)
		}
		if status != http.StatusOK || body != okXML {
			t.Fatalf("postSoap = (%d, %q), want (200, %q)", status, body, okXML)
		}
		if calls != 1 {
			t.Fatalf("transport calls = %d, want 1", calls)
		}
		if gotMethod != http.MethodPost || gotURL != "https://"+testHost+c.path {
			t.Fatalf("request = %s %s, want POST https://%s%s", gotMethod, gotURL, testHost, c.path)
		}
		if gotCT != "text/xml; charset=utf-8" || gotAction != "http://tempuri.org/GetVehicleMonitoring" || gotUA != siriPrimaryUserAgent || gotAccept != "*/*" {
			t.Fatalf("unexpected headers: Content-Type=%q SOAPAction=%q User-Agent=%q Accept=%q", gotCT, gotAction, gotUA, gotAccept)
		}
		if gotContentLength != int64(len("<env/>")) || gotReqBody != "<env/>" {
			t.Fatalf("request payload mismatch: len=%d body=%q", gotContentLength, gotReqBody)
		}
		if upstreamGuard.inCooldown(backoffKey) {
			t.Fatalf("expected 200 non-WAF response to clear active upstreamGuard cooldown")
		}
	})

	t.Run("Do transport error is wrapped via wrapNodeErr", func(t *testing.T) {
		origErr := fakeTimeoutNetErr{msg: "i/o timeout"}
		rt := siriRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, origErr
		})

		c, _, _ := newTestSiriTransportClient(t, testHost, rt)
		status, body, err := c.postSoap("GetVehicleMonitoring", "<env/>", siriPrimaryUserAgent)
		if status != 0 || body != "" || err == nil {
			t.Fatalf("postSoap = (%d, %q, %v), want (0, \"\", error)", status, body, err)
		}
		var wrapped wrappedNodeErr
		if !errors.As(err, &wrapped) {
			t.Fatalf("expected wrappedNodeErr, got %T (%v)", err, err)
		}
		if !errors.Is(err, origErr) {
			t.Fatalf("expected wrapped error to unwrap to %v, got %v", origErr, err)
		}
		if err.Error() != "SIRI request timeout" {
			t.Fatalf("err.Error() = %q, want %q", err.Error(), "SIRI request timeout")
		}
	})

	t.Run("body read error closes response body and wraps via wrapNodeErr", func(t *testing.T) {
		readErr := errors.New("stream reset")
		rc := &siriErrReadCloser{err: readErr}
		rt := siriRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       rc,
				Request:    req,
			}, nil
		})

		c, _, _ := newTestSiriTransportClient(t, testHost, rt)
		status, body, err := c.postSoap("GetVehicleMonitoring", "<env/>", siriPrimaryUserAgent)
		if status != 0 || body != "" || err == nil {
			t.Fatalf("postSoap = (%d, %q, %v), want (0, \"\", error)", status, body, err)
		}
		if !rc.closed {
			t.Fatalf("expected response body to be closed on read error")
		}
		var wrapped wrappedNodeErr
		if !errors.As(err, &wrapped) {
			t.Fatalf("expected wrappedNodeErr, got %T (%v)", err, err)
		}
		if !errors.Is(err, readErr) {
			t.Fatalf("expected wrapped error to unwrap to %v, got %v", readErr, err)
		}
		if err.Error() != readErr.Error() {
			t.Fatalf("err.Error() = %q, want %q", err.Error(), readErr.Error())
		}
	})

	t.Run("body larger than defaultMaxBodyBytes wraps size limit error via wrapNodeErr", func(t *testing.T) {
		rt := siriRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       io.NopCloser(io.LimitReader(siriRepeatReader('x'), defaultMaxBodyBytes+1)),
				Request:    req,
			}, nil
		})

		c, _, _ := newTestSiriTransportClient(t, testHost, rt)
		status, body, err := c.postSoap("GetVehicleMonitoring", "<env/>", siriPrimaryUserAgent)
		if status != 0 || body != "" || err == nil {
			t.Fatalf("postSoap = (%d, %q, %v), want (0, \"\", error)", status, body, err)
		}
		var wrapped wrappedNodeErr
		if !errors.As(err, &wrapped) {
			t.Fatalf("expected wrappedNodeErr, got %T (%v)", err, err)
		}
		wantSubstr := fmt.Sprintf("upstream response larger than %d bytes", defaultMaxBodyBytes)
		if !strings.Contains(err.Error(), wantSubstr) {
			t.Fatalf("err.Error() = %q, want substring %q", err.Error(), wantSubstr)
		}
	})

	t.Run("invalid hostname or path returns http.NewRequest error without calling transport", func(t *testing.T) {
		var calls int
		rt := siriRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			return nil, errors.New("transport should not be invoked")
		})

		c, _, _ := newTestSiriTransportClient(t, testHost, rt)
		c.path = "/Siri/\x7f"

		if req, err := c.newSoapRequest("GetVehicleMonitoring", "<env/>", siriPrimaryUserAgent); req != nil || err == nil {
			t.Fatalf("newSoapRequest with invalid path = (%v, %v), want (nil, error)", req, err)
		}
		status, body, err := c.postSoap("GetVehicleMonitoring", "<env/>", siriPrimaryUserAgent)
		if status != 0 || body != "" || err == nil {
			t.Fatalf("postSoap with invalid path = (%d, %q, %v), want (0, \"\", error)", status, body, err)
		}
		if calls != 0 {
			t.Fatalf("transport calls = %d, want 0", calls)
		}

		c.path = "/Siri/SiriWS.asmx"
		c.hostname = "bad\nhost.invalid"
		if req, err := c.newSoapRequest("GetVehicleMonitoring", "<env/>", siriPrimaryUserAgent); req != nil || err == nil {
			t.Fatalf("newSoapRequest with invalid hostname = (%v, %v), want (nil, error)", req, err)
		}
		status, body, err = c.postSoap("GetVehicleMonitoring", "<env/>", siriPrimaryUserAgent)
		if status != 0 || body != "" || err == nil {
			t.Fatalf("postSoap with invalid hostname = (%d, %q, %v), want (0, \"\", error)", status, body, err)
		}
		if calls != 0 {
			t.Fatalf("transport calls = %d, want 0", calls)
		}
	})
}

func TestSiriSoapUpstreamGuardBackoffAndWaf(t *testing.T) {
	const testHost = "Siri-Backoff.Invalid"
	const wafPage = `<html><head><title>Request Rejected</title></head><body>The requested URL was rejected.</body></html>`
	const okXML = `<soap:Envelope><soap:Body><VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery></soap:Body></soap:Envelope>`

	retryCases := []struct {
		name        string
		statusCode  int
		retryAfter  string
		minCooldown time.Duration
		maxCooldown time.Duration
	}{
		{
			name:        "HTTP 429 without Retry-After activates default cooldown",
			statusCode:  http.StatusTooManyRequests,
			retryAfter:  "",
			minCooldown: 5 * time.Second,
			maxCooldown: 10 * time.Second,
		},
		{
			name:        "HTTP 429 with Retry-After honors header duration",
			statusCode:  http.StatusTooManyRequests,
			retryAfter:  "45",
			minCooldown: 45 * time.Second,
			maxCooldown: 2 * time.Minute,
		},
		{
			name:        "HTTP 503 without Retry-After activates default cooldown",
			statusCode:  http.StatusServiceUnavailable,
			retryAfter:  "",
			minCooldown: 5 * time.Second,
			maxCooldown: 10 * time.Second,
		},
		{
			name:        "HTTP 503 with Retry-After honors header duration",
			statusCode:  http.StatusServiceUnavailable,
			retryAfter:  "30",
			minCooldown: 30 * time.Second,
			maxCooldown: 2 * time.Minute,
		},
	}

	for _, tc := range retryCases {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			serveOK := false
			rt := siriRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if serveOK {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"text/xml; charset=utf-8"}},
						Body:       io.NopCloser(strings.NewReader(okXML)),
						Request:    req,
					}, nil
				}
				hdr := http.Header{}
				if tc.retryAfter != "" {
					hdr.Set("Retry-After", tc.retryAfter)
				}
				return &http.Response{
					StatusCode: tc.statusCode,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader("busy")),
					Request:    req,
				}, nil
			})

			c, backoffKey, advance := newTestSiriTransportClient(t, testHost, rt)

			status, body, err := c.postSoap("GetVehicleMonitoring", "<env/>", siriPrimaryUserAgent)
			if err != nil || status != tc.statusCode || body != "busy" {
				t.Fatalf("postSoap = (%d, %q, %v), want (%d, \"busy\", nil)", status, body, err, tc.statusCode)
			}
			if !upstreamGuard.inCooldown(backoffKey) {
				t.Fatalf("expected upstreamGuard cooldown to be active after HTTP %d", tc.statusCode)
			}
			rem := upstreamGuard.cooldownRemaining(backoffKey)
			if rem < tc.minCooldown || rem > tc.maxCooldown {
				t.Fatalf("cooldownRemaining = %v, want in [%v, %v]", rem, tc.minCooldown, tc.maxCooldown)
			}

			// Subsequent callSoap must short-circuit with HTTP 503 without invoking transport.
			cdStatus, cdBody, cdErr := c.callSoap("GetVehicleMonitoring", "<env/>")
			if cdStatus != http.StatusServiceUnavailable || cdBody != "" || cdErr == nil || cdErr.Error() != "SIRI upstream in cooldown" {
				t.Fatalf("callSoap during cooldown = (%d, %q, %v), want (503, \"\", \"SIRI upstream in cooldown\")", cdStatus, cdBody, cdErr)
			}
			if calls != 1 {
				t.Fatalf("transport calls during cooldown = %d, want 1", calls)
			}

			// Once cooldown expires, callSoap resumes hitting the transport and clears backoff on 200.
			serveOK = true
			advance(rem + time.Second)
			okStatus, okBody, okErr := c.callSoap("GetVehicleMonitoring", "<env/>")
			if okErr != nil || okStatus != http.StatusOK || okBody != okXML {
				t.Fatalf("callSoap after cooldown = (%d, %q, %v), want (200, %q, nil)", okStatus, okBody, okErr, okXML)
			}
			if calls != 2 {
				t.Fatalf("transport calls after cooldown = %d, want 2", calls)
			}
			if upstreamGuard.inCooldown(backoffKey) {
				t.Fatalf("expected cooldown to be cleared after 200 recovery")
			}
		})
	}

	for _, wafStatus := range []int{http.StatusOK, http.StatusForbidden} {
		t.Run(fmt.Sprintf("HTTP %d WAF rejection page skips recordResponse and preserves active cooldown", wafStatus), func(t *testing.T) {
			rt := siriRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: wafStatus,
					Header:     http.Header{"Content-Type": []string{"text/html"}},
					Body:       io.NopCloser(strings.NewReader(wafPage)),
					Request:    req,
				}, nil
			})

			c, backoffKey, _ := newTestSiriTransportClient(t, testHost, rt)
			upstreamGuard.recordFailure(backoffKey, http.StatusServiceUnavailable, "35", upstreamBackoffConfig{
				Base: 10 * time.Second,
				Min:  5 * time.Second,
				Max:  2 * time.Minute,
			})
			beforeRem := upstreamGuard.cooldownRemaining(backoffKey)
			if beforeRem < 35*time.Second {
				t.Fatalf("pre-seeded cooldownRemaining = %v, want >= 35s", beforeRem)
			}

			status, body, err := c.postSoap("GetVehicleMonitoring", "<env/>", siriPrimaryUserAgent)
			if err != nil || status != wafStatus || body != wafPage {
				t.Fatalf("postSoap WAF = (%d, %q, %v), want (%d, wafPage, nil)", status, body, err, wafStatus)
			}
			if !upstreamGuard.inCooldown(backoffKey) {
				t.Fatalf("expected HTTP %d WAF page to preserve active cooldown", wafStatus)
			}
			afterRem := upstreamGuard.cooldownRemaining(backoffKey)
			if afterRem != beforeRem {
				t.Fatalf("cooldownRemaining changed from %v to %v on WAF page", beforeRem, afterRem)
			}
		})
	}

	t.Run("end-to-end callSoap WAF fallback over postSoap retries with fallback UA", func(t *testing.T) {
		var uas []string
		var accepts []string
		rt := siriRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			ua := req.Header.Get("User-Agent")
			uas = append(uas, ua)
			accepts = append(accepts, req.Header.Get("Accept"))
			if ua == siriPrimaryUserAgent {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/html"}},
					Body:       io.NopCloser(strings.NewReader(wafPage)),
					Request:    req,
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/xml; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(okXML)),
				Request:    req,
			}, nil
		})

		c, backoffKey, _ := newTestSiriTransportClient(t, testHost, rt)
		status, body, err := c.callSoap("GetVehicleMonitoring", "<env/>")
		if err != nil || status != http.StatusOK || body != okXML {
			t.Fatalf("callSoap WAF fallback = (%d, %q, %v), want (200, %q, nil)", status, body, err, okXML)
		}
		if len(uas) != 2 || uas[0] != siriPrimaryUserAgent || uas[1] != siriFallbackUserAgent {
			t.Fatalf("User-Agent sequence = %q, want [%q %q]", uas, siriPrimaryUserAgent, siriFallbackUserAgent)
		}
		if len(accepts) != 2 || accepts[0] != "*/*" || accepts[1] != "*/*" {
			t.Fatalf("Accept headers = %q, want [\"*/*\" \"*/*\"]", accepts)
		}
		if upstreamGuard.inCooldown(backoffKey) {
			t.Fatalf("expected no cooldown after successful WAF fallback")
		}
	})
}
