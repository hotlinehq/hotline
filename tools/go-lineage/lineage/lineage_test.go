package lineage_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-tools/go-lineage/lineage"
)

var _ = Describe("Working out where each field comes from", func() {
	It("names each field of a record and the input its value comes from", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{attr.String("server.address", r.Host)}}
			}`)

		Expect(sut.Sources("app.call", "server.address")).To(ConsistOf("Request from your app: net/http.Request.Host"))
		Expect(sut.SetIn("app.call", "server.address")).To(ConsistOf("app"))
	})

	It("goes on through a call the rules say a value passes through", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{attr.String("server.address", strings.ToLower(r.Host))}}
			}`)

		Expect(sut.Sources("app.call", "server.address")).To(ConsistOf("Request from your app: net/http.Request.Host"))
	})

	It("follows a value through another module the rules name", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{attr.String("server.address", shared.Host(r))}}
			}`)

		Expect(sut.Sources("app.call", "server.address")).To(ConsistOf("Request from your app: net/http.Request.Host"))
	})

	It("comes back out of a function only through the call it went in by", func() {
		sut := forProgram().
			Code(`func same(s string) string { return s }
			func Handle(r *http.Request) rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{
					attr.String("server.address", same(r.Host)),
					attr.String("url.scheme", same("https")),
				}}
			}`)

		Expect(sut.Sources("app.call", "server.address")).To(ConsistOf("Request from your app: net/http.Request.Host"))
		Expect(sut.Sources("app.call", "url.scheme")).To(ConsistOf(`Proxy itself: constant "https"`))
	})

	It("comes back out of a helper that calls another helper through its own caller", func() {
		sut := forProgram().
			Code(`func inner(s string) string { return s }
			func outer(s string) string { return inner(s) }
			func Handle(r *http.Request) rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{
					attr.String("server.address", outer(r.Host)),
					attr.String("url.scheme", outer("https")),
				}}
			}`)

		Expect(sut.Sources("app.call", "server.address")).To(ConsistOf("Request from your app: net/http.Request.Host"))
		Expect(sut.Sources("app.call", "url.scheme")).To(ConsistOf(`Proxy itself: constant "https"`))
	})

	It("follows a struct field back to every value the code stores into it", func() {
		sut := forProgram().
			Code(`type seen struct{ host string }
			func Handle(r *http.Request) rec.Call {
				s := &seen{host: r.Host}
				return build(s)
			}
			func build(s *seen) rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{attr.String("server.address", s.host)}}
			}`)

		Expect(sut.Sources("app.call", "server.address")).To(ConsistOf("Request from your app: net/http.Request.Host"))
	})

	It("names the message from the record's event field", func() {
		sut := forProgram().
			Code(`func Probe() rec.Call {
				return rec.Call{Event: "app.probe", Attrs: []attr.KeyValue{attr.String("probe.verdict", "ok")}}
			}`)

		Expect(sut.Messages()).To(ConsistOf("app.probe"))
	})

	It("puts a field added to a record made elsewhere into every message of its type", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				return Place(rec.Call{Attrs: []attr.KeyValue{attr.String("server.address", r.Host)}})
			}
			func Probe() rec.Call {
				return Place(rec.Call{Event: "app.probe"})
			}
			func Place(c rec.Call) rec.Call {
				c.Attrs = append(c.Attrs, attr.Int("ledger.index", 7))
				return c
			}`)

		Expect(sut.Fields("app.call")).To(ConsistOf("ledger.index", "server.address"))
		Expect(sut.Fields("app.probe")).To(ConsistOf("ledger.index"))
	})

	It("puts a span's fields into the trace of the record that holds it", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				spans := []rec.Span{{Name: "vendor call", Attrs: []attr.KeyValue{attr.String("http.request.method", r.Method)}}}
				return rec.Call{Spans: spans}
			}`)

		Expect(sut.Fields("app.call trace")).To(ConsistOf("http.request.method", "span: vendor call"))
		Expect(sut.Sources("app.call trace", "http.request.method")).To(ConsistOf("Request from your app: net/http.Request.Method"))
	})

	It("turns a struct field the rules name into a field of the message", func() {
		sut := forProgram().
			Code(`func Handle() rec.Call {
				return rec.Call{At: time.Now(), Attrs: []attr.KeyValue{attr.Bool("ok", true)}}
			}`)

		Expect(sut.Sources("app.call", "time")).To(ConsistOf("Proxy itself: time.Now"))
	})

	It("reads a helper's key from the constant beside it", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{semconv.ServerAddress(r.Host)}}
			}`)

		Expect(sut.Fields("app.call")).To(ConsistOf("server.address"))
	})

	It("writes the parts of a name the code works out while it runs as a star", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				var attrs []attr.KeyValue
				for name := range r.Header {
					attrs = append(attrs, attr.String("http.request.header."+name, r.Header.Get(name)))
				}
				return rec.Call{Attrs: attrs}
			}`)

		Expect(sut.Fields("app.call")).To(ConsistOf("http.request.header.*"))
		Expect(sut.Sources("app.call", "http.request.header.*")).To(ConsistOf("Request from your app: net/http.Request.Header"))
	})

	It("lists the fields that reach no message on their own", func() {
		sut := forProgram().
			Code(`var Label = attr.String("metric.label", "x")
			func Handle() rec.Call { return rec.Call{} }`)

		Expect(sut.Fields("not in a message")).To(ConsistOf("metric.label"))
	})

	It("names each constant a field is set to by its value", func() {
		sut := forProgram().
			Code(`const retries = 3
			func Handle(r *http.Request) rec.Call {
				mode := "passthrough"
				if r.ContentLength > 9 {
					mode = "intercept"
				}
				return rec.Call{Attrs: []attr.KeyValue{attr.String("mode", mode), attr.Int("retries", retries)}}
			}`)

		Expect(sut.Sources("app.call", "mode")).To(ConsistOf(`Proxy itself: constant "intercept"`, `Proxy itself: constant "passthrough"`))
		Expect(sut.Sources("app.call", "retries")).To(ConsistOf("Proxy itself: constant 3"))
	})

	It("gives each field the Go type of its value", func() {
		sut := forProgram().
			Code(`func Handle() rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{attr.Int("retries", 3)}}
			}`)

		Expect(sut.Type("app.call", "retries")).To(Equal("int"))
	})

	It("lists every value of a field the code only sets to constants", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				mode := "passthrough"
				if r.ContentLength > 9 {
					mode = "intercept"
				}
				return rec.Call{Attrs: []attr.KeyValue{attr.String("mode", mode)}}
			}`)

		Expect(sut.Values("app.call", "mode")).To(Equal([]string{`"intercept"`, `"passthrough"`}))
	})

	It("names a value by the constant its package gives it", func() {
		sut := forProgram().
			Code(`type Level int
			const LevelInfo Level = 9
			func level(l Level) attr.KeyValue { return attr.Int("level", int(l)) }
			func Handle() rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{level(LevelInfo)}}
			}`)

		Expect(sut.Values("app.call", "level")).To(Equal([]string{"app.LevelInfo"}))
	})

	It("gives no values to a field the code works out, such as a count", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				n := 0
				for range r.Header {
					n++
				}
				return rec.Call{Attrs: []attr.KeyValue{attr.Int("count", n)}}
			}`)

		Expect(sut.Values("app.call", "count")).To(BeEmpty())
	})

	It("leaves out a constant that is only a piece used to work the value out", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{attr.String("hash", "sha256:"+r.Host)}}
			}`)

		Expect(sut.Sources("app.call", "hash")).To(ConsistOf("Request from your app: net/http.Request.Host"))
		Expect(sut.Values("app.call", "hash")).To(BeEmpty())
	})

	It("fails, naming every source no group rule fits", func() {
		sut := forProgram().
			Code(`func Handle(r *http.Request) rec.Call {
				return rec.Call{Attrs: []attr.KeyValue{attr.String("client.address", r.RemoteAddr)}}
			}`)

		Expect(sut.Error()).To(MatchError(ContainSubstring("net/http.Request.RemoteAddr")))
	})
})

