package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newSSETestServer() *Server {
	s := &Server{
		w:       newWorld("test"),
		limiter: newAPILimiter(),
	}
	s.fleet = newFleetBroadcaster(s)
	s.buildRoutes()
	return s
}

type sseTestWriter struct {
	mu                 sync.Mutex
	header             http.Header
	status             int
	buf                bytes.Buffer
	flushes            int
	writes             int
	onFlush            func(flushNum int) error
	onWrite            func(writeNum int, p []byte) error
	onWritten          func(writeNum int, p []byte) // when p is already in the body
	onSetWriteDeadline func(t time.Time) error
	writeDeadlin       time.Time
}

func newSSETestWriter() *sseTestWriter {
	return &sseTestWriter{header: make(http.Header)}
}

func (w *sseTestWriter) Header() http.Header { return w.header }

func (w *sseTestWriter) WriteHeader(code int) {
	w.mu.Lock()
	w.status = code
	w.mu.Unlock()
}

func (w *sseTestWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.writes++
	n := w.writes
	onWrite := w.onWrite
	w.mu.Unlock()

	if onWrite != nil {
		if err := onWrite(n, p); err != nil {
			return 0, err
		}
	}

	w.mu.Lock()
	written, err := w.buf.Write(p)
	w.mu.Unlock()
	if w.onWritten != nil {
		w.onWritten(n, p)
	}
	return written, err
}

func (w *sseTestWriter) FlushError() error {
	w.mu.Lock()
	w.flushes++
	n := w.flushes
	onFlush := w.onFlush
	w.mu.Unlock()

	if onFlush != nil {
		return onFlush(n)
	}
	return nil
}

func (w *sseTestWriter) SetWriteDeadline(t time.Time) error {
	w.mu.Lock()
	w.writeDeadlin = t
	onSet := w.onSetWriteDeadline
	w.mu.Unlock()
	if onSet != nil {
		return onSet(t)
	}
	return nil
}

func (w *sseTestWriter) bodyString() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

type panicDoneContext struct {
	context.Context
	panicked chan struct{}
	once     sync.Once
}

func (p *panicDoneContext) Done() <-chan struct{} {
	p.once.Do(func() { close(p.panicked) })
	panic("simulated disconnect watcher panic")
}

func TestSSERejectsDuringShutdownAndClosedBroadcaster(t *testing.T) {
	t.Run("rejects when server shuttingDown is true", func(t *testing.T) {
		s := newSSETestServer()
		s.w.mu.Lock()
		s.shuttingDown = true
		s.w.mu.Unlock()

		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil)
		req.RemoteAddr = "192.0.2.10:12345"
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d, want 503 (body=%s)", rec.Code, rec.Body.String())
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("expected JSON error body, got %q: %v", rec.Body.String(), err)
		}
		if ok, _ := payload["success"].(bool); ok {
			t.Fatalf("expected success=false, got %#v", payload)
		}
		if errMsg, _ := payload["error"].(string); errMsg == "" {
			t.Fatalf("expected non-empty error field, got %#v", payload)
		}

		s.w.mu.Lock()
		clients := len(s.fleet.clients)
		perClient := len(s.fleet.perClient)
		s.w.mu.Unlock()
		if clients != 0 || perClient != 0 {
			t.Fatalf("expected 0 clients/perClient, got clients=%d perClient=%d", clients, perClient)
		}
	})

	t.Run("rejects after fleetBroadcaster.shutdown", func(t *testing.T) {
		s := newSSETestServer()
		s.w.mu.Lock()
		s.fleet.shutdown()
		closed := s.fleet.closed
		s.w.mu.Unlock()
		if !closed {
			t.Fatal("expected fleetBroadcaster.closed to be true after shutdown")
		}

		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil)
		req.RemoteAddr = "192.0.2.11:12345"
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d, want 503 (body=%s)", rec.Code, rec.Body.String())
		}
		s.w.mu.Lock()
		clients := len(s.fleet.clients)
		perClient := len(s.fleet.perClient)
		s.w.mu.Unlock()
		if clients != 0 || perClient != 0 {
			t.Fatalf("expected 0 clients/perClient, got clients=%d perClient=%d", clients, perClient)
		}
	})

	t.Run("http.Server.Shutdown completes promptly with active and late SSE clients", func(t *testing.T) {
		s := newSSETestServer()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		httpSrv := &http.Server{Handler: s}
		go func() { _ = httpSrv.Serve(ln) }()
		defer httpSrv.Close()

		// Open an active SSE stream and wait for the initial frame.
		resp, err := http.Get("http://" + ln.Addr().String() + "/api/fleet/events")
		if err != nil {
			t.Fatalf("open SSE: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("initial SSE status=%d, want 200", resp.StatusCode)
		}
		buf := make([]byte, 64)
		n, err := resp.Body.Read(buf)
		if err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("read initial SSE frame: %v", err)
		}
		if !strings.Contains(string(buf[:n]), "event: waiting") {
			t.Fatalf("expected initial event: waiting frame, got %q", string(buf[:n]))
		}

		// Mark shuttingDown + shutdown broadcaster, then issue a late request
		// before httpSrv.Shutdown to simulate a request arriving in the window.
		s.w.mu.Lock()
		s.shuttingDown = true
		s.fleet.shutdown()
		s.w.mu.Unlock()

		lateResp, err := http.Get("http://" + ln.Addr().String() + "/api/fleet/events")
		if err != nil {
			t.Fatalf("late SSE request: %v", err)
		}
		lateResp.Body.Close()
		if lateResp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("late SSE status=%d, want 503", lateResp.StatusCode)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(ctx); err != nil {
			t.Fatalf("httpSrv.Shutdown stalled: %v", err)
		}
	})
}

