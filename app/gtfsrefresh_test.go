package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
	check := safeCheckRedirectWithHeaders(map[string]string{"ApiKey": "secret", "X-Other": "val"})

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

func TestGtfsStale(t *testing.T) {
	dir := t.TempDir()

	// 1. Missing file is stale.
	missing := filepath.Join(dir, "missing.db")
	if !gtfsStale(missing, time.Hour) {
		t.Fatal("expected missing file to be stale")
	}

	// 2. Freshly created file is not stale.
	fresh := filepath.Join(dir, "fresh.db")
	if err := os.WriteFile(fresh, []byte("ok"), 0o644); err != nil {
		t.Fatalf("write fresh file: %v", err)
	}
	if gtfsStale(fresh, time.Hour) {
		t.Fatal("expected freshly created file not to be stale")
	}

	// 3. File older than maxAge via os.Chtimes is stale.
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(fresh, oldTime, oldTime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	if !gtfsStale(fresh, time.Hour) {
		t.Fatal("expected aged file to be stale")
	}
}

func TestDownloadFileAndHeadersRetry404AndOverflow(t *testing.T) {
	origRand := upstreamGuard.randFn
	upstreamGuard.randFn = func() float64 { return 0 }
	upstreamGuard.resetAll()
	t.Cleanup(func() {
		upstreamGuard.randFn = origRand
		upstreamGuard.resetAll()
	})

	var retryHits atomic.Int32
	var notFoundHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.zip":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("PK-simple-download"))
		case "/retry.zip":
			switch retryHits.Add(1) {
			case 1:
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
			case 2:
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusServiceUnavailable)
			default:
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("PK-recovered-after-retry"))
			}
		case "/missing.zip":
			notFoundHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		case "/overflow.zip":
			w.WriteHeader(http.StatusOK)
			chunk := make([]byte, 1<<20) // 1 MiB
			// Stream gtfsMaxZipBytes + 1 byte (128 MiB + 1).
			for i := 0; i < (gtfsMaxZipBytes>>20)+1; i++ {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()

	// 1. downloadFileHeaders happy path.
	okPath := filepath.Join(dir, "ok.zip")
	if err := downloadFileHeaders(context.Background(), srv.URL+"/ok.zip", okPath, nil); err != nil {
		t.Fatalf("downloadFileHeaders failed: %v", err)
	}
	got, err := os.ReadFile(okPath)
	if err != nil || string(got) != "PK-simple-download" {
		t.Fatalf("downloadFile content = %q (err=%v)", string(got), err)
	}
	if _, err := os.Stat(okPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected no .tmp leftover after downloadFile, stat err=%v", err)
	}

	// 2. HTTP 429 -> 503 with Retry-After -> 200 succeeds on 3rd attempt.
	retryPath := filepath.Join(dir, "retry.zip")
	if err := downloadFileHeaders(context.Background(), srv.URL+"/retry.zip", retryPath, nil); err != nil {
		t.Fatalf("downloadFileHeaders retry failed: %v", err)
	}
	if retryHits.Load() != 3 {
		t.Fatalf("retryHits = %d, want 3", retryHits.Load())
	}
	gotRetry, err := os.ReadFile(retryPath)
	if err != nil || string(gotRetry) != "PK-recovered-after-retry" {
		t.Fatalf("retry content = %q (err=%v)", string(gotRetry), err)
	}

	// 3. Non-retryable HTTP 404 fails on 1st attempt without retrying.
	missingPath := filepath.Join(dir, "missing.zip")
	err = downloadFileHeaders(context.Background(), srv.URL+"/missing.zip", missingPath, nil)
	var httpErr *upstreamHTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
		t.Fatalf("404 err = %#v, want upstreamHTTPError(404)", err)
	}
	if notFoundHits.Load() != 1 {
		t.Fatalf("notFoundHits = %d, want 1 (no retries on 404)", notFoundHits.Load())
	}

	// 4. Streamed gtfsMaxZipBytes + 1 overflow removes .tmp and destination file.
	overflowPath := filepath.Join(dir, "overflow.zip")
	err = downloadFileHeaders(context.Background(), srv.URL+"/overflow.zip", overflowPath, nil)
	if err == nil || !strings.Contains(err.Error(), "zip too large") {
		t.Fatalf("overflow err = %v, want zip too large", err)
	}
	if _, err := os.Stat(overflowPath); !os.IsNotExist(err) {
		t.Fatalf("overflow destination file should not exist, stat err=%v", err)
	}
	if _, err := os.Stat(overflowPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("overflow .tmp file should be removed, stat err=%v", err)
	}
}

