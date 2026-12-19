package exponential_test

import (
	"math"
	"math/big"
	"math/rand/v2"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/exponential"
)

// The cases come from the OpenTelemetry Go SDK's exponential histogram
// tests (sdk/metric/internal/aggregate/exponential_histogram_test.go,
// v1.48.0) and from Lightstep's go-expohisto (mapping/exponent,
// mapping/logarithm and structure), both Apache 2.0 (Peter, 2026-12-19,
// Q14). Only values of zero or more are counted, so their cases for
// values below zero keep only their positive half. Where the two
// disagree, on values below the smallest normal float64 and on a
// histogram too small for its values, the SDK's answer is kept: it is the
// library the proxy's other metrics use.

const (
	// smallestNormal is the smallest normal float64, 2^-1022.
	smallestNormal = 0x1p-1022
	// largestIndexBase is one more than the largest binary exponent of a
	// float64, 1024.
	largestIndexBase = 1024
)

var _ = Describe("Which bucket a value lands in", func() {
	Context("at scale 0, where each bucket is one power of two", func() {
		It("puts each value in the bucket below its power of two, with an exact power of two at its bucket's top", func() {
			sut := forHistogramAt(0)
			Expect(sut.IndexOf(math.MaxFloat64)).To(Equal(1023))
			Expect(sut.IndexOf(0x1p+1023)).To(Equal(1022))
			Expect(sut.IndexOf(0x1.1p+1023)).To(Equal(1023))
			Expect(sut.IndexOf(0x1p+1022)).To(Equal(1021))
			Expect(sut.IndexOf(0x1.1p+1022)).To(Equal(1022))
			Expect(sut.IndexOf(0x1p-1022)).To(Equal(-1023))
			Expect(sut.IndexOf(0x1.1p-1022)).To(Equal(-1022))
			Expect(sut.IndexOf(0x1p-1021)).To(Equal(-1022))
			Expect(sut.IndexOf(0x1.1p-1021)).To(Equal(-1021))
			Expect(sut.IndexOf(4)).To(Equal(1))
			Expect(sut.IndexOf(3)).To(Equal(1))
			Expect(sut.IndexOf(2)).To(Equal(0))
			Expect(sut.IndexOf(1.5)).To(Equal(0))
			Expect(sut.IndexOf(1)).To(Equal(-1))
			Expect(sut.IndexOf(0.75)).To(Equal(-1))
			Expect(sut.IndexOf(0.51)).To(Equal(-1))
			Expect(sut.IndexOf(0.5)).To(Equal(-2))
			Expect(sut.IndexOf(0.26)).To(Equal(-2))
			Expect(sut.IndexOf(0.25)).To(Equal(-3))
			Expect(sut.IndexOf(0.126)).To(Equal(-3))
			Expect(sut.IndexOf(0.125)).To(Equal(-4))
		})

		It("gives a value below the smallest normal float64 its own bucket, as the SDK does", func() {
			sut := forHistogramAt(0)
			// go-expohisto puts every such value in -1023, the bucket of
			// 2^-1022; the SDK reads its true exponent.
			Expect(sut.IndexOf(math.SmallestNonzeroFloat64)).To(Equal(-1075))
		})
	})

	Context("at scale -1, where each bucket is two powers of two", func() {
		It("joins every two buckets of scale 0", func() {
			sut := forHistogramAt(-1)
			Expect(sut.IndexOf(17)).To(Equal(2))
			Expect(sut.IndexOf(16)).To(Equal(1))
			Expect(sut.IndexOf(15)).To(Equal(1))
			Expect(sut.IndexOf(9)).To(Equal(1))
			Expect(sut.IndexOf(8)).To(Equal(1))
			Expect(sut.IndexOf(5)).To(Equal(1))
			Expect(sut.IndexOf(4)).To(Equal(0))
			Expect(sut.IndexOf(3)).To(Equal(0))
			Expect(sut.IndexOf(2)).To(Equal(0))
			Expect(sut.IndexOf(1.5)).To(Equal(0))
			Expect(sut.IndexOf(1)).To(Equal(-1))
			Expect(sut.IndexOf(0.75)).To(Equal(-1))
			Expect(sut.IndexOf(0.5)).To(Equal(-1))
			Expect(sut.IndexOf(0.25)).To(Equal(-2))
			Expect(sut.IndexOf(0.20)).To(Equal(-2))
			Expect(sut.IndexOf(0.13)).To(Equal(-2))
			Expect(sut.IndexOf(0.125)).To(Equal(-2))
			Expect(sut.IndexOf(0.10)).To(Equal(-2))
			Expect(sut.IndexOf(0.0625)).To(Equal(-3))
			Expect(sut.IndexOf(0.06)).To(Equal(-3))
		})
	})

	Context("at scale -4, where each bucket is sixteen powers of two", func() {
		It("puts the powers of two in the buckets of 2^16, 2^32 and so on", func() {
			sut := forHistogramAt(-4)
			for value, index := range map[float64]int{
				0x1: -1, 0x10: 0, 0x100: 0, 0x1000: 0, 0x10000: 0,
				0x100000: 1, 0x1000000: 1, 0x10000000: 1, 0x100000000: 1,
				0x1000000000: 2, 0x10000000000: 2, 0x100000000000: 2, 0x1000000000000: 2,
				0x10000000000000: 3, 0x100000000000000: 3, 0x1000000000000000: 3, 0x10000000000000000: 3,
				0x100000000000000000: 4, 0x1000000000000000000: 4, 0x10000000000000000000: 4, 0x100000000000000000000: 4,
				0x1000000000000000000000: 5,
				1 / float64(0x10):        -1, 1 / float64(0x100): -1, 1 / float64(0x1000): -1,
				1 / float64(0x10000): -2, 1 / float64(0x100000): -2, 1 / float64(0x1000000): -2, 1 / float64(0x10000000): -2,
				1 / float64(0x100000000): -3, 1 / float64(0x1000000000): -3, 1 / float64(0x10000000000): -3, 1 / float64(0x100000000000): -3,
				1 / float64(0x1000000000000): -4, 1 / float64(0x10000000000000): -4, 1 / float64(0x100000000000000): -4, 1 / float64(0x1000000000000000): -4,
				1 / float64(0x10000000000000000): -5, 1 / float64(0x100000000000000000): -5,
				0x1.FFFFFFFFFFFFFp1023: 63, 0x1p1023: 63, 0x1p1019: 63, 0x1p1009: 63,
				0x1p1008: 62, 0x1p1007: 62, 0x1p1000: 62, 0x1p0993: 62,
				0x1p0992: 61, 0x1p0991: 61,
				0x1p-1022: -64, 0x1p-1009: -64, 0x1p-1008: -64,
				0x1p-1007: -63, 0x1p-0993: -63, 0x1p-0992: -63,
				0x1p-0991: -62, 0x1p-0977: -62, 0x1p-0976: -62,
				0x1p-0975: -61,
			} {
				Expect(sut.IndexOf(value)).To(Equal(index), "value %x", value)
			}
		})

		It("gives values below the smallest normal float64 their own buckets, as the SDK does", func() {
			sut := forHistogramAt(-4)
			// go-expohisto puts all of these in -64, the bucket of 2^-1022.
			Expect(sut.IndexOf(0x1p-1074)).To(Equal(-68))
			Expect(sut.IndexOf(0x1p-1057)).To(Equal(-67))
			Expect(sut.IndexOf(0x1p-1041)).To(Equal(-66))
			Expect(sut.IndexOf(0x1p-1025)).To(Equal(-65))
			Expect(sut.IndexOf(0x1p-1023)).To(Equal(-64))
		})
	})

	Context("at scale -10, the smallest", func() {
		It("covers every float64 in three buckets", func() {
			sut := forHistogramAt(exponential.MinScale)
			Expect(sut.IndexOf(1.000001)).To(Equal(0))
			Expect(sut.IndexOf(1)).To(Equal(-1))
			Expect(sut.IndexOf(math.MaxFloat64 / 2)).To(Equal(0))
			Expect(sut.IndexOf(math.MaxFloat64)).To(Equal(0))
			Expect(sut.IndexOf(0.5)).To(Equal(-1))
			// go-expohisto says -1, the bucket of 2^-1022.
			Expect(sut.IndexOf(math.SmallestNonzeroFloat64)).To(Equal(-2))
		})
	})

	Context("at scale 1, where each power of two has two buckets", func() {
		It("splits each power of two at its square root of two", func() {
			sut := forHistogramAt(1)
			Expect(sut.IndexOf(15)).To(Equal(7))
			Expect(sut.IndexOf(9)).To(Equal(6))
			Expect(sut.IndexOf(7)).To(Equal(5))
			Expect(sut.IndexOf(5)).To(Equal(4))
			Expect(sut.IndexOf(3)).To(Equal(3))
			Expect(sut.IndexOf(2.5)).To(Equal(2))
			Expect(sut.IndexOf(1.5)).To(Equal(1))
			Expect(sut.IndexOf(1.2)).To(Equal(0))
			Expect(sut.IndexOf(1)).To(Equal(-1))
			Expect(sut.IndexOf(0.75)).To(Equal(-1))
			Expect(sut.IndexOf(0.55)).To(Equal(-2))
			Expect(sut.IndexOf(0.45)).To(Equal(-3))
		})
	})

	Context("at scale 20, the largest", func() {
		It("puts the largest float64, the largest int64 and the smallest float64 where the SDK does", func() {
			sut := forHistogramAt(exponential.MaxScale)
			// floor(log2(value) * 2^20), worked out to full precision.
			Expect(sut.IndexOf(math.MaxFloat64)).To(Equal(1073741823))
			Expect(sut.IndexOf(math.MaxInt64)).To(Equal(66060287))
			Expect(sut.IndexOf(math.SmallestNonzeroFloat64)).To(Equal(-1126170625))
		})
	})

	It("keeps a scale it is given between -10 and 20", func() {
		Expect(exponential.New(160, 21).Scale()).To(Equal(int32(20)))
		Expect(exponential.New(160, -11).Scale()).To(Equal(int32(-10)))
	})

	It("puts the largest float64 in the last bucket below infinity, at every scale", func() {
		for scale := exponential.MinScale; scale <= exponential.MaxScale; scale++ {
			sut := forHistogramAt(scale)
			Expect(sut.IndexOf(math.MaxFloat64)).To(Equal(lastIndexAt(scale)), "scale %d", scale)
		}
	})

	It("puts the smallest normal float64 in its bucket, and the next float64 up where the boundary says, at every scale", func() {
		for scale := exponential.MinScale; scale <= exponential.MaxScale; scale++ {
			sut := forHistogramAt(scale)
			Expect(sut.IndexOf(smallestNormal)).To(Equal(smallestNormalIndexAt(scale)), "scale %d", scale)
			if scale <= 0 {
				// The next float64 is not a power of two, so it lands above
				// the power of two's own bucket.
				Expect(sut.IndexOf(math.Nextafter(smallestNormal, math.Inf(1)))).To(Equal(-1022>>-scale), "scale %d", scale)
			}
		}
	})

	It("puts values below the smallest normal float64 below its bucket, by their true exponent, at every scale", func() {
		for scale := exponential.MinScale; scale <= exponential.MaxScale; scale++ {
			sut := forHistogramAt(scale)
			Expect(sut.IndexOf(0x1p-1074)).To(Equal(powerOfTwoIndexAt(-1074, scale)), "scale %d", scale)
			Expect(sut.IndexOf(0x1p-1050)).To(Equal(powerOfTwoIndexAt(-1050, scale)), "scale %d", scale)
			Expect(sut.IndexOf(0x1p-1023)).To(BeNumerically("<=", smallestNormalIndexAt(scale)), "scale %d", scale)
		}
	})

	It("puts a bucket's lower boundary in that bucket or the one below it, at scales above 0", func() {
		// Near a boundary the logarithm can be one bucket off; go-expohisto
		// allows the same.
		for _, scale := range []int{1, 2, 3, 4, 10, 15} {
			sut := forHistogramAt(scale)
			for _, index := range []int{-100, -10, -1, 0, 1, 10, 100} {
				boundary := lowerBoundary(index, scale)
				Expect(sut.IndexOf(boundary)).To(BeElementOf(index-1, index), "scale %d index %d", scale, index)
			}
		}
	})

	It("puts every power of two at its bucket's top, at every scale", func() {
		// go-expohisto checks only that its off-by-one errors here are as
		// often above as below. The SDK's exact power-of-two rule leaves
		// none, which is stronger.
		for scale := exponential.MinScale; scale <= exponential.MaxScale; scale++ {
			sut := forHistogramAt(scale)
			for exponent := -1022; exponent <= 1023; exponent++ {
				Expect(sut.IndexOf(math.Ldexp(1, exponent))).To(Equal(powerOfTwoIndexAt(exponent, scale)), "scale %d exponent %d", scale, exponent)
			}
		}
	})
})

