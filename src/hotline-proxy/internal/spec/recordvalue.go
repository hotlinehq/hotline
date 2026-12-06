package spec

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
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
// or a json.Number as an int64, or else a float64. Text from an XML or
// form body is turned into the type its schema wants first, by the engine.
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
	if tooLongToRead(text) {
		return nil, false
	}
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return n, true
	}
	f, err := strconv.ParseFloat(text, 64)
	return f, err == nil && !math.IsInf(f, 0)
}

// longestNumber and largestExponent are the JSON Schema library's limits
// on a number it reads. Past them the spec check did not read the number,
// and reading it here could give a wrong value: ParseFloat reads at most
// some 800 digits, so 0.000…1e100002 came out as 0.
const (
	longestNumber   = 4096
	largestExponent = 4096
)

// tooLongToRead says a number's text is past the limits above.
func tooLongToRead(text string) bool {
	if len(text) > longestNumber {
		return true
	}
	at := strings.IndexAny(text, "eE")
	if at < 0 {
		return false
	}
	exponent, err := strconv.Atoi(text[at+1:])
	return err != nil || exponent > largestExponent || exponent < -largestExponent
}

// cutText keeps the first longestText characters of a text.
func cutText(text string) string {
	if runes := []rune(text); len(runes) > longestText {
		return string(runes[:longestText])
	}
	return text
}
