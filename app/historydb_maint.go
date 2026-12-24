package main

// Port of src/historyDb.js, maintenance: hourly rollups, retention pruning,
// WAL checkpoints and close.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"arribo/internal/sqlitec"
)

const (
	pruneBatchSize  = 1000
	pruneBatchYield = 5 * time.Millisecond
)

// jsPlus is a + b for numbers or null (null reads as 0, undefined as NaN).
func jsPlus(a, b any) float64 { return jsNumber(a) + jsNumber(b) }

func numOrZeroOr(v any) any {
	// v || 0
	if truthy(v) {
		return v
	}
	return 0.0
}

func (h *HistoryDB) rollbackWriterCleanup() {
	if h.conn == nil {
		return
	}
	rbCtx, cancel := context.WithTimeout(context.Background(), dbReaderCleanupTimeout)
	defer cancel()
	_ = execOn(rbCtx, h.conn, "ROLLBACK")
}

func (h *HistoryDB) rollup(progressTable, maxSQL, batchSQL string, visits bool) (*Obj, error) {
	mctx := h.maintContext()
	if err := mctx.Err(); err != nil {
		return nil, err
	}
	if !tryLockMutexCtx(mctx, &h.writeMu) {
		return nil, mctx.Err()
	}
	defer h.writeMu.Unlock()
	if h.conn == nil {
		return nil, errors.New("database unavailable")
	}
	if err := h.execCtx(mctx, "BEGIN IMMEDIATE"); err != nil {
		return nil, err
	}
	res, err := func() (*Obj, error) {
		progress, err := h.getWriterCtx(mctx, "SELECT last_id FROM "+progressTable+" WHERE singleton = 1")
		if err != nil {
			return nil, err
		}
		lastID := 0.0
		if progress != nil && truthy(progress.Get("last_id")) {
			lastID = jsNumber(progress.Get("last_id"))
		}
		mx, err := h.getWriterCtx(mctx, maxSQL)
		if err != nil {
			return nil, err
		}
		maxID := math.Max(lastID, jsNumber(mx.Get("id")))
		batches, err := h.allWriterCtx(mctx, batchSQL, lastID, maxID)
		if err != nil {
			return nil, err
		}
		table := "hourly_line_stats"
		if visits {
			table = "hourly_line_visit_stats"
		}
		upserted := 0
		for _, b := range batches {
			if err := mctx.Err(); err != nil {
				return nil, err
			}
			previous, err := h.getWriterCtx(mctx, "SELECT * FROM "+table+" WHERE agency_id = ? AND line_code = ? AND date_hour = ?", b.Get("agency_id"), b.Get("line_code"), b.Get("date_hour"))
			if err != nil {
				return nil, err
			}
			countKey, batchCount := "sample_count", "samples"
			if visits {
				countKey, batchCount = "visit_count", "visits"
			}
			if progress == nil && previous != nil && jsNumber(previous.Get(countKey)) > jsNumber(b.Get(batchCount)) {
				continue
			}
			var base *Obj
			if progress != nil {
				base = previous
			}
			bget := func(k string) any {
				if base == nil {
					return Undefined
				}
				return base.Get(k)
			}
			sumBase := 0.0
			if base != nil {
				if ds := base.Get("delay_sum"); !isNullish(ds) {
					sumBase = jsNumber(ds)
				} else {
					sumBase = jsNumber(base.Get("avg_delay_mins")) * jsNumber(base.Get(countKey))
				}
			}
			sum := jsPlus(sumBase, b.Get("delay_sum"))
			maxDelay := b.Get("max_delay")
			minTs := b.Get("timestamp")
			if base != nil {
				maxDelay = math.Max(jsNumber(base.Get("max_delay_mins")), jsNumber(b.Get("max_delay")))
				minTs = math.Min(jsNumber(base.Get("timestamp")), jsNumber(b.Get("timestamp")))
			}
			if !visits {
				samples := jsPlus(numOrZeroOr(bget("sample_count")), b.Get("samples"))
				var agency any = b.Get("agency")
				if base != nil && !isNullish(base.Get("agency")) {
					agency = base.Get("agency")
				}
				var early any
				if base != nil && isNullish(base.Get("early_count")) {
					early = nil
				} else {
					early = jsPlus(numOrZeroOr(bget("early_count")), b.Get("early"))
				}
				if _, err := h.runCtx(mctx, `
        INSERT INTO hourly_line_stats
          (agency_id, line_code, agency, date_hour, sample_count, delay_sum, avg_delay_mins, max_delay_mins, on_time_count, early_count, late_count, timestamp)
        VALUES (?, ?, ?, ?, ?, ?, ROUND(? * 1.0 / ?, 2), ?, ?, ?, ?, ?)
        ON CONFLICT(agency_id, line_code, date_hour) DO UPDATE SET
          agency = excluded.agency, sample_count = excluded.sample_count,
          delay_sum = excluded.delay_sum, avg_delay_mins = excluded.avg_delay_mins,
          max_delay_mins = excluded.max_delay_mins, on_time_count = excluded.on_time_count,
          early_count = excluded.early_count, late_count = excluded.late_count, timestamp = excluded.timestamp
      `, b.Get("agency_id"), b.Get("line_code"), agency, b.Get("date_hour"), samples, sum, sum, samples, maxDelay,
					jsPlus(numOrZeroOr(bget("on_time_count")), b.Get("on_time")),
					early,
					jsPlus(numOrZeroOr(bget("late_count")), b.Get("late")),
					minTs); err != nil {
					return nil, err
				}
				upserted++
			} else {
				vis := jsPlus(numOrZeroOr(bget("visit_count")), b.Get("visits"))
				samples := jsPlus(numOrZeroOr(bget("sample_count")), or(b.Get("samples"), b.Get("visits")))
				if _, err := h.runCtx(mctx, `
        INSERT INTO hourly_line_visit_stats
          (agency_id, line_code, agency, date_hour, visit_count, sample_count, delay_sum, avg_delay_mins, max_delay_mins, on_time_count, early_count, late_count, timestamp)
        VALUES (?, ?, 'Mataró Bus (Avanza)', ?, ?, ?, ?, ROUND(? * 1.0 / ?, 2), ?, ?, ?, ?, ?)
        ON CONFLICT(agency_id, line_code, date_hour) DO UPDATE SET
          agency = excluded.agency, visit_count = excluded.visit_count,
          sample_count = excluded.sample_count, delay_sum = excluded.delay_sum,
          avg_delay_mins = excluded.avg_delay_mins, max_delay_mins = excluded.max_delay_mins,
          on_time_count = excluded.on_time_count, early_count = excluded.early_count,
          late_count = excluded.late_count, timestamp = excluded.timestamp
      `, b.Get("agency_id"), b.Get("line_code"), b.Get("date_hour"), vis, samples, sum, sum, vis, maxDelay,
					jsPlus(numOrZeroOr(bget("on_time_count")), b.Get("on_time")),
					jsPlus(numOrZeroOr(bget("early_count")), b.Get("early")),
					jsPlus(numOrZeroOr(bget("late_count")), b.Get("late")),
					minTs); err != nil {
					return nil, err
				}
				upserted++
			}
		}
		if _, err := h.runCtx(mctx, `
        INSERT INTO `+progressTable+` (singleton, last_id) VALUES (1, ?)
        ON CONFLICT(singleton) DO UPDATE SET last_id = excluded.last_id
      `, maxID); err != nil {
			return nil, err
		}
		if err := h.execCtx(mctx, "COMMIT"); err != nil {
			return nil, err
		}
		return O("bucketsUpdated", float64(upserted), "lastId", maxID), nil
	}()
	if err != nil {
		h.rollbackWriterCleanup()
		return nil, err
	}
	return res, nil
}

