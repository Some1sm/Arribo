package main

// Whose turn it is to ask Moventis: the pollers share one slow queue, visitors
// a faster one, and both stop while the site asks for quiet.

import (
	"context"
	"math/rand/v2"
	"time"
)

// get fetches one API path, spacing requests and honouring the backoff.
// Each scheduled slot carries a small random jitter (movGapJitterMs) so the
// request pattern is not a metronome; it never falls below the crawl delay.
func (p *movPoller) get(ctx context.Context, path string) ([]byte, error) {
	wait, err := p.takeTurn(ctx)
	if err != nil {
		return nil, err
	}
	if wait > 0 && !sleepWithContext(ctx, wait) {
		return nil, ctx.Err()
	}
	if p.heldBack() {
		return nil, errMovThrottled // the site asked for quiet while this one waited
	}
	return p.doGet(ctx, path, true)
}

// heldBack is whether the site asked for quiet. Who is held back has no answer,
// and the pages have to know (silentsource.go).
func (p *movPoller) heldBack() bool {
	p.mu.Lock()
	held := time.Now().Before(p.throttledUntil)
	p.mu.Unlock()
	if held {
		sourcesHealth.note(context.Background(), srcMoventis, errMovThrottled, time.Now())
	}
	return held
}

// effectiveGapLocked returns the polite gap for the next slot: the adaptive
// floor plus a random 0-movGapJitterMs jitter. Callers hold p.mu.
func (p *movPoller) effectiveGapLocked() time.Duration {
	gap := p.minGap
	if gap <= 0 {
		gap = movMinGap
	}
	if movGapJitterMaxMs > 0 {
		gap += time.Duration(rand.IntN(movGapJitterMaxMs)) * time.Millisecond
	}
	return gap
}

// clickFailed counts a visitor's request that failed; the poller's turn stays.
func (p *movPoller) clickFailed(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats.Errors++
	p.stats.LastError = movErrText(err)
}

// answeredAt dates an answer that a poller asked for at now: the wait for its
// turn may have been minutes. A visitor's is dated as the page that shows it.
func answeredAt(now, started time.Time, visitor bool) time.Time {
	if visitor {
		return now
	}
	return now.Add(time.Since(started))
}
