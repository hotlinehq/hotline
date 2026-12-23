// Package specdiff says what changed from one version of an API spec to the next, and
// which changes may break a program (Peter, 2026-12-23: "our complete spec diff
// matter"). It compares the files as the vendor wrote them: OpenAPI 3 and AsyncAPI 3,
// with their descriptions, examples and messages of WebSockets. A shared part is
// compared once, and the change told once, with the calls that use it.
package specdiff

import (
	"cmp"
	"slices"
	"strings"

	"hotline-control-plane/internal/specs"
)

// maxSteps is how many values may be compared. Stripe's spec against itself takes
// less than a million.
const maxSteps = 20_000_000

// maxBytes is the most that both files may have. In memory they take ten times that.
const maxBytes = 50 << 20

// Compare gives the changes from an older version to a newer one, those that break a
// program first. Each file is one, with all that is in it.
func Compare(older, newer []byte) ([]specs.Difference, error) {
	if len(older)+len(newer) > maxBytes {
		return nil, errTooBig
	}
	old, err := read(older)
	if err != nil {
		return nil, err
	}
	now, err := read(newer)
	if err != nil {
		return nil, err
	}
	c := &comparer{older: old, newer: now, rules: rules(), units: map[pair]*unit{}, file: &unit{}, left: maxSteps}
	c.document()
	for len(c.waiting) > 0 && c.left > 0 {
		next := c.waiting[0]
		c.waiting = c.waiting[1:]
		c.part(next.place, next.at, next.old, next.now)
	}
	if c.left <= 0 {
		return nil, errTooBig
	}
	return c.differences(), nil
}

type comparer struct {
	older, newer *document
	rules        map[place]map[string]rule
	// units are the shared parts that are compared, or will be.
	units   map[pair]*unit
	waiting []shared
	// file has what is changed outside of all calls.
	file  *unit
	calls []call
	// left is how many values may still be compared.
	left int
}

// unit is what is compared once: a call or a shared part.
type unit struct {
	found []specs.Difference
	uses  []*unit
	calls []string
}

// call is one call of the API, or a channel's operation.
type call struct {
	name string
	unit *unit
}

// pair is a shared part in both versions. It is compared again for other users, as
// a change that breaks those who read it may not break those who send it.
type pair struct {
	old, now *value
	place    place
	usedBy   who
	flipped  bool
}

// shared is a shared part that is still to be compared.
type shared struct {
	place    place
	at       where
	old, now *value
}

// where says what is being compared.
type where struct {
	unit *unit
	// path are the names on the way there.
	path   string
	usedBy who
	// flipped says that the vendor is the one who calls.
	flipped bool
}

func (w where) in(step string) where {
	if w.path != "" && step != "" {
		w.path += " › "
	}
	w.path += step
	return w
}

// within is where a part under a key is.
func (w where) within(one rule, step string) where {
	if !one.hidden {
		w = w.in(step)
	}
	if one.flips {
		w.usedBy, w.flipped = w.usedBy.other(), !w.flipped
	}
	if one.to != nobody && w.usedBy != nobody {
		w.usedBy = one.to
		if w.flipped {
			w.usedBy = one.to.other()
		}
	}
	return w
}

// tell notes a change, which breaks the programs of breaks when they use this part.
func (w where) tell(kind specs.DifferenceKind, breaks who, text, before, after string) {
	w.unit.found = append(w.unit.found, specs.Difference{
		Kind: kind, IsBreaking: breaks&w.usedBy != nobody, Place: w.path, Text: text, Before: before, After: after,
	})
}

// part compares a part that both versions have.
func (c *comparer) part(place place, at where, old, now *value) {
	// A part is about ten times the work of a value.
	if c.left -= 10; c.left <= 0 {
		return
	}
	if place == inSchema {
		old, now = c.older.schema(old), c.newer.schema(now)
		if c.allOrNothing(at, old, now) {
			return
		}
	}
	if place == asWhole || old.kind != names || now.kind != names {
		c.whole(at, nobody, "it", old, now)
		return
	}
	if old.reference() != "" || now.reference() != "" {
		c.referred(place, at, old, now)
		return
	}
	switch place {
	case inSchema:
		c.schema(at, old, now)
	case inOperation:
		c.operation(at, old, now)
	case inAsyncOperation:
		at = at.sending(now)
		c.address(at, old.at("channel"), now.at("channel"))
	}
	for _, name := range either(old, now) {
		one, known := c.rules[place][name]
		if !known {
			one = rule{}
		}
		c.key(one, at, name, old.at(name), now.at(name))
	}
}

