// Package vault is the proxy's in-memory vault (Peter, 2026-11-26): it
// makes the keys batches are signed with, each with a certificate, rotates
// them, and never writes a key anywhere. A key's certificate is signed by
// the key itself, or by an authority the config names (Peter, 2026-11-26),
// whose key may stay in a secret store (Peter, 2027-01-01).
// The algorithms and how a signature is checked are in internal/signature;
// how it is written into a batch record is the ledger's business.
package vault

import (
	"cmp"
	"crypto"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	proxyconfig "hotline-proxy-config"
	"hotline-proxy/internal/signature"
	"log/slog"
	"math/big"
	"slices"
	"sync"
	"time"
)

// ErrUnknownKeyType is a key type the vault does not make.
var ErrUnknownKeyType = errors.New("vault: unknown key type")

// ErrAuthorityCannotSign is an authority whose key cannot sign certificates.
var ErrAuthorityCannotSign = errors.New("vault: the authority's key cannot sign")

// ErrNotIssued is a key that no secret store has issued a certificate for
// yet.
var ErrNotIssued = errors.New("vault: no secret store has issued a certificate for the key yet")

// ErrWrongCertificate is a certificate a store issued that is not one for
// a key that signs batches, so its role is set up for something else.
var ErrWrongCertificate = errors.New("vault: the secret store issued a certificate that does not fit")

const (
	// issuedLife is how long a certificate of a secret store is asked to
	// be valid: longer than a key is used, so the key can sign on while
	// the store cannot be reached.
	issuedLife = 4 * time.Hour
	// askAgain is how long after a store gave no certificate it is asked
	// again.
	askAgain = 10 * time.Second
)

// Issuer has certificates issued by a secret store: one for the key and the
// name of request, a certificate signing request in DER form, valid for
// life or less. It gives the certificate, then those above it. Its error is
// proxyconfig.ErrSecretStoreDown when the store is down, and another one
// when it refuses.
type Issuer interface {
	Issue(issued *proxyconfig.IssuingRole, request []byte, life time.Duration) ([][]byte, error)
}

// HourlyKeys is how the vault makes its keys: the service their
// certificates name, their type, and the authority that signs their
// certificates, here or in a secret store. Without an authority each key
// signs its own.
type HourlyKeys struct {
	Service   string
	Type      string
	Authority *proxyconfig.Cert
}

// same tells whether keys made under other are made as under s: the same
// service and type, and the same authority certificates, the ones above
// it too, so a renewed authority above it also makes a new key.
func (s HourlyKeys) same(other HourlyKeys) bool {
	return s.Service == other.Service && s.Type == other.Type && s.Authority.Same(other.Authority)
}

// Vault holds the key batches are signed with. It makes a key when it is
// made, at the proxy's start, a new one once the one in use is life old,
// and a new one at once when the setup changes, so no batch is signed
// under an authority after it was replaced. Its caller asks it once for
// each batch, so every copy of a batch is signed with the same key.
//
// A secret store takes a while to issue a certificate, or does not answer.
// So a new key that needs one is made in the background, and the key before
// signs on until its own certificate ends.
type Vault struct {
	life   time.Duration
	issuer Issuer
	logger *slog.Logger

	mu     sync.Mutex
	setup  HourlyKeys
	signer Signer
	// made is when the key in use was made, and ends when its certificate
	// ends.
	made, ends time.Time
	// making says a new key is being made in the background, and askAt
	// when to try again after one could not be.
	making bool
	askAt  time.Time
	// problem is why the last one could not be, as it was logged, and
	// failed the setup it was for; problem is empty after one that could.
	problem string
	failed  HourlyKeys
	// background are the keys being made.
	background sync.WaitGroup
}

// New is a vault whose keys last life each, with its first key made at
// now under setup.
func New(life time.Duration, issuer Issuer, logger *slog.Logger, setup HourlyKeys, now time.Time) *Vault {
	v := &Vault{life: life, issuer: issuer, logger: logger}
	v.make(setup, now)
	return v
}

