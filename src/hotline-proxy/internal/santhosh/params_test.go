package santhosh_test

import (
	"net/http"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/santhosh"
	"hotline-proxy/internal/spec"
)

var _ = Describe("Checking the whole query string with santhosh", func() {
	sut := paramCheckSUT{}

	It("reports nothing for a missing query string that is not required", func() {
		sut.forParam(spec.Param{Name: "q", In: "query", WholeQuery: spec.ReadsText, Schema: spec.Schema{"type": "string"}})
		Expect(sut.FindingsForQuery("")).To(BeEmpty())
	})

	It("only reads a query string that has no schema", func() {
		sut.forParam(spec.Param{Name: "q", In: "query", WholeQuery: spec.ReadsJSON})
		Expect(sut.FindingsForQuery("%7B%7D")).To(BeEmpty())
		Expect(sut.FindingsForQuery("%7B")).To(Equal([]spec.Finding{{Part: "query", Place: "$", Rule: "querystring"}}))
	})

	It("reports a query string whose percent signs do not decode", func() {
		sut.forParam(spec.Param{Name: "q", In: "query", WholeQuery: spec.ReadsText, Schema: spec.Schema{"type": "string"}})
		Expect(sut.FindingsForQuery("%zz")).To(Equal([]spec.Finding{{Part: "query", Place: "$", Rule: "querystring"}}))
	})
})

var _ = Describe("Checking cookies with santhosh", func() {
	sut := paramCheckSUT{}

	It("checks a form cookie whose percent signs do not decode as written", func() {
		sut.forParam(spec.Param{Name: "theme", In: "cookie", Decode: true, Schema: spec.Schema{"enum": []any{"a%zz"}}})
		Expect(sut.FindingsForCookie("theme=a%zz")).To(BeEmpty())
	})

	It("reports a required exploded object cookie none of whose properties is sent", func() {
		sut.forParam(spec.Param{Name: "prefs", In: "cookie", Required: true, Spread: true, Explode: true,
			Schema: spec.Schema{"type": "object", "properties": map[string]any{"size": map[string]any{}}}})
		Expect(sut.FindingsForCookie("session=abc")).To(Equal([]spec.Finding{{Part: "cookie", Place: "prefs", Rule: "required"}}))
	})
})

// A parameter arrives as text. When its schema allows text and a number,
// text written as a number is checked as a number first, and as the text
// it arrived as when that fails (Peter, 2026-12-06, PR 2 Q7).
var _ = Describe("Checking a parameter that may be text or a number with santhosh", func() {
	sut := paramCheckSUT{}

	DescribeTable("passes when either reading passes, and reports the number's findings when neither does",
		func(schema spec.Schema, text string, want []spec.Finding) {
			sut.forParam(spec.Param{Name: "n", In: "query", Schema: schema})
			Expect(sut.FindingsForQuery("n=" + text)).To(Equal(want))
		},
		Entry("text in a text enum", spec.Schema{"type": []any{"string", "integer"}, "enum": []any{"123"}}, "123", []spec.Finding(nil)),
		Entry("long text in a text enum", spec.Schema{"type": []any{"string", "integer"}, "enum": []any{strings.Repeat("1", 150)}}, strings.Repeat("1", 150), []spec.Finding(nil)),
		Entry("a number in a number enum", spec.Schema{"type": []any{"string", "integer"}, "enum": []any{123}}, "123", []spec.Finding(nil)),
		Entry("a number below the minimum, still fine as text", spec.Schema{"type": []any{"string", "integer"}, "minimum": 5}, "3", []spec.Finding(nil)),
		Entry("neither", spec.Schema{"type": []any{"string", "integer"}, "enum": []any{"abc"}}, "5",
			[]spec.Finding{{Part: "query", Place: "n", Rule: "enum", Expected: "abc"}}),
		Entry("a number only", spec.Schema{"type": "integer", "minimum": 5}, "3",
			[]spec.Finding{{Part: "query", Place: "n", Rule: "minimum", Expected: "5"}}),
		Entry("text in a text enum beside a $ref", spec.Schema{"$ref": "#/$defs/Id", "enum": []any{"123"}}, "123", []spec.Finding(nil)),
		Entry("a number above a maximum beside a $ref, still fine as text", spec.Schema{"$ref": "#/$defs/Id", "maximum": 5}, "10", []spec.Finding(nil)),
	)
})

