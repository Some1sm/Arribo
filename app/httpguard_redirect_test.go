package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newTransportForTest builds a test-only transport matching newTransport's TLS
// and pooling settings while overriding DialContext so loopback httptest servers
// remain reachable in unit tests.
func newTransportForTest(roots *x509.CertPool) *http.Transport {
	tr := newTransport(roots)
	tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return tr
}

// withTestNodeClient installs a test-only nodeRequestClient entry in nodeClientCache
// for loopback httptest servers and restores the previous cache entry on cleanup.
func withTestNodeClient(t *testing.T, host, dataDir string, idle time.Duration) {
	t.Helper()
	key := nodeClientKey{host: strings.ToLower(host), dataDir: dataDir, idle: idle}
	tr := newTransportForTest(nil)
	tr.DisableCompression = true
	tr.ResponseHeaderTimeout = 0
	cli := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	nodeClientMu.Lock()
	prev, hadPrev := nodeClientCache[key]
	nodeClientCache[key] = cli
	nodeClientMu.Unlock()
	t.Cleanup(func() {
		nodeClientMu.Lock()
		if hadPrev {
			nodeClientCache[key] = prev
		} else {
			delete(nodeClientCache, key)
		}
		nodeClientMu.Unlock()
		tr.CloseIdleConnections()
	})
}

// TestSafeRedirect_AmbVehCrossOriginStripsAPIKey verifies leak vector 1:
// ambVehHTTP cross-origin 302 must not forward x-api-key.
func TestSafeRedirect_AmbVehCrossOriginStripsAPIKey(t *testing.T) {
	const secretKey = "DUMMY_AMB_KEY_123"

	origTransport := ambVehHTTP.Transport
	tr := newTransportForTest(nil)
	ambVehHTTP.Transport = tr
	t.Cleanup(func() {
		ambVehHTTP.Transport = origTransport
		tr.CloseIdleConnections()
	})

	var targetAPIKey, targetReferer, targetAuth, targetCookie string
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		targetAPIKey = r.Header.Get("x-api-key")
		targetReferer = r.Header.Get("Referer")
		targetAuth = r.Header.Get("Authorization")
		targetCookie = r.Header.Get("Cookie")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer target.Close()

	targetURL, err := url.Parse(target.URL)
	if err != nil {
		t.Fatalf("parse target URL: %v", err)
	}
	// Cross host (127.0.0.1 -> localhost) and port.
	redirectURL := fmt.Sprintf("http://localhost:%s/sink", targetURL.Port())

	var originAPIKey string
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originAPIKey = r.Header.Get("x-api-key")
		http.Redirect(w, r, redirectURL, http.StatusFound)
	}))
	defer origin.Close()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, origin.URL+"/vehicles", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("x-api-key", secretKey)
	req.Header.Set("Authorization", "Bearer DUMMY_TOKEN")
	req.Header.Set("Cookie", "session=DUMMY_COOKIE")

	res, err := ambVehHTTP.Do(req)
	if err != nil {
		t.Fatalf("ambVehHTTP.Do failed: %v", err)
	}
	defer res.Body.Close()

	if originAPIKey != secretKey {
		t.Fatalf("origin x-api-key = %q, want %q", originAPIKey, secretKey)
	}
	if targetHits.Load() != 1 {
		t.Fatalf("target hits = %d, want 1", targetHits.Load())
	}
	if targetAPIKey != "" {
		t.Fatalf("cross-origin 302 leaked x-api-key: got %q, want empty", targetAPIKey)
	}
	if targetReferer != "" {
		t.Fatalf("cross-origin 302 leaked Referer: got %q, want empty", targetReferer)
	}
	if targetAuth != "" {
		t.Fatalf("cross-origin 302 leaked Authorization: got %q, want empty", targetAuth)
	}
	if targetCookie != "" {
		t.Fatalf("cross-origin 302 leaked Cookie: got %q, want empty", targetCookie)
	}
}

