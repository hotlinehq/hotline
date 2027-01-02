package proxyconfig_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	proxyconfig "hotline-proxy-config"
)

// Whoever writes the config chooses for each secret where it comes from: a
// file, an environment variable or a secret store (Peter, 2027-01-01,
// secret stores decision 2).
var _ = Describe("A secret store", func() {
	It("gives any setting a value", func() {
		sut := forSecretStores()
		sut.keeps("secret/hotline/otlp", "token", "s3cret")
		sut.section("telemetry: { otlp: { endpoint: https://c.example, headers: { x-key: { secretStore: main, path: secret/hotline/otlp, field: token } } } }")
		Expect(sut.Load().Telemetry.Exporter.Headers).To(HaveKeyWithValue("x-key", "s3cret"))
	})

	It("gives a certificate and its key", func() {
		sut := forSecretStores()
		cert, key := sut.newCertificate("proxy", time.Hour)
		sut.keeps("secret/hotline/proxy", "cert", cert)
		sut.keeps("secret/hotline/proxy", "key", key)
		sut.section("certs: { proxy: { cert: { secretStore: main, path: secret/hotline/proxy, field: cert }, key: { secretStore: main, path: secret/hotline/proxy, field: key } } }")
		Expect(sut.Load().Certs["proxy"].Certificate.Leaf.Subject.CommonName).To(Equal("proxy"))
	})

	It("gives a certificate and its key from one version, also when they change meanwhile", func() {
		sut := forSecretStores()
		sut.rotates("p")
		sut.section("certs: { proxy: { cert: { secretStore: main, path: p, field: cert }, key: { secretStore: main, path: p, field: key } } }")
		Expect(sut.Load().Certs).To(HaveKey("proxy"))
	})

	It("is never shown what it keeps in a problem, only where it is", func() {
		sut := forSecretStores()
		sut.keeps("secret/hotline/otlp", "address", "ftp://user:s3cret@c.example")
		sut.section("telemetry: { otlp: { endpoint: { secretStore: main, path: secret/hotline/otlp, field: address } } }")
		Expect(sut.Problem()).To(ContainSubstring("endpoint { secretStore: main, path: secret/hotline/otlp, field: address } is not a valid address"))
		Expect(sut.Problem()).NotTo(ContainSubstring("s3cret"))
	})

	It("that is down refuses the config only for now", func() {
		sut := forSecretStores()
		sut.fails(fmt.Errorf("%w: main: no route", proxyconfig.ErrSecretStoreDown))
		sut.section(storedHeader)
		Expect(sut.Refusal()).To(MatchError(proxyconfig.ErrSecretStoreDown))
		Expect(sut.Refusal()).NotTo(MatchError(proxyconfig.ErrInvalid))
	})

	It("that is down does not hide what else is wrong", func() {
		sut := forSecretStores()
		sut.fails(proxyconfig.ErrSecretStoreDown)
		sut.section(storedHeader)
		sut.section("specChecks: { maxRecordedErrors: 0 }")
		Expect(sut.Problem()).To(ContainSubstring("maxRecordedErrors"))
		Expect(sut.Refusal()).NotTo(MatchError(proxyconfig.ErrSecretStoreDown))
	})

	It("that is down says nothing wrong about the certificate it keeps", func() {
		sut := forSecretStores()
		sut.fails(proxyconfig.ErrSecretStoreDown)
		sut.section("certs: { proxy: { cert: { secretStore: main, path: p, field: cert }, key: { secretStore: main, path: p, field: key } } }")
		Expect(sut.Refusal()).NotTo(MatchError(proxyconfig.ErrInvalid))
	})

	DescribeTable("is refused when",
		func(stores, section, problem string) {
			sut := forSecretStores()
			sut.stores = stores
			sut.section(section)
			Expect(sut.Problem()).To(ContainSubstring(problem))
			Expect(sut.ProblemAwayFromTheMachine()).To(ContainSubstring(problem))
		},
		Entry("it says no kind", "main: {}", "", "secret store main needs its kind, openbao"),
		Entry("it has no address", "main: { openbao: { login: { kubernetes: { role: r } } } }", "", "secret store main needs an address, as https://host:port"),
		Entry("its address is no URL", "main: { openbao: { address: 'bao:8200', login: { kubernetes: { role: r } } } }", "", "needs an address, as https://host:port"),
		Entry("its address holds a password", "main: { openbao: { address: 'https://u:p@bao', login: { kubernetes: { role: r } } } }", "", "the address may hold no user name, password or query"),
		Entry("its namespace holds a line break", `main: { openbao: { address: 'https://bao', namespace: "a\r\nb", login: { kubernetes: { role: r } } } }`, "", "the namespace may not hold a line break"),
		Entry("it has no login", "main: { openbao: { address: 'https://bao' } }", "", "secret store main: login needs exactly one of token, kubernetes, appRole, jwt or certificate"),
		Entry("it has two logins", "main: { openbao: { address: 'https://bao', login: { kubernetes: { role: r }, token: { env: HOME } } } }", "", "needs exactly one of"),
		Entry("its login names no role", "main: { openbao: { address: 'https://bao', login: { kubernetes: { mount: k } } } }", "", "login.kubernetes.role is missing"),
		Entry("its mount leads elsewhere", "main: { openbao: { address: 'https://bao', login: { kubernetes: { role: r, mount: ../sys } } } }", "", `"../sys" is not a path in a secret store`),
		Entry("its token is written out", "main: { openbao: { address: 'https://bao', login: { token: s3cret } } }", "", "secret store main: login.token is read from { file: path } or { env: NAME }"),
		Entry("its token is in a store", "main: { openbao: { address: 'https://bao', login: { token: { secretStore: main, path: p, field: f } } } }", "", "secretStores.main.openbao.login.token: a secret store's own settings are read from"),
		Entry("its address is in a store", "main: { openbao: { address: { secretStore: main, path: p, field: f }, login: { kubernetes: { role: r } } } }", "", "secretStores.main.openbao.address: a secret store's own settings are read from"),
		Entry("a value names a store that is not there", bao, "records: { transform: [{ labels: { zone: { secretStore: gone, path: p, field: f } } }] }", "records.transform[0].labels.zone names the secret store gone, which is not in secretStores"),
		Entry("a value leaves out its field", bao, "records: { transform: [{ labels: { zone: { secretStore: main, path: p } } }] }", "a value is written out, or read from"),
		Entry("a path leads elsewhere", bao, "records: { transform: [{ labels: { zone: { secretStore: main, path: a/../../sys, field: f } } }] }", `"a/../../sys" is not a path in a secret store`),
	)

	DescribeTable("is never asked when",
		func(address, path, problem string) {
			sut := forSecretStores()
			sut.env["ADDRESS"] = address
			sut.stores = "main: { openbao: { address: { env: ADDRESS }, login: { kubernetes: { role: r } } } }"
			sut.fails(errRefusedByStore)
			sut.section(strings.Replace(storedHeader, "path: p", "path: "+path, 1))
			Expect(sut.Problem()).To(And(ContainSubstring(problem), Not(ContainSubstring("permission denied"))))
		},
		Entry("its address is broken", "http://[::1", "p", "secret store main needs an address, as https://host:port"),
		Entry("its address is of another kind", "ftp://bao", "p", "secret store main needs an address, as https://host:port"),
		Entry("the path leads elsewhere", "https://bao", "../sys", `"../sys" is not a path in a secret store`),
	)

	// The control plane keeps and sends the config, so a secret written out
	// is refused there, also next to a setting only the proxy can read.
	DescribeTable("lets no secret be written out next to a setting only the proxy can read, such as",
		func(stores, section, problem string) {
			sut := forSecretStores()
			sut.stores = stores
			sut.section(section)
			Expect(sut.ProblemAwayFromTheMachine()).To(ContainSubstring(problem))
		},
		Entry("a token", "main: { openbao: { address: { env: A }, login: { token: s3cret } } }", "", "login.token is read from { file: path }"),
		Entry("one of two logins", "main: { openbao: { address: { env: A }, login: { token: s3cret, kubernetes: { role: r } } } }", "", "login.token is read from { file: path }"),
		Entry("the secret of an AppRole", "main: { openbao: { address: https://bao, login: { appRole: { roleId: { env: A }, secretId: s3cret } } } }", "", "login.appRole.secretId is read from { file: path }"),
		Entry("the key of a login", "main: { openbao: { address: https://bao, login: { certificate: { role: { env: A }, cert: { file: a }, key: s3cret } } } }", "", "login.certificate: key is read from { file: path }"),
		Entry("a password in the address", "main: { openbao: { address: 'https://u:p@bao', login: { kubernetes: { role: { env: A } } } } }", "", "the address may hold no user name, password or query"),
		Entry("a password in an address that is wrong otherwise", "main: { openbao: { address: 'https://u:p%ss@bao', login: { kubernetes: { role: { env: A } } } } }", "", "the address may hold no user name, password or query"),
		Entry("a token in an address that is wrong otherwise", "main: { openbao: { address: 'bao.example:8200?token=s3cret', login: { kubernetes: { role: { env: A } } } } }", "", "the address may hold no user name, password or query"),
		Entry("the key of a certificate", bao, "certs: { a: { cert: { file: a }, key: s3cret, fallback: { env: A } } }", "cert a: key is read from { file: path }"),
		Entry("the key of a certificate that is issued", bao, "certs: { a: { key: s3cret, issued: { secretStore: main, pkiMount: { env: A }, pkiRole: r } } }", "cert a is either read, with cert and key, or issued"),
	)

	It("is refused when it has no such field", func() {
		sut := forSecretStores()
		sut.section(storedHeader)
		Expect(sut.Problem()).To(ContainSubstring("telemetry.otlp.headers.x-key: the secret at p in the secret store main has no field f"))
	})

	It("is refused when it says no", func() {
		sut := forSecretStores()
		sut.fails(errRefusedByStore)
		sut.section(storedHeader)
		Expect(sut.Problem()).To(ContainSubstring("telemetry.otlp.headers.x-key: main: permission denied"))
	})

	It("is refused when its secrets are not YAML of its kind", func() {
		sut := forSecretStores()
		sut.stores = "main: [1]"
		Expect(sut.Problem()).To(ContainSubstring("is not valid YAML"))
	})

	It("warns when its address is not protected", func() {
		sut := forSecretStores()
		sut.stores = "main: { openbao: { address: 'http://bao:8200', login: { kubernetes: { role: r } } } }"
		Expect(sut.Load().Warnings).To(ContainElement(ContainSubstring("secret store main: its address is http://")))
	})

	DescribeTable("logs in with",
		func(login string, expected proxyconfig.OpenBaoLogin) {
			sut := forSecretStores()
			sut.env["SECRET"] = "s3cret"
			sut.stores = "main: { openbao: { address: 'https://bao:8200/', namespace: /team/, login: { " + login + " } } }"
			Expect(sut.Load().SecretStores["main"].OpenBao).To(Equal(&proxyconfig.OpenBao{Address: "https://bao:8200", Namespace: "team", Login: expected}))
		},
		Entry("a ready token", "token: { env: SECRET }", proxyconfig.OpenBaoLogin{Way: "token", Secret: "s3cret"}),
		Entry("Kubernetes", "kubernetes: { role: r }", proxyconfig.OpenBaoLogin{Way: "kubernetes", Mount: "kubernetes", Role: "r"}),
		Entry("Kubernetes at another path", "kubernetes: { role: r, mount: k8s/eu }", proxyconfig.OpenBaoLogin{Way: "kubernetes", Mount: "k8s/eu", Role: "r"}),
		Entry("AppRole", "appRole: { roleId: id, secretId: { env: SECRET } }", proxyconfig.OpenBaoLogin{Way: "appRole", Mount: "approle", Role: "id", Secret: "s3cret"}),
		Entry("JWT", "jwt: { role: r, token: { env: SECRET } }", proxyconfig.OpenBaoLogin{Way: "jwt", Mount: "jwt", Role: "r", Secret: "s3cret"}),
	)

	It("logs in with a certificate, and trusts the authority in a file", func() {
		sut := forSecretStores()
		cert, key := sut.newCertificate("proxy", time.Hour)
		sut.file("login.crt", cert)
		sut.file("login.key", key)
		sut.stores = "main: { openbao: { address: 'https://bao', caCert: login.crt, login: { certificate: { role: r, cert: { file: login.crt }, key: { file: login.key } } } } }"
		store := sut.Load().SecretStores["main"].OpenBao
		Expect(store.Login.Mount).To(Equal("cert"))
		Expect(store.Login.Certificate.Leaf.Subject.CommonName).To(Equal("proxy"))
		Expect(string(store.CAs)).To(Equal(cert))
	})
})

