package adminapi_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/adminapi"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/loginservice"
	"hotline-control-plane/internal/observabilitysource"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/proxyconfigs"
	"hotline-control-plane/internal/secrets"
	"hotline-control-plane/internal/specs"
)

const evasPassword = "correct horse battery"

var _ = Describe("Logging in through the admin API", func() {
	It("lets a user log in, see who they are and log out", func() {
		sut := forBrowser()

		sut.CreateEva()

		Expect(sut.LogIn("eva@acme.example", evasPassword).Code).To(Equal(http.StatusNoContent))

		me := sut.Me()
		Expect(me.Code).To(Equal(http.StatusOK))
		Expect(me.Body).To(MatchJSON(`{"id":"` + sut.IDOf("eva@acme.example") + `","email":"eva@acme.example","serverAdmin":true,"memberships":[],"elsewhere":[]}`))

		Expect(sut.LogOut().Code).To(Equal(http.StatusNoContent))
		Expect(sut.cookie).To(BeNil())
		Expect(sut.Me().Code).To(Equal(http.StatusUnauthorized))
	})

	It("tells what the user is a member of", func() {
		sut := forBrowserOfEva()
		acme := sut.JoinEva("Acme", accounts.Viewer)

		Expect(sut.Me().Body).To(ContainSubstring(`"memberships":[{"organization":{"id":"` + acme + `","name":"Acme"},"role":"viewer"}]`))
	})

	It("gives a cookie that stays with this host, over HTTPS, away from scripts", func() {
		reply := forBrowserOfEva().LogIn("eva@acme.example", evasPassword)

		Expect(reply.Header().Get("Set-Cookie")).To(MatchRegexp(`^__Host-hotline-session=[\w-]{130}; Path=/; Max-Age=604800; HttpOnly; Secure; SameSite=Lax$`))
	})

	It("changes the cookie while the user goes on", func() {
		sut := forBrowserOfEva()
		first := sut.cookie.Value
		sut.After(10 * time.Minute)

		Expect(sut.Me().Code).To(Equal(http.StatusOK))

		Expect(sut.cookie.Value).NotTo(Equal(first))
		Expect(sut.Me().Code).To(Equal(http.StatusOK))
	})

	It("removes the cookie of a user who logs out just when it changes", func() {
		sut := forBrowserOfEva()
		sut.After(10 * time.Minute)

		Expect(sut.LogOut().Header().Values("Set-Cookie")).To(HaveExactElements(ContainSubstring("Max-Age=0")))
	})

	It("removes the cookie of a session that has ended", func() {
		sut := forBrowserOfEva()
		sut.After(8 * time.Hour)

		Expect(sut.Me().Code).To(Equal(http.StatusUnauthorized))
		Expect(sut.cookie).To(BeNil())
	})

	It("gives the same answer to a wrong password and to an unknown email", func() {
		sut := forBrowserOfEva()

		wrong, unknown := sut.LogIn("eva@acme.example", "wrong horse battery"), sut.LogIn("jan@acme.example", evasPassword)

		Expect(wrong.Code).To(Equal(http.StatusUnauthorized))
		Expect(wrong.Body).To(MatchJSON(`{"title":"Unauthorized","status":401,"detail":"the email or the password is wrong"}`))
		Expect(unknown.Code).To(Equal(wrong.Code))
		Expect(unknown.Body.String()).To(Equal(wrong.Body.String()))
		Expect(unknown.Header()).To(Equal(wrong.Header()))
	})

	It("stops too many failed logins", func() {
		sut := forBrowserOfEva()
		for range 10 {
			sut.LogIn("eva@acme.example", "wrong horse battery")
		}

		Expect(sut.LogIn("eva@acme.example", evasPassword).Code).To(Equal(http.StatusTooManyRequests))
	})

	It("logs who came and who was refused, and no secret", func() {
		sut := forBrowser()
		sut.CreateEva()
		eva := sut.IDOf("eva@acme.example")
		sut.LogIn("eva@acme.example", "wrong horse battery")
		Expect(sut.log).To(gbytes.Say(`msg="login refused" reason="the email or the password is wrong" client.address=192.0.2.1 user.id=` + eva + `\n`))
		sut.LogIn("typed the password here", evasPassword)
		Expect(sut.log).To(gbytes.Say(`msg="login refused" reason="the email or the password is wrong" client.address=192.0.2.1\n`))
		sut.LogIn("eva@acme.example", evasPassword)
		Expect(sut.log).To(gbytes.Say(`msg="user logged in" user.id=` + eva + ` client.address=192.0.2.1\n`))
		token := sut.cookie.Value
		sut.LogOut()
		Expect(sut.log).To(gbytes.Say(`msg="user logged out" user.id=` + eva + ` client.address=192.0.2.1\n`))

		for _, secret := range []string{"horse", "typed", "@", token} {
			Expect(string(sut.log.Contents())).NotTo(ContainSubstring(secret))
		}
	})

	It("answers 500 when the store fails, and tells only the log why", func() {
		sut := forBrowserOfEva()
		sut.JoinEva("Acme", accounts.Admin)
		sut.store.down = true

		members := sut.call(http.MethodGet, "/api/v1/members", "")
		for _, reply := range []*httptest.ResponseRecorder{members, sut.LogIn("eva@acme.example", evasPassword), sut.Me(), sut.LogOut()} {
			Expect(reply.Code).To(Equal(http.StatusInternalServerError))
			Expect(reply.Body).NotTo(ContainSubstring("down"))
			Expect(sut.log).To(gbytes.Say("the store is down"))
		}
		sut.After(10 * time.Minute)
		Expect(sut.Me().Code).To(Equal(http.StatusInternalServerError), "when its token has to be renewed")
	})

	It("refuses a made-up cookie without the store", func() {
		sut := forBrowserOfEva()
		sut.store.down = true
		sut.cookie.Value = strings.Repeat("A", 130)

		Expect(sut.Me().Code).To(Equal(http.StatusUnauthorized))
	})
})

