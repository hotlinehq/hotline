package ingress

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"hash/maphash"
	proxyconfig "hotline-proxy-config"
	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/signature"
	"log/slog"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// leafLife is how long a certificate the proxy makes for a vendor host is
// valid, and leafRenew how long before its end the proxy makes a new one.
const (
	leafLife  = 24 * time.Hour
	leafRenew = time.Hour
	// leafSlots is how many certificates of each kind the proxy keeps by
	// default, in slots of their own. Each host has one slot of each kind, picked by
	// a hash of its name; two hosts that share a slot take turns, and a
	// certificate pushed out is made again. The key is shared, so a kept
	// ML-DSA-87 certificate takes about 14 KB and a P-384 one a few KB
	// (Peter, 2026-12-06).
	leafSlots = 4096
)

// Issuer has certificates issued by a secret store: one for the key and the
// names of request, a certificate signing request in DER form, valid for
// life or less. It gives the certificate, then those above it. Its error is
// proxyconfig.ErrSecretStoreDown when the store is down, and another one
// when it refuses.
type Issuer interface {
	Issue(issued *proxyconfig.IssuingRole, request []byte, life time.Duration) ([][]byte, error)
}

// signing is what every signer of the proxy is made with.
type signing struct {
	issuer Issuer
	// slots is how many certificates of each kind a signer keeps.
	slots  uint64
	clock  clock.Clock
	logger *slog.Logger
}

// interceptor makes the certificates the proxy shows apps inside tunnels,
// with the signer of the authority the config names. A reload that names
// another puts a new signer in; handshakes under way finish with the one
// before.
type interceptor struct {
	signing signing
	current atomic.Pointer[signer]
}

func newInterceptor(authority *proxyconfig.Cert, s signing) *interceptor {
	i := &interceptor{signing: s}
	i.current.Store(newSigner(authority, s))
	return i
}

// Set puts in the authority of a new config, when it is another one. The
// same one keeps the certificates already made, and asks its secret store
// the way the new config says, which may log in another way.
func (i *interceptor) Set(authority *proxyconfig.Cert) {
	if s := i.current.Load(); s.authority.Same(authority) {
		for ; s != nil; s, authority = s.fallback, authority.Fallback {
			s.issuedBy.Store(authority.Issued)
		}
		return
	}
	i.current.Store(newSigner(authority, i.signing))
	i.signing.logger.Info("new interception certificate authority in use", "cert", authority.Name)
}

// NotAfter is when the certificate authority on this machine expires, the
// last fallback when a secret store issues; false without one.
func (i *interceptor) NotAfter() (time.Time, bool) {
	last := i.current.Load().authority.Last()
	if last.Certificate == nil {
		return time.Time{}, false
	}
	return last.Certificate.Leaf.NotAfter, true
}

// signer makes the certificates of one authority: one per vendor host, kept
// in memory only and reused until shortly before it ends. It signs them
// itself, or a secret store issues them.
type signer struct {
	signing
	authority *proxyconfig.Cert
	// issuedBy is how the newest config has a secret store issue for the
	// authority; nil when it signs here.
	issuedBy atomic.Pointer[proxyconfig.IssuingRole]
	// keys are the key of each kind that every certificate uses. There is
	// an ML-DSA-87 key only when every certificate in the authority's file
	// has an ML-DSA key. They never leave memory: a store sees only their
	// public half.
	keys map[leafKind]crypto.Signer
	seed maphash.Seed
	// fallback signs while the secret store cannot be reached; nil without
	// one.
	fallback *signer

	mu     sync.Mutex
	leaves map[slotKey]leafSlot
	// asking are the hosts a store is being asked about: whoever calls one
	// waits for the same answer.
	asking map[string]func() (*tls.Certificate, error)
}

// slotKey names a slot: the kind of key its certificate has, and its
// number among the slots of that kind.
type slotKey struct {
	kind  leafKind
	index uint64
}