func TestRefreshTimetableAndWithZip(t *testing.T) {
	gtfsTmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", gtfsTmpDir)

	fixtureDir := t.TempDir()
	zipFixture := filepath.Join(fixtureDir, "feed.zip")
	writeTestZip(t, zipFixture, baseValidFeed())
	zipBytes, err := os.ReadFile(zipFixture)
	if err != nil {
		t.Fatalf("read zip fixture: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/feed.zip" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(zipBytes)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	// 1. refreshTimetableWithZip downloads and imports synthetic GTFS ZIP.
	src := rtSource{
		AgencyID:  "test_refresh_ok",
		staticURL: srv.URL + "/feed.zip",
	}
	if err := refreshTimetableWithZip(context.Background(), src, ""); err != nil {
		t.Fatalf("refreshTimetableWithZip failed: %v", err)
	}
	dbPath := gtfsTimetablePath(src.AgencyID)
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("expected imported db at %s: %v", dbPath, err)
	}
	if _, err := os.Stat(dbPath + ".zip"); !os.IsNotExist(err) {
		t.Fatalf("expected downloaded .zip removed after import, stat err=%v", err)
	}

	// 2. Invalid staticBBox fails before download.
	err = refreshTimetableWithZip(context.Background(), rtSource{
		AgencyID:   "test_bad_bbox",
		staticURL:  srv.URL + "/feed.zip",
		staticBBox: "invalid-bbox",
	}, "")
	if err == nil {
		t.Fatal("expected invalid staticBBox to return error")
	}

	// 3. Download error wraps "download:".
	err = refreshTimetableWithZip(context.Background(), rtSource{
		AgencyID:  "test_dl_err",
		staticURL: srv.URL + "/404.zip",
	}, "")
	if err == nil || !strings.Contains(err.Error(), "download:") {
		t.Fatalf("expected download error, got %v", err)
	}

	// 4. Pre-downloaded sharedZip with valid bbox imports without HTTP download.
	err = refreshTimetableWithZip(context.Background(), rtSource{
		AgencyID:   "test_shared_bbox",
		staticBBox: "41.50,41.60,2.40,2.50",
	}, zipFixture)
	if err != nil {
		t.Fatalf("refreshTimetableWithZip with sharedZip + bbox failed: %v", err)
	}
	if _, err := os.Stat(gtfsTimetablePath("test_shared_bbox")); err != nil {
		t.Fatalf("expected shared bbox db imported: %v", err)
	}
}

func TestRunTimetableRefresherSharedZipAndFreshSkip(t *testing.T) {
	gtfsTmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", gtfsTmpDir)

	fixtureDir := t.TempDir()
	zipFixture := filepath.Join(fixtureDir, "shared.zip")
	writeTestZip(t, zipFixture, baseValidFeed())
	zipBytes, err := os.ReadFile(zipFixture)
	if err != nil {
		t.Fatalf("read zip fixture: %v", err)
	}

	// Pre-import one fresh agency so runTimetableRefresher skips it.
	if err := refreshTimetableWithZip(context.Background(), rtSource{AgencyID: "agency_fresh"}, zipFixture); err != nil {
		t.Fatalf("seed fresh agency db: %v", err)
	}

	var sharedHits atomic.Int32
	var freshHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shared.zip":
			sharedHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(zipBytes)
		case "/fresh.zip":
			freshHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(zipBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	sharedURL := srv.URL + "/shared.zip"
	srcs := []rtSource{
		{AgencyID: "agency_empty_url", staticURL: ""},
		{AgencyID: "agency_fresh", staticURL: srv.URL + "/fresh.zip"},
		{AgencyID: "agency_shared_1", staticURL: sharedURL},
		{AgencyID: "agency_shared_2", staticURL: sharedURL},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runTimetableRefresher(ctx, srcs)
	}()

	db1 := gtfsTimetablePath("agency_shared_1")
	db2 := gtfsTimetablePath("agency_shared_2")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, err1 := os.Stat(db1)
		_, err2 := os.Stat(db2)
		if err1 == nil && err2 == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runTimetableRefresher did not exit after context cancellation")
	}

	if sharedHits.Load() != 1 {
		t.Fatalf("shared staticURL downloaded %d times, want 1", sharedHits.Load())
	}
	if freshHits.Load() != 0 {
		t.Fatalf("fresh agency staticURL downloaded %d times, want 0", freshHits.Load())
	}
	for _, p := range []string{db1, db2} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected SQLite timetable at %s: %v", p, err)
		}
	}
	// Verify no .shared.zip files remain in gtfsDir.
	entries, err := os.ReadDir(gtfsTmpDir)
	if err != nil {
		t.Fatalf("readdir gtfsDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".shared.zip") || strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("leftover temporary artifact found in gtfsDir: %s", e.Name())
		}
	}
}

