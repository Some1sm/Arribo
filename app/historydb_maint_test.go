package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func openMaintTestDB(tb testing.TB, name string) *HistoryDB {
	tb.Helper()
	return openSeededTestHistoryDB(tb, filepath.Join(tb.TempDir(), name), 6, 30)
}

// seedExpiredAndFreshAllSixTables populates expired and fresh rows across all
// six tables pruned by pruneOldRecords.
func seedExpiredAndFreshAllSixTables(tb testing.TB, h *HistoryDB, expiredPerTable, freshPerTable int) (snapCut, delayCut float64) {
	tb.Helper()
	now := float64(nowMs())
	snapCut = now - h.snapshotRetentionHours*3600*1000
	delayCut = now - h.delayRetentionDays*86400*1000

	oldSnapTs := snapCut - 2*3600*1000    // 2h before snapshot cutoff
	oldDelayTs := delayCut - 2*86400*1000 // 2d before delay cutoff
	freshTs := now - 5*60*1000            // 5m ago

	insertBatch := func(count int, baseTs float64, prefix string) error {
		return h.withTx(func() error {
			for i := 0; i < count; i++ {
				ts := baseTs - float64(i*1000)
				veh := fmt.Sprintf("%s-v%d", prefix, i%10)
				line := fmt.Sprintf("L%d", (i%4)+1)
				stop := fmt.Sprintf("Stop-%d", i%8)

				if _, err := h.run(`
					INSERT INTO vehicle_snapshots
					(vehicle_id, line_id, line_code, agency, lat, lon, speed_kmh, bearing, delay_mins, is_realtime, status, timestamp, agency_id, mode)
					VALUES (?, '1', ?, 'Mataró Bus', 41.54, 2.44, 20, 90, 1, 1, 'active', ?, 'mataro', 'bus')`,
					veh, line, ts,
				); err != nil {
					return err
				}

				if _, err := h.run(`
					INSERT INTO delay_logs
					(vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time, is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
					VALUES (?, '1', ?, 'Mataró Bus', 'S1', ?, 2, '10:00', '10:02', 1, 0, ?, '0', 'siri', ?, 'mataro', 'bus')`,
					veh, line, stop, ts, ts,
				); err != nil {
					return err
				}

				if _, err := h.run(`
					INSERT INTO stop_visits
					(vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, agency_id, mode)
					VALUES (?, ?, '0', ?, ?, ?, 2, 1, 1, 'mataro', 'bus')`,
					veh, line, stop, ts-15000, ts,
				); err != nil {
					return err
				}

				if _, err := h.run(`
					INSERT INTO gps_gaps
					(vehicle_id, line_code, direction, lost_ts, regained_ts, gap_sec, lost_lat, lost_lon, regained_lat, regained_lon, stop_name, at_terminal, feed_wide, agency_id, mode)
					VALUES (?, ?, '0', ?, ?, 120, 41.54, 2.44, 41.55, 2.45, ?, 0, 0, 'mataro', 'bus')`,
					veh, line, ts, ts+120000, stop,
				); err != nil {
					return err
				}

				if _, err := h.run(`
					INSERT INTO rail_cancellations
					(agency_id, trip_id, service_date, line_code, headsign, scheduled_start, first_seen, last_seen)
					VALUES ('rodalies', ?, '2026-01-01', 'R1', 'Mataró', ?, ?, ?)`,
					fmt.Sprintf("%s-trip-%d", prefix, i), ts, ts-60000, ts,
				); err != nil {
					return err
				}

				if _, err := h.run(`
					INSERT INTO rail_platforms
					(agency_id, stop_id, line_code, direction, platform, sightings, first_seen, last_seen)
					VALUES ('rodalies', ?, 'R1', 0, ?, 1, ?, ?)`,
					fmt.Sprintf("%s-st-%d", prefix, i), fmt.Sprintf("V%d", i%6+1), ts-60000, ts,
				); err != nil {
					return err
				}
			}
			return nil
		})
	}

	if expiredPerTable > 0 {
		// Seed vehicle_snapshots with oldSnapTs and the other 5 tables with oldDelayTs
		// via separate timestamps: use oldDelayTs for all 6 (it is also < snapCut).
		if err := insertBatch(expiredPerTable, oldDelayTs, "exp"); err != nil {
			tb.Fatalf("seed expired rows failed: %v", err)
		}
		// Also seed one snapshot that is older than snapCut (6h) but newer than delayCut (30d)
		// to verify snapshot retention cutoff is respected independently.
		if err := h.withTx(func() error {
			_, err := h.run(`
				INSERT INTO vehicle_snapshots
				(vehicle_id, line_id, line_code, agency, lat, lon, speed_kmh, bearing, delay_mins, is_realtime, status, timestamp, agency_id, mode)
				VALUES ('exp-snap-only', '1', 'L1', 'Mataró Bus', 41.54, 2.44, 20, 90, 1, 1, 'active', ?, 'mataro', 'bus')`,
				oldSnapTs,
			)
			return err
		}); err != nil {
			tb.Fatalf("seed snapshot-only expired row failed: %v", err)
		}
	}
	if freshPerTable > 0 {
		if err := insertBatch(freshPerTable, freshTs, "fresh"); err != nil {
			tb.Fatalf("seed fresh rows failed: %v", err)
		}
	}
	return snapCut, delayCut
}

