package proxyconfig

import "strings"

// Transparent is the transparent part of a listener: connections a firewall
// sent to the proxy, which carry no CONNECT.
type Transparent struct {
	// Certificate authority signs the certificates shown for each site.
	Authority *Cert `reload:"live"`
	// Integration is the ID of every call on the port; empty means
	// not-passed.
	Integration string `reload:"live"`
	// Passthrough lists sites relayed untouched.
	Passthrough Passthrough `reload:"live"`
	// ECHRelay lists the ECH outer names relayed untouched.
	ECHRelay []string `reload:"live"`
}

// ByPort is how a part handles a connection whose host and port the app
// already named: the ports read as calls, the certificate authority that
// signs for the sites in them, and the sites relayed untouched. The capture
// and socks5 parts share it (Peter, 2026-11-13 and 2026-12-09).
type ByPort struct {
	// Certificate authority signs the certificates shown for each site.
	Authority *Cert `reload:"live"`
	// Passthrough lists sites relayed untouched.
	Passthrough Passthrough `reload:"live"`
	// ports are the ports, written as text, whose connections are read as
	// calls. Every other port is relayed untouched.
	ports map[string]bool `reload:"live"`
}

// Reads says whether a connection to port is read as calls: TLS, or else
// plain HTTP. Every other port is relayed untouched.
func (b *ByPort) Reads(port string) bool { return b.ports[port] }

// Capture is the capture part of a listener, the ingress of the macOS
// capture extension.
type Capture struct {
	ByPort `reload:"live"`
}

// Socks5 is the socks5 part of a listener: apps greet it in SOCKS5 to reach
// a host, and the connection then carries their bytes there (Peter,
// 2026-12-09).
type Socks5 struct {
	ByPort `reload:"live"`
	// Integration is the ID of the calls of an app whose user name names
	// no known integration, or that sends none; empty means not-passed.
	Integration string `reload:"live"`
}

// Passes says whether host is relayed untouched: it is listed in
// passthrough, exactly or by a "*." suffix.
func (i *Transparent) Passes(host string) bool {
	return i.Passthrough.Passes(host)
}

// Passthrough lists sites relayed untouched, each a lower case host name or
// "*." and a suffix.
type Passthrough []string

// Passes says whether host is listed, exactly or by a "*." suffix. Any
// spelling of the same site gives the same answer.
func (pt Passthrough) Passes(host string) bool {
	host = SiteName(host)
	for _, p := range pt {
		if suffix, wild := strings.CutPrefix(p, "*"); wild && strings.HasSuffix(host, suffix) && len(host) > len(suffix) || p == host {
			return true
		}
	}
	return false
}

// Relays says whether an ECH outer name is relayed untouched.
func (i *Transparent) Relays(outer string) bool {
	outer = SiteName(outer)
	for _, name := range i.ECHRelay {
		if name == outer {
			return true
		}
	}
	return false
}

// SiteName is a host name as the proxy compares and records it: lower
// case, and without a final dot. "example.com." names the same site as
// "example.com", the dot being the root of DNS, so a passthrough entry
// matches both, whichever of the two the config or the app wrote.
func SiteName(host string) string {
	return strings.TrimSuffix(strings.ToLower(host), ".")
}
