package main

import (
	"compress/gzip"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func newDispatchTestServer(publicDir string) *Server {
	s := &Server{
		w:         newWorld("test"),
		limiter:   newAPILimiter(),
		publicDir: publicDir,
	}
	s.fleet = newFleetBroadcaster(s)
	s.buildRoutes()
	return s
}

func writeTestFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

// ---------------------------------------------------------------- Requirement 1: ServeHTTP middleware

func TestServeHTTPMiddlewareBranches(t *testing.T) {
	pub := t.TempDir()
	writeTestFile(t, pub, "sample.txt", "hello world from static")
	writeTestFile(t, pub, "index.html", "<!doctype html><html><body>spa</body></html>")

	t.Run("empty RequestURI falls back to URL.RequestURI", func(t *testing.T) {
		s := newDispatchTestServer(pub)
		req := httptest.NewRequest(http.MethodGet, "http://example.test/sample.txt?v=1", nil)
		req.RequestURI = ""
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if got := rec.Body.String(); got != "hello world from static" {
			t.Fatalf("body = %q, want static content", got)
		}
	})

	t.Run("CORS OPTIONS preflight short-circuits with 204", func(t *testing.T) {
		s := newDispatchTestServer(pub)
		req := httptest.NewRequest(http.MethodOptions, "/api/lines", nil)
		req.Header.Set("Origin", "https://example.test")
		req.Header.Set("Access-Control-Request-Method", "GET")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("OPTIONS status = %d, want 204", rec.Code)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Fatalf("Access-Control-Allow-Origin = %q, want *", got)
		}
		if got := rec.Header().Get("Access-Control-Allow-Methods"); !strings.Contains(got, "GET") {
			t.Fatalf("Access-Control-Allow-Methods = %q, want GET", got)
		}
	})

	t.Run("API rate limit returns 429 JSON with Retry-After and no-store", func(t *testing.T) {
		s := newDispatchTestServer(pub)
		s.limiter.limit = 1

		req1 := httptest.NewRequest(http.MethodGet, "/api/does-not-exist", nil)
		req1.RemoteAddr = "198.51.100.10:12345"
		rec1 := httptest.NewRecorder()
		s.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusNotFound {
			t.Fatalf("first request status = %d, want 404", rec1.Code)
		}

		req2 := httptest.NewRequest(http.MethodGet, "/api/does-not-exist", nil)
		req2.RemoteAddr = "198.51.100.10:12346"
		rec2 := httptest.NewRecorder()
		s.ServeHTTP(rec2, req2)

		if rec2.Code != http.StatusTooManyRequests {
			t.Fatalf("second request status = %d, want 429", rec2.Code)
		}
		retryAfter := rec2.Header().Get("Retry-After")
		secs, err := strconv.Atoi(retryAfter)
		if err != nil || secs < 1 {
			t.Fatalf("Retry-After = %q, want positive integer", retryAfter)
		}
		if got := rec2.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", got)
		}
		body := decodeObj(t, rec2.Body.Bytes())
		if body.Get("success") != false {
			t.Fatalf("429 body success = %v, want false", body.Get("success"))
		}
		if !strings.Contains(jsString(body.Get("error")), "Too many requests") {
			t.Fatalf("429 body error = %v", body.Get("error"))
		}
	})

	t.Run("non-GET/HEAD returns 405 read-only JSON", func(t *testing.T) {
		s := newDispatchTestServer(pub)
		req := httptest.NewRequest(http.MethodPost, "/api/lines", nil)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)

		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST status = %d, want 405", rec.Code)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("success") != false {
			t.Fatalf("405 body success = %v, want false", body.Get("success"))
		}
	})

	t.Run("static-file error dispatches through errorHandler", func(t *testing.T) {
		s := newDispatchTestServer(pub)
		req := httptest.NewRequest(http.MethodGet, "/sample.txt", nil)
		req.Header.Set("Range", "bytes=9999-10000")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("invalid range status = %d, want 416", rec.Code)
		}
		if got := rec.Header().Get("Content-Range"); !strings.HasPrefix(got, "bytes */") {
			t.Fatalf("Content-Range = %q, want bytes */...", got)
		}
	})
}