// An entry of certs is read from somewhere, or issued by a secret store,
// whose authority's key never leaves it (Peter, 2027-01-01, secret stores
// decision 3).
var _ = Describe("A certificate in the config", func() {
	It("is issued by a store, with others that take over when it is down", func() {
		sut := forCertificates()
		sut.section("certs: { sites: { issued: { secretStore: main, pkiMount: pki, pkiRole: hosts }, fallback: second }, second: { issued: { secretStore: other, pkiMount: pki/two, pkiRole: hosts }, fallback: ca }, ca: " + readFrom("ca") + " }")
		sites := sut.Load().Certs["sites"]
		Expect(sites.Issued).To(Equal(&proxyconfig.IssuingRole{Store: sut.Load().SecretStores["main"], PKIMount: "pki", PKIRole: "hosts"}))
		Expect(sites.Fallback.Issued.Store.Name).To(Equal("other"))
		Expect(sites.Last().Name).To(Equal("ca"))
	})

	DescribeTable("is refused when",
		func(entries, problem string) {
			sut := forCertificates()
			sut.section("certs: { " + entries + " }")
			Expect(sut.Problem()).To(ContainSubstring(problem))
			Expect(sut.ProblemAwayFromTheMachine()).To(ContainSubstring(problem))
		},
		Entry("it is a plain path", "a: { cert: a.crt, key: a.key }", "cert a: cert is read from { file: path } or { env: NAME }"),
		Entry("it says nothing", "a:", "cert a: cert is read from"),
		Entry("it has no key", "a: { cert: { file: shown.crt } }", "cert a: key is read from"),
		Entry("it is both read and issued", "a: { cert: { file: shown.crt }, issued: { secretStore: main, pkiMount: p, pkiRole: r } }", "cert a is either read, with cert and key, or issued by a secret store, not both"),
		Entry("it has a fallback but is read", "a: { cert: { file: shown.crt }, key: { file: shown.key }, fallback: a }", "cert a: fallback is only for an entry with issued"),
		Entry("its issuer names no role", "a: { issued: { secretStore: main, pkiMount: pki } }", "cert a: issued needs secretStore, pkiMount and pkiRole"),
		Entry("its store alone is named", "a: { issued: { secretStore: main } }", "cert a: issued needs secretStore, pkiMount and pkiRole"),
		Entry("its store is not there", "a: { issued: { secretStore: gone, pkiMount: pki, pkiRole: r } }", "cert a names the secret store gone, which is not in secretStores"),
		Entry("its role leads elsewhere", "a: { issued: { secretStore: main, pkiMount: pki, pkiRole: ../root } }", `cert a: pkiRole: "../root" is not a path`),
		Entry("its fallback is not there", "a: { issued: { secretStore: main, pkiMount: pki, pkiRole: r }, fallback: gone }", "cert a: fallback names the cert gone, which is not in certs"),
		Entry("its fallbacks go in a circle", "a: { issued: { secretStore: main, pkiMount: pki, pkiRole: r }, fallback: b }, b: { issued: { secretStore: main, pkiMount: pki, pkiRole: r }, fallback: a }", "cert b: its fallbacks lead back to itself"),
		Entry("its fallback's key comes from a store", "a: { issued: { secretStore: main, pkiMount: pki, pkiRole: r }, fallback: b }, b: { cert: { file: ca.crt }, key: { secretStore: main, path: ca, field: key } }", "cert a: fallback: cert b signs certificates, so its key may not be read from a secret store"),
	)

	It("is refused as a fallback when it cannot sign", func() {
		sut := forCertificates()
		sut.section("certs: { a: { issued: { secretStore: main, pkiMount: pki, pkiRole: r }, fallback: b }, b: " + readFrom("shown") + " }")
		Expect(sut.Problem()).To(ContainSubstring("cert a: fallback: cert b is not a certificate authority, so it cannot sign"))
	})

	DescribeTable("that signs is refused when its key comes from a store, for",
		func(use string) {
			sut := forCertificates()
			sut.keeps("ca", "key", sut.read("ca.key"))
			sut.section(use + "\ncerts: { ca: { cert: { file: ca.crt }, key: { secretStore: main, path: ca, field: key } } }")
			Expect(sut.Problem()).To(ContainSubstring("cert ca is a certificate authority, so its key may not be read from a secret store"))
			Expect(sut.ProblemAwayFromTheMachine()).To(ContainSubstring("cert ca signs certificates, so its key may not be read from a secret store"))
		},
		Entry("the sites apps call", "# connect: { cert: ca }"),
		Entry("the sites of a TLS listener", "# tls: { cert: ca, mode: sign }"),
		Entry("the ledger", "ledger: { signing: { cert: ca } }"),
	)

	It("signs for sites and for the ledger when a store issues it", func() {
		sut := forCertificates()
		sut.section("# connect: { cert: sites }\nledger: { signing: { cert: sites } }\ncerts: { sites: { issued: { secretStore: main, pkiMount: pki, pkiRole: r }, fallback: ca }, ca: " + readFrom("ca") + " }")
		cfg := sut.Load()
		Expect(cfg.Listeners[0].Connect.Authority.Issued.PKIRole).To(Equal("r"))
		Expect(cfg.Ledger.Signing.Authority.Fallback.Name).To(Equal("ca"))
	})

	It("is shown to a collector, by its name", func() {
		sut := forCertificates()
		sut.section("telemetry: { otlp: { endpoint: https://c.example, tls: { cert: shown } } }\ncerts: { shown: " + readFrom("shown") + " }")
		Expect(sut.Load().Telemetry.Exporter.Certificate.Leaf.Subject.CommonName).To(Equal("shown"))
	})

	DescribeTable("is not shown when it is",
		func(use, problem string) {
			sut := forCertificates()
			sut.section(use + "\ncerts: { ca: " + readFrom("ca") + ", issued: { issued: { secretStore: main, pkiMount: pki, pkiRole: r }, fallback: ca } }")
			Expect(sut.Problem()).To(ContainSubstring(problem))
		},
		Entry("issued, to apps", "# tls: { cert: issued }", "listener proxy: tls: cert issued is issued by a secret store for each site or key that needs one, so it cannot be shown here"),
		Entry("issued, to a collector", "telemetry: { otlp: { endpoint: https://c.example, tls: { cert: issued } } }", "exporter https://c.example: tls: cert issued is issued by a secret store"),
		Entry("an authority, to a collector", "telemetry: { otlp: { endpoint: https://c.example, tls: { cert: ca } } }", "exporter https://c.example: tls: cert ca is a certificate authority, which the proxy does not show to a collector"),
		Entry("missing, to a collector", "telemetry: { otlp: { endpoint: https://c.example, tls: { cert: gone } } }", "exporter https://c.example: tls names the cert gone, which is not in certs"),
	)

	It("that is an authority is refused when its key comes from a store, also when nothing uses it", func() {
		sut := forCertificates()
		sut.keeps("ca", "cert", sut.read("ca.crt"))
		sut.keeps("ca", "key", sut.read("ca.key"))
		sut.section("certs: { a: { cert: { secretStore: main, path: ca, field: cert }, key: { secretStore: main, path: ca, field: key } } }")
		Expect(sut.Problem()).To(ContainSubstring("cert a is a certificate authority, so its key may not be read from a secret store"))
	})

	It("warns when nothing takes over while its store is down", func() {
		sut := forCertificates()
		sut.section("certs: { a: { issued: { secretStore: main, pkiMount: pki, pkiRole: r } } }")
		Expect(sut.Load().Warnings).To(ContainElement("cert a: there is no fallback, so no new certificate is made while the secret store cannot be reached"))
	})

	It("warns when its fallback stops with it", func() {
		sut := forCertificates()
		sut.section("certs: { a: { issued: { secretStore: main, pkiMount: pki, pkiRole: r }, fallback: b }, b: { issued: { secretStore: main, pkiMount: pki, pkiRole: r } } }")
		Expect(sut.Load().Warnings).To(ContainElement("cert a: its fallback b is issued by the same secret store, so both stop when it cannot be reached"))
	})

	It("is refused once it has expired", func() {
		sut := forCertificates()
		cert, key := sut.newCertificate("old", -time.Hour)
		sut.env["CERT"], sut.env["KEY"] = cert, key
		sut.section("certs: { old: { cert: { env: CERT }, key: { env: KEY } } }")
		Expect(sut.Problem()).To(ContainSubstring("cert old: the certificate in { env: CERT } expired on"))
		Expect(sut.Problem()).NotTo(ContainSubstring("PRIVATE KEY"))
	})
})

