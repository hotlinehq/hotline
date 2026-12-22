// Package openapi rewrites an OpenAPI 3.0 or 3.1 file to 3.2, the version
// Hotline reads (Peter, 2026-12-21 and 2026-12-23). Only what the versions say
// differently changes, and each change is told. What cannot be rewritten without
// a guess is an error.
package openapi

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	// ErrSwagger is returned for a file of the version before OpenAPI 3.0.
	ErrSwagger = errors.New("the file is Swagger 2.0, and Hotline converts OpenAPI 3.0 and 3.1: write it as OpenAPI 3 first")
	// ErrUnclear is returned for a keyword whose value has no meaning.
	ErrUnclear = errors.New("the file cannot be converted to OpenAPI 3.2 without a guess")
)

const newVersion = "3.2.0"

// Convert gives an OpenAPI 3.0 or 3.1 file as OpenAPI 3.2, in YAML, and says
// what changed. Without a change there is no converted file: the file is 3.2, or
// none that Convert knows, such as text that is not YAML.
func Convert(file []byte) (converted []byte, changes []string, err error) {
	document, escaped := read(file)
	root := rootOf(document)
	if valueOf(root, "swagger") != nil {
		return nil, nil, ErrSwagger
	}
	version := valueOf(root, "openapi")
	if version == nil {
		return nil, nil, nil
	}
	is30, is31 := isVersion(version.Value, "3.0"), isVersion(version.Value, "3.1")
	c := converter{root: root, parts: partsOf(), refAlone: is30, seen: map[*yaml.Node]bool{}, counts: map[change]int{}}
	if escaped {
		c.counts[jsonForYAML] = 1
	}
	if is30 || is31 {
		names := writtenOut{open: map[*yaml.Node]bool{}}
		if err := names.write(document); err != nil {
			return nil, nil, err
		}
		c.counts[yamlNames] = names.places
		changes = append(changes, fmt.Sprintf("the version is %s, and was %s", newVersion, version.Value))
		*version = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: newVersion, Style: version.Style}
		c.rewrite(root, inDocument)
	}
	if len(c.problems) > 0 {
		return nil, nil, errors.Join(c.problems...)
	}
	changes = append(changes, c.changes()...)
	if len(changes) == 0 {
		return nil, nil, nil
	}
	restyle(document, root.Style == yaml.FlowStyle)
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	err = errors.Join(encoder.Encode(document), encoder.Close())
	return out.Bytes(), changes, err
}

func isVersion(version, minor string) bool {
	return version == minor || strings.HasPrefix(version, minor+".")
}

// read reads YAML or JSON, and says whether it is JSON that a YAML reader does
// not take. JSON may write a character such as an emoji as two \u codes, and a
// slash as \/.
func read(file []byte) (document *yaml.Node, escaped bool) {
	document = &yaml.Node{}
	if yaml.Unmarshal(file, document) == nil {
		return document, false
	}
	plain, err := jsontext.AppendFormat(nil, file)
	if err != nil {
		return nil, false
	}
	document = &yaml.Node{}
	if yaml.Unmarshal(plain, document) != nil {
		return nil, false
	}
	return document, true
}

