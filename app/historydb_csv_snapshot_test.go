package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCsvSnapshotSingleflightLeaderCancelDoesNotFailWaiter(t *testing.T) {
	t.Run("getOrComputeCsvPhantomSnapshotCtx", func(t *testing.T) {
		h := openPhantomTestDB(t)
		ensureIncidentTestSchedules(t)

		inFlight := make(chan struct{})
		release := make(chan struct{})
		var hooked atomic.Bool
		h.queryHook = func(q string) {
			if strings.Contains(q, "FROM delay_kinds") && hooked.CompareAndSwap(false, true) {
				close(inFlight)
				<-release
			}
		}
		defer func() { h.queryHook = nil }()

		leaderCtx, leaderCancel := context.WithCancel(context.Background())
		defer leaderCancel()

		type phantomRes struct {
			snap *csvPhantomSnapshot
			err  error
		}
		leaderCh := make(chan phantomRes, 1)
		waiterCh := make(chan phantomRes, 1)

		go func() {
			s, err := h.getOrComputeCsvPhantomSnapshotCtx(leaderCtx, 24.0)
			leaderCh <- phantomRes{s, err}
		}()

		<-inFlight

		go func() {
			s, err := h.getOrComputeCsvPhantomSnapshotCtx(context.Background(), 24.0)
			waiterCh <- phantomRes{s, err}
		}()

		waitUntil(t, "the waiter to join the phantom call", func() bool {
			h.csvSnapMu.Lock()
			defer h.csvSnapMu.Unlock()
			f := h.csvSnapCalls[24.0]
			return f != nil && f.waiters == 2
		})

		// Cancel leader; leader must fail promptly while the call stays alive for the waiter.
		leaderCancel()
		select {
		case lr := <-leaderCh:
			if !errors.Is(lr.err, context.Canceled) {
				t.Fatalf("leader err = %v, want context.Canceled", lr.err)
			}
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("leader did not return promptly after cancel")
		}

		close(release)

		select {
		case wr := <-waiterCh:
			if wr.err != nil || wr.snap == nil {
				t.Fatalf("waiter failed after leader cancel: snap=%v err=%v", wr.snap, wr.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("waiter did not complete after releasing the call")
		}
	})

	t.Run("getCsvFilterSnapshotCtx", func(t *testing.T) {
		h := openPhantomTestDB(t)
		ensureIncidentTestSchedules(t)

		// Pre-populate the cached phantom snapshot so both callers enter the table call together.
		cachedSnap := seedCsvSnapshot(h, 24)

		inFlight := make(chan struct{})
		release := make(chan struct{})
		var hooked atomic.Bool
		h.queryHook = func(q string) {
			if strings.Contains(q, "MAX(id)") && hooked.CompareAndSwap(false, true) {
				close(inFlight)
				<-release
			}
		}
		defer func() { h.queryHook = nil }()

		leaderCtx, leaderCancel := context.WithCancel(context.Background())
		defer leaderCancel()

		type tblRes struct {
			snap *csvPhantomSnapshot
			tbl  *csvRowCounts
			err  error
		}
		leaderCh := make(chan tblRes, 1)
		waiterCh := make(chan tblRes, 1)

		go func() {
			s, tbl, err := h.getCsvFilterSnapshotCtx(leaderCtx, 24.0, delaysCsvSource)
			leaderCh <- tblRes{s, tbl, err}
		}()

		<-inFlight

		go func() {
			s, tbl, err := h.getCsvFilterSnapshotCtx(context.Background(), 24.0, delaysCsvSource)
			waiterCh <- tblRes{s, tbl, err}
		}()

		waitUntil(t, "the waiter to join the table call", func() bool {
			cachedSnap.mu.Lock()
			defer cachedSnap.mu.Unlock()
			f := cachedSnap.calls[delaysCsvSource.table]
			return f != nil && f.waiters == 2
		})

		leaderCancel()
		select {
		case lr := <-leaderCh:
			if !errors.Is(lr.err, context.Canceled) {
				t.Fatalf("leader err = %v, want context.Canceled", lr.err)
			}
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("leader did not return promptly after cancel")
		}

		close(release)

		select {
		case wr := <-waiterCh:
			if wr.err != nil || wr.snap != cachedSnap || wr.tbl == nil {
				t.Fatalf("waiter failed after leader cancel: snap=%v tbl=%v err=%v", wr.snap, wr.tbl, wr.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("waiter did not complete after releasing the table call")
		}
	})
}

func TestCsvSnapshotSingleflightAllWaitersCancelAbortsDetachedReader(t *testing.T) {
	t.Run("phantom_flight_cancels_when_last_waiter_leaves", func(t *testing.T) {
		h := openPhantomTestDB(t)
		h.readDB.SetMaxOpenConns(1)

		// Hold the sole read connection so the flight's acquireReaderCtx(flightCtx) blocks.
		blocker, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader blocker: %v", err)
		}
		defer blocker.close()

		ctx1, cancel1 := context.WithCancel(context.Background())
		ctx2, cancel2 := context.WithCancel(context.Background())
		defer cancel1()
		defer cancel2()

		errCh1 := make(chan error, 1)
		errCh2 := make(chan error, 1)

		go func() {
			_, err := h.getOrComputeCsvPhantomSnapshotCtx(ctx1, 24.0)
			errCh1 <- err
		}()

		var flight *sharedCall[*csvPhantomSnapshot]
		waitUntil(t, "an active phantom call", func() bool {
			h.csvSnapMu.Lock()
			defer h.csvSnapMu.Unlock()
			flight = h.csvSnapCalls[24.0]
			return flight != nil
		})

		go func() {
			_, err := h.getOrComputeCsvPhantomSnapshotCtx(ctx2, 24.0)
			errCh2 <- err
		}()

		waitUntil(t, "the second waiter", func() bool {
			h.csvSnapMu.Lock()
			defer h.csvSnapMu.Unlock()
			return flight.waiters == 2
		})

		// Cancel the first waiter: the call must stay running.
		cancel1()
		if err := <-errCh1; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter 1 err = %v, want context.Canceled", err)
		}
		select {
		case <-flight.done:
			t.Fatal("phantom call canceled while a second waiter was still active")
		case <-time.After(25 * time.Millisecond):
		}

		// Cancel the last waiter: the detached context must cancel even while the blocker is held.
		cancel2()
		if err := <-errCh2; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter 2 err = %v, want context.Canceled", err)
		}
		select {
		case <-flight.done:
			if !errors.Is(flight.err, context.Canceled) {
				t.Fatalf("detached phantom err = %v, want context.Canceled", flight.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("detached phantom call did not cancel after the last waiter left")
		}
	})

	t.Run("table_flight_cancels_when_last_waiter_leaves", func(t *testing.T) {
		h := openPhantomTestDB(t)
		h.readDB.SetMaxOpenConns(1)
		cachedSnap := seedCsvSnapshot(h, 24)

		blocker, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader blocker: %v", err)
		}
		defer blocker.close()

		ctx1, cancel1 := context.WithCancel(context.Background())
		ctx2, cancel2 := context.WithCancel(context.Background())
		defer cancel1()
		defer cancel2()

		errCh1 := make(chan error, 1)
		errCh2 := make(chan error, 1)

		go func() {
			_, _, err := h.getCsvFilterSnapshotCtx(ctx1, 24.0, delaysCsvSource)
			errCh1 <- err
		}()

		var flight *sharedCall[*csvRowCounts]
		waitUntil(t, "an active table call", func() bool {
			cachedSnap.mu.Lock()
			defer cachedSnap.mu.Unlock()
			flight = cachedSnap.calls[delaysCsvSource.table]
			return flight != nil
		})

		go func() {
			_, _, err := h.getCsvFilterSnapshotCtx(ctx2, 24.0, delaysCsvSource)
			errCh2 <- err
		}()

		waitUntil(t, "the second waiter", func() bool {
			cachedSnap.mu.Lock()
			defer cachedSnap.mu.Unlock()
			return flight.waiters == 2
		})

		// Cancel the first waiter: the call must stay running.
		cancel1()
		if err := <-errCh1; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter 1 err = %v, want context.Canceled", err)
		}
		select {
		case <-flight.done:
			t.Fatal("table call canceled while a second waiter was still active")
		case <-time.After(25 * time.Millisecond):
		}

		// Cancel the last waiter: the detached context must cancel even while the blocker is held.
		cancel2()
		if err := <-errCh2; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter 2 err = %v, want context.Canceled", err)
		}
		select {
		case <-flight.done:
			if !errors.Is(flight.err, context.Canceled) {
				t.Fatalf("detached table err = %v, want context.Canceled", flight.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("detached table call did not cancel after the last waiter left")
		}
	})
}

func TestCsvExportWarmPagesReuseSnapshot(t *testing.T) {
	ensureIncidentTestSchedules(t)
	h := newTestHistoryDB(t)
	h.readDB.SetMaxOpenConns(1)

	const hours = 168.0
	const minMs = 60_000.0
	dayBase := testDayBaseMs(1, 12)

	// Seed valid rows + excluded depot rows for both delay_logs and stop_visits.
	for i := 0; i < 6; i++ {
		ts := dayBase + float64(i)*minMs
		insertDelayRow(t, h, ts, "2601", "1", "L1", "0", "Stop "+string(rune('A'+i)), 2)
		insertStopVisitRow(t, h, "mataro", ts, "2601", "L1", "0", "Stop "+string(rune('A'+i)), 2)
	}
	insertDelayRow(t, h, dayBase+10*minMs, "2699", "1", "L1", "0", "Cotxeres", 12)
	insertStopVisitRow(t, h, "mataro", dayBase+10*minMs, "2699", "L1", "0", "Cotxeres", 12)

	queries := countStorageQueries(h)
	defer func() { h.queryHook = nil }()

	// The first page finds the phantom stretches and counts; the later ones
	// only read their rows (one walk over delays each, none for visits).
	for _, tc := range []struct {
		name     string
		export   func(page float64) *Obj
		pageRead int64
	}{
		{"delay_logs", func(p float64) *Obj { return h.exportDelayLogsCsv(hours, p, 2.0) }, 1},
		{"stop_visits", func(p float64) *Obj { return h.exportStopVisitsCsv(hours, p, 2.0) }, 0},
	} {
		if res := tc.export(1); res.Num("total") != 6 {
			t.Fatalf("%s total = %v, want 6", tc.name, res.Num("total"))
		}
		for p := 1; p <= 3; p++ {
			walks, counts := queries.delayWalks.Load(), queries.csvCounts.Load()
			res := tc.export(float64(p))
			if !res.IsUndef("error") || res.Num("total") != 6 {
				t.Fatalf("%s page %d: total=%v error=%v", tc.name, p, res.Num("total"), res.Get("error"))
			}
			if got := queries.delayWalks.Load() - walks; got != tc.pageRead {
				t.Fatalf("%s warm page %d walked delays %d times, want %d", tc.name, p, got, tc.pageRead)
			}
			if got := queries.csvCounts.Load() - counts; got != 0 {
				t.Fatalf("%s warm page %d counted rows again", tc.name, p)
			}
		}
		csvAllPages(t, tc.export, 2)
	}
}

func TestSingleflightCsvCancelsWorkerHistoryQueryWhenNoWaitersRemain(t *testing.T) {
	s := newTestServer(t, nil)

	queryStarted := make(chan struct{}, 2)
	queryCanceled := make(chan struct{}, 2)
	releaseSecond := make(chan struct{})

	s.w.fr.setHistoryGatewayCtx(func(ctx context.Context, op string, args *Obj) (any, error) {
		queryStarted <- struct{}{}
		select {
		case <-ctx.Done():
			queryCanceled <- struct{}{}
			return nil, ctx.Err()
		case <-releaseSecond:
			return O("csv", delayLogsCsvHeader, "total", 0.0, "page", 1.0, "totalPages", 1.0), nil
		}
	})

	// 1. Single caller aborts: worker historyQuery must receive context cancellation promptly.
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		_, err := s.singleflightCsv(ctx, "exportCsv", 48, 1, false)
		errCh <- err
	}()

	<-queryStarted
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("singleflightCsv err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("singleflightCsv did not return after cancel")
	}

	select {
	case <-queryCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("worker historyQuery did not receive context cancellation when last waiter left")
	}

	// 2. Two callers share a flight: canceling only the first must NOT cancel worker historyQuery.
	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	var wg sync.WaitGroup
	wg.Add(2)
	var errA, errB error
	var resB any

	go func() {
		defer wg.Done()
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		_, errA = s.singleflightCsv(ctxA, "exportVisitsCsv", 24, 1, false)
	}()

	<-queryStarted

	go func() {
		defer wg.Done()
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		resB, errB = s.singleflightCsv(context.Background(), "exportVisitsCsv", 24, 1, false)
	}()

	// Wait until caller B joins the flight.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.w.mu.Lock()
		f := s.csvFlights[csvFlightKey{which: "exportVisitsCsv", hours: 24, page: 1, raw: false}]
		waiters := 0
		if f != nil {
			waiters = f.waiters
		}
		s.w.mu.Unlock()
		if waiters == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancelA()
	select {
	case <-queryCanceled:
		t.Fatal("worker historyQuery canceled while second waiter was still active")
	case <-time.After(30 * time.Millisecond):
	}

	close(releaseSecond)
	wg.Wait()

	if !errors.Is(errA, context.Canceled) {
		t.Fatalf("caller A err = %v, want context.Canceled", errA)
	}
	if errB != nil || resB == nil {
		t.Fatalf("caller B failed after caller A canceled: res=%v err=%v", resB, errB)
	}
}

func TestHistoryDBForceCloseStopsCsvSnapEvictTimers(t *testing.T) {
	h := newTestHistoryDB(t)
	h.csvSnapTTL = time.Hour

	snap1, err := h.getOrComputeCsvPhantomSnapshot(24)
	if err != nil {
		t.Fatalf("getOrComputeCsvPhantomSnapshot(24): %v", err)
	}
	snap2, err := h.getOrComputeCsvPhantomSnapshot(48)
	if err != nil {
		t.Fatalf("getOrComputeCsvPhantomSnapshot(48): %v", err)
	}

	h.csvSnapMu.Lock()
	t1 := snap1.evictTimer
	t2 := snap2.evictTimer
	h.csvSnapMu.Unlock()
	if t1 == nil || t2 == nil {
		t.Fatalf("expected active evictTimers before forceClose, got t1=%v t2=%v", t1, t2)
	}

	h.forceClose()

	// Timer.Stop returns false if the timer was already stopped by forceClose.
	if t1.Stop() {
		t.Fatal("expected snap1.evictTimer to be stopped by forceClose")
	}
	if t2.Stop() {
		t.Fatal("expected snap2.evictTimer to be stopped by forceClose")
	}

	h.csvSnapMu.Lock()
	if snap1.evictTimer != nil || snap2.evictTimer != nil {
		h.csvSnapMu.Unlock()
		t.Fatal("expected evictTimer fields cleared by forceClose")
	}
	if h.csvSnaps != nil || h.csvSnapCalls != nil {
		h.csvSnapMu.Unlock()
		t.Fatal("expected csvSnaps and csvSnapCalls nil after forceClose")
	}
	h.csvSnapMu.Unlock()
}

// A panic in a detached flight must reach the waiters as an error, not end the
// process, and must neither leak the reader nor leave the flight registered.
func TestCsvSnapshotFlightPanicBecomesError(t *testing.T) {
	for _, tc := range []struct{ name, match string }{
		{"phantom_flight", "FROM delay_kinds"},
		{"table_flight", "MAX(id)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := openPhantomTestDB(t)
			ensureIncidentTestSchedules(t)
			h.readDB.SetMaxOpenConns(1)

			var hooked atomic.Bool
			h.queryHook = func(q string) {
				if strings.Contains(q, tc.match) && hooked.CompareAndSwap(false, true) {
					panic("boom")
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, _, err := h.getCsvFilterSnapshotCtx(ctx, 24.0, delaysCsvSource); !errors.Is(err, errSharedCallPanic) {
				t.Fatalf("err = %v, want errSharedCallPanic", err)
			}
			// The sole pooled connection is free again and a retry succeeds.
			_, tbl, err := h.getCsvFilterSnapshotCtx(ctx, 24.0, delaysCsvSource)
			if err != nil || tbl == nil {
				t.Fatalf("retry after panic: tbl=%v err=%v", tbl, err)
			}
		})
	}
}
