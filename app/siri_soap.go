package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	siriPrimaryUserAgent  = "MataroBus/2.4.0 (Android; com.geoactio.matarobus)"
	siriFallbackUserAgent = "Mozilla/5.0 (Linux; Android 13) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36"
	// F5 Distributed Cloud rejects requests with no Accept header (HTTP 200,
	// content-type: text/plain, "Request Rejected"). Go's net/http omits Accept
	// unless set explicitly, unlike curl and browsers.
	siriAcceptHeader = "*/*"
	// F5 WAF rejection pages are tiny HTML documents (~269 B). Bounding the
	// inspection avoids lowercasing full SOAP payloads on every poll and keeps
	// large XML error texts from matching as a WAF page.
	siriWafMaxBodyBytes = 4096
	// siriCallTotalTimeout bounds a full callSoapCtx invocation across both the
	// primary User-Agent attempt and any WAF fallback retry.
	siriCallTotalTimeout = 8 * time.Second
)

func (c *SiriClient) totalTimeout() time.Duration {
	if c.soapTotalTimeout > 0 {
		return c.soapTotalTimeout
	}
	return siriCallTotalTimeout
}

func (c *SiriClient) newSoapRequest(action, soapXML, userAgent string) (*http.Request, error) {
	return c.newSoapRequestCtx(context.Background(), action, soapXML, userAgent)
}

func (c *SiriClient) newSoapRequestCtx(ctx context.Context, action, soapXML, userAgent string) (*http.Request, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	endpoint := c.endpointURL
	if endpoint == "" {
		endpoint = "https://" + c.hostname + c.path
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(soapXML))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", "http://tempuri.org/"+action)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", siriAcceptHeader)
	req.ContentLength = int64(len(soapXML))
	return req, nil
}

// siriIsWafPage reports whether the SIRI host answered with the WAF's HTML
// rejection page instead of SOAP. The WAF returns it with HTTP 200, and it
// rejects non-browser User-Agents (the app UA included) while accepting others.
func siriIsWafPage(status int, body string) bool {
	if status != http.StatusOK && status != http.StatusForbidden && status != http.StatusNotAcceptable {
		return false
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" || len(trimmed) > siriWafMaxBodyBytes {
		return false
	}
	lower := strings.ToLower(trimmed)
	return strings.HasPrefix(lower, "<html") ||
		strings.HasPrefix(lower, "<!doctype html") ||
		strings.Contains(lower, "<title>request rejected</title>") ||
		strings.Contains(lower, "the requested url was rejected")
}

func (c *SiriClient) postSoap(action, soapXML, userAgent string) (int, string, error) {
	return c.postSoapCtx(c.worldContext(), action, soapXML, userAgent)
}

func (c *SiriClient) postSoapCtx(ctx context.Context, action, soapXML, userAgent string) (int, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return 0, "", context.Canceled
		}
		return 0, "", wrapNodeErr(err)
	}
	if c.soapUA != nil {
		return c.soapUA(action, soapXML, userAgent)
	}
	backoffKey := "siri:" + strings.ToLower(c.hostname)
	req, err := c.newSoapRequestCtx(ctx, action, soapXML, userAgent)
	if err != nil {
		return 0, "", err
	}
	client := c.httpClient
	if client == nil {
		client = nodeRequestClient(c.hostname, srcDataDir(), 3500*time.Millisecond)
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return 0, "", context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return 0, "", wrapNodeErr(context.DeadlineExceeded)
		}
		return 0, "", wrapNodeErr(err)
	}
	defer resp.Body.Close()
	body, err := readBoundedBody(resp.Body, defaultMaxBodyBytes)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return 0, "", context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return 0, "", wrapNodeErr(context.DeadlineExceeded)
		}
		return 0, "", wrapNodeErr(err)
	}
	// Do not let a WAF rejection page clear an active upstream backoff window.
	if !siriIsWafPage(resp.StatusCode, body) {
		upstreamGuard.recordResponse(backoffKey, resp, upstreamBackoffConfig{
			Base: 10 * time.Second,
			Min:  5 * time.Second,
			Max:  2 * time.Minute,
		})
	}
	return resp.StatusCode, body, nil
}

// callSoap posts one envelope the way https.request does (3.5 s idle timeout).
// It runs with the world unlocked.
func (c *SiriClient) callSoap(action, soapXML string) (int, string, error) {
	return c.callSoapCtx(c.worldContext(), action, soapXML)
}

