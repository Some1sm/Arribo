package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func resetRailRoutesCaches(t *testing.T) {
	t.Helper()
	clearCache := func(c *precompressedCache) {
		c.mu.Lock()
		c.key = ""
		c.at = c.at.Add(-1000)
		c.raw = nil
		c.gz = nil
		c.etagRaw = ""
		c.etagGz = ""
		c.mu.Unlock()
	}
	clearCache(&railRoutesCache)
	clearCache(&railRoutesEncCache)
	t.Cleanup(func() {
		clearCache(&railRoutesCache)
		clearCache(&railRoutesEncCache)
	})
}

func TestHRailRoutesRawEncodedAndGzip(t *testing.T) {
	resetRailRoutesCaches(t)

	// Seed a synthetic FGC rail line with enough non-collinear geometry points so
	// simplified JSON exceeds 1024 B and gzip precompression is exercised.
	geom := make([][2]float64, 0, 120)
	for i := 0; i < 120; i++ {
		zig := 0.0
		if i%2 == 1 {
			zig = 0.006
		}
		geom = append(geom, [2]float64{
			41.4000 + float64(i)*0.002,
			2.1200 + zig,
		})
	}
	setTestRTCatalogOp(t, "fgc", &rtCatalogOp{
		AgencyID: "fgc",
		Mode:     "rail",
		Lines: []rtRoute{
			{Code: "S1", Name: "Synthetic Line S1", Color: "#EE7600"},
			{Code: "NOPROF", Name: "Missing Profile"},
			{Code: "SHORT", Name: "Too Short Geom"},
		},
		Profiles: map[string]*rtLineProfile{
			"S1": {
				Code: "S1",
				Directions: []rtLineDirection{
					{DirectionID: 0, Geometry: geom, GeometryFromStops: false},
				},
			},
			"SHORT": {
				Code: "SHORT",
				Directions: []rtLineDirection{
					{DirectionID: 0, Geometry: [][2]float64{{41.40, 2.12}}},
				},
			},
		},
	})

	s := newNetworkVehiclesTestServer(t, nil)

	// 1. Raw JSON response (/api/network/rail-routes).
	recRaw := serveReq(s, http.MethodGet, "/api/network/rail-routes", nil)
	if recRaw.Code != http.StatusOK {
		t.Fatalf("raw status = %d, want 200; body=%s", recRaw.Code, recRaw.Body.String())
	}
	if got := recRaw.Header().Get("Cache-Control"); got != "public, max-age=120" {
		t.Fatalf("raw Cache-Control = %q, want public, max-age=120", got)
	}
	if vary := strings.ToLower(recRaw.Header().Get("Vary")); !strings.Contains(vary, "accept-encoding") {
		t.Fatalf("raw Vary = %q, want Accept-Encoding", recRaw.Header().Get("Vary"))
	}
	var rawPayload struct {
		Success bool `json:"success"`
		Lines   []struct {
			LineRef  string       `json:"lineRef"`
			AgencyID string       `json:"agencyId"`
			Code     string       `json:"code"`
			Mode     string       `json:"mode"`
			Color    string       `json:"color"`
			Path     [][2]float64 `json:"path"`
			Enc      string       `json:"enc"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(recRaw.Body.Bytes(), &rawPayload); err != nil {
		t.Fatalf("unmarshal raw payload: %v", err)
	}
	if !rawPayload.Success {
		t.Fatal("expected success=true on raw response")
	}
	foundS1 := false
	for _, l := range rawPayload.Lines {
		if l.LineRef == "fgc:NOPROF" || l.LineRef == "fgc:SHORT" {
			t.Fatalf("unexpected invalid line in response: %+v", l)
		}
		if l.LineRef == "fgc:S1" {
			foundS1 = true
			if l.Code != "S1" || l.Color != "#EE7600" || len(l.Path) < 2 || l.Enc != "" {
				t.Fatalf("unexpected raw S1 entry: %+v", l)
			}
		}
	}
	if !foundS1 {
		t.Fatalf("expected fgc:S1 in raw rail routes, got %+v", rawPayload.Lines)
	}

	// 2. Gzipped raw response hits precompressed cache with Content-Encoding: gzip.
	recRawGz := serveReq(s, http.MethodGet, "/api/network/rail-routes", map[string]string{
		"Accept-Encoding": "gzip",
	})
	if recRawGz.Code != http.StatusOK {
		t.Fatalf("raw gzip status = %d, want 200", recRawGz.Code)
	}
	if got := recRawGz.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("raw gzip Content-Encoding = %q, want gzip", got)
	}
	gr, err := gzip.NewReader(bytes.NewReader(recRawGz.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	unzipped, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || !bytes.Equal(unzipped, recRaw.Body.Bytes()) {
		t.Fatalf("gunzipped raw payload mismatch (err=%v)", err)
	}

	// 3. Encoded polyline response (/api/network/rail-routes?enc=1).
	recEnc := serveReq(s, http.MethodGet, "/api/network/rail-routes?enc=1", nil)
	if recEnc.Code != http.StatusOK {
		t.Fatalf("enc=1 status = %d, want 200; body=%s", recEnc.Code, recEnc.Body.String())
	}
	var encPayload struct {
		Success bool `json:"success"`
		Lines   []struct {
			LineRef string `json:"lineRef"`
			Code    string `json:"code"`
			Enc     string `json:"enc"`
			Path    any    `json:"path"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(recEnc.Body.Bytes(), &encPayload); err != nil {
		t.Fatalf("unmarshal enc=1 payload: %v", err)
	}
	if !encPayload.Success {
		t.Fatal("expected success=true on enc=1 response")
	}
	foundEncS1 := false
	for _, l := range encPayload.Lines {
		if l.LineRef == "fgc:S1" {
			foundEncS1 = true
			if l.Enc == "" || l.Path != nil {
				t.Fatalf("expected enc string and nil path for fgc:S1, got %+v", l)
			}
		}
	}
	if !foundEncS1 {
		t.Fatalf("expected fgc:S1 in enc=1 rail routes, got %+v", encPayload.Lines)
	}
}

func TestSendPrecompressedJSON(t *testing.T) {
	raw := []byte(`{"success":true,"data":"` + strings.Repeat("x", 1400) + `"}`)
	gz := gzipBytes(raw)
	if len(gz) == 0 {
		t.Fatal("expected gzipBytes to compress >1024B payload")
	}

	// Gzip client receives precompressed bytes and headers.
	rGz := httptest.NewRequest(http.MethodGet, "/test", nil)
	rGz.Header.Set("Accept-Encoding", "br, gzip")
	qGz := &xreq{r: rGz, method: http.MethodGet}
	resGz := newXres(httptest.NewRecorder(), qGz)
	sendPrecompressedJSON(qGz, resGz, raw, gz, 90)
	if resGz.status != http.StatusOK {
		t.Fatalf("gzip status = %d, want 200", resGz.status)
	}
	if got := resGz.h.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if got := resGz.h.Get("Cache-Control"); got != "public, max-age=90" {
		t.Fatalf("Cache-Control = %q, want public, max-age=90", got)
	}
	if !bytes.Equal(resGz.body, gz) {
		t.Fatal("gzip response body mismatch")
	}

	// Plain client with nil raw falls back to gunzipBytes(gz).
	rPlain := httptest.NewRequest(http.MethodGet, "/test", nil)
	qPlain := &xreq{r: rPlain, method: http.MethodGet}
	resPlain := newXres(httptest.NewRecorder(), qPlain)
	sendPrecompressedJSON(qPlain, resPlain, nil, gz, 45)
	if resPlain.status != http.StatusOK {
		t.Fatalf("plain status = %d, want 200", resPlain.status)
	}
	if got := resPlain.h.Get("Content-Encoding"); got != "" {
		t.Fatalf("plain Content-Encoding = %q, want empty", got)
	}
	if got := resPlain.h.Get("Cache-Control"); got != "public, max-age=45" {
		t.Fatalf("plain Cache-Control = %q, want public, max-age=45", got)
	}
	if !bytes.Equal(resPlain.body, raw) {
		t.Fatal("plain gunzipped response body mismatch")
	}
}

func TestSendPrecompressedJSONWithETagDeferredGunzip304AndHead(t *testing.T) {
	raw := []byte(`{"success":true,"data":"` + strings.Repeat("y", 2048) + `"}`)
	gz := gzipBytes(raw)
	if len(gz) == 0 {
		t.Fatal("expected gzipBytes to compress >1024B payload")
	}
	etagRaw := weakETagBytes(raw)
	etagGz := weakETagBytes(gz)

	// 1. Identity GET defers gunzip to flush() instead of populating res.body under lock.
	rGet := httptest.NewRequest(http.MethodGet, "/test", nil)
	qGet := &xreq{r: rGet, method: http.MethodGet}
	recGet := httptest.NewRecorder()
	resGet := newXres(recGet, qGet)
	sendPrecompressedJSONWithETag(qGet, resGet, nil, gz, etagRaw, etagGz, 30)
	if resGet.status != http.StatusOK {
		t.Fatalf("identity GET status = %d, want 200", resGet.status)
	}
	if resGet.body != nil || len(resGet.gunzipBody) == 0 {
		t.Fatalf("expected deferred gunzipBody with nil res.body before flush; bodyLen=%d gunzipLen=%d", len(resGet.body), len(resGet.gunzipBody))
	}
	if got := resGet.h.Get("ETag"); got != etagRaw {
		t.Fatalf("identity GET ETag = %q, want %q", got, etagRaw)
	}
	if err := resGet.flush(); err != nil {
		t.Fatalf("identity GET flush: %v", err)
	}
	if recGet.Code != http.StatusOK || recGet.Header().Get("Content-Encoding") != "" {
		t.Fatalf("identity GET flushed: code=%d CE=%q", recGet.Code, recGet.Header().Get("Content-Encoding"))
	}
	if !bytes.Equal(recGet.Body.Bytes(), raw) {
		t.Fatal("identity GET flushed body mismatch")
	}

	// 2. Non-gzip If-None-Match -> 304 Not Modified without decompressing gz.
	corruptGz := []byte("not-valid-gzip-bytes")
	r304 := httptest.NewRequest(http.MethodGet, "/test", nil)
	r304.Header.Set("If-None-Match", etagRaw)
	q304 := &xreq{r: r304, method: http.MethodGet}
	rec304 := httptest.NewRecorder()
	res304 := newXres(rec304, q304)
	sendPrecompressedJSONWithETag(q304, res304, nil, corruptGz, etagRaw, etagGz, 30)
	if res304.status != http.StatusNotModified {
		t.Fatalf("identity 304 status = %d, want 304", res304.status)
	}
	if res304.gunzipBody != nil || len(res304.body) != 0 {
		t.Fatalf("identity 304 should not schedule gunzip or body")
	}
	if err := res304.flush(); err != nil {
		t.Fatalf("identity 304 flush: %v", err)
	}
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("identity 304 flushed: code=%d bodyLen=%d", rec304.Code, rec304.Body.Len())
	}

	// 3. Non-gzip HEAD -> 200 OK with ETag and headers, no decompression, empty body.
	rHead := httptest.NewRequest(http.MethodHead, "/test", nil)
	qHead := &xreq{r: rHead, method: http.MethodHead}
	recHead := httptest.NewRecorder()
	resHead := newXres(recHead, qHead)
	sendPrecompressedJSONWithETag(qHead, resHead, nil, corruptGz, etagRaw, etagGz, 30)
	if resHead.status != http.StatusOK || resHead.gunzipBody != nil {
		t.Fatalf("identity HEAD status=%d gunzipLen=%d, want 200 and 0", resHead.status, len(resHead.gunzipBody))
	}
	if got := resHead.h.Get("ETag"); got != etagRaw {
		t.Fatalf("identity HEAD ETag = %q, want %q", got, etagRaw)
	}
	if err := resHead.flush(); err != nil {
		t.Fatalf("identity HEAD flush: %v", err)
	}
	if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 {
		t.Fatalf("identity HEAD flushed: code=%d bodyLen=%d", recHead.Code, recHead.Body.Len())
	}
}

func TestGunzipBytesInvalidAndTruncated(t *testing.T) {
	if got := gunzipBytes(nil); got != nil {
		t.Fatalf("gunzipBytes(nil) = %v, want nil", got)
	}
	if got := gunzipBytes([]byte("not-gzip")); got != nil {
		t.Fatalf("gunzipBytes(invalid) = %v, want nil", got)
	}
	raw := []byte(strings.Repeat("hello world ", 200))
	gz := gzipBytes(raw)
	if len(gz) < 18 {
		t.Fatalf("unexpectedly short gz len %d", len(gz))
	}
	// Truncated gzip stream should return nil on ReadFrom error.
	if got := gunzipBytes(gz[:len(gz)-10]); got != nil {
		t.Fatalf("gunzipBytes(truncated) = %v, want nil", got)
	}
	// Corrupt huge ISIZE trailer (4 GiB) must be safely capped and rejected on trailer check.
	hugeTrailer := append([]byte(nil), gz...)
	binary.LittleEndian.PutUint32(hugeTrailer[len(hugeTrailer)-4:], 0xFFFFFFFF)
	if got := gunzipBytes(hugeTrailer); got != nil {
		t.Fatalf("gunzipBytes(corrupt ISIZE) = %d bytes, want nil", len(got))
	}
}

func TestGzipBytesThresholdRepeatedAndConcurrent(t *testing.T) {
	t.Run("threshold_boundary", func(t *testing.T) {
		for _, size := range []int{0, 1, 512, 1023} {
			if got := gzipBytes(bytes.Repeat([]byte("a"), size)); got != nil {
				t.Fatalf("gzipBytes(%d bytes) = %d bytes, want nil", size, len(got))
			}
		}
		for _, size := range []int{1024, 1025, 8192} {
			raw := bytes.Repeat([]byte("b"), size)
			gz := gzipBytes(raw)
			if len(gz) == 0 {
				t.Fatalf("gzipBytes(%d bytes) returned empty", size)
			}
			got := gunzipBytes(gz)
			if !bytes.Equal(got, raw) {
				t.Fatalf("gunzipBytes roundtrip mismatch for %d bytes: got %d", size, len(got))
			}
		}
	})

	t.Run("repeated_calls", func(t *testing.T) {
		for i := range 12 {
			raw := []byte(fmt.Sprintf(`{"iter":%d,"payload":"%s"}`, i, strings.Repeat(fmt.Sprintf("v%d-", i), 512)))
			gz := gzipBytes(raw)
			if len(gz) == 0 {
				t.Fatalf("repeated gzipBytes(%d) returned empty", i)
			}
			got := gunzipBytes(gz)
			if !bytes.Equal(got, raw) {
				t.Fatalf("repeated gzipBytes(%d) roundtrip mismatch", i)
			}
		}
	})

	t.Run("concurrent_calls", func(t *testing.T) {
		const workers = 8
		const iters = 8
		errCh := make(chan error, workers*iters)
		var wg sync.WaitGroup
		for g := range workers {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				for i := range iters {
					raw := []byte(fmt.Sprintf(`{"w":%d,"i":%d,"data":"%s"}`, worker, i, strings.Repeat("network-vehicles-", 100)))
					gz := gzipBytes(raw)
					if len(gz) == 0 {
						errCh <- fmt.Errorf("gzipBytes(w=%d, i=%d) returned empty", worker, i)
						return
					}
					got := gunzipBytes(gz)
					if !bytes.Equal(got, raw) {
						errCh <- fmt.Errorf("gunzipBytes(w=%d, i=%d) mismatch", worker, i)
						return
					}
				}
			}(g)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatal(err)
		}
	})
}

