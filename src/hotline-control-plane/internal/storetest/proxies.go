package storetest

import (
	"context"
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

// KeepsProxyTokens are the tests of what every proxies.Store does.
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
	Expect(s.AddProxyToken(context.Background(), by.ID, token, proxies.Hash(hash(token.ID.String())))).WithOffset(1).To(Succeed())
	return token
}
