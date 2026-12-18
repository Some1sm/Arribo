package main

import (
	"context"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"
)

func reqContext(q *xreq) context.Context {
	if q != nil && q.r != nil {
		return q.r.Context()
	}
	return context.Background()
}

func singleflightDo[K comparable](
	s *Server,
	ctx context.Context,
	flights *map[K]*singleflight,
	key K,
	fn func(flightCtx context.Context) (any, error),
) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if *flights == nil {
		*flights = map[K]*singleflight{}
	}
	f, ok := (*flights)[key]
	if !ok {
		flightCtx, cancel := context.WithCancel(context.Background())
		f = &singleflight{
			done:    make(chan struct{}),
			waiters: 1,
			cancel:  cancel,
		}
		(*flights)[key] = f
		s.w.spawn(func() {
			defer func() {
				cancel()
				if (*flights)[key] == f {
					delete(*flights, key)
				}
				close(f.done)
			}()
			f.val, f.err = fn(flightCtx)
		})
	} else {
		f.waiters++
	}
	var canceled bool
	s.w.await(func() {
		select {
		case <-f.done:
		case <-ctx.Done():
			canceled = true
		}
	})
	f.waiters--
	if canceled {
		if f.waiters == 0 {
			if (*flights)[key] == f {
				delete(*flights, key)
			}
			f.cancel()
		}
		return nil, ctx.Err()
	}
	return f.val, f.err
}

func (s *Server) singleflightQuery(ctx context.Context, key, op string, args any, timeoutMs float64) (any, error) {
	return singleflightDo(s, ctx, &s.queryFlights, key, func(flightCtx context.Context) (any, error) {
		return s.historyQuery(flightCtx, op, args, timeoutMs)
	})
}

func (s *Server) storeOperatorCache(key string, data any, at float64) {
	if s.operatorCache == nil {
		s.operatorCache = newJSMap()
	}
	s.operatorCache.Set(key, &cachedData{data: data, timestamp: at})
	if s.operatorCache.Len() > 64 {
		s.operatorCache.DeleteOldest()
	}
}

// ---------------------------------------------------------------- dispatch

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target := r.RequestURI
	if target == "" {
		target = r.URL.RequestURI()
	}
	pathname, rawQuery, _ := splitTarget(target)
	q := &xreq{r: r, method: r.Method, url: target, pathname: pathname, start: time.Now()}
	q.ip = requestIP(r, s.trust)
	res := newXres(w, q)

	setSecurityHeaders(res.h)
	if q.pathname == "/mcp" {
		s.handleMCP(q, res)
		return
	}
	if res.cors() {
		_ = res.flush()
		return
	}
	if q.method == "GET" || q.method == "HEAD" {
		if kind := probeRoute(q.pathname); kind != "" {
			res.compress = true
			s.serveProbe(kind, res)
			_ = res.flush()
			return
		}
	}
	isAPI := useMatches("/api", q.pathname)
	if isAPI {
		if retry := s.limiter.allow(q.method, q.pathname, clientKey(q.ip)); retry > 0 {
			res.h.Set("Retry-After", itoa(retry))
			res.h.Set("Cache-Control", "no-store")
			res.status = 429
			res.json(O("success", false, "error", "Too many requests; retry shortly."))
			_ = res.flush()
			return
		}
	}
	if q.method != "GET" && q.method != "HEAD" {
		res.status = 405
		res.json(O("success", false, "error", "Method Not Allowed: This transit service is strictly read-only."))
		_ = res.flush()
		return
	}
	q.query = parseQuery(rawQuery)

	if handled, err := s.serveStatic(q, res); handled {
		if err != nil {
			s.w.mu.Lock()
			s.errorHandler(q, res, err)
			s.w.mu.Unlock()
		}
		_ = res.flush()
		return
	}

	func() {
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		s.dispatch(q, res, isAPI)
	}()

	if res.sse != nil {
		s.fleet.serve(res)
		return
	}
	if err := res.flush(); err != nil {
		return
	}
	if q.apiLogged {
		rp := q.routePath
		if rp == "/api/health" || rp == "/api/ready" || rp == "/api/fleet/events" {
			return
		}
		var route any = "unmatched"
		if rp != nil {
			route = rp
		}
		consoleLog(toJSON(O(
			"event", "http_request",
			"requestId", q.requestID,
			"route", route,
			"status", float64(res.status),
			"durationMs", jsRound(float64(time.Since(q.start).Nanoseconds())/1e6),
		)))
	}
}

