package santhosh_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy-spec/internal/spectest"
	"hotline-proxy-spec/santhosh"
	"hotline-proxy-spec/spec"
)

func TestSanthosh(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Santhosh Suite")
}

var _ = spectest.Checks("santhosh", santhosh.NewEngine)

var _ = Describe("Loading a spec with santhosh", func() {
	sut := memorySUT{}

	// The SSM spec is the largest vendor spec, with 152 calls and 1,189
	// shared shapes, so it shows how loading grows with a spec's size. It
	// took about 950 MB of short-lived memory before the checks of a
	// shared shape were reused for every $ref to it (Peter, 2026-11-01).
	It("loads the SSM spec without building a new check for every $ref", func() {
		sut.forSpecFile("aws/ssm/2014-11-06.openapi.yaml")
		Expect(sut.MegabytesToLoad()).To(BeNumerically("<", 400))
	})

	// How a form or an XML body is read was once worked out again for every
	// call that names the schema: 139 MB for JSON here, 226 MB for XML.
	DescribeTable("looks once through a schema that many calls share",
		func(mediaType string) {
			sut.forSpecSharingOneSchema(300, 1000, mediaType)
			Expect(sut.MegabytesToLoad()).To(BeNumerically("<", 60))
		},
		Entry("for JSON", "application/json"),
		Entry("for XML", "application/xml"),
	)
})

var _ = Describe("Checking a JSON body with santhosh", func() {
	sut := memorySUT{}

	// The body was once copied whole into a json.Decoder's buffer before
	// it was read, which took more memory than the decoded value itself:
	// over 8 times the body then, about 5 now.
	It("reads the body without copying it first", func() {
		sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/json:\n      schema: { type: object }\nresponses: {}\n"))
		sut.forCall(sut.ParameterListRequest(2000))
		Expect(sut.Check().Request).To(BeEmpty())
		if raceEnabled {
			// The race detector makes every allocation larger, so the
			// limit only means something without it.
			return
		}
		Expect(sut.TimesTheBody()).To(BeNumerically("<", 6.5), "memory used, as times the body's size")
	})
})

var _ = Describe("Checking an XML body with santhosh", func() {
	sut := memorySUT{}

	// An S3 listing of 50 files, as the load test sends it. Each element is
	// a few bytes of text, but it was read into a tree of its own before
	// the data santhosh checks was built from it, with a list of the
	// schema's names made again for every object, and Go's XML reader
	// looked up the namespace of every name: about 21 times the body then,
	// about 10 now (Peter, 2026-11-06).
	It("reads the body raw, without a tree of its own in between", func() {
		sut.forSpecFile("aws/s3/2006-03-01.openapi.yaml")
		sut.forCall(sut.BucketListing(50))
		Expect(sut.Check().Response).To(BeEmpty())
		got := sut.Check()
		Expect(got.Request).To(BeEmpty())
		Expect(got.Response).To(BeEmpty())
		if raceEnabled {
			// The race detector makes every allocation larger, so the
			// limit only means something without it.
			return
		}
		Expect(sut.TimesTheBody()).To(BeNumerically("<", 12), "memory used, as times the body's size")
	})
})

