// Package yamldoc reads, changes and writes the YAML or JSON file of an API spec,
// for the packages that convert one. It keeps the order of what they leave alone.
package yamldoc

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"iter"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ErrUnclear is returned for what has no meaning, or more than one.
var ErrUnclear = errors.New("the file cannot be converted to OpenAPI 3.2 without a guess")

// Document is a file that is read.
type Document struct {
	node *yaml.Node
	// Escaped says that the file is JSON that a YAML reader does not take. JSON may
	// write a character such as an emoji as two \u codes, and a slash as \/.
	Escaped bool
	json    bool
}

// Read reads YAML or JSON. A file that is neither has no root.
func Read(file []byte) Document {
	node := &yaml.Node{}
	if yaml.Unmarshal(file, node) == nil {
		return documentOf(node, false)
	}
	plain, err := jsontext.AppendFormat(nil, file)
	node = &yaml.Node{}
	if err != nil || yaml.Unmarshal(plain, node) != nil {
		return Document{}
	}
	return documentOf(node, true)
}

func documentOf(node *yaml.Node, escaped bool) Document {
	d := Document{node: node, Escaped: escaped}
	d.json = d.Root() != nil && d.Root().Style == yaml.FlowStyle
	return d
}

// Root is the value that the whole file is, nil for none.
func (d Document) Root() *yaml.Node {
	if d.node == nil || len(d.node.Content) != 1 {
		return nil
	}
	return d.node.Content[0]
}

// ToldWrittenOut says what WriteOut did.
const ToldWrittenOut = "what YAML names with & and uses with * or <<: written out"

// WriteOut writes out what YAML names with & and uses with * and <<, so that each
// use can change alone, and says in how many places.
func (d Document) WriteOut() (places int, err error) {
	names := writtenOut{open: map[*yaml.Node]bool{}}
	err = names.write(d.node)
	return names.places, err
}

// DropComments leaves out all comments, and says whether there was any.
func (d Document) DropComments() bool { return dropComments(d.node) }

func dropComments(node *yaml.Node) bool {
	dropped := node.HeadComment+node.LineComment+node.FootComment != ""
	node.HeadComment, node.LineComment, node.FootComment = "", "", ""
	for _, one := range node.Content {
		dropped = dropComments(one) || dropped
	}
	return dropped
}

// Bytes gives the file as YAML.
func (d Document) Bytes() ([]byte, error) {
	var out bytes.Buffer
	err := d.Write(&out)
	return out.Bytes(), err
}

// Write writes the file as YAML, piece by piece.
func (d Document) Write(to io.Writer) error {
	restyle(d.node, d.json)
	encoder := yaml.NewEncoder(to)
	encoder.SetIndent(2)
	return errors.Join(encoder.Encode(d.node), encoder.Close())
}

// restyle has the file written so that it stays the same text for a reader:
// JSON over lines, as it would be one endless line. The YAML writer adds an empty
// line to a text written with > in which a line begins with a space, so that is
// written with | instead.
func restyle(node *yaml.Node, json bool) {
	if json && node.Kind != yaml.ScalarNode {
		node.Style = 0
	}
	if node.Style == yaml.FoldedStyle && (strings.Contains(node.Value, "\n ") || strings.Contains(node.Value, "\n\t")) {
		node.Style = yaml.LiteralStyle
	}
	for _, one := range node.Content {
		restyle(one, json)
	}
}

// Places adds to a text in how many places it is so.
func Places(text string, count int) string {
	if count == 1 {
		return text + " (1 place)"
	}
	return fmt.Sprintf("%s (%d places)", text, count)
}

// At is the part of root a reference points to, nil for none.
func At(root *yaml.Node, reference string) *yaml.Node {
	way := Way(root, reference)
	if len(way) == 0 {
		return nil
	}
	return way[len(way)-1]
}