func TestToFiniteFloat64AndAnyToLatLonPairs(t *testing.T) {
	// toFiniteFloat64
	if _, ok := toFiniteFloat64(nil); ok {
		t.Error("expected nil to fail toFiniteFloat64")
	}
	if _, ok := toFiniteFloat64(Undefined); ok {
		t.Error("expected Undefined to fail toFiniteFloat64")
	}
	if _, ok := toFiniteFloat64(math.NaN()); ok {
		t.Error("expected NaN to fail toFiniteFloat64")
	}
	if _, ok := toFiniteFloat64(math.Inf(1)); ok {
		t.Error("expected +Inf to fail toFiniteFloat64")
	}
	if _, ok := toFiniteFloat64("not-a-number"); ok {
		t.Error("expected non-numeric string to fail toFiniteFloat64")
	}
	if f, ok := toFiniteFloat64("41.54"); !ok || f != 41.54 {
		t.Errorf("toFiniteFloat64(\"41.54\") = (%v, %v), want (41.54, true)", f, ok)
	}
	if f, ok := toFiniteFloat64(0.0); !ok || f != 0 {
		t.Errorf("toFiniteFloat64(0.0) = (%v, %v), want (0, true)", f, ok)
	}

	// anyToLatLonPairs: nil, non-slice, empty slice
	if got := anyToLatLonPairs(nil); got != nil {
		t.Errorf("anyToLatLonPairs(nil) = %v, want nil", got)
	}
	if got := anyToLatLonPairs("bad"); got != nil {
		t.Errorf("anyToLatLonPairs(string) = %v, want nil", got)
	}
	if got := anyToLatLonPairs([]any{}); got != nil {
		t.Errorf("anyToLatLonPairs(empty) = %v, want nil", got)
	}

	// Typed [][2]float64 filters out NaN and Inf.
	typed := [][2]float64{
		{41.54, 2.44},
		{math.NaN(), 2.44},
		{41.54, math.Inf(-1)},
		{0, 0},
	}
	gotTyped := anyToLatLonPairs(typed)
	if len(gotTyped) != 2 || gotTyped[0] != [2]float64{41.54, 2.44} || gotTyped[1] != [2]float64{0, 0} {
		t.Fatalf("anyToLatLonPairs(typed) = %v, want 2 finite pairs", gotTyped)
	}

	// Mixed []any containing []any, [2]float64, and *Obj (both lat/lon and Latitude/Longitude).
	var nilObj *Obj
	mixed := []any{
		[]any{41.51},                                 // too short -> skipped
		[]any{41.51, 2.41},                           // valid []any
		[]any{math.NaN(), 2.41},                      // non-finite -> skipped
		[2]float64{41.52, 2.42},                      // valid [2]float64
		[2]float64{41.52, math.Inf(1)},               // non-finite -> skipped
		nilObj,                                       // nil *Obj -> skipped
		O("lat", 41.53, "lon", 2.43),                 // valid *Obj lowercase
		O("Latitude", "41.54", "Longitude", "2.44"),  // valid *Obj capitalized
		O("Latitude", math.NaN(), "Longitude", 2.44), // invalid *Obj -> skipped
		"ignored-type",                               // unsupported -> skipped
	}
	gotMixed := anyToLatLonPairs(mixed)
	wantMixed := [][2]float64{
		{41.51, 2.41},
		{41.52, 2.42},
		{41.53, 2.43},
		{41.54, 2.44},
	}
	if len(gotMixed) != len(wantMixed) {
		t.Fatalf("anyToLatLonPairs(mixed) = %v, want %v", gotMixed, wantMixed)
	}
	for i := range wantMixed {
		if gotMixed[i] != wantMixed[i] {
			t.Errorf("mixed[%d] = %v, want %v", i, gotMixed[i], wantMixed[i])
		}
	}
}