// dispatch walks the in-world middleware and route stack.
func (s *Server) dispatch(q *xreq, res *xres, isAPI bool) {
	if isAPI {
		q.requestID = randomUUID()
		res.h.Set("X-Request-ID", q.requestID)
		q.apiLogged = true
	}
	if err := s.runRoutes(q, res); err != nil {
		s.errorHandler(q, res, err)
	}
}

func (s *Server) serveStatic(q *xreq, res *xres) (bool, error) {
	versioned := q.query.Get("v") != ""
	r := res.sendPipe(q.pathname, sendOptions{
		root:     s.publicDir,
		maxAgeMs: 5 * 60 * 1000,
		onHeaders: func(res *xres, p string) {
			if strings.HasSuffix(p, ".html") || strings.HasSuffix(p, "sw.js") {
				res.h.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
				res.h.Set("Pragma", "no-cache")
				res.h.Set("Expires", "0")
			} else if versioned && (strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".css")) {
				res.h.Set("Cache-Control", "public, max-age=31536000, immutable")
			}
		},
		directory: directoryRedirect,
	})
	if r.err != nil {
		if r.file || r.err.status >= 500 {
			return true, r.err
		}
		return false, nil
	}
	// Static files are compressed like API responses (gzip/br by
	// Accept-Encoding, compressible types of 1 KiB or more). Only a full 200
	// body: a 206 range is a byte slice of the uncompressed file, and a 304
	// or HEAD has no body.
	if r.file && res.file != nil && res.status == 200 {
		res.compress = true
	}
	return r.file || r.dir, nil
}

func (s *Server) runRoutes(q *xreq, res *xres) error {
	try := func(e *routeEntry) (bool, error) {
		for _, rt := range e.paths {
			params, ok, perr := rt.matchPath(q.pathname)
			if perr != nil {
				return true, perr
			}
			if !ok {
				continue
			}
			if !e.all && q.method != "GET" && q.method != "HEAD" {
				return false, nil
			}
			q.params = params
			q.routePath = e.label
			herr := s.runHandler(e, q, res)
			if herr == errNext {
				return false, nil
			}
			return true, herr
		}
		return false, nil
	}
	if done, err := try(s.sseRoute); done {
		return err
	}
	res.compress = true
	for _, e := range s.routes {
		if done, err := try(e); done {
			return err
		}
	}
	return nil
}

func (s *Server) runHandler(e *routeEntry, q *xreq, res *xres) (err error) {
	var herr error
	if perr := tryJS(func() { herr = e.handler(q, res) }); perr != nil {
		return perr
	}
	return herr
}

func (s *Server) errorHandler(q *xreq, res *xres, err error) {
	if res.headersSent() {
		return
	}
	var he *httpErr
	if errors.As(err, &he) {
		if he.status >= 400 && he.status < 500 {
			res.status = he.status
			res.json(O("success", false, "error", "Bad request"))
			return
		}
		if he.status >= 500 {
			res.status = he.status
			res.json(O("success", false, "error", "Service unavailable"))
			return
		}
	}
	s.sendInternalError(q, res, err, nil)
}

func (s *Server) sendInternalError(q *xreq, res *xres, err error, extra *Obj) {
	var route any = "unmatched"
	if q.routePath != nil {
		route = q.routePath
	}
	var rid any = Undefined
	if q.requestID != "" {
		rid = q.requestID
	}
	consoleError(toJSON(O("event", "http_error", "requestId", rid, "route", route, "errorType", errName(err))))
	res.status = 500
	res.json(O("success", false, "error", "Internal server error").Spread(extra))
}

