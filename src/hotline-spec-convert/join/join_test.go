package join_test

import (
	"errors"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-spec-convert/join"
)

var _ = Describe("Joining a spec that is split over several files", func() {
	var sut joinSUT

	It("leaves a file alone that points to no other", func() {
		for _, file := range []string{
			"openapi: 3.2.0\npaths: {/a: {get: {responses: {'200': {$ref: '#/components/responses/ok'}}}}}\ncomponents: {responses: {ok: {}}}",
			"openapi: 3.2.0", "- a", "", "openapi: [",
		} {
			sut.forSpec(files{first: file})
			Expect(sut.Joined()).To(BeEmpty(), file)
			Expect(sut.changes).To(BeEmpty(), file)
		}
	})

	It("moves what is in other files into the first, once each", func() {
		sut.forSpec(files{
			first: `
paths:
  /orders:
    get:
      parameters: [{$ref: 'parameters.yaml#/page'}]
      responses:
        '200': {content: {application/json: {schema: {$ref: schemas/order.yaml}}}}
        default: {$ref: responses.yaml#/Problem}
    post: {requestBody: {content: {application/json: {schema: {$ref: ./schemas/order.yaml}}}}}
`,
			"https://a.example/parameters.yaml":        "page: {name: page, in: query}",
			"https://a.example/responses.yaml":         "Problem: {content: {application/json: {schema: {$ref: 'schemas/all.json#/Problem'}}}}",
			"https://a.example/schemas/order.yaml":     "{type: object, properties: {part: {$ref: order.yaml}, of: {$ref: '../openapi.yaml#/components/schemas/Shop'}, lines: {$ref: '#/$defs/lines'}}, $defs: {lines: {type: array}}}",
			"https://a.example/schemas/all.json":       `{"Problem": {"type": "string"}}`,
			"https://a.example/schemas/unrelated.yaml": "never read",
		})

		Expect(sut.Joined()).To(MatchYAML(`
paths:
  /orders:
    get:
      parameters: [{$ref: '#/x-joined/page'}]
      responses:
        '200': {content: {application/json: {schema: {$ref: '#/components/schemas/order'}}}}
        default: {$ref: '#/x-joined/Problem'}
    post: {requestBody: {content: {application/json: {schema: {$ref: '#/components/schemas/order'}}}}}
x-joined:
  page: {name: page, in: query}
  Problem: {content: {application/json: {schema: {$ref: '#/components/schemas/Problem'}}}}
components:
  schemas:
    order: {type: object, properties: {part: {$ref: '#/components/schemas/order'}, of: {$ref: '#/components/schemas/Shop'}, lines: {$ref: '#/components/schemas/lines'}}, $defs: {lines: {type: array}}}
    lines: {type: array}
    Problem: {type: string}
`))
		Expect(sut.changes).To(Equal([]string{"the spec was in 5 files: it is one now"}))
		Expect(sut.asked).To(HaveLen(4), "each file once")
	})

	It("writes out a path that is a reference, wherever it points, as Hotline finds the calls there", func() {
		sut.forSpec(files{
			first: `
paths:
  /a: {$ref: paths/a.yaml, parameters: [{$ref: '#/components/parameters/id'}]}
  /b: {$ref: '#/components/pathItems/b'}
  /c: {summary: c, get: {$ref: paths/get.yaml}}
components: {pathItems: {b: {$ref: 'paths/b.yaml#/~1b~0'}}}
`,
			"https://a.example/paths/a.yaml":   "{parameters: [], get: {responses: {'200': {$ref: 'ok.yaml'}}}}",
			"https://a.example/paths/b.yaml":   "/b~: {post: {}}",
			"https://a.example/paths/ok.yaml":  "{}",
			"https://a.example/paths/get.yaml": "responses: {'200': {$ref: 'ok.yaml'}}",
		})

		Expect(sut.Joined()).To(MatchYAML(`
paths:
  /a: {parameters: [{$ref: '#/components/parameters/id'}], get: {responses: {'200': {$ref: '#/x-joined/ok'}}}}
  /b: {post: {}}
  /c: {summary: c, get: {responses: {'200': {$ref: '#/x-joined/ok'}}}}
components: {pathItems: {b: {post: {}}}}
x-joined: {ok: {}}
`))
		Expect(sut.changes).To(ContainElement(HavePrefix("a path, a call or a list of shared parts that is a reference: written out (3 places)")))
	})

	It("writes out a whole list of parts that is in another file", func() {
		sut.forSpec(files{
			first:                                  "{paths: {$ref: paths.yaml}, components: {schemas: {$ref: schemas/all.yaml}}}",
			"https://a.example/paths.yaml":         "/a: {$ref: 'items/a.yaml'}",
			"https://a.example/items/a.yaml":       "get: {responses: {'200': {content: {a/b: {schema: {$ref: '../schemas/all.yaml#/Order'}}}}}}",
			"https://a.example/schemas/all.yaml":   "{Order: {$ref: order.yaml}, Shop: {type: string}}",
			"https://a.example/schemas/order.yaml": "type: object",
		})

		Expect(sut.Joined()).To(MatchYAML(`
paths: {/a: {get: {responses: {'200': {content: {a/b: {schema: {$ref: '#/components/schemas/Order-2'}}}}}}}}
components: {schemas: {Order: {type: object}, Shop: {type: string}, Order-2: {$ref: '#/components/schemas/Order'}}}
`))
	})

	It("keeps the name of a shared schema that is in another file, as a discriminator tells by it", func() {
		sut.forSpec(files{
			first: `
components:
  schemas:
    Cat: {$ref: cat.yaml}
    Tom: {$ref: cat.yaml}
    Pet:
      oneOf: [{$ref: cat.yaml}, {$ref: 'dogs.yaml#/Dog'}]
      discriminator: {propertyName: kind, mapping: {cat: cat.yaml, dog: 'dogs.yaml#/Dog', tom: Cat, own: '#/components/schemas/Cat'}}
`,
			"https://a.example/cat.yaml":  "type: object",
			"https://a.example/dogs.yaml": "{Dog: {discriminator: {propertyName: size, mapping: {big: '#/Big', none: {}}}}, Big: {type: string}}",
		})

		Expect(sut.Joined()).To(MatchYAML(`
components:
  schemas:
    Cat: {type: object}
    Tom: {$ref: '#/components/schemas/Cat'}
    Pet:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Dog'}]
      discriminator: {propertyName: kind, mapping: {cat: '#/components/schemas/Cat', dog: '#/components/schemas/Dog', tom: Cat, own: '#/components/schemas/Cat'}}
    Dog: {discriminator: {propertyName: size, mapping: {big: '#/components/schemas/Big', none: {}}}}
    Big: {type: string}
`))
	})

	It("reads no file that only tells a reader something, but a field may have such a name", func() {
		sut.forSpec(files{
			first: `
info: {description: {$ref: intro.md}}
tags: [{$ref: tags.yaml}]
x-samples: {$ref: samples.yaml}
components:
  examples: {a: {$ref: a.yaml}}
  schemas: {a: {example: {$ref: b.yaml}, properties: {example: {$ref: c.yaml}, $ref: {type: string}, x-d: {$ref: c.yaml}}}}
`,
			"https://a.example/c.yaml": "type: string",
		})

		Expect(sut.asked).To(Equal([]string{"https://a.example/c.yaml"}))
		Expect(sut.Joined()).To(ContainSubstring("intro.md"))
	})

	It("follows a reference within the first file to where no other part leads", func() {
		sut.forSpec(files{
			first:                      "{components: {schemas: {a: {$ref: '#/x-ours/a'}, b: {$ref: '#/x-ours/none'}}}, x-ours: {a: {items: {$ref: b.yaml}}}}",
			"https://a.example/b.yaml": "type: string",
		})

		Expect(sut.Joined()).To(MatchYAML("{components: {schemas: {a: {$ref: '#/x-ours/a'}, b: {$ref: '#/x-ours/none'}, b-2: {type: string}}}, x-ours: {a: {items: {$ref: '#/components/schemas/b-2'}}}}"))
	})

	It("joins an AsyncAPI file too", func() {
		sut.forSpec(files{
			first: `
asyncapi: 3.0.0
channels: {live: {address: /live, messages: {a: {$ref: messages.yaml#/a}}}}
components: {messages: {b: {$ref: messages.yaml#/b}}}
`,
			"https://a.example/messages.yaml": "{a: {payload: {$ref: 'a.json'}}, b: {payload: {type: object}}}",
			"https://a.example/a.json":        `{"type": "object"}`,
		})

		Expect(sut.Joined()).To(MatchYAML(`
asyncapi: 3.0.0
channels: {live: {address: /live, messages: {a: {$ref: '#/x-joined/a'}}}}
components: {messages: {b: {payload: {type: object}}}, schemas: {a: {type: object}}}
x-joined: {a: {payload: {$ref: '#/components/schemas/a'}}}
`))
	})

	It("writes out what YAML names, in every file", func() {
		sut.forSpec(files{
			first:                      "{x-a: &a {type: string}, components: {schemas: {a: *a, b: {$ref: b.yaml}}}}",
			"https://a.example/b.yaml": "{properties: {a: &a {type: number}, b: *a}}",
		})

		Expect(sut.Joined()).To(MatchYAML("{x-a: {type: string}, components: {schemas: {a: {type: string}, b: {properties: {a: {type: number}, b: {type: number}}}}}}"))
		Expect(sut.changes).To(ContainElement("what YAML names with & and uses with * or <<: written out (2 places)"))
	})

	It("starts from the reference itself when the first file has no address", func() {
		sut.forSpecCalled("", files{"": "components: {schemas: {a: {$ref: ../a%20b.yaml}}}", "../a%20b.yaml": "properties: {c: {$ref: d.yaml#}}", "/d.yaml": "{}"})

		Expect(sut.Joined()).To(MatchYAML("components: {schemas: {a: {properties: {c: {$ref: '#/components/schemas/d'}}}, d: {}}}"))
	})

	DescribeTable("says what is wrong with a reference",
		func(file, problem string) {
			sut.forSpec(files{
				first:                           file,
				"https://a.example/list.yaml":   "- a",
				"https://a.example/text.yaml":   "# nothing",
				"https://a.example/circle.yaml": "a: &a {b: *a}",
				"https://a.example/bad.yaml":    "properties: {a: {$ref: '%zz.yaml'}}",
			})

			Expect(sut.Problem()).To(ContainSubstring(problem))
		},
		Entry("a file that is not there", "components: {schemas: {a: {$ref: no.yaml}}}", "the spec points to https://a.example/no.yaml: no such file"),
		Entry("in a schema", "components: {schemas: {a: {items: {$ref: no.yaml}}}}", "no.yaml: no such file"),
		Entry("in a list", "components: {schemas: {a: {allOf: [{$ref: no.yaml}]}}}", "no.yaml: no such file"),
		Entry("in a discriminator", "components: {schemas: {a: {discriminator: {mapping: {b: no.yaml}}}}}", "no.yaml: no such file"),
		Entry("all shared parts", "components: {$ref: no.yaml}", "no.yaml: no such file"),
		Entry("all shared schemas", "components: {schemas: {$ref: no.yaml}}", "no.yaml: no such file"),
		Entry("all paths", "paths: {$ref: no.yaml}", "no.yaml: no such file"),
		Entry("a path", "paths: {/a: {$ref: no.yaml}}", "no.yaml: no such file"),
		Entry("a list of others", "channels: {$ref: no.yaml}", "no.yaml: no such file"),
		Entry("behind one within the file", "{components: {schemas: {a: {$ref: '#/x-a'}}}, x-a: {items: {$ref: no.yaml}}}", "no.yaml: no such file"),
		Entry("a place that is not in the file", "components: {schemas: {a: {$ref: 'list.yaml#/b'}}}", "https://a.example/list.yaml has no /b"),
		Entry("the same, not alone", "components: {schemas: {a: {$ref: 'list.yaml#/b', title: a}}}", "https://a.example/list.yaml has no /b"),
		Entry("a path that is not in the file", "paths: {/a: {$ref: '#/no'}}", "https://a.example/openapi.yaml has no /no"),
		Entry("a call", "paths: {/a: {get: {$ref: no.yaml}}}", "no.yaml: no such file"),
		Entry("a path that is a list", "paths: {/a: {$ref: list.yaml}}", "list.yaml is no map"),
		Entry("no YAML", "components: {schemas: {a: {$ref: text.yaml}}}", "https://a.example/text.yaml is not YAML or JSON"),
		Entry("YAML without an end", "components: {schemas: {a: {$ref: circle.yaml}}}", "https://a.example/circle.yaml: "),
		Entry("the first file without an end", "a: &a {b: *a}", "stands for something that it is in"),
		Entry("paths in a circle", "paths: {/a: {$ref: '#/paths/~1b'}, /b: {$ref: '#/paths/~1a'}}", "round in a circle"),
		Entry("an anchor", "components: {schemas: {a: {$ref: 'list.yaml#order'}}}", "not an anchor in another file"),
		Entry("a way that is not written as in an address", "components: {schemas: {a: {items: {$ref: '#/%zz'}}}}", "#/%zz in https://a.example/openapi.yaml is no reference"),
		Entry("the same in a path", "paths: {/a: {$ref: '#/%zz'}}", "is no reference"),
		Entry("no address", "components: {schemas: {a: {$ref: '%zz.yaml'}}}", "%zz.yaml in https://a.example/openapi.yaml is no address"),
		Entry("the same in a schema that moved", "components: {schemas: {a: {items: {$ref: 'bad.yaml'}}}}", "%zz.yaml in https://a.example/bad.yaml is no address"),
		Entry("no address in another file", "components: {schemas: {a: {$ref: 'bad.yaml'}}}", "%zz.yaml in https://a.example/bad.yaml is no address"),
	)

	It("names the first file so when it has no address, and says when that is no address", func() {
		sut.forSpecCalled("", files{"": "components: {schemas: {a: {$ref: '%zz'}}}"})
		Expect(sut.Problem()).To(ContainSubstring("%zz in the file is no address"))

		sut.forSpecCalled("%zz", files{"%zz": "components: {schemas: {a: {$ref: 'a'}}}"})
		Expect(sut.Problem()).To(ContainSubstring("is no address"))
	})

	It("stops at files that are endless once joined", func() {
		large := "a: [" + strings.Repeat("0,", 800_000) + "]"
		sut.forSpec(files{first: "components: {schemas: {a: {$ref: large.yaml}}}", "https://a.example/large.yaml": large})
		Expect(sut.problem).NotTo(HaveOccurred())

		sut.forSpec(files{first: "{components: {schemas: {a: {$ref: large.yaml}, b: {$ref: 'large.yaml#/a'}}}}", "https://a.example/large.yaml": large})
		Expect(sut.problem).To(MatchError(join.ErrTooLarge))

		sut.forSpec(files{first: "{components: {schemas: {a: {$ref: large.yaml}, b: {$ref: more.yaml}}}}", "https://a.example/large.yaml": large, "https://a.example/more.yaml": large})
		Expect(sut.problem).To(MatchError(join.ErrTooLarge))
	})
})

const first = "https://a.example/openapi.yaml"

// files are the files of a spec, by their addresses.
type files map[string]string

// joinSUT joins the files of one spec.
type joinSUT struct {
	joined  []byte
	changes []string
	problem error
	asked   []string
}

func (s *joinSUT) forSpec(all files) { s.forSpecCalled(first, all) }

func (s *joinSUT) forSpecCalled(name string, all files) {
	s.asked = nil
	s.joined, s.changes, s.problem = join.Files(name, []byte(all[name]), func(name string) ([]byte, error) {
		s.asked = append(s.asked, name)
		file, found := all[name]
		if !found {
			return nil, errNoFile
		}
		return []byte(file), nil
	})
}

var errNoFile = errors.New("no such file")

func (s *joinSUT) Joined() string {
	Expect(s.problem).WithOffset(1).NotTo(HaveOccurred())
	return string(s.joined)
}

func (s *joinSUT) Problem() string {
	Expect(s.problem).WithOffset(1).To(HaveOccurred())
	return s.problem.Error()
}
