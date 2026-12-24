package main

// Ports of src/core/geo/pedestrianRouter.js and src/core/geo/streetGeocoder.js.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/text/unicode/norm"
)

// ---------------------------------------------------------------- pedestrian router

type walkResult struct {
	distanceMeters  float64
	durationSeconds float64
	polyline        []any
	source          string
	approximate     bool
}

func (w *walkResult) toObj() *Obj {
	return O("distanceMeters", w.distanceMeters, "durationSeconds", w.durationSeconds,
		"polyline", w.polyline, "source", w.source, "approximate", w.approximate)
}

type walkCacheEntry struct {
	value   *walkResult // nil = provider failed
	expires float64
}

type walkFlight struct {
	done chan struct{}
	val  *walkResult
}

type pedestrianRouter struct {
	url, key string
	timeout  time.Duration
	maxEntry int
	mu       sync.Mutex
	cache    map[string]*walkCacheEntry
	order    []string
	pending  map[string]*walkFlight
	active   int
	failing  atomic.Int64 // the status last logged, 0 when it works
}

// answered logs when the service starts to refuse, and when it works again: the walks
// are straight lines in between.
func (pr *pedestrianRouter) answered(status int) {
	if old := pr.failing.Swap(int64(status)); old == int64(status) {
		return
	}
	if status != 0 {
		log.Printf("[Walks] The walking service answers HTTP %d: walks are straight lines until it works.", status)
	} else {
		log.Print("[Walks] The walking service works again.")
	}
}

var walkRouter = &pedestrianRouter{
	url:      walkServiceURL(os.Getenv("ORS_BASE_URL")),
	key:      os.Getenv("ORS_API_KEY"),
	timeout:  2500 * time.Millisecond,
	maxEntry: 256,
	cache:    map[string]*walkCacheEntry{},
	pending:  map[string]*walkFlight{},
}

// walkServiceURL is where the walking service is now: api.openrouteservice.org was
// shut down on 24 November 2026. The keys and the rest of the address are the same.
func walkServiceURL(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Hostname() == "api.openrouteservice.org" {
		return "https://api.heigit.org/openrouteservice" + strings.TrimSuffix(u.Path, "/")
	}
	return raw
}

type walkBudget struct{ remaining int }

var errInvalidWalk = errors.New("Invalid walking parameters")

func validLatLon(p []float64) bool {
	return len(p) == 2 && isFinite(p[0]) && isFinite(p[1]) && math.Abs(p[0]) <= 90 && math.Abs(p[1]) <= 180
}

func latLonArr(p []float64) []any { return []any{p[0], p[1]} }

func (pr *pedestrianRouter) cacheSet(key string, e *walkCacheEntry) {
	if _, ok := pr.cache[key]; ok {
		delete(pr.cache, key)
		for i, k := range pr.order {
			if k == key {
				pr.order = append(pr.order[:i:i], pr.order[i+1:]...)
				break
			}
		}
	}
	pr.dropExpired(float64(nowMs()))
	pr.cache[key] = e
	pr.order = append(pr.order, key)
	for len(pr.cache) > pr.maxEntry {
		oldest := pr.order[0]
		copy(pr.order, pr.order[1:])
		pr.order = pr.order[:len(pr.order)-1]
		delete(pr.cache, oldest)
	}
}

// dropExpired forgets the walks that would be asked for again anyway.
func (pr *pedestrianRouter) dropExpired(now float64) {
	pr.order = slices.DeleteFunc(pr.order, func(k string) bool {
		if pr.cache[k].expires > now {
			return false
		}
		delete(pr.cache, k)
		return true
	})
}

const streetWalkDetour = 1.25 // straight-line distance to estimated street walking distance

func approximateWalkLength(straightDistM, speed float64) (meters, seconds float64) {
	detourDistM := straightDistM * streetWalkDetour
	return jsRound(detourDistM), math.Ceil(detourDistM / speed * 60)
}

func buildApproximateWalk(from, to []float64, straightDistM, speed float64) *walkResult {
	meters, seconds := approximateWalkLength(straightDistM, speed)
	return &walkResult{
		distanceMeters:  meters,
		durationSeconds: seconds,
		polyline:        []any{latLonArr(from), latLonArr(to)},
		source:          "approximate",
		approximate:     true,
	}
}

