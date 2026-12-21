package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHistoryDBCancelInFlightReadReleasesConnection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := openSeededTestHistoryDB(t, filepath.Join(dir, "cancel_inflight.db"), 6, 30)
	t.Cleanup(func() { h.close() })

	// 1. Cancel an in-flight heavy recursive CTE on readDB and verify it aborts
	// well under 250ms and releases the readDB connection back to the pool.
	reqCtx, cancel := context.WithCancel(context.Background())
	r, err := h.acquireReaderCtx(reqCtx)
	if err != nil {
		t.Fatalf("acquireReaderCtx: %v", err)
	}

	queryStarted := make(chan struct{})
	h.onQuery = func(q string) {
		if strings.Contains(q, "RECURSIVE") {
			select {
			case <-queryStarted:
			default:
				close(queryStarted)
			}
		}
	}

	errCh := make(chan error, 1)
	go func() {
		_, qerr := r.get(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1
				UNION ALL
				SELECT x + 1 FROM cnt WHERE x < 50000000
			)
			SELECT COUNT(*) AS n FROM cnt
		`)
		r.close()
		errCh <- qerr
	}()

	select {
	case <-queryStarted:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for recursive query to start")
	}

	time.Sleep(15 * time.Millisecond)
	cancelAt := time.Now()
	cancel()

	select {
	case qerr := <-errCh:
		elapsed := time.Since(cancelAt)
		if !errors.Is(qerr, context.Canceled) {
			t.Fatalf("expected context.Canceled from aborted query, got: %v", qerr)
		}
		if elapsed > 250*time.Millisecond {
			t.Fatalf("aborted query took %v after cancel (want <= 250ms)", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight SQLite query did not abort after reqCtx cancellation")
	}

	if inUse := h.readDB.Stats().InUse; inUse != 0 {
		t.Fatalf("expected readDB InUse == 0 after canceled reader closed, got %d", inUse)
	}

	// 2. Saturate all 4 readDB connections and confirm a 5th acquireReaderCtx
	// aborts promptly when its caller context is canceled.
	readers := make([]*dbReader, historyDBReadMaxOpenConns)
	for i := range readers {
		rd, err := h.acquireReaderCtx(context.Background())
		if err != nil {
			t.Fatalf("acquireReaderCtx[%d]: %v", i, err)
		}
		readers[i] = rd
	}
	defer func() {
		for _, rd := range readers {
			if rd != nil {
				rd.close()
			}
		}
	}()

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer waitCancel()
	t0 := time.Now()
	_, acqErr := h.acquireReaderCtx(waitCtx)
	if !errors.Is(acqErr, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while waiting for saturated readDB pool, got: %v", acqErr)
	}
	if elapsed := time.Since(t0); elapsed > 250*time.Millisecond {
		t.Fatalf("saturated acquireReaderCtx took %v (want <= 250ms)", elapsed)
	}
}

func TestExecuteDbOperationAll16OpsReturnContextErrors(t *testing.T) {
	h := seedPoolTestDB(t, 40)

	k := newWorker(func(serverMsg) {})
	k.db = h
	k.daemon.db = h
	k.reports.setDatabase(h)
	k.registry.isInitialized = true
	k.railTT = &railTimetables{}

	ops := []struct {
		op   string
		args *Obj
	}{
		{"getVehicleTrail", O("vehicleId", "2670", "minutesBack", 60.0)},
		{"getLineDelayStats", O("lineCode", "L1", "hours", 24.0, "lineId", "1")},
		{"getJournalismReport", O("hours", 24.0)},
		{"getMonthlyReport", O("month", getMadridMonthRange(nil).MonthStr)},
		{"exportDelayLogsCsv", O("hours", 24.0, "page", 1.0, "pageSize", 10.0)},
		{"exportStopVisitsCsv", O("hours", 24.0, "page", 1.0, "pageSize", 10.0)},
		{"getDelayIncidents", O("hours", 24.0, "lineCode", "all", "minDelay", 5.0)},
		{"inspectDelayIncident", O("lineCode", "L1", "stopName", "Pl. Tereses", "windowMins", 60.0)},
		{"getRailLineStats", O("agencyId", "fgc", "line", "S2", "hours", 24.0)},
		{"getNetworkReport", O("hours", 24.0)},
		{"getRailHistory", O("agencyId", "fgc", "line", "S2", "days", 7.0)},
		{"getOperatorLineReport", O("agencyId", "fgc", "line", "S2", "hours", 24.0)},
		{"getOperatorReport", O("hours", 24.0, "trendDays", 7.0)},
		{"getGpsGapHotspots", O("days", 7.0, "lineCode", "L1")},
		{"getGpsGapPasses", O("ids", []any{1.0}, "days", 7.0)},
		{"getGpsGapPaths", O("ids", []any{1.0})},
	}

	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()

	expiredCtx, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	for _, tc := range ops {
		t.Run(tc.op+"/canceled", func(t *testing.T) {
			k.w.mu.Lock()
			_, err := k.executeDbOperation(canceledCtx, tc.op, tc.args)
			k.w.mu.Unlock()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("executeDbOperation(%s) with canceled ctx = %v, want context.Canceled", tc.op, err)
			}
		})
		t.Run(tc.op+"/deadline_exceeded", func(t *testing.T) {
			k.w.mu.Lock()
			_, err := k.executeDbOperation(expiredCtx, tc.op, tc.args)
			k.w.mu.Unlock()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("executeDbOperation(%s) with expired ctx = %v, want context.DeadlineExceeded", tc.op, err)
			}
		})
	}

	// Verify mid-flight cancellation inside getOperatorReport's nested getRailHistory loop.
	t.Run("getOperatorReport/cancel_during_trend_loop", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h.onQuery = func(q string) {
			if strings.Contains(q, "rail_daily_station_stats") {
				cancel()
			}
		}
		defer func() { h.onQuery = nil }()

		k.w.mu.Lock()
		_, err := k.executeDbOperation(ctx, "getOperatorReport", O("hours", 24.0, "trendDays", 7.0))
		k.w.mu.Unlock()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled during getOperatorReport trend loop, got: %v", err)
		}
	})
}

func TestDBReaderCloseCleansTempTablesAfterContextCanceled(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := openSeededTestHistoryDB(t, filepath.Join(dir, "temp_cleanup.db"), 6, 30)
	t.Cleanup(func() { h.close() })

	ctx, cancel := context.WithCancel(context.Background())
	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		t.Fatalf("acquireReaderCtx: %v", err)
	}

	txErr := r.withDeferredTx(func() error {
		if err := r.exec(`
			CREATE TEMP TABLE temp.excluded_logs (id INTEGER PRIMARY KEY);
			CREATE TEMP TABLE temp.excluded_visits (id INTEGER PRIMARY KEY);
			CREATE TEMP TABLE temp.relink_windows (vehicle_id TEXT, line_code TEXT, stale_from_ts REAL, stale_to_ts REAL);
			INSERT INTO temp.excluded_logs (id) VALUES (1);
		`); err != nil {
			return err
		}
		// Cancel caller context while inside deferred tx with populated temp tables.
		cancel()
		// Subsequent read on this reader must fail with context.Canceled.
		_, qerr := r.get("SELECT COUNT(*) AS n FROM temp.excluded_logs")
		return qerr
	})
	if !errors.Is(txErr, context.Canceled) {
		r.close()
		t.Fatalf("expected context.Canceled inside deferred tx after cancel, got: %v", txErr)
	}

	// Closing the reader with a canceled r.ctx must still drop temp tables and
	// return a clean connection to readDB.
	r.close()

	// Check out all 4 readDB connections and confirm none have leftover temp tables.
	conns := make([]*dbReader, historyDBReadMaxOpenConns)
	for i := range conns {
		rd, err := h.acquireReaderCtx(context.Background())
		if err != nil {
			t.Fatalf("acquireReaderCtx[%d]: %v", i, err)
		}
		conns[i] = rd
		defer rd.close()

		row, err := rd.get(`
			SELECT COUNT(*) AS n
			FROM sqlite_temp_master
			WHERE type = 'table' AND name IN ('excluded_logs', 'excluded_visits', 'relink_windows')
		`)
		if err != nil {
			t.Fatalf("check sqlite_temp_master[%d]: %v", i, err)
		}
		if got := row.Num("n"); got != 0 {
			t.Fatalf("connection %d still had %v leftover temp tables after canceled dbReader.close()", i, got)
		}
	}

	// Close the held connections so we can verify that an active cached CSV generation
	// preserves temp.excluded_logs across dbReader.close() while still dropping
	// temp.relink_windows and uncached temp.excluded_visits.
	for _, rd := range conns {
		rd.close()
	}

	rCached, err := h.acquireReaderCtx(context.Background())
	if err != nil {
		t.Fatalf("acquireReaderCtx(cached): %v", err)
	}
	if err := rCached.insertExcludedIDs("excluded_logs", []int64{1, 2}); err != nil {
		rCached.close()
		t.Fatalf("insertExcludedIDs(logs): %v", err)
	}
	if err := rCached.insertExcludedIDs("excluded_visits", []int64{3}); err != nil {
		rCached.close()
		t.Fatalf("insertExcludedIDs(visits): %v", err)
	}
	if err := rCached.exec("CREATE TEMP TABLE temp.relink_windows (vehicle_id TEXT, line_code TEXT, stale_from_ts REAL, stale_to_ts REAL)"); err != nil {
		rCached.close()
		t.Fatalf("create relink_windows: %v", err)
	}
	gen := h.nextCsvSnapGen()
	h.csvSnapMu.Lock()
	h.csvSnaps = map[float64]*csvPhantomSnapshot{
		24: {
			hoursBack: 24,
			createdAt: time.Now(),
			logs:      &csvTableSnapshot{hasIDs: true, excludedIDs: []int64{1, 2}, gen: gen},
		},
	}
	h.csvSnapMu.Unlock()
	rCached.setExcludedGen("logs", gen)
	rCached.close()

	// Verify temp.excluded_logs survived on the cached connection, while temp.excluded_visits
	// and temp.relink_windows were dropped.
	h.readDB.SetMaxOpenConns(1)
	rCheck, err := h.acquireReaderCtx(context.Background())
	if err != nil {
		t.Fatalf("acquireReaderCtx(check): %v", err)
	}
	defer rCheck.close()
	if !rCheck.hasExcludedGen("logs", gen) {
		t.Fatalf("expected warm pooled connection to preserve cached logs generation %d", gen)
	}
	rows, err := rCheck.all(`SELECT name FROM sqlite_temp_master WHERE type = 'table' AND name IN ('excluded_logs', 'excluded_visits', 'relink_windows') ORDER BY name`)
	if err != nil {
		t.Fatalf("query sqlite_temp_master(cached): %v", err)
	}
	if len(rows) != 1 || rows[0].Str("name") != "excluded_logs" {
		t.Fatalf("expected only temp.excluded_logs preserved, got %+v", rows)
	}
}

func TestWorkerShutdownCancelsActiveReadQueryBeforeDeadline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := openSeededTestHistoryDB(t, filepath.Join(dir, "shutdown_active_read.db"), 6, 30)

	k := newWorker(func(serverMsg) {})
	k.db = h
	k.daemon.db = h
	k.reports.setDatabase(h)
	k.registry.isInitialized = true
	k.railTT = &railTimetables{}

	go k.dispatch()

	// Start a long-running query directly on readDB tracked by handlerWG,
	// simulating an in-flight analytics DB_REQUEST.
	started := make(chan struct{})
	h.onQuery = func(q string) {
		if strings.Contains(q, "RECURSIVE") {
			select {
			case <-started:
			default:
				close(started)
			}
		}
	}

	queryErrCh := make(chan error, 1)
	k.handlerWG.Add(1)
	go func() {
		defer k.handlerWG.Done()
		r, err := h.acquireReaderCtx(context.Background())
		if err != nil {
			queryErrCh <- err
			return
		}
		defer r.close()
		_, err = r.get(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1
				UNION ALL
				SELECT x + 1 FROM cnt WHERE x < 50000000
			)
			SELECT COUNT(*) AS n FROM cnt
		`)
		queryErrCh <- err
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for long read query to start")
	}

	deadline := time.Now().Add(1500 * time.Millisecond)
	if !k.inbox.push(workerMsg{typ: "SHUTDOWN", deadline: deadline}) {
		t.Fatal("failed to enqueue SHUTDOWN")
	}

	select {
	case <-k.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not exit before deadline while long read query was active")
	}

	if time.Now().After(deadline) {
		t.Fatalf("worker shutdown exceeded m.deadline by %v", time.Since(deadline))
	}

	select {
	case qerr := <-queryErrCh:
		if !errors.Is(qerr, context.Canceled) {
			t.Fatalf("expected active read query to fail with context.Canceled on SHUTDOWN, got: %v", qerr)
		}
	case <-time.After(time.Second):
		t.Fatal("long read query goroutine did not exit")
	}
}

