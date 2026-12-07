package santhosh

import (
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// A mark inside a choice counts only when the call matched that choice
// (Peter, 2026-12-07, Q3): a field an invoice marks is not copied from a
// card that has a field of the same name, and a file name a choice shows
// stays hidden when the form matched another. The library says only
// whether a whole value passed, not which choice did, so each choice a
// mark sits in is checked on its own, once per call.

// choice is one thing a mark inside a choice needs: the value at path
// passes schema, or, for an else, fails it.
type choice struct {
	path   []string
	schema *jsonschema.Schema
	pass   bool
}

// ways are the ways to reach a mark: in each, every choice must hold. A
// way with no choices means the mark applies always; no way at all means
// it is never used.
type ways [][]choice

// toMark is a schema met on the way to a mark, and the choices met to
// reach it.
type toMark struct {
	schema *jsonschema.Schema
	needs  []choice
}

// waysTo are the ways to the mark written at, a place as SchemaSummary
// gives it, from root along path: the schemas at each place are followed
// through $ref, allOf, anyOf, oneOf, then, else and dependentSchemas, as
// the summary was, and the last place's schemas written at at are the ways.
func waysTo(root *jsonschema.Schema, path []string, at string) ways {
	if root == nil {
		return nil
	}
	place := sameMarkSchemas([]toMark{{schema: root}}, nil)
	for i, name := range path {
		var next []toMark
		for _, r := range place {
			if p := r.schema.Properties[name]; p != nil {
				next = append(next, toMark{schema: p, needs: r.needs})
			}
		}
		place = sameMarkSchemas(next, path[:i+1])
	}
	var found ways
	for _, r := range place {
		if pointerOf(r.schema.Location) == at {
			found = append(found, r.needs)
		}
	}
	return found
}

// sameMarkSchemas are the schemas that apply at the place of from, at path,
// each once. A schema reached with no new choice, through $ref or allOf,
// is followed before one behind a choice, so it is met with the fewest
// choices.
func sameMarkSchemas(from []toMark, path []string) []toMark {
	var out []toMark
	seen := map[*jsonschema.Schema]bool{}
	queue := from
	for len(queue) > 0 {
		r := queue[0]
		queue = queue[1:]
		if seen[r.schema] {
			continue
		}
		seen[r.schema] = true
		out = append(out, r)
		var always []toMark
		for _, s := range alwaysSchemas(r.schema) {
			always = append(always, toMark{schema: s, needs: r.needs})
		}
		queue = append(always, queue...)
		behind := func(s, when *jsonschema.Schema, pass bool) {
			if s != nil && when != nil {
				queue = append(queue, toMark{schema: s, needs: withChoice(r.needs, choice{path: path, schema: when, pass: pass})})
			}
		}
		for _, s := range append(append([]*jsonschema.Schema{}, r.schema.OneOf...), r.schema.AnyOf...) {
			behind(s, s, true)
		}
		behind(r.schema.Then, r.schema.If, true)
		behind(r.schema.Else, r.schema.If, false)
		for _, s := range r.schema.DependentSchemas {
			behind(s, s, true)
		}
	}
	return out
}

// withChoice is needs with one more choice, leaving needs as it was.
func withChoice(needs []choice, c choice) []choice {
	return append(append(make([]choice, 0, len(needs)+1), needs...), c)
}

// choiceCheck checks the choices of one call's value, each once.
type choiceCheck struct {
	value any
	// standIns are the properties of a form that hold empty text in place
	// of a file or of text too large to keep: a choice that fails only
	// there is met, as the check of the form counts it.
	standIns []string
	held     map[choiceKey]bool
}

type choiceKey struct {
	schema *jsonschema.Schema
	path   string
	pass   bool
}

// any says whether one of the ways holds for the value.
func (c *choiceCheck) any(found ways) bool {
	for _, way := range found {
		if c.all(way) {
			return true
		}
	}
	return false
}

func (c *choiceCheck) all(way []choice) bool {
	for _, ch := range way {
		if !c.holds(ch) {
			return false
		}
	}
	return true
}

func (c *choiceCheck) holds(ch choice) bool {
	key := choiceKey{schema: ch.schema, path: strings.Join(ch.path, "\x00"), pass: ch.pass}
	if held, done := c.held[key]; done {
		return held
	}
	if c.held == nil {
		c.held = map[choiceKey]bool{}
	}
	held := false
	if value, there := valueAt(c.value, ch.path); there {
		err := ch.schema.Validate(value)
		if len(ch.path) == 0 {
			err = withoutStandIns(err, c.standIns)
		}
		held = (err == nil) == ch.pass
	}
	c.held[key] = held
	return held
}

// valueAt is the value at path inside v, and whether it is there.
func valueAt(v any, path []string) (any, bool) {
	for _, step := range path {
		m, isObject := v.(map[string]any)
		if !isObject {
			return nil, false
		}
		if v, isObject = m[step]; !isObject {
			return nil, false
		}
	}
	return v, true
}
