package ingress

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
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

// interceptor makes the certificates the proxy shows apps inside tunnels:
// one per vendor host, signed by the interception certificate authority, kept in memory
// only and reused until shortly before it ends or the certificate authority changes.
type interceptor struct {
	Authority *certHolder
	// slots is how many certificates of each kind it keeps.
	slots  uint64
	clock  clock.Clock
	logger *slog.Logger
	seed   maphash.Seed

	mu sync.Mutex
	// signer is the certificate authority the kept certificates were
	// signed with, and keys the key of each kind that every certificate
	// it signs uses, made once per authority. There is an ML-DSA-87 key
	// only when every certificate in the authority's file has an ML-DSA
	// key.
	signer *tls.Certificate
	keys   map[leafKind]crypto.Signer
	leaves map[slotKey]leafSlot
}

// slotKey names a slot: the kind of key its certificate has, and its
// number among the slots of that kind.
type slotKey struct {
	kind  leafKind
	index uint64
}

// leafSlot is a kept certificate and the host it is for.
type leafSlot struct {
	host string
	cert *tls.Certificate
}

// leafKind is the kind of key a certificate the proxy makes has: ML-DSA-87
// for an app that accepts it under an ML-DSA authority, P-384 for every
// other (Peter, 2026-12-04). P-256 is gone since the NSA advisory of
// 2026-12-02 put 256-bit elliptic curves in doubt.
type leafKind string

const (
	leafP384    leafKind = "p-384"
	leafMLDSA87 leafKind = "ml-dsa-87"
)

func newInterceptor(t *proxyconfig.TLS, slots uint64, clock clock.Clock, logger *slog.Logger) *interceptor {
	i := &interceptor{
		Authority: newCertHolder(t, logger, "new interception certificate authority in use"),
		slots:     slots,
		clock:     clock,
		logger:    logger,
		seed:      maphash.MakeSeed(),
	}
	i.use(t.Certificate)
	return i
}

// use makes authority the one the kept certificates are signed with: it
// empties every slot and makes the keys its certificates use, an ML-DSA-87
// one only when its file is post-quantum. The keys are new and never leave
// memory. The caller holds the lock, or is the constructor.
func (i *interceptor) use(authority *tls.Certificate) {
	i.checkLife(authority)
	i.signer, i.leaves = authority, map[slotKey]leafSlot{}
	i.keys = map[leafKind]crypto.Signer{leafP384: newLeafKey(leafP384)}
	var chain []*x509.Certificate
	for _, der := range authority.Certificate {
		if c, err := x509.ParseCertificate(der); err == nil {
			chain = append(chain, c)
		}
	}
	if len(chain) == len(authority.Certificate) && signature.ChainPostQuantum(chain) {
		i.keys[leafMLDSA87] = newLeafKey(leafMLDSA87)
	}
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
func (i *interceptor) checkLife(authority *tls.Certificate) {
	if authority.Leaf.NotAfter.Sub(authority.Leaf.NotBefore) > 365*24*time.Hour {
		i.logger.Warn("the interception certificate authority is valid for more than a year; a shorter one limits the harm if its key leaks",
			"not_after", authority.Leaf.NotAfter)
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
func (i *interceptor) leaf(host string, hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	now := i.clock.Now()
	// The authority is read under the lock: a handshake that read it before
	// a reload, and took the lock after one that saw the new authority,
	// would put the old one back and make its keys again.
	i.mu.Lock()
	authority := i.Authority.Get()
	if authority != i.signer {
		i.use(authority)
	}
	keys := i.keys
	i.mu.Unlock()
	if key := keys[leafMLDSA87]; key != nil && slices.Contains(hello.SignatureSchemes, tls.MLDSA87) {
		cert, err := i.kept(authority, key, host, now, leafMLDSA87)
		if err == nil && hello.SupportsCertificate(cert) == nil {
			return cert, nil
		}
	}
	return i.kept(authority, keys[leafP384], host, now, leafP384)
}

// kept is the certificate of a kind for host, made with key on first use.
// Each kind has slots of its own. A new one is signed outside the lock, so
// other handshakes do not wait for it; two handshakes that both miss each
// make one, and the last is kept.
func (i *interceptor) kept(authority *tls.Certificate, key crypto.Signer, host string, now time.Time, kind leafKind) (*tls.Certificate, error) {
	slot := slotKey{kind: kind, index: maphash.String(i.seed, host) % i.slots}
	// The slots may hold another authority's certificates by now: a
	// handshake that began before a reload can have taken them back.
	i.mu.Lock()
	kept, current := i.leaves[slot], authority == i.signer
	i.mu.Unlock()
	// An empty slot holds no certificate, and its empty host matches an
	// ECH hello with no site name.
	if current && kept.cert != nil && kept.host == host && fresh(kept.cert.Leaf, authority.Leaf, now) {
		return kept.cert, nil
	}
	cert, err := sign(authority, key, host, now)
	i.mu.Lock()
	defer i.mu.Unlock()
	if err == nil && authority == i.signer {
		i.leaves[slot] = leafSlot{host: host, cert: cert}
	}
	return cert, err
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
