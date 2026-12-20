package registry_test

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-tools/metrics-registry/registry"
)

var _ = Describe("Reading the metrics the code makes", func() {
	It("reads an instrument's name, kind, unit and description", func() {
		sut := forCode(`func New(meter metric.Meter) {
			_, _ = meter.Int64Counter("app.calls", metric.WithUnit("{call}"), metric.WithDescription("Calls made."))
		}`)

		Expect(sut.Made()).To(ConsistOf(registry.Made{
			Name: "app.calls", Kind: registry.Counter, Unit: "{call}", Description: "Calls made.", File: "app/app.go",
		}))
	})

	It("names the kind of every instrument the meter makes", func() {
		sut := forCode(`func New(meter metric.Meter) {
			_, _ = meter.Float64Histogram("a.histogram")
			_, _ = meter.Int64UpDownCounter("a.updown")
			_, _ = meter.Int64ObservableGauge("a.gauge")
		}`)

		Expect(sut.Kinds()).To(Equal(map[string]string{
			"a.histogram": registry.Histogram, "a.updown": registry.UpDownCounter, "a.gauge": registry.Gauge,
		}))
	})

	It("reads a metric the code writes as an OTLP message, a growing sum as a counter", func() {
		sut := forCode(`func Collect() *metrics.Metric {
			sum := &metrics.Sum{IsMonotonic: true}
			return &metrics.Metric{Name: "app.requests", Unit: "{request}", Description: "Requests.", Data: &metrics.Metric_Sum{Sum: sum}}
		}`)

		Expect(sut.Made()).To(ConsistOf(registry.Made{
			Name: "app.requests", Kind: registry.Counter, Unit: "{request}", Description: "Requests.", File: "app/app.go",
		}))
	})

	It("reads an OTLP sum that may go down as an up and down counter, and a histogram as a histogram", func() {
		sut := forCode(`func Collect() []*metrics.Metric {
			return []*metrics.Metric{
				{Name: "a.updown", Data: &metrics.Metric_Sum{Sum: &metrics.Sum{}}},
				{Name: "a.histogram", Data: &metrics.Metric_ExponentialHistogram{}},
				{Name: "a.gauge", Data: &metrics.Metric_Gauge{}},
			}
		}`)

		Expect(sut.Kinds()).To(Equal(map[string]string{
			"a.updown": registry.UpDownCounter, "a.histogram": registry.Histogram, "a.gauge": registry.Gauge,
		}))
	})

	It("refuses a metric whose name is not a constant, as it could not be listed", func() {
		sut := forCode(`func New(meter metric.Meter, name string) {
			_, _ = meter.Int64Counter(name)
		}`)

		Expect(sut.Error()).To(MatchError(ContainSubstring("name is not a constant")))
	})
})

