package speccheck

import (
	"testing"

	. "github.com/onsi/gomega"
)

// No file is known that makes the check panic, so this tests the part that
// catches it alone.
func TestAPanicOfACheckIsAnError(t *testing.T) {
	problems, err := caught(func() []string { panic("too deep") })

	g := NewWithT(t)
	g.Expect(problems).To(BeNil())
	g.Expect(err).To(And(MatchError(errPanic), MatchError(ContainSubstring("too deep"))))
}
