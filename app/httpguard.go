package main

// Ports of src/core/httpProtection.js, src/core/serviceStatus.js and
// src/core/http/boundedBody.js.

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// ---------------------------------------------------------------- headers

var cspHeader = strings.Join([]string{
	"default-src 'self'",
	"script-src 'self' https://unpkg.com/leaflet@1.9.4/dist/leaflet.js https://static.cloudflareinsights.com",
	"script-src-attr 'none'",
	"style-src 'self' 'unsafe-inline' https://unpkg.com/leaflet@1.9.4/dist/leaflet.css https://fonts.googleapis.com",
	"font-src 'self' https://fonts.gstatic.com",
	"img-src 'self' data: blob: https://*.basemaps.cartocdn.com https://unpkg.com/leaflet@1.9.4/dist/images/",
	"connect-src 'self' https://cloudflareinsights.com",
	"worker-src 'self'",
	"media-src 'self' blob: data:",
	"object-src 'none'",
	"base-uri 'self'",
	"frame-ancestors 'none'",
	"form-action 'self'",
}, "; ")

func setSecurityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", cspHeader)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("X-Frame-Options", "DENY")
}

// ---------------------------------------------------------------- trusted proxies

var reDigitsOnly = regexp.MustCompile(`^\d+$`)

// parseTrustedProxies is trustedProxies(): IP addresses or CIDRs, comma separated.
func parseTrustedProxies(value string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(value, ",") {
		entry := jsTrim(part)
		if entry == "" {
			continue
		}
		fields := strings.Split(entry, "/")
		addr, err := netip.ParseAddr(fields[0])
		if err != nil || addr.Zone() != "" || len(fields) > 2 {
			return nil, errors.New("TRUSTED_PROXIES must contain IP addresses or CIDRs")
		}
		bits := addr.BitLen()
		if len(fields) == 2 {
			n, err := strconv.Atoi(fields[1])
			if !reDigitsOnly.MatchString(fields[1]) || err != nil || n > bits {
				return nil, errors.New("TRUSTED_PROXIES must contain IP addresses or CIDRs")
			}
			bits = n
		}
		p, err := addr.Prefix(bits)
		if err != nil {
			return nil, errors.New("TRUSTED_PROXIES must contain IP addresses or CIDRs")
		}
		out = append(out, p)
	}
	return out, nil
}

func trustedAddr(trust []netip.Prefix, a netip.Addr) bool {
	for _, p := range trust {
		if p.Contains(a) {
			return true
		}
		// proxy-addr also matches IPv4-mapped IPv6 against IPv4 ranges.
		if a.Is4In6() && p.Addr().Is4() && p.Contains(a.Unmap()) {
			return true
		}
	}
	return false
}

// requestIP is Express req.ip: the socket address, or with a trust list the
// first untrusted address walking X-Forwarded-For from the right.
func requestIP(r *http.Request, trust []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		if _, parseErr := netip.ParseAddr(strings.TrimSpace(r.RemoteAddr)); parseErr == nil {
			host = strings.TrimSpace(r.RemoteAddr)
		} else {
			host = "unknown"
		}
	}
	if len(trust) == 0 {
		return host
	}
	addrs := []string{host}
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		parts := strings.Split(strings.Join(xff, ","), ",")
		for i := len(parts) - 1; i >= 0; i-- {
			if p := strings.TrimSpace(parts[i]); p != "" {
				addrs = append(addrs, p)
			}
		}
	}
	for i := 0; i < len(addrs)-1; i++ {
		a, err := netip.ParseAddr(addrs[i])
		if err != nil || !trustedAddr(trust, a) {
			return addrs[i]
		}
	}
	return addrs[len(addrs)-1]
}

// clientKey folds IPv4-mapped IPv6 to IPv4 and groups IPv6 clients by /64
// prefix so a single IPv6 allocation cannot exhaust the rate-limiter table.
func clientKey(ip string) string {
	key := ip
	if key == "" {
		return "unknown"
	}
	if a, err := netip.ParseAddr(key); err == nil {
		a = a.WithZone("").Unmap()
		if a.Is4() {
			return a.String()
		}
		if a.Is6() {
			p := netip.PrefixFrom(a, 64).Masked()
			return "[" + p.Addr().String() + "/64]"
		}
	}
	return key
}