// browserSUT is the admin API, called by one browser that keeps its cookie.
type browserSUT struct {
	*browser
}

type browser struct {
	handler http.Handler
	users   *accounts.Accounts
	proxies *proxies.Proxies
	configs *proxyconfigs.ProxyConfigs
	// sources are those of the handler that serve made last.
	sources   *observabilitysource.Sources
	specs     *specs.Specs
	customers *integrations.Integrations
	keys      *apikeys.Keys
	source    *pretendSource
	// serve makes a handler where each organization that saved no
	// observability source has one in memory that answers as source does, or has
	// none when it is nil.
	serve func(source observabilitysource.Answerer) http.Handler
	// grafanaCloud, when set, is where serve's sources look up stacks of
	// Grafana Cloud.
	grafanaCloud string
	store        *frailStore
	log          *gbytes.Buffer
	now          *time.Time // shared by the browsers of one test
	cookie       *http.Cookie
	// organizations are what the calls are for: one, none, or two by mistake. Join
	// chooses the first one of the user, and JoinEva the one it makes.
	organizations []string
	// authorization is the header of a program with an API key.
	authorization string
}

func forBrowser() browserSUT { return forBrowserWith(nil) }

// forBrowserWith is where users can also log in with this Google.
func forBrowserWith(google adminapi.Google) browserSUT { return forBrowserAnd(google, nil) }

// forBrowserAnd is where login services of organizations are reached with
// transport too, and secrets can be kept with the keys.
func forBrowserAnd(google adminapi.Google, transport http.RoundTripper, keys ...secrets.Key) browserSUT {
	b := &browser{store: &frailStore{Store: inmemory.New()}, log: gbytes.NewBuffer(), now: new(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC))}
	b.users = accounts.New(b.store, func() time.Time { return *b.now })
	// Proxy configs send to the source that the handler is served with.
	b.configs = proxyconfigs.New(b.store, func() time.Time { return *b.now }, func(ctx context.Context, organization uuid.UUID) (string, error) {
		return b.sources.PushAddress(ctx, organization)
	})
	b.proxies = proxies.New(b.store, b.configs, func() time.Time { return *b.now })
	b.specs = specs.New(b.store, func() time.Time { return *b.now }, checkBySample, joinSample, compareSample, fetchSample)
	b.customers = integrations.New(b.store, func() time.Time { return *b.now })
	b.keys = apikeys.New(b.store, func() time.Time { return *b.now })
	logger := slog.New(slog.NewTextHandler(b.log, nil))
	kept := secrets.New(b.store, func() time.Time { return *b.now }, keys...)
	services := loginservice.New(b.users, kept, transport, time.Now, logger)
	b.serve = func(source observabilitysource.Answerer) http.Handler {
		b.sources = observabilitysource.New(kept, transport, func() time.Time { return *b.now }, logger)
		if source != nil {
			b.sources = b.sources.WithInMemory("https://otlp.acme.example/otlp", source)
		}
		if b.grafanaCloud != "" {
			b.sources = b.sources.WithGrafanaCloudAt(b.grafanaCloud)
		}
		return adminapi.Handler(func(context.Context) error { return nil }, b.users, google, services, b.proxies, b.specs, b.customers, b.configs, b.keys, b.sources, "wss://hotline.acme.example/v1/opamp", logger)
	}
	b.source = &pretendSource{}
	b.handler = b.serve(b.source)
	return browserSUT{b}
}

// forBrowserOfEva is where Eva, the server admin, is logged in.
func forBrowserOfEva() browserSUT {
	sut := forBrowser()
	sut.CreateEva()
	Expect(sut.LogIn("eva@acme.example", evasPassword).Code).WithOffset(1).To(Equal(http.StatusNoContent))
	return sut
}

func (s browserSUT) After(time time.Duration) { *s.now = s.now.Add(time) }

// WithoutSource has the organizations no observability source.
func (s browserSUT) WithoutSource() { s.handler = s.serve(nil) }

