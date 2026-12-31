package proxyconfig

import "crypto/tls"

// MinTLSVersion is the oldest TLS version any connection of the proxy
// takes, to apps and to vendors, collectors and the control plane alike.
// TLS 1.2 cannot use a post-quantum key exchange, so traffic recorded today
// could be read later (Peter, 2026-12-31).
const MinTLSVersion = tls.VersionTLS13

// PostQuantumCurves are the key exchanges (how the two ends agree on a
// secret key; Go calls them curves) that mix an ordinary curve with
// ML-KEM, built to stay safe against a quantum computer. The proxy's own
// connections to collectors and the control plane take only these, as the
// customer runs both ends (Peter, 2026-12-31).
func PostQuantumCurves() []tls.CurveID {
	return []tls.CurveID{tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024}
}

// CurvesWithP384 are PostQuantumCurves, then plain P-384 as the only
// fallback, for apps and vendors, which the proxy cannot upgrade. Plain
// X25519 and P-256 are left out: 256-bit elliptic curves are in doubt since
// the government statements of 2 December 2026 (Peter, 2026-12-31).
func CurvesWithP384() []tls.CurveID {
	return append(PostQuantumCurves(), tls.CurveP384)
}
