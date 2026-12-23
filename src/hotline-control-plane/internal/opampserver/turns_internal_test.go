package opampserver

import (
	"context"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// Hurry shortens how long a proxy has to read its config, and when it is sent it
// again.
func (s *Server) Hurry(sendTimeout, againAfter time.Duration) {
	s.sendTimeout, s.againAfter = sendTimeout, againAfter
}

var _ = Describe("The turn of a config", func() {
	It("comes once others of its organization went out, when they are too large together", func() {
		sut := forTurns()
		ends := sut.Takes("acme", 100<<20)

		Expect(sut.Waits("acme", 100<<20)).To(BeTrue())
		Expect(sut.Waits("hobby", 100<<20)).To(BeFalse(), "another organization has its own part")
		ends()
		Expect(sut.Waits("acme", 100<<20)).To(BeFalse())
	})

	It("comes once others went out, when those of all organizations are too large together", func() {
		sut := forTurns()
		ends := sut.Takes("a", 128<<20)
		for _, name := range []string{"b", "c", "d"} {
			sut.Takes(name, 128<<20)
		}

		Expect(sut.Waits("e", 1<<20)).To(BeTrue())
		ends()
		Expect(sut.Waits("e", 128<<20)).To(BeFalse())
	})

	It("comes at once for one without specs", func() {
		sut := forTurns()
		sut.Takes("acme", 128<<20)

		Expect(sut.Waits("acme", 10<<10)).To(BeFalse())
	})
})

// turnsSUT are the turns of organizations with names.
type turnsSUT struct {
	*turns

	ids map[string]uuid.UUID
}

func forTurns() turnsSUT { return turnsSUT{newTurns(), map[string]uuid.UUID{}} }

func (s turnsSUT) idOf(name string) uuid.UUID {
	if _, has := s.ids[name]; !has {
		s.ids[name] = uuid.NewV7()
	}
	return s.ids[name]
}

// Takes takes a turn that has to come at once, and gives what ends it.
func (s turnsSUT) Takes(name string, size int) func() {
	end, err := s.take(context.Background(), s.idOf(name), size)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return end
}

// Waits says whether a turn does not come soon. It ends one that does.
func (s turnsSUT) Waits(name string, size int) bool {
	soon, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	end, err := s.take(soon, s.idOf(name), size)
	if err == nil {
		end()
	}
	return err != nil
}
