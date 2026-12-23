package adminapi_test

import (
	"encoding/json/v2"
	"net/http"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/integrations"
)

var _ = Describe("Apis through the admin API", func() {
	It("are added, changed and deleted, and logged with who did it", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		spec := jan.AddSpec(acme, "adyen")
		apis := within(acme, "/apis")

		added := jan.call(http.MethodPost, apis, `{"name":"adyen","hosts":["Checkout.adyen.com"],"specId":"`+spec+`"}`)

		Expect(added.Code).To(Equal(http.StatusCreated))
		id := partOf(added, "id")
		Expect(added.Body).To(MatchJSON(`{"id":"` + id + `","name":"adyen","hosts":["checkout.adyen.com"],"specId":"` + spec + `","integrationCount":0,"createdAt":"2026-12-22T12:00:00Z"}`))
		Expect(jan.call(http.MethodGet, apis, "").Body).To(MatchJSON(`{"apis":[` + added.Body.String() + `]}`))
		changed := jan.call(http.MethodPut, apis+"/"+id, `{"name":"adyen-live","hosts":["live.adyen.com"],"specId":"`+spec+`"}`)
		Expect(changed.Body.String()).To(ContainSubstring(`"name":"adyen-live"`))
		Expect(jan.call(http.MethodGet, apis+"/"+id, "").Body).To(MatchJSON(changed.Body.String()))
		Expect(jan.call(http.MethodDelete, apis+"/"+id, "").Code).To(Equal(http.StatusNoContent))
		Expect(jan.call(http.MethodGet, apis+"/"+id, "")).To(refuse(http.StatusNotFound, integrations.ErrAPINotFound.Error()))

		by := ` user.id=` + jan.IDOf("jan@acme.example") + ` client.address=192.0.2.1 organization.id=` + acme + ` api.id=` + id + `\n`
		for _, done := range []string{"api added", "api changed", "api deleted"} {
			Expect(sut.log).To(gbytes.Say(`msg="` + done + `"` + by))
		}
	})

	It("say what is wrong with them", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		spec := jan.AddSpec(acme, "adyen")
		first, second := jan.AddAPI(acme, "adyen", spec, "live.adyen.com"), jan.AddAPI(acme, "stripe", spec, "api.stripe.com")
		jan.Register(acme, "Local Hobby", first, second)
		apis := within(acme, "/apis")

		add := func(name, host, spec string) string {
			return `{"name":"` + name + `","hosts":["` + host + `"],"specId":"` + spec + `"}`
		}
		Expect(jan.call(http.MethodPost, apis, add("adyen", "example.com", spec))).To(refuse(http.StatusConflict, integrations.ErrAPINameTaken.Error()))
		Expect(jan.call(http.MethodPost, apis, add("more", "https://example.com", spec))).To(refuse(http.StatusUnprocessableEntity, `"place":"body.hosts"`))
		Expect(jan.call(http.MethodPost, apis, add("more", "example.com", uuid.NewV7().String()))).To(refuse(http.StatusUnprocessableEntity, `"place":"body.specId"`))
		Expect(jan.call(http.MethodPut, apis+"/"+first, add("adyen", "api.stripe.com", spec))).To(refuse(http.StatusConflict, integrations.ErrHostUsed.Error()))
		Expect(jan.call(http.MethodDelete, apis+"/"+first, "")).To(refuse(http.StatusConflict, integrations.ErrAPIUsed.Error()))
	})
})