// route returns the walking leg; from/to are [lat, lon].
func (pr *pedestrianRouter) route(ctx context.Context, from, to []float64, speed float64, budget *walkBudget) (*walkResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validLatLon(from) || !validLatLon(to) || !isFinite(speed) || speed <= 0 {
		return nil, errInvalidWalk
	}
	distance := distM(from[0], from[1], to[0], to[1])
	fallback := buildApproximateWalk(from, to, straightWalkM(from, to), speed)
	if pr.url == "" || distance < 1 {
		return fallback, nil
	}
	cacheKey := fmt.Sprintf("foot-walking:%.5f,%.5f->%.5f,%.5f", from[0], from[1], to[0], to[1])
	var result *walkResult
	pr.mu.Lock()
	if c, ok := pr.cache[cacheKey]; ok && c.expires > float64(nowMs()) {
		result = c.value
		pr.mu.Unlock()
	} else if fl, ok := pr.pending[cacheKey]; ok {
		pr.mu.Unlock()
		select {
		case <-fl.done:
			result = fl.val
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	} else {
		if budget.remaining <= 0 || pr.active >= 3 {
			pr.mu.Unlock()
			return fallback, nil
		}
		budget.remaining--
		pr.active++
		fl := &walkFlight{done: make(chan struct{})}
		pr.pending[cacheKey] = fl
		pr.mu.Unlock()
		var res *walkResult
		var canceledErr error
		func() {
			defer func() {
				pr.mu.Lock()
				defer pr.mu.Unlock()
				fl.val = res
				delete(pr.pending, cacheKey)
				pr.active--
				close(fl.done)
				if canceledErr == nil {
					ttl := 15000.0
					if res != nil {
						ttl = 3600000
					}
					pr.cacheSet(cacheKey, &walkCacheEntry{value: res, expires: float64(nowMs()) + ttl})
				}
			}()
			r, err := pr.fetchRoute(ctx, from, to)
			if err == nil {
				res = r
			} else if ctx.Err() != nil {
				canceledErr = ctx.Err()
			}
		}()
		if canceledErr != nil {
			return nil, canceledErr
		}
		result = res
	}
	if result == nil {
		return fallback, nil
	}
	cp := *result
	cp.durationSeconds = math.Max(result.durationSeconds, math.Ceil(result.distanceMeters/speed*60))
	return &cp, nil
}

func (pr *pedestrianRouter) fetchRoute(ctx context.Context, from, to []float64) (*walkResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	base, err := url.Parse(pr.url)
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, errors.New("Invalid ORS URL")
	}
	href := base.String()
	if base.Path == "" {
		href += "/"
	}
	endpoint := strings.TrimSuffix(href, "/") + "/v2/directions/foot-walking/geojson"
	backoffKey := "ors:" + upstreamHostKey(endpoint)
	if upstreamGuard.inCooldown(backoffKey) {
		return nil, errors.New("Walking provider unavailable")
	}
	body := toJSON(O("coordinates", []any{[]any{from[1], from[0]}, []any{to[1], to[0]}}))
	ctx, cancel := context.WithTimeout(ctx, pr.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if pr.key != "" {
		req.Header.Set("Authorization", pr.key)
	}
	resp, err := clientFor(base.Hostname(), "").Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		upstreamGuard.recordResponse(backoffKey, resp, upstreamBackoffConfig{
			Base: 15 * time.Second,
			Min:  5 * time.Second,
			Max:  5 * time.Minute,
		})
		pr.answered(resp.StatusCode)
		return nil, errors.New("Walking provider unavailable")
	}
	upstreamGuard.recordSuccess(backoffKey)
	pr.answered(0)
	text, err := readBoundedBody(resp.Body, 262144)
	if err != nil {
		return nil, errors.New("Walking response too large")
	}
	v, err := parseJSON([]byte(text))
	if err != nil {
		return nil, err
	}
	root, _ := v.(*Obj)
	features := root.Arr("features")
	if len(features) == 0 {
		return nil, errors.New("Invalid walking response")
	}
	feature, _ := features[0].(*Obj)
	summary := feature.ObjAt("properties").ObjAt("summary")
	geom := feature.ObjAt("geometry")
	coords := geom.Arr("coordinates")
	if geom.Get("type") != "LineString" || len(coords) < 2 {
		return nil, errors.New("Invalid walking response")
	}
	poly := make([]any, 0, len(coords))
	for _, c := range coords {
		p, ok := c.([]any)
		if !ok || len(p) < 2 || !numberIsFinite(p[0]) || !numberIsFinite(p[1]) {
			return nil, errors.New("Invalid walking response")
		}
		lon, lat := jsNumber(p[0]), jsNumber(p[1])
		if math.Abs(lon) > 180 || math.Abs(lat) > 90 {
			return nil, errors.New("Invalid walking response")
		}
		poly = append(poly, []any{lat, lon})
	}
	dist, dur := summary.Get("distance"), summary.Get("duration")
	if !numberIsFinite(dist) || jsNumber(dist) < 0 || !numberIsFinite(dur) || jsNumber(dur) < 0 {
		return nil, errors.New("Invalid walking response")
	}
	return &walkResult{
		distanceMeters:  math.Ceil(jsNumber(dist)),
		durationSeconds: math.Ceil(jsNumber(dur)),
		polyline:        poly,
		source:          "openrouteservice",
		approximate:     false,
	}, nil
}