// leafSlot is a kept certificate and the host it is for, or why a store
// refuses one, kept until then so it is not asked for each call.
type leafSlot struct {
	host    string
	cert    *tls.Certificate
	refused error
	until   time.Time
}

// refusedFor is how long a store that refused a host is not asked about it
// again.
const refusedFor = 10 * time.Second

// leafKind is the kind of key a certificate the proxy makes has: ML-DSA-87
// for an app that accepts it under an ML-DSA authority, P-384 for every
// other (Peter, 2026-12-04). P-256 is gone since the NSA advisory of
// 2026-12-02 put 256-bit elliptic curves in doubt.
type leafKind string

const (
	leafP384    leafKind = "p-384"
	leafMLDSA87 leafKind = "ml-dsa-87"
)

func newSigner(authority *proxyconfig.Cert, setup signing) *signer {
	s := &signer{
		signing: setup, authority: authority, seed: maphash.MakeSeed(),
		keys:   map[leafKind]crypto.Signer{leafP384: newLeafKey(leafP384)},
		leaves: map[slotKey]leafSlot{}, asking: map[string]func() (*tls.Certificate, error){},
	}
	s.issuedBy.Store(authority.Issued)
	if authority.Issued != nil {
		if authority.Fallback != nil {
			s.fallback = newSigner(authority.Fallback, setup)
		}
		return s
	}
	s.checkLife()
	var chain []*x509.Certificate
	for _, der := range authority.Certificate.Certificate {
		if c, err := x509.ParseCertificate(der); err == nil {
			chain = append(chain, c)
		}
	}
	if len(chain) == len(authority.Certificate.Certificate) && signature.ChainPostQuantum(chain) {
		s.keys[leafMLDSA87] = newLeafKey(leafMLDSA87)
	}
	return s
}

// newLeafKey makes a key of a kind.
func newLeafKey(kind leafKind) crypto.Signer {
	if kind == leafMLDSA87 {
		key, _ := mldsa.GenerateKey(mldsa.MLDSA87()) // crypto/rand never fails
		return key
	}
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader) // crypto/rand never fails
	return key
}

// checkLife warns about a certificate authority valid for more than a year: whoever
// holds its key can pose as any website to every app that trusts it, so
// it is best kept short-lived.
func (s *signer) checkLife() {
	leaf := s.authority.Certificate.Leaf
	if leaf.NotAfter.Sub(leaf.NotBefore) > 365*24*time.Hour {
		s.logger.Warn("the interception certificate authority is valid for more than a year; a shorter one limits the harm if its key leaks",
			"not_after", leaf.NotAfter)
	}
}

// TLSConfig is the TLS setup inside a tunnel to host: the same versions
// and HTTP versions as the proxy port, with a certificate for host.
func (i *interceptor) TLSConfig(host string) *tls.Config {
	return &tls.Config{
		MinVersion:       proxyconfig.MinTLSVersion,
		CurvePreferences: proxyconfig.CurvesWithP384(),
		NextProtos:       []string{"h2", "http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			return i.leaf(host, hello)
		},
	}
}

// leaf is the certificate for host that the app's hello can take, chosen
// the way Go's own Config.Certificates is: candidates in order of
// preference, the first that hello.SupportsCertificate accepts, and the last
// one without a check. Under a post-quantum authority the first candidate is
// ML-DSA-87; P-384 is always the last (Peter, 2026-12-04). An ML-DSA
// certificate under a weaker authority would add nothing, as whoever breaks
// the authority can make another. An ML-DSA certificate is made only for a
// hello that offers ML-DSA-87 at all, as Go's autocert looks at the hello
// before it makes a certificate: most apps do not offer it yet, and signing
// one for them costs time and memory per host for nothing (Peter,
// 2026-12-04).
//
// A store issues P-384 only: its role may not allow ML-DSA keys, and what
// signs there is not known here.
func (i *interceptor) leaf(host string, hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	return i.current.Load().leaf(host, hello, i.signing.clock.Now())
}

