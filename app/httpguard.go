package main

// Ports of src/core/httpProtection.js, src/core/serviceStatus.js,
// src/core/http/boundedBody.js and src/core/http/verifiedTls.js.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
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

// ---------------------------------------------------------------- outbound TLS

var chainRepairHosts = map[string]bool{"mataro.avanzagrupo.com": true}

var (
	repairMu     sync.Mutex
	repairClient *http.Client
)

var (
	errBlockedOutboundAddress = errors.New("refused connection to non-public address")
	cgnatPrefix               = netip.MustParsePrefix("100.64.0.0/10")
	thisNetPrefix             = netip.MustParsePrefix("0.0.0.0/8")
)

// isBlockedOutboundIP reports whether ip is non-public (loopback, private,
// link-local, multicast, unspecified, CGNAT, or scoped) and must not be dialed
// by outbound HTTP clients.
func isBlockedOutboundIP(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return true
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || !ip.IsGlobalUnicast() {
		return true
	}
	return cgnatPrefix.Contains(ip) || thisNetPrefix.Contains(ip)
}

// isBlockedOutboundIPAllowPrivate permits loopback and RFC1918/ULA private IPs
// for an explicitly allowlisted host while still blocking link-local (including
// cloud metadata 169.254.169.254), multicast, unspecified, CGNAT, and scoped IPs.
func isBlockedOutboundIPAllowPrivate(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return true
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() {
		return false
	}
	return isBlockedOutboundIP(ip)
}

// newSafeDialContext wraps dialer so every outbound TCP dial resolves the host
// once, refuses any non-public IP, and dials the validated IP directly (which
// also prevents DNS rebinding between resolution and connect).
func newSafeDialContext(dialer *net.Dialer, lookup func(context.Context, string, string) ([]netip.Addr, error)) func(context.Context, string, string) (net.Conn, error) {
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	}
	return newSafeDialContextWithDial(dialer.DialContext, lookup)
}

func newSafeDialContextWithDial(dialFn func(context.Context, string, string) (net.Conn, error), lookup func(context.Context, string, string) ([]netip.Addr, error)) func(context.Context, string, string) (net.Conn, error) {
	return newSafeDialContextWithPolicy(dialFn, lookup, func(host, port string, ip netip.Addr) bool {
		return isBlockedOutboundIP(ip)
	})
}

// newSafeDialContextForPrivateHost behaves like newSafeDialContext, except dials
// matching the exact allowedHost and allowedPort may resolve to loopback or
// RFC1918/ULA private IPs (link-local/metadata and all other hosts/ports remain blocked).
func newSafeDialContextForPrivateHost(dialer *net.Dialer, lookup func(context.Context, string, string) ([]netip.Addr, error), allowedHost, allowedPort string) func(context.Context, string, string) (net.Conn, error) {
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	}
	return newSafeDialContextWithPolicy(dialer.DialContext, lookup, func(host, port string, ip netip.Addr) bool {
		if allowedHost != "" && strings.EqualFold(host, allowedHost) && (allowedPort == "" || port == allowedPort) {
			return isBlockedOutboundIPAllowPrivate(ip)
		}
		return isBlockedOutboundIP(ip)
	})
}

