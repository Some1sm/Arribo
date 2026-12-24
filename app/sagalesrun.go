package main

// The Sagalés poller's round over its lines, and what it keeps of each
// direction's static data.

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

func (lm *sagalesLineMeta) dirFetchedAt(dirID int) time.Time {
	if at := lm.DirFetchedAt[dirID]; !at.IsZero() {
		return at
	}
	return lm.FetchedAt
}

func (p *sagalesPoller) catalogVersion() uint64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.catalogVer
}

// storeStaticLocked keeps the answer for one direction of a line: the line's
// own fields that came (from holds them) and the direction, nil when it has
// none. catalogVer only moves when something the catalog shows has changed.
// Caller must hold p.mu.Lock().
func (p *sagalesPoller) storeStaticLocked(routeID, dirID int, from sagalesLineMeta, meta *sagalesDirMeta, now time.Time) {
	lm := p.lines[routeID]
	changed := lm == nil
	if lm == nil {
		lm = &sagalesLineMeta{RouteID: routeID, Code: from.Code}
		p.lines[routeID] = lm
	}
	for _, f := range []struct {
		field *string
		value string
	}{{&lm.Code, from.Code}, {&lm.Name, from.Name}, {&lm.Color, from.Color}, {&lm.TextColor, from.TextColor}} {
		if f.value != "" && f.value != *f.field {
			*f.field = f.value
			changed = true
		}
	}
	if meta != nil {
		if old := lm.Dirs[dirID]; old == nil || !sameSagalesDirection(old, meta) {
			changed = true
		}
		lm.Dirs[dirID] = meta
		if meta.ClicCat && !lm.ClicCat {
			lm.ClicCat = true
			changed = true
		}
		for _, s := range meta.Stops {
			p.stopName[s.ID] = s.Name
		}
	}
	// The other direction keeps its own age.
	for d := range lm.DirFetchedAt {
		lm.DirFetchedAt[d] = lm.dirFetchedAt(d)
	}
	lm.DirFetchedAt[dirID], lm.FetchedAt = now, now
	if lm.Code != "" {
		if up := strings.ToUpper(lm.Code); !slices.Contains(p.byCode[up], routeID) {
			p.byCode[up] = append(p.byCode[up], routeID)
			changed = true
		}
	}
	if changed {
		p.catalogVer++
	}
}

// sameSagalesDirection compares all but the alerts, which the catalog does
// not hold.
func sameSagalesDirection(a, b *sagalesDirMeta) bool {
	x, y := *a, *b
	x.Alerts, y.Alerts = nil, nil
	return reflect.DeepEqual(x, y)
}

// sagalesNextGap computes the next inter-request delay for Sagalés, retaining
// jitter during exponential error backoff and honoring Retry-After headers.
func sagalesNextGap(guard *upstreamBackoff, key string, err error) time.Duration {
	if guard == nil {
		guard = upstreamGuard
	}
	if err == nil {
		guard.recordSuccess(key)
		return sagalesMinGap + time.Duration(guard.randFloat()*float64(sagalesJitterMs))*time.Millisecond
	}
	status, ra, hasRA := upstreamErrorMeta(err)
	return guard.recordFailureWithRetryAfter(key, status, ra, hasRA, upstreamBackoffConfig{
		Base: sagalesMinGap * 2,
		Min:  sagalesMinGap,
		Max:  sagalesMaxBackoff,
	})
}

func (p *sagalesPoller) run(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	guard := p.backoffGuard()
	backoffKey := "sagales:" + upstreamHostKey(p.baseURL)
	// Saved once a round, and when the server stops in the middle of one.
	unsaved := false
	save := func() {
		if unsaved {
			recoverRun("Sagalés:saveCache", p.saveCache)
			unsaved = false
		}
	}
	defer save()
	published := p.catalogVersion()
	publish := func() {
		recoverRun("Sagalés:publish", func() {
			published = p.catalogVersion()
			p.publishCatalog()
		})
	}
	for {
		pendingStatic := 0
		lastPublish := time.Time{}
		var cycle int
		func() {
			p.mu.RLock()
			defer p.mu.RUnlock()
			cycle = p.cycles
		}()
		for _, id := range p.lineIDs {
			for d := 0; d < 2; d++ {
				if ctx.Err() != nil {
					return
				}
				var poll, wantStatic bool
				func() {
					p.mu.RLock()
					defer p.mu.RUnlock()
					poll, wantStatic = p.shouldPollDir(id, d, cycle, time.Now())
				}()
				if !poll {
					continue
				}
				var pollErr error
				if recoverRun("Sagalés", func() {
					pollErr = p.pollOne(ctx, id, d, wantStatic)
					if wantStatic {
						unsaved = true
						pendingStatic++
						// Publishing rebuilds the whole catalog and empties
						// railRoutesCache and linesCache: only when a line changed,
						// and during a cold start not for every single one.
						if p.catalogVersion() != published &&
							(lastPublish.IsZero() || pendingStatic >= 15 || time.Since(lastPublish) >= 30*time.Second) {
							publish()
							pendingStatic = 0
							lastPublish = time.Now()
						}
					}
				}) {
					pollErr = errRecoveredPanic
				}
				sourcesHealth.note(ctx, srcSagales, pollErr, time.Now())
				gap := sagalesNextGap(guard, backoffKey, pollErr)
				if !sleepWithContext(ctx, gap) {
					return
				}
			}
		}
		if p.catalogVersion() != published {
			publish()
		}
		save()
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.cycles++
		}()
	}
}

// sagalesPredMaxAge is how long a prediction counts as one. An active direction
// is asked every two minutes or so.
const sagalesPredMaxAge = 10 * time.Minute

// aimedMs is the official time of a prediction.
func (pr sagalesStopPred) aimedMs() int64 {
	if pr.DelaySec == nil {
		return pr.ArriveMs
	}
	return pr.ArriveMs - int64(*pr.DelaySec)*1000
}

// at is the prediction as it can be shown now: one the site has not repeated
// for a while is only the timetable again.
func (pr sagalesStopPred) at(nowMs int64) sagalesStopPred {
	if pr.RealTime && pr.SeenMs > 0 && nowMs-pr.SeenMs > sagalesPredMaxAge.Milliseconds() {
		pr.ArriveMs, pr.DelaySec, pr.RealTime, pr.VehicleID = pr.aimedMs(), nil, false, ""
	}
	return pr
}
