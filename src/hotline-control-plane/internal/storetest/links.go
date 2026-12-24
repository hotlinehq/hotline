package storetest

import (
	"context"
	"fmt"
	"slices"
	"strings"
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

	It("tells the role of who is logged in, in one organization, until the session is over", func() {
		sut := forStore(empty())
		acme, bolt := sut.Organization("Acme"), sut.Organization("Bolt")
		eva, jan := sut.User("eva@acme.example"), sut.User("jan@acme.example")
		sut.Join(acme, eva, accounts.Viewer)
		sut.Join(acme, jan, accounts.Admin)
		sut.Session(eva, "eva")
		sut.Session(eva, "eva elsewhere")
		sut.Session(jan, "jan")

		Expect(sut.Role("eva", acme.ID)).To(Equal(accounts.Viewer))
		Expect(sut.Role("jan", acme.ID)).To(Equal(accounts.Admin))
		for _, organization := range []uuid.UUID{bolt.ID, uuid.NewV7()} {
			_, err := sut.Role("eva", organization)
			Expect(err).To(MatchError(accounts.ErrNotFound))
		}
		Expect(sut.DeleteSession(context.Background(), idOf("eva"))).To(Succeed())
		_, err := sut.Role("eva", acme.ID)
		Expect(err).To(MatchError(accounts.ErrNoSession))
		Expect(sut.Role("eva elsewhere", acme.ID)).To(Equal(accounts.Viewer))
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

		Expect(sut.ChangeRole(context.Background(), eva.ID, acme.ID, jan.ID, accounts.Admin)).To(Succeed())

		Expect(sut.LoggedIn("eva", "jan", "jan elsewhere")).To(Equal([]string{"eva"}))
		Expect(sut.Memberships(jan.ID)).To(HaveExactElements(HaveField("Role", accounts.Admin), HaveField("Role", accounts.Viewer)))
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

		Expect(sut.RemoveMember(context.Background(), eva.ID, acme.ID, jan.ID)).To(Succeed())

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

		Expect(sut.ChangeRole(context.Background(), eva.ID, acme.ID, eva.ID, accounts.Viewer)).To(MatchError(accounts.ErrLastAdmin))
		Expect(sut.RemoveMember(context.Background(), eva.ID, acme.ID, eva.ID)).To(MatchError(accounts.ErrLastAdmin))
		Expect(sut.LoggedIn("eva")).To(Equal([]string{"eva"}))
		Expect(sut.ChangeRole(context.Background(), eva.ID, acme.ID, eva.ID, accounts.Admin)).To(Succeed())
		Expect(sut.ChangeRole(context.Background(), eva.ID, acme.ID, jan.ID, accounts.Admin)).To(Succeed())
		Expect(sut.RemoveMember(context.Background(), eva.ID, acme.ID, eva.ID)).To(Succeed())
	})

	It("keeps one admin when all of them leave at once", func() {
		sut := forStore(empty())
		acme := sut.Organization("Acme")
		admins := make([]accounts.User, 10)
		for i := range admins {
			admins[i] = sut.User(fmt.Sprintf("eva%d@acme.example", i))
			sut.Join(acme, admins[i], accounts.Admin)
		}

		results := tenAtOnce(func(i int) error { return sut.RemoveMember(context.Background(), admins[i].ID, acme.ID, admins[i].ID) })

		Expect(results).To(ContainElement(MatchError(accounts.ErrLastAdmin)))
		Expect(results).To(ContainElements(slices.Repeat([]any{Succeed()}, 9)))
	})

	It("changes and removes nobody who is no member", func() {
		sut := forStore(empty())
		acme, eva := sut.Company("Acme")
		_, jan := sut.Company("Bolt")

		Expect(sut.ChangeRole(context.Background(), eva.ID, acme.ID, jan.ID, accounts.Viewer)).To(MatchError(accounts.ErrNotFound))
		Expect(sut.RemoveMember(context.Background(), eva.ID, acme.ID, jan.ID)).To(MatchError(accounts.ErrNotFound))
	})

	It("takes a change of an organization from its own admin alone", func() {
		sut := forStore(empty())
		acme, eva := sut.Company("Acme")
		_, outsider := sut.Company("Bolt")
		viewer := sut.User("zoe@acme.example")
		sut.Join(acme, viewer, accounts.Viewer)
		invitation := sut.Invitation(acme, eva, "jan@acme.example", "jan")
		changes := func(by accounts.User, organization uuid.UUID) []error {
			second := newInvitation(accounts.Organization{ID: organization}, by, "kim@acme.example")
			return []error{
				sut.ChangeRole(context.Background(), by.ID, organization, viewer.ID, accounts.Admin),
				sut.RemoveMember(context.Background(), by.ID, organization, viewer.ID),
				sut.AddInvitation(context.Background(), second, hash("kim"), noon()),
				sut.DeleteInvitation(context.Background(), by.ID, organization, invitation.ID),
				sut.KeepPasswordLink(context.Background(), by.ID, organization, viewer.ID, hash("zoe"), invitation.EndsAt),
			}
		}

		Expect(changes(viewer, acme.ID)).To(HaveEach(MatchError(accounts.ErrNotAdmin)))
		Expect(changes(outsider, acme.ID)).To(HaveEach(MatchError(accounts.ErrNotFound)))
		Expect(changes(eva, uuid.NewV7())).To(HaveEach(MatchError(accounts.ErrNotFound)))

		Expect(sut.Members(acme.ID)).To(Equal([]accounts.Member{{User: eva, Role: accounts.Admin}, {User: viewer, Role: accounts.Viewer}}))
		Expect(sut.Invitations(context.Background(), acme.ID, noon())).To(Equal([]accounts.Invitation{invitation}))
		Expect(sut.CheckPasswordLink(context.Background(), hash("zoe"), noon())).To(MatchError(accounts.ErrLink))
	})

	DescribeTable("ends what an admin made in the organization once they are none, and nothing else",
		func(leave func(sut storeSUT, by, organization, user uuid.UUID) error) {
			sut := forStore(empty())
			acme, eva := sut.Company("Acme")
			bolt, _ := sut.Company("Bolt")
			mal, jan, zoe, kim := sut.User("mal@acme.example"), sut.User("jan@acme.example"), sut.User("zoe@acme.example"), sut.User("kim@bolt.example")
			sut.Join(acme, mal, accounts.Admin)
			sut.Join(bolt, mal, accounts.Admin)
			sut.Join(acme, jan, accounts.Viewer)
			sut.Join(acme, zoe, accounts.Viewer)
			sut.Join(bolt, kim, accounts.Viewer)
			sut.Invitation(acme, mal, "mal2@acme.example", "mal's")
			sut.Invitation(acme, eva, "lea@acme.example", "eva's")
			sut.Invitation(bolt, mal, "mal2@acme.example", "mal's at Bolt")
			end := noon().Add(time.Hour)
			Expect(sut.KeepPasswordLink(context.Background(), mal.ID, acme.ID, jan.ID, hash("mal's for Jan"), end)).To(Succeed())
			Expect(sut.KeepPasswordLink(context.Background(), eva.ID, acme.ID, zoe.ID, hash("eva's for Zoe"), end)).To(Succeed())
			Expect(sut.KeepPasswordLink(context.Background(), mal.ID, bolt.ID, kim.ID, hash("mal's for Kim"), end)).To(Succeed())

			Expect(leave(sut, eva.ID, acme.ID, mal.ID)).To(Succeed())

			invited := func(token string) error {
				_, err := sut.InvitationByToken(context.Background(), hash(token), noon())
				return err
			}
			Expect(invited("mal's")).To(MatchError(accounts.ErrLink))
			Expect(invited("eva's")).To(Succeed())
			Expect(invited("mal's at Bolt")).To(Succeed())
			Expect(sut.CheckPasswordLink(context.Background(), hash("mal's for Jan"), noon())).To(MatchError(accounts.ErrLink))
			Expect(sut.CheckPasswordLink(context.Background(), hash("eva's for Zoe"), noon())).To(Succeed())
			Expect(sut.CheckPasswordLink(context.Background(), hash("mal's for Kim"), noon())).To(Succeed())
		},
		Entry("removed", func(sut storeSUT, by, organization, user uuid.UUID) error {
			return sut.RemoveMember(context.Background(), by, organization, user)
		}),
		Entry("made a viewer", func(sut storeSUT, by, organization, user uuid.UUID) error {
			return sut.ChangeRole(context.Background(), by, organization, user, accounts.Viewer)
		}),
	)
}