// A parameter whose content is JSON, or a query string read as JSON,
// already holds numbers and text as JSON writes them: a JSON string stays
// text, even when it holds digits.
var _ = Describe("Checking a parameter written as JSON with santhosh", func() {
	sut := paramCheckSUT{}

	It("keeps a JSON string as text in a parameter whose content is JSON", func() {
		sut.forParam(spec.Param{Name: "n", In: "query", ContentReads: spec.ReadsJSON, Schema: spec.Schema{"type": "integer"}})
		Expect(sut.FindingsForQuery("n=%2210%22")).To(Equal([]spec.Finding{{Part: "query", Place: "n", Rule: "type", Expected: "integer"}}))
		Expect(sut.FindingsForQuery("n=10")).To(BeEmpty())
	})

	It("keeps a JSON string as text in a query string read as JSON", func() {
		sut.forParam(spec.Param{Name: "q", In: "query", WholeQuery: spec.ReadsJSON,
			Schema: spec.Schema{"type": "object", "properties": map[string]any{"n": map[string]any{"type": "integer"}}}})
		Expect(sut.FindingsForQuery("%7B%22n%22%3A%2210%22%7D")).To(Equal([]spec.Finding{{Part: "query", Place: "n", Rule: "type", Expected: "integer"}}))
	})
})

var _ = Describe("Checking a long number in a parameter with santhosh", func() {
	sut := paramCheckSUT{}

	It("lets a long run of digits through when no rule needs its value", func() {
		sut.forParam(spec.Param{Name: "n", In: "query", Schema: spec.Schema{"type": []any{"string", "integer"}}})
		Expect(sut.FindingsForQuery("n=" + strings.Repeat("1", 5000))).To(BeEmpty())
	})

	DescribeTable("takes text as a number only when it is written as one, and reads no number too long to read",
		func(text, want string) {
			sut.forParam(spec.Param{Name: "n", In: "query", Schema: spec.Schema{"type": "number", "minimum": 0}})
			Expect(sut.FindingsForQuery("n=" + text)).To(Equal([]spec.Finding{{Part: "query", Place: "n", Rule: want, Expected: map[string]string{"type": "number"}[want]}}))
		},
		Entry("digits, a fraction and an exponent", strings.Repeat("1", 4096)+".5e%2B3", "number_too_long"),
		Entry("a huge exponent", "1E-4097", "number_too_long"),
		Entry("a plus sign", "%2B"+strings.Repeat("1", 4097), "number_too_long"),
		Entry("letters", strings.Repeat("a", 101), "type"),
		Entry("a point with no digits after it", strings.Repeat("1", 101)+".", "type"),
		Entry("an exponent with no digits", strings.Repeat("1", 101)+"e", "type"),
		Entry("something after the number", strings.Repeat("1", 101)+"x", "type"),
		Entry("a hexadecimal number", "0x10", "type"),
		Entry("a plus and a minus sign", "%2B-5", "type"),
		Entry("an exponent with two signs", "1e%2B-1001", "type"),
		Entry("a point with no digits before it", ".5", "type"),
	)
})

// paramCheckSUT is the santhosh check of one parameter, against a call's
// query string and Cookie header.
type paramCheckSUT struct{ check spec.RequestCheck }

// forParam is a check of a request whose only parameter is p.
func (s *paramCheckSUT) forParam(p spec.Param) {
	e, err := santhosh.NewEngine(map[string]spec.Schema{"Id": {"type": []any{"string", "integer"}}})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.check, err = e.Request(spec.RequestSpec{Params: []spec.Param{p}})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// FindingsForQuery is what the check finds in a call with this query
// string and no cookies.
func (s *paramCheckSUT) FindingsForQuery(rawQuery string) []spec.Finding {
	return s.check.Params("/", rawQuery, http.Header{})
}

// FindingsForCookie is what the check finds in a call with this Cookie
// header and no query string.
func (s *paramCheckSUT) FindingsForCookie(cookie string) []spec.Finding {
	header := http.Header{}
	header.Set("Cookie", cookie)
	return s.check.Params("/", "", header)
}
