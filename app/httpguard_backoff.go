package main

// Upstream HTTP error classification, Retry-After parsing, and exponential backoff.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- upstream backoff & Retry-After

// upstreamHTTPError carries structured HTTP status and parsed Retry-After
// metadata without exposing URLs or credentials in Error().
type upstreamHTTPError struct {
	StatusCode int
	RetryAfter time.Duration
	HasRetry   bool
	Prefix     string
}

func (e *upstreamHTTPError) Error() string {
	if e.Prefix != "" {
		return fmt.Sprintf("%sHTTP %d", e.Prefix, e.StatusCode)
	}
	return fmt.Sprintf("HTTP %d", e.StatusCode)
}

func isRetryableHTTPStatus(status int) bool {
	return status == http.StatusTooManyRequests || (status >= 500 && status <= 599)
}

func isUpstreamAuthError(err error) bool {
	var he *upstreamHTTPError
	return errors.As(err, &he) && (he.StatusCode == http.StatusUnauthorized || he.StatusCode == http.StatusForbidden)
}

func isUpstreamNotFoundError(err error) bool {
	var he *upstreamHTTPError
	return errors.As(err, &he) && (he.StatusCode == http.StatusNotFound || he.StatusCode == http.StatusGone)
}

func isUpstreamRetryableError(err error) bool {
	var he *upstreamHTTPError
	return errors.As(err, &he) && isRetryableHTTPStatus(he.StatusCode)
}

func upstreamErrorMeta(err error) (status int, retryAfter time.Duration, hasRetry bool) {
	var he *upstreamHTTPError
	if errors.As(err, &he) {
		return he.StatusCode, he.RetryAfter, he.HasRetry
	}
	return 0, 0, false
}

// parseRetryAfter parses an RFC 7231 Retry-After header in either integer
// delta-seconds or HTTP-date (IMF-fixdate, RFC 850, ANSI C) format.
// When maxWait > 0, the parsed duration is capped at maxWait.
func parseRetryAfter(header string, now time.Time, maxWait time.Duration) (time.Duration, bool) {
	s := strings.TrimSpace(header)
	if s == "" {
		return 0, false
	}
	if reDigitsOnly.MatchString(s) {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			// Overflowing positive integer: clamp to maxWait when configured.
			if errors.Is(err, strconv.ErrRange) && maxWait > 0 {
				return maxWait, true
			}
			return 0, false
		}
		if n == 0 {
			return 0, true
		}
		if maxWait > 0 && n > int64(maxWait/time.Second) {
			return maxWait, true
		}
		d := time.Duration(n) * time.Second
		if maxWait > 0 && d > maxWait {
			d = maxWait
		}
		return d, true
	}
	if t, err := http.ParseTime(s); err == nil {
		d := t.Sub(now)
		if d <= 0 {
			return 0, true
		}
		if maxWait > 0 && d > maxWait {
			d = maxWait
		}
		return d, true
	}
	return 0, false
}

// upstreamHostKey returns a lowercase host[:port] key for an upstream URL.
func upstreamHostKey(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return "unknown"
	}
	return strings.ToLower(u.Host)
}

// sleepWithContext waits for d or returns false immediately if ctx is cancelled.
func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// upstreamBackoffConfig controls capped exponential backoff with full jitter.
type upstreamBackoffConfig struct {
	Base time.Duration // initial exponential ceiling on attempt 1
	Min  time.Duration // optional floor for jittered delay (0 = pure [0, exp] full jitter)
	Max  time.Duration // hard ceiling for both exponential growth and Retry-After
}

type upstreamBackoffEntry struct {
	attempts int
	until    time.Time
}

// upstreamBackoff tracks per-source / per-host cooldowns and consecutive
// failure counts safely across concurrent goroutines. Clock and jitter sources
// are injectable for deterministic tests.
type upstreamBackoff struct {
	mu      sync.Mutex
	entries map[string]*upstreamBackoffEntry
	nowFn   func() time.Time
	randFn  func() float64 // returns [0.0, 1.0)
}

func newUpstreamBackoff() *upstreamBackoff {
	return &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   time.Now,
		randFn:  rand.Float64,
	}
}

var upstreamGuard = newUpstreamBackoff()

func (b *upstreamBackoff) now() time.Time {
	if b != nil && b.nowFn != nil {
		return b.nowFn()
	}
	return time.Now()
}

func (b *upstreamBackoff) randFloat() float64 {
	var r float64
	if b != nil && b.randFn != nil {
		r = b.randFn()
	} else {
		r = rand.Float64()
	}
	if math.IsNaN(r) || r < 0 {
		return 0
	}
	if r >= 1 {
		return math.Nextafter(1, 0)
	}
	return r
}