func countTableRows(tb testing.TB, h *HistoryDB, table string) int {
	tb.Helper()
	row, err := h.get("SELECT COUNT(*) AS n FROM " + table)
	if err != nil {
		tb.Fatalf("count %s failed: %v", table, err)
	}
	return int(row.Num("n"))
}

func TestPruneOldRecordsAllSixTablesAndPassiveCheckpoint(t *testing.T) {
	t.Parallel()
	h := openMaintTestDB(t, "maint_all_six.db")

	// Seed more than one batch (1250 > pruneBatchSize=1000) of expired rows plus
	// 15 fresh rows in every pruned table.
	const expiredN = 1250
	const freshN = 15
	seedExpiredAndFreshAllSixTables(t, h, expiredN, freshN)

	// Verify EXPLAIN QUERY PLAN uses a timestamp index for the rowid subquery on all 6 tables.
	prunedTables := []struct{ table, col string }{
		{"vehicle_snapshots", "timestamp"},
		{"delay_logs", "timestamp"},
		{"stop_visits", "last_ts"},
		{"gps_gaps", "lost_ts"},
		{"rail_cancellations", "last_seen"},
		{"rail_platforms", "last_seen"},
	}
	for _, spec := range prunedTables {
		q := "EXPLAIN QUERY PLAN " + pruneBatchSQL(spec.table, spec.col, pruneBatchSize)
		rows, err := h.all(q, float64(nowMs()))
		if err != nil {
			t.Fatalf("EXPLAIN QUERY PLAN for %s failed: %v", spec.table, err)
		}
		var planLines []string
		usedIndex, fullScan := false, false
		for _, r := range rows {
			detail := r.Str("detail")
			planLines = append(planLines, detail)
			if strings.Contains(detail, "USING COVERING INDEX") || strings.Contains(detail, "USING INDEX") ||
				strings.Contains(detail, "USING PRIMARY KEY") {
				usedIndex = true
			}
			if strings.HasPrefix(detail, "SCAN delays") || strings.HasPrefix(detail, "SCAN visits") {
				fullScan = true
			}
		}
		if !usedIndex || fullScan {
			t.Fatalf("expected %s batched delete to seek, got plan:\n%s",
				spec.table, strings.Join(planLines, "\n"))
		}
	}

	// Capture queries executed during online pruneOldRecords.
	var mu sync.Mutex
	var passiveCalls, truncateCalls, batchedDeleteCalls int
	h.queryHook = func(q string) {
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(q, "wal_checkpoint(PASSIVE)") {
			passiveCalls++
		}
		if strings.Contains(q, "wal_checkpoint(TRUNCATE)") {
			truncateCalls++
		}
		if strings.Contains(q, "WHERE rowid IN (SELECT rowid FROM ") ||
			strings.Contains(q, "DELETE FROM visits INDEXED BY idx_visits_id WHERE id IN") ||
			strings.Contains(q, "DELETE FROM delays INDEXED BY idx_delays_id WHERE id IN") {
			batchedDeleteCalls++
		}
	}

	h.pruneOldRecords()

	mu.Lock()
	gotPassive := passiveCalls
	gotTruncate := truncateCalls
	gotBatches := batchedDeleteCalls
	mu.Unlock()

	if gotPassive != 1 {
		t.Fatalf("expected 1 PRAGMA wal_checkpoint(PASSIVE) during pruneOldRecords, got %d", gotPassive)
	}
	if gotTruncate != 0 {
		t.Fatalf("expected 0 PRAGMA wal_checkpoint(TRUNCATE) during online pruneOldRecords, got %d", gotTruncate)
	}
	// Each of the 6 tables has >= 1250 expired rows -> at least 2 batches per table = 12+.
	if gotBatches < 12 {
		t.Fatalf("expected at least 12 batched rowid DELETE statements across 6 tables, got %d", gotBatches)
	}

	// Verify all expired rows are removed and all fresh rows remain intact.
	for _, spec := range prunedTables {
		if got := countTableRows(t, h, spec.table); got != freshN {
			t.Fatalf("table %s row count after prune = %d, want %d (fresh only)", spec.table, got, freshN)
		}
	}

	// Verify hourly rollup ran before deletes and preserved stats.
	if got := countTableRows(t, h, "hourly_line_stats"); got == 0 {
		t.Fatal("expected hourly_line_stats to be populated before raw delay_logs were pruned")
	}

	// Verify clean shutdown still runs PRAGMA wal_checkpoint(TRUNCATE).
	h.close()
	mu.Lock()
	gotTruncateAfterClose := truncateCalls
	mu.Unlock()
	if gotTruncateAfterClose != 1 {
		t.Fatalf("expected 1 PRAGMA wal_checkpoint(TRUNCATE) during close(), got %d", gotTruncateAfterClose)
	}
}

