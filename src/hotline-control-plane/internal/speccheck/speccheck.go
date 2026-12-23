// Package speccheck converts an API spec to what the proxies read, and checks it as
// they do. The check runs in
// this process and cannot be stopped, and a small file can be written so that it
// takes minutes and gigabytes. So a file is measured first, and one that is far
// from anything a vendor writes is refused.
package speccheck

import (
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"

	"hotline-control-plane/internal/specs"
	"hotline-spec-convert/asyncapi"
	"hotline-spec-convert/openapi"
	"hotline-spec/santhosh"
	"hotline-spec/spec"
)

// A spec with everything wrong would fill a page of problems nobody reads.
const (
	maxProblems      = 100
	maxProblemLength = 500
)

var errPanic = errors.New("the check of a spec panicked")

// Check converts a file to OpenAPI 3.2 with only what the proxies read, from an older
// OpenAPI or AsyncAPI 3, and says what they cannot use in it. A panic becomes an error, so that a file can fail only its own
// check.
func Check(file []byte) (specs.Result, error) {
	return caught(func() specs.Result { return resultOf(file) })
}

func caught(check func() specs.Result) (result specs.Result, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			result, err = specs.Result{}, fmt.Errorf("%w: %v\n%s", errPanic, cause, debug.Stack())
		}
	}()
	return check(), nil
}

func resultOf(file []byte) specs.Result {
	// The converters take time for a large file too.
	if tooMuch := measure(file); tooMuch != "" {
		return specs.Result{Problems: []string{tooMuch}}
	}
	converted, changes, err := openapi.Convert(file)
	if converted == nil && err == nil {
		converted, changes, err = asyncapi.Convert(file)
	}
	if err != nil {
		return specs.Result{Problems: listed(err)}
	}
	if converted == nil {
		return specs.Result{Problems: problemsOf(file)}
	}
	for i := range changes {
		changes[i] = tidy(changes[i])
	}
	result := specs.Result{Converted: converted, Changes: changes}
	if tooMuch := measure(converted); tooMuch != "" {
		result.Problems = []string{tooMuch}
	} else {
		result.Problems = problemsOf(converted)
	}
	return result
}

func problemsOf(file []byte) []string {
	_, err := spec.Parse("the file", file, santhosh.NewEngine)
	return listed(err)
}

// listed gives the problems of an error in an order that stays the same: the
// proxy's reader goes through maps.
func listed(err error) []string {
	problems := split(err)
	slices.Sort(problems)
	return problems[:min(len(problems), maxProblems)]
}

// split gives each problem of a joined error as a text of its own.
func split(err error) []string {
	if err == nil {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok && !slices.Contains(joined.Unwrap(), spec.ErrInvalid) {
		var problems []string
		for _, one := range joined.Unwrap() {
			problems = append(problems, split(one)...)
		}
		return problems
	}
	return []string{tidy(strings.TrimPrefix(err.Error(), spec.ErrInvalid.Error()+": "))}
}

// tidy has a text that may quote the file in one line that is not too long, and
// without the characters a database does not take.
func tidy(long string) string {
	plain := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, long)
	text := []rune(plain)
	if len(text) > maxProblemLength {
		text = append(text[:maxProblemLength-1], '…')
	}
	return string(text)
}

// The largest a spec may be, next to the most that a spec of our catalog has: 27
// levels, 296 properties, 1,538 entries, 612 calls, 231,192 marks times calls.
const (
	maxDepth      = 100
	maxProperties = 1_000
	maxEntries    = 10_000
	maxCalls      = 2_000
	// The check looks at every mark once for each call that reaches it.
	maxMarksTimesCalls = 1_000_000
)

