package speccheck_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/specarchive"
	"hotline-control-plane/internal/speccheck"
	"hotline-control-plane/internal/specs"
)

func TestSpecCheck(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Spec Check Suite")
}

var _ = Describe("The check of a spec", func() {
	It("finds nothing in one the proxies can use, YAML or JSON", func() {
		Expect(problemsOf(small)).To(BeEmpty())
		Expect(problemsOf(`{"openapi":"3.2.0","paths":{}}`)).To(BeEmpty())
	})

	It("tells of a reference by a name that no schema has", func() {
		Expect(problemsOf(withSchema("{ $ref: '#order' }"))).To(ConsistOf(ContainSubstring("#order")))
	})

	It("finds nothing in the largest of our catalog", func() {
		Expect(problemsOf(stripe())).To(BeEmpty())
	})

	It("converts an older file first, and checks what comes out", func() {
		older := strings.Replace(withSchema("{ type: string, nullable: true, description: d, x-hotline-colour: red }"), "3.2.0", "3.0.3", 1)

		result := check(older)

		Expect(string(result.Converted)).To(And(HavePrefix("openapi: 3.2.0"), ContainSubstring("type: [string, \"null\"]")))
		Expect(result.Changes).To(HaveExactElements("the version is 3.2.0, and was 3.0.3", HavePrefix("nullable: true: null is one of the types"), HavePrefix("what the proxies do not read")))
		Expect(result.Problems).To(ConsistOf(ContainSubstring("x-hotline-colour")))
		Expect(check(small)).To(Equal(specs.Result{}))
	})

	It("converts an AsyncAPI file of a WebSocket, and checks what comes out", func() {
		messages := `asyncapi: 3.0.0
info: { title: Shop, version: '1' }
servers: { live: { host: ws.shop.example, protocol: wss } }
channels: { orders: { address: /orders, messages: { ask: { $ref: '#/components/messages/ask' }, told: { $ref: '#/components/messages/told' } } } }
operations: { follow: { action: receive, channel: { $ref: '#/channels/orders' }, messages: [ { $ref: '#/channels/orders/messages/ask' } ], reply: { messages: [ { $ref: '#/channels/orders/messages/told' } ] } } }
components:
  messages:
    ask: { payload: { type: object, properties: { kind: { const: ask } } } }
    told: { payload: { type: object, properties: { kind: { const: told }, id: { type: string, x-hotline-colour: red } } } }
`

		Expect(check(strings.Replace(messages, ", x-hotline-colour: red", "", 1)).Problems).To(BeEmpty())
		result := check(messages)
		Expect(result.Problems).To(ConsistOf(ContainSubstring("x-hotline-colour")))
		Expect(result.Converted).To(HavePrefix("openapi: 3.2.0"))
		Expect(result.Changes).To(ContainElement(HavePrefix("the file is OpenAPI 3.2.0, and was AsyncAPI 3.0.0")))
		Expect(check(strings.Replace(messages, "const: told", "type: string", 1)).Problems).To(ConsistOf(ContainSubstring("the message told has no field with a fixed value")))
	})

	It("measures what comes out too, as an AsyncAPI file has no calls to count", func() {
		file := "asyncapi: 3.0.0\nservers: { a: { host: a.example, protocol: wss } }\nchannels: { " + many(2_001, "c%d: { address: /%[1]d }") + " }\n"

		Expect(check(file).Problems).To(ConsistOf(HavePrefix("the file has 2001 calls")))
	})

	It("keeps a mark of ours usable beside a schema that takes null", func() {
		older := strings.Replace(withSchema("{ type: object, properties: { b: { $ref: '#/components/schemas/s', nullable: true, x-hotline-record: my.b } } }"), "3.2.0", "3.0.3", 1) +
			"components: { schemas: { s: { type: string } } }\n"

		Expect(check(older).Problems).To(BeEmpty())
	})

	It("tells what it cannot convert, and gives no half of it", func() {
		result := check(strings.Replace(withSchema("{ type: string, nullable: perhaps }"), "3.2.0", "3.0.3", 1))

		Expect(result.Problems).To(ConsistOf(And(ContainSubstring("without a guess"), ContainSubstring("line 6"), ContainSubstring("perhaps"))))
		Expect(result.Converted).To(BeNil())
	})

	It("tells every problem, each time in the same order", func() {
		broken := strings.Replace(small, "type: string", "$ref: '#/components/schemas/Gone'", 1) +
			"    post:\n      x-hotline-colour: red\n      responses: {}\n  /b/{c+}/d:\n    get: { responses: {} }\n"

		problems := problemsOf(broken)

		Expect(problems).To(HaveExactElements(
			ContainSubstring("the $ref #/components/schemas/Gone points nowhere"),
			ContainSubstring("the file: the route /b/{c+}/d has {c+} before its end"),
			ContainSubstring("the file: x-hotline-colour at /paths/~1a/post is not used"),
		))
		Expect(problems).NotTo(ContainElement(ContainSubstring("invalid")))
		for range 5 {
			Expect(problemsOf(broken)).To(Equal(problems))
		}
	})

	It("comes to an end when schemas are made of each other", func() {
		circle := withSchema("{ $ref: '#/components/schemas/a' }") +
			"components: { schemas: { a: { allOf: [ { $ref: '#/components/schemas/b' } ] }, b: { anyOf: [ { $ref: '#/components/schemas/a' }, { type: string } ] } } }\n"

		Expect(problemsOf(circle)).To(BeEmpty())
	})

	It("joins the files of a spec that was imported, and checks what comes out", func() {
		result := check(split(withSchema("{ $ref: '../schemas.yaml#/order' }"), "order: { type: string, x-hotline-colour: red }"))

		Expect(result.Changes).To(Equal([]string{"the spec was in 2 files: it is one now"}))
		Expect(string(result.Converted)).To(And(HavePrefix("openapi: 3.2.0"), ContainSubstring("$ref: '#/components/schemas/order'")))
		Expect(result.Problems).To(ConsistOf(ContainSubstring("x-hotline-colour at /components/schemas/order")))
	})

	It("joins the files before it converts them", func() {
		result := check(split(strings.Replace(withSchema("{ $ref: '../schemas.yaml' }"), "3.2.0", "3.0.3", 1), "{ type: string, nullable: true }"))

		Expect(result.Changes).To(HaveExactElements(HavePrefix("the spec was in 2 files"), HavePrefix("the version is 3.2.0"), HavePrefix("nullable: true")))
		Expect(result.Problems).To(BeEmpty())
	})

	It("gives a spec of several files as one, with its descriptions, and another as it is", func() {
		described := withSchema("{ $ref: '../schemas.yaml#/order' }")

		joined, err := speccheck.Join([]byte(split(described, "order: { type: string, description: What was ordered. }")))
		Expect(err).NotTo(HaveOccurred())
		Expect(string(joined)).To(And(HavePrefix("openapi: 3.2.0"), ContainSubstring("What was ordered."), ContainSubstring("#/components/schemas/order")))
		Expect(speccheck.Join([]byte("any text"))).To(BeEquivalentTo("any text"))
		for _, broken := range []string{"PK\x03\x04", described} {
			_, err := speccheck.Join([]byte(broken))
			Expect(err).To(HaveOccurred())
		}
	})

	It("measures what the files are together", func() {
		deep := strings.Repeat("{ items: ", 99) + "{}" + strings.Repeat(" }", 99)

		Expect(problemsOf(split(withSchema("{ $ref: '../schemas.yaml' }"), deep))).To(ConsistOf(HavePrefix("the file is nested more than 100 levels deep")))
	})

	It("tells of a file it does not have", func() {
		Expect(problemsOf(withSchema("{ $ref: 'other.yaml#/a' }"))).To(ConsistOf(And(ContainSubstring("the spec points to other.yaml"), ContainSubstring("import the spec from its web address"))))
		Expect(problemsOf(strings.Replace(small, "get:", "$ref: a.yaml\n    get:", 1))).To(ConsistOf(ContainSubstring("the spec points to a.yaml")), "a path, whose calls would be missing")
		Expect(problemsOf(split(withSchema("{ $ref: 'other.yaml' }"), "{}"))).To(ConsistOf(ContainSubstring("the spec points to https://a.example/v1/other.yaml: the archive does not have it")))
		Expect(problemsOf("PK\x03\x04")).To(ConsistOf(ContainSubstring("a zip archive that Hotline cannot read")))
	})

	It("tells what a file is that is no spec, or of a version it does not know", func() {
		Expect(problemsOf("a: [")).To(ConsistOf(HavePrefix("the file is not YAML or JSON: ")))
		Expect(problemsOf("openapi: 4.0.0")).To(Equal([]string{"the file says openapi 4.0.0, but Hotline reads OpenAPI 3.2 only: change the line to openapi: 3.2.0"}))
		Expect(problemsOf("swagger: '2.0'")).To(ConsistOf(HavePrefix("the file is Swagger 2.0")))
	})

	It("leaves out characters of the file that a database does not take", func() {
		Expect(problemsOf(`openapi: "4.1\0\n"`)).To(ConsistOf(HavePrefix("the file says openapi 4.1  , but")))
		Expect(check(`openapi: "3.1.\0"`).Changes).To(Equal([]string{"the version is 3.2.0, and was 3.1. "}))
	})

	It("tells at most 100 problems, each in 500 characters", func() {
		var many strings.Builder
		many.WriteString("openapi: 3.2.0\npaths:\n")
		for i := range 101 {
			fmt.Fprintf(&many, "  /a%d:\n    get: { responses: { '200': { $ref: '#/%s' } } }\n", i, strings.Repeat("ž", 600))
		}

		problems := problemsOf(many.String())

		Expect(problems).To(HaveLen(100))
		Expect([]rune(problems[0])).To(HaveLen(500))
		Expect(problems[0]).To(HaveSuffix("…"))
	})

	DescribeTable("refuses a file that would take too much time or memory, before it begins",
		func(file, problem string) { Expect(problemsOf(file)).To(ConsistOf(HavePrefix(problem))) },
		Entry("nested deep", withSchema(strings.Repeat("{ items: ", 100)+"{}"+strings.Repeat(" }", 100)), "the file is nested more than 100 levels deep"),
		Entry("nested deep by names that stand for each other", aliases(100), "the file is nested more than 100 levels deep"),
		Entry("many properties", withSchema("{ properties: { "+many(1001, "p%d: {}")+" } }"), "the file has a schema with more than 1000 properties"),
		Entry("many properties together", withSchema("{ allOf: [ { $ref: '#/components/schemas/a~1b' }, { properties: { "+many(501, "q%d: {}")+" } }, {} ] }")+
			"components: { schemas: { a/b: { anyOf: [ { properties: { "+many(500, "p%d: {}")+" } } ] } } }\n", "the file has a schema with more than 1000 properties, those of its allOf, anyOf, oneOf and $ref included"),
		Entry("many marks and many calls", "openapi: 3.2.0\npaths: { "+many(1001, "/a%d: { get: { x-hotline-colour: red } }")+" }", "the file has 1001 x-hotline- marks and 1001 calls"),
		Entry("many schemas", small+"components: { schemas: { "+many(10_001, "s%d: {}")+" } }\n", "the file has 10001 entries in one place"),
		Entry("many entries in a list", withSchema("{ enum: [ "+many(10_001, "e%d")+" ] }"), "the file has 10001 entries in one place"),
		Entry("many keys that are numbers", withSchema("{ x-codes: { "+many(10_001, "%d: a")+" } }"), "the file has 10001 entries in one place"),
		Entry("many properties, one of them a number", withSchema("{ properties: { 1: {}, "+many(1000, "p%d: {}")+" } }"), "the file has a schema with more than 1000 properties"),
		Entry("many calls, one path a number", "openapi: 3.2.0\npaths: { 1: {}, "+many(2001, "/a%d: { get: {} }")+" }", "the file has 2001 calls"),
		Entry("many calls", "openapi: 3.2.0\npaths: { "+many(1001, "/a%d: { get: {}, additionalOperations: { COPY: {} } }")+" }", "the file has 2002 calls"),
		Entry("few calls to many servers", small+"servers: [ "+many(2001, "{ url: 'https://%d.example/' }")+" ]\n", "the file has 2001 calls, counted once for each of their servers"),
	)
})

