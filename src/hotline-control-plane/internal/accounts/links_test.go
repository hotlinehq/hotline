package accounts_test

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
)

const jansPassword = "correct horse stables"

var _ = Describe("An invitation", func() {
	It("lets someone new join with a password they choose, once", func() {
		sut := forLinks()
		invitation, token, err := sut.accounts.Invite(context.Background(), sut.acme.ID, " Jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())
		Expect(invitation.Email).To(Equal("jan@acme.example"))
		Expect(invitation.EndsAt).To(Equal(sut.now.Add(24 * time.Hour)))

		found, hasAccount, err := sut.accounts.InvitationOf(context.Background(), token)
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Organization).To(Equal(sut.acme))
		Expect(hasAccount).To(BeFalse())
		jan, err := sut.Accept(token, jansPassword)
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.accounts.RoleOf(context.Background(), sut.acme.ID, jan.ID)).To(Equal(accounts.Viewer))
		user, _, err := sut.LogIn(home, "jan@acme.example", jansPassword)
		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(jan))
		_, err = sut.Accept(token, jansPassword)
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("lets a user who has an account join only with the password they have", func() {
		sut := forLinks()
		jan := sut.Member("jan@acme.example")
		bolt := sut.Organization("Bolt")
		_, token, err := sut.accounts.Invite(context.Background(), bolt.ID, "jan@acme.example", accounts.Admin)
		Expect(err).NotTo(HaveOccurred())
		_, hasAccount, err := sut.accounts.InvitationOf(context.Background(), token)
		Expect(err).NotTo(HaveOccurred())
		Expect(hasAccount).To(BeTrue())

		_, err = sut.Accept(token, evasPassword)
		Expect(err).To(MatchError(accounts.ErrLogin))
		_, err = sut.accounts.RoleOf(context.Background(), bolt.ID, jan.ID)
		Expect(err).To(MatchError(accounts.ErrNotFound))
		Expect(sut.Accept(token, jansPassword)).To(Equal(jan))

		Expect(sut.accounts.RoleOf(context.Background(), bolt.ID, jan.ID)).To(Equal(accounts.Admin))
	})

	It("does not help to guess a password past the limit of a login", func() {
		sut := forLinks()
		sut.Member("jan@acme.example")
		_, token, err := sut.accounts.Invite(context.Background(), sut.Organization("Bolt").ID, "jan@acme.example", accounts.Admin)
		Expect(err).NotTo(HaveOccurred())
		for range 10 {
			_, err = sut.Accept(token, evasPassword)
			Expect(err).To(MatchError(accounts.ErrLogin))
		}

		_, err = sut.Accept(token, jansPassword)

		Expect(err).To(MatchError(accounts.ErrTooManyLogins))
	})

	It("stays when the password chosen is too short", func() {
		sut := forLinks()
		_, token, err := sut.accounts.Invite(context.Background(), sut.acme.ID, "jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())

		_, err = sut.Accept(token, "short")
		Expect(err).To(MatchError(accounts.ErrPassword))

		_, err = sut.Accept(token, jansPassword)
		Expect(err).NotTo(HaveOccurred())
	})

	It("ends after a day, and leaves the list", func() {
		sut := forLinks()
		invitation, token, err := sut.accounts.Invite(context.Background(), sut.acme.ID, "jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())
		sut.After(24*time.Hour - time.Second)
		Expect(sut.accounts.Invitations(context.Background(), sut.acme.ID)).To(ConsistOf(HaveField("ID", invitation.ID)))

		sut.After(time.Second)

		Expect(sut.accounts.Invitations(context.Background(), sut.acme.ID)).To(BeEmpty())
		_, err = sut.Accept(token, jansPassword)
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("stops working when it is withdrawn", func() {
		sut := forLinks()
		invitation, token, err := sut.accounts.Invite(context.Background(), sut.acme.ID, "jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.accounts.WithdrawInvitation(context.Background(), sut.acme.ID, invitation.ID)).To(Succeed())

		_, err = sut.Accept(token, jansPassword)
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("is not made for a role or an email that is none, or a member", func() {
		sut := forLinks()
		sut.Member("jan@acme.example")
		for _, refused := range []struct {
			email string
			role  accounts.Role
			why   error
		}{
			{"zoe@acme.example", "owner", accounts.ErrRole},
			{"zoe", accounts.Viewer, accounts.ErrEmail},
			{"jan@acme.example", accounts.Viewer, accounts.ErrAlreadyMember},
		} {
			_, _, err := sut.accounts.Invite(context.Background(), sut.acme.ID, refused.email, refused.role)
			Expect(err).To(MatchError(refused.why))
		}
	})

	It("comes from the server admin only while the organization has no member", func() {
		sut := forLinks()
		first, _, err := sut.accounts.InviteFirstAdmin(context.Background(), sut.acme.ID, "jan@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(first.Role).To(Equal(accounts.Admin))
		sut.Member("jan@acme.example")

		_, _, err = sut.accounts.InviteFirstAdmin(context.Background(), sut.acme.ID, "zoe@acme.example")
		Expect(err).To(MatchError(accounts.ErrHasAdmin))
		_, _, err = sut.accounts.InviteFirstAdmin(context.Background(), uuid.NewV7(), "zoe@acme.example")
		Expect(err).To(MatchError(accounts.ErrNotFound))
	})

	It("tells when the store fails", func() {
		sut := forLinks()
		_, token, err := sut.accounts.Invite(context.Background(), sut.acme.ID, "jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())

		sut.store.down = "Members"
		_, _, err = sut.accounts.InviteFirstAdmin(context.Background(), sut.acme.ID, "jan@acme.example")
		Expect(err).To(MatchError(errDown))
		sut.store.down = "UserByEmail"
		_, err = sut.Accept(token, jansPassword)
		Expect(err).To(MatchError(errDown))
	})
})

var _ = Describe("A password link", func() {
	It("sets a new password once, and logs the user out everywhere", func() {
		sut := forLinks()
		jan := sut.Member("jan@acme.example")
		_, session, err := sut.LogIn(home, "jan@acme.example", jansPassword)
		Expect(err).NotTo(HaveOccurred())
		token, end, err := sut.accounts.NewPasswordLink(context.Background(), sut.acme.ID, jan.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(end).To(Equal(sut.now.Add(24 * time.Hour)))

		_, err = sut.accounts.SetPassword(context.Background(), token, "short")
		Expect(err).To(MatchError(accounts.ErrPassword))
		Expect(sut.accounts.SetPassword(context.Background(), token, evasPassword)).To(Equal(jan.ID))

		_, _, err = sut.Session(session)
		Expect(err).To(MatchError(accounts.ErrNoSession))
		_, _, err = sut.LogIn(home, "jan@acme.example", evasPassword)
		Expect(err).NotTo(HaveOccurred())
		_, err = sut.accounts.SetPassword(context.Background(), token, jansPassword)
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("ends after a day", func() {
		sut := forLinks()
		jan := sut.Member("jan@acme.example")
		token, _, err := sut.accounts.NewPasswordLink(context.Background(), sut.acme.ID, jan.ID)
		Expect(err).NotTo(HaveOccurred())

		sut.After(24 * time.Hour)

		_, err = sut.accounts.SetPassword(context.Background(), token, evasPassword)
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("comes from an organization only for its own member, and from the command line for anyone", func() {
		sut := forLinks()
		_, _, err := sut.accounts.NewPasswordLink(context.Background(), sut.acme.ID, uuid.NewV7())
		Expect(err).To(MatchError(accounts.ErrNotFound))

		eva, token, err := sut.accounts.NewPasswordLinkOfAnyone(context.Background(), "Eva@acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.accounts.SetPassword(context.Background(), token, jansPassword)).To(Equal(eva.ID))
		_, _, err = sut.accounts.NewPasswordLinkOfAnyone(context.Background(), "nobody@acme.example")
		Expect(err).To(MatchError(accounts.ErrNotFound))
	})
})

var _ = Describe("A member", func() {
	It("gets a role there is, or is removed", func() {
		sut := forLinks()
		jan, zoe := sut.Member("jan@acme.example"), sut.Member("zoe@acme.example")

		Expect(sut.accounts.ChangeRole(context.Background(), sut.acme.ID, jan.ID, "owner")).To(MatchError(accounts.ErrRole))
		Expect(sut.accounts.ChangeRole(context.Background(), sut.acme.ID, jan.ID, accounts.Viewer)).To(Succeed())
		Expect(sut.accounts.RemoveMember(context.Background(), sut.acme.ID, zoe.ID)).To(MatchError(accounts.ErrLastAdmin))
		Expect(sut.accounts.RemoveMember(context.Background(), sut.acme.ID, jan.ID)).To(Succeed())

		Expect(sut.accounts.Members(context.Background(), sut.acme.ID)).To(Equal([]accounts.Member{{User: zoe, Role: accounts.Admin}}))
		Expect(sut.accounts.Organizations(context.Background())).To(Equal([]accounts.Organization{sut.acme}))
	})
})

// linksSUT is loginsSUT with the server admin Eva and the organization Acme,
// which has no members yet.
type linksSUT struct {
	loginsSUT

	acme accounts.Organization
}

func forLinks() linksSUT {
	sut := linksSUT{loginsSUT: forLoginsOfEva()}
	sut.acme = sut.Organization("Acme")
	return sut
}

func (s linksSUT) Organization(name string) accounts.Organization {
	organization, err := s.accounts.CreateOrganization(context.Background(), name)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return organization
}

// Member joins Acme as an admin, with Jan's password.
func (s linksSUT) Member(email string) accounts.User {
	_, token, err := s.accounts.Invite(context.Background(), s.acme.ID, email, accounts.Admin)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	user, err := s.Accept(token, jansPassword)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return user
}

func (s linksSUT) Accept(token, password string) (accounts.User, error) {
	user, _, err := s.accounts.AcceptInvitation(context.Background(), netip.MustParseAddr(home), token, password)
	return user, err
}

func (s *frailStore) Members(ctx context.Context, organization uuid.UUID) ([]accounts.Member, error) {
	members, err := s.Store.Members(ctx, organization)
	return members, errors.Join(err, s.fails("Members"))
}

func (s *frailStore) UserByEmail(ctx context.Context, email string) (accounts.User, error) {
	user, err := s.Store.UserByEmail(ctx, email)
	return user, cmp.Or(s.fails("UserByEmail"), err)
}
