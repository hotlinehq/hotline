package accounts_test

import (
	"cmp"
	"context"
	"net/netip"
	"slices"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
)

var _ = Describe("A login service", func() {
	DescribeTable("is checked before it is saved",
		func(change func(*accounts.LoginService), problem error) {
			service := acmesService()
			change(&service)

			err := accounts.CheckLoginService(service)

			if problem == nil {
				Expect(err).NotTo(HaveOccurred())
				return
			}
			Expect(err).To(MatchError(problem))
		},
		Entry("fine", func(*accounts.LoginService) {}, nil),
		Entry("the control plane on this computer", func(s *accounts.LoginService) { s.ReturnAddress = "http://127.0.0.1:8090/login/acme/callback" }, nil),
		Entry("a longer address", func(s *accounts.LoginService) { s.Provider = "https://login.example/realms/acme" }, nil),
		Entry("large letters", func(s *accounts.LoginService) { s.Name = "Acme" }, accounts.ErrLoginName),
		Entry("one letter", func(s *accounts.LoginService) { s.Name = "a" }, accounts.ErrLoginName),
		Entry("a dash at the end", func(s *accounts.LoginService) { s.Name = "acme-" }, accounts.ErrLoginName),
		Entry("too long", func(s *accounts.LoginService) { s.Name = strings.Repeat("a", 41) }, accounts.ErrLoginName),
		Entry("the page Google leads back to", func(s *accounts.LoginService) { s.Name = "callback" }, accounts.ErrLoginName),
		Entry("the page of another name", func(s *accounts.LoginService) { s.Name = "acme-inc" }, accounts.ErrReturnAddress),
		Entry("no address", func(s *accounts.LoginService) { s.ReturnAddress = "%" }, accounts.ErrReturnAddress),
		Entry("back in the open", func(s *accounts.LoginService) { s.ReturnAddress = "http://hotline.example/login/acme/callback" }, accounts.ErrReturnAddress),
		Entry("more after it", func(s *accounts.LoginService) { s.ReturnAddress += "?" }, accounts.ErrReturnAddress),
		Entry("a provider without https", func(s *accounts.LoginService) { s.Provider = "http://127.0.0.1" }, accounts.ErrProvider),
		Entry("a provider with a password", func(s *accounts.LoginService) { s.Provider = "https://eva:secret@login.example" }, accounts.ErrProvider),
		Entry("no provider", func(s *accounts.LoginService) { s.Provider = "https:///" }, accounts.ErrProvider),
		Entry("a provider that is no address", func(s *accounts.LoginService) { s.Provider = "%" }, accounts.ErrProvider),
		Entry("no client", func(s *accounts.LoginService) { s.ClientID = "" }, accounts.ErrClient),
		Entry("a client that is too long", func(s *accounts.LoginService) { s.ClientID = strings.Repeat("a", 301) }, accounts.ErrClient),
	)

	It("is switched on only by an admin whom it knows by the same email", func() {
		sut := forLinks()
		service := sut.SavedService()

		for _, email := range []string{"eva@acme.example", "", "boss"} {
			_, err := sut.accounts.SwitchOnLoginService(context.Background(), sut.boss.ID, service, accounts.ServiceAccount{ID: "1", Email: email})
			Expect(err).To(MatchError(accounts.ErrOtherEmail), email)
		}
		_, err := sut.accounts.LoginServiceNamed(context.Background(), "acme")
		Expect(err).To(MatchError(accounts.ErrNoLoginService))

		codes, err := sut.accounts.SwitchOnLoginService(context.Background(), sut.boss.ID, service, accounts.ServiceAccount{ID: "1", Email: "Boss@acme.example"})
		Expect(err).NotTo(HaveOccurred())
		Expect(codes).To(HaveLen(10))
		service.IsOn = true
		Expect(sut.accounts.LoginServiceNamed(context.Background(), "acme")).To(Equal(service))
	})

	It("is not switched on when somebody saved another meanwhile, or by nobody", func() {
		sut := forLinks()
		service := sut.SavedService()
		sut.SavedService()

		_, err := sut.accounts.SwitchOnLoginService(context.Background(), sut.boss.ID, service, accounts.ServiceAccount{ID: "1", Email: sut.boss.Email})
		Expect(err).To(MatchError(accounts.ErrNotConfirmed))
		_, err = sut.accounts.SwitchOnLoginService(context.Background(), uuid.NewV7(), service, accounts.ServiceAccount{ID: "1", Email: sut.boss.Email})
		Expect(err).To(MatchError(accounts.ErrNotFound))
	})
})

