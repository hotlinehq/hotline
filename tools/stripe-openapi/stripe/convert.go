// Package stripe rewrites Stripe's own OpenAPI spec, written in OpenAPI 3.0,
// to the OpenAPI 3.2 the proxy reads (Peter, 2026-11-23, webhooks Q1).
//
// The spec is taken as Stripe wrote it. Only what 3.0 and 3.2 say
// differently is rewritten, and only what the proxy reads is kept, both by
// hotline-spec-convert. Stripe's own x- fields go too, so nothing in them
// changes what is checked (Q3): every list of allowed values is checked as
// given. An x- field the tool
// does not know stops it, rather than being dropped unseen.
package stripe

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/openapi"
)

var (
	// ErrNotOlder is returned for a file that is not an OpenAPI 3.0 or 3.1 spec.
	ErrNotOlder = errors.New("not an OpenAPI 3.0 or 3.1 spec")
	// ErrUnknownExtension is returned for an x- field that is not one of
	// Stripe's known ones, so a new one is looked at, not dropped unseen.
	ErrUnknownExtension = errors.New("an x- field the tool does not know")
	// ErrUnknownPathValue is returned for a safe name no path value has.
	ErrUnknownPathValue = errors.New("no path value has this name")
)

// Options are the choices the tool takes beside the spec.
type Options struct {
	// SafePathValues names the path values to mark x-hotline-redact: false,
	// so records show them, such as webhook_endpoint for a we_ id. Every
	// other path value stays hidden.
	SafePathValues []string
	// SecretPathValues names the path values to mark x-hotline-redact:
	// true. Records hide every unmarked path value, but the file under
	// content: full hides only those marked true, so a path value that is
	// itself a secret, such as an ephemeral key, is named here.
	SecretPathValues []string
}

// stripeExtension says whether key is one of the x- fields Stripe's spec
// holds, all dropped: the spec is taken as written (Q3). Any other x-
// field stops the tool.
func stripeExtension(key string) bool {
	switch key {
	case "x-expandableFields", "x-expansionResources", "x-resourceId", "x-stripeBypassValidation", "x-stripeSpecFilename":
		return true
	}
	return false
}

// namesKeys says whether the map under key has names for keys, not
// keywords: a property, a schema or a form field may be called x-id.
func namesKeys(key string) bool {
	return key == "properties" || key == "schemas" || key == "encoding"
}

// Convert returns the 3.2 spec for Stripe's 3.0 spec in data.
func Convert(data []byte, options Options) ([]byte, error) {
	var given yaml.Node
	if yaml.Unmarshal(data, &given) != nil || len(given.Content) == 0 || !isOlder(valueOf(given.Content[0], "openapi")) {
		return nil, ErrNotOlder
	}
	if err := checkExtensions(&given, false); err != nil {
		return nil, err
	}
	converted, _, err := openapi.Convert(data)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(converted, &doc); err != nil {
		return nil, fmt.Errorf("read the converted spec: %w", err)
	}
	paths := valueOf(doc.Content[0], "paths")
	if err := markPathValues(paths, options.SafePathValues, "false"); err != nil {
		return nil, err
	}
	if err := markPathValues(paths, options.SecretPathValues, "true"); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&doc); err != nil {
		return nil, err
	}
	return out.Bytes(), encoder.Close()
}

func isOlder(version *yaml.Node) bool {
	return version != nil && (strings.HasPrefix(version.Value, "3.0.") || strings.HasPrefix(version.Value, "3.1."))
}

// checkExtensions stops at an x- field the tool does not know, in one node or
// in anything inside it. keysAreNames is true for a map whose keys are names
// (see namesKeys), where a key called x-id is a name and not a keyword.
func checkExtensions(node *yaml.Node, keysAreNames bool) error {
	if node.Kind != yaml.MappingNode {
		for _, item := range node.Content {
			if err := checkExtensions(item, false); err != nil {
				return err
			}
		}
		return nil
	}
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if !keysAreNames && stripeExtension(key.Value) {
			continue
		}
		if !keysAreNames && strings.HasPrefix(key.Value, "x-") {
			return fmt.Errorf("%w: line %d: %s", ErrUnknownExtension, key.Line, key.Value)
		}
		if err := checkExtensions(value, !keysAreNames && namesKeys(key.Value)); err != nil {
			return err
		}
	}
	return nil
}

// markPathValues marks the named path values of every route
// x-hotline-redact: redact, true or false. A name no path value has stops
// the tool, so a typo shows.
func markPathValues(paths *yaml.Node, names []string, redact string) error {
	found := map[string]bool{}
	for _, route := range mapValues(paths) {
		for _, operation := range mapValues(route) {
			for _, parameter := range listItems(valueOf(operation, "parameters")) {
				in, name := valueOf(parameter, "in"), valueOf(parameter, "name")
				if in == nil || name == nil || in.Value != "path" || !slices.Contains(names, name.Value) {
					continue
				}
				parameter.Content = append(parameter.Content, text("x-hotline-redact"), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: redact})
				found[name.Value] = true
			}
		}
	}
	for _, name := range names {
		if !found[name] {
			return fmt.Errorf("%w: %s", ErrUnknownPathValue, name)
		}
	}
	return nil
}

// valueOf is the value of key in a map, or nil.
func valueOf(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

// mapValues are the values of a map, or none.
func mapValues(node *yaml.Node) []*yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	values := make([]*yaml.Node, 0, len(node.Content)/2)
	for i := 1; i < len(node.Content); i += 2 {
		values = append(values, node.Content[i])
	}
	return values
}

// listItems are the items of a list, or none.
func listItems(node *yaml.Node) []*yaml.Node {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil
	}
	return node.Content
}

// text is a plain text node.
func text(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}
