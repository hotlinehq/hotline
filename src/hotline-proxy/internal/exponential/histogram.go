// Package exponential keeps an OpenTelemetry base-2 exponential
// histogram: a count of values per bucket, where the buckets grow by a
// fixed factor, base = 2^(2^-scale). The scale starts high, for fine
// buckets, and drops one step at a time, halving the number of buckets,
// whenever the values spread wider than the histogram may hold. So the
// histogram never needs bucket bounds chosen up front, and it keeps
// about the same relative error at every size of value.
//
// It follows the rules of the OpenTelemetry data model and the Go SDK's
// own aggregation, whose test cases its tests take, with those of
// Lightstep's go-expohisto (Peter, 2026-12-19, Q14). It counts only
// values of zero or more: a call's duration is never below zero.
package exponential

import (
	"math"

	"hotline-proxy/internal/fits"
)

// The scales a histogram may use. At MaxScale a bucket is about 0.00007
// percent wide; at MinScale three buckets cover every float64.
const (
	MaxScale = 20
	MinScale = -10
)

// Histogram is one exponential histogram. It is not safe for use by
// more than one goroutine at a time.
type Histogram struct {
	// maxSize is the most buckets it may hold, and maxScale the scale it
	// starts at and returns to when emptied.
	maxSize  int
	maxScale int
	scale    int
	// offset is the index of counts[0]: the bucket with index i holds
	// the values in (base^i, base^(i+1)].
	offset int
	counts []uint64
	// zero counts the values that were exactly 0, which belong to no
	// bucket.
	zero  uint64
	count uint64
	sum   float64
	min   float64
	max   float64
}

// New makes an empty histogram that holds at most maxSize buckets and
// starts at maxScale, which is kept between MinScale and MaxScale.
func New(maxSize, maxScale int) *Histogram {
	maxScale = min(max(maxScale, MinScale), MaxScale)
	return &Histogram{maxSize: maxSize, maxScale: maxScale, scale: maxScale}
}

// Record counts v. It says false, and counts nothing, for a value that
// is not a number, infinite or below zero, and for one that does not fit
// even at MinScale, which only a histogram of one or two buckets can
// meet.
func (h *Histogram) Record(v float64) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return false
	}
	if v > 0 {
		index := bucketIndex(v, h.scale)
		if change := h.scaleChange(index); change > 0 {
			if h.scale-change < MinScale {
				return false
			}
			h.downscale(change)
			index = bucketIndex(v, h.scale)
		}
		h.add(index)
	} else {
		h.zero++
	}
	if h.count == 0 || v < h.min {
		h.min = v
	}
	if h.count == 0 || v > h.max {
		h.max = v
	}
	h.count++
	h.sum += v
	return true
}

// Reset empties the histogram and brings it back to its first scale.
func (h *Histogram) Reset() {
	*h = Histogram{maxSize: h.maxSize, maxScale: h.maxScale, scale: h.maxScale, counts: h.counts[:0]}
}

// Scale is the histogram's scale now, between MinScale and MaxScale.
func (h *Histogram) Scale() int32 {
	scale, _ := fits.Int32(h.scale)
	return scale
}

// Offset is the index of the first bucket in Counts. Every index of a
// float64 at a scale between MinScale and MaxScale fits in an int32, as
// OTLP writes it.
func (h *Histogram) Offset() int32 {
	offset, _ := fits.Int32(h.offset)
	return offset
}

// Counts are the counts of the buckets from Offset on, a copy.
func (h *Histogram) Counts() []uint64 { return append([]uint64(nil), h.counts...) }

// ZeroCount counts the values that were exactly 0.
func (h *Histogram) ZeroCount() uint64 { return h.zero }

// Count counts every value recorded, the zeros included.
func (h *Histogram) Count() uint64 { return h.count }

// Sum adds up every value recorded.
func (h *Histogram) Sum() float64 { return h.sum }

// Min is the smallest value recorded, 0 while Count is 0.
func (h *Histogram) Min() float64 { return h.min }

// Max is the largest value recorded, 0 while Count is 0.
func (h *Histogram) Max() float64 { return h.max }

// bucketIndex is the index of the bucket that holds v, above 0, at
// scale. At scale 0 and below it reads the index from v's binary
// exponent, so an exact power of two lands on its bucket's upper bound;
// above 0 it takes the logarithm of v's fraction, times 2^scale / ln 2.
// Values below the smallest normal float64 get their own indexes, as in
// the Go SDK.
func bucketIndex(v float64, scale int) int {
	// Frexp gives v = frac * 2^exponent with frac in [0.5, 1), so
	// exponent is one more than the binary exponent, and two more for an
	// exact power of two.
	frac, exponent := math.Frexp(v)
	if scale <= 0 {
		correction := 1
		if frac == 0.5 {
			correction = 2
		}
		return (exponent - correction) >> -scale
	}
	return exponent<<scale + int(math.Log(frac)*math.Ldexp(math.Log2E, scale)) - 1
}

// scaleChange is how many steps the scale must drop for the buckets and
// index to fit in maxSize buckets.
func (h *Histogram) scaleChange(index int) int {
	if len(h.counts) == 0 {
		return 0
	}
	low, high := min(h.offset, index), max(h.offset+len(h.counts)-1, index)
	change := 0
	for high-low >= h.maxSize {
		low >>= 1
		high >>= 1
		change++
		if change > MaxScale-MinScale {
			break
		}
	}
	return change
}

// downscale drops the scale by change steps: each step joins every two
// neighbouring buckets into one.
func (h *Histogram) downscale(change int) {
	h.scale -= change
	first := h.offset >> change
	last := (h.offset + len(h.counts) - 1) >> change
	joined := make([]uint64, last-first+1)
	for i, c := range h.counts {
		joined[((h.offset+i)>>change)-first] += c
	}
	h.offset = first
	h.counts = joined
}

// add counts one value in the bucket with index, growing the buckets at
// either end to reach it.
func (h *Histogram) add(index int) {
	switch {
	case len(h.counts) == 0:
		h.offset = index
		h.counts = append(h.counts[:0], 0)
	case index < h.offset:
		grown := make([]uint64, h.offset-index+len(h.counts))
		copy(grown[h.offset-index:], h.counts)
		h.offset = index
		h.counts = grown
	case index-h.offset >= len(h.counts):
		h.counts = append(h.counts, make([]uint64, index-h.offset+1-len(h.counts))...)
	}
	h.counts[index-h.offset]++
}
