package storetest

import (
	"context"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
)

// KeepsLoginServices are the tests of the login services of organizations, and
// of the recovery codes for when one is broken.
func KeepsLoginServices(empty func() accounts.Store) {
	It("keeps the service that is on and one more to try out", func() {
		sut := forLoginServices(empty())
		first := sut.On(sut.acme, sut.eva, "acme")
		sut.Saved(sut.acme, sut.eva, "acme")
		second := sut.Saved(sut.acme, sut.eva, "acme")

		Expect(sut.LoginServices(context.Background(), sut.acme.ID)).To(Equal([]accounts.LoginService{first, second}))
		Expect(sut.LoginServiceNamed(context.Background(), "acme")).To(Equal(first))

		Expect(sut.SwitchOnLoginService(context.Background(), sut.eva.ID, sut.acme.ID, second.ID, nil)).To(Succeed())
		second.IsOn = true
		Expect(sut.LoginServices(context.Background(), sut.acme.ID)).To(Equal([]accounts.LoginService{second}))
	})

	It("finds no service by a name before it is on, nor by one that nobody has", func() {
		sut := forLoginServices(empty())
		sut.Saved(sut.acme, sut.eva, "acme")

		_, err := sut.LoginServiceNamed(context.Background(), "acme")
		Expect(err).To(MatchError(accounts.ErrNoLoginService))
		_, err = sut.LoginServiceNamed(context.Background(), "bolt")
		Expect(err).To(MatchError(accounts.ErrNoLoginService))
		Expect(sut.LoginServices(context.Background(), uuid.NewV7())).To(BeEmpty())
	})

	It("gives a short name to one organization, and keeps it once users log in with it", func() {
		sut := forLoginServices(empty())
		bolt, jan := sut.Company("Bolt")
		sut.Saved(sut.acme, sut.eva, "acme")

		Expect(sut.SaveLoginService(context.Background(), jan.ID, newLoginService(bolt, "acme"))).To(MatchError(accounts.ErrLoginNameTaken))
		sut.On(sut.acme, sut.eva, "acme-inc")
		Expect(sut.SaveLoginService(context.Background(), jan.ID, newLoginService(bolt, "acme"))).To(Succeed(), "it is free again")
		Expect(sut.SaveLoginService(context.Background(), sut.eva.ID, newLoginService(sut.acme, "other"))).To(MatchError(accounts.ErrLoginNameUsed))
	})

	It("does not switch on a service that was saved again, or that is on, or another organization's", func() {
		sut := forLoginServices(empty())
		old, on := sut.Saved(sut.acme, sut.eva, "acme"), sut.On(sut.acme, sut.eva, "acme")
		bolt, jan := sut.Company("Bolt")
		other := sut.Saved(bolt, jan, "bolt")

		for _, id := range []uuid.UUID{old.ID, on.ID, other.ID} {
			Expect(sut.SwitchOnLoginService(context.Background(), sut.eva.ID, sut.acme.ID, id, nil)).To(MatchError(accounts.ErrNotConfirmed))
		}

		Expect(sut.LoginServiceNamed(context.Background(), "acme")).To(Equal(on))
	})

	It("takes a change from the organization's own admin alone", func() {
		sut := forLoginServices(empty())
		_, jan := sut.Company("Bolt")
		viewer := sut.User("zoe@acme.example")
		sut.Join(sut.acme, viewer, accounts.Viewer)
		on := sut.On(sut.acme, sut.eva, "acme")

		for by, why := range map[uuid.UUID]error{viewer.ID: accounts.ErrNotAdmin, jan.ID: accounts.ErrNotFound} {
			Expect(sut.SaveLoginService(context.Background(), by, newLoginService(sut.acme, "acme"))).To(MatchError(why))
			Expect(sut.SwitchOnLoginService(context.Background(), by, sut.acme.ID, on.ID, nil)).To(MatchError(why))
			Expect(sut.ReplaceRecoveryCodes(context.Background(), by, sut.acme.ID, nil)).To(MatchError(why))
		}
	})

	It("knows a member by the one account they have at the service", func() {
		sut := forLoginServices(empty())
		service, jan := sut.On(sut.acme, sut.eva, "acme"), sut.User("jan@acme.example")
		sut.Join(sut.acme, jan, accounts.Viewer)
		connect := func(user accounts.User, account string) error {
			return sut.ConnectToService(context.Background(), service, user.ID, account)
		}

		Expect(connect(sut.eva, "1")).To(Succeed())
		Expect(connect(sut.eva, "2")).To(MatchError(accounts.ErrOtherAccount))
		Expect(connect(jan, "1")).To(MatchError(accounts.ErrOtherAccount))
		Expect(connect(jan, "2")).To(Succeed())
		Expect(connect(sut.User("zoe@acme.example"), "3")).To(MatchError(accounts.ErrNotFound), "she is no member")

		Expect(sut.UserOfService(context.Background(), service, "1")).To(Equal(sut.eva))
		_, err := sut.UserOfService(context.Background(), service, "3")
		Expect(err).To(MatchError(accounts.ErrNotFound))
		service.ClientID = "another"
		_, err = sut.UserOfService(context.Background(), service, "1")
		Expect(err).To(MatchError(accounts.ErrNotFound), "a service may give another client other IDs")
		Expect(connect(sut.eva, "2")).To(Succeed())
	})

	It("forgets the account of a member who is removed", func() {
		sut := forLoginServices(empty())
		service, jan := sut.On(sut.acme, sut.eva, "acme"), sut.User("jan@acme.example")
		sut.Join(sut.acme, jan, accounts.Viewer)
		Expect(sut.ConnectToService(context.Background(), service, jan.ID, "1")).To(Succeed())
		Expect(sut.ConnectToService(context.Background(), service, sut.eva.ID, "2")).To(Succeed())

		Expect(sut.RemoveMember(context.Background(), sut.eva.ID, sut.acme.ID, jan.ID)).To(Succeed())

		_, err := sut.UserOfService(context.Background(), service, "1")
		Expect(err).To(MatchError(accounts.ErrNotFound))
		Expect(sut.UserOfService(context.Background(), service, "2")).To(Equal(sut.eva))
	})

	It("finds the invitation of an email to the organization until it ends", func() {
		sut := forLoginServices(empty())
		bolt, _ := sut.Company("Bolt")
		sut.Invitation(sut.acme, sut.eva, "jan@acme.example", "token")
		find := func(organization accounts.Organization, email string, at time.Time) error {
			_, err := sut.InvitationByEmail(context.Background(), organization.ID, email, at)
			return err
		}

		Expect(sut.InvitationByEmail(context.Background(), sut.acme.ID, "jan@acme.example", noon())).To(Equal(hash("token")))
		Expect(find(sut.acme, "jan@acme.example", noon().Add(time.Hour))).To(MatchError(accounts.ErrLink))
		Expect(find(sut.acme, "zoe@acme.example", noon())).To(MatchError(accounts.ErrLink))
		Expect(find(bolt, "jan@acme.example", noon())).To(MatchError(accounts.ErrLink))
	})

	It("keeps apart what a session of one organization opens, and any other", func() {
		sut := forLoginServices(empty())
		bolt, _ := sut.Company("Bolt")
		sut.Join(bolt, sut.eva, accounts.Viewer)
		sut.Session(sut.eva, "everywhere")
		Expect(sut.Role("everywhere", sut.acme.ID)).To(Equal(accounts.Admin), "before the service is on")

		service := sut.On(sut.acme, sut.eva, "acme")
		here := sut.SessionHere(service, sut.eva, "here")

		Expect(sut.Role("here", sut.acme.ID)).To(Equal(accounts.Admin))
		_, err := sut.Role("here", bolt.ID)
		Expect(err).To(MatchError(accounts.ErrNotFound))
		_, err = sut.Role("everywhere", sut.acme.ID)
		Expect(err).To(MatchError(accounts.ErrOwnLogin))
		Expect(sut.Role("everywhere", bolt.ID)).To(Equal(accounts.Viewer))
		Expect(sut.Store.Session(context.Background(), here.Caller.Session)).To(Equal(here))
		Expect(sut.Memberships(sut.eva.ID)).To(Equal([]accounts.Membership{
			{Organization: sut.acme, Role: accounts.Admin, LoginName: "acme"}, {Organization: bolt, Role: accounts.Viewer},
		}))
	})

	It("gives the server admin no more than the organization in a session of it", func() {
		sut := forLoginServices(empty())
		server, err := sut.AddServerAdmin("server@acme.example")
		Expect(err).NotTo(HaveOccurred())
		sut.Join(sut.acme, server, accounts.Admin)

		session := sut.SessionHere(sut.On(sut.acme, sut.eva, "acme"), server, "here")

		read, err := sut.Store.Session(context.Background(), session.Caller.Session)
		Expect(err).NotTo(HaveOccurred())
		Expect(read.Caller.ServerAdmin).To(BeFalse())
	})

	It("ends the sessions of the organization when another service is switched on", func() {
		sut := forLoginServices(empty())
		sut.SessionHere(sut.On(sut.acme, sut.eva, "acme"), sut.eva, "here")
		sut.Session(sut.eva, "everywhere")

		later := sut.On(sut.acme, sut.eva, "acme")

		Expect(sut.LoggedIn("here", "everywhere")).To(Equal([]string{"everywhere"}))
		Expect(sut.LoginServices(context.Background(), sut.acme.ID)).To(Equal([]accounts.LoginService{later}))
	})

	It("makes a session only for a member, and only while the service is on", func() {
		sut := forLoginServices(empty())
		old := sut.On(sut.acme, sut.eva, "acme")
		stranger := sut.User("zoe@acme.example")

		Expect(sut.AddSessionOfService(context.Background(), sessionHere(old, stranger, "a"), old.ID)).To(MatchError(accounts.ErrNotInvited))
		sut.On(sut.acme, sut.eva, "acme")
		Expect(sut.AddSessionOfService(context.Background(), sessionHere(old, sut.eva, "a"), old.ID)).To(MatchError(accounts.ErrNoLoginService))
	})

	It("lets an admin in once with a recovery code, and nobody else", func() {
		sut := forLoginServices(empty())
		service := sut.On(sut.acme, sut.eva, "acme", "one", "two")
		viewer := sut.User("zoe@acme.example")
		sut.Join(sut.acme, viewer, accounts.Viewer)
		bolt, jan := sut.Company("Bolt")
		sut.On(bolt, jan, "bolt", "bolt's")
		with := func(user accounts.User, token, code string) error {
			return sut.AddSessionByCode(context.Background(), sessionHere(service, user, token), hash(code))
		}

		Expect(with(viewer, "a", "one")).To(MatchError(accounts.ErrRecovery))
		Expect(with(jan, "a", "one")).To(MatchError(accounts.ErrRecovery))
		Expect(with(sut.eva, "a", "bolt's")).To(MatchError(accounts.ErrRecovery))
		Expect(sut.RecoveryCodes(context.Background(), sut.acme.ID)).To(Equal(2))
		Expect(with(sut.eva, "a", "one")).To(Succeed())
		Expect(with(sut.eva, "b", "one")).To(MatchError(accounts.ErrRecovery))

		Expect(sut.LoggedIn("a", "b")).To(Equal([]string{"a"}))
		Expect(sut.Role("a", sut.acme.ID)).To(Equal(accounts.Admin))
		Expect(sut.RecoveryCodes(context.Background(), sut.acme.ID)).To(Equal(1))
	})

	It("replaces all recovery codes, for an admin or whoever runs the control plane", func() {
		sut := forLoginServices(empty())
		replace := func(by uuid.UUID, codes ...string) error {
			return sut.ReplaceRecoveryCodes(context.Background(), by, sut.acme.ID, hashes(codes))
		}
		Expect(replace(sut.eva.ID, "early")).To(MatchError(accounts.ErrNoLoginService))
		service := sut.On(sut.acme, sut.eva, "acme", "one", "two")

		Expect(replace(sut.eva.ID, "three")).To(Succeed())
		Expect(sut.RecoveryCodes(context.Background(), sut.acme.ID)).To(Equal(1))
		Expect(replace(uuid.Nil(), "four", "five")).To(Succeed())

		Expect(sut.RecoveryCodes(context.Background(), sut.acme.ID)).To(Equal(2))
		Expect(sut.AddSessionByCode(context.Background(), sessionHere(service, sut.eva, "a"), hash("three"))).To(MatchError(accounts.ErrRecovery))
		Expect(sut.ReplaceRecoveryCodes(context.Background(), uuid.Nil(), uuid.NewV7(), nil)).To(HaveOccurred())
	})
}

