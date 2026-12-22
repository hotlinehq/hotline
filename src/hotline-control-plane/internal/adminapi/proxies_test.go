package adminapi_test

import (
	"context"
	"net/http"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/proxies"
)

var _ = Describe("Proxy tokens through the admin API", func() {
	It("are made with a secret that is shown once", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		tokens := "/api/v1/organizations/" + acme + "/proxy-tokens"

		made := jan.call(http.MethodPost, tokens, `{"name":"prod sidecars","tags":{"env":"prod"}}`)

		Expect(made.Code).To(Equal(http.StatusCreated))
		id := partOf(made, "proxyToken", "id")
		token := `{"id":"` + id + `","name":"prod sidecars","tags":{"env":"prod"},"createdAt":"2026-12-22T12:00:00Z"}`
		Expect(tokenIn(made)).To(HavePrefix("hotline_proxy_"))
		Expect(made.Body).To(MatchJSON(`{"proxyToken":` + token + `,"token":"` + tokenIn(made) + `"}`))
		Expect(jan.call(http.MethodGet, tokens, "").Body).To(MatchJSON(`{"proxyTokens":[` + token + `]}`))
	})

	It("go with the address proxies connect to", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		Expect(jan.call(http.MethodGet, "/api/v1/opamp-server", "").Body).To(MatchJSON(`{"url":"wss://hotline.acme.example/v1/opamp"}`))
	})

	It("may leave out the tags", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		Expect(jan.call(http.MethodPost, "/api/v1/organizations/"+acme+"/proxy-tokens", `{"name":"prod"}`).Body).To(ContainSubstring(`"tags":{}`))
	})

	It("are deleted, and logged with who did it and no secret", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		tokens := "/api/v1/organizations/" + acme + "/proxy-tokens"
		made := jan.call(http.MethodPost, tokens, `{"name":"prod sidecars","tags":{"env":"prod"}}`)
		id := partOf(made, "proxyToken", "id")

		Expect(jan.call(http.MethodDelete, tokens+"/"+id, "").Code).To(Equal(http.StatusNoContent))

		Expect(jan.call(http.MethodGet, tokens, "").Body).To(MatchJSON(`{"proxyTokens":[]}`))
		Expect(jan.call(http.MethodDelete, tokens+"/"+id, "")).To(refuse(http.StatusNotFound, proxies.ErrNotFound.Error()))
		by := ` user.id=` + jan.IDOf("jan@acme.example") + ` client.address=192.0.2.1 organization.id=` + acme + ` proxy_token.id=` + id + `\n`
		Expect(sut.log).To(gbytes.Say(`msg="proxy token made"` + by))
		Expect(sut.log).To(gbytes.Say(`msg="proxy token deleted"` + by))
		Expect(string(sut.log.Contents())).NotTo(ContainSubstring("hotline_proxy_"))
	})

	It("say what is wrong with a name or a tag", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		tokens := "/api/v1/organizations/" + acme + "/proxy-tokens"
		jan.call(http.MethodPost, tokens, `{"name":"prod"}`)

		Expect(jan.call(http.MethodPost, tokens, `{"name":"prod"}`)).To(refuse(http.StatusConflict, proxies.ErrNameTaken.Error()))
		Expect(jan.call(http.MethodPost, tokens, `{"name":" "}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.name"`))
		Expect(jan.call(http.MethodPost, tokens, `{"name":"more","tags":{"a=b":"c"}}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.tags"`))
	})
})

var _ = Describe("Proxies through the admin API", func() {
	It("are listed with how they are", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		token := partOf(jan.call(http.MethodPost, "/api/v1/organizations/"+acme+"/proxy-tokens", `{"name":"prod","tags":{"env":"prod"}}`), "proxyToken", "id")
		id := sut.ConnectProxy(acme, map[string]string{"env": "staging"})

		Expect(jan.call(http.MethodGet, "/api/v1/organizations/"+acme+"/proxies", "").Body).To(MatchJSON(`{"proxies":[{
			"id":"` + id + `","proxyTokenId":"` + token + `","tags":{"env":"staging"},"version":"0.9.0","connected":true,"lastSeenAt":"2026-12-22T12:00:00Z",
			"state":"refused","problem":"the proxy token asks for the tag env=prod, and the proxy has env=staging"}]}`))
	})

	It("are none at first", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		Expect(jan.call(http.MethodGet, "/api/v1/organizations/"+acme+"/proxies", "").Body).To(MatchJSON(`{"proxies":[]}`))
	})
})

// ConnectProxy has a proxy with the tags connect with the organization's
// first token, and gives its ID.
func (s browserSUT) ConnectProxy(organization string, tags map[string]string) string {
	id := uuid.NewV7()
	_, _, err := s.proxies.Report(context.Background(), s.ProxyTokens(organization)[0],
		proxies.Report{Proxy: id, Connection: uuid.NewV7(), Tags: tags, Version: "0.9.0"})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return id.String()
}

// Proxies are those of an organization.
func (s browserSUT) Proxies(organization string) []proxies.Proxy {
	list, err := s.proxies.List(context.Background(), idFrom(organization))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return list
}

// ProxyTokens are those of an organization.
func (s browserSUT) ProxyTokens(organization string) []proxies.Token {
	tokens, err := s.proxies.Tokens(context.Background(), idFrom(organization))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return tokens
}
