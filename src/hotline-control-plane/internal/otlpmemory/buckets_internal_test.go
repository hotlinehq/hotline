package otlpmemory

import (
	"math"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

var _ = Describe("What a histogram counted", func() {
	It("is put together at the smaller scale of the two", func() {
		sut := forBuckets()

		sum := sut.Together(sut.Of(1, 0, 4, 1, 1, 1), sut.Of(0, 2, -1, 5))

		Expect(sum).To(Equal(sut.Of(0, 2, -1, 5, 0, 0, 2, 1)),
			"at scale 1 buckets 4, 5 and 6 go into 2, 2 and 3 at scale 0, and the zeros add up")
	})

	It("puts buckets below 1 into the wider bucket that holds them", func() {
		sut := forBuckets()

		sum := sut.Together(sut.Of(1, 0, -4, 1, 1), sut.Of(0, 0, 0, 1))

		Expect(sum).To(Equal(sut.Of(0, 0, -2, 2, 0, 1)), "at scale 1 buckets -4 and -3 both go into -2 at scale 0, as -1.5 rounds down")
	})

	It("is the other one when either counted nothing", func() {
		sut := forBuckets()
		some := sut.Of(0, 1, 3, 2)

		Expect(sut.Together(some, nil)).To(BeIdenticalTo(some))
		Expect(sut.Together(nil, some)).To(BeIdenticalTo(some))
		Expect(sut.Together(sut.Of(0, 1), some)).To(Equal(sut.Of(0, 2, 3, 2)), "one with only zeros")
		Expect(sut.Together(some, sut.Of(0, 1))).To(Equal(sut.Of(0, 2, 3, 2)))
		Expect(sut.Together(sut.Of(1, 1), sut.Of(0, 0))).To(Equal(sut.Of(0, 1)), "neither has buckets")
		Expect(sut.Together(sut.Of(0, 0, 0, 2), sut.Of(leastScale, 3))).To(Equal(sut.Of(0, 3, 0, 2)), "only zeros at the widest scale keep the other's scale")
		Expect(sut.GrewSince(sut.Of(0, 3, 0, 2), sut.Of(leastScale, 1))).To(Equal(sut.Of(0, 2, 0, 2)), "nor does an earlier count of only zeros")
	})

	It("gets wider buckets when two far apart would need too many", func() {
		sut := forBuckets()

		sum := sut.Together(sut.Of(20, 0, -60<<20, 1), sut.Of(20, 0, 60<<20, 1))

		Expect(sut.HowMany(sum)).To(BeNumerically("<=", mostBuckets))
		Expect(sut.Share(sum, 1)).To(BeNumerically("~", math.Exp2(60), math.Exp2(60)), "the top is still near 2 to the power 60")
	})

	It("since an earlier count of its series is what grew, or all of it when the series started again", func() {
		sut := forBuckets()
		now := sut.Of(0, 1, 2, 5, 0, 3)

		Expect(sut.GrewSince(now, sut.Of(0, 1, 2, 2, 0, 1))).To(Equal(sut.Of(0, 0, 2, 3, 0, 2)))
		Expect(sut.GrewSince(now, sut.Of(0, 2))).To(BeIdenticalTo(now), "fewer at zero")
		Expect(sut.GrewSince(now, sut.Of(0, 0, 2, 6))).To(BeIdenticalTo(now), "fewer in a bucket")
		Expect(sut.GrewSince(now, sut.Of(0, 0, 1, 1))).To(BeIdenticalTo(now), "a bucket it does not have")
		Expect(sut.GrewSince(now, sut.Of(0, 0, 1, 0, 0, 0, 1))).To(Equal(sut.Of(0, 1, 2, 5, 0, 2)), "an empty bucket it does not have is no bucket")
	})

	DescribeTable("finds a share of its values within the bounds of a bucket",
		func(counted *buckets, q, want float64) {
			Expect(forBuckets().Share(counted, q)).To(BeNumerically("~", want, 1e-9))
		},
		Entry("at zero", forBuckets().Of(0, 5, 0, 1), 0.5, 0.0),
		Entry("half way into a bucket from 1 to 2", forBuckets().Of(0, 0, 0, 2), 0.5, math.Sqrt2),
		Entry("in the last bucket, past empty ones", forBuckets().Of(0, 0, 0, 1, 0, 1), 0.95, 4*math.Pow(2, 0.9)),
		Entry("at its top when the last bucket is empty", forBuckets().Of(0, 0, 0, 1, 0), 1.0, 2.0),
		Entry("at a wide scale, where a bucket is huge but finite", forBuckets().Of(-6, 0, 0, 1), 1.0, math.Exp2(64)),
	)

	It("has no share when it counted nothing", func() {
		sut := forBuckets()

		Expect(sut.HasShare(nil)).To(BeFalse())
		Expect(sut.HasShare(sut.Of(0, 0, 0, 0))).To(BeFalse())
	})

	DescribeTable("is read from a point only when it fits",
		func(scale int32, offset int32, counts int, want bool) {
			Expect(forBuckets().Reads(scale, offset, counts)).To(Equal(want))
		},
		Entry("the proxy's own", int32(3), int32(-40), 160, true),
		Entry("a scale too fine", int32(mostScale+1), int32(0), 1, false),
		Entry("a scale too wide", int32(leastScale-1), int32(0), 1, false),
		Entry("too many buckets", int32(0), int32(0), mostBuckets+1, false),
		Entry("buckets past 2 to the power 64", int32(0), int32(60), 5, false),
		Entry("buckets below 2 to the power -64", int32(0), int32(-65), 1, false),
		Entry("an offset that would overflow", int32(0), int32(math.MaxInt32-2), 5, false),
		Entry("a bucket at a scale too wide for one", int32(leastScale), int32(0), 1, false),
		Entry("no bucket at the widest scale", int32(leastScale), int32(0), 0, true),
		Entry("no bucket, with an offset, at the widest scale", int32(leastScale), int32(5), 0, true),
		Entry("a bucket at the widest scale that has one", int32(-6), int32(0), 1, true),
	)

	It("is not read with values below 0", func() {
		sut := forBuckets()

		Expect(sut.ReadsWithNegative()).To(BeFalse())
	})
})

func forBuckets() *bucketsSUT { return &bucketsSUT{} }

// bucketsSUT makes what histograms counted, and works with them.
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

// Together is what both counted.
func (*bucketsSUT) Together(one, two *buckets) *buckets { return one.with(two) }

// GrewSince is what now counted after before did, of the same series.
func (*bucketsSUT) GrewSince(now, before *buckets) *buckets { return now.since(before) }

// HowMany is how many buckets it has.
func (*bucketsSUT) HowMany(counted *buckets) int { return len(counted.counts) }

// Share is the value that a share q of the values counted are at most.
func (*bucketsSUT) Share(counted *buckets, q float64) float64 {
	value, has := counted.quantile(q)
	Expect(has).To(BeTrue(), "a share")
	return value
}

// HasShare says whether it has a 95th percentile at all.
func (*bucketsSUT) HasShare(counted *buckets) bool {
	_, has := counted.quantile(0.95)
	return has
}

// Reads says whether a point at scale, with counts buckets of 1 from
// offset on, is read.
func (*bucketsSUT) Reads(scale, offset int32, counts int) bool {
	point := &metricspb.ExponentialHistogramDataPoint{Scale: scale, Positive: &metricspb.ExponentialHistogramDataPoint_Buckets{Offset: offset}}
	for range counts {
		point.Positive.BucketCounts = append(point.Positive.BucketCounts, 1)
	}
	_, read := bucketsOf(point)
	return read
}

// ReadsWithNegative says whether a point that counted a value below 0 is
// read.
func (*bucketsSUT) ReadsWithNegative() bool {
	_, read := bucketsOf(&metricspb.ExponentialHistogramDataPoint{Negative: &metricspb.ExponentialHistogramDataPoint_Buckets{BucketCounts: []uint64{1}}})
	return read
}
