package proxies_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/proxies"
)

var _ = Describe("Who connects with a proxy token", func() {
	It("is known by its secret, until the token is deleted", func() {
		sut := forAcme()
		token, secret, err := sut.CreateToken("prod", nil)
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.TokenOf(context.Background(), secret, somewhere())).To(Equal(token))
		Expect(sut.DeletedTokens(context.Background(), []uuid.UUID{token.ID})).To(BeEmpty())

		Expect(sut.DeleteToken(context.Background(), sut.eva, sut.acme, token.ID)).To(Succeed())
		Expect(sut.Try(secret, somewhere())).To(MatchError(proxies.ErrSecret))
		Expect(sut.DeletedTokens(context.Background(), []uuid.UUID{token.ID})).To(Equal([]uuid.UUID{token.ID}))
	})

	It("is counted together with others when they come from more than 100,000 networks", func() {
		sut := forAcme()
		address := netip.MustParseAddr("10.0.0.0")
		for range 100_000 {
			_ = sut.Try("wrong", address)
			address = address.Next()
		}
		for range 100 {
			Expect(sut.Try("wrong", address)).To(MatchError(proxies.ErrSecret))
			address = address.Next()
		}

		Expect(sut.Try("wrong", address)).To(MatchError(proxies.ErrTooManyTries))
		Expect(sut.Try("wrong", netip.MustParseAddr("10.0.0.0"))).To(MatchError(proxies.ErrSecret))
	})

	DescribeTable("has 100 tries with a wrong one in 10 minutes from one network",
		func(first, same, other string) {
			sut := forAcme()
			_, secret, err := sut.CreateToken("prod", nil)
			Expect(err).NotTo(HaveOccurred())
			for range 100 {
				Expect(sut.Try("wrong", netip.MustParseAddr(first))).To(MatchError(proxies.ErrSecret))
			}

			Expect(sut.Try("wrong", netip.MustParseAddr(same))).To(MatchError(proxies.ErrTooManyTries))
			Expect(sut.Try(secret, netip.MustParseAddr(same))).To(Succeed(), "a right one always works")
			Expect(sut.Try("wrong", netip.MustParseAddr(other))).To(MatchError(proxies.ErrSecret))

			sut.Pass(10 * time.Minute)
			Expect(sut.Try("wrong", netip.MustParseAddr(same))).To(MatchError(proxies.ErrSecret))
		},
		Entry("IPv4", "192.0.2.1", "::ffff:192.0.2.1", "192.0.2.2"),
		Entry("IPv6, where one computer has many", "2001:db8::1", "2001:db8::2", "2001:db8:0:1::1"),
	)
})