var _ = Describe("Checking text written as a number in a form body, with santhosh", func() {
	sut := memorySUT{}

	// Found by the proxy review, 2026-12-06.
	DescribeTable("puts back to text only the pieces at the places found wrong",
		func(properties, body, want string) {
			sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/x-www-form-urlencoded:\n      schema:\n        type: object\n        properties: "+properties+"\nresponses: {}\n") +
				"components:\n  schemas:\n    Tree: { type: object, properties: { leaf: { maxLength: 2 }, kids: { type: array, items: { $ref: '#/components/schemas/Tree' } } } }\n")
			sut.forCall(sut.FormRequest(body))
			Expect(spectest.Written(sut.Check().Request)).To(Equal(want))
		},
		Entry("a name holding a zero byte is not a nested place",
			`{ a: { type: object, properties: { b: { type: string, pattern: "^\\+" } } } }`, "a%00b=%2B5&a[b]=7", "body $.a.b pattern ^\\+"),
		Entry("a mistake inside JSON in a string is not a piece of text outside it",
			`{ a: { type: [integer, string], maxLength: 1 }, doc: { type: string, contentMediaType: application/json, contentSchema: { properties: { a: { minimum: 5 } } } } }`,
			"a=12&doc=%7B%22a%22%3A1%7D", "body $.doc.a minimum 5"),
		Entry("a property named by a pattern, with no type, stays text",
			`{ m: { type: object, patternProperties: { "^k": { maxLength: 2 } } } }`, "m[key]=123", "body $.m.key maxLength 2"),
		Entry("an extra property, with no type, stays text",
			`{ m: { type: object, additionalProperties: { maxLength: 2 } } }`, "m[x]=123", "body $.m.x maxLength 2"),
		Entry("a first item, with no type, stays text",
			`{ t: { type: array, prefixItems: [ { maxLength: 2 } ] } }`, "t[]=123", "body $.t[0] maxLength 2"),
		Entry("a number where only number rules apply stays a number",
			`{ n: { maximum: 100 } }`, "n=500", "body $.n maximum 100"),
		Entry("a property under dependentSchemas, with no type, stays text",
			`{ trigger: { type: string } }
        dependentSchemas: { trigger: { properties: { code: { maxLength: 2 } } } }`, "trigger=x&code=123", "body $.code maxLength 2"),
		Entry("a schema that names itself",
			`{ tree: { $ref: '#/components/schemas/Tree' } }`, "tree[leaf]=123&tree[kids][0][leaf]=456", "body $.tree.kids[0].leaf maxLength 2; body $.tree.leaf maxLength 2"),
		Entry("true where text is wanted stays text, with its own mistake",
			`{ flag: { type: string, minLength: 5 } }`, "flag=true", "body $.flag minLength 5"),
		Entry("items compared as a whole keep their text",
			`{ tags: { type: array, uniqueItems: true } }`, "tags[]=1&tags[]=01", ""),
	)
})