func TestSSEInitialFlushFailureExitsAndCleansUpSynchronously(t *testing.T) {
	s := newSSETestServer()
	w := newSSETestWriter()
	w.onFlush = func(flushNum int) error {
		return errors.New("flush failed")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil)
	req.RemoteAddr = "192.0.2.20:1111"
	s.ServeHTTP(w, req)

	w.mu.Lock()
	writes := w.writes
	flushes := w.flushes
	w.mu.Unlock()
	if flushes != 1 || writes != 0 {
		t.Fatalf("expected 1 flush and 0 writes on initial flush error, got flushes=%d writes=%d", flushes, writes)
	}

	s.w.mu.Lock()
	clients := len(s.fleet.clients)
	perClient := s.fleet.perClient["192.0.2.20"]
	s.w.mu.Unlock()
	if clients != 0 || perClient != 0 {
		t.Fatalf("expected synchronous cleanup on initial flush failure, got clients=%d perClient=%d", clients, perClient)
	}
}

func TestSSESynchronousCleanupOnWriteErrorAndImmediateReconnect(t *testing.T) {
	s := newSSETestServer()
	const clientIP = "192.0.2.30"

	// Fill sseMaxPerClient - 1 slots with active streams so a single leaked
	// slot would trigger HTTP 429 on reconnect.
	cancels := make([]context.CancelFunc, 0, sseMaxPerClient-1)
	var wg sync.WaitGroup
	for i := 0; i < sseMaxPerClient-1; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancels = append(cancels, cancel)
		started := make(chan struct{})
		w := newSSETestWriter()
		w.onWrite = func(n int, _ []byte) error {
			if n == 1 {
				close(started)
			}
			return nil
		}
		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil).WithContext(ctx)
		req.RemoteAddr = clientIP + ":2000"
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.ServeHTTP(w, req)
		}()
		<-started
	}
	defer func() {
		for _, cancel := range cancels {
			cancel()
		}
		wg.Wait()
	}()

	// Repeatedly open the 8th (max) slot with a failing writer and verify
	// synchronous cleanup and immediate reconnect without HTTP 429.
	for attempt := 0; attempt < 10; attempt++ {
		w := newSSETestWriter()
		w.onWrite = func(int, []byte) error {
			return errors.New("broken pipe")
		}
		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil)
		req.RemoteAddr = clientIP + ":3000"
		s.ServeHTTP(w, req)

		if w.status != http.StatusOK {
			t.Fatalf("attempt %d: status=%d, want 200 (spurious 429?)", attempt, w.status)
		}
		s.w.mu.Lock()
		gotPerClient := s.fleet.perClient[clientIP]
		s.w.mu.Unlock()
		if gotPerClient != sseMaxPerClient-1 {
			t.Fatalf("attempt %d: perClient=%d immediately after ServeHTTP return, want %d", attempt, gotPerClient, sseMaxPerClient-1)
		}
	}
}

