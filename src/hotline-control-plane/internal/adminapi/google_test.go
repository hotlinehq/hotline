package adminapi_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/googlelogin"
	"hotline-control-plane/internal/googlelogin/pretendgoogle"
)

var _ = Describe("Logging in with Google through the admin API", func() {
	It("is not there when nobody set it up", func() {
		sut := forBrowser()

		Expect(sut.call(http.MethodGet, "/api/v1/login-options", "").Body).To(MatchJSON(`{"google":false}`))
		Expect(sut.call(http.MethodPost, "/api/v1/google-login", "").Code).To(Equal(http.StatusNotFound))
		Expect(sut.call(http.MethodPost, "/api/v1/google-session", `{"secret":"`+strings.Repeat("a", 43)+`","state":"b","code":"c"}`).Code).To(Equal(http.StatusNotFound))
	})

	It("lets a user in with the same cookie as a password does", func() {
		sut := forGoogle()
		sut.CreateUser("jan@gmail.com")
		Expect(sut.call(http.MethodGet, "/api/v1/login-options", "").Body).To(MatchJSON(`{"google":true}`))

		reply := sut.LogInWithGoogle("jan@gmail.com", "")

		Expect(reply.Code).To(Equal(http.StatusNoContent))
		Expect(reply.Header().Get("Set-Cookie")).To(MatchRegexp(`^__Host-hotline-session=[\w-]{108}; Path=/; Max-Age=604800; HttpOnly; Secure; SameSite=Lax$`))
		Expect(sut.Me().Body).To(ContainSubstring(`"email":"jan@gmail.com"`))
		Expect(sut.log).To(gbytes.Say(`msg="user logged in" user.id=` + sut.IDOf("jan@gmail.com") + ` client.address=192.0.2.1 with=Google\n`))
	})

	It("lets someone who was invited join, and logs them in", func() {
		sut := forGoogle()

		reply := sut.LogInWithGoogle("jan@gmail.com", sut.Invited("jan@gmail.com"))

		Expect(reply.Code).To(Equal(http.StatusNoContent))
		Expect(sut.Me().Body).To(And(ContainSubstring(`"name":"Acme"`), ContainSubstring(`"role":"viewer"`)))
		Expect(sut.log).To(gbytes.Say(`msg="invitation accepted" user.id=` + sut.IDOf("jan@gmail.com")))
		Expect(sut.log).To(gbytes.Say(`msg="user logged in"`))
	})

	It("keeps whoever knew the user's password out of the organization they join", func() {
		sut := forGoogle()
		sut.CreateUser("jan@gmail.com")
		elsewhere := sut.WithPassword("jan@gmail.com")
		invitation := sut.Invited("jan@gmail.com")

		Expect(sut.LogInWithGoogle("jan@gmail.com", invitation).Code).To(Equal(http.StatusNoContent))

		acme := sut.Acme()
		Expect(sut.In(acme).call(http.MethodGet, "/api/v1/members", "").Code).To(Equal(http.StatusOK))
		Expect(elsewhere.In(acme).call(http.MethodGet, "/api/v1/members", "")).To(refuse(http.StatusUnauthorized, "log in first"))
	})

	It("tells a stranger what to do, and logs no email", func() {
		sut := forGoogle()

		reply := sut.LogInWithGoogle("stranger@gmail.com", "")

		Expect(reply.Code).To(Equal(http.StatusForbidden))
		Expect(reply.Body).To(ContainSubstring("ask an admin to invite you"))
		Expect(reply.Header()).NotTo(HaveKey("Set-Cookie"))
		Expect(sut.log).To(gbytes.Say(`msg="login refused" with=Google reason="there is no user with this email`))
		Expect(string(sut.log.Contents())).NotTo(ContainSubstring("stranger"))
	})

	It("refuses an invitation of another email, or none", func() {
		sut := forGoogle()

		Expect(sut.LogInWithGoogle("zoe@gmail.com", sut.Invited("jan@gmail.com")).Code).To(Equal(http.StatusForbidden))
		Expect(sut.LogInWithGoogle("zoe@gmail.com", "made up").Code).To(Equal(http.StatusNotFound))
	})

	It("refuses what was started elsewhere, and what Google does not confirm", func() {
		sut := forGoogle()

		elsewhere := sut.call(http.MethodPost, "/api/v1/google-session", `{"secret":"`+strings.Repeat("a", 43)+`","state":"b","code":"c"}`)
		Expect(elsewhere.Code).To(Equal(http.StatusBadRequest))
		sut.google.ForgedKey = true
		forged := sut.LogInWithGoogle("jan@gmail.com", "")
		Expect(forged.Code).To(Equal(http.StatusBadRequest))
		Expect(forged.Body).To(MatchJSON(`{"title":"Bad Request","status":400,"detail":"the login was not confirmed by Google: start it again"}`))
		Expect(sut.log).To(gbytes.Say(`reason="the login was not confirmed by Google: start it again: .*signature`))
	})
})