var _ = Describe("Checking a body made to cost the check a lot, with santhosh", func() {
	sut := memorySUT{}

	BeforeEach(func() {
		if raceEnabled {
			// The race detector makes every allocation larger, so the
			// limits only mean something without it.
			Skip("memory limits need a run without the race detector")
		}
	})

	// A million wrong items once built a million errors: 675 MiB for a 2
	// MiB body, over 300 times its size. The check now stops near 1,000
	// (Peter, 2026-12-05, PR 2 Q1). Reading a million numbers alone takes
	// about 50 times the body.
	It("stops collecting mistakes near 1,000, and says the total was cut", func() {
		sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/json:\n      schema: { type: array, items: { type: string } }\nresponses: {}\n"))
		sut.forCall(sut.JSONRequest("[" + strings.TrimSuffix(strings.Repeat("1,", 1_000_000), ",") + "]"))
		found := sut.Check().Request
		Expect(len(found)).To(BeNumerically("~", 1001, 10))
		Expect(found[len(found)-1]).To(Equal(spec.Finding{Part: "body", Place: "$", Rule: "errors_cut"}))
		Expect(sut.TimesTheBody()).To(BeNumerically("<", 80), "memory used, as times the body's size")
	})

	// Stopping near 1,000 never changes the verdict: a branch of a choice
	// with more mistakes than that still lets a later branch pass, and a
	// not around the choice still fails.
	DescribeTable("keeps a valid choice valid, however many mistakes its other branch has",
		func(schema, want string) {
			sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/json:\n      schema: " + schema + "\nresponses: {}\n"))
			sut.forCall(sut.JSONRequest("[" + strings.TrimSuffix(strings.Repeat("1,", 5_000), ",") + "]"))
			Expect(spectest.Written(sut.Check().Request)).To(Equal(want))
		},
		Entry("anyOf", "{ anyOf: [ { items: { type: string } }, { items: { type: integer } } ] }", ""),
		Entry("oneOf", "{ oneOf: [ { items: { type: string } }, { items: { type: integer } } ] }", ""),
		Entry("not around anyOf", "{ not: { anyOf: [ { items: { type: string } }, { items: { type: integer } } ] } }", "body $ not"),
	)

	// A value that may be text or a number is checked both ways when the
	// number fails (PR 2 Q7). Values that fail both ways share the limit
	// of the mistakes: past it, such a value is kept as a number,
	// unchecked. A value whose text passes is always kept as text.
	It("stops checking values that fail both ways near 1,000", func() {
		sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/x-www-form-urlencoded:\n      schema:\n        type: object\n        properties:\n          x: { type: array, items: { type: [string, integer], enum: [abc] } }\nresponses: {}\n"))
		sut.forCall(sut.FormRequest(strings.TrimSuffix(strings.Repeat("x%5B%5D=5&", 9_000), "&")))
		found := sut.Check().Request
		Expect(found[len(found)-1]).To(Equal(spec.Finding{Part: "body", Place: "$", Rule: "errors_cut"}))
		Expect(sut.TimesTheBody()).To(BeNumerically("<", 70), "memory used, as times the body's size")
	})

	// Each piece of text written as a number once kept its whole place as
	// one string: thousands of pieces deep inside long element names cost
	// hundreds of megabytes for a body of 160 KB (proxy review, 2026-12-06).
	DescribeTable("keeps pieces deep inside long names at the cost of the body",
		func(piece, schema string) {
			sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/xml:\n      schema: " + schema + "\nresponses: {}\n"))
			sut.forCall(sut.XMLRequest(sut.DeepLongNames(60, 1_000, strings.Repeat("<x>"+piece+"</x>", 5_000))))
			sut.Check()
			Expect(sut.TimesTheBody()).To(BeNumerically("<", 60), "memory used, as times the body's size")
		},
		Entry("valid, written with a plus sign", "+1", "{ type: object, xml: { name: a } }"),
		Entry("with a mistake", "1", "{ type: object, required: [missing], xml: { name: a } }"),
	)

	It("still takes the text of every value that passes as text, past 1,000", func() {
		sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/x-www-form-urlencoded:\n      schema:\n        type: object\n        properties:\n          x: { type: array, items: { type: [string, integer], enum: [\"123\"] } }\nresponses: {}\n"))
		sut.forCall(sut.FormRequest(strings.TrimSuffix(strings.Repeat("x%5B%5D=123&", 9_000), "&")))
		Expect(sut.Check().Request).To(BeEmpty())
		// Each value costs two small checks, about 900 bytes: a lot next to
		// its 12 bytes of form, but it grows with the values, not faster.
		Expect(sut.TimesTheBody()).To(BeNumerically("<", 130), "memory used, as times the body's size")
	})

	// A number of 2 million digits once took 7 to 15 seconds to read
	// (Peter, 2026-12-05, PR 2 Q2).
	It("does not read a number longer than 4,096 characters", func() {
		sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/json:\n      schema: { type: integer, maximum: 10 }\nresponses: {}\n"))
		sut.forCall(sut.JSONRequest(strings.Repeat("1", 2_000_000)))
		Expect(spectest.Written(sut.Check().Request)).To(Equal("body $ number_too_long"))
		Expect(sut.TimesTheBody()).To(BeNumerically("<", 3), "memory used, as times the body's size")
	})

	DescribeTable("tells whether a whole number fits int64 from its text, however it is written",
		func(number, want string) {
			sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/json:\n      schema: { type: integer, format: int64 }\nresponses: {}\n"))
			sut.forCall(sut.JSONRequest(number))
			Expect(spectest.Written(sut.Check().Request)).To(Equal(want))
		},
		Entry("the largest", "9223372036854775807", ""),
		Entry("one more", "9223372036854775808", "body $ format int64"),
		Entry("the smallest", "-9223372036854775808", ""),
		Entry("one less", "-9223372036854775809", "body $ format int64"),
		// The library reads no number longer than 4,096 characters, and int64
		// reads with it, so such a number does not fit (Peter, 2026-12-06, Q3).
		Entry("many zeros after the point", "-922337203685477580.8"+strings.Repeat("0", 5000)+"e1", "body $ format int64"),
		Entry("an exponent that fits", "1e18", ""),
		Entry("an exponent too big", "1e19", "body $ format int64"),
		Entry("a huge exponent", "1e4000", "body $ format int64"),
		Entry("a point and zeros", "9223372036854775808.0", "body $ format int64"),
		Entry("a negative exponent", "10000000000000000000000000e-5", "body $ format int64"),
		Entry("a negative exponent that fits", "92233720368547758070e-1", ""),
		Entry("a fraction with an exponent", "-922337203685477580.8e1", ""),
		Entry("zero with a big exponent", "0e100", ""),
		Entry("minus zero with a big exponent", "-0.0e100", ""),
		Entry("an exponent past what an int holds", "1e99999999999999999999", "body $ format int64"),
		Entry("a negative exponent past what an int holds", "1e-99999999999999999999", "body $ type integer"),
	)

	DescribeTable("checks int64 on text and leaves other values to their own rules",
		func(schema, body, want string) {
			sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/json:\n      schema: " + schema + "\nresponses: {}\n"))
			sut.forCall(sut.JSONRequest(body))
			Expect(spectest.Written(sut.Check().Request)).To(Equal(want))
		},
		Entry("text too big", "{ type: string, format: int64 }", `"9223372036854775808"`, "body $ format int64"),
		Entry("text that is no number", "{ type: string, format: int64 }", `"abc"`, ""),
		Entry("text with a negative exponent past the library's limit", "{ type: string, format: int64 }", `"1e-99999999999999999999"`, "body $ format int64"),
		Entry("text with leading zeros", "{ type: string, format: int64 }", `"-0009223372036854775809"`, "body $ format int64"),
		Entry("an object", "{ format: int64 }", `{"a":[1]}`, ""),
	)

	It("tells a whole number too big for int64 by its length, without reading it", func() {
		sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/json:\n      schema: { type: integer, format: int64 }\nresponses: {}\n"))
		sut.forCall(sut.JSONRequest(strings.Repeat("1", 2_000_000)))
		Expect(spectest.Written(sut.Check().Request)).To(Equal("body $ format int64"))
		Expect(sut.TimesTheBody()).To(BeNumerically("<", 3), "memory used, as times the body's size")
	})

	// The JSON text inside a string was read again for every mistake
	// inside it: a thousand mistakes read the text a thousand times, some
	// 50,000 times the body. It is now read twice: once to check it, and
	// once to write the places of its mistakes.
	It("reads JSON text inside a string once, however many mistakes it holds", func() {
		sut.forSpec(spectest.Route("requestBody:\n  content:\n    application/json:\n      schema:\n        type: object\n        properties:\n          message:\n            type: string\n            contentMediaType: application/json\n            contentSchema: { type: array, items: { type: string } }\nresponses: {}\n"))
		inner := "[" + strings.TrimSuffix(strings.Repeat("1,", 200_000), ",") + "]"
		sut.forCall(sut.JSONRequest(`{"message":"` + inner + `"}`))
		found := sut.Check().Request
		Expect(found[0].Place).To(Equal("$.message[0]"))
		Expect(sut.TimesTheBody()).To(BeNumerically("<", 150), "memory used, as times the body's size")
	})
})

var _ = Describe("Checking a multipart body with santhosh", func() {
	// The body is checked as one object, a property for each name that
	// came (Peter, 2026-12-06, Q6).
	sut := formBodySUT{}

	It("lets through a property the schema does not name", func() {
		sut.forBodySchema(spec.Schema{"type": "object"})
		Expect(sut.FindingsFor(sut.JSONPart("session", `{"type":"voice"}`), sut.TextPart("model", "whisper-1"))).To(BeEmpty())
	})

	It("lets through any names when the content has no schema", func() {
		sut.forBodySchema(nil)
		Expect(sut.FindingsFor(sut.File("model"))).To(BeEmpty())
	})

	It("finds nothing wrong with many valid part names", func() {
		sut.forBodySchema(spec.Schema{"type": "object", "additionalProperties": map[string]any{"type": "string"}})
		var files []spec.FormProperty
		for i := range 1000 {
			files = append(files, sut.File(fmt.Sprintf("p%d", i)))
		}
		Expect(sut.FindingsFor(files...)).To(BeEmpty())
	})

	It("reports text parts nested too deep to read", func() {
		sut.forBodySchema(spec.Schema{"type": "object"})
		findings := sut.FindingsFor(sut.TextPartNamed("filter", "filter"+strings.Repeat("[a]", 64), "x"))
		Expect(spectest.Written(findings)).To(Equal("body $.filter form"))
	})

	It("checks a rule across two parts", func() {
		sut.forBodySchema(spec.Schema{"type": "object", "dependentRequired": map[string]any{"prompt": []any{"model"}}})
		Expect(spectest.Written(sut.FindingsFor(sut.TextPart("prompt", "hi")))).To(Equal("body $.model dependentRequired"))
	})

	It("checks a body whose schema is a choice", func() {
		sut.forBodySchema(spec.Schema{"oneOf": []any{
			map[string]any{"type": "object", "required": []any{"model"}, "properties": map[string]any{"temperature": map[string]any{"type": "number"}}},
			map[string]any{"type": "object", "required": []any{"voice"}},
		}})
		Expect(sut.FindingsFor(sut.TextPart("model", "m"), sut.TextPart("temperature", "0.2"))).To(BeEmpty())
		Expect(spectest.Written(sut.FindingsFor(sut.TextPart("model", "m"), sut.TextPart("temperature", "warm")))).To(Equal("body $ oneOf"))
		Expect(spectest.Written(sut.FindingsFor(sut.File("doc"), sut.TextPart("model", "m"), sut.TextPart("temperature", "warm")))).To(Equal("body $ oneOf"))
	})

	It("never reports the value of a file, but still sees its name", func() {
		sut.forBodySchema(spec.Schema{"type": "object", "required": []any{"file"}, "additionalProperties": false,
			"properties": map[string]any{"file": map[string]any{"type": "integer"}}})
		Expect(sut.FindingsFor(sut.File("file"))).To(BeEmpty())
		Expect(spectest.Written(sut.FindingsFor(sut.File("other")))).To(Equal("body $.file required; body $.other additionalProperties"))
	})

	It("reports a part whose name starts with a file's name and a dot", func() {
		sut.forBodySchema(spec.Schema{"type": "object", "properties": map[string]any{
			"file.purpose": map[string]any{"enum": []any{"vision"}},
		}})
		Expect(spectest.Written(sut.FindingsFor(sut.File("file"), sut.TextPart("file.purpose", "other")))).To(Equal("body $.file.purpose enum vision"))
	})

	It("puts a number back next to a JSON part, so its own mistake is reported", func() {
		sut.forBodySchema(spec.Schema{"type": "object", "properties": map[string]any{
			"n":       map[string]any{"type": "integer", "maximum": 3},
			"session": map[string]any{"type": "object"},
		}})
		Expect(spectest.Written(sut.FindingsFor(sut.TextPart("n", "5"), sut.JSONPart("session", `{"a":"1"}`)))).To(Equal("body $.n maximum 3"))
	})

	It("keeps the findings of a property whose place reads like a part not checked", func() {
		sut.forBodySchema(spec.Schema{"type": "object", "properties": map[string]any{
			"x": map[string]any{"type": "object", "properties": map[string]any{
				"y": map[string]any{"type": "object", "properties": map[string]any{"z": map[string]any{"type": "integer", "minimum": 0}}},
			}},
		}})
		Expect(spectest.Written(sut.FindingsFor(sut.TextPartNamed("x", "x[y][z]", "-5"), sut.File("x.y")))).To(Equal("body $.x.y.z minimum 0"))
	})

	// A file holds empty text as a stand-in, which a branch about the file
	// can fail on its own; such a choice is left out (Peter, 2026-12-06).
	DescribeTable("leaves out a choice that fails only on a file",
		func(choice string, file, want string) {
			sut.forBodySchema(spec.Schema{"type": "object", "properties": map[string]any{"model": map[string]any{"type": "string"}},
				choice: []any{
					map[string]any{"required": []any{"image"}, "properties": map[string]any{"image": map[string]any{"type": "array"}}},
					map[string]any{"required": []any{"url"}},
				}})
			Expect(spectest.Written(sut.FindingsFor(sut.File(file), sut.TextPart("model", "m")))).To(Equal(want))
		},
		Entry("oneOf", "oneOf", "image", ""),
		Entry("anyOf", "anyOf", "image", ""),
		Entry("oneOf with no branch met", "oneOf", "other", "body $ oneOf"),
	)

	It("still reports a not next to a file", func() {
		sut.forBodySchema(spec.Schema{"type": "object", "not": map[string]any{"required": []any{"x"}}})
		Expect(spectest.Written(sut.FindingsFor(sut.File("doc"), sut.TextPart("x", "1")))).To(Equal("body $ not"))
	})

	It("keeps text in a JSON part as text", func() {
		sut.forBodySchema(spec.Schema{"type": "object", "properties": map[string]any{
			"session": map[string]any{"type": "object", "properties": map[string]any{"n": map[string]any{"type": "integer"}}},
		}})
		Expect(spectest.Written(sut.FindingsFor(sut.JSONPart("session", `{"n":"5"}`)))).To(Equal("body $.session.n type integer"))
	})
})

// memorySUT is one spec loaded by santhosh, one call to check against it,
// and the memory the last load or check took.
type memorySUT struct {
	spec      *spec.Spec
	call      spec.Exchange
	bodySize  int
	allocated uint64
}

// forSpecFile loads a vendor spec from the repository's specs folder,
// counting the memory loading takes.
func (s *memorySUT) forSpecFile(path string) {
	specs, err := os.OpenRoot("../../../specs")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(specs.Close)
	data, err := specs.ReadFile(path)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.allocated = allocatedBy(func() { s.spec, err = spec.Parse(filepath.Base(path), data, santhosh.NewEngine) })
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// forSpec loads a spec written in the test.
func (s *memorySUT) forSpec(yaml string) {
	var err error
	s.spec, err = spec.Parse("test.yaml", []byte(yaml), santhosh.NewEngine)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// forSpecSharingOneSchema loads a spec whose calls all send the same object.
func (s *memorySUT) forSpecSharingOneSchema(calls, properties int, mediaType string) {
	var b strings.Builder
	b.WriteString("openapi: 3.2.0\ninfo: { title: test, version: '1' }\ncomponents:\n  schemas:\n    big:\n      type: object\n      properties:\n")
	for i := range properties {
		fmt.Fprintf(&b, "        p%d: { type: string }\n", i)
	}
	b.WriteString("paths:\n")
	for i := range calls {
		fmt.Fprintf(&b, "  /a%d: { post: { requestBody: { content: { %s: { schema: { $ref: '#/components/schemas/big' } } } }, responses: {} } }\n", i, mediaType)
	}
	var err error
	s.allocated = allocatedBy(func() { s.spec, err = spec.Parse("test.yaml", []byte(b.String()), santhosh.NewEngine) })
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// forCall is the call Check checks.
func (s *memorySUT) forCall(call spec.Exchange) {
	s.call = call
	s.bodySize = len(call.Body.Data) + len(call.ResponseBody.Data)
}

// ParameterListRequest is a call that sends n SSM parameters as JSON.
func (*memorySUT) ParameterListRequest(n int) spec.Exchange {
	var b strings.Builder
	b.WriteString(`{"Parameters":[`)
	for i := range n {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"Name":"/app/settings/param-%05d","Type":"String","Value":"a value of some length, %d","Version":%d}`, i, i, i)
	}
	b.WriteString(`]}`)
	header, data := spectest.JSONBody(b.String())
	return spec.Exchange{Method: "GET", EscapedPath: "/a", Header: header, Body: data}
}

// JSONRequest is a call that sends body as JSON.
func (*memorySUT) JSONRequest(body string) spec.Exchange {
	header, data := spectest.JSONBody(body)
	return spec.Exchange{Method: "GET", EscapedPath: "/a", Header: header, Body: data}
}

// FormRequest is a call with this form body.
func (*memorySUT) FormRequest(body string) spec.Exchange {
	header := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	return spec.Exchange{Method: "GET", EscapedPath: "/a", Header: header, Body: spec.Body{Data: []byte(body)}}
}

// XMLRequest is a call that sends body as XML.
func (*memorySUT) XMLRequest(body string) spec.Exchange {
	header := http.Header{"Content-Type": {"application/xml"}}
	return spec.Exchange{Method: "GET", EscapedPath: "/a", Header: header, Body: spec.Body{Data: []byte(body)}}
}

// DeepLongNames is an XML element a holding inside depth elements, each
// with a name nameLength letters long.
func (*memorySUT) DeepLongNames(depth, nameLength int, inside string) string {
	var open, closing strings.Builder
	for i := range depth {
		name := strings.Repeat(string(rune('a'+i%26)), nameLength)
		open.WriteString("<" + name + ">")
		closing.WriteString("</" + strings.Repeat(string(rune('a'+(depth-1-i)%26)), nameLength) + ">")
	}
	return "<a>" + open.String() + inside + closing.String() + "</a>"
}

// BucketListing is an S3 listing of n files, as S3 answers it.
func (*memorySUT) BucketListing(n int) spec.Exchange {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">` +
		`<Name>shop-invoices</Name><Prefix></Prefix><KeyCount>50</KeyCount><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated>`)
	for i := range n {
		fmt.Fprintf(&b, `<Contents><Key>invoice-%04d.pdf</Key><LastModified>2026-11-02T10:00:00.000Z</LastModified>`+
			`<Size>%d</Size><StorageClass>STANDARD</StorageClass></Contents>`, i, 1000+i)
	}
	b.WriteString(`</ListBucketResult>`)
	return spec.Exchange{Method: "GET", EscapedPath: "/", RawQuery: "list-type=2",
		Header: http.Header{"Authorization": {"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20261102/eu-west-1/s3/aws4_request, SignedHeaders=host;x-amz-date, Signature=00"}},
		Status: 200, ResponseHeader: http.Header{"Content-Type": {"application/xml"}}, ResponseBody: spec.Body{Data: []byte(b.String())}}
}

// Check checks the call, counting the memory the check takes.
func (s *memorySUT) Check() spec.Checked {
	var got spec.Checked
	s.allocated = allocatedBy(func() { got = s.spec.Check(s.call) })
	return got
}

// MegabytesToLoad is the memory, in whole megabytes, that loading the spec
// took in total, short-lived memory included.
func (s *memorySUT) MegabytesToLoad() uint64 { return s.allocated / (1 << 20) }

// TimesTheBody is the memory the last check took in total, as times the
// size of the call's body.
func (s *memorySUT) TimesTheBody() float64 { return float64(s.allocated) / float64(s.bodySize) }

// allocatedBy is the bytes the process allocated while f ran, freed or
// not.
func allocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// formBodySUT is the santhosh check of a request whose multipart body has
// one content with a schema.
type formBodySUT struct{ check spec.RequestCheck }

// forBodySchema is a check of a request whose body content has schema.
func (s *formBodySUT) forBodySchema(schema spec.Schema) {
	engine, err := santhosh.NewEngine(nil)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.check, err = engine.Request(spec.RequestSpec{Body: []spec.Content{{Schema: schema}}})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// FindingsFor is what the check finds in a body of these properties.
func (s *formBodySUT) FindingsFor(properties ...spec.FormProperty) []spec.Finding {
	findings, _, _ := s.check.FormBody(0, properties)
	return findings
}

// TextPart is a property sent as one text part of its own name.
func (s *formBodySUT) TextPart(property, value string) spec.FormProperty {
	return s.TextPartNamed(property, property, value)
}

// TextPartNamed is a property sent as one text part named name.
func (s *formBodySUT) TextPartNamed(property, name, value string) spec.FormProperty {
	return spec.FormProperty{Name: property, Text: []spec.FormPart{{Name: name, Value: []byte(value)}}}
}

// JSONPart is a property sent as JSON.
func (s *formBodySUT) JSONPart(property, value string) spec.FormProperty {
	return spec.FormProperty{Name: property, JSON: []byte(value)}
}

// File is a property sent as a file, which is never checked.
func (s *formBodySUT) File(property string) spec.FormProperty {
	return spec.FormProperty{Name: property, Unchecked: spec.UncheckedFile}
}