var _ = Describe("Reading the rules", func() {
	It("refuses a rule it does not know, with its line", func() {
		sut := forRules("# fine", "sink a/b", "follw strings.")

		Expect(sut.Error()).To(MatchError(ContainSubstring("line 3")))
	})

	It("refuses a quote that is not closed", func() {
		sut := forRules(`group "Proxy itself time.`)

		Expect(sut.Error()).To(MatchError(ContainSubstring("quote")))
	})

	It("refuses a record role it does not know", func() {
		sut := forRules(`record a.B colour=red`)

		Expect(sut.Error()).To(MatchError(ContainSubstring("colour=red")))
	})

	It("refuses a role a span does not have", func() {
		sut := forRules(`span a.S event=Event`)

		Expect(sut.Error()).To(MatchError(ContainSubstring("event=Event")))
	})

	It("lists the groups in the order the rules give them", func() {
		sut := forRules(`group "Proxy itself" time.`, `group Connections net.`)

		Expect(sut.Groups()).To(Equal([]string{"Proxy itself", "Connections"}))
	})
})

var _ = Describe("Adding examples from the examples file", func() {
	It("sets the example the file gives a field", func() {
		sut := forExamples("# a comment", "app.call\tserver.address\t\"api.example.com\"")

		Expect(sut.Example("app.call", "server.address")).To(Equal(`"api.example.com"`))
	})

	It("fails on an example for a field the code no longer sets", func() {
		sut := forExamples("app.call\tgone.field\t1")

		Expect(sut.Error()).To(MatchError(ContainSubstring("no such field: app.call gone.field")))
	})

	It("fails on an example for a field whose values the code gives", func() {
		sut := forExamples("app.call\tmode\t\"intercept\"")

		Expect(sut.Error()).To(MatchError(ContainSubstring("remove their examples: app.call mode")))
	})

	It("fails on a second example for the same field", func() {
		sut := forExamples("app.call\tserver.address\t1", "app.call\tserver.address\t2")

		Expect(sut.Error()).To(MatchError(ContainSubstring("line 2")))
	})

	It("fails on a line that is not three parts cut by tabs", func() {
		sut := forExamples("app.call server.address 1")

		Expect(sut.Error()).To(MatchError(ContainSubstring("line 1")))
	})
})