// ---------------------------------------------------------------- Requirement 2: serveStatic headers & compression

func TestServeStaticHeadersAndCompressionGate(t *testing.T) {
	pub := t.TempDir()
	largeJS := strings.Repeat("console.log('arribo static asset payload');\n", 48)
	largeCSS := strings.Repeat(".bus-marker { color: #123456; padding: 4px; }\n", 48)
	htmlBody := "<!doctype html><html><body>" + strings.Repeat("<p>Arribo HTML</p>", 80) + "</body></html>"
	swBody := strings.Repeat("// service worker payload line\n", 64)

	writeTestFile(t, pub, "page.html", htmlBody)
	writeTestFile(t, pub, "sw.js", swBody)
	writeTestFile(t, pub, "js/app.js", largeJS)
	writeTestFile(t, pub, "css/base.css", largeCSS)
	writeTestFile(t, pub, "subdir/index.html", "<html>sub</html>")
	writeTestFile(t, pub, "assets/app-a1b2c3.js", largeJS)
	writeTestFile(t, pub, "manifest.webmanifest", "{}")

	s := newDispatchTestServer(pub)

	t.Run("only files under assets/ are immutable by name", func(t *testing.T) {
		for path, want := range map[string]string{"/assets/app-a1b2c3.js": "public, max-age=31536000, immutable", "/assets/../manifest.webmanifest": "public, max-age=300"} {
			rec := serveReq(s, http.MethodGet, path, nil)
			if got := rec.Header().Get("Cache-Control"); rec.Code != http.StatusOK || got != want {
				t.Errorf("%s: %d %q, want 200 %q", path, rec.Code, got, want)
			}
		}
	})

	t.Run("onHeaders sets no-store for html and sw.js", func(t *testing.T) {
		for _, path := range []string{"/page.html", "/sw.js"} {
			rec := serveReq(s, http.MethodGet, path, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", path, rec.Code)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store, no-cache, must-revalidate, max-age=0" {
				t.Errorf("%s Cache-Control = %q", path, got)
			}
			if got := rec.Header().Get("Pragma"); got != "no-cache" {
				t.Errorf("%s Pragma = %q, want no-cache", path, got)
			}
			if got := rec.Header().Get("Expires"); got != "0" {
				t.Errorf("%s Expires = %q, want 0", path, got)
			}
		}
	})

	t.Run("onHeaders sets immutable cache for versioned js and css", func(t *testing.T) {
		for _, path := range []string{"/js/app.js?v=20261217", "/css/base.css?v=20261217"} {
			rec := serveReq(s, http.MethodGet, path, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", path, rec.Code)
			}
			if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
				t.Errorf("%s Cache-Control = %q, want immutable", path, got)
			}
		}

		// Empty ?v= leaves versioned false and falls back to default 5-minute max-age.
		rec := serveReq(s, http.MethodGet, "/js/app.js?v=", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /js/app.js?v= status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=300" {
			t.Errorf("empty ?v= Cache-Control = %q, want public, max-age=300", got)
		}
	})

	t.Run("200-only compression gate compresses 200 but skips 206, 304, and HEAD", func(t *testing.T) {
		// 200 GET with Accept-Encoding: gzip -> compressed.
		rec200 := serveReq(s, http.MethodGet, "/js/app.js?v=1", map[string]string{
			"Accept-Encoding": "gzip",
		})
		if rec200.Code != http.StatusOK {
			t.Fatalf("200 status = %d", rec200.Code)
		}
		if got := rec200.Header().Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("200 Content-Encoding = %q, want gzip", got)
		}
		gr, err := gzip.NewReader(rec200.Body)
		if err != nil {
			t.Fatalf("gzip.NewReader: %v", err)
		}
		unzipped, err := io.ReadAll(gr)
		_ = gr.Close()
		if err != nil {
			t.Fatalf("read gzip body: %v", err)
		}
		if string(unzipped) != largeJS {
			t.Fatalf("decompressed body mismatch: len=%d want=%d", len(unzipped), len(largeJS))
		}
		etag := rec200.Header().Get("ETag")
		if etag == "" {
			t.Fatal("expected ETag on static response")
		}

		// 206 Partial Content -> must NOT compress.
		rec206 := serveReq(s, http.MethodGet, "/js/app.js?v=1", map[string]string{
			"Accept-Encoding": "gzip",
			"Range":           "bytes=0-63",
		})
		if rec206.Code != http.StatusPartialContent {
			t.Fatalf("206 status = %d, want 206", rec206.Code)
		}
		if got := rec206.Header().Get("Content-Encoding"); got != "" {
			t.Fatalf("206 Content-Encoding = %q, want empty", got)
		}
		if rec206.Body.String() != largeJS[:64] {
			t.Fatalf("206 body = %q, want first 64 bytes", rec206.Body.String())
		}

		// 304 Not Modified -> must NOT compress and body is empty.
		rec304 := serveReq(s, http.MethodGet, "/js/app.js?v=1", map[string]string{
			"Accept-Encoding": "gzip",
			"If-None-Match":   etag,
		})
		if rec304.Code != http.StatusNotModified {
			t.Fatalf("304 status = %d, want 304", rec304.Code)
		}
		if got := rec304.Header().Get("Content-Encoding"); got != "" {
			t.Fatalf("304 Content-Encoding = %q, want empty", got)
		}
		if rec304.Body.Len() != 0 {
			t.Fatalf("304 body len = %d, want 0", rec304.Body.Len())
		}

		// HEAD 200 -> must NOT compress and body is empty.
		recHead := serveReq(s, http.MethodHead, "/js/app.js?v=1", map[string]string{
			"Accept-Encoding": "gzip",
		})
		if recHead.Code != http.StatusOK {
			t.Fatalf("HEAD status = %d, want 200", recHead.Code)
		}
		if got := recHead.Header().Get("Content-Encoding"); got != "" {
			t.Fatalf("HEAD Content-Encoding = %q, want empty", got)
		}
		if recHead.Body.Len() != 0 {
			t.Fatalf("HEAD body len = %d, want 0", recHead.Body.Len())
		}
	})

	t.Run("directory redirect handled by serveStatic", func(t *testing.T) {
		rec := serveReq(s, http.MethodGet, "/subdir", nil)
		if rec.Code != http.StatusMovedPermanently {
			t.Fatalf("GET /subdir status = %d, want 301", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/subdir/" {
			t.Fatalf("Location = %q, want /subdir/", loc)
		}
	})
}

