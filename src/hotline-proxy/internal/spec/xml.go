package spec

import (
	"maps"
	"slices"

	"hotline-proxy/internal/splitter"
)

// How an XML body is read is worked out here, from the schema's summary
// and its OpenAPI xml notes; the reading itself is in the splitter.

// xmlBody builds how a body schema reads XML. The root element is the one
// the schema's xml name gives, or else the name of the shared schema it
// names, as OpenAPI tools write it. With no summary, the body is read with
// no shape.
func xmlBody(o *SchemaSummary) *splitter.XMLBody {
	if o == nil {
		return &splitter.XMLBody{}
	}
	fallback := ""
	if len(o.SharedNames) > 0 {
		fallback = o.SharedNames[0]
	}
	return &splitter.XMLBody{Shape: xmlShape(o, map[*SchemaSummary]*splitter.XMLShape{}), Root: elementName(o, fallback)}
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
	switch {
	case slices.Contains(o.Types, "array") || o.Items != nil && len(o.Types) == 0:
		s.Kind = splitter.Array
		s.Wrapped, _ = xmlNote(o, "wrapped").(bool)
		s.Item = xmlShape(o.Items, seen)
		s.ItemName = elementName(o.Items, "")
	case slices.Contains(o.Types, "object") || o.Properties != nil && len(o.Types) == 0:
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
	case len(o.Types) > 0:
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
