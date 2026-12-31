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

const (
	otelStoragesPath = "/api/v1/otel-storages"
	certificatesPath = "/api/v1/certificates"
)

var _ = Describe("OTel storages and certificates through the admin API", func() {
	It("give the proxy's own numbers to the OTel storage a proxy config names for them, next to its other sections", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		const source = `{"endpoint":"https://otlp.acme.example/otlp","queueFolder":"/var/lib/hotline/queue","queueDisk":"1GiB"}`
		storage := partOf(jan.call(http.MethodPost, otelStoragesPath, `{"name":"Source","settings":`+source+`}`), "id")
		sections := `"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[],"telemetry":{"otlp":{"metricInterval":"30s"}},"records":{"transform":[{"labels":{"service.name":"shop"}}]},"ledger":{"batch":{"every":"10s"}},"specChecks":{"queueMemory":"64MiB"},"otelStorageIds":["` + storage + `"],"telemetryOtelStorageId":"` + storage + `"`

		added := jan.call(http.MethodPost, proxyConfigsPath, `{"name":"prod",`+sections+`}`)

		Expect(added.Code).To(Equal(http.StatusCreated), added.Body.String())
		Expect(fieldOf(added.Body.Bytes(), "telemetryOtelStorageId")).To(MatchJSON(`"` + storage + `"`))
		changed := jan.call(http.MethodPut, proxyConfigsPath+"/"+partOf(added, "id"), `{"name":"live","version":1,`+sections+`}`)
		Expect(changed.Code).To(Equal(http.StatusOK), changed.Body.String())
		Expect(fieldOf(changed.Body.Bytes(), "telemetryOtelStorageId")).To(MatchJSON(`"` + storage + `"`))
	})

	It("are saved, changed into every proxy config that uses them, and deleted when none does", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		const grafana = `{"endpoint":"https://otlp.grafana.example","queueFolder":"/var/lib/hotline/grafana","queueDisk":"1GiB"}`

		added := jan.call(http.MethodPost, otelStoragesPath, `{"name":"Grafana","settings":`+grafana+`}`)
		Expect(added.Code).To(Equal(http.StatusCreated), added.Body.String())
		storage := partOf(added, "id")
		Expect(added.Body).To(MatchJSON(`{"id":"` + storage + `","name":"Grafana","settings":` + grafana + `,"version":1,"changedAt":"2026-12-22T12:00:00Z"}`))
		shown := jan.call(http.MethodPost, certificatesPath, `{"name":"Shop","settings":{"cert":"/etc/hotline/shop.pem","key":"/etc/hotline/shop.key"}}`)
		Expect(shown.Code).To(Equal(http.StatusCreated), shown.Body.String())
		certificate := partOf(shown, "id")
		config := jan.call(http.MethodPost, proxyConfigsPath, `{"name":"prod","listeners":{"apps":{"address":"tcp://:8443","tls":{"cert":"`+certificate+`"}}},"exporters":`+toSource+`,"otelStorageIds":["`+storage+`"],"certificateIds":["`+certificate+`"]}`)
		Expect(config.Code).To(Equal(http.StatusCreated), config.Body.String())
		Expect(fieldOf(config.Body.Bytes(), "otelStorages")).To(MatchJSON(`[` + added.Body.String() + `]`))
		Expect(fieldOf(config.Body.Bytes(), "certificates")).To(MatchJSON(`[` + shown.Body.String() + `]`))

		changed := jan.call(http.MethodPut, otelStoragesPath+"/"+storage, `{"name":"Grafana EU","version":1,"settings":`+grafana+`}`)
		Expect(changed.Code).To(Equal(http.StatusOK), changed.Body.String())
		Expect(jan.call(http.MethodGet, otelStoragesPath, "").Body).To(MatchJSON(`{"otelStorages":[` + changed.Body.String() + `]}`))
		Expect(jan.call(http.MethodGet, otelStoragesPath+"/"+storage, "").Body).To(MatchJSON(changed.Body.String()))
		Expect(jan.call(http.MethodGet, certificatesPath, "").Body).To(MatchJSON(`{"certificates":[` + shown.Body.String() + `]}`))
		Expect(jan.call(http.MethodGet, certificatesPath+"/"+certificate, "").Body).To(MatchJSON(shown.Body.String()))
		now := jan.call(http.MethodGet, proxyConfigsPath+"/"+partOf(config, "id"), "")
		Expect(fieldOf(now.Body.Bytes(), "version")).To(MatchJSON(`2`))
		Expect(fieldOf(now.Body.Bytes(), "otelStorages")).To(MatchJSON(`[` + changed.Body.String() + `]`))

		Expect(jan.call(http.MethodDelete, certificatesPath+"/"+certificate, "")).To(refuse(http.StatusConflict, proxyconfigs.ErrPartInUse.Error()))
		Expect(jan.call(http.MethodDelete, proxyConfigsPath+"/"+partOf(config, "id"), "").Code).To(Equal(http.StatusNoContent))
		Expect(jan.call(http.MethodDelete, certificatesPath+"/"+certificate, "").Code).To(Equal(http.StatusNoContent))
		Expect(jan.call(http.MethodDelete, otelStoragesPath+"/"+storage, "").Code).To(Equal(http.StatusNoContent))
		Expect(jan.call(http.MethodGet, otelStoragesPath+"/"+storage, "")).To(refuse(http.StatusNotFound, proxyconfigs.ErrPartNotFound.Error()))

		by := ` user.id=` + jan.IDOf("jan@acme.example") + ` client.address=192.0.2.1 organization.id=` + acme
		for _, done := range []string{
			`collector saved"` + by + ` collector.id=` + storage + ` collector.version=1`,
			`certificate saved"` + by + ` certificate.id=` + certificate + ` certificate.version=1`,
			`collector saved"` + by + ` collector.id=` + storage + ` collector.version=2`,
			`certificate deleted"` + by + ` certificate.id=` + certificate,
			`collector deleted"` + by + ` collector.id=` + storage,
		} {
			Expect(sut.log).To(gbytes.Say(`msg="` + done + `\n`))
		}
	})

	It("say what is wrong with them", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		Expect(jan.call(http.MethodPost, otelStoragesPath, `{"name":"Grafana","settings":{"endpoint":"https://otlp.grafana.example"}}`).Code).To(Equal(http.StatusCreated))

		Expect(jan.call(http.MethodPost, otelStoragesPath, `{"name":"Grafana","settings":{"endpoint":"https://otlp.grafana.example"}}`)).To(refuse(http.StatusConflict, proxyconfigs.ErrPartNameTaken.Error()))
		Expect(jan.call(http.MethodPost, otelStoragesPath, `{"name":"\u0007","settings":{"endpoint":"https://otlp.grafana.example"}}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.name"`))
		Expect(jan.call(http.MethodPost, otelStoragesPath, `{"name":"Alloy","settings":{"queueFolder":"q"}}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.settings"`))
		Expect(jan.call(http.MethodPost, certificatesPath, `{"name":"Shop","settings":{"cert":"/etc/hotline/shop.pem"}}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.settings.key"`))
		Expect(jan.call(http.MethodPut, otelStoragesPath+"/0197f3a0-0000-7000-8000-00000000000d", `{"name":"Grafana","version":1,"settings":{"endpoint":"https://otlp.grafana.example"}}`)).To(refuse(http.StatusNotFound, proxyconfigs.ErrPartNotFound.Error()))
		Expect(jan.call(http.MethodPost, proxyConfigsPath, `{"name":"prod","listeners":{"apps":{"address":"tcp://:8080"}},"exporters":`+toSource+`,"otelStorageIds":["0197f3a0-0000-7000-8000-00000000000d"]}`)).To(refuse(http.StatusNotFound, proxyconfigs.ErrNoPart.Error()+": OTel storage 0197f3a0-0000-7000-8000-00000000000d"))
	})
})

// fieldOf is one field of a JSON object, as JSON.
func fieldOf(object []byte, name string) string {
	var fields map[string]jsontext.Value
	Expect(json.Unmarshal(object, &fields)).WithOffset(1).To(Succeed())
	return string(fields[name])
}
