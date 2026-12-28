package otlpmemory

import (
	"math"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("What a histogram counted", func() {
	It("is put together at the smaller scale of the two", func() {
		sut := forBuckets()

		sum := sut.Of(1, 0, 4, 1, 1, 1).with(sut.Of(0, 2, -1, 5))

		Expect(sum).To(Equal(sut.Of(0, 2, -1, 5, 0, 0, 2, 1)),
			"at scale 1 buckets 4, 5 and 6 go into 2, 2 and 3 at scale 0, and the zeros add up")
	})

	It("is the other one when either counted nothing", func() {
		sut := forBuckets()
		some := sut.Of(0, 1, 3, 2)

		Expect(some.with(nil)).To(BeIdenticalTo(some))
		Expect((*buckets)(nil).with(some)).To(BeIdenticalTo(some))
		Expect(sut.Of(0, 1).with(some)).To(Equal(sut.Of(0, 2, 3, 2)), "one with only zeros")
		Expect(some.with(sut.Of(0, 1))).To(Equal(sut.Of(0, 2, 3, 2)))
		Expect(sut.Of(1, 1).at(0)).To(Equal(sut.Of(0, 1)), "no buckets to go wider")
	})

	It("since an earlier count of its series is what grew, or all of it when the series started again", func() {
		sut := forBuckets()
		now := sut.Of(0, 1, 2, 5, 0, 3)

		Expect(now.since(sut.Of(0, 1, 2, 2, 0, 1))).To(Equal(sut.Of(0, 0, 2, 3, 0, 2)))
		Expect(now.since(sut.Of(0, 2))).To(BeIdenticalTo(now), "fewer at zero")
		Expect(now.since(sut.Of(0, 0, 2, 6))).To(BeIdenticalTo(now), "fewer in a bucket")
		Expect(now.since(sut.Of(0, 0, 1, 1))).To(BeIdenticalTo(now), "a bucket it does not have")
		Expect(now.since(sut.Of(0, 0, 1, 0, 0, 0, 1))).To(Equal(sut.Of(0, 1, 2, 5, 0, 2)), "an empty bucket it does not have is no bucket")
	})

	DescribeTable("finds a share of its values within the bounds of a bucket",
		func(counted *buckets, q, want float64) {
			value, has := counted.quantile(q)

			Expect(has).To(BeTrue())
			Expect(value).To(BeNumerically("~", want, 1e-9))
		},
		Entry("at zero", forBuckets().Of(0, 5, 0, 1), 0.5, 0.0),
		Entry("half way into a bucket from 1 to 2", forBuckets().Of(0, 0, 0, 2), 0.5, math.Sqrt2),
		Entry("in the last bucket, past empty ones", forBuckets().Of(0, 0, 0, 1, 0, 1), 0.95, 4*math.Pow(2, 0.9)),
		Entry("at its top when the last bucket is empty", forBuckets().Of(0, 0, 0, 1, 0), 1.0, 2.0),
	)

	It("has no share when it counted nothing", func() {
		_, has := (*buckets)(nil).quantile(0.95)
		Expect(has).To(BeFalse())

		_, has = forBuckets().Of(0, 0, 0, 0).quantile(0.95)
		Expect(has).To(BeFalse())
	})
})

func forBuckets() *bucketsSUT { return &bucketsSUT{} }

// bucketsSUT makes what histograms counted.
type bucketsSUT struct{}

// Of is what a histogram at scale counted: zero at zero, then the counts
// from bucket offset on.
func (*bucketsSUT) Of(scale int32, zero uint64, offsetAndCounts ...int) *buckets {
	counted := &buckets{scale: scale, zero: zero}
	if len(offsetAndCounts) > 0 {
		counted.offset = int32(offsetAndCounts[0]) //nolint:gosec // small numbers.
		for _, count := range offsetAndCounts[1:] {
			counted.counts = append(counted.counts, uint64(count)) //nolint:gosec // as above.
		}
	}
	return counted
}
