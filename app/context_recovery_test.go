package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log"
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

// deadlineRecorder wraps httptest.ResponseRecorder and implements
// SetWriteDeadline so http.NewResponseController exercises the real deadline
// path in xres.flush.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	mu        sync.Mutex
	deadlines []time.Time
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.mu.Lock()
	d.deadlines = append(d.deadlines, t)
	d.mu.Unlock()
	return nil
}

func TestXresFlushClearsWriteDeadline(t *testing.T) {
	t.Run("body response", func(t *testing.T) {
		rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		req := httptest.NewRequest("GET", "/api/health", nil)
		q := &xreq{r: req, method: "GET", url: "/api/health", pathname: "/api/health"}
		res := newXres(rec, q)
		res.json(O("ok", true))
		if err := res.flush(); err != nil {
			t.Fatalf("flush error: %v", err)
		}
		if len(rec.deadlines) != 2 {
			t.Fatalf("expected 2 SetWriteDeadline calls (set + clear), got %d: %v", len(rec.deadlines), rec.deadlines)
		}
		if rec.deadlines[0].IsZero() {
			t.Fatalf("expected positive initial write deadline, got zero time")
		}
		if !rec.deadlines[1].IsZero() {
			t.Fatalf("expected cleared zero write deadline on return, got %v", rec.deadlines[1])
		}
	})

	t.Run("HEAD header-only response", func(t *testing.T) {
		rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		req := httptest.NewRequest("HEAD", "/api/health", nil)
		q := &xreq{r: req, method: "HEAD", url: "/api/health", pathname: "/api/health"}
		res := newXres(rec, q)
		res.json(O("ok", true))
		if err := res.flush(); err != nil {
			t.Fatalf("flush error: %v", err)
		}
		if len(rec.deadlines) != 2 {
			t.Fatalf("expected 2 SetWriteDeadline calls (set + clear), got %d: %v", len(rec.deadlines), rec.deadlines)
		}
		if rec.deadlines[0].IsZero() {
			t.Fatalf("expected positive initial write deadline, got zero time")
		}
		if !rec.deadlines[1].IsZero() {
			t.Fatalf("expected cleared zero write deadline on return, got %v", rec.deadlines[1])
		}
	})
}

