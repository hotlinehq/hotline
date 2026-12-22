package proxies_test

import (
	"context"
	"fmt"
	"strings"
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

	DescribeTable("has a name of 1 to 100 characters on one line",
		func(name string, why error) {
			_, secret, err := forAcme().CreateToken(name, nil)

			if why == nil {
				Expect(err).NotTo(HaveOccurred())
			} else {
				Expect(err).To(MatchError(why))
				Expect(secret).To(BeEmpty())
			}
		},
		Entry("the longest", strings.Repeat("ž", 100), nil),
		Entry("too long", strings.Repeat("ž", 101), proxies.ErrName),
		Entry("spaces alone", "  ", proxies.ErrName),
		Entry("two lines", "prod\nstaging", proxies.ErrName),
		Entry("not UTF-8", "prod\xff", proxies.ErrName),
	)

	DescribeTable("has tags a proxy can be started with",
		func(tags map[string]string, why error) {
			_, _, err := forAcme().CreateToken("prod", tags)

			if why == nil {
				Expect(err).NotTo(HaveOccurred())
			} else {
				Expect(err).To(MatchError(why))
			}
		},
		Entry("the most and the longest", tagsOf(19, strings.Repeat("ž", 100), strings.Repeat("ž", 200)), nil),
		Entry("a value with a =, and one that is empty", map[string]string{"filter": "a=b", "canary": ""}, nil),
		Entry("too many", tagsOf(20, "env", "prod"), proxies.ErrTags),
		Entry("no name", map[string]string{"": "prod"}, proxies.ErrTags),
		Entry("a name with a =", map[string]string{"env=prod": ""}, proxies.ErrTags),
		Entry("a name too long", map[string]string{strings.Repeat("ž", 101): ""}, proxies.ErrTags),
		Entry("a name of two lines", map[string]string{"env\n": ""}, proxies.ErrTags),
		Entry("a value too long", map[string]string{"env": strings.Repeat("ž", 201)}, proxies.ErrTags),
		Entry("a value of two lines", map[string]string{"env": "prod\n"}, proxies.ErrTags),
	)
})

// tagsOf are so many tags, and one more.
func tagsOf(more int, name, value string) map[string]string {
	tags := map[string]string{name: value}
	for i := range more {
		tags[fmt.Sprintf("tag%d", i)] = ""
	}
	return tags
}

// proxiesSUT are the proxies of Acme, whose admin is Eva.
type proxiesSUT struct {
	*proxies.Proxies

	acme, eva uuid.UUID
	now       *time.Time
	store     proxies.Store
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
	return proxiesSUT{proxies.New(store, clock), acme.ID, eva.ID, now, store}
}

func (s proxiesSUT) CreateToken(name string, tags map[string]string) (proxies.Token, string, error) {
	return s.Proxies.CreateToken(context.Background(), s.eva, s.acme, name, tags)
}