var _ = Describe("A proxy", func() {
	It("is listed with its tags, and is idle once it runs the idle config", func() {
		sut := forConnected(map[string]string{"env": "prod"})

		proxy, before, err := sut.Report(proxies.Report{Tags: map[string]string{"env": "prod", "zone": "eu"}, Version: "0.9.0"})

		Expect(err).NotTo(HaveOccurred())
		Expect(before).To(BeEmpty())
		Expect(proxy).To(Equal(proxies.Proxy{
			ID: sut.id, Organization: sut.acme, Token: sut.token.ID, Tags: map[string]string{"env": "prod", "zone": "eu"}, Version: "0.9.0",
			Connection: sut.connection, LastSeenAt: *sut.now, State: proxies.Sent, Config: idle(),
		}))
		Expect(sut.Listed()).To(Equal(proxy))

		_, before, err = sut.Report(proxies.Report{Config: idle()})
		Expect(err).NotTo(HaveOccurred())
		Expect(before).To(Equal(proxies.Sent))
		Expect(sut.Listed()).To(And(HaveField("State", proxies.Idle), HaveField("Tags", HaveKey("zone"))))
	})

	It("shows why it did not take its config", func() {
		sut := forConnected(nil)
		sut.Says(proxies.Report{Tags: map[string]string{}})

		sut.Says(proxies.Report{Config: idle(), Problem: "port 8081\nis taken\x00\x1b" + strings.Repeat("ž", 2000)})

		Expect(sut.Listed()).To(And(HaveField("State", proxies.Failed), HaveField("Problem", HavePrefix("port 8081\nis taken  ž"))))
		Expect([]rune(sut.Listed().Problem)).To(HaveLen(2000))
	})

	It("is sent its config until it says what it did with it, and not again", func() {
		sut := forConnected(nil)
		Expect(sut.Says(proxies.Report{Tags: map[string]string{}}).State).To(Equal(proxies.Sent))
		Expect(sut.Says(proxies.Report{}).State).To(Equal(proxies.Sent))
		Expect(sut.Says(proxies.Report{Config: proxies.Hash{1}}).State).To(Equal(proxies.Sent), "another config is no answer")
		sut.Says(proxies.Report{Config: idle()})

		sut.connection = uuid.NewV7()

		Expect(sut.Says(proxies.Report{}).State).To(Equal(proxies.Idle))
	})

	It("has to say who it is when we do not know it", func() {
		sut := forConnected(nil)

		_, _, err := sut.Report(proxies.Report{Config: idle()})

		Expect(err).To(MatchError(proxies.ErrNotDescribed))
		Expect(sut.List(context.Background(), sut.acme)).To(BeEmpty())
	})

	DescribeTable("is refused with other tags than its token asks for",
		func(tags map[string]string, why string) {
			sut := forConnected(map[string]string{"env": "prod"})

			Expect(sut.Says(proxies.Report{Tags: tags, Config: idle()})).To(And(HaveField("State", proxies.Refused), HaveField("Problem", why)))
			Expect(sut.Listed().Problem).To(Equal(why))
		},
		Entry("another value", map[string]string{"env": "staging"}, "the proxy token asks for the tag env=prod, and the proxy has env=staging"),
		Entry("none", map[string]string{}, "the proxy token asks for the tag env=prod, and the proxy has no tag env"),
		Entry("too many", tooManyTags(), "the proxy has more than 20 tags"),
		Entry("one with no name", map[string]string{"env": "prod", "": "eu"}, `the proxy's tag "" is not a name of 1 to 100 characters with a value of at most 200, on one line`),
		Entry("one nobody can read", map[string]string{"env": "prod", "a\x00": "eu"}, `the proxy's tag "a " is not a name of 1 to 100 characters with a value of at most 200, on one line`),
		Entry("a value too long", map[string]string{"env": strings.Repeat("a", 201)}, `the proxy's tag "env" is not a name of 1 to 100 characters with a value of at most 200, on one line`),
	)

	It("that was refused has to say its tags again, and is taken with the right ones", func() {
		sut := forConnected(map[string]string{"env": "prod"})
		sut.Says(proxies.Report{Tags: map[string]string{"env": "staging"}})

		_, _, err := sut.Report(proxies.Report{})
		Expect(err).To(MatchError(proxies.ErrNotDescribed))

		Expect(sut.Says(proxies.Report{Tags: map[string]string{"env": "prod"}})).To(And(HaveField("State", proxies.Sent), HaveField("Problem", "")))
	})

	It("is another one for each start with the same token", func() {
		sut := forConnected(nil)
		for range 3 {
			sut.id = uuid.NewV7()
			sut.Says(proxies.Report{Tags: map[string]string{}})
		}

		Expect(sut.List(context.Background(), sut.acme)).To(HaveLen(3))
	})

	It("is not connected once its connection closes", func() {
		sut := forConnected(nil)
		old := sut.connection
		sut.Says(proxies.Report{Tags: map[string]string{}})
		sut.connection = uuid.NewV7()
		sut.Says(proxies.Report{})

		Expect(sut.Closed(context.Background(), sut.acme, sut.id, old)).To(Succeed())
		Expect(sut.Listed().Connection).To(Equal(sut.connection), "it has a new one")

		Expect(sut.Closed(context.Background(), sut.acme, sut.id, sut.connection)).To(Succeed())
		Expect(sut.Listed().Connection).To(Equal(uuid.Nil()))
	})

	It("is not connected when it says nothing for 90 seconds, and forgotten after 7 days", func() {
		sut := forConnected(nil)
		sut.Says(proxies.Report{Tags: map[string]string{}})

		sut.Pass(89 * time.Second)
		Expect(sut.Listed().Connection).To(Equal(sut.connection))
		sut.Pass(time.Second)
		Expect(sut.Listed().Connection).To(Equal(uuid.Nil()))

		sut.Pass(7*24*time.Hour - 90*time.Second)
		Expect(sut.List(context.Background(), sut.acme)).To(BeEmpty())
		gone := sut.id
		sut.id = uuid.NewV7()
		sut.Says(proxies.Report{Tags: map[string]string{}})
		Expect(sut.Forget(context.Background(), sut.acme)).To(Succeed())
		_, err := sut.store.Proxy(context.Background(), sut.acme, gone)
		Expect(err).To(MatchError(proxies.ErrNoProxy))
	})

	It("is kept while its organization has no more than 10,000", func() {
		sut := forConnected(nil)
		first := sut.id
		sut.Says(proxies.Report{Tags: map[string]string{}})
		for range 10_000 {
			sut.id = uuid.NewV7()
			sut.Pass(time.Second)
			sut.Says(proxies.Report{Tags: map[string]string{}})
		}

		Expect(sut.Forget(context.Background(), sut.acme)).To(Succeed())

		Expect(sut.List(context.Background(), sut.acme)).To(And(HaveLen(10_000), Not(ContainElement(HaveField("ID", first)))))
	})

	It("with nothing new to say is stored every 20 seconds alone", func() {
		sut := forConnected(nil)
		sut.Says(proxies.Report{Tags: map[string]string{}})
		start := *sut.now

		sut.Pass(19 * time.Second)
		sut.Says(proxies.Report{Tags: map[string]string{}})
		Expect(sut.Listed().LastSeenAt).To(Equal(start))

		sut.Pass(time.Second)
		sut.Says(proxies.Report{})
		Expect(sut.Listed().LastSeenAt).To(Equal(start.Add(20 * time.Second)))
	})
})

