package proxy

import "crypto/tls"

// LeafKindFor lets the small tests in package proxy_test ask which kind of
// key the proxy gives a host's certificate for a hello under authority:
// ml-dsa-87 or p-384.
func LeafKindFor(hello *tls.ClientHelloInfo, authority *tls.Certificate) string {
	return string(leafKindFor(hello, authority))
}
