package main

// Asking Girona's web app about one stop after another.

import (
	"context"
	"log"
	"os"
	"sync/atomic"
	"time"
)

type gironaFleetSnap = estimatedFleet

var gironaFleetLive atomic.Pointer[gironaFleetSnap]

type gironaPollTarget struct {
	agencyID string
	op       *rtCatalogOp
	code     string
}

// gironaInterleavePollTargets alternates TMG and TEISA poll targets so neither
// agency monopolizes consecutive poller slots.
func gironaInterleavePollTargets(tmg, teisa []gironaPollTarget) []gironaPollTarget {
	out := make([]gironaPollTarget, 0, len(tmg)+len(teisa))
	maxLen := len(tmg)
	if len(teisa) > maxLen {
		maxLen = len(teisa)
	}
	for i := 0; i < maxLen; i++ {
		if i < len(tmg) {
			out = append(out, tmg[i])
		}
		if i < len(teisa) {
			out = append(out, teisa[i])
		}
	}
	return out
}

// gironaPollerBackoff tracks consecutive empty-poll streaks and cooldown
// deadlines independently per agency so empty TEISA polls never throttle TMG.
type gironaPollerBackoff struct {
	errStreak  map[string]int
	nextDue    map[string]time.Time
	lastErrLog map[string]time.Time
}

func newGironaPollerBackoff() *gironaPollerBackoff {
	return &gironaPollerBackoff{
		errStreak:  map[string]int{},
		nextDue:    map[string]time.Time{},
		lastErrLog: map[string]time.Time{},
	}
}

func (b *gironaPollerBackoff) recordResult(agencyID, key string, busCount int, now time.Time) {
	if busCount > 0 {
		b.errStreak[agencyID] = 0
		delete(b.nextDue, agencyID)
		return
	}
	b.errStreak[agencyID]++
	streak := b.errStreak[agencyID]
	if streak >= 5 {
		if now.Sub(b.lastErrLog[agencyID]) >= 2*time.Minute {
			b.lastErrLog[agencyID] = now
			log.Printf("[Girona] %d consecutive empty line polls for %s (latest: %s)", streak, agencyID, key)
		}
		shift := streak - 4
		if shift > 3 {
			shift = 3
		}
		b.nextDue[agencyID] = now.Add(gironaPollStep * time.Duration(1<<shift))
	}
}

func (b *gironaPollerBackoff) agencyReady(agencyID string, now time.Time) bool {
	due, ok := b.nextDue[agencyID]
	return !ok || !now.Before(due)
}

// pickNext selects the next eligible target starting at *cursor, skipping
// agencies currently in backoff. If all targets' agencies are in backoff,
// ok is false and wait returns the delay until the earliest agency is ready.
func (b *gironaPollerBackoff) pickNext(targets []gironaPollTarget, cursor *int, now time.Time) (target gironaPollTarget, ok bool, wait time.Duration) {
	n := len(targets)
	if n == 0 {
		return gironaPollTarget{}, false, gironaPollStep
	}
	for tries := 0; tries < n; tries++ {
		t := targets[*cursor%n]
		*cursor++
		if b.agencyReady(t.agencyID, now) {
			return t, true, gironaPollStep
		}
	}
	// All agencies are in backoff; wait until the earliest nextDue.
	var earliest time.Time
	for _, t := range targets {
		if due, has := b.nextDue[t.agencyID]; has {
			if earliest.IsZero() || due.Before(earliest) {
				earliest = due
			}
		}
	}
	if earliest.IsZero() || !earliest.After(now) {
		return gironaPollTarget{}, false, gironaPollStep
	}
	w := earliest.Sub(now)
	if w < gironaPollStep {
		w = gironaPollStep
	}
	if maxWait := gironaPollStep * 8; w > maxWait {
		w = maxWait
	}
	return gironaPollTarget{}, false, w
}

