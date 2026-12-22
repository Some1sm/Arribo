package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
)

func resetCompressedCache(t *testing.T) {
	t.Helper()
	old := responseCompressed
	responseCompressed = newCompressedCache()
	t.Cleanup(func() { responseCompressed = old })
}

func sendCompressed(t *testing.T, enc string, body []byte, prepare func(*xres)) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	res := newXres(rec, newTestXreq("GET", "/api/x", map[string]string{"Accept-Encoding": enc}))
	res.compress = true
	res.setContentType("application/json")
	if prepare != nil {
		prepare(res)
	}
	if !res.ended {
		res.send(body)
	}
	if err := res.flush(); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestCompressedCacheKeepsRepeatedPublicAnswersOnly(t *testing.T) {
	resetCompressedCache(t)
	body := bytes.Repeat([]byte(`{"line":"L1","stop":"1001"}`), 200)

	first := sendCompressed(t, "gzip", body, nil).Body.Bytes()
	if responseCompressed.bytes != 0 {
		t.Fatal("an answer seen once must not be kept")
	}
	second := sendCompressed(t, "gzip", body, nil).Body.Bytes()
	if responseCompressed.bytes == 0 {
		t.Fatal("a repeated answer should be kept")
	}
	kept := responseCompressed.bytes
	third := sendCompressed(t, "gzip", body, nil).Body.Bytes()
	if !bytes.Equal(first, second) || !bytes.Equal(second, third) {
		t.Fatal("the same content must give the same bytes")
	}
	if br := sendCompressed(t, "br", body, nil).Body.Bytes(); bytes.Equal(br, third) {
		t.Fatal("brotli must not get the gzip bytes")
	}

	private := bytes.Repeat([]byte(`{"from":"home"}`), 300)
	for i := 0; i < 3; i++ {
		sendCompressed(t, "gzip", private, setNoStorePrivacyHeaders)
	}
	if responseCompressed.bytes != kept {
		t.Fatal("answers with private coordinates must never be kept")
	}
}

func TestCompressedCacheStreamsWhatIsTooBigToKeep(t *testing.T) {
	c := newCompressedCache()
	for i, want := range []bool{false, true, false, false} {
		data, keep := c.lookup("k")
		if data != nil || keep != want {
			t.Fatalf("lookup %d: data %d bytes, keep %v, want none and %v", i+1, len(data), keep, want)
		}
		if keep {
			c.store("k", make([]byte, compressedCacheMaxEntry+1))
		}
	}
	if c.bytes != 0 {
		t.Fatalf("%d bytes kept", c.bytes)
	}
}

func TestCompressedCacheIsBounded(t *testing.T) {
	c := newCompressedCache()
	c.lookup("big")
	c.store("big", make([]byte, compressedCacheMaxEntry+1))
	if c.bytes != 0 {
		t.Fatal("an oversized entry was stored")
	}
	for i := 0; i < 40; i++ {
		key := fmt.Sprint(i)
		c.lookup(key)
		c.store(key, make([]byte, compressedCacheMaxEntry))
	}
	if c.bytes > compressedCacheBytes {
		t.Fatalf("%d bytes kept", c.bytes)
	}
	if _, seen := c.lookup("0"); seen {
		t.Fatal("the oldest entry should be gone")
	}
	if data, _ := c.lookup("39"); data == nil {
		t.Fatal("the newest entry should be there")
	}
	for i := 0; i < 2*compressedCacheEntries; i++ {
		c.lookup(fmt.Sprint("once", i))
	}
	if c.order.Len() > compressedCacheEntries || len(c.entries) != c.order.Len() || c.bytes != 0 {
		t.Fatalf("%d entries, %d in the index, %d bytes", c.order.Len(), len(c.entries), c.bytes)
	}
}

func TestBuiltCopiesAreSentWhileTheyMatchTheFile(t *testing.T) {
	resetCompressedCache(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "app.js")
	source := bytes.Repeat([]byte("let a = 1;\n"), 400)
	write := func(name string, data []byte, at time.Time) {
		t.Helper()
		if err := os.WriteFile(name, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, at, at); err != nil {
			t.Fatal(err)
		}
	}
	built := time.Now().Add(-time.Hour)
	write(path, source, built)
	write(path+".br", []byte("made by the build"), built)

	get := func(enc string, headers map[string]string) *httptest.ResponseRecorder {
		h := map[string]string{"Accept-Encoding": enc}
		for k, v := range headers {
			h[k] = v
		}
		rec := httptest.NewRecorder()
		res := newXres(rec, newTestXreq("GET", "/app.js", h))
		res.sendPipe("/app.js", sendOptions{root: dir})
		res.compress = res.status == 200
		if err := res.flush(); err != nil {
			t.Fatal(err)
		}
		return rec
	}

	if got := get("br", nil).Body.String(); got != "made by the build" {
		t.Fatalf("got %q", got)
	}
	zr, err := gzip.NewReader(get("gzip", nil).Body)
	if err != nil {
		t.Fatal(err)
	}
	if plain, _ := io.ReadAll(zr); !bytes.Equal(plain, source) {
		t.Fatal("without a built copy the file is compressed on the way")
	}
	if rec := get("br", map[string]string{"Range": "bytes=0-9"}); rec.Code != 206 || rec.Body.String() != string(source[:10]) {
		t.Fatalf("a range is a piece of the plain file: %d %q", rec.Code, rec.Body)
	}

	edited := bytes.Repeat([]byte("let b = 2;\n"), 400)
	write(path, edited, built.Add(time.Minute))
	if plain, _ := io.ReadAll(brotli.NewReader(get("br", nil).Body)); !bytes.Equal(plain, edited) {
		t.Fatal("an outdated copy was sent")
	}
}
