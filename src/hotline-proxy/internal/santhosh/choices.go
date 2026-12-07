package santhosh

import (
	"fmt"
	"maps"
	"slices"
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
// passes schema, or, for an else or another branch of a oneOf, fails it;
// or, for dependentSchemas, is an object that holds the property key.
type choice struct {
	path   []string
	schema *jsonschema.Schema
	pass   bool
	key    string
}

// mostWaysToMark is how many ways one schema at one place keeps, as a
// shared schema can be reached through every branch that names it. Past
// it, a mark written there refuses the spec, as its value could not be
// copied every way it is reached (Peter, 2026-12-07, rule 7).
const mostWaysToMark = 16

// errTooManyWays marks a mark reached by more ways through choices than
// mostWaysToMark.
var errTooManyWays = fmt.Errorf("is reached by more than %d ways through anyOf, oneOf and the rest, more than the proxy follows", mostWaysToMark)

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

// wayFinder finds the ways to the marks of one content, keeping the
// schemas at each place it met, as many marks share the places above
// them.
type wayFinder struct {
	root   *jsonschema.Schema
	places map[string][]toMark
	// cut holds, by place, the schemas reached by more ways than kept.
	cut map[string][]*jsonschema.Schema
}

// waysTo are the ways to the mark written at, a place as SchemaSummary
// gives it, along path: the schemas at each place are followed through
// $ref, allOf, anyOf, oneOf, then, else and dependentSchemas, as the
// summary was, and the last place's schemas written at at are the ways.
// root is never nil: a mark comes only from a schema that compiled. The
// error says the mark is reached by more ways than are kept.
func (w *wayFinder) waysTo(path []string, at string) (ways, error) {
	var found ways
	for _, r := range w.place(path) {
		if pointerOf(r.schema.Location) == at {
			found = append(found, r.needs)
		}
	}
	for i := range len(path) + 1 {
		for _, s := range w.cut[strings.Join(path[:i], "\x00")] {
			if reaches(s, path[i:], at) {
				return found, errTooManyWays
			}
		}
	}
	return found, nil
}

// reaches says whether the schema s leads, along path, to the schema
// written at at, by any way. Each place keeps each schema once, whatever
// the ways to it, so a spec whose choices name a schema many times at
// many places costs no more than its schemas.
func reaches(s *jsonschema.Schema, path []string, at string) bool {
	here := []*jsonschema.Schema{s}
	for i := 0; ; i++ {
		here = applying(here)
		if i == len(path) {
			return slices.ContainsFunc(here, func(s *jsonschema.Schema) bool { return pointerOf(s.Location) == at })
		}
		var next []*jsonschema.Schema
		for _, s := range here {
			if p := s.Properties[path[i]]; p != nil && !slices.Contains(next, p) {
				next = append(next, p)
			}
		}
		if next == nil {
			return false
		}
		here = next
	}
}

// applying are the schemas that apply at the place of from, through every
// $ref, allOf and choice, each once.
func applying(from []*jsonschema.Schema) []*jsonschema.Schema {
	seen := map[*jsonschema.Schema]bool{}
	var out []*jsonschema.Schema
	queue := from
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		if s == nil || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		queue = append(queue, alwaysSchemas(s)...)
		queue = append(queue, s.OneOf...)
		queue = append(queue, s.AnyOf...)
		queue = append(queue, s.Then, s.Else)
		queue = slices.AppendSeq(queue, maps.Values(s.DependentSchemas))
	}
	return out
}

// place are the schemas at path, with the choices that reach each.
func (w *wayFinder) place(path []string) []toMark {
	key := strings.Join(path, "\x00")
	if place, done := w.places[key]; done {
		return place
	}
	from := []toMark{{schema: w.root}}
	if len(path) > 0 {
		from = nil
		for _, r := range w.place(path[:len(path)-1]) {
			if p := r.schema.Properties[path[len(path)-1]]; p != nil {
				from = append(from, toMark{schema: p, needs: r.needs})
			}
		}
	}
	place, cut := sameMarkSchemas(from, path)
	w.places[key], w.cut[key] = place, cut
	return place
}

