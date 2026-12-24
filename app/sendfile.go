package main

// Files of public/ as Express sent them: types, ranges and tags.

import (
	"errors"
	"io/fs"
	"math"
	"net/http"
	"os"
	pathpkg "path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// ---------------------------------------------------------------- mime 1.6

var mimeTypes = map[string]string{
	"html": "text/html", "htm": "text/html", "css": "text/css", "js": "application/javascript",
	"mjs": "application/javascript", "json": "application/json", "map": "application/json",
	"webmanifest": "application/manifest+json", "txt": "text/plain", "csv": "text/csv",
	"svg": "image/svg+xml", "png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg",
	"gif": "image/gif", "ico": "image/x-icon", "webp": "image/webp", "woff": "application/font-woff",
	"woff2": "application/font-woff2", "xml": "application/xml",
}

var reMimeExt = regexp.MustCompile(`^.*[./\\]`)

func mimeLookup(p string) string {
	ext := strings.ToLower(reMimeExt.ReplaceAllString(p, ""))
	if t, ok := mimeTypes[ext]; ok {
		return t
	}
	return "application/octet-stream"
}

var reMimeCharset = regexp.MustCompile(`^text/|^application/(javascript|json)`)

func mimeCharset(t string) string {
	if reMimeCharset.MatchString(t) {
		return "UTF-8"
	}
	return ""
}

// ---------------------------------------------------------------- send

type sendOptions struct {
	root     string  // "" for res.sendFile's absolute path
	maxAgeMs float64 // Cache-Control max-age when none is set
	// onHeaders is the 'headers' event (express.static's setHeaders).
	onHeaders func(res *xres, path string)
	// directory handles the 'directory' event; nil makes it an error.
	directory func(res *xres)
}

// sendResult says how a send pipe ended.
type sendResult struct {
	file bool     // the 'file' event fired
	err  *httpErr // the 'error' event (always listened for here)
	dir  bool     // the 'directory' event fired
}

var reUpPath = regexp.MustCompile(`(?:^|[\\/])\.\.(?:[\\/]|$)`)

func (res *xres) sendPipe(rawPath string, o sendOptions) sendResult {
	p, ok := decodeURIComponentJS(rawPath)
	if !ok || strings.Contains(p, "\x00") {
		return sendResult{err: newHTTPErr(400)}
	}
	var parts []string
	if o.root != "" {
		if p != "" {
			p = pathpkg.Clean("./" + p)
		}
		if reUpPath.MatchString(p) {
			return sendResult{err: newHTTPErr(403)}
		}
		parts = strings.Split(p, "/")
		p = pathpkg.Join(o.root, p)
	} else {
		if reUpPath.MatchString(p) {
			return sendResult{err: newHTTPErr(403)}
		}
		parts = strings.Split(pathpkg.Clean(p), "/")
	}
	for _, part := range parts {
		if len(part) > 1 && part[0] == '.' {
			return sendResult{err: newHTTPErr(404)}
		}
	}
	hasTrailingSlash := strings.HasSuffix(rawPath, "/")
	if hasTrailingSlash {
		ip := pathpkg.Join(p, "index.html")
		fi, err := os.Stat(ip)
		if err != nil {
			return sendResult{err: statError(err)}
		}
		if fi.IsDir() {
			return sendResult{err: newHTTPErr(404)}
		}
		return res.sendStat(ip, fi, o)
	}
	fi, err := os.Stat(p)
	if err != nil {
		return sendResult{err: statError(err)}
	}
	if fi.IsDir() {
		if o.directory != nil {
			if hasTrailingSlash {
				return sendResult{dir: true, err: newHTTPErr(404)}
			}
			o.directory(res)
			return sendResult{dir: true}
		}
		return sendResult{dir: true}
	}
	return res.sendStat(p, fi, o)
}

func statError(err error) *httpErr {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ENAMETOOLONG) {
		return newHTTPErr(404)
	}
	return newHTTPErr(500)
}

var reBytesRange = regexp.MustCompile(`^ *bytes=`)

