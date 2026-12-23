package specfetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"syscall"
	"time"
)

var errNotPublic = errors.New("no host with a public address is known by this name, and Hotline imports from no other")

// PublicOnly connects to public addresses alone, so that nobody can have the control
// plane read what only its own network should see, such as the metadata service of a
// cloud. It takes no HTTP proxy from the environment: that would look up the name
// itself, and so nothing here could tell where a call goes.
func PublicOnly() http.RoundTripper {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		// It is asked about the address that a name turned out to have, right before
		// the connection to it, so a name cannot change in between.
		ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error { return checkPublic(address) },
	}
	return &http.Transport{
		DialContext:            dialer.DialContext,
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  20 * time.Second,
		IdleConnTimeout:        10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
	}
}

// checkPublic gives errNotPublic for an address with a port that is not public.
func checkPublic(address string) error {
	to, err := netip.ParseAddrPort(address)
	if err != nil || !public(to.Addr()) {
		return errNotPublic
	}
	return nil
}

// public says whether everyone on the internet reaches the same host at an address.
func public(address netip.Addr) bool {
	address = address.Unmap()
	if !address.Is4() {
		// All that is given out for the internet begins with these three bits. The
		// addresses that stand for an IPv4 one, which may be anything, are left out.
		return netip.MustParsePrefix("2000::/3").Contains(address) && !within(address, notPublic6())
	}
	return !within(address, notPublic4())
}

func within(address netip.Addr, blocks []string) bool {
	return slices.ContainsFunc(blocks, func(block string) bool { return netip.MustParsePrefix(block).Contains(address) })
}

// The blocks that IANA lists as not for the internet as a whole.
func notPublic4() []string {
	return []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24",
		"192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
	}
}

func notPublic6() []string {
	return []string{"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20"}
}