var _ = Describe("What goes wrong in a login with Google", func() {
	It("is stopped after 100 failures from one network address", func() {
		sut := forGoogle()
		sut.CreateUser("jan@gmail.com")
		for range 100 {
			Expect(sut.call(http.MethodPost, "/api/v1/google-session", `{"secret":"`+strings.Repeat("a", 43)+`","state":"b","code":"c"}`).Code).To(Equal(http.StatusBadRequest))
		}

		Expect(sut.LogInWithGoogle("jan@gmail.com", "").Code).To(Equal(http.StatusTooManyRequests))
		sut.After(10 * time.Minute)
		Expect(sut.LogInWithGoogle("jan@gmail.com", "").Code).To(Equal(http.StatusNoContent))
	})

	It("needs the secret of a login that was started", func() {
		Expect(forGoogle().call(http.MethodPost, "/api/v1/google-session", `{"secret":"","state":"b","code":"c"}`).Code).To(Equal(http.StatusUnprocessableEntity))
	})

	It("asks someone new who joins two organizations at once to accept again", func() {
		sut := forGoogle()
		invitation := sut.Invited("jan@gmail.com")
		sut.store.joinsElsewhere = true

		Expect(sut.LogInWithGoogle("jan@gmail.com", invitation)).To(refuse(http.StatusBadRequest, "accept the invitation again"))
	})

	It("is told apart when the user has joined already", func() {
		sut := forGoogle()
		invitation := sut.Invited("jan@gmail.com")
		sut.store.addsNoSession = true

		reply := sut.LogInWithGoogle("jan@gmail.com", invitation)

		Expect(reply.Code).To(Equal(http.StatusConflict))
		Expect(sut.log).To(gbytes.Say(`msg="invitation accepted" user.id=` + sut.IDOf("jan@gmail.com")))
		Expect(sut.log).To(gbytes.Say(`msg="a user joined, but the login failed" error="the store is down"`))
	})
})

// googleSUT is browserSUT where users can log in with a pretend Google.
type googleSUT struct {
	browserSUT

	google *pretendgoogle.Google
}

func forGoogle() googleSUT {
	google := pretendgoogle.New()
	DeferCleanup(google.Close)
	login, err := googlelogin.New(pretendgoogle.ClientFile("https://hotline.acme.example/login/callback"), google.Addresses(), time.Now)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return googleSUT{forBrowserWith(login), google}
}

func (s googleSUT) CreateUser(email string) {
	_, err := s.users.CreateUser(context.Background(), email)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// WithPassword is another browser, where the user logged in with a password.
func (s googleSUT) WithPassword(email string) browserSUT {
	_, link, err := s.users.NewPasswordLinkOfAnyone(context.Background(), email)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, err = s.users.SetPassword(context.Background(), link, evasPassword)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	other := s.Browser()
	Expect(other.LogIn(email, evasPassword).Code).WithOffset(1).To(Equal(http.StatusNoContent))
	return other
}

// Invited gives the token of an invitation to the new organization Acme.
func (s googleSUT) Invited(email string) string {
	acme, err := s.users.CreateOrganization(context.Background(), "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	boss, err := s.users.CreateUser(context.Background(), "boss@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.users.AddMember(context.Background(), acme.ID, boss.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	_, token, err := s.users.Invite(context.Background(), boss.ID, acme.ID, email, accounts.Viewer)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return token
}

// Acme is the ID of the organization that Invited made.
func (s googleSUT) Acme() string {
	organizations, err := s.users.Organizations(context.Background())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(organizations).WithOffset(1).To(HaveLen(1))
	return organizations[0].ID.String()
}

// LogInWithGoogle is the whole login, with the token of an invitation if there is one.
func (s googleSUT) LogInWithGoogle(email, invitation string) *httptest.ResponseRecorder {
	var started struct{ URL, Secret string }
	Expect(json.Unmarshal(s.call(http.MethodPost, "/api/v1/google-login", "").Body.Bytes(), &started, json.MatchCaseInsensitiveNames(true))).WithOffset(1).To(Succeed())
	back := s.google.LogIn(started.URL, "id of "+email, email)
	sent := map[string]string{"secret": started.Secret, "state": back.Get("state"), "code": back.Get("code")}
	if invitation != "" {
		sent["invitation"] = invitation
	}
	body, err := json.Marshal(sent)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return s.call(http.MethodPost, "/api/v1/google-session", string(body))
}
