package main

// What a request may ask of others: only lines that exist reach Avanza and the
// history, and each client has a share of the address search.

import (
	"context"
	"sync"
	"time"
)

// onlyMataroLine answers 404 for a line that is not Mataró's before anything
// is asked about it. A request that names no line passes.
func (s *Server) onlyMataroLine(next func(*xreq, *xres) error) func(*xreq, *xres) error {
	return func(q *xreq, res *xres) error {
		for _, v := range []any{q.params.Get("lineId"), qv(q, "lineId")} {
			if truthy(v) && !mataroAgency.hasLine(s.w.tracker.normalizeLineId(v)) {
				res.status = 404
				res.json(O("success", false, "error", "Unknown line"))
				return nil
			}
		}
		return next(q, res)
	}
}

// railOr answers for the lines of other operators, and leaves the rest to next.
func (s *Server) railOr(kind string, next func(*xreq, *xres) error) func(*xreq, *xres) error {
	return func(q *xreq, res *xres) error {
		if s.hRailLine(q, res, kind) {
			return nil
		}
		return next(q, res)
	}
}

// requestKind is what a request costs beyond being one request.
type requestKind int

const (
	kindAnalytics requestKind = iota
	kindGeocode
)

// spend counts a costly question that its path does not tell: a tool of /mcp,
// an address typed in the planner. It returns 0, or the Retry-After seconds.
func (l *apiLimiter) spend(kind requestKind, key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := float64(nowMs())
	st := l.clients[key]
	if st == nil || st.until <= now {
		return 0 // allow made its entry a moment ago; its minute has just ended
	}
	used, limit := &st.analytics, l.analyticsLimit
	if kind == kindGeocode {
		used, limit = &st.geocode, l.geocodeLimit
	}
	if *used >= limit {
		return retryAfter(st.until, now)
	}
	*used++
	return 0
}

type addressShareKey struct{}

// withAddressShare is the request's context, in which its address searches
// count once to the client's share. A client without any left gets what is
// known here, not an error.
func (s *Server) withAddressShare(q *xreq) context.Context {
	ctx := reqContext(q)
	if s.limiter == nil || q == nil || ctx.Value(addressShareKey{}) != nil {
		return ctx
	}
	key := clientKey(q.ip)
	var once sync.Once
	left := true
	return context.WithValue(ctx, addressShareKey{}, func() bool {
		once.Do(func() { left = s.limiter.spend(kindGeocode, key) == 0 })
		return left
	})
}

// mayAskAddress says whether the geocoders may be asked under ctx.
func mayAskAddress(ctx context.Context) bool {
	share, ok := ctx.Value(addressShareKey{}).(func() bool)
	return !ok || share()
}

// pace spaces the requests to a free public service, after a few at once.
type pace struct {
	mu   sync.Mutex
	next time.Time
}

// wait takes the next turn; false when it would come later than most.
func (p *pace) wait(gap, most time.Duration) bool {
	const atOnce = 4
	p.mu.Lock()
	now := time.Now()
	at := p.next
	if idle := now.Add(-(atOnce - 1) * gap); at.Before(idle) {
		at = idle
	}
	if at.Sub(now) > most {
		p.mu.Unlock()
		return false
	}
	p.next = at.Add(gap)
	p.mu.Unlock()
	time.Sleep(at.Sub(now))
	return true
}

// dailyShare is how many of a scarce day's questions one client may use.
type dailyShare struct {
	mu   sync.Mutex
	day  string
	used map[string]int
}

const dailyShareClients = 10000

func (d *dailyShare) take(key string, limit int, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if day := now.UTC().Format(time.DateOnly); day != d.day || d.used == nil {
		d.day, d.used = day, map[string]int{}
	}
	if d.used[key] >= limit || (d.used[key] == 0 && len(d.used) >= dailyShareClients) {
		return false
	}
	d.used[key]++
	return true
}
