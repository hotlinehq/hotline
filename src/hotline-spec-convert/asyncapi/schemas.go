package asyncapi

import (
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/internal/yamldoc"
)

const sharedSchemas = "#/components/schemas/"

// readSchemas keeps the names of the schemas that the file shares. Only those that
// something refers to come into the new file.
func (c *converter) readSchemas() {
	from := part{c.root, "#"}.in("components").in("schemas")
	for name := range yamldoc.All(from.node) {
		c.schemaNames[name] = true
		if given := from.in(name); jsonSchemaIn(given).at != given.at {
			c.moved[jsonSchemaIn(given).at] = given.at
		}
	}
}

// formatOf is the language that a payload names for its schema, empty for none.
func formatOf(given part) string {
	if format := yamldoc.ValueOf(given.node, "schemaFormat"); format != nil {
		return format.Value
	}
	return ""
}

// isJSONSchema knows AsyncAPI's own language, which is JSON Schema, and JSON
// Schema itself.
func isJSONSchema(format string) bool {
	return format == "" || strings.HasPrefix(format, "application/vnd.aai.asyncapi") || strings.HasPrefix(format, "application/schema+")
}

// jsonSchemaIn is the schema itself where one is written with its language beside
// it.
func jsonSchemaIn(given part) part {
	if inside := given.in("schema"); formatOf(given) != "" && inside.node != nil {
		return inside
	}
	return given
}

// newPlace gives a schema a place in the new file, and its name there: its own, or
// one like wanted when it had none.
func (c *converter) newPlace(schema part, wanted string) string {
	if to := c.placeNow(schema.at); to != "" {
		return strings.TrimPrefix(to, sharedSchemas)
	}
	name := nameIn(c.schemaNames, wanted)
	c.moved[schema.at] = sharedSchemas + name
	yamldoc.Add(c.schemas, name, schema.node)
	return name
}

// placeNow is where something of the AsyncAPI file is in the new one, empty when it
// is nowhere yet. It brings in a shared schema.
func (c *converter) placeNow(at string) string {
	for end := len(at); end > 0; end = strings.LastIndex(at[:end], "/") {
		if to, found := c.moved[at[:end]]; found {
			at = to + at[end:]
			break
		}
	}
	inside, shared := strings.CutPrefix(at, sharedSchemas)
	if !shared {
		return ""
	}
	name, _, _ := strings.Cut(inside, "/")
	given := part{yamldoc.At(c.root, sharedSchemas+name), sharedSchemas + name}
	if given.node != nil && !c.reached[given.at] {
		c.reached[given.at] = true
		yamldoc.Add(c.schemas, part{at: given.at}.name(), jsonSchemaIn(given).node)
	}
	return at
}

// rewriteSchemas has all schemas say what they say as OpenAPI 3.2 reads them. More
// come in on the way: those that these refer to.
func (c *converter) rewriteSchemas() {
	for i := 1; i < len(c.schemas.Content); i += 2 {
		c.schema(c.schemas.Content[i])
	}
}

// schema rewrites one schema and those in it. AsyncAPI has the words of JSON Schema
// of 2019 and before.
func (c *converter) schema(schema *yaml.Node) {
	if c.seen[schema] {
		return
	}
	c.seen[schema] = true
	if id := yamldoc.Take(schema, "$id"); id != nil {
		// References would begin at the schema with it, and not at the file.
		c.counts[olderWords]++
		if name, isAnchor := strings.CutPrefix(id.Value, "#"); isAnchor {
			yamldoc.Add(schema, "$anchor", yamldoc.Text(name))
		}
	}
	if to := yamldoc.ValueOf(schema, "$ref"); to != nil {
		c.point(to)
		if rules := yamldoc.RulesOf(schema); len(rules) > 1 {
			c.counts[besideRef]++
			for _, rule := range rules {
				if rule != "$ref" {
					yamldoc.Take(schema, rule)
				}
			}
		}
	}
	if name := yamldoc.ValueOf(schema, "discriminator"); name != nil && name.Kind == yaml.ScalarNode {
		c.counts[olderWords]++
		property := yamldoc.NewMap()
		yamldoc.Add(property, "propertyName", yamldoc.Text(name.Value))
		*name = *property
	}
	if items := yamldoc.ValueOf(schema, "items"); items != nil && items.Kind == yaml.SequenceNode {
		c.counts[olderWords]++
		yamldoc.Add(schema, "prefixItems", yamldoc.Take(schema, "items"))
		yamldoc.Add(schema, "items", yamldoc.Take(schema, "additionalItems"))
	}
	if needs := yamldoc.Take(schema, "dependencies"); needs != nil {
		c.counts[olderWords]++
		lists, schemas := yamldoc.NewMap(), yamldoc.NewMap()
		for name, need := range yamldoc.All(needs) {
			if need.Kind == yaml.SequenceNode {
				yamldoc.Add(lists, name, need)
			} else {
				yamldoc.Add(schemas, name, need)
			}
		}
		for _, all := range []struct {
			key   string
			needs *yaml.Node
		}{{"dependentRequired", lists}, {"dependentSchemas", schemas}} {
			if len(all.needs.Content) > 0 && yamldoc.ValueOf(schema, all.key) == nil {
				yamldoc.Add(schema, all.key, all.needs)
			}
		}
	}
	for _, one := range yamldoc.SchemasIn(schema) {
		c.schema(one)
	}
}

var inItems = regexp.MustCompile(`/items/(\d+)`)

// point has a reference point to where its schema is now. One that no message has
// as its payload comes among the schemas here.
func (c *converter) point(to *yaml.Node) {
	if !strings.HasPrefix(to.Value, "#") {
		c.notInFile(to.Value)
		return
	}
	if !strings.HasPrefix(to.Value, "#/") {
		return
	}
	now := c.placeNow(to.Value)
	if now == "" {
		schema := jsonSchemaIn(part{yamldoc.At(c.root, to.Value), to.Value})
		if schema.node == nil {
			c.notInFile(to.Value)
			return
		}
		now = sharedSchemas + c.newPlace(schema, schema.name())
	}
	// The list that items was is prefixItems now.
	to.Value = inItems.ReplaceAllString(now, "/prefixItems/$1")
}
