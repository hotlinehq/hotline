package adminapi_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/proxyconfigs"
)

const storesPath = "/api/v1/secret-stores"

// kubernetesLogin is how proxies log in to an OpenBao with what Kubernetes
// gives them.
const kubernetesLogin = `{"kubernetes":{"role":"hotline-proxy"}}`

var _ = Describe("Secret stores through the admin API", func() {
	It("are saved, changed into every proxy config that uses them, and deleted when none does", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		saved := jan.call(http.MethodPost, storesPath, `{"name":"Main","settings":{"openbao":{"address":"https://bao.acme.example","login":`+kubernetesLogin+`}}}`)
		Expect(saved.Code).To(Equal(http.StatusCreated), saved.Body.String())
		store := partOf(saved, "id")
		Expect(saved.Body).To(MatchJSON(`{"id":"` + store + `","name":"Main","settings":{"openbao":{"address":"https://bao.acme.example","login":` + kubernetesLogin + `}},"version":1,"changedAt":"2026-12-22T12:00:00Z"}`))
		config := jan.call(http.MethodPost, proxyConfigsPath, `{"name":"prod","listeners":{"apps":{"address":"tcp://:8443","connect":{"cert":"sites"}}},"certs":{"sites":{"issued":{"secretStore":"`+store+`","pkiMount":"pki","pkiRole":"vendor-hosts"}}},"exporters":`+toSource+`,"secretStoreIds":["`+store+`"]}`)
		Expect(config.Code).To(Equal(http.StatusCreated), config.Body.String())
		Expect(fieldOf(config.Body.Bytes(), "secretStores")).To(MatchJSON(`[` + saved.Body.String() + `]`))

		changed := jan.call(http.MethodPut, storesPath+"/"+store, `{"name":"Main EU","version":1,"settings":{"openbao":{"address":"https://bao-eu.acme.example","login":`+kubernetesLogin+`}}}`)
		Expect(changed.Code).To(Equal(http.StatusOK), changed.Body.String())
		Expect(jan.call(http.MethodGet, storesPath, "").Body).To(MatchJSON(`{"secretStores":[` + changed.Body.String() + `]}`))
		Expect(jan.call(http.MethodGet, storesPath+"/"+store, "").Body).To(MatchJSON(changed.Body.String()))
		now := jan.call(http.MethodGet, proxyConfigsPath+"/"+partOf(config, "id"), "")
		Expect(fieldOf(now.Body.Bytes(), "version")).To(MatchJSON(`2`))
		Expect(fieldOf(now.Body.Bytes(), "secretStores")).To(MatchJSON(`[` + changed.Body.String() + `]`))

		Expect(jan.call(http.MethodDelete, storesPath+"/"+store, "")).To(refuse(http.StatusConflict, "a proxy config uses this secret store"))
		Expect(jan.call(http.MethodDelete, proxyConfigsPath+"/"+partOf(config, "id"), "").Code).To(Equal(http.StatusNoContent))
		Expect(jan.call(http.MethodDelete, storesPath+"/"+store, "").Code).To(Equal(http.StatusNoContent))
		Expect(jan.call(http.MethodGet, storesPath+"/"+store, "")).To(refuse(http.StatusNotFound, "no such secret store"))

		by := ` user.id=` + jan.IDOf("jan@acme.example") + ` client.address=192.0.2.1 organization.id=` + acme
		for _, done := range []string{
			`secret store saved"` + by + ` secret_store.id=` + store + ` secret_store.version=1`,
			`secret store saved"` + by + ` secret_store.id=` + store + ` secret_store.version=2`,
			`secret store deleted"` + by + ` secret_store.id=` + store,
		} {
			Expect(sut.log).To(gbytes.Say(`msg="` + done + `\n`))
		}
	})

	It("say what is wrong with them", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		const settings = `{"openbao":{"address":"https://bao.acme.example","login":` + kubernetesLogin + `}}`
		const nobody = "0197f3a0-0000-7000-8000-00000000000d"
		Expect(jan.call(http.MethodPost, storesPath, `{"name":"Main","settings":`+settings+`}`).Code).To(Equal(http.StatusCreated))

		Expect(jan.call(http.MethodPost, storesPath, `{"name":"Main","settings":`+settings+`}`)).To(refuse(http.StatusConflict, proxyconfigs.ErrSecretStoreNameTaken.Error()))
		Expect(jan.call(http.MethodPost, storesPath, `{"name":"\u0007","settings":`+settings+`}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.name"`))
		Expect(jan.call(http.MethodPost, storesPath, `{"name":"Second","settings":{"openbao":{"address":"https://bao.acme.example"}}}`)).To(refuse(http.StatusUnprocessableEntity, `secret store “Second”: login needs exactly one of`))
		Expect(jan.call(http.MethodPut, storesPath+"/"+nobody, `{"name":"Main","version":1,"settings":`+settings+`}`)).To(refuse(http.StatusNotFound, proxyconfigs.ErrSecretStoreNotFound.Error()))
		Expect(jan.call(http.MethodPost, proxyConfigsPath, `{"name":"prod","listeners":{"apps":{"address":"tcp://:8080"}},"exporters":`+toSource+`,"secretStoreIds":["`+nobody+`"]}`)).To(refuse(http.StatusNotFound, "the organization has no such secret store to use: "+nobody))
	})
})

// fieldOf is one field of a JSON object, as JSON.
func fieldOf(object []byte, name string) string {
	var fields map[string]jsontext.Value
	Expect(json.Unmarshal(object, &fields)).WithOffset(1).To(Succeed())
	return string(fields[name])
}
