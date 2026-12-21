// Package overlay applies OpenAPI Overlay 1.1 files to a spec, and makes an
// overlay that turns one spec into another. Targets are always read as
// standard JSONPath (RFC 9535). The package works on the YAML tree of the
// spec, so the order of its keys is kept.
package overlay

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ErrInvalid marks an overlay, or a spec given to Make, the proxy cannot use.
var ErrInvalid = errors.New("overlay refused")

// File is one overlay file: the name problems name it by, and its content.
type File struct {
	Name string
	Data []byte
}

// Apply applies the overlays to the spec, in order, and returns the merged
// spec. An action whose target matches nothing does nothing, as the format
// says, and gets a warning instead.
func Apply(spec []byte, files []File) ([]byte, []string, error) {
	root, err := readSpec(spec)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the spec is not YAML or JSON: %w", ErrInvalid, err)
	}
	var warnings []string
	for _, f := range files {
		d, err := readDocument(f)
		if err != nil {
			return nil, nil, err
		}
		w, err := d.applyTo(root)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %s, %w", ErrInvalid, f.Name, err)
		}
		for _, warning := range w {
			warnings = append(warnings, fmt.Sprintf("overlay %s, %s", f.Name, warning))
		}
	}
	keepFoldedText(root)
	merged, err := yaml.Marshal(root)
	return merged, warnings, err
}

// Make returns an overlay, version 1.1, that turns the spec from into the
// spec to. It applies the overlay to from before returning it, and refuses
// one that does not give to.
func Make(title string, from, to File) ([]byte, error) {
	var nodes [2]*yaml.Node
	for i, f := range []File{from, to} {
		node, err := readSpec(f.Data)
		if err != nil {
			return nil, fmt.Errorf("%w: %s is not YAML or JSON: %w", ErrInvalid, f.Name, err)
		}
		nodes[i] = node
	}
	// The overlay writes the to spec's values out in full.
	if !fitsCopy(nodes[1]) {
		return nil, fmt.Errorf("%w: %s: %s", ErrInvalid, to.Name, tooLarge)
	}
	actions := compare(path{}, nodes[0], nodes[1])
	if len(actions) == 0 {
		return nil, fmt.Errorf("%w: the two specs are the same, so there is nothing to overlay", ErrInvalid)
	}
	d := document{Overlay: "1.1.0", Info: info{Title: title, Version: "1"}, Actions: actions}
	out, writeErr := d.write()
	// The check reads the overlay as written, as whoever uses it will.
	merged, _, applyErr := Apply(from.Data, []File{{Name: "the made overlay", Data: out}})
	if writeErr != nil || applyErr != nil || !sameText(merged, nodes[1]) {
		return nil, fmt.Errorf("%w: the overlay made from %s does not turn it into %s, so it is not written", ErrInvalid, from.Name, to.Name)
	}
	return out, nil
}

// sameText says whether the YAML text holds the same values as the
// document.
func sameText(text []byte, doc *yaml.Node) bool {
	node, err := readSpec(text)
	return err == nil && same(node, doc)
}

// readSpec reads a YAML or JSON document and returns its top value. An empty
// document reads as an empty object.
func readSpec(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}, nil
	}
	return doc.Content[0], nil
}

// same says whether two documents hold the same values, whatever the order
// of their keys.
func same(a, b *yaml.Node) bool {
	var x, y any
	// Both trees were read from YAML, so they decode; an error would leave
	// a value nil and make the answer "not the same", which is safe.
	errA, errB := a.Decode(&x), b.Decode(&y)
	return errA == nil && errB == nil && reflect.DeepEqual(x, y)
}

// keepFoldedText works around the YAML library: each time it writes a
// folded text (written with ">") that has a more indented line, it adds a
// line break to the text. Such a text is written in the literal style ("|")
// instead, which keeps it the same. Only the way it is written changes.
func keepFoldedText(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.Style&yaml.FoldedStyle != 0 && hasIndentedLine(node.Value) {
		node.Style = node.Style&^yaml.FoldedStyle | yaml.LiteralStyle
	}
	for _, child := range node.Content {
		keepFoldedText(child)
	}
}

// hasIndentedLine says whether a line of the text starts with a space or a
// tab. The block's own indent is gone once read, so such a line is more
// indented than the rest.
func hasIndentedLine(text string) bool {
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			return true
		}
	}
	return false
}
