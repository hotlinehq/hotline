package ledger

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

// Root is the root of a batch's tree, built as in Certificate Transparency
// (RFC 6962): a record's leaf is SHA-256 of 0x00 and its hash, an inner
// node SHA-256 of 0x01, the left and the right. The left part holds the
// largest power of two below the count. An empty batch's root is SHA-256 of
// nothing.
func Root(leaves [][sha256.Size]byte) [sha256.Size]byte {
	if len(leaves) == 0 {
		return sha256.Sum256(nil)
	}
	if len(leaves) == 1 {
		var b [1 + sha256.Size]byte
		copy(b[1:], leaves[0][:])
		return sha256.Sum256(b[:])
	}
	split := 1
	for split*2 < len(leaves) {
		split *= 2
	}
	left, right := Root(leaves[:split]), Root(leaves[split:])
	var b [1 + 2*sha256.Size]byte
	b[0] = 1
	copy(b[1:], left[:])
	copy(b[1+sha256.Size:], right[:])
	return sha256.Sum256(b[:])
}

// batchSignature is the attribute that holds a batch record's signature.
const batchSignature = "hotline.batch.signature"

// SignedDigest is what a batch record's signature covers: SHA-256 of its
// format, every attribute but its own signature sorted by name, then the
// record's other fields, as a record's hash covers them. Every other
// attribute is signed, so nothing can be added to a signed record. The
// certificate whose key signs it is kept in a record of its own, and the
// batch record points to it by its fingerprint, which is signed like any
// attribute (Peter, 2026-12-04, Q1). Signing happens later, apart from the
// calls (Peter, 2026-11-26).
func SignedDigest(format string, r Record) [sha256.Size]byte {
	signed := make([]attribute.KeyValue, 0, len(r.Attrs))
	for _, kv := range r.Attrs {
		if string(kv.Key) != batchSignature {
			signed = append(signed, kv)
		}
	}
	w := newWriter()
	w.piece(format)
	w.entries(signed)
	w.fields(r)
	return w.sum()
}

// WithSignature gives attrs with the signature added:
// hotline.batch.signature, the algorithm's name, a colon and the signature
// in base64.
func WithSignature(attrs []attribute.KeyValue, algorithm string, signature []byte) []attribute.KeyValue {
	return append(slices.Clip(attrs), attribute.String(batchSignature, algorithm+":"+base64.StdEncoding.EncodeToString(signature)))
}

// SignatureOf reads the signature WithSignature added to a record: the
// algorithm's name and the signature's bytes. found is false when the
// record holds none, or one that is not written as WithSignature writes it.
func SignatureOf(r Record) (algorithm string, signature []byte, found bool) {
	var text string
	for _, kv := range r.Attrs {
		if string(kv.Key) == batchSignature {
			text = kv.Value.AsString()
		}
	}
	algorithm, body, found := strings.Cut(text, ":")
	signature, err := base64.StdEncoding.DecodeString(body)
	if !found || err != nil {
		return "", nil, false
	}
	return algorithm, signature, true
}

// NewBatchID is a UUID version 7, so batch ids sorted as text are in time
// order. Two ids made in the same millisecond are kept in order by counting
// up from the previous id.
func NewBatchID(at time.Time, previous string) string {
	text := newUUIDv7(at)
	if previous != "" && text <= previous {
		// The clock did not move on; follow the previous id instead.
		text = next(previous)
	}
	return text
}

// NewRecordUID is a record's log.record.uid: a UUID version 7, the time in
// milliseconds, then 74 bits from the secure random source, so no two
// records share one (Peter, 2026-12-18). Unlike a batch id it never counts
// up from the one before: ids made in the same millisecond stay in random
// order, and none can be guessed from another.
func NewRecordUID(at time.Time) string { return newUUIDv7(at) }

// newUUIDv7 is a UUID version 7: the time in milliseconds, then 74 bits from
// the secure random source. Batch ids and record ids each call it, so a
// change to one of them stays its own.
func newUUIDv7(at time.Time) string {
	var id [16]byte
	_, _ = rand.Read(id[6:]) // crypto/rand never fails
	var stamp [8]byte
	binary.BigEndian.PutUint64(stamp[:], uint64(at.UnixMilli()))
	copy(id[:6], stamp[2:])
	id[6] = 0x70 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	return format(id)
}

func format(id [16]byte) string {
	h := hex.EncodeToString(id[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// next is the id one above previous, in its random bits.
func next(previous string) string {
	// previous is always an id this package wrote, so it reads back whole.
	var id [16]byte
	raw, _ := hex.DecodeString(strings.ReplaceAll(previous, "-", ""))
	copy(id[:], raw)
	for i := 15; i >= 9; i-- {
		id[i]++
		if id[i] != 0 {
			break
		}
	}
	return format(id)
}
