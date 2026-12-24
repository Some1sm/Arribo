package main

// What the operators' websites and services have in common, whoever asks them:
//
//   - webSource: one request, unless the source rests after a failure;
//   - answers: what it said a moment ago, asked once for all who want the same.
//
// How often to ask is runPoller's and oneAtATime's (webpollers.go), and what a
// source does to the notices on the page sourcesHealth's (silentsource.go).

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const webAgent = "Mozilla/5.0 (compatible; Arribo transit observatory)"

var errResting = errors.New("waiting after a failure")

// httpStatusError is an answer with a status that is not 200.
type httpStatusError struct {
	code int
	rest time.Duration // how long the source rests because of it
}

func (e *httpStatusError) Error() string { return "HTTP " + strconv.Itoa(e.code) }

// webSource is a source that is asked over HTTP. After a failure it rests, longer
// each time it fails again.
type webSource struct {
	key  string // of its rests, in upstreamGuard
	rest upstreamBackoffConfig
	max  int64 // bytes of an answer that are read
}

func (s webSource) resting() bool { return upstreamGuard.inCooldown(s.key) }

func (s webSource) ask(client *http.Client, req *http.Request) ([]byte, error) {
	if s.resting() {
		return nil, errResting
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", webAgent)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		rest, _ := upstreamGuard.recordResponse(s.key, resp, s.rest)
		return nil, &httpStatusError{resp.StatusCode, rest}
	}
	upstreamGuard.recordSuccess(s.key)
	return io.ReadAll(io.LimitReader(resp.Body, s.max))
}

// answers are the last ones to each question (a stop, a line): each counts for a
// while, and when there are too many the outdated go, then the oldest.
type answers[A interface{ when() time.Time }] struct {
	keep time.Duration
	max  int

	mu       sync.Mutex
	entries  map[string]A
	negUntil map[string]time.Time     // questions that failed: not again until then
	inflight map[string]chan struct{} // questions being asked
}

func newAnswers[A interface{ when() time.Time }](keep time.Duration, max int) *answers[A] {
	return &answers[A]{keep: keep, max: max, entries: map[string]A{}, negUntil: map[string]time.Time{}, inflight: map[string]chan struct{}{}}
}

func (c *answers[A]) keptLocked(key string, now time.Time) (a A, ok bool) {
	if a, ok = c.entries[key]; ok && now.Sub(a.when()) <= c.keep {
		return a, true
	}
	var none A
	return none, false
}

func (c *answers[A]) kept(key string, now time.Time) (A, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.keptLocked(key, now)
}

func (c *answers[A]) put(key string, now time.Time, a A) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.negUntil, key)
	if len(c.entries) >= c.max {
		for k, e := range c.entries {
			if now.Sub(e.when()) > c.keep {
				delete(c.entries, k)
			}
		}
	}
	for len(c.entries) >= c.max {
		oldest, first := "", true
		for k, e := range c.entries {
			if first || e.when().Before(c.entries[oldest].when()) {
				oldest, first = k, false
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[key] = a
}

// get is the answer kept, or the one ask brings. Whoever wants the same meanwhile
// waits for it. When ask has none, it says how long to leave the question alone.
func (c *answers[A]) get(ctx context.Context, key string, now time.Time, ask func() (a A, rest time.Duration, ok bool)) (none A, _ bool) {
	mine := make(chan struct{})
	for {
		c.mu.Lock()
		if a, ok := c.keptLocked(key, now); ok {
			c.mu.Unlock()
			return a, true
		}
		if until, failed := c.negUntil[key]; failed {
			if now.Before(until) {
				c.mu.Unlock()
				return none, false
			}
			delete(c.negUntil, key)
		}
		other, busy := c.inflight[key]
		if !busy {
			c.inflight[key] = mine
			c.mu.Unlock()
			break
		}
		c.mu.Unlock()
		select {
		case <-other:
		case <-ctx.Done():
			return none, false
		}
	}
	defer func() {
		c.mu.Lock()
		delete(c.inflight, key)
		c.mu.Unlock()
		close(mine)
	}()
	a, rest, ok := ask()
	if ok {
		c.put(key, now, a)
		return a, true
	}
	// That who asked left says nothing about the source.
	if rest > 0 && !errors.Is(ctx.Err(), context.Canceled) {
		c.mu.Lock()
		setNegUntil(c.negUntil, key, now.Add(rest), now, c.max)
		c.mu.Unlock()
	}
	return none, false
}
