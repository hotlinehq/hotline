package proxyconfig_test

import (
	"crypto/tls"
	proxyconfig "hotline-proxy-config"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("The key exchanges the proxy takes", func() {
	sut := curvesSUT{}

	It("takes only exchanges mixed with ML-KEM on its own connections", func() {
		Expect(sut.PostQuantum()).To(Equal([]tls.CurveID{tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024}))
	})

	It("falls back to P-384 alone with apps and vendors, never to a 256-bit curve", func() {
		Expect(sut.WithP384()).To(Equal(append(sut.PostQuantum(), tls.CurveP384)))
		Expect(sut.WithP384()).NotTo(ContainElements(tls.X25519, tls.CurveP256))
	})

	It("gives each caller a list of its own", func() {
		sut.changeOneList()
		Expect(sut.PostQuantum()[0]).To(Equal(tls.X25519MLKEM768))
	})
})

// curvesSUT asks for the proxy's lists of key exchanges.
type curvesSUT struct{}

// PostQuantum is the list for the proxy's own connections.
func (curvesSUT) PostQuantum() []tls.CurveID { return proxyconfig.PostQuantumCurves() }

// WithP384 is the list for apps and vendors.
func (curvesSUT) WithP384() []tls.CurveID { return proxyconfig.CurvesWithP384() }

// changeOneList changes a list one caller got.
func (curvesSUT) changeOneList() { proxyconfig.PostQuantumCurves()[0] = tls.CurveP256 }