func (h *HistoryDB) aggregateHourlyStats() (*Obj, error) {
	if !h.ensureOpen() {
		return nil, errors.New("Hourly rollup database unavailable")
	}
	return h.rollup("hourly_rollup_progress", "SELECT COALESCE(MAX(id), 0) AS id FROM delay_logs", `
        SELECT agency_id, line_code, MIN(agency) AS agency,
          -- Europe/Madrid bucketing via the registered madrid_datetime UDF
          -- ('YYYY-MM-DD HH:MM:SS'), NOT strftime(...,'localtime'). The
          -- host-local variant silently depended on the process TZ, so a
          -- deployment outside Europe/Madrid split Madrid's morning peak
          -- across two buckets and fed the wrong per-line punctuality.
          substr(madrid_datetime(timestamp), 1, 13) || ':00' AS date_hour,
          COUNT(*) AS samples, SUM(delay_mins) AS delay_sum, MAX(delay_mins) AS max_delay,
          SUM(CASE WHEN `+onTimeSQL+` THEN 1 ELSE 0 END) AS on_time,
          SUM(CASE WHEN `+earlySQL+` THEN 1 ELSE 0 END) AS early,
          SUM(CASE WHEN `+lateSQL+` THEN 1 ELSE 0 END) AS late,
          MIN(timestamp) AS timestamp
        FROM delay_logs WHERE id > ? AND id <= ? AND `+validDelaySQL+`
        GROUP BY agency_id, line_code, date_hour
      `, false)
}

