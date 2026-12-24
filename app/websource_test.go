package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type testAnswer struct {
	at   time.Time
	said string
}

func (a testAnswer) when() time.Time { return a.at }

// Twenty visitors who want the same at the same moment are one question.
func TestAnswersAreSharedByWhoAsksMeanwhile(t *testing.T) {
	onAMonday(t, func(t *testing.T) {
		c := newAnswers[testAnswer](20*time.Second, 4)
		var asked atomic.Int32
		visit := func(ctx context.Context, ok bool) (testAnswer, bool) {
			now := time.Now()
			return c.get(ctx, "stop", now, func() (testAnswer, time.Duration, bool) {
				asked.Add(1)
				time.Sleep(time.Second)
				return testAnswer{now, "3 min"}, 15 * time.Second, ok && ctx.Err() == nil
			})
		}
		crowd := func(ok bool, want int32) {
			t.Helper()
			asked.Store(0)
			began := time.Now()
			var wg sync.WaitGroup
			for range 20 {
				wg.Go(func() {
					if a, got := visit(t.Context(), ok); got != ok || ok && a.said != "3 min" {
						t.Errorf("a visitor got %v, %v", a, got)
					}
				})
			}
			wg.Wait()
			if n, took := asked.Load(), time.Since(began); n != want || took > time.Second {
				t.Errorf("20 visitors: %d questions in %s, not %d", n, took, want)
			}
		}
		crowd(true, 1)
		crowd(true, 0) // kept
		time.Sleep(21 * time.Second)
		crowd(false, 1)
		crowd(false, 0) // it failed a moment ago
		time.Sleep(16 * time.Second)

		// Who asked leaves: the next one waiting asks, and does not wait 15 s for it.
		asked.Store(0)
		ctx, leave := context.WithCancel(t.Context())
		go visit(ctx, true)
		synctest.Wait()
		time.AfterFunc(100*time.Millisecond, leave)
		if _, ok := visit(t.Context(), true); !ok || asked.Load() != 2 {
			t.Errorf("after the first visitor left: %v with %d questions", ok, asked.Load())
		}
		// And who waits can leave, too.
		time.Sleep(21 * time.Second)
		go visit(t.Context(), true)
		synctest.Wait()
		ctx, leave = context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer leave()
		began := time.Now()
		if _, ok := visit(ctx, true); ok || time.Since(began) != 100*time.Millisecond {
			t.Errorf("a visitor who leaves waited %s (%v)", time.Since(began), ok)
		}
		time.Sleep(time.Second)
	})
}

func TestAnswersKeepTheNewest(t *testing.T) {
	c, now := newAnswers[testAnswer](20*time.Second, 3), time.Now()
	for i, key := range []string{"a", "b", "c", "d"} {
		at := now.Add(time.Duration(i) * time.Second)
		c.put(key, at, testAnswer{at: at})
	}
	if _, ok := c.entries["a"]; ok || len(c.entries) != 3 {
		t.Errorf("the oldest goes when it is full: %v", c.entries)
	}
	now = now.Add(22 * time.Second) // b is 21 s old, c 20 s
	if _, ok := c.kept("b", now); ok {
		t.Error("an outdated answer counts")
	}
	if _, ok := c.kept("c", now); !ok {
		t.Error("an answer of 20 s does not count")
	}
	c.put("e", now, testAnswer{at: now})
	if _, ok := c.entries["b"]; ok || len(c.entries) != 3 {
		t.Errorf("the outdated go first: %v", c.entries)
	}
}

// A source rests after a failure and longer after the next one, and is not
// asked meanwhile.
func TestWebSourceRests(t *testing.T) {
	forward := withFakeUpstreamGuardClock(t, time.Date(2026, 12, 21, 8, 30, 0, 0, madrid))
	asked, status := 0, 200
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if asked++; r.Header.Get("User-Agent") != webAgent {
			t.Errorf("it says it is %q", r.Header.Get("User-Agent"))
		}
		if status == 0 {
			return nil, errors.New("no way there")
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("0123456789"))}, nil
	})}
	s := webSource{"test:rests", upstreamBackoffConfig{Base: 30 * time.Second, Min: 30 * time.Second, Max: 10 * time.Minute}, 8}
	ask := func() (string, error) {
		req, _ := http.NewRequest(http.MethodGet, "https://operator.test/", nil)
		b, err := s.ask(client, req)
		return string(b), err
	}
	if b, err := ask(); err != nil || b != "01234567" {
		t.Errorf("an answer longer than it can be: %q, %v", b, err)
	}
	status = 503
	refused := (*httpStatusError)(nil)
	if _, err := ask(); !errors.As(err, &refused) || refused.code != 503 || refused.rest != 30*time.Second || err.Error() != "HTTP 503" {
		t.Errorf("a failure says %v", err)
	}
	asked, status = 0, 200
	if _, err := ask(); !errors.Is(err, errResting) || asked != 0 || !s.resting() {
		t.Errorf("while it rests: %v, %d requests", err, asked)
	}
	forward(31 * time.Second)
	if _, err := ask(); err != nil || asked != 1 {
		t.Errorf("after the rest: %v, %d requests", err, asked)
	}
	// Neither a page that is not there nor a network that fails is its fault.
	for _, status = range []int{404, 403, 0} {
		if _, err := ask(); err == nil || s.resting() {
			t.Errorf("%d: %v, resting %v", status, err, s.resting())
		}
	}
}
