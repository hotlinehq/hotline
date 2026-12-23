// Package speccheck joins and converts an API spec to what the proxies read, and
// checks it as they do. The check runs in this process and cannot be stopped, and a
// small file can be written so that it takes minutes and gigabytes. So a file is
// measured first, and one that is far from anything a vendor writes is refused.
package speccheck

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-control-plane/internal/specarchive"
	"hotline-control-plane/internal/specs"
	"hotline-spec-convert/asyncapi"
	"hotline-spec-convert/join"
	"hotline-spec-convert/openapi"
	"hotline-spec/santhosh"
	"hotline-spec/spec"
)

// A spec with everything wrong would fill a page of problems nobody reads.
const maxProblems = 100

// Check joins a spec of several files, converts it to OpenAPI 3.2 with only what the
// proxies read, from an older OpenAPI or AsyncAPI 3, and says what they cannot use in it.
func Check(file []byte) specs.Result {
	name, first, others, err := filesOf(file)
	if err != nil {
		return specs.Result{Problems: []string{specs.OneLine(err.Error())}}
	}
	joined, changes, err := join.Files(name, first, others)
	if err != nil {
		return specs.Result{Problems: listed(err)}
	}
	whole := first
	if joined != nil {
		whole = joined
	}
	// Converting takes time for a large file too.
	if tooMuch := measure(whole); tooMuch != "" {
		return specs.Result{Problems: []string{tooMuch}}
	}
	converted, more, err := openapi.Convert(whole)
	if converted == nil && err == nil {
		converted, more, err = asyncapi.Convert(whole)
	}
	if err != nil {
		return specs.Result{Problems: listed(err)}
	}
	if converted == nil {
		converted = joined
	}
	if converted == nil {
		return specs.Result{Problems: problemsOf(file)}
	}
	changes = append(changes, more...)
	for i := range changes {
		changes[i] = specs.OneLine(changes[i])
	}
	result := specs.Result{Converted: converted, Changes: changes}
	if tooMuch := measure(converted); tooMuch != "" {
		result.Problems = []string{tooMuch}
	} else {
		result.Problems = problemsOf(converted)
	}
	return result
}

// Join gives a spec of several files as one, with all that is in them, and any other as
// it is.
func Join(file []byte) ([]byte, error) {
	name, first, others, err := filesOf(file)
	if err != nil {
		return nil, err
	}
	joined, _, err := join.Files(name, first, others)
	if err != nil {
		return nil, err
	}
	if joined == nil {
		return first, nil
	}
	return joined, nil
}

var (
	errAlone  = errors.New("only one file was uploaded: import the spec from its web address, or join its files into one first")
	errNotHad = errors.New("the archive does not have it")
)

// filesOf gives the first file of a spec with its name, and what gives the others. An
// upload is one file without a name, and an import of several is an archive.
func filesOf(file []byte) (name string, first []byte, others func(string) ([]byte, string, error), err error) {
	if !specarchive.Is(file) {
		return "", file, func(string) ([]byte, string, error) { return nil, "", errAlone }, nil
	}
	files, err := specarchive.Read(file)
	if err != nil {
		return "", nil, nil, err
	}
	byAddress := make(map[string]specarchive.File, len(files))
	for _, one := range files {
		byAddress[one.Address] = one
	}
	return files[0].Really, files[0].Content, func(address string) ([]byte, string, error) {
		file, has := byAddress[address]
		if !has {
			return nil, "", errNotHad
		}
		return file.Content, file.Really, nil
	}, nil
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
	return []string{specs.OneLine(strings.TrimPrefix(err.Error(), spec.ErrInvalid.Error()+": "))}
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
