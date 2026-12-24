package accounts_test

import (
	"cmp"
	"context"
	"net/netip"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
)

var _ = Describe("Logging in with Google", func() {
	It("lets in the user who has the email, in any case of letters", func() {
		sut := forGoogle()

		user, token, err := sut.LogInWithGoogle("1", "Boss@acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(sut.boss))
		Expect(sut.CallerOf(token).User).To(Equal(sut.boss.ID))
	})

	It("makes no user", func() {
		sut := forGoogle()

		_, _, err := sut.LogInWithGoogle("1", "stranger@gmail.com")

		Expect(err).To(MatchError(accounts.ErrNoUser))
		_, err = sut.accounts.UserByEmail(context.Background(), "stranger@gmail.com")
		Expect(err).To(MatchError(accounts.ErrNotFound))
	})

	It("knows the user by the account from then on, not by the email", func() {
		sut := forGoogle()
		sut.GoogleToken("1", "boss@acme.example")

		_, _, err := sut.LogInWithGoogle("2", "boss@acme.example")
		Expect(err).To(MatchError(accounts.ErrOtherGoogle))

		user, _, err := sut.LogInWithGoogle("1", "renamed@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(sut.boss))
	})

	It("takes away the password of a user who has one, each time", func() {
		sut := forGoogle()
		jan := sut.Member("jan@acme.example")

		sut.GoogleToken("1", "jan@acme.example")
		_, _, err := sut.LogIn(home, "jan@acme.example", jansPassword)
		Expect(err).To(MatchError(accounts.ErrLogin))

		sut.ReplacePassword(jan)
		sut.GoogleToken("1", "jan@acme.example")
		_, _, err = sut.LogIn(home, "jan@acme.example", evasPassword)
		Expect(err).To(MatchError(accounts.ErrLogin))
	})

	It("does not last when an admin sets a password at the same time", func() {
		sut := forGoogle()
		jan := sut.Member("jan@acme.example")
		sut.store.beforeWrite = func() { sut.ReplacePassword(jan) }

		_, _, err := sut.LogInWithGoogle("1", "jan@acme.example")

		Expect(err).To(MatchError(accounts.ErrPasswordSet))
	})

	It("refuses an email that is none", func() {
		_, _, err := forGoogle().LogInWithGoogle("1", "eva")
		Expect(err).To(MatchError(accounts.ErrEmail))
	})

	DescribeTable("tells when the store fails",
		func(method string) {
			sut := forGoogle()
			sut.store.down = method

			_, _, err := sut.LogInWithGoogle("1", "boss@acme.example")

			Expect(err).To(MatchError(errDown))
		},
		Entry(nil, "UserByGoogle"), Entry(nil, "UserByEmail"), Entry(nil, "ConnectGoogle"), Entry(nil, "AddSession"),
	)
})

var _ = Describe("Joining with Google", func() {
	It("makes someone new a member without a password", func() {
		sut := forGoogle()
		token := sut.Invited("jan@gmail.com")

		jan, organization, err := sut.JoinWithGoogle(token, "1", "Jan@gmail.com")

		Expect(err).NotTo(HaveOccurred())
		Expect(jan.Email).To(Equal("jan@gmail.com"))
		Expect(organization).To(Equal(sut.acme))
		Expect(sut.CallerOf(sut.GoogleToken("1", "jan@gmail.com")).User).To(Equal(jan.ID))
		Expect(sut.accounts.RoleOf(context.Background(), sut.acme.ID, jan.ID)).To(Equal(accounts.Viewer))
		_, _, err = sut.LogIn(home, "jan@gmail.com", "")
		Expect(err).To(MatchError(accounts.ErrLogin))
		_, _, err = sut.JoinWithGoogle(token, "1", "jan@gmail.com")
		Expect(err).To(MatchError(accounts.ErrLink), "a second time")
	})

	It("makes a user who has an account a member too", func() {
		sut := forGoogle()

		eva, _, err := sut.JoinWithGoogle(sut.Invited("eva@acme.example"), "1", "eva@acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.accounts.RoleOf(context.Background(), sut.acme.ID, eva.ID)).To(Equal(accounts.Viewer))
	})

	DescribeTable("takes only the Google account that the invitation is for",
		func(invited, email string, refusal error) {
			sut := forGoogle()
			sut.GoogleToken("1", "boss@acme.example")
			token := sut.Invited(invited)

			_, _, err := sut.JoinWithGoogle(token, "1", email)

			Expect(err).To(MatchError(refusal))
			_, _, err = sut.accounts.InvitationOf(context.Background(), token)
			Expect(err).NotTo(HaveOccurred(), "it can still be used")
		},
		Entry("another email", "jan@gmail.com", "zoe@gmail.com", accounts.ErrNotTheInvited),
		Entry("no email", "jan@gmail.com", "", accounts.ErrNotTheInvited),
		Entry("one of a user who had another email then", "jan@gmail.com", "jan@gmail.com", accounts.ErrOtherGoogle),
		Entry("the same for a user who has an account", "eva@acme.example", "eva@acme.example", accounts.ErrOtherGoogle),
	)

	It("refuses an account another Google account belongs to", func() {
		sut := forGoogle()
		sut.GoogleToken("1", "eva@acme.example")

		_, _, err := sut.JoinWithGoogle(sut.Invited("eva@acme.example"), "2", "eva@acme.example")

		Expect(err).To(MatchError(accounts.ErrOtherGoogle))
	})

	It("tells when the store fails", func() {
		sut := forGoogle()
		token := sut.Invited("jan@gmail.com")
		sut.store.down = "UserByGoogle"

		_, _, err := sut.JoinWithGoogle(token, "1", "jan@gmail.com")

		Expect(err).To(MatchError(errDown))
	})

	It("lets nobody join whose password an admin elsewhere sets at the same time", func() {
		sut := forGoogle()
		jan := sut.Member("jan@acme.example")
		other, boss := sut.Organization("Other")
		_, token, err := sut.accounts.Invite(context.Background(), boss.ID, other.ID, jan.Email, accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())
		sut.store.beforeWrite = func() { sut.ReplacePassword(jan) }

		_, _, err = sut.JoinWithGoogle(token, "1", jan.Email)

		Expect(err).To(MatchError(accounts.ErrPasswordSet))
	})

	It("ends the session of whoever made the account with a password", func() {
		sut := forGoogle()
		jan := sut.Member("jan@acme.example")
		_, stolen, err := sut.LogIn(home, jan.Email, jansPassword)
		Expect(err).NotTo(HaveOccurred())
		other, boss := sut.Organization("Other")
		_, token, err := sut.accounts.Invite(context.Background(), boss.ID, other.ID, jan.Email, accounts.Admin)
		Expect(err).NotTo(HaveOccurred())

		_, _, err = sut.JoinWithGoogle(token, "1", jan.Email)

		Expect(err).NotTo(HaveOccurred())
		sut.After(10 * time.Minute)
		_, _, err = sut.Session(stolen)
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("can be tried again by someone new who joins two organizations at once", func() {
		sut := forGoogle()
		token := sut.Invited("jan@gmail.com")
		sut.store.beforeWrite = func() {
			_, err := sut.accounts.CreateUser(context.Background(), "jan@gmail.com")
			Expect(err).NotTo(HaveOccurred())
		}

		_, _, err := sut.JoinWithGoogle(token, "1", "jan@gmail.com")
		Expect(err).To(MatchError(accounts.ErrJustJoined))

		_, _, err = sut.JoinWithGoogle(token, "1", "jan@gmail.com")
		Expect(err).NotTo(HaveOccurred())
	})

	It("joins once when the invitation is withdrawn at the same time", func() {
		sut := forGoogle()
		invitation, token, err := sut.accounts.Invite(context.Background(), sut.boss.ID, sut.acme.ID, "jan@gmail.com", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())
		sut.store.beforeWrite = func() {
			Expect(sut.accounts.WithdrawInvitation(context.Background(), sut.boss.ID, sut.acme.ID, invitation.ID)).To(Succeed())
		}

		_, _, err = sut.JoinWithGoogle(token, "1", "jan@gmail.com")

		Expect(err).To(MatchError(accounts.ErrLink))
	})
})

var _ = Describe("A login that somebody else confirms", func() {
	It("counts when it fails, and asks nobody after 100 failures from one address", func() {
		sut := forGoogle()
		asked := 0
		refuses := func() error { asked++; return errDown }
		for range 100 {
			Expect(sut.LimitLogins(func() error { return nil })).To(Succeed())
		}
		for range 100 {
			Expect(sut.LimitLogins(refuses)).To(MatchError(errDown))
		}

		Expect(sut.LimitLogins(refuses)).To(MatchError(accounts.ErrTooManyLogins))
		Expect(asked).To(Equal(100))
	})
})

// googleSUT is linksSUT for users who come with Google.
type googleSUT struct{ linksSUT }

func forGoogle() googleSUT { return googleSUT{forLinks()} }

func (s googleSUT) LogInWithGoogle(id, email string) (accounts.User, string, error) {
	return s.accounts.LogInWithGoogle(context.Background(), accounts.GoogleAccount{ID: id, Email: email})
}

// GoogleToken is the token of a login that works.
func (s googleSUT) GoogleToken(id, email string) string {
	_, token, err := s.LogInWithGoogle(id, email)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return token
}

// Invited gives the token of an invitation to Acme.
func (s googleSUT) Invited(email string) string {
	_, token, err := s.accounts.Invite(context.Background(), s.boss.ID, s.acme.ID, email, accounts.Viewer)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return token
}

func (s googleSUT) LimitLogins(confirm func() error) error {
	return s.accounts.LimitLogins(context.Background(), netip.MustParseAddr(home), confirm)
}

func (s googleSUT) JoinWithGoogle(token, id, email string) (accounts.User, accounts.Organization, error) {
	return s.accounts.AcceptInvitationWithGoogle(context.Background(), token, accounts.GoogleAccount{ID: id, Email: email})
}

func (s *frailStore) UserByGoogle(ctx context.Context, google string) (accounts.User, error) {
	user, err := s.Store.UserByGoogle(ctx, google)
	return user, cmp.Or(s.fails("UserByGoogle"), err)
}

func (s *frailStore) ConnectGoogle(ctx context.Context, user uuid.UUID, google string) error {
	return cmp.Or(s.fails("ConnectGoogle"), s.Store.ConnectGoogle(ctx, user, google))
}
