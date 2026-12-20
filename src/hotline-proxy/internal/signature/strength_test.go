package signature_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"hotline-proxy/internal/signature"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("A key's strength", func() {
	sut := strengthSUT{}

	DescribeTable("a chain is post-quantum only when every key in it is",
		func(kinds []string, want bool) {
			sut.forChain(kinds)
			Expect(sut.ChainPostQuantum()).To(Equal(want))
		},
		Entry("one ML-DSA key", []string{"mldsa87"}, true),
		Entry("ML-DSA below ML-DSA", []string{"mldsa87", "mldsa44"}, true),
		Entry("ML-DSA below a P-256 root", []string{"mldsa87", "p256"}, false),
		Entry("an empty chain", []string{}, false),
	)

})

// strengthSUT is a chain of certificates, one for each key.
type strengthSUT struct {
	public crypto.PublicKey
	chain  []*x509.Certificate
}

// forChain is a chain of certificates, one for a new key of each kind.
func (s *strengthSUT) forChain(kinds []string) {
	s.chain = nil
	for _, kind := range kinds {
		s.forKey(kind)
		s.chain = append(s.chain, &x509.Certificate{PublicKey: s.public})
	}
}

// ChainPostQuantum is what the signature rules say of the chain.
func (s *strengthSUT) ChainPostQuantum() bool { return signature.ChainPostQuantum(s.chain) }

// forKey is a new public key of kind.
func (s *strengthSUT) forKey(kind string) {
	switch kind {
	case "ed25519":
		s.public, _, _ = ed25519.GenerateKey(rand.Reader)
	case "p256", "p384":
		curve := map[string]elliptic.Curve{"p256": elliptic.P256(), "p384": elliptic.P384()}[kind]
		key, _ := ecdsa.GenerateKey(curve, rand.Reader)
		s.public = &key.PublicKey
	case "rsa2048", "rsa3072":
		key, _ := rsa.GenerateKey(rand.Reader, map[string]int{"rsa2048": 2048, "rsa3072": 3072}[kind])
		s.public = &key.PublicKey
	case "mldsa44", "mldsa87":
		parameters := map[string]mldsa.Parameters{"mldsa44": mldsa.MLDSA44(), "mldsa87": mldsa.MLDSA87()}[kind]
		key, _ := mldsa.GenerateKey(parameters)
		s.public = key.Public()
	}
}
