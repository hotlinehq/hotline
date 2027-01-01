package storetest

import (
	"context"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/proxyconfigs"
	"hotline-control-plane/internal/specs"
)

// AccountsAndProxyConfigs is one store of both, and of the integrations that say
// which apis proxies get.
type AccountsAndProxyConfigs interface {
	AccountsAndIntegrations
	proxyconfigs.Store
}

// KeepsProxyConfigs are the tests of what every proxyconfigs.Store does.
func KeepsProxyConfigs(empty func() AccountsAndProxyConfigs) {
	It("gives an organization its proxy configs in the order of their names, and all versions of each", func() {
		sut := forProxyConfigs(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		Expect(sut.ProxyConfigs(context.Background(), acme.ID)).To(BeEmpty())
		stage := sut.ProxyConfig(acme, "stage", "env", "stage")
		prod := sut.ProxyConfig(acme, "Prod", "env", "prod")
		sut.ProxyConfig(bolt, "stage", "env", "stage")

		next := stage
		next.Version, next.Name, next.Tags, next.SavedAt = 2, "zone", map[string]string{"env": "stage", "note": `"quoted" ž`}, noon().Add(time.Hour)
		next.Settings.Exporters = []map[string]any{{"console": map[string]any{"odd": "a\x00b", "n": 1.5, "none": nil}}}
		Expect(sut.SaveProxyConfig(context.Background(), acme.Admin, next)).To(Succeed())

		Expect(sut.ProxyConfigs(context.Background(), acme.ID)).To(Equal([]proxyconfigs.ProxyConfig{prod, next}))
		Expect(sut.ProxyConfigVersions(context.Background(), acme.ID, stage.ID, 9)).To(Equal([]proxyconfigs.ProxyConfig{next, stage}))
		Expect(sut.ProxyConfigVersions(context.Background(), acme.ID, stage.ID, 1)).To(Equal([]proxyconfigs.ProxyConfig{next}))
		Expect(sut.ProxyConfigVersions(context.Background(), bolt.ID, stage.ID, 9)).To(BeEmpty())
	})

	It("saves no version that does not fit the newest ones", func() {
		sut := forProxyConfigs(empty())
		acme := sut.Shops("Acme")
		first := sut.ProxyConfig(acme, "stage", "env", "stage")

		Expect(sut.SaveProxyConfig(context.Background(), acme.Admin, first)).To(MatchError(proxyconfigs.ErrOldVersion))
		Expect(sut.SaveProxyConfig(context.Background(), acme.Admin, newProxyConfig(acme, "stage", "env", "prod"))).To(MatchError(proxyconfigs.ErrNameTaken))

		Expect(sut.ProxyConfigs(context.Background(), acme.ID)).To(Equal([]proxyconfigs.ProxyConfig{first}))
	})

	It("deletes a proxy config of the organization alone, with all its versions", func() {
		sut := forProxyConfigs(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		stage, prod := sut.ProxyConfig(acme, "stage", "env", "stage"), sut.ProxyConfig(acme, "prod", "env", "prod")

		Expect(sut.DeleteProxyConfig(context.Background(), bolt.Admin, bolt.ID, stage.ID)).To(MatchError(proxyconfigs.ErrNotFound))
		Expect(sut.DeleteProxyConfig(context.Background(), acme.Admin, acme.ID, stage.ID)).To(Succeed())

		Expect(sut.ProxyConfigs(context.Background(), acme.ID)).To(Equal([]proxyconfigs.ProxyConfig{prod}))
		Expect(sut.ProxyConfigVersions(context.Background(), acme.ID, stage.ID, 9)).To(BeEmpty())
	})

	It("keeps the parts of an organization, by kind and in the order of their names", func() {
		sut := forProxyConfigs(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		grafana, tempo := sut.Part(acme, otherKind, "Grafana"), sut.Part(acme, otherKind, "Alloy")
		shown := sut.Part(acme, proxyconfigs.Certificate, "Grafana")
		sut.Part(bolt, otherKind, "Grafana")

		changed := grafana
		changed.Name, changed.Version, changed.Settings = "Grafana EU", 2, map[string]any{"endpoint": "https://eu.grafana.example", "odd": "a\x00b ž"}
		Expect(sut.SavePart(context.Background(), acme.Admin, changed, nil)).To(Succeed())

		Expect(sut.Parts(context.Background(), acme.ID)).To(Equal([]proxyconfigs.Part{shown, tempo, changed}))
	})

	It("saves no version of a part that does not fit the others", func() {
		sut := forProxyConfigs(empty())
		acme := sut.Shops("Acme")
		grafana := sut.Part(acme, otherKind, "Grafana")

		Expect(sut.SavePart(context.Background(), acme.Admin, grafana, nil)).To(MatchError(proxyconfigs.ErrPartOldVersion))
		Expect(sut.SavePart(context.Background(), acme.Admin, newPart(acme, otherKind, "Grafana"), nil)).To(MatchError(proxyconfigs.ErrPartNameTaken))
		other := grafana
		other.Kind, other.Version = proxyconfigs.Certificate, 2
		Expect(sut.SavePart(context.Background(), acme.Admin, other, nil)).To(MatchError(proxyconfigs.ErrPartNotFound))

		Expect(sut.Parts(context.Background(), acme.ID)).To(Equal([]proxyconfigs.Part{grafana}))
	})

	It("saves a change of a part with new versions of the configs that use it, or none of them", func() {
		sut := forProxyConfigs(empty())
		acme := sut.Shops("Acme")
		grafana := sut.Part(acme, proxyconfigs.Certificate, "Grafana")
		stage := newProxyConfig(acme, "stage", "env", "stage")
		stage.Settings.Certificates = []proxyconfigs.Part{grafana}
		Expect(sut.SaveProxyConfig(context.Background(), acme.Admin, stage)).To(Succeed())

		changed := grafana
		changed.Version, changed.Settings = 2, map[string]any{"endpoint": "https://eu.grafana.example"}
		next := stage
		next.Version, next.Settings.Certificates = 2, []proxyconfigs.Part{changed}
		old := next
		old.Version = 1
		Expect(sut.SavePart(context.Background(), acme.Admin, changed, []proxyconfigs.ProxyConfig{old})).To(MatchError(proxyconfigs.ErrOldVersion))
		Expect(sut.Parts(context.Background(), acme.ID)).To(Equal([]proxyconfigs.Part{grafana}))

		Expect(sut.SavePart(context.Background(), acme.Admin, changed, nil)).To(MatchError(proxyconfigs.ErrPartChanged), "a config that uses it started to in the meantime")
		Expect(sut.SavePart(context.Background(), acme.Admin, changed, []proxyconfigs.ProxyConfig{next})).To(Succeed())

		Expect(sut.ProxyConfigs(context.Background(), acme.ID)).To(Equal([]proxyconfigs.ProxyConfig{next}))
		Expect(sut.SaveProxyConfig(context.Background(), acme.Admin, withVersion(stage, 3))).To(MatchError(proxyconfigs.ErrPartChanged), "a copy of the older version")
	})

	It("deletes a part that no newest version of a config uses", func() {
		sut := forProxyConfigs(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		grafana, shown := sut.Part(acme, otherKind, "Grafana"), sut.Part(acme, proxyconfigs.Certificate, "Shown")
		stage := newProxyConfig(acme, "stage", "env", "stage")
		stage.Settings.Certificates = []proxyconfigs.Part{shown}
		Expect(sut.SaveProxyConfig(context.Background(), acme.Admin, stage)).To(Succeed())

		Expect(sut.DeletePart(context.Background(), acme.Admin, acme.ID, proxyconfigs.Certificate, shown.ID)).To(MatchError(proxyconfigs.ErrPartInUse))
		Expect(sut.DeletePart(context.Background(), bolt.Admin, bolt.ID, otherKind, grafana.ID)).To(MatchError(proxyconfigs.ErrPartNotFound))
		Expect(sut.DeletePart(context.Background(), acme.Admin, acme.ID, proxyconfigs.Certificate, grafana.ID)).To(MatchError(proxyconfigs.ErrPartNotFound), "of another kind")
		Expect(sut.DeletePart(context.Background(), acme.Admin, acme.ID, otherKind, grafana.ID)).To(Succeed())

		Expect(sut.SaveProxyConfig(context.Background(), acme.Admin, withVersion(stage, 2, func(s *proxyconfigs.Settings) { s.Certificates = nil }))).To(Succeed())
		Expect(sut.DeletePart(context.Background(), acme.Admin, acme.ID, proxyconfigs.Certificate, shown.ID)).To(Succeed(), "an older version of a config may use it")
		Expect(sut.Parts(context.Background(), acme.ID)).To(BeEmpty())
	})

	It("tells which integrations of an organization a proxy with some tags knows, and the names of their apis", func() {
		sut := forProxyConfigs(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		stripe, adyen := sut.API(acme, "stripe", "api.stripe.com"), sut.API(acme, "adyen", "checkout.adyen.com")
		hobby, bakery := sut.Integration(acme, "Hobby", stripe, adyen), sut.Integration(acme, "Bakery", adyen)
		foreign := sut.Integration(bolt, "Hobby", sut.API(bolt, "stripe", "api.stripe.com"))
		bakery.Tags = map[string]string{}
		Expect(sut.ChangeIntegration(context.Background(), acme.Admin, bakery)).To(Equal(bakery))
		ids := []uuid.UUID{hobby.ID, bakery.ID, foreign.ID, uuid.NewV7()}

		Expect(sut.KnownIntegrations(context.Background(), acme.ID, map[string]string{"env": "prod", "more": "yes"}, ids)).
			To(Equal(map[uuid.UUID][]string{hobby.ID: {"adyen", "stripe"}, bakery.ID: {"adyen"}}))
		Expect(sut.KnownIntegrations(context.Background(), acme.ID, map[string]string{"env": "stage"}, ids)).
			To(Equal(map[uuid.UUID][]string{bakery.ID: {"adyen"}}))
		Expect(sut.KnownIntegrations(context.Background(), acme.ID, nil, ids[:1])).To(BeEmpty())
	})

	It("tells which integrations of an organization changed or were deleted after a revision", func() {
		sut := forProxyConfigs(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		api := sut.API(acme, "adyen", "checkout.adyen.com")
		hobby, bakery, zoo := sut.Integration(acme, "Hobby", api), sut.Integration(acme, "Bakery", api), sut.Integration(acme, "Zoo", api)
		foreign := sut.Integration(bolt, "Hobby", sut.API(bolt, "adyen", "checkout.adyen.com"))
		before := sut.Changes(acme, 0)
		Expect(before.IDs).To(BeEmpty())

		for _, name := range []string{"One", "Two"} {
			hobby.Name = name
			Expect(sut.ChangeIntegration(context.Background(), acme.Admin, hobby)).To(Equal(hobby))
		}
		Expect(sut.DeleteIntegration(context.Background(), acme.Admin, acme.ID, bakery.ID)).To(Succeed())
		Expect(sut.DeleteIntegration(context.Background(), bolt.Admin, bolt.ID, foreign.ID)).To(Succeed())
		Expect(sut.DeleteIntegration(context.Background(), acme.Admin, acme.ID, bakery.ID)).To(MatchError(integrations.ErrNotFound))

		after := sut.Changes(acme, before.Now)
		Expect(after.IDs).To(ConsistOf(hobby.ID, bakery.ID))
		Expect(after.All).To(BeFalse())
		Expect(after.Now).To(BeNumerically(">", before.Now))
		sut.Integration(acme, "More", api)
		Expect(sut.Changes(acme, after.Now).IDs).To(BeEmpty())
		Expect(sut.DeleteIntegration(context.Background(), acme.Admin, acme.ID, zoo.ID)).To(Succeed())
		Expect(sut.Changes(acme, after.Now).IDs).To(Equal([]uuid.UUID{zoo.ID}))
	})

	It("tells that any integration may have changed when an api got another name, and not when it kept it", func() {
		sut := forProxyConfigs(empty())
		acme := sut.Shops("Acme")
		api := sut.API(acme, "adyen", "checkout.adyen.com")

		api.Hosts = []string{"live.adyen.com"}
		Expect(sut.ChangeAPI(context.Background(), acme.Admin, api)).To(Equal(api))
		kept := sut.Changes(acme, 0)
		api.Name = "adyen-live"
		Expect(sut.ChangeAPI(context.Background(), acme.Admin, api)).To(Equal(api))

		Expect(kept.All).To(BeFalse())
		Expect(sut.Changes(acme, kept.Now)).To(And(HaveField("All", true), HaveField("IDs", BeEmpty())))
	})

	It("takes a change of proxy configs from the organization's own admin alone", func() {
		sut := forProxyConfigs(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		viewer := sut.User("zoe@acme.example")
		sut.Join(acme.Organization, viewer, accounts.Viewer)
		stage := sut.ProxyConfig(acme, "stage", "env", "stage")
		grafana := sut.Part(acme, otherKind, "Grafana")

		for by, why := range map[uuid.UUID]error{viewer.ID: accounts.ErrNotAdmin, bolt.Admin: accounts.ErrNotFound} {
			Expect(sut.SaveProxyConfig(context.Background(), by, newProxyConfig(acme, "more", "env", "more"))).To(MatchError(why))
			Expect(sut.DeleteProxyConfig(context.Background(), by, acme.ID, stage.ID)).To(MatchError(why))
			Expect(sut.SavePart(context.Background(), by, newPart(acme, otherKind, "more"), nil)).To(MatchError(why))
			Expect(sut.DeletePart(context.Background(), by, acme.ID, otherKind, grafana.ID)).To(MatchError(why))
		}

		Expect(sut.ProxyConfigs(context.Background(), acme.ID)).To(Equal([]proxyconfigs.ProxyConfig{stage}))
		Expect(sut.Parts(context.Background(), acme.ID)).To(Equal([]proxyconfigs.Part{grafana}))
	})

	It("gives an organization another revision with each change of what its proxies get", func() {
		sut := forProxyConfigs(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		others, err := sut.Revision(context.Background(), bolt.ID)
		Expect(err).NotTo(HaveOccurred())
		revisions := map[int64]bool{sut.RevisionOf(acme): true}
		after := func() { revisions[sut.RevisionOf(acme)] = true }

		stage := sut.ProxyConfig(acme, "stage", "env", "stage")
		after()
		api := sut.API(acme, "stripe", "api.stripe.com")
		after()
		hobby := sut.Integration(acme, "Hobby", api)
		after()
		_, err = sut.ChangeIntegration(context.Background(), acme.Admin, hobby)
		Expect(err).NotTo(HaveOccurred())
		after()
		_, err = sut.ChangeAPI(context.Background(), acme.Admin, api)
		Expect(err).NotTo(HaveOccurred())
		after()
		Expect(sut.DeleteIntegration(context.Background(), acme.Admin, acme.ID, hobby.ID)).To(Succeed())
		after()
		Expect(sut.DeleteProxyConfig(context.Background(), acme.Admin, acme.ID, stage.ID)).To(Succeed())
		after()

		Expect(revisions).To(HaveLen(8))
		Expect(sut.Revision(context.Background(), bolt.ID)).To(Equal(others))
	})

	It("gives the apis that integrations have, with each set of their tags once", func() {
		sut := forProxyConfigs(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		stripe, adyen := sut.API(acme, "stripe", "api.stripe.com"), sut.API(acme, "adyen", "a.adyen.com", "b.adyen.com")
		sut.API(acme, "unused", "example.com")
		sut.Integration(acme, "one", stripe, adyen)
		sut.Integration(acme, "two", stripe)
		stage := newIntegration(acme, "three", stripe)
		stage.Tags = map[string]string{}
		Expect(sut.AddIntegration(context.Background(), acme.Admin, stage)).To(Succeed())
		sut.Integration(bolt, "one", sut.API(bolt, "other", "bolt.example"))

		used, err := sut.UsedAPIs(context.Background(), acme.ID)

		Expect(err).NotTo(HaveOccurred())
		Expect(used).To(HaveLen(2))
		prod := map[string]string{"env": "prod"}
		Expect(used[0]).To(Equal(proxyconfigs.UsedAPI{Name: "adyen", Hosts: []string{"a.adyen.com", "b.adyen.com"}, SpecVersion: acme.Spec.ID, SpecSize: 4, Tags: []map[string]string{prod}}))
		Expect(used[1]).To(And(HaveField("Name", "stripe"), HaveField("Tags", ConsistOf(prod, map[string]string{}))))
	})

	It("gives the file of a spec as a proxy reads it: the converted one, if there is one", func() {
		sut := forProxyConfigs(empty())
		acme, bolt := sut.Shops("Acme"), sut.Shops("Bolt")
		admin := accounts.User{ID: acme.Admin}
		upload := sut.specs.Check(acme.Organization, admin, sut.specs.Uploaded(acme.Organization, admin, "old", "swagger").SpecName)
		Expect(sut.specs.EndSpecCheck(context.Background(), upload.ID, noon(), specs.Result{Converted: []byte("the 3.2")})).To(Succeed())
		_, err := sut.AddAPI(context.Background(), acme.Admin, integrationsAPI(acme, upload))
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.ReadySpecFile(context.Background(), acme.ID, acme.Spec.ID)).To(Equal([]byte("Acme")))
		Expect(sut.ReadySpecFile(context.Background(), acme.ID, upload.ID)).To(Equal([]byte("the 3.2")))
		_, err = sut.ReadySpecFile(context.Background(), bolt.ID, acme.Spec.ID)
		Expect(err).To(MatchError(specs.ErrNotFound))
	})
}

func integrationsAPI(of shops, version specs.Version) integrations.API {
	of.Spec = version
	return newAPI(of, version.SpecName, "old.example")
}

type proxyConfigsSUT struct {
	integrationsSUT
	proxyConfigs
}

// proxyConfigs is a name for the store that hides none of integrationsSUT's.
type proxyConfigs interface{ proxyconfigs.Store }

func forProxyConfigs(store AccountsAndProxyConfigs) proxyConfigsSUT {
	return proxyConfigsSUT{forIntegrations(store), store}
}

func newProxyConfig(of shops, name, tag, value string) proxyconfigs.ProxyConfig {
	return proxyconfigs.ProxyConfig{
		ID: uuid.NewV7(), Organization: of.ID, Name: name, Tags: map[string]string{tag: value}, Version: 1, SavedAt: noon(),
		Settings: proxyconfigs.Settings{
			Listeners: map[string]any{"apps": map[string]any{"address": "tcp://:8080"}},
			Exporters: []map[string]any{{"console": map[string]any{}}},
		},
	}
}

// changes are the integrations that changed after a revision, and the revision now.
type changes struct {
	IDs []uuid.UUID
	All bool
	Now int64
}

func (s proxyConfigsSUT) Changes(of shops, after int64) changes {
	ids, all, now, err := s.ChangedIntegrations(context.Background(), of.ID, after)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return changes{ids, all, now}
}

// ProxyConfig stores one the test only needs to be there.
func (s proxyConfigsSUT) ProxyConfig(of shops, name, tag, value string) proxyconfigs.ProxyConfig {
	config := newProxyConfig(of, name, tag, value)
	Expect(s.SaveProxyConfig(context.Background(), of.Admin, config)).WithOffset(1).To(Succeed())
	return config
}

func (s proxyConfigsSUT) RevisionOf(organization shops) int64 {
	revision, err := s.Revision(context.Background(), organization.ID)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return revision
}

func newPart(of shops, kind proxyconfigs.Kind, name string) proxyconfigs.Part {
	return proxyconfigs.Part{
		ID: uuid.NewV7(), Organization: of.ID, Kind: kind, Name: name, Version: 1, ChangedAt: noon(),
		Settings: map[string]any{"endpoint": "https://collector.example", "n": 1.5},
	}
}

// otherKind is a kind of part besides certificates, so that the tests show
// a store keeps the kinds apart, as it would for one more.
const otherKind proxyconfigs.Kind = "other"

// Part stores one the test only needs to be there.
func (s proxyConfigsSUT) Part(of shops, kind proxyconfigs.Kind, name string) proxyconfigs.Part {
	part := newPart(of, kind, name)
	Expect(s.SavePart(context.Background(), of.Admin, part, nil)).WithOffset(1).To(Succeed())
	return part
}

// withVersion is another version of a config, with its settings changed.
func withVersion(config proxyconfigs.ProxyConfig, version int, changes ...func(*proxyconfigs.Settings)) proxyconfigs.ProxyConfig {
	config.Version = version
	for _, change := range changes {
		change(&config.Settings)
	}
	return config
}
