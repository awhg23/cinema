// Package logging provides a size-rotated file writer so a long-running
// service can never fill the disk with logs. Rotation keeps a fixed number of
// numbered backups (path.1 is the newest).
package logging

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// DefaultMaxBytes / DefaultBackups mirror the configuration defaults (8 MiB x 5).
const (
	DefaultMaxBytes = 8 << 20
	DefaultBackups  = 5
)

// RotatingWriter is an io.Writer that rotates the underlying file once it
// would exceed MaxBytes. It is safe for concurrent use.
type RotatingWriter struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	backups  int

	file *os.File
	size int64
}

// NewRotatingWriter opens (or creates) path and returns a writer that keeps at
// most backups rotated files. A backups value of 0 keeps only the current file.
func NewRotatingWriter(path string, maxBytes int64, backups int) (*RotatingWriter, error) {
	if path == "" {
		return nil, errors.New("logging: empty log path")
	}
	if maxBytes < 64<<10 {
		maxBytes = 64 << 10
	}
	if backups < 0 {
		backups = 0
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("logging: create log dir: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return nil, fmt.Errorf("logging: open log file: %w", err)
	}
	size := int64(0)
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}
	return &RotatingWriter{path: path, maxBytes: maxBytes, backups: backups, file: f, size: size}, nil
}

// Write implements io.Writer and rotates before appending when needed.
func (w *RotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		return 0, errors.New("logging: writer is closed")
	}
	// A single record larger than the limit is still written, otherwise the
	// caller would lose it; the next write triggers rotation.
	if w.size > 0 && w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// Close closes the current file.
func (w *RotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *RotatingWriter) rotateLocked() error {
	if err := w.file.Close(); err != nil {
		return fmt.Errorf("logging: close before rotate: %w", err)
	}
	w.file = nil

	if w.backups > 0 {
		// Drop the oldest backup, then shift path.N -> path.N+1.
		_ = os.Remove(fmt.Sprintf("%s.%d", w.path, w.backups))
		for i := w.backups - 1; i >= 1; i-- {
			src := fmt.Sprintf("%s.%d", w.path, i)
			dst := fmt.Sprintf("%s.%d", w.path, i+1)
			if _, err := os.Stat(src); err == nil {
				_ = os.Rename(src, dst)
			}
		}
		if err := os.Rename(w.path, w.path+".1"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("logging: rotate current file: %w", err)
		}
	} else if err := os.Remove(w.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("logging: drop current file: %w", err)
	}

	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return fmt.Errorf("logging: reopen after rotate: %w", err)
	}
	w.file = f
	w.size = 0
	return nil
}
