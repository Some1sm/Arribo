package main

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
)

const atomicWriteBufSize = 64 * 1024

// errTrackingWriter records the first underlying write error so streaming
// encoders can distinguish I/O failures ("write") from encoding failures
// ("marshal").
type errTrackingWriter struct {
	w   io.Writer
	err error
}

func (tw *errTrackingWriter) Write(p []byte) (int, error) {
	n, err := tw.w.Write(p)
	if err != nil && tw.err == nil {
		tw.err = err
	}
	return n, err
}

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
		_ = os.Remove(tmp) // on a full disk the part written takes room
		return "write", err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "rename", err
	}
	return "", nil
}

// writeStreamAtomicOp creates parent directories (0o755), opens path+".tmp"
// (0o644), streams bytes via a 64 KiB bufio.Writer to writeFn, flushes, closes,
// and atomically renames it over path. On any failure after opening path+".tmp",
// the temporary file is closed and removed.
func writeStreamAtomicOp(path, encodeFailOp string, writeFn func(w io.Writer) error) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "mkdir", err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "write", err
	}
	tw := &errTrackingWriter{w: f}
	bw := bufio.NewWriterSize(tw, atomicWriteBufSize)
	if writeFn != nil {
		if err := writeFn(bw); err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
			if tw.err != nil {
				return "write", err
			}
			return encodeFailOp, err
		}
	}
	if err := bw.Flush(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return "write", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "write", err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "rename", err
	}
	return "", nil
}

// writeStreamAtomic streams bytes through a 64 KiB buffered writer into
// path+".tmp" and atomically renames it over path. It returns the failing
// operation stage ("mkdir", "write", or "rename") and error.
func writeStreamAtomic(path string, writeFn func(w io.Writer) error) (string, error) {
	return writeStreamAtomicOp(path, "write", writeFn)
}

// writeJSONAtomic writes v as JSON to path+".tmp", then atomically renames it
// over path. json.Encoder builds the whole document before it writes any.
// It returns the failing operation stage ("marshal", "mkdir", "write", or
// "rename") and error.
func writeJSONAtomic(path string, v any) (string, error) {
	return writeStreamAtomicOp(path, "marshal", func(w io.Writer) error {
		return json.NewEncoder(w).Encode(v)
	})
}

func runAtomicWithRetry(path string, writeOp func() (string, error), logPrefix string, mu sync.Locker, rollback func()) bool {
	if op, err := writeOp(); err != nil {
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

// writeStreamAtomicWithRetry persists streamed bytes via writeStreamAtomic. On
// failure it logs the failing stage with logPrefix and invokes rollback while
// holding mu (when non-nil) so dirty-flag stores can restore retry state.
func writeStreamAtomicWithRetry(path string, writeFn func(w io.Writer) error, logPrefix string, mu sync.Locker, rollback func()) bool {
	return runAtomicWithRetry(path, func() (string, error) {
		return writeStreamAtomic(path, writeFn)
	}, logPrefix, mu, rollback)
}

// writeJSONAtomicWithRetry persists v as JSON via writeJSONAtomic. On failure
// it logs the failing stage with logPrefix and invokes rollback while holding
// mu (when non-nil) so dirty-flag stores can restore retry state.
func writeJSONAtomicWithRetry(path string, v any, logPrefix string, mu sync.Locker, rollback func()) bool {
	return runAtomicWithRetry(path, func() (string, error) {
		return writeJSONAtomic(path, v)
	}, logPrefix, mu, rollback)
}

// keepUnreadable puts a file of saved figures that cannot be read aside, as
// <name>.unreadable, and says so: the next save would write over it, and what
// is in it may still be of use. An older one of the same name makes way.
func keepUnreadable(path string, err error) {
	kept := path + ".unreadable"
	if moved := os.Rename(path, kept); moved != nil {
		log.Printf("[Files] ERROR: %s cannot be read (%v) nor put aside (%v)", filepath.Base(path), err, moved)
		return
	}
	log.Printf("[Files] ERROR: %s cannot be read (%v). It is kept as %s and starts anew", filepath.Base(path), err, filepath.Base(kept))
}
