package export

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// A warning about lost items comes at most once a minute while the proxy
// runs, so the log is not flooded, and always on the last send, so no
// loss goes unreported. The minute cannot be waited for from outside, so
// the test hands each check its moment (found by mutation testing,
// docs/decisions/mutation.md).
var _ = Describe("Warning about lost items", func() {
	sut := dropsSUT{}

	BeforeEach(func() { sut.forNoDrops() })

	It("says nothing while nothing is lost, even on the last send", func() {
		Expect(sut.WarnsAt(0, false)).To(BeFalse())
		Expect(sut.WarnsAt(0, true)).To(BeFalse())
	})

	It("warns about the first loss at once", func() {
		sut.Lose()
		Expect(sut.WarnsAt(0, false)).To(BeTrue())
	})

	It("waits a minute before the next warning", func() {
		sut.Lose()
		Expect(sut.WarnsAt(0, false)).To(BeTrue())
		sut.Lose()
		Expect(sut.WarnsAt(time.Minute-time.Nanosecond, false)).To(BeFalse())
		Expect(sut.WarnsAt(time.Minute, false)).To(BeTrue())
	})

	It("warns on the last send, however soon after the last warning", func() {
		sut.Lose()
		Expect(sut.WarnsAt(0, false)).To(BeTrue())
		sut.Lose()
		Expect(sut.WarnsAt(time.Second, true)).To(BeTrue())
	})
})

// A busy collector is tried again after about a second, then half as
// long again each time, at most every few seconds. No scenario keeps a
// collector busy long enough to see the waits grow (found by mutation
// testing).
var _ = Describe("Waiting to try a busy collector again", func() {
	sut := retrySUT{}

	It("waits a second, then half as long again each time, up to 5 seconds", func() {
		Expect(sut.Waits(5)).To(Equal([]time.Duration{
			time.Second, 1500 * time.Millisecond, 2250 * time.Millisecond, 3375 * time.Millisecond, 5 * time.Second,
		}))
	})
})

// retrySUT is the wait before each try of a busy collector.
type retrySUT struct{}

// Waits are the waits before the first n tries again, one after another.
func (retrySUT) Waits(n int) []time.Duration {
	var waits []time.Duration
	var wait time.Duration
	for range n {
		wait = nextWait(wait)
		waits = append(waits, wait)
	}
	return waits
}

// dropsSUT is the count of lost items between warnings, checked at
// moments counted from a fixed start.
type dropsSUT struct {
	drops drops
	start time.Time
}

// forNoDrops is a count with nothing lost yet.
func (s *dropsSUT) forNoDrops() {
	s.drops = drops{}
	s.start = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
}

// Lose counts one more lost item.
func (s *dropsSUT) Lose() { s.drops.count++ }

// WarnsAt says whether a warning is due the given time after the start,
// on the last send or not.
func (s *dropsSUT) WarnsAt(after time.Duration, last bool) bool {
	return s.drops.due(last, s.start.Add(after))
}
