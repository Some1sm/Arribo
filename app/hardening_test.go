package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientKeyIPv4MappedAndIPv6Slash64(t *testing.T) {
	if got := clientKey("::ffff:192.0.2.10"); got != "192.0.2.10" {
		t.Fatalf("lowercase ipv4-mapped: got %q", got)
	}
	if got := clientKey("::FFFF:192.0.2.10"); got != "192.0.2.10" {
		t.Fatalf("uppercase ipv4-mapped: got %q", got)
	}
	a := clientKey("2001:db8:abcd:0012::1")
	b := clientKey("2001:db8:abcd:0012:ffff:ffff:ffff:ffff")
	if a != b {
		t.Fatalf("same /64 should map to same bucket: %q vs %q", a, b)
	}
	c := clientKey("2001:db8:abcd:0013::1")
	if a == c {
		t.Fatalf("different /64 should map to different buckets: %q", a)
	}
}

func TestRateLimiterEvictsInsteadOfGlobalLockout(t *testing.T) {
	l := newAPILimiter()
	l.maxClients = 3
	for _, ip := range []string{"1.1.1.1", "2.2.2.2", "3.3.3.3"} {
		if r := l.allow("GET", "/api/lines", ip); r != 0 {
			t.Fatalf("unexpected limit for %s: %d", ip, r)
		}
	}
	// A 4th distinct client must be allowed (evicting the oldest) instead of globally locked out.
	if r := l.allow("GET", "/api/lines", "4.4.4.4"); r != 0 {
		t.Fatalf("new client locked out when table full: retry=%d", r)
	}
	if len(l.clients) > l.maxClients {
		t.Fatalf("clients grew past maxClients: %d > %d", len(l.clients), l.maxClients)
	}
}

func TestParseQueryCapsSizeAndKeys(t *testing.T) {
	// Huge sparse-bracket query must not explode memory or produce nested arrays.
	var sb strings.Builder
	for i := 0; i < 200; i++ {
		if i > 0 {
			sb.WriteByte('&')
		}
		sb.WriteString("k")
		sb.WriteString(itoa(i))
		sb.WriteString("[999]=1")
	}
	q := parseQuery(sb.String())
	if q.Len() > maxQueryParams {
		t.Fatalf("parsed %d params, want <= %d", q.Len(), maxQueryParams)
	}
	q2 := parseQuery("a=1&b=hello+world&a=2")
	if q2.Str("b") != "hello world" {
		t.Fatalf("b=%q, want 'hello world'", q2.Str("b"))
	}
	arr, ok := q2.Get("a").([]any)
	if !ok || len(arr) != 2 || arr[0] != "1" || arr[1] != "2" {
		t.Fatalf("repeated key a=%#v", q2.Get("a"))
	}
}

func TestFetchResolvedInvalidatesOnFetchError(t *testing.T) {
	resets := 0
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusGone)
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	resolve := func(context.Context) (string, error) {
		calls++
		return srv.URL, nil
	}
	reset := func() { resets++ }

	_, err := fetchResolved(context.Background(), resolve, reset)
	if err == nil {
		t.Fatal("expected error on HTTP 410")
	}
	if calls != 1 || resets != 1 {
		t.Fatalf("expected 1 resolve and 1 reset on fetch failure, got calls=%d resets=%d", calls, resets)
	}
}

func TestRailItinJSONUsesPointCoordsSpeedAndSignedDelay(t *testing.T) {
	const depart = int64(1_800_000_000)
	it := railItin{
		From: railEnd{
			Agency: "renfe_rodalies", StopID: "MAT", Name: "Mataró",
			Lat: 41.533, Lon: 2.444,
			PointLat: 41.538, PointLon: 2.445, PointName: "Plaça Santa Anna",
			WalkM: 500,
		},
		To: railEnd{
			Agency: "renfe_rodalies", StopID: "SAN", Name: "Barcelona Sants",
			Lat: 41.379, Lon: 2.140,
			PointLat: 41.382, PointLon: 2.142, PointName: "Destí",
			WalkM: 400,
		},
		Legs: []railLeg{{
			Agency: "renfe_rodalies", Trip: "T1", Line: "R1", Dir: 0,
			BoardStop: "MAT", BoardName: "Mataró", BoardLat: 41.533, BoardLon: 2.444,
			AlightStop: "SAN", AlightName: "Barcelona Sants", AlightLat: 41.379, AlightLon: 2.140,
			Board: depart + 1800, Alight: depart + 3600, Delay: -120, Live: true, Stops: 8,
		}},
		Leave:    depart + 1800 - 120 - 600 - 60,
		Arrive:   depart + 3600 - 120 + 500,
		WalkM:    900,
		WalkSecs: 1100,
	}
	out := railItinJSON(it, depart, 60) // slower walking speed (60 m/min)
	w1 := out.ObjAt("walkToFirstStop")
	if w1 == nil {
		t.Fatal("missing walkToFirstStop")
	}
	fromPt, _ := w1.Get("from").([]any)
	if len(fromPt) != 2 || fromPt[0] != 41.538 || fromPt[1] != 2.445 {
		t.Fatalf("walkToFirstStop.from should be user point, got %#v", fromPt)
	}
	if w1.Str("fromName") != "Plaça Santa Anna" {
		t.Fatalf("walkToFirstStop.fromName=%q", w1.Str("fromName"))
	}
	// 500 * 1.25 / 60 * 60 = 625s (~10 min) instead of 80 m/min (~8 min)
	if w1.Num("durationSeconds") != 625 {
		t.Fatalf("walkToFirstStop.durationSeconds=%v, want 625", w1.Num("durationSeconds"))
	}
	// Initial wait should reflect ~18 min wait from depart (not hardcoded 1 min).
	if out.Num("initialWaitMinutes") <= 5 {
		t.Fatalf("initialWaitMinutes=%v, expected > 5", out.Num("initialWaitMinutes"))
	}
	legs, _ := out.Get("legs").([]any)
	leg0 := legs[0].(*Obj)
	if leg0.Num("delayMinutes") != -2 {
		t.Fatalf("early train delayMinutes=%v, want -2", leg0.Num("delayMinutes"))
	}
}

func TestFlightRecorderRegularBusLineReassignment(t *testing.T) {
	w := newWorld("test")
	fr := w.fr
	now := float64(time.Now().UnixMilli())
	fr.ingestVehicle(O("vehicleId", "2670", "lineId", "1", "lineCode", "L1", "lat", 41.53, "lon", 2.44, "observedAt", now, "isRealTime", true))
	fr.ingestVehicle(O("vehicleId", "2670", "lineId", "2", "lineCode", "L2", "lat", 41.54, "lon", 2.45, "observedAt", now+5000, "isRealTime", true))

	if l1 := fr.getLineVehicles("L1"); len(l1) != 0 {
		t.Fatalf("reassigned bus still indexed under L1: %d vehicles", len(l1))
	}
	l2 := fr.getLineVehicles("L2")
	if len(l2) != 1 || l2[0].(*Obj).Str("lineId") != "2" {
		t.Fatalf("reassigned bus not properly indexed under L2: %#v", l2)
	}
}

