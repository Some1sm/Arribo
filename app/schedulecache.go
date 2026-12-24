package main

// The last answers of /api/line/:lineId/schedule.

import (
	"sync"
	"time"
)

const (
	lineScheduleCacheTTL = 10 * time.Minute
	lineScheduleCacheMax = 128
)

type lineScheduleCacheEntry struct {
	at   time.Time
	data *Obj
}

var lineScheduleCache = struct {
	mu      sync.Mutex
	entries map[string]lineScheduleCacheEntry
}{entries: map[string]lineScheduleCacheEntry{}}

func scheduleCacheKey(lineID, stopID string, now time.Time) string {
	return lineID + "\x00" + stopID + "\x00" + now.In(madrid).Format("2006-01-02")
}

func cachedSchedule(key string, now time.Time) (*Obj, bool) {
	lineScheduleCache.mu.Lock()
	defer lineScheduleCache.mu.Unlock()
	e, hit := lineScheduleCache.entries[key]
	return e.data, hit && now.Sub(e.at) <= lineScheduleCacheTTL
}

func keepSchedule(key string, data *Obj, now time.Time) {
	lineScheduleCache.mu.Lock()
	defer lineScheduleCache.mu.Unlock()
	if len(lineScheduleCache.entries) >= lineScheduleCacheMax {
		for k, v := range lineScheduleCache.entries {
			if now.Sub(v.at) > lineScheduleCacheTTL {
				delete(lineScheduleCache.entries, k)
			}
		}
		if len(lineScheduleCache.entries) >= lineScheduleCacheMax {
			lineScheduleCache.entries = map[string]lineScheduleCacheEntry{}
		}
	}
	lineScheduleCache.entries[key] = lineScheduleCacheEntry{at: now, data: data}
}
