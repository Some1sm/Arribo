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
	"encoding/hex"
	"fmt"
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
	railRouteCacheTTL       = 5 * time.Minute
	linesCacheTTL           = 2 * time.Minute
)

type precompressedCache struct {
	mu      sync.RWMutex
	key     string
	at      time.Time
	raw     []byte
	gz      []byte
	etagRaw string
	etagGz  string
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
	gw, err := gzip.NewWriterLevel(&buf, gzip.DefaultCompression)
	if err != nil {
		return nil
	}
	if _, err := gw.Write(raw); err != nil {
		return nil
	}
	if err := gw.Close(); err != nil {
		return nil
	}
	return buf.Bytes()
}

func gunzipBytes(gz []byte) []byte {
	gr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil
	}
	defer gr.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(gr); err != nil {
		return nil
	}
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

func railRoutesCatalogKey(ops []operatorInfo) (string, []*rtCatalogOp) {
	var b strings.Builder
	loaded := make([]*rtCatalogOp, len(ops))
	for i, info := range ops {
		v, ok := rtCatalog.Load(info.ID)
		if !ok {
			continue
		}
		op := v.(*rtCatalogOp)
		loaded[i] = op
		fmt.Fprintf(&b, "%s:%p:%d|", info.ID, op, len(op.Lines))
	}
	return b.String(), loaded
}

func buildRailRoutesJSON(ops []operatorInfo, loaded []*rtCatalogOp) []byte {
	return buildRailRoutesJSONMode(ops, loaded, false)
}

