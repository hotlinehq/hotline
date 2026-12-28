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
			"POST /prom/api/v1/query as 123:glc_token",
			"GET /loki/api/v1/labels as 456:glc_token",
			"GET /tempo/api/search/tags with glc_token",
		))
		Expect(sut.Form()["query"]).To(ConsistOf(ContainSubstring(`"service.instance.id"=~"none"`)), "metrics are asked the query of a chart")
	})

	DescribeTable("fails its test at the part that does not answer, or refuses the token",
		func(status int, part string, is error) {
			sut := forBackends().WithPartAnswering(part, status)

			err := sut.Test(context.Background())

			Expect(err).To(MatchError(is))
			Expect(err).To(MatchError(ContainSubstring(strconv.Itoa(status))), "the reason is there for the log")
			failed, isPart := errors.AsType[*observability.PartError](err)
			Expect(isPart).To(BeTrue())
			Expect(failed.Part).To(Equal(part))
		},
		Entry("metrics, down", http.StatusInternalServerError, "metrics", observability.ErrUnreachable),
		Entry("metrics, unable to read the query", http.StatusBadRequest, "metrics", observability.ErrUnreachable),
		Entry("logs, refusing", http.StatusUnauthorized, "logs", observability.ErrRefusedToken),
		Entry("traces, forbidding", http.StatusForbidden, "traces", observability.ErrRefusedToken),
	)

	It("fails its test when an answer stops short", func() {
		sut := forBackends().StoppingShort()

		Expect(sut.Test(context.Background())).To(MatchError(observability.ErrUnreachable))
	})

	It("answers the requests a second of each proxy with one question to Prometheus, a point a minute", func() {
		sut := forBackends().Answering(`{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"service_instance_id":"run-2"},"values":[[1798200060,"0.5"],[1798200120,"NaN"],[1798200180,"2"]]},
			{"metric":{"service_instance_id":"run-1"},"values":[[1798200120,"1.25"]]}]}}`)

		answer, err := sut.Answer(context.Background(), sut.Question("run-1", "run-2", `a"b\c|.*`))

		Expect(err).NotTo(HaveOccurred())
		Expect(answer).To(Equal([]observability.Series{
			{ServiceInstanceID: "run-1", Points: []observability.Point{{At: sut.minute(1), Value: 1.25}}},
			{ServiceInstanceID: "run-2", Points: []observability.Point{{At: sut.minute(0), Value: 0.5}, {At: sut.minute(2), Value: 2}}},
		}))
		Expect(sut.Asked()).To(ConsistOf("POST /prom/api/v1/query_range as 123:glc_token"))
		Expect(sut.Form()).To(Equal(map[string][]string{
			"query": {`sum by (service_instance_id) (irate({__name__="http_client_requests_total", service_instance_id=~"run-1|run-2|a\"b\\\\c\\|\\.\\*"}[4m]) and (time() - timestamp({__name__="http_client_requests_total", service_instance_id=~"run-1|run-2|a\"b\\\\c\\|\\.\\*"}) < 90)) or sum by (service_instance_id) (irate({__name__="http_client_requests", service_instance_id=~"run-1|run-2|a\"b\\\\c\\|\\.\\*"}[4m]) and (time() - timestamp({__name__="http_client_requests", service_instance_id=~"run-1|run-2|a\"b\\\\c\\|\\.\\*"}) < 90)) or sum by (service_instance_id) (label_replace(irate({__name__="http.client.requests_total", "service.instance.id"=~"run-1|run-2|a\"b\\\\c\\|\\.\\*"}[4m]) and (time() - timestamp({__name__="http.client.requests_total", "service.instance.id"=~"run-1|run-2|a\"b\\\\c\\|\\.\\*"}) < 90), "service_instance_id", "$1", "service.instance.id", "(.*)")) or sum by (service_instance_id) (label_replace(irate({__name__="http.client.requests", "service.instance.id"=~"run-1|run-2|a\"b\\\\c\\|\\.\\*"}[4m]) and (time() - timestamp({__name__="http.client.requests", "service.instance.id"=~"run-1|run-2|a\"b\\\\c\\|\\.\\*"}) < 90), "service_instance_id", "$1", "service.instance.id", "(.*)"))`},
			"start": {"1798200060"}, "end": {"1798200180"}, "step": {"60"},
		}), "each point is the minute before its time, and the ids are found as they are")
	})

	It("answers a measure split by an attribute with a line for each of its values", func() {
		sut := forBackends().Answering(`{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"service_instance_id":"run-1","hotline_ingress":"forward_proxy"},"values":[[1798200060,"3"]]},
			{"metric":{"service_instance_id":"run-1","hotline_ingress":"connect"},"values":[[1798200060,"1"]]}]}}`)

		answer, err := sut.Answer(context.Background(), sut.QuestionOf(observability.CallsInProgress, time.Minute, "run-1"))

		Expect(err).NotTo(HaveOccurred())
		Expect(answer).To(Equal([]observability.Series{
			{ServiceInstanceID: "run-1", Labels: map[string]string{"hotline.ingress": "connect"}, Points: []observability.Point{{At: sut.minute(0), Value: 1}}},
			{ServiceInstanceID: "run-1", Labels: map[string]string{"hotline.ingress": "forward_proxy"}, Points: []observability.Point{{At: sut.minute(0), Value: 3}}},
		}), "in the order of their labels")
		Expect(sut.Form()["query"]).To(ConsistOf(SatisfyAll(
			HavePrefix(`max by (service_instance_id, hotline_ingress) (max_over_time({__name__="http_server_active_requests", service_instance_id=~"run-1"}[90s])) or `),
			ContainSubstring(`"hotline_ingress", "$1", "hotline.ingress", "(.*)"`),
		)), "the highest in the last minute and a half, with the ingress renamed where the backend keeps dots")
	})

	DescribeTable("reads each measure as its metric's kind says",
		func(measure observability.Measure, step time.Duration, first string) {
			sut := forBackends()

			_, err := sut.Answer(context.Background(), sut.QuestionOf(measure, step, "run-1"))

			Expect(err).NotTo(HaveOccurred())
			Expect(sut.Form()["query"]).To(ConsistOf(HavePrefix(first)))
			Expect(sut.Form()["step"]).To(ConsistOf(strconv.Itoa(int(step.Seconds()))))
		},
		Entry("a count a minute, from the last two counts", observability.PanicsCaught, time.Minute,
			`sum by (service_instance_id, hotline_panic_place) (irate({__name__="hotline_panics_caught_total", service_instance_id=~"run-1"}[4m]) * 60 and (time() - timestamp({__name__="hotline_panics_caught_total", service_instance_id=~"run-1"}) < 90)) or `),
		Entry("a count of a wide step, from every send in it", observability.SpecChecksSkipped, 15*time.Minute,
			`sum by (service_instance_id) (increase({__name__="hotline_spec_check_dropped_total", service_instance_id=~"run-1"}[15m])) or `),
		Entry("a rate of a wide step, with the unit's suffix", observability.ProcessorsInUse, 15*time.Minute,
			`sum by (service_instance_id) (rate({__name__="process_cpu_time_seconds_total", service_instance_id=~"run-1"}[15m])) or `),
		Entry("the slowest 5 percent of a minute, from the last two sends of a native histogram first", observability.SlowestCallSeconds, time.Minute,
			`histogram_quantile(0.95, sum by (service_instance_id, hotline_ingress) (irate({__name__="http_client_request_duration_seconds", service_instance_id=~"run-1"}[4m]) and (time() - timestamp({__name__="http_client_request_duration_seconds", service_instance_id=~"run-1"}) < 90))) or histogram_quantile(0.95, sum by (le, service_instance_id, hotline_ingress) (irate({__name__="http_client_request_duration_seconds_bucket", service_instance_id=~"run-1"}[4m]) and (time() - timestamp({__name__="http_client_request_duration_seconds_bucket", service_instance_id=~"run-1"}) < 90))) or `),
		Entry("the slowest 5 percent of a wide step, from every send in it", observability.SlowestCallSeconds, 5*time.Minute,
			`histogram_quantile(0.95, sum by (service_instance_id, hotline_ingress) (rate({__name__="http_client_request_duration_seconds", service_instance_id=~"run-1"}[5m]))) or `),
		Entry("memory of a minute, its kinds' last values added up", observability.MemoryUsedBytes, time.Minute,
			`sum by (service_instance_id) (last_over_time({__name__="go_memory_used_bytes", service_instance_id=~"run-1"}[90s])) or `),
		Entry("memory of a wide step, the highest of its minutes, each added up first", observability.MemoryUsedBytes, 5*time.Minute,
			`max_over_time((sum by (service_instance_id) (last_over_time({__name__="go_memory_used_bytes", service_instance_id=~"run-1"}[90s])))[5m:1m]) or `),
		Entry("when a proxy last sent, the time of its newest point", observability.LastSentAt, time.Minute,
			`max by (service_instance_id) (timestamp({__name__="go_goroutine_count", service_instance_id=~"run-1"})) or `),
		Entry("when a proxy last sent in a wide step, the newest of its minutes", observability.LastSentAt, time.Hour,
			`max_over_time((max by (service_instance_id) (timestamp({__name__="go_goroutine_count", service_instance_id=~"run-1"})))[60m:1m]) or `),
		Entry("the certificate that expires first", observability.CertificateExpiry, time.Minute,
			`min by (service_instance_id, hotline_certificate_use) (min_over_time({__name__="hotline_certificate_not_after_seconds", service_instance_id=~"run-1"}[90s])) or `),
		Entry("lost records, by exporter and reason", observability.RecordsLost, time.Hour,
			`sum by (service_instance_id, hotline_exporter, hotline_drop_reason) (increase({__name__="hotline_exporter_dropped_total", service_instance_id=~"run-1"}[60m])) or `),
	)

	It("answers nothing for proxies it heard nothing of", func() {
		sut := forBackends()

		Expect(sut.Answer(context.Background(), sut.Question("run-1"))).To(BeEmpty())
	})

	DescribeTable("says when Prometheus gives no answer",
		func(status int, answer string, is error) {
			sut := forBackends().WithPartAnswering("metrics", status).Answering(answer)

			_, err := sut.Answer(context.Background(), sut.Question("run-1"))

			Expect(err).To(MatchError(is))
		},
		Entry("refusing the token", http.StatusUnauthorized, "", observability.ErrRefusedToken),
		Entry("failing", http.StatusBadRequest, `{"status":"error","error":"parse error"}`, observability.ErrUnreachable),
		Entry("in other words", http.StatusOK, `{"status":"success","data":{"resultType":"vector","result":[]}}`, observability.ErrUnreachable),
		Entry("not in JSON", http.StatusOK, `<html>`, observability.ErrUnreachable),
		Entry("too long to read", http.StatusOK, `{"status":"success","data":{"resultType":"matrix","result":[]}}`+strings.Repeat(" ", 4<<20) /* past the 4 MiB the adapter reads */, observability.ErrUnreachable),
		Entry("with a value that is no number", http.StatusOK, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"service_instance_id":"run-1"},"values":[[1798200060,"many"]]}]}}`, observability.ErrUnreachable),
	)

	It("says when Prometheus cannot be reached", func() {
		sut := forBackends().Gone()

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
	sut.Client = backendapis.New(sut.backend.Client(), source, "glc_token")
	return sut
}

// backendsSUT is a source whose parts are all at one backend: two log in
// with a user, the third with the token alone.
type backendsSUT struct {
	*backendapis.Client

	backend *backend
}

// WithPartAnswering makes a part answer with a status.
func (s *backendsSUT) WithPartAnswering(part string, status int) *backendsSUT {
	// Where the backend answers each part.
	pathOf := map[string]string{"metrics": "/prom/api/v1/", "logs": "/loki/api/v1/labels", "traces": "/tempo/api/search/tags"}
	Expect(pathOf).WithOffset(1).To(HaveKey(part))
	s.backend.status[pathOf[part]] = status
	return s
}

// Answering makes every part answer with a body.
func (s *backendsSUT) Answering(body string) *backendsSUT {
	s.backend.answer = body
	return s
}

// StoppingShort makes every answer stop before its end.
func (s *backendsSUT) StoppingShort() *backendsSUT {
	s.backend.short = true
	return s
}

// Gone makes the backend stop answering at all.
func (s *backendsSUT) Gone() *backendsSUT {
	s.backend.Close()
	return s
}

// Form is what the last question to Prometheus sent.
func (s *backendsSUT) Form() map[string][]string {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	return s.backend.form
}

// minute is the minute n after the one a question starts.
func (*backendsSUT) minute(n int) time.Time {
	return time.Date(2026, 12, 25, 12, n, 0, 0, time.UTC)
}

// Question asks for three minutes of some proxies.
func (s *backendsSUT) Question(ids ...string) observability.Question {
	return observability.Question{Measure: observability.RequestsPerSecond, ServiceInstanceIDs: ids, From: s.minute(0), Until: s.minute(3), Step: time.Minute}
}

// QuestionOf asks for a measure of some proxies over three steps.
func (s *backendsSUT) QuestionOf(measure observability.Measure, step time.Duration, ids ...string) observability.Question {
	return observability.Question{Measure: measure, ServiceInstanceIDs: ids, From: s.minute(0), Until: s.minute(0).Add(3 * step), Step: step}
}

func (s *backendsSUT) Asked() []string {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	return s.backend.asked
}

// backend answers each path as Prometheus, Loki and Tempo do, with status when
// one is set for it or for what it starts with.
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
	if status := b.statusOf(r.URL.Path); status != 0 {
		w.WriteHeader(status)
	}
	_, _ = w.Write([]byte(cmp.Or(b.answer, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)))
}

// statusOf is the status set for the path, or for what it starts with.
func (b *backend) statusOf(path string) int {
	for start, status := range b.status {
		if strings.HasPrefix(path, start) {
			return status
		}
	}
	return 0
}
