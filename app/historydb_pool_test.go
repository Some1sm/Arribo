package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// seedPoolTestDB populates a HistoryDB with realistic Mataró bus delay_logs,
// stop_visits (including a trip-relink stretch so temp.relink_windows and
// temp.excluded_* are populated), vehicle_snapshots, and gps_gaps.
func seedPoolTestDB(tb testing.TB, numStops int) *HistoryDB {
	tb.Helper()
	loadTestSchedules(tb)
	dir := tb.TempDir()
	h := openSeededTestHistoryDB(tb, filepath.Join(dir, "pool_test.db"), 6, 30)

	// Anchor timestamps around today at 12:00 Europe/Madrid (guaranteed inside
	// revenue service for all Mataró lines, and within a 24h window from now).
	now := nowMs()
	base := now - 2*3600*1000 // 2 hours ago
	lines := []string{"L1", "L2", "L3", "L4"}
	stops := []string{"Pl. Tereses", "Rodalies", "Parc Central", "La Coma", "Cirera", "Cerdanyola"}

	if err := h.withTx(func() error {
		for i := 0; i < numStops; i++ {
			line := lines[i%len(lines)]
			stop := stops[i%len(stops)]
			veh := fmt.Sprintf("267%d", i%6)
			ts := float64(base + int64(i)*1000)
			delay := float64((i % 12) - 1) // -1..+10 min
			if err := h.recordStopVisitLocked(O(
				"vehicleId", veh,
				"lineCode", line,
				"direction", "0",
				"stopName", stop,
				"firstTs", ts-15000,
				"lastTs", ts,
				"delayMins", delay,
				"sampleCount", 2.0,
				"scheduledTime", "10:00",
				"actualTime", "10:03",
				"timesSource", "siri",
				"isRealTime", true,
				"measuredDelayMins", delay,
				"source", "live",
				"measuredMethod", "operator_trip",
				"tripAgrees", 1.0,
			)); err != nil {
				return err
			}
			if _, err := h.run(`
				INSERT INTO delay_logs
				(vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time, is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
				VALUES (?, ?, ?, 'Mataró Bus', ?, ?, ?, '10:00', '10:03', 1, ?, ?, '0', 'siri', ?, 'mataro', 'bus')`,
				veh, line[1:], line, fmt.Sprintf("S%d", i%len(stops)), stop, delay,
				boolToFloat(delay > 3), ts, ts,
			); err != nil {
				return err
			}
		}
		// Inject a trip-relink stretch on L1 bus 2699 (+30 -> +0 within 2 min)
		// so setRelinkWindows populates temp.relink_windows on every serviceFilter call.
		relBase := float64(base - 30*60*1000)
		for j, d := range []float64{30, 31, 30, 0} {
			ts := relBase + float64(j*60*1000)
			if _, err := h.run(`
				INSERT INTO delay_logs
				(vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time, is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
				VALUES ('2699', '1', 'L1', 'Mataró Bus', 'S1', ?, ?, '09:30', '10:00', 1, 1, ?, '0', 'siri', ?, 'mataro', 'bus')`,
				stops[j%len(stops)], d, ts, ts,
			); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		tb.Fatalf("seedPoolTestDB failed: %v", err)
	}
	return h
}

func boolToFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func TestHistoryDBReadPoolLifecycleAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	h := &HistoryDB{
		dbPath:                 filepath.Join(dir, "lifecycle.db"),
		snapshotRetentionHours: 6,
		delayRetentionDays:     30,
	}
	if !h.init() {
		t.Fatal("HistoryDB init failed")
	}
	if h.db == nil || h.conn == nil || h.readDB == nil {
		t.Fatalf("expected writer db/conn and readDB to be open: db=%v conn=%v readDB=%v", h.db != nil, h.conn != nil, h.readDB != nil)
	}
	if got := h.readDB.Stats().MaxOpenConnections; got != 4 {
		t.Fatalf("readDB MaxOpenConnections = %d, want 4", got)
	}

	// Verify readDB rejects writes to main DB while allowing temp tables in deferred tx.
	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader failed: %v", err)
	}
	if _, err := r.run("INSERT INTO delay_logs (line_id, line_code, timestamp) VALUES ('1', 'L1', 1000)"); err == nil {
		r.close()
		t.Fatal("expected write to main table on mode=ro connection to fail")
	}
	if err := r.setRelinkWindows([]*Obj{
		O("vehicleId", "2670", "lineCode", "L1", "staleFromTs", 1000.0, "staleToTs", 2000.0),
	}); err != nil {
		r.close()
		t.Fatalf("setRelinkWindows on mode=ro connection failed: %v", err)
	}
	if !r.relinkIdxValid || r.relinkIdx == nil || !r.relinkIdx.hasCovering("2670", "L1", 1500.0) {
		r.close()
		t.Fatalf("expected in-memory relinkIdx to cover 2670/L1")
	}
	if err := r.insertExcludedIDs("excluded_visits", []int64{42}); err != nil {
		r.close()
		t.Fatalf("insertExcludedIDs on mode=ro connection failed: %v", err)
	}
	row, err := r.get("SELECT COUNT(*) AS n FROM temp.excluded_visits")
	if err != nil || row == nil || row.Num("n") != 1 {
		r.close()
		t.Fatalf("expected 1 row in temp.excluded_visits, got row=%v err=%v", row, err)
	}
	r.close()

	// Verify clean close of both pools and no reopen.
	h.close()
	if !h.isClosed() {
		t.Fatal("expected isClosed() == true after close()")
	}
	if h.conn != nil || h.db != nil || h.readDB != nil {
		t.Fatalf("expected all handles nil after close()")
	}
	if h.ensureOpen() {
		t.Fatal("ensureOpen() returned true after close()")
	}
}

