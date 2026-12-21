package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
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
)

func (c *SiriClient) newSoapRequest(action, soapXML, userAgent string) (*http.Request, error) {
	return c.newSoapRequestContext(context.Background(), action, soapXML, userAgent)
}

func (c *SiriClient) newSoapRequestContext(ctx context.Context, action, soapXML, userAgent string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(nonNilContext(ctx), "POST", "https://"+c.hostname+c.path, strings.NewReader(soapXML))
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

func (c *SiriClient) postSoapContext(ctx context.Context, action, soapXML, userAgent string) (int, string, error) {
	if c.soapUA != nil {
		return c.soapUA(action, soapXML, userAgent)
	}
	backoffKey := "siri:" + strings.ToLower(c.hostname)
	req, err := c.newSoapRequestContext(ctx, action, soapXML, userAgent)
	if err != nil {
		return 0, "", err
	}
	resp, err := nodeRequestClient(c.hostname, srcDataDir(), 3500*time.Millisecond).Do(req)
	if err != nil {
		return 0, "", wrapNodeErr(err)
	}
	defer resp.Body.Close()
	body, err := readBoundedBody(resp.Body, defaultMaxBodyBytes)
	if err != nil {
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
	return c.callSoapContext(context.Background(), action, soapXML)
}

func (c *SiriClient) callSoapContext(ctx context.Context, action, soapXML string) (int, string, error) {
	ctx = nonNilContext(ctx)
	if err := ctx.Err(); err != nil {
		return 0, "", err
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
	status, body, err := c.postSoapContext(ctx, action, soapXML, siriPrimaryUserAgent)
	if err != nil || !siriIsWafPage(status, body) {
		return status, body, err
	}
	// The WAF blocked the app UA; retry this one request with a browser UA.
	return c.postSoapContext(ctx, action, soapXML, siriFallbackUserAgent)
}
