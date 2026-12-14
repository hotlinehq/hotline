package proxy_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"hotline-proxy/internal/fuzzlog"
)

// keptInputs is how many of the last inputs a fuzz worker keeps.
const keptInputs = 1000

// lastInputs is the last keptInputs inputs a fuzz test sent the proxy,
// oldest first, each as a file Go's fuzzing reads. A failing input alone
// did not bring a failure back: the proxy was slow over 3 bytes it takes a
// millisecond over, so the inputs before it may have left it in a bad
// state (fuzz run of 2026-12-14). A worker that fails writes them out once,
// so they can be sent again in the same order (docs/decisions/fuzzing.md).
type lastInputs struct {
	mu sync.Mutex
	// ring holds the inputs; next is where the next one goes, over the
	// oldest once all are taken, so a dropped input is let go at once.
	ring    [keptInputs][]byte
	next    int
	full    bool
	written bool
}

// remember keeps one input, the fuzz function's arguments after t, and
// writes the inputs kept so far when this input fails.
func (l *lastInputs) remember(t *testing.T, args ...any) {
	t.Helper()
	l.add(corpusFile(args))
	t.Cleanup(func() {
		if t.Failed() {
			l.keepFor(t)
		}
	})
}

func (l *lastInputs) add(file []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ring[l.next] = file
	l.next = (l.next + 1) % keptInputs
	l.full = l.full || l.next == 0
}

// keepFor writes the kept inputs of t's fuzz test into a folder next to
// this worker's log. It does nothing outside a fuzz worker with a log
// folder.
func (l *lastInputs) keepFor(t *testing.T) {
	logFile, ok := fuzzlog.Path(os.Args, os.Getenv("HOTLINE_FUZZ_LOGS"), os.Getpid())
	if !ok {
		return
	}
	dir := filepath.Join(strings.TrimSuffix(filepath.Base(logFile), filepath.Ext(logFile))+"-inputs", strings.Split(t.Name(), "/")[0])
	n, err := l.writeOnce(filepath.Dir(logFile), dir)
	if err != nil {
		t.Logf("cannot keep the last inputs: %v", err)
	}
	if n > 0 {
		t.Logf("the last %d inputs are in %s", n, filepath.Join(filepath.Dir(logFile), dir))
	}
}

// writeOnce writes the kept inputs, oldest first, as files numbered from
// 0001 in dir inside folder, and says how many it wrote. Only the first
// call writes: Go then shrinks the failing input, which sends more inputs
// that say nothing of how the proxy got there.
func (l *lastInputs) writeOnce(folder, dir string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.written {
		return 0, nil
	}
	l.written = true
	// The folder is the workflow's own: os.Root keeps every file inside it.
	root, err := os.OpenRoot(folder)
	if err != nil {
		return 0, err
	}
	defer func() { _ = root.Close() }()
	if err := root.MkdirAll(dir, 0o750); err != nil {
		return 0, err
	}
	files := l.ring[:l.next]
	if l.full {
		files = append(slices.Clone(l.ring[l.next:]), l.ring[:l.next]...)
	}
	for i, file := range files {
		if err := root.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d", i+1)), file, 0o600); err != nil {
			return i, err
		}
	}
	return len(files), nil
}

// corpusFile writes args the way Go's fuzzing writes an input to
// testdata/fuzz, so a kept input can be put there and run again.
func corpusFile(args []any) []byte {
	var b strings.Builder
	b.WriteString("go test fuzz v1\n")
	for _, a := range args {
		switch v := a.(type) {
		case []byte:
			fmt.Fprintf(&b, "[]byte(%q)\n", v)
		case string:
			fmt.Fprintf(&b, "string(%q)\n", v)
		case uint8:
			fmt.Fprintf(&b, "byte(%q)\n", v)
		default:
			fmt.Fprintf(&b, "%T(%v)\n", v, v)
		}
	}
	return []byte(b.String())
}