func TestHTTPServerConfiguresReadTimeout(t *testing.T) {
	baseCtx, cancel := context.WithCancel(context.Background())
	srv := newHTTPServer(":0", http.NotFoundHandler(), baseCtx)
	if srv.ReadTimeout <= 0 {
		t.Fatalf("expected positive ReadTimeout, got %v", srv.ReadTimeout)
	}
	if srv.ReadHeaderTimeout <= 0 {
		t.Fatalf("expected positive ReadHeaderTimeout, got %v", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout <= srv.ReadHeaderTimeout {
		t.Fatalf("expected ReadTimeout (%v) > ReadHeaderTimeout (%v)", srv.ReadTimeout, srv.ReadHeaderTimeout)
	}
	if srv.WriteTimeout != 0 {
		t.Fatalf("expected WriteTimeout=0 so long-lived SSE streams are not interrupted, got %v", srv.WriteTimeout)
	}
	if srv.BaseContext == nil {
		t.Fatal("expected BaseContext to be configured on HTTP server")
	}
	gotCtx := srv.BaseContext(nil)
	if gotCtx.Err() != nil {
		t.Fatalf("expected uncanceled BaseContext before cancel, got %v", gotCtx.Err())
	}
	cancel()
	if !errors.Is(gotCtx.Err(), context.Canceled) {
		t.Fatalf("expected BaseContext to propagate cancellation, got %v", gotCtx.Err())
	}

	fallbackSrv := newHTTPServer(":0", http.NotFoundHandler(), nil)
	if fallbackSrv.BaseContext == nil {
		t.Fatal("expected BaseContext to be non-nil even when baseCtx is nil")
	}
	if fallbackCtx := fallbackSrv.BaseContext(nil); fallbackCtx == nil || fallbackCtx.Err() != nil {
		t.Fatalf("expected active fallback BaseContext, got %v", fallbackCtx)
	}
}

func TestWorldSpawnRecoversPanicAndReleasesLock(t *testing.T) {
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	w := newWorld("panic-test")
	w.mu.Lock()
	defer w.mu.Unlock()

	// Case 1: panic before first await (must unblock <-ch via w.release()).
	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		w.spawn(func() {
			panic("boom before await")
		})
	}()
	select {
	case <-done1:
	case <-time.After(2 * time.Second):
		t.Fatal("World.spawn deadlocked on <-ch after panic before await")
	}

	// Case 2: panic after an await (must unlock w.mu cleanly without crashing).
	afterPanic := make(chan struct{})
	w.spawn(func() {
		w.await(func() {
			time.Sleep(10 * time.Millisecond)
		})
		defer close(afterPanic)
		panic("boom after await")
	})
	w.await(func() {
		select {
		case <-afterPanic:
		case <-time.After(2 * time.Second):
			t.Fatal("spawned task did not finish after await")
		}
	})
	// Re-acquiring w.mu above already proves the lock was released cleanly.
	if !strings.Contains(logBuf.String(), "boom before await") || !strings.Contains(logBuf.String(), "boom after await") {
		t.Fatalf("expected recovered panics to be logged, got: %q", logBuf.String())
	}
}

func TestWorkerDispatchPanicSendsImmediateErrorResponse(t *testing.T) {
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	sWorld := newWorld("server-panic-test")
	bridge := newWorkerBridge(sWorld, newReportCache(sWorld))
	t.Cleanup(func() { bridge.outbox.close() })

	// Worker with a nil w.tracker/siri or a nil db triggers a panic in
	// handleMasterMessage when DB_REQUEST runs a path outside executeDbOperation's
	// recover, OR we can trigger a panic inside handleMasterMessage by making
	// passJSON / executeDbOperation panic via a nil World during await.
	// Here, k.w is initialized, k.db is nil, and a read-only op calls
	// k.w.await(func(){ cloned = passJSON(res) }). Even more directly: we set
	// k.reports = nil and use a custom out wrapper that counts replies.
	var replyCount atomic.Int32
	k := &Worker{
		w:      newWorld("worker-panic-test"),
		inbox:  newMsgQueue[workerMsg](),
		exited: make(chan struct{}),
		out: func(m serverMsg) {
			if m.typ == "DB_RESPONSE" {
				replyCount.Add(1)
			}
			bridge.outbox.push(m)
		},
	}
	// Make k.w.handoffs/siri nil and set k.w = nil? No, dispatch locks k.w.mu.
	// Trigger a panic directly inside handleMasterMessage BEFORE sendResp by
	// passing a cyclic/panicking value? Actually executeDbOperation catches panics
	// inside executeDbOperation, while handleMasterMessage calls k.executeDbOperation
	// and then passJSON(res). To trigger a panic inside handleMasterMessage AFTER
	// executeDbOperation (or before sendResp), we can test both:
	// 1. A direct dispatch panic using a custom op that panics in handleMasterMessage
	//    (e.g., k.w.fr == nil on a non-caught path, or k.registry == nil for
	//    generateReport? Wait: generateReport is inside executeDbOperation which
	//    has its own recover).
	// Wait: in handleMasterMessage, `k.executeDbOperation` returns `(res, err)`
	// and then `passJSON(res)` runs OUTSIDE executeDbOperation! If `k.w.mu` is
	// held and `k.db` is nil, `executeDbOperation` recovers. What panics in
	// `handleMasterMessage` itself? If `m.ctx` is a custom Context whose `Err()`
	// panics! That panics right inside `handleMasterMessage` BEFORE `sendResp`!
	go k.dispatch()
	t.Cleanup(func() { k.inbox.close() })

	bridge.mu.Lock()
	bridge.worker = k
	bridge.mu.Unlock()

	panicCtx := &panickingCtx{Context: context.Background()}
	// Push directly via bridge.pending + k.inbox so bridge.historyQuery's own
	// ctx.Err() check doesn't panic on the server side, while worker's
	// handleMasterMessage panics when checking m.ctx.Err()!
	ch := make(chan dbResult, 1)
	bridge.mu.Lock()
	bridge.nextID++
	id := bridge.nextID
	bridge.pending[id] = ch
	bridge.mu.Unlock()

	start := time.Now()
	k.inbox.push(workerMsg{typ: "DB_REQUEST", requestID: id, op: "getDelayIncidents", args: O(), ctx: panicCtx})

	select {
	case r := <-ch:
		if r.err == nil {
			t.Fatal("expected error DB_RESPONSE after worker panic, got nil")
		}
		if !strings.Contains(r.err.Error(), "worker panic") {
			t.Fatalf("expected worker panic error message, got %q", r.err.Error())
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("expected immediate error response, took %v", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for DB_RESPONSE after worker panic (would have hung 35000ms)")
	}
	if got := replyCount.Load(); got != 1 {
		t.Fatalf("expected exactly 1 DB_RESPONSE frame, got %d", got)
	}
}

type panickingCtx struct {
	context.Context
}

func (p *panickingCtx) Err() error {
	panic("simulated dispatch panic")
}

func TestWorkerDispatchNoDuplicateReplyOnPostReplyPanic(t *testing.T) {
	var replies99 atomic.Int32
	done := make(chan struct{})
	k := &Worker{
		w:      newWorld("worker-dup-test"),
		inbox:  newMsgQueue[workerMsg](),
		exited: make(chan struct{}),
		out: func(m serverMsg) {
			if m.typ == "DB_RESPONSE" && m.requestID == 99 {
				replies99.Add(1)
				panic("panic inside k.out after reply")
			}
			if m.typ == "DB_RESPONSE" && m.requestID == 100 {
				close(done)
			}
		},
	}
	go k.dispatch()
	t.Cleanup(func() { k.inbox.close() })

	k.inbox.push(workerMsg{typ: "DB_REQUEST", requestID: 99, op: ""})
	k.inbox.push(workerMsg{typ: "DB_REQUEST", requestID: 100, op: ""})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker dispatch stalled after recovered post-reply panic")
	}
	if got := replies99.Load(); got != 1 {
		t.Fatalf("expected exactly 1 DB_RESPONSE (no duplicate on post-reply panic), got %d", got)
	}
}

func TestWorkerBridgeHistoryQueryContextCancellation(t *testing.T) {
	sWorld := newWorld("server-cancel-test")
	bridge := newWorkerBridge(sWorld, newReportCache(sWorld))
	t.Cleanup(func() { bridge.outbox.close() })

	workerCtxCh := make(chan context.Context, 1)
	k := &Worker{
		w:      newWorld("worker-cancel-test"),
		inbox:  newMsgQueue[workerMsg](),
		exited: make(chan struct{}),
		out:    func(m serverMsg) { bridge.outbox.push(m) },
	}
	bridge.mu.Lock()
	bridge.worker = k
	bridge.mu.Unlock()

	// Custom consumer for k.inbox that captures the workerMsg.ctx and waits for
	// it to be canceled instead of replying.
	go func() {
		m, ok := k.inbox.pop()
		if !ok {
			return
		}
		workerCtxCh <- m.ctx
	}()
	t.Cleanup(func() { k.inbox.close() })

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := bridge.historyQuery(ctx, "getDelayIncidents", O(), 35000)
		errCh <- err
	}()

	var workerCtx context.Context
	select {
	case workerCtx = <-workerCtxCh:
	case <-time.After(2 * time.Second):
		t.Fatal("worker never received DB_REQUEST")
	}

	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("historyQuery took too long to unblock on cancel: %v", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WorkerBridge.historyQuery did not unblock on context cancellation")
	}

	select {
	case <-workerCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("workerMsg.ctx was not canceled when caller context ended")
	}
}

func TestSingleflightQueryIndependentAndAllWaiterCancellation(t *testing.T) {
	t.Run("one waiter cancels while second waiter still gets result", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		var flightCtxCanceled atomic.Bool

		s := newTestServer(t, nil)
		s.historyQueryFn = func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			close(started)
			var res any
			var err error
			s.w.await(func() {
				select {
				case <-release:
					res = O("ok", true)
				case <-ctx.Done():
					flightCtxCanceled.Store(true)
					err = ctx.Err()
				}
			})
			return res, err
		}

		ctx1, cancel1 := context.WithCancel(context.Background())
		ctx2 := context.Background()

		type out struct {
			val any
			err error
		}
		res1Ch := make(chan out, 1)
		res2Ch := make(chan out, 1)

		// Caller 1 starts the shared flight.
		go func() {
			s.w.mu.Lock()
			defer s.w.mu.Unlock()
			v, err := s.singleflightQuery(ctx1, "shared:key", "getDelayIncidents", O(), 35000)
			res1Ch <- out{v, err}
		}()

		<-started

		// Caller 2 joins the shared flight.
		joined := make(chan struct{})
		go func() {
			s.w.mu.Lock()
			defer s.w.mu.Unlock()
			close(joined)
			v, err := s.singleflightQuery(ctx2, "shared:key", "getDelayIncidents", O(), 35000)
			res2Ch <- out{v, err}
		}()
		<-joined
		// Give Caller 2 a moment to register as a waiter and enter await.
		time.Sleep(30 * time.Millisecond)

		// Cancel Caller 1 only.
		cancel1()

		select {
		case r1 := <-res1Ch:
			if !errors.Is(r1.err, context.Canceled) {
				t.Fatalf("caller 1 expected context.Canceled, got val=%v err=%v", r1.val, r1.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("caller 1 did not unblock promptly when its context canceled")
		}

		if flightCtxCanceled.Load() {
			t.Fatal("shared flight context was canceled even though caller 2 is still waiting")
		}

		// Release the underlying query; Caller 2 must receive the result.
		close(release)
		select {
		case r2 := <-res2Ch:
			if r2.err != nil {
				t.Fatalf("caller 2 expected nil error, got %v", r2.err)
			}
			o, ok := r2.val.(*Obj)
			if !ok || o.Get("ok") != true {
				t.Fatalf("caller 2 got unexpected result: %#v", r2.val)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("caller 2 did not receive shared flight result")
		}
	})

	t.Run("all waiters cancel cancels underlying worker query", func(t *testing.T) {
		started := make(chan struct{})
		flightCanceled := make(chan struct{})

		s := newTestServer(t, nil)
		s.historyQueryFn = func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			close(started)
			var err error
			s.w.await(func() {
				<-ctx.Done()
				close(flightCanceled)
				err = ctx.Err()
			})
			return nil, err
		}

		ctx1, cancel1 := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			s.w.mu.Lock()
			defer s.w.mu.Unlock()
			_, err := s.singleflightQuery(ctx1, "allcancel:key", "getDelayIncidents", O(), 35000)
			errCh <- err
		}()

		<-started
		cancel1()

		select {
		case err := <-errCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("singleflightQuery did not return promptly on cancel")
		}

		select {
		case <-flightCanceled:
		case <-time.After(2 * time.Second):
			t.Fatal("underlying flight context was not canceled when last waiter left")
		}
	})
}

