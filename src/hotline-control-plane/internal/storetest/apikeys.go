package storetest

import (
	"context"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/integrations"
)

// AccountsAndAPIKeys is one store of both, and of what a program with an API
// key may change.
type AccountsAndAPIKeys interface {
	AccountsAndIntegrations
	apikeys.Store
}

// KeepsAPIKeys are the tests of what every apikeys.Store does.
func KeepsAPIKeys(empty func() AccountsAndAPIKeys) {
	It("gives an organization its API keys, in the order of their names", func() {
		sut := forAPIKeys(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		Expect(sut.APIKeys(context.Background(), acme.ID)).To(Equal([]apikeys.Key{}))
		second := newAPIKey(acme, "second")
		second.EndsAt = noon().Add(time.Hour)
		Expect(sut.AddAPIKey(context.Background(), acme.Admin, second, apikeys.Hash{2})).To(Succeed())
		first := sut.APIKey(acme, "First", apikeys.Hash{1})
		sut.APIKey(bolt, "First", apikeys.Hash{3})

		Expect(sut.APIKeys(context.Background(), acme.ID)).To(Equal([]apikeys.Key{first, second}))
	})

	It("finds an API key by its secret, and keeps when it was used", func() {
		sut := forAPIKeys(empty())
		acme := sut.Shops("Acme")
		key := sut.APIKey(acme, "shop", apikeys.Hash{1})
		sut.APIKey(acme, "other", apikeys.Hash{2})

		Expect(sut.UseAPIKey(context.Background(), key, noon())).To(Succeed())
		Expect(sut.UseAPIKey(context.Background(), key, noon().Add(-time.Second))).To(Succeed(), "from a call that read the key before")
		Expect(sut.UseAPIKey(context.Background(), newAPIKey(acme, "gone"), noon())).To(Succeed())

		key.LastUsedAt = noon()
		Expect(sut.APIKeyBySecret(context.Background(), apikeys.Hash{1})).To(Equal(key))
		Expect(sut.UseAPIKey(context.Background(), key, noon().Add(time.Hour))).To(Succeed())
		key.LastUsedAt = noon().Add(time.Hour)
		Expect(sut.APIKeyBySecret(context.Background(), apikeys.Hash{1})).To(Equal(key))
		_, err := sut.APIKeyBySecret(context.Background(), apikeys.Hash{9})
		Expect(err).To(MatchError(apikeys.ErrNotFound))
	})

	It("takes no API key with a name another has", func() {
		sut := forAPIKeys(empty())
		acme := sut.Shops("Acme")
		key := sut.APIKey(acme, "shop", apikeys.Hash{1})

		Expect(sut.AddAPIKey(context.Background(), acme.Admin, newAPIKey(acme, "shop"), apikeys.Hash{2})).To(MatchError(apikeys.ErrNameTaken))

		Expect(sut.APIKeys(context.Background(), acme.ID)).To(Equal([]apikeys.Key{key}))
	})

	It("deletes an API key of the organization alone, and its name is free", func() {
		sut := forAPIKeys(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		key := sut.APIKey(acme, "shop", apikeys.Hash{1})

		Expect(sut.DeleteAPIKey(context.Background(), bolt.Admin, bolt.ID, key.ID)).To(MatchError(apikeys.ErrNotFound))
		Expect(sut.APIKeys(context.Background(), acme.ID)).To(HaveLen(1))
		Expect(sut.DeleteAPIKey(context.Background(), acme.Admin, acme.ID, key.ID)).To(Succeed())
		Expect(sut.DeleteAPIKey(context.Background(), acme.Admin, acme.ID, key.ID)).To(MatchError(apikeys.ErrNotFound))

		_, err := sut.APIKeyBySecret(context.Background(), apikeys.Hash{1})
		Expect(err).To(MatchError(apikeys.ErrNotFound))
		sut.APIKey(acme, "shop", apikeys.Hash{2})
	})

	It("takes a change of API keys from the organization's own admin alone, never from an API key", func() {
		sut := forAPIKeys(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		viewer := sut.User("zoe@acme.example")
		sut.Join(acme.Organization, viewer, accounts.Viewer)
		key := sut.APIKey(acme, "shop", apikeys.Hash{1})

		for by, why := range map[uuid.UUID]error{viewer.ID: accounts.ErrNotAdmin, bolt.Admin: accounts.ErrNotFound, key.ID: accounts.ErrNotFound} {
			Expect(sut.AddAPIKey(context.Background(), by, newAPIKey(acme, "more"), apikeys.Hash{2})).To(MatchError(why))
			Expect(sut.DeleteAPIKey(context.Background(), by, acme.ID, key.ID)).To(MatchError(why))
		}

		Expect(sut.APIKeys(context.Background(), acme.ID)).To(Equal([]apikeys.Key{key}))
	})

	It("takes a change of specs, apis and integrations from an API key of the organization, while it is there", func() {
		sut := forAPIKeys(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		key, foreign := sut.APIKey(acme, "shop", apikeys.Hash{1}), sut.APIKey(bolt, "shop", apikeys.Hash{2})
		change := func(by uuid.UUID, name string) []error {
			_, err := sut.specs.AddSpec(context.Background(), by, newSpec(acme.Organization, name), linkTo(name))
			_, apiErr := sut.AddAPI(context.Background(), by, newAPI(acme, name, "example.com"))
			integration := newIntegration(acme, name)
			return []error{err, apiErr, sut.AddIntegration(context.Background(), by, integration)}
		}

		Expect(change(key.ID, "one")).To(HaveEach(Succeed()))
		Expect(change(foreign.ID, "two")).To(HaveEach(MatchError(accounts.ErrNotFound)))
		Expect(sut.DeleteAPIKey(context.Background(), acme.Admin, acme.ID, key.ID)).To(Succeed())
		Expect(change(key.ID, "two")).To(HaveEach(MatchError(accounts.ErrNotFound)))

		Expect(sut.Found(acme, integrations.Query{})).To(Equal([]string{"one"}))
	})
}

type apiKeysSUT struct {
	integrationsSUT
	keys
}

// keys is a name for the store that hides none of integrationsSUT's.
type keys interface{ apikeys.Store }

func forAPIKeys(store AccountsAndAPIKeys) apiKeysSUT {
	return apiKeysSUT{forIntegrations(store), store}
}

func newAPIKey(of shops, name string) apikeys.Key {
	return apikeys.Key{
		ID: uuid.NewV7(), Organization: of.ID, Name: name, CreatedAt: noon(),
		Policy: apikeys.Policy{ID: uuid.NewV7(), Capabilities: []apikeys.Capability{apikeys.ReadProxies, apikeys.WriteSpecs}},
	}
}

// APIKey stores one the test only needs to be there.
func (s apiKeysSUT) APIKey(of shops, name string, secret apikeys.Hash) apikeys.Key {
	key := newAPIKey(of, name)
	Expect(s.AddAPIKey(context.Background(), of.Admin, key, secret)).WithOffset(1).To(Succeed())
	return key
}
