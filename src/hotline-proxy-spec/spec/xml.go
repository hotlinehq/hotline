package spec

import (
	"maps"
	"slices"

	"hotline-proxy-spec/internal/splitter"
)

// How an XML body is read is worked out here, from the schema's summary
// and its OpenAPI xml notes; the reading itself is in the splitter.

// xmlBody builds how a body schema reads XML. The root element is decided
// as every other place is read (Peter, 2026-12-07, rule 3): the name the
// schemas that always apply give, their xml name or else the name of the
// shared schema they name, as OpenAPI tools write it; else the names the
// choices give, any one of them. With no summary, the body is read with no
// shape.
func xmlBody(o *SchemaSummary, seen map[*SchemaSummary]*splitter.XMLShape) *splitter.XMLBody {
	if o == nil {
		return &splitter.XMLBody{}
	}
	return &splitter.XMLBody{Shape: xmlShape(o, seen), Roots: rootNames(o)}
}

// rootNames are the names an XML body's root element may have: the
// nearest name the schemas that always apply give, or else every name the
// choices give. None when no schema gives one.
func rootNames(o *SchemaSummary) []string {
	for _, always := range []bool{true, false} {
		var names []string
		add := func(name string) {
			if name != "" && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		for _, k := range o.Keywords["xml"] {
			if notes, ok := k.Value.(map[string]any); ok && k.Always == always {
				name, _ := notes["name"].(string)
				add(name)
			}
		}
		for _, shared := range o.SharedNames {
			if shared.Always == always {
				add(sharedElementName(o, shared))
			}
		}
		if always && len(names) > 0 {
			return names[:1]
		}
		if len(names) > 0 {
			return names
		}
	}
	return nil
}

// sharedElementName is the xml name the shared schema gives itself, or
// else its own name.
func sharedElementName(o *SchemaSummary, shared SharedName) string {
	for _, k := range o.Keywords["xml"] {
		if notes, ok := k.Value.(map[string]any); ok && k.At == shared.At {
			if name, ok := notes["name"].(string); ok && name != "" {
				return name
			}
		}
	}
	return shared.Name
}

// xmlShape builds the shape of the place o summarizes. A place met again,
// through a schema that names itself, shares its shape.
func xmlShape(o *SchemaSummary, seen map[*SchemaSummary]*splitter.XMLShape) *splitter.XMLShape {
	if o == nil {
		return &splitter.XMLShape{}
	}
	if s, ok := seen[o]; ok {
		return s
	}
	s := &splitter.XMLShape{}
	seen[o] = s
	switch o.Reading() {
	case AsList:
		s.Kind = splitter.Array
		s.Wrapped, _ = xmlNote(o, "wrapped").(bool)
		s.Item = xmlShape(o.Items, seen)
		s.ItemName = elementName(o.Items, "")
	case AsObject:
		s.Kind = splitter.Object
		for _, key := range slices.Sorted(maps.Keys(o.Properties)) {
			p := o.Properties[key]
			attribute, _ := xmlNote(p, "attribute").(bool)
			s.Props = append(s.Props, splitter.XMLProp{
				Key:       key,
				Name:      elementName(p, key),
				Attribute: attribute,
				Shape:     xmlShape(p, seen),
			})
		}
	case AsText, AsFile:
		s.Kind = splitter.Text
	}
	return s
}

// formShape builds the shape of the place o summarizes in a form, as
// xmlShape does for XML. A nil summary leaves everything open.
func formShape(o *SchemaSummary, seen map[*SchemaSummary]*splitter.FormShape) *splitter.FormShape {
	if o == nil {
		return nil
	}
	if s, ok := seen[o]; ok {
		return s
	}
	s := &splitter.FormShape{}
	seen[o] = s
	switch o.Reading() {
	case AsList:
		s.Kind = splitter.Array
		s.Item = formShape(o.Items, seen)
	case AsObject:
		s.Kind = splitter.Object
		s.Props = map[string]*splitter.FormShape{}
		for key, p := range o.Properties {
			s.Props[key] = formShape(p, seen)
		}
	case AsText, AsFile:
		s.Kind = splitter.Text
	}
	return s
}

// xmlNote is the value of one of the place's OpenAPI xml notes, the
// nearest schema's first; nil when none gives it.
func xmlNote(o *SchemaSummary, note string) any {
	if o == nil {
		return nil
	}
	for _, k := range o.Keywords["xml"] {
		if notes, ok := k.Value.(map[string]any); ok {
			if v, ok := notes[note]; ok {
				return v
			}
		}
	}
	return nil
}

// elementName is the name the xml notes give, or else fallback.
func elementName(o *SchemaSummary, fallback string) string {
	if name, ok := xmlNote(o, "name").(string); ok && name != "" {
		return name
	}
	return fallback
}
