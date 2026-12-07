package ingress

import (
	"context"
	"crypto/tls"
	"errors"
	"hotline-proxy/internal/clock"
	"net"
	"net/http/httptrace"
	"net/netip"
	"slices"
	"time"
)

// ErrProhibited is a vendor address that resolves only to internal IPs.
var ErrProhibited = errors.New("proxy: the vendor address is an internal IP")

// Resolver looks up the addresses of a vendor host. *net.Resolver is one.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Connector opens connections to vendors. *net.Dialer is one.
type Connector interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// NewDialer is a dialer that looks up with r and connects with c, timed by
// clk. allowInternal lets it reach internal IPs.
func NewDialer(r Resolver, c Connector, clk clock.Clock, allowInternal bool) *Dialer {
	return &Dialer{resolver: r, dialer: c, clock: clk, allowInternal: allowInternal}
}

// WithDeadline says, in a call's context, when the call's vendorTimeout
// runs out by the proxy's clock, so each address tried gets its share.
func WithDeadline(ctx context.Context, at time.Time) context.Context {
	return context.WithValue(ctx, deadlineKey{}, at)
}

// deadlineKey holds, in a call's context, when the call's vendorTimeout
// runs out by the proxy's clock.
type deadlineKey struct{}

// Dialer opens connections to vendors. It looks up the host itself, so the
// call's trace sees the DNS and connect phases whichever resolver is used.
type Dialer struct {
	resolver Resolver
	dialer   Connector
	clock    clock.Clock
	// allowInternal lets it connect to internal IPs; otherwise they are
	// left out, so nobody can use the proxy to reach them.
	allowInternal bool
}

func (d *Dialer) Dial(ctx context.Context, network, address string) (net.Conn, error) {
	trace := traceOrNone(ctx)
	host, port, _ := net.SplitHostPort(address)
	ip, err := netip.ParseAddr(host)
	ips := []netip.Addr{ip}
	if err != nil {
		trace.DNSStart(httptrace.DNSStartInfo{Host: host})
		ips, err = d.lookup(ctx, host)
		trace.DNSDone(httptrace.DNSDoneInfo{Err: err})
	}
	if err != nil {
		return nil, err
	}
	if !d.allowInternal {
		ips = slices.DeleteFunc(ips, Internal)
		if len(ips) == 0 {
			return nil, ErrProhibited
		}
	}
	// Addresses are tried one after another, so their connect phases never
	// overlap. Each gets a share of the time left, so one address that never
	// answers can't use up the whole wait.
	var conn net.Conn
	for i := 0; conn == nil && i < len(ips) && ctx.Err() == nil; i++ {
		address = net.JoinHostPort(ips[i].String(), port)
		trace.ConnectStart(network, address)
		conn, err = d.dialOne(ctx, network, address, len(ips)-i)
		trace.ConnectDone(network, address, err)
	}
	if conn == nil && err == nil {
		// The wait ended before any address was tried, as when the proxy
		// stops while a relay starts: say so, never hand on no connection.
		err = ctx.Err()
	}
	return conn, err
}

// traceOrNone is the call's trace hooks, or hooks that do nothing when the
// dial has no call's trace, as with a relay.
func traceOrNone(ctx context.Context) *httptrace.ClientTrace {
	if trace := httptrace.ContextClientTrace(ctx); trace != nil {
		return trace
	}
	return &httptrace.ClientTrace{
		DNSStart:     func(httptrace.DNSStartInfo) {},
		DNSDone:      func(httptrace.DNSDoneInfo) {},
		ConnectStart: func(string, string) {},
		ConnectDone:  func(string, string, error) {},
	}
}

// lookup asks the resolver for the addresses of host. The real resolver
// opens its own connections to DNS servers, and the call's trace would see
// them as connects to the vendor. So the lookup gets a context without the
// trace, which still ends when the call's context does.
func (d *Dialer) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	untraced, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	return d.resolver.LookupNetIP(untraced, "ip", host)
}

// dialOne connects to one address, giving up after its share of the time
// left when other addresses are still to try.
func (d *Dialer) dialOne(ctx context.Context, network, address string, left int) (net.Conn, error) {
	deadline, found := ctx.Value(deadlineKey{}).(time.Time)
	if !found {
		// A relay has no vendorTimeout, only its context's own deadline,
		// and with no deadline at all each address may take as long as it
		// needs, as with Go's own dialer.
		deadline, found = ctx.Deadline()
	}
	if left > 1 && found {
		remaining := deadline.Sub(d.clock.Now())
		// minShare is the least time one address gets while others are
		// left, the same floor Go's own dialer uses. It is set here, not as
		// a constant, so the coverage report sees the line run.
		minShare := 2 * time.Second
		share := max(remaining/time.Duration(left), min(minShare, remaining))
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		timer := d.clock.AfterFunc(share, cancel)
		defer timer.Stop()
	}
	return d.dialer.DialContext(ctx, network, address)
}

// Internal says whether an IP is one the proxy must not reach unless an
// api allows it: loopback, link-local (which holds the cloud metadata
// address), private, shared address space, benchmarking, reserved,
// unspecified and multicast. An IPv4 address written in IPv6 form (mapped,
// IPv4-compatible, NAT64 or 6to4) is judged by the IPv4 address inside it,
// since a gateway on the way turns it back into that address.
func Internal(ip netip.Addr) bool {
	ip = embeddedIPv4(ip)
	// One if per range, not one case listing them all: the coverage report
	// counts a condition only on a line of its own (Peter, 2026-12-04).
	if ip.Is4() {
		b := ip.As4()
		if b[0] == 0 { // 0.0.0.0/8
			return true
		}
		if b[0] == 100 && b[1]&0xc0 == 64 { // shared address space 100.64.0.0/10
			return true
		}
		if b[0] == 198 && b[1]&0xfe == 18 { // benchmarking 198.18.0.0/15
			return true
		}
		if b[0] >= 240 { // reserved 240.0.0.0/4 and broadcast
			return true
		}
	}
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsPrivate() ||
		ip.IsUnspecified() || ip.IsMulticast()
}

// embeddedIPv4 gives the IPv4 address an IPv6 address carries, or the
// address unchanged when it carries none. ::1 and :: are left as they are,
// so they stay loopback and unspecified.
func embeddedIPv4(ip netip.Addr) netip.Addr {
	ip = ip.Unmap()
	if !ip.Is6() || ip.IsLoopback() || ip.IsUnspecified() {
		return ip
	}
	b := ip.As16()
	switch {
	case b[0] == 0x20 && b[1] == 0x02: // 6to4, 2002::/16: the IPv4 address follows the prefix.
		return netip.AddrFrom4([4]byte(b[2:6]))
	case [12]byte(b[:12]) == [12]byte{0, 0x64, 0xff, 0x9b}: // NAT64, 64:ff9b::/96
		return netip.AddrFrom4([4]byte(b[12:]))
	case [12]byte(b[:12]) == [12]byte{}: // IPv4-compatible, ::/96
		return netip.AddrFrom4([4]byte(b[12:]))
	}
	return ip
}

// IsCertificateError says whether a TLS handshake failed on the vendor's
// certificate rather than on the protocol.
func IsCertificateError(err error) bool {
	var cert *tls.CertificateVerificationError
	return errors.As(err, &cert)
}
