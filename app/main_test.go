package main

import (
	"strings"
	"testing"
)

// A mistyped word must never start a second server.
func TestUnknownCommandIsRefused(t *testing.T) {
	for _, word := range []string{"version", "--help", "-v", "serve", "", "Migrate"} {
		run, err := commandFor([]string{word})
		if err == nil || run != nil {
			t.Fatalf("%q was accepted", word)
		}
		if !strings.Contains(err.Error(), "healthcheck") || !strings.Contains(err.Error(), "migrate") {
			t.Errorf("%q: the error does not list the commands: %v", word, err)
		}
	}
	if run, err := commandFor(nil); err != nil || run == nil {
		t.Fatalf("no command must be the server: %v", err)
	}
	for word := range commands {
		if run, err := commandFor([]string{word}); err != nil || run == nil {
			t.Errorf("%q: %v", word, err)
		}
	}
}
