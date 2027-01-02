package adminapi_test

import (
	"encoding/json/v2"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/observabilitysource"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/proxyconfigs"
)

const proxyConfigsPath = "/api/v1/proxy-configs"

// toSource are exporters that send all a proxy tells to the observability
// source in memory, and the telemetry section that sends its own numbers
// there, written to follow "exporters":.
const toSource = `[{"otlp":{"endpoint":"https://otlp.acme.example/otlp","queueFolder":"/var/lib/hotline/queue","queueDisk":"1GiB"}}],"telemetry":{"otlp":{"endpoint":"https://otlp.acme.example/otlp"}}`

var _ = Describe("Proxy configs through the admin API", func() {
	It("are saved version by version, and logged with who did it", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		added := jan.call(http.MethodPost, proxyConfigsPath, `{"name":"prod","tags":{"env":"prod"},"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":`+toSource+`}`)

		Expect(added.Code).To(Equal(http.StatusCreated), added.Body.String())
		id := partOf(added, "id")
		Expect(added.Body).To(MatchJSON(`{"id":"` + id + `","name":"prod","tags":{"env":"prod"},"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":` + toSource + `,"version":1,"savedAt":"2026-12-22T12:00:00Z"}`))
		changed := jan.call(http.MethodPut, proxyConfigsPath+"/"+id, `{"name":"production","version":1,"listeners":{"apps":{"address":"tcp://:8443","connect":{"cert":"apps"}}},"certs":{"apps":{"cert":{"file":"/etc/hotline/apps.crt"},"key":{"file":"/etc/hotline/apps.key"}}},"exporters":`+toSource+`}`)
		Expect(changed.Code).To(Equal(http.StatusOK), changed.Body.String())
		Expect(changed.Body).To(MatchJSON(`{"id":"` + id + `","name":"production","tags":{},"listeners":{"apps":{"address":"tcp://:8443","connect":{"cert":"apps"}}},"certs":{"apps":{"cert":{"file":"/etc/hotline/apps.crt"},"key":{"file":"/etc/hotline/apps.key"}}},"exporters":` + toSource + `,"version":2,"savedAt":"2026-12-22T12:00:00Z"}`))
		Expect(jan.call(http.MethodGet, proxyConfigsPath+"/"+id, "").Body).To(MatchJSON(changed.Body.String()))
		Expect(jan.call(http.MethodGet, proxyConfigsPath, "").Body).To(MatchJSON(`{"proxyConfigs":[` + changed.Body.String() + `]}`))
		Expect(jan.call(http.MethodGet, proxyConfigsPath+"/"+id+"/versions", "").Body).To(MatchJSON(`{"versions":[` + changed.Body.String() + `,` + added.Body.String() + `]}`))
		Expect(jan.call(http.MethodDelete, proxyConfigsPath+"/"+id, "").Code).To(Equal(http.StatusNoContent))
		for _, gone := range []string{"/" + id, "/" + id + "/versions"} {
			Expect(jan.call(http.MethodGet, proxyConfigsPath+gone, "")).To(refuse(http.StatusNotFound, proxyconfigs.ErrNotFound.Error()))
		}

		by := ` user.id=` + jan.IDOf("jan@acme.example") + ` client.address=192.0.2.1 organization.id=` + acme + ` proxy_config.id=` + id
		for _, done := range []string{`proxy config saved"` + by + ` proxy_config.version=1`, `proxy config saved"` + by + ` proxy_config.version=2`, `proxy config deleted"` + by} {
			Expect(sut.log).To(gbytes.Say(`msg="` + done + `\n`))
		}
	})

	It("keep the labels of records, the ledger and the spec checks they are made with", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		const sections = `"records":{"transform":[{"labels":{"service.name":"shop"}}]},"ledger":{"batch":{"every":"10s"}},"specChecks":{"queueMemory":"64MiB"}`

		added := jan.call(http.MethodPost, proxyConfigsPath, `{"name":"prod","listeners":{"apps":{"address":"tcp://:8080"}},"exporters":`+toSource+`,`+sections+`}`)

		Expect(added.Code).To(Equal(http.StatusCreated), added.Body.String())
		Expect(added.Body).To(MatchJSON(`{"id":"` + partOf(added, "id") + `","name":"prod","tags":{},"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":` + toSource + `,` + sections + `,"version":1,"savedAt":"2026-12-22T12:00:00Z"}`))
	})

	It("say what is wrong with them", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		id := jan.HasProxyConfig("prod")
		const settings = `"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":` + toSource
		post := func(body string) any { return jan.call(http.MethodPost, proxyConfigsPath, body) }

		Expect(post(`{"name":" ",` + settings + `}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.name"`))
		Expect(post(`{"name":"a","tags":{"a=b":""},` + settings + `}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.tags"`))
		Expect(post(`{"name":"prod","tags":{"env":"prod"},` + settings + `}`)).To(refuse(http.StatusConflict, "has this name"))
		Expect(post(`{"name":"other",` + settings + `}`)).To(refuse(http.StatusConflict, "of the proxy config “prod” too"))
		Expect(jan.call(http.MethodPut, proxyConfigsPath+"/"+id, `{"name":"prod","version":2,`+settings+`}`)).To(refuse(http.StatusConflict, "newer version"))

		broken := jan.call(http.MethodPost, proxyConfigsPath, `{"name":"a","listeners":{"apps":{"address":"8080"},"more":{"adress":"tcp://:1"}},"exporters":[],"telemetry":{}}`)
		Expect(broken.Code).To(Equal(http.StatusUnprocessableEntity))
		var problem struct {
			Detail string `json:"detail"`
			Errors []struct {
				Place string `json:"place"`
			} `json:"errors"`
		}
		Expect(json.Unmarshal(broken.Body.Bytes(), &problem)).To(Succeed())
		Expect(problem.Detail).To(Equal("a proxy could not use these settings"))
		Expect(len(problem.Errors)).To(BeNumerically(">", 1), "each problem is one of them: "+broken.Body.String())
		Expect(problem.Errors[0].Place).To(Equal("body"))
	})

	It("are refused unless they send all a proxy tells, and its own numbers, to the organization's observability source", func() {
		sut := forCompany()
		_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		const listening = `"name":"prod","listeners":{"apps":{"address":"tcp://:8080"}}`

		Expect(jan.call(http.MethodPost, proxyConfigsPath, `{`+listening+`,"exporters":[{"otlp":{"endpoint":"https://collector.acme.example","queueFolder":"q","queueDisk":"1GiB"}}],"telemetry":{"otlp":{"endpoint":"https://otlp.acme.example/otlp"}}}`)).To(refuse(http.StatusUnprocessableEntity,
			"no otlp exporter sends logs, traces and metrics to https://otlp.acme.example/otlp"))
		Expect(jan.call(http.MethodPost, proxyConfigsPath, `{`+listening+`,"exporters":[{"console":{}}],"telemetry":{"otlp":{"endpoint":"https://otlp.acme.example/otlp"}}}`)).To(refuse(http.StatusUnprocessableEntity,
			"exporters[0]: only otlp, as the control plane sends records only to OpenTelemetry collectors"))
		Expect(jan.call(http.MethodPost, proxyConfigsPath, `{`+listening+`,"exporters":[{"otlp":{"endpoint":"https://otlp.acme.example/otlp","queueFolder":"q","queueDisk":"1GiB"}}],"telemetry":{}}`)).To(refuse(http.StatusUnprocessableEntity,
			"the telemetry section does not send the proxy's own health numbers to https://otlp.acme.example/otlp"), "the proxy's details would have none")
		Expect(jan.call(http.MethodPost, proxyConfigsPath, `{`+listening+`,"exporters":[]}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.telemetry"`))

		sut.WithoutSource()
		Expect(jan.call(http.MethodPost, proxyConfigsPath, `{`+listening+`,"exporters":`+toSource+`}`)).To(refuse(http.StatusServiceUnavailable, observabilitysource.ErrNoKey.Error()),
			"without a key for secrets, no source can be read")
	})

	It("are refused while the organization has no observability source", func() {
		sut := forObservabilitySource()
		sut.WithoutSource()

		Expect(sut.call(http.MethodPost, proxyConfigsPath, `{"name":"prod","listeners":{"apps":{"address":"tcp://:8080"}},"exporters":`+toSource+`}`)).
			To(refuse(http.StatusConflict, proxyconfigs.ErrNoSource.Error()))
	})

	It("show at each proxy which one it has, in which version", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"sidecars"}`)
		id := jan.HasProxyConfig("prod")

		sut.ConnectProxy(acme, map[string]string{"env": "prod"})

		proxy := sut.Proxies(acme)[0]
		Expect(proxy.State).To(Equal(proxies.Sent))
		Expect(jan.call(http.MethodGet, "/api/v1/proxies", "").Body.String()).To(ContainSubstring(`"proxyConfigId":"` + id + `","proxyConfigVersion":1`))
	})
})

var _ = Describe("The rollout of a proxy config through the admin API", func() {
	It("counts how far its newest version reached the proxies", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"sidecars"}`)
		id := jan.HasProxyConfig("prod")
		sut.ConnectProxy(acme, map[string]string{"env": "prod"})
		version := sut.Proxies(acme)[0].Version

		rollout := jan.call(http.MethodGet, proxyConfigsPath+"/"+id+"/rollout", "")

		Expect(rollout.Code).To(Equal(http.StatusOK), rollout.Body.String())
		Expect(rollout.Body).To(MatchJSON(`{"version":1,"savedAt":"2026-12-22T12:00:00Z","onVersion":0,"taking":1,"notConnected":0,"failed":[],"programs":[{"version":"` + version + `","proxies":1}]}`))
		Expect(jan.call(http.MethodGet, proxyConfigsPath+"/0197f3a0-0000-7000-8000-00000000000c/rollout", "")).To(refuse(http.StatusNotFound, proxyconfigs.ErrNotFound.Error()))
	})

	It("says why proxies could not use it, the most first, and in the order of the words when as many", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		jan.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"sidecars"}`)
		id := jan.HasProxyConfig("prod")
		sut.ProxyFails(acme, "port 8080 is taken")
		sut.ProxyFails(acme, "cert ours is not there")

		rollout := jan.call(http.MethodGet, proxyConfigsPath+"/"+id+"/rollout", "")

		Expect(fieldOf(rollout.Body.Bytes(), "failed")).To(MatchJSON(`[{"problem":"cert ours is not there","proxies":1},{"problem":"port 8080 is taken","proxies":1}]`))
	})
})

// HasProxyConfig adds a proxy config that is for every proxy, and gives its ID.
func (s browserSUT) HasProxyConfig(name string) string {
	added := s.call(http.MethodPost, proxyConfigsPath, `{"name":"`+name+`","listeners":{"apps":{"address":"tcp://:8080"}},"exporters":`+toSource+`}`)
	Expect(added.Code).WithOffset(1).To(Equal(http.StatusCreated), added.Body.String())
	return partOf(added, "id")
}
