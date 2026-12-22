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
		Entry("beside a type", "{type: string, maxLength: 3, nullable: true}", "{type: [string, 'null'], maxLength: 3}", "nullable: true beside a type"),
		Entry("with a list of values, which gets null too", "{type: string, enum: [a], nullable: true}", "{type: [string, 'null'], enum: [a, null]}", "nullable: true beside a type"),
		Entry("with null in the list already", "{type: string, enum: [a, null], nullable: true}", "{type: [string, 'null'], enum: [a, null]}", "nullable: true beside a type"),
		Entry("with a choice, which gets one more", "{description: d, anyOf: [{type: string}], nullable: true}", "{description: d, anyOf: [{type: string}, {type: 'null'}]}", "nullable: true without"),
		Entry("with a choice that something else limits", "{anyOf: [{minLength: 1}], enum: [a], nullable: true}", "{anyOf: [{anyOf: [{minLength: 1}], enum: [a]}, {type: 'null'}]}", "nullable: true without"),
		Entry("with one of several, as null may fit one already", "{oneOf: [{type: string}], nullable: true}", "{anyOf: [{oneOf: [{type: string}]}, {type: 'null'}]}", "nullable: true without"),
		Entry("with a type and parts", "{type: object, allOf: [{required: [a]}], nullable: true}", "{anyOf: [{type: object, allOf: [{required: [a]}]}, {type: 'null'}]}", "nullable: true without"),
		Entry("beside a reference", "{$ref: '#/components/schemas/other', nullable: true}", "{anyOf: [{$ref: '#/components/schemas/other'}, {type: 'null'}]}", "nullable: true without"),
		Entry("with a list of types", "{type: [string], nullable: true}", "{anyOf: [{type: [string]}, {type: 'null'}]}", "nullable: true without"),
		Entry("with what describes it left outside, marks too", "{allOf: [{type: string}], nullable: true, readOnly: true, x-hotline-redact: true, default: a}",
			"{readOnly: true, x-hotline-redact: true, default: a, anyOf: [{allOf: [{type: string}]}, {type: 'null'}]}", "nullable: true without"),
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
		onePlace("through another name of the shared parts", "x-ours: &ours {schemas: {a: {$ref: '#/components/x-more'}}, x-more: OLD}\ncomponents: *ours"),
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

	It("rewrites once what YAML names once and uses often", func() {
		sut.forFile("openapi: 3.0.0\ncomponents:\n  schemas:\n    a: &a {type: string, nullable: true}\n    b: *a\n    c: {<<: *a, minLength: 1}\n    d: {<<: *a, nullable: true}\n")

		Expect(sut.Converted()).To(MatchYAML("openapi: 3.2.0\ncomponents:\n  schemas:\n    a: {type: [string, 'null']}\n    b: {type: [string, 'null']}\n    c: {type: [string, 'null'], minLength: 1}\n    d: {anyOf: [{type: [string, 'null']}, {type: 'null'}]}\n"))
		Expect(sut.Changes()).To(ContainElement(HaveSuffix("one of the types now (1 place)")))
	})

	It("counts the places of a change", func() {
		sut.forFile("openapi: 3.0.0\ncomponents: {schemas: {a: {type: string, nullable: true}, b: {type: string, nullable: true}}}\n")

		Expect(sut.Changes()).To(Equal([]string{"the version is 3.2.0, and was 3.0.0", "nullable: true beside a type: null is one of the types now (2 places)"}))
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
		Expect(sut.Changes()).To(Equal([]string{"the version is 3.2.0, and was 3.1.0", `characters that JSON writes as two \u codes, such as emoji: written so that Hotline can read them`}))

		sut.forFile(`{"openapi":"3.2.0","info":{"title":"\ud83d\ude00"}}`)
		Expect(sut.Changes()).To(HaveLen(1))
	})
})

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