func makeExpiringFeed(routeCodes []string, endDate string) map[string]string {
	f := baseValidFeed()
	var routes strings.Builder
	var trips strings.Builder
	var stopTimes strings.Builder
	routes.WriteString("route_id,agency_id,route_short_name,route_long_name,route_type\n")
	trips.WriteString("route_id,service_id,trip_id,trip_headsign,direction_id\n")
	stopTimes.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	for i, code := range routeCodes {
		rid := "R_" + code
		tid := fmt.Sprintf("T_%d_%s", i, code)
		routes.WriteString(fmt.Sprintf("%s,A1,%s,Line %s,3\n", rid, code, code))
		trips.WriteString(fmt.Sprintf("%s,S1,%s,Centre,0\n", rid, tid))
		stopTimes.WriteString(fmt.Sprintf("%s,08:00:00,08:00:00,ST1,1\n", tid))
		stopTimes.WriteString(fmt.Sprintf("%s,08:15:00,08:15:00,ST2,2\n", tid))
	}
	f["routes.txt"] = routes.String()
	f["trips.txt"] = trips.String()
	f["stop_times.txt"] = stopTimes.String()
	f["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,1,1,1,1,1,1,1,20260101," + endDate + "\n"
	return f
}

func runSingleRefresherPass(t *testing.T, srcs []rtSource) {
	t.Helper()
	origEvery := gtfsCheckEvery
	gtfsCheckEvery = 24 * time.Hour
	t.Cleanup(func() { gtfsCheckEvery = origEvery })

	// Cancel only once the initial pass has finished: the import honours ctx, so
	// a fixed sleep would abort slow (-race) imports mid-way.
	passDone := make(chan struct{})
	gtfsInitialPassHook = func() { close(passDone) }
	t.Cleanup(func() { gtfsInitialPassHook = nil })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runTimetableRefresher(ctx, srcs)
	}()
	select {
	case <-passDone:
	case <-done:
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatal("runTimetableRefresher initial pass did not finish")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("runTimetableRefresher did not exit after cancel")
	}
}

