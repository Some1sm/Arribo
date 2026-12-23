package main

// GET /api/network/rail-routes: the path of every train line the line view
// can open, for the landing network map, which until now drew only
// Mataró's bus routes. One response for all lines, from the line profiles
// already in memory (rtCatalog; no database, no World lock). Each line is
// drawn once, from its first direction (both directions share the track),
// simplified to about 25 m, which is invisible at the zooms where the
// whole network is on screen.

import (
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
	"time"
)

// railRouteTolerance is the simplification tolerance in degrees of latitude
// (about 25 m). gencatBusRouteTolerance (~55 m) slims Catalonia-wide
// interurban highway shapes without visible loss on the overview map.
const (
	railRouteTolerance      = 0.00025
	gencatBusRouteTolerance = 0.00050
	// The overview paths are written on a grid of about 9 m, which moves a point
	// by 6 m at most: with every point to the metre the download is a fifth bigger.
	railRouteGrid     = 8 // hundred-thousandths of a degree
	railRouteCacheTTL = 5 * time.Minute
	linesCacheTTL     = 2 * time.Minute
)

type precompressedCache struct {
	mu      sync.RWMutex
	key     string
	at      time.Time
	raw     []byte
	gz      []byte
	etagRaw string
	etagGz  string
	flight  *precompressedFlight
}

// precompressedFlight is an answer being built. Whoever asks for the same one
// meanwhile waits for it: the network map's routes take many times their size
// to build, and a hundred visitors at once must not each do it.
type precompressedFlight struct {
	key             string
	done            chan struct{}
	ok              bool // false if building it panicked
	raw, gz         []byte
	etagRaw, etagGz string
}

func (c *precompressedCache) serve(s *Server, q *xreq, res *xres, key string, ttl time.Duration, maxAgeSec int, buildRaw func() []byte) {
	aside := func(fn func()) { fn() }
	if s != nil && s.w != nil {
		aside = s.w.await
	}
	for {
		now := time.Now()
		c.mu.RLock()
		if (c.gz != nil || c.raw != nil) && c.key == key && now.Sub(c.at) <= ttl {
			raw, gz, eRaw, eGz := c.raw, c.gz, c.etagRaw, c.etagGz
			c.mu.RUnlock()
			sendPrecompressedJSONWithETag(q, res, raw, gz, eRaw, eGz, maxAgeSec)
			return
		}
		c.mu.RUnlock()

		c.mu.Lock()
		if c.key == key && c.at.After(now) {
			c.mu.Unlock()
			continue // finished since the look above
		}
		f := c.flight
		mine := f == nil || f.key != key
		if mine {
			f = &precompressedFlight{key: key, done: make(chan struct{})}
			c.flight = f
		}
		c.mu.Unlock()
		if mine {
			aside(func() { c.build(f, now, buildRaw) })
		} else {
			aside(func() { <-f.done })
		}
		if f.ok {
			sendPrecompressedJSONWithETag(q, res, f.raw, f.gz, f.etagRaw, f.etagGz, maxAgeSec)
			return
		}
	}
}

func (c *precompressedCache) build(f *precompressedFlight, now time.Time, buildRaw func() []byte) {
	defer func() {
		c.mu.Lock()
		if c.flight == f {
			c.flight = nil
		}
		if f.ok {
			c.key, c.at, c.gz, c.etagRaw, c.etagGz = f.key, now, f.gz, f.etagRaw, f.etagGz
			c.raw = nil // only the compressed bytes stay; the rare client without gzip gets them decompressed on the fly
			if len(f.gz) == 0 {
				c.raw = f.raw
			}
		}
		c.mu.Unlock()
		close(f.done)
	}()
	f.raw = buildRaw()
	f.gz = gzipBytes(f.raw)
	f.etagRaw, f.etagGz = weakETagBytes(f.raw), weakETagBytes(f.gz)
	f.ok = true
}

func weakETagBytes(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	sum := sha1.Sum(b)
	return fmt.Sprintf(`W/"%x-%s"`, len(b), hex.EncodeToString(sum[:8]))
}

func gzipBytes(raw []byte) []byte {
	if len(raw) < 1024 {
		return nil
	}
	var buf bytes.Buffer
	err := compressTo(&buf, "gzip", func(w io.Writer) error {
		_, err := w.Write(raw)
		return err
	})
	if err != nil {
		return nil
	}
	return bytes.Clone(buf.Bytes()) // these are cached: without the room left for more
}