func TestSSEPanicRecoveryInServeAndDisconnectWatcher(t *testing.T) {
	t.Run("recovers panic in serve and releases slot synchronously", func(t *testing.T) {
		s := newSSETestServer()
		const clientIP = "192.0.2.40"

		w := newSSETestWriter()
		w.onWrite = func(int, []byte) error {
			panic("simulated write panic")
		}
		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil)
		req.RemoteAddr = clientIP + ":4000"
		s.ServeHTTP(w, req)

		s.w.mu.Lock()
		clients := len(s.fleet.clients)
		perClient := s.fleet.perClient[clientIP]
		s.w.mu.Unlock()
		if clients != 0 || perClient != 0 {
			t.Fatalf("expected 0 clients/perClient after recovered panic, got clients=%d perClient=%d", clients, perClient)
		}

		// Immediate reconnect succeeds with HTTP 200.
		ctx, cancel := context.WithCancel(context.Background())
		reconnected := make(chan struct{})
		w2 := newSSETestWriter()
		w2.onWrite = func(n int, _ []byte) error {
			if n == 1 {
				close(reconnected)
				cancel()
			}
			return nil
		}
		req2 := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil).WithContext(ctx)
		req2.RemoteAddr = clientIP + ":4001"
		s.ServeHTTP(w2, req2)
		<-reconnected
		if w2.status != http.StatusOK {
			t.Fatalf("reconnect status=%d, want 200", w2.status)
		}
	})

	t.Run("recovers panic in disconnect watcher without crashing or leaking slot", func(t *testing.T) {
		s := newSSETestServer()
		const clientIP = "192.0.2.41"

		pctx := &panicDoneContext{
			Context:  context.Background(),
			panicked: make(chan struct{}),
		}
		firstWriteDone := make(chan struct{})
		w := newSSETestWriter()
		w.onWrite = func(n int, _ []byte) error {
			if n == 1 {
				close(firstWriteDone)
			}
			return nil
		}

		done := make(chan struct{})
		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil).WithContext(pctx)
		req.RemoteAddr = clientIP + ":4002"
		go func() {
			defer close(done)
			s.ServeHTTP(w, req)
		}()

		select {
		case <-pctx.panicked:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for disconnect watcher panic")
		}
		select {
		case <-firstWriteDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for initial SSE write")
		}

		// Close broadcaster so serve exits cleanly after watcher panicked.
		s.w.mu.Lock()
		s.fleet.shutdown()
		s.w.mu.Unlock()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for serve to exit")
		}

		s.w.mu.Lock()
		clients := len(s.fleet.clients)
		perClient := s.fleet.perClient[clientIP]
		s.w.mu.Unlock()
		if clients != 0 || perClient != 0 {
			t.Fatalf("expected 0 clients/perClient after watcher panic, got clients=%d perClient=%d", clients, perClient)
		}
	})
}