// allOrNothing compares schemas of which one is only a yes or a no.
func (c *comparer) allOrNothing(at where, old, now *value) bool {
	switch {
	case old.kind != truth && now.kind != truth:
		return false
	case isNothing(old) && !isNothing(now):
		at.tell(specs.Changed, wider, "it is allowed now", "", "")
	case !isNothing(old) && isNothing(now):
		at.tell(specs.Changed, narrower, "it is not allowed now", "", "")
	case old.isTrue() && now.kind == names:
		c.part(inSchema, at, &value{kind: names}, now)
	case now.isTrue() && old.kind == names:
		c.part(inSchema, at, old, &value{kind: names})
	}
	return true
}

func isNothing(schema *value) bool { return schema.kind == truth && !schema.isTrue() }

// referred compares parts of which one is at least a reference to a shared part.
func (c *comparer) referred(place place, at where, old, now *value) {
	from, to := old.reference(), now.reference()
	switch {
	case from != "" && to != "":
		if from != to {
			at.tell(specs.Changed, nobody, "it is another shared part now", nameOf(from), nameOf(to))
		}
		c.part(place, at, old.without("$ref"), now.without("$ref"))
		if before, after := c.older.find(from), c.newer.find(to); before != nil && after != nil {
			c.share(place, at, nameOf(to), before, after)
		}
		return
	case from == "":
		at.tell(specs.Changed, nobody, "it is a shared part now", "", nameOf(to))
	default:
		at.tell(specs.Changed, nobody, "it is no shared part now", nameOf(from), "")
	}
	old, now = c.older.whole(old), c.newer.whole(now)
	if old.reference() == "" && now.reference() == "" {
		c.part(place, at, old, now)
	}
}

// share has a shared part compared, once for each kind of user.
func (c *comparer) share(place place, at where, name string, old, now *value) {
	pair := pair{old: old, now: now, place: place, usedBy: at.usedBy, flipped: at.flipped}
	known := c.units[pair]
	if known == nil {
		known = &unit{}
		c.units[pair] = known
		c.waiting = append(c.waiting, shared{place: place, old: old, now: now, at: where{unit: known, path: name, usedBy: at.usedBy, flipped: at.flipped}})
	}
	at.unit.uses = append(at.unit.uses, known)
}

// key compares what two maps have under one name.
func (c *comparer) key(one rule, at where, name string, old, now *value) {
	noun := cmp.Or(one.noun, name)
	switch one.as {
	case elsewhere:
	case highest, lowest:
		limit(one.as, at, name, old, now)
	case turned:
		c.turned(one, at, name, old, now)
	case named, openNamed:
		if !areAll(names, old, now) {
			c.single(rule{}, at, name, name, old, now)
			return
		}
		each := one
		each.as = map[shape]shape{named: anySingle, openNamed: open}[one.as]
		for _, name := range either(old, now) {
			c.single(each, at, noun+" "+name, noun+" "+name, old.at(name), now.at(name))
		}
	case listed, ordered:
		if !areAll(list, old, now) {
			c.single(rule{}, at, name, name, old, now)
			return
		}
		if one.inside == inSchema && (old == nil) != (now == nil) {
			// A first list of choices allows less than none.
			c.appeared(rule{inside: inSchema, added: narrower, removed: wider}, at, name, old, now)
			return
		}
		c.list(one, at, noun, old, now)
	default:
		c.single(one, at, noun, noun, old, now)
	}
}

const anySingle = one

func areAll(kind kind, values ...*value) bool {
	return !slices.ContainsFunc(values, func(one *value) bool { return one != nil && one.kind != kind })
}

