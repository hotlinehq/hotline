package specfetch

import (
	"net/netip"
	"testing"

	. "github.com/onsi/gomega"
)

// Which addresses are public is tested alone: a test cannot connect to all of them.
func TestPublicAddresses(t *testing.T) {
	g := NewWithT(t)
	for _, address := range []string{"1.1.1.1", "8.8.8.8", "172.15.0.1", "172.32.0.1", "100.63.0.1", "::ffff:1.1.1.1", "2606:4700::1111", "2a00:1450::1"} {
		g.Expect(checkPublic(netip.AddrPortFrom(netip.MustParseAddr(address), 443).String())).To(Succeed(), address)
	}
	for _, address := range []string{
		"0.0.0.0", "10.1.2.3", "100.64.0.1", "127.0.0.1", "127.9.9.9", "169.254.169.254", "172.16.0.1", "172.31.255.255", "192.0.0.1", "192.168.1.1",
		"198.18.0.1", "203.0.113.1", "224.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::127.0.0.1", "64:ff9b::a9fe:a9fe", "64:ff9b:1::1", "2002:7f00:1::", "2001::1", "2001:db8::1",
		"fc00::1", "fd00:ec2::254", "fe80::1", "fec0::1", "ff02::1", "3fff::1", "5f00::1",
	} {
		g.Expect(checkPublic(netip.AddrPortFrom(netip.MustParseAddr(address), 443).String())).To(MatchError(errNotPublic), address)
	}
}
