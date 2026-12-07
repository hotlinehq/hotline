package overlay_test

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"hotline-proxy/internal/overlay"
)

var _ = Describe("Reading an overlay file", func() {
	sut := overlaySUT{}

	BeforeEach(func() {
		sut = forShopSpec()
	})

	DescribeTable("a file missing a required part is refused, naming the part",
		func(file, missing string) {
			sut.ApplyFile(file)
			Expect(sut.Problem()).To(ContainSubstring("test.overlay.yaml is not an overlay document"))
			Expect(sut.Problem()).To(ContainSubstring(missing))
		},
		Entry("no title", `{ overlay: 1.1.0, info: { version: "1" }, actions: [ { target: $.info, update: {} } ] }`, "info.title"),
		Entry("no version of its own", `{ overlay: 1.1.0, info: { title: T }, actions: [ { target: $.info, update: {} } ] }`, "info.version"),
		Entry("no actions", `{ overlay: 1.1.0, info: { title: T, version: "1" }, actions: [] }`, "at least one action"),
		Entry("an action with no target", `{ overlay: 1.1.0, info: { title: T, version: "1" }, actions: [ { update: {} } ] }`, "action 1 has no target"),
	)

	It("removes when an action has both remove and update, as the format says", func() {
		sut.ApplyActions(`
  - target: $.info.summary
    remove: true
    update: Not this
`)
		Expect(sut.Problem()).To(BeEmpty())
		Expect(sut.KeysAt("info")).To(Equal([]string{"title", "version"}))
	})

	It("updates when an action has both update and copy, as the format says", func() {
		sut.ApplyActions(`
  - target: $.info
    update: { title: Updated }
    copy: $.info.summary
`)
		Expect(sut.ValueAt("info", "title")).To(Equal("Updated"))
	})

	It("refuses an action that says neither update, remove nor copy", func() {
		sut.ApplyActions(`
  - target: $.info
    description: Nothing to do
`)
		Expect(sut.Problem()).To(ContainSubstring("action 1 has no update, remove or copy"))
	})

	It("ignores extends, descriptions and x- fields", func() {
		sut.ApplyFile(`overlay: 1.1.0
x-team: shop
info: { title: T, version: "1", description: For tests, x-owner: me }
extends: ./elsewhere.yaml
actions:
  - target: $.info
    description: A new title
    x-ticket: 12
    update: { title: Updated }
`)
		Expect(sut.Problem()).To(BeEmpty())
		Expect(sut.ValueAt("info", "title")).To(Equal("Updated"))
	})
})

