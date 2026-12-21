package main

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
)

func newTestXreq(method, target string, headers map[string]string) *xreq {
	req := httptest.NewRequest(method, "http://example.test/", nil)
	req.RequestURI = target
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	pathname, rawQuery, _ := splitTarget(target)
	return &xreq{
		r:        req,
		method:   method,
		url:      target,
		pathname: pathname,
		query:    parseQuery(rawQuery),
		params:   O(),
	}
}

func TestExpressMimeLookupAndCharset(t *testing.T) {
	cases := []struct {
		path        string
		wantMime    string
		wantCharset string
	}{
		{"index.html", "text/html", "UTF-8"},
		{"/assets/APP.CSS", "text/css", "UTF-8"},
		{"bundle.mjs", "application/javascript", "UTF-8"},
		{"data.json", "application/json", "UTF-8"},
		{"manifest.webmanifest", "application/manifest+json", ""},
		{`C:\static\logo.SVG`, "image/svg+xml", ""},
		{"photo.png", "image/png", ""},
		{"font.woff2", "application/font-woff2", ""},
		{"archive.unknownext", "application/octet-stream", ""},
		{"noext", "application/octet-stream", ""},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			gotMime := mimeLookup(tc.path)
			if gotMime != tc.wantMime {
				t.Fatalf("mimeLookup(%q) = %q, want %q", tc.path, gotMime, tc.wantMime)
			}
			gotCS := mimeCharset(gotMime)
			if gotCS != tc.wantCharset {
				t.Fatalf("mimeCharset(%q) = %q, want %q", gotMime, gotCS, tc.wantCharset)
			}
		})
	}
}

