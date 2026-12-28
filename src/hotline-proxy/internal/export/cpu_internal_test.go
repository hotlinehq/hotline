package export

import (
	"syscall"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Processor time", func() {
	It("is in seconds, the part under a second included", func() {
		sut := forProcessorTime()

		Expect(sut.SecondsOf(1_500_000_000)).To(Equal(1.5))
	})
})

func forProcessorTime() *processorTimeSUT { return &processorTimeSUT{} }

// processorTimeSUT turns the system's time values into seconds.
type processorTimeSUT struct{}

// SecondsOf is a time value of so many nanoseconds, in seconds. The value
// is made by the system's own call, as its fields differ between systems.
func (*processorTimeSUT) SecondsOf(nanoseconds int64) float64 {
	return seconds(syscall.NsecToTimeval(nanoseconds))
}
