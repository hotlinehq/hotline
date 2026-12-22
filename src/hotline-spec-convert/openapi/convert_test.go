package openapi_test

import (
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/openapi"
)

var _ = Describe("Converting an older OpenAPI file to 3.2", func() {
	var sut openapiSUT

	DescribeTable("changes the version of a file, and nothing else in one without old keywords",
		func(old string) {
			sut.forFile("openapi: " + old + "\ninfo: {title: Shop, version: '1'} # ours\npaths: {}\n")

			Expect(sut.Converted()).To(Equal("openapi: 3.2.0\ninfo: {title: Shop, version: '1'} # ours\npaths: {}\n"))
			Expect(sut.Changes()).To(Equal([]string{"the version is 3.2.0, and was " + old}))
		},
		Entry(nil, "3.0.3"), Entry(nil, "3.1.0"), Entry("written as a number", "3.0"), Entry(nil, "3.1"),
	)

	DescribeTable("leaves a file alone that needs nothing, or that it does not know",
		func(file string) {
			sut.forFile(file)

			Expect(sut.Untouched()).To(BeTrue())
		},
		Entry("3.2 already, whatever is in it", "openapi: 3.2.0\ncomponents: {schemas: {a: {type: string, nullable: true}}}\n"),
		Entry("a version that is not out yet", "openapi: 3.10.0\n"),
		Entry("no version", "info: {}\n"),
		Entry("a list", "- openapi\n"),
		Entry("nothing", ""),
		Entry("no YAML and no JSON", "openapi: [3.0.0"),
		Entry("JSON that is no YAML even when written plainly", `{"openapi":"3.0.0","openapi":"\ud83d\ude00"}`),
		Entry("JSON with a character YAML never takes", `{"openapi":"3.0.0","a":"\ud83d\ude00","b":"`+"\x7f"+`"}`),
	)

	It("refuses Swagger 2.0", func() {
		sut.forFile("swagger: '2.0'\n")

		Expect(sut.Refused()).To(MatchError(openapi.ErrSwagger))
	})

	DescribeTable("has a schema take null as 3.2 writes it",
		func(old, now, told string) {
			sut.forSchema("3.0.0", old)

			Expect(sut.Schema()).To(MatchYAML(now))
			Expect(sut.Changes()).To(ContainElement(HavePrefix(told)))
		},
		Entry("beside a type", "{type: string, maxLength: 3, nullable: true}", "{type: [string, 'null'], maxLength: 3}", "nullable: true: null"),
		Entry("written as YAML also takes it", "{type: string, nullable: True}", "{type: [string, 'null']}", "nullable: true: null"),
		Entry("beside types", "{type: [string], nullable: true}", "{type: [string, 'null']}", "nullable: true: null"),
		Entry("beside the type null", "{type: 'null', nullable: true}", "{type: ['null']}", "nullable: true: null"),
		Entry("with a list of values, which gets null too", "{type: string, enum: [a], nullable: true}", "{type: [string, 'null'], enum: [a, null]}", "nullable: true: null"),
		Entry("with null in the list already", "{enum: [a, null], nullable: true}", "{enum: [a, null]}", "nullable: true: null"),
		Entry("with a choice, which gets one more", "{description: d, anyOf: [{type: string}], nullable: true}", "{description: d, anyOf: [{type: string}, {type: 'null'}]}", "nullable: true beside"),
		Entry("with a choice and a list of values", "{anyOf: [{minLength: 1}], enum: [a], nullable: true}", "{anyOf: [{minLength: 1}, {type: 'null'}], enum: [a, null]}", "nullable: true beside"),
		Entry("with one of several, as null may fit one already", "{oneOf: [{type: string}], discriminator: {propertyName: a}, nullable: true}", "{anyOf: [{oneOf: [{type: string}], discriminator: {propertyName: a}}, {type: 'null'}]}", "nullable: true beside"),
		Entry("with a type and parts, and what others may refer to stays", "{type: object, properties: {a: {}}, allOf: [{required: [a]}], nullable: true}",
			"{type: [object, 'null'], properties: {a: {}}, anyOf: [{allOf: [{required: [a]}]}, {type: 'null'}]}", "nullable: true beside"),
		Entry("beside a reference", "{$ref: '#/components/schemas/other', nullable: true}", "{anyOf: [{$ref: '#/components/schemas/other'}, {type: 'null'}]}", "nullable: true beside"),
		Entry("with what describes it left outside, marks too", "{allOf: [{type: string}], nullable: true, readOnly: true, x-hotline-redact: true, default: a}",
			"{readOnly: true, x-hotline-redact: true, default: a, anyOf: [{allOf: [{type: string}]}, {type: 'null'}]}", "nullable: true beside"),
		Entry("with a mark that needs the type beside it", "{$ref: '#/components/schemas/other', nullable: true, x-hotline-record: a}",
			"{anyOf: [{$ref: '#/components/schemas/other', x-hotline-record: a}, {type: 'null'}]}", "nullable: true beside"),
		Entry("when it takes everything already", "{description: anything, nullable: true}", "{description: anything}", "nullable that changes nothing"),
		Entry("not, when it says false", "{type: string, nullable: false}", "{type: string}", "nullable that changes nothing"),
	)

	It("lets null in for a 3.1 file too, where nullable has no meaning but vendors write it", func() {
		sut.forSchema("3.1.0", "{type: string, nullable: true}")

		Expect(sut.Schema()).To(MatchYAML("{type: [string, 'null']}"))
	})

	DescribeTable("writes a limit that is not allowed itself as a number",
		func(old, now string) {
			sut.forSchema("3.0.0", old)

			Expect(sut.Schema()).To(MatchYAML(now))
			Expect(sut.Changes()).To(ContainElement(HavePrefix("exclusiveMinimum or exclusiveMaximum")))
		},
		Entry(nil, "{minimum: 0, exclusiveMinimum: true}", "{exclusiveMinimum: 0}"),
		Entry(nil, "{maximum: 9, exclusiveMaximum: true}", "{exclusiveMaximum: 9}"),
		Entry("written as YAML also takes it", "{maximum: 9, exclusiveMaximum: TRUE}", "{exclusiveMaximum: 9}"),
		Entry("when the limit itself is allowed", "{minimum: 0, exclusiveMinimum: false}", "{minimum: 0}"),
		Entry("when there is no limit", "{type: integer, exclusiveMaximum: true}", "{type: integer}"),
	)

	It("leaves a limit that is a number", func() {
		sut.forSchema("3.1.0", "{exclusiveMinimum: 0}")

		Expect(sut.Schema()).To(MatchYAML("{exclusiveMinimum: 0}"))
	})

	It("leaves out what 3.0 ignores beside a reference, and 3.2 would not", func() {
		const old = "{$ref: '#/components/schemas/other', description: d, maxLength: 3, minLength: 1}"
		sut.forSchema("3.0.0", old)
		Expect(sut.Schema()).To(MatchYAML("{$ref: '#/components/schemas/other', description: d}"))
		Expect(sut.Changes()).To(ContainElement("keywords beside a $ref, which OpenAPI 3.0 ignores: left out (1 place)"))

		sut.forSchema("3.1.0", old)
		Expect(sut.Schema()).To(MatchYAML(old))
	})

	It("refuses a nullable that is neither true nor false, and says each place", func() {
		sut.forFile("openapi: 3.0.0\ncomponents:\n  schemas:\n    a: {type: string, nullable: maybe}\n    b: {type: string, nullable: 1}\n")

		Expect(sut.Refused()).To(And(MatchError(openapi.ErrUnclear), MatchError(ContainSubstring(`line 4: nullable is "maybe"`)), MatchError(ContainSubstring(`line 5: nullable is "1"`))))
	})

	DescribeTable("finds the schemas wherever a file has them",
		func(old, now string) {
			sut.forFile("openapi: 3.0.0\n" + strings.ReplaceAll(old, "OLD", "{type: string, nullable: true}"))

			Expect(sut.Converted()).To(MatchYAML("openapi: 3.2.0\n" + strings.ReplaceAll(now, "NOW", "{type: [string, 'null']}")))
		},
		onePlace("a parameter of a path", "paths: {/a: {parameters: [{name: q, in: query, schema: OLD}]}}"),
		onePlace("a parameter written as JSON", "paths: {/a: {get: {parameters: [{name: q, in: query, content: {application/json: {schema: OLD}}}]}}}"),
		onePlace("a body", "paths: {/a: {post: {requestBody: {content: {application/json: {schema: OLD}}}}}}"),
		onePlace("a reply, its headers and those of a part", "paths: {/a: {get: {responses: {'200': {headers: {H: {schema: OLD}}, content: {a/b: {schema: OLD, encoding: {p: {headers: {H: {schema: OLD}}}}}}}}}}}"),
		onePlace("a callback", "paths: {/a: {post: {callbacks: {done: {'{$url}': {post: {requestBody: {content: {a/b: {schema: OLD}}}}}}}}}}"),
		onePlace("a webhook", "webhooks: {paid: {post: {requestBody: {content: {a/b: {schema: OLD}}}}}}"),
		onePlace("the shared parts", "components: {parameters: {p: {schema: OLD}}, headers: {h: {schema: OLD}}, responses: {r: {content: {a/b: {schema: OLD}}}}, requestBodies: {b: {content: {a/b: {schema: OLD}}}}, callbacks: {c: {u: {get: {parameters: [{schema: OLD}]}}}}}"),
		onePlace("a schema in a schema", "components: {schemas: {a: {properties: {b: OLD}, items: OLD, additionalProperties: OLD, allOf: [OLD], not: OLD}}}"),
		onePlace("where only a reference leads", "paths: {/a: {get: {parameters: [{$ref: '#/x-ours/a~1b'}]}}}\nx-ours: {a/b: {schema: OLD}}"),
		onePlace("a schema that names itself", "components: {schemas: {a: {properties: {next: {$ref: '#/components/schemas/a'}, b: OLD}}}}"),
	)

	It("leaves what only looks like a keyword, or is no schema", func() {
		const same = `
components:
  schemas:
    nullable: {type: object, properties: {nullable: {type: boolean}, $ref: {type: string}}, example: {type: string, nullable: true}}
    away: {$ref: 'other.yaml#/a'}
    nowhere: {$ref: '#/components/schemas/none/of/it'}
paths: {/a: {x-more: {schema: {type: string, nullable: true}}}}
`
		sut.forFile("openapi: 3.0.0" + same)

		Expect(sut.Converted()).To(MatchYAML("openapi: 3.2.0" + same))
		Expect(sut.Changes()).To(HaveLen(1))
	})

	DescribeTable("writes out what YAML names once and uses often, so that one use changes alone",
		func(old, now string) {
			sut.forFile("openapi: 3.0.0\n" + old)

			Expect(sut.Converted()).To(MatchYAML("openapi: 3.2.0\n" + now))
			Expect(sut.Changes()).To(ContainElement(HavePrefix("what YAML names")))
		},
		Entry("a schema", "components: {schemas: {a: &a {type: string, nullable: true}, b: *a }}", "components: {schemas: {a: {type: [string, 'null']}, b: {type: [string, 'null']}}}"),
		Entry("a list of values that takes null in one schema only", "components: {schemas: {a: {enum: &e [x], nullable: true}, b: {enum: *e }}}", "components: {schemas: {a: {enum: [x, null]}, b: {enum: [x]}}}"),
		Entry("a schema that takes in another, and says more", "components: {schemas: {a: &a {type: string, nullable: true}, b: {<<: *a, type: integer}, c: {<<: *a, nullable: false}}}",
			"components: {schemas: {a: {type: [string, 'null']}, b: {type: [integer, 'null']}, c: {type: string}}}"),
		Entry("schemas that take in two, the first before the second", "x-a: &a {type: string}\nx-b: &b {type: integer, nullable: true}\ncomponents: {schemas: {c: {<<: [*a, *b]}}}",
			"x-a: {type: string}\nx-b: {type: integer, nullable: true}\ncomponents: {schemas: {c: {type: [string, 'null']}}}"),
		Entry("names of schemas", "x-c: &c {nullable: {type: string, nullable: true}}\ncomponents: {schemas: {a: {properties: {<<: *c}}}}",
			"x-c: {nullable: {type: string, nullable: true}}\ncomponents: {schemas: {a: {properties: {nullable: {type: [string, 'null']}}}}}"),
		Entry("a call", "x-o: &o {parameters: [{schema: {type: string, nullable: true}}]}\npaths: {/a: {get: {<<: *o}}}",
			"x-o: {parameters: [{schema: {type: string, nullable: true}}]}\npaths: {/a: {get: {parameters: [{schema: {type: [string, 'null']}}]}}}"),
		Entry("a part that is replaced", "components: {schemas: {a: {type: &s string, nullable: &y true}, b: {type: *s, nullable: *y }}}", "components: {schemas: {a: {type: [string, 'null']}, b: {type: [string, 'null']}}}"),
	)

	It("keeps a key that only looks like YAML's <<, and leaves a wrong << to the check", func() {
		sut.forFile("openapi: 3.0.0\ninfo: {'<<': {a: b}}\n")
		Expect(sut.Converted()).To(ContainSubstring("'<<': {a: b}"))

		sut.forFile("openapi: 3.0.0\ninfo: {<<: text}\n")
		Expect(sut.Converted()).To(ContainSubstring("<<: text"))
	})

	DescribeTable("refuses a file that would be endless when written out",
		func(file, why string) {
			sut.forFile("openapi: 3.0.0\n" + file)

			Expect(sut.Refused()).To(And(MatchError(openapi.ErrUnclear), MatchError(ContainSubstring(why))))
		},
		Entry("as a part stands in itself", "components: &c {schemas: *c }", "line 2: *c stands for something that it is in"),
		Entry("as each part holds the one before twice", doubling(30), "too long when written out"),
	)

	It("counts the places of a change", func() {
		sut.forFile("openapi: 3.0.0\ncomponents: {schemas: {a: {type: string, nullable: true}, b: {type: string, nullable: true}}}\n")

		Expect(sut.Changes()).To(Equal([]string{"the version is 3.2.0, and was 3.0.0", "nullable: true: null is one of the types and values now (2 places)"}))
	})

	DescribeTable("keeps every text as it is, however it is written",
		func(text string) {
			sut.forSchema("3.0.0", "\n      description: "+strings.ReplaceAll(text, "\n", "\n       "))

			Expect(sut.Schema()).To(MatchYAML("description: " + strings.ReplaceAll(text, "\n", "\n ")))
		},
		Entry(nil, ">-\na\n\n * b\n * c\nd"), Entry(nil, ">\na\n\tb\n\n\nc\n"), Entry(nil, "|2\n   a\n b\n"), Entry(nil, `"a\n b \t"`), Entry(nil, "a\n b"),
	)

	It("writes JSON over lines, and characters in two codes as they are", func() {
		sut.forFile(`{"openapi":"3.1.0","info":{"title":"\ud83d\ude00","tags":["a"]}}`)
		Expect(sut.Converted()).To(Equal("\"openapi\": \"3.2.0\"\n\"info\":\n  \"title\": \"\\U0001F600\"\n  \"tags\":\n    - \"a\"\n"))
		Expect(sut.Changes()).To(Equal([]string{"the version is 3.2.0, and was 3.1.0", `JSON that a YAML reader does not take, such as an emoji in two \u codes: written as YAML`}))

		sut.forFile(`{"openapi":"3.2.0","info":{"title":"\ud83d\ude00"}}`)
		Expect(sut.Changes()).To(HaveLen(1))
	})
})

