package main

import (
	"context"
	"log"
	"math"
	"time"
)

const (
	workerShutdownCloseSafetyMargin = 50 * time.Millisecond
	workerShutdownRailTTCloseCap    = 500 * time.Millisecond
	workerShutdownDefaultStoreCap   = 500 * time.Millisecond
)

// shutdownPersistence bounds store stops, open-visit and rail-visit flushes,
// timetable close, and HistoryDB close/checkpoint to the remaining shutdown
// deadline window.
func (k *Worker) shutdownPersistence(deadline time.Time) {
	hasDeadline := !deadline.IsZero()
	if !hasDeadline {
		deadline = time.Now().Add(shutdownDeadline)
	}
	remaining := func() time.Duration {
		return max(0, time.Until(deadline))
	}

	// 1. Bounded store stops (stopLiveD, stopBusG).
	storeCap := k.storeStopTimeout
	if storeCap <= 0 {
		storeCap = workerShutdownDefaultStoreCap
	}
	if rem := remaining(); rem > 0 {
		storeBudget := min(storeCap, rem/3)
		if storeBudget > 0 {
			k.stopStoresBounded(storeBudget)
		}
	}

	// 2. Bounded persistence flushes (flushAllVisitsCtx, writeRailVisits),
	// preserving at least half of the remaining window for railTT + HistoryDB close.
	if k.daemon != nil {
		rem := remaining()
		closeReserve := min(1500*time.Millisecond, rem/2)
		flushBudget := max(0, rem-closeReserve)
		if flushBudget > 0 {
			flushCtx, cancel := context.WithTimeout(context.Background(), flushBudget)
			k.daemon.flushAllVisitsCtx(flushCtx)
			k.daemon.writeRailVisitsCtx(flushCtx)
			// The queues that are written every half minute or minute.
			for _, write := range []func(context.Context){
				k.daemon.writeRailCancelsCtx, k.daemon.writeRailPlatformsCtx, k.daemon.writeRailGapsCtx, k.daemon.writeSpeedsCtx,
			} {
				if flushCtx.Err() == nil {
					write(flushCtx)
				}
			}
			cancel()
		} else {
			log.Printf("[Worker] Shutdown visit flush skipped (deadline exhausted); continuing")
		}
		log.Printf("[IngestionDaemon] Ingestion Daemon Stopped.")
	}

	// 3. Bounded rail timetable pool close.
	if k.railTT != nil {
		rem := remaining()
		railBudget := min(workerShutdownRailTTCloseCap, rem/3)
		railCtx, cancel := context.WithTimeout(context.Background(), railBudget)
		k.railTT.closeWithContext(railCtx)
		cancel()
	}

	// 4. Bounded HistoryDB close (h.mu, h.writeMu, WAL TRUNCATE checkpoint)
	// with automatic fallback to forceClose when the deadline expires.
	if k.db != nil {
		closeBudget := remaining()
		if hasDeadline && closeBudget > workerShutdownCloseSafetyMargin {
			closeBudget -= workerShutdownCloseSafetyMargin
		}
		closeCtx, cancel := context.WithTimeout(context.Background(), closeBudget)
		k.db.closeWithContext(closeCtx)
		cancel()
	}
}

func (d *IngestionDaemon) flushAllVisitsCtx(ctx context.Context) {
	if ctx != nil && ctx.Err() != nil {
		return
	}
	var records []*Obj
	for _, k := range d.openVisits.Keys() {
		raw, _ := d.openVisits.Get(k)
		if v, ok := raw.(*openVisit); ok && v != nil {
			if rec := d.buildStopVisitRecord(v); rec != nil {
				records = append(records, rec)
			}
		}
	}
	d.openVisits.Clear()
	records = append(d.retryVisits, records...)
	d.retryVisits = nil
	if len(records) == 0 {
		return
	}
	d.w.await(func() {
		for _, rec := range records {
			if ctx != nil && ctx.Err() != nil {
				log.Printf("[Ingestion] flushAllVisits timed out: %v", ctx.Err())
				return
			}
			if err := d.db.recordStopVisitCtx(ctx, rec); err != nil && isCtxErr(err) {
				log.Printf("[Ingestion] flushAllVisits timed out: %v", err)
				return
			}
		}
	})
}

func (d *IngestionDaemon) writeRailVisitsCtx(ctx context.Context) {
	if ctx != nil && ctx.Err() != nil {
		return
	}
	batch := d.retryRailVisits
	d.retryRailVisits = nil
	for _, p := range gtfsRtPollers {
		for _, v := range p.takeRailVisits() {
			if v.LineCode == "" || v.StopName == "" {
				continue
			}
			batch = append(batch, v)
		}
	}
	if len(batch) == 0 {
		return
	}
	var err error
	d.w.await(func() {
		err = d.db.withTxCtx(ctx, func() error {
			for _, v := range batch {
				if ctx != nil && ctx.Err() != nil {
					return ctx.Err()
				}
				ms := float64(v.ActualUnix * 1000)
				delay := math.Round(float64(v.DelaySec) / 60)
				if err := d.db.recordStopVisitLockedCtx(ctx, O(
					"vehicleId", v.TripID,
					"lineCode", v.LineCode,
					"stopName", v.StopName,
					"firstTs", ms,
					"lastTs", ms,
					"delayMins", delay,
					"sampleCount", 1.0,
					"scheduledTime", madridTime(v.ScheduledUnix*1000).Format("15:04"),
					"actualTime", madridTime(v.ActualUnix*1000).Format("15:04"),
					"timesSource", "gtfsrt",
					"isRealTime", true,
					"measuredDelayMins", delay,
					"source", "live",
					"measuredMethod", "gtfsrt_trip_update",
					"agencyId", v.AgencyID,
					"mode", v.Mode,
				)); err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err != nil {
		log.Printf("[Ingestion] writeRailVisits failed (%d visits): %v", len(batch), err)
		batch = append(batch, d.retryRailVisits...)
		if len(batch) > 2000 {
			dropped := len(batch) - 2000
			log.Printf("[Ingestion] writeRailVisits retry cap exceeded: dropping %d oldest rail visits", dropped)
			batch = batch[dropped:]
		}
		d.retryRailVisits = batch
	}
}

func (k *Worker) operatorReportOp(ctx context.Context, hrs, td float64) (*Obj, error) {
	rep, err := k.db.getOperatorReportCtx(ctx, hrs, gtfsRtFeedStats())
	if err != nil || rep == nil {
		return rep, err
	}
	if td > 0 {
		for _, raw := range rep.Arr("operators") {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			op, ok := raw.(*Obj)
			if !ok || op == nil || op.Str("tier") == "timetable" || op.Get("hasHistory") == false {
				continue
			}
			id := op.Str("id")
			hist, herr := k.db.getRailHistoryCtx(ctx, id, "", td)
			if herr != nil {
				if isCtxErr(herr) {
					return nil, herr
				}
				continue
			}
			if hist != nil {
				hist.Set("name", op.Get("name"))
				hist.Set("shortName", op.Get("shortName"))
				op.Set("trend", hist)
			}
		}
	}
	return rep, nil
}
