package main

import (
	"context"
	"errors"
	"sort"
	"time"
)

// The Moventis pollers (Mataró and Maresme, Lleida, the NAP networks, alerts)
// share one queue: one request every 11 s, up to 30 s while the site holds us
// back. Someone always has the next turn, so a poller waits a few of them.

// movHubWait is how long a background poller waits for its turn. At 20 s it
// never got one while the gap was grown, and Lleida lost its buses for hours.
const movHubWait = 3 * time.Minute

// errMovNoTurn: the turn would come after the caller stops waiting.
var errMovNoTurn = errors.New("no turn in time")

// takeTurn reserves the next free moment and says how long until then. A turn
// that comes too late for the caller is left for someone else.
func (p *movPoller) takeTurn(ctx context.Context) (time.Duration, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	at := now
	if p.until.After(at) {
		at = p.until
	}
	if deadline, ok := ctx.Deadline(); ok && at.After(deadline) {
		return 0, errMovNoTurn
	}
	p.until = at.Add(p.effectiveGapLocked())
	return at.Sub(now), nil
}

// movTripRows returns the rows of one destination. They are a list, but become
// an object ("0", "1", … "00141") as soon as the site mixes in a timetable row.
func movTripRows(raw any) []any {
	switch v := raw.(type) {
	case []any:
		return v
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]any, 0, len(v))
		for _, k := range keys {
			out = append(out, v[k])
		}
		return out
	}
	return nil
}
