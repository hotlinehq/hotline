package vault_test

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	proxyconfig "hotline-proxy-config"
	"hotline-proxy/internal/signature"
	"hotline-proxy/internal/vault"
)

func TestVault(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Vault Suite")
}

var _ = Describe("The vault", func() {
	sut := vaultSUT{}

	It("signs two batches at once with the same key, each signature checking out", func() {
		sut.forVault()
		Expect(sut.SignaturesCheckingOutOfBatchesSignedAtOnce(8)).To(Equal(16))
	})

	It("never prints its private part", func() {
		sut.forVault()
		signer := sut.Signer()
		for _, text := range []string{fmt.Sprint(signer), fmt.Sprintf("%v %+v %#v %s", signer, signer, signer, signer)} {
			Expect(text).NotTo(ContainSubstring(signer.Certificate()))
			Expect(text).To(ContainSubstring("redacted"))
		}
	})

	It("gives the same key until it is an hour old, then a new one", func() {
		sut.forVault()
		first := sut.Signer()
		Expect(sut.SignerAfter(59 * time.Minute).Certificate()).To(Equal(first.Certificate()))
		Expect(sut.SignerAfter(time.Hour).Certificate()).NotTo(Equal(first.Certificate()))
	})

	It("gives a new key at once when the key type changes", func() {
		sut.forVault()
		first := sut.Signer()
		next := sut.SignerOfTypeAfter(signature.MLDSA44, time.Minute)
		Expect(next.Certificate()).NotTo(Equal(first.Certificate()))
		Expect(next.Algorithm()).To(Equal("ml-dsa-44"))
	})

	It("gives a new key at once, naming the new service, when the service name changes", func() {
		sut.forVault()
		first := sut.Signer()
		next := sut.SignerForServiceAfter("shop-proxy", time.Minute)
		Expect(next.Certificate()).NotTo(Equal(first.Certificate()))
		Expect(sut.ServiceNamedBy(next)).To(Equal("shop-proxy"))
	})

	It("cannot sign with a key type it does not know, and says so", func() {
		sut.forVaultOfKeyType("dsa")
		Expect(sut.SignOneDigest()).To(MatchError(ContainSubstring("unknown key type dsa")))
	})
})

var _ = Describe("A vault whose keys a secret store vouches for", func() {
	sut := issuedVaultSUT{}

	It("warns once while the store's clock is ahead, however often it asks", func() {
		sut.forStoreWithClockAhead()
		sut.AskTimes(3)
		Expect(sut.Warnings()).To(HaveLen(1))
		Expect(sut.Warnings()[0]).To(ContainSubstring("not valid now"))
	})

	It("refuses a certificate that names another service, which verify would refuse", func() {
		sut.forStoreThatIssuesTo("hotline-proxy")
		sut.SwitchToService("shop-proxy")
		sut.AskTimes(1)
		Expect(sut.Warnings()).To(HaveLen(1))
		Expect(sut.Warnings()[0]).To(ContainSubstring("it names the service hotline-proxy, and this proxy is shop-proxy"))
	})

	It("signs nothing with the key of another service, until the new one is there", func() {
		sut.forStoreThatIssues()
		Expect(sut.SignOneDigest()).To(Succeed())
		sut.SwitchToService("shop-proxy")
		Expect(sut.SignOneDigest()).To(MatchError(vault.ErrNotIssued))
		sut.AskTimes(1)
		Expect(sut.SignOneDigest()).To(Succeed())
	})

	It("signs on with the key before while another role is asked, so no batch is lost", func() {
		sut.forStoreThatIssues()
		sut.SwitchToRole("other-records")
		Expect(sut.SignOneDigest()).To(Succeed())
	})

	It("warns again when another role has the same problem", func() {
		sut.forStoreThatRefuses()
		sut.AskTimes(2)
		sut.SwitchToRole("other-records")
		sut.AskTimes(2)
		Expect(sut.Warnings()).To(HaveLen(2))
	})
})

