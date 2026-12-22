// Package storetest has the tests every store passes: package inmemory's and
// package postgres's.
package storetest

import (
	"context"
	"sync"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
)

// KeepsAccounts are the tests of what every accounts.Store does. empty gives a
// new store with nothing in it.
func KeepsAccounts(empty func() accounts.Store) {
	It("gives back a user as they were stored", func() {
		sut := forStore(empty())
		eva := sut.User("eva@acme.example")

		Expect(sut.UserByEmail("eva@acme.example")).To(Equal(eva))
	})

	It("finds nobody by an email nobody has", func() {
		sut := forStore(empty())
		sut.User("eva@acme.example")

		_, err := sut.UserByEmail("Eva@acme.example")

		Expect(err).To(MatchError(accounts.ErrNotFound))
	})

	It("refuses a second organization with the same name", func() {
		sut := forStore(empty())
		sut.Organization("Acme")

		Expect(sut.AddOrganization("Acme")).To(MatchError(accounts.ErrNameTaken))
		Expect(sut.AddOrganization("acme")).To(Succeed())
	})

	It("refuses a second user with the same email", func() {
		sut := forStore(empty())
		sut.User("eva@acme.example")

		Expect(sut.AddUser("eva@acme.example")).To(MatchError(accounts.ErrEmailTaken))
	})

	It("lets one of two users claiming an email at once have it", func() {
		sut := forStore(empty())

		results := sut.AddUserManyTimesAtOnce("eva@acme.example")

		Expect(results).To(ContainElement(Succeed()))
		Expect(results).To(HaveLen(10))
		Expect(results).To(ContainElements(taken(9)))
	})

	It("lists the members of one organization alone, in the order of their email", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		zoe, eva, jan := sut.User("zoe@acme.example"), sut.User("eva@acme.example"), sut.User("jan@bolt.example")
		// By the alphabet of a language, a dash may count for nothing.
		dash := sut.User("ev-z@acme.example")

		sut.Join(acme, zoe, accounts.Viewer)
		sut.Join(acme, eva, accounts.Admin)
		sut.Join(acme, dash, accounts.Viewer)
		sut.Join(bolt, jan, accounts.Admin)

		Expect(sut.Members(acme.ID)).To(Equal([]accounts.Member{
			{User: dash, Role: accounts.Viewer}, {User: eva, Role: accounts.Admin}, {User: zoe, Role: accounts.Viewer},
		}))
		Expect(sut.Members(bolt.ID)).To(Equal([]accounts.Member{{User: jan, Role: accounts.Admin}}))
	})

	It("lists the organizations of one user alone, in the order of their name", func() {
		sut := forStore(empty())
		bolt, acme, small := sut.Organization("Bolt"), sut.Organization("Acme"), sut.Organization("acme")
		eva, jan := sut.User("eva@acme.example"), sut.User("jan@bolt.example")

		sut.Join(small, eva, accounts.Viewer)
		sut.Join(bolt, eva, accounts.Viewer)
		sut.Join(acme, eva, accounts.Admin)
		sut.Join(bolt, jan, accounts.Admin)

		Expect(sut.Memberships(eva.ID)).To(Equal([]accounts.Membership{
			{Organization: acme, Role: accounts.Admin}, {Organization: bolt, Role: accounts.Viewer}, {Organization: small, Role: accounts.Viewer},
		}))
	})

	It("lists nothing for an organization or a user it does not have", func() {
		sut := forStore(empty())

		Expect(sut.Members(uuid.NewV7())).To(Equal([]accounts.Member{}))
		Expect(sut.Memberships(uuid.NewV7())).To(Equal([]accounts.Membership{}))
	})

	It("refuses a member twice, and keeps the first role", func() {
		sut := forStore(empty())
		acme, eva := sut.Organization("Acme"), sut.User("eva@acme.example")
		sut.Join(acme, eva, accounts.Viewer)

		Expect(sut.AddMember(acme.ID, eva.ID, accounts.Admin)).To(MatchError(accounts.ErrAlreadyMember))
		Expect(sut.Members(acme.ID)).To(Equal([]accounts.Member{{User: eva, Role: accounts.Viewer}}))
	})

	It("refuses a member with no such user or organization", func() {
		sut := forStore(empty())
		acme, eva := sut.Organization("Acme"), sut.User("eva@acme.example")

		Expect(sut.AddMember(acme.ID, uuid.NewV7(), accounts.Admin)).To(MatchError(accounts.ErrNotFound))
		Expect(sut.AddMember(uuid.NewV7(), eva.ID, accounts.Admin)).To(MatchError(accounts.ErrNotFound))
	})
}

// taken is so many refusals of an email someone has.
func taken(times int) []any {
	matchers := make([]any, times)
	for i := range matchers {
		matchers[i] = MatchError(accounts.ErrEmailTaken)
	}
	return matchers
}

// storeSUT is a store, called with the values a test does not care about
// filled in.
type storeSUT struct{ accounts.Store }

func forStore(store accounts.Store) storeSUT { return storeSUT{store} }

func newOrganization(name string) accounts.Organization {
	return accounts.Organization{ID: uuid.NewV7(), Name: name, CreatedAt: time.Date(2026, 12, 22, 13, 30, 0, 123456000, time.UTC)}
}

func newUser(email string) accounts.User {
	return accounts.User{ID: uuid.NewV7(), Email: email, CreatedAt: time.Date(2026, 12, 22, 13, 30, 0, 123456000, time.UTC)}
}

func (s storeSUT) AddOrganization(name string) error {
	return s.Store.AddOrganization(context.Background(), newOrganization(name))
}

func (s storeSUT) AddUser(email string) error {
	return s.Store.AddUser(context.Background(), newUser(email))
}

// AddUserManyTimesAtOnce adds ten users with one email side by side.
func (s storeSUT) AddUserManyTimesAtOnce(email string) []error {
	results := make([]error, 10)
	var all sync.WaitGroup
	for i := range results {
		all.Go(func() { results[i] = s.AddUser(email) })
	}
	all.Wait()
	return results
}

func (s storeSUT) UserByEmail(email string) (accounts.User, error) {
	return s.Store.UserByEmail(context.Background(), email)
}

func (s storeSUT) AddMember(organization, user uuid.UUID, role accounts.Role) error {
	return s.Store.AddMember(context.Background(), organization, user, role)
}

func (s storeSUT) Members(organization uuid.UUID) ([]accounts.Member, error) {
	return s.Store.Members(context.Background(), organization)
}

func (s storeSUT) Memberships(user uuid.UUID) ([]accounts.Membership, error) {
	return s.Store.Memberships(context.Background(), user)
}

// Organization stores an organization the test only needs to be there.
func (s storeSUT) Organization(name string) accounts.Organization {
	organization := newOrganization(name)
	Expect(s.Store.AddOrganization(context.Background(), organization)).WithOffset(1).To(Succeed())
	return organization
}

// User stores a user the test only needs to be there.
func (s storeSUT) User(email string) accounts.User {
	user := newUser(email)
	Expect(s.Store.AddUser(context.Background(), user)).WithOffset(1).To(Succeed())
	return user
}

// Join adds a member the test only needs to be there.
func (s storeSUT) Join(organization accounts.Organization, user accounts.User, role accounts.Role) {
	Expect(s.AddMember(organization.ID, user.ID, role)).WithOffset(1).To(Succeed())
}