func TestExpressStatErrorAndStatETag(t *testing.T) {
	if got := statError(fs.ErrNotExist); got.status != 404 {
		t.Fatalf("statError(ErrNotExist) status = %d, want 404", got.status)
	}
	if got := statError(syscall.ENOTDIR); got.status != 404 {
		t.Fatalf("statError(ENOTDIR) status = %d, want 404", got.status)
	}
	if got := statError(syscall.ENAMETOOLONG); got.status != 404 {
		t.Fatalf("statError(ENAMETOOLONG) status = %d, want 404", got.status)
	}
	if got := statError(errors.New("io failure")); got.status != 500 {
		t.Fatalf("statError(generic) status = %d, want 500", got.status)
	}

	dir := t.TempDir()
	fpath := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(fpath, []byte("hello world!"), 0o600); err != nil {
		t.Fatal(err)
	}
	mtime := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	if err := os.Chtimes(fpath, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(fpath)
	if err != nil {
		t.Fatal(err)
	}
	etag := statETag(fi)
	if !strings.HasPrefix(etag, `W/"c-`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("statETag = %q, want weak hex size-mtime ETag", etag)
	}
}

func TestExpressCopyFileRegion(t *testing.T) {
	dir := t.TempDir()
	fpath := filepath.Join(dir, "bytes.bin")
	if err := os.WriteFile(fpath, []byte("0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}

	var full bytes.Buffer
	if err := copyFileRegion(&full, &fileBody{path: fpath, off: 0, n: 16}); err != nil {
		t.Fatalf("copyFileRegion full failed: %v", err)
	}
	if full.String() != "0123456789abcdef" {
		t.Fatalf("full = %q", full.String())
	}

	var slice bytes.Buffer
	if err := copyFileRegion(&slice, &fileBody{path: fpath, off: 4, n: 6}); err != nil {
		t.Fatalf("copyFileRegion slice failed: %v", err)
	}
	if slice.String() != "456789" {
		t.Fatalf("slice = %q, want 456789", slice.String())
	}

	if err := copyFileRegion(&bytes.Buffer{}, &fileBody{path: filepath.Join(dir, "missing.bin"), off: 0, n: 1}); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestExpressSendPipeStaticServingAndGuards(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hello static"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sub", "index.html"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "index.html"), []byte("<h1>Docs</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", ".secret"), []byte("hidden"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("malformed_escape_and_nul_return_400", func(t *testing.T) {
		for _, raw := range []string{"/%ZZ", "/hello%00.txt"} {
			res := newXres(httptest.NewRecorder(), newTestXreq("GET", raw, nil))
			r := res.sendPipe(raw, sendOptions{root: root})
			if r.err == nil || r.err.status != 400 {
				t.Fatalf("sendPipe(%q) err = %+v, want 400", raw, r.err)
			}
		}
	})

	t.Run("traversal_returns_403_with_and_without_root", func(t *testing.T) {
		res1 := newXres(httptest.NewRecorder(), newTestXreq("GET", "/../etc/passwd", nil))
		if r := res1.sendPipe("/../etc/passwd", sendOptions{root: root}); r.err == nil || r.err.status != 403 {
			t.Fatalf("rooted traversal err = %+v, want 403", r.err)
		}
		res2 := newXres(httptest.NewRecorder(), newTestXreq("GET", "/tmp/../etc/passwd", nil))
		if r := res2.sendPipe("/tmp/../etc/passwd", sendOptions{}); r.err == nil || r.err.status != 403 {
			t.Fatalf("rootless traversal err = %+v, want 403", r.err)
		}
	})

	t.Run("hidden_nested_file_returns_404", func(t *testing.T) {
		res := newXres(httptest.NewRecorder(), newTestXreq("GET", "/docs/.secret", nil))
		if r := res.sendPipe("/docs/.secret", sendOptions{root: root}); r.err == nil || r.err.status != 404 {
			t.Fatalf("hidden file err = %+v, want 404", r.err)
		}
	})

	t.Run("serves_regular_file_with_headers_and_onHeaders", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "/hello.txt", nil))
		hookCalled := false
		r := res.sendPipe("/hello.txt", sendOptions{
			root:     root,
			maxAgeMs: 60_000,
			onHeaders: func(res *xres, p string) {
				hookCalled = true
				res.h.Set("X-Served-By", filepath.Base(p))
			},
		})
		if r.err != nil || !r.file {
			t.Fatalf("sendPipe result = %+v, want file=true err=nil", r)
		}
		if !hookCalled || res.h.Get("X-Served-By") != "hello.txt" {
			t.Fatalf("onHeaders hook not applied: called=%v header=%q", hookCalled, res.h.Get("X-Served-By"))
		}
		if err := res.flush(); err != nil {
			t.Fatalf("flush error: %v", err)
		}
		if rec.Code != 200 || rec.Body.String() != "hello static" {
			t.Fatalf("got status=%d body=%q", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=60" {
			t.Fatalf("Cache-Control = %q, want public, max-age=60", got)
		}
		if got := rec.Header().Get("Accept-Ranges"); got != "bytes" {
			t.Fatalf("Accept-Ranges = %q, want bytes", got)
		}
		if got := rec.Header().Get("Content-Type"); got != "text/plain; charset=UTF-8" {
			t.Fatalf("Content-Type = %q, want text/plain; charset=UTF-8", got)
		}
		if rec.Header().Get("ETag") == "" || rec.Header().Get("Last-Modified") == "" {
			t.Fatalf("expected ETag and Last-Modified headers")
		}
	})

	t.Run("serves_rootless_absolute_file", func(t *testing.T) {
		absPath := filepath.Join(root, "hello.txt")
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "/download", nil))
		r := res.sendPipe(absPath, sendOptions{})
		if r.err != nil || !r.file {
			t.Fatalf("rootless sendPipe = %+v, want file=true", r)
		}
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 200 || rec.Body.String() != "hello static" {
			t.Fatalf("rootless response: code=%d body=%q", rec.Code, rec.Body.String())
		}
	})

	t.Run("trailing_slash_serves_index_or_404_when_missing_or_dir", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "/docs/", nil))
		r := res.sendPipe("/docs/", sendOptions{root: root})
		if r.err != nil || !r.file {
			t.Fatalf("/docs/ sendPipe = %+v, want file=true", r)
		}
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		if rec.Body.String() != "<h1>Docs</h1>" {
			t.Fatalf("index body = %q", rec.Body.String())
		}

		// index.html is a directory -> 404
		resDirIdx := newXres(httptest.NewRecorder(), newTestXreq("GET", "/sub/", nil))
		if r := resDirIdx.sendPipe("/sub/", sendOptions{root: root}); r.err == nil || r.err.status != 404 {
			t.Fatalf("dir index.html err = %+v, want 404", r.err)
		}

		// missing index.html -> 404
		resMissing := newXres(httptest.NewRecorder(), newTestXreq("GET", "/missing/", nil))
		if r := resMissing.sendPipe("/missing/", sendOptions{root: root}); r.err == nil || r.err.status != 404 {
			t.Fatalf("missing dir err = %+v, want 404", r.err)
		}
	})

	t.Run("bare_directory_triggers_redirect_or_dir_flag", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "/docs", nil))
		r := res.sendPipe("/docs", sendOptions{root: root, directory: directoryRedirect})
		if r.err != nil || !r.dir {
			t.Fatalf("bare dir with redirect = %+v, want dir=true err=nil", r)
		}
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 301 || rec.Header().Get("Location") != "/docs/" {
			t.Fatalf("redirect code=%d location=%q", rec.Code, rec.Header().Get("Location"))
		}

		resNoDir := newXres(httptest.NewRecorder(), newTestXreq("GET", "/docs", nil))
		r2 := resNoDir.sendPipe("/docs", sendOptions{root: root})
		if r2.err != nil || !r2.dir {
			t.Fatalf("bare dir without callback = %+v, want dir=true err=nil", r2)
		}
	})

	t.Run("missing_regular_file_returns_404", func(t *testing.T) {
		res := newXres(httptest.NewRecorder(), newTestXreq("GET", "/nope.txt", nil))
		if r := res.sendPipe("/nope.txt", sendOptions{root: root}); r.err == nil || r.err.status != 404 {
			t.Fatalf("missing file err = %+v, want 404", r.err)
		}
	})
}

func TestExpressParseTokenListAndHTTPDate(t *testing.T) {
	toks := parseTokenList(`  "a" , , W/"b",  "c"  `)
	want := []string{`"a"`, `W/"b"`, `"c"`}
	if len(toks) != len(want) {
		t.Fatalf("parseTokenList = %#v, want %#v", toks, want)
	}
	for i := range want {
		if toks[i] != want[i] {
			t.Fatalf("toks[%d] = %q, want %q", i, toks[i], want[i])
		}
	}
	if len(parseTokenList("   , , ")) != 0 {
		t.Fatalf("expected empty list for blank tokens")
	}

	if !math.IsNaN(parseHTTPDate("")) {
		t.Fatal("expected NaN for empty date")
	}
	if !math.IsNaN(parseHTTPDate("not-a-date")) {
		t.Fatal("expected NaN for invalid date")
	}
	ref := time.Date(2026, 12, 17, 12, 30, 0, 0, time.UTC)
	wantMs := float64(ref.UnixMilli())
	for _, s := range []string{
		ref.Format(http.TimeFormat),
		ref.Format(time.RFC850),
		ref.Format(time.ANSIC),
		ref.Format(time.RFC3339),
	} {
		if got := parseHTTPDate(s); got != wantMs {
			t.Fatalf("parseHTTPDate(%q) = %v, want %v", s, got, wantMs)
		}
	}
}