const maxGunzipPrealloc = 16 << 20 // 16 MiB cap against corrupt gzip ISIZE trailers

var gunzipPool sync.Pool

var gunzipCopyBufPool = sync.Pool{New: func() any {
	b := make([]byte, 32*1024)
	return &b
}}

func acquireGzipReader(r io.Reader) (*gzip.Reader, error) {
	if v := gunzipPool.Get(); v != nil {
		gr := v.(*gzip.Reader)
		if err := gr.Reset(r); err != nil {
			return nil, err
		}
		return gr, nil
	}
	return gzip.NewReader(r)
}

func releaseGzipReader(gr *gzip.Reader, ok bool) {
	if gr == nil {
		return
	}
	_ = gr.Close()
	if ok {
		gunzipPool.Put(gr)
	}
}

func writeGunzipped(w io.Writer, gz []byte) (int64, error) {
	gr, err := acquireGzipReader(bytes.NewReader(gz))
	if err != nil {
		return 0, err
	}
	ok := false
	defer func() { releaseGzipReader(gr, ok) }()
	bp := gunzipCopyBufPool.Get().(*[]byte)
	defer gunzipCopyBufPool.Put(bp)
	n, err := io.CopyBuffer(w, gr, *bp)
	if err != nil {
		return n, err
	}
	ok = true
	return n, nil
}

func gunzipBytes(gz []byte) []byte {
	if len(gz) == 0 {
		return nil
	}
	gr, err := acquireGzipReader(bytes.NewReader(gz))
	if err != nil {
		return nil
	}
	ok := false
	defer func() { releaseGzipReader(gr, ok) }()
	var buf bytes.Buffer
	if len(gz) >= 18 {
		if hint := binary.LittleEndian.Uint32(gz[len(gz)-4:]); hint > 0 {
			if hint > maxGunzipPrealloc {
				hint = maxGunzipPrealloc
			}
			buf.Grow(int(hint) + bytes.MinRead)
		}
	}
	if _, err := buf.ReadFrom(gr); err != nil {
		return nil
	}
	ok = true
	return buf.Bytes()
}

func sendPrecompressedJSON(q *xreq, res *xres, raw, gz []byte, maxAgeSec int) {
	sendPrecompressedJSONWithETag(q, res, raw, gz, "", "", maxAgeSec)
}

func sendPrecompressedJSONWithETag(q *xreq, res *xres, raw, gz []byte, etagRaw, etagGz string, maxAgeSec int) {
	res.h.Set("Cache-Control", fmt.Sprintf("public, max-age=%d", maxAgeSec))
	res.setContentType("application/json; charset=utf-8")
	res.vary("Accept-Encoding")
	if len(gz) > 0 && strings.Contains(strings.ToLower(q.header("Accept-Encoding")), "gzip") {
		if etagGz != "" {
			res.h.Set("ETag", etagGz)
		}
		res.h.Set("Content-Encoding", "gzip")
		res.send(gz)
		return
	}
	if len(raw) == 0 && len(gz) > 0 && etagRaw != "" {
		suppressETag := res.noETag || hasNoStoreCacheControl(res.h)
		if suppressETag {
			res.h.Del("ETag")
		} else {
			res.h.Set("ETag", etagRaw)
		}
		if !suppressETag && res.fresh() {
			res.status = 304
			res.h.Del("Content-Type")
			res.h.Del("Content-Length")
			res.h.Del("Transfer-Encoding")
			res.end(nil)
			return
		}
		if res.req.method == "HEAD" {
			res.end(nil)
			return
		}
		if !res.ended {
			res.gunzipBody = gz
			res.ended = true
		}
		return
	}
	if len(raw) == 0 && len(gz) > 0 {
		raw = gunzipBytes(gz)
	}
	if etagRaw != "" {
		res.h.Set("ETag", etagRaw)
	}
	res.send(raw)
}

var (
	railRoutesCache    precompressedCache
	railRoutesEncCache precompressedCache
	busRoutesCache     precompressedCache
	busRoutesEncCache  precompressedCache
	linesCache         precompressedCache
)