func TestHistoryDBReadPoolUDFs(t *testing.T) {
	h := seedPoolTestDB(t, 10)

	// Hold 4 distinct reader connections simultaneously so all 4 pooled
	// mode=ro connections are exercised and verified for custom UDFs.
	const n = 4
	readers := make([]*dbReader, n)
	for i := 0; i < n; i++ {
		r, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader %d failed: %v", i, err)
		}
		readers[i] = r
		defer r.close()
	}

	ts, ok := toMadridUtcEpoch(2026, 6, 15, 14) // 2026-06-15 14:00:00 Europe/Madrid
	if !ok {
		t.Fatal("toMadridUtcEpoch(2026, 6, 15, 14) returned ok=false")
	}
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(r *dbReader) {
			defer wg.Done()
			row, err := r.get(
				"SELECT madrid_hour(?) AS hr, madrid_datetime(?) AS dt, is_telemetry_anomaly(?, 5, 'Cotxeres', 'L1') AS dep, is_telemetry_anomaly(?, 5, 'Pl. Tereses', 'L1') AS normal",
				ts, ts, ts, ts,
			)
			if err != nil {
				errs <- err
				return
			}
			if row.Str("hr") != "14" || row.Str("dt") != "2026-06-15 14:00:00" || row.Num("dep") != 1 || row.Num("normal") != 0 {
				errs <- fmt.Errorf("unexpected UDF result: %s", string(toJSON(row)))
			}
		}(readers[i])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestHistoryDBReadPoolConcurrentServiceFilterParity(t *testing.T) {
	h := seedPoolTestDB(t, 200)
	monthStr := getMadridMonthRange(nil).MonthStr

	stripGenTs := func(o *Obj) string {
		c := o.Clone()
		c.Delete("generationTimestamp")
		return string(toJSON(c))
	}

	// Serial baseline for all 4 serviceFilter callers.
	wantJournalism := stripGenTs(h.getJournalismReport(24.0, nil))
	wantMonthly := stripGenTs(h.getMonthlyReport(monthStr, nil))
	wantIncidents := stripGenTs(h.getDelayIncidents(O("hours", 24.0, "lineCode", "all", "minDelay", 5.0)))
	wantLineStats := stripGenTs(h.getLineDelayStats("L1", 24.0, "1"))

	// Run 8 concurrent callers (2x each of the 4 callers, > 4 max open conns)
	// to verify pool contention, temp-table isolation, and exact parity.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	start := make(chan struct{})

	runCheck := func(name, want string, fn func() *Obj) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			got := stripGenTs(fn())
			if got != want {
				errs <- fmt.Errorf("%s concurrent output differed from serial baseline", name)
			}
		}()
	}

	for i := 0; i < 2; i++ {
		runCheck("getJournalismReport", wantJournalism, func() *Obj { return h.getJournalismReport(24.0, nil) })
		runCheck("getMonthlyReport", wantMonthly, func() *Obj { return h.getMonthlyReport(monthStr, nil) })
		runCheck("getDelayIncidents", wantIncidents, func() *Obj {
			return h.getDelayIncidents(O("hours", 24.0, "lineCode", "all", "minDelay", 5.0))
		})
		runCheck("getLineDelayStats", wantLineStats, func() *Obj { return h.getLineDelayStats("L1", 24.0, "1") })
	}

	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestWorkerPingAndWriteResponsiveDuringConcurrentReads(t *testing.T) {
	h := seedPoolTestDB(t, 2500)

	pongCh := make(chan time.Time, 16)
	dbRespCh := make(chan serverMsg, 16)
	k := newWorker(func(m serverMsg) {
		switch m.typ {
		case "PONG":
			pongCh <- time.Now()
		case "DB_RESPONSE":
			dbRespCh <- m
		}
	})
	k.db = h
	k.reports.setDatabase(h)
	k.reports.reportsDir = t.TempDir()
	k.registry.isInitialized = true

	go k.dispatch()
	t.Cleanup(func() {
		k.exit()
	})

	// Launch two concurrent heavy getJournalismReport DB_REQUESTs plus a
	// background pruneOldRecords (via d.w.await) while measuring PING and
	// recordDelayLog latencies.
	k.inbox.push(workerMsg{typ: "DB_REQUEST", requestID: 1, op: "getJournalismReport", args: O("hours", 24.0)})
	k.inbox.push(workerMsg{typ: "DB_REQUEST", requestID: 2, op: "getJournalismReport", args: O("hours", 24.0)})

	// Give the worker goroutines a brief moment to enter SQLite on readDB.
	time.Sleep(5 * time.Millisecond)

	// Measure 3 PING heartbeats while the 2 reports are running.
	const maxResponsiveLatency = 200 * time.Millisecond
	for i := 0; i < 3; i++ {
		t0 := time.Now()
		k.inbox.push(workerMsg{typ: "PING"})
		select {
		case gotAt := <-pongCh:
			lat := gotAt.Sub(t0)
			if lat > maxResponsiveLatency {
				t.Fatalf("PING #%d took %v (> %v) during concurrent getJournalismReport", i+1, lat, maxResponsiveLatency)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("PING #%d timed out", i+1)
		}
	}

	// Measure recordDelayLog while reads are running.
	w0 := time.Now()
	k.db.recordDelayLog(O(
		"vehicleId", "2680",
		"lineId", "1",
		"lineCode", "L1",
		"agency", "Mataró Bus",
		"stopId", "S1",
		"stopName", "Pl. Tereses",
		"delayMins", 2.0,
		"isRealTime", true,
		"timestamp", float64(nowMs()),
	))
	if wlat := time.Since(w0); wlat > maxResponsiveLatency {
		t.Fatalf("recordDelayLog took %v (> %v) during concurrent reads", wlat, maxResponsiveLatency)
	}

	// Verify both DB_REQUESTs succeeded.
	got := map[float64]serverMsg{}
	for len(got) < 2 {
		select {
		case m := <-dbRespCh:
			got[m.requestID] = m
		case <-time.After(15 * time.Second):
			t.Fatalf("timed out waiting for DB_RESPONSEs, got %d/2", len(got))
		}
	}
	for id, m := range got {
		if !m.ok {
			t.Fatalf("DB_REQUEST %v failed: %s", id, m.errMsg)
		}
		rep, _ := m.result.(*Obj)
		if rep == nil || rep.Get("summary") == nil {
			t.Fatalf("DB_REQUEST %v returned invalid report: %v", id, m.result)
		}
		if errStr := rep.Str("error"); strings.Contains(errStr, "failed") {
			t.Fatalf("DB_REQUEST %v returned error in report: %s", id, errStr)
		}
	}

	// Also verify ReportCache.generate releases c.w.mu so PING stays responsive.
	genDone := make(chan error, 1)
	go func() {
		k.w.mu.Lock()
		defer k.w.mu.Unlock()
		_, err := k.reports.generateAndSaveReport(24.0, []any{})
		genDone <- err
	}()
	time.Sleep(5 * time.Millisecond)
	t0 := time.Now()
	k.inbox.push(workerMsg{typ: "PING"})
	select {
	case gotAt := <-pongCh:
		if lat := gotAt.Sub(t0); lat > maxResponsiveLatency {
			t.Fatalf("PING during ReportCache.generate took %v (> %v)", lat, maxResponsiveLatency)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PING during ReportCache.generate timed out")
	}
	if err := <-genDone; err != nil {
		t.Fatalf("ReportCache.generateAndSaveReport failed: %v", err)
	}
}

func BenchmarkConcurrentReadsWithPingAndWrite(b *testing.B) {
	h := seedPoolTestDB(b, 2000)

	b.Run("Before_SerializedUnderWorkerLock", func(b *testing.B) {
		var mu sync.Mutex
		var totalPingNs, totalWriteNs int64
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			done := make(chan struct{})
			started := make(chan struct{})
			go func() {
				defer close(done)
				mu.Lock()
				close(started)
				_ = h.getJournalismReport(24.0, nil)
				mu.Unlock()
			}()
			<-started
			var wg sync.WaitGroup
			wg.Add(2)
			var pingNs, writeNs int64
			go func() {
				defer wg.Done()
				p0 := time.Now()
				mu.Lock()
				mu.Unlock()
				pingNs = time.Since(p0).Nanoseconds()
			}()
			go func() {
				defer wg.Done()
				w0 := time.Now()
				mu.Lock()
				h.recordDelayLog(O("vehicleId", "2681", "lineId", "1", "lineCode", "L1", "stopName", "Pl. Tereses", "delayMins", 1.0, "isRealTime", true, "timestamp", float64(nowMs())))
				mu.Unlock()
				writeNs = time.Since(w0).Nanoseconds()
			}()
			wg.Wait()
			totalPingNs += pingNs
			totalWriteNs += writeNs
			<-done
		}
		b.ReportMetric(float64(totalPingNs)/float64(b.N)/1e6, "ping_ms/op")
		b.ReportMetric(float64(totalWriteNs)/float64(b.N)/1e6, "write_ms/op")
	})

	b.Run("After_ReadPoolOutsideWorkerLock", func(b *testing.B) {
		pongCh := make(chan time.Time, 4)
		dbRespCh := make(chan serverMsg, 4)
		k := newWorker(func(m serverMsg) {
			if m.typ == "PONG" {
				pongCh <- time.Now()
			} else if m.typ == "DB_RESPONSE" {
				dbRespCh <- m
			}
		})
		k.db = h
		k.reports.setDatabase(h)
		k.registry.isInitialized = true
		go k.dispatch()
		defer k.exit()

		var totalPingNs, totalWriteNs int64
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			reqID := float64(i + 1)
			k.inbox.push(workerMsg{typ: "DB_REQUEST", requestID: reqID, op: "getJournalismReport", args: O("hours", 24.0)})
			time.Sleep(time.Millisecond)

			p0 := time.Now()
			k.inbox.push(workerMsg{typ: "PING"})
			gotAt := <-pongCh
			totalPingNs += gotAt.Sub(p0).Nanoseconds()

			w0 := time.Now()
			h.recordDelayLog(O("vehicleId", "2681", "lineId", "1", "lineCode", "L1", "stopName", "Pl. Tereses", "delayMins", 1.0, "isRealTime", true, "timestamp", float64(nowMs())))
			totalWriteNs += time.Since(w0).Nanoseconds()

			<-dbRespCh
		}
		b.ReportMetric(float64(totalPingNs)/float64(b.N)/1e6, "ping_ms/op")
		b.ReportMetric(float64(totalWriteNs)/float64(b.N)/1e6, "write_ms/op")
	})
}