var _ = Describe("Reading a batch certificate", func() {
	sut := certificateSUT{}

	It("names the service and covers the key's whole hour, in whole seconds", func() {
		made := time.Date(2026, 11, 26, 8, 0, 0, 500_000_000, time.UTC)
		sut.forBatchCertificateMadeAt(made)
		certificate := sut.Read()
		Expect(certificate.Subject.CommonName).To(Equal("hotline-proxy"))
		Expect(certificate.NotBefore).To(Equal(made.Truncate(time.Second)))
		Expect(certificate.NotAfter).To(Equal(made.Add(time.Hour).Truncate(time.Second).Add(time.Second)))
		Expect(certificate.IsCA).To(BeFalse())
		Expect(signature.SelfSigned(certificate)).To(BeTrue())
	})

	It("refuses text that is not base64", func() {
		sut.forText("!!")
		Expect(sut.ReadError()).To(MatchError(signature.ErrNotACertificate))
	})

	It("refuses text that is not a certificate", func() {
		sut.forText(base64.StdEncoding.EncodeToString([]byte("not a certificate")))
		Expect(sut.ReadError()).To(MatchError(signature.ErrNotACertificate))
	})

	It("tells a certificate another key signed from a self-signed one", func() {
		sut.forCertificateSignedByAnotherKey()
		Expect(signature.SelfSigned(sut.Read())).To(BeFalse())
	})

	It("checks an ECDSA signature only under its own algorithm's name", func() {
		sut.forECDSACertificate()
		Expect(sut.SignatureChecksOutAs("ecdsa-sha256")).To(BeTrue())
		Expect(sut.SignatureChecksOutAs("ed25519")).To(BeFalse())
	})

	It("checks an RSA signature only under an RSA algorithm's name", func() {
		sut.forRSACertificate()
		Expect(sut.SignatureChecksOutAs("rsa-pkcs1-sha256")).To(BeTrue())
		Expect(sut.SignatureChecksOutAs("ed25519")).To(BeFalse())
	})

	It("refuses a certificate for a key that cannot sign, such as an X25519 one", func() {
		sut.forX25519Certificate()
		Expect(sut.ReadError()).To(MatchError(signature.ErrNotACertificate))
	})

	Context("under an authority it cannot use", func() {
		sut := authoritySUT{}

		It("cannot sign when the authority's key cannot sign", func() {
			sut.forAuthorityHoldingKey("not a key")
			Expect(sut.SignOneDigest()).To(MatchError(vault.ErrAuthorityCannotSign))
		})

		It("cannot sign when the authority's key is not its certificate's", func() {
			sut.forAuthorityWithAnotherKey()
			Expect(sut.SignOneDigest()).To(HaveOccurred())
		})

		It("signs when the authority is whole, with the authority beside the certificate", func() {
			sut.forAuthority()
			Expect(sut.Signer().Authorities()).To(Equal([]string{sut.AuthorityCertificate()}))
			Expect(sut.SignOneDigest()).To(Succeed())
		})
	})
})

// vaultSUT is one vault of hourly keys, started at a fixed time.
type vaultSUT struct {
	vault *vault.Vault
	start time.Time
	keys  vault.HourlyKeys
}

// forVault is a vault of the default key type.
func (s *vaultSUT) forVault() { s.forVaultOfKeyType("") }

// forVaultOfKeyType is a vault of keys of type keyType.
func (s *vaultSUT) forVaultOfKeyType(keyType string) {
	s.start = time.UnixMicro(1_700_000_000_000_000)
	s.keys = vault.HourlyKeys{Service: "hotline-proxy", Type: keyType}
	s.vault = vault.New(time.Hour, nil, nil, s.keys, s.start)
}

// Signer is the signer the vault gives at its start.
func (s *vaultSUT) Signer() vault.Signer { return s.SignerAfter(0) }

// SignerAfter is the signer the vault gives once d has passed.
func (s *vaultSUT) SignerAfter(d time.Duration) vault.Signer {
	return s.vault.Signer(s.keys, s.start.Add(d))
}

// SignerOfTypeAfter is the signer the vault gives once d has passed, when
// the keys are now of type keyType.
func (s *vaultSUT) SignerOfTypeAfter(keyType string, d time.Duration) vault.Signer {
	s.keys.Type = keyType
	return s.SignerAfter(d)
}

// SignerForServiceAfter is the signer the vault gives once d has passed,
// when the keys now name service.
func (s *vaultSUT) SignerForServiceAfter(service string, d time.Duration) vault.Signer {
	s.keys.Service = service
	return s.SignerAfter(d)
}

// ServiceNamedBy is the service the signer's certificate names.
func (s *vaultSUT) ServiceNamedBy(signer vault.Signer) string {
	certificate, err := signature.ParseCertificate(signer.Certificate())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return certificate.Subject.CommonName
}

// SignOneDigest signs one digest with the signer of the vault's start.
func (s *vaultSUT) SignOneDigest() error {
	_, err := s.Signer().Sign([][]byte{make([]byte, 32)})
	return err
}

// SignaturesCheckingOutOfBatchesSignedAtOnce signs n batches of two
// digests each, all at the same time with the same signer, and counts the
// signatures that check out against the signer's certificate.
func (s *vaultSUT) SignaturesCheckingOutOfBatchesSignedAtOnce(n byte) int {
	signer := s.Signer()
	certificate, err := signature.ParseCertificate(signer.Certificate())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	var good atomic.Int32
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			defer GinkgoRecover()
			digest := make([]byte, 32)
			digest[0] = i
			signatures, err := signer.Sign([][]byte{digest, digest})
			Expect(err).NotTo(HaveOccurred())
			for _, sig := range signatures {
				if signature.Verify(certificate, signer.Algorithm(), digest, sig) {
					good.Add(1)
				}
			}
		})
	}
	wg.Wait()
	return int(good.Load())
}

