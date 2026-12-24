package main

// How the pollers of websites and open data files run (busfeeds.go lists them).
// each, started and stopped together.

import (
	"context"
	"log"
	"time"
)

// oneAtATime is a lock to hold during a request: whoever waits for it can give up.
type oneAtATime chan struct{}

func (l oneAtATime) lock(ctx context.Context) error {
	select {
	case l <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l oneAtATime) unlock() { <-l }

// runPoller calls step again and again, after the pause each call returns. The
// function returned ends it and waits for it.
func runPoller(name string, first time.Duration, step func(context.Context) time.Duration, onStop func()) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		wait := first
		for sleepWithContext(ctx, wait) {
			wait = 5 * time.Minute // after a panic
			recoverRun(name, func() { wait = step(ctx) })
		}
	}()
	return func() {
		onStop()
		cancel()
		<-done
	}
}

// pollFailures logs a source that keeps failing once it is worth a line, and
// again now and then.
type pollFailures int

func (f *pollFailures) note(ctx context.Context, tag string, err error) {
	switch {
	case err == nil:
		*f = 0
	case ctx.Err() == nil:
		if *f++; *f == 5 || *f%200 == 0 {
			log.Printf("%s %d requests failed in a row: %s", tag, *f, movErrText(err))
		}
	}
}