// TestSafeRedirect_TMBAuthedURLCrossOriginStripsReferer verifies leak vector 2:
// rtHTTP + tmbAuthedURL cross-origin HTTPS 302 must not leak app_id/app_key in Referer.
func TestSafeRedirect_TMBAuthedURLCrossOriginStripsReferer(t *testing.T) {
	const appID = "DUMMY_TMB_ID"
	const appKey = "DUMMY_TMB_KEY"

	var targetReferer string
	var targetHits atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		targetReferer = r.Header.Get("Referer")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":"ok"}`))
	}))
	defer target.Close()

	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/external", http.StatusFound)
	}))
	defer origin.Close()

	pool := x509.NewCertPool()
	pool.AddCert(origin.Certificate())
	pool.AddCert(target.Certificate())
	origTransport := rtHTTP.Transport
	tr := newTransportForTest(pool)
	rtHTTP.Transport = tr
	t.Cleanup(func() {
		rtHTTP.Transport = origTransport
		tr.CloseIdleConnections()
	})

	u := tmbAuthedURL(origin.URL, "/itransit/bus/parades/1", appID, appKey)
	body, err := rtFetch(context.Background(), u)
	if err != nil {
		t.Fatalf("rtFetch failed: %v", err)
	}
	if string(body) != `{"data":"ok"}` {
		t.Fatalf("unexpected body %q", string(body))
	}
	if targetHits.Load() != 1 {
		t.Fatalf("target hits = %d, want 1", targetHits.Load())
	}
	if targetReferer != "" {
		t.Fatalf("cross-origin HTTPS 302 leaked Referer: got %q, want empty", targetReferer)
	}
	if strings.Contains(targetReferer, appID) || strings.Contains(targetReferer, appKey) {
		t.Fatalf("cross-origin HTTPS 302 leaked TMB credentials in Referer: %q", targetReferer)
	}
}

// TestSafeRedirect_TramTokenCrossOriginPostReplayBlocked verifies leak vector 3:
// rtHTTP + tramTokenCache.token cross-origin 307 (and 308) must not replay client_secret POST body.
func TestSafeRedirect_TramTokenCrossOriginPostReplayBlocked(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			var targetHits atomic.Int32
			var leakedBody string
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetHits.Add(1)
				b, _ := io.ReadAll(r.Body)
				leakedBody = string(b)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
			}))
			defer target.Close()

			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+"/steal", status)
			}))
			defer origin.Close()

			tc := &tramTokenCache{
				tokenURL:     origin.URL + "/connect/token",
				clientID:     "DUMMY_TRAM_ID",
				clientSecret: "DUMMY_TRAM_SECRET",
				guard:        newUpstreamBackoff(),
			}
			_, err := tc.token(context.Background())
			if err == nil {
				t.Fatalf("expected cross-origin %d POST redirect to fail, got nil", status)
			}
			if targetHits.Load() != 0 {
				t.Fatalf("cross-origin %d target received %d hits (body=%q), want 0", status, targetHits.Load(), leakedBody)
			}
			if strings.Contains(leakedBody, "DUMMY_TRAM_SECRET") {
				t.Fatalf("client_secret leaked in replayed POST body: %q", leakedBody)
			}
		})
	}
}

// TestSafeRedirect_PedestrianRouterHTTPSDowngradeBlocked verifies leak vector 4:
// defaultHTTPClient + pedestrianRouter.fetchRoute HTTPS->HTTP 307 must reject and not leak Authorization.
func TestSafeRedirect_PedestrianRouterHTTPSDowngradeBlocked(t *testing.T) {
	const orsKey = "DUMMY_ORS_KEY"

	var httpHits atomic.Int32
	var leakedAuth string
	httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits.Add(1)
		leakedAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer httpTarget.Close()

	httpsOrigin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpTarget.URL+"/v2/directions/foot-walking/geojson", http.StatusTemporaryRedirect)
	}))
	defer httpsOrigin.Close()

	pool := x509.NewCertPool()
	pool.AddCert(httpsOrigin.Certificate())
	origTransport := defaultHTTPClient.Transport
	tr := newTransportForTest(pool)
	defaultHTTPClient.Transport = tr
	t.Cleanup(func() {
		defaultHTTPClient.Transport = origTransport
		tr.CloseIdleConnections()
	})

	pr := &pedestrianRouter{
		url:     httpsOrigin.URL,
		key:     orsKey,
		timeout: 5 * time.Second,
	}
	_, err := pr.fetchRoute(context.Background(), []float64{41.3851, 2.1734}, []float64{41.3870, 2.1700})
	if err == nil {
		t.Fatal("expected HTTPS->HTTP 307 downgrade to fail, got nil")
	}
	if httpHits.Load() != 0 {
		t.Fatalf("downgraded HTTP target received %d hits (auth=%q), want 0", httpHits.Load(), leakedAuth)
	}
	if leakedAuth != "" {
		t.Fatalf("HTTPS->HTTP 307 leaked Authorization: %q", leakedAuth)
	}
}