func TestBuildBusRoutesJSONModeSkipsShortAndSimplifyDegenerate(t *testing.T) {
	raw := buildBusRoutesJSONMode([]busRouteEntry{
		{id: "empty", code: "L0", primary: [][2]float64{{41.5, 2.4}}},
		{id: "ok", code: "L1", primary: [][2]float64{{41.5, 2.4}, {41.51, 2.41}}},
	}, false)
	var decoded struct {
		Lines []struct {
			ID string `json:"id"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(decoded.Lines) != 1 || decoded.Lines[0].ID != "ok" {
		t.Fatalf("expected only 'ok' entry, got %+v", decoded.Lines)
	}

	// Degenerate closed loop where first == last (l2 == 0) exercises math.Hypot branch in simplifyPath.
	loop := [][2]float64{{41.50, 2.40}, {41.55, 2.45}, {41.50, 2.40}}
	simp := simplifyPath(loop, 0.001)
	if len(simp) != 3 {
		t.Fatalf("simplifyPath degenerate loop = %v, want all 3 points kept", simp)
	}
}

// Many visitors asking at once for something not built yet get one build, not
// one each: the routes of all of Catalonia take tens of megabytes to build.
func TestPrecompressedCacheBuildsOnce(t *testing.T) {
	s := newNetworkVehiclesTestServer(t, nil)
	var c precompressedCache
	var builds atomic.Int32
	body := bytes.Repeat([]byte("catalunya "), 500)
	ask := func(key string, build func() []byte) (gz bool, got []byte) {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		q := &xreq{r: req}
		res := newXres(httptest.NewRecorder(), q)
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		c.serve(s, q, res, key, time.Minute, 60, build)
		return res.h.Get("Content-Encoding") == "gzip", gunzipBytes(res.body)
	}
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			if gz, got := ask("a", func() []byte {
				builds.Add(1)
				time.Sleep(30 * time.Millisecond)
				return body
			}); !gz || !bytes.Equal(got, body) {
				t.Errorf("gzip %v, %d bytes", gz, len(got))
			}
		})
	}
	wg.Wait()
	if n := builds.Load(); n != 1 {
		t.Fatalf("built %d times", n)
	}

	// One that fails must not leave the others waiting, nor give them nothing.
	var tries atomic.Int32
	for range 10 {
		wg.Go(func() {
			defer func() { _ = recover() }()
			if _, got := ask("b", func() []byte {
				if tries.Add(1) == 1 {
					time.Sleep(20 * time.Millisecond)
					panic("no")
				}
				return body
			}); !bytes.Equal(got, body) {
				t.Errorf("%d bytes after a failed build", len(got))
			}
		})
	}
	wg.Wait()
	if n := tries.Load(); n != 2 {
		t.Fatalf("%d tries, want the failed one and one more", n)
	}
}

func TestSnapToGridStaysCloseAndKeepsALine(t *testing.T) {
	var pts [][2]float64
	for i := range 400 {
		pts = append(pts, [2]float64{41.5 + 0.0007*float64(i)*0.313, 2.1 + 0.0002*math.Sin(float64(i))})
	}
	got := snapToGrid(pts, railRouteGrid)
	if len(got) != len(pts) {
		t.Fatalf("%d points, want %d: none lands on the one before", len(got), len(pts))
	}
	for i := range pts {
		if d := distM(pts[i][0], pts[i][1], got[i][0], got[i][1]); d > 6 {
			t.Fatalf("point %d moved %.1f m", i, d)
		}
	}
	// Shorter than the grid: a line all the same.
	short := [][2]float64{{41.50001, 2.10001}, {41.50002, 2.10001}}
	if got := snapToGrid(short, railRouteGrid); len(got) != 2 || got[0] == got[1] {
		t.Fatalf("a short path became %v", got)
	}
	twice := [][2]float64{{41.5, 2.1}, {41.50001, 2.1}, {41.6, 2.1}}
	if got := snapToGrid(twice, railRouteGrid); len(got) != 2 {
		t.Fatalf("points that fall together must be one: %v", got)
	}
}

// The compressed answers are cached, so they keep no room for more.
func TestGzipBytesKeepsNoSpareRoom(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	raw := make([]byte, 700_000) // compresses to about half: a buffer grown to fit has much to spare
	for i := range raw {
		raw[i] = byte(rng.Intn(16))
	}
	gz := gzipBytes(raw)
	if spare := cap(gz) - len(gz); spare > len(gz)/8+8192 {
		t.Fatalf("%d bytes with %d to spare", len(gz), spare)
	}
}