// single compares one part, which one of the versions may not have.
func (c *comparer) single(one rule, at where, noun, step string, old, now *value) {
	inside := at.within(one, step)
	switch {
	case old == nil && now == nil:
	case old != nil && now != nil:
		if one.inside == asWhole {
			c.whole(at, one.changed, noun, old, now)
			return
		}
		c.part(one.inside, inside, old, now)
	case one.as == open:
		if says := cmp.Or(old, now); says.kind == truth || says.kind == names && len(says.names) == 0 {
			c.openEnd(at, inside, noun, old, now)
			return
		}
		one.added, one.removed = narrower, wider
		// Another user may be meant inside.
		at.usedBy = inside.usedBy
		c.appeared(one, at, noun, old, now)
	default:
		c.appeared(one, at, noun, old, now)
	}
}

// whole compares two values that have no parts we know. In a large one, such as an
// example, the reader sees the first place that changed.
func (c *comparer) whole(at where, breaks who, noun string, old, now *value) {
	if c.equal(old, now) {
		return
	}
	var path []string
	// Once too much was compared nothing is equal any more, so there may be no such place.
	for c.left > 0 && old != nil && now != nil && old.kind == names && now.kind == names {
		all := either(old, now)
		name := all[slices.IndexFunc(all, func(name string) bool { return !c.equal(old.at(name), now.at(name)) })]
		path = append(path, name)
		old, now = old.at(name), now.at(name)
	}
	text := noun + " changed"
	if len(path) > 0 {
		text += ", first at " + strings.Join(path, ".")
	}
	at.tell(specs.Changed, breaks, text, shown(old), shown(now))
}

// openEnd compares a schema that says yes, no or nothing with one that is not there,
// which is a yes.
func (c *comparer) openEnd(at, inside where, noun string, old, now *value) {
	yes := &value{kind: truth, text: "true"}
	before := len(inside.unit.found)
	c.allOrNothing(inside, cmp.Or(old, yes), cmp.Or(now, yes))
	if len(inside.unit.found) == before {
		c.appeared(rule{}, at, noun, old, now)
	}
}

// appeared tells of a part that only one version has.
func (c *comparer) appeared(one rule, at where, noun string, old, now *value) {
	var before, after string
	if one.inside == asWhole {
		before, after = shown(old), shown(now)
	}
	if old == nil {
		at.tell(specs.Added, one.added, noun+" was added", before, after)
		return
	}
	at.tell(specs.Removed, one.removed, noun+" was removed", before, after)
}

// turned compares a yes or no.
func (c *comparer) turned(one rule, at where, name string, old, now *value) {
	if c.equal(old, now) {
		return
	}
	breaks := nobody
	switch {
	case now.isTrue():
		breaks = one.added
	case old.isTrue():
		breaks = one.removed
	}
	at.tell(specs.Changed, breaks, name+" changed", cmp.Or(shown(old), "false"), cmp.Or(shown(now), "false"))
}

// list compares two lists of parts.
func (c *comparer) list(one rule, at where, noun string, old, now *value) {
	for _, both := range c.matched(one.as, old.all(), now.all()) {
		name := noun + " " + both.name
		c.single(rule{inside: one.inside, added: one.added, removed: one.removed}, at, name, name, both.old, both.now)
	}
}

// match is a part of a list in both versions, or in one.
type match struct {
	name     string
	old, now *value
}

// matched finds the parts of a list again in the other version: by where they refer to or
// what they are called, then by what they say, then by their order. It is only by that
// when the order counts.
func (c *comparer) matched(as shape, old, now []*value) []match {
	var all []match
	left := slices.Clone(now)
	pairUp := func(same func(old, now *value) bool) {
		old = slices.DeleteFunc(old, func(one *value) bool {
			at := slices.IndexFunc(left, func(other *value) bool { return same(one, other) })
			if at < 0 {
				return false
			}
			all = append(all, match{old: one, now: left[at]})
			left = slices.Delete(left, at, at+1)
			return true
		})
	}
	old = slices.Clone(old)
	if as == listed {
		pairUp(func(old, now *value) bool { return calledIn(old) != "" && calledIn(old) == calledIn(now) })
		pairUp(c.equal)
	}
	for i := range max(len(old), len(left)) {
		one := match{}
		if i < len(old) {
			one.old = old[i]
		}
		if i < len(left) {
			one.now = left[i]
		}
		// A part with a name is not another one with another name.
		if as == listed && one.old != nil && one.now != nil && calledIn(one.old)+calledIn(one.now) != "" {
			all = append(all, match{old: one.old})
			one.old = nil
		}
		all = append(all, one)
	}
	for i, one := range all {
		from := cmp.Or(one.now, one.old)
		all[i].name = cmp.Or(calledIn(from), number1(slices.Index(now, from)+1, slices.Index(old, from)+1))
	}
	return all
}