// ---------------------------------------------------------------- rate limiter

type limiterState struct {
	until                                        float64
	total, analytics, mapped, geocode, fgcAccess int
}

type apiLimiter struct {
	mu             sync.Mutex
	windowMs       float64
	limit          int
	analyticsLimit int
	mapLimit       int
	geocodeLimit   int
	fgcAccessLimit int
	maxClients     int
	clients        map[string]*limiterState
	order          []string // insertion order, for the sweep
	lastSweep      float64
}

func envNumberOr(name string, def float64) float64 {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n := stringToNumber(v)
	if math.IsNaN(n) || n <= 0 {
		return def
	}
	return n
}

func newAPILimiter() *apiLimiter {
	analyticsDefault := 12.0
	if os.Getenv("BENCHMARK_MODE") == "true" {
		analyticsDefault = 120
	}
	return &apiLimiter{
		windowMs:       60000,
		limit:          120,
		analyticsLimit: int(envNumberOr("RATE_LIMIT_ANALYTICS_MAX", analyticsDefault)),
		mapLimit:       int(envNumberOr("RATE_LIMIT_MAP_MAX", 60)),
		geocodeLimit:   int(envNumberOr("RATE_LIMIT_GEOCODE_MAX", 30)),
		fgcAccessLimit: int(envNumberOr("RATE_LIMIT_FGC_ACCESS_MAX", 30)),
		maxClients:     10000,
		clients:        map[string]*limiterState{},
	}
}

var (
	reProbePath     = regexp.MustCompile(`(?i)^/(api/)?(health|ready)/?$`)
	reMapPath       = regexp.MustCompile(`(?i)^/(api/)?analytics/gps-gaps(/|$)`)
	reAnalyticsPath = regexp.MustCompile(`(?i)^/(api/)?(analytics|retards)(/|$)`)
	reGeocodePath   = regexp.MustCompile(`(?i)^/(api/)?geocode(/|$)`)
	reFgcAccessPath = regexp.MustCompile(`(?i)^/(api/)?fgc/accessibility(/|$)`)
)

