package adminapi_test

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/accounts"
)

const jansPassword = "correct horse stables"

var _ = Describe("Organizations through the admin API", func() {
	It("are made by the server admin, who invites the first admin of each", func() {
		sut := forCompany()
		acme := sut.CreateOrganization("Acme")
		Expect(sut.eva.call(http.MethodGet, "/api/v1/organizations", "").Body).To(MatchJSON(`{"organizations":[{"id":"` + acme + `","name":"Acme"}]}`))

		reply := sut.eva.call(http.MethodPost, "/api/v1/organizations/"+acme+"/first-admin", `{"email":"jan@acme.example"}`)
		Expect(reply.Code).To(Equal(http.StatusCreated))
		jan := sut.Join(tokenIn(reply), "jan@acme.example")

		Expect(jan.Me().Body).To(ContainSubstring(`"role":"admin"`))
		Expect(sut.eva.call(http.MethodPost, "/api/v1/organizations/"+acme+"/first-admin", `{"email":"zoe@acme.example"}`)).
			To(refuse(http.StatusConflict, accounts.ErrHasAdmin.Error()))
		Expect(sut.eva.call(http.MethodPost, "/api/v1/organizations", `{"name":"Acme"}`)).To(refuse(http.StatusConflict, accounts.ErrNameTaken.Error()))
		Expect(sut.eva.call(http.MethodPost, "/api/v1/organizations", `{"name":" "}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.name"`))
	})

	It("take the server admin as their first admin, and only while they have none", func() {
		sut := forCompany()
		acme := sut.CreateOrganization("Acme")
		bolt, _ := sut.OrganizationOf("Bolt", "bob@bolt.example")
		members := "/api/v1/members"
		Expect(sut.eva.In(acme).call(http.MethodGet, members, "").Code).To(Equal(http.StatusNotFound))

		Expect(sut.eva.call(http.MethodPost, "/api/v1/organizations/"+acme+"/first-admin/me", "").Code).To(Equal(http.StatusNoContent))

		Expect(sut.log).To(gbytes.Say(`msg="first admin joined".* organization.id=` + acme))
		Expect(sut.eva.Me().Body).To(ContainSubstring(`"role":"admin"`))
		Expect(sut.eva.In(acme).call(http.MethodGet, members, "").Code).To(Equal(http.StatusOK), "with the same session, at once")
		Expect(sut.eva.call(http.MethodPost, "/api/v1/organizations/"+bolt+"/first-admin/me", "")).
			To(refuse(http.StatusConflict, accounts.ErrHasAdmin.Error()))
		Expect(sut.eva.In(bolt).call(http.MethodGet, members, "").Code).To(Equal(http.StatusNotFound))
	})

	It("are named by each call inside one, in its header", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		bolt, bob := sut.OrganizationOf("Bolt", "bob@bolt.example")
		sut.Accept(tokenIn(bob.call(http.MethodPost, "/api/v1/invitations", `{"email":"jan@acme.example","role":"viewer"}`)), jansPassword)

		Expect(jan.call(http.MethodGet, "/api/v1/members", "").Body).NotTo(ContainSubstring("bob@bolt.example"))
		Expect(jan.In(bolt).call(http.MethodGet, "/api/v1/members", "").Body).To(ContainSubstring("bob@bolt.example"))
		Expect(jan.In().call(http.MethodGet, "/api/v1/members", "")).To(refuse(http.StatusUnprocessableEntity, `"place":"header.X-Org","detail":"is required"`))
		Expect(jan.In(bolt, bolt).call(http.MethodGet, "/api/v1/members", "")).To(refuse(http.StatusUnprocessableEntity, `"place":"header.X-Org","detail":"is given more than once"`))
		Expect(jan.In("Acme").call(http.MethodGet, "/api/v1/members", "")).To(refuse(http.StatusUnprocessableEntity, `"place":"header.X-Org","detail":"must be a UUID"`))
	})

	It("invite, list and remove their members", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		members, invitations := "/api/v1/members", "/api/v1/invitations"

		invited := jan.call(http.MethodPost, invitations, `{"email":"Zoe@acme.example","role":"viewer"}`)
		Expect(invited.Code).To(Equal(http.StatusCreated))
		Expect(jan.call(http.MethodPost, invitations, `{"email":"zoe","role":"viewer"}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.email"`))
		listed := jan.call(http.MethodGet, invitations, "")
		Expect(listed.Body).To(ContainSubstring(`"email":"zoe@acme.example","endsAt":"2026-12-23T12:00:00Z"`))
		Expect(listed.Body).NotTo(ContainSubstring("token"))
		zoe := sut.Join(tokenIn(invited), "zoe@acme.example")
		Expect(jan.call(http.MethodGet, invitations, "").Body).To(MatchJSON(`{"invitations":[]}`))
		Expect(jan.call(http.MethodGet, members, "").Body).To(MatchJSON(`{"members":[` +
			`{"id":"` + jan.IDOf("jan@acme.example") + `","email":"jan@acme.example","role":"admin"},` +
			`{"id":"` + jan.IDOf("zoe@acme.example") + `","email":"zoe@acme.example","role":"viewer"}]}`))

		Expect(jan.call(http.MethodPut, members+"/"+jan.IDOf("zoe@acme.example"), `{"role":"admin"}`).Code).To(Equal(http.StatusNoContent))
		Expect(zoe.call(http.MethodGet, members, "").Code).To(Equal(http.StatusUnauthorized), "at once")
		Expect(zoe.LogIn("zoe@acme.example", jansPassword).Code).To(Equal(http.StatusNoContent))
		Expect(zoe.call(http.MethodGet, invitations, "").Code).To(Equal(http.StatusOK), "with the new role")
		Expect(jan.call(http.MethodDelete, members+"/"+jan.IDOf("zoe@acme.example"), "").Code).To(Equal(http.StatusNoContent))
		Expect(zoe.call(http.MethodGet, members, "").Code).To(Equal(http.StatusUnauthorized), "at once")
		Expect(zoe.LogIn("zoe@acme.example", jansPassword).Code).To(Equal(http.StatusNoContent))
		Expect(zoe.call(http.MethodGet, members, "").Code).To(Equal(http.StatusNotFound), "no member")
		Expect(jan.call(http.MethodDelete, members+"/"+jan.IDOf("jan@acme.example"), "")).To(refuse(http.StatusConflict, accounts.ErrLastAdmin.Error()))
	})

	It("show an invitation to who has its token, until it is withdrawn", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		invited := jan.call(http.MethodPost, "/api/v1/invitations", `{"email":"zoe@acme.example","role":"viewer"}`)
		zoe, token := sut.Browser(), `{"token":"`+tokenIn(invited)+`"}`

		Expect(zoe.call(http.MethodPost, "/api/v1/invitation", token).Body).To(MatchJSON(
			`{"organization":{"id":"` + acme + `","name":"Acme"},"email":"zoe@acme.example","role":"viewer","hasAccount":false}`))
		id := partOf(invited, "invitation", "id")
		Expect(jan.call(http.MethodDelete, "/api/v1/invitations/"+id, "").Code).To(Equal(http.StatusNoContent))

		Expect(zoe.call(http.MethodPost, "/api/v1/invitation", token)).To(refuse(http.StatusNotFound, accounts.ErrLink.Error()))
		Expect(jan.call(http.MethodDelete, "/api/v1/invitations/"+id, "")).To(refuse(http.StatusNotFound, accounts.ErrNotFound.Error()))
	})

	It("take a user who has an account only with their password", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		_, bob := sut.OrganizationOf("Bolt", "bob@bolt.example")
		token := tokenIn(bob.call(http.MethodPost, "/api/v1/invitations", `{"email":"jan@acme.example","role":"viewer"}`))

		Expect(sut.Accept(token, evasPassword)).To(refuse(http.StatusUnauthorized, accounts.ErrLogin.Error()))
		Expect(sut.log).To(gbytes.Say(`msg="login refused".* user.id=` + jan.IDOf("jan@acme.example")))
		Expect(sut.Accept(token, jansPassword).Code).To(Equal(http.StatusNoContent))

		Expect(jan.Me().Body).To(ContainSubstring("Bolt"))
	})

	It("make a password link for a member who is in no other", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		zoe := sut.Join(tokenIn(jan.call(http.MethodPost, "/api/v1/invitations", `{"email":"zoe@acme.example","role":"viewer"}`)), "zoe@acme.example")
		link := "/api/v1/members/" + jan.IDOf("zoe@acme.example") + "/password-link"
		made := jan.call(http.MethodPost, link, "")
		Expect(made.Code).To(Equal(http.StatusCreated))
		Expect(made.Body).To(ContainSubstring(`"endsAt":"2026-12-23T12:00:00Z"`))

		set := func(password string) *httptest.ResponseRecorder {
			return sut.Browser().call(http.MethodPost, "/api/v1/password", `{"token":"`+tokenIn(made)+`","password":"`+password+`"}`)
		}
		Expect(set("too short")).To(refuse(http.StatusUnprocessableEntity, `"place":"body.password"`))
		Expect(set("a password quite new").Code).To(Equal(http.StatusNoContent))
		Expect(set("a password quite new")).To(refuse(http.StatusNotFound, accounts.ErrLink.Error()))
		sut.After(10 * time.Minute)
		Expect(zoe.Me().Code).To(Equal(http.StatusUnauthorized))
		Expect(zoe.LogIn("zoe@acme.example", "a password quite new").Code).To(Equal(http.StatusNoContent))

		bolt, bob := sut.OrganizationOf("Bolt", "bob@bolt.example")
		Expect(sut.users.AddMember(context.Background(), idFrom(bolt), idFrom(bob.IDOf("zoe@acme.example")), accounts.Viewer)).To(Succeed())
		Expect(jan.call(http.MethodPost, link, "")).To(refuse(http.StatusConflict, "another organization"))
	})

	It("let nobody in with a session that was just ended", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		stolen := jan.In(jan.organizations...)

		Expect(jan.LogOut().Code).To(Equal(http.StatusNoContent))

		Expect(stolen.call(http.MethodGet, "/api/v1/members", "")).To(refuse(http.StatusUnauthorized, "log in first"))
		Expect(stolen.cookie).To(BeNil())
	})

	It("take nothing from an admin who is removed while their call arrives", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		invitations := "/api/v1/invitations"
		mal := sut.Join(tokenIn(jan.call(http.MethodPost, invitations, `{"email":"mal@acme.example","role":"admin"}`)), "mal@acme.example")
		malID := jan.IDOf("mal@acme.example")

		reply := mal.send(http.MethodPost, invitations, readerFunc(func(into []byte) (int, error) {
			jan.call(http.MethodDelete, "/api/v1/members/"+malID, "")
			return copy(into, `{"email":"mal@acme.example","role":"admin"}`), io.EOF
		}))

		Expect(reply).To(refuse(http.StatusNotFound, accounts.ErrNotFound.Error()))
		Expect(jan.call(http.MethodGet, invitations, "").Body).To(MatchJSON(`{"invitations":[]}`))
	})

	It("take nothing from an admin who becomes a viewer while their call arrives", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		invitations := "/api/v1/invitations"
		mal := sut.Join(tokenIn(jan.call(http.MethodPost, invitations, `{"email":"mal@acme.example","role":"admin"}`)), "mal@acme.example")
		member := "/api/v1/members/" + jan.IDOf("mal@acme.example")

		reply := mal.send(http.MethodPut, member, readerFunc(func(into []byte) (int, error) {
			jan.call(http.MethodPut, member, `{"role":"viewer"}`)
			return copy(into, `{"role":"admin"}`), io.EOF
		}))

		Expect(reply).To(refuse(http.StatusForbidden, "your role does not allow this"))
	})

	It("log every change with who made it, and no secret", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		invited := jan.call(http.MethodPost, "/api/v1/invitations", `{"email":"zoe@acme.example","role":"viewer"}`)
		sut.Join(tokenIn(invited), "zoe@acme.example")
		eva, janID, zoe := jan.IDOf("eva@acme.example"), jan.IDOf("jan@acme.example"), jan.IDOf("zoe@acme.example")
		member := "/api/v1/members/" + zoe
		link := jan.call(http.MethodPost, member+"/password-link", "")
		sut.Browser().call(http.MethodPost, "/api/v1/password", `{"token":"`+tokenIn(link)+`","password":"`+evasPassword+`"}`)
		jan.call(http.MethodPut, member, `{"role":"viewer"}`)
		jan.call(http.MethodDelete, member, "")
		again := jan.call(http.MethodPost, "/api/v1/invitations", `{"email":"zoe@acme.example","role":"viewer"}`)
		id := partOf(again, "invitation", "id")
		jan.call(http.MethodDelete, "/api/v1/invitations/"+id, "")

		by := func(user string) string { return ` user.id=` + user + ` client.address=192.0.2.1` }
		in := ` organization.id=` + acme
		for _, line := range []string{
			`"organization created"` + by(eva) + in,
			`"invitation made"` + by(eva) + in + ` invitation.id=\S+ role=admin`,
			`"invitation accepted"` + by(janID) + in,
			`"invitation made"` + by(janID) + in + ` invitation.id=\S+ role=viewer`,
			`"invitation accepted"` + by(zoe) + in,
			`"password link made"` + by(janID) + in + ` member.id=` + zoe,
			`"password set"` + by(zoe),
			`"role changed"` + by(janID) + in + ` member.id=` + zoe + ` role=viewer`,
			`"member removed"` + by(janID) + in + ` member.id=` + zoe,
			`"invitation withdrawn"` + by(janID) + in + ` invitation.id=` + id,
		} {
			Expect(sut.log).To(gbytes.Say("msg=" + line + `\n`))
		}
		for _, secret := range []string{"@", "horse", tokenIn(invited), tokenIn(link)} {
			Expect(string(sut.log.Contents())).NotTo(ContainSubstring(secret))
		}
	})
})

