package proxyconfig

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ValidateWithoutMachine says what is wrong with the config at path in
// files, away from the proxy that will run it, as the control plane does
// before it hands a config out. It reads files, and touches nothing on the
// machine it runs on: no environment variable, no other file, no folder.
// So an admin cannot learn about the control plane's server through a
// config (Peter, 2026-12-21). build must keep to the same.
//
// It never refuses a config Load may take on some machine. What only the
// proxy's machine can tell is left to Load there: whether a certificate or
// secret file is there and good, whether a folder can be written to, and
// every setting read from { env: } or { file: }. Such a setting may be
// checked together with others, so the whole section around it is left to
// the proxy, and a warning names the section. A refused config has no
// warnings.
func ValidateWithoutMachine[S any](files Files, path string, build BuildSpec[S]) (warnings []string, err error) {
	c, err := load(files, path, nil, build)
	return c.Warnings, err
}

// unknowns are the values only the proxy's machine can tell: the
// references a validation without that machine left empty. The zero value
// holds none.
type unknowns struct {
	// root is the config's outermost mapping.
	root *yaml.Node
	// within says, for the parts of the config looked at so far, whether
	// they hold an unknown value.
	within map[*yaml.Node]bool
	// parts are the parts of the mappings and lists on the way to a place,
	// so a long list is gone through once, not once for each entry.
	parts map[*yaml.Node]map[any]*yaml.Node
}

// add empties a reference, so its setting reads as one left out.
func (u *unknowns) add(node *yaml.Node) {
	if u.within == nil {
		u.within = map[*yaml.Node]bool{}
		u.parts = map[*yaml.Node]map[any]*yaml.Node{}
	}
	*node = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Line: node.Line, Column: node.Column}
	u.within[node] = true
}

// in says whether the part of the config at place, the keys and list
// indexes that lead to it, holds an unknown value. When a key on the way
// may be merged in with <<, any unknown value in the config counts.
func (u *unknowns) in(place []any) bool {
	if len(u.within) == 0 {
		return false
	}
	node := u.root
	for _, step := range place {
		parts := u.partsOf(node)
		next, written := parts[step]
		if !written {
			_, merges := parts["<<"]
			return merges
		}
		node = next
	}
	return u.holds(node)
}

// partsOf are the values of a mapping by key, or the entries of a list by
// index, with aliases followed. Entries of a list with nothing in them do
// not count, as reading the config skips them.
func (u *unknowns) partsOf(node *yaml.Node) map[any]*yaml.Node {
	if parts, looked := u.parts[node]; looked {
		return parts
	}
	parts := map[any]*yaml.Node{}
	for i, part := range node.Content {
		part = target(part)
		switch {
		case node.Kind == yaml.MappingNode && i%2 == 1:
			parts[node.Content[i-1].Value] = part
		case node.Kind == yaml.SequenceNode && part.ShortTag() != "!!null":
			parts[len(parts)] = part
		}
	}
	u.parts[node] = parts
	return parts
}

// target is the node an alias stands for, or node itself.
func target(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		return node.Alias
	}
	return node
}

// holds says whether node or a part of it is an unknown value. Values
// under names the operator picks, such as headers, do not count: nothing
// checks them.
func (u *unknowns) holds(node *yaml.Node) bool {
	node = target(node)
	if held, looked := u.within[node]; looked {
		return held
	}
	// A part that holds itself would never end. Reading it is refused.
	u.within[node] = false
	held := false
	for i, part := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 1 && namesAreFree(node.Content[i-1].Value) {
			continue
		}
		held = u.holds(part) || held
	}
	u.within[node] = held
	return held
}

// section reads the section of the config at place. When a value in it is
// unknown, what read found wrong may not be, so it is dropped and the
// section is left to the proxy.
func (l *loader) section(read func(), place ...any) {
	problems, warnings := len(l.problems), len(l.warnings)
	read()
	if !l.unknowns.in(place) {
		return
	}
	var name strings.Builder
	for _, step := range place {
		if index, isIndex := step.(int); isIndex {
			fmt.Fprintf(&name, "[%d]", index)
			continue
		}
		fmt.Fprintf(&name, ".%s", step)
	}
	l.problems = l.problems[:problems]
	l.warnings = append(l.warnings[:warnings], strings.TrimPrefix(name.String(), ".")+": a setting is read on the proxy's machine, so the proxy checks this section")
}
