package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/andybalholm/brotli"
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

func TestSendPrecompressedJSONNegotiationAndFlush(t *testing.T) {
	raw := []byte(`{"success":true,"data":"` + strings.Repeat("x", 1400) + `"}`)
	gz := gzipBytes(raw)
	if len(gz) == 0 {
		t.Fatal("expected gzipBytes to compress >1024B payload")
	}
	etagRaw := weakETagBytes(raw)
	etagGz := weakETagBytes(gz)

	t.Run("qvalue_and_wildcard_negotiation", func(t *testing.T) {
		cases := []struct {
			name     string
			accept   string
			wantGzip bool
		}{
			{"br_and_gzip", "br, gzip", true},
			{"gzip_q08", "gzip;q=0.8", true},
			{"wildcard", "*", true},
			{"uppercase_gzip", "GZIP", true},
			{"gzip_outranks_identity", "gzip;q=1.0, identity;q=0.5", true},
			{"gzip_q0", "gzip;q=0", false},
			{"identity_and_gzip_q0", "identity, gzip;q=0", false},
			{"identity_outranks_gzip", "identity;q=1.0, gzip;q=0.5", false},
			{"wildcard_q0", "*;q=0", false},
			{"gzip_q0_with_wildcard", "gzip;q=0, *", false},
			{"gzip_q000", "gzip;q=0.000", false},
			{"absent_header", "", false},
		}
		for _, tc := range cases {
			for _, passRaw := range []bool{true, false} {
				rawArg := raw
				mode := "with_raw"
				if !passRaw {
					rawArg = nil
					mode = "gunzip_fallback"
				}
				t.Run(tc.name+"/"+mode, func(t *testing.T) {
					req := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
					if tc.accept != "" {
						req.Header.Set("Accept-Encoding", tc.accept)
					}
					q := &xreq{r: req, method: http.MethodGet}
					res := newXres(httptest.NewRecorder(), q)
					sendPrecompressedJSONWithETag(q, res, rawArg, gz, etagRaw, etagGz, 90)

					if res.status != http.StatusOK {
						t.Fatalf("status = %d, want 200", res.status)
					}
					if got := res.h.Get("Vary"); got != "Accept-Encoding" {
						t.Fatalf("Vary = %q, want Accept-Encoding", got)
					}
					if got := res.h.Get("Cache-Control"); got != "public, max-age=90" {
						t.Fatalf("Cache-Control = %q, want public, max-age=90", got)
					}
					if got := res.h.Get("Content-Type"); got != "application/json; charset=utf-8" {
						t.Fatalf("Content-Type = %q, want application/json; charset=utf-8", got)
					}
					if tc.wantGzip {
						if got := res.h.Get("Content-Encoding"); got != "gzip" {
							t.Fatalf("Content-Encoding = %q, want gzip", got)
						}
						if got := res.h.Get("ETag"); got != etagGz {
							t.Fatalf("ETag = %q, want %q", got, etagGz)
						}
						if !bytes.Equal(res.body, gz) {
							t.Fatal("expected precompressed gzip body")
						}
					} else {
						if got := res.h.Get("Content-Encoding"); got != "" {
							t.Fatalf("Content-Encoding = %q, want empty", got)
						}
						if got := res.h.Get("ETag"); got != etagRaw {
							t.Fatalf("ETag = %q, want %q", got, etagRaw)
						}
						if !bytes.Equal(res.body, raw) {
							t.Fatal("expected uncompressed raw JSON body")
						}
						var parsed map[string]any
						if err := json.Unmarshal(res.body, &parsed); err != nil {
							t.Fatalf("body is not valid JSON: %v", err)
						}
					}
				})
			}
		}
	})

	t.Run("conditional_if_none_match_304", func(t *testing.T) {
		// Matching etagGz with gzip accepted -> 304.
		reqGz := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
		reqGz.Header.Set("Accept-Encoding", "br, gzip")
		reqGz.Header.Set("If-None-Match", etagGz)
		qGz := &xreq{r: reqGz, method: http.MethodGet}
		resGz := newXres(httptest.NewRecorder(), qGz)
		sendPrecompressedJSONWithETag(qGz, resGz, nil, gz, etagRaw, etagGz, 90)
		if resGz.status != http.StatusNotModified {
			t.Fatalf("gzip 304 status = %d, want 304", resGz.status)
		}

		// Matching etagRaw with gzip;q=0 -> 304.
		reqRaw := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
		reqRaw.Header.Set("Accept-Encoding", "gzip;q=0")
		reqRaw.Header.Set("If-None-Match", etagRaw)
		qRaw := &xreq{r: reqRaw, method: http.MethodGet}
		resRaw := newXres(httptest.NewRecorder(), qRaw)
		sendPrecompressedJSONWithETag(qRaw, resRaw, nil, gz, etagRaw, etagGz, 90)
		if resRaw.status != http.StatusNotModified {
			t.Fatalf("raw 304 status = %d, want 304", resRaw.status)
		}

		// Stale etagGz with gzip;q=0 -> 200 with etagRaw and raw JSON.
		reqMismatch := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
		reqMismatch.Header.Set("Accept-Encoding", "gzip;q=0")
		reqMismatch.Header.Set("If-None-Match", etagGz)
		qMismatch := &xreq{r: reqMismatch, method: http.MethodGet}
		resMismatch := newXres(httptest.NewRecorder(), qMismatch)
		sendPrecompressedJSONWithETag(qMismatch, resMismatch, nil, gz, etagRaw, etagGz, 90)
		if resMismatch.status != http.StatusOK {
			t.Fatalf("mismatched ETag status = %d, want 200", resMismatch.status)
		}
		if got := resMismatch.h.Get("ETag"); got != etagRaw {
			t.Fatalf("ETag = %q, want %q", got, etagRaw)
		}
		if !bytes.Equal(resMismatch.body, raw) {
			t.Fatal("expected raw JSON body on ETag mismatch")
		}
	})

	t.Run("request_to_flush_brotli_and_gzip", func(t *testing.T) {
		// br, gzip;q=0 -> no precompressed gzip; res.flush() compresses with Brotli.
		recBr := httptest.NewRecorder()
		reqBr := httptest.NewRequest(http.MethodGet, "/api/network/rail-routes", nil)
		reqBr.Header.Set("Accept-Encoding", "br, gzip;q=0")
		qBr := &xreq{r: reqBr, method: http.MethodGet}
		resBr := newXres(recBr, qBr)
		resBr.compress = true
		sendPrecompressedJSONWithETag(qBr, resBr, nil, gz, etagRaw, etagGz, 60)
		if err := resBr.flush(); err != nil {
			t.Fatalf("flush(br, gzip;q=0): %v", err)
		}
		if recBr.Code != http.StatusOK {
			t.Fatalf("br status = %d, want 200", recBr.Code)
		}
		if got := recBr.Header().Get("Content-Encoding"); got != "br" {
			t.Fatalf("Content-Encoding = %q, want br", got)
		}
		if got := recBr.Header().Get("ETag"); got != etagRaw {
			t.Fatalf("ETag = %q, want %q", got, etagRaw)
		}
		if got := recBr.Header().Get("Vary"); got != "Accept-Encoding" {
			t.Fatalf("Vary = %q, want Accept-Encoding", got)
		}
		decompressed, err := io.ReadAll(brotli.NewReader(bytes.NewReader(recBr.Body.Bytes())))
		if err != nil {
			t.Fatalf("brotli decompress: %v", err)
		}
		if !bytes.Equal(decompressed, raw) {
			t.Fatal("brotli-decompressed payload mismatch")
		}

		// br, gzip -> precompressed gzip bytes served directly without recompression.
		recGz := httptest.NewRecorder()
		reqGz := httptest.NewRequest(http.MethodGet, "/api/network/rail-routes", nil)
		reqGz.Header.Set("Accept-Encoding", "br, gzip")
		qGz := &xreq{r: reqGz, method: http.MethodGet}
		resGz := newXres(recGz, qGz)
		resGz.compress = true
		sendPrecompressedJSONWithETag(qGz, resGz, nil, gz, etagRaw, etagGz, 60)
		if err := resGz.flush(); err != nil {
			t.Fatalf("flush(br, gzip): %v", err)
		}
		if recGz.Code != http.StatusOK {
			t.Fatalf("gzip status = %d, want 200", recGz.Code)
		}
		if got := recGz.Header().Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("Content-Encoding = %q, want gzip", got)
		}
		if got := recGz.Header().Get("ETag"); got != etagGz {
			t.Fatalf("ETag = %q, want %q", got, etagGz)
		}
		if !bytes.Equal(recGz.Body.Bytes(), gz) {
			t.Fatal("expected exact precompressed gzip bytes after flush")
		}

		// gzip;q=0 and identity;q=1.0, gzip;q=0.5 -> uncompressed JSON after flush.
		for _, accept := range []string{"gzip;q=0", "identity, gzip;q=0", "identity;q=1.0, gzip;q=0.5", "*;q=0"} {
			recPlain := httptest.NewRecorder()
			reqPlain := httptest.NewRequest(http.MethodGet, "/api/network/vehicles", nil)
			reqPlain.Header.Set("Accept-Encoding", accept)
			qPlain := &xreq{r: reqPlain, method: http.MethodGet}
			resPlain := newXres(recPlain, qPlain)
			resPlain.compress = true
			sendPrecompressedJSONWithETag(qPlain, resPlain, nil, gz, etagRaw, etagGz, 60)
			if err := resPlain.flush(); err != nil {
				t.Fatalf("flush(%q): %v", accept, err)
			}
			if recPlain.Code != http.StatusOK {
				t.Fatalf("%q status = %d, want 200", accept, recPlain.Code)
			}
			if got := recPlain.Header().Get("Content-Encoding"); got != "" {
				t.Fatalf("%q Content-Encoding = %q, want empty", accept, got)
			}
			if got := recPlain.Header().Get("ETag"); got != etagRaw {
				t.Fatalf("%q ETag = %q, want %q", accept, got, etagRaw)
			}
			if !bytes.Equal(recPlain.Body.Bytes(), raw) {
				t.Fatalf("%q body mismatch after flush", accept)
			}
		}
	})
}

func TestGunzipBytesInvalidAndTruncated(t *testing.T) {
	if got := gunzipBytes([]byte("not-gzip")); got != nil {
		t.Fatalf("gunzipBytes(invalid) = %v, want nil", got)
	}
	raw := []byte(strings.Repeat("hello world ", 200))
	gz := gzipBytes(raw)
	if len(gz) < 16 {
		t.Fatalf("unexpectedly short gz len %d", len(gz))
	}
	// Truncated gzip stream should return nil on ReadFrom error.
	if got := gunzipBytes(gz[:len(gz)-10]); got != nil {
		t.Fatalf("gunzipBytes(truncated) = %v, want nil", got)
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
