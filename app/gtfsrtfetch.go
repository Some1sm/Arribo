package main

// Fetching a real-time file: only from public addresses, never too much, and
// not while the source rests.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

var rtBufPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

func getRTBuf(contentLength int64) *bytes.Buffer {
	buf := rtBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	if contentLength > 0 && contentLength <= rtMaxBody {
		// Pre-grow with MinRead headroom so ReadFrom hits EOF without reallocating.
		want := int(contentLength) + bytes.MinRead
		if buf.Cap() < want {
			buf.Grow(want)
		}
	}
	return buf
}

func putRTBuf(buf *bytes.Buffer) {
	if buf == nil {
		return
	}
	if buf.Cap() > rtBufPoolMaxCap {
		return
	}
	buf.Reset()
	rtBufPool.Put(buf)
}

var (
	errBlockedOutboundAddress = errors.New("refused connection to non-public address")
	cgnatPrefix               = netip.MustParsePrefix("100.64.0.0/10")
	thisNetPrefix             = netip.MustParsePrefix("0.0.0.0/8")
)

// isBlockedOutboundIP reports whether ip is non-public (loopback, private,
// link-local, multicast, unspecified, CGNAT, or scoped) and must not be dialed
// by outbound real-time HTTP clients.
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
			if isBlockedOutboundIP(ip) {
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
			if isBlockedOutboundIP(ip) {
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

// newRTTransport builds a bounded outbound HTTP transport for rtHTTP with
// TLS 1.2 minimum and private/loopback IP dial blocking on every hop.
func newRTTransport() *http.Transport {
	tr := newTransport(nil)
	tr.DialContext = newSafeDialContext(&net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}, nil)
	return tr
}

// rtCheckRedirect enforces a redirect cap, allows only https redirect targets
// (blocking HTTPS-to-HTTP downgrades and userinfo), and strips credential
// headers whenever a redirect crosses origin boundaries.
func rtCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= rtMaxRedirects {
		return fmt.Errorf("stopped after %d redirects", rtMaxRedirects)
	}
	if req == nil || req.URL == nil || req.URL.User != nil {
		return errors.New("invalid redirect target")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "https" {
		if len(via) > 0 {
			prev := via[len(via)-1]
			if prev != nil && prev.URL != nil && strings.EqualFold(prev.URL.Scheme, "https") {
				return errors.New("refused redirect downgrade from https")
			}
		}
		return errors.New("unsupported redirect scheme")
	}
	if len(via) == 0 {
		return nil
	}
	initial := via[0]
	if initial == nil || !gtfsSameOrigin(req.URL, initial.URL) {
		for _, h := range []string{
			"ApiKey",
			"X-Api-Key",
			"Authorization",
			"Proxy-Authorization",
			"Cookie",
			"Cookie2",
			"Referer",
			"Www-Authenticate",
		} {
			req.Header.Del(h)
		}
	}
	return nil
}

var rtHTTP = &http.Client{
	Transport:     newRTTransport(),
	CheckRedirect: rtCheckRedirect,
	Timeout:       20 * time.Second,
}

// rtFetch GETs url and returns the body. Errors never include the URL.
func rtFetch(ctx context.Context, url string) ([]byte, error) {
	return rtFetchAuth(ctx, url, "")
}

// rtFetchAuth GETs url with an optional Authorization header. Errors never
// include the URL or credentials.
func rtFetchAuth(ctx context.Context, url, auth string) ([]byte, error) {
	return rtFetchAuthWithNow(ctx, url, auth, upstreamGuard.now)
}

func rtFetchDirect(ctx context.Context, url, auth string, nowFn func() time.Time) ([]byte, error) {
	now := time.Now()
	if nowFn != nil {
		now = nowFn()
	}
	if err := fgcRequests.take(url, now); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errors.New("bad request")
	}
	req.Header.Set("User-Agent", "arribo-gtfsrt/1")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	res, err := rtHTTP.Do(req)
	if err != nil {
		return nil, errors.New(nodeErrMessage(err))
	}
	defer res.Body.Close()
	fgcRequests.answered(url, res.StatusCode, res.Header, now)
	if res.StatusCode != http.StatusOK {
		ra, hasRA := parseRetryAfter(res.Header.Get("Retry-After"), now, rtMaxBackoff)
		return nil, &upstreamHTTPError{StatusCode: res.StatusCode, RetryAfter: ra, HasRetry: hasRA}
	}
	if res.ContentLength > rtMaxBody {
		return nil, errors.New("body too large")
	}
	buf := getRTBuf(res.ContentLength)
	defer putRTBuf(buf)
	if _, err := buf.ReadFrom(io.LimitReader(res.Body, rtMaxBody+1)); err != nil {
		return nil, errors.New(nodeErrMessage(err))
	}
	if buf.Len() > rtMaxBody {
		return nil, errors.New("body too large")
	}
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	return out, nil
}

