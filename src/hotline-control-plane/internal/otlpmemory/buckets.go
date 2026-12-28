package otlpmemory

import (
	"math"
	"slices"

	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

// mostScale and leastScale bound the scale of a histogram, as OpenTelemetry
// does: at scale s each bucket is 2 to the power 2 to the power -s times as
// wide as the one before.
const (
	mostScale  = 20
	leastScale = -10
	// mostBuckets is the most buckets a histogram may have, more than the 160
	// the proxy sends, so one sent with more is left out. Two histograms
	// added up get wider buckets until they fit in as many.
	mostBuckets = 1000
	// mostPower is the highest power of 2 a bucket's bound may be, and the
	// lowest its minus: far past any duration in seconds, and small enough
	// that a bound and an index never overflow.
	mostPower = 64
)

// buckets is what an exponential histogram counted: at its scale, values
// up to 0 in zero, and above it in counts, the first one being bucket
// offset. Bucket i holds the values above base to the power i, up to base
// to the power i+1. A nil buckets counted nothing.
type buckets struct {
	scale  int32
	zero   uint64
	offset int32
	counts []uint64
}

// bucketsOf is what a point counted, and false for a point that cannot be
// read: one with values below 0, a scale out of bounds, too many buckets,
// or buckets with bounds past 2 to the power mostPower or its minus.
// Durations are never below 0.
func bucketsOf(point *metricspb.ExponentialHistogramDataPoint) (*buckets, bool) {
	positive := point.GetPositive()
	if point.GetScale() > mostScale || point.GetScale() < leastScale || len(point.GetNegative().GetBucketCounts()) > 0 ||
		len(positive.GetBucketCounts()) > mostBuckets {
		return nil, false
	}
	// At scale s, bucket i starts at 2 to the power i times 2 to the power
	// -s, so the indexes within the bounds are at most mostPower times 2 to
	// the power s. Below scale -6 a bucket is wider than that, and only the
	// zero bucket is read.
	most := int64(mostPower) << max(point.GetScale(), 0) >> max(-point.GetScale(), 0)
	if first := int64(positive.GetOffset()); len(positive.GetBucketCounts()) > 0 &&
		(first < -most || first+int64(len(positive.GetBucketCounts())) > most) {
		return nil, false
	}
	return &buckets{scale: point.GetScale(), zero: point.GetZeroCount(), offset: positive.GetOffset(), counts: slices.Clone(positive.GetBucketCounts())}, true
}

// at is the buckets at a scale no larger than its own: each bucket goes
// into the one twice as wide as often as the scales differ.
func (b *buckets) at(scale int32) *buckets {
	shift := b.scale - scale
	down := &buckets{scale: scale, zero: b.zero}
	if len(b.counts) == 0 {
		return down
	}
	down.offset = b.offset >> shift
	last := (b.offset + int32(len(b.counts)) - 1) >> shift //nolint:gosec // at most mostBuckets.
	down.counts = make([]uint64, last-down.offset+1)
	for n, count := range b.counts {
		down.counts[((b.offset+int32(n))>>shift)-down.offset] += count
	}
	return down
}

// with is what both counted, at the smaller scale of the two, or smaller
// still until all fits in mostBuckets. One that counted only zeros keeps
// the other's scale.
func (b *buckets) with(other *buckets) *buckets {
	switch {
	case other == nil:
		return b
	case b == nil:
		return other
	case len(b.counts) == 0:
		b, other = other, b
	}
	if len(other.counts) == 0 {
		return &buckets{scale: b.scale, zero: b.zero + other.zero, offset: b.offset, counts: b.counts}
	}
	scale := min(b.scale, other.scale)
	for scale > leastScale && spanOf(scale, b, other) > mostBuckets {
		scale--
	}
	one, two := b.at(scale), other.at(scale)
	sum := &buckets{scale: scale, zero: one.zero + two.zero}
	sum.offset = min(one.offset, two.offset)
	last := max(one.offset+int32(len(one.counts)), two.offset+int32(len(two.counts))) //nolint:gosec // as above.
	sum.counts = make([]uint64, last-sum.offset)
	for _, part := range []*buckets{one, two} {
		for n, count := range part.counts {
			sum.counts[part.offset-sum.offset+int32(n)] += count
		}
	}
	return sum
}

// spanOf is how many buckets the buckets of both take at a scale no larger
// than theirs, from the first of either to the last. Both have buckets.
func spanOf(scale int32, one, two *buckets) int64 {
	first := min(int64(one.offset>>(one.scale-scale)), int64(two.offset>>(two.scale-scale)))
	last := max(one.lastAt(scale), two.lastAt(scale))
	return last - first + 1
}

// lastAt is the index of its last bucket at a scale no larger than its own.
func (b *buckets) lastAt(scale int32) int64 {
	return int64((b.offset + int32(len(b.counts)) - 1) >> (b.scale - scale)) //nolint:gosec // at most mostBuckets.
}

// since is what b counted after before did, of the same series counting
// since its start. When before counted more in any bucket the series
// started again, and all of b is new.
func (b *buckets) since(before *buckets) *buckets {
	scale := b.scale
	if len(before.counts) > 0 {
		scale = min(scale, before.scale)
	}
	now, then := b.at(scale), before.at(scale)
	if then.zero > now.zero {
		return b
	}
	grown := &buckets{scale: scale, zero: now.zero - then.zero, offset: now.offset, counts: slices.Clone(now.counts)}
	for n, count := range then.counts {
		at := then.offset + int32(n) - now.offset
		if count == 0 {
			continue
		}
		if at < 0 || int(at) >= len(grown.counts) || grown.counts[at] < count {
			return b
		}
		grown.counts[at] -= count
	}
	return grown
}

// quantile is the value that a share q of the values counted are at most,
// found within its bucket as Prometheus finds it in a native histogram:
// the bucket's bounds grow by the same factor as its share, so a value is
// at the point of its rank between them. Values in zero are 0. It is false
// when nothing was counted.
func (b *buckets) quantile(q float64) (float64, bool) {
	if b == nil {
		return 0, false
	}
	total := b.zero
	for _, count := range b.counts {
		total += count
	}
	if total == 0 {
		return 0, false
	}
	rank := q * float64(total)
	if rank <= float64(b.zero) {
		return 0, true
	}
	// The bucket of the rank, and how many values the buckets before hold.
	// The last one holds it when the shares do not quite add up.
	n, seen := 0, float64(b.zero)
	for n < len(b.counts)-1 && seen+float64(b.counts[n]) < rank {
		seen += float64(b.counts[n])
		n++
	}
	share := 1.0
	if count := b.counts[n]; count > 0 {
		share = min(1, (rank-seen)/float64(count))
	}
	// At scale s the bound at index i is 2 to the power i times 2 to the
	// power -s. bucketsOf keeps the bounds near 2 to the power mostPower and
	// the scale of any bucket from -6, and adding up widens buckets only as
	// far as the scale of either or scale 2, so it is never infinite.
	return math.Exp2((float64(b.offset) + float64(n) + share) * math.Exp2(-float64(b.scale))), true
}
