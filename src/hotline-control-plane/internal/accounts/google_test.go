package accounts_test

import (
	"cmp"
	"context"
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

	It("leaves the password of a user who has one", func() {
		sut := forGoogle()

		sut.GoogleToken("1", "eva@acme.example")

		sut.Token()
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
		Entry(nil, "UserByGoogle"), Entry(nil, "UserByEmail"), Entry(nil, "ConnectGoogle"), Entry(nil, "PasswordHash"), Entry(nil, "AddSession"),
	)
})

var _ = Describe("Joining with Google", func() {
	It("makes someone new a member without a password, and logs them in", func() {
		sut := forGoogle()
		token := sut.Invited("jan@gmail.com")

		jan, organization, session, err := sut.JoinWithGoogle(token, "1", "Jan@gmail.com")

		Expect(err).NotTo(HaveOccurred())
		Expect(jan.Email).To(Equal("jan@gmail.com"))
		Expect(organization).To(Equal(sut.acme))
		Expect(sut.CallerOf(session).User).To(Equal(jan.ID))
		Expect(sut.accounts.RoleOf(context.Background(), sut.acme.ID, jan.ID)).To(Equal(accounts.Viewer))
		_, _, err = sut.LogIn(home, "jan@gmail.com", "")
		Expect(err).To(MatchError(accounts.ErrLogin))
		_, _, _, err = sut.JoinWithGoogle(token, "1", "jan@gmail.com")
		Expect(err).To(MatchError(accounts.ErrLink), "a second time")
	})

	It("makes a user who has an account a member too", func() {
		sut := forGoogle()

		eva, _, session, err := sut.JoinWithGoogle(sut.Invited("eva@acme.example"), "1", "eva@acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.CallerOf(session)).To(HaveField("User", eva.ID))
		Expect(sut.accounts.RoleOf(context.Background(), sut.acme.ID, eva.ID)).To(Equal(accounts.Viewer))
	})

	DescribeTable("takes only the Google account that the invitation is for",
		func(invited, email string, refusal error) {
			sut := forGoogle()
			sut.GoogleToken("1", "boss@acme.example")
			token := sut.Invited(invited)

			_, _, _, err := sut.JoinWithGoogle(token, "1", email)

			Expect(err).To(MatchError(refusal))
			_, _, err = sut.accounts.InvitationOf(context.Background(), token)
			Expect(err).NotTo(HaveOccurred(), "it can still be used")
		},
		Entry("another email", "jan@gmail.com", "zoe@gmail.com", accounts.ErrOtherEmail),
		Entry("no email", "jan@gmail.com", "", accounts.ErrOtherEmail),
		Entry("one of a user who had another email then", "jan@gmail.com", "jan@gmail.com", accounts.ErrOtherGoogle),
		Entry("the same for a user who has an account", "eva@acme.example", "eva@acme.example", accounts.ErrOtherGoogle),
	)

	It("refuses an account another Google account belongs to", func() {
		sut := forGoogle()
		sut.GoogleToken("1", "eva@acme.example")

		_, _, _, err := sut.JoinWithGoogle(sut.Invited("eva@acme.example"), "2", "eva@acme.example")

		Expect(err).To(MatchError(accounts.ErrOtherGoogle))
	})

	It("tells when the store fails", func() {
		sut := forGoogle()
		token := sut.Invited("jan@gmail.com")
		sut.store.down = "UserByGoogle"

		_, _, _, err := sut.JoinWithGoogle(token, "1", "jan@gmail.com")

		Expect(err).To(MatchError(errDown))
	})

	It("joins once when the invitation is withdrawn at the same time", func() {
		sut := forGoogle()
		invitation, token, err := sut.accounts.Invite(context.Background(), sut.boss.ID, sut.acme.ID, "jan@gmail.com", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())
		sut.store.beforeWrite = func() {
			Expect(sut.accounts.WithdrawInvitation(context.Background(), sut.boss.ID, sut.acme.ID, invitation.ID)).To(Succeed())
		}

		_, _, _, err = sut.JoinWithGoogle(token, "1", "jan@gmail.com")

		Expect(err).To(MatchError(accounts.ErrLink))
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

func (s googleSUT) JoinWithGoogle(token, id, email string) (accounts.User, accounts.Organization, string, error) {
	return s.accounts.AcceptInvitationWithGoogle(context.Background(), token, accounts.GoogleAccount{ID: id, Email: email})
}

func (s *frailStore) UserByGoogle(ctx context.Context, google string) (accounts.User, error) {
	user, err := s.Store.UserByGoogle(ctx, google)
	return user, cmp.Or(s.fails("UserByGoogle"), err)
}

func (s *frailStore) ConnectGoogle(ctx context.Context, user uuid.UUID, google string) error {
	return cmp.Or(s.fails("ConnectGoogle"), s.Store.ConnectGoogle(ctx, user, google))
}
