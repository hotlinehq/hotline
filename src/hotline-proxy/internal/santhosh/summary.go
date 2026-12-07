package santhosh

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"hotline-proxy/internal/spec"
)

// keywordsFound are the summary keywords of one spec's schemas, by the
// location of the schema that writes them, as the compilers met them. They
// are written while the spec is loaded and only read after.
type keywordsFound map[string]map[string]any

// summaryVocabulary keeps the summary keywords of every schema the
// library compiles. Like the branch note it checks nothing: the keywords
// are only kept, so a summary can say where each one is.
func summaryVocabulary(found keywordsFound) *jsonschema.Vocabulary {
	return &jsonschema.Vocabulary{
		URL: "https://spec.hotline.invalid/vocab/summary",
		Compile: func(ctx *jsonschema.CompilerContext, obj map[string]any) (jsonschema.SchemaExt, error) {
			var kept map[string]any
			for _, keyword := range spec.SummaryKeywords() {
				if v, ok := obj[keyword]; ok {
					if kept == nil {
						kept = map[string]any{}
					}
					kept[keyword] = v
				}
			}
			if kept != nil {
				found[ctx.Enqueue(nil).Location] = kept
			}
			return nil, nil
		},
	}
}

// sameSchemas are the schemas that apply at the same place of a value as
// s: $ref, allOf, anyOf, oneOf, then, else and dependentSchemas. One that
// applies only sometimes still counts, as the place is read the same way on
// every call.
func sameSchemas(s *jsonschema.Schema) []*jsonschema.Schema {
	var dependent []*jsonschema.Schema
	for _, name := range slices.Sorted(maps.Keys(s.DependentSchemas)) {
		dependent = append(dependent, s.DependentSchemas[name])
	}
	return slices.DeleteFunc(slices.Concat([]*jsonschema.Schema{s.Ref, s.Then, s.Else}, s.AllOf, s.AnyOf, s.OneOf, dependent),
		func(same *jsonschema.Schema) bool { return same == nil })
}

// alwaysSchemas are the schemas that apply to every value s applies to:
// its $ref and its allOf.
func alwaysSchemas(s *jsonschema.Schema) []*jsonschema.Schema {
	return slices.DeleteFunc(slices.Concat([]*jsonschema.Schema{s.Ref}, s.AllOf),
		func(same *jsonschema.Schema) bool { return same == nil })
}

// reached are the schemas from schemas, and those next lists for each,
// each once, in the order met.
func reached(schemas []*jsonschema.Schema, next func(*jsonschema.Schema) []*jsonschema.Schema) []*jsonschema.Schema {
	var out []*jsonschema.Schema
	seen := map[*jsonschema.Schema]bool{}
	var reach func(s *jsonschema.Schema)
	reach = func(s *jsonschema.Schema) {
		if s == nil || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
		for _, same := range next(s) {
			reach(same)
		}
	}
	for _, s := range schemas {
		reach(s)
	}
	return out
}

// alwaysReached are the schemas that apply to every value at the place of
// schemas: they, and those their $ref and allOf name.
func alwaysReached(schemas []*jsonschema.Schema) []*jsonschema.Schema {
	return reached(schemas, alwaysSchemas)
}

// summarizer builds the summaries of compiled schemas. A set of schemas is
// summarized once, so a schema used in many places, or one that names itself,
// costs one summary.
type summarizer struct {
	keywords keywordsFound
	made     map[string]*spec.SchemaSummary
}