// bao is a store named main.
const bao = "main: { openbao: { address: 'https://bao:8200', login: { kubernetes: { role: r } } } }"

// storedHeader is a header whose value the store main keeps.
const storedHeader = "telemetry: { otlp: { endpoint: https://c.example, headers: { x-key: { secretStore: main, path: p, field: f } } } }"

var errRefusedByStore = errors.New("main: permission denied")

// readFrom is an entry of certs read from the files of name.
func readFrom(name string) string {
	return "{ cert: { file: " + name + ".crt }, key: { file: " + name + ".key } }"
}

// secretStoresSUT is a config with secret stores, what they keep, and the
// files and the environment of the proxy's machine.
type secretStoresSUT struct {
	dir      string
	stores   string
	sections string
	env      map[string]string
	kept     map[string]map[string]string
	failure  error
	// rotating is a path where each read finds another certificate and key.
	rotating string
}

func forSecretStores() *secretStoresSUT {
	return &secretStoresSUT{dir: GinkgoT().TempDir(), stores: bao, env: map[string]string{"HOME": "/home/x"}, kept: map[string]map[string]string{}}
}

// forCertificates has two stores, and files with a certificate authority,
// ca, and a certificate to show, shown.
func forCertificates() *secretStoresSUT {
	s := forSecretStores()
	s.stores = bao + ", other: { openbao: { address: 'https://other:8200', login: { kubernetes: { role: r } } } }"
	for name, authority := range map[string]bool{"ca": true, "shown": false} {
		cert, key := s.certificate(name, time.Hour, authority)
		s.file(name+".crt", cert)
		s.file(name+".key", key)
	}
	return s
}

