package main

import (
	"container/heap"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

const fgcTestLive = "https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/x/files/y"

type fgcSimFeed struct {
	at    time.Time
	every time.Duration
}
type fgcSimQueue []*fgcSimFeed

func (q fgcSimQueue) Len() int           { return len(q) }
func (q fgcSimQueue) Less(i, j int) bool { return q[i].at.Before(q[j].at) }
func (q fgcSimQueue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *fgcSimQueue) Push(x any)        { *q = append(*q, x.(*fgcSimFeed)) }
func (q *fgcSimQueue) Pop() any          { o := *q; x := o[len(o)-1]; *q = o[:len(o)-1]; return x }

// fgcTrainsAt is about how many FGC trains run at an hour of Madrid's day.
func fgcTrainsAt(at time.Time) int {
	switch h := at.In(madrid).Hour(); {
	case h < 5:
		return 0
	case h == 5 || h == 23:
		return 4
	default:
		return 60
	}
}

// simulateFgcDay follows FGC through whole days as the poller does, with the
// server refusing beyond its limit, and restarts at the given times. It returns
// how many requests the server got each day, how many it refused, and the
// longest time without positions between 7 and 22 h.
func simulateFgcDay(t *testing.T, start time.Time, days int, restarts []time.Time) (perDay map[string]int, refused int, longest time.Duration) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fgc.json")
	now := start
	clock := func() time.Time { return now }
	saved := fgcRequests
	t.Cleanup(func() { fgcRequests = saved })
	src := rtSource{AgencyID: "fgc", vehicleEvery: 30 * time.Second, tripEvery: 90 * time.Second, geotrenURL: fgcGeotrenURL}
	perDay = map[string]int{}
	end := start.AddDate(0, 0, days)
	var lastSeen time.Time

	run := func(until time.Time) {
		fgcRequests = &fgcBudget{path: path}
		p := &rtPoller{src: src, guard: newUpstreamBackoff()}
		p.guard.nowFn = clock
		ask := func(url string) bool {
			if fgcRequests.take(url, now) != nil {
				return false
			}
			day := fgcDayOf(now)
			perDay[day]++
			status := http.StatusOK
			if perDay[day] > fgcDayLimit {
				status, refused = http.StatusTooManyRequests, refused+1
			}
			fgcRequests.answered(url, status, http.Header{}, now)
			return status == http.StatusOK
		}
		for range 3 { // the addresses of the three files
			ask(fgcTestLive)
		}
		q := fgcSimQueue{}
		for _, every := range []time.Duration{src.vehicleEvery, src.tripEvery, fgcGeotrenEvery, railAlertEvery} {
			heap.Push(&q, &fgcSimFeed{now, every})
		}
		for q.Len() > 0 && q[0].at.Before(until) {
			f := heap.Pop(&q).(*fgcSimFeed)
			now = f.at
			ok := ask(fgcTestLive)
			if f.every == src.vehicleEvery && ok {
				p.snap.Store(&rtSnapshot{Vehicles: make([]rtVehicle, fgcTrainsAt(now)), FetchedAt: now})
				if h := now.In(madrid).Hour(); h >= 7 && h < 22 && !lastSeen.IsZero() {
					longest = max(longest, now.Sub(lastSeen))
				}
				lastSeen = now
			}
			next := p.every(f.every)
			if !ok {
				next = max(next, rtMaxBackoff)
			}
			f.at = now.Add(next)
			heap.Push(&q, f)
		}
		now = until
	}
	for _, r := range restarts {
		run(r)
	}
	run(end)
	return perDay, refused, longest
}

