package spectest

import (
	"strings"
	"time"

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
			Entry("a file part is not checked as text", spec.FormPart{Name: "strategy", FileName: "s.txt", Value: []byte("manual")}, ""),
		)

		DescribeTable("a choice of fixed values says text, as a type would",
			func(sent, want string) {
				sut.forParameter("query", "strategy", "{ anyOf: [ { type: array, items: { type: integer } }, { enum: [auto] } ] }", "")
				Expect(sut.QueryFindings(sent)).To(Equal(want))
			},
			Entry("the fixed value passes", "strategy=auto", ""),
			Entry("a list passes", "strategy=1&strategy=2", ""),
			Entry("a fixed value of each kind", "strategy=x", "query strategy anyOf"),
		)

		It("reads a choice of a fixed value of each kind as it came", func() {
			sut.forParameter("query", "v", "{ anyOf: [ { const: 1 }, { const: true }, { const: null }, { enum: [ { a: 1 } ] }, { enum: [ [ 1 ] ] } ] }", "")
			Expect(sut.QueryFindings("v=x")).To(Equal("query v anyOf"))
		})

		It("reads a query name sent twice as a list where the choices disagree", func() {
			sut.forParameter("query", "tag", "{ anyOf: [ { type: string, maxLength: 1 }, { type: array, items: { type: integer } } ] }", "")
			Expect(sut.QueryFindings("tag=1&tag=2")).To(BeEmpty())
		})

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
			Entry("every value is an item, however many", "tag=a&tag=b&tag=cd", "body $.tag[2] maxLength 1"),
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

		It("leaves a free-form query object the names inside a deepObject and another object's properties", func() {
			sut.forRoute("parameters:\n  - { name: point, in: query, schema: { type: object, properties: { lat: { type: number } } } }\n  - { name: filter, in: query, style: deepObject, schema: { type: object } }\n  - { name: extra, in: query, schema: { type: object, additionalProperties: { type: integer } } }\nresponses: {}\n", "")
			Expect(sut.QueryFindings("lat=1.5&filter[status]=open&n=3")).To(BeEmpty())
		})

		It("keeps the first value of a deepObject name sent twice where the schema says text", func() {
			sut.forRoute("parameters:\n  - { name: filter, in: query, style: deepObject, schema: { type: object, properties: { status: { type: string } } } }\nresponses: {}\n", "")
			Expect(sut.QueryFindings("filter[status]=a&filter[status]=b")).To(BeEmpty())
		})

		It("keeps the spaces of a text header with commas in it", func() {
			sut.forParameter("header", "X-Note", "{ type: string, pattern: '^a, b$' }", "")
			Expect(sut.HeaderFindings("X-Note", "a, b")).To(BeEmpty())
		})

		It("reads every name the other parameters leave into a free-form query object", func() {
			sut.forRoute("parameters:\n  - { name: limit, in: query, schema: { type: integer } }\n  - { name: filters, in: query, schema: { type: object, additionalProperties: { type: string, maxLength: 2 } } }\nresponses: {}\n", "")
			Expect(sut.QueryFindings("limit=5&color=re&size=xxl")).To(Equal("query filters.size maxLength 2"))
		})
	})
}

