package export_test

import (
	"syscall"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/export"
)

var _ = Describe("The system's processor time", func() {
	It("is the time this program used in its own code, and some time in the system", func() {
		sut := forSystemProcessorTime()

		user, system := sut.Read()

		Expect(user).To(BeNumerically(">", 0))
		Expect(user).To(BeNumerically("<=", sut.UsedInOwnCode()))
		Expect(system).To(BeNumerically(">=", 0))
	})
})

func forSystemProcessorTime() *systemProcessorTimeSUT {
	sut := &systemProcessorTimeSUT{}
	sut.work()
	return sut
}

// systemProcessorTimeSUT reads the processor time the proxy's code says
// the system gives, here for the test program the code runs in.
type systemProcessorTimeSUT struct{ sink int }

// work keeps the processor busy for a moment, so the program has used
// some of it in its own code.
func (sut *systemProcessorTimeSUT) work() {
	for start := time.Now(); time.Since(start) < 20*time.Millisecond; {
		sut.sink++
	}
}

func (*systemProcessorTimeSUT) Read() (user, system time.Duration) {
	return export.SystemProcessorTime()
}

// UsedInOwnCode is what the system says the program has used in its own
// code by now, read here without the proxy's code.
func (*systemProcessorTimeSUT) UsedInOwnCode() time.Duration {
	var usage syscall.Rusage
	Expect(syscall.Getrusage(syscall.RUSAGE_SELF, &usage)).To(Succeed())
	return time.Duration(usage.Utime.Nano())
}
