package export

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// A call's spans are one queued entry with the resource once, and the
// queue still counts spans (Peter, 2026-12-21).
var _ = Describe("Counting the spans of a queued entry", func() {
	sut := entrySUT{}

	It("counts each span of the call", func() {
		sut.forAnEntryOfSpans(3)
		Expect(sut.Spans()).To(Equal(3))
	})

	It("counts an entry it cannot read as one", func() {
		sut.forBytes([]byte{0xff})
		Expect(sut.Spans()).To(Equal(1))
	})

	It("counts an entry cut short as one", func() {
		sut.forAnEntryOfSpans(2)
		sut.cutOffTheLastByte()
		Expect(sut.Spans()).To(Equal(1))
	})
})

// entrySUT is one entry as the queue holds it.
type entrySUT struct{ entry []byte }

func (s *entrySUT) forAnEntryOfSpans(n int) {
	spans := make([][]byte, n)
	for i := range spans {
		spans[i] = []byte{0x0a, 0x01, byte(i)} // a span with one byte of trace id
	}
	s.entry = appendEntry(nil, resourceOf(nil), spans...)
}

func (s *entrySUT) forBytes(b []byte) { s.entry = b }

func (s *entrySUT) cutOffTheLastByte() { s.entry = s.entry[:len(s.entry)-1] }

func (s *entrySUT) Spans() int { return spansIn(s.entry) }