// sameMarkSchemas are the schemas that apply at the place of from, at
// path, each with every distinct list of choices that reaches it, up to
// mostWaysToMark; cut are the schemas reached by more. A schema reached
// with no new choice, through $ref or allOf, is followed before one behind
// a choice, and once a schema is reached with no choice at all, other ways
// to it add nothing.
func sameMarkSchemas(from []toMark, path []string) (out []toMark, cut []*jsonschema.Schema) {
	seen := map[*jsonschema.Schema][]string{}
	queue := from
	for len(queue) > 0 {
		r := queue[0]
		queue = queue[1:]
		ways, needs := seen[r.schema], signature(r.needs)
		if slices.Contains(ways, "") || slices.Contains(ways, needs) {
			continue
		}
		if len(ways) >= mostWaysToMark {
			if !slices.Contains(cut, r.schema) {
				cut = append(cut, r.schema)
			}
			continue
		}
		seen[r.schema] = append(ways, needs)
		out = append(out, r)
		var always []toMark
		for _, s := range alwaysSchemas(r.schema) {
			always = append(always, toMark{schema: s, needs: r.needs})
		}
		queue = append(always, queue...)
		behind := func(s *jsonschema.Schema, when ...choice) {
			if s != nil {
				queue = append(queue, toMark{schema: s, needs: withChoices(r.needs, when)})
			}
		}
		for i, s := range r.schema.OneOf {
			// One branch of a oneOf is met when it passes and no other does.
			when := []choice{{path: path, schema: s, pass: true}}
			for j, other := range r.schema.OneOf {
				if j != i {
					when = append(when, choice{path: path, schema: other, pass: false})
				}
			}
			behind(s, when...)
		}
		for _, s := range r.schema.AnyOf {
			behind(s, choice{path: path, schema: s, pass: true})
		}
		if r.schema.If != nil {
			behind(r.schema.Then, choice{path: path, schema: r.schema.If, pass: true})
			behind(r.schema.Else, choice{path: path, schema: r.schema.If, pass: false})
		}
		for _, name := range slices.Sorted(maps.Keys(r.schema.DependentSchemas)) {
			s := r.schema.DependentSchemas[name]
			behind(s, choice{path: path, key: name}, choice{path: path, schema: s, pass: true})
		}
	}
	return out, cut
}

// withChoices is needs with the choices it does not hold yet, leaving
// needs as it was.
func withChoices(needs, more []choice) []choice {
	out := slices.Clone(needs)
	for _, c := range more {
		if !slices.ContainsFunc(out, func(had choice) bool { return keyOf(had) == keyOf(c) }) {
			out = append(out, c)
		}
	}
	return out
}

// signature tells lists of choices apart; empty for none.
func signature(needs []choice) string {
	var b strings.Builder
	for _, c := range needs {
		fmt.Fprintf(&b, "%p %q %t %q;", c.schema, c.path, c.pass, c.key)
	}
	return b.String()
}

// choiceCheck checks the choices of one call's value, each once.
type choiceCheck struct {
	value any
	// standIns are the properties of a form that hold empty text in place
	// of a file or of text too large to keep: a choice that fails only
	// there is met, as the check of the form counts it, unless unread.
	standIns []string
	// unread says a form held text too large to keep, or a part that could
	// not be read: its empty stand-in may match a choice the real value
	// would not, so no choice is met, and only a mark reached with no
	// choice counts.
	unread bool
	held   map[choiceKey]bool
}

type choiceKey struct {
	schema *jsonschema.Schema
	path   string
	pass   bool
	key    string
}

func keyOf(ch choice) choiceKey {
	return choiceKey{schema: ch.schema, path: strings.Join(ch.path, "\x00"), pass: ch.pass, key: ch.key}
}

// any says whether one of the ways holds for the value.
func (c *choiceCheck) any(found ways) bool {
	for _, way := range found {
		if c.unread && len(way) > 0 {
			continue
		}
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
	key := keyOf(ch)
	if held, done := c.held[key]; done {
		return held
	}
	if c.held == nil {
		c.held = map[choiceKey]bool{}
	}
	held := false
	value, there := valueAt(c.value, ch.path)
	switch {
	case !there:
	case ch.key != "":
		_, held = valueAt(value, []string{ch.key})
	default:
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