// ---------------------------------------------------------------- Requirement 3: sendPage & buildRoutes closures

func TestSendPageAndBuildRoutesClosures(t *testing.T) {
	pub := t.TempDir()
	writeTestFile(t, pub, "index.html", "<html>INDEX_PAGE</html>")
	writeTestFile(t, pub, "plan.html", "<html>PLAN_PAGE</html>")
	writeTestFile(t, pub, "dades.html", "<html>DADES_PAGE</html>")
	writeTestFile(t, pub, "fonts.html", "<html>FONTS_PAGE</html>")
	writeTestFile(t, pub, "sobre.html", "<html>SOBRE_PAGE</html>")
	writeTestFile(t, pub, "sw.js", "// SW_ROUTE_PAYLOAD")

	s := newDispatchTestServer(pub)

	cases := []struct {
		path string
		want string
	}{
		{"/plan", "PLAN_PAGE"},
		{"/dades", "DADES_PAGE"},
		{"/fonts", "FONTS_PAGE"},
		{"/sobre", "SOBRE_PAGE"},
		{"/about", "SOBRE_PAGE"},
		{"/info", "SOBRE_PAGE"},
		{"/contacte", "SOBRE_PAGE"},
		{"/contacto", "SOBRE_PAGE"},
	}

	for _, tc := range cases {
		t.Run("route "+tc.path, func(t *testing.T) {
			rec := serveReq(s, http.MethodGet, tc.path, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", tc.path, rec.Code)
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("GET %s body = %q, want %q", tc.path, rec.Body.String(), tc.want)
			}
			wantCC := "no-store, no-cache, must-revalidate, proxy-revalidate, max-age=0"
			if got := rec.Header().Get("Cache-Control"); got != wantCC {
				t.Errorf("GET %s Cache-Control = %q, want %q", tc.path, got, wantCC)
			}
			if got := rec.Header().Get("Pragma"); got != "no-cache" {
				t.Errorf("GET %s Pragma = %q, want no-cache", tc.path, got)
			}
			if got := rec.Header().Get("Expires"); got != "0" {
				t.Errorf("GET %s Expires = %q, want 0", tc.path, got)
			}
		})
	}

	t.Run("/sw.js buildRoutes closure", func(t *testing.T) {
		// In ServeHTTP, serveStatic intercepts /sw.js if it exists on disk.
		// Dispatch directly through s.dispatch to also exercise buildRoutes' /sw.js closure.
		req := httptest.NewRequest(http.MethodGet, "/sw.js", nil)
		rec := httptest.NewRecorder()
		q := &xreq{r: req, method: http.MethodGet, url: "/sw.js", pathname: "/sw.js", query: O()}
		res := newXres(rec, q)

		s.w.mu.Lock()
		s.dispatch(q, res, false)
		s.w.mu.Unlock()
		if err := res.flush(); err != nil {
			t.Fatalf("res.flush: %v", err)
		}

		if rec.Code != http.StatusOK {
			t.Fatalf("/sw.js dispatch status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "SW_ROUTE_PAYLOAD") {
			t.Fatalf("/sw.js dispatch body = %q", rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "proxy-revalidate") {
			t.Fatalf("/sw.js dispatch Cache-Control = %q, want sendPage header", got)
		}
	})

	t.Run("missing page file returns 404", func(t *testing.T) {
		emptyPub := t.TempDir()
		sMissing := newDispatchTestServer(emptyPub)
		rec := serveReq(sMissing, http.MethodGet, "/plan", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("missing plan.html status = %d, want 404", rec.Code)
		}
	})

	t.Run("unmatched route returns real HTTP 404 page", func(t *testing.T) {
		rec := serveReq(s, http.MethodGet, "/unmatched/spa/view", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /unmatched/spa/view status = %d, want 404", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "<h1>404</h1>") {
			t.Fatalf("GET /unmatched/spa/view body = %q, want 404 page", rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("GET /unmatched/spa/view Cache-Control = %q, want no-store", got)
		}
	})

	t.Run("directory target in sendPage returns errNext and falls back to 404", func(t *testing.T) {
		dirPub := t.TempDir()
		if err := os.Mkdir(filepath.Join(dirPub, "plan.html"), 0o755); err != nil {
			t.Fatalf("mkdir plan.html: %v", err)
		}
		writeTestFile(t, dirPub, "index.html", "<html>SPA_FALLBACK</html>")
		sDir := newDispatchTestServer(dirPub)

		// Direct call to sendPage verifies errNext.
		req := httptest.NewRequest(http.MethodGet, "/plan", nil)
		res := newXres(httptest.NewRecorder(), &xreq{r: req, method: http.MethodGet, pathname: "/plan"})
		if err := sDir.sendPage(res, "plan.html"); err != errNext {
			t.Fatalf("sendPage(dir) err = %v, want errNext", err)
		}

		// End-to-end through ServeHTTP falls through errNext to the '*' 404 route.
		rec := serveReq(sDir, http.MethodGet, "/plan", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /plan with dir plan.html status = %d, want 404", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "<h1>404</h1>") {
			t.Fatalf("GET /plan fallback body = %q, want 404 page", rec.Body.String())
		}
	})
}

// ---------------------------------------------------------------- Requirement 4: SSE admission & stripFleetHistory

func TestFleetBroadcasterAdmissionCaps(t *testing.T) {
	t.Run("405 on HEAD /api/fleet/events", func(t *testing.T) {
		s := newDispatchTestServer("")
		rec := serveReq(s, http.MethodHead, "/api/fleet/events", nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("HEAD /api/fleet/events status = %d, want 405", rec.Code)
		}
	})

	t.Run("503 when global sseMaxClients cap reached", func(t *testing.T) {
		s := newDispatchTestServer("")
		s.w.mu.Lock()
		for i := 0; i < sseMaxClients; i++ {
			s.fleet.clients = append(s.fleet.clients, &sseClient{key: "other-" + itoa(i), queue: newMsgQueue[[]byte]()})
		}
		s.w.mu.Unlock()

		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil)
		req.RemoteAddr = "203.0.113.10:4000"
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("global cap status = %d, want 503", rec.Code)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if !strings.Contains(jsString(body.Get("error")), "Too many fleet stream clients") {
			t.Fatalf("unexpected 503 error: %v", body.Get("error"))
		}
	})

	t.Run("429 when per-client sseMaxPerClient cap reached", func(t *testing.T) {
		s := newDispatchTestServer("")
		s.w.mu.Lock()
		s.fleet.perClient[clientKey("203.0.113.20")] = sseMaxPerClient
		s.w.mu.Unlock()

		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil)
		req.RemoteAddr = "203.0.113.20:4001"
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)

		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("per-client cap status = %d, want 429", rec.Code)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if !strings.Contains(jsString(body.Get("error")), "Too many fleet streams from this client") {
			t.Fatalf("unexpected 429 error: %v", body.Get("error"))
		}
	})
}

