package storetest

import (
	"context"
	"fmt"
	"slices"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
)

// KeepsMembers are the tests of what every accounts.Store does so that an
// organization can look after its members.
func KeepsMembers(empty func() accounts.Store) {
	It("lists all organizations, in the order of their name", func() {
		sut := forStore(empty())
		Expect(sut.Organizations(context.Background())).To(Equal([]accounts.Organization{}))
		bolt, small, acme := sut.Organization("Bolt"), sut.Organization("acme"), sut.Organization("Acme")

		Expect(sut.Organizations(context.Background())).To(Equal([]accounts.Organization{acme, bolt, small}))
	})

	It("tells a member's role in one organization, and nobody else's", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		eva := sut.User("eva@acme.example")
		sut.Join(acme, eva, accounts.Viewer)

		Expect(sut.Role(context.Background(), acme.ID, eva.ID)).To(Equal(accounts.Viewer))
		for _, organization := range []uuid.UUID{bolt.ID, uuid.NewV7()} {
			_, err := sut.Role(context.Background(), organization, eva.ID)
			Expect(err).To(MatchError(accounts.ErrNotFound))
		}
	})

	It("changes a member's role in one organization, and ends their sessions alone", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		eva, jan := sut.User("eva@acme.example"), sut.User("jan@acme.example")
		sut.Join(acme, eva, accounts.Admin)
		sut.Join(acme, jan, accounts.Viewer)
		sut.Join(bolt, jan, accounts.Viewer)
		sut.Session(eva, "eva")
		sut.Session(jan, "jan")
		sut.Session(jan, "jan elsewhere")

		Expect(sut.ChangeRole(context.Background(), acme.ID, jan.ID, accounts.Admin)).To(Succeed())

		Expect(sut.Role(context.Background(), acme.ID, jan.ID)).To(Equal(accounts.Admin))
		Expect(sut.Role(context.Background(), bolt.ID, jan.ID)).To(Equal(accounts.Viewer))
		Expect(sut.LoggedIn("eva", "jan", "jan elsewhere")).To(Equal([]string{"eva"}))
	})

	It("removes a member from one organization, with their sessions and their password link", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		eva, jan := sut.User("eva@acme.example"), sut.User("jan@acme.example")
		sut.Join(acme, eva, accounts.Admin)
		sut.Join(acme, jan, accounts.Viewer)
		sut.Join(bolt, jan, accounts.Viewer)
		sut.Session(eva, "eva")
		sut.Session(jan, "jan")
		sut.PasswordLink(eva, "eva's link")
		sut.PasswordLink(jan, "jan's link")

		Expect(sut.RemoveMember(context.Background(), acme.ID, jan.ID)).To(Succeed())

		Expect(sut.Members(acme.ID)).To(Equal([]accounts.Member{{User: eva, Role: accounts.Admin}}))
		Expect(sut.Members(bolt.ID)).To(Equal([]accounts.Member{{User: jan, Role: accounts.Viewer}}))
		Expect(sut.UserByEmail("jan@acme.example")).To(Equal(jan))
		Expect(sut.LoggedIn("eva", "jan")).To(Equal([]string{"eva"}))
		Expect(sut.CheckPasswordLink(context.Background(), hash("eva's link"), noon())).To(Succeed())
		Expect(sut.CheckPasswordLink(context.Background(), hash("jan's link"), noon())).To(MatchError(accounts.ErrLink))
	})

	It("keeps the last admin of an organization", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		eva, jan := sut.User("eva@acme.example"), sut.User("jan@acme.example")
		sut.Join(acme, eva, accounts.Admin)
		sut.Join(acme, jan, accounts.Viewer)
		sut.Join(bolt, jan, accounts.Admin)
		sut.Session(eva, "eva")

		Expect(sut.ChangeRole(context.Background(), acme.ID, eva.ID, accounts.Viewer)).To(MatchError(accounts.ErrLastAdmin))
		Expect(sut.RemoveMember(context.Background(), acme.ID, eva.ID)).To(MatchError(accounts.ErrLastAdmin))
		Expect(sut.LoggedIn("eva")).To(Equal([]string{"eva"}))
		Expect(sut.ChangeRole(context.Background(), acme.ID, eva.ID, accounts.Admin)).To(Succeed())
		Expect(sut.ChangeRole(context.Background(), acme.ID, jan.ID, accounts.Admin)).To(Succeed())
		Expect(sut.RemoveMember(context.Background(), acme.ID, eva.ID)).To(Succeed())
	})

	It("keeps one admin when all of them leave at once", func() {
		sut := forStore(empty())
		acme := sut.Organization("Acme")
		admins := make([]accounts.User, 10)
		for i := range admins {
			admins[i] = sut.User(fmt.Sprintf("eva%d@acme.example", i))
			sut.Join(acme, admins[i], accounts.Admin)
		}

		results := tenAtOnce(func(i int) error { return sut.RemoveMember(context.Background(), acme.ID, admins[i].ID) })

		Expect(results).To(ContainElement(MatchError(accounts.ErrLastAdmin)))
		Expect(results).To(ContainElements(slices.Repeat([]any{Succeed()}, 9)))
	})

	It("changes and removes nobody who is no member", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		jan := sut.User("jan@bolt.example")
		sut.Join(bolt, jan, accounts.Admin)

		for _, organization := range []uuid.UUID{acme.ID, uuid.NewV7()} {
			Expect(sut.ChangeRole(context.Background(), organization, jan.ID, accounts.Viewer)).To(MatchError(accounts.ErrNotFound))
			Expect(sut.RemoveMember(context.Background(), organization, jan.ID)).To(MatchError(accounts.ErrNotFound))
		}
	})
}