var _ = Describe("Writing OpenLineage", func() {
	It("writes the values of a field the code gives them all as its description", func() {
		sut := forOpenLineage().
			Message("hotline.request", lineage.Field{Name: "mode", Type: "string", Values: []string{`"a"`, `"b"`}})

		Expect(sut.Event().Schema("hotline.request", "mode")).To(Equal(`string, one of "a", "b"`))
	})

	It("writes each field's type, and its example as the description", func() {
		sut := forOpenLineage().
			Message("hotline.request", lineage.Field{Name: "retries", Type: "int", Example: "3"})

		Expect(sut.Event().Schema("hotline.request", "retries")).To(Equal("int, for example 3"))
	})

	It("writes one input per group used and one output per message, with each field's inputs", func() {
		sut := forOpenLineage().
			Message("hotline.request", lineage.Field{
				Name: "server.address", SetIn: []string{"internal/record"},
				From: []lineage.Source{{Group: "Request from your app", Name: "net/http.Request.Host"}},
			})

		ev := sut.Event()

		Expect(ev.Inputs).To(Equal([]dataset{{Name: "Request from your app", Fields: []string{"net/http.Request.Host"}}}))
		Expect(ev.Outputs).To(Equal([]dataset{{Name: "hotline.request", Fields: []string{"server.address"}}}))
		Expect(ev.Lineage("hotline.request", "server.address")).To(Equal([]string{
			"Request from your app net/http.Request.Host (set in internal/record)",
		}))
	})

	It("gives the same lineage the same run and time, so the file changes only with the lineage", func() {
		sut := forOpenLineage().Message("hotline.request", lineage.Field{Name: "time"})

		Expect(sut.Event().RunID).To(Equal(sut.Event().RunID))
		Expect(sut.Event().RunID).To(MatchRegexp(`^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`))
		Expect(sut.Event().Time).To(Equal("1970-01-01T00:00:00Z"))
	})
})

// fixedFiles are the fixed part of the program the tests read: a small
// attribute package like OpenTelemetry's, a helper package like semconv,
// and the record and span types.
func fixedFiles() map[string]string {
	return map[string]string{
		"go.mod": "module sample\n\ngo 1.27\n\nrequire shared v0.0.0\n\nreplace shared => ./shared\n",
		// A second module, whose code the rules say to read too.
		"shared/go.mod": "module shared\n\ngo 1.27\n",
		"shared/host/host.go": `package host

import "net/http"

func Host(r *http.Request) string { return r.Host }
`,
		"attr/attr.go": `package attr

type Key string
type KeyValue struct { Key Key; Value any }

func String(k string, v string) KeyValue { return KeyValue{Key(k), v} }
func Int(k string, v int) KeyValue { return KeyValue{Key(k), v} }
func Bool(k string, v bool) KeyValue { return KeyValue{Key(k), v} }
func (k Key) String(v string) KeyValue { return KeyValue{k, v} }
`,
		"semconv/semconv.go": `package semconv

import "sample/attr"

const ServerAddressKey = attr.Key("server.address")

func ServerAddress(v string) attr.KeyValue { return ServerAddressKey.String(v) }
`,
		"rec/rec.go": `package rec

import (
	"time"

	"sample/attr"
)

type Call struct {
	Event string
	At    time.Time
	Attrs []attr.KeyValue
	Spans []Span
}

type Span struct {
	Name  string
	Attrs []attr.KeyValue
}
`,
	}
}

