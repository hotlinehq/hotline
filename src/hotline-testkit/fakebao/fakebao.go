// Package fakebao is a small OpenBao for tests: the parts of its HTTP API
// that the proxy uses, in memory, with the answers a real one gives
// (OpenBao 2.7.4, checked 2027-01-02; the tests of make test-openbao hold
// the proxy against the real one).
package fakebao

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"
)

// OpenBao is one fake OpenBao. Secrets are kept under secret/, a key and
// value engine of version 2, and under kv/, one of version 1. Its
// certificate authority is mounted at pki/.
type OpenBao struct {
	server    *httptest.Server
	now       func() time.Time
	authority *x509.Certificate
	key       crypto.Signer

	mu      sync.Mutex
	secrets map[string]map[string]any
	logins  map[string]map[string]string
	tokens  map[string]token
	roles   map[string]Role
	life    time.Duration
	renews  bool
	// status, when set, is the answer to every request.
	status int
	// asked counts the requests by path.
	asked map[string]int
}

type token struct {
	end     time.Time
	forever bool
}

// Role is a role of the certificate authority: what it may issue.
type Role struct {
	// Suffix is what every name must end in; any name when empty.
	Suffix string
	// Life is the longest life of a certificate, a day when zero.
	Life time.Duration
	// Policies go in every certificate.
	Policies []x509.OID
	// Key, when set, is the key of every certificate, whoever asks.
	Key crypto.PublicKey
	// Answer, when set, is given in place of every certificate, with no
	// authority.
	Answer *string
	// Change, when set, changes each certificate before it is signed.
	Change func(*x509.Certificate)
}

// New is an OpenBao that tells the time by now, over plain HTTP, or over
// TLS with a certificate of serverCert.
func New(now func() time.Time, serverCert *tls.Certificate) *OpenBao {
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader) // crypto/rand never fails
	b := &OpenBao{
		now: now, key: key, life: time.Hour, renews: true,
		secrets: map[string]map[string]any{}, logins: map[string]map[string]string{}, tokens: map[string]token{}, roles: map[string]Role{}, asked: map[string]int{},
	}
	b.authority = b.sign(&x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "the authority in OpenBao"},
		NotBefore: now().Add(-time.Hour), NotAfter: now().Add(365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
	}, key.Public())
	b.server = httptest.NewUnstartedServer(http.HandlerFunc(b.serve))
	b.server.EnableHTTP2 = true
	if serverCert == nil {
		b.server.Start()
		return b
	}
	b.server.TLS = &tls.Config{Certificates: []tls.Certificate{*serverCert}, ClientAuth: tls.RequestClientCert, MinVersion: tls.VersionTLS13}
	b.server.StartTLS()
	return b
}

// Address is where it listens.
func (b *OpenBao) Address() string { return b.server.URL }

// Close stops it.
func (b *OpenBao) Close() { b.server.Close() }

// Authority is the certificate authority it issues with.
func (b *OpenBao) Authority() *x509.Certificate { return b.authority }

// Keep keeps fields at a path, such as secret/hotline/otlp, in place of
// those before.
func (b *OpenBao) Keep(path string, fields map[string]any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.secrets[path] = fields
}

// Forget removes what is kept at a path.
func (b *OpenBao) Forget(path string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.secrets, path)
}

// Knows takes a ready token. One with no life never ends.
func (b *OpenBao) Knows(name string, life time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tokens[name] = token{end: b.now().Add(life), forever: life == 0}
}

// Takes logs in whoever sends these fields to auth/<mount>/login.
func (b *OpenBao) Takes(mount string, fields map[string]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.logins["auth/"+mount+"/login"] = fields
}

// Grants sets how long the token of a login lives, and whether it can be
// renewed.
func (b *OpenBao) Grants(life time.Duration, renews bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.life, b.renews = life, renews
}

// Revoke ends every token.
func (b *OpenBao) Revoke() {
	b.mu.Lock()
	defer b.mu.Unlock()
	clear(b.tokens)
}

// Issues adds a role to the certificate authority.
func (b *OpenBao) Issues(name string, role Role) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.roles["pki/sign/"+name] = role
}

// Answers makes it answer everything with a status, such as 503 for a
// sealed OpenBao; 0 makes it work again.
func (b *OpenBao) Answers(status int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status = status
}

// Asked is how often a path was asked for.
func (b *OpenBao) Asked(path string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.asked[path]
}

func (b *OpenBao) serve(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	b.asked[path]++
	var body map[string]string
	_ = json.UnmarshalRead(r.Body, &body) // a GET has none
	if b.status != 0 {
		refuse(w, b.status, "Vault is sealed")
		return
	}
	if strings.HasPrefix(path, "auth/") && strings.HasSuffix(path, "/login") {
		b.logIn(w, r, path, body)
		return
	}
	name := r.Header.Get("X-Vault-Token")
	t, known := b.tokens[name]
	if !known || !t.forever && !b.now().Before(t.end) {
		refuse(w, http.StatusForbidden, "permission denied")
		return
	}
	switch {
	case path == "auth/token/lookup-self":
		ttl := int64(0)
		if !t.forever {
			ttl = int64(t.end.Sub(b.now()).Seconds())
		}
		answer(w, map[string]any{"data": map[string]any{"ttl": ttl, "renewable": !t.forever}})
	case path == "auth/token/renew-self":
		t.end = b.now().Add(b.life)
		b.tokens[name] = t
		b.grant(w, name)
	case strings.HasPrefix(path, "sys/internal/ui/mounts/"):
		mountOf(w, strings.TrimPrefix(path, "sys/internal/ui/mounts/"))
	case strings.HasPrefix(path, "pki/sign/"):
		b.issue(w, path, body)
	default:
		b.read(w, path)
	}
}

