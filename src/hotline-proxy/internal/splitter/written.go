package splitter

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Reads is how a body, or a parameter described with content, is read
// before it is checked.
type Reads int

const (
	// ReadsJSON reads JSON.
	ReadsJSON Reads = iota + 1
	// ReadsXML reads an XML body by the content's XML wants.
	ReadsXML
	// ReadsForm reads a form, with Stripe's brackets nested.
	ReadsForm
	// ReadsText reads percent-decoded text as one string. Only a whole
	// query string is read this way.
	ReadsText
	// ReadsFormParts reads a multipart/form-data body's parts, as the proxy
	// read them as the body passed.
	ReadsFormParts
)

// Written is how one parameter, or a header of a response, is written in a
// call, as OpenAPI describes it: where it is, and its style.
type Written struct {
	Name string
	// In is path, query, header or cookie.
	In string
	// Segment is, for a path value, which piece of the path split at "/"
	// holds it, -1 when the path has none. Rest says the value takes the
	// rest of the path from there.
	Segment int
	Rest    bool
	// Explode is the spec's explode, as worked out from the spec; the
	// splitter reads ItemSeparator, Spread and ObjectWrittenNameEqualsValue
	// instead.
	Explode bool
	// DeepObject says a query object is written filter[status]=x.
	DeepObject bool
	// WholeQuery, when not 0, says the parameter is the whole query
	// string, read this way: a form, or JSON or text percent-decoded as a
	// form is, with + a space. In is then query, the places inside it read
	// like query parameters (limit, not $.limit), and the whole value's
	// place is $ (Peter, 2026-11-23, M3 part 2, Q1).
	WholeQuery Reads
	// ItemSeparator is the text between the items inside one value: a
	// comma (tag=a,b), a space, |, ; or a dot. An object's names and
	// values are joined by it too. Empty when the value is one item, as
	// in a query list written tag=a&tag=b.
	ItemSeparator string
	// ValuePrefix is the text a path value starts with, taken off before
	// it is read, such as ;id= in ;id=5 or . in .5. Empty when there is
	// none. A value that does not start with it is a problem.
	ValuePrefix string
	// ItemPrefix is the text each item, or the one value, starts with,
	// taken off before it is read, such as id= in ;id=3;id=4 once
	// ValuePrefix ; is taken off. Not used for an object. An item that
	// does not start with it is a problem.
	ItemPrefix string
	// ObjectWrittenNameEqualsValue says an object is written as
	// name=value items, R=100,G=200, rather than R,100,G,200.
	ObjectWrittenNameEqualsValue bool
	// ContentReads, when not 0, says the parameter is described with
	// content, and its value is read this way, as JSON, a form or text,
	// before its check. The style fields are then all empty.
	ContentReads Reads
	// Spread says an object cookie is one cookie per property, each named
	// by the property, and an exploded query object one query name per
	// property, as OpenAPI's form style writes it: ?lat=1&lng=2. Only the
	// schema's own properties are read, except by a query object that
	// names none, a free-form one, which reads every name in the query
	// that Taken does not hold.
	Spread bool
	// Taken are the query names the route's other parameters read, for a
	// free-form query object: their own names, and the names of the
	// properties other query objects are written as.
	Taken []string
	// TakenInside are the names of the route's deepObject query
	// parameters, which read every query name written inside them, such as
	// filter[status], for a free-form query object.
	TakenInside []string
	// Decode says each cookie value is percent-decoded before it is
	// checked; without it a cookie is checked as written.
	Decode bool
	// Form is the shape of the value when it is read as a form: a
	// deepObject query parameter, or one whose content, or the whole
	// query, is a form. A name sent more than once is a list where it
	// allows one (Peter, 2026-12-07, rule 6).
	Form *FormShape
}

// Wants is what a parameter's schema wants, as far as splitting needs to
// know: a list, an object, and an object's property names.
type Wants struct {
	List       bool
	Object     bool
	Properties []string
	// AsItCame says the schema leaves it open, so a name sent more than
	// once is a list, and one sent once is its text.
	AsItCame bool
}

// Call is the parts of a request that parameters are read from.
type Call struct {
	escapedPath string
	query       url.Values
	header      http.Header
	cookies     map[string][]string
}

// NewCall reads the parts of a request that parameters are read from. A
// query that does not parse is read as far as it parses.
func NewCall(escapedPath, rawQuery string, header http.Header) Call {
	var query url.Values
	if rawQuery != "" {
		query, _ = url.ParseQuery(rawQuery)
	}
	return Call{escapedPath: escapedPath, query: query, header: header, cookies: Cookies(header)}
}

// Headers is a response's headers, read as a call holding only them.
func Headers(header http.Header) Call {
	return Call{header: header}
}

// Problem says why a parameter's text could not be split into a value:
// Rule is json, form or prefix, and Expected what the spec asks for.
type Problem struct {
	Rule     string
	Expected string
}

// Text is the parameter's text in the call, nil when it is missing: its
// text values, or an object for a query written filter[status]=x or a
// cookie object.
func (w Written) Text(c Call, wants Wants) any {
	switch w.In {
	case "path":
		if value, ok := PathValue(c.escapedPath, w.Segment, w.Rest); ok {
			return []string{value}
		}
	case "query":
		if w.DeepObject {
			return DeepObject(c.query, w.Name, w.Form)
		}
		if wants.Object && w.Spread {
			return w.spread(c.query, wants)
		}
		if values, ok := c.query[w.Name]; ok {
			return values
		}
	case "header":
		if value, ok := HeaderValue(c.header, w.Name); ok {
			return []string{value}
		}
	case "cookie":
		return w.cookie(c.cookies, wants)
	}
	return nil
}

