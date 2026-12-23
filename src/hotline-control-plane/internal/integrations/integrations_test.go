package integrations_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/specs"
)

var _ = Describe("An api of a vendor", func() {
	It("has its hosts in small letters, each once", func() {
		sut := forShops()

		api, err := sut.AddAPI("adyen", " Checkout.Adyen.com", "pal.adyen.com", "checkout.adyen.com")

		Expect(err).NotTo(HaveOccurred())
		Expect(api).To(Equal(integrations.API{
			ID: api.ID, Organization: sut.acme, Name: "adyen", Hosts: []string{"checkout.adyen.com", "pal.adyen.com"}, SpecVersion: sut.spec.ID, Spec: sut.spec.Spec, SpecName: "payments", SpecNumber: 1, CreatedAt: noon(),
		}))
		Expect(sut.APIs(context.Background(), sut.acme)).To(Equal([]integrations.API{api}))
		Expect(sut.API(context.Background(), sut.acme, api.ID)).To(Equal(api))
	})

	DescribeTable("has hosts of the DNS alone",
		func(isOne bool, hosts ...string) {
			sut := forShops()
			_, added := sut.AddAPI("adyen", hosts...)
			_, changed := sut.ChangeAPI(context.Background(), sut.eva, sut.acme, sut.HasAPI("stripe", "api.stripe.com"), "adyen-new", hosts, sut.spec.ID)
			if isOne {
				Expect([]error{added, changed}).To(HaveEach(Succeed()))
			} else {
				Expect([]error{added, changed}).To(HaveEach(MatchError(integrations.ErrHosts)))
			}
		},
		Entry("one of this network", true, "payments_v2"),
		Entry("the longest", true, strings.Repeat("a.", 126)+"a", strings.Repeat("a", 63)),
		Entry("the most", append([]any{true}, hosts(100)...)...),
		Entry("too many", append([]any{false}, hosts(101)...)...),
		Entry("none", false),
		Entry("too long", false, strings.Repeat("a.", 126)+"aa"),
		Entry("a part too long", false, strings.Repeat("a", 64)),
		Entry("empty", false, "api.stripe.com", " "),
		Entry("an address of a page", false, "https://api.stripe.com"),
		Entry("with a port", false, "api.stripe.com:443"),
		Entry("with a star, which no proxy knows", false, "*.stripe.com"),
		Entry("with an empty part", false, "api..com"),
		Entry("in other letters", false, "žluť.cz"),
	)

	It("changes, and is deleted once no integration has it", func() {
		sut := forShops()
		id := sut.HasAPI("adyen", "checkout.adyen.com")
		shop := sut.HasIntegration("Local Hobby", id)

		changed, err := sut.ChangeAPI(context.Background(), sut.eva, sut.acme, id, "adyen-live", []string{"live.adyen.com"}, sut.spec.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(And(HaveField("Name", "adyen-live"), HaveField("Hosts", []string{"live.adyen.com"}), HaveField("Integrations", 1)))
		Expect(sut.DeleteAPI(context.Background(), sut.eva, sut.acme, id)).To(MatchError(integrations.ErrAPIUsed))
		Expect(sut.Delete(context.Background(), sut.eva, sut.acme, shop.ID)).To(Succeed())
		Expect(sut.DeleteAPI(context.Background(), sut.eva, sut.acme, id)).To(Succeed())

		Expect(sut.APIs(context.Background(), sut.acme)).To(BeEmpty())
	})

	It("is not made when the store refuses it", func() {
		sut := forShops()
		sut.HasAPI("adyen", "checkout.adyen.com")

		api, err := sut.AddAPI("adyen", "pal.adyen.com")

		Expect(err).To(MatchError(integrations.ErrAPINameTaken))
		Expect(api).To(BeZero())
	})
})

var _ = Describe("An integration", func() {
	It("gets an ID that sorts by time, and has each api once", func() {
		sut := forShops()
		adyen, stripe := sut.HasAPI("adyen", "checkout.adyen.com"), sut.HasAPI("stripe", "api.stripe.com")

		made, err := sut.Register(context.Background(), sut.eva, sut.acme, " Local Hobby ", []uuid.UUID{stripe, adyen, stripe}, nil)

		Expect(err).NotTo(HaveOccurred())
		Expect(made.ID.String()[14]).To(BeEquivalentTo('7'))
		apis := []uuid.UUID{adyen, stripe}
		slices.SortFunc(apis, uuid.UUID.Compare)
		Expect(made).To(Equal(integrations.Integration{
			ID: made.ID, Organization: sut.acme, Name: "Local Hobby", APIs: apis, Tags: map[string]string{}, CreatedAt: noon(),
		}))
		Expect(sut.Integrations.Integration(context.Background(), sut.acme, made.ID)).To(Equal(made))
	})

	It("tells who registers it again the ID it has", func() {
		sut := forShops()
		adyen := sut.HasAPI("adyen", "checkout.adyen.com")
		first := sut.HasIntegration("Local Hobby", adyen)

		again, err := sut.Register(context.Background(), sut.eva, sut.acme, "Local Hobby", []uuid.UUID{adyen}, nil)

		Expect(err).To(MatchError(&integrations.NameTakenError{ID: first.ID}))
		Expect(err).To(MatchError(ContainSubstring("has this name")))
		Expect(again).To(BeZero())
	})

	It("is not made or changed without a name, with tags that are none or without apis", func() {
		sut := forShops()
		adyen := sut.HasAPI("adyen", "checkout.adyen.com")
		shop := sut.HasIntegration("Local Hobby", adyen)
		one, tooMany := []uuid.UUID{adyen}, make([]uuid.UUID, 101)
		for _, wrong := range []struct {
			name string
			apis []uuid.UUID
			tags map[string]string
			why  error
		}{
			{" ", one, nil, integrations.ErrName},
			{"Bakery", one, map[string]string{"a=b": ""}, integrations.ErrTags},
			{"Bakery", nil, nil, integrations.ErrNoAPI},
			{"Bakery", tooMany, nil, integrations.ErrNoAPI},
		} {
			_, made := sut.Register(context.Background(), sut.eva, sut.acme, wrong.name, wrong.apis, wrong.tags)
			_, changed := sut.Change(context.Background(), sut.eva, sut.acme, shop.ID, wrong.name, wrong.apis, wrong.tags)
			Expect([]error{made, changed}).To(HaveEach(MatchError(wrong.why)))
		}
		names, _ := sut.Names(integrations.Query{Limit: 10})
		Expect(names).To(Equal([]string{"Local Hobby"}))
	})

	It("changes its name, apis and tags, and keeps its ID", func() {
		sut := forShops()
		adyen, stripe := sut.HasAPI("adyen", "checkout.adyen.com"), sut.HasAPI("stripe", "api.stripe.com")
		shop := sut.HasIntegration("Local Hobby", adyen)

		changed, err := sut.Change(context.Background(), sut.eva, sut.acme, shop.ID, "Local Hobby Inc", []uuid.UUID{stripe}, map[string]string{"env": "prod"})

		Expect(err).NotTo(HaveOccurred())
		shop.Name, shop.APIs, shop.Tags = "Local Hobby Inc", []uuid.UUID{stripe}, map[string]string{"env": "prod"}
		Expect(changed).To(Equal(shop))
	})

	It("is listed page by page", func() {
		sut := forShops()
		adyen := sut.HasAPI("adyen", "checkout.adyen.com")
		for _, name := range []string{"c", "a", "b"} {
			sut.HasIntegration(name, adyen)
		}

		names, more := sut.Names(integrations.Query{Limit: 2})
		Expect(names).To(Equal([]string{"a", "b"}))
		Expect(more).To(BeTrue())
		names, more = sut.Names(integrations.Query{Limit: 2, After: "b"})
		Expect(names).To(Equal([]string{"c"}))
		Expect(more).To(BeFalse())
	})

	It("is not found by letters no name has", func() {
		sut := forShops()
		sut.HasIntegration("a", sut.HasAPI("adyen", "checkout.adyen.com"))

		for _, query := range []integrations.Query{{Search: "\x00", Limit: 9}, {After: "\xff", Limit: 9}} {
			names, more := sut.Names(query)
			Expect(names).To(BeEmpty())
			Expect(more).To(BeFalse())
		}
	})
})

// hosts are so many, for a line of a table.
func hosts(many int) []any {
	names := make([]any, many)
	for i := range names {
		names[i] = fmt.Sprintf("api%d.example.com", i)
	}
	return names
}

func noon() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) }

