package export

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	proxyconfig "hotline-proxy-config"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// ErrFolderTaken is a file exporter's folder that another proxy writes to.
var ErrFolderTaken = errors.New("export: the folder is in use by another proxy")

// The names in a file exporter's folder.
const (
	currentFile = "calls.jsonl"
	rotatedHead = "calls-"
	rotatedTail = ".jsonl"
	lockFile    = ".lock"
)

// fileWriter writes call lines to calls.jsonl in one folder, and starts a
// new file when the current one would pass its size: the old one is renamed
// after the time, gzipped, and the oldest beyond the count kept are
// deleted. A line is never split across files. The current file is never
// compressed, so it can be followed as it grows (Peter, 2026-11-11).
type fileWriter struct {
	// mu lets the records and the batch records be written apart.
	mu sync.Mutex
	e  proxyconfig.FileExporter
	// lock is held for as long as the writer lives, so a second proxy
	// cannot write to the same folder.
	lock *os.File
	// file is the current file, nil until the first write and after a
	// rotation that failed.
	file *os.File
	size int64
	// pending is the lines of one write, kept between writes.
	pending []byte
	// certificates are the two newest batch certificate lines written,
	// which every new file starts with, so each file holds the certificate
	// of its batches (Peter, 2026-12-04, Q3). Two, as a batch signed with
	// the key before may still come after the newest one.
	certificates [][]byte
	// repeated is how many bytes those lines take at the start of the
	// current file. They do not count toward its size, so a small file
	// still holds lines of its own (from the code review).
	repeated int64
	// queuedMu guards queued, apart from mu, so queuing a certificate
	// line never waits for a write.
	queuedMu sync.Mutex
	// queued are the batch certificate lines queued and not yet written.
	queued [][]byte
}

// queuedCertificate notes a batch certificate line on its way to the
// queue, so write knows it when it comes. A line sent again, as when the
// queue refused it, is noted once, so a queue that keeps refusing never
// grows the list (from the pull request review).
func (w *fileWriter) queuedCertificate(line []byte) {
	w.queuedMu.Lock()
	defer w.queuedMu.Unlock()
	if !slices.ContainsFunc(w.queued, func(queued []byte) bool { return bytes.Equal(queued, line) }) {
		w.queued = append(w.queued, line)
	}
}

// written notes a line as on its way to the file: a batch certificate line
// joins the ones every new file starts with, even when its write fails, so
// the files after it hold it.
func (w *fileWriter) written(line []byte) {
	w.queuedMu.Lock()
	defer w.queuedMu.Unlock()
	for i, queued := range w.queued {
		if bytes.Equal(queued, line) {
			w.queued = slices.Delete(w.queued, 0, i+1)
			// A record sent again is the same line.
			if n := len(w.certificates); n == 0 || !bytes.Equal(w.certificates[n-1], line) {
				w.certificates = append(w.certificates, queued)
				w.certificates = w.certificates[max(0, len(w.certificates)-2):]
			}
			return
		}
	}
}

// openFileWriter takes the folder's lock. The config has made the folder.
// The current file is opened by the first write.
func openFileWriter(e proxyconfig.FileExporter) (*fileWriter, error) {
	lock, err := os.OpenFile(filepath.Join(e.Path, lockFile), os.O_CREATE|os.O_RDWR, 0o640)
	if err != nil {
		return nil, err
	}
	if err := lockExclusive(lock); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("%w: %s", ErrFolderTaken, e.Path)
	}
	return &fileWriter{e: e, lock: lock}, nil
}

// write adds the lines, rotating first whenever the next line would take
// the file past its size. A current file that is gone or was moved away,
// for example when someone deleted the folder or rotated the file
// themselves, is opened again: writing on would lose the lines in a file
// nobody can see. The lines of a write that failed are lost, and counted
// by the queue.
func (w *fileWriter) write(lines [][]byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil && !w.inPlace() {
		_ = w.file.Close()
		w.file = nil
	}
	if w.file == nil {
		if err := w.open(); err != nil {
			// The lines are lost, but a certificate among them still
			// starts the files after them (from the code review).
			for _, line := range lines {
				w.written(line)
			}
			return err
		}
	}
	var errs error
	for _, line := range lines {
		waiting := w.size + int64(len(w.pending)) - w.repeated
		if waiting > 0 && waiting+int64(len(line)) > w.e.MaxFileSize {
			errs = errors.Join(errs, w.flush(), w.rotate())
		}
		w.pending = append(w.pending, line...)
		w.written(line)
	}
	return errors.Join(errs, w.flush())
}