// summary is the summary of the place where the schemas apply: always
// to every value there, sometimes only to some, such as the properties a
// oneOf branch names.
func (o *summarizer) summary(always, sometimes []*jsonschema.Schema) *spec.SchemaSummary {
	key := fmt.Sprint(always, sometimes)
	if out, ok := o.made[key]; ok {
		return out
	}
	out := &spec.SchemaSummary{}
	o.made[key] = out
	applies := map[*jsonschema.Schema]bool{}
	placeAlways := alwaysReached(always)
	for _, s := range placeAlways {
		applies[s] = true
	}
	type parts struct{ always, sometimes []*jsonschema.Schema }
	properties := map[string]*parts{}
	var items parts
	add := func(to *parts, s *jsonschema.Schema, always bool) {
		if always {
			to.always = append(to.always, s)
		} else {
			to.sometimes = append(to.sometimes, s)
		}
	}
	for _, s := range reached(slices.Concat(always, sometimes), sameSchemas) {
		if s.Types != nil {
			for _, t := range s.Types.ToStrings() {
				if t != "null" && !slices.Contains(out.Types, t) {
					out.Types = append(out.Types, t)
				}
			}
		}
		o.keep(out, s.Location, applies[s], typesOf(slices.Concat(alwaysReached([]*jsonschema.Schema{s}), placeAlways)))
		if said := o.said(s, applies[s]); said.Types != nil || said.Format != "" || said.ContentMediaType {
			out.Said = append(out.Said, said)
		}
		if name, ok := sharedName(s.Location); ok {
			out.SharedNames = append(out.SharedNames, spec.SharedName{Name: name, At: pointerOf(s.Location), Always: applies[s]})
		}
		for name, p := range s.Properties {
			if properties[name] == nil {
				properties[name] = &parts{}
			}
			add(properties[name], p, applies[s])
		}
		if s.Items2020 != nil {
			add(&items, s.Items2020, applies[s])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		if out.Properties == nil {
			out.Properties = map[string]*spec.SchemaSummary{}
		}
		out.Properties[name] = o.summary(properties[name].always, properties[name].sometimes)
	}
	if items.always != nil || items.sometimes != nil {
		out.Items = o.summary(items.always, items.sometimes)
	}
	return out
}

// said is what the schema s writes that tells how its place is read;
// always says it applies to every value there.
func (o *summarizer) said(s *jsonschema.Schema, always bool) spec.Said {
	kept := o.keywords[s.Location]
	_, media := kept["contentMediaType"]
	format, _ := kept["format"].(string)
	types := typesOf([]*jsonschema.Schema{s})
	if types == nil {
		types = valueTypes(s)
	}
	return spec.Said{Types: types, Format: format, ContentMediaType: media, Always: always}
}

// valueTypes are the types of the values an enum or const without a type
// allows, null left out: {enum: [auto]} says text as plainly as
// {type: string} does, so a choice of it is not left out of the reading.
func valueTypes(s *jsonschema.Schema) []string {
	var values []any
	if s.Enum != nil {
		values = s.Enum.Values
	}
	if s.Const != nil {
		values = append(values, *s.Const)
	}
	var types []string
	for _, v := range values {
		t := ""
		switch v.(type) {
		case string:
			t = "string"
		case bool:
			t = "boolean"
		case map[string]any:
			t = "object"
		case []any:
			t = "array"
		case nil:
			continue
		default:
			t = "number"
		}
		if !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	return types
}

// typesOf are the types the schemas name, null left out, each once.
func typesOf(schemas []*jsonschema.Schema) []string {
	var types []string
	for _, s := range schemas {
		if s.Types == nil {
			continue
		}
		for _, t := range s.Types.ToStrings() {
			if t != "null" && !slices.Contains(types, t) {
				types = append(types, t)
			}
		}
	}
	return types
}

// keep adds the keywords the schema at location writes; always says the
// schema applies to every value at the place, and types are the types the
// place has where it applies.
func (o *summarizer) keep(out *spec.SchemaSummary, location string, always bool, types []string) {
	for _, keyword := range spec.SummaryKeywords() {
		v, ok := o.keywords[location][keyword]
		if !ok {
			continue
		}
		if out.Keywords == nil {
			out.Keywords = map[string][]spec.Keyword{}
		}
		out.Keywords[keyword] = append(out.Keywords[keyword], spec.Keyword{Value: v, At: pointerOf(location), Always: always, Types: types})
	}
}

// pointerOf writes the location of a compiled schema as a SchemaSummary says
// it: #/$defs/... inside the shared schemas, else the place inside the
// schema summarized.
func pointerOf(location string) string {
	address, fragment, _ := strings.Cut(location, "#")
	// The library writes the place percent-encoded, as in an address.
	if decoded, err := url.PathUnescape(fragment); err == nil {
		fragment = decoded
	}
	if address == defsURL {
		return "#" + fragment
	}
	return fragment
}

// sharedName is the name of the shared schema at location, when it is one.
func sharedName(location string) (string, bool) {
	name, shared := strings.CutPrefix(pointerOf(location), "#/$defs/")
	if !strings.HasPrefix(location, defsURL+"#") {
		return "", false
	}
	if !shared || strings.Contains(name, "/") {
		return "", false
	}
	return strings.NewReplacer("~1", "/", "~0", "~").Replace(name), true
}