func TestWorkerShutdownWithHeldWriteMuFallsBackToForceCloseBeforeDeadline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := openSeededTestHistoryDB(t, filepath.Join(dir, "shutdown_held_writemu.db"), 6, 30)

	k := newWorker(func(serverMsg) {})
	k.db = h
	k.daemon.db = h
	k.reports.setDatabase(h)
	k.registry.isInitialized = true
	k.railTT = &railTimetables{}

	// Seed an open visit so shutdown exercises flushAllVisitsCtx under writeMu contention.
	now := float64(nowMs())
	k.daemon.openVisits.Set("2699", &openVisit{
		key:        "L1|0|Pl. Tereses",
		vehicleID:  "2699",
		lineCode:   "L1",
		direction:  "0",
		stopName:   "Pl. Tereses",
		firstTs:    now - 30_000,
		lastTs:     now,
		lastDelay:  2.0,
		count:      2,
		isRealTime: true,
	})

	// Hold h.writeMu to simulate a wedged background maintenance job.
	h.writeMu.Lock()
	var unlockOnce sync.Once
	unlockWriteMu := func() { unlockOnce.Do(func() { h.writeMu.Unlock() }) }
	t.Cleanup(unlockWriteMu)

	go k.dispatch()

	deadline := time.Now().Add(400 * time.Millisecond)
	if !k.inbox.push(workerMsg{typ: "SHUTDOWN", deadline: deadline}) {
		t.Fatal("failed to enqueue SHUTDOWN")
	}

	select {
	case <-k.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("worker SHUTDOWN stalled when h.writeMu was held")
	}

	if over := time.Since(deadline); over > 150*time.Millisecond {
		t.Fatalf("worker SHUTDOWN exceeded deadline by %v", over)
	}
	if !h.isClosed() {
		t.Fatal("expected HistoryDB to be marked closed via forceClose fallback")
	}
	unlockWriteMu()
}

