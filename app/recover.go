package main

import (
	"errors"
	"log"
	"runtime/debug"
)

var errRecoveredPanic = errors.New("panic recovered")

// recoverRun executes fn and recovers any panic, logging the component label
// and stack trace. It returns true if a panic was recovered.
func recoverRun(label string, fn func()) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			log.Printf("[%s] Recovered panic: %v\n%s", label, r, debug.Stack())
		}
	}()
	fn()
	return false
}