func TestExpressParseRange(t *testing.T) {
	cases := []struct {
		name     string
		size     int64
		header   string
		wantCode int
		want     [][2]int64
	}{
		{"malformed_no_equals", 10, "bytes 0-5", -2, nil},
		{"single_range", 10, "bytes=0-4", 0, [][2]int64{{0, 4}}},
		{"open_ended", 10, "bytes=6-", 0, [][2]int64{{6, 9}}},
		{"suffix", 10, "bytes=-3", 0, [][2]int64{{7, 9}}},
		{"clamped_end", 10, "bytes=5-999", 0, [][2]int64{{5, 9}}},
		{"combine_overlapping_preserving_first_index", 10, "bytes=5-8,0-5", 0, [][2]int64{{0, 8}}},
		{"combine_adjacent", 10, "bytes=0-2,3-5", 0, [][2]int64{{0, 5}}},
		{"disjoint_keeps_original_order", 10, "bytes=6-8,0-2", 0, [][2]int64{{6, 8}, {0, 2}}},
		{"unsatisfiable_past_end", 10, "bytes=10-15", -1, nil},
		{"unsatisfiable_inverted", 10, "bytes=8-3", -1, nil},
		{"unsatisfiable_nan", 10, "bytes=abc-def", -1, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, code := parseRange(tc.size, tc.header)
			if code != tc.wantCode {
				t.Fatalf("parseRange(%d, %q) code = %d, want %d", tc.size, tc.header, code, tc.wantCode)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("parseRange(%d, %q) = %v, want %v", tc.size, tc.header, got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("range[%d] = %v, want %v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestExpressFreshCheckPreconditionAndRangeFresh(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	lm := t0.Format(http.TimeFormat)
	older := t0.Add(-time.Minute).Format(http.TimeFormat)
	newer := t0.Add(time.Minute).Format(http.TimeFormat)

	// freshCheck branches
	if freshCheck(newTestXreq("GET", "/", nil), `"e1"`, lm) {
		t.Fatal("expected false without conditional headers")
	}
	if freshCheck(newTestXreq("GET", "/", map[string]string{"If-None-Match": `"e1"`, "Cache-Control": "no-cache"}), `"e1"`, lm) {
		t.Fatal("expected false when Cache-Control has no-cache")
	}
	if !freshCheck(newTestXreq("GET", "/", map[string]string{"If-None-Match": "*"}), "", "") {
		t.Fatal("expected true for If-None-Match: *")
	}
	if freshCheck(newTestXreq("GET", "/", map[string]string{"If-None-Match": `"e1"`}), "", lm) {
		t.Fatal("expected false when response ETag is empty")
	}
	if !freshCheck(newTestXreq("GET", "/", map[string]string{"If-None-Match": `"other", W/"e1"`}), `"e1"`, lm) {
		t.Fatal("expected true for weak/strong ETag match")
	}
	if freshCheck(newTestXreq("GET", "/", map[string]string{"If-None-Match": `"other"`}), `"e1"`, lm) {
		t.Fatal("expected false for ETag mismatch")
	}
	if !freshCheck(newTestXreq("GET", "/", map[string]string{"If-Modified-Since": newer}), `"e1"`, lm) {
		t.Fatal("expected true when Last-Modified <= If-Modified-Since")
	}
	if freshCheck(newTestXreq("GET", "/", map[string]string{"If-Modified-Since": older}), `"e1"`, lm) {
		t.Fatal("expected false when Last-Modified > If-Modified-Since")
	}

	// preconditionFailure branches
	mkRes := func(headers map[string]string, etag, lastMod string) *xres {
		res := newXres(httptest.NewRecorder(), newTestXreq("GET", "/", headers))
		if etag != "" {
			res.h.Set("ETag", etag)
		}
		if lastMod != "" {
			res.h.Set("Last-Modified", lastMod)
		}
		return res
	}
	if !mkRes(map[string]string{"If-Match": `"e1"`}, "", lm).preconditionFailure() {
		t.Fatal("If-Match with missing ETag must fail precondition")
	}
	if mkRes(map[string]string{"If-Match": "*"}, `"e1"`, lm).preconditionFailure() {
		t.Fatal("If-Match: * with ETag must pass")
	}
	if mkRes(map[string]string{"If-Match": `W/"e1"`}, `"e1"`, lm).preconditionFailure() {
		t.Fatal("If-Match weak match must pass")
	}
	if !mkRes(map[string]string{"If-Match": `"other"`}, `"e1"`, lm).preconditionFailure() {
		t.Fatal("If-Match mismatch must fail precondition")
	}
	if !mkRes(map[string]string{"If-Unmodified-Since": older}, `"e1"`, lm).preconditionFailure() {
		t.Fatal("If-Unmodified-Since older than Last-Modified must fail")
	}
	if !mkRes(map[string]string{"If-Unmodified-Since": newer}, `"e1"`, "").preconditionFailure() {
		t.Fatal("If-Unmodified-Since with missing Last-Modified must fail")
	}
	if mkRes(map[string]string{"If-Unmodified-Since": newer}, `"e1"`, lm).preconditionFailure() {
		t.Fatal("If-Unmodified-Since newer than Last-Modified must pass")
	}
	if mkRes(map[string]string{"If-Unmodified-Since": "invalid-date"}, `"e1"`, lm).preconditionFailure() {
		t.Fatal("invalid If-Unmodified-Since must be ignored")
	}

	// rangeFresh branches
	if !mkRes(nil, `"e1"`, lm).rangeFresh() {
		t.Fatal("empty If-Range must be fresh")
	}
	if !mkRes(map[string]string{"If-Range": `W/"e1"`}, `W/"e1"`, lm).rangeFresh() {
		t.Fatal("matching ETag If-Range must be fresh")
	}
	if mkRes(map[string]string{"If-Range": `"other"`}, `W/"e1"`, lm).rangeFresh() {
		t.Fatal("mismatching ETag If-Range must be stale")
	}
	if !mkRes(map[string]string{"If-Range": newer}, `W/"e1"`, lm).rangeFresh() {
		t.Fatal("newer date If-Range must be fresh")
	}
	if mkRes(map[string]string{"If-Range": older}, `W/"e1"`, lm).rangeFresh() {
		t.Fatal("older date If-Range must be stale")
	}
}

func TestExpressSendStatConditionalsRangesAndHead(t *testing.T) {
	dir := t.TempDir()
	fpath := filepath.Join(dir, "payload.txt")
	content := "0123456789ABCDEF"
	if err := os.WriteFile(fpath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	mtime := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(fpath, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(fpath)
	if err != nil {
		t.Fatal(err)
	}
	etag := statETag(fi)

	t.Run("412_precondition_failed", func(t *testing.T) {
		res := newXres(httptest.NewRecorder(), newTestXreq("GET", "/payload.txt", map[string]string{
			"If-Match": `"wrong-etag"`,
		}))
		r := res.sendStat(fpath, fi, sendOptions{})
		if r.err == nil || r.err.status != 412 {
			t.Fatalf("got err=%+v, want 412", r.err)
		}
	})

	t.Run("304_not_modified_strips_entity_headers", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "/payload.txt", map[string]string{
			"If-None-Match": etag,
		}))
		r := res.sendStat(fpath, fi, sendOptions{})
		if r.err != nil || !r.file {
			t.Fatalf("got %+v, want file=true err=nil", r)
		}
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 304 || rec.Body.Len() != 0 {
			t.Fatalf("got code=%d bodyLen=%d, want 304 empty", rec.Code, rec.Body.Len())
		}
		if rec.Header().Get("Content-Type") != "" || rec.Header().Get("Content-Length") != "" {
			t.Fatalf("304 should strip Content-Type and Content-Length: %v", rec.Header())
		}
	})

	t.Run("206_partial_content", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "/payload.txt", map[string]string{
			"Range":    "bytes=4-9",
			"If-Range": etag,
		}))
		r := res.sendStat(fpath, fi, sendOptions{})
		if r.err != nil {
			t.Fatalf("unexpected err: %+v", r.err)
		}
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 206 || rec.Body.String() != "456789" {
			t.Fatalf("got code=%d body=%q, want 206 '456789'", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Range"); got != "bytes 4-9/16" {
			t.Fatalf("Content-Range = %q, want bytes 4-9/16", got)
		}
		if got := rec.Header().Get("Content-Length"); got != "6" {
			t.Fatalf("Content-Length = %q, want 6", got)
		}
	})

	t.Run("stale_if_range_falls_back_to_200", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "/payload.txt", map[string]string{
			"Range":    "bytes=4-9",
			"If-Range": `"stale-etag"`,
		}))
		r := res.sendStat(fpath, fi, sendOptions{})
		if r.err != nil {
			t.Fatalf("unexpected err: %+v", r.err)
		}
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 200 || rec.Body.String() != content {
			t.Fatalf("got code=%d body=%q, want full 200", rec.Code, rec.Body.String())
		}
	})

	t.Run("416_range_not_satisfiable", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "/payload.txt", map[string]string{
			"Range": "bytes=100-200",
		}))
		r := res.sendStat(fpath, fi, sendOptions{})
		if r.err == nil || r.err.status != 416 {
			t.Fatalf("got err=%+v, want 416", r.err)
		}
		if got := res.h.Get("Content-Range"); got != "bytes */16" {
			t.Fatalf("Content-Range = %q, want bytes */16", got)
		}
	})

	t.Run("head_sets_content_length_without_body", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("HEAD", "/payload.txt", nil))
		r := res.sendStat(fpath, fi, sendOptions{})
		if r.err != nil || res.file != nil {
			t.Fatalf("HEAD should not attach fileBody: r=%+v file=%+v", r, res.file)
		}
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 200 || rec.Header().Get("Content-Length") != "16" || rec.Body.Len() != 0 {
			t.Fatalf("HEAD response: code=%d cl=%q bodyLen=%d", rec.Code, rec.Header().Get("Content-Length"), rec.Body.Len())
		}
	})
}

