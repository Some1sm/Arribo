package main

import (
	"context"
	"log"
	"sync/atomic"
)

// What becomes of the history when the disk is full or the database fails: a
// count for /api/health, and another try for the visits of Mataró's buses,
// which nobody can observe again.

// historyWrites is embedded in HistoryDB.
type historyWrites struct {
	failedWrites      atomic.Int64
	lastFailedWriteMs atomic.Int64
	lastGoodWriteMs   atomic.Int64
}

func (w *historyWrites) status() *Obj {
	at := func(v *atomic.Int64) any {
		if ms := v.Load(); ms > 0 {
			return float64(ms)
		}
		return nil
	}
	return O("failed", float64(w.failedWrites.Load()), "lastFailedAt", at(&w.lastFailedWriteMs), "lastGoodAt", at(&w.lastGoodWriteMs))
}

func (k *Worker) historyWriteStatus() any {
	if k.db == nil {
		return nil
	}
	return k.db.historyWrites.status()
}

const (
	maxRetryVisits     = 5000          // visits waiting for a database that takes them
	maxRetryVisitAgeMs = 24 * 3600_000 // one refused for this long never will be
)

// saveVisits writes visits, and keeps those the database did not take. Must be
// called with the worker's lock held.
func (d *IngestionDaemon) saveVisits(records []*Obj) {
	if len(records) == 0 {
		return
	}
	var failed []*Obj
	d.w.await(func() {
		for _, rec := range records {
			if err := d.db.recordStopVisitCtx(context.Background(), rec); err != nil {
				failed = append(failed, rec)
			} else {
				d.db.lastGoodWriteMs.Store(nowMs())
			}
		}
	})
	d.retryVisits = append(d.retryVisits, failed...)
	if over := len(d.retryVisits) - maxRetryVisits; over > 0 {
		log.Printf("[Ingestion] %d visits lost: the history has not taken any for a while", over)
		d.retryVisits = append([]*Obj(nil), d.retryVisits[over:]...)
	}
}

// takeRetryVisits hands over the visits to try again.
func (d *IngestionDaemon) takeRetryVisits(now float64) []*Obj {
	var out []*Obj
	for _, rec := range d.retryVisits {
		if now-jsNumber(rec.Get("lastTs")) < maxRetryVisitAgeMs {
			out = append(out, rec)
		}
	}
	d.retryVisits = nil
	return out
}

func (h *HistoryDB) logWriteErr(op string, err error) {
	if err == nil {
		return
	}
	now := nowMs()
	h.failedWrites.Add(1)
	h.lastFailedWriteMs.Store(now)
	prev := h.lastWriteErrMs.Load()
	if now-prev < 30000 {
		return
	}
	if !h.lastWriteErrMs.CompareAndSwap(prev, now) {
		return
	}
	log.Printf("[HistoryDB] %s failed: %v", op, err)
}