func TestPruneTableBatchedAbortsOnShutdown(t *testing.T) {
	t.Parallel()
	h := openMaintTestDB(t, "maint_shutdown_abort.db")

	// Seed 3500 expired snapshots (requires 4 batches of 1000).
	now := float64(nowMs())
	oldTs := now - 24*3600*1000
	if err := h.withTx(func() error {
		for i := 0; i < 3500; i++ {
			if _, err := h.run(`
				INSERT INTO vehicle_snapshots
				(vehicle_id, line_id, line_code, agency, lat, lon, timestamp, agency_id, mode)
				VALUES ('v1', '1', 'L1', 'Mataró Bus', 41.54, 2.44, ?, 'mataro', 'bus')`,
				oldTs-float64(i*1000),
			); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed failed: %v", err)
	}

	var closeOnce sync.Once
	var batchesStarted atomic.Int32
	closeDone := make(chan struct{})
	h.queryHook = func(q string) {
		if strings.HasPrefix(q, "DELETE FROM vehicle_snapshots WHERE rowid IN") {
			if batchesStarted.Add(1) == 1 {
				// Trigger shutdown right as the first batch executes; close() will
				// set h.closed immediately and acquire h.writeMu as soon as batch 1
				// commits and unlocks, nil-ing h.conn before batch 2 starts.
				closeOnce.Do(func() {
					go func() {
						h.close()
						close(closeDone)
					}()
				})
			}
		}
	}

	deleted, err := h.pruneTableBatched("vehicle_snapshots", "timestamp", now-6*3600*1000, pruneBatchSize)
	<-closeDone

	if err == nil {
		t.Fatalf("expected pruneTableBatched to abort with error on shutdown, got nil (deleted=%v)", deleted)
	}
	if deleted >= 3500 {
		t.Fatalf("expected pruneTableBatched to abort before deleting all 3500 rows, deleted=%v", deleted)
	}
}

func TestPruneOldRecordsConcurrentReadsAndWrites(t *testing.T) {
	h := openMaintTestDB(t, "maint_concurrent.db")

	const expiredN = 2500
	const freshN = 20
	snapCut, delayCut := seedExpiredAndFreshAllSixTables(t, h, expiredN, freshN)

	// Start 4 concurrent readDB readers exercising the full read pool while
	// pruneOldRecords runs, ensuring zero SQLite busy-timeout errors.
	stopReaders := make(chan struct{})
	var readerWg sync.WaitGroup
	readerErrs := make(chan error, 64)
	for i := 0; i < 4; i++ {
		readerWg.Add(1)
		go func(id int) {
			defer readerWg.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
				}
				r, err := h.acquireReader()
				if err != nil {
					select {
					case readerErrs <- fmt.Errorf("reader %d acquire: %w", id, err):
					default:
					}
					return
				}
				if err := r.exec("BEGIN DEFERRED"); err != nil {
					r.close()
					select {
					case readerErrs <- fmt.Errorf("reader %d begin: %w", id, err):
					default:
					}
					return
				}
				if _, err := r.get("SELECT COUNT(*) AS n FROM delay_logs"); err != nil {
					_ = r.exec("ROLLBACK")
					r.close()
					select {
					case readerErrs <- fmt.Errorf("reader %d query: %w", id, err):
					default:
					}
					return
				}
				// Hold the read snapshot briefly so a blocking TRUNCATE checkpoint would stall.
				time.Sleep(15 * time.Millisecond)
				_ = r.exec("ROLLBACK")
				r.close()
			}
		}(i)
	}

	// Start pruneOldRecords in background.
	pruneDone := make(chan struct{})
	pruneStart := time.Now()
	var pruneDur time.Duration
	go func() {
		defer close(pruneDone)
		h.pruneOldRecords()
		pruneDur = time.Since(pruneStart)
	}()

	// Concurrently issue live ingestion writes (recordDelayLog & recordVehicleSnapshot)
	// while pruning is active and measure per-write latency.
	var writeLatencies []time.Duration
	var delayWrites, snapWrites int
	now := float64(nowMs())
writeLoop:
	for i := 0; ; i++ {
		select {
		case <-pruneDone:
			break writeLoop
		default:
		}
		w0 := time.Now()
		if i%2 == 0 {
			h.recordDelayLog(O(
				"vehicleId", "2680",
				"lineId", "1",
				"lineCode", "L1",
				"agency", "Mataró Bus",
				"stopId", "S1",
				"stopName", "Pl. Tereses",
				"delayMins", 2.0,
				"isRealTime", true,
				"timestamp", now+float64(i),
			))
			delayWrites++
		} else {
			h.recordVehicleSnapshot(O(
				"vehicleId", "2680",
				"lineId", "1",
				"lineCode", "L1",
				"agency", "Mataró Bus",
				"lat", 41.54,
				"lon", 2.44,
				"delayMins", 2.0,
				"isRealTime", true,
				"timestamp", now+float64(i),
			))
			snapWrites++
		}
		writeLatencies = append(writeLatencies, time.Since(w0))
		time.Sleep(2 * time.Millisecond)
	}

	close(stopReaders)
	readerWg.Wait()
	close(readerErrs)

	for err := range readerErrs {
		t.Fatalf("concurrent readDB reader error: %v", err)
	}
	if h.lastWriteErrMs.Load() != 0 {
		t.Fatal("expected zero write errors during concurrent pruning and reads")
	}
	if len(writeLatencies) < 5 {
		t.Fatalf("expected multiple concurrent live writes during prune, got %d", len(writeLatencies))
	}

	sort.Slice(writeLatencies, func(i, j int) bool { return writeLatencies[i] < writeLatencies[j] })
	p95 := writeLatencies[int(float64(len(writeLatencies)-1)*0.95)]
	maxLat := writeLatencies[len(writeLatencies)-1]
	t.Logf("concurrent writes during prune (%v): count=%d p95=%v max=%v", pruneDur, len(writeLatencies), p95, maxLat)

	// Assert bounded write latency (no multi-second stalls and writes interleave
	// cleanly rather than blocking for the full prune duration).
	if p95 > 500*time.Millisecond {
		t.Fatalf("concurrent write p95 latency too high during prune: %v (> 500ms)", p95)
	}
	if maxLat >= pruneDur/2 {
		t.Fatalf("concurrent write max latency (%v) was not bounded well below total prune duration (%v)", maxLat, pruneDur)
	}

	// Verify all expired rows are removed across all 6 tables.
	expiredChecks := []struct {
		table, col string
		cut        float64
	}{
		{"vehicle_snapshots", "timestamp", snapCut},
		{"delay_logs", "timestamp", delayCut},
		{"stop_visits", "last_ts", delayCut},
		{"gps_gaps", "lost_ts", delayCut},
		{"rail_cancellations", "last_seen", delayCut},
		{"rail_platforms", "last_seen", delayCut},
	}
	for _, c := range expiredChecks {
		row, err := h.get(fmt.Sprintf("SELECT COUNT(*) AS n FROM %s WHERE %s < ?", c.table, c.col), c.cut)
		if err != nil {
			t.Fatalf("query expired %s failed: %v", c.table, err)
		}
		if int(row.Num("n")) != 0 {
			t.Fatalf("expected 0 expired rows remaining in %s, got %d", c.table, int(row.Num("n")))
		}
	}

	// Verify fresh rows + newly written live rows are intact.
	if got := countTableRows(t, h, "vehicle_snapshots"); got != freshN+snapWrites {
		t.Fatalf("vehicle_snapshots count = %d, want %d (fresh %d + live %d)", got, freshN+snapWrites, freshN, snapWrites)
	}
	if got := countTableRows(t, h, "delay_logs"); got != freshN+delayWrites {
		t.Fatalf("delay_logs count = %d, want %d (fresh %d + live %d)", got, freshN+delayWrites, freshN, delayWrites)
	}
}

