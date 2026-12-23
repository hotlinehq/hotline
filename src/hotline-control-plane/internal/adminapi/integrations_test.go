package adminapi_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"path"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/specs"
)

var _ = Describe("Apis through the admin API", func() {
	It("are added, changed and deleted, and logged with who did it", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		spec := jan.ReadySpec("adyen")
		apis := "/api/v1/apis"

		added := jan.call(http.MethodPost, apis, `{"name":"adyen","hosts":["Checkout.adyen.com"],"specVersionId":"`+spec+`"}`)

		Expect(added.Code).To(Equal(http.StatusCreated))
		id := partOf(added, "id")
		Expect(added.Body).To(MatchJSON(`{"id":"` + id + `","name":"adyen","hosts":["checkout.adyen.com"],"specVersionId":"` + spec + `","specId":"` + jan.SpecOf(spec) + `","specName":"adyen","specVersionNumber":1,"integrationCount":0,"createdAt":"2026-12-22T12:00:00Z"}`))
		Expect(jan.call(http.MethodGet, apis, "").Body).To(MatchJSON(`{"apis":[` + added.Body.String() + `]}`))
		changed := jan.call(http.MethodPut, apis+"/"+id, `{"name":"adyen-live","hosts":["live.adyen.com"],"specVersionId":"`+spec+`"}`)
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
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		spec := jan.ReadySpec("adyen")
		first, second := jan.AddAPI("adyen", spec, "live.adyen.com"), jan.AddAPI("stripe", spec, "api.stripe.com")
		jan.Register("Local Hobby", first, second)
		apis := "/api/v1/apis"

		add := func(name, host, spec string) string {
			return `{"name":"` + name + `","hosts":["` + host + `"],"specVersionId":"` + spec + `"}`
		}
		Expect(jan.call(http.MethodPost, apis, add("adyen", "example.com", spec))).To(refuse(http.StatusConflict, integrations.ErrAPINameTaken.Error()))
		Expect(jan.call(http.MethodPost, apis, add("more", "https://example.com", spec))).To(refuse(http.StatusUnprocessableEntity, `"place":"body.hosts"`))
		Expect(jan.call(http.MethodPost, apis, add("more", "example.com", uuid.NewV7().String()))).To(refuse(http.StatusUnprocessableEntity, `"place":"body.specVersionId"`))
		waiting := partOf(jan.call(http.MethodPost, "/api/v1/specs", `{"name":"waiting"}`), "version", "id")
		Expect(jan.call(http.MethodPost, apis, add("more", "example.com", waiting))).To(refuse(http.StatusUnprocessableEntity, `"place":"body.specVersionId"`))
		Expect(jan.call(http.MethodPut, apis+"/"+first, add("adyen", "api.stripe.com", spec))).To(refuse(http.StatusConflict, integrations.ErrHostUsed.Error()))
		Expect(jan.call(http.MethodDelete, apis+"/"+first, "")).To(refuse(http.StatusConflict, integrations.ErrAPIUsed.Error()))
	})
})

