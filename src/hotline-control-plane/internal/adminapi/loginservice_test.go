package adminapi_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/googlelogin/pretendgoogle"
	"hotline-control-plane/internal/secrets"
)

var _ = Describe("The login service of an organization through the admin API", func() {
	It("is saved, tested and switched on by an admin, and its secret never comes back", func() {
		sut := forOwnLogin()
		Expect(sut.eva.call(http.MethodGet, "/api/v1/login-service", "").Body).To(MatchJSON(`{"canSave":true,"recoveryCodesLeft":0}`))

		Expect(sut.Save("acme").Code).To(Equal(http.StatusNoContent))
		waits := sut.eva.call(http.MethodGet, "/api/v1/login-service", "")
		Expect(waits.Body).To(And(ContainSubstring(`"untested":{"clientId":"hotline.apps`), ContainSubstring(`"provider":"`+sut.provider.Addresses().Issuer), Not(ContainSubstring("current")), Not(ContainSubstring("the-client-secret"))))
		codes := sut.TestAs("eva@acme.example")

		Expect(codes.Code).To(Equal(http.StatusOK))
		Expect(sut.CodesIn(codes)).To(HaveLen(10))
		by := ` user.id=` + sut.IDOf("eva@acme.example") + ` client.address=192.0.2.1 organization.id=` + sut.acme
		Expect(sut.log).To(gbytes.Say(`msg="login service saved"` + by + ` login_service.provider=https://`))
		Expect(sut.log).To(gbytes.Say(`msg="login service switched on"` + by))
		eva := sut.Browser()
		Expect(sut.LogInAs(eva, "eva@acme.example").Code).To(Equal(http.StatusNoContent))
		Expect(sut.log).To(gbytes.Say(`msg="user logged in"` + by + ` with="a login service"`))
		is := eva.In(sut.acme).call(http.MethodGet, "/api/v1/login-service", "")
		Expect(is.Body).To(And(ContainSubstring(`"current":{`), ContainSubstring(`"recoveryCodesLeft":10`), Not(ContainSubstring("untested"))))
		Expect(string(sut.log.Contents())).NotTo(Or(ContainSubstring("the-client-secret"), ContainSubstring(sut.CodesIn(codes)[0]), ContainSubstring("@")))
	})

	It("lets those in who come with it, and no others", func() {
		sut := forOwnLogin()
		other := sut.eva.JoinEva("Other", accounts.Viewer)
		sut.SwitchedOn()

		Expect(sut.eva.In(sut.acme).call(http.MethodGet, "/api/v1/members", "")).To(refuse(http.StatusForbidden, "this organization has its own login service"))
		Expect(sut.eva.In(other).call(http.MethodGet, "/api/v1/members", "").Code).To(Equal(http.StatusOK))
		Expect(sut.eva.Me().Body).To(MatchJSON(`{"id":"` + sut.IDOf("eva@acme.example") + `","email":"eva@acme.example","serverAdmin":true,
			"memberships":[{"organization":{"id":"` + other + `","name":"Other"},"role":"viewer"}],
			"elsewhere":[{"organization":{"id":"` + sut.acme + `","name":"Acme"},"role":"admin","loginName":"acme"}]}`))

		eva := sut.Browser()
		Expect(sut.LogInAs(eva, "eva@acme.example").Code).To(Equal(http.StatusNoContent))

		Expect(eva.In(sut.acme).call(http.MethodGet, "/api/v1/members", "").Code).To(Equal(http.StatusOK))
		Expect(eva.In(other).call(http.MethodGet, "/api/v1/members", "").Code).To(Equal(http.StatusNotFound))
		Expect(eva.call(http.MethodGet, "/api/v1/organizations", "")).To(refuse(http.StatusForbidden, "your role does not allow this"))
		Expect(eva.Me().Body).To(MatchJSON(`{"id":"`+sut.IDOf("eva@acme.example")+`","email":"eva@acme.example","serverAdmin":false,
			"memberships":[{"organization":{"id":"`+sut.acme+`","name":"Acme"},"role":"admin","loginName":"acme"}],"elsewhere":[]}`), "it tells nothing of Other")
	})

	It("lets an invited user in without a password", func() {
		sut := forOwnLogin()
		sut.SwitchedOn()
		eva := sut.Browser()
		sut.LogInAs(eva, "eva@acme.example")
		token := tokenIn(eva.In(sut.acme).call(http.MethodPost, "/api/v1/invitations", `{"email":"jan@acme.example","role":"viewer"}`))
		jan := sut.Browser()

		Expect(jan.call(http.MethodPost, "/api/v1/invitation", `{"token":"`+token+`"}`).Body).To(ContainSubstring(`"loginName":"acme"`))
		Expect(jan.call(http.MethodPost, "/api/v1/invitation/accept", `{"token":"`+token+`","password":"`+evasPassword+`"}`)).To(refuse(http.StatusForbidden, "log in there"))
		Expect(sut.LogInAs(jan, "jan@acme.example").Code).To(Equal(http.StatusNoContent))
		Expect(jan.Me().Body).To(ContainSubstring(`"role":"viewer"`))
		Expect(sut.LogInAs(sut.Browser(), "zoe@acme.example")).To(refuse(http.StatusForbidden, "ask an admin to invite you"))
	})

	It("does without the service when an admin has a recovery code", func() {
		sut := forOwnLogin()
		code := sut.SwitchedOn()[0]
		eva := sut.Browser()
		withCode := func(name, email, code string) *httptest.ResponseRecorder {
			return eva.call(http.MethodPost, "/api/v1/login-services/"+name+"/recovery-session", `{"email":"`+email+`","code":"`+code+`"}`)
		}

		Expect(withCode("acme", "eva@acme.example", "wrong")).To(refuse(http.StatusUnauthorized, "the recovery code is wrong"))
		Expect(withCode("acme", "eva@acme.example", code).Code).To(Equal(http.StatusNoContent))
		Expect(sut.log).To(gbytes.Say(`msg="user logged in" .*organization.id=` + sut.acme + ` with="a recovery code"`))
		made := eva.In(sut.acme).call(http.MethodPost, "/api/v1/recovery-codes", "")

		Expect(made.Code).To(Equal(http.StatusCreated))
		Expect(sut.CodesIn(made)).To(HaveLen(10))
		Expect(sut.log).To(gbytes.Say(`msg="recovery codes made"`))
	})

	DescribeTable("says what is wrong, and where",
		func(field, value, place, problem string) {
			sut := forOwnLogin()

			reply := sut.SaveWith("acme", map[string]string{field: value})

			Expect(reply.Code).To(Equal(http.StatusUnprocessableEntity))
			Expect(reply.Body).To(And(ContainSubstring(`"place":"`+place+`"`), ContainSubstring(problem)))
		},
		Entry(nil, "name", "A", "body.name", "small letters"),
		Entry(nil, "returnAddress", "https://hotline.example/", "body.returnAddress", "/login/NAME/callback"),
		Entry(nil, "provider", "http://login.example", "body.provider", "https://"),
		Entry(nil, "provider", "https://127.0.0.1:1", "body.provider", "no login service"),
		Entry(nil, "clientId", "", "body.clientId", "characters"),
		Entry(nil, "clientSecret", "", "body.clientSecret", "characters"),
	)

	It("refuses what does not fit what is there", func() {
		sut := forOwnLogin()
		body := `{"secret":"` + strings.Repeat("a", 43) + `","state":"b","code":"c"}`
		Expect(sut.eva.call(http.MethodPost, "/api/v1/login-service/test", "").Code).To(Equal(http.StatusNotFound))
		Expect(sut.eva.call(http.MethodPost, "/api/v1/login-service/switch-on", body).Code).To(Equal(http.StatusNotFound))
		Expect(sut.eva.call(http.MethodPost, "/api/v1/recovery-codes", "").Code).To(Equal(http.StatusNotFound))
		Expect(sut.call(http.MethodPost, "/api/v1/login-services/acme/login", "").Code).To(Equal(http.StatusNotFound))
		Expect(sut.call(http.MethodPost, "/api/v1/login-services/acme/session", body).Code).To(Equal(http.StatusNotFound))
		Expect(sut.Save("acme").Code).To(Equal(http.StatusNoContent))
		Expect(sut.TestAs("jan@acme.example")).To(refuse(http.StatusForbidden, "the same email as you have here"))

		sut.eva.JoinEva("Other", accounts.Admin)

		Expect(sut.Save("acme")).To(refuse(http.StatusConflict, accounts.ErrLoginNameTaken.Error()))
	})

	It("says what is missing when the control plane has no key for secrets", func() {
		sut := forOwnLoginWith()

		Expect(sut.eva.call(http.MethodGet, "/api/v1/login-service", "").Body).To(ContainSubstring(`"canSave":false`))
		Expect(sut.Save("acme")).To(refuse(http.StatusServiceUnavailable, "--secrets-key-file"))
	})

	It("tells when the store is down", func() {
		sut := forOwnLogin()
		token := tokenIn(sut.eva.call(http.MethodPost, "/api/v1/invitations", `{"email":"jan@acme.example","role":"viewer"}`))
		sut.store.noLoginServices = true

		Expect(sut.eva.call(http.MethodGet, "/api/v1/login-service", "").Code).To(Equal(http.StatusInternalServerError))
		Expect(sut.call(http.MethodPost, "/api/v1/invitation", `{"token":"`+token+`"}`).Code).To(Equal(http.StatusInternalServerError))
	})
})