// Way is each part of root on the way to what a reference points to, that last. It
// is empty when there is nothing.
func Way(root *yaml.Node, reference string) []*yaml.Node {
	path, found := strings.CutPrefix(reference, "#/")
	if !found {
		return nil
	}
	var way []*yaml.Node
	for name := range strings.SplitSeq(path, "/") {
		if at, err := strconv.Atoi(name); err == nil && root.Kind == yaml.SequenceNode && at >= 0 && at < len(root.Content) {
			root = root.Content[at]
		} else {
			root = ValueOf(root, strings.NewReplacer("~1", "/", "~0", "~").Replace(name))
		}
		if root == nil {
			return nil
		}
		way = append(way, root)
	}
	return way
}

// RulesOf are the keywords of a schema that say which values it takes. The
// others only describe it, or are marks such as x-hotline-redact.
func RulesOf(schema *yaml.Node) []string {
	var rules []string
	for key := range All(schema) {
		if !Describes(key) && key != "xml" && !strings.HasPrefix(key, "x-hotline-") {
			rules = append(rules, key)
		}
	}
	return rules
}

// Describes says whether a keyword of a schema only tells a reader about it. All
// x- keywords do, but the marks of Hotline.
func Describes(key string) bool {
	switch key {
	case "title", "description", "default", "example", "examples", "deprecated", "readOnly", "writeOnly", "externalDocs", "$comment":
		return true
	}
	return strings.HasPrefix(key, "x-") && !strings.HasPrefix(key, "x-hotline-")
}

// ValueOf is the value of a key in a map, or nil.
func ValueOf(node *yaml.Node, key string) *yaml.Node {
	if node == nil {
		return nil
	}
	if i := indexOf(node, key); i >= 0 {
		return node.Content[i+1]
	}
	return nil
}

// Take removes a key from a map and gives its value, nil when it has none.
func Take(node *yaml.Node, key string) *yaml.Node {
	i := indexOf(node, key)
	if i < 0 {
		return nil
	}
	value := node.Content[i+1]
	node.Content = slices.Delete(node.Content, i, i+2)
	return value
}

func indexOf(node *yaml.Node, key string) int {
	if node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				return i
			}
		}
	}
	return -1
}

// Text is a value that is a text.
func Text(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

// SchemasIn are the schemas directly inside a schema.
func SchemasIn(schema *yaml.Node) []*yaml.Node {
	if schema.Kind != yaml.MappingNode {
		return nil
	}
	var inside []*yaml.Node
	for i := 0; i < len(schema.Content); i += 2 {
		value := schema.Content[i+1]
		switch schema.Content[i].Value {
		case "properties", "patternProperties", "dependentSchemas", "$defs", "definitions":
			if value.Kind == yaml.MappingNode {
				for j := 1; j < len(value.Content); j += 2 {
					inside = append(inside, value.Content[j])
				}
			}
		case "items", "prefixItems", "contains", "additionalProperties", "propertyNames", "unevaluatedItems", "unevaluatedProperties", "contentSchema",
			"allOf", "anyOf", "oneOf", "not", "if", "then", "else":
			if value.Kind == yaml.SequenceNode {
				inside = append(inside, value.Content...)
			} else {
				inside = append(inside, value)
			}
		}
	}
	return inside
}

// NewMap is an empty map.
func NewMap() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode} }

// NewList is a list of values.
func NewList(values ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Content: values}
}

// Add puts a key with its value at the end of a map; nil is no value.
func Add(node *yaml.Node, key string, value *yaml.Node) {
	if value != nil {
		node.Content = append(node.Content, Text(key), value)
	}
}

// All gives each key of a map with its value, and nothing for what is no map.
func All(node *yaml.Node) iter.Seq2[string, *yaml.Node] {
	return func(yield func(string, *yaml.Node) bool) {
		if node == nil || node.Kind != yaml.MappingNode {
			return
		}
		for i := 0; i < len(node.Content); i += 2 {
			if !yield(node.Content[i].Value, node.Content[i+1]) {
				return
			}
		}
	}
}
