package evidence

import (
	"crypto/x509"
	"encoding/base64"
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"hotline-proxy/internal/ledger"
)

// ProbeChain is the ledger chain of the probes' records. They belong to no
// integration: an endpoint is shared by all of them.
const ProbeChain = "hotline.probe"

// NotConfirmedChain is the ledger chain of the calls whose integration ID
// nobody could tell the proxy of, as the control plane was away for too long.
// An app may send any ID, so they share one chain, and none of them gets into
// that of an integration (Peter, 2026-12-23, Q32).
const NotConfirmedChain = "not-confirmed"

// NotPassedChain is the ledger chain of the calls that are of no integration,
// as their app sent no ID or one that nobody knows.
const NotPassedChain = "not-passed"

// What hotline.integration.state says of a call that is not known to be of an
// integration. Its hotline.integration.id has whatever the app sent (Peter,
// 2026-12-24).
const (
	// StateNotPassed says that the app sent no ID.
	StateNotPassed = "not_passed"
	// StateNotKnown says that nobody knows the ID.
	StateNotKnown = "not_known"
	// StateNotConfirmed says that nobody could tell the proxy in time whether
	// they know the ID.
	StateNotConfirmed = "not_confirmed"
)

// IntegrationOrState is what a record shares with the others of its chain, from
// its attributes: its integration, or the state of a call that is of none.
func IntegrationOrState(attrs []attribute.KeyValue) []attribute.KeyValue {
	var shared []attribute.KeyValue
	for _, kv := range attrs {
		// The state comes after the ID, and is there in its place.
		if kv.Key == "hotline.integration.id" || kv.Key == "hotline.integration.state" {
			shared = []attribute.KeyValue{kv}
		}
	}
	return shared
}

// CertificateChain is a certificate with the ones above it, its own first,
// and its fingerprint: SHA-256, hexadecimal in capitals, as OpenTelemetry
// writes tls.server.hash.sha256. It is what a vendor showed, or the
// ledger's hourly key's certificate with its authorities. It is never
// changed once built: calls on the same certificate share one.
type CertificateChain struct {
	Fingerprint string
	chain       [][]byte
	// subject, issuer and notAfter are read from the first certificate, as
	// OpenTelemetry writes them.
	subject, issuer, notAfter string
}

// ChainOf is the chain of certificates, the first one's own first.
func ChainOf(certificates []*x509.Certificate) *CertificateChain {
	chain := make([][]byte, len(certificates))
	for i, certificate := range certificates {
		chain[i] = certificate.Raw
	}
	leaf := certificates[0]
	return &CertificateChain{
		Fingerprint: ledger.Fingerprint(chain[0]), chain: chain,
		subject: leaf.Subject.String(), issuer: leaf.Issuer.String(), notAfter: leaf.NotAfter.UTC().Format(time.RFC3339),
	}
}

// Attrs are what a certificate record holds, besides a vendor
// certificate's place in the ledger: the certificates, base64, and what
// names the first one, by OpenTelemetry's names (Peter, 2026-12-03, Q1,
// and 2026-12-04 for the batch certificate).
func (v *CertificateChain) Attrs() []attribute.KeyValue {
	chain := make([]string, len(v.chain))
	for i, der := range v.chain {
		chain[i] = base64.StdEncoding.EncodeToString(der)
	}
	return []attribute.KeyValue{
		semconv.TLSServerHashSha256(v.Fingerprint),
		semconv.TLSServerSubject(v.subject),
		semconv.TLSServerIssuer(v.issuer),
		semconv.TLSServerNotAfter(v.notAfter),
		semconv.TLSServerCertificateChain(chain...),
	}
}
