package adminapi_test

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/accounts"
)

var _ = Describe("API keys over HTTP", func() {
	It("are made by an admin, who sees the key once, and listed with when they were used", func() {
		sut := forKeys()

		made := sut.MakeKey(`{"name":"Shop platform","capabilities":["proxies:read","integrations:write"],"endsAt":"2027-01-02T13:00:00+01:00"}`)

		Expect(made.Code).To(Equal(http.StatusCreated))
		key := partOf(made, "key")
		listed := `{"id":"` + idOfKey(made) + `","name":"Shop platform","capabilities":["integrations:write","proxies:read"],"endsAt":"2027-01-02T12:00:00Z","createdAt":"2026-12-22T12:00:00Z"`
		Expect(made.Body).To(MatchJSON(`{"apiKey":` + listed + `},"key":"` + key + `"}`))
		Expect(sut.Keys()).To(MatchJSON(`{"apiKeys":[` + listed + `}]}`))
		sut.Program(key).call(http.MethodGet, "/api/v1/proxies", "")
		Expect(sut.Keys()).To(MatchJSON(`{"apiKeys":[` + listed + `,"lastUsedAt":"2026-12-22T12:00:00Z"}]}`))
	})

	DescribeTable("are not made when a rule is broken",
		func(body, field string) {
			sut := forKeys()

			reply := sut.MakeKey(body)

			Expect(reply.Code).To(Equal(http.StatusUnprocessableEntity))
			Expect(reply.Body.String()).To(ContainSubstring(`"place":"` + field))
			Expect(sut.Keys()).To(MatchJSON(`{"apiKeys":[]}`))
		},
		Entry("with an empty name", `{"name":" ","capabilities":["proxies:read"]}`, "body.name"),
		Entry("with no capability", `{"name":"Shop","capabilities":[]}`, "body.capabilities"),
		Entry("with a capability that no key has", `{"name":"Shop","capabilities":["users:write"]}`, "body.capabilities"),
		Entry("with an end that is over", `{"name":"Shop","capabilities":["proxies:read"],"endsAt":"2026-12-22T12:00:00Z"}`, "body.endsAt"),
	)

	It("have names of their own, and are deleted once", func() {
		sut := forKeys()
		body := `{"name":"Shop","capabilities":["proxies:read"]}`
		id := idOfKey(sut.MakeKey(body))

		Expect(sut.MakeKey(body).Code).To(Equal(http.StatusConflict))
		Expect(sut.DeleteKey(id).Code).To(Equal(http.StatusNoContent))
		Expect(sut.DeleteKey(id).Code).To(Equal(http.StatusNotFound))
		Expect(sut.MakeKey(body).Code).To(Equal(http.StatusCreated))
	})

	It("let a program do what the key can, and tell what it cannot", func() {
		sut := forKeys()
		program := sut.ProgramWith("specs:write", "apis:write")

		spec := program.ReadySpec("orders")
		program.AddAPI("orders-live", spec, "api.orders.example")
		refused := program.call(http.MethodGet, "/api/v1/apis", "")

		Expect(refused.Code).To(Equal(http.StatusForbidden))
		Expect(refused.Body).To(MatchJSON(`{"title":"Forbidden","status":403,"detail":"the API key does not have the capability apis:read"}`))
		Expect(sut.call(http.MethodGet, "/api/v1/apis", "").Body.String()).To(ContainSubstring("orders-live"))
	})

	It("make no call that needs a user, whatever they can", func() {
		sut := forKeys()

		refused := sut.ProgramWith("proxies:read").call(http.MethodGet, "/api/v1/members", "")

		Expect(refused.Code).To(Equal(http.StatusForbidden))
		Expect(refused.Body.String()).To(ContainSubstring("no API key may make this call"))
	})

	It("are not meant by the password of a proxy in front, so a user is asked to log in", func() {
		sut := forKeys()

		Expect(sut.PasswordOfAProxy().call(http.MethodGet, "/api/v1/me", "").Code).To(Equal(http.StatusUnauthorized))
	})

	It("count alone, even next to the session of an admin", func() {
		sut := forKeys()
		both := sut.ProgramWith("proxies:read")
		both.cookie = sut.cookie

		Expect(both.call(http.MethodGet, "/api/v1/apis", "").Code).To(Equal(http.StatusForbidden))
		Expect(both.call(http.MethodGet, "/api/v1/members", "").Code).To(Equal(http.StatusForbidden))
	})

	It("say which organization a call is for, which the header may name too", func() {
		sut := forKeys()
		program := sut.ProgramWith("proxies:read")

		Expect(program.In(sut.acme).call(http.MethodGet, "/api/v1/proxies", "").Code).To(Equal(http.StatusOK))
		Expect(program.In(uuid.NewV7().String()).call(http.MethodGet, "/api/v1/proxies", "")).To(refuse(http.StatusNotFound, accounts.ErrNotFound.Error()))
		Expect(program.In(sut.acme, sut.acme).call(http.MethodGet, "/api/v1/proxies", "")).To(refuse(http.StatusUnprocessableEntity, `"place":"header.X-Org","detail":"is given more than once"`))
		Expect(program.In("Acme").call(http.MethodGet, "/api/v1/proxies", "")).To(refuse(http.StatusUnprocessableEntity, `"place":"header.X-Org","detail":"must be a UUID"`))
	})

	It("log who made one, what a program changed with it and who was refused, and never the key", func() {
		sut := forKeys()
		made := sut.MakeKey(`{"name":"Shop","capabilities":["apis:write","specs:write"]}`)
		id, secret := idOfKey(made), partOf(made, "key")
		Expect(sut.log).To(gbytes.Say(`msg="API key made" user.id=` + sut.IDOf("eva@acme.example") + ` client.address=192.0.2.1 organization.id=` + sut.acme + ` api_key.id=` + id + ` capabilities="\[apis:write specs:write\]"\n`))
		program := sut.Program(secret)
		program.AddSpec("orders")
		Expect(sut.log).To(gbytes.Say(` caller.api_key.id=` + id + ` client.address=192.0.2.1`))
		sut.DeleteKey(id)
		Expect(sut.log).To(gbytes.Say(`msg="API key deleted" user.id=.* api_key.id=` + id + `\n`))

		Expect(program.call(http.MethodGet, "/api/v1/apis", "").Body).To(MatchJSON(`{"title":"Unauthorized","status":401,"detail":"the API key is wrong, deleted or has ended"}`))

		Expect(sut.log).To(gbytes.Say(`level=WARN msg="API key refused" client.address=192.0.2.1\n`))
		Expect(string(sut.log.Contents())).NotTo(ContainSubstring(secret))
	})

	It("are not said to be wrong when the store fails", func() {
		sut := forKeys()
		program := sut.ProgramWith("apis:read")
		sut.store.down = true

		Expect(program.call(http.MethodGet, "/api/v1/apis", "").Code).To(Equal(http.StatusInternalServerError))
	})
})