// ---------------------------------------------------------------- street geocoder

const (
	nearestStopMaxRadiusM = 2000.0
	geocodeCacheMax       = 250
	geocodeCacheTTLms     = 3600 * 1000.0
)

type geocodeEntry struct {
	ts      float64
	results []*Obj
}

type streetGeocoderT struct {
	mu           sync.Mutex
	cache        map[string]*geocodeEntry
	order        []string
	stopsCatalog []*Obj
	catalogSet   bool
}

var streetGeocoder = &streetGeocoderT{cache: map[string]*geocodeEntry{}}

func (g *streetGeocoderT) setStopsCatalog(stops []*Obj) {
	g.mu.Lock()
	g.stopsCatalog = stops
	g.catalogSet = true
	g.mu.Unlock()
}

func (g *streetGeocoderT) hasCatalog() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.catalogSet
}

var reStopSuffix = jsRe(` - \d+$`)

// cleanStopName: (name || ”).replace(/ - \d+$/, ”).trim()
func cleanStopName(v any) string {
	return jsTrim(reStopSuffix.ReplaceAllString(strOr(v, ""), ""))
}

func stopLatLon(s *Obj) (float64, float64) {
	return parseFloatJS(coalesce(s.Get("lat"), s.Get("latitude"))), parseFloatJS(coalesce(s.Get("lon"), s.Get("longitude")))
}

func (g *streetGeocoderT) findNearestStop(lat, lon float64) *Obj {
	g.mu.Lock()
	cat := g.stopsCatalog
	g.mu.Unlock()
	var closest *Obj
	minD := math.Inf(1)
	for _, s := range cat {
		sLat, sLon := stopLatLon(s)
		if !isFinite(sLat) || !isFinite(sLon) {
			continue
		}
		d := distM(lat, lon, sLat, sLon)
		if d < minD {
			minD = d
			closest = O(
				"id", jsString(s.Get("id")),
				"name", cleanStopName(s.Get("name")),
				"lat", sLat,
				"lon", sLon,
				"directionText", or(s.Get("directionText"), ""),
				"distMeters", jsRound(d),
				"walkingMinutes", math.Max(1, jsRound(d/80)),
			)
		}
	}
	return closest
}

func sliceObjs(list []*Obj, limit int) []*Obj {
	if limit <= 0 {
		return []*Obj{}
	}
	if limit < len(list) {
		return append([]*Obj(nil), list[:limit]...)
	}
	return append([]*Obj(nil), list...)
}

// searchStreets queries Photon across Catalonia; errors yield an empty list.
func (g *streetGeocoderT) searchStreets(query string, limit int, catalog func() []*Obj) []*Obj {
	return g.searchFor(context.Background(), query, limit, catalog)
}

// photonPace keeps us a light user of a free public service.
var photonPace pace

var photonGap = 250 * time.Millisecond

const photonMaxWait = time.Second

