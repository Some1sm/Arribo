package main

// Port of src/core/http/verifiedTls.js: outbound TLS chain repair, safe redirects,
// and bounded idle client pooling.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ---------------------------------------------------------------- outbound TLS

var chainRepairHosts = map[string]bool{"mataro.avanzagrupo.com": true}

var (
	repairMu     sync.Mutex
	repairClient *http.Client
)

// newTransport builds an HTTP transport with bounded keep-alive connection pooling,
// verifying with the given roots (nil = system).
func newTransport(roots *x509.CertPool) *http.Transport {
	return &http.Transport{
		Proxy:                 nil,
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
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dialer.DialContext(ctx, network, addr)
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