var _ = Describe("Integrations through the admin API", func() {
	It("are registered, changed and deleted, and logged with who did it", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		api := jan.AddAPI("adyen", jan.ReadySpec("adyen"), "live.adyen.com")
		shops := "/api/v1/integrations"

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
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		spec := jan.ReadySpec("adyen")
		adyen, stripe := jan.AddAPI("adyen", spec, "live.adyen.com"), jan.AddAPI("stripe", spec, "api.stripe.com")
		for _, name := range []string{"Bakery & Sons", "Hobby", "Zoo"} {
			jan.Register(name, adyen)
		}
		jan.Register("Museum", stripe)

		Expect(jan.Listed("")).To(Equal(listed{names: []string{"Bakery & Sons", "Hobby", "Museum", "Zoo"}}))
		Expect(jan.Listed("?limit=1")).To(Equal(listed{names: []string{"Bakery & Sons"}, next: "Bakery & Sons"}))
		Expect(jan.Listed("?limit=2&after=Bakery+%26+Sons&apiId=" + adyen)).To(Equal(listed{names: []string{"Hobby", "Zoo"}}))
		Expect(jan.Listed("?search=o&limit=2")).To(Equal(listed{names: []string{"Bakery & Sons", "Hobby"}, next: "Hobby"}))
		Expect(jan.Listed("?search=nobody")).To(Equal(listed{names: []string{}}))
	})

	It("say what is wrong with them, and which has the name already", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		api := jan.AddAPI("adyen", jan.ReadySpec("adyen"), "live.adyen.com")
		id := jan.Register("Local Hobby", api)
		shops := "/api/v1/integrations"

		again := jan.call(http.MethodPost, shops, `{"name":"Local Hobby","apiIds":["`+api+`"]}`)
		Expect(again).To(refuse(http.StatusConflict, "has this name"))
		Expect(partOf(again, "existingId")).To(Equal(id))
		Expect(jan.call(http.MethodPost, shops, `{"name":" ","apiIds":["`+api+`"]}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.name"`))
		Expect(jan.call(http.MethodPost, shops, `{"name":"Zoo","apiIds":["`+api+`"],"tags":{"a=b":""}}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.tags"`))
		Expect(jan.call(http.MethodPut, shops+"/"+id, `{"name":"Zoo","apiIds":["`+uuid.NewV7().String()+`"]}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.apiIds"`))
	})
})

// AddSpec adds a spec that still waits for its file, and gives its ID.
func (s browserSUT) AddSpec(name string) string {
	return partOf(s.call(http.MethodPost, "/api/v1/specs", `{"name":"`+name+`"}`), "version", "specId")
}

// ReadySpec adds a spec whose first version is checked, and gives that
// version's ID.
func (s browserSUT) ReadySpec(name string) string {
	version := s.UploadSpec(name, "the spec of "+name).version
	Expect(s.call(http.MethodPost, version+"/check", "").Code).WithOffset(1).To(Equal(http.StatusAccepted))
	id := idFrom(path.Base(version))
	_, _, err := s.store.BeginSpecWork(context.Background(), specs.Checking, *s.now)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.store.EndSpecCheck(context.Background(), id, *s.now, specs.Result{Converted: []byte("the 3.2 of " + name)})).WithOffset(1).To(Succeed())
	return id.String()
}

// SpecOf is the ID of the spec that a version is of.
func (s browserSUT) SpecOf(version string) string {
	return partOf(s.call(http.MethodGet, "/api/v1/spec-versions/"+version, ""), "specId")
}

// AddAPI adds an api with one host, and gives its ID.
func (s browserSUT) AddAPI(name, specVersion, host string) string {
	return partOf(s.call(http.MethodPost, "/api/v1/apis", `{"name":"`+name+`","hosts":["`+host+`"],"specVersionId":"`+specVersion+`"}`), "id")
}

// Register registers an integration, and gives its ID.
func (s browserSUT) Register(name string, apis ...string) string {
	body, err := json.Marshal(map[string]any{"name": name, "apiIds": apis})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return partOf(s.call(http.MethodPost, "/api/v1/integrations", string(body)), "id")
}

// listed is a page of integrations.
type listed struct {
	names []string
	next  string
}

func (s browserSUT) Listed(query string) listed {
	var page struct {
		Integrations []struct{ Name string } `json:"integrations"`
		Next         string                  `json:"next"`
	}
	reply := s.call(http.MethodGet, "/api/v1/integrations"+query, "")
	Expect(json.Unmarshal(reply.Body.Bytes(), &page, json.MatchCaseInsensitiveNames(true))).WithOffset(1).To(Succeed(), reply.Body.String())
	names := []string{}
	for _, one := range page.Integrations {
		names = append(names, one.Name)
	}
	return listed{names, page.Next}
}