// calledIn is what a reader calls a part of a list, empty when it has no name.
func calledIn(part *value) string {
	if to := part.reference(); to != "" {
		return lastOf(to)
	}
	for _, name := range []string{"title", "const", "url", "name"} {
		if called := part.at(name).string(); called != "" {
			return called
		}
	}
	return ""
}

// either are the names that one of two maps has at least.
func either(old, now *value) []string {
	var all []string
	if old != nil {
		all = slices.Clone(old.names)
	}
	if now != nil {
		for _, name := range now.names {
			if old.at(name) == nil {
				all = append(all, name)
			}
		}
	}
	return all
}

// equal says whether two values say the same.
func (c *comparer) equal(old, now *value) bool {
	c.left--
	if old == nil || now == nil || c.left <= 0 {
		return old == now
	}
	if old.kind != now.kind || old.text != now.text || len(old.items) != len(now.items) || len(old.names) != len(now.names) {
		return false
	}
	for i, one := range old.items {
		if !c.equal(one, now.items[i]) {
			return false
		}
	}
	for name, one := range old.parts {
		if !c.equal(one, now.parts[name]) {
			return false
		}
	}
	return true
}

// nameOf is what a reader calls the shared part that a reference points to.
func nameOf(reference string) string {
	steps := strings.Split(reference, "/")
	if len(steps) < 3 {
		return reference
	}
	section := steps[len(steps)-2]
	noun, known := nouns()[section]
	if !known {
		noun = section
	}
	return noun + " " + lastOf(reference)
}

func lastOf(reference string) string {
	return unescaped(reference[strings.LastIndex(reference, "/")+1:])
}

// nouns are what a reader calls the parts in each list of shared parts.
func nouns() map[string]string {
	return map[string]string{
		"schemas": "schema", "responses": "answer", "parameters": "parameter", "examples": "example", "requestBodies": "request body",
		"headers": "header", "securitySchemes": "login", "links": "link", "callbacks": "callback", "pathItems": "path",
		"mediaTypes": "content type", "messages": "message", "channels": "channel", "operations": "operation", "servers": "server",
	}
}

// differences gives what was found, each change once with all calls it touches.
func (c *comparer) differences() []specs.Difference {
	for _, call := range c.calls {
		reached := map[*unit]bool{call.unit: true}
		for next := []*unit{call.unit}; len(next) > 0; next = next[1:] {
			next[0].calls = append(next[0].calls, call.name)
			for _, used := range next[0].uses {
				if !reached[used] {
					reached[used] = true
					next = append(next, used)
				}
			}
		}
	}
	units := []*unit{c.file}
	for _, call := range c.calls {
		units = append(units, call.unit)
	}
	for _, one := range c.units {
		units = append(units, one)
	}
	type change struct{ kind, place, text, before, after string }
	merged := map[change]*specs.Difference{}
	for _, unit := range units {
		for _, one := range unit.found {
			same := change{string(one.Kind), one.Place, one.Text, one.Before, one.After}
			if merged[same] == nil {
				merged[same] = &one
			}
			merged[same].IsBreaking = merged[same].IsBreaking || one.IsBreaking
			merged[same].Calls = append(merged[same].Calls, unit.calls...)
		}
	}
	all := make([]specs.Difference, 0, len(merged))
	for _, one := range merged {
		slices.Sort(one.Calls)
		one.Calls = slices.Compact(one.Calls)
		all = append(all, *one)
	}
	slices.SortFunc(all, func(a, b specs.Difference) int {
		return cmp.Or(
			breakingFirst(a, b), cmp.Compare(a.Place, b.Place), cmp.Compare(a.Text, b.Text), slices.Compare(a.Calls, b.Calls),
			cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Before, b.Before), cmp.Compare(a.After, b.After),
		)
	})
	return all
}

func breakingFirst(a, b specs.Difference) int {
	switch {
	case a.IsBreaking == b.IsBreaking:
		return 0
	case a.IsBreaking:
		return -1
	}
	return 1
}