func makeTempTimetableSQLite(t *testing.T, agencyID string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	p := gtfsTimetablePath(agencyID)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	db, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	schema := `
		CREATE TABLE calendar (service_id TEXT, monday INT, tuesday INT, wednesday INT, thursday INT, friday INT, saturday INT, sunday INT, start_date TEXT, end_date TEXT);
		CREATE TABLE calendar_dates (service_id TEXT, date TEXT, exception_type INT);
		CREATE TABLE routes (route_id TEXT, route_short_name TEXT, route_long_name TEXT);
		CREATE TABLE stops (stop_id TEXT, stop_name TEXT, stop_lat REAL, stop_lon REAL, parent_station TEXT, platform_code TEXT);
		CREATE TABLE trips (trip_id TEXT, route_id TEXT, service_id TEXT, direction_id INT, trip_headsign TEXT, max_stop_sequence INT);
		CREATE TABLE stop_times (trip_id TEXT, stop_id TEXT, stop_sequence INT, arrival_sec INT, departure_sec INT);
	`
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		t.Fatalf("create schema: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close sqlite: %v", err)
	}
	return p
}

func TestRailSQLiteQueriesHonorCallerContextCancellation(t *testing.T) {
	const agency = "renfe_rodalies"
	makeTempTimetableSQLite(t, agency)

	k := &Worker{
		w:      newWorld("worker-sqlite-cancel"),
		railTT: &railTimetables{},
	}
	t.Cleanup(func() { k.railTT.close() })

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	// 1. railDeparturesOp must derive its SQLite context from caller ctx.
	_, err := k.railDeparturesOp(canceledCtx, O("agencyId", agency, "code", "R1", "stopId", "MAT", "direction", "0"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("railDeparturesOp: expected context.Canceled, got %v", err)
	}

	// 2. railScheduledHours must derive its SQLite context from caller ctx
	//    (on cancellation, it aborts the agency without populating scheduled hours).
	hours := k.railScheduledHours(canceledCtx, 24)
	if _, ok := hours[agency]; ok {
		t.Fatalf("railScheduledHours: expected canceled query to skip %s, got %#v", agency, hours[agency])
	}

	// 3. railPlanOp must derive its SQLite context from caller ctx.
	// Seed rtCatalog so railEndsFor resolves two stations > railPlanMinTripM apart.
	origVal, hadOrig := rtCatalog.Load(agency)
	rtCatalog.Store(agency, &rtCatalogOp{
		AgencyID: agency,
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "R1", Name: "R1"}},
		Profiles: map[string]*rtLineProfile{
			"R1": {
				Code: "R1",
				Directions: []rtLineDirection{{
					Stops: []rtLineStop{
						{ID: "MAT", Name: "Mataró", Lat: 41.533, Lon: 2.444},
						{ID: "SAN", Name: "Barcelona Sants", Lat: 41.379, Lon: 2.140},
					},
				}},
			},
		},
	})
	t.Cleanup(func() {
		if hadOrig {
			rtCatalog.Store(agency, origVal)
		} else {
			rtCatalog.Delete(agency)
		}
		catSearchMu.Lock()
		catSearchCache = nil
		catSearchMu.Unlock()
	})
	catSearchMu.Lock()
	catSearchCache = nil
	catSearchMu.Unlock()

	k.w.mu.Lock()
	defer k.w.mu.Unlock()
	_, err = k.railPlanOp(canceledCtx, O(
		"from", O("typed", "Mataró", "name", "Mataró", "lat", 41.533, "lon", 2.444, "hasPoint", true, "explicitPoint", false),
		"to", O("typed", "Barcelona Sants", "name", "Barcelona Sants", "lat", 41.379, "lon", 2.140, "hasPoint", true, "explicitPoint", false),
		"departUnix", float64(time.Now().Unix()),
		"walkingSpeed", 80.0,
		"maxWalkingDistance", 2000.0,
		"preference", "fastest",
	))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("railPlanOp: expected context.Canceled, got %v", err)
	}
}