func newSafeDialContextWithPolicy(dialFn func(context.Context, string, string) (net.Conn, error), lookup func(context.Context, string, string) ([]netip.Addr, error), isBlocked func(host, port string, ip netip.Addr) bool) func(context.Context, string, string) (net.Conn, error) {
	if dialFn == nil {
		dialFn = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	if lookup == nil {
		lookup = net.DefaultResolver.LookupNetIP
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			if isBlocked(host, port, ip) {
				return nil, errBlockedOutboundAddress
			}
			return dialFn(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}
		lookupNet := "ip"
		switch network {
		case "tcp4", "udp4":
			lookupNet = "ip4"
		case "tcp6", "udp6":
			lookupNet = "ip6"
		}
		ips, err := lookup(ctx, lookupNet, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, errors.New("no addresses resolved")
		}
		for _, ip := range ips {
			if isBlocked(host, port, ip) {
				return nil, errBlockedOutboundAddress
			}
		}
		var lastErr error
		for _, ip := range ips {
			conn, dialErr := dialFn(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

// newTransport builds an HTTP transport with bounded keep-alive connection pooling,
// DNS-pinning private-IP dial blocking, and TLS verification using the given roots (nil = system).
func newTransport(roots *x509.CertPool) *http.Transport {
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           newSafeDialContext(&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}, nil),
		DisableKeepAlives:     false,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		TLSClientConfig:       &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:     false,
	}
}

const maxSafeRedirects = 10

func effectivePort(scheme, port string) string {
	if port != "" {
		return port
	}
	switch scheme {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	schemeA := strings.ToLower(a.Scheme)
	schemeB := strings.ToLower(b.Scheme)
	if schemeA != schemeB {
		return false
	}
	if !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return effectivePort(schemeA, a.Port()) == effectivePort(schemeB, b.Port())
}

// safeCheckRedirectWithHeaders enforces a 10-redirect cap, allows only
// http/https targets, blocks HTTPS-to-HTTP downgrades, rejects cross-origin
// redirects for non-GET/HEAD requests carrying a body, and strips sensitive
// and caller-supplied headers on cross-origin redirects. Error messages never
// include request URLs or credential values.
func safeCheckRedirectWithHeaders(extraHeaders map[string]string) func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxSafeRedirects {
			return fmt.Errorf("stopped after %d redirects", maxSafeRedirects)
		}
		if req == nil || req.URL == nil {
			return errors.New("invalid redirect target")
		}
		scheme := strings.ToLower(req.URL.Scheme)
		if scheme != "http" && scheme != "https" {
			return errors.New("unsupported redirect scheme")
		}
		if len(via) == 0 {
			return nil
		}
		initial := via[0]
		prev := via[len(via)-1]
		if (prev != nil && prev.URL != nil && strings.EqualFold(prev.URL.Scheme, "https")) ||
			(initial != nil && initial.URL != nil && strings.EqualFold(initial.URL.Scheme, "https")) {
			if scheme != "https" {
				return errors.New("refused redirect downgrade from https")
			}
		}
		crossFromInitial := initial == nil || !sameOrigin(req.URL, initial.URL)
		crossFromPrev := prev != nil && !sameOrigin(req.URL, prev.URL)
		if crossFromInitial {
			if req.Method != http.MethodGet && req.Method != http.MethodHead &&
				((req.Body != nil && req.Body != http.NoBody) || req.GetBody != nil || req.ContentLength > 0) {
				return errors.New("refused cross-origin redirect with request body")
			}
			for k := range extraHeaders {
				req.Header.Del(k)
			}
			for _, h := range []string{
				"Referer",
				"ApiKey",
				"X-Api-Key",
				"Authorization",
				"Proxy-Authorization",
				"Cookie",
				"Cookie2",
				"Www-Authenticate",
			} {
				req.Header.Del(h)
			}
		} else if crossFromPrev {
			req.Header.Del("Referer")
		}
		return nil
	}
}

var safeCheckRedirect = safeCheckRedirectWithHeaders(nil)

var defaultHTTPClient = &http.Client{
	Transport:     newTransport(nil),
	Timeout:       30 * time.Second,
	CheckRedirect: safeCheckRedirect,
}

// clientFor returns an HTTP client that trusts the system store plus, for the
// one portal that serves an incomplete chain, the vendored Sectigo CAs.
func clientFor(host, dataDir string) *http.Client {
	if !chainRepairHosts[strings.ToLower(host)] {
		return defaultHTTPClient
	}
	if dataDir == "" {
		dataDir = filepath.Join(appRoot, "src", "data")
	}
	repairMu.Lock()
	defer repairMu.Unlock()
	if repairClient != nil {
		return repairClient
	}
	// On failure, repairClient stays nil so the next call retries (a transient
	// vendored-CA read error must not poison the repair client forever).
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	for _, f := range []string{"sectigo-root-r46.pem", "sectigo-ov-r36-intermediate.pem"} {
		b, err := os.ReadFile(filepath.Join(dataDir, "certs", f))
		if err != nil {
			log.Printf("[TLS] Failed to read vendored CA %s: %v", f, err)
			return defaultHTTPClient
		}
		if !pool.AppendCertsFromPEM(b) {
			log.Printf("[TLS] Failed to parse vendored CA %s", f)
			return defaultHTTPClient
		}
	}
	repairPool = pool
	repairClient = &http.Client{
		Transport:     newTransport(pool),
		Timeout:       30 * time.Second,
		CheckRedirect: safeCheckRedirect,
	}
	return repairClient
}

var repairPool *x509.CertPool

// repairCertPool returns the vendored CA pool for chain-repair hosts under repairMu.
func repairCertPool(host, dataDir string) *x509.CertPool {
	clientFor(host, dataDir)
	repairMu.Lock()
	defer repairMu.Unlock()
	return repairPool
}

// idleConn applies Node's socket `timeout` option: the deadline moves forward
// on every read and write, so only an idle socket times out.
type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c *idleConn) Read(b []byte) (int, error) {
	_ = c.Conn.SetDeadline(time.Now().Add(c.idle))
	return c.Conn.Read(b)
}

func (c *idleConn) Write(b []byte) (int, error) {
	_ = c.Conn.SetDeadline(time.Now().Add(c.idle))
	return c.Conn.Write(b)
}

type nodeClientKey struct {
	host    string
	dataDir string
	idle    time.Duration
}

var (
	nodeClientMu    sync.Mutex
	nodeClientCache = map[nodeClientKey]*http.Client{}
)

// nodeRequestClient behaves like https.request/https.get with a `timeout`
// option: no redirects are followed, no Accept-Encoding is sent, and the
// timeout is an idle-socket timeout rather than a total deadline. Clients are
// pooled per (host, dataDir, idle) with keep-alives enabled to avoid repeated
// TCP+TLS handshakes on every SIRI poll.
func nodeRequestClient(host, dataDir string, idle time.Duration) *http.Client {
	key := nodeClientKey{host: strings.ToLower(host), dataDir: dataDir, idle: idle}
	nodeClientMu.Lock()
	if c, ok := nodeClientCache[key]; ok {
		nodeClientMu.Unlock()
		return c
	}
	nodeClientMu.Unlock()

	var roots *x509.CertPool
	if chainRepairHosts[key.host] {
		roots = repairCertPool(host, dataDir)
		if roots == nil {
			log.Printf("[TLS] Chain-repair root pool unavailable for %s; falling back to system roots", key.host)
		}
	}
	dialer := &net.Dialer{Timeout: idle, KeepAlive: 30 * time.Second}
	tr := newTransport(roots)
	tr.DisableCompression = true
	hsTimeout := idle
	if hsTimeout <= 0 || hsTimeout > 10*time.Second {
		hsTimeout = 10 * time.Second
	}
	tr.TLSHandshakeTimeout = hsTimeout
	tr.ResponseHeaderTimeout = 0 // idleConn deadline governs response timing
	safeDial := newSafeDialContext(dialer, nil)
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := safeDial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &idleConn{Conn: c, idle: idle}, nil
	}
	cli := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	nodeClientMu.Lock()
	if len(nodeClientCache) > 32 {
		// Rotate map without forcibly closing idle conns on active in-flight clients.
		nodeClientCache = map[nodeClientKey]*http.Client{}
	}
	nodeClientCache[key] = cli
	nodeClientMu.Unlock()
	return cli
}

