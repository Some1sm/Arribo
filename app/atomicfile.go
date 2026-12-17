package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
)

// writeFileAtomic creates parent directories (0o755), writes data to
// path+".tmp" (0o644), and atomically renames it over path. If os.Rename
// fails, the orphaned .tmp file is removed. It returns the failing operation
// stage ("mkdir", "write", or "rename") and error.
func writeFileAtomic(path string, data []byte) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "mkdir", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "write", err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "rename", err
	}
	return "", nil
}

// writeJSONAtomic serializes v with json.Marshal and persists it via
// writeFileAtomic. It returns the failing operation stage ("marshal",
// "mkdir", "write", or "rename") and error.
func writeJSONAtomic(path string, v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "marshal", err
	}
	return writeFileAtomic(path, b)
}

// writeJSONAtomicWithRetry persists v as JSON via writeJSONAtomic. On failure
// it logs the failing stage with logPrefix and invokes rollback while holding
// mu (when non-nil) so dirty-flag stores can restore retry state.
func writeJSONAtomicWithRetry(path string, v any, logPrefix string, mu sync.Locker, rollback func()) bool {
	if op, err := writeJSONAtomic(path, v); err != nil {
		log.Printf("%s %s %s: %v", logPrefix, op, path, err)
		if rollback != nil {
			if mu != nil {
				mu.Lock()
				defer mu.Unlock()
			}
			rollback()
		}
		return false
	}
	return true
}