// marksUsedOrRefused holds the cases of rules 4 and 5 of the schema rules
// (Peter, 2026-12-07): a mark inside a choice counts only when the call
// matched that choice and is judged by that choice's own schema; a match
// mark sits outside choices; and a mark Hotline cannot use refuses the
// spec, always.
func marksUsedOrRefused(newEngine spec.NewEngine) {
	Describe("Using every mark, or refusing the spec", func() {
		var sut schemaReadingSUT
		BeforeEach(func() { sut = schemaReadingSUT{newEngine: newEngine} })

		It("judges a record mark in a choice by that choice's own schema", func() {
			sut.forJSONBody(`
        oneOf:
          - { type: object, required: [kind], properties: { kind: { const: a }, n: { type: string, x-hotline-record: shop.n } } }
          - { type: object, required: [kind], properties: { kind: { const: b }, n: { type: object } } }`, "")
			Expect(sut.CopiedFromJSON(`{"kind":"a","n":"hello"}`)).To(ConsistOf(spec.Field{Name: "shop.n", Value: "hello"}))
			Expect(sut.CopiedFromJSON(`{"kind":"b","n":{}}`)).To(BeEmpty())
		})

		DescribeTable("refuses a spec with a mark it cannot use, and names the mark",
			func(mediaType, schema, mark string) {
				Expect(sut.BodyProblem(mediaType, schema, "")).To(MatchError(ContainSubstring(mark)))
			},
			Entry("a record mark inside a list", "application/json", "{ type: array, items: { type: object, properties: { id: { type: string, x-hotline-record: shop.id } } } }", "x-hotline-record"),
			Entry("a record mark on the body itself", "application/json", "{ type: string, x-hotline-record: shop.body }", "x-hotline-record"),
			Entry("a mark under additionalProperties", "application/json", "{ type: object, additionalProperties: { type: string, x-hotline-record: shop.x } }", "x-hotline-record"),
			Entry("a mark under patternProperties", "application/json", "{ type: object, patternProperties: { '^a': { type: string, x-hotline-record: shop.x } } }", "x-hotline-record"),
			Entry("a mark under prefixItems", "application/json", "{ type: array, prefixItems: [ { type: string, x-hotline-record: shop.x } ] }", "x-hotline-record"),
			Entry("a mark under not", "application/json", "{ type: object, properties: { a: { not: { type: string, x-hotline-record: shop.x } } } }", "x-hotline-record"),
			Entry("a mark under if", "application/json", "{ type: object, properties: { a: { if: { type: string, x-hotline-record: shop.x } } } }", "x-hotline-record"),
			Entry("a mark in JSON inside a string", "application/json", "{ type: object, properties: { job: { type: string, contentMediaType: application/json, contentSchema: { type: object, properties: { id: { type: string, x-hotline-record: shop.id } } } } } }", "x-hotline-record"),
			Entry("a redact mark on a JSON field", "application/json", "{ type: object, properties: { name: { type: string, x-hotline-redact: false } } }", "x-hotline-redact"),
			Entry("a match mark in a body that is not a WebSocket message", "application/json", "{ type: object, properties: { type: { const: a, x-hotline-match: true } } }", "x-hotline-match"),
			Entry("a mark Hotline does not know", "application/json", "{ type: object, properties: { id: { type: string, x-hotline-recrod: shop.id } } }", "x-hotline-recrod"),
		)

		DescribeTable("finds a discriminator's branch wrapped in allOf, as one named by $ref",
			func(mapping, body, want string) {
				sut.forJSONBody("{ oneOf: [ { allOf: [ { $ref: '#/components/schemas/Cat' } ] }, { allOf: [ { $ref: '#/components/schemas/Dog' } ] } ], discriminator: { propertyName: kind"+mapping+" } }", `components:
  schemas:
    Cat: { type: object, required: [kind, meow], properties: { kind: { type: string }, meow: { type: string } } }
    Dog: { type: object, required: [kind, bark], properties: { kind: { type: string }, bark: { type: string } } }
`)
				Expect(sut.BodyFindings("application/json", body)).To(Equal(want))
			},
			Entry("with a mapping", ", mapping: { cat: Cat, dog: Dog }", `{"kind":"cat","meow":5}`, "body $.meow type string"),
			Entry("by the branch's own name", "", `{"kind":"Dog"}`, "body $.bark required"),
		)

		Describe("a discriminator's branch named through the shared schemas it is", func() {
			shared := `components:
  schemas:
    Pet: { type: object, required: [kind], properties: { kind: { type: string } } }
    Feline: { allOf: [ { $ref: '#/components/schemas/Pet' } ], required: [meow], properties: { meow: { type: string } } }
    Cat: { $ref: '#/components/schemas/Feline' }
    Dog: { allOf: [ { $ref: '#/components/schemas/Pet' } ], required: [bark], properties: { bark: { type: string } } }
`
			oneOf := func(mapping string) string {
				return "{ oneOf: [ { $ref: '#/components/schemas/Cat' }, { $ref: '#/components/schemas/Dog' } ], discriminator: { propertyName: kind, mapping: { " + mapping + " } } }"
			}

			It("finds the branch a mapping names further down", func() {
				sut.forJSONBody(oneOf("feline: Feline, dog: Dog"), shared)
				Expect(sut.BodyFindings("application/json", `{"kind":"feline","meow":5}`)).To(Equal("body $.meow type string"))
			})

			It("refuses a mapping to a schema every branch is", func() {
				Expect(sut.BodyProblem("application/json", oneOf("pet: Pet"), shared)).To(MatchError(ContainSubstring("not one of its branches")))
			})
		})

		It("takes two equal record marks on one field", func() {
			sut.forJSONBody("{ type: object, properties: { id: { type: string, x-hotline-record: shop.id, allOf: [ { x-hotline-record: shop.id } ] } } }", "")
			Expect(sut.CopiedFromJSON(`{"id":"x"}`)).To(ConsistOf(spec.Field{Name: "shop.id", Value: "x"}))
		})

		It("refuses a record mark inside a parameter's schema, as it goes on the parameter", func() {
			Expect(sut.Problem(Route("parameters:\n  - { name: X-Id, in: header, schema: { type: string, x-hotline-record: shop.id } }\nresponses: {}\n"))).
				To(MatchError(ContainSubstring("x-hotline-record")))
		})

		It("refuses a mark in a shared schema a body uses, where the readers do not look", func() {
			Expect(sut.BodyProblem("application/json", "{ $ref: '#/components/schemas/Order' }", "components:\n  schemas:\n    Order: { type: object, additionalProperties: { type: string, x-hotline-record: shop.x } }\n")).
				To(MatchError(ContainSubstring("/components/schemas/Order/additionalProperties")))
		})

		It("refuses a mark in a shared schema only a parameter uses, where the readers do not look", func() {
			Expect(sut.Problem(Route("parameters:\n  - { name: X-Id, in: header, schema: { $ref: '#/components/schemas/Id' } }\nresponses: {}\n") +
				"components:\n  schemas:\n    Id: { type: string, x-hotline-record: shop.id }\n")).
				To(MatchError(ContainSubstring("/components/schemas/Id")))
		})

		It("does not look in a spare component of any kind", func() {
			Expect(sut.Problem(Route("responses: {}\n") +
				"components:\n  parameters:\n    Spare: { name: s, in: query, x-hotline-redact: false, schema: { type: string } }\n")).
				To(Succeed())
		})

		It("takes a property named like a mark as a name, not a mark", func() {
			Expect(sut.BodyProblem("application/json", "{ type: object, properties: { x-hotline-id: { type: string } } }", "")).To(Succeed())
		})

		DescribeTable("refuses a WebSocket match mark inside a choice",
			func(payload string) {
				Expect(sut.WebSocketProblem("start", payload, "")).To(MatchError(ContainSubstring("x-hotline-match")))
			},
			Entry("in a oneOf", "{ oneOf: [ { properties: { start: { x-hotline-match: true } } }, { properties: { stop: { x-hotline-match: true } } } ] }"),
			Entry("in a then", "{ if: { required: [a] }, then: { properties: { type: { const: x, x-hotline-match: true } } } }"),
		)

		It("refuses a mark reached by more ways through choices than it can check", func() {
			branches := strings.Repeat("{ allOf: [ { $ref: '#/components/schemas/Base' } ] }, ", 17)
			Expect(sut.BodyProblem("application/json", "{ anyOf: [ "+branches+"] }", "components:\n  schemas:\n    Base: { type: object, properties: { id: { type: string, x-hotline-record: shop.id } } }\n")).
				To(MatchError(ContainSubstring("more than 16 ways")))
		})

		It("refuses a shown file name reached by more ways through choices than it can check", func() {
			branches := strings.Repeat("{ allOf: [ { $ref: '#/components/schemas/Upload' } ] }, ", 17)
			Expect(sut.BodyProblem("multipart/form-data", "{ anyOf: [ "+branches+"] }", "components:\n  schemas:\n    Upload: { type: object, properties: { file: { type: string, format: binary, x-hotline-redact: false } } }\n")).
				To(MatchError(ContainSubstring("more than 16 ways")))
		})

		It("keeps a mark beside a schema reached by more ways than it keeps", func() {
			branches := strings.Repeat("{ $ref: '#/components/schemas/Base' }, ", 17)
			sut.forJSONBody("{ allOf: [ { type: object, properties: { a: { type: object, properties: { id: { type: string, x-hotline-record: shop.id } } } } }, { anyOf: [ "+branches+"] } ] }",
				"components:\n  schemas:\n    Base: { type: object, properties: { b: { type: string } } }\n")
			Expect(sut.CopiedFromJSON(`{"a":{"id":"x"}}`)).To(ConsistOf(spec.Field{Name: "shop.id", Value: "x"}))
		})

		It("refuses a mark reached by many ways at many places quickly", func() {
			body := "{ type: string, x-hotline-record: shop.id }"
			for range 6 {
				body = "{ type: object, properties: { a: " + body + " } }"
			}
			body = "{ allOf: [ " + body + ", { anyOf: [ " + strings.Repeat("{ $ref: '#/components/schemas/M' }, ", 17) + "] } ] }"
			shared := "components:\n  schemas:\n    M: { properties: { a: { $ref: '#/components/schemas/L' } } }\n    L: { anyOf: [ " + strings.Repeat("{ $ref: '#/components/schemas/M' }, ", 16) + "] }\n"
			Expect(sut.ParseTime("application/json", body, shared)).To(BeNumerically("<", time.Second))
		})

		It("keeps a deepObject query value its mark shows", func() {
			sut.forRoute("parameters:\n  - { name: filter, in: query, style: deepObject, x-hotline-redact: false, schema: { type: object } }\nresponses: {}\n", "")
			Expect(sut.RedactedQuery("filter[status]=paid")).To(Equal("https://x/a?filter[status]=paid"))
		})

		It("keeps a query object's value its mark shows, when written as its properties", func() {
			sut.forRoute("parameters:\n  - { name: coords, in: query, x-hotline-redact: false, schema: { type: object, properties: { lat: { type: number } } } }\nresponses: {}\n", "")
			Expect(sut.RedactedQuery("lat=1")).To(Equal("https://x/a?lat=1"))
		})
	})
}

// smallOnes holds the cases of the small findings of the schema rules
// review (Peter, 2026-12-07).
func smallOnes(newEngine spec.NewEngine) {
	Describe("Reading a content type the spec writes with parameters", func() {
		var sut schemaReadingSUT
		BeforeEach(func() { sut = schemaReadingSUT{newEngine: newEngine} })

		It("matches a call by the type alone", func() {
			sut.forBody("'application/json; charset=utf-8'", "{ type: object, required: [id] }", "")
			Expect(sut.BodyFindings("application/json", "{}")).To(Equal("body $.id required"))
		})
	})
}
