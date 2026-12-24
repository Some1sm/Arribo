package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func init() { photonGap = 0 } // the tests ask nobody

func getAs(s *Server, ip, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", target, nil)
	req.RemoteAddr = ip + ":1234"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestMadeUpLinesNeverReachAvanza(t *testing.T) {
	w, stops := newTestNearbyWorld(3)
	s := newDispatchTestServer(t.TempDir())
	s.w = w
	s.registry = newTrackerRegistry(w.tracker)
	var calls atomic.Int32
	w.siri.setRpcBackend(func(string, *Obj) (any, error) {
		calls.Add(1)
		return nil, http.ErrNotSupported
	})
	for _, path := range []string{
		"/api/mataro/line/zz1", "/api/mataro/line/zz2", "/api/mataro/line/9/traffic", "/api/line/zz1/stats",
		"/api/mataro/target-eta?lineId=zz1&stopId=" + stops[0],
		"/api/mataro/stop/" + stops[0] + "/departures?lineId=zz1",
		"/api/mataro/stops/departures?lineId=zz1&stopIds=" + strings.Join(stops, ","),
	} {
		if rec := getAs(s, "198.51.100.7", path); rec.Code != 404 {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
	}
	if n := calls.Load(); n != 0 || w.siri.isCircuitOpen() {
		t.Fatalf("Avanza was asked %d times, circuit open %v", n, w.siri.isCircuitOpen())
	}
	for _, line := range []string{"1", "L1", "mataro_1"} {
		if rec := getAs(s, "198.51.100.7", "/api/mataro/stop/"+stops[0]+"/departures?lineId="+line); rec.Code != 200 {
			t.Errorf("line %s: status %d, want 200", line, rec.Code)
		}
	}
}

func TestAbandonedClicksLeaveTheMoventisQueue(t *testing.T) {
	swapMovHTTP(t, movRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return movResp(http.StatusOK, "[]", nil), nil
	}))
	p := &movPoller{minGap: movMinGap}
	for range 120 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		_, _ = p.getInteractive(ctx, "/x")
		cancel()
	}
	if left := time.Until(p.interactiveUntil); left > movInteractiveGap {
		t.Fatalf("the next visitor's turn is %v away", left)
	}
}

func TestMoventisQueueStopsWhenHeldBack(t *testing.T) {
	calls := 0
	swapMovHTTP(t, movRoundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return movResp(http.StatusOK, "A", nil), nil
	}))
	p := &movPoller{minGap: time.Millisecond, until: time.Now().Add(50 * time.Millisecond)}
	done := make(chan error)
	go func() {
		_, err := p.get(context.Background(), "/x")
		done <- err
	}()
	time.Sleep(10 * time.Millisecond)
	p.throttled()
	if err := <-done; err != errMovThrottled || calls != 0 {
		t.Errorf("a waiting request: err %v, %d sent; want none sent", err, calls)
	}
	until := p.until
	p.clickFailed(errMovThrottled)
	p.clickFailed(http.ErrHandlerTimeout)
	if !p.until.Equal(until) || p.stats.Errors != 2 {
		t.Errorf("clicks moved the poller's turn by %v, errors %d", p.until.Sub(until), p.stats.Errors)
	}
}

func TestToolsAndAddressesHaveAShare(t *testing.T) {
	l := newAPILimiter()
	l.allow("GET", "/mcp", "a")
	for i := range l.analyticsLimit {
		if l.spend(kindAnalytics, "a") != 0 {
			t.Fatalf("question %d refused", i)
		}
	}
	if l.spend(kindAnalytics, "a") == 0 {
		t.Error("history tools have no limit")
	}
	if l.allow("GET", "/api/analytics/incidents", "a") == 0 {
		t.Error("the history has one share, by either door")
	}

	s := &Server{limiter: l}
	q := &xreq{r: httptest.NewRequest("GET", "/", nil), ip: "203.0.113.9"}
	l.allow("GET", "/api/plan", clientKey(q.ip))
	for range l.geocodeLimit {
		ctx := s.withAddressShare(q)
		if !mayAskAddress(ctx) || !mayAskAddress(ctx) {
			t.Fatal("refused within the share; a request counts once")
		}
	}
	if mayAskAddress(s.withAddressShare(q)) {
		t.Error("addresses have no limit")
	}
	if !mayAskAddress(context.Background()) {
		t.Error("the server's own searches are not counted")
	}
}

