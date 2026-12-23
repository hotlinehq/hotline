package specdiff_test

import (
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"hotline-control-plane/internal/specdiff"
	"hotline-control-plane/internal/specs"
)

var _ = Describe("Comparing two versions of a spec", func() {
	sut := new(diffSUT)

	DescribeTable("says what breaks a program that sends it, and one that reads it",
		func(old, now, sent, read string) {
			sut.forSchemas(old, now)
			Expect(sut.InRequest()).To(Equal(sent))
			Expect(sut.InAnswer()).To(Equal(read))
		},
		Entry("a type that takes more", "{type: integer}", "{type: number}", "the type changed", "BREAKING the type changed"),
		Entry("a type that takes less", "{type: [string, 'null']}", "{type: string}", "BREAKING the type changed", "the type changed"),
		Entry("another type", "{type: integer}", "{type: string}", "BREAKING the type changed", "BREAKING the type changed"),
		Entry("a type where there was none", "{}", "{type: string}", "BREAKING the type changed", "the type changed"),
		Entry("no type where there was one", "{type: string}", "{}", "the type changed", "BREAKING the type changed"),
		Entry("the same type in other words", "{type: number}", "{type: [integer, number]}", "the type is written differently", "the type is written differently"),
		Entry("the same type as a list", "{type: string}", "{type: [string]}", "", ""),
		Entry("null in OpenAPI 3.0 and 3.1", "{type: string, nullable: true}", "{type: [string, 'null']}", "", ""),

		Entry("fewer values", "{enum: [a, b]}", "{enum: [b]}", "BREAKING values are not allowed any more", "values are not allowed any more"),
		Entry("more values", "{const: a}", "{enum: [b, a]}", "more values are allowed", "BREAKING more values are allowed"),
		Entry("only some values", "{}", "{enum: [a]}", "BREAKING only some values are allowed now", "only some values are allowed now"),
		Entry("any value", "{const: a}", "{}", "any value is allowed now", "BREAKING any value is allowed now"),

		Entry("a new field", "{}", "{properties: {b: {}}}", "› b the field was added", "› b the field was added"),
		Entry("a new field that is required", "{}", "{properties: {b: {}}, required: [b]}", "BREAKING › b the field was added, and is required", "› b the field was added, and is required"),
		Entry("a field that is gone", "{properties: {b: {}}, required: [b]}", "{}", "BREAKING › b the field was removed", "BREAKING › b the field was removed"),
		Entry("a deprecated field that is gone", "{properties: {b: {deprecated: true}}}", "{}", "› b the field was removed, and was deprecated before", "› b the field was removed, and was deprecated before"),
		Entry("a field that is required now", "{properties: {b: {}}}", "{properties: {b: {}}, required: [b]}", "BREAKING › b the field is required now", "› b the field is required now"),
		Entry("a field that may be missing now", "{properties: {b: {}}, required: [b]}", "{properties: {b: {}}}", "› b the field may be missing now", "BREAKING › b the field may be missing now"),
		Entry("a field that is only required", "{}", "{required: [b]}", "BREAKING › b the field is required now", "› b the field is required now"),
		Entry("a field that only answers have", "{}", "{properties: {b: {readOnly: true}}, required: [b]}", "› b the field was added, and is required", "› b the field was added, and is required"),
		Entry("a field that only requests have is gone", "{properties: {b: {writeOnly: true}}}", "{}", "BREAKING › b the field was removed", "› b the field was removed"),
		Entry("a field that answers alone have now", "{properties: {b: {}}}", "{properties: {b: {readOnly: true}}}", "BREAKING › b readOnly changed", "› b readOnly changed"),

		Entry("a lower limit", "{maxLength: 10}", "{maxLength: 9}", "BREAKING maxLength changed", "maxLength changed"),
		Entry("a higher limit", "{maxLength: 9}", "{maxLength: 10}", "maxLength changed", "BREAKING maxLength changed"),
		Entry("a first limit", "{}", "{minimum: 1}", "BREAKING minimum changed", "minimum changed"),
		Entry("a limit that is gone", "{minimum: 1.5}", "{}", "minimum changed", "BREAKING minimum changed"),
		Entry("a lower least", "{minimum: 2}", "{minimum: 1}", "minimum changed", "BREAKING minimum changed"),
		Entry("the same limit", "{minimum: 2.0}", "{minimum: 2}", "", ""),
		Entry("the limits of OpenAPI 3.0", "{minimum: 2, exclusiveMinimum: true, maximum: 3, exclusiveMaximum: false}", "{exclusiveMinimum: 2, maximum: 3}", "", ""),
		Entry("a pattern", "{}", "{pattern: a}", "BREAKING pattern was added", "pattern was added"),
		Entry("no pattern", "{pattern: a}", "{}", "pattern was removed", "BREAKING pattern was removed"),
		Entry("another pattern", "{pattern: a}", "{pattern: b}", "BREAKING pattern changed", "BREAKING pattern changed"),
		Entry("items that may not be there twice", "{}", "{uniqueItems: true}", "BREAKING uniqueItems changed", "uniqueItems changed"),
		Entry("items that may be there twice", "{uniqueItems: true}", "{uniqueItems: false}", "uniqueItems changed", "BREAKING uniqueItems changed"),
		Entry("a no that was not said", "{}", "{uniqueItems: false}", "uniqueItems changed", "uniqueItems changed"),

		Entry("no other fields", "{}", "{additionalProperties: false}", "BREAKING › any other field it is not allowed now", "› any other field it is not allowed now"),
		Entry("other fields again", "{additionalProperties: false}", "{}", "› any other field it is allowed now", "BREAKING › any other field it is allowed now"),
		Entry("other fields, as a schema", "{additionalProperties: false}", "{additionalProperties: {type: string}}", "› any other field it is allowed now", "BREAKING › any other field it is allowed now"),
		Entry("other fields, said and not", "{}", "{additionalProperties: true}", "any other field was added", "any other field was added"),
		Entry("other fields of a type", "{additionalProperties: true}", "{additionalProperties: {type: string}}", "BREAKING › any other field the type changed", "› any other field the type changed"),
		Entry("other fields of any type", "{additionalProperties: {type: string}}", "{additionalProperties: true}", "› any other field the type changed", "BREAKING › any other field the type changed"),
		Entry("both nothing", "{additionalProperties: false}", "{additionalProperties: false}", "", ""),
		Entry("items of a type", "{}", "{items: {type: string}}", "BREAKING each item was added", "each item was added"),
		Entry("items of any type", "{items: {type: string}}", "{}", "each item was removed", "BREAKING each item was removed"),
		Entry("fields with a pattern", "{patternProperties: {a: {type: string}}}", "{patternProperties: {a: {type: integer}, b: {type: string}}}",
			"BREAKING each field named like b was added; BREAKING › each field named like a the type changed", "BREAKING › each field named like a the type changed; each field named like b was added"),

		Entry("one more part", "{allOf: [{title: a}]}", "{allOf: [{title: a}, {title: b}]}", "BREAKING part b was added", "part b was added"),
		Entry("one more choice", "{oneOf: [{title: a}]}", "{oneOf: [{title: b}, {title: a}]}", "choice b was added", "BREAKING choice b was added"),
		Entry("one choice less", "{anyOf: [{title: a}, {title: b}]}", "{anyOf: [{title: b}]}", "BREAKING choice a was removed", "choice a was removed"),
		Entry("first choices", "{}", "{anyOf: [{title: a}]}", "BREAKING anyOf was added", "anyOf was added"),
		Entry("another choice with a name", "{anyOf: [{title: a}]}", "{anyOf: [{title: b}]}", "BREAKING choice a was removed; choice b was added", "BREAKING choice b was added; choice a was removed"),
		Entry("choices without a name", "{anyOf: [{type: string}, {type: integer}]}", "{anyOf: [{type: integer}, {type: boolean}]}", "BREAKING › choice 2 the type changed", "BREAKING › choice 2 the type changed"),
		Entry("the first of the items", "{prefixItems: [{type: string}, {}]}", "{prefixItems: [{}]}", "item 2 was removed; › item 1 the type changed", "BREAKING item 2 was removed; BREAKING › item 1 the type changed"),
		Entry("more that is not allowed", "{not: {type: integer}}", "{not: {type: number}}", "BREAKING › what is not allowed the type changed", "› what is not allowed the type changed"),
		Entry("a condition", "{if: {minimum: 2}}", "{if: {minimum: 1}}", "BREAKING › if minimum changed", "BREAKING › if minimum changed"),

		Entry("a field that programs may send now, and have to", "{properties: {b: {readOnly: true}}, required: [b]}", "{properties: {b: {}}, required: [b]}",
			"BREAKING › b the field is required now; › b readOnly changed", "› b readOnly changed; › b the field is required now"),
		Entry("a field that answers no longer have", "{properties: {b: {}}}", "{properties: {b: {writeOnly: true}}}", "› b writeOnly changed", "BREAKING › b writeOnly changed"),
		Entry("the same number with one more digit", "{multipleOf: 0.10}", "{multipleOf: 0.1}", "", ""),
		Entry("a limit that says nothing", "{}", "{minLength: 0}", "minLength changed", "minLength changed"),
		Entry("a choice that gets a name", "{oneOf: [{type: string}, {type: integer}]}", "{oneOf: [{type: integer}, {title: Text, type: string}]}", "› choice Text title was added", "› choice Text title was added"),
		Entry("other values beside the one that counts", "{const: a, enum: [a, b]}", "{const: a, enum: [a, c]}", "enum changed", "enum changed"),
		Entry("values of which one has parts", "{enum: [{a: 1}, b]}", "{enum: [b, {a: 2}]}", "BREAKING values are not allowed any more; more values are allowed", "BREAKING more values are allowed; values are not allowed any more"),
		Entry("fields that are no map and names that are no list", "{properties: 1, required: 1}", "{properties: 2, required: 2}", "properties changed; required changed", "properties changed; required changed"),

		Entry("null beside values", "{enum: [a], nullable: true}", "{enum: [a]}", "BREAKING values are not allowed any more", "values are not allowed any more"),
		Entry("null beside a shared part", "{allOf: [{title: a}], nullable: true}", "{allOf: [{title: a}]}", "BREAKING nullable changed", "nullable changed"),
		Entry("null as a choice", "{anyOf: [{type: string}], nullable: true}", "{anyOf: [{type: string}, {type: 'null'}]}", "", ""),
		Entry("a choice that takes what another takes", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number}]}",
			"BREAKING a value can fit two choices of oneOf now, and is refused; choice 2 was added", "BREAKING choice 2 was added; a value can fit two choices of oneOf now, and is refused"),
		Entry("one choice that names a type twice", "{oneOf: [{type: number}]}", "{oneOf: [{type: [number, integer, number]}]}", "› choice 1 the type is written differently", "› choice 1 the type is written differently"),
		Entry("a choice of numbers beside one of whole numbers", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: [number, integer], minimum: 1}]}",
			"BREAKING a value can fit two choices of oneOf now, and is refused; choice 2 was added", "BREAKING choice 2 was added; a value can fit two choices of oneOf now, and is refused"),
		Entry("a choice of numbers of a format", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number, format: double, default: 1, x-note: a}]}",
			"BREAKING a value can fit two choices of oneOf now, and is refused; choice 2 was added", "BREAKING choice 2 was added; a value can fit two choices of oneOf now, and is refused"),
		Entry("a choice of numbers with one limit", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number, minimum: 0}]}",
			"BREAKING a value can fit two choices of oneOf now, and is refused; choice 2 was added", "BREAKING choice 2 was added; a value can fit two choices of oneOf now, and is refused"),
		Entry("a choice of numbers with limits far apart", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number, minimum: 0, exclusiveMaximum: 100}]}",
			"BREAKING a value can fit two choices of oneOf now, and is refused; choice 2 was added", "BREAKING choice 2 was added; a value can fit two choices of oneOf now, and is refused"),
		Entry("a choice of numbers that says more", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number, enum: [0.5]}]}",
			"choice 2 was added", "BREAKING choice 2 was added"),
		Entry("a choice of numbers from 0 to 1", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number, minimum: 0, maximum: 1}]}",
			"BREAKING a value can fit two choices of oneOf now, and is refused; choice 2 was added", "BREAKING choice 2 was added; a value can fit two choices of oneOf now, and is refused"),
		Entry("a choice of numbers that is one whole number", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number, minimum: 2, maximum: 2}]}",
			"BREAKING a value can fit two choices of oneOf now, and is refused; choice 2 was added", "BREAKING choice 2 was added; a value can fit two choices of oneOf now, and is refused"),
		Entry("a choice of numbers up to a whole one", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number, exclusiveMinimum: 0, maximum: 1}]}",
			"BREAKING a value can fit two choices of oneOf now, and is refused; choice 2 was added", "BREAKING choice 2 was added; a value can fit two choices of oneOf now, and is refused"),
		Entry("a choice of numbers from a whole one", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number, minimum: 0, exclusiveMaximum: 1}]}",
			"BREAKING a value can fit two choices of oneOf now, and is refused; choice 2 was added", "BREAKING choice 2 was added; a value can fit two choices of oneOf now, and is refused"),
		Entry("a choice of numbers between two whole ones", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number, minimum: 0.2, maximum: 0.8}]}",
			"choice 2 was added", "BREAKING choice 2 was added"),
		Entry("a choice of numbers that names whole ones and has none", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: [number, integer], exclusiveMinimum: 0, exclusiveMaximum: 1}]}",
			"choice 2 was added", "BREAKING choice 2 was added"),
		Entry("a choice of numbers that has no whole one", "{oneOf: [{type: integer}]}", "{oneOf: [{type: integer}, {type: number, exclusiveMinimum: 0, exclusiveMaximum: 1}]}",
			"choice 2 was added", "BREAKING choice 2 was added"),
		Entry("a choice that now takes what another takes", "{oneOf: [{type: integer, minimum: 1}, {type: string}]}", "{oneOf: [{type: integer, minimum: 1}, {type: [string, integer]}]}",
			"BREAKING a value can fit two choices of oneOf now, and is refused; › choice 2 the type changed", "BREAKING › choice 2 the type changed; a value can fit two choices of oneOf now, and is refused"),
		Entry("a large limit", "{maximum: 9007199254740993}", "{maximum: 9007199254740992}", "BREAKING maximum changed", "maximum changed"),
		Entry("a limit that is no number", "{maximum: a}", "{maximum: 1}", "maximum changed", "BREAKING maximum changed"),
		Entry("a new field that had to be another type before", "{additionalProperties: {type: string}}", "{additionalProperties: {type: string}, properties: {b: {type: integer}}}",
			"BREAKING › b the type changed; › b the field was added", "BREAKING › b the type changed; › b the field was added"),

		Entry("a description", "{description: a}", "{description: b}", "description changed", "description changed"),
		Entry("an example", "{example: {a: {b: 1, c: 2}}}", "{example: {a: {b: 1, c: 3}}}", "example changed, first at a.c", "example changed, first at a.c"),
		Entry("a word nobody knows", "{}", "{x-new: {a: 1}}", "x-new was added", "x-new was added"),
		Entry("a part that is no longer what it was", "{properties: 1, oneOf: {}, required: 2}", "{properties: 1, oneOf: [], required: 2}", "oneOf changed", "oneOf changed"),
	)

	It("tells a change of a shared part once, with the calls that use it", func() {
		sut.forFiles(sample, strings.ReplaceAll(sample, "amount: {type: integer}", "amount: {type: string}"))
		Expect(sut.all).To(ConsistOf(specs.Difference{
			Kind: specs.Changed, IsBreaking: true, Place: "schema Money › amount", Text: "the type changed", Before: "integer", After: "string",
			Calls: []string{"GET /orders/{id}", "POST /orders"},
		}))
	})

	DescribeTable("says what changed around the calls",
		func(from, to string, told ...string) {
			sut.forFiles(sample, strings.ReplaceAll(sample, from, to))
			Expect(sut.Told()).To(Equal(told))
		},
		Entry("a call that is gone", "    get:\n", "    head:\n", "BREAKING the call was removed [GET /orders/{id}]", "the call was added [HEAD /orders/{id}]"),
		Entry("a parameter that is required", "in: query", "in: query, required: true", "BREAKING query parameter limit required changed [GET /orders/{id}]"),
		Entry("another parameter", "name: limit", "name: most", "BREAKING the query parameter limit was removed [GET /orders/{id}]", "the query parameter most was added [GET /orders/{id}]"),
		Entry("a request that is required", "required: false", "required: true", "BREAKING request body required changed [POST /orders]"),
		Entry("another content type", "text/csv", "text/plain", "BREAKING answer 200 content type text/csv was removed [GET /orders/{id}]", "answer 200 content type text/plain was added [GET /orders/{id}]"),
		Entry("another answer", "'201'", "'202'", "BREAKING answer 201 was removed [POST /orders]", "answer 202 was added [POST /orders]"),
		Entry("another error", "'404'", "'410'", "answer 404 was removed [GET /orders/{id}]", "answer 410 was added [GET /orders/{id}]"),
		Entry("a header that is gone", "X-Left", "X-Rest", "BREAKING answer 200 header X-Left was removed [GET /orders/{id}]", "answer 200 header X-Rest was added [GET /orders/{id}]"),
		Entry("a shared part with another name", "Money", "Price",
			"the shared schema Money was removed []", "the shared schema Price was added []", "schema Order › price it is another shared part now [GET /orders/{id}, POST /orders]"),
		Entry("a shared part that is written out", "price: {$ref: '#/components/schemas/Money', description: in all}", "price: {properties: {amount: {type: string}}, description: in all, allOf: [{title: base}], not: {required: [no]}}",
			"BREAKING schema Order › price › amount the type changed [GET /orders/{id}, POST /orders]", "schema Order › price it is no shared part now [GET /orders/{id}, POST /orders]"),
		Entry("a login", "security: [{key: []}]", "security: [{key: []}, {}]", "no login is needed now [GET /orders/{id}, PATCH /stream, POST /orders]"),
		Entry("one more permission", "{key: []}", "{key: [write]}",
			"BREAKING a way to log in was removed [GET /orders/{id}, PATCH /stream, POST /orders]", "a way to log in was added [GET /orders/{id}, PATCH /stream, POST /orders]"),
		Entry("another key to log in with", "name: X-Key", "name: X-Token", "BREAKING login key name changed [GET /orders/{id}, PATCH /stream, POST /orders]"),
		Entry("another server", "https://api.example", "https://api2.example",
			"server https://api.example was removed [GET /orders/{id}, PATCH /stream, POST /orders]", "server https://api2.example was added [GET /orders/{id}, PATCH /stream, POST /orders]"),
		Entry("what the vendor sends to a callback", "done: {type: boolean}", "done: {type: string}", "BREAKING callback paid POST › request body › content type application/json › done the type changed [POST /orders]"),
		Entry("more in what the vendor sends to a callback", "done: {type: boolean}", "done: {type: boolean}, more: {}", "callback paid POST › request body › content type application/json › more the field was added [POST /orders]"),
		Entry("a message", "tick: {const: tick}", "tick: {const: tock}", "BREAKING schema Tick › tick more values are allowed [PATCH /stream]", "schema Tick › tick values are not allowed any more [PATCH /stream]"),
		Entry("the title of the file", "title: Shop", "title: Store", "about the API title changed []"),
	)

	It("knows a call again when a value in its path has another name", func() {
		sut.forFiles(sample, strings.NewReplacer("{id}", "{order}", "name: id", "name: order").Replace(sample))
		Expect(sut.Told()).To(Equal([]string{"the names of values in the path changed [GET /orders/{order}]", "path parameter order name changed [GET /orders/{order}]"}))
	})

	It("needs no login when it stops to say so", func() {
		sut.forFiles(sample, strings.ReplaceAll(sample, "security: [{key: []}]\n", ""))
		Expect(sut.Told()).To(Equal([]string{"a way to log in was removed [GET /orders/{id}, PATCH /stream, POST /orders]", "no login is needed now [GET /orders/{id}, PATCH /stream, POST /orders]"}))
		sut.forFiles(strings.ReplaceAll(sample, "security: [{key: []}]\n", ""), sample)
		Expect(sut.Told()).To(Equal([]string{"BREAKING a login is needed now [GET /orders/{id}, PATCH /stream, POST /orders]", "a way to log in was added [GET /orders/{id}, PATCH /stream, POST /orders]"}))
	})

	It("compares AsyncAPI files, and knows who sends a message", func() {
		sut.forFiles(async, async)
		Expect(sut.Told()).To(BeEmpty())
		sut.forFiles(async, strings.ReplaceAll(async, "{type: object}", "{type: object, required: [a]}"))
		Expect(sut.Told()).To(Equal([]string{"BREAKING message ask › a the field is required now [operation onAsk]", "message tell › a the field is required now [operation onAsk, operation onTell]"}))
	})

	It("tells of another address of a channel", func() {
		sut.forFiles(async, strings.ReplaceAll(async, "address: /chat", "address: /talk"))
		Expect(sut.Told()).To(Equal([]string{"BREAKING channel chat address changed [operation onAsk, operation onTell]"}))
	})

	DescribeTable("leaves out nothing: whatever is changed in a file, there is a difference",
		func(file string) {
			Expect(sut.Untold(file)).To(BeEmpty())
		},
		Entry("OpenAPI", sample),
		Entry("AsyncAPI", async),
	)

	DescribeTable("compares what is written in less usual ways",
		func(old, now string, told ...string) {
			sut.forFiles("openapi: 3.1.0\n"+old, "openapi: 3.1.0\n"+now)
			Expect(sut.Told()).To(Equal(told))
		},
		Entry("a call by a method of the vendor's own", "paths: {/a: {additionalOperations: {COPY: {responses: {}}}}}", "paths: {/a: {}}", "BREAKING the call was removed [COPY /a]"),
		Entry("a path that is gone, and one that is new", "paths: {/a: {get: {}}}", "paths: {/b: {get: {}}}", "BREAKING the call was removed [GET /a]", "the call was added [GET /b]"),
		Entry("what a vendor adds to the paths", "paths: {x-a: 1}", "paths: {x-a: 2}", "x-a changed []"),
		Entry("a new path beside one like it", "paths: {'/a/{b}': {get: {}}}", "paths: {'/a/{b}': {get: {}}, '/a/{c}': {get: {}}}", "the call was added [GET /a/{c}]"),
		Entry("a request body", "paths: {/a: {put: {}}}", "paths: {/a: {put: {requestBody: {required: true}}}}", "BREAKING a request body is required now [PUT /a]", "request body was added [PUT /a]"),
		Entry("a new parameter that is required", "paths: {/a: {get: {}}}", "paths: {/a: {get: {parameters: [{name: b, in: query, required: true}]}}}", "BREAKING the query parameter b was added [GET /a]"),
		Entry("two logins together", "paths: {/a: {get: {security: [{b: [], a: []}]}}}", "paths: {/a: {get: {security: [{a: [], b: []}]}}}"),
		Entry("a callback that is gone", "paths: {/a: {get: {callbacks: {b: {}}}}}", "paths: {/a: {get: {}}}", "BREAKING callback b was removed [GET /a]"),
		Entry("a reference into a list", "paths: {/a: {get: {parameters: [{name: b, in: query}]}}, /c: {get: {parameters: [{$ref: '#/paths/~1a/get/parameters/0'}]}}}",
			"paths: {/a: {get: {parameters: [{name: b, in: query, style: form}]}}, /c: {get: {parameters: [{$ref: '#/paths/~1a/get/parameters/0'}]}}}",
			"BREAKING parameter 0 style was added [GET /c]", "BREAKING query parameter b style was added [GET /a]"),
		Entry("references to no place in a list", "paths: {/a: {get: {parameters: [{$ref: '#/tags/1'}, {$ref: '#/tags/b'}]}}}\ntags: []", "paths: {/a: {get: {}}}\ntags: []", "BREAKING the parameter was removed [GET /a]"),
		Entry("shared parts that are no map", "components: {schemas: 1, examples: {a: 1}}", "components: {schemas: 2, examples: {a: 2}}", "schemas changed []", "example a it changed []"),
		Entry("a shared schema with a short name", "components: {schemas: {a: {$ref: '#b'}}}", "components: {schemas: {a: {$ref: '#c'}}}", "schema a it is another shared part now []"),
		Entry("a part that is shared now", "paths: {/a: {get: {responses: {'200': {description: a}}}}}", "paths: {/a: {get: {responses: {'200': {$ref: '#/components/x-own/ok'}}}}}\ncomponents: {x-own: {ok: {description: b}}}",
			"x-own was added []", "answer 200 description changed [GET /a]", "answer 200 it is a shared part now [GET /a]"),
		Entry("headers that are no map", "paths: {/a: {get: {responses: {'200': {headers: 1}}}}}", "paths: {/a: {get: {responses: {'200': {headers: {}}}}}}", "answer 200 headers changed [GET /a]"),
		Entry("both ways to write servers", "servers: {}", "servers: [{url: a}]", "servers changed []"),
	)

	DescribeTable("tells what breaks and what does not, where it is easy to get wrong",
		func(old, now string, told ...string) {
			sut.forFiles("openapi: 3.0.0\n"+old, "openapi: 3.1.0\n"+now)
			// The one thing more is the version of OpenAPI.
			Expect(sut.Told()).To(ConsistOf(append([]string{"openapi changed []"}, told...)))
		},
		Entry("a webhook that sends one more header", "webhooks: {a: {post: {}}}", "webhooks: {a: {post: {parameters: [{in: header, name: X, required: true}]}}}", "the header parameter X was added [webhook a POST]"),
		Entry("a webhook that sends one header less", "webhooks: {a: {post: {parameters: [{in: header, name: X}]}}}", "webhooks: {a: {post: {}}}", "BREAKING the header parameter X was removed [webhook a POST]"),
		Entry("permissions of a login", "security: [{o: []}]\npaths: {/a: {get: {}}}\ncomponents: {securitySchemes: {o: {flows: {implicit: {authorizationUrl: a, scopes: {r: read, w: write}}}}}}",
			"security: [{o: []}]\npaths: {/a: {get: {}}}\ncomponents: {securitySchemes: {o: {flows: {implicit: {authorizationUrl: b, scopes: {r: reads, x: other}}}}}}",
			"BREAKING login o › flows › implicit authorizationUrl changed [GET /a]", "BREAKING login o › flows › implicit permission w was removed [GET /a]",
			"login o › flows › implicit permission r changed [GET /a]", "login o › flows › implicit permission x was added [GET /a]"),
		Entry("a reference with signs that are written as numbers", "paths: {/a: {get: {responses: {'200': {content: {b: {schema: {$ref: '#/components/schemas/L%3CU%3E'}}}}}}}}\ncomponents: {schemas: {L<U>: {type: string}}}",
			"paths: {/a: {get: {responses: {'200': {content: {b: {schema: {$ref: '#/components/schemas/L%3CU%3E'}}}}}}}}\ncomponents: {schemas: {L<U>: {type: integer}}}", "BREAKING schema L<U> the type changed [GET /a]"),
		Entry("a path without calls", "paths: {}", "paths: {/a: {summary: b}}", "path /a was added []"),
		Entry("a shared path that nothing uses", "components: {pathItems: {a: {get: {summary: b}}}}", "components: {pathItems: {a: {get: {summary: c}}}}", "path a GET summary changed []"),
		Entry("a shared path that is used", "paths: {/b: {$ref: '#/components/pathItems/a'}}\ncomponents: {pathItems: {a: {get: {summary: b}}}}", "paths: {/b: {$ref: '#/components/pathItems/a'}}\ncomponents: {pathItems: {a: {get: {summary: c}}}}", "summary changed [GET /b]"),
		Entry("shared parts that are no map at all", "components: 1", "components: 2", "components changed []"),
		Entry("a reference to a schema that allows nothing", "paths: {/a: {put: {requestBody: {content: {b: {schema: {}}}}}}}\ncomponents: {schemas: {no: false}}", "paths: {/a: {put: {requestBody: {content: {b: {schema: {$ref: '#/components/schemas/no'}}}}}}}\ncomponents: {schemas: {no: false}}",
			"BREAKING request body › content type b it is not allowed now [PUT /a]", "request body › content type b it is a shared part now [PUT /a]"),
		Entry("a reference to a schema that allows everything", "components: {schemas: {yes: true, a: {type: string}}}", "components: {schemas: {yes: true, a: {$ref: '#/components/schemas/yes', type: string}}}", "schema a it is a shared part now []"),
		Entry("null that is not allowed", "components: {schemas: {a: {type: string, nullable: false}}}", "components: {schemas: {a: {type: string}}}"),
	)

	It("ends with schemas that hold themselves in different ways", func() {
		once := "components: {schemas: {A: {properties: {a: {properties: {a: {$ref: '#/components/schemas/A'}}}}}}}"
		other := "components: {schemas: {A: {properties: {a: {$ref: '#/components/schemas/B'}}}, B: {properties: {a: {properties: {a: {$ref: '#/components/schemas/B'}}}}}}}"
		sut.forFiles(once, other)
		Expect(sut.Told()).To(ContainElement("schema A › a it is a shared part now []"))
		sut.forFiles(other, once)
		Expect(sut.Told()).To(ContainElement("schema A › a it is no shared part now []"))
	})

	It("counts all messages of a channel for an operation and a reply that list none", func() {
		old := `channels: {c: {messages: {m/1: {payload: {type: string}}}}, d: {messages: {n: {payload: {type: string}}}}}
operations: {o: {action: send, channel: {$ref: '#/channels/c'}, reply: {channel: {$ref: '#/channels/d'}}}}`
		sut.forFiles(old, strings.ReplaceAll(old, "string", "integer"))
		Expect(sut.Told()).To(Equal([]string{"BREAKING message m/1 the type changed [operation o]", "BREAKING message n the type changed [operation o]"}))

		sut.forFiles(old, strings.ReplaceAll(old, "{action: send,", "{action: send, messages: [{$ref: '#/channels/c/messages/m~11'}],"))
		Expect(sut.Told()).To(Equal([]string{"whether it lists its messages changed [operation o]"}))
		sut.forFiles(old, strings.ReplaceAll(old, "n: {payload: {type: string}}", ""))
		Expect(sut.Told()).To(Equal([]string{"BREAKING reply message n was removed [operation o]", "channel d message n was removed []"}))
		sut.forFiles("channels: {c: {messages: 1}}", "channels: {c: {messages: 2}}")
		Expect(sut.Told()).To(Equal([]string{"channel c messages changed []"}))
	})

	It("tells of logins of AsyncAPI", func() {
		open := "servers: {s: {host: a}}\noperations: {o: {action: send}}\ncomponents: {securitySchemes: {k: {type: http}, l: {type: http}}}"
		closed := strings.NewReplacer("host: a", "host: a, security: [{$ref: '#/components/securitySchemes/k'}]", "send", "send, security: [{$ref: '#/components/securitySchemes/k'}]").Replace(open)
		sut.forFiles(open, closed)
		Expect(sut.Told()).To(Equal([]string{"BREAKING login k was added [operation o]", "BREAKING server s login k was added []"}))
		sut.forFiles(closed, open)
		Expect(sut.Told()).To(Equal([]string{"login k was removed [operation o]", "server s login k was removed []"}))
		sut.forFiles(closed, strings.ReplaceAll(closed, "'#/components/securitySchemes/k'", "'#/components/securitySchemes/l'"))
		Expect(sut.Told()).To(Equal([]string{"BREAKING login k was removed [operation o]", "BREAKING server s login k was removed []", "login l was added [operation o]", "server s login l was added []"}))
	})

	It("tells of operations of AsyncAPI that come and go, and of who sends", func() {
		sut.forFiles(async, strings.ReplaceAll(async, "onAsk:", "onQuestion:"))
		Expect(sut.Told()).To(Equal([]string{"BREAKING the operation was removed [operation onAsk]", "the operation was added [operation onQuestion]"}))
	})

	It("tells what changed in messages that no call has", func() {
		old := "openapi: 3.1.0\ncomponents: {x-async-api: {operations: {a: {action: send, messages: []}}}}"
		sut.forFiles(old, strings.ReplaceAll(old, "send", "receive"))
		Expect(sut.Told()).To(Equal([]string{"operation a action changed []"}))
	})

	It("compares no files that are too large", func() {
		large := []byte("a: " + strings.Repeat("a", 26<<20))
		_, err := specdiff.Compare(large, large)
		Expect(err).To(MatchError(ContainSubstring("too much")))
	})

	It("tells of two changes in a deep place, and leaves out the middle of where it is", func() {
		deep := func(kind string) string {
			schema := "{properties: {a: {type: " + kind + "}, b: {type: " + kind + "}}}"
			for range 12 {
				schema = "{properties: {" + strings.Repeat("ä", 40) + ": " + schema + "}}"
			}
			return "components: {schemas: {deep: " + schema + "}}"
		}
		sut.forFiles(deep("string"), deep("integer"))
		Expect(sut.Told()).To(HaveExactElements(MatchRegexp("^schema deep › ä.* … .*ä › a the type changed"), MatchRegexp("ä › b the type changed")))
	})

	It("follows references on the way to a place", func() {
		old := `channels: {c: {$ref: '#/components/channels/C'}}
operations: {o: {action: send, channel: {$ref: '#/channels/c'}}}
components: {channels: {C: {messages: {m: {payload: {type: string}}}}, D: {$ref: '#/components/channels/D/x'}}, messages: {l: {$ref: '#/components/channels/D/messages/m'}}}`
		sut.forFiles(old, strings.ReplaceAll(old, "string", "integer"))
		Expect(sut.Told()).To(Equal([]string{"BREAKING message m the type changed [operation o]"}))
	})

	DescribeTable("ends soon with a file made to take long",
		func(ctx SpecContext, head string, line func(n int) string, count int, tail string) {
			file := sut.Long(head, line, count, tail)
			Expect(sut.Refusal(file, strings.ReplaceAll(file, "old", "new"))).To(Or(BeNil(), MatchError(ContainSubstring("too much"))))
		},
		Entry("calls that all use the same shared parts", "openapi: 3.1.0\ncomponents: {schemas: {", func(n int) string {
			return fmt.Sprintf("s%d: {properties: {n: {$ref: '#/components/schemas/s%d'}}, title: old}, ", n, (n+1)%6000)
		}, 6000, "}}\npaths: {/a: {additionalOperations: {"+manyCalls(6000)+"}}}\n", NodeTimeout(20*time.Second)),
		Entry("required fields that are nowhere", "components: {schemas: {a: {required: [", func(n int) string { return fmt.Sprintf("a%d, ", n) }, 80_000, "]}}}", NodeTimeout(20*time.Second)),
		Entry("choices with other names", "components: {schemas: {a: {oneOf: [", func(n int) string { return fmt.Sprintf("{title: old%d}, ", n) }, 16_000, "]}}}", NodeTimeout(20*time.Second)),
		Entry("choices without names", "components: {schemas: {a: {oneOf: [", func(n int) string { return fmt.Sprintf("{maximum: %d, pattern: old}, ", n) }, 16_000, "]}}}", NodeTimeout(20*time.Second)),
		Entry("values with parts", "components: {schemas: {a: {enum: [", func(n int) string { return fmt.Sprintf("{old: %d}, ", n) }, 16_000, "]}}}", NodeTimeout(20*time.Second)),
		Entry("choices that are all the same", "components: {schemas: {a: {oneOf: [", func(int) string { return "1, " }, 80_000, "]}}}", NodeTimeout(20*time.Second)),
		Entry("long references", "r: &r '#/"+strings.Repeat("a/", 500_000)+"'\ncomponents: {schemas: {", func(n int) string { return fmt.Sprintf("s%d: {properties: {a: {$ref: *r}}}, ", n) }, 5000, "}}", NodeTimeout(20*time.Second)),
		Entry("many logins for many calls", "openapi: 3.1.0\nsecurity: [", func(n int) string { return fmt.Sprintf("{old%d: []}, ", n) }, 10_000, "]\npaths: {/a: {additionalOperations: {"+manyCalls(2000)+"}}}\n", NodeTimeout(20*time.Second)),
		Entry("long values that are told many times", "l: &l '"+strings.Repeat("old😀", 1000)+"'\ncomponents: {schemas: {", func(n int) string { return fmt.Sprintf("s%d: {x-a%d: [*l]}, ", n, n) }, 200_000, "}}", NodeTimeout(20*time.Second)),
		Entry("one long text in many places", "a: &l "+strings.Repeat("old", 700_000)+"\ncomponents: {schemas: {", func(n int) string { return fmt.Sprintf("s%d: {description: *l}, ", n) }, 5000, "}}", NodeTimeout(20*time.Second)),
	)

	It("shows long values in part", func() {
		sut.forSchemas("{description: "+strings.Repeat("ä", 3000)+"}", "{description: b}")
		Expect(sut.all[0].Before).To(Equal(strings.Repeat("ä", 2000) + "…"))
	})

	DescribeTable("shows a value as JSON",
		func(value, shown string) {
			sut.forSchemas("{}", "{x-new: "+value+"}")
			Expect(sut.all[0].After).To(Equal(shown))
		},
		Entry("a map", "{a: [1, 1.5, yes, true, null, .inf]}", `{"a":[1,1.5,"yes",true,null,.inf]}`),
		Entry("a text", "a b", "a b"),
	)

	It("reads what YAML names with & and uses with * and <<", func() {
		sut.forSchemas("{x-a: &a {type: string, title: b}, properties: {b: {<<: *a, title: c}, d: {<<: [*a]}}}", "{x-a: {type: string, title: b}, properties: {b: {type: string, title: c}, d: {type: string, title: b}}}")
		Expect(sut.all).To(BeEmpty())
	})

	It("compares schemas that hold themselves, and references that lead nowhere", func() {
		round := "openapi: 3.1.0\ncomponents: {schemas: {A: {properties: {a: {$ref: '#/components/schemas/A'}}}, B: {$ref: '#/components/schemas/B'}, C: {items: {$ref: other.yaml}}}}\n"
		sut.forFiles(round, strings.ReplaceAll(strings.ReplaceAll(round, "{$ref: '#/components/schemas/B'}", "{type: string}"), "other.yaml", "more.yaml"))
		Expect(sut.Told()).To(Equal([]string{"schema B it is no shared part now []", "schema C › each item it is another shared part now []"}))
	})

	DescribeTable("refuses what it cannot compare",
		func(old, now, problem string) {
			Expect(sut.Refusal(old, now)).To(MatchError(ContainSubstring(problem)))
		},
		Entry("no YAML", "a: [", "a: 1", "no YAML"),
		Entry("a new one that is no YAML", "a: 1", "a: [", "no YAML"),
		Entry("a text", "a", "a: 1", "no YAML"),
		Entry("nothing", "", "a: 1", "no YAML"),
		Entry("one that is too deep", "a: "+strings.Repeat("[", 300)+strings.Repeat("]", 300), "a: 1", "too much"),
		Entry("one that holds itself", "a: &a {b: *a}", "a: 1", "too much"),
	)

	It("stops when small files get endless", func() {
		lists := sut.Doubling("a0: &a0 [1, 1]\n", "a%d: &a%d [*a%d, *a%d]\n")
		Expect(sut.Refusal(lists, lists)).To(MatchError(ContainSubstring("too much")))
		example := lists + "example: {z: {}, a: *a40}\n"
		Expect(sut.Refusal(example, example)).To(MatchError(ContainSubstring("too much")))
		schemas := sut.Doubling("components:\n  schemas:\n    a0: &a0 {type: string}\n", "    a%d: &a%d {properties: {b: *a%d, c: *a%d}}\n")
		Expect(sut.Refusal(schemas, schemas)).To(MatchError(ContainSubstring("too much")))
	})
})