// describeChainFailure turns a request failure into the log line Node writes.
// Node names a host only when the error object carries one: getaddrinfo
// errors (hostname) and certificate name mismatches (host); everything else
// is "the portal". A request timeout is req.destroy(), which Node reports as
// ECONNRESET ("socket hang up").
func describeChainFailure(err error) string {
	host := "the portal"
	code := "UNKNOWN"
	var dns *net.DNSError
	var hn x509.HostnameError
	var ua x509.UnknownAuthorityError
	var inv x509.CertificateInvalidError
	var ne net.Error
	switch {
	case errors.As(err, &dns):
		if dns.Name != "" {
			host = dns.Name
		}
		code = "EAI_AGAIN"
		if dns.IsNotFound {
			code = "ENOTFOUND"
		}
	case errors.As(err, &hn):
		if hn.Host != "" {
			host = hn.Host
		}
		code = "ERR_TLS_CERT_ALTNAME_INVALID"
	case errors.As(err, &ua):
		code = "UNABLE_TO_GET_ISSUER_CERT_LOCALLY"
	case errors.As(err, &inv) && inv.Reason == x509.Expired:
		code = "CERT_HAS_EXPIRED"
		if inv.Cert != nil && time.Now().Before(inv.Cert.NotBefore) {
			code = "CERT_NOT_YET_VALID"
		}
	case errors.Is(err, syscall.ETIMEDOUT):
		code = "ETIMEDOUT"
	case errors.As(err, &ne) && ne.Timeout(), errors.Is(err, context.DeadlineExceeded), errors.Is(err, syscall.ECONNRESET):
		code = "ECONNRESET"
	case errors.Is(err, syscall.ECONNREFUSED):
		code = "ECONNREFUSED"
	case errors.Is(err, syscall.ENETUNREACH):
		code = "ENETUNREACH"
	case errors.Is(err, syscall.EHOSTUNREACH):
		code = "EHOSTUNREACH"
	case errors.Is(err, syscall.EPIPE):
		code = "EPIPE"
	}
	switch code {
	case "UNABLE_TO_GET_ISSUER_CERT_LOCALLY":
		return host + ": certificate is no longer issued by the vendored Sectigo root (" + code + "). The portal has likely rotated to a new CA — re-vendor the chain."
	case "CERT_HAS_EXPIRED", "CERT_NOT_YET_VALID":
		return host + ": certificate is outside its validity window (" + code + "). Check whether a vendored CA in src/data/certs/ has expired."
	}
	return host + ": TLS request failed (" + code + ")."
}

