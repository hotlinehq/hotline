// Package naming has the rules for the names and tags that users give to
// things.
package naming

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MostTags is how many tags one thing may have.
const MostTags = 20

// Name drops the spaces around a name, and says whether the rest is one: 1 to
// 100 characters on one line.
func Name(text string) (string, bool) {
	text = strings.TrimSpace(text)
	return text, text != "" && Fits(text, 100)
}

// FitTags says whether a proxy can be started with these tags: at most
// MostTags, each with a name of 1 to 100 characters without a = and a value
// of at most 200, all on one line.
func FitTags(tags map[string]string) bool {
	for name, value := range tags {
		if name == "" || strings.Contains(name, "=") || !Fits(name, 100) || !Fits(value, 200) {
			return false
		}
	}
	return len(tags) <= MostTags
}

// Fits says whether a text has at most so many characters, all on one line.
func Fits(text string, most int) bool {
	return OneLine(text) && utf8.RuneCountInString(text) <= most
}

// OneLine says whether a text holds only characters a person can see, and
// spaces.
func OneLine(text string) bool {
	return utf8.ValidString(text) && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}