func (h *HistoryDB) aggregateHourlyVisitStats() (*Obj, error) {
	if !h.ensureOpen() {
		return nil, errors.New("Hourly visit rollup database unavailable")
	}
	return h.rollup("hourly_visit_rollup_progress", "SELECT COALESCE(MAX(id), 0) AS id FROM stop_visits", `
        SELECT agency_id, line_code,
          substr(madrid_datetime(last_ts), 1, 13) || ':00' AS date_hour,
          COUNT(*) AS visits,
          SUM(sample_count) AS samples,
          SUM(delay_mins) AS delay_sum,
          MAX(delay_mins) AS max_delay,
          SUM(CASE WHEN `+onTimeSQL+` THEN 1 ELSE 0 END) AS on_time,
          SUM(CASE WHEN `+earlySQL+` THEN 1 ELSE 0 END) AS early,
          SUM(CASE WHEN `+lateSQL+` THEN 1 ELSE 0 END) AS late,
          MIN(last_ts) AS timestamp
        FROM stop_visits WHERE id > ? AND id <= ? AND `+validDelaySQL+` AND agency_id = 'mataro'
        GROUP BY agency_id, line_code, date_hour
      `, true)
}

// railStationHourlyRetentionDays is the rolling retention of
// rail_hourly_station_stats: 8 days (192 hours) always covers the 168-hour
// maximum window in hNetwork across DST transitions without unbounded growth.
const railStationHourlyRetentionDays = 8

// pruneBatchSQL deletes one batch of rows older than the cutoff. visits and
// delays are ordered by operator or vehicle first, so their old rows are at
// the start of each one's run: the walk visits every run once.
func pruneBatchSQL(table, tsCol string, batchSize int) string {
	clustered := map[string][2]string{"stop_visits": {"visits", "operator"}, "delay_logs": {"delays", "vehicle"}}
	c, ok := clustered[table]
	if !ok {
		return fmt.Sprintf("DELETE FROM %s WHERE rowid IN (SELECT rowid FROM %s WHERE %s < ? LIMIT %d)", table, table, tsCol, batchSize)
	}
	return strings.NewReplacer("@table", c[0], "@run", c[1], "@ts", tsCol, "@n", strconv.Itoa(batchSize)).Replace(`
          DELETE FROM @table INDEXED BY idx_@table_id WHERE id IN (
            WITH RECURSIVE runs(r) AS (
              SELECT MIN(@run) FROM @table
              UNION ALL
              SELECT (SELECT MIN(@run) FROM @table WHERE @run > r) FROM runs WHERE r IS NOT NULL
            )
            SELECT t.id FROM runs CROSS JOIN @table t
            WHERE t.@run = runs.r AND t.@ts < ? LIMIT @n)`)
}

// pruneTableBatched deletes expired rows from table in bounded batches,
// acquiring and releasing h.writeMu per batch and yielding briefly between
// chunks so concurrent live ingestion writers do not stall.
func (h *HistoryDB) pruneTableBatched(table, tsCol string, cutoff any, batchSize int) (float64, error) {
	if batchSize <= 0 {
		batchSize = pruneBatchSize
	}
	mctx := h.maintContext()
	q := pruneBatchSQL(table, tsCol, batchSize)
	var total float64
	for {
		if h.isClosed() {
			return total, errors.New("database unavailable")
		}
		if err := mctx.Err(); err != nil {
			return total, err
		}
		deleted, err := func() (float64, error) {
			if !tryLockMutexCtx(mctx, &h.writeMu) {
				return 0, mctx.Err()
			}
			defer h.writeMu.Unlock()
			if h.conn == nil {
				return 0, errors.New("database unavailable")
			}
			if err := h.execCtx(mctx, "BEGIN IMMEDIATE"); err != nil {
				return 0, err
			}
			res, txErr := h.runCtx(mctx, q, cutoff)
			if txErr != nil {
				h.rollbackWriterCleanup()
				return 0, txErr
			}
			if err := h.execCtx(mctx, "COMMIT"); err != nil {
				h.rollbackWriterCleanup()
				return 0, err
			}
			return res.changes, nil
		}()
		if err != nil {
			return total, err
		}
		total += deleted
		if deleted < float64(batchSize) {
			return total, nil
		}
		t := time.NewTimer(pruneBatchYield)
		select {
		case <-mctx.Done():
			t.Stop()
			return total, mctx.Err()
		case <-t.C:
		}
	}
}

