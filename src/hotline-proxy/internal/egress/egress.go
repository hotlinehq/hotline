// Package egress is everything that decides what leaves the proxy toward a
// vendor: the connection to the vendor, with the guard that refuses
// internal addresses, the HTTP client for vendor calls with its TLS
// settings, and the request as the vendor gets it, with the headers meant
// for one connection only taken out. It never writes to the app's
// connection: it hands back the vendor's response, cleaned, and package
// ingress writes it to the app (Peter, 2026-12-07, package review Q18).
package egress

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"time"

	"hotline-proxy/internal/clock"
)

// NewTransport is the HTTP client for vendor calls. It looks up with r,
// connects with c, timed by clk, and trusts the vendor certificates roots
// signed. allowInternal lets it reach internal IPs; calls that may get
// their own transport, so a connection opened for them is never reused for
// a call that may not.
func NewTransport(r Resolver, c Connector, clk clock.Clock, roots *x509.CertPool, allowInternal bool) *http.Transport {
	d := NewDialer(r, c, clk, allowInternal)
	return &http.Transport{
		DialContext:         d.Dial,
		TLSClientConfig:     &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:   true,
		DisableCompression:  true,
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     90 * time.Second,
	}
}
