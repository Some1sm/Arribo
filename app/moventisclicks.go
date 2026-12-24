package main

import (
	"context"
	"errors"
	"time"
)

// getInteractive fetches a stop's live predictions for an interactive user
// click without blocking on the background crawler's 11 s movMinGap. It still
// respects site-level throttling (throttledUntil) and spaces interactive
// requests 800 ms apart. While they fail it asks less and less, up to once a
// minute, however many stops are opened.
func (p *movPoller) getInteractive(ctx context.Context, path string) ([]byte, error) {
	var wait time.Duration
	throttled, down, late := false, false, false
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if time.Now().Before(p.throttledUntil) {
			throttled = true
			return
		}
		if down = time.Now().Before(p.clicksDown); down {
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
	if down {
		return nil, errNoAnswer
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
	body, err := p.doGet(ctx, path, false)
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		return nil, err // the visitor left
	}
	if err != nil {
		sourcesHealth.note(ctx, srcMoventis, err, time.Now())
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		p.clickFails, p.clicksDown = 0, time.Time{}
	} else if now := time.Now(); !now.Before(p.clicksDown) {
		p.clickFails++
		p.clicksDown = now.Add(min(movClickWait<<min(p.clickFails, 6), movBackoffMin))
	}
	return body, err
}
