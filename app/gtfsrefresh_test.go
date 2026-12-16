package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDownloadFileHeadersStripsCrossHostRedirect(t *testing.T) {
	const apiKey = "arribo-test-key-marker"
	const customSecret = "custom-token-value"
	const payload = "PK-test-gtfs-zip-content"

	var targetAPIKey, targetCustom, targetUA string
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetAPIKey = r.Header.Get("ApiKey")
		targetCustom = r.Header.Get("X-Custom-Secret")
		targetUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(payload))
	}))
	defer targetSrv.Close()

	targetURL, err := url.Parse(targetSrv.URL)
	if err != nil {
		t.Fatalf("parse target URL: %v", err)
	}
	// originSrv listens on 127.0.0.1; redirect to localhost on targetSrv's port
	// so the redirect crosses host boundaries while staying local.
	redirectURL := fmt.Sprintf("http://localhost:%s/cdn/feed.zip", targetURL.Port())

	var originAPIKey string
	originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originAPIKey = r.Header.Get("ApiKey")
		http.Redirect(w, r, redirectURL, http.StatusFound)
	}))
	defer originSrv.Close()

	outPath := filepath.Join(t.TempDir(), "feed.zip")
	err = downloadFileHeaders(context.Background(), originSrv.URL+"/api/Fichero/download/2059", outPath, map[string]string{
		"ApiKey":          apiKey,
		"X-Custom-Secret": customSecret,
	})
	if err != nil {
		t.Fatalf("downloadFileHeaders failed: %v", err)
	}
	if originAPIKey != apiKey {
		t.Fatalf("origin ApiKey = %q, want %q", originAPIKey, apiKey)
	}
	if targetAPIKey != "" {
		t.Fatalf("cross-host redirect leaked ApiKey: got %q, want empty", targetAPIKey)
	}
	if targetCustom != "" {
		t.Fatalf("cross-host redirect leaked X-Custom-Secret: got %q, want empty", targetCustom)
	}
	if targetUA != "arribo-gtfs/1" {
		t.Fatalf("target User-Agent = %q, want %q", targetUA, "arribo-gtfs/1")
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != payload {
		t.Fatalf("downloaded content = %q, want %q", string(got), payload)
	}
}

func TestDownloadFileHeadersPreservesSameOriginRedirect(t *testing.T) {
	const apiKey = "arribo-same-origin-key"
	const payload = "PK-same-origin-zip"

	var finalAPIKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/final/feed.zip", http.StatusFound)
			return
		}
		finalAPIKey = r.Header.Get("ApiKey")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	outPath := filepath.Join(t.TempDir(), "feed.zip")
	err := downloadFileHeaders(context.Background(), srv.URL+"/start", outPath, map[string]string{
		"ApiKey": apiKey,
	})
	if err != nil {
		t.Fatalf("downloadFileHeaders failed: %v", err)
	}
	if finalAPIKey != apiKey {
		t.Fatalf("same-origin redirect ApiKey = %q, want %q", finalAPIKey, apiKey)
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != payload {
		t.Fatalf("downloaded content = %q, want %q", string(got), payload)
	}
}

func TestDownloadFileHeadersRejectsHTTPSDowngrade(t *testing.T) {
	var httpTargetHits atomic.Int32
	httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpTargetHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("should-not-be-fetched"))
	}))
	defer httpTarget.Close()

	httpsOrigin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpTarget.URL+"/downgraded.zip", http.StatusFound)
	}))
	defer httpsOrigin.Close()

	// Trust only the test server's certificate via newTransport(pool) so TLS
	// verification remains enabled while testing the HTTPS -> HTTP redirect.
	pool := x509.NewCertPool()
	pool.AddCert(httpsOrigin.Certificate())
	origTransport := gtfsDownloadTransport
	tr := newTransport(pool)
	tr.ResponseHeaderTimeout = gtfsResponseHeaderTime
	gtfsDownloadTransport = tr
	t.Cleanup(func() {
		gtfsDownloadTransport = origTransport
		tr.CloseIdleConnections()
	})

	outPath := filepath.Join(t.TempDir(), "feed.zip")
	err := downloadFileHeaders(context.Background(), httpsOrigin.URL+"/start", outPath, map[string]string{
		"ApiKey": "secret-key",
	})
	if err == nil {
		t.Fatal("expected HTTPS-to-HTTP redirect downgrade to fail, got nil")
	}
	if !strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("expected downgrade error, got %q", err.Error())
	}
	if strings.Contains(err.Error(), httpTarget.URL) || strings.Contains(err.Error(), httpsOrigin.URL) {
		t.Fatalf("error leaked URL: %q", err.Error())
	}
	if hits := httpTargetHits.Load(); hits != 0 {
		t.Fatalf("downgraded HTTP target received %d requests, want 0", hits)
	}
}

func TestGTFSCheckRedirectLimitsAndSchemes(t *testing.T) {
	check := gtfsCheckRedirect(map[string]string{"ApiKey": "secret", "X-Other": "val"})

	initialReq, _ := http.NewRequest(http.MethodGet, "https://nap.transportes.gob.es/api/1", nil)

	// Enforce 10-redirect cap.
	via10 := make([]*http.Request, gtfsMaxRedirects)
	for i := range via10 {
		via10[i] = initialReq
	}
	nextReq, _ := http.NewRequest(http.MethodGet, "https://nap.transportes.gob.es/api/next", nil)
	if err := check(nextReq, via10); err == nil {
		t.Fatal("expected error at 10 redirects")
	}

	// Reject non-HTTP(S) schemes.
	for _, rawURL := range []string{"file:///etc/passwd", "ftp://example.com/feed.zip", "gopher://example.com/1"} {
		badReq, _ := http.NewRequest(http.MethodGet, rawURL, nil)
		if err := check(badReq, []*http.Request{initialReq}); err == nil {
			t.Fatalf("expected scheme %q to be rejected", rawURL)
		}
	}

	// Cross-port redirect strips caller headers and standard auth headers.
	portReq, _ := http.NewRequest(http.MethodGet, "https://nap.transportes.gob.es:8443/api/2", nil)
	portReq.Header.Set("ApiKey", "secret")
	portReq.Header.Set("X-Other", "val")
	portReq.Header.Set("X-Api-Key", "secret2")
	portReq.Header.Set("User-Agent", "arribo-gtfs/1")
	if err := check(portReq, []*http.Request{initialReq}); err != nil {
		t.Fatalf("cross-port https redirect unexpectedly failed: %v", err)
	}
	for _, h := range []string{"ApiKey", "X-Other", "X-Api-Key"} {
		if got := portReq.Header.Get(h); got != "" {
			t.Fatalf("header %s was not stripped on cross-port redirect: %q", h, got)
		}
	}
	if got := portReq.Header.Get("User-Agent"); got != "arribo-gtfs/1" {
		t.Fatalf("User-Agent = %q, want %q", got, "arribo-gtfs/1")
	}
}

func TestGTFSDownloadTransportHardening(t *testing.T) {
	tr := newGTFSDownloadTransport()
	if tr.Proxy != nil {
		t.Fatal("expected Proxy to be nil on GTFS download transport")
	}
	if tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		t.Fatalf("expected TLS MinVersion >= TLS 1.2, got %+v", tr.TLSClientConfig)
	}
	if tr.ResponseHeaderTimeout != gtfsResponseHeaderTime {
		t.Fatalf("ResponseHeaderTimeout = %v, want %v", tr.ResponseHeaderTimeout, gtfsResponseHeaderTime)
	}
}
