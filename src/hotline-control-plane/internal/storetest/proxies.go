package storetest

import (
	"context"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/proxies"
)

// AccountsAndProxies is one store of both, as the admins of the one change the
// other.
type AccountsAndProxies interface {
	accounts.Store
	proxies.Store
}

// KeepsProxyTokens are the tests of what every proxies.Store does with the
// tokens an organization has.
func KeepsProxyTokens(empty func() AccountsAndProxies) {
	It("gives an organization its proxy tokens, in the order of their names", func() {
		sut := forProxies(empty())
		acme, eva := sut.Company("Acme")
		bolt, bob := sut.Company("Bolt")
		Expect(sut.ProxyTokens(context.Background(), acme.ID)).To(Equal([]proxies.Token{}))
		small := sut.ProxyToken(acme, eva, "prod", map[string]string{"env": "prod", "note": `"quoted" ž`})
		large := sut.ProxyToken(acme, eva, "Prod", map[string]string{})
		sut.ProxyToken(bolt, bob, "prod", map[string]string{})

		Expect(sut.ProxyTokens(context.Background(), acme.ID)).To(Equal([]proxies.Token{large, small}))
	})

	It("keeps a proxy token's name to one in each organization", func() {
		sut := forProxies(empty())
		acme, eva := sut.Company("Acme")
		sut.ProxyToken(acme, eva, "prod", map[string]string{})

		Expect(sut.AddProxyToken(context.Background(), eva.ID, newProxyToken(acme, "prod", map[string]string{}), proxies.Hash{1})).To(MatchError(proxies.ErrNameTaken))
	})

	It("deletes a proxy token of the organization alone", func() {
		sut := forProxies(empty())
		acme, eva := sut.Company("Acme")
		bolt, bob := sut.Company("Bolt")
		first, second := sut.ProxyToken(acme, eva, "first", map[string]string{}), sut.ProxyToken(acme, eva, "second", map[string]string{})

		Expect(sut.DeleteProxyToken(context.Background(), bob.ID, bolt.ID, first.ID)).To(MatchError(proxies.ErrNotFound))
		Expect(sut.DeleteProxyToken(context.Background(), eva.ID, acme.ID, first.ID)).To(Succeed())

		Expect(sut.ProxyTokens(context.Background(), acme.ID)).To(Equal([]proxies.Token{second}))
	})

	It("takes a change of the proxy tokens from the organization's own admin alone", func() {
		sut := forProxies(empty())
		acme, eva := sut.Company("Acme")
		_, outsider := sut.Company("Bolt")
		viewer := sut.User("zoe@acme.example")
		sut.Join(acme, viewer, accounts.Viewer)
		token := sut.ProxyToken(acme, eva, "prod", map[string]string{})

		for by, why := range map[uuid.UUID]error{viewer.ID: accounts.ErrNotAdmin, outsider.ID: accounts.ErrNotFound} {
			Expect(sut.AddProxyToken(context.Background(), by, newProxyToken(acme, "more", nil), proxies.Hash{1})).To(MatchError(why))
			Expect(sut.DeleteProxyToken(context.Background(), by, acme.ID, token.ID)).To(MatchError(why))
		}

		Expect(sut.ProxyTokens(context.Background(), acme.ID)).To(Equal([]proxies.Token{token}))
	})

	It("keeps a proxy token when the admin who made it leaves", func() {
		sut := forProxies(empty())
		acme, eva := sut.Company("Acme")
		jan := sut.User("jan@acme.example")
		sut.Join(acme, jan, accounts.Admin)
		token := sut.ProxyToken(acme, jan, "prod", map[string]string{})

		Expect(sut.RemoveMember(context.Background(), eva.ID, acme.ID, jan.ID)).To(Succeed())

		Expect(sut.ProxyTokens(context.Background(), acme.ID)).To(Equal([]proxies.Token{token}))
	})
}