func (s *signer) leaf(host string, hello *tls.ClientHelloInfo, now time.Time) (*tls.Certificate, error) {
	if s.authority.Issued != nil {
		cert, err := s.issued(host, now)
		if s.fallback != nil && errors.Is(err, proxyconfig.ErrSecretStoreDown) {
			return s.fallback.leaf(host, hello, now)
		}
		return cert, err
	}
	if s.keys[leafMLDSA87] != nil && slices.Contains(hello.SignatureSchemes, tls.MLDSA87) {
		cert, err := s.signed(host, now, leafMLDSA87)
		if err == nil && hello.SupportsCertificate(cert) == nil {
			return cert, nil
		}
	}
	return s.signed(host, now, leafP384)
}

// slot is where the certificate of a kind for host is kept. Each kind has
// slots of its own.
func (s *signer) slot(kind leafKind, host string) slotKey {
	return slotKey{kind: kind, index: maphash.String(s.seed, host) % s.slots}
}

// kept is what the slot holds for host; empty when it holds another's. An
// empty slot holds no certificate, and its empty host matches an ECH hello
// with no site name. The caller holds the lock.
func (s *signer) kept(slot slotKey, host string) leafSlot {
	if kept := s.leaves[slot]; kept.host == host {
		return kept
	}
	return leafSlot{}
}

// signed is the certificate of a kind for host that the authority signs,
// made on first use. A new one is signed outside the lock, so other
// handshakes do not wait for it; two handshakes that both miss each make
// one, and the last is kept.
func (s *signer) signed(host string, now time.Time, kind leafKind) (*tls.Certificate, error) {
	slot := s.slot(kind, host)
	s.mu.Lock()
	kept := s.kept(slot, host)
	s.mu.Unlock()
	authority := s.authority.Certificate
	if kept.cert != nil && fresh(kept.cert.Leaf, authority.Leaf, now) {
		return kept.cert, nil
	}
	cert, err := sign(authority, s.keys[kind], host, now)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.leaves[slot] = leafSlot{host: host, cert: cert}
	}
	return cert, err
}

// issued is the certificate for host that the secret store issues. It is
// asked for once however many handshakes want it, and a third of its life
// before it ends, at most an hour. One that is still good is used on when
// no new one can be had.
func (s *signer) issued(host string, now time.Time) (*tls.Certificate, error) {
	slot := s.slot(leafP384, host)
	s.mu.Lock()
	kept := s.kept(slot, host)
	if kept.cert != nil {
		leaf := kept.cert.Leaf
		if early := min(leafRenew, leaf.NotAfter.Sub(leaf.NotBefore)/3); now.Before(leaf.NotAfter.Add(-early)) || now.Before(kept.until) {
			s.mu.Unlock()
			return kept.cert, nil
		}
	}
	if kept.refused != nil && now.Before(kept.until) {
		s.mu.Unlock()
		return nil, kept.refused
	}
	ask, asked := s.asking[host]
	if !asked {
		ask = sync.OnceValues(func() (*tls.Certificate, error) { return s.renewed(slot, host, kept, now) })
		s.asking[host] = ask
	}
	s.mu.Unlock()
	return ask()
}

// renewed asks the store for a certificate for host and keeps it in slot,
// or why there is none. kept is what was there before.
func (s *signer) renewed(slot slotKey, host string, kept leafSlot, now time.Time) (*tls.Certificate, error) {
	// Also after a panic, which fails only the handshakes waiting now.
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.asking, host)
	}()
	cert, err := s.ask(host, now)
	now = s.clock.Now() // the store may have taken seconds to answer
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err == nil:
		s.leaves[slot] = leafSlot{host: host, cert: cert}
	case kept.cert != nil && now.Before(kept.cert.Leaf.NotAfter):
		cert, err = kept.cert, nil
		until := now.Add(refusedFor)
		if end := kept.cert.Leaf.NotAfter; end.Before(until) {
			until = end
		}
		s.leaves[slot] = leafSlot{host: host, cert: kept.cert, until: until}
	case !errors.Is(err, proxyconfig.ErrSecretStoreDown):
		s.logger.Warn("the secret store gives no certificate for a site", "host", host, "cert", s.authority.Name, "problem", err.Error())
		s.leaves[slot] = leafSlot{host: host, refused: err, until: now.Add(refusedFor)}
	}
	return cert, err
}

