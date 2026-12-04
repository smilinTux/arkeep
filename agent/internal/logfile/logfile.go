// Package logfile writes the agent's log to a file with size-based rotation.
//
// A Windows service has no console and no journal, so the agent keeps its own
// log file. Nothing else owns its rotation: Writer renames the file to
// <name>.1 when the next write would take it past a size, shifts the older
// ones up (<name>.1 to <name>.2, and so on) and deletes the oldest.
package logfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// Defaults for callers that have no reason to choose.
const (
	DefaultMaxSize    int64 = 10 << 20 // bytes in the live file before it rotates
	DefaultMaxBackups       = 5        // rotated files kept next to it
)

// Writer is an io.Writer over a log file. It is safe for concurrent use, which
// the zap core needs.
type Writer struct {
	path       string
	maxSize    int64
	maxBackups int

	mu   sync.Mutex
	f    *os.File
	size int64
	// retryAt is the size from which a failed rotation is tried again. A
	// rotation fails on Windows while another process, such as a tail, holds
	// the file open without allowing a rename: the log then keeps growing
	// rather than losing lines, and rotates once the file can be moved.
	retryAt int64
}

// Open opens path for appending, creating it and its directory when needed.
// maxSize is the size in bytes after which the file rotates, maxBackups how
// many rotated files to keep (0 keeps none: the file is truncated instead).
func Open(path string, maxSize int64, maxBackups int) (*Writer, error) {
	if maxSize <= 0 {
		return nil, fmt.Errorf("logfile: max size must be positive, got %d", maxSize)
	}
	if maxBackups < 0 {
		return nil, fmt.Errorf("logfile: max backups cannot be negative, got %d", maxBackups)
	}
	w := &Writer{path: path, maxSize: maxSize, maxBackups: maxBackups}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("logfile: create directory: %w", err)
	}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Writer) open() error {
	f, err := os.OpenFile(w.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("logfile: open %s: %w", w.path, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("logfile: stat %s: %w", w.path, err)
	}
	w.f, w.size = f, info.Size()
	return nil
}

// Write appends p, rotating first when it would take the file past the
// maximum size. A single write larger than the maximum goes in whole, into a
// fresh file.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return 0, os.ErrClosed
	}
	if w.size > 0 && w.size+int64(len(p)) > w.maxSize && w.size >= w.retryAt {
		if err := w.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

// rotate moves the live file to <path>.1 and opens a new one. When the files
// cannot be moved it keeps the live file and schedules another attempt.
func (w *Writer) rotate() error {
	if err := w.f.Close(); err != nil {
		return fmt.Errorf("logfile: close %s: %w", w.path, err)
	}
	w.f = nil
	moved := w.shift() == nil
	if err := w.open(); err != nil {
		return err
	}
	if moved {
		w.retryAt = 0
	} else {
		w.retryAt = w.size + max(w.maxSize/2, 1)
	}
	return nil
}

// shift renames the files to make room, oldest first.
func (w *Writer) shift() error {
	if w.maxBackups == 0 {
		return os.Truncate(w.path, 0)
	}
	if err := os.Remove(w.backup(w.maxBackups)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for i := w.maxBackups - 1; i >= 1; i-- {
		if err := os.Rename(w.backup(i), w.backup(i+1)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Rename(w.path, w.backup(1))
}

func (w *Writer) backup(i int) string { return w.path + "." + strconv.Itoa(i) }

// Sync flushes the file to disk.
func (w *Writer) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	return w.f.Sync()
}

// Close closes the file. Later writes fail with os.ErrClosed.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}
