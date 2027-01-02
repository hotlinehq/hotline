//go:build openbao

package openbao_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	proxyconfig "hotline-proxy-config"

	"hotline-proxy/internal/openbao"
	"hotline-proxy/internal/vault"
)

// These tests ask the OpenBao that "make openbao" starts, so what the fake
// one answers in every other test stays true. The roles they make there are
// those of docs/proxy-secret-stores.md.
var _ = Describe("A real OpenBao", func() {
	DescribeTable("lets the proxy log in and read a secret",
		func(way func(*realSUT)) {
			sut := forRealOpenBao()
			sut.Keep("secret", "hotline/otlp", map[string]string{"token": "s3cret"})
			way(sut)
			Expect(sut.Read("secret/hotline/otlp")).To(HaveKeyWithValue("token", "s3cret"))
		},
		Entry("with a ready token", (*realSUT).loginWithToken),
		Entry("as its pod, with Kubernetes", (*realSUT).loginWithKubernetes),
		Entry("with an AppRole", (*realSUT).loginWithAppRole),
		Entry("with a JWT", (*realSUT).loginWithJWT),
		Entry("with a TLS client certificate", (*realSUT).loginWithCertificate),
	)

	It("keeps secrets in the older engine too, which has no versions", func() {
		sut := forRealOpenBao()
		mount := sut.mount("kv", map[string]string{"version": "1"})
		sut.Keep(mount, "otlp", map[string]string{"token": "older"})
		sut.loginWithToken()
		Expect(sut.Read(mount + "/otlp")).To(HaveKeyWithValue("token", "older"))
	})

	It("shows a changed secret to who looks a minute later", func() {
		sut := forRealOpenBao()
		sut.Keep("secret", "hotline/changing", map[string]string{"token": "1"})
		sut.loginWithToken()
		sut.Read("secret/hotline/changing")
		sut.Keep("secret", "hotline/changing", map[string]string{"token": "2"})
		sut.Wait(61 * time.Second)
		Expect(sut.stores.Changed()).To(BeTrue())
		Expect(sut.Read("secret/hotline/changing")).To(HaveKeyWithValue("token", "2"))
	})

	It("refuses a path the login may not read, and a login it does not know", func() {
		sut := forRealOpenBao()
		sut.loginWithAppRole()
		_, err := sut.stores.Read(sut.store, "secret/hidden")
		Expect(err).To(MatchError(openbao.ErrRefused))
		sut.store.OpenBao.Login.Secret = "wrong"
		Expect(sut.stores.Reach(sut.newStore())).To(MatchError(ContainSubstring("cannot log in")))
	})

	It("issues certificates for the sites its role allows, by name and by address", func() {
		sut := forRealOpenBao()
		sut.loginWithToken()
		sut.forAuthorityOfSites()
		leaf, err := sut.Issue(&x509.CertificateRequest{DNSNames: []string{"api.vendor.example"}})
		Expect(err).NotTo(HaveOccurred())
		Expect(leaf.VerifyHostname("api.vendor.example")).To(Succeed())
		leaf, err = sut.Issue(&x509.CertificateRequest{IPAddresses: []net.IP{net.IPv4(192, 0, 2, 7)}})
		Expect(err).NotTo(HaveOccurred())
		Expect(leaf.VerifyHostname("192.0.2.7")).To(Succeed())
		_, err = sut.Issue(&x509.CertificateRequest{DNSNames: []string{"api.other.example"}})
		Expect(err).To(MatchError(openbao.ErrRefused))
	})

	DescribeTable("vouches for the hourly key that signs records",
		func(keyType string) {
			sut := forRealOpenBao()
			sut.loginWithToken()
			sut.forAuthorityOfRecords()
			leaf := sut.CertificateOfHourlyKey(keyType)
			Expect(leaf.Subject.CommonName).To(Equal("hotline-proxy"))
			Expect(leaf.IsCA).To(BeFalse())
		},
		Entry("the strongest kind", "ml-dsa-87"),
		Entry("the middle kind", "ml-dsa-65"),
		Entry("the smallest kind", "ml-dsa-44"),
		Entry("the older kind", "ed25519"),
	)
})

// realSUT is the proxy's secret stores with a real OpenBao in them, and an
// admin of that OpenBao. What the admin sets up has names of its own, so
// the tests can run again and again on one OpenBao.
type realSUT struct {
	stores  *openbao.Stores
	store   *proxyconfig.SecretStore
	account string
	admin   *http.Client
	address string
	suffix  string
	now     time.Time
	issued  *proxyconfig.IssuingRole
}

