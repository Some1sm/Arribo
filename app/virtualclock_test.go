package main

import (
	"runtime"
	"testing"
	"testing/synctest"
	"time"
)

// raceOn says whether the race detector is there (virtualclock_race_test.go).
var raceOn bool

// onVirtualClock runs a test on a clock of its own, which jumps to the next thing
// that happens when all wait: hours take no time, and how long something takes
// does not depend on how busy the computer is.
//
// With the race detector it uses one processor. Go 1.26 has one race context for
// all timers of such a test, and two threads that fire a timer at the same moment
// break it: the process ends with "CHECK failed" or SIGSEGV inside the detector.
// Many goroutines that each make a timer of 0 s and look at it show it at once.
func onVirtualClock(t *testing.T, test func(*testing.T)) {
	if raceOn {
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	}
	photonPace = pace{} // its next turn is on the other clock
	defer func() { photonPace = pace{} }()
	synctest.Test(t, test)
}

// onAMonday is onVirtualClock at half past eight on a working day.
func onAMonday(t *testing.T, test func(*testing.T)) {
	onVirtualClock(t, func(t *testing.T) {
		time.Sleep(time.Until(time.Date(2026, 12, 21, 8, 30, 0, 0, madrid)))
		test(t)
	})
}
