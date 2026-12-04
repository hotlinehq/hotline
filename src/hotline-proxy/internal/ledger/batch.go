package ledger

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"hotline-proxy/internal/vault"
)

// ErrSignatureInvalid is a batch record whose signature does not check
// out with its certificate's key.
var ErrSignatureInvalid = errors.New("ledger: the signature does not check out with the certificate's key")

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

// Signed gives a batch record's attrs with signer's signature of digest
// added, as WithSignature adds it, or an error when signer could not sign.
func Signed(attrs []attribute.KeyValue, digest [sha256.Size]byte, signer vault.Signer) ([]attribute.KeyValue, error) {
	signatures, err := signer.Sign([][]byte{digest[:]})
	if err != nil {
		return attrs, err
	}
	return WithSignature(attrs, signer.Algorithm, signatures[0]), nil
}

// WithSignature gives attrs with the signature added:
// hotline.batch.signature, the algorithm's name, a colon and the signature
// in base64.
func WithSignature(attrs []attribute.KeyValue, algorithm string, signature []byte) []attribute.KeyValue {
	return append(slices.Clip(attrs), attribute.String(batchSignature, algorithm+":"+base64.StdEncoding.EncodeToString(signature)))
}

// SignedBy is what signed a batch record: its certificate, and the
// authorities above it, the one that signed it first.
type SignedBy struct {
	Certificate *x509.Certificate
	Authorities []*x509.Certificate
}

// CheckSignature checks a batch record of format against chain, the
// certificates its batch certificate record keeps, each as base64 of its
// DER bytes: the batch certificate first, then the authorities above it.
// It reads them as vault.ParseCertificate reads them, and checks the
// signature with the first one's key. It gives what signed it, and an
// error that says which check failed: vault.ErrNotACertificate or
// ErrSignatureInvalid. Whether the authorities link up and are trusted is
// its caller's business.
func CheckSignature(format string, r Record, chain []string) (SignedBy, error) {
	if len(chain) == 0 {
		return SignedBy{}, vault.ErrNotACertificate
	}
	var out SignedBy
	var err error
	if out.Certificate, err = vault.ParseCertificate(chain[0]); err != nil {
		return SignedBy{}, err
	}
	for _, text := range chain[1:] {
		authority, err := vault.ParseCertificate(text)
		if err != nil {
			return SignedBy{}, err
		}
		out.Authorities = append(out.Authorities, authority)
	}
	var signature string
	for _, kv := range r.Attrs {
		if string(kv.Key) == batchSignature {
			signature = kv.Value.AsString()
		}
	}
	algorithm, body, found := strings.Cut(signature, ":")
	sig, err := base64.StdEncoding.DecodeString(body)
	digest := SignedDigest(format, r)
	if !found || err != nil || !vault.Verify(out.Certificate, algorithm, digest[:], sig) {
		return out, ErrSignatureInvalid
	}
	return out, nil
}

// NewBatchID is a UUID version 7: the time in milliseconds, then random
// bits, so batch ids sorted as text are in time order. Two ids made in the
// same millisecond are kept in order by counting up from the previous id.
func NewBatchID(at time.Time, previous string) string {
	var id [16]byte
	_, _ = rand.Read(id[6:])
	ms := uint64(at.UnixMilli())
	var stamp [8]byte
	binary.BigEndian.PutUint64(stamp[:], ms)
	copy(id[:6], stamp[2:])
	id[6] = 0x70 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	text := format(id)
	if previous != "" && text <= previous {
		// The clock did not move on; follow the previous id instead.
		text = next(previous)
	}
	return text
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
