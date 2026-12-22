package speccheck

import (
	"testing"

	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/specs"
)

// No file is known that makes the check panic, so this tests the part that
// catches it alone.
func TestAPanicOfACheckIsAnError(t *testing.T) {
	result, err := caught(func() specs.Result { panic("too deep") })

	g := NewWithT(t)
	g.Expect(result).To(BeZero())
	g.Expect(err).To(And(MatchError(errPanic), MatchError(ContainSubstring("too deep"))))
}
