package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestContextPropagation_FlightRecorderLineStatsDoesNotCacheCanceled(t *testing.T) {
	w := newWorld("test")
	w.mu.Lock()
	defer w.mu.Unlock()

	var calls atomic.Int32
	w.fr.setHistoryGateway(func(ctx context.Context, op string, args *Obj) (any, error) {
		n := calls.Add(1)
		switch n {
		case 1:
			<-ctx.Done()
			return nil, ctx.Err()
		case 2:
			return nil, context.DeadlineExceeded
		default:
			return O("totalVisits", 42.0, "isBaseline", false), nil
		}
	})

	// 1. context.Canceled must not poison statsCache.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got1 := w.fr.getLineStatsContext(ctx, "L1", "1")
	if got1 == nil || !truthy(field(got1, "isBaseline")) {
		t.Fatalf("expected baseline stats on cancel, got %v", got1)
	}
	if w.fr.statsCache.Len() != 0 {
		t.Fatalf("expected statsCache to remain empty after context.Canceled, got %d entries", w.fr.statsCache.Len())
	}

	// 2. context.DeadlineExceeded must not poison statsCache.
	got2 := w.fr.getLineStatsContext(context.Background(), "L1", "1")
	if got2 == nil || !truthy(field(got2, "isBaseline")) {
		t.Fatalf("expected baseline stats on deadline exceeded, got %v", got2)
	}
	if w.fr.statsCache.Len() != 0 {
		t.Fatalf("expected statsCache to remain empty after context.DeadlineExceeded, got %d entries", w.fr.statsCache.Len())
	}

	// 3. Subsequent healthy call succeeds and populates cache.
	got3 := w.fr.getLineStatsContext(context.Background(), "L1", "1")
	if field(got3, "totalVisits") != 42.0 {
		t.Fatalf("expected totalVisits=42, got %v", got3)
	}
	if w.fr.statsCache.Len() != 1 {
		t.Fatalf("expected statsCache len=1 after healthy call, got %d", w.fr.statsCache.Len())
	}
}