// legacyPruneOldRecords reproduces the pre-fix single-transaction 6-table delete
// and blocking PRAGMA wal_checkpoint(TRUNCATE) for before-vs-after benchmarking.
func (h *HistoryDB) legacyPruneOldRecords() {
	daysRetention := h.delayRetentionDays
	if !h.ensureOpen() {
		return
	}
	_, _ = h.aggregateHourlyStats()
	_, _ = h.aggregateHourlyVisitStats()
	_, _ = h.aggregateRailHistory()
	snapCut := float64(nowMs()) - h.snapshotRetentionHours*3600*1000
	_ = func() error {
		h.writeMu.Lock()
		defer h.writeMu.Unlock()
		if h.conn == nil {
			return fmt.Errorf("database unavailable")
		}
		if err := h.exec("BEGIN IMMEDIATE"); err != nil {
			return err
		}
		txErr := func() error {
			if _, err := h.run("DELETE FROM vehicle_snapshots WHERE timestamp < ?", snapCut); err != nil {
				return err
			}
			cutoff := float64(nowMs()) - daysRetention*86400*1000
			if _, err := h.run("DELETE FROM delay_logs WHERE timestamp < ?", cutoff); err != nil {
				return err
			}
			if _, err := h.run("DELETE FROM stop_visits WHERE last_ts < ?", cutoff); err != nil {
				return err
			}
			if _, err := h.run("DELETE FROM gps_gaps WHERE lost_ts < ?", cutoff); err != nil {
				return err
			}
			if _, err := h.run("DELETE FROM rail_cancellations WHERE last_seen < ?", cutoff); err != nil {
				return err
			}
			if _, err := h.run("DELETE FROM rail_platforms WHERE last_seen < ?", cutoff); err != nil {
				return err
			}
			return nil
		}()
		if txErr != nil {
			_ = h.exec("ROLLBACK")
			return txErr
		}
		return h.exec("COMMIT")
	}()
	h.writeMu.Lock()
	h.checkpointTruncateLocked()
	h.writeMu.Unlock()
}

