package main

import (
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// What is older than some days is deleted, and "older" goes by the clock. A
// machine that starts with its clock a year ahead would have nothing left. So
// when the history was last written long before now, the time to delete by stays
// at that moment for a day: either the server really was off, and a day more of
// old data does no harm, or the clock is wrong and somebody has time to see it.

const (
	retentionGap  = 48 * time.Hour
	retentionHold = 24 * time.Hour
)

type heldRetention struct{ at, until time.Time }

var (
	retentionOnce sync.Once // a process: the worker may start again
	retentionHeld atomic.Pointer[heldRetention]
)

// watchRetention looks at when the history was last written, before it is opened.
func watchRetention(dbPath string, now time.Time) {
	var last time.Time
	for _, p := range []string{dbPath, dbPath + "-wal"} {
		if i, err := os.Stat(p); err == nil && i.Size() > 0 && i.ModTime().After(last) {
			last = i.ModTime()
		}
	}
	if last.IsZero() || now.Sub(last) < retentionGap {
		return
	}
	retentionHeld.Store(&heldRetention{at: last, until: now.Add(retentionHold)})
	log.Printf("[HistoryDB] The history was last written on %s. Until %s old data is deleted as if it were still that day. Is the clock right?",
		last.In(madrid).Format("2006-01-02 15:04"), now.Add(retentionHold).In(madrid).Format("2006-01-02 15:04"))
}

// retentionTime is the moment that ages are counted to when old data is deleted.
func retentionTime(now time.Time) time.Time {
	if h := retentionHeld.Load(); h != nil && now.Before(h.until) && now.After(h.at) {
		return h.at
	}
	return now
}
