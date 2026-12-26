package adminapi_test

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/secrets"
)

var _ = Describe("The observability source through the admin API", func() {
	It("is the one in memory until an admin saves another, which is shown without its token", func() {
		sut := forObservabilitySource()
		Expect(sut.Get().Body).To(MatchJSON(`{"pushAddress":"https://otlp.acme.example/otlp","metrics":{"address":"","user":""},"logs":{"address":"","user":""},"traces":{"address":"","user":""},"inMemory":true}`))

		Expect(sut.Save(nil).Code).To(Equal(http.StatusNoContent))

		shown := sut.Get()
		Expect(shown.Body).To(MatchJSON(`{"pushAddress":"https://otlp.acme.example/otlp","metrics":{"address":"` + sut.backend.URL + `/prom","user":"123"},"logs":{"address":"` + sut.backend.URL + `","user":"456"},"traces":{"address":"` + sut.backend.URL + `","user":""},"inMemory":false,"savedAt":"2026-12-22T12:00:00Z"}`))
		Expect(sut.log).To(gbytes.Say(`msg="observability source saved".*observability_source.push_address=https://otlp.acme.example/otlp`))
	})

	It("is refused at the field that is wrong", func() {
		sut := forObservabilitySource()

		Expect(sut.Save(map[string]any{"pushAddress": "otlp"})).To(refuse(http.StatusUnprocessableEntity, `"place":"body.pushAddress"`))
		Expect(sut.Save(map[string]any{"token": "a token"})).To(refuse(http.StatusUnprocessableEntity, `"place":"body.token"`))
		Expect(sut.Save(map[string]any{"logs": map[string]string{"address": "loki", "user": ""}})).To(refuse(http.StatusUnprocessableEntity, `"place":"body.logs.address"`))
		Expect(sut.Save(map[string]any{"traces": map[string]string{"address": sut.backend.URL, "user": "a user"}})).To(refuse(http.StatusUnprocessableEntity, `"place":"body.traces.user"`))
	})

	It("is refused at the address of a part that does not pass its test", func() {
		sut := forObservabilitySource()

		reply := sut.Save(map[string]any{"metrics": map[string]string{"address": sut.backend.URL + "/down", "user": ""}})

		Expect(reply).To(refuse(http.StatusUnprocessableEntity, `"place":"body.metrics.address","detail":"metrics: nothing answers at this address`))
		Expect(reply.Body.String()).NotTo(ContainSubstring("status 500"), "why goes to the log alone")
	})

	It("is refused at the token when a part refuses it", func() {
		sut := forObservabilitySource()

		reply := sut.Save(map[string]any{"traces": map[string]string{"address": sut.backend.URL + "/refuse", "user": ""}})

		Expect(reply).To(refuse(http.StatusUnprocessableEntity, `"place":"body.token","detail":"traces: it refuses the user and token"`))
	})

	It("cannot be saved without a key for secrets, while the one in memory stands in", func() {
		sut := forObservabilitySourceWith()

		Expect(sut.Save(nil)).To(refuse(http.StatusServiceUnavailable, "--secrets-key-file"))
		Expect(sut.Get().Body.String()).To(ContainSubstring(`"inMemory":true`))
		sut.WithoutSource()
		Expect(sut.Get()).To(refuse(http.StatusServiceUnavailable, "--secrets-key-file"), "and none can be read without one")
	})

	It("is not found when the organization has none", func() {
		sut := forObservabilitySource()
		sut.WithoutSource()

		Expect(sut.Get()).To(refuse(http.StatusNotFound, "the organization has no observability source"))
		reply := sut.call(http.MethodPost, "/api/v1/queries", `{"measure":"requestsPerSecond","serviceInstanceIds":["run-1"],"from":"2026-12-22T09:00:00Z","until":"2026-12-22T10:00:00Z","stepSeconds":60}`)
		Expect(reply).To(refuse(http.StatusConflict, "the organization has no observability source"))
	})

	It("answers questions from the metrics of the source that is saved", func() {
		sut := forObservabilitySource()
		Expect(sut.Save(nil).Code).To(Equal(http.StatusNoContent))

		reply := sut.call(http.MethodPost, "/api/v1/queries", `{"measure":"requestsPerSecond","serviceInstanceIds":["run-1"],"from":"2026-12-22T09:00:00Z","until":"2026-12-22T10:00:00Z","stepSeconds":60}`)

		Expect(reply.Code).To(Equal(http.StatusOK), reply.Body.String())
		Expect(reply.Body).To(MatchJSON(`{"series":[{"serviceInstanceId":"run-1","points":[{"at":"2026-12-22T09:00:00Z","value":1.5}]}]}`))
	})

	It("says when the source that is saved does not answer, and why in the log", func() {
		sut := forObservabilitySource()
		Expect(sut.Save(map[string]any{"metrics": map[string]string{"address": sut.backend.URL + "/silent", "user": "123"}}).Code).To(Equal(http.StatusNoContent))

		reply := sut.call(http.MethodPost, "/api/v1/queries", `{"measure":"requestsPerSecond","serviceInstanceIds":["run-1"],"from":"2026-12-22T09:00:00Z","until":"2026-12-22T10:00:00Z","stepSeconds":60}`)

		Expect(reply).To(refuse(http.StatusBadGateway, "the observability source did not answer"))
		Expect(sut.log).To(gbytes.Say(`error="metrics: nothing answers at this address`))
	})
})