func TestHistoryDBMaintenanceStopsPromptlyOnCancelReadsAndMaintenance(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := openSeededTestHistoryDB(t, filepath.Join(dir, "maint_cancel.db"), 6, 30)
	t.Cleanup(func() { h.close() })

	// Seed enough old rows so pruneTableBatched takes multiple batches.
	oldTs := float64(nowMs() - 40*86400*1000)
	if err := h.withTx(func() error {
		for i := 0; i < 60; i++ {
			if _, err := h.run(`
				INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, timestamp, agency_id, mode)
				VALUES ('2670', '1', 'L1', 'Mataró Bus', 'S1', 'Pl. Tereses', 2, ?, 'mataro', 'bus')
			`, oldTs+float64(i)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed old rows: %v", err)
	}

	var batches atomic.Int32
	canceled := make(chan struct{})
	h.onQuery = func(q string) {
		if strings.HasPrefix(q, "DELETE FROM delay_logs") {
			if batches.Add(1) == 2 {
				h.cancelReadsAndMaintenance()
				select {
				case <-canceled:
				default:
					close(canceled)
				}
			}
		}
	}

	cutoff := float64(nowMs() - 10*86400*1000)
	deleted, err := h.pruneTableBatched("delay_logs", "timestamp", cutoff, 5)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected pruneTableBatched to return context.Canceled, got deleted=%v err=%v", deleted, err)
	}
	if deleted >= 60 {
		t.Fatalf("expected pruneTableBatched to stop early after cancel, deleted=%v", deleted)
	}
}

func TestHistoryDBRollbackOnCommitError(t *testing.T) {
	t.Parallel()

	t.Run("withTxCtx", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		h := openSeededTestHistoryDB(t, filepath.Join(dir, "withtxctx_commit_err.db"), 2, 30)
		t.Cleanup(func() { h.close() })

		ctx, cancel := context.WithCancel(context.Background())
		now := float64(nowMs())
		err := h.withTxCtx(ctx, func() error {
			if _, err := h.runCtx(ctx, `
				INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, timestamp, agency_id, mode)
				VALUES ('ROLLBACK_CTX', '1', 'L1', 'Mataró Bus', 'S1', 'Pl. Tereses', 3, ?, 'mataro', 'bus')
			`, now); err != nil {
				return err
			}
			// Cancel context after writes succeed so COMMIT fails with context.Canceled.
			cancel()
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled on COMMIT, got: %v", err)
		}

		// A subsequent BEGIN IMMEDIATE must succeed (no wedged open transaction).
		if err := h.withTx(func() error {
			_, err := h.run(`
				INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, timestamp, agency_id, mode)
				VALUES ('AFTER_CTX', '1', 'L1', 'Mataró Bus', 'S1', 'Pl. Tereses', 2, ?, 'mataro', 'bus')
			`, now+1000)
			return err
		}); err != nil {
			t.Fatalf("subsequent withTx after failed COMMIT: %v", err)
		}

		row, err := h.get("SELECT COUNT(*) AS n FROM delay_logs WHERE vehicle_id = 'ROLLBACK_CTX'")
		if err != nil {
			t.Fatalf("check rolled back row: %v", err)
		}
		if got := row.Num("n"); got != 0 {
			t.Fatalf("expected uncommitted row to be rolled back, found %v", got)
		}
	})

	t.Run("withTx", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		h := openSeededTestHistoryDB(t, filepath.Join(dir, "withtx_commit_err.db"), 2, 30)
		t.Cleanup(func() { h.close() })

		if err := h.exec(`
			PRAGMA foreign_keys = ON;
			CREATE TABLE tx_fk_parent (id INTEGER PRIMARY KEY);
			CREATE TABLE tx_fk_child (
				id INTEGER PRIMARY KEY,
				parent_id INTEGER NOT NULL REFERENCES tx_fk_parent(id) DEFERRABLE INITIALLY DEFERRED
			);
		`); err != nil {
			t.Fatalf("setup deferred FK tables: %v", err)
		}

		err := h.withTx(func() error {
			// Deferred FK check passes INSERT and fails at COMMIT, leaving the
			// SQLite transaction active unless ROLLBACK runs.
			_, err := h.run("INSERT INTO tx_fk_child (id, parent_id) VALUES (1, 999)")
			return err
		})
		if err == nil {
			t.Fatal("expected deferred foreign key error on COMMIT, got nil")
		}

		if err := h.withTx(func() error {
			_, err := h.run("INSERT INTO tx_fk_parent (id) VALUES (42)")
			return err
		}); err != nil {
			t.Fatalf("subsequent withTx after failed COMMIT: %v", err)
		}
	})

	t.Run("dbReader.withDeferredTx", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		h := openSeededTestHistoryDB(t, filepath.Join(dir, "deferred_commit_err.db"), 2, 30)
		t.Cleanup(func() { h.close() })

		ctx, cancel := context.WithCancel(context.Background())
		r, err := h.acquireReaderCtx(ctx)
		if err != nil {
			t.Fatalf("acquireReaderCtx: %v", err)
		}
		defer r.close()

		err = r.withDeferredTx(func() error {
			// Execute a read so SQLite actually activates the deferred transaction.
			if _, err := r.get("SELECT COUNT(*) AS n FROM delay_logs"); err != nil {
				return err
			}
			cancel()
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled on deferred COMMIT, got: %v", err)
		}

		// Restore an active context on the same pinned reader connection and
		// verify a new BEGIN/COMMIT succeeds (no wedged transaction).
		r.ctx = context.Background()
		if err := r.withDeferredTx(func() error {
			_, err := r.get("SELECT COUNT(*) AS n FROM delay_logs")
			return err
		}); err != nil {
			t.Fatalf("subsequent withDeferredTx after failed COMMIT: %v", err)
		}
	})

	railCases := []struct {
		name string
		run  func(h *HistoryDB) error
	}{
		{
			name: "foldRailCancels",
			run: func(h *HistoryDB) error {
				return h.foldRailCancels()
			},
		},
		{
			name: "foldRailChunkOpts",
			run: func(h *HistoryDB) error {
				in, on := railHistoryAgencies()
				return h.foldRailChunkOpts(in, railBucketsSQL(on), 0, 1000, true, true)
			},
		},
		{
			name: "foldRailTripLastSeenChunk",
			run: func(h *HistoryDB) error {
				in, _ := railHistoryAgencies()
				return h.foldRailTripLastSeenChunk(in, 0, 1000)
			},
		},
		{
			name: "foldRailStationHourlyChunk",
			run: func(h *HistoryDB) error {
				in, _ := railHistoryAgencies()
				return h.foldRailStationHourlyChunk(in, 0, 1000)
			},
		},
	}

	for _, tc := range railCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			h := openSeededTestHistoryDB(t, filepath.Join(dir, tc.name+".db"), 2, 30)
			t.Cleanup(func() { h.close() })

			now := float64(nowMs())
			if err := h.withTx(func() error {
				if _, err := h.run(`
					INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
					VALUES ('FGC-1', 'S2', '0', 'Sabadell', ?, ?, 2, 1, 'fgc', 'rail')
				`, now-60_000, now); err != nil {
					return err
				}
				_, err := h.run(`
					INSERT INTO rail_cancellations (agency_id, trip_id, service_date, line_code, scheduled_start, first_seen, last_seen)
					VALUES ('fgc', 'T1', '2026-10-01', 'S2', ?, ?, ?)
				`, now, now, now)
				return err
			}); err != nil {
				t.Fatalf("seed rail data: %v", err)
			}

			// Cancel maintenance context right as COMMIT executes so COMMIT fails
			// with context.Canceled while h.lifeCtx stays active.
			h.onQuery = func(q string) {
				if q == "COMMIT" {
					h.cancelReadsAndMaintenance()
				}
			}
			err := tc.run(h)
			h.onQuery = nil
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("%s expected context.Canceled on COMMIT, got: %v", tc.name, err)
			}

			// Subsequent BEGIN IMMEDIATE via withTx must succeed.
			if err := h.withTx(func() error {
				_, err := h.run(`
					INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, timestamp, agency_id, mode)
					VALUES ('AFTER_RAIL', '1', 'L1', 'Mataró Bus', 'S1', 'Pl. Tereses', 1, ?, 'mataro', 'bus')
				`, now+1000)
				return err
			}); err != nil {
				t.Fatalf("subsequent BEGIN IMMEDIATE after %s failed COMMIT: %v", tc.name, err)
			}
		})
	}
}

