package overlay

import (
	"errors"
	"fmt"

	"github.com/speakeasy-api/jsonpath/pkg/jsonpath"
	"go.yaml.in/yaml/v3"
)

// errChange marks a change the format does not allow, such as merging a
// list into an object. It ends the message that says why.
var errChange = errors.New("the format does not allow this")

// applyTo applies the action to root. It says whether the target matched
// anything; an action that matches nothing changes nothing.
func (a action) applyTo(root *yaml.Node) (bool, error) {
	targets, err := query(root, a.Target)
	if err != nil {
		return false, fmt.Errorf("target %w", err)
	}
	if len(targets) == 0 {
		return false, nil
	}
	switch {
	case a.Remove:
		return true, remove(root, targets)
	case !a.Update.IsZero():
		return true, mergeInto(targets, &a.Update)
	default:
		sources, err := query(root, a.Copy)
		if err != nil {
			return true, fmt.Errorf("copy %w", err)
		}
		if len(sources) != 1 {
			return true, fmt.Errorf("copy %s matches %s: %w", a.Copy, spots(len(sources)), errChange)
		}
		return true, mergeInto(targets, sources[0])
	}
}

// query finds the spots a standard JSONPath matches in root.
func query(root *yaml.Node, p string) ([]*yaml.Node, error) {
	compiled, err := jsonpath.NewPath(p)
	if err != nil {
		return nil, fmt.Errorf("%s is not valid JSONPath: %w", p, err)
	}
	return compiled.Query(root), nil
}

func spots(n int) string {
	if n == 0 {
		return "nothing"
	}
	return fmt.Sprintf("%d spots, not one", n)
}

// remove takes each target out of the object or list that holds it.
func remove(root *yaml.Node, targets []*yaml.Node) error {
	holders := holdersOf(root)
	for _, t := range targets {
		// Only the top of the spec has no holder.
		holder, held := holders[t]
		if !held {
			return fmt.Errorf("the whole spec cannot be removed: %w", errChange)
		}
		holder.Content = without(holder, t)
	}
	return nil
}

// holdersOf maps each value in the tree to the object or list holding it.
func holdersOf(root *yaml.Node) map[*yaml.Node]*yaml.Node {
	holders := map[*yaml.Node]*yaml.Node{}
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) {
		for i, child := range n.Content {
			if n.Kind == yaml.MappingNode && i%2 == 0 {
				continue // a key, which a query never returns
			}
			holders[child] = n
			walk(child)
		}
	}
	walk(root)
	return holders
}

// without returns the holder's content with the value t taken out, and its
// key with it when the holder is an object. A target the action matched
// twice is gone the second time, and the content stays as it is.
func without(holder, t *yaml.Node) []*yaml.Node {
	for i, child := range holder.Content {
		if child != t {
			continue
		}
		if holder.Kind == yaml.MappingNode {
			return append(holder.Content[:i-1], holder.Content[i+1:]...)
		}
		return append(holder.Content[:i], holder.Content[i+1:]...)
	}
	return holder.Content
}

// mergeInto merges the value into every target. The targets must all be of
// one kind, as the format says. At the top an object or a plain value is
// added to the end of a list as one item; deeper, kinds must match.
func mergeInto(targets []*yaml.Node, value *yaml.Node) error {
	// The value is copied before any target changes, so a copy whose
	// source holds a target does not copy its own change. The copy also
	// holds values in place of aliases, whose anchors may be in the overlay
	// file and not in the spec.
	if !fitsCopy(value) {
		return fmt.Errorf("%s: %w", tooLarge, errChange)
	}
	value = clone(value)
	for _, t := range targets[1:] {
		if t.Kind != targets[0].Kind {
			return fmt.Errorf("target matches spots of different kinds, %s and %s: %w", kind(targets[0]), kind(t), errChange)
		}
	}
	for _, t := range targets {
		if t.Kind == yaml.SequenceNode && value.Kind != yaml.SequenceNode {
			t.Content = append(t.Content, clone(value))
			continue
		}
		if err := merge(t, value); err != nil {
			return err
		}
	}
	return nil
}

// merge merges value into target, by the format's rules: a new key is
// added, a plain value replaces a plain value, a list is added to the end
// of a list, and an object is merged into an object.
func merge(target, value *yaml.Node) error {
	if kind(target) != kind(value) {
		return fmt.Errorf("target is %s, but update is %s: %w", kind(target), kind(value), errChange)
	}
	switch target.Kind {
	case yaml.MappingNode:
		return mergeObject(target, value)
	case yaml.SequenceNode:
		target.Content = append(target.Content, clone(value).Content...)
	default:
		// Aliases elsewhere in the spec may name this value by its anchor,
		// so the anchor stays.
		anchor := target.Anchor
		*target = *clone(value)
		target.Anchor = anchor
	}
	return nil
}

func mergeObject(target, value *yaml.Node) error {
	for i := 0; i+1 < len(value.Content); i += 2 {
		key, v := value.Content[i], value.Content[i+1]
		existing := valueOf(target, key.Value)
		if existing == nil {
			target.Content = append(target.Content, clone(key), clone(v))
			continue
		}
		if err := merge(existing, v); err != nil {
			return fmt.Errorf("at key %q: %w", key.Value, err)
		}
	}
	return nil
}

func valueOf(object *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(object.Content); i += 2 {
		if object.Content[i].Value == key {
			return object.Content[i+1]
		}
	}
	return nil
}

// kind names a node's kind in plain words. An alias in the spec is a kind
// of its own: it names a value held elsewhere, and changing it would change
// that value too, so no update or copy matches it.
func kind(n *yaml.Node) string {
	switch n.Kind {
	case yaml.AliasNode:
		return "an alias"
	case yaml.MappingNode:
		return "an object"
	case yaml.SequenceNode:
		return "a list"
	default:
		return "a plain value"
	}
}

// maxCopied is the most nodes one copy may hold once its aliases are
// written out. A few lines of YAML can name an anchor that names others,
// growing to billions of nodes; about a million is far more than any real
// part of a spec.
const maxCopied = 1_000_000

const tooLarge = "the value is too large once its aliases are written out"

// fitsCopy says whether a copy of the node, its aliases written out, holds
// at most maxCopied nodes. It stops counting at the limit.
func fitsCopy(n *yaml.Node) bool {
	left := maxCopied
	return countWithin(n, &left)
}

func countWithin(n *yaml.Node, left *int) bool {
	*left--
	if *left < 0 {
		return false
	}
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		return countWithin(n.Alias, left)
	}
	for _, child := range n.Content {
		if !countWithin(child, left) {
			return false
		}
	}
	return true
}

// clone copies a node and everything under it, so a change to the copy
// never reaches the original. An alias is replaced by a copy of the value it
// names, and the copy defines no anchors, so it reads the same wherever it
// is written.
func clone(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		return clone(n.Alias)
	}
	c := *n
	c.Anchor = ""
	if n.Content != nil {
		c.Content = make([]*yaml.Node, len(n.Content))
		for i, child := range n.Content {
			c.Content[i] = clone(child)
		}
	}
	return &c
}