// allow returns 0 when the request may proceed, else the Retry-After seconds.
func (l *apiLimiter) allow(method, pathname, key string) int {
	if (method != "GET" && method != "HEAD") || reProbePath.MatchString(pathname) {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := float64(nowMs())
	if now-l.lastSweep >= l.windowMs || (len(l.clients) >= l.maxClients && now-l.lastSweep >= 1000) {
		kept := l.order[:0]
		for _, k := range l.order {
			if st, ok := l.clients[k]; ok && st.until <= now {
				delete(l.clients, k)
				continue
			}
			if _, ok := l.clients[k]; ok {
				kept = append(kept, k)
			}
		}
		l.order = kept
		l.lastSweep = now
	}
	retry := func(until float64) int {
		return int(math.Max(1, math.Ceil((until-now)/1000)))
	}
	st := l.clients[key]
	if st == nil || st.until <= now {
		if st == nil && len(l.clients) >= l.maxClients {
			// Sweep expired entries first; if still full of active budgets, refuse
			// briefly instead of evicting active clients (prevents budget-reset flood).
			kept := l.order[:0]
			for _, k := range l.order {
				if cst, ok := l.clients[k]; ok && cst.until <= now {
					delete(l.clients, k)
					continue
				}
				if _, ok := l.clients[k]; ok {
					kept = append(kept, k)
				}
			}
			l.order = kept
			if len(l.clients) >= l.maxClients && len(l.order) > 0 {
				oldest := l.order[0]
				l.order = l.order[1:]
				delete(l.clients, oldest)
			}
		}
		if st == nil {
			l.order = append(l.order, key)
		}
		st = &limiterState{until: now + l.windowMs}
		l.clients[key] = st
	}
	isMap := reMapPath.MatchString(pathname)
	isAnalytics := !isMap && reAnalyticsPath.MatchString(pathname)
	isGeocode := reGeocodePath.MatchString(pathname)
	isFgcAccess := reFgcAccessPath.MatchString(pathname)
	if st.total >= l.limit || (isAnalytics && st.analytics >= l.analyticsLimit) || (isMap && st.mapped >= l.mapLimit) || (isGeocode && st.geocode >= l.geocodeLimit) || (isFgcAccess && st.fgcAccess >= l.fgcAccessLimit) {
		return retry(st.until)
	}
	st.total++
	if isAnalytics {
		st.analytics++
	}
	if isMap {
		st.mapped++
	}
	if isGeocode {
		st.geocode++
	}
	if isFgcAccess {
		st.fgcAccess++
	}
	return 0
}

// ---------------------------------------------------------------- serviceStatus

func serviceStatus(worker *Obj, reports any, catalogReady, shuttingDown, hasBeenReady bool, now float64) *Obj {
	age := func(v any) any {
		f, ok := toF(v)
		if ok && isFinite(f) && f > 0 && f <= now {
			return now - f
		}
		return nil
	}
	metrics := worker.ObjAt("metrics")
	upstream := metrics.ObjAt("upstream")
	fleetAge := age(upstream.Get("lastVehicleSuccessAt"))
	noticeAge := age(metrics.Get("noticesUpdatedAt"))
	canary := metrics.ObjAt("upstreamCanary")
	var canaryAge any = nil
	if canary != nil && truthy(canary.Get("checkedAt")) {
		canaryAge = age(canary.Get("checkedAt"))
	}
	canaryFailed := canary != nil && !truthy(canary.Get("ok")) && canaryAge != nil && canaryAge.(float64) < 15*60*1000
	fleetAnomaly := or(metrics.Get("fleetAnomaly"), nil)
	if isUndef(fleetAnomaly) {
		fleetAnomaly = nil
	}
	ready := catalogReady && truthy(worker.Get("isHealthy")) && truthy(worker.Get("isRunning")) && !shuttingDown
	degraded := fleetAge == nil || fleetAge.(float64) > 60000 || canaryFailed || truthy(fleetAnomaly)
	status := "ready"
	switch {
	case shuttingDown:
		status = "stopping"
	case !ready:
		if hasBeenReady || truthy(worker.Get("isWedged")) {
			status = "unhealthy"
		} else {
			status = "starting"
		}
	case degraded:
		status = "degraded"
	}
	var canaryOk, canaryErr, canaryAt any = nil, nil, nil
	if canary != nil {
		canaryOk = truthy(canary.Get("ok"))
		canaryErr = or(canary.Get("error"), nil)
		canaryAt = or(canary.Get("checkedAt"), nil)
	}
	return O(
		"ready", ready,
		"status", status,
		"fleet", O(
			"fetchAgeMs", fleetAge,
			"observationAgeMs", age(metrics.Get("lastObservationAt")),
			"fresh", fleetAge != nil && fleetAge.(float64) <= 60000,
			"anomaly", fleetAnomaly,
		),
		"arrivals", O("fetchAgeMs", age(upstream.Get("lastArrivalsSuccessAt"))),
		"notices", O("ageMs", noticeAge, "fresh", noticeAge != nil && noticeAge.(float64) <= 600000),
		"upstream", O("canaryOk", canaryOk, "canaryError", canaryErr, "canaryCheckedAt", canaryAt),
		"reports", reports,
	)
}

// ---------------------------------------------------------------- bounded body

const defaultMaxBodyBytes = 4 * 1024 * 1024

// readBoundedBytes reads at most maxBytes of raw bytes; a larger body is an error.
func readBoundedBytes(r io.Reader, maxBytes int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("upstream response larger than %d bytes", maxBytes)
	}
	return b, nil
}

// readBoundedBody reads at most maxBytes; a larger body is an error.
func readBoundedBody(r io.Reader, maxBytes int64) (string, error) {
	b, err := readBoundedBytes(r, maxBytes)
	if err != nil {
		return "", err
	}
	return nodeUTF8(b), nil
}
