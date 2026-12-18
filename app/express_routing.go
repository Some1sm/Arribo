package main

// Compression middleware, route matching, and stdout logging helpers for Express compatibility.

import (
	"compress/gzip"
	"compress/zlib"
	"crypto/rand"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
)

// ---------------------------------------------------------------- compression

var reNoTransform = regexp.MustCompile(`(?i)(?:^|,)\s*?no-transform\s*?(?:,|$)`)
var reCompressibleFallback = regexp.MustCompile(`(?i)^text/|\+(?:json|text|xml)$`)
var reExtractType = regexp.MustCompile(`^\s*([^;\s]*)(?:;|\s|$)`)

var compressibleDB = map[string]bool{
	"application/json": true, "text/html": true, "text/csv": true, "text/css": true,
	"application/javascript": true, "application/manifest+json": true, "text/plain": true,
	"image/svg+xml": true, "application/xml": true,
}

func compressible(t string) bool {
	if t == "" {
		return false
	}
	m := reExtractType.FindStringSubmatch(t)
	if m == nil {
		return false
	}
	mt := strings.ToLower(m[1])
	if v, ok := compressibleDB[mt]; ok {
		return v
	}
	return reCompressibleFallback.MatchString(mt)
}

type encSpec struct {
	encoding string
	q        float64
	i        int
}

var reSimpleEncoding = regexp.MustCompile(`^\s*([^\s;]+)\s*(?:;(.*))?$`)

// negotiateEncoding is negotiator 0.6.4's encodings(available, preferred)[0]
// with compression's SUPPORTED and PREFERRED lists.
func negotiateEncoding(accept string) string {
	available := []string{"br", "gzip", "deflate", "identity"}
	preferred := []string{"br", "gzip"}
	var accepts []encSpec
	hasIdentity := false
	minQuality := 1.0
	parts := strings.Split(accept, ",")
	for i, raw := range parts {
		m := reSimpleEncoding.FindStringSubmatch(jsTrim(raw))
		if m == nil {
			continue
		}
		q := 1.0
		if m[2] != "" {
			for _, p := range strings.Split(m[2], ";") {
				kv := strings.Split(jsTrim(p), "=")
				if kv[0] == "q" {
					if len(kv) > 1 {
						q = parseFloatJS(kv[1])
					} else {
						q = math.NaN()
					}
					break
				}
			}
		}
		spec := encSpec{m[1], q, i}
		accepts = append(accepts, spec)
		if strings.EqualFold(spec.encoding, "identity") || spec.encoding == "*" {
			hasIdentity = true
		}
		qq := spec.q
		if qq == 0 || math.IsNaN(qq) {
			qq = 1
		}
		minQuality = math.Min(minQuality, qq)
	}
	if !hasIdentity {
		accepts = append(accepts, encSpec{"identity", minQuality, len(parts)})
	}
	type prio struct {
		encoding string
		i, o, s  int
		q        float64
	}
	var prios []prio
	for idx, enc := range available {
		best := prio{encoding: enc, o: -1, q: 0, s: 0}
		for _, a := range accepts {
			s := 0
			if strings.EqualFold(a.encoding, enc) {
				s = 1
			} else if a.encoding != "*" {
				continue
			}
			spec := prio{encoding: enc, i: idx, o: a.i, q: a.q, s: s}
			d := float64(best.s - spec.s)
			if d == 0 {
				d = best.q - spec.q
				if math.IsNaN(d) {
					d = 0
				}
				if d == 0 {
					d = float64(best.o - spec.o)
				}
			}
			if d < 0 {
				best = spec
			}
		}
		if best.q > 0 {
			prios = append(prios, best)
		}
	}
	if len(prios) == 0 {
		return ""
	}
	pref := func(e string) int { return indexOfStr(preferred, e) }
	sort.SliceStable(prios, func(x, y int) bool {
		a, b := prios[x], prios[y]
		if a.q != b.q {
			return a.q > b.q
		}
		ap, bp := pref(a.encoding), pref(b.encoding)
		if ap == -1 && bp == -1 {
			if a.s != b.s {
				return a.s > b.s
			}
			if a.o != b.o {
				return a.o < b.o
			}
			return a.i < b.i
		}
		if ap != -1 && bp != -1 {
			return ap < bp
		}
		return ap != -1
	})
	return prios[0].encoding
}

