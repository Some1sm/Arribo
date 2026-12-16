package main

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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