func TestExpressDirectoryRedirectAndXSSGuards(t *testing.T) {
	t.Run("splitTarget", func(t *testing.T) {
		cases := []struct {
			in       string
			wantPath string
			wantQ    string
			wantHasQ bool
		}{
			{"/dir/file", "/dir/file", "", false},
			{"/dir?a=1&b=2#frag", "/dir", "a=1&b=2", true},
			{"http://evil.example/dir?x=1#top", "/dir", "x=1", true},
			{"https://evil.example", "/", "", false},
		}
		for _, tc := range cases {
			p, q, hasQ := splitTarget(tc.in)
			if p != tc.wantPath || q != tc.wantQ || hasQ != tc.wantHasQ {
				t.Fatalf("splitTarget(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.in, p, q, hasQ, tc.wantPath, tc.wantQ, tc.wantHasQ)
			}
		}
	})

	t.Run("collapseLeadingSlashes", func(t *testing.T) {
		if got := collapseLeadingSlashes("//evil.example/dir/"); got != "/evil.example/dir/" {
			t.Fatalf("got %q", got)
		}
		if got := collapseLeadingSlashes("///a/b/"); got != "/a/b/" {
			t.Fatalf("got %q", got)
		}
		if got := collapseLeadingSlashes("/single/"); got != "/single/" {
			t.Fatalf("got %q", got)
		}
		if got := collapseLeadingSlashes("relative/"); got != "relative/" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("isHex_encodeURL_escapeHTML", func(t *testing.T) {
		for _, c := range []byte{'0', '9', 'a', 'f', 'A', 'F'} {
			if !isHex(c) {
				t.Fatalf("isHex(%q) = false, want true", c)
			}
		}
		for _, c := range []byte{'g', 'G', '/', ' ', '%'} {
			if isHex(c) {
				t.Fatalf("isHex(%q) = true, want false", c)
			}
		}

		encoded := encodeURL(`/dir/%20ok/%ZZ/<script>"' %`)
		wantEncoded := `/dir/%20ok/%25ZZ/%3Cscript%3E%22'%20%25`
		if encoded != wantEncoded {
			t.Fatalf("encodeURL = %q, want %q", encoded, wantEncoded)
		}

		escaped := escapeHTML(`a&b<c>d"e'f`)
		if escaped != `a&amp;b&lt;c&gt;d&quot;e&#39;f` {
			t.Fatalf("escapeHTML = %q", escaped)
		}
	})

	t.Run("directoryRedirect_blocks_protocol_relative_open_redirect_and_escapes_html", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", `//evil.example/dir?q=<script>"'&x=1`, nil))
		directoryRedirect(res)
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 301 {
			t.Fatalf("status = %d, want 301", rec.Code)
		}
		loc := rec.Header().Get("Location")
		if !strings.HasPrefix(loc, "/evil.example/dir/?") || strings.HasPrefix(loc, "//") {
			t.Fatalf("Location must be collapsed relative path, got %q", loc)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'none'" {
			t.Fatalf("CSP = %q, want default-src 'none'", got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
		}
		body := rec.Body.String()
		if strings.Contains(body, "<script>") || strings.Contains(body, "//evil.example") {
			t.Fatalf("redirect body leaked unescaped HTML or protocol-relative URL: %q", body)
		}
		if !strings.Contains(body, "&amp;x=1") || !strings.Contains(body, "&#39;") {
			t.Fatalf("redirect body did not HTML-escape query characters: %q", body)
		}
	})

	t.Run("directoryRedirect_strips_absolute_origin", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "https://evil.example/sub", nil))
		directoryRedirect(res)
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		if got := rec.Header().Get("Location"); got != "/sub/" {
			t.Fatalf("Location = %q, want /sub/", got)
		}
	})
}

