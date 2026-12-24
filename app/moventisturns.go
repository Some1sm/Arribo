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

func (p *movPoller) heldBack() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Now().Before(p.throttledUntil)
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

// getInteractive fetches a stop's live predictions for an interactive user
// click without blocking on the background crawler's 11 s movMinGap. It still
// respects site-level throttling (throttledUntil) and spaces interactive
// requests 800 ms apart.
func (p *movPoller) getInteractive(ctx context.Context, path string) ([]byte, error) {
	var wait time.Duration
	throttled, late := false, false
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if time.Now().Before(p.throttledUntil) {
			throttled = true
			return
		}
		wait = time.Until(p.interactiveUntil)
		nextAt := time.Now()
		if wait > 0 {
			nextAt = nextAt.Add(wait)
			if deadline, ok := ctx.Deadline(); ok && nextAt.After(deadline) {
				late = true // nobody will be waiting: the turn is for another
				return
			}
		}
		p.interactiveUntil = nextAt.Add(movInteractiveGap)
	}()
	if throttled {
		return nil, errMovThrottled
	}
	if late {
		return nil, context.DeadlineExceeded
	}
	if wait > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		if p.heldBack() {
			return nil, errMovThrottled
		}
	}
	return p.doGet(ctx, path, false)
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