// shopsSUT are the integrations of Acme, whose admin is Eva and who has one
// spec, whose version is ready.
type shopsSUT struct {
	*integrations.Integrations

	acme, eva uuid.UUID
	spec      specs.Version
}

func forShops() shopsSUT {
	ctx, store := context.Background(), inmemory.New()
	users := accounts.New(store, noon)
	acme, err := users.CreateOrganization(ctx, "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	eva, err := users.CreateUser(ctx, "eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(users.AddMember(ctx, acme.ID, eva.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	spec := specs.Version{ID: uuid.NewV7(), Spec: uuid.NewV7(), Organization: acme.ID, SpecName: "payments", Number: 1, State: specs.Ready}
	_, err = store.AddSpec(ctx, eva.ID, spec, specs.Source{})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return shopsSUT{integrations.New(store, noon), acme.ID, eva.ID, spec}
}

func (s shopsSUT) AddAPI(name string, hosts ...string) (integrations.API, error) {
	return s.Integrations.AddAPI(context.Background(), s.eva, s.acme, name, hosts, s.spec.ID)
}

// HasAPI adds an api the test only needs to be there, and gives its ID.
func (s shopsSUT) HasAPI(name string, hosts ...string) uuid.UUID {
	api, err := s.AddAPI(name, hosts...)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return api.ID
}

// HasIntegration registers one the test only needs to be there.
func (s shopsSUT) HasIntegration(name string, apis ...uuid.UUID) integrations.Integration {
	integration, err := s.Register(context.Background(), s.eva, s.acme, name, apis, nil)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return integration
}

// Names are those of a page, and whether there are more after it.
func (s shopsSUT) Names(query integrations.Query) ([]string, bool) {
	page, more, err := s.List(context.Background(), s.acme, query)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	names := []string{}
	for _, integration := range page {
		names = append(names, integration.Name)
	}
	return names, more
}