// sendStat is SendStream.send after the 'file' event.
func (res *xres) sendStat(p string, fi os.FileInfo, o sendOptions) sendResult {
	out := sendResult{file: true}
	if o.onHeaders != nil {
		o.onHeaders(res, p)
	}
	if res.h.Get("Accept-Ranges") == "" {
		res.h.Set("Accept-Ranges", "bytes")
	}
	if res.h.Get("Cache-Control") == "" {
		res.h.Set("Cache-Control", "public, max-age="+strconv.FormatInt(int64(math.Floor(o.maxAgeMs/1000)), 10))
	}
	if res.h.Get("Last-Modified") == "" {
		res.h.Set("Last-Modified", fi.ModTime().UTC().Format(http.TimeFormat))
	}
	if res.h.Get("ETag") == "" {
		res.h.Set("ETag", statETag(fi))
	}
	if res.h.Get("Content-Type") == "" {
		t := mimeLookup(p)
		if cs := mimeCharset(t); cs != "" {
			t += "; charset=" + cs
		}
		res.h.Set("Content-Type", t)
	}
	q := res.req
	if q.header("If-Match") != "" || q.header("If-Unmodified-Since") != "" || q.header("If-None-Match") != "" || q.header("If-Modified-Since") != "" {
		if res.preconditionFailure() {
			out.err = newHTTPErr(412)
			return out
		}
		cachable := (res.status >= 200 && res.status < 300) || res.status == 304
		if cachable && freshCheck(q, res.h.Get("ETag"), res.h.Get("Last-Modified")) {
			for _, k := range []string{"Content-Encoding", "Content-Language", "Content-Length", "Content-Range", "Content-Type"} {
				res.h.Del(k)
			}
			res.status = 304
			res.end(nil)
			return out
		}
	}
	length := fi.Size()
	offset := int64(0)
	if rng := q.header("Range"); reBytesRange.MatchString(rng) {
		ranges, code := parseRange(length, rng)
		if code != -2 && !res.rangeFresh() {
			code = -2
		}
		if code == -1 {
			res.h.Set("Content-Range", "bytes */"+strconv.FormatInt(length, 10))
			out.err = newHTTPErr(416)
			return out
		}
		if code != -2 && len(ranges) == 1 {
			res.status = 206
			res.h.Set("Content-Range", "bytes "+strconv.FormatInt(ranges[0][0], 10)+"-"+strconv.FormatInt(ranges[0][1], 10)+"/"+strconv.FormatInt(length, 10))
			offset = ranges[0][0]
			length = ranges[0][1] - ranges[0][0] + 1
		}
	}
	res.h.Set("Content-Length", strconv.FormatInt(length, 10))
	if q.method == "HEAD" {
		res.end(nil)
		return out
	}
	res.ended = true
	res.file = &fileBody{path: p, off: offset, n: length}
	return out
}

func (res *xres) preconditionFailure() bool {
	q := res.req
	if match := q.header("If-Match"); match != "" {
		etag := res.h.Get("ETag")
		if etag == "" {
			return true
		}
		if match == "*" {
			return false
		}
		for _, m := range parseTokenList(match) {
			if m == etag || m == "W/"+etag || "W/"+m == etag {
				return false
			}
		}
		return true
	}
	unmodified := parseHTTPDate(q.header("If-Unmodified-Since"))
	if !math.IsNaN(unmodified) {
		lm := parseHTTPDate(res.h.Get("Last-Modified"))
		return math.IsNaN(lm) || lm > unmodified
	}
	return false
}

func (res *xres) rangeFresh() bool {
	ifRange := res.req.header("If-Range")
	if ifRange == "" {
		return true
	}
	if strings.Contains(ifRange, `"`) {
		etag := res.h.Get("ETag")
		return etag != "" && strings.Contains(ifRange, etag)
	}
	return parseHTTPDate(res.h.Get("Last-Modified")) <= parseHTTPDate(ifRange)
}

// parseRange is range-parser 1.2.1 with { combine: true }. code is -2 for
// an unparsable header, -1 for unsatisfiable, 0 otherwise.
func parseRange(size int64, str string) ([][2]int64, int) {
	index := strings.IndexByte(str, '=')
	if index == -1 {
		return nil, -2
	}
	type rng struct {
		start, end float64
		index      int
	}
	var ranges []rng
	fsize := float64(size)
	for _, part := range strings.Split(str[index+1:], ",") {
		r := strings.Split(part, "-")
		start := parseIntJS(r[0])
		end := math.NaN()
		if len(r) > 1 {
			end = parseIntJS(r[1])
		}
		if math.IsNaN(start) {
			start = fsize - end
			end = fsize - 1
		} else if math.IsNaN(end) {
			end = fsize - 1
		}
		if end > fsize-1 {
			end = fsize - 1
		}
		if math.IsNaN(start) || math.IsNaN(end) || start > end || start < 0 {
			continue
		}
		ranges = append(ranges, rng{start, end, len(ranges)})
	}
	if len(ranges) < 1 {
		return nil, -1
	}
	ordered := append([]rng(nil), ranges...)
	sort.SliceStable(ordered, func(a, b int) bool { return ordered[a].start < ordered[b].start })
	j := 0
	for i := 1; i < len(ordered); i++ {
		r := ordered[i]
		cur := &ordered[j]
		if r.start > cur.end+1 {
			j++
			ordered[j] = r
		} else if r.end > cur.end {
			cur.end = r.end
			if r.index < cur.index {
				cur.index = r.index
			}
		}
	}
	ordered = ordered[:j+1]
	sort.SliceStable(ordered, func(a, b int) bool { return ordered[a].index < ordered[b].index })
	out := make([][2]int64, len(ordered))
	for i, r := range ordered {
		out[i] = [2]int64{int64(r.start), int64(r.end)}
	}
	return out, 0
}

// directoryRedirect redirects bare static directory paths using a relative URL
// (never echoing an arbitrary absolute origin from the request target).
func directoryRedirect(res *xres) {
	pathname, query, hasQuery := splitTarget(res.req.url)
	loc := collapseLeadingSlashes(pathname + "/")
	if hasQuery {
		loc += "?" + query
	}
	loc = encodeURL(loc)
	doc := "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>Redirecting</title>\n</head>\n<body>\n<pre>Redirecting to " + escapeHTML(loc) + "</pre>\n</body>\n</html>\n"
	res.status = 301
	res.h.Set("Content-Type", "text/html; charset=UTF-8")
	res.h.Set("Content-Length", strconv.Itoa(len(doc)))
	res.h.Set("Content-Security-Policy", "default-src 'none'")
	res.h.Set("X-Content-Type-Options", "nosniff")
	res.h.Set("Location", loc)
	res.end([]byte(doc))
}
