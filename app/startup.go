package main

// Checks before the server starts.

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

func cleanCoreDumps() {
	entries, err := os.ReadDir(appRoot)
	if err != nil {
		return
	}
	for _, e := range entries {
		if reCoreDump.MatchString(e.Name()) {
			if os.Remove(filepath.Join(appRoot, e.Name())) == nil {
				log.Printf("[Startup] Cleaned residual core dump file: %s", e.Name())
			}
		}
	}
}

// historyFileUsable is false, with the reason on stderr, for a history file of
// an older format: with it the server would run, and record nothing. It comes
// before anything old is read, so it looks at the clock too.
func historyFileUsable() bool {
	path := newHistoryDB().dbPath
	watchRetention(path, time.Now())
	if err := checkHistoryFile(path); err != nil {
		fmt.Fprintln(os.Stderr, "[HistoryDB]", err)
		return false
	}
	return true
}