// issuedVaultSUT is a vault whose keys a role of a stand-in secret store
// vouches for, asked every ten seconds, and what it logs.
type issuedVaultSUT struct {
	vault *vault.Vault
	keys  vault.HourlyKeys
	now   time.Time
	log   *bytes.Buffer
}

// forStoreWithClockAhead is a store whose certificates start a minute after
// the proxy asks.
func (s *issuedVaultSUT) forStoreWithClockAhead() {
	s.forStoreThatSigns(time.Minute, func(asked pkix.Name) pkix.Name { return asked })
}

// forStoreThatIssues is a store that issues what it is asked for.
func (s *issuedVaultSUT) forStoreThatIssues() {
	s.forStoreThatSigns(0, func(asked pkix.Name) pkix.Name { return asked })
}

// forStoreThatIssuesTo is a store whose role always names the same service.
func (s *issuedVaultSUT) forStoreThatIssuesTo(service string) {
	s.forStoreThatSigns(0, func(pkix.Name) pkix.Name { return pkix.Name{CommonName: service} })
}

// forStoreThatSigns is a store whose certificates start after a while and
// name what named makes of the name asked for.
func (s *issuedVaultSUT) forStoreThatSigns(after time.Duration, named func(asked pkix.Name) pkix.Name) {
	s.forStore(func(request *x509.CertificateRequest) ([][]byte, error) {
		_, signs, err := ed25519.GenerateKey(rand.Reader)
		Expect(err).NotTo(HaveOccurred())
		template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: named(request.Subject), Policies: []x509.OID{signature.BatchSigningPolicy()},
			NotBefore: s.now.Add(after), NotAfter: s.now.Add(time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, template, template, request.PublicKey, signs)
		return [][]byte{der}, err
	})
}

// forStoreThatRefuses is a store that refuses every request alike.
func (s *issuedVaultSUT) forStoreThatRefuses() {
	s.forStore(func(*x509.CertificateRequest) ([][]byte, error) { return nil, errRefused })
}

func (s *issuedVaultSUT) forStore(answer storeAnswer) {
	s.now = time.UnixMicro(1_700_000_000_000_000)
	s.log = &bytes.Buffer{}
	s.SwitchToRole("records")
	s.vault = vault.New(time.Hour, answer, slog.New(slog.NewTextHandler(s.log, nil)), s.keys, s.now)
}

// SwitchToRole has the config name another role of the store.
func (s *issuedVaultSUT) SwitchToRole(role string) {
	s.keys = vault.HourlyKeys{Service: "hotline-proxy", Authority: &proxyconfig.Cert{Name: "records", Issued: &proxyconfig.IssuingRole{
		Store: &proxyconfig.SecretStore{Name: "main", OpenBao: &proxyconfig.OpenBao{}}, PKIMount: "pki/cel", PKIRole: role,
	}}}
}

// SwitchToService has the config name another service.
func (s *issuedVaultSUT) SwitchToService(service string) { s.keys.Service = service }

// SignOneDigest signs one digest with the signer the vault gives now.
func (s *issuedVaultSUT) SignOneDigest() error {
	_, err := s.vault.Signer(s.keys, s.now).Sign([][]byte{make([]byte, 32)})
	s.vault.Stop() // no key is being made when the test goes on
	return err
}

// AskTimes asks the vault for its signer n times, ten seconds apart, and
// waits each time for the key it makes.
func (s *issuedVaultSUT) AskTimes(n int) {
	for range n {
		s.now = s.now.Add(10 * time.Second)
		s.vault.Signer(s.keys, s.now)
		s.vault.Stop()
	}
}

// Warnings are the lines logged so far.
func (s *issuedVaultSUT) Warnings() []string {
	return strings.Split(strings.TrimSpace(s.log.String()), "\n")
}

var errRefused = errors.New("the store refuses")

// storeAnswer stands in for a secret store that issues certificates.
type storeAnswer func(request *x509.CertificateRequest) ([][]byte, error)

func (answer storeAnswer) Issue(_ *proxyconfig.IssuingRole, der []byte, _ time.Duration) ([][]byte, error) {
	request, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return nil, err
	}
	return answer(request)
}

// certificateSUT is one certificate as text, and the key that signed it
// when the test made it.
type certificateSUT struct {
	text string
	sign func(digest []byte) []byte
}

// forText is text that may or may not be a certificate.
func (s *certificateSUT) forText(text string) { s.text = text }