// loginServicesSUT is storeSUT with the organization Acme and its admin Eva.
type loginServicesSUT struct {
	storeSUT

	acme accounts.Organization
	eva  accounts.User
}

func forLoginServices(store accounts.Store) loginServicesSUT {
	sut := loginServicesSUT{storeSUT: forStore(store)}
	sut.acme, sut.eva = sut.Company("Acme")
	return sut
}

func newLoginService(of accounts.Organization, name string) accounts.LoginService {
	return accounts.LoginService{
		ID: uuid.NewV7(), Organization: of.ID, Name: name, ReturnAddress: "https://hotline.example/login/" + name + "/callback",
		Provider: "https://login.example", ClientID: "hotline", Issuer: "https://login.example/",
		LogIn: "https://login.example/login", Notes: "https://login.example/token", Keys: "https://login.example/keys", SavedAt: noon(),
	}
}

// Saved stores a service that is not on.
func (s loginServicesSUT) Saved(of accounts.Organization, by accounts.User, name string) accounts.LoginService {
	service := newLoginService(of, name)
	Expect(s.SaveLoginService(context.Background(), by.ID, service)).WithOffset(1).To(Succeed())
	return service
}

// On stores a service and switches it on.
func (s loginServicesSUT) On(of accounts.Organization, by accounts.User, name string, codes ...string) accounts.LoginService {
	service := s.Saved(of, by, name)
	Expect(s.SwitchOnLoginService(context.Background(), by.ID, of.ID, service.ID, hashes(codes))).WithOffset(1).To(Succeed())
	service.IsOn = true
	return service
}

func hashes(codes []string) []accounts.Hash {
	all := []accounts.Hash{}
	for _, code := range codes {
		all = append(all, hash(code))
	}
	return all
}

// sessionHere is one that opens the service's organization alone.
func sessionHere(service accounts.LoginService, user accounts.User, token string) accounts.Session {
	session := newSession(user, token)
	session.Caller.ServerAdmin, session.Caller.Organization = false, service.Organization
	return session
}

// SessionHere stores such a session.
func (s loginServicesSUT) SessionHere(service accounts.LoginService, user accounts.User, token string) accounts.Session {
	session := sessionHere(service, user, token)
	Expect(s.AddSessionOfService(context.Background(), session, service.ID)).WithOffset(1).To(Succeed())
	return session
}