// cookie is the cookie parameter's text: its values, or an object when the
// schema wants one; nil when it is missing.
func (w Written) cookie(cookies map[string][]string, wants Wants) any {
	if wants.Object && w.Spread {
		return w.spread(cookies, wants)
	}
	values, ok := cookies[w.Name]
	if !ok {
		return nil
	}
	if wants.Object && w.ItemSeparator != "" {
		return Pairs(w.decoded(values[0]), w.ItemSeparator)
	}
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = w.decoded(v)
	}
	return out
}

// spread is an object written one name per property, read from the
// call's cookies or query names; nil when none came. Only the schema's own
// properties are taken, so other names of the call are never extra
// properties, except by a free-form query object, which takes every name
// no other parameter reads.
func (w Written) spread(names map[string][]string, wants Wants) any {
	object := map[string]any{}
	for _, name := range wants.Properties {
		if values, ok := names[name]; ok {
			object[name] = w.decoded(values[0])
		}
	}
	if wants.Properties == nil && w.In == "query" {
		for name, values := range names {
			if !w.taken(name) {
				object[name] = values[0]
			}
		}
	}
	if len(object) == 0 {
		return nil
	}
	return object
}

// taken says another parameter of the route reads the query name.
func (w Written) taken(name string) bool {
	return slices.Contains(w.Taken, name) || slices.ContainsFunc(w.TakenInside, func(deep string) bool {
		return strings.HasPrefix(name, deep+"[")
	})
}

// decoded is a cookie value percent-decoded when its style says so. A
// value that does not decode is checked as written.
func (w Written) decoded(value string) string {
	if !w.Decode {
		return value
	}
	if plain, err := url.PathUnescape(value); err == nil {
		return plain
	}
	return value
}

// Value turns the parameter's text, as Text gives it, into the value its
// schema checks: the value its content's media type reads, or a list or
// an object written in its style. A deep object or a cookie object comes
// already split. The problem says why the text could not be split.
func (w Written) Value(text any, wants Wants) (any, *Problem) {
	list, ok := text.([]string)
	if !ok {
		return text, nil
	}
	if w.ContentReads != 0 {
		value, err := readContent(list[0], w.ContentReads, w.Form)
		if err != nil {
			return nil, &Problem{Rule: map[Reads]string{ReadsJSON: "json", ReadsForm: "form"}[w.ContentReads]}
		}
		return value, nil
	}
	if w.ValuePrefix != "" {
		rest, ok := strings.CutPrefix(list[0], w.ValuePrefix)
		if !ok {
			return nil, &Problem{Rule: "prefix", Expected: w.ValuePrefix}
		}
		list = []string{rest}
	}
	if w.In == "header" && w.ItemSeparator != "" && (wants.List || wants.Object) {
		// HTTP allows spaces around a header's commas, and a header sent
		// twice comes joined by ", " (RFC 9110, section 5.6.1). Text that
		// is not split keeps its spaces.
		list = []string{spacesAroundTrimmed(list[0], w.ItemSeparator)}
	}
	if wants.Object && w.ItemSeparator != "" {
		if w.ObjectWrittenNameEqualsValue {
			return NameEqualsValue(list[0], w.ItemSeparator), nil
		}
		return Pairs(list[0], w.ItemSeparator), nil
	}
	value := Shape(list, wants.List, w.ItemSeparator)
	if wants.AsItCame && len(list) > 1 {
		value = Shape(list, true, "")
	}
	if w.ItemPrefix != "" {
		var ok bool
		if value, ok = withoutItemPrefix(value, w.ItemPrefix); !ok {
			return nil, &Problem{Rule: "prefix", Expected: w.ItemPrefix}
		}
	}
	return value, nil
}

// spacesAroundTrimmed is text with the spaces and tabs around each item
// between separators taken off.
func spacesAroundTrimmed(text, separator string) string {
	items := strings.Split(text, separator)
	for i, item := range items {
		items[i] = strings.Trim(item, " \t")
	}
	return strings.Join(items, separator)
}

// withoutItemPrefix takes prefix off the one value, or off each item of a
// list. ok is false when one of them does not start with it.
func withoutItemPrefix(value any, prefix string) (any, bool) {
	items, isList := value.([]any)
	if !isList {
		items = []any{value}
	}
	for i, item := range items {
		text, _ := item.(string)
		rest, ok := strings.CutPrefix(text, prefix)
		if !ok {
			return nil, false
		}
		items[i] = rest
	}
	if !isList {
		return items[0], true
	}
	return items, true
}

// readContent reads one parameter value as its content's media type says:
// a form, JSON or text. The value is already percent-decoded.
func readContent(text string, reads Reads, shape *FormShape) (any, error) {
	switch reads {
	case ReadsForm:
		return Form([]byte(text), shape)
	case ReadsJSON:
		return JSON([]byte(text))
	}
	return text, nil
}

// WholeQuery reads a query string: a form, or JSON or text percent-decoded
// as a form is, with + a space, as browsers and Go's url package write it.
// shape is the form's shape.
func WholeQuery(rawQuery string, reads Reads, shape *FormShape) (any, error) {
	if reads == ReadsForm {
		form, err := Form([]byte(rawQuery), shape)
		return form, err
	}
	text, err := url.QueryUnescape(rawQuery)
	switch {
	case err != nil:
		return nil, err
	case reads == ReadsJSON:
		return JSON([]byte(text))
	}
	return text, nil
}
