package specdiff

import (
	"cmp"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"hotline-control-plane/internal/specs"
)

// schema compares what the keys of a schema say together.
func (c *comparer) schema(at where, old, now *value) {
	for _, key := range []string{"type", "enum", "const", "required"} {
		c.spend(old.at(key), now.at(key))
	}
	c.types(at, old.at("type"), now.at("type"))
	c.allowed(at, old, now)
	c.fields(at, old, now)
	if isTwice(now.at("oneOf")) && !isTwice(old.at("oneOf")) && old.at("oneOf") != nil {
		at.tell(specs.Changed, narrower, "a value can fit two choices of oneOf now, and is refused", "", "")
	}
}

// isTwice says whether one choice of oneOf takes all values of a type that another takes
// too: a value has to fit exactly one. It sees only choices that say no more than a type.
func isTwice(choices *value) bool {
	types := map[string]int{}
	var takesAll []string
	wholeNumbers := 0 // choices of numbers that take whole ones too
	for _, choice := range choices.all() {
		// Each type counts once for a choice, and a number is an integer too.
		mine := slices.Compact(slices.Sorted(slices.Values(typesOf(choice.at("type")))))
		says := choice.without("type", "title", "description", "example", "examples", "deprecated")
		if slices.Contains(mine, "number") {
			if takesWholeNumbers(says) {
				wholeNumbers++
			}
			mine = slices.DeleteFunc(mine, func(one string) bool { return one == "integer" })
		}
		for _, one := range mine {
			types[one]++
		}
		if len(says.names) == 0 {
			takesAll = append(takesAll, mine...)
		}
	}
	return slices.ContainsFunc(takesAll, func(one string) bool {
		return types[one] > 1 || one == "number" && types["integer"] > 0 || one == "integer" && wholeNumbers > 0
	})
}

// takesWholeNumbers says whether a choice of numbers surely takes some whole ones. One
// between 0 and 1 has room for none when it leaves out both. says is what it says next to its type.
func takesWholeNumbers(says *value) bool {
	more := says.without("format", "default", "minimum", "exclusiveMinimum", "maximum", "exclusiveMaximum")
	least := max(math.Ceil(bound(says.at("minimum"), math.Inf(-1))), math.Floor(bound(says.at("exclusiveMinimum"), math.Inf(-1)))+1)
	most := min(math.Floor(bound(says.at("maximum"), math.Inf(1))), math.Ceil(bound(says.at("exclusiveMaximum"), math.Inf(1)))-1)
	return least <= most && !slices.ContainsFunc(more.names, func(name string) bool { return !strings.HasPrefix(name, "x-") })
}

// bound is a limit as a number, or none when the choice does not have it.
func bound(written *value, none float64) float64 {
	number, err := strconv.ParseFloat(written.string(), 64)
	if err != nil {
		return none
	}
	return number
}

// types compares the types that a value may have. Without one it may have any.
func (c *comparer) types(at where, old, now *value) {
	before, after := typesOf(old), typesOf(now)
	var breaks who
	if goneFrom(before, after) {
		breaks |= narrower
	}
	if goneFrom(after, before) {
		breaks |= wider
	}
	if breaks != nobody {
		at.tell(specs.Changed, breaks, "the type changed", cmp.Or(strings.Join(before, " or "), "any"), cmp.Or(strings.Join(after, " or "), "any"))
	} else if len(before) != len(after) {
		at.tell(specs.Changed, nobody, "the type is written differently", strings.Join(before, " or "), strings.Join(after, " or "))
	}
}

func typesOf(types *value) []string {
	if types == nil {
		return nil
	}
	if types.kind != list {
		return []string{types.text}
	}
	var all []string
	for _, one := range types.items {
		// A type that OpenAPI 3.0 lets be null is a list in a list here.
		all = append(all, typesOf(one)...)
	}
	return all
}

// goneFrom says whether something that was allowed no longer is.
func goneFrom(before, after []string) bool {
	if len(after) == 0 {
		return false
	}
	are := setOf(after)
	return len(before) == 0 || slices.ContainsFunc(before, func(one string) bool {
		return !are[one] && (one != "integer" || !are["number"])
	})
}

// allowed compares the values that enum and const allow.
func (c *comparer) allowed(at where, old, now *value) {
	before, after := valuesOf(old), valuesOf(now)
	if (before == nil) == (after == nil) && (old.at("const") == nil) == (now.at("const") == nil) && (before == nil || old.at("const") != nil) {
		// It says nothing beside a const, or is no list.
		c.key(rule{}, at, "enum", old.at("enum"), now.at("enum"))
	}
	switch {
	case before == nil && after == nil:
	case before == nil:
		at.tell(specs.Changed, narrower, "only some values are allowed now", "", shown(after))
	case after == nil:
		at.tell(specs.Changed, wider, "any value is allowed now", shown(before), "")
	default:
		if gone := c.missing(before, after); len(gone.items) > 0 {
			at.tell(specs.Removed, narrower, "values are not allowed any more", shown(gone), "")
		}
		if more := c.missing(after, before); len(more.items) > 0 {
			at.tell(specs.Added, wider, "more values are allowed", "", shown(more))
		}
	}
}

func valuesOf(schema *value) *value {
	if only := schema.at("const"); only != nil {
		return &value{kind: list, items: []*value{only}}
	}
	if values := schema.at("enum"); values != nil && values.kind == list {
		return values
	}
	return nil
}