func TestHistoryDBClosedPreventsReopenAndWithTxRollsBack(t *testing.T) {
	dir := t.TempDir()
	h := &HistoryDB{dbPath: filepath.Join(dir, "test.db"), snapshotRetentionHours: 6, delayRetentionDays: 30}
	if !h.init() {
		t.Fatal("HistoryDB init failed")
	}
	// Verify withTx commits cleanly.
	if err := h.withTx(func() error {
		_, err := h.run("INSERT INTO rail_cancellations (agency_id, trip_id, service_date, line_code, headsign, scheduled_start, first_seen, last_seen) VALUES ('fgc','t1','20261124','S1','X',1000,1000,1000)")
		return err
	}); err != nil {
		t.Fatalf("withTx commit failed: %v", err)
	}
	// Verify closed DB cannot be reopened.
	h.close()
	if h.ensureOpen() {
		t.Fatal("ensureOpen() returned true after close()")
	}
}

func TestSendPipeBlocksHiddenDirectorySegments(t *testing.T) {
	res := newXres(httptest.NewRecorder(), &xreq{method: "GET"})
	r := res.sendPipe("/.git/config", sendOptions{root: t.TempDir()})
	if r.err == nil || r.err.status != 404 {
		t.Fatalf("expected 404 for /.git/config, got %+v", r.err)
	}
}

func TestIsValidYearMonth(t *testing.T) {
	if !isValidYearMonth("2026-11") {
		t.Fatal("2026-11 should be valid")
	}
	for _, bad := range []string{"9999-99", "2026-00", "2026-13", "1999-05", "abc"} {
		if isValidYearMonth(bad) {
			t.Fatalf("%q should be invalid", bad)
		}
	}
}

func TestJSMapDeleteOldest(t *testing.T) {
	m := newJSMap()
	if m.DeleteOldest() {
		t.Fatal("expected false on empty JSMap")
	}
	m.Set("a", 1)
	m.Set("b", 2)
	m.Set("c", 3)
	if !m.DeleteOldest() {
		t.Fatal("expected true on non-empty JSMap")
	}
	if m.Has("a") || len(m.Keys()) != 2 {
		t.Fatalf("expected oldest key 'a' evicted, len=2; got len=%d hasA=%v", len(m.Keys()), m.Has("a"))
	}
	if !m.DeleteOldest() || m.Has("b") || !m.Has("c") {
		t.Fatalf("expected 'b' evicted next, keeping 'c'")
	}
}

func TestFareNonMataroBusReturnsNil(t *testing.T) {
	testFareTable(t)
	leg := fareLegObj("bus", "A", "B", "2026-11-24T10:00:00.000Z", "2026-11-24T10:15:00.000Z")
	leg.Set("agencyId", "tmb")
	if got := itineraryFare(O("legs", []any{leg})); got != nil {
		t.Fatalf("expected nil fare for non-Mataró bus leg, got %#v", got)
	}
}

func TestHNearbyRejectsInvalidCoords(t *testing.T) {
	s := &Server{}
	for _, rawQuery := range []string{
		"lat=95&lon=2.44",
		"lat=41.54&lon=200",
		"lat=NaN&lon=2.44",
		"lat=abc&lon=2.44",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/nearby?"+rawQuery, nil)
		q := &xreq{method: http.MethodGet, query: parseQuery(rawQuery), r: req}
		res := newXres(rec, q)
		if err := s.hNearby(q, res); err != nil {
			t.Fatalf("hNearby(%s) returned error: %v", rawQuery, err)
		}
		if res.status != http.StatusBadRequest {
			t.Fatalf("hNearby(%s) status=%d, want 400 (body=%s)", rawQuery, res.status, string(res.body))
		}
	}
}

func TestParseIntOrHandlesInvalidInspectParams(t *testing.T) {
	if got := parseIntOr("abc", 60); got != 60 || math.IsNaN(got) {
		t.Fatalf("parseIntOr(abc, 60) = %v, want 60", got)
	}
	if got := parseIntOr("xyz", 5); got != 5 || math.IsNaN(got) {
		t.Fatalf("parseIntOr(xyz, 5) = %v, want 5", got)
	}
	if got := parseIntOr("NaN", 60); got != 60 || math.IsNaN(got) {
		t.Fatalf("parseIntOr(NaN, 60) = %v, want 60", got)
	}
	if got := parseIntOr("30", 60); got != 30 {
		t.Fatalf("parseIntOr(30, 60) = %v, want 30", got)
	}
}

func TestReadBoundedBytesPreservesRawBytesAndEnforcesLimit(t *testing.T) {
	raw := []byte{'M', 'a', 't', 'a', 'r', 0xf3} // "Mataró" in ISO-8859-1 (invalid UTF-8)
	got, err := readBoundedBytes(bytes.NewReader(raw), 16)
	if err != nil {
		t.Fatalf("readBoundedBytes returned unexpected error: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("readBoundedBytes altered bytes: got %x, want %x", got, raw)
	}
	if _, err := readBoundedBytes(bytes.NewReader(raw), 4); err == nil {
		t.Fatal("expected error when body exceeds maxBytes")
	}
}

func TestFetchTimetablePageEncoding(t *testing.T) {
	// ISO-8859-1 bytes for "Mataró - Plaça" (0xf3 = ó, 0xe7 = ç)
	latin1Bytes := []byte{'M', 'a', 't', 'a', 'r', 0xf3, ' ', '-', ' ', 'P', 'l', 'a', 0xe7, 'a'}
	utf8Bytes := []byte("Mataró - Plaça")

	cases := []struct {
		name        string
		contentType string
		body        []byte
		want        string
	}{
		{
			name:        "explicit iso-8859-1 header",
			contentType: "text/html; charset=ISO-8859-1",
			body:        latin1Bytes,
			want:        "Mataró - Plaça",
		},
		{
			name:        "explicit utf-8 header",
			contentType: "text/html; charset=utf-8",
			body:        utf8Bytes,
			want:        "Mataró - Plaça",
		},
		{
			name:        "missing content-type with latin-1 bytes",
			contentType: "",
			body:        latin1Bytes,
			want:        "Mataró - Plaça",
		},
		{
			name:        "missing content-type with valid utf-8 bytes",
			contentType: "",
			body:        utf8Bytes,
			want:        "Mataró - Plaça",
		},
		{
			name:        "explicit iso-8859-1 with utf-8-like sequence stays latin-1",
			contentType: "text/html; charset=iso-8859-1",
			body:        []byte{0xc3, 0xb3},
			want:        "Ã³",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				} else {
					w.Header()["Content-Type"] = nil
				}
				w.Write(tc.body)
			}))
			defer srv.Close()

			got, err := fetchTimetablePage(srv.URL)
			if err != nil {
				t.Fatalf("fetchTimetablePage failed: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q (%x), want %q (%x)", got, []byte(got), tc.want, []byte(tc.want))
			}
		})
	}
}

