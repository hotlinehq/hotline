package storetest

import (
	"context"
	"slices"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/specs"
)

// AccountsAndIntegrations is one store of both, and of the specs that apis
// point to.
type AccountsAndIntegrations interface {
	accounts.Store
	specs.Store
	integrations.Store
}

// KeepsAPIs are the tests of what every integrations.Store does with apis.
func KeepsAPIs(empty func() AccountsAndIntegrations) {
	It("gives an organization its apis, in the order of their names, with how many integrations have each", func() {
		sut := forIntegrations(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		Expect(sut.APIs(context.Background(), acme.ID)).To(Equal([]integrations.API{}))
		stripe := sut.API(acme, "stripe", "api.stripe.com", "files.stripe.com")
		adyen := sut.API(acme, "adyen", "checkout.adyen.com")
		sut.API(bolt, "stripe", "api.stripe.com")
		sut.Integration(acme, "Hobby", adyen, stripe)
		sut.Integration(acme, "Bakery", adyen)

		stripe.Integrations, adyen.Integrations = 1, 2
		Expect(sut.APIs(context.Background(), acme.ID)).To(Equal([]integrations.API{adyen, stripe}))
		Expect(sut.Store.API(context.Background(), acme.ID, adyen.ID)).To(Equal(adyen))
		_, err := sut.Store.API(context.Background(), bolt.ID, adyen.ID)
		Expect(err).To(MatchError(integrations.ErrAPINotFound))
	})

	It("takes no api with a name another has, or with a spec of another organization or one that is not ready", func() {
		sut := forIntegrations(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		sut.API(acme, "stripe", "api.stripe.com")
		adyen := sut.API(acme, "adyen", "checkout.adyen.com")
		taken, foreign := newAPI(acme, "stripe", "more.stripe.com"), newAPI(acme, "s3", "s3.amazonaws.com")
		foreign.SpecVersion = bolt.Spec.ID

		waiting := newAPI(acme, "s3", "s3.amazonaws.com")
		waiting.SpecVersion = sut.specs.Start(acme.Organization, accounts.User{ID: acme.Admin}, "s3", "s3").ID

		for _, wrong := range []struct {
			api integrations.API
			why error
		}{{taken, integrations.ErrAPINameTaken}, {foreign, integrations.ErrNoSpec}, {waiting, integrations.ErrNoSpec}} {
			_, err := sut.AddAPI(context.Background(), acme.Admin, wrong.api)
			Expect(err).To(MatchError(wrong.why))
			wrong.api.ID = adyen.ID
			_, err = sut.ChangeAPI(context.Background(), acme.Admin, wrong.api)
			Expect(err).To(MatchError(wrong.why))
		}

		Expect(sut.Store.API(context.Background(), acme.ID, adyen.ID)).To(Equal(adyen))
	})

	It("changes an api, also when it keeps its name", func() {
		sut := forIntegrations(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		api := sut.API(acme, "adyen", "checkout.adyen.com")
		sut.Integration(acme, "Hobby", api)
		api.Integrations = 1

		api.Hosts = []string{"live.adyen.com", "checkout.adyen.com"}
		Expect(sut.ChangeAPI(context.Background(), acme.Admin, api)).To(Equal(api))
		api.Name = "adyen-live"
		Expect(sut.ChangeAPI(context.Background(), acme.Admin, api)).To(Equal(api))

		Expect(sut.APIs(context.Background(), acme.ID)).To(Equal([]integrations.API{api}))
		foreign := api
		foreign.Organization, foreign.SpecVersion = bolt.ID, bolt.Spec.ID
		_, err := sut.ChangeAPI(context.Background(), bolt.Admin, foreign)
		Expect(err).To(MatchError(integrations.ErrAPINotFound))
	})

	It("moves an api to another version of its spec", func() {
		sut := forIntegrations(empty())
		acme := sut.Shops("Acme")
		api := sut.API(acme, "adyen", "checkout.adyen.com")
		next := sut.specs.Ready(acme.Organization, accounts.User{ID: acme.Admin}, "payments", "two")

		api.SpecVersion, api.SpecNumber = next.ID, 2

		Expect(sut.ChangeAPI(context.Background(), acme.Admin, api)).To(Equal(api))
		Expect(sut.Store.API(context.Background(), acme.ID, api.ID)).To(Equal(api))
	})

	It("gives no api a host that an integration has from another api", func() {
		sut := forIntegrations(empty())
		acme := sut.Shops("Acme")
		stripe, adyen, other := sut.API(acme, "stripe", "api.stripe.com"), sut.API(acme, "adyen", "checkout.adyen.com"), sut.API(acme, "other", "example.com")
		sut.Integration(acme, "Hobby", stripe, adyen)

		adyen.Hosts = []string{"checkout.adyen.com", "api.stripe.com"}
		_, err := sut.ChangeAPI(context.Background(), acme.Admin, adyen)
		Expect(err).To(MatchError(integrations.ErrHostUsed))
		adyen.Hosts, adyen.Integrations = []string{"example.com"}, 1

		Expect(sut.ChangeAPI(context.Background(), acme.Admin, adyen)).To(Equal(adyen))
		Expect(sut.Store.API(context.Background(), acme.ID, other.ID)).To(Equal(other))
	})

	It("deletes an api of the organization alone, once no integration has it", func() {
		sut := forIntegrations(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		api := sut.API(acme, "adyen", "checkout.adyen.com")
		hobby := sut.Integration(acme, "Hobby", api)

		Expect(sut.DeleteAPI(context.Background(), bolt.Admin, bolt.ID, api.ID)).To(MatchError(integrations.ErrAPINotFound))
		Expect(sut.DeleteAPI(context.Background(), acme.Admin, acme.ID, api.ID)).To(MatchError(integrations.ErrAPIUsed))
		Expect(sut.DeleteIntegration(context.Background(), acme.Admin, acme.ID, hobby.ID)).To(Succeed())
		Expect(sut.DeleteAPI(context.Background(), acme.Admin, acme.ID, api.ID)).To(Succeed())

		Expect(sut.APIs(context.Background(), acme.ID)).To(BeEmpty())
	})
}

// KeepsIntegrations are the tests of what every integrations.Store does with
// the integrations themselves.
func KeepsIntegrations(empty func() AccountsAndIntegrations) {
	It("gives back an integration to its organization alone", func() {
		sut := forIntegrations(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		hobby := sut.Integration(acme, "Hobby", sut.API(acme, "stripe", "api.stripe.com"), sut.API(acme, "adyen", "checkout.adyen.com"))

		Expect(sut.Store.Integration(context.Background(), acme.ID, hobby.ID)).To(Equal(hobby))
		_, err := sut.Store.Integration(context.Background(), bolt.ID, hobby.ID)
		Expect(err).To(MatchError(integrations.ErrNotFound))
		Expect(sut.Found(bolt, integrations.Query{})).To(BeEmpty())
	})

	It("finds integrations by a part of the name in any case, by the whole ID, and by an api", func() {
		sut := forIntegrations(empty())
		acme := sut.Shops("Acme")
		stripe, adyen := sut.API(acme, "stripe", "api.stripe.com"), sut.API(acme, "adyen", "checkout.adyen.com")
		hobby := sut.Integration(acme, "Local Hobby 100%", stripe, adyen)
		zoo := sut.Integration(acme, "Žirafa", stripe)
		sut.Integration(acme, "bakery", adyen)

		Expect(sut.Found(acme, integrations.Query{})).To(Equal([]string{"Local Hobby 100%", "bakery", "Žirafa"}))
		Expect(sut.Found(acme, integrations.Query{Search: "HOBBY"})).To(Equal([]string{"Local Hobby 100%"}))
		Expect(sut.Found(acme, integrations.Query{Search: "%"})).To(Equal([]string{hobby.Name}))
		Expect(sut.Found(acme, integrations.Query{Search: "žir"})).To(Equal([]string{zoo.Name}))
		Expect(sut.Found(acme, integrations.Query{Search: zoo.ID.String()})).To(Equal([]string{zoo.Name}))
		Expect(sut.Found(acme, integrations.Query{API: &adyen.ID})).To(Equal([]string{hobby.Name, "bakery"}))
		Expect(sut.Found(acme, integrations.Query{API: &adyen.ID, Search: "a", After: "a"})).To(Equal([]string{"bakery"}))
		Expect(sut.Found(acme, integrations.Query{Search: "nobody"})).To(BeEmpty())
	})

	It("gives so many integrations after a name", func() {
		sut := forIntegrations(empty())
		acme := sut.Shops("Acme")
		api := sut.API(acme, "stripe", "api.stripe.com")
		for _, name := range []string{"d", "b", "a", "c"} {
			sut.Integration(acme, name, api)
		}

		Expect(sut.Found(acme, integrations.Query{Limit: 2, After: "a"})).To(Equal([]string{"b", "c"}))
	})

	It("tells which integration has a name already", func() {
		sut := forIntegrations(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		api := sut.API(acme, "stripe", "api.stripe.com")
		hobby, bakery := sut.Integration(acme, "Hobby", api), sut.Integration(acme, "Bakery", api)
		sut.Integration(bolt, "Hobby", sut.API(bolt, "stripe", "api.stripe.com"))
		taken := &integrations.NameTakenError{ID: hobby.ID}

		Expect(sut.AddIntegration(context.Background(), acme.Admin, newIntegration(acme, "Hobby", api))).To(MatchError(taken))
		bakery.Name = "Hobby"
		_, err := sut.ChangeIntegration(context.Background(), acme.Admin, bakery)
		Expect(err).To(MatchError(taken))
	})

	It("takes no integration with an api the organization does not have, or with two of one host", func() {
		sut := forIntegrations(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		live, more := sut.API(acme, "live", "api.stripe.com", "files.stripe.com"), sut.API(acme, "more", "example.com", "api.stripe.com")
		foreign := sut.API(bolt, "adyen", "checkout.adyen.com")
		hobby := sut.Integration(acme, "Hobby", live)

		for why, apis := range map[error][]integrations.API{integrations.ErrNoAPI: {live, foreign}, integrations.ErrSharedHost: {live, more}} {
			wrong := newIntegration(acme, "Bakery", apis...)
			Expect(sut.AddIntegration(context.Background(), acme.Admin, wrong)).To(MatchError(why))
			wrong.ID = hobby.ID
			_, err := sut.ChangeIntegration(context.Background(), acme.Admin, wrong)
			Expect(err).To(MatchError(why))
		}
		Expect(sut.Store.Integration(context.Background(), acme.ID, hobby.ID)).To(Equal(hobby))
		Expect(sut.Found(acme, integrations.Query{})).To(Equal([]string{"Hobby"}))
	})

	It("changes and deletes an integration of the organization alone", func() {
		sut := forIntegrations(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		stripe, adyen := sut.API(acme, "stripe", "api.stripe.com"), sut.API(acme, "adyen", "checkout.adyen.com")
		hobby := sut.Integration(acme, "Hobby", stripe)

		hobby.Tags, hobby.APIs = map[string]string{}, []uuid.UUID{adyen.ID}
		Expect(sut.ChangeIntegration(context.Background(), acme.Admin, hobby)).To(Equal(hobby))
		hobby.Name = "Hobby Inc"
		Expect(sut.ChangeIntegration(context.Background(), acme.Admin, hobby)).To(Equal(hobby))
		Expect(sut.Store.Integration(context.Background(), acme.ID, hobby.ID)).To(Equal(hobby))
		Expect(sut.Store.Integrations(context.Background(), acme.ID, integrations.Query{Search: "hobby inc", Limit: 9})).To(ConsistOf(hobby))

		foreign := hobby
		foreign.Organization = bolt.ID
		_, err := sut.ChangeIntegration(context.Background(), bolt.Admin, foreign)
		Expect(err).To(MatchError(integrations.ErrNotFound))
		Expect(sut.DeleteIntegration(context.Background(), bolt.Admin, bolt.ID, hobby.ID)).To(MatchError(integrations.ErrNotFound))
		Expect(sut.DeleteIntegration(context.Background(), acme.Admin, acme.ID, hobby.ID)).To(Succeed())
		_, err = sut.Store.Integration(context.Background(), acme.ID, hobby.ID)
		Expect(err).To(MatchError(integrations.ErrNotFound))
	})

	It("takes a change of apis and integrations from the organization's own admin alone", func() {
		sut := forIntegrations(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		viewer := sut.User("zoe@acme.example")
		sut.Join(acme.Organization, viewer, accounts.Viewer)
		api := sut.API(acme, "stripe", "api.stripe.com")
		hobby := sut.Integration(acme, "Hobby", api)
		api.Integrations = 1

		for by, why := range map[uuid.UUID]error{viewer.ID: accounts.ErrNotAdmin, bolt.Admin: accounts.ErrNotFound} {
			_, apiChanged := sut.ChangeAPI(context.Background(), by, api)
			_, added := sut.AddAPI(context.Background(), by, newAPI(acme, "more", "example.com"))
			_, changed := sut.ChangeIntegration(context.Background(), by, hobby)
			Expect([]error{
				apiChanged, added, changed,
				sut.DeleteAPI(context.Background(), by, acme.ID, api.ID),
				sut.AddIntegration(context.Background(), by, newIntegration(acme, "More", api)),
				sut.DeleteIntegration(context.Background(), by, acme.ID, hobby.ID),
			}).To(HaveEach(MatchError(why)))
		}

		Expect(sut.APIs(context.Background(), acme.ID)).To(Equal([]integrations.API{api}))
		Expect(sut.Found(acme, integrations.Query{})).To(Equal([]string{"Hobby"}))
	})
}

type integrationsSUT struct {
	storeSUT
	integrations.Store

	specs specsSUT
}

func forIntegrations(store AccountsAndIntegrations) integrationsSUT {
	return integrationsSUT{forStore(store), store, forSpecs(store)}
}

// shops are an organization with an admin and a spec, whose version is ready.
type shops struct {
	accounts.Organization

	Admin uuid.UUID
	Spec  specs.Version
}

func (s integrationsSUT) Shops(name string) shops {
	organization, admin := s.Company(name)
	return shops{organization, admin.ID, s.specs.Ready(organization, admin, "payments", name)}
}

func newAPI(of shops, name string, hosts ...string) integrations.API {
	return integrations.API{
		ID: uuid.NewV7(), Organization: of.ID, Name: name, Hosts: hosts, CreatedAt: noon().Add(time.Microsecond),
		SpecVersion: of.Spec.ID, Spec: of.Spec.Spec, SpecName: of.Spec.SpecName, SpecNumber: of.Spec.Number,
	}
}

// API stores an api the test only needs to be there.
func (s integrationsSUT) API(of shops, name string, hosts ...string) integrations.API {
	api := newAPI(of, name, hosts...)
	Expect(s.AddAPI(context.Background(), of.Admin, api)).WithOffset(1).To(Equal(api))
	return api
}

func newIntegration(of shops, name string, apis ...integrations.API) integrations.Integration {
	ids := []uuid.UUID{}
	for _, api := range apis {
		ids = append(ids, api.ID)
	}
	slices.SortFunc(ids, uuid.UUID.Compare)
	return integrations.Integration{ID: uuid.NewV7(), Organization: of.ID, Name: name, APIs: ids, Tags: map[string]string{"env": "prod"}, CreatedAt: noon()}
}

// Integration stores one the test only needs to be there.
func (s integrationsSUT) Integration(of shops, name string, apis ...integrations.API) integrations.Integration {
	integration := newIntegration(of, name, apis...)
	Expect(s.AddIntegration(context.Background(), of.Admin, integration)).WithOffset(1).To(Succeed())
	return integration
}

// Found are the names of the integrations a query finds, all without a limit.
func (s integrationsSUT) Found(of shops, query integrations.Query) []string {
	if query.Limit == 0 {
		query.Limit = 100
	}
	found, err := s.Integrations(context.Background(), of.ID, query)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	names := []string{}
	for _, integration := range found {
		names = append(names, integration.Name)
	}
	return names
}
