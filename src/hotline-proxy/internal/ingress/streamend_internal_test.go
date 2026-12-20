package ingress

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/tap"
)

// When the proxy cuts the vendor off, as its silence timer does, at the
// moment the vendor ends its stream whole, whichever comes first wins
// (streamed-responses decision 18). A stream the cut won is cut, so a
// stream item it left open is no item: only a stream ended whole hands it
// on (from the pull request's review). Which comes first is a race no test
// at the proxy's edges can order, so this test drives the two ends itself.
var _ = Describe("The end of a stream the proxy cut", func() {
	sut := streamEndSUT{}

	It("hands on a stream item left open when the vendor ended the stream first", func() {
		sut.forStreamWithOpenItem()
		sut.VendorEndsWhole()
		sut.ProxyCutsVendor()
		Expect(sut.Cut()).To(BeFalse())
		Expect(sut.Items()).To(Equal(1))
	})

	It("drops a stream item left open when the proxy cut the vendor first", func() {
		sut.forStreamWithOpenItem()
		sut.ProxyCutsVendor()
		sut.VendorEndsWhole()
		Expect(sut.Cut()).To(BeTrue())
		Expect(sut.Items()).To(Equal(0))
	})
})

// streamEndSUT is a call whose JSON Lines stream has passed one line with
// no line feed yet, so its last stream item is open.
type streamEndSUT struct {
	c     *call
	items int
}

func (s *streamEndSUT) forStreamWithOpenItem() {
	s.items = 0
	s.c = &call{cancel: func() {}}
	s.c.stream = &responseStream{c: s.c, read: tap.NewStreamItemReader("application/jsonl", func(tap.StreamItem) { s.items++ })}
	s.c.stream.read.Pass([]byte(`{"n":1}`), time.Now())
}

func (s *streamEndSUT) VendorEndsWhole() { s.c.stream.EndedWhole() }

func (s *streamEndSUT) ProxyCutsVendor() { s.c.cutVendor() }

// Cut says the stream record would say cut.
func (s *streamEndSUT) Cut() bool {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	return s.c.vendorCut
}

// Items is how many stream items the stream handed on.
func (s *streamEndSUT) Items() int { return s.items }