// encodePolyline5 encodes [lat, lon] pairs using the Google Encoded Polyline
// Algorithm (1e5 precision, ~1.1 m), cutting raw JSON size by ~75% vs arrays.
func encodePolyline5(pts [][2]float64) string {
	var b strings.Builder
	b.Grow(len(pts) * 4)
	encodeDelta := func(v int64) {
		v <<= 1
		if v < 0 {
			v = ^v
		}
		for v >= 0x20 {
			b.WriteByte(byte((0x20 | (v & 0x1f)) + 63))
			v >>= 5
		}
		b.WriteByte(byte(v + 63))
	}
	var prevLat, prevLon int64
	for _, p := range pts {
		lat := int64(math.Round(p[0] * 1e5))
		lon := int64(math.Round(p[1] * 1e5))
		encodeDelta(lat - prevLat)
		encodeDelta(lon - prevLon)
		prevLat = lat
		prevLon = lon
	}
	return b.String()
}

func buildRailRoutesJSONMode(ops []operatorInfo, loaded []*rtCatalogOp, encoded bool) []byte {
	lines := []any{}
	dedup := getBusDedupSnapshotFor(ops, loaded)
	for i, info := range ops {
		op := loaded[i]
		if op == nil {
			continue
		}
		tol := railRouteTolerance
		if info.ID == gencatBusAgencyID {
			tol = gencatBusRouteTolerance
		}
		for _, r := range op.Lines {
			disp := r.displayCode()
			mode := routeModeFor(info, disp)
			prof := op.Profiles[r.Code]
			if mode == "bus" && dedup.isSuppressed(info.ID, r.Code) {
				continue
			}
			if prof == nil || len(prof.Directions) == 0 {
				continue
			}
			d := prof.Directions[0]
			if d.pathLen() < 2 {
				continue
			}
			pts := snapToGrid(simplifyPath(d.path(), tol), railRouteGrid)
			var color any
			if r.Color != "" {
				color = r.Color
			}
			if encoded {
				lines = append(lines, O(
					"lineRef", info.ID+":"+r.Code,
					"agencyId", info.ID,
					"code", disp,
					"mode", mode,
					"color", color,
					"fromStops", d.GeometryFromStops && !d.GeometryByRoad,
					"enc", encodePolyline5(pts),
				))
			} else {
				path := make([][2]float64, len(pts))
				for j, p := range pts {
					path[j] = [2]float64{round5(p[0]), round5(p[1])}
				}
				lines = append(lines, O(
					"lineRef", info.ID+":"+r.Code,
					"agencyId", info.ID,
					"code", disp,
					"mode", mode,
					"color", color,
					// The path joins the stations when the timetable has no shape.
					"fromStops", d.GeometryFromStops && !d.GeometryByRoad,
					"path", path,
				))
			}
		}
	}
	return toJSON(O("success", true, "lines", lines))
}

func (s *Server) hRailRoutes(q *xreq, res *xres) error {
	ops := lineOperators()
	key, loaded := railRoutesCatalogKey(ops)
	encoded := qv(q, "enc") == "1"
	cache := &railRoutesCache
	if encoded {
		cache = &railRoutesEncCache
	}
	cache.serve(s, q, res, key, railRouteCacheTTL, 120, func() []byte {
		return buildRailRoutesJSONMode(ops, loaded, encoded)
	})
	return nil
}

type busRouteEntry struct {
	id        string
	code      string
	name      string
	color     string
	primary   [][2]float64
	secondary [][2]float64
}

func anyToLatLonPairs(v any) [][2]float64 {
	if v == nil {
		return nil
	}
	if pts, ok := v.([][2]float64); ok {
		out := make([][2]float64, 0, len(pts))
		for _, p := range pts {
			if !math.IsNaN(p[0]) && !math.IsInf(p[0], 0) && !math.IsNaN(p[1]) && !math.IsInf(p[1], 0) {
				out = append(out, p)
			}
		}
		return out
	}
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil
	}
	out := make([][2]float64, 0, len(arr))
	for _, item := range arr {
		switch p := item.(type) {
		case []any:
			if len(p) < 2 {
				continue
			}
			lat, okLat := toFiniteFloat64(p[0])
			lon, okLon := toFiniteFloat64(p[1])
			if okLat && okLon {
				out = append(out, [2]float64{lat, lon})
			}
		case [2]float64:
			if !math.IsNaN(p[0]) && !math.IsInf(p[0], 0) && !math.IsNaN(p[1]) && !math.IsInf(p[1], 0) {
				out = append(out, p)
			}
		case *Obj:
			if p == nil {
				continue
			}
			latVal := p.Get("lat")
			if isNullish(latVal) {
				latVal = p.Get("Latitude")
			}
			lonVal := p.Get("lon")
			if isNullish(lonVal) {
				lonVal = p.Get("Longitude")
			}
			lat, okLat := toFiniteFloat64(latVal)
			lon, okLon := toFiniteFloat64(lonVal)
			if okLat && okLon {
				out = append(out, [2]float64{lat, lon})
			}
		}
	}
	return out
}