func buildRailRoutesJSONMode(ops []operatorInfo, loaded []*rtCatalogOp, encoded bool) []byte {
	lines := []any{}
	dedicatedBus := newDedicatedBusIndex()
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
			if info.ID == gencatBusAgencyID && isGencatBusDuplicate(disp, r.SubAgency, prof, dedicatedBus) {
				continue
			}
			if prof == nil || len(prof.Directions) == 0 {
				continue
			}
			if mode == "bus" && info.ID != gencatBusAgencyID {
				recordDedicatedBus(dedicatedBus, info.ID, disp, prof)
			}
			d := prof.Directions[0]
			if len(d.Geometry) < 2 {
				continue
			}
			pts := simplifyPath(d.Geometry, tol)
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
					"fromStops", d.GeometryFromStops,
					"enc", encodePolyline5(pts),
				))
			} else {
				path := make([]any, len(pts))
				for j, p := range pts {
					path[j] = []any{round5(p[0]), round5(p[1])}
				}
				lines = append(lines, O(
					"lineRef", info.ID+":"+r.Code,
					"agencyId", info.ID,
					"code", disp,
					"mode", mode,
					"color", color,
					// The path joins the stations when the timetable has no shape.
					"fromStops", d.GeometryFromStops,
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
	now := time.Now()
	encoded := qv(q, "enc") == "1"
	cache := &railRoutesCache
	if encoded {
		cache = &railRoutesEncCache
	}

	cache.mu.RLock()
	if (cache.gz != nil || cache.raw != nil) && cache.key == key && now.Sub(cache.at) <= railRouteCacheTTL {
		raw, gz, eRaw, eGz := cache.raw, cache.gz, cache.etagRaw, cache.etagGz
		cache.mu.RUnlock()
		sendPrecompressedJSONWithETag(q, res, raw, gz, eRaw, eGz, 120)
		return nil
	}
	cache.mu.RUnlock()

	var raw, gz []byte
	var eRaw, eGz string
	build := func() {
		raw = buildRailRoutesJSONMode(ops, loaded, encoded)
		gz = gzipBytes(raw)
		eRaw = weakETagBytes(raw)
		eGz = weakETagBytes(gz)
	}
	if s != nil && s.w != nil {
		s.w.await(build)
	} else {
		build()
	}
	storedRaw := raw
	if len(gz) > 0 {
		storedRaw = nil // keep only gzipped bytes in RAM; rare non-gzip clients decompress on the fly
	}
	cache.mu.Lock()
	cache.key = key
	cache.at = now
	cache.raw = storedRaw
	cache.gz = gz
	cache.etagRaw = eRaw
	cache.etagGz = eGz
	cache.mu.Unlock()

	sendPrecompressedJSONWithETag(q, res, raw, gz, eRaw, eGz, 120)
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

// hBusRoutes serves static route geometry for every trackable Mataró bus line
// in a single cached, precompressed response (GET /api/network/bus-routes[?enc=1]).
// Lines whose geometry is unavailable during startup are skipped without
// failing the response.
func (s *Server) hBusRoutes(q *xreq, res *xres) error {
	var allLines []any
	if s.registry != nil {
		_ = tryJS(func() { allLines = s.registry.getAllLines() })
	}

	entries := make([]busRouteEntry, 0, len(allLines))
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
			var primary, secondary [][2]float64
			code := jsString(or(l.Get("code"), "L"+id))
			name := jsTrim(jsString(l.Get("name")))
			color := jsString(or(l.Get("color"), "#009485"))

			if tmpl := r.Tracker.staticTemplate(r.LineID + "_both"); tmpl != nil {
				if c := jsString(tmpl.Get("code")); c != "" {
					code = c
				}
				if n := jsTrim(jsString(tmpl.Get("name"))); n != "" {
					name = n
				}
				if col := jsString(tmpl.Get("color")); col != "" {
					color = col
				}
				primary = anyToLatLonPairs(tmpl.Get("coords"))
				secondary = anyToLatLonPairs(tmpl.Get("secondaryCoords"))
			} else {
				routes := r.Tracker.routes(r.LineID)
				if len(routes) > 0 && routes[0] != nil {
					primary = anyToLatLonPairs(polylinePairs(routes[0]))
				}
				if len(routes) > 1 && routes[1] != nil {
					secondary = anyToLatLonPairs(polylinePairs(routes[1]))
				}
			}

			if len(primary) < 2 && len(secondary) < 2 {
				return
			}
			entries = append(entries, busRouteEntry{
				id:        id,
				code:      code,
				name:      name,
				color:     color,
				primary:   primary,
				secondary: secondary,
			})
			fmt.Fprintf(&keyBuf, "%s:%s:%d:%d|", id, color, len(primary), len(secondary))
		})
	}

	key := keyBuf.String()
	now := time.Now()
	encoded := qv(q, "enc") == "1"
	cache := &busRoutesCache
	if encoded {
		cache = &busRoutesEncCache
	}

	cache.mu.RLock()
	if (cache.gz != nil || cache.raw != nil) && cache.key == key && now.Sub(cache.at) <= railRouteCacheTTL {
		raw, gz, eRaw, eGz := cache.raw, cache.gz, cache.etagRaw, cache.etagGz
		cache.mu.RUnlock()
		sendPrecompressedJSONWithETag(q, res, raw, gz, eRaw, eGz, 120)
		return nil
	}
	cache.mu.RUnlock()

	var raw, gz []byte
	var eRaw, eGz string
	build := func() {
		raw = buildBusRoutesJSONMode(entries, encoded)
		gz = gzipBytes(raw)
		eRaw = weakETagBytes(raw)
		eGz = weakETagBytes(gz)
	}
	if s != nil && s.w != nil {
		s.w.await(build)
	} else {
		build()
	}
	storedRaw := raw
	if len(gz) > 0 {
		storedRaw = nil
	}
	cache.mu.Lock()
	cache.key = key
	cache.at = now
	cache.raw = storedRaw
	cache.gz = gz
	cache.etagRaw = eRaw
	cache.etagGz = eGz
	cache.mu.Unlock()

	sendPrecompressedJSONWithETag(q, res, raw, gz, eRaw, eGz, 120)
	return nil
}

func round5(v float64) float64 { return math.Round(v*1e5) / 1e5 }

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
			stack = append(stack, span{sp.a, best}, span{best, sp.b})
		}
	}
	out := make([][2]float64, 0, len(pts)/4+2)
	for i, p := range pts {
		if keep[i] {
			out = append(out, p)
		}
	}
	return out
}
