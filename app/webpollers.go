package main

// The pollers of public websites and open data files that follow one operator
// each, started and stopped together.

import (
	"context"
	"log"
	"sync"
	"time"
)

func startWebPollers() (stop func()) {
	stops := []func(){startRubibusPoller(), startTmobPoller(), startHifePoller(), startMonbusPoller()}
	return func() {
		var wg sync.WaitGroup
		for _, stop := range stops {
			wg.Go(stop)
		}
		wg.Wait()
	}
}

// webPollersOn says whether any of them follows buses.
func webPollersOn() bool {
	return rubibusLive.Load() != nil || tmobLive.Load() != nil || hifeLive.Load() != nil || monbusLive.Load() != nil
}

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