// CreateEva makes Eva, the server admin.
func (s browserSUT) CreateEva() {
	_, err := s.users.CreateServerAdmin(context.Background(), "eva@acme.example", evasPassword)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

func (s browserSUT) IDOf(email string) string {
	user, err := s.users.UserByEmail(context.Background(), email)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return user.ID.String()
}

// JoinEva makes Eva a member of a new organization, chooses it, and gives its id.
func (s browserSUT) JoinEva(organization string, role accounts.Role) string {
	made, err := s.users.CreateOrganization(context.Background(), organization)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	eva, err := s.users.UserByEmail(context.Background(), "eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.users.AddMember(context.Background(), made.ID, eva.ID, role)).WithOffset(1).To(Succeed())
	s.organizations = []string{made.ID.String()}
	return made.ID.String()
}

func (s browserSUT) LogIn(email, password string) *httptest.ResponseRecorder {
	return s.call(http.MethodPost, "/api/v1/session", `{"email":"`+email+`","password":"`+password+`"}`)
}

func (s browserSUT) LogOut() *httptest.ResponseRecorder {
	return s.call(http.MethodDelete, "/api/v1/session", "")
}

func (s browserSUT) Me() *httptest.ResponseRecorder {
	return s.call(http.MethodGet, "/api/v1/me", "")
}

// In is the browser with an organization chosen, or none.
func (s browserSUT) In(organizations ...string) browserSUT {
	other := *s.browser
	other.organizations = organizations
	return browserSUT{&other}
}

func (s browserSUT) call(method, path, body string) *httptest.ResponseRecorder {
	return s.send(method, path, strings.NewReader(body))
}

func (s browserSUT) send(method, path string, body io.Reader) *httptest.ResponseRecorder {
	return s.sendAs("application/json", method, path, body)
}

func (s browserSUT) sendAs(contentType, method, path string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), method, path, body)
	r.Header.Set("Content-Type", contentType)
	if s.authorization != "" {
		r.Header.Set("Authorization", s.authorization)
	}
	for _, organization := range s.organizations {
		r.Header.Add("X-Org", organization)
	}
	if s.cookie != nil {
		r.AddCookie(s.cookie)
	}
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, r)
	for _, cookie := range w.Result().Cookies() {
		s.cookie = cookie
		if cookie.MaxAge < 0 {
			s.cookie = nil
		}
	}
	return w
}

// frailStore fails the calls that logging in, looking a session and a role
// up, listing memberships and logging out make, once it is down.
type frailStore struct {
	*inmemory.Store

	down bool
	// addsNoSession fails that call alone.
	addsNoSession bool
	// joinsElsewhere makes the user just before they accept an invitation.
	joinsElsewhere bool
	// noLoginServices fails the look for those.
	noLoginServices bool
}

func (s *frailStore) AcceptInvitation(ctx context.Context, token accounts.Hash, user accounts.User, passwordHash string, isNew bool, now time.Time) error {
	if s.joinsElsewhere {
		Expect(s.AddUser(ctx, accounts.User{ID: uuid.NewV7(), Email: user.Email, CreatedAt: now})).To(Succeed())
	}
	return s.Store.AcceptInvitation(ctx, token, user, passwordHash, isNew, now)
}

func (s *frailStore) AddSession(ctx context.Context, session accounts.Session, passwordHash string) error {
	if s.addsNoSession {
		return errDown
	}
	return s.Store.AddSession(ctx, session, passwordHash)
}

func (s *frailStore) CountLogin(ctx context.Context, key accounts.Hash, now, windowStart time.Time) (int, error) {
	if s.down {
		return 0, errDown
	}
	return s.Store.CountLogin(ctx, key, now, windowStart)
}

func (s *frailStore) Session(ctx context.Context, id uuid.UUID) (accounts.Session, error) {
	if s.down {
		return accounts.Session{}, errDown
	}
	return s.Store.Session(ctx, id)
}

func (s *frailStore) APIKeyBySecret(ctx context.Context, secret apikeys.Hash) (apikeys.Key, error) {
	if s.down {
		return apikeys.Key{}, errDown
	}
	return s.Store.APIKeyBySecret(ctx, secret)
}

func (s *frailStore) User(ctx context.Context, id uuid.UUID) (accounts.User, error) {
	if s.down {
		return accounts.User{}, errDown
	}
	return s.Store.User(ctx, id)
}

func (s *frailStore) Memberships(ctx context.Context, user uuid.UUID) ([]accounts.Membership, error) {
	if s.down {
		return nil, errDown
	}
	return s.Store.Memberships(ctx, user)
}

func (s *frailStore) Role(ctx context.Context, organization, session uuid.UUID) (accounts.Role, error) {
	if s.down {
		return "", errDown
	}
	return s.Store.Role(ctx, organization, session)
}

func (s *frailStore) DeleteSession(ctx context.Context, id uuid.UUID) error {
	if s.down {
		return errDown
	}
	return s.Store.DeleteSession(ctx, id)
}

var errDown = errors.New("the store is down")