// compressionMethod is compression's onHeaders decision ("" = none).
func (res *xres) compressionMethod() string {
	if !compressible(res.h.Get("Content-Type")) {
		return ""
	}
	if cc := res.h.Get("Cache-Control"); cc != "" && reNoTransform.MatchString(cc) {
		return ""
	}
	res.vary("Accept-Encoding")
	if cl := res.h.Get("Content-Length"); cl != "" {
		if n := stringToNumber(cl); n < 1024 {
			return ""
		}
	}
	if res.endLen >= 0 && res.endLen < 1024 {
		return ""
	}
	if enc := res.h.Get("Content-Encoding"); enc != "" && enc != "identity" {
		return ""
	}
	if res.req.method == "HEAD" {
		return ""
	}
	method := negotiateEncoding(res.req.header("Accept-Encoding"))
	if res.req.header("Accept-Encoding") == "" {
		method = "identity"
	}
	if method == "" || method == "identity" {
		return ""
	}
	return method
}

var brotliPool = sync.Pool{New: func() any {
	return brotli.NewWriterOptions(io.Discard, brotli.WriterOptions{Quality: 4, LGWin: 22})
}}
var gzipPool = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
	return w
}}

type flushWriter interface {
	io.Writer
	Close() error
}

const responseWriteTimeout = 30 * time.Second

// flush writes the response built by the handler, outside the world lock.
func (res *xres) flush() error {
	if !res.ended {
		return nil
	}
	rc := http.NewResponseController(res.w)
	_ = rc.SetWriteDeadline(time.Now().Add(responseWriteTimeout))
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
	method := ""
	if res.compress {
		method = res.compressionMethod()
	}
	if method != "" {
		res.h.Set("Content-Encoding", method)
		res.h.Del("Content-Length")
	}
	res.w.WriteHeader(res.status)
	if res.req.method == "HEAD" || (res.body == nil && res.file == nil) {
		return nil
	}
	var out io.Writer = res.w
	var closer flushWriter
	switch method {
	case "br":
		bw := brotliPool.Get().(*brotli.Writer)
		bw.Reset(res.w)
		defer func() {
			bw.Reset(io.Discard)
			brotliPool.Put(bw)
		}()
		out, closer = bw, bw
	case "gzip":
		gw := gzipPool.Get().(*gzip.Writer)
		gw.Reset(res.w)
		defer func() {
			gw.Reset(io.Discard)
			gzipPool.Put(gw)
		}()
		out, closer = gw, gw
	case "deflate":
		zw, _ := zlib.NewWriterLevel(res.w, zlib.DefaultCompression)
		out, closer = zw, zw
	}
	var err error
	if res.file != nil {
		err = copyFileRegion(out, res.file)
	} else {
		_, err = out.Write(res.body)
	}
	if closer != nil {
		if cerr := closer.Close(); err == nil {
			err = cerr
		}
	}
	return err
}

func copyFileRegion(w io.Writer, fb *fileBody) error {
	f, err := os.Open(fb.path)
	if err != nil {
		return err
	}
	defer f.Close()
	if fb.off > 0 {
		if _, err := f.Seek(fb.off, io.SeekStart); err != nil {
			return err
		}
	}
	_, err = io.CopyN(w, f, fb.n)
	return err
}

// ---------------------------------------------------------------- cors 2.8.6