// KeepsLinks are the tests of what every accounts.Store does with invitations
// and password links.
func KeepsLinks(empty func() accounts.Store) {
	It("gives back an invitation until it ends", func() {
		sut := forStore(empty())
		acme := sut.Organization("Acme")
		invitation := sut.Invitation(acme, "eva@acme.example", "token")
		end := invitation.EndsAt

		Expect(sut.InvitationByToken(context.Background(), hash("token"), end.Add(-time.Second))).To(Equal(invitation))
		Expect(sut.Invitations(context.Background(), acme.ID, end.Add(-time.Second))).To(Equal([]accounts.Invitation{invitation}))
		_, err := sut.InvitationByToken(context.Background(), hash("token"), end)
		Expect(err).To(MatchError(accounts.ErrLink))
		_, err = sut.InvitationByToken(context.Background(), hash("other"), noon())
		Expect(err).To(MatchError(accounts.ErrLink))
		Expect(sut.Invitations(context.Background(), acme.ID, end)).To(Equal([]accounts.Invitation{}))
	})

	It("lists the invitations of one organization alone, in the order of their email", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		zoe := sut.Invitation(acme, "zoe@acme.example", "zoe")
		eva := sut.Invitation(acme, "eva@acme.example", "eva")
		sut.Invitation(bolt, "eva@acme.example", "eva at Bolt")

		Expect(sut.Invitations(context.Background(), acme.ID, noon())).To(Equal([]accounts.Invitation{eva, zoe}))
	})

	It("puts a new invitation in place of the one before", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		sut.Invitation(acme, "eva@acme.example", "first")
		other := sut.Invitation(bolt, "eva@acme.example", "eva at Bolt")
		second := sut.Invitation(acme, "eva@acme.example", "second")

		_, err := sut.InvitationByToken(context.Background(), hash("first"), noon())
		Expect(err).To(MatchError(accounts.ErrLink))
		Expect(sut.InvitationByToken(context.Background(), hash("second"), noon())).To(Equal(second))
		Expect(sut.InvitationByToken(context.Background(), hash("eva at Bolt"), noon())).To(Equal(other))
	})

	It("deletes the invitations that ended when another is made", func() {
		sut := forStore(empty())
		acme := sut.Organization("Acme")
		old := sut.Invitation(acme, "eva@acme.example", "eva")

		Expect(sut.AddInvitation(context.Background(), newInvitation(acme, "jan@acme.example"), hash("jan"), old.EndsAt)).To(Succeed())

		// Asked for at an earlier time, one that is still kept would be found.
		_, err := sut.InvitationByToken(context.Background(), hash("eva"), noon())
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("invites no member again, and nobody to an organization it does not have", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		sut.Join(acme, sut.User("eva@acme.example"), accounts.Viewer)

		Expect(sut.AddInvitation(context.Background(), newInvitation(acme, "eva@acme.example"), hash("token"), noon())).
			To(MatchError(accounts.ErrAlreadyMember))
		Expect(sut.AddInvitation(context.Background(), newInvitation(bolt, "eva@acme.example"), hash("token"), noon())).To(Succeed())
		Expect(sut.AddInvitation(context.Background(), newInvitation(newOrganization("None"), "eva@acme.example"), hash("other"), noon())).
			To(MatchError(accounts.ErrNotFound))
	})

	It("deletes an invitation of the organization that made it", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		eva := sut.Invitation(acme, "eva@acme.example", "eva")
		jan := sut.Invitation(acme, "jan@acme.example", "jan")

		Expect(sut.DeleteInvitation(context.Background(), bolt.ID, eva.ID)).To(MatchError(accounts.ErrNotFound))
		Expect(sut.DeleteInvitation(context.Background(), acme.ID, eva.ID)).To(Succeed())
		Expect(sut.DeleteInvitation(context.Background(), acme.ID, eva.ID)).To(MatchError(accounts.ErrNotFound))

		Expect(sut.Invitations(context.Background(), acme.ID, noon())).To(Equal([]accounts.Invitation{jan}))
	})

	It("makes a new user a member with an invitation, once", func() {
		sut := forStore(empty())
		acme := sut.Organization("Acme")
		sut.Invitation(acme, "eva@acme.example", "token")
		eva := newUser("eva@acme.example")

		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "hash", noon())).To(Succeed())

		Expect(sut.Members(acme.ID)).To(Equal([]accounts.Member{{User: eva, Role: accounts.Viewer}}))
		_, kept, err := sut.PasswordHash(context.Background(), "eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(kept).To(Equal("hash"))
		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "hash", noon())).To(MatchError(accounts.ErrLink))
	})

	It("makes a user who has an account a member, and deletes their password link", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		eva, jan := sut.User("eva@acme.example"), sut.User("jan@acme.example")
		sut.Join(acme, eva, accounts.Viewer)
		sut.PasswordLink(eva, "eva's link")
		sut.PasswordLink(jan, "jan's link")
		sut.Invitation(bolt, "eva@acme.example", "token")

		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "", noon())).To(Succeed())

		Expect(sut.Members(bolt.ID)).To(Equal([]accounts.Member{{User: eva, Role: accounts.Viewer}}))
		Expect(sut.CheckPasswordLink(context.Background(), hash("eva's link"), noon())).To(MatchError(accounts.ErrLink))
		Expect(sut.CheckPasswordLink(context.Background(), hash("jan's link"), noon())).To(Succeed())
	})

	It("adds nobody with an invitation that cannot be accepted, and keeps it", func() {
		sut := forStore(empty())
		acme := sut.Organization("Acme")
		invitation := sut.Invitation(acme, "eva@acme.example", "token")
		eva := newUser("eva@acme.example")
		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "hash", invitation.EndsAt)).To(MatchError(accounts.ErrLink))
		_, err := sut.UserByEmail("eva@acme.example")
		Expect(err).To(MatchError(accounts.ErrNotFound))

		eva = sut.User("eva@acme.example")
		Expect(sut.AcceptInvitation(context.Background(), hash("token"), newUser("eva@acme.example"), "hash", noon())).To(MatchError(accounts.ErrEmailTaken))
		sut.Join(acme, eva, accounts.Admin)
		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "", noon())).To(MatchError(accounts.ErrAlreadyMember))

		Expect(sut.InvitationByToken(context.Background(), hash("token"), noon())).To(Equal(invitation))
		Expect(sut.Members(acme.ID)).To(Equal([]accounts.Member{{User: eva, Role: accounts.Admin}}))
	})

	It("lets one of many who accept an invitation at once join", func() {
		sut := forStore(empty())
		sut.Invitation(sut.Organization("Acme"), "eva@acme.example", "token")

		results := tenAtOnce(func(int) error {
			return sut.AcceptInvitation(context.Background(), hash("token"), newUser("eva@acme.example"), "hash", noon())
		})

		Expect(results).To(ContainElement(Succeed()))
		Expect(results).To(ContainElements(slices.Repeat([]any{MatchError(accounts.ErrLink)}, 9)))
	})

	It("sets a password with a link once, and ends the user's sessions alone", func() {
		sut := forStore(empty())
		eva, jan := sut.User("eva@acme.example"), sut.User("jan@acme.example")
		sut.Session(eva, "eva")
		sut.Session(jan, "jan")
		sut.PasswordLink(eva, "token")

		Expect(sut.SetPassword(context.Background(), hash("token"), "new hash", noon())).To(Equal(eva.ID))

		_, kept, err := sut.PasswordHash(context.Background(), "eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(kept).To(Equal("new hash"))
		_, others, err := sut.PasswordHash(context.Background(), "jan@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(others).To(BeEmpty())
		Expect(sut.LoggedIn("eva", "jan")).To(Equal([]string{"jan"}))
		_, err = sut.SetPassword(context.Background(), hash("token"), "other hash", noon())
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("takes a password link until it ends, and only the last one", func() {
		sut := forStore(empty())
		eva := sut.User("eva@acme.example")
		sut.PasswordLink(eva, "first")
		end := sut.PasswordLink(eva, "second")

		Expect(sut.CheckPasswordLink(context.Background(), hash("first"), noon())).To(MatchError(accounts.ErrLink))
		Expect(sut.CheckPasswordLink(context.Background(), hash("second"), end.Add(-time.Second))).To(Succeed())
		Expect(sut.CheckPasswordLink(context.Background(), hash("second"), end)).To(MatchError(accounts.ErrLink))
		_, err := sut.SetPassword(context.Background(), hash("second"), "hash", end)
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("keeps an organization's password link only for a member who is in no other", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		eva, jan, zoe := sut.User("eva@acme.example"), sut.User("jan@acme.example"), sut.User("zoe@bolt.example")
		sut.Join(acme, eva, accounts.Viewer)
		sut.Join(acme, jan, accounts.Viewer)
		sut.Join(bolt, jan, accounts.Viewer)
		sut.Join(bolt, zoe, accounts.Viewer)
		admin, err := sut.AddServerAdmin("admin@acme.example")
		Expect(err).NotTo(HaveOccurred())
		sut.Join(acme, admin, accounts.Admin)
		keep := func(user accounts.User) error {
			return sut.KeepPasswordLink(context.Background(), acme.ID, user.ID, hash(user.Email), noon().Add(time.Hour))
		}

		Expect(keep(eva)).To(Succeed())
		Expect(keep(jan)).To(MatchError(accounts.ErrNotAlone))
		Expect(keep(admin)).To(MatchError(accounts.ErrNotAlone))
		Expect(keep(zoe)).To(MatchError(accounts.ErrNotFound))
		Expect(sut.CheckPasswordLink(context.Background(), hash("eva@acme.example"), noon())).To(Succeed())
		Expect(sut.CheckPasswordLink(context.Background(), hash("jan@acme.example"), noon())).To(MatchError(accounts.ErrLink))
	})
}

func newInvitation(organization accounts.Organization, email string) accounts.Invitation {
	return accounts.Invitation{ID: uuid.NewV7(), Organization: organization, Email: email, Role: accounts.Viewer, EndsAt: noon().Add(time.Hour)}
}

// Invitation stores an invitation the test only needs to be there.
func (s storeSUT) Invitation(organization accounts.Organization, email, token string) accounts.Invitation {
	invitation := newInvitation(organization, email)
	Expect(s.AddInvitation(context.Background(), invitation, hash(token), noon())).WithOffset(1).To(Succeed())
	return invitation
}

// PasswordLink stores a link the test only needs to be there, and gives its
// end.
func (s storeSUT) PasswordLink(user accounts.User, token string) time.Time {
	end := noon().Add(time.Hour)
	Expect(s.KeepPasswordLink(context.Background(), uuid.Nil(), user.ID, hash(token), end)).WithOffset(1).To(Succeed())
	return end
}

// LoggedIn are those of the tokens that have a session.
func (s storeSUT) LoggedIn(tokens ...string) []string {
	return slices.DeleteFunc(tokens, func(token string) bool {
		_, err := s.SessionByToken(context.Background(), hash(token))
		return err != nil
	})
}
