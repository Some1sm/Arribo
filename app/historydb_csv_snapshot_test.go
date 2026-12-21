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
			if strings.Contains(q, "FROM delay_logs") && hooked.CompareAndSwap(false, true) {
				close(inFlight)
				<-release
			}
		}
		defer func() { h.queryHook = nil }()

		leaderCtx, leaderCancel := context.WithCancel(context.Background())
		defer leaderCancel()

		type phantomRes struct {
			snap *csvPhantomSnapshot
			rdr  *dbReader
			err  error
		}
		leaderCh := make(chan phantomRes, 1)
		waiterCh := make(chan phantomRes, 1)

		go func() {
			s, r, err := h.getOrComputeCsvPhantomSnapshotCtx(leaderCtx, 24.0)
			leaderCh <- phantomRes{s, r, err}
		}()

		<-inFlight

		go func() {
			s, r, err := h.getOrComputeCsvPhantomSnapshotCtx(context.Background(), 24.0)
			waiterCh <- phantomRes{s, r, err}
		}()

		// Wait until waiter joins the in-flight phantom snapshot.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			h.csvSnapMu.Lock()
			f := h.csvSnapFlights[24.0]
			waiters := 0
			if f != nil {
				waiters = f.waiters
			}
			h.csvSnapMu.Unlock()
			if waiters == 2 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}

		// Cancel leader; leader must fail promptly while flight stays alive for waiter.
		leaderCancel()
		select {
		case lr := <-leaderCh:
			if lr.rdr != nil {
				lr.rdr.close()
			}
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
			if wr.rdr != nil {
				wr.rdr.close()
			}
			if wr.err != nil || wr.snap == nil {
				t.Fatalf("waiter failed after leader cancel: snap=%v err=%v", wr.snap, wr.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("waiter did not complete after releasing flight")
		}
	})

	t.Run("getCsvFilterSnapshotCtx", func(t *testing.T) {
		h := openPhantomTestDB(t)
		ensureIncidentTestSchedules(t)

		// Pre-populate cached phantom snapshot so both callers enter the table flight together.
		now := float64(nowMs())
		cachedSnap := &csvPhantomSnapshot{
			hoursBack: 24.0,
			cutoff:    now - 24*3600*1000,
			until:     now,
			createdAt: time.Now(),
		}
		h.csvSnapMu.Lock()
		h.csvSnaps = map[float64]*csvPhantomSnapshot{24.0: cachedSnap}
		h.csvSnapMu.Unlock()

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
			snap    *csvPhantomSnapshot
			tbl     *csvTableSnapshot
			rdr     *dbReader
			applied bool
			err     error
		}
		leaderCh := make(chan tblRes, 1)
		waiterCh := make(chan tblRes, 1)

		go func() {
			s, tbl, r, applied, err := h.getCsvFilterSnapshotCtx(leaderCtx, 24.0, "logs")
			leaderCh <- tblRes{s, tbl, r, applied, err}
		}()

		<-inFlight

		go func() {
			s, tbl, r, applied, err := h.getCsvFilterSnapshotCtx(context.Background(), 24.0, "logs")
			waiterCh <- tblRes{s, tbl, r, applied, err}
		}()

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			cachedSnap.mu.Lock()
			f := cachedSnap.logsFlight
			waiters := 0
			if f != nil {
				waiters = f.waiters
			}
			cachedSnap.mu.Unlock()
			if waiters == 2 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}

		leaderCancel()
		select {
		case lr := <-leaderCh:
			if lr.rdr != nil {
				lr.rdr.close()
			}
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
			if wr.rdr != nil {
				wr.rdr.close()
			}
			if wr.err != nil || wr.snap != cachedSnap || wr.tbl == nil {
				t.Fatalf("waiter failed after leader cancel: snap=%v tbl=%v err=%v", wr.snap, wr.tbl, wr.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("waiter did not complete after releasing table flight")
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
			_, r, err := h.getOrComputeCsvPhantomSnapshotCtx(ctx1, 24.0)
			if r != nil {
				r.close()
			}
			errCh1 <- err
		}()

		var flight *csvSnapFlight
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			h.csvSnapMu.Lock()
			flight = h.csvSnapFlights[24.0]
			h.csvSnapMu.Unlock()
			if flight != nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if flight == nil {
			t.Fatal("expected active csvSnapFlight")
		}

		go func() {
			_, r, err := h.getOrComputeCsvPhantomSnapshotCtx(ctx2, 24.0)
			if r != nil {
				r.close()
			}
			errCh2 <- err
		}()

		deadline = time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			h.csvSnapMu.Lock()
			waiters := flight.waiters
			h.csvSnapMu.Unlock()
			if waiters == 2 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}

		// Cancel first waiter: flight must stay running.
		cancel1()
		if err := <-errCh1; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter 1 err = %v, want context.Canceled", err)
		}
		select {
		case <-flight.done:
			t.Fatal("flight canceled prematurely while second waiter was still active")
		case <-time.After(25 * time.Millisecond):
		}

		// Cancel last waiter: detached flightCtx must cancel promptly even while blocker is held.
		cancel2()
		if err := <-errCh2; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter 2 err = %v, want context.Canceled", err)
		}
		select {
		case <-flight.done:
			if !errors.Is(flight.err, context.Canceled) {
				t.Fatalf("detached flight err = %v, want context.Canceled", flight.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("detached phantom flight did not cancel promptly after last waiter left")
		}
	})

	t.Run("table_flight_cancels_when_last_waiter_leaves", func(t *testing.T) {
		h := openPhantomTestDB(t)
		h.readDB.SetMaxOpenConns(1)

		now := float64(nowMs())
		cachedSnap := &csvPhantomSnapshot{
			hoursBack: 24.0,
			cutoff:    now - 24*3600*1000,
			until:     now,
			createdAt: time.Now(),
		}
		h.csvSnapMu.Lock()
		h.csvSnaps = map[float64]*csvPhantomSnapshot{24.0: cachedSnap}
		h.csvSnapMu.Unlock()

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
			_, _, r, _, err := h.getCsvFilterSnapshotCtx(ctx1, 24.0, "logs")
			if r != nil {
				r.close()
			}
			errCh1 <- err
		}()

		var flight *csvTableFlight
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			cachedSnap.mu.Lock()
			flight = cachedSnap.logsFlight
			cachedSnap.mu.Unlock()
			if flight != nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if flight == nil {
			t.Fatal("expected active csvTableFlight")
		}

		go func() {
			_, _, r, _, err := h.getCsvFilterSnapshotCtx(ctx2, 24.0, "logs")
			if r != nil {
				r.close()
			}
			errCh2 <- err
		}()

		deadline = time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			cachedSnap.mu.Lock()
			waiters := flight.waiters
			cachedSnap.mu.Unlock()
			if waiters == 2 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}

		cancel1()
		if err := <-errCh1; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter 1 err = %v, want context.Canceled", err)
		}
		select {
		case <-flight.done:
			t.Fatal("table flight canceled prematurely while second waiter was still active")
		case <-time.After(25 * time.Millisecond):
		}

		cancel2()
		if err := <-errCh2; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter 2 err = %v, want context.Canceled", err)
		}
		select {
		case <-flight.done:
			if !errors.Is(flight.err, context.Canceled) {
				t.Fatalf("detached table flight err = %v, want context.Canceled", flight.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("detached table flight did not cancel promptly after last waiter left")
		}
	})
}

