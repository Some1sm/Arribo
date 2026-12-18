package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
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

type failingJSONMarshaler struct{}

func (failingJSONMarshaler) MarshalJSON() ([]byte, error) {
	return nil, errors.New("injected marshal error")
}

func TestWriteJSONAtomicStreamingLargePayloadAndMarshalCleanup(t *testing.T) {
	dir := t.TempDir()

	// Payload larger than atomicWriteBufSize (64 KiB) exercises bufio.Writer flushes.
	type largePayload struct {
		Items []string `json:"items"`
	}
	want := largePayload{Items: make([]string, 2000)}
	chunk := strings.Repeat("arribo-stream-json-", 6) // 114 bytes per item (~228 KiB total)
	for i := range want.Items {
		want.Items[i] = chunk
	}
	target := filepath.Join(dir, "large.json")
	if op, err := writeJSONAtomic(target, want); err != nil || op != "" {
		t.Fatalf("writeJSONAtomic large payload failed: op=%q err=%v", op, err)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if len(raw) <= atomicWriteBufSize {
		t.Fatalf("expected payload > %d bytes to exercise flush, got %d", atomicWriteBufSize, len(raw))
	}
	var got largePayload
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal large payload: %v", err)
	}
	if len(got.Items) != len(want.Items) || got.Items[0] != want.Items[0] || got.Items[len(got.Items)-1] != want.Items[len(want.Items)-1] {
		t.Fatalf("large payload mismatch after round-trip")
	}
	if _, err := os.Stat(target + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected no .tmp file after success, stat err=%v", err)
	}

	// Marshal failure occurring after >64 KiB has already flushed to .tmp still
	// returns "marshal" and removes .tmp without creating target.
	type partialFailPayload struct {
		Prefix []string             `json:"prefix"`
		Bad    failingJSONMarshaler `json:"bad"`
	}
	badTarget := filepath.Join(dir, "partial_bad.json")
	op, err := writeJSONAtomic(badTarget, partialFailPayload{Prefix: want.Items})
	if err == nil || op != "marshal" {
		t.Fatalf("expected marshal failure after flush, got op=%q err=%v", op, err)
	}
	if _, err := os.Stat(badTarget); !os.IsNotExist(err) {
		t.Fatalf("expected no target file on partial marshal failure, stat err=%v", err)
	}
	if _, err := os.Stat(badTarget + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected .tmp file removed on partial marshal failure, stat err=%v", err)
	}
}

func TestWriteStreamAtomicAndRetry(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex

	// Success path streaming >64 KiB.
	okPath := filepath.Join(dir, "nested", "stream.json")
	payload := bytes.Repeat([]byte("0123456789abcdef"), 6000) // 96 KiB
	rolledBack := false
	ok := writeStreamAtomicWithRetry(okPath, func(w io.Writer) error {
		_, err := w.Write(payload)
		return err
	}, "[TestStream]", &mu, func() {
		rolledBack = true
	})
	if !ok || rolledBack {
		t.Fatalf("expected stream success without rollback, ok=%v rolledBack=%v", ok, rolledBack)
	}
	got, err := os.ReadFile(okPath)
	if err != nil {
		t.Fatalf("read streamed file: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("streamed content mismatch: got %d bytes, want %d", len(got), len(payload))
	}
	if _, err := os.Stat(okPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected no .tmp file after stream success, stat err=%v", err)
	}

	// Write callback failure cleans up .tmp and invokes rollback under mu.
	errPath := filepath.Join(dir, "stream_err.json")
	dirty := false
	ok = writeStreamAtomicWithRetry(errPath, func(w io.Writer) error {
		if _, err := w.Write(payload); err != nil {
			return err
		}
		return errors.New("injected stream error")
	}, "[TestStream]", &mu, func() {
		if mu.TryLock() {
			mu.Unlock()
			t.Errorf("expected mutex to be held during rollback")
		}
		dirty = true
	})
	if ok || !dirty {
		t.Fatalf("expected stream failure with rollback, ok=%v dirty=%v", ok, dirty)
	}
	if _, err := os.Stat(errPath); !os.IsNotExist(err) {
		t.Fatalf("expected no target file on stream failure, stat err=%v", err)
	}
	if _, err := os.Stat(errPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected .tmp file removed on stream failure, stat err=%v", err)
	}

	// Rename failure cleans up .tmp and invokes rollback.
	targetDir := filepath.Join(dir, "stream_dir")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dirty = false
	ok = writeStreamAtomicWithRetry(targetDir, func(w io.Writer) error {
		_, err := io.WriteString(w, `{"ok":true}`)
		return err
	}, "[TestStream]", &mu, func() {
		dirty = true
	})
	if ok || !dirty {
		t.Fatalf("expected rename failure with rollback, ok=%v dirty=%v", ok, dirty)
	}
	if _, err := os.Stat(targetDir + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected .tmp file removed on rename failure, stat err=%v", err)
	}
}
