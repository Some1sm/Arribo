package main

// A stop of Moventis asked because a visitor opened it.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const movOnDemandTTL = 30 * time.Second

type movOnDemandEntry struct {
	etas []movStopETA
	at   time.Time
}

var (
	movOnDemandMu    sync.Mutex
	movOnDemandCache = map[int]movOnDemandEntry{}
)

// movFetchStopLive fetches /api/json/GetTiemposParada on-demand for a clicked
// stop with a 30 s TTL cache so unsampled stops (e.g. Montgat Nord) show live
// Moventis predictions and scheduled departures instead of "not_sampled".
func cloneMovStopETAs(src []movStopETA) []movStopETA {
	if len(src) == 0 {
		return nil
	}
	out := make([]movStopETA, len(src))
	for i, e := range src {
		e.EtaSec = append([]float64(nil), e.EtaSec...)
		e.Sched = append([]string(nil), e.Sched...)
		if len(e.Accessible) > 0 {
			acc := make([]*bool, len(e.Accessible))
			for j, b := range e.Accessible {
				if b != nil {
					v := *b
					acc[j] = &v
				}
			}
			e.Accessible = acc
		}
		out[i] = e
	}
	return out
}

func movFetchStopLive(ctx context.Context, p *movPoller, s *movStatic, lineID, stopID int, now time.Time) ([]movStopETA, time.Time, bool) {
	if p == nil || ctx == nil {
		return nil, time.Time{}, false
	}
	// GetTiemposParada returns ETAs for all lines serving this stop, so key
	// the cache by stopID alone.
	key := stopID
	checkNow := time.Now()
	movOnDemandMu.Lock()
	if ent, ok := movOnDemandCache[key]; ok && checkNow.Sub(ent.at) < movOnDemandTTL {
		etas := cloneMovStopETAs(ent.etas)
		at := ent.at
		movOnDemandMu.Unlock()
		return etas, at, true
	}
	movOnDemandMu.Unlock()
	if cachedOnly(ctx) || p.isSample() {
		return nil, time.Time{}, false
	}

	body, err := p.getInteractive(ctx, fmt.Sprintf("/api/json/GetTiemposParada/ca/%d/%d/0", stopID, lineID))
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, errNoAnswer) {
			p.clickFailed(err)
		}
		return nil, time.Time{}, false
	}
	etas, err := parseMovStopTimes(body)
	if err != nil {
		if err == errMovThrottled {
			p.throttled()
		} else {
			sourcesHealth.note(ctx, srcMoventis, err, time.Now())
			p.clickFailed(err)
		}
		return nil, time.Time{}, false
	}
	p.ok()
	fetchedAt := time.Now()
	cachedETAs := cloneMovStopETAs(etas)
	movOnDemandMu.Lock()
	if len(movOnDemandCache) > 256 {
		for k, v := range movOnDemandCache {
			if fetchedAt.Sub(v.at) >= movOnDemandTTL {
				delete(movOnDemandCache, k)
			}
		}
		if len(movOnDemandCache) > 256 {
			var oldestKey int
			var oldestAt time.Time
			hasOldest := false
			for k, v := range movOnDemandCache {
				if !hasOldest || v.at.Before(oldestAt) {
					oldestKey, oldestAt, hasOldest = k, v.at, true
				}
			}
			if hasOldest {
				delete(movOnDemandCache, oldestKey)
			}
		}
	}
	movOnDemandCache[key] = movOnDemandEntry{etas: cachedETAs, at: fetchedAt}
	movOnDemandMu.Unlock()
	if s != nil {
		p.record(s, stopID, etas, fetchedAt)
	}
	return cloneMovStopETAs(cachedETAs), fetchedAt, true
}