func rootOf(document *yaml.Node) *yaml.Node {
	if document == nil || len(document.Content) != 1 {
		return nil
	}
	return document.Content[0]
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

// change is one kind of change that Convert makes.
type change int

const (
	nullType change = iota
	nullChoice
	nullNothing
	numberBound
	besideRef
	yamlNames
	jsonForYAML
)

// changes says what was changed, and in how many places.
func (c *converter) changes() []string {
	var told []string
	for kind, text := range []string{
		nullType:    "nullable: true: null is one of the types and values now",
		nullChoice:  "nullable: true beside a $ref, allOf, anyOf, oneOf or the like: null is a choice now",
		nullNothing: "nullable that changes nothing: left out",
		numberBound: "exclusiveMinimum or exclusiveMaximum that is true or false: the number itself now, or left out",
		besideRef:   "keywords beside a $ref, which OpenAPI 3.0 ignores: left out",
		yamlNames:   "what YAML names with & and uses with * or <<: written out",
		jsonForYAML: `JSON that a YAML reader does not take, such as an emoji in two \u codes: written as YAML`,
	} {
		switch count := c.counts[change(kind)]; {
		case count == 0:
		case change(kind) == jsonForYAML:
			told = append(told, text)
		case count == 1:
			told = append(told, text+" (1 place)")
		default:
			told = append(told, fmt.Sprintf("%s (%d places)", text, count))
		}
	}
	return told
}

// place says what a part of the file is, and so what its keys mean.
type place int

const (
	inDocument place = iota
	inComponents
	inPathItem
	inOperation
	inParameter
	inBody
	inResponse
	inMedia
	inEncoding
	inSchema
	// named is added to a place for a map from names to such parts.
	named place = 100
)

// partsOf gives the keys of each place that lead to a schema. The parts of a list
// are those of the place itself.
func partsOf() map[place]map[string]place {
	return map[place]map[string]place{
		inDocument: {"paths": named + inPathItem, "webhooks": named + inPathItem, "components": inComponents},
		inComponents: {
			"schemas": named + inSchema, "responses": named + inResponse, "parameters": named + inParameter, "requestBodies": named + inBody,
			"headers": named + inParameter, "callbacks": named + named + inPathItem, "pathItems": named + inPathItem,
		},
		inPathItem: {
			"parameters": inParameter, "get": inOperation, "put": inOperation, "post": inOperation, "delete": inOperation,
			"options": inOperation, "head": inOperation, "patch": inOperation, "trace": inOperation,
		},
		inOperation: {"parameters": inParameter, "requestBody": inBody, "responses": named + inResponse, "callbacks": named + named + inPathItem},
		inParameter: {"schema": inSchema, "content": named + inMedia},
		inBody:      {"content": named + inMedia},
		inResponse:  {"content": named + inMedia, "headers": named + inParameter},
		inMedia:     {"schema": inSchema, "encoding": named + inEncoding},
		inEncoding:  {"headers": named + inParameter},
		inSchema: {
			"properties": named + inSchema, "patternProperties": named + inSchema, "dependentSchemas": named + inSchema, "$defs": named + inSchema,
			"items": inSchema, "prefixItems": inSchema, "contains": inSchema, "additionalProperties": inSchema, "propertyNames": inSchema,
			"unevaluatedItems": inSchema, "unevaluatedProperties": inSchema, "contentSchema": inSchema,
			"allOf": inSchema, "anyOf": inSchema, "oneOf": inSchema, "not": inSchema, "if": inSchema, "then": inSchema, "else": inSchema,
		},
	}
}

type converter struct {
	root  *yaml.Node
	parts map[place]map[string]place
	// refAlone says that what is beside a $ref counts for nothing, as in 3.0.
	refAlone bool
	seen     map[*yaml.Node]bool
	counts   map[change]int
	problems []error
}

// rewrite rewrites a part of the file, all that is in it, and what it refers to:
// that may be where no other part leads.
func (c *converter) rewrite(node *yaml.Node, here place) {
	if c.seen[node] {
		return
	}
	c.seen[node] = true
	if node.Kind == yaml.SequenceNode {
		for _, one := range node.Content {
			c.rewrite(one, here)
		}
	}
	if node.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i < len(node.Content); i += 2 {
		if here >= named {
			c.rewrite(node.Content[i+1], here-named)
		} else if inside, leads := c.parts[here][node.Content[i].Value]; leads {
			c.rewrite(node.Content[i+1], inside)
		}
	}
	if here >= named {
		return
	}
	if to := c.at(valueOf(node, "$ref")); to != nil {
		c.rewrite(to, here)
	}
	if here == inSchema {
		c.schema(node)
	}
}

// at is the part of the file a reference points to, nil for none.
func (c *converter) at(reference *yaml.Node) *yaml.Node {
	if reference == nil {
		return nil
	}
	path, found := strings.CutPrefix(reference.Value, "#/")
	if !found {
		return nil
	}
	to := c.root
	for name := range strings.SplitSeq(path, "/") {
		to = valueOf(to, strings.NewReplacer("~1", "/", "~0", "~").Replace(name))
	}
	return to
}

// schema rewrites the keywords of one schema.
func (c *converter) schema(schema *yaml.Node) {
	nullable := take(schema, "nullable")
	if rules := rulesOf(schema); c.refAlone && valueOf(schema, "$ref") != nil && len(rules) > 1 {
		c.counts[besideRef]++
		for _, rule := range rules {
			if rule != "$ref" {
				take(schema, rule)
			}
		}
	}
	c.bound(schema, "exclusiveMinimum", "minimum")
	c.bound(schema, "exclusiveMaximum", "maximum")
	switch {
	case nullable == nil:
	case nullable.Tag != "!!bool":
		c.problems = append(c.problems, fmt.Errorf("%w: line %d: nullable is %q, not true or false", ErrUnclear, nullable.Line, nullable.Value))
	case !isTrue(nullable):
		c.counts[nullNothing]++
	default:
		c.counts[allowNull(schema)]++
	}
}

// bound writes a limit that is itself not allowed as a number: before 3.1, a
// true beside the limit said so.
func (c *converter) bound(schema *yaml.Node, exclusive, limit string) {
	excludes := valueOf(schema, exclusive)
	if excludes == nil || excludes.Tag != "!!bool" {
		return
	}
	c.counts[numberBound]++
	number := valueOf(schema, limit)
	if !isTrue(excludes) || number == nil {
		take(schema, exclusive)
		return
	}
	*excludes = *number
	take(schema, limit)
}

// allowNull has a schema take null too, and says how. The keywords that say
// nothing of null, such as properties, stay where they are, so that a reference to
// what is in them still finds it.
func allowNull(schema *yaml.Node) change {
	did := nullNothing
	if kinds := valueOf(schema, "type"); kinds != nil {
		did = nullType
		if kinds.Kind == yaml.ScalarNode {
			*kinds = yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle, Content: []*yaml.Node{text(kinds.Value)}}
		}
		if !slices.ContainsFunc(kinds.Content, func(kind *yaml.Node) bool { return kind.Value == "null" }) {
			kinds.Content = append(kinds.Content, text("null"))
		}
	}
	if values := valueOf(schema, "enum"); values != nil {
		did = nullType
		if !slices.ContainsFunc(values.Content, func(value *yaml.Node) bool { return value.Tag == "!!null" }) {
			values.Content = append(values.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"})
		}
	}
	var refuse []string
	for i := 0; i < len(schema.Content); i += 2 {
		if key := schema.Content[i].Value; mayRefuseNull(key) {
			refuse = append(refuse, key)
		}
	}
	switch {
	case len(refuse) == 0:
		return did
	case len(refuse) == 1 && refuse[0] == "anyOf":
		choices := valueOf(schema, "anyOf")
		choices.Content = append(choices.Content, nullSchema())
		return nullChoice
	}
	if did == nullNothing {
		// The mark needs the type of its field beside it, which one of these gives.
		refuse = append(refuse, "x-hotline-record")
	}
	choice := &yaml.Node{Kind: yaml.MappingNode}
	for _, keyword := range refuse {
		if value := take(schema, keyword); value != nil {
			choice.Content = append(choice.Content, text(keyword), value)
		}
	}
	schema.Content = append(schema.Content, text("anyOf"), &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{choice, nullSchema()}})
	return nullChoice
}