// Signer is the signer to use at now, under setup: the one in use, or a
// new one, made at now, when the one in use is life old or was made under
// another setup. A key whose certificate a secret store issued is replaced
// sooner when two thirds of the certificate's life are over.
func (v *Vault) Signer(setup HourlyKeys, now time.Time) Signer {
	v.mu.Lock()
	due := now.Sub(v.made) >= v.life || !setup.same(v.setup)
	if setup.Authority != nil && setup.Authority.Issued != nil {
		// Its role may make a certificate shorter than a key's life, and a
		// new one takes a while.
		due = due || now.Sub(v.made) >= v.ends.Sub(v.made)*2/3
	}
	if due && setup.Authority != nil && setup.Authority.Issued != nil {
		defer v.mu.Unlock()
		if !v.making && !now.Before(v.askAt) {
			v.making = true
			// uncaught: it makes a key and asks a store about it, with no
			// call data.
			v.background.Go(func() { v.make(setup, now) })
		}
		// A key whose certificate names another service signs nothing that
		// verify takes. One under another authority or of another type does,
		// so it signs on rather than lose batches.
		if !now.Before(v.ends) || setup.Service != v.setup.Service {
			return failing(ErrNotIssued)
		}
		return v.signer
	}
	v.mu.Unlock()
	if due {
		v.make(setup, now)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.signer
}

// Stop waits for a key being made. Nothing asks the vault any more.
func (v *Vault) Stop() { v.background.Wait() }

// make makes a key at now and puts it in use. When it cannot be made, the
// one before stays in use if a store was asked for its certificate.
func (v *Vault) make(setup HourlyKeys, now time.Time) {
	signer, ends, err := v.newSigner(setup, now)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.making = false
	if err != nil && setup.Authority != nil && setup.Authority.Issued != nil {
		v.askAt = now.Add(askAgain)
		// It is tried again every few seconds, and logged once for each
		// setup, so a new one that does not help either is not silent.
		if problem := err.Error(); problem != v.problem || !setup.same(v.failed) {
			v.problem, v.failed = problem, setup
			v.logger.Warn("no new key to sign the ledger with", "cert", setup.Authority.Name, "problem", problem, "key_in_use_until", v.ends)
		}
		return
	}
	v.problem = ""
	if err != nil {
		signer = failing(err)
	}
	v.setup, v.signer, v.made, v.ends = setup, signer, now, ends
}

// Signer signs the digests of one batch with one key, and gives the
// certificate and the authorities to put beside the signatures. It prints
// as redacted, so a log line can never show the key.
type Signer struct {
	algorithm   string
	certificate string
	authorities []string
	sign        func(digests [][]byte) ([][]byte, error)
}

// Algorithm is the name of the signature algorithm, such as ed25519.
func (s Signer) Algorithm() string { return s.algorithm }

// Certificate is the key's certificate as a batch record holds it: base64
// of its DER bytes; empty for a signer that cannot sign.
func (s Signer) Certificate() string { return s.certificate }

// Authorities are the certificates above the key's, the one that signed it
// first, each as Certificate is; none when the key signed its own.
func (s Signer) Authorities() []string { return s.authorities }

// Sign signs every digest, in one go, so a signer that calls out to
// another service later needs one call per batch. With an error, the
// signatures are not to be used.
func (s Signer) Sign(digests [][]byte) ([][]byte, error) { return s.sign(digests) }

// String hides the key when it is printed.
func (Signer) String() string { return "redacted" }

// GoString hides the key when it is printed with %#v.
func (Signer) GoString() string { return "redacted" }

// newSigner makes a new key of the setup's type from the system's random
// source, with a certificate naming the setup's service and not an
// authority itself, and says when the certificate ends. The authority
// signs the certificate, or the key itself.
func (v *Vault) newSigner(setup HourlyKeys, made time.Time) (Signer, time.Time, error) {
	key, err := newKey(setup.Type)
	if err != nil {
		return Signer{}, time.Time{}, err
	}
	chain, err := v.certify(setup.Service, setup.Authority, key.private, made)
	if err != nil {
		return Signer{}, time.Time{}, err
	}
	leaf, _ := x509.ParseCertificate(chain[0]) // certify made it, or checked it
	texts := make([]string, len(chain))
	for i, der := range chain {
		texts[i] = base64.StdEncoding.EncodeToString(der)
	}
	return Signer{
		algorithm: key.algorithm, certificate: texts[0], authorities: texts[1:],
		sign: func(digests [][]byte) ([][]byte, error) {
			out := make([][]byte, len(digests))
			errs := make([]error, len(digests))
			// Each signing keeps its own error, in errs: two batches may
			// be signed with this key at once.
			for i, d := range digests {
				out[i], errs[i] = key.private.Sign(rand.Reader, d, key.options)
			}
			return out, errors.Join(errs...)
		},
	}, leaf.NotAfter, nil
}

// certify makes the certificate of a key that signs batches, and gives it
// with those above it: the key signs it, the authority does, or a secret
// store issues it. While the store is down its fallback does.
func (v *Vault) certify(service string, authority *proxyconfig.Cert, key crypto.Signer, made time.Time) ([][]byte, error) {
	if authority != nil && authority.Issued != nil {
		chain, err := v.issued(service, authority, key, made)
		if authority.Fallback != nil && errors.Is(err, proxyconfig.ErrSecretStoreDown) {
			return v.certify(service, authority.Fallback, key, made)
		}
		return chain, err
	}
	// Certificate times are whole seconds, so the start is cut down to a
	// whole second and the end is cut down plus one second, so the whole
	// life is covered.
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: service},
		NotBefore:             made.Truncate(time.Second),
		NotAfter:              made.Add(v.life).Truncate(time.Second).Add(time.Second),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		Policies:              []x509.OID{signature.BatchSigningPolicy()},
		BasicConstraintsValid: true,
		IsCA:                  false,
	}
	parent, parentKey := template, key
	var above [][]byte
	if authority != nil {
		signs, ok := authority.Certificate.PrivateKey.(crypto.Signer)
		if !ok {
			return nil, ErrAuthorityCannotSign
		}
		parent, parentKey, above = authority.Certificate.Leaf, signs, authority.Certificate.Certificate
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parent, key.Public(), parentKey)
	return append([][]byte{der}, above...), err
}

