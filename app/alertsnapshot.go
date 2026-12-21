package main

import (
	"time"
)

// Feed freshness budgets for cached service alerts. Open-ended alerts (empty
// activePeriods or End == 0) expire automatically once now.Sub(FetchedAt)
// exceeds the feed's MaxAge without a successful poll.
var (
	gtfsRTAlertMaxAge        = 30 * time.Minute // 6x railAlertEvery (5 min)
	movAlertsMaxAge          = 40 * time.Minute // 4x movAlertsGap (10 min); matches movObsMaxAge
	sagalesAlertRefreshEvery = 30 * time.Minute // refresh schedule.incidencies within existing polls
	sagalesAlertMaxAge       = 90 * time.Minute // 3x sagalesAlertRefreshEvery
)

// alertSnapshot wraps a parsed slice of service alerts with its verified UTC
// fetch timestamp, optional upstream feed timestamp (unix seconds), and
// maximum allowed age before cached alerts expire during an upstream outage.
type alertSnapshot struct {
	Alerts        []railAlert
	FetchedAt     time.Time
	FeedTimestamp uint64
	MaxAge        time.Duration
}

// newAlertSnapshot constructs an alertSnapshot with a UTC-normalized FetchedAt
// timestamp and bounded MaxAge.
func newAlertSnapshot(alerts []railAlert, fetchedAt time.Time, feedTS uint64, maxAge time.Duration) *alertSnapshot {
	if !fetchedAt.IsZero() {
		fetchedAt = fetchedAt.UTC()
	}
	return &alertSnapshot{
		Alerts:        alerts,
		FetchedAt:     fetchedAt,
		FeedTimestamp: feedTS,
		MaxAge:        maxAge,
	}
}

// fresh reports whether s has a verified fetch timestamp and has not exceeded
// its max-age budget relative to now.
func (s *alertSnapshot) fresh(now time.Time, defaultMaxAge time.Duration) bool {
	if s == nil || s.FetchedAt.IsZero() {
		return false
	}
	maxAge := s.MaxAge
	if maxAge <= 0 {
		maxAge = defaultMaxAge
	}
	if maxAge <= 0 {
		return false
	}
	return now.Sub(s.FetchedAt) <= maxAge
}

// alertFetchedAtISO formats a non-zero fetch timestamp as UTC RFC3339 for JSON
// responses, or returns nil when unavailable.
func alertFetchedAtISO(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

func sagalesLineAlertsFetchedAt(lm *sagalesLineMeta) time.Time {
	if lm == nil {
		return time.Time{}
	}
	if !lm.AlertsFetchedAt.IsZero() {
		return lm.AlertsFetchedAt
	}
	return lm.FetchedAt
}

func sagalesLineAlertsFresh(lm *sagalesLineMeta, now time.Time) (time.Time, bool) {
	fetchedAt := sagalesLineAlertsFetchedAt(lm)
	snap := &alertSnapshot{FetchedAt: fetchedAt, MaxAge: sagalesAlertMaxAge}
	return fetchedAt, snap.fresh(now, sagalesAlertMaxAge)
}

func sagalesNeedsAlertRefresh(lm *sagalesLineMeta, now time.Time) bool {
	fetchedAt := sagalesLineAlertsFetchedAt(lm)
	return fetchedAt.IsZero() || now.Sub(fetchedAt) > sagalesAlertRefreshEvery
}

func appendSagalesLineAlerts(out []any, seen map[string]bool, lm *sagalesLineMeta, now time.Time) []any {
	fetchedAt, fresh := sagalesLineAlertsFresh(lm, now)
	if !fresh {
		return out
	}
	fetchedISO := alertFetchedAtISO(fetchedAt)
	for d := 0; d < 2; d++ {
		dm := lm.Dirs[d]
		if dm == nil {
			continue
		}
		for _, a := range dm.Alerts {
			if seen[a.ID] {
				continue
			}
			seen[a.ID] = true
			lines := make([]any, len(a.Lines))
			for i, l := range a.Lines {
				lines[i] = l
			}
			out = append(out, O(
				"id", a.ID, "agencyId", sagalesAgencyID,
				"header", strOrNil(a.Header), "description", strOrNil(a.Description),
				"lang", strOrNil(a.Lang), "url", nil,
				"cause", a.Cause, "effect", a.Effect, "featured", false,
				"fetchedAt", fetchedISO, "lines", lines, "stops", []any{}, "activePeriods", []any{},
			))
		}
	}
	return out
}
