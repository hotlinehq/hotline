package splitter

import (
	"encoding/json"
	"strings"
)

// Typed is the value text stands for when it is written as a JSON number,
// or as true or false. ok is false for any other text. A plus sign is
// taken before digits only, so "+5" is 5 and "+-5" stays text. The number
// is told from its text alone, never read, so its length does not matter
// here: the schema library refuses one too long to read, where a rule
// reads it. Whether the value is kept as a number is the schema's to
// decide (Peter, 2026-12-06, Q1 and Q5).
func Typed(text string) (any, bool) {
	switch text {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	number := text
	if rest, found := strings.CutPrefix(text, "+"); found && startsWithDigit(rest) {
		number = rest
	}
	if !numberSyntax(number) {
		return nil, false
	}
	return json.Number(number), true
}

func startsWithDigit(text string) bool { return text != "" && text[0] >= '0' && text[0] <= '9' }

// numberSyntax says text is written as a JSON number, leading zeros
// allowed, as a person writes 007 in a query.
func numberSyntax(text string) bool {
	text, ok := digitsFirst(strings.TrimPrefix(text, "-"))
	if !ok {
		return false
	}
	if rest, found := strings.CutPrefix(text, "."); found {
		if text, ok = digitsFirst(rest); !ok {
			return false
		}
	}
	if rest, found := strings.CutPrefix(strings.ToLower(text), "e"); found {
		if sign := rest[:min(1, len(rest))]; sign == "+" || sign == "-" {
			rest = rest[1:] // one sign at most
		}
		if text, ok = digitsFirst(rest); !ok {
			return false
		}
	}
	return text == ""
}

// digitsFirst takes the digits off the start of text. ok says there was
// at least one.
func digitsFirst(text string) (rest string, ok bool) {
	rest = strings.TrimLeft(text, "0123456789")
	return rest, len(rest) < len(text)
}