func TestStripFleetHistoryEdgeCasesAndCoordinateBackfill(t *testing.T) {
	if got := stripFleetHistory(nil); got != nil {
		t.Fatalf("stripFleetHistory(nil) = %v, want nil", got)
	}

	emptySnap := O("vehicles", []any{}, "ts", 100.0)
	if got := stripFleetHistory(emptySnap); got != emptySnap {
		t.Fatalf("empty vehicles snapshot should be returned unchanged")
	}

	noVehiclesSnap := O("ts", 200.0)
	if got := stripFleetHistory(noVehiclesSnap); got != noVehiclesSnap {
		t.Fatalf("missing vehicles snapshot should be returned unchanged")
	}

	// Vehicle 1: latitude/longitude only (with 0.0 longitude) + history array.
	v1 := O("id", "v1", "latitude", 41.5, "longitude", 0.0, "history", []any{O("lat", 41.4, "lon", 0.1)})
	// Vehicle 2: lat/lon only (with 0.0 latitude).
	v2 := O("id", "v2", "lat", 0.0, "lon", 2.4)
	// Vehicle 3: non-finite / nullish coordinates should not backfill.
	v3 := O("id", "v3", "latitude", math.NaN(), "longitude", nil)

	snap := O(
		"timestamp", 12345.0,
		"vehicles", []any{v1, v2, v3, nil, "raw-entry"},
	)

	stripped := stripFleetHistory(snap)
	if stripped == snap {
		t.Fatal("expected shallow copy of snapshot")
	}
	if stripped.Get("timestamp") != 12345.0 {
		t.Fatalf("timestamp = %v, want 12345", stripped.Get("timestamp"))
	}
	// Original vehicle must retain its history array.
	if v1.IsUndef("history") {
		t.Fatal("original v1 history was mutated")
	}

	vehicles, ok := stripped.Get("vehicles").([]any)
	if !ok || len(vehicles) != 5 {
		t.Fatalf("vehicles len = %d, want 5", len(vehicles))
	}

	out1 := vehicles[0].(*Obj)
	if !out1.IsUndef("history") {
		t.Errorf("v1 history should be stripped")
	}
	if out1.Get("lat") != 41.5 || out1.Get("lon") != 0.0 {
		t.Errorf("v1 lat/lon backfill = (%v, %v), want (41.5, 0)", out1.Get("lat"), out1.Get("lon"))
	}

	out2 := vehicles[1].(*Obj)
	if out2.Get("latitude") != 0.0 || out2.Get("longitude") != 2.4 {
		t.Errorf("v2 latitude/longitude backfill = (%v, %v), want (0, 2.4)", out2.Get("latitude"), out2.Get("longitude"))
	}

	out3 := vehicles[2].(*Obj)
	if !out3.IsUndef("lat") || !out3.IsUndef("lon") {
		t.Errorf("v3 non-finite/nullish coords should not backfill: lat=%v lon=%v", out3.Get("lat"), out3.Get("lon"))
	}

	if vehicles[3] != nil || vehicles[4] != "raw-entry" {
		t.Errorf("non-*Obj entries not preserved: %v, %v", vehicles[3], vehicles[4])
	}
}

