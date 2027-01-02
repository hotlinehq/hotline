package proxyconfig

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"maps"
	"slices"
	"time"

	"go.yaml.in/yaml/v3"
)

// Cert is one entry of the certs section. It is either a certificate with
// its key, or certificates a secret store issues, one for each site or key
// that needs one (Peter, 2027-01-02, secret stores decision 3).
type Cert struct {
	// Name is the entry's name in certs.
	Name string `reload:"live"`
	// Certificate is the certificate and its key; nil for an entry that
	// is Issued.
	Certificate *tls.Certificate `reload:"live"`
	// Issued says which store issues, when one does: its authority's key
	// never leaves the store.
	Issued *IssuingRole `reload:"live"`
	// Fallback is the entry that takes over while the store cannot be
	// reached; nil without one. Only an Issued entry has one.
	Fallback *Cert `reload:"live"`
}

// IssuingRole names what issues certificates: a secret store, and in it the PKI
// engine (OpenBao's built-in certificate authority) mounted at PKIMount and
// its role PKIRole, which limits what it issues and for how long.
type IssuingRole struct {
	Store    *SecretStore `reload:"live"`
	PKIMount string       `reload:"live"`
	PKIRole  string       `reload:"live"`
}

// Last is the end of the entry's fallbacks: the entry itself when it has
// none. They never form a circle.
func (c *Cert) Last() *Cert {
	for c.Fallback != nil {
		c = c.Fallback
	}
	return c
}

// certFile is one entry of certs as the config writes it. Cert and Key are
// nodes, as each must be read from somewhere, never written out.
type certFile struct {
	Cert     yaml.Node   `yaml:"cert"`
	Key      yaml.Node   `yaml:"key"`
	Issued   *issuedFile `yaml:"issued"`
	Fallback string      `yaml:"fallback"`
}

type issuedFile struct {
	SecretStore string `yaml:"secretStore"`
	PKIMount    string `yaml:"pkiMount"`
	PKIRole     string `yaml:"pkiRole"`
}

// certs are the entries of the certs section by name, nil for one with a
// problem, and the names of those whose key a secret store keeps.
type certs struct {
	entries   map[string]*Cert
	keyStored map[string]bool
}

// certs reads the certs section. Every entry is checked, used or not:
// certificate and key must match and not have expired. Whether an entry may
// sign is checked where it is used.
func (l *loader) certs(written map[string]*certFile, stores map[string]*SecretStore) certs {
	c := certs{entries: map[string]*Cert{}, keyStored: map[string]bool{}}
	names := slices.Sorted(maps.Keys(written))
	for _, name := range names {
		l.section(func() {
			label := "cert " + name
			f := written[name]
			if f == nil {
				f = &certFile{}
			}
			if from, known := l.sourceOf(f.Key); known {
				c.keyStored[name] = from.stored
			}
			pair := f.Cert.Kind != 0 || f.Key.Kind != 0
			switch {
			case f.Issued != nil && pair:
				l.certainProblem("%s is either read, with cert and key, or issued by a secret store, not both", label)
			case f.Issued != nil:
				c.entries[name] = &Cert{Name: name, Issued: l.issued(label, f.Issued, stores)}
			default:
				e := &Cert{Name: name, Certificate: l.pair(label, f.Cert, f.Key)}
				c.entries[name] = e
				// Nothing needs to use it: the key would be here already.
				if c.keyStored[name] && e.Certificate != nil && isAuthority(e.Certificate.Leaf) {
					l.problem("%s is a certificate authority, so its key may not be read from a secret store; have the store issue the certificates with issued, or read the key from a file or an environment variable", label)
					c.entries[name], c.keyStored[name] = nil, false
				}
				if f.Fallback != "" {
					l.problem("%s: fallback is only for an entry with issued", label)
				}
			}
		}, "certs", name)
	}
	for _, name := range names {
		if e := c.entries[name]; e != nil && e.Issued != nil {
			l.section(func() { l.fallback(e, written[name].Fallback, c) }, "certs", name)
		}
	}
	return c
}

// issued reads which store issues, nil when it is refused.
func (l *loader) issued(label string, f *issuedFile, stores map[string]*SecretStore) *IssuingRole {
	if f.SecretStore == "" || f.PKIMount == "" || f.PKIRole == "" {
		l.problem("%s: issued needs secretStore, pkiMount and pkiRole", label)
	}
	store, known := stores[f.SecretStore]
	if !known && f.SecretStore != "" {
		l.problem("%s names the secret store %s, which is not in secretStores", label, f.SecretStore)
	}
	l.pathInStore(label+": pkiMount", f.PKIMount)
	l.pathInStore(label+": pkiRole", f.PKIRole)
	return &IssuingRole{Store: store, PKIMount: f.PKIMount, PKIRole: f.PKIRole}
}