func TestContextPropagation_SiriCoalescePartialAndFullCancel(t *testing.T) {
	w := newWorld("test")

	// Part A: Waiter 1 cancels while Waiter 2 remains -> flight continues for Waiter 2.
	started := make(chan struct{})
	release := make(chan struct{})
	var flightCanceled atomic.Bool
	w.mu.Lock()
	w.siri.setRpcBackend(func(ctx context.Context, op string, args *Obj) (any, error) {
		close(started)
		select {
		case <-release:
			return []any{O("vehicleId", "2670")}, nil
		case <-ctx.Done():
			flightCanceled.Store(true)
			return nil, ctx.Err()
		}
	})
	w.mu.Unlock()

	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()

	err1Ch := make(chan error, 1)
	res2Ch := make(chan *[]any, 1)
	err2Ch := make(chan error, 1)

	go func() {
		w.mu.Lock()
		_, err := w.siri.getLiveVehiclesContext(ctx1, "1")
		w.mu.Unlock()
		err1Ch <- err
	}()
	<-started

	// Waiter 2 joins the in-flight request.
	joined := make(chan struct{})
	go func() {
		w.mu.Lock()
		close(joined)
		res, err := w.siri.getLiveVehiclesContext(ctx2, "1")
		w.mu.Unlock()
		res2Ch <- res
		err2Ch <- err
	}()
	<-joined
	time.Sleep(15 * time.Millisecond)

	// Cancel Waiter 1 only.
	cancel1()
	select {
	case err1 := <-err1Ch:
		if !errors.Is(err1, context.Canceled) {
			t.Fatalf("expected waiter 1 context.Canceled, got %v", err1)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter 1 did not exit promptly on cancel")
	}

	if flightCanceled.Load() {
		t.Fatal("shared SIRI flight was canceled while waiter 2 was still waiting")
	}

	// Release shared flight; waiter 2 must receive the payload.
	close(release)
	select {
	case err2 := <-err2Ch:
		if err2 != nil {
			t.Fatalf("expected waiter 2 nil error, got %v", err2)
		}
		res2 := <-res2Ch
		if res2 == nil || len(*res2) != 1 {
			t.Fatalf("expected waiter 2 to receive 1 vehicle, got %v", res2)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter 2 did not receive completed payload")
	}

	// Part B: All waiters disconnect -> flightCtx cancels immediately.
	started2 := make(chan struct{})
	canceled2 := make(chan struct{})
	w.mu.Lock()
	w.siri.setRpcBackend(func(ctx context.Context, op string, args *Obj) (any, error) {
		close(started2)
		<-ctx.Done()
		close(canceled2)
		return nil, ctx.Err()
	})
	w.mu.Unlock()

	ctx3, cancel3 := context.WithCancel(context.Background())
	err3Ch := make(chan error, 1)
	go func() {
		w.mu.Lock()
		_, err := w.siri.getLiveVehiclesContext(ctx3, "2")
		w.mu.Unlock()
		err3Ch <- err
	}()
	<-started2
	cancel3()

	select {
	case err3 := <-err3Ch:
		if !errors.Is(err3, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err3)
		}
	case <-time.After(time.Second):
		t.Fatal("sole waiter did not exit promptly on cancel")
	}
	select {
	case <-canceled2:
	case <-time.After(time.Second):
		t.Fatal("orphaned SIRI flight context was not canceled")
	}
	// Client disconnect must not increment SIRI circuit breaker failure count.
	w.mu.Lock()
	fails := w.siri.consecutiveFailures
	w.mu.Unlock()
	if fails != 0 {
		t.Fatalf("expected 0 consecutiveFailures after client cancel, got %v", fails)
	}
}

func TestContextPropagation_AvisosCoalescePartialAndFullCancel(t *testing.T) {
	w := newWorld("test")

	started := make(chan struct{})
	release := make(chan struct{})
	var flightCanceled atomic.Bool
	w.mu.Lock()
	w.tracker.setAvisosRpcBackend(func(ctx context.Context) (*Obj, error) {
		close(started)
		select {
		case <-release:
			return O("avisos", []any{O("title", "Avís 1", "active", true)}, "timestamp", float64(nowMs())), nil
		case <-ctx.Done():
			flightCanceled.Store(true)
			return nil, ctx.Err()
		}
	})
	w.mu.Unlock()

	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()

	err1Ch := make(chan error, 1)
	res2Ch := make(chan []any, 1)
	err2Ch := make(chan error, 1)

	go func() {
		w.mu.Lock()
		_, err := w.tracker.fetchAvisosContext(ctx1)
		w.mu.Unlock()
		err1Ch <- err
	}()
	<-started

	joined := make(chan struct{})
	go func() {
		w.mu.Lock()
		close(joined)
		res, err := w.tracker.fetchAvisosContext(ctx2)
		w.mu.Unlock()
		res2Ch <- res
		err2Ch <- err
	}()
	<-joined
	time.Sleep(15 * time.Millisecond)

	cancel1()
	if err := <-err1Ch; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected waiter 1 context.Canceled, got %v", err)
	}
	if flightCanceled.Load() {
		t.Fatal("shared avisos flight canceled while waiter 2 was active")
	}

	close(release)
	if err := <-err2Ch; err != nil {
		t.Fatalf("waiter 2 error: %v", err)
	}
	if res := <-res2Ch; len(res) != 1 {
		t.Fatalf("expected 1 aviso for waiter 2, got %d", len(res))
	}

	// Part B: All waiters cancel -> orphaned avisos flight cancels.
	started2 := make(chan struct{})
	canceled2 := make(chan struct{})
	w.mu.Lock()
	w.tracker.hasAvisos = false
	w.tracker.setAvisosRpcBackend(func(ctx context.Context) (*Obj, error) {
		close(started2)
		<-ctx.Done()
		close(canceled2)
		return nil, ctx.Err()
	})
	w.mu.Unlock()

	ctx3, cancel3 := context.WithCancel(context.Background())
	err3Ch := make(chan error, 1)
	go func() {
		w.mu.Lock()
		_, err := w.tracker.fetchAvisosContext(ctx3)
		w.mu.Unlock()
		err3Ch <- err
	}()
	<-started2
	cancel3()

	if err := <-err3Ch; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	select {
	case <-canceled2:
	case <-time.After(time.Second):
		t.Fatal("orphaned avisos flight context was not canceled")
	}
}