func forRealOpenBao() *realSUT {
	address := os.Getenv("HOTLINE_OPENBAO")
	if address == "" {
		address = "https://127.0.0.1:58200"
	}
	s := &realSUT{address: address, suffix: rand.Text()[:8], now: time.Now(), account: filepath.Join(GinkgoT().TempDir(), "token")}
	cas := s.authorityOfServer()
	pool := x509.NewCertPool()
	Expect(pool.AppendCertsFromPEM(cas)).To(BeTrue())
	s.admin = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13}}, Timeout: 10 * time.Second}
	DeferCleanup(s.admin.CloseIdleConnections)
	s.stores = openbao.New(openbao.Setup{Now: func() time.Time { return s.now }, Logger: slog.New(slog.NewTextHandler(GinkgoWriter, nil)), ServiceAccount: s.account})
	s.store = &proxyconfig.SecretStore{Name: "main", OpenBao: &proxyconfig.OpenBao{Address: address, CAs: cas}}
	s.write("PUT", "sys/policies/acl/hotline-proxy", map[string]any{"policy": `
		path "secret/data/hotline/*" { capabilities = ["read"] }
		path "+/sign/+" { capabilities = ["create", "update"] }
		path "+/cel/sign/+" { capabilities = ["create", "update"] }`})
	return s
}

// authorityOfServer is the certificate authority that the OpenBao made for
// itself, as it shows it.
func (s *realSUT) authorityOfServer() []byte {
	at, err := url.Parse(s.address)
	Expect(err).NotTo(HaveOccurred())
	var refused *tls.CertificateVerificationError
	Eventually(func() error {
		_, err := (&tls.Dialer{}).DialContext(GinkgoT().Context(), "tcp", at.Host)
		return err
	}).WithTimeout(20*time.Second).Should(Satisfy(func(err error) bool { return errors.As(err, &refused) }), `"make openbao" starts it`)
	shown := refused.UnverifiedCertificates
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: shown[len(shown)-1].Raw})
}

// write asks the OpenBao for something as its admin, and gives the answer.
func (s *realSUT) write(method, path string, body map[string]any) map[string]any {
	data, err := json.Marshal(body)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	req, err := http.NewRequestWithContext(GinkgoT().Context(), method, s.address+"/v1/"+path, bytes.NewReader(data))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	req.Header.Set("X-Vault-Token", "root")
	res, err := s.admin.Do(req)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	defer func() { _ = res.Body.Close() }()
	said, err := io.ReadAll(res.Body)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(res.StatusCode).WithOffset(1).To(BeNumerically("<", 300), "%s: %s", path, said)
	var answer struct {
		Data map[string]any `json:"data"`
		Auth map[string]any `json:"auth"`
	}
	_ = json.Unmarshal(said, &answer) // many answers are empty
	if answer.Auth != nil {
		return answer.Auth
	}
	return answer.Data
}

// mount switches on an engine at a path of its own.
func (s *realSUT) mount(kind string, options map[string]string) string {
	path := kind + "-" + s.suffix
	s.write("POST", "sys/mounts/"+path, map[string]any{"type": kind, "options": options})
	return path
}

// wayIn switches on a way to log in at a path of its own.
func (s *realSUT) wayIn(kind string) string {
	path := kind + "-" + s.suffix
	s.write("POST", "sys/auth/"+path, map[string]any{"type": kind})
	return path
}

// Keep keeps a secret at a path of the engine at mount.
func (s *realSUT) Keep(mount, path string, fields map[string]string) {
	if mount == "secret" {
		s.write("POST", "secret/data/"+path, map[string]any{"data": fields})
		return
	}
	body := map[string]any{}
	for name, value := range fields {
		body[name] = value
	}
	s.write("POST", mount+"/"+path, body)
	s.write("PUT", "sys/policies/acl/hotline-"+mount, map[string]any{"policy": `path "` + mount + `/*" { capabilities = ["read"] }`})
}

func (s *realSUT) login(way proxyconfig.OpenBaoLogin) { s.store.OpenBao.Login = way }

// newStore has the settings as they are now, as a loaded config has.
func (s *realSUT) newStore() *proxyconfig.SecretStore {
	settings := *s.store.OpenBao
	s.store = &proxyconfig.SecretStore{Name: s.store.Name, OpenBao: &settings}
	return s.store
}