// TestSafeRedirect_RTFetchAuthRejectsHTTPSDowngradeAndSanitizesError verifies
// rtFetchAuth rejects HTTPS->HTTP redirects and never leaks URLs or credentials in errors.
func TestSafeRedirect_RTFetchAuthRejectsHTTPSDowngradeAndSanitizesError(t *testing.T) {
	var httpHits atomic.Int32
	httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer httpTarget.Close()

	httpsOrigin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpTarget.URL+"/downgraded", http.StatusFound)
	}))
	defer httpsOrigin.Close()

	pool := x509.NewCertPool()
	pool.AddCert(httpsOrigin.Certificate())
	origTransport := rtHTTP.Transport
	tr := newTransportForTest(pool)
	rtHTTP.Transport = tr
	t.Cleanup(func() {
		rtHTTP.Transport = origTransport
		tr.CloseIdleConnections()
	})

	const bearer = "Bearer DUMMY_SECRET_TOKEN"
	_, err := rtFetchAuth(context.Background(), httpsOrigin.URL+"/feed?secret=123", bearer)
	if err == nil {
		t.Fatal("expected HTTPS->HTTP redirect to fail, got nil")
	}
	if httpHits.Load() != 0 {
		t.Fatalf("downgraded HTTP target received %d hits, want 0", httpHits.Load())
	}
	msg := err.Error()
	if !strings.Contains(msg, "downgrade") {
		t.Fatalf("expected downgrade error message, got %q", msg)
	}
	if strings.Contains(msg, httpsOrigin.URL) || strings.Contains(msg, httpTarget.URL) || strings.Contains(msg, "secret=123") || strings.Contains(msg, bearer) {
		t.Fatalf("redirect error leaked URL or credentials: %q", msg)
	}
}