// companySUT is the admin API with the server admin Eva logged in, and more
// browsers where a test needs them.
type companySUT struct {
	browserSUT

	eva browserSUT
}

func forCompany() companySUT {
	eva := forBrowserOfEva()
	return companySUT{eva.Browser(), eva}
}

// Browser is another browser, where nobody is logged in.
func (s browserSUT) Browser() browserSUT {
	other := *s.browser
	other.cookie, other.organizations = nil, nil
	return browserSUT{&other}
}

func (s companySUT) CreateOrganization(name string) string {
	reply := s.eva.call(http.MethodPost, "/api/v1/organizations", `{"name":"`+name+`"}`)
	Expect(reply.Code).WithOffset(1).To(Equal(http.StatusCreated))
	return partOf(reply, "id")
}

// OrganizationOf makes an organization, and gives its id and the browser of
// its first admin.
func (s companySUT) OrganizationOf(name, admin string) (string, browserSUT) {
	id := s.CreateOrganization(name)
	return id, s.Join(tokenIn(s.eva.call(http.MethodPost, "/api/v1/organizations/"+id+"/first-admin", `{"email":"`+admin+`"}`)), admin)
}

func (s companySUT) Accept(token, password string) *httptest.ResponseRecorder {
	return s.call(http.MethodPost, "/api/v1/invitation/accept", `{"token":"`+token+`","password":"`+password+`"}`)
}

