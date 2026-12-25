package grafanacloud_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/grafanacloud"
	"hotline-control-plane/internal/observability"
)

var _ = Describe("A Grafana Cloud stack", func() {
	It("is the observability source its proxies send to, with the user number of each part", func() {
		sut := forGrafanaCloud()

		source, err := sut.SourceOf("acme")

		Expect(err).NotTo(HaveOccurred())
		Expect(source).To(Equal(observability.Source{
			PushAddress: "https://otlp-gateway-prod-eu-west-2.grafana.net/otlp",
			Metrics:     observability.Part{Address: "https://prometheus-prod-24-prod-eu-west-2.grafana.net/api/prom", User: "1234567"},
			Logs:        observability.Part{Address: "https://logs-prod-012.grafana.net", User: "765432"},
			Traces:      observability.Part{Address: "https://tempo-prod-10-prod-eu-west-2.grafana.net/tempo", User: "345678"},
		}))
		Expect(source.Check("glc_token")).To(Succeed())
		Expect(sut.Asked()).To(ConsistOf("GET /api/instances/acme with glc_token", "GET /api/instances/acme/connections with glc_token"))
	})

	DescribeTable("is not looked up",
		func(stack string, status int, is error) {
			sut := forGrafanaCloud().Answering(status)

			_, err := sut.SourceOf(stack)

			Expect(err).To(MatchError(is))
		},
		Entry("with a name that is none", "Acme Inc", 0, grafanacloud.ErrStackName),
		Entry("with an empty name", "", 0, grafanacloud.ErrStackName),
		Entry("when there is none of the name", "acme", http.StatusNotFound, grafanacloud.ErrNoStack),
		Entry("with a token Grafana Cloud does not know", "acme", http.StatusUnauthorized, grafanacloud.ErrUnknownToken),
		Entry("with a token that may not read stacks", "acme", http.StatusForbidden, grafanacloud.ErrStacksRead),
		Entry("when Grafana Cloud fails", "acme", http.StatusInternalServerError, observability.ErrUnreachable),
	)

	It("is read up to a mebibyte", func() {
		sut := forGrafanaCloud().Telling(padded(1<<20), connections)

		_, err := sut.SourceOf("acme")

		Expect(err).NotTo(HaveOccurred())
	})

	It("is not looked up with a token that cannot be sent", func() {
		sut := forGrafanaCloud()

		_, err := sut.SourceWith("acme", "glc_\ntoken")

		Expect(err).To(MatchError(observability.ErrToken))
		Expect(sut.Asked()).To(BeEmpty())
	})

	It("is not looked up when its connections cannot be read", func() {
		sut := forGrafanaCloud().AnsweringConnections(http.StatusInternalServerError)

		_, err := sut.SourceOf("acme")

		Expect(err).To(MatchError(observability.ErrUnreachable))
	})

	DescribeTable("is not looked up when Grafana Cloud answers what is no stack",
		func(stack, connections string) {
			sut := forGrafanaCloud().Telling(stack, connections)

			_, err := sut.SourceOf("acme")

			Expect(err).To(MatchError(observability.ErrUnreachable))
		},
		Entry("not in JSON", `<html>`, connections),
		Entry("without an address", `{"hmInstancePromId":1,"hlInstanceId":2,"hlInstanceUrl":"https://logs.example","htInstanceId":3,"htInstanceUrl":"https://tempo.example"}`, connections),
		Entry("without a user number", strings.Replace(stack, `"hlInstanceId":765432,`, "", 1), connections),
		Entry("longer than a mebibyte", padded(1<<20+1), connections),
		Entry("with connections not in JSON", stack, `<html>`),
		Entry("without a push address", stack, `{}`),
	)

	It("is not looked up when Grafana Cloud cannot be reached", func() {
		sut := forGrafanaCloud().Gone()

		_, err := sut.SourceOf("acme")

		Expect(err).To(MatchError(observability.ErrUnreachable))
	})
})

// stack and connections are as Grafana Cloud answers for a stack in Europe.
const (
	stack = `{"id":987654,"slug":"acme","hmInstancePromId":1234567,"hmInstancePromUrl":"https://prometheus-prod-24-prod-eu-west-2.grafana.net",
		"hlInstanceId":765432,"hlInstanceUrl":"https://logs-prod-012.grafana.net","htInstanceId":345678,"htInstanceUrl":"https://tempo-prod-10-prod-eu-west-2.grafana.net","regionSlug":"prod-eu-west-2"}`
	connections = `{"otlpHttpUrl":"https://otlp-gateway-prod-eu-west-2.grafana.net","influxUrl":"https://influx-prod-24-prod-eu-west-2.grafana.net"}`
)

// padded is the stack, padded with a field of no use to a length in bytes.
func padded(length int) string {
	start := `{"pad":"`
	return start + strings.Repeat("a", length-len(start)-len(`",`)-len(stack)+1) + `",` + stack[1:]
}

func forGrafanaCloud() *grafanaCloudSUT {
	sut := &grafanaCloudSUT{api: &api{stack: stack, connections: connections}}
	sut.api.Server = httptest.NewServer(sut.api)
	DeferCleanup(sut.api.Close)
	return sut
}

// grafanaCloudSUT looks up stacks at a pretend API of Grafana Cloud.
type grafanaCloudSUT struct {
	api *api
}

func (s *grafanaCloudSUT) SourceOf(stack string) (observability.Source, error) {
	return s.SourceWith(stack, "glc_token")
}

func (s *grafanaCloudSUT) SourceWith(stack, token string) (observability.Source, error) {
	return grafanacloud.Source(context.Background(), s.api.Client(), s.api.URL+"/api", stack, token)
}

// Answering makes the API answer a stack with a status.
func (s *grafanaCloudSUT) Answering(status int) *grafanaCloudSUT {
	s.api.status = status
	return s
}

// AnsweringConnections makes the API answer the connections of a stack with
// a status.
func (s *grafanaCloudSUT) AnsweringConnections(status int) *grafanaCloudSUT {
	s.api.connectionsStatus = status
	return s
}

// Telling makes the API answer with these bodies.
func (s *grafanaCloudSUT) Telling(stack, connections string) *grafanaCloudSUT {
	s.api.stack, s.api.connections = stack, connections
	return s
}

// Gone makes the API stop answering at all.
func (s *grafanaCloudSUT) Gone() *grafanaCloudSUT {
	s.api.Close()
	return s
}

func (s *grafanaCloudSUT) Asked() []string {
	s.api.mu.Lock()
	defer s.api.mu.Unlock()
	return s.api.asked
}

type api struct {
	*httptest.Server

	stack, connections        string
	status, connectionsStatus int

	mu    sync.Mutex
	asked []string
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = append(a.asked, r.Method+" "+r.URL.Path+" with "+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	status, body := a.status, a.stack
	if strings.HasSuffix(r.URL.Path, "/connections") {
		status, body = a.connectionsStatus, a.connections
	}
	if status != 0 {
		w.WriteHeader(status)
	}
	_, _ = w.Write([]byte(body))
}