var _ = Describe("Applying an action", func() {
	sut := overlaySUT{}

	BeforeEach(func() {
		sut = forShopSpec()
	})

	It("refuses a target that uses a JSONPath extra outside the standard", func() {
		sut.ApplyActions(`
  - target: $.paths.*~
    update: {}
`)
		Expect(sut.Problem()).To(ContainSubstring("action 1: target $.paths.*~ is not valid JSONPath"))
	})

	It("adds a new key after the others, keeping their order", func() {
		sut.ApplyActions(`
  - target: $.info
    update: { contact: { name: Shop team }, title: Shop 2 }
`)
		Expect(sut.KeysAt("info")).To(Equal([]string{"title", "version", "summary", "contact"}))
		Expect(sut.ValueAt("info", "title")).To(Equal("Shop 2"))
	})

	It("replaces a number with text, which then reads back as text", func() {
		sut.ApplyActions(`
  - target: $.components.schemas.Order.properties.quantity
    update: { maximum: "10" }
`)
		Expect(sut.ValueAt("components", "schemas", "Order", "properties", "quantity", "maximum")).To(Equal("10"))
	})

	It("adds the items of a list update to the end of a list", func() {
		sut.ApplyActions(`
  - target: $.components.schemas.Order.required
    update: [quantity, note]
`)
		Expect(sut.ValueAt("components", "schemas", "Order", "required")).To(Equal([]any{"item", "quantity", "note"}))
	})

	It("adds a plain value or an object update as one item at the end of a list", func() {
		sut.ApplyActions(`
  - target: $.components.schemas.Order.required
    update: quantity
  - target: $.tags
    update: { name: refunds }
`)
		Expect(sut.ValueAt("components", "schemas", "Order", "required")).To(Equal([]any{"item", "quantity"}))
		Expect(sut.ValueAt("tags")).To(Equal([]any{map[string]any{"name": "orders"}, map[string]any{"name": "refunds"}}))
	})

	It("adds the items of a list inside an object update to the list already there", func() {
		sut.ApplyActions(`
  - target: $.components.schemas.Order
    update: { required: [quantity] }
`)
		Expect(sut.ValueAt("components", "schemas", "Order", "required")).To(Equal([]any{"item", "quantity"}))
	})

	DescribeTable("refuses an update of the wrong kind, naming the action and where",
		func(actions, problem string) {
			sut.ApplyActions(actions)
			Expect(sut.Problem()).To(ContainSubstring(problem))
		},
		Entry("a list on an object", `
  - target: $.info
    update: [1]
`, "action 1: target is an object, but update is a list"),
		Entry("an object on a plain value", `
  - target: $.info.title
    update: { text: Shop }
`, "action 1: target is a plain value, but update is an object"),
		Entry("an object on a plain value inside an object", `
  - target: $.components.schemas.Order.properties.quantity
    update: { maximum: { value: 10 } }
`, `action 1: at key "maximum": target is a plain value, but update is an object`),
		Entry("a plain value on a list inside an object", `
  - target: $.components.schemas.Order
    update: { required: quantity }
`, `action 1: at key "required": target is a list, but update is a plain value`),
		Entry("a target that matches an object and a list", `
  - target: $.components.schemas.Order.*
    update: {}
`, "action 1: target matches spots of different kinds"),
	)

	It("copies a part, and a later update of the copy leaves the source as it was", func() {
		sut.ApplyActions(`
  - target: $.components.schemas
    update: { Draft: {} }
  - target: $.components.schemas.Draft
    copy: $.components.schemas.Order
  - target: $.components.schemas.Draft.properties.quantity
    update: { maximum: 5 }
`)
		Expect(sut.Problem()).To(BeEmpty())
		Expect(sut.ValueAt("components", "schemas", "Draft", "properties", "quantity", "maximum")).To(Equal(5))
		Expect(sut.ValueAt("components", "schemas", "Order", "properties", "quantity", "maximum")).To(Equal(100))
	})

	It("removes an item from a list and a key from an object", func() {
		sut.ApplyActions(`
  - target: $.tags[0]
    remove: true
  - target: $.info.summary
    remove: true
`)
		Expect(sut.ValueAt("tags")).To(Equal([]any{}))
		Expect(sut.KeysAt("info")).To(Equal([]string{"title", "version"}))
	})

	It("removes a spot a target matches twice only once", func() {
		sut.ApplyActions(`
  - target: $.components.schemas.Order.required[0,0]
    remove: true
`)
		Expect(sut.ValueAt("components", "schemas", "Order", "required")).To(Equal([]any{}))
	})

	It("refuses to remove the whole spec", func() {
		sut.ApplyActions(`
  - target: $
    remove: true
`)
		Expect(sut.Problem()).To(ContainSubstring("action 1: the whole spec cannot be removed"))
	})

	It("can update the whole spec", func() {
		sut.ApplyActions(`
  - target: $
    update: { openapi: 3.2.1 }
`)
		Expect(sut.ValueAt("openapi")).To(Equal("3.2.1"))
	})

	It("keeps a value's anchor when it updates the value, so its aliases still read", func() {
		sut.ApplyToSpec("a: &limit 100\nb: *limit\n", `
  - target: $.a
    update: 10
`)
		Expect(sut.ValueAt("b")).To(Equal(10))
	})

	It("writes the value an alias in the overlay names, not the alias", func() {
		sut.ApplyToSpec("a: 1\n", `
  - target: $.unused
    update: &five 5
  - target: $.a
    update: *five
`)
		Expect(sut.ValueAt("a")).To(Equal(5))
	})

	It("writes a copied part in full, without the anchors and aliases of the source", func() {
		sut.ApplyToSpec("a: &shared { k: 1 }\nb: { inner: *shared }\nc: {}\n", `
  - target: $.c
    copy: $.b
`)
		Expect(sut.ValueAt("c")).To(Equal(map[string]any{"inner": map[string]any{"k": 1}}))
	})

	It("refuses to copy a part that grows past a million values once its aliases are written out", func() {
		sut.ApplyToSpec(laughs+"z: []\n", `
  - target: $.z
    copy: $.i
`)
		Expect(sut.Problem()).To(ContainSubstring("action 1: the value is too large once its aliases are written out"))
	})

	It("refuses to update an alias in the spec", func() {
		sut.ApplyToSpec("a: &shared { k: 1 }\nb: *shared\n", `
  - target: $.b
    update: { k: 2 }
`)
		Expect(sut.Problem()).To(ContainSubstring("action 1: target is an alias, but update is an object"))
	})

	It("keeps a folded text with no indented line the same", func() {
		sut.ApplyActions(`
  - target: $.info
    update:
      description: >
        First line
        second line
`)
		Expect(sut.ValueAt("info", "description")).To(Equal("First line second line\n"))
	})

	It("keeps a folded text with a more indented line the same", func() {
		sut.ApplyActions(`
  - target: $.info
    update:
      description: >
        First line
          indented line
        last line
`)
		Expect(sut.ValueAt("info", "description")).To(Equal("First line\n  indented line\nlast line\n"))
	})
})