func manyCalls(count int) string {
	var all strings.Builder
	for n := range count {
		fmt.Fprintf(&all, "M%d: {responses: {'200': {content: {a: {schema: {$ref: '#/components/schemas/s0'}}}}}}, ", n)
	}
	return all.String()
}

const sample = `openapi: 3.1.0
info: {title: Shop, version: '1', contact: {name: Eva}}
servers: [{url: 'https://api.example', description: live}]
security: [{key: []}]
tags: [{name: orders, description: All orders}]
externalDocs: {url: 'https://docs.example'}
x-more: {a: [1, 2]}
paths:
  /orders:
    summary: Many orders
    post:
      tags: [orders]
      operationId: make
      requestBody:
        required: false
        content: {application/json: {schema: {$ref: '#/components/schemas/Order'}, example: {id: 1}}}
      responses:
        '201': {description: made, content: {application/json: {schema: {$ref: '#/components/schemas/Order'}}}}
      callbacks:
        paid:
          '{$request.body#/url}':
            post:
              requestBody: {content: {application/json: {schema: {properties: {done: {type: boolean}}}}}}
              responses: {'200': {description: taken}}
  /orders/{id}:
    parameters: [{name: id, in: path, required: true, schema: {type: string}}]
    get:
      description: One order
      deprecated: false
      parameters: [{name: limit, in: query, schema: {type: integer, maximum: 10}}]
      responses:
        '200':
          description: found
          headers: {X-Left: {schema: {type: integer}, description: how many}}
          content: {application/json: {schema: {$ref: '#/components/schemas/Order'}}, text/csv: {}}
        '404': {$ref: '#/components/responses/None'}
  /stream:
    patch:
      responses: {'101': {description: open}}
      x-async-api: {operations: {ticks: {action: send, messages: [{$ref: '#/components/x-async-api/messages/tick'}]}}}
webhooks:
  sent: {post: {requestBody: {content: {application/json: {schema: {title: Sent}}}}, responses: {'200': {description: taken}}}}
components:
  securitySchemes: {key: {type: apiKey, in: header, name: X-Key, description: ours}}
  responses: {None: {description: none}}
  examples: {one: {value: 1}}
  schemas:
    Order:
      type: object
      description: What was ordered
      required: [id]
      additionalProperties: false
      properties:
        id: {type: string, minLength: 1, pattern: '^o', examples: [o1]}
        price: {$ref: '#/components/schemas/Money', description: in all}
        state: {enum: [open, sent], default: open}
        lines: {type: array, items: {type: object, properties: {of: {type: string}}}, uniqueItems: true}
        by: {oneOf: [{title: user, type: string}, {title: robot, type: integer}], discriminator: {propertyName: k}}
    Money: {properties: {amount: {type: integer}}, allOf: [{title: base}], not: {required: [no]}}
    Tick: {properties: {tick: {const: tick}}}
    Alone: {type: string}
  x-async-api: {messages: {tick: {payload: {$ref: '#/components/schemas/Tick'}, correlationId: {location: '$message.payload#/id'}}}}
`

