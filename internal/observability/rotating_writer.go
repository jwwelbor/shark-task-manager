package observability

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const (
	defaultLogMaxBytes     int64 = 10 * 1024 * 1024 // 10 MiB
	defaultLogMaxBackups         = 3
	defaultJSONLMaxBytes   int64 = 25 * 1024 * 1024 // 25 MiB
	defaultJSONLMaxBackups       = 3
)

// rotatingFileWriter is a mutex-protected append-only file writer that rotates
// its backing file to <path>.1 .. <path>.<maxBackups> when a write would push
// the active file past maxBytes.
type rotatingFileWriter struct {
	mu         sync.Mutex
	path       string
	maxBytes   int64
	maxBackups int
	file       *os.File
	size       int64
	closed     bool
}

func newRotatingFileWriter(path string, maxBytes int64, maxBackups int) (*rotatingFileWriter, error) {
	w := &rotatingFileWriter{
		path:       path,
		maxBytes:   maxBytes,
		maxBackups: maxBackups,
	}
	if err := w.openLocked(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingFileWriter) openLocked() error {
	f, err := os.OpenFile(w.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		// Best-effort close; return the primary stat error.
		_ = f.Close()
		return err
	}
	w.file = f
	w.size = info.Size()
	return nil
}

// Write appends p to the active log file, rotating first when the write would
// exceed maxBytes. Safe for concurrent callers.
func (w *rotatingFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return 0, os.ErrClosed
	}
	if w.file == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	if w.needsRotationLocked(len(p)) {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}

	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingFileWriter) needsRotationLocked(incoming int) bool {
	return w.maxBytes > 0 && w.size > 0 && w.size+int64(incoming) > w.maxBytes
}

func (w *rotatingFileWriter) rotateLocked() error {
	if w.file != nil {
		if err := w.file.Close(); err != nil {
			return err
		}
		w.file = nil
	}
	if w.maxBackups <= 0 {
		if err := removeIfExists(w.path); err != nil {
			return err
		}
		return w.openLocked()
	}

	if err := removeIfExists(backupPath(w.path, w.maxBackups)); err != nil {
		return err
	}
	for i := w.maxBackups; i >= 2; i-- {
		if err := renameIfExists(backupPath(w.path, i-1), backupPath(w.path, i)); err != nil {
			return err
		}
	}
	if err := renameIfExists(w.path, backupPath(w.path, 1)); err != nil {
		return err
	}
	return w.openLocked()
}

// Close closes the underlying file handle. Subsequent calls return os.ErrClosed.
func (w *rotatingFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return os.ErrClosed
	}
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func backupPath(base string, idx int) string {
	return fmt.Sprintf("%s.%d", filepath.Clean(base), idx)
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func renameIfExists(oldPath, newPath string) error {
	if err := os.Rename(oldPath, newPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
