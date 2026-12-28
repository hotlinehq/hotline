package observability_test

import (
	"strconv"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/observability"
)

var _ = Describe("A question", func() {
	It("is asked for the requests per second of a page of proxies, a point a minute", func() {
		sut := forQuestion()

		Expect(sut.Check()).To(Succeed())
	})

	It("names what it counts", func() {
		sut := forQuestion()
		sut.question.Measure = "bytesPerSecond"

		Expect(sut.Check()).To(MatchError(observability.ErrMeasure))
	})

	It("asks for 1 to 500 different proxies", func() {
		sut := forQuestion()
		sut.question.ServiceInstanceIDs = nil
		Expect(sut.Check()).To(MatchError(observability.ErrProxies))

		sut.question.ServiceInstanceIDs = sut.proxies(501)
		Expect(sut.Check()).To(MatchError(observability.ErrProxies))

		sut.question.ServiceInstanceIDs = []string{"run-1", "run-1"}
		Expect(sut.Check()).To(MatchError(observability.ErrProxies), "the same proxy twice")

		sut.question.ServiceInstanceIDs = sut.proxies(500)
		Expect(sut.Check()).To(Succeed())
	})

	It("asks for any of the measures a proxy's details chart", func() {
		sut := forQuestion()
		for _, measure := range observability.Measures() {
			sut.question.Measure = measure
			Expect(sut.Check()).To(Succeed(), string(measure))
		}
		Expect(observability.Measures()).To(HaveLen(12))
	})

	It("reads each measure from one of the proxy's metrics, and names what splits its lines", func() {
		Expect(observability.CallsInProgress.Reads()).To(Equal(observability.Reading{
			Metric: "http.server.active_requests", Way: observability.Highest, SplitBy: []string{"hotline.ingress"},
		}))
		Expect(observability.SlowestCallSeconds.Reads()).To(Equal(observability.Reading{
			Metric: "http.client.request.duration", Unit: "s", Way: observability.Slowest5Percent, SplitBy: []string{"hotline.ingress"},
		}))
		Expect(observability.RecordsLost.Reads().SplitBy).To(Equal([]string{"hotline.exporter", "hotline.drop.reason"}))
		Expect(observability.RequestsPerSecond.Reads().SplitBy).To(BeEmpty(), "a line for each proxy")
		for _, measure := range observability.Measures() {
			Expect(measure.Reads().Metric).NotTo(BeEmpty(), string(measure))
		}
		Expect(observability.Measure("bytesPerSecond").Reads()).To(BeZero())
	})

	It("has a point a minute, or each whole number of minutes from 5", func() {
		sut := forQuestion()
		sut.question.Step = time.Second
		Expect(sut.Check()).To(MatchError(observability.ErrStep))

		sut.question.Step = 2 * time.Minute
		Expect(sut.Check()).To(MatchError(observability.ErrStep), "too short to have two sends")

		sut.question.Step = 5*time.Minute + time.Second
		Expect(sut.Check()).To(MatchError(observability.ErrStep), "not whole minutes")

		sut.question.Step = 15 * time.Minute
		Expect(sut.Check()).To(Succeed())
	})

	It("counts over all its time with one step as long as it", func() {
		sut := forQuestion()
		sut.question.Measure = observability.AppTLSFailures
		sut.question.Step = time.Hour

		Expect(sut.Check()).To(Succeed())
	})

	It("starts on a whole minute", func() {
		sut := forQuestion()
		sut.question.From = sut.question.From.Add(time.Second)

		Expect(sut.Check()).To(MatchError(observability.ErrFrom))
	})

	It("ends a whole number of steps after it starts, and at most 31 days after", func() {
		sut := forQuestion()
		sut.question.Until = sut.question.From
		Expect(sut.Check()).To(MatchError(observability.ErrUntil), "no time at all")

		sut.question.Until = sut.question.From.Add(time.Hour + time.Second)
		Expect(sut.Check()).To(MatchError(observability.ErrUntil), "not on a minute")

		sut.question.Step = 15 * time.Minute
		sut.question.Until = sut.question.From.Add(time.Hour + 5*time.Minute)
		Expect(sut.Check()).To(MatchError(observability.ErrUntil), "not a whole number of steps")

		sut.question.ServiceInstanceIDs = []string{"run-1"}
		sut.question.Until = sut.question.From.Add(31*24*time.Hour + 15*time.Minute)
		Expect(sut.Check()).To(MatchError(observability.ErrUntil), "more than 31 days")

		sut.question.Until = sut.question.From.Add(31 * 24 * time.Hour)
		Expect(sut.Check()).To(Succeed(), "a month of one proxy, a point each 15 minutes")
	})

	It("asks for at most an hour of 500 proxies, or as many points", func() {
		sut := forQuestion()
		sut.question.ServiceInstanceIDs = sut.proxies(500)
		Expect(sut.Check()).To(Succeed())

		sut.question.Until = sut.question.Until.Add(time.Minute)
		Expect(sut.Check()).To(MatchError(observability.ErrPoints))

		sut.question.ServiceInstanceIDs = sut.proxies(20)
		sut.question.Until = sut.question.From.Add(24 * time.Hour)
		Expect(sut.Check()).To(Succeed())

		sut.question.ServiceInstanceIDs = []string{"run-1"}
		sut.question.Until = sut.question.From.Add(31 * 24 * time.Hour)
		Expect(sut.Check()).To(MatchError(observability.ErrPoints), "a month, a point a minute")

		sut.question.Until = sut.question.From.Add(11000 * time.Minute)
		Expect(sut.Check()).To(Succeed(), "as many steps as Prometheus answers")

		sut.question.Until = sut.question.From.Add(8 * 24 * time.Hour)
		Expect(sut.Check()).To(MatchError(observability.ErrPoints), "8 days of one proxy a point a minute, more steps than Prometheus answers")
	})
})

func forQuestion() *questionSUT {
	from := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	return &questionSUT{question: observability.Question{
		Measure: observability.RequestsPerSecond, ServiceInstanceIDs: []string{"run-1", "run-2"},
		From: from, Until: from.Add(time.Hour), Step: time.Minute,
	}}
}

type questionSUT struct {
	question observability.Question
}

func (s *questionSUT) Check() error {
	return s.question.Check()
}

func (s *questionSUT) proxies(count int) []string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = "run-" + strconv.Itoa(i)
	}
	return ids
}