var _ = Describe("Building the registry", func() {
	It("takes the attributes from the tests, required when every data point held them", func() {
		sut := forBuild().
			Made(registry.Made{Name: "app.calls", Kind: registry.Counter, Unit: "{call}", Description: "Calls.", File: "app/app.go"}).
			Received(registry.Received{
				Name: "app.calls", Kind: registry.Counter, Unit: "{call}", Description: "Calls.", Scope: "hotline-proxy",
				SentTo: []string{"exporters"}, Points: 2,
				Attributes: []registry.ReceivedAttribute{{Key: "server.address", Type: "string", Points: 2}, {Key: "error.type", Type: "string", Points: 1}},
			})

		Expect(sut.Registry()).To(Equal(`# The metrics the Hotline proxy sends, in OpenTelemetry's registry format
# (Weaver's definition/2). Written by ` + "`make metrics`" + ` from the proxy's code
# and what its tests received: do not edit it by hand.
file_format: definition/2
attributes:
- key: error.type
  type: string
  brief: ""
  stability: development
- key: server.address
  type: string
  brief: ""
  stability: development
metrics:
- name: app.calls
  instrument: counter
  unit: "{call}"
  brief: "Calls."
  stability: development
  attributes:
  - ref: error.type
    requirement_level: recommended
  - ref: server.address
    requirement_level: required
  annotations:
    hotline:
      sent_to: [exporters]
      code: app/app.go
`))
	})

	It("takes a library's metric as the tests received it", func() {
		sut := forBuild().
			Received(registry.Received{
				Name: "go.goroutine.count", Kind: registry.UpDownCounter, Unit: "{goroutine}", Description: "Goroutines.",
				Scope: "go.opentelemetry.io/contrib/instrumentation/runtime", SentTo: []string{"telemetry"}, Points: 1,
			})

		Expect(sut.Registry()).To(ContainSubstring(`- name: go.goroutine.count
  instrument: updowncounter
  unit: "{goroutine}"
  brief: "Goroutines."
  stability: development
  annotations:
    hotline:
      sent_to: [telemetry]
      library: "go.opentelemetry.io/contrib/instrumentation/runtime"
`))
	})

	It("fails when a metric of the code was never received by a test", func() {
		sut := forBuild().Made(registry.Made{Name: "app.rare", Kind: registry.Counter, File: "app/app.go"})

		Expect(sut.Error()).To(MatchError(ContainSubstring("made in the code, but no test received it: app.rare (app/app.go)")))
	})

	It("fails when a metric received from the proxy is not in its code", func() {
		sut := forBuild().Received(registry.Received{Name: "app.hidden", Scope: "hotline-proxy", SentTo: []string{"exporters"}})

		Expect(sut.Error()).To(MatchError(ContainSubstring("received from the proxy, but not found in its code: app.hidden")))
	})

	It("fails when the code and the tests disagree on a metric's unit", func() {
		sut := forBuild().
			Made(registry.Made{Name: "app.wait", Kind: registry.Histogram, Unit: "ms"}).
			Received(registry.Received{Name: "app.wait", Kind: registry.Histogram, Unit: "s", Scope: "hotline-proxy", SentTo: []string{"telemetry"}})

		Expect(sut.Error()).To(MatchError(ContainSubstring(`app.wait's unit is "ms" in the code and "s" in the tests`)))
	})

	It("fails when one attribute has two types", func() {
		sut := forBuild().
			Received(registry.Received{Name: "lib.a", Scope: "lib", SentTo: []string{"telemetry"}, Attributes: []registry.ReceivedAttribute{{Key: "code", Type: "int"}}}).
			Received(registry.Received{Name: "lib.b", Scope: "lib", SentTo: []string{"telemetry"}, Attributes: []registry.ReceivedAttribute{{Key: "code", Type: "string"}}})

		Expect(sut.Error()).To(MatchError(ContainSubstring("an attribute has two types: code is int and string")))
	})

	It("fails when a metric was received on no section's receiver", func() {
		sut := forBuild().Received(registry.Received{Name: "lib.a", Scope: "lib"})

		Expect(sut.Error()).To(MatchError(ContainSubstring("received on no receiver section: lib.a")))
	})
})

