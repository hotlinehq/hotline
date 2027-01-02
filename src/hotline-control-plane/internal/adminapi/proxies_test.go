package adminapi_test

import (
	"context"
	"encoding/json"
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
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		made := jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"prod sidecars","tags":{"env":"prod"}}`)

		Expect(made.Code).To(Equal(http.StatusCreated))
		id := partOf(made, "proxyToken", "id")
		token := `{"id":"` + id + `","name":"prod sidecars","tags":{"env":"prod"},"createdAt":"2026-12-22T12:00:00Z"}`
		Expect(tokenIn(made)).To(HavePrefix("hotline_proxy_"))
		Expect(made.Body).To(MatchJSON(`{"proxyToken":` + token + `,"token":"` + tokenIn(made) + `"}`))
		Expect(jan.call(http.MethodGet, "/api/v1/proxy-tokens", "").Body).To(MatchJSON(`{"proxyTokens":[` + token + `]}`))
	})

	It("go with the address proxies connect to", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		Expect(jan.call(http.MethodGet, "/api/v1/opamp-server", "").Body).To(MatchJSON(`{"url":"wss://hotline.acme.example/v1/opamp"}`))
	})

	It("may leave out the tags", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		Expect(jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"prod"}`).Body).To(ContainSubstring(`"tags":{}`))
	})

	It("are deleted, and logged with who did it and no secret", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		made := jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"prod sidecars","tags":{"env":"prod"}}`)
		id := partOf(made, "proxyToken", "id")

		Expect(jan.call(http.MethodDelete, "/api/v1/proxy-tokens/"+id, "").Code).To(Equal(http.StatusNoContent))

		Expect(jan.call(http.MethodGet, "/api/v1/proxy-tokens", "").Body).To(MatchJSON(`{"proxyTokens":[]}`))
		Expect(jan.call(http.MethodDelete, "/api/v1/proxy-tokens/"+id, "")).To(refuse(http.StatusNotFound, proxies.ErrNotFound.Error()))
		by := ` user.id=` + jan.IDOf("jan@acme.example") + ` client.address=192.0.2.1 organization.id=` + acme + ` proxy_token.id=` + id + `\n`
		Expect(sut.log).To(gbytes.Say(`msg="proxy token made"` + by))
		Expect(sut.log).To(gbytes.Say(`msg="proxy token deleted"` + by))
		Expect(string(sut.log.Contents())).NotTo(ContainSubstring("hotline_proxy_"))
	})

	It("say what is wrong with a name or a tag", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"prod"}`)

		Expect(jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"prod"}`)).To(refuse(http.StatusConflict, proxies.ErrNameTaken.Error()))
		Expect(jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":" "}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.name"`))
		Expect(jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"more","tags":{"a=b":"c"}}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.tags"`))
	})
})