func TestIngestionDaemonTaskAndEveryRecoverPanics(t *testing.T) {
	w := newWorld("worker-test")
	stop := make(chan struct{})
	d := &IngestionDaemon{
		w:      w,
		stopCh: stop,
	}

	// Direct task panic must recover and release d.w.mu.
	d.task(stop, func() {
		panic("boom daemon task")
	})
	if !w.mu.TryLock() {
		t.Fatal("d.w.mu remained locked after panicking task")
	}
	w.mu.Unlock()

	// Periodic every() task panic must recover, release d.w.mu, reset running flag,
	// and allow subsequent ticks to execute.
	var calls atomic.Int32
	secondRan := make(chan struct{})
	d.every(stop, 10*time.Millisecond, func() {
		n := calls.Add(1)
		if n == 1 {
			panic("boom periodic tick")
		}
		if n == 2 {
			close(secondRan)
		}
	})

	select {
	case <-secondRan:
	case <-time.After(2 * time.Second):
		d.cancelTimers()
		d.wg.Wait()
		t.Fatalf("subsequent every() tick did not run after panic (calls=%d)", calls.Load())
	}

	d.cancelTimers()
	d.wg.Wait()

	if !w.mu.TryLock() {
		t.Fatal("d.w.mu remained locked after every() panic recovery")
	}
	w.mu.Unlock()
}

func TestFlightRecorderAutoExtrapolationRecoversPanic(t *testing.T) {
	w := newWorld("fr-test")
	fr := w.fr
	fr.extrapolationInterval = 10 * time.Millisecond

	// Inject a corrupt non-*Obj entry so extrapolateStaleVehicles panics on type assertion.
	fr.vehicles.Set("corrupt", "not-an-obj")

	// Direct tick must recover and unlock w.mu.
	fr.runAutoExtrapolationTick()
	if !w.mu.TryLock() {
		t.Fatal("f.w.mu remained locked after panicking runAutoExtrapolationTick")
	}
	w.mu.Unlock()

	// Start the background ticker goroutine with the corrupt entry still present.
	w.mu.Lock()
	fr.startAutoExtrapolation()
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		fr.setAutoExtrapolation(false)
		w.mu.Unlock()
	}()

	// Allow at least one panicking tick to run, then acquire w.mu to prove it was unlocked,
	// clear the corrupt entry, and add a stale vehicle that a subsequent tick must evict.
	time.Sleep(35 * time.Millisecond)

	w.mu.Lock()
	fr.vehicles.Delete("corrupt")
	staleTime := float64(nowMs()) - fr.maxExtrapolationMs - 10_000
	fr.vehicles.Set("stale-1", O("vehicleId", "stale-1", "lineCode", "L1", "observedAt", staleTime))
	w.mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		_, exists := fr.vehicles.Get("stale-1")
		w.mu.Unlock()
		if !exists {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("auto-extrapolation ticker did not process subsequent tick after panic")
}

func TestWorkerBridgeConsumeRecoversPanic(t *testing.T) {
	s := newWorld("server-consume-test")
	b := newWorkerBridge(s, nil)
	defer func() {
		b.outbox.close()
		<-b.consumeDone
	}()

	var calls atomic.Int32
	secondHandled := make(chan struct{})
	b.onStatusChange(func() {
		n := calls.Add(1)
		if n == 1 {
			panic("boom status listener")
		}
		if n == 2 {
			close(secondHandled)
		}
	})

	b.outbox.push(serverMsg{typ: "PONG"})
	b.outbox.push(serverMsg{typ: "PONG"})

	select {
	case <-secondHandled:
	case <-time.After(2 * time.Second):
		t.Fatalf("WorkerBridge.consume stopped after panic (calls=%d)", calls.Load())
	}

	s.mu.Lock()
	s.mu.Unlock()
}

func TestWorkerBridgeHeartbeatRecoversPanics(t *testing.T) {
	t.Run("ping", func(t *testing.T) {
		s := newWorld("server-ping-test")
		b := newWorkerBridge(s, nil)
		b.pingInterval = 10 * time.Millisecond
		b.watchdogInterval = time.Hour
		defer func() {
			s.mu.Lock()
			b.stopHeartbeat()
			s.mu.Unlock()
			b.outbox.close()
			<-b.consumeDone
		}()

		// Worker with nil inbox forces b.send("PING") to panic.
		b.mu.Lock()
		b.worker = &Worker{}
		b.mu.Unlock()

		s.mu.Lock()
		b.startHeartbeat()
		s.mu.Unlock()

		// Wait for at least one panicking ping tick, then verify s.mu is unlocked
		// and replace the worker with a valid inbox to confirm subsequent pings run.
		time.Sleep(35 * time.Millisecond)

		inbox := newMsgQueue[workerMsg]()
		s.mu.Lock()
		b.mu.Lock()
		b.worker = &Worker{inbox: inbox}
		b.mu.Unlock()
		s.mu.Unlock()

		gotPing := make(chan struct{})
		go func() {
			defer close(gotPing)
			m, ok := inbox.pop()
			if ok && m.typ == "PING" {
				return
			}
		}()

		select {
		case <-gotPing:
		case <-time.After(2 * time.Second):
			inbox.close()
			t.Fatal("heartbeat ping ticker did not send subsequent PING after panic")
		}
		inbox.close()
	})

	t.Run("watchdog", func(t *testing.T) {
		s := newWorld("server-watchdog-test")
		b := newWorkerBridge(s, nil)
		b.pingInterval = time.Hour
		b.watchdogInterval = 10 * time.Millisecond
		defer func() {
			s.mu.Lock()
			b.stopHeartbeat()
			s.mu.Unlock()
			b.outbox.close()
			<-b.consumeDone
		}()

		inbox := newMsgQueue[workerMsg]()
		defer inbox.close()
		b.mu.Lock()
		b.worker = &Worker{inbox: inbox}
		b.mu.Unlock()
		b.receivedReady = false
		b.startedAt = float64(nowMs()) - 120_000

		var calls atomic.Int32
		secondTick := make(chan struct{})
		b.onStatusChange(func() {
			n := calls.Add(1)
			if n == 1 {
				panic("boom watchdog listener")
			}
			if n == 2 {
				close(secondTick)
			}
		})

		s.mu.Lock()
		b.startHeartbeat()
		s.mu.Unlock()

		select {
		case <-secondTick:
		case <-time.After(2 * time.Second):
			t.Fatalf("heartbeat watchdog ticker did not run subsequent tick after panic (calls=%d)", calls.Load())
		}

		s.mu.Lock()
		s.mu.Unlock()
	})
}

func makeJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestRecoverRunCatchesAndLogsPanic(t *testing.T) {
	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)

	if recoverRun("TestComponent", func() {}) {
		t.Fatal("recoverRun returned true for non-panicking callback")
	}

	if !recoverRun("TestComponent", func() { panic("injected test panic") }) {
		t.Fatal("recoverRun returned false for panicking callback")
	}

	logged := buf.String()
	if !strings.Contains(logged, "[TestComponent] Recovered panic: injected test panic") {
		t.Fatalf("expected component label and panic message in log, got:\n%s", logged)
	}
	if !strings.Contains(logged, "TestRecoverRunCatchesAndLogsPanic") {
		t.Fatalf("expected stack trace in log, got:\n%s", logged)
	}
}

func TestRtPollerAndRefresherRecoverPanics(t *testing.T) {
	t.Run("rtPoller", func(t *testing.T) {
		origHTTP := rtHTTP
		var vehCalls atomic.Int32
		secondVeh := make(chan struct{})
		rtHTTP = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if strings.Contains(req.URL.Path, "vehicles") {
					n := vehCalls.Add(1)
					if n == 1 {
						panic("boom rt vehicles tick")
					}
					if n == 2 {
						close(secondVeh)
					}
					return makeJSONResponse(http.StatusOK, ""), nil
				}
				return makeJSONResponse(http.StatusOK, ""), nil
			}),
		}
		defer func() { rtHTTP = origHTTP }()

		ctx, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		p := &rtPoller{
			src: rtSource{
				AgencyID:     "test_rt_panic",
				vehicleURL:   func(context.Context) (string, error) { return "http://rt-panic.invalid/vehicles", nil },
				vehicleEvery: 15 * time.Millisecond,
				tripEvery:    time.Hour,
			},
			guard: newUpstreamBackoff(),
		}
		wg.Add(1)
		go p.run(ctx, &wg)

		select {
		case <-secondVeh:
		case <-time.After(3 * time.Second):
			cancel()
			wg.Wait()
			t.Fatalf("rtPoller did not run subsequent vehicle tick after panic (calls=%d)", vehCalls.Load())
		}
		cancel()
		wg.Wait()

		if !p.mu.TryLock() {
			t.Fatal("rtPoller.mu remained locked after panic recovery")
		}
		p.mu.Unlock()
	})

	t.Run("refresher", func(t *testing.T) {
		origEvery := gtfsCheckEvery
		origTransport := gtfsDownloadTransport
		gtfsCheckEvery = 15 * time.Millisecond
		defer func() {
			gtfsCheckEvery = origEvery
			gtfsDownloadTransport = origTransport
		}()

		t.Setenv("DATA_DIR", t.TempDir())
		var calls atomic.Int32
		secondTick := make(chan struct{})
		gtfsDownloadTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			n := calls.Add(1)
			if n == 1 {
				panic("boom timetable refresher tick")
			}
			if n == 2 {
				close(secondTick)
			}
			return nil, errors.New("offline test")
		})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			runTimetableRefresher(ctx, []rtSource{{
				AgencyID:  "test_refresher_panic",
				staticURL: "http://refresher-panic.invalid/gtfs.zip",
			}})
		}()

		select {
		case <-secondTick:
		case <-time.After(3 * time.Second):
			cancel()
			<-done
			t.Fatalf("runTimetableRefresher did not run subsequent tick after panic (calls=%d)", calls.Load())
		}
		cancel()
		<-done
	})
}

func TestAmbAndSagalesPollersRecoverPanics(t *testing.T) {
	t.Run("ambVehPoller", func(t *testing.T) {
		origHTTP := ambVehHTTP
		origGap := ambVehGap
		ambVehGap = 15 * time.Millisecond
		var calls atomic.Int32
		secondRan := make(chan struct{})
		ambVehHTTP = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				n := calls.Add(1)
				if n == 1 {
					panic("boom amb vehicles tick")
				}
				if n == 2 {
					close(secondRan)
				}
				return makeJSONResponse(http.StatusOK, `[]`), nil
			}),
		}
		defer func() {
			ambVehHTTP = origHTTP
			ambVehGap = origGap
			upstreamGuard.reset("amb_veh:" + upstreamHostKey(ambVehURL))
		}()

		p := &ambVehPoller{key: "test-key"}
		ctx, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		wg.Add(1)
		go p.run(ctx, &wg)

		select {
		case <-secondRan:
		case <-time.After(3 * time.Second):
			cancel()
			wg.Wait()
			t.Fatalf("ambVehPoller did not run subsequent tick after panic (calls=%d)", calls.Load())
		}
		cancel()
		wg.Wait()

		if !p.mu.TryLock() {
			t.Fatal("ambVehPoller.mu remained locked after panic recovery")
		}
		p.mu.Unlock()
	})

	t.Run("sagalesPoller", func(t *testing.T) {
		origMin := sagalesMinGap
		origJitter := sagalesJitterMs
		sagalesMinGap = 10 * time.Millisecond
		sagalesJitterMs = 1
		defer func() {
			sagalesMinGap = origMin
			sagalesJitterMs = origJitter
		}()

		var calls atomic.Int32
		secondRan := make(chan struct{})
		p := &sagalesPoller{
			lineIDs: []int{999},
			baseURL: "http://sagales-panic.invalid/real-time-bus",
			client: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					n := calls.Add(1)
					if n == 1 {
						panic("boom sagales pollOne")
					}
					if n == 2 {
						close(secondRan)
					}
					return makeJSONResponse(http.StatusOK, `{}`), nil
				}),
			},
			guard:       newUpstreamBackoff(),
			lines:       map[int]*sagalesLineMeta{},
			byCode:      map[string][]int{},
			buses:       map[string][]sagalesBus{},
			preds:       map[string][]sagalesStopPred{},
			stopName:    map[string]string{},
			lastActive:  map[string]time.Time{},
			staticTried: map[string]bool{},
		}
		ctx, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		wg.Add(1)
		go p.run(ctx, &wg)

		select {
		case <-secondRan:
		case <-time.After(3 * time.Second):
			cancel()
			wg.Wait()
			t.Fatalf("sagalesPoller did not run subsequent tick after panic (calls=%d)", calls.Load())
		}
		cancel()
		wg.Wait()

		if !p.mu.TryLock() {
			t.Fatal("sagalesPoller.mu remained locked after panic recovery")
		}
		p.mu.Unlock()
	})
}

func TestMovAlertsPollerRecoversPanic(t *testing.T) {
	origHTTP := movHTTP
	origGap := movAlertsGap
	origLive := movLive.Swap(nil)
	movAlertsGap = 15 * time.Millisecond
	var calls atomic.Int32
	secondRan := make(chan struct{})
	movHTTP = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			n := calls.Add(1)
			if n == 1 {
				panic("boom moventis alerts tick")
			}
			if n == 2 {
				close(secondRan)
			}
			return makeJSONResponse(http.StatusOK, `[]`), nil
		}),
	}
	defer func() {
		movHTTP = origHTTP
		movAlertsGap = origGap
		movLive.Store(origLive)
		movAlertsLive.Store(nil)
	}()

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	startMovAlertsPoller(ctx, &wg)

	select {
	case <-secondRan:
	case <-time.After(3 * time.Second):
		cancel()
		wg.Wait()
		t.Fatalf("startMovAlertsPoller did not run subsequent tick after panic (calls=%d)", calls.Load())
	}
	cancel()
	wg.Wait()
}