func TestFgcIsNeverAskedMoreThanItAllows(t *testing.T) {
	start := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	hours := func(from, to int, every time.Duration) (out []time.Time) {
		for at := start.Add(time.Duration(from) * time.Hour); at.Before(start.Add(time.Duration(to) * time.Hour)); at = at.Add(every) {
			out = append(out, at)
		}
		return out
	}
	for _, tc := range []struct {
		name     string
		start    time.Time
		restarts []time.Time
		longest  time.Duration
	}{
		{"a quiet day and the next", start, nil, 31 * time.Second},
		{"ten deploys in an afternoon", start, hours(13, 18, 30*time.Minute), 31 * time.Second},
		{"a server that restarts every 5 minutes for 4 hours", start, hours(8, 12, 5*time.Minute), 45 * time.Second},
		{"started in the middle of the day", start.Add(11 * time.Hour), nil, 31 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			perDay, refused, longest := simulateFgcDay(t, tc.start, 2, tc.restarts)
			for day, n := range perDay {
				t.Logf("%s: %d requests", day, n)
				if n > fgcDayLimit-fgcDayMargin {
					t.Errorf("%s: %d requests", day, n)
				}
			}
			if refused > 0 {
				t.Errorf("FGC refused %d requests", refused)
			}
			if longest > tc.longest {
				t.Errorf("up to %v without positions by day, want at most %v", longest, tc.longest)
			}
		})
	}
}

func TestFgcBudgetSlowsDownWhenOthersUsedIt(t *testing.T) {
	const perSec = 4608.0 / 86400
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	b := &fgcBudget{loaded: true}
	if got := b.every(30*time.Second, perSec, now); got != 30*time.Second {
		t.Fatalf("with everything left: %v", got)
	}
	// The server says that only 1 300 are left for the second half of the day.
	h := http.Header{}
	h.Set("X-RateLimit-Limit", "5000")
	h.Set("X-RateLimit-Remaining", "1300")
	b.answered(fgcTestLive, http.StatusOK, h, now)
	if got := b.every(30*time.Second, perSec, now); got < 60*time.Second || got > 70*time.Second {
		t.Fatalf("with half of what it takes left: %v, want about twice as slow", got)
	}
	// Refused: nothing is asked for a while, then again.
	b.answered(fgcTestLive, http.StatusTooManyRequests, nil, now)
	if err := b.take(fgcTestLive, now.Add(time.Minute)); err == nil {
		t.Fatal("asked again a minute after being refused")
	} else if status, _, _ := upstreamErrorMeta(err); status != http.StatusTooManyRequests {
		t.Fatalf("the reason is lost: %v", err)
	}
	if err := b.take(fgcTestLive, now.Add(fgcRefusedPause)); err != nil {
		t.Fatalf("still not asked after the pause: %v", err)
	}
	// Other servers are not FGC's business, and midnight UTC starts again.
	if err := b.take("https://gtfsrt.renfe.com/alerts.pb", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	b.used = fgcDayLimit
	if b.take(fgcTestLive, now.Add(time.Hour)) == nil {
		t.Fatal("asked beyond the limit")
	}
	if err := b.take(fgcTestLive, now.Add(12*time.Hour)); err != nil {
		t.Fatalf("a new day: %v", err)
	}
}

func TestVisitorsCannotUseUpTheTrainsRequests(t *testing.T) {
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	b := &fgcBudget{loaded: true}
	for range 3000 {
		_ = b.take(fgcAccessBaseURL+"&where=x", now)
	}
	if b.used != fgcDayExtras {
		t.Fatalf("visitors used %d requests, want %d", b.used, fgcDayExtras)
	}
	if err := b.take(fgcTestLive, now); err != nil {
		t.Fatal(err)
	}
}

func TestALineWithoutTrainsSaysWhenItsFeedIsDown(t *testing.T) {
	now := time.Date(2026, 12, 22, 20, 0, 0, 0, time.UTC)
	train := func(age time.Duration) []rtVehicle {
		return []rtVehicle{{LineCode: "S1", ObservedAt: now.Add(-age).Unix()}}
	}
	for name, tc := range map[string]struct {
		s    *rtSnapshot
		want bool
	}{
		"no answer yet":            {nil, false},
		"no trains at night":       {&rtSnapshot{}, false},
		"refused, nothing to show": {&rtSnapshot{VehiclesErr: "HTTP 429"}, true},
		"refused, old positions":   {&rtSnapshot{VehiclesErr: "HTTP 429", Vehicles: train(20 * time.Minute)}, true},
		"refused a moment ago":     {&rtSnapshot{VehiclesErr: "HTTP 429", Vehicles: train(time.Minute)}, false},
	} {
		if got := tc.s.feedDown("fgc", now); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