// ---------------------------------------------------------------- upstream backoff & Retry-After

// upstreamHTTPError carries structured HTTP status and parsed Retry-After
// metadata without exposing URLs or credentials in Error().
type upstreamHTTPError struct {
	StatusCode int
	RetryAfter time.Duration
	HasRetry   bool
	Prefix     string
}

func (e *upstreamHTTPError) Error() string {
	if e.Prefix != "" {
		return fmt.Sprintf("%sHTTP %d", e.Prefix, e.StatusCode)
	}
	return fmt.Sprintf("HTTP %d", e.StatusCode)
}

func isRetryableHTTPStatus(status int) bool {
	return status == http.StatusTooManyRequests || (status >= 500 && status <= 599)
}

func isUpstreamAuthError(err error) bool {
	var he *upstreamHTTPError
	return errors.As(err, &he) && (he.StatusCode == http.StatusUnauthorized || he.StatusCode == http.StatusForbidden)
}

func isUpstreamNotFoundError(err error) bool {
	var he *upstreamHTTPError
	return errors.As(err, &he) && (he.StatusCode == http.StatusNotFound || he.StatusCode == http.StatusGone)
}

func isUpstreamRetryableError(err error) bool {
	var he *upstreamHTTPError
	return errors.As(err, &he) && isRetryableHTTPStatus(he.StatusCode)
}

func upstreamErrorMeta(err error) (status int, retryAfter time.Duration, hasRetry bool) {
	var he *upstreamHTTPError
	if errors.As(err, &he) {
		return he.StatusCode, he.RetryAfter, he.HasRetry
	}
	return 0, 0, false
}

