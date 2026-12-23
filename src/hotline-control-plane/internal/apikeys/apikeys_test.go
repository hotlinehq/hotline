package apikeys_test

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/inmemory"
)

var _ = Describe("API keys", func() {
	It("let a program in with a secret that is given once", func() {
		sut := forAcme()

		key, secret, err := sut.Make(" Shop platform ", nil, apikeys.WriteIntegrations, apikeys.ReadProxies, apikeys.WriteIntegrations)

		Expect(err).NotTo(HaveOccurred())
		Expect(key.Name).To(Equal("Shop platform"))
		Expect(key.Organization).To(Equal(sut.acme))
		Expect(key.Policy.Capabilities).To(Equal([]apikeys.Capability{apikeys.WriteIntegrations, apikeys.ReadProxies}))
		Expect(secret).To(MatchRegexp(`^hotline_api_[A-Za-z0-9_-]{43}$`))
		Expect(sut.List(context.Background(), sut.acme)).To(Equal([]apikeys.Key{key}))
		_, another, _ := sut.Make("Another", nil, apikeys.ReadProxies)
		Expect(another).NotTo(Equal(secret))

		used, err := sut.Use(context.Background(), secret)
		Expect(err).NotTo(HaveOccurred())
		Expect(used.ID).To(Equal(key.ID))
	})

	It("have the capabilities they were made with, and none besides", func() {
		sut := forAcme()
		key, _, _ := sut.Make("Shop platform", nil, apikeys.WriteIntegrations)

		Expect(key.Can(apikeys.WriteIntegrations)).To(BeTrue())
		Expect(key.Can(apikeys.ReadIntegrations)).To(BeFalse())
		Expect(key.Can(apikeys.DeleteIntegrations)).To(BeFalse())
	})

	DescribeTable("are not made",
		func(name string, end *time.Time, why error, capabilities ...apikeys.Capability) {
			sut := forAcme()

			_, secret, err := sut.Make(name, end, capabilities...)

			Expect(err).To(MatchError(why))
			Expect(secret).To(BeEmpty())
			Expect(sut.List(context.Background(), sut.acme)).To(BeEmpty())
		},
		Entry("without a name", " ", nil, apikeys.ErrName, apikeys.ReadProxies),
		Entry("with a name of 101 characters", strings.Repeat("a", 101), nil, apikeys.ErrName, apikeys.ReadProxies),
		Entry("without a capability", "Shop", nil, apikeys.ErrCapabilities),
		Entry("with a capability there is not", "Shop", nil, apikeys.ErrCapabilities, apikeys.ReadProxies, apikeys.Capability("users:write")),
		Entry("with an end in the year 1, which is Go's zero time", "Shop", new(time.Time{}), apikeys.ErrEnd, apikeys.ReadProxies),
		Entry("with an end that is now", "Shop", new(noon()), apikeys.ErrEnd, apikeys.ReadProxies),
	)

	It("are not made twice with one name", func() {
		sut := forAcme()
		sut.Has("Shop")

		_, secret, err := sut.Make("Shop", nil, apikeys.ReadProxies)

		Expect(err).To(MatchError(apikeys.ErrNameTaken))
		Expect(secret).To(BeEmpty())
	})

	It("stop to work at their end, and are listed until they are deleted", func() {
		sut := forAcme()
		_, secret, _ := sut.Make("Shop", new(noon().Add(time.Hour)), apikeys.ReadProxies)

		sut.After(time.Hour - time.Second)
		_, err := sut.Use(context.Background(), secret)
		Expect(err).NotTo(HaveOccurred())
		sut.After(time.Second)
		_, err = sut.Use(context.Background(), secret)
		Expect(err).To(MatchError(apikeys.ErrRefused))

		Expect(sut.List(context.Background(), sut.acme)).To(HaveLen(1))
	})

	It("stop to work when they are deleted", func() {
		sut := forAcme()
		secret := sut.Has("Shop")

		sut.DeleteAll()

		_, err := sut.Use(context.Background(), secret)
		Expect(err).To(MatchError(apikeys.ErrRefused))
	})

	DescribeTable("are refused when wrong",
		func(secret string) {
			sut := forAcme()
			sut.Has("Shop")

			_, err := sut.Use(context.Background(), secret)

			Expect(err).To(MatchError(apikeys.ErrRefused))
		},
		Entry("with none", ""),
		Entry("with a proxy token", "hotline_proxy_abc"),
		Entry("with one that was never made", "hotline_api_abc"),
	)

	It("remember when they were used last, to within a minute", func() {
		sut := forAcme()
		secret := sut.Has("Shop")
		Expect(sut.LastUsed()).To(BeZero())

		sut.HasUsed(secret)
		sut.After(59 * time.Second)
		sut.HasUsed(secret)
		Expect(sut.LastUsed()).To(Equal(noon()))
		sut.After(time.Second)
		sut.HasUsed(secret)

		Expect(sut.LastUsed()).To(Equal(noon().Add(time.Minute)))
	})

	It("tell when the store fails, not that the secret is wrong", func() {
		sut := forAcme()
		secret := sut.Has("Shop")

		sut.store.lookUp = errDown
		_, err := sut.Use(context.Background(), secret)

		Expect(err).To(MatchError(errDown))
	})
})

func noon() time.Time { return time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC) }

var errDown = errors.New("the store is down")

// frailStore fails to look a secret up, once it is told to.
type frailStore struct {
	*inmemory.Store

	lookUp error
}

func (s *frailStore) APIKeyBySecret(ctx context.Context, secret apikeys.Hash) (apikeys.Key, error) {
	if s.lookUp != nil {
		return apikeys.Key{}, s.lookUp
	}
	return s.Store.APIKeyBySecret(ctx, secret)
}

// keysSUT is the API keys of Acme, whose admin is Eva.
type keysSUT struct {
	*apikeys.Keys

	store     *frailStore
	acme, eva uuid.UUID
	now       *time.Time
}

func forAcme() keysSUT {
	ctx, store, now := context.Background(), &frailStore{Store: inmemory.New()}, noon()
	users := accounts.New(store, func() time.Time { return now })
	eva, err := users.CreateServerAdmin(ctx, "eva@acme.example", "correct horse battery")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	acme, err := users.CreateOrganization(ctx, "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(users.AddMember(ctx, acme.ID, eva.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	return keysSUT{apikeys.New(store, func() time.Time { return now }), store, acme.ID, eva.ID, &now}
}

func (s keysSUT) After(time time.Duration) { *s.now = s.now.Add(time) }

func (s keysSUT) Make(name string, end *time.Time, capabilities ...apikeys.Capability) (apikeys.Key, string, error) {
	return s.Create(context.Background(), s.eva, s.acme, name, capabilities, end)
}

// Has makes a key the test only needs to be there, and gives its secret.
func (s keysSUT) Has(name string) string {
	_, secret, err := s.Make(name, nil, apikeys.ReadProxies)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return secret
}

func (s keysSUT) HasUsed(secret string) {
	_, err := s.Use(context.Background(), secret)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

func (s keysSUT) DeleteAll() {
	for _, key := range s.all() {
		Expect(s.Delete(context.Background(), s.eva, s.acme, key.ID)).WithOffset(1).To(Succeed())
	}
}

// LastUsed is when the only key was used.
func (s keysSUT) LastUsed() time.Time {
	keys := s.all()
	Expect(keys).WithOffset(1).To(HaveLen(1))
	return keys[0].LastUsedAt
}

func (s keysSUT) all() []apikeys.Key {
	keys, err := s.List(context.Background(), s.acme)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	return keys
}