// searchFor is searchStreets within the client's share (withAddressShare).
func (g *streetGeocoderT) searchFor(ask context.Context, query string, limit int, catalog func() []*Obj) []*Obj {
	rawQ := truncateGeocodeQuery(jsTrim(query))
	if utf16Count(rawQ) < 2 {
		return []*Obj{}
	}
	normKey := norm.NFD.String(jsLower(rawQ))
	normKey = strings.Map(func(r rune) rune {
		if r >= 0x300 && r <= 0x36f {
			return -1
		}
		return r
	}, normKey)
	g.mu.Lock()
	if c, ok := g.cache[normKey]; ok && float64(nowMs())-c.ts < geocodeCacheTTLms {
		res := sliceObjs(c.results, limit)
		g.mu.Unlock()
		return res
	}
	needCatalog := !g.catalogSet
	g.mu.Unlock()
	if needCatalog && catalog != nil {
		g.setStopsCatalog(catalog())
	}

	u := "https://photon.komoot.io/api/?q=" + encodeURIComponent(rawQ) + "&bbox=" + cataloniaPhotonBBox + "&limit=15"
	backoffKey := "photon:" + upstreamHostKey(u)
	if upstreamGuard.inCooldown(backoffKey) || !mayAskAddress(ask) || !photonPace.wait(photonGap, photonMaxWait) {
		return []*Obj{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1600*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return []*Obj{}
	}
	req.Header.Set("User-Agent", "ArriboTransit/1.0 (https://arribo.cat)")
	resp, err := defaultHTTPClient.Do(req)
	if err != nil {
		return []*Obj{}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		upstreamGuard.recordResponse(backoffKey, resp, upstreamBackoffConfig{
			Base: 15 * time.Second,
			Min:  5 * time.Second,
			Max:  5 * time.Minute,
		})
		return []*Obj{}
	}
	upstreamGuard.recordSuccess(backoffKey)
	text, err := readBoundedBody(resp.Body, 1<<20)
	if err != nil {
		return []*Obj{}
	}
	v, err := parseJSON([]byte(text))
	if err != nil {
		return []*Obj{}
	}
	data, ok := v.(*Obj)
	if !ok {
		if v == nil {
			return []*Obj{} // data.features on null throws
		}
	}
	features := data.Arr("features")
	results := []*Obj{}
	seen := map[string]bool{}
	for _, fv := range features {
		f, _ := fv.(*Obj)
		if f == nil {
			if fv == nil {
				return []*Obj{} // f.properties on null throws
			}
		}
		p := f.ObjAt("properties")
		if p == nil {
			p = O()
		}
		coords := f.ObjAt("geometry").Arr("coordinates")
		if len(coords) < 2 {
			continue
		}
		lon := jsNumber(coords[0])
		lat := jsNumber(coords[1])
		if !inCataloniaBBox(lat, lon) {
			continue
		}
		rawName := or(p.Get("name"), p.Get("street"))
		if !truthy(rawName) {
			continue
		}
		rn, isStr := rawName.(string)
		if !isStr {
			continue
		}
		cleanName := jsTrim(rn)
		if cleanName == "" {
			continue
		}
		city := ""
		for _, k := range []string{"city", "locality", "district", "county"} {
			if s, ok := p.Get(k).(string); ok {
				if trimmed := jsTrim(s); trimmed != "" {
					city = trimmed
					break
				}
			}
		}
		dedupe := jsLower(cleanName) + "_" + jsLower(city)
		if seen[dedupe] {
			continue
		}
		seen[dedupe] = true
		nearest := g.findNearestStop(lat, lon)
		if nearest != nil && nearest.Num("distMeters") > nearestStopMaxRadiusM {
			nearest = nil
		}
		subtitle := "Carrer"
		if city != "" {
			subtitle = "Carrer • " + city
		}
		if nearest != nil {
			subtitle = "A " + jsString(nearest.Get("distMeters")) + "m de parada " + nearest.Str("name") + " (" + jsString(nearest.Get("walkingMinutes")) + " min a peu)"
		}
		idPart := p.Get("osm_id")
		if !truthy(idPart) {
			idPart = jsRound(lat * 10000)
		}
		var nearestV any = nil
		if nearest != nil {
			nearestV = nearest
		}
		results = append(results, O(
			"type", "street",
			"isStreet", true,
			"id", "street_"+jsString(idPart),
			"name", cleanName,
			"cityName", city,
			"lat", jsRound(lat*100000)/100000,
			"lon", jsRound(lon*100000)/100000,
			"subtitle", subtitle,
			"nearestStop", nearestV,
		))
	}
	g.mu.Lock()
	if len(g.cache) >= geocodeCacheMax && len(g.order) > 0 {
		delete(g.cache, g.order[0])
		copy(g.order, g.order[1:])
		g.order[len(g.order)-1] = ""
		g.order = g.order[:len(g.order)-1]
	}
	if _, exists := g.cache[normKey]; !exists {
		g.order = append(g.order, normKey)
	} else {
		found := false
		for i, k := range g.order {
			if k == normKey {
				copy(g.order[i:], g.order[i+1:])
				g.order[len(g.order)-1] = normKey
				found = true
				break
			}
		}
		if !found {
			g.order = append(g.order, normKey)
		}
	}
	g.cache[normKey] = &geocodeEntry{ts: float64(nowMs()), results: results}
	g.mu.Unlock()
	return sliceObjs(results, limit)
}

// utf16Count is a JavaScript string's .length.
func utf16Count(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// encodeURIComponent escapes everything except A-Z a-z 0-9 - _ . ! ~ * ' ( ).
func encodeURIComponent(s string) string {
	const unreserved = "-_.!~*'()"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte(unreserved, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte("0123456789ABCDEF"[c>>4])
		b.WriteByte("0123456789ABCDEF"[c&15])
	}
	return b.String()
}