var _ = Describe("A stack of Grafana Cloud through the admin API", func() {
	It("fills in a source to save, and saves none", func() {
		sut := forObservabilitySource()

		reply := sut.LookUp("acme")

		Expect(reply.Code).To(Equal(http.StatusOK), reply.Body.String())
		Expect(reply.Body).To(MatchJSON(`{"pushAddress":"https://otlp-gateway-prod-eu-west-2.grafana.net/otlp","metrics":{"address":"` + sut.backend.URL + `/api/prom","user":"123"},"logs":{"address":"` + sut.backend.URL + `","user":"456"},"traces":{"address":"` + sut.backend.URL + `/tempo","user":"789"}}`))
		Expect(sut.Get().Body.String()).To(ContainSubstring(`"inMemory":true`))
	})

	It("is refused at the stack or the token that is wrong", func() {
		sut := forObservabilitySource()

		Expect(sut.LookUp("Acme")).To(refuse(http.StatusUnprocessableEntity, `"place":"body.stack","detail":"the name of a stack`))
		Expect(sut.LookUp("bolt")).To(refuse(http.StatusUnprocessableEntity, `"place":"body.stack","detail":"no stack of Grafana Cloud has this name`))
		Expect(sut.LookUp("refused")).To(refuse(http.StatusUnprocessableEntity, `"place":"body.token","detail":"this is no token that Grafana Cloud knows"`))
		Expect(sut.LookUp("forbidden")).To(refuse(http.StatusUnprocessableEntity, `"place":"body.token","detail":"the token may not read stacks of Grafana Cloud: it needs the scope stacks:read"`))
		Expect(sut.call(http.MethodPost, "/api/v1/observability-source/grafana-cloud", `{"stack":"acme","token":"glc_\ntoken"}`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.token","detail":"a token is`))
	})

	It("says when Grafana Cloud does not answer, and why in the log", func() {
		sut := forObservabilitySource()

		reply := sut.LookUp("down")

		Expect(reply).To(refuse(http.StatusBadGateway, "Grafana Cloud did not answer"))
		Expect(sut.log).To(gbytes.Say(`Grafana Cloud did not give a stack.*status 500`))
	})
})

func forObservabilitySource() observabilitySourceSUT {
	key, err := secrets.ParseKey("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return forObservabilitySourceWith(key)
}

func forObservabilitySourceWith(keys ...secrets.Key) observabilitySourceSUT {
	var backend *httptest.Server
	backend = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/down/api/v1/query":
			w.WriteHeader(http.StatusInternalServerError)
		case "/refuse/api/search/tags":
			w.WriteHeader(http.StatusUnauthorized)
		case "/api/instances/acme":
			_, _ = w.Write([]byte(`{"hmInstancePromId":123,"hmInstancePromUrl":"` + backend.URL + `","hlInstanceId":456,"hlInstanceUrl":"` + backend.URL + `","htInstanceId":789,"htInstanceUrl":"` + backend.URL + `"}`))
		case "/api/instances/acme/connections":
			_, _ = w.Write([]byte(`{"otlpHttpUrl":"https://otlp-gateway-prod-eu-west-2.grafana.net"}`))
		case "/api/instances/bolt":
			w.WriteHeader(http.StatusNotFound)
		case "/api/instances/refused":
			w.WriteHeader(http.StatusUnauthorized)
		case "/api/instances/forbidden":
			w.WriteHeader(http.StatusForbidden)
		case "/api/instances/down":
			w.WriteHeader(http.StatusInternalServerError)
		case "/prom/api/v1/query_range":
			// The rate at the end of the first minute.
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"service_instance_id":"run-1"},"values":[[1797930060,"1.5"]]}]}}`))
		}
	}))
	DeferCleanup(backend.Close)
	eva := forBrowserAnd(nil, backend.Client().Transport, keys...)
	eva.grafanaCloud = backend.URL + "/api"
	eva.handler = eva.serve(eva.source)
	eva.CreateEva()
	Expect(eva.LogIn("eva@acme.example", evasPassword).Code).To(Equal(http.StatusNoContent))
	eva.JoinEva("Acme", accounts.Admin)
	return observabilitySourceSUT{eva, backend}
}

// observabilitySourceSUT is Eva, an admin of Acme, setting up its source with
// parts at a backend that answers everything, but a path under /down fails
// and one under /refuse refuses the token. The backend is Grafana Cloud's API
// too, with the stack acme, whose parts are at the backend; looking up the
// stack refused is refused, the stack forbidden is forbidden, the stack bolt is none, and the stack down fails.
type observabilitySourceSUT struct {
	browserSUT

	backend *httptest.Server
}

// LookUp looks up a stack of Grafana Cloud.
func (s observabilitySourceSUT) LookUp(stack string) *httptest.ResponseRecorder {
	return s.call(http.MethodPost, "/api/v1/observability-source/grafana-cloud", `{"stack":"`+stack+`","token":"glc_token"}`)
}

func (s observabilitySourceSUT) Get() *httptest.ResponseRecorder {
	return s.call(http.MethodGet, "/api/v1/observability-source", "")
}

// Save saves a source that works, with some fields changed.
func (s observabilitySourceSUT) Save(changed map[string]any) *httptest.ResponseRecorder {
	source := map[string]any{
		"pushAddress": "https://otlp.acme.example/otlp",
		"metrics":     map[string]string{"address": s.backend.URL + "/prom", "user": "123"},
		"logs":        map[string]string{"address": s.backend.URL, "user": "456"},
		"traces":      map[string]string{"address": s.backend.URL, "user": ""},
		"token":       "glc_token",
	}
	for field, value := range changed {
		source[field] = value
	}
	body, err := json.Marshal(source)
	Expect(err).NotTo(HaveOccurred())
	return s.call(http.MethodPut, "/api/v1/observability-source", string(body))
}