// errWrongCertificate is a certificate a store issued that is not the one
// asked for, so its role is set up for something else.
var errWrongCertificate = errors.New("the secret store issued a certificate that does not fit")

// longestCommonName is the most a certificate's common name may hold.
const longestCommonName = 64

// ask has the store issue a certificate for host, and checks that it is
// for it. The name goes in the request twice, as the common name too,
// since a role asks for one unless told otherwise.
func (s *signer) ask(host string, now time.Time) (*tls.Certificate, error) {
	key := s.keys[leafP384]
	request := &x509.CertificateRequest{}
	if ip, err := netip.ParseAddr(host); err == nil {
		request.IPAddresses = []net.IP{ip.AsSlice()}
	} else {
		request.DNSNames = []string{host}
		if len(host) <= longestCommonName {
			request.Subject.CommonName = host
		}
	}
	var chain [][]byte
	der, err := x509.CreateCertificateRequest(rand.Reader, request, key)
	if err == nil {
		chain, err = s.issuer.Issue(s.issuedBy.Load(), der, leafLife)
	}
	if err != nil {
		return nil, err
	}
	if len(chain) == 0 {
		return nil, fmt.Errorf("%w: it is empty", errWrongCertificate)
	}
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errWrongCertificate, err)
	}
	public, _ := key.Public().(*ecdsa.PublicKey)
	switch nameErr := leaf.VerifyHostname(host); {
	case nameErr != nil:
		return nil, fmt.Errorf("%w: %w", errWrongCertificate, nameErr)
	case !public.Equal(leaf.PublicKey):
		return nil, fmt.Errorf("%w: it is for another key", errWrongCertificate)
	case leaf.IsCA || !now.Before(leaf.NotAfter):
		return nil, fmt.Errorf("%w: it is a certificate authority, or has expired", errWrongCertificate)
	}
	return &tls.Certificate{Certificate: chain, PrivateKey: key, Leaf: leaf}, nil
}

// HostCertificates is how many certificates of each kind the proxy keeps:
// n, or leafSlots when n is not above zero.
func HostCertificates(n int) uint64 {
	if n > 0 {
		return uint64(n)
	}
	return leafSlots
}

// fresh says whether a kept certificate is still used at now: until
// leafRenew before its end, or, when it ends with its certificate
// authority, until that end, since a new one could not last longer.
func fresh(leaf, authority *x509.Certificate, now time.Time) bool {
	end := leaf.NotAfter
	if !end.Equal(authority.NotAfter) {
		end = end.Add(-leafRenew)
	}
	return now.Before(end)
}

// sign makes a certificate for host, valid from an hour ago, to allow for
// clocks that differ a little, for leafLife, and never beyond the certificate authority,
// with key, the one every certificate of its kind uses.
func sign(authority *tls.Certificate, key crypto.Signer, host string, now time.Time) (*tls.Certificate, error) {
	serial := make([]byte, 16)
	_, _ = rand.Read(serial) // crypto/rand never fails
	tmpl := &x509.Certificate{
		SerialNumber: new(big.Int).SetBytes(serial),
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     slices.MinFunc([]time.Time{now.Add(leafLife), authority.Leaf.NotAfter}, time.Time.Compare),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		tmpl.IPAddresses = []net.IP{ip.AsSlice()}
	} else {
		tmpl.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, authority.Leaf, key.Public(), authority.PrivateKey)
	leaf, _ := x509.ParseCertificate(der) // nil when signing failed
	return &tls.Certificate{Certificate: append([][]byte{der}, authority.Certificate...), PrivateKey: key, Leaf: leaf}, err
}
