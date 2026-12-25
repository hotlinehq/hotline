package backendapis_test

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/backendapis"
	"hotline-control-plane/internal/observability"
)

var _ = Describe("An observability source of Prometheus, Loki and Tempo", func() {
	It("passes its test when each part answers a small question with the user and the token", func() {
		sut := forBackends()

		Expect(sut.Test(context.Background())).To(Succeed())

		Expect(sut.Asked()).To(ConsistOf(
			"GET /prom/api/v1/query?query=vector(1) as 123:glc_token",
			"GET /loki/api/v1/labels as 456:glc_token",
			"GET /tempo/api/search/tags with glc_token",
		))
	})

	DescribeTable("fails its test at the part that does not answer, or refuses the token",
		func(status int, part string, is error) {
			sut := forBackends()
			sut.backend.status[part] = status

			err := sut.Test(context.Background())

			Expect(err).To(MatchError(is))
			Expect(err).To(MatchError(ContainSubstring(strconv.Itoa(status))), "the reason is there for the log")
			failed, isPart := errors.AsType[*observability.PartError](err)
			Expect(isPart).To(BeTrue())
			Expect(failed.Part).To(Equal(map[string]string{"/prom/api/v1/query": "metrics", "/loki/api/v1/labels": "logs", "/tempo/api/search/tags": "traces"}[part]))
		},
		Entry("metrics, down", http.StatusInternalServerError, "/prom/api/v1/query", observability.ErrUnreachable),
		Entry("logs, refusing", http.StatusUnauthorized, "/loki/api/v1/labels", observability.ErrRefusedToken),
		Entry("traces, forbidding", http.StatusForbidden, "/tempo/api/search/tags", observability.ErrRefusedToken),
	)

	It("fails its test when an answer stops short", func() {
		sut := forBackends()
		sut.backend.short = true

		Expect(sut.Test(context.Background())).To(MatchError(observability.ErrUnreachable))
	})

	It("answers the requests a second of each proxy with one question to Prometheus, a point a minute", func() {
		sut := forBackends()
		sut.backend.answer = `{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"service_instance_id":"run-2"},"values":[[1798200060,"0.5"],[1798200120,"NaN"],[1798200180,"2"]]},
			{"metric":{"service_instance_id":"run-1"},"values":[[1798200120,"1.25"]]}]}}`

		answer, err := sut.Answer(context.Background(), sut.Question("run-1", "run-2", `a"b\c|.*`))

		Expect(err).NotTo(HaveOccurred())
		Expect(answer).To(Equal([]observability.Series{
			{ServiceInstanceID: "run-1", Points: []observability.Point{{At: sut.minute(1), Value: 1.25}}},
			{ServiceInstanceID: "run-2", Points: []observability.Point{{At: sut.minute(0), Value: 0.5}, {At: sut.minute(2), Value: 2}}},
		}))
		Expect(sut.Asked()).To(ConsistOf("POST /prom/api/v1/query_range as 123:glc_token"))
		Expect(sut.backend.form).To(Equal(map[string][]string{
			"query": {`sum by (service_instance_id) (rate(http_client_requests_total{service_instance_id=~"run-1|run-2|a\"b\\\\c\\|\\.\\*"}[4m]))`},
			"start": {"1798200060"}, "end": {"1798200180"}, "step": {"60"},
		}), "each point is the minute before its time, and the ids are found as they are")
	})

	It("answers nothing for proxies it heard nothing of", func() {
		sut := forBackends()

		Expect(sut.Answer(context.Background(), sut.Question("run-1"))).To(BeEmpty())
	})

	DescribeTable("says when Prometheus gives no answer",
		func(status int, answer string, is error) {
			sut := forBackends()
			sut.backend.status["/prom/api/v1/query_range"] = status
			sut.backend.answer = answer

			_, err := sut.Answer(context.Background(), sut.Question("run-1"))

			Expect(err).To(MatchError(is))
		},
		Entry("refusing the token", http.StatusUnauthorized, "", observability.ErrRefusedToken),
		Entry("failing", http.StatusBadRequest, `{"status":"error","error":"parse error"}`, observability.ErrUnreachable),
		Entry("in other words", http.StatusOK, `{"status":"success","data":{"resultType":"vector","result":[]}}`, observability.ErrUnreachable),
		Entry("not in JSON", http.StatusOK, `<html>`, observability.ErrUnreachable),
		Entry("with a value that is no number", http.StatusOK, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"service_instance_id":"run-1"},"values":[[1798200060,"many"]]}]}}`, observability.ErrUnreachable),
	)

	It("says when Prometheus cannot be reached", func() {
		sut := forBackends()
		sut.backend.Close()

		_, err := sut.Answer(context.Background(), sut.Question("run-1"))

		Expect(err).To(MatchError(observability.ErrUnreachable))
	})
})

func forBackends() *backendsSUT {
	sut := &backendsSUT{backend: &backend{status: map[string]int{}}}
	sut.backend.Server = httptest.NewServer(sut.backend)
	DeferCleanup(sut.backend.Close)
	source := observability.Source{
		PushAddress: "https://otlp.acme.example/otlp",
		Metrics:     observability.Part{Address: sut.backend.URL + "/prom", User: "123"},
		Logs:        observability.Part{Address: sut.backend.URL + "/", User: "456"},
		Traces:      observability.Part{Address: sut.backend.URL + "/tempo"},
	}
	sut.Backends = backendapis.New(sut.backend.Client(), source, "glc_token")
	return sut
}

// backendsSUT is a source whose parts are all at one backend: two log in
// with a user, the third with the token alone.
type backendsSUT struct {
	*backendapis.Backends

	backend *backend
}

// minute is the minute n after the one a question starts.
func (*backendsSUT) minute(n int) time.Time {
	return time.Date(2026, 12, 25, 12, n, 0, 0, time.UTC)
}

// Question asks for three minutes of some proxies.
func (s *backendsSUT) Question(ids ...string) observability.Question {
	return observability.Question{Measure: observability.RequestsPerSecond, ServiceInstanceIDs: ids, From: s.minute(0), Until: s.minute(3), Step: time.Minute}
}

func (s *backendsSUT) Asked() []string {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	return s.backend.asked
}

// backend answers each path as Prometheus, Loki and Tempo do, with status when
// one is set for it.
type backend struct {
	*httptest.Server

	status map[string]int
	answer string
	// short answers stop before the length they say they have.
	short bool

	mu    sync.Mutex
	asked []string
	form  map[string][]string
}

func (b *backend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	asked := r.Method + " " + r.URL.RequestURI()
	if user, token, isBasic := r.BasicAuth(); isBasic {
		asked += " as " + user + ":" + token
	} else {
		asked += " with " + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	b.asked = append(b.asked, asked)
	if r.Method == http.MethodPost {
		Expect(r.ParseForm()).To(Succeed())
		b.form = r.PostForm
	}
	if b.short {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("{}"))
		return
	}
	if status := b.status[r.URL.Path]; status != 0 {
		w.WriteHeader(status)
	}
	_, _ = w.Write([]byte(cmp.Or(b.answer, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)))
}