// ---------------------------------------------------------------- Requirement 5: Diagnostic handlers

func TestDiagUpstreamMissingAndActiveStates(t *testing.T) {
	t.Run("missing circuit and canary", func(t *testing.T) {
		s := newDispatchTestServer("")
		s.bridge = &WorkerBridge{
			isHealthy:     false,
			workerMetrics: nil,
		}

		rec := serveReq(s, http.MethodGet, "/api/diagnostics/upstream", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("success") != true {
			t.Fatalf("success = %v, want true", body.Get("success"))
		}
		up := body.ObjAt("upstream")
		if up == nil || up.Get("available") != false {
			t.Fatalf("expected upstream.available=false, got %s", string(toJSON(up)))
		}
		if up.Get("snapshotAgeMs") != nil || up.Get("canary") != nil {
			t.Errorf("expected nil snapshotAgeMs and canary, got %s", string(toJSON(up)))
		}
	})

	t.Run("active circuit with undefined vehicleDeliveryStatus and failing canary", func(t *testing.T) {
		s := newDispatchTestServer("")
		now := float64(nowMs())
		s.bridge = &WorkerBridge{
			isHealthy:     true,
			lastHeartbeat: now - 1000,
			workerMetrics: O(
				"upstream", O(
					"timestamp", now-2500,
					"circuitOpen", true,
					"circuitOpenUntil", now+30000,
					"consecutiveFailures", 3.0,
					"cooldownMs", 30000.0,
					"lastError", "timeout",
					"lastVehicleSuccessAt", now-5000,
					"lastArrivalsSuccessAt", now-4000,
					"lastFailureAt", now-1000,
				),
				"upstreamCanary", O(
					"ok", false,
					"error", "HTTP 503",
					"checkedAt", now-1500,
				),
			),
		}

		rec := serveReq(s, http.MethodGet, "/api/diagnostics/upstream", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := decodeObj(t, rec.Body.Bytes())
		up := body.ObjAt("upstream")
		if up == nil {
			t.Fatal("missing upstream object")
		}
		if up.Get("circuitOpen") != true {
			t.Errorf("circuitOpen = %v, want true", up.Get("circuitOpen"))
		}
		if up.Get("vehicleDeliveryStatus") != nil {
			t.Errorf("undefined vehicleDeliveryStatus should serialize as nil, got %v", up.Get("vehicleDeliveryStatus"))
		}
		if age, ok := up.Get("snapshotAgeMs").(float64); !ok || age < 0 {
			t.Errorf("snapshotAgeMs = %v, want non-negative float64", up.Get("snapshotAgeMs"))
		}
		canary := up.ObjAt("canary")
		if canary == nil || canary.Get("ok") != false || canary.Get("error") != "HTTP 503" {
			t.Errorf("unexpected canary: %s", string(toJSON(canary)))
		}
		if age, ok := canary.Get("ageMs").(float64); !ok || age < 0 {
			t.Errorf("canary.ageMs = %v, want non-negative float64", canary.Get("ageMs"))
		}
	})

	t.Run("active circuit with defined vehicleDeliveryStatus", func(t *testing.T) {
		s := newDispatchTestServer("")
		now := float64(nowMs())
		s.bridge = &WorkerBridge{
			isHealthy: true,
			workerMetrics: O(
				"upstream", O(
					"timestamp", now-500,
					"circuitOpen", false,
					"vehicleDeliveryStatus", "ok",
				),
				"upstreamCanary", O("ok", true, "checkedAt", now-500),
			),
		}

		rec := serveReq(s, http.MethodGet, "/api/diagnostics/upstream", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		up := decodeObj(t, rec.Body.Bytes()).ObjAt("upstream")
		if up.Get("vehicleDeliveryStatus") != "ok" {
			t.Errorf("vehicleDeliveryStatus = %v, want ok", up.Get("vehicleDeliveryStatus"))
		}
		if up.ObjAt("canary").Get("ok") != true {
			t.Errorf("canary.ok = %v, want true", up.ObjAt("canary").Get("ok"))
		}
	})
}

func TestDiagTestOnlineAndOfflineTrackerResponses(t *testing.T) {
	t.Run("online tracker response", func(t *testing.T) {
		s := newOfflineAPITestServer(t, nil)

		rec := serveReq(s, http.MethodGet, "/api/diagnostics/test?lineId=2", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", cc)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("success") != true {
			t.Fatalf("success = %v, want true (body=%s)", body.Get("success"), rec.Body.String())
		}
		if body.Get("lineId") != "2" {
			t.Errorf("lineId = %v, want 2", body.Get("lineId"))
		}
		if body.Get("status") != "online" {
			t.Errorf("status = %v, want online", body.Get("status"))
		}
		if body.Get("statusCode") != 200.0 {
			t.Errorf("statusCode = %v, want 200", body.Get("statusCode"))
		}
		if active, ok := body.Get("activeVehicles").(float64); !ok || active < 0 {
			t.Errorf("activeVehicles = %v, want non-negative number", body.Get("activeVehicles"))
		}
		if msg := jsString(body.Get("message")); !strings.Contains(msg, "vehicles actius.") {
			t.Errorf("message = %q, want vehicles actius suffix", msg)
		}
		if testedAt := jsString(body.Get("testedAt")); len(strings.Split(testedAt, ":")) != 3 {
			t.Errorf("testedAt = %q, want H:MM:SS", testedAt)
		}
	})

	t.Run("invalid lineId returns 400 with no-store", func(t *testing.T) {
		s := newDispatchTestServer("")
		s.w.tracker = nil // must fail validation before touching tracker
		rec := serveReq(s, http.MethodGet, "/api/diagnostics/test?lineId=99", nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("HTTP status = %d, want 400", rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", cc)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("success") != false {
			t.Fatalf("success = %v, want false", body.Get("success"))
		}
	})

	t.Run("failing tracker response returns HTTP 502 offline payload with no-store", func(t *testing.T) {
		s := newDispatchTestServer("")
		s.w.tracker = nil // forces getLineDetails to panic inside tryJS without network I/O
		rec := serveReq(s, http.MethodGet, "/api/diagnostics/test", nil)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("HTTP status = %d, want 502", rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", cc)
		}
		body := decodeObj(t, rec.Body.Bytes())
		if body.Get("success") != false {
			t.Fatalf("success = %v, want false", body.Get("success"))
		}
		if body.Get("lineId") != "1" {
			t.Errorf("default lineId = %v, want 1", body.Get("lineId"))
		}
		if body.Get("status") != "offline" || body.Get("statusCode") != 502.0 {
			t.Errorf("status=%v statusCode=%v, want offline/502", body.Get("status"), body.Get("statusCode"))
		}
		if body.Get("error") != "Upstream check failed" {
			t.Errorf("error = %v, want Upstream check failed", body.Get("error"))
		}
	})
}
