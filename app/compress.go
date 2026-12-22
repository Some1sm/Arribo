package main

// Compression of responses. Three levels, cheapest first:
//
//   - files the build already compressed (scripts/build_public.js writes
//     x.js.br and x.js.gz next to x.js) are copied as they are;
//   - a body or file sent more than once is compressed the second time it is
//     seen and kept in memory, by content;
//   - anything else is compressed as it is written, with one of a few
//     compressors that stay allocated (a gzip writer is 0.8 MB, and a
//     sync.Pool loses them at every garbage collection).

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"container/list"
	"io"
	"os"
	"sync"

	"github.com/andybalholm/brotli"
)

type compressor interface {
	io.WriteCloser
	Reset(io.Writer)
}

// idleCompressors keeps up to cap(free) unused compressors for the next
// response. More than that in use at once are left to the garbage collector.
type idleCompressors struct {
	free  chan compressor
	build func() compressor
}

func newIdleCompressors(n int, build func() compressor) *idleCompressors {
	return &idleCompressors{free: make(chan compressor, n), build: build}
}

func (p *idleCompressors) get(w io.Writer) compressor {
	var c compressor
	select {
	case c = <-p.free:
	default:
		c = p.build()
	}
	c.Reset(w)
	return c
}

func (p *idleCompressors) put(c compressor) {
	c.Reset(io.Discard)
	select {
	case p.free <- c:
	default:
	}
}

var compressors = map[string]*idleCompressors{
	"br": newIdleCompressors(4, func() compressor {
		return brotli.NewWriterOptions(io.Discard, brotli.WriterOptions{Quality: 2, LGWin: 18})
	}),
	"gzip": newIdleCompressors(4, func() compressor {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
		return w
	}),
	"deflate": newIdleCompressors(1, func() compressor {
		w, _ := zlib.NewWriterLevel(io.Discard, zlib.DefaultCompression)
		return w
	}),
}

// brotliPoolMaxPayload: past this size a brotli writer has grown buffers that
// are not worth keeping.
const brotliPoolMaxPayload = 1 << 20

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// compressTo runs write against a compressor that ends up in w.
func compressTo(w io.Writer, method string, write func(io.Writer) error) error {
	pool := compressors[method]
	c := pool.get(w)
	in := countingWriter{w: c}
	err := write(&in)
	if cerr := c.Close(); err == nil {
		err = cerr
	}
	if err == nil && (method != "br" || in.n <= brotliPoolMaxPayload) {
		pool.put(c)
	}
	return err
}

const (
	compressedCacheBytes    = 6 << 20
	compressedCacheMaxEntry = 512 << 10
	compressedCacheEntries  = 512
)

// compressedCache holds compressed bodies by method and content, most
// recently used first. An entry without data only says the content was seen
// once: most answers never repeat and must not push out the ones that do.
type compressedCache struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	order   *list.List
	bytes   int
}

type compressedEntry struct {
	key  string
	data []byte
	big  bool // over compressedCacheMaxEntry: sent as it is compressed, every time
}

func newCompressedCache() *compressedCache {
	return &compressedCache{entries: map[string]*list.Element{}, order: list.New()}
}

var responseCompressed = newCompressedCache()

// lookup returns the stored bytes or, without them, whether they are worth
// keeping: the content was seen before and is not too big.
func (c *compressedCache) lookup(key string) (data []byte, keep bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.order.MoveToFront(el)
		e := el.Value.(*compressedEntry)
		return e.data, !e.big
	}
	c.entries[key] = c.order.PushFront(&compressedEntry{key: key})
	c.trim()
	return nil, false
}

func (c *compressedCache) store(key string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return
	}
	e := el.Value.(*compressedEntry)
	if len(data) > compressedCacheMaxEntry {
		e.big = true
		return
	}
	c.bytes += len(data) - len(e.data)
	e.data = data
	c.trim()
}

func (c *compressedCache) trim() {
	for c.bytes > compressedCacheBytes || c.order.Len() > compressedCacheEntries {
		last := c.order.Back()
		e := last.Value.(*compressedEntry)
		c.bytes -= len(e.data)
		delete(c.entries, e.key)
		c.order.Remove(last)
	}
}

// compressedKey names the content of a complete 200 response, "" when it
// must not be kept: without an ETag it is private (setNoStorePrivacyHeaders).
func (res *xres) compressedKey(method string) string {
	etag := res.h.Get("ETag")
	if etag == "" || res.status != 200 || res.gunzipBody != nil {
		return ""
	}
	if res.file != nil {
		return method + " " + res.file.path + " " + etag
	}
	return method + " " + etag
}

var builtSuffix = map[string]string{"br": ".br", "gzip": ".gz"}

// openBuilt opens the copy of a whole file the build compressed, unless the
// file has changed since.
func openBuilt(fb *fileBody, method string) *os.File {
	suffix := builtSuffix[method]
	if suffix == "" || fb.off != 0 {
		return nil
	}
	f, err := os.Open(fb.path + suffix)
	if err != nil {
		return nil
	}
	built, err := f.Stat()
	source, serr := os.Stat(fb.path)
	if err != nil || serr != nil || source.Size() != fb.n || built.ModTime().Before(source.ModTime()) {
		f.Close()
		return nil
	}
	return f
}

// writeCompressed sends the body through the cheapest of the three ways.
func (res *xres) writeCompressed(method string) error {
	if res.file != nil && res.status == 200 {
		if f := openBuilt(res.file, method); f != nil {
			defer f.Close()
			_, err := io.Copy(res.w, f)
			return err
		}
	}
	key := res.compressedKey(method)
	if key == "" {
		return compressTo(res.w, method, res.writeBody)
	}
	data, keep := responseCompressed.lookup(key)
	if data == nil {
		if !keep {
			return compressTo(res.w, method, res.writeBody)
		}
		var buf bytes.Buffer
		if err := compressTo(&buf, method, res.writeBody); err != nil {
			return err
		}
		data = bytes.Clone(buf.Bytes())
		responseCompressed.store(key, data)
	}
	_, err := res.w.Write(data)
	return err
}

func (res *xres) writeBody(w io.Writer) error {
	switch {
	case res.file != nil:
		return copyFileRegion(w, res.file)
	case res.gunzipBody != nil:
		_, err := writeGunzipped(w, res.gunzipBody)
		return err
	}
	_, err := w.Write(res.body)
	return err
}
