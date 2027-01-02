package proxies_test

import (
	"context"
	"crypto/sha256"
	"errors"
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
		toSend, files, err := sut.Files(context.Background(), proxy)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(toSend.Text)).To(Equal(proxies.IdleConfig))
		Expect(files).To(BeEmpty())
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
		sut.Says(proxies.Report{Config: idle()})

		sut.connection = uuid.NewV7()

		Expect(sut.Says(proxies.Report{}).State).To(Equal(proxies.Idle))
	})

	It("gets the config that is for it, and runs it once it took it", func() {
		sut := forConnected(nil)
		config := sut.HasConfig(1)
		sent := sut.Says(proxies.Report{Tags: map[string]string{}})
		Expect(sent).To(And(HaveField("State", proxies.Sent), HaveField("Config", config.Hash), HaveField("ProxyConfig", config.ProxyConfig), HaveField("ProxyConfigVersion", 1)))
		toSend, files, err := sut.Files(context.Background(), sent)
		Expect(err).NotTo(HaveOccurred())
		Expect(toSend).To(Equal(config))
		Expect(files).To(Equal(sut.configs.files))

		Expect(sut.Says(proxies.Report{Config: idle()}).State).To(Equal(proxies.Sent), "another config is no answer")

		Expect(sut.Says(proxies.Report{Config: config.Hash})).To(And(HaveField("State", proxies.Applied), HaveField("Took", config.Hash)))
		Expect(sut.Listed().State).To(Equal(proxies.Applied))
	})

	It("is sent the next config, and keeps the one it has when it cannot use that", func() {
		sut := forConnected(nil)
		first := sut.HasConfig(1)
		sut.Says(proxies.Report{Tags: map[string]string{}})
		took := sut.Says(proxies.Report{Config: first.Hash})
		Expect(sut.HasNews(took)).To(BeFalse())
		Expect(sut.HasNews(proxies.Proxy{})).To(BeFalse())

		second := sut.HasConfig(2)
		Expect(sut.HasNews(took)).To(BeTrue())
		Expect(sut.Says(proxies.Report{})).To(And(HaveField("State", proxies.Sent), HaveField("ProxyConfigVersion", 2)))
		failed := sut.Says(proxies.Report{Config: second.Hash, Problem: "port 8080 is taken"})
		Expect(failed).To(And(HaveField("State", proxies.Failed), HaveField("Problem", "port 8080 is taken"), HaveField("Took", first.Hash)))
		Expect(sut.HasNews(failed)).To(BeFalse())
		Expect(sut.Says(proxies.Report{}).State).To(Equal(proxies.Failed), "it is not sent again")

		sut.configs.config = nil
		Expect(sut.Says(proxies.Report{})).To(And(HaveField("State", proxies.Orphaned), HaveField("Config", first.Hash), HaveField("ProxyConfigVersion", 0)), "it runs the first one")
		sut.configs.config = first
		Expect(sut.Says(proxies.Report{})).To(And(HaveField("State", proxies.Applied), HaveField("Problem", ""), HaveField("ProxyConfigVersion", 1)), "it has it still")
	})

	It("is sent nothing when its config was deleted or changed since it was asked for", func() {
		sut := forConnected(nil)
		first := sut.HasConfig(1)
		sut.Says(proxies.Report{Tags: map[string]string{}, Config: first.Hash})
		sut.HasConfig(2)
		sent := sut.Says(proxies.Report{})
		Expect(sent.State).To(Equal(proxies.Sent))

		for _, now := range []*proxies.Config{nil, first} {
			sut.configs.config = now
			config, files, err := sut.Files(context.Background(), sent)
			Expect(err).NotTo(HaveOccurred())
			Expect(config).To(BeNil(), "above all not the idle config, which would stop its calls")
			Expect(files).To(BeNil())
		}
	})

	It("is given its next config without having said anything", func() {
		sut := forConnected(nil)
		sut.HasConfig(1)
		before := sut.Says(proxies.Report{Tags: map[string]string{}})
		second := sut.HasConfig(2)
		sut.Pass(time.Minute)

		now, changed, err := sut.Follow(context.Background(), before)

		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeTrue())
		Expect(now).To(And(HaveField("State", proxies.Sent), HaveField("Config", second.Hash), HaveField("LastSeenAt", before.LastSeenAt)))
		Expect(sut.Listed()).To(Equal(now))
	})

	It("is followed on its newest connection alone", func() {
		sut := forConnected(nil)
		old := sut.Says(proxies.Report{Tags: map[string]string{}})
		sut.connection = uuid.NewV7()
		now := sut.Says(proxies.Report{})
		sut.HasConfig(1)

		_, changed, err := sut.Follow(context.Background(), old)

		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeFalse())
		Expect(sut.Listed()).To(Equal(now))
	})

	It("is not followed once it is forgotten", func() {
		sut := forConnected(nil)
		gone := sut.Says(proxies.Report{Tags: map[string]string{}})
		sut.HasConfig(1)
		sut.Pass(8 * 24 * time.Hour)
		Expect(sut.Forget(context.Background(), sut.acme)).To(Succeed())

		Expect(sut.HasNews(gone)).To(BeFalse())
	})

	It("is sent its config again when it lost the one it took", func() {
		sut := forConnected(nil)
		config := sut.HasConfig(1)
		sut.Says(proxies.Report{Tags: map[string]string{}, Config: config.Hash})
		sut.Says(proxies.Report{Config: config.Hash, Problem: "the disk is full"})
		sut.configs.config = nil

		Expect(sut.Says(proxies.Report{})).To(And(HaveField("State", proxies.Sent), HaveField("Config", idle())))
	})

	It("keeps its config when none is for it any more, and says so", func() {
		sut := forConnected(nil)
		config := sut.HasConfig(1)
		took := sut.Says(proxies.Report{Tags: map[string]string{}, Config: config.Hash})
		sut.configs.config = nil

		Expect(sut.HasNews(took)).To(BeTrue())
		orphaned := sut.Says(proxies.Report{})
		Expect(orphaned).To(And(HaveField("State", proxies.Orphaned), HaveField("Config", config.Hash), HaveField("ProxyConfigVersion", 1)))
		Expect(sut.HasNews(orphaned)).To(BeFalse())

		sut.configs.config = config
		Expect(sut.Says(proxies.Report{}).State).To(Equal(proxies.Applied))
	})

	It("shows why its config cannot be sent", func() {
		sut := forConnected(nil)
		sut.HasConfig(1).Problem = "it is too large"

		Expect(sut.Says(proxies.Report{Tags: map[string]string{}})).To(And(HaveField("State", proxies.Failed), HaveField("Problem", "it is too large")))
	})

	It("is not changed while nobody can tell which config is for it", func() {
		sut := forConnected(nil)
		sut.HasConfig(1)
		proxy := sut.Says(proxies.Report{Tags: map[string]string{}})
		sut.configs.broken = errBroken

		_, _, err := sut.Report(proxies.Report{Config: idle()})
		Expect(err).To(MatchError(errBroken))
		_, _, err = sut.Follow(context.Background(), proxy)
		Expect(err).To(MatchError(errBroken))
		_, _, err = sut.Files(context.Background(), proxy)
		Expect(err).To(MatchError(errBroken))
		Expect(sut.Listed()).To(Equal(proxy))
	})

	It("has to say who it is when we do not know it", func() {
		sut := forConnected(nil)

		_, _, err := sut.Report(proxies.Report{Config: idle()})

		Expect(err).To(MatchError(proxies.ErrNotDescribed))
		Expect(sut.All()).To(BeEmpty())
	})

	DescribeTable("is refused with other tags than its token asks for",
		func(tags map[string]string, why string) {
			sut := forConnected(map[string]string{"env": "prod"})

			Expect(sut.Says(proxies.Report{Tags: tags, Config: idle()})).To(And(HaveField("State", proxies.Refused), HaveField("Problem", why)))
			Expect(sut.Listed().Problem).To(Equal(why))
			sut.HasConfig(1)
			Expect(sut.HasNews(sut.Listed())).To(BeFalse())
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

		Expect(sut.All()).To(HaveLen(3))
	})

	It("is listed a page at a time, in the order of the IDs", func() {
		sut := forConnected(nil)
		started := make([]uuid.UUID, 3)
		for i := range started {
			sut.id = uuid.NewV7()
			started[i] = sut.id
			sut.Says(proxies.Report{Tags: map[string]string{}})
		}

		first, more := sut.Page(uuid.Nil(), 2)
		Expect(first).To(Equal(started[:2]))
		Expect(more).To(BeTrue())
		last, more := sut.Page(started[1], 2)
		Expect(last).To(Equal(started[2:]))
		Expect(more).To(BeFalse())
	})

	It("keeps the service instance ID of its telemetry, and is found by it", func() {
		sut := forConnected(nil)
		sut.Says(proxies.Report{Tags: map[string]string{}, Version: "0.9.0", ServiceInstanceID: "Run-1"})
		sut.Says(proxies.Report{})

		Expect(sut.Listed().ServiceInstanceID).To(Equal("Run-1"), "a report without a description keeps it")
		Expect(sut.Find("run-1")).To(HaveLen(1))
	})

	It("keeps the Go it was built with", func() {
		sut := forConnected(nil)
		sut.Says(proxies.Report{Tags: map[string]string{}, Version: "0.9.0", Runtime: "go1.27.4"})
		sut.Says(proxies.Report{})

		Expect(sut.Listed().Runtime).To(Equal("go1.27.4"), "a report without a description keeps it")
	})

	It("cuts a Go version longer than 100 characters", func() {
		sut := forConnected(nil)
		sut.Says(proxies.Report{Tags: map[string]string{}, Runtime: strings.Repeat("a", 101)})

		Expect(sut.Listed().Runtime).To(HaveLen(100))
	})

	It("cuts a service instance ID longer than 100 characters", func() {
		sut := forConnected(nil)
		sut.Says(proxies.Report{Tags: map[string]string{}, ServiceInstanceID: strings.Repeat("a", 101)})

		Expect(sut.Listed().ServiceInstanceID).To(HaveLen(100))
	})

	It("is counted in its views, and found by its tags", func() {
		sut := forConnected(nil)
		sut.Says(proxies.Report{Tags: map[string]string{"env": "prod"}})
		Expect(sut.Counts()).To(Equal(proxies.Counts{All: 1, Connected: 1}))
		Expect(sut.InView(proxies.Connected)).To(HaveLen(1))
		Expect(sut.InView(proxies.Attention)).To(BeEmpty())

		sut.Pass(90 * time.Second)
		Expect(sut.Counts()).To(Equal(proxies.Counts{All: 1, NotConnected: 1}))
		Expect(sut.InView(proxies.NotConnected)).To(HaveLen(1))
		Expect(sut.Find("ENV=prod")).To(HaveLen(1))
		Expect(sut.Find("env=prod\t"+sut.id.String())).To(HaveLen(1), "any space between words")
		Expect(sut.Find("env=prod\x00")).To(BeEmpty(), "no tag has such letters")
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
		Expect(sut.All()).To(BeEmpty())
		gone := sut.id
		sut.id = uuid.NewV7()
		sut.Says(proxies.Report{Tags: map[string]string{}})
		Expect(sut.Forget(context.Background(), sut.acme)).To(Succeed())
		_, err := sut.store.Proxy(context.Background(), sut.acme, gone)
		Expect(err).To(MatchError(proxies.ErrNoProxy))
	})

	It("is counted by its organization and state while it is connected", func() {
		sut := forConnected(nil)
		Expect(sut.Count(context.Background())).To(BeEmpty())
		sut.Says(proxies.Report{Tags: map[string]string{}, Config: idle()})

		Expect(sut.Count(context.Background())).To(Equal(map[uuid.UUID]map[proxies.State]int64{sut.acme: {
			proxies.Sent: 0, proxies.Applied: 0, proxies.Idle: 1, proxies.Orphaned: 0, proxies.Failed: 0, proxies.Refused: 0,
		}}), "the other states are 0, so that an alarm on one of them ends")

		sut.Pass(90 * time.Second)
		Expect(sut.Count(context.Background())).To(BeEmpty())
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

		Expect(sut.All()).To(And(HaveLen(10_000), Not(ContainElement(HaveField("ID", first)))))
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

var errBroken = errors.New("broken")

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

// HasNews says whether another config is for a proxy than it was told.
func (s *connectedSUT) HasNews(proxy proxies.Proxy) bool {
	_, changed, err := s.Follow(context.Background(), proxy)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return changed
}

// HasConfig makes a version of a proxy config that is for the proxy.
func (s *connectedSUT) HasConfig(version int) *proxies.Config {
	text := fmt.Appendf(nil, "version %d", version)
	s.configs.config = &proxies.Config{Text: text, Hash: sha256.Sum256(text), ProxyConfig: uuid.NewV7(), Version: version}
	s.configs.files = map[string][]byte{"specs/a.yaml": []byte("the spec")}
	return s.configs.config
}

// Listed is the one proxy in the list.
func (s *connectedSUT) Listed() proxies.Proxy {
	list := s.All()
	Expect(list).WithOffset(1).To(HaveLen(1))
	return list[0]
}

// All are the proxies of Acme, in one page.
func (s proxiesSUT) All() []proxies.Proxy {
	list, more, err := s.List(context.Background(), s.acme, proxies.Query{Limit: 20_000})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(more).WithOffset(1).To(BeFalse())
	return list
}

// Counts are how many proxies of Acme each view has.
func (s proxiesSUT) Counts() proxies.Counts {
	counts, err := s.CountViews(context.Background(), s.acme)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return counts
}

// InView are the proxies of Acme in a view.
func (s proxiesSUT) InView(view proxies.View) []proxies.Proxy {
	list, _, err := s.List(context.Background(), s.acme, proxies.Query{View: view, Limit: 10})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return list
}

// Find are the proxies of Acme that a search finds.
func (s proxiesSUT) Find(search string) []proxies.Proxy {
	list, _, err := s.List(context.Background(), s.acme, proxies.Query{Search: search, Limit: 10})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return list
}

// Page is a page of Acme's proxies, and whether more come after it.
func (s proxiesSUT) Page(after uuid.UUID, limit int) ([]uuid.UUID, bool) {
	list, more, err := s.List(context.Background(), s.acme, proxies.Query{After: after, Limit: limit})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	ids := make([]uuid.UUID, len(list))
	for i, proxy := range list {
		ids[i] = proxy.ID
	}
	return ids, more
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
