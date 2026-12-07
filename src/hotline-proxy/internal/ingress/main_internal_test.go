package ingress

import (
	"os"
	"testing"

	"hotline-proxy/internal/fuzzlog"
)

// TestMain keeps each fuzz worker's output in a file, so a crash says why
// (internal/fuzzlog). It does nothing outside a fuzz worker. It has no build tag, so it
// serves the guard fuzz test, which plain go test runs, and the parsers' ones,
// built with the fuzz tag.
func TestMain(m *testing.M) {
	fuzzlog.Capture()
	os.Exit(m.Run())
}