func TestConditionalRefreshNotModifiedAndImmediateUpdate(t *testing.T) {
	gtfsTmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", gtfsTmpDir)
	origNow := gtfsRefreshNow
	// 2026-12-18 is 13 days before 2026-12-31 => expiring_soon.
	gtfsRefreshNow = func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, madrid) }
	t.Cleanup(func() { gtfsRefreshNow = origNow })

	fixtureDir := t.TempDir()
	zipV1Path := filepath.Join(fixtureDir, "v1.zip")
	zipV2Path := filepath.Join(fixtureDir, "v2.zip")
	writeTestZip(t, zipV1Path, makeExpiringFeed([]string{"21", "23", "30"}, "20261231"))
	writeTestZip(t, zipV2Path, makeExpiringFeed([]string{"20"}, "20270630"))
	zipV1, err := os.ReadFile(zipV1Path)
	if err != nil {
		t.Fatalf("read v1 zip: %v", err)
	}
	zipV2, err := os.ReadFile(zipV2Path)
	if err != nil {
		t.Fatalf("read v2 zip: %v", err)
	}

	var mode atomic.Int32 // 1 = v1, 2 = v2
	mode.Store(1)
	var hits atomic.Int32
	var notModHits atomic.Int32
	var sawIfNoneMatch atomic.Value
	var sawIfModSince atomic.Value

	const (
		etagV1    = `"nap-1694-v1"`
		lastModV1 = "Thu, 17 Dec 2026 06:00:00 GMT"
		etagV2    = `"nap-1694-v2"`
		lastModV2 = "Tue, 22 Dec 2026 07:30:00 GMT"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		inm := r.Header.Get("If-None-Match")
		ims := r.Header.Get("If-Modified-Since")
		if inm != "" {
			sawIfNoneMatch.Store(inm)
		}
		if ims != "" {
			sawIfModSince.Store(ims)
		}
		if mode.Load() == 1 {
			if inm == etagV1 || ims == lastModV1 {
				notModHits.Add(1)
				w.Header().Set("ETag", etagV1)
				w.Header().Set("Last-Modified", lastModV1)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etagV1)
			w.Header().Set("Last-Modified", lastModV1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(zipV1)
			return
		}
		w.Header().Set("ETag", etagV2)
		w.Header().Set("Last-Modified", lastModV2)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(zipV2)
	}))
	defer srv.Close()

	src := rtSource{AgencyID: emtTarragonaAgencyID, staticURL: srv.URL + "/1694.zip"}

	// Pass 1: missing DB -> unconditional download & import stores ETag + Last-Modified.
	runSingleRefresherPass(t, []rtSource{src})
	dbPath := gtfsTimetablePath(emtTarragonaAgencyID)
	fi1, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("expected initial db at %s: %v", dbPath, err)
	}
	tt1, err := openRtTimetable(dbPath)
	if err != nil || tt1 == nil {
		t.Fatalf("open initial db: %v", err)
	}
	v1 := tt1.httpValidators(context.Background())
	routes1 := tt1.routeShortNames(context.Background())
	_ = tt1.db.Close()
	if v1.ETag != etagV1 || v1.LastModified != lastModV1 {
		t.Fatalf("stored validators = %+v, want ETag=%q LastModified=%q", v1, etagV1, lastModV1)
	}
	if _, ok := routes1["21"]; !ok {
		t.Fatalf("initial routes = %v, want route 21", routes1)
	}

	// Pass 2: DB is fresh (<20h) and expiring_soon -> conditional GET returns 304 and skips re-import.
	runSingleRefresherPass(t, []rtSource{src})
	if notModHits.Load() != 1 {
		t.Fatalf("notModHits = %d, want 1", notModHits.Load())
	}
	if got, _ := sawIfNoneMatch.Load().(string); got != etagV1 {
		t.Fatalf("If-None-Match = %q, want %q", got, etagV1)
	}
	if got, _ := sawIfModSince.Load().(string); got != lastModV1 {
		t.Fatalf("If-Modified-Since = %q, want %q", got, lastModV1)
	}
	fi2, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("stat db after 304: %v", err)
	}
	if !fi2.ModTime().Equal(fi1.ModTime()) {
		t.Fatalf("db mtime changed on 304 Not Modified: %v -> %v", fi1.ModTime(), fi2.ModTime())
	}

	// Pass 3: upstream publishes v2 -> conditional GET gets 200 OK and re-imports immediately before gtfsStaleAfter.
	mode.Store(2)
	runSingleRefresherPass(t, []rtSource{src})
	tt2, err := openRtTimetable(dbPath)
	if err != nil || tt2 == nil {
		t.Fatalf("open updated db: %v", err)
	}
	v2 := tt2.httpValidators(context.Background())
	routes2 := tt2.routeShortNames(context.Background())
	_ = tt2.db.Close()
	if v2.ETag != etagV2 || v2.LastModified != lastModV2 {
		t.Fatalf("updated validators = %+v, want ETag=%q LastModified=%q", v2, etagV2, lastModV2)
	}
	if _, ok := routes2["20"]; !ok {
		t.Fatalf("updated routes = %v, want route 20", routes2)
	}
	if _, ok := routes2["21"]; ok {
		t.Fatalf("updated routes = %v, expected retired route 21 removed", routes2)
	}
}

