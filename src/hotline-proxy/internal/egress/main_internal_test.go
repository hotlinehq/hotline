package egress

import (
	"os"
	"testing"

	"hotline-proxy/internal/fuzzlog"
)

// TestMain keeps each fuzz worker's output in a file, so a crash says why
// (internal/fuzzlog). It does nothing outside a fuzz worker. It serves the
// address guard's fuzz test, which plain go test runs too.
func TestMain(m *testing.M) {
	fuzzlog.Capture()
	os.Exit(m.Run())
}