var errRTSubfeedCooldown = errors.New("upstream in cooldown")

// rtFetchGuarded fetches rawURL with per-subfeed upstreamGuard backoff keyed by
// key. When key is in cooldown it skips outbound HTTP requests and returns
// errRTSubfeedCooldown without extending the failure counter. Caller
// context.Canceled errors never activate or extend cooldowns. Errors never
// include the URL or credentials.
func (p *rtPoller) rtFetchGuarded(ctx context.Context, key, rawURL string, normalEvery time.Duration) ([]byte, error) {
	guard := p.backoffGuard()
	if guard.inCooldown(key) {
		return nil, errRTSubfeedCooldown
	}
	b, err := rtFetchAuthWithNow(ctx, rawURL, "", guard.now)
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			status, ra, hasRA := upstreamErrorMeta(err)
			if isRetryableHTTPStatus(status) || status == 0 {
				if normalEvery <= 0 {
					normalEvery = 30 * time.Second
				}
				maxBackoff := rtMaxBackoff
				if normalEvery*8 > maxBackoff {
					maxBackoff = normalEvery * 8
				}
				guard.recordFailureWithRetryAfter(key, status, ra, hasRA, upstreamBackoffConfig{
					Base: normalEvery * 2,
					Min:  normalEvery,
					Max:  maxBackoff,
				})
			}
		}
		return nil, err
	}
	guard.recordSuccess(key)
	return b, nil
}

func fixedURL(u string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return u, nil }
}

func isTrustedFGCHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if h == "" || strings.HasPrefix(h, ".") || strings.Contains(h, "..") {
		return false
	}
	return h == "fgc.cat" || strings.HasSuffix(h, ".fgc.cat")
}

// validateFGCFileURL ensures an FGC catalog file URL uses https, has no
// userinfo, and points at a trusted FGC host.
func validateFGCFileURL(raw string) error {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return errors.New("untrusted fgc file url")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return errors.New("untrusted fgc file url")
	}
	if !isTrustedFGCHost(u.Hostname()) {
		return errors.New("untrusted fgc file url")
	}
	return nil
}

// fgcFileURL resolves an FGC Opendatasoft GTFS-RT dataset to its .pb file
// URL (the dataset holds one record whose "file" field points at it). The
// URL is cached; a failed fetch clears it so it is looked up again.
func fgcFileURL(dataset string) (resolve func(context.Context) (string, error), invalidate func()) {
	var mu sync.Mutex
	cached := ""
	resolve = func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if cached != "" {
			return cached, nil
		}
		b, err := rtFetch(ctx, "https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/"+dataset+"/records?limit=1")
		if err != nil {
			return "", err
		}
		var rec struct {
			Results []struct {
				File struct {
					URL string `json:"url"`
				} `json:"file"`
			} `json:"results"`
		}
		if json.Unmarshal(b, &rec) != nil || len(rec.Results) == 0 || rec.Results[0].File.URL == "" {
			return "", errors.New("dataset record has no file url")
		}
		if err := validateFGCFileURL(rec.Results[0].File.URL); err != nil {
			return "", err
		}
		cached = rec.Results[0].File.URL
		return cached, nil
	}
	invalidate = func() { mu.Lock(); cached = ""; mu.Unlock() }
	return resolve, invalidate
}

// fetchResolved resolves a source URL and fetches it, invalidating the cached
// URL (or OAuth token) when either step fails.
func fetchResolved(ctx context.Context, resolve func(context.Context) (string, error), reset func()) ([]byte, error) {
	return fetchResolvedAuth(ctx, resolve, reset, nil)
}

// fetchResolvedAuth resolves a source URL and fetches it. It invokes reset
// only on HTTP 401/403 auth failures (or explicit 404/410 URL-not-found
// resolution errors when authFn is nil), never on HTTP 429 or 5xx responses.
func fetchResolvedAuth(ctx context.Context, resolve func(context.Context) (string, error), reset func(), authFn func(context.Context) (string, error)) ([]byte, error) {
	u, err := resolve(ctx)
	if err != nil {
		if reset != nil && !isUpstreamRetryableError(err) {
			reset()
		}
		return nil, err
	}
	auth := ""
	if authFn != nil {
		auth, err = authFn(ctx)
		if err != nil {
			if reset != nil && isUpstreamAuthError(err) {
				reset()
			}
			return nil, err
		}
	}
	b, err := rtFetchAuth(ctx, u, auth)
	if err != nil {
		if reset != nil && (isUpstreamAuthError(err) || (authFn == nil && isUpstreamNotFoundError(err))) {
			reset()
		}
		return nil, err
	}
	return b, nil
}
