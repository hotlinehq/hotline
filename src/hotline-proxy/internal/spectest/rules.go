package spectest

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/spec"
)

// readOnce holds the cases of rule 3 of the schema rules (Peter,
// 2026-12-07): how a place of a call is read, as a list, an object, a file,
// a JSON part, or an XML shape or root name, is decided once, by one rule.
// With null left out: the schemas that always apply decide; else the
// choices decide when they all agree; else the value is read as it came,
// and the schema library alone says whether it passes.
func readOnce(newEngine spec.NewEngine) {
	Describe("Deciding once how a place is read", func() {
		var sut schemaReadingSUT
		BeforeEach(func() { sut = schemaReadingSUT{newEngine: newEngine} })

		DescribeTable("a parameter whose choices all say list or object, beside null, is split as one",
			func(where, name, schema, sent, want string) {
				sut.forParameter(where, name, schema, "")
				Expect(sut.ParameterFindings(where, name, sent)).To(Equal(want))
			},
			Entry("a query list or null", "query", "tag", "{ anyOf: [ { type: array, items: { type: string } }, { type: 'null' } ] }", "a,b", ""),
			Entry("a wrong item of a query list or null", "query", "ids", "{ anyOf: [ { type: array, items: { type: integer } }, { type: 'null' } ] }", "1,x", "query ids anyOf"),
			Entry("a cookie object or null", "cookie", "rgb", "{ anyOf: [ { type: object, properties: { R: { type: integer } } }, { type: 'null' } ] }", "R=1", ""),
			Entry("a header object or null", "header", "X-Rgb", "{ oneOf: [ { type: object, properties: { R: { type: integer } } }, { type: 'null' } ] }", "R=1", ""),
		)

		DescribeTable("a parameter whose choices disagree is read as it came",
			func(sent, want string) {
				sut.forParameter("query", "tag", "{ anyOf: [ { type: string, maxLength: 1 }, { type: array, items: { type: string, maxLength: 1 } } ] }", "")
				Expect(sut.ParameterFindings("query", "tag", sent)).To(Equal(want))
			},
			Entry("one value is text", "a", ""),
			Entry("text with a comma stays text", "a,b", "query tag anyOf"),
		)

		DescribeTable("an upload field whose choices disagree is read as it came",
			func(part spec.FormPart, want string) {
				sut.forBody("multipart/form-data", `
        type: object
        properties:
          strategy:
            anyOf:
              - { type: string, enum: [auto] }
              - { type: object, required: [type], properties: { type: { type: string } } }`, "")
				Expect(sut.FormFindings(part)).To(Equal(want))
			},
			Entry("the text form passes", spec.FormPart{Name: "strategy", Value: []byte("auto")}, ""),
			Entry("a part sent as JSON is read as JSON", spec.FormPart{Name: "strategy", ContentType: "application/json", Value: []byte(`{"type":"static"}`)}, ""),
			Entry("bracket names are an object", spec.FormPart{Name: "strategy[type]", Value: []byte("static")}, ""),
			Entry("other text fails both choices", spec.FormPart{Name: "strategy", Value: []byte("manual")}, "body $.strategy anyOf"),
		)

		DescribeTable("an upload part that is a file in one choice and text in another is read as it came",
			func(part spec.FormPart, file bool) {
				sut.forBody("multipart/form-data", `
        type: object
        properties:
          f: { oneOf: [ { type: string, format: binary }, { type: string, maxLength: 3 } ] }`, "")
				Expect(sut.IsFile(part)).To(Equal(file))
			},
			Entry("a part with a file name is a file", spec.FormPart{Name: "f", FileName: "a.pdf"}, true),
			Entry("a part with no file name is text", spec.FormPart{Name: "f"}, false),
		)

		DescribeTable("an XML body that is one of two shared schemas takes either root name",
			func(body, want string) {
				sut.forBody("application/xml", "{ oneOf: [ { $ref: '#/components/schemas/A' }, { $ref: '#/components/schemas/B' } ] }", `components:
  schemas:
    A: { type: object, required: [a], properties: { a: { type: string } } }
    B: { type: object, required: [b], properties: { b: { type: string } } }
`)
				Expect(sut.BodyFindings("application/xml", body)).To(Equal(want))
			},
			Entry("the first", "<A><a>x</a></A>", ""),
			Entry("the second", "<B><b>x</b></B>", ""),
			Entry("neither", "<C><c>x</c></C>", "body $ xml_root A, B"),
		)

		DescribeTable("an XML element that is text or an object is read as it came",
			func(body, want string) {
				sut.forBody("application/xml", `
        type: object
        xml: { name: r }
        properties:
          v: { oneOf: [ { type: string }, { type: object, required: [x], properties: { x: { type: string } } } ] }`, "")
				Expect(sut.BodyFindings("application/xml", body)).To(Equal(want))
			},
			Entry("as text", "<r><v>text</v></r>", ""),
			Entry("as an object", "<r><v><x>1</x></v></r>", ""),
		)
	})
}