func somewhere() netip.Addr { return netip.MustParseAddr("192.0.2.1") }

// idle is the hash of the idle config.
func idle() proxies.Hash { return sha256.Sum256([]byte(proxies.IdleConfig)) }

// connectedSUT is a proxy that connected with a token of Acme.
type connectedSUT struct {
	proxiesSUT

	token          proxies.Token
	id, connection uuid.UUID
}

func forConnected(wanted map[string]string) *connectedSUT {
	sut := forAcme()
	token, _, err := sut.CreateToken("prod", wanted)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return &connectedSUT{sut, token, uuid.NewV7(), uuid.NewV7()}
}

func (s *connectedSUT) Report(report proxies.Report) (proxies.Proxy, proxies.State, error) {
	report.Proxy, report.Connection = s.id, s.connection
	return s.Proxies.Report(context.Background(), s.token, report)
}

// Says is a report that has to work.
func (s *connectedSUT) Says(report proxies.Report) proxies.Proxy {
	proxy, _, err := s.Report(report)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return proxy
}

// Listed is the one proxy in the list.
func (s *connectedSUT) Listed() proxies.Proxy {
	list, err := s.List(context.Background(), s.acme)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(list).WithOffset(1).To(HaveLen(1))
	return list[0]
}

// Try connects with a secret.
func (s proxiesSUT) Try(secret string, from netip.Addr) error {
	_, err := s.TokenOf(context.Background(), secret, from)
	return err
}

func (s proxiesSUT) Pass(time time.Duration) { *s.now = s.now.Add(time) }

func tooManyTags() map[string]string {
	tags := map[string]string{}
	for i := range 21 {
		tags[fmt.Sprintf("tag%d", i)] = ""
	}
	return tags
}
