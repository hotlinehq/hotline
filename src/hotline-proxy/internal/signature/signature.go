// Package signature holds the rules of the signatures on batch records
// (Peter, 2026-12-07): the algorithms by name, how a certificate is read
// and a signature checked, and what a key is worth. It holds no key and no
// state, so verify can check a folder with it and never touch the vault,
// which makes and keeps the keys.
package signature

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrNotACertificate is a text that is not a certificate for a key the
// signature can check, as the vault writes it: base64 of its DER
// bytes (the standard binary form of a certificate).
var ErrNotACertificate = errors.New("signature: not a certificate for an ed25519, ecdsa, rsa or ml-dsa key")

// The names of the signature algorithms, as a batch record writes them in
// front of a signature. Ed25519 and ML-DSA sign the digest as it is; ECDSA
// and RSA sign it as an already hashed SHA-256 value (Peter, 2026-11-26).
const (
	Ed25519        = "ed25519"
	ECDSASHA256    = "ecdsa-sha256"
	RSAPSSSHA256   = "rsa-pss-sha256"
	RSAPKCS1SHA256 = "rsa-pkcs1-sha256"
	MLDSA44        = "ml-dsa-44"
	MLDSA65        = "ml-dsa-65"
	MLDSA87        = "ml-dsa-87"
)

// BatchSigningPolicy is the certificate policy that marks a certificate as
// one of Hotline's hourly batch keys. The proxy puts it on every hourly
// certificate, and verify refuses a batch certificate without it, so a
// certificate an authority issued for something else, such as a website,
// cannot sign batches (Peter, 2026-12-02, Q12). It is a 2.25 identifier, made
// once from a random UUID (ca0dcefa-38d3-40b6-b8b6-ab706dd4c9d4), which needs
// no registration (ITU-T X.667). It sits in the policies, not the extended key
// usages, because Go reads a usage only when each part of its identifier fits
// in 64 bits, and this one is 128.
func BatchSigningPolicy() x509.OID {
	policy, _ := x509.ParseOID("2.25.268575753008719489395938004073652210132")
	return policy
}

// Verify tells whether signature is the signature of digest, made with
// algorithm, by the key that certificate, as ParseCertificate gives it, is
// for. An algorithm that does not fit the key does not check out.
func Verify(certificate *x509.Certificate, algorithm string, digest, signature []byte) bool {
	switch public := certificate.PublicKey.(type) {
	case ed25519.PublicKey:
		return algorithm == Ed25519 && ed25519.Verify(public, digest, signature)
	case *ecdsa.PublicKey:
		return algorithm == ECDSASHA256 && len(digest) == sha256.Size && ecdsa.VerifyASN1(public, digest, signature)
	case *rsa.PublicKey:
		switch algorithm {
		case RSAPSSSHA256:
			return rsa.VerifyPSS(public, crypto.SHA256, digest, signature, nil) == nil
		case RSAPKCS1SHA256:
			return rsa.VerifyPKCS1v15(public, crypto.SHA256, digest, signature) == nil
		}
	case *mldsa.PublicKey:
		return strings.EqualFold(algorithm, public.Parameters().String()) && mldsa.Verify(public, digest, signature, &mldsa.Options{}) == nil
	}
	return false
}

// Strength is what a public key is worth against the attacks known on
// 2026-12-04: its name, such as ECDSA P-256; whether it is weak, because
// the NSA advisory of 2026-12-02 put 256-bit elliptic curves (Ed25519,
// P-256) in doubt and RSA below 3072 bits was already short; and whether
// it is post-quantum, built to stay safe against a quantum computer
// (Peter, 2026-12-04).
type Strength struct {
	Name        string
	Weak        bool
	PostQuantum bool
}

// StrengthOf is the strength of a public key, as x509 parses it. A key of
// a kind it does not know is weak, so nothing unknown passes as strong.
func StrengthOf(public any) Strength {
	switch key := public.(type) {
	case ed25519.PublicKey:
		return Strength{Name: "Ed25519", Weak: true}
	case *ecdsa.PublicKey:
		bits := key.Curve.Params().BitSize
		return Strength{Name: fmt.Sprintf("ECDSA P-%d", bits), Weak: bits < 384}
	case *rsa.PublicKey:
		bits := key.N.BitLen()
		return Strength{Name: fmt.Sprintf("RSA %d", bits), Weak: bits < 3072}
	case *mldsa.PublicKey:
		return Strength{Name: strings.ToUpper(key.Parameters().String()), PostQuantum: true}
	}
	return Strength{Name: fmt.Sprintf("%T", public), Weak: true}
}

// ChainPostQuantum says whether every certificate of chain has a
// post-quantum key. Whoever breaks any key in it can vouch for what lies
// below, so one weaker key makes the whole chain so. An empty chain is not
// post-quantum.
func ChainPostQuantum(chain []*x509.Certificate) bool {
	return len(chain) > 0 && !slices.ContainsFunc(chain, func(c *x509.Certificate) bool { return !StrengthOf(c.PublicKey).PostQuantum })
}

// ParseCertificate reads a certificate as the vault writes it, and checks
// that it is for a key Verify can check.
func ParseCertificate(text string) (*x509.Certificate, error) {
	der, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, ErrNotACertificate
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, ErrNotACertificate
	}
	switch certificate.PublicKey.(type) {
	case ed25519.PublicKey, *ecdsa.PublicKey, *rsa.PublicKey, *mldsa.PublicKey:
		return certificate, nil
	}
	return nil, ErrNotACertificate
}

// SelfSigned tells whether certificate is signed by its own key.
func SelfSigned(certificate *x509.Certificate) bool {
	return certificate.CheckSignature(certificate.SignatureAlgorithm, certificate.RawTBSCertificate, certificate.Signature) == nil
}