// doubling is a short file whose every part holds the one before twice.
func doubling(times int) string {
	var file strings.Builder
	file.WriteString("x-0: &n0 [a]\n")
	for i := range times {
		fmt.Fprintf(&file, "x-%d: &n%d [*n%d , *n%d ]\n", i+1, i+1, i, i)
	}
	return file.String()
}

// onePlace is a file with OLD schemas, which are NOW ones after.
func onePlace(name, file string) TableEntry {
	return Entry(name, file, strings.ReplaceAll(file, "OLD", "NOW"))
}

// openapiSUT converts one file.
type openapiSUT struct {
	converted []byte
	changes   []string
	err       error
}

func (s *openapiSUT) forFile(file string) {
	s.converted, s.changes, s.err = openapi.Convert([]byte(file))
}

// forSchema converts a file whose one schema is written in brackets.
func (s *openapiSUT) forSchema(version, schema string) {
	s.forFile(fmt.Sprintf("openapi: %s\ncomponents:\n  schemas:\n    thing: %s\n", version, schema))
}

func (s *openapiSUT) Refused() error { return s.err }

func (s *openapiSUT) Untouched() bool {
	Expect(s.err).WithOffset(1).NotTo(HaveOccurred())
	return s.converted == nil && s.changes == nil
}

func (s *openapiSUT) Converted() string {
	Expect(s.err).WithOffset(1).NotTo(HaveOccurred())
	return string(s.converted)
}

func (s *openapiSUT) Changes() []string {
	Expect(s.err).WithOffset(1).NotTo(HaveOccurred())
	return s.changes
}

// Schema is the one of forSchema.
func (s *openapiSUT) Schema() string {
	var file struct {
		Components struct {
			Schemas struct{ Thing yaml.Node }
		}
	}
	Expect(yaml.Unmarshal([]byte(s.Converted()), &file)).WithOffset(1).To(Succeed())
	schema, err := yaml.Marshal(&file.Components.Schemas.Thing)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(schema)
}