func (s *realSUT) loginWithToken() {
	token := s.write("POST", "auth/token/create", map[string]any{"policies": []string{"hotline-proxy", "hotline-kv-" + s.suffix}, "ttl": "1h"})
	s.login(proxyconfig.OpenBaoLogin{Way: "token", Secret: text(token["client_token"])})
}

// loginWithKubernetes has a pretend Kubernetes that knows one pod by its
// token.
func (s *realSUT) loginWithKubernetes() {
	token, _ := jwt(map[string]any{"iss": "kubernetes/serviceaccount", "sub": "system:serviceaccount:shop:hotline-proxy", "kubernetes.io/serviceaccount/namespace": "shop",
		"kubernetes.io/serviceaccount/service-account.name": "hotline-proxy", "kubernetes.io/serviceaccount/service-account.uid": "1"})
	Expect(os.WriteFile(s.account, []byte(token), 0o600)).To(Succeed())
	host := os.Getenv("HOTLINE_OPENBAO_SEES_US_AT")
	if host == "" {
		host = "127.0.0.1"
	}
	listener, err := (&net.ListenConfig{}).Listen(GinkgoT().Context(), "tcp", ":0")
	Expect(err).NotTo(HaveOccurred())
	kubernetes := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"apiVersion":"authentication.k8s.io/v1","kind":"TokenReview","status":{"authenticated":true,
			"user":{"username":"system:serviceaccount:shop:hotline-proxy","uid":"1"}}}`)
	}))
	_ = kubernetes.Listener.Close()
	kubernetes.Listener = listener
	kubernetes.Start()
	DeferCleanup(kubernetes.Close)
	_, port, err := net.SplitHostPort(listener.Addr().String())
	Expect(err).NotTo(HaveOccurred())
	at := s.wayIn("kubernetes")
	s.write("POST", "auth/"+at+"/config", map[string]any{"kubernetes_host": "http://" + net.JoinHostPort(host, port), "kubernetes_ca_cert": string(s.store.OpenBao.CAs), "disable_local_ca_jwt": true})
	s.write("POST", "auth/"+at+"/role/proxies", map[string]any{
		"bound_service_account_names": "hotline-proxy", "bound_service_account_namespaces": "shop", "token_policies": "hotline-proxy", "token_ttl": "1h"})
	s.login(proxyconfig.OpenBaoLogin{Way: "kubernetes", Mount: at, Role: "proxies"})
}

func (s *realSUT) loginWithAppRole() {
	at := s.wayIn("approle")
	s.write("POST", "auth/"+at+"/role/proxies", map[string]any{"token_policies": "hotline-proxy", "token_ttl": "1h"})
	role := s.write("GET", "auth/"+at+"/role/proxies/role-id", nil)
	secret := s.write("POST", "auth/"+at+"/role/proxies/secret-id", map[string]any{})
	s.login(proxyconfig.OpenBaoLogin{Way: "appRole", Mount: at, Role: text(role["role_id"]), Secret: text(secret["secret_id"])})
}

func (s *realSUT) loginWithJWT() {
	at := s.wayIn("jwt")
	token, public := jwt(map[string]any{"sub": "proxy-1", "aud": "openbao", "exp": s.now.Add(time.Hour).Unix(), "iat": s.now.Unix()})
	s.write("POST", "auth/"+at+"/config", map[string]any{"jwt_validation_pubkeys": []string{public}})
	s.write("POST", "auth/"+at+"/role/proxies", map[string]any{
		"role_type": "jwt", "bound_audiences": "openbao", "user_claim": "sub", "token_policies": "hotline-proxy", "token_ttl": "1h"})
	s.login(proxyconfig.OpenBaoLogin{Way: "jwt", Mount: at, Role: "proxies", Secret: token})
}

func (s *realSUT) loginWithCertificate() {
	at := s.wayIn("cert")
	own := (&storesSUT{now: s.now}).certificate("proxy-1")
	s.write("POST", "auth/"+at+"/certs/proxies", map[string]any{
		"certificate": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: own.Certificate[0]})), "token_policies": "hotline-proxy", "token_ttl": "1h"})
	s.login(proxyconfig.OpenBaoLogin{Way: "certificate", Mount: at, Role: "proxies", Certificate: &own})
}

func (s *realSUT) Wait(d time.Duration) { s.now = s.now.Add(d) }

func (s *realSUT) Read(path string) map[string]string {
	fields, err := s.stores.Read(s.store, path)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return fields
}

// forAuthorityOfSites is an engine with a role that signs for the sites of
// one vendor.
func (s *realSUT) forAuthorityOfSites() {
	s.forAuthority(map[string]any{"key_type": "ec", "key_bits": 384}, map[string]any{
		"allowed_domains": "vendor.example", "allow_subdomains": true, "require_cn": false,
		"key_type": "ec", "key_bits": 384, "max_ttl": "24h", "no_store": true})
}

// forAuthorityOfRecords is one that vouches for keys that sign batches of
// records. An ordinary role cannot put Hotline's batch signing policy in,
// whose number is longer than OpenBao reads, so this one is written in CEL
// (a small language for rules, which OpenBao runs), and puts it in as bytes.
func (s *realSUT) forAuthorityOfRecords() {
	s.forAuthority(map[string]any{"key_type": "mldsa", "key_bits": 87}, nil)
	s.write("POST", s.issued.PKIMount+"/cel/roles/proxies", map[string]any{"cel_program": map[string]any{"expression": `ValidationOutput{
		template: CertTemplate{
			Subject: PKIX.Name{CommonName: "hotline-proxy"},
			NotBefore: now - duration("30s"),
			NotAfter: now + duration("4h"),
			KeyUsage: KeyUsage.KeyUsageDigitalSignature,
			BasicConstraintsValid: true,
			ExtraExtensions: [PKIX.Extension{
				Id: [2, 5, 29, 32],
				Value: b"\x30\x18\x30\x16\x06\x14\x69\x83\x94\x8d\xe7\xbe\xc7\x8d\x9a\x82\xed\xb8\xdb\xaa\xee\x86\xee\xd3\x93\x54"}]},
		no_store: true}`}})
	s.issued.PKIMount += "/cel"
}

// forAuthority is an engine with an authority of its own, and a role
// unless there is none to make.
func (s *realSUT) forAuthority(key, role map[string]any) {
	at := s.mount("pki", nil)
	s.write("POST", "sys/mounts/"+at+"/tune", map[string]any{"max_lease_ttl": "87600h"})
	key["common_name"], key["ttl"] = "Test authority", "87600h"
	s.write("POST", at+"/root/generate/internal", key)
	if role != nil {
		s.write("POST", at+"/roles/proxies", role)
	}
	s.issued = &proxyconfig.IssuingRole{Store: s.store, PKIMount: at, PKIRole: "proxies"}
}

// Issue has the role issue a certificate for the names of a request, as
// the proxy does for a site.
func (s *realSUT) Issue(names *x509.CertificateRequest) (*x509.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	request, err := x509.CreateCertificateRequest(rand.Reader, names, key)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	chain, err := s.stores.Issue(s.issued, request, 24*time.Hour)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(chain[0])
}

// CertificateOfHourlyKey is what the store gave the vault for a new key,
// after the key signed with it.
func (s *realSUT) CertificateOfHourlyKey(keyType string) *x509.Certificate {
	keys := vault.HourlyKeys{Service: "hotline-proxy", Type: keyType, Authority: &proxyconfig.Cert{Name: "records", Issued: s.issued}}
	signer := vault.New(time.Hour, s.stores, slog.New(slog.NewTextHandler(GinkgoWriter, nil)), keys, s.now).Signer(keys, s.now)
	_, err := signer.Sign([][]byte{make([]byte, 32)})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	der, err := base64.StdEncoding.DecodeString(signer.Certificate())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	leaf, err := x509.ParseCertificate(der)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return leaf
}

// jwt is a signed token that says claims, and the public key to check it
// with.
func jwt(claims map[string]any) (token, public string) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	payload, err := json.Marshal(claims)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	said := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"ES384","typ":"JWT"}`)) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha512.Sum384([]byte(said))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	signature := append(r.FillBytes(make([]byte, 48)), s.FillBytes(make([]byte, 48))...)
	der, err := x509.MarshalPKIXPublicKey(key.Public())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return said + "." + base64.RawURLEncoding.EncodeToString(signature), string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func text(value any) string {
	said, ok := value.(string)
	Expect(ok).WithOffset(1).To(BeTrue(), "%v is no text", value)
	return said
}
