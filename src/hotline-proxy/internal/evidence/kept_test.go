package evidence_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/evidence"
)

var _ = Describe("Kept certificate chains", func() {
	sut := keptChainsSUT{}

	It("builds a vendor's chain once and hands it back on every call", func() {
		sut.forEmptyStore()
		first := sut.ChainShown("api.vendor.example", "Vendor Authority")
		again := sut.ChainShown("api.vendor.example", "Vendor Authority")
		Expect(again).To(BeIdenticalTo(first))
		Expect(sut.ChainsKept()).To(Equal(1))
	})

	It("holds what the certificates themselves say", func() {
		sut.forEmptyStore()
		Expect(sut.ChainShown("api.vendor.example", "Vendor Authority")).To(Equal(sut.ChainBuiltFresh("api.vendor.example", "Vendor Authority")))
	})

	It("builds a new chain when the same certificate comes with another authority above it", func() {
		sut.forEmptyStore()
		first := sut.ChainShown("api.vendor.example", "Vendor Authority")
		other := sut.ChainShown("api.vendor.example", "Cross-signed Authority")
		Expect(other).NotTo(BeIdenticalTo(first))
		Expect(other).To(Equal(sut.ChainBuiltFresh("api.vendor.example", "Cross-signed Authority")))
	})

	It("keeps a chain for each vendor certificate", func() {
		sut.forEmptyStore()
		sut.ChainShown("api.vendor.example", "Vendor Authority")
		sut.ChainShown("files.vendor.example", "Vendor Authority")
		Expect(sut.ChainsKept()).To(Equal(2))
	})

	It("starts again empty when full, so certificates no longer shown do not hold the room", func() {
		sut.forEmptyStore()
		sut.forChainsShown(evidence.MostChainsKept)
		Expect(sut.ChainsKept()).To(Equal(evidence.MostChainsKept))
		sut.ChainShown("one.more.example", "Vendor Authority")
		Expect(sut.ChainsKept()).To(Equal(1))
	})
})

// keptChainsSUT is a store of vendor certificate chains, and a small
// certificate maker: one key signs every certificate, and the same names
// always give the same certificate, as a vendor shows on each connection.
type keptChainsSUT struct {
	kept  *evidence.KeptChains
	key   *ecdsa.PrivateKey
	made  map[string]*x509.Certificate
	start time.Time
}

// forEmptyStore is a store that keeps no chain yet.
func (s *keptChainsSUT) forEmptyStore() {
	s.kept = &evidence.KeptChains{}
	s.made = map[string]*x509.Certificate{}
	if s.key == nil {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		Expect(err).NotTo(HaveOccurred())
		s.key = key
		s.start = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	}
}

// forChainsShown has n different vendors show their certificates.
func (s *keptChainsSUT) forChainsShown(n int) {
	for i := range n {
		s.ChainShown(big.NewInt(int64(i)).String()+".vendor.example", "Vendor Authority")
	}
}

// ChainShown is the chain the store hands back for a vendor that shows
// its certificate for host with authority's certificate above it.
func (s *keptChainsSUT) ChainShown(host, authority string) *evidence.CertificateChain {
	return s.kept.Of(s.certificates(host, authority))
}

// ChainBuiltFresh is the same chain, built without the store.
func (s *keptChainsSUT) ChainBuiltFresh(host, authority string) *evidence.CertificateChain {
	return evidence.ChainOf(s.certificates(host, authority))
}

// ChainsKept is how many chains the store keeps.
func (s *keptChainsSUT) ChainsKept() int { return s.kept.Len() }

// certificates are host's certificate, always the same, and the
// authority's above it, each parsed afresh as a new connection's handshake
// does.
func (s *keptChainsSUT) certificates(host, authority string) []*x509.Certificate {
	return []*x509.Certificate{s.reparsed(s.certificate(host, "Vendor Authority")), s.reparsed(s.certificate(authority, authority))}
}

func (s *keptChainsSUT) certificate(name, issuer string) *x509.Certificate {
	if made, ok := s.made[name+"/"+issuer]; ok {
		return made
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(int64(len(s.made) + 1)),
		Subject:      pkix.Name{CommonName: name},
		Issuer:       pkix.Name{CommonName: issuer},
		NotBefore:    s.start,
		NotAfter:     s.start.Add(24 * time.Hour),
	}
	parent := &x509.Certificate{Subject: pkix.Name{CommonName: issuer}}
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &s.key.PublicKey, s.key)
	Expect(err).NotTo(HaveOccurred())
	made, err := x509.ParseCertificate(der)
	Expect(err).NotTo(HaveOccurred())
	s.made[name+"/"+issuer] = made
	return made
}

func (s *keptChainsSUT) reparsed(c *x509.Certificate) *x509.Certificate {
	again, err := x509.ParseCertificate(c.Raw)
	Expect(err).NotTo(HaveOccurred())
	return again
}
