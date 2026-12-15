package lineage

import (
	"errors"
	"fmt"
	"strings"
)

var errExamples = errors.New("bad examples")

// AddExamples sets the examples of the examples file on the fields they
// name (Peter, 2026-12-15): one example a line, the message, the field
// and the example, cut by tabs; # starts a comment line. An example for a
// field the code no longer sets fails, so stale ones cannot pile up, and
// so does one for a field whose values the code gives.
func AddExamples(messages []Message, text []byte) ([]Message, error) {
	type key struct{ message, field string }
	examples := map[key]string{}
	for n, line := range strings.Split(string(text), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || parts[2] == "" {
			return nil, fmt.Errorf("%w: line %d is not message, field and example cut by tabs", errExamples, n+1)
		}
		k := key{parts[0], parts[1]}
		if _, twice := examples[k]; twice {
			return nil, fmt.Errorf("%w: line %d gives %s %s a second example", errExamples, n+1, k.message, k.field)
		}
		examples[k] = parts[2]
	}
	var fixed []string
	out := make([]Message, len(messages))
	for i, m := range messages {
		out[i] = Message{Name: m.Name, Fields: append([]Field(nil), m.Fields...)}
		for j, f := range out[i].Fields {
			k := key{m.Name, f.Name}
			if ex, ok := examples[k]; ok {
				if len(f.Values) > 0 {
					fixed = append(fixed, m.Name+" "+f.Name)
				} else {
					out[i].Fields[j].Example = ex
				}
				delete(examples, k)
			}
		}
	}
	if len(fixed) > 0 {
		return nil, fmt.Errorf("%w: the code gives every value of these fields; remove their examples: %s", errExamples, strings.Join(fixed, ", "))
	}
	if len(examples) > 0 {
		var stale []string
		for k := range examples {
			stale = append(stale, k.message+" "+k.field)
		}
		return nil, fmt.Errorf("%w: no such field: %s", errExamples, strings.Join(sortedList(stale), ", "))
	}
	return out, nil
}

func sortedList(list []string) []string {
	set := map[string]bool{}
	for _, s := range list {
		set[s] = true
	}
	return sorted(set)
}