// fallback links an issued entry to the entry that takes over while its
// store cannot be reached. That entry signs too, so it must be able to, and
// its key must not come from a store.
func (l *loader) fallback(e *Cert, name string, c certs) {
	label := "cert " + e.Name
	if name == "" {
		l.warnings = append(l.warnings, label+": there is no fallback, so no new certificate is made while the secret store cannot be reached")
		return
	}
	next, known := c.entries[name]
	if !known {
		l.problem("%s: fallback names the cert %s, which is not in certs", label, name)
		return
	}
	for at := next; at != nil; at = at.Fallback {
		if at == e {
			l.problem("%s: its fallbacks lead back to itself", label)
			return
		}
	}
	e.Fallback = next
	if next != nil && next.Issued != nil && next.Issued.Store == e.Issued.Store {
		l.warnings = append(l.warnings, label+": its fallback "+name+" is issued by the same secret store, so both stop when it cannot be reached")
	}
	l.canSign(label+": fallback", name, c)
}

// canSign checks that the entry named name may sign certificates: it is
// issued by a store, or a certificate authority whose key is not read from
// one. The key of an authority never leaves a store (Peter, 2027-01-01,
// secret stores decision 3).
func (l *loader) canSign(label, name string, c certs) {
	if c.keyStored[name] {
		l.problem("%s: cert %s signs certificates, so its key may not be read from a secret store; have the store issue the certificates with issued, or read the key from a file or an environment variable", label, name)
		return
	}
	e := c.entries[name]
	switch {
	case e == nil || e.Certificate == nil:
		// Issued, or a problem of its own already.
	case !isAuthority(e.Certificate.Leaf):
		l.problem("%s: cert %s is not a certificate authority, so it cannot sign", label, name)
	default:
		l.warnWeakKey(label, e)
	}
}

// isAuthority says whether a certificate may sign others.
func isAuthority(c *x509.Certificate) bool {
	return c.IsCA && (c.KeyUsage == 0 || c.KeyUsage&x509.KeyUsageCertSign != 0)
}

// signer finds the cert a part that signs names.
func (l *loader) signer(label, name string, c certs) *Cert {
	if _, known := c.entries[name]; !known {
		l.problem("%s names the cert %s, which is not in certs", label, name)
		return nil
	}
	l.canSign(label, name, c)
	return c.entries[name]
}

// shown finds the cert a part shows as it is, which must not be a
// certificate authority. hint says what to write instead when it is one.
func (l *loader) shown(label, name, hint string, c certs) *Cert {
	e, known := c.entries[name]
	switch {
	case !known:
		l.problem("%s names the cert %s, which is not in certs", label, name)
	case e == nil:
		// It has a problem of its own.
	case e.Issued != nil:
		l.problem("%s: cert %s is issued by a secret store for each site or key that needs one, so it cannot be shown here; name one with cert and key", label, name)
	case e.Certificate != nil && isAuthority(e.Certificate.Leaf):
		l.problem("%s: cert %s is a certificate authority%s", label, name, hint)
	}
	return e
}

// pair reads a certificate and its key, which must match and not have
// expired; nil when they are refused or only the proxy's machine can tell.
func (l *loader) pair(label string, certNode, keyNode yaml.Node) *tls.Certificate {
	certPEM, certFrom, certOK := l.secret(label+": cert", certNode)
	keyPEM, keyFrom, keyOK := l.secret(label+": key", keyNode)
	if !certOK || !keyOK {
		return nil
	}
	cert, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		l.problem("%s: %s and %s are not a matching certificate and key: %v", label, certFrom, keyFrom, err)
		return nil
	}
	if notAfter := cert.Leaf.NotAfter; l.machine.now.After(notAfter) {
		l.problem("%s: the certificate in %s expired on %s", label, certFrom, notAfter.UTC().Format(time.RFC3339))
		return nil
	}
	return &cert
}

// Same says whether other signs as c does: with the same certificates, or
// through the same role of the same store, and the same fallbacks. A store
// that is only logged in to another way is the same one.
func (c *Cert) Same(other *Cert) bool {
	if c == nil || other == nil {
		return c == other
	}
	return slices.EqualFunc(c.chain(), other.chain(), bytes.Equal) && c.Issued.same(other.Issued) && c.Fallback.Same(other.Fallback)
}

// chain are the certificates of the entry, none for one that is issued.
func (c *Cert) chain() [][]byte {
	if c.Certificate == nil {
		return nil
	}
	return c.Certificate.Certificate
}

func (i *IssuingRole) same(other *IssuingRole) bool {
	if i == nil || other == nil {
		return i == other
	}
	return i.PKIMount == other.PKIMount && i.PKIRole == other.PKIRole && i.Store.Name == other.Store.Name &&
		i.Store.OpenBao.Address == other.Store.OpenBao.Address && i.Store.OpenBao.Namespace == other.Store.OpenBao.Namespace
}
