// Package specdiff says what changed from one version of an API spec to the next, and
// which changes may break a program (Peter, 2026-12-23: "our complete spec diff
// matter"). It compares the files as the vendor wrote them: OpenAPI 3 and AsyncAPI 3,
// with their descriptions, examples and messages of WebSockets. A shared part is
// compared once, and the change told once, with the calls that use it.
package specdiff

import (
	"cmp"
	"slices"
	"strconv"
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
	budget := &budget{left: maxSteps}
	old, err := read(older, budget)
	if err != nil {
		return nil, err
	}
	now, err := read(newer, budget)
	if err != nil {
		return nil, err
	}
	c := &comparer{older: old, newer: now, rules: rules(), budget: budget, units: map[pair]*unit{}, file: &unit{}, items: map[*value]bool{}}
	c.document()
	for len(c.waiting) > 0 && !c.isOver() {
		next := c.waiting[0]
		c.waiting = c.waiting[1:]
		c.part(next.place, next.at, next.old, next.now)
	}
	var differences []specs.Difference
	if !c.isOver() {
		differences = c.differences()
	}
	if c.isOver() {
		return nil, errTooBig
	}
	return differences, nil
}

type comparer struct {
	*budget

	older, newer *document
	rules        map[place]map[string]rule
	// units are the shared parts that are compared, or will be.
	units   map[pair]*unit
	waiting []shared
	// file has what is changed outside of all calls.
	file  *unit
	calls []call
	// items are the shared paths that a path refers to.
	items map[*value]bool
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
	budget *budget
	unit   *unit
	// path are the names on the way there.
	path   string
	usedBy who
	// flipped says that the vendor is the one who calls.
	flipped bool
}

// longestName is how much is shown of where something is, or what it is called.
const longestName = 400

func (w where) in(step string) where {
	if w.path != "" && step != "" {
		w.path += " › "
	}
	w.path += cut(step, longestName)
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
	// What is told is kept, so it takes memory: 20 bytes for each step of the budget.
	if w.budget.left -= 10 + (len(w.path)+len(text)+len(before)+len(after))/20; w.budget.isOver() {
		return
	}
	w.unit.found = append(w.unit.found, specs.Difference{
		Kind: kind, IsBreaking: breaks&w.usedBy != nobody, Place: w.path, Text: cut(text, longestName), Before: before, After: after,
	})
}