func TestDBReaderQueryRowsNormalizesMidScanCancellation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := openSeededTestHistoryDB(t, filepath.Join(dir, "queryrows_cancel.db"), 2, 30)
	t.Cleanup(func() { h.close() })

	t.Run("mid_scan_cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		r, err := h.acquireReaderCtx(ctx)
		if err != nil {
			t.Fatalf("acquireReaderCtx: %v", err)
		}
		defer r.close()

		rows, stmtCancel, err := r.queryRows(`
			WITH RECURSIVE cnt(x) AS (
				SELECT 1
				UNION ALL
				SELECT x + 1 FROM cnt WHERE x < 5000000
			)
			SELECT x FROM cnt
		`)
		if err != nil {
			t.Fatalf("queryRows: %v", err)
		}
		defer stmtCancel()
		defer rows.Close()

		var seen int
		var scanErr error
		for rows.Next() {
			var x int64
			if err := rows.Scan(&x); err != nil {
				scanErr = err
				break
			}
			seen++
			if seen == 5 {
				cancel()
			}
		}
		gotErr := scanErr
		if gotErr == nil {
			gotErr = rows.Err()
		}
		if !errors.Is(gotErr, context.Canceled) {
			t.Fatalf("expected context.Canceled on mid-scan cancellation, got: %v (seen=%d)", gotErr, seen)
		}
	})

	t.Run("non_canceled_scan_error_preserved", func(t *testing.T) {
		r, err := h.acquireReaderCtx(context.Background())
		if err != nil {
			t.Fatalf("acquireReaderCtx: %v", err)
		}
		defer r.close()

		rows, stmtCancel, err := r.queryRows("SELECT 'not-a-number'")
		if err != nil {
			t.Fatalf("queryRows: %v", err)
		}
		defer stmtCancel()
		defer rows.Close()

		if !rows.Next() {
			t.Fatalf("expected 1 row, rows.Err()=%v", rows.Err())
		}
		var n int64
		scanErr := rows.Scan(&n)
		if scanErr == nil {
			t.Fatal("expected scan error converting string to int64, got nil")
		}
		if isCtxErr(scanErr) {
			t.Fatalf("expected non-context scan error, got context error: %v", scanErr)
		}
	})
}