// parseRetryAfter parses an RFC 7231 Retry-After header in either integer
// delta-seconds or HTTP-date (IMF-fixdate, RFC 850, ANSI C) format.
// When maxWait > 0, the parsed duration is capped at maxWait.
func parseRetryAfter(header string, now time.Time, maxWait time.Duration) (time.Duration, bool) {
	s := strings.TrimSpace(header)
	if s == "" {
		return 0, false
	}
	if reDigitsOnly.MatchString(s) {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			// Overflowing positive integer: clamp to maxWait when configured.
			if errors.Is(err, strconv.ErrRange) && maxWait > 0 {
				return maxWait, true
			}
			return 0, false
		}
		if n == 0 {
			return 0, true
		}
		if maxWait > 0 && n > int64(maxWait/time.Second) {
			return maxWait, true
		}
		d := time.Duration(n) * time.Second
		if maxWait > 0 && d > maxWait {
			d = maxWait
		}
		return d, true
	}
	if t, err := http.ParseTime(s); err == nil {
		d := t.Sub(now)
		if d <= 0 {
			return 0, true
		}
		if maxWait > 0 && d > maxWait {
			d = maxWait
		}
		return d, true
	}
	return 0, false
}

// upstreamHostKey returns a lowercase host[:port] key for an upstream URL.
func upstreamHostKey(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return "unknown"
	}
	return strings.ToLower(u.Host)
}

// sleepWithContext waits for d or returns false immediately if ctx is cancelled.
func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// upstreamBackoffConfig controls capped exponential backoff with full jitter.
type upstreamBackoffConfig struct {
	Base time.Duration // initial exponential ceiling on attempt 1
	Min  time.Duration // optional floor for jittered delay (0 = pure [0, exp] full jitter)
	Max  time.Duration // hard ceiling for both exponential growth and Retry-After
}

type upstreamBackoffEntry struct {
	attempts int
	until    time.Time
}

// upstreamBackoff tracks per-source / per-host cooldowns and consecutive
// failure counts safely across concurrent goroutines. Clock and jitter sources
// are injectable for deterministic tests.
type upstreamBackoff struct {
	mu      sync.Mutex
	entries map[string]*upstreamBackoffEntry
	nowFn   func() time.Time
	randFn  func() float64 // returns [0.0, 1.0)
}

func newUpstreamBackoff() *upstreamBackoff {
	return &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   time.Now,
		randFn:  rand.Float64,
	}
}

var upstreamGuard = newUpstreamBackoff()

func (b *upstreamBackoff) now() time.Time {
	if b != nil && b.nowFn != nil {
		return b.nowFn()
	}
	return time.Now()
}

func (b *upstreamBackoff) randFloat() float64 {
	var r float64
	if b != nil && b.randFn != nil {
		r = b.randFn()
	} else {
		r = rand.Float64()
	}
	if math.IsNaN(r) || r < 0 {
		return 0
	}
	if r >= 1 {
		return math.Nextafter(1, 0)
	}
	return r
}

func (b *upstreamBackoff) computeDelayLocked(attempts int, retryAfter time.Duration, hasRetry bool, cfg upstreamBackoffConfig) time.Duration {
	base := cfg.Base
	if base <= 0 {
		base = time.Second
	}
	maxD := cfg.Max
	if maxD <= 0 || maxD < base {
		maxD = base
	}
	minD := cfg.Min
	if minD < 0 {
		minD = 0
	}
	if minD > maxD {
		minD = maxD
	}
	exp := base
	for i := 1; i < attempts && exp < maxD; i++ {
		if exp > maxD/2 {
			exp = maxD
			break
		}
		exp *= 2
	}
	if exp > maxD {
		exp = maxD
	}
	floor := minD
	if floor > exp {
		floor = exp
	}
	delay := floor
	if span := exp - floor; span > 0 {
		delay = floor + time.Duration(b.randFloat()*float64(span))
	}
	if hasRetry {
		ra := retryAfter
		if ra < 0 {
			ra = 0
		}
		if ra > maxD {
			ra = maxD
		}
		if ra > delay {
			delay = ra
		}
	}
	if delay > maxD {
		delay = maxD
	}
	return delay
}

func (b *upstreamBackoff) pruneLocked(now time.Time) {
	if len(b.entries) <= 256 {
		return
	}
	for k, e := range b.entries {
		if !e.until.After(now) {
			delete(b.entries, k)
		}
	}
}