// KeepsLinks are the tests of what every accounts.Store does with invitations
// and password links.
func KeepsLinks(empty func() accounts.Store) {
	It("gives back an invitation until it ends", func() {
		sut := forStore(empty())
		acme, boss := sut.Company("Acme")
		invitation := sut.Invitation(acme, boss, "eva@acme.example", "token")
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
		acme, boss := sut.Company("Acme")
		bolt, boltsBoss := sut.Company("Bolt")
		zoe := sut.Invitation(acme, boss, "zoe@acme.example", "zoe")
		eva := sut.Invitation(acme, boss, "eva@acme.example", "eva")
		sut.Invitation(bolt, boltsBoss, "eva@acme.example", "eva at Bolt")

		Expect(sut.Invitations(context.Background(), acme.ID, noon())).To(Equal([]accounts.Invitation{eva, zoe}))
	})

	It("puts a new invitation in place of the one before", func() {
		sut := forStore(empty())
		acme, boss := sut.Company("Acme")
		bolt, boltsBoss := sut.Company("Bolt")
		sut.Invitation(acme, boss, "eva@acme.example", "first")
		other := sut.Invitation(bolt, boltsBoss, "eva@acme.example", "eva at Bolt")
		second := sut.Invitation(acme, boss, "eva@acme.example", "second")

		_, err := sut.InvitationByToken(context.Background(), hash("first"), noon())
		Expect(err).To(MatchError(accounts.ErrLink))
		Expect(sut.InvitationByToken(context.Background(), hash("second"), noon())).To(Equal(second))
		Expect(sut.InvitationByToken(context.Background(), hash("eva at Bolt"), noon())).To(Equal(other))
	})

	It("deletes the invitations that ended when another is made", func() {
		sut := forStore(empty())
		acme, boss := sut.Company("Acme")
		old := sut.Invitation(acme, boss, "eva@acme.example", "eva")

		Expect(sut.AddInvitation(context.Background(), newInvitation(acme, boss, "jan@acme.example"), hash("jan"), old.EndsAt)).To(Succeed())

		// Asked for at an earlier time, one that is still kept would be found.
		_, err := sut.InvitationByToken(context.Background(), hash("eva"), noon())
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("invites no member again", func() {
		sut := forStore(empty())
		acme, boss := sut.Company("Acme")
		bolt, boltsBoss := sut.Company("Bolt")
		sut.Join(acme, sut.User("eva@acme.example"), accounts.Viewer)

		Expect(sut.AddInvitation(context.Background(), newInvitation(acme, boss, "eva@acme.example"), hash("token"), noon())).
			To(MatchError(accounts.ErrAlreadyMember))
		Expect(sut.AddInvitation(context.Background(), newInvitation(bolt, boltsBoss, "eva@acme.example"), hash("token"), noon())).To(Succeed())
	})

	It("deletes an invitation of the organization that made it", func() {
		sut := forStore(empty())
		acme, boss := sut.Company("Acme")
		bolt, boltsBoss := sut.Company("Bolt")
		eva := sut.Invitation(acme, boss, "eva@acme.example", "eva")
		jan := sut.Invitation(acme, boss, "jan@acme.example", "jan")

		Expect(sut.DeleteInvitation(context.Background(), boltsBoss.ID, bolt.ID, eva.ID)).To(MatchError(accounts.ErrNotFound))
		Expect(sut.DeleteInvitation(context.Background(), boss.ID, acme.ID, eva.ID)).To(Succeed())
		Expect(sut.DeleteInvitation(context.Background(), boss.ID, acme.ID, eva.ID)).To(MatchError(accounts.ErrNotFound))

		Expect(sut.Invitations(context.Background(), acme.ID, noon())).To(Equal([]accounts.Invitation{jan}))
	})

	It("makes a new user a member with an invitation, once", func() {
		sut := forStore(empty())
		acme, boss := sut.Company("Acme")
		sut.Invitation(acme, boss, "eva@acme.example", "token")
		eva := newUser("eva@acme.example")

		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "hash", true, noon())).To(Succeed())

		Expect(sut.Members(acme.ID)).To(Equal([]accounts.Member{{User: boss, Role: accounts.Admin}, {User: eva, Role: accounts.Viewer}}))
		_, kept, err := sut.PasswordHash(context.Background(), "eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(kept).To(Equal("hash"))
		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "hash", true, noon())).To(MatchError(accounts.ErrLink))
	})

	It("makes a user who has an account a member, and deletes their password link", func() {
		sut := forStore(empty())
		acme := sut.Organization("Acme")
		bolt, boltsBoss := sut.Company("Bolt")
		eva, jan := sut.User("eva@acme.example"), sut.User("jan@acme.example")
		sut.Join(acme, eva, accounts.Viewer)
		sut.PasswordLink(eva, "eva's link")
		sut.PasswordLink(jan, "jan's link")
		sut.Invitation(bolt, boltsBoss, "eva@acme.example", "token")

		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "", false, noon())).To(Succeed())

		Expect(sut.Members(bolt.ID)).To(Equal([]accounts.Member{{User: boltsBoss, Role: accounts.Admin}, {User: eva, Role: accounts.Viewer}}))
		Expect(sut.CheckPasswordLink(context.Background(), hash("eva's link"), noon())).To(MatchError(accounts.ErrLink))
		Expect(sut.CheckPasswordLink(context.Background(), hash("jan's link"), noon())).To(Succeed())
	})

	It("adds nobody with an invitation that cannot be accepted, and keeps it", func() {
		sut := forStore(empty())
		acme, boss := sut.Company("Acme")
		invitation := sut.Invitation(acme, boss, "eva@acme.example", "token")
		eva := newUser("eva@acme.example")
		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "hash", true, invitation.EndsAt)).To(MatchError(accounts.ErrLink))
		_, err := sut.UserByEmail("eva@acme.example")
		Expect(err).To(MatchError(accounts.ErrNotFound))

		eva = sut.User("eva@acme.example")
		Expect(sut.AcceptInvitation(context.Background(), hash("token"), newUser("eva@acme.example"), "hash", true, noon())).To(MatchError(accounts.ErrEmailTaken))
		sut.Join(acme, eva, accounts.Admin)
		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "", false, noon())).To(MatchError(accounts.ErrAlreadyMember))

		Expect(sut.InvitationByToken(context.Background(), hash("token"), noon())).To(Equal(invitation))
		Expect(sut.Members(acme.ID)).To(Equal([]accounts.Member{{User: boss, Role: accounts.Admin}, {User: eva, Role: accounts.Admin}}))
	})

	It("lets a user with an account join only while the password they gave is theirs", func() {
		sut := forStore(empty())
		acme, boss := sut.Company("Acme")
		eva := sut.User("eva@acme.example")
		sut.Invitation(acme, boss, "eva@acme.example", "token")
		sut.PasswordLink(eva, "link")
		_, err := sut.SetPassword(context.Background(), hash("link"), "new hash", noon())
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "hash", false, noon())).To(MatchError(accounts.ErrLogin))

		Expect(sut.AcceptInvitation(context.Background(), hash("token"), eva, "new hash", false, noon())).To(Succeed())
	})

	It("keeps one first invitation, until the organization has a member", func() {
		sut := forStore(empty())
		acme, admin := sut.Organization("Acme"), newUser("admin@acme.example")
		first := func(organization accounts.Organization, email string) error {
			return sut.AddFirstInvitation(context.Background(), newInvitation(organization, admin, email), hash(email))
		}
		Expect(first(newOrganization("None"), "eva@acme.example")).To(MatchError(accounts.ErrNotFound))
		Expect(first(acme, "eva@acme.example")).To(Succeed())
		Expect(first(acme, "jan@acme.example")).To(Succeed())

		_, err := sut.InvitationByToken(context.Background(), hash("eva@acme.example"), noon())
		Expect(err).To(MatchError(accounts.ErrLink))
		Expect(sut.AcceptInvitation(context.Background(), hash("jan@acme.example"), newUser("jan@acme.example"), "hash", true, noon())).To(Succeed())
		Expect(first(acme, "eva@acme.example")).To(MatchError(accounts.ErrHasAdmin))
	})

	It("lets the server admin in as an organization's first admin, until it has a member", func() {
		sut := forStore(empty())
		acme, eva, jan := sut.Organization("Acme"), sut.User("eva@acme.example"), sut.User("jan@acme.example")
		Expect(sut.AddFirstInvitation(context.Background(), newInvitation(acme, eva, "zoe@acme.example"), hash("token"))).To(Succeed())
		Expect(sut.AddFirstAdmin(context.Background(), uuid.NewV7(), eva.ID)).To(MatchError(accounts.ErrNotFound))
		Expect(sut.AddFirstAdmin(context.Background(), acme.ID, uuid.NewV7())).To(MatchError(accounts.ErrNotFound))
		_, err := sut.InvitationByToken(context.Background(), hash("token"), noon())
		Expect(err).NotTo(HaveOccurred(), "a refused change deletes no invitation")

		Expect(sut.AddFirstAdmin(context.Background(), acme.ID, eva.ID)).To(Succeed())

		Expect(sut.Members(acme.ID)).To(Equal([]accounts.Member{{User: eva, Role: accounts.Admin}}))
		_, err = sut.InvitationByToken(context.Background(), hash("token"), noon())
		Expect(err).To(MatchError(accounts.ErrLink))
		Expect(sut.AddFirstAdmin(context.Background(), acme.ID, jan.ID)).To(MatchError(accounts.ErrHasAdmin))
	})

	It("lets one of many who become the first admin at once in", func() {
		sut := forStore(empty())
		acme, eva := sut.Organization("Acme"), sut.User("eva@acme.example")

		results := tenAtOnce(func(int) error { return sut.AddFirstAdmin(context.Background(), acme.ID, eva.ID) })

		Expect(results).To(ContainElement(Succeed()))
		Expect(results).To(ContainElements(slices.Repeat([]any{MatchError(accounts.ErrHasAdmin)}, 9)))
	})

	It("lets one of many who accept an invitation at once join", func() {
		sut := forStore(empty())
		acme, boss := sut.Company("Acme")
		sut.Invitation(acme, boss, "eva@acme.example", "token")

		results := tenAtOnce(func(int) error {
			return sut.AcceptInvitation(context.Background(), hash("token"), newUser("eva@acme.example"), "hash", true, noon())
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
		acme, boss := sut.Company("Acme")
		bolt, _ := sut.Company("Bolt")
		eva, jan, zoe := sut.User("eva@acme.example"), sut.User("jan@acme.example"), sut.User("zoe@bolt.example")
		sut.Join(acme, eva, accounts.Viewer)
		sut.Join(acme, jan, accounts.Viewer)
		sut.Join(bolt, jan, accounts.Viewer)
		sut.Join(bolt, zoe, accounts.Viewer)
		admin, err := sut.AddServerAdmin("server@acme.example")
		Expect(err).NotTo(HaveOccurred())
		sut.Join(acme, admin, accounts.Admin)
		keep := func(user accounts.User) error {
			return sut.KeepPasswordLink(context.Background(), boss.ID, acme.ID, user.ID, hash(user.Email), noon().Add(time.Hour))
		}

		Expect(keep(eva)).To(Succeed())
		Expect(keep(jan)).To(MatchError(accounts.ErrNotAlone))
		Expect(keep(admin)).To(MatchError(accounts.ErrNotAlone))
		Expect(keep(zoe)).To(MatchError(accounts.ErrNotFound))
		Expect(keep(newUser("nobody@acme.example"))).To(MatchError(accounts.ErrNotFound))
		Expect(sut.KeepPasswordLinkOfAnyone(context.Background(), uuid.NewV7(), hash("nobody"), noon())).To(MatchError(accounts.ErrNotFound))
		Expect(sut.CheckPasswordLink(context.Background(), hash("eva@acme.example"), noon())).To(Succeed())
		Expect(sut.CheckPasswordLink(context.Background(), hash("jan@acme.example"), noon())).To(MatchError(accounts.ErrLink))
	})
}

func newInvitation(organization accounts.Organization, by accounts.User, email string) accounts.Invitation {
	return accounts.Invitation{ID: uuid.NewV7(), Organization: organization, Email: email, Role: accounts.Viewer, MadeBy: by.ID, EndsAt: noon().Add(time.Hour)}
}

// Company stores an organization with its first admin, whose email comes
// before the others'.
func (s storeSUT) Company(name string) (accounts.Organization, accounts.User) {
	organization, admin := s.Organization(name), s.User("admin@"+strings.ToLower(name)+".example")
	s.Join(organization, admin, accounts.Admin)
	return organization, admin
}

// Invitation stores an invitation the test only needs to be there.
func (s storeSUT) Invitation(organization accounts.Organization, by accounts.User, email, token string) accounts.Invitation {
	invitation := newInvitation(organization, by, email)
	Expect(s.AddInvitation(context.Background(), invitation, hash(token), noon())).WithOffset(1).To(Succeed())
	return invitation
}

// PasswordLink stores a link the test only needs to be there, and gives its
// end.
func (s storeSUT) PasswordLink(user accounts.User, token string) time.Time {
	end := noon().Add(time.Hour)
	Expect(s.KeepPasswordLinkOfAnyone(context.Background(), user.ID, hash(token), end)).WithOffset(1).To(Succeed())
	return end
}

// Role is that of who has the session that starts with a token.
func (s storeSUT) Role(token string, organization uuid.UUID) (accounts.Role, error) {
	return s.Store.Role(context.Background(), organization, idOf(token))
}

// LoggedIn are those of the tokens whose session is there.
func (s storeSUT) LoggedIn(tokens ...string) []string {
	return slices.DeleteFunc(tokens, func(token string) bool {
		_, err := s.Store.Session(context.Background(), idOf(token))
		return err != nil
	})
}
