package specdiff

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"hotline-control-plane/internal/specs"
)

// number1 is the first of some numbers that is not 0, as a text.
func number1(numbers ...int) string { return strconv.Itoa(cmp.Or(numbers...)) }

// schema compares what the keys of a schema say together.
func (c *comparer) schema(at where, old, now *value) {
	c.types(at, old.at("type"), now.at("type"))
	c.allowed(at, old, now)
	c.fields(at, old, now)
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
	return len(before) == 0 || slices.ContainsFunc(before, func(one string) bool {
		return !slices.Contains(after, one) && (one != "integer" || !slices.Contains(after, "number"))
	})
}

// allowed compares the values that enum and const allow.
func (c *comparer) allowed(at where, old, now *value) {
	before, after := valuesOf(old), valuesOf(now)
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
	missing := &value{kind: list}
	for _, one := range from.items {
		if !slices.ContainsFunc(in.items, func(other *value) bool { return c.equal(one, other) }) {
			missing.items = append(missing.items, one)
		}
	}
	return missing
}

// fields compares the properties of a schema, and which of them have to be there.
func (c *comparer) fields(at where, old, now *value) {
	before, after := old.at("properties"), now.at("properties")
	neededBefore, neededAfter := textsOf(old.at("required")), textsOf(now.at("required"))
	all := either(before, after)
	for name := range eitherOf(neededBefore, neededAfter) {
		if !slices.Contains(all, name) {
			all = append(all, name)
		}
	}
	for _, name := range all {
		field, was, is := at.in(name), before.at(name), after.at(name)
		if seen := c.newer.seen(is); is != nil || was != nil {
			if is == nil {
				seen = c.older.seen(was)
			}
			switch {
			case seen.at("readOnly").isTrue():
				field.usedBy &^= senders
			case seen.at("writeOnly").isTrue():
				field.usedBy &^= readers
			}
		}
		needed := neededAfter[name] && !neededBefore[name]
		switch {
		case was == nil && is != nil && needed:
			field.tell(specs.Added, narrower, "the field was added, and is required", "", "")
		case was == nil && is != nil:
			field.tell(specs.Added, nobody, "the field was added", "", "")
		case is == nil && was != nil:
			gone(field, "the field was removed", c.older.seen(was))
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

// eitherOf are the names that one of two sets has at least.
func eitherOf(old, now map[string]bool) map[string]bool {
	all := map[string]bool{}
	for _, names := range []map[string]bool{old, now} {
		for name := range names {
			all[name] = true
		}
	}
	return all
}

// limit compares the most or the least that a value may be.
func limit(as shape, at where, name string, old, now *value) {
	before, after := amountOf(old), amountOf(now)
	if (old == nil) == (now == nil) && (old == nil || old.kind == now.kind && old.text == now.text) {
		return
	}
	var breaks who
	switch {
	case old == nil:
		breaks = narrower
	case now == nil:
		breaks = wider
	case (after < before) == (as == highest):
		breaks = narrower
	default:
		breaks = wider
	}
	at.tell(specs.Changed, breaks, name+" changed", cmp.Or(shown(old), "none"), cmp.Or(shown(now), "none"))
}

func amountOf(limit *value) float64 {
	// A limit that is no number is a mistake in the spec, and counts as 0.
	amount, _ := strconv.ParseFloat(limit.string(), 64)
	return amount
}