// keysSUT is the browser of Eva, the admin of Acme.
type keysSUT struct {
	browserSUT

	acme string
}

func forKeys() keysSUT {
	eva := forBrowserOfEva()
	acme := eva.JoinEva("Acme", accounts.Admin)
	return keysSUT{eva, acme}
}

func (s keysSUT) MakeKey(body string) *httptest.ResponseRecorder {
	return s.call(http.MethodPost, "/api/v1/api-keys", body)
}

func (s keysSUT) DeleteKey(id string) *httptest.ResponseRecorder {
	return s.call(http.MethodDelete, "/api/v1/api-keys/"+id, "")
}

func (s keysSUT) Keys() string { return s.call(http.MethodGet, "/api/v1/api-keys", "").Body.String() }

func (s keysSUT) ProgramWith(capabilities ...string) browserSUT {
	_, program := s.ProgramOf(time.Time{}, capabilities...)
	return program
}

// PasswordOfAProxy is a browser that is not logged in, and sends the password
// that a proxy in front asked for.
func (s keysSUT) PasswordOfAProxy() browserSUT {
	other := s.Browser()
	other.authorization = "Basic ZXZhOmhvcnNl"
	return other
}

// Program calls with an API key in place of a login.
func (s browserSUT) Program(key string) browserSUT {
	program := s.Browser()
	program.authorization = "Bearer " + key
	return program
}

// ProgramOf makes an API key, named after its first capability, and
// gives its ID and a program that calls with it.
func (s browserSUT) ProgramOf(end time.Time, capabilities ...string) (string, browserSUT) {
	body := map[string]any{"name": fmt.Sprint(len(capabilities), " capabilities, first ", capabilities[0]), "capabilities": capabilities}
	if !end.IsZero() {
		body["endsAt"] = end
	}
	text, err := json.Marshal(body)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	made := s.call(http.MethodPost, "/api/v1/api-keys", string(text))
	Expect(made.Code).WithOffset(1).To(Equal(http.StatusCreated), made.Body.String())
	return idOfKey(made), s.Program(partOf(made, "key"))
}

func idOfKey(made *httptest.ResponseRecorder) string {
	var body struct{ APIKey struct{ ID string } }
	Expect(json.Unmarshal(made.Body.Bytes(), &body, json.MatchCaseInsensitiveNames(true))).WithOffset(1).To(Succeed())
	return path.Base(body.APIKey.ID)
}
