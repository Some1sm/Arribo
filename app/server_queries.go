package main

// Questions to the history: several visitors asking the same wait for one
// answer.

import (
	"context"
	"time"
)

type singleflight struct {
	done    chan struct{}
	val     any
	err     error
	waiters int
	cancel  context.CancelFunc
}

type csvFlightKey struct {
	which string
	hours float64
	page  float64
	raw   bool
}

const (
	gtfsHealthCacheTTL     = 60 * time.Second
	gtfsHealthQueryTimeout = 2 * time.Second
)

type gtfsHealthCacheEntry struct {
	feeds     []any
	fetchedAt time.Time
	madridDay string
}

// getGtfsFeedHealth returns the GTFS feed horizon summary via the worker bridge,
// caching results for 60s (and rolling over on Europe/Madrid midnight) with
// singleflight deduplication and graceful degradation on worker errors.
// Must be called while holding s.w.mu.
func (s *Server) getGtfsFeedHealth(ctx context.Context, now time.Time) []any {
	day := now.In(madrid).Format("20060102")
	if c := s.gtfsHealthCache; c != nil && c.madridDay == day {
		if age := now.Sub(c.fetchedAt); age >= 0 && age < gtfsHealthCacheTTL {
			return c.feeds
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	qctx, cancel := context.WithTimeout(ctx, gtfsHealthQueryTimeout)
	defer cancel()
	raw, err := s.singleflightQuery(
		qctx,
		"gtfsFeedHealth:"+day,
		"getGtfsFeedHealth",
		O("nowMs", float64(now.UnixMilli())),
		float64(gtfsHealthQueryTimeout/time.Millisecond),
	)
	if err == nil {
		if feeds, ok := raw.([]any); ok {
			if feeds == nil {
				feeds = []any{}
			}
			s.gtfsHealthCache = &gtfsHealthCacheEntry{
				feeds:     feeds,
				fetchedAt: now,
				madridDay: day,
			}
			return feeds
		}
	}
	if s.gtfsHealthCache != nil && s.gtfsHealthCache.feeds != nil {
		return s.gtfsHealthCache.feeds
	}
	return []any{}
}

func reqContext(q *xreq) context.Context {
	if q != nil && q.r != nil {
		return q.r.Context()
	}
	return context.Background()
}

func singleflightDo[K comparable](
	s *Server,
	ctx context.Context,
	flights *map[K]*singleflight,
	key K,
	fn func(flightCtx context.Context) (any, error),
) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if *flights == nil {
		*flights = map[K]*singleflight{}
	}
	f, ok := (*flights)[key]
	if !ok {
		flightCtx, cancel := context.WithCancel(context.Background())
		f = &singleflight{
			done:    make(chan struct{}),
			waiters: 1,
			cancel:  cancel,
		}
		(*flights)[key] = f
		s.w.spawn(func() {
			defer func() {
				cancel()
				if (*flights)[key] == f {
					delete(*flights, key)
				}
				close(f.done)
			}()
			f.val, f.err = fn(flightCtx)
		})
	} else {
		f.waiters++
	}
	var canceled bool
	s.w.await(func() {
		select {
		case <-f.done:
		case <-ctx.Done():
			canceled = true
		}
	})
	f.waiters--
	if canceled {
		if f.waiters == 0 {
			if (*flights)[key] == f {
				delete(*flights, key)
			}
			f.cancel()
		}
		return nil, ctx.Err()
	}
	return f.val, f.err
}

func (s *Server) singleflightQuery(ctx context.Context, key, op string, args any, timeoutMs float64) (any, error) {
	return singleflightDo(s, ctx, &s.queryFlights, key, func(flightCtx context.Context) (any, error) {
		return s.historyQuery(flightCtx, op, args, timeoutMs)
	})
}