// mayRefuseNull says whether a keyword, other than a list of types or values, can
// refuse null, or belongs to one that can.
func mayRefuseNull(keyword string) bool {
	switch keyword {
	case "$ref", "$dynamicRef", "allOf", "anyOf", "oneOf", "discriminator", "not", "const", "if", "then", "else":
		return true
	}
	return false
}

// rulesOf are the keywords of a schema that say which values it takes. The
// others only describe it, or are marks such as x-hotline-redact.
func rulesOf(schema *yaml.Node) []string {
	var rules []string
	for i := 0; i < len(schema.Content); i += 2 {
		switch key := schema.Content[i].Value; key {
		case "title", "description", "default", "example", "examples", "deprecated", "readOnly", "writeOnly", "externalDocs", "xml", "$comment":
		default:
			if !strings.HasPrefix(key, "x-") {
				rules = append(rules, key)
			}
		}
	}
	return rules
}

func nullSchema() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: []*yaml.Node{text("type"), text("null")}}
}

// isTrue takes True and TRUE too, as YAML does.
func isTrue(node *yaml.Node) bool { return strings.EqualFold(node.Value, "true") }

// valueOf is the value of a key in a map, or nil.
func valueOf(node *yaml.Node, key string) *yaml.Node {
	if node == nil {
		return nil
	}
	if i := indexOf(node, key); i >= 0 {
		return node.Content[i+1]
	}
	return nil
}

// take removes a key from a map and gives its value, nil when it has none.
func take(node *yaml.Node, key string) *yaml.Node {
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

func text(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}