// callSoapCtx posts one envelope bounded by parent and siriCallTotalTimeout
// across both the primary User-Agent attempt and any WAF fallback retry.
func (c *SiriClient) callSoapCtx(parent context.Context, action, soapXML string) (int, string, error) {
	if parent == nil {
		parent = context.Background()
	}
	if err := parent.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return 0, "", context.Canceled
		}
		return 0, "", wrapNodeErr(err)
	}
	if c.soap != nil {
		return c.soap(action, soapXML)
	}
	if c.soapUA == nil {
		backoffKey := "siri:" + strings.ToLower(c.hostname)
		if upstreamGuard.inCooldown(backoffKey) {
			return http.StatusServiceUnavailable, "", errors.New("SIRI upstream in cooldown")
		}
	}
	ctx, cancel := context.WithTimeout(parent, c.totalTimeout())
	defer cancel()
	status, body, err := c.postSoapCtx(ctx, action, soapXML, siriPrimaryUserAgent)
	if err != nil || !siriIsWafPage(status, body) {
		return status, body, err
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return 0, "", context.Canceled
		}
		return 0, "", wrapNodeErr(err)
	}
	// The WAF blocked the app UA; retry this one request with a browser UA.
	return c.postSoapCtx(ctx, action, soapXML, siriFallbackUserAgent)
}

func (c *SiriClient) worldContext() context.Context {
	if c != nil && c.w != nil {
		return c.w.context()
	}
	return context.Background()
}

// coalesce runs fn once per key while it is pending; joiners wait for the
// same array. fn runs with the world locked and may await.
func (c *SiriClient) coalesce(key string, fn func() *[]any) *[]any {
	return c.coalesceCtx(c.worldContext(), key, fn)
}

func (c *SiriClient) coalesceCtx(ctx context.Context, key string, fn func() *[]any) *[]any {
	if ctx == nil {
		ctx = c.worldContext()
	}
	if f := c.inflight[key]; f != nil {
		c.w.await(func() {
			select {
			case <-f.done:
			case <-ctx.Done():
			}
		})
		if ctx.Err() != nil {
			return emptyArr()
		}
		return f.val
	}
	f := &siriFlight{done: make(chan struct{})}
	c.inflight[key] = f
	defer func() {
		if c.inflight[key] == f {
			delete(c.inflight, key)
		}
		close(f.done)
	}()
	f.val = fn()
	return f.val
}

// soapRoundTrip runs callSoap with the world unlocked.
func (c *SiriClient) soapRoundTrip(action, envelope string) (int, string, error) {
	return c.soapRoundTripCtx(c.worldContext(), action, envelope)
}

// soapRoundTripCtx runs callSoapCtx with the world unlocked.
func (c *SiriClient) soapRoundTripCtx(ctx context.Context, action, envelope string) (int, string, error) {
	if ctx == nil {
		ctx = c.worldContext()
	}
	var status int
	var body string
	var err error
	c.w.await(func() { status, body, err = c.callSoapCtx(ctx, action, envelope) })
	return status, body, err
}

// nodeUTF8 decodes bytes like Buffer#toString('utf8') (WHATWG: one U+FFFD
// per maximal invalid subsequence).
func nodeUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b) + 8)
	needed, seen := 0, 0
	cp := rune(0)
	lower, upper := byte(0x80), byte(0xBF)
	for i := 0; i < len(b); {
		c := b[i]
		if needed == 0 {
			switch {
			case c <= 0x7F:
				sb.WriteByte(c)
			case c >= 0xC2 && c <= 0xDF:
				needed, cp = 1, rune(c&0x1F)
			case c >= 0xE0 && c <= 0xEF:
				if c == 0xE0 {
					lower = 0xA0
				} else if c == 0xED {
					upper = 0x9F
				}
				needed, cp = 2, rune(c&0xF)
			case c >= 0xF0 && c <= 0xF4:
				if c == 0xF0 {
					lower = 0x90
				} else if c == 0xF4 {
					upper = 0x8F
				}
				needed, cp = 3, rune(c&0x7)
			default:
				sb.WriteRune(utf8.RuneError)
			}
			i++
			continue
		}
		if c < lower || c > upper {
			needed, seen, cp = 0, 0, 0
			lower, upper = 0x80, 0xBF
			sb.WriteRune(utf8.RuneError)
			continue // reprocess this byte
		}
		lower, upper = 0x80, 0xBF
		cp = cp<<6 | rune(c&0x3F)
		seen++
		i++
		if seen == needed {
			sb.WriteRune(cp)
			needed, seen, cp = 0, 0, 0
		}
	}
	if needed != 0 {
		sb.WriteRune(utf8.RuneError)
	}
	return sb.String()
}