func TestConditionalRefreshFallbackWithoutValidators(t *testing.T) {
	gtfsTmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", gtfsTmpDir)
	origNow := gtfsRefreshNow
	gtfsRefreshNow = func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, madrid) }
	t.Cleanup(func() { gtfsRefreshNow = origNow })

	fixtureDir := t.TempDir()
	zipPath := filepath.Join(fixtureDir, "noval.zip")
	writeTestZip(t, zipPath, makeExpiringFeed([]string{"21"}, "20261231"))
	zipBytes, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		// Deliberately omit both ETag and Last-Modified headers.
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	src := rtSource{AgencyID: "agency_no_validators", staticURL: srv.URL + "/feed.zip"}

	// Pass 1: initial import.
	runSingleRefresherPass(t, []rtSource{src})
	if hits.Load() != 1 {
		t.Fatalf("hits after initial import = %d, want 1", hits.Load())
	}

	// Pass 2: fresh DB (<20h) without ETag/Last-Modified -> 20h fallback skips HTTP check.
	runSingleRefresherPass(t, []rtSource{src})
	if hits.Load() != 1 {
		t.Fatalf("hits on fresh DB without validators = %d, want 1 (20h fallback)", hits.Load())
	}

	// Pass 3: age DB past gtfsStaleAfter (20h) -> refreshes via 20h fallback.
	dbPath := gtfsTimetablePath(src.AgencyID)
	oldTime := time.Now().Add(-(gtfsStaleAfter + time.Hour))
	if err := os.Chtimes(dbPath, oldTime, oldTime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	runSingleRefresherPass(t, []rtSource{src})
	if hits.Load() != 2 {
		t.Fatalf("hits after 20h fallback expiry = %d, want 2", hits.Load())
	}
}

func TestConditionalRefreshSharedZipDeduplication(t *testing.T) {
	gtfsTmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", gtfsTmpDir)
	origNow := gtfsRefreshNow
	gtfsRefreshNow = func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, madrid) }
	t.Cleanup(func() { gtfsRefreshNow = origNow })

	fixtureDir := t.TempDir()
	zipPath := filepath.Join(fixtureDir, "shared_cond.zip")
	writeTestZip(t, zipPath, makeExpiringFeed([]string{"L1"}, "20261231"))
	zipBytes, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}

	var hits atomic.Int32
	var return304 atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if return304.Load() && r.Header.Get("If-None-Match") == `"shared-v1"` {
			w.Header().Set("ETag", `"shared-v1"`)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"shared-v1"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	sharedURL := srv.URL + "/shared.zip"
	srcs := []rtSource{
		{AgencyID: "shared_cond_1", staticURL: sharedURL},
		{AgencyID: "shared_cond_2", staticURL: sharedURL},
	}

	// Pass 1: initial shared import (1 HTTP request for 2 agencies).
	runSingleRefresherPass(t, srcs)
	if hits.Load() != 1 {
		t.Fatalf("initial shared hits = %d, want 1", hits.Load())
	}

	// Pass 2: conditional 304 shared check (still 1 HTTP request total for both agencies).
	return304.Store(true)
	runSingleRefresherPass(t, srcs)
	if hits.Load() != 2 {
		t.Fatalf("shared conditional 304 hits = %d, want 2 (1 per pass)", hits.Load())
	}
}