var _ = Describe("Making an overlay from two specs", func() {
	sut := overlaySUT{}

	DescribeTable("the overlay made turns the first spec into the second",
		func(from, to string) {
			sut = forShopSpec()
			sut.MakeOverlay(from, to)
			Expect(sut.Problem()).To(BeEmpty())
			Expect(sut.ApplyMadeOverlayTo(from)).To(MatchYAML(to))
		},
		Entry("a changed value", "a: { b: 1 }", "a: { b: 2 }"),
		Entry("a new key", "a: { b: 1 }", "a: { b: 1, c: 2 }"),
		Entry("a removed key", "a: { b: 1, c: 2 }", "a: { b: 1 }"),
		Entry("a changed item in a list", "a: [1, 2]", "a: [1, 3]"),
		Entry("a list that grew", "a: [1, 2]", "a: [1, 2, 3]"),
		Entry("a list that shrank", "a: [1, 2, 3]", "a: [1, 3]"),
		Entry("a value changed to null", "a: { b: 1 }", "a: { b: null }"),
		Entry("a list that grew, with a changed first item", "a: [1, 2]", "a: [3, 2, 4]"),
		Entry("a spec that was empty", "", "a: 1"),
		Entry("keys with a tab, a backspace and a form feed",
			`{ "a\tb": 1, "a\bb": 1, "a\fb": 1 }`,
			`{ "a\tb": 2, "a\bb": 2, "a\fb": 2 }`),
		Entry("keys with a quote, a backslash, a slash and a line break",
			`{ "it's": 1, 'back\slash': 1, /orders: 1, "two\nlines": 1 }`,
			`{ "it's": 2, 'back\slash': 2, /orders: 2, "two\nlines": 2 }`),
	)

	It("writes an overlay that holds values, not aliases to anchors it does not have", func() {
		sut = forShopSpec()
		sut.MakeOverlay("a: &x 1\nc: 5\n", "a: &x 1\nc: *x\n")
		Expect(sut.Problem()).To(BeEmpty())
		Expect(sut.ApplyMadeOverlayTo("a: &x 1\nc: 5\n")).To(MatchYAML("a: 1\nc: 1\n"))
	})

	It("writes targets in the standard form with single quotes", func() {
		sut = forShopSpec()
		sut.MakeOverlay("paths: { /orders: { get: {} } }", "paths: { /orders: { get: { summary: List } } }")
		Expect(sut.MadeOverlay()).To(ContainSubstring("target: $['paths']['/orders']['get']"))
		Expect(sut.MadeOverlay()).To(HavePrefix("overlay: 1.1.0\ninfo:\n  title: Made\n  version: \"1\"\n"))
	})

	It("refuses a spec that is not YAML, naming it", func() {
		sut = forShopSpec()
		sut.MakeOverlay("a: [1", "a: 1")
		Expect(sut.Problem()).To(ContainSubstring("from.yaml is not YAML or JSON"))
	})

	It("refuses a to spec that grows past a million values once its aliases are written out", func() {
		sut = forShopSpec()
		sut.MakeOverlay("a: 1", laughs)
		Expect(sut.Problem()).To(ContainSubstring("to.yaml: the value is too large once its aliases are written out"))
	})

	It("refuses two specs that are the same", func() {
		sut = forShopSpec()
		sut.MakeOverlay("a: 1\nb: 2", "b: 2\na: 1")
		Expect(sut.Problem()).To(ContainSubstring("the two specs are the same"))
	})

	It("refuses a change to a key the YAML or JSONPath library cannot write back", func() {
		sut = forShopSpec()
		sut.MakeOverlay(`{ "a\r\u0001b": 1 }`, `{ "a\r\u0001b": 2 }`)
		Expect(sut.Problem()).To(ContainSubstring("does not turn it into"))
	})

	It("refuses a change an overlay cannot make", func() {
		sut = forShopSpec()
		sut.MakeOverlay("a: { b: 1 }", "a: { b: [1] }")
		Expect(sut.Problem()).To(ContainSubstring("the overlay made from from.yaml does not turn it into to.yaml"))
	})
})