const small = `openapi: 3.2.0
info: { title: Small, version: '1' }
paths:
  /a:
    get:
      responses: { '200': { content: { application/json: { schema: { type: string } } } } }
`

func problemsOf(file string) []string {
	return check(file).Problems
}

func check(file string) specs.Result { return speccheck.Check([]byte(file)) }

// split is a spec as it is imported, in two files, with this in the first and that in
// the second.
func split(first, second string) string {
	archive, err := specarchive.Write([]specarchive.File{
		{Address: "https://a.example/v1/openapi.yaml", Really: "https://a.example/v1/openapi.yaml", Content: []byte(first)}, {Address: "https://a.example/schemas.yaml", Really: "https://a.example/schemas.yaml", Content: []byte(second)},
	})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(archive)
}

func withSchema(schema string) string {
	return strings.Replace(small, "{ type: string }", schema, 1)
}

// many writes a text so many times, each with its number.
func many(times int, text string) string {
	all := make([]string, times)
	for i := range all {
		all[i] = fmt.Sprintf(text, i)
	}
	return strings.Join(all, ", ")
}

// aliases is a short file whose schemas hold each other by YAML's names.
func aliases(levels int) string {
	var text strings.Builder
	text.WriteString(small + "x-0: &n0 {}\n")
	for i := range levels {
		fmt.Fprintf(&text, "x-%d: &n%d { items: *n%d }\n", i+1, i+1, i)
	}
	return text.String()
}

func stripe() string {
	files, err := filepath.Glob("../../../../specs/stripe/api/*.yaml")
	Expect(err).NotTo(HaveOccurred())
	Expect(files).NotTo(BeEmpty())
	spec, err := os.ReadFile(files[len(files)-1])
	Expect(err).NotTo(HaveOccurred())
	return string(spec)
}