func TestHistoryDBReaderCloseReclaimsTempTablesAndSnaps(t *testing.T) {
	h := newTestHistoryDB(t)
	h.readDB.SetMaxOpenConns(1)

	// 1. Uncached / unregistered generations and ad-hoc temp tables must be dropped on close.
	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	if err := r.insertExcludedIDs("excluded_logs", []int64{1, 2, 3}); err != nil {
		r.close()
		t.Fatalf("insertExcludedIDs(logs): %v", err)
	}
	r.setExcludedGen("logs", 1)
	if err := r.insertExcludedIDs("excluded_visits", []int64{10, 20}); err != nil {
		r.close()
		t.Fatalf("insertExcludedIDs(visits): %v", err)
	}
	r.setExcludedGen("visits", 2)
	if err := r.exec("CREATE TEMP TABLE temp.relink_windows (vehicle_id TEXT, line_code TEXT, stale_from_ts REAL, stale_to_ts REAL)"); err != nil {
		r.close()
		t.Fatalf("create relink_windows: %v", err)
	}

	key := r.rawConnKey()
	h.csvSnapMu.Lock()
	_, hadSnap := h.readerSnaps[key]
	h.csvSnapMu.Unlock()
	if !hadSnap {
		r.close()
		t.Fatal("expected readerSnaps entry before dbReader.close()")
	}

	r.close()

	h.csvSnapMu.Lock()
	_, stillHasSnap := h.readerSnaps[key]
	h.csvSnapMu.Unlock()
	if stillHasSnap {
		t.Fatal("expected uncached readerSnaps entry removed on dbReader.close()")
	}

	// Reacquire the pooled connection and verify no lingering temp table schema or rows.
	r2, err := h.acquireReader()
	if err != nil {
		t.Fatalf("reacquireReader: %v", err)
	}
	rows, err := r2.all(`SELECT name FROM sqlite_temp_master WHERE type = 'table' AND name IN ('excluded_logs', 'excluded_visits', 'relink_windows')`)
	if err != nil {
		r2.close()
		t.Fatalf("query sqlite_temp_master: %v", err)
	}
	if len(rows) != 0 {
		r2.close()
		t.Fatalf("expected all uncached temp tables dropped on dbReader.close(), found %d remaining: %+v", len(rows), rows)
	}

	// 2. Active cached CSV generations must be preserved across dbReader.close(), while
	// temp.relink_windows is still dropped.
	logsGen := h.nextCsvSnapGen()
	visitsGen := h.nextCsvSnapGen()
	cachedSnap := &csvPhantomSnapshot{
		hoursBack: 24,
		createdAt: time.Now(),
		logs:      &csvTableSnapshot{hasIDs: true, excludedIDs: []int64{1, 2}, gen: logsGen},
		visits:    &csvTableSnapshot{hasIDs: true, excludedIDs: []int64{10}, gen: visitsGen},
	}
	h.csvSnapMu.Lock()
	h.csvSnaps = map[float64]*csvPhantomSnapshot{24: cachedSnap}
	h.csvSnapMu.Unlock()

	if err := r2.insertExcludedIDs("excluded_logs", []int64{1, 2}); err != nil {
		r2.close()
		t.Fatalf("insertExcludedIDs(cached logs): %v", err)
	}
	r2.setExcludedGen("logs", logsGen)
	if err := r2.insertExcludedIDs("excluded_visits", []int64{10}); err != nil {
		r2.close()
		t.Fatalf("insertExcludedIDs(cached visits): %v", err)
	}
	r2.setExcludedGen("visits", visitsGen)
	if err := r2.exec("CREATE TEMP TABLE temp.relink_windows (vehicle_id TEXT, line_code TEXT, stale_from_ts REAL, stale_to_ts REAL)"); err != nil {
		r2.close()
		t.Fatalf("create relink_windows: %v", err)
	}
	r2.close()

	r3, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader(r3): %v", err)
	}
	if !r3.hasExcludedGen("logs", logsGen) || !r3.hasExcludedGen("visits", visitsGen) {
		r3.close()
		t.Fatal("expected cached logs and visits generations preserved across dbReader.close()")
	}
	rows, err = r3.all(`SELECT name FROM sqlite_temp_master WHERE type = 'table' AND name IN ('excluded_logs', 'excluded_visits', 'relink_windows') ORDER BY name`)
	if err != nil {
		r3.close()
		t.Fatalf("query sqlite_temp_master(cached): %v", err)
	}
	if len(rows) != 2 || rows[0].Str("name") != "excluded_logs" || rows[1].Str("name") != "excluded_visits" {
		r3.close()
		t.Fatalf("expected excluded_logs & excluded_visits preserved and relink_windows dropped, got %+v", rows)
	}

	// 3. Overwriting temp.excluded_logs via insertExcludedIDs/serviceFilter invalidates logsGen
	// so close drops excluded_logs while preserving cached excluded_visits.
	if err := r3.insertExcludedIDs("excluded_logs", []int64{99}); err != nil {
		r3.close()
		t.Fatalf("overwrite excluded_logs: %v", err)
	}
	r3.close()

	r4, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader(r4): %v", err)
	}
	if r4.hasExcludedGen("logs", logsGen) {
		r4.close()
		t.Fatal("expected overwritten logs generation cleared after close")
	}
	if !r4.hasExcludedGen("visits", visitsGen) {
		r4.close()
		t.Fatal("expected untouched cached visits generation preserved after close")
	}
	rows, err = r4.all(`SELECT name FROM sqlite_temp_master WHERE type = 'table' AND name IN ('excluded_logs', 'excluded_visits', 'relink_windows')`)
	if err != nil {
		r4.close()
		t.Fatalf("query sqlite_temp_master(after overwrite): %v", err)
	}
	if len(rows) != 1 || rows[0].Str("name") != "excluded_visits" {
		r4.close()
		t.Fatalf("expected only temp.excluded_visits remaining, got %+v", rows)
	}

	// 4. Once the cached snapshot expires, even a non-temp reader checkout drops the stale
	// temp.excluded_visits table and cleans up readerSnaps.
	h.csvSnapMu.Lock()
	cachedSnap.createdAt = time.Now().Add(-2 * csvFilterCacheTTL)
	h.csvSnapMu.Unlock()
	r4.close()

	r5, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader(r5): %v", err)
	}
	defer r5.close()
	rows, err = r5.all(`SELECT name FROM sqlite_temp_master WHERE type = 'table' AND name IN ('excluded_logs', 'excluded_visits', 'relink_windows')`)
	if err != nil {
		t.Fatalf("query sqlite_temp_master(after expiry): %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("expected expired temp.excluded_visits dropped on close, found %+v", rows)
	}
	h.csvSnapMu.Lock()
	_, stillHasAfterExpiry := h.readerSnaps[key]
	h.csvSnapMu.Unlock()
	if stillHasAfterExpiry {
		t.Fatal("expected readerSnaps entry removed after cached snapshot expiry")
	}
}