func TestRequestFanOutGoroutinesRecoverPanics(t *testing.T) {
	t.Run("tmbBusLineBuses", func(t *testing.T) {
		t.Setenv("ARRIBO_TMB", "1")
		t.Setenv("TMB_APP_ID", "test-id")
		t.Setenv("TMB_APP_KEY", "test-key")

		origHTTP := rtHTTP
		tmbBusCache.mu.Lock()
		tmbBusCache.entries = map[string]tmbBusCacheEntry{}
		tmbBusCache.negUntil = map[string]time.Time{}
		tmbBusCache.inflight = map[string]chan struct{}{}
		tmbBusCache.mu.Unlock()
		tmbBusLineCache.mu.Lock()
		tmbBusLineCache.entries = map[string]tmbBusLineCacheEntry{}
		tmbBusLineCache.mu.Unlock()

		var goodCalls atomic.Int32
		var panicCalls atomic.Int32
		rtHTTP = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if strings.Contains(req.URL.Path, "/parades/1001") {
					panicCalls.Add(1)
					panic("boom tmb stop 1001")
				}
				goodCalls.Add(1)
				return makeJSONResponse(http.StatusOK, `{"status":"success","data":{"ibus":[{"line":"H12","t-in-s":120,"destination":"Gornal"}]}}`), nil
			}),
		}
		defer func() {
			rtHTTP = origHTTP
		}()

		op := &rtCatalogOp{
			AgencyID: "tmb_bus",
			Lines:    []rtRoute{{Code: "H12", Name: "H12"}},
			Profiles: map[string]*rtLineProfile{
				"H12": {
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Stops: []rtLineStop{
							{ID: "2.1000", Name: "Stop 0", Lat: 41.37, Lon: 2.16},
							{ID: "2.1001", Name: "Stop 1", Lat: 41.38, Lon: 2.17},
							{ID: "2.1002", Name: "Stop 2", Lat: 41.39, Lon: 2.18},
							{ID: "2.1003", Name: "Stop 3", Lat: 41.40, Lon: 2.19},
						},
					}},
				},
			},
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = tmbBusLineBuses(ctx, op, "H12", "both", time.Now())

		if panicCalls.Load() == 0 {
			t.Fatal("expected panicking TMB stop goroutine to run")
		}
		if goodCalls.Load() == 0 {
			t.Fatal("expected non-panicking TMB stop goroutine to complete")
		}
		if !tmbBusCache.mu.TryLock() {
			t.Fatal("tmbBusCache.mu remained locked after fan-out panic")
		}
		tmbBusCache.mu.Unlock()
		if !tmbBusLineCache.mu.TryLock() {
			t.Fatal("tmbBusLineCache.mu remained locked after fan-out panic")
		}
		tmbBusLineCache.mu.Unlock()
	})

	t.Run("gironaLiveDeparturesAndBusLineBuses", func(t *testing.T) {
		t.Setenv("ARRIBO_GIRONA", "1")

		origHTTP := rtHTTP
		origURL := gironaAppBusURL
		gironaAppBusURL = "http://girona-panic.invalid/busos_json.php"
		gironaCache.mu.Lock()
		gironaCache.entries = map[string]gironaCacheEntry{}
		gironaCache.negUntil = map[string]time.Time{}
		gironaCache.inflight = map[string]chan struct{}{}
		gironaCache.mu.Unlock()
		gironaLineCache.mu.Lock()
		gironaLineCache.entries = map[string]gironaLineCacheEntry{}
		gironaLineCache.mu.Unlock()

		var goodCalls atomic.Int32
		var busLinePanics atomic.Int32
		rtHTTP = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				q := req.URL.Query()
				if q.Get("dir") == "anada" {
					panic("boom girona liveDepartures")
				}
				if q.Get("codi") == "2001" {
					busLinePanics.Add(1)
					panic("boom girona stop 2001")
				}
				goodCalls.Add(1)
				return makeJSONResponse(http.StatusOK, `{"contingut":"<p>4 min</p>"}`), nil
			}),
		}
		defer func() {
			rtHTTP = origHTTP
			gironaAppBusURL = origURL
			upstreamGuard.reset("girona:" + upstreamHostKey("http://girona-panic.invalid/busos_json.php"))
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		// 1. gironaLiveDepartures fan-out across anada/tornada.
		dep := gironaLiveDepartures(ctx, gironaAgencyID, rtLineStop{ID: "2002", Name: "Plaça"}, "L1", "both", time.Now())
		if dep == nil {
			t.Fatal("expected gironaLiveDepartures to return live data from non-panicking direction")
		}

		// 2. gironaBusLineBuses fan-out across stops.
		op := &rtCatalogOp{
			AgencyID: gironaAgencyID,
			Lines:    []rtRoute{{Code: "L1", Name: "L1"}},
			Profiles: map[string]*rtLineProfile{
				"L1": {
					Directions: []rtLineDirection{{
						DirectionID: 1,
						Stops: []rtLineStop{
							{ID: "2000", Name: "Stop 0", Lat: 41.97, Lon: 2.81},
							{ID: "2001", Name: "Stop 1", Lat: 41.98, Lon: 2.82},
							{ID: "2002", Name: "Stop 2", Lat: 41.99, Lon: 2.83},
							{ID: "2003", Name: "Stop 3", Lat: 42.00, Lon: 2.84},
						},
					}},
				},
			},
		}
		_ = gironaBusLineBuses(ctx, gironaAgencyID, op, "L1", "both", time.Now())

		if busLinePanics.Load() == 0 {
			t.Fatal("expected panicking Girona stop goroutine to run")
		}
		if goodCalls.Load() == 0 {
			t.Fatal("expected non-panicking Girona goroutine to complete")
		}
		if !gironaCache.mu.TryLock() {
			t.Fatal("gironaCache.mu remained locked after fan-out panic")
		}
		gironaCache.mu.Unlock()
		if !gironaLineCache.mu.TryLock() {
			t.Fatal("gironaLineCache.mu remained locked after fan-out panic")
		}
		gironaLineCache.mu.Unlock()
	})

	t.Run("reusBusLineBuses", func(t *testing.T) {
		t.Setenv("ARRIBO_REUS", "1")

		origHTTP := rtHTTP
		reusStopCache.mu.Lock()
		reusStopCache.entries = map[string]reusCacheEntry{}
		reusStopCache.mu.Unlock()
		reusLineCache.mu.Lock()
		reusLineCache.entries = map[string]reusLineCacheEntry{}
		reusLineCache.mu.Unlock()

		var goodCalls atomic.Int32
		var panicCalls atomic.Int32
		rtHTTP = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/3001") {
					panicCalls.Add(1)
					panic("boom reus stop 3001")
				}
				goodCalls.Add(1)
				return makeJSONResponse(http.StatusOK, `{"timetoarrival":3}`), nil
			}),
		}
		defer func() {
			rtHTTP = origHTTP
			upstreamGuard.reset("reus:" + upstreamHostKey(reusLiveBaseURL))
		}()

		op := &rtCatalogOp{
			AgencyID: reusAgencyID,
			Lines:    []rtRoute{{Code: "L10", Name: "L10"}},
			Profiles: map[string]*rtLineProfile{
				"L10": {
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Stops: []rtLineStop{
							{ID: "3000", Name: "Stop 0", Lat: 41.14, Lon: 1.09},
							{ID: "3001", Name: "Stop 1", Lat: 41.15, Lon: 1.10},
							{ID: "3002", Name: "Stop 2", Lat: 41.16, Lon: 1.11},
							{ID: "3003", Name: "Stop 3", Lat: 41.17, Lon: 1.12},
						},
					}},
				},
			},
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = reusBusLineBuses(ctx, op, "L10", "both", time.Now())

		if panicCalls.Load() == 0 {
			t.Fatal("expected panicking Reus stop goroutine to run")
		}
		if goodCalls.Load() == 0 {
			t.Fatal("expected non-panicking Reus stop goroutine to complete")
		}
		if !reusStopCache.mu.TryLock() {
			t.Fatal("reusStopCache.mu remained locked after fan-out panic")
		}
		reusStopCache.mu.Unlock()
		if !reusLineCache.mu.TryLock() {
			t.Fatal("reusLineCache.mu remained locked after fan-out panic")
		}
		reusLineCache.mu.Unlock()
	})
}

