package dial

// Fuzz tests on inner functions whose answer has a rule, at the unit level
// (Peter, 2026-12-02). Plain go test runs their seeds and any input saved
// in testdata/fuzz; the nightly workflow fuzz.yml makes up new ones.

import (
	"net/netip"
	"os"
	"testing"

	"hotline-proxy/internal/fuzzlog"
	"hotline-proxy/internal/tricky"
)

// TestMain keeps each fuzz worker's output in a file, so a crash says why
// (internal/fuzzlog). It does nothing outside a fuzz worker.
func TestMain(m *testing.M) {
	fuzzlog.Capture()
	os.Exit(m.Run())
}

// reservedRanges are the address ranges the guard refuses, written out
// here from the standards, apart from the code that checks them: IPv4
// ranges first, then IPv6.
func reservedRanges() []netip.Prefix {
	var prefixes []netip.Prefix
	for _, text := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.168.0.0/16", "198.18.0.0/15", "224.0.0.0/4", "240.0.0.0/4",
		"::/128", "::1/128", "fc00::/7", "fe80::/10", "ff00::/8",
	} {
		prefixes = append(prefixes, netip.MustParsePrefix(text))
	}
	return prefixes
}

// reserved says whether ip lies in one of the reserved ranges.
func reserved(ip netip.Addr) bool {
	for _, p := range reservedRanges() {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// FuzzAddressGuard checks the guard that keeps the proxy from internal
// addresses. An address is refused exactly when it lies in a reserved
// range, and an IPv6 form of an IPv4 address exactly when that IPv4
// address does, since a gateway on the way turns the form back into it.
// Each IPv4 address made up is tried in every IPv6 form too.
func FuzzAddressGuard(f *testing.F) {
	for _, addr := range tricky.Addresses() {
		f.Add(addr.AsSlice())
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		ip, ok := netip.AddrFromSlice(data)
		if !ok {
			return
		}
		want := reserved(ip)
		if v4, form := carriedIPv4(ip); form {
			want = reserved(v4)
		}
		if Internal(ip) != want {
			t.Fatalf("the guard says %v is internal: %v, the reserved ranges say %v", ip, Internal(ip), want)
		}
		if !ip.Is4() {
			return
		}
		for _, form := range tricky.IPv6Forms(ip) {
			if Internal(form.Addr()) != want {
				t.Fatalf("the guard says %v is internal: %v, but its IPv6 form %v: %v", ip, want, form.Addr(), Internal(form.Addr()))
			}
		}
	})
}

// carriedIPv4 finds the IPv4 address that ip is an IPv6 form of, by
// trying the two places a form keeps it. :: and ::1 are no form: they
// stay the unspecified and the loopback address.
func carriedIPv4(ip netip.Addr) (netip.Addr, bool) {
	if ip.Is4() || ip == netip.IPv6Unspecified() || ip == netip.IPv6Loopback() {
		return ip, false
	}
	b := ip.As16()
	for _, v4 := range []netip.Addr{netip.AddrFrom4([4]byte(b[12:])), netip.AddrFrom4([4]byte(b[2:6]))} {
		for _, form := range tricky.IPv6Forms(v4) {
			if form.Contains(ip) {
				return v4, true
			}
		}
	}
	return ip, false
}