func TestPaceAndDailyShare(t *testing.T) {
	var p pace
	for i := range 5 {
		if ok := p.wait(time.Hour, time.Millisecond); ok != (i < 4) {
			t.Errorf("request %d of a burst: %v", i, ok)
		}
	}
	var d dailyShare
	day := time.Date(2026, 12, 24, 23, 0, 0, 0, time.UTC)
	if !d.take("a", 1, day) || d.take("a", 1, day) || !d.take("b", 1, day) || !d.take("a", 1, day.Add(2*time.Hour)) {
		t.Error("one each a day")
	}
}

func TestMadeUpStopsShareOneTimetable(t *testing.T) {
	s := newNetworkVehiclesTestServer(t, nil)
	lineScheduleCache.mu.Lock()
	kept := lineScheduleCache.entries
	lineScheduleCache.entries = map[string]lineScheduleCacheEntry{}
	lineScheduleCache.mu.Unlock()
	t.Cleanup(func() {
		lineScheduleCache.mu.Lock()
		lineScheduleCache.entries = kept
		lineScheduleCache.mu.Unlock()
	})
	for i := range 20 {
		if rec := serveReq(s, "GET", fmt.Sprintf("/api/line/mataro:1/schedule?stopId=zz%d", i), nil); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}
	}
	if n := len(lineScheduleCache.entries); n != 1 {
		t.Errorf("%d timetables kept, want 1", n)
	}
	now := time.Now()
	for i := range lineScheduleCacheMax + 5 {
		keepSchedule(fmt.Sprint(i), O(), now.Add(time.Duration(i)*time.Millisecond))
	}
	if n := len(lineScheduleCache.entries); n != lineScheduleCacheMax {
		t.Errorf("a full cache holds %d, want %d", n, lineScheduleCacheMax)
	}
}

func TestLiveArrivalsDoNotWaitForTheHistory(t *testing.T) {
	for _, op := range []string{"getMataroStopArrivals", "getMataroLiveVehicles"} {
		if !isLiveOp(op) || isReadOnlyDbOp(op) {
			t.Error(op)
		}
	}
	for range cap(heavyReads) {
		if takeHeavyRead(context.Background()) != nil {
			t.Fatal("refused")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if takeHeavyRead(ctx) == nil {
		t.Error("one too many")
	}
	for range cap(heavyReads) {
		<-heavyReads
	}
}

func TestProxyThatIsNotTrustedIsLoggedOnce(t *testing.T) {
	old := log.Writer()
	var out strings.Builder
	log.SetOutput(&out)
	untrustedProxyOnce = sync.Once{}
	t.Cleanup(func() { log.SetOutput(old); untrustedProxyOnce = sync.Once{} })
	trust, err := parseTrustedProxies("172.16.0.0/12")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{trust: trust}
	ask := func(from, forwarded string) {
		req := httptest.NewRequest("GET", "/api/health", nil)
		req.RemoteAddr = from + ":1234"
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}
		s.clientIP(req)
	}
	ask("172.18.0.3", "198.51.100.7")
	ask("10.0.0.5", "")
	if out.Len() != 0 {
		t.Fatalf("warned without a reason: %s", out.String())
	}
	ask("10.0.0.5", "198.51.100.7")
	ask("10.0.0.5", "198.51.100.8")
	if got := out.String(); strings.Count(got, "TRUSTED_PROXIES") != 1 || strings.Contains(got, "198.51") || strings.Contains(got, "10.0.0.5") {
		t.Fatalf("log = %q, want one line without addresses", got)
	}
}