// issued has the store issue the key's certificate, and checks that it is
// one for signing batches, as verify does.
func (v *Vault) issued(service string, authority *proxyconfig.Cert, key crypto.Signer, made time.Time) ([][]byte, error) {
	var chain [][]byte
	request, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: service}}, key)
	if err == nil {
		chain, err = v.issuer.Issue(authority.Issued, request, issuedLife)
	}
	if err != nil {
		return nil, err
	}
	if len(chain) == 0 {
		return nil, fmt.Errorf("%w: it is empty", ErrWrongCertificate)
	}
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrWrongCertificate, err)
	}
	public, _ := key.Public().(interface {
		Equal(other crypto.PublicKey) bool
	})
	switch {
	case !public.Equal(leaf.PublicKey):
		return nil, fmt.Errorf("%w: it is for another key", ErrWrongCertificate)
	case leaf.IsCA:
		return nil, fmt.Errorf("%w: it is a certificate authority", ErrWrongCertificate)
	case !slices.ContainsFunc(leaf.Policies, signature.BatchSigningPolicy().Equal):
		return nil, fmt.Errorf("%w: it lacks the policy %s, which the role must put in", ErrWrongCertificate, signature.BatchSigningPolicy())
	case leaf.Subject.CommonName != service:
		return nil, fmt.Errorf("%w: it names the service %s, and this proxy is %s, so the role must name that", ErrWrongCertificate, leaf.Subject.CommonName, service)
	case made.Before(leaf.NotBefore) || !made.Before(leaf.NotAfter):
		// Without the times, which differ each time it is asked.
		return nil, fmt.Errorf("%w: it is not valid now, so the clocks of the store and the proxy may differ", ErrWrongCertificate)
	}
	return chain, nil
}

// failing is a signer that cannot sign, for the reason err gives.
func failing(err error) Signer {
	return Signer{sign: func([][]byte) ([][]byte, error) { return nil, err }}
}

// hourlyKey is a new key with how it signs: its algorithm's name and the
// options its Sign takes.
type hourlyKey struct {
	private   crypto.Signer
	algorithm string
	options   crypto.SignerOpts
}

func newKey(keyType string) (hourlyKey, error) {
	switch keyType {
	case signature.Ed25519:
		_, private, err := ed25519.GenerateKey(rand.Reader)
		return hourlyKey{private: private, algorithm: signature.Ed25519, options: crypto.Hash(0)}, err
	case "", signature.MLDSA44, signature.MLDSA65, signature.MLDSA87:
		keyType = cmp.Or(keyType, proxyconfig.DefaultHourlyKeyType)
		private, err := mldsa.GenerateKey(mldsaParameters(keyType))
		return hourlyKey{private: private, algorithm: keyType, options: &mldsa.Options{}}, err
	}
	return hourlyKey{}, fmt.Errorf("%w %s", ErrUnknownKeyType, keyType)
}

func mldsaParameters(name string) mldsa.Parameters {
	switch name {
	case signature.MLDSA44:
		return mldsa.MLDSA44()
	case signature.MLDSA87:
		return mldsa.MLDSA87()
	}
	return mldsa.MLDSA65()
}