var _ = Describe("Proxies through the admin API", func() {
	It("are listed with how they are", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		token := partOf(jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"prod","tags":{"env":"prod"}}`), "proxyToken", "id")
		id := sut.ConnectProxy(acme, map[string]string{"env": "staging"})

		Expect(jan.call(http.MethodGet, "/api/v1/proxies", "").Body).To(MatchJSON(`{"proxies":[{
			"id":"` + id + `","proxyTokenId":"` + token + `","tags":{"env":"staging"},"version":"0.9.0","runtime":"go1.27.4","serviceInstanceId":"run-1","connected":true,"lastSeenAt":"2026-12-22T12:00:00Z",
			"state":"refused","problem":"the proxy token asks for the tag env=prod, and the proxy has env=staging"}],
			"counts":{"all":1,"attention":1,"connected":1,"notConnected":0}}`))
	})

	It("are listed a page at a time, 50 when no limit is asked for", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"prod"}`)
		ids := make([]string, 51)
		for i := range ids {
			ids[i] = sut.ConnectProxy(acme, map[string]string{})
		}

		first, next := jan.ProxyPage("")
		Expect(first).To(Equal(ids[:50]))
		Expect(next).To(Equal(ids[49]))
		last, next := jan.ProxyPage("?limit=2&after=" + ids[49])
		Expect(last).To(Equal(ids[50:]))
		Expect(next).To(BeEmpty(), "the last page has none")
		Expect(jan.call(http.MethodGet, "/api/v1/proxies?limit=501", "")).To(refuse(http.StatusUnprocessableEntity, `"place":"query.limit"`))
	})

	It("are found by view and search, and counted by view", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"prod","tags":{"env":"prod"}}`)
		refused := sut.ConnectProxy(acme, map[string]string{"env": "staging"})
		prod := sut.ConnectProxy(acme, map[string]string{"env": "prod", "region": "eu"})

		attention, _ := jan.ProxyPage("?view=attention")
		Expect(attention).To(Equal([]string{refused}))
		found, _ := jan.ProxyPage("?search=REGION=eu")
		Expect(found).To(Equal([]string{prod}))
		Expect(jan.call(http.MethodGet, "/api/v1/proxies?search=none", "").Body.String()).To(ContainSubstring(`"counts":{"all":2,"attention":1,"connected":2,"notConnected":0}`), "whatever the search")
		Expect(jan.call(http.MethodGet, "/api/v1/proxies?view=gone", "")).To(refuse(http.StatusUnprocessableEntity, `"place":"query.view"`))
	})

	It("are none at first", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		Expect(jan.call(http.MethodGet, "/api/v1/proxies", "").Body).To(MatchJSON(`{"proxies":[],"counts":{"all":0,"attention":0,"connected":0,"notConnected":0}}`))
	})
})

// ConnectProxy has a proxy with the tags connect with the organization's
// first token, and gives its ID.
func (s browserSUT) ConnectProxy(organization string, tags map[string]string) string {
	id := uuid.NewV7()
	_, _, err := s.proxies.Report(context.Background(), s.ProxyTokens(organization)[0],
		proxies.Report{Proxy: id, Connection: uuid.NewV7(), Tags: tags, Version: "0.9.0", Runtime: "go1.27.4", ServiceInstanceID: "run-1"})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return id.String()
}

// ProxyFails has a proxy connect, and say that it cannot use the config it
// was sent.
func (s browserSUT) ProxyFails(organization, problem string) {
	id := uuid.NewV7()
	report := proxies.Report{Proxy: id, Connection: uuid.NewV7(), Tags: map[string]string{}, Version: "0.9.0", ServiceInstanceID: "run-" + id.String()}
	sent, _, err := s.proxies.Report(context.Background(), s.ProxyTokens(organization)[0], report)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	report.Config, report.Problem = sent.Config, problem
	_, _, err = s.proxies.Report(context.Background(), s.ProxyTokens(organization)[0], report)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// Proxies are those of an organization.
func (s browserSUT) Proxies(organization string) []proxies.Proxy {
	list, _, err := s.proxies.List(context.Background(), idFrom(organization), proxies.Query{Limit: 20_000})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return list
}

// ProxyPage lists the proxies with a query, and gives their IDs and the next.
func (s browserSUT) ProxyPage(query string) (ids []string, next string) {
	reply := s.call(http.MethodGet, "/api/v1/proxies"+query, "")
	Expect(reply.Code).WithOffset(1).To(Equal(http.StatusOK), reply.Body.String())
	var page struct {
		Proxies []struct{ ID string }
		Next    string
	}
	Expect(json.Unmarshal(reply.Body.Bytes(), &page)).WithOffset(1).To(Succeed())
	for _, proxy := range page.Proxies {
		ids = append(ids, proxy.ID)
	}
	return ids, page.Next
}

// ProxyTokens are those of an organization.
func (s browserSUT) ProxyTokens(organization string) []proxies.Token {
	tokens, err := s.proxies.Tokens(context.Background(), idFrom(organization))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return tokens
}
