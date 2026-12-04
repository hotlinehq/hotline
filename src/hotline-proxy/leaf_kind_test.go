package proxy_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	proxy "hotline-proxy"
)

var _ = Describe("The key of a host's certificate", func() {
	sut := leafKindSUT{}

	DescribeTable("is ML-DSA-87 only for an app that offers it over TLS 1.3, under an ML-DSA authority",
		func(authority string, versions []uint16, schemes []tls.SignatureScheme, want string) {
			sut.forAuthority(authority)
			sut.forHello(versions, schemes)
			Expect(sut.Kind()).To(Equal(want))
		},
		Entry("TLS 1.3 offering ML-DSA-87", "ML-DSA-87", []uint16{tls.VersionTLS13, tls.VersionTLS12}, []tls.SignatureScheme{tls.MLDSA87, tls.ECDSAWithP256AndSHA256}, "ml-dsa-87"),
		Entry("an ML-DSA-44 authority, the app offering ML-DSA-87", "ML-DSA-44", []uint16{tls.VersionTLS13}, []tls.SignatureScheme{tls.MLDSA87}, "ml-dsa-87"),
		Entry("TLS 1.3 without ML-DSA-87, as most apps today", "ML-DSA-87", []uint16{tls.VersionTLS13}, []tls.SignatureScheme{tls.MLDSA44, tls.ECDSAWithP256AndSHA256}, "p-384"),
		Entry("only TLS 1.2, though offering ML-DSA-87", "ML-DSA-87", []uint16{tls.VersionTLS12}, []tls.SignatureScheme{tls.MLDSA87}, "p-384"),
		Entry("no versions and no signature schemes", "ML-DSA-87", nil, nil, "p-384"),
		Entry("an ECDSA authority, the app offering ML-DSA-87", "ECDSA P-384", []uint16{tls.VersionTLS13}, []tls.SignatureScheme{tls.MLDSA87}, "p-384"),
	)
})

// leafKindSUT is one interception authority and one app's hello.
type leafKindSUT struct {
	authority *tls.Certificate
	hello     *tls.ClientHelloInfo
}

// forAuthority is a self-signed certificate authority with a key of kind.
func (s *leafKindSUT) forAuthority(kind string) {
	var key crypto.Signer
	switch kind {
	case "ML-DSA-87":
		key, _ = mldsa.GenerateKey(mldsa.MLDSA87())
	case "ML-DSA-44":
		key, _ = mldsa.GenerateKey(mldsa.MLDSA44())
	default:
		key, _ = ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	Expect(err).NotTo(HaveOccurred())
	leaf, err := x509.ParseCertificate(der)
	Expect(err).NotTo(HaveOccurred())
	s.authority = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// forHello is an app's hello offering versions and signature schemes.
func (s *leafKindSUT) forHello(versions []uint16, schemes []tls.SignatureScheme) {
	s.hello = &tls.ClientHelloInfo{SupportedVersions: versions, SignatureSchemes: schemes}
}

// Kind is the kind of key the proxy picks.
func (s *leafKindSUT) Kind() string { return proxy.LeafKindFor(s.hello, s.authority) }