func TestCsvExportMultiPageWarmReaderSkipsInsertExcludedIDs(t *testing.T) {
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

	var logInserts, visitInserts atomic.Int64
	h.queryHook = func(q string) {
		if strings.HasPrefix(q, "INSERT INTO temp.excluded_logs ") {
			logInserts.Add(1)
		}
		if strings.HasPrefix(q, "INSERT INTO temp.excluded_visits ") {
			visitInserts.Add(1)
		}
	}
	defer func() { h.queryHook = nil }()

	// Export 3 pages of delay_logs: page 1 populates temp.excluded_logs; pages 2 & 3 reuse it.
	for p := 1; p <= 3; p++ {
		res := h.exportDelayLogsCsv(hours, float64(p), 2.0)
		if !res.IsUndef("error") {
			t.Fatalf("delay_logs page %d error: %v", p, res.Get("error"))
		}
		if res.Num("total") != 6 {
			t.Fatalf("delay_logs page %d total = %v, want 6", p, res.Num("total"))
		}
		if p == 1 && logInserts.Load() != 1 {
			t.Fatalf("expected 1 INSERT INTO temp.excluded_logs on page 1, got %d", logInserts.Load())
		}
		if p >= 2 && logInserts.Load() != 1 {
			t.Fatalf("expected warm reader on page %d to skip insertExcludedIDs, got %d inserts", p, logInserts.Load())
		}
	}

	// Verify hasExcludedGen reports true on the warm pooled reader.
	h.csvSnapMu.Lock()
	snap := h.csvSnaps[hours]
	h.csvSnapMu.Unlock()
	if snap == nil || snap.logs == nil || snap.logs.gen == 0 {
		t.Fatal("expected cached logs snapshot with non-zero gen")
	}
	rCheck, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	if !rCheck.hasExcludedGen("logs", snap.logs.gen) {
		rCheck.close()
		t.Fatalf("expected warm pooled reader hasExcludedGen(logs, %d) == true", snap.logs.gen)
	}
	rCheck.close()

	// Export 3 pages of stop_visits: page 1 populates temp.excluded_visits; pages 2 & 3 reuse it.
	for p := 1; p <= 3; p++ {
		res := h.exportStopVisitsCsv(hours, float64(p), 2.0)
		if !res.IsUndef("error") {
			t.Fatalf("stop_visits page %d error: %v", p, res.Get("error"))
		}
		if res.Num("total") != 6 {
			t.Fatalf("stop_visits page %d total = %v, want 6", p, res.Num("total"))
		}
		if p == 1 && visitInserts.Load() != 1 {
			t.Fatalf("expected 1 INSERT INTO temp.excluded_visits on page 1, got %d", visitInserts.Load())
		}
		if p >= 2 && visitInserts.Load() != 1 {
			t.Fatalf("expected warm reader on visits page %d to skip insertExcludedIDs, got %d inserts", p, visitInserts.Load())
		}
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

	snap1, r1, err := h.getOrComputeCsvPhantomSnapshot(24)
	if err != nil {
		t.Fatalf("getOrComputeCsvPhantomSnapshot(24): %v", err)
	}
	if r1 != nil {
		r1.close()
	}
	snap2, r2, err := h.getOrComputeCsvPhantomSnapshot(48)
	if err != nil {
		t.Fatalf("getOrComputeCsvPhantomSnapshot(48): %v", err)
	}
	if r2 != nil {
		r2.close()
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
	if h.csvSnaps != nil || h.csvSnapFlights != nil || h.readerSnaps != nil {
		h.csvSnapMu.Unlock()
		t.Fatal("expected csvSnaps, csvSnapFlights, and readerSnaps nil after forceClose")
	}
	h.csvSnapMu.Unlock()
}

func TestTotalCsvCachedIDsCountsRelinkWindowsAgainstBudget(t *testing.T) {
	h := openPhantomTestDB(t)
	h.csvSnapMaxIDs = 10
	h.csvSnapMaxTotalIDs = 4

	// Seed a cached snapshot with 3 relink windows and 0 excluded IDs.
	h.csvSnapMu.Lock()
	h.csvSnaps = map[float64]*csvPhantomSnapshot{
		12: {
			hoursBack: 12,
			createdAt: time.Now(),
			windows: []relinkWindow{
				{vehicleID: "2601", lineCode: "L1", staleFromTs: 1, staleToTs: 2},
				{vehicleID: "2602", lineCode: "L1", staleFromTs: 3, staleToTs: 4},
				{vehicleID: "2603", lineCode: "L1", staleFromTs: 5, staleToTs: 6},
			},
			logs: &csvTableSnapshot{hasIDs: true, excludedIDs: []int64{100}, gen: 1},
		},
	}
	gotTotal := h.totalCsvCachedIDsLocked()
	h.csvSnapMu.Unlock()

	if gotTotal != 4 {
		t.Fatalf("totalCsvCachedIDsLocked() = %d, want 4 (3 windows + 1 excludedID)", gotTotal)
	}

	// Seed 1 excluded row in the DB; because cached total is already 4 == cap 4,
	// computing a new table snapshot with 1 excluded ID (4 + 1 = 5 > 4) must fall back to hasIDs=false.
	night := madridTime(nowMs())
	nightTs := float64(time.Date(night.Year(), night.Month(), night.Day(), 3, 0, 0, 0, madrid).UnixMilli())
	if nightTs > float64(nowMs()) {
		nightTs -= 24 * 3600 * 1000
	}
	insertPhantomDelayLog(t, h, "2680", "L1", "0", "Rodalies", 20, nightTs, "")

	_, tbl, rdr, _, err := h.getCsvFilterSnapshot(48, "logs")
	if err != nil {
		t.Fatalf("getCsvFilterSnapshot(48): %v", err)
	}
	if rdr != nil {
		rdr.close()
	}
	if tbl.hasIDs || len(tbl.excludedIDs) != 0 {
		t.Fatalf("expected hasIDs=false when windows + excludedIDs exceeds cap, got hasIDs=%v len=%d", tbl.hasIDs, len(tbl.excludedIDs))
	}
}

// A panic in a detached flight must reach the waiters as an error, not end the
// process, and must neither leak the reader nor leave the flight registered.
func TestCsvSnapshotFlightPanicBecomesError(t *testing.T) {
	for _, tc := range []struct{ name, match string }{
		{"phantom_flight", "FROM delay_logs"},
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
			if _, _, _, _, err := h.getCsvFilterSnapshotCtx(ctx, 24.0, "logs"); !errors.Is(err, errCsvFlightPanic) {
				t.Fatalf("err = %v, want errCsvFlightPanic", err)
			}
			// The sole pooled connection is free again and a retry succeeds.
			_, tbl, rdr, _, err := h.getCsvFilterSnapshotCtx(ctx, 24.0, "logs")
			if rdr != nil {
				rdr.close()
			}
			if err != nil || tbl == nil {
				t.Fatalf("retry after panic: tbl=%v err=%v", tbl, err)
			}
		})
	}
}
