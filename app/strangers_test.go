package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Whatever a stranger writes in an address, the answer is JSON with a reason or
// what the route says without it: never a fault of ours, and never the text itself
// in something that a browser would run.
func TestNonsenseInEveryParameter(t *testing.T) {
	s, _, _ := newRouteMatrixServers(t)
	s.limiter.limit = 1 << 30
	s.limiter.analyticsLimit, s.limiter.mapLimit, s.limiter.geocodeLimit, s.limiter.fgcAccessLimit = 1<<30, 1<<30, 1<<30, 1<<30
	// Streets are looked up elsewhere, one a second: here nobody waits for them.
	resetGeocodeState(t, "")
	geocodeMu.Lock()
	geocodeNext = time.Now().Add(time.Hour)
	geocodeMu.Unlock()
	names := strings.Fields(`agency arrivalDate arrivalTime at bbox date days departureDate departures departureTime
		direction enc excludeLineId from fromLat fromLon fromName hide hours ids includeDelays includeVehicles lat limit
		line lineId lines lite lon maxWalkingDistance minDelay mode month page preference q radius raw stepFree stop stopId
		stopIds streets time to toLat toLon toName trendDays trip tripAt vehicle walkingSpeed windowMins without v`)
	values := []string{"", "-1", "1e309", "NaN", "99999999999999999999", `"><svg onload=alert(1)>`, "' OR 1=1 --",
		"../../../etc/passwd", "\x00\xff", strings.Repeat("1,", 300), "2026-02-30", "99:99", "mataro:1"}
	for _, c := range buildServeHTTPRouteContracts() {
		if c.pattern == "/mcp" || strings.HasSuffix(c.pattern, "/events") || strings.HasSuffix(c.pattern, "*") {
			continue
		}
		ask := func(value, query string) {
			segments := strings.Split(c.pattern, "/")
			for i, part := range segments {
				if strings.HasPrefix(part, ":") {
					segments[i] = url.PathEscape(value)
				}
			}
			path := strings.Join(segments, "/") + "?" + query
			rec := serveReq(s, http.MethodGet, path, nil)
			kind, body := rec.Header().Get("Content-Type"), rec.Body.String()
			if rec.Code >= 500 && rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%.150s: %d %.200s", path, rec.Code, body)
			}
			if strings.Contains(kind, "html") || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%.150s: answered as %q", path, kind)
			}
			for _, inside := range []string{"goroutine ", ".go:", "SQL logic", "no such column", "syntax error"} {
				if strings.Contains(body, inside) {
					t.Errorf("%.150s: the answer tells how it works inside: %.200s", path, body)
				}
			}
		}
		for _, v := range values {
			q := url.Values{}
			for _, n := range names {
				q.Set(n, v)
			}
			ask(strOr(v, "x"), q.Encode())
		}
		ask("1", strings.Join(names, "[]=1&")+"[a][b]=2")
		ask("1", strings.Join(names, "=1&line=2&")+"=1")
	}
}

// Somebody guessing the token of /mcp is stopped like any other visitor.
func TestWrongTokensCount(t *testing.T) {
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "the-right-one")
	s := newTestMCPServer(t, nil)
	last := 0
	for i := range s.limiter.limit + 1 {
		last = doMCPReq(t, s, "POST", `{}`, map[string]string{"Authorization": "Bearer " + strconv.Itoa(i)}).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("guess %d: %d", s.limiter.limit+1, last)
	}
}
