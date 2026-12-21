package lineage

import (
	"errors"
	"fmt"
	"strings"
)

// Rules hold what the code alone cannot say: which calls make a field,
// which struct types are the messages, which helpers a value passes
// through, and which input group each source belongs to (Peter,
// 2026-12-15, Q3). ReadRules reads them from a small text file.
type Rules struct {
	sinks   []string
	helpers []string
	skip    []string
	// modules are the other Go modules whose code is read with the traced
	// module's own.
	modules []string
	records map[string]record
	follow  []string
	groups  []group
	// names maps "pkg.Type.Field" to the message fields that struct field
	// becomes, such as the record's time.
	names map[string][]string
}

// record is a struct type that holds one message (a record, or a span of
// a trace), and the roles of its fields.
type record struct {
	// span is true for a span, which belongs to the record that holds it.
	span bool
	// event is the field that names the message, and fallback the name
	// when a record leaves it out. A span has neither.
	event, fallback string
	attrs, content  string
	spans, name     string
}

type group struct {
	name     string
	prefixes []string
}

var errRule = errors.New("bad rule")

// ReadRules reads the rules file: one rule a line, # starts a comment,
// and a value with spaces is written in double quotes.
func ReadRules(text []byte) (Rules, error) {
	r := Rules{records: map[string]record{}, names: map[string][]string{}}
	for n, line := range strings.Split(string(text), "\n") {
		words, err := split(line)
		if err != nil {
			return Rules{}, fmt.Errorf("line %d: %w", n+1, err)
		}
		if len(words) == 0 {
			continue
		}
		if err := r.add(words); err != nil {
			return Rules{}, fmt.Errorf("line %d: %w", n+1, err)
		}
	}
	return r, nil
}

func (r *Rules) add(words []string) error {
	verb, args := words[0], words[1:]
	switch {
	case verb == "sink" && len(args) > 0:
		r.sinks = append(r.sinks, args...)
	case verb == "skip" && len(args) > 0:
		r.skip = append(r.skip, args...)
	case verb == "module" && len(args) > 0:
		r.modules = append(r.modules, args...)
	case verb == "helper" && len(args) > 0:
		r.helpers = append(r.helpers, args...)
	case verb == "follow" && len(args) > 0:
		r.follow = append(r.follow, args...)
	case verb == "group" && len(args) > 1:
		r.groups = append(r.groups, group{name: args[0], prefixes: args[1:]})
	case verb == "field" && len(args) > 1:
		r.names[args[0]] = append(r.names[args[0]], args[1:]...)
	case (verb == "record" || verb == "span") && len(args) > 1:
		rec, err := readRecord(verb == "span", args[1:])
		if err != nil {
			return err
		}
		r.records[args[0]] = rec
	default:
		return fmt.Errorf("%w: %q", errRule, strings.Join(words, " "))
	}
	return nil
}

// readRecord reads the roles of a record's fields, or of a span's, which
// has only a name and attributes.
func readRecord(span bool, args []string) (record, error) {
	rec := record{span: span}
	roles := map[string]*string{"name": &rec.name, "attrs": &rec.attrs}
	if !span {
		roles = map[string]*string{
			"event": &rec.event, "default": &rec.fallback, "attrs": &rec.attrs,
			"content": &rec.content, "spans": &rec.spans,
		}
	}
	for _, a := range args {
		role, value, ok := strings.Cut(a, "=")
		target := roles[role]
		if !ok || target == nil || value == "" {
			return record{}, fmt.Errorf("%w: unknown role %q", errRule, a)
		}
		*target = value
	}
	return rec, nil
}

// split cuts a line into words, keeping a "quoted value" whole.
func split(line string) ([]string, error) {
	line, _, _ = strings.Cut(line, "#")
	var words []string
	for line = strings.TrimSpace(line); line != ""; line = strings.TrimSpace(line) {
		if line[0] != '"' {
			word, rest, _ := strings.Cut(line, " ")
			words, line = append(words, word), rest
			continue
		}
		word, rest, ok := strings.Cut(line[1:], `"`)
		if !ok {
			return nil, fmt.Errorf("%w: a quote is not closed", errRule)
		}
		words, line = append(words, word), rest
	}
	return words, nil
}

// groupOf names the input group of a source: the first group with a
// prefix the source starts with.
func (r Rules) groupOf(source string) (string, bool) {
	for _, g := range r.groups {
		for _, p := range g.prefixes {
			if strings.HasPrefix(source, p) {
				return g.name, true
			}
		}
	}
	return "", false
}

// follows says whether a value passes through a call of this function
// from its arguments, so the walk goes on into them.
func (r Rules) follows(function string) bool {
	return hasPrefix(function, r.follow)
}

func hasPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// Groups lists the input groups in the order the rules give them.
func (r Rules) Groups() []string {
	names := make([]string, len(r.groups))
	for i, g := range r.groups {
		names[i] = g.name
	}
	return names
}