func TestHistoryDBReadPoolIdleExpiry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := openSeededTestHistoryDB(t, filepath.Join(dir, "idle_expiry.db"), 6, 30)
	h.readConnMaxIdle = 40 * time.Millisecond
	h.readDB.SetConnMaxIdleTime(40 * time.Millisecond)

	if got := h.readDB.Stats().MaxOpenConnections; got != 4 {
		t.Fatalf("readDB MaxOpenConnections = %d, want 4", got)
	}

	// Hold 3 concurrent readers, then release all 3; SetMaxIdleConns(1) should cap idle to 1.
	readers := make([]*dbReader, 3)
	for i := range readers {
		r, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader[%d]: %v", i, err)
		}
		if _, err := r.get("SELECT 1 AS ok"); err != nil {
			r.close()
			t.Fatalf("reader[%d] query: %v", i, err)
		}
		readers[i] = r
	}
	for _, r := range readers {
		r.close()
	}
	if idle := h.readDB.Stats().Idle; idle > 1 {
		t.Fatalf("expected at most 1 idle readDB conn after release, got %d", idle)
	}

	// Wait for SetConnMaxIdleTime to close the remaining idle connection automatically.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := h.readDB.Stats()
		if st.OpenConnections == 0 && st.Idle == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st := h.readDB.Stats(); st.OpenConnections != 0 || st.Idle != 0 {
		t.Fatalf("expected idle readDB connections to close after SetConnMaxIdleTime, got open=%d idle=%d", st.OpenConnections, st.Idle)
	}

	// Maintenance routines and subsequent reader queries must remain functional after idle expiry.
	h.pruneOldRecords()
	if !h.checkpointPassive() {
		t.Fatal("expected checkpointPassive to succeed after readDB idle expiry")
	}
	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader after idle expiry: %v", err)
	}
	defer r.close()
	row, err := r.get("SELECT 1 AS ok")
	if err != nil || row == nil || row.Num("ok") != 1 {
		t.Fatalf("query after idle expiry failed: row=%v err=%v", row, err)
	}
}
