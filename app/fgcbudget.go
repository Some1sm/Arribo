package main

// FGC's open data allows 5 000 anonymous requests a day per address, counted
// from midnight UTC. Followed at its normal pace FGC takes about 4 600, so a
// few restarts used to leave the evening without trains. Every request to that
// server is counted here, in a file that survives a restart, and what is left
// is spread over what remains of the day.

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	fgcAPIHost      = "dadesobertes.fgc.cat"
	fgcDayLimit     = 5000
	fgcDayMargin    = 60  // never asked for: requests of which we lost count
	fgcDayExtras    = 150 // kept for what visitors ask (accessible routes) and the monthly figures
	fgcCountSaved   = 10  // the count is written every so many requests
	fgcRefusedPause = 15 * time.Minute
	fgcDaySettles   = 10 * time.Minute // into the day, before the server's own count is believed
	fgcSlowest      = 10 * time.Minute
	fgcQuietEvery   = 3 * time.Minute // while no train runs: the first one is seen this late at most
	fgcFewTrains    = 6
)

// fgcBudget counts the requests of one UTC day.
type fgcBudget struct {
	mu           sync.Mutex
	path         string
	day          string
	used, extras int
	refusedUntil time.Time
	loaded       bool
}

var fgcRequests = &fgcBudget{}

type fgcBudgetFile struct {
	Day    string `json:"day"`
	Used   int    `json:"used"`
	Extras int    `json:"extras"`
}

func fgcDayOf(now time.Time) string { return now.UTC().Format("2006-01-02") }

func fgcDayEnd(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)
}

// rollLocked reads the saved count once and starts a new day at midnight UTC.
func (b *fgcBudget) rollLocked(now time.Time) {
	if !b.loaded {
		b.loaded = true
		if b.path == "" {
			b.path = filepath.Join(serverDataDir(), "fgc_requests.json")
		}
		if raw, err := os.ReadFile(b.path); err == nil {
			var f fgcBudgetFile
			if json.Unmarshal(raw, &f) == nil && f.Used >= 0 && f.Extras >= 0 {
				// What was asked after the last write is not in the file.
				b.day, b.used, b.extras = f.Day, f.Used+fgcCountSaved, f.Extras
			}
		}
	}
	if day := fgcDayOf(now); b.day != day {
		b.day, b.used, b.extras, b.refusedUntil = day, 0, 0, time.Time{}
	}
}

func isFgcAPI(raw string) bool {
	if !strings.Contains(raw, fgcAPIHost) {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && strings.EqualFold(u.Hostname(), fgcAPIHost)
}

// isFgcExtra tells the requests that are not part of following the trains.
func isFgcExtra(raw string) bool {
	return strings.HasPrefix(raw, fgcAccessBaseURL) || strings.HasPrefix(raw, fgcRidershipBaseURL)
}

// take counts a request before it is made; an error means it must not be made.
// URLs of any other server always pass.
func (b *fgcBudget) take(raw string, now time.Time) error {
	if !isFgcAPI(raw) {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollLocked(now)
	extra := isFgcExtra(raw)
	wait := time.Duration(0)
	switch {
	case now.Before(b.refusedUntil):
		wait = b.refusedUntil.Sub(now)
	case b.used >= fgcDayLimit-fgcDayMargin || (extra && b.extras >= fgcDayExtras):
		wait = fgcDayEnd(now).Sub(now)
	}
	if wait > 0 {
		return &upstreamHTTPError{StatusCode: http.StatusTooManyRequests, RetryAfter: min(wait, rtMaxBackoff), HasRetry: true}
	}
	b.used++
	if extra {
		b.extras++
	}
	if b.used%fgcCountSaved == 0 {
		b.saveLocked()
	}
	return nil
}

func (b *fgcBudget) saveLocked() {
	if b.path == "" {
		return
	}
	if raw, err := json.Marshal(fgcBudgetFile{b.day, b.used, b.extras}); err == nil {
		_, _ = writeFileAtomic(b.path, raw) // a lost count only makes us ask a little more
	}
}

// answered reads what the server itself says is left of the day, where it says
// it, and leaves it alone for a while once it refuses.
func (b *fgcBudget) answered(raw string, status int, h http.Header, now time.Time) {
	if !isFgcAPI(raw) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollLocked(now)
	// Its day may start a little after ours: what it says then can be yesterday's.
	settled := now.Sub(now.UTC().Truncate(24*time.Hour)) >= fgcDaySettles
	if limit, err := strconv.Atoi(h.Get("X-RateLimit-Limit")); err == nil && limit == fgcDayLimit && settled {
		if left, err := strconv.Atoi(h.Get("X-RateLimit-Remaining")); err == nil && left >= 0 && left <= limit {
			b.used = max(b.used, limit-left)
		}
	}
	if status == http.StatusTooManyRequests {
		b.refusedUntil = now.Add(fgcRefusedPause)
		if end := fgcDayEnd(now); b.refusedUntil.After(end) {
			b.refusedUntil = end
		}
	}
}

// every is how long to wait for the next request of a feed that is normally
// asked every normal. perSec is what all the feeds together ask per second at
// their normal pace: while the rest of the day has room for that, nothing
// changes; when it has not, all of them slow down by the same factor.
func (b *fgcBudget) every(normal time.Duration, perSec float64, now time.Time) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollLocked(now)
	left := float64(fgcDayLimit - fgcDayMargin - b.used - (fgcDayExtras - min(b.extras, fgcDayExtras)))
	rest := fgcDayEnd(now).Sub(now)
	need := rest.Seconds() * perSec
	if left >= need {
		return normal
	}
	slow := fgcSlowest
	if left > 0 {
		slow = time.Duration(math.Min(float64(normal)*need/left, float64(fgcSlowest)))
	}
	return max(normal, min(slow, rest+time.Second))
}

// every is the pause before a source's next request of one kind. Only FGC has
// a daily limit; it is also asked less while few trains run or none does.
func (p *rtPoller) every(normal time.Duration) time.Duration {
	if p.src.AgencyID != "fgc" || p.src.geotrenURL == "" || !isFgcAPI(p.src.geotrenURL) {
		return normal
	}
	perSec := 1/p.src.vehicleEvery.Seconds() + 1/p.src.tripEvery.Seconds() + 1/fgcGeotrenEvery.Seconds() + 1/railAlertEvery.Seconds()
	now := p.backoffGuard().now()
	pace := fgcRequests.every(normal, perSec, now)
	if s := p.snap.Load(); s != nil && s.VehiclesErr == "" {
		switch n := len(s.Vehicles); {
		case n == 0:
			pace = max(pace, fgcQuietEvery)
		case n < fgcFewTrains:
			pace = max(pace, min(2*normal, fgcQuietEvery))
		}
	}
	return pace
}

// feedDown tells a line without trains from a feed that does not answer: the
// last answer with positions is too old to show any.
func (s *rtSnapshot) feedDown(agencyID string, now time.Time) bool {
	if s == nil || s.VehiclesErr == "" {
		return false
	}
	for i := range s.Vehicles {
		if _, _, _, stale := rtVehicleAgeAndStale(agencyID, s, &s.Vehicles[i], now); !stale {
			return false
		}
	}
	return true
}