func TestContextPropagation_NetworkVehiclesPartialAndFullCancel(t *testing.T) {
	started := make(chan struct{})
	var startOnce sync.Once
	release := make(chan struct{})
	var flightCanceled atomic.Bool

	s := newNetworkVehiclesTestServer(t, func(ctx context.Context, op string, args *Obj) (any, error) {
		startOnce.Do(func() { close(started) })
		select {
		case <-release:
			return []any{}, nil
		case <-ctx.Done():
			flightCanceled.Store(true)
			return nil, ctx.Err()
		}
	})

	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()

	err1Ch := make(chan error, 1)
	snap2Ch := make(chan *netVehiclesSnapshot, 1)
	err2Ch := make(chan error, 1)

	go func() {
		s.w.mu.Lock()
		_, err := s.getNetworkVehiclesSnapshot(ctx1)
		s.w.mu.Unlock()
		err1Ch <- err
	}()
	<-started

	joined := make(chan struct{})
	go func() {
		s.w.mu.Lock()
		close(joined)
		snap, err := s.getNetworkVehiclesSnapshot(ctx2)
		s.w.mu.Unlock()
		snap2Ch <- snap
		err2Ch <- err
	}()
	<-joined
	time.Sleep(15 * time.Millisecond)

	cancel1()
	select {
	case err := <-err1Ch:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected waiter 1 context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter 1 did not exit promptly on cancel")
	}
	if flightCanceled.Load() {
		t.Fatal("shared network vehicles flight canceled while waiter 2 was active")
	}

	close(release)
	select {
	case err := <-err2Ch:
		if err != nil {
			t.Fatalf("waiter 2 error: %v", err)
		}
		if snap := <-snap2Ch; snap == nil || len(snap.raw) == 0 {
			t.Fatal("expected waiter 2 to receive non-empty snapshot")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter 2 did not receive snapshot")
	}

	// Part B: All waiters disconnect -> cancels fan-out and does not cache snapshot.
	started2 := make(chan struct{})
	var startOnce2 sync.Once
	canceled2 := make(chan struct{})
	var cancelOnce2 sync.Once

	s2 := newNetworkVehiclesTestServer(t, func(ctx context.Context, op string, args *Obj) (any, error) {
		startOnce2.Do(func() { close(started2) })
		<-ctx.Done()
		cancelOnce2.Do(func() { close(canceled2) })
		return nil, ctx.Err()
	})

	ctx3, cancel3 := context.WithCancel(context.Background())
	err3Ch := make(chan error, 1)
	go func() {
		s2.w.mu.Lock()
		_, err := s2.getNetworkVehiclesSnapshot(ctx3)
		s2.w.mu.Unlock()
		err3Ch <- err
	}()
	<-started2
	cancel3()

	select {
	case err := <-err3Ch:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("hNetworkVehicles did not exit promptly on cancel")
	}
	select {
	case <-canceled2:
	case <-time.After(time.Second):
		t.Fatal("orphaned network vehicles fan-out did not cancel downstream SIRI RPC")
	}
	s2.w.mu.Lock()
	cachedSnap := s2.netVehiclesSnap
	s2.w.mu.Unlock()
	if cachedSnap != nil {
		t.Fatal("canceled network vehicles flight must not populate netVehiclesSnap")
	}
}

func TestContextPropagation_OrphanedFlightReleasesWorkerBridgePending(t *testing.T) {
	w := newWorld("server")
	reports := newReportCache(w)
	bridge := newWorkerBridge(w, reports)
	fakeWorker := &Worker{inbox: newMsgQueue[workerMsg]()}
	bridge.mu.Lock()
	bridge.worker = fakeWorker
	bridge.mu.Unlock()

	w.mu.Lock()
	w.siri.setRpcBackend(func(ctx context.Context, op string, args *Obj) (any, error) {
		return bridge.historyQuery(nonNilContext(ctx), op, args, 10000)
	})
	w.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		w.mu.Lock()
		_, err := w.siri.getLiveVehiclesContext(ctx, "1")
		w.mu.Unlock()
		errCh <- err
	}()

	// Wait until WorkerBridge registers the pending RPC.
	deadline := time.Now().Add(time.Second)
	for {
		bridge.mu.Lock()
		n := len(bridge.pending)
		bridge.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for WorkerBridge pending RPC")
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("caller did not return promptly after cancel")
	}

	// WorkerBridge.historyQuery must remove the pending entry promptly.
	deadline = time.Now().Add(time.Second)
	for {
		bridge.mu.Lock()
		n := len(bridge.pending)
		bridge.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected WorkerBridge.pending to drain to 0, still has %d", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestContextPropagation_RouteHandlersAndCsvAndStreets(t *testing.T) {
	s := newNetworkVehiclesTestServer(t, func(ctx context.Context, op string, args *Obj) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	s.w.mu.Lock()
	s.w.fr.setHistoryGateway(func(ctx context.Context, op string, args *Obj) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	s.w.tracker.setAvisosRpcBackend(func(ctx context.Context) (*Obj, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	s.w.mu.Unlock()

	// 1. singleflightCsv passes flightCtx to FlightRecorder gateway.
	ctxCsv, cancelCsv := context.WithCancel(context.Background())
	go func() {
		time.Sleep(25 * time.Millisecond)
		cancelCsv()
	}()
	start := time.Now()
	s.w.mu.Lock()
	_, csvErr := s.singleflightCsv(ctxCsv, "exportCsv", 24, 1, false)
	s.w.mu.Unlock()
	if !errors.Is(csvErr, context.Canceled) {
		t.Fatalf("singleflightCsv expected context.Canceled, got %v", csvErr)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("singleflightCsv took too long to cancel: %v", time.Since(start))
	}

	// 2. hTrail cancels promptly on request context cancellation.
	ctxTrail, cancelTrail := context.WithCancel(context.Background())
	go func() {
		time.Sleep(25 * time.Millisecond)
		cancelTrail()
	}()
	reqTrail := httptest.NewRequest("GET", "/api/trail/9999", nil).WithContext(ctxTrail)
	qTrail := &xreq{r: reqTrail, query: O(), params: O("vehicleId", "9999")}
	resTrail := &xres{h: http.Header{}, status: 200}
	start = time.Now()
	s.w.mu.Lock()
	_ = s.hTrail(qTrail, resTrail)
	s.w.mu.Unlock()
	if resTrail.status != 499 {
		t.Fatalf("hTrail expected status 499 on cancel, got %d", resTrail.status)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("hTrail took too long to cancel: %v", time.Since(start))
	}

	// 3. hDisruptions cancels promptly on request context cancellation.
	ctxDis, cancelDis := context.WithCancel(context.Background())
	go func() {
		time.Sleep(25 * time.Millisecond)
		cancelDis()
	}()
	reqDis := httptest.NewRequest("GET", "/api/disruptions", nil).WithContext(ctxDis)
	qDis := &xreq{r: reqDis, query: O(), params: O()}
	resDis := &xres{h: http.Header{}, status: 200}
	start = time.Now()
	s.w.mu.Lock()
	_ = s.hDisruptions(qDis, resDis)
	s.w.mu.Unlock()
	if resDis.status != 499 {
		t.Fatalf("hDisruptions expected status 499 on cancel, got %d", resDis.status)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("hDisruptions took too long to cancel: %v", time.Since(start))
	}

	// 4. streetGeocoder.searchStreets respects caller context cancellation.
	g := &streetGeocoderT{cache: map[string]*geocodeEntry{}}
	ctxGeo, cancelGeo := context.WithCancel(context.Background())
	cancelGeo()
	if got := g.searchStreets(ctxGeo, "La Riera", 4, nil); len(got) != 0 {
		t.Fatalf("expected empty streets on canceled ctx, got %d", len(got))
	}
}

func TestContextPropagation_SendInternalErrorSkipsCanceledLog(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest("GET", "/api/trail/1", nil)
	q := &xreq{r: req, query: O(), params: O(), routePath: "/api/trail/:vehicleId", requestID: "req-cancel-test"}
	res := &xres{h: http.Header{}, status: 200}

	s.sendInternalError(q, res, context.Canceled, nil)
	if res.status != 499 {
		t.Fatalf("expected status 499 for context.Canceled, got %d", res.status)
	}
	if len(res.body) != 0 {
		t.Fatalf("did not expect 500 JSON body for context.Canceled, got %q", string(res.body))
	}
}

func TestContextPropagation_NilContextDefaultsToBackground(t *testing.T) {
	if nonNilContext(nil) == nil {
		t.Fatal("nonNilContext(nil) returned nil")
	}
	w := newWorld("test")
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fr.setHistoryGateway(func(ctx context.Context, op string, args *Obj) (any, error) {
		if ctx == nil {
			t.Error("gateway received nil ctx")
		}
		return []any{}, nil
	})
	if _, err := w.fr.getVehicleTrailContext(nil, "2670"); err != nil {
		t.Fatalf("getVehicleTrailContext(nil) error: %v", err)
	}
}
