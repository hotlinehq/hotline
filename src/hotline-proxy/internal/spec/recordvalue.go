package spec

import (
	"math"
	"math/big"
	"slices"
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
// or a number as an int64 when it is whole and fits, or else a float64.
// The engine hands a number already read, as a *big.Rat, with its own
// guards on how long a number it reads; one it would not read never comes
// here. Text from an XML or form body is turned into the type its schema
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
	case *big.Rat:
		return number(x, types)
	}
	return nil, false
}

func number(n *big.Rat, types []string) (any, bool) {
	if !slices.Contains(types, "integer") && !slices.Contains(types, "number") {
		return nil, false
	}
	if n.IsInt() && n.Num().IsInt64() {
		return n.Num().Int64(), true
	}
	f, _ := n.Float64()
	return f, !math.IsInf(f, 0)
}

// cutText keeps the first longestText characters of a text.
func cutText(text string) string {
	if runes := []rune(text); len(runes) > longestText {
		return string(runes[:longestText])
	}
	return text
}
