package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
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

type heldRetention struct{ At, Until time.Time }

var retentionHeld atomic.Pointer[heldRetention]

// A server that starts again within the day has just written its history, with
// the clock it has: what was seen before is kept in a file next to it.
func heldRetentionPath(dbPath string) string { return dbPath + ".clock" }

// watchRetention looks at when the history was last written, before it is opened.
func watchRetention(dbPath string, now time.Time) {
	path := heldRetentionPath(dbPath)
	if b, err := os.ReadFile(path); err == nil {
		var h heldRetention
		if json.Unmarshal(b, &h) == nil && now.Sub(h.At) >= retentionGap && now.Before(h.Until) {
			retentionHeld.Store(&h)
			return
		}
		_ = os.Remove(path) // the day is over, or the clock is right again
	}
	var last time.Time
	for _, p := range []string{dbPath, dbPath + "-wal"} {
		if i, err := os.Stat(p); err == nil && i.Size() > 0 && i.ModTime().After(last) {
			last = i.ModTime()
		}
	}
	if last.IsZero() || now.Sub(last) < retentionGap {
		return
	}
	h := &heldRetention{At: last, Until: now.Add(retentionHold)}
	retentionHeld.Store(h)
	if stage, err := writeJSONAtomic(path, h); err != nil {
		log.Printf("[HistoryDB] %s %s: %s", stage, filepath.Base(path), nodeErrMessage(err))
	}
	log.Printf("[HistoryDB] The history was last written on %s. Until %s old data is deleted as if it were still that day. Is the clock right?",
		last.In(madrid).Format("2006-01-02 15:04"), now.Add(retentionHold).In(madrid).Format("2006-01-02 15:04"))
}

// retentionTime is the moment that ages are counted to when old data is deleted.
func retentionTime(now time.Time) time.Time {
	if h := retentionHeld.Load(); h != nil && now.Before(h.Until) && now.After(h.At) {
		return h.At
	}
	return now
}