var _ = Describe("Logging in with the organization's own service", func() {
	It("opens that organization alone", func() {
		sut := forLoginService()
		other, _ := sut.Organization("Other")
		Expect(sut.accounts.AddMember(context.Background(), other.ID, sut.boss.ID, accounts.Admin)).To(Succeed())

		user, token, err := sut.LogInWithService("1", "Boss@acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(sut.boss))
		caller := sut.CallerOf(token)
		Expect(caller.Organization).To(Equal(sut.acme.ID))
		Expect(sut.accounts.RoleOf(context.Background(), sut.acme.ID, caller)).To(Equal(accounts.Admin))
		_, err = sut.accounts.RoleOf(context.Background(), other.ID, caller)
		Expect(err).To(MatchError(accounts.ErrNotFound))
		Expect(sut.Opened(caller, sut.boss)).To(Equal([]string{"Acme"}))
	})

	It("stays with that organization when the session gets another token", func() {
		sut := forLoginService()
		_, token, err := sut.LogInWithService("1", "boss@acme.example")
		Expect(err).NotTo(HaveOccurred())

		sut.After(11 * time.Minute)

		Expect(sut.CallerOf(sut.Newer(token)).Organization).To(Equal(sut.acme.ID))
	})

	It("does not make the server admin one, whom the service may only pretend to know", func() {
		sut := forLoginService()
		eva, err := sut.accounts.UserByEmail(context.Background(), "eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(sut.accounts.AddMember(context.Background(), sut.acme.ID, eva.ID, accounts.Viewer)).To(Succeed())

		_, token, err := sut.LogInWithService("1", "eva@acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.CallerOf(token).ServerAdmin).To(BeFalse())
	})

	It("keeps out every other login", func() {
		sut := forLinks()
		sut.Member("jan@acme.example")
		_, token, err := sut.LogIn(home, "jan@acme.example", jansPassword)
		Expect(err).NotTo(HaveOccurred())
		jan := sut.CallerOf(token)
		Expect(sut.Opened(jan, accounts.User{ID: jan.User})).To(Equal([]string{"Acme"}))

		sut.SwitchedOn()

		_, err = sut.accounts.RoleOf(context.Background(), sut.acme.ID, jan)
		Expect(err).To(MatchError(accounts.ErrOwnLogin))
		Expect(sut.Opened(jan, accounts.User{ID: jan.User})).To(BeEmpty())
	})

	It("lets someone who was invited join, with no link and no password", func() {
		sut := forLoginService()
		sut.Invited("jan@acme.example")

		jan, _, err := sut.LogInWithService("2", "jan@acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.RoleOf(jan, sut.acme)).To(Equal(accounts.Viewer))
		_, _, err = sut.LogIn(home, "jan@acme.example", "")
		Expect(err).To(MatchError(accounts.ErrLogin))
	})

	It("lets a user of another organization join when invited, and leaves their password alone", func() {
		sut := forLoginService()
		sut.Invited("eva@acme.example")

		eva, _, err := sut.LogInWithService("2", "eva@acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.RoleOf(eva, sut.acme)).To(Equal(accounts.Viewer))
		sut.Token()
	})

	It("lets nobody in who was not invited, member of another organization or not", func() {
		sut := forLoginService()

		for _, email := range []string{"eva@acme.example", "stranger@acme.example"} {
			_, _, err := sut.LogInWithService("2", email)
			Expect(err).To(MatchError(accounts.ErrNotInvited), email)
		}
		_, err := sut.accounts.UserByEmail(context.Background(), "stranger@acme.example")
		Expect(err).To(MatchError(accounts.ErrNotFound))
		_, _, err = sut.LogInWithService("2", "no email")
		Expect(err).To(MatchError(accounts.ErrNoEmail))
	})

	It("knows the user by the account from then on, not by the email", func() {
		sut := forLoginService()
		_, _, err := sut.LogInWithService("1", "boss@acme.example")
		Expect(err).NotTo(HaveOccurred())

		_, _, err = sut.LogInWithService("another", "boss@acme.example")
		Expect(err).To(MatchError(accounts.ErrOtherAccount))
		user, _, err := sut.LogInWithService("1", "renamed@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(sut.boss))
	})

	It("lets the admin in with the account they switched it on with, also when the service gave out new ones", func() {
		sut := forLoginService()
		_, _, err := sut.LogInWithService("1", "boss@acme.example")
		Expect(err).NotTo(HaveOccurred())

		_, err = sut.accounts.SwitchOnLoginService(context.Background(), sut.boss.ID, sut.SavedService(), accounts.ServiceAccount{ID: "new", Email: sut.boss.Email})
		Expect(err).NotTo(HaveOccurred())
		sut.service, err = sut.accounts.LoginServiceNamed(context.Background(), "acme")
		Expect(err).NotTo(HaveOccurred())

		_, _, err = sut.LogInWithService("new", "boss@acme.example")
		Expect(err).NotTo(HaveOccurred())
	})

	It("leaves the user a way to choose a password for another organization", func() {
		sut := forLoginService()
		sut.Invited("jan@acme.example")
		jan, _, err := sut.LogInWithService("2", "jan@acme.example")
		Expect(err).NotTo(HaveOccurred())
		other, admin := sut.Organization("Other")
		_, token, err := sut.accounts.Invite(context.Background(), admin.ID, other.ID, "jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())

		_, hasLogin, err := sut.accounts.InvitationOf(context.Background(), token)
		Expect(err).NotTo(HaveOccurred())
		Expect(hasLogin).To(BeFalse())
		Expect(sut.Accept(token, jansPassword)).To(Equal(jan))

		Expect(sut.RoleOf(jan, other)).To(Equal(accounts.Viewer))
		_, _, err = sut.LogIn(home, "jan@acme.example", jansPassword)
		Expect(err).NotTo(HaveOccurred())
	})

	It("can be tried again when the user joins in another way at the same time", func() {
		sut := forLoginService()
		sut.Invited("jan@acme.example")
		sut.store.beforeWrite = func() {
			_, err := sut.accounts.CreateUser(context.Background(), "jan@acme.example")
			Expect(err).NotTo(HaveOccurred())
		}

		_, _, err := sut.LogInWithService("2", "jan@acme.example")
		Expect(err).To(MatchError(accounts.ErrNotConfirmed))
		_, _, err = sut.LogInWithService("2", "jan@acme.example")
		Expect(err).NotTo(HaveOccurred())
	})

	DescribeTable("tells when the store fails",
		func(method string) {
			sut := forLoginService()
			sut.Invited("eva@acme.example")
			sut.store.down = method

			_, _, err := sut.LogInWithService("2", "eva@acme.example")

			Expect(err).To(MatchError(errDown))
		},
		Entry(nil, "UserOfService"), Entry(nil, "InvitationByEmail"), Entry(nil, "PasswordHash"), Entry(nil, "UserByEmail"), Entry(nil, "SessionKeys"),
	)

	It("is the only way to accept an invitation", func() {
		sut := forLoginService()
		_, token, err := sut.accounts.Invite(context.Background(), sut.boss.ID, sut.acme.ID, "jan@acme.example", accounts.Viewer)
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.accounts.LoginNameOf(context.Background(), sut.acme.ID)).To(Equal("acme"))
		_, err = sut.Accept(token, jansPassword)
		Expect(err).To(MatchError(accounts.ErrOwnLogin))
		_, _, err = sut.accounts.AcceptInvitationWithGoogle(context.Background(), token, accounts.GoogleAccount{ID: "1", Email: "jan@acme.example"})
		Expect(err).To(MatchError(accounts.ErrOwnLogin))

		sut.store.down = "LoginServices"
		_, err = sut.Accept(token, jansPassword)
		Expect(err).To(MatchError(errDown))
	})
})

var _ = Describe("A recovery code", func() {
	It("lets an admin into the organization alone, once, however it is typed", func() {
		sut := forLoginService()
		code := sut.codes[3]

		user, organization, token, err := sut.LogInWithCode("acme", "Boss@acme.example", " "+strings.ToUpper(strings.ReplaceAll(code, "-", " ")))

		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(sut.boss))
		Expect(organization).To(Equal(sut.acme.ID))
		Expect(sut.CallerOf(token).Organization).To(Equal(sut.acme.ID))
		Expect(sut.accounts.RecoveryCodes(context.Background(), sut.acme.ID)).To(Equal(9))
		_, _, _, err = sut.LogInWithCode("acme", "boss@acme.example", code)
		Expect(err).To(MatchError(accounts.ErrRecovery))
	})

	It("says of nothing whether it was right when something else is wrong", func() {
		sut := forLoginService()

		for _, typed := range [][3]string{
			{"bolt", "boss@acme.example", sut.codes[0]}, {"acme", "nobody@acme.example", sut.codes[0]}, {"acme", "eva@acme.example", sut.codes[0]},
			{"acme", "boss", sut.codes[0]}, {"acme", "boss@acme.example", "aaaa-aaaa-aaaa-aaaa"},
		} {
			_, _, _, err := sut.LogInWithCode(typed[0], typed[1], typed[2])
			Expect(err).To(Equal(accounts.ErrRecovery), typed[0]+typed[1])
		}
		Expect(sut.accounts.RecoveryCodes(context.Background(), sut.acme.ID)).To(Equal(10))
	})

	It("cannot be guessed at for long", func() {
		sut := forLoginService()
		for range 100 {
			_, _, _, err := sut.LogInWithCode("acme", "boss@acme.example", "wrong")
			Expect(err).To(MatchError(accounts.ErrRecovery))
		}

		_, _, _, err := sut.LogInWithCode("acme", "boss@acme.example", sut.codes[0])

		Expect(err).To(MatchError(accounts.ErrTooManyLogins))
	})

	It("stops working when there are new ones", func() {
		sut := forLoginService()

		codes, err := sut.accounts.NewRecoveryCodes(context.Background(), sut.boss.ID, sut.acme.ID)
		Expect(err).NotTo(HaveOccurred())
		organization, latest, err := sut.accounts.NewRecoveryCodesOfAnyone(context.Background(), "acme")
		Expect(err).NotTo(HaveOccurred())

		Expect(organization).To(Equal(sut.acme.ID))
		Expect(slices.Compact(slices.Sorted(slices.Values(slices.Concat(sut.codes, codes, latest))))).To(HaveLen(30))
		for _, code := range []string{sut.codes[0], codes[0]} {
			_, _, _, err = sut.LogInWithCode("acme", "boss@acme.example", code)
			Expect(err).To(MatchError(accounts.ErrRecovery))
		}
		_, _, _, err = sut.LogInWithCode("acme", "boss@acme.example", latest[9])
		Expect(err).NotTo(HaveOccurred())
	})

	It("is made for no organization without its own login service", func() {
		sut := forLinks()

		_, err := sut.accounts.NewRecoveryCodes(context.Background(), sut.boss.ID, sut.acme.ID)
		Expect(err).To(MatchError(accounts.ErrNoLoginService))
		_, _, err = sut.accounts.NewRecoveryCodesOfAnyone(context.Background(), "acme")
		Expect(err).To(MatchError(accounts.ErrNoLoginService))
	})
})

func acmesService() accounts.LoginService {
	return accounts.LoginService{
		Name: "acme", ReturnAddress: "https://hotline.example/login/acme/callback", Provider: "https://login.example", ClientID: "hotline",
		Issuer: "https://login.example", LogIn: "https://login.example/login", Notes: "https://login.example/token", Keys: "https://login.example/keys",
	}
}

// SavedService is one for Acme that is not on.
func (s linksSUT) SavedService() accounts.LoginService {
	service := acmesService()
	service.Organization = s.acme.ID
	service, err := s.accounts.SaveLoginService(context.Background(), s.boss.ID, service)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return service
}

// SwitchedOn gives Acme its own login service, and the recovery codes.
func (s linksSUT) SwitchedOn() (accounts.LoginService, []string) {
	codes, err := s.accounts.SwitchOnLoginService(context.Background(), s.boss.ID, s.SavedService(), accounts.ServiceAccount{ID: "1", Email: s.boss.Email})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	service, err := s.accounts.LoginServiceNamed(context.Background(), "acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return service, codes
}

// Opened are the names of the user's organizations that a session opens.
func (s linksSUT) Opened(caller accounts.Caller, user accounts.User) []string {
	memberships, err := s.accounts.Memberships(context.Background(), user.ID)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	names := []string{}
	for _, membership := range memberships {
		if caller.Opens(membership) {
			names = append(names, membership.Organization.Name)
		}
	}
	return names
}

// loginServiceSUT is googleSUT where Acme has its own login service.
type loginServiceSUT struct {
	googleSUT

	service accounts.LoginService
	codes   []string
}

func forLoginService() loginServiceSUT {
	sut := loginServiceSUT{googleSUT: forGoogle()}
	sut.service, sut.codes = sut.SwitchedOn()
	return sut
}

func (s loginServiceSUT) LogInWithService(id, email string) (accounts.User, string, error) {
	return s.accounts.LogInWithService(context.Background(), s.service, accounts.ServiceAccount{ID: id, Email: email})
}

func (s loginServiceSUT) LogInWithCode(name, email, code string) (accounts.User, uuid.UUID, string, error) {
	return s.accounts.LogInWithRecoveryCode(context.Background(), netip.MustParseAddr(home), name, email, code)
}

func (s *frailStore) LoginServices(ctx context.Context, organization uuid.UUID) ([]accounts.LoginService, error) {
	services, err := s.Store.LoginServices(ctx, organization)
	return services, cmp.Or(s.fails("LoginServices"), err)
}

func (s *frailStore) UserOfService(ctx context.Context, service accounts.LoginService, account string) (accounts.User, error) {
	user, err := s.Store.UserOfService(ctx, service, account)
	return user, cmp.Or(s.fails("UserOfService"), err)
}

func (s *frailStore) InvitationByEmail(ctx context.Context, organization uuid.UUID, email string, now time.Time) (accounts.Hash, error) {
	token, err := s.Store.InvitationByEmail(ctx, organization, email, now)
	return token, cmp.Or(s.fails("InvitationByEmail"), err)
}
