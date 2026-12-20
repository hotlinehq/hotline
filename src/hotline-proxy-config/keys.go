package proxyconfig

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rsa"
	"fmt"
	"strings"
)

// The types the proxy's own hourly keys may be, as ledger.signing's
// hourlyKeyType writes them (Peter, 2026-11-26).
const (
	MLDSA87 = "ml-dsa-87"
	MLDSA65 = "ml-dsa-65"
	MLDSA44 = "ml-dsa-44"
	Ed25519 = "ed25519"
)

// DefaultHourlyKeyType is the type of the hourly keys when the config
// names none: ML-DSA-87, since the NSA advisory of 2026-12-02 put 256-bit
// elliptic curves such as Ed25519 in doubt (Peter, 2026-12-04).
const DefaultHourlyKeyType = MLDSA87

// HourlyKeyTypes are the types the hourly keys can be: the default first,
// then a lower ML-DSA level or Ed25519 by choice.
func HourlyKeyTypes() []string {
	return []string{DefaultHourlyKeyType, MLDSA65, MLDSA44, Ed25519}
}

// KeyStrength says how hard a public key is to forge.
type KeyStrength struct {
	// Name says what the key is, such as "RSA 2048" or "ML-DSA-87".
	Name string
	// Weak says it could be forged within a key's lifetime: 256-bit
	// elliptic curves are in doubt, and RSA below 3072 bits is short.
	Weak bool
	// PostQuantum says it holds against a quantum computer.
	PostQuantum bool
}

// StrengthOf is the strength of a public key, as x509 parses it. A key of
// a kind it does not know is weak, so nothing unknown passes as strong.
func StrengthOf(public any) KeyStrength {
	switch key := public.(type) {
	case ed25519.PublicKey:
		return KeyStrength{Name: "Ed25519", Weak: true}
	case *ecdsa.PublicKey:
		bits := key.Curve.Params().BitSize
		return KeyStrength{Name: fmt.Sprintf("ECDSA P-%d", bits), Weak: bits < 384}
	case *rsa.PublicKey:
		bits := key.N.BitLen()
		return KeyStrength{Name: fmt.Sprintf("RSA %d", bits), Weak: bits < 3072}
	case *mldsa.PublicKey:
		return KeyStrength{Name: strings.ToUpper(key.Parameters().String()), PostQuantum: true}
	}
	return KeyStrength{Name: fmt.Sprintf("%T", public), Weak: true}
}