// forBatchCertificateMadeAt is the certificate of a vault's key made at
// made.
func (s *certificateSUT) forBatchCertificateMadeAt(made time.Time) {
	s.text = vault.New(time.Hour, nil, nil, vault.HourlyKeys{Service: "hotline-proxy"}, made).Signer(vault.HourlyKeys{Service: "hotline-proxy"}, made).Certificate()
}

// forCertificateSignedByAnotherKey is an Ed25519 certificate that a key
// other than its own signed.
func (s *certificateSUT) forCertificateSignedByAnotherKey() {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, other, err := ed25519.GenerateKey(rand.Reader)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.text = base64.StdEncoding.EncodeToString(selfMade(public, other))
}

// forECDSACertificate is a self-signed P-256 certificate, and its key
// signs.
func (s *certificateSUT) forECDSACertificate() {
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.text = base64.StdEncoding.EncodeToString(selfMade(&private.PublicKey, private))
	s.sign = func(digest []byte) []byte {
		signature, err := ecdsa.SignASN1(rand.Reader, private, digest)
		Expect(err).NotTo(HaveOccurred())
		return signature
	}
}

// forRSACertificate is a self-signed RSA certificate, and its key signs.
func (s *certificateSUT) forRSACertificate() {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.text = base64.StdEncoding.EncodeToString(selfMade(&private.PublicKey, private))
	s.sign = func(digest []byte) []byte {
		signature, err := rsa.SignPKCS1v15(rand.Reader, private, crypto.SHA256, digest)
		Expect(err).NotTo(HaveOccurred())
		return signature
	}
}

// forX25519Certificate is a certificate for an X25519 key. Go makes no
// X25519 certificate, so an Ed25519 one has its key's name changed: both
// keys are 32 bytes written the same way.
func (s *certificateSUT) forX25519Certificate() {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	der := selfMade(public, private)
	ed25519Name, x25519Name := []byte{0x06, 0x03, 0x2b, 0x65, 0x70}, []byte{0x06, 0x03, 0x2b, 0x65, 0x6e}
	key := bytes.Index(der, append(ed25519Name, 0x03, 0x21))
	Expect(key).WithOffset(1).To(BeNumerically(">", 0))
	copy(der[key:], x25519Name)
	s.text = base64.StdEncoding.EncodeToString(der)
}

// Read reads the certificate, failing the test when it cannot.
func (s *certificateSUT) Read() *x509.Certificate {
	certificate, err := signature.ParseCertificate(s.text)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return certificate
}

// ReadError is why the text cannot be read as a certificate.
func (s *certificateSUT) ReadError() error {
	_, err := signature.ParseCertificate(s.text)
	return err
}

// SignatureChecksOutAs signs a digest with the certificate's key, and
// says whether the signature checks out under the algorithm's name.
func (s *certificateSUT) SignatureChecksOutAs(algorithm string) bool {
	digest := make([]byte, 32)
	return signature.Verify(s.Read(), algorithm, digest, s.sign(digest))
}

// selfMade is a certificate of public, valid for an hour from now, that
// signer signed.
func selfMade(public, signer any) []byte {
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, signer)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	return der
}

// authoritySUT is a vault whose keys a certificate authority signs, and
// that authority, whole or broken.
type authoritySUT struct {
	authority *proxyconfig.Cert
	now       time.Time
}

// forAuthority is a whole authority: its certificate and its own key.
func (s *authoritySUT) forAuthority() { s.forAuthorityHoldingKey(nil) }

// forAuthorityWithAnotherKey is an authority whose key is not its
// certificate's.
func (s *authoritySUT) forAuthorityWithAnotherKey() {
	_, other, err := ed25519.GenerateKey(rand.Reader)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.forAuthorityHoldingKey(other)
}

// forAuthorityHoldingKey is an authority that holds key as its private
// key; nil holds its own.
func (s *authoritySUT) forAuthorityHoldingKey(key any) {
	s.now = time.UnixMicro(1_700_000_000_000_000)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: s.now, NotAfter: s.now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	leaf, err := x509.ParseCertificate(der)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	if key == nil {
		key = private
	}
	s.authority = &proxyconfig.Cert{Name: "records", Certificate: &tls.Certificate{Certificate: [][]byte{der}, Leaf: leaf, PrivateKey: key}}
}

// Signer is the signer of a new vault under the authority.
func (s *authoritySUT) Signer() vault.Signer {
	keys := vault.HourlyKeys{Service: "hotline-proxy", Authority: s.authority}
	return vault.New(time.Hour, nil, nil, keys, s.now).Signer(keys, s.now)
}

// SignOneDigest signs one digest under the authority.
func (s *authoritySUT) SignOneDigest() error {
	_, err := s.Signer().Sign([][]byte{make([]byte, 32)})
	return err
}

// AuthorityCertificate is the authority's certificate as text.
func (s *authoritySUT) AuthorityCertificate() string {
	return base64.StdEncoding.EncodeToString(s.authority.Certificate.Certificate[0])
}
