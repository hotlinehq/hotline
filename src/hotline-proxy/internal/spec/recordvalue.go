package spec

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
)

// longestText is how many characters of a copied text a record holds.
const longestText = 256

// ValueAt is the value at a path of property names in Go data, nil when there
// is none.
func ValueAt(v any, path []string) any {
	for _, step := range path {
		m, _ := v.(map[string]any)
		v = m[step]
	}
	return v
}

// RecordValue turns a value copied from a body into a record's value, when it is
// of one of the types: text cut to longestText characters, true or false,
// or a number as an int64 when it is written as a whole number that fits,
// or else a float64, so 2.0 keeps its point. The engine hands only a
// number its own guards on length and exponent let it read; one it would
// not read never comes here. Text from an XML or form body is turned into the type its schema
// wants first, by the engine.
func RecordValue(v any, types []string) (any, bool) {
	switch x := v.(type) {
	case string:
		if !slices.Contains(types, "string") {
			return nil, false
		}
		return cutText(x), true
	case bool:
		return x, slices.Contains(types, "boolean")
	case json.Number:
		return number(string(x), types)
	}
	return nil, false
}

func number(text string, types []string) (any, bool) {
	if !slices.Contains(types, "integer") && !slices.Contains(types, "number") {
		return nil, false
	}
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return n, true
	}
	f, err := strconv.ParseFloat(text, 64)
	return f, err == nil && !math.IsInf(f, 0)
}

// cutText keeps the first longestText characters of a text.
func cutText(text string) string {
	if runes := []rune(text); len(runes) > longestText {
		return string(runes[:longestText])
	}
	return text
}
