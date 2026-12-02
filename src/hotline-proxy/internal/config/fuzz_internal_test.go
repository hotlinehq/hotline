package config

// Fuzz tests on the site names the config lists, at the unit level (Peter,
// 2026-12-02): every spelling of one site gets the same answer. Plain go
// test runs their seeds and any input saved in testdata/fuzz; the nightly
// workflow fuzz.yml makes up new ones.

import (
	"os"
	"slices"
	"strings"
	"testing"
	"unicode"

	"hotline-proxy/internal/fuzzlog"
	"hotline-proxy/internal/tricky"
)

// TestMain keeps each fuzz worker's output in a file, so a crash says why
// (internal/fuzzlog). It does nothing outside a fuzz worker.
func TestMain(m *testing.M) {
	fuzzlog.Capture()
	os.Exit(m.Run())
}

// FuzzSiteNames checks that a passthrough or ECH relay entry and a host
// name give one answer, however each is spelled: upper or lower case, with
// or without the final dot. It also checks that an entry passes its own
// name, and a "*." entry a site under its suffix but not the suffix alone.
func FuzzSiteNames(f *testing.F) {
	names := tricky.SiteNames()
	for _, entry := range names {
		for _, host := range names {
			f.Add(entry, host)
		}
	}
	f.Fuzz(func(t *testing.T, entry, host string) {
		if strings.Contains(entry, "*") {
			entry = "*." + strings.TrimPrefix(entry, "*.")
		}
		if !dnsName(strings.TrimPrefix(entry, "*.")) || !dnsName(host) {
			return
		}
		var first *bool
		for _, e := range tricky.SiteSpellings(entry) {
			l := &loader{}
			passthrough := l.passthrough("fuzz", []string{e})
			if len(l.problems) > 0 {
				return
			}
			name, wild := strings.CutPrefix(e, "*.")
			switch {
			case wild && !passthrough.Passes("www."+name):
				t.Fatalf("passthrough %q does not pass a site under it", e)
			case wild && (passthrough.Passes(name) || passthrough.Passes("."+name)):
				t.Fatalf("passthrough %q passes %q, the suffix alone", e, name)
			case !wild && !passthrough.Passes(name):
				t.Fatalf("passthrough %q does not pass its own name", e)
			}
			relay := &Transparent{ECHRelay: (&loader{}).echRelay("fuzz", []string{e})}
			for _, h := range tricky.SiteSpellings(host) {
				passes := passthrough.Passes(h)
				if first == nil {
					first = &passes
				}
				if passes != *first {
					t.Fatalf("passthrough %q passes %q: %v, but %q against %q: %v", entry, host, *first, e, h, passes)
				}
				if !strings.HasPrefix(e, "*.") && relay.Relays(h) != passes {
					t.Fatalf("ech relay %q relays %q: %v, but passthrough says %v", e, h, relay.Relays(h), passes)
				}
			}
		}
	})
}

// dnsName says whether a host name could be sent as a DNS name: ASCII
// only (an internationalized name travels in its xn-- form), and no empty
// part between its dots, as only one final dot, the root, may end it.
// Other text has no spellings that name the same site.
func dnsName(host string) bool {
	for _, r := range host {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return !slices.Contains(strings.Split(strings.TrimSuffix(host, "."), "."), "")
}
