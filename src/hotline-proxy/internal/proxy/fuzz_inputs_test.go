package proxy_test

import (
	"fmt"
	"os"
	"path/filepath"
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
	mu      sync.Mutex
	files   [][]byte
	written bool
}

// remember keeps one input, the fuzz function's arguments after t, and
// writes the inputs kept so far when this input fails.
func (l *lastInputs) remember(t *testing.T, args ...any) {
	t.Helper()
	l.add(corpusFile(args))
	t.Cleanup(func() {
		if t.Failed() {
			l.write(t)
		}
	})
}

func (l *lastInputs) add(file []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.files) == keptInputs {
		l.files = l.files[1:]
	}
	l.files = append(l.files, file)
}

// write puts the kept inputs in a folder next to this worker's log,
// numbered in the order they were sent. It does nothing outside a fuzz
// worker with a log folder, and after the first time: Go then shrinks the
// failing input, which sends more inputs that say nothing of how the
// proxy got there.
func (l *lastInputs) write(t *testing.T) {
	l.mu.Lock()
	defer l.mu.Unlock()
	logFile, ok := fuzzlog.Path(os.Args, os.Getenv("HOTLINE_FUZZ_LOGS"), os.Getpid())
	if !ok || l.written {
		return
	}
	l.written = true
	// The folder is the workflow's own: os.Root keeps every file inside it.
	logs, err := os.OpenRoot(filepath.Dir(logFile))
	if err != nil {
		t.Logf("cannot keep the last inputs: %v", err)
		return
	}
	defer func() { _ = logs.Close() }()
	dir := filepath.Join(strings.TrimSuffix(filepath.Base(logFile), filepath.Ext(logFile))+"-inputs", strings.Split(t.Name(), "/")[0])
	if err := logs.MkdirAll(dir, 0o750); err != nil {
		t.Logf("cannot keep the last inputs: %v", err)
		return
	}
	for i, file := range l.files {
		if err := logs.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d", i+1)), file, 0o600); err != nil {
			t.Logf("cannot keep the last inputs: %v", err)
			return
		}
	}
	t.Logf("the last %d inputs are in %s", len(l.files), filepath.Join(logs.Name(), dir))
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
