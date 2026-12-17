package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestWriteFileAtomicSuccess(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "nested", "sub", "data.json")
	want := []byte(`{"ok":true}`)

	op, err := writeFileAtomic(target, want)
	if err != nil || op != "" {
		t.Fatalf("writeFileAtomic failed: op=%q err=%v", op, err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := os.Stat(target + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected no .tmp file after success, stat err=%v", err)
	}
}

func TestWriteFileAtomicMkdirFailure(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(blocker, "child.json")

	op, err := writeFileAtomic(target, []byte("data"))
	if err == nil || op != "mkdir" {
		t.Fatalf("expected mkdir failure, got op=%q err=%v", op, err)
	}
}

func TestWriteFileAtomicWriteFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "data.json")
	// Making target+".tmp" an existing directory forces os.WriteFile to fail.
	if err := os.MkdirAll(target+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}

	op, err := writeFileAtomic(target, []byte("data"))
	if err == nil || op != "write" {
		t.Fatalf("expected write failure, got op=%q err=%v", op, err)
	}
}

func TestWriteFileAtomicRenameFailureCleansTmp(t *testing.T) {
	dir := t.TempDir()
	targetDir := filepath.Join(dir, "target_is_dir")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}

	op, err := writeFileAtomic(targetDir, []byte("data"))
	if err == nil || op != "rename" {
		t.Fatalf("expected rename failure, got op=%q err=%v", op, err)
	}
	if _, statErr := os.Stat(targetDir + ".tmp"); !os.IsNotExist(statErr) {
		t.Fatalf("expected orphaned .tmp file to be removed on rename failure, stat err=%v", statErr)
	}
}

func TestWriteJSONAtomicSuccessAndMarshalFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "sub", "payload.json")

	type sample struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	want := sample{Name: "arribo", Count: 7}
	if op, err := writeJSONAtomic(target, want); err != nil || op != "" {
		t.Fatalf("writeJSONAtomic failed: op=%q err=%v", op, err)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	var got sample
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if _, err := os.Stat(target + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected no .tmp file after success, stat err=%v", err)
	}

	// Unmarshalable value returns "marshal" and creates neither target nor .tmp.
	badTarget := filepath.Join(dir, "bad.json")
	op, err := writeJSONAtomic(badTarget, make(chan int))
	if err == nil || op != "marshal" {
		t.Fatalf("expected marshal failure, got op=%q err=%v", op, err)
	}
	if _, err := os.Stat(badTarget); !os.IsNotExist(err) {
		t.Fatalf("expected no target file on marshal failure, stat err=%v", err)
	}
	if _, err := os.Stat(badTarget + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected no .tmp file on marshal failure, stat err=%v", err)
	}
}

func TestWriteJSONAtomicWithRetryRollback(t *testing.T) {
	dir := t.TempDir()

	// Success path: rollback is not called.
	var mu sync.Mutex
	dirty := false
	lastSave := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	rolledBack := false
	okPath := filepath.Join(dir, "ok.json")
	if ok := writeJSONAtomicWithRetry(okPath, map[string]int{"a": 1}, "[TestStore]", &mu, func() {
		rolledBack = true
		dirty = true
		lastSave = time.Time{}
	}); !ok {
		t.Fatalf("expected writeJSONAtomicWithRetry to succeed")
	}
	if rolledBack || dirty || lastSave.IsZero() {
		t.Fatalf("unexpected rollback on success: rolledBack=%v dirty=%v lastSave=%v", rolledBack, dirty, lastSave)
	}

	// Rename failure path: rollback runs under mu and orphaned .tmp is cleaned up.
	targetDir := filepath.Join(dir, "existing_dir")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	prevSave := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ok := writeJSONAtomicWithRetry(targetDir, map[string]int{"a": 2}, "[TestStore]", &mu, func() {
		if mu.TryLock() {
			mu.Unlock()
			t.Errorf("expected mutex to be held during rollback")
		}
		dirty = true
		lastSave = prevSave
	})
	if ok {
		t.Fatalf("expected writeJSONAtomicWithRetry to return false on rename failure")
	}
	if !dirty || !lastSave.Equal(prevSave) {
		t.Fatalf("expected rollback state dirty=true lastSave=%v, got dirty=%v lastSave=%v", prevSave, dirty, lastSave)
	}
	if _, err := os.Stat(targetDir + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected orphaned .tmp file to be removed on rename failure, stat err=%v", err)
	}

	// Mkdir failure path: rollback resets dirty and zero timestamp.
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirty = false
	ok = writeJSONAtomicWithRetry(filepath.Join(blocker, "store.json"), map[string]int{"a": 3}, "[TestStore]", &mu, func() {
		dirty = true
		lastSave = time.Time{}
	})
	if ok {
		t.Fatalf("expected writeJSONAtomicWithRetry to return false on mkdir failure")
	}
	if !dirty || !lastSave.IsZero() {
		t.Fatalf("expected rollback state dirty=true lastSave=zero, got dirty=%v lastSave=%v", dirty, lastSave)
	}
}