// laughs is a short YAML text whose aliases name a billion values.
const laughs = `a: &a [x, x, x, x, x, x, x, x, x, x]
b: &b [*a, *a, *a, *a, *a, *a, *a, *a, *a, *a]
c: &c [*b, *b, *b, *b, *b, *b, *b, *b, *b, *b]
d: &d [*c, *c, *c, *c, *c, *c, *c, *c, *c, *c]
e: &e [*d, *d, *d, *d, *d, *d, *d, *d, *d, *d]
f: &f [*e, *e, *e, *e, *e, *e, *e, *e, *e, *e]
g: &g [*f, *f, *f, *f, *f, *f, *f, *f, *f, *f]
h: &h [*g, *g, *g, *g, *g, *g, *g, *g, *g, *g]
i: &i [*h, *h, *h, *h, *h, *h, *h, *h, *h, *h]
`

// overlaySUT applies overlays to a small shop spec, and makes overlays
// from two specs, through the package's two functions.
type overlaySUT struct {
	spec   string
	merged []byte
	made   []byte
	err    error
}

func forShopSpec() overlaySUT {
	return overlaySUT{spec: `openapi: 3.2.0
info:
  title: Shop
  version: "1"
  summary: Orders and refunds
tags:
  - name: orders
paths: {}
components:
  schemas:
    Order:
      type: object
      required: [item]
      properties:
        quantity: { type: integer, maximum: 100 }
`}
}

// ApplyActions applies an overlay with these actions, written as YAML list
// items.
func (s *overlaySUT) ApplyActions(actions string) {
	s.ApplyFile("overlay: 1.1.0\ninfo: { title: T, version: \"1\" }\nactions:" + actions)
}

// ApplyToSpec applies an overlay with these actions to another spec than
// the shop's.
func (s *overlaySUT) ApplyToSpec(spec, actions string) {
	s.spec = spec
	s.ApplyActions(actions)
}

func (s *overlaySUT) ApplyFile(content string) {
	s.merged, _, s.err = overlay.Apply([]byte(s.spec), []overlay.File{{Name: "test.overlay.yaml", Data: []byte(content)}})
}

// MakeOverlay makes an overlay that turns from into to.
func (s *overlaySUT) MakeOverlay(from, to string) {
	s.made, s.err = overlay.Make("Made", overlay.File{Name: "from.yaml", Data: []byte(from)}, overlay.File{Name: "to.yaml", Data: []byte(to)})
}

func (s *overlaySUT) MadeOverlay() string {
	return string(s.made)
}

// ApplyMadeOverlayTo applies the overlay made last to a spec, and returns
// the result.
func (s *overlaySUT) ApplyMadeOverlayTo(spec string) string {
	merged, _, err := overlay.Apply([]byte(spec), []overlay.File{{Name: "made.overlay.yaml", Data: s.made}})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(merged)
}

// Problem is the error of the last step, or empty when there was none.
func (s *overlaySUT) Problem() string {
	if s.err == nil {
		return ""
	}
	return s.err.Error()
}

// ValueAt is the value at the path of keys in the merged spec, as plain Go
// values.
func (s *overlaySUT) ValueAt(keys ...string) any {
	var value any
	Expect(s.nodeAt(keys).Decode(&value)).WithOffset(1).To(Succeed())
	return value
}

// KeysAt lists the keys of the object at the path, in the order the merged
// spec has them.
func (s *overlaySUT) KeysAt(keys ...string) []string {
	node := s.nodeAt(keys)
	var names []string
	for i := 0; i < len(node.Content); i += 2 {
		names = append(names, node.Content[i].Value)
	}
	return names
}

func (s *overlaySUT) nodeAt(keys []string) *yaml.Node {
	Expect(s.err).WithOffset(2).NotTo(HaveOccurred())
	var root yaml.Node
	Expect(yaml.Unmarshal(s.merged, &root)).WithOffset(2).To(Succeed())
	node := root.Content[0]
	for _, key := range keys {
		var next *yaml.Node
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				next = node.Content[i+1]
			}
		}
		Expect(next).WithOffset(2).NotTo(BeNil(), "no key %s in %s", key, strings.Join(keys, "."))
		node = next
	}
	return node
}