// part compares a part that both versions have.
func (c *comparer) part(place place, at where, old, now *value) {
	c.spend(old, now)
	// A part is about ten times the work of a value.
	c.left -= 10 + (1+len(old.names)+len(now.names))*len(at.path)/100
	if c.isOver() {
		return
	}
	if place != asWhole && areAll(names, old, now) && (old.reference() != "" || now.reference() != "") {
		c.referred(place, at, old, now)
		return
	}
	if place == inSchema {
		old, now = c.older.schema(old), c.newer.schema(now)
		if c.allOrNothing(at, old, now) {
			return
		}
	}
	if place == asWhole || !areAll(names, old, now) {
		c.whole(at, nobody, "it", old, now)
		return
	}
	switch place {
	case inSchema:
		c.schema(at, old, now)
	case inOperation:
		c.operation(at, old, now)
	case inServer:
		c.anyLogin(at, old.at("security"), now.at("security"))
	case inChannel:
		c.messages(at, old.at("messages"), now.at("messages"))
	case inAsyncOperation:
		at = at.sending(now)
		c.anyLogin(at, old.at("security"), now.at("security"))
		c.address(at, old.at("channel"), now.at("channel"))
		old, now = c.withMessages(at, old, now)
	case inReply:
		old, now = c.withMessages(at, old, now)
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
	before, after := c.older.whole(old), c.newer.whole(now)
	if before.reference() == "" && after.reference() == "" {
		// Apart, and once for each two places: schemas that hold themselves would never end.
		c.apart(pair{old: old, now: now, place: place, usedBy: at.usedBy, flipped: at.flipped}, at, at.path, before, after)
	}
}

// share has a shared part compared, once for each kind of user.
func (c *comparer) share(place place, at where, name string, old, now *value) {
	c.apart(pair{old: old, now: now, place: place, usedBy: at.usedBy, flipped: at.flipped}, at, name, old, now)
}

// apart has two parts compared later, unless they are already.
func (c *comparer) apart(pair pair, at where, name string, old, now *value) {
	known := c.units[pair]
	if known == nil {
		known = &unit{}
		c.units[pair] = known
		// Each keeps its name, so it takes memory.
		c.left -= 100 + len(name)/20
		c.waiting = append(c.waiting, shared{place: pair.place, old: old, now: now, at: where{budget: c.budget, unit: known, path: name, usedBy: at.usedBy, flipped: at.flipped}})
	}
	at.unit.uses = append(at.unit.uses, known)
}

// key compares what two maps have under one name.
func (c *comparer) key(one rule, at where, name string, old, now *value) {
	if c.spend(old, now); c.isOver() {
		return
	}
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
	for !c.isOver() && old != nil && now != nil && old.kind == names && now.kind == names {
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
		c.left -= len(at.path) / 100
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
	before, after := c.itemsOf(old), c.itemsOf(now)
	var all []match
	add := func(old, now *item) {
		both := match{}
		if old != nil {
			old.isTaken, both.old, both.name = true, old.value, old.name
		}
		if now != nil {
			now.isTaken, both.now, both.name = true, now.value, now.name
		}
		both.name = cmp.Or(both.name, strconv.Itoa(cmp.Or(now, old).number))
		all = append(all, both)
	}
	if as == listed {
		called := map[string][]*item{}
		for _, one := range after {
			called[one.name] = append(called[one.name], one)
		}
		for _, one := range before {
			if same := called[one.name]; one.name != "" && len(same) > 0 {
				add(one, same[0])
				called[one.name] = same[1:]
			}
		}
		rest := notTaken(slices.Clone(after))
		for _, one := range notTaken(slices.Clone(before)) {
			at := slices.IndexFunc(rest, func(other *item) bool { return c.isOver() || c.equal(one.value, other.value) })
			if at >= 0 && !c.isOver() {
				add(one, rest[at])
				rest = slices.Delete(rest, at, at+1)
			}
		}
	}
	before, after = notTaken(before), notTaken(after)
	for i := range max(len(before), len(after)) {
		switch {
		case i >= len(before):
			add(nil, after[i])
		case i >= len(after):
			add(before[i], nil)
		case as == listed && before[i].name != "" && after[i].name != "":
			// These are two, as they have two names.
			add(before[i], nil)
			add(nil, after[i])
		default:
			add(before[i], after[i])
		}
	}
	return all
}

// item is a part of a list.
type item struct {
	value *value
	// name is what a reader calls it, empty when it has none, and number its place.
	name    string
	number  int
	isTaken bool
}

func (c *comparer) itemsOf(list []*value) []*item {
	var items []*item
	for i, one := range list {
		c.spend(one)
		name := calledIn(one)
		c.left -= sizeOf(name)
		items = append(items, &item{value: one, name: name, number: i + 1})
	}
	return items
}

func notTaken(items []*item) []*item {
	return slices.DeleteFunc(items, func(one *item) bool { return one.isTaken })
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
	c.spend(old)
	if old == nil || now == nil || c.isOver() {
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
		for next := []*unit{call.unit}; len(next) > 0 && !c.isOver(); next = next[1:] {
			c.left -= 1 + len(next[0].uses)
			if len(next[0].found) > 0 {
				next[0].calls = append(next[0].calls, call.name)
			}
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
		slices.Sort(unit.calls)
		unit.calls = slices.Compact(unit.calls)
		for _, one := range unit.found {
			same := change{string(one.Kind), one.Place, one.Text, one.Before, one.After}
			known := merged[same]
			if known == nil {
				one.Calls = unit.calls
				merged[same] = &one
				continue
			}
			known.IsBreaking = known.IsBreaking || one.IsBreaking
			if c.left -= len(known.Calls) + len(unit.calls); !c.isOver() {
				known.Calls = slices.Compact(slices.Sorted(slices.Values(slices.Concat(known.Calls, unit.calls))))
			}
		}
	}
	all := make([]specs.Difference, 0, len(merged))
	for _, one := range merged {
		one.Place = inShort(one.Place)
		all = append(all, *one)
	}
	slices.SortFunc(all, func(a, b specs.Difference) int {
		return cmp.Or(
			breakingFirst(a, b), cmp.Compare(a.Place, b.Place), cmp.Compare(a.Text, b.Text), slices.Compare(a.Calls[:min(1, len(a.Calls))], b.Calls[:min(1, len(b.Calls))]),
			cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Before, b.Before), cmp.Compare(a.After, b.After),
		)
	})
	return all
}

// inShort leaves out the middle of where something is when it is long.
func inShort(path string) string {
	letters := []rune(path)
	if len(letters) <= longestName {
		return path
	}
	return string(letters[:longestName/2]) + " … " + string(letters[len(letters)-longestName/2:])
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