var reNotFound = regexp.MustCompile(`(?i)not found`)

func (s *Server) handleRouteError(q *xreq, res *xres, err error) {
	if err != nil && reNotFound.MatchString(err.Error()) {
		res.status = 404
		res.json(O("success", false, "error", "Unknown line or stop"))
		return
	}
	s.sendInternalError(q, res, err, nil)
}

func (s *Server) resolveTrackerOr404(res *xres, lineID any) *lineResolution {
	var r *lineResolution
	var err error
	if perr := tryJS(func() { r, err = s.registry.getTrackerForLine(lineID) }); perr != nil || err != nil || r == nil || r.Tracker == nil {
		res.status = 404
		res.json(O("success", false, "error", "Unknown line"))
		return nil
	}
	return r
}

// ---------------------------------------------------------------- helpers

func qv(q *xreq, k string) any { return q.query.Get(k) }

func field(x any, k string) any {
	switch o := x.(type) {
	case *Obj:
		if o != nil {
			return o.Get(k)
		}
	case *reportEntry:
		if o != nil {
			return o.get(k)
		}
	}
	return Undefined
}

func spreadCopy(x any) *Obj {
	if o, ok := x.(*Obj); ok && o != nil {
		return o.Clone()
	}
	return O()
}

// spreadAny is { ...dst, ...src } for whatever src the worker returned.
func spreadAny(dst *Obj, src any) *Obj {
	switch x := src.(type) {
	case *reportEntry:
		if x != nil {
			x.spreadInto(dst)
		}
	case *Obj:
		dst.Spread(x)
	case []any:
		for i, v := range x {
			dst.Set(itoa(i), v)
		}
	case string:
		i := 0
		for _, r := range x {
			dst.Set(itoa(i), string(r))
			i++
		}
	}
	return dst
}

func isNumberValue(v any) bool {
	switch v.(type) {
	case float64, int, int64:
		return true
	}
	return false
}

func numberOr0(v any) float64 {
	n := jsNumber(v)
	if math.IsNaN(n) || n == 0 {
		return 0
	}
	return n
}

func objKeysLen(v any) int {
	switch x := v.(type) {
	case *Obj:
		return x.Len()
	case []any:
		return len(x)
	case string:
		return utf16Count(x)
	}
	return 0
}

func objsAny(list []*Obj) []any {
	out := make([]any, len(list))
	for i, o := range list {
		out[i] = o
	}
	return out
}

func (s *Server) calendarInfo() *Obj {
	now := nowMs()
	var info *Obj
	if err := tryJS(func() { info = s.w.tracker.getServiceCalendarInfo(now) }); err != nil || info == nil {
		return serviceCalendarInfoBase(now)
	}
	return info
}

// historyQuery runs a worker request with the server's lock released.
func (s *Server) historyQuery(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.historyQueryFn != nil {
		return s.historyQueryFn(ctx, op, args, timeoutMs)
	}
	var res any
	var err error
	s.w.await(func() { res, err = s.bridge.historyQuery(ctx, op, args, timeoutMs) })
	return res, err
}

// searchStreets is `await streetGeocoder.searchStreets(q, limit)`; a thrown
// error comes back as err.
func (s *Server) searchStreets(query string, limit int) ([]*Obj, error) {
	var catalog func() []*Obj
	if !streetGeocoder.hasCatalog() {
		stops := s.allStops()
		catalog = func() []*Obj { return stops }
	}
	var out []*Obj
	err := tryJS(func() { s.w.await(func() { out = streetGeocoder.searchStreets(query, limit, catalog) }) })
	return out, err
}

func (s *Server) allStops() []*Obj {
	m := s.w.tracker.allStopsMap
	out := make([]*Obj, 0, m.Len())
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		if o, ok := v.(*Obj); ok {
			out = append(out, o)
		}
	}
	return out
}