// open opens the current file, to add to it, making the folder again if it
// went away.
func (w *fileWriter) open() error {
	// A folder that cannot be made shows in the open below.
	_ = os.MkdirAll(w.e.Path, 0o750)
	f, err := os.OpenFile(filepath.Join(w.e.Path, currentFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	w.file = f
	// A file just opened always knows its end.
	w.size, _ = f.Seek(0, io.SeekEnd)
	// A new file starts with the newest batch certificate lines.
	w.repeated = 0
	if w.size == 0 {
		for _, line := range w.certificates {
			w.pending = append(w.pending, line...)
			w.repeated += int64(len(line))
		}
	}
	return nil
}

// inPlace says the open file is still the current file in the folder.
func (w *fileWriter) inPlace() bool {
	open, _ := w.file.Stat()
	named, err := os.Stat(filepath.Join(w.e.Path, currentFile))
	return err == nil && os.SameFile(open, named)
}

// flush writes the pending lines in one go. Without a current file, after
// a rotation that failed, the write fails and the lines are lost.
func (w *fileWriter) flush() error {
	n, err := w.file.Write(w.pending)
	w.size += int64(n)
	w.pending = w.pending[:0]
	return err
}

// rotate renames the current file after the time, gzips it when set,
// deletes the oldest rotated files beyond the count kept, and opens a new
// current file. The time is to the nanosecond, so two rotations never
// share a name.
func (w *fileWriter) rotate() error {
	current := filepath.Join(w.e.Path, currentFile)
	name := filepath.Join(w.e.Path, rotatedHead+time.Now().UTC().Format("20060102T150405.000000000Z")+rotatedTail)
	return steps(
		func() error {
			err := w.file.Close()
			w.file = nil
			return err
		},
		func() error { return os.Rename(current, name) },
		func() error { return w.compress(name) },
		w.prune,
		w.open,
	)
}

// steps runs each step in turn, until one fails.
func steps(all ...func() error) error {
	for _, step := range all {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// compress gzips a rotated file, when the exporter says so.
func (w *fileWriter) compress(name string) error {
	if !w.e.Gzip {
		return nil
	}
	return gzipFile(name)
}

// gzipFile compresses a rotated file next to it and removes the plain one.
// The gzipped file appears only once it is whole.
func gzipFile(name string) error {
	var in, out *os.File
	partial := name + ".gz.partial"
	err := steps(
		func() (err error) {
			in, err = os.Open(name)
			return err
		},
		func() (err error) {
			out, err = os.OpenFile(partial, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
			return err
		},
		func() error {
			zw := gzip.NewWriter(out)
			_, err := io.Copy(zw, in)
			return errors.Join(err, zw.Close(), out.Close())
		},
		func() error { return os.Rename(partial, name+".gz") },
		func() error { return os.Remove(name) },
	)
	// Closing a file that never opened, or removing one that is gone,
	// changes nothing.
	_ = in.Close()
	_ = os.Remove(partial)
	return err
}

// prune deletes the oldest rotated files beyond the count kept. Their names
// hold the time they were rotated, so the oldest sort first. A folder that
// cannot be read is pruned at the next rotation.
func (w *fileWriter) prune() error {
	entries, _ := os.ReadDir(w.e.Path)
	var rotated []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, rotatedHead) && (strings.HasSuffix(name, rotatedTail) || strings.HasSuffix(name, rotatedTail+".gz")) {
			rotated = append(rotated, name)
		}
	}
	slices.Sort(rotated)
	var errs []error
	for len(rotated) > w.e.MaxFiles {
		errs = append(errs, os.Remove(filepath.Join(w.e.Path, rotated[0])))
		rotated = rotated[1:]
	}
	return errors.Join(errs...)
}

// close closes the current file, if one is open, and lets go of the
// folder. Every line was written with its own write, so closing loses
// nothing.
func (w *fileWriter) close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.file.Close()
	return w.lock.Close()
}
