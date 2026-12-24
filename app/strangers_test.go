package main

import (
	"net/http"
	"net/http/httptest"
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

// The pages take an address apart too, and what they say of it is HTML.
func TestNonsenseInThePages(t *testing.T) {
	s, asked := pagesTestServer(t)
	pageStartedBefore(t)
	s.limiter.limit = 1 << 30
	line, stop, _ := findPages(t)
	values := []string{"", ".", "..", "1", "%", `"><svg onload=alert(1)>`, "</script><script>alert(1)</script>", "' OR 1=1 --",
		"../../../etc/passwd", "//other.site", `\\other.site`, "\r\nSet-Cookie: a=b", "\x00\xff", strings.Repeat("a/", 300), "gencat_bus:C10~", "gencat_bus:" + strings.Repeat("9", 5000)}
	for _, v := range values {
		part, query := url.PathEscape(v), url.QueryEscape(v)
		for _, path := range []string{
			"/linia/" + part, "/es/linea/x/" + part, "/en/line/" + v, "/parada/" + part, "/es/parada/x/" + part, "/parada/id/" + part, "/en/stop/id/" + v,
			"/poble/" + part, "/en/town/" + part, "/codi/ca/" + part + "/x.svg", "/codi/" + part + "/a/b", "/imatge/linia/x/" + part, "/sitemap/" + part, "/" + part,
			"/?line=" + query, "/?line=gencat_bus:C10&stop=" + query + "&bus=" + query + "&dir=" + query, "/plan?from=" + query + "&to=" + query,
			pageCa.path("line", line.Slug) + "?bus=" + query + "&dir=" + query, pageEs.path("stop", stop.Slug) + "?day=" + query + "&line=" + query,
		} {
			u, err := url.Parse(path)
			if err != nil {
				continue // no browser asks this
			}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host, req.URL, req.RequestURI = "arribo.cat", u, path
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			body, to := rec.Body.String(), rec.Header().Get("Location")
			if rec.Code >= 500 && rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%.120q: %d %.200s", path, rec.Code, body)
			}
			if strings.Contains(body, "<svg onload") || strings.Contains(body, "<script>alert") {
				t.Errorf("%.120q: the page runs it", path)
			}
			if to != "" && (to[0] != '/' || strings.HasPrefix(to, "//") || strings.HasPrefix(to, `/\`)) || strings.ContainsAny(to, "\r\n") || rec.Header().Get("Set-Cookie") != "" {
				t.Errorf("%.120q: leads to %.120q", path, to)
			}
		}
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("the pages asked the operators %d times", n)
	}
}

// What a stranger calls a line is not one more question to Avanza each time.
func TestMadeUpLinesShareOneQuestion(t *testing.T) {
	w, stops := newTestNearbyWorld(1)
	w.tracker.routesByID = map[string][]*Obj{"1": {O("id", "1")}}
	expected, refs := isoString(nowMs()+4*60*1000), []string{}
	visit := func(line string) string {
		return `<MonitoredStopVisit><LineRef>` + line + `</LineRef><PublishedLineName>` + line + `</PublishedLineName><VehicleRef>V` + line + `</VehicleRef>
			<ExpectedArrivalTime>` + expected + `</ExpectedArrivalTime><AimedArrivalTime>` + expected + `</AimedArrivalTime></MonitoredStopVisit>`
	}
	w.siri.soap = func(action, envelope string) (int, string, error) {
		if action != "GetStopMonitoring" {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}
		_, ref, _ := strings.Cut(envelope, `<LineRef xmlns="http://www.siri.org.uk/siri">`)
		ref, _, _ = strings.Cut(ref, "<")
		refs = append(refs, ref)
		return 200, `<StopMonitoringDelivery><Status>true</Status>` + visit("1") + visit("E9") + `</StopMonitoringDelivery>`, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	board := func(line string) int {
		return len(w.tracker.getStopDepartures(stops[0], line, Undefined, O()).Arr("departures"))
	}
	for i := range 20 {
		if n := board("x" + strconv.Itoa(i)); n != 0 {
			t.Errorf("a line that does not exist has %d buses", n)
		}
	}
	if n := board("E9"); n != 1 {
		t.Errorf("a line that only Avanza knows has %d buses, want 1", n)
	}
	if len(refs) != 1 || refs[0] != "" {
		t.Errorf("Avanza was asked for %q, want once, for the whole stop", refs)
	}
}
