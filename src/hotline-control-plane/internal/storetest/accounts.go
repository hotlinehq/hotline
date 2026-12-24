// Package storetest has the tests every store passes: package inmemory's and
// package postgres's.
package storetest

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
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

// KeepsLogins are the tests of what every accounts.Store does so that users
// can log in.
func KeepsLogins(empty func() accounts.Store) {
	It("has one server admin", func() {
		sut := forStore(empty())
		jan := sut.User("jan@acme.example")
		_, err := sut.AddServerAdmin("jan@acme.example")
		Expect(err).To(MatchError(accounts.ErrEmailTaken))

		eva, err := sut.AddServerAdmin("eva@acme.example")
		Expect(err).NotTo(HaveOccurred())

		Expect(eva.ServerAdmin).To(BeTrue())
		Expect(sut.UserByEmail("eva@acme.example")).To(Equal(eva))
		Expect(sut.UserByEmail("jan@acme.example")).To(Equal(jan))
		for _, email := range []string{"zoe@acme.example", "eva@acme.example"} {
			_, err = sut.AddServerAdmin(email)
			Expect(err).To(MatchError(accounts.ErrServerAdminExists), email)
		}
	})

	It("has one server admin when many are made at once", func() {
		sut := forStore(empty())

		results := sut.AddServerAdminManyTimesAtOnce()

		Expect(results).To(ContainElement(Succeed()))
		Expect(results).To(ContainElements(slices.Repeat([]any{MatchError(accounts.ErrServerAdminExists)}, 9)))
	})

	It("gives a user with the hash of their password", func() {
		sut := forStore(empty())
		jan := sut.User("jan@acme.example")
		eva, err := sut.AddServerAdmin("eva@acme.example")
		Expect(err).NotTo(HaveOccurred())

		user, hash, err := sut.PasswordHash(context.Background(), "eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(eva))
		Expect(hash).To(Equal("hash"))
		user, hash, err = sut.PasswordHash(context.Background(), "jan@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(jan))
		Expect(hash).To(BeEmpty())
		_, _, err = sut.PasswordHash(context.Background(), "nobody@acme.example")
		Expect(err).To(MatchError(accounts.ErrNotFound))
	})

	It("knows a user by the one Google account they have", func() {
		sut := forStore(empty())
		eva, jan := sut.User("eva@acme.example"), sut.User("jan@acme.example")
		_, err := sut.UserByGoogle(context.Background(), "1")
		Expect(err).To(MatchError(accounts.ErrNotFound))

		Expect(sut.ConnectGoogle(context.Background(), eva.ID, "1")).To(Succeed())

		Expect(sut.ConnectGoogle(context.Background(), eva.ID, "1")).To(Succeed(), "again")
		Expect(sut.ConnectGoogle(context.Background(), eva.ID, "2")).To(MatchError(accounts.ErrOtherGoogle))
		Expect(sut.ConnectGoogle(context.Background(), jan.ID, "1")).To(MatchError(accounts.ErrOtherGoogle))
		Expect(sut.ConnectGoogle(context.Background(), uuid.NewV7(), "3")).To(MatchError(accounts.ErrOtherGoogle), "nobody")
		Expect(sut.ConnectGoogle(context.Background(), jan.ID, "2")).To(Succeed())
		Expect(sut.UserByGoogle(context.Background(), "1")).To(Equal(eva))
		Expect(sut.UserByGoogle(context.Background(), "2")).To(Equal(jan))
	})

	It("takes the password of a user who comes with Google, and the sessions made with it", func() {
		sut := forStore(empty())
		eva, jan := sut.User("eva@acme.example"), sut.User("jan@acme.example")
		sut.Session(jan, "jan")
		sut.PasswordLink(eva, "first")
		_, err := sut.SetPassword(context.Background(), hash("first"), "hash", noon())
		Expect(err).NotTo(HaveOccurred())
		Expect(sut.AddSession(context.Background(), newSession(eva, "eva"), "hash")).To(Succeed())
		sut.PasswordLink(eva, "second")

		Expect(sut.ConnectGoogle(context.Background(), eva.ID, "1")).To(Succeed())

		_, kept, err := sut.PasswordHash(context.Background(), "eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(kept).To(BeEmpty())
		Expect(sut.CheckPasswordLink(context.Background(), hash("second"), noon())).To(MatchError(accounts.ErrLink))
		Expect(sut.LoggedIn("eva", "jan")).To(Equal([]string{"jan"}))
		sut.Session(eva, "with Google")
		Expect(sut.ConnectGoogle(context.Background(), eva.ID, "1")).To(Succeed())
		Expect(sut.LoggedIn("with Google")).To(HaveLen(1), "there was no password")
	})

	It("counts the logins of each key within a window", func() {
		sut := forStore(empty())
		windowStart := noon().Add(-time.Minute)

		Expect(sut.CountLogin(context.Background(), hash("eva"), noon(), windowStart)).To(Equal(1))
		Expect(sut.CountLogin(context.Background(), hash("eva"), noon().Add(time.Second), windowStart)).To(Equal(2))
		Expect(sut.CountLogin(context.Background(), hash("jan"), noon(), windowStart)).To(Equal(1))
		// The window began with the first login, not with the last.
		Expect(sut.CountLogin(context.Background(), hash("eva"), noon().Add(time.Minute), noon())).To(Equal(1))
	})

	It("counts every one of many logins at once", func() {
		sut := forStore(empty())

		Expect(sut.CountLoginManyTimesAtOnce("eva")).To(ConsistOf(1, 2, 3, 4, 5, 6, 7, 8, 9, 10))
	})

	It("takes a login off the count again, and never goes below none", func() {
		sut := forStore(empty())
		sut.CountLoginManyTimesAtOnce("eva")

		Expect(sut.UncountLogin(context.Background(), hash("eva"), hash("jan"))).To(Succeed())

		Expect(sut.CountLogin(context.Background(), hash("eva"), noon(), noon().Add(-time.Minute))).To(Equal(10))
		Expect(sut.CountLogin(context.Background(), hash("jan"), noon(), noon().Add(-time.Minute))).To(Equal(1))
	})

	It("deletes the counts whose window is over, and no others", func() {
		sut := forStore(empty())
		sut.CountLoginManyTimesAtOnce("eva")

		Expect(sut.DeleteLoginCounts(context.Background(), noon().Add(-time.Second))).To(Succeed())
		Expect(sut.CountLogin(context.Background(), hash("eva"), noon(), noon().Add(-time.Minute))).To(Equal(11))
		Expect(sut.DeleteLoginCounts(context.Background(), noon())).To(Succeed())
		Expect(sut.CountLogin(context.Background(), hash("eva"), noon(), noon().Add(-time.Minute))).To(Equal(1))
	})

	It("keeps a session with its token and the one before", func() {
		sut := forStore(empty())
		session := sut.Session(sut.User("eva@acme.example"), "first")
		Expect(sut.Store.Session(context.Background(), session.Caller.Session)).To(Equal(session))

		session.PreviousToken, session.Token = session.Token, hash("second")
		replaced := noon().Add(time.Minute)
		session.ReplacedAt, session.UsedAt = &replaced, noon().Add(time.Minute)
		Expect(sut.UpdateSession(context.Background(), session, hash("first"))).To(BeTrue())

		Expect(sut.Store.Session(context.Background(), session.Caller.Session)).To(Equal(session))
		_, err := sut.Store.Session(context.Background(), uuid.NewV7())
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("keeps one key for sessions for each turn, and deletes the old ones", func() {
		sut := forStore(empty())
		night, day, next := accounts.SessionKey{From: noon().Add(-12 * time.Hour), Key: hash("night")}, accounts.SessionKey{From: noon(), Key: hash("day")}, accounts.SessionKey{From: noon().Add(12 * time.Hour), Key: hash("next")}
		for _, key := range []accounts.SessionKey{night, day, {From: noon(), Key: hash("made at another control plane")}, next} {
			Expect(sut.AddSessionKey(context.Background(), key)).To(Succeed())
		}

		Expect(sut.SessionKeys(context.Background())).To(ConsistOf(night, day, next))
		Expect(sut.DeleteSessionKeys(context.Background(), noon())).To(Succeed())
		Expect(sut.SessionKeys(context.Background())).To(ConsistOf(day, next))
	})

	It("finds a user by their ID", func() {
		sut := forStore(empty())
		eva := sut.User("eva@acme.example")

		Expect(sut.Store.User(context.Background(), eva.ID)).To(Equal(eva))
		_, err := sut.Store.User(context.Background(), uuid.NewV7())
		Expect(err).To(MatchError(accounts.ErrNotFound))
	})

	It("does not update a session that got another token, or is gone", func() {
		sut := forStore(empty())
		session := sut.Session(sut.User("eva@acme.example"), "first")

		Expect(sut.UpdateSession(context.Background(), session, hash("other"))).To(BeFalse())
		Expect(sut.DeleteSession(context.Background(), session.Caller.Session)).To(Succeed())
		Expect(sut.UpdateSession(context.Background(), session, hash("first"))).To(BeFalse())

		_, err := sut.Store.Session(context.Background(), session.Caller.Session)
		Expect(err).To(MatchError(accounts.ErrNoSession))
		Expect(sut.DeleteSession(context.Background(), session.Caller.Session)).To(Succeed())
	})

	It("makes a session only for a user it has, with the password hash they have", func() {
		sut := forStore(empty())
		eva, err := sut.AddServerAdmin("eva@acme.example")
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.AddSession(context.Background(), newSession(newUser("jan@acme.example"), "first"), "")).To(MatchError(accounts.ErrLogin))
		Expect(sut.AddSession(context.Background(), newSession(eva, "first"), "old hash")).To(MatchError(accounts.ErrLogin))
		Expect(sut.AddSession(context.Background(), newSession(eva, "first"), "hash")).To(Succeed())
	})

	It("deletes the sessions that ended, and no others", func() {
		sut := forStore(empty())
		sut.Session(sut.User("eva@acme.example"), "first")
		before := noon().Add(-time.Second)
		left := func() error {
			_, err := sut.Store.Session(context.Background(), idOf("first"))
			return err
		}

		Expect(sut.DeleteEndedSessions(context.Background(), before, before)).To(Succeed())
		Expect(left()).To(Succeed())
		Expect(sut.DeleteEndedSessions(context.Background(), before, noon())).To(Succeed())
		Expect(left()).To(MatchError(accounts.ErrNoSession))
		sut.Session(sut.User("jan@acme.example"), "first")
		Expect(sut.DeleteEndedSessions(context.Background(), noon(), before)).To(Succeed())
		Expect(left()).To(MatchError(accounts.ErrNoSession))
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

// noon is when everything in these tests is made, as fine as a store keeps it.
func noon() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 123456000, time.UTC) }

func hash(text string) accounts.Hash { return sha256.Sum256([]byte(text)) }

// storeSUT is a store, called with the values a test does not care about
// filled in.
type storeSUT struct{ accounts.Store }

func forStore(store accounts.Store) storeSUT { return storeSUT{store} }

func newOrganization(name string) accounts.Organization {
	return accounts.Organization{ID: uuid.NewV7(), Name: name, CreatedAt: noon()}
}

func newUser(email string) accounts.User {
	return accounts.User{ID: uuid.NewV7(), Email: email, CreatedAt: noon()}
}

func (s storeSUT) AddOrganization(name string) error {
	return s.Store.AddOrganization(context.Background(), newOrganization(name))
}

func (s storeSUT) AddUser(email string) error {
	return s.Store.AddUser(context.Background(), newUser(email))
}

// AddUserManyTimesAtOnce adds ten users with one email side by side.
func (s storeSUT) AddUserManyTimesAtOnce(email string) []error {
	return tenAtOnce(func(int) error { return s.AddUser(email) })
}

func tenAtOnce[T any](do func(i int) T) []T {
	results := make([]T, 10)
	var all sync.WaitGroup
	for i := range results {
		all.Go(func() { results[i] = do(i) })
	}
	all.Wait()
	return results
}

// AddServerAdmin gives the user as they were given to the store.
func (s storeSUT) AddServerAdmin(email string) (accounts.User, error) {
	admin := newUser(email)
	admin.ServerAdmin = true
	return admin, s.Store.AddServerAdmin(context.Background(), admin, "hash")
}

// AddServerAdminManyTimesAtOnce makes ten server admins side by side.
func (s storeSUT) AddServerAdminManyTimesAtOnce() []error {
	return tenAtOnce(func(i int) error {
		_, err := s.AddServerAdmin(fmt.Sprintf("eva%d@acme.example", i))
		return err
	})
}

// CountLoginManyTimesAtOnce counts ten logins of one key side by side.
func (s storeSUT) CountLoginManyTimesAtOnce(key string) []int {
	return tenAtOnce(func(int) int {
		count, err := s.CountLogin(context.Background(), hash(key), noon(), noon().Add(-time.Minute))
		defer GinkgoRecover()
		Expect(err).NotTo(HaveOccurred())
		return count
	})
}

func newSession(user accounts.User, token string) accounts.Session {
	return accounts.Session{Caller: accounts.Caller{Session: idOf(token), User: user.ID, ServerAdmin: user.ServerAdmin}, CreatedAt: noon(), UsedAt: noon(), Token: hash(token)}
}

// idOf is the ID of the session that starts with a token.
func idOf(token string) uuid.UUID {
	id, whole := uuid.UUID{}, hash(token)
	copy(id[:], whole[:])
	return id
}

// Session stores a session, of a user with no password, that the test only
// needs to be there.
func (s storeSUT) Session(user accounts.User, token string) accounts.Session {
	session := newSession(user, token)
	Expect(s.AddSession(context.Background(), session, "")).WithOffset(1).To(Succeed())
	return session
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