func TestFgcAccessFlightRecoversPanic(t *testing.T) {
	origHTTP := rtHTTP
	rtHTTP = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			panic("boom fgc access flight")
		}),
	}
	fgcAccessMu.Lock()
	fgcAccessCache = map[string]fgcAccessEntry{}
	fgcAccessFlights = map[string]*fgcAccessFlight{}
	fgcAccessMu.Unlock()
	defer func() {
		rtHTTP = origHTTP
		upstreamGuard.reset(fgcMetaBackoffKey)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	done := make(chan struct{})
	var instr, line string
	var found bool
	go func() {
		defer close(done)
		instr, line, found = fgcAccessibleItinerary(ctx, "PLAÇA CATALUNYA", "SARRIÀ")
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("fgcAccessibleItinerary hung waiting on f.done after singleflight panic")
	}

	if found || instr != "" || line != "" {
		t.Fatalf("expected empty result after panic, got (%q, %q, %v)", instr, line, found)
	}
	if !fgcAccessMu.TryLock() {
		t.Fatal("fgcAccessMu remained locked after singleflight panic")
	}
	remaining := len(fgcAccessFlights)
	fgcAccessMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected fgcAccessFlights to be cleaned up, got %d entries", remaining)
	}
}

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestPlannerWalkBatchAndWalkGeoRecoverPanic(t *testing.T) {
	t.Run("runWalkBatch recovers panic and allows subsequent routing", func(t *testing.T) {
		var logBuf syncLogBuffer
		origLog := log.Writer()
		log.SetOutput(&logBuf)
		defer log.SetOutput(origLog)

		origWalkURL := walkRouter.url
		origWalkKey := walkRouter.key
		origWalkCache := walkRouter.cache
		origWalkOrder := walkRouter.order
		origWalkPending := walkRouter.pending
		origWalkActive := walkRouter.active
		origHTTP := defaultHTTPClient
		defer func() {
			walkRouter.mu.Lock()
			walkRouter.url = origWalkURL
			walkRouter.key = origWalkKey
			walkRouter.cache = origWalkCache
			walkRouter.order = origWalkOrder
			walkRouter.pending = origWalkPending
			walkRouter.active = origWalkActive
			walkRouter.mu.Unlock()
			defaultHTTPClient = origHTTP
			upstreamGuard.reset("ors:walk-panic.invalid")
		}()

		walkRouter.mu.Lock()
		walkRouter.url = "http://walk-panic.invalid"
		walkRouter.key = ""
		walkRouter.cache = map[string]*walkCacheEntry{}
		walkRouter.order = nil
		walkRouter.pending = map[string]*walkFlight{}
		walkRouter.active = 0
		walkRouter.mu.Unlock()

		var shouldPanic atomic.Bool
		shouldPanic.Store(true)
		var panicCount atomic.Int32
		var okCount atomic.Int32
		defaultHTTPClient = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if shouldPanic.Load() {
					panicCount.Add(1)
					panic("boom ors walk transport")
				}
				okCount.Add(1)
				body := `{"features":[{"properties":{"summary":{"distance":120,"duration":90}},"geometry":{"type":"LineString","coordinates":[[2.4440,41.5390],[2.4445,41.5395]]}}]}`
				return makeJSONResponse(http.StatusOK, body), nil
			}),
		}

		ensurePlannerTestSchedules(t)
		w := newWorld("test-walk-panic")
		trk := w.tracker
		for _, id := range []string{"1011", "1012"} {
			trk.allStopsMap.Set(id, O("id", id, "name", "Parada "+id, "latitude", 41.539, "longitude", 2.444))
		}
		futureISO := time.UnixMilli(nowMs() + 5*60*1000).UTC().Format(time.RFC3339)
		w.siri.rpc = func(op string, args *Obj) (any, error) {
			if op == "getMataroStopArrivals" {
				return []any{
					O(
						"lineId", args.Str("lineRef"),
						"direction", "0",
						"expectedIso", futureISO,
						"aimedIso", futureISO,
						"departureTime", madridTime(nowMs()+5*60*1000).Format("15:04"),
						"minutesAway", 5.0,
						"isRealTime", true,
					),
				}, nil
			}
			return []any{}, nil
		}

		walkA := []float64{41.5390, 2.4440}
		walkB := []float64{41.5395, 2.4445}
		walkC := []float64{41.5400, 2.4450}
		candidates := []*Obj{
			makeSyntheticCandidate("1", "0", "1011", "1099", walkA, walkB, 10),
			makeSyntheticCandidate("2", "0", "1012", "1098", walkA, walkC, 11),
		}

		w.mu.Lock()
		_, err := evaluateJourneys(w, candidates, trk, planOptions{preference: "fastest"})
		w.mu.Unlock()

		if !errors.Is(err, errRecoveredPanic) {
			t.Fatalf("expected errRecoveredPanic from evaluateJourneys, got %v", err)
		}
		if panicCount.Load() == 0 {
			t.Fatal("expected panicking walk transport to be invoked")
		}
		if !strings.Contains(logBuf.String(), "[Planner:walkRoute] Recovered panic:") {
			t.Fatalf("expected Planner:walkRoute panic log, got:\n%s", logBuf.String())
		}
		if !walkRouter.mu.TryLock() {
			t.Fatal("walkRouter.mu remained locked after panic")
		}
		pendingLen := len(walkRouter.pending)
		active := walkRouter.active
		walkRouter.cache = map[string]*walkCacheEntry{}
		walkRouter.order = nil
		walkRouter.mu.Unlock()
		if pendingLen != 0 || active != 0 {
			t.Fatalf("expected walkRouter pending=0 active=0 after panic, got pending=%d active=%d", pendingLen, active)
		}

		// Subsequent call with healthy transport succeeds.
		shouldPanic.Store(false)
		candidates2 := []*Obj{
			makeSyntheticCandidate("1", "0", "1011", "1099", walkA, walkB, 10),
		}
		w.mu.Lock()
		got, err := evaluateJourneys(w, candidates2, trk, planOptions{preference: "fastest"})
		w.mu.Unlock()
		if err != nil {
			t.Fatalf("expected subsequent evaluateJourneys to succeed, got %v", err)
		}
		if len(got) == 0 {
			t.Fatal("expected subsequent evaluateJourneys to return itineraries")
		}
		if okCount.Load() == 0 {
			t.Fatal("expected subsequent walk transport call to run")
		}
	})

	t.Run("pedestrianRouter.route unlocks mutex if cacheSet panics", func(t *testing.T) {
		origHTTP := defaultHTTPClient
		defaultHTTPClient = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return nil, errors.New("offline")
			}),
		}
		defer func() {
			defaultHTTPClient = origHTTP
			upstreamGuard.reset("ors:walk-cache-panic.invalid")
		}()

		// Nil cache map causes pr.cacheSet to panic on map assignment while pr.mu is held.
		pr := &pedestrianRouter{
			url:      "http://walk-cache-panic.invalid",
			timeout:  time.Second,
			maxEntry: 8,
			cache:    nil,
			pending:  map[string]*walkFlight{},
		}
		panicked := recoverRun("TestWalkCacheSet", func() {
			_, _ = pr.route(context.Background(), []float64{41.5390, 2.4440}, []float64{41.5395, 2.4445}, 80, &walkBudget{remaining: 4})
		})
		if !panicked {
			t.Fatal("expected panic from nil pr.cache in pr.cacheSet")
		}
		if !pr.mu.TryLock() {
			t.Fatal("pedestrianRouter.mu remained locked after panic in cacheSet")
		}
		pendingLen := len(pr.pending)
		active := pr.active
		pr.mu.Unlock()
		if pendingLen != 0 || active != 0 {
			t.Fatalf("expected pending=0 active=0 after cacheSet panic, got pending=%d active=%d", pendingLen, active)
		}
	})
}