func TestUnknownStatusHourlyConditionalRefresh(t *testing.T) {
	gtfsTmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", gtfsTmpDir)
	now := time.Date(2026, 12, 19, 14, 0, 0, 0, madrid)
	origNow := gtfsRefreshNow
	gtfsRefreshNow = func() time.Time { return now }
	t.Cleanup(func() { gtfsRefreshNow = origNow })

	const (
		agency    = rubibusAgencyID
		etagV1    = `"nap-2059-empty"`
		lastModV1 = "Sat, 19 Dec 2026 12:00:00 GMT"
		etagV2    = `"nap-2059-fixed"`
		lastModV2 = "Sat, 19 Dec 2026 15:00:00 GMT"
	)

	// Seed an empty "unknown" SQLite DB (0 routes, 0 calendar rows) with stored
	// HTTP validators and current import_format + route_filter metadata.
	dbPath := gtfsTimetablePath(agency)
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open empty db: %v", err)
	}
	if _, err := db.Exec(gtfsSchema); err != nil {
		_ = db.Close()
		t.Fatalf("init schema: %v", err)
	}
	metaRows := [][2]string{
		{"agency_id", agency},
		{"import_format", gtfsImportFormat},
		{"route_filter", rubibusFilter},
		{"http_etag", etagV1},
		{"http_last_modified", lastModV1},
	}
	for _, m := range metaRows {
		if _, err := db.Exec("INSERT INTO gtfs_meta (key, value) VALUES (?, ?)", m[0], m[1]); err != nil {
			_ = db.Close()
			t.Fatalf("insert meta %s: %v", m[0], err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close empty db: %v", err)
	}

	// Verify gtfsConditionalValidators enables hourly conditional checks for unknown status.
	v, ok := gtfsConditionalValidators(context.Background(), agency, dbPath, now)
	if !ok {
		t.Fatal("expected gtfsConditionalValidators to return ok=true for unknown status with validators")
	}
	if v.ETag != etagV1 || v.LastModified != lastModV1 {
		t.Fatalf("validators = %+v, want ETag=%q LastModified=%q", v, etagV1, lastModV1)
	}

	// Prepare a recovered valid ZIP for pass 2.
	fixtureDir := t.TempDir()
	recoveredZipPath := filepath.Join(fixtureDir, "recovered.zip")
	feed := makeExpiringFeed([]string{"L1", "L2"}, "20270630")
	feed["agency.txt"] = "agency_id,agency_name,agency_url,agency_timezone\nRUB_1,Rubíbus,https://rubi.avanzagrupo.com,Europe/Madrid\n"
	feed["routes.txt"] = strings.ReplaceAll(feed["routes.txt"], ",A1,", ",RUB_1,")
	writeTestZip(t, recoveredZipPath, feed)
	recoveredZip, err := os.ReadFile(recoveredZipPath)
	if err != nil {
		t.Fatalf("read recovered zip: %v", err)
	}

	var mode atomic.Int32 // 1 = 304 Not Modified, 2 = 200 OK recovered feed
	mode.Store(1)
	var hits atomic.Int32
	var notModHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if mode.Load() == 1 && r.Header.Get("If-None-Match") == etagV1 {
			notModHits.Add(1)
			w.Header().Set("ETag", etagV1)
			w.Header().Set("Last-Modified", lastModV1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etagV2)
		w.Header().Set("Last-Modified", lastModV2)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(recoveredZip)
	}))
	defer srv.Close()

	src := rtSource{
		AgencyID:          agency,
		staticURL:         srv.URL + "/2059.zip",
		staticRouteFilter: rubibusFilter,
	}

	// Pass 1: fresh (<20h) unknown DB triggers conditional GET -> 304 Not Modified.
	runSingleRefresherPass(t, []rtSource{src})
	if hits.Load() != 1 || notModHits.Load() != 1 {
		t.Fatalf("pass 1 hits=%d notModHits=%d, want 1 and 1", hits.Load(), notModHits.Load())
	}

	// Pass 2: upstream publishes fixed feed -> 200 OK re-imports and recovers routes.
	mode.Store(2)
	runSingleRefresherPass(t, []rtSource{src})
	if hits.Load() != 2 {
		t.Fatalf("pass 2 hits=%d, want 2", hits.Load())
	}
	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		t.Fatalf("open recovered db: %v", err)
	}
	routes := tt.routeShortNames(context.Background())
	_ = tt.db.Close()
	if _, ok := routes["L1"]; !ok {
		t.Fatalf("recovered routes = %v, want L1", routes)
	}
}

type cancelOnEOFBody struct {
	data   []byte
	offset int
	cancel context.CancelFunc
}

func (b *cancelOnEOFBody) Read(p []byte) (int, error) {
	if b.offset < len(b.data) {
		n := copy(p, b.data[b.offset:])
		b.offset += n
		return n, nil
	}
	b.cancel()
	return 0, io.EOF
}

func (b *cancelOnEOFBody) Close() error { return nil }

