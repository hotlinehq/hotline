package yamldoc

import (
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"
)

// A short file can name a large part of itself again and again, so that it is
// endless once written out. No vendor's file comes near this many copied parts.
const maxCopied = 1_000_000

// writtenOut writes out what YAML names with & and uses with * and <<. A schema
// that is used in several places can then change in one of them alone.
type writtenOut struct {
	// open are the parts we are in.
	open   map[*yaml.Node]bool
	copied int
	places int
}

func (w *writtenOut) write(node *yaml.Node) error {
	node.Anchor = ""
	if node.Tag == "!!timestamp" {
		// YAML has dates, and JSON, which is what a spec tells of, has them as texts.
		*node = *Text(node.Value)
		node.Style = yaml.DoubleQuotedStyle
	}
	w.open[node] = true
	defer delete(w.open, node)
	for i, one := range node.Content {
		if one.Kind != yaml.AliasNode {
			if err := w.write(one); err != nil {
				return err
			}
			continue
		}
		w.places++
		if w.open[one.Alias] {
			return fmt.Errorf("%w: line %d: *%s stands for something that it is in", ErrUnclear, one.Line, one.Value)
		}
		// It is written out already, as a name comes before its use.
		written, err := w.copyOf(one.Alias)
		if err != nil {
			return err
		}
		node.Content[i] = written
	}
	if node.Kind == yaml.MappingNode {
		merge(node)
	}
	return nil
}

func (w *writtenOut) copyOf(node *yaml.Node) (*yaml.Node, error) {
	if w.copied++; w.copied > maxCopied {
		return nil, fmt.Errorf("%w: what it names with & and uses with * is too long when written out", ErrUnclear)
	}
	written := *node
	written.Content = make([]*yaml.Node, len(node.Content))
	for i, one := range node.Content {
		var err error
		if written.Content[i], err = w.copyOf(one); err != nil {
			return nil, err
		}
	}
	return &written, nil
}

// merge has a map hold the keys of the maps that << takes in. Its own keys come
// before those, and an earlier map before a later one.
func merge(node *yaml.Node) {
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Tag != "!!merge" {
			continue
		}
		maps := []*yaml.Node{node.Content[i+1]}
		if maps[0].Kind == yaml.SequenceNode {
			maps = maps[0].Content
		}
		if slices.ContainsFunc(maps, func(one *yaml.Node) bool { return one.Kind != yaml.MappingNode }) {
			// The check tells that this is no YAML.
			return
		}
		node.Content = slices.Delete(node.Content, i, i+2)
		for _, one := range maps {
			for j := 0; j < len(one.Content); j += 2 {
				if indexOf(node, one.Content[j].Value) < 0 {
					node.Content = append(node.Content, one.Content[j:j+2]...)
				}
			}
		}
		return
	}
}