func (b *upstreamBackoff) computeDelayLocked(attempts int, retryAfter time.Duration, hasRetry bool, cfg upstreamBackoffConfig) time.Duration {
	base := cfg.Base
	if base <= 0 {
		base = time.Second
	}
	maxD := cfg.Max
	if maxD <= 0 || maxD < base {
		maxD = base
	}
	minD := cfg.Min
	if minD < 0 {
		minD = 0
	}
	if minD > maxD {
		minD = maxD
	}
	exp := base
	for i := 1; i < attempts && exp < maxD; i++ {
		if exp > maxD/2 {
			exp = maxD
			break
		}
		exp *= 2
	}
	if exp > maxD {
		exp = maxD
	}
	floor := minD
	if floor > exp {
		floor = exp
	}
	delay := floor
	if span := exp - floor; span > 0 {
		delay = floor + time.Duration(b.randFloat()*float64(span))
	}
	if hasRetry {
		ra := retryAfter
		if ra < 0 {
			ra = 0
		}
		if ra > maxD {
			ra = maxD
		}
		if ra > delay {
			delay = ra
		}
	}
	if delay > maxD {
		delay = maxD
	}
	return delay
}

func (b *upstreamBackoff) pruneLocked(now time.Time) {
	if len(b.entries) <= 256 {
		return
	}
	for k, e := range b.entries {
		if !e.until.After(now) {
			delete(b.entries, k)
		}
	}
}

// recordFailure records a failure with an optional raw Retry-After header,
// computes the next jittered exponential backoff delay, extends the cooldown
// window for key, and returns the computed delay.
func (b *upstreamBackoff) recordFailure(key string, status int, retryAfterHeader string, cfg upstreamBackoffConfig) time.Duration {
	now := b.now()
	ra, hasRA := parseRetryAfter(retryAfterHeader, now, cfg.Max)
	return b.recordFailureAt(key, now, status, ra, hasRA, cfg)
}

// recordFailureWithRetryAfter records a failure using an already-parsed
// Retry-After duration.
func (b *upstreamBackoff) recordFailureWithRetryAfter(key string, status int, retryAfter time.Duration, hasRetry bool, cfg upstreamBackoffConfig) time.Duration {
	return b.recordFailureAt(key, b.now(), status, retryAfter, hasRetry, cfg)
}

func (b *upstreamBackoff) recordFailureAt(key string, now time.Time, _ int, retryAfter time.Duration, hasRetry bool, cfg upstreamBackoffConfig) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pruneLocked(now)
	e := b.entries[key]
	if e == nil {
		e = &upstreamBackoffEntry{}
		b.entries[key] = e
	}
	e.attempts++
	delay := b.computeDelayLocked(e.attempts, retryAfter, hasRetry, cfg)
	if until := now.Add(delay); until.After(e.until) {
		e.until = until
	}
	return delay
}

// recordResponse updates backoff state for an HTTP response. It returns
// (delay, true) when the status is 429 or 5xx, resets state on 2xx, and
// returns (0, false) otherwise.
func (b *upstreamBackoff) recordResponse(key string, res *http.Response, cfg upstreamBackoffConfig) (time.Duration, bool) {
	if res == nil {
		return 0, false
	}
	if isRetryableHTTPStatus(res.StatusCode) {
		return b.recordFailure(key, res.StatusCode, res.Header.Get("Retry-After"), cfg), true
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		b.recordSuccess(key)
	}
	return 0, false
}

// recordSuccess clears failure count and cooldown for key.
func (b *upstreamBackoff) recordSuccess(key string) {
	b.mu.Lock()
	delete(b.entries, key)
	b.mu.Unlock()
}

// cooldownRemaining returns how long remains in the active cooldown for key,
// or 0 if no cooldown is active.
func (b *upstreamBackoff) cooldownRemaining(key string) time.Duration {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[key]
	if e == nil || !e.until.After(now) {
		return 0
	}
	return e.until.Sub(now)
}

// inCooldown reports whether key is currently in a cooldown window.
func (b *upstreamBackoff) inCooldown(key string) bool {
	return b.cooldownRemaining(key) > 0
}

// waitCooldown sleeps until key's cooldown expires or ctx is cancelled.
func (b *upstreamBackoff) waitCooldown(ctx context.Context, key string) error {
	rem := b.cooldownRemaining(key)
	if rem <= 0 {
		return ctx.Err()
	}
	if !sleepWithContext(ctx, rem) {
		return ctx.Err()
	}
	return nil
}

func (b *upstreamBackoff) reset(key string) {
	b.recordSuccess(key)
}

func (b *upstreamBackoff) resetAll() {
	b.mu.Lock()
	clear(b.entries)
	b.mu.Unlock()
}

// setNegUntil records a negative-cache expiry in m while keeping len(m) bounded
// by maxSize. When inserting a new key into a full map, expired entries are
// swept first and, if still full, the earliest-expiring entry is evicted.
func setNegUntil(m map[string]time.Time, key string, until, now time.Time, maxSize int) {
	if m == nil || maxSize <= 0 {
		return
	}
	if _, exists := m[key]; !exists && len(m) >= maxSize {
		for k, v := range m {
			if !now.Before(v) {
				delete(m, k)
			}
		}
		for len(m) >= maxSize {
			var earliestKey string
			var earliestUntil time.Time
			first := true
			for k, v := range m {
				if first || v.Before(earliestUntil) {
					earliestKey, earliestUntil, first = k, v, false
				}
			}
			if first {
				break
			}
			delete(m, earliestKey)
		}
	}
	m[key] = until
}