const async = `asyncapi: 3.0.0
info: {title: Chat, version: '1'}
servers: {live: {host: chat.example, protocol: wss}}
channels:
  chat:
    address: /chat
    messages: {ask: {$ref: '#/components/messages/ask'}, tell: {$ref: '#/components/messages/tell'}}
operations:
  onAsk:
    action: receive
    channel: {$ref: '#/channels/chat'}
    messages: [{$ref: '#/channels/chat/messages/ask'}]
    reply: {messages: [{$ref: '#/channels/chat/messages/tell'}]}
  onTell:
    action: send
    channel: {$ref: '#/channels/chat'}
    messages: [{$ref: '#/channels/chat/messages/tell'}]
components:
  messages:
    ask: {payload: {type: object}, contentType: application/json}
    tell: {payload: {type: object}, summary: It tells}
`

// diffSUT compares two versions of a spec.
type diffSUT struct {
	all []specs.Difference
}

func (s *diffSUT) forFiles(old, now string) {
	all, err := specdiff.Compare([]byte(old), []byte(now))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.all = all
}

// Refusal is why two files cannot be compared, nil when they can.
func (s *diffSUT) Refusal(old, now string) error {
	_, err := specdiff.Compare([]byte(old), []byte(now))
	return err
}

// Doubling is a file of 40 lines, each of which has the one before twice.
func (s *diffSUT) Doubling(head, line string) string {
	return s.Long(head, func(n int) string { return fmt.Sprintf(line, n+1, n+1, n, n) }, 40, "")
}