func startGironaPoller() (stop func()) {
	if os.Getenv("ARRIBO_GIRONA") != "1" {
		return func() {}
	}
	// Load any cached app_index.php catalog from disk immediately so handlers
	// have valid stop codes and direction mappings on startup.
	loadGironaCatalogFromDisk()

	// Daily app_index.php catalog sync (13 requests per 24 h with polite spacing).
	first := time.Duration(0)
	if !gironaCatalogNeedsSync(time.Now()) {
		first = gironaCatalogRefresh
	}
	stopCatalog := runPoller("Girona:catalogSync", first, func(ctx context.Context) time.Duration {
		recoverRun("Girona:catalogSync", func() {
			if n := syncGironaAppBusCatalog(ctx, time.Now()); n > 0 {
				log.Printf("[Girona] refreshed appbus stop catalog (%d/%d lines)", n, len(gironaAppBusAllLines))
			}
		})
		return gironaCatalogRefresh
	}, func() {})

	// Short initial delay so GTFS catalog finishes loading first.
	p := &gironaFleetPoller{byLine: map[string]gironaLineCacheEntry{}, backoff: newGironaPollerBackoff()}
	stopLines := runPoller("Girona", 8*time.Second, p.step, func() {})
	log.Printf("[Girona] background bus estimator started (ARRIBO_GIRONA=1)")
	return func() {
		stopLines()
		stopCatalog()
		gironaFleetLive.Store(nil)
	}
}

// gironaFleetPoller asks about one line after another and publishes the buses of all.
type gironaFleetPoller struct {
	byLine  map[string]gironaLineCacheEntry
	idx     int
	backoff *gironaPollerBackoff
}

func (p *gironaFleetPoller) step(ctx context.Context) time.Duration {
	wait := gironaPollStep
	var activeAgency, activeKey string
	if recoverRun("Girona", func() {
		var tmgTargets, teisaTargets []gironaPollTarget
		for _, a := range []struct {
			id string
			to *[]gironaPollTarget
		}{{gironaAgencyID, &tmgTargets}, {gironaTeisaAgency(), &teisaTargets}} {
			if op := catalogOp(a.id); op != nil {
				for _, line := range op.Lines {
					if isGironaAppBusLine(a.id, line.Code) {
						*a.to = append(*a.to, gironaPollTarget{agencyID: a.id, op: op, code: line.Code})
					}
				}
			}
		}
		targets := gironaInterleavePollTargets(tmgTargets, teisaTargets)
		if len(targets) == 0 {
			return
		}
		t, ok, nextWait := p.backoff.pickNext(targets, &p.idx, time.Now())
		wait = nextWait
		if !ok {
			return
		}
		activeAgency, activeKey = t.agencyID, t.agencyID+":"+t.code
		pctx, pcancel := context.WithTimeout(ctx, 15*time.Second)
		defer pcancel()
		recs := gironaBusLineBusRecords(pctx, t.agencyID, t.op, t.code, "both", time.Now())
		now := time.Now()
		p.byLine[activeKey] = gironaLineCacheEntry{at: now, buses: recs}
		p.publish(now)
		p.backoff.recordResult(activeAgency, activeKey, len(recs), now)
	}) && activeAgency != "" {
		p.backoff.recordResult(activeAgency, activeKey, 0, time.Now())
	}
	return wait
}

func (p *gironaFleetPoller) publish(now time.Time) {
	var out []estimatedBusRecord
	for k, v := range p.byLine {
		if now.Sub(v.at) > gironaLineMaxAge {
			delete(p.byLine, k)
			continue
		}
		out = append(out, v.buses...)
	}
	gironaFleetLive.Store(&gironaFleetSnap{at: now, vehicles: out})
}

// gironaAllVehicles returns the latest estimated TMG Girona city buses for
// /api/moventis?bbox=... on the homepage network map.
func gironaAllVehicles(now time.Time, box *trainBox) []any {
	return materializeEstimatedBusRecords(gironaFleetLive.Load().since(now.Add(-gironaLineMaxAge)), now, box)
}

// gironaVehicleCounts counts active TMG Girona buses directly from the atomic
// snapshot without allocating an intermediate []any slice.
func gironaVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	return countEstimatedBusRecords(gironaFleetLive.Load().since(now.Add(-gironaLineMaxAge)), now, box)
}
