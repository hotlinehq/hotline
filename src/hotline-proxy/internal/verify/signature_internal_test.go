package verify

// Small tests of how verify checks a batch record's signature, signed with
// a vault's key as the proxy signs it.

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel/attribute"

	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/signature"
	"hotline-proxy/internal/vault"
)

var _ = Describe("Checking a batch's signature", func() {
	sut := batchSignatureSUT{}

	It("checks out as signed, with the certificate kept beside it", func() {
		sut.forSignedBatch()
		Expect(sut.Check()).To(Succeed())
	})

	It("is not signed by a key that cannot sign, and says why", func() {
		Expect(sut.SignWithKeyType("dsa")).To(HaveOccurred())
	})

	It("does not check out under another format word", func() {
		sut.forSignedBatch()
		Expect(sut.CheckAs("hotline.batch.v2")).To(MatchError(errSignatureInvalid))
	})

	DescribeTable("fails",
		func(name, text string) {
			sut.forSignedBatch()
			sut.SetAttribute(name, text)
			Expect(sut.Check()).NotTo(Succeed())
		},
		Entry("with a signature that does not say ed25519", "hotline.batch.signature", "rsa-pss-sha256:AAAA"),
		Entry("with a signature that is not base64", "hotline.batch.signature", "ed25519:!!"),
		Entry("with a changed root", "hotline.batch.root", "sha256:01"),
	)

	DescribeTable("fails with a chain that cannot be read",
		func(chain func(certificate string) []string) {
			sut.forSignedBatch()
			sut.KeepChain(chain(sut.Certificate()))
			Expect(sut.Check()).To(MatchError(signature.ErrNotACertificate))
		},
		Entry("an empty chain", func(string) []string { return nil }),
		Entry("a certificate that is not base64", func(string) []string { return []string{"!!"} }),
		Entry("a certificate cut short", func(string) []string { return []string{"AAAA"} }),
		Entry("an authority that is not a certificate", func(c string) []string { return []string{c, "AAAA"} }),
	)

	DescribeTable("fails when a field besides the attributes changes",
		func(change func(*ledger.Record)) {
			sut.forSignedBatch()
			change(&sut.batch)
			Expect(sut.Check()).To(MatchError(errSignatureInvalid))
		},
		Entry("the time", func(r *ledger.Record) { r.At = r.At.Add(time.Microsecond) }),
		Entry("the observed time", func(r *ledger.Record) { r.Observed = r.Observed.Add(time.Microsecond) }),
		Entry("the level", func(r *ledger.Record) { r.SeverityNumber = 13 }),
		Entry("the level's text", func(r *ledger.Record) { r.SeverityText = "WARN" }),
		Entry("the event", func(r *ledger.Record) { r.Event = "hotline.request" }),
		Entry("the resource", func(r *ledger.Record) { r.Resource = nil }),
	)
})

// batchSignatureSUT is one batch record signed by a vault's key, and the
// chain its batch certificate record keeps, which a test may change before
// its signature is checked.
type batchSignatureSUT struct {
	batch ledger.Record
	chain []string
}

// forSignedBatch is a batch record of one root, signed in the batch
// format.
func (s *batchSignatureSUT) forSignedBatch() {
	Expect(s.SignWithKeyType("")).WithOffset(1).To(Succeed())
}

// SignWithKeyType makes the batch record of one root and signs it in the
// batch format with a vault's key of type keyType, the default when empty.
func (s *batchSignatureSUT) SignWithKeyType(keyType string) error {
	at := time.UnixMicro(1_700_000_000_000_000)
	keys := vault.HourlyKeys{Service: "hotline-proxy", Type: keyType}
	signer := vault.New(time.Hour, nil, nil, keys, at).Signer(keys, at)
	s.batch = ledger.Record{
		Attrs: []attribute.KeyValue{attribute.String("hotline.batch.root", "sha256:00")},
		At:    at, Observed: at,
		SeverityNumber: 9, SeverityText: "INFO", Event: "hotline.ledger.batch",
		Resource: []attribute.KeyValue{attribute.String("service.name", "hotline-proxy")},
	}
	s.chain = append([]string{signer.Certificate()}, signer.Authorities()...)
	digest := ledger.SignedDigest(ledger.BatchFormat, s.batch)
	signatures, err := signer.Sign([][]byte{digest[:]})
	if err == nil {
		s.batch.Attrs = ledger.WithSignature(s.batch.Attrs, signer.Algorithm(), signatures[0])
	}
	return err
}

// Certificate is the batch certificate, as its record keeps it.
func (s *batchSignatureSUT) Certificate() string { return s.chain[0] }

// KeepChain makes chain the one the batch certificate record keeps.
func (s *batchSignatureSUT) KeepChain(chain []string) { s.chain = chain }

// SetAttribute sets the batch's attribute name to another text.
func (s *batchSignatureSUT) SetAttribute(name, text string) {
	attrs := make([]attribute.KeyValue, 0, len(s.batch.Attrs))
	for _, kv := range s.batch.Attrs {
		if string(kv.Key) == name {
			kv = attribute.String(name, text)
		}
		attrs = append(attrs, kv)
	}
	s.batch.Attrs = attrs
}

// Check checks the batch's signature in the batch format.
func (s *batchSignatureSUT) Check() error { return s.CheckAs(ledger.BatchFormat) }

// CheckAs checks the batch's signature under the format word format.
func (s *batchSignatureSUT) CheckAs(format string) error {
	_, err := checkSignature(format, s.batch, s.chain)
	return err
}
