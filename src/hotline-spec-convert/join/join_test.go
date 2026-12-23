package join_test

import (
	"errors"
	"fmt"
	"strings"
	"time"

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
    order: {type: object, properties: {part: {$ref: '#/components/schemas/order'}, of: {$ref: '#/components/schemas/Shop'}, lines: {$ref: '#/components/schemas/order/$defs/lines'}}, $defs: {lines: {type: array}}}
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
		Expect(sut.changes).To(ContainElement(HavePrefix("a path, a call or a list of shared parts that is a reference: written out (4 places)")))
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
paths: {/a: {get: {responses: {'200': {content: {a/b: {schema: {$ref: '#/components/schemas/Order'}}}}}}}}
components: {schemas: {Order: {type: object}, Shop: {type: string}}}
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
				"https://a.example/around.yaml": "a: {$ref: '#/a'}",
				"https://a.example/twice.yaml":  "{get: {}, parameters: [{name: a, in: query}]}",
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
		Entry("a path that is not in the file", "paths: {/a: {$ref: '#/no'}}", "a reference leads nowhere: #/no"),
		Entry("a call", "paths: {/a: {get: {$ref: no.yaml}}}", "no.yaml: no such file"),
		Entry("a path that is a list", "paths: {/a: {$ref: list.yaml}}", "list.yaml is no map"),
		Entry("a shared part in a circle", "components: {schemas: {a: {$ref: 'around.yaml#/a'}}}", "round in a circle"),
		Entry("parts in a circle", "components: {schemas: {a: {items: {$ref: 'around.yaml#/a/b'}}}}", "round in a circle"),
		Entry("a way without an end", "components: {schemas: {a: {items: {$ref: '#"+strings.Repeat("/a", 101)+"'}}}}", "is no reference"),
		Entry("a parameter that is there twice", "paths: {/a: {$ref: twice.yaml, parameters: [{name: a, in: query}]}}", "the parameter a in query, beside the reference to twice.yaml"),
		Entry("a call that is there twice", "paths: {/a: {$ref: twice.yaml, get: {}}}", "get, beside the reference to twice.yaml"),
		Entry("the other calls of a path", "paths: {/a: {additionalOperations: {$ref: no.yaml}}}", "no.yaml: no such file"),
		Entry("another call of a path", "paths: {/a: {additionalOperations: {COPY: {$ref: no.yaml}}}}", "no.yaml: no such file"),
		Entry("no YAML", "components: {schemas: {a: {$ref: text.yaml}}}", "https://a.example/text.yaml is not YAML or JSON"),
		Entry("YAML without an end", "components: {schemas: {a: {$ref: circle.yaml}}}", "https://a.example/circle.yaml: "),
		Entry("the first file without an end", "a: &a {b: *a}", "stands for something that it is in"),
		Entry("paths in a circle", "paths: {/a: {$ref: '#/paths/~1b'}, /b: {$ref: '#/paths/~1a'}}", "round in a circle"),
		Entry("an anchor", "components: {schemas: {a: {$ref: 'list.yaml#order'}}}", "not an anchor in another file"),
		Entry("a way that is not written as in an address", "components: {schemas: {a: {items: {$ref: '#/%zz'}}}}", "#/%zz is no reference"),
		Entry("the same in a path", "paths: {/a: {$ref: '#/%zz'}}", "is no reference"),
		Entry("no address", "components: {schemas: {a: {$ref: '%zz.yaml'}}}", "%zz.yaml is no address"),
		Entry("the same in a schema that moved", "components: {schemas: {a: {items: {$ref: 'bad.yaml'}}}}", "%zz.yaml is no address"),
		Entry("no address in another file", "components: {schemas: {a: {$ref: 'bad.yaml'}}}", "%zz.yaml is no address"),
	)

	It("names the first file so when it has no address, and says when that is no address", func() {
		sut.forSpecCalled("", files{"": "components: {schemas: {a: {$ref: '%zz'}}}"})
		Expect(sut.Problem()).To(ContainSubstring("%zz is no address"))

		sut.forSpecCalled("%zz", files{"%zz": "components: {schemas: {a: {$ref: 'a'}}}"})
		Expect(sut.Problem()).To(ContainSubstring("is no address"))
	})

	It("has a path and its calls mean what they said in their own file", func() {
		sut.forSpec(files{
			first: `
paths: {/a: {$ref: '#/components/pathItems/a'}, /b: {$ref: '#/paths/~1a'}}
components: {pathItems: {a: {$ref: 'b.yaml#/item'}}, schemas: {Order: {title: ours}}}
`,
			"https://a.example/b.yaml": "{item: {get: {requestBody: {content: {a/b: {schema: {$ref: '#/components/schemas/Order'}}}}}}, components: {schemas: {Order: {title: theirs}}}}",
		})

		call := "{get: {requestBody: {content: {a/b: {schema: {$ref: '#/components/schemas/Order-2'}}}}}}"
		Expect(sut.Joined()).To(MatchYAML("{paths: {/a: " + call + ", /b: " + call + "}, components: {pathItems: {a: " + call + "}, schemas: {Order: {title: ours}, Order-2: {title: theirs}}}}"))
	})

	It("follows a way that leads over another reference", func() {
		sut.forSpec(files{
			first:                      "components: {schemas: {Big: {$ref: 'b.yaml#/Big'}, a: {$ref: '#/components/schemas/Big/properties/order'}, b: {$ref: 'b.yaml#/Far/properties/order'}}}",
			"https://a.example/b.yaml": "{Big: {properties: {order: {items: {$ref: '#/Line'}}}}, Far: {$ref: '#/Big'}, Line: {type: string}}",
		})

		Expect(sut.Joined()).To(MatchYAML(`
components: {schemas: {
  Big: {properties: {order: {items: {$ref: '#/components/schemas/Line'}}}},
  a: {$ref: '#/components/schemas/Big/properties/order'}, b: {$ref: '#/components/schemas/Big/properties/order'}, Line: {type: string}}}
`))
	})

	It("has a call of any method in its place", func() {
		sut.forSpec(files{
			first:                         "paths: {/a: {additionalOperations: {COPY: {$ref: copy.yaml}}}, /b: {additionalOperations: {$ref: 'copy.yaml#/more'}}}",
			"https://a.example/copy.yaml": "{responses: {}, more: {MOVE: {responses: {}}}}",
		})

		Expect(sut.Joined()).To(MatchYAML("paths: {/a: {additionalOperations: {COPY: {responses: {}, more: {MOVE: {responses: {}}}}}}, /b: {additionalOperations: {MOVE: {responses: {}}}}}"))
	})

	It("adds up the parameters of a path and of what it refers to", func() {
		sut.forSpec(files{
			first:                      "{paths: {/a: {$ref: a.yaml, summary: ours, parameters: [{name: x, in: query}, {$ref: '#/x-y'}]}}, x-y: {name: y, in: query}}",
			"https://a.example/a.yaml": "{summary: theirs, parameters: [{name: x, in: header}, {$ref: '#/no'}, {$ref: 'b.yaml'}]}",
			"https://a.example/b.yaml": "{name: b, in: query}",
		})
		Expect(sut.Problem()).To(ContainSubstring("a.yaml has no /no"))

		sut.forSpec(files{
			first:                      "{paths: {/a: {$ref: a.yaml, summary: ours, parameters: [{name: x, in: query}, {$ref: '#/x-y'}]}}, x-y: {name: y, in: query}}",
			"https://a.example/a.yaml": "{summary: theirs, parameters: [{name: x, in: header}]}",
		})
		Expect(sut.Joined()).To(MatchYAML("{paths: {/a: {summary: ours, parameters: [{name: x, in: query}, {$ref: '#/x-y'}, {name: x, in: header}]}}, x-y: {name: y, in: query}}"))
	})

	It("keeps apart what only has the same name, and a discriminator tells by the old one", func() {
		sut.forSpec(files{
			first: `
components: {schemas: {Cat: {title: ours}, Pet: {$ref: 'pets.yaml#/components/schemas/Pet'}, Other: {$ref: 'pets.yaml#/components/schemas/Other'}}}
x-joined: {ok: {}}
paths: {/a: {get: {responses: {'200': {$ref: ok.yaml}}}}}
`,
			"https://a.example/ok.yaml": "content: {}",
			"https://a.example/pets.yaml": `
components: {schemas: {
  Cat: {title: theirs}, Dog: {}, Pet: {oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Dog'}, {}], discriminator: {propertyName: kind}},
  Other: {anyOf: [{$ref: '#/components/schemas/Cat'}], discriminator: {propertyName: kind, mapping: {Cat: Cat, c: Cat, d: Elsewhere}}}}}
`,
		})

		Expect(sut.Joined()).To(MatchYAML(`
components: {schemas: {
  Cat: {title: ours}, Cat-2: {title: theirs}, Dog: {},
  Pet: {oneOf: [{$ref: '#/components/schemas/Cat-2'}, {$ref: '#/components/schemas/Dog'}, {}], discriminator: {propertyName: kind, mapping: {Cat: '#/components/schemas/Cat-2'}}},
  Other: {anyOf: [{$ref: '#/components/schemas/Cat-2'}], discriminator: {propertyName: kind, mapping: {Cat: '#/components/schemas/Cat-2', c: '#/components/schemas/Cat-2', d: Elsewhere}}}}}
x-joined: {ok: {}, ok-2: {content: {}}}
paths: {/a: {get: {responses: {'200': {$ref: '#/x-joined/ok-2'}}}}}
`))
	})

	It("has a channel of AsyncAPI where the operations look for it", func() {
		sut.forSpec(files{
			first: `
asyncapi: 3.0.0
channels: {$ref: channels.yaml}
operations: {o: {channel: {$ref: 'channels.yaml#/live'}, messages: [{$ref: '#/channels/live/messages/hi'}]}}
`,
			"https://a.example/channels.yaml": "live: {$ref: live.yaml}",
			"https://a.example/live.yaml":     "{address: /live, messages: {hi: {headers: {$ref: 'h.yaml'}}}, bindings: {ws: {headers: {type: object, properties: {x-token: {$ref: h.yaml}}}}}}",
			"https://a.example/h.yaml":        "type: string",
		})

		Expect(sut.Joined()).To(MatchYAML(`
asyncapi: 3.0.0
channels: {live: {address: /live, messages: {hi: {headers: {$ref: '#/components/schemas/h'}}}, bindings: {ws: {headers: {type: object, properties: {x-token: {$ref: '#/components/schemas/h'}}}}}}}
operations: {o: {channel: {$ref: '#/channels/live'}, messages: [{$ref: '#/channels/live/messages/hi'}]}}
components: {schemas: {h: {type: string}}}
`))
	})

	It("starts the references of a file from where it really is", func() {
		sut.forSpec(files{
			first:                             "components: {schemas: {a: {$ref: latest/a.yaml}, b: {$ref: v3/b.yaml}}}",
			"https://a.example/latest/a.yaml": "to:https://a.example/v3/a.yaml",
			"https://a.example/v3/a.yaml":     "items: {$ref: b.yaml}",
			"https://a.example/v3/b.yaml":     "items: {$ref: ../latest/a.yaml}",
		})

		Expect(sut.Joined()).To(MatchYAML("components: {schemas: {a: {items: {$ref: '#/components/schemas/b'}}, b: {items: {$ref: '#/components/schemas/a'}}}}"))
		Expect(sut.asked).To(HaveLen(2))

		sut.forSpec(files{
			first:                        "components: {schemas: {a: {$ref: new.yaml}, b: {$ref: old.yaml}}}",
			"https://a.example/old.yaml": "to:https://a.example/new.yaml",
			"https://a.example/new.yaml": "type: string",
		})
		Expect(sut.Joined()).To(MatchYAML("components: {schemas: {a: {type: string}, b: {$ref: '#/components/schemas/a'}}}"))
	})

	It("leaves a name within the first file as it is", func() {
		sut.forSpec(files{first: "components: {schemas: {a: {items: {$ref: '#order'}}, b: {$ref: b.yaml}}}", "https://a.example/b.yaml": "{}"})

		Expect(sut.Joined()).To(MatchYAML("components: {schemas: {a: {items: {$ref: '#order'}}, b: {}}}"))
	})

	It("has a file that names itself refer to a place within it", func() {
		sut.forSpec(files{first: "components: {schemas: {a: {items: {$ref: 'openapi.yaml#/components/schemas/b'}}, b: {items: {$ref: '" + first + "#/components/schemas/a'}}}}"})

		Expect(sut.Joined()).To(MatchYAML("components: {schemas: {a: {items: {$ref: '#/components/schemas/b'}}, b: {items: {$ref: '#/components/schemas/a'}}}}"))
		Expect(sut.changes).To(Equal([]string{"a reference to the file by its own address: it is one within the file now (2 places)"}))
		Expect(sut.asked).To(BeEmpty())
	})

	It("keeps a value that a field has to have, and no property of that name", func() {
		sut.forSpec(files{
			first:                      "components: {schemas: {a: {$ref: b.yaml}}}",
			"https://a.example/b.yaml": "{const: {$ref: literal, $id: keep}, enum: [{$ref: literal, $id: keep}], properties: {const: {$ref: '#/$defs/c'}, enum: {$ref: '#/$defs/c'}}, $defs: {c: {}}}",
		})

		Expect(sut.Joined()).To(MatchYAML("components: {schemas: {a: {const: {$ref: literal, $id: keep}, enum: [{$ref: literal, $id: keep}], properties: {const: {$ref: '#/components/schemas/a/$defs/c'}, enum: {$ref: '#/components/schemas/a/$defs/c'}}, $defs: {c: {}}}}}"))
	})

	It("reads a schema with the name of such a value from its own file", func() {
		sut.forSpec(files{
			first:                               "components: {schemas: {a: {$ref: 'defs/all.yaml#/const'}, b: {items: {$ref: 'defs/all.yaml#/enum/items'}}}}",
			"https://a.example/defs/all.yaml":   "{const: {items: {$ref: child.yaml}}, enum: {items: {$ref: '#/const'}}}",
			"https://a.example/defs/child.yaml": "type: string",
		})

		Expect(sut.Joined()).To(MatchYAML("components: {schemas: {a: {items: {$ref: '#/components/schemas/child'}}, b: {items: {$ref: '#/components/schemas/items'}}, items: {$ref: '#/components/schemas/a'}, child: {type: string}}}"))
	})

	It("puts parts into a list that is written with nothing in it", func() {
		for _, empty := range []string{"components:", "components: {schemas: }"} {
			sut.forSpec(files{first: empty + "\npaths: {/a: {get: {responses: {'200': {content: {a/b: {schema: {$ref: b.yaml}}}}}}}}", "https://a.example/b.yaml": "type: string"})

			Expect(sut.Joined()).To(MatchYAML("{components: {schemas: {b: {type: string}}}, paths: {/a: {get: {responses: {'200': {content: {a/b: {schema: {$ref: '#/components/schemas/b'}}}}}}}}}"))
		}
	})

	It("leaves out the $id of a schema that moves, as its references would start there", func() {
		sut.forSpec(files{
			first:                      "components: {schemas: {a: {$id: ours, items: {$ref: b.json}}}}",
			"https://a.example/b.json": `{"$id": "https://b.example/b", "properties": {"$id": {"$ref": "c.json"}}}`,
			"https://a.example/c.json": `{}`,
		})

		Expect(sut.Joined()).To(MatchYAML("components: {schemas: {a: {$id: ours, items: {$ref: '#/components/schemas/b'}}, b: {properties: {$id: {$ref: '#/components/schemas/c'}}}, c: {}}}"))
		Expect(sut.changes).To(ContainElement(HavePrefix("$id of a schema in another file")))
	})

	It("takes no longer for many parts with one name, or in one list", func() {
		var refs, others strings.Builder
		for i := range 20_000 {
			fmt.Fprintf(&refs, "a%d: {items: {$ref: 'b.yaml#/%d/x'}}\n", i, i)
			fmt.Fprintf(&others, "%d: {x: {}}\n", i)
		}
		begun := time.Now()
		sut.forSpec(files{first: refs.String(), "https://a.example/b.yaml": others.String()})

		Expect(sut.Joined()).To(ContainSubstring("x-20000:"))
		Expect(time.Since(begun)).To(BeNumerically("<", 10*time.Second), "it took a minute when each looked at all others")
	})

	It("stops at files that are endless once joined", func() {
		list := "[" + strings.Repeat("0,", 400_000) + "]"
		large := "{path: {get: " + list + "}, schema: {enum: " + list + "}}"
		path := "{$ref: 'large.yaml#/path'}"
		sut.forSpec(files{first: "{paths: {/a: " + path + ", /b: " + path + ", /c: " + path + "}}", "https://a.example/large.yaml": large})
		Expect(sut.problem).NotTo(HaveOccurred())

		var many strings.Builder
		for i := range 300 {
			fmt.Fprintf(&many, "  /%d:\n    $ref: long.yaml\n", i)
		}
		for name, all := range map[string]files{
			"a long text":   {first: "paths:\n" + many.String(), "https://a.example/long.yaml": "{description: " + strings.Repeat("a", 200_000) + "}"},
			"with its own":  {first: "info: {description: " + strings.Repeat("a", 4<<20) + "}\npaths:\n" + many.String(), "https://a.example/long.yaml": "{description: " + strings.Repeat("a", 170_000) + "}"},
			"many lines":    {first: "paths:\n" + many.String(), "https://a.example/long.yaml": "description: |\n" + strings.Repeat("  a\n", 30_000)},
			"copied often":  {first: "{paths: {/a: " + path + ", /b: " + path + ", /c: " + path + ", /d: " + path + "}}", "https://a.example/large.yaml": large},
			"one more part": {first: "{paths: {/a: " + path + ", /b: " + path + ", /c: " + path + "}, components: {schemas: {a: {items: {$ref: 'large.yaml#/schema'}}}}}", "https://a.example/large.yaml": large},
			"many files":    {first: "{components: {schemas: {a: {$ref: large.yaml}, b: {$ref: more.yaml}}}}", "https://a.example/large.yaml": large, "https://a.example/more.yaml": large},
			"with aliases":  {first: "{a: &a " + list + ", b: *a, items: {$ref: more.yaml}}", "https://a.example/more.yaml": "{a: &a " + list + ", b: *a}"},
		} {
			sut.forSpec(all)
			Expect(sut.problem).To(HaveOccurred(), name)
			Expect(sut.Problem()).To(ContainSubstring("too large"), name)
		}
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
	s.joined, s.changes, s.problem = join.Files(name, []byte(all[name]), func(name string) ([]byte, string, error) {
		s.asked = append(s.asked, name)
		file, found := all[name]
		if !found {
			return nil, "", errNoFile
		}
		if to, on := strings.CutPrefix(file, "to:"); on {
			return []byte(all[to]), to, nil
		}
		return []byte(file), name, nil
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