const sampleRules = `
# attr and semconv stand for other modules, as OpenTelemetry's are.
skip sample/attr sample/semconv
module shared
sink sample/attr
helper sample/semconv
record sample/rec.Call event=Event default=app.call attrs=Attrs spans=Spans
span   sample/rec.Span name=Name attrs=Attrs
field  sample/rec.Call.At time
follow strings. net/http.Header.
group "Request from your app" net/http.Request.Host net/http.Request.Method net/http.Request.Header
group "Proxy itself" "constant " time.
`

// programSUT is a small Go module written to a folder, with the rules
// above, read by lineage.Trace.
type programSUT struct {
	code     string
	messages []lineage.Message
	err      error
	traced   bool
}

func forProgram() *programSUT { return &programSUT{} }

// Code is the body of the module's package app, after its imports.
func (s *programSUT) Code(code string) *programSUT {
	s.code = code
	return s
}

func (s *programSUT) trace() {
	if s.traced {
		return
	}
	s.traced = true
	dir := GinkgoT().TempDir()
	files := map[string]string{"app/app.go": `package app

import (
	"net/http"
	"strings"
	"time"

	"sample/attr"
	"sample/rec"
	"sample/semconv"
	shared "shared/host"
)

var (
	_ = strings.ToLower
	_ = time.Now
	_ = semconv.ServerAddress
	_ = shared.Host
	_ http.Header
)

` + s.code + "\n"}
	for name, text := range fixedFiles() {
		files[name] = text
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		Expect(os.MkdirAll(filepath.Dir(path), 0o750)).To(Succeed())
		Expect(os.WriteFile(path, []byte(text), 0o600)).To(Succeed())
	}
	rules, err := lineage.ReadRules([]byte(sampleRules))
	Expect(err).NotTo(HaveOccurred())
	s.messages, s.err = lineage.Trace(dir, rules)
}

func (s *programSUT) result() []lineage.Message {
	s.trace()
	Expect(s.err).NotTo(HaveOccurred())
	return s.messages
}

// Messages names the messages found.
func (s *programSUT) Messages() []string {
	var names []string
	for _, m := range s.result() {
		if m.Name != "not in a message" {
			names = append(names, m.Name)
		}
	}
	return names
}

// Fields names the fields of one message.
func (s *programSUT) Fields(message string) []string {
	var names []string
	for _, f := range s.message(message).Fields {
		names = append(names, f.Name)
	}
	return names
}

// Sources lists where one field comes from, as "group: source".
func (s *programSUT) Sources(message, field string) []string {
	var out []string
	for _, src := range s.field(message, field).From {
		out = append(out, src.Group+": "+src.Name)
	}
	return out
}

// SetIn lists the packages that set one field.
func (s *programSUT) SetIn(message, field string) []string {
	return s.field(message, field).SetIn
}

// Error is the error the trace ends with.
func (s *programSUT) Type(message, field string) string { return s.field(message, field).Type }

func (s *programSUT) Values(message, field string) []string { return s.field(message, field).Values }

func (s *programSUT) Error() error {
	s.trace()
	return s.err
}

func (s *programSUT) message(name string) lineage.Message {
	for _, m := range s.result() {
		if m.Name == name {
			return m
		}
	}
	Fail("no message " + name)
	return lineage.Message{}
}

func (s *programSUT) field(message, name string) lineage.Field {
	for _, f := range s.message(message).Fields {
		if f.Name == name {
			return f
		}
	}
	Fail("no field " + name + " in " + message)
	return lineage.Field{}
}

// rulesSUT reads a rules file made of the given lines.
type rulesSUT struct {
	text string
}

func forRules(lines ...string) *rulesSUT {
	return &rulesSUT{text: strings.Join(lines, "\n") + "\n"}
}

// Error is what reading the rules fails with.
func (s *rulesSUT) Error() error {
	_, err := lineage.ReadRules([]byte(s.text))
	return err
}

// Groups lists the input groups of rules that read without error.
func (s *rulesSUT) Groups() []string {
	rules, err := lineage.ReadRules([]byte(s.text))
	Expect(err).NotTo(HaveOccurred())
	return rules.Groups()
}

