// Package tricky holds valid but unusual inputs that the standards allow
// and that a test written from the plan tends to miss: a site name with a
// final dot, an IPv4 address written inside an IPv6 one. Fuzz targets take
// their seeds from here, and tests loop over the same lists, so each
// lesson is written once (Peter, 2026-12-02). Add to it whenever a fixed
// fault teaches a new one.
package tricky

import (
	"net/netip"
	"strings"
)

// SiteNames are host names and passthrough entries in the spellings DNS
// allows: mixed case, a final dot (the root of DNS), a "*." suffix, an
// internationalized name in its ASCII form, and an IP literal.
func SiteNames() []string {
	return []string{
		"bank.example.com",
		"bank.example.com.",
		"BANK.Example.COM",
		"*.example.com",
		"*.example.com.",
		"example.com",
		"xn--bcher-kva.example",
		"a.b.c.example.co.uk",
		"localhost",
		"127.0.0.1",
	}
}

// SiteSpellings are the spellings of one site name that name the same
// site: as written, lower case, upper case, and each of those with a final
// dot. The name has no empty part between its dots.
func SiteSpellings(name string) []string {
	name = strings.TrimSuffix(name, ".")
	var spellings []string
	for _, cased := range []string{name, strings.ToLower(name), strings.ToUpper(name)} {
		spellings = append(spellings, cased, cased+".")
	}
	return spellings
}

// Addresses are IP addresses from the reserved ranges and next to their
// edges, with public ones beside them.
func Addresses() []netip.Addr {
	var addrs []netip.Addr
	for _, text := range []string{
		"169.254.169.254", "198.18.0.1", "198.20.0.1", "100.64.0.1", "100.128.0.1",
		"240.0.0.1", "255.255.255.255", "224.0.0.1", "10.0.0.1", "172.16.0.1",
		"192.168.1.1", "127.0.0.1", "0.0.0.0", "8.8.8.8", "1.1.1.1",
		"::1", "::", "fe80::1", "fc00::1", "ff02::1", "2001:4860:4860::8888",
		"64:ff9b::a9fe:a9fe", "2002:a9fe:a9fe::", "2002:a9fe:a9fe:1::1", "::a9fe:a9fe", "::ffff:169.254.169.254",
	} {
		addrs = append(addrs, netip.MustParseAddr(text))
	}
	return addrs
}

// IPv6Forms are the ways IPv6 writes one IPv4 address, each of which a
// gateway on the way can turn back into it: mapped (::ffff:0:0/96),
// IPv4-compatible (::/96), NAT64 (64:ff9b::/96), each one address, and
// 6to4 (2002::/16), a whole network of addresses after the prefix and the
// IPv4 address.
func IPv6Forms(v4 netip.Addr) []netip.Prefix {
	b := v4.As4()
	var compatible, nat64, sixToFour [16]byte
	copy(compatible[12:], b[:])
	nat64[1], nat64[2], nat64[3] = 0x64, 0xff, 0x9b
	copy(nat64[12:], b[:])
	sixToFour[0], sixToFour[1] = 0x20, 0x02
	copy(sixToFour[2:6], b[:])
	return []netip.Prefix{
		netip.PrefixFrom(netip.AddrFrom16(v4.As16()), 128),
		netip.PrefixFrom(netip.AddrFrom16(compatible), 128),
		netip.PrefixFrom(netip.AddrFrom16(nat64), 128),
		netip.PrefixFrom(netip.AddrFrom16(sixToFour), 48),
	}
}

// JSONNumbers are JSON number texts written in the ways that broke Hotline's
// number checks (Peter, 2026-12-23): zero with a large exponent, which is
// still zero; a fraction that is a whole number; integers at 2^53 and past
// it, where a float64 stops holding every integer exactly; and exponents past what a float64 can reach.
func JSONNumbers() []string {
	return []string{
		"0", "-0", "0e100", "0.0e-5", "0E+0",
		"1.0", "1.5e1", "1e+1", "1E-1", "-1e-1",
		"9007199254740992", "9007199254740993", "-9007199254740993",
		"18446744073709551616", "123456789012345678901234567890",
		"1e308", "1e400", "-1e400", "1e-400",
	}
}

// JSONSchemas are JSON Schemas, written as JSON text, whose meaning is easy to
// get wrong when a check or a comparison reads them (Peter, 2026-12-23).
func JSONSchemas() []string {
	return []string{
		// Booleans: true lets every value in, false none.
		`true`,
		`false`,
		`{}`,
		// A reference to a schema that lets nothing in.
		`{"$ref":"#/$defs/never","$defs":{"never":false}}`,
		// A list of types, which takes more than any one of them.
		`{"type":["number","integer"]}`,
		`{"type":["string","integer"]}`,
		// A range with integers in it, though it spans only 1.
		`{"type":"number","minimum":0,"maximum":1}`,
		// A range with no integer in it.
		`{"type":"number","exclusiveMinimum":0,"exclusiveMaximum":1}`,
		// Ends past 2^53 that become the same float64.
		`{"type":"number","exclusiveMinimum":100000000000000000000,"exclusiveMaximum":100000000000000000001}`,
		// A limit past 2^53.
		`{"type":"integer","maximum":9007199254740993}`,
		// Choices that overlap: every integer is also a number.
		`{"oneOf":[{"type":"integer"},{"type":"number"}]}`,
		// A choice with no type, whose enum lets text in.
		`{"anyOf":[{"type":"array"},{"enum":["x"]}]}`,
		// OpenAPI 3.0's nullable, on a schema with no type.
		`{"enum":["a"],"nullable":true}`,
		// An open object: a new optional field still limits old values.
		`{"properties":{"code":{"type":"string"}}}`,
		// A rule that applies only when a field is there.
		`{"dependentSchemas":{"a":{"required":["b"]}}}`,
		// Data that only looks like a reference.
		`{"const":{"$ref":"literal.yaml"}}`,
		`{"enum":[{"$ref":"#/x"}]}`,
	}
}