func TestDownloadFileConditionalPreRenameCancellation(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "feed.zip")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	origTransport := gtfsDownloadTransport
	gtfsDownloadTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       &cancelOnEOFBody{data: []byte("PK-payload"), cancel: cancel},
			Request:    req,
		}, nil
	})
	t.Cleanup(func() { gtfsDownloadTransport = origTransport })

	_, err := downloadFileConditional(ctx, "http://127.0.0.1/feed.zip", outPath, nil, gtfsHTTPValidators{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got err=%v, want context.Canceled", err)
	}
	if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected %s not to exist after pre-rename cancellation", outPath)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if isGTFSTempFile(e.Name()) {
			t.Errorf("leftover temp file after cancellation: %s", e.Name())
		}
	}
}

func TestRefreshTimetableConcurrentUniqueTempFiles(t *testing.T) {
	gtfsTmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", gtfsTmpDir)

	fixtureDir := t.TempDir()
	zipPath := filepath.Join(fixtureDir, "feed.zip")
	writeTestZip(t, zipPath, baseValidFeed())
	zipBytes, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	src := rtSource{AgencyID: "concurrent_agency", staticURL: srv.URL + "/feed.zip"}
	const workers = 4
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = refreshTimetableWithZip(context.Background(), src, "")
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}
	entries, err := os.ReadDir(gtfsTmpDir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	var sawDB bool
	for _, e := range entries {
		if e.Name() == "concurrent_agency.db" {
			sawDB = true
		}
		if isGTFSTempFile(e.Name()) {
			t.Errorf("leftover temp file after concurrent refreshes: %s", e.Name())
		}
	}
	if !sawDB {
		t.Fatal("expected concurrent_agency.db to exist")
	}
}

func TestRunTimetableRefresherStartupStaleTempCleanup(t *testing.T) {
	gtfsTmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", gtfsTmpDir)

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	origNow := gtfsRefreshNow
	gtfsRefreshNow = func() time.Time { return now }
	t.Cleanup(func() { gtfsRefreshNow = origNow })

	staleTime := now.Add(-(gtfsStaleTempMaxAge + 10*time.Minute))
	freshTime := now.Add(-5 * time.Minute)

	writeAged := func(name string, modTime time.Time) {
		t.Helper()
		p := filepath.Join(gtfsTmpDir, name)
		if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if err := os.Chtimes(p, modTime, modTime); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
	}

	// Valid DBs (even very old) and fresh temp files must be preserved.
	keepFiles := []string{
		"renfe.db",
		"renfe.db.tmp-fresh1",
		"renfe.db.zip-fresh2",
		"renfe.db.shared.zip-fresh3",
		"renfe.db.zip-fresh2.tmp-fresh4",
	}
	writeAged("renfe.db", now.Add(-48*time.Hour))
	for _, name := range keepFiles[1:] {
		writeAged(name, freshTime)
	}

	// Stale temp files (unique and legacy patterns) must be removed.
	staleFiles := []string{
		"renfe.db.tmp-old1",
		"renfe.db.zip-old2",
		"renfe.db.shared.zip-old3",
		"renfe.db.zip-old2.tmp-old4",
		"fgc.db.tmp",
		"fgc.db.zip",
		"fgc.db.shared.zip",
	}
	for _, name := range staleFiles {
		writeAged(name, staleTime)
	}

	// Directories matching temp suffixes must never be removed.
	subDir := filepath.Join(gtfsTmpDir, "subdir.tmp")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chtimes(subDir, staleTime, staleTime); err != nil {
		t.Fatalf("chtimes dir: %v", err)
	}

	// Trigger startup sweep via runTimetableRefresher.
	runSingleRefresherPass(t, nil)

	for _, name := range keepFiles {
		if _, err := os.Stat(filepath.Join(gtfsTmpDir, name)); err != nil {
			t.Errorf("expected %s to be preserved, got err: %v", name, err)
		}
	}
	if _, err := os.Stat(subDir); err != nil {
		t.Errorf("expected directory %s to be preserved, got err: %v", subDir, err)
	}
	for _, name := range staleFiles {
		if _, err := os.Stat(filepath.Join(gtfsTmpDir, name)); !os.IsNotExist(err) {
			t.Errorf("expected stale temp file %s to be removed, stat err: %v", name, err)
		}
	}
}