// Join accepts an invitation with Jan's password, and gives the browser where
// the new member is logged in.
func (s companySUT) Join(token, email string) browserSUT {
	Expect(s.Accept(token, jansPassword).Code).WithOffset(1).To(Equal(http.StatusNoContent))
	browser := s.Browser()
	Expect(browser.LogIn(email, jansPassword).Code).WithOffset(1).To(Equal(http.StatusNoContent))
	return browser.In(s.firstOf(email))
}

func (s companySUT) firstOf(email string) string {
	memberships, err := s.users.Memberships(context.Background(), idFrom(s.IDOf(email)))
	Expect(err).NotTo(HaveOccurred())
	return memberships[0].Organization.ID.String()
}

func tokenIn(reply *httptest.ResponseRecorder) string { return partOf(reply, "token") }

// partOf is a text in a reply's JSON object, found by the names on the way.
func partOf(reply *httptest.ResponseRecorder, names ...string) string {
	var part any
	Expect(json.Unmarshal(reply.Body.Bytes(), &part)).WithOffset(2).To(Succeed(), reply.Body.String())
	for _, name := range names {
		Expect(part).WithOffset(2).To(HaveKey(name), reply.Body.String())
		part = part.(map[string]any)[name]
	}
	return part.(string)
}

// readerFunc is a body that is made when it is read.
type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(into []byte) (int, error) { return f(into) }

func refuse(status int, why string) OmegaMatcher {
	return SatisfyAll(HaveField("Code", status), HaveField("Body.String()", ContainSubstring(why)))
}