var _ = Describe("Reading what the tests received", func() {
	It("adds up the lines of each metric, one line for each export", func() {
		sut := forReceivedFile(`{"name": "app.calls", "kind": "counter", "unit": "", "description": "", "scope": "hotline-proxy", "section": "exporters",
			"points": 2, "attributes": [{"key": "error.type", "type": "string", "points": 1}]}
{"name": "app.calls", "kind": "counter", "unit": "", "description": "", "scope": "hotline-proxy", "section": "telemetry",
			"points": 3, "attributes": [{"key": "error.type", "type": "string", "points": 3}, {"key": "server.address", "type": "string", "points": 3}]}`)

		Expect(sut.Received()).To(Equal([]registry.Received{{
			Name: "app.calls", Kind: "counter", Scope: "hotline-proxy", SentTo: []string{"exporters", "telemetry"}, Points: 5,
			Attributes: []registry.ReceivedAttribute{{Key: "error.type", Type: "string", Points: 4}, {Key: "server.address", Type: "string", Points: 3}},
		}}))
	})

	It("notes no section for a receiver that stands in for both", func() {
		sut := forReceivedFile(`{"name": "app.calls", "kind": "counter", "unit": "", "description": "", "scope": "hotline-proxy", "section": "shared", "points": 1, "attributes": null}`)

		Expect(sut.Received()[0].SentTo).To(BeEmpty())
	})

	It("refuses lines that disagree on a metric's unit", func() {
		sut := forReceivedFile(`{"name": "app.wait", "kind": "histogram", "unit": "s", "description": "", "scope": "x", "section": "telemetry", "points": 1, "attributes": null}
{"name": "app.wait", "kind": "histogram", "unit": "ms", "description": "", "scope": "x", "section": "telemetry", "points": 1, "attributes": null}`)

		Expect(sut.Error()).To(MatchError(ContainSubstring("line 2: the code and what the tests received differ: app.wait arrived with two")))
	})

	It("refuses lines that disagree on an attribute's type", func() {
		sut := forReceivedFile(`{"name": "a", "kind": "gauge", "unit": "", "description": "", "scope": "x", "section": "telemetry", "points": 1, "attributes": [{"key": "code", "type": "int", "points": 1}]}
{"name": "a", "kind": "gauge", "unit": "", "description": "", "scope": "x", "section": "telemetry", "points": 1, "attributes": [{"key": "code", "type": "string", "points": 1}]}`)

		Expect(sut.Error()).To(MatchError(ContainSubstring("an attribute has two types: code on a is int and string")))
	})

	It("refuses a field it does not know, so the two sides stay in step", func() {
		sut := forReceivedFile(`{"name": "app.calls", "colour": "red"}`)

		Expect(sut.Error()).To(MatchError(ContainSubstring("line 1")))
	})
})

var _ = Describe("Reading the list of metrics no test can receive", func() {
	It("reads a metric's section and attributes, with ? after one not always there", func() {
		sut := forUntested("# a comment\n\napp.panics telemetry place=string code=int?\n")

		listed := sut.Received()
		Expect(listed).To(HaveLen(1))
		Expect(listed[0].Name).To(Equal("app.panics"))
		Expect(listed[0].SentTo).To(Equal([]string{"telemetry"}))
		Expect(listed[0].Attributes).To(Equal([]registry.ReceivedAttribute{{Key: "place", Type: "string", Points: 1}, {Key: "code", Type: "int", Points: 0}}))
	})

	It("takes the kind, unit and description from the code", func() {
		sut := forBuild().
			Made(registry.Made{Name: "app.panics", Kind: registry.Counter, Unit: "{panic}", Description: "Panics.", File: "app/app.go"}).
			Untested("app.panics telemetry")

		Expect(sut.Registry()).To(ContainSubstring("- name: app.panics\n  instrument: counter\n  unit: \"{panic}\"\n  brief: \"Panics.\"\n"))
	})

	It("refuses a metric a test received, as it does not belong on the list", func() {
		sut := forBuild().
			Made(registry.Made{Name: "app.panics", Kind: registry.Counter}).
			Received(registry.Received{Name: "app.panics", Kind: registry.Counter, Scope: "hotline-proxy", SentTo: []string{"telemetry"}}).
			Untested("app.panics telemetry")

		Expect(sut.Error()).To(MatchError(ContainSubstring("does not belong on the list of untested metrics: app.panics")))
	})

	It("refuses a line with no section", func() {
		sut := forUntested("app.panics\n")

		Expect(sut.Error()).To(MatchError(ContainSubstring("line 1 needs a name and a section")))
	})

	It("refuses an attribute that is not key=type", func() {
		sut := forUntested("app.panics telemetry place\n")

		Expect(sut.Error()).To(MatchError(ContainSubstring("place is not key=type")))
	})
})

// codeSUT is a small Go module whose package app makes metrics with
// OpenTelemetry's metric API and OTLP messages, read by ReadCode.
type codeSUT struct {
	code string
	made []registry.Made
	err  error
	read bool
}

func forCode(code string) *codeSUT { return &codeSUT{code: code} }