// examplesSUT adds an examples file made of the given lines to one
// message, app.call, with two fields: server.address, and mode, whose
// values the code gives.
type examplesSUT struct {
	text string
}

func forExamples(lines ...string) *examplesSUT {
	return &examplesSUT{text: strings.Join(lines, "\n") + "\n"}
}

func (s *examplesSUT) add() ([]lineage.Message, error) {
	return lineage.AddExamples([]lineage.Message{
		{Name: "app.call", Fields: []lineage.Field{{Name: "server.address"}, {Name: "mode", Values: []string{`"intercept"`}}}},
	}, []byte(s.text))
}

// Error is what adding the examples fails with.
func (s *examplesSUT) Error() error {
	_, err := s.add()
	return err
}

// Example is a field's example once the file is added.
func (s *examplesSUT) Example(message, field string) string {
	messages, err := s.add()
	Expect(err).NotTo(HaveOccurred())
	for _, m := range messages {
		for _, f := range m.Fields {
			if m.Name == message && f.Name == field {
				return f.Example
			}
		}
	}
	Fail("no field " + field + " in " + message)
	return ""
}

// openLineageSUT writes messages as OpenLineage and reads the result back.
type openLineageSUT struct {
	messages []lineage.Message
}

func forOpenLineage() *openLineageSUT { return &openLineageSUT{} }

func (s *openLineageSUT) Message(name string, fields ...lineage.Field) *openLineageSUT {
	s.messages = append(s.messages, lineage.Message{Name: name, Fields: fields})
	return s
}

// dataset is a dataset of the event: its name and its fields.
type dataset struct {
	Name   string
	Fields []string
}

// event is what the tests check of a run event.
type event struct {
	RunID, Time     string
	Inputs, Outputs []dataset
	lineage         map[string]map[string][]string
	schema          map[string]map[string]string
}

// Schema is a field's type and description, as "type, description".
func (e event) Schema(output, field string) string { return e.schema[output][field] }

// Lineage lists a field's inputs as "dataset field (description)".
func (e event) Lineage(output, field string) []string { return e.lineage[output][field] }

func (s *openLineageSUT) Event() event {
	data, err := lineage.OpenLineage("hotline-proxy", "hotline-proxy",
		[]string{"Request from your app", "Proxy itself"}, s.messages)
	Expect(err).NotTo(HaveOccurred())
	var raw struct {
		EventTime string `json:"eventTime"`
		Run       struct {
			RunID string `json:"runId"`
		} `json:"run"`
		Inputs  []rawDataset `json:"inputs"`
		Outputs []rawDataset `json:"outputs"`
	}
	Expect(json.Unmarshal(data, &raw)).To(Succeed())
	ev := event{RunID: raw.Run.RunID, Time: raw.EventTime, lineage: map[string]map[string][]string{}, schema: map[string]map[string]string{}}
	for _, d := range raw.Inputs {
		ev.Inputs = append(ev.Inputs, d.short())
	}
	for _, d := range raw.Outputs {
		ev.Outputs = append(ev.Outputs, d.short())
		ev.lineage[d.Name] = map[string][]string{}
		ev.schema[d.Name] = map[string]string{}
		for _, f := range d.Facets.Schema.Fields {
			ev.schema[d.Name][f.Name] = f.Type + ", " + f.Description
		}
		for name, f := range d.Facets.ColumnLineage.Fields {
			for _, in := range f.InputFields {
				ev.lineage[d.Name][name] = append(ev.lineage[d.Name][name],
					in.Name+" "+in.Field+" ("+in.Transformations[0].Description+")")
			}
		}
	}
	return ev
}

type rawDataset struct {
	Name   string `json:"name"`
	Facets struct {
		Schema struct {
			Fields []struct {
				Name        string `json:"name"`
				Type        string `json:"type"`
				Description string `json:"description"`
			} `json:"fields"`
		} `json:"schema"`
		ColumnLineage struct {
			Fields map[string]struct {
				InputFields []struct {
					Name            string `json:"name"`
					Field           string `json:"field"`
					Transformations []struct {
						Description string `json:"description"`
					} `json:"transformations"`
				} `json:"inputFields"`
			} `json:"fields"`
		} `json:"columnLineage"`
	} `json:"facets"`
}

func (d rawDataset) short() dataset {
	out := dataset{Name: d.Name}
	for _, f := range d.Facets.Schema.Fields {
		out.Fields = append(out.Fields, f.Name)
	}
	return out
}