func (s *diffSUT) Long(head string, line func(n int) string, count int, tail string) string {
	var file strings.Builder
	file.WriteString(head)
	for n := range count {
		file.WriteString(line(n))
	}
	file.WriteString(tail)
	return file.String()
}

// forSchemas has a call that sends a schema, and one that answers with it.
func (s *diffSUT) forSchemas(old, now string) {
	file := func(version, schema string) string {
		return fmt.Sprintf(`openapi: %s
paths:
  /sent: {put: {requestBody: {content: {a: {schema: %s}}}, responses: {}}}
  /read: {get: {responses: {'200': {content: {a: {schema: %s}}}}}}
`, version, schema, schema)
	}
	before, err := specdiff.Compare([]byte(file("3.0.0", old)), []byte(file("3.0.0", now)))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.all = before
	if strings.Contains(old, "nullable") || strings.Contains(old, "exclusive") {
		s.forFiles(file("3.0.0", old), file("3.0.0", now))
	}
}

// InRequest is what is told of the schema that is sent.
func (s *diffSUT) InRequest() string { return s.under("request body › content type a", "PUT /sent") }

// InAnswer is what is told of the schema that is read.
func (s *diffSUT) InAnswer() string { return s.under("answer 200 › content type a", "GET /read") }

func (s *diffSUT) under(place, call string) string {
	var told []string
	for _, one := range s.all {
		if rest, is := strings.CutPrefix(one.Place, place); is && one.Calls[0] == call {
			told = append(told, lineOf(one, rest, ""))
		}
	}
	return strings.Join(told, "; ")
}

