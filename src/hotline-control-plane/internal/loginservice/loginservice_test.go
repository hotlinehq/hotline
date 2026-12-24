package loginservice_test

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/googlelogin/pretendgoogle"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/loginservice"
	"hotline-control-plane/internal/secrets"
	"hotline-control-plane/internal/specfetch"
)

var _ = Describe("Setting up a login service", func() {
	It("saves one, tests it, and switches it on", func() {
		sut := forServices()
		Expect(sut.Save(sut.Service())).To(Succeed())
		_, _, err := sut.Start(context.Background(), "acme")
		Expect(err).To(MatchError(accounts.ErrNoLoginService), "it is not tested yet")

		codes, err := sut.TestAs("eva@acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(codes).To(HaveLen(10))
		user, organization, token, err := sut.LogInAs("eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(sut.eva))
		Expect(organization).To(Equal(sut.acme.ID))
		Expect(token).NotTo(BeEmpty())
	})

	It("works with a service that takes our secret in the form alone", func() {
		sut := forServices()
		sut.provider.OnlyForm = true

		sut.SwitchedOn()
	})

	It("stays off when the test shows another user, or fails", func() {
		sut := forServices()
		Expect(sut.Save(sut.Service())).To(Succeed())

		_, err := sut.TestAs("jan@acme.example")
		Expect(err).To(MatchError(accounts.ErrOtherEmail))
		sut.provider.ForgedKey = true
		_, err = sut.TestAs("eva@acme.example")
		Expect(err).To(MatchError(accounts.ErrNotConfirmed))

		_, _, err = sut.Start(context.Background(), "acme")
		Expect(err).To(MatchError(accounts.ErrNoLoginService))
	})

	It("keeps the service that is on until another passes its test, and then forgets its secret", func() {
		sut := forServices()
		sut.SwitchedOn()
		wrong := sut.Service()
		wrong.ClientID = "another"
		Expect(sut.Save(wrong)).To(Succeed())
		_, err := sut.TestAs("eva@acme.example")
		Expect(err).To(MatchError(accounts.ErrNotConfirmed))
		_, _, _, err = sut.LogInAs("eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(sut.Secrets()).To(Equal(2))

		sut.SwitchedOn()

		_, _, _, err = sut.LogInAs("eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(sut.Secrets()).To(Equal(1))
	})

	It("tests nothing before something was saved, or once it is on", func() {
		sut := forServices()
		_, _, err := sut.Test(context.Background(), sut.acme.ID)
		Expect(err).To(MatchError(loginservice.ErrNothingToTest))

		sut.SwitchedOn()

		_, err = sut.SwitchOn(context.Background(), sut.eva.ID, sut.acme.ID, "", "", "")
		Expect(err).To(MatchError(loginservice.ErrNothingToTest))
	})

	It("refuses what cannot work", func() {
		sut := forServices()
		service := sut.Service()

		Expect(sut.Services.Save(context.Background(), sut.eva.ID, service, "")).To(MatchError(loginservice.ErrSecret))
		Expect(sut.Services.Save(context.Background(), sut.eva.ID, service, strings.Repeat("a", 1001))).To(MatchError(loginservice.ErrSecret))
		service.Provider += "/nowhere"
		Expect(sut.Save(service)).To(MatchError(loginservice.ErrUnreachable))
		Expect(sut.log).To(gbytes.Say(`msg="login service not found" organization.id=` + sut.acme.ID.String() + ` error="the login service does not say where its parts are: 404`))
		service.Name = "A"
		Expect(sut.Save(service)).To(MatchError(accounts.ErrLoginName))
	})

	It("does not look for a service in our own network", func() {
		sut := forServicesOnTheInternet()

		Expect(sut.Save(sut.Service())).To(MatchError(loginservice.ErrUnreachable))

		Expect(sut.log).To(gbytes.Say("no host with a public address"))
	})

	It("needs a key to keep the secret with", func() {
		sut := forServicesWithoutKey()

		Expect(sut.CanSave()).To(BeFalse())
		Expect(sut.Save(sut.Service())).To(MatchError(loginservice.ErrNoKey))
	})

	It("takes nothing from a user who is no admin now", func() {
		sut := forServices()

		Expect(sut.Services.Save(context.Background(), uuid.NewV7(), sut.Service(), pretendgoogle.ClientSecret)).To(MatchError(accounts.ErrNotFound))
	})

	DescribeTable("tells when the store fails",
		func(method string) {
			sut := forServices()
			sut.store.down = method

			Expect(sut.Save(sut.Service())).To(MatchError(errDown))
		},
		Entry(nil, "LoginServices"), Entry(nil, "SaveSecret"),
	)

	It("does not test when the store fails", func() {
		sut := forServices()
		sut.store.down = "LoginServices"

		_, _, err := sut.Test(context.Background(), sut.acme.ID)

		Expect(err).To(MatchError(errDown))
	})

	It("keeps the secret of a service that another admin switches on during a save", func() {
		sut := forServices()
		Expect(sut.Save(sut.Service())).To(Succeed())
		sut.store.beforeSave = func() {
			_, err := sut.TestAs("eva@acme.example")
			Expect(err).NotTo(HaveOccurred())
		}

		Expect(sut.Save(sut.Service())).To(Succeed())

		_, _, _, err := sut.LogInAs("eva@acme.example")
		Expect(err).NotTo(HaveOccurred())
	})

	It("has to be tested again when another admin saved one during the test", func() {
		sut := forServices()
		Expect(sut.Save(sut.Service())).To(Succeed())
		sut.store.beforeSecret = func() { Expect(sut.Save(sut.Service())).To(Succeed()) }

		_, err := sut.TestAs("eva@acme.example")

		Expect(err).To(MatchError(accounts.ErrNotConfirmed))
	})

	It("has to be tested again when another admin switched one on during the test", func() {
		sut := forServices()
		Expect(sut.Save(sut.Service())).To(Succeed())
		sut.store.beforeSecret = sut.SwitchedOn

		_, err := sut.TestAs("eva@acme.example")

		Expect(err).To(MatchError(accounts.ErrNotConfirmed))
	})

	DescribeTable("leaves no secret behind when two admins save at the same time",
		func(during func(store *frailStore) *func()) {
			sut := forServices()
			*during(sut.store) = func() { Expect(sut.Save(sut.Service())).To(Succeed()) }

			Expect(sut.Save(sut.Service())).To(Succeed())

			Expect(sut.Secrets()).To(Equal(1))
			Expect(sut.TestAs("eva@acme.example")).NotTo(BeEmpty())
		},
		Entry("before the service is stored", func(store *frailStore) *func() { return &store.beforeSave }),
		Entry("before its secret is stored", func(store *frailStore) *func() { return &store.beforeSaveSecret }),
	)

	It("logs no more than the start of what a service answers", func() {
		sut := forServices()
		sut.provider.Token = func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, strings.Repeat("a", 1<<20), http.StatusInternalServerError)
		}
		Expect(sut.Save(sut.Service())).To(Succeed())

		_, err := sut.TestAs("eva@acme.example")

		Expect(err).To(MatchError(accounts.ErrNotConfirmed))
		Expect(len(err.Error())).To(BeNumerically("<", 500))
	})

	It("goes on when an old secret cannot be deleted, and logs it", func() {
		sut := forServices()
		Expect(sut.Save(sut.Service())).To(Succeed())
		sut.store.down = "DeleteSecret"

		Expect(sut.Save(sut.Service())).To(Succeed())

		Expect(sut.log).To(gbytes.Say(`msg="the secret of an old login service was not deleted"`))
	})
})

var _ = Describe("A login through the organization's service", func() {
	It("needs an organization that has one", func() {
		sut := forServices()

		_, _, _, err := sut.LogIn(context.Background(), home(), "acme", "", "", "")

		Expect(err).To(MatchError(accounts.ErrNoLoginService))
	})

	It("counts as failed when we refuse the user", func() {
		sut := forServices()
		sut.SwitchedOn()
		for range 100 {
			_, _, _, err := sut.LogInAs("mallory@acme.example")
			Expect(err).To(MatchError(accounts.ErrNotInvited))
		}

		_, _, _, err := sut.LogInAs("eva@acme.example")

		Expect(err).To(MatchError(accounts.ErrTooManyLogins))
	})

	It("is not one that somebody else started", func() {
		sut := forServices()
		sut.SwitchedOn()
		mallorys, _, err := sut.Start(context.Background(), "acme")
		Expect(err).NotTo(HaveOccurred())
		_, own, err := sut.Start(context.Background(), "acme")
		Expect(err).NotTo(HaveOccurred())

		back := sut.provider.LogIn(mallorys, "1", "eva@acme.example")
		_, _, _, err = sut.LogIn(context.Background(), home(), "acme", own, back.Get("state"), back.Get("code"))

		Expect(err).To(MatchError(accounts.ErrOtherLogin))
	})

	DescribeTable("believes only what the service signed for us, now, about somebody",
		func(name string, value any, refusal error) {
			sut := forServices()
			sut.SwitchedOn()
			sut.provider.Change = func(note map[string]any) {
				note[name] = value
				if value == nil {
					delete(note, name)
				}
			}

			_, _, _, err := sut.LogInAs("eva@acme.example")

			if refusal == nil {
				Expect(err).NotTo(HaveOccurred())
				return
			}
			Expect(err).To(MatchError(refusal))
		},
		Entry("another login's", "nonce", "other", accounts.ErrNotConfirmed),
		Entry("another program's", "aud", "other", accounts.ErrNotConfirmed),
		Entry("another service's", "iss", "https://login.mallory.example", accounts.ErrNotConfirmed),
		Entry("an old one", "exp", 1, accounts.ErrNotConfirmed),
		Entry("about nobody", "sub", "", accounts.ErrNotConfirmed),
		Entry("about an ID that is too long", "sub", strings.Repeat("a", 256), accounts.ErrNotConfirmed),
		Entry("about the longest ID", "sub", strings.Repeat("a", 255), accounts.ErrOtherAccount),
		Entry("without an email", "email", nil, accounts.ErrNoEmail),
		Entry("with another email beside it", "Email", "mallory@acme.example", nil),
		Entry("with an email that is not verified", "email_verified", false, accounts.ErrNoEmail),
		Entry("the same as a text", "email_verified", "false", accounts.ErrNoEmail),
		Entry("verified, as a text", "email_verified", "true", nil),
		Entry("from a service that does not say", "email_verified", nil, nil),
	)

	DescribeTable("takes no other name for", func(name, other string, refusal error) {
		sut := forServices()
		sut.SwitchedOn()
		sut.provider.Change = func(note map[string]any) {
			note[other] = note[name]
			delete(note, name)
		}

		_, _, _, err := sut.LogInAs("eva@acme.example")

		Expect(err).To(MatchError(refusal))
	},
		Entry("the email", "email", "E-Mail", accounts.ErrNoEmail),
		Entry("the ID of the user", "sub", "Sub", accounts.ErrNotConfirmed),
	)

	It("fails when the secret cannot be read", func() {
		sut := forServices()
		sut.SwitchedOn()
		sut.store.down = "Secret"

		_, _, _, err := sut.LogInAs("eva@acme.example")

		Expect(err).To(MatchError(errDown))
	})

	It("has to start again when an admin switched to another service meanwhile", func() {
		sut := forServices()
		sut.SwitchedOn()
		_, secret, err := sut.Start(context.Background(), "acme")
		Expect(err).NotTo(HaveOccurred())
		sut.store.beforeSecret = sut.SwitchedOn

		_, _, _, err = sut.LogIn(context.Background(), home(), "acme", secret, "", "")

		Expect(err).To(MatchError(accounts.ErrNotConfirmed))
	})

	It("has to start again also when that happened at the very end", func() {
		sut := forServices()
		sut.SwitchedOn()
		sut.store.beforeSession = sut.SwitchedOn

		_, _, _, err := sut.LogInAs("eva@acme.example")

		Expect(err).To(MatchError(accounts.ErrNotConfirmed))
	})

	It("says that the key is missing when the control plane was started without it", func() {
		sut := forServices()
		sut.SwitchedOn()
		sut.StartsAgainWithoutKey()

		_, _, _, err := sut.LogInAs("eva@acme.example")

		Expect(err).To(MatchError(loginservice.ErrNoKey))
	})

	It("follows the service nowhere else with the secret, and reads only so much", func() {
		sut := forServices()
		sut.SwitchedOn()
		for _, answer := range []http.HandlerFunc{
			func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "https://other.example/", http.StatusTemporaryRedirect)
			},
			func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"a":"` + strings.Repeat("a", 2<<20) + `"}`))
			},
		} {
			sut.provider.Token = answer

			_, _, _, err := sut.LogInAs("eva@acme.example")

			Expect(err).To(MatchError(accounts.ErrNotConfirmed))
		}
	})
})

func home() netip.Addr { return netip.MustParseAddr("192.0.2.1") }

// servicesSUT is where Eva is the admin of Acme, and a service she can use.
type servicesSUT struct {
	*loginservice.Services

	again    func(keys ...secrets.Key) *loginservice.Services
	store    *frailStore
	provider *pretendgoogle.Google
	log      *gbytes.Buffer
	acme     accounts.Organization
	eva      accounts.User
}

func forServices() servicesSUT { return forServicesThat(nil, theKey()) }

// forServicesOnTheInternet connects as the program does.
func forServicesOnTheInternet() servicesSUT {
	return forServicesThat(specfetch.PublicOnly(), theKey())
}

func forServicesWithoutKey() servicesSUT { return forServicesThat(nil) }

func theKey() secrets.Key {
	key, err := secrets.ParseKey("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	Expect(err).NotTo(HaveOccurred())
	return key
}

func forServicesThat(connect http.RoundTripper, keys ...secrets.Key) servicesSUT {
	sut := servicesSUT{store: &frailStore{Store: inmemory.New()}, provider: pretendgoogle.NewHTTPS(), log: gbytes.NewBuffer()}
	DeferCleanup(sut.provider.Close)
	users := accounts.New(sut.store, time.Now)
	sut.again = func(keys ...secrets.Key) *loginservice.Services {
		return loginservice.New(users, secrets.New(sut.store, time.Now, keys...), cmp.Or(connect, sut.provider.Client().Transport), time.Now, slog.New(slog.NewTextHandler(sut.log, nil)))
	}
	sut.Services = sut.again(keys...)
	var err error
	sut.acme, err = users.CreateOrganization(context.Background(), "Acme")
	Expect(err).NotTo(HaveOccurred())
	sut.eva, err = users.CreateUser(context.Background(), "eva@acme.example")
	Expect(err).NotTo(HaveOccurred())
	Expect(users.AddMember(context.Background(), sut.acme.ID, sut.eva.ID, accounts.Admin)).To(Succeed())
	return sut
}

func (s *servicesSUT) StartsAgainWithoutKey() { s.Services = s.again() }

// Service is one that works, for Acme.
func (s servicesSUT) Service() accounts.LoginService {
	return accounts.LoginService{
		Organization: s.acme.ID, Name: "acme", ReturnAddress: "https://hotline.example/login/acme/callback",
		Provider: s.provider.Addresses().Issuer, ClientID: pretendgoogle.ClientID,
	}
}

func (s servicesSUT) Save(service accounts.LoginService) error {
	return s.Services.Save(context.Background(), s.eva.ID, service, pretendgoogle.ClientSecret)
}

// TestAs is the whole test by Eva, as a user of the service.
func (s servicesSUT) TestAs(email string) ([]string, error) {
	address, secret, err := s.Test(context.Background(), s.acme.ID)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	back := s.back(address, email)
	return s.SwitchOn(context.Background(), s.eva.ID, s.acme.ID, secret, back.Get("state"), back.Get("code"))
}

func (s servicesSUT) back(address, email string) url.Values {
	return s.provider.LogIn(address, "id of "+email, email)
}

func (s servicesSUT) SwitchedOn() {
	Expect(s.Save(s.Service())).WithOffset(1).To(Succeed())
	_, err := s.TestAs("eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// LogInAs is a whole login.
func (s servicesSUT) LogInAs(email string) (accounts.User, uuid.UUID, string, error) {
	address, secret, err := s.Start(context.Background(), "acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	back := s.back(address, email)
	return s.LogIn(context.Background(), home(), "acme", secret, back.Get("state"), back.Get("code"))
}

// Secrets is how many are stored.
func (s servicesSUT) Secrets() int {
	all, err := s.store.Secrets(context.Background())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return len(all)
}

// frailStore fails the one method named in down.
type frailStore struct {
	*inmemory.Store

	down string
	// These run once: before a service or a secret is saved, a secret is read, or
	// a session is added.
	beforeSave, beforeSaveSecret, beforeSecret, beforeSession func()
}

func (s *frailStore) AddSessionOfService(ctx context.Context, session accounts.Session, service accounts.LoginService, account string) error {
	once(&s.beforeSession)
	return s.Store.AddSessionOfService(ctx, session, service, account)
}

func once(run *func()) {
	if do := *run; do != nil {
		*run = nil
		do()
	}
}

func (s *frailStore) SaveLoginService(ctx context.Context, by uuid.UUID, service accounts.LoginService) (uuid.UUID, error) {
	once(&s.beforeSave)
	return s.Store.SaveLoginService(ctx, by, service)
}

var errDown = errors.New("the store is down")

func (s *frailStore) fails(method string) error {
	if s.down == method {
		return errDown
	}
	return nil
}

func (s *frailStore) LoginServices(ctx context.Context, organization uuid.UUID) ([]accounts.LoginService, error) {
	services, err := s.Store.LoginServices(ctx, organization)
	return services, cmp.Or(s.fails("LoginServices"), err)
}

func (s *frailStore) SaveSecret(ctx context.Context, secret secrets.Secret) error {
	once(&s.beforeSaveSecret)
	return cmp.Or(s.fails("SaveSecret"), s.Store.SaveSecret(ctx, secret))
}

func (s *frailStore) Secret(ctx context.Context, organization uuid.UUID, name string) (secrets.Secret, error) {
	once(&s.beforeSecret)
	secret, err := s.Store.Secret(ctx, organization, name)
	return secret, cmp.Or(s.fails("Secret"), err)
}

func (s *frailStore) DeleteSecret(ctx context.Context, by, organization uuid.UUID, name string) error {
	return cmp.Or(s.fails("DeleteSecret"), s.Store.DeleteSecret(ctx, by, organization, name))
}
