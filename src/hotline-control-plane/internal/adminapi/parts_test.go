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

const certificatesPath = "/api/v1/certificates"

var _ = Describe("Certificates through the admin API", func() {
	It("are saved, changed into every proxy config that uses them, and deleted when none does", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		shown := jan.call(http.MethodPost, certificatesPath, `{"name":"Shop","settings":{"cert":"/etc/hotline/shop.pem","key":"/etc/hotline/shop.key"}}`)
		Expect(shown.Code).To(Equal(http.StatusCreated), shown.Body.String())
		certificate := partOf(shown, "id")
		Expect(shown.Body).To(MatchJSON(`{"id":"` + certificate + `","name":"Shop","settings":{"cert":"/etc/hotline/shop.pem","key":"/etc/hotline/shop.key"},"version":1,"changedAt":"2026-12-22T12:00:00Z"}`))
		config := jan.call(http.MethodPost, proxyConfigsPath, `{"name":"prod","listeners":{"apps":{"address":"tcp://:8443","tls":{"cert":"`+certificate+`"}}},"exporters":`+toSource+`,"certificateIds":["`+certificate+`"]}`)
		Expect(config.Code).To(Equal(http.StatusCreated), config.Body.String())
		Expect(fieldOf(config.Body.Bytes(), "certificates")).To(MatchJSON(`[` + shown.Body.String() + `]`))

		changed := jan.call(http.MethodPut, certificatesPath+"/"+certificate, `{"name":"Shop EU","version":1,"settings":{"cert":"/etc/hotline/eu.pem","key":"/etc/hotline/eu.key"}}`)
		Expect(changed.Code).To(Equal(http.StatusOK), changed.Body.String())
		Expect(jan.call(http.MethodGet, certificatesPath, "").Body).To(MatchJSON(`{"certificates":[` + changed.Body.String() + `]}`))
		Expect(jan.call(http.MethodGet, certificatesPath+"/"+certificate, "").Body).To(MatchJSON(changed.Body.String()))
		now := jan.call(http.MethodGet, proxyConfigsPath+"/"+partOf(config, "id"), "")
		Expect(fieldOf(now.Body.Bytes(), "version")).To(MatchJSON(`2`))
		Expect(fieldOf(now.Body.Bytes(), "certificates")).To(MatchJSON(`[` + changed.Body.String() + `]`))

		Expect(jan.call(http.MethodDelete, certificatesPath+"/"+certificate, "")).To(refuse(http.StatusConflict, proxyconfigs.ErrPartInUse.Error()))
		Expect(jan.call(http.MethodDelete, proxyConfigsPath+"/"+partOf(config, "id"), "").Code).To(Equal(http.StatusNoContent))
		Expect(jan.call(http.MethodDelete, certificatesPath+"/"+certificate, "").Code).To(Equal(http.StatusNoContent))
		Expect(jan.call(http.MethodGet, certificatesPath+"/"+certificate, "")).To(refuse(http.StatusNotFound, proxyconfigs.ErrPartNotFound.Error()))

		by := ` user.id=` + jan.IDOf("jan@acme.example") + ` client.address=192.0.2.1 organization.id=` + acme
		for _, done := range []string{
			`certificate saved"` + by + ` certificate.id=` + certificate + ` certificate.version=1`,
			`certificate saved"` + by + ` certificate.id=` + certificate + ` certificate.version=2`,
			`certificate deleted"` + by + ` certificate.id=` + certificate,
		} {
			Expect(sut.log).To(gbytes.Say(`msg="` + done + `\n`))
		}
	})

	It("say what is wrong with them", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		const files = `{"cert":"/etc/hotline/shop.pem","key":"/etc/hotline/shop.key"}`
		Expect(jan.call(http.MethodPost, certificatesPath, `{"name":"Shop","settings":`+files+`}`).Code).To(Equal(http.StatusCreated))

		Expect(jan.call(http.MethodPost, certificatesPath, `{"name":"Shop","settings":`+files+`}`)).To(refuse(http.StatusConflict, proxyconfigs.ErrPartNameTaken.Error()))
		Expect(jan.call(http.MethodPost, certificatesPath, `{"name":"\u0007","settings":`+files+`}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.name"`))
		Expect(jan.call(http.MethodPost, certificatesPath, `{"name":"Apps","settings":{"cert":"/etc/hotline/shop.pem"}}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.settings.key"`))
		Expect(jan.call(http.MethodPut, certificatesPath+"/0197f3a0-0000-7000-8000-00000000000d", `{"name":"Shop","version":1,"settings":`+files+`}`)).To(refuse(http.StatusNotFound, proxyconfigs.ErrPartNotFound.Error()))
		Expect(jan.call(http.MethodPost, proxyConfigsPath, `{"name":"prod","listeners":{"apps":{"address":"tcp://:8080"}},"exporters":`+toSource+`,"certificateIds":["0197f3a0-0000-7000-8000-00000000000d"]}`)).To(refuse(http.StatusNotFound, proxyconfigs.ErrNoPart.Error()+": certificate 0197f3a0-0000-7000-8000-00000000000d"))
	})

	It("are gone for OTel storages: each proxy config writes its own exporters", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		Expect(jan.call(http.MethodGet, "/api/v1/otel-storages", "").Code).To(Equal(http.StatusNotFound))
	})
})

// fieldOf is one field of a JSON object, as JSON.
func fieldOf(object []byte, name string) string {
	var fields map[string]jsontext.Value
	Expect(json.Unmarshal(object, &fields)).WithOffset(1).To(Succeed())
	return string(fields[name])
}