// keeps puts a field at a path in every store.
func (s *secretStoresSUT) keeps(path, field, value string) {
	if s.kept[path] == nil {
		s.kept[path] = map[string]string{}
	}
	s.kept[path][field] = value
}

// rotates has every store keep another certificate and key at path each
// time it is read.
func (s *secretStoresSUT) rotates(path string) { s.rotating = path }

// fails makes every store answer with err.
func (s *secretStoresSUT) fails(err error) { s.failure = err }

// section adds sections to the config. One that starts with "# " is a part
// of the listener.
func (s *secretStoresSUT) section(section string) { s.sections += section + "\n" }

func (s *secretStoresSUT) file(name, content string) {
	Expect(os.WriteFile(filepath.Join(s.dir, name), []byte(content), 0o600)).WithOffset(1).To(Succeed())
}

func (s *secretStoresSUT) read(name string) string {
	data, err := fs.ReadFile(os.DirFS(s.dir), name)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(data)
}

// newCertificate is a certificate that signs nothing, and its key, valid
// for the time given.
func (s *secretStoresSUT) newCertificate(name string, valid time.Duration) (cert, key string) {
	return s.certificate(name, valid, false)
}

func (*secretStoresSUT) certificate(name string, valid time.Duration, authority bool) (cert, key string) {
	private, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	Expect(err).NotTo(HaveOccurred())
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-2 * time.Hour), NotAfter: time.Now().Add(valid),
		BasicConstraintsValid: true, IsCA: authority,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, private.Public(), private)
	Expect(err).NotTo(HaveOccurred())
	pkcs8, err := x509.MarshalPKCS8PrivateKey(private)
	Expect(err).NotTo(HaveOccurred())
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))
}