func TestRailPlanFanOutRecoversPanics(t *testing.T) {
	baseFeed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"FGC,FGC,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"RL1,FGC,L1,Alpha - Beta,1,7C7CBF,FFFFFF\n" +
			"RL2,FGC,L2,Gamma - Delta,1,008000,FFFFFF\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"RL1,ALL,t_l1_day,Beta,0\n" +
			"RL2,ALL,t_l2_day,Delta,0\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"BCN_A,Estacio Alpha,41.3850,2.1700,0,\n" +
			"BCN_B,Estacio Beta,41.3990,2.1700,0,\n" +
			"BCN_C,Estacio Gamma,41.4300,2.2100,0,\n" +
			"BCN_D,Estacio Delta,41.4500,2.2300,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"t_l1_day,10:15:00,10:15:00,BCN_A,1\n" +
			"t_l1_day,10:25:00,10:25:00,BCN_B,2\n" +
			"t_l2_day,10:45:00,10:45:00,BCN_C,1\n" +
			"t_l2_day,11:00:00,11:00:00,BCN_D,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
	}

	dayDepart := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()

	injectNilDB := func(t *testing.T, k *Worker, agency string) {
		t.Helper()
		p := gtfsTimetablePath(agency)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir timetable dir: %v", err)
		}
		if err := os.WriteFile(p, []byte("placeholder"), 0o600); err != nil {
			t.Fatalf("write placeholder timetable: %v", err)
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat placeholder timetable: %v", err)
		}
		k.railTT.mu.Lock()
		if k.railTT.open == nil {
			k.railTT.open = map[string]*rtTimetable{}
			k.railTT.mod = map[string]time.Time{}
		}
		k.railTT.open[agency] = &rtTimetable{db: nil}
		k.railTT.mod[agency] = fi.ModTime()
		k.railTT.mu.Unlock()
	}

	t.Run("railPlanOp spawn recovers panic and subsequent query succeeds", func(t *testing.T) {
		var logBuf syncLogBuffer
		origLog := log.Writer()
		log.SetOutput(&logBuf)
		defer log.SetOutput(origLog)

		k := setupRailPlanTestEnv(t, "fgc", baseFeed)
		// Poison fgc timetable handle with nil db so spawn goroutine panics.
		p := gtfsTimetablePath("fgc")
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat fgc timetable: %v", err)
		}
		k.railTT.mu.Lock()
		k.railTT.open = map[string]*rtTimetable{"fgc": {db: nil}}
		k.railTT.mod = map[string]time.Time{"fgc": fi.ModTime()}
		k.railTT.mu.Unlock()

		args := O(
			"from", O("typed", "Estacio Alpha", "name", "Estacio Alpha", "lat", 41.3850, "lon", 2.1700, "hasPoint", true),
			"to", O("typed", "Estacio Beta", "name", "Estacio Beta", "lat", 41.3990, "lon", 2.1700, "hasPoint", true),
			"departUnix", float64(dayDepart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		_, err = k.railPlanOp(context.Background(), args)
		if !errors.Is(err, errRecoveredPanic) {
			t.Fatalf("expected errRecoveredPanic from railPlanOp, got %v", err)
		}
		if !strings.Contains(logBuf.String(), "[RailPlan:query] Recovered panic:") {
			t.Fatalf("expected RailPlan:query panic log, got:\n%s", logBuf.String())
		}

		// Clear poisoned handle so railTT reopens real SQLite DB and verify subsequent query succeeds.
		k.railTT.close()
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("expected subsequent railPlanOp to succeed, got %v", err)
		}
		if len(res.(*Obj).Arr("itineraries")) == 0 {
			t.Fatal("expected itineraries on subsequent healthy railPlanOp")
		}
	})

	t.Run("railPlanOp midQuery recovers panic in 3-leg fallback", func(t *testing.T) {
		var logBuf syncLogBuffer
		origLog := log.Writer()
		log.SetOutput(&logBuf)
		defer log.SetOutput(origLog)

		k := setupRailPlanTestEnv(t, "fgc", baseFeed)
		// Register a renfe_rodalies stop at BCN_C coordinates so bridgeStopsForSecond includes renfe_rodalies.
		rodOp := &rtCatalogOp{
			AgencyID: "renfe_rodalies",
			Mode:     "rail",
			Lines:    []rtRoute{{Code: "R1", Name: "R1"}},
			Profiles: map[string]*rtLineProfile{
				"R1": {
					Code: "R1",
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Stops: []rtLineStop{
							{ID: "ROD_MID", Name: "Rodalies Bridge", Lat: 41.4300, Lon: 2.2100},
						},
					}},
				},
			},
		}
		prevRod, hadPrevRod := rtCatalog.Load("renfe_rodalies")
		rtCatalog.Store("renfe_rodalies", rodOp)
		t.Cleanup(func() {
			if hadPrevRod {
				rtCatalog.Store("renfe_rodalies", prevRod)
			} else {
				rtCatalog.Delete("renfe_rodalies")
			}
		})
		injectNilDB(t, k, "renfe_rodalies")

		args := O(
			"from", O("typed", "Estacio Alpha", "name", "Estacio Alpha", "lat", 41.3850, "lon", 2.1700, "hasPoint", true),
			"to", O("typed", "Estacio Delta", "name", "Estacio Delta", "lat", 41.4500, "lon", 2.2300, "hasPoint", true),
			"departUnix", float64(dayDepart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("expected railPlanOp 3-leg fallback to recover cleanly, got err=%v", err)
		}
		if res == nil {
			t.Fatal("expected non-nil response after recovered midQuery panic")
		}
		if !strings.Contains(logBuf.String(), "[RailPlan:midQuery] Recovered panic:") {
			t.Fatalf("expected RailPlan:midQuery panic log, got:\n%s", logBuf.String())
		}
	})

	t.Run("expandRailEnds recovers panic and preserves surviving agency platforms", func(t *testing.T) {
		var logBuf syncLogBuffer
		origLog := log.Writer()
		log.SetOutput(&logBuf)
		defer log.SetOutput(origLog)

		feedWithPlatforms := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"FGC,FGC,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,FGC,L1,Alpha - Beta,1,7C7CBF,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,ALL,t_l1_day,Beta,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"ST_ALPHA,Estacio Alpha,41.3850,2.1700,1,\n" +
				"P_A1,Estacio Alpha Via 1,41.3850,2.1700,0,ST_ALPHA\n" +
				"P_A2,Estacio Alpha Via 2,41.3851,2.1700,0,ST_ALPHA\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_l1_day,10:15:00,10:15:00,P_A1,1\n" +
				"t_l1_day,10:20:00,10:20:00,P_A2,2\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		}
		k := setupRailPlanTestEnv(t, "fgc", feedWithPlatforms)
		injectNilDB(t, k, "rodalies")

		ends := map[string]railEnd{
			"fgc\x00ST_ALPHA":    {Agency: "fgc", StopID: "ST_ALPHA", Name: "Estacio Alpha"},
			"rodalies\x00ROD_01": {Agency: "rodalies", StopID: "ROD_01", Name: "Rodalies Broken"},
		}
		expanded := k.expandRailEnds(context.Background(), ends)
		if !strings.Contains(logBuf.String(), "[RailPlan:expandEnds] Recovered panic:") {
			t.Fatalf("expected RailPlan:expandEnds panic log, got:\n%s", logBuf.String())
		}
		if _, ok := expanded["fgc\x00P_A1"]; !ok {
			t.Fatalf("expected surviving agency platform fgc/P_A1 in expanded map, got %v", expanded)
		}
		if _, ok := expanded["fgc\x00P_A2"]; !ok {
			t.Fatalf("expected surviving agency platform fgc/P_A2 in expanded map, got %v", expanded)
		}
	})
}