func TestSSEHeartbeatPreservesQueuedFleetSnapshotsAndPriority(t *testing.T) {
	s := newSSETestServer()
	const clientIP = "192.0.2.50"

	firstWriteStarted := make(chan struct{})
	releaseFirstWrite := make(chan struct{})
	var writes atomic.Int32
	allSnapshotsWritten := make(chan struct{})
	pingWritten := make(chan struct{})

	w := newSSETestWriter()
	w.onWrite = func(n int, p []byte) error {
		if n == 1 {
			close(firstWriteStarted)
			<-releaseFirstWrite
		}
		return nil
	}
	w.onWritten = func(n int, p []byte) {
		if n == 1 {
			return
		}
		cur := writes.Add(1)
		if cur == int32(sseMaxQueued) {
			close(allSnapshotsWritten)
		}
		if string(p) == ": ping\n\n" {
			close(pingWritten)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil).WithContext(ctx)
	req.RemoteAddr = clientIP + ":5000"
	go func() {
		defer close(done)
		s.ServeHTTP(w, req)
	}()

	<-firstWriteStarted

	// Fill the slow client's queue to sseMaxQueued fleet snapshots.
	s.w.mu.Lock()
	for i := 1; i <= sseMaxQueued; i++ {
		s.fleet.broadcast(O("timestamp", float64(i), "vehicles", []any{
			O("vehicleId", "bus-"+itoa(i)),
		}))
	}
	s.w.mu.Unlock()

	// Fire multiple heartbeat pings while queue is at sseMaxQueued depth.
	// Pings must NOT evict any queued event: fleet snapshots.
	s.fleet.pingAll()
	s.fleet.pingAll()

	// Unblock the slow client and wait for all sseMaxQueued fleet snapshots.
	close(releaseFirstWrite)

	select {
	case <-allSnapshotsWritten:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for queued fleet snapshots; body so far:\n%s", w.bodyString())
	}

	bodyBeforeIdlePing := w.bodyString()
	if !strings.Contains(bodyBeforeIdlePing, "event: waiting\ndata: {}\n\n") {
		t.Fatalf("missing initial waiting frame:\n%s", bodyBeforeIdlePing)
	}
	for i := 1; i <= sseMaxQueued; i++ {
		want := `"vehicleId":"bus-` + itoa(i) + `"`
		if !strings.Contains(bodyBeforeIdlePing, want) {
			t.Fatalf("queued fleet snapshot %d was evicted or missing (want %s):\n%s", i, want, bodyBeforeIdlePing)
		}
	}
	if strings.Contains(bodyBeforeIdlePing, ": ping\n\n") {
		t.Fatalf("pending ping should have been cleared when fleet snapshots were delivered:\n%s", bodyBeforeIdlePing)
	}

	// Now that the queue is idle, a heartbeat ping should deliver `: ping\n\n`.
	s.fleet.pingAll()
	select {
	case <-pingWritten:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for idle ping frame; body:\n%s", w.bodyString())
	}

	if !strings.HasSuffix(w.bodyString(), ": ping\n\n") {
		t.Fatalf("expected trailing ping frame, got:\n%s", w.bodyString())
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE handler to exit")
	}
}

func TestSSEShutdownAbortsBlockedWriter(t *testing.T) {
	t.Run("expires write deadline and unblocks stalled Write on shutdown", func(t *testing.T) {
		s := newSSETestServer()
		const clientIP = "192.0.2.60"

		writeBlocked := make(chan struct{})
		deadlineExpired := make(chan time.Time, 1)
		var expireOnce sync.Once

		w := newSSETestWriter()
		w.onSetWriteDeadline = func(d time.Time) error {
			// Normal frame writes extend the deadline by sseWriteTimeout (30s).
			// Shutdown expires it immediately (at or before now).
			if !d.IsZero() && time.Until(d) <= time.Second {
				expireOnce.Do(func() {
					deadlineExpired <- d
				})
			}
			return nil
		}
		w.onWrite = func(n int, _ []byte) error {
			if n == 1 {
				close(writeBlocked)
				<-deadlineExpired
				return context.DeadlineExceeded
			}
			return nil
		}

		done := make(chan struct{})
		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil)
		req.RemoteAddr = clientIP + ":6000"
		go func() {
			defer close(done)
			s.ServeHTTP(w, req)
		}()

		select {
		case <-writeBlocked:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for SSE Write to block")
		}

		shutdownAt := time.Now()
		s.w.mu.Lock()
		s.fleet.shutdown()
		s.w.mu.Unlock()

		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("timed out waiting for stalled SSE handler to exit on shutdown")
		}

		w.mu.Lock()
		gotDeadline := w.writeDeadlin
		w.mu.Unlock()
		if gotDeadline.IsZero() || gotDeadline.After(shutdownAt.Add(time.Second)) {
			t.Fatalf("expected expired write deadline near %v, got %v", shutdownAt, gotDeadline)
		}

		s.w.mu.Lock()
		clients := len(s.fleet.clients)
		perClient := s.fleet.perClient[clientIP]
		s.w.mu.Unlock()
		if clients != 0 || perClient != 0 {
			t.Fatalf("expected 0 clients/perClient after shutdown, got clients=%d perClient=%d", clients, perClient)
		}
	})

	t.Run("skips headers and deadline extension when shut down before serve starts", func(t *testing.T) {
		s := newSSETestServer()
		w := newSSETestWriter()
		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil)
		req.RemoteAddr = "192.0.2.61:6001"
		q := &xreq{r: req, method: http.MethodGet, ip: "192.0.2.61"}
		res := newXres(w, q)

		s.w.mu.Lock()
		if err := s.fleet.handleRequest(q, res); err != nil {
			s.w.mu.Unlock()
			t.Fatalf("handleRequest: %v", err)
		}
		// Shut down after handleRequest registered the client, before serve runs.
		s.fleet.shutdown()
		s.w.mu.Unlock()

		s.fleet.serve(res)

		w.mu.Lock()
		status := w.status
		flushes := w.flushes
		writes := w.writes
		w.mu.Unlock()
		if status != 0 || flushes != 0 || writes != 0 {
			t.Fatalf("expected serve to exit before writing headers/body, got status=%d flushes=%d writes=%d", status, flushes, writes)
		}
	})

	t.Run("ignores ErrNotSupported from SetWriteDeadline on shutdown", func(t *testing.T) {
		s := newSSETestServer()
		w := newSSETestWriter()
		w.onSetWriteDeadline = func(time.Time) error {
			return http.ErrNotSupported
		}
		firstWriteDone := make(chan struct{})
		w.onWrite = func(n int, _ []byte) error {
			if n == 1 {
				close(firstWriteDone)
			}
			return nil
		}

		done := make(chan struct{})
		req := httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil)
		req.RemoteAddr = "192.0.2.62:6002"
		go func() {
			defer close(done)
			s.ServeHTTP(w, req)
		}()

		select {
		case <-firstWriteDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for initial SSE write")
		}

		s.w.mu.Lock()
		s.fleet.shutdown()
		s.w.mu.Unlock()

		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("timed out waiting for SSE handler to exit when SetWriteDeadline returns ErrNotSupported")
		}
	})
}
