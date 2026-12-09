package evidence_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"strconv"
	"sync"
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
		Expect(sut.ChainShown("api.vendor.example", "Vendor Authority")).To(BeIdenticalTo(first))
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

	It("builds a new chain when the same certificate comes with no authority above it", func() {
		sut.forEmptyStore()
		first := sut.ChainShown("api.vendor.example", "Vendor Authority")
		alone := sut.ChainShownAlone("api.vendor.example")
		Expect(alone).NotTo(BeIdenticalTo(first))
		Expect(alone).To(Equal(sut.ChainBuiltFreshAlone("api.vendor.example")))
	})

	It("keeps a chain for each vendor certificate", func() {
		sut.forEmptyStore()
		first := sut.ChainShown("api.vendor.example", "Vendor Authority")
		sut.ChainShown("files.vendor.example", "Vendor Authority")
		Expect(sut.ChainShown("api.vendor.example", "Vendor Authority")).To(BeIdenticalTo(first))
	})

	It("hands every call the same chain when many calls ask at once", func() {
		sut.forEmptyStore()
		Expect(sut.ChainsShownAtOnce(8, "api.vendor.example", "Vendor Authority")).To(HaveEach(Equal(sut.ChainBuiltFresh("api.vendor.example", "Vendor Authority"))))
	})

	It("starts again empty when full, so certificates no longer shown do not hold the room", func() {
		sut.forEmptyStore()
		first := sut.ChainShown("api.vendor.example", "Vendor Authority")
		sut.forOtherChainsShown(256)
		Expect(sut.ChainShown("api.vendor.example", "Vendor Authority")).NotTo(BeIdenticalTo(first))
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
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
		s.key = key
		s.start = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	}
}

// forOtherChainsShown has n other vendors show their certificates.
func (s *keptChainsSUT) forOtherChainsShown(n int) {
	for i := range n {
		s.ChainShown(strconv.Itoa(i)+".other.example", "Vendor Authority")
	}
}

// ChainShown is the chain the store hands back for a vendor that shows
// its certificate for host with authority's certificate above it.
func (s *keptChainsSUT) ChainShown(host, authority string) *evidence.CertificateChain {
	return s.kept.Of(s.certificates(host, authority))
}

// ChainShownAlone is the chain the store hands back for a vendor that
// shows its certificate for host with nothing above it.
func (s *keptChainsSUT) ChainShownAlone(host string) *evidence.CertificateChain {
	return s.kept.Of(s.certificates(host, "Vendor Authority")[:1])
}

// ChainBuiltFreshAlone is the same chain, built without the store.
func (s *keptChainsSUT) ChainBuiltFreshAlone(host string) *evidence.CertificateChain {
	return evidence.ChainOf(s.certificates(host, "Vendor Authority")[:1])
}

// ChainsShownAtOnce is what the store hands back to n calls on the same
// certificate, all asking at once.
func (s *keptChainsSUT) ChainsShownAtOnce(n int, host, authority string) []*evidence.CertificateChain {
	shown := make([][]*x509.Certificate, n)
	for i := range shown {
		shown[i] = s.certificates(host, authority)
	}
	chains := make([]*evidence.CertificateChain, n)
	var calls sync.WaitGroup
	for i := range n {
		calls.Go(func() { chains[i] = s.kept.Of(shown[i]) })
	}
	calls.Wait()
	return chains
}

// ChainBuiltFresh is the same chain, built without the store.
func (s *keptChainsSUT) ChainBuiltFresh(host, authority string) *evidence.CertificateChain {
	return evidence.ChainOf(s.certificates(host, authority))
}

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
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	made, err := x509.ParseCertificate(der)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	s.made[name+"/"+issuer] = made
	return made
}

func (s *keptChainsSUT) reparsed(c *x509.Certificate) *x509.Certificate {
	again, err := x509.ParseCertificate(c.Raw)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return again
}