func TestFleetBroadcasterStartRecoversPanicAndKeepsPinging(t *testing.T) {
	var logBuf syncLogBuffer
	origLog := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origLog)

	origInterval := ssePingInterval
	ssePingInterval = 15 * time.Millisecond
	defer func() { ssePingInterval = origInterval }()

	s := newSSETestServer()
	b := s.fleet

	// Inject a nil client so pingAll panics while holding s.w.mu.
	s.w.mu.Lock()
	b.clients = []*sseClient{nil}
	s.w.mu.Unlock()

	b.start()
	defer func() {
		s.w.mu.Lock()
		b.shutdown()
		s.w.mu.Unlock()
	}()

	// Wait until at least one panic has been recovered and logged.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(logBuf.String(), "[SSE:pingAll] Recovered panic:") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(logBuf.String(), "[SSE:pingAll] Recovered panic:") {
		t.Fatalf("expected SSE:pingAll panic log, got:\n%s", logBuf.String())
	}

	// Verify s.w.mu was unlocked via defer (no deadlock) and replace with a healthy client.
	healthy := &sseClient{key: "192.0.2.1", queue: newMsgQueue[[]byte]()}
	lockDone := make(chan struct{})
	go func() {
		s.w.mu.Lock()
		b.clients = []*sseClient{healthy}
		s.w.mu.Unlock()
		close(lockDone)
	}()
	select {
	case <-lockDone:
	case <-time.After(2 * time.Second):
		t.Fatal("s.w.mu remained locked after pingAll panic")
	}

	// Verify the heartbeat ticker survived the panic and delivers a ping to the healthy client.
	pingDone := make(chan bool, 1)
	go func() {
		_, isPing, ok := healthy.nextFrame()
		pingDone <- ok && isPing
	}()
	select {
	case gotPing := <-pingDone:
		if !gotPing {
			t.Fatal("expected healthy SSE client to receive heartbeat ping after panic recovery")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fleetBroadcaster ticker did not deliver ping after recovering panic")
	}
}

func TestLiveDelaysRecordAsyncSaveRecoversPanic(t *testing.T) {
	var logBuf syncLogBuffer
	origLog := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origLog)

	savePath := filepath.Join(t.TempDir(), "live_delays.json")
	store := &liveDelaysStore{
		path:     savePath,
		lastSave: time.Now().Add(-2 * liveDelaySaveEvery),
		byAgency: map[string]*liveDelayBucket{
			"corrupt": nil, // triggers nil-deref panic inside save(false) while s.mu is held
		},
	}

	now := time.Now()
	store.record(ambAgencyID, "L10", "Pl. Espanya", "trip-1", 120, now)

	// Wait for the async save goroutine to recover and reset s.saving to false.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !store.saving.Load() && strings.Contains(logBuf.String(), "[LiveDelays:save] Recovered panic:") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(logBuf.String(), "[LiveDelays:save] Recovered panic:") {
		t.Fatalf("expected LiveDelays:save panic log, got:\n%s", logBuf.String())
	}
	if store.saving.Load() {
		t.Fatal("store.saving remained true after panic recovery")
	}
	if !store.mu.TryLock() {
		t.Fatal("store.mu remained locked after panic in save")
	}
	delete(store.byAgency, "corrupt")
	store.mu.Unlock()
	if !store.saveMu.TryLock() {
		t.Fatal("store.saveMu remained locked after panic in save")
	}
	store.saveMu.Unlock()

	// Subsequent record triggers a healthy async save that persists the JSON file.
	store.record(ambAgencyID, "L10", "Pl. Espanya", "trip-2", 180, now.Add(time.Minute))
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !store.saving.Load() {
			if data, err := os.ReadFile(savePath); err == nil && len(data) > 0 {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected subsequent liveDelaysStore async save to persist %s", savePath)
}