// recordFailure records a failure with an optional raw Retry-After header,
// computes the next jittered exponential backoff delay, extends the cooldown
// window for key, and returns the computed delay.
func (b *upstreamBackoff) recordFailure(key string, status int, retryAfterHeader string, cfg upstreamBackoffConfig) time.Duration {
	now := b.now()
	ra, hasRA := parseRetryAfter(retryAfterHeader, now, cfg.Max)
	return b.recordFailureAt(key, now, status, ra, hasRA, cfg)
}

// recordFailureWithRetryAfter records a failure using an already-parsed
// Retry-After duration.
func (b *upstreamBackoff) recordFailureWithRetryAfter(key string, status int, retryAfter time.Duration, hasRetry bool, cfg upstreamBackoffConfig) time.Duration {
	return b.recordFailureAt(key, b.now(), status, retryAfter, hasRetry, cfg)
}

func (b *upstreamBackoff) recordFailureAt(key string, now time.Time, _ int, retryAfter time.Duration, hasRetry bool, cfg upstreamBackoffConfig) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pruneLocked(now)
	e := b.entries[key]
	if e == nil {
		e = &upstreamBackoffEntry{}
		b.entries[key] = e
	}
	e.attempts++
	delay := b.computeDelayLocked(e.attempts, retryAfter, hasRetry, cfg)
	if until := now.Add(delay); until.After(e.until) {
		e.until = until
	}
	return delay
}

// recordResponse updates backoff state for an HTTP response. It returns
// (delay, true) when the status is 429 or 5xx, resets state on 2xx, and
// returns (0, false) otherwise.
func (b *upstreamBackoff) recordResponse(key string, res *http.Response, cfg upstreamBackoffConfig) (time.Duration, bool) {
	if res == nil {
		return 0, false
	}
	if isRetryableHTTPStatus(res.StatusCode) {
		return b.recordFailure(key, res.StatusCode, res.Header.Get("Retry-After"), cfg), true
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		b.recordSuccess(key)
	}
	return 0, false
}

// recordSuccess clears failure count and cooldown for key.
func (b *upstreamBackoff) recordSuccess(key string) {
	b.mu.Lock()
	delete(b.entries, key)
	b.mu.Unlock()
}

// cooldownRemaining returns how long remains in the active cooldown for key,
// or 0 if no cooldown is active.
func (b *upstreamBackoff) cooldownRemaining(key string) time.Duration {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[key]
	if e == nil || !e.until.After(now) {
		return 0
	}
	return e.until.Sub(now)
}

// inCooldown reports whether key is currently in a cooldown window.
func (b *upstreamBackoff) inCooldown(key string) bool {
	return b.cooldownRemaining(key) > 0
}

// waitCooldown sleeps until key's cooldown expires or ctx is cancelled.
func (b *upstreamBackoff) waitCooldown(ctx context.Context, key string) error {
	rem := b.cooldownRemaining(key)
	if rem <= 0 {
		return ctx.Err()
	}
	if !sleepWithContext(ctx, rem) {
		return ctx.Err()
	}
	return nil
}

func (b *upstreamBackoff) reset(key string) {
	b.recordSuccess(key)
}

func (b *upstreamBackoff) resetAll() {
	b.mu.Lock()
	clear(b.entries)
	b.mu.Unlock()
}

// setNegUntil records a negative-cache expiry in m while keeping len(m) bounded
// by maxSize. When inserting a new key into a full map, expired entries are
// swept first and, if still full, the earliest-expiring entry is evicted.
func setNegUntil(m map[string]time.Time, key string, until, now time.Time, maxSize int) {
	if m == nil || maxSize <= 0 {
		return
	}
	if _, exists := m[key]; !exists && len(m) >= maxSize {
		for k, v := range m {
			if !now.Before(v) {
				delete(m, k)
			}
		}
		for len(m) >= maxSize {
			var earliestKey string
			var earliestUntil time.Time
			first := true
			for k, v := range m {
				if first || v.Before(earliestUntil) {
					earliestKey, earliestUntil, first = k, v, false
				}
			}
			if first {
				break
			}
			delete(m, earliestKey)
		}
	}
	m[key] = until
}
