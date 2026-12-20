package registry

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strings"
)

var errUntested = errors.New("the list of untested metrics cannot be read")

// ReadUntested reads the list of metrics no test can receive, as
// Received entries: one metric a line, its name, the section it is sent
// to and each attribute as key=type, with ? after one not always there.
// Lines starting with # are comments. Build takes their kind, unit and
// description from the code, as for any other metric.
func ReadUntested(text []byte) ([]Received, error) {
	var out []Received
	lines := bufio.NewScanner(bytes.NewReader(text))
	for n := 1; lines.Scan(); n++ {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil, fmt.Errorf("%w: line %d needs a name and a section", errUntested, n)
		}
		r := Received{Name: fields[0], Scope: proxyScope, SentTo: []string{fields[1]}, Points: 1, untested: true}
		for _, attr := range fields[2:] {
			key, typ, ok := strings.Cut(attr, "=")
			if !ok {
				return nil, fmt.Errorf("%w: line %d: %s is not key=type", errUntested, n, attr)
			}
			points := 1
			if strings.HasSuffix(typ, "?") {
				typ, points = strings.TrimSuffix(typ, "?"), 0
			}
			r.Attributes = append(r.Attributes, ReceivedAttribute{Key: key, Type: typ, Points: points})
		}
		out = append(out, r)
	}
	return out, nil
}
