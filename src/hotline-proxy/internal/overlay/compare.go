package overlay

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// path is a spot in a document, as the keys and list positions that lead
// to it.
type path []string

func (p path) key(k string) path {
	return append(p[:len(p):len(p)], "['"+escape(k)+"']")
}

func (p path) index(i int) path {
	return append(p[:len(p):len(p)], fmt.Sprintf("[%d]", i))
}

// String writes the path in JSONPath's normal form, such as
// $['paths']['/orders'][0].
func (p path) String() string {
	return "$" + strings.Join(p, "")
}

// escape writes a key as a JSONPath name in single quotes, as RFC 9535
// writes normal paths.
func escape(k string) string {
	var b strings.Builder
	for _, r := range k {
		switch r {
		case '\'':
			b.WriteString(`\'`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// compare returns the actions that turn a into b, both at the spot p. A
// changed plain value, or a value of another kind, is updated; a new key is
// added to its object; a missing key is removed; a list that only grew gets
// its new items; any other changed list is emptied and filled again.
func compare(p path, a, b *yaml.Node) []action {
	if a.Kind != b.Kind {
		return []action{{Target: p.String(), Update: *clone(b)}}
	}
	switch a.Kind {
	case yaml.MappingNode:
		return compareObjects(p, a, b)
	case yaml.SequenceNode:
		return compareLists(p, a, b)
	default:
		if a.Value != b.Value || a.Tag != b.Tag {
			return []action{{Target: p.String(), Update: *clone(b)}}
		}
		return nil
	}
}

func compareObjects(p path, a, b *yaml.Node) []action {
	var actions []action
	for i := 0; i+1 < len(b.Content); i += 2 {
		key, v := b.Content[i], b.Content[i+1]
		if old := valueOf(a, key.Value); old != nil {
			actions = append(actions, compare(p.key(key.Value), old, v)...)
			continue
		}
		added := yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{clone(key), clone(v)}}
		actions = append(actions, action{Target: p.String(), Update: added})
	}
	for i := 0; i+1 < len(a.Content); i += 2 {
		if valueOf(b, a.Content[i].Value) == nil {
			actions = append(actions, action{Target: p.key(a.Content[i].Value).String(), Remove: true})
		}
	}
	return actions
}

func compareLists(p path, a, b *yaml.Node) []action {
	if len(a.Content) == len(b.Content) {
		var actions []action
		for i := range a.Content {
			actions = append(actions, compare(p.index(i), a.Content[i], b.Content[i])...)
		}
		return actions
	}
	items := yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	if len(b.Content) > len(a.Content) && sameItems(a.Content, b.Content[:len(a.Content)]) {
		items.Content = cloneAll(b.Content[len(a.Content):])
		return []action{{Target: p.String(), Update: items}}
	}
	items.Content = cloneAll(b.Content)
	return []action{
		{Target: p.String() + "[*]", Remove: true},
		{Target: p.String(), Update: items},
	}
}

func sameItems(a, b []*yaml.Node) bool {
	for i := range a {
		if !same(a[i], b[i]) {
			return false
		}
	}
	return true
}

// cloneAll copies each node, so the overlay holds values, not aliases.
func cloneAll(nodes []*yaml.Node) []*yaml.Node {
	copies := make([]*yaml.Node, len(nodes))
	for i, n := range nodes {
		copies[i] = clone(n)
	}
	return copies
}
