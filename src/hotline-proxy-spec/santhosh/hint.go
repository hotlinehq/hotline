package santhosh

import (
	"maps"
	"slices"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// A hint says how a piece of text at a place whose schema names no type is
// read, from the rules there (Peter, 2026-12-06, Q5 A): a rule only text
// has (pattern, minLength, maxLength, or a format for text) keeps it text,
// so digits cannot slip past a pattern; a rule only numbers have (minimum,
// maximum, multipleOf, or a number format) keeps a number a number. With
// both, text wins, as text is how it came. Where any schema at the place
// names a type, the library decides, as everywhere else.
type hint int

const (
	noHint hint = iota
	textHint
	numberHint
)

// numberFormat says a format holds a number.
func numberFormat(f *jsonschema.Format) bool {
	switch f.Name {
	case "int32", "int64", "float", "double":
		return true
	}
	return false
}

// hintNode is one compiled schema, as hints need it: its own rules, the
// schemas that apply at the same place, and those at the places inside.
// The nodes are built once, when the spec loads; a call only follows them.
type hintNode struct {
	typed, textRule, numberRule bool
	// same are the schemas that may apply at this place too, as
	// sameSchemas lists them.
	same       []*hintNode
	properties map[string]*hintNode
	patterns   []patternHint
	additional *hintNode
	items      *hintNode
	prefix     []*hintNode
	// closure is this node and every node reached through same, so a call
	// never follows same itself.
	closure []*hintNode
}

type patternHint struct {
	pattern jsonschema.Regexp
	node    *hintNode
}

// hintBuilder builds the nodes of compiled schemas, each schema once, so
// a schema used in many places, or one that names itself, costs one node.
type hintBuilder struct {
	nodes map[*jsonschema.Schema]*hintNode
	// open are the nodes built since closures were last worked out.
	open []*hintNode
	// without are nodes from which no hint is reached, so calls that share a
	// schema look through it once.
	without map[*hintNode]bool
}

// hints are the hints of a schema, nil when no place in it has one, so a
// call with only typed schemas follows nothing.
func (b *hintBuilder) hints(s *jsonschema.Schema) hints {
	if s == nil {
		return nil
	}
	n := b.node(s)
	// A closure is worked out once every node it can reach is built, as
	// a schema can name itself.
	for _, open := range b.open {
		open.closure = open.reach(nil, map[*hintNode]bool{})
	}
	b.open = nil
	seen := map[*hintNode]bool{}
	if n.reaches(seen, b.without) {
		return n.closure
	}
	maps.Copy(b.without, seen)
	return nil
}

func (b *hintBuilder) node(s *jsonschema.Schema) *hintNode {
	if s == nil {
		return nil
	}
	if n, ok := b.nodes[s]; ok {
		return n
	}
	n := &hintNode{
		typed:      s.Types != nil && !s.Types.IsEmpty(),
		textRule:   s.Pattern != nil || s.MinLength != nil || s.MaxLength != nil || s.Format != nil && !numberFormat(s.Format),
		numberRule: s.Minimum != nil || s.Maximum != nil || s.ExclusiveMinimum != nil || s.ExclusiveMaximum != nil || s.MultipleOf != nil || s.Format != nil && numberFormat(s.Format),
	}
	b.nodes[s] = n
	b.open = append(b.open, n)
	for _, same := range sameSchemas(s) {
		n.same = append(n.same, b.node(same))
	}
	for name, p := range s.Properties {
		if n.properties == nil {
			n.properties = map[string]*hintNode{}
		}
		n.properties[name] = b.node(p)
	}
	for pattern, p := range s.PatternProperties {
		n.patterns = append(n.patterns, patternHint{pattern: pattern, node: b.node(p)})
	}
	n.additional = b.node(asSchema(s.AdditionalProperties))
	// Schemas are compiled as draft 2020-12, so items are Items2020.
	n.items = b.node(s.Items2020)
	for _, p := range s.PrefixItems {
		n.prefix = append(n.prefix, b.node(p))
	}
	return n
}

// reach adds n and every node reached through same to closure.
func (n *hintNode) reach(closure []*hintNode, seen map[*hintNode]bool) []*hintNode {
	if seen[n] {
		return closure
	}
	seen[n] = true
	closure = append(closure, n)
	for _, same := range n.same {
		closure = same.reach(closure, seen)
	}
	return closure
}

// reaches says some node from n on has a hint. It passes over the nodes seen
// already, and those known to reach none.
func (n *hintNode) reaches(seen, without map[*hintNode]bool) bool {
	if n == nil || seen[n] || without[n] {
		return false
	}
	seen[n] = true
	if !n.typed && (n.textRule || n.numberRule) {
		return true
	}
	for _, next := range slices.Concat(n.same, n.prefix, []*hintNode{n.additional, n.items}) {
		if next.reaches(seen, without) {
			return true
		}
	}
	for _, p := range n.properties {
		if p.reaches(seen, without) {
			return true
		}
	}
	for _, p := range n.patterns {
		if p.node.reaches(seen, without) {
			return true
		}
	}
	return false
}

// asSchema is a schema given as any, such as additionalProperties, nil
// when it is true, false or missing.
func asSchema(v any) *jsonschema.Schema {
	s, _ := v.(*jsonschema.Schema)
	return s
}

// hints are the schemas that apply at one place of a value, each with
// every schema that applies there too; nil when none has a hint.
type hints []*hintNode

// here is the hint at this place.
func (h hints) here() hint {
	textRule, numberRule := false, false
	for _, n := range h {
		if n.typed {
			return noHint
		}
		textRule = textRule || n.textRule
		numberRule = numberRule || n.numberRule
	}
	switch {
	case textRule:
		return textHint
	case numberRule:
		return numberHint
	}
	return noHint
}

// property are the hints at a property of the object at this place.
func (h hints) property(name string) hints {
	var next hints
	for _, n := range h {
		matched := false
		if p, ok := n.properties[name]; ok {
			next = append(next, p.closure...)
			matched = true
		}
		for _, p := range n.patterns {
			if p.pattern.MatchString(name) {
				next = append(next, p.node.closure...)
				matched = true
			}
		}
		if !matched && n.additional != nil {
			next = append(next, n.additional.closure...)
		}
	}
	return next
}

// item are the hints at a place in the list at this place.
func (h hints) item(index int) hints {
	var next hints
	for _, n := range h {
		switch {
		case index < len(n.prefix):
			next = append(next, n.prefix[index].closure...)
		case n.items != nil:
			next = append(next, n.items.closure...)
		}
	}
	return next
}
