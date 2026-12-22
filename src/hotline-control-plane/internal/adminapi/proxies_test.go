package adminapi_test

import (
	"context"
	"net/http"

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

// ProxyTokens are those of an organization.
func (s browserSUT) ProxyTokens(organization string) []proxies.Token {
	tokens, err := s.proxies.Tokens(context.Background(), idFrom(organization))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return tokens
}
