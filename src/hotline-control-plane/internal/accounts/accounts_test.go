package accounts_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/storetest"
)

var _ = Describe("Accounts", func() {
	It("gives ids that sort by when they were made, which are UUIDs of version 7", func() {
		sut := forAccounts()

		ids := []uuid.UUID{sut.Organization("Acme").ID, sut.Person("eva@acme.example").ID, sut.Organization("Bolt").ID, sut.Person("jan@bolt.example").ID}

		Expect(slices.IsSortedFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })).To(BeTrue())
		for _, id := range ids {
			Expect(id[6]>>4).To(Equal(byte(7)), id.String())
		}
	})

	Context("organizations", func() {
		It("get an id, their name without spaces around it, and the time they were made", func() {
			sut := forAccounts()

			acme, err := sut.CreateOrganization("  Acme Žižkov ")

			Expect(err).NotTo(HaveOccurred())
			Expect(acme.Name).To(Equal("Acme Žižkov"))
			Expect(acme.CreatedAt).To(Equal(time.Date(2026, 12, 22, 13, 30, 0, 123456000, time.UTC)))
			Expect(acme.ID).NotTo(Equal(uuid.Nil()))
		})

		DescribeTable("are refused a name that is none",
			func(name string) {
				_, err := forAccounts().CreateOrganization(name)
				Expect(err).To(MatchError(accounts.ErrName))
			},
			Entry("empty", " "),
			Entry("over 100 characters", strings.Repeat("ž", 101)),
			Entry("on two lines", "Acme\nCorp"),
			Entry("with a character nobody sees", "Acme\u200b"),
			Entry("not UTF-8", "Acme\xff"),
		)

		It("may have a name of 100 characters", func() {
			_, err := forAccounts().CreateOrganization(strings.Repeat("ž", 100))
			Expect(err).NotTo(HaveOccurred())
		})

		It("have a name of their own", func() {
			sut := forAccounts()
			sut.Organization("Acme")

			_, err := sut.CreateOrganization("Acme ")

			Expect(err).To(MatchError(accounts.ErrNameTaken))
		})
	})

	Context("people", func() {
		It("are found by their email address, however it is written", func() {
			sut := forAccounts()
			eva := sut.Person("Eva@Acme.example")

			Expect(eva.Email).To(Equal("eva@acme.example"))
			Expect(sut.PersonByEmail(" EVA@acme.example")).To(Equal(eva))
		})

		It("have one account for an email address", func() {
			sut := forAccounts()
			sut.Person("eva@acme.example")

			_, err := sut.CreatePerson("EVA@ACME.EXAMPLE")

			Expect(err).To(MatchError(accounts.ErrEmailTaken))
		})

		It("are two when their addresses only look alike", func() {
			sut := forAccounts()

			Expect(sut.Person("eri\u212a@acme.example")).NotTo(Equal(sut.Person("erik@acme.example")))
		})

		DescribeTable("are refused what is no email address",
			func(email string) {
				sut := forAccounts()
				_, err := sut.CreatePerson(email)
				Expect(err).To(MatchError(accounts.ErrEmail))
				_, err = sut.PersonByEmail(email)
				Expect(err).To(MatchError(accounts.ErrEmail))
			},
			Entry("empty", ""),
			Entry("with no @", "eva"),
			Entry("with a name", "Eva <eva@acme.example>"),
			Entry("two of them", "eva@acme.example, jan@acme.example"),
			Entry("over 254 characters", strings.Repeat("e", 254)+"@acme.example"),
			Entry("with a character nobody sees", "eva\u200b@acme.example"),
			Entry("not UTF-8", "eva\xff@acme.example"),
		)
	})

	Context("members", func() {
		It("belong to each organization with a role of its own", func() {
			sut := forAccounts()
			acme, bolt, eva := sut.Organization("Acme"), sut.Organization("Bolt"), sut.Person("eva@acme.example")

			Expect(sut.AddMember(acme, eva, accounts.Admin)).To(Succeed())
			Expect(sut.AddMember(bolt, eva, accounts.Viewer)).To(Succeed())

			Expect(sut.Members(acme)).To(Equal([]accounts.Member{{Person: eva, Role: accounts.Admin}}))
			Expect(sut.Members(bolt)).To(Equal([]accounts.Member{{Person: eva, Role: accounts.Viewer}}))
			Expect(sut.Memberships(eva)).To(Equal([]accounts.Membership{{Organization: acme, Role: accounts.Admin}, {Organization: bolt, Role: accounts.Viewer}}))
		})

		It("are refused a role there is not", func() {
			sut := forAccounts()
			Expect(sut.AddMember(sut.Organization("Acme"), sut.Person("eva@acme.example"), "owner")).To(MatchError(accounts.ErrRole))
		})
	})
})

// accountsSUT is Accounts over the store kept in memory, with a clock that
// stands still.
type accountsSUT struct{ accounts *accounts.Accounts }

func forAccounts() accountsSUT {
	now := time.Date(2026, 12, 22, 14, 30, 0, 123456789, time.FixedZone("Prague", 3600))
	return accountsSUT{accounts.New(storetest.NewStore(), func() time.Time { return now })}
}

func (s accountsSUT) CreateOrganization(name string) (accounts.Organization, error) {
	return s.accounts.CreateOrganization(context.Background(), name)
}

func (s accountsSUT) CreatePerson(email string) (accounts.Person, error) {
	return s.accounts.CreatePerson(context.Background(), email)
}

func (s accountsSUT) PersonByEmail(email string) (accounts.Person, error) {
	return s.accounts.PersonByEmail(context.Background(), email)
}

func (s accountsSUT) AddMember(organization accounts.Organization, person accounts.Person, role accounts.Role) error {
	return s.accounts.AddMember(context.Background(), organization.ID, person.ID, role)
}

func (s accountsSUT) Members(organization accounts.Organization) ([]accounts.Member, error) {
	return s.accounts.Members(context.Background(), organization.ID)
}

func (s accountsSUT) Memberships(person accounts.Person) ([]accounts.Membership, error) {
	return s.accounts.Memberships(context.Background(), person.ID)
}

// Organization makes an organization the test only needs to be there.
func (s accountsSUT) Organization(name string) accounts.Organization {
	organization, err := s.CreateOrganization(name)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return organization
}

// Person makes a person the test only needs to be there.
func (s accountsSUT) Person(email string) accounts.Person {
	person, err := s.CreatePerson(email)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return person
}
