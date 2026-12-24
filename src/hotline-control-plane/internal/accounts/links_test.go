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

const jansPassword = "correct horse stables"

var _ = Describe("An invitation", func() {
	It("lets someone new join with a password they choose, once", func() {
		sut := forLinks()
		invitation, token, err := sut.accounts.Invite(context.Background(), sut.boss.ID, sut.acme.ID, " Jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())
		Expect(invitation.Email).To(Equal("jan@acme.example"))
		Expect(invitation.EndsAt).To(Equal(sut.now.Add(24 * time.Hour)))

		found, hasAccount, err := sut.accounts.InvitationOf(context.Background(), token)
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Organization).To(Equal(sut.acme))
		Expect(hasAccount).To(BeFalse())
		jan, err := sut.Accept(token, jansPassword)
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.RoleOf(jan, sut.acme)).To(Equal(accounts.Viewer))
		user, _, err := sut.LogIn(home, "jan@acme.example", jansPassword)
		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(jan))
		_, err = sut.Accept(token, jansPassword)
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("lets a user who has an account join only with the password they have", func() {
		sut := forLinks()
		jan := sut.Member("jan@acme.example")
		bolt, bob := sut.Organization("Bolt")
		_, token, err := sut.accounts.Invite(context.Background(), bob.ID, bolt.ID, "jan@acme.example", accounts.Admin)
		Expect(err).NotTo(HaveOccurred())
		_, hasAccount, err := sut.accounts.InvitationOf(context.Background(), token)
		Expect(err).NotTo(HaveOccurred())
		Expect(hasAccount).To(BeTrue())

		_, err = sut.Accept(token, evasPassword)
		Expect(err).To(MatchError(accounts.ErrLogin))
		Expect(sut.RoleOf(jan, bolt)).To(BeEmpty())
		Expect(sut.Accept(token, jansPassword)).To(Equal(jan))

		Expect(sut.RoleOf(jan, bolt)).To(Equal(accounts.Admin))
	})

	It("does not help to guess a password past the limit of a login", func() {
		sut := forLinks()
		sut.Member("jan@acme.example")
		bolt, bob := sut.Organization("Bolt")
		_, token, err := sut.accounts.Invite(context.Background(), bob.ID, bolt.ID, "jan@acme.example", accounts.Admin)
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
		_, token, err := sut.accounts.Invite(context.Background(), sut.boss.ID, sut.acme.ID, "jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())

		_, err = sut.Accept(token, "short")
		Expect(err).To(MatchError(accounts.ErrPassword))

		_, err = sut.Accept(token, jansPassword)
		Expect(err).NotTo(HaveOccurred())
	})

	It("ends after a day, and leaves the list", func() {
		sut := forLinks()
		invitation, token, err := sut.accounts.Invite(context.Background(), sut.boss.ID, sut.acme.ID, "jan@acme.example", accounts.Viewer)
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
		invitation, token, err := sut.accounts.Invite(context.Background(), sut.boss.ID, sut.acme.ID, "jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.accounts.WithdrawInvitation(context.Background(), sut.boss.ID, sut.acme.ID, invitation.ID)).To(Succeed())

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
			_, _, err := sut.accounts.Invite(context.Background(), sut.boss.ID, sut.acme.ID, refused.email, refused.role)
			Expect(err).To(MatchError(refused.why))
		}
	})

	It("comes from the server admin only while the organization has no member", func() {
		sut := forLinks()
		eva, err := sut.accounts.UserByEmail(context.Background(), "eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		bolt, err := sut.accounts.CreateOrganization(context.Background(), "Bolt")
		Expect(err).NotTo(HaveOccurred())
		_, own, err := sut.accounts.InviteFirstAdmin(context.Background(), eva.ID, bolt.ID, "eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		first, token, err := sut.accounts.InviteFirstAdmin(context.Background(), eva.ID, bolt.ID, "jan@bolt.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(first.Role).To(Equal(accounts.Admin))
		_, err = sut.Accept(token, jansPassword)
		Expect(err).NotTo(HaveOccurred())

		_, err = sut.Accept(own, evasPassword)
		Expect(err).To(MatchError(accounts.ErrLink))
		_, _, err = sut.accounts.InviteFirstAdmin(context.Background(), eva.ID, bolt.ID, "zoe@bolt.example")
		Expect(err).To(MatchError(accounts.ErrHasAdmin))
		_, _, err = sut.accounts.InviteFirstAdmin(context.Background(), eva.ID, uuid.NewV7(), "zoe")
		Expect(err).To(MatchError(accounts.ErrEmail))
	})

	It("does not let a user in with a password that an admin just replaced", func() {
		sut := forLinks()
		jan := sut.Member("jan@acme.example")
		bolt, bob := sut.Organization("Bolt")
		_, token, err := sut.accounts.Invite(context.Background(), bob.ID, bolt.ID, "jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())
		sut.store.beforeWrite = func() { sut.ReplacePassword(jan) }

		_, err = sut.Accept(token, jansPassword)

		Expect(err).To(MatchError(accounts.ErrLogin))
	})

	It("tells when the store fails", func() {
		sut := forLinks()
		_, token, err := sut.accounts.Invite(context.Background(), sut.boss.ID, sut.acme.ID, "jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())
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
		token, end, err := sut.accounts.NewPasswordLink(context.Background(), sut.boss.ID, sut.acme.ID, jan.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(end).To(Equal(sut.now.Add(24 * time.Hour)))

		_, err = sut.accounts.SetPassword(context.Background(), token, "short")
		Expect(err).To(MatchError(accounts.ErrPassword))
		Expect(sut.accounts.SetPassword(context.Background(), token, evasPassword)).To(Equal(jan.ID))

		sut.After(10 * time.Minute)
		_, _, err = sut.Session(session)
		Expect(err).To(MatchError(accounts.ErrNoSession))
		_, _, err = sut.LogIn(home, "jan@acme.example", evasPassword)
		Expect(err).NotTo(HaveOccurred())
		_, err = sut.accounts.SetPassword(context.Background(), token, jansPassword)
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("lets nobody in whose login with the old password is under way", func() {
		sut := forLinks()
		jan := sut.Member("jan@acme.example")
		sut.store.beforeWrite = func() { sut.ReplacePassword(jan) }

		_, _, err := sut.LogIn(home, "jan@acme.example", jansPassword)

		Expect(err).To(MatchError(accounts.ErrLogin))
	})

	It("ends after a day", func() {
		sut := forLinks()
		jan := sut.Member("jan@acme.example")
		token, _, err := sut.accounts.NewPasswordLink(context.Background(), sut.boss.ID, sut.acme.ID, jan.ID)
		Expect(err).NotTo(HaveOccurred())

		sut.After(24 * time.Hour)

		_, err = sut.accounts.SetPassword(context.Background(), token, evasPassword)
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("comes from an organization only for its own member, and from the command line for anyone", func() {
		sut := forLinks()
		_, _, err := sut.accounts.NewPasswordLink(context.Background(), sut.boss.ID, sut.acme.ID, uuid.NewV7())
		Expect(err).To(MatchError(accounts.ErrNotFound))

		eva, token, err := sut.accounts.NewPasswordLinkOfAnyone(context.Background(), "Eva@acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.accounts.SetPassword(context.Background(), token, jansPassword)).To(Equal(eva.ID))
		_, _, err = sut.accounts.NewPasswordLinkOfAnyone(context.Background(), "nobody@acme.example")
		Expect(err).To(MatchError(accounts.ErrNotFound))
		sut.store.down = "KeepPasswordLinkOfAnyone"
		_, _, err = sut.accounts.NewPasswordLinkOfAnyone(context.Background(), "eva@acme.example")
		Expect(err).To(MatchError(errDown))
	})
})

var _ = Describe("A member", func() {
	It("gets a role there is, or is removed", func() {
		sut := forLinks()
		jan := sut.Member("jan@acme.example")

		Expect(sut.accounts.ChangeRole(context.Background(), sut.boss.ID, sut.acme.ID, jan.ID, "owner")).To(MatchError(accounts.ErrRole))
		Expect(sut.accounts.ChangeRole(context.Background(), sut.boss.ID, sut.acme.ID, jan.ID, accounts.Viewer)).To(Succeed())
		Expect(sut.accounts.RemoveMember(context.Background(), sut.boss.ID, sut.acme.ID, sut.boss.ID)).To(MatchError(accounts.ErrLastAdmin))
		Expect(sut.accounts.RemoveMember(context.Background(), sut.boss.ID, sut.acme.ID, jan.ID)).To(Succeed())

		Expect(sut.accounts.Members(context.Background(), sut.acme.ID)).To(Equal([]accounts.Member{{User: sut.boss, Role: accounts.Admin}}))
		Expect(sut.accounts.Organizations(context.Background())).To(Equal([]accounts.Organization{sut.acme}))
	})
})

// linksSUT is loginsSUT with the server admin Eva and the organization Acme
// with its admin, the boss.
type linksSUT struct {
	loginsSUT

	acme accounts.Organization
	boss accounts.User
}

func forLinks() linksSUT {
	sut := linksSUT{loginsSUT: forLoginsOfEva()}
	sut.acme, sut.boss = sut.Organization("Acme")
	return sut
}

// Organization makes one, with an admin who has no password.
func (s linksSUT) Organization(name string) (accounts.Organization, accounts.User) {
	organization, err := s.accounts.CreateOrganization(context.Background(), name)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	boss, err := s.accounts.CreateUser(context.Background(), "boss@"+name+".example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.accounts.AddMember(context.Background(), organization.ID, boss.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	return organization, boss
}

// Member joins Acme as an admin, with Jan's password.
func (s linksSUT) Member(email string) accounts.User {
	_, token, err := s.accounts.Invite(context.Background(), s.boss.ID, s.acme.ID, email, accounts.Admin)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	user, err := s.Accept(token, jansPassword)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return user
}

// RoleOf is the user's role in the organization, empty when they are no member.
func (s linksSUT) RoleOf(user accounts.User, organization accounts.Organization) accounts.Role {
	memberships, err := s.accounts.Memberships(context.Background(), user.ID)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	for _, membership := range memberships {
		if membership.Organization.ID == organization.ID {
			return membership.Role
		}
	}
	return ""
}

// ReplacePassword gives a member of Acme Eva's password.
func (s linksSUT) ReplacePassword(user accounts.User) {
	token, _, err := s.accounts.NewPasswordLink(context.Background(), s.boss.ID, s.acme.ID, user.ID)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, err = s.accounts.SetPassword(context.Background(), token, evasPassword)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

func (s linksSUT) Accept(token, password string) (accounts.User, error) {
	user, _, err := s.accounts.AcceptInvitation(context.Background(), netip.MustParseAddr(home), token, password)
	return user, err
}

func (s *frailStore) AcceptInvitation(ctx context.Context, token accounts.Hash, user accounts.User, passwordHash string, isNew bool, now time.Time) error {
	s.runBefore()
	return s.Store.AcceptInvitation(ctx, token, user, passwordHash, isNew, now)
}

func (s *frailStore) KeepPasswordLinkOfAnyone(ctx context.Context, user uuid.UUID, token accounts.Hash, end time.Time) error {
	return cmp.Or(s.fails("KeepPasswordLinkOfAnyone"), s.Store.KeepPasswordLinkOfAnyone(ctx, user, token, end))
}

func (s *frailStore) UserByEmail(ctx context.Context, email string) (accounts.User, error) {
	user, err := s.Store.UserByEmail(ctx, email)
	return user, cmp.Or(s.fails("UserByEmail"), err)
}