// measure says what is too much in a file, empty for nothing. It leaves a file
// that is no YAML to the check, which says why.
func measure(file []byte) string {
	var document any
	if yaml.Unmarshal(file, &document) != nil {
		return ""
	}
	document = withTextKeys(document)
	size := sizes{document: document, properties: map[string]int{}}
	if tooMuch := size.measure(document, 1); tooMuch != "" {
		return tooMuch
	}
	calls := callsOf(document)
	if calls > maxCalls {
		return fmt.Sprintf("the file has %d calls, counted once for each of their servers: Hotline checks %d at most", calls, maxCalls)
	}
	if calls*size.marks > maxMarksTimesCalls {
		return fmt.Sprintf("the file has %d x-hotline- marks and %d calls: Hotline checks %d at most, one times the other", size.marks, calls, maxMarksTimesCalls)
	}
	return ""
}

// sizes are measured in one walk through a document.
type sizes struct {
	document any
	// properties are those of the schemas that references point to.
	properties map[string]int
	marks      int
}

func (s *sizes) measure(value any, depth int) string {
	if depth > maxDepth {
		return fmt.Sprintf("the file is nested more than %d levels deep", maxDepth)
	}
	var inside []any
	switch value := value.(type) {
	case map[string]any:
		if s.propertiesOf(value) > maxProperties {
			return fmt.Sprintf("the file has a schema with more than %d properties, those of its allOf, anyOf, oneOf and $ref included: Hotline checks %d at most", maxProperties, maxProperties)
		}
		for name, one := range value {
			if strings.HasPrefix(name, "x-hotline-") {
				s.marks++
			}
			inside = append(inside, one)
		}
	case []any:
		inside = value
	}
	if len(inside) > maxEntries {
		return fmt.Sprintf("the file has %d entries in one place: Hotline checks %d at most", len(inside), maxEntries)
	}
	for _, one := range inside {
		if tooMuch := s.measure(one, depth+1); tooMuch != "" {
			return tooMuch
		}
	}
	return ""
}

// propertiesOf counts the properties of a schema with those of the schemas it is
// made of. It stops soon after there are too many.
func (s *sizes) propertiesOf(schema any) int {
	entries := entriesOf(schema)
	count := len(entriesOf(entries["properties"]))
	if to, _ := entries["$ref"].(string); to != "" {
		if _, known := s.properties[to]; !known {
			// So a schema that names itself comes to an end.
			s.properties[to] = 0
			s.properties[to] = s.propertiesOf(s.at(to))
		}
		count += s.properties[to]
	}
	for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
		parts, _ := entries[keyword].([]any)
		for _, part := range parts {
			if count > maxProperties {
				return count
			}
			count += s.propertiesOf(part)
		}
	}
	return count
}

// at is the place in the document that a reference points to, nil for none.
func (s *sizes) at(reference string) any {
	place := s.document
	path, found := strings.CutPrefix(reference, "#/")
	if !found {
		return nil
	}
	for name := range strings.SplitSeq(path, "/") {
		place = entriesOf(place)[strings.NewReplacer("~1", "/", "~0", "~").Replace(name)]
	}
	return place
}

// withTextKeys has the keys that are numbers as texts, as the check reads them.
func withTextKeys(value any) any {
	switch value := value.(type) {
	case map[string]any:
		for key, one := range value {
			value[key] = withTextKeys(one)
		}
	case map[any]any:
		texts := make(map[string]any, len(value))
		for key, one := range value {
			texts[fmt.Sprint(key)] = withTextKeys(one)
		}
		return texts
	case []any:
		for i, one := range value {
			value[i] = withTextKeys(one)
		}
	}
	return value
}

// callsOf counts the calls of a spec, each once for each server it can go to,
// as the check does the same work for each. It may count too many.
func callsOf(document any) int {
	calls := 0
	for _, item := range entriesOf(entriesOf(document)["paths"]) {
		others := entriesOf(entriesOf(item)["additionalOperations"])
		for _, methods := range []map[string]any{entriesOf(item), others} {
			for method, call := range methods {
				if method != "additionalOperations" && entriesOf(call) != nil {
					calls += max(1, serversOf(call), serversOf(item), serversOf(document))
				}
			}
		}
	}
	return calls
}

func serversOf(value any) int {
	servers, _ := entriesOf(value)["servers"].([]any)
	return len(servers)
}

func entriesOf(value any) map[string]any {
	entries, _ := value.(map[string]any)
	return entries
}