func mountOf(w http.ResponseWriter, path string) {
	switch {
	case strings.HasPrefix(path, "secret/"):
		answer(w, map[string]any{"data": map[string]any{"path": "secret/", "type": "kv", "options": map[string]string{"version": "2"}}})
	case strings.HasPrefix(path, "kv/"):
		answer(w, map[string]any{"data": map[string]any{"path": "kv/", "type": "kv", "options": nil}})
	default:
		refuse(w, http.StatusForbidden, "preflight capability check returned 403, please ensure client's policies grant access to path \""+path+"/\"")
	}
}

func (b *OpenBao) read(w http.ResponseWriter, path string) {
	fields, kept := b.secrets[strings.Replace(path, "secret/data/", "secret/", 1)]
	switch {
	case !kept || strings.HasPrefix(path, "secret/") && !strings.HasPrefix(path, "secret/data/"):
		refuse(w, http.StatusNotFound)
	case strings.HasPrefix(path, "secret/"):
		answer(w, map[string]any{"data": map[string]any{"data": fields, "metadata": map[string]any{"version": 1}}})
	default:
		answer(w, map[string]any{"data": fields})
	}
}

// logIn takes the fields of a login, or for one with a certificate the
// common name of the one the connection shows, as the field certificate.
func (b *OpenBao) logIn(w http.ResponseWriter, r *http.Request, path string, body map[string]string) {
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		body["certificate"] = r.TLS.PeerCertificates[0].Subject.CommonName
	}
	if expected, known := b.logins[path]; !known || !maps.Equal(expected, body) {
		refuse(w, http.StatusBadRequest, "invalid role or secret")
		return
	}
	name := fmt.Sprintf("s.%d", b.asked[path])
	b.tokens[name] = token{end: b.now().Add(b.life)}
	b.grant(w, name)
}

func (b *OpenBao) grant(w http.ResponseWriter, name string) {
	answer(w, map[string]any{"auth": map[string]any{"client_token": name, "lease_duration": int64(b.life.Seconds()), "renewable": b.renews}})
}

func (b *OpenBao) issue(w http.ResponseWriter, path string, body map[string]string) {
	role, known := b.roles[path]
	block, _ := pem.Decode([]byte(body["csr"]))
	if !known || block == nil {
		refuse(w, http.StatusBadRequest, "unknown role: "+strings.TrimPrefix(path, "pki/sign/"))
		return
	}
	// The proxy makes both well, or the certificate fails its checks.
	request, _ := x509.ParseCertificateRequest(block.Bytes)
	life, _ := time.ParseDuration(body["ttl"])
	for _, name := range request.DNSNames {
		if !strings.HasSuffix(name, role.Suffix) {
			refuse(w, http.StatusBadRequest, "subject alternate name "+name+" not allowed by this role")
			return
		}
	}
	longest := role.Life
	if longest == 0 {
		longest = 24 * time.Hour
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	template := &x509.Certificate{
		SerialNumber: serial, Subject: request.Subject, DNSNames: request.DNSNames, IPAddresses: request.IPAddresses,
		NotBefore: b.now().Add(-30 * time.Second), NotAfter: b.now().Add(min(life, longest)),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, Policies: role.Policies,
		BasicConstraintsValid: true,
	}
	if role.Change != nil {
		role.Change(template)
	}
	if role.Answer != nil {
		answer(w, map[string]any{"data": map[string]any{"certificate": *role.Answer}})
		return
	}
	key := request.PublicKey
	if role.Key != nil {
		key = role.Key
	}
	leaf := b.sign(template, key)
	answer(w, map[string]any{"data": map[string]any{"certificate": inPEM(leaf), "issuing_ca": inPEM(b.authority), "ca_chain": []string{inPEM(b.authority)}}})
}

// sign signs a certificate with the authority's key; the authority signs
// its own.
func (b *OpenBao) sign(template *x509.Certificate, key crypto.PublicKey) *x509.Certificate {
	parent := b.authority
	if parent == nil {
		parent = template
	}
	// Both work: the template is the test's own, and the key just made.
	der, _ := x509.CreateCertificate(rand.Reader, template, parent, key, b.key)
	c, _ := x509.ParseCertificate(der)
	return c
}

func inPEM(c *x509.Certificate) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
}

func answer(w http.ResponseWriter, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.MarshalWrite(w, body) // the test sees it when the proxy got nothing
}

func refuse(w http.ResponseWriter, status int, reasons ...string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, map[string]any{"errors": slices.Concat([]string{}, reasons)}) // as above
}