// pruneVehicles forgets the vehicles no visit or delay sample refers to any
// more. Trains count one per trip, so there are a thousand new ones a day.
func (h *HistoryDB) pruneVehicles() error {
	mctx := h.maintContext()
	r, err := h.acquireReaderCtx(mctx)
	if err != nil {
		return err
	}
	var unused []int64
	var maxID float64
	err = r.withDeferredTx(func() error {
		used := map[int64]struct{}{}
		delayed, err := r.delayVehicles()
		if err != nil {
			return err
		}
		for _, v := range delayed {
			used[v.id] = struct{}{}
		}
		if maxID, err = r.stopVisitsMaxID(); err != nil {
			return err
		}
		if err := r.scan("SELECT vehicle FROM visits", nil, func(w *sqlitec.Row) bool {
			used[w.Int(0)] = struct{}{}
			return true
		}); err != nil {
			return err
		}
		return r.scan("SELECT id FROM vehicles", nil, func(w *sqlitec.Row) bool {
			if _, ok := used[w.Int(0)]; !ok {
				unused = append(unused, w.Int(0))
			}
			return true
		})
	})
	r.close()
	if err != nil {
		return err
	}
	for len(unused) > 0 {
		batch := unused[:min(len(unused), 1000)]
		unused = unused[len(batch):]
		if err := func() error {
			if !tryLockMutexCtx(mctx, &h.writeMu) {
				return mctx.Err()
			}
			defer h.writeMu.Unlock()
			if h.conn == nil {
				return errors.New("database unavailable")
			}
			// One may have been used again since it was read.
			_, err := h.runCtx(mctx, "DELETE FROM vehicles WHERE id IN ("+joinInts(batch)+`)
              AND id NOT IN (SELECT vehicle FROM visits INDEXED BY idx_visits_id WHERE id > ?)
              AND NOT EXISTS (SELECT 1 FROM delays WHERE vehicle = vehicles.id)`, maxID)
			return err
		}(); err != nil {
			return err
		}
	}
	return nil
}

// pruneOldRecords is called without arguments everywhere, so the retention
// is always this.delayRetentionDays.
func (h *HistoryDB) pruneOldRecords() {
	now := retentionTime(time.UnixMilli(nowMs())).UnixMilli()
	daysRetention := h.delayRetentionDays
	if !h.ensureOpen() {
		return
	}
	err := func() error {
		if _, err := h.aggregateHourlyStats(); err != nil {
			return err
		}
		if _, err := h.aggregateHourlyVisitStats(); err != nil {
			return err
		}
		// A failed train fold is logged, not fatal: it must not stop pruning.
		if _, err := h.aggregateRailHistory(); err != nil {
			log.Printf("[HistoryDB] Rail history rollup failed: %s", err.Error())
		}
		snapCut := float64(now) - h.snapshotRetentionHours*3600*1000
		snaps, err := h.pruneTableBatched("vehicle_snapshots", "timestamp", snapCut, pruneBatchSize)
		if err != nil {
			return err
		}
		cutoff := float64(now) - daysRetention*86400*1000
		delays, err := h.pruneTableBatched("delay_logs", "timestamp", cutoff, pruneBatchSize)
		if err != nil {
			return err
		}
		for _, spec := range []struct{ table, col string }{
			{"stop_visits", "last_ts"},
			{"gps_gaps", "lost_ts"},
			{"rail_cancellations", "last_seen"},
			{"rail_platforms", "last_seen"},
			{"rail_trip_last_seen", "last_ts"},
		} {
			if _, err := h.pruneTableBatched(spec.table, spec.col, cutoff, pruneBatchSize); err != nil {
				return err
			}
		}
		stationHourlyCutoff := madridTime(now-railStationHourlyRetentionDays*86400*1000).Format("2006-01-02 15") + ":00"
		if _, err := h.pruneTableBatched("rail_hourly_station_stats", "date_hour", stationHourlyCutoff, pruneBatchSize); err != nil {
			return err
		}
		if today := madridTime(now).Format("2006-01-02"); today != h.vehiclesPrunedOn {
			if err := h.pruneVehicles(); err != nil {
				return err
			}
			speedCutoff := madridTime(now - speedRetentionDays*86400*1000).Format("2006-01-02")
			if _, err := h.pruneTableBatched("speed_sections", "service_date", speedCutoff, pruneBatchSize); err != nil {
				return err
			}
			h.vehiclesPrunedOn = today
		}
		// Bounded vacuum loop: a single pass reclaims at most ~2000 pages,
		// which stalls behind large prune backlogs. Cap iterations so the
		// maintenance pass cannot hang indefinitely.
		mctx := h.maintContext()
		for i := 0; i < 10; i++ {
			if err := mctx.Err(); err != nil {
				return err
			}
			done, err := func() (bool, error) {
				if !tryLockMutexCtx(mctx, &h.writeMu) {
					return true, mctx.Err()
				}
				defer h.writeMu.Unlock()
				if h.conn == nil {
					return true, errors.New("database unavailable")
				}
				before, err := h.getWriterCtx(mctx, "PRAGMA freelist_count")
				if err != nil {
					return true, err
				}
				if !truthy(before.Get("freelist_count")) || jsNumber(before.Get("freelist_count")) <= 0 {
					return true, nil
				}
				if _, err := h.runCtx(mctx, "PRAGMA incremental_vacuum(2000)"); err != nil {
					return true, err
				}
				return false, nil
			}()
			if err != nil {
				return err
			}
			if done {
				break
			}
		}
		if err := func() error {
			if err := mctx.Err(); err != nil {
				return err
			}
			if !tryLockMutexCtx(mctx, &h.writeMu) {
				return mctx.Err()
			}
			defer h.writeMu.Unlock()
			if h.conn == nil {
				return errors.New("database unavailable")
			}
			return h.execCtx(mctx, "PRAGMA optimize; PRAGMA shrink_memory;")
		}(); err != nil {
			return err
		}
		if err := mctx.Err(); err != nil {
			return err
		}
		h.checkpointPassive()
		debug.FreeOSMemory()
		log.Printf("[HistoryDB] Pruned old records (snapshots: %sh, delays: %sd, deleted: %s, hourly stats preserved).",
			numToString(h.snapshotRetentionHours), numToString(daysRetention), numToString(snaps+delays))
		return nil
	}()
	if err != nil {
		log.Printf("[HistoryDB] pruneOldRecords error: %s", err.Error())
	}
}

