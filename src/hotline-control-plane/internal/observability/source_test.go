package observability_test

import (
	"errors"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/observability"
)

var _ = Describe("A source", func() {
	It("has a push address, and an address for each part, with a token to read it", func() {
		sut := forSource()

		Expect(sut.Check()).To(Succeed())
	})

	It("takes a user for a part, or none", func() {
		sut := forSource()
		sut.source.Metrics.User = "123456"

		Expect(sut.Check()).To(Succeed())
	})

	It("has a push address on the web", func() {
		sut := forSource()
		for _, address := range []string{"", "otlp.acme.example", "ftp://otlp.acme.example", "https://", "https://user:password@otlp.acme.example", "https://otlp.acme.example/tenant@eu/otlp", "https://otlp.acme.example/?key=1", "https://otlp.acme.example/#top", "https://otlp.acme.example/" + strings.Repeat("a", 500)} {
			sut.source.PushAddress = address

			Expect(sut.Check()).To(MatchError(observability.ErrPushAddress), address)
		}
	})

	It("says which part has an address that is not on the web", func() {
		sut := forSource()
		sut.source.Logs.Address = "loki.acme.example"

		err := sut.Check()

		Expect(err).To(MatchError(observability.ErrAddress))
		Expect(sut.PartOf(err)).To(Equal("logs"))
	})

	It("says which part has a user that is too long, or has a space", func() {
		sut := forSource()
		sut.source.Traces.User = strings.Repeat("u", 101)
		Expect(sut.PartOf(sut.Check())).To(Equal("traces"))

		sut.source.Traces.User = "team:a"
		Expect(sut.PartOf(sut.Check())).To(Equal("traces"), "a colon ends the user of a login with a password")

		sut.source.Traces.User = "a user"
		err := sut.Check()

		Expect(err).To(MatchError(observability.ErrUser))
		Expect(err).To(MatchError("traces: " + observability.ErrUser.Error()))
	})

	It("is read with a token of 1 to 10,000 letters, digits and signs", func() {
		sut := forSource()
		for _, token := range []string{"", strings.Repeat("t", 10_001), "a token", "tökén", "line\n"} {
			sut.token = token

			Expect(sut.Check()).To(MatchError(observability.ErrToken), token)
		}
	})
})

func forSource() *sourceSUT {
	return &sourceSUT{
		source: observability.Source{
			PushAddress: "https://otlp.acme.example/otlp",
			Metrics:     observability.Part{Address: "https://prometheus.acme.example/api/prom"},
			Logs:        observability.Part{Address: "https://loki.acme.example"},
			Traces:      observability.Part{Address: "https://tempo.acme.example"},
		},
		token: "glc_token",
	}
}

type sourceSUT struct {
	source observability.Source
	token  string
}

func (s *sourceSUT) Check() error { return s.source.Check(s.token) }

// PartOf is the part an error names.
func (s *sourceSUT) PartOf(err error) string {
	wrong, isPart := errors.AsType[*observability.PartError](err)
	Expect(isPart).WithOffset(1).To(BeTrue(), "%v", err)
	return wrong.Part
}
