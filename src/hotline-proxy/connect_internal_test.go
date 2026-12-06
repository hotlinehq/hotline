package proxy

// A small test of the certificates the proxy keeps that no scenario
// reaches: more hosts than there are slots, which would take thousands of
// tunnels.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"hash/maphash"
	"io"
	"log/slog"
	"math/big"
	"strconv"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/config"
)

var _ = Describe("Certificates kept for more hosts than there are slots", func() {
	sut := interceptorSUT{}

	It("keeps at most one certificate per slot, and makes a pushed-out host's certificate again", func() {
		sut.forAnAuthority()
		first := sut.CertificateFor("host-0.example")
		sut.CertificatesForHosts(2 * leafSlots)
		Expect(sut.Kept()).To(BeNumerically("<=", leafSlots))
		Expect(sut.Kept()).To(BeNumerically(">", leafSlots/2))
		sut.CertificateFor(sut.AnotherHostInTheSlotOf("host-0.example"))
		Expect(sut.CertificateFor("host-0.example")).NotTo(BeIdenticalTo(first))
	})
})

// interceptorSUT is the part of the proxy that makes the certificates it
// shows apps inside tunnels, under a P-256 certificate authority, for apps
// that do not offer ML-DSA-87.
type interceptorSUT struct {
	interceptor *interceptor
}

func (s *interceptorSUT) forAnAuthority() {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	Expect(err).NotTo(HaveOccurred())
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test authority"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(48 * time.Hour),
		IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	Expect(err).NotTo(HaveOccurred())
	leaf, err := x509.ParseCertificate(der)
	Expect(err).NotTo(HaveOccurred())
	authority := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
	s.interceptor = newInterceptor(&config.TLS{Certificate: authority}, SystemClock{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// CertificateFor is the certificate the proxy shows for host.
func (s *interceptorSUT) CertificateFor(host string) *tls.Certificate {
	cert, err := s.interceptor.leaf(host, &tls.ClientHelloInfo{ServerName: host})
	Expect(err).NotTo(HaveOccurred())
	return cert
}

// CertificatesForHosts asks for the certificates of n hosts, each new.
func (s *interceptorSUT) CertificatesForHosts(n int) {
	for k := range n {
		s.CertificateFor("other-" + strconv.Itoa(k) + ".example")
	}
}

// AnotherHostInTheSlotOf is a new host whose certificate takes the same
// slot as host's.
func (s *interceptorSUT) AnotherHostInTheSlotOf(host string) string {
	slot := maphash.String(s.interceptor.seed, host) % leafSlots
	for k := 0; ; k++ {
		other := "same-slot-" + strconv.Itoa(k) + ".example"
		if maphash.String(s.interceptor.seed, other)%leafSlots == slot {
			return other
		}
	}
}

// Kept is how many certificates the proxy keeps.
func (s *interceptorSUT) Kept() int {
	s.interceptor.mu.Lock()
	defer s.interceptor.mu.Unlock()
	return len(s.interceptor.leaves)
}
