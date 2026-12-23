package asyncapi

import (
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/internal/yamldoc"
)

// field is one of a message, at its top or in an object there.
type field struct {
	// path is where it is, such as params.channel, and way is the same as a list.
	path string
	way  []string
	// values are all it can have, as text; none says that it can have any.
	values []string
	// fixed is its one value, nil for a field that may have others or be missing in
	// some choices of the message.
	fixed *yaml.Node
	// required says that no message comes without it.
	required bool
}

// fieldsOf are the fields of a schema, in the order of the file.
func (c *converter) fieldsOf(schema *yaml.Node) []*field {
	fields := fieldList{converter: c, read: map[choice]bool{}}
	fields.add(schema, nil, true, true)
	return fields.found
}

type fieldList struct {
	*converter
	found []*field
	// read are the schemas whose choices are read already.
	read map[choice]bool
}

// choice is a schema with choices, at a place of the message.
type choice struct {
	schema *yaml.Node
	path   string
}

// add adds the fields of a schema and of its choices. always says that no message is
// without this schema, and required that none is without the object it is of.
func (l *fieldList) add(schema *yaml.Node, way []string, always, required bool) {
	parts := l.partsOfSchema(schema, nil)
	needed := map[string]bool{}
	for _, part := range parts {
		if names := yamldoc.ValueOf(part, "required"); names != nil {
			for _, name := range names.Content {
				needed[name.Value] = true
			}
		}
	}
	for _, part := range parts {
		for name, property := range yamldoc.All(yamldoc.ValueOf(part, "properties")) {
			here := append(slices.Clone(way), name)
			before := len(l.found)
			if len(way) == 0 {
				l.add(property, here, always, required && needed[name])
			}
			if len(l.found) == before {
				l.addOne(here, l.valuesOf(property, true), always, required && needed[name])
			}
		}
	}
	for _, part := range parts {
		here := choice{part, strings.Join(way, ".")}
		if l.read[here] {
			continue
		}
		l.read[here] = true
		for _, keyword := range []string{"oneOf", "anyOf"} {
			if choices := yamldoc.ValueOf(part, keyword); choices != nil {
				for _, one := range choices.Content {
					l.add(one, way, false, false)
				}
			}
		}
	}
}

// addOne adds a field, or what one more schema says of it.
func (l *fieldList) addOne(way []string, values []*yaml.Node, always, required bool) {
	one := &field{path: strings.Join(way, "."), way: way, required: required}
	for _, value := range values {
		one.values = append(one.values, textOf(value))
	}
	if always && len(values) == 1 {
		one.fixed = values[0]
	}
	known := fieldAt(l.found, one.path)
	switch {
	case known == nil:
		l.found = append(l.found, one)
	case always && len(known.values) == 0 || one.fixed != nil:
		// All of them count, so the one that says more does.
		*known = *one
	case !always && known.fixed == nil && len(known.values) > 0:
		// One of them counts, so a value of any may come.
		if len(one.values) == 0 {
			known.values = nil
		} else {
			known.values = append(known.values, one.values...)
		}
	}
}

func fieldAt(fields []*field, path string) *field {
	if i := slices.IndexFunc(fields, func(one *field) bool { return one.path == path }); i >= 0 {
		return fields[i]
	}
	return nil
}

// schemaOf is what a schema stands for when it is a reference, nil for one by an
// anchor, such as #name: the check follows those.
func (c *converter) schemaOf(schema *yaml.Node) *yaml.Node {
	schema = jsonSchemaIn(part{node: schema}).node
	if to := yamldoc.ValueOf(schema, "$ref"); to != nil && strings.HasPrefix(to.Value, "#") && !strings.HasPrefix(to.Value, "#/") {
		return nil
	}
	return c.follow(part{node: schema}).node
}

// partsOfSchema are the schemas that each value of a schema has to fit: itself or
// what it refers to, and those of its allOf.
func (c *converter) partsOfSchema(schema *yaml.Node, parts []*yaml.Node) []*yaml.Node {
	schema = c.schemaOf(schema)
	if schema == nil || slices.Contains(parts, schema) || len(parts) > maxSteps {
		return parts
	}
	parts = append(parts, schema)
	if all := yamldoc.ValueOf(schema, "allOf"); all != nil {
		for _, one := range all.Content {
			parts = c.partsOfSchema(one, parts)
		}
	}
	return parts
}

// valuesOf are the values that a schema allows, none when it does not list them.
// choices has those of its oneOf and anyOf count too.
func (c *converter) valuesOf(schema *yaml.Node, choices bool) []*yaml.Node {
	for _, part := range c.partsOfSchema(schema, nil) {
		if value := yamldoc.ValueOf(part, "const"); value != nil {
			return []*yaml.Node{value}
		}
		if values := yamldoc.ValueOf(part, "enum"); values != nil {
			return values.Content
		}
		for _, keyword := range []string{"oneOf", "anyOf"} {
			if all := yamldoc.ValueOf(part, keyword); all != nil && choices {
				if values := c.valuesOfAll(all.Content); len(values) > 0 {
					return values
				}
			}
		}
	}
	return nil
}

func (c *converter) valuesOfAll(choices []*yaml.Node) []*yaml.Node {
	var all []*yaml.Node
	for _, choice := range choices {
		values := c.valuesOf(choice, false)
		if len(values) == 0 {
			return nil
		}
		all = append(all, values...)
	}
	return all
}

// name finds for each message of one side of a call the fields with a fixed value
// that name it: those that no message comes without, and others only where without
// them it would name a message of another kind too. A message that the file marks
// stays as it is.
func (c *converter) name(side []*message) {
	var unmarked []*message
	for _, one := range side {
		if one.marked {
			continue
		}
		fixed := slices.DeleteFunc(slices.Clone(one.fields), func(one *field) bool { return one.fixed == nil })
		if len(fixed) == 0 {
			c.problem("the message %s has no field with a fixed value, so nothing tells which message it is: add %s: true to a field of its payload that only this message has, outside of oneOf and anyOf", one.name, matchMark)
			continue
		}
		unmarked = append(unmarked, one)
		one.names = slices.DeleteFunc(fixed, func(one *field) bool { return !one.required })
	}
	for _, one := range unmarked {
		for _, other := range unmarked {
			if one != other && !slices.ContainsFunc(one.names, other.never) && !one.nameBy(other.never) {
				c.problem("the message %s may look like the message %s, so nothing tells which one a message is: add %s: true to a field of each that the other does not have", other.name, one.name, matchMark)
				break
			}
		}
		if len(one.names) == 0 {
			one.nameBy(func(*field) bool { return true })
		}
	}
}

// nameBy has one more field name the message, the first one that fits, and says
// whether there is any.
func (m *message) nameBy(fits func(*field) bool) bool {
	i := slices.IndexFunc(m.fields, func(one *field) bool { return one.fixed != nil && fits(one) })
	if i >= 0 {
		m.names = append(m.names, m.fields[i])
	}
	return i >= 0
}

// never says that this message never has the value of a field of another one. It has
// no fields but those that its schema tells of.
func (m *message) never(other *field) bool {
	if mine := fieldAt(m.fields, other.path); mine != nil {
		return len(mine.values) > 0 && !slices.Contains(mine.values, other.values[0])
	}
	// An object whose fields are not told may have it.
	return len(other.way) == 1 || fieldAt(m.fields, other.way[0]) == nil
}