func (h *HistoryDB) checkpointPassive() bool {
	mctx := h.maintContext()
	if mctx.Err() != nil {
		return false
	}
	if !tryLockMutexCtx(mctx, &h.writeMu) {
		return false
	}
	defer h.writeMu.Unlock()
	return h.checkpointPassiveLocked()
}

func (h *HistoryDB) checkpointPassiveLocked() bool {
	if h.conn == nil {
		return false
	}
	if err := h.execCtx(h.maintContext(), "PRAGMA wal_checkpoint(PASSIVE); PRAGMA shrink_memory;"); err != nil {
		log.Printf("[HistoryDB] checkpointPassive error: %s", err.Error())
		return false
	}
	log.Printf("[HistoryDB] WAL checkpoint (PASSIVE) executed successfully.")
	return true
}

func (h *HistoryDB) checkpointTruncateLocked() bool {
	return h.checkpointTruncateLockedCtx(context.Background())
}

func (h *HistoryDB) checkpointTruncateLockedCtx(ctx context.Context) bool {
	if h.conn == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		log.Printf("[HistoryDB] checkpointTruncate skipped: %s", ctx.Err().Error())
		return false
	}
	if err := h.execCtx(ctx, "PRAGMA wal_checkpoint(TRUNCATE); PRAGMA shrink_memory;"); err != nil {
		log.Printf("[HistoryDB] checkpointTruncate error: %s", err.Error())
		return false
	}
	log.Printf("[HistoryDB] WAL checkpoint (TRUNCATE) executed successfully.")
	return true
}

func (h *HistoryDB) closeDBLocked() {
	h.closeDBLockedCtx(context.Background())
}

func (h *HistoryDB) closeDBLockedCtx(ctx context.Context) bool {
	h.clearCsvSnaps()

	h.handleMu.Lock()
	rdb := h.readDB
	h.readDB = nil
	hasConn := h.conn != nil
	hasDB := h.db != nil
	h.handleMu.Unlock()

	if rdb != nil {
		if err := rdb.Close(); err != nil {
			log.Printf("[HistoryDB] close readDB error: %s", err.Error())
		}
	}
	if !hasConn && !hasDB {
		return true
	}
	checkpointOK := true
	if hasConn && hasDB {
		checkpointOK = h.checkpointTruncateLockedCtx(ctx)
	}

	h.handleMu.Lock()
	conn, wdb := h.conn, h.db
	h.conn, h.db = nil, nil
	h.handleMu.Unlock()

	if conn != nil {
		if err := conn.Close(); err != nil && !errors.Is(err, sql.ErrConnDone) {
			log.Printf("[HistoryDB] close error: %s", err.Error())
		}
	}
	if wdb != nil {
		if err := wdb.Close(); err != nil {
			log.Printf("[HistoryDB] close error: %s", err.Error())
		}
	}
	return checkpointOK
}