func TestHPlanPropagatesRequestContext(t *testing.T) {
	w, router := setupMinimalRouterWorld(t)

	orsCtxCanceled := make(chan struct{}, 1)
	orsServer := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			select {
			case orsCtxCanceled <- struct{}{}:
			default:
			}
		case <-time.After(3 * time.Second):
		}
	}))
	t.Cleanup(orsServer.Close)
	resetWalkRouter(t, orsServer.URL)

	railCtxSeen := make(chan context.Context, 1)
	s := &Server{
		w:        w,
		router:   router,
		registry: newTrackerRegistry(w.tracker),
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			if op == "planRail" {
				railCtxSeen <- ctx
				w.await(func() {
					<-ctx.Done()
				})
				return nil, ctx.Err()
			}
			return nil, nil
		},
	}

	reqCtx, cancel := context.WithCancel(context.Background())
	target := "/api/plan?from=Origen&to=Desti&fromLat=41.5392&fromLon=2.4442&toLat=41.5518&toLon=2.4312&departureDate=2026-06-15&departureTime=12:00"
	req := httptest.NewRequest("GET", target, nil).WithContext(reqCtx)
	pathname, rawQuery, _ := splitTarget(target)
	q := &xreq{r: req, method: "GET", url: target, pathname: pathname, query: parseQuery(rawQuery), params: O()}
	res := newXres(httptest.NewRecorder(), q)

	done := make(chan struct{})
	go func() {
		defer close(done)
		w.mu.Lock()
		defer w.mu.Unlock()
		_ = s.hPlan(q, res)
	}()

	var gotRailCtx context.Context
	select {
	case gotRailCtx = <-railCtxSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("hPlan did not invoke railPlanFor")
	}

	cancel()

	select {
	case <-gotRailCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("railPlanFor context was not canceled when HTTP request context canceled")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("hPlan did not return promptly after HTTP request context canceled")
	}
}