// Load loads the config, which must be good.
func (s *secretStoresSUT) Load() *proxyconfig.Config[string] {
	cfg, err := s.load()
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return cfg
}

// Refusal is why the config is refused.
func (s *secretStoresSUT) Refusal() error {
	_, err := s.load()
	Expect(err).WithOffset(1).To(HaveOccurred())
	return err
}

// Problem is what is wrong with the config.
func (s *secretStoresSUT) Problem() string {
	_, err := s.load()
	Expect(err).WithOffset(1).To(MatchError(proxyconfig.ErrInvalid))
	return err.Error()
}

// ProblemAwayFromTheMachine is what the control plane finds wrong with it.
func (s *secretStoresSUT) ProblemAwayFromTheMachine() string {
	_, err := proxyconfig.ValidateWithoutMachine(s.files(), s.path(), buildUnlessBroken)
	Expect(err).WithOffset(1).To(MatchError(proxyconfig.ErrInvalid))
	return err.Error()
}

func (s *secretStoresSUT) path() string { return filepath.Join(s.dir, "hotline-proxy.yaml") }

func (s *secretStoresSUT) files() proxyconfig.Files {
	config, sections := namedConfig, ""
	for line := range strings.Lines(s.sections) {
		if part, ofListener := strings.CutPrefix(line, "# "); ofListener {
			config = strings.Replace(config, "    address: tcp://127.0.0.1:0\n", "    address: tcp://127.0.0.1:0\n    "+part, 1)
			continue
		}
		sections += line
	}
	return proxyconfig.Named(map[string][]byte{
		s.path():                             []byte(config + "secretStores: { " + s.stores + " }\n" + sections),
		filepath.Join(s.dir, "specs/a.yaml"): []byte("openapi: 3.2.0\n"),
	})
}

func (s *secretStoresSUT) load() (*proxyconfig.Config[string], error) {
	lookup := func(name string) (string, bool) { v, set := s.env[name]; return v, set }
	readSecret := func(_ *proxyconfig.SecretStore, path string) (map[string]string, error) {
		if path == s.rotating {
			cert, key := s.newCertificate("proxy", time.Hour)
			return map[string]string{"cert": cert, "key": key}, nil
		}
		return s.kept[path], s.failure
	}
	return proxyconfig.Load(s.files(), s.path(), time.Now(), lookup, readSecret, buildUnlessBroken)
}