// missing are the items of a list that another does not have.
func (c *comparer) missing(from, in *value) *value {
	type scalar struct {
		kind kind
		text string
	}
	scalars := map[scalar]bool{}
	var others []*value
	for _, one := range in.items {
		c.spend(one)
		if one.kind == list || one.kind == names {
			others = append(others, one)
		}
		scalars[scalar{one.kind, one.text}] = true
	}
	missing := &value{kind: list}
	for _, one := range from.items {
		c.spend(one)
		isThere := scalars[scalar{one.kind, one.text}]
		if one.kind == list || one.kind == names {
			isThere = slices.ContainsFunc(others, func(other *value) bool { return c.isOver() || c.equal(one, other) })
		}
		if !isThere {
			missing.items = append(missing.items, one)
		}
	}
	return missing
}

// fields compares the properties of a schema, and which of them have to be there.
func (c *comparer) fields(at where, old, now *value) {
	before, after := old.at("properties"), now.at("properties")
	if !areAll(names, before, after) {
		c.key(rule{}, at, "properties", before, after)
		before, after = nil, nil
	}
	if !areAll(list, old.at("required"), now.at("required")) {
		c.key(rule{}, at, "required", old.at("required"), now.at("required"))
	}
	neededBefore, neededAfter := textsOf(old.at("required")), textsOf(now.at("required"))
	all := either(before, after)
	for _, needed := range []map[string]bool{neededBefore, neededAfter} {
		for name := range needed {
			if before.at(name) == nil && after.at(name) == nil && (!neededBefore[name] || !neededAfter[name]) {
				all = append(all, name)
			}
		}
	}
	for _, name := range all {
		field, was, is := at.in(name), before.at(name), after.at(name)
		seenBefore, seenAfter := c.older.seen(was), c.newer.seen(is)
		// Requests have no field that is readOnly, and answers none that is writeOnly. When
		// that changed, both may have used it.
		for flag, who := range map[string]who{"readOnly": senders, "writeOnly": readers} {
			if (was == nil || seenBefore.at(flag).isTrue()) && (is == nil || seenAfter.at(flag).isTrue()) && (was != nil || is != nil) {
				field.usedBy &^= who
			}
		}
		needed := neededAfter[name] && (!neededBefore[name] || seenBefore.at("readOnly").isTrue() && !seenAfter.at("readOnly").isTrue())
		switch {
		case was == nil && is != nil && needed:
			field.tell(specs.Added, narrower, "the field was added, and is required", "", "")
		case was == nil && is != nil:
			field.tell(specs.Added, nobody, "the field was added", "", "")
			// It was allowed before as any other field, whose rules may have been others.
			if other := old.at("additionalProperties"); other != nil && other.kind == names && len(other.names) > 0 {
				c.part(inSchema, field, other, is)
			}
		case is == nil && was != nil:
			gone(field, "the field was removed", seenBefore)
		case needed:
			field.tell(specs.Changed, narrower, "the field is required now", "", "")
		case neededBefore[name] && !neededAfter[name]:
			field.tell(specs.Changed, wider, "the field may be missing now", "", "")
		}
		if was != nil && is != nil {
			c.part(inSchema, field, was, is)
		}
	}
}

// seen is a part with what it refers to, nil for none.
func (d *document) seen(part *value) *value {
	if part == nil || part.kind != names {
		return part
	}
	return d.whole(part)
}

// gone tells of a part that a program used. One that was marked as deprecated before
// breaks nobody who listened (A37).
func gone(at where, text string, was *value) {
	breaks := anybody
	if was.at("deprecated").isTrue() {
		breaks = nobody
		text += ", and was deprecated before"
	}
	at.tell(specs.Removed, breaks, text, "", "")
}

func textsOf(texts *value) map[string]bool {
	all := map[string]bool{}
	if texts != nil {
		for _, one := range texts.items {
			all[one.text] = true
		}
	}
	return all
}

func setOf(texts []string) map[string]bool {
	set := map[string]bool{}
	for _, one := range texts {
		set[one] = true
	}
	return set
}

// limit compares the most or the least that a value may be.
func limit(as shape, at where, name string, old, now *value) {
	before, after := amountOf(old), amountOf(now)
	if (old == nil) == (now == nil) && (old == nil || old.kind == now.kind && old.text == now.text) {
		return
	}
	var breaks who
	switch {
	case (name == "minLength" || name == "minItems" || name == "minProperties") && before.Sign() == 0 && after.Sign() == 0:
		// None is 0.
	case old == nil:
		breaks = narrower
	case now == nil:
		breaks = wider
	case (after.Cmp(before) < 0) == (as == highest):
		breaks = narrower
	default:
		breaks = wider
	}
	at.tell(specs.Changed, breaks, name+" changed", cmp.Or(shown(old), "none"), cmp.Or(shown(now), "none"))
}

// amountOf is a limit as it is written: 64 bits would round a large one.
func amountOf(limit *value) *big.Float {
	// A limit that is no number is a mistake in the spec, and counts as 0.
	amount, _, err := big.ParseFloat(beginningOf(limit.string()), 0, 2048, big.ToNearestEven)
	if err != nil {
		return new(big.Float)
	}
	return amount
}
