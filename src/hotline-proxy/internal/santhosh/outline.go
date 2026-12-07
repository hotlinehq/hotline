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

// keywordsFound are the outline keywords of one spec's schemas, by the
// location of the schema that writes them, as the compilers met them. They
// are written while the spec is loaded and only read after.
type keywordsFound map[string]map[string]any

// outlineVocabulary keeps the outline keywords of every schema the
// library compiles. Like the branch note it checks nothing: the keywords
// are only kept, so an outline can say where each one is.
func outlineVocabulary(found keywordsFound) *jsonschema.Vocabulary {
	return &jsonschema.Vocabulary{
		URL: "https://spec.hotline.invalid/vocab/outline",
		Compile: func(ctx *jsonschema.CompilerContext, obj map[string]any) (jsonschema.SchemaExt, error) {
			var kept map[string]any
			for _, keyword := range spec.OutlineKeywords() {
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
			return nil, nil //nolint:nilnil // the keywords check nothing, so they need no compiled form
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

// outliner builds the outlines of compiled schemas. A set of schemas is
// outlined once, so a schema used in many places, or one that names itself,
// costs one outline.
type outliner struct {
	keywords keywordsFound
	made     map[string]*spec.Outline
}

// outline is the outline of the place where the schemas apply.
func (o *outliner) outline(schemas []*jsonschema.Schema) *spec.Outline {
	var here []*jsonschema.Schema
	seen := map[*jsonschema.Schema]bool{}
	var reach func(s *jsonschema.Schema)
	reach = func(s *jsonschema.Schema) {
		if seen[s] {
			return
		}
		seen[s] = true
		here = append(here, s)
		for _, same := range sameSchemas(s) {
			reach(same)
		}
	}
	for _, s := range schemas {
		reach(s)
	}
	key := fmt.Sprint(here)
	if out, ok := o.made[key]; ok {
		return out
	}
	out := &spec.Outline{}
	o.made[key] = out
	properties := map[string][]*jsonschema.Schema{}
	var items []*jsonschema.Schema
	for _, s := range here {
		if s.Types != nil {
			for _, t := range s.Types.ToStrings() {
				if t != "null" && !slices.Contains(out.Types, t) {
					out.Types = append(out.Types, t)
				}
			}
		}
		o.keep(out, s.Location)
		if name, ok := sharedName(s.Location); ok && !slices.Contains(out.SharedNames, name) {
			out.SharedNames = append(out.SharedNames, name)
		}
		for name, p := range s.Properties {
			properties[name] = append(properties[name], p)
		}
		if s.Items2020 != nil {
			items = append(items, s.Items2020)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		if out.Properties == nil {
			out.Properties = map[string]*spec.Outline{}
		}
		out.Properties[name] = o.outline(properties[name])
	}
	if items != nil {
		out.Items = o.outline(items)
	}
	return out
}

// keep adds the keywords the schema at location writes.
func (o *outliner) keep(out *spec.Outline, location string) {
	for _, keyword := range spec.OutlineKeywords() {
		v, ok := o.keywords[location][keyword]
		if !ok {
			continue
		}
		if out.Keywords == nil {
			out.Keywords = map[string][]spec.Keyword{}
		}
		out.Keywords[keyword] = append(out.Keywords[keyword], spec.Keyword{Value: v, At: pointerOf(location)})
	}
}

// pointerOf writes the location of a compiled schema as an Outline says
// it: #/$defs/... inside the shared schemas, else the place inside the
// schema outlined.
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