// ownLoginSUT is where Eva is an admin of Acme, and a login service that she
// has an account at.
type ownLoginSUT struct {
	browserSUT

	eva      browserSUT
	acme     string
	provider *pretendgoogle.Google
}

func forOwnLogin() ownLoginSUT {
	key, err := secrets.ParseKey("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return forOwnLoginWith(key)
}

func forOwnLoginWith(keys ...secrets.Key) ownLoginSUT {
	provider := pretendgoogle.NewHTTPS()
	DeferCleanup(provider.Close)
	eva := forBrowserAnd(nil, provider.Client().Transport, keys...)
	eva.CreateEva()
	Expect(eva.LogIn("eva@acme.example", evasPassword).Code).To(Equal(http.StatusNoContent))
	acme := eva.JoinEva("Acme", accounts.Admin)
	return ownLoginSUT{eva.Browser(), eva, acme, provider}
}

func (s ownLoginSUT) Save(name string) *httptest.ResponseRecorder { return s.SaveWith(name, nil) }

// SaveWith saves the login service with some fields changed.
func (s ownLoginSUT) SaveWith(name string, changed map[string]string) *httptest.ResponseRecorder {
	service := map[string]string{
		"name": name, "returnAddress": "https://hotline.example/login/" + name + "/callback",
		"provider": s.provider.Addresses().Issuer, "clientId": pretendgoogle.ClientID, "clientSecret": pretendgoogle.ClientSecret,
	}
	for field, value := range changed {
		service[field] = value
	}
	body, err := json.Marshal(service)
	Expect(err).NotTo(HaveOccurred())
	return s.eva.call(http.MethodPut, "/api/v1/login-service", string(body))
}

// finish does what a user does at the service, and gives what comes back.
func (s ownLoginSUT) finish(started *httptest.ResponseRecorder, email string) string {
	Expect(started.Code).WithOffset(2).To(Equal(http.StatusOK))
	back := s.provider.LogIn(partOf(started, "url"), "id of "+email, email)
	body, err := json.Marshal(map[string]string{"secret": partOf(started, "secret"), "state": back.Get("state"), "code": back.Get("code")})
	Expect(err).NotTo(HaveOccurred())
	return string(body)
}

// TestAs is Eva's test of what she saved, as a user of the service.
func (s ownLoginSUT) TestAs(email string) *httptest.ResponseRecorder {
	return s.eva.call(http.MethodPost, "/api/v1/login-service/switch-on", s.finish(s.eva.call(http.MethodPost, "/api/v1/login-service/test", ""), email))
}

func (s ownLoginSUT) CodesIn(reply *httptest.ResponseRecorder) []string {
	var made struct {
		Codes []string `json:"codes"`
	}
	Expect(json.Unmarshal(reply.Body.Bytes(), &made)).WithOffset(1).To(Succeed())
	return made.Codes
}

// SwitchedOn gives Acme its own login service, and the recovery codes.
func (s ownLoginSUT) SwitchedOn() []string {
	eva := s
	eva.eva = s.eva.In(s.acme)
	Expect(eva.Save("acme").Code).WithOffset(1).To(Equal(http.StatusNoContent))
	return s.CodesIn(eva.TestAs("eva@acme.example"))
}

// LogInAs is a whole login in a browser.
func (s ownLoginSUT) LogInAs(browser browserSUT, email string) *httptest.ResponseRecorder {
	return browser.call(http.MethodPost, "/api/v1/login-services/acme/session", s.finish(browser.call(http.MethodPost, "/api/v1/login-services/acme/login", ""), email))
}

func (s *frailStore) LoginServices(ctx context.Context, organization uuid.UUID) ([]accounts.LoginService, error) {
	if s.noLoginServices {
		return nil, errDown
	}
	return s.Store.LoginServices(ctx, organization)
}
