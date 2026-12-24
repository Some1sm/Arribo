package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var errOfflineDialBlocked = errors.New("offline test guard: blocked non-loopback dial")

// blockedDials counts the connections that some test tried to open.
var blockedDials atomic.Int32

// countDials counts them from now on.
func countDials(t *testing.T) *atomic.Int32 {
	t.Helper()
	blockedDials.Store(0)
	return &blockedDials
}

func isLoopbackDialHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "" {
		return false
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return ip.Unmap().IsLoopback()
	}
	return strings.TrimSuffix(strings.ToLower(h), ".") == "localhost"
}

func wrapOfflineDialContext(next func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	if next == nil {
		next = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid address %q: %v", errOfflineDialBlocked, addr, err)
		}
		if !isLoopbackDialHost(host) {
			blockedDials.Add(1)
			return nil, fmt.Errorf("%w: %s", errOfflineDialBlocked, addr)
		}
		return next(ctx, network, addr)
	}
}

func guardTransport(tr *http.Transport) {
	if tr == nil {
		return
	}
	tr.DialContext = wrapOfflineDialContext(tr.DialContext)
}

func TestMain(m *testing.M) {
	dialContextGuard = wrapOfflineDialContext

	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		guardTransport(dt)
	}
	for _, client := range outsideClients() {
		if tr, ok := client.Transport.(*http.Transport); ok {
			guardTransport(tr)
		}
	}

	// FGC's requests are counted before they are made, so those the guard stops
	// are too. In the repository's data folder the count of a day of test runs
	// would reach the limit, and the tests that ask FGC would fail.
	dir, err := os.MkdirTemp("", "arribo-tests")
	if err != nil {
		panic(err)
	}
	fgcRequests.path = filepath.Join(dir, "fgc_requests.json")
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func TestOfflineDialGuardBlocksNonLoopbackAndAllowsLoopback(t *testing.T) {
	t.Run("isLoopbackDialHost classification", func(t *testing.T) {
		allowed := []string{"127.0.0.1", "::1", "localhost", "LOCALHOST", "localhost.", "::ffff:127.0.0.1"}
		for _, h := range allowed {
			if !isLoopbackDialHost(h) {
				t.Errorf("isLoopbackDialHost(%q) = false, want true", h)
			}
		}
		blocked := []string{
			"",
			"sirimataro.avanzagrupo.com",
			"nominatim.openstreetmap.org",
			"example.com",
			"8.8.8.8",
			"192.168.1.1",
			"10.0.0.1",
			"2001:4860:4860::8888",
		}
		for _, h := range blocked {
			if isLoopbackDialHost(h) {
				t.Errorf("isLoopbackDialHost(%q) = true, want false", h)
			}
		}
	})

	t.Run("shared and constructed clients block non-loopback immediately", func(t *testing.T) {
		targets := []struct {
			name   string
			client *http.Client
			url    string
		}{
			{"http.DefaultClient", http.DefaultClient, "https://example.com/health"},
			{"defaultHTTPClient", defaultHTTPClient, "https://sirimataro.avanzagrupo.com/Siri/SiriWS.asmx"},
			{"rtHTTP", rtHTTP, "https://example.com/gtfs-rt"},
			{"movHTTP", movHTTP, "https://moventis.es/api"},
			{"ambVehHTTP", ambVehHTTP, "https://example.com/amb"},
			{"geocodeHTTP", geocodeHTTP, "https://nominatim.openstreetmap.org/search?q=Mataro"},
			{"gtfsDownloadTransport", &http.Client{Transport: gtfsDownloadTransport}, "https://example.com/google_transit.zip"},
			{"newTransport", &http.Client{Transport: newTransport(nil), Timeout: 5 * time.Second}, "https://8.8.8.8/"},
			{"nodeRequestClient", nodeRequestClient("sirimataro.avanzagrupo.com", "", 5*time.Second), "https://sirimataro.avanzagrupo.com/Siri/SiriWS.asmx"},
		}
		for _, tc := range targets {
			t.Run(tc.name, func(t *testing.T) {
				start := time.Now()
				resp, err := tc.client.Get(tc.url)
				elapsed := time.Since(start)
				if resp != nil && resp.Body != nil {
					_ = resp.Body.Close()
				}
				if !errors.Is(err, errOfflineDialBlocked) {
					t.Fatalf("GET %s error = %v, want errors.Is(_, errOfflineDialBlocked)", tc.url, err)
				}
				if elapsed > 200*time.Millisecond {
					t.Fatalf("blocked dial took %v, expected immediate failure", elapsed)
				}
			})
		}
	})

	t.Run("loopback httptest.NewServer requests succeed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}))
		defer srv.Close()

		clients := []struct {
			name   string
			client *http.Client
		}{
			{"http.DefaultClient", http.DefaultClient},
			{"defaultHTTPClient", defaultHTTPClient},
			{"newTransport", &http.Client{Transport: newTransport(nil), Timeout: 5 * time.Second}},
			{"nodeRequestClient", nodeRequestClient("127.0.0.1", "", 5*time.Second)},
		}
		for _, tc := range clients {
			t.Run(tc.name, func(t *testing.T) {
				resp, err := tc.client.Get(srv.URL)
				if err != nil {
					t.Fatalf("GET %s failed: %v", srv.URL, err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("GET %s status = %d, want 200", srv.URL, resp.StatusCode)
				}
			})
		}
	})
}

// outsideClients are the clients made before the tests start; those made later
// go through dialContextGuard.
func outsideClients() []*http.Client {
	return []*http.Client{defaultHTTPClient, rtHTTP, movHTTP, ambVehHTTP, geocodeHTTP, {Transport: gtfsDownloadTransport}}
}
