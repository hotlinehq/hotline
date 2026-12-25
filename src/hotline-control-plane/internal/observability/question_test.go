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

	It("has a point a minute", func() {
		sut := forQuestion()
		sut.question.Step = time.Second

		Expect(sut.Check()).To(MatchError(observability.ErrStep))
	})

	It("starts on a whole minute", func() {
		sut := forQuestion()
		sut.question.From = sut.question.From.Add(time.Second)

		Expect(sut.Check()).To(MatchError(observability.ErrFrom))
	})

	It("ends on a whole minute, after it starts, and at most a day after", func() {
		sut := forQuestion()
		sut.question.Until = sut.question.From
		Expect(sut.Check()).To(MatchError(observability.ErrUntil), "no time at all")

		sut.question.Until = sut.question.From.Add(time.Hour + time.Second)
		Expect(sut.Check()).To(MatchError(observability.ErrUntil), "not on a minute")

		sut.question.Until = sut.question.From.Add(24*time.Hour + time.Minute)
		Expect(sut.Check()).To(MatchError(observability.ErrUntil), "more than a day")

		sut.question.Until = sut.question.From.Add(24 * time.Hour)
		Expect(sut.Check()).To(Succeed())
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