func toFiniteFloat64(v any) (float64, bool) {
	if isNullish(v) {
		return 0, false
	}
	f := parseFloatJS(v)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func buildBusRoutesJSONMode(entries []busRouteEntry, encoded bool) []byte {
	lines := make([]any, 0, len(entries))
	for _, e := range entries {
		if len(e.primary) < 2 && len(e.secondary) < 2 {
			continue
		}
		if encoded {
			var enc any
			if len(e.primary) >= 2 {
				enc = encodePolyline5(e.primary)
			}
			var secEnc any
			if len(e.secondary) >= 2 {
				secEnc = encodePolyline5(e.secondary)
			}
			lines = append(lines, O(
				"id", e.id,
				"code", e.code,
				"name", e.name,
				"color", e.color,
				"enc", enc,
				"secondaryEnc", secEnc,
			))
		} else {
			var coords any
			if len(e.primary) >= 2 {
				pts := make([]any, len(e.primary))
				for i, p := range e.primary {
					pts[i] = []any{round5(p[0]), round5(p[1])}
				}
				coords = pts
			}
			var secCoords any
			if len(e.secondary) >= 2 {
				pts := make([]any, len(e.secondary))
				for i, p := range e.secondary {
					pts[i] = []any{round5(p[0]), round5(p[1])}
				}
				secCoords = pts
			}
			lines = append(lines, O(
				"id", e.id,
				"code", e.code,
				"name", e.name,
				"color", e.color,
				"coords", coords,
				"secondaryCoords", secCoords,
			))
		}
	}
	return toJSON(O("success", true, "lines", lines))
}

type busRouteSource struct {
	id             string
	code           string
	name           string
	color          string
	tmpl           *Obj
	primaryRoute   *Obj
	secondaryRoute *Obj
}

func rawCoordsLen(v any) int {
	switch arr := v.(type) {
	case []any:
		return len(arr)
	case [][2]float64:
		return len(arr)
	}
	return 0
}

func busRoutesCatalogKey(s *Server) (string, []busRouteSource) {
	var allLines []any
	if s.registry != nil {
		_ = tryJS(func() { allLines = s.registry.getAllLines() })
	}

	sources := make([]busRouteSource, 0, len(allLines))
	var keyBuf strings.Builder
	var trackerPtr any
	if s.w != nil {
		trackerPtr = s.w.tracker
	}
	fmt.Fprintf(&keyBuf, "%p:%d|", trackerPtr, len(allLines))

	for _, x := range allLines {
		l, _ := x.(*Obj)
		if l == nil {
			continue
		}
		_ = tryJS(func() {
			id := jsString(l.Get("id"))
			if id == "" {
				return
			}
			r, rerr := s.registry.getTrackerForLine(id)
			if rerr != nil || r == nil || r.Tracker == nil {
				return
			}
			code := jsString(or(l.Get("code"), "L"+id))
			name := jsTrim(jsString(l.Get("name")))
			color := jsString(or(l.Get("color"), "#009485"))

			var tmpl, primaryRoute, secondaryRoute *Obj
			var primaryLen, secondaryLen int
			if tmpl = r.Tracker.staticTemplate(r.LineID + "_both"); tmpl != nil {
				if c := jsString(tmpl.Get("code")); c != "" {
					code = c
				}
				if n := jsTrim(jsString(tmpl.Get("name"))); n != "" {
					name = n
				}
				if col := jsString(tmpl.Get("color")); col != "" {
					color = col
				}
				primaryLen = rawCoordsLen(tmpl.Get("coords"))
				secondaryLen = rawCoordsLen(tmpl.Get("secondaryCoords"))
			} else {
				routes := r.Tracker.routes(r.LineID)
				if len(routes) > 0 && routes[0] != nil {
					primaryRoute = routes[0]
					primaryLen = rawCoordsLen(primaryRoute.Get("coords"))
				}
				if len(routes) > 1 && routes[1] != nil {
					secondaryRoute = routes[1]
					secondaryLen = rawCoordsLen(secondaryRoute.Get("coords"))
				}
			}

			if primaryLen < 2 && secondaryLen < 2 {
				return
			}
			sources = append(sources, busRouteSource{
				id:             id,
				code:           code,
				name:           name,
				color:          color,
				tmpl:           tmpl,
				primaryRoute:   primaryRoute,
				secondaryRoute: secondaryRoute,
			})
			fmt.Fprintf(&keyBuf, "%s:%s:%s:%s:%p:%p:%p:%d:%d|",
				id, code, name, color, tmpl, primaryRoute, secondaryRoute, primaryLen, secondaryLen)
		})
	}

	return keyBuf.String(), sources
}

func resolveBusRouteEntries(sources []busRouteSource) []busRouteEntry {
	entries := make([]busRouteEntry, 0, len(sources))
	for _, src := range sources {
		var primary, secondary [][2]float64
		if src.tmpl != nil {
			primary = anyToLatLonPairs(src.tmpl.Get("coords"))
			secondary = anyToLatLonPairs(src.tmpl.Get("secondaryCoords"))
		} else {
			if src.primaryRoute != nil {
				primary = anyToLatLonPairs(polylinePairs(src.primaryRoute))
			}
			if src.secondaryRoute != nil {
				secondary = anyToLatLonPairs(polylinePairs(src.secondaryRoute))
			}
		}
		if len(primary) < 2 && len(secondary) < 2 {
			continue
		}
		entries = append(entries, busRouteEntry{
			id:        src.id,
			code:      src.code,
			name:      src.name,
			color:     src.color,
			primary:   primary,
			secondary: secondary,
		})
	}
	return entries
}

// hBusRoutes serves static route geometry for every trackable Mataró bus line
// in a single cached, precompressed response (GET /api/network/bus-routes[?enc=1]).
// Lines whose geometry is unavailable during startup are skipped without
// failing the response.
func (s *Server) hBusRoutes(q *xreq, res *xres) error {
	key, sources := busRoutesCatalogKey(s)
	encoded := qv(q, "enc") == "1"
	cache := &busRoutesCache
	if encoded {
		cache = &busRoutesEncCache
	}
	cache.serve(s, q, res, key, railRouteCacheTTL, 120, func() []byte {
		return buildBusRoutesJSONMode(resolveBusRouteEntries(sources), encoded)
	})
	return nil
}

func round5(v float64) float64 { return math.Round(v*1e5) / 1e5 }

// snapToGrid moves every point to the nearest multiple of step hundred-thousandths
// of a degree, and drops those that land on the one before. A path that would be
// left without a line keeps its own points.
func snapToGrid(pts [][2]float64, step float64) [][2]float64 {
	snap := func(v float64) float64 { return math.Round(v*1e5/step) * step / 1e5 }
	out := make([][2]float64, 0, len(pts))
	for _, p := range pts {
		q := [2]float64{snap(p[0]), snap(p[1])}
		if len(out) == 0 || out[len(out)-1] != q {
			out = append(out, q)
		}
	}
	if len(out) < 2 {
		return pts
	}
	return out
}

// simplifyPath is Douglas-Peucker on [lat, lon] points, with distances in
// degrees and longitude scaled by cos(latitude) so the tolerance is the
// same north-south and east-west. The first and last points are kept.
func simplifyPath(pts [][2]float64, tol float64) [][2]float64 {
	if len(pts) < 3 {
		return pts
	}
	k := math.Cos(pts[0][0] * math.Pi / 180)
	keep := make([]bool, len(pts))
	keep[0], keep[len(pts)-1] = true, true
	kept := 2
	type span struct{ a, b int }
	stack := []span{{0, len(pts) - 1}}
	for len(stack) > 0 {
		sp := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		ax, ay := pts[sp.a][1]*k, pts[sp.a][0]
		bx, by := pts[sp.b][1]*k, pts[sp.b][0]
		dx, dy := bx-ax, by-ay
		l2 := dx*dx + dy*dy
		far, best := -1.0, -1
		for i := sp.a + 1; i < sp.b; i++ {
			px, py := pts[i][1]*k, pts[i][0]
			var d float64
			if l2 == 0 {
				d = math.Hypot(px-ax, py-ay)
			} else {
				t := math.Max(0, math.Min(1, ((px-ax)*dx+(py-ay)*dy)/l2))
				d = math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
			}
			if d > far {
				far, best = d, i
			}
		}
		if best >= 0 && far > tol {
			keep[best] = true
			kept++
			stack = append(stack, span{sp.a, best}, span{best, sp.b})
		}
	}
	out := make([][2]float64, 0, kept) // exact: these paths stay in memory
	for i, p := range pts {
		if keep[i] {
			out = append(out, p)
		}
	}
	return out
}