func TestExpressCORSAndVary(t *testing.T) {
	t.Run("parseVaryList_and_vary_wildcard", func(t *testing.T) {
		got := parseVaryList("Origin,  Accept-Encoding,  User-Agent")
		want := []string{"Origin", "Accept-Encoding", "User-Agent"}
		if len(got) != len(want) {
			t.Fatalf("parseVaryList = %#v, want %#v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got[%d] = %q, want %q", i, got[i], want[i])
			}
		}

		res := newXres(httptest.NewRecorder(), newTestXreq("GET", "/", nil))
		res.vary("Accept-Encoding")
		res.vary("accept-encoding, Origin")
		if got := res.h.Get("Vary"); got != "Accept-Encoding, Origin" {
			t.Fatalf("Vary = %q, want 'Accept-Encoding, Origin'", got)
		}
		res.vary("*")
		if got := res.h.Get("Vary"); got != "*" {
			t.Fatalf("Vary after '*' = %q, want '*'", got)
		}
		res.vary("User-Agent")
		if got := res.h.Get("Vary"); got != "*" {
			t.Fatalf("Vary should remain '*' once set, got %q", got)
		}
	})

	t.Run("cors_non_options_passthrough", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "/api/lines", nil))
		if res.cors() {
			t.Fatal("cors() returned true for GET")
		}
		if res.ended {
			t.Fatal("cors() should not end response on GET")
		}
		if got := res.h.Get("Access-Control-Allow-Origin"); got != "*" {
			t.Fatalf("ACAO = %q, want '*'", got)
		}
	})

	t.Run("cors_options_preflight_204_and_header_echo", func(t *testing.T) {
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("options", "/api/lines", map[string]string{
			"Access-Control-Request-Headers": "X-Custom-Token, Content-Type",
		}))
		if !res.cors() {
			t.Fatal("cors() returned false for OPTIONS")
		}
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 204 {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Fatalf("ACAO = %q, want '*'", got)
		}
		if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET,HEAD,OPTIONS" {
			t.Fatalf("ACAM = %q, want GET,HEAD,OPTIONS", got)
		}
		if got := rec.Header().Get("Access-Control-Allow-Headers"); got != "X-Custom-Token, Content-Type" {
			t.Fatalf("ACAH = %q, want echoed headers", got)
		}
		if got := rec.Header().Get("Vary"); got != "Access-Control-Request-Headers" {
			t.Fatalf("Vary = %q, want Access-Control-Request-Headers", got)
		}
		if got := rec.Header().Get("Content-Length"); got != "0" {
			t.Fatalf("Content-Length = %q, want 0", got)
		}
	})
}

