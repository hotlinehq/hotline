package adminapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/observability"
)

var _ = Describe("Queries through the admin API", func() {
	It("answer with the points of each proxy", func() {
		sut := forQueries()
		sut.source.series = []observability.Series{{ServiceInstanceID: "run-1", Points: []observability.Point{{At: sut.nine, Value: 2.5}}}}

		Expect(sut.Ask(`"serviceInstanceIds":["run-1","run-2"]`).Body).To(MatchJSON(`{"series":[{"serviceInstanceId":"run-1","points":[{"at":"2026-12-22T09:00:00Z","value":2.5}]}]}`))
		Expect(sut.source.asked).To(Equal([]observability.Question{{
			Measure: observability.RequestsPerSecond, ServiceInstanceIDs: []string{"run-1", "run-2"},
			From: sut.nine, Until: sut.nine.Add(time.Hour), Step: time.Minute,
		}}))
	})

	It("answer with no series when no proxy has points", func() {
		sut := forQueries()

		Expect(sut.Ask(`"serviceInstanceIds":["run-1"]`).Body).To(MatchJSON(`{"series":[]}`))
	})

	It("refuse a question the source cannot be asked", func() {
		sut := forQueries()

		Expect(sut.Ask(`"serviceInstanceIds":["run-1","run-1"]`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.serviceInstanceIds"`))
		Expect(sut.AskBetween("2026-12-22T09:00:30Z", "2026-12-22T10:00:00Z")).To(refuse(http.StatusUnprocessableEntity, `"place":"body.from"`))
		Expect(sut.AskBetween("2026-12-22T09:00:00Z", "2026-12-22T10:00:30Z")).To(refuse(http.StatusUnprocessableEntity, `"place":"body.until"`))
		Expect(sut.AskBetween("2026-12-22T09:00:00Z", "2026-12-23T09:00:00Z")).To(HaveField("Code", http.StatusOK), "a day of one proxy")
		Expect(sut.AskMany(61)).To(refuse(http.StatusUnprocessableEntity, `"place":"body"`), "more than an hour of 500 proxies")
		Expect(sut.source.asked).To(HaveLen(1), "only the day of one proxy is asked")
	})

	It("say when the source does not answer, and log why", func() {
		sut := forQueries()
		sut.source.err = fmt.Errorf("%w by 10.0.0.7", errRefused)

		reply := sut.Ask(`"serviceInstanceIds":["run-1"]`)

		Expect(reply).To(refuse(http.StatusBadGateway, "the observability source did not answer"))
		Expect(reply.Body.String()).NotTo(ContainSubstring("10.0.0.7"))
		Expect(sut.log).To(gbytes.Say(`msg="observability source did not answer" error="connection refused by 10.0.0.7"`))
	})

	It("say when the organization has no observability source to read, after what is wrong with the question", func() {
		sut := forQueries()
		sut.WithoutSource()

		Expect(sut.Ask(`"serviceInstanceIds":["run-1"]`)).To(refuse(http.StatusConflict, "there is no key to keep or read the token of an observability source"), "this control plane has no key for secrets")
		Expect(sut.Ask(`"serviceInstanceIds":["run-1","run-1"]`)).To(refuse(http.StatusUnprocessableEntity, `"place":"body.serviceInstanceIds"`), "a wrong question is told first")
	})
})

func forQueries() queriesSUT {
	sut := forCompany()
	_, jan := sut.OrganizationOf("Acme", "jan@acme.example")
	return queriesSUT{browserSUT: jan, nine: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
}

// queriesSUT is Jan, a viewer of Acme, asking its observability source.
type queriesSUT struct {
	browserSUT

	nine time.Time
}

// Ask asks for requests per second from 9:00 until 10:00, with the
// proxies in JSON.
func (s queriesSUT) Ask(proxies string) *httptest.ResponseRecorder {
	return s.call(http.MethodPost, "/api/v1/queries",
		`{"measure":"requestsPerSecond",`+proxies+`,"from":"2026-12-22T09:00:00Z","until":"2026-12-22T10:00:00Z","stepSeconds":60}`)
}

// AskBetween asks about one proxy from a time until another.
func (s queriesSUT) AskBetween(from, until string) *httptest.ResponseRecorder {
	return s.call(http.MethodPost, "/api/v1/queries",
		`{"measure":"requestsPerSecond","serviceInstanceIds":["run-1"],"from":"`+from+`","until":"`+until+`","stepSeconds":60}`)
}

// AskMany asks about 500 proxies from 9:00 for a number of minutes.
func (s queriesSUT) AskMany(minutes int) *httptest.ResponseRecorder {
	proxies := make([]string, 500)
	for i := range proxies {
		proxies[i] = `"run-` + strconv.Itoa(i) + `"`
	}
	until := s.nine.Add(time.Duration(minutes) * time.Minute).Format(time.RFC3339)
	return s.call(http.MethodPost, "/api/v1/queries",
		`{"measure":"requestsPerSecond","serviceInstanceIds":[`+strings.Join(proxies, ",")+`],"from":"2026-12-22T09:00:00Z","until":"`+until+`","stepSeconds":60}`)
}

var errRefused = errors.New("connection refused")

// pretendSource is an observability source that gives the series, or the
// error, and remembers what it was asked.
type pretendSource struct {
	series []observability.Series
	err    error
	asked  []observability.Question
}

func (p *pretendSource) Answer(_ context.Context, question observability.Question) ([]observability.Series, error) {
	p.asked = append(p.asked, question)
	return p.series, p.err
}