// TestSafeRedirect_SameOriginHTTPSPreserved verifies benign same-origin HTTPS
// redirects continue to work and preserve headers.
func TestSafeRedirect_SameOriginHTTPSPreserved(t *testing.T) {
	const apiKey = "DUMMY_SAME_ORIGIN_KEY"
	var finalKey string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/new", http.StatusFound)
			return
		}
		finalKey = r.Header.Get("x-api-key")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	origTransport := ambVehHTTP.Transport
	tr := newTransportForTest(pool)
	ambVehHTTP.Transport = tr
	t.Cleanup(func() {
		ambVehHTTP.Transport = origTransport
		tr.CloseIdleConnections()
	})

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/old", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("x-api-key", apiKey)
	res, err := ambVehHTTP.Do(req)
	if err != nil {
		t.Fatalf("same-origin HTTPS redirect failed: %v", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if finalKey != apiKey {
		t.Fatalf("same-origin x-api-key = %q, want %q", finalKey, apiKey)
	}
}

// TestSafeRedirect_SameOriginDefaultPortNormalization verifies http:80 and https:443
// match implicit default ports in sameOrigin and gtfsSameOrigin.
func TestSafeRedirect_SameOriginDefaultPortNormalization(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"https://api.example.com/a", "https://api.example.com:443/b", true},
		{"HTTPS://API.EXAMPLE.COM:443/a", "https://api.example.com/b", true},
		{"http://api.example.com/a", "http://api.example.com:80/b", true},
		{"https://api.example.com/a", "https://api.example.com:8443/b", false},
		{"https://api.example.com/a", "http://api.example.com/a", false},
		{"https://api.example.com/a", "https://other.example.com/a", false},
	}
	for _, tc := range cases {
		ua, _ := url.Parse(tc.a)
		ub, _ := url.Parse(tc.b)
		if got := sameOrigin(ua, ub); got != tc.want {
			t.Errorf("sameOrigin(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
		if got := gtfsSameOrigin(ua, ub); got != tc.want {
			t.Errorf("gtfsSameOrigin(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

// TestSafeRedirect_PolicyRules verifies redirect cap, scheme allowlist,
// header stripping list, and cross-origin body rejection directly.
func TestSafeRedirect_PolicyRules(t *testing.T) {
	initial, _ := http.NewRequest(http.MethodGet, "https://api.example.com/start", nil)

	// 10-hop cap.
	via10 := make([]*http.Request, maxSafeRedirects)
	for i := range via10 {
		via10[i] = initial
	}
	next, _ := http.NewRequest(http.MethodGet, "https://api.example.com/next", nil)
	if err := safeCheckRedirect(next, via10); err == nil {
		t.Fatal("expected error at 10 redirects")
	}

	// Non-HTTP(S) schemes rejected.
	for _, bad := range []string{"file:///etc/passwd", "ftp://example.com/a", "javascript:alert(1)"} {
		badReq, _ := http.NewRequest(http.MethodGet, bad, nil)
		if err := safeCheckRedirect(badReq, []*http.Request{initial}); err == nil {
			t.Fatalf("expected scheme %q to be rejected", bad)
		}
	}

	// All sensitive headers stripped on cross-origin redirect.
	cross, _ := http.NewRequest(http.MethodGet, "https://cdn.other.example/file", nil)
	sensitive := []string{
		"Referer",
		"ApiKey",
		"X-Api-Key",
		"Authorization",
		"Proxy-Authorization",
		"Cookie",
		"Cookie2",
		"Www-Authenticate",
	}
	for _, h := range sensitive {
		cross.Header.Set(h, "secret-"+h)
	}
	cross.Header.Set("User-Agent", "arribo-test/1")
	if err := safeCheckRedirect(cross, []*http.Request{initial}); err != nil {
		t.Fatalf("cross-origin GET redirect unexpectedly failed: %v", err)
	}
	for _, h := range sensitive {
		if got := cross.Header.Get(h); got != "" {
			t.Fatalf("header %s not stripped on cross-origin redirect: %q", h, got)
		}
	}
	if got := cross.Header.Get("User-Agent"); got != "arribo-test/1" {
		t.Fatalf("User-Agent = %q, want %q", got, "arribo-test/1")
	}

	// Same-origin POST with body is allowed.
	samePost, _ := http.NewRequest(http.MethodPost, "https://api.example.com:443/v2", strings.NewReader("payload"))
	if err := safeCheckRedirect(samePost, []*http.Request{initial}); err != nil {
		t.Fatalf("same-origin POST redirect unexpectedly failed: %v", err)
	}

	// Cross-origin POST with body is rejected.
	crossPost, _ := http.NewRequest(http.MethodPost, "https://evil.example.com/v2", strings.NewReader("client_secret=abc"))
	if err := safeCheckRedirect(crossPost, []*http.Request{initial}); err == nil {
		t.Fatal("expected cross-origin POST with body to be rejected")
	}
}

// TestSharedOutboundClientsHardened verifies every shared outbound http.Client
// uses newTransport (Proxy: nil, TLS >= 1.2), safeCheckRedirect, and preserves timeouts.
func TestSharedOutboundClientsHardened(t *testing.T) {
	clients := []struct {
		name    string
		client  *http.Client
		timeout time.Duration
	}{
		{"ambVehHTTP", ambVehHTTP, 20 * time.Second},
		{"rtHTTP", rtHTTP, 20 * time.Second},
		{"defaultHTTPClient", defaultHTTPClient, 30 * time.Second},
		{"movHTTP", movHTTP, 20 * time.Second},
		{"geocodeHTTP", geocodeHTTP, 6 * time.Second},
	}
	for _, tc := range clients {
		t.Run(tc.name, func(t *testing.T) {
			if tc.client == nil {
				t.Fatal("client is nil")
			}
			if tc.client.Timeout != tc.timeout {
				t.Fatalf("Timeout = %v, want %v", tc.client.Timeout, tc.timeout)
			}
			if tc.client.CheckRedirect == nil {
				t.Fatal("CheckRedirect is nil")
			}
			tr, ok := tc.client.Transport.(*http.Transport)
			if !ok || tr == nil {
				t.Fatalf("Transport is %T, want *http.Transport", tc.client.Transport)
			}
			if tr.Proxy != nil {
				t.Fatal("expected Proxy to be nil")
			}
			if tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion < tls.VersionTLS12 {
				t.Fatalf("expected TLS MinVersion >= TLS 1.2, got %+v", tr.TLSClientConfig)
			}
			if tr.DialContext == nil {
				t.Fatal("expected non-nil DialContext with private-IP guard")
			}
			for _, blockedAddr := range []string{"127.0.0.1:80", "169.254.169.254:80"} {
				conn, err := tr.DialContext(context.Background(), "tcp", blockedAddr)
				if conn != nil {
					_ = conn.Close()
				}
				if !errors.Is(err, errBlockedOutboundAddress) {
					t.Fatalf("DialContext(%q) err = %v, want errBlockedOutboundAddress", blockedAddr, err)
				}
			}
		})
	}

	t.Run("gtfsDownloadTransport", func(t *testing.T) {
		tr, ok := gtfsDownloadTransport.(*http.Transport)
		if !ok || tr == nil {
			t.Fatalf("gtfsDownloadTransport is %T, want *http.Transport", gtfsDownloadTransport)
		}
		if tr.Proxy != nil {
			t.Fatal("expected Proxy to be nil")
		}
		if tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion < tls.VersionTLS12 {
			t.Fatalf("expected TLS MinVersion >= TLS 1.2, got %+v", tr.TLSClientConfig)
		}
		if tr.DialContext == nil {
			t.Fatal("expected non-nil DialContext with private-IP guard")
		}
		for _, blockedAddr := range []string{"127.0.0.1:80", "169.254.169.254:80"} {
			conn, err := tr.DialContext(context.Background(), "tcp", blockedAddr)
			if conn != nil {
				_ = conn.Close()
			}
			if !errors.Is(err, errBlockedOutboundAddress) {
				t.Fatalf("DialContext(%q) err = %v, want errBlockedOutboundAddress", blockedAddr, err)
			}
		}
	})
}

// TestOutboundTransportsBlockLoopbackAndRedirects verifies end-to-end that
// shared outbound transports, GTFS downloads following a 302 to loopback, and
// nodeRequestClient all reject loopback targets before dialing.
func TestOutboundTransportsBlockLoopbackAndRedirects(t *testing.T) {
	var internalHits atomic.Int32
	internalSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		internalHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("internal-secret"))
	}))
	defer internalSrv.Close()

	pool := x509.NewCertPool()
	pool.AddCert(internalSrv.Certificate())

	t.Run("newRTTransport_blocks_loopback", func(t *testing.T) {
		rtTr := newRTTransport()
		defer rtTr.CloseIdleConnections()
		rtTr.TLSClientConfig.RootCAs = pool
		_, err := (&http.Client{Transport: rtTr}).Get(internalSrv.URL + "/control")
		if !errors.Is(err, errBlockedOutboundAddress) {
			t.Fatalf("newRTTransport Get err = %v, want errBlockedOutboundAddress", err)
		}
		if internalHits.Load() != 0 {
			t.Fatalf("internalHits = %d, want 0", internalHits.Load())
		}
	})

	t.Run("newGTFSDownloadTransport_blocks_302_to_loopback", func(t *testing.T) {
		dlTr := newGTFSDownloadTransport()
		defer dlTr.CloseIdleConnections()
		dlTr.TLSClientConfig.RootCAs = pool

		// Simulate a public origin returning a 302 redirect to the internal loopback server,
		// then delegate the redirected request to the real newGTFSDownloadTransport.
		redirectingRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "public-gtfs.example" {
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{internalSrv.URL + "/internal.zip"}},
					Body:       http.NoBody,
					Request:    req,
				}, nil
			}
			return dlTr.RoundTrip(req)
		})
		cli := &http.Client{
			Transport:     redirectingRT,
			CheckRedirect: safeCheckRedirectWithHeaders(nil),
		}
		_, err := cli.Get("https://public-gtfs.example/feed.zip")
		if !errors.Is(err, errBlockedOutboundAddress) {
			t.Fatalf("newGTFSDownloadTransport 302 err = %v, want errBlockedOutboundAddress", err)
		}
		if internalHits.Load() != 0 {
			t.Fatalf("internalHits = %d, want 0", internalHits.Load())
		}
	})

	t.Run("nodeRequestClient_blocks_loopback", func(t *testing.T) {
		cli := nodeRequestClient("127.0.0.1", t.TempDir(), 2*time.Second)
		_, err := cli.Get(internalSrv.URL + "/siri")
		if !errors.Is(err, errBlockedOutboundAddress) {
			t.Fatalf("nodeRequestClient Get err = %v, want errBlockedOutboundAddress", err)
		}
		if internalHits.Load() != 0 {
			t.Fatalf("internalHits = %d, want 0", internalHits.Load())
		}
	})

	t.Run("shared_clients_block_loopback", func(t *testing.T) {
		plainInternal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			internalHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer plainInternal.Close()

		for _, tc := range []struct {
			name   string
			client *http.Client
		}{
			{"defaultHTTPClient", defaultHTTPClient},
			{"ambVehHTTP", ambVehHTTP},
			{"movHTTP", movHTTP},
			{"geocodeHTTP", geocodeHTTP},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := tc.client.Get(plainInternal.URL + "/probe")
				if !errors.Is(err, errBlockedOutboundAddress) {
					t.Fatalf("%s Get err = %v, want errBlockedOutboundAddress", tc.name, err)
				}
			})
		}
		if internalHits.Load() != 0 {
			t.Fatalf("internalHits = %d, want 0", internalHits.Load())
		}
	})
}