func TestExpressNegotiateEncodingCompressionAndFlush(t *testing.T) {
	t.Run("negotiateEncoding", func(t *testing.T) {
		cases := []struct {
			accept string
			want   string
		}{
			{"gzip, deflate, br", "br"},
			{"gzip, deflate", "gzip"},
			{"deflate", "deflate"},
			{"gzip;q=1.0, br;q=0.5", "gzip"},
			{"deflate;q=0.9, br;q=0.2, gzip;q=0.1", "deflate"},
			{"br;q=0, gzip;q=0.8", "gzip"},
			{"br;q=0, *", "gzip"},
			{"*", "br"},
			{"*;q=0", ""},
			{"zstd", "identity"},
			{"identity;q=0.5, deflate;q=0.5", "identity"},
			{"br;q, gzip;q=0.7", "gzip"},
			{"", "identity"},
		}
		for _, tc := range cases {
			if got := negotiateEncoding(tc.accept); got != tc.want {
				t.Fatalf("negotiateEncoding(%q) = %q, want %q", tc.accept, got, tc.want)
			}
		}
	})

	t.Run("negotiateEncodingFor_precompressed_gzip", func(t *testing.T) {
		available := []string{"gzip", "identity"}
		preferred := []string{"gzip"}
		cases := []struct {
			accept string
			want   string
		}{
			{"br, gzip", "gzip"},
			{"gzip;q=0.8", "gzip"},
			{"*", "gzip"},
			{"GZIP", "gzip"},
			{"gzip;q=1.0, identity;q=0.5", "gzip"},
			{"gzip;q=0", "identity"},
			{"identity, gzip;q=0", "identity"},
			{"identity;q=1.0, gzip;q=0.5", "identity"},
			{"br, gzip;q=0", "identity"},
			{"gzip;q=0, *", "identity"},
			{"gzip;q=0.000", "identity"},
			{"gzip;q", "identity"},
			{"*;q=0", ""},
			{"", "identity"},
		}
		for _, tc := range cases {
			if got := negotiateEncodingFor(tc.accept, available, preferred); got != tc.want {
				t.Fatalf("negotiateEncodingFor(%q, gzip/identity) = %q, want %q", tc.accept, got, tc.want)
			}
		}
	})

	largeBody := bytes.Repeat([]byte("arribo-compressible-payload-"), 64) // > 1024 bytes

	t.Run("compressionMethod_guards", func(t *testing.T) {
		// Non-compressible Content-Type
		r1 := newXres(httptest.NewRecorder(), newTestXreq("GET", "/", map[string]string{"Accept-Encoding": "br"}))
		r1.h.Set("Content-Type", "image/png")
		if got := r1.compressionMethod(); got != "" {
			t.Fatalf("image/png compressed with %q", got)
		}

		// Cache-Control: no-transform
		r2 := newXres(httptest.NewRecorder(), newTestXreq("GET", "/", map[string]string{"Accept-Encoding": "br"}))
		r2.h.Set("Content-Type", "application/json")
		r2.h.Set("Cache-Control", "public, no-transform")
		if got := r2.compressionMethod(); got != "" {
			t.Fatalf("no-transform compressed with %q", got)
		}

		// Below 1024-byte threshold via Content-Length
		r3 := newXres(httptest.NewRecorder(), newTestXreq("GET", "/", map[string]string{"Accept-Encoding": "gzip"}))
		r3.h.Set("Content-Type", "application/json")
		r3.h.Set("Content-Length", "512")
		if got := r3.compressionMethod(); got != "" {
			t.Fatalf("small Content-Length compressed with %q", got)
		}
		if r3.h.Get("Vary") != "Accept-Encoding" {
			t.Fatalf("expected Vary: Accept-Encoding even below threshold")
		}

		// Below 1024-byte threshold via endLen
		r4 := newXres(httptest.NewRecorder(), newTestXreq("GET", "/", map[string]string{"Accept-Encoding": "gzip"}))
		r4.compress = true
		r4.h.Set("Content-Type", "text/plain")
		r4.end([]byte("short"))
		if got := r4.compressionMethod(); got != "" {
			t.Fatalf("small endLen compressed with %q", got)
		}

		// Already encoded
		r5 := newXres(httptest.NewRecorder(), newTestXreq("GET", "/", map[string]string{"Accept-Encoding": "br"}))
		r5.h.Set("Content-Type", "application/json")
		r5.h.Set("Content-Encoding", "gzip")
		if got := r5.compressionMethod(); got != "" {
			t.Fatalf("already-encoded compressed with %q", got)
		}

		// HEAD bypass
		r6 := newXres(httptest.NewRecorder(), newTestXreq("HEAD", "/", map[string]string{"Accept-Encoding": "br"}))
		r6.h.Set("Content-Type", "application/json")
		r6.h.Set("Content-Length", "4096")
		if got := r6.compressionMethod(); got != "" {
			t.Fatalf("HEAD compressed with %q", got)
		}

		// Empty Accept-Encoding -> identity -> no compression
		r7 := newXres(httptest.NewRecorder(), newTestXreq("GET", "/", nil))
		r7.h.Set("Content-Type", "application/json")
		r7.h.Set("Content-Length", "4096")
		if got := r7.compressionMethod(); got != "" {
			t.Fatalf("empty Accept-Encoding compressed with %q", got)
		}
	})

	decompress := func(enc string, compressed []byte) ([]byte, error) {
		switch enc {
		case "br":
			return io.ReadAll(brotli.NewReader(bytes.NewReader(compressed)))
		case "gzip":
			gr, err := gzip.NewReader(bytes.NewReader(compressed))
			if err != nil {
				return nil, err
			}
			defer gr.Close()
			return io.ReadAll(gr)
		case "deflate":
			zr, err := zlib.NewReader(bytes.NewReader(compressed))
			if err != nil {
				return nil, err
			}
			defer zr.Close()
			return io.ReadAll(zr)
		default:
			return nil, fmt.Errorf("unexpected encoding %q", enc)
		}
	}

	t.Run("flush_roundtrip_br_gzip_deflate", func(t *testing.T) {
		for _, enc := range []string{"br", "gzip", "deflate"} {
			t.Run(enc, func(t *testing.T) {
				rec := httptest.NewRecorder()
				res := newXres(rec, newTestXreq("GET", "/api/data", map[string]string{"Accept-Encoding": enc}))
				res.compress = true
				res.setContentType("application/json")
				res.send(largeBody)
				if err := res.flush(); err != nil {
					t.Fatalf("flush(%s) error: %v", enc, err)
				}
				if got := rec.Header().Get("Content-Encoding"); got != enc {
					t.Fatalf("Content-Encoding = %q, want %q", got, enc)
				}
				if got := rec.Header().Get("Content-Length"); got != "" {
					t.Fatalf("Content-Length should be stripped when compressed, got %q", got)
				}
				decoded, err := decompress(enc, rec.Body.Bytes())
				if err != nil {
					t.Fatalf("decompress(%s) failed: %v", enc, err)
				}
				if !bytes.Equal(decoded, largeBody) {
					t.Fatalf("decompressed(%s) body mismatch: got %d bytes, want %d", enc, len(decoded), len(largeBody))
				}
			})
		}
	})

	t.Run("flush_repeated_and_concurrent", func(t *testing.T) {
		for _, enc := range []string{"br", "gzip", "deflate"} {
			t.Run(enc+"_repeated", func(t *testing.T) {
				for i := range 8 {
					payload := []byte(fmt.Sprintf(`{"seq":%d,"data":"%s"}`, i, strings.Repeat(fmt.Sprintf("item-%d-", i), 256)))
					rec := httptest.NewRecorder()
					res := newXres(rec, newTestXreq("GET", "/api/data", map[string]string{"Accept-Encoding": enc}))
					res.compress = true
					res.setContentType("application/json")
					res.send(payload)
					if err := res.flush(); err != nil {
						t.Fatalf("repeated flush(%s, %d) error: %v", enc, i, err)
					}
					decoded, err := decompress(enc, rec.Body.Bytes())
					if err != nil {
						t.Fatalf("repeated decompress(%s, %d) error: %v", enc, i, err)
					}
					if !bytes.Equal(decoded, payload) {
						t.Fatalf("repeated flush(%s, %d) body mismatch", enc, i)
					}
				}
			})

			t.Run(enc+"_concurrent", func(t *testing.T) {
				const workers = 8
				const iters = 6
				errCh := make(chan error, workers*iters)
				var wg sync.WaitGroup
				for g := range workers {
					wg.Add(1)
					go func(worker int) {
						defer wg.Done()
						for i := range iters {
							payload := []byte(fmt.Sprintf(`{"w":%d,"i":%d,"body":"%s"}`, worker, i, strings.Repeat("arribo-concurrent-", 120)))
							rec := httptest.NewRecorder()
							res := newXres(rec, newTestXreq("GET", "/api/data", map[string]string{"Accept-Encoding": enc}))
							res.compress = true
							res.setContentType("application/json")
							res.send(payload)
							if err := res.flush(); err != nil {
								errCh <- fmt.Errorf("flush(%s, w=%d, i=%d): %w", enc, worker, i, err)
								return
							}
							decoded, err := decompress(enc, rec.Body.Bytes())
							if err != nil {
								errCh <- fmt.Errorf("decompress(%s, w=%d, i=%d): %w", enc, worker, i, err)
								return
							}
							if !bytes.Equal(decoded, payload) {
								errCh <- fmt.Errorf("body mismatch(%s, w=%d, i=%d)", enc, worker, i)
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
	})

	t.Run("flush_large_payload_over_1mib", func(t *testing.T) {
		over1MiB := bytes.Repeat([]byte(`{"line":"L1","lat":41.54,"lon":2.44,"delay":12}`), (brotliPoolMaxPayload/47)+256)
		if len(over1MiB) <= brotliPoolMaxPayload {
			t.Fatalf("expected payload > 1 MiB, got %d", len(over1MiB))
		}
		for _, enc := range []string{"br", "gzip", "deflate"} {
			t.Run(enc, func(t *testing.T) {
				rec := httptest.NewRecorder()
				res := newXres(rec, newTestXreq("GET", "/api/large", map[string]string{"Accept-Encoding": enc}))
				res.compress = true
				res.setContentType("application/json")
				res.send(over1MiB)
				if err := res.flush(); err != nil {
					t.Fatalf("large flush(%s) error: %v", enc, err)
				}
				decoded, err := decompress(enc, rec.Body.Bytes())
				if err != nil {
					t.Fatalf("large decompress(%s) error: %v", enc, err)
				}
				if !bytes.Equal(decoded, over1MiB) {
					t.Fatalf("large flush(%s) body mismatch: got %d, want %d", enc, len(decoded), len(over1MiB))
				}

				// Follow-up normal flush must continue to work cleanly.
				rec2 := httptest.NewRecorder()
				res2 := newXres(rec2, newTestXreq("GET", "/api/small", map[string]string{"Accept-Encoding": enc}))
				res2.compress = true
				res2.setContentType("application/json")
				res2.send(largeBody)
				if err := res2.flush(); err != nil {
					t.Fatalf("post-large flush(%s) error: %v", enc, err)
				}
				decoded2, err := decompress(enc, rec2.Body.Bytes())
				if err != nil {
					t.Fatalf("post-large decompress(%s) error: %v", enc, err)
				}
				if !bytes.Equal(decoded2, largeBody) {
					t.Fatalf("post-large flush(%s) body mismatch", enc)
				}
			})
		}
	})

	t.Run("flush_write_errors_do_not_poison_pool", func(t *testing.T) {
		writeErr := errors.New("simulated response write failure")
		bigPayload := bytes.Repeat([]byte("0123456789abcdef"), 16384) // 256 KiB to trigger mid-Write flush
		for _, enc := range []string{"br", "gzip", "deflate"} {
			for _, tc := range []struct {
				name    string
				payload []byte
			}{
				{name: "close_err", payload: largeBody},
				{name: "write_err", payload: bigPayload},
			} {
				t.Run(enc+"_"+tc.name, func(t *testing.T) {
					fw := &failingResponseWriter{err: writeErr}
					res := newXres(fw, newTestXreq("GET", "/api/err", map[string]string{"Accept-Encoding": enc}))
					res.compress = true
					res.setContentType("application/json")
					res.send(tc.payload)
					if err := res.flush(); !errors.Is(err, writeErr) {
						t.Fatalf("flush(%s, %s) err = %v, want %v", enc, tc.name, err, writeErr)
					}

					// Subsequent healthy flush must succeed with uncorrupted output.
					rec := httptest.NewRecorder()
					resOK := newXres(rec, newTestXreq("GET", "/api/ok", map[string]string{"Accept-Encoding": enc}))
					resOK.compress = true
					resOK.setContentType("application/json")
					resOK.send(largeBody)
					if err := resOK.flush(); err != nil {
						t.Fatalf("post-error flush(%s, %s) error: %v", enc, tc.name, err)
					}
					decoded, err := decompress(enc, rec.Body.Bytes())
					if err != nil {
						t.Fatalf("post-error decompress(%s, %s) error: %v", enc, tc.name, err)
					}
					if !bytes.Equal(decoded, largeBody) {
						t.Fatalf("post-error flush(%s, %s) body mismatch", enc, tc.name)
					}
				})
			}
		}
	})
}

type failingResponseWriter struct {
	header http.Header
	err    error
}

func (w *failingResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *failingResponseWriter) WriteHeader(int) {}

func (w *failingResponseWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestExpressRouteMatchingAndDecodeParam(t *testing.T) {
	t.Run("decodeParam", func(t *testing.T) {
		if got, err := decodeParam(""); err != nil || got != "" {
			t.Fatalf("empty decodeParam = (%q, %v)", got, err)
		}
		if got, err := decodeParam("Matar%C3%B3%20L1"); err != nil || got != "Mataró L1" {
			t.Fatalf("valid decodeParam = (%q, %v)", got, err)
		}
		if _, err := decodeParam("bad%E0%A4%A"); err == nil || err.status != 400 || err.name != "URIError" {
			t.Fatalf("malformed decodeParam err = %+v, want 400 URIError", err)
		}
	})

	t.Run("wildcard_star_route", func(t *testing.T) {
		rt := compileRoute("*")
		params, matched, err := rt.matchPath("/api/line%201")
		if err != nil || !matched || params.Str("0") != "/api/line 1" {
			t.Fatalf("star match = (%v, %v, %v)", params, matched, err)
		}
		_, matched, err = rt.matchPath("/api/%ZZ")
		if !matched || err == nil || err.status != 400 {
			t.Fatalf("star malformed escape = (matched=%v, err=%+v), want matched=true 400", matched, err)
		}
	})

	t.Run("parameterized_and_inline_wildcard_routes", func(t *testing.T) {
		rt := compileRoute("/api/v1.0/lines/:line/stops/:stop")
		params, matched, err := rt.matchPath("/API/v1.0/lines/L1/stops/Pla%C3%A7a/")
		if err != nil || !matched {
			t.Fatalf("match failed: matched=%v err=%+v", matched, err)
		}
		if params.Str("line") != "L1" || params.Str("stop") != "Plaça" {
			t.Fatalf("params = line:%q stop:%q", params.Str("line"), params.Str("stop"))
		}
		if _, m, err := rt.matchPath("/api/v1X0/lines/L1/stops/1"); m || err != nil {
			t.Fatalf("dot must be literal, got matched=%v err=%+v", m, err)
		}
		if _, m, err := rt.matchPath("/api/v1.0/lines/%ZZ/stops/1"); !m || err == nil || err.status != 400 {
			t.Fatalf("malformed param escape = (matched=%v, err=%+v), want matched=true 400", m, err)
		}

		inlineStar := compileRoute("/static/*")
		p, m, err := inlineStar.matchPath("/static/js/app%20v2.js")
		if err != nil || !m || p.Str("0") != "js/app v2.js" {
			t.Fatalf("inline wildcard match = (%v, %v, %v)", p, m, err)
		}
	})

	t.Run("useMatches", func(t *testing.T) {
		if !useMatches("/api", "/API") || !useMatches("/api", "/api/lines") {
			t.Fatal("expected /api prefix matches")
		}
		if useMatches("/api", "/api2/lines") || useMatches("/api", "/other") {
			t.Fatal("unexpected /api prefix match")
		}
	})
}
