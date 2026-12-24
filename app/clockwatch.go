package main

import (
	"log"
	"time"
)

// Ages and waits all over the server are differences between two readings of
// the clock. When the clock of the machine is set back, what was read before
// lies in the future: a position would count as new, and a pause go on, until
// the clock has caught up. No part can put that right by itself, so the server
// stops as when it is told to, and the container starts it again. A clock set
// ahead needs nothing: everything looks old and is asked for again.

const (
	clockLookEvery = 10 * time.Second
	clockBackMin   = 30 * time.Second // less is made up for by the next answers
)

// setBack is how far the clock went back while some time passed. The clock may
// show less than that because it is slowly put right; that is not much.
func setBack(passed, onTheClock time.Duration) time.Duration { return passed - onTheClock }

// clockSetBack returns a channel that is closed when the clock goes back.
func clockSetBack() <-chan struct{} {
	out := make(chan struct{})
	go func() {
		before := time.Now()
		for {
			time.Sleep(clockLookEvery)
			// Sub goes by the time that passed, and by the clock once Round took that off.
			now := time.Now()
			if d := setBack(now.Sub(before), now.Round(0).Sub(before.Round(0))); d >= clockBackMin {
				log.Printf("[Server] ERROR: the clock was set back by %s. Starting again, so that nothing old counts as new", d.Round(time.Second))
				close(out)
				return
			}
			before = now
		}
	}()
	return out
}