var _ = Describe("Integrations through the admin API", func() {
	It("are registered, changed and deleted, and logged with who did it", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		api := jan.AddAPI(acme, "adyen", jan.AddSpec(acme, "adyen"), "live.adyen.com")
		shops := within(acme, "/integrations")

		added := jan.call(http.MethodPost, shops, `{"name":"Local Hobby","apiIds":["`+api+`"],"tags":{"env":"prod"}}`)

		Expect(added.Code).To(Equal(http.StatusCreated))
		id := partOf(added, "id")
		Expect(added.Body).To(MatchJSON(`{"id":"` + id + `","name":"Local Hobby","apiIds":["` + api + `"],"tags":{"env":"prod"},"createdAt":"2026-12-22T12:00:00Z"}`))
		changed := jan.call(http.MethodPut, shops+"/"+id, `{"name":"Local Hobby Inc","apiIds":["`+api+`"]}`)
		Expect(changed.Body.String()).To(And(ContainSubstring(`"name":"Local Hobby Inc"`), ContainSubstring(`"tags":{}`)))
		Expect(jan.call(http.MethodGet, shops+"/"+id, "").Body).To(MatchJSON(changed.Body.String()))
		Expect(jan.call(http.MethodDelete, shops+"/"+id, "").Code).To(Equal(http.StatusNoContent))
		Expect(jan.call(http.MethodGet, shops+"/"+id, "")).To(refuse(http.StatusNotFound, integrations.ErrNotFound.Error()))

		by := ` user.id=` + jan.IDOf("jan@acme.example") + ` client.address=192.0.2.1 organization.id=` + acme + ` hotline.integration.id=` + id + `\n`
		for _, done := range []string{"integration registered", "integration changed", "integration deleted"} {
			Expect(sut.log).To(gbytes.Say(`msg="` + done + `"` + by))
		}
	})

	It("are listed page by page, and searched", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		spec := jan.AddSpec(acme, "adyen")
		adyen, stripe := jan.AddAPI(acme, "adyen", spec, "live.adyen.com"), jan.AddAPI(acme, "stripe", spec, "api.stripe.com")
		for _, name := range []string{"Bakery & Sons", "Hobby", "Zoo"} {
			jan.Register(acme, name, adyen)
		}
		jan.Register(acme, "Museum", stripe)

		Expect(jan.Listed(acme, "")).To(Equal(listed{names: []string{"Bakery & Sons", "Hobby", "Museum", "Zoo"}}))
		Expect(jan.Listed(acme, "?limit=1")).To(Equal(listed{names: []string{"Bakery & Sons"}, next: "Bakery & Sons"}))
		Expect(jan.Listed(acme, "?limit=2&after=Bakery+%26+Sons&apiId="+adyen)).To(Equal(listed{names: []string{"Hobby", "Zoo"}}))
		Expect(jan.Listed(acme, "?search=o&limit=2")).To(Equal(listed{names: []string{"Bakery & Sons", "Hobby"}, next: "Hobby"}))
		Expect(jan.Listed(acme, "?search=nobody")).To(Equal(listed{names: []string{}}))
	})

	It("say what is wrong with them, and which has the name already", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		api := jan.AddAPI(acme, "adyen", jan.AddSpec(acme, "adyen"), "live.adyen.com")
		id := jan.Register(acme, "Local Hobby", api)
		shops := within(acme, "/integrations")

		again := jan.call(http.MethodPost, shops, `{"name":"Local Hobby","apiIds":["`+api+`"]}`)
		Expect(again).To(refuse(http.StatusConflict, "has this name"))
		Expect(partOf(again, "existingId")).To(Equal(id))
		Expect(jan.call(http.MethodPost, shops, `{"name":" ","apiIds":["`+api+`"]}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.name"`))
		Expect(jan.call(http.MethodPost, shops, `{"name":"Zoo","apiIds":["`+api+`"],"tags":{"a=b":""}}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.tags"`))
		Expect(jan.call(http.MethodPut, shops+"/"+id, `{"name":"Zoo","apiIds":["`+uuid.NewV7().String()+`"]}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.apiIds"`))
	})
})

// AddSpec adds a spec that still waits for its file, and gives its ID.
func (s browserSUT) AddSpec(organization, name string) string {
	return partOf(s.call(http.MethodPost, within(organization, "/specs"), `{"name":"`+name+`"}`), "version", "specId")
}

// AddAPI adds an api with one host, and gives its ID.
func (s browserSUT) AddAPI(organization, name, spec, host string) string {
	return partOf(s.call(http.MethodPost, within(organization, "/apis"), `{"name":"`+name+`","hosts":["`+host+`"],"specId":"`+spec+`"}`), "id")
}

// Register registers an integration, and gives its ID.
func (s browserSUT) Register(organization, name string, apis ...string) string {
	body, err := json.Marshal(map[string]any{"name": name, "apiIds": apis})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return partOf(s.call(http.MethodPost, within(organization, "/integrations"), string(body)), "id")
}

// listed is a page of integrations.
type listed struct {
	names []string
	next  string
}

func (s browserSUT) Listed(organization, query string) listed {
	var page struct {
		Integrations []struct{ Name string } `json:"integrations"`
		Next         string                  `json:"next"`
	}
	reply := s.call(http.MethodGet, within(organization, "/integrations")+query, "")
	Expect(json.Unmarshal(reply.Body.Bytes(), &page, json.MatchCaseInsensitiveNames(true))).WithOffset(1).To(Succeed(), reply.Body.String())
	names := []string{}
	for _, one := range page.Integrations {
		names = append(names, one.Name)
	}
	return listed{names, page.Next}
}