// Told are the changes as lines.
func (s *diffSUT) Told() []string {
	told := []string{}
	for _, one := range s.all {
		told = append(told, lineOf(one, one.Place, "["+strings.Join(one.Calls, ", ")+"]"))
	}
	return told
}

func lineOf(one specs.Difference, place, calls string) string {
	breaking := ""
	if one.IsBreaking {
		breaking = "BREAKING"
	}
	return strings.Join(strings.Fields(strings.Join([]string{breaking, place, one.Text, calls}, " ")), " ")
}

// Untold changes each value in a file, and leaves out each part, one at a time, and gives
// what of it is not told.
func (s *diffSUT) Untold(file string) []string {
	var untold []string
	try := func(document *yaml.Node, what string) {
		now, err := yaml.Marshal(document)
		Expect(err).NotTo(HaveOccurred())
		s.forFiles(file, string(now))
		if len(s.all) == 0 {
			untold = append(untold, what)
		}
	}
	var document yaml.Node
	Expect(yaml.Unmarshal([]byte(file), &document)).To(Succeed())
	var visit func(node *yaml.Node, path string)
	visit = func(node *yaml.Node, path string) {
		step := map[yaml.Kind]int{yaml.MappingNode: 2, yaml.SequenceNode: 1}[node.Kind]
		if step == 0 {
			if node.Kind == yaml.ScalarNode {
				was := *node
				*node = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "quite another"}
				try(&document, path)
				*node = was
			}
			return
		}
		all := node.Content
		for i := 0; i < len(all); i += step {
			name := fmt.Sprintf("%s/%s", path, all[i].Value)
			node.Content = append(append([]*yaml.Node{}, all[:i]...), all[i+step:]...)
			try(&document, "without "+name)
			node.Content = all
			visit(all[i+step-1], name)
		}
	}
	visit(document.Content[0], "")
	return untold
}
