package specdiff

import (
	"encoding/json/jsontext"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var (
	errNoMap  = errors.New("the file is no YAML or JSON with names and values")
	errTooBig = errors.New("the files have too much in them to compare")
)

// maxDepth is how deep a spec may be nested. The deepest of our catalog has 27 levels.
const maxDepth = 200

// value is one value of a spec. Two that are the same place of the file are the same
// pointer.
type value struct {
	kind kind
	// text is a scalar, written the same way however the file has it.
	text string
	// names are the keys of a map in the order of the file.
	names []string
	parts map[string]*value
	items []*value
	// size is how much work it is to look at the value itself, without its parts.
	size int
}

// sizeOf is the size of a text: a long one takes longer.
func sizeOf(text string) int { return 1 + len(text)/100 }

// budget is how much may still be looked at. A small file can be written so that it never
// ends, so whatever repeats work spends from it.
type budget struct{ left int }

func (b *budget) spend(values ...*value) {
	for _, one := range values {
		if one != nil {
			b.left -= one.size
		}
	}
}

func (b *budget) isOver() bool { return b.left <= 0 }

type kind int

const (
	null kind = iota
	text
	number
	truth
	list
	names
)

// document is one version of a spec.
type document struct {
	*budget

	root *value
}

func read(file []byte, budget *budget) (*document, error) {
	var node yaml.Node
	if err := yaml.Unmarshal(file, &node); err != nil || len(node.Content) != 1 {
		return nil, errNoMap
	}
	root, err := valueOf(node.Content[0], map[*yaml.Node]*value{}, 0)
	if err != nil {
		return nil, err
	}
	if root.kind != names {
		return nil, errNoMap
	}
	return &document{budget: budget, root: root}, nil
}

func valueOf(node *yaml.Node, known map[*yaml.Node]*value, depth int) (*value, error) {
	if depth > maxDepth {
		return nil, errTooBig
	}
	if node.Kind == yaml.AliasNode {
		// It also ends one that is inside itself, as that gets too deep.
		return valueOf(node.Alias, known, depth+1)
	}
	if value := known[node]; value != nil {
		return value, nil
	}
	made := &value{}
	switch node.Kind {
	case yaml.MappingNode:
		made.kind, made.parts = names, map[string]*value{}
		for i := 0; i < len(node.Content); i += 2 {
			part, err := valueOf(node.Content[i+1], known, depth+1)
			if err != nil {
				return nil, err
			}
			made.put(node.Content[i], part)
		}
	case yaml.SequenceNode:
		made.kind = list
		for _, one := range node.Content {
			item, err := valueOf(one, known, depth+1)
			if err != nil {
				return nil, err
			}
			made.items = append(made.items, item)
		}
		made.size = 1 + len(made.items)
	default:
		made.kind, made.text = scalarOf(node)
		made.size = sizeOf(made.text)
	}
	known[node] = made
	return made, nil
}

// put adds a part to a map. What << takes in counts where the map has no such name.
func (v *value) put(key *yaml.Node, part *value) {
	if key.Tag == "!!merge" {
		for _, from := range append([]*value{part}, part.items...) {
			for _, name := range from.names {
				if v.parts[name] == nil {
					v.set(name, from.parts[name])
				}
			}
		}
		return
	}
	v.set(key.Value, part)
}

func (v *value) set(name string, part *value) {
	if v.parts[name] == nil {
		v.names = append(v.names, name)
		v.size += sizeOf(name)
	}
	v.parts[name] = part
}

func scalarOf(node *yaml.Node) (kind, string) {
	switch node.Tag {
	case "!!null":
		return null, "null"
	case "!!bool":
		return truth, strings.ToLower(node.Value)
	case "!!int", "!!float":
		var amount float64
		if node.Decode(&amount) == nil && amount < 1<<53 && amount > -1<<53 {
			return number, strconv.FormatFloat(amount, 'f', -1, 64)
		}
		return number, node.Value
	}
	return text, node.Value
}

// at is a part of a map, nil for none.
func (v *value) at(name string) *value {
	if v == nil {
		return nil
	}
	return v.parts[name]
}

// string is a scalar as a text, empty for anything else.
func (v *value) string() string {
	if v == nil {
		return ""
	}
	return v.text
}

func (v *value) isTrue() bool { return v != nil && v.kind == truth && v.text == "true" }

// all are the parts of a list, none for anything else.
func (v *value) all() []*value {
	if v == nil {
		return nil
	}
	return v.items
}

// reference is where a part refers to, empty for none. One that is very long leads nowhere,
// and would take time each time.
func (v *value) reference() string {
	if to := v.at("$ref"); to != nil && to.kind == text && len(to.text) <= longestText {
		return to.text
	}
	return ""
}

// find is the place in the document that a reference points to, nil for none.
func (d *document) find(reference string) *value { return d.follow(reference, longestChain) }

// follow finds a place, with at most some references on the way there.
func (d *document) follow(reference string, chain int) *value {
	path, found := strings.CutPrefix(reference, "#/")
	if !found {
		return nil
	}
	at := d.root
	for name := range strings.SplitSeq(path, "/") {
		if d.left--; at == nil || chain < 0 || d.isOver() {
			return nil
		}
		name = unescaped(name)
		if at.kind == list {
			index, err := strconv.Atoi(name)
			if err != nil || index < 0 || index >= len(at.items) {
				return nil
			}
			at = at.items[index]
			continue
		}
		if to := at.reference(); to != "" && at.at(name) == nil {
			chain--
			at = d.follow(to, chain)
		}
		at = at.at(name)
	}
	return at
}

func unescaped(name string) string {
	if plain, err := url.PathUnescape(name); err == nil {
		name = plain
	}
	return strings.NewReplacer("~1", "/", "~0", "~").Replace(name)
}

func escaped(name string) string {
	return url.PathEscape(strings.NewReplacer("~", "~0", "/", "~1").Replace(name))
}

// longestChain is how many references may follow each other.
const longestChain = 16

// whole is a part with what it refers to. What stands beside the reference counts
// first.
func (d *document) whole(part *value) *value {
	for range longestChain {
		d.spend(part, part.at("$ref"))
		to := d.find(part.reference())
		if to != nil && to.kind == truth {
			// It is a schema that allows nothing, or everything.
			if to.isTrue() {
				return part.without("$ref")
			}
			return to
		}
		if to == nil || to.kind != names {
			break
		}
		if len(part.names) == 1 {
			part = to
			continue
		}
		d.spend(to)
		both := &value{kind: names, parts: map[string]*value{}}
		for _, from := range []*value{part, to} {
			for _, name := range from.names {
				isOwn := from == part && name == "$ref"
				if !isOwn && both.parts[name] == nil {
					both.set(name, from.parts[name])
				}
			}
		}
		part = both
	}
	return part
}

// without is a map with some names left out.
func (v *value) without(left ...string) *value {
	rest := &value{kind: names, parts: map[string]*value{}}
	for _, name := range v.names {
		if !slices.Contains(left, name) {
			rest.set(name, v.parts[name])
		}
	}
	return rest
}

// schema is a schema as OpenAPI 3.1 and later write it, so that a vendor who moves to
// those changes nothing.
func schema(part *value) *value {
	if part.kind != names {
		return part
	}
	if may := part.at("nullable"); may != nil {
		part = withNull(part, may.isTrue())
	}
	for exclusive, limit := range map[string]string{"exclusiveMinimum": "minimum", "exclusiveMaximum": "maximum"} {
		is := part.at(exclusive)
		if is == nil || is.kind != truth {
			continue
		}
		amount := part.at(limit)
		part = part.without(exclusive)
		if is.isTrue() && amount != nil {
			part = part.without(limit)
			part.set(exclusive, amount)
		}
	}
	return part
}

// withNull is a schema with nullable written as null among what it allows. nullable stays
// beside what else can refuse null, such as a reference: a rule judges it there.
func withNull(part *value, isAllowed bool) *value {
	rest := part.without("nullable")
	if !isAllowed {
		return rest
	}
	kinds, values, choices := rest.at("type"), rest.at("enum"), rest.at("anyOf")
	if kinds != nil && !slices.Contains(typesOf(kinds), "null") {
		rest.set("type", &value{kind: list, items: []*value{kinds, {kind: text, text: "null"}}})
	}
	if values != nil && !slices.ContainsFunc(values.items, func(one *value) bool { return one.kind == null }) {
		rest.set("enum", &value{kind: list, items: append(slices.Clone(values.items), &value{kind: null, text: "null"}), size: values.size})
	}
	if kinds != nil || values != nil {
		return rest
	}
	if choices != nil && rest.at("$ref") == nil {
		nothing := &value{kind: names, parts: map[string]*value{}}
		nothing.set("type", &value{kind: text, text: "null"})
		rest.set("anyOf", &value{kind: list, items: append(slices.Clone(choices.items), nothing), size: choices.size})
		return rest
	}
	return part
}

// longestText is how much of a value is shown.
const longestText = 2000

// shown is a value for the reader: a text as it is, and anything with parts as JSON.
func shown(v *value) string {
	if v == nil {
		return ""
	}
	written := beginningOf(v.text)
	if v.kind == list || v.kind == names {
		var all strings.Builder
		v.write(&all)
		written = all.String()
	}
	return cut(written, longestText)
}

// beginningOf is enough of a text to cut it: a very long one would take time each time.
func beginningOf(text string) string { return text[:min(len(text), (longestText+1)*utf8.UTFMax)] }

// cut is a text with at most some letters.
func cut(text string, most int) string {
	if letters := []rune(beginningOf(text)); len(letters) > most {
		return string(letters[:most]) + "…"
	}
	return text
}

// write writes a value as JSON, and stops after what is shown of it: a small file can
// have a value that is endless once written.
func (v *value) write(to *strings.Builder) {
	if to.Len() > longestText*utf8.UTFMax {
		return
	}
	switch v.kind {
	case names:
		for i, name := range v.names {
			to.WriteString(map[bool]string{true: "{", false: ","}[i == 0])
			quote(to, name)
			to.WriteString(":")
			v.parts[name].write(to)
		}
		to.WriteString(map[bool]string{true: "{}", false: "}"}[len(v.names) == 0])
	case list:
		to.WriteString("[")
		for i, item := range v.items {
			if i > 0 {
				to.WriteString(",")
			}
			item.write(to)
		}
		to.WriteString("]")
	case text:
		quote(to, v.text)
	default:
		to.WriteString(v.text)
	}
}

func quote(to *strings.Builder, text string) {
	// Only a text that is not UTF-8 is refused: a letter cut in two, which is not shown.
	quoted, _ := jsontext.AppendQuote(nil, beginningOf(text))
	to.Write(quoted)
}