func (s *codeSUT) readCode() {
	if s.read {
		return
	}
	s.read = true
	dir := GinkgoT().TempDir()
	// The sample needs the same OpenTelemetry modules as the proxy, so it
	// borrows the proxy's go.sum.
	sums, err := os.ReadFile("../../../src/hotline-proxy/go.sum")
	Expect(err).NotTo(HaveOccurred())
	files := map[string]string{
		"go.mod": `module sample

go 1.27.4

require (
	go.opentelemetry.io/otel/metric v1.48.0
	go.opentelemetry.io/proto/slim/otlp v1.11.1
)
`,
		"go.sum": string(sums),
		"app/app.go": `package app

import (
	"go.opentelemetry.io/otel/metric"
	metrics "go.opentelemetry.io/proto/slim/otlp/metrics/v1"
)

var (
	_ metric.Meter
	_ metrics.Metric
)

` + s.code + "\n",
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		Expect(os.MkdirAll(filepath.Dir(path), 0o750)).To(Succeed())
		Expect(os.WriteFile(path, []byte(text), 0o600)).To(Succeed())
	}
	GinkgoT().Setenv("GOWORK", "off")
	GinkgoT().Setenv("GOFLAGS", "-mod=mod")
	s.made, s.err = registry.ReadCode(dir)
}

// Made are the metrics found.
func (s *codeSUT) Made() []registry.Made {
	s.readCode()
	Expect(s.err).NotTo(HaveOccurred())
	return s.made
}

// Kinds are the kinds of the metrics found, by name.
func (s *codeSUT) Kinds() map[string]string {
	kinds := map[string]string{}
	for _, m := range s.Made() {
		kinds[m.Name] = m.Kind
	}
	return kinds
}

// Error is why the code could not be read.
func (s *codeSUT) Error() error {
	s.readCode()
	return s.err
}

// buildSUT builds a registry from metrics of the code and of the tests.
type buildSUT struct {
	made     []registry.Made
	received []registry.Received
}

func forBuild() *buildSUT { return &buildSUT{} }

func (s *buildSUT) Made(m registry.Made) *buildSUT {
	s.made = append(s.made, m)
	return s
}

func (s *buildSUT) Received(r registry.Received) *buildSUT {
	s.received = append(s.received, r)
	return s
}

// Untested adds the metrics of a list of untested metrics.
func (s *buildSUT) Untested(list string) *buildSUT {
	untested, err := registry.ReadUntested([]byte(list))
	Expect(err).NotTo(HaveOccurred())
	s.received = append(s.received, untested...)
	return s
}

// Registry is the file built.
func (s *buildSUT) Registry() string {
	text, err := registry.Build(s.made, s.received)
	Expect(err).NotTo(HaveOccurred())
	return string(text)
}

// Error is why no file could be built.
func (s *buildSUT) Error() error {
	_, err := registry.Build(s.made, s.received)
	return err
}

// receivedFileSUT is a file of received metrics, as the tests write it.
type receivedFileSUT struct{ text string }

func forReceivedFile(text string) *receivedFileSUT { return &receivedFileSUT{text: text} }

// Received is what the file says the tests received.
func (s *receivedFileSUT) Received() []registry.Received {
	received, err := registry.ReadReceived([]byte(s.text))
	Expect(err).NotTo(HaveOccurred())
	return received
}

// Error is why the file could not be read.
func (s *receivedFileSUT) Error() error {
	_, err := registry.ReadReceived([]byte(s.text))
	return err
}

// untestedSUT is a list of metrics no test can receive.
type untestedSUT struct{ text string }

func forUntested(text string) *untestedSUT { return &untestedSUT{text: text} }

// Received are the list's metrics.
func (s *untestedSUT) Received() []registry.Received {
	received, err := registry.ReadUntested([]byte(s.text))
	Expect(err).NotTo(HaveOccurred())
	return received
}

// Error is why the list could not be read.
func (s *untestedSUT) Error() error {
	_, err := registry.ReadUntested([]byte(s.text))
	return err
}
