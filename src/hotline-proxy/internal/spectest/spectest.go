// Package spectest holds the checks every JSON Schema engine of the proxy
// must pass, the same for each, so that engines give the same reports. An
// engine's own tests run them with Checks. The checks that need no
// schema engine are in the tests of the spec package.
package spectest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/spec"
)

// Checks adds the shared checks, made with the engine whose constructor is
// given, to the suite of the test file that calls it:
//
//	var _ = spectest.Checks("santhosh", santhosh.NewEngine)
//
// The checks have many cases of their own: every JSON Schema rule, every
// way a parameter is written. Driving each through the whole proxy would be
// slow, so they are listed here. The behaviour as a whole is in
// features/checks.feature.
func Checks(engine string, newEngine spec.NewEngine) bool {
	return Describe("The checks made with "+engine, func() {
		parsed := func(doc string) *spec.Spec {
			s, err := spec.Parse("test.yaml", []byte(doc), newEngine)
			Expect(err).NotTo(HaveOccurred())
			return s
		}

		Describe("Checking a body against a schema", func() {
			DescribeTable("each rule is named, with what the schema expects",
				func(schema, body, want string) {
					s := parsed(Route("requestBody:\n  content:\n    application/json:\n      schema: " + schema + "\nresponses: {}\n"))
					header, b := JSONBody(body)
					got := s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", Header: header, Body: b})
					Expect(Written(got.Request)).To(Equal(want))
				},
				Entry("const", `{ const: 5 }`, `4`, "body $ const 5"),
				Entry("pattern", `{ type: string, pattern: "^a" }`, `"b"`, "body $ pattern ^a"),
				Entry("exclusiveMinimum", `{ exclusiveMinimum: 1 }`, `1`, "body $ exclusiveMinimum 1"),
				Entry("exclusiveMaximum", `{ exclusiveMaximum: 1 }`, `1`, "body $ exclusiveMaximum 1"),
				Entry("multipleOf", `{ multipleOf: 2 }`, `3`, "body $ multipleOf 2"),
				Entry("minLength", `{ minLength: 2 }`, `"a"`, "body $ minLength 2"),
				Entry("maxLength", `{ maxLength: 1 }`, `"ab"`, "body $ maxLength 1"),
				Entry("minItems", `{ minItems: 2 }`, `[1]`, "body $ minItems 2"),
				Entry("maxItems", `{ maxItems: 1 }`, `[1,2]`, "body $ maxItems 1"),
				Entry("minProperties", `{ minProperties: 1 }`, `{}`, "body $ minProperties 1"),
				Entry("maxProperties", `{ maxProperties: 0 }`, `{"a":1}`, "body $ maxProperties 0"),
				Entry("uniqueItems, with nothing to expect", `{ uniqueItems: true }`, `[1,1]`, "body $ uniqueItems"),
				Entry("dependentRequired", `{ dependentRequired: { a: [b] } }`, `{"a":1}`, "body $.b dependentRequired"),
				Entry("oneOf is one result, not one per choice", `{ oneOf: [{ type: string }, { type: integer }] }`, `true`, "body $ oneOf"),
				Entry("not", `{ not: { type: string } }`, `"a"`, "body $ not"),
				Entry("a schema that allows nothing", `{ properties: { a: false } }`, `{"a":1}`, "body $.a false"),
				Entry("a list item", `{ type: array, prefixItems: [{ type: string }] }`, `[1]`, "body $[0] type string"),
			)

			It("matches a content type by its major type", func() {
				s := parsed(Route("requestBody:\n  content:\n    application/*:\n      schema: { type: integer }\nresponses: {}\n"))
				got := s.Check(spec.Exchange{
					Method: "GET", EscapedPath: "/a",
					Header: http.Header{"Content-Type": {"application/vnd.x+json; charset=utf-8"}},
					Body:   spec.Body{Data: []byte(`"a"`)},
				})
				Expect(Written(got.Request)).To(Equal("body $ type integer"))
			})
		})

		Describe("Reading a JSON body", func() {
			check := func(schema, body string) spec.Checked {
				s := parsed(Route("requestBody:\n  content:\n    application/json:\n      schema: " + schema + "\nresponses: {}\n"))
				header, b := JSONBody(body)
				return s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", Header: header, Body: b})
			}

			It("keeps numbers as written, with every digit", func() {
				got := check(`{ maximum: 9223372036854775807 }`, `9223372036854775808`)
				Expect(Written(got.Request)).To(Equal("body $ maximum 9223372036854775807"))
			})

			It("reads null", func() {
				got := check(`{ properties: { a: { type: "null" } } }`, `{"a":null}`)
				Expect(got.Request).To(BeEmpty())
			})

			It("keeps the last of a name given twice", func() {
				got := check(`{ properties: { a: { type: string } } }`, `{"a":1,"a":"x"}`)
				Expect(got.Request).To(BeEmpty())
			})

			DescribeTable("reports a body that is not JSON",
				func(body string) {
					got := check(`{ type: object }`, body)
					Expect(Written(got.Request)).To(Equal("body $ json"))
				},
				Entry("cut short", `{"a":[1,`),
				Entry("a wrong word", `{"a":nul}`),
				Entry("a name that is not text", `{1:2}`),
				Entry("more after the value", `{} 1`),
			)

			marked := `
        type: object
        properties:
          id: { type: string, x-hotline-record: shop.id }
          count: { type: integer, x-hotline-record: shop.count }
          gift: { type: boolean, x-hotline-record: shop.gift }
          box: { type: object, properties: { weight: { type: number, x-hotline-record: shop.weight } } }`

			It("copies the marked fields as it reads the body", func() {
				got := check(marked, `{"id":"a1","count":7,"gift":true,"box":{"weight":1.5},"other":"x"}`)
				Expect(got.Request).To(BeEmpty())
				Expect(got.Copied).To(ConsistOf(
					spec.Field{Name: "shop.id", Value: "a1"},
					spec.Field{Name: "shop.count", Value: int64(7)},
					spec.Field{Name: "shop.gift", Value: true},
					spec.Field{Name: "shop.weight", Value: 1.5},
				))
			})

			It("copies only fields of the marked type", func() {
				got := check(marked, `{"id":5,"count":"seven","gift":{"a":1},"box":[1]}`)
				Expect(got.Request).NotTo(BeEmpty())
				Expect(got.Copied).To(BeEmpty())
			})

			It("copies no number too long for the check to read", func() {
				got := check(marked, `{"count":1e99999}`)
				Expect(got.Copied).To(BeEmpty())
			})

			It("copies nothing from a body that is not JSON", func() {
				got := check(marked, `{"id":"a1",`)
				Expect(Written(got.Request)).To(Equal("body $ json"))
				Expect(got.Copied).To(BeEmpty())
			})
		})

		Describe("Reading what the spec gives no schema for", func() {
			It("checks a parameter only for being there", func() {
				s := parsed(Route("parameters:\n  - { name: q, in: query, required: true, content: { application/json: {} } }\nresponses: {}\n"))
				Expect(Written(s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a"}).Request)).To(Equal("query q required"))
				Expect(s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", RawQuery: "q=x"}).Request).To(BeEmpty())
			})

			DescribeTable("checks a body only for being readable",
				func(contentType, body, want string) {
					s := parsed(Route("requestBody:\n  content:\n    " + contentType + ": {}\nresponses: {}\n"))
					got := s.Check(spec.Exchange{
						Method: "GET", EscapedPath: "/a",
						Header: http.Header{"Content-Type": {contentType}}, Body: spec.Body{Data: []byte(body)},
					})
					Expect(Written(got.Request)).To(Equal(want))
				},
				Entry("JSON", "application/json", `{"anything":1}`, ""),
				Entry("JSON that is not", "application/json", `{} 1`, "body $ json"),
				Entry("XML", "application/xml", `<a><b>1</b></a>`, ""),
				Entry("XML that is not", "application/xml", `<a>`, "body $ xml"),
				Entry("a form", "application/x-www-form-urlencoded", "a=1", ""),
				Entry("a form that is not", "application/x-www-form-urlencoded", "a=%zz", "body $ form"),
			)
		})

		Describe("Reading a multipart body", func() {
			DescribeTable("checks each property's parts against its schema",
				func(media, name, value, want string) {
					doc := Route("requestBody:\n  content:\n    multipart/form-data:\n"+indent(media, "      ")+"responses: {}\n") +
						"components:\n  schemas:\n    Base: { properties: { model: { type: string } } }\n"
					s := parsed(doc)
					got := s.Check(spec.Exchange{
						Method: "GET", EscapedPath: "/a",
						Header: http.Header{"Content-Type": {"multipart/form-data; boundary=b"}},
						Body:   spec.Body{Parts: &spec.FormParts{Text: []spec.FormPart{{Name: name, Value: []byte(value)}}}},
					})
					Expect(Written(got.Request)).To(Equal(want))
				},
				Entry("a list of objects sent as one part is a list of one",
					"schema: { properties: { items: { type: array, items: { type: object, required: [id] } } } }\n", "items", `{"name":"a"}`, "body $.items[0].id required"),
				Entry("a property with a style is read as text, not JSON",
					"schema: { properties: { meta: { type: object } } }\nencoding: { meta: { style: deepObject } }\n", "meta", `{}`, "body $.meta type object"),
				Entry("a property put together with allOf is checked",
					"schema: { allOf: [{ properties: { model: { minLength: 2 } } }] }\n", "model", "a", "body $.model minLength 2"),
				Entry("a schema named twice in allOf is looked at once",
					"schema: { allOf: [{ $ref: '#/components/schemas/Base' }, { $ref: '#/components/schemas/Base' }] }\n", "colour", "red", ""),
			)

			It("leaves out a multipart body that was not read part by part", func() {
				s := parsed(Route("requestBody:\n  content:\n    multipart/form-data:\n      schema: { type: object }\nresponses: {}\n"))
				got := s.Check(spec.Exchange{
					Method: "GET", EscapedPath: "/a",
					Header: http.Header{"Content-Type": {"multipart/form-data; boundary=b"}}, Body: spec.Body{Data: []byte("--b--")},
				})
				Expect(got.Request).To(BeEmpty())
				Expect(got.Skipped).To(Equal("unsupported_content_type"))
			})
		})

		Describe("Reading an XML body", func() {
			It("reports a root element other than the one the schema names", func() {
				s := parsed(Route("requestBody:\n  content:\n    application/xml:\n      schema: { type: object, xml: { name: Order } }\nresponses: {}\n"))
				got := s.Check(spec.Exchange{
					Method: "GET", EscapedPath: "/a",
					Header: http.Header{"Content-Type": {"application/xml"}}, Body: spec.Body{Data: []byte(`<Cart/>`)},
				})
				Expect(Written(got.Request)).To(Equal("body $ xml_root Order"))
			})

			It("turns text into the type the schema wants, and copies marked fields", func() {
				s := parsed(Route(`requestBody:
  content:
    application/xml:
      schema:
        type: object
        xml: { name: Order }
        properties:
          count: { type: integer, x-hotline-record: shop.count }
          gift: { type: boolean, x-hotline-record: shop.gift }
responses: {}
`))
				got := s.Check(spec.Exchange{
					Method: "GET", EscapedPath: "/a",
					Header: http.Header{"Content-Type": {"application/xml"}}, Body: spec.Body{Data: []byte(`<Order><count>7</count><gift>maybe</gift></Order>`)},
				})
				Expect(Written(got.Request)).To(Equal("body $.gift type boolean"))
				Expect(got.Copied).To(Equal([]spec.Field{{Name: "shop.count", Value: int64(7)}}))
			})
		})

		Describe("Reading form bodies and query values", func() {
			form := Route(`requestBody:
  content:
    application/x-www-form-urlencoded:
      schema:
        type: object
        properties:
          tags: { type: array, items: { type: integer } }
          pair: { type: array, prefixItems: [{ type: integer }, { type: boolean }] }
          price: { type: number }
          ref: { $ref: "#/components/schemas/Count" }
          mixed: { type: object, additionalProperties: { type: integer } }
responses: {}
`) + "components:\n  schemas:\n    Count: { type: integer }\n"

			DescribeTable("brackets become lists and objects, and text becomes the type the schema wants",
				func(body, want string) {
					got := parsed(form).Check(spec.Exchange{
						Method: "GET", EscapedPath: "/a",
						Header: http.Header{"Content-Type": {"application/x-www-form-urlencoded"}},
						Body:   spec.Body{Data: []byte(body)},
					})
					Expect(Written(got.Request)).To(Equal(want))
				},
				Entry("empty brackets add to a list", "tags[]=1&tags[]=x", "body $.tags[1] type integer"),
				Entry("a list from the first places", "pair[0]=1&pair[1]=maybe", "body $.pair[1] type boolean"),
				Entry("a number", "price=1.5", ""),
				Entry("a number that is not one", "price=cheap", "body $.price type number"),
				Entry("a schema behind $ref", "ref=x", "body $.ref type integer"),
				Entry("numbered and named keys stay an object", "mixed[0]=1&mixed[a]=x", "body $.mixed.a type integer"),
				Entry("a name not in the schema is left as text", "other=1", ""),
				Entry("a second value for a name is ignored", "price=1&price=x", ""),
				Entry("a form with no names", "&", ""),
			)

			It("splits a list written with commas when explode is false", func() {
				s := parsed(Route("parameters:\n  - { name: ids, in: query, explode: false, schema: { type: array, items: { type: integer } } }\nresponses: {}\n"))
				got := s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", RawQuery: "ids=1,x"})
				Expect(Written(got.Request)).To(Equal("query ids[1] type integer"))
			})

			// The library decides: text written as a number is tried as a
			// number, under any allOf, anyOf, oneOf or $ref (Peter,
			// 2026-12-06, Q1 and Q5).
			DescribeTable("text written as a number is a number wherever the schema puts its type",
				func(schema, query, want string) {
					s := parsed(Route("parameters:\n  - { name: n, in: query, schema: "+schema+" }\nresponses: {}\n") +
						"components:\n  schemas:\n    Count: { type: integer }\n")
					got := s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", RawQuery: query})
					Expect(Written(got.Request)).To(Equal(want))
				},
				Entry("under allOf", "{ allOf: [{ type: integer }] }", "n=5", ""),
				Entry("under oneOf", "{ oneOf: [{ type: integer }, { type: boolean }] }", "n=5", ""),
				Entry("true under oneOf", "{ oneOf: [{ type: integer }, { type: boolean }] }", "n=true", ""),
				Entry("under anyOf with $ref", `{ anyOf: [{ $ref: "#/components/schemas/Count" }] }`, "n=5", ""),
				Entry("not a number under allOf", "{ allOf: [{ type: integer }] }", "n=five", "query n type integer"),
			)

			It("reads the numbers of a form body whose schema is built with allOf", func() {
				s := parsed(Route(`requestBody:
  content:
    application/x-www-form-urlencoded:
      schema: { allOf: [{ $ref: "#/components/schemas/Payment" }] }
responses: {}
`) + "components:\n  schemas:\n    Payment: { type: object, properties: { amount: { type: integer }, paid: { type: boolean } } }\n")
				got := s.Check(spec.Exchange{
					Method: "GET", EscapedPath: "/a",
					Header: http.Header{"Content-Type": {"application/x-www-form-urlencoded"}},
					Body:   spec.Body{Data: []byte("amount=5&paid=true")},
				})
				Expect(got.Request).To(BeEmpty())
			})

			// A place whose schema names no type but has a rule only text
			// has keeps its text, so digits cannot slip past a pattern
			// (Peter, 2026-12-06, Q5 A). With no such rule a number stays
			// one, and a rule only numbers have applies.
			DescribeTable("reads a place with no type by its rules",
				func(schema, query, want string) {
					s := parsed(Route("parameters:\n  - { name: q, in: query, schema: "+schema+" }\nresponses: {}\n") +
						"components:\n  schemas:\n    Code: { maxLength: 3 }\n")
					Expect(Written(s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", RawQuery: query}).Request)).To(Equal(want))
				},
				Entry("pattern", `{ pattern: "^[a-z]{3}$" }`, "q=12345678", "query q pattern ^[a-z]{3}$"),
				Entry("minLength", "{ minLength: 3 }", "q=12", "query q minLength 3"),
				Entry("maxLength through a $ref", "{ $ref: '#/components/schemas/Code' }", "q=12345", "query q maxLength 3"),
				Entry("a text format", "{ format: uuid }", "q=1234", "query q format uuid"),
				Entry("maximum, a rule for numbers", "{ maximum: 100 }", "q=500", "query q maximum 100"),
				Entry("both kinds of rule", "{ maxLength: 2, maximum: 1000 }", "q=500", "query q maxLength 2"),
				Entry("a list's items", "{ type: array, items: { maxLength: 2 } }", "q=123", "query q[0] maxLength 2"),
				Entry("a type in another branch", "{ anyOf: [ { type: integer }, { pattern: '^[a-z]+$' } ] }", "q=5", ""),
			)
		})

		// Hotline's own readers of a schema, for how a parameter is split and
		// for the x-hotline marks and XML names, find the same whether a
		// schema is written as a $ref or wrapped in allOf, as the library's
		// own checks do (Peter, 2026-12-07, Q1 C).
		Describe("Reading a schema wrapped in allOf as one written as a $ref", func() {
			var sut schemaReadingSUT
			BeforeEach(func() { sut = schemaReadingSUT{newEngine: newEngine} })
			shared := `components:
  schemas:
    Ids: { type: array, items: { type: integer } }
    Rgb: { type: object, properties: { R: { type: integer }, G: { type: integer } } }
    Order:
      type: object
      xml: { name: Order }
      properties:
        id: { type: string, x-hotline-record: shop.id }
        qty: { type: integer }
    Upload: { type: object, properties: { file: { type: string, format: binary } } }
    Ping: { type: object, properties: { type: { const: ping, x-hotline-match: true } } }
`
			// written gives the schema named name as a $ref, or wrapped in
			// allOf.
			written := func(wrapped bool, name string) string {
				ref := "{ $ref: '#/components/schemas/" + name + "' }"
				if wrapped {
					return "{ allOf: [ " + ref + " ] }"
				}
				return ref
			}
			// bothWays adds each case twice: as a $ref, and wrapped in allOf.
			bothWays := func(entry func(wrapped bool, how string) TableEntry) []any {
				return []any{entry(false, "as a $ref"), entry(true, "wrapped in allOf")}
			}

			DescribeTable("a parameter is split as its schema wants",
				append([]any{func(wrapped bool, where, name, schema, sent, want string) {
					sut.forParameter(where, name, written(wrapped, schema), shared)
					Expect(sut.ParameterFindings(where, name, sent)).To(Equal(want))
				}},
					slices.Concat(
						bothWays(func(w bool, how string) TableEntry {
							return Entry("a query list "+how, w, "query", "ids", "Ids", "1,2", "")
						}),
						bothWays(func(w bool, how string) TableEntry {
							return Entry("a wrong item of a query list "+how, w, "query", "ids", "Ids", "1,x", "query ids[1] type integer")
						}),
						bothWays(func(w bool, how string) TableEntry {
							return Entry("a header object "+how, w, "header", "X-Rgb", "Rgb", "R=100,G=200", "")
						}),
						bothWays(func(w bool, how string) TableEntry {
							return Entry("a cookie object, one cookie a property, "+how, w, "cookie", "rgb", "Rgb", "R=1", "")
						}),
						bothWays(func(w bool, how string) TableEntry {
							return Entry("a wrong property of a cookie object "+how, w, "cookie", "rgb", "Rgb", "R=x", "cookie rgb.R type integer")
						}),
					)...)...,
			)

			DescribeTable("a response header object is split as its schema wants",
				append([]any{func(wrapped bool) {
					sut.forRoute("responses:\n  \"200\":\n    description: Fine\n    headers:\n      X-Rgb: { explode: true, schema: "+written(wrapped, "Rgb")+" }\n", shared)
					Expect(sut.ResponseHeaderFindings("X-Rgb", "R=100,G=x")).To(Equal("header X-Rgb.G type integer"))
				}}, bothWays(func(w bool, how string) TableEntry { return Entry(how, w) })...)...,
			)

			DescribeTable("a marked body field is copied",
				append([]any{func(wrapped bool, mediaType, body string) {
					sut.forBody(mediaType, written(wrapped, "Order"), shared)
					Expect(sut.BodyFindings(mediaType, body)).To(BeEmpty())
					Expect(sut.Copied(mediaType, body)).To(Equal([]spec.Field{{Name: "shop.id", Value: "a1"}}))
				}}, slices.Concat(
					bothWays(func(w bool, how string) TableEntry {
						return Entry("from JSON "+how, w, "application/json", `{"id":"a1","qty":5}`)
					}),
					bothWays(func(w bool, how string) TableEntry {
						return Entry("from XML "+how, w, "application/xml", `<Order><id>a1</id><qty>5</qty></Order>`)
					}),
				)...)...,
			)

			It("copies marked fields spread over two allOf entries", func() {
				sut.forJSONBody("{ allOf: [ { $ref: '#/components/schemas/Order' }, { properties: { note: { type: string, x-hotline-record: shop.note } } } ] }", shared)
				Expect(sut.CopiedFromJSON(`{"id":"a1","note":"gift"}`)).To(ConsistOf(
					spec.Field{Name: "shop.id", Value: "a1"}, spec.Field{Name: "shop.note", Value: "gift"}))
			})

			DescribeTable("an XML body's root element is the one its schema names",
				append([]any{func(wrapped bool) {
					sut.forBody("application/xml", written(wrapped, "Order"), shared)
					Expect(sut.BodyFindings("application/xml", `<Cart/>`)).To(Equal("body $ xml_root Order"))
				}}, bothWays(func(w bool, how string) TableEntry { return Entry(how, w) })...)...,
			)

			DescribeTable("a multipart property with format binary is a file",
				append([]any{func(wrapped bool) {
					sut.forBody("multipart/form-data", written(wrapped, "Upload"), shared)
					Expect(sut.IsFile(spec.FormPart{Name: "file", FileName: "a.pdf"})).To(BeTrue())
				}}, bothWays(func(w bool, how string) TableEntry { return Entry(how, w) })...)...,
			)

			DescribeTable("a WebSocket message is named by its marked field",
				append([]any{func(wrapped bool) {
					sut.forWebSocketMessage("ping", written(wrapped, "Ping"), strings.TrimPrefix(shared, "components:\n  schemas:\n"))
					Expect(sut.MessageName(`{"type":"ping"}`)).To(Equal("ping"))
					Expect(sut.MessageName(`{"type":"pong"}`)).To(Equal(spec.Unknown))
				}}, bothWays(func(w bool, how string) TableEntry { return Entry(how, w) })...)...,
			)

			It("copies a marked field found in one branch of a oneOf", func() {
				sut.forJSONBody("{ oneOf: [ { type: object, required: [last4], properties: { last4: { type: string, x-hotline-record: pay.last4 } } }, { type: object, required: [iban] } ] }", "")
				Expect(sut.CopiedFromJSON(`{"last4":"1234"}`)).To(Equal([]spec.Field{{Name: "pay.last4", Value: "1234"}}))
			})

			It("copies a marked field inside an object, its type allowing null", func() {
				sut.forJSONBody(`{ type: object, properties: { box: { type: object, properties: { count: { type: [integer, "null"], x-hotline-record: shop.count } } } } }`, "")
				Expect(sut.CopiedFromJSON(`{"box":{"count":3}}`)).To(Equal([]spec.Field{{Name: "shop.count", Value: int64(3)}}))
			})

			It("refuses a file whose name one schema hides and another shows", func() {
				Expect(sut.BodyProblem("multipart/form-data", "{ allOf: [ { properties: { file: { type: string, format: binary, x-hotline-redact: false } } }, { properties: { file: { x-hotline-redact: true } } } ] }", "")).
					To(MatchError(ContainSubstring("x-hotline-redact")))
			})

			It("loads a spec whose fields each may be an id or a whole object, many levels deep, quickly", func(ctx SpecContext) {
				// Each level's two fields name the next level through anyOf,
				// so there are 2^40 paths to the last level: each place must
				// be read once, not once per path.
				sut.forJSONBody("{ $ref: '#/components/schemas/L0' }", idOrObjectLevels(40, "{ type: string }"))
				Expect(sut.BodyFindings("application/json", `{"x":"id_1"}`)).To(BeEmpty())
			}, NodeTimeout(time.Minute))

			It("refuses a mark reached by more paths than a spec may mark", func(ctx SpecContext) {
				Expect(sut.BodyProblem("application/json", "{ $ref: '#/components/schemas/L0' }", idOrObjectLevels(40, "{ type: string, x-hotline-record: shop.id }"))).
					To(MatchError(ContainSubstring("marks more than 1000 places with x-hotline-record")))
			}, NodeTimeout(time.Minute))

			It("names a WebSocket message whose marked field may be any of several consts", func() {
				sut.forWebSocketMessage("ev", "{ type: object, properties: { type: { x-hotline-match: true, anyOf: [ { const: created }, { const: updated } ] } } }", "")
				Expect(sut.MessageName(`{"type":"created"}`)).To(Equal("ev"))
				Expect(sut.MessageName(`{"type":"updated"}`)).To(Equal("ev"))
			})

			It("names a WebSocket message by a const two schemas both give", func() {
				sut.forWebSocketMessage("ping", "{ type: object, properties: { type: { x-hotline-match: true, const: ping, allOf: [ { const: ping } ] } } }", "")
				Expect(sut.MessageName(`{"type":"ping"}`)).To(Equal("ping"))
				Expect(sut.MessageName(`{"type":"pong"}`)).To(Equal(spec.Unknown))
			})

			It("reads the parts of a multipart body with no schema as they came", func() {
				sut.forRoute("requestBody:\n  content:\n    multipart/form-data: {}\nresponses: {}\n", "")
				Expect(sut.IsFile(spec.FormPart{Name: "file", FileName: "a.pdf"})).To(BeTrue())
				Expect(sut.IsFile(spec.FormPart{Name: "note"})).To(BeFalse())
			})

			DescribeTable("a parameter that is one value or a list is split only as its every schema wants",
				func(where, schema, sent, want string) {
					sut.forParameter(where, "v", schema, "")
					Expect(sut.ParameterFindings(where, "v", sent)).To(Equal(want))
				},
				Entry("a single query value", "query", "{ oneOf: [ { type: string, enum: [all] }, { type: array, items: { enum: [a, b] } } ] }", "all", ""),
				Entry("a header too long for text, when an object is the other choice", "header", "{ oneOf: [ { type: string, maxLength: 3 }, { type: object, properties: { a: { type: string } } } ] }", "hello", "header v oneOf"),
			)

			It("loads a cookie that is text or an object", func() {
				sut.forParameter("cookie", "c", "{ oneOf: [ { type: string }, { type: object } ] }", "")
			})

			It("reports a broken body schema once", func() {
				err := sut.BodyProblem("application/json", "5", "")
				Expect(strings.Count(err.Error(), "a schema must be an object")).To(Equal(1))
			})

			Describe("a mark inside a choice counts only when the call matched that choice", func() {
				It("copies an invoice's number, but never a card's of the same name", func() {
					sut.forJSONBody("{ oneOf: [ { type: object, required: [kind], properties: { kind: { const: invoice }, number: { type: string, x-hotline-record: shop.invoice_number } } }, { type: object, required: [kind], properties: { kind: { const: card }, number: { type: string } } } ] }", "")
					Expect(sut.CopiedFromJSON(`{"kind":"invoice","number":"INV-7"}`)).To(Equal([]spec.Field{{Name: "shop.invoice_number", Value: "INV-7"}}))
					Expect(sut.CopiedFromJSON(`{"kind":"card","number":"4111111111111111"}`)).To(BeEmpty())
				})

				It("copies a field marked in then only when the if passes, and in else only when it fails", func() {
					sut.forJSONBody("{ type: object, properties: { kind: { type: string } }, if: { properties: { kind: { const: a } } }, then: { properties: { x: { type: string, x-hotline-record: shop.x } } }, else: { properties: { y: { type: string, x-hotline-record: shop.y } } } }", "")
					Expect(sut.CopiedFromJSON(`{"kind":"a","x":"1","y":"2"}`)).To(Equal([]spec.Field{{Name: "shop.x", Value: "1"}}))
					Expect(sut.CopiedFromJSON(`{"kind":"b","x":"1","y":"2"}`)).To(Equal([]spec.Field{{Name: "shop.y", Value: "2"}}))
				})

				It("copies a field a choice inside a property marks, when that property matched it", func() {
					sut.forJSONBody("{ type: object, properties: { payment: { anyOf: [ { type: object, required: [last4], properties: { last4: { type: string, x-hotline-record: pay.last4 } } }, { type: object, required: [iban], properties: { iban: { type: string } } } ] } } }", "")
					Expect(sut.CopiedFromJSON(`{"payment":{"last4":"1234"}}`)).To(Equal([]spec.Field{{Name: "pay.last4", Value: "1234"}}))
				})

				DescribeTable("copies a field only by a choice the body matched",
					func(schema, body string, want []spec.Field) {
						sut.forJSONBody(schema, `components:
  schemas:
    Base: { type: object, properties: { number: { type: string, x-hotline-record: shop.number } } }
    Pay: { type: object, properties: { last4: { type: string, x-hotline-record: pay.last4 } } }
`)
						Expect(sut.CopiedFromJSON(body)).To(Equal(want))
					},
					Entry("a shared base, through the second branch that names it",
						"{ oneOf: [ { allOf: [ { $ref: '#/components/schemas/Base' }, { properties: { kind: { const: a } } } ] }, { allOf: [ { $ref: '#/components/schemas/Base' }, { properties: { kind: { const: b } } } ] } ] }",
						`{"kind":"b","number":"2"}`, []spec.Field{{Name: "shop.number", Value: "2"}}),
					Entry("a property both branches name the same way, through the second",
						"{ anyOf: [ { required: [kind], properties: { kind: { const: a }, pay: { $ref: '#/components/schemas/Pay' } } }, { required: [kind], properties: { kind: { const: b }, pay: { $ref: '#/components/schemas/Pay' } } } ] }",
						`{"kind":"b","pay":{"last4":"9"}}`, []spec.Field{{Name: "pay.last4", Value: "9"}}),
					Entry("not a dependent schema's field when its property is missing",
						"{ type: object, dependentSchemas: { card: { properties: { number: { type: string, x-hotline-record: shop.card_number } } } } }",
						`{"number":"secret"}`, nil),
					Entry("a dependent schema's field when its property is there",
						"{ type: object, dependentSchemas: { card: { properties: { number: { type: string, x-hotline-record: shop.card_number } } } } }",
						`{"card":true,"number":"7"}`, []spec.Field{{Name: "shop.card_number", Value: "7"}}),
					Entry("a field of a shared schema named twice, once",
						"{ allOf: [ { $ref: '#/components/schemas/Base' }, { $ref: '#/components/schemas/Base' } ] }",
						`{"number":"3"}`, []spec.Field{{Name: "shop.number", Value: "3"}}),
					Entry("two fields of one branch, its choice checked once",
						"{ anyOf: [ { required: [a], properties: { a: { type: string, x-hotline-record: t.a }, b: { type: string, x-hotline-record: t.b } } }, { required: [c] } ] }",
						`{"a":"1","b":"2"}`, []spec.Field{{Name: "t.a", Value: "1"}, {Name: "t.b", Value: "2"}}),
					Entry("nothing when the property a choice sits in is missing",
						"{ type: object, properties: { pay: { anyOf: [ { $ref: '#/components/schemas/Pay' } ] } } }",
						`{}`, nil),
					Entry("nothing when the body is not an object",
						"{ properties: { pay: { anyOf: [ { $ref: '#/components/schemas/Pay' } ] } } }",
						`[1]`, nil),
					Entry("not a oneOf branch's field when another branch passes too",
						"{ oneOf: [ { properties: { number: { type: string, x-hotline-record: shop.invoice_number } } }, { properties: { number: { type: string } } } ] }",
						`{"number":"4111"}`, nil),
				)

				It("shows an uploaded file's name only when the form matched the choice that shows it", func() {
					sut.forBody("multipart/form-data", "{ oneOf: [ { type: object, required: [kind], properties: { kind: { const: evidence }, file: { type: string, format: binary, x-hotline-redact: false } } }, { type: object, required: [kind], properties: { kind: { const: passport }, file: { type: string, format: binary } } } ] }", "")
					_, evidence := sut.Upload(spec.FormPart{Name: "kind", Value: []byte("evidence")})
					_, passport := sut.Upload(spec.FormPart{Name: "kind", Value: []byte("passport")})
					Expect(evidence).To(Equal("jane-doe.pdf"))
					Expect(passport).To(Equal("REDACTED"))
				})

				It("counts no mark inside a choice when a text part was too large to read", func() {
					sut.forBody("multipart/form-data", "{ anyOf: [ { type: object, properties: { kind: { maxLength: 9 }, note: { type: string, x-hotline-record: shop.note }, file: { type: string, format: binary, x-hotline-redact: false } } } ] }", "")
					copied, fileName := sut.Upload(spec.FormPart{Name: "kind", TooLarge: true}, spec.FormPart{Name: "note", Value: []byte("hi")})
					Expect(copied).To(BeEmpty())
					Expect(fileName).To(Equal("REDACTED"))
				})

				It("counts no mark inside a choice when a JSON part could not be read", func() {
					sut.forBody("multipart/form-data", "{ type: object, anyOf: [ { required: [kind], properties: { kind: { type: object, required: [t], properties: { t: { const: invoice } } }, iban: { type: string, x-hotline-record: pay.iban }, file: { type: string, format: binary, x-hotline-redact: false } } } ] }", "")
					copied, fileName := sut.Upload(spec.FormPart{Name: "kind", ContentType: "application/json", Value: []byte("{not json")}, spec.FormPart{Name: "iban", Value: []byte("DE123")})
					Expect(copied).To(BeEmpty())
					Expect(fileName).To(Equal("REDACTED"))
				})

				It("copies a mark outside the choice when text was too large, but not one inside it with the same name", func() {
					sut.forBody("multipart/form-data", "{ type: object, properties: { other: { type: string, x-hotline-record: shop.note } }, anyOf: [ { properties: { kind: { maxLength: 9 }, note: { type: string, x-hotline-record: shop.note } } } ] }", "")
					copied, _ := sut.Upload(spec.FormPart{Name: "kind", TooLarge: true}, spec.FormPart{Name: "note", Value: []byte("secret")}, spec.FormPart{Name: "other", Value: []byte("fine")})
					Expect(copied).To(ConsistOf(spec.Field{Name: "shop.note", Value: "fine"}))
				})
			})

			It("refuses a field two branches copy under different names, naming both", func() {
				err := sut.BodyProblem("application/json", "{ oneOf: [ { properties: { id: { type: string, x-hotline-record: a.id } } }, { properties: { id: { type: string, x-hotline-record: b.id } } } ] }", "")
				Expect(err).To(MatchError(ContainSubstring("a.id")))
				Expect(err).To(MatchError(ContainSubstring("b.id")))
			})
		})

		Describe("Checking the response", func() {
			doc := Route(`responses:
  2XX:
    description: Fine
    headers:
      Content-Type: { required: true, schema: { const: x } }
      X-Count: { schema: { type: integer } }
`)

			It("matches a range of statuses and checks the headers", func() {
				got := parsed(doc).Check(spec.Exchange{
					Method: "GET", EscapedPath: "/a", Status: 204,
					ResponseHeader: http.Header{"X-Count": {"many"}},
				})
				Expect(Written(got.Response)).To(Equal("header X-Count type integer"))
			})
		})

		Describe("Formats", func() {
			DescribeTable("int32 and int64 hold whole numbers of their size",
				func(format, value string, fits bool) {
					s := parsed(Route("parameters:\n  - { name: n, in: query, schema: { format: " + format + " } }\nresponses: {}\n"))
					got := s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", RawQuery: "n=" + value})
					if fits {
						Expect(got.Request).To(BeEmpty())
					} else {
						Expect(Written(got.Request)).To(Equal("query n format " + format))
					}
				},
				Entry("the smallest int32", "int32", "-2147483648", true),
				Entry("below int32", "int32", "-2147483649", false),
				Entry("the largest int64", "int64", "9223372036854775807", true),
				Entry("text is not a number at all", "int32", "abc", true),
			)
		})

		Describe("Loading a spec", func() {
			shared := "components:\n  schemas:\n    Count: { type: integer }\n"

			It("checks a body that is only a $ref with the shared shape it names", func() {
				s := parsed(Route("requestBody:\n  content:\n    application/json:\n      schema: { $ref: \"#/components/schemas/Count\" }\nresponses: {}\n") + shared)
				header, b := JSONBody(`"x"`)
				got := s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", Header: header, Body: b})
				Expect(Written(got.Request)).To(Equal("body $ type integer"))
			})

			It("checks a schema that holds a $ref deeper inside", func() {
				s := parsed(Route("requestBody:\n  content:\n    application/json:\n      schema: { allOf: [ { $ref: \"#/components/schemas/Count\" } ] }\nresponses: {}\n") + shared)
				header, b := JSONBody(`"x"`)
				got := s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", Header: header, Body: b})
				Expect(Written(got.Request)).To(Equal("body $ type integer"))
			})

			It("keeps the rules written beside a $ref", func() {
				s := parsed(Route("requestBody:\n  content:\n    application/json:\n      schema: { $ref: \"#/components/schemas/Count\", minimum: 5 }\nresponses: {}\n") + shared)
				header, b := JSONBody(`3`)
				got := s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", Header: header, Body: b})
				Expect(Written(got.Request)).To(Equal("body $ minimum 5"))
			})

			It("checks a shared schema that names itself", func() {
				s := parsed(Route("requestBody:\n  content:\n    application/json:\n      schema: { $ref: \"#/components/schemas/Node\" }\nresponses: {}\n") +
					"components:\n  schemas:\n    Node: { type: object, properties: { name: { type: string }, children: { type: array, items: { $ref: \"#/components/schemas/Node\" } } } }\n")
				header, b := JSONBody(`{"name":"a","children":[{"name":"b","children":[{"name":1}]}]}`)
				got := s.Check(spec.Exchange{Method: "GET", EscapedPath: "/a", Header: header, Body: b})
				Expect(Written(got.Request)).To(Equal("body $.children[0].children[0].name type string"))
			})

			It("reports each broken schema, also when the same one is written twice", func() {
				_, err := spec.Parse("test.yaml", []byte(Route("parameters:\n  - { name: q, in: query, schema: { type: integr } }\n  - { name: r, in: query, schema: { type: integr } }\nresponses: {}\n")), newEngine)
				Expect(err).To(MatchError(ContainSubstring("the schema of query q cannot be used")))
				Expect(err).To(MatchError(ContainSubstring("the schema of query r cannot be used")))
				Expect(err).NotTo(MatchError(ContainSubstring("exists")))
			})

			It("reports a broken schema of a response header", func() {
				_, err := spec.Parse("test.yaml", []byte(Route("responses:\n  \"200\":\n    description: Fine\n    headers:\n      X-Count: { schema: { type: integr } }\n")), newEngine)
				Expect(err).To(MatchError(ContainSubstring("the schema of the 200 response header X-Count cannot be used")))
			})

			It("refuses a broken shared schema no route uses", func() {
				_, err := spec.Parse("test.yaml", []byte(Route("responses: {}\n")+"components:\n  schemas:\n    Bad: { type: integr }\n"), newEngine)
				Expect(err).To(MatchError(ContainSubstring("the schema Bad cannot be used")))
			})
		})

		// The request is checked while the proxy waits for the vendor, and the
		// response once it has arrived, so each side can be checked on its own
		// (Peter, 2026-10-31).
		Describe("Checking each side on its own", func() {
			var s *spec.Spec
			e := spec.Exchange{
				Method: "GET", EscapedPath: "/a", RawQuery: "n=x",
				Status: 418, ResponseHeader: http.Header{},
			}
			BeforeEach(func() {
				s = parsed(Route("parameters:\n  - { name: n, in: query, schema: { type: integer } }\nresponses:\n  \"200\": { description: ok }\n"))
			})

			It("checks only the request", func() {
				got := s.CheckRequest(s.Find(e), e)
				Expect(Written(got.Request)).To(Equal("query n type integer"))
				Expect(got.Response).To(BeEmpty())
			})

			It("checks only the response", func() {
				got := s.CheckResponse(s.Find(e), e)
				Expect(got.Request).To(BeEmpty())
				Expect(Written(got.Response)).To(Equal("status 418 not_in_spec"))
			})

			It("checks both sides together", func() {
				got := s.Check(e)
				Expect(Written(got.Request)).To(Equal("query n type integer"))
				Expect(Written(got.Response)).To(Equal("status 418 not_in_spec"))
			})

			It("says a call with no route was skipped, on each side", func() {
				other := spec.Exchange{Method: "GET", EscapedPath: "/b", Status: 200}
				Expect(s.CheckRequest(s.Find(other), other).Skipped).To(Equal("no_spec_route"))
				Expect(s.CheckResponse(s.Find(other), other).Skipped).To(Equal("no_spec_route"))
			})

			It("keeps the request's reason when both sides skipped part", func() {
				s = parsed(Route("requestBody:\n  content:\n    application/json: {}\nresponses:\n  \"200\":\n    description: ok\n    content:\n      application/json: {}\n"))
				got := s.Check(spec.Exchange{
					Method: "GET", EscapedPath: "/a",
					Header: http.Header{"Content-Type": {"application/json"}}, Body: spec.Body{TooLarge: true},
					Status: 200, ResponseHeader: http.Header{"Content-Type": {"text/event-stream"}},
				})
				Expect(got.Skipped).To(Equal("body_too_large"))
			})

			Context("when the body never went to the vendor whole", func() {
				var sut cutBodySUT
				BeforeEach(func() { sut = cutBodySUT{newEngine: newEngine} })

				It("does not judge the start of the body, and says why", func() {
					sut.forRequiredJSONBody()
					findings, skipped := sut.CutRequest("application/json", `{"no`)
					Expect(findings).To(BeEmpty())
					Expect(skipped).To(Equal("body_not_sent"))
				})

				It("does not call an empty copy a missing body", func() {
					sut.forRequiredJSONBody()
					findings, skipped := sut.CutRequest("application/json", "")
					Expect(findings).To(BeEmpty())
					Expect(skipped).To(Equal("body_not_sent"))
				})

				It("still reports a content type the spec does not list, as the header came whole", func() {
					sut.forRequiredJSONBody()
					findings, _ := sut.CutRequest("text/plain", "hi")
					Expect(findings).To(Equal("body $ content_type application/json"))
				})
			})
		})

		readOnce(newEngine)
		writtenTheSameWay(newEngine)
		marksUsedOrRefused(newEngine)
		smallOnes(newEngine)
	})
}

// Route is a spec with one GET /a route, its parameters, body and responses
// written in YAML under it.
func Route(operation string) string {
	return "openapi: 3.2.0\npaths:\n  /a:\n    get:\n" + indent(operation, "      ")
}

func indent(text, by string) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i, line := range lines {
		lines[i] = by + line
	}
	return strings.Join(lines, "\n") + "\n"
}

// Written writes findings the way the feature files do: "part place rule
// expected", joined by "; ".
func Written(findings []spec.Finding) string {
	var all []string
	for _, r := range findings {
		all = append(all, strings.Join(strings.Fields(r.Part+" "+r.Place+" "+r.Rule+" "+r.Expected), " "))
	}
	return strings.Join(all, "; ")
}

// JSONBody is a JSON body with its Content-Type header.
func JSONBody(body string) (http.Header, spec.Body) {
	return http.Header{"Content-Type": {"application/json"}}, spec.Body{Data: []byte(body)}
}

// schemaReadingSUT is a spec loaded with the engine under test, for
// checking how its schemas are read: through $ref, allOf and the choices.
type schemaReadingSUT struct {
	newEngine spec.NewEngine
	spec      *spec.Spec
}

const formContentType = "multipart/form-data; boundary=b"

func (s *schemaReadingSUT) forSpec(doc string) {
	var err error
	s.spec, err = spec.Parse("test.yaml", []byte(doc), s.newEngine)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
}

// forRoute loads a spec whose one route, GET /a, is operation, with the
// components given after it.
func (s *schemaReadingSUT) forRoute(operation, components string) {
	s.forSpec(Route(operation) + components)
}

func (s *schemaReadingSUT) forBody(mediaType, schema, components string) {
	s.forSpec(bodyRoute(mediaType, schema) + components)
}

func (s *schemaReadingSUT) forJSONBody(schema, components string) {
	s.forSpec(bodyRoute("application/json", schema) + components)
}

// forParameter loads a route with one parameter; a header or cookie is
// exploded, a query is not.
func (s *schemaReadingSUT) forParameter(where, name, schema, components string) {
	explode := map[bool]string{true: "true", false: "false"}[where != "query"]
	s.forSpec(Route("parameters:\n  - { name: "+name+", in: "+where+", explode: "+explode+", schema: "+schema+" }\nresponses: {}\n") + components)
}

// forWebSocketMessage loads a WebSocket route whose one message, name, has
// the payload schema given, beside the shared schemas listed in schemas.
func (s *schemaReadingSUT) forWebSocketMessage(name, payload, schemas string) {
	s.forSpec(webSocketRoute(name, payload, schemas))
}

// webSocketRoute is a spec whose WebSocket route, GET /a, has one message,
// name, of the payload schema given, beside the shared schemas listed in
// schemas.
func webSocketRoute(name, payload, schemas string) string {
	return `openapi: 3.2.0
paths:
  /a:
    get:
      responses: { "101": { description: Up } }
      x-async-api:
        operations:
          ` + name + `: { action: receive, messages: [ { $ref: '#/components/x-async-api/messages/` + name + `' } ] }
components:
  x-async-api:
    messages:
      ` + name + `: { payload: { $ref: '#/components/schemas/Message' } }
  schemas:
    Message: ` + payload + "\n" + schemas
}

// BodyProblem is why a spec whose route takes a body of this schema is
// refused.
func (s *schemaReadingSUT) BodyProblem(mediaType, schema, components string) error {
	_, err := spec.Parse("test.yaml", []byte(bodyRoute(mediaType, schema)+components), s.newEngine)
	return err
}

// ParseTime is how long a spec whose route takes a body of this schema
// takes to read, whether it is refused or not.
func (s *schemaReadingSUT) ParseTime(mediaType, schema, components string) time.Duration {
	start := time.Now()
	_ = s.BodyProblem(mediaType, schema, components)
	return time.Since(start)
}

// Problem is why a spec is refused.
func (s *schemaReadingSUT) Problem(doc string) error {
	_, err := spec.Parse("test.yaml", []byte(doc), s.newEngine)
	return err
}

// WebSocketProblem is why a spec whose WebSocket route has one message,
// name, of the payload schema given, is refused.
func (s *schemaReadingSUT) WebSocketProblem(name, payload, schemas string) error {
	return s.Problem(webSocketRoute(name, payload, schemas))
}

// RedactedQuery is a query string as the record holds it.
func (s *schemaReadingSUT) RedactedQuery(rawQuery string) string {
	found := s.spec.Find(spec.Exchange{Method: "GET", EscapedPath: "/a"})
	return s.spec.Redact(found, spec.Call{Origin: "https://x", EscapedPath: "/a", RawQuery: rawQuery}).URLFull
}

func (s *schemaReadingSUT) send(e spec.Exchange) spec.Checked {
	e.Method, e.EscapedPath = "GET", "/a"
	if e.Header == nil {
		e.Header = http.Header{}
	}
	return s.spec.Check(e)
}

// ParameterFindings are what the check finds in a parameter sent as text.
func (s *schemaReadingSUT) ParameterFindings(where, name, sent string) string {
	e := spec.Exchange{Header: http.Header{}}
	switch where {
	case "query":
		e.RawQuery = name + "=" + sent
	case "header":
		e.Header.Set(name, sent)
	case "cookie":
		e.Header.Set("Cookie", sent)
	}
	return Written(s.send(e).Request)
}

// HeaderFindings are what the check finds in a header sent once for each
// value given.
func (s *schemaReadingSUT) HeaderFindings(name string, values ...string) string {
	return Written(s.send(spec.Exchange{Header: http.Header{name: values}}).Request)
}

// QueryFindings are what the check finds in a query string.
func (s *schemaReadingSUT) QueryFindings(rawQuery string) string {
	return Written(s.send(spec.Exchange{RawQuery: rawQuery}).Request)
}

func (s *schemaReadingSUT) ResponseHeaderFindings(name, value string) string {
	return Written(s.send(spec.Exchange{Status: 200, ResponseHeader: http.Header{name: {value}}}).Response)
}

func (s *schemaReadingSUT) sendBody(mediaType, body string) spec.Checked {
	return s.send(spec.Exchange{Header: http.Header{"Content-Type": {mediaType}}, Body: spec.Body{Data: []byte(body)}})
}

func (s *schemaReadingSUT) BodyFindings(mediaType, body string) string {
	return Written(s.sendBody(mediaType, body).Request)
}

// Copied are the marked fields the check copies from a body.
func (s *schemaReadingSUT) Copied(mediaType, body string) []spec.Field {
	return s.sendBody(mediaType, body).Copied
}

func (s *schemaReadingSUT) CopiedFromJSON(body string) []spec.Field {
	return s.Copied("application/json", body)
}

// IsFile says whether a multipart part is read as a file.
func (s *schemaReadingSUT) IsFile(part spec.FormPart) bool {
	isFile, readAsParts := s.spec.ReadAsFormParts(s.spec.Find(spec.Exchange{Method: "GET", EscapedPath: "/a"}), formContentType)
	Expect(readAsParts).WithOffset(1).To(BeTrue())
	return isFile(part)
}

// FormFindings are what the check finds in a form of these parts, each
// read as a file or as text as the spec says.
func (s *schemaReadingSUT) FormFindings(sent ...spec.FormPart) string {
	var parts spec.FormParts
	for _, p := range sent {
		if s.IsFile(p) {
			parts.Files = append(parts.Files, p)
		} else {
			parts.Text = append(parts.Text, p)
		}
	}
	return Written(s.send(spec.Exchange{Header: http.Header{"Content-Type": {formContentType}}, Body: spec.Body{Parts: &parts}}).Request)
}

// MessageName is the name the WebSocket route gives a message the vendor
// sends.
func (s *schemaReadingSUT) MessageName(message string) string {
	return s.spec.Find(spec.Exchange{Method: "GET", EscapedPath: "/a"}).Messages().Name(true, []byte(message)).Name
}

// Upload sends a form of these text parts and a file named jane-doe.pdf,
// and answers with the fields copied and the file name the record shows.
func (s *schemaReadingSUT) Upload(text ...spec.FormPart) (copied []spec.Field, fileName string) {
	parts := spec.FormParts{
		Text:  text,
		Files: []spec.FormPart{{Name: "file", FileName: "jane-doe.pdf", ContentType: "application/pdf", Size: 3}},
	}
	e := spec.Exchange{Method: "GET", EscapedPath: "/a", Header: http.Header{"Content-Type": {formContentType}}, Body: spec.Body{Parts: &parts}}
	checked := s.spec.Check(e)
	return checked.Copied, s.spec.RecordFiles(s.spec.Find(e), formContentType, parts.Files, checked.ShownFileNames)[0].FileName
}

// bodyRoute is a spec's start whose route takes a body of this schema.
func bodyRoute(mediaType, schema string) string {
	return Route("requestBody:\n  content:\n    " + mediaType + ":\n      schema: " + schema + "\nresponses: {}\n")
}

// idOrObjectLevels are shared schemas L0 to L<levels>, each level's fields
// x and y holding an id or the next level, through anyOf; the last level's
// field id has the schema last.
func idOrObjectLevels(levels int, last string) string {
	var b strings.Builder
	b.WriteString("components:\n  schemas:\n")
	for i := range levels {
		next := fmt.Sprintf("{ anyOf: [ { type: string }, { $ref: '#/components/schemas/L%d' } ] }", i+1)
		fmt.Fprintf(&b, "    L%d: { type: object, properties: { x: %s, y: %s } }\n", i, next, next)
	}
	fmt.Fprintf(&b, "    L%d: { type: object, properties: { id: %s } }\n", levels, last)
	return b.String()
}

// cutBodySUT is a spec loaded with the engine under test, checking
// requests whose body never went to the vendor whole, so the proxy's copy
// holds only its start.
type cutBodySUT struct {
	newEngine spec.NewEngine
	spec      *spec.Spec
}

// forRequiredJSONBody loads a route, GET /a, whose JSON body is required
// and must name an item.
func (s *cutBodySUT) forRequiredJSONBody() {
	var err error
	s.spec, err = spec.Parse("test.yaml", []byte(Route("requestBody:\n  required: true\n  content:\n    application/json:\n      schema: { type: object, required: [item] }\nresponses:\n  \"200\":\n    description: ok\n")), s.newEngine)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// CutRequest checks a request sent with this content type whose copy,
// data, is only the start of its body. It answers with the findings as
// written, and why part of the check was skipped.
func (s *cutBodySUT) CutRequest(contentType, data string) (findings, skipped string) {
	e := spec.Exchange{
		Method: "GET", EscapedPath: "/a",
		Header: http.Header{"Content-Type": {contentType}},
		Body:   spec.Body{Data: []byte(data), Unsent: true},
	}
	got := s.spec.CheckRequest(s.spec.Find(e), e)
	return Written(got.Request), got.Skipped
}