// KeepsProxies are the tests of what every proxies.Store does with the proxies
// themselves.
func KeepsProxies(empty func() AccountsAndProxies) {
	It("finds a proxy token by its secret, until it is deleted", func() {
		sut := forProxies(empty())
		acme, eva := sut.Company("Acme")
		token, other := sut.ProxyToken(acme, eva, "prod", map[string]string{"env": "prod"}), sut.ProxyToken(acme, eva, "more", map[string]string{})

		Expect(sut.ProxyTokenBySecret(context.Background(), secretOf(token))).To(Equal(token))
		Expect(sut.ExistingProxyTokens(context.Background(), []uuid.UUID{token.ID, other.ID})).To(ConsistOf(token.ID, other.ID))

		Expect(sut.DeleteProxyToken(context.Background(), eva.ID, acme.ID, token.ID)).To(Succeed())

		_, err := sut.ProxyTokenBySecret(context.Background(), secretOf(token))
		Expect(err).To(MatchError(proxies.ErrNotFound))
		Expect(sut.ExistingProxyTokens(context.Background(), []uuid.UUID{token.ID, other.ID})).To(Equal([]uuid.UUID{other.ID}))
	})

	It("gives back a proxy as it was stored last", func() {
		sut := forProxies(empty())
		acme, _ := sut.Company("Acme")
		proxy := sut.Proxy(acme, noon())
		proxy.Token, proxy.Connection, proxy.LastSeenAt = uuid.NewV7(), uuid.NewV7(), noon().Add(time.Minute)
		proxy.Tags, proxy.Version, proxy.ServiceInstanceID = map[string]string{"env": "staging"}, "0.9.1", "run-7"
		proxy.Runtime = "go1.27.4"
		proxy.State, proxy.Problem, proxy.Config = proxies.Failed, "line one\nline two", proxies.Hash{1}
		proxy.Took, proxy.ProxyConfig, proxy.ProxyConfigVersion = proxies.Hash{2}, uuid.NewV7(), 3

		Expect(sut.PutProxy(context.Background(), proxy)).To(Succeed())

		Expect(sut.Store.Proxy(context.Background(), acme.ID, proxy.ID)).To(Equal(proxy))
		Expect(sut.Proxies(context.Background(), acme.ID, proxies.Filter{SeenAfter: noon(), Most: 100})).To(Equal([]proxies.Proxy{proxy}))
	})

	It("keeps the proxies of organizations apart, also those with one ID", func() {
		sut := forProxies(empty())
		acme, _ := sut.Company("Acme")
		bolt, _ := sut.Company("Bolt")
		first := sut.Proxy(acme, noon())
		second := first
		second.Organization, second.Version = bolt.ID, "0.9.1"

		_, err := sut.Store.Proxy(context.Background(), bolt.ID, first.ID)
		Expect(err).To(MatchError(proxies.ErrNoProxy))
		Expect(sut.PutProxy(context.Background(), second)).To(Succeed())

		Expect(sut.Store.Proxy(context.Background(), acme.ID, first.ID)).To(Equal(first))
		Expect(sut.Store.Proxy(context.Background(), bolt.ID, first.ID)).To(Equal(second))
	})

	It("lists the proxies seen after a time, and deletes the others", func() {
		sut := forProxies(empty())
		acme, _ := sut.Company("Acme")
		gone, here, more := sut.Proxy(acme, noon()), sut.Proxy(acme, noon().Add(time.Second)), sut.Proxy(acme, noon().Add(time.Hour))

		Expect(sut.Proxies(context.Background(), acme.ID, proxies.Filter{SeenAfter: noon(), Most: 100})).To(Equal([]proxies.Proxy{here, more}))
		Expect(sut.DeleteProxies(context.Background(), noon())).To(Succeed())

		_, err := sut.Store.Proxy(context.Background(), acme.ID, gone.ID)
		Expect(err).To(MatchError(proxies.ErrNoProxy))
		Expect(sut.Proxies(context.Background(), acme.ID, proxies.Filter{SeenAfter: time.Time{}, Most: 100})).To(Equal([]proxies.Proxy{here, more}))
		Expect(sut.Proxies(context.Background(), uuid.NewV7(), proxies.Filter{SeenAfter: noon(), Most: 100})).To(Equal([]proxies.Proxy{}))
	})

	It("gives the proxies a page at a time, in the order of their IDs", func() {
		sut := forProxies(empty())
		acme, _ := sut.Company("Acme")
		bolt, _ := sut.Company("Bolt")
		first, second := sut.Proxy(acme, noon().Add(time.Second)), sut.Proxy(acme, noon().Add(time.Second))
		sut.Proxy(bolt, noon().Add(time.Second))
		third := sut.Proxy(acme, noon().Add(time.Second))

		Expect(sut.Proxies(context.Background(), acme.ID, proxies.Filter{SeenAfter: noon(), Most: 2})).To(Equal([]proxies.Proxy{first, second}))
		Expect(sut.Proxies(context.Background(), acme.ID, proxies.Filter{SeenAfter: noon(), After: second.ID, Most: 2})).To(Equal([]proxies.Proxy{third}))
		Expect(sut.Proxies(context.Background(), acme.ID, proxies.Filter{SeenAfter: noon(), After: third.ID, Most: 2})).To(Equal([]proxies.Proxy{}))
	})

	It("keeps the proxies that are connected or not, or connected in some states, and counts them", func() {
		sut := forProxies(empty())
		acme, _ := sut.Company("Acme")
		heard := noon().Add(time.Minute)
		silent := sut.Proxy(acme, heard)
		gone := sut.Changed(sut.Proxy(acme, heard.Add(time.Second)), func(p *proxies.Proxy) { p.Connection = uuid.Nil() })
		failed := sut.Changed(sut.Proxy(acme, heard.Add(time.Second)), func(p *proxies.Proxy) { p.State = proxies.Failed })
		orphaned := sut.Changed(sut.Proxy(acme, heard.Add(time.Second)), func(p *proxies.Proxy) { p.State = proxies.Orphaned })
		sent := sut.Proxy(acme, heard.Add(time.Second))
		silentRefused := sut.Changed(sut.Proxy(acme, heard), func(p *proxies.Proxy) { p.State = proxies.Refused })
		yes, no := true, false

		Expect(sut.Kept(acme, heard, nil, nil)).To(Equal([]proxies.Proxy{silent, gone, failed, orphaned, sent, silentRefused}))
		Expect(sut.Kept(acme, heard, &yes, nil)).To(Equal([]proxies.Proxy{failed, orphaned, sent}))
		Expect(sut.Kept(acme, heard, &no, nil)).To(Equal([]proxies.Proxy{silent, gone, silentRefused}))
		Expect(sut.Kept(acme, heard, nil, []proxies.State{proxies.Failed, proxies.Refused})).To(Equal([]proxies.Proxy{failed}), "a state counts only while connected")
		connected, notConnected, err := sut.CountOrganizationProxies(context.Background(), acme.ID, noon(), heard)
		Expect(err).NotTo(HaveOccurred())
		Expect(connected).To(Equal(map[proxies.State]int{proxies.Failed: 1, proxies.Orphaned: 1, proxies.Sent: 1}))
		Expect(notConnected).To(Equal(3))
	})

	It("groups the proxies of one proxy config by all a rollout counts them by", func() {
		sut := forProxies(empty())
		acme, _ := sut.Company("Acme")
		bolt, _ := sut.Company("Bolt")
		heard, config := noon().Add(time.Minute), uuid.NewV7()
		of := func(p *proxies.Proxy) { p.ProxyConfig, p.ProxyConfigVersion, p.Version = config, 2, "1.2.0" }
		sut.Changed(sut.Proxy(acme, heard.Add(time.Second)), of)
		sut.Changed(sut.Proxy(acme, heard.Add(time.Second)), of)
		sut.Changed(sut.Proxy(acme, heard.Add(time.Second)), func(p *proxies.Proxy) { of(p); p.State, p.Problem = proxies.Failed, "port 8443 is taken" })
		sut.Changed(sut.Proxy(acme, heard), of)
		sut.Changed(sut.Proxy(acme, noon()), of)
		sut.Proxy(acme, heard.Add(time.Second))
		sut.Changed(sut.Proxy(bolt, heard.Add(time.Second)), of)

		groups, err := sut.CountRollout(context.Background(), acme.ID, config, noon(), heard)

		Expect(err).NotTo(HaveOccurred())
		Expect(groups).To(ConsistOf(
			proxies.RolloutGroup{Connected: true, State: proxies.Sent, ConfigVersion: 2, Program: "1.2.0", Count: 2},
			proxies.RolloutGroup{Connected: true, State: proxies.Failed, ConfigVersion: 2, Problem: "port 8443 is taken", Program: "1.2.0", Count: 1},
			proxies.RolloutGroup{Connected: false, State: proxies.Sent, ConfigVersion: 2, Program: "1.2.0", Count: 1},
		))
	})

	It("finds proxies by words in their search text", func() {
		sut := forProxies(empty())
		acme, _ := sut.Company("Acme")
		prod := sut.Proxy(acme, noon().Add(time.Second))
		eu := sut.Changed(sut.Proxy(acme, noon().Add(time.Second)), func(p *proxies.Proxy) {
			p.Tags = map[string]string{"env": "prod", "Region": "EU_1", "city": "ZÜRICH"}
		})

		Expect(sut.Found(acme, "env=prod")).To(Equal([]proxies.Proxy{prod, eu}))
		Expect(sut.Found(acme, "prod", "region=eu_1")).To(Equal([]proxies.Proxy{eu}))
		Expect(sut.Found(acme, "city=zürich")).To(Equal([]proxies.Proxy{eu}), "small letters the database may not know")
		Expect(sut.Found(acme, prod.ID.String())).To(Equal([]proxies.Proxy{prod}))
		Expect(sut.Found(acme, "eu%1")).To(BeEmpty(), "a percent sign is a letter, not any letters")
		Expect(sut.Found(acme, "e_v")).To(BeEmpty(), "an underscore is a letter, not any one")
		Expect(sut.Found(acme, `\`)).To(BeEmpty())
		Expect(sut.Found(acme)).To(Equal([]proxies.Proxy{prod, eu}))
	})

	It("keeps so many proxies of an organization that were seen last", func() {
		sut := forProxies(empty())
		acme, _ := sut.Company("Acme")
		bolt, _ := sut.Company("Bolt")
		other := sut.Proxy(bolt, noon())
		last := sut.Proxy(acme, noon().Add(2*time.Minute))
		sut.Proxy(acme, noon())
		middle := sut.Proxy(acme, noon().Add(time.Minute))

		Expect(sut.KeepLatestProxies(context.Background(), acme.ID, 3)).To(Succeed())
		Expect(sut.Proxies(context.Background(), acme.ID, proxies.Filter{SeenAfter: time.Time{}, Most: 100})).To(HaveLen(3))
		Expect(sut.KeepLatestProxies(context.Background(), acme.ID, 2)).To(Succeed())

		Expect(sut.Proxies(context.Background(), acme.ID, proxies.Filter{SeenAfter: time.Time{}, Most: 100})).To(Equal([]proxies.Proxy{last, middle}))
		Expect(sut.Proxies(context.Background(), bolt.ID, proxies.Filter{SeenAfter: time.Time{}, Most: 100})).To(Equal([]proxies.Proxy{other}))
	})

	It("counts the proxies seen after a time that have a connection, by organization and state", func() {
		sut := forProxies(empty())
		acme, _ := sut.Company("Acme")
		bolt, _ := sut.Company("Bolt")
		Expect(sut.CountProxies(context.Background(), noon())).To(BeEmpty())
		sut.Proxy(acme, noon())
		sut.Proxy(acme, noon().Add(time.Second))
		sut.Proxy(acme, noon().Add(time.Second))
		sut.Proxy(bolt, noon().Add(time.Second))
		failed, closed := sut.Proxy(acme, noon().Add(time.Second)), sut.Proxy(bolt, noon().Add(time.Second))
		failed.State = proxies.Failed
		Expect(sut.PutProxy(context.Background(), failed)).To(Succeed())
		Expect(sut.CloseProxyConnection(context.Background(), bolt.ID, closed.ID, closed.Connection)).To(Succeed())

		Expect(sut.CountProxies(context.Background(), noon())).To(Equal(map[uuid.UUID]map[proxies.State]int64{
			acme.ID: {proxies.Sent: 2, proxies.Failed: 1}, bolt.ID: {proxies.Sent: 1},
		}))
	})

	It("closes the connection a proxy has, not the one it had before", func() {
		sut := forProxies(empty())
		acme, _ := sut.Company("Acme")
		proxy := sut.Proxy(acme, noon())

		Expect(sut.CloseProxyConnection(context.Background(), acme.ID, proxy.ID, uuid.NewV7())).To(Succeed())
		Expect(sut.Store.Proxy(context.Background(), acme.ID, proxy.ID)).To(Equal(proxy))
		Expect(sut.CloseProxyConnection(context.Background(), acme.ID, proxy.ID, proxy.Connection)).To(Succeed())

		proxy.Connection = uuid.Nil()
		Expect(sut.Store.Proxy(context.Background(), acme.ID, proxy.ID)).To(Equal(proxy))
	})
}

type proxiesSUT struct {
	storeSUT
	proxies.Store
}

func forProxies(store AccountsAndProxies) proxiesSUT { return proxiesSUT{forStore(store), store} }

func newProxyToken(organization accounts.Organization, name string, tags map[string]string) proxies.Token {
	return proxies.Token{ID: uuid.NewV7(), Organization: organization.ID, Name: name, Tags: tags, CreatedAt: noon()}
}

// ProxyToken stores a token the test only needs to be there.
func (s proxiesSUT) ProxyToken(organization accounts.Organization, by accounts.User, name string, tags map[string]string) proxies.Token {
	token := newProxyToken(organization, name, tags)
	Expect(s.AddProxyToken(context.Background(), by.ID, token, secretOf(token))).WithOffset(1).To(Succeed())
	return token
}

func secretOf(token proxies.Token) proxies.Hash { return proxies.Hash(hash(token.ID.String())) }

// Changed stores a proxy again, changed.
func (s proxiesSUT) Changed(proxy proxies.Proxy, change func(*proxies.Proxy)) proxies.Proxy {
	change(&proxy)
	Expect(s.PutProxy(context.Background(), proxy)).WithOffset(1).To(Succeed())
	return proxy
}

// Kept are the proxies of an organization seen after noon that a filter by
// connection and states keeps.
func (s proxiesSUT) Kept(organization accounts.Organization, heardAfter time.Time, connected *bool, states []proxies.State) []proxies.Proxy {
	list, err := s.Proxies(context.Background(), organization.ID,
		proxies.Filter{SeenAfter: noon(), HeardAfter: heardAfter, Connected: connected, States: states, Most: 10})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return list
}

// Found are the proxies of an organization seen after noon that have each of
// the words in their search text.
func (s proxiesSUT) Found(organization accounts.Organization, words ...string) []proxies.Proxy {
	list, err := s.Proxies(context.Background(), organization.ID, proxies.Filter{SeenAfter: noon(), Words: words, Most: 10})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return list
}

// Proxy stores a proxy the test only needs to be there.
func (s proxiesSUT) Proxy(organization accounts.Organization, seenAt time.Time) proxies.Proxy {
	proxy := proxies.Proxy{
		ID: uuid.NewV7(), Organization: organization.ID, Token: uuid.NewV7(), Tags: map[string]string{"env": "prod"}, Version: "0.9.0",
		Connection: uuid.NewV7(), LastSeenAt: seenAt, State: proxies.Sent,
	}
	Expect(s.PutProxy(context.Background(), proxy)).WithOffset(1).To(Succeed())
	return proxy
}
