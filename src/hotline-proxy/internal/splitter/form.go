package splitter

import (
	"errors"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// FormShape is what a schema says about a place of a form: a list, an
// object, text, or Any when it leaves that open (Peter, 2026-12-07, rules 3
// and 6). A nil shape leaves everything open.
type FormShape struct {
	Kind  int
	Props map[string]*FormShape
	Item  *FormShape
}

// at is the shape of the place named key inside this one.
func (f *FormShape) at(key string) *FormShape {
	switch {
	case f == nil:
		return nil
	case f.Kind == Object:
		return f.Props[key]
	case f.Kind == Array:
		return f.Item
	}
	return nil
}

// repeats says a name sent more than once here is a list: the schema says
// list, or leaves it open. Otherwise the first value is kept.
func (f *FormShape) repeats() bool {
	return f == nil || f.Kind == Array || f.Kind == Any
}

// Form reads a form body, with bracketed names nested as Stripe writes
// them: items[0][price]=p1 is {"items": [{"price": "p1"}]}. A name sent
// more than once is a list where shape allows one. Every value is text.
func Form(data []byte, shape *FormShape) (map[string]any, error) {
	values, err := url.ParseQuery(string(data))
	if err != nil {
		return nil, err
	}
	return FormValues(values, shape)
}

// FormValues reads a form already parsed, as Form does: bracketed names
// nested, every value text. A multipart body's text parts come this way,
// so they are not written out as a form only to be parsed back.
func FormValues(values url.Values, shape *FormShape) (map[string]any, error) {
	for key := range values {
		// Counted with the same split that nest uses, so the limit and
		// the reading agree on what one name is.
		if len(splitBrackets(key)) > maxDepth {
			return nil, errTooDeep
		}
	}
	return nest(values, shape), nil
}

// errTooDeep marks a form body with a field nested deeper than maxDepth.
var errTooDeep = errors.New("a form field is nested too deep")

// nest reads bracketed names into objects and lists, by the shape.
func nest(values url.Values, shape *FormShape) map[string]any {
	root := map[string]any{}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		path := splitBrackets(key)
		for _, value := range values[key] {
			put(root, path, value, shape)
		}
	}
	// The body itself is always an object, even when all its names are
	// numbers; only the objects inside it may become lists. Turning the
	// body into a list stopped the proxy (found by fuzzing, 2026-11-18).
	for key, child := range root {
		root[key] = lists(child, shape.at(key))
	}
	return root
}

func splitBrackets(key string) []string {
	name, rest, found := strings.Cut(key, "[")
	path := []string{name}
	for found {
		var part string
		part, rest, _ = strings.Cut(rest, "]")
		path = append(path, part)
		_, rest, found = strings.Cut(rest, "[")
	}
	return path
}

// put puts value at path inside m, whose shape is shape.
func put(m map[string]any, path []string, value string, shape *FormShape) {
	key := path[0]
	if key == "" {
		key = strconv.Itoa(len(m))
	}
	here := shape.at(key)
	if len(path) == 1 {
		switch have := m[key].(type) {
		case nil:
			m[key] = value
		case string:
			if here.repeats() {
				m[key] = []any{have, value}
			}
		case []any:
			m[key] = append(have, value)
		}
		return
	}
	child, ok := m[key].(map[string]any)
	if !ok {
		child = map[string]any{}
		m[key] = child
	}
	put(child, path[1:], value, here)
}

// lists turns objects whose names are all numbers into lists, in the
// order of the numbers, unless the shape says the place is an object.
// One value where the shape says list is a list of one.
func lists(v any, shape *FormShape) any {
	if text, ok := v.(string); ok && shape != nil && shape.Kind == Array {
		// One value where the schema wants a list is a list of one.
		return []any{text}
	}
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	for key, child := range m {
		m[key] = lists(child, shape.at(key))
	}
	if shape != nil && shape.Kind == Object {
		return m
	}
	indexes := make([]int, 0, len(m))
	for key := range m {
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || strconv.Itoa(i) != key {
			return m
		}
		indexes = append(indexes, i)
	}
	sort.Ints(indexes)
	list := make([]any, len(indexes))
	for i, index := range indexes {
		list[i] = m[strconv.Itoa(index)]
	}
	return list
}