var _ = Describe("Counting values", func() {
	It("grows at either end and drops to the scale that holds them", func() {
		sut := forHistogramOf(4)
		sut.Record(2, 4, 1)
		Expect(sut.Buckets()).To(Equal(buckets{scale: 0, offset: -1, counts: []uint64{1, 1, 1}}))
	})

	It("drops one more step when the values spread wider", func() {
		sut := forHistogramOf(4)
		sut.Record(2, 2, 2, 1, 8, 0.5)
		Expect(sut.Buckets()).To(Equal(buckets{scale: -1, offset: -1, counts: []uint64{2, 3, 1}}))
	})

	It("ends at the same scale and buckets whatever the order of the values", func() {
		for _, c := range []struct {
			maxSize int
			values  []float64
			want    buckets
		}{
			{4, []float64{4, 4, 4, 2, 16, 1}, buckets{scale: -1, offset: -1, counts: []uint64{1, 4, 1}}},
			{2, []float64{1, 2, 4}, buckets{scale: -1, offset: -1, counts: []uint64{1, 2}}},
			{2, []float64{1, 4, 2}, buckets{scale: -1, offset: -1, counts: []uint64{1, 2}}},
			{2, []float64{2, 4, 1}, buckets{scale: -1, offset: -1, counts: []uint64{1, 2}}},
			{2, []float64{2, 1, 4}, buckets{scale: -1, offset: -1, counts: []uint64{1, 2}}},
			{2, []float64{4, 1, 2}, buckets{scale: -1, offset: -1, counts: []uint64{1, 2}}},
			{2, []float64{4, 2, 1}, buckets{scale: -1, offset: -1, counts: []uint64{1, 2}}},
			{2, []float64{1, 0.5, 2}, buckets{scale: -1, offset: -1, counts: []uint64{2, 1}}},
			{2, []float64{1, 2, 0.5}, buckets{scale: -1, offset: -1, counts: []uint64{2, 1}}},
			{2, []float64{2, 0.5, 1}, buckets{scale: -1, offset: -1, counts: []uint64{2, 1}}},
			{2, []float64{2, 1, 0.5}, buckets{scale: -1, offset: -1, counts: []uint64{2, 1}}},
			{2, []float64{0.5, 1, 2}, buckets{scale: -1, offset: -1, counts: []uint64{2, 1}}},
			{2, []float64{0.5, 2, 1}, buckets{scale: -1, offset: -1, counts: []uint64{2, 1}}},
			{2, []float64{1, 0.5, 0.25}, buckets{scale: -1, offset: -2, counts: []uint64{1, 2}}},
			{2, []float64{1, 0.25, 0.5}, buckets{scale: -1, offset: -2, counts: []uint64{1, 2}}},
			{2, []float64{0.5, 0.25, 1}, buckets{scale: -1, offset: -2, counts: []uint64{1, 2}}},
			{2, []float64{0.5, 1, 0.25}, buckets{scale: -1, offset: -2, counts: []uint64{1, 2}}},
			{2, []float64{0.25, 1, 0.5}, buckets{scale: -1, offset: -2, counts: []uint64{1, 2}}},
			{2, []float64{0.25, 0.5, 1}, buckets{scale: -1, offset: -2, counts: []uint64{1, 2}}},
			{4, []float64{2, 2, 2, 1, 8, 0.5}, buckets{scale: -1, offset: -1, counts: []uint64{2, 3, 1}}},
		} {
			sut := forHistogramOf(c.maxSize)
			sut.Record(c.values...)
			Expect(sut.Buckets()).To(Equal(c.want), "values %v", c.values)
		}
	})

	It("drops only as far as an ascending run of values needs", func() {
		for _, maxSize := range []int{3, 4, 6, 9} {
			for offset := -5; offset <= 5; offset++ {
				for _, scale := range []int{0, 4} {
					for step := maxSize; step < 4*maxSize; step++ {
						sut := forHistogram(maxSize, scale)
						for i := range maxSize {
							sut.Record(bucketMiddle(offset+i, scale))
						}
						Expect(sut.Buckets().scale).To(Equal(int32(scale)))
						Expect(sut.Buckets().offset).To(Equal(int32(offset)))

						largest := bucketMiddle(offset+step, scale)
						sut.Record(largest)
						got := sut.Buckets()
						Expect(got.counts[0]).NotTo(BeZero())
						Expect(got.lastFilled()).To(BeNumerically(">=", maxSize/2), "it dropped further than needed")
						Expect(sut.Count()).To(Equal(uint64(maxSize + 1)))
						Expect(got.offset).To(Equal(int32(forHistogramAt(int(got.scale)).IndexOf(bucketMiddle(offset, scale)))))
						Expect(int(got.offset) + len(got.counts) - 1).To(Equal(forHistogramAt(int(got.scale)).IndexOf(largest)))
					}
				}
			}
		}
	})

	It("keeps the range of very large and very small values in two buckets", func() {
		sut := forHistogramOf(2)
		sut.Record(0x1p-100, 0x1p+100)
		Expect(sut.Buckets()).To(Equal(buckets{scale: -7, offset: -1, counts: []uint64{1, 1}}))
		Expect(sut.Sum()).To(BeNumerically("~", 0x1p100, 0x1p100*1e-5))

		sut.Record(0x1p-127, 0x1p+128)
		Expect(sut.Buckets()).To(Equal(buckets{scale: -7, offset: -1, counts: []uint64{2, 2}}))

		sut.Record(0x1p-129, 0x1p+255)
		Expect(sut.Buckets()).To(Equal(buckets{scale: -8, offset: -1, counts: []uint64{3, 3}}))
		Expect(sut.Count()).To(Equal(uint64(6)))
	})

	It("holds whole numbers from 2 to 256 in 225 buckets at scale 5", func() {
		// 2^((2^-5)*256) is 2^8, so 256 buckets at scale 5 reach from 1 to
		// 256, and 2 starts at index 2^5 - 1.
		sut := forHistogramOf(256)
		sum := 0.0
		for i := 2; i <= 256; i++ {
			sut.Record(float64(i))
			sum += float64(i)
		}
		got := sut.Buckets()
		Expect(got.scale).To(Equal(int32(5)))
		Expect(got.offset).To(Equal(int32(31)))
		Expect(got.counts).To(HaveLen(225))
		Expect(got.counts).To(HaveEach(BeNumerically("<=", 6)))
		Expect(sut.Count()).To(Equal(uint64(255)))
		Expect(sut.Sum()).To(Equal(sum))
	})

	It("counts as many values in one bucket as needed", func() {
		// go-expohisto widens its counts from 8 to 64 bits as they grow;
		// these counts are 64 bits from the start.
		for _, limit := range []int{0x100, 0x10000} {
			sut := forHistogramOf(160)
			for range limit {
				sut.Record(1)
			}
			Expect(sut.Buckets().counts).To(Equal([]uint64{uint64(limit)}))
			Expect(sut.Count()).To(Equal(uint64(limit)))
		}
	})

	It("grows a bucket at either end many times, keeping every count", func() {
		sut := forHistogramAt(0)
		sut.RecordTimes(bucketMiddle(0, 0), 1)
		for i := 1; i <= 10; i++ {
			sut.RecordTimes(bucketMiddle(-i, 0), i)
			sut.RecordTimes(bucketMiddle(i, 0), i*10)
		}
		got := sut.Buckets()
		Expect(got.offset).To(Equal(int32(-10)))
		Expect(got.counts).To(HaveLen(21))
		Expect(sut.Count()).To(Equal(uint64(1 + 55 + 550)))
	})

	It("fills the gaps with empty buckets when a value lands before or after the others", func() {
		sut := forHistogramAt(0)
		for i, n := range []int{1, 2, 3, 4, 5, 6} {
			sut.RecordTimes(bucketMiddle(1+i, 0), n)
		}
		sut.Record(bucketMiddle(-2, 0))
		Expect(sut.Buckets()).To(Equal(buckets{scale: 0, offset: -2, counts: []uint64{1, 0, 0, 1, 2, 3, 4, 5, 6}}))

		sut.Record(bucketMiddle(9, 0))
		Expect(sut.Buckets()).To(Equal(buckets{scale: 0, offset: -2, counts: []uint64{1, 0, 0, 1, 2, 3, 4, 5, 6, 0, 0, 1}}))

		sut.Record(bucketMiddle(3, 0))
		Expect(sut.Buckets().counts[5]).To(Equal(uint64(4)))
	})

	It("needs no drop while the value lands among the buckets, and drops as many steps as the gap needs", func() {
		Expect(forHistogramOf(4).AfterRecording(bucketMiddle(5, 20)).scale).To(Equal(int32(20)))

		wide := forHistogramOf(20)
		wide.RecordIndexes(20, -1, 8)
		Expect(wide.AfterRecording(bucketMiddle(5, 20)).scale).To(Equal(int32(20)))

		// [8, 9, 10] and 5 need 6 buckets: one drop for 5.
		below := forHistogramOf(5)
		below.RecordIndexes(20, 8, 10)
		Expect(below.AfterRecording(bucketMiddle(5, 20)).scale).To(Equal(int32(19)))

		// [2, 3, 4] and 7 need 6 buckets: one drop for 5.
		above := forHistogramOf(5)
		above.RecordIndexes(20, 2, 4)
		Expect(above.AfterRecording(bucketMiddle(7, 20)).scale).To(Equal(int32(19)))

		// [2, 3, 4] and 13 need 12 buckets: two drops for 5.
		far := forHistogramOf(5)
		far.RecordIndexes(20, 2, 4)
		Expect(far.AfterRecording(bucketMiddle(13, 20)).scale).To(Equal(int32(18)))
	})

	It("joins buckets the same way as a histogram that started at the lower scale", func() {
		// The SDK checks each drop against a model of the buckets; here
		// the model is a histogram that starts at the scale the first one
		// drops to, so it never drops.
		rng := rand.New(rand.NewPCG(42, 42))
		for range 1000 {
			sut := forHistogramOf(160)
			var values []float64
			for range 50 {
				v := math.Ldexp(1+rng.Float64(), rng.IntN(61)-30)
				values = append(values, v)
				sut.Record(v)
			}
			model := forHistogram(160, int(sut.Buckets().scale))
			model.Record(values...)
			Expect(sut.Buckets()).To(Equal(model.Buckets()))
			Expect(sut.Count()).To(Equal(uint64(50)))
		}
	})

	It("keeps the smallest and the largest value and the sum", func() {
		sut := forHistogramOf(160)
		sut.Record(1, 3, 5, 7, 9)
		Expect(sut.Min()).To(Equal(1.0))
		Expect(sut.Max()).To(Equal(9.0))
		Expect(sut.Sum()).To(Equal(25.0))

		other := forHistogramOf(4)
		other.Record(4, 4, 4, 2, 16, 1)
		Expect(other.Min()).To(Equal(1.0))
		Expect(other.Max()).To(Equal(16.0))
		Expect(other.Sum()).To(Equal(31.0))
		Expect(other.Count()).To(Equal(uint64(6)))
	})

	It("counts zero apart from the buckets", func() {
		sut := forHistogramOf(160)
		sut.Record(0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
		Expect(sut.ZeroCount()).To(Equal(uint64(10)))
		Expect(sut.Count()).To(Equal(uint64(10)))
		Expect(sut.Buckets().counts).To(BeEmpty())
		Expect(sut.Min()).To(BeZero())
		Expect(sut.Max()).To(BeZero())
	})

	It("counts three tiny values in their own bucket at scale 20", func() {
		sut := forHistogramOf(4)
		sut.Record(math.SmallestNonzeroFloat64, math.SmallestNonzeroFloat64, math.SmallestNonzeroFloat64)
		Expect(sut.Buckets()).To(Equal(buckets{scale: 20, offset: -1126170625, counts: []uint64{3}}))
		Expect(sut.Min()).To(Equal(math.SmallestNonzeroFloat64))
		Expect(sut.Sum()).To(Equal(3 * math.SmallestNonzeroFloat64))
	})

	It("refuses a value that is not a number or infinite, and counts nothing of it", func() {
		sut := forHistogramOf(4)
		Expect(sut.Record(2, 4, 1)).To(BeTrue())
		Expect(sut.Record(math.Inf(1))).To(BeFalse())
		Expect(sut.Record(math.Inf(-1))).To(BeFalse())
		Expect(sut.Record(math.NaN())).To(BeFalse())
		Expect(sut.Count()).To(Equal(uint64(3)))
		Expect(sut.Min()).To(Equal(1.0))
		Expect(sut.Max()).To(Equal(4.0))
		Expect(sut.Sum()).To(Equal(7.0))
	})

	It("refuses a value below zero, as a duration is never below zero", func() {
		sut := forHistogramOf(4)
		Expect(sut.Record(-1)).To(BeFalse())
		Expect(sut.Count()).To(BeZero())
	})

	It("starts empty, with nothing counted", func() {
		sut := forHistogramOf(4)
		Expect(sut.Count()).To(BeZero())
		Expect(sut.Buckets()).To(Equal(buckets{scale: 20}))
	})

	It("refuses a value that would need a scale below -10, keeping what it had", func() {
		// The SDK refuses it; go-expohisto keeps two buckets anyway.
		sut := forHistogram(1, exponential.MinScale)
		Expect(sut.Record(1)).To(BeTrue())
		Expect(sut.Record(math.MaxFloat64)).To(BeFalse())
		Expect(sut.Count()).To(Equal(uint64(1)))

		two := forHistogramOf(2)
		Expect(two.Record(math.MaxFloat64)).To(BeTrue())
		Expect(two.Record(math.SmallestNonzeroFloat64)).To(BeFalse())
		Expect(two.Count()).To(Equal(uint64(1)))
		Expect(two.Sum()).To(Equal(math.MaxFloat64))
		Expect(two.Min()).To(Equal(math.MaxFloat64))
		Expect(two.Max()).To(Equal(math.MaxFloat64))
	})

	It("starts again from nothing, at its first scale, after a reset", func() {
		sut := forHistogramOf(256)
		for range 2 {
			sut.Reset()
			Expect(sut.Count()).To(BeZero())
			Expect(sut.Sum()).To(BeZero())
			Expect(sut.ZeroCount()).To(BeZero())
			Expect(sut.Buckets()).To(Equal(buckets{scale: 20}))
			for i := 2; i <= 256; i++ {
				sut.Record(float64(i), 0)
			}
			Expect(sut.Count()).To(Equal(uint64(255 * 2)))
			Expect(sut.ZeroCount()).To(Equal(uint64(255)))
			Expect(sut.Buckets().scale).To(Equal(int32(5)))
			Expect(sut.Buckets().offset).To(Equal(int32(31)))
		}
	})

	It("hands out a copy of its counts, which a later value does not change", func() {
		sut := forHistogramOf(4)
		sut.Record(1)
		counts := sut.Buckets().counts
		sut.Record(1)
		Expect(counts).To(Equal([]uint64{1}))
	})
})

// histogramSUT is one histogram and the values it was given.
type histogramSUT struct {
	h *exponential.Histogram
}

// forHistogramOf is a histogram of maxSize buckets that starts at scale 20,
// as the proxy's are.
func forHistogramOf(maxSize int) *histogramSUT { return forHistogram(maxSize, exponential.MaxScale) }

// forHistogramAt is a histogram with room for every value at scale, so it
// never drops: the bucket of its one value is that value's index there.
func forHistogramAt(scale int) *histogramSUT { return forHistogram(1<<20, scale) }

func forHistogram(maxSize, scale int) *histogramSUT {
	return &histogramSUT{h: exponential.New(maxSize, scale)}
}

// Record gives every value, and says whether all were counted.
func (s *histogramSUT) Record(values ...float64) bool {
	all := true
	for _, v := range values {
		all = s.h.Record(v) && all
	}
	return all
}

// RecordTimes gives v n times.
func (s *histogramSUT) RecordTimes(v float64, n int) {
	for range n {
		s.h.Record(v)
	}
}

// RecordIndexes gives one value in each bucket from first to last at
// scale.
func (s *histogramSUT) RecordIndexes(scale, first, last int) {
	for i := first; i <= last; i++ {
		s.h.Record(bucketMiddle(i, scale))
	}
}

// AfterRecording gives v and says what the buckets are then.
func (s *histogramSUT) AfterRecording(v float64) buckets {
	s.h.Record(v)
	return s.Buckets()
}

// IndexOf is the bucket v lands in, in a new histogram like this one.
func (s *histogramSUT) IndexOf(v float64) int {
	fresh := exponential.New(1<<20, int(s.h.Scale()))
	Expect(fresh.Record(v)).WithOffset(1).To(BeTrue())
	return int(fresh.Offset())
}

func (s *histogramSUT) Buckets() buckets {
	return buckets{scale: s.h.Scale(), offset: s.h.Offset(), counts: s.h.Counts()}
}

func (s *histogramSUT) Reset()            { s.h.Reset() }
func (s *histogramSUT) Count() uint64     { return s.h.Count() }
func (s *histogramSUT) ZeroCount() uint64 { return s.h.ZeroCount() }
func (s *histogramSUT) Sum() float64      { return s.h.Sum() }
func (s *histogramSUT) Min() float64      { return s.h.Min() }
func (s *histogramSUT) Max() float64      { return s.h.Max() }

// buckets are a histogram's scale and counts, as OTLP sends them.
type buckets struct {
	scale  int32
	offset int32
	counts []uint64
}

// lastFilled is the position of the last bucket that is not empty.
func (b buckets) lastFilled() int {
	last := 0
	for i, c := range b.counts {
		if c != 0 {
			last = i
		}
	}
	return last
}

// lowerBoundary is base^index at scale, 2^(index / 2^scale), worked out to
// full precision and then rounded to a float64.
func lowerBoundary(index, scale int) float64 {
	f := new(big.Float).SetPrec(200).SetMantExp(big.NewFloat(1), index)
	if scale <= 0 {
		return math.Ldexp(1, index<<-scale)
	}
	for range scale {
		f = new(big.Float).SetPrec(200).Sqrt(f)
	}
	v, _ := f.Float64()
	return v
}

// bucketMiddle is a value halfway through the bucket with index at scale,
// away from the boundaries where rounding can move a value.
func bucketMiddle(index, scale int) float64 {
	return (lowerBoundary(index, scale) + lowerBoundary(index+1, scale)) / 2
}

// powerOfTwoIndexAt is the bucket of 2^exponent at scale: an exact power
// of two is the top of its bucket.
func powerOfTwoIndexAt(exponent, scale int) int {
	if scale <= 0 {
		return (exponent - 1) >> -scale
	}
	return exponent<<scale - 1
}

// lastIndexAt is the bucket of the largest float64 at scale: one below
// the bucket of infinity, 2^1024.
func lastIndexAt(scale int) int {
	if scale <= 0 {
		return (largestIndexBase >> -scale) - 1
	}
	return largestIndexBase<<scale - 1
}

// smallestNormalIndexAt is the bucket of 2^-1022 at scale. At scales 0
// and -1, 2^-scale divides 1022, so the power of two is a bucket's top.
func smallestNormalIndexAt(scale int) int {
	return powerOfTwoIndexAt(-1022, scale)
}