// writtenTheSameWay holds the cases of rule 6 of the schema rules (Peter,
// 2026-12-07): lists and objects are written as OpenAPI's styles say, the
// same in the query, headers, cookies and form bodies.
func writtenTheSameWay(newEngine spec.NewEngine) {
	Describe("Reading lists and objects the same way in every part", func() {
		var sut schemaReadingSUT
		BeforeEach(func() { sut = schemaReadingSUT{newEngine: newEngine} })

		DescribeTable("a header list or object may have spaces after its commas, as HTTP allows",
			func(name, schema, sent, want string) {
				sut.forParameter("header", name, schema, "")
				Expect(sut.ParameterFindings("header", name, sent)).To(Equal(want))
			},
			Entry("a list", "X-Ids", "{ type: array, items: { type: integer } }", "1, 2", ""),
			Entry("a wrong item of a list", "X-Ids", "{ type: array, items: { type: integer } }", "1, x", "header X-Ids[1] type integer"),
			Entry("an object", "X-Rgb", "{ type: object, properties: { R: { type: integer }, G: { type: integer } }, additionalProperties: false }", "R=1, G=2", ""),
		)

		It("reads a header list sent twice as one list", func() {
			sut.forParameter("header", "X-Ids", "{ type: array, items: { type: integer } }", "")
			Expect(sut.HeaderFindings("X-Ids", "1", "2")).To(BeEmpty())
		})

		It("reads a response header list with spaces after its commas", func() {
			sut.forRoute("responses:\n  \"200\":\n    description: Fine\n    headers:\n      X-Ids: { schema: { type: array, items: { type: integer } } }\n", "")
			Expect(sut.ResponseHeaderFindings("X-Ids", "1, x")).To(Equal("header X-Ids[1] type integer"))
		})

		DescribeTable("a form body reads a list written with its name repeated",
			func(body, want string) {
				sut.forBody("application/x-www-form-urlencoded", "{ type: object, properties: { tag: { type: array, items: { type: string, maxLength: 1 } }, id: { type: string } } }", "")
				Expect(sut.BodyFindings("application/x-www-form-urlencoded", body)).To(Equal(want))
			},
			Entry("every value is an item", "tag=a&tag=b", ""),
			Entry("every value is checked", "tag=a&tag=bc", "body $.tag[1] maxLength 1"),
			Entry("one value is a list of one", "tag=a", ""),
			Entry("Stripe's brackets still work", "tag[]=a&tag[]=b", ""),
			Entry("a name that holds one value keeps its first", "id=1&id=2", ""),
		)

		It("reads a multipart list sent as one part per item", func() {
			sut.forBody("multipart/form-data", "{ type: object, properties: { tag: { type: array, items: { type: string, maxLength: 1 } } } }", "")
			Expect(sut.FormFindings(spec.FormPart{Name: "tag", Value: []byte("a")}, spec.FormPart{Name: "tag", Value: []byte("bc")})).To(Equal("body $.tag[1] maxLength 1"))
		})

		DescribeTable("a form object whose names are all numbers stays an object",
			func(body, want string) {
				sut.forBody("application/x-www-form-urlencoded", "{ type: object, properties: { m: { type: object, additionalProperties: { type: string } }, l: { type: array, items: { type: string } } } }", "")
				Expect(sut.BodyFindings("application/x-www-form-urlencoded", body)).To(Equal(want))
			},
			Entry("an object", "m[0]=a&m[1]=b", ""),
			Entry("a list beside it", "l[0]=a&l[1]=b", ""),
		)

		DescribeTable("a query object written as its properties is read as one object",
			func(query, want string) {
				sut.forRoute("parameters:\n  - { name: coords, in: query, schema: { type: object, required: [lat], properties: { lat: { type: number }, lng: { type: number } } } }\nresponses: {}\n", "")
				Expect(sut.QueryFindings(query)).To(Equal(want))
			},
			Entry("both properties", "lat=1&lng=2", ""),
			Entry("a wrong property", "lat=x&lng=2", "query coords.lat type number"),
			Entry("a missing property", "lng=2", "query coords.lat required"),
			Entry("another name is still unknown", "lat=1&zoom=3", "query zoom not_in_spec"),
		)

		It("reads every name the other parameters leave into a free-form query object", func() {
			sut.forRoute("parameters:\n  - { name: limit, in: query, schema: { type: integer } }\n  - { name: filters, in: query, schema: { type: object, additionalProperties: { type: string, maxLength: 2 } } }\nresponses: {}\n", "")
			Expect(sut.QueryFindings("limit=5&color=re&size=xxl")).To(Equal("query filters.size maxLength 2"))
		})
	})
}

