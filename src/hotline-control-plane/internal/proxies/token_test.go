package proxies_test

import (
	"context"
	"fmt"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/proxies"
)

var _ = Describe("A proxy token", func() {
	It("is made with a secret of its own, which nothing gives again", func() {
		sut := forAcme()

		first, firstSecret, err := sut.CreateToken("  prod sidecars ", map[string]string{"env": "prod"})
		Expect(err).NotTo(HaveOccurred())
		second, secondSecret, err := sut.CreateToken("staging", nil)
		Expect(err).NotTo(HaveOccurred())

		Expect(first).To(And(HaveField("Name", "prod sidecars"), HaveField("Tags", map[string]string{"env": "prod"}),
			HaveField("Organization", sut.acme), HaveField("CreatedAt", *sut.now)))
		Expect(firstSecret).To(MatchRegexp(`^hotline_proxy_[\w-]{43}$`))
		Expect(secondSecret).NotTo(Equal(firstSecret))
		tokens, err := sut.Tokens(context.Background(), sut.acme)
		Expect(err).NotTo(HaveOccurred())
		Expect(tokens).To(HaveExactElements(first, HaveField("ID", second.ID)))
		Expect(fmt.Sprintf("%+v", tokens)).NotTo(ContainSubstring("hotline_proxy_"))
	})

	It("ends when an admin deletes it", func() {
		sut := forAcme()
		token, _, err := sut.CreateToken("prod", nil)
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.DeleteToken(context.Background(), sut.eva, sut.acme, token.ID)).To(Succeed())

		Expect(sut.Tokens(context.Background(), sut.acme)).To(BeEmpty())
		Expect(sut.DeleteToken(context.Background(), sut.eva, sut.acme, token.ID)).To(MatchError(proxies.ErrNotFound))
	})

	It("is not made with a name another one has", func() {
		sut := forAcme()
		_, _, err := sut.CreateToken("prod", nil)
		Expect(err).NotTo(HaveOccurred())

		_, _, err = sut.CreateToken("prod ", nil)

		Expect(err).To(MatchError(proxies.ErrNameTaken))
	})

	It("is not made with a name or a tag that is none", func() {
		_, secret, err := forAcme().CreateToken(" ", nil)
		Expect(err).To(MatchError(proxies.ErrName))
		Expect(secret).To(BeEmpty())

		_, secret, err = forAcme().CreateToken("prod", map[string]string{"env=prod": ""})
		Expect(err).To(MatchError(proxies.ErrTags))
		Expect(secret).To(BeEmpty())
	})
})

// proxiesSUT are the proxies of Acme, whose admin is Eva.
type proxiesSUT struct {
	*proxies.Proxies

	acme, eva uuid.UUID
	now       *time.Time
	store     proxies.Store
	configs   *oneConfig
}

// oneConfig is the config for every proxy, or none.
type oneConfig struct {
	// Configs is nil: these tests ask for no integrations.
	proxies.Configs

	config *proxies.Config
	files  map[string][]byte
	broken error
}

func (o *oneConfig) ConfigFor(context.Context, uuid.UUID, map[string]string) (*proxies.Config, error) {
	return o.config, o.broken
}

func (o *oneConfig) SpecFiles(context.Context, uuid.UUID, *proxies.Config) (map[string][]byte, error) {
	return o.files, nil
}

func forAcme() proxiesSUT {
	store, now := inmemory.New(), new(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC))
	clock := func() time.Time { return *now }
	users := accounts.New(store, clock)
	acme, err := users.CreateOrganization(context.Background(), "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	eva, err := users.CreateUser(context.Background(), "eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(users.AddMember(context.Background(), acme.ID, eva.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	configs := &oneConfig{}
	return proxiesSUT{proxies.New(store, configs, clock), acme.ID, eva.ID, now, store, configs}
}

func (s proxiesSUT) CreateToken(name string, tags map[string]string) (proxies.Token, string, error) {
	return s.Proxies.CreateToken(context.Background(), s.eva, s.acme, name, tags)
}
