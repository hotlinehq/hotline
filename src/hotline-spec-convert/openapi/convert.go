// Package openapi rewrites an OpenAPI 3.0 or 3.1 file to 3.2, the version
// Hotline reads (Peter, 2026-12-21 and 2026-12-23). Only what the versions say
// differently changes, and each change is told. What cannot be rewritten without
// a guess is an error.
package openapi

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/internal/trim"
	"hotline-spec-convert/internal/yamldoc"
)

var (
	// ErrSwagger is returned for a file of the version before OpenAPI 3.0.
	ErrSwagger = errors.New("the file is Swagger 2.0, and Hotline converts OpenAPI 3.0 and 3.1: write it as OpenAPI 3 first")
	// ErrUnclear is returned for a keyword whose value has no meaning.
	ErrUnclear = yamldoc.ErrUnclear
)

const newVersion = "3.2.0"

// Convert gives an OpenAPI 3 file as OpenAPI 3.2, in YAML, with only what the proxy
// reads, and says what changed. Without a change there is no converted file: the
// file is so already, or none that Convert knows, such as text that is not YAML.
func Convert(file []byte) (converted []byte, changes []string, err error) {
	document := yamldoc.Read(file)
	root := document.Root()
	if yamldoc.ValueOf(root, "swagger") != nil {
		return nil, nil, ErrSwagger
	}
	version := yamldoc.ValueOf(root, "openapi")
	if version == nil {
		return nil, nil, nil
	}
	is30, is31 := isVersion(version.Value, "3.0"), isVersion(version.Value, "3.1")
	if !is30 && !is31 && !isVersion(version.Value, "3.2") {
		return nil, nil, nil
	}
	c := converter{root: root, parts: partsOf(), refAlone: is30, seen: map[*yaml.Node]bool{}, counts: map[change]int{}}
	if document.Escaped {
		c.counts[jsonForYAML] = 1
	}
	if c.counts[yamlNames], err = document.WriteOut(); err != nil {
		return nil, nil, err
	}
	trimmed := trim.File(document)
	if is30 || is31 {
		changes = append(changes, fmt.Sprintf("the version is %s, and was %s", newVersion, version.Value))
		*version = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: newVersion, Style: version.Style}
		c.rewrite(root, inDocument)
	}
	if len(c.problems) > 0 {
		return nil, nil, errors.Join(c.problems...)
	}
	changes = append(changes, c.changes()...)
	if trimmed {
		changes = append(changes, trim.Told)
	}
	if len(changes) == 0 {
		return nil, nil, nil
	}
	converted, err = document.Bytes()
	return converted, changes, err
}

func isVersion(version, minor string) bool {
	return version == minor || strings.HasPrefix(version, minor+".")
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
		default:
			told = append(told, yamldoc.Places(text, count))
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
		inDocument: {"paths": named + inPathItem, "components": inComponents},
		inComponents: {
			"schemas": named + inSchema, "responses": named + inResponse, "parameters": named + inParameter, "requestBodies": named + inBody,
			"headers": named + inParameter, "pathItems": named + inPathItem,
		},
		inPathItem: {
			"parameters": inParameter, "get": inOperation, "put": inOperation, "post": inOperation, "delete": inOperation,
			"options": inOperation, "head": inOperation, "patch": inOperation, "trace": inOperation,
		},
		inOperation: {"parameters": inParameter, "requestBody": inBody, "responses": named + inResponse},
		inParameter: {"schema": inSchema, "content": named + inMedia},
		inBody:      {"content": named + inMedia},
		inResponse:  {"content": named + inMedia, "headers": named + inParameter},
		inMedia:     {"schema": inSchema, "encoding": named + inEncoding},
		inEncoding:  {"headers": named + inParameter},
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
	if reference := yamldoc.ValueOf(node, "$ref"); reference != nil {
		if to := yamldoc.At(c.root, reference.Value); to != nil {
			c.rewrite(to, here)
		}
	}
	if here == inSchema {
		for _, one := range yamldoc.SchemasIn(node) {
			c.rewrite(one, inSchema)
		}
		c.schema(node)
	}
}

// schema rewrites the keywords of one schema.
func (c *converter) schema(schema *yaml.Node) {
	nullable := yamldoc.Take(schema, "nullable")
	if rules := yamldoc.RulesOf(schema); c.refAlone && yamldoc.ValueOf(schema, "$ref") != nil && len(rules) > 1 {
		c.counts[besideRef]++
		for _, rule := range rules {
			if rule != "$ref" {
				yamldoc.Take(schema, rule)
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
	excludes := yamldoc.ValueOf(schema, exclusive)
	if excludes == nil || excludes.Tag != "!!bool" {
		return
	}
	c.counts[numberBound]++
	number := yamldoc.ValueOf(schema, limit)
	if !isTrue(excludes) || number == nil {
		yamldoc.Take(schema, exclusive)
		return
	}
	*excludes = *number
	yamldoc.Take(schema, limit)
}

// allowNull has a schema take null too, and says how. The keywords that say
// nothing of null, such as properties, stay where they are, so that a reference to
// what is in them still finds it.
func allowNull(schema *yaml.Node) change {
	did := nullNothing
	if kinds := yamldoc.ValueOf(schema, "type"); kinds != nil {
		did = nullType
		if kinds.Kind == yaml.ScalarNode {
			*kinds = yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle, Content: []*yaml.Node{yamldoc.Text(kinds.Value)}}
		}
		if !slices.ContainsFunc(kinds.Content, func(kind *yaml.Node) bool { return kind.Value == "null" }) {
			kinds.Content = append(kinds.Content, yamldoc.Text("null"))
		}
	}
	if values := yamldoc.ValueOf(schema, "enum"); values != nil {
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
		choices := yamldoc.ValueOf(schema, "anyOf")
		choices.Content = append(choices.Content, nullSchema())
		return nullChoice
	}
	if did == nullNothing {
		// The mark needs the type of its field beside it, which one of these gives.
		refuse = append(refuse, "x-hotline-record")
	}
	choice := &yaml.Node{Kind: yaml.MappingNode}
	for _, keyword := range refuse {
		if value := yamldoc.Take(schema, keyword); value != nil {
			choice.Content = append(choice.Content, yamldoc.Text(keyword), value)
		}
	}
	schema.Content = append(schema.Content, yamldoc.Text("anyOf"), &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{choice, nullSchema()}})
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

func nullSchema() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: []*yaml.Node{yamldoc.Text("type"), yamldoc.Text("null")}}
}

// isTrue takes True and TRUE too, as YAML does.
func isTrue(node *yaml.Node) bool { return strings.EqualFold(node.Value, "true") }