func BenchmarkPruneOldRecordsConcurrentWriteLatency(b *testing.B) {
	const expiredPerTable = 4000

	runBench := func(b *testing.B, pruneFn func(*HistoryDB)) {
		var p95TotalMs, maxTotalMs float64
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			h := openMaintTestDB(b, fmt.Sprintf("bench_%d.db", i))
			seedExpiredAndFreshAllSixTables(b, h, expiredPerTable, 10)
			// Pre-run rollups so the benchmark isolates the delete + checkpoint phases.
			_, _ = h.aggregateHourlyStats()
			_, _ = h.aggregateHourlyVisitStats()
			_, _ = h.aggregateRailHistory()

			// Hold an active readDB reader snapshot periodically (simulating dashboard traffic).
			stopReader := make(chan struct{})
			var rwg sync.WaitGroup
			rwg.Add(1)
			go func() {
				defer rwg.Done()
				for {
					select {
					case <-stopReader:
						return
					default:
					}
					r, err := h.acquireReader()
					if err != nil {
						return
					}
					_ = r.exec("BEGIN DEFERRED")
					_, _ = r.get("SELECT COUNT(*) AS n FROM delay_logs")
					time.Sleep(150 * time.Millisecond)
					_ = r.exec("ROLLBACK")
					r.close()
					time.Sleep(10 * time.Millisecond)
				}
			}()
			time.Sleep(10 * time.Millisecond)

			b.StartTimer()
			pruneDone := make(chan struct{})
			go func() {
				defer close(pruneDone)
				pruneFn(h)
			}()

			// Dispatch live ingestion writes at a steady 10ms cadence while pruning
			// is running so queued writes accurately capture lock-hold stalls.
			var latMu sync.Mutex
			var lats []time.Duration
			var wwg sync.WaitGroup
			now := float64(nowMs())
			ticker := time.NewTicker(10 * time.Millisecond)
		loop:
			for j := 0; ; j++ {
				select {
				case <-pruneDone:
					break loop
				case <-ticker.C:
					idx := j
					wwg.Add(1)
					go func() {
						defer wwg.Done()
						w0 := time.Now()
						h.recordDelayLog(O(
							"vehicleId", "2680",
							"lineId", "1",
							"lineCode", "L1",
							"stopName", "Pl. Tereses",
							"delayMins", 1.0,
							"isRealTime", true,
							"timestamp", now+float64(idx),
						))
						lat := time.Since(w0)
						latMu.Lock()
						lats = append(lats, lat)
						latMu.Unlock()
					}()
				}
			}
			ticker.Stop()
			wwg.Wait()
			b.StopTimer()

			close(stopReader)
			rwg.Wait()
			h.close()

			if len(lats) > 0 {
				sort.Slice(lats, func(a, c int) bool { return lats[a] < lats[c] })
				p95 := lats[int(float64(len(lats)-1)*0.95)]
				mx := lats[len(lats)-1]
				p95TotalMs += float64(p95.Nanoseconds()) / 1e6
				maxTotalMs += float64(mx.Nanoseconds()) / 1e6
			}
		}
		b.ReportMetric(p95TotalMs/float64(b.N), "p95_write_ms/op")
		b.ReportMetric(maxTotalMs/float64(b.N), "max_write_ms/op")
	}

	b.Run("Before_SingleTxAndTruncate", func(b *testing.B) {
		runBench(b, func(h *HistoryDB) { h.legacyPruneOldRecords() })
	})
	b.Run("After_BatchedPruneAndPassiveCheckpoint", func(b *testing.B) {
		runBench(b, func(h *HistoryDB) { h.pruneOldRecords() })
	})
}
