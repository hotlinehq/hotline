package ingress

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"log/slog"
	"math/big"
	"sync"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	proxyconfig "hotline-proxy-config"
	"hotline-proxy/internal/clock"
)

var _ = Describe("Certificates that a secret store issues", func() {
	sut := issuedSUT{}

	It("are asked for once when many apps call a new site at once", func() {
		sut.forStoreThatAnswersOnceAllWait(8)
		certificates := sut.HandshakesAtOnce(8)
		Expect(certificates).To(HaveLen(8))
		Expect(certificates).To(HaveEach(BeIdenticalTo(certificates[0])))
		Expect(sut.Asked()).To(Equal(1))
	})

	It("are not shown once they have ended, also just after the store was asked in vain", func() {
		sut.forStoreThatGoesDown()
		first, err := sut.Handshake()
		Expect(err).NotTo(HaveOccurred())
		sut.PassUntil(first.Leaf.NotAfter.Add(-5 * time.Second))
		Expect(sut.Handshake()).To(BeIdenticalTo(first))
		sut.PassUntil(first.Leaf.NotAfter.Add(time.Second))
		_, err = sut.Handshake()
		Expect(err).To(MatchError(proxyconfig.ErrSecretStoreDown))
	})

	It("are not shown once they have ended while the store was asked", func() {
		sut.forStoreThatAnswersSlowlyThatItIsDown(5 * time.Second)
		first, err := sut.Handshake()
		Expect(err).NotTo(HaveOccurred())
		sut.PassUntil(first.Leaf.NotAfter.Add(-3 * time.Second))
		_, err = sut.Handshake()
		Expect(err).To(MatchError(proxyconfig.ErrSecretStoreDown))
	})

	It("can be had for a site again after asking for it broke off", func() {
		sut.forStoreThatPanicsFirst()
		Expect(func() { _, _ = sut.Handshake() }).To(Panic())
		certificate, err := sut.Handshake()
		Expect(err).NotTo(HaveOccurred())
		Expect(certificate).NotTo(BeNil())
	})
})

// issuedSUT is the maker of certificates for one site, which a stand-in
// secret store issues. It is the store too, and the clock.
type issuedSUT struct {
	clock.Clock
	interceptor *interceptor
	now         time.Time
	// answer runs before the store answers, with how often it was asked,
	// and its error is the store's answer.
	answer func(asked int32) error
	asked  atomic.Int32
	// started are the handshakes still to come.
	started sync.WaitGroup
}

// forStoreThatAnswersOnceAllWait is a store that answers only once n
// handshakes are on their way, and had a while to ask it too.
func (s *issuedSUT) forStoreThatAnswersOnceAllWait(n int) {
	another := make(chan struct{})
	s.started.Add(n)
	s.forStore(func(asked int32) error {
		if asked == 2 {
			close(another)
		}
		s.started.Wait()
		select {
		case <-another:
		case <-time.After(200 * time.Millisecond): // nobody else asks
		}
		return nil
	})
}

// forStoreThatGoesDown is a store that is down from the second time on.
func (s *issuedSUT) forStoreThatGoesDown() { s.forStoreThatAnswersSlowlyThatItIsDown(0) }

// forStoreThatAnswersSlowlyThatItIsDown is the same, and takes a while to
// say so.
func (s *issuedSUT) forStoreThatAnswersSlowlyThatItIsDown(d time.Duration) {
	s.forStore(func(asked int32) error {
		if asked == 1 {
			return nil
		}
		s.now = s.now.Add(d)
		return proxyconfig.ErrSecretStoreDown
	})
}

// forStoreThatPanicsFirst is a store that only answers from the second time.
func (s *issuedSUT) forStoreThatPanicsFirst() {
	s.forStore(func(asked int32) error {
		if asked == 1 {
			panic("asking broke off")
		}
		return nil
	})
}

func (s *issuedSUT) forStore(answer func(asked int32) error) {
	s.now = time.UnixMicro(1_700_000_000_000_000)
	s.answer = answer
	s.asked.Store(0)
	s.interceptor = newInterceptor(&proxyconfig.Cert{Name: "sites", Issued: &proxyconfig.IssuingRole{}},
		signing{issuer: s, slots: 8, clock: s, logger: slog.New(slog.DiscardHandler)})
}

// Now is the time of the clock, and PassUntil moves it on.
func (s *issuedSUT) Now() time.Time         { return s.now }
func (s *issuedSUT) PassUntil(at time.Time) { s.now = at }

// Issue is the store's answer.
func (s *issuedSUT) Issue(_ *proxyconfig.IssuingRole, der []byte, life time.Duration) ([][]byte, error) {
	if err := s.answer(s.asked.Add(1)); err != nil {
		return nil, err
	}
	request, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: s.now.Add(-time.Minute), NotAfter: s.now.Add(life), DNSNames: request.DNSNames}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, request.PublicKey, key)
	return [][]byte{certificate}, err
}

// Handshake is the certificate one app is shown.
func (s *issuedSUT) Handshake() (*tls.Certificate, error) {
	return s.interceptor.TLSConfig("api.stripe.com").GetCertificate(&tls.ClientHelloInfo{ServerName: "api.stripe.com"})
}

// HandshakesAtOnce are the certificates n apps are shown that call at the
// same time.
func (s *issuedSUT) HandshakesAtOnce(n int) []*tls.Certificate {
	certificates := make([]*tls.Certificate, n)
	var apps sync.WaitGroup
	for i := range n {
		apps.Go(func() {
			defer GinkgoRecover()
			s.started.Done()
			certificate, err := s.Handshake()
			Expect(err).NotTo(HaveOccurred())
			certificates[i] = certificate
		})
	}
	apps.Wait()
	return certificates
}

// Asked is how often the store was asked.
func (s *issuedSUT) Asked() int { return int(s.asked.Load()) }
