package adminapi_test

import (
	"context"
	"errors"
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
	"hotline-control-plane/internal/inmemory"
)

const evasPassword = "correct horse battery"

var _ = Describe("Logging in through the admin API", func() {
	It("makes the server admin, who logs in, sees who they are and logs out", func() {
		sut := forBrowser()

		Expect(sut.SetUp(sut.SetupCode(), "eva@acme.example", evasPassword).Code).To(Equal(http.StatusNoContent))
		Expect(sut.LogIn("eva@acme.example", evasPassword).Code).To(Equal(http.StatusNoContent))

		me := sut.Me()
		Expect(me.Code).To(Equal(http.StatusOK))
		Expect(me.Body).To(MatchJSON(`{"id":"` + sut.IDOf("eva@acme.example") + `","email":"eva@acme.example","serverAdmin":true,"memberships":[]}`))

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

		Expect(reply.Header().Get("Set-Cookie")).To(MatchRegexp(`^__Host-hotline-session=[\w-]{43}; Path=/; Max-Age=604800; HttpOnly; Secure; SameSite=Lax$`))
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

	DescribeTable("refuses a setup",
		func(change func(browserSUT) (code, email string), status int, detail string) {
			sut := forBrowser()
			code, email := change(sut)

			reply := sut.SetUp(code, email, evasPassword)

			Expect(reply.Code).To(Equal(status))
			Expect(reply.Body).To(ContainSubstring(detail))
		},
		Entry("with a wrong code", func(browserSUT) (string, string) { return "wrong", "eva@acme.example" },
			http.StatusForbidden, "the setup code is wrong"),
		Entry("with an email that is none", func(sut browserSUT) (string, string) { return sut.SetupCode(), "eva" },
			http.StatusUnprocessableEntity, `[{"place":"body.email","detail":"must be an email address"}]`),
		Entry("with an email that is taken", func(sut browserSUT) (string, string) {
			sut.User("eva@acme.example")
			return sut.SetupCode(), "eva@acme.example"
		}, http.StatusConflict, "another user has this email address"),
		Entry("once it is done", func(sut browserSUT) (string, string) {
			sut.SetUp(sut.SetupCode(), "jan@acme.example", evasPassword)
			return "any", "eva@acme.example"
		}, http.StatusConflict, "there is a server admin already"),
	)

	It("logs who came and who was refused, and no secret", func() {
		sut := forBrowser()
		code := sut.SetupCode()
		sut.SetUp("wrong-code", "eva@acme.example", evasPassword)
		Expect(sut.log).To(gbytes.Say(`msg="setup refused" reason="the setup code is wrong.*" client.address=192.0.2.1\n`))
		sut.SetUp(code, "eva@acme.example", evasPassword)
		eva := sut.IDOf("eva@acme.example")
		Expect(sut.log).To(gbytes.Say(`msg="server admin made" user.id=` + eva + ` client.address=192.0.2.1\n`))
		sut.LogIn("eva@acme.example", "wrong horse battery")
		Expect(sut.log).To(gbytes.Say(`msg="login refused" reason="the email or the password is wrong" client.address=192.0.2.1 user.id=` + eva + `\n`))
		sut.LogIn("typed the password here", evasPassword)
		Expect(sut.log).To(gbytes.Say(`msg="login refused" reason="the email or the password is wrong" client.address=192.0.2.1\n`))
		sut.LogIn("eva@acme.example", evasPassword)
		Expect(sut.log).To(gbytes.Say(`msg="user logged in" user.id=` + eva + ` client.address=192.0.2.1\n`))
		token := sut.cookie.Value
		sut.LogOut()
		Expect(sut.log).To(gbytes.Say(`msg="user logged out" user.id=` + eva + ` client.address=192.0.2.1\n`))

		for _, secret := range []string{code, "wrong-code", "horse", "typed", "@", token} {
			Expect(string(sut.log.Contents())).NotTo(ContainSubstring(secret))
		}
	})

	It("answers 500 when the store fails, and tells only the log why", func() {
		sut := forBrowserOfEva()
		sut.store.down = true

		for _, reply := range []*httptest.ResponseRecorder{sut.LogIn("eva@acme.example", evasPassword), sut.Me(), sut.LogOut()} {
			Expect(reply.Code).To(Equal(http.StatusInternalServerError))
			Expect(reply.Body).NotTo(ContainSubstring("down"))
			Expect(sut.log).To(gbytes.Say("the store is down"))
		}
		sut.store.sessionsUp = true
		for _, reply := range []*httptest.ResponseRecorder{sut.Me(), sut.LogOut()} {
			Expect(reply.Code).To(Equal(http.StatusInternalServerError))
		}
	})
})

// browserSUT is the admin API, called by one browser that keeps its cookie.
type browserSUT struct {
	*browser
}

type browser struct {
	handler http.Handler
	users   *accounts.Accounts
	store   *frailStore
	log     *gbytes.Buffer
	now     time.Time
	cookie  *http.Cookie
}

func forBrowser() browserSUT {
	b := &browser{store: &frailStore{Store: inmemory.New()}, log: gbytes.NewBuffer(), now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	b.users = accounts.New(b.store, func() time.Time { return b.now })
	b.handler = adminapi.Handler(func(context.Context) error { return nil }, b.users, slog.New(slog.NewTextHandler(b.log, nil)))
	return browserSUT{b}
}

// forBrowserOfEva is where Eva, the server admin, is logged in.
func forBrowserOfEva() browserSUT {
	sut := forBrowser()
	sut.SetUp(sut.SetupCode(), "eva@acme.example", evasPassword)
	Expect(sut.LogIn("eva@acme.example", evasPassword).Code).WithOffset(1).To(Equal(http.StatusNoContent))
	return sut
}

func (s browserSUT) After(time time.Duration) { s.now = s.now.Add(time) }

func (s browserSUT) SetupCode() string {
	code, err := s.users.NewSetupCode(context.Background())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return code
}

func (s browserSUT) User(email string) uuid.UUID {
	user, err := s.users.CreateUser(context.Background(), email)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return user.ID
}

func (s browserSUT) IDOf(email string) string {
	user, err := s.users.UserByEmail(context.Background(), email)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return user.ID.String()
}

// JoinEva makes Eva a member of a new organization, and gives its id.
func (s browserSUT) JoinEva(organization string, role accounts.Role) string {
	made, err := s.users.CreateOrganization(context.Background(), organization)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	eva, err := s.users.UserByEmail(context.Background(), "eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.users.AddMember(context.Background(), made.ID, eva.ID, role)).WithOffset(1).To(Succeed())
	return made.ID.String()
}

func (s browserSUT) SetUp(code, email, password string) *httptest.ResponseRecorder {
	return s.call(http.MethodPost, "/api/v1/setup", `{"code":"`+code+`","email":"`+email+`","password":"`+password+`"}`)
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

func (s browserSUT) call(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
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

// frailStore fails the calls that logging in, looking a session up, listing
// memberships and logging out make, once it is down.
type frailStore struct {
	*inmemory.Store

	down bool
	// sessionsUp lets sessions be looked up all the same.
	sessionsUp bool
}

func (s *frailStore) CountLogin(ctx context.Context, key accounts.Hash, now, windowStart time.Time) (int, error) {
	if s.down {
		return 0, errDown
	}
	return s.Store.CountLogin(ctx, key, now, windowStart)
}

func (s *frailStore) SessionByToken(ctx context.Context, token accounts.Hash) (accounts.Session, error) {
	if s.down && !s.sessionsUp {
		return accounts.Session{}, errDown
	}
	return s.Store.SessionByToken(ctx, token)
}

func (s *frailStore) Memberships(ctx context.Context, user uuid.UUID) ([]accounts.Membership, error) {
	if s.down {
		return nil, errDown
	}
	return s.Store.Memberships(ctx, user)
}

func (s *frailStore) DeleteSession(ctx context.Context, id uuid.UUID) error {
	if s.down {
		return errDown
	}
	return s.Store.DeleteSession(ctx, id)
}

var errDown = errors.New("the store is down")