// cors applies the default options; true when it answered a preflight.
func (res *xres) cors() bool {
	res.h.Set("Access-Control-Allow-Origin", "*")
	if strings.ToUpper(res.req.method) != "OPTIONS" {
		return false
	}
	res.h.Set("Access-Control-Allow-Methods", "GET,HEAD,OPTIONS")
	res.vary("Access-Control-Request-Headers")
	if allowed := res.req.header("Access-Control-Request-Headers"); allowed != "" {
		res.h.Set("Access-Control-Allow-Headers", allowed)
	}
	res.status = 204
	res.h.Set("Content-Length", "0")
	res.end(nil)
	return true
}

// ---------------------------------------------------------------- routes

// route is one compiled path-to-regexp 0.1.13 pattern.
type route struct {
	path string
	re   *regexp.Regexp
	keys []string
	star bool // the '*' fast path
}

var reRouteToken = regexp.MustCompile(`/:(\w+)|\*|\.`)

// compileRoute supports the pattern forms server.js uses: literal segments,
// '/:name' parameters, '*' and '.'.
func compileRoute(p string) *route {
	r := &route{path: p}
	if p == "*" {
		r.star = true
		return r
	}
	var b strings.Builder
	b.WriteString("(?i)^")
	last := 0
	for _, m := range reRouteToken.FindAllStringSubmatchIndex(p, -1) {
		b.WriteString(regexp.QuoteMeta(p[last:m[0]]))
		tok := p[m[0]:m[1]]
		switch {
		case tok == "*":
			b.WriteString("(.*)")
			r.keys = append(r.keys, "0")
		case tok == ".":
			b.WriteString(`\.`)
		default:
			b.WriteString(`(?:/([^/]+?))`)
			r.keys = append(r.keys, p[m[2]:m[3]])
		}
		last = m[1]
	}
	b.WriteString(regexp.QuoteMeta(p[last:]))
	if strings.HasSuffix(p, "/") {
		b.WriteString("?$")
	} else {
		b.WriteString("/?$")
	}
	r.re = regexp.MustCompile(b.String())
	return r
}

// decodeParam is express's decode_param.
func decodeParam(v string) (string, *httpErr) {
	if v == "" {
		return v, nil
	}
	d, ok := decodeURIComponentJS(v)
	if !ok {
		return "", &httpErr{status: 400, name: "URIError", msg: "Failed to decode param '" + v + "'"}
	}
	return d, nil
}

// matchRoute tests a pathname; params come back decoded.
func (r *route) matchPath(pathname string) (*Obj, bool, *httpErr) {
	if r.star {
		d, err := decodeParam(pathname)
		if err != nil {
			return nil, true, err
		}
		return O("0", d), true, nil
	}
	m := r.re.FindStringSubmatchIndex(pathname)
	if m == nil {
		return nil, false, nil
	}
	params := O()
	for i, k := range r.keys {
		s, e := m[2+2*i], m[3+2*i]
		if s < 0 {
			if !params.Has(k) {
				params.Set(k, Undefined)
			}
			continue
		}
		d, err := decodeParam(pathname[s:e])
		if err != nil {
			return nil, true, err
		}
		params.Set(k, d)
	}
	return params, true, nil
}

// useMatches is app.use(prefix) matching: '^/prefix/?(?=/|$)', i.
func useMatches(prefix, pathname string) bool {
	if len(pathname) < len(prefix) || !strings.EqualFold(pathname[:len(prefix)], prefix) {
		return false
	}
	rest := pathname[len(prefix):]
	return rest == "" || rest[0] == '/'
}

// ---------------------------------------------------------------- misc

func randomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

var stdoutMu sync.Mutex

// consoleLog is console.log of one line.
func consoleLog(line []byte) {
	stdoutMu.Lock()
	defer stdoutMu.Unlock()
	os.Stdout.Write(append(line, '\n'))
}

// consoleError is console.error of one line.
func consoleError(line []byte) {
	stdoutMu.Lock()
	defer stdoutMu.Unlock()
	os.Stderr.Write(append(line, '\n'))
}
