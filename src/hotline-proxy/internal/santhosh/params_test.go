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
	e, err := santhosh.NewEngine(nil)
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
